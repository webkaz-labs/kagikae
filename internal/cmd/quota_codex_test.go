package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

const (
	officialQuotaFixtureWorkspace = "fixture-workspace"
	officialQuotaFixtureUser      = "fixture-user-primary"
	officialQuotaFixtureOtherUser = "fixture-user-alternative"
	officialQuotaFixtureResult    = `{"accountId":"fixture-workspace","rateLimits":{"primary":{"usedPercent":47,"windowDurationMins":300,"resetsAt":1800000000}}}`
)

func officialQuotaFixturePrincipal(user string) string {
	return `{"account":{"type":"chatgpt"},"userId":"` + user + `","workspaceRouting":{"chatgptAccountId":"` + officialQuotaFixtureWorkspace + `","backendOrigin":"https://chatgpt.com"}}`
}

func TestOfficialCodexQuotaRequiresUniqueStableRegistration(t *testing.T) {
	for _, tc := range []struct {
		name, secondUser, after, quota string
		wantRequest, wantSuccess       bool
	}{
		{"unique user in shared workspace", officialQuotaFixtureOtherUser, officialQuotaFixtureUser, officialQuotaFixtureResult, true, true},
		{"duplicate registration", officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureResult, false, false},
		{"other backend", officialQuotaFixtureOtherUser, officialQuotaFixtureUser, officialQuotaFixtureResult, false, false},
		{"changed user in same workspace", officialQuotaFixtureOtherUser, officialQuotaFixtureOtherUser, officialQuotaFixtureResult, true, false},
		{"different response workspace", officialQuotaFixtureOtherUser, officialQuotaFixtureUser, strings.Replace(officialQuotaFixtureResult, officialQuotaFixtureWorkspace, "foreign-workspace", 1), true, false},
		{"different login in selected store", officialQuotaFixtureOtherUser, officialQuotaFixtureUser, officialQuotaFixtureResult, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			app := testApp(t, env)
			home := app.codexSharedRunHome("main")
			env["CODEX_HOME"] = home
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			captureOfficialQuotaFixture(t, app, "side", tc.secondUser)
			liveUser := officialQuotaFixtureUser
			if tc.name == "different login in selected store" {
				liveUser = officialQuotaFixtureOtherUser
			}
			payload, _ := quotaLiveLogin(liveUser, liveUser, officialQuotaFixtureWorkspace, app.Now().Add(-time.Hour))
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			mode := constants.RunConnectionShared
			if tc.wantSuccess {
				alias := filepath.Join(t.TempDir(), "selected-codex-home")
				if err := os.Symlink(home, alias); err != nil {
					t.Fatal(err)
				}
				env["CODEX_HOME"] = alias
				mode = constants.RunConnectionTerminalLocal
			}

			before := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
			if tc.name == "other backend" {
				before = strings.Replace(before, "https://chatgpt.com", "https://example.com", 1)
			}
			socket, done := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
				if err := peer.Upgrade(); err != nil {
					return err
				}
				type rpcStep struct{ request, reply string }
				expect := []rpcStep{
					{`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_quota_probe","version":"0.1.0"}}}`, `{"id":1,"result":{}}`},
					{`{"method":"initialized"}`, ""},
					{`{"id":2,"method":"account/read","params":{"refreshToken":false}}`, `{"id":2,"result":` + before + `}`},
				}
				if tc.wantRequest {
					expect = append(
						expect,
						rpcStep{`{"id":3,"method":"account/rateLimits/read"}`, `{"id":3,"result":` + tc.quota + `}`},
						rpcStep{`{"id":4,"method":"account/read","params":{"refreshToken":false}}`, `{"id":4,"result":` + officialQuotaFixturePrincipal(tc.after) + `}`},
					)
				}
				for _, exchange := range expect {
					frame, err := peer.ReadFrame()
					if err != nil {
						return err
					}
					if frame.Op != wsrpctest.OpText || string(frame.Payload) != exchange.request {
						return fmt.Errorf("unexpected RPC request %q", frame.Payload)
					}
					if strings.Contains(exchange.request, "rateLimits/read") {
						setup, err := lock.Acquire(app.Paths.LocksDir(), "codex-tui-setup-main")
						if err != nil {
							return fmt.Errorf("quota blocked concurrent launch setup: %w", err)
						}
						setup.Release()
						for _, name := range []string{constants.ToolCodex, "codex-tui-clients-main", "codex-shared-run-main"} {
							competing, err := lock.Acquire(app.Paths.LocksDir(), name)
							if !errors.Is(err, lock.ErrBusy) {
								competing.Release()
								return fmt.Errorf("quota allowed competing exclusive access to %q: %v", name, err)
							}
						}
					}
					if exchange.reply != "" {
						if err := peer.Send(wsrpctest.Text(exchange.reply)); err != nil {
							return err
						}
					}
				}
				frame, err := peer.ReadFrame()
				if (errors.Is(err, io.EOF) && !tc.wantSuccess) || (err == nil && frame.Op == wsrpctest.OpClose) {
					return nil
				}
				return fmt.Errorf("expected quota connection to end with no other RPCs, got %q: %v", frame.Payload, err)
			})
			current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(current, os.Getpid()))

			code, stdout, stderr := captureBoth(t, func() int {
				return runOfficialCodexQuota(t.Context(), app, commonOpts{Format: formatJSON})
			})
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if (code == 0) != tc.wantSuccess {
				t.Fatalf("exit=%d, want success %v: %s%s", code, tc.wantSuccess, stdout, stderr)
			}
			if tc.wantSuccess && (!strings.Contains(stdout, `"account": "main"`) || !strings.Contains(stdout, `"used_percent": 47`)) {
				t.Fatalf("the verified account and window were not reported: %s", stdout)
			}
			for _, private := range []string{officialQuotaFixtureWorkspace, officialQuotaFixtureUser, officialQuotaFixtureOtherUser, "foreign-workspace", home, socket} {
				if strings.Contains(stdout+stderr, private) {
					t.Fatal("official quota reported private routing data")
				}
			}
			if got := readFile(t, filepath.Join(home, "auth.json")); got != string(payload) {
				t.Fatal("quota altered the fictional login")
			}
		})
	}
}

