package codextest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// upstreamEnv names the codex executable that the upstream tests run; they are
// skipped without it, so the ordinary gate starts no codex.
const upstreamEnv = "KAE_CODEX_UPSTREAM"

// UpstreamBinary is the codex executable to test against, or skips t.
func UpstreamBinary(t *testing.T) string {
	t.Helper()
	binary := os.Getenv(upstreamEnv)
	if binary == "" {
		t.Skip("set " + upstreamEnv + " to a codex executable to run it")
	}
	if !filepath.IsAbs(binary) {
		t.Fatalf("%s must be an absolute path", upstreamEnv)
	}
	return binary
}

// UpstreamServer is an app-server of a real codex. Its HOME, TMPDIR and working
// directory are temporary.
type UpstreamServer struct {
	Socket, Dir string
	PID         int
	// Stop kills the server and waits for its end.
	Stop func()
}

// StartUpstream starts binary's app-server on codexHome and waits until it listens.
func StartUpstream(ctx context.Context, t *testing.T, binary, codexHome string, env []string, args ...string) UpstreamServer {
	t.Helper()
	root := wsrpctest.ShortDir(t)
	for _, dir := range []string{"home", "work", "tmp"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	socket := filepath.Join(root, "s.sock")
	cmd := exec.CommandContext(ctx, binary, append([]string{"app-server", "--listen", "unix://" + socket}, args...)...)
	cmd.Dir = filepath.Join(root, "work")
	cmd.Env = append([]string{
		"HOME=" + filepath.Join(root, "home"), "CODEX_HOME=" + codexHome,
		"TMPDIR=" + filepath.Join(root, "tmp"), "PATH=/usr/bin:/bin",
	}, env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	server := UpstreamServer{Socket: socket, Dir: cmd.Dir, PID: cmd.Process.Pid, Stop: func() {
		_ = cmd.Process.Kill()
		<-exited
	}}
	t.Cleanup(server.Stop)
	for {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
		if err == nil {
			_ = conn.Close()
			return server
		}
		select {
		case <-exited:
			t.Fatal("codex app-server ended before it listened")
		case <-ctx.Done():
			t.Fatal("codex app-server did not listen in time")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// UpstreamCall sends one request and returns its result.
type UpstreamCall func(method, params string) (json.RawMessage, error)

// Connect runs use over one connection that initialized as client.
func (s UpstreamServer) Connect(ctx context.Context, client string, use func(UpstreamCall) error) error {
	return wsrpc.Sequential(ctx, (&net.Dialer{}).DialContext, s.Socket, 1<<20, 8<<20, func(ex *wsrpc.Exchange) error {
		id := 0
		var before [][]byte
		call := func(method, params string) (json.RawMessage, error) {
			id++
			msg, err := ex.Call(append(before, fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, id, method, params)), id)
			before = nil
			var reply struct{ Result json.RawMessage }
			if err != nil || json.Unmarshal(msg, &reply) != nil || len(reply.Result) == 0 {
				return nil, fmt.Errorf("%s was not answered with a result: %s (%v)", method, msg, err)
			}
			return reply.Result, nil
		}
		if _, err := call("initialize", fmt.Sprintf(`{"clientInfo":{"name":%q,"version":"0"},"capabilities":{"experimentalApi":true}}`, client)); err != nil {
			return err
		}
		before = [][]byte{[]byte(`{"method":"initialized"}`)}
		return use(call)
	})
}
