package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// Once the user settings name a managed login, ordinary claude no longer reads the
// global login item, and ~/.claude.json names the account the reference selects, not
// the owner of whatever the item still holds. A claude switch then recaptures nothing
// from that item, into the account it leaves or the one it selects (docs/CLI.md § kae
// use Semantics). The item holds a login whose credential carries no account ids, so
// only the identity record could attribute it, and that record names the wrong owner.
func TestUseClaudeRecapturesNoGlobalLoginWhileTheSettingsNameOne(t *testing.T) {
	const later = "sk-ant-oat01-GLOBAL-LATER-gggg"
	for _, tc := range []struct {
		name     string
		keychain bool
		// identity is the live identity record beside the later login: main, as the
		// switch to main wrote it, or side, as a login outside kae would leave it.
		identity string
	}{
		{name: "round trip main to side and back", identity: "main-uuid"},
		{name: "round trip under the Keychain driver", keychain: true, identity: "main-uuid"},
		{name: "identity record names the target", identity: "side-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, tc.keychain, func(env targetRecaptureEnv) {
				app, ctx, opts := env.app, context.Background(), commonOpts{Format: formatText}
				now := app.Now()
				for _, acc := range []struct{ name, token string }{{"main", mainToken}, {"side", sideToken}} {
					env.setLive(liveClaude(acc.token, acc.name+"-uuid", now.Add(2*time.Hour), now.Add(27*24*time.Hour)), acc.name+"-uuid")
					code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc.name) })
					mustExit(t, constants.ExitOK, code, out)
					enrollClaudeManagedLogin(t, app, acc.name)
				}
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out)

				env.setLive(liveClaude(later, "", now.Add(8*time.Hour), now.Add(27*24*time.Hour)), tc.identity)
				live := env.readLive()
				var stderr string
				for _, target := range []string{"side", "main"} {
					code, out, errOut := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, target) })
					mustExit(t, constants.ExitOK, code, out+errOut)
					stderr += errOut
				}
				if strings.Contains(stderr, "refreshed claude/") {
					t.Errorf("a switch recaptured the global item the user settings no longer select: %q", stderr)
				}
				for _, acc := range []struct{ name, token string }{{"main", mainToken}, {"side", sideToken}} {
					snap := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, acc.name)
					if strings.Contains(snap, later) || !strings.Contains(snap, acc.token) {
						t.Errorf("snapshot claude/%s took the global item's login: %s", acc.name, snap)
					}
				}
				if got := env.readLive(); got != live {
					t.Errorf("the switch wrote the global login: %s, want %s", got, live)
				}
			})
		})
	}
}

// claudeReferenceApp has main and side captured, side live, and each account's managed
// login enrolled when enroll is set.
func claudeReferenceApp(t *testing.T, enroll bool) *App {
	t.Helper()
	app := claudeCapturedApp(t)
	if enroll {
		enrollClaudeManagedLogins(t, app, "main", "side")
	} else {
		assumeClaudeManagedLogins(app)
	}
	return app
}

// claudeCapturedApp is a home where main and side are captured and side, captured
// last, is live and active, on testApp's platform as it is.
func claudeCapturedApp(t *testing.T) *App {
	t.Helper()
	app, ctx, opts := testApp(t, nil), context.Background(), commonOpts{Format: formatText}
	for _, name := range []string{"main", "side"} {
		seedClaude(t, app, name+"Token", name+"-uuid")
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, name) })
		mustExit(t, constants.ExitOK, code, out)
	}
	return app
}

// jsonReason is the reason of a JSON error report.
func jsonReason(t *testing.T, out string) string {
	t.Helper()
	var report struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("not a JSON report: %v: %s", err, out)
	}
	return report.Reason
}