func TestOfficialCodexQuotaRefusesUnverifiedWriterWithoutStartingOne(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
	}{
		{"ordinary home with a declared upstream control path", "codex_app_server_unverified"},
		{"idle private home", "codex_store_exclusivity_unverified"},
		{"missing private home", "codex_app_server_unverified"},
		{"dangling standalone home alias", "codex_app_server_unverified"},
		{"case alias of managed home", "codex_app_server_unverified"},
		{"symbolic server reference", "codex_app_server_unverified"},
		{"owned peer rejects WebSocket upgrade", "codex_app_server_unverified"},
		{"busy lease without a server reference", "codex_app_server_unverified"},
		{"orphan server reference", "codex_app_server_unverified"},
		{"uninitialized managed server", "codex_app_server_unverified"},
		{"live client from previous managed server", "codex_app_server_unverified"},
		{"different socket peer PID", "codex_app_server_unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			app := testApp(t, env)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			home := app.codexSharedRunHome("main")
			if tc.name != "missing private home" {
				if err := os.MkdirAll(home, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			env["CODEX_HOME"] = home
			app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
				t.Error("the unverified endpoint must not be dialed")
				return nil, errors.New("unexpected dial")
			}
			var done <-chan error
			switch tc.name {
			case "ordinary home with a declared upstream control path":
				delete(env, "CODEX_HOME")
				writeFile(t, filepath.Join(app.Env.Home, ".codex", "app-server-control", "app-server-control.sock"), "")
			case "busy lease without a server reference":
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			case "orphan server reference":
				writeFile(t, filepath.Join(home, codexTUIReference), "fictional stale resource")
			case "dangling standalone home alias":
				alias := filepath.Join(app.Env.Home, "external-alias")
				if err := os.Symlink(app.codexSharedRunHome("side"), alias); err != nil {
					t.Fatal(err)
				}
				env["CODEX_HOME"] = alias
			case "case alias of managed home":
				alias := filepath.Join(filepath.Dir(home), ".SHARED-RUN")
				info, err := os.Stat(home)
				if err != nil {
					t.Fatal(err)
				}
				aliasInfo, err := os.Stat(alias)
				if err != nil || !os.SameFile(info, aliasInfo) {
					t.Skip("fixture requires a case-insensitive filesystem")
				}
				env["CODEX_HOME"] = alias
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			case "symbolic server reference":
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
				socket, _ := wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
				current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), constants.RunConnectionShared)
				observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionShared, runner.CodexAppServerGeneration(current, os.Getpid()))
				ref := filepath.Join(home, codexTUIReference)
				saved := filepath.Join(home, "foreign-ref")
				if err := os.Rename(ref, saved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(saved, ref); err != nil {
					t.Fatal(err)
				}
			case "owned peer rejects WebSocket upgrade":
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
				socket, peerDone := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
					if _, err := peer.ReadUpgrade(); err != nil {
						return err
					}
					_, err := io.WriteString(peer.Conn, "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\n\r\n")
					return err
				})
				done = peerDone
				current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), constants.RunConnectionShared)
				observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionShared, runner.CodexAppServerGeneration(current, os.Getpid()))
				app.dialUnix = (&net.Dialer{}).DialContext
			case "uninitialized managed server", "live client from previous managed server":
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
				socket, _ := wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
				if tc.name == "live client from previous managed server" {
					old := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), constants.RunConnectionShared)
					observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionShared, runner.CodexAppServerGeneration(old, os.Getpid()))
				}
				pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), constants.RunConnectionShared)
			case "different socket peer PID":
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
				socket, peerDone := wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
					if _, err := peer.BR.ReadByte(); !errors.Is(err, io.EOF) {
						return fmt.Errorf("unverified socket received data or was not closed: %v", err)
					}
					return nil
				})
				done = peerDone
				pid := os.Getppid()
				current := pointOfficialQuotaFixtureAtSocket(t, home, socket, pid, constants.RunConnectionShared)
				observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionShared, runner.CodexAppServerGeneration(current, pid))
				app.dialUnix = (&net.Dialer{}).DialContext
			}

			// TestMain rejects any attempt to start an owned stdio credential writer.
			code, stdout, stderr := captureBoth(t, func() int {
				return runOfficialCodexQuota(t.Context(), app, commonOpts{Format: formatJSON})
			})
			if done != nil {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			var report errorReport
			if err := json.Unmarshal([]byte(stdout), &report); code == 0 || err != nil || report.Reason != tc.reason {
				t.Fatalf("exit=%d reason=%q want=%q: %s%s", code, report.Reason, tc.reason, stdout, stderr)
			}
			for _, private := range []string{home, officialQuotaFixtureUser, officialQuotaFixtureWorkspace} {
				if strings.Contains(stdout+stderr, private) {
					t.Fatal("official quota error reported private routing data")
				}
			}
		})
	}
}

