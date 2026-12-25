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
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// withInteractive replaces runner.RunInteractive for one test.
func withInteractive(t *testing.T, fn func(ctx context.Context, extraEnv []string, name string, args ...string) (int, error)) {
	t.Helper()
	saved := runner.RunInteractive
	runner.RunInteractive = func(ctx context.Context, req runner.Request) (int, error) {
		extraEnv, name, args := runnertest.Added(req.Env), req.Name, req.Args
		return fn(ctx, extraEnv, name, args...)
	}
	t.Cleanup(func() { runner.RunInteractive = saved })
}

func TestClaudeRelaunchPreservesDistinctCredentialsAtEqualExpiry(t *testing.T) {
	for _, mode := range []string{runModeIsolated, runModeSharedConfig} {
		for _, tc := range []struct {
			name     string
			token    string
			wantExit int
			legacy   bool
		}{
			{name: "distinct", token: refreshedToken, wantExit: constants.ExitUnsafeRefused},
			{name: "same", token: mainToken, wantExit: constants.ExitOK},
			{name: "distinct_after_legacy_migration", token: refreshedToken, wantExit: constants.ExitUnsafeRefused, legacy: true},
		} {
			if tc.legacy && mode != runModeIsolated {
				continue
			}
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				const tool, name = constants.ToolClaude, "main"
				app := testApp(t, nil)
				deadline := expiryIn(app, 4*time.Hour)
				capturedExpiry := deadline
				if tc.legacy {
					capturedExpiry = deadline.Add(-time.Hour)
				}
				captureClaudeAt(t, app, name, mainToken, capturedExpiry)
				path := filepath.Join(app.Paths.CredStoreDir(tool, name), ".credentials.json")
				starts := 0
				withInteractive(t, func(_ context.Context, _ []string, _ string, _ ...string) (int, error) {
					starts++
					return constants.ExitOK, nil
				})
				run := func() int {
					return runRun(t.Context(), app, commonOpts{Format: formatJSON}, mode, tool, name, nil)
				}
				code, out := captureStdout(t, run)
				mustExit(t, constants.ExitOK, code, out)
				if starts != 1 {
					t.Fatal("initial launch did not establish a prepared home")
				}

				be := testBackend(t, app)
				snapshot := snapshotPayload(t, app, be, tool, name)
				live := claudeOAuthPayload(tc.token, deadline) + "\n"
				writeFile(t, path, live)
				legacyPath := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), ".credentials.json")
				legacy := claudeOAuthPayload(rolledBackToken, deadline)
				if tc.legacy {
					writeFile(t, legacyPath, legacy)
				}
				app = testAppAtHome(app.Env.Home, nil)
				code, out = captureStdout(t, run)
				if code != tc.wantExit {
					t.Errorf("relaunch exit = %d, want %d", code, tc.wantExit)
				}
				wantStarts := 1
				if tc.wantExit == constants.ExitOK {
					wantStarts++
				} else if !strings.Contains(out, "cannot order the existing Claude credential") ||
					strings.Contains(out, mainToken) || strings.Contains(out, refreshedToken) ||
					strings.Contains(out, rolledBackToken) {
					t.Error("expected a redacted refusal explaining that the credentials cannot be ordered")
				}
				if starts != wantStarts {
					t.Errorf("total child starts = %d, want %d", starts, wantStarts)
				}
				if tc.wantExit == constants.ExitUnsafeRefused && readFile(t, path) != live {
					t.Error("relaunch changed the live credential")
				}
				if snapshotPayload(t, app, be, tool, name) != snapshot {
					t.Error("relaunch changed the captured credential")
				}
				if tc.legacy {
					contents, err := os.ReadFile(legacyPath)
					if err != nil || string(contents) != legacy {
						t.Error("relaunch changed or removed the pre-split credential")
					}
				}
			})
		}
	}
}

func TestClaudeIsolatedLaunchPreservesKeychainFallback(t *testing.T) {
	const tool, name = constants.ToolClaude, "main"
	app := testApp(t, nil)
	app.Env.GOOS = "darwin"
	expiry := expiryIn(app, 4*time.Hour)
	captured := claudeOAuthPayload(mainToken, expiry)
	useProc(app, &runnertest.SecurityFake{Stdout: captured})
	captureClaude(t, app, name, mainToken)
	fallback := claudeOAuthPayload(refreshedToken, expiry)
	path := filepath.Join(app.Paths.CredStoreDir(tool, name), ".credentials.json")
	writeFile(t, path, fallback)
	be := testBackend(t, app)
	before := snapshotPayload(t, app, be, tool, name)
	home := app.Paths.GlobalIsolatedHomeDir(tool, name)
	missing := &runnertest.SecurityFake{Stderr: "security: could not be found", Code: 44}
	useProc(app, missing)
	err := app.materializeDirCredential(t.Context(), be, tool, name, home, false, dirCredentialClaudeIsolatedRun)
	if code := exitOf(err); code != constants.ExitUnsafeRefused {
		t.Fatalf("prepare exited %d, want %d", code, constants.ExitUnsafeRefused)
	}
	if !slices.Contains(missing.Args(), "find-generic-password") {
		t.Fatal("the missing Keychain item must be checked without writing credentials")
	}
	if readFile(t, path) != fallback || snapshotPayload(t, app, be, tool, name) != before {
		t.Fatal("preparation changed the live fallback or the saved credential")
	}
}

func TestSplitAtDashDash(t *testing.T) {
	kaeArgs, child := splitAtDashDash([]string{"claude", "main", "--", "claude", "-p", "hi"})
	if strings.Join(kaeArgs, " ") != "claude main" || strings.Join(child, " ") != "claude -p hi" {
		t.Fatalf("unexpected: %v %v", kaeArgs, child)
	}
	_, child = splitAtDashDash([]string{"claude", "main"})
	if child != nil {
		t.Fatalf("expected nil child: %v", child)
	}
}

func TestRunPassEnvFlags(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"repeatable", []string{"--pass-env", "TASK_CONTEXT", "codex", "side", "--pass-env=TASK_REPORT_ROOT"}, "unsupported_option"},
		{"tool alias", []string{"--pass-env", "TASK_CONTEXT", "cod", "side"}, "terminal_local"},
		{"assignment", []string{"codex", "side", "--pass-env", "TASK_CONTEXT", "--pass-env=TASK_REPORT_ROOT=fixture-secret"}, "permitted environment variable name"},
		{"secret", []string{"codex", "side", "--pass-env", "OTHER_TOKEN"}, "permitted environment variable name"},
		{"control", []string{"codex", "side", "--pass-env", "CODEX_EXEC_SERVER_URL"}, "permitted environment variable name"},
		{"other tool", []string{"claude", "side", "--pass-env", "TASK_CONTEXT"}, "unsupported_option"},
		{"other mode", []string{"--isolated", "codex", "side", "--pass-env", "TASK_CONTEXT"}, "unsupported_option"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			writeFile(t, path, "[tools.codex]\nterminal_local = \"never\"\n")
			args := append([]string{"--json", "--config", path}, tc.args...)
			code, out := captureStdout(t, func() int { return cmdRun(context.Background(), args, testNewApp) })
			if code != constants.ExitUsage || !strings.Contains(out, tc.want) || strings.Contains(out, "fixture-secret") {
				t.Fatalf("unexpected exit %d and output %s", code, out)
			}
		})
	}
}

