package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaAccountViewThroughRoot(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	now := time.Now().UTC().Truncate(time.Second)
	app.Now = func() time.Time { return now.Add(-2 * time.Minute) }
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")

	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	quotaTestAccount(t, app, constants.ToolClaude, "side", "")
	accessExpiry := now.Add(time.Hour)
	refreshExpiry := now.Add(72 * time.Hour)
	wantReloginBy := refreshExpiry.Format(time.RFC3339)
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name    string
		payload string
	}{
		{"main", fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d,"refreshToken":%q}}`,
			quotaTokenCanary, accessExpiry.UnixMilli(), quotaTokenCanary)},
		{"side", fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d,"refreshToken":%q,"refreshTokenExpiresAt":%d}}`,
			quotaTokenCanary, accessExpiry.UnixMilli(), quotaTokenCanary, refreshExpiry.UnixMilli())},
	} {
		if err := be.Set(t.Context(), account.SecretRef(constants.ToolClaude, fixture.name, "auth"), []byte(fixture.payload)); err != nil {
			t.Fatal(err)
		}
	}
	remoteAt := now.Add(-time.Minute)
	reset := now.Add(time.Hour)
	windows := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, UsedPercent: 37.5, ResetsAt: reset, Minutes: 300},
		{ID: constants.UsageWindowSevenDay, UsedPercent: 4, ResetsAt: reset, Minutes: 10080},
	}
	cachePath := app.Paths.UsageCacheFile()
	saveUsageCache(cachePath, usageCache{Entries: []usageEntry{
		{Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote, ObservedAt: remoteAt, Windows: windows},
	}})
	before := readFile(t, cachePath)
	writeFile(t, app.quotaHistoryFile(), quotaTokenCanary)
	l, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Release)
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("quota account projection made a provider request")
		return nil, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"list", []string{"list", "--tool", "claude", "--json"}},
		{"pick", []string{"--tool=claude", "pick", "--json"}},
		{"empty tool", []string{"list", "--tool", "codex", "--json"}},
		{"no recommendation", []string{"pick", "--tool", "codex", "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := captureStdout(t, func() int { return Root(append([]string{"quota"}, tc.args...)) })
			mustExit(t, constants.ExitOK, code, out)
			for _, canary := range []string{quotaIdentityCanary, quotaTokenCanary, app.Env.Home, "secret_ref", "source_path"} {
				if strings.Contains(out, canary) {
					t.Fatalf("quota report leaked %q", canary)
				}
			}
			switch tc.name {
			case "list":
				var report quotaAccountList
				if err := json.Unmarshal([]byte(out), &report); err != nil {
					t.Fatal(err)
				}
				if report.SchemaVersion != constants.SchemaVersion || report.Tool != constants.ToolClaude || len(report.Accounts) != 2 {
					t.Fatalf("invalid list: %s", out)
				}
				main, side := report.Accounts[0], report.Accounts[1]
				if main.Account != "main" || main.Status != constants.QuotaUnavailable || main.Source != constants.QuotaUnknown || main.Windows == nil || len(main.Windows) != 0 {
					t.Fatalf("missing quota was misrepresented: %s", out)
				}
				if side.Account != "side" || side.Status != constants.QuotaAvailable || side.Source != constants.UsageOriginRemote ||
					side.Delivery != constants.UsageDeliveryCacheReplay || !side.ObservedAt.Equal(remoteAt) || !side.RecordedAt.IsZero() ||
					len(side.Windows) != 2 || side.Windows[0].UsedPercent != 37.5 || side.Windows[0].RemainingPercent != 62.5 || !side.Windows[0].ResetsAt.Equal(reset) {
					t.Fatalf("remote cache evidence was misrepresented: %s", out)
				}
				if side.Credential != constants.CredentialExpiring || side.ReloginBy != wantReloginBy {
					t.Fatalf("saved credential deadline was misrepresented: %s", out)
				}
				if main.Credential != constants.QuotaUnknown || main.ReloginBy != "" || strings.Count(out, `"relogin_by"`) != 1 {
					t.Fatalf("unknown saved deadline was misrepresented: %s", out)
				}
			case "pick":
				var report quotaAccountPick
				if err := json.Unmarshal([]byte(out), &report); err != nil {
					t.Fatal(err)
				}
				if report.Status != constants.QuotaPickSelected || report.Selected == nil || report.Selected.Account != "side" ||
					report.Selected.ReloginBy != wantReloginBy || report.MinRemainingPercent == nil || *report.MinRemainingPercent != 62.5 {
					t.Fatalf("invalid recommendation: %s", out)
				}
			case "empty tool":
				if !strings.Contains(out, `"accounts": []`) {
					t.Fatalf("empty inventory: %s", out)
				}
			case "no recommendation":
				if !strings.Contains(out, `"status": "no_eligible_account"`) || !strings.Contains(out, `"selected": null`) ||
					strings.Contains(out, "min_remaining_percent") {
					t.Fatalf("empty recommendation: %s", out)
				}
			}
		})
	}
	if readFile(t, cachePath) != before || readFile(t, app.quotaHistoryFile()) != quotaTokenCanary {
		t.Fatal("view changed quota storage")
	}
	if _, err := os.Stat(app.Paths.StateFile()); !os.IsNotExist(err) {
		t.Fatalf("view changed selection state: %v", err)
	}
}

