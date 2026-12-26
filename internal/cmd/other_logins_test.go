package cmd

// A codex auth.json that carries other_sessions, the second saved login of codex's
// chatgpt_account_switching feature: a whole-file switch would move that login away
// or in, so a switch, a bind and a capture refuse it before their backup and first
// write, whichever side holds it (docs/CLI.md § kae use Semantics).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// runSharedSnapshotReads is how often a kae run -s of codex/main reads the account's
// snapshot payload: the apply's and the recapture's. The preflight must not add one
// (measured 3 without the read cache around it).
const runSharedSnapshotReads = 2

const (
	otherSessionsMember = `"other_sessions":[{"id":"x"}]`
	livePrefix          = "the live codex login holds other saved logins"
	savedPrefix         = "snapshot codex/main holds other saved logins"
	storePrefix         = "the codex store of account main holds other saved logins"
	// The remedy differs by the side that holds the login.
	liveFix  = "sign out in codex (this revokes every saved login, including the one kae saved for the current account), then run kae add codex <account> for each account again"
	savedFix = "to log in to codex again as account main, run: kae add codex main"
)

// withMember renders login with member, a "key":value pair, added.
func withMember(login, member string) string {
	return strings.TrimSuffix(login, "}") + "," + member + "}"
}

// seedSavedLogin replaces the payload of codex/main's snapshot, as a kae that
// captured before the refusal could have left it: capture refuses such a login now.
func seedSavedLogin(t *testing.T, app *App, payload string) {
	t.Helper()
	acc, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, "main"))
	if err != nil || !found {
		t.Fatalf("load snapshot codex/main: found=%v err=%v", found, err)
	}
	ref := acc.Artifacts[credentialArtifactName(constants.ToolCodex)].SecretRef
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(payload)); err != nil {
		t.Fatal(err)
	}
}

// codexMainWith is main's saved login with member added.
func codexMainWith(member string) string {
	return withMember(consistentLogin(conflictAcctMain, "rt-main"), member)
}

func idleChild(t *testing.T) {
	t.Helper()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
}

// refusalSnapshot is every codex artifact a refused command must leave as it was.
type refusalSnapshot struct{ live, main, side, store string }

func readRefusalSnapshot(t *testing.T, app *App, store string) refusalSnapshot {
	t.Helper()
	be := testBackend(t, app)
	s := refusalSnapshot{
		live: readFile(t, codexAuthFile(app)),
		main: snapshotPayload(t, app, be, constants.ToolCodex, "main"),
		side: snapshotPayload(t, app, be, constants.ToolCodex, "side"),
	}
	if store != "" {
		s.store = readFileOrAbsent(t, store)
	}
	return s
}

// codexEntry is one command that moves a codex login. sides names the side that can
// hold the login for it: the live login, main's saved login, or the store it writes.
type codexEntry struct {
	name    string
	sides   []string
	dry     bool
	backs   bool                  // takes a backup before it writes, which a refusal must not have taken
	profile bool                  // switches copilot too, which a refusal must leave alone
	store   func(app *App) string // the auth.json it writes, "" when it writes none
	run     func(t *testing.T, app *App, opts commonOpts) int
}

func codexEntries(ctx context.Context) []codexEntry {
	isolated := func(app *App) string {
		return filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "auth.json")
	}
	both := []string{"live", "saved"}
	return []codexEntry{
		{name: "use", sides: both, backs: true, run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runSwitch(ctx, app, opts, "codex", "main")
		}},
		{name: "use --dry-run", sides: both, dry: true, backs: true, run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runSwitch(ctx, app, opts, "codex", "main")
		}},
		{name: "use profile", sides: both, profile: true, backs: true, run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runSwitch(ctx, app, opts, "all", "duo")
		}},
		{name: "run -s", sides: both, backs: true, run: func(t *testing.T, app *App, opts commonOpts) int {
			idleChild(t)
			return runRun(ctx, app, opts, runModeShared, "codex", "main", []string{"true"})
		}},
		{name: "use -i", sides: []string{"saved", "store"}, store: isolated, run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runUseIsolated(ctx, app, opts, constants.ToolCodex, "main")
		}},
		{name: "run -i", sides: []string{"saved", "store"}, store: isolated, run: func(t *testing.T, app *App, opts commonOpts) int {
			idleChild(t)
			return runRun(ctx, app, opts, runModeIsolated, constants.ToolCodex, "main", []string{"true"})
		}},
		{name: "pin -i", sides: []string{"saved"}, run: func(t *testing.T, app *App, opts commonOpts) int {
			chdirTemp(t)
			return runPin(ctx, app, opts, "cx", modeIsolated, false)
		}},
		{name: "pin -s", sides: []string{"saved"}, run: func(t *testing.T, app *App, opts commonOpts) int {
			chdirTemp(t)
			return runPin(ctx, app, opts, "cx", modeShared, false)
		}},
	}
}

