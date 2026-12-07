package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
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
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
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

func TestManagedCodexCacheRespectsCaptureAndRolloutTime(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("listing requested provider usage despite a usable rollout")
		return nil, os.ErrPermission
	})}
	capturedAt := app.Now()
	now := capturedAt.Add(time.Hour)
	app.Now = func() time.Time { return now }
	reset := now.Add(time.Hour)
	rollout := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "sessions", "rollout.jsonl")
	for _, tc := range []struct {
		name                     string
		generation, receipt, end time.Time
		record                   time.Time
		want                     float64
	}{
		{"old record recently appended", capturedAt, now.Add(-time.Minute), reset, now.Add(-2 * time.Minute), 51},
		{"newer rollout event", capturedAt, now.Add(-time.Minute), reset, now.Add(-time.Second), 42},
		{"different capture", capturedAt.Add(-time.Second), now.Add(-time.Minute), reset, now.Add(-2 * time.Minute), 42},
		{"future receipt", capturedAt, now.Add(time.Second), reset, now.Add(-2 * time.Minute), 42},
		{"stale receipt with usable window", capturedAt, now.Add(-10 * time.Minute), reset, now.Add(-11 * time.Minute), 51},
		{"reset elapsed", capturedAt, now.Add(-time.Minute), now, now.Add(-2 * time.Minute), 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, rollout, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n"+
				`{"type":"response_item"}`+"\n", tc.record.Format(time.RFC3339Nano), reset.Unix()))
			if err := os.Chtimes(rollout, now, now); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(managedCodexUsageFile{SchemaVersion: constants.SchemaVersion, Accounts: map[string]managedCodexReceipt{"main": {
				CapturedAt: tc.generation, ReceivedAt: tc.receipt,
				Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 51, ResetsAt: tc.end}},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, app.Paths.ManagedCodexUsageFile(), string(data))
			for attempt := range 2 {
				report, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || len(report.Accounts[0].Usage.Windows) != 1 ||
					report.Accounts[0].Usage.Windows[0].UsedPercent != tc.want {
					t.Fatalf("listing %d = %+v, err = %v, want %.0f%%", attempt+1, report, err, tc.want)
				}
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			if owner, ok := cache.bySource(rollout, now); !ok || owner.Account != "main" {
				t.Fatal("listing lost the rollout's owner mapping")
			}
		})
	}
}

func TestManagedCodexReceiptDoesNotSuppressDueListingRequest(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	capturedAt := app.Now()
	now := capturedAt.Add(time.Hour)
	app.Now = func() time.Time { return now }
	reset := now.Add(time.Hour).Truncate(time.Second)
	window := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 48, ResetsAt: reset}
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": {
		CapturedAt: capturedAt, ReceivedAt: now.Add(-30 * time.Minute), Windows: []usagelimit.Window{window},
	}}, now)
	window.UsedPercent = 51
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
		ObservedAt: now.Add(-20 * time.Minute), Windows: []usagelimit.Window{window},
	}}})
	requests := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolCodex, 70, reset, false)))}, nil
	})}
	for attempt := range 2 {
		report, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
		if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || len(report.Accounts[0].Usage.Windows) != 1 ||
			report.Accounts[0].Usage.Windows[0].UsedPercent != 70 || requests != 1 {
			t.Fatalf("listing %d = %+v, err = %v, requests = %d, want 70%% and one request", attempt+1, report, err, requests)
		}
	}
}

