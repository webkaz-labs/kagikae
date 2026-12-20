package cmd

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaSavedAccountRead(t *testing.T) {
	app := testApp(t, nil)
	app.Env.Proc.(*testProc).login = func(context.Context) proc.Result {
		t.Fatal("saved quota checked the Keychain")
		return proc.Result{}
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("saved quota made a provider request")
		return nil, nil
	})}
	now := app.Now()
	capturedAt := now.Add(-time.Hour)
	for _, tool := range []string{constants.ToolCodex, constants.ToolClaude} {
		for _, name := range []string{"main", "side"} {
			dir := app.Paths.AccountDir(tool, name)
			err := account.Save(dir, account.Account{
				Tool: tool, Name: name, CapturedAt: capturedAt, Identity: quotaIdentityCanary,
				Artifacts: map[string]account.Artifact{"auth": {Present: true, SecretRef: quotaTokenCanary}},
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	reset := now.Add(time.Hour)
	cachePath := app.Paths.UsageCacheFile()
	managedPath := app.Paths.ManagedCodexUsageFile()
	historyPath := app.quotaHistoryFile()
	writeFile(t, historyPath, quotaTokenCanary)
	run := func(target string) (int, string) {
		return captureStdout(t, func() int {
			return root([]string{"quota", "list", "--account", target, "--json"}, func(string) *App { return app })
		})
	}
	for _, tc := range []struct {
		name    string
		tool    string
		origin  string
		receipt time.Time
		capture time.Time
		managed bool
		corrupt bool
		want    constants.QuotaSavedStatus
		// fiveHourElapsed stores only a weekly window at zero with the watch's
		// codex_five_hour_elapsed mark, which keeps the five-hour window required.
		fiveHourElapsed bool
	}{
		{name: "codex saved-login watch at limit", tool: "codex", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedAvailable},
		{name: "codex watch with an elapsed five-hour window", tool: "codex", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt, fiveHourElapsed: true, want: constants.QuotaSavedAvailable},
		{name: "codex HTTP listing without provenance", tool: "codex", origin: "remote", capture: capturedAt, want: constants.QuotaSavedUnknown},
		{name: "claude main stale", tool: "claude", origin: "remote", receipt: now.Add(-10 * time.Minute), capture: capturedAt, want: constants.QuotaSavedStale},
		{name: "codex managed receipt", tool: "codex", origin: "local", receipt: now.Add(-time.Minute), capture: capturedAt, managed: true, want: constants.QuotaSavedAvailable},
		{name: "claude shared source ambiguous", tool: "claude", origin: "local", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedUnknown},
		{name: "codex previously captured account", tool: "codex", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt.Add(-time.Hour), want: constants.QuotaSavedUnknown},
		{name: "claude empty response", tool: "claude", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedUnavailable},
		{name: "codex saved entry without a receipt or windows", tool: "codex", origin: "remote", capture: capturedAt, want: constants.QuotaSavedUnavailable},
		{name: "claude read failure", tool: "claude", receipt: now.Add(-time.Minute), corrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var windows []usagelimit.Window
			if tc.want != constants.QuotaSavedUnavailable {
				windows = []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 100, ResetsAt: reset}}
			}
			if tc.fiveHourElapsed {
				windows = []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 100, ResetsAt: reset}}
			}
			observedAt := tc.receipt.Add(-time.Second)
			if tc.receipt.IsZero() {
				observedAt = now.Add(-time.Minute - time.Second)
			}
			entry := usageEntry{
				Tool: tc.tool, Account: "main", Origin: tc.origin, SourcePath: quotaIdentityCanary, CapturedAt: tc.capture,
				ObservedAt: observedAt, ResponseAt: tc.receipt, SnapshotAt: tc.receipt, Windows: windows,
				ClaudeCaptureVerified: tc.tool == constants.ToolClaude, CodexFiveHourElapsed: tc.fiveHourElapsed,
			}
			if tc.origin != constants.UsageOriginLocal {
				entry.SourcePath = ""
			}
			// A well-formed value with an irrelevant account's wrong window type
			// would break a full quota-cache decode.
			scoped := savedQuotaTestJSON(t, entry)
			if tc.tool == constants.ToolClaude {
				scoped = strings.Replace(scoped, "{", `{"claude_previous_period":"`+quotaIdentityCanary+`",`, 1)
			}
			raw := fmt.Sprintf(`{"schema_version":1,"entries":[{"tool":%q,"account":"side","windows":%q},%s]}`, tc.tool, quotaIdentityCanary, scoped)
			if tc.corrupt {
				raw += quotaIdentityCanary
			}
			writeFile(t, cachePath, raw)
			receipts := managedCodexUsageFile{
				SchemaVersion: constants.SchemaVersion,
				Accounts:      map[string]managedCodexReceipt{},
			}
			if tc.managed {
				allowed := false
				receipts.Accounts["main"] = managedCodexReceipt{
					CapturedAt: capturedAt, ReceivedAt: tc.receipt, Windows: windows,
					OrdinaryUsage: &codexUsagePermission{ObservedAt: tc.receipt, Allowed: &allowed},
				}
			}
			managedRaw := savedQuotaTestJSON(t, receipts)
			if tc.managed {
				managedRaw = strings.Replace(managedRaw, `"allowed": false`, `"allowed": "`+quotaIdentityCanary+`"`, 1)
			}
			writeFile(t, managedPath, managedRaw)

			code, out := run(tc.tool + "/main")
			for _, value := range []string{quotaIdentityCanary, quotaTokenCanary, app.Env.Home, "side", "credential", "ordinary_usage", "history"} {
				if strings.Contains(out, value) {
					t.Fatalf("saved quota leaked %q: %s", value, out)
				}
			}
			if tc.corrupt {
				mustExit(t, constants.ExitError, code, out)
				report := decodeReport[errorReport](t, out, "error_report")
				if report.OK || report.Message != "cannot read saved quota" {
					t.Fatalf("read failure: %s", out)
				}
			} else {
				mustExit(t, constants.ExitOK, code, out)
				report := decodeReport[quotaSavedAccountReport](t, out, "quota_saved_account_report")
				if report.Status != tc.want || report.Account != "main" || report.Tool != constants.QuotaTool(tc.tool) ||
					!report.EvaluatedAt.Equal(now) || report.Windows == nil {
					t.Fatalf("saved quota: %s", out)
				}
				switch tc.want {
				case constants.QuotaSavedAvailable, constants.QuotaSavedStale:
					if len(report.Windows) != 1 || report.Windows[0].RemainingPercent != 0 || !report.Windows[0].ResetsAt.Equal(reset) ||
						!report.ReceivedAt.Equal(tc.receipt) || (tc.managed && !report.ObservedAt.IsZero()) ||
						(!tc.managed && !report.ObservedAt.Equal(entry.ObservedAt)) {
						t.Fatalf("stored evidence: %s", out)
					}
				case constants.QuotaSavedUnavailable, constants.QuotaSavedUnknown:
					if len(report.Windows) != 0 || tc.want == constants.QuotaSavedUnknown && !report.ReceivedAt.IsZero() {
						t.Fatalf("unverified evidence: %s", out)
					}
				}
			}
			if readFile(t, cachePath) != raw || readFile(t, managedPath) != managedRaw || readFile(t, historyPath) != quotaTokenCanary {
				t.Fatal("saved quota changed quota storage")
			}
			if _, err := os.Stat(app.Paths.StateFile()); !os.IsNotExist(err) {
				t.Fatalf("saved quota changed selection state: %v", err)
			}
		})
	}
}

