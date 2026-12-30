package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

func TestRunStrictResumeRejectsOtherLaunchOptions(t *testing.T) {
	for _, mode := range []string{"--switch-on-exit", "--headless"} {
		for _, extra := range []string{
			"--exec", "--force", "--no-prompt", "--yes", "--json", "--dry-run", "--connection-status",
			"-s", "-i", "--env", "--managed-login", "--pass-env TERM", "-- other", "--terminal-local", "--resume " + conversationA,
		} {
			t.Run(mode+" "+extra, func(t *testing.T) {
				args := append([]string{mode, "--resume", conversationA, "claude", "main"}, strings.Fields(extra)...)
				assertStrictUsage(t, args)
			})
		}
		assertStrictUsage(t, []string{mode, "claude", "main"})
	}
	assertStrictUsage(t, []string{"--switch-on-exit", "--resume", conversationA, "codex", "main"})
	assertStrictUsage(t, []string{"--headless", "--terminal-local", "--resume", conversationA, "codex", "main"})
	assertStrictUsage(t, []string{"--headless", "--switch-on-exit", "--resume", conversationA, "claude", "main"})
}

func assertStrictUsage(t *testing.T, args []string) {
	t.Helper()
	code, out, stderr := captureBoth(t, func() int {
		return cmdRun(t.Context(), args, func(string) *App {
			t.Fatalf("loaded config for invalid arguments %q", args)
			return nil
		})
	})
	mustExit(t, constants.ExitUsage, code, out+stderr)
}

func TestSwitchOnExitRequiresATerminalOutsideAnAgent(t *testing.T) {
	for _, key := range []string{"", "KAE_ACCOUNT", "KAE_CLAUDE_RUN_ACCOUNT", "ORCH_CHILD", "CODEX_THREAD_ID", "CLAUDECODE"} {
		t.Run("session-"+key, func(t *testing.T) {
			app := testApp(t, map[string]string{key: "fixture"})
			want := constants.ExitUnsafeRefused
			if key == "" {
				want = constants.ExitUnsupported
			}
			code, out, stderr := captureBoth(t, func() int {
				return cmdRun(t.Context(), []string{"--switch-on-exit", "--resume", conversationA, "claude", "main"}, func(string) *App { return app })
			})
			mustExit(t, want, code, out+stderr)
		})
	}
}

func TestSwitchAnswerNeedsOneCompleteLine(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"", ""},
		{"\n", ""},
		{"y", ""},
		{"yes\r\n", "yes"},
		{"side\n", "side"},
		{"side\ny\n", ""},
		{strings.Repeat("y", 5000) + "\n", ""},
	} {
		tty := &fakeTerminal{in: strings.NewReader(tc.input)}
		if got := switchAnswer(tty, "prompt"); got != tc.want || tty.out.String() != "prompt" {
			t.Errorf("answer %q, prompt %q, want %q", got, tty.out.String(), tc.want)
		}
	}
}

func TestStrictClaudeResumeDoesNotGuessOrAutoApprove(t *testing.T) {
	for _, owner := range []string{"none", "main", "alt"} {
		t.Run(owner, func(t *testing.T) {
			workspace, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir(workspace)
			app, realConfig := approveApp(t)
			path := claudeadapter.TranscriptPath(filepath.Join(app.Env.Home, ".claude"), claudeadapter.ProjectDirName(workspace), conversationA)
			writeFile(t, path, ownerTranscript(owner, conversationA))
			opts := commonOpts{RunResume: conversationA, RunNoPrompt: true, switchRecord: path}
			before := readFile(t, realConfig)
			err = app.checkResumeAccountChoice(t.Context(), opts, "alt", conversationA)
			if (err == nil) != (owner == "alt") || readFile(t, realConfig) != before {
				t.Fatalf("owner %q: %v", owner, err)
			}
		})
	}
}

func strictClaudeFixture(t *testing.T, approval bool) *App {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	configPath := filepath.Join(app.Env.Home, ".claude.json")
	for _, name := range []string{"main", "alt"} {
		writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), claudeOAuthPayload(name+"-token", time.Now().Add(time.Hour)))
		writeFile(t, configPath, fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":"you@example.com","organizationUuid":%q}}`, choiceParties[name][0], approveOrgA))
		mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, name), "")
	}
	key := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	shared := fmt.Sprintf(`{"hasCompletedOnboarding":true,"projects":{%q:{"hasTrustDialogAccepted":true}},"approvedAccountMoves":{%q:%t}}`, workspace, key, approval)
	writeFile(t, configPath, shared)
	writeFile(t, claudeadapter.TranscriptPath(filepath.Join(app.Env.Home, ".claude"), claudeadapter.ProjectDirName(workspace), conversationA), ownerTranscript("main", conversationA))
	return app
}