func TestRunConnectionStatusRejectsInvalidArguments(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"codex", "side", "--pid=1"}, "require --connection-status"},
		{[]string{"--connection-status", "codex", "side", "--pid", "2147483648"}, "positive process ID"},
		{[]string{"--connection-status", "cod", "side", "--pid", "2147483648"}, "positive process ID"},
		{[]string{"--connection-status", "codex", "side", "--pid="}, "positive process ID"},
		{[]string{"--connection-status", "codex", "side", "--thread", "bad-thread"}, "Codex thread UUID"},
		{[]string{"--connection-status", "codex", "side", "--terminal-local"}, "accepts no launch options or child command"},
		{[]string{"--connection-status", "codex", "side", "--", "codex"}, "accepts no launch options or child command"},
	} {
		code, out := captureStdout(t, func() int { return cmdRun(context.Background(), append([]string{"--json"}, tc.args...), testNewApp) })
		if code != constants.ExitUsage || !strings.Contains(out, tc.want) {
			t.Errorf("%q returned %d and %s", tc.args, code, out)
		}
	}
}

func TestRunResumeRejectsConflictingOptions(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	for _, tc := range []struct {
		args   []string
		reason string
	}{
		{[]string{"codex", "side", "--resume=-flag"}, "invalid_resume_id"},
		{[]string{"claude", "side", "--resume="}, "invalid_resume_id"},
		{[]string{"claude", "side", "--resume"}, "invalid_resume_id"},
		{[]string{"claude", "side", "--resume", "--mode=shared"}, "invalid_resume_id"},
		{[]string{"--resume", thread, "claude", "side", "extra"}, "unsupported_option"},
		{[]string{"--resume", thread, "-P", "side"}, "unsupported_option"},
		{[]string{"--resume", thread, "cursor", "side"}, "unsupported_option"},
		{[]string{"--resume", thread, "claude", "../side"}, "unsupported_option"},
		{[]string{"-s", "codex", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"-i", "claude", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--env", "--shared-config", "claude", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--relink-shared-config", "claude", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--no-prompt", "codex", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--terminal-local", "claude", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--terminal-local", "--pass-env", "TASK_CONTEXT", "codex", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--connection-status", "codex", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"--thread", thread, "codex", "side", "--resume", thread}, "unsupported_option"},
		{[]string{"codex", "side", "--resume", thread, "--", "codex"}, "unsupported_option"},
		{[]string{"claude", "side", "--resume", thread, "--"}, "unsupported_option"},
		{[]string{"--force", "claude", "side"}, "unsupported_option"},
		{[]string{"--force", "--resume", thread, "codex", "side"}, "unsupported_option"},
		{[]string{"--force", "--connection-status", "codex", "side"}, "unsupported_option"},
	} {
		code, out := captureStdout(t, func() int { return cmdRun(t.Context(), append([]string{"--json"}, tc.args...), testNewApp) })
		report := decodeReport[errorReport](t, out, "error_report")
		if code != constants.ExitUsage || report.ErrorCode != "usage" || report.Reason != tc.reason ||
			strings.Contains(out, "-flag") || strings.Contains(out, "../side") {
			t.Errorf("%q returned %d and %s", tc.args, code, out)
		}
	}
}

func TestRunResumePreviewRedactsInvalidFlagValue(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const invalid = "--terminal-local=private-value-canary"
	for _, flags := range [][]string{
		{"--json", invalid},
		{invalid, "--json"},
		{invalid, "--format", "json"},
		{"--json", invalid, "--dry-run=false"},
		{"--format=json", "--format=private-value-canary"},
	} {
		args := append([]string{"run", "--dry-run", "--resume", thread, "codex", "side"}, flags...)
		code, out, stderr := captureBoth(t, func() int { return root(args, testNewApp) })
		report := decodeReport[errorReport](t, out, "error_report")
		if code != constants.ExitUsage || stderr != "" || report.ErrorCode != "usage" || strings.Contains(out, "private-value-canary") {
			t.Errorf("%q returned %d, stdout %s, stderr %s", args, code, out, stderr)
		}
	}
	args := []string{"run", "--pass-env", "--resume", "--json", invalid, "codex", "side"}
	code, out, stderr := captureBoth(t, func() int { return root(args, testNewApp) })
	if code != constants.ExitUsage || out != "" || !strings.Contains(stderr, "Usage of run:") {
		t.Fatalf("ordinary run parse error returned %d, stdout %s, stderr %s", code, out, stderr)
	}
}

func TestRunResumeDoesNotFallThroughPreviewFlags(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	for _, tc := range []struct {
		args   []string
		reason string
	}{
		{args: []string{"--resume", thread, "codex", "side", "-", "--dry-run", "--json"}},
		{args: []string{"--dry-run", "--dry-run=false", "--json", "--resume", thread, "codex", "side"}},
		{args: []string{"--dry-run", "--format=json", "--format=text", "--resume", "invalid", "codex", "side"}, reason: constants.RunReasonInvalidResumeID},
	} {
		args := append([]string{"run"}, tc.args...)
		code, stdout, stderr := captureBoth(t, func() int { return root(args, testNewApp) })
		report := decodeReport[errorReport](t, stdout, "error_report")
		if code != constants.ExitUsage || stderr != "" || report.ErrorCode != "usage" || report.Reason != tc.reason {
			t.Errorf("%q returned %d, stdout %s, stderr %s", args, code, stdout, stderr)
		}
	}
}