// codexEntryApp is an App whose codex side is live, with main and side saved, and the
// profiles the entries use. member is put in the login of the side that holds it.
func codexEntryApp(t *testing.T, e codexEntry, side, member string) (app *App, live string) {
	t.Helper()
	ctx := context.Background()
	app = testApp(t, nil)
	seedCodexAccounts(t, app)
	app.Config.Profiles["cx"] = config.Profile{Accounts: map[string]string{constants.ToolCodex: "main"}}
	if e.profile {
		path := filepath.Join(app.Env.Home, ".copilot", "config.json")
		for _, name := range []string{"main", "side"} {
			writeFile(t, path, loginDoc(name))
			code, out := captureStdout(t, func() int { return runCapture(ctx, app, commonOpts{Format: formatText}, switchable, name) })
			mustExit(t, constants.ExitOK, code, out)
		}
		app.Config.Profiles["duo"] = config.Profile{Accounts: map[string]string{switchable: "main", constants.ToolCodex: "main"}}
		live = path
	}
	switch side {
	case "saved":
		seedSavedLogin(t, app, codexMainWith(member))
	case "live":
		writeFile(t, codexAuthFile(app), withMember(consistentLogin(conflictAcctSide, "rt-side"), member))
	case "store":
		writeFile(t, e.store(app), codexMainWith(member))
	}
	return app, live
}

// Every command that moves a codex login refuses one that holds other saved logins,
// on each side that can hold it: exit 10, the side's own message and remedy, and
// every codex artifact byte-for-byte as it was.
func TestCodexCommandsRefuseOtherLogins(t *testing.T) {
	ctx := context.Background()
	for _, e := range codexEntries(ctx) {
		for _, side := range e.sides {
			t.Run(side+"/"+e.name, func(t *testing.T) {
				app, copilotPath := codexEntryApp(t, e, side, otherSessionsMember)
				opts := commonOpts{Format: formatText, DryRun: e.dry}
				store := ""
				if e.store != nil {
					store = e.store(app)
				}
				before := readRefusalSnapshot(t, app, store)
				backups := backupCount(t, app)

				code, out, stderr := captureBoth(t, func() int { return e.run(t, app, opts) })
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				assertNoConflictPII(t, out+stderr)
				want, remedy := livePrefix, liveFix
				switch side {
				case "saved":
					want, remedy = savedPrefix, savedFix
				case "store":
					want, remedy = storePrefix, "sign out inside that store (CODEX_HOME="+shellSingleQuote(filepath.Dir(store))+" codex logout)"
				}
				if !strings.Contains(stderr, want) || !strings.Contains(stderr, remedy) {
					t.Errorf("stderr lacks %q and %q: %q", want, remedy, stderr)
				}
				if after := readRefusalSnapshot(t, app, store); after != before {
					t.Errorf("a codex artifact changed:\nbefore %+v\nafter  %+v", before, after)
				}
				if copilotPath != "" && readFile(t, copilotPath) != loginDoc("side") {
					t.Errorf("a refused switch profile wrote copilot: %s", readFile(t, copilotPath))
				}
				if got := backupCount(t, app); e.backs && got != backups {
					t.Errorf("a refused switch made a backup: %d before, %d after", backups, got)
				}
			})
		}
	}
}

