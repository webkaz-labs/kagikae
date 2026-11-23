package currentactivity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func TestStrictJSON(t *testing.T) {
	for _, raw := range []string{`{"type":"a","type":"b"}`, `{"payload":{"id":"a","id":"b"}}`, `{"x":"\ud800"}`, `{"x":"\udc00"}`, `{"x":"` + string([]byte{0xff}) + `"}`, `[]`, `{} {}`, `{"x":01}`} {
		if _, err := strictObject([]byte(raw)); err == nil {
			t.Fatalf("ambiguous or malformed input accepted: %q", raw)
		}
	}
	if _, err := strictObject([]byte(`{"x":"\ud83d\ude00","a":[{"b":true}]}`)); err != nil {
		t.Fatalf("valid JSON rejected: %v", err)
	}
}

func TestToolCategoriesAreExactAndNeutral(t *testing.T) {
	for _, tc := range []struct {
		name      string
		namespace any
		category  string
	}{
		{"functions.exec", nil, "code_unclassified"},
		{"exec", nil, "code_unclassified"},
		{"functions.exec_command", nil, "command"},
		{"exec_command", nil, "command"},
		{"exec_command", "functions", "command"},
		{"functions.apply_patch", nil, "edit"},
		{"spawn_agent", "collaboration", "coordination"},
		{"spawn_agent", "functions", "coordination"},
		{"functions.spawn_agent", nil, "coordination"},
		{"spawn_agent", nil, "coordination"},
		{"spawn_agent", json.RawMessage("null"), "coordination"},
		{"close_agent", "multi_agent_v1", "coordination"},
		{"unknown.exec_command", nil, "other"},
		{"functions.exec_command extra", nil, "other"},
		{"spawn_agent", "SENTINEL_UNKNOWN_NAMESPACE", "other"},
		{"functions.exec_command", "SENTINEL_CONFLICT", "other"},
		{"exec_command", true, "other"},
		{"exec_command", []any{}, "other"},
		{"exec_command", map[string]any{}, "other"},
	} {
		t.Run(fmt.Sprintf("%s/%v", tc.name, tc.namespace), func(t *testing.T) {
			payload := map[string]any{"type": "function_call", "name": tc.name, "call_id": "main", "arguments": "SENTINEL_COMMAND"}
			if tc.namespace != nil {
				payload["namespace"] = tc.namespace
			}
			request, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			raw := fmt.Sprintf("{\"type\":\"response_item\",\"timestamp\":\"2026-11-17T01:02:03Z\",\"payload\":%s}\n{\"type\":\"response_item\",\"payload\":{\"type\":\"function_call_output\",\"call_id\":\"main\",\"output\":\"SENTINEL_OUTPUT exit 0 tests passed\"}}\n", request)
			events, reason := projectRecords(context.Background(), []byte(raw), 80, time.Now(), "main", "", nil)
			if reason != "" || len(events) != 3 || events[0].Kind != activity.ToolRequest || events[1].Kind != activity.ToolResponse || events[0].Label != tc.category || events[1].Label != tc.category || events[0].OccurredAt == nil || events[1].OccurredAt != nil {
				t.Fatalf("unexpected projection: %#v %s", events, reason)
			}
			encoded, _ := json.Marshal(events)
			for _, secret := range []string{"SENTINEL", "main", tc.name, "tests passed"} {
				if secret != tc.category && strings.Contains(string(encoded), secret) {
					t.Fatalf("raw content leaked: %s", encoded)
				}
			}
			for _, event := range events {
				if event.Operation != "" || event.Phase != "" || event.Result != nil || event.ActionID != "" || event.ActorRef != "" || event.TurnID != "" {
					t.Fatal("invented action evidence")
				}
			}
		})
	}
}

func TestLatestBoundAndUnsupportedRecords(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&input, "{\"type\":\"response_item\",\"payload\":{\"type\":\"function_call\",\"name\":\"exec\"}}\n")
	}
	input.WriteString(`{"type":"response_item","payload":{"type":"function_call","name":"exec","name":"exec_command"}}` + "\n")
	input.WriteString(`{"type":"response_item","payload":{"type":"function_call_output","call_id":"unmatched"}}` + "\n")
	input.WriteString(`{"type":"event_msg","payload":{"type":"exec_command_end","exit_code":0}}` + "\n")
	input.WriteString(strings.Repeat("x", maxRecord+1) + "\n")
	input.WriteString(`{"type":"response_item"`)
	events, reason := projectRecords(context.Background(), []byte(input.String()), 0, time.Now(), "main", "", nil)
	if reason != "" || len(events) > activity.MaxEvents || len(events) < 490 || events[len(events)-1].Kind != activity.Gap || events[len(events)-2].Kind != activity.ToolResponse || events[len(events)-2].Label != "other" {
		t.Fatalf("limit/coverage broken: %d %s", len(events), reason)
	}
	if events[0].ID == "record-0" {
		t.Fatal("selected oldest records")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, reason := projectRecords(ctx, []byte(input.String()), 0, time.Now(), "main", "", nil); reason != "cancelled" {
		t.Fatal("cancellation ignored")
	}
}

