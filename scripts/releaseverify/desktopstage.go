package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	desktopAppName     = "kagikae.app"
	desktopDitto       = "/usr/bin/ditto"
	desktopStagePrefix = ".kae-desktop-stage-"
	// desktopStagedPrefix begins the desktop field of a staging result; the
	// declaration reader requires it.
	desktopStagedPrefix = "staged ZIP extracted and paired;"
	desktopStageUsage   = "usage: releaseverify --desktop-stage vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/kagikae.app /absolute/existing-staging-directory (from repository root)"
)

// desktopDittoFlags drops resource forks, extended attributes, ACLs and
// quarantine data; ditto would otherwise carry them by default.
var desktopDittoFlags = []string{"--norsrc", "--noextattr", "--noacl", "--noqtn"}

// desktopStage packages a trusted, already signed Desktop app as the release
// ZIP and publishes it only when its round trip passes the pairing check. It
// snapshots the app under the pairing budget, has ditto archive that snapshot
// and extract the result in a private temporary directory, and gives the
// extracted app to verifyDesktopPair. The accepted ZIP is then written into a
// fresh private subdirectory of the caller's existing staging directory,
// opened as an os.Root, and hard-linked to kagikae-X.Y.Z.zip without
// replacing an existing entry. ditto reads only the ZIP this run wrote, so the
// command is not a reader for ZIPs from elsewhere. Signing, notarization and
// publication remain separate steps.
func desktopStage(ctx context.Context, args []string) (result, int) {
	return desktopJob(ctx, args, 5, desktopStageUsage, func(repo string, run commandFunc) (result, error) {
		return verifyDesktopStage(ctx, args[0], args[1], args[2], args[3], args[4], repo, run)
	})
}

func desktopZipName(tag string) string { return "kagikae-" + tag[1:] + ".zip" }

// verifyDesktopStage stops with ctx.Err() before it reads anything and again
// before the link that publishes the ZIP; run applies ctx to each command.
func verifyDesktopStage(ctx context.Context, tag, digest, archive, app, staging, repo string, run commandFunc) (result, error) {
	if err := desktopPairArgs(tag, digest, archive, app); err != nil {
		return result{}, err
	}
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	if filepath.Base(app) != desktopAppName {
		return result{}, fmt.Errorf("the app must be named %s", desktopAppName)
	}
	name := desktopZipName(tag)
	root, err := desktopOpenStaging(staging)
	if err != nil {
		return result{}, err
	}
	defer root.Close()
	if err := desktopNameFree(root, name); err != nil {
		return result{}, err
	}
	work, err := os.MkdirTemp("", "kae-desktop-stage-")
	if err != nil {
		return result{}, err
	}
	defer os.RemoveAll(work)
	// The snapshot applies the pairing trust and budget rules before ditto
	// reads anything, and ditto archives only that snapshot.
	src := filepath.Join(work, "src")
	if err := os.Mkdir(src, 0o700); err != nil {
		return result{}, err
	}
	budget := &desktopStageBudget{bytes: desktopStageMaxBytes, entries: desktopStageMaxEntries}
	if err := budget.copyTree(app, filepath.Join(src, desktopAppName)); err != nil {
		return result{}, fmt.Errorf("app snapshot: %w", err)
	}
	zip := filepath.Join(work, name)
	createArgs := append(append([]string{"-c", "-k"}, desktopDittoFlags...), "--keepParent", filepath.Join(src, desktopAppName), zip)
	if _, err := run(desktopDitto, createArgs, nil, work); err != nil {
		return result{}, fmt.Errorf("create ZIP: %w", err)
	}
	if info, err := os.Lstat(zip); err != nil || !info.Mode().IsRegular() || info.Size() > desktopStageMaxBytes {
		return result{}, errors.New("created ZIP is missing or too large")
	}
	extracted, err := desktopExtract(work, zip, run)
	if err != nil {
		return result{}, err
	}
	got, err := verifyDesktopPair(ctx, tag, digest, archive, extracted, repo, run)
	if err != nil {
		return result{}, fmt.Errorf("extracted ZIP: %w", err)
	}
	accepted, err := os.Open(zip)
	if err != nil {
		return result{}, err
	}
	defer accepted.Close()
	sum, err := desktopPublish(ctx, root, accepted, name)
	if err != nil {
		return result{}, err
	}
	got.DesktopZipSHA256 = map[string]string{name: sum}
	got.Desktop = desktopStagedPrefix + " " + got.Desktop
	return got, nil
}

