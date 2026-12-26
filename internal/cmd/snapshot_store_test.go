package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

const olderCopyToken = "fixture-store-move-older-copy"

func mainCredentialRef() string {
	return account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
}

// atSnapshotRead calls do once, after the first read of key: between a command's
// comparison and the lock it saves under.
type atSnapshotRead struct {
	secret.Backend
	key string
	do  func()
}

func (b *atSnapshotRead) Get(ctx context.Context, key string) ([]byte, bool, error) {
	data, found, err := b.Backend.Get(ctx, key)
	if do := b.do; do != nil && key == b.key {
		b.do = nil
		do()
	}
	return data, found, err
}

// interruptedAt is app with do run once at moment of a save of claude/main's login:
// "compared" is before the save takes the snapshot lock, "saving" while it holds it.
func interruptedAt(t *testing.T, app *App, moment string, do func()) *App {
	t.Helper()
	ran := false
	once := func() {
		if !ran {
			ran = true
			do()
		}
	}
	t.Cleanup(func() {
		if !ran {
			t.Errorf("the command never reached %q", moment)
		}
	})
	interrupted := *app
	if moment == "saving" {
		interrupted.backendForTest = &beforeSet{testBackend(t, app), mainCredentialRef(), once}
	} else {
		interrupted.backendForTest = &atSnapshotRead{testBackend(t, app), mainCredentialRef(), once}
	}
	return &interrupted
}

// holdSnapshotLock holds the snapshot lock of claude/name until the returned func is
// called, with the waits of app counted and not slept.
func holdSnapshotLock(t *testing.T, app *App, name string) (waited *time.Duration, release func()) {
	t.Helper()
	held, err := app.acquireSnapshotLock(t.Context(), constants.ToolClaude, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Release)
	waited = new(time.Duration)
	app.sleepForTest = func(d time.Duration) { *waited += d }
	return waited, held.Release
}

// copyLeaver is a command that saves claude/main's login from a copy. keeps means it
// leaves the copy where it is.
type copyLeaver struct {
	copy, dir string
	keeps     bool
	run       func(app *App) int
}

type copyLeaverSetup func(t *testing.T, app *App, dir string) copyLeaver

// ownCopy gives dir, bound to claude/main, a copy of its own.
func ownCopy(t *testing.T, app *App, dir string) string {
	t.Helper()
	config := app.Paths.SharedDir(paths.PinID(dir), constants.ToolClaude)
	makePreSplit(t, app, constants.ToolClaude, "main", dir, config)
	labelStoreMoveDir(t, app, dir, "main")
	return filepath.Join(config, ".credentials.json")
}

func pinAway(form, target string) copyLeaverSetup {
	return func(t *testing.T, app *App, dir string) copyLeaver {
		return copyLeaver{copy: ownCopy(t, app, dir), dir: dir, run: func(app *App) int {
			if form == "tool form" {
				return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, target, false)
			}
			return runPin(t.Context(), app, commonOpts{Format: formatText}, target, modeShared, false)
		}}
	}
}

func unpinPurge(t *testing.T, app *App, dir string) copyLeaver {
	return copyLeaver{copy: ownCopy(t, app, dir), dir: dir, run: func(app *App) int {
		return runUnpin(t.Context(), app, commonOpts{Format: formatText}, true)
	}}
}

func useIsolatedMain(t *testing.T, app *App, dir string) copyLeaver {
	home := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main")
	writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+fixtureClaudeOAuth("main")+`}`)
	return copyLeaver{copy: filepath.Join(home, ".credentials.json"), dir: dir, run: func(app *App) int {
		return runUseIsolated(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	}}
}

