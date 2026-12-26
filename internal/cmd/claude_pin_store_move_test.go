package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

const storeMoveNewerToken = "fixture-store-move-newer-copy"

// storeMoveFixture is n directories bound to claude/main's credential store, which
// holds a login newer than main's saved one, before main gets a managed login. The
// identity cache of the first directory names label.
func storeMoveFixture(t *testing.T, label string, n int) (app *App, dirs []string, storeFile string) {
	t.Helper()
	app = overlayTestApp(t)
	expires := time.Now().Add(time.Hour)
	runner.With(&runnertest.Fake{Code: 0}, func() {
		captureClaudeAt(t, app, "side", sideToken, expires)
		captureClaudeAt(t, app, "main", mainToken, expires)
	})
	withoutAssumedClaudeManagedLogins(app)
	for range n {
		dirs = append(dirs, pinHere(t, app, modeShared))
	}
	storeFile = filepath.Join(app.credStoreDir(constants.ToolClaude, "main"), ".credentials.json")
	writeFile(t, storeFile, claudeOAuthPayload(storeMoveNewerToken, expires.Add(time.Hour)))
	labelStoreMoveDir(t, app, dirs[0], label)
	enrollClaudeManagedLogin(t, app, "main")
	assumeClaudeManagedLogins(app)
	return app, dirs, storeFile
}

func labelStoreMoveDir(t *testing.T, app *App, dir, label string) {
	t.Helper()
	writeFile(t, filepath.Join(app.Paths.SharedDir(paths.PinID(dir), constants.ToolClaude), ".claude.json"),
		`{"oauthAccount":`+fixtureClaudeOAuth(label)+`}`)
}

// claudeMainPins are the two forms of kae pin that bind the working directory to
// claude/main.
var claudeMainPins = map[string]func(t *testing.T, app *App) int{
	"tool form": func(t *testing.T, app *App) int {
		return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
	},
	"profile form": func(t *testing.T, app *App) int {
		return runPin(t.Context(), app, commonOpts{Format: formatText}, "main", modeShared, false)
	},
}

func runIn(t *testing.T, dir string, run func() int) (code int, output string) {
	t.Helper()
	chdirTo(t, dir)
	runner.With(&runnertest.Fake{Code: 0}, func() {
		var stdout, stderr string
		code, stdout, stderr = captureBoth(t, run)
		output = stdout + stderr
	})
	if strings.Contains(output, storeMoveNewerToken) {
		t.Fatalf("the output holds a credential: %s", output)
	}
	return code, output
}