func TestQuotaAccountViewRequiresToolAndJSON(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--json"},
		{"list", "--tool", "claude"},
		{"pick", "--tool", "../claude", "--json"},
		{"pick", "--tool", "--json"},
		{"claude", "--tool", "claude", "--json"},
		{"list", "--tool", "codex", "--local-only", "--json"},
	} {
		code, output := captureStdout(t, func() int { return CmdQuota(t.Context(), args) })
		mustExit(t, constants.ExitUsage, code, output)
	}
}

func TestQuotaAccountViewUsesAttributedStatuslineRecordTime(t *testing.T) {
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	quotaTestAccount(t, app, constants.ToolClaude, "side", "")
	dir := app.Paths.AccountDir(constants.ToolClaude, "main")
	captured, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	captured.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
	if err := account.Save(dir, captured); err != nil {
		t.Fatal(err)
	}
	recorded := app.Now().Add(time.Minute)
	app.Now = func() time.Time { return recorded.Add(time.Minute) }
	reset := app.Now().Add(time.Hour).Unix()
	input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":22,"resets_at":%d},"seven_day":{"used_percentage":55,"resets_at":%d}}}`, reset, reset)
	if _, err := formatClaudeStatusline(input, app.Now(), func() (string, string) {
		return dir, captured.ClaudeIdentityDigest
	}); err != nil {
		t.Fatal(err)
	}
	record := claudeadapter.Claude{}.UsageRecordPath(dir)
	if err := os.Chtimes(record, recorded, recorded); err != nil {
		t.Fatal(err)
	}
	// An unowned shared record carries higher apparent headroom but has no
	// place in either candidate's windows.
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "usage-exact.json"),
		fmt.Sprintf(`{"fiveHour":{"usedPercent":0,"resetsAt":%d},"sevenDay":{"usedPercent":0,"resetsAt":%d}}`, reset, reset))
	report, err := app.listQuotaAccounts(t.Context(), constants.ToolClaude)
	if err != nil || len(report.Accounts) != 2 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	main, side := report.Accounts[0], report.Accounts[1]
	if main.Source != constants.QuotaSourceClaudeStatusline || main.Status != constants.QuotaAvailable ||
		!main.RecordedAt.Equal(recorded) || !main.FileUpdatedAt.Equal(recorded) || !main.ObservedAt.IsZero() ||
		side.Status != constants.QuotaUnavailable {
		t.Fatalf("incorrect statusline attribution: %+v", report)
	}
	pick := report.pick()
	if pick.Selected == nil || pick.Selected.Account != "main" || *pick.MinRemainingPercent != 45 {
		t.Fatalf("incorrect statusline recommendation: %+v", pick)
	}
}