func TestManagedCodexWatchFallbackPreservesStateAndReceiptLifetime(t *testing.T) {
	received := time.Date(2026, time.June, 12, 1, 0, 0, 0, time.UTC)
	cutoff := received.Add(managedCodexReceiptLifetime)
	key := toolAccount{constants.ToolCodex, "main"}
	receipt := managedCodexReceipt{
		CapturedAt: received.Add(-time.Hour), ReceivedAt: received,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 51}},
	}
	for _, tc := range []struct {
		name string
		at   time.Time
		gen  time.Time
		want bool
	}{
		{"just before expiry", cutoff.Add(-time.Nanosecond), receipt.CapturedAt, true},
		{"expired before publication", cutoff, receipt.CapturedAt, false},
		{"different registration", cutoff.Add(-time.Nanosecond), received, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaSnapshot{
				ObservedAt:      tc.at,
				managedFallback: map[toolAccount]managedCodexReceipt{key: receipt},
				Accounts: []quotaAccount{{
					Tool:       key.tool,
					Account:    key.account,
					State:      constants.QuotaCredentialChanged,
					generation: accountGeneration(tc.gen),
				}},
			}
			report.projectManagedCodexFallback()
			row := report.Accounts[0]
			if (row.Usage != nil) != tc.want || row.State != constants.QuotaCredentialChanged {
				t.Fatalf("publishing fallback at %s changed eligibility or collection state: %+v", tc.at, row)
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
		{"automatic renewal declined", officialQuotaFixturePrincipal(officialQuotaFixtureUser), constants.QuotaManagedLoginSignedIn, true, false},
		{"shared client may switch on the server", officialQuotaFixturePrincipal(officialQuotaFixtureUser), constants.QuotaManagedLoginSignedIn, true, false},
		{"explicitly signed out", `{"account":null,"requiresOpenaiAuth":true}`, constants.QuotaManagedLoginRequired, true, false},
		{"other sign-in", officialQuotaFixturePrincipal(officialQuotaFixtureOtherUser), "", true, false},
		{"missing account field", `{"requiresOpenaiAuth":true}`, "", true, false},
		{"contradictory logged-out reply", `{"account":null,"requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"fixture-workspace"}}`, "", true, false},
		{"uninitialized engine", officialQuotaFixturePrincipal(officialQuotaFixtureUser), "", false, false},
		{"account recaptured since report inventory", officialQuotaFixturePrincipal(officialQuotaFixtureUser), "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{"CODEX_HOME": filepath.Join(t.TempDir(), "unmanaged")})
			writeFile(t, app.ConfigPath, fmt.Sprintf("version = 1\nautomatic_login_maintenance = %t\n", tc.name != "automatic renewal declined"))
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			home := app.codexSharedRunHome("main")
			payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, app.Now().Add(-time.Hour))
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			mode := constants.RunConnectionTerminalLocal
			if tc.name == "shared client may switch on the server" {
				mode = constants.RunConnectionShared
			}
			var socket string
			var done <-chan error
			if tc.initialized && !tc.stale {
				socket, done = serveManagedCodexWatch(t, tc.result, "", false)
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
			collector := newQuotaCollector(app)
			if tc.name != "matching sign-in" {
				collector.managedCodexReadings = make(map[string]managedCodexQuotaReading)
				report.Accounts[0].managedQuotaDue = true
			}
			collector.observeManagedCodex(t.Context(), &report, true)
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

func serveManagedCodexWatch(t *testing.T, principal, quota string, allowEOF bool) (string, <-chan error) {
	t.Helper()
	return wsrpctest.Serve(t, func(peer *wsrpctest.Peer) error {
		if err := peer.Upgrade(); err != nil {
			return err
		}
		type step struct{ request, reply string }
		steps := []step{
			{`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_quota_probe","version":"0.1.0"}}}`, `{"id":1,"result":{}}`},
			{`{"method":"initialized"}`, ""},
			{`{"id":2,"method":"account/read","params":{"refreshToken":false}}`, `{"id":2,"result":` + principal + `}`},
		}
		if quota != "" {
			steps = append(steps, step{`{"id":3,"method":"account/rateLimits/read"}`, `{"id":3,"result":` + quota + `}`},
				step{`{"id":4,"method":"account/read","params":{"refreshToken":false}}`, `{"id":4,"result":` + principal + `}`})
		}
		for _, step := range steps {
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
		if allowEOF && errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil || frame.Op != wsrpctest.OpClose {
			return fmt.Errorf("wanted no further requests, got %q: %v", frame.Payload, err)
		}
		return nil
	})
}

func TestQuotaWatchManagedCodexPrecedesSavedGET(t *testing.T) {
	for _, tc := range []struct {
		name, route, quota string
		getStatus, wantGET int
		wantSource         string
		wantState          string
	}{
		{"terminal-local takes precedence over a rejected capture", constants.RunConnectionTerminalLocal, officialQuotaFixtureResult, http.StatusUnauthorized, 0, constants.UsageSourceAppServer, constants.QuotaSampled},
		{"shared route leaves the attempt to the capture", constants.RunConnectionShared, "", http.StatusOK, 1, constants.UsageSourceCache, constants.QuotaSampled},
		{"invalid quota response still consumes the attempt", constants.RunConnectionTerminalLocal, `{}`, http.StatusOK, 0, constants.UsageSourceCache, constants.QuotaRequestFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.QuotaManagedCodexServerEnv: "1", constants.QuotaManagedLoginEnv: "1"})
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			capturedAt := app.Now()
			now := capturedAt.Add(time.Hour)
			app.Now = func() time.Time { return now }
			cacheAt := now.Add(-11 * time.Minute)
			if tc.wantState == constants.QuotaRequestFailed {
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
					Tool: constants.ToolCodex, Account: "main", CapturedAt: capturedAt, ObservedAt: cacheAt, Origin: constants.UsageOriginRemote,
					Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 13, ResetsAt: now.Add(time.Hour)}},
				}}})
			}
			payload, bearer := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
			ref := account.SecretRef(constants.ToolCodex, "main", "auth")
			if err := testBackend(t, app).Set(t.Context(), ref, payload); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("main")
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), tc.quota, tc.wantState == constants.QuotaRequestFailed)
			current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), tc.route)
			observeOfficialQuotaFixtureTerminal(t, app, tc.route, runner.CodexAppServerGeneration(current, os.Getpid()))

			gets := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				gets++
				if req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer "+bearer ||
					req.Header.Get("ChatGPT-Account-Id") != officialQuotaFixtureWorkspace {
					t.Error("unexpected request for the saved capture")
				}
				body := quotaResponse(constants.ToolCodex, 28, now.Add(5*time.Hour), false)
				return &http.Response{StatusCode: tc.getStatus, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			ticks := make(chan time.Time)
			close(ticks)
			code, stdout, stderr := captureBoth(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
			})
			requireManagedCodexWatchExchange(t, done)
			if gets != tc.wantGET {
				t.Errorf("saved GET requests = %d, want %d", gets, tc.wantGET)
			}
			stream := json.NewDecoder(strings.NewReader(stdout))
			var baseline, report quotaSnapshot
			if code != constants.ExitOK || stream.Decode(&baseline) != nil || stream.Decode(&report) != nil || len(report.Accounts) != 1 ||
				baseline.Phase != constants.QuotaPhaseBaseline || report.Phase != constants.QuotaPhaseComplete || strings.Contains(stdout+stderr, bearer) {
				t.Fatalf("invalid watch output, exit=%d", code)
			}
			row := report.Accounts[0]
			var source string
			if row.Usage != nil {
				source = row.Usage.Source
			}
			if source != tc.wantSource || row.State != tc.wantState || row.ManagedLogin != constants.QuotaManagedLoginSignedIn || row.RequestAuthentication != "" {
				t.Errorf("usage source = %q, state = %q, managed login = %q, request auth = %q; want source %q, state %q, signed in, and no rejection",
					source, row.State, row.ManagedLogin, row.RequestAuthentication, tc.wantSource, tc.wantState)
			}
			if tc.wantState == constants.QuotaRequestFailed && (row.Usage == nil || row.Usage.ObservedAt != cacheAt.Format(time.RFC3339Nano) || len(row.Forecasts) != 0) {
				t.Error("failed quota request must preserve cache timing without producing a forecast")
			}
		})
	}
}

