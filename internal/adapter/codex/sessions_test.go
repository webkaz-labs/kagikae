package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

const metadataCanary = "PRIVATE-PREVIEW-CANARY"

// sessionPeer checks the request allowlist and every parameter, independently
// of the observer's request builder, and never reads a real application socket.
func sessionPeer(t *testing.T, want []string, replies []string, ctx context.Context) SessionObservation {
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
	report := ObserveSessions(ctx, (&net.Dialer{}).DialContext, socket, "test", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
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
	report := sessionPeer(t, want, replies, context.Background())
	if report.State != constants.SessionAvailable || len(report.Sessions) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.Sessions[0].ThreadID != "beta" || report.Sessions[0].SessionID != "root-session" || report.Sessions[1].SessionID != "" {
		t.Fatal("ordering or distinct session identity lost")
	}
	if !reflect.DeepEqual(report.Sessions[0].ActiveFlags, []string{"waiting_on_approval", "waiting_on_user_input"}) {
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
			r := sessionPeer(t, want, replies, context.Background())
			if r.State != tc.state || len(r.Sessions) != tc.rows {
				t.Fatalf("state=%s rows=%d", r.State, len(r.Sessions))
			}
			if tc.rows == 1 && r.Sessions[0].Status != constants.SessionUnknown {
				t.Fatal("failure appeared healthy")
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
	r := sessionPeer(t, want, replies, context.Background())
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
	r := sessionPeer(t, want, replies, context.Background())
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
			}, "/fake/socket", "test", time.Now())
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
	report := sessionPeer(t, want, replies, context.Background())
	if report.State != constants.SessionPartial || !report.Truncated || len(report.Sessions) != 0 {
		t.Fatal("page limit appeared healthy")
	}
}