// runSharedMain saves from the account's credential store, which dir reads.
func runSharedMain(t *testing.T, app *App, dir string) copyLeaver {
	labelStoreMoveDir(t, app, dir, "main")
	store := filepath.Join(app.credStoreDir(constants.ToolClaude, "main"), ".credentials.json")
	return copyLeaver{copy: store, dir: dir, keeps: true, run: func(app *App) int {
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
		return runRun(t.Context(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolClaude, "main", []string{"claude"})
	}}
}

// Two commands save one account's login from two copies and delete them, the second's
// copy being the newer. Whichever moment of the first the second runs at, the newer login
// ends up saved: run after the first compared, the second saves it and the first keeps it;
// run while the first saves, the second waits, gives up with its copy kept, and saves it
// when it runs again.
func TestCopiesOfOneLoginAreSavedOneAtATime(t *testing.T) {
	type pair struct {
		name, moment  string
		first, second copyLeaverSetup
		// sideStore gives side no managed login, so a bind to it writes its store.
		sideStore bool
		// yields: the second command also stops at a lock of the first's that is not the
		// snapshot's, and keeps its copy.
		yields bool
	}
	toMain, toSide := pinAway("tool form", "main"), pinAway("tool form", "side")
	noClaude := pinAway("profile form", "other")
	for _, tc := range []pair{
		{name: "main and main", first: toMain, second: toMain},
		{name: "main and side's store", first: toMain, second: toSide, sideStore: true},
		{name: "main and use -i", first: toMain, second: useIsolatedMain},
		{name: "use -i and main", first: useIsolatedMain, second: toMain},
		{name: "a profile without claude and main", first: noClaude, second: toMain},
		{name: "unpin --purge and main", first: unpinPurge, second: toMain},
		{name: "main and unpin --purge", first: toMain, second: unpinPurge},
		{name: "run -s and main", first: runSharedMain, second: toMain},
		{name: "main and run -s", first: toMain, second: runSharedMain, yields: true},
		{name: "main and main", moment: "saving", first: toMain, second: toMain},
		{name: "a profile without claude and unpin --purge", moment: "saving", first: noClaude, second: unpinPurge},
		{name: "run -s and main", moment: "saving", first: runSharedMain, second: toMain},
	} {
		if tc.moment == "" {
			tc.moment = "compared"
		}
		t.Run(tc.name+"/"+tc.moment, func(t *testing.T) {
			app, dirs, _ := storeMoveFixture(t, "main", 2)
			app.Config.Profiles["side"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "side"}}
			app.Config.Profiles["other"] = config.Profile{Accounts: map[string]string{constants.ToolAgy: "main"}}
			if !tc.sideStore {
				enrollClaudeManagedLogin(t, app, "side")
			}
			app.sleepForTest = func(time.Duration) {}
			first, second := tc.first(t, app, dirs[0]), tc.second(t, app, dirs[1])
			writeFile(t, first.copy, claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour)))
			writeFile(t, second.copy, claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour)))
			stops := tc.yields || tc.moment == "saving"
			interrupted := interruptedAt(t, app, tc.moment, func() {
				code, out := runIn(t, second.dir, func() int { return second.run(app) })
				if code != constants.ExitOK && (!stops || code != constants.ExitLockBusy) {
					t.Errorf("the second command = %d: %s", code, out)
				}
				if stops && !strings.Contains(readFile(t, second.copy), storeMoveNewerToken) {
					t.Error("the second command removed a login it did not save")
				}
				chdirTo(t, first.dir)
			})
			code, out := runIn(t, first.dir, func() int { return first.run(interrupted) })
			mustExit(t, constants.ExitOK, code, out)
			if stops {
				code, out = runIn(t, second.dir, func() int { return second.run(app) })
				mustExit(t, constants.ExitOK, code, out)
			}
			if saved := mainSnapshot(t, app); !strings.Contains(saved, storeMoveNewerToken) {
				t.Fatalf("the newer login is not the saved one: %s\n%s", saved, out)
			}
			if left, _ := os.ReadFile(first.copy); !first.keeps && strings.Contains(string(left), olderCopyToken) {
				t.Errorf("a copy whose login is saved was kept: %s", out)
			}
		})
	}
}

// saveNewerMain saves a later login of claude/main, as another kae would.
func saveNewerMain(t *testing.T, app *App) {
	t.Helper()
	writeSnapshotPayload(t, app, constants.ToolClaude, "main", claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour)))
}

// A bind that finds a later login saved meanwhile writes that one into the store, not
// the copy it had read.
func TestBindWritesTheLaterLoginSavedMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name, form string
		first      bool // the directory is not bound yet
	}{{"tool form", "tool form", false}, {"profile form", "profile form", false}, {"first binding", "profile form", true}} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			captureClaudeAt(t, app, "main", mainToken, time.Now().Add(time.Hour))
			dir := pinHere(t, app, modeShared)
			if tc.first {
				dir = t.TempDir()
			}
			store := filepath.Join(app.credStoreDir(constants.ToolClaude, "main"), ".credentials.json")
			writeFile(t, store, claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour)))
			interrupted := interruptedAt(t, app, "compared", func() { saveNewerMain(t, app) })
			code, out := runIn(t, dir, func() int { return claudeMainPins[tc.form](t, interrupted) })
			mustExit(t, constants.ExitOK, code, out)
			if !strings.Contains(readFile(t, store), storeMoveNewerToken) || !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
				t.Fatalf("the bind wrote or saved the older login: %s", out)
			}
		})
	}
}

// liveMain makes the live login olderCopyToken of claude/main, with the owner ids a switch
// to main needs to take it for main's.
func liveMain(t *testing.T, app *App) {
	t.Helper()
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
		liveClaude(olderCopyToken, "main-uuid", time.Now().Add(3*time.Hour), time.Now().Add(27*24*time.Hour)))
	writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":`+fixtureClaudeOAuth("main")+`}`)
}