func mainSnapshot(t *testing.T, app *App) string {
	t.Helper()
	_, data, _, err := app.snapshotCredential(t.Context(), testBackend(t, app), constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A login of another account in the store keeps the binding there, with its label:
// relabelled, the next bind of a sibling would save that login as main's.
func TestPinKeepsADirectoryWhoseStoreHoldsAnotherAccountsLogin(t *testing.T) {
	for name, pin := range claudeMainPins {
		t.Run(name, func(t *testing.T) {
			app, dirs, storeFile := storeMoveFixture(t, "side", 2)
			before := readFile(t, filepath.Join(dirs[0], fragmentRelPath))
			// The sibling is told which directory is the cause, since a login there would
			// not change it.
			own := "cd " + dirs[0] + " && kae relogin claude"
			for _, tc := range []struct{ dir, remedy string }{
				{dirs[0], own}, {dirs[1], "another account's name in " + app.displayPath(dirs[0])}, {dirs[0], own},
			} {
				code, out := runIn(t, tc.dir, func() int { return pin(t, app) })
				if code != constants.ExitUnsafeRefused || !strings.Contains(out, tc.remedy) {
					t.Fatalf("pin in %s = %d, want %q: %s", tc.dir, code, tc.remedy, out)
				}
			}
			label := readFile(t, filepath.Join(app.Paths.SharedDir(paths.PinID(dirs[0]), constants.ToolClaude), ".claude.json"))
			if !strings.Contains(label, "side-uuid") || readFile(t, filepath.Join(dirs[0], fragmentRelPath)) != before ||
				!strings.Contains(readFile(t, storeFile), storeMoveNewerToken) {
				t.Fatal("the refused pin changed the binding, its label or the store")
			}
			if strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
				t.Fatal("another account's login was saved as main's")
			}

			// The login the refusal names lets both directories move.
			seen := []string{}
			withInteractive(t, loginInto(t, constants.ToolClaude, "fixture-store-move-relogin", "main-uuid", time.Now().Add(8*time.Hour), &seen))
			code, out := runIn(t, dirs[0], func() int {
				return runRelogin(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude)
			})
			mustExit(t, constants.ExitOK, code, out)
			for _, dir := range dirs {
				code, out := runIn(t, dir, func() int { return pin(t, app) })
				mustExit(t, constants.ExitOK, code, out)
			}
		})
	}
}

// A store or a saved login kae cannot read now stops the move as well: the store's login
// may be another account's, and the label that says so would be gone afterwards.
func TestPinKeepsADirectoryWhoseLoginsCannotBeCompared(t *testing.T) {
	for _, tc := range []struct {
		name    string
		breakIt func(t *testing.T, app *App, storeFile string) (restore func())
	}{
		{"the store is not readable", func(t *testing.T, _ *App, storeFile string) func() {
			content := readFile(t, storeFile)
			writeFile(t, storeFile, "not a credential")
			return func() { writeFile(t, storeFile, content) }
		}},
		{"the saved login is missing", func(t *testing.T, app *App, _ string) func() {
			be := testBackend(t, app)
			_, art, err := app.snapshotCredentialMetadata(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
			if err != nil {
				t.Fatal(err)
			}
			saved := mainSnapshot(t, app)
			if err := be.Delete(t.Context(), art.SecretRef); err != nil {
				t.Fatal(err)
			}
			return func() {
				if err := be.Set(t.Context(), art.SecretRef, []byte(saved)); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, dirs, storeFile := storeMoveFixture(t, "side", 2)
			restore := tc.breakIt(t, app, storeFile)
			code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
			if code != constants.ExitUnsafeRefused || !strings.Contains(out, "run the command again") {
				t.Fatalf("pin = %d: %s", code, out)
			}
			restore()
			code, out = runIn(t, dirs[1], func() int { return claudeMainPins["tool form"](t, app) })
			mustExit(t, constants.ExitUnsafeRefused, code, out)
			if strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
				t.Fatal("another account's login was saved as main's")
			}
		})
	}
}

// What the store holds does not stop a directory that does not read it, or a move to
// the other account.
func TestAnotherAccountsLoginInAStoreDoesNotStopOtherPins(t *testing.T) {
	t.Run("a binding already on the managed login", func(t *testing.T) {
		app, dirs, storeFile := storeMoveFixture(t, "main", 2)
		for _, later := range []bool{false, true} {
			if later {
				writeFile(t, storeFile, claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(9*time.Hour)))
				labelStoreMoveDir(t, app, dirs[1], "side")
			}
			code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
			mustExit(t, constants.ExitOK, code, out)
		}
	})
	t.Run("a move to the other account", func(t *testing.T) {
		app, dirs, _ := storeMoveFixture(t, "side", 1)
		enrollClaudeManagedLogin(t, app, "side")
		code, out := runIn(t, dirs[0], func() int {
			return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", false)
		})
		mustExit(t, constants.ExitOK, code, out)
	})
}

// A refused move prints no note about a mode change, and the guarded apply reports it
// as refused with the way on, because the binding is unchanged.
func TestARefusedStoreMoveReportsTheUnchangedBinding(t *testing.T) {
	app, dirs, _ := storeMoveFixture(t, "side", 1)
	code, out := runIn(t, dirs[0], func() int {
		return runPin(t.Context(), app, commonOpts{Format: formatText}, "main", modeIsolated, false)
	})
	if code != constants.ExitUnsafeRefused || strings.Contains(out, "kae: note: changing this directory") {
		t.Fatalf("a refused mode change = %d: %s", code, out)
	}
	plan, err := app.planRebind(t.Context(), constants.ToolClaude, "main")
	if err != nil {
		t.Fatal(err)
	}
	code, out = runIn(t, dirs[0], func() int {
		return runGuardedRebind(t.Context(), func() *App { fresh := *app; return &fresh }, constants.ToolClaude, "main", plan.Report.ReviewDigest)
	})
	if code != constants.ExitUnsafeRefused || !strings.Contains(out, `"outcome": "`+string(constants.RebindOutcomeRefused)+`"`) || !strings.Contains(out, "kae relogin claude") {
		t.Fatalf("guarded apply = %d: %s", code, out)
	}
}

// The same for a login a binding from before the credential split keeps in its config
// store, which a second pin would otherwise find under the label the first one wrote.
func TestPinKeepsAPreSplitDirectoryHoldingAnotherAccountsLogin(t *testing.T) {
	app, dirs, _ := storeMoveFixture(t, "side", 1)
	config := app.Paths.SharedDir(paths.PinID(dirs[0]), constants.ToolClaude)
	makePreSplit(t, app, constants.ToolClaude, "main", dirs[0], config)
	writeFile(t, filepath.Join(config, ".credentials.json"), claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(2*time.Hour)))
	labelStoreMoveDir(t, app, dirs[0], "side")
	for range 2 {
		code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
		mustExit(t, constants.ExitUnsafeRefused, code, out)
	}
	if strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
		t.Fatal("another account's login was saved as main's")
	}
}