// TestQuotaSavedAccountExhausted checks the one-account report against the
// required windows of the tool-wide list.
func TestQuotaSavedAccountExhausted(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	capturedAt, reset := now.Add(-time.Hour), now.Add(time.Hour)
	five := func(used float64, at time.Time) usagelimit.Window {
		return usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: used, ResetsAt: at}
	}
	seven := func(used float64, at time.Time) usagelimit.Window {
		return usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: at}
	}
	for _, tc := range []struct {
		name     string
		tool     string
		received time.Time
		windows  []usagelimit.Window
		want     constants.QuotaSavedStatus
		// fiveHourElapsed is the watch cache's codex_five_hour_elapsed mark.
		fiveHourElapsed bool
	}{
		{"claude five-hour at zero", constants.ToolClaude, now.Add(-time.Minute), []usagelimit.Window{five(100, reset), seven(10, reset)}, constants.QuotaSavedExhausted, false},
		{"claude unknown reset at zero", constants.ToolClaude, now.Add(-time.Minute), []usagelimit.Window{five(100, time.Time{}), seven(10, reset)}, constants.QuotaSavedExhausted, false},
		{"claude weekly missing", constants.ToolClaude, now.Add(-time.Minute), []usagelimit.Window{five(100, reset)}, constants.QuotaSavedAvailable, false},
		{"claude stale at zero", constants.ToolClaude, now.Add(-usageReadingTTL), []usagelimit.Window{five(100, reset), seven(10, reset)}, constants.QuotaSavedStale, false},
		{"codex weekly only at zero", constants.ToolCodex, now.Add(-time.Minute), []usagelimit.Window{seven(100, reset)}, constants.QuotaSavedExhausted, false},
		{"codex elapsed five-hour still required", constants.ToolCodex, now.Add(-time.Minute), []usagelimit.Window{five(10, now.Add(-time.Second)), seven(100, reset)}, constants.QuotaSavedAvailable, false},
		{"codex with headroom", constants.ToolCodex, now.Add(-time.Minute), []usagelimit.Window{five(10, reset), seven(90, reset)}, constants.QuotaSavedAvailable, false},
		{"codex marked elapsed five-hour still required", constants.ToolCodex, now.Add(-time.Minute), []usagelimit.Window{seven(100, reset)}, constants.QuotaSavedAvailable, true},
	} {
		report := quotaSavedAccountReport{Tool: constants.QuotaTool(tc.tool), Account: "main", Status: constants.QuotaSavedUnavailable, EvaluatedAt: now}
		cached := usageEntry{
			Tool: tc.tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
			ObservedAt: tc.received.Add(-time.Second), ResponseAt: tc.received, SnapshotAt: tc.received, Windows: tc.windows,
			ClaudeCaptureVerified: tc.tool == constants.ToolClaude, CodexFiveHourElapsed: tc.fiveHourElapsed,
		}
		report.applySavedQuota(capturedAt, cached, managedCodexReceipt{})
		if report.Status != tc.want {
			t.Errorf("%s: status=%s windows=%+v", tc.name, report.Status, report.Windows)
		}
	}
}

