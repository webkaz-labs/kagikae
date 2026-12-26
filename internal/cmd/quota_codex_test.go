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
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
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
		{"verified ordinary usage denial", officialQuotaFixtureOtherUser, officialQuotaFixtureUser, strings.Replace(officialQuotaFixtureResult, "{", `{"ordinaryUsageAllowed":false,`, 1), true, true},
		{"denial for a changed user", officialQuotaFixtureOtherUser, officialQuotaFixtureOtherUser, strings.Replace(officialQuotaFixtureResult, "{", `{"ordinaryUsageAllowed":false,`, 1), true, false},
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
			if tc.wantSuccess {
				report := decodeReport[officialCodexQuotaReport](t, stdout, "quota_codex_report")
				if report.Account != "main" || !slices.ContainsFunc(report.Windows, func(w usagelimit.Window) bool { return w.UsedPercent == 47 }) {
					t.Fatalf("the verified account and window were not reported: %s", stdout)
				}
				if denied := report.OrdinaryUsageAllowed != nil && !*report.OrdinaryUsageAllowed; denied != (tc.name == "verified ordinary usage denial") ||
					!denied && report.OrdinaryUsageAllowed != nil {
					t.Fatalf("ordinary usage reported incorrectly: %s", stdout)
				}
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
	t.Setenv(constants.UsageRecordedAtEnv, "1")
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	gets := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		gets++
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
		wantGET                  int
	}{
		{"old record recently appended", capturedAt, now.Add(-time.Minute), reset, now.Add(-2 * time.Minute), 51, 0},
		{"undated rollout recently appended", capturedAt, now.Add(-time.Minute), reset, time.Time{}, 51, 0},
		{"newer rollout event", capturedAt, now.Add(-time.Minute), reset, now.Add(-time.Second), 42, 0},
		{"different capture", capturedAt.Add(-time.Second), now.Add(-time.Minute), reset, now.Add(-2 * time.Minute), 42, 0},
		{"future receipt", capturedAt, now.Add(time.Second), reset, now.Add(-2 * time.Minute), 42, 0},
		{"stale receipt with usable window", capturedAt, now.Add(-10 * time.Minute), reset, now.Add(-11 * time.Minute), 51, 1},
		{"reset elapsed", capturedAt, now.Add(-time.Minute), now, now.Add(-2 * time.Minute), 42, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gets = 0
			timestamp := ""
			if !tc.record.IsZero() {
				timestamp = fmt.Sprintf(`"timestamp":%q,`, tc.record.Format(time.RFC3339Nano))
			}
			writeFile(t, rollout, fmt.Sprintf(`{%s"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n"+
				`{"type":"response_item"}`+"\n", timestamp, reset.Unix()))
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
			if gets != tc.wantGET {
				t.Fatalf("listing sent %d GETs, want %d", gets, tc.wantGET)
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			if owner, ok := cache.bySource(rollout, now); !ok || owner.Account != "main" {
				t.Fatal("listing lost the rollout's owner mapping")
			}
			if err := os.Remove(rollout); err != nil {
				t.Fatal(err)
			}
			report, err := buildLsWithUsage(t.Context(), app, app.readState(), true, false)
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil ||
				len(report.Accounts[0].Usage.Windows) != 1 || report.Accounts[0].Usage.Windows[0].UsedPercent != tc.want {
				t.Fatalf("cached listing after rollout rotation: %+v, error = %v, want %.0f%%", report, err, tc.want)
			}
			obs := report.Accounts[0].Usage.Observation
			if obs == nil || obs.Delivery != constants.UsageDeliveryCacheReplay || obs.TimeBasis != constants.UsageTimeBasisUnknown {
				t.Fatalf("unexpected cache observation: %+v", obs)
			}
			if tc.want == 51 {
				if obs.RecordedAt != "" || obs.AppServerReceivedAt != tc.receipt.Format(time.RFC3339Nano) {
					t.Fatalf("managed receipt carries the wrong time evidence: %+v", obs)
				}
			} else if obs.AppServerReceivedAt != "" || obs.RecordedAt != tc.record.Format(time.RFC3339Nano) {
				t.Fatalf("local replay carries the wrong time evidence: %+v", obs)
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

func TestListingRefreshesStaleCodexRolloutEvent(t *testing.T) {
	t.Setenv(constants.QuotaPastWindowsEnv, "")
	for _, name := range []string{"dated", "undated"} {
		t.Run(name, func(t *testing.T) {
			chdirTemp(t)
			testListingRefreshesStaleCodexRollout(t, name == "dated")
		})
	}
}

func TestListingInactiveCodexRefreshUsesRolloutEventAge(t *testing.T) {
	chdirTemp(t)
	for _, tc := range []struct {
		name            string
		rolloutReset    time.Duration
		recordTimestamp bool
	}{
		{name: "fresh dated cache then stale at the same mtime", rolloutReset: time.Hour, recordTimestamp: true},
		{name: "legacy cache with no recorded time", rolloutReset: time.Hour},
		{name: "elapsed cached window", rolloutReset: -time.Minute, recordTimestamp: true},
		{name: "missing cache"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tool, label, mode = constants.ToolCodex, "main", constants.RunConnectionTerminalLocal
			app := testApp(t, nil)
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			captureOfficialQuotaFixture(t, app, label, officialQuotaFixtureUser)
			captureOfficialQuotaFixture(t, app, "side", officialQuotaFixtureOtherUser)
			now := app.Now().Add(time.Hour)
			app.Now = func() time.Time { return now }
			if tc.rolloutReset != 0 {
				eventAt, modifiedAt := now.Add(-9*time.Minute), now.Add(-time.Minute)
				path := filepath.Join(app.Env.Home, ".codex", "sessions", "rollout.jsonl")
				timestamp := ""
				if tc.recordTimestamp {
					timestamp = fmt.Sprintf(`"timestamp":%q,`, eventAt.Format(time.RFC3339Nano))
				}
				writeFile(t, path, fmt.Sprintf(`{%s"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":13,"window_minutes":300,"resets_at":%d}}}}`+"\n"+
					`{"type":"response_item"}`+"\n", timestamp, now.Add(tc.rolloutReset).Unix()))
				if err := os.Chtimes(path, modifiedAt, modifiedAt); err != nil {
					t.Fatal(err)
				}
				outgoing := state.New()
				outgoing.Active[tool] = label
				app.recordSharedUsage(t.Context(), outgoing, map[string]string{tool: "side"})
				cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				entry, found := cache.bySource(path, modifiedAt)
				if !found || !entry.ObservedAt.Equal(modifiedAt) || entry.Account != label {
					t.Fatalf("switch did not remember the outgoing rollout's owner and mtime: %+v", entry)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := app.saveActive(map[string]string{tool: "side"}, ""); err != nil {
				t.Fatal(err)
			}

			home := app.codexSharedRunHome(label)
			payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-"+label)
			socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), officialQuotaFixtureResult, false)
			ref := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(ref, os.Getpid()))
			dials := 0
			app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
				dials++
				if address != ref {
					t.Fatalf("unexpected quota socket %q", address)
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("unexpected HTTPS quota request for an expired capture")
				return nil, os.ErrInvalid
			})}
			checkListing := func(source, delivery string, percent float64, wantDials int) {
				t.Helper()
				report, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
				if err != nil {
					t.Fatal(err)
				}
				index := slices.IndexFunc(report.Accounts, func(row accountItem) bool { return row.Account == label })
				if index < 0 || report.Accounts[index].Active {
					t.Fatalf("expected the inactive account in listing: %+v", report.Accounts)
				}
				usage := report.Accounts[index].Usage
				if usage == nil || len(usage.Windows) != 1 || usage.Observation == nil || usage.Source != constants.UsageSource(source) ||
					usage.Observation.Delivery != constants.UsageDelivery(delivery) || usage.Windows[0].UsedPercent != percent || dials != wantDials {
					t.Fatalf("inactive listing: usage=%+v, dials=%d, want %s/%s at %.0f%% with %d dial(s)", usage, dials, source, delivery, percent, wantDials)
				}
			}
			if tc.recordTimestamp && tc.rolloutReset > 0 {
				checkListing(string(constants.UsageSourceCache), string(constants.UsageDeliveryCacheReplay), 13, 0)
				now = now.Add(2 * time.Minute)
			}
			checkListing(string(constants.UsageSourceAppServer), string(constants.UsageDeliveryRemoteResponse), 47, 1)
			requireManagedCodexWatchExchange(t, done)
			checkListing(string(constants.UsageSourceCache), string(constants.UsageDeliveryCacheReplay), 47, 1)
		})
	}
}

func testListingRefreshesStaleCodexRollout(t *testing.T, dated bool) {
	t.Helper()
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	now := app.Now().Add(time.Hour)
	app.Now = func() time.Time { return now }
	reset := now.Add(time.Hour)
	rollout := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "sessions", "rollout.jsonl")
	writeRollout := func(recordedAt time.Time) {
		timestamp := ""
		if dated {
			timestamp = fmt.Sprintf(`"timestamp":%q,`, recordedAt.Format(time.RFC3339Nano))
		}
		writeFile(t, rollout, fmt.Sprintf(`{%s"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n"+
			`{"type":"response_item"}`+"\n", timestamp, reset.Unix()))
	}
	writeRollout(now.Add(-20 * time.Minute))
	gets := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		gets++
		if gets > 1 {
			return nil, os.ErrPermission
		}
		body := quotaResponse(constants.ToolCodex, 57, reset, false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	observed := now.Format(time.RFC3339)
	for i, wantGET := range []int{1, 1, 2, 2} {
		if i == 1 && dated {
			// An older quota event can arrive on disk after the provider reading.
			writeRollout(now.Add(-6 * time.Minute))
		}
		if err := os.Chtimes(rollout, now, now); err != nil {
			t.Fatal(err)
		}
		report, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
		if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || len(report.Accounts[0].Usage.Windows) != 1 ||
			report.Accounts[0].Usage.Windows[0].UsedPercent != 57 || report.Accounts[0].Usage.ObservedAt != observed || gets != wantGET {
			t.Fatalf("listing = %+v, error = %v, requests = %d, want 57%% at %s and %d requests", report, err, gets, observed, wantGET)
		}
		now = now.Add(5 * time.Minute)
	}
}