func TestQuotaAccountViewUsesCodexRolloutEventTime(t *testing.T) {
	app := testApp(t, nil)
	capturedAt := app.Now()
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	recordedAt := capturedAt.Add(time.Minute)
	fileUpdatedAt := recordedAt.Add(15 * time.Minute)
	app.Now = func() time.Time { return fileUpdatedAt.Add(time.Minute) }
	reset := app.Now().Add(time.Hour).Unix()
	rollout := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), "sessions", "rollout-time.jsonl")
	writeFile(t, rollout, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":21,"window_minutes":10080,"resets_at":%d}}}}`+"\n", recordedAt.Format(time.RFC3339Nano), reset, reset))
	if err := os.Chtimes(rollout, fileUpdatedAt, fileUpdatedAt); err != nil {
		t.Fatal(err)
	}
	report, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex)
	if err != nil || len(report.Accounts) != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	row := report.Accounts[0]
	if row.Source != constants.QuotaSourceCodexRollout || row.Status != constants.QuotaStale ||
		len(row.Windows) != 2 || row.Windows[0].RemainingPercent != 58 ||
		!row.RecordedAt.Equal(recordedAt) || !row.FileUpdatedAt.Equal(fileUpdatedAt) || !row.ObservedAt.IsZero() ||
		report.pick().Selected != nil {
		t.Fatalf("fresh file modification hid stale Codex evidence: %+v", report)
	}
}

func TestQuotaAccountViewPickPolicy(t *testing.T) {
	now := time.Date(2026, time.November, 26, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	report := quotaAccountList{}
	for _, tc := range []struct {
		name         string
		used5, used7 float64
		at, reset7   time.Time
		credential   string
		wantStatus   string
		wantHeadroom float64
	}{
		{"alt", 0, 90, now, reset, "", constants.QuotaAvailable, 10},
		{"side", 30, 20, now, reset, "", constants.QuotaAvailable, 70},
		{"main", 20, 30, now, reset, "", constants.QuotaAvailable, 70},
		{"stale", 0, 0, now.Add(-usageReadingTTL), reset, "", constants.QuotaStale, 0},
		{"blocked", 0, 0, now, reset, constants.CredentialStale, constants.QuotaBlocked, 0},
		{"unknown", 0, 0, time.Time{}, reset, "", constants.QuotaUnknown, 0},
		{"future", 0, 0, now.Add(time.Second), reset, "", constants.QuotaUnknown, 0},
		{"elapsed", 0, 0, now, now, "", constants.QuotaAvailable, 0},
		{"no-reset", 0, 0, now, time.Time{}, "", constants.QuotaAvailable, 0},
		{"exhausted", 100, 0, now, reset, "", constants.QuotaAvailable, 0},
	} {
		windows := []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: tc.used5, ResetsAt: reset},
			{ID: constants.UsageWindowSevenDay, UsedPercent: tc.used7, ResetsAt: tc.reset7},
		}
		view := usageView{ObservedAt: tc.at, Windows: windows, Delivery: constants.UsageDeliveryCacheReplay}
		acc := account.Account{Name: tc.name, CapturedAt: now.Add(-time.Hour)}
		row := newQuotaAccountView(acc, view, credentialState{State: tc.credential}, constants.UsageOriginRemote, now)
		if row.Status != tc.wantStatus || row.pickHeadroom() != tc.wantHeadroom {
			t.Errorf("%s: status=%s headroom=%g", tc.name, row.Status, row.pickHeadroom())
		}
		report.Accounts = append(report.Accounts, row)
	}
	pick := report.pick()
	if pick.Selected == nil || pick.Selected.Account != "main" || *pick.MinRemainingPercent != 70 {
		t.Fatalf("want lexicographically first account with best headroom: %+v", pick)
	}
}
