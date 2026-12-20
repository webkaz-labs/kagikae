package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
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
		{"pick explained", []string{"--explain", "pick", "--tool", "claude", "--json"}},
		{"empty explanation", []string{"pick", "--tool", "codex", "--json", "--explain"}},
		{"empty tool", []string{"list", "--tool", "codex", "--json"}},
		{"no recommendation", []string{"pick", "--tool", "codex", "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := captureStdout(t, func() int { return root(append([]string{"quota"}, tc.args...), testNewApp) })
			mustExit(t, constants.ExitOK, code, out)
			for _, canary := range []string{quotaIdentityCanary, quotaTokenCanary, app.Env.Home, "secret_ref", "source_path"} {
				if strings.Contains(out, canary) {
					t.Fatalf("quota report leaked %q", canary)
				}
			}
			switch tc.name {
			case "list":
				report := decodeReport[quotaAccountList](t, out, "quota_list_report")
				if report.SchemaVersion != constants.SchemaVersion || report.Tool != constants.ToolClaude || len(report.Accounts) != 2 {
					t.Fatalf("invalid list: %s", out)
				}
				main, side := report.Accounts[0], report.Accounts[1]
				if main.Account != "main" || main.Status != constants.QuotaStatusUnavailable || main.Source != constants.QuotaSourceUnknown || len(main.Windows) != 0 {
					t.Fatalf("missing quota was misrepresented: %s", out)
				}
				if side.Account != "side" || side.Status != constants.QuotaAvailable || side.Source != constants.UsageOriginRemote ||
					side.Delivery != constants.UsageDeliveryCacheReplay || !side.ObservedAt.Equal(remoteAt) || !side.RecordedAt.IsZero() ||
					len(side.Windows) != 2 || side.Windows[0].UsedPercent != 37.5 || side.Windows[0].RemainingPercent != 62.5 || !side.Windows[0].ResetsAt.Equal(reset) {
					t.Fatalf("remote cache evidence was misrepresented: %s", out)
				}
				if side.Credential != constants.QuotaCredential(constants.CredentialExpiring) || side.ReloginBy != wantReloginBy {
					t.Fatalf("saved credential deadline was misrepresented: %s", out)
				}
				if main.Credential != constants.QuotaCredentialUnknown || main.ReloginBy != "" || strings.Count(out, `"relogin_by"`) != 1 {
					t.Fatalf("unknown saved deadline was misrepresented: %s", out)
				}
			case "pick", "pick explained":
				report := decodeReport[quotaAccountPick](t, out, "quota_pick_report")
				if report.Status != constants.QuotaPickSelected || report.Selected == nil || report.Selected.Account != "side" ||
					report.Selected.ReloginBy != wantReloginBy || report.MinRemainingPercent == nil || *report.MinRemainingPercent != 62.5 {
					t.Fatalf("invalid recommendation: %s", out)
				}
				if tc.name == "pick" {
					if report.Explanations != nil {
						t.Fatalf("default report includes explanations: %s", out)
					}
					break
				}
				if len(report.Explanations) != 2 {
					t.Fatalf("invalid explanation: %s", out)
				}
				main, side := report.Explanations[0], report.Explanations[1]
				if main.Account != "main" || main.Reason != "unavailable" || main.MinRemainingPercent != 0 ||
					side.Account != "side" || side.Reason != "selected" || side.MinRemainingPercent != 62.5 ||
					!side.ObservedAt.Equal(remoteAt) || len(side.Windows) != 2 || !side.Windows[0].ResetsAt.Equal(reset) {
					t.Fatalf("invalid explanation: %s", out)
				}
			case "empty explanation":
				if report := decodeReport[quotaAccountPick](t, out, "quota_pick_report"); report.Explanations == nil || len(report.Explanations) != 0 {
					t.Fatalf("empty explanation: %s", out)
				}
			case "empty tool":
				if report := decodeReport[quotaAccountList](t, out, "quota_list_report"); len(report.Accounts) != 0 {
					t.Fatalf("empty inventory: %s", out)
				}
			case "no recommendation":
				report := decodeReport[quotaAccountPick](t, out, "quota_pick_report")
				if report.Status != constants.QuotaPickNoEligibleAccount || report.Selected != nil || report.MinRemainingPercent != nil {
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
		{"pick", "--tool", "claude", "--explain"},
		{"list", "--tool", "claude", "--json", "--explain"},
		{"claude", "--tool", "claude", "--json"},
		{"list", "--tool", "codex", "--local-only", "--json"},
	} {
		code, output := captureStdout(t, func() int { return cmdQuota(t.Context(), args, testNewApp) })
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
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), app.Now(), func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: captured.ClaudeIdentityDigest, Generation: captured.CapturedAt}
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
	report, err := app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(report.Accounts) != 2 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	main, side := report.Accounts[0], report.Accounts[1]
	if main.Source != constants.QuotaSourceClaudeStatusline || main.Status != constants.QuotaAvailable ||
		!main.RecordedAt.Equal(recorded) || !main.FileUpdatedAt.Equal(recorded) || !main.ObservedAt.IsZero() ||
		side.Status != constants.QuotaStatusUnavailable {
		t.Fatalf("incorrect statusline attribution: %+v", report)
	}
	pick := report.pick(false)
	if pick.Selected == nil || pick.Selected.Account != "main" || *pick.MinRemainingPercent != 45 {
		t.Fatalf("incorrect statusline recommendation: %+v", pick)
	}

	for _, tc := range []struct {
		name       string
		responseAt time.Time
		wantSource string
		wantWindow string
		wantCount  int
	}{
		{"newer statusline supplies five-hour evidence", recorded.Add(-time.Second), string(constants.QuotaSourceClaudeStatusline), constants.UsageWindowFiveHour, 2},
		{"later provider response supplies weekly evidence only", recorded.Add(time.Second), constants.UsageOriginRemote, constants.UsageWindowSevenDay, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := usageCache{Entries: []usageEntry{{
				Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
				ObservedAt: recorded.Add(-2 * time.Second), ResponseAt: tc.responseAt, SnapshotAt: tc.responseAt,
				CapturedAt: captured.CapturedAt, ClaudeCaptureVerified: true,
				Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 70, ResetsAt: time.Unix(reset, 0)}},
			}}}
			path := app.Paths.UsageCacheFile()
			saveUsageCache(path, cache)
			before := readFile(t, path)
			report, err := app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
			if err != nil || len(report.Accounts) != 2 {
				t.Fatalf("report=%+v err=%v", report, err)
			}
			row := report.Accounts[0]
			if row.Source != constants.QuotaAccountSource(tc.wantSource) || len(row.Windows) != tc.wantCount || row.Windows[0].ID != tc.wantWindow {
				t.Fatalf("wrong source or quota windows: %+v", row)
			}
			if after := readFile(t, path); after != before {
				t.Fatal("quota list overwrote the provider cache")
			}
		})
	}
}

func TestAccountQuotaJSONOmitsAnUnknownReset(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	const tool, name = constants.ToolClaude, "side"
	quotaTestAccount(t, app, tool, name, "")
	dir := app.Paths.AccountDir(tool, name)
	captured, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	captured.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	if err := account.Save(dir, captured); err != nil {
		t.Fatal(err)
	}
	at := app.Now().UTC()
	reset := at.Add(time.Hour).Truncate(time.Second)
	input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":0},"seven_day":{"used_percentage":55,"resets_at":%d}}}`, reset.Unix())
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: captured.ClaudeIdentityDigest, Generation: captured.CapturedAt}
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(claudeadapter.Claude{}.UsageRecordPath(dir), at, at); err != nil {
		t.Fatal(err)
	}
	ticks := make(chan time.Time)
	close(ticks)
	opts := commonOpts{Format: formatJSON}
	for _, tc := range []struct {
		name string
		run  func() int
	}{
		{"ls", func() int { return runLsRequest(t.Context(), app, opts, lsRequest{}) }},
		{"watch", func() int { return runLocalQuotaWatch(t.Context(), app, opts, ticks, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, output := captureStdout(t, tc.run)
			mustExit(t, constants.ExitOK, code, output)
			var report struct {
				Accounts []struct {
					Usage struct {
						Windows []struct {
							ID    string          `json:"id"`
							Used  *float64        `json:"used_percent"`
							Reset json.RawMessage `json:"resets_at"`
						} `json:"windows"`
					} `json:"usage"`
				} `json:"accounts"`
			}
			if err := json.Unmarshal([]byte(output), &report); err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Usage.Windows) != 2 {
				t.Fatalf("expected both usage windows, got %s (%v)", output, err)
			}
			short, long := report.Accounts[0].Usage.Windows[0], report.Accounts[0].Usage.Windows[1]
			if short.ID != constants.UsageWindowFiveHour || short.Used == nil || *short.Used != 0 || short.Reset != nil {
				t.Fatalf("zero usage with unknown reset was misrepresented: %s", output)
			}
			if long.ID != constants.UsageWindowSevenDay || long.Used == nil || *long.Used != 55 || string(long.Reset) != `"`+reset.Format(time.RFC3339)+`"` {
				t.Fatalf("known weekly window was misrepresented: %s", output)
			}
		})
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
	report, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex, false)
	if err != nil || len(report.Accounts) != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	row := report.Accounts[0]
	if row.Source != constants.QuotaSourceCodexRollout || row.Status != constants.QuotaStale ||
		len(row.Windows) != 2 || row.Windows[0].RemainingPercent != 58 ||
		!row.RecordedAt.Equal(recordedAt) || !row.FileUpdatedAt.Equal(fileUpdatedAt) || !row.ObservedAt.IsZero() ||
		report.pick(false).Selected != nil {
		t.Fatalf("fresh file modification hid stale Codex evidence: %+v", report)
	}
}

func TestQuotaAccountViewPickPolicy(t *testing.T) {
	now := time.Date(2026, time.November, 26, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	report := quotaAccountList{}
	cases := []struct {
		name               string
		used5, used7       float64
		at, reset5, reset7 time.Time
		credential         string
		minutes7           int
		wantStatus         string
		wantHeadroom       float64
		wantReason         string
	}{
		{"alt", 0, 90, now, reset, reset, "", 0, string(constants.QuotaAvailable), 10, "lower_headroom"},
		{"side", 30, 20, now, reset, reset, "", 0, string(constants.QuotaAvailable), 70, "account_name_tiebreak"},
		{"main", 20, 30, now, reset, reset, "", 0, string(constants.QuotaAvailable), 70, "selected"},
		{"stale", 0, 0, now.Add(-usageReadingTTL), reset, reset, "", 0, string(constants.QuotaStale), 0, "stale"},
		{"blocked", 0, 0, now, reset, reset, string(constants.CredentialStale), 0, string(constants.QuotaBlocked), 0, "blocked"},
		{"unknown", 0, 0, time.Time{}, reset, reset, "", 0, string(constants.QuotaStatusUnknown), 0, "unknown"},
		{"future", 0, 0, now.Add(time.Second), reset, reset, "", 0, string(constants.QuotaStatusUnknown), 0, "unknown"},
		{"elapsed", 0, 0, now, reset, now, "", 0, string(constants.QuotaAvailable), 0, "missing_required_window"},
		{"no-weekly-reset", 0, 10, now, reset, time.Time{}, "", 0, string(constants.QuotaAvailable), 0, "missing_reset"},
		{"no-short-reset", 10, 0, now, time.Time{}, reset, "", 0, string(constants.QuotaAvailable), 0, "missing_reset"},
		{"wrong-duration", 0, 0, now, reset, reset, "", 300, string(constants.QuotaAvailable), 0, "invalid_required_window"},
		{"exhausted", 100, 0, now, reset, reset, "", 0, string(constants.QuotaStatusExhausted), 0, "exhausted"},
		{"exhausted-unknown-reset", 100, 0, now, time.Time{}, reset, "", 0, string(constants.QuotaStatusExhausted), 0, "missing_reset"},
		{"exhausted-elapsed", 100, 0, now, now, reset, "", 0, string(constants.QuotaAvailable), 0, "missing_required_window"},
		{"exhausted-missing-weekly", 100, 0, now, reset, now, "", 0, string(constants.QuotaAvailable), 0, "missing_required_window"},
		{"exhausted-stale", 100, 0, now.Add(-usageReadingTTL), reset, reset, "", 0, string(constants.QuotaStale), 0, "stale"},
		{"exhausted-blocked", 100, 0, now, reset, reset, string(constants.CredentialStale), 0, string(constants.QuotaBlocked), 0, "blocked"},
	}
	for _, tc := range cases {
		windows := []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: tc.used5, ResetsAt: tc.reset5},
			{ID: constants.UsageWindowSevenDay, UsedPercent: tc.used7, ResetsAt: tc.reset7, Minutes: tc.minutes7},
		}
		view := usageView{ObservedAt: tc.at, Windows: windows, Delivery: constants.UsageDeliveryCacheReplay}
		acc := account.Account{Name: tc.name, CapturedAt: now.Add(-time.Hour)}
		view.cacheOrigin = constants.UsageOriginRemote
		row := newQuotaAccountView(acc, view, credentialState{State: constants.CredentialState(tc.credential)}, now)
		report.Accounts = append(report.Accounts, row)
	}
	pick := report.pick(true)
	if len(pick.Explanations) != len(cases) {
		t.Fatalf("want one explanation per row: %+v", pick)
	}
	for i, row := range pick.Explanations {
		tc := cases[i]
		if row.Account != tc.name || row.Status != constants.QuotaAccountStatus(tc.wantStatus) || row.MinRemainingPercent != tc.wantHeadroom || row.Reason != tc.wantReason {
			t.Errorf("%s: account=%s status=%s headroom=%g reason=%s", tc.name, row.Account, row.Status, row.MinRemainingPercent, row.Reason)
		}
		// A reading other than an App Server receipt states no credits or stop.
		wantStop := constants.QuotaStopKind("")
		if row.Status == constants.QuotaStatusExhausted {
			wantStop = constants.QuotaStopUnknown
		}
		if row.Credits != constants.QuotaCreditsUnknown || row.StopKind != wantStop {
			t.Errorf("%s: credits=%s stop=%q", tc.name, row.Credits, row.StopKind)
		}
	}
	if pick.Selected == nil || pick.Selected.Account != "main" || *pick.MinRemainingPercent != 70 {
		t.Fatalf("want lexicographically first account with best headroom: %+v", pick)
	}
}

