package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// installRelease holds the bytes of one fake release: an app ZIP and a CLI
// archive holding a stub kae. It is built once per app variant and shared by
// the cases that use it.
type installRelease struct {
	zip, archive []byte
}

// buildInstallRelease signs (unless unsigned) a script-executable bundle named
// appName, which is enough for codesign and ditto, and zips it as staging does.
func buildInstallRelease(t *testing.T, appName string, unsigned bool) installRelease {
	t.Helper()
	root := t.TempDir()
	app := filepath.Join(root, "build", appName)
	if err := os.MkdirAll(filepath.Join(app, "Contents/MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	desktopWrite(t, filepath.Join(app, "Contents/Info.plist"), []byte(desktopPlist(desktopTag[1:], "")), 0o644)
	desktopWrite(t, filepath.Join(app, "Contents/MacOS/kagikae"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	if !unsigned {
		desktopRun(t, "/usr/bin/codesign", "--force", "--sign", "-", app)
	}
	zipPath := filepath.Join(root, "app.zip")
	desktopRun(t, "/usr/bin/ditto", "-c", "-k", "--norsrc", "--noextattr", "--noacl", "--noqtn", "--keepParent", app, zipPath)
	// The stub kae places itself for __install.
	desktopWrite(t, filepath.Join(root, "kae"), []byte("#!/bin/sh\n"+
		"case $1 in\n"+
		"__install) while [ \"$#\" -gt 0 ]; do [ \"$1\" != --destination ] || dest=$2; shift; done; /bin/cp \"$0\" \"$dest\" ;;\n"+
		"version) echo \"kae "+desktopTag+"\" ;;\n"+
		"esac\n"), 0o755)
	archivePath := filepath.Join(root, "kae.tar.gz")
	desktopRun(t, "/usr/bin/tar", "-czf", archivePath, "-C", root, "kae")
	read := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return installRelease{zip: read(zipPath), archive: read(archivePath)}
}

// installAppOptions varies one fixture: zipLine replaces the ZIP's manifest
// line (nil keeps the true one), withoutZip serves no ZIP, stubs adds
// executables ahead of the system ones in PATH, by name, and minimalPath
// leaves PATH with only the stubs and the few tools the script needs before its
// OS check, and writes no ditto wrapper, so none of ditto, xattr and codesign is
// found.
type installAppOptions struct {
	zipLine     func(zipName, digest string) string
	withoutZip  bool
	stubs       map[string]string
	minimalPath bool
}

type installAppFixture struct {
	home, tmp, stubs, served, apps, bin, path string
}

func newInstallAppFixture(t *testing.T, rel installRelease, opts installAppOptions) installAppFixture {
	t.Helper()
	root := t.TempDir()
	f := installAppFixture{
		home: filepath.Join(root, "home"), tmp: filepath.Join(root, "tmp"), stubs: filepath.Join(root, "stubs"),
		served: filepath.Join(root, "served"), apps: filepath.Join(root, "apps"), bin: filepath.Join(root, "bin"),
	}
	for _, dir := range []string{f.home, f.tmp, f.stubs, f.served, f.apps} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	zipName := desktopZipName(desktopTag)
	archive := "kae_" + desktopTag[1:] + "_darwin_arm64.tar.gz"
	if !opts.withoutZip {
		desktopWrite(t, filepath.Join(f.served, zipName), rel.zip, 0o644)
	}
	desktopWrite(t, filepath.Join(f.served, archive), rel.archive, 0o644)
	zipLine := desktopDigest(rel.zip) + "  " + zipName + "\n"
	if opts.zipLine != nil {
		zipLine = opts.zipLine(zipName, desktopDigest(rel.zip))
	}
	desktopWrite(t, filepath.Join(f.served, "checksums.txt"), []byte(desktopDigest(rel.archive)+"  "+archive+"\n"+zipLine), 0o644)
	// Only this exact argv and release path are served.
	desktopWrite(t, filepath.Join(f.stubs, "curl"), []byte("#!/bin/sh\n"+
		"if [ \"$#\" != 7 ] || [ \"$1 $2 $3 $4 $5\" != \"--fail --location --silent --show-error --output\" ]; then echo \"unexpected curl argv: $*\" >&2; exit 2; fi\n"+
		"case $7 in\n"+
		"https://github.com/fixture/repo/releases/download/"+desktopTag+"/*) exec /bin/cp \"$SERVED/$(/usr/bin/basename \"$7\")\" \"$6\" ;;\n"+
		"*) echo \"unexpected URL $7\" >&2; exit 2 ;;\n"+
		"esac\n"), 0o755)
	// Like a browser download, extraction leaves the attribute on the app.
	if !opts.minimalPath {
		desktopWrite(t, filepath.Join(f.stubs, "ditto"), []byte("#!/bin/sh\n"+
			"/usr/bin/ditto \"$@\" || exit\n"+
			"for last; do :; done\n"+
			"/usr/bin/xattr -w com.apple.quarantine \""+desktopQuarantine+"\" \"$last\"/*.app \"$last\"/*.app/Contents/Info.plist\n"), 0o755)
	}
	for name, body := range opts.stubs {
		desktopWrite(t, filepath.Join(f.stubs, name), []byte(body), 0o755)
	}
	f.path = f.stubs + ":/usr/bin:/bin:/usr/sbin"
	if opts.minimalPath {
		for _, tool := range []string{"sed", "tar", "awk", "mktemp", "install", "shasum", "rm"} {
			for _, dir := range []string{"/usr/bin", "/bin"} {
				if _, err := os.Stat(filepath.Join(dir, tool)); err == nil {
					if err := os.Symlink(filepath.Join(dir, tool), filepath.Join(f.stubs, tool)); err != nil {
						t.Fatal(err)
					}
					break
				}
			}
		}
		f.path = f.stubs
	}
	return f
}

func (f installAppFixture) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{"../install.sh", "--version", desktopTag, "--install-dir", f.bin}, args...)...)
	cmd.Env = []string{
		"PATH=" + f.path, "HOME=" + f.home, "TMPDIR=" + f.tmp,
		"KAE_REPO=fixture/repo", "SERVED=" + f.served,
	}
	out, err := cmd.CombinedOutput()
	t.Logf("exit %v, output %q", err, out)
	return string(out), err
}

func skipUnlessAppleSilicon(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("--with-app supports only macOS on Apple Silicon")
	}
}

