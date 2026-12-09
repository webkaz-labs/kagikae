package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	desktopDeclarationUsage = "usage: releaseverify --desktop-declaration /absolute/desktop-stage-result.json /absolute/existing-staging-directory"
	// desktopReceiptMaxBytes bounds the stage result read; a real one is under 2 KiB.
	desktopReceiptMaxBytes = 64 << 10
	desktopStagedPrefix    = "staged ZIP extracted and paired;"
)

// desktopDeclarationJob composes the version-pinned Desktop mise declaration
// from the JSON result of a successful --desktop-stage run and publishes it
// in the staging directory with the ZIP publication rules. The file is a
// staging output: mise must read it only after its SHA-256 matches an
// independently authenticated digest.
func desktopDeclarationJob(ctx context.Context, args []string) (result, int) {
	if len(args) != 2 || !filepath.IsAbs(args[0]) || !filepath.IsAbs(args[1]) {
		return result{Status: "failed", Reason: desktopDeclarationUsage}, 1
	}
	got, err := stageDesktopDeclaration(ctx, args[0], args[1])
	if err != nil {
		return result{Status: "failed", Tag: got.Tag, Reason: err.Error()}, 1
	}
	return got, 0
}

func stageDesktopDeclaration(ctx context.Context, receipt, staging string) (result, error) {
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	staged, err := readDesktopStageReceipt(receipt)
	if err != nil {
		return result{}, fmt.Errorf("stage result: %w", err)
	}
	tag := staged.Tag
	name := desktopDeclarationName(tag)
	root, err := desktopOpenStaging(staging)
	if err != nil {
		return result{Tag: tag}, err
	}
	defer root.Close()
	if err := desktopNameFree(root, name); err != nil {
		return result{Tag: tag}, err
	}
	work, err := os.MkdirTemp("", "kae-desktop-declaration-")
	if err != nil {
		return result{Tag: tag}, err
	}
	defer os.RemoveAll(work)
	src := filepath.Join(work, name)
	declaration := desktopDeclaration(tag, staged.DesktopZipSHA256[desktopZipName(tag)], staged.DesktopCLISHA256)
	if err := os.WriteFile(src, []byte(declaration), 0o600); err != nil {
		return result{Tag: tag}, err
	}
	sum, err := desktopPublish(ctx, root, src, name)
	if err != nil {
		return result{Tag: tag}, err
	}
	return result{
		Status: "success", Tag: tag, Archives: staged.Archives, ArchiveSHA256: staged.ArchiveSHA256,
		DesktopZipSHA256: staged.DesktopZipSHA256, DesktopCLISHA256: staged.DesktopCLISHA256,
		DesktopDeclarationSHA256: map[string]string{name: sum},
		Desktop:                  "declaration composed from the stage result; authenticate its SHA-256 independently before mise reads it",
	}, nil
}

func desktopDeclarationName(tag string) string { return "kagikae-desktop-" + tag[1:] + ".toml" }

// readDesktopStageReceipt accepts only the exact shape a successful
// --desktop-stage run prints: one darwin/arm64 archive, the ZIP of the same
// version and the bundled CLI digest, all distinct, and no field of another
// releaseverify mode.
func readDesktopStageReceipt(path string) (result, error) {
	in, err := os.OpenFile(path, desktopOpenFlags, 0)
	if err != nil {
		return result{}, err
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return result{}, errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(in, desktopReceiptMaxBytes+1))
	if err != nil {
		return result{}, err
	}
	if len(data) > desktopReceiptMaxBytes {
		return result{}, errors.New("too large")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r result
	if err := dec.Decode(&r); err != nil {
		return result{}, fmt.Errorf("malformed JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return result{}, errors.New("malformed JSON: data after the result")
	}
	return r, desktopStageReceiptValid(r)
}

func desktopStageReceiptValid(r result) error {
	if r.Status != "success" {
		return errors.New("not a successful result")
	}
	if _, err := archivesFor(r.Tag); err != nil {
		return err
	}
	if !strings.HasPrefix(r.Desktop, desktopStagedPrefix) {
		return errors.New("not a Desktop ZIP staging result")
	}
	if r.NativeVersion != "" || r.Installer != "" || r.Packslip != "" || r.Toolchain != nil || r.Consumer != "" || r.Reason != "" || r.DesktopDeclarationSHA256 != nil {
		return errors.New("holds fields of another releaseverify result")
	}
	native := archiveName(r.Tag, "darwin", "arm64")
	archive, ok := r.ArchiveSHA256[native]
	if !slices.Equal(r.Archives, []string{native}) || len(r.ArchiveSHA256) != 1 || !ok {
		return fmt.Errorf("expected only the %s archive", native)
	}
	zipName := desktopZipName(r.Tag)
	zip, ok := r.DesktopZipSHA256[zipName]
	if len(r.DesktopZipSHA256) != 1 || !ok {
		return fmt.Errorf("expected only the %s ZIP", zipName)
	}
	for _, d := range []string{archive, zip, r.DesktopCLISHA256} {
		if !desktopHexDigest(d) {
			return errors.New("each SHA-256 must be 64 lowercase hex characters")
		}
	}
	if archive == zip || archive == r.DesktopCLISHA256 || zip == r.DesktopCLISHA256 {
		return errors.New("the archive, ZIP and CLI SHA-256 values must differ")
	}
	return nil
}

// desktopDeclaration renders the declaration from validated values only: an
// explicit vX.Y.Z tag and lowercase hex digests, so no value needs quoting.
// The app goes to $HOME/Applications through the task's environment, and the
// task checks the bundled CLI digest before it executes that CLI.
func desktopDeclaration(tag, zipSHA256, cliSHA256 string) string {
	version := tag[1:]
	return fmt.Sprintf(`# kagikae Desktop %[1]s, composed by releaseverify --desktop-declaration from a
# Desktop ZIP staging result. This is a staging output, not distributed trust:
# let mise read it only after its SHA-256 matches an independently
# authenticated digest.

[env]
MISE_BREW_CASK_OPT_APPDIR = "{{env.HOME}}/Applications"

[bootstrap.packages]
"macos-app:kagikae" = { version = "%[1]s", url = "%[2]s%[3]s", sha256 = "%[4]s", artifact = "%[5]s" }

[tasks.install]
description = "Install kagikae Desktop %[1]s and place its bundled kae at ~/.local/bin/kae"
run = '''
set -eu
mise bootstrap packages apply macos-app:kagikae
kae="$MISE_BREW_CASK_OPT_APPDIR/%[5]s/Contents/Helpers/kae"
sum=$(/usr/bin/shasum -a 256 "$kae")
if [ "${sum%%%% *}" != "%[6]s" ]; then
  echo "kagikae: the installed bundled kae differs from the declared SHA-256; it was not run" >&2
  exit 1
fi
"$kae" __install --yes --source-kind release --expected-version %[7]s --expected-sha256 %[6]s --destination "$HOME/.local/bin/kae"
'''
`, version, releaseDownloadBase(tag), desktopZipName(tag), zipSHA256, desktopAppName, cliSHA256, tag)
}
