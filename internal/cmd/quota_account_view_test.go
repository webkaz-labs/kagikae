package cmd

import (
	"encoding/json"
	"fmt"
	"io"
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
		{"pick explained", []string{"--explain", "pick", "--tool", "claude", "--json"}},
		{"empty explanation", []string{"pick", "--tool", "codex", "--json", "--explain"}},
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
			case "pick", "pick explained":
				var report quotaAccountPick
				if err := json.Unmarshal([]byte(out), &report); err != nil {
					t.Fatal(err)
				}
				if report.Status != constants.QuotaPickSelected || report.Selected == nil || report.Selected.Account != "side" ||
					report.Selected.ReloginBy != wantReloginBy || report.MinRemainingPercent == nil || *report.MinRemainingPercent != 62.5 {
					t.Fatalf("invalid recommendation: %s", out)
				}
				if tc.name == "pick" {
					if strings.Contains(out, `"explanations"`) {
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
				if !strings.Contains(out, `"explanations": []`) {
					t.Fatalf("empty explanation: %s", out)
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
		{"pick", "--tool", "claude", "--explain"},
		{"list", "--tool", "claude", "--json", "--explain"},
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
	if _, err := formatClaudeStatusline(input, app.Now(), func() claudeadapter.StatuslineDestination {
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
		{"newer statusline supplies five-hour evidence", recorded.Add(-time.Second), constants.QuotaSourceClaudeStatusline, constants.UsageWindowFiveHour, 2},
		{"later provider response supplies weekly evidence only", recorded.Add(time.Second), constants.UsageOriginRemote, constants.UsageWindowSevenDay, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := usageCache{Entries: []usageEntry{{
				Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
				ObservedAt: recorded.Add(-2 * time.Second), ResponseAt: tc.responseAt, CapturedAt: captured.CapturedAt,
				Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 70, ResetsAt: time.Unix(reset, 0)}},
			}}}
			path := app.Paths.UsageCacheFile()
			saveUsageCache(path, cache)
			before := readFile(t, path)
			report, err := app.listQuotaAccounts(t.Context(), constants.ToolClaude)
			if err != nil || len(report.Accounts) != 2 {
				t.Fatalf("report=%+v err=%v", report, err)
			}
			row := report.Accounts[0]
			if row.Source != tc.wantSource || len(row.Windows) != tc.wantCount || row.Windows[0].ID != tc.wantWindow {
				t.Fatalf("wrong source or quota windows: %+v", row)
			}
			if after := readFile(t, path); after != before {
				t.Fatal("quota list overwrote the provider cache")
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
	report, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex)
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
		name         string
		used5, used7 float64
		at, reset7   time.Time
		credential   string
		minutes7     int
		wantStatus   string
		wantHeadroom float64
		wantReason   string
	}{
		{"alt", 0, 90, now, reset, "", 0, constants.QuotaAvailable, 10, "lower_headroom"},
		{"side", 30, 20, now, reset, "", 0, constants.QuotaAvailable, 70, "account_name_tiebreak"},
		{"main", 20, 30, now, reset, "", 0, constants.QuotaAvailable, 70, "selected"},
		{"stale", 0, 0, now.Add(-usageReadingTTL), reset, "", 0, constants.QuotaStale, 0, "stale"},
		{"blocked", 0, 0, now, reset, constants.CredentialStale, 0, constants.QuotaBlocked, 0, "blocked"},
		{"unknown", 0, 0, time.Time{}, reset, "", 0, constants.QuotaUnknown, 0, "unknown"},
		{"future", 0, 0, now.Add(time.Second), reset, "", 0, constants.QuotaUnknown, 0, "unknown"},
		{"elapsed", 0, 0, now, now, "", 0, constants.QuotaAvailable, 0, "missing_required_window"},
		{"no-reset", 0, 0, now, time.Time{}, "", 0, constants.QuotaAvailable, 0, "missing_reset"},
		{"wrong-duration", 0, 0, now, reset, "", 300, constants.QuotaAvailable, 0, "invalid_required_window"},
		{"exhausted", 100, 0, now, reset, "", 0, constants.QuotaAvailable, 0, "exhausted"},
	}
	for _, tc := range cases {
		windows := []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: tc.used5, ResetsAt: reset},
			{ID: constants.UsageWindowSevenDay, UsedPercent: tc.used7, ResetsAt: tc.reset7, Minutes: tc.minutes7},
		}
		view := usageView{ObservedAt: tc.at, Windows: windows, Delivery: constants.UsageDeliveryCacheReplay}
		acc := account.Account{Name: tc.name, CapturedAt: now.Add(-time.Hour)}
		view.cacheOrigin = constants.UsageOriginRemote
		row := newQuotaAccountView(acc, view, credentialState{State: tc.credential}, now)
		report.Accounts = append(report.Accounts, row)
	}
	pick := report.pick(true)
	if len(pick.Explanations) != len(cases) {
		t.Fatalf("want one explanation per row: %+v", pick)
	}
	for i, row := range pick.Explanations {
		tc := cases[i]
		if row.Account != tc.name || row.Status != tc.wantStatus || row.MinRemainingPercent != tc.wantHeadroom || row.Reason != tc.wantReason {
			t.Errorf("%s: account=%s status=%s headroom=%g reason=%s", tc.name, row.Account, row.Status, row.MinRemainingPercent, row.Reason)
		}
	}
	if pick.Selected == nil || pick.Selected.Account != "main" || *pick.MinRemainingPercent != 70 {
		t.Fatalf("want lexicographically first account with best headroom: %+v", pick)
	}
}

func TestClaudeStatuslineConflictAcrossQuotaViews(t *testing.T) {
	app := testApp(t, nil)
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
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
		summary, err := formatClaudeStatusline(input, at, destination)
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
		list, err := app.listQuotaAccounts(t.Context(), tool)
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
		if pick := list.pick(true); pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaStatuslineConflict {
			t.Fatalf("pick=%+v", pick)
		}
		watch, err := app.localQuotaSnapshot(t.Context(), nil)
		if err != nil || len(watch.Accounts) != 1 || watch.Accounts[0].Usage == nil || len(watch.Accounts[0].Usage.Conflicts) != 1 ||
			len(watch.Accounts[0].Forecasts) != 0 {
			t.Fatalf("watch=%+v err=%v", watch, err)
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
	provider := usageCache{Entries: []usageEntry{{
		Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt, ObservedAt: at.Add(-time.Second),
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 12, ResetsAt: reset}, {ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 20, ResetsAt: weeklyReset}},
	}}}
	key := toolAccount{tool, "main"}
	st, _ := app.loadState()
	views, _ := app.projectLocalReadings(t.Context(), []account.Account{acc}, st, at, &provider, nil, nil, claudeUsageOwned)
	if got := views[key]; got.Delivery != constants.UsageDeliveryCacheReplay || len(got.Windows) != 2 || got.Windows[0].UsedPercent != 12 || len(got.report().Conflicts) != 0 {
		t.Fatalf("provider adjustment lost: %+v", got)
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
	list, err := app.listQuotaAccounts(t.Context(), tool)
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
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("cached inventory: %+v %v", items, err)
	}
	checkFallback("cached inventory", items[0].Usage)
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
	if old == nil || old.Source != constants.UsageSourceLocal || len(old.Conflicts) != 1 || old.Conflicts[0].ID != constants.UsageWindowFiveHour ||
		len(old.Windows) != 1 || old.Windows[0].UsedPercent != 29 || old.StatuslineFallback != nil {
		t.Fatalf("old partial response displaced the local reading: %+v", old)
	}
	entry.ObservedAt, entry.ResponseAt = at.Add(-time.Minute), at.Add(-time.Minute)
	disk.upsert(entry)
	saveUsageCache(app.Paths.UsageCacheFile(), disk)
	nextReset := at.Add(5 * time.Hour)
	next := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":4,"resets_at":%d},"seven_day":{"used_percentage":29,"resets_at":%d}}}`, nextReset.Unix(), weeklyReset.Unix())
	if summary, err := formatClaudeStatusline(next, at, destination); err != nil || !strings.Contains(summary, "5h 4%") {
		t.Fatalf("new period: %q, %v", summary, err)
	}
	if err := os.Chtimes(record, at, at); err != nil {
		t.Fatal(err)
	}
	newPeriod, err := app.localQuotaSnapshot(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	updated := newPeriod.Accounts[0].Usage
	if updated == nil || len(updated.Windows) != 2 || updated.Windows[0].UsedPercent != 4 ||
		!updated.Windows[0].ResetsAt.Equal(nextReset) || updated.Windows[1].UsedPercent != 29 {
		t.Fatalf("prior provider period displaced the newer local reset: %+v", updated)
	}
}
