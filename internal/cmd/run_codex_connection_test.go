package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestRunCodexConnectionStatusThreadTurnState(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	app := testApp(t, nil)
	scope := registerCodexStatusAccount(t, app, "side")
	for _, tc := range []struct {
		name, status, want, responseID string
	}{
		{"active", `{"type":"active","activeFlags":[]}`, `"active"`, `"id":3`},
		{"idle after active", `{"type":"idle"}`, `"idle"`, `"id":3`},
		{"system error", `{"type":"systemError"}`, `null`, `"id":3`},
		{"unloaded after list", `{"type":"notLoaded"}`, `null`, `"id":3`},
		{"unknown", `{"type":"future"}`, `null`, `"id":3`},
		{"ambiguous", `{"type":"active","type":"idle"}`, `null`, `"id":3`},
		{"malformed", `{"type":false}`, `null`, `"id":3`},
		{"idle with active flags", `{"type":"idle","activeFlags":null}`, `null`, `"id":3`},
		{"missing active flags", `{"type":"active"}`, `null`, `"id":3`},
		{"unknown active flag", `{"type":"active","activeFlags":["future"]}`, `null`, `"id":3`},
		{"missing status", `null`, `null`, `"id":3`},
		{"uppercase response ID", `{"type":"idle"}`, `null`, `"ID":3`},
		{"matching alias with wrong canonical ID", `{"type":"idle"}`, `null`, `"id":4,"ID":3`},
		{"duplicate alias with matching canonical ID", `{"type":"idle"}`, `null`, `"id":3,"ID":3`},
		{"conflicting alias before matching canonical ID", `{"type":"idle"}`, `null`, `"ID":4,"id":3`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
				if err := peer.Upgrade(); err != nil {
					return err
				}
				for _, step := range []struct{ method, response string }{
					{"initialize", `{"id":1,"result":{}}`},
					{"initialized", ""},
					{"thread/loaded/list", fmt.Sprintf(`{"id":2,"result":{"data":[%q]}}`, thread)},
					{"thread/read", fmt.Sprintf(`{%s,"result":{"thread":{"id":%q,"status":%s,"preview":"private-result"}}}`, tc.responseID, thread, tc.status)},
				} {
					frame, err := peer.ReadFrame()
					if err != nil || !strings.Contains(string(frame.Payload), `"method":"`+step.method+`"`) {
						return fmt.Errorf("expected %s, got %s (%v)", step.method, frame.Payload, err)
					}
					if step.response != "" {
						if err := peer.Send(wsrpctest.Text(step.response)); err != nil {
							return err
						}
					}
				}
				return nil
			})
			const route = constants.RunConnectionTerminalLocal
			ref := pointOfficialQuotaFixtureAtSocket(t, scope.Home, socket, os.Getpid(), route)
			setCodexStatusReceipts(t, scope, route, runner.CodexAppServerGeneration(ref, os.Getpid()))
			code, raw := captureStdout(t, func() int {
				return app.runCodexConnectionStatus(t.Context(), commonOpts{Format: formatJSON}, "side", 0, thread)
			})
			mustExit(t, constants.ExitOK, code, raw)
			var report struct {
				Account string `json:"account"`
				Thread  struct {
					ID        string          `json:"id"`
					Loaded    *bool           `json:"loaded"`
					TurnState json.RawMessage `json:"turn_state"`
				} `json:"thread"`
			}
			if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Account != "side" ||
				report.Thread.ID != thread || report.Thread.Loaded == nil || !*report.Thread.Loaded ||
				string(report.Thread.TurnState) != tc.want || strings.Contains(raw, "private-result") {
				t.Fatalf("expected turn_state=%s for the loaded side thread: %s (%v)", tc.want, raw, err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRunCodexConnectionStatusRejectsUnboundPeerBeforeRPC(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const route = constants.RunConnectionTerminalLocal
	app := testApp(t, nil)
	side := registerCodexStatusAccount(t, app, "side")
	main := registerCodexStatusAccount(t, app, "main")
	mainSocket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
		if _, err := peer.BR.ReadByte(); !errors.Is(err, io.EOF) {
			return fmt.Errorf("misbound peer received data or was left open: %v", err)
		}
		return nil
	})
	mainRef := pointOfficialQuotaFixtureAtSocket(t, main.Home, mainSocket, os.Getpid(), route)
	sideRef := pointOfficialQuotaFixtureAtSocket(t, side.Home, mainSocket, os.Getppid(), route)
	for _, tc := range []struct {
		name, ref, generation string
		scope                 runner.CodexConnectionScope
		wantDials             int
	}{
		{"missing receipt", sideRef, "", side, 0},
		{"crossed account", mainRef, runner.CodexAppServerGeneration(mainRef, os.Getpid()), main, 0},
		{"stale generation", sideRef, runner.CodexAppServerGeneration(sideRef, os.Getpid()), side, 0},
		{"swapped peer", sideRef, runner.CodexAppServerGeneration(sideRef, os.Getppid()), side, 1},
	} {
		if !t.Run(tc.name, func(t *testing.T) {
			writeFile(t, filepath.Join(side.Home, codexTUIReference), tc.ref+"\nfixture-environment\n"+route)
			if tc.generation != "" {
				setCodexStatusReceipts(t, tc.scope, route, tc.generation)
			}
			dials := 0
			app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
				dials++
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			code, raw := captureStdout(t, func() int {
				return app.runCodexConnectionStatus(t.Context(), commonOpts{Format: formatJSON}, side.Account, 0, thread)
			})
			mustExit(t, constants.ExitOK, code, raw)
			var report codexConnectionReport
			if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Account != side.Account ||
				report.Thread == nil || report.Thread.ID != thread || report.Thread.Loaded != nil || report.Thread.TurnState != nil ||
				dials != tc.wantDials {
				t.Fatalf("unbound peer status after %d dials: %s (%v)", dials, raw, err)
			}
		}) {
			return
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func registerCodexStatusAccount(t *testing.T, app *App, name string) runner.CodexConnectionScope {
	t.Helper()
	if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, name), account.Account{
		Version: constants.SchemaVersion, Tool: constants.ToolCodex, Name: name,
	}); err != nil {
		t.Fatal(err)
	}
	return app.codexConnectionScope(name)
}

func setCodexStatusReceipts(t *testing.T, scope runner.CodexConnectionScope, route, generation string) {
	t.Helper()
	if generation == "" {
		t.Fatal("cannot determine fixture engine generation")
	}
	t.Cleanup(func() { hasInitializedCodexServer = runner.HasInitializedCodexAppServer })
	hasInitializedCodexServer = func(gotScope runner.CodexConnectionScope, gotGeneration, gotRoute string) (bool, error) {
		return gotScope == scope && gotGeneration == generation && gotRoute == route, nil
	}
}

func TestCodexConnectionStatusPIDFilterKeepsThreadController(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	const other = "12345678-1234-1234-1234-123456789abd"
	app := testApp(t, nil)
	scope := registerCodexStatusAccount(t, app, "side")
	connections := []runner.CodexConnection{
		{PID: 10, Route: constants.RunConnectionTerminalLocal, ThreadID: thread, Controller: true},
		{PID: 20, Route: constants.RunConnectionTerminalLocal, ThreadID: thread},
		{PID: 30, Route: constants.RunConnectionTerminalLocal, ThreadID: other, Controller: true},
	}
	t.Cleanup(func() { observeCodexConnections = runner.ObserveCodexConnections })
	observeCodexConnections = func(gotScope runner.CodexConnectionScope, pid int) ([]runner.CodexConnection, error) {
		if gotScope != scope || pid != 0 {
			return nil, fmt.Errorf("thread query must observe all connections for %s, got scope %q and PID %d", scope.Account, gotScope.Account, pid)
		}
		return connections, nil
	}
	code, raw := captureStdout(t, func() int {
		return app.runCodexConnectionStatus(t.Context(), commonOpts{Format: formatJSON}, scope.Account, 20, thread)
	})
	mustExit(t, constants.ExitOK, code, raw)
	var report codexConnectionReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Thread == nil {
		t.Fatalf("invalid report: %s (%v)", raw, err)
	}
	if report.Thread.Loaded == nil || *report.Thread.Loaded || report.Thread.TurnState != nil {
		t.Fatalf("missing server reference should report an unloaded thread: %s", raw)
	}
	if len(report.Connections) != 1 || report.Connections[0].PID != 20 || report.Connections[0].Controller ||
		report.Thread.ControllerPID == nil || *report.Thread.ControllerPID != 10 {
		t.Fatalf("PID filter lost the thread controller: rows=%+v, controller=%v", report.Connections, report.Thread.ControllerPID)
	}
}

func TestCodexTerminalVersionReason(t *testing.T) {
	for _, tc := range []struct {
		version string
		reason  string
	}{
		{"codex-cli 0.171.9\n", "codex_version_too_old"},
		{"codex-cli 0.172.0\n", ""},
		{"codex-cli 0.172.0-alpha.1\n", "codex_version_too_old"},
		{"codex-cli 0.172.0+build\n", ""},
		{"codex-cli unexpected 0.172.0\n", "codex_version_unknown"},
		{"different output\n", "codex_version_unknown"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var err error
			withRunWithEnv(t, func(_ context.Context, env []string, name string, args ...string) (string, string, int) {
				if name != "codex" || !slices.Equal(args, []string{"--version"}) || !slices.Equal(env, runner.Environ("TASK_CONTEXT")) {
					t.Fatalf("version probe with task context unset: %s %v, %v", name, args, env)
				}
				return tc.version, "", 0
			}, func() { err = codexTerminalVersionError(t.Context(), "codex", []string{"TASK_CONTEXT"}) })
			if tc.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			requireCodexConnectionReason(t, err, constants.ExitUnsupported, tc.reason)
		})
	}
}

func TestCodexSharedConnectionReasons(t *testing.T) {
	home := t.TempDir()
	ref := filepath.Join(home, codexTUIReference)
	for _, tc := range []struct {
		mode   string
		reason string
	}{
		{"shared", "connection_mode_mismatch"},
		{"terminal-local", "launch_environment_mismatch"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			writeFile(t, ref, "/fixture/app.sock\nother-environment\n"+tc.mode)
			err := checkCodexTUIConnection(home, "/fixture/app.sock", "codex", true, nil)
			requireCodexConnectionReason(t, err, constants.ExitLockBusy, tc.reason)
		})
	}
}