func TestQuotaWatchManagedCodexReplacesRecentCacheOnRefresh(t *testing.T) {
	for _, tc := range []struct {
		name         string
		withFiveHour bool
	}{
		{"weekly-only response", false},
		{"five-hour reset before second refresh", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testManagedCodexWatchRefresh(t, tc.withFiveHour)
		})
	}
}

func TestQuotaWatchManagedCodexFailedRetryReplaysPriorResponse(t *testing.T) {
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	app := testApp(t, nil)
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	now := app.Now().Add(time.Hour)
	app.Now = func() time.Time {
		now = now.Add(time.Millisecond)
		return now
	}
	const label = "main"
	home := app.codexSharedRunHome(label)
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, label, "auth"), payload); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "auth.json"), string(payload))
	holdQuotaFixtureLease(t, app, "codex-shared-run-main")
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("a saved GET followed a managed quota request")
		return nil, os.ErrInvalid
	})}
	collector := newQuotaCollector(app)
	collector.reportManagedLogin = true
	collector.managedCodexReadings = make(map[string]managedCodexQuotaReading)
	reset := now.Add(time.Hour).Truncate(time.Second)
	quota := fmt.Sprintf(`{"accountId":%q,"rateLimits":{"primary":null,"secondary":{"usedPercent":51,"windowDurationMins":10080,"resetsAt":%d}}}`, officialQuotaFixtureWorkspace, reset.Unix())
	collect := func(reply string, mayCloseEarly bool) quotaSnapshot {
		t.Helper()
		const mode = constants.RunConnectionTerminalLocal
		socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), reply, mayCloseEarly)
		current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
		observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(current, os.Getpid()))
		report, _, err := collector.collectUsage(t.Context(), true, false, nil)
		if err != nil || len(report.Accounts) != 1 {
			t.Fatalf("watch reply: %+v, %v", report, err)
		}
		requireManagedCodexWatchExchange(t, done)
		return report
	}
	first := collect(quota, false).Accounts[0]
	if first.Usage == nil || first.Usage.Source != constants.UsageSourceAppServer {
		t.Fatalf("first read did not come from App Server: %+v", first)
	}
	receivedAt := first.Usage.readingAt()
	retryAt := collector.attempts[toolAccount{constants.ToolCodex, label}].Add(usageReadingTTL)
	if usageOld(receivedAt, retryAt) {
		t.Fatal("fixture did not overlap the request cooldown and receipt freshness")
	}
	app.Now = func() time.Time { return retryAt }
	report := collect(`{}`, true)
	failed := report.Accounts[0]
	if failed.State != constants.QuotaRequestFailed || failed.ManagedLogin != constants.QuotaManagedLoginSignedIn ||
		failed.Usage == nil || failed.Usage.Source != constants.UsageSourceCache || failed.Usage.Observation == nil ||
		failed.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay || failed.Usage.Observation.At != "" ||
		!failed.Usage.readingAt().Equal(receivedAt) || len(failed.Usage.Windows) != 1 ||
		failed.Usage.Windows[0].UsedPercent != 51 || len(failed.Forecasts) != 0 {
		t.Fatalf("failed retry lost the cached value or reported a fresh response: %+v", failed)
	}
	report.ObservedAt = receivedAt.Add(-time.Nanosecond)
	collector.discardQuotaClockEvidence(&report, nil)
	if row := report.Accounts[0]; row.Usage != nil || row.State != constants.ForecastClockReversed || row.ManagedLogin != "" {
		t.Fatalf("clock rollback before publication retained future quota evidence: %+v", row)
	}
}

