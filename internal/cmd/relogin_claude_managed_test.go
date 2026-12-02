package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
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
		{name: "missing Chrome profile", exit: constants.ExitNotFound, change: func(_ *testing.T, app *App) { app.Config.Browser = nil }},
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
		{name: "first enrollment with private settings", reason: constants.ReloginReasonClaudeSettingsConflict, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir("main"), claudeRunConfigName), `{"theme":"light"}`)
		}},
		{name: "selected login with private settings", selected: true, reason: constants.ReloginReasonClaudeSettingsConflict, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName, claudeRunConfigName), `{"theme":"light"}`)
		}},
		{name: "shared source link loop", reason: constants.ReloginReasonClaudeSettingsConflict, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
			if err := os.Symlink("CLAUDE.md", filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dangling shared source link", reason: constants.ReloginReasonClaudeSettingsConflict, change: func(t *testing.T, app *App) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), "{}")
			if err := os.Symlink("missing.md", filepath.Join(app.Env.Home, ".claude", "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "explicit private onboarding preference", reason: constants.ReloginReasonClaudeSettingsConflict, change: func(t *testing.T, app *App) {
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
			app := testApp(t, nil)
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
			}
			if stderr != "" || json.Unmarshal([]byte(stdout), &result) != nil {
				t.Fatalf("preview stdout=%q stderr=%q", stdout, stderr)
			}
			if tc.reason == constants.ReloginReasonClaudeSettingsConflict && strings.Contains(stdout, "light") {
				t.Fatalf("preview disclosed the private preference: %s", stdout)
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
		name, reason, lateChange                                                                                      string
		wantExit                                                                                                      int
		busy, mismatch, cancel, unclear, virgin, localSettings, localLinkOverride, trust, trustDeclined, removedTrust bool
		rotate, missingCredential, inheritedTrust, revokedTrust                                                       bool
	}{
		{name: "verified"},
		{name: "verified rotation retains outgoing login", rotate: true},
		{name: "verified candidate lost its credential", missingCredential: true, reason: constants.ReloginReasonUnavailable},
		{name: "wrong workspace with same email", mismatch: true, reason: constants.ReloginReasonOwnershipUnverified},
		{name: "active old client", busy: true, rotate: true},
		{name: "canceled after approval", cancel: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "canceled first login", cancel: true, virgin: true, reason: constants.ReloginReasonBrowserVerificationFailed},
		{name: "local settings file without shared counterpart", localLinkOverride: true, reason: constants.ReloginReasonClaudeSettingsConflict},
		{name: "private trust outside the current project", trust: true, reason: constants.ReloginReasonClaudeSettingsConflict},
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
			app := testApp(t, nil)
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
			legacy := filepath.Join(app.credStoreDir(constants.ToolClaude, name), ".credentials.json")
			if !tc.virgin {
				writeFile(t, legacy, "legacy file remained")
			}
			var previous string
			if tc.rotate {
				root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
				previous = filepath.Join(root, fixtureClaudeNativeStoreName)
				writeFile(t, filepath.Join(previous, ".credentials.json"), "outgoing provider login")
				writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
				var err error
				previous, err = filepath.EvalSymlinks(previous)
				if err != nil {
					t.Fatal(err)
				}
			}
			sharedSource := filepath.Join(app.Env.Home, claudeRunConfigName)
			var projects []string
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
				writeFile(t, filepath.Join(app.Paths.ClaudeSharedRunDir(name), claudeRunConfigName),
					`{"projects":{"/another-project":{"hasTrustDialogAccepted":true}}}`)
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
			stage := func(_ context.Context, binary string, _ adapter.Env, selected string, _ func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
				if binary != "/fixture/claude" || !validClaudeNativeStoreName(filepath.Base(selected)) {
					t.Fatal("wrong staged command or directory")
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
				observed := record
				if tc.mismatch {
					observed = strings.Replace(observed, "org-1", "another-organization", 1)
				}
				writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+observed+`}`)
				if !tc.missingCredential {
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
			var err error
			withRunWithEnv(t, func(_ context.Context, _ []string, binary string, args ...string) (string, string, int) {
				if binary != "/usr/bin/security" || !slices.Equal(args, []string{"find-generic-password", "-s", claude.NativeConfigKeychainNamespace(home), "-a", "main"}) {
					t.Fatalf("unexpected Keychain lookup %s %q", binary, args)
				}
				return "", keychain.NotFoundMarker, 44
			}, func() {
				if !wantSuccess {
					err = app.reloginManagedClaude(ctx, name, stage)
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
				var report managedClaudeReloginReport
				want := managedClaudeReloginReport{1, "claude", name, "shared-config", "applied"}
				if stderr != "" || json.Unmarshal([]byte(stdout), &report) != nil || report != want {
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
			case home == "":
				t.Fatal("staging was not reached")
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
			if previous != "" && readFile(t, filepath.Join(previous, ".credentials.json")) != "outgoing provider login" {
				t.Fatal("the outgoing managed login was modified")
			}
			if wantSuccess || tc.unclear {
				if discards != 0 || readFile(t, filepath.Join(home, ".credentials.json")) != "new provider login" {
					t.Fatal("the managed candidate was removed")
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