func TestRunResumeLaunchesSelectedClaudeAccount(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	captureClaudeAt(t, app, "side", sideToken, time.Now().Add(time.Hour))
	seedClaude(t, app, mainToken, "main-uuid")
	sharedConfig := filepath.Join(app.Env.Home, ".claude.json")
	source := readFile(t, sharedConfig)
	writeFile(t, sharedConfig, strings.Replace(source, `{"oauthAccount":`, `{"hasCompletedOnboarding":true,"oauthAccount":`, 1))

	const id = "12345678-1234-1234-1234-123456789abc"
	home := app.Paths.ClaudeSharedRunDir("side")
	cred := app.Paths.CredStoreDir(constants.ToolClaude, "side")
	wantEnv := []string{"CLAUDE_CONFIG_DIR=" + home, "CLAUDE_SECURESTORAGE_CONFIG_DIR=" + cred, "KAE_ACCOUNT=claude/side"}
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("Claude started without workspace trust")
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return cmdRun(t.Context(), []string{"--dry-run", "--json", "--no-prompt", "--resume", id, "claude", "side"}, testNewApp)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	preview := decodeReport[runResumePreview](t, out, "run_resume_preview_report")
	if stderr != "" || preview.Tool != "claude" || preview.Account != "side" || preview.Route != "shared-config" ||
		preview.ConversationID != id || !preview.NoPrompt {
		t.Fatalf("unexpected preview, stdout %s and stderr %s", out, stderr)
	}
	if _, err := os.Lstat(home); !os.IsNotExist(err) {
		t.Fatalf("preview prepared the destination home: %v", err)
	}
	code, out, stderr = captureBoth(t, func() int {
		return cmdRun(t.Context(), []string{"--json", "--no-prompt", "--resume", id, "claude", "side"}, testNewApp)
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	var report errorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Reason != "workspace_untrusted" {
		t.Fatalf("expected workspace trust refusal, got %s (%v)", out, err)
	}

	// The default login remains in the real home while both launches use side.
	trusted := fmt.Sprintf(`{"hasCompletedOnboarding":true,"projects":{%q:{"hasTrustDialogAccepted":true}},"oauthAccount":%s}`,
		workspace, claudeOAuthAccount("main-uuid", "you@example.com"))
	writeFile(t, sharedConfig, trusted)
	const permissions = `{"permissions":{"deny":["Bash"]}}`
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"shortcut", []string{"--no-prompt", "--resume", id, "claude", "side"}, []string{"--resume", id}},
		{
			"explicit",
			[]string{"--no-prompt", "claude", "side", "--", "claude", "--resume", id, "--settings", permissions},
			[]string{"--resume", id, "--settings", permissions},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withInteractive(t, func(_ context.Context, env []string, binary string, args ...string) (int, error) {
				if binary != "claude" || !slices.Equal(args, tc.want) || !slices.Equal(env, wantEnv) {
					t.Fatalf("child = %s %q, env %q", binary, args, env)
				}
				if !strings.Contains(readFile(t, filepath.Join(cred, ".credentials.json")), sideToken) ||
					!strings.Contains(readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")), mainToken) {
					t.Fatal("Claude did not keep destination and default logins separate")
				}
				return 23, nil
			})
			code, out, stderr := captureBoth(t, func() int { return cmdRun(t.Context(), tc.args, testNewApp) })
			mustExit(t, 23, code, out+stderr)
		})
	}
}

// codex's `run -s` is the copying shared run: it applies the account to the live store
// for the child, restores what was live, and recaptures what the child refreshed.
// claude's points its child at the managed login instead (run_claude_reference_test.go).
func TestRunAuthTransaction(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedCodexAccounts(t, app) // side is live

	const refreshed = "rt-main-REFRESHED-IN-CHILD"
	ranChild := false
	withInteractive(t, func(_ context.Context, _ []string, name string, args ...string) (int, error) {
		ranChild = true
		if name != "codex" {
			t.Fatalf("unexpected child: %s %v", name, args)
		}
		// During the run the live state must be the main account.
		live := readFile(t, codexAuthFile(app))
		if !strings.Contains(live, "rt-main") {
			t.Fatalf("main account not applied during run: %s", live)
		}
		// Simulate an OAuth refresh by the child.
		writeFile(t, codexAuthFile(app), consistentLogin(conflictAcctMain, refreshed))
		return 7, nil
	})

	code, _ := captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeShared, "codex", "main", []string{"codex"})
	})
	if !ranChild {
		t.Fatal("child did not run")
	}
	if code != 7 {
		t.Fatalf("child exit code not propagated: %d", code)
	}
	// Previous (side) live state restored.
	if live := readFile(t, codexAuthFile(app)); !strings.Contains(live, "rt-side") {
		t.Fatalf("previous state not restored: %s", live)
	}
	// Refreshed credential recaptured into the main snapshot.
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); !strings.Contains(got, refreshed) {
		t.Fatalf("refreshed token not recaptured: %s", got)
	}
}

func TestRunExplicitSharedHint(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, config, "version = 1\n")
	code, out := captureStdout(t, func() int {
		return cmdRun(t.Context(), []string{"--config", config, "--json", "-s", "claude"}, testNewApp)
	})
	mustExit(t, constants.ExitNotFound, code, out)
	if !strings.Contains(out, "kae run -s claude ") {
		t.Fatalf("explicit shared mode was lost from the hint: %s", out)
	}
}

func TestRunClaudeSharedConfig(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, sideToken, "side")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
	seedClaude(t, app, mainToken, "main")
	realHome := filepath.Join(app.Env.Home, ".claude")
	canonicalHome, err := filepath.EvalSymlinks(realHome)
	if err != nil {
		t.Fatal(err)
	}
	sharedSession := filepath.Join(realHome, "projects", "example", "session.jsonl")
	writeFile(t, sharedSession, "{}")
	writeFile(t, filepath.Join(realHome, "usage-exact.json"), "{}")
	home := app.Paths.ClaudeSharedRunDir("side")
	cred := app.Paths.CredStoreDir("claude", "side")
	withInteractive(t, func(ctx context.Context, extraEnv []string, name string, args ...string) (int, error) {
		env := map[string]string{}
		for _, value := range extraEnv {
			key, val, _ := strings.Cut(value, "=")
			env[key] = val
		}
		if name != "claude" || len(args) != 0 || env["CLAUDE_CONFIG_DIR"] != home || env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] != cred || env["KAE_ACCOUNT"] != "claude/side" {
			t.Fatalf("unexpected child: %s %v %v", name, args, extraEnv)
		}
		if !strings.Contains(readFile(t, filepath.Join(cred, ".credentials.json")), sideToken) ||
			!strings.Contains(readFile(t, filepath.Join(realHome, ".credentials.json")), mainToken) {
			t.Fatal("Claude did not get separate credentials")
		}
		for _, name := range []string{"settings.json", "projects"} {
			if got, err := os.Readlink(filepath.Join(home, name)); err != nil || got != filepath.Join(canonicalHome, name) {
				t.Fatalf("shared %s link = %q, %v", name, got, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(home, "usage-exact.json")); !os.IsNotExist(err) {
			t.Fatalf("shared-run home unexpectedly has a quota alias: %v", err)
		}
		got, err := claudeStatusline(ctx, app.Paths, adapter.Env{Home: app.Env.Home, Getenv: func(key string) string {
			return env[key]
		}}, []byte(`{"rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}}}`), time.Unix(1799990000, 0), testNewApp)
		if err != nil || got != "kae:side · 5h 27% (2h46m)" {
			t.Fatalf("statusline = %q, %v", got, err)
		}
		return 7, nil
	})
	mustExit(t, 7, runRun(ctx, app, opts, runModeDefault, "claude", "side", nil), "")
	if got := readFile(t, filepath.Join(realHome, "usage-exact.json")); got != "{}" {
		t.Fatalf("shared home quota changed: %s", got)
	}
	acc, _, err := account.Load(app.Paths.AccountDir("claude", "side"))
	if err != nil {
		t.Fatal(err)
	}
	cache := usageCache{}
	views, _ := app.projectQuotaLocalUsage(ctx, []account.Account{acc}, nil, time.Unix(1799990000, 0), &cache, nil, nil, claudeUsageSeparate)
	if got := views[toolAccount{"claude", "side"}]; len(got.Windows) != 1 || got.Windows[0].UsedPercent != 27 || got.Delivery != constants.UsageDeliveryLocalFile {
		t.Fatalf("account's display view = %+v", got)
	}
	if len(cache.Entries) != 0 {
		t.Fatalf("display-only reading entered the cache: %+v", cache.Entries)
	}
}

