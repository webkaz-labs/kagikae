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

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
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
				if eligible(live) && begin(ctx) {
					t.Fatal("retry persistence failure authorized a request")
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

func failReloginWatchDirectorySync(t *testing.T, path string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	syncDir := patch.SyncDir
	patch.SyncDir = func(path string) error {
		if path == dir {
			return errors.New("fixture directory sync failure")
		}
		return syncDir(path)
	}
	t.Cleanup(func() { patch.SyncDir = syncDir })
}

func TestReloginWatchRetryChecksStateAncestorsBeforePublication(t *testing.T) {
	for _, tc := range []struct {
		name        string
		writable    bool
		hasPrevious bool
	}{
		{name: "private ancestor could not sync"},
		{name: "private ancestor could not sync with an existing record", hasPrevious: true},
		{name: "runtime setup left a group-writable ancestor", writable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			stateRoot := filepath.Join(home, "team-state")
			app := testAppAtHome(home, map[string]string{"XDG_STATE_HOME": stateRoot})
			if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			const prior = `{"schema_version":1,"attempted_at":{"main":"2026-06-11T01:23:45Z"}}`
			path := filepath.Join(app.Paths.StateDir, reloginWatchRetryFile)
			if tc.hasPrevious {
				writeFile(t, path, prior)
			}
			if tc.writable {
				if err := os.Chmod(stateRoot, 0o775); err != nil {
					t.Fatal(err)
				}
			} else {
				failReloginWatchDirectorySync(t, home)
			}
			if got := app.updateCodexWatchRetries(t.Context(), "side", true); got != constants.ReloginWatchUnavailable {
				t.Fatalf("unsafe or unsynced ancestor authorized provider action: %q", got)
			}
			if tc.hasPrevious {
				if readFile(t, path) != prior {
					t.Fatal("previous reservation changed")
				}
			} else if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("reservation was published: %v", err)
			}
		})
	}
}

func TestReloginWatchRetryChecksAncestorsAcrossOwnershipBoundaries(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	upper := filepath.Join(home, "team-state")
	boundary := filepath.Join(upper, "system")
	state := filepath.Join(boundary, "kagikae")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(upper, 0o770); err != nil {
		t.Fatal(err)
	}
	lstat := func(path string, info *unix.Stat_t) error {
		if err := unix.Lstat(path, info); err != nil {
			return err
		}
		if path == boundary {
			info.Uid ^= 1
		}
		return nil
	}
	if err := syncCodexWatchRetryAncestors(state, lstat); !errors.Is(err, quotaSourceUnsafe) {
		t.Fatalf("writable ancestor above another owner was not refused: %v", err)
	}
}