func TestSwitchOnExitConfirmsOnceAndPreservesChildStatus(t *testing.T) {
	for _, tc := range []struct {
		name, answers         string
		first, want, launches int
	}{
		{"source failed", "alt\nyes\n", 19, 19, 1},
		{"finish", "\n", 0, 0, 1},
		{"invalid", "../alt\nyes\n", 0, constants.ExitUsage, 1},
		{"same account", "main\nyes\n", 0, constants.ExitUsage, 1},
		{"decline", "alt\nn\n", 0, 0, 1},
		{"incomplete confirmation", "alt\ny", 0, 0, 1},
		{"accepted", "alt\nyes\nmain\nyes\n", 0, 23, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := strictClaudeFixture(t, true)
			tty := &fakeTerminal{in: iotest.OneByteReader(strings.NewReader(tc.answers))}
			app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
			app.terminalIOForTest = tty
			launches := 0
			withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
				if name != "claude" || !slices.Equal(args, []string{"--resume", conversationA}) {
					t.Fatalf("unexpected launch %s %q", name, args)
				}
				launches++
				if launches == 1 && slices.Contains(env, "KAE_ACCOUNT=claude/main") {
					return tc.first, nil
				}
				if launches == 2 && slices.Contains(env, "KAE_ACCOUNT=claude/alt") {
					return 23, nil
				}
				t.Fatal("unexpected account or extra launch")
				return 1, nil
			})
			code, out, stderr := captureBoth(t, func() int {
				return cmdRun(t.Context(), []string{"--switch-on-exit", "--resume", conversationA, "claude", "main"}, func(string) *App { return app })
			})
			mustExit(t, tc.want, code, out+stderr)
			prompts := tty.out.String()
			if launches != tc.launches || (tc.first != 0) != (prompts == "") {
				t.Fatalf("launched %d times, prompts %q", launches, prompts)
			}
			if strings.HasPrefix(tc.answers, "alt\n") && tc.first == 0 && !strings.Contains(prompts, "history of session "+conversationA+" from claude/main with claude/alt") {
				t.Fatalf("missing history confirmation: %q", prompts)
			}
		})
	}
}

func TestStrictClaudeManagedOwnerUnknown(t *testing.T) {
	app, capture, _ := selectedClaudeDeadlineFixture(t)
	app.claudeRenewal = nil
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("unverified launch")
		return 1, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(t.Context(), app, commonOpts{Format: formatText, switchRecord: "strict"}, runModeDefault, capture.Tool, capture.Name, nil)
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if !strings.Contains(stderr, "original shared conversation") {
		t.Fatalf("unexpected refusal %q", stderr)
	}
}

func grantHeadless(t *testing.T, app *App, tool, target string) {
	t.Helper()
	writeConfigFile(t, app, fmt.Sprintf("[security]\nsecret_backend = \"file\"\n[tools.%s]\nheadless_resume = \"allowed\"\nheadless_pairs = [\"main>%s\"]\n", tool, target))
}

func TestHeadlessClaudeRechecksConfig(t *testing.T) {
	app := strictClaudeFixture(t, true)
	grantHeadless(t, app, constants.ToolClaude, "alt")
	path, err := app.sharedResumePath(constants.ToolClaude, "alt", conversationA)
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string) error {
		return app.authorizeHeadless(t.Context(), constants.ToolClaude, name, conversationA, path)
	}
	if err := check("alt"); err != nil {
		t.Fatal(err)
	}
	grant := readFile(t, app.ConfigPath)
	for _, tc := range []struct{ name, target, content string }{
		{"revoked", "alt", "[security]\nsecret_backend = \"file\"\n"},
		{"changed backend", "alt", strings.Replace(grant, "\"file\"", "\"auto\"", 1)},
		{"invalid", "main", "[invalid"},
		{"missing", "main", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.content == "" {
				if err := os.Remove(app.ConfigPath); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, app.ConfigPath, tc.content)
			}
			if err := check(tc.target); err == nil {
				t.Fatal("stale grant accepted")
			}
		})
	}
}

func TestHeadlessClaudeGrantUsesFirstOwner(t *testing.T) {
	app := strictClaudeFixture(t, true)
	path, err := app.sharedResumePath(constants.ToolClaude, "main", conversationA)
	if err != nil {
		t.Fatal(err)
	}
	for _, first := range []string{ownerTranscript("main", conversationA), ownerTranscript("alt", conversationB)} {
		writeFile(t, path, first+ownerTranscript("alt", conversationA))
		if err := app.authorizeHeadless(t.Context(), constants.ToolClaude, "alt", conversationA, path); err == nil {
			t.Fatal("a later owner or different session granted access")
		}
	}
}

