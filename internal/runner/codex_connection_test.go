//go:build darwin || linux

package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

const (
	testCodexConnectionRoot   = "KAE_TEST_CODEX_CONNECTION_ROOT"
	testCodexConnectionServer = "KAE_TEST_CODEX_CONNECTION_SERVER"
	testCodexConnectionRelay  = "KAE_TEST_CODEX_CONNECTION_RELAY"
	testCodexConnectionThread = "12345678-1234-1234-1234-123456789abc"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == withheldOutputLauncher {
		os.Exit(runWithheldOutputLauncher(os.Args[2]))
	}
	if len(os.Args) == 3 && os.Args[1] == withheldOutputHolder {
		os.Exit(runWithheldOutputHolder(os.Args[2]))
	}
	if len(os.Args) > 1 && os.Args[1] == leasedStdioTestOwner {
		os.Exit(runLeasedStdioTestOwner(os.Args[2:]))
	}
	if len(os.Args) == 3 && os.Args[1] == leasedStdioTestServer {
		os.Exit(runLeasedStdioTestServer(os.Args[2]))
	}
	if len(os.Args) == 3 && os.Args[1] == leasedStdioTestRenewal {
		os.Exit(runLeasedStdioTestRenewalOwner(os.Args[2]))
	}
	if len(os.Args) > 1 && os.Args[1] == leasedStdioTestWrapper {
		os.Exit(runLeasedStdioTestWrapper())
	}
	if len(os.Args) > 1 && os.Args[1] == leasedStdioTestWriter {
		os.Exit(runLeasedStdioTestWriter(os.Args[2:]))
	}
	if grace, err := time.ParseDuration(os.Getenv(codexTUITestStopGrace)); err == nil {
		codexTUIStopGrace = grace
	}
	if code, handled := ExecLockGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	if os.Getenv(testCodexConnectionServer) == "boot_timeout" {
		if code, handled := codexTerminalGuard(os.Args[1:], 50*time.Millisecond); handled {
			os.Exit(code)
		}
	}
	if code, handled := CodexTerminalGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	if code, handled := CodexTUIGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	if len(os.Args) > 1 && os.Args[1] == "app-server" && os.Getenv(codexTUIGuardFixturePeer) != "" {
		os.Exit(runCodexTUIGuardFixture(os.Args[1:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "exec-server" && os.Getenv(testCodexConnectionServer) != "" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stop()
		if os.Getenv(testCodexConnectionServer) != "boot_timeout" {
			fmt.Println("ws://127.0.0.1:8123")
		}
		<-ctx.Done()
		return
	}
	os.Exit(m.Run())
}

func TestCodexTerminalReportsExecutorBootTimeout(t *testing.T) {
	t.Setenv(testCodexConnectionServer, "boot_timeout")
	_, stop, err := StartCodexTerminal(t.Context(), os.Args[0], nil, CodexTerminalConfig{Directory: t.TempDir()})
	if stop != nil {
		stop()
	}
	if !errors.Is(err, errCodexTerminalBootTimeout) {
		t.Fatalf("relay lost its executor boot timeout: %v", err)
	}
}

func TestCodexConnectionScopeAndLiveness(t *testing.T) {
	scope := CodexConnectionScope{LockDir: t.TempDir(), Account: "main", Home: t.TempDir()}
	dir, err := scope.connectionDir()
	if err != nil {
		t.Fatal(err)
	}
	requireCodexConnections(t, scope, 0, nil)
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read-only observation touched scope: %v", err)
	}

	pid := os.Getpid()
	lease := registerCodexConnection(codexConnectionLaunch{Scope: scope, Route: constants.RunConnectionDirect}, pid)
	if lease == nil {
		t.Fatal("direct connection registration failed")
	}
	t.Cleanup(lease.close)
	requireCodexConnections(t, scope, pid, []CodexConnection{{PID: pid, Route: constants.RunConnectionDirect}})
	requireCodexConnections(t, scope, 0, []CodexConnection{{PID: pid, Route: constants.RunConnectionDirect}})
	for _, other := range []CodexConnectionScope{
		{LockDir: scope.LockDir, Home: scope.Home, Account: "side"},
		{LockDir: scope.LockDir, Home: t.TempDir(), Account: scope.Account},
	} {
		requireCodexConnections(t, other, pid, nil)
	}
	lease.record.Birth.Fraction++
	if err := lease.publish(); err != nil {
		t.Fatal(err)
	}
	requireCodexConnections(t, scope, pid, nil)
	lease.close()
	requireCodexConnections(t, scope, 0, nil)
}

func TestCodexConnectionReceiptMatchesOnlyInitializedServerGeneration(t *testing.T) {
	scope := CodexConnectionScope{LockDir: t.TempDir(), Account: "main", Home: t.TempDir()}
	pid := os.Getpid()
	const route = constants.RunConnectionShared
	old := CodexAppServerGeneration(filepath.Join(scope.Home, "previous.sock"), pid)
	current := CodexAppServerGeneration(filepath.Join(scope.Home, "current.sock"), pid)
	if current == "" || old == "" || current == old {
		t.Fatal("the two socket generations must differ even with the same PID")
	}
	for _, tc := range []struct {
		name, generation string
		want             bool
	}{
		{"legacy receipt", "", false},
		{"previous server still has a live client", old, false},
		{"current initialized server", current, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lease := registerCodexConnection(codexConnectionLaunch{
				Scope: scope, Route: route, ServerGeneration: tc.generation,
			}, pid)
			if lease == nil {
				t.Fatal("shared connection registration failed")
			}
			t.Cleanup(lease.close)
			requireCodexConnections(t, scope, 0, []CodexConnection{{PID: pid, Route: route}})
			if got, err := HasInitializedCodexAppServer(scope, current, route); err != nil || got != tc.want {
				t.Fatalf("initialized=%v err=%v, want %v", got, err, tc.want)
			}
			if got, err := HasInitializedCodexAppServer(scope, current, constants.RunConnectionTerminalLocal); err != nil || got {
				t.Fatalf("receipt matched a different launch mode: initialized=%v err=%v", got, err)
			}
			other := scope
			other.Account = "side"
			if got, err := HasInitializedCodexAppServer(other, current, route); err != nil || got {
				t.Fatalf("receipt matched a different account: initialized=%v err=%v", got, err)
			}
		})
	}
}

func TestCodexConnectionSurvivesExec(t *testing.T) {
	if root := os.Getenv(testCodexConnectionRoot); root != "" {
		scope := CodexConnectionScope{LockDir: filepath.Join(root, "locks"), Account: "main", Home: root}
		ctx := WithCodexConnection(t.Context(), scope, constants.RunConnectionDirect, "")
		err := ExecInteractive(ctx, nil, nil, "/bin/sh", "-c", "echo ready; read -r release")
		t.Fatalf("exec returned: %v", err)
	}
	home := t.TempDir()
	checkCodexExecChild(t, home, "TestCodexConnectionSurvivesExec", nil, CodexConnection{Route: constants.RunConnectionDirect})
}

func TestExecInteractivePreservesCallerDescriptor(t *testing.T) {
	const probeEnv = "KAE_TEST_EXEC_PRESERVE_DESCRIPTOR"
	if os.Getenv(probeEnv) == "1" {
		const probe = `IFS= read -r value <&3 || exit 41
printf '%s %s\n' "$$" "$value"`
		err := ExecInteractive(t.Context(), nil, nil, "/bin/sh", "-c", probe)
		t.Fatalf("exec returned: %v", err)
	}
	input, send := codexFixturePipe(t)
	if _, err := fmt.Fprintln(send, "from caller"); err != nil {
		t.Fatal(err)
	}
	if err := send.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestExecInteractivePreservesCallerDescriptor$")
	cmd.Env = []string{"HOME=" + t.TempDir(), probeEnv + "=1"}
	cmd.ExtraFiles = []*os.File{input}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("exec probe: %v, output %q", err, out)
	}
	want := fmt.Sprintf("%d from caller\n", cmd.Process.Pid)
	if string(out) != want {
		t.Fatalf("replacement child wrote %q, want %q", out, want)
	}
}

