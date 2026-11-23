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
			events, reason := projectRecords(context.Background(), []byte(raw), 80, time.Now(), "", nil)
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
	events, reason := projectRecords(context.Background(), []byte(input.String()), 0, time.Now(), "", nil)
	if reason != "" || len(events) > activity.MaxEvents || len(events) < 490 || events[len(events)-1].Kind != activity.Gap || events[len(events)-2].Kind != activity.ToolResponse || events[len(events)-2].Label != "other" {
		t.Fatalf("limit/coverage broken: %d %s", len(events), reason)
	}
	if events[0].ID == "record-0" {
		t.Fatal("selected oldest records")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, reason := projectRecords(ctx, []byte(input.String()), 0, time.Now(), "", nil); reason != "cancelled" {
		t.Fatal("cancellation ignored")
	}
}
