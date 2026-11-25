package currentactivity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/jsoncheck"
)

// strictObject rejects duplicate keys, invalid UTF-8 and unpaired JSON surrogates.
// encoding/json alone replaces malformed Unicode rather than rejecting it.
func strictObject(raw []byte) (map[string]any, error) {
	if !utf8.Valid(raw) || !jsoncheck.SurrogateEscapesValid(raw) {
		return nil, errors.New("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	v, err := jsonValue(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("object required")
	}
	return m, nil
}

func jsonValue(d *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("JSON depth")
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delim {
	case '{':
		m := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, errors.New("invalid key")
			}
			if _, exists := m[name]; exists {
				return nil, errors.New("duplicate key")
			}
			value, err := jsonValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			m[name] = value
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return nil, errors.New("invalid object")
		}
		return m, nil
	case '[':
		// Validate arrays without retaining their contents, and keep them distinct from null.
		for d.More() {
			if _, err := jsonValue(d, depth+1); err != nil {
				return nil, err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return nil, errors.New("invalid array")
		}
		return struct{}{}, nil
	}
	return nil, errors.New("invalid delimiter")
}

func recordedToolName(payload map[string]any) string {
	name, _ := payload["name"].(string)
	switch namespace := payload["namespace"]; namespace {
	case nil, "":
		return name
	case "functions", "collaboration", "multi_agent_v1":
		return namespace.(string) + "." + name
	default:
		return ""
	}
}

func toolCategory(name string) string {
	switch name {
	case "functions.exec", "exec":
		return "code_unclassified"
	case "functions.exec_command", "exec_command", "functions.write_stdin", "write_stdin":
		return "command"
	case "functions.read_file", "read_file":
		return "read"
	case "functions.search", "search":
		return "search"
	case "functions.apply_patch", "apply_patch":
		return "edit"
	case "spawn_agent", "send_message", "wait_agent", "followup_task", "interrupt_agent", "list_agents",
		"functions.spawn_agent", "functions.send_message", "functions.wait_agent",
		"functions.followup_task", "functions.interrupt_agent", "functions.list_agents",
		"collaboration.spawn_agent", "collaboration.send_message", "collaboration.wait_agent",
		"collaboration.followup_task", "collaboration.interrupt_agent", "collaboration.list_agents",
		"multi_agent_v1.spawn_agent", "multi_agent_v1.send_input", "multi_agent_v1.resume_agent",
		"multi_agent_v1.wait_agent", "multi_agent_v1.close_agent":
		return "coordination"
	}
	return "other"
}