// Contract: --with-app installs the signed app from the release ZIP after
// checking its digest in checksums.txt. The placed app carries no quarantine
// attribute, still verifies, replaces an earlier app and leaves no private
// directory behind. A stub curl serves one release path and a ditto wrapper
// re-adds the attribute the way a download would.
func TestInstallScriptWithApp(t *testing.T) {
	skipUnlessAppleSilicon(t)
	f := newInstallAppFixture(t, buildInstallRelease(t, "kagikae.app", false), installAppOptions{})
	dest := filepath.Join(f.apps, "kagikae.app")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	desktopWrite(t, filepath.Join(dest, "old"), []byte("old"), 0o644)
	if _, err := f.run(t, "--with-app", "--app-dir", f.apps); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "old")); err == nil {
		t.Fatal("the earlier app was not replaced")
	}
	if quarantined(t, dest, filepath.Join(dest, "Contents/Info.plist")) {
		t.Fatal("the placed app still carries com.apple.quarantine")
	}
	desktopRun(t, "/usr/bin/codesign", "--verify", "--deep", "--strict", dest)
	if _, err := os.Stat(filepath.Join(f.bin, "kae")); err != nil {
		t.Fatalf("the CLI was not installed: %v", err)
	}
	if left, _ := os.ReadDir(f.tmp); len(left) != 0 {
		t.Fatalf("private directory left: %v", left)
	}
	if left, _ := os.ReadDir(f.apps); len(left) != 1 {
		t.Fatalf("the app directory holds %v", left)
	}
}

