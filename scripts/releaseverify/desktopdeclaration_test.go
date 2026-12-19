package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const (
	declarationArchive = "kae_0.25.0_darwin_arm64.tar.gz"
	declarationName    = "kagikae-desktop-0.25.0.toml"
)

var (
	declarationArchiveSHA = strings.Repeat("a", 64)
	declarationZipSHA     = strings.Repeat("b", 64)
	declarationCLISHA     = strings.Repeat("c", 64)
)

// declarationReceipt is the result shape a successful --desktop-stage prints.
func declarationReceipt() map[string]any {
	return map[string]any{
		"status": "success", "tag": desktopTag, "archives": []string{declarationArchive},
		"desktop":            "staged ZIP extracted and paired; consistency only",
		"archive_sha256":     map[string]string{declarationArchive: declarationArchiveSHA},
		"desktop_zip_sha256": map[string]string{desktopStagedZip: declarationZipSHA},
		"desktop_cli_sha256": declarationCLISHA,
	}
}

func writeReceipt(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stage.json")
	desktopWrite(t, path, data, 0o600)
	return path
}

func receiptJSON(t *testing.T, change func(map[string]any)) []byte {
	t.Helper()
	r := declarationReceipt()
	if change != nil {
		change(r)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Contract: a successful stage result yields exactly this version-pinned
// declaration: the fixed release origin, the ZIP digest for mise, and the
// bundled CLI digest checked before that CLI runs and again by
// __install --source-kind release --expected-version.
func TestDesktopDeclarationFromStageResult(t *testing.T) {
	staging := desktopStaging(t)
	got, code := desktopDeclarationJob(context.Background(), []string{writeReceipt(t, receiptJSON(t, nil)), staging})
	if code != 0 || got.Status != "success" {
		t.Fatalf("refused: %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(staging, declarationName))
	if err != nil {
		t.Fatal(err)
	}
	want := `# kagikae Desktop 0.25.0, composed by releaseverify --desktop-declaration from a
# Desktop ZIP staging result. This is a staging output, not distributed trust:
# let mise read it only after its SHA-256 matches an independently
# authenticated digest.

[env]
MISE_BREW_CASK_OPT_APPDIR = "{{env.HOME}}/Applications"

[bootstrap.packages]
"macos-app:kagikae" = { version = "0.25.0", url = "https://github.com/webkaz-labs/kagikae/releases/download/v0.25.0/kagikae-0.25.0.zip", sha256 = "` + declarationZipSHA + `", artifact = "kagikae.app" }

[tasks.install]
description = "Install kagikae Desktop 0.25.0 and place its bundled kae at ~/.local/bin/kae"
dir = "{{cwd}}"
run = '''
set -eu
mise bootstrap packages apply macos-app:kagikae
/usr/bin/xattr -dr com.apple.quarantine "$MISE_BREW_CASK_OPT_APPDIR/kagikae.app"
/bin/mkdir -p "$HOME/.local/bin"
work=
trap '[ -z "$work" ] || /bin/rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
work=$(/usr/bin/mktemp -d "${TMPDIR:-/tmp}/kagikae-install.XXXXXX")
(umask 077 && /bin/cp "$MISE_BREW_CASK_OPT_APPDIR/kagikae.app/Contents/Helpers/kae" "$work/kae")
sum=$(/usr/bin/shasum -a 256 < "$work/kae")
if [ "${sum%% *}" != "` + declarationCLISHA + `" ]; then
  echo "kagikae: the installed bundled kae differs from the declared SHA-256; it was not run" >&2
  exit 1
fi
"$work/kae" __install --yes --source-kind release --expected-version v0.25.0 --expected-sha256 ` + declarationCLISHA + ` --destination "$HOME/.local/bin/kae"
'''
`
	if string(data) != want {
		t.Fatalf("declaration:\n%s", data)
	}
	if got.DesktopDeclarationSHA256[declarationName] != desktopDigest(data) || got.DesktopZipSHA256[desktopStagedZip] != declarationZipSHA ||
		got.DesktopCLISHA256 != declarationCLISHA || got.ArchiveSHA256[declarationArchive] != declarationArchiveSHA {
		t.Fatalf("result digests: %+v", got)
	}
	if names := desktopStagingNames(t, staging); len(names) != 1 {
		t.Fatalf("staging holds %v", names)
	}
}

// Contract: a malformed result, one of another mode or version, or one whose
// digests are missing, malformed or swapped publishes nothing.
func TestDesktopDeclarationRefusesForeignResult(t *testing.T) {
	set := func(key string, value any) []byte {
		return receiptJSON(t, func(r map[string]any) { r[key] = value })
	}
	for _, tc := range []struct {
		name    string
		receipt []byte
		want    string
	}{
		{"not JSON", []byte("status: success"), "malformed JSON"},
		{"data after the result", append(receiptJSON(t, nil), []byte("{}")...), "after top-level value"},
		{"unknown field", set("signer", "x"), `unknown object member name "signer"`},
		{"duplicate member", []byte(strings.Replace(string(receiptJSON(t, nil)), "{", `{"status":"failed",`, 1)), `duplicate object member name "status"`},
		{"duplicate digest entry", []byte(strings.Replace(string(receiptJSON(t, nil)), `"archive_sha256":{`, `"archive_sha256":{"`+declarationArchive+`":"`+declarationZipSHA+`",`, 1)), "duplicate object member name"},
		{"member name in another case", []byte(strings.Replace(string(receiptJSON(t, nil)), `"status"`, `"STATUS"`, 1)), `unknown object member name "STATUS"`},
		{"explicit empty field of another mode", set("consumer", ""), `unknown object member name "consumer"`},
		{"explicit null field of another mode", set("toolchain", nil), `unknown object member name "toolchain"`},
		{"failed result", set("status", "failed"), "not a successful result"},
		{"pairing-only result", set("desktop", "consistency only: bundled kae equals the archive binary"), "not a Desktop ZIP staging result"},
		{"no tag", set("tag", ""), "expected explicit vX.Y.Z tag"},
		{"pre-release tag", set("tag", "v0.25.0-rc.1"), "expected explicit vX.Y.Z tag"},
		{"archive of another version", set("archive_sha256", map[string]string{"kae_0.24.0_darwin_arm64.tar.gz": declarationArchiveSHA}), "expected only the kae_0.25.0_darwin_arm64.tar.gz archive"},
		{"Linux archive", set("archives", []string{"kae_0.25.0_linux_arm64.tar.gz"}), "expected only the kae_0.25.0_darwin_arm64.tar.gz archive"},
		{"ZIP of another version", set("desktop_zip_sha256", map[string]string{"kagikae-0.24.0.zip": declarationZipSHA}), "expected only the kagikae-0.25.0.zip ZIP"},
		{"missing CLI digest", set("desktop_cli_sha256", ""), "64 lowercase hex"},
		{"uppercase ZIP digest", set("desktop_zip_sha256", map[string]string{desktopStagedZip: strings.Repeat("B", 64)}), "64 lowercase hex"},
		{"archive digest as CLI digest", set("desktop_cli_sha256", declarationArchiveSHA), "must differ"},
		{"declaration result", set("desktop_declaration_sha256", map[string]string{declarationName: declarationCLISHA}), `unknown object member name "desktop_declaration_sha256"`},
		{"over 64 KiB", append(receiptJSON(t, nil), []byte(strings.Repeat(" ", desktopReceiptMaxBytes))...), "too large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staging := desktopStaging(t)
			got, code := desktopDeclarationJob(context.Background(), []string{writeReceipt(t, tc.receipt), staging})
			if code != 1 || got.Status != "failed" || !strings.Contains(got.Reason, tc.want) {
				t.Fatalf("want refusal containing %q, got %d %+v", tc.want, code, got)
			}
			if names := desktopStagingNames(t, staging); len(names) != 0 {
				t.Fatalf("refusal left %v", names)
			}
		})
	}
}

// Contract: usage errors, a result path that is a link or not a regular file,
// and an occupied name refuse, keeping that entry.
func TestDesktopDeclarationEarlyRefusals(t *testing.T) {
	receipt := writeReceipt(t, receiptJSON(t, nil))
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(receipt, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(t.TempDir(), "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, fifo, filepath.Dir(receipt)} {
		if got, code := desktopDeclarationJob(context.Background(), []string{path, desktopStaging(t)}); code != 1 || !strings.HasPrefix(got.Reason, "stage result:") {
			t.Fatalf("%s: %d %+v", path, code, got)
		}
	}
	for _, args := range [][]string{nil, {receipt}, {"stage.json", desktopStaging(t)}, {receipt, "staging"}} {
		if got, code := desktopDeclarationJob(context.Background(), args); code != 1 || got.Reason != desktopDeclarationUsage {
			t.Fatalf("%v: %d %+v", args, code, got)
		}
	}
	staging := desktopStaging(t)
	desktopWrite(t, filepath.Join(staging, declarationName), []byte("earlier"), 0o600)
	got, code := desktopDeclarationJob(context.Background(), []string{receipt, staging})
	if code != 1 || !strings.Contains(got.Reason, "already holds "+declarationName) {
		t.Fatalf("occupied name: %d %+v", code, got)
	}
	if data, err := os.ReadFile(filepath.Join(staging, declarationName)); err != nil || string(data) != "earlier" {
		t.Fatalf("occupied name changed: %q, %v", data, err)
	}
}