// TestQuotaAccountViewCodexExhaustedRequiresReportedWindows checks that the
// exhausted status reads the same required windows as the pick.
func TestQuotaAccountViewCodexExhaustedRequiresReportedWindows(t *testing.T) {
	now := time.Date(2026, time.November, 26, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	for _, tc := range []struct {
		name    string
		windows []usagelimit.Window
		want    constants.QuotaAccountStatus
		reason  string
	}{
		{"weekly only at zero", []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 100, ResetsAt: reset}}, constants.QuotaStatusExhausted, constants.QuotaPickExhausted},
		{"weekly only with headroom", []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 40, ResetsAt: reset}}, constants.QuotaAvailable, string(constants.QuotaPickSelected)},
		{"five-hour at zero", []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 100, ResetsAt: reset},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 40, ResetsAt: reset},
		}, constants.QuotaStatusExhausted, constants.QuotaPickExhausted},
		{"duplicate window at zero", []usagelimit.Window{
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 100, ResetsAt: reset},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 10, ResetsAt: reset},
		}, constants.QuotaAvailable, constants.QuotaPickInvalidRequiredWindow},
	} {
		view := usageView{ObservedAt: now, Windows: tc.windows, Delivery: constants.UsageDeliveryCacheReplay, cacheOrigin: constants.UsageOriginRemote}
		acc := account.Account{Tool: constants.ToolCodex, Name: "main", CapturedAt: now.Add(-time.Hour)}
		row := newQuotaAccountView(acc, view, credentialState{}, now)
		pick := quotaAccountList{Tool: constants.QuotaTool(constants.ToolCodex), EvaluatedAt: now, Accounts: []quotaAccountView{row}}.pick(true)
		if row.Status != tc.want || pick.Explanations[0].Reason != tc.reason {
			t.Errorf("%s: status=%s reason=%s", tc.name, row.Status, pick.Explanations[0].Reason)
		}
	}
}

func TestClaudeComplementaryQuotaSourcesKeepBothWindows(t *testing.T) {
	for _, tc := range []struct {
		provider, local string
		minutes         int
	}{{"5h", "seven_day", 300}, {"7d", "five_hour", 10080}} {
		t.Run(tc.provider, func(t *testing.T) {
			app := testApp(t, nil)
			start := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
			app.Now = func() time.Time { return start }
			const tool, name = constants.ToolClaude, "side"
			quotaTestAccount(t, app, tool, name, "")
			dir := app.Paths.AccountDir(tool, name)
			acc, _, err := account.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
			receivedAt, localAt := start.Add(time.Minute), start.Add(2*time.Minute)
			localReset := localAt.Add(4 * time.Hour)
			input := fmt.Appendf(nil, `{"rate_limits":{%q:{"used_percentage":28,"resets_at":%d}}}`, tc.local, localReset.Unix())
			if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), localAt, func() claudeadapter.StatuslineDestination {
				return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
			}); err != nil {
				t.Fatal(err)
			}
			record := filepath.Join(dir, "usage-exact.json")
			if err := os.Chtimes(record, localAt, localAt); err != nil {
				t.Fatal(err)
			}
			app.Now = func() time.Time { return localAt.Add(time.Minute) }
			providerID := usagelimit.IDForMinutes(tc.minutes)
			provider := usageEntry{
				Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt, ObservedAt: receivedAt,
				Windows: []usagelimit.Window{{ID: providerID, Minutes: tc.minutes, UsedPercent: 92, ResetsAt: start.Add(3 * time.Hour)}},
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{provider}})
			watch, err := app.localQuotaSnapshot(t.Context(), nil)
			if err != nil || len(watch.Accounts) != 1 {
				t.Fatalf("watch = %+v, err=%v", watch, err)
			}
			list, err := app.listQuotaAccounts(t.Context(), tool, false)
			if err != nil || len(list.Accounts) != 1 {
				t.Fatalf("list = %+v, err=%v", list, err)
			}
			items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
			if err != nil || len(items) != 1 {
				t.Fatalf("inventory = %+v, err=%v", items, err)
			}
			for _, view := range []*usageJSON{watch.Accounts[0].Usage, items[0].Usage} {
				if view == nil || len(view.Windows) != 1 || view.Windows[0].ID != providerID ||
					view.Windows[0].UsedPercent != 92 || view.ObservedAt != receivedAt.Format(time.RFC3339) {
					t.Fatalf("view lost provider reading: %+v", view)
				}
			}
			for _, fallback := range []*statuslineFallback{watch.Accounts[0].Usage.StatuslineFallback, list.Accounts[0].StatuslineFallback, items[0].Usage.StatuslineFallback} {
				if fallback == nil || fallback.ID == providerID || fallback.UsedPercent != 28 ||
					!fallback.ObservedAt.Equal(localAt) || !fallback.ResetsAt.Equal(localReset) {
					t.Fatalf("view lost independent local reading: %+v", fallback)
				}
			}
			if got := watch.Accounts[0].Usage.withCurrentStatuslineFallback(localReset); got == nil || got.StatuslineFallback != nil {
				t.Fatalf("watch published a local window that reset before delivery: %+v", got)
			}
			if pick := list.pick(true); pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaPickMissingRequiredWindow {
				t.Fatalf("display-only period affected automatic selection: %+v", pick)
			}
			futureProbe := app.Now().Add(time.Hour)
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
				Tool: tool, Account: name, Origin: constants.UsageOriginRemote, ProbedAt: &futureProbe,
			}}})
			calls, status := 0, http.StatusServiceUnavailable
			responseReset := provider.Windows[0].ResetsAt
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				body := fmt.Sprintf(`{%q:{"utilization":92,"resets_at":%q}}`, providerID, responseReset.Format(time.RFC3339))
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			for _, want := range []struct {
				status, calls int
				fallback      bool
			}{
				{http.StatusServiceUnavailable, 1, false},
				{http.StatusServiceUnavailable, 1, false},
				{http.StatusOK, 2, true},
				{http.StatusOK, 2, true},
			} {
				if want.status != status {
					app.Now = func() time.Time { return localAt.Add(12 * time.Minute) }
				}
				status = want.status
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), false, false)
				if err != nil || len(items) != 1 || items[0].Usage == nil || calls != want.calls {
					t.Fatalf("listing: calls=%d want=%d items=%+v err=%v", calls, want.calls, items, err)
				}
				usage := items[0].Usage
				if len(usage.Windows) != 1 {
					t.Fatalf("unexpected listing windows: %+v", usage)
				}
				if want.fallback {
					if usage.Windows[0].ID != providerID || usage.StatuslineFallback == nil ||
						usage.StatuslineFallback.ID != tc.local || !usage.StatuslineFallback.ObservedAt.Equal(localAt) {
						t.Fatalf("listing lost complementary reading: %+v", usage)
					}
				} else if usage.Windows[0].ID != tc.local || usage.Windows[0].UsedPercent != 28 {
					t.Fatalf("listing discarded the local reading after failure: %+v", usage)
				}
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{})
			live, samples, err := newQuotaCollector(app).tickWithUsage(t.Context(), true, nil)
			if err != nil || len(live.Accounts) != 1 || len(samples) != 1 || samples[0].Window.ID != providerID {
				t.Fatalf("scheduled provider result = %+v, samples=%+v, err=%v", live, samples, err)
			}
			usage := live.Accounts[0].Usage
			if usage == nil || usage.Observation == nil || usage.Observation.Delivery != constants.UsageDeliveryRemoteResponse ||
				usage.StatuslineFallback == nil || !usage.StatuslineFallback.ObservedAt.Equal(localAt) {
				t.Fatalf("scheduled result lost the original local observation: %+v", usage)
			}
			olderResponse := localAt.Add(time.Minute)
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
				Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt,
				ObservedAt: olderResponse, ResponseAt: olderResponse, SnapshotAt: olderResponse.Add(time.Second), ClaudeCaptureVerified: true,
				Windows: []usagelimit.Window{{ID: tc.local, Minutes: usage.StatuslineFallback.Minutes, UsedPercent: 33, ResetsAt: localReset}},
			}}})
			calls = 0
			responseReset = app.Now().Add(time.Minute)
			items, _, _, err = buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), false, false)
			if err != nil || calls != 1 || len(items) != 1 || items[0].Usage == nil || len(items[0].Usage.Windows) != 1 ||
				items[0].Usage.Windows[0].ID != providerID || items[0].Usage.StatuslineFallback == nil {
				t.Fatalf("historical replay suppressed acquisition of the absent period: calls=%d items=%+v err=%v", calls, items, err)
			}
			app.Now = func() time.Time { return responseReset.Add(time.Second) }
			_, _, _, err = buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), false, false)
			if err != nil || calls != 1 {
				t.Fatalf("a successful request lost its cooldown when one period reset: calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestListingClaudeWindowGapFollowsCurrentStatusline(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	replay := usageView{
		Windows: []usagelimit.Window{{
			ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41, ResetsAt: now.Add(24 * time.Hour),
		}},
		statuslineFallback: &statuslineFallback{Window: usagelimit.Window{
			ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 92, ResetsAt: now.Add(time.Hour),
		}},
	}
	display := &claudeQuotaDisplay{reading: replay, replay: true}
	view := usageView{Windows: slices.Clone(replay.Windows), claudeDisplay: display}
	if listingClaudeWindowGap(view, now) {
		t.Fatal("the current independent statusline window already answers the gap")
	}
	conflictedReplay := usageView{Windows: append(slices.Clone(replay.Windows), replay.statuslineFallback.Window)}
	conflicted := usageView{
		Conflicts: []usagelimit.WindowConflict{
			{ID: constants.UsageWindowFiveHour, ResetsAt: now.Add(time.Hour)},
			{ID: constants.UsageWindowSevenDay, ResetsAt: now.Add(24 * time.Hour)},
		},
		claudeDisplay: &claudeQuotaDisplay{reading: conflictedReplay, replay: true},
	}
	if !listingClaudeWindowGap(conflicted, now) {
		t.Fatal("previous values cannot satisfy a fresh statusline conflict")
	}
	replay.statuslineFallback.PriorCallback = true
	if !listingClaudeWindowGap(view, now) {
		t.Fatal("an omitted primary window still needs a refresh")
	}
	view.statuslineOmitted = replay.statuslineFallback
	display.reading.Windows[0], display.reading.statuslineFallback = replay.statuslineFallback.Window, &statuslineFallback{Window: replay.Windows[0]}
	if !listingClaudeWindowGap(view, now) {
		t.Fatal("a replay providing the omitted window still needs a refresh")
	}
}

func TestListingRetainsClaudeProviderReceiptsAcrossStatuslineConflicts(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "")
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
	app := testApp(t, nil)
	start := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	now := start
	app.Now = func() time.Time { return now }
	const tool = constants.ToolClaude
	used := map[string]int{"main": 41, "side": 62}
	for _, name := range []string{"main", "side"} {
		ref := account.SecretRef(tool, name, credentialArtifactName(tool))
		saveQuotaWatchClaudeCapture(t, app, name, ref)
		payload := fmt.Appendf(nil, `{"accessToken":%q,"expiresAt":%d}`, quotaTokenCanary+name, start.Add(time.Hour).UnixMilli())
		if err := testBackend(t, app).Set(t.Context(), ref, payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.saveActive(map[string]string{tool: "main"}, ""); err != nil {
		t.Fatal(err)
	}
	reset := start.Add(3 * 24 * time.Hour)
	var calls atomic.Int32
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		for name, percent := range used {
			if req.Header.Get("Authorization") == "Bearer "+quotaTokenCanary+name {
				body := fmt.Sprintf(`{"seven_day":{"utilization":%d,"resets_at":%q}}`, percent, reset.Format(time.RFC3339))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
		}
		return nil, fmt.Errorf("unexpected saved account")
	})}
	observed := start.Add(time.Minute)
	now = observed
	held, err := lock.Acquire(app.Paths.LocksDir(), tool)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = buildAccountItemsWithUsage(t.Context(), app, "", app.readState(), false, false)
	held.Release()
	if err != nil || calls.Load() != 0 {
		t.Fatalf("listing requested quota while a capture writer held the lease: requests=%d, err=%v", calls.Load(), err)
	}
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, "", app.readState(), false, false)
	if err != nil || len(items) != len(used) {
		t.Fatalf("initial listing: %+v, %v", items, err)
	}
	for _, item := range items {
		if item.Usage == nil || len(item.Usage.Windows) != 1 || item.Usage.Observation == nil ||
			item.Usage.Observation.Delivery != constants.UsageDeliveryRemoteResponse ||
			item.Usage.Windows[0].UsedPercent != float64(used[item.Account]) {
			t.Fatalf("initial listing did not get the expected saved-login response for %q: %+v", item.Account, item.Usage)
		}
	}
	for _, name := range []string{"main", "side"} {
		dir := app.Paths.AccountDir(tool, name)
		acc, _, err := account.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-"+name, "you@example.com")))
		if err := account.Save(dir, acc); err != nil {
			t.Fatal(err)
		}
		for i, percent := range []int{30, 21, 30} {
			at := start.Add(time.Duration(i+2) * time.Minute)
			input := fmt.Appendf(nil, `{"rate_limits":{"seven_day":{"used_percentage":%d,"resets_at":%d}}}`, percent, reset.Unix())
			if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, func() claudeadapter.StatuslineDestination {
				return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
			}); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	now = observed.Add(2 * usageReadingTTL)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
	})}
	items, _, _, err = buildAccountItemsWithUsage(t.Context(), app, "", app.readState(), false, false)
	if err != nil || len(items) != len(used) || calls.Load() != int32(2*len(used)) {
		t.Fatalf("listing after failed refresh: requests=%d, err=%v, items=%+v", calls.Load(), err, items)
	}
	for _, item := range items {
		usage := item.Usage
		if usage == nil || len(usage.Windows) != 1 || len(usage.Conflicts) != 0 || !usage.PreviousVerified ||
			usage.Observation == nil || usage.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
			usage.ObservedAt != observed.Format(time.RFC3339) || usage.Windows[0].ID != constants.UsageWindowSevenDay ||
			usage.Windows[0].UsedPercent != float64(used[item.Account]) {
			t.Errorf("listing lost the earlier verified weekly observation for %q: %+v", item.Account, usage)
		}
	}
}

