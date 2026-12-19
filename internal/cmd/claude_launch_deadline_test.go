package cmd

import (
	"bytes"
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
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func stubClaudeDeadlineRevisionFromSelected(t *testing.T) {
	t.Helper()
	previous := probeClaudeLoginRevision
	t.Cleanup(func() { probeClaudeLoginRevision = previous })
	probeClaudeLoginRevision = func(app *App, ctx context.Context, _, name, _ string) (keychain.LoginItemRevision, error) {
		home, err := app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name))
		if err != nil {
			return keychain.LoginItemRevision{}, err
		}
		return selectedClaudeBrowserRevision(ctx, app, home)
	}
}

func selectedClaudeDeadlineFixture(t *testing.T) (*App, account.Account, string) {
	t.Helper()
	app := testApp(t, nil)
	app.Env.GOOS = "darwin"
	app.Env.LookPath = managedClaudeFixtureLookPath
	identity := claudeOAuthAccount("fixture-user", "you@example.com")
	capture := account.Account{
		Tool: constants.ToolClaude, Name: "main", CapturedAt: app.Now(),
		Identity: "you@example.com", ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(identity)),
	}
	if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
		t.Fatal(err)
	}
	root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(capture.Name))
	home := filepath.Join(root, fixtureClaudeNativeStoreName)
	writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
	writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+identity+`}`)
	canonicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	return app, capture, canonicalHome
}

func TestRunClaudeLaunchDeadline(t *testing.T) {
	const date = "2099-01-01T00:00:00Z"
	for _, tc := range []struct {
		name      string
		flag      string
		value     any
		want      string
		wantCode  int
		readCount int
	}{
		{name: "dated", value: date, want: string(constants.ClaudeLoginDated), readCount: 2},
		{name: "explicit null", want: string(constants.ClaudeLoginDateNotReported), readCount: 2},
		{name: "omitted", flag: "omit", readCount: 1},
		{name: "wrong config directory", flag: "other home", value: date, wantCode: constants.ExitAuthMissing, readCount: 1},
		{name: "unavailable item", flag: "unavailable", value: date, readCount: 1},
		{name: "revision changed in auth status", flag: "changed item", value: date, readCount: 2},
		{name: "same second as pre-probe across boundary", flag: "same second", value: date, readCount: 1},
		{name: "clock rolled back in auth status", flag: "clock rollback", value: date, readCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			observed := app.Now().Add(250 * time.Millisecond)
			now := observed
			app.Now = func() time.Time { return now }
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: observed.Add(-time.Minute).Truncate(time.Second)}
			var probes, checks, launches int
			oldProbe := probeClaudeLoginRevision
			t.Cleanup(func() { probeClaudeLoginRevision = oldProbe })
			probeClaudeLoginRevision = func(pinned *App, ctx context.Context, configured, name, owner string) (keychain.LoginItemRevision, error) {
				if configured != app.Paths.DataDir || name != capture.Name || owner == "" || pinned.claudeDeadlineOwner(ctx, capture, home) != owner {
					t.Fatal("native metadata lookup did not use the verified owner and generation")
				}
				if probes == 0 && checks != 0 || probes == 1 && checks != 1 {
					t.Fatal("item revision lookup did not straddle auth status")
				}
				probes++
				if tc.flag == "unavailable" {
					return keychain.LoginItemRevision{}, os.ErrNotExist
				}
				if tc.flag == "same second" {
					now = observed.Add(2 * time.Second)
					return keychain.LoginItemRevision{Identity: revision.Identity, Modified: observed.Truncate(time.Second)}, nil
				}
				return revision, nil
			}
			oldRun, oldStatus := runner.RunWithEnv, runner.RunLeasedStdioToCompletion
			t.Cleanup(func() { runner.RunWithEnv, runner.RunLeasedStdioToCompletion = oldRun, oldStatus })
			runner.RunWithEnv = func(_ context.Context, req runner.Request) (string, string, int) {
				binary, args := req.Name, req.Args
				if binary != "/usr/bin/security" || !slices.Equal(args, []string{"find-generic-password", "-s", claude.NativeConfigKeychainNamespace(home), "-a", "claude-code-user"}) {
					t.Fatalf("unexpected local credential check: %s %v", binary, args)
				}
				return "", "", 0
			}
			runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(_ context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
				checks++
				if binary != "/fixture/claude" || dir != home || !slices.Equal(args, []string{"auth", "status", "--json"}) ||
					!slices.Contains(env, "CLAUDE_CONFIG_DIR="+home) {
					t.Fatalf("unexpected auth status: %s %s %v", binary, dir, args)
				}
				status := map[string]any{
					"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
					"subscriptionType": "fixture", "configDirectory": home,
				}
				if tc.flag != "omit" {
					status["loginExpiresAt"] = tc.value
				}
				switch tc.flag {
				case "other home":
					status["configDirectory"] = filepath.Dir(home)
				case "changed item":
					revision.Identity[0]++
				case "clock rollback":
					now = now.Add(-time.Second)
				}
				reader, writer := io.Pipe()
				defer reader.Close()
				defer writer.Close()
				raw, err := json.Marshal(status)
				if err != nil {
					t.Fatal(err)
				}
				return exchange(writer, bytes.NewReader(raw))
			})
			withInteractive(t, func(_ context.Context, env []string, binary string, _ ...string) (int, error) {
				launches++
				if binary != "/fixture/claude" || !slices.Contains(env, "CLAUDE_CONFIG_DIR="+home) {
					t.Fatalf("launched %s with wrong managed config", binary)
				}
				return constants.ExitOK, nil
			})
			code, stdout, stderr := captureBoth(t, func() int {
				return runRun(t.Context(), app, commonOpts{Format: formatJSON}, runModeDefault, capture.Tool, capture.Name, nil)
			})
			mustExit(t, tc.wantCode, code, stdout+stderr)
			if checks != 1 || probes != tc.readCount || (launches == 1) != (tc.wantCode == constants.ExitOK) {
				t.Fatalf("auth status calls = %d, revision probes = %d, launches = %d", checks, probes, launches)
			}
			result := app.readClaudeLoginObservation(t.Context(), capture, now)
			if tc.want == "" {
				if result == nil || result.State != constants.ClaudeLoginNotObserved {
					t.Fatalf("unverified launch wrote display evidence: %+v", result)
				}
			} else if result == nil || result.State != constants.ClaudeLoginState(tc.want) || !result.ObservedAt.Equal(observed) ||
				tc.value != nil && result.LatestExpiresAt.Format(time.RFC3339) != tc.value || tc.value == nil && !result.LatestExpiresAt.IsZero() {
				t.Fatalf("wrong launch deadline observation: %+v", result)
			}
		})
	}
}

