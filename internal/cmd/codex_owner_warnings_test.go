package cmd

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A switch says when the account's own runs hold the newer login, only once the saved one
// needs it, and copies neither.
func TestUseCodexNamesTheNewerRunLogin(t *testing.T) {
	const says = "kae run codex side has a newer login of its own"
	for _, tc := range []struct {
		name       string
		saved, run time.Duration
		runAccount string
		warns      bool
	}{
		{"saved expired", -time.Hour, time.Hour, "side", true},
		{"saved near its end", 2 * time.Minute, time.Hour, "side", true},
		{"saved with time left", time.Hour, 2 * time.Hour, "side", false},
		{"run login older", -time.Hour, -2 * time.Hour, "side", false},
		{"another account's run login", -time.Hour, time.Hour, "main", false},
		{"no run login", -time.Hour, 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, "main")
			writeSnapshotPayload(t, app, constants.ToolCodex, "side", loginOf(app, "side", "old", tc.saved))
			auth := filepath.Join(app.codexSharedRunHome("side"), codexSharedAuthFile)
			if tc.runAccount != "" {
				writeFile(t, auth, loginOf(app, tc.runAccount, "run", tc.run))
			}
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, constants.ToolCodex, "side")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if warned := strings.Contains(stderr, says) && strings.Contains(stderr, "run: kae relogin codex ("); warned != tc.warns {
				t.Errorf("warned %v, want %v: %s", warned, tc.warns, stderr)
			}
			wantLogins(t, app, "rt-side-old", "rt-main-old", "rt-side-old")
		})
	}
}

func TestAnotherOwnersLiveCodexLogin(t *testing.T) {
	const says = "account main: the live codex login is another account's"
	for _, tc := range []struct {
		name     string
		live     func(*App) string
		isolated bool
		found    bool
	}{
		{"another account", func(app *App) string { return loginOf(app, "side", "new", time.Hour) }, false, true},
		{"the same account", func(app *App) string { return loginOf(app, "main", "new", 2*time.Hour) }, false, false},
		{"unknown owner", func(app *App) string { return codexAuthAt(app, time.Hour) }, false, false},
		{"isolated", func(app *App) string { return loginOf(app, "side", "new", time.Hour) }, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, "main")
			writeFile(t, codexAuthFile(app), tc.live(app))
			if tc.isolated {
				home := app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "side")
				writeFile(t, filepath.Join(home, "auth.json"), tc.live(app))
				getenv := app.Env.Getenv
				app.Env.Getenv = func(key string) string {
					if key == "CODEX_HOME" {
						return home
					}
					return getenv(key)
				}
			}
			ctx := context.Background()
			doctor := app.identityDriftChecks(ctx, testBackend(t, app), "")
			if found := len(doctor) == 1 && doctor[0].Code == constants.CheckIdentityDrift && doctor[0].Status == constants.StatusWarn &&
				strings.Contains(doctor[0].Message.Error(), says); found != tc.found || !tc.found && len(doctor) != 0 {
				t.Errorf("doctor: %+v", doctor)
			}
			status, err := buildStatus(ctx, app)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range status.Tools {
				if row.Tool != constants.ToolCodex {
					continue
				}
				said := false
				for _, warning := range row.Warnings {
					said = said || strings.Contains(warning.Error(), says)
					assertNoConflictPII(t, warning.Error())
				}
				if said != tc.found {
					t.Errorf("status warnings: %v", row.Warnings)
				}
			}
		})
	}
}