func TestListingRefreshesStaleClaudeStatuslineWithBothWindows(t *testing.T) {
	app := testApp(t, nil)
	start := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	now := start
	app.Now = func() time.Time { return now }
	const tool, name = constants.ToolClaude, "side"
	quotaTestAccount(t, app, tool, name, "")
	dir := app.Paths.AccountDir(tool, name)
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	observed := start.Add(time.Minute)
	five, weekly := start.Add(4*time.Hour), start.Add(6*24*time.Hour)
	publish := func(at time.Time, used int) {
		t.Helper()
		input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":35,"resets_at":%d}}}`, used, five.Unix(), weekly.Unix())
		if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, func() claudeadapter.StatuslineDestination {
			return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
		}); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	publish(observed, 28)
	calls, status := 0, http.StatusServiceUnavailable
	partial := false
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		body := fmt.Sprintf(`{"five_hour":{"utilization":56,"resets_at":%q},"seven_day":{"utilization":64,"resets_at":%q}}`, five.Format(time.RFC3339), weekly.Format(time.RFC3339))
		if partial {
			body = quotaResponse(tool, 56, five, false)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for _, tc := range []struct {
		elapsed time.Duration
		status  int
		calls   int
		usage   string
		partial bool
		advance bool
	}{
		{time.Minute, http.StatusServiceUnavailable, 0, "5h 28% · 7d 35%", false, false},
		{usageReadingTTL, http.StatusServiceUnavailable, 1, "5h 28% · 7d 35%", false, false},
		{usageReadingTTL + time.Minute, http.StatusOK, 1, "5h 28% · 7d 35%", false, false},
		{2 * usageReadingTTL, http.StatusOK, 2, "5h 56%", true, false},
		{2*usageReadingTTL + time.Minute, http.StatusOK, 2, "5h 56%", true, false},
		// The provider read the five-hour period after the later reset's period
		// would have started, but the record is newer and higher, so the
		// five-hour usage is unknown until the next provider reading.
		{2*usageReadingTTL + 2*time.Minute, http.StatusOK, 2, "7d 35%", false, true},
		{3 * usageReadingTTL, http.StatusOK, 3, "5h 56% · 7d 64%", false, false},
	} {
		now, status, partial = observed.Add(tc.elapsed), tc.status, tc.partial
		if tc.advance {
			five = five.Add(time.Hour)
			publish(now, 78)
		}
		items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, "", app.readState(), false, false)
		if err != nil || calls != tc.calls || len(items) != 1 || items[0].Usage == nil || usagelimit.Format(items[0].Usage.Windows) != tc.usage {
			t.Fatalf("listing at %s: calls=%d want=%d, rows=%+v, error=%v", tc.elapsed, calls, tc.calls, items, err)
		}
		if fallback := items[0].Usage.StatuslineFallback; tc.partial && (fallback == nil || fallback.ID != constants.UsageWindowSevenDay ||
			fallback.UsedPercent != 35 || !fallback.ResetsAt.Equal(weekly) || !fallback.ObservedAt.Equal(observed)) || !tc.partial && fallback != nil {
			t.Fatalf("listing at %s lost the independent weekly reading: %+v", tc.elapsed, fallback)
		}
	}
}

func TestClaudeStatuslineFallbackKeepsIndependentLocalWindow(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	observed := now.Add(-time.Hour)
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41}
	provider := usageView{Windows: []usagelimit.Window{{
		ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 92, ResetsAt: now.Add(2 * time.Hour),
	}}}
	for _, tc := range []struct {
		name     string
		reset    time.Time
		recorded map[string]time.Time
	}{
		{"a dated sibling remains after the short window expires", now.Add(time.Hour), map[string]time.Time{
			constants.UsageWindowFiveHour: now.Add(-2 * time.Hour),
			constants.UsageWindowSevenDay: observed,
		}},
		{"a current registration has a value with no reset", time.Time{}, map[string]time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			weekly.ResetsAt = tc.reset
			local := usageView{
				Windows: []usagelimit.Window{weekly}, statusline: true,
				statuslineWindowAt: tc.recorded, statuslineFileAt: observed,
			}
			report := provider.withStatusline(local).report().withCurrentStatuslineFallback(now)
			fallback := report.StatuslineFallback
			if fallback == nil || fallback.Window != weekly || !fallback.ObservedAt.Equal(observed) {
				t.Fatalf("independent local window lost its original evidence: %+v", fallback)
			}
			if earlier := report.withCurrentStatuslineFallback(observed.Add(-time.Second)); earlier.StatuslineFallback != nil {
				t.Fatalf("a clock rollback retained a future statusline observation: %+v", earlier.StatuslineFallback)
			}
		})
	}
}

// TestListingShowsClaudeProviderWithinStatuslineResetTolerance uses the
// 2026-12-16 observation: main's record disputed both windows at whole-second
// resets, and main's verified response put the same resets about one second
// later. That response settles the disputes (docs/CLI.md § Claude statusline
// input); one two seconds away names another period.
func TestListingShowsClaudeProviderWithinStatuslineResetTolerance(t *testing.T) {
	parse := func(v string) time.Time {
		parsed, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	const tool = constants.ToolClaude
	recordedAt, responseAt, now := parse("2026-12-16T01:19:39.863085Z"), parse("2026-12-16T05:05:22Z"), parse("2026-12-16T05:10:00Z")
	for _, tc := range []struct {
		name                 string
		fiveReset, weekReset string
		settled              bool
	}{
		{"latest response 1.0026 s after the record's resets", "2026-12-16T06:00:01.002645Z", "2026-12-18T02:00:01.002663Z", true},
		{"response two seconds after the record's resets", "2026-12-16T06:00:02.002645Z", "2026-12-18T02:00:02.002663Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = func() time.Time { return parse("2026-12-15T05:04:53.745464Z") }
			ref := account.SecretRef(tool, "main", credentialArtifactName(tool))
			saveQuotaWatchClaudeCapture(t, app, "main", ref)
			app.Now = func() time.Time { return now }
			if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(now, 24*time.Hour, quotaTokenCanary))); err != nil {
				t.Fatal(err)
			}
			dir := app.Paths.AccountDir(tool, "main")
			acc, _, err := account.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
			record := filepath.Join(dir, "usage-exact.json")
			writeFile(t, record, fmt.Sprintf(`{"schemaVersion":2,"owner":%q,"statusline":{"generation":%q,`+
				`"fiveHour":{"reset":1797400800,"last":4,"previous":3,"receivedAt":%q,"conflict":true},`+
				`"sevenDay":{"reset":1797559200,"last":77,"previous":78,"receivedAt":"2026-12-15T17:57:16.040514Z","conflict":true}}}`,
				acc.ClaudeIdentityDigest, acc.CapturedAt.Format(time.RFC3339Nano), recordedAt.Format(time.RFC3339Nano)))
			if err := os.Chtimes(record, recordedAt, recordedAt); err != nil {
				t.Fatal(err)
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{{
				Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt,
				ObservedAt: responseAt, ResponseAt: responseAt, SnapshotAt: responseAt, ClaudeCaptureVerified: true,
				Windows: []usagelimit.Window{
					{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 54, ResetsAt: parse(tc.fiveReset)},
					{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 92, ResetsAt: parse(tc.weekReset)},
				},
			}}})
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("unexpected quota request")
			})}
			list, err := app.listQuotaAccounts(t.Context(), tool, false)
			if err != nil || len(list.Accounts) != 1 {
				t.Fatalf("list=%+v err=%v", list, err)
			}
			row := list.Accounts[0]
			if !tc.settled {
				if len(row.Windows) != 0 || len(row.Conflicts) != 2 {
					t.Fatalf("a response of other resets settled the disputes: windows=%+v conflicts=%+v", row.Windows, row.Conflicts)
				}
				return
			}
			if len(row.Conflicts) != 0 || len(row.Windows) != 2 ||
				row.Windows[0].ID != constants.UsageWindowFiveHour || row.Windows[0].UsedPercent != 54 ||
				row.Windows[1].ID != constants.UsageWindowSevenDay || row.Windows[1].UsedPercent != 92 {
				t.Fatalf("verified response hidden: windows=%+v conflicts=%+v", row.Windows, row.Conflicts)
			}
		})
	}
}

