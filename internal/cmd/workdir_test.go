package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A command run from a directory deleted under it refuses at its entry, before
// it reads or writes anything, and names the cause; it does not resolve the
// directory again later or run a program elsewhere.
func TestRootRefusesADeletedWorkingDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	gone := chdirTo(t, filepath.Join(t.TempDir(), "gone"))
	t.Setenv("PWD", gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	const message = "the current directory no longer exists"

	code, stderr := captureStderr(t, func() int { return Root([]string{"ls"}) })
	if code == constants.ExitOK || !strings.Contains(stderr, message) {
		t.Fatalf("ls in a deleted directory = %d %q, want a refusal naming it", code, stderr)
	}
	code, stdout := captureStdout(t, func() int { return Root([]string{"ls", "--json"}) })
	var report errorReport
	if code == constants.ExitOK || json.Unmarshal([]byte(stdout), &report) != nil || report.OK || !strings.Contains(report.Message, message) {
		t.Fatalf("ls --json in a deleted directory = %d %q, want a JSON refusal naming it", code, stdout)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("the refused command wrote under HOME: %v %v", entries, err)
	}
}
