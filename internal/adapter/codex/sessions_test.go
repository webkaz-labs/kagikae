package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

const metadataCanary = "PRIVATE-PREVIEW-CANARY"

// sessionPeer checks the request allowlist and every parameter, independently
// of the observer's request builder, and never reads a real application socket.
func sessionPeer(t *testing.T, want []string, replies []string, ctx context.Context, includeParents bool) SessionObservation {
	t.Helper()
	return sessionPeerWith(t, want, replies, func(dial wsrpc.Dialer, socket string) SessionObservation {
		return ObserveSessions(ctx, dial, socket, "test", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), includeParents)
	})
}

// sessionPeerWith is sessionPeer for any observation entry point.
func sessionPeerWith(t *testing.T, want []string, replies []string, observe func(wsrpc.Dialer, string) SessionObservation) SessionObservation {
	t.Helper()
	socket, done := wsrpctest.Serve(t, func(p *wsrpctest.Peer) error {
		if err := p.Upgrade(); err != nil {
			return err
		}
		for i, w := range want {
			f, err := p.ReadFrame()
			if err != nil {
				return err
			}
			var actual, expected any
			if json.Unmarshal(f.Payload, &actual) != nil || json.Unmarshal([]byte(w), &expected) != nil || !reflect.DeepEqual(actual, expected) {
				return fmt.Errorf("request %d differs from fixed method and params", i)
			}
			if replies[i] != "" {
				if err := p.Send(wsrpctest.Text(replies[i])); err != nil {
					return err
				}
			}
		}
		// Normal closure proves the observer did not append an auth or lifecycle call.
		frame, err := p.ReadFrame()
		if err == nil && frame.Op != wsrpctest.OpClose {
			return errors.New("unexpected trailing method")
		}
		return nil
	})
	report := observe((&net.Dialer{}).DialContext, socket)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("peer did not finish")
	}
	return report
}

var sessionInitialRequests = []string{
	`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_session_observer","version":"test"}}}`,
	`{"jsonrpc":"2.0","method":"initialized"}`,
	`{"jsonrpc":"2.0","id":2,"method":"thread/loaded/list","params":{"limit":32}}`,
}