func TestClaudeStatuslineConflictAcrossQuotaViews(t *testing.T) {
	t.Setenv(constants.ClaudeStatuslineHistoryEnv, "1")
	chdirTemp(t)
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
	app := testApp(t, nil)
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	app.Now = func() time.Time { return at }
	const tool = constants.ToolClaude
	ref := account.SecretRef(tool, "main", credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, "main", ref)
	payload := endOfLifeClaudeCred(at, 24*time.Hour, quotaTokenCanary)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	dir := app.Paths.AccountDir(tool, "main")
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
	}
	reset := at.Add(2*time.Hour + 50*time.Minute)
	weeklyReset := at.Add(6 * 24 * time.Hour)
	record := filepath.Join(dir, "usage-exact.json")
	weeklyObservedAt := at.Add(time.Minute)
	for i, step := range []struct {
		used     int
		conflict bool
	}{{89, false}, {48, false}, {89, true}, {48, true}} {
		at = at.Add(time.Minute)
		input := fmt.Appendf(nil, `{"session_id":"SESSION-CANARY","prompt_id":"PROMPT-CANARY","rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":29,"resets_at":%d}}}`, step.used, reset.Unix(), weeklyReset.Unix())
		summary, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, destination)
		short := fmt.Sprintf("5h %d%%", step.used)
		if step.conflict {
			short = "5h -"
		}
		short += " (" + usagelimit.CompactDuration(reset.Sub(at)) + ")"
		if err != nil || !strings.Contains(summary, short) || !strings.Contains(summary, "7d 29%") || strings.Contains(summary, "conflict") {
			t.Fatalf("step %d: %q, %v", i, summary, err)
		}
		if err := os.Chtimes(record, at, at); err != nil {
			t.Fatal(err)
		}
		list, err := app.listQuotaAccounts(t.Context(), tool, false)
		if err != nil || len(list.Accounts) != 1 {
			t.Fatalf("list=%+v err=%v", list, err)
		}
		row := list.Accounts[0]
		if !step.conflict {
			if len(row.Windows) != 2 || row.Windows[0].UsedPercent != float64(step.used) || len(row.Conflicts) != 0 {
				t.Fatalf("local change lost at step %d: %+v", i, row)
			}
			continue
		}
		if len(row.Conflicts) != 1 || row.Conflicts[0].Reason != constants.QuotaStatuslineConflict || row.Conflicts[0].ID != constants.UsageWindowFiveHour ||
			!row.Conflicts[0].ResetsAt.Equal(reset) || len(row.Windows) != 1 || row.Windows[0].ID != constants.UsageWindowSevenDay || row.Windows[0].UsedPercent != 29 {
			t.Fatalf("step %d exposed wrong windows: %+v", i, row)
		}
		previous := row.Conflicts[0].LastCallback
		if previous == nil || previous.UsedPercent != 48 || !previous.ObservedAt.Equal(weeklyObservedAt.Add(time.Minute)) {
			t.Fatalf("step %d changed the last callback on a conflicting input: %+v", i, previous)
		}
		if pick := list.pick(true); pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaStatuslineConflict {
			t.Fatalf("pick=%+v", pick)
		}
		watch, err := app.localQuotaSnapshot(t.Context(), nil)
		if err != nil || len(watch.Accounts) != 1 || watch.Accounts[0].Usage == nil || len(watch.Accounts[0].Usage.Conflicts) != 1 ||
			len(watch.Accounts[0].Forecasts) != 0 {
			t.Fatalf("watch=%+v err=%v", watch, err)
		}
		if got := watch.Accounts[0].Usage.Conflicts[0].LastCallback; got == nil || *got != *previous {
			t.Fatalf("watch lost the previous callback: %+v", got)
		}
		_, text := captureStdout(t, func() int {
			printQuotaSnapshot(watch)
			return 0
		})
		if !strings.Contains(text, short) || !strings.Contains(text, "7d 29%") || strings.Contains(text, "conflict") {
			t.Fatalf("step %d watch text: %q", i, text)
		}
		raw := readFile(t, record)
		if strings.Contains(raw, "SESSION-CANARY") || strings.Contains(raw, "PROMPT-CANARY") {
			t.Fatal("callback metadata retained")
		}
	}
	t.Run("local watch uses verified history in text while JSON keeps the conflict", func(t *testing.T) {
		history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{{
			Tool: tool, Account: "main", AccountGeneration: accountGeneration(acc.CapturedAt),
			Sample: usagelimit.Sample{At: at.Add(-time.Second), Window: usagelimit.Window{
				ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 15, ResetsAt: reset,
			}},
		}}}
		historyPath := app.quotaHistoryFile()
		if err := writeQuotaHistory(historyPath, &history, at); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(historyPath); err != nil {
				t.Error(err)
			}
		})
		code, raw := captureStdout(t, func() int {
			ticks := make(chan time.Time)
			close(ticks)
			return runLocalQuotaWatch(t.Context(), app, commonOpts{}, ticks, nil)
		})
		if code != constants.ExitOK || !strings.Contains(raw, "5h 15% · previous reading") || strings.Contains(raw, "5h -") || !strings.Contains(raw, "7d 29%") {
			t.Fatalf("local watch text lost the verified previous window: exit=%d output=%s", code, raw)
		}
		code, raw = captureStdout(t, func() int {
			ticks := make(chan time.Time)
			close(ticks)
			return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil)
		})
		snapshot := decodeReport[quotaSnapshot](t, raw, "quota_watch_snapshot")
		if code != constants.ExitOK || len(snapshot.Accounts) != 1 {
			t.Fatalf("local watch JSON: exit=%d output=%s", code, raw)
		}
		row := snapshot.Accounts[0]
		if row.Usage == nil || len(row.Usage.Conflicts) != 1 || row.QuotaPreviousPeriods == nil || len(row.QuotaPreviousPeriods) != 0 || len(row.Forecasts) != 0 {
			t.Fatalf("history changed JSON conflict or forecast: %+v", row)
		}
	})
	provider := usageCache{Entries: []usageEntry{{
		Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt, ObservedAt: at.Add(-time.Second),
		ResponseAt: at, SnapshotAt: at, ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 12, ResetsAt: reset}, {ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 20, ResetsAt: weeklyReset}},
	}}}
	key := toolAccount{tool, "main"}
	st, _ := app.loadState()
	views, _ := app.projectLocalReadings(t.Context(), []account.Account{acc}, st, at, &provider, nil, nil, claudeUsageOwned, nil)
	current := views[key]
	gotCache := current.report()
	if gotCache == nil || gotCache.Source != constants.UsageSourceCache || gotCache.Observation == nil ||
		gotCache.Observation.Delivery != constants.UsageDeliveryCacheReplay || gotCache.Observation.At != "" ||
		len(gotCache.Windows) != 2 || gotCache.Windows[0].UsedPercent != 12 || len(gotCache.Conflicts) != 0 ||
		!gotCache.PreviousVerified || gotCache.ObservedAt != at.Format(time.RFC3339) {
		t.Fatalf("current verified cache did not resolve the dispute at its original receipt time: %+v", gotCache)
	}
	t.Run("default JSON", func(t *testing.T) {
		t.Setenv(constants.ClaudePreviousVerifiedEnv, "")
		raw, err := json.Marshal(current.report())
		if err != nil || strings.Contains(string(raw), `"previous_verified"`) ||
			!strings.Contains(string(raw), `"observed_at":"`+at.Add(-time.Second).Format(time.RFC3339)+`"`) {
			t.Fatalf("default cache JSON changed: %s, %v", raw, err)
		}
	})
	for _, withDisputedPeriod := range []bool{false, true} {
		t.Run(fmt.Sprintf("mismatched weekly receipt with disputed period=%v", withDisputedPeriod), func(t *testing.T) {
			entry := provider.Entries[0]
			entry.Windows = slices.Clone(entry.Windows)
			entry.Windows[1].ResetsAt = weeklyReset.Add(2 * time.Second)
			if !withDisputedPeriod {
				entry.Windows = entry.Windows[1:]
			}
			cache := usageCache{Entries: []usageEntry{entry}}
			views, _ := app.projectQuotaLocalUsage(t.Context(), []account.Account{acc}, st, at, &cache, nil, nil, claudeUsageOwned)
			view := views[key]
			usage := view.report()
			primary := view.Windows
			if !slices.Equal(primary, entry.Windows) {
				t.Fatalf("the display changed primary evidence: %+v", primary)
			}
			// The provider's weekly period interrupts the callback's, so the
			// callback's weekly value is rejected and the provider reading stays
			// (PRODUCT.md § Early provider resets).
			weekly := entry.Windows[len(entry.Windows)-1]
			if usage == nil || !slices.Contains(usage.Windows, weekly) ||
				slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool { return w.UsedPercent == 29 }) ||
				usage.StatuslineFallback != nil && usage.StatuslineFallback.UsedPercent == 29 {
				t.Fatalf("an interrupted weekly callback stayed current: %+v", usage)
			}
			if withDisputedPeriod != (len(usage.Conflicts) == 0) {
				t.Fatalf("the five-hour dispute changed: %+v", usage.Conflicts)
			}
		})
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"seven_day":{"utilization":18,"resets_at":%q}}`, weeklyReset.Format(time.RFC3339))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	full, _, err := newQuotaCollector(app).tickWithUsage(t.Context(), true, nil)
	if err != nil || len(full.Accounts) != 1 || full.Accounts[0].Usage == nil {
		t.Fatalf("partial provider response: %+v %v", full, err)
	}
	got := full.Accounts[0].Usage
	if got.Observation == nil || got.Observation.Delivery != constants.UsageDeliveryRemoteResponse ||
		len(got.Windows) != 1 || got.Windows[0].UsedPercent != 18 || len(got.Conflicts) != 1 || got.Conflicts[0].ID != constants.UsageWindowFiveHour {
		t.Fatalf("partial provider response lost local conflict or replaced independent weekly reading: %+v", got)
	}
	// The next scheduled response covers the disputed window only. Its sibling
	// keeps the time of the owned record through both live and cached projections.
	at = at.Add(11 * time.Minute)
	providerObservedAt := at
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"five_hour":{"utilization":12,"resets_at":%q}}`, reset.Format(time.RFC3339))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	live, samples, err := collector.tickWithUsage(t.Context(), true, nil)
	if err != nil || len(live.Accounts) != 1 || len(samples) != 1 || samples[0].Window.ID != constants.UsageWindowFiveHour {
		t.Fatalf("expected just the provider sample: %+v %+v %v", live, samples, err)
	}
	cached, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := app.listQuotaAccounts(t.Context(), tool, false)
	if err != nil {
		t.Fatal(err)
	}
	checkFallback := func(name string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			Windows   []usagelimit.Window         `json:"windows"`
			Conflicts []usagelimit.WindowConflict `json:"window_conflicts"`
			Fallback  struct {
				usagelimit.Window `json:"window"`
				ObservedAt        time.Time `json:"observed_at"`
			} `json:"statusline_fallback"`
		}
		if json.Unmarshal(raw, &v) != nil || len(v.Windows) != 1 || v.Windows[0].ID != constants.UsageWindowFiveHour ||
			v.Windows[0].UsedPercent != 12 || len(v.Conflicts) != 0 || v.Fallback.ID != constants.UsageWindowSevenDay ||
			v.Fallback.UsedPercent != 29 || !v.Fallback.ResetsAt.Equal(weeklyReset) || !v.Fallback.ObservedAt.Equal(weeklyObservedAt) {
			t.Errorf("%s lost per-window provenance: %s", name, raw)
		}
	}
	checkFallback("scheduled watch", live.Accounts[0].Usage)
	checkFallback("cached watch", cached.Accounts[0].Usage)
	checkFallback("quota list", list.Accounts[0])
	if live.Accounts[0].Usage.PreviousVerified || !cached.Accounts[0].Usage.PreviousVerified {
		t.Fatalf("dispute resolution should mark the cached watch rather than the live response: live=%+v cached=%+v", live.Accounts[0].Usage, cached.Accounts[0].Usage)
	}
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("cached inventory: %+v %v", items, err)
	}
	checkFallback("cached inventory", items[0].Usage)
	if !items[0].Usage.PreviousVerified {
		t.Fatalf("cached inventory lost the verified dispute resolution: %+v", items[0].Usage)
	}
	if pick := list.pick(true); pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaPickMissingRequiredWindow {
		t.Fatalf("display-only statusline window changed quota selection: %+v", pick)
	}
	if len(live.Accounts[0].Forecasts) != 1 || live.Accounts[0].Forecasts[0].ID != constants.UsageWindowFiveHour {
		t.Fatalf("local window entered forecast: %+v", live.Accounts[0].Forecasts)
	}
	disk, _ := loadUsageCache(app.Paths.UsageCacheFile())
	entry, _ := disk.byAccount(tool, "main")
	if len(entry.Windows) != 1 || entry.Windows[0].ID != constants.UsageWindowFiveHour {
		t.Fatalf("local window entered provider cache: %+v", entry)
	}
	at = at.Add(11 * time.Minute)
	expiredCache, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	old := expiredCache.Accounts[0].Usage
	checkFallback("historical cached watch", old)
	if old == nil || !old.PreviousVerified || old.ObservedAt != providerObservedAt.Format(time.RFC3339) ||
		old.Observation == nil || old.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
		expiredCache.Accounts[0].State != constants.QuotaCacheReplay || len(expiredCache.Accounts[0].Forecasts) != 0 {
		t.Fatalf("still-open provider reading lost its replay evidence: %+v", expiredCache.Accounts[0])
	}
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "")
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
	})}
	code, output := captureStdout(t, func() int {
		return runLsRequest(t.Context(), app, commonOpts{Format: formatText, NoColor: true}, lsRequest{})
	})
	mustExit(t, constants.ExitOK, code, output)
	if !slices.ContainsFunc(strings.Split(output, "\n"), func(line string) bool {
		return strings.Contains(line, "main") && strings.Contains(line, "12%") && strings.Contains(line, "29%")
	}) {
		t.Fatalf("plain ls lost the provider or local window on the account row: %s", output)
	}
	code, output = captureStdout(t, func() int {
		return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, lsRequest{})
	})
	mustExit(t, constants.ExitOK, code, output)
	listed := decodeReport[bareLsReport](t, output, "ls_report")
	if len(listed.Accounts) != 1 || listed.Accounts[0].Account != "main" {
		t.Fatalf("plain JSON ls did not report the registered account: %s", output)
	}
	plain := listed.Accounts[0].Usage
	checkFallback("plain JSON ls", plain)
	if plain == nil || plain.ObservedAt != providerObservedAt.Format(time.RFC3339) ||
		plain.Observation == nil || plain.Observation.Delivery != constants.UsageDeliveryCacheReplay {
		t.Fatalf("plain JSON ls lost the provider timestamp: %s", output)
	}
	list, err = app.listQuotaAccounts(t.Context(), tool, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("historical quota list: %+v %v", list, err)
	}
	checkFallback("historical quota list", list.Accounts[0])
	if row := list.Accounts[0]; row.Status != constants.QuotaStale || !row.ObservedAt.Equal(providerObservedAt) ||
		row.Delivery != constants.UsageDeliveryCacheReplay {
		t.Fatalf("historical quota list lost the provider timestamp: %+v", row)
	}
	primary, err := app.listQuotaAccounts(t.Context(), tool, true)
	if err != nil || len(primary.Accounts) != 1 {
		t.Fatalf("historical pick evidence: %+v %v", primary, err)
	}
	if pick := primary.pick(true); pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaStatuslineConflict ||
		len(pick.Explanations[0].Windows) != 1 || pick.Explanations[0].Windows[0].ID != constants.UsageWindowSevenDay {
		t.Fatalf("historical display changed the primary pick evidence: %+v", pick)
	}
	nextReset := at.Add(5 * time.Hour)
	entry.Windows[0].ResetsAt = nextReset
	disk.upsert(entry)
	saveUsageCache(app.Paths.UsageCacheFile(), disk)
	nextPeriod, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil || len(nextPeriod.Accounts) != 1 {
		t.Fatalf("different historical reset: %+v, %v", nextPeriod, err)
	}
	if usage := nextPeriod.Accounts[0].Usage; usage == nil || len(usage.Conflicts) != 1 || !usage.Conflicts[0].ResetsAt.Equal(reset) ||
		len(usage.Windows) != 1 || usage.Windows[0].ID != constants.UsageWindowSevenDay || usage.Windows[0].UsedPercent != 29 {
		t.Fatalf("a different reset resolved the current dispute: %+v", usage)
	}
	entry.Windows[0].ResetsAt = reset
	t.Run("weekly callback without reset", func(t *testing.T) {
		disk.upsert(entry)
		saveUsageCache(app.Paths.UsageCacheFile(), disk)
		fileAt := at.Add(-time.Minute)
		input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":48,"resets_at":%d},"seven_day":{"used_percentage":29}}}`, reset.Unix())
		if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), fileAt, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(record, fileAt, fileAt); err != nil {
			t.Fatal(err)
		}
		check := func(usage *usageJSON) {
			t.Helper()
			if usage == nil || usage.Source != constants.UsageSourceCache || usage.ObservedAt != providerObservedAt.Format(time.RFC3339) ||
				usage.Observation == nil || usage.Observation.Delivery != constants.UsageDeliveryCacheReplay || len(usage.Conflicts) != 0 ||
				len(usage.Windows) != 1 || usage.Windows[0].ID != constants.UsageWindowFiveHour || usage.Windows[0].UsedPercent != 12 ||
				!usage.Windows[0].ResetsAt.Equal(reset) {
				t.Fatalf("undated callback hid verified provider evidence: %+v", usage)
			}
			if sibling := usage.StatuslineFallback; sibling == nil || sibling.ID != constants.UsageWindowSevenDay ||
				sibling.UsedPercent != 29 || !sibling.ResetsAt.IsZero() || !sibling.ObservedAt.Equal(fileAt) {
				t.Fatalf("weekly callback lost its file timestamp or gained a reset: %+v", sibling)
			}
		}
		ticks := make(chan time.Time)
		close(ticks)
		opts := commonOpts{Format: formatJSON}
		code, output := captureStdout(t, func() int {
			return runLocalQuotaWatch(t.Context(), app, opts, ticks, nil)
		})
		mustExit(t, constants.ExitOK, code, output)
		var watch quotaSnapshot
		if err := json.Unmarshal([]byte(output), &watch); err != nil || len(watch.Accounts) != 1 || len(watch.Accounts[0].Forecasts) != 0 {
			t.Fatalf("undated callback watch: %s, %v", output, err)
		}
		check(watch.Accounts[0].Usage)
		code, output = captureStdout(t, func() int {
			return runLsRequest(t.Context(), app, opts, lsRequest{})
		})
		mustExit(t, constants.ExitOK, code, output)
		var listed bareLsReport
		if err := json.Unmarshal([]byte(output), &listed); err != nil || len(listed.Accounts) != 1 {
			t.Fatalf("undated callback listing: %s, %v", output, err)
		}
		check(listed.Accounts[0].Usage)
		code, output = captureStdout(t, func() int {
			return runQuotaAccountView(t.Context(), app, opts, tool, true, true)
		})
		mustExit(t, constants.ExitOK, code, output)
		var pick quotaAccountPick
		if err := json.Unmarshal([]byte(output), &pick); err != nil || pick.Selected != nil || len(pick.Explanations) != 1 ||
			pick.Explanations[0].Reason != constants.QuotaStatuslineConflict {
			t.Fatalf("undated callback authorized a quota pick: %s, %v", output, err)
		}
	})
	// An unverified provider reading: with a verified one the statusline
	// would leave the callback of another five-hour reset unattributed.
	entry.ObservedAt, entry.ResponseAt, entry.ClaudeCaptureVerified = at.Add(-time.Minute), at.Add(-time.Minute), false
	disk.upsert(entry)
	saveUsageCache(app.Paths.UsageCacheFile(), disk)
	next := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":4,"resets_at":%d},"seven_day":{"used_percentage":29,"resets_at":%d}}}`, nextReset.Unix(), weeklyReset.Unix())
	if summary, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(next), at, destination); err != nil || !strings.Contains(summary, "5h 4%") {
		t.Fatalf("new period: %q, %v", summary, err)
	}
	if err := os.Chtimes(record, at, at); err != nil {
		t.Fatal(err)
	}
	newPeriod, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The provider's five-hour period is still open, so the newer local reset
	// is an unconfirmed early reset beside the provider reading.
	updated := newPeriod.Accounts[0].Usage
	if updated == nil || len(updated.Windows) != 1 || updated.Windows[0].UsedPercent != 29 || len(updated.Conflicts) != 1 ||
		updated.Conflicts[0].Reason != constants.QuotaEarlyResetUnconfirmed || !updated.Conflicts[0].ResetsAt.Equal(nextReset) ||
		updated.Conflicts[0].Unconfirmed == nil || updated.Conflicts[0].Unconfirmed.UsedPercent != 4 {
		t.Fatalf("the newer local reset did not stay unconfirmed: %+v", updated)
	}
}

