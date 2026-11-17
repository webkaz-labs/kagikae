package main

import (
	"errors"
	"os"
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
	for _, flag := range []string{"--activity-demo", "--activity-demo=", "--activity-demo=false", "--kae-binary=", "--kae-binary=/synthetic/kae", "--render=", "--render=/synthetic/image.png", "--render-view=overview", "--render-view=", "--summary-helper=", "--summary-helper=/synthetic/helper"} {
		t.Run(flag, func(t *testing.T) {
			os.Args = []string{"quota-desktop", "--activity-current", flag}
			if code := run(); code != 2 {
				t.Fatal("mixed entry accepted", flag, code)
			}
		})
	}
}