func TestCodexListingCooldownSurvivesAppendsAndExpiresOnRecapture(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	now := app.Now().Add(time.Hour)
	app.Now = func() time.Time { return now }
	getCount := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		getCount++
		return nil, os.ErrPermission
	})}
	rollout := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "sessions", "rollout.jsonl")
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n",
		now.Add(-20*time.Minute).Format(time.RFC3339Nano), now.Add(time.Hour).Unix())
	for i, wantGET := range []int{1, 1, 1, 2} {
		if i == 3 {
			quotaTestAccount(t, app, constants.ToolCodex, "main", "")
		}
		writeFile(t, rollout, line+strings.Repeat(`{"type":"response_item"}`+"\n", i))
		if err := os.Chtimes(rollout, now, now); err != nil {
			t.Fatal(err)
		}
		report, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
		if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || getCount != wantGET {
			t.Fatalf("listing %d: usage missing or GET count = %d, want %d; error = %v", i+1, getCount, wantGET, err)
		}
		now = now.Add(time.Minute)
	}
}

func TestCodexQuotaAcquisitionCoordinatesSeparateRuntimeDirectories(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	lease := app.acquireQuotaProvider(t.Context(), constants.ToolCodex)
	if lease == nil {
		t.Fatal("could not hold the first invocation's acquisition lease")
	}
	defer lease.Release()
	other := testAppAtHome(app.Env.Home, map[string]string{"XDG_RUNTIME_DIR": t.TempDir()})
	quotaTestAccount(t, other, constants.ToolClaude, "main", "")
	var requested []string
	other.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Host)
		return nil, os.ErrPermission
	})}
	for _, watch := range []bool{false, true} {
		requested = nil
		code, _ := captureStdout(t, func() int {
			if watch {
				ticks := make(chan time.Time)
				close(ticks)
				return runQuotaWatch(t.Context(), other, commonOpts{Format: formatJSON}, ticks)
			}
			return runLs(t.Context(), other, commonOpts{Format: formatJSON})
		})
		if code != constants.ExitOK || (len(requested) != 0 && !slices.Equal(requested, []string{"api.anthropic.com"})) {
			t.Fatalf("watch = %v, exit = %d, unexpected provider hosts = %v", watch, code, requested)
		}
		if !watch && len(requested) != 1 {
			t.Fatal("contending Codex lease suppressed a due Claude request")
		}
	}
}

func TestContendingCodexListingDoesNotOverwriteProviderOutcome(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	now := app.Now().Add(time.Hour)
	app.Now = func() time.Time { return now }
	rollout := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "sessions", "rollout.jsonl")
	writeFile(t, rollout, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n",
		now.Add(-20*time.Minute).Format(time.RFC3339Nano), now.Add(time.Hour).Unix()))
	if err := os.Chtimes(rollout, now, now); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolCodex, 57, now.Add(time.Hour), false)))}, nil
	})}
	completed := make(chan error, 1)
	go func() {
		_, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
		completed <- err
	}()
	select {
	case <-entered:
	case err := <-completed:
		t.Fatalf("first listing did not reach GET: %v", err)
	}
	_, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-completed; err != nil {
		t.Fatal(err)
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	entry, found := cache.byAccount(constants.ToolCodex, "main")
	if !found || entry.Origin != constants.UsageOriginRemote || len(entry.Windows) != 1 || entry.Windows[0].UsedPercent != 57 {
		t.Fatalf("contending listing lost the provider outcome: %+v", entry)
	}
}