func TestClaudeDisputedPeriodSurvivesSiblingResetAcrossListingsAndWatch(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
	app := testApp(t, nil)
	const tool = constants.ToolClaude
	capturedAt := app.Now().UTC().Truncate(time.Second)
	app.Now = func() time.Time { return capturedAt }
	if _, err := app.mutateState(func(st *state.State) { st.Active[tool] = "main" }); err != nil {
		t.Fatal(err)
	}
	app.backendForTest = secrettest.FailingBackend{GetErr: secrettest.ErrBackendDown}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("attempted a provider request with an unreadable saved credential")
		return nil, os.ErrPermission
	})}

	providerShortReset := capturedAt.Add(4 * time.Hour)
	receivedAt := providerShortReset.Add(-time.Minute)
	weeklyReset := receivedAt.Add(3 * 24 * time.Hour)
	localShortReset := providerShortReset.Add(2 * time.Hour)
	localAt := receivedAt.Add(-5 * time.Minute)
	accounts := map[string]struct{ short, week int }{
		"main": {short: 22, week: 41},
		"side": {short: 35, week: 54},
	}
	cache := usageCache{}
	for _, name := range []string{"main", "side"} {
		reading := accounts[name]
		ref := account.SecretRef(tool, name, credentialArtifactName(tool))
		saveQuotaWatchClaudeCapture(t, app, name, ref)
		dir := app.Paths.AccountDir(tool, name)
		acc, _, err := account.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-"+name, "you@example.com")))
		if err := account.Save(dir, acc); err != nil {
			t.Fatal(err)
		}
		for i, used := range []int{30, 21, 30} {
			at := localAt.Add(time.Duration(i) * time.Minute)
			input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":%d,"resets_at":%d}}}`, reading.short, localShortReset.Unix(), used, weeklyReset.Unix())
			if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, func() claudeadapter.StatuslineDestination {
				return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: capturedAt}
			}); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
				t.Fatal(err)
			}
		}
		entry := usageEntry{
			Tool: tool, Account: name, Origin: constants.UsageOriginRemote,
			CapturedAt: capturedAt, ObservedAt: receivedAt.Add(-time.Second), Windows: []usagelimit.Window{
				{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 64, ResetsAt: providerShortReset},
				{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: float64(reading.week), ResetsAt: weeklyReset},
			},
		}
		entry.recordClaudeReceipt(receivedAt, receivedAt.Add(time.Second))
		cache.upsert(entry)
	}
	saveUsageCache(app.Paths.UsageCacheFile(), cache)
	collector := newQuotaCollector(app)
	for _, now := range []time.Time{providerShortReset.Add(time.Second), receivedAt.Add(usageReadingTTL)} {
		app.Now = func() time.Time { return now }
		check := func(surface, name string, usage *usageJSON) {
			t.Helper()
			want := accounts[name]
			weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: float64(want.week), ResetsAt: weeklyReset}
			if usage == nil || len(usage.Windows) != 1 || usage.Windows[0] != weekly || len(usage.Conflicts) != 0 ||
				usage.ObservedAt != receivedAt.Format(time.RFC3339) || usage.Observation == nil ||
				usage.Observation.Delivery != constants.UsageDeliveryCacheReplay || usage.Observation.TimeBasis != constants.UsageTimeBasisUnknown ||
				!usage.PreviousVerified {
				t.Errorf("%s %s at %s: wanted the verified weekly window, got %+v", surface, name, now, usage)
				return
			}
			if fallback := usage.StatuslineFallback; fallback == nil || fallback.ID != constants.UsageWindowFiveHour ||
				fallback.UsedPercent != float64(want.short) || !fallback.ObservedAt.Equal(localAt) || !fallback.ResetsAt.Equal(localShortReset) {
				t.Errorf("%s %s at %s: lost the independently timed local short window: %+v", surface, name, now, fallback)
			}
		}
		for _, cachedOnly := range []bool{false, true} {
			items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), cachedOnly, false)
			if err != nil || len(items) != 2 {
				t.Fatalf("ls = %+v, err=%v", items, err)
			}
			for _, item := range items {
				check(fmt.Sprintf("ls (cached-only=%t)", cachedOnly), item.Account, item.Usage)
			}
		}
		watch, samples, err := collector.tickWithUsage(t.Context(), true, nil)
		if err != nil || len(watch.Accounts) != 2 || len(samples) != 0 {
			t.Fatalf("watch = %+v, samples=%+v, err=%v", watch, samples, err)
		}
		for _, row := range watch.Accounts {
			if row.UnavailableReason != constants.QuotaSavedCredentialUnreadable || len(row.Forecasts) != 0 || row.Active == nil || *row.Active != (row.Account == "main") {
				t.Errorf("watch lost the selection or the unreadable-credential state: %+v", row)
			}
			check("watch", row.Account, row.Usage)
		}
		list, err := app.listQuotaAccounts(t.Context(), tool, true)
		if err != nil || len(list.Accounts) != 2 || list.pick(true).Selected != nil {
			t.Fatalf("display-only replay became eligible for picking: %+v, err=%v", list, err)
		}
		for _, row := range list.Accounts {
			if len(row.Windows) != 1 || row.Windows[0].ID != constants.UsageWindowFiveHour ||
				row.Windows[0].UsedPercent != float64(accounts[row.Account].short) ||
				len(row.Conflicts) != 1 || row.Conflicts[0].ID != constants.UsageWindowSevenDay {
				t.Errorf("display-only replay changed pick evidence: %+v", row)
			}
		}
	}
}

func TestClaudeConflictedStatuslineKeepsPreviousVerifiedWindowAcrossViews(t *testing.T) {
	t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	app := testApp(t, nil)
	const tool, name = constants.ToolClaude, "main"
	capturedAt := app.Now()
	ref := account.SecretRef(tool, name, credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, name, ref)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(refreshBackedClaudeCred(capturedAt, 72*time.Hour))); err != nil {
		t.Fatal(err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("the expired saved login attempted a provider request")
		return nil, os.ErrPermission
	})}
	dir := app.Paths.AccountDir(tool, name)
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	receivedAt := capturedAt.Add(time.Hour)
	now := capturedAt.Add(8 * time.Hour)
	app.Now = func() time.Time { return now }
	weeklyReset := now.Add(3 * 24 * time.Hour).Truncate(time.Second)
	shortReset := capturedAt.Add(5 * time.Hour).Truncate(time.Second)
	localAt := shortReset.Add(-time.Hour)
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: capturedAt}
	}
	for i, used := range []int{30, 21, 30} {
		at := localAt.Add(time.Duration(i) * time.Minute)
		input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":22,"resets_at":%d},"seven_day":{"used_percentage":%d,"resets_at":%d}}}`, shortReset.Unix(), used, weeklyReset.Unix())
		if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	entry := usageEntry{
		Tool:                  tool,
		Account:               name,
		Origin:                constants.UsageOriginRemote,
		CapturedAt:            capturedAt,
		ObservedAt:            receivedAt.Add(-time.Second),
		ResponseAt:            receivedAt,
		SnapshotAt:            receivedAt.Add(time.Second),
		ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: 64, Minutes: 300, ResetsAt: now.Add(-time.Hour)},
			{ID: constants.UsageWindowSevenDay, UsedPercent: 41, Minutes: 10080, ResetsAt: weeklyReset.Add(200 * time.Millisecond)},
		},
	}
	cacheFile := app.Paths.UsageCacheFile()
	saveUsageCache(cacheFile, usageCache{Entries: []usageEntry{entry}})
	check := func(view *usageJSON) {
		t.Helper()
		if view == nil || !view.PreviousVerified || view.Source != constants.UsageSourceCache || view.ObservedAt != receivedAt.Format(time.RFC3339) ||
			view.Observation == nil || view.Observation.Delivery != constants.UsageDeliveryCacheReplay || view.Observation.At != "" ||
			len(view.Conflicts) != 0 || len(view.Windows) != 1 || view.Windows[0].ID != constants.UsageWindowSevenDay ||
			view.Windows[0].UsedPercent != 41 {
			t.Fatalf("wanted only the historical verified weekly window, got %+v", view)
		}
		past := view.StatuslineFallback
		if past == nil || past.ID != constants.UsageWindowFiveHour || past.UsedPercent != 22 ||
			!past.ResetsAt.Equal(shortReset) || !past.ObservedAt.Equal(localAt) {
			t.Fatalf("lost the elapsed local sibling's own observation: %+v", past)
		}
	}
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("cached inventory: %+v %v", items, err)
	}
	check(items[0].Usage)
	local, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil || len(local.Accounts) != 1 {
		t.Fatalf("local watch: %+v %v", local, err)
	}
	check(local.Accounts[0].Usage)
	list, err := app.listQuotaAccounts(t.Context(), tool, false)
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].Status != constants.QuotaStale ||
		list.pick(true).Selected != nil {
		t.Fatalf("historical quota was eligible for account picking: %+v %v", list, err)
	}
	collector := newQuotaCollector(app)
	for pass := range 2 {
		report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
		if err != nil || len(report.Accounts) != 1 || len(samples) != 0 || len(report.Accounts[0].Forecasts) != 0 ||
			report.Accounts[0].UnavailableReason != constants.QuotaSavedAccessExpired {
			t.Fatalf("watch made new quota or masked saved-access expiry: %+v %+v %v", report, samples, err)
		}
		check(report.Accounts[0].Usage)
		if pass == 1 {
			for _, marker := range []bool{true, false} {
				rolledBack := report
				rolledBack.Accounts = slices.Clone(report.Accounts)
				usage := *rolledBack.Accounts[0].Usage
				usage.PreviousVerified = marker
				rolledBack.Accounts[0].Usage = &usage
				rolledBack.ObservedAt = receivedAt.Add(-time.Nanosecond)
				collector.discardQuotaClockEvidence(&rolledBack, nil)
				if rolledBack.Accounts[0].Usage != nil {
					t.Fatal("kept future-dated display evidence after the clock moved backward")
				}
			}
		}
		now = now.Add(usageReadingTTL)
	}
	for _, baselineAt := range []time.Time{receivedAt.Add(-time.Second), receivedAt.Add(time.Minute)} {
		firstRead := true
		app.Now = func() time.Time {
			if firstRead {
				firstRead = false
				return now
			}
			return baselineAt
		}
		collector := newQuotaCollector(app)
		report, _, err := collector.tickWithUsage(t.Context(), true, func(baseline quotaSnapshot) error {
			if !baseline.ObservedAt.Equal(baselineAt) || len(baseline.Accounts) != 1 {
				t.Fatalf("unexpected baseline: %+v", baseline)
			}
			view := baseline.Accounts[0].Usage
			if baselineAt.Before(receivedAt) && view != nil ||
				baselineAt.After(receivedAt) && (view == nil || !view.PreviousVerified || view.StatuslineFallback != nil) {
				t.Fatalf("baseline published future evidence at %v: %+v", baselineAt, view)
			}
			app.Now = func() time.Time { return now }
			return nil
		})
		if err != nil || len(report.Accounts) != 1 {
			t.Fatalf("unexpected complete report: %+v, %v", report, err)
		}
		check(report.Accounts[0].Usage)
	}
	weekly := entry.Windows[1]
	previous := usageView{
		Source: constants.UsageSourceCache, Windows: []usagelimit.Window{weekly},
		ObservedAt: receivedAt, Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: receivedAt,
	}
	retained := quotaSampledRow{
		responseAt: receivedAt, snapshotAt: entry.SnapshotAt, usage: *previous.report(),
		forecasts: []usagelimit.Forecast{{ID: weekly.ID, Minutes: weekly.Minutes, ResetsAt: weekly.ResetsAt}},
	}
	view := previous
	view.claudeReplay = historicalClaudeReplay
	view.Conflicts = []usagelimit.WindowConflict{{ID: weekly.ID, ResetsAt: weekly.ResetsAt}}
	var row quotaAccount
	if retained.project(&row, view, entry, receivedAt.Add(11*time.Minute)) || len(row.Forecasts) != 0 {
		t.Fatalf("a display-only reading restored the retained forecast: %+v", row)
	}
	short := entry.Windows[0]
	retained.usage.Windows = []usagelimit.Window{short, weekly}
	retained.forecasts = append(retained.forecasts, usagelimit.Forecast{ID: short.ID, Minutes: short.Minutes, ResetsAt: short.ResetsAt})
	if !retained.project(&row, view, entry, receivedAt.Add(11*time.Minute)) ||
		len(row.Forecasts) != 1 || row.Forecasts[0].ID != short.ID || len(row.Usage.Conflicts) != 1 {
		t.Fatalf("lost an unaffected retained forecast: %+v", row)
	}
	if quota := newQuotaAccountView(acc, view, credentialState{}, receivedAt.Add(-time.Second)); len(quota.Windows) != 0 || len(quota.Conflicts) != 1 {
		t.Fatalf("quota listing kept a future historical window: %+v", quota)
	}
	for _, tc := range []struct {
		name   string
		change func(*usageEntry)
	}{
		{"other capture", func(e *usageEntry) { e.CapturedAt = e.CapturedAt.Add(-time.Second) }},
		{"other reset", func(e *usageEntry) { e.Windows[1].ResetsAt = weeklyReset.Add(time.Minute) }},
		{"missing response", func(e *usageEntry) { e.ResponseAt = time.Time{} }},
		{"unmarked historical receipt", func(e *usageEntry) { e.ClaudeCaptureVerified = false }},
		{"unmarked fresh receipt", func(e *usageEntry) {
			e.ClaudeCaptureVerified = false
			e.ObservedAt, e.ResponseAt, e.SnapshotAt = now.Add(-time.Minute), now, now
			e.Windows = e.Windows[1:]
		}},
		{"fresh receipt for a different disputed reset", func(e *usageEntry) {
			e.ObservedAt, e.ResponseAt, e.SnapshotAt = now.Add(-time.Minute), now, now
			e.Windows = e.Windows[1:]
			e.Windows[0].ResetsAt = weeklyReset.Add(time.Minute)
		}},
		{"fresh receipt for a different disputed reset with an elapsed sibling", func(e *usageEntry) {
			e.ObservedAt, e.ResponseAt, e.SnapshotAt = now.Add(-time.Minute), now, now
			e.Windows[0].ResetsAt = now
			e.Windows[1].ResetsAt = weeklyReset.Add(time.Minute)
		}},
		{"future snapshot", func(e *usageEntry) { e.SnapshotAt = now.Add(time.Second) }},
		{"all windows open with response still within freshness period", func(e *usageEntry) {
			e.ObservedAt = now.Add(-usageReadingTTL - time.Millisecond)
			e.ResponseAt = now.Add(-usageReadingTTL + time.Millisecond)
			e.SnapshotAt = e.ResponseAt
			e.Windows[0].ResetsAt = now.Add(time.Hour)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := entry
			candidate.Windows = append([]usagelimit.Window(nil), entry.Windows...)
			tc.change(&candidate)
			saveUsageCache(cacheFile, usageCache{Entries: []usageEntry{candidate}})
			report, err := app.localQuotaSnapshot(t.Context(), nil)
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil || report.Accounts[0].Usage.PreviousVerified ||
				len(usagelimit.Fresh(report.Accounts[0].Usage.Windows, now)) != 0 || len(report.Accounts[0].Usage.Conflicts) != 1 {
				t.Fatalf("unmatched previous evidence replaced the conflict: %+v %v", report, err)
			}
		})
	}
	saveUsageCache(cacheFile, usageCache{Entries: []usageEntry{entry}})
	for i, used := range []int{23, 22, 22} {
		at := shortReset.Add(time.Duration(i-1) * time.Minute)
		input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":30,"resets_at":%d}}}`, used, shortReset.Unix(), weeklyReset.Unix())
		if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	report, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil ||
		!report.Accounts[0].Usage.PreviousVerified || report.Accounts[0].Usage.StatuslineFallback != nil {
		t.Fatalf("elapsed disputed short window reappeared: %+v, %v", report, err)
	}
}

