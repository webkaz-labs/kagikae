package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// busyLock holds the named lock of app and gives the commands the production wait.
// The lock is released after during, at the third pause of a command that waits; a
// nil during keeps it. It returns the time the commands waited.
func busyLock(t *testing.T, app *App, name string, during func()) *time.Duration {
	t.Helper()
	held, err := lock.Acquire(app.Paths.LocksDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Release)
	slept, pauses := new(time.Duration), 0
	app.lockWaitForTest = nil
	app.sleepForTest = func(d time.Duration) {
		*slept += d
		if pauses++; pauses == 3 && during != nil {
			during()
			held.Release()
		}
	}
	return slept
}

// lockWaitCommands are the commands that a person types and that switch to codex/main
// with side active.
var lockWaitCommands = map[string]func(t *testing.T, app *App) int{
	"kae use": func(_ *testing.T, app *App) int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, constants.ToolCodex, "main")
	},
	"bare kae use": func(_ *testing.T, app *App) int {
		return runUseBare(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, false, "main", false)
	},
	"kae rollback": func(_ *testing.T, app *App) int {
		return runRollback(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, "")
	},
	"kae run -s": func(t *testing.T, app *App) int {
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			if app.lockWait != (lockWait{}) {
				t.Errorf("a lock may still wait (%v) while the login is replaced", app.lockWait)
			}
			return 0, nil
		})
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "main", []string{"codex"})
	},
}

// lockWaitApp has codex/side live and active, a profile that maps codex to main, and
// one backup, of side.
func lockWaitApp(t *testing.T) *App {
	t.Helper()
	app := applyTestApp(t, nil)
	seedCodexAccounts(t, app)
	profile := app.Config.Profiles["main"]
	profile.Accounts = map[string]string{constants.ToolCodex: "main"}
	app.Config.Profiles["main"] = profile
	addCodexBackup(t, app)
	return app
}

func addCodexBackup(t *testing.T, app *App) {
	t.Helper()
	addCodexBackupOf(t, app, "side")
}