func TestGuardedCodexConnectionSurvivesLauncherExit(t *testing.T) {
	const lockName = "codex-connection-fixture"
	if root := os.Getenv(testCodexConnectionRoot); root != "" {
		scope := CodexConnectionScope{LockDir: filepath.Join(root, "locks"), Account: "main", Home: root}
		held, err := lock.Acquire(scope.LockDir, lockName)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		ctx := WithCodexConnection(t.Context(), scope, constants.RunConnectionDirect, "", held)
		_, err = RunInteractive(ctx, Request{Name: root, Dir: SystemDir, Env: Environ()})
		var pathErr *os.PathError
		if !errors.Is(err, syscall.EACCES) || !errors.As(err, &pathErr) || pathErr.Op != "fork/exec" || pathErr.Path != root {
			t.Fatalf("target startup error: %v", err)
		}
		if code, err := RunInteractive(ctx, Request{Name: "/bin/sh", Args: []string{"-c", `printf '%s\n' "$$"; read -r release`}, Dir: SystemDir, Env: Environ()}); code != 0 || err != nil {
			t.Fatalf("run exit %d: %v", code, err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	home := t.TempDir()
	scope := CodexConnectionScope{LockDir: filepath.Join(home, "locks"), Account: "main", Home: home}
	input, send := codexFixturePipe(t)
	output, receive := codexFixturePipe(t)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGuardedCodexConnectionSurvivesLauncherExit$")
	cmd.Env = []string{"HOME=" + home, testCodexConnectionRoot + "=" + home}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, receive, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = send.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	_ = input.Close()
	_ = receive.Close()
	deadline, _ := ctx.Deadline()
	if err := output.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(output).ReadString('\n')
	pid, parseErr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || parseErr != nil || pid <= 1 || pid == cmd.Process.Pid {
		t.Fatalf("child PID %q: read=%v parse=%v", line, err, parseErr)
	}
	want := []CodexConnection{{PID: pid, Route: constants.RunConnectionDirect}}
	requireCodexConnections(t, scope, pid, want)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("launcher exited successfully after being killed")
	}
	requireCodexConnections(t, scope, pid, want)
	if held, err := lock.Acquire(scope.LockDir, lockName); !errors.Is(err, lock.ErrBusy) {
		held.Release()
		t.Fatalf("live child released launch lock: %v", err)
	}
	if _, err := fmt.Fprintln(send, "release"); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(lock.Path(scope.LockDir, lockName), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unlocked := make(chan error, 1)
	go func() {
		unlocked <- syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
	}()
	select {
	case err := <-unlocked:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Codex child exited without releasing the launch lock")
	}
	requireCodexConnections(t, scope, pid, nil)
}

func TestCodexConnectionWatcherUnavailableFallback(t *testing.T) {
	testInteractiveWatcherUnavailableFallback(t, true)
}

func TestInteractiveRunLocksWatcherUnavailableFallback(t *testing.T) {
	testInteractiveWatcherUnavailableFallback(t, false)
}

func testInteractiveWatcherUnavailableFallback(t *testing.T, observeCodex bool) {
	t.Helper()
	saved := startRunLockGuard
	t.Cleanup(func() { startRunLockGuard = saved })
	var guardedPID int
	startRunLockGuard = func(_ context.Context, pid int, _ []*lock.Lock, _ *codexConnectionLaunch) (*exec.Cmd, error) {
		guardedPID = pid
		return nil, errRunLockWatcherUnavailable
	}
	home := t.TempDir()
	scope := CodexConnectionScope{LockDir: filepath.Join(home, "locks"), Account: "main", Home: home}
	held, err := lock.Acquire(scope.LockDir, "lifecycle")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ctx := WithRunLocks(t.Context(), held)
	if observeCodex {
		ctx = WithCodexConnection(t.Context(), scope, constants.RunConnectionDirect, "", held)
	}
	marker := filepath.Join(home, "processes")
	env := []string{"HOME=" + home}
	const target = `printf '%s\n' "$$" >> "$1"; exit 23`
	if code, err := RunInteractive(ctx, Request{Name: "/bin/sh", Args: []string{"-c", target, "fixture", marker}, Dir: testWorkingDir(t), Env: Environ(env...)}); code != 23 || err != nil {
		t.Fatalf("fallback child exit %d: %v", code, err)
	}
	written, err := os.ReadFile(marker)
	pid, parseErr := strconv.Atoi(strings.TrimSpace(string(written)))
	if err != nil || parseErr != nil || pid <= 1 || pid == guardedPID {
		t.Fatalf("fallback child PID %q, blocked shim PID %d: %v %v", written, guardedPID, err, parseErr)
	}
	if err := ExecInteractive(ctx, env, nil, "/bin/sh", "-c", target, "fixture", marker); !errors.Is(err, errRunLockWatcherUnavailable) {
		t.Fatalf("--exec guard error: %v", err)
	}

	generic := errors.New("fixture guard failure")
	startRunLockGuard = func(context.Context, int, []*lock.Lock, *codexConnectionLaunch) (*exec.Cmd, error) {
		return nil, generic
	}
	if _, err := RunInteractive(ctx, Request{Name: "/bin/sh", Args: []string{"-c", target, "fixture", marker}, Dir: testWorkingDir(t), Env: Environ(env...)}); !errors.Is(err, generic) {
		t.Fatalf("ordinary guard error: %v", err)
	}
	final, err := os.ReadFile(marker)
	if err != nil || string(final) != string(written) {
		t.Fatalf("unexpected second child execution: %q (%v)", final, err)
	}
}

func codexFixturePipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = read.Close()
		_ = write.Close()
	})
	return read, write
}

