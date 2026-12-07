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
	views, _ := app.projectLocalReadings(t.Context(), []account.Account{acc}, st, at, &provider, nil, nil, claudeUsageOwned, nil)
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
		if _, err := formatClaudeStatusline(input, at, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	entry := usageEntry{
		Tool:       tool,
		Account:    name,
		Origin:     constants.UsageOriginRemote,
		CapturedAt: capturedAt,
		ObservedAt: receivedAt.Add(-time.Second),
		ResponseAt: receivedAt,
		SnapshotAt: receivedAt.Add(time.Second),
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
	list, err := app.listQuotaAccounts(t.Context(), tool)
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
	view.previousVerified = true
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
		{"future snapshot", func(e *usageEntry) { e.SnapshotAt = now.Add(time.Second) }},
		{"response still within freshness period", func(e *usageEntry) {
			e.ObservedAt = now.Add(-usageReadingTTL - time.Millisecond)
			e.ResponseAt = now.Add(-usageReadingTTL + time.Millisecond)
			e.SnapshotAt = e.ResponseAt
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
		if _, err := formatClaudeStatusline(input, at, destination); err != nil {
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
	if _, err := formatClaudeStatusline(input, localAt, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), localAt, localAt); err != nil {
		t.Fatal(err)
	}
	entry := usageEntry{
		Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: capturedAt,
		ObservedAt: providerAt.Add(-time.Second), ResponseAt: providerAt, SnapshotAt: providerAt.Add(time.Second),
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
	}{
		{name: "newer provider", replay: true},
		{name: "same percentage", replay: true, change: func(e *usageEntry) { e.Windows[1].UsedPercent = 97 }},
		{name: "newer local", change: func(e *usageEntry) {
			e.ObservedAt, e.ResponseAt = localAt.Add(-time.Minute), localAt.Add(-time.Second)
		}},
		{name: "same time", change: func(e *usageEntry) { e.ResponseAt, e.ObservedAt = localAt, localAt }},
		{name: "different reset", change: func(e *usageEntry) { e.Windows[1].ResetsAt = weeklyReset.Add(2 * time.Second) }},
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
			list, err := app.listQuotaAccounts(t.Context(), tool)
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
			observed := capture.Add(time.Minute + 123*time.Millisecond)
			record := filepath.Join(dir, "usage-exact.json")
			primary := fmt.Sprintf(`%q:{"used_percentage":22,"resets_at":%d}`, tc.primary, primaryReset.Unix())
			omitted := fmt.Sprintf(`%q:{"used_percentage":61,"resets_at":%d}`, tc.omitted, omittedReset.Unix())
			for _, frame := range []struct {
				windows string
				at      time.Time
			}{{primary + "," + omitted, observed}, {strings.Replace(primary, ":22,", ":23,", 1), capture.Add(20 * time.Minute)}} {
				summary, err := formatClaudeStatusline([]byte(`{"rate_limits":{`+frame.windows+`}}`), frame.at, destination)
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
			if tc.omitted == constants.UsageWindowSevenDay {
				cache := usageCache{Entries: []usageEntry{{
					Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt,
					ObservedAt: capture.Add(19 * time.Minute),
					Windows:    []usagelimit.Window{{ID: tc.omitted, Minutes: tc.minutes, UsedPercent: 78, ResetsAt: omittedReset}},
				}}}
				path := app.Paths.UsageCacheFile()
				saveUsageCache(path, cache)
				list, err := app.listQuotaAccounts(t.Context(), tool)
				if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 ||
					list.Accounts[0].Windows[0].UsedPercent != 23 || list.Accounts[0].StatuslineFallback != nil {
					t.Fatalf("new local five-hour reading revived superseded weekly evidence: %+v, %v", list, err)
				}
				legacyRecord := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, "main"), "usage-exact.json")
				writeFile(t, legacyRecord, fmt.Sprintf(`{"fiveHour":{"usedPercent":24,"resetsAt":%d}}`, primaryReset.Unix()))
				legacyAt := capture.Add(19*time.Minute + 30*time.Second)
				if err := os.Chtimes(legacyRecord, legacyAt, legacyAt); err != nil {
					t.Fatal(err)
				}
				list, err = app.listQuotaAccounts(t.Context(), tool)
				if err != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Windows) != 1 ||
					list.Accounts[0].Windows[0].UsedPercent != 23 || list.Accounts[0].StatuslineFallback != nil {
					t.Fatalf("legacy local projection hid the provider evidence: %+v, %v", list, err)
				}
				if err := os.Remove(legacyRecord); err != nil {
					t.Fatal(err)
				}
				saveUsageCache(path, usageCache{})
			}
			assertFallback := func(f *statuslineFallback) {
				t.Helper()
				if f == nil || !f.PriorCallback || f.ID != tc.omitted || f.Minutes != tc.minutes || f.UsedPercent != 61 ||
					!f.ResetsAt.Equal(omittedReset) || !f.ObservedAt.Equal(observed) {
					t.Fatalf("omitted period did not retain its original evidence: %+v", f)
				}
			}
			for _, sample := range []struct {
				at      time.Time
				windows int
			}{{capture.Add(21 * time.Minute), 1}, {primaryReset.Add(time.Second), 0}} {
				at = sample.at
				list, err := app.listQuotaAccounts(t.Context(), tool)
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
			t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
			cache := usageCache{Entries: []usageEntry{{
				Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt, ObservedAt: at,
				Windows: []usagelimit.Window{{ID: tc.omitted, Minutes: tc.minutes, UsedPercent: 78, ResetsAt: omittedReset}},
			}}}
			saveUsageCache(app.Paths.UsageCacheFile(), cache)
			list, err := app.listQuotaAccounts(t.Context(), tool)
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
			if readFile(t, record) != saved {
				t.Fatal("quota display modified the owned statusline record")
			}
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