func readRequest(id int, thread string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"thread/read","params":{"threadId":%q,"includeTurns":false}}`, id, thread)
}

func TestSessionsExactDependentSequenceAndProjection(t *testing.T) {
	want := append(append([]string{}, sessionInitialRequests...), readRequest(3, "beta"), readRequest(4, "main"))
	replies := []string{
		`{"id":1,"result":{}}`, "", `{"id":2,"result":{"data":["beta","main","beta"],"nextCursor":null}}`,
		`{"id":3,"result":{"thread":{"id":"beta","sessionId":"root-session","cwd":"/code/side-project","status":{"type":"active","activeFlags":["waitingOnUserInput","waitingOnApproval","waitingOnApproval"]},"preview":"` + metadataCanary + `","name":"` + metadataCanary + `","turns":[{"secret":"` + metadataCanary + `"}]}}}`,
		`{"id":4,"result":{"thread":{"id":"main","status":{"type":"idle"}}}}`,
	}
	report := sessionPeer(t, want, replies, context.Background(), false)
	if report.State != constants.SessionAvailable || len(report.Sessions) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.Sessions[0].ThreadID != "beta" || report.Sessions[0].SessionID != "root-session" || report.Sessions[1].SessionID != "" {
		t.Fatal("ordering or distinct session identity lost")
	}
	if !reflect.DeepEqual([]string(report.Sessions[0].ActiveFlags), []string{"waiting_on_approval", "waiting_on_user_input"}) {
		t.Fatal("flags are not normalized")
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), metadataCanary) {
		t.Fatal("content escaped projection")
	}
}

func TestSessionsEmptyUnavailableUnsupportedAndPartial(t *testing.T) {
	for _, tc := range []struct {
		name, list, read, state string
		rows                    int
	}{
		{"empty", `{"data":[],"nextCursor":null}`, "", constants.SessionAvailable, 0},
		{"null-list", `null`, "", constants.SessionUnavailable, 0},
		{"missing-list", `{}`, "", constants.SessionUnavailable, 0},
		{"null-data", `{"data":null}`, "", constants.SessionUnavailable, 0},
		{"wrong-data", `{"data":[42]}`, "", constants.SessionUnavailable, 0},
		{"error", "!", "", constants.SessionUnsupported, 0},
		{"read-error", `{"data":["main"]}`, "!", constants.SessionPartial, 1},
		{"mismatched-id", `{"data":["main"]}`, `{"thread":{"id":"side","status":{"type":"idle"}}}`, constants.SessionPartial, 1},
		{"unsafe-id", `{"data":["bad/input"]}`, "", constants.SessionPartial, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := append([]string{}, sessionInitialRequests...)
			listReply := `{"id":2,"result":` + tc.list + `}`
			if tc.list == "!" {
				listReply = `{"id":2,"error":{"code":-32601,"message":"` + metadataCanary + `"}}`
			}
			replies := []string{`{"id":1,"result":{}}`, "", listReply}
			if tc.read != "" {
				want = append(want, readRequest(3, "main"))
				reply := `{"id":3,"result":` + tc.read + `}`
				if tc.read == "!" {
					reply = `{"id":3,"error":{"code":42,"message":"` + metadataCanary + `"}}`
				}
				replies = append(replies, reply)
			}
			r := sessionPeer(t, want, replies, context.Background(), false)
			if r.State != tc.state || len(r.Sessions) != tc.rows {
				t.Fatalf("state=%s rows=%d", r.State, len(r.Sessions))
			}
			if tc.rows == 1 && r.Sessions[0].Status != constants.SessionUnknown {
				t.Fatal("failure appeared healthy")
			}
		})
	}
}

func TestObserveRunningTurnsVerdict(t *testing.T) {
	statuses := map[string]string{
		"idle":        `{"type":"idle"}`,
		"systemError": `{"type":"systemError"}`,
		"notLoaded":   `{"type":"notLoaded"}`,
		"active":      `{"type":"active","activeFlags":[]}`,
		"new flag":    `{"type":"active","activeFlags":["future"]}`,
		"bad flags":   `{"type":"active","activeFlags":7}`,
		"unknown":     `{"type":"future"}`,
		// Invalid or large metadata beside a readable status.
		"bad fields": `{"type":"idle"},"cwd":"relative/../path","sessionId":"bad/id"`,
		"large":      `{"type":"idle"},"preview":"` + strings.Repeat("x", 900<<10) + `"`,
	}
	// A system error also marks a turn that is still running, so it counts as
	// stopped only when the newest turn is reported as finished.
	// Upstream rewrites a running turn of such a thread to interrupted, without a
	// completion time.
	const (
		done      = `{"data":[{"status":"completed","completedAt":100},{"status":"inProgress"}]}`
		stopped   = `{"data":[{"status":"interrupted","completedAt":100}]}`
		rewritten = `{"data":[{"status":"interrupted","completedAt":null},{"status":"completed","completedAt":100}]}`
		running   = `{"data":[{"status":"inProgress"},{"status":"completed","completedAt":100}]}`
		empty     = `{"data":[]}`
	)
	for _, tc := range []struct {
		name                   string
		threads                []string // "!" is a refused list
		turns                  string   // reply to thread/turns/list for systemError threads; "!" is an error
		wantActive, wantVerify bool
		// count is the value of core.turns.active in the reply to
		// server/diagnostics; "" leaves it out and "!" is an error, of the code
		// after it or -32601. After "|" is that of the second reply, which follows
		// any turns read without a count.
		count string
	}{
		{"idle and not loaded", []string{"idle", "notLoaded"}, "", false, true, ""},
		{"system error with finished newest turn", []string{"idle", "systemError", "notLoaded"}, done, false, true, ""},
		{"system error with interrupted newest turn", []string{"systemError"}, stopped, false, true, ""},
		{"system error with interrupted newest turn and no completion", []string{"systemError"}, rewritten, false, false, ""},
		{"system error with running newest turn", []string{"idle", "systemError"}, running, false, false, ""},
		{"system error with no turns", []string{"systemError"}, empty, false, false, ""},
		{"system error with unreadable turns", []string{"systemError"}, "!", false, false, ""},
		{"active among stopped", []string{"idle", "systemError", "active"}, done, true, true, ""},
		{"unknown among stopped", []string{"idle", "systemError", "unknown"}, done, false, false, ""},
		{"active after an unreadable thread", []string{"unknown", "active"}, "", true, true, ""},
		{"active with a new flag", []string{"new flag"}, "", true, true, ""},
		{"active with malformed flags", []string{"bad flags"}, "", true, true, ""},
		{"idle with invalid metadata", []string{"bad fields"}, "", false, true, ""},
		{"more than two MiB", []string{"large", "large", "large"}, "", false, true, ""},
		{"more threads than kae sessions lists", slices.Repeat([]string{"idle"}, 33), "", false, true, ""},
		{"thread limit", slices.Repeat([]string{"idle"}, 512), "", false, true, ""},
		{"over the thread limit", slices.Repeat([]string{"idle"}, 513), "", false, false, ""},
		{"active before the thread limit", append([]string{"active"}, slices.Repeat([]string{"idle"}, 512)...), "", true, true, ""},
		// The server's first turn can begin while the turns are read.
		{"first turn beginning after its thread was read", []string{"idle", "systemError"}, done, true, true, "|1"},
		{"count 0 after a finished turn", []string{"systemError"}, done, false, true, "|0"},
		{"count 0 after an unfinished turn", []string{"systemError"}, rewritten, false, false, "|0"},
		{"refused count after a finished turn", []string{"systemError"}, done, false, false, "|!"},
		{"negative count after a finished turn", []string{"systemError"}, done, false, false, "|-1"},
		// The server's count of running turns decides over what could not be read.
		{"count 0 over the thread limit", slices.Repeat([]string{"idle"}, 513), "", false, true, "0"},
		{"count 0 with an unreadable thread", []string{"unknown", "idle"}, "", false, true, "0"},
		{"count 0 with a system error whose turns would be refused", []string{"systemError"}, "!", false, true, "0"},
		{"count 0 with an active thread", []string{"new flag"}, "", true, true, "0"},
		{"count 0 without a thread list", []string{"!"}, "", false, false, "0"},
		{"count 1 with idle threads", []string{"idle"}, "", true, true, "1"},
		{"count 1 with a system error", []string{"systemError"}, stopped, true, true, "1"},
		{"count 1 without a thread list", []string{"!"}, "", true, true, "1"},
		{"refused count with idle threads", []string{"idle"}, "", false, true, "!"},
		{"refused count with a system error", []string{"systemError"}, rewritten, false, false, "!"},
		// Codex answers a method it does not know with -32600.
		{"unknown count method with idle threads", []string{"idle"}, "", false, true, "!-32600"},
		{"unknown count method with a finished turn", []string{"systemError"}, done, false, true, "!-32600"},
		// Any other refusal can pass, so the threads do not decide without the count.
		{"overloaded count with idle threads", []string{"idle"}, "", false, false, "!-32001"},
		{"failed count with a finished turn", []string{"systemError"}, done, false, false, "!-32603"},
		{"overloaded count with a finished turn", []string{"systemError"}, done, false, false, "!-32001"},
		{"overloaded count without a thread list", []string{"!"}, "", false, false, "!-32001"},
		{"overloaded count with an active thread", []string{"active"}, "", true, true, "!-32001"},
		{"negative count with a system error", []string{"systemError"}, rewritten, false, false, "-1"},
		{"fractional count with a system error", []string{"systemError"}, rewritten, false, false, "0.0"},
		{"text count with a system error", []string{"systemError"}, rewritten, false, false, `"0"`},
		{"count given twice with a system error", []string{"systemError"}, rewritten, false, false, `1},{"name":"core.turns.active","value":0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The peer lists 32 threads a page. The check reads 16 pages at most
			// and nothing after an active thread.
			const pageSize, pageLimit = 32, 16
			want := append([]string{}, sessionInitialRequests...)
			want[0] = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_session_observer","version":"test"},"capabilities":{"experimentalApi":true}}}`
			ids := make([]string, len(tc.threads))
			for i := range ids {
				ids[i] = fmt.Sprintf("thread-%d", i)
			}
			listReply := func(id, start int) string {
				end := min(start+pageSize, len(ids))
				list, _ := json.Marshal(ids[start:end])
				next := "null"
				if end < len(ids) {
					next = fmt.Sprintf(`"page-%d"`, end)
				}
				return fmt.Sprintf(`{"id":%d,"result":{"data":%s,"nextCursor":%s}}`, id, list, next)
			}
			replies := []string{`{"id":1,"result":{}}`, "", listReply(2, 0)}
			id, stopped := 3, false
			var systemErrors []string
			for i, kind := range tc.threads {
				if kind == "!" {
					replies[2] = `{"id":2,"error":{"code":-32000,"message":"x"}}`
					break
				}
				if i == pageSize*pageLimit {
					break
				}
				if i > 0 && i%pageSize == 0 {
					want = append(want, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"thread/loaded/list","params":{"limit":32,"cursor":"page-%d"}}`, id, i))
					replies = append(replies, listReply(id, i))
					id++
				}
				want = append(want, readRequest(id, ids[i]))
				replies = append(replies, fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":%q,"status":%s}}}`, id, ids[i], statuses[kind]))
				id++
				if strings.HasPrefix(statuses[kind], `{"type":"active"`) {
					stopped = true
					break
				}
				if kind == "systemError" {
					systemErrors = append(systemErrors, ids[i])
				}
			}
			counted := tc.count == "0" || tc.count == "1"
			addCount := func(count string) {
				gauges := `{"name":"core.threads.live","value":1}`
				if count != "" {
					gauges += `,{"name":"core.turns.active","value":` + count + `}`
				}
				reply := fmt.Sprintf(`{"id":%d,"result":{"process":{"id":1,"residentMemoryBytes":null},"gauges":[%s]}}`, id, gauges)
				if code, refused := strings.CutPrefix(count, "!"); refused {
					reply = fmt.Sprintf(`{"id":%d,"error":{"code":%s,"message":"x"}}`, id, cmp.Or(code, "-32601"))
				}
				want = append(want, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"server/diagnostics","params":{}}`, id))
				replies = append(replies, reply)
				id++
			}
			if !stopped {
				first, second, _ := strings.Cut(tc.count, "|")
				addCount(first)
				// Turns are asked for only without a usable count, and not after a
				// refusal that can pass, which is any but an unknown method's.
				code, refused := strings.CutPrefix(first, "!")
				passing := refused && !slices.Contains([]string{"", "-32600", "-32601"}, code)
				if counted || passing {
					systemErrors = nil
				}
				for _, thread := range systemErrors {
					want = append(want, turnsRequest(id, thread))
					if tc.turns == "!" {
						replies = append(replies, fmt.Sprintf(`{"id":%d,"error":{"code":-32601,"message":"x"}}`, id))
						break
					}
					replies = append(replies, fmt.Sprintf(`{"id":%d,"result":%s}`, id, tc.turns))
					id++
				}
				// Only a server that merely left the count out is asked again.
				if first == "" && len(systemErrors) > 0 && tc.turns != "!" {
					addCount(second)
				}
			}
			var observed TurnObservation
			sessionPeerWith(t, want, replies, func(dial wsrpc.Dialer, socket string) SessionObservation {
				observed = ObserveRunningTurns(context.Background(), dial, socket, "test")
				return SessionObservation{}
			})
			if observed.Active != tc.wantActive || observed.Verified != tc.wantVerify || observed.Unsupported != (tc.turns == "!" && !counted) {
				t.Fatalf("observed %+v, want active=%v verified=%v", observed, tc.wantActive, tc.wantVerify)
			}
		})
	}
}

func TestSessionsMetadataValidation(t *testing.T) {
	for _, tc := range []struct {
		name, metadata, status string
		valid                  bool
	}{
		{"null", `null`, "", false},
		{"missing", `{"thread":{"id":"main"}}`, "", false},
		{"cwd-relative", `{"thread":{"id":"main","cwd":"relative","status":{"type":"idle"}}}`, "", false},
		{"cwd-dirty", `{"thread":{"id":"main","cwd":"/code/../main","status":{"type":"idle"}}}`, "", false},
		{"cwd-control", `{"thread":{"id":"main","cwd":"/code/\u001b[31m","status":{"type":"idle"}}}`, "", false},
		{"session-id", `{"thread":{"id":"main","sessionId":"bad/id","status":{"type":"idle"}}}`, "", false},
		{"missing-flags", `{"thread":{"id":"main","status":{"type":"active"}}}`, "", false},
		{"unknown-type", `{"thread":{"id":"main","status":{"type":"future"}}}`, constants.SessionUnknown, true},
		{"unknown-flag", `{"thread":{"id":"main","status":{"type":"active","activeFlags":["future"]}}}`, constants.SessionUnknown, true},
		{"not-loaded", `{"thread":{"id":"main","status":{"type":"notLoaded"}}}`, constants.SessionNotLoaded, true},
		{"system-error", `{"thread":{"id":"main","status":{"type":"systemError"}}}`, constants.SessionSystemError, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := projectSession([]byte(tc.metadata), "main")
			if ok != tc.valid || ok && r.Status != tc.status {
				t.Fatalf("valid=%v status=%s", ok, r.Status)
			}
		})
	}
}

func TestSessionsPaginationPreservesPartialAndDetectsLoop(t *testing.T) {
	want := append(append([]string{}, sessionInitialRequests...), readRequest(3, "main"), `{"jsonrpc":"2.0","id":4,"method":"thread/loaded/list","params":{"limit":32,"cursor":"next"}}`)
	replies := []string{`{"id":1,"result":{}}`, "", `{"id":2,"result":{"data":["main"],"nextCursor":"next"}}`, `{"id":3,"error":{"code":42,"message":"ignored"}}`, `{"id":4,"result":{"data":["main"],"nextCursor":"next"}}`}
	r := sessionPeer(t, want, replies, context.Background(), false)
	if r.State != constants.SessionPartial || !r.Truncated || len(r.Sessions) != 1 {
		t.Fatalf("unexpected report: %+v", r)
	}
}

func TestSessionsThreadLimit(t *testing.T) {
	want := append([]string{}, sessionInitialRequests...)
	ids := []string{}
	replies := []string{`{"id":1,"result":{}}`, "", ""}
	for i := 0; i < 33; i++ {
		id := fmt.Sprintf("thread-%02d", i)
		ids = append(ids, id)
		if i < 32 {
			want = append(want, readRequest(i+3, id))
			replies = append(replies, fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":%q,"status":{"type":"idle"}}}}`, i+3, id))
		}
	}
	list, _ := json.Marshal(ids)
	replies[2] = `{"id":2,"result":{"data":` + string(list) + `}}`
	r := sessionPeer(t, want, replies, context.Background(), false)
	if r.State != constants.SessionPartial || !r.Truncated || len(r.Sessions) != 32 {
		t.Fatalf("limit not enforced: %+v", r)
	}
}