func TestReloginWatchRetryLockAcrossRuntimeDirs(t *testing.T) {
	home := t.TempDir()
	first := testAppAtHome(home, map[string]string{"XDG_RUNTIME_DIR": t.TempDir()})
	second := testAppAtHome(home, map[string]string{"XDG_RUNTIME_DIR": t.TempDir()})
	if got := first.updateCodexWatchRetries(t.Context(), "main", true); got != "" {
		t.Fatalf("initial reservation = %s", got)
	}
	dir, err := filepath.EvalSymlinks(first.Paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	next := second.Now().Add(reloginWatchRetryWait)
	first.Now = func() time.Time { return next }
	other := testApp(t, nil)
	syncFile := patch.SyncFile
	t.Cleanup(func() { patch.SyncFile = syncFile })
	patch.SyncFile = func(f *os.File) error {
		if filepath.Dir(f.Name()) == dir {
			patch.SyncFile = syncFile
			if got := second.updateCodexWatchRetries(t.Context(), "side", true); got != constants.ReloginWatchRetryLater {
				t.Fatalf("same state with another runtime authorized concurrent publication: %q", got)
			}
			if got := other.updateCodexWatchRetries(t.Context(), "side", true); got != "" {
				t.Fatalf("different state was blocked by the reservation: %q", got)
			}
		}
		return syncFile(f)
	}
	if got := first.updateCodexWatchRetries(t.Context(), "main", true); got != "" {
		t.Fatalf("replacement reservation = %q", got)
	}
	second.Now = first.Now
	if got := second.updateCodexWatchRetries(t.Context(), "side", true); got != "" {
		t.Fatalf("second label reservation = %q", got)
	}
	for _, name := range []string{"main", "side"} {
		if got := first.updateCodexWatchRetries(t.Context(), name, true); got != constants.ReloginWatchRetryLater {
			t.Errorf("reservation for %s did not survive both writes: %q", name, got)
		}
	}
}

func TestReloginWatchRechecksCooldownAtReservation(t *testing.T) {
	app := testApp(t, nil)
	other := testAppAtHome(app.Env.Home, map[string]string{"XDG_RUNTIME_DIR": t.TempDir()})
	now := app.Now()
	live := runningCodexLoginFixture(now.Add(-time.Hour), now, "managed", "fixture-refresh")
	row := app.watchCodex(t.Context(), "main", func(ctx context.Context, name string, eligible func([]byte) bool, begin func(context.Context) bool) (managedCodexReloginReport, error) {
		if !eligible(live) {
			t.Fatal("due login did not reach setup")
		}
		if got := other.updateCodexWatchRetries(ctx, name, true); got != "" {
			t.Fatalf("competing reservation = %q", got)
		}
		if begin(ctx) {
			t.Fatal("competing reservation did not block the request")
		}
		return managedCodexReloginReport{}, errManagedCodexRefreshNotDue
	})
	if row.Status != constants.ReloginWatchRetryLater {
		t.Fatalf("row = %+v, want retry_later", row)
	}
}

func TestReloginWatchRetryRejectsUnsafePaths(t *testing.T) {
	for _, mode := range []string{"writable state", "writable ancestor", "symlink lock", "hard-linked lock", "writable lock"} {
		t.Run(mode, func(t *testing.T) {
			app := testApp(t, nil)
			path := filepath.Join(app.Paths.StateDir, reloginWatchRetryFile)
			lockPath := lock.Path(app.Paths.StateDir, reloginWatchRetryLock)
			target := filepath.Join(t.TempDir(), "existing")
			writeFile(t, target, "keep")
			parent := app.Paths.StateDir
			if mode == "writable ancestor" {
				parent = filepath.Dir(parent)
			}
			if err := os.MkdirAll(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			var err error
			switch mode {
			case "writable state", "writable ancestor":
				err = os.Chmod(parent, 0o770)
			case "symlink lock":
				err = os.Symlink(target, lockPath)
			case "hard-linked lock":
				err = os.Link(target, lockPath)
			case "writable lock":
				writeFile(t, lockPath, "keep")
				err = os.Chmod(lockPath, 0o660)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := app.updateCodexWatchRetries(t.Context(), "main", true); got != constants.ReloginWatchUnavailable {
				t.Fatalf("unsafe retry path returned %q", got)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) || readFile(t, target) != "keep" {
				t.Fatal("unsafe retry path permitted a publication or a changed target")
			}
			if mode == "writable ancestor" {
				if _, err := os.Lstat(app.Paths.StateDir); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("created state below an unsafe ancestor: %v", err)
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
	manual, err := app.acquirePreparedCodexLock(t.Context(), "zeta")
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
		{Tool: constants.ToolClaude, Account: "main", Status: constants.ReloginWatchReloginNeeded, SnapshotCredential: string(constants.CredentialStale), SnapshotReloginBy: now.Add(-time.Hour)},
		{Tool: constants.ToolClaude, Account: "side", Status: constants.ReloginWatchReloginSoon, SnapshotCredential: string(constants.CredentialExpiring), SnapshotReloginBy: now.Add(time.Hour)},
		{Tool: constants.ToolCodex, Account: "main", Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginWatchNotDue},
		{Tool: constants.ToolCodex, Account: "side", Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginWatchUnavailable},
		{Tool: constants.ToolCodex, Account: "zeta", Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginWatchRetryLater},
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || stderr != "" {
		t.Fatalf("expected two NDJSON reports with no stderr, got %q and %q", out, stderr)
	}
	for _, line := range lines {
		report := decodeReport[reloginWatchReport](t, line, "relogin_watch_report")
		if !report.CheckedAt.Equal(now) || len(report.Accounts) != len(want) {
			t.Fatalf("unexpected report %+v", report)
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
	short, cancel := context.WithTimeout(t.Context(), managedCodexIdleRefreshTimeout-time.Second)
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
		code, out, stderr := captureBoth(t, func() int { return cmdRelogin(t.Context(), args, testNewApp) })
		mustExit(t, constants.ExitUsage, code, out+stderr)
		if !strings.Contains(out, "kae relogin --watch [--json]") {
			t.Fatalf("missing usage guidance for %v", args)
		}
	}
}

func TestCodexHeadlessWatchRemembersBrowserPending(t *testing.T) {
	t.Chdir(t.TempDir())
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, map[string]string{"KAE_RELOGIN_HEADLESS": "1"})
	configureBrowserVerificationFixture(t, app)
	app.Config.Browser = nil
	const name = "main"
	captureOfficialQuotaFixture(t, app, name, officialQuotaFixtureUser)
	accountDir := app.Paths.AccountDir(constants.ToolCodex, name)
	capture, found, err := account.Load(accountDir)
	if err != nil || !found {
		t.Fatal("could not read fixture metadata")
	}
	capture.Identity = "you@example.com"
	if err := account.Save(accountDir, capture); err != nil {
		t.Fatal(err)
	}
	if !app.provisionDedicatedChromeSelection(t.Context(), constants.ToolCodex, name) {
		t.Fatal("could not prepare the dedicated profile")
	}
	shared := app.codexSharedRunHome(name)
	livePath := filepath.Join(shared, codexSharedAuthFile)
	live := app.codexBrowserCapture(t.Context(), name)
	writeFile(t, filepath.Join(shared, codexSharedSeededFile), "")
	writeFile(t, livePath, string(live))

	const approval = "https://auth.openai.com/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback"
	chromeStarts := stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, false)
	consented := true
	if err := app.openScheduledReloginChrome(t.Context(), app.reloginChromeProfile(constants.ToolCodex, name), approval, &scheduledBrowserRelogin{
		authorize: func(context.Context) bool { return consented },
		reserve: func(context.Context) error {
			consented = false
			return nil
		},
	}); !errors.Is(err, errScheduledBrowserApproval) || *chromeStarts != 1 {
		t.Fatalf("revocation while recording the attempt did not stop browser navigation: %v", err)
	}
	*chromeStarts = 0
	stillDue := func(candidate []byte) bool { return string(candidate) == string(live) }
	begin := func(context.Context) bool { return true }
	providerAttempts := 0
	run := func(ctx context.Context, _ string, _ string, _ []string, open func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
		providerAttempts++
		if err := open(ctx, approval); !errors.Is(err, errScheduledBrowserApproval) {
			t.Fatalf("expected the unattended opener to stop at user approval: %v", err)
		}
		return codex.OfficialQuotaPrincipal{}, os.ErrInvalid
	}
	if _, err := app.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return false }, run, stillDue, begin); !errors.Is(err, errScheduledBrowserApproval) || providerAttempts != 0 {
		t.Fatalf("unconsented browser flow did not stop: %v", err)
	}
	lease, err := lock.Acquire(app.Paths.LocksDir(), "codex-browser-login")
	if err != nil {
		t.Fatal(err)
	}
	_, busy := app.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return true }, run, stillDue, begin)
	lease.Close()
	if !errors.Is(busy, errReloginWatchPending) || providerAttempts != 0 {
		t.Fatalf("busy verification should defer without starting an attempt: %v", busy)
	}
	_, replaced := app.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return true }, run,
		func([]byte) bool { return false }, begin)
	if !errors.Is(replaced, errManagedCodexRefreshNotDue) || providerAttempts != 0 {
		t.Fatalf("replacement credential unexpectedly started a login: %v", replaced)
	}
	reserveRetry := func(ctx context.Context) bool { return app.updateCodexWatchRetries(ctx, name, true) == "" }
	startupFailed := false
	_, err = app.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return true },
		func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
			startupFailed = true
			return codex.OfficialQuotaPrincipal{}, os.ErrInvalid
		}, stillDue, reserveRetry)
	if !startupFailed || err == nil || errors.Is(err, errScheduledBrowserApproval) {
		t.Fatalf("failed official login startup incorrectly required user approval: %v", err)
	}
	_, err = app.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return true }, run, stillDue, reserveRetry)
	if !errors.Is(err, errReloginWatchPending) || providerAttempts != 0 {
		t.Fatalf("startup retried during its cooldown: %v", err)
	}
	// A request that never left the Mac leaves no handoff.
	stubHeadlessReloginPipe(t, approval, nil, false, false, false, approvalPageRequest, approvalPageFailure("net::ERR_NAME_NOT_RESOLVED"))
	_, err = app.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return true },
		func(ctx context.Context, _ string, _ string, _ []string, open func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
			return codex.OfficialQuotaPrincipal{}, open(ctx, approval)
		}, stillDue, begin)
	if rows := app.pendingBrowserAccounts(t.Context(), constants.ToolCodex, ""); !errors.Is(err, errReloginWatchPending) || len(rows) != 0 {
		t.Fatalf("an unsent request left the handoff %v: %v", rows, err)
	}
	chromeStarts = stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, false)
	for range 2 {
		worker := testAppAtHome(home, map[string]string{"KAE_RELOGIN_HEADLESS": "1"})
		configureBrowserVerificationFixture(t, worker)
		worker.Config.Browser = nil
		worker.Now = func() time.Time { return app.Now().Add(time.Hour) }
		_, err := worker.watchCodexBrowserRelogin(t.Context(), name, preparedCodexStore{}, func() bool { return true }, run, stillDue, begin)
		if !errors.Is(err, errScheduledBrowserApproval) {
			t.Fatalf("expected pending approval: %v", err)
		}
	}
	if *chromeStarts != 1 || providerAttempts != 1 {
		t.Fatalf("pending approval repeated after restart: chrome=%d login=%d", *chromeStarts, providerAttempts)
	}
	next := 0
	report, err := app.checkReloginWatchMode(t.Context(), &next, nil, constants.ReloginWatchAutomatic)
	if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != constants.ReloginWatchReloginNeeded ||
		report.Accounts[0].statusLabel() != "Re-login needed" {
		t.Fatalf("foreground watch did not show pending approval: %+v, %v", report, err)
	}
	if retries, err := app.readCodexWatchRetries(t.Context()); err != nil || retries.BrowserTarget != nil || retries.ClaudeBrowserTarget != nil {
		t.Fatalf("browser handoff changed the legacy Codex cooldown schema: %v", err)
	}
	if rows := app.pendingBrowserAccounts(t.Context(), constants.ToolCodex, ""); len(rows) != 1 || rows[0] != name {
		t.Fatalf("automatic status lost the Codex browser handoff: %v", rows)
	}
	data, err := os.ReadFile(livePath)
	if err != nil || string(data) != string(live) {
		t.Fatalf("the existing credential changed without approval: %v", err)
	}
	writeFile(t, livePath, string(live)+"\n")
	if rows := app.pendingBrowserAccounts(t.Context(), constants.ToolCodex, ""); len(rows) != 0 {
		t.Fatal("a changed credential inherited the old browser handoff")
	}
}