func TestOfficialCodexQuotaKeepsStandaloneReadingOnSelectedHome(t *testing.T) {
	for _, change := range []string{"default home", "selected alias changes", "canonical home changes"} {
		t.Run(change, func(t *testing.T) {
			envVars := map[string]string{}
			app := testApp(t, envVars)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			binary := filepath.Join(app.Env.Home, "bin", "codex")
			home := filepath.Join(app.Env.Home, ".codex")
			managed := app.codexSharedRunHome("main")
			for _, dir := range []string{home, managed} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			resolved, err := filepath.EvalSymlinks(home)
			if err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(app.Env.Home, "codex-alias")
			if change != "default home" {
				if err := os.Symlink(home, alias); err != nil {
					t.Fatal(err)
				}
				envVars["CODEX_HOME"] = alias
			}
			app.Env.LookPath = func(string) (string, error) {
				switch change {
				case "selected alias changes":
					if err := os.Remove(alias); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(managed, alias); err != nil {
						t.Fatal(err)
					}
				case "canonical home changes":
					if err := os.Rename(home, home+"-old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(managed, home); err != nil {
						t.Fatal(err)
					}
				}
				return binary, nil
			}
			// A server for the same account in its private home has a separate store.
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("standalone read tried to connect to a different credential store")
				return nil, errors.New("unexpected dial")
			}
			original := runner.RunOwnedStdio
			t.Cleanup(func() { runner.RunOwnedStdio = original })
			var input officialQuotaTestPipe
			runner.RunOwnedStdio = func(_ context.Context, executable, workdir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
				if change == "canonical home changes" {
					t.Fatal("standalone route launched after the approved home was replaced")
				}
				if executable != binary || !filepath.IsAbs(workdir) || len(args) != 7 || args[0] != "app-server" ||
					len(env) != 3 || env[0] != "HOME="+app.Env.Home || env[1] != "CODEX_HOME="+resolved {
					t.Fatal("standalone read did not pin the approved canonical home")
				}
				principal := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
				wire := "{\"id\":1,\"result\":{}}\n" +
					"{\"id\":2,\"result\":" + principal + "}\n" +
					"{\"id\":3,\"result\":" + officialQuotaFixtureResult + "}\n" +
					"{\"id\":4,\"result\":" + principal + "}\n"
				return exchange(&input, strings.NewReader(wire))
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return runOfficialCodexQuota(t.Context(), app, commonOpts{Format: formatJSON})
			})
			if change == "canonical home changes" {
				var report errorReport
				if err := json.Unmarshal([]byte(stdout), &report); code == 0 || err != nil || report.Reason != "codex_app_server_unverified" {
					t.Fatalf("replaced home exit=%d: %s%s", code, stdout, stderr)
				}
				return
			}
			if code != 0 || !strings.Contains(stdout, `"account": "main"`) ||
				strings.Count(input.String(), `"method":"account/rateLimits/read"`) != 1 {
				t.Fatalf("standalone quota exit=%d: %s%s", code, stdout, stderr)
			}
		})
	}
}

