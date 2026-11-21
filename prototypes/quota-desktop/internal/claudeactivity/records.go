package claudeactivity

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

type savedScope struct {
	SessionID     jsontext.Value `json:"sessionId"`
	SessionIDCopy jsontext.Value `json:"session_id"`
	CWD           jsontext.Value `json:"cwd"`
}

type savedRecord struct {
	savedScope
	Type        string         `json:"type"`
	AgentID     jsontext.Value `json:"agentId"`
	RequestID   string         `json:"requestId"`
	Timestamp   string         `json:"timestamp"`
	IsSidechain jsontext.Value `json:"isSidechain"`
	Message     struct {
		ID      string         `json:"id"`
		Role    string         `json:"role"`
		Content jsontext.Value `json:"content"`
	} `json:"message"`
	ToolUseResult jsontext.Value `json:"toolUseResult"`
}

type contentBlock struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	ToolUseID string         `json:"tool_use_id"`
	Name      string         `json:"name"`
	Input     jsontext.Value `json:"input"`
	Content   jsontext.Value `json:"content"`
	IsError   jsontext.Value `json:"is_error"`
}

type resultKind int

const (
	resultRecorded resultKind = iota
	resultError
	resultBackground
	resultDelegationLaunched
	resultUncertain
)

func decodeRecord(raw []byte) (savedRecord, error) {
	var record savedRecord
	err := json.Unmarshal(raw, &record)
	return record, err
}

func (r savedRecord) isParentMessage() bool {
	return len(r.AgentID) == 0 && absentOrFalse(r.IsSidechain) && (r.Type == "assistant" || r.Type == "user") &&
		(r.Message.Role == "" || r.Message.Role == r.Type)
}

func (r savedScope) conflictsWith(sessionID, cwd string) bool {
	return len(r.SessionID) != 0 && savedString(r.SessionID) != sessionID ||
		len(r.SessionIDCopy) != 0 && savedString(r.SessionIDCopy) != sessionID ||
		len(r.CWD) != 0 && savedString(r.CWD) != cwd
}

func (r savedRecord) verifies(sessionID, cwd string) bool {
	contentKind := r.Message.Content.Kind()
	return r.isParentMessage() && (contentKind == jsontext.KindBeginArray || r.Type == "user" && contentKind == jsontext.KindString) &&
		savedString(r.SessionID) == sessionID && savedString(r.CWD) == cwd
}

func savedString(raw jsontext.Value) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

type toolBlock struct {
	contentBlock
	index int
	id    string
	use   bool
}

type toolBlocks struct {
	entries        []toolBlock
	shadowIDs      []string
	siblingResult  resultKind
	delegatedAgent string
}

func (r savedRecord) toolBlocks() (toolBlocks, bool) {
	var rawBlocks []jsontext.Value
	if json.Unmarshal(r.Message.Content, &rawBlocks) != nil {
		return toolBlocks{}, false
	}
	var tools toolBlocks
	resultBlocks, malformedBlocks := 0, false
	for i, raw := range rawBlocks {
		var block contentBlock
		if raw.Kind() != jsontext.KindBeginObject || json.Unmarshal(raw, &block) != nil {
			malformedBlocks = true
			if id := r.malformedToolID(raw); id != "" {
				tools.shadowIDs = append(tools.shadowIDs, id)
			}
			continue
		}
		if block.Type == "tool_result" {
			resultBlocks++
		}
		id, use := r.referencedTool(block.Type, block.ID, block.ToolUseID)
		if id == "" {
			continue
		}
		if use && (block.Name == "" || block.Input.Kind() != jsontext.KindBeginObject) {
			tools.shadowIDs = append(tools.shadowIDs, id)
			continue
		}
		tools.entries = append(tools.entries, toolBlock{contentBlock: block, index: i, id: id, use: use})
	}
	if r.Type == "user" {
		// The sibling envelope has no per-block ID.
		tools.siblingResult, tools.delegatedAgent = envelopeResult(r.ToolUseResult)
		if tools.siblingResult != resultRecorded && (resultBlocks != 1 || malformedBlocks) {
			tools.siblingResult = resultUncertain
		}
	}
	return tools, true
}

