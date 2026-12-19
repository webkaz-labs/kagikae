package cmd

// A codex auth.json that carries other_sessions, the second saved login of codex's
// chatgpt_account_switching feature: a whole-file switch would move that login away
// or in, so a switch, a bind and a capture refuse it before their backup and first
// write, whichever side holds it (docs/CLI.md § kae use Semantics).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const (
	otherSessionsMember = `"other_sessions":[{"id":"x"}]`
	livePrefix          = "the live codex login holds other saved logins"
	savedPrefix         = "snapshot codex/main holds other saved logins"
	storePrefix         = "the codex store of account main holds other saved logins"
	// The remedy differs by the side that holds the login.
	liveFix  = "sign out in codex (this revokes every saved login, including the one kae saved for the current account), then run kae add codex <account> for each account again"
	savedFix = "to log in to codex again as account main, run: kae add codex main"
	storeFix = "sign out inside that store (CODEX_HOME="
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

func TestCodexSwitchRefusesOtherLogins(t *testing.T) {
	ctx := context.Background()
	type entry struct {
		name    string
		dry     bool
		profile bool // the profile entry switches copilot too, which a refusal must leave alone
		run     func(t *testing.T, app *App, opts commonOpts) int
	}
	entries := []entry{
		{name: "use", run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runSwitch(ctx, app, opts, "codex", "main")
		}},
		{name: "use --dry-run", dry: true, run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runSwitch(ctx, app, opts, "codex", "main")
		}},
		{name: "use profile", profile: true, run: func(_ *testing.T, app *App, opts commonOpts) int {
			return runSwitch(ctx, app, opts, "all", "duo")
		}},
		{name: "run -s", run: func(t *testing.T, app *App, opts commonOpts) int {
			idleChild(t)
			return runRun(ctx, app, opts, runModeShared, "codex", "main", []string{"true"})
		}},
	}
	for _, tc := range []struct {
		name, liveMember, savedMember, want, wantRemedy string
	}{
		{name: "live login holds one", liveMember: otherSessionsMember, want: livePrefix, wantRemedy: liveFix},
		{name: "saved login holds one", savedMember: otherSessionsMember, want: savedPrefix, wantRemedy: savedFix},
	} {
		for _, e := range entries {
			t.Run(tc.name+"/"+e.name, func(t *testing.T) {
				app := testApp(t, nil)
				opts := commonOpts{Format: formatText, DryRun: e.dry}
				seedCodexAccounts(t, app)
				live := filepath.Join(app.Env.Home, ".copilot", "config.json")
				if e.profile {
					for _, name := range []string{"main", "side"} {
						writeFile(t, live, loginDoc(name))
						code, out := captureStdout(t, func() int { return runCapture(ctx, app, commonOpts{Format: formatText}, switchable, name) })
						mustExit(t, constants.ExitOK, code, out)
					}
					app.Config.Profiles["duo"] = config.Profile{Accounts: map[string]string{switchable: "main", constants.ToolCodex: "main"}}
				}
				if tc.savedMember != "" {
					seedSavedLogin(t, app, codexMainWith(tc.savedMember))
				}
				liveLogin := consistentLogin(conflictAcctSide, "rt-side")
				if tc.liveMember != "" {
					liveLogin = withMember(liveLogin, tc.liveMember)
				}
				writeFile(t, codexAuthFile(app), liveLogin)
				backups := backupCount(t, app)

				code, out, stderr := captureBoth(t, func() int { return e.run(t, app, opts) })
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				assertNoConflictPII(t, out+stderr)
				if !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, tc.wantRemedy) {
					t.Errorf("stderr lacks %q and its remedy: %q", tc.want, stderr)
				}
				if got := readFile(t, codexAuthFile(app)); got != liveLogin {
					t.Errorf("the live codex login was written: %s", got)
				}
				if e.profile {
					if got := readFile(t, live); got != loginDoc("side") {
						t.Errorf("a refused profile must write no tool, but copilot holds %s", got)
					}
				}
				if got := backupCount(t, app); got != backups {
					t.Errorf("a refused switch made a backup: %d before, %d after", backups, got)
				}
			})
		}
	}
}

// An empty other_sessions is no second login, whichever empty value codex wrote.
func TestCodexSwitchAcceptsEmptyOtherLogins(t *testing.T) {
	for _, value := range []string{"[]", "{}", `""`, "null"} {
		for _, side := range []string{"live", "saved"} {
			t.Run(side+" "+value, func(t *testing.T) {
				app := testApp(t, nil)
				seedCodexAccounts(t, app)
				member := `"other_sessions":` + value
				if side == "saved" {
					seedSavedLogin(t, app, codexMainWith(member))
				} else {
					writeFile(t, codexAuthFile(app), withMember(consistentLogin(conflictAcctSide, "rt-side"), member))
				}
				code, out, stderr := captureBoth(t, func() int {
					return runSwitch(t.Context(), app, commonOpts{Format: formatText}, "codex", "main")
				})
				mustExit(t, constants.ExitOK, code, out+stderr)
			})
		}
	}
}

