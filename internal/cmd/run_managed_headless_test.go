package cmd

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestManagedHeadlessRejectsOtherConversationsAndLaunches(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kae   []string
		child []string
	}{
		{"wrong tool", nil, []string{"codex", "exec", "resume", conversationA, "--", "new instruction"}},
		{"second resume", nil, []string{"claude", "-p", "--resume", conversationA, "--resume", conversationB, "--", "new instruction"}},
		{"fork", nil, []string{"claude", "-p", "--resume", conversationA, "--fork-session", "--", "new instruction"}},
		{"start", nil, []string{"claude", "-p", "--session-id", conversationA, "--", "new instruction"}},
		{"settings file", nil, []string{"claude", "-p", "--resume", conversationA, "--settings", "settings.json", "--", "new instruction"}},
		{"second prompt", nil, []string{"claude", "-p", "--resume", conversationA, "--", "first instruction", "second instruction"}},
		{"missing prompt", nil, []string{"claude", "-p", "--resume", conversationA, "--"}},
		{"empty prompt", nil, []string{"claude", "-p", "--resume", conversationA, "--", " "}},
		{"other store", []string{"-s"}, []string{"claude", "-p", "--resume", conversationA, "--", "new instruction"}},
		{"terminal route", []string{"--terminal-local"}, []string{"claude", "-p", "--resume", conversationA, "--", "new instruction"}},
		{"kae selector", []string{"--resume", conversationB}, []string{"claude", "-p", "--resume", conversationA, "--", "new instruction"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := slices.Concat([]string{"--exec", "--headless"}, tc.kae, []string{"claude", "alt", "--"}, tc.child)
			assertStrictUsage(t, args)
		})
	}
	for _, args := range [][]string{
		{"codex", "exec", "resume", "not-a-uuid", "--", "new instruction"},
		{"codex", "exec", "resume", conversationA, "--last", "--", "new instruction"},
		{"codex", "exec", "resume", conversationA, "-c", "sqlite_home=/different", "--", "new instruction"},
		{"codex", "exec", "resume", conversationA, "--json", "--", "new instruction", "--"},
		{"codex", "exec", "resume", conversationA, "--json", "--", "-"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			assertStrictUsage(t, append([]string{"--exec", "--headless", "codex", "side", "--"}, args...))
		})
	}
}

func TestManagedHeadlessClaudePreservesLaunchAndRequiresBothApprovals(t *testing.T) {
	for _, tc := range []struct {
		name            string
		grant, approval bool
		held            bool
		want            int
	}{
		{"missing grant", false, true, false, constants.ExitUnsafeRefused},
		{"missing approval", true, false, false, constants.ExitUnsafeRefused},
		{"busy conversation", true, true, true, constants.ExitLockBusy},
		{"authorized", true, true, false, constants.ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := strictClaudeFixture(t, tc.approval)
			if tc.grant {
				settings := app.Config.Tools[constants.ToolClaude]
				settings.HeadlessResume, settings.HeadlessPairs = "allowed", []string{"main>alt"}
				app.Config.Tools[constants.ToolClaude] = settings
			}
			leaseName := claudeHeadlessLeasePrefix + conversationA
			if tc.held {
				lease, err := lock.Acquire(app.Paths.DataDir, leaseName)
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Close()
			}
			const text = "--fork-session"
			child := []string{
				"-p", "--resume", conversationA, "--model", "sonnet", "--effort", "high",
				"--permission-mode", "auto", "--settings", `{"permissions":{"deny":["Edit(//protected/**)"]}}`,
				"--output-format", "json", "--add-dir", filepath.Join(app.Env.Home, "report"), "--", text,
			}
			saved := runner.ExecInteractive
			t.Cleanup(func() { runner.ExecInteractive = saved })
			calls := 0
			runner.ExecInteractive = func(_ context.Context, env []string, locks []*lock.Lock, name string, args ...string) error {
				calls++
				if name != "claude" || !slices.Contains(env, "KAE_ACCOUNT=claude/alt") ||
					!slices.Equal(args, child) {
					t.Fatalf("unexpected exec %s %q", name, args)
				}
				leaseFile := lock.Path("", leaseName)
				if !slices.ContainsFunc(locks, func(held *lock.Lock) bool { return filepath.Base(held.GuardFile().Name()) == leaseFile }) {
					t.Fatal("conversation lease was not passed to the process replacement guard")
				}
				return nil
			}
			args := append([]string{"--exec", "--headless", "--json", "claude", "alt", "--", "claude"}, child...)
			withStdin(t, "", func() {
				exit, out, stderr := captureBoth(t, func() int {
					return cmdRun(t.Context(), args, func(string) *App { return app })
				})
				mustExit(t, tc.want, exit, out+stderr)
				if (calls == 1) != (tc.want == constants.ExitOK) || calls > 1 || strings.Contains(out+stderr, text) {
					t.Fatalf("calls %d, output %q, stderr %q", calls, out, stderr)
				}
				if tc.held {
					report := decodeReport[errorReport](t, out, "error_report")
					if report.Reason != constants.RunReasonLockBusy {
						t.Fatalf("launch refusal reason = %q", report.Reason)
					}
				}
			})
		})
	}
}