func TestSessionsTransportFailureAndCanceledContextRemainUnavailable(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint(canceled), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if canceled {
				cancel()
			}
			calls := 0
			report := ObserveSessions(ctx, func(ctx context.Context, network, address string) (net.Conn, error) {
				calls++
				if network != "unix" || address != "/fake/socket" {
					t.Fatal("transport scope changed")
				}
				if canceled {
					return nil, ctx.Err()
				}
				return nil, errors.New(metadataCanary)
			}, "/fake/socket", "test", time.Now(), false)
			raw, _ := json.Marshal(report)
			if report.State != constants.SessionUnavailable || report.Sessions == nil || calls != 1 || strings.Contains(string(raw), metadataCanary) {
				t.Fatal("transport failure escaped observation state")
			}
		})
	}
}

func TestSessionsPageLimitWithoutRetries(t *testing.T) {
	want := append([]string{}, sessionInitialRequests...)
	replies := []string{`{"id":1,"result":{}}`, "", `{"id":2,"result":{"data":[],"nextCursor":"page-2"}}`}
	for page := 2; page <= 4; page++ {
		want = append(want, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"thread/loaded/list","params":{"limit":32,"cursor":"page-%d"}}`, page+1, page))
		replies = append(replies, fmt.Sprintf(`{"id":%d,"result":{"data":[],"nextCursor":"page-%d"}}`, page+1, page+1))
	}
	report := sessionPeer(t, want, replies, context.Background(), false)
	if report.State != constants.SessionPartial || !report.Truncated || len(report.Sessions) != 0 {
		t.Fatal("page limit appeared healthy")
	}
}

func TestSessionsVerifiedParentRelationships(t *testing.T) {
	// The first two siblings arrive before the parent metadata on page two.
	want := append([]string{}, sessionInitialRequests...)
	replies := []string{`{"id":1,"result":{}}`, "", `{"id":2,"result":{"data":["child","side"],"nextCursor":"next"}}`}
	read := func(thread, fields string) {
		id := len(want)
		want = append(want, readRequest(id, thread))
		if fields == "" {
			replies = append(replies, fmt.Sprintf(`{"id":%d,"error":{"code":-32000}}`, id))
			return
		}
		replies = append(replies, fmt.Sprintf(`{"id":%d,"result":{"thread":{%s}}}`, id, fields))
	}
	read("child", `"id":"child","parentThreadId":"main","status":{"type":"active","activeFlags":[]},"turns":[{"text":"`+metadataCanary+`"}]`)
	read("side", `"id":"side","parentThreadId":"main","status":{"type":"idle"},"name":"`+metadataCanary+`"`)
	want = append(want, `{"jsonrpc":"2.0","id":5,"method":"thread/loaded/list","params":{"limit":32,"cursor":"next"}}`)
	replies = append(replies, `{"id":5,"result":{"data":["grandchild","main","orphan","failed","dangling","self","cycle-a","cycle-b","feeder","same-tree","mismatch","survivor","ambiguous","foreign"],"nextCursor":null}}`)
	read("grandchild", `"id":"grandchild","parentThreadId":"child","status":{"type":"idle"}`)
	read("main", `"id":"main","sessionId":"tree","status":{"type":"future-status"}`)
	read("orphan", `"id":"orphan","parentThreadId":"missing","status":{"type":"idle"}`)
	read("failed", "")
	read("dangling", `"id":"dangling","parentThreadId":"failed","status":{"type":"idle"}`)
	read("self", `"id":"self","parentThreadId":"self","status":{"type":"idle"}`)
	read("cycle-a", `"id":"cycle-a","parentThreadId":"cycle-b","status":{"type":"idle"}`)
	read("cycle-b", `"id":"cycle-b","parentThreadId":"cycle-a","status":{"type":"idle"}`)
	read("feeder", `"id":"feeder","parentThreadId":"cycle-a","status":{"type":"idle"}`)
	read("same-tree", `"id":"same-tree","sessionId":"tree","status":{"type":"idle"}`)
	read("mismatch", `"id":"other","parentThreadId":"main","status":{"type":"idle"}`)
	read("survivor", `"id":"survivor","parentThreadId":42,"status":{"type":"idle"}`)
	read("ambiguous", `"id":"ambiguous","ID":"ambiguous","status":{"type":"idle"}`)
	read("foreign", `"id":"foreign","parentThreadId":"ambiguous","status":{"type":"idle"}`)
	expectedParents := map[string]string{"child": "main", "side": "main", "grandchild": "child"}
	for _, includeParents := range []bool{false, true} {
		report := sessionPeer(t, want, replies, context.Background(), includeParents)
		if report.State != constants.SessionPartial || len(report.Sessions) != 16 {
			t.Fatalf("missing ordinary rows: %+v", report)
		}
		for _, row := range report.Sessions {
			expected := ""
			if includeParents {
				expected = expectedParents[row.ThreadID]
			}
			if row.ParentThreadID != expected || row.ThreadID == "survivor" && row.Status != constants.SessionIdle {
				t.Fatalf("unexpected metadata for %+v; expected parent %q", row, expected)
			}
		}
		raw, err := json.Marshal(report)
		if err != nil || strings.Contains(string(raw), metadataCanary) || strings.Contains(string(raw), "parent_thread_id") != includeParents {
			t.Fatalf("unexpected wire projection: %s, %v", raw, err)
		}
	}
}

func TestSessionParentClaimRequiresExactUnambiguousKeys(t *testing.T) {
	for _, raw := range []string{
		`{"Thread":{"id":"child","parentThreadId":"main"}}`,
		`{"thread":{"ID":"child","parentThreadId":"main"}}`,
		`{"thread":{"id":"child","ParentThreadId":"main"}}`,
		`{"thread":{"id":"child","id":"child","parentThreadId":"main"}}`,
		`{"thread":{"id":"child","parentThreadId":"side","parentThreadId":"main"}}`,
		`{"thread":{"id":"child","parentThreadId":"main","parentThreadID":"side"}}`,
		`{"thread":{"id":"child","parentThreadId":"main"},"thread":{"id":"child"}}`,
		`{"thread":{"id":"child","parentThreadId":"main/side"}}`,
		`{"thread":{"id":"child","parentThreadId":null}}`,
	} {
		if got, _ := suppliedParentThreadID([]byte(raw), "child"); got != "" {
			t.Errorf("unverified parent %q from %s", got, raw)
		}
	}
}

func TestSessionParentClaimRequiresExactResponseEnvelope(t *testing.T) {
	const base = `{"id":3,"result":{"thread":{"id":"child","parentThreadId":"main","status":{"type":"idle"}}}}`
	want := append(append([]string{}, sessionInitialRequests...), readRequest(3, "child"), readRequest(4, "main"))
	for _, tc := range []struct{ name, reply string }{
		{"duplicate response id", strings.Replace(base, `"id":3`, `"id":2,"id":3`, 1)},
		{"case-folded response id", strings.Replace(base, `"id":3`, `"ID":3`, 1)},
		{"duplicate result", strings.Replace(base, `"result":`, `"result":{},"result":`, 1)},
		{"case-folded result", strings.Replace(base, `"result":`, `"RESULT":`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := []string{`{"id":1,"result":{}}`, "", `{"id":2,"result":{"data":["child","main"]}}`, tc.reply, `{"id":4,"result":{"thread":{"id":"main","status":{"type":"idle"}}}}`}
			report := sessionPeer(t, want, replies, context.Background(), true)
			if len(report.Sessions) != 2 || report.Sessions[0].Status != constants.SessionIdle || report.Sessions[0].ParentThreadID != "" {
				t.Fatalf("ambiguous envelope affected base status or emitted a parent: %+v", report)
			}
		})
	}
}

func turnsRequest(id int, thread string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"thread/turns/list","params":{"threadId":%q,"itemsView":"notLoaded","sortDirection":"desc","limit":4}}`, id, thread)
}

