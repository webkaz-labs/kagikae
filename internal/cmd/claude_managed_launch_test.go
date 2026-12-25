package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const fixtureClaudeNativeStoreName = "store-0123456789abcdef0123456789abcdef"

func TestClaudeNativeRefusesSystemManagedSettings(t *testing.T) {
	root := filepath.Join(t.TempDir(), "system-managed")
	if err := refuseClaudeNativePolicy(root); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "managed-settings.json"), `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/alternate"}}`)
	if err := refuseClaudeNativePolicy(root); exitOf(err) != constants.ExitUnsafeRefused || strings.Contains(err.Error(), root) {
		t.Fatalf("expected a redacted refusal, got %v", err)
	}
}

func TestClaudeNativeSelectorRefusesUnsafePaths(t *testing.T) {
	const missingStore = "store-0123456789abcdef0123456789abcdea"
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, root, selector, generation string) error
	}{
		{"wrong generation name", func(t *testing.T, _, selector, _ string) error {
			writeFile(t, selector, "../raw-selector-content-do-not-report!!\n")
			return nil
		}},
		{"missing generation", func(t *testing.T, _, selector, _ string) error {
			writeFile(t, selector, missingStore+"\n")
			return nil
		}},
		{"non-private root", func(_ *testing.T, root, _, _ string) error {
			return os.Chmod(root, 0o755)
		}},
		{"non-private file", func(_ *testing.T, _, selector, _ string) error {
			return os.Chmod(selector, 0o644)
		}},
		{"non-private generation", func(_ *testing.T, _, _, generation string) error {
			return os.Chmod(generation, 0o755)
		}},
		{"hard-linked selector", func(_ *testing.T, _, selector, _ string) error {
			return os.Link(selector, selector+".other")
		}},
		{"redirected selector", func(_ *testing.T, _, selector, _ string) error {
			if err := os.Rename(selector, selector+".other"); err != nil {
				return err
			}
			return os.Symlink(selector+".other", selector)
		}},
		{"redirected generation", func(_ *testing.T, _, _, generation string) error {
			if err := os.Rename(generation, generation+".other"); err != nil {
				return err
			}
			return os.Symlink(generation+".other", generation)
		}},
		{"redirected ancestor", func(_ *testing.T, root, _, _ string) error {
			ancestor := filepath.Dir(root)
			if err := os.Rename(ancestor, ancestor+".other"); err != nil {
				return err
			}
			return os.Symlink(ancestor+".other", ancestor)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			shared := app.Paths.ClaudeSharedRunDir("main")
			root := filepath.Join(shared, ".native-login")
			selector := filepath.Join(root, "active")
			generation := filepath.Join(root, fixtureClaudeNativeStoreName)
			if err := os.MkdirAll(generation, 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, selector, fixtureClaudeNativeStoreName+"\n")
			if err := tc.change(t, root, selector, generation); err != nil {
				t.Fatal(err)
			}
			got, err := app.selectedClaudeNativeHome(shared)
			if got != "" || err == nil || exitOf(err) != constants.ExitUnsafeRefused ||
				strings.Contains(err.Error(), "raw-selector-content") {
				t.Fatalf("selection = %q, %v, want redacted unsafe refusal", got, err)
			}
		})
	}
}

func TestClaudeNativeSelectionRefusesReplacedLeaseRoot(t *testing.T) {
	const name = "main"
	for _, linked := range []bool{false, true} {
		label := "directory"
		if linked {
			label = "symlink"
		}
		t.Run(label, func(t *testing.T) {
			app := testApp(t, nil)
			const replacement = "store-11111111111111111111111111111111"
			writeSelection := func(app *App, generation string) {
				t.Helper()
				root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
				if err := os.MkdirAll(filepath.Join(root, generation), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(root, claudeNativeSelectorName), generation+"\n")
			}
			writeSelection(app, fixtureClaudeNativeStoreName)
			scoped, err := app.withCanonicalClaudeData(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			lease, err := scoped.acquireClaudeNativeLease(t.Context(), name, false, false)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			dataDir := scoped.Paths.DataDir
			if err := os.Rename(dataDir, dataDir+".previous"); err != nil {
				t.Fatal(err)
			}
			other := *app
			other.Paths.DataDir = dataDir
			if linked {
				other.Paths.DataDir = t.TempDir()
				if err := os.Symlink(other.Paths.DataDir, dataDir); err != nil {
					t.Fatal(err)
				}
			}
			writeSelection(&other, replacement)
			shared := scoped.Paths.ClaudeSharedRunDir(name)
			if home, err := scoped.selectedClaudeNativeHome(shared); home != "" || exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("selection accepted a replacement for the leased data directory: %q, %v", home, err)
			}
			source := quotaSourceFile{root: scoped.claudeNativeData}
			path := filepath.Join(claudeNativeStoreRoot(shared), claudeNativeSelectorName)
			if _, err := source.read(t.Context(), path, true); err == nil {
				t.Fatal("guarded read accepted a replacement for the leased data directory")
			}
		})
	}
}