func requireManagedCodexWatchExchange(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not complete its App Server exchange")
	}
}

func testManagedCodexWatchRefresh(t *testing.T, withFiveHour bool) {
	t.Helper()
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	env := map[string]string{constants.QuotaManagedCodexServerEnv: "1", constants.QuotaManagedLoginEnv: "1", constants.QuotaRefreshGapsEnv: "1"}
	app := testApp(t, env)
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	if err := app.saveActive(map[string]string{constants.ToolCodex: "main"}, ""); err != nil {
		t.Fatal(err)
	}
	capturedAt := app.Now()
	now := capturedAt.Add(24*time.Hour + 987*time.Millisecond)
	watchTime := now
	app.Now = func() time.Time { return watchTime }
	reset := now.Add(5 * 24 * time.Hour).Truncate(time.Second)
	shortReset := now.Add(time.Minute).Truncate(time.Second)
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolCodex, Account: "main", CapturedAt: capturedAt, ObservedAt: now.Add(-8 * time.Minute), Origin: constants.UsageOriginRemote,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 48, ResetsAt: reset}},
	}}})
	home := app.codexSharedRunHome("main")
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(-time.Hour))
	writeFile(t, filepath.Join(home, "auth.json"), string(payload))
	holdQuotaFixtureLease(t, app, "codex-shared-run-main")
	primary := "null"
	if withFiveHour {
		primary = fmt.Sprintf(`{"usedPercent":72,"windowDurationMins":300,"resetsAt":%d}`, shortReset.Unix())
	}
	quota := fmt.Sprintf(`{"accountId":%q,"rateLimits":{"primary":%s,"secondary":{"usedPercent":51,"windowDurationMins":10080,"resetsAt":%d}}}`, officialQuotaFixtureWorkspace, primary, reset.Unix())
	socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), quota, false)
	mode := constants.RunConnectionTerminalLocal
	current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
	observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(current, os.Getpid()))
	ticks := make(chan time.Time)
	close(ticks)
	prevDial := app.dialUnix
	app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("local-only watch dialed a resident engine")
		return nil, os.ErrPermission
	}
	code, local, stderr := captureBoth(t, func() int { return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil) })
	if code != 0 || !strings.Contains(local, `"used_percent":48`) {
		t.Fatalf("local-only status %d: %s%s", code, local, stderr)
	}
	delete(env, constants.QuotaManagedCodexServerEnv)
	delete(env, constants.QuotaManagedLoginEnv)
	code, plain, stderr := captureBoth(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	})
	if code != 0 || !strings.Contains(plain, `"used_percent":48`) || strings.Contains(plain, `"app_server"`) {
		t.Fatalf("default watch status %d: %s%s", code, plain, stderr)
	}
	env[constants.QuotaManagedCodexServerEnv], env[constants.QuotaManagedLoginEnv] = "1", "1"
	app.dialUnix = prevDial

	// Connect the terminal after the first scheduled report, before the activation refresh.
	ref := filepath.Join(home, codexTUIReference)
	if err := os.Rename(ref, ref+".pending"); err != nil {
		t.Fatal(err)
	}
	refreshes := 0
	app.Env.Getenv = func(key string) string {
		if key == constants.QuotaRefreshGapsEnv {
			refreshes++
			switch refreshes {
			case 1:
				if err := os.Rename(ref+".pending", ref); err != nil {
					t.Fatal(err)
				}
			case 2:
				watchTime = shortReset
			case 3:
				watchTime = now.Add(10 * time.Minute)
				if err := os.Rename(ref, ref+".pending"); err != nil {
					t.Fatal(err)
				}
			}
		}
		return env[key]
	}
	refresh := &quotaRefreshInput{ready: make(chan struct{}, 3)}
	for range cap(refresh.ready) {
		refresh.ready <- struct{}{}
	}
	close(refresh.ready)
	code, stdout, stderr := captureBoth(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, make(chan time.Time), quotaFlags{includeLocalUsage: true}, refresh)
	})
	if code != 0 {
		t.Fatalf("watch status %d: %s%s", code, stdout, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d watch reports: %s", len(lines), stdout)
	}
	for i, line := range lines[:4] {
		var report quotaSnapshot
		if err := json.Unmarshal([]byte(line), &report); err != nil || len(report.Accounts) != 1 {
			t.Fatalf("report %d: %s (%v)", i, line, err)
		}
		if i == 3 && !report.ObservedAt.Equal(shortReset) {
			t.Fatalf("second refresh did not cross the five-hour reset: %s", line)
		}
		row := report.Accounts[0]
		want := 48.0
		if i >= 2 {
			want = 51
		}
		if row.Account != "main" || row.Active == nil || !*row.Active || row.Usage == nil || len(row.Usage.Windows) == 0 {
			t.Fatalf("report %d: %s", i, line)
		}
		windows := row.Usage.Windows
		weekly := windows[len(windows)-1]
		if weekly.ID != constants.UsageWindowSevenDay || weekly.UsedPercent != want || !weekly.ResetsAt.Equal(reset) {
			t.Fatalf("report %d: %s", i, line)
		}
		if withFiveHour && i >= 2 {
			short := windows[0]
			if len(windows) != 2 || short.ID != constants.UsageWindowFiveHour || short.UsedPercent != 72 || !short.ResetsAt.Equal(shortReset) {
				t.Errorf("report %d lost the original five-hour window: %s", i, line)
			}
		} else if len(windows) != 1 {
			t.Errorf("report %d added an unreported window: %s", i, line)
		}
		if i >= 2 && (row.Usage.Source != constants.UsageSourceAppServer || row.Usage.Observation == nil || row.Usage.Observation.At != now.Format(time.RFC3339Nano) || len(row.Forecasts) != 0) {
			t.Fatalf("resident projection %d: %s", i, line)
		}
		t.Logf("snapshot %d: %s %s, %s %.0f%% used, reset %s", i, row.Usage.Source, row.Usage.ObservedAt, weekly.ID, want, reset.Format(time.RFC3339))
	}
	assertManagedCodexWatchReplay(t, lines[4], now, withFiveHour, true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	history, err := loadQuotaHistory(app.quotaHistoryFile())
	if err != nil || len(history.Samples) != 0 || strings.Contains(stdout, officialQuotaFixtureWorkspace) || strings.Contains(stdout, officialQuotaFixtureUser) {
		t.Fatal("resident response entered history or exposed private identifiers", err)
	}
	reader := testAppAtHome(app.Env.Home, nil)
	reader.dialUnix = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("a listing or local watch connected to the resident server")
		return nil, os.ErrPermission
	}
	reader.Now = func() time.Time { return now.Add(time.Minute) }
	// An independently running listing may commit an older usage cache after the watch.
	saveUsageCache(reader.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
		ObservedAt: now.Add(-8 * time.Minute), Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 47, ResetsAt: reset}},
	}}})
	disk := readFile(t, app.Paths.ManagedCodexUsageFile())
	for _, private := range []string{officialQuotaFixtureWorkspace, officialQuotaFixtureUser, "auth.json", socket, home, "managed_login", "response_at", "snapshot_at"} {
		if strings.Contains(disk, private) {
			t.Fatalf("resident receipt retained %q", private)
		}
	}
	opts := commonOpts{Format: formatJSON}
	shortEvidence, err := json.Marshal(usagelimit.Window{
		ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 72, ResetsAt: shortReset,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, optIn string
		pastWindows bool
		run         func() int
	}{
		{"ls", "", false, func() int { return runLs(t.Context(), reader, opts) }},
		{"ls account --cached-only", "", false, func() int { return runLsAccountWithUsage(t.Context(), reader, opts, true) }},
		{"desktop cached listing", "1", true, func() int { return runLsAccountWithUsage(t.Context(), reader, opts, true) }},
		{"quota list", "1", false, func() int { return runQuotaAccountView(t.Context(), reader, opts, constants.ToolCodex, false, false) }},
		{"desktop local-only watch", "1", true, func() int { return runLocalQuotaWatch(t.Context(), reader, opts, ticks, nil) }},
	} {
		t.Setenv(constants.QuotaPastWindowsEnv, tc.optIn)
		code, stdout, stderr := captureBoth(t, tc.run)
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(stdout)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		result := compact.String()
		wantTime := now.Format(time.RFC3339)
		if tc.optIn == "1" {
			wantTime = now.Format(time.RFC3339Nano)
		}
		if code != 0 || !strings.Contains(result, `"used_percent":51`) || !strings.Contains(result, `"cache_replay"`) ||
			!strings.Contains(result, `"observed_at":"`+wantTime+`"`) ||
			strings.Contains(result, `"used_percent":47`) || strings.Contains(result, `"managed_login"`) {
			t.Errorf("%s returned %d: %s%s", tc.name, code, stdout, stderr)
		}
		expectPast := withFiveHour && tc.pastWindows
		if strings.Contains(result, `"id":"five_hour"`) != expectPast ||
			expectPast && !strings.Contains(result, string(shortEvidence)) {
			t.Errorf("%s projected incorrect five-hour evidence: %s", tc.name, result)
		}
	}
	// A restarted Native watch still displays the receipt on either selection.
	reader = testAppAtHome(app.Env.Home, map[string]string{constants.QuotaManagedCodexServerEnv: "1"})
	reader.Now = func() time.Time { return now.Add(10 * time.Minute) }
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	for _, active := range []bool{true, false} {
		_, err := reader.mutateState(func(st *state.State) {
			if active {
				st.Active[constants.ToolCodex] = "main"
			} else {
				delete(st.Active, constants.ToolCodex)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		code, output, stderr := captureBoth(t, func() int {
			return runQuotaWatchWithUsage(t.Context(), reader, opts, ticks, quotaFlags{includeLocalUsage: true}, nil)
		})
		reports := strings.Split(strings.TrimSpace(output), "\n")
		if code != 0 || len(reports) != 2 {
			t.Fatalf("restarted watch status %d: %s%s", code, output, stderr)
		}
		for _, report := range reports {
			assertManagedCodexWatchReplay(t, report, now, withFiveHour, active)
		}
	}
	if readFile(t, reader.Paths.ManagedCodexUsageFile()) != disk {
		t.Fatal("a display read changed the managed Codex quota receipt")
	}
}

func assertManagedCodexWatchReplay(t *testing.T, line string, receivedAt time.Time, withFiveHour, active bool) {
	t.Helper()
	var report quotaSnapshot
	if err := json.Unmarshal([]byte(line), &report); err != nil || len(report.Accounts) != 1 {
		t.Fatalf("watch replay: %s (%v)", line, err)
	}
	row := report.Accounts[0]
	if row.Account != "main" || row.Active == nil || *row.Active != active || row.State != constants.QuotaCacheReplay ||
		row.Usage == nil || row.Usage.Source != constants.UsageSourceCache || row.Usage.ObservedAt != receivedAt.Format(time.RFC3339Nano) ||
		row.Usage.Observation == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
		row.Usage.Observation.At != "" || len(row.Forecasts) != 0 || row.ManagedLogin != "" || row.SampledSnapshotAt != "" {
		t.Fatalf("watch replay lost its original evidence or gained current evidence: %s", line)
	}
	windows := row.Usage.Windows
	wantWindows := 1
	if withFiveHour {
		wantWindows = 2
	}
	if len(windows) != wantWindows || windows[wantWindows-1].ID != constants.UsageWindowSevenDay || windows[wantWindows-1].UsedPercent != 51 {
		t.Fatalf("watch replay lost the quota windows: %s", line)
	}
}

func TestManagedCodexWatchSharedRouteDoesNotDialWithoutManagedLogin(t *testing.T) {
	app, _ := managedCodexSharedRouteFixture(t, false)
	dials := 0
	app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
		dials++
		return nil, errors.New("unexpected shared-route dial")
	}
	gets := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gets++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolCodex, 28, app.Now().Add(time.Hour), false)))}, nil
	})}
	row, _ := readManagedCodexWatchFixture(t, app)
	if dials != 0 || gets != 1 || row.State != constants.QuotaSampled || row.ManagedLogin != "" {
		t.Fatalf("dials=%d GETs=%d state=%q managed login=%q; want no shared-route dial, one GET, sampled and no managed login", dials, gets, row.State, row.ManagedLogin)
	}
}

