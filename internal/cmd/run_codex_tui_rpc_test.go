package cmd

import (
	"context"
	"encoding/json"
	"fmt"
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
			env:  []string{"HC_TERMINAL_ID", "ORCH_PARENT", "ORCH_CHILD"},
		},
		{args: []string{"codex"}, env: []string{"ORCH_CHILD"}},
		{
			args: []string{"codex", "--approve-for-me", "--add-dir=/reports/main", "--", "initial text"},
			env:  []string{"ORCH_CHILD"}, terminalLocal: true, want: true,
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
	ordinary := codexTUIEnvKey(socket, binary, false)
	terminal := codexTUIEnvKey(socket, binary, true)
	if ordinary == terminal {
		t.Fatal("different launch modes reused the same account server key")
	}
	for _, key := range keys {
		t.Setenv(key, "other")
	}
	if codexTUIEnvKey(socket, binary, false) == ordinary {
		t.Fatal("ordinary mode ignored a changed app-server environment")
	}
	if codexTUIEnvKey(socket, binary, true) != terminal {
		t.Fatal("terminal-local mode included the separate executor environment")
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