func TestCodexQuotaWatchBindsSavedRequestsToCurrentCapture(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	app.Now = func() time.Time { return now }
	quotaTestAccount(t, app, constants.ToolCodex, "main", "-initial")
	collector := newQuotaCollector(app)
	var requests []string
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Header.Get("ChatGPT-Account-Id"))
		writer, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolCodex)
		writer.Release()
		if !errors.Is(err, lock.ErrBusy) {
			t.Error("watch did not hold the Codex tool lease during the saved GET")
		}
		body := quotaResponse(constants.ToolCodex, 57, now.Add(time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	_, samples, err := collector.tickWithUsage(t.Context(), true, func(snapshot quotaSnapshot) error {
		if len(snapshot.Accounts) != 1 || snapshot.Accounts[0].State != constants.QuotaPending {
			return errors.New("initial capture was not eligible in the baseline")
		}
		writer, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolCodex)
		if err != nil {
			return err
		}
		defer writer.Release()
		now = now.Add(time.Minute)
		quotaTestAccount(t, app, constants.ToolCodex, "main", "-replacement")
		return nil
	})
	if err != nil || len(samples) != 0 || len(requests) != 0 {
		t.Fatalf("watch sent an obsolete capture after baseline: samples=%d, requests=%d, error=%v", len(samples), len(requests), err)
	}
	if _, samples, err = collector.tick(t.Context()); err != nil || len(samples) != 1 {
		t.Fatalf("watch did not acquire the new capture: samples=%d, error=%v", len(samples), err)
	}
	now = now.Add(time.Minute)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "-recaptured")
	if _, samples, err = collector.tick(t.Context()); err != nil || len(samples) != 1 ||
		!slices.Equal(requests, []string{quotaIdentityCanary + "-replacement", quotaIdentityCanary + "-recaptured"}) {
		t.Fatalf("watch inherited another capture's cooldown: samples=%d, requests=%d, error=%v", len(samples), len(requests), err)
	}
}

func TestCodexWatchPreservesReadingWhileCaptureIsLocked(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	quotaTestAccount(t, app, constants.ToolCodex, "main", "-main")
	requests := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		body := quotaResponse(constants.ToolCodex, 45, now.Add(4*time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	first, _, err := collector.tick(t.Context())
	if err != nil || len(first.Accounts) != 1 || first.Accounts[0].State != constants.QuotaSampled || first.Accounts[0].Usage == nil {
		t.Fatalf("first tick = %+v, %v", first, err)
	}
	app.Now = func() time.Time { return now.Add(time.Minute) }
	held, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolCodex)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	paused, samples, err := collector.tick(t.Context())
	if err != nil || len(paused.Accounts) != 1 || requests != 1 || len(samples) != 0 {
		t.Fatalf("busy tick = %+v, %v, requests=%d, samples=%d", paused, err, requests, len(samples))
	}
	row := paused.Accounts[0]
	previous := first.Accounts[0].Usage
	if row.State != constants.QuotaCooldown || row.Usage == nil || row.Usage.ObservedAt != previous.ObservedAt ||
		!sameUsageWindows(row.Usage.Windows, previous.Windows) || collector.series[toolAccount{constants.ToolCodex, "main"}] == nil {
		t.Fatalf("busy tick lost its prior reading or continuity: %+v", row)
	}
}

func TestCodexWatchKeepsNewerStaleCacheOnFailureOrContention(t *testing.T) {
	chdirTemp(t)
	for _, busy := range []bool{false, true} {
		app := testApp(t, nil)
		quotaTestAccount(t, app, constants.ToolCodex, "main", "")
		captured := app.Now()
		now := captured.Add(time.Hour)
		app.Now = func() time.Time { return now }
		reset, prior := now.Add(time.Hour), now.Add(-20*time.Minute)
		rollout := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "sessions", "rollout.jsonl")
		writeFile(t, rollout, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n",
			prior.Add(-time.Minute).Format(time.RFC3339Nano), reset.Unix()))
		if err := os.Chtimes(rollout, now, now); err != nil {
			t.Fatal(err)
		}
		saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
			Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: captured, ObservedAt: prior,
			Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 57, ResetsAt: reset}},
		}}})
		gets, wantGET := 0, 1
		if busy {
			lease := app.acquireQuotaProvider(t.Context(), constants.ToolCodex)
			if lease == nil {
				t.Fatal("failed to set up contention")
			}
			t.Cleanup(lease.Release)
			wantGET = 0
		}
		app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			gets++
			return nil, os.ErrPermission
		})}
		ticks := make(chan time.Time)
		close(ticks)
		code, _ := captureStdout(t, func() int {
			return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
		})
		cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
		entry, _ := cache.byAccount(constants.ToolCodex, "main")
		if code != constants.ExitOK || gets != wantGET || entry.Origin != constants.UsageOriginRemote || !entry.ObservedAt.Equal(prior) ||
			len(entry.Windows) != 1 || entry.Windows[0].UsedPercent != 57 {
			t.Fatalf("busy=%t: watch lost the prior provider reading: %+v, exit=%d, GETs=%d", busy, entry, code, gets)
		}
	}
}

func TestListingFinalClockFallsBackPastFutureAppServerReceipts(t *testing.T) {
	now := time.Date(2026, time.June, 11, 1, 23, 45, 0, time.UTC)
	window := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 47, ResetsAt: now.Add(time.Hour)}
	prior := usageView{
		Source: constants.UsageSourceCache, ObservedAt: now.Add(-time.Minute), Windows: []usagelimit.Window{window},
		Delivery: constants.UsageDeliveryCacheReplay, cacheOrigin: constants.UsageOriginRemote,
	}
	receipt := managedCodexReceipt{ReceivedAt: now.Add(time.Second), Windows: []usagelimit.Window{window}}
	replay := receipt.replay(receipt.Windows, receipt.ReceivedAt)
	replay.appServerFallback = &prior
	live := receipt.liveView(receipt.ReceivedAt)
	live.appServerFallback = &replay
	if got := live.report().withoutFutureQuotaEvidence(now); got == nil || !got.readingAt().Equal(prior.ObservedAt) || got.managedCodexReplay {
		t.Fatalf("final listing clock did not retain the prior non-resident reading: %+v", got)
	}
	registration := account.Account{Tool: constants.ToolCodex, Name: "main"}
	if got := newQuotaAccountView(registration, replay, credentialState{}, now); !got.ObservedAt.Equal(prior.ObservedAt) ||
		!got.AppServerReceivedAt.IsZero() || len(got.Windows) != 1 {
		t.Fatalf("quota listing retained future App Server evidence: %+v", got)
	}
	replay.appServerFallback = nil
	if got := newQuotaAccountView(registration, replay, credentialState{}, now); !got.AppServerReceivedAt.IsZero() || len(got.Windows) != 0 {
		t.Fatalf("quota listing exposed future-only App Server evidence: %+v", got)
	}
}

