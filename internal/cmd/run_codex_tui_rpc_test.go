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

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestCodexTUISelectsOnlySupportedInteractiveLaunches(t *testing.T) {
	for _, tc := range []struct {
		args          []string
		terminalLocal bool
		want          bool
	}{
		{args: []string{"codex"}, want: true},
		{args: []string{"codex", "--approve-for-me", "--add-dir=/reports/main", "-c", `model_reasoning_effort="high"`, "--", "initial text"}},
		{args: []string{"codex", "--approve-for-me", "--add-dir=/reports/main", "--", "initial text"}, terminalLocal: true, want: true},
		{args: []string{"codex", "--no-daemon"}, terminalLocal: true},
		{
			args:          []string{"codex", "--no-daemon", "--approve-for-me", "--add-dir=/reports/main", "--", "initial text"},
			terminalLocal: true,
		},
		{args: []string{"codex", "resume", "12345678-1234-1234-1234-123456789abc"}, terminalLocal: true, want: true},
		{args: []string{"codex", "resume", "--last"}, terminalLocal: true},
		{args: []string{"codex", "--", "--no-daemon"}, want: true},
		{args: []string{"codex", "exec", "--", "initial text"}},
		{args: []string{"codex", "resume", "session-id"}},
		{args: []string{"codex", "--no-daemon"}},
		{args: []string{"codex", "--add-dir", "/reports/main"}},
		{args: []string{"codex", "-c", "approval_policy=never"}},
		{args: []string{"codex", "--model"}},
	} {
		launch, got := parseCodexTUILaunch(tc.args, tc.terminalLocal)
		if got != tc.want {
			t.Errorf("%q should share the server: %t, got %t", tc.args, tc.want, got)
		}
		if got && launch.terminal != tc.terminalLocal {
			t.Errorf("%q selected incorrect terminal route", tc.args)
		}
	}
}

func TestCodexTerminalPolicySelection(t *testing.T) {
	const supported = "0.172.0"
	const old = "0.171.0"
	for _, tc := range []struct {
		name, mode, version, app, arg   string
		hasTTY, explicit, override      bool
		passEnv, configEnv, expectedEnv []string
		want, reason                    string
	}{
		{name: "default auto without app", version: supported, hasTTY: true, want: "terminal-local"},
		{name: "auto without TTY in an app", mode: "auto", app: "fixture", want: "direct"},
		{name: "auto with old Codex", mode: "auto", version: old, hasTTY: true, want: "shared"},
		{name: "auto with private executor override", hasTTY: true, override: true, want: "shared"},
		{name: "auto with headless subcommand", mode: "auto", arg: "exec", hasTTY: true, want: "direct"},
		{name: "always with supported Codex", mode: "always", version: supported, hasTTY: true, want: "terminal-local"},
		{name: "always with old Codex", mode: "always", version: old, hasTTY: true, reason: "codex_version_too_old"},
		{name: "always with private executor override", mode: "always", hasTTY: true, override: true, reason: "unsupported_option"},
		{name: "always preserves pipe", mode: "always", want: "direct"},
		{name: "always preserves explicit direct argument", mode: "always", arg: "--no-daemon", hasTTY: true, want: "direct"},
		{name: "never despite app", mode: "never", app: "fixture", hasTTY: true, want: "shared"},
		{name: "explicit overrides never", mode: "never", version: supported, hasTTY: true, explicit: true, want: "terminal-local"},
		{name: "pass env conflicts with never", mode: "never", hasTTY: true, passEnv: []string{"TASK_CONTEXT"}, reason: "unsupported_option"},
		{name: "pass env requires TTY", mode: "auto", passEnv: []string{"TASK_CONTEXT"}, reason: "terminal_required"},
		{name: "configured context preserves pipe", mode: "auto", configEnv: []string{"APP_TAB_ID"}, want: "direct"},
		{
			name: "configured context alone reaches executor", mode: "auto", version: supported, hasTTY: true,
			configEnv: []string{"APP_TAB_ID"}, expectedEnv: []string{"APP_TAB_ID"}, want: "terminal-local",
		},
		{
			name: "configured and explicit context combine", mode: "auto", version: supported, hasTTY: true,
			passEnv: []string{"TASK_CONTEXT", "APP_TAB_ID"}, configEnv: []string{"APP_TAB_ID", "TASK_PARENT"},
			expectedEnv: []string{"APP_TAB_ID", "TASK_CONTEXT", "TASK_PARENT"}, want: "terminal-local",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HC_TERMINAL_ID", tc.app)
			child := []string{"codex"}
			if tc.arg != "" {
				child = append(child, tc.arg)
			}
			opts := commonOpts{RunTerminalLocal: tc.explicit, RunPassEnv: tc.passEnv}
			settings := config.Tool{TerminalLocal: tc.mode, TerminalLocalEnv: tc.configEnv}
			expectedEnv := tc.expectedEnv
			probed := false
			withRunWithEnv(t, func(_ context.Context, env []string, binary string, args ...string) (string, string, int) {
				probed = true
				if tc.version == "" || binary != "codex" || !slices.Equal(args, []string{"--version"}) || !slices.Equal(env, runner.Environ(expectedEnv...)) {
					t.Fatalf("unexpected version probe: %s %q, env %q", binary, args, env)
				}
				return "codex-cli " + tc.version, "", 0
			}, func() {
				launch, shared, err := selectCodexTUILaunch(t.Context(), child, tc.hasTTY, tc.override, settings, opts)
				if tc.reason != "" {
					var cmdErr *cmdError
					if !errors.As(err, &cmdErr) || cmdErr.reason != tc.reason {
						t.Fatalf("reason = %v, want %q", err, tc.reason)
					}
					return
				}
				route := "direct"
				if shared {
					route = codexTUIRoute(launch.terminal)
				}
				if err != nil || route != tc.want || !slices.Equal(launch.passEnv, expectedEnv) {
					t.Fatalf("route %q, pass env %q, error %v", route, launch.passEnv, err)
				}
			})
			if probed != (tc.version != "") {
				t.Fatalf("version probed = %t, want %t", probed, tc.version != "")
			}
		})
	}
}

