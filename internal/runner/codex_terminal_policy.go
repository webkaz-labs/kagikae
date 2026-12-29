package runner

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

type codexTerminalPolicy struct {
	config        CodexTerminalConfig
	environment   []map[string]string
	notLoaded     func(string) bool
	bindResume    func(string) bool
	mu            sync.Mutex
	requests      map[string]string // request ID to thread for turn/start, empty for other methods
	queueReady    map[string]bool
	pendingStarts map[string]codexTerminalStart
	threads       map[string]*lock.Lock
	connection    *codexConnectionLease
}

type codexTerminalStart struct {
	thread string // "" when the reply names it
	fork   bool
	lease  *lock.Lock
}

func newCodexTerminalPolicy(config CodexTerminalConfig, id string, notLoaded func(string) bool) *codexTerminalPolicy {
	return &codexTerminalPolicy{
		config:        config,
		environment:   []map[string]string{{"environmentId": id, "cwd": config.Directory}},
		notLoaded:     notLoaded,
		requests:      make(map[string]string),
		queueReady:    make(map[string]bool),
		pendingStarts: make(map[string]codexTerminalStart),
		threads:       make(map[string]*lock.Lock),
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
			p.requests[key] = ""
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
	if tid != "" && !owns && message.Method != "thread/resume" && message.Method != "thread/fork" && !setupRead {
		return denyCodexTerminal(message.ID)
	}
	if p.readOnly() && !codexTerminalReadOnly(message.Method) {
		return rejectCodexTerminal(message.ID, "This thread is open for viewing. Reopen it after closing every terminal on this thread to send input.")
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
		if p.config.ResumeID != "" && !p.opened() {
			return denyCodexTerminal(message.ID)
		}
		if !p.starting(message.ID, codexTerminalStart{}) {
			return denyCodexTerminal(message.ID)
		}
		p.applyStart(message.Params)
	case "thread/resume":
		if tid == "" || tid != p.config.ResumeID || owns || p.config.Fork {
			return denyCodexTerminal(message.ID)
		}
		lease, err := p.acquireThread(tid)
		if err != nil && !errors.Is(err, lock.ErrBusy) {
			return nil, nil, err
		}
		// A warm resume can report idle before a queued turn announces itself.
		// Only an unloaded thread can move to a different executor.
		if lease != nil && !p.notLoaded(tid) {
			lease.Release()
			lease = nil
		}
		if p.config.RequireController && lease == nil {
			return denyCodexTerminal(message.ID)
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
	case "thread/fork":
		// The copy is new, so this terminal gets it as it gets a thread it starts. One is
		// all that the launch asks for.
		if !p.config.Fork || tid != p.config.ResumeID || p.opened() || !p.starting(message.ID, codexTerminalStart{fork: true}) {
			return denyCodexTerminal(message.ID)
		}
		params := map[string]any{"threadId": tid}
		for _, key := range []string{"excludeTurns", "deferGoalContinuation", "threadSource"} {
			if value, ok := message.Params[key]; ok {
				params[key] = value
			}
		}
		p.applyStart(params)
		delete(params, "environments") // each turn has them (applyTurn)
		message.Params = params
	case "thread/unsubscribe":
		p.forgetQueue(tid)
	case "turn/start":
		if tid, _ := message.Params["threadId"].(string); tid == "" {
			return denyCodexTerminal(message.ID)
		}
		p.applyTurn(message.Params)
		if len(message.ID) != 0 {
			p.mu.Lock()
			p.requests[string(message.ID)] = tid
			p.mu.Unlock()
		}
	case "account/login/start":
		return rejectCodexTerminal(message.ID, "This Codex login is shared. Close the terminals using it and run kae relogin codex <account>.")
	case "thread/shellCommand", "thread/settings/update",
		"thread/list", "thread/loaded/list", "thread/search", "thread/archived/list",
		"turn/settings/update", "account/logout", "accountSession/switch",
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
		if start.fork && pending.fork || start.thread != "" && start.thread == pending.thread {
			return false
		}
	}
	p.pendingStarts[key] = start
	return true
}

func (p *codexTerminalPolicy) acquireThread(id string) (*lock.Lock, error) {
	return AcquireCodexThread(p.config.LockDir, id)
}

// AcquireCodexThread serializes controllers of the same conversation across
// accounts, including an unattended resume outside a terminal-local server.
func AcquireCodexThread(dir, id string) (*lock.Lock, error) {
	if !ValidCodexThreadID(id) {
		return nil, fs.ErrInvalid
	}
	return lock.Acquire(dir, "codex-terminal-thread-"+strings.ToLower(id))
}

func (p *codexTerminalPolicy) threadAccess(id string) (view, owns bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	lease, found := p.threads[id]
	return found && lease == nil, found
}

// opened reports whether the terminal has the thread it was started for.
func (p *codexTerminalPolicy) opened() bool {
	if !p.config.Fork {
		_, owns := p.threadAccess(p.config.ResumeID)
		return owns
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.threads) > 0
}

func (p *codexTerminalPolicy) readOnly() bool {
	if p.config.ResumeID == "" || p.config.Fork {
		return false
	}
	view, owns := p.threadAccess(p.config.ResumeID)
	return !owns || view
}

func (p *codexTerminalPolicy) release() {
	for _, lease := range p.threads {
		lease.Release()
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
			ThreadID string `json:"threadId"`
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
	if response.Method == "thread/closed" {
		p.forgetQueue(response.Params.ThreadID)
	}
	if response.Params.ThreadID != "" {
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
	thread := p.requests[key]
	delete(p.requests, key)
	if thread != "" && p.threads[thread] != nil && !p.queueReady[thread] && codexTurnAccepted(wire, key) {
		p.queueReady[thread] = true
		p.publishConnections()
	}
	if start, pending := p.pendingStarts[key]; pending {
		delete(p.pendingStarts, key)
		var started struct {
			Thread struct {
				ID     string `json:"id"`
				Status struct {
					Type string `json:"type"`
				} `json:"status"`
			} `json:"thread"`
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
			if start.thread != "" && started.Thread.Status.Type != "idle" {
				start.lease.Release()
				if p.config.RequireController {
					return false, fs.ErrInvalid
				}
				start.lease = nil
			}
			if start.thread != "" && start.lease != nil && p.bindResume != nil && p.connection != nil {
				p.queueReady[id] = p.bindResume(id)
			}
			p.threads[id] = start.lease
			p.publishConnections()
		} else {
			start.lease.Release()
		}
	}
	return true, nil
}

// A controller may outlive a loaded thread. A delayed reply for its old
// subscription must not point a newly loaded thread back to that executor.
func (p *codexTerminalPolicy) forgetQueue(thread string) {
	if thread == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, tid := range p.requests {
		if tid == thread {
			p.requests[key] = ""
		}
	}
	if p.queueReady[thread] {
		delete(p.queueReady, thread)
		p.publishConnections()
	}
}

// If resume could not bind the executor, a successful ordinary turn still can.
func codexTurnAccepted(wire []byte, key string) bool {
	var reply struct {
		ID     json.RawMessage `json:"id"`
		Error  json.RawMessage `json:"error"`
		Result struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		} `json:"result"`
	}
	return key != "null" && jsonv2.Unmarshal(wire, &reply) == nil && string(reply.ID) == key &&
		len(reply.Error) == 0 && reply.Result.Turn.ID != ""
}

func (p *codexTerminalPolicy) resumedOriginal() bool {
	return len(p.pendingStarts) == 0 && len(p.threads) == 1 && p.threads[p.config.ResumeID] != nil
}

func (p *codexTerminalPolicy) publishConnections() {
	if p.connection == nil {
		return
	}
	base := p.connection.record.Connections[0]
	connections := make([]CodexConnection, 0, len(p.threads))
	for id, lease := range p.threads {
		connection := base
		connection.ThreadID = id
		connection.Controller = lease != nil
		connection.QueueReady = connection.Controller && p.queueReady[id]
		connections = append(connections, connection)
	}
	slices.SortFunc(connections, func(a, b CodexConnection) int { return strings.Compare(a.ThreadID, b.ThreadID) })
	p.connection.record.Connections = connections
	if p.connection.publish() != nil {
		// A stale receipt could otherwise keep advertising a revoked queue.
		p.connection.close()
		p.connection = nil
	}
}
