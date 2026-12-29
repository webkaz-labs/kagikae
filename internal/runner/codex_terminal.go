package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

const (
	codexTerminalArg      = "__codex-terminal"
	codexTerminalPrefix   = "kae-codex-terminal-"
	codexTerminalTimedOut = "timeout\n"
)

var errCodexTerminalBootTimeout = l10n.Errorf("terminal executor startup timed out: %w", context.DeadlineExceeded)

type CodexTerminalConfig struct {
	Socket            string
	Directory         string
	Model             string
	Effort            string
	AutoReview        bool
	WritableRoots     []string
	ResumeID          string
	RequireController bool
	Fork              bool // the client opens a copy of ResumeID, and never it
	LockDir           string
	ConnectionScope   CodexConnectionScope
}

// StartCodexTerminal starts a terminal-local executor and app-server relay.
// The guard stays in the terminal's session and follows the caller across exec.
// The stop function reports whether the guard confirmed the requested session.
func StartCodexTerminal(ctx context.Context, binary string, env []string, config CodexTerminalConfig) (string, func() bool, error) {
	self, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	binary, err = exec.LookPath(binary)
	if err != nil {
		return "", nil, err
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return "", nil, err
	}
	settings, err := json.Marshal(config)
	if err != nil {
		return "", nil, err
	}
	guard := exec.Command(self, codexTerminalArg, strconv.Itoa(os.Getpid()), binary)
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	guard.Stdin = bytes.NewReader(settings)
	if len(env) > 0 {
		guard.Env = Environ(env...)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", nil, err
	}
	defer reader.Close()
	defer writer.Close()
	guard.Stdout = writer
	if err := guard.Start(); err != nil {
		return "", nil, err
	}
	_ = writer.Close()
	stop := func() bool {
		_ = guard.Process.Signal(syscall.SIGTERM)
		return guard.Wait() == nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	_ = reader.SetReadDeadline(deadline)
	interrupt := context.AfterFunc(ctx, func() { _ = reader.Close() })
	defer interrupt()
	line, err := bufio.NewReader(io.LimitReader(reader, 128)).ReadString('\n')
	if contextErr := ctx.Err(); contextErr != nil {
		stop()
		return "", nil, contextErr
	}
	if err == nil && line == codexTerminalTimedOut {
		stop()
		return "", nil, errCodexTerminalBootTimeout
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		stop()
		return "", nil, context.DeadlineExceeded
	}
	path := strings.TrimSpace(line)
	if err != nil || filepath.Dir(filepath.Dir(path)) != "/tmp" ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(path)), codexTerminalPrefix) ||
		filepath.Base(path) != "client.sock" {
		stop()
		return "", nil, fs.ErrInvalid
	}
	return path, stop, nil
}

func CodexTerminalGuard(args []string) (int, bool) {
	return codexTerminalGuard(args, 10*time.Second)
}

func codexTerminalGuard(args []string, bootTimeout time.Duration) (int, bool) {
	if len(args) == 0 || args[0] != codexTerminalArg {
		return 0, false
	}
	if len(args) != 3 {
		return 1, true
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil || pid <= 1 || pid != os.Getppid() {
		return 1, true
	}
	wait, err := watchProcessExit(pid)
	if err != nil {
		return 1, true
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	go func() {
		wait()
		stop()
	}()
	var config CodexTerminalConfig
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&config); err != nil {
		return 1, true
	}
	if err := runCodexTerminalGuard(ctx, args[2], config, bootTimeout); err != nil && (ctx.Err() == nil || config.RequireController) {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
			_, _ = io.WriteString(os.Stdout, codexTerminalTimedOut)
		}
		return 1, true
	}
	return 0, true
}

