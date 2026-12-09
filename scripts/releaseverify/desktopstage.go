package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	desktopAppName    = "kagikae.app"
	desktopDitto      = "/usr/bin/ditto"
	desktopStageUsage = "usage: releaseverify --desktop-stage vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/kagikae.app /absolute/new-output-directory (from repository root)"
)

// desktopStage packages a trusted, already signed Desktop app as the release
// ZIP and keeps it only when its round trip passes the pairing check. It
// snapshots the app under the pairing budget, has ditto archive that snapshot
// and extract the result in the same private directory, and gives the extracted
// app to verifyDesktopPair. Only then does it create the new output directory
// holding kagikae-X.Y.Z.zip. ditto reads only the ZIP this run wrote, so the
// command is not a reader for ZIPs from elsewhere. Signing, notarization and
// publication remain separate steps.
func desktopStage(ctx context.Context, args []string) (result, int) {
	return desktopJob(ctx, args, 5, desktopStageUsage, func(repo string, run commandFunc) (result, error) {
		return verifyDesktopStage(args[0], args[1], args[2], args[3], args[4], repo, run)
	})
}

func desktopZipName(tag string) string { return "kagikae-" + tag[1:] + ".zip" }

func verifyDesktopStage(tag, digest, archive, app, out, repo string, run commandFunc) (result, error) {
	if err := desktopPairArgs(tag, digest, archive, app); err != nil {
		return result{}, err
	}
	if filepath.Base(app) != desktopAppName {
		return result{}, fmt.Errorf("the app must be named %s", desktopAppName)
	}
	if err := desktopOutputFree(out); err != nil {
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
	name := desktopZipName(tag)
	zip := filepath.Join(work, name)
	if _, err := run(desktopDitto, []string{"-c", "-k", "--norsrc", "--noextattr", "--noacl", "--keepParent", filepath.Join(src, desktopAppName), zip}, nil, work); err != nil {
		return result{}, fmt.Errorf("create ZIP: %w", err)
	}
	if info, err := os.Lstat(zip); err != nil || !info.Mode().IsRegular() || info.Size() > desktopStageMaxBytes {
		return result{}, errors.New("created ZIP is missing or too large")
	}
	unpacked := filepath.Join(work, "unpacked")
	if err := os.Mkdir(unpacked, 0o700); err != nil {
		return result{}, err
	}
	if _, err := run(desktopDitto, []string{"-x", "-k", "--norsrc", "--noextattr", "--noacl", zip, unpacked}, nil, work); err != nil {
		return result{}, fmt.Errorf("extract ZIP: %w", err)
	}
	if entries, err := os.ReadDir(unpacked); err != nil || len(entries) != 1 || entries[0].Name() != desktopAppName {
		return result{}, fmt.Errorf("the ZIP must hold only %s", desktopAppName)
	}
	got, err := verifyDesktopPair(tag, digest, archive, filepath.Join(unpacked, desktopAppName), repo, run)
	if err != nil {
		return result{}, fmt.Errorf("extracted ZIP: %w", err)
	}
	sum, err := desktopPublish(zip, out, name)
	if err != nil {
		return result{}, err
	}
	got.DesktopZipSHA256 = map[string]string{name: sum}
	got.Desktop = "staged ZIP extracted and paired; " + got.Desktop
	return got, nil
}

// desktopOutputFree requires a path that does not exist yet under an existing
// directory that only the current user can change.
func desktopOutputFree(out string) error {
	if _, err := os.Lstat(out); err == nil {
		return errors.New("the output directory must not exist yet")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent, err := os.Lstat(filepath.Dir(out))
	if err != nil {
		return fmt.Errorf("output parent: %w", err)
	}
	if !parent.IsDir() || !desktopOwned(parent) {
		return errors.New("the output parent must be a directory owned and writable only by the current user")
	}
	return nil
}

// desktopPublish creates the output directory and copies the accepted ZIP into
// it, removing both again on failure. It returns the SHA-256 of the copied
// bytes, which must equal the accepted ZIP's.
func desktopPublish(zip, out, name string) (sum string, err error) {
	want, err := desktopFileSHA256(zip)
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(out, 0o755); err != nil {
		return "", fmt.Errorf("create output directory: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(out)
		}
	}()
	in, err := os.Open(zip)
	if err != nil {
		return "", err
	}
	defer in.Close()
	dst, err := os.OpenFile(filepath.Join(out, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(dst, hash), in)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if sum = hex.EncodeToString(hash.Sum(nil)); sum != want {
		return "", errors.New("staged ZIP differs from the checked ZIP")
	}
	return sum, nil
}

func desktopFileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