func TestCodexTerminalConnectionSurvivesExec(t *testing.T) {
	if relay := os.Getenv(testCodexConnectionRelay); relay != "" {
		err := wsrpc.Sequential(t.Context(), (&net.Dialer{}).DialContext, relay, 1<<20, 1<<20, func(rpc *wsrpc.Exchange) error {
			if _, err := codexTerminalRPC(rpc, 1, "initialize", map[string]any{}); err != nil {
				return err
			}
			if _, err := codexTerminalRPC(rpc, 2, "thread/start", map[string]any{}, []byte(`{"method":"initialized"}`)); err != nil {
				return err
			}
			fmt.Println("ready")
			_, err := bufio.NewReader(os.Stdin).ReadString('\n')
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if root := os.Getenv(testCodexConnectionRoot); root != "" {
		scope := CodexConnectionScope{LockDir: filepath.Join(root, "locks"), Account: "main", Home: root}
		relay, stop, err := StartCodexTerminal(t.Context(), os.Args[0], nil, CodexTerminalConfig{
			Socket: os.Getenv(testCodexConnectionServer), Directory: root, LockDir: scope.LockDir, ConnectionScope: scope,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		err = ExecInteractive(t.Context(), []string{testCodexConnectionRelay + "=" + relay}, nil, os.Args[0], "-test.run=^TestCodexTerminalConnectionSurvivesExec$")
		t.Fatalf("exec returned: %v", err)
	}
	socket, _ := wsrpctest.ServeEach(t, serveCodexTerminalConnectionFixture)
	checkCodexExecChild(t, t.TempDir(), "TestCodexTerminalConnectionSurvivesExec", []string{testCodexConnectionServer + "=" + socket},
		CodexConnection{Route: constants.RunConnectionTerminalLocal, ThreadID: testCodexConnectionThread, Controller: true})
}

func serveCodexTerminalConnectionFixture(peer *wsrpctest.Peer) {
	if peer.Upgrade() != nil {
		return
	}
	for {
		frame, err := peer.ReadFrame()
		if err != nil {
			return
		}
		var request struct {
			ID     int
			Method string
		}
		if json.Unmarshal(frame.Payload, &request) != nil {
			return
		}
		result := `{}`
		switch request.Method {
		case "initialize", "environment/add":
		case "initialized":
			continue
		case "thread/start":
			result = `{"thread":{"id":"` + testCodexConnectionThread + `","status":{"type":"idle"}}}`
		default:
			return
		}
		if peer.Send(wsrpctest.Text(fmt.Sprintf(`{"id":%d,"result":%s}`, request.ID, result))) != nil {
			return
		}
	}
}

func checkCodexExecChild(t *testing.T, home, test string, env []string, want CodexConnection) {
	t.Helper()
	scope := CodexConnectionScope{LockDir: filepath.Join(home, "locks"), Account: "main", Home: home}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+test+"$")
	cmd.Env = append([]string{"HOME=" + home, testCodexConnectionRoot + "=" + home}, env...)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if err := stdout.(*os.File).SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "ready\n" || err != nil {
		t.Fatalf("exec child readiness: %q, %v", line, err)
	}
	pid := cmd.Process.Pid
	want.PID = pid
	requireCodexConnections(t, scope, pid, []CodexConnection{want})
	for _, value := range env {
		if socket, ok := strings.CutPrefix(value, testCodexConnectionServer+"="); ok {
			generation := CodexAppServerGeneration(socket, os.Getpid())
			if got, err := HasInitializedCodexAppServer(scope, generation, want.Route); err != nil || !got {
				t.Fatalf("relay did not publish the initialized server in the client receipt: %v", err)
			}
		}
	}
	if _, err := fmt.Fprintln(stdin, "release"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	requireCodexConnections(t, scope, pid, nil)
}

func requireCodexConnections(t *testing.T, scope CodexConnectionScope, pid int, want []CodexConnection) {
	t.Helper()
	got, err := ObserveCodexConnections(scope, pid)
	if err != nil || got == nil || !slices.Equal(got, want) {
		t.Fatalf("connections=%+v err=%v, want %+v", got, err, want)
	}
}

func TestCodexConnectionPublishesTerminalThreadWriteAuthority(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	for _, tc := range []struct {
		name          string
		writer, bound bool
	}{
		{"controller", true, true},
		{"binding failed", true, false},
		{"viewer", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := CodexConnectionScope{LockDir: t.TempDir(), Account: "main", Home: t.TempDir()}
			policy := newCodexTerminalPolicy(CodexTerminalConfig{
				LockDir: scope.LockDir, Directory: scope.Home, ResumeID: id,
			}, "terminal-main", func(threadID string) bool { return threadID == id })
			t.Cleanup(policy.release)
			called := false
			policy.bindResume = func(thread string) bool {
				if !tc.writer || called || thread != id {
					t.Fatalf("unexpected resume binding for %q", thread)
				}
				called = true
				return tc.bound
			}
			if !tc.writer {
				lease, err := lock.Acquire(scope.LockDir, "codex-terminal-thread-"+id)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(lease.Release)
			}
			pid := os.Getpid()
			policy.connection = registerCodexConnection(codexConnectionLaunch{
				Scope: scope, Route: constants.RunConnectionTerminalLocal, ServerGeneration: "engine",
			}, pid)
			if policy.connection == nil {
				t.Fatal("terminal connection registration failed")
			}
			t.Cleanup(policy.connection.close)
			base := CodexConnection{PID: pid, Route: constants.RunConnectionTerminalLocal}
			requireCodexConnections(t, scope, 0, []CodexConnection{base})
			if forward, _, err := policy.request([]byte(`{"id":1,"method":"thread/resume","params":{"threadId":"` + id + `"}}`)); err != nil || forward == nil {
				t.Fatalf("resume rejected: %v", err)
			}
			requireCodexConnections(t, scope, 0, []CodexConnection{base})
			if forward, err := policy.observe([]byte(`{"id":1,"result":{"thread":{"id":"` + id + `","status":{"type":"idle"}}}}`)); err != nil || !forward {
				t.Fatalf("resume response rejected: %v", err)
			}
			if called != tc.writer {
				t.Fatalf("resume binding called=%t, writer=%t", called, tc.writer)
			}
			base.ThreadID, base.Controller = id, tc.writer
			if tc.bound {
				base.QueueReady, base.QueueGeneration = true, "engine"
				requireCodexConnections(t, scope, 0, []CodexConnection{base})
				return
			}
			requireCodexConnections(t, scope, 0, []CodexConnection{base})
			const turn = `{"id":2,"method":"turn/start","params":{"threadId":"` + id + `"}}`
			if !tc.writer {
				if forward, _, err := policy.request([]byte(turn)); err != nil || forward != nil {
					t.Fatalf("viewer turn forwarded: %s (%v)", forward, err)
				}
				return
			}
			for _, reply := range []string{
				`{"id":2,"error":{"code":-32602}}`,
				`{"id":2,"result":{}}`,
				`{"id":2,"error":{},"result":{"turn":{"id":"other"}}}`,
				`{"id":2,"result":{"turn":{"id":"accepted"}}}`,
			} {
				if forward, _, err := policy.request([]byte(turn)); err != nil || forward == nil {
					t.Fatalf("controller turn rejected: %v", err)
				}
				if _, err := policy.observe([]byte(`{"id":3,"result":{"turn":{"id":"other"}}}`)); err != nil {
					t.Fatal(err)
				}
				requireCodexConnections(t, scope, 0, []CodexConnection{base})
				if _, err := policy.observe([]byte(reply)); err != nil {
					t.Fatal(err)
				}
			}
			for _, method := range []string{"thread/unsubscribe", "thread/closed"} {
				base.QueueReady, base.QueueGeneration = true, "engine"
				requireCodexConnections(t, scope, 0, []CodexConnection{base})
				if forward, _, err := policy.request([]byte(turn)); err != nil || forward == nil {
					t.Fatalf("pending turn: %v", err)
				}
				if method == "thread/unsubscribe" {
					if forward, _, err := policy.request([]byte(`{"id":5,"method":"thread/unsubscribe","params":{"threadId":"` + id + `"}}`)); err != nil || forward == nil {
						t.Fatalf("unsubscribe: %v", err)
					}
				} else if _, err := policy.observe([]byte(`{"method":"thread/closed","params":{"threadId":"` + id + `"}}`)); err != nil {
					t.Fatal(err)
				}
				base.QueueReady, base.QueueGeneration = false, ""
				const accepted = `{"id":2,"result":{"turn":{"id":"accepted"}}}`
				if _, err := policy.observe([]byte(accepted)); err != nil {
					t.Fatal(err)
				}
				requireCodexConnections(t, scope, 0, []CodexConnection{base})
				if forward, _, err := policy.request([]byte(turn)); err != nil || forward == nil {
					t.Fatalf("new turn: %v", err)
				}
				if _, err := policy.observe([]byte(accepted)); err != nil {
					t.Fatal(err)
				}
			}
			base.QueueReady, base.QueueGeneration = true, "engine"
			requireCodexConnections(t, scope, 0, []CodexConnection{base})
			const other = "12345678-1234-1234-1234-123456789abd"
			if forward, _, err := policy.request([]byte(`{"id":4,"method":"thread/start"}`)); err != nil || forward == nil {
				t.Fatalf("second thread rejected: %v", err)
			}
			if _, err := policy.observe([]byte(`{"id":4,"result":{"thread":{"id":"` + other + `"}}}`)); err != nil {
				t.Fatal(err)
			}
			requireCodexConnections(t, scope, 0, []CodexConnection{base, {
				PID: pid, Route: constants.RunConnectionTerminalLocal, ThreadID: other, Controller: true,
			}})
		})
	}
}

func TestResumeQueueNeedsOneVerifiedExecutor(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const env = `{"environmentId":"terminal-a","cwd":"/work"}`
	for _, tc := range []struct {
		name, selected string
		want           bool
	}{
		{"confirmed", "[" + env + "]", true},
		{"absent", "null", false},
		{"multiple", "[" + env + "," + env + "]", false},
		{"another executor", `[{"environmentId":"terminal-b","cwd":"/work"}]`, false},
		{"different directory", `[{"environmentId":"terminal-a","cwd":"/elsewhere"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
				if err := peer.Upgrade(); err != nil {
					return err
				}
				for i, method := range []string{"initialize", "initialized", "thread/read", "thread/settings/update", "thread/read"} {
					frame, err := peer.ReadFrame()
					if err != nil {
						return err
					}
					var request codexTerminalMessage
					if err := json.Unmarshal(frame.Payload, &request); err != nil || request.Method != method {
						return fmt.Errorf("expected %s, got %s", method, frame.Payload)
					}
					if method == "initialized" {
						continue
					}
					result := "{}"
					if i >= 2 && request.Params["threadId"] != thread {
						return fmt.Errorf("wrong thread: %s", frame.Payload)
					}
					if method == "thread/read" {
						environments := tc.selected
						if i == 2 {
							environments = `[{"environmentId":"old-terminal","cwd":"/work"}]`
						}
						result = fmt.Sprintf(`{"thread":{"id":%q,"status":{"type":"idle"},"environments":%s}}`, thread, environments)
					} else if i == 3 {
						selected, _ := request.Params["environments"].([]any)
						if len(selected) != 1 {
							return fmt.Errorf("missing unique environment: %s", frame.Payload)
						}
						only, _ := selected[0].(map[string]any)
						if only["environmentId"] != "terminal-a" || only["cwd"] != "/work" || request.Params["cwd"] != "/work" || request.Params["approvalPolicy"] != "on-request" {
							return fmt.Errorf("wrong settings %s", frame.Payload)
						}
					}
					if err := peer.Send(wsrpctest.Text(fmt.Sprintf(`{"id":%s,"result":%s}`, request.ID, result))); err != nil {
						return err
					}
				}
				return nil
			})
			p := newCodexTerminalPolicy(CodexTerminalConfig{Socket: socket, Directory: "/work", AutoReview: true}, "terminal-a", nil)
			params := map[string]any{"threadId": thread}
			p.applyTurn(params)
			got := bindCodexResume(t.Context(), socket, CodexAppServerGeneration(socket, os.Getpid()), thread, "terminal-a", "/work", params)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("bound=%v want %v", got, tc.want)
			}
		})
	}
}

func TestObserveCodexThreadUsesBoundedReadOnlyRPC(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const other = "12345678-1234-1234-1234-123456789abd"
	next := fmt.Sprintf(`{"data":[%q],"nextCursor":"page-two"}`, other)
	found := fmt.Sprintf(`{"data":[%q],"nextCursor":null}`, thread)
	for _, tc := range []struct {
		name  string
		pages []string
		read  string
		load  CodexThreadLoad
		state string
	}{
		{"found across pages", []string{next, found}, `"result":{"thread":{"id":"` + thread + `","status":{"type":"idle"}}}`, CodexThreadLoaded, "idle"},
		{"absent from complete list", []string{fmt.Sprintf(`{"data":[%q],"nextCursor":null}`, other)}, "", CodexThreadUnloaded, ""},
		{"repeated cursor", []string{next, next}, "", CodexThreadUnknown, ""},
		{"malformed list", []string{`{"data":null}`}, "", CodexThreadUnknown, ""},
		{"read error", []string{found}, `"error":{"code":-32000,"message":"private diagnostic"}`, CodexThreadLoaded, ""},
		{"ambiguous envelope", []string{found}, `"error":{},"result":{"thread":{"id":"` + thread + `","status":{"type":"idle"}}}`, CodexThreadLoaded, ""},
		{"mismatched thread", []string{found}, `"result":{"thread":{"id":"` + other + `","status":{"type":"idle"}}}`, CodexThreadLoaded, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
				if err := peer.Upgrade(); err != nil {
					return err
				}
				methods := append([]string{"initialize", "initialized"}, slices.Repeat([]string{"thread/loaded/list"}, len(tc.pages))...)
				if tc.read != "" {
					methods = append(methods, "thread/read")
				}
				for index, method := range methods {
					frame, err := peer.ReadFrame()
					if err != nil {
						return err
					}
					var req struct {
						ID     int
						Method string
						Params struct {
							Limit  int
							Cursor string
						}
					}
					if err := json.Unmarshal(frame.Payload, &req); err != nil || req.Method != method {
						return fmt.Errorf("invalid %s request: %s (%v)", method, frame.Payload, err)
					}
					switch method {
					case "initialize":
						if err := peer.Send(wsrpctest.Text(`{"id":1,"result":{}}`)); err != nil {
							return err
						}
					case "thread/loaded/list":
						cursor := ""
						if index > 2 {
							cursor = "page-two"
						}
						if req.ID != index || req.Params.Limit != 32 || req.Params.Cursor != cursor {
							return fmt.Errorf("thread/loaded/list requested %s", frame.Payload)
						}
						if err := peer.Send(wsrpctest.Text(fmt.Sprintf(`{"id":%d,"result":%s}`, index, tc.pages[index-2]))); err != nil {
							return err
						}
					case "thread/read":
						if want := fmt.Sprintf(`{"id":%d,"method":"thread/read","params":{"includeTurns":false,"threadId":%q}}`, index, thread); string(frame.Payload) != want {
							return fmt.Errorf("unexpected read request: %s", frame.Payload)
						}
						if err := peer.Send(wsrpctest.Text(fmt.Sprintf(`{"id":%d,%s}`, index, tc.read))); err != nil {
							return err
						}
					}
				}
				frame, err := peer.ReadFrame()
				if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
					return fmt.Errorf("expected close after observation: %s (%v)", frame.Payload, err)
				}
				return nil
			})
			load, state := ObserveCodexThread(t.Context(), socket, thread, (&net.Dialer{}).DialContext)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if load != tc.load || state != tc.state {
				t.Fatalf("thread load=%v state=%q, want %v and %q", load, state, tc.load, tc.state)
			}
		})
	}
}

func TestCodexThreadNotLoadedRequiresCanonicalResponseID(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         bool
	}{
		{"canonical", `"id":2`, true},
		{"canonical with unrelated metadata", `"id":2,"jsonrpc":"2.0","trace":"ignored"`, true},
		{"uppercase", `"ID":2`, false},
		{"matching alias with wrong canonical ID", `"id":3,"ID":2`, false},
		{"duplicate alias with matching canonical ID", `"id":2,"ID":2`, false},
		{"conflicting alias before matching canonical ID", `"ID":3,"id":2`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
				if err := peer.Upgrade(); err != nil {
					return err
				}
				for _, step := range []struct{ method, reply string }{
					{"initialize", `{"id":1,"result":{}}`},
					{"initialized", ""},
					{"thread/read", fmt.Sprintf(`{%s,"result":{"thread":{"id":%q,"status":{"type":"notLoaded"}}}}`, tc.fields, testCodexConnectionThread)},
				} {
					frame, err := peer.ReadFrame()
					if err != nil || !strings.Contains(string(frame.Payload), `"method":"`+step.method+`"`) {
						return fmt.Errorf("expected %s request: %s (%v)", step.method, frame.Payload, err)
					}
					if step.reply != "" {
						if err := peer.Send(wsrpctest.Text(step.reply)); err != nil {
							return err
						}
					}
				}
				return nil
			})
			got := codexThreadNotLoaded(t.Context(), socket, testCodexConnectionThread)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("resume accepted notLoaded evidence = %t, want %t", got, tc.want)
			}
		})
	}
}