func TestQuotaSavedAccountWindowDecoding(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		want    int
		invalid bool
	}{
		{name: "no windows", input: `[]`},
		{name: "explicit zero", input: `[{"id":"five_hour","minutes":300,"used_percent":0}]`, want: 1},
		{name: "missing percent", input: `[{"id":"five_hour","minutes":300}]`, invalid: true},
		{name: "null percent", input: `[{"id":"five_hour","minutes":300,"used_percent":null}]`, invalid: true},
		{name: "out of range", input: `[{"id":"five_hour","minutes":300,"used_percent":101}]`, invalid: true},
		{name: "inconsistent duration", input: `[{"id":"five_hour","minutes":10,"used_percent":20}]`, invalid: true},
		{name: "invalid reset", input: `[{"id":"five_hour","minutes":300,"used_percent":20,"resets_at":"today"}]`, invalid: true},
		{name: "duplicate window", input: `[{"id":"five_hour","minutes":300,"used_percent":20},{"id":"five_hour","minutes":300,"used_percent":21}]`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var windows savedQuotaWindows
			err := windows.UnmarshalJSON([]byte(tc.input))
			if (err != nil) != tc.invalid || len(windows) != tc.want {
				t.Fatalf("decoded %+v, error %v", windows, err)
			}
		})
	}
}