func (r savedRecord) referencedTool(blockType, useID, responseID string) (string, bool) {
	switch {
	case r.Type == "assistant" && blockType == "tool_use" && toolID.MatchString(useID):
		return useID, true
	case r.Type == "user" && blockType == "tool_result" && toolID.MatchString(responseID):
		return responseID, false
	default:
		return "", false
	}
}

// A non-projectable block can still make a pairing ambiguous. Read its
// identity independently of fields such as input, result content or tool name.
func (r savedRecord) malformedToolID(raw jsontext.Value) string {
	if raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var reference struct {
		Type      jsontext.Value `json:"type"`
		ID        jsontext.Value `json:"id"`
		ToolUseID jsontext.Value `json:"tool_use_id"`
	}
	if json.Unmarshal(raw, &reference) != nil {
		return ""
	}
	id, _ := r.referencedTool(savedString(reference.Type), savedString(reference.ID), savedString(reference.ToolUseID))
	return id
}

func (c *callIndex) consume(record savedRecord, raw []byte, cwd, recordRef string, observedAt time.Time, bound bool) bool {
	if record.Message.Content.Kind() != jsontext.KindBeginArray {
		if record.Type == "user" && (c.collectChildClaims || len(c.childClaims) != 0) {
			_, agent := envelopeResult(record.ToolUseResult)
			if claim := c.childClaim(agent); claim != nil {
				claim.add("")
			}
		}
		return record.Type == "user" && record.Message.Content.Kind() == jsontext.KindString
	}
	tools, ok := record.toolBlocks()
	if !ok {
		return false
	}
	c.consumeTools(record, raw, tools, cwd, recordRef, observedAt, bound)
	return true
}

func (c *callIndex) consumeTools(record savedRecord, raw []byte, tools toolBlocks, cwd, recordRef string, observedAt time.Time, bound bool) {
	c.recordChildClaim(tools)
	if len(tools.shadowIDs) != 0 && c.shadows == nil {
		c.shadows = make(map[string]struct{})
	}
	for _, id := range tools.shadowIDs {
		c.shadows[id] = struct{}{}
	}
	fingerprint := sha256.Sum256(raw)
	var occurredAt *time.Time
	if stamp, err := time.Parse(time.RFC3339Nano, record.Timestamp); err == nil && !stamp.IsZero() {
		stamp = stamp.UTC()
		occurredAt = &stamp
	}
	for _, block := range tools.entries {
		if len(c.order) >= activity.MaxEvents-1 && c.byID[block.id] == nil {
			continue
		}
		event := activity.Event{ID: recordRef + "-" + strconv.Itoa(block.index), ObservedAt: observedAt, OccurredAt: occurredAt}
		obs := observation{fingerprint: fingerprint, block: block.index, event: event, bound: bound}
		if block.use {
			obs.event, obs.result = block.startEvent(event, cwd)
			if obs.event.Kind == activity.Action {
				obs.event.TurnID = c.turnID(record.RequestID, record.Message.ID)
			}
		} else {
			switch {
			case block.IsError.Kind() == jsontext.KindTrue:
				obs.result = resultError
			case !absentOrFalse(block.IsError) || block.Content.Kind() != jsontext.KindString && block.Content.Kind() != jsontext.KindBeginArray:
				obs.result = resultUncertain
			default:
				obs.result = tools.siblingResult
			}
		}
		c.add(block.id, block.use, obs)
	}
}

func (c *callIndex) recordChildClaim(tools toolBlocks) {
	if claim := c.childClaim(tools.delegatedAgent); claim != nil {
		if tools.siblingResult == resultDelegationLaunched && len(tools.entries) == 1 {
			claim.add(tools.entries[0].id)
		} else {
			claim.add("")
		}
	}
}

func absentOrFalse(raw jsontext.Value) bool {
	return len(raw) == 0 || raw.Kind() == jsontext.KindFalse
}