// desktopExtract has ditto extract zip, with the flags it was created with,
// into a new "unpacked" directory of the private directory work, and returns
// the path of the only entry it may hold, kagikae.app.
func desktopExtract(work, zip string, run commandFunc) (string, error) {
	unpacked := filepath.Join(work, "unpacked")
	if err := os.Mkdir(unpacked, 0o700); err != nil {
		return "", err
	}
	extractArgs := append(append([]string{"-x", "-k"}, desktopDittoFlags...), zip, unpacked)
	if _, err := run(desktopDitto, extractArgs, nil, work); err != nil {
		return "", fmt.Errorf("extract ZIP: %w", err)
	}
	if entries, err := os.ReadDir(unpacked); err != nil || len(entries) != 1 || entries[0].Name() != desktopAppName {
		return "", fmt.Errorf("the ZIP must hold only %s", desktopAppName)
	}
	return filepath.Join(unpacked, desktopAppName), nil
}

// desktopOpenStaging opens the caller's existing staging directory as an
// os.Root and requires the opened directory to be the listed one, owned by the
// current user without group/other write. Those POSIX bits do not cover ACLs:
// the caller must trust the directory to be private. Lstat follows a symlink
// spelled with a trailing "/" or "/.", so those are removed first. Other
// elements, ".." included, are left for the kernel to resolve: a lexical clean
// would resolve ".." after a symlinked ancestor to another directory.
func desktopOpenStaging(staging string) (*os.Root, error) {
	staging = desktopTrimTrailing(staging)
	listed, err := os.Lstat(staging)
	if err != nil {
		return nil, fmt.Errorf("staging directory: %w", err)
	}
	if !listed.IsDir() {
		return nil, errors.New("the staging directory must be an existing directory")
	}
	root, err := os.OpenRoot(staging)
	if err != nil {
		return nil, fmt.Errorf("staging directory: %w", err)
	}
	pinned, err := root.Stat(".")
	if err == nil && (!os.SameFile(listed, pinned) || !desktopOwned(pinned)) {
		err = errors.New("the staging directory must be owned and writable only by the current user")
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// desktopTrimTrailing removes trailing "/" and "/." elements, keeping "/".
func desktopTrimTrailing(p string) string {
	for {
		switch {
		case strings.HasSuffix(p, "/."):
			p = p[:len(p)-1]
		case len(p) > 1 && strings.HasSuffix(p, "/"):
			p = p[:len(p)-1]
		default:
			return p
		}
	}
}

func desktopNameFree(root *os.Root, name string) error {
	if _, err := root.Lstat(name); err == nil {
		return fmt.Errorf("the staging directory already holds %s", name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// desktopPublish writes the accepted bytes of src into a fresh private
// subdirectory of root, syncs and closes the file, then links it to name
// without replacing an existing entry. It removes only its own file and
// subdirectory, and verifies that name is the file it wrote before reporting
// the SHA-256 of its bytes. A done ctx stops it before the link; after the
// link the complete, closed file stays published. A failed check after the link leaves name for inspection.
func desktopPublish(ctx context.Context, root *os.Root, src io.Reader, name string) (string, error) {
	nonce := make([]byte, 8)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	dir := desktopStagePrefix + hex.EncodeToString(nonce)
	if err := root.Mkdir(dir, 0o700); err != nil {
		return "", fmt.Errorf("staging subdirectory: %w", err)
	}
	defer root.Remove(dir)
	temp := path.Join(dir, name)
	defer root.Remove(temp)
	sum, written, err := desktopWriteFile(root, src, temp)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := root.Link(temp, name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("the staging directory already holds %s", name)
		}
		return "", fmt.Errorf("publish %s: %w", name, err)
	}
	placed, err := root.Lstat(name)
	if err != nil || !os.SameFile(placed, written) {
		return "", fmt.Errorf("could not verify the published %s; inspect it before use", name)
	}
	return sum, nil
}

// desktopWriteFile copies in to temp inside root and returns the SHA-256 of the
// written bytes and the closed file's identity.
func desktopWriteFile(root *os.Root, in io.Reader, temp string) (string, fs.FileInfo, error) {
	out, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", nil, err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, hash), io.LimitReader(in, desktopStageMaxBytes+1))
	if err == nil {
		err = out.Sync()
	}
	var info fs.FileInfo
	if err == nil {
		info, err = out.Stat()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", nil, fmt.Errorf("write %s: %w", path.Base(temp), err)
	}
	if info.Size() > desktopStageMaxBytes {
		return "", nil, fmt.Errorf("created %s is too large", path.Base(temp))
	}
	return hex.EncodeToString(hash.Sum(nil)), info, nil
}
