package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
		{name: "no managed login"},
		{name: "selected managed login", want: constants.ReloginScopeSharedRun},
		{name: "active global and managed login", err: constants.ReloginReasonAmbiguous},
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
		conflicts                   []string // "kind:item[:count]"
		hidden                      []string // must not appear in the output
	}{
		{name: "explicit first enrollment", supported: true},
		{name: "selected login", selected: true, supported: true},
		{name: "inferred shared-config route", selected: true, inferred: true},
		{name: "older capture requires a backend read", selected: true, oldCapture: true},
		{name: "selected login in use", selected: true, busy: true, change: func(t *testing.T, app *App) {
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
		{
			name: "workspace settings that cannot carry are counted, not named", selected: true, reason: constants.ReloginReasonClaudeSettingsConflict,
			conflicts: []string{"private_setting:workspace_disabled_mcp_servers:2", "private_setting:mcp_server"}, hidden: []string{"secret-workspace", "secret-server", "other-workspace"},
			change: func(t *testing.T, app *App) {
				writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunConfigName),
					`{"mcpServers":{"secret-server":{"command":"x"}},"projects":{"/secret-workspace":{"hasTrustDialogAccepted":true,"disabledMcpServers":["a"]},"/other-workspace":{"disabledMcpServers":["b"]}}}`)
			},
		},
		{name: "first enrollment with private settings", reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []string{"private_setting:theme"}, hidden: []string{"light"}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir("main"), claudeRunConfigName), `{"theme":"light"}`)
		}},
		{name: "selected login with private settings", selected: true, reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []string{"private_setting:theme"}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunConfigName), `{"theme":"light"}`)
		}},
		{name: "shared source link loop", reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []string{"shared_source:CLAUDE.md"}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
			if err := os.Symlink("CLAUDE.md", filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dangling shared source link", reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []string{"shared_source:CLAUDE.md"}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
			if err := os.Symlink("missing.md", filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "explicit private onboarding preference", reason: constants.ReloginReasonClaudeSettingsConflict, conflicts: []string{"private_setting:onboarding"}, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), `{"hasCompletedOnboarding":true}`)
			writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir("main"), claudeRunConfigName), `{"hasCompletedOnboarding":false}`)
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
			if !tc.selected && tc.exit == constants.ExitOK && tc.reason == "" {
				checkReloginPreview(t, app, "claude", "", constants.ExitNotFound, "", "", "scope_unavailable")
				if scope, err := app.namedClaudeReloginScope(t.Context(), "main", ""); scope != "" || err != nil {
					t.Fatalf("unscoped apply inferred %q: %v", scope, err)
				}
			}
			scope := "shared-config"
			if tc.inferred {
				scope = ""
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return runReloginPreview(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, "claude", "main", scope)
			})
			mustExit(t, tc.exit, code, stdout+stderr)
			var result struct {
				Tool, Account, Scope, Occupancy, Reason string
				ApplySupported                          *bool `json:"apply_supported"`
				Conflicts                               []struct {
					Kind, Item, Path string
					Count            int
				}
			}
			if stderr != "" || json.Unmarshal([]byte(stdout), &result) != nil {
				t.Fatalf("preview stdout=%q stderr=%q", stdout, stderr)
			}
			var gotConflicts []string
			for _, c := range result.Conflicts {
				entry := c.Kind + ":" + c.Item
				if c.Count != 0 {
					entry += ":" + strconv.Itoa(c.Count)
				}
				if constants.ReloginConflictKind(c.Kind) == constants.ReloginConflictPrivateSetting && !strings.HasSuffix(c.Path, claudeRunConfigName) {
					t.Fatalf("private setting conflict names no configuration path: %s", stdout)
				}
				gotConflicts = append(gotConflicts, entry)
			}
			if !slices.Equal(slices.Sorted(slices.Values(gotConflicts)), slices.Sorted(slices.Values(tc.conflicts))) {
				t.Fatalf("conflicts = %v, want %v: %s", gotConflicts, tc.conflicts, stdout)
			}
			for _, secret := range tc.hidden {
				if strings.Contains(stdout, secret) {
					t.Fatalf("preview disclosed %q: %s", secret, stdout)
				}
			}
			if (tc.exit == constants.ExitOK && result.Reason != tc.reason) ||
				tc.supported && (result.ApplySupported == nil || !*result.ApplySupported) ||
				!tc.supported && result.ApplySupported != nil {
				t.Fatalf("unexpected capability: %s", stdout)
			}
			if tc.exit == constants.ExitOK && (result.Tool != "claude" || result.Account != "main" ||
				result.Scope != "shared-config" || (result.Occupancy == "in_use") != tc.busy) {
				t.Fatalf("unexpected exact preview: %s", stdout)
			}
			if !tc.selected && tc.exit == constants.ExitOK && tc.reason == "" {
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
	}{
		{name: "verified"},
		{name: "prepare profile in one step", firstProfile: true},
		{name: "review creates first selector and dedicated profile", firstProfile: true, review: "missing"},
		{name: "review keeps existing empty selector", firstProfile: true, review: "present"},
		{name: "review rejects replaced empty selector", firstProfile: true, review: "replace before", reason: constants.ReloginReasonBrowserProfileChanged},
		{name: "review rejects a selector replaced during login", firstProfile: true, review: "replace during", reason: constants.ReloginReasonBrowserCleanupFailed},
		{name: "fresh browser handoff", handoff: true},
		{name: "verified rotation retains outgoing login", rotate: true},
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
		{name: "active old client", busy: true, rotate: true},
		{name: "canceled after approval", cancel: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "canceled first login", cancel: true, virgin: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "local settings file without shared counterpart", localLinkOverride: true, reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "private trust outside the current project is carried", trust: true},
		{name: "cleared local trust cannot be restored implicitly", trustDeclined: true, reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "missing private config still protects removed trust", removedTrust: true, reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "private preferences require preservation", localSettings: true, reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "two inherited ordinary projects survive renewal", rotate: true, inheritedTrust: true},
		{name: "revoked shared trust is not copied", rotate: true, inheritedTrust: true, revokedTrust: true},
		{name: "data alias changes during approval", rotate: true, lateChange: "data alias", reason: constants.ReloginReasonUnavailable},
		{name: "private preferences appear during approval", rotate: true, lateChange: "private", reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "shared source link loops during approval", rotate: true, lateChange: "link", reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "shared source link dangles during approval", rotate: true, lateChange: "dangling", reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "shared config becomes malformed during first approval", virgin: true, lateChange: "source", wantExit: constants.ExitUnsafeRefused},
		{name: "executable disappears during first approval", virgin: true, lateChange: "executable", wantExit: constants.ExitUnsupported},
		{name: "security is shadowed during first approval", virgin: true, lateChange: "security", wantExit: constants.ExitUnsafeRefused},
		{name: "writer might still be running", unclear: true, reason: constants.ReloginReasonBrowserCleanupFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.handoff {
				env["KAE_RELOGIN_HEADLESS"] = "1"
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
					if err := app.inheritClaudeRunSettings(t.Context(), previous, true); err != nil {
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
				runtimeLease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName(name))
				runtimeLease.Close()
				if !errors.Is(err, lock.ErrBusy) {
					t.Fatalf("runtime account lease was not held during enrollment: %v", err)
				}
				other := *app
				other.Paths.RuntimeDir = t.TempDir()
				lease, err := other.acquireClaudeNativeLease(ctx, name, true, true)
				lease.Close()
				if exitOf(err) != constants.ExitLockBusy {
					t.Fatalf("another runtime can open the native store during enrollment: %v", err)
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
				if !tc.missingCredential && tc.scheduled == "" {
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
					// A direct edit can still change settings while kae holds both leases.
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
			wantSuccess := tc.reason == "" && tc.wantExit == 0 && !tc.busy
			withRunWithEnv(t, func(_ context.Context, _ []string, binary string, args ...string) (string, string, int) {
				if binary != "/usr/bin/security" || !slices.Equal(args, []string{"find-generic-password", "-s", claude.NativeConfigKeychainNamespace(home), "-a", "main"}) {
					t.Fatalf("unexpected Keychain lookup %s %q", binary, args)
				}
				if tc.scheduled != "" {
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
				if !wantSuccess {
					err = app.reloginManagedClaude(ctx, name, stage, tc.firstProfile)
					return
				}
				scope := constants.ReloginScopeSharedRun
				if tc.rotate {
					scope = ""
				}
				code, stdout, stderr := captureBoth(t, func() int {
					return runNamedClaudeRelogin(ctx, app, commonOpts{Format: formatJSON}, name, scope, stage)
				})
				mustExit(t, constants.ExitOK, code, stdout+stderr)
				want := managedClaudeReloginReport{1, "claude", name, "shared-config", "applied", nil}
				if report := decodeReport[managedClaudeReloginReport](t, stdout, "relogin_claude_managed_report"); stderr != "" || report != want {
					t.Fatalf("unexpected managed relogin report: stdout=%q stderr=%q", stdout, stderr)
				}
			})
			switch {
			case tc.busy:
				if home != "" || discards != 0 || exitOf(err) != constants.ExitLockBusy {
					t.Fatalf("known busy store reached staging: home=%q discards=%d err=%v", home, discards, err)
				}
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
			if wantSuccess || tc.unclear || tc.scheduled == "status writer" {
				switch {
				case discards != 0:
					t.Fatal("the managed candidate was removed")
				case tc.scheduled == "" && readFile(t, filepath.Join(home, ".credentials.json")) != "new provider login":
					t.Fatal("the selected candidate credential changed")
				case tc.scheduled != "" && claude.NativeConfigWorkspaceDigest(home) != expected:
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

func TestReloginConflictHintsNameTheStepAndKeepSecretsOut(t *testing.T) {
	conflicts := []reloginSettingsConflict{
		{Kind: constants.ReloginConflictPrivateSetting, Item: "workspace_trust", Count: 2, Path: "/data/main/.claude.json"},
		{Kind: constants.ReloginConflictSharedLink, Item: "settings.json"},
		{Kind: constants.ReloginConflictSharedSource, Item: "CLAUDE.md"},
		{Kind: constants.ReloginConflictUnreadableConfig, Item: claudeRunInheritanceName, Path: "/data/main/" + claudeRunInheritanceName},
	}
	err := claudeReloginSettingsConflict(conflicts...)
	code, stdout, stderr := captureBoth(t, func() int { return finish(commonOpts{Format: formatText}, err) })
	if code != constants.ExitUnsafeRefused || stdout != "" {
		t.Fatalf("text refusal: code %d stdout %q", code, stdout)
	}
	for _, want := range []string{
		"Blocking setting: private_setting workspace_trust (2)",
		"remove the item from /data/main/.claude.json, then retry",
		"Blocking setting: shared_link settings.json",
		"kae run --relink-shared-config claude <account>",
		"Repair the shared source CLAUDE.md under the real home",
		"Repair /data/main/" + claudeRunInheritanceName + " so it is a JSON object",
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
