package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const (
	desktopBundleVerifier = "desktop/native/index/verify-bundle.sh"
	// desktopStageMaxBytes and desktopStageMaxEntries bound the private copies.
	desktopStageMaxBytes   = 1 << 30
	desktopStageMaxEntries = 20000
	desktopPairUsage       = "usage: releaseverify --desktop-pair vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/app.app (from repository root)"
)

// desktopPair is a consistency check between a staged Desktop app and the
// darwin/arm64 CLI archive whose SHA-256 the operator takes from a verified
// release receipt, such as release-verify's archive_sha256. It does not verify
// the archive's signature or provenance itself. It rejects listed links in
// trusted inputs, copies both inputs into a private directory and checks only those
// copies: the app's kae helper must be the archive's exact binary, the main
// executable must contain each helper's SHA-256 literal, and the app must carry
// the release version without checkout-install metadata. The literal check
// does not prove which variable holds it; the app's own startup check of the
// bundled kae is a separate runtime acceptance, as are signing identity and
// notarization.
func desktopPair(ctx context.Context, args []string) (result, int) {
	return desktopJob(ctx, args, 4, desktopPairUsage, func(repo string, run commandFunc) (result, error) {
		return verifyDesktopPair(ctx, args[0], args[1], args[2], args[3], repo, run)
	})
}

// desktopJob checks the shared Desktop arguments (a tag followed by a digest
// and absolute paths), the platform and the repository root, then runs check.
func desktopJob(ctx context.Context, args []string, n int, usage string, check func(repo string, run commandFunc) (result, error)) (result, int) {
	if len(args) != n {
		return result{Status: "failed", Reason: usage}, 1
	}
	for _, p := range args[2:] {
		if !filepath.IsAbs(p) {
			return result{Status: "failed", Reason: usage}, 1
		}
	}
	tag := args[0]
	if _, err := archivesFor(tag); err != nil {
		return result{Status: "failed", Reason: err.Error()}, 1
	}
	if runtime.GOOS != "darwin" {
		return result{Status: "unavailable", Tag: tag, Reason: "the Desktop app check requires macOS"}, 2
	}
	repo, err := os.Getwd()
	if err != nil {
		return result{Status: "failed", Tag: tag, Reason: err.Error()}, 1
	}
	if _, err := os.Stat(filepath.Join(repo, desktopBundleVerifier)); err != nil {
		return result{Status: "unavailable", Tag: tag, Reason: "run from repository root"}, 2
	}
	run := func(name string, args, env []string, cwd string) (string, error) {
		return commandContext(ctx, name, args, env, cwd)
	}
	got, err := check(repo, run)
	if err != nil {
		return result{Status: "failed", Tag: tag, Reason: err.Error()}, 1
	}
	return got, 0
}

func verifyDesktopPair(ctx context.Context, tag, digest, archive, app, repo string, run commandFunc) (result, error) {
	if err := desktopPairArgs(tag, digest, archive, app); err != nil {
		return result{}, err
	}
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	native := archiveName(tag, "darwin", "arm64")
	work, err := os.MkdirTemp("", "kae-desktop-pair-")
	if err != nil {
		return result{}, err
	}
	defer os.RemoveAll(work)
	budget := &desktopStageBudget{bytes: desktopStageMaxBytes, entries: desktopStageMaxEntries}
	snapshot := filepath.Join(work, native)
	sum, err := budget.copyFile(archive, snapshot)
	if err != nil {
		return result{}, fmt.Errorf("archive snapshot: %w", err)
	}
	if sum != digest {
		return result{}, errors.New("archive SHA-256 does not match the verified release digest")
	}
	payload, err := readArchive(snapshot, true)
	if err != nil {
		return result{}, err
	}
	binary := filepath.Join(work, "kae")
	if err := os.WriteFile(binary, payload, 0o700); err != nil {
		return result{}, err
	}
	staged := filepath.Join(work, "app", filepath.Base(app))
	if err := os.Mkdir(filepath.Dir(staged), 0o700); err != nil {
		return result{}, err
	}
	if err := budget.copyTree(app, staged); err != nil {
		return result{}, fmt.Errorf("app snapshot: %w", err)
	}
	if _, err := run("bash", []string{desktopBundleVerifier, "--public", tag[1:], staged, binary}, nil, repo); err != nil {
		var refused exitError
		if errors.As(err, &refused) && strings.TrimSpace(refused.stderr) != "" {
			// codesign names the private copy; report the app name instead.
			detail := strings.ReplaceAll(strings.TrimSpace(refused.stderr), staged, filepath.Base(app))
			return result{}, fmt.Errorf("%w: %s", err, detail)
		}
		return result{}, err
	}
	return result{
		Status: resultSuccess, Tag: tag, Archives: []string{native}, ArchiveSHA256: map[string]string{native: digest},
		DesktopCLISHA256: desktopSHA256(payload),
		Desktop: "consistency only: bundled kae equals the archive binary; helper SHA-256 literals present in the main executable; " +
			"release version without local install metadata. Archive authenticity comes from the supplied digest; runtime binding and signatures are separate acceptance",
	}, nil
}