type officialQuotaTestPipe struct{ bytes.Buffer }

func (*officialQuotaTestPipe) Close() error { return nil }

func captureOfficialQuotaFixture(t *testing.T, app *App, name, user string) {
	t.Helper()
	ref := account.SecretRef(constants.ToolCodex, name, "auth")
	item := account.Account{
		Tool: constants.ToolCodex, Name: name, CapturedAt: app.Now(),
		Artifacts: map[string]account.Artifact{"auth": {Present: true, SecretRef: ref}},
	}
	if err := account.Save(app.Paths.AccountDir(item.Tool, item.Name), item); err != nil {
		t.Fatal(err)
	}
	payload, _ := quotaLiveLogin(user, user, officialQuotaFixtureWorkspace, app.Now().Add(-time.Hour))
	if err := testBackend(t, app).Set(t.Context(), ref, payload); err != nil {
		t.Fatal(err)
	}
}

func holdQuotaFixtureLease(t *testing.T, app *App, name string) {
	t.Helper()
	lease, err := lock.Acquire(app.Paths.LocksDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lease.Release)
}

func observeOfficialQuotaFixtureTerminal(t *testing.T, app *App, mode, initializedGeneration string) {
	t.Helper()
	if initializedGeneration == "" {
		t.Fatal("cannot determine the fixture engine generation")
	}
	original := hasInitializedCodexServer
	t.Cleanup(func() { hasInitializedCodexServer = original })
	hasInitializedCodexServer = func(scope runner.CodexConnectionScope, generation, route string) (bool, error) {
		if scope != app.codexConnectionScope("main") || route != mode {
			t.Fatal("quota observed connections for a different credential store or route")
		}
		return generation == initializedGeneration, nil
	}
}