// Turn reads follow each thread/read on the same connection, keep status and
// seconds only, and a thread whose turns cannot be read leaves the
// observation's state alone.
func TestSessionsWithTurnsProjectsStatusAndSecondsOnly(t *testing.T) {
	want := append(append([]string{}, sessionInitialRequests...),
		readRequest(3, "beta"), turnsRequest(4, "beta"), readRequest(5, "main"), turnsRequest(6, "main"))
	replies := []string{
		`{"id":1,"result":{}}`, "", `{"id":2,"result":{"data":["beta","main"],"nextCursor":null}}`,
		`{"id":3,"result":{"thread":{"id":"beta","status":{"type":"idle"}}}}`,
		`{"id":4,"result":{"data":[{"id":"t2","status":"completed","startedAt":1800000005,"completedAt":1800000009,"items":[{"text":"` + metadataCanary + `"}],"error":null},{"status":"inProgress","startedAt":1800000010,"completedAt":null},{"status":"weird","startedAt":1}],"nextCursor":"` + metadataCanary + `"}}`,
		`{"id":5,"result":{"thread":{"id":"main","status":{"type":"idle"}}}}`,
		`{"id":6,"error":{"code":-32601,"message":"` + metadataCanary + `"}}`,
	}
	report := sessionPeerWith(t, want, replies, func(dial wsrpc.Dialer, socket string) SessionObservation {
		return ObserveSessionsWithTurns(context.Background(), dial, socket, "test", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), false)
	})
	if report.State != constants.SessionAvailable || len(report.Sessions) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	beta, main := report.Sessions[0], report.Sessions[1]
	wantTurns := []SessionTurn{{Status: "completed", StartedAt: 1800000005, CompletedAt: 1800000009}, {Status: "inProgress", StartedAt: 1800000010}, {StartedAt: 1}}
	if !beta.TurnsRead || !reflect.DeepEqual(beta.Turns, wantTurns) {
		t.Fatalf("beta turns %+v", beta.Turns)
	}
	if main.TurnsRead || main.Turns != nil {
		t.Fatalf("main turns %+v", main)
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), metadataCanary) || strings.Contains(string(raw), "1800000005") {
		t.Fatalf("turns escaped into the report: %s", raw)
	}
}

func TestProjectTurnsRejectsMalformedPages(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"data":null}`, `{"data":[{"startedAt":1}]}`, `{"data":[1]}`,
		`{"data":[{"status":"completed"},{"status":"completed"},{"status":"completed"},{"status":"completed"},{"status":"completed"}]}`,
	} {
		if _, ok := projectTurns([]byte(raw)); ok {
			t.Errorf("accepted %s", raw)
		}
	}
}