func TestRunHeadlessClaudeRequiresBothApprovals(t *testing.T) {
	for _, tc := range []struct {
		name           string
		pair, approval bool
		want           int
	}{
		{"missing pair", false, true, constants.ExitUnsafeRefused},
		{"missing approval", true, false, constants.ExitUnsafeRefused},
		{"authorized", true, true, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := strictClaudeFixture(t, tc.approval)
			configPath := filepath.Join(app.Env.Home, ".claude.json")
			shared := readFile(t, configPath)
			if tc.pair {
				grantHeadless(t, app, constants.ToolClaude, "alt")
			}
			launched := false
			withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
				if launched || name != "claude" || !slices.Equal(args, []string{"--print", "--resume", conversationA}) || !slices.Contains(env, "KAE_ACCOUNT=claude/alt") {
					t.Fatalf("unexpected child %s %q", name, args)
				}
				launched = true
				return 23, nil
			})
			withStdin(t, "new instruction\n", func() {
				code, out, stderr := captureBoth(t, func() int {
					return cmdRun(t.Context(), []string{"--headless", "--resume", conversationA, "claude", "alt"}, func(string) *App { return app })
				})
				mustExit(t, tc.want, code, out+stderr)
				if launched != (tc.want == 23) || readFile(t, configPath) != shared {
					t.Fatalf("launched %t or changed shared approval", launched)
				}
			})
		})
	}
}

func TestRunHeadlessCodexOriginalOnly(t *testing.T) {
	for _, tc := range []struct {
		name, preview, launch string
		allowed, revoke       bool
		want                  int
	}{
		{"pair not allowed", accountCheckOff, accountCheckOff, false, false, constants.ExitUnsafeRefused},
		{"preview would copy", accountCheckOn, accountCheckOff, true, false, constants.ExitUnsafeRefused},
		{"launch would copy", accountCheckOff, accountCheckOn, true, false, constants.ExitUnsafeRefused},
		{"revoked during preparation", accountCheckOff, accountCheckOff, true, true, constants.ExitUnsafeRefused},
		{"original", accountCheckOff, accountCheckOff, true, false, 37},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t)
			f.add(t, conversationA, "a", f.folder, f.app.Now(), conflictUser(residentMain), residentMain)
			if tc.allowed {
				grantHeadless(t, f.app, constants.ToolCodex, "side")
			}
			const prompt = "a private prompt\n"
			var launched bool
			withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
				want := slices.Concat(sharedDatabases(t, f.app), []string{"--no-daemon", "exec", "resume", conversationA, "-"})
				data, err := io.ReadAll(os.Stdin)
				if launched || name != "codex" || !slices.Equal(args, want) || !slices.Contains(env, "KAE_ACCOUNT=codex/side") ||
					err != nil || string(data) != prompt {
					t.Fatalf("unexpected child %s %q or stdin: %v", name, args, err)
				}
				launched = true
				return 37, nil
			})
			withRunWithEnv(t, func(_ context.Context, env []string, name string, args ...string) (string, string, int) {
				if name != "codex" || !slices.Equal(args, []string{"features", "list"}) {
					t.Fatalf("unexpected probe %s %q", name, args)
				}
				if strings.HasPrefix(codexHomeIn(env), f.real) || strings.Contains(codexHomeIn(env), ".shared-run") {
					if tc.revoke {
						writeFile(t, f.app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
					}
					return tc.launch + "\n", "", 0
				}
				return tc.preview + "\n", "", 0
			}, func() {
				withStdin(t, prompt, func() {
					code, out, stderr := captureBoth(t, func() int {
						return cmdRun(t.Context(), []string{"--headless", "--resume", conversationA, "codex", "side"}, func(string) *App { return f.app })
					})
					mustExit(t, tc.want, code, out+stderr)
					if launched != (tc.want == 37) || f.app.resumedInCopy || strings.Contains(out+stderr, prompt) {
						t.Fatalf("launched %t, copy %t", launched, f.app.resumedInCopy)
					}
				})
			})
		})
	}
}

func TestCodexSwitchRequiresNoControllerInEitherHome(t *testing.T) {
	app := testApp(t, nil)
	observe := observeCodexConnections
	t.Cleanup(func() { observeCodexConnections = observe })
	for _, scope := range []runner.CodexConnectionScope{app.codexConnectionScope("main"), app.codexRunCopyScope("main")} {
		controller := true
		observeCodexConnections = func(got runner.CodexConnectionScope, _ int) ([]runner.CodexConnection, error) {
			if got.Home == scope.Home {
				return []runner.CodexConnection{{ThreadID: conversationA, Controller: controller}}, nil
			}
			return nil, nil
		}
		if app.codexThreadFree(t.Context(), "main", conversationA) {
			t.Error("thread with a controller reported free")
		}
		controller = false
		if !app.codexThreadFree(t.Context(), "main", conversationA) {
			t.Error("unloaded thread reported busy")
		}
	}
}