func TestClaudeListingUsesNewerReceiptForAnUnchangedStatuslineWindow(t *testing.T) {
	app := testApp(t, nil)
	const tool, name = constants.ToolClaude, "side"
	captured := app.Now().UTC()
	ref := account.SecretRef(tool, name, credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, name, ref)
	dir := app.Paths.AccountDir(tool, name)
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	first := captured.Add(time.Minute)
	response := first.Add(2 * time.Second)
	latest := response.Add(2 * time.Second)
	now := latest.Add(time.Second)
	app.Now = func() time.Time { return now }
	shortReset, weeklyReset := first.Add(time.Hour), first.Add(4*24*time.Hour)
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: captured}
	}
	for _, callback := range []struct {
		at          time.Time
		fivePercent int
	}{{first, 28}, {latest, 29}} {
		input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":35,"resets_at":%d}}}`,
			callback.fivePercent, shortReset.Unix(), weeklyReset.Unix())
		if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), callback.at, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), callback.at, callback.at); err != nil {
			t.Fatal(err)
		}
	}
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 56, ResetsAt: shortReset}
	for _, tc := range []struct {
		name        string
		start       time.Time
		received    time.Time
		weeklyReset time.Time
		withShort   bool
		weeklyUsed  float64
		shortUsed   float64
		// rejects: the provider's open period interrupts the callback's.
		rejects bool
	}{
		{
			name: "weekly only even when the request started before the callback", start: first.Add(-time.Second), received: response,
			weeklyReset: weeklyReset, weeklyUsed: 64, shortUsed: 29,
		},
		{
			name: "both periods from the provider", start: first.Add(-time.Second), received: response,
			weeklyReset: weeklyReset, withShort: true, weeklyUsed: 64, shortUsed: 29,
		},
		{
			name: "weekly only after both callbacks", start: latest, received: now,
			weeklyReset: weeklyReset, weeklyUsed: 64, shortUsed: 29,
		},
		{
			name: "both provider periods after both callbacks", start: latest, received: now,
			weeklyReset: weeklyReset, withShort: true, weeklyUsed: 64, shortUsed: 56,
		},
		{
			name: "later provider period rejects the callback", start: first.Add(-time.Second), received: response,
			weeklyReset: weeklyReset.Add(2 * time.Second), weeklyUsed: 64, shortUsed: 29, rejects: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 64, ResetsAt: tc.weeklyReset}
			windows := []usagelimit.Window{weekly}
			if tc.withShort {
				windows = []usagelimit.Window{short, weekly}
			}
			entry := usageEntry{
				Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: captured,
				ObservedAt: tc.start, ResponseAt: tc.received, SnapshotAt: tc.received, ClaudeCaptureVerified: true,
				Windows: windows,
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			picks, err := app.listQuotaAccounts(t.Context(), tool, true)
			if err != nil || len(picks.Accounts) != 1 {
				t.Fatalf("quota picks: %+v %v", picks, err)
			}
			primary := picks.Accounts[0]
			wantPick := constants.QuotaPickMissingRequiredWindow
			if tc.withShort {
				wantPick = string(constants.QuotaPickSelected)
			}
			if pick := picks.pick(true); pick.Explanations[0].Reason != wantPick || len(primary.Windows) != len(windows) ||
				!primary.ObservedAt.Equal(tc.start) {
				t.Errorf("display replay changed the primary pick evidence: %+v", pick.Explanations[0])
			}
			for i, window := range primary.Windows {
				if i >= len(windows) || window.ID != windows[i].ID || window.UsedPercent != windows[i].UsedPercent ||
					!window.ResetsAt.Equal(windows[i].ResetsAt) {
					t.Errorf("pick window %d changed: %+v", i, window)
				}
			}
			for _, cachedOnly := range []bool{true, false, true} {
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), cachedOnly, false)
				if err != nil || len(items) != 1 || items[0].Usage == nil {
					t.Fatalf("cached-only=%v: rows=%+v err=%v", cachedOnly, items, err)
				}
				usage := items[0].Usage
				if tc.rejects {
					// The provider's open period interrupts the callback's
					// earlier one, so the callback cannot stay current
					// (PRODUCT.md § Early provider resets).
					if slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool { return w.UsedPercent == 35 }) ||
						!slices.Contains(usage.Windows, weekly) {
						t.Fatalf("an interrupted weekly callback stayed current: %+v", usage)
					}
					continue
				}
				if !usage.readingAt().Equal(tc.received) || len(usage.Windows) == 0 || usage.Windows[len(usage.Windows)-1] != weekly {
					t.Fatalf("cached-only=%v: weekly receipt lost its timestamp or reading: %+v", cachedOnly, usage)
				}
				fallback := usage.StatuslineFallback
				if tc.shortUsed == short.UsedPercent {
					if len(usage.Windows) != 2 || usage.Windows[0] != short || fallback != nil {
						t.Fatalf("cached-only=%v: lost the newer provider short window: %+v", cachedOnly, usage)
					}
				} else if len(usage.Windows) != 1 || fallback == nil || fallback.ID != constants.UsageWindowFiveHour ||
					fallback.UsedPercent != tc.shortUsed || !fallback.ObservedAt.Equal(latest) {
					t.Fatalf("cached-only=%v: lost the newer callback short window: %+v", cachedOnly, usage)
				}
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			views, _ := app.projectQuotaLocalUsage(t.Context(), []account.Account{acc}, nil, now, &cache, nil, nil, claudeUsageOwned)
			view := views[toolAccount{tool, name}]
			usage := view.report()
			prior := quotaSampledRow{
				responseAt: entry.ResponseAt, snapshotAt: entry.SnapshotAt, usage: usageJSON{Windows: entry.Windows},
				forecasts: []usagelimit.Forecast{{ID: weekly.ID, Minutes: weekly.Minutes, ResetsAt: weekly.ResetsAt}},
			}
			row := quotaAccount{Usage: usage}
			wantRetained := sameUsageWindows(usage.Windows, entry.Windows)
			if kept := prior.project(&row, view, entry, now); kept != wantRetained {
				t.Fatalf("retained forecast = %v, want %v for displayed usage %+v", kept, wantRetained, row.Usage)
			}
			if wantRetained {
				if !sameUsageWindows(row.Usage.Windows, usage.Windows) || row.Usage.StatuslineFallback != usage.StatuslineFallback || len(row.Forecasts) != 1 {
					t.Fatalf("retaining the compatible forecast changed the display or discarded the forecast: %+v", row)
				}
			} else if row.Usage != usage {
				t.Fatalf("a retained sample replaced the reconciled display: %+v", row.Usage)
			}
			list, err := app.listQuotaAccounts(t.Context(), tool, false)
			if err != nil || len(list.Accounts) != 1 {
				t.Fatalf("quota listing: %+v %v", list, err)
			}
			listed := list.Accounts[0]
			if len(listed.Windows) == 0 || listed.Windows[len(listed.Windows)-1].UsedPercent != tc.weeklyUsed {
				t.Fatalf("quota list disagreed with ls: %+v", listed)
			}
		})
	}
}

func TestClaudeListingDisplaysVerifiedWindowWithUnknownReset(t *testing.T) {
	app, capture, _ := claudeStoreQuotaFixture(t, true)
	callback := capture.CapturedAt.Add(time.Minute)
	response := callback.Add(time.Second)
	app.Now = func() time.Time { return response.Add(time.Second) }
	dir := app.Paths.AccountDir(capture.Tool, capture.Name)
	weeklyReset := callback.Add(4 * 24 * time.Hour)
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 97, ResetsAt: weeklyReset}
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 0}
	input := fmt.Appendf(nil, `{"rate_limits":{"seven_day":{"used_percentage":97,"resets_at":%d}}}`, weeklyReset.Unix())
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: capture.ClaudeIdentityDigest, Generation: capture.CapturedAt}
	}
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), callback, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes((claudeadapter.Claude{}).UsageRecordPath(dir), callback, callback); err != nil {
		t.Fatal(err)
	}
	entry := usageEntry{
		Tool: capture.Tool, Account: capture.Name, Origin: constants.UsageOriginRemote, CapturedAt: capture.CapturedAt,
		ObservedAt: callback, ResponseAt: response, SnapshotAt: response, ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{short, weekly},
	}
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
	for _, cachedOnly := range []bool{false, true} {
		items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, capture.Tool, app.readState(), cachedOnly, false)
		if err != nil || len(items) != 1 || items[0].Usage == nil {
			t.Fatalf("cached-only=%v: items=%+v err=%v", cachedOnly, items, err)
		}
		usage := items[0].Usage
		if !slices.Equal(usage.Windows, entry.Windows) || !usage.readingAt().Equal(response) {
			t.Fatalf("cached-only=%v: lost the verified short window with an unknown reset: %+v", cachedOnly, usage)
		}
	}
	list, err := app.listQuotaAccounts(t.Context(), capture.Tool, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("quota list: rows=%+v err=%v", list.Accounts, err)
	}
	listed := list.Accounts[0]
	if len(listed.Windows) != 2 || listed.Windows[0].ID != short.ID || listed.Windows[0].UsedPercent != short.UsedPercent ||
		!listed.Windows[0].ResetsAt.IsZero() || !listed.ObservedAt.Equal(response) {
		t.Fatalf("quota list lost or re-timed the undated window: %+v", listed)
	}
	pickInputs, err := app.listQuotaAccounts(t.Context(), capture.Tool, true)
	if err != nil || len(pickInputs.Accounts) != 1 {
		t.Fatalf("quota pick inputs: rows=%+v err=%v", pickInputs.Accounts, err)
	}
	primary := pickInputs.Accounts[0].Windows
	if len(primary) != 2 || primary[0].ID != short.ID || !primary[0].ResetsAt.IsZero() {
		t.Fatalf("quota pick projection lost or added a reset to the undated window: %+v", primary)
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	views, _ := app.projectQuotaLocalUsage(t.Context(), []account.Account{capture}, nil, app.Now(), &cache, nil, nil, claudeUsageOwned)
	view := views[toolAccount{capture.Tool, capture.Name}]
	prior := quotaSampledRow{
		responseAt: response, snapshotAt: response, usage: usageJSON{Windows: entry.Windows},
		forecasts: []usagelimit.Forecast{
			{ID: short.ID, Minutes: short.Minutes},
			{ID: weekly.ID, Minutes: weekly.Minutes, ResetsAt: weekly.ResetsAt},
		},
	}
	row := quotaAccount{Usage: view.report()}
	if !prior.project(&row, view, entry, app.Now()) || !slices.Equal(row.Usage.Windows, entry.Windows) ||
		len(row.Forecasts) != 1 || row.Forecasts[0].ID != weekly.ID {
		t.Fatalf("retaining the weekly forecast lost the undated meter or attached a forecast to it: %+v", row)
	}
}