// Every command that captures the live login keeps a later one that another kae saves
// after the command compared the two.
func TestACaptureKeepsALaterLoginSavedMeanwhile(t *testing.T) {
	opts := commonOpts{Format: formatText}
	for name, tc := range map[string]struct {
		active string
		code   int
		run    func(t *testing.T, app *App) int
	}{
		"capture": {"main", constants.ExitUnsafeRefused, func(t *testing.T, app *App) int {
			return runCapture(t.Context(), app, opts, constants.ToolClaude, "main")
		}},
		"add": {"main", constants.ExitUnsafeRefused, func(t *testing.T, app *App) int {
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { liveMain(t, app); return 0, nil })
			return runLogin(t.Context(), app, opts, constants.ToolClaude, "main", false)
		}},
		"switch away": {"main", constants.ExitOK, func(t *testing.T, app *App) int {
			return runSwitch(t.Context(), app, opts, constants.ToolClaude, "side")
		}},
		"switch to it": {"side", constants.ExitOK, func(t *testing.T, app *App) int {
			return runSwitch(t.Context(), app, opts, constants.ToolClaude, "main")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			app := overlayTestApp(t)
			for _, account := range []string{map[string]string{"main": "side", "side": "main"}[tc.active], tc.active} {
				captureClaudeAt(t, app, account, account+"-first", time.Now().Add(time.Hour))
			}
			enrollClaudeManagedLogin(t, app, "main")
			enrollClaudeManagedLogin(t, app, "side")
			liveMain(t, app)
			interrupted := interruptedAt(t, app, "compared", func() { saveNewerMain(t, app) })
			code, out := runIn(t, t.TempDir(), func() int { return tc.run(t, interrupted) })
			if !strings.Contains(out, "saved a later login of claude/main meanwhile") {
				t.Errorf("%s did not try to save the live login: %s", name, out)
			}
			if code != tc.code || !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
				t.Fatalf("%s = %d, saved %s: %s", name, code, mainSnapshot(t, app), out)
			}
		})
	}
}

// A child of kae run -s that refreshed the login leaves it saved, or in a backup the
// run names when the save cannot go on: the restore overwrites the live one.
func TestASharedRunKeepsTheLoginItsChildRefreshed(t *testing.T) {
	for _, tc := range []struct{ name, saved, says string }{
		{"saved", olderCopyToken, ""},
		{"busy snapshot", mainToken, "another kae process is saving the login of claude/main"},
		{"later login saved meanwhile", storeMoveNewerToken, "saved a later login of claude/main meanwhile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			captureClaudeAt(t, app, "main", mainToken, time.Now().Add(time.Hour))
			captureClaudeAt(t, app, "side", sideToken, time.Now().Add(time.Hour))
			withoutAssumedClaudeManagedLogins(app)
			live := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			hooked := &atSnapshotRead{Backend: testBackend(t, app), key: mainCredentialRef()}
			run := *app
			run.backendForTest = hooked
			run.sleepForTest = func(time.Duration) {}
			release := func() {}
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				writeFile(t, live, claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour)))
				switch tc.name {
				case "busy snapshot":
					_, release = holdSnapshotLock(t, app, "main")
				case "later login saved meanwhile":
					hooked.do = func() { saveNewerMain(t, app) }
				}
				return 0, nil
			})
			code, out := runIn(t, t.TempDir(), func() int {
				return runRun(t.Context(), &run, commonOpts{Format: formatText}, runModeShared, constants.ToolClaude, "main", []string{"claude"})
			})
			release()
			mustExit(t, constants.ExitOK, code, out)
			if !strings.Contains(mainSnapshot(t, app), tc.saved) || !strings.Contains(readFile(t, live), sideToken) {
				t.Fatalf("saved %s, live %s: %s", mainSnapshot(t, app), readFile(t, live), out)
			}
			if tc.says == "" {
				return
			}
			if !strings.Contains(out, tc.says) {
				t.Fatalf("the run does not say why it did not save the login: %s", out)
			}
			checkUnsavedLogin(t, app, out, tc.saved == storeMoveNewerToken)
		})
	}
}

