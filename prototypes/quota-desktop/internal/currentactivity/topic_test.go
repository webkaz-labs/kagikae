package currentactivity

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func TestCurrentTopicTargetsAreExplicitAndSafe(t *testing.T) {
	const root = "/code/side-project"
	const approvedExample = "internal/overview/session_detail.go"
	read := func(arguments string) map[string]any {
		return map[string]any{"type": "function_call", "arguments": arguments}
	}
	patch := func(value string) map[string]any {
		return map[string]any{"type": "custom_tool_call", "input": value}
	}
	for _, tc := range []struct {
		name, tool, root string
		payload          map[string]any
		want             string
	}{
		{"approved path", "functions.read_file", root, read(`{"file_path":"internal/overview/session_detail.go","offset":0}`), approvedExample},
		{"contained absolute", "read_file", root, read(`{"path":"/code/side-project/internal/overview/session_detail.go"}`), approvedExample},
		{"no anchor", "read_file", "", read(`{"path":"internal/overview/session_detail.go"}`), ""},
		{"whole filesystem is no anchor", "read_file", "/", read(`{"path":"internal/overview/session_detail.go"}`), ""},
		{"noncanonical anchor", "read_file", "/code/../side-project", read(`{"path":"internal/overview/session_detail.go"}`), ""},
		{"confusable anchor", "read_file", root + "\u200d", read(`{"path":"internal/overview/session_detail.go"}`), ""},
		{"prefix sibling", "read_file", root, read(`{"path":"/code/side-project-alt/other.go"}`), ""},
		{"root as target", "read_file", root, read(`{"path":"/code/side-project"}`), ""},
		{"escape", "read_file", root, read(`{"path":"../alt/other.go"}`), ""},
		{"absolute dot elements", "read_file", root, read(`{"path":"/code/side-project/internal/../other.go"}`), ""},
		{"duplicate fields", "read_file", root, read(`{"path":"a.go","path":"b.go"}`), ""},
		{"two target aliases", "read_file", root, read(`{"path":"a.go","file_path":"a.go"}`), ""},
		{"workdir override", "read_file", root, read(`{"path":"other.go","workdir":"/code/alt"}`), ""},
		{"multiple targets", "read_file", root, read(`{"path":["a.go","b.go"]}`), ""},
		{"broad glob", "read_file", root, read(`{"path":"internal/*.go"}`), ""},
		{"credential basenames", "read_file", root, read(`{"path":"private/AUTH.json"}`), ""},
		{"credential subdirectory", "read_file", root, read(`{"path":"api_keys/config.json"}`), ""},
		{"dot directory", "read_file", root, read(`{"path":".aws/config"}`), ""},
		{"private extension", "read_file", root, read(`{"path":"cert/client.PEM"}`), ""},
		{"OpenSSH DSA private key", "read_file", root, read(`{"path":"keys/id_dsa"}`), ""},
		{"PuTTY private key", "read_file", root, read(`{"path":"keys/client.ppk"}`), ""},
		{"unsafe characters", "read_file", root, read(`{"path":"a\nb.go"}`), ""},
		{"shell is category only", "exec_command", root, read(`{"path":"a.go","cmd":"cat b.go"}`), ""},
		{"search is category only", "search", root, read(`{"path":"internal/overview"}`), ""},
		{"one patch header", "apply_patch", root, patch("*** Begin Patch\n*** Update File: " + approvedExample + "\n@@\n+*** Add File: SENTINEL_PATCH_CONTENT\n*** End Patch\n"), approvedExample},
		{"patch move", "apply_patch", root, patch("*** Begin Patch\n*** Update File: a.go\n*** Move to: b.go\n@@\n+body\n*** End Patch"), ""},
		{"second patch target", "apply_patch", root, patch("*** Begin Patch\n*** Add File: a.go\n+body\n*** Add File: b.go\n+body\n*** End Patch"), ""},
		{"trailing patch content", "apply_patch", root, patch("*** Begin Patch\n*** Delete File: a.go\n*** End Patch\nSENTINEL_PATCH_CONTENT"), ""},
		{"patch has no frame", "apply_patch", root, patch("*** Update File: a.go\n*** End Patch"), ""},
		{"patch wrong tool protocol", "apply_patch", root, read(`{"input":"*** Begin Patch\n*** Delete File: a.go\n*** End Patch"}`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := topicRequestTarget(tc.payload, tc.tool, tc.root); got != tc.want {
				t.Fatalf("projected target %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCurrentTopicUsesRecentRequestsAndFixedLabels(t *testing.T) {
	var raw strings.Builder
	for index := range 16 {
		arguments := fmt.Sprintf(`{"path":"path-%d.go"}`, index)
		switch index {
		case 14:
			arguments = "{}"
		case 15:
			arguments = `{"path":"read"}`
		}
		request := map[string]any{
			"type": "function_call", "name": "read_file", "call_id": "SENTINEL_CALL",
			"arguments": arguments,
		}
		if index == 15 {
			request["namespace"] = "functions"
		}
		payload, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&raw, "{\"type\":\"response_item\",\"payload\":%s}\n", payload)
	}
	raw.WriteString(`{"type":"response_item","timestamp":"2026-11-17T01:02:03Z","payload":{"type":"function_call","name":"exec_command","arguments":"SENTINEL_SHELL"}}` + "\n")
	raw.WriteString(`{"type":"response_item","payload":{"type":"function_call_output","name":"read_file","call_id":"SENTINEL_CALL","output":"SENTINEL_OUTPUT"}}` + "\n")
	raw.WriteString(`{"type":"response_item","payload":{"type":"function_call","name":"functions.exec","arguments":"SENTINEL_CODE"}}` + "\n")
	raw.WriteString(`{"type":"response_item","payload":{"type":"function_call","name":"read_file","namespace":[],"arguments":"{\"path\":\"SENTINEL_PRIVATE.go\"}"}}` + "\n")
	raw.WriteString(`{"type":"response_item","payload":{"type":"function_call","name":"collaboration.spawn_agent"}}` + "\n")
	var descriptors topicRecords
	_, reason := projectRecords(t.Context(), []byte(raw.String()), 0, time.Now(), "main", "/code/side-project", &descriptors)
	input := descriptors.input()
	want := []topic.Event{
		{ID: "action-1", Kind: "read", Label: "path-5.go"},
		{ID: "action-2", Kind: "read", Label: "path-6.go"},
		{ID: "action-3", Kind: "read", Label: "path-7.go"},
		{ID: "action-4", Kind: "read", Label: "path-8.go"},
		{ID: "action-5", Kind: "read", Label: "path-9.go"},
		{ID: "action-6", Kind: "read", Label: "path-10.go"},
		{ID: "action-7", Kind: "read", Label: "path-11.go"},
		{ID: "action-8", Kind: "read", Label: "path-12.go"},
		{ID: "action-9", Kind: "read", Label: "path-13.go"},
		{ID: "action-10", Kind: "read", Label: "read"},
		{ID: "action-11", Kind: "read", Label: "./read"},
		{ID: "action-12", Kind: "command", Label: "command"},
	}
	if reason != "" || !slices.Equal(input.Events, want) {
		t.Fatalf("unexpected input descriptor projection: %+v, %q", input, reason)
	}
	if _, err := topic.Encode(input); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentLunaIncludesMixedOperationsInRecordOrder(t *testing.T) {
	raw := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"function_call","name":"read_file","call_id":"read-1","arguments":"{\"path\":\"internal/overview/session_detail.go\"}"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","thread_id":"main","item":{"type":"FileChange","id":"edit-1"}}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"edit-1","input":"SENTINEL_PATCH"}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"exec-1","arguments":"SENTINEL_COMMAND"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","thread_id":"main","item":{"type":"CommandExecution","id":"exec-1","source":"agent","status":"completed","exit_code":0}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","thread_id":"main","item":{"type":"CommandExecution","id":"exec-2","source":"agent","status":"failed","exit_code":1}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","thread_id":"side","item":{"type":"FileChange","id":"edit-2"}}}`,
		"",
	}, "\n")
	descriptors := topicRecords{skipLocal: true, lunaEnabled: true}
	_, reason := projectRecords(t.Context(), []byte(raw), 0, time.Now(), "main", "/code/side-project", &descriptors)
	want := []topic.Operation{
		{ID: "action-1", Kind: "read"},
		{ID: "action-2", Kind: "edit"},
		{ID: "action-3", Kind: "command"},
		{ID: "action-4", Kind: "command"},
	}
	if got := descriptors.lunaOperations(); reason != "" || !slices.Equal(got, want) || len(descriptors.input().Events) != 0 {
		t.Fatalf("unexpected operation projection: %v, reason=%q", got, reason)
	}
}
