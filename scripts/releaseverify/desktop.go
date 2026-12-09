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
// the archive's signature or provenance itself. It copies both inputs once,
// without following links, into a private directory and checks only those
// copies: the app's kae helper must be the archive's exact binary, the main
// executable must contain each helper's SHA-256 literal, and the app must carry
// the release version without checkout-install metadata. The literal check
// does not prove which variable holds it; the app's own startup check of the
// bundled kae is a separate runtime acceptance, as are signing identity and
// notarization.
func desktopPair(ctx context.Context, args []string) (result, int) {
	if len(args) != 4 || !filepath.IsAbs(args[2]) || !filepath.IsAbs(args[3]) {
		return result{Status: "failed", Reason: desktopPairUsage}, 1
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
	got, err := verifyDesktopPair(tag, args[1], args[2], args[3], repo, run)
	if err != nil {
		return result{Status: "failed", Tag: tag, Reason: err.Error()}, 1
	}
	return got, 0
}

func verifyDesktopPair(tag, digest, archive, app, repo string, run commandFunc) (result, error) {
	if _, err := archivesFor(tag); err != nil {
		return result{}, err
	}
	native := archiveName(tag, "darwin", "arm64")
	if filepath.Base(archive) != native {
		return result{}, fmt.Errorf("expected the %s archive", native)
	}
	if len(digest) != sha256.Size*2 || strings.ToLower(digest) != digest {
		return result{}, errors.New("archive SHA-256 must be 64 lowercase hex characters")
	}
	if !strings.HasSuffix(app, ".app") {
		return result{}, errors.New("the app path must name an .app directory")
	}
	work, err := os.MkdirTemp("", "kae-desktop-pair-")
	if err != nil {
		return result{}, err
	}
	defer os.RemoveAll(work)
	budget := &desktopStageBudget{bytes: desktopStageMaxBytes, entries: desktopStageMaxEntries}
	snapshot := filepath.Join(work, native)
	if err := budget.copyFile(archive, snapshot); err != nil {
		return result{}, fmt.Errorf("archive snapshot: %w", err)
	}
	data, err := os.ReadFile(snapshot)
	if err != nil {
		return result{}, err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != digest {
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
			return result{}, fmt.Errorf("%w: %s", err, strings.TrimSpace(refused.stderr))
		}
		return result{}, err
	}
	return result{
		Status: "success", Tag: tag, Archives: []string{native}, ArchiveSHA256: map[string]string{native: digest},
		Desktop: "consistency only: bundled kae equals the archive binary; helper SHA-256 literals present in the main executable; " +
			"release version without local install metadata. Archive authenticity comes from the supplied digest; runtime binding and signatures are separate acceptance",
	}, nil
}

// desktopStageBudget copies regular files and directories only. Each source
// is checked as found, before the copy can change its owner or mode: it must
// belong to the current user and not be group/other writable or set-id. Files
// open without following links and without blocking, so an entry replaced by a
// FIFO is refused rather than waited on. Helpers also meet bundlehelper.Verify's
// owner-execute and size rules.
type desktopStageBudget struct {
	bytes   int64
	entries int
}

func (b *desktopStageBudget) copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("the app is not a directory")
	}
	// os.Root keeps every read inside the app even if an entry changes while
	// it is copied; links seen by the walk are refused.
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		switch {
		case entry.IsDir():
			if b.entries--; b.entries < 0 {
				return errors.New("too many entries")
			}
			info, err := root.Lstat(rel)
			if err != nil {
				return err
			}
			if !info.IsDir() || !desktopOwned(info) {
				return fmt.Errorf("directory owner or mode is unsafe: %s", rel)
			}
			// Owner access lets the copy fill and later remove the directory.
			return os.Mkdir(target, info.Mode().Perm()|0o700)
		case entry.Type().IsRegular():
			in, err := root.OpenFile(rel, desktopOpenFlags, 0)
			if err != nil {
				return err
			}
			defer in.Close()
			return b.copyOpen(in, target, rel, desktopHelperLimit(rel))
		}
		return fmt.Errorf("entry is not a regular file or directory: %s", rel)
	})
}

const desktopOpenFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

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

func (b *desktopStageBudget) copyFile(src, dst string) error {
	in, err := os.OpenFile(src, desktopOpenFlags, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	return b.copyOpen(in, dst, filepath.Base(src), 0)
}

func (b *desktopStageBudget) copyOpen(in *os.File, dst, name string, helperLimit int64) error {
	if b.entries--; b.entries < 0 {
		return errors.New("too many entries")
	}
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", name)
	}
	if !desktopOwned(info) {
		return fmt.Errorf("file owner or mode is unsafe: %s", name)
	}
	if helperLimit > 0 && (info.Mode().Perm()&0o100 == 0 || info.Size() <= 0 || info.Size() > helperLimit) {
		return fmt.Errorf("helper mode or size is unsafe: %s", name)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, b.bytes+1))
	if err == nil {
		// Keep the source mode exactly so the bundle check sees it.
		err = out.Chmod(info.Mode().Perm())
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if b.bytes -= n; b.bytes < 0 {
		return errors.New("input too large")
	}
	if n != info.Size() {
		return fmt.Errorf("file changed while copied: %s", name)
	}
	return nil
}