// An empty other_sessions is no second login: one success row per side.
func TestCodexCommandsAcceptEmptyOtherLogins(t *testing.T) {
	ctx := context.Background()
	entries := map[string]codexEntry{}
	for _, e := range codexEntries(ctx) {
		entries[e.name] = e
	}
	for _, tc := range []struct{ side, entry, member string }{
		{"live", "use", `"other_sessions":[]`},
		{"saved", "use", `"other_sessions":null`},
		{"store", "use -i", `"other_sessions":{}`},
	} {
		t.Run(tc.side+"/"+tc.entry, func(t *testing.T) {
			e := entries[tc.entry]
			app, _ := codexEntryApp(t, e, tc.side, tc.member)
			code, out, stderr := captureBoth(t, func() int { return e.run(t, app, commonOpts{Format: formatText}) })
			mustExit(t, constants.ExitOK, code, out+stderr)
		})
	}
}

// A login that holds other saved logins is filed as no account: `kae add` refuses it
// before any write, and the recapture after `kae run -s` declines it into the backup.
func TestCodexCaptureAndRecaptureRefuseOtherLogins(t *testing.T) {
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	for _, name := range []string{"alt", "main"} { // a new account and an existing one
		t.Run("kae add "+name, func(t *testing.T) {
			app := testApp(t, nil)
			seedCodexAccounts(t, app)
			snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main")
			writeFile(t, codexAuthFile(app), codexMainWith(otherSessionsMember))
			code, out, stderr := captureBoth(t, func() int { return runCapture(ctx, app, opts, constants.ToolCodex, name) })
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if !strings.Contains(stderr, "the live codex login holds other saved logins, so kae will not capture it as codex/"+name) ||
				!strings.Contains(stderr, liveFix) {
				t.Errorf("stderr: %q", stderr)
			}
			assertNoConflictPII(t, out+stderr)
			if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); got != snapshot {
				t.Errorf("snapshot codex/main changed: %s", got)
			}
		})
	}

	t.Run("recapture after run -s", func(t *testing.T) {
		app := testApp(t, nil)
		seedCodexAccounts(t, app)
		snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main")
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			writeFile(t, codexAuthFile(app), withMember(consistentLogin(conflictAcctMain, "rt-main-ROTATED"), otherSessionsMember))
			return 0, nil
		})
		code, out, stderr := captureBoth(t, func() int {
			return runRun(ctx, app, opts, runModeShared, constants.ToolCodex, "main", []string{"codex"})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if !strings.Contains(stderr, "holds other saved logins, so kae cannot file it as codex/main") ||
			!strings.Contains(stderr, "but it holds other saved logins, so do not add it as an account; "+
				"it is no longer live, so if the saved login of codex/main stops refreshing, run: kae add codex main") {
			t.Errorf("the recapture was not declined into the backup: %q", stderr)
		}
		if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); got != snapshot {
			t.Errorf("snapshot codex/main changed: %s", got)
		}
		if !backupHolds(t, app, keptBackupID(t, stderr), constants.ToolCodex, "other_sessions") {
			t.Error("the declined login is not in the backup")
		}
	})
}

// A rollback puts a recorded backup back as it is: it never applies a snapshot, so
// the refusals above do not reach it.
func TestRollbackRestoresALoginWithOtherLogins(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedCodexAccounts(t, app)
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "codex", "main") })
	mustExit(t, constants.ExitOK, code, out)

	// The switch's backup holds side's login as it was; give that login a second one.
	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil || len(metas) == 0 {
		t.Fatalf("no backup: %v", err)
	}
	held := withMember(consistentLogin(conflictAcctSide, "rt-side"), otherSessionsMember)
	seeded := false
	for _, rec := range metas[0].Artifacts {
		if rec.Tool == constants.ToolCodex && rec.SecretRef != "" {
			if err := testBackend(t, app).Set(ctx, rec.SecretRef, []byte(held)); err != nil {
				t.Fatal(err)
			}
			seeded = true
		}
	}
	if !seeded {
		t.Fatal("the backup records no codex payload")
	}

	code, out, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, metas[0].ID) })
	mustExit(t, constants.ExitOK, code, out+stderr)
	if got := readFile(t, codexAuthFile(app)); got != held {
		t.Errorf("rollback did not restore the recorded login: %s", got)
	}
}