func TestClaudeNewerHistoricalReceiptDisplaysMatchingStatuslinePeriod(t *testing.T) {
	t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
	t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	app := testApp(t, nil)
	const tool, name = constants.ToolClaude, "side"
	capturedAt := app.Now().UTC().Truncate(time.Second)
	app.Now = func() time.Time { return capturedAt }
	ref := account.SecretRef(tool, name, credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, name, ref)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(refreshBackedClaudeCred(capturedAt, 72*time.Hour))); err != nil {
		t.Fatal(err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("the cache projection attempted a provider request")
		return nil, os.ErrPermission
	})}
	dir := app.Paths.AccountDir(tool, name)
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	localAt := capturedAt.Add(time.Hour)
	providerAt := localAt.Add(time.Minute)
	now := localAt.Add(14 * time.Minute)
	app.Now = func() time.Time { return now }
	shortReset := localAt.Add(5 * time.Minute)
	weeklyReset := localAt.Add(72 * time.Hour)
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: capturedAt}
	}
	input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":51,"resets_at":%d},"seven_day":{"used_percentage":97,"resets_at":%d}}}`, shortReset.Unix(), weeklyReset.Unix())
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), localAt, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), localAt, localAt); err != nil {
		t.Fatal(err)
	}
	entry := usageEntry{
		Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
		ObservedAt: providerAt.Add(-time.Second), ResponseAt: providerAt, SnapshotAt: providerAt.Add(time.Second),
		ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: 72, Minutes: 300, ResetsAt: now.Add(time.Hour)},
			{ID: constants.UsageWindowSevenDay, UsedPercent: 99, Minutes: 10080, ResetsAt: weeklyReset.Add(200 * time.Millisecond)},
		},
	}
	cacheFile := app.Paths.UsageCacheFile()
	for _, tc := range []struct {
		name   string
		change func(*usageEntry)
		replay bool
		// rejects: the provider's open period interrupts the local one.
		rejects bool
	}{
		{name: "newer provider", replay: true},
		{name: "same percentage", replay: true, change: func(e *usageEntry) { e.Windows[1].UsedPercent = 97 }},
		{name: "newer local", change: func(e *usageEntry) {
			e.ObservedAt, e.ResponseAt = localAt.Add(-time.Minute), localAt.Add(-time.Second)
		}},
		{name: "same time", change: func(e *usageEntry) { e.ResponseAt, e.ObservedAt = localAt, localAt }},
		{name: "later provider period", rejects: true, change: func(e *usageEntry) { e.Windows[1].ResetsAt = weeklyReset.Add(2 * time.Second) }},
		{name: "missing window", change: func(e *usageEntry) { e.Windows = e.Windows[:1] }},
		{name: "other capture", change: func(e *usageEntry) { e.CapturedAt = e.CapturedAt.Add(-time.Second) }},
		{name: "missing response", change: func(e *usageEntry) { e.ResponseAt = time.Time{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := entry
			candidate.Windows = slices.Clone(entry.Windows)
			if tc.change != nil {
				tc.change(&candidate)
			}
			saveUsageCache(cacheFile, usageCache{Entries: []usageEntry{candidate}})
			report, err := app.localQuotaSnapshot(t.Context(), nil)
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
				t.Fatalf("local quota: %+v %v", report, err)
			}
			view := report.Accounts[0].Usage
			if tc.rejects {
				if slices.ContainsFunc(view.Windows, func(w usagelimit.Window) bool { return w.UsedPercent == 97 }) ||
					!slices.ContainsFunc(view.Windows, func(w usagelimit.Window) bool { return w.UsedPercent == 99 }) {
					t.Fatalf("an interrupted local period stayed current: %+v", view)
				}
				return
			}
			if !tc.replay {
				if view.PreviousVerified || view.Source != constants.UsageSourceLocal || len(view.Windows) != 2 || view.Windows[1].UsedPercent != 97 {
					t.Fatalf("unmatched provider reading displaced the local record: %+v", view)
				}
				return
			}
			assertReplay := func(usage *usageJSON) {
				t.Helper()
				if usage == nil || !usage.PreviousVerified || usage.Source != constants.UsageSourceCache ||
					usage.ObservedAt != providerAt.Format(time.RFC3339) || len(usage.Windows) != 1 || usage.Windows[0] != candidate.Windows[1] {
					t.Fatalf("wanted the original, newer verified weekly observation: %+v", usage)
				}
				if sibling := usage.StatuslineFallback; sibling == nil || sibling.ID != constants.UsageWindowFiveHour ||
					sibling.UsedPercent != 51 || !sibling.ResetsAt.Equal(shortReset) || !sibling.ObservedAt.Equal(localAt) {
					t.Fatalf("lost the original local five-hour observation: %+v", sibling)
				}
			}
			assertReplay(view)
			if report.Accounts[0].State != constants.QuotaCacheReplay {
				t.Fatalf("local-only watch reports a cache replay as %q", report.Accounts[0].State)
			}
			if tc.change != nil {
				return
			}
			items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
			if err != nil || len(items) != 1 {
				t.Fatalf("cached inventory: %+v %v", items, err)
			}
			assertReplay(items[0].Usage)
			collector := newQuotaCollector(app)
			tick, samples, err := collector.tickWithUsage(t.Context(), true, nil)
			if err != nil || len(tick.Accounts) != 1 || len(samples) != 0 || len(tick.Accounts[0].Forecasts) != 0 {
				t.Fatalf("cache replay produced provider evidence: %+v %+v %v", tick, samples, err)
			}
			assertReplay(tick.Accounts[0].Usage)
			saved, ok := loadUsageCache(cacheFile)
			cached, found := saved.byAccount(tool, name)
			if !ok || !found || !cached.ObservedAt.Equal(entry.ObservedAt) || !cached.ResponseAt.Equal(entry.ResponseAt) ||
				!cached.SnapshotAt.Equal(entry.SnapshotAt) || !sameUsageWindows(cached.Windows, entry.Windows) {
				t.Fatalf("display rewrote the verified source: %+v", cached)
			}
			list, err := app.listQuotaAccounts(t.Context(), tool, false)
			if err != nil || len(list.Accounts) != 1 || list.pick(true).Selected != nil || len(list.Accounts[0].Windows) != 1 || list.Accounts[0].Windows[0].UsedPercent != 97 {
				t.Fatalf("display changed the underlying quota-pick evidence: %+v %v", list, err)
			}
			views, _ := app.projectQuotaLocalUsage(t.Context(), []account.Account{acc}, nil, now, &saved, nil, nil, claudeUsageSeparate)
			retainedWindow := entry.Windows[1]
			retainedWindow.ResetsAt = weeklyReset
			prior := quotaSampledRow{
				responseAt: localAt, snapshotAt: localAt,
				usage: usageJSON{Windows: []usagelimit.Window{retainedWindow}},
			}
			if prior.project(&quotaAccount{}, views[toolAccount{tool, name}], usageEntry{}, now) {
				t.Fatal("display replay hid the local evidence that contradicts a retained forecast")
			}
		})
	}
	t.Run("latest statusline omits a verified weekly period", func(t *testing.T) {
		currentReset := now.Add(2 * time.Hour)
		partial := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":28,"resets_at":%d}}}`, currentReset.Unix())
		if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(partial), now, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), now, now); err != nil {
			t.Fatal(err)
		}
		// The provider's five-hour period has ended, so the statusline's later
		// reset is the next period rather than an early reset.
		entry := entry
		entry.Windows = slices.Clone(entry.Windows)
		entry.Windows[0].ResetsAt = now.Add(-time.Minute)
		saveUsageCache(cacheFile, usageCache{Entries: []usageEntry{entry}})
		report, err := app.localQuotaSnapshot(t.Context(), nil)
		if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
			t.Fatalf("local quota: %+v %v", report, err)
		}
		view := report.Accounts[0].Usage
		if !view.PreviousVerified || view.Source != constants.UsageSourceCache || view.ObservedAt != providerAt.Format(time.RFC3339) ||
			len(view.Windows) != 1 || view.Windows[0] != entry.Windows[1] {
			t.Fatalf("the partial reading did not use the later verified weekly observation: %+v", view)
		}
		if sibling := view.StatuslineFallback; sibling == nil || sibling.ID != constants.UsageWindowFiveHour ||
			sibling.UsedPercent != 28 || !sibling.ResetsAt.Equal(currentReset) || !sibling.ObservedAt.Equal(now) {
			t.Fatalf("the weekly value displaced the current five-hour reading: %+v", sibling)
		}

		for _, tc := range []struct {
			name     string
			reset    time.Time
			at       time.Time
			response time.Time
			verified bool
			show     bool
		}{
			{"fresh verified receipt", entry.Windows[1].ResetsAt, now, now.Add(-time.Minute), true, true},
			{"receipt after latest callback", entry.Windows[1].ResetsAt, now.Add(2 * time.Minute), now.Add(time.Minute), true, true},
			{"elapsed sibling retained for native", entry.Windows[1].ResetsAt, currentReset.Add(2 * time.Minute), currentReset.Add(time.Minute), true, true},
			{"different reset", weeklyReset.Add(2 * time.Second), now, now.Add(-time.Minute), true, false},
			{"different reset after latest callback", weeklyReset.Add(2 * time.Second), now.Add(2 * time.Minute), now.Add(time.Minute), true, false},
			{"missing receipt", entry.Windows[1].ResetsAt, now, now.Add(-time.Minute), false, false},
			{"unmarked receipt after latest callback", entry.Windows[1].ResetsAt, now.Add(2 * time.Minute), now.Add(time.Minute), false, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv(constants.ClaudeSharedQuotaEnv, "")
				elapsed := !currentReset.After(tc.at)
				if elapsed {
					t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
				}
				app.Now = func() time.Time { return tc.at }
				t.Cleanup(func() { app.Now = func() time.Time { return now } })
				candidate := entry
				candidate.ObservedAt = tc.response.Add(-time.Second)
				candidate.ResponseAt = tc.response
				candidate.SnapshotAt = tc.response.Add(time.Second)
				weekly := entry.Windows[1]
				weekly.ResetsAt = tc.reset
				candidate.Windows = []usagelimit.Window{weekly}
				candidate.ClaudeCaptureVerified = tc.verified
				if tc.name == "missing receipt" {
					candidate.ResponseAt, candidate.SnapshotAt = time.Time{}, time.Time{}
				}
				saveUsageCache(cacheFile, usageCache{Entries: []usageEntry{candidate}})
				assertDisplay := func(surface string, usage *usageJSON) {
					t.Helper()
					if usage == nil || len(usage.Windows) != 1 || usage.Observation == nil {
						t.Fatalf("%s: invalid usage %+v", surface, usage)
					}
					if !tc.show {
						if w := usage.Windows[0]; w.ID != constants.UsageWindowFiveHour || w.UsedPercent != 28 ||
							!w.ResetsAt.Equal(currentReset) || usage.ObservedAt != now.Format(time.RFC3339) ||
							usage.Observation.ClaudeProviderReceivedAt != "" ||
							usage.StatuslineFallback != nil && usage.StatuslineFallback.UsedPercent == weekly.UsedPercent {
							t.Errorf("%s: unmatched weekly receipt displaced the callback: %+v", surface, usage)
						}
						return
					}
					if usage.PreviousVerified || usage.Windows[0] != weekly || usage.ObservedAt != candidate.ResponseAt.Format(time.RFC3339) ||
						usage.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
						usage.Observation.ClaudeProviderReceivedAt != candidate.ResponseAt.Format(time.RFC3339Nano) {
						t.Errorf("%s: missing verified weekly value at its receipt time: %+v", surface, usage)
					}
					if sibling := usage.StatuslineFallback; sibling == nil || sibling.PriorCallback ||
						sibling.ID != constants.UsageWindowFiveHour || sibling.UsedPercent != 28 ||
						!sibling.ResetsAt.Equal(currentReset) || !sibling.ObservedAt.Equal(now) {
						t.Errorf("%s: missing five-hour value at its callback time: %+v", surface, sibling)
					}
				}

				code, output := captureStdout(t, func() int {
					return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, lsRequest{target: constants.PlaceGroupAccount})
				})
				mustExit(t, constants.ExitOK, code, output)
				var listing lsReport
				if err := json.Unmarshal([]byte(output), &listing); err != nil || len(listing.Accounts) != 1 {
					t.Fatalf("listing: %s, %v", output, err)
				}
				assertDisplay("listing", listing.Accounts[0].Usage)
				code, output = captureStdout(t, func() int {
					return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, lsRequest{target: constants.PlaceGroupAccount, cachedOnly: true})
				})
				mustExit(t, constants.ExitOK, code, output)
				var cachedListing lsReport
				if err := json.Unmarshal([]byte(output), &cachedListing); err != nil || len(cachedListing.Accounts) != 1 {
					t.Fatalf("cached listing: %s, %v", output, err)
				}
				assertDisplay("cached listing", cachedListing.Accounts[0].Usage)

				localWatch := func() (int, string) {
					ticks := make(chan time.Time)
					close(ticks)
					return captureStdout(t, func() int {
						return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil)
					})
				}
				if tc.name == "fresh verified receipt" {
					t.Setenv(constants.QuotaClaudeProviderReceiptEnv, "")
					code, output = localWatch()
					mustExit(t, constants.ExitOK, code, output)
					if strings.Contains(output, `"claude_provider_received_at"`) {
						t.Fatal("watch serialized an unrequested receipt")
					}
				}
				t.Setenv(constants.QuotaClaudeProviderReceiptEnv, "1")
				code, output = localWatch()
				mustExit(t, constants.ExitOK, code, output)
				var watch quotaSnapshot
				if err := json.Unmarshal([]byte(output), &watch); err != nil || len(watch.Accounts) != 1 {
					t.Fatalf("local watch: %s, %v", output, err)
				}
				row := watch.Accounts[0]
				assertDisplay("local watch", row.Usage)
				if row.State == constants.QuotaSampled || len(row.Forecasts) != 0 {
					t.Errorf("local watch treated the display as a sample: %+v", row)
				}
				list, err := app.listQuotaAccounts(t.Context(), tool, false)
				if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 {
					t.Fatalf("quota list: %+v, %v", list, err)
				}
				listed := list.Accounts[0].Windows[0]
				if tc.show && (listed.ID != weekly.ID || listed.UsedPercent != weekly.UsedPercent ||
					!list.Accounts[0].ObservedAt.Equal(candidate.ResponseAt) || list.Accounts[0].Source != constants.UsageOriginRemote) ||
					!tc.show && (listed.ID != constants.UsageWindowFiveHour || listed.UsedPercent != 28) {
					t.Errorf("quota list chose the wrong window: %+v", listed)
				}
				pick, err := app.listQuotaAccounts(t.Context(), tool, true)
				if err != nil || len(pick.Accounts) != 1 || pick.pick(true).Selected != nil {
					t.Errorf("display changed quota pick eligibility: %+v, %v", pick, err)
				} else if windows := pick.Accounts[0].Windows; elapsed && len(windows) != 0 ||
					!elapsed && (len(windows) != 1 || windows[0].ID != constants.UsageWindowFiveHour || windows[0].UsedPercent != 28) {
					t.Errorf("display changed the quota pick evidence: %+v", windows)
				}
				if tc.show {
					first := true
					app.Now = func() time.Time {
						if first {
							first = false
							return tc.at
						}
						return tc.response.Add(-time.Nanosecond)
					}
					reversed, err := app.localQuotaSnapshot(t.Context(), nil)
					if err != nil || len(reversed.Accounts) != 1 || reversed.Accounts[0].Usage != nil {
						t.Errorf("clock rollback published future receipt evidence: %+v, %v", reversed, err)
					}
				}
			})
		}
	})
}

