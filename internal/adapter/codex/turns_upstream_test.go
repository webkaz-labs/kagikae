package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// upstreamCodexEnv names the codex executable that TestUpstreamActiveTurnCount
// runs; the test is skipped without it, so the ordinary gate starts no codex.
const upstreamCodexEnv = "KAE_CODEX_UPSTREAM"

// The turn check trusts core.turns.active of a real codex over threads it cannot
// read: 1 while a turn runs and 0 once it ended. Run it for each codex release
// (docs/ADAPTERS.md § Verified Upstream Versions). The codex runs in a temporary
// home, without a login, against a model provider on the loopback interface.
func TestUpstreamActiveTurnCount(t *testing.T) {
	binary := os.Getenv(upstreamCodexEnv)
	if binary == "" {
		t.Skip("set " + upstreamCodexEnv + " to a codex executable to run it")
	}
	if !filepath.IsAbs(binary) {
		t.Fatalf("%s must be an absolute path", upstreamCodexEnv)
	}
	asked, release := make(chan struct{}, 1), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		event := func(kind, body string) {
			_, _ = fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, body)
			_ = http.NewResponseController(w).Flush()
		}
		event("response.created", `"response":{"id":"r1"}`)
		select {
		case asked <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		event("response.output_item.done", `"output_index":0,"item":{"type":"message","role":"assistant","id":"m1","content":[{"type":"output_text","text":"done"}]}`)
		event("response.completed", `"response":{"id":"r1","usage":{"input_tokens":1,"input_tokens_details":null,"output_tokens":1,"output_tokens_details":null,"total_tokens":2}}`)
	}))
	t.Cleanup(provider.Close)
	t.Cleanup(finish)

	root := wsrpctest.ShortDir(t)
	for _, dir := range []string{"home", "codex", "work", "tmp"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	config := fmt.Sprintf(`model = "mock-model"
model_provider = "mock"
approval_policy = "never"
sandbox_mode = "read-only"
check_for_update_on_startup = false
cli_auth_credentials_store = "file"
[analytics]
enabled = false
[model_providers.mock]
name = "mock"
base_url = "%s/v1"
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
`, provider.URL)
	if err := os.WriteFile(filepath.Join(root, "codex", "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	socket := filepath.Join(root, "s.sock")
	server := exec.CommandContext(ctx, binary, "app-server", "--listen", "unix://"+socket)
	server.Dir = filepath.Join(root, "work")
	server.Env = []string{
		"HOME=" + filepath.Join(root, "home"), "CODEX_HOME=" + filepath.Join(root, "codex"),
		"TMPDIR=" + filepath.Join(root, "tmp"), "PATH=/usr/bin:/bin",
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})

	dial := (&net.Dialer{}).DialContext
	// The turn check's read, which also counts beside an active thread.
	read := checkTurns()
	read.stop = nil
	// until reads the count until done accepts it, or the test's deadline.
	until := func(what string, done func(SessionObservation) bool) {
		t.Helper()
		for {
			observed := observeSessions(ctx, dial, socket, "test", time.Time{}, read)
			if done(observed) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s: listed %v, count %v", what, observed.listed, observed.activeTurns)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	until("server start", func(o SessionObservation) bool { return o.listed })

	// One client keeps its connection open while the check reads on its own.
	err := wsrpc.Sequential(ctx, dial, socket, 1<<20, 8<<20, func(ex *wsrpc.Exchange) error {
		call := func(id int, method, params string, before ...[]byte) (json.RawMessage, error) {
			msg, err := ex.Call(append(before, fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, id, method, params)), id)
			var reply struct{ Result json.RawMessage }
			if err != nil || json.Unmarshal(msg, &reply) != nil || len(reply.Result) == 0 {
				return nil, fmt.Errorf("%s was not answered with a result: %w", method, err)
			}
			return reply.Result, nil
		}
		if _, err := call(1, "initialize", `{"clientInfo":{"name":"kagikae_turn_test","version":"0"}}`); err != nil {
			return err
		}
		result, err := call(2, "thread/start", fmt.Sprintf(`{"cwd":%q}`, server.Dir), []byte(`{"method":"initialized"}`))
		if err != nil {
			return err
		}
		var started struct{ Thread struct{ ID string } }
		if json.Unmarshal(result, &started) != nil || started.Thread.ID == "" {
			return errSessionShape
		}
		if _, err := call(3, "turn/start", fmt.Sprintf(`{"threadId":%q,"input":[{"type":"text","text":"x"}]}`, started.Thread.ID)); err != nil {
			return err
		}
		select {
		case <-asked:
		case <-ctx.Done():
			return ctx.Err()
		}
		// The provider holds the turn open, so one read must see it.
		if o := observeSessions(ctx, dial, socket, "test", time.Time{}, read); o.activeTurns == nil || *o.activeTurns != 1 {
			return fmt.Errorf("running turn: count %v, want 1", o.activeTurns)
		}
		if o := ObserveRunningTurns(ctx, dial, socket, "test"); !o.Active || !o.Verified {
			return fmt.Errorf("running turn: observed %+v", o)
		}
		finish()
		until("finished turn", func(o SessionObservation) bool { return o.activeTurns != nil && *o.activeTurns == 0 })
		if o := ObserveRunningTurns(ctx, dial, socket, "test"); o.Active || !o.Verified {
			return fmt.Errorf("finished turn: observed %+v", o)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