func TestManagedCodexWatchLoginDiscardedAfterLaterGETClockRollback(t *testing.T) {
	app, done := managedCodexSharedRouteFixture(t, true)
	tickAt := app.Now()
	now := tickAt
	app.Now = func() time.Time { return now }
	var dials, gets int
	app.dialUnix = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials++
		if now.Before(tickAt) {
			return nil, errors.New("fixture signed-in observation unavailable after rollback")
		}
		now = tickAt.Add(time.Minute)
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gets++
		now = tickAt.Add(-time.Second)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolCodex, 28, tickAt.Add(time.Hour), false)))}, nil
	})}
	row, reportAt := readManagedCodexWatchFixture(t, app)
	requireManagedCodexWatchExchange(t, done)
	if got := reportAt; got != now || dials != 1 || gets != 1 || row.State != constants.ForecastClockReversed || row.ManagedLogin != "" {
		t.Fatalf("report time=%v, dials=%d GETs=%d state=%q managed login=%q; want time %v, one dial, one GET, clock reversed and no future managed login", got, dials, gets, row.State, row.ManagedLogin, now)
	}
}

func managedCodexSharedRouteFixture(t *testing.T, reportLogin bool) (*App, <-chan error) {
	t.Helper()
	env := map[string]string{constants.QuotaManagedCodexServerEnv: "1"}
	if reportLogin {
		env[constants.QuotaManagedLoginEnv] = "1"
	}
	app := testApp(t, env)
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	now := app.Now().Add(time.Hour)
	app.Now = func() time.Time { return now }
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), payload); err != nil {
		t.Fatal(err)
	}
	home := app.codexSharedRunHome("main")
	writeFile(t, filepath.Join(home, "auth.json"), string(payload))
	holdQuotaFixtureLease(t, app, "codex-shared-run-main")
	socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), "", false)
	mode := constants.RunConnectionShared
	current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
	observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(current, os.Getpid()))
	return app, done
}

func readManagedCodexWatchFixture(t *testing.T, app *App) (quotaAccount, time.Time) {
	t.Helper()
	ticks := make(chan time.Time)
	close(ticks)
	code, stdout, _ := captureBoth(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	})
	stream := json.NewDecoder(strings.NewReader(stdout))
	var baseline, report quotaSnapshot
	if code != constants.ExitOK || stream.Decode(&baseline) != nil || stream.Decode(&report) != nil || len(report.Accounts) != 1 {
		t.Fatalf("incomplete watch output, exit=%d", code)
	}
	return report.Accounts[0], report.ObservedAt
}