func TestListingCodexGETUsesCurrentCaptureGeneration(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	captures, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || len(captures) != 1 {
		t.Fatalf("original capture: %+v, %v", captures, err)
	}
	ctx := secret.WithReadCache(t.Context())
	backend := testBackend(t, app)
	ref := account.SecretRef(constants.ToolCodex, "main", "auth")
	if _, found, err := secret.Cached(backend).Get(ctx, ref); err != nil || !found {
		t.Fatalf("original credential: found=%t, error=%v", found, err)
	}
	now := app.Now().Add(time.Hour)
	app.Now = func() time.Time { return now }
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	bearer := jwtWithExp(now.Add(time.Hour))
	if err := backend.Set(t.Context(), ref, []byte(codexChatGPTAuth("", bearer))); err != nil {
		t.Fatal(err)
	}
	gets := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gets++
		if req.Header.Get("Authorization") != "Bearer "+bearer || req.Header.Get("ChatGPT-Account-Id") != "" {
			t.Error("usage GET did not use the freshly checked historical saved credential")
		}
		body := quotaResponse(constants.ToolCodex, 57, now.Add(time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	app.accountUsagesProjected(ctx, captures, app.readState().st, claudeUsageLegacy)
	if gets != 0 {
		t.Fatal("old capture generation sent a request")
	}
	report, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false)
	if err != nil || gets != 1 || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || report.Accounts[0].Usage.Windows[0].UsedPercent != 57 {
		t.Fatalf("current capture without workspace header did not produce a reading: %+v, GETs=%d, error=%v", report, gets, err)
	}
}

func TestListingCodexExpiredFiveHourKeepsQuotaCooldown(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	now := app.Now().Add(time.Minute)
	app.Now = func() time.Time { return now }
	gets := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		gets++
		body := fmt.Sprintf(`{"rate_limit":{"primary_window":{"used_percent":100,"limit_window_seconds":18000,"reset_at":%d},"secondary_window":{"used_percent":20,"limit_window_seconds":604800,"reset_at":%d}}}`, now.Add(-time.Minute).Unix(), now.Add(24*time.Hour).Unix())
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for range 2 {
		if _, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false); err != nil {
			t.Fatal(err)
		}
	}
	if gets != 1 {
		t.Fatalf("listings sent %d requests within one cooldown", gets)
	}
	list, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex, true)
	if err != nil {
		t.Fatal(err)
	}
	pick := list.pick(true)
	if len(pick.Explanations) != 1 || pick.Explanations[0].Reason != constants.QuotaPickMissingRequiredWindow ||
		pick.Explanations[0].LimitingWindow != constants.UsageWindowFiveHour {
		t.Fatalf("candidate forgot a reported, elapsed short window: %+v", pick)
	}
}

func TestCancelledListingCodexGETKeepsCooldown(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gets := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gets++
		cancel()
		return nil, req.Context().Err()
	})}
	if _, err := buildLsWithUsage(ctx, app, app.readState(), false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false); err != nil {
		t.Fatal(err)
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	entry, _ := cache.byAccount(constants.ToolCodex, "main")
	if gets != 1 || !entry.ProbeCapturedAt.Equal(app.Now()) || entry.ProbedAt == nil {
		t.Fatalf("cancelled GET lost its generation's cooldown: %+v, GETs=%d", entry, gets)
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
					Tool:       constants.ToolName(key.tool),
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
	t.Run("undated rollout does not displace a verified receipt", func(t *testing.T) {
		now := received.Add(time.Minute)
		report := quotaSnapshot{
			ObservedAt:      now,
			managedFallback: map[toolAccount]managedCodexReceipt{key: receipt},
			Accounts: []quotaAccount{{
				Tool: constants.ToolName(key.tool), Account: key.account, generation: accountGeneration(receipt.CapturedAt),
				Usage: usageView{
					Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile, ObservedAt: now,
					Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 42}},
				}.report(),
			}},
		}
		row := &report.Accounts[0]
		local := row.Usage
		cached := cachedUsageView(usageEntry{
			Tool: key.tool, Origin: constants.UsageOriginLocal, ObservedAt: now,
		}, local.Windows, now).report()
		for _, previous := range []*usageJSON{local, cached} {
			row.Usage = previous
			report.projectManagedCodexFallback()
			usage := row.Usage
			if usage.Windows[0].UsedPercent != 51 || !usage.readingAt().Equal(received) {
				t.Fatalf("watch used the rollout modification time: %+v", usage)
			}
		}
	})
	t.Run("retained in-memory receipt after file mismatch", func(t *testing.T) {
		generation := accountGeneration(receipt.CapturedAt)
		r := managedCodexQuotaReading{generation: generation, view: usageView{
			Source: constants.UsageSourceAppServer, ObservedAt: received, ResponseAt: received,
			Delivery: constants.UsageDeliveryRemoteResponse, Windows: receipt.Windows,
		}}
		row := quotaAccount{
			Tool: constants.ToolName(key.tool), Account: key.account, generation: generation,
			State: constants.QuotaWatchUnavailable, liveFileFailure: quotaLiveFileUnverified,
		}
		r.project(&row, received.Add(time.Second), false, true)
		if row.State != constants.QuotaWatchUnavailable || row.liveFileFailure != quotaLiveFileUnverified ||
			row.Usage == nil || !row.Usage.readingAt().Equal(received) || row.Usage.Windows[0].UsedPercent != 51 ||
			row.Usage.Observation == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay {
			t.Fatalf("retained receipt obscured file mismatch or appeared newly sampled: %+v", row)
		}
	})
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
			report := decodeReport[errorReport](t, stdout, "error_report")
			if code == 0 || report.Reason != tc.reason {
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
	for _, change := range []string{"default home", "server outlives the read", "selected alias changes", "canonical home changes"} {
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
			if change != "default home" && change != "server outlives the read" {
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
			original := runner.RunLeasedStdioRenewal
			t.Cleanup(func() { runner.RunLeasedStdioRenewal = original })
			var input officialQuotaTestPipe
			var work string
			var stillHeld func()
			runner.RunLeasedStdioRenewal = func(_ context.Context, executable, workdir string, env, args []string, leases []*lock.Lock, _, _ time.Duration, exchange func(io.WriteCloser, io.Reader) error) error {
				work = workdir
				if other, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolCodex); !errors.Is(err, lock.ErrBusy) || len(leases) != 1 {
					other.Release()
					t.Fatalf("the server does not hold the codex lock: %v, %d leases", err, len(leases))
				}
				if change == "server outlives the read" {
					stillHeld = leftToServer(t, app, leases)
					return runner.ErrOwnedGroupStillRunning
				}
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
			if _, err := os.Stat(work); work != "" && (err == nil) != (change == "server outlives the read") {
				t.Fatalf("work directory after the read: %v", err)
			}
			if change == "server outlives the read" {
				_ = os.RemoveAll(work)
				stillHeld()
				report := decodeReport[errorReport](t, stdout, "error_report")
				if code == 0 || report.Reason != constants.QuotaCodexReadingUnverified ||
					!strings.Contains(report.Message, "left it running. Wait two minutes before you run kae quota codex again") {
					t.Fatalf("unfinished read exit=%d: %s%s", code, stdout, stderr)
				}
				return
			}
			if change == "canonical home changes" {
				report := decodeReport[errorReport](t, stdout, "error_report")
				if code == 0 || report.Reason != "codex_app_server_unverified" {
					t.Fatalf("replaced home exit=%d: %s%s", code, stdout, stderr)
				}
				return
			}
			if code != 0 || decodeReport[officialCodexQuotaReport](t, stdout, "quota_codex_report").Account != "main" ||
				strings.Count(input.String(), `"method":"account/rateLimits/read"`) != 1 {
				t.Fatalf("standalone quota exit=%d: %s%s", code, stdout, stderr)
			}
		})
	}
}

