package runner

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestCodexTerminalPolicyKeepsExecutorAndPermissionsOnEveryTurn(t *testing.T) {
	config := CodexTerminalConfig{
		Directory: "/work", AutoReview: true, WritableRoots: []string{"/reports/main"}, Effort: "high",
	}
	p := newCodexTerminalPolicy(config, "terminal-main")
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
	if _, err := p.observe([]byte(`{"id":1,"result":{"thread":{"id":"own-thread"}}}`)); err != nil {
		t.Fatal(err)
	}
	for _, vector := range []struct {
		wire string
		want bool
	}{
		{`{"method":"thread/started","params":{"thread":{"id":"other-thread"}}}`, false},
		{`{"method":"turn/completed","params":{"threadId":"other-thread"}}`, false},
		{`{"method":"turn/completed","params":{"threadId":"own-thread"}}`, true},
	} {
		if got, err := p.observe([]byte(vector.wire)); err != nil || got != vector.want {
			t.Errorf("forward %s = %t, %v; want %t", vector.wire, got, err, vector.want)
		}
	}
	for _, vector := range []string{
		`{"id":2,"method":"turn/start","params":{"threadId":"other-thread"}}`,
		`{"id":3,"method":"thread/settings/update","params":{"threadId":"own-thread"}}`,
		`{"id":4,"method":"command/exec","params":{"command":["pwd"]}}`,
		`{"id":6,"method":"fs/readFile","params":{"path":"/outside/auth.json"}}`,
		`{"id":7,"method":"thread/list","params":{}}`,
	} {
		if forward, denied, err := p.request([]byte(vector)); err != nil || forward != nil || denied == nil {
			t.Fatalf("outside terminal scope: forward=%s denied=%s err=%v", forward, denied, err)
		}
	}
	turn, denied, err := p.request([]byte(`{"id":5,"method":"turn/start","params":{"threadId":"own-thread","cwd":"/elsewhere","permissions":"unrestricted","environments":[]}}`))
	if err != nil || denied != nil {
		t.Fatalf("owned turn rejected: %s %v", denied, err)
	}
	var running struct {
		Params struct {
			Cwd          string `json:"cwd"`
			Permissions  string `json:"permissions"`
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
		running.Params.Permissions != "" || len(running.Params.Environments) != 1 ||
		running.Params.Environments[0].ID != "terminal-main" || !running.Params.Sandbox.ExcludeTmp ||
		!slices.Equal(running.Params.Sandbox.WritableRoots, config.WritableRoots) {
		t.Fatalf("incorrect turn options: %s %v", turn, err)
	}
}