// desktopPairArgs checks the pairing inputs without reading them.
func desktopPairArgs(tag, digest, archive, app string) error {
	if _, err := archivesFor(tag); err != nil {
		return err
	}
	native := archiveName(tag, "darwin", "arm64")
	if filepath.Base(archive) != native {
		return fmt.Errorf("expected the %s archive", native)
	}
	if !desktopHexDigest(digest) {
		return errors.New("archive SHA-256 must be 64 lowercase hex characters")
	}
	if !strings.HasSuffix(app, ".app") {
		return errors.New("the app path must name an .app directory")
	}
	return nil
}

// desktopHexDigest reports whether s is a SHA-256 in 64 lowercase hex characters.
func desktopHexDigest(s string) bool {
	decoded, err := hex.DecodeString(s)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(s) == s
}

func desktopSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// desktopStageBudget copies regular files and directories from a trusted,
// quiescent staging tree; it does not sandbox a producer that changes the tree
// during the copy. Every read stays inside the app's os.Root. Each entry is
// counted before it is opened and directories are listed in small batches.
// Entry opens below the root use nonblocking flags. A listed link is rejected.
// Each opened entry must be the one listed (os.SameFile) and is checked before
// the copy can change its owner or mode: it must belong to the current user and
// not be group/other writable or set-id. Helpers also meet bundlehelper.Verify's
// owner-execute and size rules. os.Root can resolve symlinks inside the root.
// Concurrent renames can mix entries from inside the app in the snapshot.
type desktopStageBudget struct {
	bytes   int64
	entries int
}

const (
	desktopOpenFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	desktopDirFlags  = desktopOpenFlags | syscall.O_DIRECTORY
	desktopDirBatch  = 64
)

func (b *desktopStageBudget) take() error {
	if b.entries--; b.entries < 0 {
		return errors.New("too many entries")
	}
	return nil
}

func (b *desktopStageBudget) copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("the app is not a directory")
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	pinned, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(info, pinned) {
		return errors.New("the app changed while opened")
	}
	if err := b.take(); err != nil {
		return err
	}
	return b.copyDir(root, ".", pinned, dst)
}

// copyDir stages a directory that still matches the entry observed earlier.
func (b *desktopStageBudget) copyDir(root *os.Root, rel string, listed fs.FileInfo, dst string) error {
	dir, err := root.OpenFile(rel, desktopDirFlags, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() || !os.SameFile(info, listed) {
		return fmt.Errorf("directory changed while copied: %s", rel)
	}
	if !desktopOwned(info) {
		return fmt.Errorf("directory owner or mode is unsafe: %s", rel)
	}
	// Owner access lets the copy fill and later remove the directory.
	if err := os.Mkdir(dst, info.Mode().Perm()|0o700); err != nil {
		return err
	}
	for {
		entries, err := dir.ReadDir(desktopDirBatch)
		for _, entry := range entries {
			if err := b.take(); err != nil {
				return err
			}
			child := path.Join(rel, entry.Name())
			listed, err := entry.Info()
			if err != nil {
				return err
			}
			target := filepath.Join(dst, entry.Name())
			switch {
			case listed.IsDir():
				err = b.copyDir(root, child, listed, target)
			case listed.Mode().IsRegular():
				err = b.copyListed(root, child, listed, target)
			default:
				err = fmt.Errorf("entry is not a regular file or directory: %s", child)
			}
			if err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (b *desktopStageBudget) copyListed(root *os.Root, rel string, listed fs.FileInfo, dst string) error {
	in, err := root.OpenFile(rel, desktopOpenFlags, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, listed) {
		return fmt.Errorf("file changed while copied: %s", rel)
	}
	_, err = b.copyOpen(in, dst, rel, desktopHelperLimit(rel))
	return err
}

// desktopHelperLimit returns bundlehelper's size bound for a helper, or 0.
func desktopHelperLimit(rel string) int64 {
	switch rel {
	case "Contents/Helpers/kae":
		return 128 << 20
	}
	if strings.HasPrefix(rel, "Contents/Helpers/") {
		return 16 << 20
	}
	return 0
}

func desktopOwned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid()) && info.Mode()&(fs.ModeSetuid|fs.ModeSetgid) == 0 && info.Mode().Perm()&0o022 == 0
}

// copyFile copies one file and returns the SHA-256 of the copied bytes.
func (b *desktopStageBudget) copyFile(src, dst string) (string, error) {
	if err := b.take(); err != nil {
		return "", err
	}
	in, err := os.OpenFile(src, desktopOpenFlags, 0)
	if err != nil {
		return "", err
	}
	defer in.Close()
	return b.copyOpen(in, dst, filepath.Base(src), 0)
}

func (b *desktopStageBudget) copyOpen(in *os.File, dst, name string, helperLimit int64) (string, error) {
	info, err := in.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file: %s", name)
	}
	if !desktopOwned(info) {
		return "", fmt.Errorf("file owner or mode is unsafe: %s", name)
	}
	if helperLimit > 0 && (info.Mode().Perm()&0o100 == 0 || info.Size() <= 0 || info.Size() > helperLimit) {
		return "", fmt.Errorf("helper mode or size is unsafe: %s", name)
	}
	if info.Size() > b.bytes {
		return "", errors.New("input too large")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(in, b.bytes+1))
	if err == nil {
		// Keep the source mode exactly so the bundle check sees it.
		err = out.Chmod(info.Mode().Perm())
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if b.bytes -= n; b.bytes < 0 {
		return "", errors.New("input too large")
	}
	if n != info.Size() {
		return "", fmt.Errorf("file changed while copied: %s", name)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
