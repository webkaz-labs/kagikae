package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestClaudeVerifiedSiblingAcrossQuotaReads(t *testing.T) {
	chdirTemp(t)
	t.Run("legacy singular cache", func(t *testing.T) {
		const tool, name = constants.ToolClaude, "main"
		app := testApp(t, nil)
		start := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
		app.Now = func() time.Time { return start }
		saveQuotaWatchClaudeCapture(t, app, name, account.SecretRef(tool, name, credentialArtifactName(tool)))
		app.Now = func() time.Time { return start.Add(time.Minute) }
		writeFile(t, app.Paths.UsageCacheFile(), `{
			"schema_version": 1,
			"entries": [{
				"tool": "claude", "account": "main", "origin": "remote",
				"observed_at": "2026-06-11T01:23:47Z",
				"captured_at": "2026-06-11T01:23:45Z",
				"response_at": "2026-06-11T01:23:48Z",
				"snapshot_at": "2026-06-11T01:23:49Z",
				"windows": [{"id":"five_hour","minutes":300,"used_percent":14,"resets_at":"2026-06-11T05:23:45Z"}],
				"claude_capture_verified": true,
				"claude_previous_period": {
					"window": {"id":"seven_day","minutes":10080,"used_percent":41,"resets_at":"2026-06-17T01:23:45Z"},
					"observed_at": "2026-06-11T01:23:46Z",
					"captured_at": "2026-06-11T01:23:45Z"
				}
			}]
		}`)
		items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), true, false)
		want := quotaPreviousPeriod{
			Window:     usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41, ResetsAt: start.Add(6 * 24 * time.Hour)},
			ObservedAt: start.Add(time.Second),
		}
		if err != nil || len(items) != 1 || items[0].Usage == nil || usagelimit.Format(items[0].Usage.Windows) != "5h 14%" ||
			!slices.Equal(items[0].QuotaPreviousPeriods, []quotaPreviousPeriod{want}) {
			t.Fatalf("legacy singular cache projection = %+v, err=%v", items, err)
		}
	})
	for _, firstReader := range []string{"listing", "watch"} {
		t.Run(firstReader, func(t *testing.T) {
			const tool, name = constants.ToolClaude, "main"
			app := testApp(t, nil)
			start := app.Now()
			now := start
			app.Now = func() time.Time { return now }
			ref := account.SecretRef(tool, name, credentialArtifactName(tool))
			saveQuotaWatchClaudeCapture(t, app, name, ref)
			if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary))); err != nil {
				t.Fatal(err)
			}
			five, weekly := start.Add(4*time.Hour), start.Add(6*24*time.Hour)
			want := quotaPreviousPeriod{Window: usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41, ResetsAt: weekly}, ObservedAt: start.Add(time.Second)}
			body := fmt.Sprintf(`{"five_hour":{"utilization":14,"resets_at":%q},"seven_day":{"utilization":41,"resets_at":%q}}`, five.Format(time.RFC3339), weekly.Format(time.RFC3339))
			calls := 0
			advance := time.Second
			status := http.StatusOK
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				now = now.Add(advance)
				if req.Method != http.MethodGet || !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
					t.Error("wrong saved-capture GET boundary")
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			list := func(app *App, cachedOnly bool) accountItem {
				t.Helper()
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), cachedOnly, false)
				if err != nil || len(items) != 1 {
					t.Fatalf("account listing rows=%d error=%v", len(items), err)
				}
				return items[0]
			}
			collector := newQuotaCollector(app)
			read := func(samples ...quotaHistorySample) (accountItem, []quotaHistorySample) {
				t.Helper()
				if firstReader == "listing" {
					return list(app, false), nil
				}
				report, points, err := collector.tickWithUsage(t.Context(), true, nil)
				if err != nil || len(report.Accounts) != 1 {
					t.Fatalf("watch rows=%d error=%v", len(report.Accounts), err)
				}
				report.addPreviousClaudePeriods(samples, false, true)
				row := report.Accounts[0]
				return accountItem{Usage: row.Usage, QuotaPreviousPeriods: row.QuotaPreviousPeriods, QuotaGeneration: row.QuotaGeneration}, points
			}
			first, _ := read()
			if first.Usage == nil || usagelimit.Format(first.Usage.Windows) != "5h 14% · 7d 41%" || len(first.QuotaPreviousPeriods) != 0 {
				t.Fatalf("first response = %+v", first)
			}
			advance = 0
			check := func(row accountItem) {
				t.Helper()
				if row.Usage == nil || usagelimit.Format(row.Usage.Windows) != "5h 18%" || row.Usage.StatuslineFallback != nil ||
					!slices.Equal(row.QuotaPreviousPeriods, []quotaPreviousPeriod{want}) || row.QuotaGeneration != accountGeneration(start) {
					t.Errorf("partial response lost or promoted the verified sibling: usage=%+v previous=%+v generation=%q", row.Usage, row.QuotaPreviousPeriods, row.QuotaGeneration)
				}
			}
			body = quotaResponse(tool, 18, five, false)
			for range 2 {
				now = now.Add(usageReadingTTL)
				partial, points := read()
				check(partial)
				for _, p := range points {
					if p.Window.ID != constants.UsageWindowFiveHour {
						t.Fatalf("retained sibling entered history: %+v", p)
					}
				}
			}
			if calls != 3 {
				t.Fatalf("%d GETs, want 3", calls)
			}
			if _, err := os.Stat(app.quotaHistoryFile()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("restart fixture unexpectedly has quota history: %v", err)
			}
			reopened := testAppAtHome(app.Env.Home, nil)
			reopened.Now = app.Now
			check(list(reopened, true))
			ticks := make(chan time.Time)
			close(ticks)
			code, raw := captureStdout(t, func() int {
				return runLocalQuotaWatch(t.Context(), reopened, commonOpts{Format: formatJSON}, ticks, nil)
			})
			var snapshot quotaSnapshot
			if code != constants.ExitOK || json.Unmarshal([]byte(raw), &snapshot) != nil || len(snapshot.Accounts) != 1 {
				t.Fatalf("request-free watch did not reopen the cache: %s", raw)
			}
			row := snapshot.Accounts[0]
			check(accountItem{Usage: row.Usage, QuotaPreviousPeriods: row.QuotaPreviousPeriods, QuotaGeneration: row.QuotaGeneration})
			if len(row.Forecasts) != 0 {
				t.Fatalf("request-free watch forecasted from the sibling: %+v", row.Forecasts)
			}
			now = now.Add(usageReadingTTL)
			local := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
			writeFile(t, local, fmt.Sprintf(`{"fiveHour":{"usedPercent":19,"resetsAt":%d}}`, five.Unix()))
			if err := os.Chtimes(local, now, now); err != nil {
				t.Fatal(err)
			}
			status = http.StatusServiceUnavailable
			afterFailure, _ := read()
			if afterFailure.Usage == nil || usagelimit.Format(afterFailure.Usage.Windows) != "5h 19%" ||
				!slices.Equal(afterFailure.QuotaPreviousPeriods, []quotaPreviousPeriod{want}) {
				t.Errorf("local priority or retained weekly window was lost: %+v", afterFailure)
			}
			if reopenedRow := list(reopened, true); !slices.Equal(reopenedRow.QuotaPreviousPeriods, []quotaPreviousPeriod{want}) {
				t.Errorf("local cache projection removed the retained weekly window: %+v", reopenedRow.QuotaPreviousPeriods)
			}
			now = now.Add(usageReadingTTL)
			writeFile(t, local, fmt.Sprintf(`{"fiveHour":{"usedPercent":20,"resetsAt":%d}}`, now.Add(-time.Second).Unix()))
			if err := os.Chtimes(local, now, now); err != nil {
				t.Fatal(err)
			}
			afterReset, _ := read()
			for _, projected := range []accountItem{afterReset, list(reopened, true)} {
				if projected.Usage != nil && len(projected.Usage.Windows) != 0 ||
					!slices.Equal(projected.QuotaPreviousPeriods, []quotaPreviousPeriod{want}) {
					t.Errorf("elapsed local evidence revived the primary or lost the sibling: %+v", projected)
				}
			}
			if err := os.Remove(local); err != nil {
				t.Fatal(err)
			}
			if firstReader == "listing" {
				now = now.Add(usageReadingTTL)
				callsBefore := calls
				read()
				read()
				if calls != callsBefore+1 {
					t.Fatalf("failed refresh after local file removal made %d requests, want 1", calls-callsBefore)
				}
			}
			status = http.StatusOK
			beforeExpiry := now
			now = weekly
			elapsed := list(reopened, true)
			if !slices.Equal(elapsed.QuotaPreviousPeriods, []quotaPreviousPeriod{want}) {
				t.Errorf("cache lost the original reset evidence: %+v", elapsed.QuotaPreviousPeriods)
			}
			_, text := captureStdout(t, func() int { printSubscriptionUsage([]accountItem{elapsed}, now, false, false); return 0 })
			if !strings.Contains(text, "quota window reset") || strings.Contains(text, "41%") {
				t.Errorf("expired sibling appeared as an open percentage: %s", text)
			}
			now = want.ObservedAt.Add(quotaHistoryRetention)
			if got := list(reopened, true).QuotaPreviousPeriods; len(got) != 0 {
				t.Fatalf("past-retention cache returned an expired sibling: %+v", got)
			}
			now = beforeExpiry
			priorPoint := quotaHistorySample{Tool: tool, Account: name, AccountGeneration: accountGeneration(start), Sample: usagelimit.Sample{At: want.ObservedAt, Window: want.Window}}
			history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{priorPoint}}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
				t.Fatal(err)
			}
			deadline := now.Add(usageReadingTTL + time.Second)
			advance = 2 * time.Second
			body = fmt.Sprintf(`{"five_hour":{"utilization":18,"resets_at":%q},"seven_day":{"utilization":42,"resets_at":%q}}`, five.Format(time.RFC3339), deadline.Format(time.RFC3339))
			resetReceipt := quotaPreviousPeriod{
				Window:     usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 42, ResetsAt: deadline},
				ObservedAt: now.Add(usageReadingTTL + advance),
			}
			for _, response := range []string{body, quotaResponse(tool, 18, five, false)} {
				body = response
				now = now.Add(usageReadingTTL)
				row, _ := read(priorPoint)
				for _, projected := range []accountItem{row, list(reopened, true)} {
					if projected.Usage == nil || usagelimit.Format(projected.Usage.Windows) != "5h 18%" ||
						!slices.Equal(projected.QuotaPreviousPeriods, []quotaPreviousPeriod{resetReceipt}) || projected.QuotaGeneration != accountGeneration(start) {
						t.Errorf("the explicit elapsed reset did not replace earlier weekly evidence: %+v", projected)
					}
				}
				advance = 0
			}
			ticks = make(chan time.Time)
			close(ticks)
			code, raw = captureStdout(t, func() int {
				return runLocalQuotaWatch(t.Context(), reopened, commonOpts{Format: formatJSON}, ticks, nil)
			})
			var watched quotaSnapshot
			if code != constants.ExitOK || json.Unmarshal([]byte(raw), &watched) != nil || len(watched.Accounts) != 1 ||
				!slices.Equal(watched.Accounts[0].QuotaPreviousPeriods, []quotaPreviousPeriod{resetReceipt}) {
				t.Fatalf("local watch did not emit the elapsed weekly reset: %s", raw)
			}
			code, raw = captureStdout(t, func() int {
				return runLsAccountWithUsage(t.Context(), reopened, commonOpts{Format: formatJSON}, true)
			})
			var listed lsReport
			if code != constants.ExitOK || json.Unmarshal([]byte(raw), &listed) != nil || len(listed.Accounts) != 1 ||
				!slices.Equal(listed.Accounts[0].QuotaPreviousPeriods, []quotaPreviousPeriod{resetReceipt}) {
				t.Fatalf("saved projection did not emit the elapsed weekly reset: %s", raw)
			}
			_, displayed := captureStdout(t, func() int {
				printSubscriptionUsage(listed.Accounts, now, false, false)
				return 0
			})
			if !strings.Contains(displayed, "quota window reset") || strings.Contains(displayed, "42%") {
				t.Fatalf("listing did not show the elapsed weekly reset without a percentage: %s", displayed)
			}
			now = now.Add(usageReadingTTL)
			saveQuotaWatchClaudeCapture(t, reopened, name, ref)
			if got := list(reopened, true).QuotaPreviousPeriods; len(got) != 0 {
				t.Fatalf("cache returned an earlier capture's history: %+v", got)
			}
			rowAfterCapture, _ := read()
			if rowAfterCapture.Usage == nil || usagelimit.Format(rowAfterCapture.Usage.Windows) != "5h 18%" || len(rowAfterCapture.QuotaPreviousPeriods) != 0 {
				t.Fatalf("first partial response in the new capture supplied a weekly reading: %+v", rowAfterCapture)
			}
			if firstReader == "listing" {
				previous := "5h 18%"
				for i, responseStatus := range []int{http.StatusOK, http.StatusServiceUnavailable} {
					now = now.Add(usageReadingTTL + time.Second)
					percent := 21 + i
					body = quotaResponse(tool, float64(percent), five, false)
					advance, status = -2*time.Second, responseStatus
					if rolledBack, _ := read(); rolledBack.Usage == nil || usagelimit.Format(rolledBack.Usage.Windows) != previous {
						t.Fatalf("listing accepted quota during a backward clock jump: %+v", rolledBack.Usage)
					}
					advance, status = 0, http.StatusOK
					now = now.Add(2 * time.Second)
					previous = fmt.Sprintf("5h %d%%", percent)
					if restored, _ := read(); restored.Usage == nil || usagelimit.Format(restored.Usage.Windows) != previous {
						t.Fatalf("future cooldown blocked a later valid observation: %+v", restored.Usage)
					}
				}
			}
		})
	}
}

