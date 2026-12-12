package codex

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const herdrReply = `{"id":"cli:pane:current","result":{"type":"pane_current","pane":{"agent":"codex","agent_session":{"source":"herdr:codex","agent":"codex","kind":"id","value":"main"},"agent_status":"working","cwd":"/code/side-project","title":"PRIVATE","tokens":{"private":"PRIVATE"},"terminal_title":"PRIVATE"}}}`

func TestHerdrSessionProjection(t *testing.T) {
	now := time.Date(2026, 11, 17, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct{ status, want, state string }{
		{"working", "working", "available"},
		{"idle", "idle", "available"},
		{"blocked", "blocked", "available"},
		{"done", "done", "available"},
		{"unknown", "unknown", "available"},
		{"future", "unknown", "partial"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			calls := 0
			query := func(ctx context.Context, dir, name string, args ...string) (string, int) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 2*time.Second || dir != herdrDir || name != "herdr" || !reflect.DeepEqual(args, []string{"pane", "current", "--current"}) {
					t.Fatal("query contract changed", name, args)
				}
				return strings.Replace(herdrReply, `"working"`, `"`+tc.status+`"`, 1), 0
			}
			got := ObserveHerdrSessions(t.Context(), query, herdrDir, "main", now)
			if got.State != tc.state || got.ObservedAt != now || calls != 1 || len(got.Sessions) != 1 || got.Sessions[0].HerdrStatus != tc.want || got.Sessions[0].CWD != "/code/side-project" {
				t.Fatal("unexpected projection", got)
			}
			raw, _ := json.Marshal(got)
			if strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "thread_id") || strings.Contains(string(raw), "active_flags") {
				t.Fatal("unsafe or conflated metadata", string(raw))
			}
		})
	}
}

func TestHerdrSessionRejectsReplacementAndUnsafeReplies(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"type", `"pane_current"`, `"pane_info"`},
		{"pane agent", `"agent":"codex"`, `"agent":"claude"`},
		{"reference agent", `"source":"herdr:codex","agent":"codex"`, `"source":"herdr:codex","agent":"claude"`},
		{"reference source", `"herdr:codex"`, `"other"`},
		{"path reference", `"kind":"id"`, `"kind":"path"`},
		{"replacement", `"value":"main"`, `"value":"side"`},
		{"missing reference", `"agent_session":{`, `"other":{`},
		{"missing status", `"agent_status"`, `"other_status"`},
		{"empty status", `"working"`, `""`},
		{"status injection", `"working"`, `"working\nPRIVATE"`},
		{"relative cwd", `"/code/side-project"`, `"PRIVATE"`},
		{"unclean cwd", `"/code/side-project"`, `"/code/../PRIVATE"`},
		{"cwd injection", `"/code/side-project"`, `"/code/PRIVATE\u001b"`},
		{"cwd format", `"/code/side-project"`, `"/code/PRIVATE\u200b"`},
		{"cwd bound", `/code/side-project`, "/" + strings.Repeat("a", 4096)},
		{"invalid utf8", `/code/side-project`, "/code/\xff"},
		{"missing pane", `"pane":`, `"other_pane":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := func(context.Context, string, string, ...string) (string, int) {
				return strings.Replace(herdrReply, tc.old, tc.replacement, 1), 0
			}
			got := ObserveHerdrSessions(t.Context(), query, herdrDir, "main", time.Now())
			if got.State != constants.SessionUnavailable || got.Sessions == nil || len(got.Sessions) != 0 {
				t.Fatal("unsafe reply accepted", got)
			}
		})
	}
	for _, raw := range []string{"null", "{}", herdrReply + " {}", strings.Repeat(" ", runner.QueryMaxOutput+1), `{"error":{"message":"PRIVATE"}}`} {
		got := ObserveHerdrSessions(t.Context(), func(context.Context, string, string, ...string) (string, int) { return raw, 0 }, herdrDir, "main", time.Now())
		if got.State != constants.SessionUnavailable || len(got.Sessions) != 0 {
			t.Fatal("malformed reply accepted")
		}
	}
	for _, cwd := range []string{`"cwd":null`, `"unused_cwd":"PRIVATE"`} {
		got := ObserveHerdrSessions(t.Context(), func(context.Context, string, string, ...string) (string, int) {
			return strings.Replace(herdrReply, `"cwd":"/code/side-project"`, cwd, 1), 0
		}, herdrDir, "main", time.Now())
		if got.State != constants.SessionAvailable || got.Sessions[0].CWD != "" {
			t.Fatal("optional cwd rejected", got)
		}
	}
}

func TestHerdrCallerContext(t *testing.T) {
	base := map[string]string{"HERDR_ENV": "1", "HERDR_PANE_ID": "w1:p1", "HERDR_SOCKET_PATH": "/tmp/herdr.sock", "CODEX_SESSION_ID": "main"}
	for _, tc := range []struct{ key, value string }{
		{"HERDR_ENV", ""},
		{"HERDR_ENV", "0"},
		{"HERDR_PANE_ID", ""},
		{"HERDR_PANE_ID", "w1:p1\n"},
		{"HERDR_PANE_ID", "../pane"},
		{"HERDR_PANE_ID", strings.Repeat("a", 129)},
		{"HERDR_SOCKET_PATH", ""},
		{"HERDR_SOCKET_PATH", "herdr.sock"},
		{"HERDR_SOCKET_PATH", "/tmp/../herdr.sock"},
		{"HERDR_SOCKET_PATH", "/tmp/\x1b.sock"},
		{"CODEX_SESSION_ID", ""},
		{"CODEX_SESSION_ID", "../main"},
	} {
		if _, _, ok := HerdrCallerContext(func(k string) string {
			if k == tc.key {
				return tc.value
			}
			return base[k]
		}); ok {
			t.Fatal("invalid caller context accepted", tc.key)
		}
	}
	if id, socket, ok := HerdrCallerContext(func(k string) string { return base[k] }); !ok || id != "main" || socket != "/tmp/herdr.sock" {
		t.Fatal("valid inherited context refused")
	}
}

// herdrDir is the caller's working directory the query runs herdr in.
const herdrDir = "/code/main-app"

func TestHerdrQueryFailureAndCancellation(t *testing.T) {
	for _, id := range []string{"", "unsafe/id"} {
		got := ObserveHerdrSessions(t.Context(), func(context.Context, string, string, ...string) (string, int) {
			t.Fatal("invalid expected ID queried")
			return "", 0
		}, herdrDir, id, time.Now())
		if got.State != constants.SessionUnavailable {
			t.Fatal(got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, id := range []string{"", "unsafe/id", "main"} {
		got := ObserveHerdrSessions(ctx, func(context.Context, string, string, ...string) (string, int) {
			t.Fatal("query after cancellation")
			return "", 0
		}, herdrDir, id, time.Now())
		if got.State != constants.SessionUnavailable {
			t.Fatal(got)
		}
	}
	for _, code := range []int{1, -1} {
		got := ObserveHerdrSessions(t.Context(), func(context.Context, string, string, ...string) (string, int) { return herdrReply, code }, herdrDir, "main", time.Now())
		if got.State != constants.SessionUnavailable || len(got.Sessions) != 0 {
			t.Fatal(got)
		}
	}
}
