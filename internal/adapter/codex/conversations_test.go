package codex

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	threadA = "11111111-1111-4111-8111-111111111111"
	threadB = "22222222-2222-4222-8222-222222222222"
	threadC = "33333333-3333-4333-8333-333333333333"
	threadD = "44444444-4444-4444-8444-444444444444"
)

func TestRolloutThread(t *testing.T) {
	const start = "rollout-2026-12-23T01-02-03-"
	for name, want := range map[string]string{
		start + threadA + ".jsonl":                     threadA,
		start + threadA + ".jsonl.zst":                 threadA,
		start + threadA + "_" + threadB + ".jsonl":     threadA,
		start + threadA + "_" + threadB + ".jsonl.zst": threadA,
		start + threadA + ".jsonl.tmp":                 "",
		start + threadA + "_" + threadB[:8] + ".jsonl": "",
		start + "note.jsonl":                           "",
		threadA + ".jsonl":                             "",
		"rollout-" + threadA + ".jsonl":                "",
		"x" + start + threadA + ".jsonl":               "",
	} {
		if got, ok := RolloutThread(name); got != want || ok != (want != "") {
			t.Errorf("RolloutThread(%q) = %q, %t", name, got, ok)
		}
	}
}

func TestThreadNames(t *testing.T) {
	got, err := ThreadNames(strings.NewReader(`{"id":"a","thread_name":"first","updated_at":"2026-12-23T00:00:00Z"}
{"id":"b","thread_name":"gone"}
not a line of Codex
{"id":"a","thread_name":"second"}
{"id":"b","thread_name":""}
`))
	if err != nil || !reflect.DeepEqual(got, map[string]string{"a": "second"}) {
		t.Errorf("names = %v, %v", got, err)
	}
}

// indexFixture knows threadA without a name, threadB with one, no threadC, and
// takes no name for threadD.
var indexFixture = `#!/bin/sh
printf '%s\n' "$@" > argv
env > env
expect() {
    IFS= read -r request && [ "$request" = "$1" ] || exit 82
}
expect '{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}'
` + replyLine(`"id":1`, "initialize_result", loginInitializeResult) + `
expect '{"method":"initialized"}'
expect '{"id":2,"method":"thread/read","params":{"includeTurns":false,"threadId":"` + threadA + `"}}'
` + replyLine(`"id":2`, "thread_read_result", `{"thread":{"name":null}}`) + `
expect '{"id":3,"method":"thread/name/set","params":{"name":"it is \"A\"","threadId":"` + threadA + `"}}'
` + unvalidatedLine(`{"id":3,"result":{}}`) + `
expect '{"id":4,"method":"thread/read","params":{"includeTurns":false,"threadId":"` + threadB + `"}}'
` + replyLine(`"id":4`, "thread_read_result", `{"thread":{"name":"kept"}}`) + `
expect '{"id":5,"method":"thread/read","params":{"includeTurns":false,"threadId":"` + threadC + `"}}'
` + unvalidatedLine(`{"id":5,"error":{"code":-32600,"message":"PRIVATE"}}`) + `
[ -e stop ] && exit 0
expect '{"id":6,"method":"thread/read","params":{"includeTurns":false,"threadId":"` + threadD + `"}}'
` + replyLine(`"id":6`, "thread_read_result", `{"thread":{"name":null}}`) + `
expect '{"id":7,"method":"thread/name/set","params":{"name":"archived","threadId":"` + threadD + `"}}'
` + unvalidatedLine(`{"id":7,"error":{"code":-32600,"message":"PRIVATE"}}`) + `
`

func TestIndexConversations(t *testing.T) {
	threads := map[string]string{threadA: `it is "A"`, threadB: "older", threadC: "c", threadD: "archived"}
	for _, tc := range []struct {
		name  string
		stops bool
		want  IndexedConversations
	}{
		{name: "all", want: IndexedConversations{Done: []string{threadA, threadB, threadC, threadD}, Unread: 1, Unnamed: 1}},
		{name: "Codex ends early", stops: true, want: IndexedConversations{Done: []string{threadA, threadB, threadC}, Unread: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(t.TempDir(), "codex")
			if err := os.WriteFile(binary, []byte(indexFixture), 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.stops {
				if err := os.WriteFile(filepath.Join(dir, "stop"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := IndexConversations(t.Context(), binary, dir, []string{"HOME=" + dir, "CODEX_HOME=" + dir, "PATH=/usr/bin:/bin"}, `/a "b"/c`, threads)
			if !reflect.DeepEqual(got, tc.want) || (err != nil) != tc.stops || err != nil && strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("result = %+v, %v", got, err)
			}
			argv, err := os.ReadFile(filepath.Join(dir, "argv"))
			if want := "app-server\n--listen\nstdio://\n-c\nanalytics.enabled=false\n-c\ncli_auth_credentials_store=\"file\"\n-c\nfeatures.secret_auth_storage=false\n-c\nsqlite_home = \"/a \\\"b\\\"/c\"\n"; err != nil || string(argv) != want {
				t.Errorf("argv = %q, %v", argv, err)
			}
		})
	}
}