func addCodexBackupOf(t *testing.T, app *App, name string) {
	t.Helper()
	ctx := context.Background()
	plans, err := app.loadPlansWithSnapshots(ctx, []runTarget{{Tool: constants.ToolCodex, Account: name}})
	if err != nil {
		t.Fatal(err)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.createBackup(ctx, testBackend(t, app), plans, st, constants.BackupReasonSwitch); err != nil {
		t.Fatal(err)
	}
}

func TestTypedCommandsWaitForABusyLock(t *testing.T) {
	for name, run := range lockWaitCommands {
		for _, busy := range []string{constants.ToolCodex, lockNameState} {
			t.Run(name+"/"+busy, func(t *testing.T) {
				app := lockWaitApp(t)
				slept := busyLock(t, app, busy, func() {})
				code, out, stderr := captureBoth(t, func() int { return run(t, app) })
				mustExit(t, constants.ExitOK, code, out+stderr)
				if *slept != 3*lockRetryInterval {
					t.Errorf("waited %v, want three pauses", *slept)
				}
			})
		}
	}
}

func TestTypedCommandsStopAtTheLockLimit(t *testing.T) {
	for name, run := range lockWaitCommands {
		for _, tc := range []struct {
			busy, says string
			limit      time.Duration
		}{
			{constants.ToolCodex, "a login may be in progress or a kae run -s may be open", 5 * time.Second},
			{lockNameState, "is recording state", 2 * time.Second},
		} {
			t.Run(name+"/"+tc.busy, func(t *testing.T) {
				app := lockWaitApp(t)
				live, st := readFile(t, codexAuthFile(app)), readFile(t, app.Paths.StateFile())
				slept := busyLock(t, app, tc.busy, nil)
				code, out, stderr := captureBoth(t, func() int { return run(t, app) })
				mustExit(t, constants.ExitLockBusy, code, out+stderr)
				if *slept != tc.limit || !strings.Contains(stderr, tc.says) {
					t.Errorf("waited %v, want %v, and said %q", *slept, tc.limit, stderr)
				}
				if metas, err := backup.List(app.Paths.BackupsDir()); err != nil || len(metas) != 1 {
					t.Errorf("%d backups (%v), want the one from before", len(metas), err)
				}
				if readFile(t, codexAuthFile(app)) != live || readFile(t, app.Paths.StateFile()) != st {
					t.Error("the refused command changed the live login or state.json")
				}
			})
		}
	}
}

func TestAutoUseDoesNotWaitForABusyLock(t *testing.T) {
	for _, busy := range []string{constants.ToolCodex, lockNameState} {
		app := lockWaitApp(t)
		slept := busyLock(t, app, busy, func() {})
		code, out, stderr := captureBoth(t, func() int {
			return runUseAuto(context.Background(), app, commonOpts{Format: formatText}, "main", false)
		})
		mustExit(t, constants.ExitLockBusy, code, out+stderr)
		if *slept != 0 {
			t.Errorf("%s: the hook waited %v", busy, *slept)
		}
	}
}

// A state lock taken after the backup delays the record instead of undoing the switch.
func TestSwitchWaitsToRecordState(t *testing.T) {
	app := lockWaitApp(t)
	app.lockWaitForTest = nil
	var slept *time.Duration
	ctx := withSwitchPrecondition(context.Background(), func() error {
		slept = busyLock(t, app, lockNameState, func() {})
		return nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatText, NoRestart: true}, constants.ToolCodex, "main")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if st, err := app.loadState(); err != nil || st.Active[constants.ToolCodex] != "main" || *slept == 0 {
		t.Errorf("state = %+v (%v) after waiting %v", st, err, *slept)
	}
}

// lockWaitKeychainApp has codex/main and codex/side captured from the Keychain, side live.
func lockWaitKeychainApp(t *testing.T) (*App, *keychainSim) {
	t.Helper()
	app := testApp(t, nil)
	sim := &keychainSim{present: true}
	useProc(app, sim)
	app.Env.GOOS = "darwin"
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"keyring\"\n")
	for _, login := range []struct{ name, payload string }{
		{"main", consistentLogin(conflictAcctMain, "rt-main")},
		{"side", consistentLogin(conflictAcctSide, "rt-side")},
	} {
		sim.payload = login.payload
		code, out := captureStdout(t, func() int {
			return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolCodex, login.name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}
	return app, sim
}

// refreshAfterRead replaces the login with next, once next is set, right after it is
// read, as a running codex can.
type refreshAfterRead struct {
	*keychainSim
	next string
}

func (r *refreshAfterRead) Run(ctx context.Context, req proc.Request) proc.Result {
	before := r.readW
	res := r.keychainSim.Run(ctx, req)
	if r.next != "" && r.readW > before {
		r.payload, r.next = r.next, ""
	}
	return res
}

// The resident plan of a command that waited reads the live login, and codex can refresh
// it before the backup, which must hold the login that is replaced.
func TestBackupAfterALockWaitHoldsTheLatestLogin(t *testing.T) {
	ctx, opts := context.Background(), commonOpts{Format: formatText, NoRestart: true}
	useMain := func(app *App) int { return runSwitch(ctx, app, opts, constants.ToolCodex, "main") }
	for _, tc := range []struct {
		name          string
		before        func(*App) int
		run           func(*App) int
		account, live string
	}{
		{"kae use", nil, useMain, conflictAcctSide, "rt-side-LATER"},
		{"kae rollback", useMain, func(app *App) int { return runRollback(ctx, app, opts, "") }, conflictAcctMain, "rt-main-LATER"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, sim := lockWaitKeychainApp(t)
			if tc.before != nil {
				code, out, stderr := captureBoth(t, func() int { return tc.before(app) })
				mustExit(t, constants.ExitOK, code, out+stderr)
			}
			refreshing := &refreshAfterRead{keychainSim: sim}
			useProc(app, refreshing)
			busyLock(t, app, constants.ToolCodex, func() { refreshing.next = consistentLogin(tc.account, tc.live) })
			code, out, stderr := captureBoth(t, func() int { return tc.run(app) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			metas, err := backup.List(app.Paths.BackupsDir())
			if err != nil || len(metas) == 0 {
				t.Fatalf("backups: %v, %v", metas, err)
			}
			if kept, _ := backupCredential(testBackend(t, app), metas[0], constants.ToolCodex)(ctx); !strings.Contains(string(kept), tc.live) {
				t.Errorf("the backup holds %s, want %s", kept, tc.live)
			}
		})
	}
}

// A Ctrl-C during a pause ends the wait even when the lock is free by then.
func TestInterruptedLockWaitTakesNothing(t *testing.T) {
	app := lockWaitApp(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	busyLock(t, app, constants.ToolCodex, stop)
	defer app.waitForLocks()()
	locks, _, err := app.acquireLocksWaiting(ctx, []string{constants.ToolCodex})
	releaseLocks(locks)
	if exitOf(err) != constants.ExitLockBusy {
		t.Errorf("took %d locks with %v, want lock_busy", len(locks), err)
	}
}

// What another process wrote during the wait is what the switch backs up, files and
// applies.
func TestSwitchReadsAgainAfterALockWait(t *testing.T) {
	app, sim := lockWaitKeychainApp(t)
	ctx, opts := context.Background(), commonOpts{Format: formatText, NoRestart: true}
	be := testBackend(t, app)
	busyLock(t, app, constants.ToolCodex, func() {
		plans, err := app.loadPlansWithSnapshots(ctx, []runTarget{{Tool: constants.ToolCodex, Account: "main"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := be.Set(ctx, plans[0].Meta.Artifacts[credentialArtifactName(constants.ToolCodex)].SecretRef,
			[]byte(consistentLogin(conflictAcctMain, "rt-main-LATER"))); err != nil {
			t.Fatal(err)
		}
		sim.payload = consistentLogin(conflictAcctSide, "rt-side-LATER")
	})
	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolCodex, "main") })
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !strings.Contains(sim.payload, "rt-main-LATER") {
		t.Errorf("applied %s", sim.payload)
	}
	if saved := snapshotPayload(t, app, be, constants.ToolCodex, "side"); !strings.Contains(saved, "rt-side-LATER") {
		t.Errorf("the later login of side was lost: %s", saved)
	}
	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil || len(metas) == 0 {
		t.Fatalf("backups: %v, %v", metas, err)
	}
	if kept, _ := backupCredential(be, metas[0], constants.ToolCodex)(ctx); !strings.Contains(string(kept), "rt-side-LATER") {
		t.Errorf("the backup holds %s", kept)
	}
}

// The account that is live can change during the wait, and with it the
// conversations that a claude switch may stop.
func TestClaudeSwitchChecksConversationsAgainAfterALockWait(t *testing.T) {
	app, configFile := choiceApp(t, choiceSession{owner: "side"})
	alt := snapshotArtifact(t, app, testBackend(t, app), constants.ToolClaude, "alt", "oauth_account")
	busyLock(t, app, constants.ToolClaude, func() { writeFile(t, configFile, `{"oauthAccount":`+alt+`}`) })
	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
}

// A bare rollback undoes the newest backup. One made during the wait would make it
// undo another change than the one the user saw.
func TestRollbackStopsWhenTheNewestBackupChanged(t *testing.T) {
	app := lockWaitApp(t)
	busyLock(t, app, constants.ToolCodex, func() { addCodexBackup(t, app) })
	code, out, stderr := captureBoth(t, func() int { return lockWaitCommands["kae rollback"](t, app) })
	mustExit(t, constants.ExitLockBusy, code, out+stderr)
	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil || len(metas) != 2 || !strings.Contains(stderr, metas[0].ID) || !strings.Contains(stderr, "kae rollback --to "+metas[1].ID) {
		t.Errorf("backups %v (%v), said %q", metas, err, stderr)
	}
}

// An account removed during the wait is not applied from what was read before it.
func TestTypedCommandsStopWhenTheAccountWentAwayDuringTheWait(t *testing.T) {
	for _, name := range []string{"kae use", "kae run -s"} {
		t.Run(name, func(t *testing.T) {
			app := lockWaitApp(t)
			live := readFile(t, codexAuthFile(app))
			busyLock(t, app, constants.ToolCodex, func() {
				if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolCodex, "main")); err != nil {
					t.Fatal(err)
				}
			})
			code, out, stderr := captureBoth(t, func() int { return lockWaitCommands[name](t, app) })
			mustExit(t, constants.ExitNotFound, code, out+stderr)
			if readFile(t, codexAuthFile(app)) != live {
				t.Error("the refused command changed the live login")
			}
		})
	}
}