func pointOfficialQuotaFixtureAtSocket(t *testing.T, home, peer string, pid int, mode string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "app.sock")
	if err := os.Symlink(peer, socket); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, runner.CodexTUIProcessFile), strconv.Itoa(pid))
	writeFile(t, filepath.Join(home, codexTUIReference), socket+"\nfixture-environment\n"+mode)
	return socket
}

func TestManagedCodexLoginRequiresVerifiedServerAndAccount(t *testing.T) {
	for _, tc := range []struct {
		name, result, want string
		initialized, stale bool
	}{
		{"matching sign-in", officialQuotaFixturePrincipal(officialQuotaFixtureUser), constants.QuotaManagedLoginSignedIn, true, false},
		{"explicitly signed out", `{"account":null,"requiresOpenaiAuth":true}`, constants.QuotaManagedLoginRequired, true, false},
		{"other sign-in", officialQuotaFixturePrincipal(officialQuotaFixtureOtherUser), "", true, false},
		{"missing account field", `{"requiresOpenaiAuth":true}`, "", true, false},
		{"contradictory logged-out reply", `{"account":null,"requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"fixture-workspace"}}`, "", true, false},
		{"uninitialized engine", officialQuotaFixturePrincipal(officialQuotaFixtureUser), "", false, false},
		{"account recaptured since report inventory", officialQuotaFixturePrincipal(officialQuotaFixtureUser), "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{"CODEX_HOME": filepath.Join(t.TempDir(), "unmanaged")})
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			home := app.codexSharedRunHome("main")
			payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, app.Now().Add(-time.Hour))
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			mode := constants.RunConnectionTerminalLocal
			var socket string
			var done <-chan error
			if tc.initialized && !tc.stale {
				socket, done = wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
					if err := peer.Upgrade(); err != nil {
						return err
					}
					for _, step := range []struct{ request, reply string }{
						{`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_quota_probe","version":"0.1.0"}}}`, `{"id":1,"result":{}}`},
						{`{"method":"initialized"}`, ""},
						{`{"id":2,"method":"account/read","params":{"refreshToken":false}}`, `{"id":2,"result":` + tc.result + `}`},
					} {
						frame, err := peer.ReadFrame()
						if err != nil || frame.Op != wsrpctest.OpText || string(frame.Payload) != step.request {
							return fmt.Errorf("unexpected account status request: %q, %v", frame.Payload, err)
						}
						if step.reply != "" {
							if err := peer.Send(wsrpctest.Text(step.reply)); err != nil {
								return err
							}
						}
					}
					frame, err := peer.ReadFrame()
					if err != nil || frame.Op != wsrpctest.OpClose {
						return fmt.Errorf("wanted no further requests, got %q: %v", frame.Payload, err)
					}
					return nil
				})
			} else {
				socket, _ = wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
				app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("server was dialed for an unverified engine or capture")
					return nil, os.ErrPermission
				}
			}

			current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			generation := "different generation"
			if tc.initialized {
				generation = runner.CodexAppServerGeneration(current, os.Getpid())
			}
			observeOfficialQuotaFixtureTerminal(t, app, mode, generation)
			capturedAt := app.Now()
			if tc.stale {
				capturedAt = capturedAt.Add(-time.Minute)
			}
			report := quotaSnapshot{Accounts: []quotaAccount{
				{Tool: constants.ToolCodex, Account: "main", Credential: "expiring", generation: accountGeneration(capturedAt)},
				{Tool: constants.ToolCodex, Account: "side"},
			}}
			app.reportManagedCodexLogins(t.Context(), &report)
			if done != nil {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			first, second := report.Accounts[0], report.Accounts[1]
			if first.ManagedLogin != tc.want || first.Credential != "expiring" || second.ManagedLogin != "" {
				t.Fatalf("first row = %+v, second row = %+v; want managed login %q on the first only", first, second, tc.want)
			}
		})
	}
}
