package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestReloginWatchRefreshWindowAndRetry(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := start
	home := t.TempDir()
	var payload []byte
	var result error
	var attempted int
	refresh := func(ctx context.Context, _ string, eligible func([]byte) bool, begin func(context.Context) bool) (managedCodexReloginReport, error) {
		if errors.Is(result, errReloginWatchPending) {
			return managedCodexReloginReport{}, result
		}
		if !eligible(payload) {
			return managedCodexReloginReport{}, errManagedCodexRefreshNotDue
		}
		if !begin(ctx) {
			return managedCodexReloginReport{}, errManagedCodexRefreshNotDue
		}
		attempted++
		return managedCodexReloginReport{}, result
	}
	unconfirmed := errf(constants.ExitAuthMissing, "private fixture diagnostic").withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	for _, tc := range []struct {
		name, account, token string
		at, expires          time.Duration
		err                  error
		status               string
		calls                int
	}{
		{"healthy access", "main", "fixture-one", 0, 301 * time.Second, nil, constants.ReloginWatchNotDue, 0},
		{"missing refresh", "main", "", 0, 5 * time.Minute, nil, constants.ReloginWatchUnavailable, 0},
		{"five-minute boundary", "main", "fixture-one", 0, 5 * time.Minute, unconfirmed, constants.ReloginWatchRefreshUnconfirmed, 1},
		{"restarted with a replacement grant", "main", "fixture-three", time.Minute, 5 * time.Minute, nil, constants.ReloginWatchRetryLater, 1},
		{"healthy after restart", "main", "fixture-one", time.Minute, time.Hour, nil, constants.ReloginWatchNotDue, 1},
		{"other account", "side", "fixture-two", time.Minute, 5 * time.Minute, nil, constants.ReloginWatchRefreshed, 2},
		{"expired retry with expired access", "main", "fixture-one", 15 * time.Minute, -time.Minute, unconfirmed, constants.ReloginWatchRefreshUnconfirmed, 3},
		{"browser approval pending", "side", "fixture-four", 16 * time.Minute, -time.Minute, errReloginWatchPending, constants.ReloginWatchRetryLater, 3},
		{"browser approval cleared", "side", "fixture-four", 17 * time.Minute, -time.Minute, nil, constants.ReloginWatchRefreshed, 4},
		{"clock moved backwards", "side", "fixture-four", 10 * time.Minute, -time.Minute, nil, constants.ReloginWatchRetryLater, 4},
		{"rebased retry expired", "side", "fixture-four", 25 * time.Minute, -time.Minute, nil, constants.ReloginWatchRefreshed, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now = start.Add(tc.at)
			payload = runningCodexLoginFixture(now, now.Add(tc.expires), "managed", tc.token)
			result = tc.err
			app := testAppAtHome(home, nil)
			app.Now = func() time.Time { return now }
			row := app.watchCodex(t.Context(), tc.account, refresh)
			if row.Status != tc.status || row.Account != tc.account || attempted != tc.calls {
				t.Fatalf("row = %+v with %d requests, want %s/%s and %d requests", row, attempted, tc.account, tc.status, tc.calls)
			}
		})
	}
}

func TestReloginWatchRetryPersistenceFailure(t *testing.T) {
	for _, tc := range []struct {
		name, record string
	}{
		{"invalid JSON", "fixture-private-diagnostic"},
		{"unknown schema", `{"schema_version":2,"attempted_at":{}}`},
		{"incomplete record", `{"schema_version":1}`},
		{"oversized record", strings.Repeat(" ", reloginWatchRetryLimit) + `{"schema_version":1,"attempted_at":{}}`},
		{"sync failure", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			path := filepath.Join(app.Paths.StateDir, reloginWatchRetryFile)
			if tc.record != "" {
				writeFile(t, path, tc.record)
			} else {
				syncFile := patch.SyncFile
				patch.SyncFile = func(*os.File) error { return errors.New("fixture-private-diagnostic") }
				t.Cleanup(func() { patch.SyncFile = syncFile })
			}
			now := app.Now()
			live := runningCodexLoginFixture(now.Add(-time.Hour), now, "managed", "fixture-private-refresh")
			row := app.watchCodex(t.Context(), "main", func(ctx context.Context, _ string, eligible func([]byte) bool, begin func(context.Context) bool) (managedCodexReloginReport, error) {
				if !eligible(live) || begin(ctx) {
					t.Fatal("an eligible login must stop before the request when retry persistence fails")
				}
				return managedCodexReloginReport{}, errManagedCodexRefreshNotDue
			})
			if row.Status != constants.ReloginWatchUnavailable {
				t.Fatalf("row = %+v, want unavailable", row)
			}
			if tc.record != "" && readFile(t, path) != tc.record {
				t.Fatal("watch overwrote unreadable metadata")
			}
			if tc.record == "" {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("failed publication left a record: %v", err)
				}
			}
		})
	}
}