// readHookBackend calls onGet before each read.
type readHookBackend struct {
	secret.Backend
	onGet func()
}

func (b readHookBackend) Get(ctx context.Context, ref string) ([]byte, bool, error) {
	b.onGet()
	return b.Backend.Get(ctx, ref)
}

// A launch on the account's credential store stops when the account gets a managed
// login during its checks.
func TestRunClaudeSharedConfigStopsWhenTheLoginIsRenewed(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	captureClaudeAt(t, app, "side", sideToken, expiryIn(app, 4*time.Hour))
	starts, reads, renewAt := 0, 0, 0
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { starts++; return 0, nil })
	mustExit(t, constants.ExitOK, runRun(ctx, app, opts, runModeDefault, "claude", "side", nil), "")
	app.backendForTest = readHookBackend{testBackend(t, app), func() {
		if reads++; reads == renewAt {
			seedClaudeGeneration(t, app, "side", "side", managedSourceFirst, true)
		}
	}}
	// The last read of a launch is that of its login check.
	mustExit(t, constants.ExitOK, runRun(ctx, app, opts, runModeDefault, "claude", "side", nil), "")
	reads, renewAt = 0, reads
	code, stderr := captureStderr(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
	mustExit(t, constants.ExitLockBusy, code, stderr)
	if starts != 2 || !strings.Contains(stderr, "was just renewed") {
		t.Fatalf("%d launches: %q", starts, stderr)
	}
}

func TestRunClaudeSharedConfigSettings(t *testing.T) {
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}

	const policy = `{"permissions":{"denyInsteadOfPrompting":true,"allow":["Bash(/bin/orch report:*)"],"deny":["Edit(//repo/.git/**)","Write(//repo/.git/**)","Edit(//state/p/c/**)","Write(//state/p/c/**)"]}}`
	file := filepath.Join(t.TempDir(), "settings with spaces.json")
	writeFile(t, file, policy)
	unsafe := filepath.Join(t.TempDir(), "unsafe.json")
	writeFile(t, unsafe, `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"private-fixture-value"},"permissions":{"deny":[]}}`)
	for _, tc := range []struct {
		name string
		args []string
		exit int
	}{
		{"orch inline", []string{"--settings", policy}, 7},
		{"file", []string{"--settings=" + file}, 7},
		{"literal prompt without policy", nil, 7},
		{"literal prompt when continuing", []string{"--continue"}, 7},
		{"policy when continuing", []string{"--continue", "--settings", policy}, 7},
		{"policy after boolean option", []string{"--disable-slash-commands", "--settings", policy}, 7},
		{"policy after combined short options", []string{"-pc", "--settings", policy}, 7},
		{"literal prompt after attached short value", []string{"-nworker"}, 7},
		{"policy after attached short value", []string{"-pnworker", "--settings", policy}, 7},
		{"separator after grouped short value", []string{"-pn", "--"}, 7},
		{"separator after flag value", []string{"--system-prompt", "--"}, 7},
		{"authentication override", []string{"--settings", unsafe}, constants.ExitUnsafeRefused},
		{"invalid permissions", []string{"--settings", `{"permissions":null}`}, constants.ExitUnsafeRefused},
		{"invalid deny list", []string{"--settings", `{"permissions":{"deny":"Write(//repo/.git/**)"}}`}, constants.ExitUnsafeRefused},
		{"unclosed deny rule", []string{"--settings", `{"permissions":{"deny":["Write(//repo/.git/**"]}}`}, constants.ExitUnsafeRefused},
		{"control character in tool name", []string{"--settings", `{"permissions":{"deny":["Write\u0000"]}}`}, constants.ExitUnsafeRefused},
		{"NUL in selector", []string{"--settings", `{"permissions":{"deny":["Write(//repo/.git/**\u0000)"]}}`}, constants.ExitUnsafeRefused},
		{"oversized inline", []string{"--settings", strings.Repeat(" ", 64<<10) + policy}, constants.ExitUnsafeRefused},
		{"non-JSON whitespace", []string{"--settings", "\u00a0" + policy}, constants.ExitUnsafeRefused},
		{"duplicate permissions", []string{"--settings", `{"permissions":{"deny":["Write(//repo/.git/**)"]},"permissions":{"deny":[]}}`}, constants.ExitUnsafeRefused},
		{"duplicate deny list", []string{"--settings", `{"permissions":{"deny":["Write(//repo/.git/**)"],"deny":[]}}`}, constants.ExitUnsafeRefused},
		{"missing argument", []string{"--settings"}, constants.ExitUsage},
		{"duplicate flags", []string{"--settings", policy, "--settings=" + policy}, constants.ExitUsage},
		{"setting sources still unsupported", []string{"--settings", policy, "--setting-sources", ""}, constants.ExitUnsupported},
		{"option may consume settings flag", []string{"--system-prompt", "--settings", policy}, constants.ExitUsage},
		{"option consumes separator before unsafe settings", []string{"--system-prompt", "--", "--settings", unsafe}, constants.ExitUnsafeRefused},
		{"settings bundled into short options", []string{"-pc-settings=" + unsafe}, constants.ExitUsage},
		{"settings sources bundled into short options", []string{"-p-setting-sources=local"}, constants.ExitUsage},
		{"separator bundled into short options", []string{"-p-", "--settings", policy}, constants.ExitUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			seedClaude(t, app, sideToken, "side")
			mustExit(t, constants.ExitOK, runCapture(ctx, app, commonOpts{Format: formatText}, "claude", "side"), "")
			child := append([]string{"claude", "-p"}, tc.args...)
			child = append(child, "--", "--settings")
			want := slices.Clone(child[1:])
			if tc.name == "file" {
				want = []string{"-p", "--settings", policy, "--", "--settings"}
			}
			launched := false
			withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
				launched = true
				if name != "claude" || !slices.Equal(args, want) || !slices.Contains(env, "KAE_ACCOUNT=claude/side") {
					t.Fatalf("child = %s %q %q", name, args, env)
				}
				return 7, nil
			})
			code, out := captureStdout(t, func() int {
				return runRun(ctx, app, opts, runModeSharedConfig, "claude", "side", child)
			})
			mustExit(t, tc.exit, code, out)
			if launched != (tc.exit == 7) || strings.Contains(out, "private-fixture-value") || strings.Contains(out, unsafe) {
				t.Fatalf("launched=%v, stdout=%q", launched, out)
			}
		})
	}
}

