package cmd

import (
	"context"
	"fmt"
	"net/http"
	"os"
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
	}{
		{name: "codex saved-login watch at limit", tool: "codex", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedAvailable},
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
			observedAt := tc.receipt.Add(-time.Second)
			if tc.receipt.IsZero() {
				observedAt = now.Add(-time.Minute - time.Second)
			}
			entry := usageEntry{
				Tool: tc.tool, Account: "main", Origin: tc.origin, SourcePath: quotaIdentityCanary, CapturedAt: tc.capture,
				ObservedAt: observedAt, ResponseAt: tc.receipt, SnapshotAt: tc.receipt, Windows: windows,
				ClaudeCaptureVerified: tc.tool == constants.ToolClaude,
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

func TestQuotaSavedAccountValidatesWindows(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	capturedAt := now.Add(-time.Hour)
	if err := account.Save(app.Paths.AccountDir(constants.ToolCodex, "main"), account.Account{
		Tool: constants.ToolCodex, Name: "main", CapturedAt: capturedAt,
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		windows string
		valid   bool
	}{
		{"explicit zero", `[{"id":"five_hour","minutes":300,"used_percent":0}]`, true},
		{"missing percent", `[{"id":"five_hour","minutes":300}]`, false},
		{"null percent", `[{"id":"five_hour","minutes":300,"used_percent":null}]`, false},
		{"out of range", `[{"id":"five_hour","minutes":300,"used_percent":101}]`, false},
		{"inconsistent duration", `[{"id":"five_hour","minutes":10,"used_percent":20}]`, false},
		{"invalid reset", `[{"id":"five_hour","minutes":300,"used_percent":20,"resets_at":"today"}]`, false},
		{"duplicate window", `[{"id":"five_hour","minutes":300,"used_percent":20},{"id":"five_hour","minutes":300,"used_percent":21}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := capturedAt.Format(time.RFC3339)
			started := now.Add(-time.Minute - time.Second).Format(time.RFC3339)
			received := now.Add(-time.Minute).Format(time.RFC3339)
			sources := []struct {
				name    string
				listing string
				managed string
			}{
				{"watch", fmt.Sprintf(`{"schema_version":1,"entries":[{"tool":"codex","account":"main","origin":"remote","captured_at":%q,"observed_at":%q,"response_at":%q,"windows":%s}]}`,
					capture, started, received, tc.windows), `{"schema_version":1,"accounts":{}}`},
				{"app server", `{"schema_version":1,"entries":[]}`, fmt.Sprintf(`{"schema_version":1,"accounts":{"main":{"captured_at":%q,"received_at":%q,"windows":%s}}}`,
					capture, received, tc.windows)},
			}
			for _, source := range sources {
				t.Run(source.name, func(t *testing.T) {
					writeFile(t, app.Paths.UsageCacheFile(), source.listing)
					writeFile(t, app.Paths.ManagedCodexUsageFile(), source.managed)
					code, out := captureStdout(t, func() int {
						return cmdQuota(t.Context(), []string{"list", "--account", "codex/main", "--json"}, func(string) *App { return app })
					})
					if tc.valid {
						mustExit(t, constants.ExitOK, code, out)
						report := decodeReport[quotaSavedAccountReport](t, out, "quota_saved_account_report")
						if report.Status != constants.QuotaSavedAvailable || len(report.Windows) != 1 || report.Windows[0].RemainingPercent != 100 {
							t.Fatalf("valid zero percentage: %s", out)
						}
					} else {
						mustExit(t, constants.ExitError, code, out)
						report := decodeReport[errorReport](t, out, "error_report")
						if report.Message != "cannot read saved quota" {
							t.Fatalf("invalid saved window: %s", out)
						}
					}
				})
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