// leftToServer stands for the guard of a server that outlives kae: it keeps a
// copy of each lease. The returned check runs once kae is done with them.
func leftToServer(t *testing.T, app *App, leases []*lock.Lock) func() {
	t.Helper()
	for _, lease := range leases {
		fd, err := unix.Dup(int(lease.GuardFile().Fd()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
	}
	return func() {
		t.Helper()
		if other, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolCodex); !errors.Is(err, lock.ErrBusy) {
			other.Release()
			t.Fatalf("kae unlocked codex under a server it left running: %v", err)
		}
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

func holdQuotaFixtureLease(t *testing.T, app *App, name string) *lock.Lock {
	t.Helper()
	lease, err := lock.Acquire(app.Paths.LocksDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lease.Release)
	return lease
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
		{"matching sign-in", officialQuotaFixturePrincipal(officialQuotaFixtureUser), string(constants.QuotaManagedLoginSignedIn), true, false},
		{"automatic renewal declined", officialQuotaFixturePrincipal(officialQuotaFixtureUser), string(constants.QuotaManagedLoginSignedIn), true, false},
		{"shared client may switch on the server", officialQuotaFixturePrincipal(officialQuotaFixtureUser), string(constants.QuotaManagedLoginSignedIn), true, false},
		{"explicitly signed out", `{"account":null,"requiresOpenaiAuth":true}`, string(constants.QuotaManagedLoginRequired), true, false},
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
			if first.ManagedLogin != constants.QuotaManagedLogin(tc.want) || first.Credential != "expiring" || second.ManagedLogin != "" {
				t.Fatalf("first row = %+v, second row = %+v; want managed login %q on the first only", first, second, tc.want)
			}
		})
	}
}

func TestManagedCodexObservationPreservesBudgetForNextAccount(t *testing.T) {
	for _, tc := range []struct {
		name        string
		reportLogin bool
		sideMode    string
		wantLogin   string
	}{
		{"listing", false, constants.RunConnectionTerminalLocal, ""},
		{"watch", true, constants.RunConnectionTerminalLocal, string(constants.QuotaManagedLoginSignedIn)},
		{"listing with later shared route", false, constants.RunConnectionShared, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			stalledSocket, _ := wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
			sideSocket, sideDone := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureOtherUser), officialQuotaFixtureResult, false)
			generations := map[runner.CodexConnectionScope]string{}
			references := make([]string, 0, 2)
			report := quotaSnapshot{ObservedAt: app.Now()}
			for _, route := range []struct{ label, user, socket, mode string }{
				{"main", officialQuotaFixtureUser, stalledSocket, constants.RunConnectionTerminalLocal},
				{"side", officialQuotaFixtureOtherUser, sideSocket, tc.sideMode},
			} {
				captureOfficialQuotaFixture(t, app, route.label, route.user)
				home := app.codexSharedRunHome(route.label)
				payload, _ := quotaLiveLogin(route.user, route.user, officialQuotaFixtureWorkspace, app.Now().Add(-time.Hour))
				writeFile(t, filepath.Join(home, "auth.json"), string(payload))
				holdQuotaFixtureLease(t, app, "codex-shared-run-"+route.label)
				ref := pointOfficialQuotaFixtureAtSocket(t, home, route.socket, os.Getpid(), route.mode)
				generation := runner.CodexAppServerGeneration(ref, os.Getpid())
				if generation == "" {
					t.Fatal("cannot determine the fixture engine generation")
				}
				generations[app.codexConnectionScope(route.label)] = generation
				references = append(references, ref)
				report.Accounts = append(report.Accounts, quotaAccount{
					Tool: constants.ToolCodex, Account: route.label, generation: accountGeneration(app.Now()), managedQuotaDue: true,
				})
			}
			original := hasInitializedCodexServer
			t.Cleanup(func() { hasInitializedCodexServer = original })
			hasInitializedCodexServer = func(scope runner.CodexConnectionScope, generation, mode string) (bool, error) {
				return (mode == constants.RunConnectionTerminalLocal || mode == constants.RunConnectionShared) && generations[scope] == generation, nil
			}
			wantSideQuota := tc.sideMode == constants.RunConnectionTerminalLocal
			wantDials := 1
			wantReceipts := 0
			if wantSideQuota {
				wantDials++
				wantReceipts++
			}
			deadline := time.Now().Add(1500 * time.Millisecond)
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			dials := 0
			app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
				probeDeadline, ok := ctx.Deadline()
				if !ok || dials >= wantDials || address != references[dials] {
					t.Fatal("unexpected managed Codex dial")
				}
				dials++
				if address == references[0] {
					if wantSideQuota && !probeDeadline.Before(deadline) {
						t.Fatalf("first route deadline = %v, want earlier than shared deadline %v", probeDeadline, deadline)
					}
					if !wantSideQuota && !probeDeadline.Equal(deadline) {
						t.Fatalf("only eligible route deadline = %v, want shared deadline %v", probeDeadline, deadline)
					}
					return nil, context.DeadlineExceeded
				}
				if !probeDeadline.Equal(deadline) {
					t.Fatalf("second route deadline = %v, want shared deadline %v", probeDeadline, deadline)
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			collector := newQuotaCollector(app)
			collector.managedCodexReadings = make(map[string]managedCodexQuotaReading)
			receipts, reversed := collector.observeManagedCodex(ctx, &report, tc.reportLogin)
			if reversed || len(receipts) != wantReceipts || len(receipts["side"].Windows) != wantReceipts ||
				report.Accounts[0].managedQuotaAttempted || report.Accounts[1].managedQuotaAttempted != wantSideQuota ||
				report.Accounts[0].ManagedLogin != "" || report.Accounts[1].ManagedLogin != constants.QuotaManagedLogin(tc.wantLogin) {
				t.Fatalf("stalled route starved the next account or began a quota request: rows=%+v receipts=%+v", report.Accounts, receipts)
			}
			if dials != wantDials {
				t.Fatalf("probed %d routes, want %d", dials, wantDials)
			}
			if wantSideQuota {
				requireManagedCodexWatchExchange(t, sideDone)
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
		{"terminal-local takes precedence over a rejected capture", constants.RunConnectionTerminalLocal, officialQuotaFixtureResult, http.StatusUnauthorized, 0, string(constants.UsageSourceAppServer), string(constants.QuotaSampled)},
		{"shared route leaves the attempt to the capture", constants.RunConnectionShared, "", http.StatusOK, 1, string(constants.UsageSourceCache), string(constants.QuotaSampled)},
		{"invalid quota response still consumes the attempt", constants.RunConnectionTerminalLocal, `{}`, http.StatusOK, 0, string(constants.UsageSourceCache), string(constants.QuotaRequestFailed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.QuotaManagedCodexServerEnv: "1", constants.QuotaManagedLoginEnv: "1"})
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			capturedAt := app.Now()
			now := capturedAt.Add(time.Hour)
			app.Now = func() time.Time { return now }
			cacheAt := now.Add(-11 * time.Minute)
			if constants.QuotaWatchState(tc.wantState) == constants.QuotaRequestFailed {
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
			socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), tc.quota, constants.QuotaWatchState(tc.wantState) == constants.QuotaRequestFailed)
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
				source = string(row.Usage.Source)
			}
			if source != tc.wantSource || row.State != constants.QuotaWatchState(tc.wantState) || row.ManagedLogin != constants.QuotaManagedLoginSignedIn || row.RequestAuthentication != "" {
				t.Errorf("usage source = %q, state = %q, managed login = %q, request auth = %q; want source %q, state %q, signed in, and no rejection",
					source, row.State, row.ManagedLogin, row.RequestAuthentication, tc.wantSource, tc.wantState)
			}
			if constants.QuotaWatchState(tc.wantState) == constants.QuotaRequestFailed && (row.Usage == nil || row.Usage.ObservedAt != cacheAt.Format(time.RFC3339Nano) || len(row.Forecasts) != 0) {
				t.Error("failed quota request must preserve cache timing without producing a forecast")
			}
		})
	}
}

