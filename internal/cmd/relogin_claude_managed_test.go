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
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestManagedClaudeReloginScopeAndPreview(t *testing.T) {
	app := testApp(t, nil)
	app.Env.GOOS, app.Env.LookPath = "darwin", managedClaudeFixtureLookPath
	t.Chdir(t.TempDir())
	ctx := t.Context()
	const tool, name = constants.ToolClaude, "main"
	saveReloginPreviewFixture(t, app, tool, &state.State{SchemaVersion: constants.SchemaVersion})
	shared := app.Paths.ClaudeSharedRunDir(name)
	for _, phase := range []struct {
		name string
		want string
		err  string
	}{
		// Outside a bound directory the named form selects the managed login,
		// also for the first enrollment and for the globally selected account.
		{name: "no managed login", want: constants.ReloginScopeSharedRun},
		{name: "selected managed login", want: constants.ReloginScopeSharedRun},
		{name: "active global and managed login", want: constants.ReloginScopeSharedRun},
	} {
		t.Run(phase.name, func(t *testing.T) {
			switch phase.name {
			case "selected managed login":
				root := claudeNativeStoreRoot(shared)
				if err := os.MkdirAll(filepath.Join(root, fixtureClaudeNativeStoreName), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
				lease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Release()
				preview := checkReloginPreview(t, app, tool, constants.ReloginScopeSharedRun, constants.ExitOK, constants.ReloginScopeSharedRun, constants.ReloginOccupancyInUse, constants.ReloginEvidenceLock)
				if strings.Contains(preview, fixtureClaudeNativeStoreName) {
					t.Fatalf("unexpected preview: %s", preview)
				}
			case "active global and managed login":
				if _, err := app.mutateState(func(s *state.State) { s.Active[tool] = name }); err != nil {
					t.Fatal(err)
				}
				checkReloginPreview(t, app, tool, "", constants.ExitOK, constants.ReloginScopeSharedRun, constants.ReloginOccupancyUnknown, "")
			}
			got, err := app.namedClaudeReloginScope(ctx, name, "")
			if phase.err == "" {
				if got != phase.want || err != nil {
					t.Fatalf("scope = %q, err = %v, want %q", got, err, phase.want)
				}
			} else {
				var commandErr *cmdError
				if !errors.As(err, &commandErr) || commandErr.reason != phase.err {
					t.Fatalf("expected reason %q, got %v", phase.err, err)
				}
			}
			for _, requested := range []string{constants.ReloginScopeDirectory, constants.ReloginScopeGlobal, constants.ReloginScopeSharedRun} {
				if actual, err := app.namedClaudeReloginScope(ctx, name, requested); actual != requested || err != nil {
					t.Fatalf("explicit scope %q became %q: %v", requested, actual, err)
				}
			}
		})
	}
}

func TestManagedClaudeReloginPreviewEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, reason                string
		change                      func(*testing.T, *App)
		selected, inferred          bool
		supported, busy, oldCapture bool
		exit                        int
		conflicts                   []reloginSettingsConflict // Path is checked apart
		hidden                      []string                  // must not appear in any output
		text                        []string                  // lines the text preview prints
		warns                       string                    // what the text preview warns of; JSON gives uncarried
		uncarried                   []reloginUncarriedSetting
	}{
		{name: "explicit first enrollment", supported: true},
		{name: "selected login", selected: true, supported: true},
		{name: "inferred shared-config route", selected: true, inferred: true, supported: true},
		{name: "inferred first enrollment", inferred: true, supported: true},
		{name: "older capture requires a backend read", selected: true, oldCapture: true},
		{name: "selected login held alone by a conversation", selected: true, busy: true, change: func(t *testing.T, app *App) {
			held, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
		}},
		{name: "selected login in use", selected: true, supported: true, busy: true, text: []string{"The relogin can run now"}, change: func(t *testing.T, app *App) {
			held, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
		}},
		{name: "browser login in progress", selected: true, change: func(t *testing.T, app *App) {
			held, err := lock.Acquire(app.Paths.LocksDir(), claudeBrowserLoginLock)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
		}},
		{name: "another account holding a lifecycle reader", supported: true, change: func(t *testing.T, app *App) {
			held, err := lock.AcquireShared(app.Paths.LocksDir(), isolationLifecycleLockName("claude"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
		}},
		{name: "lifecycle writer", selected: true, change: func(t *testing.T, app *App) {
			held, err := lock.Acquire(app.Paths.LocksDir(), isolationLifecycleLockName("claude"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
		}},
		{name: "unsupported platform", selected: true, change: func(_ *testing.T, app *App) { app.Env.GOOS = "linux" }},
		{name: "missing dedicated Chrome profile can be prepared", exit: constants.ExitOK, supported: true, change: func(_ *testing.T, app *App) { app.Config.Browser = nil }},
		{name: "missing executable", selected: true, change: func(_ *testing.T, app *App) {
			app.Env.LookPath = func(key string) (string, error) {
				if key == "security" {
					return "/usr/bin/security", nil
				}
				return "", os.ErrNotExist
			}
		}},
		{name: "missing system security", selected: true, change: func(_ *testing.T, app *App) {
			app.Env.LookPath = func(key string) (string, error) {
				if key == "security" {
					return "", os.ErrNotExist
				}
				return "/fixture/claude", nil
			}
		}},
		{name: "shadowed system security", exit: constants.ExitNotFound, change: func(_ *testing.T, app *App) {
			app.Env.LookPath = func(key string) (string, error) { return "/fixture/" + key, nil }
		}},
		{name: "malformed shared source at first enrollment", exit: constants.ExitNotFound, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), `{"theme":`)
		}},
		{name: "selected login with private trust outside the current project", selected: true, supported: true, change: func(t *testing.T, app *App) {
			writeReloginPrivateTrustFixture(t, app, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunConfigName))
		}},
		{name: "selected login with its own workspace settings", selected: true, supported: true, hidden: []string{"secret-workspace", "secret-server", "other-workspace"}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunConfigName),
				`{"mcpServers":{"secret-server":{"command":"x"}},"projects":{"/secret-workspace":{"hasTrustDialogAccepted":true,"disabledMcpServers":["a"]},"/other-workspace":{"disabledMcpServers":["b"]}}}`)
		}},
		{name: "outgoing config missing beside its records", selected: true, supported: true, warns: "claude/main is missing; the settings it had inherited (theme) follow the real home\n", uncarried: []reloginUncarriedSetting{{constants.ReloginSettingTheme, 1, constants.ReloginSettingFollowsShared}}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunInheritanceName), `{"/theme":["-"]}`)
		}},
		{
			name: "outgoing config missing beside a consent", selected: true, supported: true, hidden: []string{"secret-workspace"},
			warns: "of the settings it had inherited (theme, workspace trust), workspace trust and account-move approvals are not inherited again",
			uncarried: []reloginUncarriedSetting{
				{constants.ReloginSettingWorkspaceTrust, 1, constants.ReloginSettingNotInherited},
				{constants.ReloginSettingTheme, 1, constants.ReloginSettingFollowsShared},
			},
			change: func(t *testing.T, app *App) {
				writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunInheritanceName),
					`{"/theme":["`+claudeRunValueDigest(json.RawMessage(`"dark"`))+`"],"`+claudeRunTrustPointer("/secret-workspace")+`":["`+claudeRunValueDigest(json.RawMessage("true"))+`"]}`)
			},
		},
		{
			name: "an approval the outgoing store changed", selected: true, supported: true, warns: "into the new login's store (account-move approvals)",
			uncarried: []reloginUncarriedSetting{{constants.ReloginSettingApprovals, 1, constants.ReloginSettingLeftBehind}},
			hidden:    []string{"11111111-1111", "login:"},
			change: func(t *testing.T, app *App) {
				const key = "login:11111111-1111-1111-1111-111111111111:22222222-2222-2222-2222-222222222222>login:33333333-3333-3333-3333-333333333333:44444444-4444-4444-4444-444444444444"
				store := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName)
				writeFile(t, filepath.Join(store, claudeRunConfigName), `{"approvedAccountMoves":{"`+key+`":false}}`)
				writeFile(t, filepath.Join(store, claudeRunInheritanceName), `{"`+claudeRunApprovalPrefix+key+`":["`+claudeRunValueDigest(json.RawMessage("true"))+`"]}`)
			},
		},
		{
			name: "outgoing projects is not an object", selected: true, reason: constants.ReloginReasonClaudeSettingsConflict, hidden: []string{`"projects"`},
			conflicts: []reloginSettingsConflict{{Kind: constants.ReloginConflictUnreadableConfig, Item: claudeRunConfigName}},
			text:      []string{"Blocking item: unreadable_config .claude.json", "so that kae can read it"},
			change: func(t *testing.T, app *App) {
				writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunConfigName), `{"projects":[]}`)
			},
		},
		{name: "first enrollment with private settings", supported: true, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir("main"), claudeRunConfigName), `{"theme":"light"}`)
			if err := os.MkdirAll(app.credStoreDir(constants.ToolClaude, "main"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "shared source link loop", reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []reloginSettingsConflict{{Kind: constants.ReloginConflictSharedSource, Item: "CLAUDE.md"}}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
			if err := os.Symlink("CLAUDE.md", filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dangling shared source link", reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []reloginSettingsConflict{{Kind: constants.ReloginConflictSharedSource, Item: "CLAUDE.md"}}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
			if err := os.Symlink("missing.md", filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "environment override", selected: true, change: func(_ *testing.T, app *App) {
			app.Env.LookupEnv = func(key string) (string, bool) { return "", key == "CLAUDE_CONFIG_DIR" }
		}},
		{name: "settings override", exit: constants.ExitNotFound, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"env":{"ANTHROPIC_BASE_URL":"https://example.com"}}`)
		}},
		{name: "invalid selector", exit: constants.ExitUnsafeRefused, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), claudeNativeSelectorName), "bad\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(home, nil)
			t.Chdir(t.TempDir())
			configureBrowserVerificationFixture(t, app)
			app.Env.LookPath = managedClaudeFixtureLookPath
			app.Config.Browser.Accounts[constants.ToolClaude] = app.Config.Browser.Accounts[constants.ToolCodex]
			refuseReloginPreviewTestLaunch(t)
			captured := account.Account{
				Tool: "claude", Name: "main", Identity: "you@example.com", CapturedAt: app.Now(),
			}
			if !tc.oldCapture {
				captured.ClaudeIdentityDigest = claude.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-user", "you@example.com")))
			}
			if err := account.Save(app.Paths.AccountDir("claude", "main"), captured); err != nil {
				t.Fatal(err)
			}
			shared := app.Paths.ClaudeSharedRunDir("main")
			if tc.selected {
				root := claudeNativeStoreRoot(shared)
				if err := os.MkdirAll(filepath.Join(root, fixtureClaudeNativeStoreName), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
			}
			if tc.change != nil {
				tc.change(t, app)
			}
			_, storeErr := os.Lstat(shared)
			// Outside a bound directory the unscoped named form is the
			// shared-config one, first enrollment included, wherever the
			// managed relogin can run; elsewhere it keeps the earlier
			// inference (TestClaudeReloginWithoutTheManagedRoute).
			// There a selected managed login is still the only scope found.
			want := constants.ReloginScopeSharedRun
			if !app.claudeManagedReloginAvailable() && !tc.selected {
				want = ""
			}
			if scope, err := app.namedClaudeReloginScope(t.Context(), "main", ""); scope != want || err != nil {
				t.Fatalf("unscoped apply inferred %q: %v", scope, err)
			}
			scope := "shared-config"
			if tc.inferred {
				scope = ""
			}
			preview := func(t *testing.T, wantReason string, wantSupported bool, conflicts []reloginSettingsConflict) {
				t.Helper()
				code, stdout, stderr := captureBoth(t, func() int {
					return runReloginPreview(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, "claude", "main", scope)
				})
				mustExit(t, tc.exit, code, stdout+stderr)
				var result struct {
					Tool, Account, Scope, Occupancy, Reason string
					ApplySupported                          *bool                     `json:"apply_supported"`
					Conflicts                               []reloginSettingsConflict `json:"conflicts"`
					Uncarried                               []reloginUncarriedSetting `json:"uncarried_settings"`
				}
				if stderr != "" || json.Unmarshal([]byte(stdout), &result) != nil {
					t.Fatalf("preview stdout=%q stderr=%q", stdout, stderr)
				}
				// The outgoing store's files are named; a shared setting is not.
				for i, c := range result.Conflicts {
					wantPath := c.Kind != constants.ReloginConflictSharedLink && c.Kind != constants.ReloginConflictSharedSource
					if wantPath != (strings.HasSuffix(c.Path, claudeRunConfigName) || strings.HasSuffix(c.Path, claudeRunInheritanceName)) {
						t.Fatalf("conflict %+v has the wrong path: %s", c, stdout)
					}
					result.Conflicts[i].Path = ""
				}
				if !slices.Equal(result.Conflicts, conflicts) {
					t.Fatalf("conflicts = %+v, want %+v: %s", result.Conflicts, conflicts, stdout)
				}
				if !slices.Equal(result.Uncarried, tc.uncarried) {
					t.Fatalf("uncarried_settings = %+v, want %+v: %s", result.Uncarried, tc.uncarried, stdout)
				}
				for _, secret := range tc.hidden {
					if strings.Contains(stdout, secret) {
						t.Fatalf("preview disclosed %q: %s", secret, stdout)
					}
				}
				if (tc.exit == constants.ExitOK && result.Reason != wantReason) ||
					wantSupported && (result.ApplySupported == nil || !*result.ApplySupported) ||
					!wantSupported && result.ApplySupported != nil {
					t.Fatalf("unexpected capability: %s", stdout)
				}
				if tc.exit == constants.ExitOK && (result.Tool != "claude" || result.Account != "main" ||
					result.Scope != "shared-config" || (result.Occupancy == "in_use") != tc.busy) {
					t.Fatalf("unexpected exact preview: %s", stdout)
				}
			}
			preview(t, tc.reason, tc.supported, tc.conflicts)
			if len(tc.text) != 0 || tc.warns != "" {
				code, stdout, stderr := captureBoth(t, func() int {
					return runReloginPreview(t.Context(), app, commonOpts{Format: formatText, DryRun: true}, "claude", "main", scope)
				})
				mustExit(t, constants.ExitOK, code, stdout+stderr)
				if (stderr == "") != (tc.warns == "") || !strings.Contains(stderr, tc.warns) {
					t.Fatalf("text preview stderr = %q, want %q", stderr, tc.warns)
				}
				for _, want := range tc.text {
					if !strings.Contains(stdout, want) {
						t.Fatalf("text preview lacks %q:\n%s", want, stdout)
					}
				}
				for _, secret := range tc.hidden {
					if strings.Contains(stdout+stderr, secret) {
						t.Fatalf("text preview disclosed %q:\n%s%s", secret, stdout, stderr)
					}
				}
			}
			if errors.Is(storeErr, os.ErrNotExist) && tc.exit == constants.ExitOK && tc.reason == "" {
				if _, err := os.Lstat(shared); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("preview created a store: %v", err)
				}
			}
		})
	}
}

func TestManagedClaudeReloginSelectsOnlyVerifiedStore(t *testing.T) {
	for _, tc := range []struct {
		name, reason, lateChange, scheduled, review                                                                   string
		wantExit                                                                                                      int
		busy, mismatch, cancel, unclear, virgin, localSettings, localLinkOverride, trust, trustDeclined, removedTrust bool
		rotate, missingCredential, inheritedTrust, revokedTrust, handoff, firstProfile                                bool
		// active makes the account kae's current Claude account, whose relogin
		// points user settings without an entry at the new login; text reads the
		// text output, and switchBusy holds the Claude tool lock, so the switch
		// after the login cannot run.
		active, text, switchBusy bool
		// exported runs the relogin from a shell activated in a bound
		// directory: the fragment's values are in the environment.
		exported bool
		// keychain stores the new login in the Keychain, as Claude Code does on
		// macOS, instead of a credentials file; deadlineUnread makes the
		// official status of the selected login fail, so the re-login records
		// no deadline for it; revisionChanged changes the selected login's
		// Keychain item after its deadline was read, so nothing is published.
		keychain, deadlineUnread, revisionChanged bool
	}{
		{name: "verified"},
		{name: "prepare profile in one step", firstProfile: true},
		{name: "review creates first selector and dedicated profile", firstProfile: true, review: "missing"},
		{name: "review keeps existing empty selector", firstProfile: true, review: "present"},
		{name: "review rejects replaced empty selector", firstProfile: true, review: "replace before", reason: constants.ReloginReasonBrowserProfileChanged},
		{name: "review rejects a selector replaced during login", firstProfile: true, review: "replace during", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "fresh browser handoff", handoff: true},
		{name: "verified rotation retains outgoing login", rotate: true},
		{name: "keychain login records its deadline at once", keychain: true},
		{name: "keychain rotation replaces the outgoing deadline record", rotate: true, keychain: true},
		{name: "keychain rotation whose new deadline cannot be read shows no outgoing deadline", rotate: true, keychain: true, deadlineUnread: true},
		{name: "keychain login whose item changes before publication records nothing", keychain: true, revisionChanged: true},
		{name: "keychain login reviewed in the native app records its deadline", firstProfile: true, review: "present", keychain: true},
		{name: "keychain first login reviewed in the native app records its deadline", firstProfile: true, review: "missing", keychain: true},
		{name: "scheduled login selects valid successor", rotate: true, scheduled: "success"},
		{name: "scheduled login rejects a non-advancing deadline", rotate: true, scheduled: "same deadline", reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "scheduled login rejects changed Keychain route at publication", rotate: true, scheduled: "changed route", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "scheduled login rejects a changed item at the same address", rotate: true, scheduled: "changed item", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "scheduled login rejects an updated item at the same address", rotate: true, scheduled: "updated item", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "scheduled login retains a candidate when its first revision changes", rotate: true, scheduled: "unstable revision", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "scheduled deadline preserves a typed review refusal", rotate: true, scheduled: "review refused", reason: constants.ReloginReasonBrowserProfileChanged},
		{name: "scheduled login refuses a replaced candidate before reading its deadline", rotate: true, scheduled: "candidate during revision", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "scheduled login retains candidate when status writer may still run", rotate: true, scheduled: "status writer", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "verified candidate lost its credential", missingCredential: true, reason: constants.ReloginReasonUnavailable},
		{name: "verified generation is replaced before publication", lateChange: "candidate", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "wrong workspace with same email", mismatch: true, reason: constants.ReloginReasonOwnershipUnverified},
		{name: "beside open conversations and a quota read", busy: true, rotate: true},
		{name: "canceled after approval", cancel: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "canceled first login", cancel: true, virgin: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "local settings file without shared counterpart", localLinkOverride: true, reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "private trust outside the current project is carried", trust: true},
		{name: "cleared local trust stays cleared", trustDeclined: true},
		{name: "removed trust stays removed without a private config", removedTrust: true},
		{name: "private preferences are carried", localSettings: true},
		{name: "two inherited ordinary projects survive renewal", rotate: true, inheritedTrust: true},
		{name: "revoked shared trust is not copied", rotate: true, inheritedTrust: true, revokedTrust: true},
		{name: "data alias changes during approval", rotate: true, lateChange: "data alias", reason: constants.ReloginReasonUnavailable},
		{name: "private preferences that appear during approval are carried", rotate: true, lateChange: "private"},
		{name: "a save under Claude's lock before the final read is carried", rotate: true, lateChange: "save"},
		{name: "shared source link loops during approval", rotate: true, lateChange: "link", reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "shared source link dangles during approval", rotate: true, lateChange: "dangling", reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "shared config becomes malformed during first approval", virgin: true, lateChange: "source", wantExit: constants.ExitUnsafeRefused},
		{name: "executable disappears during first approval", virgin: true, lateChange: "executable", wantExit: constants.ExitUnsupported},
		{name: "security is shadowed during first approval", virgin: true, lateChange: "security", wantExit: constants.ExitUnsafeRefused},
		{name: "writer might still be running", unclear: true, reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "current account without a user settings entry moves ordinary terminals", active: true},
		{name: "current account move in the text output", active: true, text: true},
		{name: "current account whose switch cannot run keeps the login", active: true, switchBusy: true},
		{name: "current account from an activated bound directory", active: true, exported: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.handoff {
				env["KAE_RELOGIN_HEADLESS"] = "1"
			}
			if tc.active {
				// The switch that follows reads the global login from a file.
				env[constants.EnvKaeClaudeDriver] = constants.DriverValueFile
			}
			homeDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(homeDir, env)
			t.Chdir(t.TempDir())
			configureBrowserVerificationFixture(t, app)
			lookPath := managedClaudeFixtureLookPath
			app.Env.LookPath = func(key string) (string, error) { return lookPath(key) }
			app.Env.Username = "main"
			app.Config.Browser.Accounts[constants.ToolClaude] = app.Config.Browser.Accounts[constants.ToolCodex]
			const name = "main"
			const email = "you@example.com"
			record := claudeOAuthAccount("fixture-user", email)
			expected := claude.OAuthIdentityDigest([]byte(record))
			if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, name), account.Account{
				Tool: constants.ToolClaude, Name: name, Identity: email,
				CapturedAt: app.Now(), ClaudeIdentityDigest: expected,
			}); err != nil {
				t.Fatal(err)
			}
			if tc.firstProfile {
				app.Config.Browser = nil
			}
			if tc.active {
				ref := account.SecretRef(constants.ToolClaude, name, claude.OAuthIdentityArtifact)
				if err := testBackend(t, app).Set(t.Context(), ref, []byte(record)); err != nil {
					t.Fatal(err)
				}
				if tc.switchBusy {
					held, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolClaude)
					if err != nil {
						t.Fatal(err)
					}
					defer held.Release()
				}
				if _, err := app.mutateState(func(st *state.State) {
					st.Active = map[string]string{constants.ToolClaude: name}
				}); err != nil {
					t.Fatal(err)
				}
				// The real user settings exist without a credential directory entry.
				writeFile(t, app.claudeUserSettingsPath(), "{}")
				if tc.exported {
					dir := seedClaudePin(t, app, name)
					exportClaudeBinding(app, app.Paths.SharedDir(paths.PinID(dir), constants.ToolClaude), app.credStoreDir(constants.ToolClaude, name))
				}
			}
			if tc.scheduled != "" {
				app.Config.Browser = nil
				if !app.provisionDedicatedChromeSelection(t.Context(), constants.ToolClaude, name) {
					t.Fatal("could not prepare the dedicated Chrome profile")
				}
				profile := app.reloginChromeProfile(constants.ToolClaude, name)
				writeFile(t, filepath.Join(dedicatedChromeRoot(app.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")
			}
			const first = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
			const second = "https://claude.ai/oauth/authorize?state=second&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
			var firstStore string
			if tc.handoff {
				app.Config.Browser = nil
				if !app.provisionDedicatedChromeSelection(t.Context(), constants.ToolClaude, name) {
					t.Fatal("could not prepare the dedicated Chrome profile")
				}
				stubHeadlessReloginTimeout(t, first, os.ErrDeadlineExceeded, false)
				oldOpen := runner.QueryBounded
				t.Cleanup(func() { runner.QueryBounded = oldOpen })
				runner.QueryBounded = func(_ context.Context, dir string, executable string, args ...string) (string, int) {
					if executable != "/usr/bin/open" {
						return oldOpen(t.Context(), dir, executable, args...)
					}
					if !slices.Contains(args, second) || slices.Contains(args, first) {
						t.Fatal("expected a fresh authorization in Chrome")
					}
					return "", 0
				}
			}

			legacy := filepath.Join(app.credStoreDir(constants.ToolClaude, name), ".credentials.json")
			if !tc.virgin {
				writeFile(t, legacy, "legacy file remained")
			}
			var previous string
			if tc.rotate {
				root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
				previous = filepath.Join(root, fixtureClaudeNativeStoreName)
				if tc.scheduled == "" {
					writeFile(t, filepath.Join(previous, ".credentials.json"), "outgoing provider login")
				}
				writeFile(t, filepath.Join(previous, ".claude.json"), `{"oauthAccount":`+record+`}`)
				writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
				if tc.scheduled == "" {
					// The outgoing login's deadline record, which the new
					// selection no longer matches.
					stale, err := json.Marshal(claudeDeadlineReceipt{
						Version: constants.SchemaVersion, Binding: strings.Repeat("0", 64),
						ObservedAt: app.Now().Add(-time.Hour).UTC(), End: []byte(`"` + app.Now().Add(48*time.Hour).UTC().Format(time.RFC3339) + `"`),
					})
					if err != nil {
						t.Fatal(err)
					}
					writeFile(t, filepath.Join(root, claudeDeadlineFile), string(stale))
				}
				var err error
				previous, err = filepath.EvalSymlinks(previous)
				if err != nil {
					t.Fatal(err)
				}
			}
			// A bound directory that opted into the managed login follows a
			// successful selection change and keeps the previous one otherwise.
			var optedIn string
			if tc.rotate {
				optedIn = seedClaudePin(t, app, name)
				if err := app.adoptClaudeManagedPin(t.Context(), optedIn, name); err != nil {
					t.Fatal(err)
				}
			}
			sharedSource := filepath.Join(app.Env.Home, claudeRunConfigName)
			var projects []string
			var trustFixture []string
			if tc.inheritedTrust {
				for range 2 {
					dir, err := filepath.EvalSymlinks(t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					projects = append(projects, dir)
				}
				accepted := func(dir string) string {
					return mustClaudeRunJSON(t, dir) + `:{"hasTrustDialogAccepted":true}`
				}
				writeFile(t, sharedSource, `{"projects":{`+accepted(projects[0])+","+accepted(projects[1])+`}}`)
				approvalDir, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				for _, dir := range projects {
					t.Chdir(dir)
					if err := app.inheritClaudeRunSettings(t.Context(), previous); err != nil {
						t.Fatal(err)
					}
				}
				t.Chdir(approvalDir)
				if tc.revokedTrust {
					writeFile(t, sharedSource, `{"projects":{`+accepted(projects[0])+`}}`)
				}
			}
			if tc.localSettings {
				writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir(name), claudeRunConfigName), `{"theme":"light"}`)
			}
			if tc.localLinkOverride {
				writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir(name), "settings.json"), `{"theme":"light"}`)
			}
			if tc.trust {
				trustFixture = writeReloginPrivateTrustFixture(t, app, filepath.Join(app.Paths.ClaudeSharedRunDir(name), claudeRunConfigName))
			}
			if tc.trustDeclined {
				workspaces := claudeRunWorkspaces(t.Context())
				if len(workspaces) == 0 {
					t.Fatal("missing workspace fixture")
				}
				path, err := json.Marshal(workspaces[0])
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
					`{"projects":{`+string(path)+`:{"hasTrustDialogAccepted":true}}}`)
				writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir(name), claudeRunConfigName),
					`{"projects":{`+string(path)+`:{"hasTrustDialogAccepted":false}}}`)
			}
			if tc.removedTrust {
				writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir(name), claudeRunInheritanceName),
					`{"/projects/~1another-project/hasTrustDialogAccepted":["-"]}`)
			}

			selectorRoot := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
			replaceSelector := func() {
				t.Helper()
				if err := os.Rename(selectorRoot, selectorRoot+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(selectorRoot, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.review != "" {
				if tc.review != "missing" {
					if err := os.MkdirAll(selectorRoot, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				profile := app.previewReloginChromeProfile(t.Context(), constants.ToolClaude, name)
				env[reviewedChromeProfileEnv] = app.chromeReviewID(t.Context(), profile)
				if len(env[reviewedChromeProfileEnv]) != 64 {
					t.Fatal("expected a review ID for a first enrollment")
				}
				if tc.review == "replace before" {
					replaceSelector()
				}
			}

			if tc.busy {
				held, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
				elsewhere := *app
				elsewhere.Paths.RuntimeDir = t.TempDir()
				native, err := elsewhere.acquireClaudeNativeLease(t.Context(), name, true, false)
				if err != nil {
					t.Fatal(err)
				}
				defer native.Release()
				quota, err := elsewhere.acquireClaudeDataLease(t.Context(), claude.StoreQuotaLeasePrefix, name, false, false)
				if err != nil {
					t.Fatal(err)
				}
				defer quota.Release()
			}
			if tc.lateChange == "save" {
				held := claudeConfigLockHeld
				t.Cleanup(func() { claudeConfigLockHeld = held })
				claudeConfigLockHeld = func(target string) {
					if target != filepath.Join(previous, claudeRunConfigName) {
						t.Errorf("the relogin holds the save lock of %s", target)
					}
					writeFile(t, target, `{"theme":"light"}`)
				}
			}
			originalData := app.Paths.DataDir
			var alternateData string
			if tc.lateChange == "data alias" {
				alternateData = t.TempDir()
				app.Paths.DataDir = filepath.Join(t.TempDir(), "data")
				if err := os.Symlink(originalData, app.Paths.DataDir); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var home string
			discards := 0
			stage := func(ctx context.Context, binary string, _ adapter.Env, selected string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
				if binary != "/fixture/claude" || !validClaudeNativeStoreName(filepath.Base(selected)) {
					t.Fatal("wrong staged command or directory")
				}
				if tc.firstProfile {
					profile := app.reloginChromeProfile(constants.ToolClaude, name)
					if profile == nil || !profile.Dedicated || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
						t.Fatal("the ordinary named command did not prepare the dedicated profile")
					}
				}
				home = selected
				// A conversation can open beside a person's relogin and not beside a
				// scheduled one. Whoever needs the account alone waits for both.
				wantShared := error(nil)
				if tc.scheduled != "" {
					wantShared = lock.ErrBusy
				}
				runtimeLease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				runtimeLease.Close()
				if !errors.Is(err, wantShared) {
					t.Fatalf("shared runtime lease during enrollment: %v, want %v", err, wantShared)
				}
				runtimeLease, err = lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				runtimeLease.Close()
				if !errors.Is(err, lock.ErrBusy) {
					t.Fatalf("a restore or a preparation can run during enrollment: %v", err)
				}
				other := *app
				other.Paths.RuntimeDir = t.TempDir()
				lease, err := other.acquireClaudeNativeLease(ctx, name, true, true)
				lease.Close()
				if (exitOf(err) == constants.ExitLockBusy) != (tc.scheduled != "") {
					t.Fatalf("shared native lease of another runtime during enrollment: %v", err)
				}
				if tc.lateChange != "data alias" {
					if _, err := other.claudeRenameLease(ctx, name, "alt"); exitOf(err) != constants.ExitLockBusy {
						t.Fatalf("a rename can run during enrollment: %v", err)
					}
					if _, _, err := other.claudeManagedAdoption(ctx, name); exitOf(err) != constants.ExitLockBusy {
						t.Fatalf("a reference can be written during enrollment: %v", err)
					}
					if _, _, err := other.checkManagedClaudeRelogin(ctx, name, true, true); exitOf(err) != constants.ExitLockBusy {
						t.Fatalf("a second relogin can start from another runtime: %v", err)
					}
				}
				if tc.handoff {
					if firstStore == "" {
						firstStore = selected
						return claude.BrowserLoginIdentity{}, nil, open(ctx, first)
					}
					if _, err := os.Lstat(firstStore); !os.IsNotExist(err) || selected == firstStore {
						t.Fatal("first Claude generation survived the fresh handoff")
					}
					if err := open(ctx, second); err != nil {
						t.Fatal(err)
					}
				}
				observed := record
				if tc.mismatch {
					observed = strings.Replace(observed, "org-1", "another-organization", 1)
				}
				writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+observed+`}`)
				if !tc.missingCredential && tc.scheduled == "" && !tc.keychain {
					writeFile(t, filepath.Join(home, ".credentials.json"), "new provider login")
				}
				discard := func(cleanCtx context.Context) error {
					discards++
					if cleanCtx.Err() != nil {
						t.Fatal("cleanup inherited cancellation")
					}
					return nil
				}
				switch tc.lateChange {
				case "candidate":
					if err := os.Rename(home, home+"-old"); err != nil {
						t.Fatal(err)
					}
					writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+observed+`}`)
					writeFile(t, filepath.Join(home, ".credentials.json"), "replacement login")
				case "data alias":
					if err := os.Remove(app.Paths.DataDir); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(alternateData, app.Paths.DataDir); err != nil {
						t.Fatal(err)
					}
				case "private":
					// An open conversation can change its settings during the approval.
					writeFile(t, filepath.Join(previous, claudeRunConfigName), `{"theme":"light"}`)
				case "link", "dangling":
					writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
					target := "skills"
					if tc.lateChange == "dangling" {
						target = "missing"
					}
					if err := os.Symlink(target, filepath.Join(app.Env.Home, ".claude", "skills")); err != nil {
						t.Fatal(err)
					}
				case "source":
					writeFile(t, sharedSource, `{"theme":`)
				case "executable", "security":
					lookPath = func(key string) (string, error) {
						if tc.lateChange == "executable" && key == "claude" {
							return "", os.ErrNotExist
						}
						if tc.lateChange == "security" && key == "security" {
							return "/fixture/security", nil
						}
						return managedClaudeFixtureLookPath(key)
					}
				}
				if tc.review == "replace during" {
					replaceSelector()
				}

				if tc.cancel {
					cancel()
				}
				if tc.unclear {
					return claude.BrowserLoginIdentity{}, discard, claude.ErrBrowserLoginCleanup
				}
				return claude.BrowserLoginIdentity{Email: email, WorkspaceDigest: claude.OAuthIdentityDigest([]byte(observed))}, discard, nil
			}
			knownConflict := tc.reason == constants.ReloginReasonClaudeSettingsConflict && tc.lateChange == ""
			wantSuccess := tc.reason == "" && tc.wantExit == 0
			newDeadline := app.Now().Add(30 * 24 * time.Hour).Truncate(time.Second).UTC()
			newRevision := keychain.LoginItemRevision{Identity: [32]byte{2}, Modified: app.Now().Add(-time.Minute).Truncate(time.Second)}
			withRunWithEnv(t, func(_ context.Context, _ []string, binary string, args ...string) (string, string, int) {
				if binary != "/usr/bin/security" || !slices.Equal(args, []string{"find-generic-password", "-s", claude.NativeConfigKeychainNamespace(home), "-a", "main"}) {
					t.Fatalf("unexpected Keychain lookup %s %q", binary, args)
				}
				if tc.scheduled != "" || tc.keychain {
					return "", "", 0
				}
				return "", keychain.NotFoundMarker, 44
			}, func() {
				if tc.scheduled != "" {
					started := app.Now()
					currentDeadline := started.Add(time.Hour)
					capture, valid := app.claudeBrowserCapture(ctx, name)
					if !valid {
						t.Fatal("invalid registered Claude capture")
					}
					stubClaudeDeadlineRevisionFromSelected(t)
					revisionReads := 0
					schedule := &claudeBrowserSchedule{
						configuredData: app.Paths.DataDir,
						capture:        capture,
						allowed:        func(context.Context) bool { return true },
						observe: func(ctx context.Context, _ string, _ adapter.Env, selected string, check func(context.Context) error) (claude.LoginDeadline, error) {
							if selected != previous {
								t.Fatal("deadline observed from the wrong selected store")
							}
							return claude.LoginDeadline{Reported: true, Latest: currentDeadline}, check(ctx)
						},
						deadline: func(_ context.Context, _ string, _ adapter.Env, selected string) (claude.LoginDeadline, error) {
							if tc.scheduled == "same deadline" {
								return claude.LoginDeadline{Reported: true, Latest: currentDeadline}, nil
							}
							if selected != home {
								t.Fatalf("deadline read from an unexpected store %q", selected)
							}
							if tc.scheduled == "candidate during revision" {
								t.Fatal("provider status reached the replacement generation")
							}
							if tc.scheduled == "unstable revision" {
								t.Fatal("deadline was read after the initial revision changed")
							}
							if tc.scheduled == "review refused" {
								return claude.LoginDeadline{}, errReviewedChromeProfileChanged()
							}
							if tc.scheduled == "status writer" {
								return claude.LoginDeadline{}, runner.ErrOwnedGroupStillRunning
							}
							return claude.LoginDeadline{Reported: true, Latest: currentDeadline.Add(24 * time.Hour)}, nil
						},
						revision: func(_ context.Context, _ adapter.Env, selected string) (keychain.LoginItemRevision, error) {
							if selected == previous {
								return keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: started.Add(-time.Minute).Truncate(time.Second)}, nil
							}
							if selected != home {
								t.Fatalf("Keychain check received an unexpected store %q", selected)
							}
							revisionReads++
							if tc.scheduled == "candidate during revision" && revisionReads == 1 {
								if err := os.Rename(home, home+"-old"); err != nil {
									t.Fatal(err)
								}
								writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+record+`}`)
							}
							out := keychain.LoginItemRevision{Modified: app.Now().Add(-time.Minute)}
							out.Identity[0] = 1
							if tc.scheduled == "unstable revision" {
								out.Modified = started
								if revisionReads == 1 {
									app.Now = func() time.Time { return started.Add(time.Second - time.Millisecond) }
								} else {
									out.Identity[0]++
									app.Now = func() time.Time { return started.Add(time.Second) }
								}
							}
							if revisionReads > 1 {
								switch tc.scheduled {
								case "changed route":
									return keychain.LoginItemRevision{}, os.ErrInvalid
								case "changed item":
									out.Identity[0]++
								case "updated item":
									out.Modified = out.Modified.Add(time.Second)
								}
							}
							return out, nil
						},
					}
					originalReader := selectedClaudeBrowserRevision
					t.Cleanup(func() { selectedClaudeBrowserRevision = originalReader })
					selectedClaudeBrowserRevision = func(ctx context.Context, app *App, home string) (keychain.LoginItemRevision, error) {
						return schedule.revision(ctx, app.Env, home)
					}
					err = app.reloginManagedClaudeWithSchedule(ctx, name, stage, false, schedule)
					if tc.scheduled == "success" || tc.scheduled == "same deadline" {
						capture, valid := app.claudeBrowserCapture(ctx, name)
						observed := app.readClaudeLoginObservation(ctx, capture, app.Now())
						want := currentDeadline
						if tc.scheduled == "success" {
							want = currentDeadline.Add(24 * time.Hour)
						}
						if !valid || observed == nil || !observed.LatestExpiresAt.Equal(want) {
							t.Fatalf("wrong observation after attempted adoption: %+v, want %v", observed, want)
						}
					}
					return
				}
				// The official status and Keychain item of the login the
				// re-login selects.
				stubClaudeDeadlineRevisionFromSelected(t)
				originalRevision, originalDeadline := selectedClaudeBrowserRevision, reloginClaudeDeadline
				t.Cleanup(func() { selectedClaudeBrowserRevision, reloginClaudeDeadline = originalRevision, originalDeadline })
				revisionReads := 0
				selectedClaudeBrowserRevision = func(_ context.Context, _ *App, selected string) (keychain.LoginItemRevision, error) {
					if selected != home {
						return keychain.LoginItemRevision{}, os.ErrInvalid
					}
					revisionReads++
					if tc.revisionChanged && revisionReads > 1 {
						changed := newRevision
						changed.Modified = changed.Modified.Add(time.Second)
						return changed, nil
					}
					return newRevision, nil
				}
				reloginClaudeDeadline = func(_ context.Context, _ *App, binary, selected string) (claude.LoginDeadline, error) {
					if binary != "/fixture/claude" || selected != home {
						t.Errorf("deadline read %s for %q, want the selected login %q", binary, selected, home)
					}
					if tc.deadlineUnread {
						return claude.LoginDeadline{}, os.ErrInvalid
					}
					return claude.LoginDeadline{Reported: true, Latest: newDeadline}, nil
				}
				if !wantSuccess {
					_, err = app.reloginManagedClaude(ctx, name, stage, tc.firstProfile)
					return
				}
				scope := constants.ReloginScopeSharedRun
				if tc.rotate {
					scope = ""
				}
				format := formatJSON
				if tc.text {
					format = formatText
				}
				code, stdout, stderr := captureBoth(t, func() int {
					return runNamedClaudeRelogin(ctx, app, commonOpts{Format: format}, name, scope, stage)
				})
				mustExit(t, constants.ExitOK, code, stdout+stderr)
				// The new output names the account and the backup only.
				for _, private := range []string{email, "fixture-user", "new provider login"} {
					if strings.Contains(stdout+stderr, private) {
						t.Fatalf("relogin output carries %q: stdout=%q stderr=%q", private, stdout, stderr)
					}
				}
				if strings.Contains(stderr, "kae pin") {
					t.Fatalf("the relogin warned that a global change misses the bound directory: %q", stderr)
				}
				moved := tc.active && !tc.switchBusy
				// The switch's own recapture notes that this fixture's global
				// login is empty, as kae use claude does.
				stderr = strings.ReplaceAll(stderr, "kae: warning: claude is logged out; snapshot claude/main left unchanged\n", "")
				if moved {
					ref, err := app.readClaudeUserSettingsRef()
					if err != nil || !ref.Present || canonicalPath(t, ref.Value) != canonicalPath(t, home) {
						t.Fatalf("user settings reference = %+v, %v; want the new login %s; stdout=%q stderr=%q", ref, err, home, stdout, stderr)
					}
				}
				if tc.switchBusy {
					if !strings.Contains(stderr, "ordinary Claude terminals do not use it yet") || !strings.Contains(stderr, claudeManagedUseCommand(name)) {
						t.Fatalf("the failed switch does not warn with kae use: %q", stderr)
					}
				} else if tc.removedTrust {
					if strings.Count(stderr, "warning") != 1 || !strings.Contains(stderr, "of the settings it had inherited (workspace trust)") {
						t.Fatalf("stderr = %q, want one warning of the missing configuration", stderr)
					}
				} else if stderr != "" {
					t.Fatalf("unexpected warning: %q", stderr)
				}
				if tc.text {
					if !strings.Contains(stdout, "Ordinary Claude terminals now use the managed login of claude/main (backup ") {
						t.Fatalf("text output does not name the move: %q", stdout)
					}
					if !strings.Contains(stdout, "already open from kae run keep their previous login; the next one you start uses the new login") {
						t.Fatalf("text output does not say what open conversations use: %q", stdout)
					}
					return
				}
				report := decodeReport[managedClaudeSelectionReport](t, stdout, "relogin_claude_managed_report")
				want := managedClaudeSelectionReport{managedClaudeReloginReport: managedClaudeReloginReport{
					SchemaVersion: 1, Tool: "claude", Account: name, Scope: "shared-config", Status: "applied",
				}}
				if moved {
					if report.BackupID == "" {
						t.Fatal("the move reported no backup")
					}
					want.UserSettingsReferenceWritten, want.BackupID = true, report.BackupID
				}
				if report != want {
					t.Fatalf("unexpected managed relogin report: %+v, want %+v", report, want)
				}
			})
			switch {
			case knownConflict:
				if home != "" || discards != 0 || exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("known settings conflict reached staging: home=%q discards=%d err=%v", home, discards, err)
				}
			case tc.review == "replace before":
				if home != "" || discards != 0 {
					t.Fatal("a changed selector reached the provider")
				}

			case home == "":
				t.Fatalf("staging was not reached: %v", err)
			}
			if wantSuccess != (err == nil) {
				t.Fatalf("error = %v, want success %t", err, wantSuccess)
			}
			if tc.wantExit != 0 && exitOf(err) != tc.wantExit {
				t.Fatalf("expected exit %d, got %v", tc.wantExit, err)
			}
			if tc.reason != "" {
				var refused *cmdError
				if !errors.As(err, &refused) || refused.reason != tc.reason {
					t.Fatalf("expected reason %q, got %v", tc.reason, err)
				}
			}
			if alternateData != "" {
				alternate, err := app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name))
				if err != nil || alternate != "" {
					t.Fatalf("refused enrollment changed the new data root's selector: %q, %v", alternate, err)
				}
				app.Paths.DataDir = originalData
			}
			selected, selectErr := app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name))
			if selectErr != nil || (wantSuccess && selected != home) || (!wantSuccess && selected != previous) {
				t.Fatalf("wrong selection %q: %v", selected, selectErr)
			}
			if optedIn != "" {
				want := previous
				if wantSuccess {
					want = home
				}
				st, err := app.loadState()
				if got := fragmentCredDir(t, optedIn); got != want || err != nil || st.ClaudeManagedBindings[paths.PinID(optedIn)].LoginDir != want {
					t.Fatalf("opted-in binding names %s, want %s (state %+v, %v)", got, want, st, err)
				}
			}
			if previous != "" && tc.scheduled == "" && readFile(t, filepath.Join(previous, ".credentials.json")) != "outgoing provider login" {
				t.Fatal("the outgoing managed login was modified")
			}
			// A foreground re-login records the selected login's deadline, so
			// the listing shows it at once; when it cannot, the listing shows no
			// date, never the outgoing login's.
			if wantSuccess && tc.scheduled == "" {
				capture, valid := app.claudeBrowserCapture(t.Context(), name)
				observed := app.readClaudeLoginObservation(t.Context(), capture, app.Now())
				switch {
				case !valid || observed == nil:
					t.Fatalf("no managed login observation after the re-login: %+v", observed)
				case tc.revisionChanged:
					// Not even a record bound to the earlier revision.
					if observed.State != constants.ClaudeLoginNotObserved {
						t.Fatalf("a record was published for a changed item: %+v", observed)
					}
				case tc.keychain && !tc.deadlineUnread:
					if observed.State != constants.ClaudeLoginDated || !observed.LatestExpiresAt.Equal(newDeadline) {
						t.Fatalf("observation after the re-login = %+v, want dated %v", observed, newDeadline)
					}
				case observed.State == constants.ClaudeLoginDated:
					t.Fatalf("a login whose deadline was not recorded shows a date: %+v", observed)
				case tc.rotate && observed.State != constants.ClaudeLoginUnverified:
					t.Fatalf("the outgoing record did not leave the deadline unverified: %+v", observed)
				}
			}
			if wantSuccess || tc.unclear || tc.scheduled == "status writer" {
				switch {
				case discards != 0:
					t.Fatal("the managed candidate was removed")
				case tc.scheduled == "" && !tc.keychain && readFile(t, filepath.Join(home, ".credentials.json")) != "new provider login":
					t.Fatal("the selected candidate credential changed")
				case (tc.scheduled != "" || tc.keychain) && claude.NativeConfigWorkspaceDigest(home) != expected:
					t.Fatal("the selected candidate identity changed")
				}
			} else if tc.scheduled == "changed route" || tc.scheduled == "changed item" || tc.scheduled == "updated item" || tc.scheduled == "unstable revision" {
				if discards != 0 {
					t.Fatal("cleanup reached an unverified Keychain item")
				}
			} else if tc.scheduled == "candidate during revision" {
				if discards != 0 || claude.NativeConfigWorkspaceDigest(home) != expected {
					t.Fatal("refusal removed the replacement generation")
				}
			} else if tc.lateChange == "candidate" {
				if discards != 0 || readFile(t, filepath.Join(home, ".credentials.json")) != "replacement login" {
					t.Fatal("refusal removed the replacement candidate or its login")
				}
			} else if tc.review == "replace during" {
				if discards != 0 {
					t.Fatal("cleanup used a Keychain address under a displaced selector")
				}
			} else if home != "" {
				if _, err := os.Lstat(home); discards != 1 || !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("failed attempt was not cleaned: discards = %d, lstat = %v", discards, err)
				}
			}
			if tc.inheritedTrust {
				journal, err := readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName))
				if err != nil {
					t.Fatal(err)
				}
				doc := []byte(readFile(t, filepath.Join(home, claudeRunConfigName)))
				for i, project := range projects {
					pointer := claudeRunTrustPointer(project)
					value, exists, err := patch.GetPointer(doc, pointer)
					want := !tc.revokedTrust || i == 0
					if err != nil || exists != want || (len(journal[pointer]) != 0) != want ||
						want && (string(value) != "true" || !slices.Contains(journal[pointer], claudeRunValueDigest(value))) {
						t.Fatalf("unexpected acceptance at %s: %s, %v; journal %v", pointer, value, err, journal[pointer])
					}
				}
			}
			if tc.trust {
				journal, err := readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName))
				if err != nil {
					t.Fatal(err)
				}
				doc := []byte(readFile(t, filepath.Join(home, claudeRunConfigName)))
				for _, workspace := range trustFixture {
					pointer := claudeRunTrustPointer(workspace)
					value, exists, err := patch.GetPointer(doc, pointer)
					if err != nil || !exists || string(value) != "true" || len(journal[pointer]) != 0 {
						t.Fatalf("private trust %s was not carried as a local value: %s, %v, journal %v", workspace, value, err, journal[pointer])
					}
				}
			}
			if tc.localSettings || tc.lateChange == "private" || tc.lateChange == "save" {
				assertClaudeRunFields(t, readFile(t, filepath.Join(home, claudeRunConfigName)), map[string]string{"/theme": `"light"`})
			}
			if tc.trustDeclined {
				assertClaudeRunFields(t, readFile(t, filepath.Join(home, claudeRunConfigName)), map[string]string{
					claudeRunTrustPointer(claudeRunWorkspaces(t.Context())[0]): "false",
				})
			}
			if tc.removedTrust {
				journal, err := readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName))
				if pointer := claudeRunTrustPointer("/another-project"); err != nil || !slices.Equal(journal[pointer], []string{claudeRunAbsent}) {
					t.Fatalf("record of the removed trust = %v, %v", journal[pointer], err)
				}
			}
			if tc.virgin {
				target, err := app.reloginClaudeSharedTarget(name)
				if err != nil || target.scope != "" {
					t.Fatalf("canceled first login changed the preview: %+v, %v", target, err)
				}
			} else if readFile(t, legacy) != "legacy file remained" {
				t.Fatal("the old credential was modified")
			}
		})
	}
}

func managedClaudeFixtureLookPath(key string) (string, error) {
	switch key {
	case "claude":
		return "/fixture/claude", nil
	case "security":
		return "/usr/bin/security", nil
	default:
		return "", os.ErrNotExist
	}
}

// writeReloginPrivateTrustFixture writes the three private trust records of
// the outgoing store that a relogin must carry: (a) an existing directory the
// shared source also accepts, (b) a removed directory the shared source also
// accepts, and (c) a removed directory only the outgoing store records.
func writeReloginPrivateTrustFixture(t *testing.T, app *App, outgoing string) []string {
	t.Helper()
	existing, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	workspaces := []string{existing, filepath.Join(root, "removed-shared"), filepath.Join(root, "removed-private")}
	accepted := func(dir string) string {
		return mustClaudeRunJSON(t, dir) + `:{"hasTrustDialogAccepted":true}`
	}
	writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), `{"projects":{`+accepted(workspaces[0])+","+accepted(workspaces[1])+`}}`)
	writeFile(t, outgoing, `{"projects":{`+strings.Join([]string{accepted(workspaces[0]), accepted(workspaces[1]), accepted(workspaces[2])}, ",")+`}}`)
	return workspaces
}

// The text and JSON refusals render every kind with its step; the preview
// table above pins the same output against real fixtures.
func TestReloginConflictRefusalRendersEveryKind(t *testing.T) {
	conflicts := []reloginSettingsConflict{
		{Kind: constants.ReloginConflictSharedLink, Item: "settings.json"},
		{Kind: constants.ReloginConflictSharedSource, Item: "CLAUDE.md"},
		{Kind: constants.ReloginConflictUnreadableConfig, Item: claudeRunInheritanceName, Path: "/data/main/" + claudeRunInheritanceName},
	}
	err := claudeReloginSettingsConflict(conflicts...)
	err.account = "main"
	code, stdout, stderr := captureBoth(t, func() int { return finish(commonOpts{Format: formatText}, err) })
	if code != constants.ExitUnsafeRefused || stdout != "" {
		t.Fatalf("text refusal: code %d stdout %q", code, stdout)
	}
	for _, want := range []string{
		"Blocking item: shared_link settings.json",
		"kae run --relink-shared-config claude main",
		"Repair the shared source CLAUDE.md under the real home",
		"Repair /data/main/" + claudeRunInheritanceName + " so that kae can read it",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("text refusal lacks %q:\n%s", want, stderr)
		}
	}
	code, stdout, stderr = captureBoth(t, func() int { return finish(commonOpts{Format: formatJSON}, err) })
	report := decodeReport[errorReport](t, stdout, "error_report")
	if code != constants.ExitUnsafeRefused || stderr != "" || report.Reason != constants.ReloginReasonClaudeSettingsConflict ||
		!slices.Equal(report.Conflicts, conflicts) {
		t.Fatalf("JSON refusal: code %d report %+v stderr %q", code, report, stderr)
	}
}

// A relogin carries what the outgoing store set itself, over what the official login
// wrote; leaves an inherited value to the shared source; keeps a deletion; and names
// only the kinds of what it cannot carry (docs/CLI.md § Claude shared-config relogin).
func TestClaudeReloginCarriesTheOutgoingSettings(t *testing.T) {
	const work, server = "/projects/~1work", "/mcpServers/private-mcp"
	record := func(pointer, value string) string {
		return fmt.Sprintf(`%q:[%q]`, pointer, claudeRunValueDigest(json.RawMessage(value)))
	}
	const shared = `"theme":"dark","hasCompletedOnboarding":true,"mcpServers":{"private-mcp":{"command":"shared"}}`
	const accepted = `"projects":{"/work":{"hasTrustDialogAccepted":true}}`
	const move = "/approvedAccountMoves/login:11111111-1111-1111-1111-111111111111:22222222-2222-2222-2222-222222222222>login:33333333-3333-3333-3333-333333333333:44444444-4444-4444-4444-444444444444"
	for _, tc := range []struct {
		name                         string
		source, old, records, signed string // signed is what the official login wrote
		want                         map[string]string
		deleted                      []string // recorded as deleted in the new store
		warns                        string   // the kinds a warning names; empty for none
		late                         bool     // only the new store shows what warns names
		stops                        bool
	}{
		{
			name: "own theme, onboarding and MCP server", source: `{` + shared + `}`, signed: `{"theme":"dark"}`,
			old:  `{"theme":"light","hasCompletedOnboarding":false,"lastOnboardingVersion":"2.1.0","mcpServers":{"private-mcp":{"command":"own"}}}`,
			want: map[string]string{"/theme": `"light"`, "/hasCompletedOnboarding": "false", "/lastOnboardingVersion": `"2.1.0"`, server + "/command": `"own"`},
		},
		{
			name: "own workspace settings over the login's", source: `{}`, signed: `{"projects":{"/work":{"hasTrustDialogAccepted":false}}}`,
			old:  `{"projects":{"/work":{"hasTrustDialogAccepted":true,"disabledMcpServers":["a"]}}}`,
			want: map[string]string{work + "/hasTrustDialogAccepted": "true", work + "/disabledMcpServers": `["a"]`},
		},
		{
			name: "own refusal of trust", source: `{` + accepted + `}`, records: record(work+"/hasTrustDialogAccepted", "true"),
			old:  `{"projects":{"/work":{"hasTrustDialogAccepted":false}}}`,
			want: map[string]string{work + "/hasTrustDialogAccepted": "false"},
		},
		{
			name: "deleted inherited values", source: `{` + shared + `,` + accepted + `}`, old: `{}`, signed: `{"theme":"dark"}`,
			records: record("/theme", `"dark"`) + "," + record(server, `{"command":"shared"}`) + `,"` + work + `/hasTrustDialogAccepted":["-"]`,
			want:    map[string]string{"/theme": "", server: "", work + "/hasTrustDialogAccepted": "", "/hasCompletedOnboarding": "true"},
			deleted: []string{"/theme", server, work + "/hasTrustDialogAccepted"},
		},
		{
			name: "trust the shared source withdrew", source: `{}`, old: `{` + accepted + `}`, signed: `{` + accepted + `}`,
			records: record(work+"/hasTrustDialogAccepted", "true"),
			want:    map[string]string{work + "/hasTrustDialogAccepted": ""},
		},
		{
			name: "inherited theme changed by the shared source", source: `{"theme":"light"}`, old: `{"theme":"dark"}`, signed: `{"theme":"dark"}`,
			records: record("/theme", `"dark"`),
			want:    map[string]string{"/theme": `"light"`},
		},
		{
			name: "unfinished inheritance is not a deletion", source: `{"theme":"light"}`, old: `{}`,
			records: `"/theme":["-","` + claudeRunValueDigest(json.RawMessage(`"light"`)) + `"]`,
			want:    map[string]string{"/theme": `"light"`},
		},
		{
			name: "MCP servers in an unknown form", source: `{` + shared + `}`, old: `{"theme":"light","mcpServers":["private-mcp"]}`,
			records: record(server, `{"command":"shared"}`),
			want:    map[string]string{"/theme": `"light"`, server: ""}, deleted: []string{server}, warns: "(MCP servers)",
		},
		{
			name: "no place for workspace settings", late: true, source: `{}`, signed: `{"projects":{"/work":[]}}`,
			old:   `{"theme":"light","projects":{"/work":{"hasTrustDialogAccepted":true,"disabledMcpServers":["a"]}}}`,
			want:  map[string]string{"/theme": `"light"`},
			warns: "(MCP servers turned off in a workspace, workspace trust)",
		},
		{
			name: "changed inherited approval", source: `{"approvedAccountMoves":{"` + strings.TrimPrefix(move, "/approvedAccountMoves/") + `":true}}`,
			old: `{"approvedAccountMoves":{"` + strings.TrimPrefix(move, "/approvedAccountMoves/") + `":false}}`, records: record(move, "true"),
			want: map[string]string{move: ""}, deleted: []string{move}, warns: "(account-move approvals)",
		},
		{
			name: "missing outgoing config", source: `{` + shared + `,` + accepted + `}`, signed: `{"hasCompletedOnboarding":true}`,
			records: record("/theme", `"dark"`) + "," + record("/hasCompletedOnboarding", "true") + "," + record(server, `{"command":"shared"}`) + "," + record(work+"/hasTrustDialogAccepted", "true"),
			want:    map[string]string{"/theme": `"dark"`, "/hasCompletedOnboarding": "true", server + "/command": `"shared"`, work + "/hasTrustDialogAccepted": ""},
			deleted: []string{work + "/hasTrustDialogAccepted"}, warns: "(theme, onboarding, MCP servers, workspace trust)",
		},
		{name: "missing outgoing config without records", source: `{` + shared + `}`, want: map[string]string{"/theme": `"dark"`}},
		{name: "unreadable outgoing config", source: `{}`, old: `{"theme":`, stops: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(home, nil)
			t.Chdir(t.TempDir())
			runDir := app.Paths.ClaudeSharedRunDir("main")
			next := filepath.Join(home, "next")
			writeFile(t, filepath.Join(home, claudeRunConfigName), tc.source)
			if tc.old != "" {
				writeFile(t, filepath.Join(runDir, claudeRunConfigName), tc.old)
			}
			writeFile(t, filepath.Join(runDir, claudeRunInheritanceName), `{`+tc.records+`}`)
			signed := tc.signed
			if signed == "" {
				signed = "{}"
			}
			writeFile(t, filepath.Join(next, claudeRunConfigName), signed)
			checked, checkErr := app.checkClaudeReloginSettings(t.Context(), runDir, "", "")
			if (checkErr != nil) != tc.stops {
				t.Errorf("the check before the browser: %v", checkErr)
			}
			settled, err := app.checkClaudeReloginSettings(t.Context(), runDir, "", next)
			before, after := checked.warnings(), settled.warnings()
			if tc.late {
				before, after = after, before
			}
			if len(after) != 0 {
				t.Errorf("the other check also warns: %v", after)
			}
			var warned string
			if len(before) != 0 {
				warned = joinMessages(before).Error()
			}
			if tc.stops {
				if exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("err = %v, want a refusal", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			doc := readFile(t, filepath.Join(next, claudeRunConfigName))
			assertClaudeRunFields(t, doc, tc.want)
			journal, err := readClaudeRunInheritance(filepath.Join(next, claudeRunInheritanceName))
			if err != nil {
				t.Fatal(err)
			}
			for _, pointer := range tc.deleted {
				if !slices.Equal(journal[pointer], []string{claudeRunAbsent}) {
					t.Errorf("record of %s = %v, want a deletion", pointer, journal[pointer])
				}
			}
			if (warned == "") != (tc.warns == "") || !strings.Contains(warned, tc.warns) || strings.Contains(warned, "private-mcp") || strings.Contains(warned, "/work") {
				t.Errorf("warnings = %q, want the kinds %q alone", warned, tc.warns)
			}
			// The next exclusive launch keeps what the relogin settled.
			if err := app.inheritClaudeRunSettings(t.Context(), next); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, filepath.Join(next, claudeRunConfigName)); got != doc {
				t.Errorf("the next launch changed the carried settings:\n%s\nwant\n%s", got, doc)
			}
		})
	}
}
