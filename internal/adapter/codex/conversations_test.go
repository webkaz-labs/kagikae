package codex

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// conversationScript is a Codex that expects a start and then each request of steps,
// which alternate with the lines that answer them.
func conversationScript(steps ...string) string {
	script := `#!/bin/sh
printf '%s\n' "$@" > argv
env > env
expect() {
    IFS= read -r request && [ "$request" = "$1" ] || exit 82
}
expect '{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}'
` + replyLine(`"id":1`, "initialize_result", loginInitializeResult) + `
expect '{"method":"initialized"}'
`
	for i := 0; i < len(steps); i += 2 {
		script += fmt.Sprintf("expect '{\"id\":%d,%s}'\n%s\n", i/2+2, steps[i], steps[i+1])
	}
	return script
}

func indexRead(id string) string {
	return `"method":"thread/read","params":{"includeTurns":false,"threadId":"` + id + `"}`
}

func indexName(id, name string) string {
	return `"method":"thread/name/set","params":{"name":"` + name + `","threadId":"` + id + `"}`
}

func failureLine(id, code string) string {
	return unvalidatedLine(`{"id":` + id + `,"error":{"code":` + code + `,"message":"PRIVATE"}}`)
}

// longLine prints one frame over the limit.
func longLine(head, tail string) string {
	return "printf '%s' '" + head + `'; head -c 1500000 /dev/zero | tr '\0' x; printf '%s\n' '` + tail + "'"
}

func conversationFixture(t *testing.T, script string) ConversationIndexer {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return ConversationIndexer{Binary: binary, Dir: dir, Env: []string{"HOME=" + dir, "CODEX_HOME=" + dir, "PATH=/usr/bin:/bin"}}
}

const (
	readUnnamed = `{"thread":{"name":null}}`
	readNamed   = `{"thread":{"name":"kept"}}`
	listedPage  = `{"data":[{"id":"` + threadB + `","name":null}],"nextCursor":null}`
)

func TestIndexConversations(t *testing.T) {
	for _, tc := range []struct {
		name    string
		threads map[string]string
		steps   []string
		want    IndexedConversations
		lost    bool
	}{
		{
			name: "names", threads: map[string]string{threadA: `it is "A"`, threadB: "older", threadC: ""},
			steps: []string{
				indexRead(threadA), replyLine(`"id":2`, "thread_read_result", readUnnamed),
				indexName(threadA, `it is \"A\"`), unvalidatedLine(`{"id":3,"result":{}}`),
				indexRead(threadB), replyLine(`"id":4`, "thread_read_result", readNamed),
				indexRead(threadC), replyLine(`"id":5`, "thread_read_result", readUnnamed),
			},
			want: IndexedConversations{Done: []string{threadA, threadB, threadC}},
		},
		{
			name: "requests Codex refuses", threads: map[string]string{threadA: "a", threadB: "archived"},
			steps: []string{
				indexRead(threadA), failureLine("2", "-32600"),
				indexRead(threadB), replyLine(`"id":3`, "thread_read_result", readUnnamed),
				indexName(threadB, "archived"), failureLine("4", "-32600"),
			},
			want: IndexedConversations{Done: []string{threadA, threadB}, Unread: 1, Unnamed: 1},
		},
		{
			name: "failures of the moment", threads: map[string]string{threadA: "", threadB: "b", threadC: ""},
			steps: []string{
				indexRead(threadA), failureLine("2", "-32603"),
				indexRead(threadB), replyLine(`"id":3`, "thread_read_result", readUnnamed),
				indexName(threadB, "b"), failureLine("4", "-32603"),
				indexRead(threadC), replyLine(`"id":5`, "thread_read_result", readUnnamed),
			},
			want: IndexedConversations{Done: []string{threadC}, Failed: []string{threadA, threadB}},
		},
		{
			name: "answers that are too long", threads: map[string]string{threadA: "a", threadB: "", threadC: ""},
			steps: []string{
				indexRead(threadA), longLine(`{"id":2,"result":{"thread":{"preview":"`, `"}}}`),
				indexRead(threadB), longLine(`{"method":"a/notice","params":{"text":"`, `"}}`) + "\n" + replyLine(`"id":3`, "thread_read_result", readUnnamed),
				indexRead(threadC), replyLine(`"id":4`, "thread_read_result", readUnnamed),
			},
			want: IndexedConversations{Done: []string{threadA, threadB, threadC}, Unnamed: 1},
		},
		{
			name: "Codex ends early", threads: map[string]string{threadA: "", threadB: "", threadC: ""},
			steps: []string{
				indexRead(threadA), replyLine(`"id":2`, "thread_read_result", readUnnamed),
				indexRead(threadB), "exit 0",
			},
			want: IndexedConversations{Done: []string{threadA}, Failed: []string{threadB}}, lost: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			indexer := conversationFixture(t, conversationScript(tc.steps...))
			got, err := indexer.Index(t.Context(), `/a "b"/c`, slices.Sorted(maps.Keys(tc.threads)), tc.threads)
			if !reflect.DeepEqual(got, tc.want) || (err != nil) != tc.lost || err != nil && strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("result = %+v, %v", got, err)
			}
			argv, err := os.ReadFile(filepath.Join(indexer.Dir, "argv"))
			// Without its plugins off, Codex connects to github.com and chatgpt.com.
			if want := "app-server\n--listen\nstdio://\n-c\nanalytics.enabled=false\n-c\nfeatures.plugins=false\n-c\ncli_auth_credentials_store=\"file\"\n-c\nfeatures.secret_auth_storage=false\n-c\nsqlite_home = \"/a \\\"b\\\"/c\"\n"; err != nil || string(argv) != want {
				t.Errorf("argv = %q, %v", argv, err)
			}
		})
	}
}

