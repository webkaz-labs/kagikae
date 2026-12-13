package cmd

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// isolateRootHome points HOME and the XDG roots at a fresh directory for a test
// that calls Root, and returns it.
func isolateRootHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	return home
}

// A command run from a directory deleted under it refuses at its entry, before
// it reads or writes anything, and names the cause; JSON mode is the command
// line's own (an argument after `--` belongs to the child).
func TestRootRefusesADeletedWorkingDirectory(t *testing.T) {
	home := isolateRootHome(t)
	gone := chdirTo(t, filepath.Join(t.TempDir(), "gone"))
	t.Setenv("PWD", gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	const message = "the current directory no longer exists"
	for _, tc := range []struct {
		args []string
		json bool
	}{
		{args: []string{"ls"}},
		{args: []string{"ls", "--json"}, json: true},
		{args: []string{"ls", "--format", "json"}, json: true},
		{args: []string{"run", "main", "--", "tool", "--json"}},
		// unpin's escape is for a directory kae cannot resolve, not a gone one.
		{args: []string{"unpin"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var code int
			var stdout, stderr string
			code, stdout, stderr = captureBoth(t, func() int { return root(tc.args, testNewApp) })
			if code == constants.ExitOK {
				t.Fatalf("exit %d, want a refusal", code)
			}
			var report errorReport
			isJSON := json.Unmarshal([]byte(stdout), &report) == nil
			switch {
			case tc.json && (!isJSON || report.OK || !strings.Contains(report.Message, message)):
				t.Fatalf("stdout %q, want a JSON refusal naming the directory", stdout)
			case !tc.json && (isJSON || !strings.Contains(stderr, message)):
				t.Fatalf("stdout %q stderr %q, want a text refusal naming the directory", stdout, stderr)
			}
		})
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("the refused command wrote under HOME: %v %v", entries, err)
	}
}

// Any other failure to resolve the directory refuses at the entry too, naming
// the cause, except for kae unpin, the escape hatch: it proceeds with the error,
// resolved once at the entry, so it removes the fragment without the pin lock
// and refuses --purge.
func TestRootRefusesAnUnresolvableDirectoryExceptForUnpin(t *testing.T) {
	isolateRootHome(t)
	chdirTo(t, t.TempDir())
	prev := resolveWorkDir
	resolves := 0
	resolveWorkDir = func() (string, error) {
		resolves++
		return "", &fs.PathError{Op: "getwd", Path: ".", Err: syscall.EACCES}
	}
	t.Cleanup(func() { resolveWorkDir = prev })

	code, stderr := captureStderr(t, func() int { return root([]string{"ls"}, testNewApp) })
	if code == constants.ExitOK || !strings.Contains(stderr, "resolve the current directory") || !strings.Contains(stderr, "permission denied") {
		t.Fatalf("ls with an unresolvable directory = %d %q, want a refusal naming the cause", code, stderr)
	}

	resolves = 0
	_, stderr = captureStderr(t, func() int { return root([]string{"unpin"}, testNewApp) })
	if !strings.Contains(stderr, "removing the fragment without the pin lock") {
		t.Fatalf("unpin with an unresolvable directory: %q, want its own escape path", stderr)
	}
	if resolves != 1 {
		t.Errorf("unpin resolved the directory %d times, want once at the entry", resolves)
	}
	code, stderr = captureStderr(t, func() int { return root([]string{"unpin", "--purge"}, testNewApp) })
	if code == constants.ExitOK || !strings.Contains(stderr, "for --purge") {
		t.Fatalf("unpin --purge = %d %q, want its own refusal", code, stderr)
	}
}
