package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const desktopTag = "v0.25.0"

// desktopMachO compiles and ad-hoc signs a synthetic executable whose bytes
// carry the given strings. The fixtures never run.
func desktopMachO(t *testing.T, path string, strs ...string) []byte {
	t.Helper()
	var src strings.Builder
	src.WriteString("int main(void) { return 0; }\n")
	for i, s := range strs {
		fmt.Fprintf(&src, "__attribute__((used)) static const char fixture%d[] = %q;\n", i, s)
	}
	source := path + ".c"
	if err := os.WriteFile(source, []byte(src.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	desktopRun(t, "xcrun", "--sdk", "macosx", "clang", "-arch", "arm64", "-o", path, source)
	desktopRun(t, "/usr/bin/codesign", "--force", "--sign", "-", path)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func desktopRun(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func desktopPlist(version string, extra string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>kagikae</string>
<key>CFBundleIdentifier</key><string>dev.kagikae.fixture</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
` + extra + `</dict></plist>
`
}

type desktopCase struct {
	name string
	// app changes the bundle before signing; after changes it once signed.
	app, after func(t *testing.T, app string)
	plist      string
	version    string
	// archive replaces the archive's kae payload; unlinked omits the kae digest.
	archive  []byte
	unlinked bool
	tamper   bool
	want     string
}

// Contract: the Desktop pairing check accepts only a bundle whose kae helper is
// the darwin/arm64 archive's exact binary, with linked helper digests, the
// release version and no local install metadata.
func TestDesktopPairVerifiesStagedBundle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Desktop app check requires macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("synthetic app fixtures require the Apple SDK")
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	kae := desktopMachO(t, filepath.Join(tools, "kae"), "synthetic kae fixture")
	other := desktopMachO(t, filepath.Join(tools, "other"), "synthetic other kae fixture")
	index := desktopMachO(t, filepath.Join(tools, "index"), "synthetic index fixture")
	digest := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	write := func(t *testing.T, path string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []desktopCase{
		{name: "paired bundle"},
		{name: "absent kae helper", app: func(t *testing.T, app string) {
			_ = os.Remove(filepath.Join(app, "Contents/Helpers/kae"))
		}, want: "missing bundle helper: kae"},
		{name: "different CLI bytes", archive: other, want: "differs from the paired CLI"},
		{name: "unlinked kae digest", unlinked: true, want: "missing the digest for kae"},
		// codesign accepts a symlink that stays inside the bundle.
		{name: "symlinked kae helper", app: func(t *testing.T, app string) {
			helper := filepath.Join(app, "Contents/Helpers/kae")
			if err := os.Rename(helper, filepath.Join(app, "Contents/Helpers/codex-index-reader.kae")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("codex-index-reader.kae", helper); err != nil {
				t.Fatal(err)
			}
		}, want: "unexpected bundle helper: codex-index-reader.kae"},
		{name: "kae helper linked to another helper", app: func(t *testing.T, app string) {
			helper := filepath.Join(app, "Contents/Helpers/kae")
			_ = os.Remove(helper)
			if err := os.Symlink("codex-index-reader", helper); err != nil {
				t.Fatal(err)
			}
		}, want: "not a regular executable: kae"},
		{name: "symlinked helper directory", after: func(t *testing.T, app string) {
			helpers := filepath.Join(app, "Contents/Helpers")
			moved := filepath.Join(filepath.Dir(app), "Helpers")
			if err := os.Rename(helpers, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, helpers); err != nil {
				t.Fatal(err)
			}
		}, want: "symlinked bundle directory"},
		{name: "unexpected helper", app: func(t *testing.T, app string) {
			write(t, filepath.Join(app, "Contents/Helpers/extra"), index, 0o755)
		}, want: "unexpected bundle helper: extra"},
		{name: "local install metadata", plist: "<key>KagikaeLocalInstall</key><true/>\n", want: "KagikaeLocalInstall"},
		{name: "build machine root", plist: "<key>KagikaeXDGDataHome</key><string>/Users/fixture/data</string>\n", want: "KagikaeXDGDataHome"},
		{name: "version mismatch", version: "0.24.0", want: "does not match the CLI release 0.25.0"},
		{name: "helper changed after signing", after: func(t *testing.T, app string) {
			write(t, filepath.Join(app, "Contents/Helpers/kae"), other, 0o755)
		}, want: "nested code is modified"},
		{name: "archive changed after inspection", tamper: true, want: "checksum"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			app := filepath.Join(root, "kagikae.app")
			for _, dir := range []string{"Contents/MacOS", "Contents/Helpers"} {
				if err := os.MkdirAll(filepath.Join(app, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			version := tc.version
			if version == "" {
				version = desktopTag[1:]
			}
			write(t, filepath.Join(app, "Contents/Info.plist"), []byte(desktopPlist(version, tc.plist)), 0o644)
			write(t, filepath.Join(app, "Contents/Helpers/kae"), kae, 0o755)
			write(t, filepath.Join(app, "Contents/Helpers/codex-index-reader"), index, 0o755)
			linked := []string{digest(index)}
			if !tc.unlinked {
				linked = append(linked, digest(kae))
			}
			// The bundle signature covers the main executable.
			write(t, filepath.Join(app, "Contents/MacOS/kagikae"), desktopMachO(t, filepath.Join(root, "main"), linked...), 0o755)
			if tc.app != nil {
				tc.app(t, app)
			}
			desktopRun(t, "/usr/bin/codesign", "--force", "--sign", "-", app)
			if tc.after != nil {
				tc.after(t, app)
			}
			assets := filepath.Join(root, "assets")
			if err := os.Mkdir(assets, 0o700); err != nil {
				t.Fatal(err)
			}
			payload := kae
			if tc.archive != nil {
				payload = tc.archive
			}
			fixtureArchives(t, assets, desktopTag, "", payload)
			if tc.tamper {
				f, err := os.OpenFile(filepath.Join(assets, archiveName(desktopTag, "darwin", "arm64")), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = f.WriteString("x")
				_ = f.Close()
			}
			run := func(name string, args, env []string, cwd string) (string, error) {
				return commandContext(context.Background(), name, args, env, cwd)
			}
			got, err := verifyDesktopPair(desktopTag, repo, assets, app, run)
			if tc.name == "paired bundle" {
				if err != nil || got.Status != "success" || got.Desktop == "" {
					t.Fatalf("paired bundle refused: %+v, %v", got, err)
				}
				return
			}
			t.Logf("refusal: %v", err)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want refusal containing %q, got %+v, %v", tc.want, got, err)
			}
		})
	}
}