func TestCodexTerminalLocalShortcutSelectsVerifiedResume(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	input := strings.ToUpper(id)
	opts := commonOpts{RunTerminalLocal: true}
	child, err := runResumeChild(runFlagValues{resume: &input, terminalLocal: true}, runModeDefault, "codex", "side", nil)
	if err != nil {
		t.Fatal(err)
	}
	withRunWithEnv(t, func(_ context.Context, _ []string, binary string, args ...string) (string, string, int) {
		if binary != "codex" || !slices.Equal(args, []string{"--version"}) {
			t.Fatalf("unexpected version probe: %s %q", binary, args)
		}
		return "codex-cli 0.172.0", "", 0
	}, func() {
		launch, shared, err := selectCodexTUILaunch(t.Context(), child, true, false, config.Tool{}, opts)
		if err != nil || !shared || !launch.terminal || launch.resumeID != id {
			t.Fatalf("terminal-local resume selection = %+v, shared %t, err %v", launch, shared, err)
		}
	})
}

func TestCodexTUIOnlyTerminalLocalModeIgnoresSeparateExecutorEnvironment(t *testing.T) {
	const socket = "/tmp/fixture/app.sock"
	const binary = "codex"
	keys := []string{
		"HERDR_PANE_ID", "ORCA_TERMINAL_HANDLE", constants.CodexExecutorURLEnv,
		"STARSHIP_SESSION_KEY", "__MISE_SESSION", "__MISE_DIFF", "ZDOTDIR", "MISE_SHELL", "XDG_CACHE_HOME",
	}
	for _, key := range keys {
		t.Setenv(key, "first")
	}
	ordinary := codexTUIEnvKey(socket, binary)
	terminal := codexTUITerminalManifest(socket, binary, nil)
	if ordinary == codexTUIHash(terminal) {
		t.Fatal("different launch modes reused the same account server key")
	}
	for _, key := range keys {
		t.Setenv(key, "other")
	}
	if codexTUIEnvKey(socket, binary) == ordinary {
		t.Fatal("ordinary mode ignored a changed app-server environment")
	}
	if codexTUITerminalManifest(socket, binary, nil) != terminal {
		t.Fatal("terminal-local mode included the separate executor environment")
	}
}

func TestCodexTUIPassEnvStaysInItsOwnExecutor(t *testing.T) {
	const socket = "/tmp/fixture/app.sock"
	const selected = "TASK_CONTEXT"
	const empty = "TASK_REPORT_ROOT"
	const unset = "TASK_STATE_ROOT"
	const inherited = "KAE_FIXTURE_UNSELECTED"
	passEnv := []string{selected, empty, unset}
	t.Setenv(selected, "first-terminal")
	t.Setenv(empty, "")
	t.Setenv(unset, "")
	if err := os.Unsetenv(unset); err != nil {
		t.Fatal(err)
	}
	t.Setenv(inherited, "normal ambient value")
	t.Setenv(constants.CodexExecutorURLEnv, "ambient")

	first := codexTUITerminalManifest(socket, "codex", nil)
	firstClient, firstExecutor := codexTUITerminalEnvs(t.Context(), nil, passEnv)
	server := codexTUIServerEnv(nil, true, passEnv)
	for _, name := range []string{selected, empty} {
		if !slices.Contains(server, name) || !slices.Contains(firstClient, name) {
			t.Fatalf("%s must be removed from the shared server and terminal client", name)
		}
	}
	for _, entry := range server {
		if strings.Contains(entry, "first-terminal") || entry == inherited+"=normal ambient value" {
			t.Fatal("the server overlay contains an ambient task value")
		}
	}
	if !slices.Contains(server, constants.CodexExecutorURLEnv+"=none") || !slices.Contains(firstExecutor, empty+"=") || !slices.Contains(firstExecutor, unset) || slices.Contains(firstExecutor, unset+"=") {
		t.Fatal("executor selection, empty value, or absent value changed")
	}

	t.Setenv(selected, "second-terminal")
	_, secondExecutor := codexTUITerminalEnvs(t.Context(), nil, passEnv)
	if !slices.Contains(firstExecutor, selected+"=first-terminal") || !slices.Contains(secondExecutor, selected+"=second-terminal") || slices.Contains(secondExecutor, selected+"=first-terminal") {
		t.Fatal("terminal executors did not get independent values")
	}
	if codexTUITerminalManifest(socket, "codex", nil) != first {
		t.Fatal("executor values prevented shared app-server reuse")
	}
	if !slices.Contains(server, inherited) || slices.Contains(firstExecutor, inherited) {
		t.Fatal("unselected context must stay in the terminal and be unset in the shared server")
	}
	if server := codexTUIServerEnv(nil, true, nil); !slices.Contains(server, selected) {
		t.Fatal("the server inherited a task variable that another terminal could select")
	}
}