func TestRunClaudeSavedLoginPreflight(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name, oauth, reason string
	}{
		{"login expired", fmt.Sprintf(`{"accessToken":"fixture","refreshToken":"fixture","expiresAt":%d,"refreshTokenExpiresAt":%d}`, now.Unix()-60, now.Unix()), constants.RunAuthExpired},
		{"access missing and refresh expired", fmt.Sprintf(`{"accessToken":"","refreshToken":"fixture","expiresAt":%d,"refreshTokenExpiresAt":%d}`, now.Unix()+60, now.Unix()), constants.RunAuthExpired},
		{"access expired but login valid", fmt.Sprintf(`{"accessToken":"fixture","refreshToken":"fixture","expiresAt":%d,"refreshTokenExpiresAt":%d}`, now.Unix()-60, now.Unix()+60), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = func() time.Time { return now }
			seedClaude(t, app, mainToken, "main")
			seedClaudeOAuth(t, app, tc.oauth)
			opts := commonOpts{Format: formatJSON}
			code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
			mustExit(t, constants.ExitOK, code, out)
			launched := false
			withInteractive(t, func(_ context.Context, _ []string, _ string, _ ...string) (int, error) {
				launched = true
				return constants.ExitOK, nil
			})
			code, out = captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "main", nil) })
			if tc.reason == "" {
				mustExit(t, constants.ExitOK, code, out)
				if !launched {
					t.Fatal("renewable saved login should start the child")
				}
				return
			}
			mustExit(t, constants.ExitAuthMissing, code, out)
			var got errorReport
			if err := json.Unmarshal([]byte(out), &got); err != nil || got.Reason != tc.reason || launched || strings.Contains(out, "fixture") {
				t.Fatalf("pre-launch response = %q, launched = %t", out, launched)
			}
			relogin := []string{"kae", "relogin", "claude"} // the capture made it the active account
			if !slices.Equal(got.ReloginCommand, relogin) || !strings.Contains(got.Message, "claude/main has expired") || !strings.Contains(got.Message, strings.Join(relogin, " ")) {
				t.Fatalf("the refusal must name the account and its re-login: %q", out)
			}
		})
	}
}