func TestCodexSharedLaunchReportsOnlyChangedEnvironmentNames(t *testing.T) {
	home := t.TempDir()
	const (
		socket      = "/fixture/app.sock"
		proxyBefore = "http://fixture:old-secret@proxy.invalid"
		proxyAfter  = "http://fixture:new-secret@proxy.invalid"
	)
	t.Setenv("HTTPS_PROXY", proxyBefore)
	t.Setenv("CODEX_CA_CERTIFICATE", "/fixture/first.pem")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("STARSHIP_SESSION_KEY", "parent-value")
	manifest := codexTUITerminalManifest(socket, "codex", nil)
	writeFile(t, filepath.Join(home, codexTUIReference), socket+"\n"+codexTUIHash(manifest)+"\nterminal-local")
	writeFile(t, filepath.Join(home, codexTUIEnvReference), manifest)
	t.Setenv("STARSHIP_SESSION_KEY", "child-value")
	if err := checkCodexTUIConnection(home, socket, "codex", true, nil); err != nil {
		t.Fatalf("terminal context prevented app-server reuse: %v", err)
	}
	t.Setenv("HTTPS_PROXY", proxyAfter)
	t.Setenv("CODEX_CA_CERTIFICATE", "/fixture/next.pem")
	t.Setenv("XDG_CONFIG_HOME", "/fixture/config")
	err := checkCodexTUIConnection(home, socket, "codex", true, nil)
	requireCodexConnectionReason(t, err, constants.ExitLockBusy, "launch_environment_mismatch")
	code, raw := captureStdout(t, func() int { return finish(commonOpts{Format: formatJSON}, err) })
	mustExit(t, constants.ExitLockBusy, code, raw)
	if !strings.Contains(raw, "CODEX_CA_CERTIFICATE, HTTPS_PROXY, XDG_CONFIG_HOME") {
		t.Fatalf("missing changed environment variable names: %s", raw)
	}
	for _, private := range []string{proxyBefore, proxyAfter, "/fixture/config", "/fixture/first.pem", "/fixture/next.pem", "STARSHIP_SESSION_KEY", "parent-value", "child-value"} {
		if strings.Contains(raw, private) || strings.Contains(manifest, private) {
			t.Fatal("launch diagnostic or reference exposed environment data")
		}
	}

	// Explicit executor-only settings remain supported. Both terminals must
	// agree on the server's routing even though their executor values differ.
	passed := []string{"HTTPS_PROXY", "LANG"}
	manifest = codexTUITerminalManifest(socket, "codex", passed)
	writeFile(t, filepath.Join(home, codexTUIReference), socket+"\n"+codexTUIHash(manifest)+"\nterminal-local")
	writeFile(t, filepath.Join(home, codexTUIEnvReference), manifest)
	t.Setenv("LANG", "fixture-locale")
	t.Setenv("HTTPS_PROXY", proxyBefore)
	if err := checkCodexTUIConnection(home, socket, "codex", true, passed); err != nil {
		t.Fatalf("explicit executor settings prevented app-server reuse: %v", err)
	}
	err = checkCodexTUIConnection(home, socket, "codex", true, nil)
	requireCodexConnectionReason(t, err, constants.ExitLockBusy, "launch_environment_mismatch")
	if !strings.Contains(err.Error(), "HTTPS_PROXY, LANG") {
		t.Fatalf("missing environment routing mismatch names: %v", err)
	}
}

func TestRunCodexSharedConfigLockBusyReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		lock string
	}{
		{"account", codexSharedRunLockName("side")},
		{"lifecycle", isolationLifecycleLockName(constants.ToolCodex)},
		{"previous server cleanup", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			if tc.lock != "" {
				held, err := lock.Acquire(app.Paths.LocksDir(), tc.lock)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(held.Release)
			} else {
				writeFile(t, filepath.Join(app.codexSharedRunHome("side"), codexTUIReference), "invalid reference")
			}
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				t.Fatal("child started despite a busy lock")
				return constants.ExitOK, nil
			})
			code, raw := captureStdout(t, func() int {
				return app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatJSON},
					runTarget{Tool: constants.ToolCodex, Account: "side"}, []string{"sh", "-c", "codex"})
			})
			mustExit(t, constants.ExitLockBusy, code, raw)
			var report errorReport
			if err := json.Unmarshal([]byte(raw), &report); err != nil || report.SchemaVersion != 1 ||
				report.ErrorCode != "lock_busy" || report.Reason != "lock_busy" {
				t.Fatalf("schema-version-1 lock_busy error and reason: %s (%v)", raw, err)
			}
		})
	}
}

func requireCodexConnectionReason(t *testing.T, err error, exit int, reason string) {
	t.Helper()
	var classified *cmdError
	if !errors.As(err, &classified) || classified.exit != exit {
		t.Fatalf("classified exit %d: %v", exit, err)
	}
	opts := commonOpts{Format: formatJSON, lockBusyReason: constants.RunReasonLockBusy}
	_, raw := captureStdout(t, func() int { return finish(opts, err) })
	var report errorReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.SchemaVersion != 1 || report.Reason != reason {
		t.Fatalf("schema-version-1 reason %q: %s (%v)", reason, raw, err)
	}
}
