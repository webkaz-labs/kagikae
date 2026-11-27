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

	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestCodexTUISelectsOnlySupportedInteractiveLaunches(t *testing.T) {
	for _, tc := range []struct {
		args          []string
		env           []string
		terminalLocal bool
		want          bool
	}{
		{args: []string{"codex"}, want: true},
		{args: []string{"codex", "--approve-for-me", "--add-dir=/reports/main", "-c", `model_reasoning_effort="high"`, "--", "initial text"}},
		{args: []string{"codex"}, env: []string{"HC_TERMINAL_ID"}, want: true},
		{args: []string{"codex", "--approve-for-me", "--add-dir=/reports/main", "--", "initial text"}, env: []string{"HC_TERMINAL_ID"}, want: true},
		{args: []string{"codex", "--no-daemon"}, env: []string{"HC_TERMINAL_ID"}},
		{
			args: []string{"codex", "--no-daemon", "--approve-for-me", "--add-dir=/reports/main", "--", "initial text"},
			env:  []string{"HC_TERMINAL_ID", "TASK_PARENT", "TASK_CONTEXT"},
		},
		{args: []string{"codex"}, env: []string{"TASK_CONTEXT"}, want: true},
		{
			args: []string{"codex", "--approve-for-me", "--add-dir=/reports/main", "--", "initial text"},
			env:  []string{"TASK_CONTEXT"}, terminalLocal: true, want: true,
		},
		{args: []string{"codex", "--no-daemon"}, terminalLocal: true},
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
		launch, got := parseCodexTUILaunch(tc.args, tc.terminalLocal, func(key string) string {
			if slices.Contains(tc.env, key) {
				return "fixture"
			}
			return ""
		})
		if got != tc.want {
			t.Errorf("%q should share the server: %t, got %t", tc.args, tc.want, got)
		}
		if got && launch.terminal != (tc.terminalLocal || slices.Contains(tc.env, "HC_TERMINAL_ID")) {
			t.Errorf("%q selected incorrect terminal route", tc.args)
		}
	}
}

func TestCodexTUIOnlyTerminalLocalModeIgnoresSeparateExecutorEnvironment(t *testing.T) {
	const socket = "/tmp/fixture/app.sock"
	const binary = "codex"
	keys := []string{"HERDR_PANE_ID", "ORCA_TERMINAL_HANDLE", codexExecutorURLEnv}
	for _, key := range keys {
		t.Setenv(key, "first")
	}
	ordinary := codexTUIEnvKey(socket, binary, false, nil)
	terminal := codexTUIEnvKey(socket, binary, true, nil)
	if ordinary == terminal {
		t.Fatal("different launch modes reused the same account server key")
	}
	for _, key := range keys {
		t.Setenv(key, "other")
	}
	if codexTUIEnvKey(socket, binary, false, nil) == ordinary {
		t.Fatal("ordinary mode ignored a changed app-server environment")
	}
	if codexTUIEnvKey(socket, binary, true, nil) != terminal {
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
	t.Setenv(codexExecutorURLEnv, "ambient")

	first := codexTUIEnvKey(socket, "codex", true, passEnv)
	firstClient, firstExecutor := codexTUITerminalEnvs(nil, passEnv)
	server := codexTUIServerEnv(nil, true, passEnv)
	for _, name := range []string{selected, empty} {
		if !slices.Contains(server, name) || !slices.Contains(firstClient, name) {
			t.Fatalf("%s must be removed from the shared server and terminal client", name)
		}
	}
	for _, entry := range server {
		if strings.Contains(entry, "first-terminal") || entry == inherited {
			t.Fatal("shared server environment leaked a selected value or removed an unrelated variable")
		}
	}
	if !slices.Contains(server, codexExecutorURLEnv+"=none") || !slices.Contains(firstExecutor, empty+"=") || !slices.Contains(firstExecutor, unset) || slices.Contains(firstExecutor, unset+"=") {
		t.Fatal("executor selection, empty value, or absent value changed")
	}

	t.Setenv(selected, "second-terminal")
	_, secondExecutor := codexTUITerminalEnvs(nil, passEnv)
	if !slices.Contains(firstExecutor, selected+"=first-terminal") || !slices.Contains(secondExecutor, selected+"=second-terminal") || slices.Contains(secondExecutor, selected+"=first-terminal") {
		t.Fatal("terminal executors did not get independent values")
	}
	if codexTUIEnvKey(socket, "codex", true, passEnv) != first {
		t.Fatal("selected executor values prevented safe app-server reuse")
	}
	if codexTUIEnvKey(socket, "codex", true, []string{selected, empty}) != first {
		t.Fatal("a different list with equivalent app-server environment prevented reuse")
	}
	if codexTUIEnvKey(socket, "codex", true, []string{empty, unset}) == first {
		t.Fatal("selected shell variable could have leaked from another app-server launch")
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
			}, false,
				func(key string) string { return env[key] })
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
			args, err := launch.attach(ctx, socket, root)
			if allowed {
				want := []string{"codex", "--remote", "unix://" + socket, "--no-alt-screen", "resume", thread, "--", prompt}
				if err != nil || !slices.Equal(args, want) {
					t.Errorf("attach = %v, %v", args, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "working directory") {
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
