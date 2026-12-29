package wsrpc_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex/codextest"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// This is an upstream experiment. Only the TUI and both App Servers are stock
// Codex. The relay is part of the test and has no control or account leases.
func TestUpstreamCodexTUIHandoff(t *testing.T) {
	binary := codextest.UpstreamBinary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	shared := t.TempDir()
	dirs := []string{"sessions", "archived_sessions", "thread-writer-locks"}
	for _, dir := range dirs {
		must(t, os.Mkdir(filepath.Join(shared, dir), 0o700))
	}

	var calls atomic.Int32
	start := func(name, plan string) (codextest.UpstreamServer, []string) {
		home := t.TempDir()
		for _, dir := range dirs {
			must(t, os.Symlink(filepath.Join(shared, dir), filepath.Join(home, dir)))
		}
		url, env := handoffProvider(t, home, name, plan, &calls)
		config := fmt.Sprintf(`sqlite_home = %q
thread_unload_delay_secs = 0
model = "mock-model"
model_provider = "mock"
approval_policy = "never"
sandbox_mode = "read-only"
check_for_update_on_startup = false
cli_auth_credentials_store = "file"
[analytics]
enabled = false
[model_providers.mock]
requires_openai_auth = true
name = "mock"
base_url = "%s/v1"
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0
supports_websockets = false
`, shared, url)
		must(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600))
		server := codextest.StartUpstream(ctx, t, binary, home, env)
		t.Logf("%s App Server PID %d", name, server.PID)
		return server, append(env, "CODEX_HOME="+home)
	}

	main, env := start("main", "plus")
	side, _ := start("side", "pro")
	socket := filepath.Join(wsrpctest.ShortDir(t), "client.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	must(t, err)
	defer listener.Close()
	tty, screen, process := startTUI(ctx, t, binary, socket, main.Dir, env)
	deadline, _ := ctx.Deadline()
	must(t, listener.SetDeadline(deadline))
	conn, err := listener.Accept()
	must(t, err)
	must(t, listener.Close()) // A reconnect cannot complete this test.
	local := openPeer(ctx, t, conn, true)
	dial := func(s codextest.UpstreamServer) peer {
		c, e := (&net.Dialer{}).DialContext(ctx, "unix", s.Socket)
		must(t, e)
		return openPeer(ctx, t, c, false)
	}

	r := handoff{t: t, ctx: ctx, local: local, tty: tty, screen: screen}
	r.server = dial(main)
	r.turn("main")
	r.checkThread(r.call("thread/read", r.readParams()), 1)
	released := r.call("thread/unsubscribe", map[string]string{"threadId": r.thread})
	if string(released.Status) != `"unsubscribed"` {
		t.Fatal("did not unsubscribe")
	}
	for !r.closed {
		r.notice(r.readServer())
	}
	t.Log("confirmed thread/closed", r.thread)

	r.accountUpdate = nil
	r.server = dial(side)
	r.call("initialize", r.initialize)
	must(t, r.server.Send(r.initialized))
	checkAccount(t, r.call("account/read", struct{}{}), "side")
	r.checkThread(r.call("thread/resume", map[string]string{"threadId": r.thread, "cwd": main.Dir}), 1)
	for r.accountUpdate == nil {
		r.notice(r.readServer())
	}
	must(t, r.local.Send(r.accountUpdate))
	r.turn("side")
	r.checkThread(r.call("thread/read", r.readParams()), 2)
	if calls.Load() != 2 {
		t.Fatalf("got %d ordinary requests", calls.Load())
	}
	r.status()
	must(t, process.Signal(syscall.Signal(0)))
	t.Logf("TUI PID %d stayed connected, Session showed Pro, same thread %s", process.Pid, r.thread)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func handoffProvider(t *testing.T, home, name, plan string, calls *atomic.Int32) (string, []string) {
	claims := fmt.Sprintf(`{"email":"you@example.com","exp":%d,"https://api.openai.com/auth":{"chatgpt_plan_type":%q,"chatgpt_user_id":"user-%s","chatgpt_account_id":"ws-%s"}}`, time.Now().Add(time.Hour).Unix(), plan, name, name)
	token := "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".fixture"
	login := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"id_token":%q,"access_token":%q,"refresh_token":"fixture","account_id":"ws-%s"},"last_refresh":%q}`, token, token, name, time.Now().UTC().Format(time.RFC3339))
	must(t, os.WriteFile(filepath.Join(home, "auth.json"), []byte(login), 0o600))
	return codextest.StartProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/backend-api/wham/accounts/check":
			fmt.Fprintf(w, `{"accounts":[{"id":%q,"structure":"workspace","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}],"account_ordering":[%q]}`, "ws-"+name, "ws-"+name)
		case "/backend-api/wham/usage":
			fmt.Fprintf(w, `{"plan_type":%q,"rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"used_percent":20,"limit_window_seconds":18000,"reset_after_seconds":1800,"reset_at":%d}}}`, plan, time.Now().Unix()+1800)
		case "/v1/responses":
			if r.Header.Get("ChatGPT-Account-ID") != "ws-"+name || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("unexpected provider identity")
			}
			var body struct {
				Input json.RawMessage
				Text  struct{ Format struct{ Type string } }
			}
			if json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&body) != nil {
				t.Error("bad provider request")
				return
			}
			reply := "title"
			if body.Text.Format.Type != "json_schema" {
				n := calls.Add(1)
				if !bytes.Contains(body.Input, []byte("first-question")) {
					t.Error("first prompt missing")
				}
				switch {
				case name == "main" && n == 1:
					reply = "first-answer"
				case name == "side" && n == 2:
					if !bytes.Contains(body.Input, []byte("first-answer")) || !bytes.Contains(body.Input, []byte("second-question")) {
						t.Error("prior reply or new prompt missing")
					}
					reply = "second-answer"
				default:
					t.Error("unexpected model request")
				}
				t.Logf("model request %d with ws-%s", n, name)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			event := func(kind, body string) { fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, body) }
			event("response.created", `"response":{"id":"r1"}`)
			event("response.output_item.done", fmt.Sprintf(`"output_index":0,"item":{"type":"message","role":"assistant","id":"m1","content":[{"type":"output_text","text":%q}]}`, reply))
			event("response.completed", `"response":{"id":"r1","usage":{"input_tokens":1,"input_tokens_details":null,"output_tokens":1,"output_tokens_details":null,"total_tokens":2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

type result struct {
	UserID           string
	WorkspaceRouting struct{ ChatGPTAccountID string }
	Status           json.RawMessage
	Thread           struct {
		ID     string
		Status struct{ Type string }
		Turns  []struct{ Status string }
	}
}

type frame struct {
	wire   []byte
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result result
	Error  *struct{ Code int }
}

type peer struct {
	wsrpc.FixturePeer
	in <-chan frame
}

func openPeer(ctx context.Context, t *testing.T, c net.Conn, server bool) peer {
	p := wsrpc.OpenFixturePeer(t, c, server)
	in := make(chan frame, 16)
	go func() {
		defer close(in)
		for {
			wire, err := p.Receive()
			f := frame{wire: wire}
			if err != nil || json.Unmarshal(wire, &f) != nil {
				return
			}
			select {
			case in <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	return peer{p, in}
}

type handoff struct {
	t                          *testing.T
	ctx                        context.Context
	local, server              peer
	tty                        *os.File
	screen                     <-chan string
	initialize                 json.RawMessage
	initialized, accountUpdate []byte
	thread                     string
	closed                     bool
}

func (r *handoff) readServer() frame {
	select {
	case f, ok := <-r.server.in:
		if !ok {
			r.t.Fatal("upstream closed")
		}
		return f
	case <-r.ctx.Done():
		r.t.Fatal("upstream did not answer")
	}
	return frame{}
}

func (r *handoff) notice(f frame) {
	if len(f.ID) > 0 {
		r.t.Fatalf("unexpected RPC during handoff, method %q", f.Method)
	}
	switch f.Method {
	case "account/updated":
		r.accountUpdate = f.wire
	case "thread/closed":
		r.closed = r.thread == r.threadID(f)
	}
}

func (r *handoff) call(method string, params any) result {
	data, err := json.Marshal(map[string]any{"id": "handoff", "method": method, "params": params})
	must(r.t, err)
	must(r.t, r.server.Send(data))
	for {
		f := r.readServer()
		if string(f.ID) == `"handoff"` && f.Method == "" {
			if f.Error != nil {
				r.t.Fatalf("%s refused with code %d", method, f.Error.Code)
			}
			return f.Result
		}
		r.notice(f)
	}
}

func (r *handoff) readParams() map[string]any {
	return map[string]any{"threadId": r.thread, "includeTurns": true}
}

func (r *handoff) checkThread(got result, n int) {
	thread := got.Thread
	if r.thread == "" || thread.ID != r.thread || thread.Status.Type != "idle" || len(thread.Turns) != n {
		r.t.Fatalf("expected same idle thread with %d turns", n)
	}
	for _, turn := range thread.Turns {
		if turn.Status != "completed" {
			r.t.Fatal("incomplete turn")
		}
	}
	r.t.Logf("%s idle with %d completed turns", thread.ID, n)
}

func checkAccount(t *testing.T, got result, name string) {
	if got.UserID != "user-"+name || got.WorkspaceRouting.ChatGPTAccountID != "ws-"+name {
		t.Fatal("wrong user or workspace")
	}
}

func (r *handoff) threadID(f frame) string {
	var p struct{ ThreadID string }
	must(r.t, json.Unmarshal(f.Params, &p))
	return p.ThreadID
}

func (r *handoff) typeKeys(text string) {
	_, err := r.tty.WriteString(text)
	must(r.t, err)
}

// Pump a single downstream socket until both the protocol and the PTY
// have observed the result. The TUI also opens a short-lived title thread.
func (r *handoff) turn(account string) {
	pending := make(map[string]string)
	extra := make(map[string]bool)
	ready, started, done := false, false, false
	answer := "first-answer"
	if account == "side" {
		answer = "second-answer"
	}
	screen := ""
	for !ready || !done || len(extra) != 0 || len(pending) != 0 || !strings.Contains(screen, answer) {
		select {
		case <-r.ctx.Done():
			r.t.Fatalf("%s turn did not finish (account=%t done=%t auxiliary=%d pending=%d)", account, ready, done, len(extra), len(pending))
		case s := <-r.screen:
			screen += s
		case f, ok := <-r.local.in:
			if !ok {
				r.t.Fatal("TUI disconnected")
			}
			if len(f.ID) > 0 {
				pending[string(f.ID)] = f.Method
			}
			switch f.Method {
			case "initialize":
				r.initialize = f.Params
			case "initialized":
				r.initialized = f.wire
			case "turn/start":
				if r.threadID(f) == r.thread {
					if !ready || started {
						r.t.Fatalf("unexpected %s turn/start", account)
					}
					started = true
				}
			}
			must(r.t, r.server.Send(f.wire))
		case f, ok := <-r.server.in:
			if !ok {
				r.t.Fatal("App Server disconnected")
			}
			method := f.Method
			if len(f.ID) > 0 {
				if method != "" {
					r.t.Fatal("unexpected server request")
				}
				method = pending[string(f.ID)]
				delete(pending, string(f.ID))
			}
			switch method {
			case "account/read":
				checkAccount(r.t, f.Result, account)
			case "thread/start":
				id := f.Result.Thread.ID
				if id == "" {
					r.t.Fatal("thread/start failed")
				}
				if r.thread == "" {
					r.thread = id
				} else {
					extra[id] = true
				}
			case "thread/closed":
				delete(extra, r.threadID(f))
			case "turn/completed":
				if r.threadID(f) == r.thread && started {
					done = true
				}
			}
			must(r.t, r.local.Send(f.wire))
			if method == "account/read" && !ready {
				ready = true
				r.t.Log("TUI read account", account)
				if account == "side" {
					r.typeKeys("\x1b[200~second-question\x1b[201~\r")
				}
			}
		}
	}
}

func (r *handoff) status() {
	expect := func(keys, want string) {
		r.typeKeys(keys)
		text := ""
		timeout := time.After(20 * time.Second)
		for !strings.Contains(text, want) {
			select {
			case <-r.ctx.Done():
				r.t.Fatal("TUI deadline")
			case <-timeout:
				r.t.Fatal("missing /status marker", want)
			case s := <-r.screen:
				text += s
			case f, ok := <-r.local.in:
				if !ok {
					r.t.Fatal("TUI disconnected during /status")
				}
				must(r.t, r.server.Send(f.wire))
			case f, ok := <-r.server.in:
				if !ok {
					r.t.Fatal("server disconnected during /status")
				}
				must(r.t, r.local.Send(f.wire))
			}
		}
	}
	expect("/status", "/status")
	expect("\r", "esc close")
	expect("\x1b[C\x1b[C", "(Pro")
}

func startTUI(ctx context.Context, t *testing.T, binary, socket, dir string, env []string) (*os.File, <-chan string, *os.Process) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW)
	must(t, err)
	defer purego.Dlclose(lib)
	var openpty func(*int32, *int32, uintptr, uintptr, *unix.Winsize) int32
	purego.RegisterLibFunc(&openpty, lib, "openpty")
	var master, slave int32
	if openpty(&master, &slave, 0, 0, &unix.Winsize{Row: 36, Col: 120}) != 0 {
		t.Fatal("openpty failed")
	}
	unix.CloseOnExec(int(master))
	unix.CloseOnExec(int(slave))
	tty := os.NewFile(uintptr(master), "master")
	t.Cleanup(func() { _ = tty.Close() })
	child := os.NewFile(uintptr(slave), "slave")
	defer child.Close()
	cmd := exec.CommandContext(ctx, binary, "--remote", "unix://"+socket, "--no-alt-screen", "first-question")
	cmd.Dir = dir
	cmd.Env = append(env, "HOME="+t.TempDir(), "TMPDIR="+t.TempDir(), "PATH=/usr/bin:/bin", "TERM=xterm-256color", "LANG=en_US.UTF-8", "COLORTERM=truecolor")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = child, child, child
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	must(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Log("TUI PID", cmd.Process.Pid)
	screen := make(chan string, 256)
	go func() {
		buf := make([]byte, 16384)
		for {
			n, err := tty.Read(buf)
			if err != nil {
				return
			}
			text := string(buf[:n])
			if strings.Contains(text, "\x1b[6n") {
				_, _ = tty.WriteString("\x1b[1;1R")
			}
			if strings.Contains(text, "\x1b[c") {
				_, _ = tty.WriteString("\x1b[?1;2c")
			}
			if strings.Contains(text, "\x1b[?u") {
				_, _ = tty.WriteString("\x1b[?0u")
			}
			if strings.Contains(text, "\x1b]11;?") {
				_, _ = tty.WriteString("\x1b]11;rgb:0000/0000/0000\x1b\\")
			}
			if strings.Contains(text, "\x1b]10;?") {
				_, _ = tty.WriteString("\x1b]10;rgb:ffff/ffff/ffff\x1b\\")
			}
			if plain := ansi.Strip(text); strings.TrimSpace(plain) != "" {
				select {
				case screen <- plain:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return tty, screen, cmd.Process
}
