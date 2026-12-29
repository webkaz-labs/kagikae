package runner

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCodexThreadMustBeUnloadedAndMatchSelectedID(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{"thread":{"id":"` + id + `","status":{"type":"notLoaded"}}}`, true},
		{`{"thread":{"id":"` + id + `","status":{"type":"idle"}}}`, false},
		{`{"thread":{"id":"12345678-1234-1234-1234-123456789abd","status":{"type":"notLoaded"}}}`, false},
		{`{"thread":{"id":"` + id + `","status":"notLoaded"}}`, false},
		{`{"thread":{"id":"` + id + `"}}`, false},
	} {
		selection, err := decodeCodexSelection(json.RawMessage(tc.raw), id)
		if got := err == nil && selection.Status.Type == "notLoaded"; got != tc.want {
			t.Errorf("unloaded classification of %s = %t, want %t", tc.raw, got, tc.want)
		}
	}
}

func TestCodexTerminalPolicyKeepsExecutorAndPermissionsOnEveryTurn(t *testing.T) {
	config := CodexTerminalConfig{
		LockDir: t.TempDir(), Directory: "/work", AutoReview: true, WritableRoots: []string{"/reports/main"}, Model: "fixture", Effort: "high",
	}
	p := newCodexTerminalPolicy(config, "terminal-main", nil)
	t.Cleanup(p.release)
	start, denied, err := p.request([]byte(`{"id":1,"method":"thread/start","params":{"cwd":"/elsewhere","permissions":"unrestricted"}}`))
	if err != nil || denied != nil {
		t.Fatalf("start rejected: %s %v", denied, err)
	}
	var starting struct {
		Params struct {
			Cwd         string `json:"cwd"`
			Sandbox     string `json:"sandbox"`
			Permissions string `json:"permissions"`
			Config      struct {
				Effort string `json:"model_reasoning_effort"`
				Write  struct {
					ExcludeTmp bool `json:"exclude_slash_tmp"`
				} `json:"sandbox_workspace_write"`
			} `json:"config"`
		} `json:"params"`
	}
	if err := json.Unmarshal(start, &starting); err != nil || starting.Params.Cwd != config.Directory ||
		starting.Params.Sandbox != "workspace-write" || starting.Params.Permissions != "" ||
		starting.Params.Config.Effort != "high" || !starting.Params.Config.Write.ExcludeTmp {
		t.Fatalf("incorrect thread options: %s %v", start, err)
	}
	if _, err := p.observe([]byte(`{"id":1,"result":{"thread":{"id":"12345678-1234-1234-1234-123456789abc"}}}`)); err != nil {
		t.Fatal(err)
	}
	for _, vector := range []struct {
		wire string
		want bool
	}{
		{`{"method":"remoteControl/status/changed","params":{"status":"disabled"}}`, true},
		{`{"method":"thread/started","params":{"thread":{"id":"other-thread"}}}`, false},
		{`{"method":"turn/completed","params":{"threadId":"other-thread"}}`, false},
		{`{"method":"turn/completed","params":{"threadId":"12345678-1234-1234-1234-123456789abc"}}`, true},
	} {
		if got, err := p.observe([]byte(vector.wire)); err != nil || got != vector.want {
			t.Errorf("forward %s = %t, %v; want %t", vector.wire, got, err, vector.want)
		}
	}
	for _, vector := range []string{
		`{"id":2,"method":"turn/start","params":{"threadId":"other-thread"}}`,
		`{"id":3,"method":"thread/settings/update","params":{"threadId":"12345678-1234-1234-1234-123456789abc"}}`,
		`{"id":4,"method":"command/exec","params":{"command":["pwd"]}}`,
		`{"id":6,"method":"fs/readFile","params":{"path":"/outside/auth.json"}}`,
		`{"id":7,"method":"thread/list","params":{}}`,
		`{"id":9,"method":"accountSession/switch","params":{"sessionId":"fixture-login","accountId":"fixture-workspace"}}`,
	} {
		if forward, denied, err := p.request([]byte(vector)); err != nil || forward != nil || denied == nil {
			t.Fatalf("outside terminal scope: forward=%s denied=%s err=%v", forward, denied, err)
		}
	}
	if forward, denied, err := p.request([]byte(`{"id":8,"method":"account/login/start","params":{"type":"chatgpt"}}`)); err != nil || forward != nil ||
		!bytes.Contains(denied, []byte("kae relogin codex")) {
		t.Fatalf("managed login request did not receive recovery instructions: %s, %s, %v", forward, denied, err)
	}
	turn, denied, err := p.request([]byte(`{"id":5,"method":"turn/start","params":{"threadId":"12345678-1234-1234-1234-123456789abc","cwd":"/elsewhere","permissions":"unrestricted","environments":[],"collaborationMode":{"mode":"plan","settings":{"model":"previous","reasoning_effort":"low"}}}}`))
	if err != nil || denied != nil {
		t.Fatalf("owned turn rejected: %s %v", denied, err)
	}
	var running struct {
		Params struct {
			Cwd               string `json:"cwd"`
			Model             string `json:"model"`
			Effort            string `json:"effort"`
			Permissions       string `json:"permissions"`
			CollaborationMode struct {
				Mode     string `json:"mode"`
				Settings struct {
					Model  string `json:"model"`
					Effort string `json:"reasoning_effort"`
				} `json:"settings"`
			} `json:"collaborationMode"`
			Environments []struct {
				ID string `json:"environmentId"`
			} `json:"environments"`
			Sandbox struct {
				WritableRoots []string `json:"writableRoots"`
				ExcludeTmp    bool     `json:"excludeSlashTmp"`
			} `json:"sandboxPolicy"`
		} `json:"params"`
	}
	if err := json.Unmarshal(turn, &running); err != nil || running.Params.Cwd != config.Directory ||
		running.Params.Model != config.Model || running.Params.Effort != config.Effort ||
		running.Params.CollaborationMode.Mode != "plan" ||
		running.Params.CollaborationMode.Settings.Model != config.Model ||
		running.Params.CollaborationMode.Settings.Effort != config.Effort ||
		running.Params.Permissions != "" || len(running.Params.Environments) != 1 ||
		running.Params.Environments[0].ID != "terminal-main" || !running.Params.Sandbox.ExcludeTmp ||
		!slices.Equal(running.Params.Sandbox.WritableRoots, config.WritableRoots) {
		t.Fatalf("incorrect turn options: %s %v", turn, err)
	}
}

func TestCodexTerminalPolicySharesThreadForViewingUntilControllerCloses(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	const resume = `{"id":1,"method":"thread/resume","params":{"threadId":"` + id + `","path":"/unexpected","history":[]}}`
	const turn = `{"id":2,"method":"turn/start","params":{"threadId":"` + id + `"}}`
	const globalWrite = `{"id":3,"method":"skills/config/write","params":{"path":"/work/SKILL.md","enabled":false}}`
	const interrupt = `{"id":4,"method":"turn/interrupt","params":{"threadId":"` + id + `","turnId":"previous-turn"}}`
	config := CodexTerminalConfig{LockDir: t.TempDir(), ResumeID: id, Directory: "/work", AutoReview: true}

	open := func(p *codexTerminalPolicy, status string) map[string]any {
		t.Helper()
		wire, denied, err := p.request([]byte(resume))
		if err != nil || denied != nil {
			t.Fatalf("could not open thread: %s %v", denied, err)
		}
		var msg codexTerminalMessage
		if err := json.Unmarshal(wire, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Params["path"] != nil || msg.Params["history"] != nil {
			t.Fatalf("unexpected resume input: %s", wire)
		}
		result := `{"id":1,"result":{"thread":{"id":"` + id + `","status":{"type":"` + status + `"}}}}`
		if forwarded, err := p.observe([]byte(result)); err != nil || !forwarded {
			t.Fatalf("could not receive thread: %t %v", forwarded, err)
		}
		return msg.Params
	}

	notLoaded := func(threadID string) bool { return threadID == id }
	controller := newCodexTerminalPolicy(config, "terminal-main", notLoaded)
	t.Cleanup(controller.release)
	if params := open(controller, "idle"); params["cwd"] != config.Directory || params["environments"] != nil {
		t.Fatalf("incorrect controlling resume parameters: %v", params)
	}
	viewer := newCodexTerminalPolicy(config, "terminal-side", nil)
	t.Cleanup(viewer.release)
	requireDenied := func(message string) {
		t.Helper()
		if forward, denied, err := viewer.request([]byte(message)); err != nil || forward != nil || denied == nil {
			t.Fatalf("viewer could mutate state: %s %s %v", forward, denied, err)
		}
	}
	requireDenied(globalWrite)
	if params := open(viewer, "active"); len(params) != 1 {
		t.Fatalf("viewer changed running thread settings: %v", params)
	}
	requireDenied(turn)
	requireDenied(globalWrite)
	requireDenied(interrupt)
	if visible, err := viewer.observe([]byte(`{"method":"turn/completed","params":{"threadId":"` + id + `"}}`)); err != nil || !visible {
		t.Fatalf("viewer missed the controlling terminal's turn: %t %v", visible, err)
	}
	controller.release()

	warm := newCodexTerminalPolicy(config, "terminal-warm", func(string) bool { return false })
	t.Cleanup(warm.release)
	if params := open(warm, "idle"); len(params) != 1 {
		t.Fatalf("loaded idle thread granted write access: %v", params)
	}
	if forward, denied, err := warm.request([]byte(turn)); err != nil || forward != nil || denied == nil {
		t.Fatalf("warm terminal could steer a turn: %s %s %v", forward, denied, err)
	}

	reopened := newCodexTerminalPolicy(config, "terminal-alt", notLoaded)
	t.Cleanup(reopened.release)
	open(reopened, "idle")
	wire, denied, err := reopened.request([]byte(turn))
	if err != nil || denied != nil {
		t.Fatalf("reopened terminal cannot send input: %s %v", denied, err)
	}
	var msg codexTerminalMessage
	if err := json.Unmarshal(wire, &msg); err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{{"environmentId": "terminal-alt", "cwd": config.Directory}}
	selected, _ := json.Marshal(msg.Params["environments"])
	expected, _ := json.Marshal(want)
	if string(selected) != string(expected) {
		t.Fatalf("reopened terminal selected %s, want %s", selected, expected)
	}
}

func TestCodexSwitchRequiresAnOriginalIdleController(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	const resume = `{"id":1,"method":"thread/resume","params":{"threadId":"` + id + `"}}`
	for _, tc := range []struct {
		state        string
		loaded, busy bool
	}{
		{"loaded", true, false}, {"controller", false, true}, {"active", false, false}, {"idle", false, false},
	} {
		t.Run(tc.state, func(t *testing.T) {
			config := CodexTerminalConfig{LockDir: t.TempDir(), ResumeID: id, RequireController: true}
			if tc.busy {
				lease, err := AcquireCodexThread(config.LockDir, id)
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Release()
			}
			p := newCodexTerminalPolicy(config, "terminal-main", func(string) bool { return !tc.loaded })
			defer p.release()
			wire, denied, err := p.request([]byte(resume))
			if err != nil || p.resumedOriginal() {
				t.Fatalf("before response: err=%v, confirmed=%t", err, p.resumedOriginal())
			}
			if tc.loaded || tc.busy {
				if denied == nil || wire != nil {
					t.Fatal("opened a viewer instead of refusing")
				}
				return
			}
			if wire == nil || denied != nil {
				t.Fatalf("denied: %s", denied)
			}
			reply := `{"id":1,"result":{"thread":{"id":"` + id + `","status":{"type":"` + tc.state + `"}}}}`
			ok, err := p.observe([]byte(reply))
			if idle := tc.state == "idle"; ok != idle || (err == nil) != idle || p.resumedOriginal() != idle {
				t.Fatalf("forwarded=%t, err=%v, confirmed=%t", ok, err, p.resumedOriginal())
			}
		})
	}
}

// A terminal that goes on in a copy reads the original once more and opens the copy alone.
func TestCodexTerminalPolicyForksTheSelectedThreadOnce(t *testing.T) {
	const (
		original = "12345678-1234-1234-1234-123456789abc"
		copied   = "22345678-1234-1234-1234-123456789abc"
		fork     = `{"id":4,"method":"thread/fork","params":{"threadId":"` + original + `","excludeTurns":true,"path":"/unexpected","environments":[],"sandbox":"danger-full-access"}}`
	)
	config := CodexTerminalConfig{LockDir: t.TempDir(), ResumeID: original, Fork: true, Directory: "/work", AutoReview: true}
	p := newCodexTerminalPolicy(config, "terminal-main", func(string) bool { return true })
	t.Cleanup(p.release)
	denied := func(wire string) {
		t.Helper()
		if forward, reply, err := p.request([]byte(wire)); err != nil || forward != nil || reply == nil {
			t.Errorf("allowed %s: %s %v", wire, forward, err)
		}
	}
	allowed := func(wire string) codexTerminalMessage {
		t.Helper()
		forward, reply, err := p.request([]byte(wire))
		var message codexTerminalMessage
		if err != nil || reply != nil || json.Unmarshal(forward, &message) != nil {
			t.Fatalf("refused %s: %s %v", wire, reply, err)
		}
		return message
	}
	answer := func(wire string) {
		t.Helper()
		if forwarded, err := p.observe([]byte(wire)); err != nil || !forwarded {
			t.Fatalf("lost %s: %t %v", wire, forwarded, err)
		}
	}
	allowed(`{"id":1,"method":"thread/read","params":{"threadId":"` + original + `","includeTurns":false}}`)
	denied(`{"id":2,"method":"thread/resume","params":{"threadId":"` + original + `"}}`)
	denied(`{"id":3,"method":"thread/start","params":{}}`)
	denied(`{"id":3,"method":"thread/fork","params":{"threadId":"` + copied + `"}}`)
	allowed(fork)
	denied(strings.Replace(fork, `"id":4`, `"id":5`, 1))
	answer(`{"id":4,"error":{"code":-32603,"message":"no"}}`)
	params := allowed(fork).Params
	if params["threadId"] != original || params["excludeTurns"] != true || params["cwd"] != config.Directory || params["sandbox"] != "workspace-write" ||
		params["path"] != nil || params["environments"] != nil {
		t.Errorf("fork parameters = %v", params)
	}
	answer(`{"id":4,"result":{"thread":{"id":"` + copied + `","status":{"type":"idle"}}}}`)
	denied(strings.Replace(fork, `"id":4`, `"id":6`, 1))
	denied(`{"id":7,"method":"turn/start","params":{"threadId":"` + original + `"}}`)
	turn := allowed(`{"id":8,"method":"turn/start","params":{"threadId":"` + copied + `"}}`)
	if turn.Params["environments"] == nil {
		t.Errorf("turn parameters = %v", turn.Params)
	}
	ordinary := newCodexTerminalPolicy(CodexTerminalConfig{LockDir: t.TempDir(), ResumeID: original, Directory: "/work"}, "terminal-side", func(string) bool { return true })
	t.Cleanup(ordinary.release)
	if forward, reply, err := ordinary.request([]byte(fork)); err != nil || forward != nil || reply == nil {
		t.Errorf("a terminal that resumes could fork: %s %v", forward, err)
	}
}