func TestCodexTUIAttachChecksWorkingDirectoryBeforeNaming(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const prompt = "explicit initial prompt"
	for _, allowed := range []bool{true, false} {
		t.Run(fmt.Sprintf("allowed=%t", allowed), func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			env := map[string]string{"OPENAI_API_KEY": "fictional-secret"}
			launch, ok := parseCodexTUILaunch([]string{
				"codex", "--no-alt-screen", "-m", "fixture", "-c", "model_reasoning_effort=high", "--", prompt,
			}, false)
			if !ok {
				t.Fatal("interactive launch not selected")
			}
			socket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
				if err := peer.Upgrade(); err != nil {
					return err
				}
				steps := []string{"initialize", "initialized", "thread/start"}
				if allowed {
					steps = append(steps, "thread/name/set")
				}
				for _, method := range steps {
					frame, err := peer.ReadFrame()
					if err != nil {
						return err
					}
					var req struct {
						ID     int             `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if err := json.Unmarshal(frame.Payload, &req); err != nil || method != req.Method {
						return fmt.Errorf("expected method %s, got %s (%v)", method, req.Method, err)
					}
					if strings.Contains(string(req.Params), prompt) || strings.Contains(string(req.Params), env["OPENAI_API_KEY"]) {
						return fmt.Errorf("unexpected input in %s", method)
					}
					result := map[string]any{}
					switch method {
					case "initialized":
						continue
					case "thread/start":
						var params struct {
							Model  string `json:"model"`
							Config struct {
								Effort string `json:"model_reasoning_effort"`
							} `json:"config"`
						}
						if err := json.Unmarshal(req.Params, &params); err != nil || params.Model != "fixture" ||
							params.Config.Effort != "high" {
							return fmt.Errorf("unexpected thread options: %s", req.Params)
						}
						cwd := root
						if !allowed {
							cwd = filepath.Dir(root)
						}
						result["thread"] = map[string]string{"id": thread, "cwd": cwd}
					}
					reply, err := json.Marshal(map[string]any{"id": req.ID, "result": result})
					if err != nil {
						return err
					}
					if _, err := peer.Conn.Write(wsrpctest.RawFrame(true, wsrpctest.OpText, reply)); err != nil {
						return err
					}
				}
				if !allowed {
					_, err := peer.ReadFrame()
					if err == nil {
						return fmt.Errorf("an invalid working directory should stop before naming the thread")
					}
				}
				return nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			args, generation, err := launch.attach(ctx, socket, root)
			if allowed {
				want := []string{"codex", "--remote", "unix://" + socket, "--no-alt-screen", "resume", thread, "--", prompt}
				if err != nil || !slices.Equal(args, want) {
					t.Errorf("attach = %v, %v", args, err)
				}
				if want := runner.CodexAppServerGeneration(socket, os.Getpid()); generation == "" || generation != want {
					t.Error("shared launch did not capture the initialized peer")
				}
			} else if err == nil || !strings.Contains(err.Error(), "working directory") || generation != "" {
				t.Errorf("expected a working directory refusal, got %v", err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHerdrCodexChildDisablesDaemonBeforePrompt(t *testing.T) {
	for _, tc := range []struct {
		child []string
		want  []string
	}{
		{[]string{"codex"}, []string{"codex", "--no-daemon"}},
		{[]string{"codex", "--", "--no-daemon"}, []string{"codex", "--no-daemon", "--", "--no-daemon"}},
		{[]string{"codex", "--no-daemon", "--approve-for-me"}, []string{"codex", "--no-daemon", "--approve-for-me"}},
		{[]string{"env", "codex"}, []string{"env", "codex"}},
	} {
		if got := codexChildWithoutDaemon(tc.child); !slices.Equal(got, tc.want) {
			t.Errorf("terminal argv %q = %q, want %q", tc.child, got, tc.want)
		}
	}
}