func TestRunClaudeSharesPreparedLoginWithoutOverwritingRefresh(t *testing.T) {
	app := testApp(t, nil)
	ctx := t.Context()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, mainToken, "main")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)

	starts := 0
	credentialFile := filepath.Join(app.Paths.CredStoreDir("claude", "main"), ".credentials.json")
	run := func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "main", nil) }
	withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
		starts++
		switch starts {
		case 1:
			fresh := strings.Replace(readFile(t, credentialFile), mainToken, refreshedToken, 1)
			writeFile(t, credentialFile, fresh)
			mustExit(t, constants.ExitOK, run(), "")
			legacyHome := app.Paths.GlobalIsolatedHomeDir("claude", "main")
			legacyPath := filepath.Join(legacyHome, ".credentials.json")
			legacyPayload := claudeOAuthPayload("fixture-legacy-refresh", app.Now().Add(12*time.Hour))
			writeFile(t, legacyPath, legacyPayload)
			writeFile(t, filepath.Join(legacyHome, ".claude.json"), claudeIdentityFile("main"))
			be := testBackend(t, app)
			saved := snapshotPayload(t, app, be, "claude", "main")
			code, report := captureStdout(t, func() int {
				return runRun(ctx, app, opts, runModeIsolated, "claude", "main", nil)
			})
			mustExit(t, constants.ExitLockBusy, code, report)
			if legacy, err := os.ReadFile(legacyPath); err != nil || string(legacy) != legacyPayload || snapshotPayload(t, app, be, "claude", "main") != saved {
				t.Fatalf("refused launch migrated its existing credential: %v", err)
			}
			if got := readFile(t, credentialFile); got != fresh {
				t.Fatal("overlapping launch overwrote the rotated credential")
			}
			private := filepath.Join(app.Paths.ClaudeSharedRunDir("main"), ".claude.json")
			identity := readFile(t, private)
			writeFile(t, private, strings.Replace(identity, `"main"`, `"side"`, 1))
			code, report = captureStdout(t, run)
			mustExit(t, constants.ExitUnsafeRefused, code, report)
			writeFile(t, private, identity)
			writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"theme":"dark"}`)
			code, report = captureStdout(t, run)
			mustExit(t, constants.ExitOK, code, report)
			assertClaudeRunFields(t, readFile(t, private), map[string]string{"/theme": `"dark"`})
			code, report = captureStdout(t, func() int {
				return runRun(ctx, app, opts, runModeRelink, "claude", "main", nil)
			})
			mustExit(t, constants.ExitLockBusy, code, report)
		case 2, 3:
			if !strings.Contains(readFile(t, credentialFile), refreshedToken) {
				t.Fatal("a later launch did not see the running account's rotated credential")
			}
		default:
			t.Fatal("a launch requiring preparation unexpectedly started")
		}
		return constants.ExitOK, nil
	})
	mustExit(t, constants.ExitOK, run(), "")
	if starts != 3 {
		t.Fatalf("started %d children, want 3", starts)
	}
}

func TestRunClaudeKeepsMacOSFileDriverExclusive(t *testing.T) {
	app := testApp(t, map[string]string{constants.EnvKaeClaudeDriver: constants.DriverValueFile})
	app.Env.GOOS = "darwin"
	ctx := t.Context()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, mainToken, "main")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	run := func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "main", nil) }
	starts := 0
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		starts++
		if starts > 1 {
			t.Fatal("macOS file-backed parallel launch unexpectedly started")
		}
		code, report := captureStdout(t, run)
		mustExit(t, constants.ExitLockBusy, code, report)
		return constants.ExitOK, nil
	})
	mustExit(t, constants.ExitOK, run(), "")
	if starts != 1 {
		t.Fatalf("started %d children, want 1", starts)
	}
}

func TestRelinkClaudeSharedConfigKeepsLocalEdits(t *testing.T) {
	app := testApp(t, nil)
	ctx := t.Context()
	opts := commonOpts{Format: formatText}
	home := app.Paths.ClaudeSharedRunDir("side")
	shared := filepath.Join(app.Env.Home, ".claude", "settings.json")
	local := filepath.Join(home, "settings.json")
	writeFile(t, shared, `{"theme":"dark"}`)
	writeFile(t, local, `{"theme":"light"}`)
	private := filepath.Join(home, ".claude.json")
	writeFile(t, private, "{}")
	unavailable := filepath.Join(home, "CLAUDE.md")
	writeFile(t, unavailable, "local instructions")
	prepared, err := app.prepareClaudeSharedSettings(t.Context(), home, "", prepareClaudeLinks)
	if err != nil || len(prepared.Items) != 1 || prepared.Items[0] != "settings.json" || readFile(t, local) != `{"theme":"light"}` {
		t.Fatalf("normal startup changed a local override: %v, %v", prepared.Items, err)
	}
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "agents", "example.md"), "shared agent")
	unknownLink := filepath.Join(home, "local-only-link")
	missingSourceLink := filepath.Join(home, "keybindings.json")
	for _, link := range []string{unknownLink, missingSourceLink} {
		if err := os.Symlink("local-nonshared", link); err != nil {
			t.Fatal(err)
		}
	}
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("relink started a child")
		return 0, nil
	})
	dryRun := commonOpts{Format: formatJSON, DryRun: true}
	code, out, stderr := captureBoth(t, func() int {
		return runRun(ctx, app, dryRun, runModeRelink, "claude", "side", []string{"claude"})
	})
	if code != constants.ExitUsage || !json.Valid([]byte(out)) || stderr != "" {
		t.Fatalf("expected a structured usage error: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	code, out = captureStdout(t, func() int { return runRun(ctx, app, dryRun, runModeRelink, "claude", "side", nil) })
	mustExit(t, constants.ExitOK, code, out)
	preview := decodeReport[claudeRelinkReport](t, out, "run_relink_report")
	if !preview.DryRun || !slices.Equal(preview.Items, []string{"settings.json", "agents"}) || preview.BackupDir != "" {
		t.Fatalf("unexpected relink preview: %s", out)
	}
	if readFile(t, local) != `{"theme":"light"}` {
		t.Fatal("dry-run modified the local override")
	}
	mustExit(t, constants.ExitOK, runRun(ctx, app, opts, runModeRelink, "claude", "side", nil), "")
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(home), ".shared-run-backup-*", "settings.json"))
	if err != nil || len(backups) != 1 || readFile(t, backups[0]) != `{"theme":"light"}` {
		t.Fatalf("local override was not backed up: %v, %v", backups, err)
	}
	if info, err := os.Lstat(local); err != nil || info.Mode()&os.ModeSymlink == 0 ||
		readFile(t, local) != `{"theme":"dark"}` || readFile(t, shared) != `{"theme":"dark"}` {
		t.Fatalf("shared settings were not relinked: %v", err)
	}
	if readFile(t, private) != "{}" || readFile(t, unavailable) != "local instructions" {
		t.Fatal("relink altered private settings or an entry without a shared source")
	}
	if readFile(t, filepath.Join(home, "agents", "example.md")) != "shared agent" {
		t.Fatal("relink did not recover a missing link")
	}
	for _, link := range []string{unknownLink, missingSourceLink} {
		if target, err := os.Readlink(link); err != nil || target != "local-nonshared" {
			t.Fatalf("relink changed an unrelated link: %s, %v", target, err)
		}
	}
}

func TestRunAuthNotCaptured(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("child must not run")
		return 0, nil
	})
	code, out := captureStdout(t, func() int {
		return runRun(ctx, app, commonOpts{Format: formatText}, runModeShared, "claude", "nope", []string{"claude"})
	})
	mustExit(t, constants.ExitNotFound, code, out)
}

// With no -- <cmd>, a single-tool target defaults the child to that tool's
// upstream binary (claude→claude, cursor→cursor-agent).
func TestDefaultChildCmd(t *testing.T) {
	cases := []struct {
		target  runTarget
		profile string
		want    string // "" => expect a usage error
	}{
		{runTarget{Tool: constants.ToolClaude, Account: "main"}, "", "claude"},
		{runTarget{Tool: constants.ToolCursor, Account: "main"}, "", "cursor-agent"},
		{runTarget{Tool: constants.ToolAgy, Account: "main"}, "", "agy"},
	}
	for _, tc := range cases {
		got, err := defaultChildCmd([]runTarget{tc.target}, "")
		if err != nil || len(got) != 1 || got[0] != tc.want {
			t.Fatalf("%s: defaultChildCmd = %v, %v; want [%s]", tc.target.Tool, got, err, tc.want)
		}
	}
	// A profile target (or any multi-tool target) has no single binary to default.
	_, err := defaultChildCmd([]runTarget{{Tool: "claude", Account: "main"}}, "myprofile")
	if exitOf(err) != constants.ExitUsage || !strings.Contains(err.Error(), "kae run [-s|-i|--env] <profile> -- <cmd...>") {
		t.Fatalf("profile target must require an explicit -- <cmd> and name the profile form: %v", err)
	}
	if _, err := defaultChildCmd([]runTarget{{Tool: "claude"}, {Tool: "codex"}}, ""); exitOf(err) != constants.ExitUsage {
		t.Fatalf("multi-tool target must require an explicit -- <cmd>: %v", err)
	}
}

// End-to-end: kae run claude main (no --) applies the account and launches
// the defaulted `claude` child through the runner seam.
func TestRunDefaultsChildBinary(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, mainToken, "main-uuid")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
	mustExit(t, constants.ExitOK, code, out)
	enrollClaudeManagedLogin(t, app, "main")

	var childName string
	withInteractive(t, func(_ context.Context, _ []string, name string, _ ...string) (int, error) {
		childName = name
		return 0, nil
	})
	// nil childCmd => runRun resolves the default child.
	code, out = captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeShared, "claude", "main", nil)
	})
	mustExit(t, constants.ExitOK, code, out)
	if childName != "claude" {
		t.Fatalf("default child = %q, want claude", childName)
	}
}

func TestRunEnvMode(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	code, out := captureStdout(t, func() int {
		return runEnvSet(ctx, app, opts, []string{"claude", "ci", "ANTHROPIC_API_KEY=sk-test-123"})
	})
	mustExit(t, constants.ExitOK, code, out)

	var gotEnv []string
	withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
		gotEnv = extraEnv
		return 0, nil
	})
	code, out = captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeEnv, "claude", "ci", []string{"claude", "-p", "x"})
	})
	mustExit(t, constants.ExitOK, code, out)
	if !slices.Equal(gotEnv, []string{"ANTHROPIC_API_KEY=sk-test-123", "KAE_ACCOUNT=claude/ci"}) {
		t.Fatalf("env not injected: %v", gotEnv)
	}

	// missing profile
	code, out = captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeEnv, "codex", "ci", []string{"codex"})
	})
	mustExit(t, constants.ExitNotFound, code, out)
}

func TestEnvSetStdinAndUnset(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}

	values, err := parseEnvAssignments([]string{"GEMINI_API_KEY"}, strings.NewReader("from-stdin\n"))
	if err != nil || values["GEMINI_API_KEY"] != "from-stdin" {
		t.Fatalf("stdin value: %v %v", values, err)
	}
	if _, err := parseEnvAssignments([]string{"A=1", "B"}, strings.NewReader("")); err == nil {
		t.Fatal("mix of forms must fail")
	}
	if _, err := parseEnvAssignments([]string{"bad-name=1"}, nil); err == nil {
		t.Fatal("invalid var name must fail")
	}

	code, out := captureStdout(t, func() int {
		return runEnvSet(ctx, app, opts, []string{"agy", "ci", "GEMINI_API_KEY=g-1", "GOOGLE_CLOUD_PROJECT=p-1"})
	})
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int { return runEnvList(ctx, app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "GEMINI_API_KEY") || strings.Contains(out, "g-1") {
		t.Fatalf("list must show names, never values: %s", out)
	}
	code, out = captureStdout(t, func() int {
		return runEnvUnset(ctx, app, opts, []string{"agy", "ci", "GEMINI_API_KEY"})
	})
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int {
		return runEnvUnset(ctx, app, opts, []string{"agy", "ci"})
	})
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int {
		return runEnvUnset(ctx, app, opts, []string{"agy", "ci"})
	})
	mustExit(t, constants.ExitNotFound, code, out)
}

func TestRunModeRemoved(t *testing.T) {
	// --mode was removed in v0.8.0; it must give a targeted pointer (exit 64),
	// validated before any environment access.
	for _, args := range [][]string{
		{"--mode", "env", "claude", "main", "--", "true"},
		{"--config", "--resume", "--mode=shared", "claude", "side"},
	} {
		code, out := captureStderr(t, func() int { return cmdRun(t.Context(), args, testNewApp) })
		if code != constants.ExitUsage || !strings.Contains(out, "--mode was removed") {
			t.Fatalf("run %q must point at -s/-i/--env, got %d: %s", args, code, out)
		}
	}
}

func TestRunIsolated(t *testing.T) {
	app := applyTestApp(t, nil) // claude main/side captured; main/side profiles
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	// Record the live login so a leaked mutation would be detectable.
	beforeLive := readFile(t, credsPath)

	var gotEnv []string
	withInteractive(t, func(_ context.Context, extraEnv []string, _ string, _ ...string) (int, error) {
		gotEnv = extraEnv
		return 0, nil
	})

	// run -i materializes the per-account global isolated home and points the
	// child there; it never mutates the live credential and takes no tool lock.
	held, err := lock.Acquire(app.Paths.LocksDir(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeIsolated, "claude", "main", []string{"claude"})
	})
	held.Release()
	mustExit(t, constants.ExitOK, code, out)
	wantHome := app.Paths.GlobalIsolatedHomeDir("claude", "main")
	wantCred := app.Paths.CredStoreDir("claude", "main")
	// Both variables, or the child finds no credential where it looks: the home
	// carries the sessions and the credential is the account's one shared copy.
	want := []string{"KAE_ACCOUNT=claude/main", "CLAUDE_CONFIG_DIR=" + wantHome, "CLAUDE_SECURESTORAGE_CONFIG_DIR=" + wantCred}
	if !slices.Equal(gotEnv, want) {
		t.Fatalf("isolated env: %v, want %v", gotEnv, want)
	}
	if got := readFile(t, filepath.Join(wantCred, ".credentials.json")); !strings.Contains(got, mainToken) {
		t.Fatalf("isolated credential not materialized: %s", got)
	}
	if live := readFile(t, credsPath); live != beforeLive {
		t.Fatalf("run -i must not touch the live credential: %s", live)
	}

	// A single explicit unsupported tool exits 5.
	code, out = captureStdout(t, func() int {
		return runRun(ctx, app, opts, runModeIsolated, "agy", "main", []string{"agy"})
	})
	mustExit(t, constants.ExitUnsupported, code, out)
}

func TestRunIsolatedHoldsTheSharedLifecycleLockForTheChild(t *testing.T) {
	app := applyTestApp(t, nil)
	ctx := context.Background()
	renameTried := false
	withInteractive(t, func(_ context.Context, _ []string, _ string, _ ...string) (int, error) {
		renameTried = true
		// A second reader is allowed while this child is alive.
		reader, err := lock.AcquireShared(app.Paths.LocksDir(), isolationLifecycleLockName(constants.ToolClaude))
		if err != nil {
			t.Fatalf("second run-i reader was serialized: %v", err)
		}
		reader.Release()
		// Rename needs the exclusive side, so it must fail before changing paths.
		_, err = buildAccountRename(ctx, app, commonOpts{Format: formatText}, "claude", "main", "renamed")
		if exitOf(err) != constants.ExitLockBusy {
			t.Fatalf("rename during run-i exit=%d err=%v", exitOf(err), err)
		}
		return 0, nil
	})
	code, out := captureStdout(t, func() int {
		return runRun(ctx, app, commonOpts{Format: formatText}, runModeIsolated,
			"claude", "main", []string{"claude"})
	})
	mustExit(t, constants.ExitOK, code, out)
	if !renameTried {
		t.Fatal("child did not run")
	}
	if _, found, err := account.Load(app.Paths.AccountDir("claude", "main")); err != nil || !found {
		t.Fatalf("old account changed during the child: found=%v err=%v", found, err)
	}
	if _, found, err := account.Load(app.Paths.AccountDir("claude", "renamed")); err != nil || found {
		t.Fatalf("rename target created during the child: found=%v err=%v", found, err)
	}
}

func TestRunClaudeIsolatedLeaseProtectsTheCredentialAndBinding(t *testing.T) {
	app := applyTestApp(t, nil)
	chdirTemp(t)
	ctx := t.Context()
	opts := commonOpts{Format: formatJSON}
	code, out := captureStdout(t, func() int { return runPin(ctx, app, opts, "side", modeShared, true) })
	mustExit(t, constants.ExitOK, code, out)

	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		return constants.ExitOK, nil
	})
	runShared := func() int { return runRun(ctx, app, opts, runModeSharedConfig, "claude", "main", nil) }
	code, out = captureStdout(t, runShared)
	mustExit(t, constants.ExitOK, code, out)

	binding := readFile(t, fragmentRelPath)
	home := app.Paths.GlobalIsolatedHomeDir("claude", "main")
	identity := filepath.Join(home, ".claude.json")
	credential := filepath.Join(app.Paths.CredStoreDir("claude", "main"), ".credentials.json")
	be := testBackend(t, app)
	snapshot := snapshotPayload(t, app, be, "claude", "main")
	fresh := claudeOAuthPayload(refreshedToken, app.Now().Add(12*time.Hour))
	runIsolated := func() int { return runRun(ctx, app, opts, runModeIsolated, "claude", "main", nil) }
	starts := 0
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		starts++
		if starts > 1 {
			if got := readFile(t, credential); got != fresh {
				t.Fatal("overlapping launch replaced the running account's credential")
			}
			return constants.ExitOK, nil
		}
		writeFile(t, credential, fresh)
		beforeIdentity := readFile(t, identity)
		code, out := captureStdout(t, func() int { return runRebind(ctx, app, opts, "claude", "main", true) })
		mustExit(t, constants.ExitLockBusy, code, out)
		code, out = captureStdout(t, runIsolated)
		mustExit(t, constants.ExitOK, code, out)
		if readFile(t, fragmentRelPath) != binding || readFile(t, identity) != beforeIdentity {
			t.Fatal("an operation changed the binding or isolated identity during the child")
		}
		if readFile(t, credential) != fresh || snapshotPayload(t, app, be, "claude", "main") != snapshot {
			t.Fatal("an operation rewrote or harvested the running credential")
		}
		newerCapture := claudeOAuthPayload("newer-fixture-login", app.Now().Add(24*time.Hour))
		writeSnapshotPayload(t, app, "claude", "main", newerCapture)
		code, out = captureStdout(t, runIsolated)
		mustExit(t, constants.ExitLockBusy, code, out)
		code, out = captureStdout(t, runShared)
		mustExit(t, constants.ExitLockBusy, code, out)
		if readFile(t, credential) != fresh || snapshotPayload(t, app, be, "claude", "main") != newerCapture {
			t.Fatal("the launch with a newer snapshot changed either copy")
		}
		return constants.ExitOK, nil
	})
	code, out = captureStdout(t, runIsolated)
	mustExit(t, constants.ExitOK, code, out)
	if starts != 2 {
		t.Fatalf("started %d children, want 2", starts)
	}

	code, out = captureStdout(t, func() int { return runRebind(ctx, app, opts, "claude", "main", true) })
	mustExit(t, constants.ExitOK, code, out)
	if readFile(t, fragmentRelPath) == binding {
		t.Fatal("the exited child still prevented the binding update")
	}
}

func TestLoginCapturesAndRestores(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	seedClaude(t, app, sideToken, "side-uuid")

	const newToken = "sk-ant-oat01-NEWLOGIN-dddd"
	withInteractive(t, func(_ context.Context, _ []string, name string, args ...string) (int, error) {
		if name != "claude" || len(args) != 1 || args[0] != "/login" {
			t.Fatalf("unexpected login command: %s %v", name, args)
		}
		seedClaude(t, app, newToken, "main-uuid")
		return 0, nil
	})

	// --restore: capture the new login but put the previous one back
	code, out := captureStdout(t, func() int { return runLogin(ctx, app, opts, "claude", "main", true) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "restored the previous login") {
		t.Fatalf("unexpected output: %s", out)
	}
	if live := readFile(t, credsPath); !strings.Contains(live, sideToken) {
		t.Fatalf("previous login not restored: %s", live)
	}
}

func TestLoginRestoreOnCaptureFailure(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	seedClaude(t, app, sideToken, "side-uuid")

	// the "login flow" logs the user out entirely, so the capture fails
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		if err := os.Remove(credsPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(app.Env.Home, ".claude.json")); err != nil {
			t.Fatal(err)
		}
		return 0, nil
	})
	code, out := captureStdout(t, func() int { return runLogin(ctx, app, opts, "claude", "main", true) })
	mustExit(t, constants.ExitAuthMissing, code, out)
	if live := readFile(t, credsPath); !strings.Contains(live, sideToken) {
		t.Fatalf("--restore must put the previous login back even when capture fails: %s", live)
	}
}

// End-to-end cover for the store a child moves under kae's feet, which is the one
// gap both review rounds named: everything else about it is unit-tested per
// function, and the defect that shipped was in the *wiring*.
//
// codex under `cli_auth_credentials_store = "auto"` reads its keychain item first
// and auth.json only when the item is absent, and its first save creates the item
// and deletes the file — so a login flow moves the store. On the specs resolved
// before the child, all three post-child steps read the store codex abandoned: the
// comparison sees no change, the capture sees no credential, and the restore writes
// a file nothing reads while reporting success.
func TestLoginRestoreFollowsAStoreTheChildMoved(t *testing.T) {
	app := testApp(t, nil)
	app.Env.GOOS = "darwin"
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	authPath := filepath.Join(app.Env.Home, ".codex", "auth.json")
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"),
		"cli_auth_credentials_store = \"auto\"\n")
	const previous = `{"tokens":{"access_token":"previous-access","account_id":"acct-main"}}`
	const loggedIn = `{"tokens":{"access_token":"new-access","account_id":"acct-side"}}`
	writeFile(t, authPath, previous)

	// No keychain item yet, so `auto` resolves to auth.json and the backup records it.
	sim := &keychainSim{}
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		// codex's first save under `auto`: write the item, delete the file.
		sim.present, sim.payload = true, loggedIn
		if err := os.Remove(authPath); err != nil {
			t.Fatal(err)
		}
		return 0, nil
	})

	var code int
	var out string
	useProc(app, sim)
	code, out = captureStdout(t, func() int { return runLogin(ctx, app, opts, "codex", "side", true) })
	mustExit(t, constants.ExitOK, code, out)

	// The login was captured from the item the child created, not reported as
	// "auth unchanged" against the file it deleted.
	meta := readFile(t, filepath.Join(app.Paths.AccountDir("codex", "side"), "account.toml"))
	if !strings.Contains(meta, constants.KindKeychain) {
		t.Fatalf("the snapshot must record the store the child moved to: %s", meta)
	}
	// --restore put the previous credential back **into the item codex now reads**,
	// not into the abandoned file.
	if sim.payload != previous {
		t.Fatalf("keychain item = %s, want the previous credential restored into it", sim.payload)
	}
	if _, err := os.Stat(authPath); err == nil {
		t.Fatal("the restore must not resurrect the store codex abandoned")
	}
}

func TestLoginUnsupportedTool(t *testing.T) {
	app := testApp(t, nil)
	code, out := captureStdout(t, func() int {
		return runLogin(context.Background(), app, commonOpts{Format: formatText}, "agy", "main", false)
	})
	mustExit(t, constants.ExitUnsupported, code, out)
}

func TestMiseInitPrintAndWrite(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	// no profile anywhere -> usage error
	code, out := captureStdout(t, func() int { return runMiseInit(ctx, app, opts, "", constants.ModeAuth, false, false) })
	mustExit(t, constants.ExitUsage, code, out)

	code, out = captureStdout(t, func() int { return runMiseInit(ctx, app, opts, "main", constants.ModeAuth, false, false) })
	mustExit(t, constants.ExitOK, code, out)
	for _, want := range []string{`KAE_PROFILE = "main"`, "[tasks.ai-use]", "kae run claude $KAE_PROFILE -- claude"} {
		if !strings.Contains(out, want) {
			t.Fatalf("print missing %q: %s", want, out)
		}
	}
	if !strings.Contains(out, "[tasks.agy]") {
		t.Fatalf("agy task must be rendered since v0.6.0: %s", out)
	}
	// cursor's CLI binary is cursor-agent, not the tool id.
	if !strings.Contains(out, "kae run cursor $KAE_PROFILE -- cursor-agent") {
		t.Fatalf("cursor task must invoke the cursor-agent binary: %s", out)
	}
	if _, err := os.Stat(".mise.toml"); !os.IsNotExist(err) {
		t.Fatal("print must not write")
	}

	code, out = captureStdout(t, func() int { return runMiseInit(ctx, app, opts, "main", constants.ModeAuth, false, true) })
	mustExit(t, constants.ExitOK, code, out)
	first := readFile(t, ".mise.toml")
	if !strings.Contains(first, miseBlockStart) || !strings.Contains(first, `KAE_PROFILE = "main"`) {
		t.Fatalf("write content: %s", first)
	}

	// rewrite with another profile replaces the block in place
	code, out = captureStdout(t, func() int { return runMiseInit(ctx, app, opts, "side", constants.ModeAuth, false, true) })
	mustExit(t, constants.ExitOK, code, out)
	second := readFile(t, ".mise.toml")
	if strings.Contains(second, `"main"`) || !strings.Contains(second, `KAE_PROFILE = "side"`) {
		t.Fatalf("block not replaced: %s", second)
	}
	if strings.Count(second, miseBlockStart) != 1 {
		t.Fatalf("duplicated block: %s", second)
	}

	// an existing file without markers is refused
	writeFile(t, ".mise.toml", "[tasks.custom]\nrun = \"echo hi\"\n")
	code, out = captureStdout(t, func() int { return runMiseInit(ctx, app, opts, "main", constants.ModeAuth, false, true) })
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if !strings.Contains(readFile(t, ".mise.toml"), "tasks.custom") {
		t.Fatal("unmarked file must not be modified")
	}
}