func runCodexTerminalGuard(ctx context.Context, binary string, config CodexTerminalConfig, bootTimeout time.Duration) error {
	id := "terminal-" + strings.ToLower(rand.Text())
	control := newCodexTerminalPolicy(config, id, func(threadID string) bool {
		return codexThreadNotLoaded(ctx, config.Socket, threadID)
	})
	defer control.release()
	token := rand.Text()
	digest := sha256.Sum256([]byte(token))
	workerCtx, stopWorker := context.WithCancel(ctx)
	worker := exec.CommandContext(workerCtx, binary, "exec-server", "--listen", "ws://127.0.0.1:0",
		"--ws-auth", "capability-token", "--ws-token-sha256", hex.EncodeToString(digest[:]))
	worker.Dir = config.Directory
	stdout, err := worker.StdoutPipe()
	if err != nil {
		stopWorker()
		return err
	}
	if err := worker.Start(); err != nil {
		stopWorker()
		return err
	}
	defer func() {
		stopWorker()
		_ = worker.Wait()
	}()
	boot, cancelBoot := context.WithTimeout(ctx, bootTimeout)
	defer cancelBoot()
	interrupt := context.AfterFunc(boot, func() { _ = stdout.Close() })
	endpoint, err := codexExecutorEndpoint(stdout)
	if err != nil {
		return errors.Join(err, boot.Err())
	}
	interrupt()
	go func() { _, _ = io.Copy(io.Discard, stdout) }()
	generation, err := registerCodexExecutor(boot, config.Socket, id, endpoint, token)
	if err != nil {
		return errors.Join(err, boot.Err())
	}
	dir, err := os.MkdirTemp("/tmp", codexTerminalPrefix)
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "client.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	cancelAccept := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer cancelAccept()
	if _, err := io.WriteString(os.Stdout, path+"\n"); err != nil {
		return err
	}
	_ = os.Stdout.Close()
	_ = listener.SetDeadline(time.Now().Add(15 * time.Second))
	peer, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	_ = listener.Close()
	if config.ConnectionScope.Account != "" {
		if pid, err := codexConnectionPeerPID(peer); err == nil {
			control.connection = registerCodexConnection(codexConnectionLaunch{
				Scope:            config.ConnectionScope,
				Route:            constants.RunConnectionTerminalLocal,
				ServerGeneration: generation,
			}, pid)
			defer control.connection.close()
		}
	}
	control.bindResume = func(thread string) bool {
		params := map[string]any{"threadId": thread}
		control.applyTurn(params)
		return bindCodexResume(ctx, config.Socket, generation, thread, id, config.Directory, params)
	}
	if config.RequireController && (generation == "" || control.connection == nil) {
		_ = peer.Close()
		return fs.ErrInvalid
	}
	err = wsrpc.Relay(ctx, peer, config.Socket, 16<<20, control.request, control.observe)
	if !config.RequireController {
		return err
	}
	// A TUI may exit successfully without completing a resume. Relay has
	// joined both directions, so the guard can attest to the actual lease.
	if !control.resumedOriginal() {
		return fs.ErrInvalid
	}
	if errors.Is(err, wsrpc.ErrClientClosed) || ctx.Err() != nil && errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func ValidCodexThreadID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}

func codexExecutorEndpoint(source io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(source, 256)).ReadString('\n')
	endpoint, parseErr := url.Parse(strings.TrimSpace(line))
	if err != nil || parseErr != nil || endpoint.Scheme != "ws" || endpoint.Hostname() != "127.0.0.1" ||
		endpoint.Path != "" || endpoint.RawQuery != "" || endpoint.User != nil || endpoint.Fragment != "" {
		return "", fs.ErrInvalid
	}
	_, port, err := net.SplitHostPort(endpoint.Host)
	number, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || number <= 0 || number > 65535 {
		return "", fs.ErrInvalid
	}
	return endpoint.String(), nil
}

func registerCodexExecutor(ctx context.Context, socket, id, endpoint, token string) (string, error) {
	var generation string
	err := withCodexTerminalRPC(ctx, socket, CaptureCodexAppServerPeer(nil, &generation), func(rpc *wsrpc.Exchange) error {
		_, err := codexTerminalRPC(rpc, 2, "environment/add", map[string]any{
			"environmentId": id, "execServerUrl": endpoint, "authBearerToken": token, "connectTimeoutMs": 5000,
		}, []byte(`{"method":"initialized"}`))
		return err
	})
	if err != nil {
		return "", err
	}
	return generation, nil
}