// checkUnsavedLogin follows what out says about the live login olderCopyToken of
// claude/main that a command did not save: the backup it names holds the login, and the
// commands it names save it, or for a login older than the saved one only bring it back.
func checkUnsavedLogin(t *testing.T, app *App, out string, older bool) {
	t.Helper()
	_, rest, found := strings.Cut(out, "live claude login is kept in backup ")
	where, remedy, _ := strings.Cut(rest, ";")
	id, _, _ := strings.Cut(where, " ")
	if !found || !backupHolds(t, app, id, constants.ToolClaude, olderCopyToken) {
		t.Fatalf("no backup %q holds the login: %s", id, out)
	}
	if !strings.Contains(remedy, "kae rollback --to "+id) || strings.Contains(remedy, "kae add --no-login claude main") == older {
		t.Fatalf("the way back does not fit a login that is older (%v): %s", older, out)
	}
	fresh := *app
	fresh.sleepForTest = nil
	opts := commonOpts{Format: formatText, NoRestart: true}
	code, said := runIn(t, t.TempDir(), func() int { return runRollback(t.Context(), &fresh, opts, id) })
	mustExit(t, constants.ExitOK, code, said)
	if live := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); !strings.Contains(live, olderCopyToken) {
		t.Fatalf("the rollback did not bring the login back: %s", live)
	}
	if older {
		return
	}
	code, said = runIn(t, t.TempDir(), func() int { return runCapture(t.Context(), &fresh, opts, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitOK, code, said)
	if saved := mainSnapshot(t, app); !strings.Contains(saved, olderCopyToken) {
		t.Fatalf("the login was not saved: %s", saved)
	}
}

// A command that overwrites the live login, and finds main's snapshot busy when it would
// save it first, says which backup holds it and how to save it.
func TestABusySnapshotKeepsTheOverwrittenLoginInABackup(t *testing.T) {
	opts := commonOpts{Format: formatText, NoRestart: true}
	for name, tc := range map[string]struct {
		active string // the account that is active first; the live login is main's
		code   int
		run    func(t *testing.T, app *App, login func()) int
	}{
		"add --restore": {"side", constants.ExitLockBusy, func(t *testing.T, app *App, login func()) int {
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { login(); return 0, nil })
			return runLogin(t.Context(), app, opts, constants.ToolClaude, "main", true)
		}},
		"switch away": {"main", constants.ExitOK, func(t *testing.T, app *App, login func()) int {
			login()
			return runSwitch(t.Context(), app, opts, constants.ToolClaude, "side")
		}},
		"switch to it": {"side", constants.ExitOK, func(t *testing.T, app *App, login func()) int {
			login()
			return runSwitch(t.Context(), app, opts, constants.ToolClaude, "main")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			app := overlayTestApp(t)
			other := map[string]string{"main": "side", "side": "main"}[tc.active]
			captureClaudeAt(t, app, other, other+"-first", time.Now().Add(time.Hour))
			captureClaudeAt(t, app, tc.active, tc.active+"-first", time.Now().Add(time.Hour))
			withoutAssumedClaudeManagedLogins(app)
			var release func()
			code, out := runIn(t, t.TempDir(), func() int {
				return tc.run(t, app, func() {
					liveMain(t, app)
					_, release = holdSnapshotLock(t, app, "main")
				})
			})
			mustExit(t, tc.code, code, out)
			release()
			if live := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); strings.Contains(live, olderCopyToken) {
				t.Fatalf("the live login was not replaced, so this proves nothing: %s", live)
			}
			if said := strings.Contains(out, "(restoring it reverts this whole switch)"); said != strings.HasPrefix(name, "switch") {
				t.Errorf("said that the backup covers a switch: %v; %s", said, out)
			}
			if strings.Contains(out, "declined to adopt") {
				t.Errorf("two remedies for one login: %s", out)
			}
			checkUnsavedLogin(t, app, out, false)
		})
	}
	t.Run("add --restore without a backup", func(t *testing.T) {
		app := overlayTestApp(t)
		captureClaudeAt(t, app, "main", "main-first", time.Now().Add(time.Hour))
		captureClaudeAt(t, app, "side", "side-first", time.Now().Add(time.Hour))
		withoutAssumedClaudeManagedLogins(app)
		failing := &failingBackups{Backend: testBackend(t, app)}
		app.backendForTest = failing
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			liveMain(t, app)
			holdSnapshotLock(t, app, "main")
			failing.on = true
			return 0, nil
		})
		code, out := runIn(t, t.TempDir(), func() int { return runLogin(t.Context(), app, opts, constants.ToolClaude, "main", true) })
		mustExit(t, constants.ExitLockBusy, code, out)
		if live := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); !strings.Contains(live, olderCopyToken) {
			t.Fatalf("the only copy of the new login was overwritten: %s", out)
		}
	})
}

// failingBackups refuses to store a backup's payloads once on.
type failingBackups struct {
	secret.Backend
	on bool
}

func (b *failingBackups) Set(ctx context.Context, key string, value []byte) error {
	if b.on && strings.HasPrefix(key, "backup/") {
		return errors.New("the backup store is full")
	}
	return b.Backend.Set(ctx, key, value)
}