func TestReloginWatchStreamsClaudeSnapshotsAndSkipsUnreadyCodex(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	for _, acc := range []struct {
		name       string
		credential string
	}{
		{"beta", ""},
		{"main", refreshBackedClaudeCred(now, -time.Hour)},
		{"side", refreshBackedClaudeCred(now, time.Hour)},
	} {
		if acc.credential == "" {
			if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, acc.name), account.Account{Tool: constants.ToolClaude, Name: acc.name}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		seedClaudeOAuth(t, app, acc.credential)
		code, out := captureStdout(t, func() int {
			return runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, acc.name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}

	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	captureOfficialQuotaFixture(t, app, "side", officialQuotaFixtureUser)
	captureOfficialQuotaFixture(t, app, "zeta", officialQuotaFixtureUser)
	manual, err := app.acquirePreparedCodexLock("zeta")
	if err != nil {
		t.Fatal(err)
	}
	defer manual.Release()
	const token = "fixture-private-refresh"
	ad := testBackend(t, app)
	if err := ad.Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"),
		runningCodexLoginFixture(now.Add(-time.Hour), now.Add(-time.Minute), "saved", "fixture-saved-token")); err != nil {
		t.Fatal(err)
	}
	home := app.codexSharedRunHome("main")
	live := runningCodexLoginFixture(now, now.Add(time.Hour), "managed", token)
	writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
	target := filepath.Join(home, codexSharedAuthFile)
	writeFile(t, target, string(live))
	holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

	socket, _ := wsrpctest.ServeEach(t, func(*wsrpctest.Peer) {})
	mode := constants.RunConnectionTerminalLocal
	route := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
	observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(route, os.Getpid()))
	app.dialUnix = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("healthy or stopped Codex account dialed a server")
		return nil, errors.New("unexpected dial")
	}
	refuseReloginPreviewTestLaunch(t)

	ticks := make(chan time.Time, 1)
	ticks <- now.Add(time.Minute)
	close(ticks)
	code, out, stderr := captureBoth(t, func() int {
		return runReloginWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	for _, private := range []string{token, app.Env.Home, socket} {
		if strings.Contains(out+stderr, private) {
			t.Fatal("watch output leaked credential data or a local path")
		}
	}
	want := []reloginWatchRow{
		{Tool: constants.ToolClaude, Account: "beta", Status: constants.ReloginWatchUnavailable, SnapshotCredential: constants.ReloginDueUnknown},
		{Tool: constants.ToolClaude, Account: "main", Status: constants.ReloginWatchReloginNeeded, SnapshotCredential: constants.CredentialStale, SnapshotReloginBy: now.Add(-time.Hour)},
		{Tool: constants.ToolClaude, Account: "side", Status: constants.ReloginWatchReloginSoon, SnapshotCredential: constants.CredentialExpiring, SnapshotReloginBy: now.Add(time.Hour)},
		{Tool: constants.ToolCodex, Account: "main", Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginWatchNotDue},
		{Tool: constants.ToolCodex, Account: "side", Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginWatchUnavailable},
		{Tool: constants.ToolCodex, Account: "zeta", Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginWatchRetryLater},
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || stderr != "" {
		t.Fatalf("expected two NDJSON reports with no stderr, got %q and %q", out, stderr)
	}
	for _, line := range lines {
		var report reloginWatchReport
		if err := json.Unmarshal([]byte(line), &report); err != nil || report.SchemaVersion != 1 ||
			!report.CheckedAt.Equal(now) || len(report.Accounts) != len(want) {
			t.Fatalf("unexpected report %+v (%v)", report, err)
		}
		for i, row := range report.Accounts {
			if row != want[i] {
				t.Errorf("row %d = %+v, want %+v", i, row, want[i])
			}
		}
	}
	if readFile(t, target) != string(live) {
		t.Fatal("watch changed a healthy live credential")
	}
	short, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	next := 1
	bounded, err := app.foregroundReloginWatchPass(short, &next)
	if err != nil || len(bounded.Accounts) != len(want) || next != 1 {
		t.Fatalf("short pass advanced the next account: cursor %d, report %+v, error %v", next, bounded, err)
	}
	for _, row := range bounded.Accounts {
		if row.Tool == constants.ToolCodex && row.Status != constants.ReloginWatchRetryLater {
			t.Fatalf("started an attempt without sufficient time: %+v", row)
		}
	}

	held, err := lock.Acquire(app.Paths.LocksDir(), reloginWatchLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	code, out, stderr = captureBoth(t, func() int {
		return runReloginWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks)
	})
	mustExit(t, constants.ExitLockBusy, code, out+stderr)
	var failure errorReport
	if err := json.Unmarshal([]byte(out), &failure); err != nil || failure.ErrorCode != "lock_busy" || stderr != "" {
		t.Fatalf("unexpected watcher lock refusal: %q and %q", out, stderr)
	}
}

func TestReloginWatchRejectsOtherModes(t *testing.T) {
	for _, conflicting := range [][]string{
		{"--dry-run"},
		{"--yes"},
		{"--due"},
		{"--verify-browser"},
		{"--scope", "shared-config"},
		{"--browser-login", "prepare"},
		{"codex", "main"},
	} {
		args := append([]string{"--watch", "--json"}, conflicting...)
		code, out, stderr := captureBoth(t, func() int { return CmdRelogin(t.Context(), args) })
		mustExit(t, constants.ExitUsage, code, out+stderr)
		if !strings.Contains(out, "kae relogin --watch [--json]") {
			t.Fatalf("missing usage guidance for %v", args)
		}
	}
}