func TestQuotaSavedAccountReceiptValidation(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	capturedAt := now.Add(-time.Hour)
	observedAt := now.Add(-time.Minute - time.Second)
	responseAt := now.Add(-time.Minute)
	appServerAt := now.Add(-2 * time.Minute)
	if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, "main"), account.Account{
		Tool: constants.ToolCodex, Name: "main", CapturedAt: capturedAt,
	}); err != nil {
		t.Fatal(err)
	}
	watch := func(snapshot time.Time, windows string) string {
		var snapshotField string
		if !snapshot.IsZero() {
			snapshotField = fmt.Sprintf(`,"snapshot_at":%q`, snapshot.Format(time.RFC3339))
		}
		return fmt.Sprintf(`{"schema_version":1,"entries":[{"tool":"codex","account":"main","origin":"remote","captured_at":%q,"observed_at":%q,"response_at":%q%s,"windows":%s}]}`,
			capturedAt.Format(time.RFC3339), observedAt.Format(time.RFC3339), responseAt.Format(time.RFC3339), snapshotField, windows)
	}
	managed := func(name, windows string) string {
		return fmt.Sprintf(`{"schema_version":1,"accounts":{%q:{"captured_at":%q,"received_at":%q,"windows":%s}}}`,
			name, capturedAt.Format(time.RFC3339), appServerAt.Format(time.RFC3339), windows)
	}
	const (
		noSavedUsage  = `{"schema_version":1,"entries":[]}`
		noManaged     = `{"schema_version":1,"accounts":{}}`
		invalidWindow = `[{"id":"five_hour","minutes":300,"used_percent":null}]`
		fiveHour      = `{"id":"five_hour","minutes":300,"used_percent":0}`
		sevenDay      = `{"id":"seven_day","minutes":10080,"used_percent":0}`
		otherWindow   = `{"id":"window_30","minutes":30,"used_percent":0}`
		oneWindow     = "[" + fiveHour + "]"
		twoWindows    = "[" + fiveHour + "," + sevenDay + "]"
		elapsedHour   = `{"id":"five_hour","minutes":300,"used_percent":50,"resets_at":"2000-01-01T00:00:00Z"}`
		elapsedWindow = "[" + elapsedHour + "]"
		mixedWindows  = "[" + elapsedHour + "," + sevenDay + "]"
		threeWindows  = "[" + fiveHour + "," + sevenDay + "," + otherWindow + "]"
	)
	previous := func(raw string) string {
		return strings.Replace(raw, capturedAt.Format(time.RFC3339), capturedAt.Add(-time.Hour).Format(time.RFC3339), 1)
	}
	otherTool := func(raw string) string {
		return strings.Replace(raw, `"tool":"codex"`, `"tool":"claude","claude_capture_verified":true`, 1)
	}
	permission := fmt.Sprintf(`{"schema_version":1,"accounts":{"main":{"captured_at":%q,"ordinary_usage":{"allowed":false,"observed_at":%q}}}}`,
		capturedAt.Format(time.RFC3339), appServerAt.Format(time.RFC3339))
	for _, tc := range []struct {
		name     string
		listing  string
		managed  string
		status   constants.QuotaSavedStatus
		windows  int
		received time.Time
	}{
		{"watch explicit zero at evaluation boundary", watch(now, oneWindow), noManaged, constants.QuotaSavedAvailable, 1, responseAt},
		{"watch invalid percentage", watch(now, invalidWindow), noManaged, "", 0, time.Time{}},
		{"watch missing snapshot", watch(time.Time{}, oneWindow), noManaged, constants.QuotaSavedUnknown, 0, time.Time{}},
		{"watch snapshot before response", watch(responseAt.Add(-time.Second), oneWindow), noManaged, constants.QuotaSavedUnknown, 0, time.Time{}},
		{"watch snapshot after evaluation", watch(now.Add(time.Second), oneWindow), noManaged, constants.QuotaSavedUnknown, 0, time.Time{}},
		{"managed fallback for future watch snapshot", watch(now.Add(time.Second), oneWindow), managed("main", twoWindows), constants.QuotaSavedAvailable, 2, appServerAt},
		{"managed invalid percentage", noSavedUsage, managed("main", invalidWindow), "", 0, time.Time{}},
		{"managed too many windows", noSavedUsage, managed("main", threeWindows), "", 0, time.Time{}},
		{"managed ignores other account's window count", noSavedUsage, managed("side", threeWindows), constants.QuotaSavedUnavailable, 0, time.Time{}},
		{"managed permission-only receipt", noSavedUsage, permission, constants.QuotaSavedUnavailable, 0, time.Time{}},
		{"managed receipt of a previous capture", noSavedUsage, previous(managed("main", oneWindow)), constants.QuotaSavedUnknown, 0, time.Time{}},
		{"elapsed managed receipt of a previous capture", noSavedUsage, previous(managed("main", elapsedWindow)), constants.QuotaSavedUnknown, 0, time.Time{}},
		{"elapsed watch of a previous capture", previous(watch(now, elapsedWindow)), noManaged, constants.QuotaSavedUnknown, 0, time.Time{}},
		{"elapsed watch beside an unconfirmed receipt", watch(now, elapsedWindow), previous(managed("main", elapsedWindow)), constants.QuotaSavedUnknown, 0, time.Time{}},
		{"same account name under another tool", otherTool(watch(now, oneWindow)), noManaged, constants.QuotaSavedUnavailable, 0, time.Time{}},
		{"elapsed watch", watch(now, elapsedWindow), noManaged, constants.QuotaSavedUnavailable, 0, time.Time{}},
		{"one elapsed watch window", watch(now, mixedWindows), noManaged, constants.QuotaSavedAvailable, 1, responseAt},
		{"newer watch beside a managed receipt", watch(now, oneWindow), managed("main", twoWindows), constants.QuotaSavedAvailable, 1, responseAt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, app.Paths.UsageCacheFile(), tc.listing)
			writeFile(t, app.Paths.ManagedCodexUsageFile(), tc.managed)
			code, out := captureStdout(t, func() int {
				return cmdQuota(t.Context(), []string{"list", "--account", "codex/main", "--json"}, func(string) *App { return app })
			})
			if tc.status == "" {
				mustExit(t, constants.ExitError, code, out)
				report := decodeReport[errorReport](t, out, "error_report")
				if report.Message != "cannot read saved quota" {
					t.Fatalf("invalid saved source: %s", out)
				}
				return
			}
			mustExit(t, constants.ExitOK, code, out)
			report := decodeReport[quotaSavedAccountReport](t, out, "quota_saved_account_report")
			if report.Status != tc.status || len(report.Windows) != tc.windows || !report.ReceivedAt.Equal(tc.received) ||
				(tc.received.Equal(responseAt) && !report.ObservedAt.Equal(observedAt)) ||
				(!tc.received.Equal(responseAt) && !report.ObservedAt.IsZero()) {
				t.Fatalf("receipt scope: %s", out)
			}
			for _, window := range report.Windows {
				if window.RemainingPercent != 100 {
					t.Fatalf("valid zero percentage: %s", out)
				}
			}
		})
	}
}

