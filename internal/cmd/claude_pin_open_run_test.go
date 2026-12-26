package cmd

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// holdOpenClaudeRun holds, until the test ends, what an open kae run conversation of
// claude/account holds.
func holdOpenClaudeRun(t *testing.T, app *App, account string) {
	t.Helper()
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseLocks(lifecycle) })
	run, _, err := app.acquireClaudeSharedRun(t.Context(), account, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(run.Release)
	if err := downgradeClaudeRunLeases(account, run); err != nil {
		t.Fatal(err)
	}
	_, release, err := app.useClaudeManagedLogin(t.Context(), account, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
}

// guardedMainPins are the guarded applies of claudeMainPins' two forms, each of the
// plan it previews first.
var guardedMainPins = map[string]func(t *testing.T, app *App) int{
	"guarded tool form": func(t *testing.T, app *App) int {
		plan, err := app.planRebind(t.Context(), constants.ToolClaude, "main")
		if err != nil {
			t.Fatal(err)
		}
		return runGuardedRebind(t.Context(), func() *App { fresh := *app; return &fresh }, constants.ToolClaude, "main", plan.Report.ReviewDigest)
	},
	"guarded profile form": func(t *testing.T, app *App) int {
		plan, err := app.planPinCreate(t.Context(), "main", modeShared)
		if err != nil {
			t.Fatal(err)
		}
		return runGuardedPinCreate(t.Context(), func() *App { fresh := *app; return &fresh }, "main", modeShared, plan.Report.ReviewDigest)
	},
}

// Binding a directory to a managed login goes on beside the account's open
// conversations, from inside one too: they use the login, and the bind only refers to
// it. A login of the account's own that the directory leaves behind is saved first and
// stays for a conversation that started on it.
func TestPinToAManagedLoginBesideAnOpenClaude(t *testing.T) {
	firstBinding := []string{"profile form", "guarded profile form"}
	rebind := []string{"tool form", "profile form", "guarded tool form"}
	for _, tc := range []struct {
		name  string
		forms []string
		setup func(t *testing.T) (app *App, dir, login, store string)
	}{
		{"first binding", firstBinding, func(t *testing.T) (*App, string, string, string) {
			app, _, _, login := managedPinFixture(t)
			return app, chdirTo(t, t.TempDir()), login, ""
		}},
		{"first binding from inside the conversation", firstBinding, func(t *testing.T) (*App, string, string, string) {
			app, _, _, login := managedPinFixture(t)
			setAppEnv(app, isolationEnvVar(constants.ToolClaude), login)
			return app, chdirTo(t, t.TempDir()), login, ""
		}},
		{"binding on an earlier login", rebind, func(t *testing.T) (*App, string, string, string) {
			app, dir, _, login := managedPinFixture(t)
			return app, dir, login, ""
		}},
		{"binding on the credential store", rebind, func(t *testing.T) (*App, string, string, string) {
			app, dirs, storeFile := storeMoveFixture(t, "main", 1)
			return app, dirs[0], managedClaudeLoginOf(t, app, "main"), storeFile
		}},
		{"binding on a copy of its own", rebind, func(t *testing.T) (*App, string, string, string) {
			app, dirs, _ := storeMoveFixture(t, "main", 1)
			config := app.Paths.SharedDir(paths.PinID(dirs[0]), constants.ToolClaude)
			makePreSplit(t, app, constants.ToolClaude, "main", dirs[0], config)
			writeFile(t, filepath.Join(config, ".credentials.json"), claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(2*time.Hour)))
			return app, dirs[0], managedClaudeLoginOf(t, app, "main"), filepath.Join(config, ".credentials.json")
		}},
	} {
		forms := maps.Clone(claudeMainPins)
		maps.Copy(forms, guardedMainPins)
		for _, form := range tc.forms {
			t.Run(tc.name+"/"+form, func(t *testing.T) {
				app, dir, login, store := tc.setup(t)
				holdOpenClaudeRun(t, app, "main")
				code, out := runIn(t, dir, func() int { return forms[form](t, app) })
				mustExit(t, constants.ExitOK, code, out)
				if got := fragmentCredDir(t, dir); got != login {
					t.Fatalf("the directory names %s, want the selected login %s", got, login)
				}
				if store == "" {
					return
				}
				if !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
					t.Fatal("the newer login the directory left was not saved")
				}
				if strings.HasPrefix(store, app.credStoreDir(constants.ToolClaude, "main")) && !strings.Contains(readFile(t, store), storeMoveNewerToken) {
					t.Fatal("the store an open conversation can still use changed")
				}
			})
		}
	}
}