func TestClaudeElapsedOnlyAcrossQuotaReads(t *testing.T) {
	chdirTemp(t)
	for _, firstReader := range []string{"listing", "watch"} {
		t.Run(firstReader, func(t *testing.T) {
			const tool, name = constants.ToolClaude, "main"
			app := testApp(t, nil)
			start := app.Now()
			now := start
			app.Now = func() time.Time { return now }
			ref := account.SecretRef(tool, name, credentialArtifactName(tool))
			saveQuotaWatchClaudeCapture(t, app, name, ref)
			if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary))); err != nil {
				t.Fatal(err)
			}
			five, weekly := start.Add(4*time.Hour), start.Add(6*24*time.Hour)
			response := func(fiveAt, weekAt time.Time) string {
				if fiveAt.IsZero() {
					return fmt.Sprintf(`{"seven_day":{"utilization":41,"resets_at":%q}}`, weekAt.Format(time.RFC3339))
				}
				return fmt.Sprintf(`{"five_hour":{"utilization":14,"resets_at":%q},"seven_day":{"utilization":41,"resets_at":%q}}`,
					fiveAt.Format(time.RFC3339), weekAt.Format(time.RFC3339))
			}
			body := response(five, weekly)
			status, calls := http.StatusOK, 0
			var advance time.Duration
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
					t.Error("wrong saved-capture GET boundary")
				}
				now = now.Add(advance)
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			opts := commonOpts{Format: formatJSON}
			list := func(app *App, cachedOnly bool) accountItem {
				t.Helper()
				code, raw := captureStdout(t, func() int {
					return runLsAccountWithUsage(t.Context(), app, opts, cachedOnly)
				})
				var report lsReport
				if code != constants.ExitOK || json.Unmarshal([]byte(raw), &report) != nil || len(report.Accounts) != 1 {
					t.Fatalf("account listing exit=%d: %s", code, raw)
				}
				return report.Accounts[0]
			}
			watch := func(app *App, localOnly bool) quotaAccount {
				t.Helper()
				ticks := make(chan time.Time)
				close(ticks)
				code, raw := captureStdout(t, func() int {
					if localOnly {
						return runLocalQuotaWatch(t.Context(), app, opts, ticks, nil)
					}
					return runQuotaWatchWithUsage(t.Context(), app, opts, ticks, quotaFlags{includeLocalUsage: true}, nil)
				})
				var report quotaSnapshot
				lines := strings.Split(strings.TrimSpace(raw), "\n")
				if code != constants.ExitOK || json.Unmarshal([]byte(lines[len(lines)-1]), &report) != nil || len(report.Accounts) != 1 {
					t.Fatalf("quota watch exit=%d: %s", code, raw)
				}
				return report.Accounts[0]
			}
			var lastWatch quotaAccount
			read := func() accountItem {
				t.Helper()
				if firstReader == "listing" {
					return list(app, false)
				}
				row := watch(app, false)
				lastWatch = row
				if row.Usage == nil && (row.State == constants.QuotaSampled || len(row.Forecasts) != 0 || row.SampledSnapshotAt != "" || row.RequestAuthentication != "") {
					t.Errorf("elapsed-only watch emitted response telemetry: %+v", row)
				}
				return accountItem{Usage: row.Usage, QuotaPreviousPeriods: row.QuotaPreviousPeriods, QuotaGeneration: row.QuotaGeneration}
			}
			if first := read(); first.Usage == nil || usagelimit.Format(first.Usage.Windows) != "5h 14% · 7d 41%" {
				t.Fatalf("first reading did not establish both windows: %+v", first)
			}
			reopened := testAppAtHome(app.Env.Home, nil)
			reopened.Now = app.Now
			check := func(row accountItem, want []quotaPreviousPeriod) {
				t.Helper()
				if row.Usage != nil || !slices.Equal(row.QuotaPreviousPeriods, want) || row.QuotaGeneration != accountGeneration(start) {
					t.Errorf("elapsed-only reading = %+v; want previous periods %+v and no current usage", row, want)
				}
			}
			checkReopened := func(want []quotaPreviousPeriod) {
				t.Helper()
				check(list(reopened, true), want)
				row := watch(reopened, true)
				check(accountItem{Usage: row.Usage, QuotaPreviousPeriods: row.QuotaPreviousPeriods, QuotaGeneration: row.QuotaGeneration}, want)
				if len(row.Forecasts) != 0 {
					t.Errorf("request-free watch forecast from reset evidence: %+v", row.Forecasts)
				}
			}
			historyBefore, err := readQuotaHistory(app.quotaHistoryFile(), now)
			if err != nil {
				t.Fatal(err)
			}
			now = now.Add(usageReadingTTL)
			body = response(time.Time{}, now)
			want := []quotaPreviousPeriod{
				{Window: usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 14, ResetsAt: five}, ObservedAt: start},
				{Window: usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41, ResetsAt: now}, ObservedAt: now},
			}
			check(read(), want)
			checkReopened(want)

			now = now.Add(usageReadingTTL)
			body, status = response(now, now), http.StatusServiceUnavailable
			check(read(), want)
			checkReopened(want)
			status, advance = http.StatusOK, -time.Second
			now = now.Add(usageReadingTTL)
			read()
			checkReopened(want)

			now = now.Add(time.Second)
			advance = 0
			fiveReset, weeklyReset := now.Add(-time.Second), now
			body = response(fiveReset, weeklyReset)
			want[0].Window.ResetsAt, want[0].ObservedAt = fiveReset, now
			want[1].Window.ResetsAt, want[1].ObservedAt = weeklyReset, now
			check(read(), want)
			if firstReader == "watch" {
				_, displayed := captureStdout(t, func() int {
					printQuotaSnapshot(quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{lastWatch}})
					return 0
				})
				if lastWatch.State != constants.QuotaWatchUnavailable || strings.Count(displayed, "quota window reset") != 2 ||
					strings.Contains(displayed, "request failed") || strings.Contains(displayed, "response received") {
					t.Errorf("verified elapsed-only response rendered an incorrect watch state: %s", displayed)
				}
			}
			checkReopened(want)
			code, raw := captureStdout(t, func() int {
				return runQuotaAccountView(t.Context(), reopened, opts, tool, true, false)
			})
			var pick quotaAccountPick
			if code != constants.ExitOK || json.Unmarshal([]byte(raw), &pick) != nil ||
				pick.Selected != nil || pick.Status != constants.QuotaPickNoEligibleAccount {
				t.Errorf("quota pick accepted an elapsed-only account: %s", raw)
			}
			restoreAt := now
			now = now.Add(-time.Second)
			read()
			now = restoreAt
			checkReopened(want)
			if calls != 5 {
				t.Errorf("made %d provider requests, want 5", calls)
			}
			historyAfter, err := readQuotaHistory(app.quotaHistoryFile(), now)
			if err != nil || !slices.Equal(historyAfter.Samples, historyBefore.Samples) {
				t.Errorf("elapsed-only responses affected the history: err=%v before=%+v after=%+v", err, historyBefore.Samples, historyAfter.Samples)
			}
			_, displayed := captureStdout(t, func() int {
				printSubscriptionUsage([]accountItem{list(reopened, true)}, now, false, false)
				return 0
			})
			if strings.Count(displayed, "quota window reset") != 2 || strings.Contains(displayed, "14%") || strings.Contains(displayed, "41%") {
				t.Errorf("listing did not show both resets without percentages: %s", displayed)
			}
			now = now.Add(usageReadingTTL)
			local := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
			localReset := now.Add(time.Minute)
			writeFile(t, local, fmt.Sprintf(`{"fiveHour":{"usedPercent":19,"resetsAt":%d}}`, localReset.Unix()))
			if err := os.Chtimes(local, now, now); err != nil {
				t.Fatal(err)
			}
			status = http.StatusServiceUnavailable
			localRow := read()
			if localRow.Usage == nil || usagelimit.Format(localRow.Usage.Windows) != "5h 19%" ||
				!slices.Equal(localRow.QuotaPreviousPeriods, want[1:]) {
				t.Errorf("local usage did not preserve the independent reset: %+v", localRow)
			}
			now = localReset
			checkReopened(want)

			saveQuotaWatchClaudeCapture(t, reopened, name, ref)
			if row := list(reopened, true); len(row.QuotaPreviousPeriods) != 0 {
				t.Errorf("new capture received previous capture's reset evidence: %+v", row)
			}
		})
	}
}

