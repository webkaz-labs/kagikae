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
		{name: "codex main at limit", tool: "codex", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedAvailable},
		{name: "claude main stale", tool: "claude", origin: "remote", receipt: now.Add(-10 * time.Minute), capture: capturedAt, want: constants.QuotaSavedStale},
		{name: "codex managed receipt", tool: "codex", origin: "local", receipt: now.Add(-time.Minute), capture: capturedAt, managed: true, want: constants.QuotaSavedAvailable},
		{name: "claude shared source ambiguous", tool: "claude", origin: "local", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedUnknown},
		{name: "codex previously captured account", tool: "codex", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt.Add(-time.Hour), want: constants.QuotaSavedUnknown},
		{name: "claude empty response", tool: "claude", origin: "remote", receipt: now.Add(-time.Minute), capture: capturedAt, want: constants.QuotaSavedUnavailable},
		{name: "codex missing receipt", tool: "codex", origin: "remote", capture: capturedAt, want: constants.QuotaSavedUnavailable},
		{name: "claude read failure", tool: "claude", receipt: now.Add(-time.Minute), corrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var windows []usagelimit.Window
			if tc.want != constants.QuotaSavedUnavailable {
				windows = []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 100, ResetsAt: reset}}
			}
			entry := usageEntry{
				Tool: tc.tool, Account: "main", Origin: tc.origin, SourcePath: quotaIdentityCanary, CapturedAt: tc.capture,
				ObservedAt: tc.receipt.Add(-time.Second), ResponseAt: tc.receipt, SnapshotAt: tc.receipt, Windows: windows,
				ClaudeCaptureVerified: tc.tool == constants.ToolClaude,
			}
			// A well-formed value with an irrelevant account's wrong window type
			// would break a full quota-cache decode.
			scoped := strings.Replace(savedQuotaTestJSON(t, entry), "{", `{"claude_previous_period":"`+quotaIdentityCanary+`",`, 1)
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
