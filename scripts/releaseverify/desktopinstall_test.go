package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// installAppFixture is one release the stub curl serves: a signed or unsigned
// app ZIP, a CLI archive holding a stub kae, and the manifest naming both.
type installAppFixture struct {
	home, tmp, stubs, served, apps, bin string
}

// newInstallAppFixture builds the release under a temporary root. appName is
// the bundle the ZIP holds, signed unless unsigned; checksum replaces the ZIP's
// manifest line (nil keeps the true one).
func newInstallAppFixture(t *testing.T, appName string, unsigned bool, checksum func(zipName, digest string) string) installAppFixture {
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
	// The app: a script executable is enough for codesign and ditto.
	app := filepath.Join(root, "build", appName)
	if err := os.MkdirAll(filepath.Join(app, "Contents/MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	desktopWrite(t, filepath.Join(app, "Contents/Info.plist"), []byte(desktopPlist(desktopTag[1:], "")), 0o644)
	desktopWrite(t, filepath.Join(app, "Contents/MacOS/kagikae"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	if !unsigned {
		desktopRun(t, "/usr/bin/codesign", "--force", "--sign", "-", app)
	}
	zipName := desktopZipName(desktopTag)
	zipPath := filepath.Join(f.served, zipName)
	desktopRun(t, "/usr/bin/ditto", "-c", "-k", "--norsrc", "--noextattr", "--noacl", "--noqtn", "--keepParent", app, zipPath)
	// The CLI archive holds a stub kae that places itself for __install.
	desktopWrite(t, filepath.Join(root, "kae"), []byte("#!/bin/sh\n"+
		"case $1 in\n"+
		"__install) while [ \"$#\" -gt 0 ]; do [ \"$1\" != --destination ] || dest=$2; shift; done; /bin/cp \"$0\" \"$dest\" ;;\n"+
		"version) echo \"kae "+desktopTag+"\" ;;\n"+
		"esac\n"), 0o755)
	archive := "kae_" + desktopTag[1:] + "_darwin_arm64.tar.gz"
	desktopRun(t, "/usr/bin/tar", "-czf", filepath.Join(f.served, archive), "-C", root, "kae")
	read := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	zipLine := desktopDigest(read(zipPath)) + "  " + zipName + "\n"
	if checksum != nil {
		zipLine = checksum(zipName, desktopDigest(read(zipPath)))
	}
	manifest := desktopDigest(read(filepath.Join(f.served, archive))) + "  " + archive + "\n" + zipLine
	desktopWrite(t, filepath.Join(f.served, "checksums.txt"), []byte(manifest), 0o644)
	// Only this exact argv and release path are served.
	desktopWrite(t, filepath.Join(f.stubs, "curl"), []byte("#!/bin/sh\n"+
		"if [ \"$#\" != 7 ] || [ \"$1 $2 $3 $4 $5\" != \"--fail --location --silent --show-error --output\" ]; then echo \"unexpected curl argv: $*\" >&2; exit 2; fi\n"+
		"case $7 in\n"+
		"https://github.com/fixture/repo/releases/download/"+desktopTag+"/*) exec /bin/cp \"$SERVED/$(/usr/bin/basename \"$7\")\" \"$6\" ;;\n"+
		"*) echo \"unexpected URL $7\" >&2; exit 2 ;;\n"+
		"esac\n"), 0o755)
	// Like a browser download, extraction leaves the attribute on the app.
	desktopWrite(t, filepath.Join(f.stubs, "ditto"), []byte("#!/bin/sh\n"+
		"/usr/bin/ditto \"$@\" || exit\n"+
		"for last; do :; done\n"+
		"/usr/bin/xattr -w com.apple.quarantine \"0081;00000000;Safari;\" \"$last\"/*.app \"$last\"/*.app/Contents/Info.plist\n"), 0o755)
	return f
}

func (f installAppFixture) run(t *testing.T, args ...string) error {
	t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{"../install.sh", "--version", desktopTag, "--install-dir", f.bin}, args...)...)
	cmd.Env = []string{
		"PATH=" + f.stubs + ":/usr/bin:/bin:/usr/sbin", "HOME=" + f.home, "TMPDIR=" + f.tmp,
		"KAE_REPO=fixture/repo", "SERVED=" + f.served,
	}
	out, err := cmd.CombinedOutput()
	t.Logf("exit %v, output %q", err, out)
	return err
}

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
	f := newInstallAppFixture(t, "kagikae.app", false, nil)
	dest := filepath.Join(f.apps, "kagikae.app")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	desktopWrite(t, filepath.Join(dest, "old"), []byte("old"), 0o644)
	if err := f.run(t, "--with-app", "--app-dir", f.apps); err != nil {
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

// Contract: every refusal happens before the CLI is placed and leaves the app
// directory without a new app or a private directory.
func TestInstallScriptWithAppRefusals(t *testing.T) {
	skipUnlessAppleSilicon(t)
	for _, tc := range []struct {
		name     string
		app      string
		unsigned bool
		checksum func(zipName, digest string) string
		link     bool
	}{
		{name: "digest differs", app: "kagikae.app", checksum: func(z, _ string) string { return strings.Repeat("0", 64) + "  " + z + "\n" }},
		{name: "manifest without the ZIP", app: "kagikae.app", checksum: func(string, string) string { return "" }},
		{name: "ZIP holds another name", app: "other.app"},
		{name: "unsigned app", app: "kagikae.app", unsigned: true},
		{name: "symbolic link at the destination", app: "kagikae.app", link: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallAppFixture(t, tc.app, tc.unsigned, tc.checksum)
			if tc.link {
				if err := os.Symlink(f.home, filepath.Join(f.apps, "kagikae.app")); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.run(t, "--with-app", "--app-dir", f.apps); err == nil {
				t.Fatal("want a refusal")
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