func TestRunClaudeNativeSharedConfig(t *testing.T) {
	for _, tc := range []struct {
		name          string
		owner         string
		credentialOf  string
		provider      string
		override      map[string]string
		localSettings string
		mode          string
		securityShim  bool
		userRef       bool
		child         []string
		// renewed selects another login of the account during the sign-in check.
		renewed  bool
		wantCode int
	}{
		{name: "login renewed during the checks", owner: "main", provider: "firstParty", renewed: true, wantCode: constants.ExitLockBusy},
		{name: "login renewed while the replaced one fails its check", owner: "main", provider: "other", renewed: true, wantCode: constants.ExitLockBusy},
		{name: "equal-expiry credential retained", owner: "main", provider: "firstParty", wantCode: constants.ExitOK},
		{name: "user settings reference", owner: "main", provider: "firstParty", userRef: true, wantCode: constants.ExitOK},
		{name: "implicit shared-config launch", owner: "main", provider: "firstParty", mode: runModeDefault, wantCode: constants.ExitOK},
		{name: "different owner", owner: "side", provider: "firstParty", wantCode: constants.ExitUnsafeRefused},
		// A /login in a session can leave the directory's record naming the account.
		{name: "credential of the account", owner: "main", credentialOf: "main", provider: "firstParty", wantCode: constants.ExitOK},
		{name: "credential of another account", owner: "main", credentialOf: "side", provider: "firstParty", wantCode: constants.ExitUnsafeRefused},
		{name: "different provider", owner: "main", provider: "other", wantCode: constants.ExitAuthMissing},
		{name: "shadowed security command", owner: "main", provider: "firstParty", securityShim: true, wantCode: constants.ExitUnsafeRefused},
		{
			name: "ambient secure-storage override", owner: "main", provider: "firstParty",
			override: map[string]string{claude.EnvSecureStorageDir: ""}, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "ambient refresh override", owner: "main", provider: "firstParty",
			override: map[string]string{"CLAUDE_CODE_OAUTH_REFRESH_TOKEN": "do-not-report"}, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "settings routing override", owner: "main", provider: "firstParty",
			localSettings: `{"env":{"ANTHROPIC_BASE_URL":"https://example.com"}}`, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "settings secure-storage redirect", owner: "main", provider: "firstParty",
			localSettings: `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "settings replace PATH", owner: "main", provider: "firstParty",
			localSettings: `{"env":{"PATH":"/fixture/bin"}}`, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "background mode", owner: "main", provider: "firstParty",
			child: []string{"claude", "--bg"}, wantCode: constants.ExitUnsupported,
		},
		{
			name: "background mode alias", owner: "main", provider: "firstParty",
			child: []string{"claude", "--background"}, wantCode: constants.ExitUnsupported,
		},
		{
			name: "background with separator consumed by an option", owner: "main", provider: "firstParty",
			child: []string{"claude", "--system-prompt", "--", "--background"}, wantCode: constants.ExitUnsupported,
		},
		{
			name: "deprecated cloud mode alias", owner: "main", provider: "firstParty",
			child: []string{"claude", "--remote"}, wantCode: constants.ExitUnsupported,
		},
		{
			name: "bare mode", owner: "main", provider: "firstParty",
			child: []string{"claude", "--bare"}, wantCode: constants.ExitUnsupported,
		},
		{
			name: "cloud provider override", owner: "main", provider: "firstParty",
			override: map[string]string{"CLAUDE_CODE_USE_ANTHROPIC_AWS": "1"}, wantCode: constants.ExitUnsafeRefused,
		},
		{
			name: "different child", owner: "main", provider: "firstParty",
			child: []string{"other"}, wantCode: constants.ExitUnsupported,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			// 外側の kae run の中という設定にし、claude を対象にする起動が外側の印を子へ戻さないことも確かめる
			ctx := withInheritedClaudeRun(t.Context(), claudeRunMark{login: "/outer-login", executable: "/x/claude", run: claudeRunProcess(os.Getpid()), path: "/entry:/bin"})
			opts := commonOpts{Format: formatJSON}
			seedClaude(t, app, mainToken, "main")
			expiresAt := app.Now().Add(time.Hour)
			writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), claudeOAuthPayload(mainToken, expiresAt))
			code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
			mustExit(t, constants.ExitOK, code, out)
			be := testBackend(t, app)
			snapshot := snapshotPayload(t, app, be, "claude", "main")
			legacy := filepath.Join(app.Paths.CredStoreDir("claude", "main"), ".credentials.json")
			writeFile(t, legacy, "legacy credential was kept")
			setRealClaudeConfig(t, app, map[string]any{"codeModeCaveatsAcceptedV1": true, "bypassPermissionsModeAccepted": true})
			if tc.override != nil {
				app.Env.Getenv = func(key string) string { return tc.override[key] }
				app.Env.LookupEnv = func(key string) (string, bool) {
					value, found := tc.override[key]
					return value, found
				}
			}

			shared := app.Paths.ClaudeSharedRunDir("main")
			rawHome := filepath.Join(shared, ".native-login", fixtureClaudeNativeStoreName)
			generationCredential := filepath.Join(rawHome, ".credentials.json")
			nativePayload := claudeOAuthPayload(refreshedToken, expiresAt)
			if tc.credentialOf != "" {
				nativePayload = attributedClaudeCredential(refreshedToken, tc.credentialOf, expiresAt)
			}
			writeFile(t, generationCredential, nativePayload)
			writeFile(t, filepath.Join(rawHome, ".claude.json"), claudeIdentityFile(tc.owner))
			writeFile(t, filepath.Join(filepath.Dir(rawHome), "active"), fixtureClaudeNativeStoreName+"\n")
			if tc.localSettings != "" {
				writeFile(t, filepath.Join(rawHome, "settings.json"), tc.localSettings)
			}
			if tc.userRef {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"theme":"dark","env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/ref"}}`)
			}
			nativeHome, err := filepath.EvalSymlinks(rawHome)
			if err != nil {
				t.Fatal(err)
			}

			if !app.isKaeManagedHome(nativeHome) || claudeSharedRunAccount(app.Paths, nativeHome) != "main" {
				t.Fatal("canonical managed directory is not classified as shared")
			}

			status, err := json.Marshal(map[string]any{
				"loggedIn": true, "authMethod": "claude.ai", "apiProvider": tc.provider,
				"subscriptionType": "fixture", "configDirectory": nativeHome,
			})
			if err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(t.TempDir(), "claude")
			previous := runner.RunLeasedStdioToCompletion
			t.Cleanup(func() { runner.RunLeasedStdioToCompletion = previous })
			statusReads := 0
			runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(_ context.Context, name, dir string, env, args []string,
				exchange func(io.WriteCloser, io.Reader) error,
			) error {
				statusReads++
				if tc.renewed {
					seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
				}
				if name != binary || dir != nativeHome || !slices.Equal(args, []string{"auth", "status", "--json"}) ||
					!slices.Contains(env, "CLAUDE_CONFIG_DIR="+nativeHome) ||
					slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, claude.EnvSecureStorageDir+"=") }) {
					t.Fatalf("unexpected auth status = %q %q %v with %v", name, dir, args, env)
				}
				reader, writer := io.Pipe()
				defer reader.Close()
				defer writer.Close()
				return exchange(writer, strings.NewReader(string(status)))
			})
			app.Env.LookPath = func(name string) (string, error) {
				if tc.securityShim && name == "security" {
					return "/fixture/security", nil
				}
				if name != "claude" {
					t.Fatalf("unexpected lookup %s", name)
				}
				return binary, nil
			}
			if tc.securityShim {
				app.Env.GOOS = "darwin"
			}

			started := false
			withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
				started = true
				wantArgs := []string{}
				if tc.userRef {
					wantArgs = []string{"--settings", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"` + nativeHome + `"}}`}
				}
				if name != binary || !slices.Equal(args, wantArgs) || len(env) != 4 ||
					!slices.Equal(env[:2], []string{"CLAUDE_CONFIG_DIR=" + nativeHome, "KAE_ACCOUNT=claude/main"}) ||
					!slices.Contains(env, "CLAUDE_CODE_DISABLE_AGENT_VIEW=1") {
					t.Fatalf("unexpected launch = %q %v with %v", name, args, env)
				}
				childEnv := adapter.Env{Home: app.Env.Home, Getenv: func(key string) string {
					for _, entry := range env {
						name, value, _ := strings.Cut(entry, "=")
						if name == key {
							return value
						}
					}
					return ""
				}}
				got, err := claudeStatusline(ctx, app.Paths, childEnv,
					[]byte(`{"rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}}}`), time.Unix(1799990000, 0), testNewApp)
				// The statusline names the launch's account first (docs/CLI.md § Claude statusline input).
				if got != "kae:main · 5h 27% (2h46m)" || err != nil {
					t.Fatalf("statusline = %q, %v", got, err)
				}
				writer, err := lock.Acquire(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
				writer.Release()
				if !errors.Is(err, lock.ErrBusy) {
					t.Fatalf("account writer can race Claude launch: %v", err)
				}
				other := *app
				other.Paths.RuntimeDir = t.TempDir()
				alias := filepath.Join(t.TempDir(), "data")
				if err := os.Symlink(app.Paths.DataDir, alias); err != nil {
					t.Fatal(err)
				}
				other.Paths.DataDir = alias
				// Renewal shares the launch's leases; Claude Code's lock orders
				// its renewal against the session. A browser renewal's exclusive
				// native lease still sees the launch across runtimes and aliases.
				held, _, err := other.acquireClaudeRenewalLocks(ctx, "main", true)
				releaseLocks(held)
				if err != nil {
					t.Fatalf("renewal waits for an open Claude launch: %v", err)
				}
				if native, err := other.acquireClaudeNativeLease(ctx, "main", false, true); exitOf(err) != constants.ExitLockBusy {
					if native != nil {
						native.Release()
					}
					t.Fatalf("a different runtime and data alias can replace the store under a Claude launch: %v", err)
				}
				held, _, err = other.acquireClaudeRenewalLocks(ctx, "side", true)
				releaseLocks(held)
				if err != nil {
					t.Fatalf("main launch blocked another account: %v", err)
				}
				linked := readFile(t, filepath.Join(nativeHome, "settings.json"))
				if tc.userRef {
					if strings.Contains(linked, "SECURESTORAGE") || !strings.Contains(linked, `"theme":"dark"`) {
						t.Fatalf("settings = %q; want the copy without the reference", linked)
					}
				} else if linked != `{"theme":"dark"}` {
					t.Fatalf("settings = %q", linked)
				}
				// The managed login's store takes the notice acknowledgements too.
				assertClaudeRunFields(t, readFile(t, filepath.Join(nativeHome, ".claude.json")), map[string]string{
					"/codeModeCaveatsAcceptedV1": "true", "/bypassPermissionsModeAccepted": "",
				})
				return constants.ExitOK, nil
			})
			code, out = captureStdout(t, func() int {
				mode := tc.mode
				if mode == "" {
					mode = runModeSharedConfig
				}
				return runRun(ctx, app, opts, mode, "claude", "main", tc.child)
			})
			mustExit(t, tc.wantCode, code, out)
			if started != (tc.wantCode == constants.ExitOK) {
				t.Fatalf("launched = %t, response = %q", started, out)
			}
			// The sign-in check records another account's deadline as this one's.
			if tc.credentialOf == "side" && statusReads != 0 {
				t.Fatalf("read the sign-in status of another account's login %d times", statusReads)
			}
			if readFile(t, generationCredential) != nativePayload || readFile(t, legacy) != "legacy credential was kept" ||
				snapshotPayload(t, app, be, "claude", "main") != snapshot {
				t.Fatal("shared launch changed a credential")
			}
			if strings.Contains(out, nativePayload) || strings.Contains(out, refreshedToken) || strings.Contains(out, "do-not-report") {
				t.Fatal("launch response contains a credential")
			}
		})
	}
}

