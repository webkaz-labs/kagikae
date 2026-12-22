package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// failingBackend fails the reads that refuse names.
type failingBackend struct {
	secret.Backend
	refuse func(key string) bool
}

var errFailingBackend = errors.New("injected secret store failure")

func (b *failingBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if b.refuse(key) {
		return nil, false, errFailingBackend
	}
	return b.Backend.Get(ctx, key)
}

// What a failed switch says it left, against what it did leave.
func TestFailedSwitchReportsTheLiveState(t *testing.T) {
	holdState := func(t *testing.T, app *App) {
		held, err := lock.Acquire(app.Paths.LocksDir(), lockNameState)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(held.Release)
	}
	loseBackup := func(t *testing.T, app *App) {
		app.backendForTest.(*failingBackend).refuse = func(key string) bool { return strings.HasPrefix(key, secret.NSBackup+"/") }
	}
	breakSettings := func(t *testing.T, app *App) {
		writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{")
	}
	for _, tc := range []struct {
		name, tool string
		before     func(*testing.T, *App) // the command
		during     func(*testing.T, *App) // the last check before its backup
		exit       int
		want       constants.LiveState
	}{
		{
			name: "busy lock", tool: constants.ToolCodex, exit: constants.ExitLockBusy, want: constants.LiveStateUnchanged,
			before: func(t *testing.T, app *App) { busyLock(t, app, constants.ToolCodex, nil) },
		},
		{
			name: "account without a saved login", tool: constants.ToolCodex, exit: constants.ExitNotFound, want: constants.LiveStateUnchanged,
			before: func(t *testing.T, app *App) {
				if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolCodex, "main")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "refused under the locks", tool: constants.ToolCodex, exit: constants.ExitUnsafeRefused, want: constants.LiveStateUnchanged,
			before: func(t *testing.T, app *App) {
				writeFile(t, codexAuthFile(app), `{"tokens":{"access_token":"a","refresh_token":"r"},`+otherSessionsMember+`}`)
			},
		},
		{
			name: "apply failed", tool: constants.ToolClaude, exit: constants.ExitPermission, want: constants.LiveStateRestored,
			during: func(t *testing.T, app *App) {
				dir := filepath.Join(app.Env.Home, ".claude")
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			},
		},
		{name: "record failed", tool: constants.ToolCodex, exit: constants.ExitLockBusy, want: constants.LiveStateRestored, during: holdState},
		{
			name: "restore failed", tool: constants.ToolCodex, exit: constants.ExitLockBusy,
			during: func(t *testing.T, app *App) { holdState(t, app); loseBackup(t, app) },
		},
		{name: "claude user settings not read", tool: constants.ToolClaude, exit: constants.ExitUnsafeRefused, during: breakSettings},
		{
			name: "isolated selection not removed", tool: constants.ToolCodex, exit: constants.ExitError,
			before: func(t *testing.T, app *App) {
				if _, err := app.mutateState(func(st *state.State) { st.Synced = map[string]string{constants.ToolCodex: "side"} }); err != nil {
					t.Fatal(err)
				}
				app.regenGlobalFragmentForTest = func(*state.State) error { return errors.New("injected fragment failure") }
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := lockWaitApp(t)
			seedManagedLoginsOf(t, app, "main", "side")
			be := &failingBackend{Backend: testBackend(t, app), refuse: func(string) bool { return false }}
			app.backendForTest = be
			if tc.before != nil {
				tc.before(t, app)
			}
			// The current logins, the selection and, for a switch that wrote nothing,
			// state.json as a whole.
			current := func() []string {
				st, err := app.loadState()
				if err != nil {
					t.Fatal(err)
				}
				var claude any // a restore writes the members in another order
				if err := json.Unmarshal([]byte(readFile(t, filepath.Join(app.Env.Home, ".claude.json"))), &claude); err != nil {
					t.Fatal(err)
				}
				left := []string{readFile(t, codexAuthFile(app)), fmt.Sprint(claude), fmt.Sprint(st.Active, st.ActiveProfile, st.Synced)}
				if tc.want == constants.LiveStateUnchanged {
					left = append(left, readFile(t, app.Paths.StateFile()))
				}
				return left
			}
			was := current()
			ctx := withSwitchPrecondition(context.Background(), func() error {
				if tc.during != nil {
					tc.during(t, app)
				}
				return nil
			})
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(ctx, app, commonOpts{Format: formatJSON, NoRestart: true}, tc.tool, "main")
			})
			mustExit(t, tc.exit, code, out+stderr)
			report := decodeReport[errorReport](t, out, "error_report")
			if report.LiveState != tc.want {
				t.Errorf("live_state %q, want %q: %s", report.LiveState, tc.want, out)
			}
			if tc.want != "" && !slices.Equal(current(), was) {
				t.Errorf("the report names a state that kae did not leave: %v, was %v", current(), was)
			}
		})
	}
}

// The mark keeps what the refusal reports, in each language.
func TestLiveStateKeepsTheRefusal(t *testing.T) {
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	run := func(format string) (string, string) {
		code, out, stderr := captureBoth(t, func() int {
			return runSwitch(context.Background(), app, commonOpts{Format: format}, constants.ToolClaude, "side")
		})
		mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
		return out, stderr
	}
	out, _ := run(formatJSON)
	report := decodeReport[errorReport](t, out, "error_report")
	if report.LiveState != constants.LiveStateUnchanged || report.AccountChoice == nil {
		t.Errorf("report: %s", out)
	}
	_, english := run(formatText)
	l10ntest.UseJapanese(t)
	if _, japanese := run(formatText); japanese == english || strings.Contains(japanese, report.Message) {
		t.Errorf("the refusal is not in Japanese: %s", japanese)
	}
}