func TestListingUsesVerifiedManagedCodexBeforeSavedGET(t *testing.T) {
	chdirTemp(t)
	for _, tc := range []struct {
		name, quota, firstSource, replaySource string
		consent                                bool
		percent                                float64
		gets                                   int
		forecast                               bool
	}{
		{"verified weekly-only reading", strings.Replace(officialQuotaFixtureResult, `"windowDurationMins":300`, `"windowDurationMins":10080`, 1), string(constants.UsageSourceAppServer), string(constants.UsageSourceCache), true, 47, 0, true},
		{"weekly reading with a short window elapsed at receipt", `{"accountId":"fixture-workspace","rateLimits":{"primary":{"usedPercent":13,"windowDurationMins":300,"resetsAt":1},"secondary":{"usedPercent":47,"windowDurationMins":10080,"resetsAt":1800000000}}}`, string(constants.UsageSourceAppServer), string(constants.UsageSourceCache), true, 47, 0, false},
		{"failed quota retains old reading", `{}`, string(constants.UsageSourceCache), string(constants.UsageSourceCache), true, 13, 0, false},
		{"permission without windows observes the retry cooldown", `{"ordinaryUsageAllowed":false,"accountId":"fixture-workspace","rateLimits":{"primary":null,"secondary":null}}`, string(constants.UsageSourceCache), string(constants.UsageSourceCache), true, 13, 0, false},
		{"consent declined uses the saved capture", "", string(constants.UsageSourceCache), string(constants.UsageSourceCache), false, 28, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			writeFile(t, app.ConfigPath, fmt.Sprintf("version = 1\nautomatic_login_maintenance = %t\n", tc.consent))
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			captured := app.Now()
			now := captured.Add(time.Hour)
			prior := now.Add(-20 * time.Minute)
			app.Now = func() time.Time { return now }
			reset := now.Add(time.Hour)
			payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), payload); err != nil {
				t.Fatal(err)
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
				Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: captured, ObservedAt: prior,
				Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 13, ResetsAt: reset}},
			}}})
			var done <-chan error
			if tc.consent {
				home := app.codexSharedRunHome("main")
				writeFile(t, filepath.Join(home, "auth.json"), string(payload))
				holdQuotaFixtureLease(t, app, "codex-shared-run-main")
				var socket string
				socket, done = serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), tc.quota, tc.quota == `{}`)
				current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), constants.RunConnectionTerminalLocal)
				observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionTerminalLocal, runner.CodexAppServerGeneration(current, os.Getpid()))
			}
			gets, dials := 0, 0
			app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
				dials++
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				gets++
				if req.Header.Get("ChatGPT-Account-Id") != officialQuotaFixtureWorkspace {
					t.Error("saved GET used the wrong capture")
				}
				body := quotaResponse(constants.ToolCodex, 28, reset, false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			ctx := t.Context()
			var originalHistory string
			if tc.forecast {
				ctx = withHumanQuotaOutput(ctx, commonOpts{Format: formatText})
				history := quotaHistory{SchemaVersion: constants.SchemaVersion}
				for i, used := range []float64{43, 45} {
					history.Samples = append(history.Samples, quotaHistorySample{
						Tool: constants.ToolCodex, Account: "main", AccountGeneration: accountGeneration(captured), CodexSource: constants.QuotaHistoryCodexAppServer,
						Sample: usagelimit.Sample{At: prior.Add(time.Duration(i) * 10 * time.Minute), Window: usagelimit.Window{
							ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: time.Unix(1800000000, 0).UTC(),
						}},
					})
				}
				if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
					t.Fatal(err)
				}
				originalHistory = readFile(t, app.quotaHistoryFile())
			}
			read := func(cachedOnly bool) accountItem {
				t.Helper()
				report, err := buildLsWithUsage(ctx, app, app.readState(), cachedOnly, false)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || len(report.Accounts[0].Usage.Windows) != 1 {
					t.Fatalf("invalid account report: %+v, error = %v", report, err)
				}
				return report.Accounts[0]
			}
			if cached := read(true); cached.Usage.Windows[0].UsedPercent != 13 || gets != 0 || dials != 0 {
				t.Fatal("cached-only listing attempted acquisition")
			}
			liveRow, replayedRow := read(false), read(false)
			first, again := liveRow.Usage, replayedRow.Usage
			if tc.forecast {
				part := usagelimit.Parts(first.Windows, now)[0]
				if live, replay := liveRow.forecasts.pace(part, now), replayedRow.forecasts.pace(part, now); live != (listingPace{mark: "!4h25m"}) ||
					replay != (listingPace{mark: "!4h25m", previous: true}) {
					t.Fatalf("forecasts from two watch samples and the listing response: live=%+v, replay=%+v", live, replay)
				}
				if readFile(t, app.quotaHistoryFile()) != originalHistory {
					t.Fatal("listing appended an observation to watch history")
				}
			}
			wantDials := 0
			if tc.consent {
				wantDials = 1
				requireManagedCodexWatchExchange(t, done)
			}
			if first.Source != constants.UsageSource(tc.firstSource) || again.Source != constants.UsageSource(tc.replaySource) || first.Windows[0].UsedPercent != tc.percent ||
				again.Windows[0].UsedPercent != tc.percent || first.ObservedAt != again.ObservedAt || gets != tc.gets || dials != wantDials {
				t.Fatalf("first = %+v, replay = %+v, GETs = %d, dials = %d", first, again, gets, dials)
			}
			if tc.percent == 13 && first.ObservedAt != prior.Format(time.RFC3339) {
				t.Error("failed quota changed the original observation time")
			}
			if constants.UsageSource(tc.firstSource) == constants.UsageSourceAppServer {
				cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				entry, _ := cache.byAccount(constants.ToolCodex, "main")
				if entry.ProbedAt != nil {
					t.Error("successful App Server reading recorded a failed attempt")
				}
			}
		})
	}
}