// A switch refuses a live login that holds other saved logins before it recaptures,
// so its recapture only meets one that appeared in between; it declines it as the
// recapture after run -s does, leaving the active account's snapshot unchanged.
func TestSwitchAwayRecaptureDeclinesOtherLogins(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	seedCodexAccounts(t, app) // side is live and active
	snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "side")
	plans, err := app.loadPlansWithSnapshots(ctx, []runTarget{{Tool: constants.ToolCodex, Account: "main"}})
	if err != nil {
		t.Fatal(err)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, codexAuthFile(app), withMember(consistentLogin(conflictAcctSide, "rt-side-ROTATED"), otherSessionsMember))
	_, stderr := captureStderr(t, func() int {
		app.recaptureActiveBeforeSwitch(ctx, testBackend(t, app), st, plans, "backup-id", nil)
		return 0
	})
	if !strings.Contains(stderr, "holds other saved logins, so kae cannot file it as codex/side") ||
		!strings.Contains(stderr, "kept in backup backup-id, but it holds other saved logins") {
		t.Errorf("the recapture was not declined: %q", stderr)
	}
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "side"); got != snapshot {
		t.Errorf("snapshot codex/side changed: %s", got)
	}
}

// The writers below sit behind callers that refuse first, with their own messages; a
// caller that forgets still cannot store, harvest or move such a login.
func TestCodexWritersFailClosedOnOtherLogins(t *testing.T) {
	ctx := context.Background()
	held := withMember(consistentLogin(conflictAcctMain, "rt-main-NEW"), otherSessionsMember)

	t.Run("persistSnapshot", func(t *testing.T) {
		app := testApp(t, nil)
		seedCodexAccounts(t, app)
		snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main")
		plans, err := app.loadPlansWithSnapshots(ctx, []runTarget{{Tool: constants.ToolCodex, Account: "main"}})
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, codexAuthFile(app), held)
		values, _, err := readLiveValues(ctx, app.Env.Keychain(), plans[0].Specs)
		if err != nil {
			t.Fatal(err)
		}
		_, err = app.persistSnapshot(ctx, testBackend(t, app), plans[0], values)
		if exitOf(err) != constants.ExitUnsafeRefused {
			t.Errorf("persistSnapshot err = %v", err)
		}
		if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); got != snapshot {
			t.Errorf("snapshot codex/main changed: %s", got)
		}
	})

	t.Run("fileHarvest", func(t *testing.T) {
		app := testApp(t, nil)
		seedCodexAccounts(t, app)
		snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main")
		acc, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, "main"))
		if err != nil || !found {
			t.Fatalf("load: %v %v", found, err)
		}
		if _, result, err := app.fileHarvest(ctx, testBackend(t, app), constants.ToolCodex, "main", acc, "store", []byte(held)); result != snapshotSaveFailed || err == nil {
			t.Errorf("a login that holds other saved logins was harvested: %v, %v", result, err)
		}
		if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); got != snapshot {
			t.Errorf("snapshot codex/main changed: %s", got)
		}
	})

	// removeDirCredential deletes a store's login; codex's file store reaches it only
	// through a migration, so it is called as the migration does.
	t.Run("removeDirCredential", func(t *testing.T) {
		app := testApp(t, nil)
		seedCodexAccounts(t, app)
		home := app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main")
		store := filepath.Join(home, "auth.json")
		writeFile(t, store, codexMainWith(otherSessionsMember))
		removed, err := app.removeDirCredential(ctx, testBackend(t, app), dirStore{Tool: constants.ToolCodex, Dir: home}, "main", false, true)
		if removed || exitOf(err) != constants.ExitUnsafeRefused || err == nil || !strings.Contains(err.Error(), storePrefix) {
			t.Errorf("removeDirCredential = %v, %v", removed, err)
		}
		if got := readFile(t, store); got != codexMainWith(otherSessionsMember) {
			t.Errorf("the store was changed: %s", got)
		}
	})

	t.Run("--shared-config saved login", func(t *testing.T) {
		app := testApp(t, nil)
		seedCodexAccounts(t, app)
		seedSavedLogin(t, app, codexMainWith(otherSessionsMember))
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(home, "auth.json"), consistentLogin(conflictAcctMain, "rt-private"))
		err = app.checkCodexSharedAuth(ctx, "main", home, nil)
		if exitOf(err) != constants.ExitUnsafeRefused || err == nil || !strings.Contains(err.Error(), savedPrefix) {
			t.Errorf("checkCodexSharedAuth err = %v", err)
		}
	})
}