func TestManagedHeadlessCodexPreservesDirectLaunchAndRefusesCopy(t *testing.T) {
	for _, tc := range []struct {
		name, launch string
		want         int
	}{
		{"would copy", accountCheckOn, constants.ExitUnsafeRefused},
		{"original", accountCheckOff, constants.ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t)
			f.add(t, conversationA, "a", f.folder, f.app.Now(), conflictUser(residentMain), residentMain)
			settings := f.app.Config.Tools[constants.ToolCodex]
			settings.HeadlessResume, settings.HeadlessPairs = "allowed", []string{"main>side"}
			f.app.Config.Tools[constants.ToolCodex] = settings
			child := []string{
				"exec", "resume", conversationA, "-c", `approval_policy="on-request"`, "-c", `approvals_reviewer="auto_review"`,
				"-c", `sandbox_mode="workspace-write"`, "-c", `sandbox_workspace_write.writable_roots=["/report"]`,
				"-m", "gpt-6", "-c", `model_reasoning_effort="high"`, "--json", "--", "--last",
			}
			saved := runner.ExecInteractive
			t.Cleanup(func() { runner.ExecInteractive = saved })
			calls := 0
			runner.ExecInteractive = func(_ context.Context, env []string, locks []*lock.Lock, name string, args ...string) error {
				calls++
				want := slices.Concat(sharedDatabases(t, f.app), []string{"--no-daemon"}, child)
				if name != "codex" || !slices.Contains(env, "KAE_ACCOUNT=codex/side") || !slices.Equal(args, want) {
					t.Fatalf("unexpected exec %s %q, want %q", name, args, want)
				}
				leaseFile := lock.Path(f.app.Paths.LocksDir(), "codex-terminal-thread-"+conversationA)
				if !slices.ContainsFunc(locks, func(held *lock.Lock) bool { return held.GuardFile().Name() == leaseFile }) {
					t.Fatal("conversation lease was not passed to the process replacement guard")
				}
				return nil
			}
			withRunWithEnv(t, func(_ context.Context, env []string, name string, args ...string) (string, string, int) {
				if name != "codex" || !slices.Equal(args, []string{"features", "list"}) {
					t.Fatalf("unexpected probe %s %q", name, args)
				}
				if strings.HasPrefix(codexHomeIn(env), f.real) || strings.Contains(codexHomeIn(env), ".shared-run") {
					return tc.launch + "\n", "", 0
				}
				return accountCheckOff + "\n", "", 0
			}, func() {
				withStdin(t, "", func() {
					args := append([]string{"--exec", "--headless", "codex", "side", "--", "codex"}, child...)
					exit, out, stderr := captureBoth(t, func() int {
						return cmdRun(t.Context(), args, func(string) *App { return f.app })
					})
					mustExit(t, tc.want, exit, out+stderr)
					if (calls == 1) != (tc.want == constants.ExitOK) || calls > 1 || f.app.resumedInCopy {
						t.Fatalf("calls %d, used copy %t", calls, f.app.resumedInCopy)
					}
				})
			})
		})
	}
}