// A refusal over a login kae could not save is shown in Japanese, its cause and remedy
// included.
func TestUnsavedLoginRefusalsReadInJapanese(t *testing.T) {
	bound := func(t *testing.T, run func(app *App) int) (int, string) {
		app, dirs, _ := storeMoveFixture(t, "main", 1)
		enrollClaudeManagedLogin(t, app, "side")
		writeFile(t, ownCopy(t, app, dirs[0]), claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour)))
		holdSnapshotLock(t, app, "main")
		return runIn(t, dirs[0], func() int { return run(app) })
	}
	for name, tc := range map[string]struct {
		says string
		run  func(t *testing.T) (int, string)
	}{
		"rename": {"古いスナップショットを確認できず", func(t *testing.T) (int, string) {
			app := renameFixtureApp(t)
			captureClaudeAt(t, app, "main", mainToken, time.Now().Add(time.Hour))
			holdSnapshotLock(t, app, "main")
			return runIn(t, t.TempDir(), func() int {
				return cmdAccountRename(t.Context(), []string{constants.ToolClaude, "main", "alt"}, func(string) *App { return app })
			})
		}},
		"unpin --purge": {"固定は解除しませんでした", func(t *testing.T) (int, string) {
			return bound(t, func(app *App) int { return runUnpin(t.Context(), app, commonOpts{Format: formatText}, true) })
		}},
		"pin": {"固定の内容は変更しませんでした", func(t *testing.T) (int, string) {
			return bound(t, func(app *App) int {
				return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", false)
			})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			l10ntest.UseJapanese(t)
			code, out := tc.run(t)
			mustExit(t, constants.ExitLockBusy, code, out)
			if !strings.Contains(out, tc.says) {
				t.Errorf("not in Japanese: %s", out)
			}
		})
	}
}

// A rename carries a login saved under the old name while it copies the snapshot, and a
// command that saves after the rename keeps its copy.
func TestARenameLosesNoLoginSavedMeanwhile(t *testing.T) {
	fixture := func(t *testing.T) (app *App, dir, copy string) {
		app = renameFixtureApp(t)
		captureClaudeAt(t, app, "main", mainToken, time.Now().Add(time.Hour))
		dir = pinHere(t, app, modeShared)
		copy = ownCopy(t, app, dir)
		return app, dir, copy
	}
	purge := func(t *testing.T, app *App) int {
		return runUnpin(t.Context(), app, commonOpts{Format: formatText}, true)
	}
	rename := func(t *testing.T, app *App) error {
		_, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", "alt")
		return err
	}
	newer := func() string { return claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour)) }
	altRef := account.SecretRef(constants.ToolClaude, "alt", credentialArtifactName(constants.ToolClaude))

	t.Run("while it copies", func(t *testing.T) {
		app, dir, copy := fixture(t)
		saved := false
		interrupted := *app
		interrupted.backendForTest = &beforeSet{testBackend(t, app), altRef, func() {
			if saved {
				return
			}
			saved = true
			writeFile(t, copy, newer())
			code, out := runIn(t, dir, func() int { return purge(t, app) })
			mustExit(t, constants.ExitOK, code, out)
			if left, _ := os.ReadFile(copy); strings.Contains(string(left), storeMoveNewerToken) {
				t.Errorf("the copy was not saved and removed: %s", out)
			}
		}}
		if err := rename(t, &interrupted); err != nil {
			t.Fatal(err)
		}
		if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "alt"); !saved || !strings.Contains(got, storeMoveNewerToken) {
			t.Fatalf("the renamed account lacks the login saved meanwhile: %s", got)
		}
		if _, found, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main")); found || err != nil {
			t.Fatalf("the old snapshot is still there: %v, %v", found, err)
		}
	})
	t.Run("before a save", func(t *testing.T) {
		app, dir, copy := fixture(t)
		writeFile(t, copy, claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour)))
		interrupted := interruptedAt(t, app, "compared", func() {
			if err := rename(t, app); err != nil {
				t.Error(err)
			}
			writeFile(t, copy, newer())
		})
		code, out := runIn(t, dir, func() int { return purge(t, interrupted) })
		if _, bound, _ := readFragmentAt(dir); code != constants.ExitUnsafeRefused || !bound {
			t.Fatalf("the purge went on with a login it did not save: %d %s", code, out)
		}
		if _, found, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main")); found || err != nil {
			t.Fatalf("the save brought the old name back: %v, %v", found, err)
		}
		if !strings.Contains(readFile(t, copy), storeMoveNewerToken) {
			t.Fatal("a copy that was not saved was removed")
		}
		// Run again, as the refusal says, the purge deletes the copy.
		code, out = runIn(t, dir, func() int { return purge(t, app) })
		mustExit(t, constants.ExitOK, code, out)
		if left, _ := os.ReadFile(copy); strings.Contains(string(left), storeMoveNewerToken) {
			t.Errorf("the second purge kept the login: %s", out)
		}
	})
	// The account a save read before its lock is gone, or is another login's by then.
	t.Run("between a comparison and its save", func(t *testing.T) {
		app, _, _ := fixture(t)
		be := testBackend(t, app)
		acc, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
		if err != nil {
			t.Fatal(err)
		}
		if err := rename(t, app); err != nil {
			t.Fatal(err)
		}
		live := []byte(newer())
		if newest, result, err := app.saveLaterLogin(t.Context(), be, constants.ToolClaude, "main", acc, live); result != snapshotSaveFailed || err == nil || string(newest) != string(live) {
			t.Fatalf("a save under a name that is gone = %v, %v", result, err)
		}
		if _, found, err := be.Get(t.Context(), mainCredentialRef()); found || err != nil {
			t.Fatalf("a secret was stored for no account: %v, %v", found, err)
		}
		captureClaudeAt(t, app, "side", sideToken, time.Now().Add(time.Hour))
		if _, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", "main"); err != nil {
			t.Fatal(err)
		}
		if _, result, err := app.saveLaterLogin(t.Context(), be, constants.ToolClaude, "main", acc, live); result != snapshotSaveFailed || exitOf(err) != constants.ExitUnsafeRefused {
			t.Fatalf("a save into another login's snapshot = %v, %v", result, err)
		}
		if !strings.Contains(mainSnapshot(t, app), sideToken) {
			t.Fatal("another login's snapshot was replaced")
		}
	})
	t.Run("a busy snapshot", func(t *testing.T) {
		app, _, _ := fixture(t)
		waited, _ := holdSnapshotLock(t, app, "main")
		err := rename(t, app)
		if exitOf(err) != constants.ExitLockBusy || !strings.Contains(err.Error(), "make sure first that claude/alt still works: if it does not, ") ||
			!strings.HasSuffix(err.Error(), "run: kae account rm claude main") || *waited != snapshotLockWait {
			t.Fatalf("rename = %v after %v", err, *waited)
		}
		if mainSnapshot(t, app) == "" || snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "alt") == "" {
			t.Fatal("a snapshot is missing")
		}
	})
}