func TestClaudeElapsedOnlyCutsOffForecastHistoryAcrossCacheWrites(t *testing.T) {
	chdirTemp(t)
	const tool, name, failingName = constants.ToolClaude, "side", "main"
	app := testApp(t, map[string]string{constants.QuotaForecastTrendEnv: "1"})
	start := app.Now()
	now := start
	rollbackOnClockRead := 0
	clockReadsAfterResponse := -1
	app.Now = func() time.Time {
		if rollbackOnClockRead > 0 && clockReadsAfterResponse >= 0 {
			clockReadsAfterResponse++
			if clockReadsAfterResponse >= rollbackOnClockRead {
				return now.Add(-time.Second)
			}
		}
		return now
	}
	ref := account.SecretRef(tool, name, credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, name, ref)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary))); err != nil {
		t.Fatal(err)
	}
	reset := start.Add(2 * time.Hour)
	body := quotaResponse(tool, 30, reset, false)
	calls := 0
	failedCalls := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") == "Bearer "+quotaTokenCanary+"-main" {
			failedCalls++
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		calls++
		if req.Method != http.MethodGet || !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
			t.Error("wrong saved-capture GET boundary")
		}
		if rollbackOnClockRead > 0 {
			clockReadsAfterResponse = 0
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	opts := commonOpts{Format: formatJSON}
	watch := func() quotaAccount {
		t.Helper()
		ticks := make(chan time.Time)
		close(ticks)
		code, raw := captureStdout(t, func() int {
			return runQuotaWatchWithUsage(t.Context(), app, opts, ticks, quotaFlags{includeLocalUsage: true}, nil)
		})
		var report quotaSnapshot
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		if code != constants.ExitOK || json.Unmarshal([]byte(lines[len(lines)-1]), &report) != nil {
			t.Fatalf("quota watch exit=%d: %s", code, raw)
		}
		i := slices.IndexFunc(report.Accounts, func(row quotaAccount) bool { return row.Account == name })
		if i < 0 {
			t.Fatalf("quota watch omitted %s: %s", name, raw)
		}
		return report.Accounts[i]
	}
	if row := watch(); row.State != constants.QuotaSampled {
		t.Fatalf("first watch did not sample: %+v", row)
	}
	cutoff := start.Add(usageReadingTTL)
	now = cutoff
	body = fmt.Sprintf(`{"seven_day":{"utilization":41,"resets_at":%q}}`, cutoff.Format(time.RFC3339))
	if row := watch(); row.State == constants.QuotaSampled || len(row.QuotaPreviousPeriods) != 2 {
		t.Fatalf("elapsed-only watch did not establish the cutoff: %+v", row)
	}
	local := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
	writeFile(t, local, fmt.Sprintf(`{"fiveHour":{"usedPercent":31,"resetsAt":%d}}`, reset.Unix()))
	if err := os.Chtimes(local, cutoff.Add(-2*time.Second), cutoff.Add(-2*time.Second)); err != nil {
		t.Fatal(err)
	}
	list := func(cachedOnly bool) accountItem {
		t.Helper()
		code, raw := captureStdout(t, func() int { return runLsAccountWithUsage(t.Context(), app, opts, cachedOnly) })
		var report lsReport
		if code != constants.ExitOK || json.Unmarshal([]byte(raw), &report) != nil {
			t.Fatalf("account listing exit=%d: %s", code, raw)
		}
		i := slices.IndexFunc(report.Accounts, func(row accountItem) bool { return row.Account == name })
		if i < 0 {
			t.Fatalf("account listing omitted %s: %s", name, raw)
		}
		return report.Accounts[i]
	}
	now = cutoff.Add(-time.Second)
	body = fmt.Sprintf(`{"seven_day":{"utilization":92,"resets_at":%q}}`, now.Format(time.RFC3339))
	list(false)
	if calls != 2 {
		t.Errorf("listing made %d requests during rollback, want 2 total", calls)
	}
	now = cutoff.Add(time.Minute)
	if row := list(false); row.Usage == nil || usagelimit.Format(row.Usage.Windows) != "5h 31%" || len(row.QuotaPreviousPeriods) != 1 ||
		row.QuotaPreviousPeriods[0].Window.UsedPercent != 41 || !row.QuotaPreviousPeriods[0].ObservedAt.Equal(cutoff) {
		t.Errorf("local cache write lost the prior elapsed observation: %+v", row)
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	if entry, _ := cache.byAccount(tool, name); entry.Origin != constants.UsageOriginLocal {
		t.Fatalf("ordinary listing did not replace the provider entry with local usage: %+v", entry)
	}
	now = cutoff.Add(usageReadingTTL)
	firstFresh := now
	body = quotaResponse(tool, 40, reset, false)
	if row := watch(); row.State != constants.QuotaSampled || len(row.Forecasts) != 1 || len(row.Forecasts[0].Trend) != 0 {
		t.Errorf("restarted watch seeded history from before the cutoff: %+v", row)
	}
	now = now.Add(usageReadingTTL)
	body = quotaResponse(tool, 45, reset, false)
	wantTrend := []usagelimit.ForecastPoint{{ObservedAt: firstFresh, UsedPercent: 40}, {ObservedAt: now, UsedPercent: 45}}
	if row := watch(); row.State != constants.QuotaSampled || len(row.Forecasts) != 1 ||
		!slices.Equal(row.Forecasts[0].Trend, wantTrend) {
		t.Errorf("after the fresh overwrite, watch trend = %+v, want only %+v", row, wantTrend)
	}
	history, err := readQuotaHistory(app.quotaHistoryFile(), now)
	if err != nil || len(history.Samples) != 3 || !history.Samples[0].At.Equal(start) ||
		history.Samples[0].AccountGeneration != accountGeneration(start) {
		t.Errorf("cutoff modified stored historical samples: %+v, err=%v", history.Samples, err)
	}

	now = now.Add(usageReadingTTL)
	mixedAt := now
	body = fmt.Sprintf(`{"five_hour":{"utilization":50,"resets_at":%q},"seven_day":{"utilization":52,"resets_at":%q}}`,
		reset.Format(time.RFC3339), mixedAt.Format(time.RFC3339))
	wantWeekly := quotaPreviousPeriod{
		Window:     usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 52, ResetsAt: mixedAt},
		ObservedAt: mixedAt,
	}
	if row := watch(); row.State != constants.QuotaSampled || !slices.Equal(row.QuotaPreviousPeriods, []quotaPreviousPeriod{wantWeekly}) {
		t.Fatalf("mixed response did not establish the newer weekly observation: %+v", row)
	}
	now = mixedAt.Add(usageReadingTTL)
	body = fmt.Sprintf(`{"five_hour":{"utilization":60,"resets_at":%q},"seven_day":{"utilization":62,"resets_at":%q}}`,
		reset.Format(time.RFC3339), now.Format(time.RFC3339))
	originalCache := readFile(t, app.Paths.UsageCacheFile())
	cache, _ = loadUsageCache(app.Paths.UsageCacheFile())
	originalEntry, _ := cache.byAccount(tool, name)
	for _, tc := range []struct {
		boundary    string
		clockRead   int
		failedProbe bool
	}{
		{"collector snapshot time", 2, false},
		{"watch history time", 3, true},
	} {
		t.Run(tc.boundary, func(t *testing.T) {
			if tc.failedProbe {
				failingRef := account.SecretRef(tool, failingName, credentialArtifactName(tool))
				saveQuotaWatchClaudeCapture(t, app, failingName, failingRef)
				if err := testBackend(t, app).Set(t.Context(), failingRef, []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary+"-main"))); err != nil {
					t.Fatal(err)
				}
			}
			// The first read after the provider response is its receipt time.
			clockReadsAfterResponse = -1
			rollbackOnClockRead = tc.clockRead
			watchedAt := calls
			watch()
			rollbackOnClockRead = 0
			if calls != watchedAt+1 || clockReadsAfterResponse < tc.clockRead {
				t.Fatalf("watch did not reach the rollback: requests=%d clock reads=%d", calls-watchedAt, clockReadsAfterResponse)
			}
			if row := list(true); !slices.Equal(row.QuotaPreviousPeriods, []quotaPreviousPeriod{wantWeekly}) {
				t.Errorf("late watch rollback replaced the cached weekly observation: %+v", row.QuotaPreviousPeriods)
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			if tc.failedProbe {
				failed, found := cache.byAccount(tool, failingName)
				if failedCalls != 1 || !found || failed.ProbedAt == nil || !failed.ProbedAt.Equal(now) {
					t.Errorf("rollback lost the other account's failed request cooldown: calls=%d, probed_at=%v", failedCalls, failed.ProbedAt)
				}
			}
			entry, _ := cache.byAccount(tool, name)
			if !reflect.DeepEqual(entry, originalEntry) {
				t.Errorf("late watch rollback changed the usage cache")
				writeFile(t, app.Paths.UsageCacheFile(), originalCache)
			}
		})
	}

	now = mixedAt.Add(-usageReadingTTL / 2)
	if err := os.Chtimes(local, now, now); err != nil {
		t.Fatal(err)
	}
	body = fmt.Sprintf(`{"seven_day":{"utilization":92,"resets_at":%q}}`, now.Format(time.RFC3339))
	listedAt := calls
	list(false)
	list(false)
	if calls != listedAt {
		t.Errorf("listing made %d requests before its newer provider frontier", calls-listedAt)
	}
	now = mixedAt
	if row := list(true); !slices.Equal(row.QuotaPreviousPeriods, []quotaPreviousPeriod{wantWeekly}) {
		t.Errorf("listing rollback replaced the newer weekly observation: %+v", row.QuotaPreviousPeriods)
	}
}