// An open conversation does not hide whose login the store holds: the bind still
// refuses to leave it, for that reason.
func TestPinBesideAnOpenClaudeKeepsAnotherAccountsLogin(t *testing.T) {
	app, dirs, storeFile := storeMoveFixture(t, "side", 1)
	holdOpenClaudeRun(t, app, "main")
	code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) || !strings.Contains(readFile(t, storeFile), storeMoveNewerToken) {
		t.Fatal("the refused pin saved or changed another account's login")
	}
}

// A kae that writes the credential store, as a re-login into it does, stops only the
// bind that reads the store: read halfway through that login, an older copy could be
// saved over the new one. The refused bind changes nothing.
func TestPinYieldsOnlyToAWriterOfAStoreItReads(t *testing.T) {
	app, dirs, storeFile := storeMoveFixture(t, "main", 1)
	canonical, err := app.canonicalClaudeApp(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	relogin, err := canonical.acquireClaudeReloginLease(t.Context(), "main", false, false)
	if err != nil {
		t.Fatal(err)
	}
	code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
	mustExit(t, constants.ExitLockBusy, code, out)
	relogin.Release()
	// The pin a re-login refused keeps none of the locks it had taken.
	writer, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(writer.Release)
	before := readFile(t, filepath.Join(dirs[0], fragmentRelPath))
	for name, pin := range map[string]func(*testing.T, *App) int{
		"tool form": claudeMainPins["tool form"], "profile form": claudeMainPins["profile form"], "guarded tool form": guardedMainPins["guarded tool form"],
	} {
		code, out := runIn(t, dirs[0], func() int { return pin(t, app) })
		if code != constants.ExitLockBusy || !strings.Contains(out, "claude/main is in use; close its Claude conversations") {
			t.Fatalf("%s beside a writer of the store = %d: %s", name, code, out)
		}
		if name == "guarded tool form" && !strings.Contains(out, `"outcome": "refused"`) {
			t.Fatalf("the unchanged binding is not reported as refused: %s", out)
		}
	}
	if readFile(t, filepath.Join(dirs[0], fragmentRelPath)) != before || strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) ||
		!strings.Contains(readFile(t, storeFile), storeMoveNewerToken) {
		t.Fatal("a refused pin changed the binding or a login")
	}

	// Bound to the managed login, or not bound yet, a directory reads no store.
	fresh := chdirTo(t, t.TempDir())
	for range 2 {
		code, out := runIn(t, fresh, func() int { return claudeMainPins["profile form"](t, app) })
		mustExit(t, constants.ExitOK, code, out)
	}
}

// copyLeaver is a command that saves claude/main's login from a copy of its own and
// then deletes the copy.
type copyLeaver struct {
	copy, dir string
	run       func(app *App) int
}

