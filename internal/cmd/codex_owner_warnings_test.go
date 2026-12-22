package cmd

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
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
			wantAnotherOwner(t, app, tc.found)
		})
	}
}

// wantAnotherOwner requires doctor and status both to say, or both not to say, that the
// live codex login is another account's than main's.
func wantAnotherOwner(t *testing.T, app *App, want bool) {
	t.Helper()
	const says = "account main: the live codex login is another account's"
	ctx := context.Background()
	doctor := app.identityDriftChecks(ctx, testBackend(t, app), "")
	if found := len(doctor) == 1 && doctor[0].Code == constants.CheckIdentityDrift && doctor[0].Status == constants.StatusWarn &&
		strings.Contains(doctor[0].Message.Error(), says); found != want || !want && len(doctor) != 0 {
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
		if said != want {
			t.Errorf("status warnings: %v", row.Warnings)
		}
	}
}

// kae run -s keeps another account's login live for its child, which nothing outside kae
// signed in.
func TestAnOpenRunIsNoLoginOutsideKae(t *testing.T) {
	app := laterLoginApp(t, "main")
	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		if live := readFile(t, codexAuthFile(app)); !strings.Contains(live, "rt-side-") {
			t.Fatalf("the child does not run on side: %s", live)
		}
		wantAnotherOwner(t, app, false)
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "side", []string{"codex"})
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !ran {
		t.Fatal("the child did not run")
	}
	// The lock is free again: the same difference is now a login outside kae.
	writeFile(t, codexAuthFile(app), loginOf(app, "side", "new", time.Hour))
	wantAnotherOwner(t, app, true)
}

// afterGet runs after once, after the first read of the backend.
type afterGet struct {
	secret.Backend
	after func()
}

func (b *afterGet) Get(ctx context.Context, ref string) ([]byte, bool, error) {
	data, found, err := b.Backend.Get(ctx, ref)
	if after := b.after; after != nil {
		b.after = nil
		after()
	}
	return data, found, err
}

// A kae command that ends between the reads of doctor leaves a difference that is gone
// once its lock is free.
func TestADifferenceThatAnotherCommandEndedIsNotReported(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ends  func(*testing.T, *App)
		found int
	}{
		{"the run restored the login", func(t *testing.T, app *App) { writeFile(t, codexAuthFile(app), loginOf(app, "main", "old", time.Hour)) }, 0},
		{"the switch recorded the account", func(t *testing.T, app *App) {
			if _, err := app.mutateState(func(st *state.State) { st.Active[constants.ToolCodex] = "side" }); err != nil {
				t.Fatal(err)
			}
		}, 0},
		{"nothing changed", func(*testing.T, *App) {}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, "main")
			writeFile(t, codexAuthFile(app), loginOf(app, "side", "new", time.Hour))
			be := &afterGet{Backend: testBackend(t, app), after: func() { tc.ends(t, app) }}
			if checks := app.identityDriftChecks(context.Background(), be, ""); len(checks) != tc.found {
				t.Errorf("doctor: %+v, want %d", checks, tc.found)
			}
		})
	}
}

func TestStatusReadsEachSnapshotOnce(t *testing.T) {
	app := laterLoginApp(t, "main")
	counter := &countingBackend{Backend: testBackend(t, app), gets: map[string]int{}}
	app.backendForTest = counter
	if _, err := buildStatus(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	ref := account.SecretRef(constants.ToolCodex, "main", credentialArtifactName(constants.ToolCodex))
	if got := counter.gets[ref]; got != 1 {
		t.Errorf("read %s %d times, want once", ref, got)
	}
}