// Contract: a signal between the two renames that place the app restores the
// earlier app and leaves no stage. The stub mv ends the script by TERM in place
// of the second rename.
func TestInstallScriptWithAppSignalRestoresPrevious(t *testing.T) {
	skipUnlessAppleSilicon(t)
	f := newInstallAppFixture(t, buildInstallRelease(t, "kagikae.app", false), installAppOptions{stubs: map[string]string{
		"mv": "#!/bin/sh\ncase $1 in */.kagikae-install.*/kagikae.app) kill -TERM $PPID; exit 0 ;; esac\nexec /bin/mv \"$@\"\n",
	}})
	dest := filepath.Join(f.apps, "kagikae.app")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	desktopWrite(t, filepath.Join(dest, "old"), []byte("old"), 0o644)
	if _, err := f.run(t, "--with-app", "--app-dir", f.apps); err == nil {
		t.Fatal("want the signal to end the install")
	}
	if _, err := os.Stat(filepath.Join(dest, "old")); err != nil {
		t.Fatalf("the earlier app was not restored: %v", err)
	}
	// The CLI is placed before the app, so the stop leaves it installed: only
	// the app is restored.
	if _, err := os.Stat(filepath.Join(f.bin, "kae")); err != nil {
		t.Fatalf("the CLI placed before the app is gone: %v", err)
	}
	if left, _ := os.ReadDir(f.apps); len(left) != 1 {
		t.Fatalf("the app directory holds %v", left)
	}
}

// Contract: every refusal happens before the CLI is placed and leaves the app
// directory without a new app or a private directory.
func TestInstallScriptWithAppRefusals(t *testing.T) {
	skipUnlessAppleSilicon(t)
	signed := buildInstallRelease(t, "kagikae.app", false)
	other := buildInstallRelease(t, "other.app", false)
	unsigned := buildInstallRelease(t, "kagikae.app", true)
	uname := func(system, machine string) string {
		return "#!/bin/sh\ncase $1 in -s) echo " + system + " ;; -m) echo " + machine + " ;; esac\n"
	}
	for _, tc := range []struct {
		name string
		rel  installRelease
		opts installAppOptions
		link bool
		// appDirAlone passes --app-dir without --with-app.
		appDirAlone bool
		code        int
		want        string
	}{
		{name: "digest differs", rel: signed, opts: installAppOptions{zipLine: func(z, _ string) string { return strings.Repeat("0", 64) + "  " + z + "\n" }}, code: 1, want: "FAILED"},
		{name: "release without the ZIP", rel: signed, opts: installAppOptions{zipLine: func(string, string) string { return "" }, withoutZip: true}, code: 1, want: "checksum entry not found for kagikae-0.25.0.zip; v0.25.0 may not publish the Desktop app"},
		{name: "ZIP holds another name", rel: other, code: 1, want: "must hold only kagikae.app"},
		{name: "unsigned app", rel: unsigned, code: 1, want: "did not verify"},
		{name: "symbolic link at the destination", rel: signed, link: true, code: 1, want: "not a real directory"},
		{name: "Linux", rel: signed, opts: installAppOptions{stubs: map[string]string{"uname": uname("Linux", "arm64")}}, code: 1, want: "only macOS on Apple Silicon"},
		{name: "Intel macOS", rel: signed, opts: installAppOptions{stubs: map[string]string{"uname": uname("Darwin", "x86_64")}}, code: 1, want: "only macOS on Apple Silicon"},
		{name: "no ditto on a Linux PATH", rel: signed, opts: installAppOptions{minimalPath: true, stubs: map[string]string{"uname": uname("Linux", "arm64")}}, code: 1, want: "only macOS on Apple Silicon"},
		{name: "--app-dir without --with-app", rel: signed, appDirAlone: true, code: 2, want: "--app-dir requires --with-app"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallAppFixture(t, tc.rel, tc.opts)
			if tc.link {
				if err := os.Symlink(f.home, filepath.Join(f.apps, "kagikae.app")); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"--with-app", "--app-dir", f.apps}
			if tc.appDirAlone {
				args = []string{"--app-dir", f.apps}
			}
			out, err := f.run(t, args...)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != tc.code || !strings.Contains(out, tc.want) {
				t.Fatalf("want exit %d with %q, got %v and %q", tc.code, tc.want, err, out)
			}
			if _, err := os.Stat(filepath.Join(f.bin, "kae")); err == nil {
				t.Fatal("the CLI was installed")
			}
			want := 0
			if tc.link {
				want = 1
			}
			if left, _ := os.ReadDir(f.apps); len(left) != want {
				t.Fatalf("the app directory holds %v", left)
			}
			if left, _ := os.ReadDir(f.tmp); len(left) != 0 {
				t.Fatalf("private directory left: %v", left)
			}
		})
	}
}
