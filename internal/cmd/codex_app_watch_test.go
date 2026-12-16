package cmd

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// TestReloginWatchReplacesTheLoginOfOpenApps runs whole passes of the watch over
// one app home in each state.
func TestReloginWatchReplacesTheLoginOfOpenApps(t *testing.T) {
	user := officialQuotaFixtureUser
	for _, tc := range []struct {
		name     string
		closed   bool
		login    func(now time.Time) string // "" is a signed-out app
		lockHeld bool
		declined bool
		replaced bool
		warns    string
	}{
		{name: "older copy", login: func(now time.Time) string { return string(codexAppFixtureLogin(user, now.Add(time.Hour), "")) }, replaced: true},
		{name: "expired copy", login: func(now time.Time) string { return string(codexAppFixtureLogin(user, now.Add(-time.Hour), "")) }, replaced: true},
		{name: "longer copy", login: func(now time.Time) string { return string(codexAppFixtureLogin(user, now.Add(72*time.Hour), "")) }},
		{name: "closed app", closed: true, login: func(now time.Time) string { return string(codexAppFixtureLogin(user, now.Add(time.Hour), "")) }},
		{name: "signed out", login: func(time.Time) string { return "" }},
		{name: "signed in there", login: func(now time.Time) string {
			return string(codexAppFixtureLogin(user, now.Add(time.Hour), "app-canary"))
		}, warns: "has its own login"},
		{name: "in use by another kae", lockHeld: true, login: func(now time.Time) string { return string(codexAppFixtureLogin(user, now.Add(time.Hour), "")) }},
		{name: "automatic maintenance turned off", declined: true, login: func(now time.Time) string { return string(codexAppFixtureLogin(user, now.Add(time.Hour), "")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			home := createTestCodexAppHome(t, app, "side")
			path := filepath.Join(home.home(), codexSharedAuthFile)
			before := tc.login(app.Now())
			if before != "" {
				writeFile(t, path, before)
			}
			if !tc.closed {
				markCodexAppRunning(t, home.dir)
			}
			if tc.lockHeld {
				held, err := app.acquireCodexAppLock("side")
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
			}
			var consented func() bool
			if tc.declined {
				consented = func() bool { return false }
			}
			next := 0
			_, _, stderr := captureBoth(t, func() int {
				for range 2 {
					if _, err := app.checkReloginWatchMode(t.Context(), &next, consented, ""); err != nil {
						t.Error(err)
					}
				}
				return 0
			})
			if strings.Contains(stderr, "canary") || strings.Count(stderr, "kae: warning: ") != map[bool]int{false: 0, true: 1}[tc.warns != ""] || !strings.Contains(stderr, tc.warns) {
				t.Errorf("stderr = %q", stderr)
			}
			if len(chatGPT.opens) != 0 {
				t.Errorf("the watch opened %q", chatGPT.opens)
			}
			if before == "" {
				if auth := app.codexAppAuthOf(t.Context(), home); auth.state != constants.AppLoginMissing {
					t.Errorf("the watch signed the app in again: %s", auth.state)
				}
				return
			}
			after := readFile(t, path)
			if (after != before) != tc.replaced {
				t.Errorf("replaced = %v, want %v", after != before, tc.replaced)
			}
			if tc.replaced && (strings.Contains(after, "canary") || app.codexAppAuthOf(t.Context(), home).state != constants.AppLoginCopy) {
				t.Error("the app did not get a copy without a refresh token")
			}
		})
	}
}

// TestReloginWatchReadsTheRecordUnderTheLock: a rename that finished while the
// watch waited gave the app home to another account.
func TestReloginWatchReadsTheRecordUnderTheLock(t *testing.T) {
	app, _ := codexAppFixture(t)
	home := createTestCodexAppHome(t, app, "side")
	markCodexAppRunning(t, home.dir)
	path := filepath.Join(home.home(), codexSharedAuthFile)
	before := string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(time.Hour), ""))
	writeFile(t, path, before)
	renamed := home
	renamed.record.Account = "alt"
	if err := renamed.save(); err != nil {
		t.Fatal(err)
	}
	if err := app.replaceCodexAppLogin(t.Context(), home); err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) != before {
		t.Error("the watch replaced the login of an app that belongs to another account")
	}
}