// getCounter counts the reads of each key.
type getCounter struct {
	secret.Backend
	gets map[string]int
}

func (c *getCounter) Get(ctx context.Context, key string) ([]byte, bool, error) {
	c.gets[key]++
	return c.Backend.Get(ctx, key)
}

// The preflight of kae run -s asks the saved login and the live one before the
// backup, and adds no read of the snapshot: the apply that follows is served from the
// same read.
func TestRunSharedPreflightAddsNoSnapshotRead(t *testing.T) {
	app := testApp(t, nil)
	seedCodexAccounts(t, app)
	counter := &getCounter{Backend: testBackend(t, app), gets: map[string]int{}}
	app.backendForTest = counter
	acc, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, "main"))
	if err != nil || !found {
		t.Fatalf("load: %v %v", found, err)
	}
	ref := acc.Artifacts[credentialArtifactName(constants.ToolCodex)].SecretRef
	idleChild(t)
	code, out, stderr := captureBoth(t, func() int {
		return runRun(t.Context(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "main", []string{"true"})
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	t.Logf("snapshot reads: %d", counter.gets[ref])
	if got := counter.gets[ref]; got != runSharedSnapshotReads {
		t.Errorf("kae run -s read the codex/main snapshot %d times, want %d", got, runSharedSnapshotReads)
	}
}

// `kae use -i --dry-run` plans without writing a store, so it does not predict the
// refusal a real bind makes; `kae pin --dry-run` prepares its stores and does
// (docs/CLI.md § kae use Semantics).
func TestBindDryRunsAndTheOtherLoginsRefusal(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		wantExit int
		run      func(t *testing.T, app *App) int
	}{
		{"use -i --dry-run", constants.ExitOK, func(_ *testing.T, app *App) int {
			return runUseIsolated(ctx, app, commonOpts{Format: formatText, DryRun: true}, constants.ToolCodex, "main")
		}},
		{"pin --dry-run", constants.ExitUnsafeRefused, func(t *testing.T, app *App) int {
			chdirTemp(t)
			return runPin(ctx, app, commonOpts{Format: formatText, DryRun: true}, "cx", modeIsolated, false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			seedCodexAccounts(t, app)
			app.Config.Profiles["cx"] = config.Profile{Accounts: map[string]string{constants.ToolCodex: "main"}}
			seedSavedLogin(t, app, codexMainWith(otherSessionsMember))
			code, out, stderr := captureBoth(t, func() int { return tc.run(t, app) })
			mustExit(t, tc.wantExit, code, out+stderr)
		})
	}
}

// A store of a bound directory can be signed out from that directory; a global
// isolated home has none.
func TestStoreRemedyNamesTheBoundDirectoryOnlyForABoundStore(t *testing.T) {
	bound := storeRemedy(constants.ToolCodex, "/store dir", true).Error()
	global := storeRemedy(constants.ToolCodex, "/store dir", false).Error()
	const command = "(CODEX_HOME='/store dir' codex logout"
	if !strings.Contains(bound, command+", or in the bound directory)") || !strings.Contains(global, command+")") {
		t.Errorf("bound %q, global %q", bound, global)
	}
}