// A claude switch needs the target account's own managed login (docs/CLI.md § kae use
// Semantics): without one, or with a generation that signs in as another account, it
// stops with exit 10 and the reason before its backup and before the user settings
// are written, and --dry-run reports the same refusal.
func TestUseClaudeRefusesWithoutAManagedLogin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		enroll func(t *testing.T, app *App)
		dryRun bool
		reason string
	}{
		{name: "no managed login", reason: constants.ReloginReasonManagedLoginRequired},
		{name: "--dry-run without a managed login", dryRun: true, reason: constants.ReloginReasonManagedLoginRequired},
		{
			name:   "a generation that signs in as another account",
			enroll: func(t *testing.T, app *App) { seedClaudeGeneration(t, app, "main", "side", managedSourceFirst, true) },
			reason: constants.ReloginReasonOwnershipMismatch,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := claudeReferenceApp(t, false)
			if tc.enroll != nil {
				tc.enroll(t, app)
			}
			settings := readFile(t, app.claudeUserSettingsPath())
			backups := backupCount(t, app)
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatJSON, DryRun: tc.dryRun}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if got := jsonReason(t, out); got != tc.reason {
				t.Errorf("the refusal carries reason %q, want %s: %s", got, tc.reason, out)
			}
			if got := readFile(t, app.claudeUserSettingsPath()); got != settings {
				t.Errorf("a refused switch wrote the user settings: %s", got)
			}
			if got := backupCount(t, app); got != backups {
				t.Errorf("a refused switch took a backup: %d backups, was %d", got, backups)
			}
		})
	}
}

// A switch reads who owns the credential the target's managed login holds, once and
// under its lease (docs/CLI.md § kae use Semantics). Another account's stops it before
// the backup, and what cannot be read is one warning. After a /login as side wrote
// main's login, the record in ~/.claude.json is the only trace kae ls can report, so a
// switch back to main that could not confirm the owner leaves it. No person started an
// --auto switch, so it neither reads nor warns, and leaves that record too.
func TestUseClaudeChecksWhoOwnsTheSelectedLogin(t *testing.T) {
	const unconfirmed = "could not confirm that the managed login of claude/main"
	for _, tc := range []struct {
		name    string
		user    string // of the credential in main's login; "" for no item
		readErr error
		dryRun  bool
		auto    bool // kae use --auto, whose profile also moves codex
		reads   int
		refused bool
		warned  bool
		// traced is whether ~/.claude.json still names side afterwards.
		traced bool
	}{
		{name: "the account's own", user: "main-uuid", reads: 1},
		{name: "another account's", user: "side-uuid", reads: 1, refused: true, traced: true},
		{name: "a read past its limit", user: "side-uuid", readErr: context.DeadlineExceeded, reads: 1, warned: true, traced: true},
		{name: "no item", reads: 1, warned: true, traced: true},
		{name: "--dry-run reads nothing", user: "side-uuid", dryRun: true, traced: true},
		{name: "--auto reads nothing", user: "side-uuid", auto: true, traced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, true, func(env targetRecaptureEnv) {
				app, ctx := newRunClaudeFixture(t, env, "main", "side").app, context.Background()
				stubManagedKeychain(t, true)
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main") })
				mustExit(t, constants.ExitOK, code, out)
				signInRealHome(t, app, fixtureClaudeOAuth("side"))
				var item []byte
				if tc.user != "" {
					item = []byte(attributedClaudeCredential(refreshedToken, tc.user, app.Now().Add(time.Hour)))
				}
				reads := withKeychainDriver(app, item, tc.readErr)
				if tc.auto {
					captureCodexAuth(t, app, "main", `{"tokens":{"access_token":"codex-main"}}`)
					if _, err := app.mutateState(func(st *state.State) { delete(st.Active, constants.ToolCodex) }); err != nil {
						t.Fatal(err)
					}
					app.Config.Profiles = map[string]config.Profile{
						"main": {Accounts: map[string]string{constants.ToolClaude: "main", constants.ToolCodex: "main"}},
					}
				}
				before, backups := claudeSettingsRef(t, app), backupCount(t, app)

				code, out, stderr := captureBoth(t, func() int {
					if tc.auto {
						return runUseAuto(ctx, app, commonOpts{Format: formatJSON}, "main", true)
					}
					return runSwitch(ctx, app, commonOpts{Format: formatJSON, DryRun: tc.dryRun}, constants.ToolClaude, "main")
				})
				if tc.refused {
					mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
					if got := jsonReason(t, out); got != constants.ReloginReasonOwnershipMismatch || !strings.Contains(out, claudeReloginCommand("main")) {
						t.Errorf("the refusal must carry %s and the relogin: %s", constants.ReloginReasonOwnershipMismatch, out)
					}
					if got := backupCount(t, app); got != backups {
						t.Errorf("a refused switch took a backup: %d backups, was %d", got, backups)
					}
				} else {
					mustExit(t, constants.ExitOK, code, out+stderr)
				}
				if tc.auto && !strings.Contains(out, `"tool": "claude"`) {
					t.Fatalf("--auto did not switch claude: %s", out)
				}
				wantClaudeSettingsRef(t, app, before, "a switch to the current account")
				if len(*reads) != tc.reads {
					t.Errorf("read the login %d times, want %d", len(*reads), tc.reads)
				}
				want := 0
				if tc.warned {
					want = 1
				}
				if got := strings.Count(stderr, unconfirmed); got != want {
					t.Errorf("warned %d times, want %d: %s", got, want, stderr)
				}
				if !tc.refused {
					var row switchResult // claude's, which comes first
					if tc.auto {
						row = decodeReport[bareUseReport](t, out, "apply_report").Results[0]
					} else {
						row = decodeReport[switchReport](t, out, "switch_report").Results[0]
					}
					if got := strings.Count(fmt.Sprint(row.Warnings), unconfirmed); got != want {
						t.Errorf("the report warns %d times, want %d: %s", got, want, out)
					}
					// A dry-run reads nothing, so it cannot tell that the record stays.
					writes := slices.ContainsFunc(row.Actions, func(act action) bool { return act.Pointer == "/oauthAccount" })
					if left := tc.traced && !tc.dryRun; writes == left {
						t.Errorf("actions list the account record: %v, though the switch leaves it: %v; %s", writes, left, out)
					}
				}
				if traced := app.claudeLoginMismatchReport() != nil; traced != tc.traced {
					t.Errorf("kae ls reports the /login as side: %v, want %v", traced, tc.traced)
				}
			})
		})
	}
}

