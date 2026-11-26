package runner

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"strings"
	"sync"
)

type codexTerminalPolicy struct {
	config        CodexTerminalConfig
	environment   []map[string]string
	mu            sync.Mutex
	pendingStarts map[string]struct{}
	threads       map[string]struct{}
}

func newCodexTerminalPolicy(config CodexTerminalConfig, id string) *codexTerminalPolicy {
	return &codexTerminalPolicy{
		config:        config,
		environment:   []map[string]string{{"environmentId": id, "cwd": config.Directory}},
		pendingStarts: make(map[string]struct{}),
		threads:       make(map[string]struct{}),
	}
}

type codexTerminalMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params map[string]any  `json:"params,omitempty"`
}

func (p *codexTerminalPolicy) request(wire []byte) ([]byte, []byte, error) {
	var message codexTerminalMessage
	decoder := json.NewDecoder(bytes.NewReader(wire))
	decoder.UseNumber()
	if err := decoder.Decode(&message); err != nil {
		return nil, nil, err
	}
	if message.Params == nil {
		message.Params = make(map[string]any)
	}
	if tid, _ := message.Params["threadId"].(string); tid != "" && !p.owns(tid) {
		return denyCodexTerminal(message.ID)
	}
	switch message.Method {
	case "initialize":
		caps, _ := message.Params["capabilities"].(map[string]any)
		if caps == nil {
			caps = make(map[string]any)
		}
		caps["experimentalApi"] = true
		message.Params["capabilities"] = caps
	case "thread/start":
		if !p.starting(message.ID) {
			return denyCodexTerminal(message.ID)
		}
		p.applyStart(message.Params)
	case "turn/start":
		if tid, _ := message.Params["threadId"].(string); tid == "" {
			return denyCodexTerminal(message.ID)
		}
		p.applyTurn(message.Params)
	case "thread/resume", "thread/fork", "thread/shellCommand", "thread/settings/update",
		"thread/list", "thread/loaded/list", "thread/search", "thread/archived/list",
		"turn/settings/update", "account/logout",
		"config/value/write", "config/batchWrite":
		return denyCodexTerminal(message.ID)
	default:
		for _, prefix := range []string{"fs/", "command/", "process/", "environment/", "account/login/"} {
			if strings.HasPrefix(message.Method, prefix) {
				return denyCodexTerminal(message.ID)
			}
		}
		return wire, nil, nil
	}
	request, err := json.Marshal(message)
	return request, nil, err
}

func (p *codexTerminalPolicy) applyStart(params map[string]any) {
	cfg := map[string]any{}
	if p.config.Effort != "" {
		cfg["model_reasoning_effort"] = p.config.Effort
	}
	delete(params, "runtimeWorkspaceRoots")
	delete(params, "permissions")
	params["cwd"] = p.config.Directory
	params["environments"] = p.environment
	if p.config.Model != "" {
		params["model"] = p.config.Model
	}
	if p.config.AutoReview {
		params["approvalPolicy"] = "on-request"
		params["approvalsReviewer"] = "auto_review"
		params["sandbox"] = "workspace-write"
		cfg["sandbox_workspace_write"] = map[string]any{
			"writable_roots": p.config.WritableRoots, "exclude_tmpdir_env_var": true,
			"exclude_slash_tmp": true, "network_access": false,
		}
	}
	params["config"] = cfg
}

func (p *codexTerminalPolicy) applyTurn(params map[string]any) {
	delete(params, "runtimeWorkspaceRoots")
	params["cwd"] = p.config.Directory
	params["environments"] = p.environment
	if p.config.AutoReview {
		params["approvalPolicy"] = "on-request"
		params["approvalsReviewer"] = "auto_review"
		delete(params, "permissions")
		params["sandboxPolicy"] = map[string]any{
			"type": "workspaceWrite", "writableRoots": p.config.WritableRoots,
			"excludeTmpdirEnvVar": true, "excludeSlashTmp": true, "networkAccess": false,
		}
	}
}

func denyCodexTerminal(id json.RawMessage) ([]byte, []byte, error) {
	if len(id) == 0 {
		return nil, nil, nil
	}
	response, err := json.Marshal(map[string]any{
		"id":    id,
		"error": map[string]any{"code": -32602, "message": "This request is outside the terminal's Codex session scope"},
	})
	return nil, response, err
}

func (p *codexTerminalPolicy) starting(id json.RawMessage) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := string(id)
	if key == "" || len(p.pendingStarts)+len(p.threads) >= 64 {
		return false
	}
	if _, pending := p.pendingStarts[key]; pending {
		return false
	}
	p.pendingStarts[key] = struct{}{}
	return true
}

func (p *codexTerminalPolicy) owns(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, found := p.threads[id]
	return found
}

func (p *codexTerminalPolicy) observe(wire []byte) (bool, error) {
	var response struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Params struct {
			ThreadID string `json:"threadId"`
			Thread   struct {
				ID string `json:"id"`
			} `json:"thread"`
		} `json:"params"`
	}
	if err := json.Unmarshal(wire, &response); err != nil {
		return false, fs.ErrInvalid
	}
	if response.Params.ThreadID != "" {
		return p.owns(response.Params.ThreadID), nil
	}
	if response.Params.Thread.ID != "" {
		return p.owns(response.Params.Thread.ID), nil
	}
	if response.Method != "" || len(response.ID) == 0 {
		return true, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := string(response.ID)
	if _, pending := p.pendingStarts[key]; pending {
		delete(p.pendingStarts, key)
		var started struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if len(response.Result) != 0 {
			if err := json.Unmarshal(response.Result, &started); err != nil {
				return false, fs.ErrInvalid
			}
			if started.Thread.ID != "" {
				p.threads[started.Thread.ID] = struct{}{}
			}
		}
	}
	return true, nil
}