func projectRecords(ctx context.Context, data []byte, offset int64, now time.Time, threadID, root string, descriptors *topicRecords) ([]activity.Event, string) {
	// Work backward to select recent complete records before bounded parsing.
	end := bytes.LastIndexByte(data, '\n') + 1
	if end == 0 {
		return []activity.Event{coverage(now, offset)}, ""
	}
	start, count := end, 0
	for start > 0 && count < activity.MaxEvents-1 {
		if ctx.Err() != nil {
			return nil, "cancelled"
		}
		start = bytes.LastIndexByte(data[:start-1], '\n') + 1
		count++
	}
	var events []activity.Event
	calls := make(map[string]string)
	editRecords := make(map[string]bool)
	commandRecords := make(map[string]bool)
	lifecycleRecords := make(map[[3]string]bool)
	var operationRecords map[[2]string]bool
	if descriptors != nil && descriptors.lunaEnabled {
		operationRecords = make(map[[2]string]bool)
	}
	for pos := start; pos < end; {
		if ctx.Err() != nil {
			return nil, "cancelled"
		}
		n := bytes.IndexByte(data[pos:end], '\n')
		if n < 0 {
			break
		}
		raw, recordOffset := data[pos:pos+n], offset+int64(pos)
		pos += n + 1
		if len(raw) == 0 || len(raw) > maxRecord {
			continue
		}
		obj, err := strictObject(raw)
		if err != nil {
			continue
		}
		recordType, _ := obj["type"].(string)
		switch recordType {
		case "session_meta":
			return nil, "metadata_header_invalid"
		case "response_item", "event_msg":
		default:
			continue
		}
		payload, ok := obj["payload"].(map[string]any)
		if !ok {
			continue
		}
		kind, _ := payload["type"].(string)
		event := activity.Event{ObservedAt: now}
		var operationKind, operationID string
		switch {
		case recordType == "event_msg":
			if kind != "item_completed" || threadID == "" || payload["thread_id"] != threadID {
				continue
			}
			item, _ := payload["item"].(map[string]any)
			id, _ := item["id"].(string)
			if !safeID.MatchString(id) {
				continue
			}
			switch item["type"] {
			case "CommandExecution":
				code, ok := recordedCommandExit(item)
				if !ok || commandRecords[id] {
					continue
				}
				commandRecords[id] = true
				event.Kind, event.Operation, event.Phase = activity.Action, activity.Command, activity.Finished
				event.Result = &activity.Result{ExitCode: &code}
				operationKind, operationID = "command", id
			case "FileChange":
				if editRecords[id] {
					continue
				}
				editRecords[id] = true
				event.Kind, event.Label = activity.ToolResponse, "edit"
				operationKind, operationID = "edit", id
			case "SubAgentActivity":
				phase, _ := item["kind"].(string)
				child, _ := item["agent_thread_id"].(string)
				turn, _ := payload["turn_id"].(string)
				key := [3]string{turn, id, phase}
				if !activity.ValidAgentLifecycle(phase) || !safeID.MatchString(turn) ||
					!safeID.MatchString(child) || child == threadID || lifecycleRecords[key] {
					continue
				}
				lifecycleRecords[key] = true
				event.Kind, event.Label = activity.AgentLifecycle, phase
			default:
				continue
			}
		case kind == "function_call" || kind == "custom_tool_call":
			event.Kind = activity.ToolRequest
			name := recordedToolName(payload)
			event.Label = toolCategory(name)
			switch event.Label {
			case "read", "search", "edit", "command":
				operationKind = event.Label
				if descriptors != nil && !descriptors.skipLocal {
					descriptors.add(event.Label, topicRequestTarget(payload, name, root))
				}
			}
			if call, ok := payload["call_id"].(string); ok && safeID.MatchString(call) {
				operationID = call
				if event.Label == "edit" {
					editRecords[call] = true
				}
				if _, duplicate := calls[call]; duplicate {
					calls[call] = "other"
				} else {
					calls[call] = event.Label
				}
			}
		case kind == "function_call_output" || kind == "custom_tool_call_output":
			event.Kind, event.Label = activity.ToolResponse, "other"
			if call, ok := payload["call_id"].(string); ok && safeID.MatchString(call) {
				if category, exists := calls[call]; exists {
					event.Label = category
				}
			}
		default:
			continue
		}
		if operationRecords != nil && operationKind != "" {
			key := [2]string{operationKind, operationID}
			if operationID == "" || !operationRecords[key] {
				descriptors.addOperation(operationKind)
				if operationID != "" {
					operationRecords[key] = true
				}
			}
		}
		if stamp, ok := obj["timestamp"].(string); ok {
			if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil && !at.IsZero() {
				event.OccurredAt = &at
			}
		}
		event.ID = fmt.Sprintf("record-%x", recordOffset)
		events = append(events, event)
	}
	return append(events, coverage(now, offset+int64(len(data)))), ""
}

func recordedCommandExit(item map[string]any) (int, bool) {
	if item["source"] != "agent" && item["source"] != "unified_exec_startup" {
		return 0, false
	}
	number, ok := item["exit_code"].(json.Number)
	if !ok {
		return 0, false
	}
	code, err := strconv.ParseInt(string(number), 10, 32)
	if err != nil || code < 0 {
		return 0, false
	}
	return int(code), code == 0 && item["status"] == "completed" || code > 0 && item["status"] == "failed"
}

func coverage(now time.Time, offset int64) activity.Event {
	return activity.Event{ID: fmt.Sprintf("coverage-%x", offset), Kind: activity.Gap, ObservedAt: now, Label: "incomplete_coverage"}
}