// A switch to an account whose managed login kae recorded as rejected goes on and says
// so, a dry-run too, until a new sign-in rewrites the item (docs/CLI.md § kae use
// Semantics). Without a record it asks the Keychain nothing before the switch.
func TestUseClaudeWarnsOfARejectedLogin(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		recorded, rewritten, dryRun, warns bool
	}{
		{name: "rejected", recorded: true, warns: true},
		{name: "rejected, --dry-run", recorded: true, dryRun: true, warns: true},
		{name: "signed in again since", recorded: true, rewritten: true},
		{name: "no record", dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, true, func(env targetRecaptureEnv) {
				app := newRunClaudeFixture(t, env, "main", "side").app
				app.Env.LookPath = managedClaudeFixtureLookPath
				revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: app.Now().Add(-time.Hour).Truncate(time.Second)}
				probes := 0
				probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
					probes++
					return revision, nil
				}
				if tc.recorded {
					pinned, err := app.withCanonicalClaudeData(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					capture, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
					if err != nil {
						t.Fatal(err)
					}
					_, home, err := pinned.selectedClaudeLoginHome("main")
					if err != nil {
						t.Fatal(err)
					}
					owner := pinned.claudeDeadlineOwner(t.Context(), capture, home)
					if owner == "" {
						t.Fatal("fixture has no selected login owner")
					}
					recordClaudeLoginRejection(t, app, "main", owner, revision)
				}
				if tc.rewritten {
					revision.Modified = revision.Modified.Add(time.Second)
				}
				code, out, stderr := captureBoth(t, func() int {
					return runSwitch(t.Context(), app, commonOpts{Format: formatJSON, DryRun: tc.dryRun}, constants.ToolClaude, "main")
				})
				mustExit(t, constants.ExitOK, code, out+stderr)
				warning := claudeLoginRejectedMessage("main").Error()
				if got := strings.Contains(out, warning); got != tc.warns {
					t.Errorf("the report warns = %v, want %v: %s", got, tc.warns, out)
				}
				if !tc.recorded && probes != 0 {
					t.Errorf("a preview without a recorded rejection looked the item up %d times", probes)
				}
			})
		})
	}
}