func TestStructuredCodexCommandOutcome(t *testing.T) {
	const item = `{"type":"event_msg","timestamp":"2026-11-17T01:02:03Z","payload":{"type":"item_completed","thread_id":"main","item":{"type":"CommandExecution","id":"call-1","source":"agent","status":"failed","exit_code":2,"command":["SENTINEL"],"cwd":"file:///SENTINEL","aggregated_output":"SENTINEL"}}}`
	for _, tc := range []struct {
		name, from, to string
		want           int
	}{
		{name: "failed", want: 2},
		{name: "unified execution", from: `"agent"`, to: `"unified_exec_startup"`, want: 2},
		{name: "succeeded", from: `"failed","exit_code":2`, to: `"completed","exit_code":0`},
		{name: "other thread", from: `"main"`, to: `"side"`, want: -1},
		{name: "user command", from: `"agent"`, to: `"user_shell"`, want: -1},
		{name: "process interaction", from: `"agent"`, to: `"unified_exec_interaction"`, want: -1},
		{name: "rejected launch", from: `"failed"`, to: `"declined"`, want: -1},
		{name: "no status", from: `"failed"`, to: `null`, want: -1},
		{name: "no exit", from: `"exit_code":2`, to: `"exit_code":null`, want: -1},
		{name: "startup error sentinel", from: `"exit_code":2`, to: `"exit_code":-1`, want: -1},
		{name: "conflicting status", from: `"exit_code":2`, to: `"exit_code":0`, want: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := strings.Replace(item, tc.from, tc.to, 1)
			var descriptors topicRecords
			events, reason := projectRecords(t.Context(), []byte(line+"\n"+line+"\n"), 0, time.Now(), "main", "/code/side-project", &descriptors)
			if reason != "" || len(descriptors.events) != 0 || len(events) == 0 || events[len(events)-1].Kind != activity.Gap {
				t.Fatalf("unexpected projection: %+v (%s)", events, reason)
			}
			if tc.want < 0 && len(events) == 1 {
				return
			}
			if len(events) != 2 || tc.want < 0 {
				t.Fatalf("unexpected event count: %+v", events)
			}
			event := events[0]
			if event.Kind != activity.Action || event.Operation != activity.Command || event.Phase != activity.Finished ||
				event.OccurredAt == nil || event.Result == nil || event.Result.ExitCode == nil || *event.Result.ExitCode != tc.want {
				t.Fatalf("unexpected command outcome: %+v", event)
			}
			encoded, err := json.Marshal(event)
			if err != nil || strings.Contains(string(encoded), "SENTINEL") || strings.Contains(string(encoded), "call-1") {
				t.Fatalf("unprojected command metadata: %q (%v)", encoded, err)
			}
		})
	}
}

func TestStructuredCodexFileChangeKeepsOnlyTheEditObservation(t *testing.T) {
	const request = `{"type":"response_item","payload":{"type":"function_call","name":"functions.exec","call_id":"call-1","arguments":"SENTINEL_CODE"}}`
	const direct = `{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"call-2","input":"SENTINEL_PATCH"}}`
	const completion = `{"type":"event_msg","timestamp":"2026-11-17T01:02:03Z","payload":{"type":"item_completed","thread_id":"main","turn_id":"turn-1","item":{"type":"FileChange","id":"call-1","changes":{"/code/side-project/private.go":{"type":"update","unified_diff":"SENTINEL_DIFF"}},"status":"completed","stdout":"SENTINEL_OUTPUT"}}}`
	raw := strings.Join([]string{
		request, completion, completion,
		direct, direct, strings.Replace(completion, `"id":"call-1"`, `"id":"call-2"`, 1),
		strings.NewReplacer(`"id":"call-1"`, `"id":"call-3"`, `"thread_id":"main"`, `"thread_id":"side"`).Replace(completion),
		strings.NewReplacer(`"id":"call-1"`, `"id":"call-4"`, `"type":"FileChange"`, `"type":"AgentMessage"`).Replace(completion),
		strings.NewReplacer(`"id":"call-1"`, `"id":"call-5"`, `"thread_id":"main"`, `"thread_id":null`).Replace(completion),
		"",
	}, "\n")
	var descriptors topicRecords
	events, reason := projectRecords(t.Context(), []byte(raw), 0, time.Now(), "main", "/code/side-project", &descriptors)
	if reason != "" || len(events) != 5 || events[0].Label != "code_unclassified" ||
		events[1].Kind != activity.ToolResponse || events[1].Label != "edit" || events[1].OccurredAt == nil ||
		events[1].Result != nil || events[1].Phase != "" || events[2].Kind != activity.ToolRequest ||
		events[3].Kind != activity.ToolRequest || events[4].Kind != activity.Gap {
		t.Fatalf("unexpected category, pairing or outcome: %+v (%s)", events, reason)
	}
	if len(descriptors.events) != 2 || descriptors.events[0].Label != "edit" || descriptors.events[1].Label != "edit" {
		t.Fatalf("structured outcome reached topic input: %+v", descriptors.events)
	}
	encoded, err := json.Marshal(events)
	if err != nil || strings.Contains(string(encoded), "SENTINEL") || strings.Contains(string(encoded), "private.go") ||
		strings.Contains(string(encoded), "call-1") || strings.Contains(string(encoded), "completed") {
		t.Fatalf("unprojected metadata: %q (%v)", encoded, err)
	}
}