// Names that differ only in case share the snapshot lock, which a rename between them
// takes once.
func TestSnapshotLockFoldsTheAccountName(t *testing.T) {
	app := overlayTestApp(t)
	captureClaudeAt(t, app, "Main", mainToken, time.Now().Add(time.Hour))
	acc, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "Main"))
	if err != nil {
		t.Fatal(err)
	}
	waited, release := holdSnapshotLock(t, app, "main")
	if _, err := app.acquireSnapshotLock(t.Context(), constants.ToolClaude, "Main"); exitOf(err) != constants.ExitLockBusy {
		t.Fatalf("the lock of Main beside main's = %v", err)
	}
	release()
	*waited = 0
	acc.Name = "main"
	be := testBackend(t, app)
	if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, "main"), acc); err != nil {
		t.Fatal(err)
	}
	ref := account.SecretRef(constants.ToolClaude, "Main", credentialArtifactName(constants.ToolClaude))
	if err := app.removeRenamedSnapshot(t.Context(), be, "Main", acc, []string{ref}); exitOf(err) == constants.ExitLockBusy || *waited != 0 {
		t.Fatalf("a rename to a name of other case waited %v for its own lock: %v", *waited, err)
	}
}

// Beside another kae that keeps the snapshot lock, a bind changes nothing, a cleanup
// keeps its copy, and kae use -i, which holds the state lock, waits once for all its
// saves. The save of another account does not matter.
func TestABusySnapshotLockLosesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		run  copyLeaverSetup
		code int
	}{
		"pin":                    {pinAway("tool form", "main"), constants.ExitLockBusy},
		"pin to another account": {pinAway("tool form", "side"), constants.ExitLockBusy},
		"guarded pin": {func(t *testing.T, app *App, dir string) copyLeaver {
			return copyLeaver{copy: ownCopy(t, app, dir), dir: dir, run: func(app *App) int {
				return guardedMainPins["guarded tool form"](t, app)
			}}
		}, constants.ExitLockBusy},
		"unpin --purge": {unpinPurge, constants.ExitLockBusy},
		"use -i":        {useIsolatedMain, constants.ExitOK},
		"run -s":        {runSharedMain, constants.ExitOK},
	} {
		t.Run(name, func(t *testing.T) {
			app, dirs, _ := storeMoveFixture(t, "main", 1)
			enrollClaudeManagedLogin(t, app, "side")
			leaver := tc.run(t, app, dirs[0])
			writeFile(t, leaver.copy, claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour)))
			fragment := readFile(t, filepath.Join(dirs[0], fragmentRelPath))
			waited, release := holdSnapshotLock(t, app, "main")
			code, out := runIn(t, dirs[0], func() int { return leaver.run(app) })
			if code != tc.code || !strings.Contains(out, "another kae process is saving the login of claude/main") {
				t.Fatalf("%s = %d: %s", name, code, out)
			}
			if name == "guarded pin" && (!strings.Contains(out, `"outcome": "refused"`) || !strings.Contains(out, "the binding was not changed, because")) {
				t.Errorf("the unchanged binding is not reported as refused: %s", out)
			}
			if *waited == 0 || *waited > snapshotLockWait {
				t.Errorf("%s waited %v", name, *waited)
			}
			if !strings.Contains(readFile(t, leaver.copy), storeMoveNewerToken) {
				t.Error("a copy that was not saved was removed")
			}
			if tc.code == constants.ExitLockBusy && readFile(t, filepath.Join(dirs[0], fragmentRelPath)) != fragment {
				t.Error("the refused command changed the binding")
			}
			release()
			code, out = runIn(t, dirs[0], func() int { return leaver.run(app) })
			mustExit(t, constants.ExitOK, code, out)
			if !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
				t.Errorf("run again, %s did not save the login: %s", name, out)
			}
		})
	}
	t.Run("another account", func(t *testing.T) {
		app, dirs, _ := storeMoveFixture(t, "main", 1)
		waited, _ := holdSnapshotLock(t, app, "side")
		enrollClaudeManagedLogin(t, app, "side")
		holdOpenClaudeRun(t, app, "side")
		code, out := runIn(t, dirs[0], func() int { return claudeMainPins["tool form"](t, app) })
		mustExit(t, constants.ExitOK, code, out)
		if *waited != 0 {
			t.Errorf("the pin waited %v", *waited)
		}
	})
}