func TestClaudeStatuslineOmittedPeriodAcrossQuotaViews(t *testing.T) {
	for _, tc := range []struct {
		primary, omitted string
		minutes          int
	}{
		{constants.UsageWindowFiveHour, constants.UsageWindowSevenDay, 10080},
		{constants.UsageWindowSevenDay, constants.UsageWindowFiveHour, 300},
	} {
		t.Run(tc.omitted, func(t *testing.T) {
			app := testApp(t, nil)
			capture := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
			at := capture
			app.Now = func() time.Time { return at }
			const tool = constants.ToolClaude
			quotaTestAccount(t, app, tool, "main", "")
			dir := app.Paths.AccountDir(tool, "main")
			acc, _, err := account.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
			destination := func() claudeadapter.StatuslineDestination {
				return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
			}
			primaryReset, omittedReset := capture.Add(2*time.Hour), capture.Add(3*time.Hour)
			observed := capture.Add(19*time.Minute + 123*time.Millisecond)
			record := filepath.Join(dir, "usage-exact.json")
			primary := fmt.Sprintf(`%q:{"used_percentage":22,"resets_at":%d}`, tc.primary, primaryReset.Unix())
			omitted := fmt.Sprintf(`%q:{"used_percentage":61,"resets_at":%d}`, tc.omitted, omittedReset.Unix())
			for _, frame := range []struct {
				windows string
				at      time.Time
			}{{primary + "," + omitted, observed}, {strings.Replace(primary, ":22,", ":23,", 1), capture.Add(20 * time.Minute)}} {
				summary, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput([]byte(`{"rate_limits":{`+frame.windows+`}}`)), frame.at, destination)
				if err != nil || strings.Contains(summary, "61%") != frame.at.Equal(observed) {
					t.Fatalf("callback %q: %q, %v", frame.windows, summary, err)
				}
				if err := os.Chtimes(record, frame.at, frame.at); err != nil {
					t.Fatal(err)
				}
			}
			saved := readFile(t, record)
			at = capture.Add(21 * time.Minute)
			t.Setenv(constants.ClaudeStatuslineLineageEnv, "")
			legacy, err := app.localQuotaSnapshot(t.Context(), nil)
			if err != nil || len(legacy.Accounts) != 1 || legacy.Accounts[0].Usage == nil ||
				len(legacy.Accounts[0].Usage.Windows) != 1 || legacy.Accounts[0].Usage.StatuslineFallback != nil {
				t.Fatalf("unnegotiated JSON gained a lineage fallback: %+v, %v", legacy, err)
			}
			t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
			assertFallback := func(f *statuslineFallback) {
				t.Helper()
				if f == nil || !f.PriorCallback || f.ID != tc.omitted || f.Minutes != tc.minutes || f.UsedPercent != 61 ||
					!f.ResetsAt.Equal(omittedReset) || !f.ObservedAt.Equal(observed) {
					t.Fatalf("omitted period did not retain its original evidence: %+v", f)
				}
			}
			if tc.omitted == constants.UsageWindowSevenDay {
				cache := usageCache{Entries: []usageEntry{{
					Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt,
					ObservedAt: capture.Add(19 * time.Minute),
					Windows:    []usagelimit.Window{{ID: tc.omitted, Minutes: tc.minutes, UsedPercent: 78, ResetsAt: omittedReset}},
				}}}
				path := app.Paths.UsageCacheFile()
				saveUsageCache(path, cache)
				list, err := app.listQuotaAccounts(t.Context(), tool, false)
				if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 ||
					list.Accounts[0].Windows[0].UsedPercent != 23 {
					t.Fatalf("new local five-hour reading revived superseded weekly evidence: %+v, %v", list, err)
				}
				assertFallback(list.Accounts[0].StatuslineFallback)
				legacyRecord := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, "main"), "usage-exact.json")
				writeFile(t, legacyRecord, fmt.Sprintf(`{"fiveHour":{"usedPercent":24,"resetsAt":%d}}`, primaryReset.Unix()))
				legacyAt := capture.Add(19*time.Minute + 30*time.Second)
				if err := os.Chtimes(legacyRecord, legacyAt, legacyAt); err != nil {
					t.Fatal(err)
				}
				list, err = app.listQuotaAccounts(t.Context(), tool, false)
				if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 ||
					list.Accounts[0].Windows[0].UsedPercent != 23 {
					t.Fatalf("legacy local projection replaced the owned statusline: %+v, %v", list, err)
				}
				assertFallback(list.Accounts[0].StatuslineFallback)
				if err := os.Remove(legacyRecord); err != nil {
					t.Fatal(err)
				}
				saveUsageCache(path, usageCache{})
			}
			for _, sample := range []struct {
				at      time.Time
				windows int
			}{{capture.Add(21 * time.Minute), 1}, {primaryReset.Add(time.Second), 0}} {
				at = sample.at
				list, err := app.listQuotaAccounts(t.Context(), tool, false)
				if err != nil || len(list.Accounts) != 1 {
					t.Fatalf("list=%+v, err=%v", list, err)
				}
				if row := list.Accounts[0]; len(row.Windows) != sample.windows || list.pick(false).Selected != nil {
					t.Fatalf("display fallback changed primary evidence or quota pick: %+v", row)
				}
				assertFallback(list.Accounts[0].StatuslineFallback)

				watch, err := app.localQuotaSnapshot(t.Context(), nil)
				if err != nil || len(watch.Accounts) != 1 {
					t.Fatalf("watch=%+v, err=%v", watch, err)
				}
				row := watch.Accounts[0]
				if row.Usage == nil || row.Usage.Windows == nil || len(row.Usage.Windows) != sample.windows ||
					row.Usage.Source != constants.UsageSourceLocal || row.Usage.Observation.TimeBasis != constants.UsageTimeBasisUnknown ||
					len(row.Forecasts) != 0 || row.State == constants.QuotaSampled {
					t.Fatalf("display fallback changed watch evidence: %+v", row)
				}
				assertFallback(row.Usage.StatuslineFallback)
				if sample.windows == 0 && row.Usage.ObservedAt != observed.Format(time.RFC3339) {
					t.Fatalf("fallback-only observation time=%q, want %v", row.Usage.ObservedAt, observed)
				}

				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
				if err != nil || len(items) != 1 || items[0].Usage == nil {
					t.Fatalf("cached inventory=%+v, err=%v", items, err)
				}
				assertFallback(items[0].Usage.StatuslineFallback)
				if sample.windows == 0 {
					t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
					t.Setenv(constants.QuotaPastWindowsEnv, "1")
					past, err := app.localQuotaSnapshot(t.Context(), nil)
					if err != nil || len(past.Accounts) != 1 || past.Accounts[0].Usage == nil || len(past.Accounts[0].Usage.Windows) != 1 ||
						past.Accounts[0].Usage.ObservedAt != capture.Add(20*time.Minute).Format(time.RFC3339) {
						t.Fatalf("elapsed primary borrowed the fallback time: %+v, %v", past, err)
					}
					assertFallback(past.Accounts[0].Usage.StatuslineFallback)
					t.Setenv(constants.ClaudeSharedQuotaEnv, "")
					t.Setenv(constants.QuotaPastWindowsEnv, "")
				}
			}
			ticks := make(chan time.Time)
			close(ticks)
			t.Setenv(constants.ClaudeStatuslineLineageEnv, "")
			code, output := captureStdout(t, func() int {
				return runLocalQuotaWatch(t.Context(), app, commonOpts{}, ticks, nil)
			})
			mustExit(t, constants.ExitOK, code, output)
			if !strings.Contains(output, "61%") || strings.Contains(output, "23%") {
				t.Fatalf("plain quota watch omitted the fallback or showed the elapsed period: %s", output)
			}
			code, output = captureStdout(t, func() int {
				return runLsRequest(t.Context(), app, commonOpts{}, lsRequest{target: constants.PlaceGroupAccount, cachedOnly: true})
			})
			mustExit(t, constants.ExitOK, code, output)
			if !strings.Contains(output, "61%") || strings.Contains(output, "23%") {
				t.Fatalf("plain account listing omitted the fallback or showed the elapsed period: %s", output)
			}
			code, output = captureStdout(t, func() int {
				return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, lsRequest{target: constants.PlaceGroupAccount, cachedOnly: true})
			})
			mustExit(t, constants.ExitOK, code, output)
			var listing lsReport
			if err := json.Unmarshal([]byte(output), &listing); err != nil || len(listing.Accounts) != 1 || listing.Accounts[0].Usage == nil || len(listing.Accounts[0].Usage.Windows) != 0 {
				t.Fatalf("JSON listing omitted the fallback or showed the elapsed period: %s, %v", output, err)
			}
			assertFallback(listing.Accounts[0].Usage.StatuslineFallback)
			t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
			wantReset := quotaPreviousPeriod{
				Window:     usagelimit.Window{ID: tc.omitted, Minutes: tc.minutes, UsedPercent: 61, ResetsAt: omittedReset},
				ObservedAt: observed,
			}
			t.Run("omitted reset after reopening", func(t *testing.T) {
				previousAt := at
				at = omittedReset
				t.Cleanup(func() { at = previousAt })
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
				if err != nil || len(items) != 1 || !slices.Equal(items[0].QuotaPreviousPeriods, []quotaPreviousPeriod{wantReset}) ||
					items[0].Usage != nil {
					t.Errorf("cached inventory lost the omitted window's elapsed reset: %+v, %v", items, err)
				}
				watch, err := app.localQuotaSnapshot(t.Context(), nil)
				watch.addPreviousClaudePeriods(nil, false, false)
				if err != nil || len(watch.Accounts) != 1 || !slices.Equal(watch.Accounts[0].QuotaPreviousPeriods, []quotaPreviousPeriod{wantReset}) ||
					watch.Accounts[0].Usage != nil || len(watch.Accounts[0].Forecasts) != 0 {
					t.Errorf("local watch lost or promoted the omitted window's elapsed reset: %+v, %v", watch, err)
				}
			})
			cache := usageCache{Entries: []usageEntry{{
				Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt, ObservedAt: at,
				Windows: []usagelimit.Window{{ID: tc.omitted, Minutes: tc.minutes, UsedPercent: 78, ResetsAt: omittedReset}},
			}}}
			at = capture.Add(21 * time.Minute)
			for _, invalid := range []struct {
				reset, responseAt time.Time
			}{
				{omittedReset.Add(time.Minute), at},
				{omittedReset, observed.Add(-time.Second)},
			} {
				entry := cache.Entries[0]
				entry.Windows = slices.Clone(entry.Windows)
				entry.Windows[0].ResetsAt = invalid.reset
				if invalid.responseAt.Before(observed) {
					_, minutes := claudeQuotaPeriod(tc.primary)
					entry.Windows = append(entry.Windows, usagelimit.Window{
						ID: tc.primary, Minutes: minutes, ResetsAt: primaryReset, UsedPercent: 79,
					})
				}
				entry.ObservedAt = invalid.responseAt
				entry.recordClaudeReceipt(invalid.responseAt, invalid.responseAt)
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
				list, err := app.listQuotaAccounts(t.Context(), tool, false)
				if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 ||
					list.Accounts[0].Windows[0].ID != tc.primary || list.Accounts[0].Windows[0].UsedPercent != 23 {
					t.Fatalf("inapplicable provider evidence displaced the current sibling: %+v, %v", list, err)
				}
				assertFallback(list.Accounts[0].StatuslineFallback)
			}
			at = primaryReset.Add(time.Second)
			cache.Entries[0].recordClaudeReceipt(at, at)
			saveUsageCache(app.Paths.UsageCacheFile(), cache)
			list, err := app.listQuotaAccounts(t.Context(), tool, false)
			if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 ||
				list.Accounts[0].Windows[0].UsedPercent != 78 || list.Accounts[0].StatuslineFallback != nil {
				t.Fatalf("fallback replaced selected provider period: %+v, %v", list, err)
			}
			at = at.Add(11 * time.Minute)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				body := fmt.Sprintf(`{%q:{"utilization":49,"resets_at":%q}}`, tc.primary, omittedReset.Format(time.RFC3339))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			code, output = captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
			})
			mustExit(t, constants.ExitOK, code, output)
			var baseline, report quotaSnapshot
			decoder := json.NewDecoder(strings.NewReader(output))
			if err := decoder.Decode(&baseline); err != nil || baseline.Phase != constants.QuotaPhaseBaseline {
				t.Fatalf("watch omitted the baseline: %v, %s", err, output)
			}
			if err := decoder.Decode(&report); err != nil || report.Phase != constants.QuotaPhaseComplete || len(report.Accounts) != 1 ||
				report.Accounts[0].Usage == nil || len(report.Accounts[0].Usage.Windows) != 1 ||
				report.Accounts[0].Usage.Windows[0].ID != tc.primary || len(report.Accounts[0].Forecasts) != 1 ||
				report.Accounts[0].Forecasts[0].ID != tc.primary {
				t.Fatalf("provider watch mixed display fallback into evidence: %v, %s", err, output)
			}
			assertFallback(report.Accounts[0].Usage.StatuslineFallback)
			history, err := loadQuotaHistory(app.quotaHistoryFile())
			if err != nil || len(history.Samples) != 1 || history.Samples[0].Window.ID != tc.primary {
				t.Fatalf("provider history mixed display fallback into samples: %+v, %v", history.Samples, err)
			}
			at = at.Add(11 * time.Minute)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				at = omittedReset
				body := fmt.Sprintf(`{%q:{"utilization":52,"resets_at":%q}}`, tc.primary, at.Add(time.Hour).Format(time.RFC3339))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			code, output = captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
			})
			mustExit(t, constants.ExitOK, code, output)
			decoder = json.NewDecoder(strings.NewReader(output))
			baseline, report = quotaSnapshot{}, quotaSnapshot{}
			if err := decoder.Decode(&baseline); err != nil || len(baseline.Accounts) != 1 || baseline.Accounts[0].Usage == nil {
				t.Fatalf("cross-reset baseline: %v, %s", err, output)
			}
			assertFallback(baseline.Accounts[0].Usage.StatuslineFallback)
			if err := decoder.Decode(&report); err != nil || len(report.Accounts) != 1 ||
				report.Accounts[0].Usage == nil || report.Accounts[0].Usage.StatuslineFallback != nil {
				t.Fatalf("complete watch published a window after reset: %v, %s", err, output)
			}
			at = omittedReset.Add(time.Second)
			watch, err := app.localQuotaSnapshot(t.Context(), nil)
			if err != nil || len(watch.Accounts) != 1 || watch.Accounts[0].Usage == nil || watch.Accounts[0].Usage.StatuslineFallback != nil {
				t.Fatalf("elapsed fallback survived: %+v, %v", watch, err)
			}
			savedPeriod := quotaHistorySample{
				Tool: tool, Account: "main", AccountGeneration: accountGeneration(acc.CapturedAt),
				Sample: usagelimit.Sample{At: observed, Window: usagelimit.Window{
					ID: tc.omitted, Minutes: tc.minutes, UsedPercent: 43, ResetsAt: omittedReset,
				}},
			}
			fixture := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{savedPeriod}}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &fixture, omittedReset); err != nil {
				t.Fatal(err)
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{})
			beforeReset := omittedReset.Add(-time.Second)
			at = beforeReset
			items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
			if err != nil || len(items) != 1 || items[0].Usage == nil || len(items[0].QuotaPreviousPeriods) != 0 {
				t.Fatalf("cached inventory did not start with the open callback: %+v, %v", items, err)
			}
			assertFallback(items[0].Usage.StatuslineFallback)
			clockReads := 0
			app.Now = func() time.Time {
				clockReads++
				if clockReads <= 2 {
					return beforeReset
				}
				return omittedReset
			}
			code, output = captureStdout(t, func() int {
				return runLsAccountWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, true)
			})
			mustExit(t, constants.ExitOK, code, output)
			var listed lsReport
			if err := json.Unmarshal([]byte(output), &listed); err != nil || len(listed.Accounts) != 1 ||
				listed.Accounts[0].Usage != nil && listed.Accounts[0].Usage.StatuslineFallback != nil ||
				!slices.Equal(listed.Accounts[0].QuotaPreviousPeriods, []quotaPreviousPeriod{{Window: savedPeriod.Window, ObservedAt: savedPeriod.At}}) {
				t.Fatalf("listing published the expired callback or lost the saved period: %v, %s", err, output)
			}
			if readFile(t, record) != saved {
				t.Fatal("quota display modified the owned statusline record")
			}
			t.Run("later callback still omits the reset", func(t *testing.T) {
				at = omittedReset.Add(time.Minute)
				if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput([]byte(`{"rate_limits":{`+primary+`}}`)), at, destination); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(record, at, at); err != nil {
					t.Fatal(err)
				}
				reading, ok := (claudeadapter.Claude{}).LocalStatuslineUsage(dir, acc.ClaudeIdentityDigest, acc.CapturedAt, at)
				want := []claudeadapter.StatuslineObservation{{Window: wantReset.Window, RecordedAt: observed}}
				if !ok || !slices.Equal(reading.ElapsedOmissions, want) {
					t.Fatalf("later partial callback discarded the elapsed reset: %+v, %t", reading, ok)
				}
			})
		})
	}
}

func TestClaudeStatuslineFallbackOnlyAtWatchPublication(t *testing.T) {
	reset := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)
	usage := (&usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
		statuslineFallback: &statuslineFallback{
			Window:        usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 61, ResetsAt: reset},
			ObservedAt:    reset.Add(-time.Hour),
			PriorCallback: true,
		},
	}).report()
	if parts := usage.statuslineParts(reset); len(parts) != 0 {
		t.Fatalf("text exposed an expired percentage: %+v", parts)
	}
	ticks := make(chan time.Time)
	close(ticks)
	code, output := captureStdout(t, func() int {
		return runQuotaStream(t.Context(), commonOpts{Format: formatJSON}, ticks, nil, nil, false,
			func(func(quotaSnapshot) error) (quotaSnapshot, error) {
				return quotaSnapshot{ObservedAt: reset, Accounts: []quotaAccount{{Usage: usage}}}, nil
			})
	})
	mustExit(t, constants.ExitOK, code, output)
	var report quotaSnapshot
	if err := json.Unmarshal([]byte(output), &report); err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage != nil {
		t.Fatalf("fallback-only watch evidence survived its reset: %v, %s", err, output)
	}
}