func TestClaudeElapsedOnlyKeepsVerifiedFreshCacheDuringRollback(t *testing.T) {
	chdirTemp(t)
	const tool, name = constants.ToolClaude, "main"
	app := testApp(t, nil)
	start := app.Now()
	now := start
	app.Now = func() time.Time { return now }
	ref := account.SecretRef(tool, name, credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, name, ref)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary))); err != nil {
		t.Fatal(err)
	}
	reset := start.Add(2 * time.Hour)
	body := quotaResponse(tool, 30, reset, false)
	calls := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
			t.Error("wrong saved-capture GET boundary")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	now = start.Add(2 * time.Minute)
	if report, samples, err := newQuotaCollector(app).tickWithUsage(t.Context(), true, nil); err != nil ||
		len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaSampled || len(samples) != 1 {
		t.Fatalf("first watch did not establish the fresh reading: %+v, samples=%d, err=%v", report, len(samples), err)
	}
	path := app.Paths.UsageCacheFile()
	original := readFile(t, path)
	now = start.Add(time.Minute)
	local := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
	writeFile(t, local, fmt.Sprintf(`{"fiveHour":{"usedPercent":29,"resetsAt":%d}}`, reset.Unix()))
	if err := os.Chtimes(local, now, now); err != nil {
		t.Fatal(err)
	}
	body = fmt.Sprintf(`{"seven_day":{"utilization":61,"resets_at":%q}}`, now.Format(time.RFC3339))

	if _, samples, err := newQuotaCollector(app).tickWithUsage(t.Context(), true, nil); err != nil || len(samples) != 0 ||
		calls != 1 || readFile(t, path) != original {
		t.Errorf("rolled-back watch replaced the verified fresh cache: calls=%d, samples=%d, err=%v", calls, len(samples), err)
	}
	writeFile(t, path, original)
	callsBeforeListing := calls
	if _, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), false, false); err != nil ||
		calls != callsBeforeListing || readFile(t, path) != original {
		t.Errorf("rolled-back listing replaced the verified fresh cache: calls=%d, err=%v", calls, err)
	}
}