// A bind that returns to an isolated store for its sessions, whose credential now lives
// elsewhere, is the last command to read a copy left in it, so it stops while that copy
// cannot be saved.
func TestABindStopsBeforeItStrandsACopyInTheStoreItReturnsTo(t *testing.T) {
	app, dirs, _ := storeMoveFixture(t, "main", 1)
	enrollClaudeManagedLogin(t, app, "side")
	app.Config.Profiles["side"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "side"}}
	home := app.Paths.IsolatedConfigDir(paths.PinID(dirs[0]), constants.ToolClaude, "side")
	writeFile(t, filepath.Join(home, ".credentials.json"), claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour)))
	writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+fixtureClaudeOAuth("side")+`}`)
	fragment := readFile(t, filepath.Join(dirs[0], fragmentRelPath))
	pin := func() int {
		return runPin(t.Context(), app, commonOpts{Format: formatText}, "side", modeIsolated, false)
	}
	_, release := holdSnapshotLock(t, app, "side")
	code, out := runIn(t, dirs[0], pin)
	mustExit(t, constants.ExitLockBusy, code, out)
	if readFile(t, filepath.Join(dirs[0], fragmentRelPath)) != fragment {
		t.Fatal("the refused pin changed the binding")
	}
	release()
	code, out = runIn(t, dirs[0], pin)
	mustExit(t, constants.ExitOK, code, out)
	if saved := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "side"); !strings.Contains(saved, olderCopyToken) {
		t.Fatalf("the copy was not saved: %s", saved)
	}
}

// A re-login writes the login before the identity cache that says whose it is, so a bind
// that would save from the store meanwhile yields to it: the cache still names main.
func TestAPinDuringAReloginAsAnotherAccountSavesNothing(t *testing.T) {
	app, dirs, storeFile := storeMoveFixture(t, "main", 2)
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		writeFile(t, storeFile, claudeOAuthPayload(olderCopyToken, time.Now().Add(8*time.Hour)))
		code, out := runIn(t, dirs[1], func() int { return claudeMainPins["tool form"](t, app) })
		if code != constants.ExitLockBusy {
			t.Errorf("pin beside the re-login = %d: %s", code, out)
		}
		chdirTo(t, dirs[0])
		labelStoreMoveDir(t, app, dirs[0], "side")
		return 0, nil
	})
	runIn(t, dirs[0], func() int {
		return runRelogin(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude)
	})
	if saved := mainSnapshot(t, app); strings.Contains(saved, olderCopyToken) {
		t.Fatalf("another account's login was saved as main's: %s", saved)
	}
}