// A restore that puts back a recorded managed login points the reference at the
// generation the account selects now: a relogin since the backup moved the selection,
// often because the recorded generation expired. An account with no selection left
// stops the rollback with the command that enrolls one, and the reference stays as it
// was.
func TestRollbackPointsTheReferenceAtTheSelectedGeneration(t *testing.T) {
	for _, tc := range []struct {
		name string
		// then runs a transaction after the switches whose backup the rollback
		// targets; the reference it recorded is side's.
		then func(t *testing.T, app *App)
		// reselect changes main's selection after the backup that recorded it.
		reselect func(t *testing.T, app *App) string
		refused  bool
	}{
		{name: "a run backup", then: runSharedClaudeMain},
		{name: "a login backup", then: addClaudeAlt},
		{
			name: "a later selection",
			reselect: func(t *testing.T, app *App) string {
				return seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
			},
		},
		// A restore is never stopped by whose login the generation holds.
		{
			name: "a login of another account",
			reselect: func(t *testing.T, app *App) string {
				dir := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), managedSourceFirst)
				writeFile(t, filepath.Join(dir, ".credentials.json"), attributedClaudeCredential(refreshedToken, "side-uuid", app.Now().Add(time.Hour)))
				return dir
			},
		},
		{
			name: "no selection",
			reselect: func(t *testing.T, app *App) string {
				root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main"))
				if err := os.Remove(filepath.Join(root, claudeNativeSelectorName)); err != nil {
					t.Fatal(err)
				}
				return ""
			},
			refused: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, ctx := claudeReferenceApp(t, true), context.Background()
			opts := commonOpts{Format: formatJSON}
			for _, target := range []string{"main", "side"} {
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, target) })
				mustExit(t, constants.ExitOK, code, out)
			}
			before := claudeSettingsRef(t, app)
			want := before.Value
			if tc.then != nil {
				tc.then(t, app)
				wantClaudeSettingsRef(t, app, before, tc.name)
			}
			if tc.reselect != nil {
				want = tc.reselect(t, app)
				before = claudeSettingsRef(t, app)
			}

			code, out, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, "") })
			ref := claudeSettingsRef(t, app)
			if tc.refused {
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				if !strings.Contains(out, claudeReloginCommand("main")) {
					t.Errorf("the refusal must name the enrollment of main's managed login: %s", out)
				}
				if ref != before {
					t.Errorf("a refused rollback moved the reference: %+v, was %+v", ref, before)
				}
				return
			}
			mustExit(t, constants.ExitOK, code, out+stderr)
			if !ref.Present || canonicalPath(t, ref.Value) != canonicalPath(t, want) {
				t.Errorf("the rollback restored %+v, want main's selected generation %s", ref, want)
			}
		})
	}
}

// runSharedClaudeMain runs kae run -s claude main with a child that changes nothing.
func runSharedClaudeMain(t *testing.T, app *App) {
	t.Helper()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
	code, out, stderr := captureBoth(t, func() int {
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolClaude, "main", []string{"claude"})
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
}

// addClaudeAlt adds claude/alt through a login flow that signs the global login in
// as alt.
func addClaudeAlt(t *testing.T, app *App) {
	t.Helper()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
			`{"claudeAiOauth":{"accessToken":"altToken","subscriptionType":"max"}}`)
		writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":`+claudeOAuthAccount("alt-uuid", "alt-uuid@example.com")+`}`)
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "alt", false)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
}