func TestListingManagedCodexChecksCaptureAndFinalClock(t *testing.T) {
	chdirTemp(t)
	t.Run("clock rolls back", func(t *testing.T) { testDiscardedListingManagedCodexReceipt(t, false) })
	t.Run("later GET cancels listing", func(t *testing.T) { testDiscardedListingManagedCodexReceipt(t, true) })
}

func testDiscardedListingManagedCodexReceipt(t *testing.T, cancelGET bool) {
	t.Helper()
	app := testApp(t, nil)
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	captureOfficialQuotaFixture(t, app, "side", officialQuotaFixtureOtherUser)
	captured := app.Now()
	now := captured.Add(time.Hour)
	side, _ := quotaLiveLogin(officialQuotaFixtureOtherUser, officialQuotaFixtureOtherUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "side", "auth"), side); err != nil {
		t.Fatal(err)
	}
	var clock atomic.Int64
	app.Now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	clock.Store(captured.Add(-time.Second).Unix())
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
	home := app.codexSharedRunHome("main")
	writeFile(t, filepath.Join(home, "auth.json"), string(payload))
	holdQuotaFixtureLease(t, app, "codex-shared-run-main")
	socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), officialQuotaFixtureResult, false)
	mode := constants.RunConnectionTerminalLocal
	current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
	observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(current, os.Getpid()))
	gets, dials := 0, 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials++
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		gets++
		if cancelGET {
			cancel()
			return nil, ctx.Err()
		}
		clock.Store(now.Add(-time.Minute).Unix())
		return nil, os.ErrPermission
	})}
	if _, err := buildLsWithUsage(t.Context(), app, app.readState(), false, false); err != nil || gets != 0 || dials != 0 {
		t.Fatalf("future capture started acquisition: GETs=%d, dials=%d, error=%v", gets, dials, err)
	}
	clock.Store(now.Unix())
	prior := now.Add(-20 * time.Minute)
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: captured, ObservedAt: prior,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 13, ResetsAt: now.Add(time.Hour)}},
	}}})
	report, err := buildLsWithUsage(ctx, app, app.readState(), false, false)
	requireManagedCodexWatchExchange(t, done)
	if err != nil || gets != 1 || dials != 1 || len(report.Accounts) != 2 || report.Accounts[0].Usage == nil ||
		report.Accounts[0].Usage.Source != constants.UsageSourceCache || report.Accounts[0].Usage.ObservedAt != prior.Format(time.RFC3339) {
		t.Fatalf("listing exposed a discarded App Server reply: %+v, GETs=%d, dials=%d, error=%v", report, gets, dials, err)
	}
	if _, err := os.Stat(app.Paths.ManagedCodexUsageFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listing saved a discarded App Server receipt: %v", err)
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	entry, _ := cache.byAccount(constants.ToolCodex, "main")
	if cancelGET {
		if entry.ProbedAt == nil || !entry.ProbedAt.Equal(now) || !entry.ProbeCapturedAt.Equal(captured) {
			t.Fatal("cancelled listing lost the completed App Server attempt's cooldown")
		}
		watch := newQuotaCollector(app)
		watch.managedCodexReadings = make(map[string]managedCodexQuotaReading)
		if _, _, err := watch.tickWithUsage(t.Context(), true, nil); err != nil || gets != 1 || dials != 1 {
			t.Fatalf("fresh watch ignored the cancelled listing's cooldown: GETs=%d, dials=%d, error=%v", gets, dials, err)
		}
	} else if entry.ProbedAt != nil {
		t.Fatal("clock rollback saved a future cooldown")
	}
}