func envelopeResult(raw jsontext.Value) (resultKind, string) {
	switch raw.Kind() {
	case jsontext.KindInvalid, jsontext.KindString:
		return resultRecorded, ""
	case jsontext.KindBeginObject:
	default:
		return resultUncertain, ""
	}
	var envelope struct {
		Interrupted     jsontext.Value `json:"interrupted"`
		TimedOutAfterMS jsontext.Value `json:"timedOutAfterMs"`
		BackgroundTask  jsontext.Value `json:"backgroundTaskId"`
		AutoBackground  jsontext.Value `json:"assistantAutoBackgrounded"`
		Status          jsontext.Value `json:"status"`
		AgentID         jsontext.Value `json:"agentId"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return resultUncertain, ""
	}
	status := savedString(envelope.Status)
	actor := ""
	if id := savedString(envelope.AgentID); status == "async_launched" && toolID.MatchString(id) {
		actor = id
	}
	// An invalid launch cannot establish a link but can dispute a prior claim.
	switch envelope.BackgroundTask.Kind() {
	case jsontext.KindInvalid, jsontext.KindNull, jsontext.KindString:
	default:
		return resultUncertain, actor
	}
	switch envelope.AutoBackground.Kind() {
	case jsontext.KindInvalid, jsontext.KindNull, jsontext.KindFalse, jsontext.KindTrue:
	default:
		return resultUncertain, actor
	}
	if envelope.Interrupted.Kind() == jsontext.KindTrue || envelope.TimedOutAfterMS.Kind() == jsontext.KindNumber {
		return resultError, actor
	}
	if len(envelope.Status) != 0 && status == "" {
		return resultUncertain, ""
	}
	if status == "error" {
		return resultError, ""
	}
	if !absentOrFalse(envelope.Interrupted) || len(envelope.TimedOutAfterMS) != 0 {
		return resultUncertain, actor
	}
	if actor != "" {
		return resultDelegationLaunched, actor
	}
	if savedString(envelope.BackgroundTask) != "" || envelope.AutoBackground.Kind() == jsontext.KindTrue {
		return resultBackground, ""
	}
	if status != "" && status != "completed" {
		return resultUncertain, ""
	}
	return resultRecorded, ""
}

func (b contentBlock) startEvent(event activity.Event, cwd string) (activity.Event, resultKind) {
	var target string
	switch b.Name {
	case "Read":
		event.Operation, target = activity.Read, "file_path"
	case "Grep", "Glob":
		event.Operation, target = activity.Search, "path"
	case "Edit", "Write", "MultiEdit":
		event.Operation, target = activity.Edit, "file_path"
	case "NotebookEdit":
		event.Operation, target = activity.Edit, "notebook_path"
	case "Bash":
		event.Operation = activity.Command
	case "AskUserQuestion":
		event.Kind, event.Label = activity.InputRequest, "claude_input_requested"
		return event, resultRecorded
	case "Agent", "Task":
		event.Kind, event.Label = activity.ToolRequest, "coordination"
		return event, resultRecorded
	default:
		event.Kind, event.Label = activity.ToolRequest, "other"
		return event, resultRecorded
	}
	event.Kind, event.Phase, event.ActionID, event.ActorRef = activity.Action, activity.Started, event.ID, "primary"
	var input struct {
		Path         jsontext.Value `json:"path"`
		FilePath     jsontext.Value `json:"file_path"`
		NotebookPath jsontext.Value `json:"notebook_path"`
		Background   jsontext.Value `json:"run_in_background"`
	}
	if json.Unmarshal(b.Input, &input) != nil {
		return event, resultRecorded
	}
	var toolPath jsontext.Value
	switch target {
	case "path":
		toolPath = input.Path
	case "file_path":
		toolPath = input.FilePath
	case "notebook_path":
		toolPath = input.NotebookPath
	default:
		if !absentOrFalse(input.Background) {
			return event, resultUncertain
		}
	}
	if toolPath.Kind() == jsontext.KindString {
		var path string
		if json.Unmarshal(toolPath, &path) == nil {
			event.Label = relativeTarget(path, cwd)
		}
	}
	return event, resultRecorded
}

var safeTarget = regexp.MustCompile(`^[a-zA-Z0-9._-]+(?:/[a-zA-Z0-9._-]+)*$`)

func relativeTarget(path, cwd string) string {
	if len(path) > 4096 || filepath.Clean(path) != path {
		return ""
	}
	if filepath.IsAbs(path) {
		if len(cwd) > 4096 || !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || cwd == string(filepath.Separator) {
			return ""
		}
		relative, err := filepath.Rel(cwd, path)
		if err != nil {
			return ""
		}
		path = relative
	}
	if len(path) > 192 || path == "." || !filepath.IsLocal(path) || !safeTarget.MatchString(filepath.ToSlash(path)) {
		return ""
	}
	return filepath.ToSlash(path)
}