// A reference that still holds the recorded value is left as it is without checking
// the account's managed login, so a busy lease cannot turn the restore of a switch
// that never wrote it into a second failure.
func TestRestoreLeavesTheRecordedReferenceWithoutACheck(t *testing.T) {
	app, ctx := claudeReferenceApp(t, true), context.Background()
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitOK, code, out)
	recorded := claudeSettingsRef(t, app)
	lease, err := app.acquireClaudeNativeLease(ctx, "main", false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if err := app.restoreClaudeUserSettingsRef(ctx, backup.SettingsRef{Present: true, Value: recorded.Value}, false); err != nil {
		t.Fatalf("the restore of the value already there checked the lease: %v", err)
	}
	wantClaudeSettingsRef(t, app, recorded, "the restore of the value already there")
}

// A backup taken while kae could not read the user settings records that, and its
// restore leaves the reference as it is.
func TestRestoreLeavesAnUnreadReference(t *testing.T) {
	app, ctx := claudeReferenceApp(t, true), context.Background()
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitOK, code, out)
	before := claudeSettingsRef(t, app)
	if err := app.restoreClaudeUserSettingsRef(ctx, backup.SettingsRef{Unread: true}, false); err != nil {
		t.Fatal(err)
	}
	wantClaudeSettingsRef(t, app, before, "the restore of an unread reference")
}

// The restore of a failed switch writes back the reference its backup recorded, and
// only when the restore covers claude.
func TestApplyBackupRestoresTheRecordedReference(t *testing.T) {
	app, ctx := claudeReferenceApp(t, true), context.Background()
	opts := commonOpts{Format: formatText}
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitOK, code, out)
	recorded := claudeSettingsRef(t, app)
	code, out = captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
	mustExit(t, constants.ExitOK, code, out)
	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil || len(metas) == 0 || metas[0].ClaudeUserSettings == nil {
		t.Fatalf("the switch to side recorded no reference: %+v, %v", metas, err)
	}
	moved := claudeSettingsRef(t, app)
	be := testBackend(t, app)

	if err := app.applyBackup(ctx, be, metas[0], map[string]bool{constants.ToolCodex: true}, false); err != nil {
		t.Fatal(err)
	}
	if got := claudeSettingsRef(t, app); got != moved {
		t.Errorf("a restore of codex alone moved the reference: %+v, was %+v", got, moved)
	}
	if err := app.applyBackup(ctx, be, metas[0], map[string]bool{constants.ToolClaude: true}, false); err != nil {
		t.Fatal(err)
	}
	if got := claudeSettingsRef(t, app); got != recorded {
		t.Errorf("the restore wrote %+v, want the recorded %+v", got, recorded)
	}
}

// A switch by reference records the selected generation's item revision with the
// observer use (docs/DATA-MODEL.md § Claude login revisions).
func TestUseClaudeRecordsTheSelectedLoginRevision(t *testing.T) {
	withTargetRecaptureEnv(t, true, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env, "main", "side")
		stubClaudeLoginRevision(t, f.app.Now().Add(-time.Hour))
		code, out := captureStdout(t, func() int {
			return runSwitch(context.Background(), f.app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
		})
		mustExit(t, constants.ExitOK, code, out)
		var ledger claudeLoginRevisions
		if err := json.Unmarshal([]byte(readFile(t, filepath.Join(f.app.Paths.DataDir, claudeLoginRevisionsFile))), &ledger); err != nil {
			t.Fatal(err)
		}
		if n := len(ledger.Revisions); n == 0 || ledger.Revisions[n-1].Observer != constants.ClaudeRevisionObserverUse {
			t.Fatalf("the switch recorded no revision as %s: %+v", constants.ClaudeRevisionObserverUse, ledger.Revisions)
		}
	})
}