func TestRelinkClaudeNativeSharedConfigUsesSelectedSettings(t *testing.T) {
	app := testApp(t, nil)
	ctx := t.Context()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, mainToken, "main")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	shared := app.Paths.ClaudeSharedRunDir("main")
	root := filepath.Join(shared, ".native-login")
	generation := filepath.Join(root, fixtureClaudeNativeStoreName)
	oldSettings := filepath.Join(shared, "settings.json")
	chosenSettings := filepath.Join(generation, "settings.json")
	writeFile(t, oldSettings, `{"theme":"legacy"}`)
	writeFile(t, chosenSettings, `{"theme":"chosen"}`)
	writeFile(t, filepath.Join(root, "active"), fixtureClaudeNativeStoreName+"\n")

	relink := func() int { return runRun(ctx, app, opts, runModeRelink, "claude", "main", nil) }
	opts.DryRun = true
	code, out = captureStdout(t, relink)
	mustExit(t, constants.ExitOK, code, out)
	if readFile(t, chosenSettings) != `{"theme":"chosen"}` {
		t.Fatal("preview changed the selected settings")
	}
	opts.DryRun = false
	code, out = captureStdout(t, relink)
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[claudeRelinkReport](t, out, "run_relink_report")
	if report.BackupDir == "" {
		t.Fatalf("relink report = %q", out)
	}
	if readFile(t, oldSettings) != `{"theme":"legacy"}` || readFile(t, chosenSettings) != `{"theme":"dark"}` ||
		readFile(t, filepath.Join(report.BackupDir, "settings.json")) != `{"theme":"chosen"}` {
		t.Fatal("relink did not back up and restore only the selected settings")
	}
}