func TestCachedOverviewProjectsBoundedHistoryWithoutSampling(t *testing.T) {
	chdirTemp(t)
	env := map[string]string{constants.QuotaOverviewHistoryEnv: "1"}
	app := testApp(t, env)
	start := app.Now().UTC()
	quotaTestAccount(t, app, "claude", "main", "")
	quotaTestAccount(t, app, "claude", "side", "side")
	reset := start.Add(3 * time.Hour)
	now := start.Add(60 * time.Minute)
	app.Now = func() time.Time { return now }
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for i := range 3 {
		point := quotaHistorySample{
			Tool: "claude", Account: "main", AccountGeneration: accountGeneration(start),
			Sample: usagelimit.Sample{At: start.Add(time.Duration(1+11*i) * time.Minute), Window: usagelimit.Window{
				ID: "five_hour", Minutes: 300, UsedPercent: float64(30 + 10*i), ResetsAt: reset.Add(time.Duration(i) * 300 * time.Millisecond),
			}},
		}
		history.Samples = append(history.Samples, point)
		point.Account, point.AccountGeneration = "side", accountGeneration(start.Add(-time.Hour))
		history.Samples = append(history.Samples, point)
	}
	if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
		t.Fatal(err)
	}
	original := readFile(t, app.quotaHistoryFile())
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, "claude", app.readState(), true, false)
	if err != nil || len(items) != 2 || len(items[0].QuotaHistory) != 1 || len(items[1].QuotaHistory) != 0 || items[0].Usage != nil {
		t.Fatalf("cached overview mixed observed quota, generations, or history: %+v, %v", items, err)
	}
	f := items[0].QuotaHistory[0]
	last := history.Samples[4]
	wantPrevious := []quotaPreviousPeriod{{Window: last.Window, ObservedAt: last.At}}
	if !slices.Equal(items[0].QuotaPreviousPeriods, wantPrevious) || items[1].QuotaPreviousPeriods == nil || len(items[1].QuotaPreviousPeriods) != 0 {
		t.Fatalf("cached overview lost or misattributed the previous period: %+v", items)
	}
	if items[0].QuotaGeneration != accountGeneration(start) || items[1].QuotaGeneration != accountGeneration(start) {
		t.Fatal("the overview needs the current registration even for an account with no history")
	}
	app.usageClient = nil
	refreshed, _, _, err := buildAccountItemsWithUsage(t.Context(), app, "claude", app.readState(), false, false)
	if err != nil || len(refreshed) != 2 || refreshed[0].QuotaGeneration != items[0].QuotaGeneration ||
		refreshed[1].QuotaGeneration != items[1].QuotaGeneration || len(refreshed[0].QuotaHistory) != 0 ||
		!slices.Equal(refreshed[0].QuotaPreviousPeriods, wantPrevious) {
		t.Fatalf("manual refresh lost the registration or projected cached-only history: %+v, %v", refreshed, err)
	}
	if _, err := app.mutateState(func(st *state.State) { st.Active[constants.ToolClaude] = "main" }); err != nil {
		t.Fatal(err)
	}
	for _, listing := range []struct {
		name string
		run  func() int
	}{
		{"kae", func() int { return runStatus(t.Context(), app, commonOpts{}) }},
		{"kae accounts", func() int { return runAccounts(t.Context(), app, commonOpts{}) }},
	} {
		code, output := captureStdout(t, listing.run)
		usage := strings.SplitN(output, "Subscription usage:", 2)
		if code != constants.ExitOK || len(usage) != 2 || !strings.Contains(usage[1], "50% · previous reading") {
			t.Errorf("%s lost the previous reading with no SDK available: exit=%d output=%q", listing.name, code, output)
		}
	}
	if len(f.Trend) != 3 || f.State != constants.ForecastNumeric || f.SecondsToLimit == nil || !f.ResetsAt.Equal(reset) ||
		!f.LatestResetsAt.Equal(reset.Add(600*time.Millisecond)) {
		t.Fatalf("expected three dated observations and an estimate bounded by the first reset: %+v", f)
	}
	ticks := make(chan time.Time)
	close(ticks)
	code, raw := captureStdout(t, func() int {
		return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil)
	})
	var snapshot quotaSnapshot
	if code != constants.ExitOK || json.Unmarshal([]byte(raw), &snapshot) != nil || len(snapshot.Accounts) != 2 ||
		snapshot.Accounts[0].QuotaGeneration != items[0].QuotaGeneration ||
		snapshot.Accounts[1].QuotaGeneration != items[1].QuotaGeneration ||
		len(snapshot.Accounts[0].QuotaHistory) != 1 || len(snapshot.Accounts[1].QuotaHistory) != 0 || len(snapshot.Accounts[0].Forecasts) != 0 ||
		!slices.Equal(snapshot.Accounts[0].QuotaPreviousPeriods, wantPrevious) ||
		snapshot.Accounts[1].QuotaPreviousPeriods == nil || len(snapshot.Accounts[1].QuotaPreviousPeriods) != 0 || snapshot.Accounts[0].Usage != nil {
		t.Fatalf("local watch promoted history into a live forecast or missed it: %s", raw)
	}
	if readFile(t, app.quotaHistoryFile()) != original {
		t.Fatal("read-only projections rewrote quota history")
	}
	code, raw = captureStdout(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	})
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if code != constants.ExitOK || json.Unmarshal([]byte(lines[len(lines)-1]), &snapshot) != nil ||
		len(snapshot.Accounts) != 2 || !slices.Equal(snapshot.Accounts[0].QuotaPreviousPeriods, wantPrevious) ||
		snapshot.Accounts[0].Usage != nil || len(snapshot.Accounts[0].Forecasts) != 0 {
		t.Fatalf("provider watch lost or promoted the supplemental period: %s", raw)
	}
	env[constants.QuotaRefreshProjectionEnv] = "1"
	env[constants.QuotaRefreshGapsEnv] = "1"
	for _, entry := range []struct {
		name string
		run  func() int
	}{
		{"saved inventory", func() int { return runLsAccountWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, true) }},
		{"accounts", func() int { return runAccounts(t.Context(), app, commonOpts{Format: formatJSON}) }},
		{"quota list", func() int {
			return runQuotaAccountView(t.Context(), app, commonOpts{Format: formatJSON}, "claude", false, false)
		}},
		{"provider watch refresh", func() int {
			ready := make(chan struct{}, 1)
			ready <- struct{}{}
			close(ready)
			return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, make(chan time.Time),
				quotaFlags{includeLocalUsage: true}, &quotaRefreshInput{ready: ready})
		}},
	} {
		t.Run(entry.name, func(t *testing.T) {
			code, raw := captureStdout(t, entry.run)
			payload := strings.TrimSpace(raw)
			refresh := entry.name == "provider watch refresh"
			if refresh {
				payload = payload[strings.LastIndexByte(payload, '\n')+1:]
			}
			var report struct {
				accountsReport
				RefreshProjection bool `json:"refresh_projection"`
			}
			if code != constants.ExitOK || json.Unmarshal([]byte(payload), &report) != nil || len(report.Accounts) != 2 ||
				report.RefreshProjection != refresh ||
				!slices.Equal(report.Accounts[0].QuotaPreviousPeriods, wantPrevious) ||
				report.Accounts[1].QuotaPreviousPeriods == nil || len(report.Accounts[1].QuotaPreviousPeriods) != 0 {
				t.Fatalf("projection lost the history selection or omitted the explicit empty result for a recaptured account: %s", raw)
			}
		})
	}
	_, picked := captureStdout(t, func() int {
		return runQuotaAccountView(t.Context(), app, commonOpts{Format: formatJSON}, "claude", true, true)
	})
	if strings.Contains(picked, `"quota_previous_periods"`) {
		t.Fatalf("display evidence leaked into pick: %s", picked)
	}
	_, opened := captureStdout(t, func() int { printSubscriptionUsage(refreshed, now, false, false); return 0 })
	_, resetOutput := captureStdout(t, func() int {
		printSubscriptionUsage(refreshed, reset.Add(time.Minute), false, false)
		return 0
	})
	if !strings.Contains(opened, "50%") || strings.Contains(resetOutput, "50%") {
		t.Fatalf("the previous percentage should disappear at its reset: open %q reset %q", opened, resetOutput)
	}
}