func TestStructuredCodexSubagentLifecycleStaysWithinTheCaller(t *testing.T) {
	const event = `{"type":"event_msg","timestamp":"2026-11-17T01:02:03Z","payload":{"type":"item_completed","thread_id":"main","turn_id":"SENTINEL_TURN","item":{"type":"SubAgentActivity","id":"SENTINEL_ITEM","kind":"started","agent_thread_id":"SENTINEL_CHILD","agent_path":"/root/SENTINEL_NAME","model":"SENTINEL_MODEL","reasoning_effort":"high"}}}`
	for _, tc := range []struct{ kind, change, replacement, want string }{
		{kind: "started", want: "started"},
		{kind: "interacted", want: "interacted"},
		{kind: "interrupted", want: "interrupted"},
		{kind: "completed", want: "completed"},
		{kind: "unknown"},
		{kind: "started", change: `"thread_id":"main"`, replacement: `"thread_id":"side"`},
		{kind: "started", change: `"agent_thread_id":"SENTINEL_CHILD"`, replacement: `"agent_thread_id":"main"`},
		{kind: "started", change: `"agent_thread_id":"SENTINEL_CHILD"`, replacement: `"agent_thread_id":null`},
		{kind: "started", change: `"turn_id":"SENTINEL_TURN"`, replacement: `"turn_id":null`},
	} {
		raw := strings.Replace(event, `"kind":"started"`, `"kind":"`+tc.kind+`"`, 1)
		if tc.change != "" {
			raw = strings.Replace(raw, tc.change, tc.replacement, 1)
		}
		var descriptors topicRecords
		rows, reason := projectRecords(t.Context(), []byte(raw+"\n"+raw+"\n"), 0, time.Now(), "main", "/code/side-project", &descriptors)
		if tc.want == "" {
			if reason != "" || len(rows) != 1 || rows[0].Kind != activity.Gap {
				t.Fatalf("unexpected acceptance for %s/%s: %+v (%s)", tc.kind, tc.change, rows, reason)
			}
			continue
		}
		if reason != "" || len(rows) != 2 || rows[0].Kind != activity.AgentLifecycle || rows[0].Label != tc.want || rows[0].OccurredAt == nil || rows[1].Kind != activity.Gap {
			t.Fatalf("unexpected %s projection: %+v (%s)", tc.kind, rows, reason)
		}
		encoded, err := json.Marshal(rows)
		if err != nil || strings.Contains(string(encoded), "SENTINEL") || rows[0].Result != nil || len(descriptors.events) != 0 {
			t.Fatalf("unexpected content or outcome: %q (%v)", encoded, err)
		}
	}
	completion := strings.Replace(event, `"kind":"started"`, `"kind":"completed"`, 1)
	laterTurn := strings.Replace(event, `"turn_id":"SENTINEL_TURN"`, `"turn_id":"SENTINEL_TURN_2"`, 1)
	rows, reason := projectRecords(t.Context(), []byte(strings.Join([]string{event, event, completion, laterTurn, ""}, "\n")), 0, time.Now(), "main", "", nil)
	if reason != "" || len(rows) != 4 || rows[0].Label != "started" || rows[1].Label != "completed" || rows[2].Label != "started" {
		t.Fatalf("distinct notices sharing an item ID were lost: %+v (%s)", rows, reason)
	}
}
