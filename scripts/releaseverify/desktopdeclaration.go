package main

import (
	"context"
	jsonv2 "encoding/json/v2"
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
	declaration := desktopDeclaration(tag, staged.DesktopZipSHA256[desktopZipName(tag)], staged.DesktopCLISHA256)
	sum, err := desktopPublish(ctx, root, strings.NewReader(declaration), name)
	if err != nil {
		return result{Tag: tag}, err
	}
	return result{
		Status: resultSuccess, Tag: tag, Archives: staged.Archives, ArchiveSHA256: staged.ArchiveSHA256,
		DesktopZipSHA256: staged.DesktopZipSHA256, DesktopCLISHA256: staged.DesktopCLISHA256,
		DesktopDeclarationSHA256: map[string]string{name: sum},
		Desktop:                  desktopDeclaredPrefix + " authenticate its SHA-256 independently before mise reads it",
	}, nil
}

func desktopDeclarationName(tag string) string { return "kagikae-desktop-" + tag[1:] + ".toml" }

// desktopDeclaredPrefix begins the desktop field of a declaration result; the
// launcher reader requires it.
const desktopDeclaredPrefix = "declaration composed from the stage result;"

// desktopStageWire holds the only members a successful --desktop-stage result
// carries. A member of another releaseverify result is unknown here, so it is
// refused even when explicitly empty or null.
type desktopStageWire struct {
	Status           string            `json:"status"`
	Tag              string            `json:"tag"`
	Archives         []string          `json:"archives"`
	Desktop          string            `json:"desktop"`
	ArchiveSHA256    map[string]string `json:"archive_sha256"`
	DesktopZipSHA256 map[string]string `json:"desktop_zip_sha256"`
	DesktopCLISHA256 string            `json:"desktop_cli_sha256"`
}

// readDesktopStageReceipt accepts only the exact shape a successful
// --desktop-stage run prints: one darwin/arm64 archive, the ZIP of the same
// version and the bundled CLI digest, all distinct. encoding/json/v2 matches
// member names exactly and refuses duplicate names, unknown members and data
// after the object. The content is a trusted input: this check catches a wrong
// or edited file, not a forged one.
func readDesktopStageReceipt(path string) (desktopStageWire, error) {
	var r desktopStageWire
	if err := readDesktopResult(path, &r); err != nil {
		return desktopStageWire{}, err
	}
	return r, desktopStageReceiptValid(r, desktopStagedPrefix, "not a Desktop ZIP staging result")
}

// readDesktopResult decodes one releaseverify result file into wire, refusing
// a link, a file that is not regular, more than desktopReceiptMaxBytes and any
// member wire does not name.
func readDesktopResult(path string, wire any) error {
	in, err := os.OpenFile(path, desktopOpenFlags, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	data, err := desktopReadOpened(in, desktopReceiptMaxBytes)
	if err != nil {
		return err
	}
	if err := jsonv2.Unmarshal(data, wire, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("malformed JSON: %w", err)
	}
	return nil
}

// desktopReadOpened reads a file its caller opened without following a link:
// it must be regular and hold at most limit bytes.
func desktopReadOpened(in *os.File, limit int64) ([]byte, error) {
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("too large")
	}
	return data, nil
}

// desktopStageReceiptValid checks the members a staging result and the
// declaration composed from it share; prefix names the mode that printed it.
func desktopStageReceiptValid(r desktopStageWire, prefix, wrongMode string) error {
	if r.Status != resultSuccess {
		return errors.New("not a successful result")
	}
	if _, err := archivesFor(r.Tag); err != nil {
		return err
	}
	if !strings.HasPrefix(r.Desktop, prefix) {
		return errors.New(wrongMode)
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
// The app goes to $HOME/Applications through the task's environment. The task
// runs in the directory mise was started from, not the global configuration's
// root (the home directory), so the package step finds no project
// configuration when started from a directory that holds only this file. The task
// copies the bundled CLI into a private directory, checks that copy's digest
// and executes only the copy, so a replacement of the installed app after the
// check cannot change what runs; __install then checks its own bytes again.
// The task removes com.apple.quarantine from the placed app itself, because
// the app is ad-hoc signed and not notarized and must not depend on mise
// stripping the attribute. The attribute is outside the signed content.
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
dir = "{{cwd}}"
run = '''
set -eu
mise bootstrap packages apply macos-app:kagikae
/usr/bin/xattr -dr com.apple.quarantine "$MISE_BREW_CASK_OPT_APPDIR/%[5]s"
/bin/mkdir -p "$HOME/.local/bin"
work=
trap '[ -z "$work" ] || /bin/rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
work=$(/usr/bin/mktemp -d "${TMPDIR:-/tmp}/kagikae-install.XXXXXX")
(umask 077 && /bin/cp "$MISE_BREW_CASK_OPT_APPDIR/%[5]s/Contents/Helpers/kae" "$work/kae")
sum=$(/usr/bin/shasum -a 256 < "$work/kae")
if [ "${sum%%%% *}" != "%[6]s" ]; then
  echo "kagikae: the installed bundled kae differs from the declared SHA-256; it was not run" >&2
  exit 1
fi
"$work/kae" __install --yes --source-kind release --expected-version %[7]s --expected-sha256 %[6]s --destination "$HOME/.local/bin/kae"
'''
`, version, releaseDownloadBase(tag), desktopZipName(tag), zipSHA256, desktopAppName, cliSHA256, tag)
}