// `kae use -i`, `kae run -i` and `kae pin` write the saved login into a store of
// their own: they refuse a saved login that holds other saved logins, and a store
// that already holds them, before they write.
func TestCodexBindsRefuseOtherLogins(t *testing.T) {
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	type entry struct {
		name string
		// store is the auth.json the entry writes, "" when it cannot be named here.
		store func(app *App) string
		// writesNothing reports what a refused profile bind wrote anyway.
		writesNothing func(t *testing.T, app *App) string
		run           func(t *testing.T, app *App) int
	}
	// claudeStoreWritten names what a bind wrote for claude, the tool the profile
	// binds before codex's refusal.
	claudeStoreWritten := func(app *App) string {
		for _, path := range []string{
			app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), app.credStoreDir(constants.ToolClaude, "main"),
			app.Paths.MiseGlobalFragmentFile(),
		} {
			if _, err := os.Stat(path); err == nil {
				return path
			}
		}
		return ""
	}
	globalBindWritten := func(_ *testing.T, app *App) string { return claudeStoreWritten(app) }
	pinWritten := func(t *testing.T, app *App) string {
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(cwd); err != nil || len(entries) > 0 {
			return "the bound directory's files"
		}
		return claudeStoreWritten(app)
	}
	isolatedStore := func(app *App) string {
		return filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "auth.json")
	}
	entries := []entry{
		{name: "use -i", store: isolatedStore, run: func(_ *testing.T, app *App) int {
			return runUseIsolated(ctx, app, opts, constants.ToolCodex, "main")
		}},
		{name: "run -i", store: isolatedStore, run: func(t *testing.T, app *App) int {
			idleChild(t)
			return runRun(ctx, app, opts, runModeIsolated, constants.ToolCodex, "main", []string{"true"})
		}},
		{name: "pin -i", run: func(t *testing.T, app *App) int {
			chdirTemp(t)
			return runPin(ctx, app, opts, "cx", modeIsolated, false)
		}},
		{name: "pin -s", run: func(t *testing.T, app *App) int {
			chdirTemp(t)
			return runPin(ctx, app, opts, "cx", modeShared, false)
		}},
		// A profile binds every tool or none: claude has a store of its own to bind
		// beside codex's refused one.
		{name: "use -i profile", store: isolatedStore, writesNothing: globalBindWritten, run: func(_ *testing.T, app *App) int {
			return runUseIsolated(ctx, app, opts, "all", "duo")
		}},
		{name: "pin -i profile", writesNothing: pinWritten, run: func(t *testing.T, app *App) int {
			chdirTemp(t)
			return runPin(ctx, app, opts, "duo", modeIsolated, false)
		}},
	}
	for _, side := range []string{"saved", "store"} {
		for _, e := range entries {
			if side == "store" && e.store == nil {
				continue
			}
			t.Run(side+"/"+e.name, func(t *testing.T) {
				app := testApp(t, nil)
				seedCodexAccounts(t, app)
				app.Config.Profiles["cx"] = config.Profile{Accounts: map[string]string{constants.ToolCodex: "main"}}
				if e.writesNothing != nil {
					seedClaude(t, app, mainToken, "main-uuid")
					code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "main") })
					mustExit(t, constants.ExitOK, code, out)
					app.Config.Profiles["duo"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "main", constants.ToolCodex: "main"}}
				}
				want, wantRemedy := savedPrefix, savedFix
				if side == "saved" {
					seedSavedLogin(t, app, codexMainWith(otherSessionsMember))
				} else {
					want, wantRemedy = storePrefix, storeFix
					writeFile(t, e.store(app), codexMainWith(otherSessionsMember))
				}
				code, out, stderr := captureBoth(t, func() int { return e.run(t, app) })
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				assertNoConflictPII(t, out+stderr)
				if !strings.Contains(stderr, want) || !strings.Contains(stderr, wantRemedy) {
					t.Errorf("stderr lacks %q and its remedy: %q", want, stderr)
				}
				if e.writesNothing != nil {
					if wrote := e.writesNothing(t, app); wrote != "" {
						t.Errorf("a refused profile bind wrote %s", wrote)
					}
				}
				if e.store == nil {
					return
				}
				got, err := os.ReadFile(e.store(app))
				switch {
				case side == "saved" && err == nil:
					t.Errorf("a refused bind wrote the store: %s", got)
				case side == "store" && string(got) != codexMainWith(otherSessionsMember):
					t.Errorf("a refused bind rewrote the store: %s", got)
				}
			})
		}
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
			!strings.Contains(stderr, "but it holds other saved logins, so do not add it as an account; "+liveFix) {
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

// --shared-config reads a login kae saved and one the user made in the private
// home; neither may hold other saved logins.
func TestCodexSharedAuthAllowedRefusesOtherLogins(t *testing.T) {
	login := consistentLogin(conflictAcctMain, "rt-main")
	for _, tc := range []struct {
		name, payload string
		want          bool
	}{
		{"one login", login, true},
		{"a second login", withMember(login, otherSessionsMember), false},
		{"an empty list", withMember(login, `"other_sessions":[]`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codexSharedAuthAllowed([]byte(tc.payload)); got != tc.want {
				t.Errorf("codexSharedAuthAllowed = %t", got)
			}
		})
	}
}