func TestMissingPreviousClaudePeriodsDefersToCurrentEvidence(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 89, ResetsAt: now.Add(time.Hour)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 47, ResetsAt: now.Add(24 * time.Hour)}
	elapsed := short
	elapsed.ResetsAt = now.Add(-time.Minute)
	prior := [2]quotaPreviousPeriod{{Window: short, ObservedAt: now.Add(-time.Hour)}, {Window: weekly, ObservedAt: now.Add(-time.Hour)}}
	for _, tc := range []struct {
		name  string
		usage usageJSON
		want  []quotaPreviousPeriod
	}{
		{"weekly only", usageJSON{Windows: []usagelimit.Window{weekly}}, prior[:1]},
		{"statusline supplies the week", usageJSON{StatuslineFallback: &statuslineFallback{Window: weekly}}, prior[:1]},
		{"statusline fallback reset during refresh", usageJSON{StatuslineFallback: &statuslineFallback{
			Window: usagelimit.Window{ID: weekly.ID, ResetsAt: now}, PriorCallback: true, ObservedAt: now.Add(-time.Minute),
		}}, prior[:]},
		{"open short conflict with verified previous reading", usageJSON{Conflicts: []usagelimit.WindowConflict{{ID: short.ID, ResetsAt: short.ResetsAt}}}, prior[:]},
		{"open short conflict with a different reset", usageJSON{Conflicts: []usagelimit.WindowConflict{{ID: short.ID, ResetsAt: short.ResetsAt.Add(time.Hour)}}}, prior[1:]},
		{"known elapsed window", usageJSON{Windows: []usagelimit.Window{elapsed}}, prior[1:]},
		{"both present", usageJSON{Windows: []usagelimit.Window{short, weekly}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := missingPreviousClaudePeriods(prior, nil, &tc.usage, now, true, false); !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	conflicted := &usageJSON{Conflicts: []usagelimit.WindowConflict{{ID: short.ID, ResetsAt: short.ResetsAt}}}
	if got := missingPreviousClaudePeriods(prior, nil, conflicted, now, false, false); !slices.Equal(got, prior[1:]) {
		t.Fatalf("JSON must keep the conflict separate from the visible previous periods: %+v", got)
	}
	_, rendered := captureStdout(t, func() int {
		printSubscriptionUsage([]accountItem{{
			Tool: constants.ToolClaude, Account: "main", Usage: conflicted,
			QuotaPreviousPeriods: missingPreviousClaudePeriods(prior, nil, conflicted, now, true, false),
		}}, now, false, false)
		return 0
	})
	if !strings.Contains(rendered, "89% · previous reading") || strings.Contains(rendered, "Other windows") {
		t.Fatalf("the previous reading should fill the 5h cell once: %q", rendered)
	}
	for _, skew := range []time.Duration{-500 * time.Millisecond, 500 * time.Millisecond} {
		conflictReset := short.ResetsAt.Add(skew)
		conflicted.Conflicts[0].ResetsAt = conflictReset
		renderAt := short.ResetsAt
		if conflictReset.Before(renderAt) {
			renderAt = conflictReset
		}
		_, conflicts, previous := displayQuotaEvidence(conflicted, prior[:1], renderAt)
		parts := previousQuotaParts(previous, renderAt)
		if len(conflicts) != 0 || len(parts) != 1 || parts[0].Percent != "-" || !prior[0].Window.ResetsAt.Equal(short.ResetsAt) {
			t.Fatalf("skew=%s: a reset should replace both display readings without editing the receipt: %+v %+v", skew, conflicts, parts)
		}
	}
}

func TestPreviousClaudePeriodDoesNotReviveAnOlderReset(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	generation := accountGeneration(now.Add(-2 * time.Hour))
	sample := quotaHistorySample{Tool: constants.ToolClaude, Account: "main", AccountGeneration: generation, Sample: usagelimit.Sample{
		At: now.Add(-time.Hour), Window: usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 92, ResetsAt: now.Add(time.Hour)},
	}}
	newer := sample
	newer.At = now.Add(-time.Minute)
	newer.Window.ResetsAt = time.Time{}
	for _, tc := range []struct {
		name            string
		samples         []quotaHistorySample
		human, reversed bool
		historyReadable bool
		want            []quotaPreviousPeriod
	}{
		{"dated observation", []quotaHistorySample{sample}, false, false, true, []quotaPreviousPeriod{{Window: sample.Window, ObservedAt: sample.At}}},
		{"unknown reset omitted from text", []quotaHistorySample{sample, newer}, true, false, true, nil},
		{"unknown reset carries its observation in JSON", []quotaHistorySample{sample, newer}, false, false, true, []quotaPreviousPeriod{{Window: newer.Window, ObservedAt: newer.At}}},
		{"reconciled without a previous reading", nil, false, false, true, []quotaPreviousPeriod{}},
		{"unreadable history without a previous reading", nil, false, false, false, nil},
		{"clock reversed with reading unavailable", []quotaHistorySample{sample}, false, true, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaSnapshot{ObservedAt: now, clockReversed: tc.reversed, Accounts: []quotaAccount{{
				Tool: constants.ToolClaude, Account: "main", generation: generation, State: constants.QuotaWatchUnavailable,
			}}}
			report.addPreviousClaudePeriods(tc.samples, tc.human, tc.historyReadable)
			got := report.Accounts[0].QuotaPreviousPeriods
			if (got == nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("previous periods = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestNewerVerifiedHistorySupersedesClaudeReplay(t *testing.T) {
	chdirTemp(t)
	const tool, name = constants.ToolClaude, "main"
	start := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	replayAt := start.Add(3 * time.Second)
	five := start.Add(4 * time.Hour)
	weekly := start.Add(6 * 24 * time.Hour)
	generation := accountGeneration(start)
	point := func(at time.Time, id string, percent float64, reset time.Time) quotaHistorySample {
		return quotaHistorySample{Tool: tool, Account: name, AccountGeneration: generation, Sample: usagelimit.Sample{
			At: at, Window: usagelimit.Window{ID: id, Minutes: 300, UsedPercent: percent, ResetsAt: reset},
		}}
	}
	newer := point(replayAt.Add(time.Minute), constants.UsageWindowFiveHour, 50, five)
	superseding := quotaPreviousPeriod{Window: newer.Window, ObservedAt: newer.At, Supersedes: constants.UsageDeliveryCacheReplay}
	otherGeneration := newer
	otherGeneration.AccountGeneration = accountGeneration(start.Add(-time.Hour))
	var pickOutput string
	for i, tc := range []struct {
		name    string
		samples []quotaHistorySample
		want    []quotaPreviousPeriod
	}{
		{"newer verified point for the same reset", []quotaHistorySample{newer}, []quotaPreviousPeriod{superseding}},
		{"older point", []quotaHistorySample{point(replayAt.Add(-time.Second), constants.UsageWindowFiveHour, 50, five)}, []quotaPreviousPeriod{}},
		{"same observation", []quotaHistorySample{point(replayAt, constants.UsageWindowFiveHour, 49, five)}, []quotaPreviousPeriod{}},
		{"newer point with another reset", []quotaHistorySample{point(newer.At, constants.UsageWindowFiveHour, 50, five.Add(time.Hour))}, []quotaPreviousPeriod{}},
		{"newer unknown reset does not revive the older point", []quotaHistorySample{newer, point(newer.At.Add(time.Minute), constants.UsageWindowFiveHour, 51, time.Time{})}, []quotaPreviousPeriod{}},
		{"another registration", []quotaHistorySample{otherGeneration}, []quotaPreviousPeriod{}},
	} {
		full := i < 2
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = func() time.Time { return start }
			saveQuotaWatchClaudeCapture(t, app, name, account.SecretRef(tool, name, credentialArtifactName(tool)))
			now := start.Add(5 * time.Minute)
			app.Now = func() time.Time { return now }
			cache := fmt.Sprintf(`{
				"schema_version": 1,
				"entries": [{
					"tool": "claude", "account": "main", "origin": "remote",
					"observed_at": %[1]q, "captured_at": %[2]q, "response_at": %[1]q, "snapshot_at": %[1]q,
					"windows": [
						{"id":"five_hour","minutes":300,"used_percent":49,"resets_at":%[3]q},
						{"id":"seven_day","minutes":10080,"used_percent":41,"resets_at":%[4]q}
					],
					"claude_capture_verified": true
				}]
			}`, replayAt.Format(time.RFC3339), start.Format(time.RFC3339), five.Format(time.RFC3339), weekly.Format(time.RFC3339))
			store := func() {
				t.Helper()
				writeFile(t, app.Paths.UsageCacheFile(), cache)
				history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: tc.samples}
				if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
					t.Fatal(err)
				}
			}
			store()
			// Selection edges need one JSON ingress; the first two cases cover every surface.
			if !full {
				ctx := withStatuslineLineage(t.Context(), false)
				_, raw := captureStdout(t, func() int { return runLsAccountWithUsage(ctx, app, commonOpts{Format: formatJSON}, true) })
				var listed lsReport
				if json.Unmarshal([]byte(raw), &listed) != nil || len(listed.Accounts) != 1 || !slices.Equal(listed.Accounts[0].QuotaPreviousPeriods, tc.want) {
					t.Fatalf("listing previous, want %+v: %s", tc.want, raw)
				}
				return
			}
			rawHistory := readFile(t, app.quotaHistoryFile())
			run := func(format string) (listing, watch string) {
				t.Helper()
				ctx := withStatuslineLineage(t.Context(), format != formatJSON)
				_, listing = captureStdout(t, func() int { return runLsAccountWithUsage(ctx, app, commonOpts{Format: format}, true) })
				ticks := make(chan time.Time)
				close(ticks)
				_, watch = captureStdout(t, func() int { return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: format}, ticks, nil) })
				return listing, watch
			}
			checkJSON := func(want []quotaPreviousPeriod) {
				t.Helper()
				listingRaw, watchRaw := run(formatJSON)
				var listed lsReport
				var watched quotaSnapshot
				if json.Unmarshal([]byte(listingRaw), &listed) != nil || len(listed.Accounts) != 1 ||
					json.Unmarshal([]byte(watchRaw), &watched) != nil || len(watched.Accounts) != 1 {
					t.Fatalf("listing %s\nwatch %s", listingRaw, watchRaw)
				}
				if slices.ContainsFunc(watched.Accounts[0].Forecasts, func(f usagelimit.Forecast) bool { return f.State == constants.ForecastNumeric }) {
					t.Errorf("replay supplied a numeric forecast: %+v", watched.Accounts[0].Forecasts)
				}
				_, quotaListRaw := captureStdout(t, func() int {
					return runQuotaAccountView(t.Context(), app, commonOpts{Format: formatJSON}, tool, false, false)
				})
				var quotaList quotaAccountList
				if json.Unmarshal([]byte(quotaListRaw), &quotaList) != nil || len(quotaList.Accounts) != 1 {
					t.Fatalf("quota list %s", quotaListRaw)
				}
				// quota list keeps the replayed windows; only its previous periods gain the selection.
				listRow := quotaList.Accounts[0]
				if len(listRow.Windows) != 2 || listRow.Windows[0].UsedPercent != 49 || listRow.Delivery != constants.UsageDeliveryCacheReplay {
					t.Errorf("quota list changed the replayed measurement: %s", quotaListRaw)
				}
				if !slices.Equal(listRow.QuotaPreviousPeriods, want) {
					t.Errorf("quota list previous = %+v, want %+v", listRow.QuotaPreviousPeriods, want)
				}
				_, pickRaw := captureStdout(t, func() int {
					return runQuotaAccountView(t.Context(), app, commonOpts{Format: formatJSON}, tool, true, true)
				})
				if pickOutput == "" {
					pickOutput = pickRaw
				} else if pickRaw != pickOutput {
					t.Errorf("supersession changed the pick:\n%s\nwant\n%s", pickRaw, pickOutput)
				}
				for source, row := range map[string]accountItem{
					"listing": listed.Accounts[0],
					"watch":   {Usage: watched.Accounts[0].Usage, QuotaPreviousPeriods: watched.Accounts[0].QuotaPreviousPeriods},
				} {
					if row.Usage == nil || usagelimit.Format(row.Usage.Windows) != "5h 49% · 7d 41%" || row.Usage.Observation == nil ||
						row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay {
						t.Errorf("%s changed the replayed measurement: %+v", source, row.Usage)
					}
					if !slices.Equal(row.QuotaPreviousPeriods, want) {
						t.Errorf("%s previous = %+v, want %+v", source, row.QuotaPreviousPeriods, want)
					}
				}
			}
			checkJSON(tc.want)
			listingText, watchText := run("")
			for source, out := range map[string]string{"listing": listingText, "watch": watchText} {
				if !strings.Contains(out, "41%") {
					t.Errorf("%s lost the independent weekly window: %s", source, out)
				}
				if len(tc.want) != 0 {
					if strings.Contains(out, "49%") || !strings.Contains(out, "50% · previous reading") {
						t.Errorf("%s did not show the newer saved reading in the replay's place: %s", source, out)
					}
					if short := strings.Index(out, "5h 50%"); source == "watch" && (short < 0 || short > strings.Index(out, "7d 41%")) {
						t.Errorf("watch did not keep the five-hour window before the weekly window: %s", out)
					}
				} else if !strings.Contains(out, "49%") || strings.Contains(out, "50%") {
					t.Errorf("%s did not keep the replay: %s", source, out)
				}
			}
			if readFile(t, app.Paths.UsageCacheFile()) != cache || readFile(t, app.quotaHistoryFile()) != rawHistory {
				t.Error("projection changed the stored choice inputs")
			}
			// After a failed scheduled request, only the watch with local usage
			// keeps the replay and projects previous periods.
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			for mode, flags := range map[string]quotaFlags{"bare watch": {}, "watch with local usage": {includeLocalUsage: true}} {
				store()
				ticks := make(chan time.Time)
				close(ticks)
				_, raw := captureStdout(t, func() int {
					return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, flags, nil)
				})
				lines := strings.Split(strings.TrimSpace(raw), "\n")
				var watched quotaSnapshot
				if json.Unmarshal([]byte(lines[len(lines)-1]), &watched) != nil || len(watched.Accounts) != 1 {
					t.Fatalf("%s: %s", mode, raw)
				}
				row := watched.Accounts[0]
				if !flags.includeLocalUsage {
					// A bare watch neither replays the cache nor projects previous periods.
					if row.Usage != nil || len(row.QuotaPreviousPeriods) != 0 {
						t.Errorf("%s usage %+v previous %+v", mode, row.Usage, row.QuotaPreviousPeriods)
					}
					continue
				}
				if row.Usage == nil || usagelimit.Format(row.Usage.Windows) != "5h 49% · 7d 41%" || !slices.Equal(row.QuotaPreviousPeriods, tc.want) {
					t.Errorf("%s usage %+v previous %+v, want previous %+v", mode, row.Usage, row.QuotaPreviousPeriods, tc.want)
				}
			}
		})
	}
}

