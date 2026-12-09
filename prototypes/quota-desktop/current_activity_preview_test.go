package main

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
)

func TestResolveCurrentCallerUsesOnlySuppliedUnambiguousContext(t *testing.T) {
	for _, tc := range []struct {
		name      string
		env       map[string]string
		fallback  string
		homeError bool
		want      currentactivity.Config
	}{
		{name: "matching", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "CODEX_HOME": "/synthetic/codex"}, want: currentactivity.Config{SessionID: "current-1", Store: "/synthetic/codex"}},
		{name: "session-only", env: map[string]string{"CODEX_SESSION_ID": "current-1", "HOME": "/synthetic"}},
		{name: "thread-only", env: map[string]string{"CODEX_THREAD_ID": "current-1", "HOME": "/synthetic"}},
		{name: "conflict", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "other", "HOME": "/synthetic"}},
		{name: "missing", env: map[string]string{"HOME": "/synthetic"}},
		{name: "invalid-id", env: map[string]string{"CODEX_SESSION_ID": "../private", "CODEX_THREAD_ID": "../private", "HOME": "/synthetic"}},
		{name: "home-default", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "HOME": "/synthetic"}, want: currentactivity.Config{SessionID: "current-1", Store: "/synthetic/.codex"}},
		{name: "system-home-default", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1"}, fallback: "/synthetic", want: currentactivity.Config{SessionID: "current-1", Store: "/synthetic/.codex"}},
		{name: "home-error", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1"}, homeError: true},
		{name: "empty-explicit-store", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "CODEX_HOME": "", "HOME": "/synthetic"}},
		{name: "unclean-store", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "CODEX_HOME": "/synthetic/../codex", "HOME": "/synthetic"}},
		{name: "relative-store", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "CODEX_HOME": "codex", "HOME": "/synthetic"}},
		{name: "unsafe-store", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "CODEX_HOME": "/synthetic/\nprivate", "HOME": "/synthetic"}},
		{name: "empty-home", env: map[string]string{"CODEX_SESSION_ID": "current-1", "CODEX_THREAD_ID": "current-1", "HOME": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveCurrentCaller(func(key string) (string, bool) { value, ok := tc.env[key]; return value, ok }, func() (string, error) {
				if tc.homeError {
					return "", errors.New("synthetic")
				}
				return tc.fallback, nil
			})
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestActivityCurrentRejectsMixedEntriesBeforeIO(t *testing.T) {
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	for _, flag := range []string{"--activity-demo", "--activity-demo=", "--activity-demo=false", "--kae-binary=", "--kae-binary=/synthetic/kae", "--render=", "--render=/synthetic/image.png", "--render-view=overview", "--render-view=", "--summary-helper=", "--summary-helper=/synthetic/helper", "--luna-codex=/synthetic/codex"} {
		t.Run(flag, func(t *testing.T) {
			os.Args = []string{"quota-desktop", "--activity-current", flag}
			if code := run("en"); code != 2 {
				t.Fatal("mixed entry accepted", flag, code)
			}
		})
	}
}

func TestActivityCurrentProjectRejectsInvalidAndOtherEntryArguments(t *testing.T) {
	for _, args := range [][]string{
		{"--activity-current", "--activity-current-project="},
		{"--activity-current", "--activity-current-project=code/side-project"},
		{"--activity-current", "--activity-current-project=/code/../side-project"},
		{"--activity-current", "--activity-current-project=/"},
		{"--activity-current-project=/code/side-project", "--activity-demo"},
		{"--activity-current-project=/code/side-project", "--render=/synthetic/image.png"},
		{"--activity-current-project=/code/side-project", "--claude-parent-pilot"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if got := runPrototype("en", args, nil, nil); got != 2 {
				t.Fatal("invalid or unrelated project argument did not fail before source IO", got)
			}
		})
	}
}

func TestGuardedLunaRequiresAnExplicitStandaloneCaller(t *testing.T) {
	const codex = "--activity-current-luna-codex=/synthetic/codex"
	const catalog = "--activity-current-luna-catalog=/synthetic/models.json"
	t.Setenv("CODEX_SESSION_ID", "synthetic-session")
	t.Setenv("CODEX_THREAD_ID", "different-session")
	for _, args := range [][]string{
		{codex, catalog},
		{"--activity-demo", codex, catalog},
		{"--activity-current", codex},
		{"--activity-current", catalog},
		{"--activity-current", "--activity-current-luna-codex=codex", catalog},
		{"--activity-current", codex, catalog, "--render=/synthetic/image.png"},
		{"--activity-current", codex, catalog},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if got := runPrototype("en", args, nil, nil); got != 2 {
				t.Fatalf("invalid guarded Luna entry accepted: exit %d", got)
			}
		})
	}
}

func TestCodexLiveFileLaunchRejectsDisconnectedAndPreviewModes(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no binary", nil},
		{"empty binary", []string{"--kae-binary="}},
		{"relative binary", []string{"--kae-binary=kae"}},
		{"local only", []string{"--kae-binary=/synthetic/kae", "--quota-local-only"}},
		{"explicit false local only", []string{"--kae-binary=/synthetic/kae", "--quota-local-only=false"}},
		{"explicit false file trial", []string{"--kae-binary=/synthetic/kae", "--quota-codex-live-file=false", "--quota-local-only"}},
		{"offline render", []string{"--kae-binary=/synthetic/kae", "--render="}},
		{"offline render view", []string{"--kae-binary=/synthetic/kae", "--render-view=overview"}},
		{"activity demo", []string{"--kae-binary=/synthetic/kae", "--activity-demo"}},
		{"standalone activity", []string{"--kae-binary=/synthetic/kae", "--activity-current"}},
		{"parent pilot", []string{"--claude-parent-pilot", "--kae-binary=/synthetic/kae"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--quota-codex-live-file"}, tc.args...)
			if got := runPrototype("en", args, nil, nil); got != 2 {
				t.Fatalf("conflicting or disconnected launch exited %d", got)
			}
		})
	}
}
