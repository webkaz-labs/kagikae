package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const desktopTag = "v0.25.0"

// desktopSDK skips without macOS or an installed macOS SDK; once the SDK is
// present, fixture build failures are fatal.
func desktopSDK(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the Desktop app check requires macOS")
	}
	out, err := exec.Command("xcrun", "--sdk", "macosx", "--show-sdk-path").Output()
	sdk := strings.TrimSpace(string(out))
	if err != nil || sdk == "" {
		t.Skip("synthetic app fixtures require the macOS SDK")
	}
	if info, err := os.Stat(sdk); err != nil || !info.IsDir() {
		t.Skip("synthetic app fixtures require the macOS SDK")
	}
}

// desktopMachO compiles and ad-hoc signs a synthetic executable whose bytes
// carry the given strings. The fixtures never run.
func desktopMachO(t *testing.T, path, arch string, strs ...string) []byte {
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
	desktopRun(t, "xcrun", "--sdk", "macosx", "clang", "-arch", arch, "-o", path, source)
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

func desktopWrite(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// desktopQuarantine is a browser-style quarantine value for the tests below.
const desktopQuarantine = "0081;00000000;Safari;"

// setQuarantine puts com.apple.quarantine on each path with the real xattr.
func setQuarantine(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		desktopRun(t, "/usr/bin/xattr", "-w", "com.apple.quarantine", desktopQuarantine, p)
	}
}

// quarantined reports whether any path carries com.apple.quarantine.
func quarantined(t *testing.T, paths ...string) bool {
	t.Helper()
	for _, p := range paths {
		out, err := exec.Command("/usr/bin/xattr", "-l", p).CombinedOutput()
		if err != nil {
			t.Fatalf("xattr -l %s: %v %s", p, err, out)
		}
		if strings.Contains(string(out), "com.apple.quarantine") {
			return true
		}
	}
	return false
}

func desktopDigest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// desktopFixture holds executables compiled once per test run.
type desktopFixture struct {
	repo, verifier           string
	kae, other, index, intel []byte
	mainLinked, mainUnlinked []byte
}

func newDesktopFixture(t *testing.T) desktopFixture {
	t.Helper()
	desktopSDK(t)
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	f := desktopFixture{repo: repo, verifier: filepath.Join(repo, desktopBundleVerifier)}
	// Reading the script makes it an input of the Go test cache.
	if _, err := os.ReadFile(f.verifier); err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	f.kae = desktopMachO(t, filepath.Join(tools, "kae"), "arm64", "synthetic kae fixture")
	f.other = desktopMachO(t, filepath.Join(tools, "other"), "arm64", "synthetic other kae fixture")
	f.index = desktopMachO(t, filepath.Join(tools, "index"), "arm64", "synthetic index fixture")
	f.intel = desktopMachO(t, filepath.Join(tools, "intel"), "x86_64", "synthetic Intel fixture")
	f.mainLinked = desktopMachO(t, filepath.Join(tools, "linked"), "arm64", desktopDigest(f.index), desktopDigest(f.kae))
	f.mainUnlinked = desktopMachO(t, filepath.Join(tools, "unlinked"), "arm64", desktopDigest(f.index))
	return f
}

// app writes and signs a bundle under root; change runs before signing.
func (f desktopFixture) app(t *testing.T, root, plist, version string, unlinked bool, change func(app string)) string {
	t.Helper()
	app := filepath.Join(root, "kagikae.app")
	for _, dir := range []string{"Contents/MacOS", "Contents/Helpers"} {
		if err := os.MkdirAll(filepath.Join(app, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if version == "" {
		version = desktopTag[1:]
	}
	desktopWrite(t, filepath.Join(app, "Contents/Info.plist"), []byte(desktopPlist(version, plist)), 0o644)
	desktopWrite(t, filepath.Join(app, "Contents/Helpers/kae"), f.kae, 0o755)
	desktopWrite(t, filepath.Join(app, "Contents/Helpers/codex-index-reader"), f.index, 0o755)
	main := f.mainLinked
	if unlinked {
		main = f.mainUnlinked
	}
	desktopWrite(t, filepath.Join(app, "Contents/MacOS/kagikae"), main, 0o755)
	if change != nil {
		change(app)
	}
	desktopRun(t, "/usr/bin/codesign", "--force", "--sign", "-", app)
	return app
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
	// replace rewrites the archive and its manifest after the digest is captured.
	replace bool
	// other names another archive; digest replaces the verified digest.
	other, digest string
	want          string
}

// Contract: from private snapshots of an archive matching a verified digest and
// an owned, link-free app, the Desktop pairing check accepts only a bundle
// whose kae helper is the archive's exact binary, whose helpers meet the
// runtime owner, mode and size rules, whose main executable contains each
// helper's SHA-256 literal, with the release version and no local install
// metadata.
func TestDesktopPairVerifiesStagedBundle(t *testing.T) {
	f := newDesktopFixture(t)
	chmod := func(rel string, mode os.FileMode) func(*testing.T, string) {
		return func(t *testing.T, app string) {
			p := filepath.Join(app, rel)
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Lstat(p); err != nil || info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid) != mode {
				t.Fatalf("fixture mode not applied: %v, %v", info.Mode(), err)
			}
		}
	}
	for _, tc := range []desktopCase{
		{name: "paired bundle"},
		{name: "absent kae helper", app: func(t *testing.T, app string) {
			_ = os.Remove(filepath.Join(app, "Contents/Helpers/kae"))
		}, want: "missing bundle helper: kae"},
		{name: "different CLI bytes", archive: f.other, want: "differs from the paired CLI"},
		{name: "Intel CLI in an Apple Silicon release", archive: f.intel, app: func(t *testing.T, app string) {
			desktopWrite(t, filepath.Join(app, "Contents/Helpers/kae"), f.intel, 0o755)
		}, want: "release helper must support arm64: kae"},
		{name: "Intel app executable in an Apple Silicon release", app: func(t *testing.T, app string) {
			desktopWrite(t, filepath.Join(app, "Contents/MacOS/kagikae"), f.intel, 0o755)
		}, want: "release executable must support arm64"},
		{name: "unlinked kae digest", unlinked: true, want: "main executable does not contain the SHA-256 literal of kae"},
		// Staging copies no links, including ones codesign accepts inside the bundle.
		{name: "symlinked kae helper", app: func(t *testing.T, app string) {
			helper := filepath.Join(app, "Contents/Helpers/kae")
			_ = os.Remove(helper)
			if err := os.Symlink("codex-index-reader", helper); err != nil {
				t.Fatal(err)
			}
		}, want: "app snapshot: entry is not a regular file or directory: Contents/Helpers/kae"},
		{name: "symlinked app", after: func(t *testing.T, app string) {
			moved := app + ".real"
			if err := os.Rename(app, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, app); err != nil {
				t.Fatal(err)
			}
		}, want: "app snapshot: the app is not a directory"},
		{name: "fifo in app", after: func(t *testing.T, app string) {
			if err := syscall.Mkfifo(filepath.Join(app, "Contents/Resources.fifo"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "app snapshot: entry is not a regular file or directory: Contents/Resources.fifo"},
		{name: "symlinked helper directory", after: func(t *testing.T, app string) {
			helpers := filepath.Join(app, "Contents/Helpers")
			moved := filepath.Join(filepath.Dir(app), "Helpers")
			if err := os.Rename(helpers, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, helpers); err != nil {
				t.Fatal(err)
			}
		}, want: "app snapshot: entry is not a regular file or directory: Contents/Helpers"},
		// Signatures do not seal file modes, so these originals stay signed.
		{name: "group-writable helper", after: chmod("Contents/Helpers/kae", 0o775), want: "app snapshot: file owner or mode is unsafe: Contents/Helpers/kae"},
		{name: "set-id helper", after: chmod("Contents/Helpers/codex-index-reader", 0o755|os.ModeSetuid), want: "app snapshot: file owner or mode is unsafe: Contents/Helpers/codex-index-reader"},
		{name: "helper without owner execute", after: chmod("Contents/Helpers/codex-index-reader", 0o644), want: "app snapshot: helper mode or size is unsafe: Contents/Helpers/codex-index-reader"},
		{name: "group-writable directory", after: chmod("Contents/Helpers", 0o775), want: "app snapshot: directory owner or mode is unsafe: Contents/Helpers"},
		{name: "oversized helper", after: func(t *testing.T, app string) {
			desktopWrite(t, filepath.Join(app, "Contents/Helpers/kagikae-topic-helper"), make([]byte, 16<<20+1), 0o755)
		}, want: "app snapshot: helper mode or size is unsafe: Contents/Helpers/kagikae-topic-helper"},
		{name: "unexpected helper", app: func(t *testing.T, app string) {
			desktopWrite(t, filepath.Join(app, "Contents/Helpers/extra"), f.index, 0o755)
		}, want: "unexpected bundle helper: extra"},
		{name: "local install metadata", plist: "<key>KagikaeLocalInstall</key><true/>\n", want: "KagikaeLocalInstall"},
		{name: "build machine root", plist: "<key>KagikaeXDGDataHome</key><string>/Users/fixture/data</string>\n", want: "KagikaeXDGDataHome"},
		{name: "version mismatch", version: "0.24.0", want: "does not match the CLI release 0.25.0"},
		{name: "helper changed after signing", after: func(t *testing.T, app string) {
			desktopWrite(t, filepath.Join(app, "Contents/Helpers/kae"), f.other, 0o755)
		}, want: "nested code is modified"},
		{name: "archive differs from the verified digest", tamper: true, want: "archive SHA-256 does not match the verified release digest"},
		{name: "archive and manifest replaced after the digest", replace: true, want: "archive SHA-256 does not match the verified release digest"},
		{name: "another platform archive", other: "linux", want: "expected the kae_0.25.0_darwin_arm64.tar.gz archive"},
		{name: "malformed digest", digest: "ABC", want: "64 lowercase hex"},
		{name: "non-hex digest", digest: strings.Repeat("g", 64), want: "64 lowercase hex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var change func(string)
			if tc.app != nil {
				change = func(app string) { tc.app(t, app) }
			}
			app := f.app(t, root, tc.plist, tc.version, tc.unlinked, change)
			if tc.after != nil {
				tc.after(t, app)
			}
			assets := filepath.Join(root, "assets")
			if err := os.Mkdir(assets, 0o700); err != nil {
				t.Fatal(err)
			}
			payload := f.kae
			if tc.archive != nil {
				payload = tc.archive
			}
			fixtureArchives(t, assets, desktopTag, "", payload)
			archive := filepath.Join(assets, archiveName(desktopTag, "darwin", "arm64"))
			verified, err := os.ReadFile(archive)
			if err != nil {
				t.Fatal(err)
			}
			sum := desktopDigest(verified)
			if tc.digest != "" {
				sum = tc.digest
			}
			if tc.replace {
				// A consistent new archive and manifest still differ from the captured digest.
				fixtureArchives(t, assets, desktopTag, "", f.other)
			}
			if tc.other != "" {
				archive = filepath.Join(assets, archiveName(desktopTag, tc.other, "amd64"))
			}
			if tc.tamper {
				file, err := os.OpenFile(archive, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = file.WriteString("x")
				_ = file.Close()
			}
			run := func(name string, args, env []string, cwd string) (string, error) {
				return commandContext(context.Background(), name, args, env, cwd)
			}
			got, err := verifyDesktopPair(context.Background(), desktopTag, sum, archive, app, f.repo, run)
			if tc.name == "paired bundle" {
				if err != nil || got.Status != "success" || !strings.HasPrefix(got.Desktop, "consistency only:") || got.ArchiveSHA256[archiveName(desktopTag, "darwin", "arm64")] != sum ||
					got.DesktopCLISHA256 != desktopDigest(f.kae) {
					t.Fatalf("paired bundle refused: %+v, %v", got, err)
				}
				return
			}
			t.Logf("refusal: %v", err)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want refusal containing %q, got %+v, %v", tc.want, got, err)
			}
			if strings.Contains(err.Error(), "kae-desktop-pair-") {
				t.Fatalf("refusal names the private copy: %v", err)
			}
		})
	}
}

// Contract: the bundle script itself refuses helpers that bundlehelper.Verify
// would refuse at runtime, so a snapshot cannot pass an unsafe helper.
func TestDesktopBundleScriptRefusesUnsafeHelpers(t *testing.T) {
	f := newDesktopFixture(t)
	binary := filepath.Join(t.TempDir(), "kae")
	desktopWrite(t, binary, f.kae, 0o700)
	for _, tc := range []struct {
		name   string
		helper string
		mode   os.FileMode
		data   []byte
	}{
		{name: "safe", helper: "kae", mode: 0o755},
		{name: "group-writable", helper: "kae", mode: 0o775},
		{name: "other-writable", helper: "codex-index-reader", mode: 0o757},
		// setgid is silently dropped when the file's group is not one of ours, as
		// under /tmp on macOS; setuid on an owned file always holds.
		{name: "set-id", helper: "kae", mode: 0o755 | os.ModeSetuid},
		{name: "not owner-executable", helper: "codex-index-reader", mode: 0o655},
		{name: "oversized", helper: "kagikae-topic-helper", mode: 0o755, data: make([]byte, 16<<20+1)},
		{name: "empty", helper: "kagikae-topic-helper", mode: 0o755, data: []byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := f.app(t, t.TempDir(), "", "", false, nil)
			helper := filepath.Join(app, "Contents/Helpers", tc.helper)
			if tc.data != nil {
				// Written after signing: the helper checks run before codesign.
				desktopWrite(t, helper, tc.data, 0o755)
			}
			if err := os.Chmod(helper, tc.mode); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Lstat(helper); err != nil || info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid) != tc.mode {
				t.Fatalf("fixture mode not applied: %v, %v", info.Mode(), err)
			}
			out, err := exec.Command("bash", f.verifier, "--public", desktopTag[1:], app, binary).CombinedOutput()
			if tc.name == "safe" {
				if err != nil {
					t.Fatalf("safe bundle refused: %v\n%s", err, out)
				}
				return
			}
			want := "bundle helper owner, mode or size is unsafe: " + tc.helper
			if err == nil || !strings.Contains(string(out), want) {
				t.Fatalf("want %q, got %v\n%s", want, err, out)
			}
		})
	}
}

// Contract: an entry that is a FIFO when opened is refused without waiting for
// a writer.
func TestDesktopSnapshotDoesNotBlockOnFIFO(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Desktop app check requires macOS")
	}
	dir := t.TempDir()
	fifo := filepath.Join(dir, "archive")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		b := &desktopStageBudget{bytes: 1 << 20, entries: 10}
		_, err := b.copyFile(fifo, filepath.Join(dir, "copy"))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("FIFO accepted: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("copy blocked on a FIFO")
	}
}

// Contract: a listed directory replaced by a FIFO is refused without waiting
// for a writer.
func TestDesktopSnapshotDoesNotBlockOnReplacedDirectory(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Desktop app check requires macOS")
	}
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	listed, err := os.Lstat(filepath.Join(src, "Contents"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "Contents")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(src, "Contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	done := make(chan error, 1)
	go func() {
		b := &desktopStageBudget{bytes: 1 << 20, entries: 10}
		done <- b.copyDir(root, "Contents", listed, filepath.Join(t.TempDir(), "copy"))
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Fatalf("replaced directory accepted: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("copy blocked on a replaced directory")
	}
}

// Contract: the snapshot reads directories in batches, stops at the entry
// budget before copying past it, refuses files beyond the byte budget, and
// returns the SHA-256 of the bytes it copied.
func TestDesktopSnapshotBudget(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Desktop app check requires macOS")
	}
	src := filepath.Join(t.TempDir(), "kagikae.app")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	const files = 3*desktopDirBatch + 1
	for i := range files {
		desktopWrite(t, filepath.Join(src, fmt.Sprintf("f%03d", i)), []byte("x"), 0o644)
	}
	count := func(dir string) int {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	all := filepath.Join(t.TempDir(), "all")
	if err := (&desktopStageBudget{bytes: 1 << 20, entries: files + 1}).copyTree(src, all); err != nil {
		t.Fatalf("budget for every entry refused: %v", err)
	}
	if got := count(all); got != files {
		t.Fatalf("copied %d of %d entries", got, files)
	}
	short := filepath.Join(t.TempDir(), "short")
	err := (&desktopStageBudget{bytes: 1 << 20, entries: 10}).copyTree(src, short)
	if err == nil || err.Error() != "too many entries" {
		t.Fatalf("entry budget not enforced: %v", err)
	}
	// The root takes one entry, so nine files fit before the tenth is refused.
	if got := count(short); got != 9 {
		t.Fatalf("copied %d entries past an exhausted budget", got)
	}

	data := []byte("synthetic archive bytes")
	archive := filepath.Join(t.TempDir(), "archive")
	desktopWrite(t, archive, data, 0o600)
	dst := t.TempDir()
	sum, err := (&desktopStageBudget{bytes: int64(len(data)), entries: 1}).copyFile(archive, filepath.Join(dst, "fits"))
	if err != nil || sum != desktopDigest(data) {
		t.Fatalf("digest %q, %v; want %s", sum, err, desktopDigest(data))
	}
	_, err = (&desktopStageBudget{bytes: int64(len(data)) - 1, entries: 1}).copyFile(archive, filepath.Join(dst, "large"))
	if err == nil || err.Error() != "input too large" {
		t.Fatalf("byte budget not enforced: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "large")); !os.IsNotExist(err) {
		t.Fatalf("oversized input was copied: %v", err)
	}
}

// desktopStageInputs builds the signed apps and the archive once for the
// stage tests; the stage only reads them.
type desktopStageInputs struct {
	paired, unpaired, archive, digest string
}

func newDesktopStageInputs(t *testing.T, f desktopFixture) desktopStageInputs {
	t.Helper()
	root := t.TempDir()
	in := desktopStageInputs{}
	for _, dir := range []string{"paired", "unpaired", "assets"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	in.paired = f.app(t, filepath.Join(root, "paired"), "", "", false, nil)
	in.unpaired = f.app(t, filepath.Join(root, "unpaired"), "", "", true, nil)
	assets := filepath.Join(root, "assets")
	fixtureArchives(t, assets, desktopTag, "", f.kae)
	in.archive = filepath.Join(assets, archiveName(desktopTag, "darwin", "arm64"))
	data, err := os.ReadFile(in.archive)
	if err != nil {
		t.Fatal(err)
	}
	in.digest = desktopDigest(data)
	return in
}

func desktopStaging(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "staging")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func desktopRealRun(name string, args, env []string, cwd string) (string, error) {
	return commandContext(context.Background(), name, args, env, cwd)
}

// desktopStagingNames lists the staging directory, which must hold no
// leftover private subdirectory after a run returns.
func desktopStagingNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

const desktopStagedZip = "kagikae-0.25.0.zip"

// Contract: the Desktop stage publishes kagikae-X.Y.Z.zip into the staging
// directory only after the pairing check accepts the tree extracted from that
// ZIP. A refusal publishes nothing new, keeps an existing entry and leaves no
// private subdirectory behind.
func TestDesktopStagePublishesOnlyPairedZip(t *testing.T) {
	f := newDesktopFixture(t)
	in := newDesktopStageInputs(t, f)
	// afterExtract runs once ditto has extracted the ZIP into dir.
	withExtract := func(afterExtract func(t *testing.T, dir, staging string)) func(*testing.T, string, context.CancelFunc) commandFunc {
		return func(t *testing.T, staging string, _ context.CancelFunc) commandFunc {
			return func(name string, args, env []string, cwd string) (string, error) {
				out, err := desktopRealRun(name, args, env, cwd)
				if err == nil && name == desktopDitto && args[0] == "-x" {
					afterExtract(t, args[len(args)-1], staging)
				}
				return out, err
			}
		}
	}
	for _, tc := range []struct {
		name     string
		unpaired bool
		run      func(*testing.T, string, context.CancelFunc) commandFunc
		// kept is the content an occupied ZIP name must keep.
		kept string
		want string
	}{
		{name: "paired app"},
		{name: "unpaired app", unpaired: true, want: "extracted ZIP: bash failed: exit status 1: main executable does not contain the SHA-256 literal of kae"},
		// The original app stays valid, so only a check of the extracted tree refuses.
		{name: "helpers removed after extraction", run: withExtract(func(t *testing.T, dir, _ string) {
			if err := os.RemoveAll(filepath.Join(dir, "kagikae.app/Contents/Helpers")); err != nil {
				t.Fatal(err)
			}
		}), want: "extracted ZIP: bash failed: exit status 1: missing or symlinked bundle directory: kagikae.app/Contents/Helpers"},
		{name: "extra entry beside the extracted app", run: withExtract(func(t *testing.T, dir, _ string) {
			desktopWrite(t, filepath.Join(dir, "extra"), nil, 0o600)
		}), want: "the ZIP must hold only kagikae.app"},
		// The name is taken after the early check, so only the link refuses.
		{name: "name taken before publication", run: withExtract(func(t *testing.T, _, staging string) {
			desktopWrite(t, filepath.Join(staging, desktopStagedZip), []byte("earlier"), 0o600)
		}), kept: "earlier", want: "the staging directory already holds kagikae-0.25.0.zip"},
		// An interrupt after the pairing check accepts stops before the link.
		{name: "interrupted after pairing", run: func(t *testing.T, _ string, cancel context.CancelFunc) commandFunc {
			return func(name string, args, env []string, cwd string) (string, error) {
				out, err := desktopRealRun(name, args, env, cwd)
				if err == nil && name == "bash" {
					cancel()
				}
				return out, err
			}
		}, want: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staging := desktopStaging(t)
			app := in.paired
			if tc.unpaired {
				app = in.unpaired
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run := desktopRealRun
			if tc.run != nil {
				run = tc.run(t, staging, cancel)
			}
			got, err := verifyDesktopStage(ctx, desktopTag, in.digest, in.archive, app, staging, f.repo, run)
			names := desktopStagingNames(t, staging)
			if tc.want == "" {
				if err != nil || got.Status != "success" || !strings.HasPrefix(got.Desktop, "staged ZIP extracted and paired;") {
					t.Fatalf("paired app refused: %+v, %v", got, err)
				}
				if len(names) != 1 || names[0] != desktopStagedZip {
					t.Fatalf("staging holds %v", names)
				}
				zip, err := os.ReadFile(filepath.Join(staging, desktopStagedZip))
				if err != nil || got.DesktopZipSHA256[desktopStagedZip] != desktopDigest(zip) {
					t.Fatalf("reported %v for the staged ZIP, %v", got.DesktopZipSHA256, err)
				}
				// The stage result as printed is the declaration input.
				printed, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				out := desktopStaging(t)
				declared, code := desktopDeclarationJob(context.Background(), []string{writeReceipt(t, printed), out})
				declaration, err := os.ReadFile(filepath.Join(out, declarationName))
				if code != 0 || err != nil || string(declaration) != desktopDeclaration(desktopTag, desktopDigest(zip), desktopDigest(f.kae)) {
					t.Fatalf("declaration from the stage result: %d %+v, %v", code, declared, err)
				}
				return
			}
			t.Logf("refusal: %v", err)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want refusal containing %q, got %+v, %v", tc.want, got, err)
			}
			if tc.kept != "" {
				if data, err := os.ReadFile(filepath.Join(staging, desktopStagedZip)); err != nil || string(data) != tc.kept {
					t.Fatalf("occupied name changed: %q, %v", data, err)
				}
				names = names[:0]
				for _, n := range desktopStagingNames(t, staging) {
					if n != desktopStagedZip {
						names = append(names, n)
					}
				}
			}
			if len(names) != 0 {
				t.Fatalf("refused stage left %v", names)
			}
		})
	}
}

// Contract: of two concurrent publications of accepted ZIPs exactly one
// links the name, and the published bytes are the winner's. The real round
// trip and a name taken after extraction are TestDesktopStagePublishesOnlyPairedZip.
func TestDesktopPublishConcurrentRunsPublishOnce(t *testing.T) {
	staging := desktopStaging(t)
	root, err := desktopOpenStaging(staging)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	type outcome struct {
		payload, sum string
		err          error
	}
	results := make(chan outcome, 2)
	for _, payload := range []string{"first accepted ZIP", "second accepted ZIP"} {
		go func() {
			sum, err := desktopPublish(context.Background(), root, strings.NewReader(payload), desktopStagedZip)
			results <- outcome{payload, sum, err}
		}()
	}
	var won []outcome
	for range 2 {
		o := <-results
		if o.err == nil {
			won = append(won, o)
		} else if !strings.Contains(o.err.Error(), "the staging directory already holds kagikae-0.25.0.zip") {
			t.Fatalf("unexpected refusal: %v", o.err)
		}
	}
	if len(won) != 1 {
		t.Fatalf("want one published run, got %d", len(won))
	}
	zip, err := os.ReadFile(filepath.Join(staging, desktopStagedZip))
	if err != nil || string(zip) != won[0].payload || won[0].sum != desktopDigest(zip) {
		t.Fatalf("published ZIP is not the winner's: %q, %v", zip, err)
	}
	if names := desktopStagingNames(t, staging); len(names) != 1 {
		t.Fatalf("staging holds %v", names)
	}
}

// Contract: only trailing "/" and "/." are trimmed; ".." after a symlinked
// ancestor resolves as the kernel resolves it, not lexically to a sibling.
func TestDesktopOpenStagingResolvesDotDotThroughSymlink(t *testing.T) {
	root := t.TempDir()
	resolved := filepath.Join(root, "real", "staging")
	lexical := filepath.Join(root, "staging")
	for _, dir := range []string{filepath.Join(root, "real", "inner"), resolved, lexical} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "real", "inner"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(resolved)
	if err != nil {
		t.Fatal(err)
	}
	for _, spelled := range []string{"/link/../staging", "/link/../staging/", "/link/../staging/."} {
		opened, err := desktopOpenStaging(root + spelled)
		if err != nil {
			t.Fatalf("%s: %v", spelled, err)
		}
		got, err := opened.Stat(".")
		opened.Close()
		if err != nil || !os.SameFile(got, want) {
			t.Fatalf("%s opened another directory than %s: %v", spelled, resolved, err)
		}
	}
}

// Contract: refusals that need no app content happen before any input is
// read, so these cases use unbuilt paths.
func TestDesktopStageEarlyRefusals(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, archiveName(desktopTag, "darwin", "arm64"))
	app := filepath.Join(root, "kagikae.app")
	digest := strings.Repeat("a", 64)
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(root, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	occupied := filepath.Join(root, "occupied")
	if err := os.Mkdir(occupied, 0o700); err != nil {
		t.Fatal(err)
	}
	desktopWrite(t, filepath.Join(occupied, desktopStagedZip), []byte("earlier"), 0o600)
	link := filepath.Join(root, "link")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	interrupted, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name, app, staging, want string
		ctx                      context.Context
	}{
		{name: "other app name", app: filepath.Join(root, "other.app"), staging: private, want: "the app must be named kagikae.app"},
		{name: "missing staging directory", staging: filepath.Join(root, "absent"), want: "staging directory: lstat"},
		{name: "symlinked staging directory", staging: link, want: "the staging directory must be an existing directory"},
		{name: "symlinked staging directory with a trailing slash", staging: link + "/", want: "the staging directory must be an existing directory"},
		{name: "symlinked staging directory with a trailing dot", staging: link + "/.", want: "the staging directory must be an existing directory"},
		{name: "shared staging directory", staging: shared, want: "the staging directory must be owned and writable only by the current user"},
		{name: "existing ZIP name", staging: occupied, want: "the staging directory already holds kagikae-0.25.0.zip"},
		{name: "interrupted before work", staging: private, ctx: interrupted, want: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.app == "" {
				tc.app = app
			}
			run := func(name string, _, _ []string, _ string) (string, error) {
				t.Fatalf("ran %s before refusing", name)
				return "", nil
			}
			if tc.ctx == nil {
				tc.ctx = context.Background()
			}
			_, err := verifyDesktopStage(tc.ctx, desktopTag, digest, archive, tc.app, tc.staging, root, run)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want refusal containing %q, got %v", tc.want, err)
			}
		})
	}
	if data, err := os.ReadFile(filepath.Join(occupied, desktopStagedZip)); err != nil || string(data) != "earlier" {
		t.Fatalf("existing ZIP name changed: %q, %v", data, err)
	}
	for _, args := range [][]string{
		{desktopTag, digest, archive, app},
		{desktopTag, digest, archive, app, "relative"},
	} {
		if got, code := desktopStage(context.Background(), args); code != 1 || got.Reason != desktopStageUsage {
			t.Fatalf("%v: want usage, got %+v, %d", args, got, code)
		}
	}
}
