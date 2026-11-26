package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

type codexTerminalPolicy struct {
	config        CodexTerminalConfig
	environment   []map[string]string
	mu            sync.Mutex
	requests      map[string]struct{}
	pendingStarts map[string]codexTerminalStart
	threads       map[string]codexTerminalThread
}

type codexTerminalStart struct {
	thread string
	lease  *lock.Lock
}

type codexTerminalThread struct {
	lease   *lock.Lock
	waiting bool
	turnID  string
}

type codexTerminalTurn struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func newCodexTerminalPolicy(config CodexTerminalConfig, id string) *codexTerminalPolicy {
	return &codexTerminalPolicy{
		config:        config,
		environment:   []map[string]string{{"environmentId": id, "cwd": config.Directory}},
		requests:      make(map[string]struct{}),
		pendingStarts: make(map[string]codexTerminalStart),
		threads:       make(map[string]codexTerminalThread),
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
	if message.Method != "" && len(message.ID) != 0 {
		key := string(message.ID)
		p.mu.Lock()
		_, duplicate := p.requests[key]
		full := len(p.requests) >= 256
		if !duplicate && !full {
			p.requests[key] = struct{}{}
		}
		p.mu.Unlock()
		if duplicate || full {
			return nil, nil, fs.ErrInvalid
		}
		request, response, err := p.filter(message, wire)
		if request == nil {
			p.mu.Lock()
			delete(p.requests, key)
			p.mu.Unlock()
		}
		return request, response, err
	}
	return p.filter(message, wire)
}

func (p *codexTerminalPolicy) filter(message codexTerminalMessage, wire []byte) ([]byte, []byte, error) {
	if message.Params == nil {
		message.Params = make(map[string]any)
	}
	tid, _ := message.Params["threadId"].(string)
	_, owns := p.threadAccess(tid)
	setupRead := message.Method == "thread/read" && tid == p.config.ResumeID &&
		(message.Params["includeTurns"] == nil || message.Params["includeTurns"] == false)
	if tid != "" && !owns && message.Method != "thread/resume" && !setupRead {
		return denyCodexTerminal(message.ID)
	}
	turnID, _ := message.Params["turnId"].(string)
	recovering := message.Method == "turn/interrupt" && tid == p.config.ResumeID && p.canInterruptPreviousTurn(tid, turnID)
	if p.readOnly() && !recovering && !codexTerminalReadOnly(message.Method) {
		if p.waitingForTurn(p.config.ResumeID) {
			return rejectCodexTerminal(message.ID, "The previous terminal's turn is still active. Wait for it to finish or interrupt it before sending input.")
		}
		return rejectCodexTerminal(message.ID, "This thread is open for viewing. Reopen it after the controlling terminal closes to send input.")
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
		if p.config.ResumeID != "" {
			if _, resumed := p.threadAccess(p.config.ResumeID); !resumed {
				return denyCodexTerminal(message.ID)
			}
		}
		if !p.starting(message.ID, codexTerminalStart{}) {
			return denyCodexTerminal(message.ID)
		}
		p.applyStart(message.Params)
	case "thread/resume":
		if tid == "" || tid != p.config.ResumeID || owns {
			return denyCodexTerminal(message.ID)
		}
		lease, err := p.acquireThread(tid)
		if err != nil && !errors.Is(err, lock.ErrBusy) {
			return nil, nil, err
		}
		if !p.starting(message.ID, codexTerminalStart{thread: tid, lease: lease}) {
			lease.Release()
			return denyCodexTerminal(message.ID)
		}
		params := map[string]any{"threadId": tid}
		for _, key := range []string{"excludeTurns", "initialTurnsPage"} {
			if value, ok := message.Params[key]; ok {
				params[key] = value
			}
		}
		if lease != nil {
			p.applyStart(params)
			delete(params, "environments")
		}
		message.Params = params
	case "turn/start":
		if tid, _ := message.Params["threadId"].(string); tid == "" {
			return denyCodexTerminal(message.ID)
		}
		p.applyTurn(message.Params)
	case "thread/fork", "thread/shellCommand", "thread/settings/update",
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
	cfg := map[string]any{"thread_unload_delay_secs": 0}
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
	mode, _ := params["collaborationMode"].(map[string]any)
	settings, _ := mode["settings"].(map[string]any)
	if p.config.Model != "" {
		params["model"] = p.config.Model
		if settings != nil {
			settings["model"] = p.config.Model
		}
	}
	if p.config.Effort != "" {
		params["effort"] = p.config.Effort
		if settings != nil {
			settings["reasoning_effort"] = p.config.Effort
		}
	}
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
	return rejectCodexTerminal(id, "This request is outside the terminal's Codex session scope")
}

func rejectCodexTerminal(id json.RawMessage, reason string) ([]byte, []byte, error) {
	if len(id) == 0 {
		return nil, nil, nil
	}
	response, err := json.Marshal(map[string]any{
		"id":    id,
		"error": map[string]any{"code": -32602, "message": reason},
	})
	return nil, response, err
}

func (p *codexTerminalPolicy) starting(id json.RawMessage, start codexTerminalStart) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := string(id)
	if key == "" || len(p.pendingStarts)+len(p.threads) >= 64 {
		return false
	}
	if _, pending := p.pendingStarts[key]; pending {
		return false
	}
	for _, pending := range p.pendingStarts {
		if start.thread != "" && start.thread == pending.thread {
			return false
		}
	}
	p.pendingStarts[key] = start
	return true
}

func (p *codexTerminalPolicy) acquireThread(id string) (*lock.Lock, error) {
	if !ValidCodexThreadID(id) {
		return nil, fs.ErrInvalid
	}
	return lock.Acquire(p.config.LockDir, "codex-terminal-thread-"+strings.ToLower(id))
}

func (p *codexTerminalPolicy) threadAccess(id string) (view, owns bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	thread, found := p.threads[id]
	return found && (thread.lease == nil || thread.waiting), found
}

func (p *codexTerminalPolicy) waitingForTurn(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.threads[id].waiting
}

func (p *codexTerminalPolicy) canInterruptPreviousTurn(id, turnID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	thread := p.threads[id]
	return thread.waiting && turnID != "" && (thread.turnID == "" || thread.turnID == turnID)
}

func (p *codexTerminalPolicy) markIdle(id, completedTurn string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if thread, ok := p.threads[id]; ok && thread.waiting &&
		(completedTurn == "" || completedTurn == thread.turnID) {
		thread.waiting = false
		thread.turnID = ""
		p.threads[id] = thread
	}
}

func (p *codexTerminalPolicy) readOnly() bool {
	if p.config.ResumeID == "" {
		return false
	}
	view, owns := p.threadAccess(p.config.ResumeID)
	return !owns || view
}

func (p *codexTerminalPolicy) release() {
	for _, thread := range p.threads {
		thread.lease.Release()
	}
	for _, pending := range p.pendingStarts {
		pending.lease.Release()
	}
}

func codexTerminalReadOnly(method string) bool {
	switch method {
	case "initialize", "initialized", "account/read", "account/rateLimits/read", "account/bedrock/checkGovCloudRequirements",
		"collaborationMode/list", "config/read", "configRequirements/read", "hooks/list", "model/list", "plugin/installed",
		"skills/list", "thread/resume", "thread/read", "thread/turns/list", "thread/items/list", "thread/items/read", "thread/unsubscribe":
		return true
	default:
		return false
	}
}

func (p *codexTerminalPolicy) observe(wire []byte) (bool, error) {
	var response struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Params struct {
			ThreadID string          `json:"threadId"`
			Status   json.RawMessage `json:"status"`
			Turn     json.RawMessage `json:"turn"`
			Thread   struct {
				ID string `json:"id"`
			} `json:"thread"`
		} `json:"params"`
	}
	if err := json.Unmarshal(wire, &response); err != nil {
		return false, fs.ErrInvalid
	}
	if response.Method != "" && len(response.ID) != 0 && p.readOnly() {
		return false, nil
	}
	if response.Params.ThreadID != "" {
		switch response.Method {
		case "turn/completed":
			var turn codexTerminalTurn
			if json.Unmarshal(response.Params.Turn, &turn) == nil && turn.ID != "" {
				p.markIdle(response.Params.ThreadID, turn.ID)
			}
		case "thread/status/changed":
			var status struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(response.Params.Status, &status) == nil && status.Type == "idle" {
				p.markIdle(response.Params.ThreadID, "")
			}
		}
		view, owns := p.threadAccess(response.Params.ThreadID)
		return owns && (!view || len(response.ID) == 0), nil
	}
	if response.Params.Thread.ID != "" {
		view, owns := p.threadAccess(response.Params.Thread.ID)
		return owns && (!view || len(response.ID) == 0), nil
	}
	if response.Method != "" || len(response.ID) == 0 {
		return true, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := string(response.ID)
	delete(p.requests, key)
	if start, pending := p.pendingStarts[key]; pending {
		delete(p.pendingStarts, key)
		var started struct {
			Thread struct {
				ID     string              `json:"id"`
				Turns  []codexTerminalTurn `json:"turns"`
				Status struct {
					Type string `json:"type"`
				} `json:"status"`
			} `json:"thread"`
			InitialTurnsPage struct {
				Data []codexTerminalTurn `json:"data"`
			} `json:"initialTurnsPage"`
		}
		if len(response.Result) != 0 {
			if err := json.Unmarshal(response.Result, &started); err != nil {
				start.lease.Release()
				return false, fs.ErrInvalid
			}
			id := started.Thread.ID
			if start.thread != "" && id != start.thread {
				start.lease.Release()
				return false, fs.ErrInvalid
			}
			if start.thread == "" {
				var err error
				start.lease, err = p.acquireThread(id)
				if err != nil {
					return false, err
				}
			}
			thread := codexTerminalThread{lease: start.lease}
			if start.lease != nil && (started.Thread.Status.Type == "active" || started.Thread.Status.Type == "systemError") {
				thread.waiting = true
				thread.turnID = codexPreviousTurnID(started.Thread.Turns, started.InitialTurnsPage.Data)
			}
			p.threads[id] = thread
		} else {
			start.lease.Release()
		}
	}
	return true, nil
}

func codexPreviousTurnID(history, page []codexTerminalTurn) string {
	var id string
	for _, turns := range [][]codexTerminalTurn{history, page} {
		for _, turn := range turns {
			if turn.Status != "inProgress" || turn.ID == "" {
				continue
			}
			if id != "" && id != turn.ID {
				return ""
			}
			id = turn.ID
		}
	}
	return id
}