func TestQuotaWatchManagedCodexReplacesRecentCacheOnRefresh(t *testing.T) {
	for _, tc := range []struct {
		name           string
		withFiveHour   bool
		firstDialFails bool
	}{
		{"weekly-only response", false, false},
		{"five-hour reset before second refresh", true, false},
		{"initialized route with a failed first dial", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testManagedCodexWatchRefresh(t, tc.withFiveHour, tc.firstDialFails)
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
	retryAt := collector.attempts[toolAccount{constants.ToolCodex, label}].at.Add(usageReadingTTL)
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
	projection := quotaAccount{Tool: constants.ToolCodex, Account: label, State: constants.QuotaWatchUnavailable, generation: first.generation}
	collector.managedCodexReadings[label].project(&projection, retryAt, false, true)
	if projection.State != constants.QuotaCacheReplay || projection.Usage == nil ||
		projection.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
		len(projection.Forecasts) != 0 {
		t.Fatalf("refresh republished the failed retry's cached reading as current: %+v", projection)
	}
	report.ObservedAt = receivedAt.Add(-time.Nanosecond)
	report.Accounts[0].liveFileFailure = quotaLiveFileUnverified
	collector.discardQuotaClockEvidence(&report, nil)
	if row := report.Accounts[0]; row.Usage != nil || row.State != constants.QuotaWatchClockReversed || row.ManagedLogin != "" || row.liveFileFailure != "" {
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

func testManagedCodexWatchRefresh(t *testing.T, withFiveHour, firstDialFails bool) {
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
	observedTerminal := hasInitializedCodexServer
	ready := true
	hasInitializedCodexServer = func(scope runner.CodexConnectionScope, generation, route string) (bool, error) {
		initialized, err := observedTerminal(scope, generation, route)
		return ready && initialized, err
	}
	ticks := make(chan time.Time)
	close(ticks)
	dial := app.unixDialer()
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

	// The store publishes its reference before a terminal initializes.
	ref := filepath.Join(home, codexTUIReference)
	refreshes := 0
	ready = firstDialFails
	dialFailed := false
	app.dialUnix = func(ctx context.Context, network, address string) (net.Conn, error) {
		if refreshes == 0 && firstDialFails {
			dialFailed = true
			return nil, os.ErrNotExist
		}
		if refreshes != 1 {
			t.Fatal("watch dialed before terminal initialization or after its first quota request")
		}
		return dial(ctx, network, address)
	}
	app.Env.Getenv = func(key string) string {
		if key == constants.QuotaRefreshGapsEnv {
			refreshes++
			switch refreshes {
			case 1:
				ready = true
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
	if dialFailed != firstDialFails {
		t.Fatal("the fixture did not reach the expected dial state before refresh")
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
		if i >= 2 && (row.Usage.Source != constants.UsageSourceAppServer || row.Usage.Observation == nil || row.Usage.Observation.At != now.Format(time.RFC3339Nano)) {
			t.Fatalf("resident projection %d: %s", i, line)
		}
		// The admitted response starts its series. The refresh after the
		// five-hour reset keeps the weekly forecast of the same response.
		wantForecasts := []string{}
		if i >= 2 {
			if withFiveHour && i == 2 {
				wantForecasts = append(wantForecasts, constants.UsageWindowFiveHour)
			}
			wantForecasts = append(wantForecasts, constants.UsageWindowSevenDay)
		}
		gotForecasts := []string{}
		for _, f := range row.Forecasts {
			if f.State != constants.ForecastInsufficientHistory {
				t.Fatalf("report %d forecast state: %s", i, line)
			}
			gotForecasts = append(gotForecasts, f.ID)
		}
		if !slices.Equal(gotForecasts, wantForecasts) {
			t.Fatalf("report %d forecasts %v, want %v: %s", i, gotForecasts, wantForecasts, line)
		}
		t.Logf("snapshot %d: %s %s, %s %.0f%% used, reset %s", i, row.Usage.Source, row.Usage.ObservedAt, weekly.ID, want, reset.Format(time.RFC3339))
	}
	assertManagedCodexWatchReplay(t, lines[4], now, withFiveHour, true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	history, err := loadQuotaHistory(app.quotaHistoryFile())
	wantSamples := 1
	if withFiveHour {
		wantSamples = 2
	}
	if err != nil || len(history.Samples) != wantSamples || strings.Contains(stdout, officialQuotaFixtureWorkspace) || strings.Contains(stdout, officialQuotaFixtureUser) {
		t.Fatal("the resident response was not recorded once or exposed private identifiers", history.Samples, err)
	}
	for _, sample := range history.Samples {
		if sample.CodexSource != constants.QuotaHistoryCodexAppServer || !sample.At.Equal(now) || sample.AccountGeneration == "" || sample.canSeed() {
			t.Fatalf("resident sample lost its source, time or generation: %+v", sample)
		}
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
		name         string
		pastWindows  bool
		receipt      bool
		observedTime time.Time
		run          func() int
	}{
		{"ls", false, true, now.Truncate(time.Second), func() int { return runLs(t.Context(), reader, opts) }},
		{"ls codex", false, true, now.Truncate(time.Second), func() int {
			return runLsTool(t.Context(), reader, opts, lsRequest{target: constants.ToolCodex})
		}},
		{"ls account --cached-only", false, true, now.Truncate(time.Second), func() int { return runLsAccountWithUsage(t.Context(), reader, opts, true) }},
		{"desktop cached listing", true, true, now, func() int { return runLsAccountWithUsage(t.Context(), reader, opts, true) }},
		{"quota list", false, true, now, func() int { return runQuotaAccountView(t.Context(), reader, opts, constants.ToolCodex, false, false) }},
		{"local-only watch", false, false, now.Truncate(time.Second), func() int { return runLocalQuotaWatch(t.Context(), reader, opts, ticks, nil) }},
		{"desktop local-only watch", true, true, now, func() int { return runLocalQuotaWatch(t.Context(), reader, opts, ticks, nil) }},
	} {
		pastWindows := ""
		if tc.pastWindows {
			pastWindows = "1"
		}
		t.Setenv(constants.QuotaPastWindowsEnv, pastWindows)
		t.Setenv(constants.QuotaAppServerReceiptEnv, pastWindows)
		code, stdout, stderr := captureBoth(t, tc.run)
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(stdout)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		result := compact.String()
		if code != 0 || !strings.Contains(result, `"used_percent":51`) || !strings.Contains(result, `"cache_replay"`) ||
			!strings.Contains(result, `"observed_at":"`+tc.observedTime.Format(time.RFC3339Nano)+`"`) ||
			strings.Contains(result, `"used_percent":47`) || strings.Contains(result, `"managed_login"`) {
			t.Errorf("%s returned %d: %s%s", tc.name, code, stdout, stderr)
		}
		expectPast := withFiveHour && tc.pastWindows
		if strings.Contains(result, `"app_server_received_at":"`+now.Format(time.RFC3339Nano)+`"`) != tc.receipt {
			t.Errorf("%s projected incorrect App Server provenance: %s", tc.name, result)
		}
		if strings.Contains(result, `"id":"five_hour"`) != expectPast ||
			expectPast && !strings.Contains(result, string(shortEvidence)) {
			t.Errorf("%s projected incorrect five-hour evidence: %s", tc.name, result)
		}
	}
	// A regular restarted watch can display the receipt without the permission to open a server.
	reader.Now = func() time.Time { return now.Add(10 * time.Minute) }
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	t.Setenv(constants.QuotaAppServerReceiptEnv, "1")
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
			if !strings.Contains(report, `"app_server_received_at":"`+now.Format(time.RFC3339Nano)+`"`) {
				t.Errorf("restarted watch lost App Server provenance: %s", report)
			}
		}
	}
	code, output, stderr := captureBoth(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), reader, commonOpts{}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	})
	if code != 0 || !strings.Contains(output, "Codex App Server") || !strings.Contains(output, now.Local().Format("15:04")) {
		t.Errorf("human watch lost the original App Server receipt time: %d: %s%s", code, output, stderr)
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
	if got := reportAt; got != now || dials != 1 || gets != 1 || row.State != constants.QuotaWatchClockReversed || row.ManagedLogin != "" {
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
