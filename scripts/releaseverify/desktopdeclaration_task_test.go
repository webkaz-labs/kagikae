package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// declarationTask parses a generated declaration as TOML and returns its
// install task script.
func declarationTask(t *testing.T, cli string) string {
	t.Helper()
	var parsed struct {
		Tasks map[string]struct{ Run string } `toml:"tasks"`
	}
	if _, err := toml.Decode(desktopDeclaration(desktopTag, declarationZipSHA, desktopDigest([]byte(cli))), &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed.Tasks["install"].Run
}

// Contract: the install task executes only a private copy whose bytes matched
// the declared CLI digest, even when the installed app changes after the
// check, and executes nothing when the copy or the check fails. Each run
// removes its private directory. A stub stands in for mise; the CLI fixtures
// only log how they were called.
func TestDesktopDeclarationTaskRunsOnlyTheVerifiedCopy(t *testing.T) {
	const verified = "#!/bin/sh\necho \"verified $0 $*\" >> \"$KAE_LOG\"\n"
	const other = "#!/bin/sh\necho \"other $0\" >> \"$KAE_LOG\"\n"
	const check = "  exit 1\nfi\n"
	for _, tc := range []struct {
		name, helper string
		// replace swaps the installed helper right after the digest check.
		replace bool
		wantOK  bool
	}{
		{name: "installed helper replaced after the check", helper: verified, replace: true, wantOK: true},
		{name: "helper with another digest", helper: other},
		{name: "helper missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home, tmp, stub := filepath.Join(root, "home"), filepath.Join(root, "tmp"), filepath.Join(root, "stub")
			apps := filepath.Join(home, "Applications")
			helper := filepath.Join(apps, "kagikae.app/Contents/Helpers/kae")
			for _, dir := range []string{filepath.Dir(helper), tmp, stub} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.helper != "" {
				desktopWrite(t, helper, []byte(tc.helper), 0o755)
			}
			desktopWrite(t, filepath.Join(stub, "mise"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
			// Linux has no /usr/bin/xattr; TestDesktopDeclarationTaskRemovesQuarantine
			// covers the real tool on macOS, so this test stubs it on every OS.
			xattr := filepath.Join(stub, "xattr")
			desktopWrite(t, xattr, []byte("#!/bin/sh\nexit 0\n"), 0o755)
			script := declarationTask(t, verified)
			if !strings.Contains(script, check) {
				t.Fatalf("no digest check in %q", script)
			}
			if !strings.Contains(script, "/usr/bin/xattr ") {
				t.Fatalf("no quarantine removal in %q", script)
			}
			script = strings.ReplaceAll(script, "/usr/bin/xattr ", xattr+" ")
			if tc.replace {
				script = strings.Replace(script, check, check+"/bin/cp \"$KAE_OTHER\" \"$MISE_BREW_CASK_OPT_APPDIR/kagikae.app/Contents/Helpers/kae\"\n", 1)
			}
			otherPath := filepath.Join(root, "other")
			desktopWrite(t, otherPath, []byte(other), 0o755)
			log := filepath.Join(root, "kae.log")
			cmd := exec.Command("/bin/sh", "-c", script)
			cmd.Env = []string{"PATH=" + stub + ":/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + tmp, "MISE_BREW_CASK_OPT_APPDIR=" + apps, "KAE_LOG=" + log, "KAE_OTHER=" + otherPath}
			out, err := cmd.CombinedOutput()
			ran, _ := os.ReadFile(log)
			t.Logf("exit %v, output %q, calls %q", err, out, ran)
			if left, _ := os.ReadDir(tmp); len(left) != 0 {
				t.Fatalf("private directory left: %v", left)
			}
			if !tc.wantOK {
				if err == nil || len(ran) != 0 {
					t.Fatalf("want refusal without execution, got %v and %q", err, ran)
				}
				return
			}
			if replaced, _ := os.ReadFile(helper); string(replaced) != other {
				t.Fatal("the installed helper was not replaced")
			}
			calls := strings.Split(strings.TrimSpace(string(ran)), "\n")
			want := " __install --yes --source-kind release --expected-version " + desktopTag + " --expected-sha256 " + desktopDigest([]byte(verified)) + " --destination " + home + "/.local/bin/kae"
			if err != nil || len(calls) != 1 || !strings.HasPrefix(calls[0], "verified "+tmp+"/kagikae-install.") || !strings.HasSuffix(calls[0], "/kae"+want) {
				t.Fatalf("want one verified private copy call, got %v and %q", err, calls)
			}
		})
	}
}

// Contract: the install task clears com.apple.quarantine from the whole placed
// app, the bundle root and nested files, with the real xattr, and changes no
// helper byte. A stub stands in for mise.
func TestDesktopDeclarationTaskRemovesQuarantine(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("xattr -dr com.apple.quarantine is the macOS tool")
	}
	const helperBody = "#!/bin/sh\nexit 0\n"
	root := t.TempDir()
	home, tmp, stub := filepath.Join(root, "home"), filepath.Join(root, "tmp"), filepath.Join(root, "stub")
	apps := filepath.Join(home, "Applications")
	app := filepath.Join(apps, "kagikae.app")
	helper := filepath.Join(app, "Contents/Helpers/kae")
	for _, dir := range []string{filepath.Dir(helper), tmp, stub} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	desktopWrite(t, helper, []byte(helperBody), 0o755)
	desktopWrite(t, filepath.Join(stub, "mise"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	setQuarantine(t, app, helper)
	cmd := exec.Command("/bin/sh", "-c", declarationTask(t, helperBody))
	cmd.Env = []string{"PATH=" + stub + ":/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + tmp, "MISE_BREW_CASK_OPT_APPDIR=" + apps}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("task failed: %v %s", err, out)
	}
	if quarantined(t, app, helper) {
		t.Fatal("the attribute is left on the app")
	}
	if got, _ := os.ReadFile(helper); string(got) != helperBody {
		t.Fatal("the helper bytes changed")
	}
}