func TestClaudeSharedLoginSelectionAppearsInLocalReports(t *testing.T) {
	app := testApp(t, nil)
	app.Env.GOOS = "darwin"
	ctx := t.Context()
	const name = "main"
	const identity = `{"emailAddress":"you@example.com","accountUuid":"fixture-account","organizationUuid":"fixture-workspace"}`
	const otherIdentity = `{"emailAddress":"you@example.com","accountUuid":"fixture-account","organizationUuid":"other-workspace"}`
	capture := account.Account{
		Tool: constants.ToolClaude, Name: name, Identity: "you@example.com", CapturedAt: app.Now(),
		ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(identity)),
	}
	if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, name), capture); err != nil {
		t.Fatal(err)
	}
	root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
	selector := filepath.Join(root, claudeNativeSelectorName)
	profile := filepath.Join(root, fixtureClaudeNativeStoreName, ".claude.json")
	writeFile(t, selector, fixtureClaudeNativeStoreName+"\n")
	selectedAt := app.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(selector, selectedAt, selectedAt); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, profileIdentity string
		want                  time.Time
		untrusted             bool
		readableConfig        bool
	}{
		{"same workspace", identity, selectedAt, false, false},
		{"different workspace", otherIdentity, time.Time{}, false, false},
		{"owner-readable large config", identity, selectedAt, false, true},
		{"hard-linked identity", identity, time.Time{}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := `{"oauthAccount":` + tc.profileIdentity + `}`
			if tc.readableConfig {
				config += strings.Repeat(" ", quotaSourceFileLimit)
			}
			writeFile(t, profile, config)
			if tc.readableConfig {
				if err := os.Chmod(profile, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.untrusted {
				if err := os.Link(profile, profile+".other"); err != nil {
					t.Fatal(err)
				}
			}
			list, _, _, err := buildAccountItemsWithUsage(ctx, app, constants.ToolClaude, app.readState(), true, false)
			if err != nil || len(list) != 1 || !list[0].SharedConfigLoginAt.Equal(tc.want) {
				t.Fatalf("cached listing did not report the matching store selection: %v", err)
			}
			watch, err := app.localQuotaSnapshot(ctx, nil)
			if err != nil || len(watch.Accounts) != 1 || !watch.Accounts[0].SharedConfigLoginAt.Equal(tc.want) {
				t.Fatalf("local watch did not report the matching store selection: %v", err)
			}
		})
	}
	if err := os.Remove(profile + ".other"); err != nil {
		t.Fatal(err)
	}
	collector := newQuotaCollector(app)
	complete, _, err := collector.tickWithUsage(ctx, true, func(before quotaSnapshot) error {
		if len(before.Accounts) != 1 || !before.Accounts[0].SharedConfigLoginAt.IsZero() {
			t.Fatal("the baseline includes selection evidence before the completed read")
		}
		return os.Remove(selector)
	})
	if err != nil || len(complete.Accounts) != 1 || !complete.Accounts[0].SharedConfigLoginAt.IsZero() {
		t.Fatalf("completed watch reused a selection that disappeared in the same tick: %v", err)
	}
}