func TestClaudeReplaySupersessionKeepsCurrentEvidence(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	replayAt := now.Add(-time.Hour)
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 49, ResetsAt: now.Add(time.Hour)}
	saved := short
	saved.UsedPercent = 50
	newer := [2]quotaPreviousPeriod{{Window: saved, ObservedAt: now.Add(-time.Minute)}}
	replay := func(edit func(*usageJSON)) *usageJSON {
		u := &usageJSON{Windows: []usagelimit.Window{short}, Observation: &usageObservation{
			Delivery: constants.UsageDeliveryCacheReplay, ClaudeProviderReceivedAt: replayAt.Format(time.RFC3339Nano),
		}}
		if edit != nil {
			edit(u)
		}
		return u
	}
	for _, tc := range []struct {
		name           string
		usage          *usageJSON
		callbacks      []quotaPreviousPeriod
		periods        [2]quotaPreviousPeriod
		wantSuperseded bool
	}{
		{"saved provider observation", replay(nil), nil, newer, true},
		{"live response", replay(func(u *usageJSON) { u.Observation.Delivery = constants.UsageDeliveryRemoteResponse }), nil, newer, false},
		{"unattributed replay", replay(func(u *usageJSON) { u.Observation.ClaudeProviderReceivedAt = "" }), nil, newer, false},
		{"statusline window", replay(func(u *usageJSON) { u.windowRecordedAt = map[string]time.Time{short.ID: replayAt} }), nil, newer, false},
		{"conflicting callback", replay(func(u *usageJSON) {
			u.Conflicts = []usagelimit.WindowConflict{{ID: short.ID, ResetsAt: short.ResetsAt}}
		}), nil, newer, false},
		{"statusline fallback", replay(func(u *usageJSON) { u.StatuslineFallback = &statuslineFallback{Window: short} }), nil, newer, false},
		{"replayed window of another length", replay(func(u *usageJSON) { u.Windows[0].Minutes = 0 }), nil, newer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := missingPreviousClaudePeriods(tc.periods, tc.callbacks, tc.usage, now, true, true)
			if superseded := slices.ContainsFunc(got, func(p quotaPreviousPeriod) bool { return p.Supersedes != "" }); superseded != tc.wantSuperseded {
				t.Fatalf("previous = %+v, want supersession %v", got, tc.wantSuperseded)
			}
		})
	}
	elapsedWeek := quotaPreviousPeriod{
		Window:     usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41, ResetsAt: now.Add(-time.Hour)},
		ObservedAt: now.Add(-2 * time.Hour),
	}
	both := [2]quotaPreviousPeriod{newer[0], elapsedWeek}
	superseding := newer[0]
	superseding.Supersedes = constants.UsageDeliveryCacheReplay
	if got := missingPreviousClaudePeriods(both, nil, replay(nil), now, false, true); !slices.Equal(got, []quotaPreviousPeriod{superseding, elapsedWeek}) {
		t.Fatalf("JSON must list the superseding entry beside the missing sibling: %+v", got)
	}
}