func TestClaudeDeadlineReadReasons(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wantReason string
		wantProbes int
	}{
		{name: "routing override", wantReason: "shared_selection_unverified"},
		{name: "malformed record", wantReason: "observation_unusable"},
		{name: "future record", wantReason: "observation_unusable"},
		{name: "metadata unavailable", wantReason: "login_metadata_unavailable", wantProbes: 1},
		{name: "item mismatch", wantReason: "observation_binding_unverified", wantProbes: 1},
		{name: "item written in the observed second", wantReason: "observation_binding_unverified", wantProbes: 1},
		{name: "record replaced during read", wantReason: "observation_binding_unverified", wantProbes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			ctx := t.Context()
			pinned, err := app.withCanonicalClaudeData(ctx)
			if err != nil {
				t.Fatal(err)
			}
			owner := pinned.claudeDeadlineOwner(ctx, capture, home)
			if owner == "" {
				t.Fatal("fixture has no eligible registration")
			}
			observedAt := app.Now()
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: observedAt.Add(-time.Minute)}
			switch tc.name {
			case "future record":
				observedAt = observedAt.Add(time.Hour)
			case "item written in the observed second":
				observedAt = observedAt.Truncate(time.Second).Add(-250 * time.Millisecond)
				revision.Modified = observedAt.Truncate(time.Second)
			}
			path := filepath.Join(filepath.Dir(home), claudeDeadlineFile)
			raw, err := json.Marshal(claudeDeadlineReceipt{
				Version: constants.SchemaVersion, Binding: claudeDeadlineBinding(owner, revision, observedAt, []byte("null")),
				ObservedAt: observedAt, End: []byte("null"),
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "malformed record" {
				raw = []byte(home)
			}
			writeFile(t, path, string(raw))
			if tc.name == "routing override" {
				app.Env.Getenv = func(key string) string {
					if key == "ANTHROPIC_BASE_URL" {
						return "https://example.com"
					}
					return ""
				}
			}
			oldProbe := probeClaudeLoginRevision
			t.Cleanup(func() { probeClaudeLoginRevision = oldProbe })
			probes := 0
			probeClaudeLoginRevision = func(_ *App, _ context.Context, configured, name, gotOwner string) (keychain.LoginItemRevision, error) {
				if configured != app.Paths.DataDir || name != capture.Name || gotOwner != owner {
					t.Fatal("metadata check targeted a different login")
				}
				probes++
				switch tc.name {
				case "metadata unavailable":
					return keychain.LoginItemRevision{}, errors.New(home)
				case "item mismatch":
					revision.Identity[0]++
				case "record replaced during read":
					replacement := path + ".next"
					writeFile(t, replacement, string(raw))
					if err := os.Rename(replacement, path); err != nil {
						t.Fatal(err)
					}
				}
				return revision, nil
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return runLsAccount(ctx, app, commonOpts{Format: formatJSON})
			})
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			var report struct {
				Accounts []struct {
					Observation map[string]string `json:"shared_config_login_observation"`
				} `json:"accounts"`
			}
			if err := json.Unmarshal([]byte(stdout), &report); err != nil || len(report.Accounts) != 1 {
				t.Fatalf("invalid listing: %s %v", stdout, err)
			}
			got := report.Accounts[0].Observation
			if len(got) != 2 || got["state"] != "unverified" || got["reason"] != tc.wantReason || strings.Contains(stdout+stderr, home) {
				t.Fatalf("listing observation = %v, want unverified with reason %q and no private details", got, tc.wantReason)
			}
			if probes != tc.wantProbes {
				t.Fatalf("metadata probes = %d, want %d", probes, tc.wantProbes)
			}
		})
	}
}