func TestListConversations(t *testing.T) {
	request := func(archived, cursor, limit string) string {
		return `"method":"thread/list","params":{"archived":` + archived + cursor + `,"limit":` + limit + `,"modelProviders":[],"sourceKinds":["cli","vscode","exec","appServer","unknown"],"useStateDbOnly":true}`
	}
	first := replyLine(`"id":2`, "thread_list_result", `{"data":[{"id":"`+threadA+`","name":"a"}],"nextCursor":"next"}`)
	const next = `,"cursor":"next"`
	last := func(id string) []string {
		return []string{request("true", "", "100"), replyLine(`"id":`+id, "thread_list_result", `{"data":[{"id":"`+threadC+`","name":null}],"nextCursor":null}`)}
	}
	for _, tc := range []struct {
		name  string
		at    ListPosition
		steps []string
		want  map[string]string
		end   ListPosition
		fails bool
	}{
		{"pages", ListPosition{}, append([]string{
			request("false", "", "100"), first,
			request("false", next, "100"), replyLine(`"id":3`, "thread_list_result", listedPage),
		}, last("4")...), map[string]string{threadA: "a", threadB: "", threadC: ""}, ListPosition{Archived: true}, false},
		{"a failure", ListPosition{}, []string{
			request("false", "", "100"), first, request("false", next, "100"), failureLine("3", "-32603"),
		}, map[string]string{threadA: "a"}, ListPosition{Cursor: "next"}, true},
		{"from where the last call ended", ListPosition{Cursor: "next"}, append([]string{
			request("false", next, "100"), replyLine(`"id":2`, "thread_list_result", listedPage),
		}, last("3")...), map[string]string{threadB: "", threadC: ""}, ListPosition{Archived: true}, false},
		{"from a place Codex does not know", ListPosition{Archived: true, Cursor: "next"}, append([]string{
			request("true", next, "100"), failureLine("2", "-32600"),
			request("false", "", "100"), replyLine(`"id":3`, "thread_list_result", listedPage),
		}, last("4")...), map[string]string{threadB: "", threadC: ""}, ListPosition{Archived: true}, false},
		{"a page that is too long", ListPosition{}, append([]string{
			request("false", "", "100"), longLine(`{"id":2,"result":{"data":[{"preview":"`, `"}]}}`),
			request("false", "", "10"), replyLine(`"id":3`, "thread_list_result", listedPage),
		}, last("4")...), map[string]string{threadB: "", threadC: ""}, ListPosition{Archived: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, at := map[string]string{}, tc.at
			err := conversationFixture(t, conversationScript(tc.steps...)).List(t.Context(), "/databases", &at, got)
			if !reflect.DeepEqual(got, tc.want) || (err != nil) != tc.fails || at != tc.end {
				t.Errorf("threads = %v, at %+v, %v", got, at, err)
			}
		})
	}
}