// The tool-wide list and the one-account report must offer the same remaining
// quota from the same saved receipts.
func TestQuotaSavedAccountMatchesToolList(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	capturedAt := now.Add(-30 * 24 * time.Hour)
	if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, "main"), account.Account{
		Tool: constants.ToolCodex, Name: "main", CapturedAt: capturedAt,
	}); err != nil {
		t.Fatal(err)
	}
	window := func(minutes int, used float64, reset time.Duration) usagelimit.Window {
		return usagelimit.Window{ID: usagelimit.IDForMinutes(minutes), Minutes: minutes, UsedPercent: used, ResetsAt: now.Add(reset)}
	}
	type reading struct {
		age     time.Duration
		windows []usagelimit.Window
	}
	const day = 24 * time.Hour
	fiveHour, sevenDay := window(300, 10, time.Hour), window(10080, 20, day)
	elapsed, month := window(300, 30, -time.Minute), window(43200, 40, day)
	for _, tc := range []struct {
		name    string
		watch   reading
		managed reading
		status  constants.QuotaSavedStatus
		want    map[string]float64
	}{
		{"newer watch", reading{7 * time.Minute, []usagelimit.Window{fiveHour}}, reading{8 * time.Minute, []usagelimit.Window{sevenDay}}, constants.QuotaSavedAvailable, map[string]float64{"five_hour": 90}},
		{"newer App Server receipt", reading{8 * time.Minute, []usagelimit.Window{fiveHour}}, reading{7 * time.Minute, []usagelimit.Window{sevenDay}}, constants.QuotaSavedAvailable, map[string]float64{"seven_day": 80}},
		{"same receipt time", reading{7 * time.Minute, []usagelimit.Window{fiveHour}}, reading{7 * time.Minute, []usagelimit.Window{sevenDay}}, constants.QuotaSavedAvailable, map[string]float64{"five_hour": 90}},
		{"newer App Server receipt elapsed", reading{8 * time.Minute, []usagelimit.Window{sevenDay}}, reading{7 * time.Minute, []usagelimit.Window{elapsed}}, constants.QuotaSavedAvailable, map[string]float64{"seven_day": 80}},
		{"newer watch elapsed", reading{7 * time.Minute, []usagelimit.Window{elapsed}}, reading{8 * time.Minute, []usagelimit.Window{sevenDay}}, constants.QuotaSavedAvailable, map[string]float64{"seven_day": 80}},
		{"newer App Server receipt partly elapsed", reading{8 * time.Minute, []usagelimit.Window{fiveHour}}, reading{7 * time.Minute, []usagelimit.Window{elapsed, sevenDay}}, constants.QuotaSavedAvailable, map[string]float64{"seven_day": 80}},
		{"both elapsed", reading{8 * time.Minute, []usagelimit.Window{elapsed}}, reading{7 * time.Minute, []usagelimit.Window{elapsed}}, constants.QuotaSavedUnavailable, map[string]float64{}},
		{"App Server receipt within seven days", reading{}, reading{7*day - time.Second, []usagelimit.Window{month}}, constants.QuotaSavedStale, map[string]float64{"window_43200": 60}},
		{"App Server receipt seven days old", reading{}, reading{7 * day, []usagelimit.Window{month}}, constants.QuotaSavedUnavailable, map[string]float64{}},
		{"App Server receipt seven days old beside an older watch", reading{8 * day, []usagelimit.Window{month}}, reading{7 * day, []usagelimit.Window{sevenDay}}, constants.QuotaSavedStale, map[string]float64{"window_43200": 60}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{}}
			if r := tc.watch; len(r.windows) > 0 {
				at := now.Add(-r.age)
				cache.Entries = append(cache.Entries, usageEntry{
					Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
					ObservedAt: at.Add(-time.Second), ResponseAt: at, SnapshotAt: at, Windows: r.windows,
				})
			}
			writeFile(t, app.Paths.UsageCacheFile(), savedQuotaTestJSON(t, cache))
			writeFile(t, app.Paths.ManagedCodexUsageFile(), savedQuotaTestJSON(t, managedCodexUsageFile{
				SchemaVersion: constants.SchemaVersion,
				Accounts: map[string]managedCodexReceipt{"main": {
					CapturedAt: capturedAt, ReceivedAt: now.Add(-tc.managed.age), Windows: tc.managed.windows,
				}},
			}))
			list := func(args ...string) string {
				code, out := captureStdout(t, func() int {
					return cmdQuota(t.Context(), append([]string{"list", "--json"}, args...), func(string) *App { return app })
				})
				mustExit(t, constants.ExitOK, code, out)
				return out
			}
			remaining := func(windows []quotaAccountWindow) map[string]float64 {
				got := make(map[string]float64, len(windows))
				for _, w := range windows {
					got[w.ID] = w.RemainingPercent
				}
				return got
			}
			saved := decodeReport[quotaSavedAccountReport](t, list("--account", "codex/main"), "quota_saved_account_report")
			all := decodeReport[quotaAccountList](t, list("--tool", "codex"), "quota_list_report")
			if len(all.Accounts) != 1 {
				t.Fatalf("tool list accounts: %+v", all.Accounts)
			}
			if got := remaining(saved.Windows); saved.Status != tc.status || !maps.Equal(got, tc.want) {
				t.Errorf("--account: %s %v, want %s %v", saved.Status, got, tc.status, tc.want)
			}
			if got := remaining(all.Accounts[0].Windows); string(all.Accounts[0].Status) != string(tc.status) || !maps.Equal(got, tc.want) {
				t.Errorf("--tool: %s %v, want %s %v", all.Accounts[0].Status, got, tc.status, tc.want)
			}
		})
	}
}

