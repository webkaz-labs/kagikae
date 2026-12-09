package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const desktopBundleVerifier = "desktop/native/index/verify-bundle.sh"

// desktopPair checks a staged Desktop app against the darwin/arm64 CLI archive
// in an already verified release asset directory. The app's kae helper must be
// that archive's exact binary, every helper digest must be linked into the app,
// and the app must carry the release version without checkout-install
// metadata. Signing identity, notarization and the app's provenance are outside
// this check.
func desktopPair(ctx context.Context, args []string) (result, int) {
	if len(args) != 3 || !filepath.IsAbs(args[1]) || !filepath.IsAbs(args[2]) {
		return result{Status: "failed", Reason: "usage: releaseverify --desktop-pair vX.Y.Z /absolute/assets /absolute/app.app (from repository root)"}, 1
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
	got, err := verifyDesktopPair(tag, repo, args[1], args[2], run)
	if err != nil {
		return result{Status: "failed", Tag: tag, Reason: err.Error()}, 1
	}
	return got, 0
}

func verifyDesktopPair(tag, repo, dir, app string, run commandFunc) (result, error) {
	names, err := archivesFor(tag)
	if err != nil {
		return result{}, err
	}
	native := archiveName(tag, "darwin", "arm64")
	if !slices.Contains(names, native) {
		return result{}, errors.New("release has no darwin/arm64 archive")
	}
	if err := verifyArchives(dir, names); err != nil {
		return result{}, err
	}
	payload, err := readArchive(filepath.Join(dir, native), true)
	if err != nil {
		return result{}, err
	}
	work, err := os.MkdirTemp("", "kae-desktop-pair-")
	if err != nil {
		return result{}, err
	}
	defer os.RemoveAll(work)
	binary := filepath.Join(work, "kae")
	if err := os.WriteFile(binary, payload, 0o700); err != nil {
		return result{}, err
	}
	if _, err := run("bash", []string{desktopBundleVerifier, "--public", tag[1:], app, binary}, nil, repo); err != nil {
		var refused exitError
		if errors.As(err, &refused) && strings.TrimSpace(refused.stderr) != "" {
			return result{}, fmt.Errorf("%w: %s", err, strings.TrimSpace(refused.stderr))
		}
		return result{}, err
	}
	return result{
		Status: "success", Tag: tag, Archives: []string{native},
		Desktop: "bundled kae matches the archive binary; helper digests linked; release version without local install metadata",
	}, nil
}