func TestClaudeDeadlineKeepsNewerSameBinding(t *testing.T) {
	ctx := t.Context()
	app, capture, home := selectedClaudeDeadlineFixture(t)
	now := app.Now()
	wallClock := now
	app.Now = func() time.Time { return wallClock }
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner := pinned.claudeDeadlineOwner(ctx, capture, home)
	revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute)}
	newer := claude.LoginDeadline{Reported: true, Latest: now.Add(time.Hour)}
	writeOlder := func() {
		pinned.saveClaudeLoginDeadline(ctx, capture, home, revision, claude.LoginDeadline{Reported: true}, now.Add(-time.Second), owner, constants.ClaudeRevisionObserverLaunch,
			func(context.Context) bool {
				t.Error("older writer reached publish")
				return true
			})
	}
	pinned.saveClaudeLoginDeadline(ctx, capture, home, revision, newer, now, owner, constants.ClaudeRevisionObserverLaunch, func(context.Context) bool {
		writeOlder()
		return true
	})
	writeOlder()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(home), claudeDeadlineFile))
	if errors.Is(err, os.ErrNotExist) {
		t.Fatal("newer writer produced no receipt")
	}
	receipt, end, valid := decodeClaudeDeadlineReceipt(raw)
	if err != nil || !valid || end == nil || !end.Equal(newer.Latest) || !receipt.ObservedAt.Equal(now) {
		t.Fatalf("older writer replaced newer evidence: %v, %v, %v", receipt.ObservedAt, end, err)
	}

	wallClock = now.Add(-15 * time.Second)
	pinned.saveClaudeLoginDeadline(ctx, capture, home, revision, claude.LoginDeadline{Reported: true}, wallClock, owner, constants.ClaudeRevisionObserverLaunch,
		func(context.Context) bool { return true })
	raw, err = os.ReadFile(filepath.Join(filepath.Dir(home), claudeDeadlineFile))
	receipt, end, valid = decodeClaudeDeadlineReceipt(raw)
	if err != nil || !valid || end != nil || !receipt.ObservedAt.Equal(wallClock) {
		t.Fatalf("future receipt blocked a verified observation after clock recovery: %v, %v, %v", receipt.ObservedAt, end, err)
	}
}