func TestQuotaSavedAccountReadsLargeAggregate(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	target := usageEntry{
		Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
		CapturedAt: now.Add(-time.Hour), ObservedAt: now.Add(-time.Minute - time.Second),
		ResponseAt: now.Add(-time.Minute), SnapshotAt: now, ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 40, ResetsAt: now.Add(time.Hour)}},
	}
	if err := account.Save(app.Paths.AccountDir(target.Tool, target.Account), account.Account{
		Tool: target.Tool, Name: target.Account, CapturedAt: target.CapturedAt,
	}); err != nil {
		t.Fatal(err)
	}
	var cache usageCache
	for i := range 2400 {
		other := target
		other.Account = fmt.Sprintf("alt%04d", i)
		cache.Entries = append(cache.Entries, other)
	}
	cache.Entries = append(cache.Entries, target)
	saveUsageCache(app.Paths.UsageCacheFile(), cache)
	if size := len(readFile(t, app.Paths.UsageCacheFile())); size <= quotaSourceFileLimit {
		t.Fatalf("fixture is below the guarded reader's default size limit: %d bytes", size)
	}
	code, out := captureStdout(t, func() int {
		return cmdQuota(t.Context(), []string{"list", "--account", "claude/main", "--json"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[quotaSavedAccountReport](t, out, "quota_saved_account_report")
	if report.Account != "main" || report.Status != constants.QuotaSavedAvailable ||
		len(report.Windows) != 1 || report.Windows[0].RemainingPercent != 60 {
		t.Fatalf("large cache reading: %s", out)
	}
}

// stepContext runs step at each cancellation check. The guarded reader makes
// one check per parent directory, once to open a file and once more after
// reading it, so a step can act at a fixed point of the read.
type stepContext struct {
	context.Context
	calls int
	step  func(call int)
}

func (c *stepContext) Err() error {
	c.calls++
	if c.step != nil {
		c.step(c.calls)
	}
	return c.Context.Err()
}

func TestQuotaSavedAccountConcurrentChange(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	capturedAt := now.Add(-time.Hour)
	dir := app.Paths.AccountDir(constants.ToolClaude, "main")
	register := func(at time.Time) {
		if err := account.Save(dir, account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	entry := usageEntry{
		Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
		ObservedAt: now.Add(-time.Minute), ResponseAt: now.Add(-time.Minute), SnapshotAt: now, ClaudeCaptureVerified: true,
	}
	path := app.Paths.UsageCacheFile()
	save := func(used float64) {
		entry.Windows = []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: used}}
		saveUsageCache(path, usageCache{Entries: []usageEntry{entry}})
	}
	save(40)
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	checks := strings.Count(parent, "/")
	afterRead := func(change func()) func(int) {
		return func(call int) {
			if call == checks+1 {
				change()
			}
		}
	}
	for _, tc := range []struct {
		name      string
		step      func(call int)
		reads     int
		status    constants.QuotaSavedStatus
		remaining []float64
	}{
		{"unchanged", nil, 1, constants.QuotaSavedAvailable, []float64{60}},
		{"replaced once", afterRead(func() { save(70) }), 2, constants.QuotaSavedAvailable, []float64{30}},
		{"replaced without the account", afterRead(func() { saveUsageCache(path, usageCache{Entries: []usageEntry{}}) }), 2, constants.QuotaSavedUnavailable, nil},
		{"replaced during both reads", func(call int) { save(float64(call)) }, 2, "", nil},
		{"malformed", func(call int) {
			if call == 1 {
				writeFile(t, path, "{")
			}
		}, 1, "", nil},
		{"registered again", afterRead(func() { register(now) }), 1, constants.QuotaSavedUnknown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			register(capturedAt)
			save(40)
			ctx := &stepContext{Context: t.Context(), step: tc.step}
			report, err := app.savedAccountQuota(ctx, constants.ToolClaude, "main")
			if reads := ctx.calls / (2 * checks); reads != tc.reads {
				t.Errorf("file reads = %d, want %d", reads, tc.reads)
			}
			if tc.status == "" {
				if err == nil || err.Error() != "cannot read saved quota" {
					t.Fatalf("report %+v, error %v", report, err)
				}
				return
			}
			var remaining []float64
			for _, w := range report.Windows {
				remaining = append(remaining, w.RemainingPercent)
			}
			if err != nil || report.Status != tc.status || !slices.Equal(remaining, tc.remaining) {
				t.Fatalf("report %+v, error %v", report, err)
			}
		})
	}
}

// A case-insensitive file system opens another spelling's directory.
func TestQuotaSavedAccountRequiresExactName(t *testing.T) {
	app := testApp(t, nil)
	if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, "main"), account.Account{
		Tool: constants.ToolCodex, Name: "main", CapturedAt: app.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return cmdQuota(t.Context(), []string{"list", "--account", "codex/MAIN", "--json"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitNotFound, code, out)
}

func TestQuotaSavedAccountFlags(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--account", "codex/main", "--tool", "codex", "--json"},
		{"list", "--account", "claude/main", "--tool=", "--json"},
		{"list", "--account", "codex/main"},
		{"list", "--account", "codex/../main", "--json"},
		{"pick", "--account", "claude/main", "--json"},
	} {
		code := cmdQuota(t.Context(), args, func(string) *App {
			t.Fatalf("invalid arguments reached the application: %v", args)
			return nil
		})
		mustExit(t, constants.ExitUsage, code, "")
	}
}

func savedQuotaTestJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := patch.EncodeJSON(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