func TestQuotaWatchTextKeepsWindowOrderAcrossSources(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 49, ResetsAt: now.Add(time.Hour)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 41, ResetsAt: now.Add(72 * time.Hour)}
	saved := short
	saved.UsedPercent = 50
	superseding := quotaPreviousPeriod{Window: saved, ObservedAt: now.Add(-time.Minute), Supersedes: constants.UsageDeliveryCacheReplay}
	elapsed := quotaPreviousPeriod{Window: usagelimit.Window{ID: short.ID, Minutes: 300, ResetsAt: now.Add(-time.Minute)}, ObservedAt: now.Add(-2 * time.Minute)}
	replay := &usageObservation{Delivery: constants.UsageDeliveryCacheReplay}
	for _, tc := range []struct {
		name     string
		usage    *usageJSON
		previous []quotaPreviousPeriod
		want     string
	}{
		{
			"replaced 5h before a current 7d", &usageJSON{Windows: []usagelimit.Window{short, weekly}, Observation: replay},
			[]quotaPreviousPeriod{superseding},
			"5h 50% · previous reading (1h0m) · 7d 41% (3d0h)",
		},
		{
			"replaced 5h before a statusline fallback 7d", &usageJSON{
				Windows: []usagelimit.Window{short}, Observation: replay,
				StatuslineFallback: &statuslineFallback{Window: weekly, ObservedAt: now.Add(-time.Minute)},
			},
			[]quotaPreviousPeriod{superseding},
			"5h 50% · previous reading (1h0m) · 7d 41% (3d0h)",
		},
		{
			"replaced 5h before a conflicted 7d", &usageJSON{
				Windows: []usagelimit.Window{short}, Observation: replay,
				Conflicts: []usagelimit.WindowConflict{{ID: weekly.ID, ResetsAt: weekly.ResetsAt}},
			},
			[]quotaPreviousPeriod{superseding},
			"5h 50% · previous reading (1h0m) · 7d - (3d0h)",
		},
		{
			"elapsed 5h before a current 7d", &usageJSON{Windows: []usagelimit.Window{weekly}},
			[]quotaPreviousPeriod{elapsed},
			"5h - (quota window reset) · 7d 41% (3d0h)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{{
				Tool: constants.ToolClaude, Account: "main", State: constants.QuotaCacheReplay,
				Usage: tc.usage, QuotaPreviousPeriods: tc.previous,
			}}}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			if !strings.Contains(out, "\n    "+tc.want+"\n") {
				t.Fatalf("watch text = %q, want usage line %q", out, tc.want)
			}
		})
	}
}

func TestOverviewHistoryStartsAtTheLastResetOrDecrease(t *testing.T) {
	last := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		priorReset time.Duration
		priorUsage float64
	}{
		{"different reset", -time.Hour, 10},
		{"same reset, usage dropped", 0, 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := usagelimit.Window{ID: "seven_day", Minutes: 10080, UsedPercent: 20, ResetsAt: last.Add(time.Hour * 2)}
			prior := w
			prior.ResetsAt = prior.ResetsAt.Add(tc.priorReset)
			prior.UsedPercent = tc.priorUsage
			f := historicalQuotaForecast("claude", []usagelimit.Sample{{At: last.Add(-10 * time.Minute), Window: prior}, {At: last, Window: w}})
			if len(f.Trend) != 1 || f.Trend[0].UsedPercent != 20 || f.SecondsToLimit != nil {
				t.Fatalf("joined observations across a reset or usage drop: %+v", f)
			}
		})
	}
}

func TestQuotaLocalResetDistinguishesClaudePrecisionFromRollover(t *testing.T) {
	reset := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		tool    string
		shift   time.Duration
		changed bool
	}{
		{"claude", -250 * time.Millisecond, false},
		{"claude", 900 * time.Millisecond, false},
		// 2026-12-16: a provider reset 1.002645 s after the statusline's.
		{"claude", 1002645 * time.Microsecond, false},
		{"claude", 1500*time.Millisecond + time.Microsecond, true},
		{"codex", 250 * time.Millisecond, true},
	} {
		w := usagelimit.Window{ID: "seven_day", Minutes: 10080, ResetsAt: reset}
		prior := w
		prior.ResetsAt = reset.Add(tc.shift)
		local := usageView{Delivery: constants.UsageDeliveryLocalFile, Windows: []usagelimit.Window{w}}
		cached := usageEntry{Tool: tc.tool, Origin: constants.UsageOriginRemote, Windows: []usagelimit.Window{prior}}
		if got := quotaLocalResetChanged(local, cached); got != tc.changed {
			t.Errorf("%s reset shift %s changed = %t, want %t", tc.tool, tc.shift, got, tc.changed)
		}
	}
}