type claudeDeadlineRequestPipe struct {
	bytes.Buffer
	finish func() error
}

func (pipe *claudeDeadlineRequestPipe) Close() error { return pipe.finish() }

// holdClaudeRevisionBudget widens the revision worker budget for a test that
// runs the worker exchange in process, where real file reads can outlast the
// production 200ms budget on a loaded host.
func holdClaudeRevisionBudget(t *testing.T, budget time.Duration) {
	t.Helper()
	original := claudeDeadlineRevisionBudget
	claudeDeadlineRevisionBudget = budget
	t.Cleanup(func() { claudeDeadlineRevisionBudget = original })
}

func TestBoundedClaudeDeadlineRevisionProtocol(t *testing.T) {
	for _, trial := range []struct {
		name       string
		different  bool
		cancel     bool
		wantNative int
	}{
		{name: "matching registered store", wantNative: 1},
		{name: "unverified owner", different: true},
		{name: "canceled worker", cancel: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			pinned, err := app.withCanonicalClaudeData(ctx)
			if err != nil {
				t.Fatal(err)
			}
			owner := pinned.claudeDeadlineOwner(ctx, capture, home)
			if owner == "" {
				t.Fatal("fixture has no eligible registration")
			}
			want := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: app.Now().Add(-time.Hour)}
			holdClaudeRevisionBudget(t, time.Minute)
			t.Setenv("KAE_TEST_PRIVATE_VALUE", "unrelated-canary")
			originalLookup, originalRun := selectedClaudeBrowserRevision, runner.RunOwnedProtocolPipeGroup
			t.Cleanup(func() {
				selectedClaudeBrowserRevision = originalLookup
				runner.RunOwnedProtocolPipeGroup = originalRun
			})
			nativeReads := 0
			selectedClaudeBrowserRevision = func(_ context.Context, worker *App, candidate string) (keychain.LoginItemRevision, error) {
				nativeReads++
				if candidate != home || worker.Paths.DataDir != pinned.Paths.DataDir {
					t.Fatalf("worker read a different Keychain route: %q", candidate)
				}
				return want, nil
			}
			runner.RunOwnedProtocolPipeGroup = func(workerCtx context.Context, binary, work string, env, args []string, talk func(io.WriteCloser, io.Reader) error) error {
				if !filepath.IsAbs(binary) || work != app.Env.Home ||
					!slices.Equal(args, []string{claudeDeadlineRevisionCommand}) || slices.Contains(env, "KAE_TEST_PRIVATE_VALUE=unrelated-canary") {
					t.Fatal("invalid private worker invocation")
				}
				if trial.cancel {
					cancel()
					return workerCtx.Err()
				}
				var response bytes.Buffer
				request := &claudeDeadlineRequestPipe{}
				request.finish = func() error {
					status := exchangeClaudeDeadlineRevision(workerCtx, request, &response, func(config string) *App {
						if config != app.ConfigPath {
							t.Fatalf("worker reconstructed a different config: %q", config)
						}
						return app
					})
					if status != constants.ExitOK {
						return os.ErrInvalid
					}
					return nil
				}
				return talk(request, &response)
			}
			if trial.different {
				owner = strings.Repeat("0", 64)
			}
			got, err := pinned.boundedClaudeLoginRevision(ctx, app.Paths.DataDir, capture.Name, owner)
			if trial.wantNative == 1 {
				if err != nil || got != want {
					t.Fatalf("verified revision did not reach caller: %v", err)
				}
			} else if err == nil || got != (keychain.LoginItemRevision{}) {
				t.Fatal("unverified worker supplied a revision")
			}
			if nativeReads != trial.wantNative {
				t.Fatalf("native lookup calls = %d, want %d", nativeReads, trial.wantNative)
			}
		})
	}
}