// The account's own newer login is saved before the binding leaves the store. The
// store stays until a purge that finds no other use of it, which still harvests only
// what a reader of the store attributes.
func TestPurgeOfAManagedBindingRemovesTheStoreItLeft(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dirs     int
		newer    bool // the store changed after the binding left it
		wantLeft bool
	}{
		{name: "no other use", dirs: 1},
		{name: "a sibling still reads it", dirs: 2, wantLeft: true},
		{name: "a later login nothing attributes", dirs: 1, newer: true, wantLeft: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, dirs, storeFile := storeMoveFixture(t, "main", tc.dirs)
			code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
			mustExit(t, constants.ExitOK, code, out)
			login := managedClaudeLoginOf(t, app, "main")
			if fragmentCredDir(t, dirs[0]) != login || !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) ||
				!strings.Contains(readFile(t, storeFile), storeMoveNewerToken) {
				t.Fatal("the move lost the store's newer login or did not happen")
			}
			const later = "fixture-store-move-later-copy"
			if tc.newer {
				writeFile(t, storeFile, claudeOAuthPayload(later, time.Now().Add(5*time.Hour)))
			}
			code, out = runIn(t, dirs[0], func() int {
				return runUnpin(t.Context(), app, commonOpts{Format: formatText}, true)
			})
			mustExit(t, constants.ExitOK, code, out)
			left := strings.Contains(readFile(t, storeFile), "accessToken")
			if left != tc.wantLeft {
				t.Fatalf("credential left = %t, want %t: %s", left, tc.wantLeft, out)
			}
			if strings.Contains(mainSnapshot(t, app), later) {
				t.Fatal("purge saved a login nothing attributed to main")
			}
			if _, err := os.Stat(login); err != nil {
				t.Fatalf("purge removed the managed login: %v", err)
			}
		})
	}
}

// A managed binding whose account lost its selection is refused, not moved to the
// credential store.
func TestRePinRefusesAManagedBindingWithoutASelection(t *testing.T) {
	for name, pin := range claudeMainPins {
		t.Run(name, func(t *testing.T) {
			app, dir, first, _ := managedPinFixture(t)
			dropClaudeManagedLogins(t, app, "main")
			record, _ := managedRecord(t, app, paths.PinID(dir))
			code, out := runIn(t, dir, func() int { return pin(t, app) })
			mustExit(t, constants.ExitUnsafeRefused, code, out)
			after, ok := managedRecord(t, app, paths.PinID(dir))
			if !ok || after != record || fragmentCredDir(t, dir) != first {
				t.Fatalf("the refused pin moved the binding: %+v, %t", after, ok)
			}
		})
	}
}