// A re-login of a bound directory and a bind that leaves another copy of the account's
// login keep the login just made, whichever saves in the other's way.
func TestAReloginBesideAPinKeepsTheNewLogin(t *testing.T) {
	const fresh = "fixture-store-move-fresh-login"
	for _, first := range []string{"relogin", "pin"} {
		t.Run(first+" first", func(t *testing.T) {
			app, dirs, _ := storeMoveFixture(t, "main", 2)
			copies := []string{ownCopy(t, app, dirs[0]), ownCopy(t, app, dirs[1])}
			writeFile(t, copies[0], claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour)))
			writeFile(t, copies[1], claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour)))
			seen := []string{}
			withInteractive(t, loginInto(t, constants.ToolClaude, fresh, "main-uuid", time.Now().Add(8*time.Hour), &seen))
			commands := map[string]func(app *App) int{
				"relogin": func(app *App) int {
					return runRelogin(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude)
				},
				"pin": func(app *App) int { return claudeMainPins["tool form"](t, app) },
			}
			dirOf := map[string]string{"relogin": dirs[0], "pin": dirs[1]}
			second := map[string]string{"relogin": "pin", "pin": "relogin"}[first]
			interrupted := interruptedAt(t, app, "compared", func() {
				code, out := runIn(t, dirOf[second], func() int { return commands[second](app) })
				mustExit(t, constants.ExitOK, code, out)
				chdirTo(t, dirOf[first])
			})
			code, out := runIn(t, dirOf[first], func() int { return commands[first](interrupted) })
			mustExit(t, constants.ExitOK, code, out)
			if saved := mainSnapshot(t, app); !strings.Contains(saved, fresh) {
				t.Fatalf("the new login is not the saved one: %s\n%s", saved, out)
			}
		})
	}
}

// serviceItems is a macOS Keychain of generic items by service.
type serviceItems map[string]string

func (k serviceItems) Run(ctx context.Context, req proc.Request) proc.Result {
	return runnertest.AnswerProc(ctx, req, func(_ context.Context, name string, args ...string) (string, string, int) {
		if name != "security" || len(args) == 0 {
			return "", "", 0
		}
		service := valueAfter(args, "-s")
		payload, found := k[service]
		switch {
		case !found:
			return "", keychain.NotFoundMarker, 44
		case args[0] == "delete-generic-password":
			delete(k, service)
			return "", "", 0
		default:
			return payload, "", 0
		}
	}, nil)
}

// The copy a cleanup deletes is saved as it is then: Claude may have refreshed it since
// the command's first read, which its Keychain cache still answers.
func TestACleanupSavesTheCopyAsItIsWhenItIsDeleted(t *testing.T) {
	app := overlayTestApp(t)
	runner.With(&runnertest.Fake{Code: 0}, func() { captureClaudeAt(t, app, "main", mainToken, time.Now().Add(time.Hour)) })
	app.Env.GOOS = "darwin"
	home := app.Paths.IsolatedConfigDir(paths.PinID(t.TempDir()), constants.ToolClaude, "main")
	writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+fixtureClaudeOAuth("main")+`}`)
	items := serviceItems{}
	useProc(app, items)
	ctx := keychain.WithReadCache(secret.WithReadCache(t.Context()))
	specs, err := app.dirSpecs(ctx, constants.ToolClaude, bindDirs{Config: home})
	if err != nil {
		t.Fatal(err)
	}
	artName := credentialArtifactName(constants.ToolClaude)
	sp, _ := specByName(specs, artName)
	// As a capture from the Keychain records it.
	acc, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
	if err != nil {
		t.Fatal(err)
	}
	art := acc.Artifacts[artName]
	art.Kind = sp.Kind
	acc.Artifacts[artName] = art
	if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, "main"), acc); err != nil {
		t.Fatal(err)
	}
	writeSnapshotPayload(t, app, constants.ToolClaude, "main", claudeOAuthPayload(mainToken, time.Now().Add(time.Hour)))
	items[sp.Target] = claudeOAuthPayload(olderCopyToken, time.Now().Add(3*time.Hour))
	if _, _, err := readLiveValues(ctx, app.Env.Keychain(), specs); err != nil {
		t.Fatal(err)
	}
	items[sp.Target] = claudeOAuthPayload(storeMoveNewerToken, time.Now().Add(4*time.Hour))
	removed, err := app.removeDirCredential(ctx, testBackend(t, app), dirStore{Tool: constants.ToolClaude, Dir: home}, "main", false, false)
	if err != nil || !removed || len(items) != 0 {
		t.Fatalf("remove = %v, %v; items %d", removed, err, len(items))
	}
	if !strings.Contains(mainSnapshot(t, app), storeMoveNewerToken) {
		t.Fatalf("the refreshed login was deleted and not saved: %s", mainSnapshot(t, app))
	}
}