// A resumed thread has no executor selection in its resume request. Bind
// future turns before returning its idle controller to the UI. No user
// input is generated, and an unsupported server leaves queueing disabled.
func bindCodexResume(ctx context.Context, socket, generation, thread, executor, dir string, params map[string]any) bool {
	if generation == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var actual string
	return withCodexTerminalRPC(ctx, socket, CaptureCodexAppServerPeer(nil, &actual), func(rpc *wsrpc.Exchange) error {
		if actual != generation {
			return fs.ErrInvalid
		}
		status, err := readCodexThreadStatus(rpc, 2, thread, []byte(`{"method":"initialized"}`))
		if err != nil || status.turnState() != "idle" {
			return fs.ErrInvalid
		}
		if _, err := codexTerminalRPC(rpc, 3, "thread/settings/update", params); err != nil {
			return err
		}
		read, err := readCodexThread(rpc, 4, thread)
		if err != nil || read.Status.turnState() != "idle" || len(read.Environments) != 1 || read.Environments[0].ID != executor || read.Environments[0].Cwd != dir {
			return fs.ErrInvalid
		}
		return nil
	}) == nil
}

func codexThreadNotLoaded(ctx context.Context, socket, threadID string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return withCodexTerminalRPC(ctx, socket, nil, func(rpc *wsrpc.Exchange) error {
		status, err := readCodexThreadStatus(rpc, 2, threadID, []byte(`{"method":"initialized"}`))
		if err != nil {
			return err
		}
		if status.Type != "notLoaded" {
			return fs.ErrInvalid
		}
		return nil
	}) == nil
}

type codexThreadStatus struct {
	Type        string         `json:"type"`
	ActiveFlags jsontext.Value `json:"activeFlags"`
}

func readCodexThreadStatus(rpc *wsrpc.Exchange, id int, threadID string, preceding ...[]byte) (codexThreadStatus, error) {
	read, err := readCodexThread(rpc, id, threadID, preceding...)
	return read.Status, err
}

type codexThreadSelection struct {
	ID           string            `json:"id"`
	Status       codexThreadStatus `json:"status"`
	Environments []struct {
		ID  string `json:"environmentId"`
		Cwd string `json:"cwd"`
	} `json:"environments"`
}

func readCodexThread(rpc *wsrpc.Exchange, id int, threadID string, preceding ...[]byte) (codexThreadSelection, error) {
	result, err := codexTerminalRPC(rpc, id, "thread/read", map[string]any{
		"threadId": threadID, "includeTurns": false,
	}, preceding...)
	if err != nil {
		return codexThreadSelection{}, err
	}
	return decodeCodexSelection(result, threadID)
}

func decodeCodexSelection(result json.RawMessage, threadID string) (codexThreadSelection, error) {
	var read struct {
		Thread codexThreadSelection `json:"thread"`
	}
	if err := jsonv2.Unmarshal(result, &read); err != nil || read.Thread.ID != threadID || read.Thread.Status.Type == "" {
		return codexThreadSelection{}, fs.ErrInvalid
	}
	return read.Thread, nil
}

func withCodexTerminalRPC(ctx context.Context, socket string, dial wsrpc.Dialer, run func(*wsrpc.Exchange) error) error {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	return wsrpc.Sequential(ctx, dial, socket, 1<<20, 4<<20, func(rpc *wsrpc.Exchange) error {
		if _, err := codexTerminalRPC(rpc, 1, "initialize", map[string]any{
			"clientInfo":   map[string]string{"name": "kagikae-terminal", "version": "1"},
			"capabilities": map[string]bool{"experimentalApi": true},
		}); err != nil {
			return err
		}
		return run(rpc)
	})
}

func codexTerminalRPC(rpc *wsrpc.Exchange, id int, method string, params any, preceding ...[]byte) (json.RawMessage, error) {
	request, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	response, err := rpc.Call(append(preceding, request), id)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		ID     *int                      `json:"id"`
		Result json.RawMessage           `json:"result"`
		Error  json.RawMessage           `json:"error"`
		Extra  map[string]jsontext.Value `json:",embed"`
	}
	if err := jsonv2.Unmarshal(response, &envelope); err != nil || envelope.ID == nil || *envelope.ID != id ||
		len(envelope.Error) != 0 || len(envelope.Result) == 0 || bytes.Equal(envelope.Result, []byte("null")) {
		return nil, fs.ErrInvalid
	}
	// The transport routes case-insensitively. Reject aliases of its response ID.
	for name := range envelope.Extra {
		if strings.EqualFold(name, "id") {
			return nil, fs.ErrInvalid
		}
	}
	return envelope.Result, nil
}