// Two commands leave copies of one account's login, the second's the newer. Run while
// the first is about to save its own, the second would delete the newer copy and have the
// older one saved over it; it is refused instead, and saves the newer one when it runs
// again. That holds whichever accounts the directories move to.
func TestCopiesOfOneLoginAreSavedOneAtATime(t *testing.T) {
	const olderToken = "fixture-store-move-older-copy"
	pinTo := func(form, account string) func(t *testing.T, app *App, dir string) copyLeaver {
		return func(t *testing.T, app *App, dir string) copyLeaver {
			config := app.Paths.SharedDir(paths.PinID(dir), constants.ToolClaude)
			makePreSplit(t, app, constants.ToolClaude, "main", dir, config)
			labelStoreMoveDir(t, app, dir, "main")
			return copyLeaver{filepath.Join(config, ".credentials.json"), dir, func(app *App) int {
				if form == "tool form" {
					return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, account, false)
				}
				return runPin(t.Context(), app, commonOpts{Format: formatText}, account, modeShared, false)
			}}
		}
	}
	useIsolated := func(t *testing.T, app *App, dir string) copyLeaver {
		home := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main")
		writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+fixtureClaudeOAuth("main")+`}`)
		return copyLeaver{filepath.Join(home, ".credentials.json"), dir, func(app *App) int {
			return runUseIsolated(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
		}}
	}
	type leaver = func(t *testing.T, app *App, dir string) copyLeaver
	type pair struct {
		name          string
		first, second leaver
		sideStore     bool // side has no managed login, so a bind to it writes its store
	}
	var cases []pair
	for form := range claudeMainPins {
		cases = append(cases,
			pair{form + "/main and main", pinTo(form, "main"), pinTo(form, "main"), false},
			pair{form + "/side and side", pinTo(form, "side"), pinTo(form, "side"), false},
			pair{form + "/side and main", pinTo(form, "side"), pinTo(form, "main"), false},
			pair{form + "/main and side", pinTo(form, "main"), pinTo(form, "side"), false},
			pair{form + "/side's store and main", pinTo(form, "side"), pinTo(form, "main"), true},
			pair{form + "/main and side's store", pinTo(form, "main"), pinTo(form, "side"), true},
			pair{form + "/main and use -i", pinTo(form, "main"), useIsolated, false},
			pair{form + "/use -i and main", useIsolated, pinTo(form, "main"), false},
			pair{form + "/side and use -i", pinTo(form, "side"), useIsolated, false},
			pair{form + "/use -i and side", useIsolated, pinTo(form, "side"), false},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, dirs, _ := storeMoveFixture(t, "main", 2)
			app.Config.Profiles["side"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "side"}}
			if !tc.sideStore {
				enrollClaudeManagedLogin(t, app, "side")
			}
			first, second := tc.first(t, app, dirs[0]), tc.second(t, app, dirs[1])
			writeFile(t, first.copy, claudeOAuthPayload(olderToken, time.Now().Add(2*time.Hour)))
			writeFile(t, second.copy, claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(3*time.Hour)))
			acc, _, _, err := app.snapshotCredential(t.Context(), testBackend(t, app), constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
			if err != nil {
				t.Fatal(err)
			}
			hooked := false
			interrupted := *app
			interrupted.backendForTest = &beforeSet{testBackend(t, app), acc.Artifacts[credentialArtifactName(constants.ToolClaude)].SecretRef, func() {
				if hooked {
					return
				}
				hooked = true
				if strings.HasSuffix(tc.name, "/main and main") {
					if writer, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName("main")); err == nil {
						writer.Release()
						t.Error("a writer of the store could start while a pin saves the login it left")
					}
				}
				code, out := runIn(t, second.dir, func() int { return second.run(app) })
				if code != constants.ExitLockBusy {
					t.Errorf("the second command = %d, want %d: %s", code, constants.ExitLockBusy, out)
				}
				chdirTo(t, first.dir)
			}}
			code, out := runIn(t, first.dir, func() int { return first.run(&interrupted) })
			mustExit(t, constants.ExitOK, code, out)
			if !hooked {
				t.Fatal("the first command saved no login")
			}
			if !strings.Contains(mainSnapshot(t, app), olderToken) || !strings.Contains(readFile(t, second.copy), storeMoveNewerToken) {
				t.Fatal("the refused command saved or removed the newer login")
			}
			code, out = runIn(t, second.dir, func() int { return second.run(app) })
			mustExit(t, constants.ExitOK, code, out)
			if !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
				t.Fatal("the newer login was lost")
			}
		})
	}
}

// A bind that writes the credential store, and leaves no other, yields to another kae
// that prepares it, before it writes anything.
func TestPinYieldsToAnotherWriterOfItsStore(t *testing.T) {
	app, _, _ := storeMoveFixture(t, "main", 1)
	withoutAssumedClaudeManagedLogins(app)
	writer, err := app.acquireCredentialStoreLock(constants.ToolClaude, "main")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pin := func() int { return claudeMainPins["profile form"](t, app) }
	code, out := runIn(t, dir, pin)
	mustExit(t, constants.ExitLockBusy, code, out)
	if dirExists(filepath.Dir(filepath.Join(dir, fragmentRelPath))) || dirExists(app.Paths.PinDir(paths.PinID(mustCwdAbs(t)))) {
		t.Fatal("the refused pin wrote something")
	}
	writer.Release()
	code, out = runIn(t, dir, pin)
	mustExit(t, constants.ExitOK, code, out)
}

// A login selected after a pin found none, and before it holds the account's lease, is
// the one the directory gets.
func TestPinDecidesTheLoginAgainUnderTheStoreLease(t *testing.T) {
	for form, pin := range claudeMainPins {
		t.Run(form, func(t *testing.T) {
			app := overlayTestApp(t)
			runner.With(&runnertest.Fake{Code: 0}, func() { captureClaudeAt(t, app, "main", mainToken, time.Now().Add(time.Hour)) })
			dir := pinHere(t, app, modeShared)
			login := ""
			app.beforePinStoreLeaseForTest = func() { login = enrollClaudeManagedLogin(t, app, "main") }
			code, out := runIn(t, dir, func() int { return pin(t, app) })
			mustExit(t, constants.ExitOK, code, out)
			if got := fragmentCredDir(t, dir); login == "" || got != login {
				t.Fatalf("the directory names %s, want the login selected meanwhile %q", got, login)
			}
		})
	}
}
