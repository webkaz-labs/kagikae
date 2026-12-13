package cmd

import (
	"cmp"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// A proven re-login continues the saved-login forecast chain only through a
// sample whose running watch carried it: the history alone cannot show that no
// in-memory barrier (a 401, a response without the window, a rejected body)
// lay between the earlier capture's last sample and the new capture's first.
func TestComparableQuotaSamplesCrossProvenReloginOnlyWhereCarried(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	earlier, current := base.Add(-time.Hour), base.Add(15*time.Minute)
	key := toolAccount{constants.ToolClaude, "main"}
	window := quotaWindowKey{constants.UsageWindowFiveHour, 300}
	reset := base.Add(5 * time.Hour)
	lineage := quotaGenerations{
		accountGeneration(earlier): {capturedAt: earlier, successor: current},
		accountGeneration(current): {capturedAt: current},
	}
	sample := func(capture time.Time, at time.Duration, used float64) quotaHistorySample {
		return quotaHistorySample{
			Tool: constants.QuotaTool(key.tool), Account: key.account, AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeSaved,
			Sample: usagelimit.Sample{At: base.Add(at), Window: usagelimit.Window{ID: window.id, Minutes: window.minutes, UsedPercent: used, ResetsAt: reset}},
		}
	}
	for _, tc := range []struct {
		name    string
		change  func([]quotaHistorySample)
		lineage quotaGenerations
		want    int
	}{
		{name: "carried across the re-login", lineage: lineage, want: 3},
		{name: "no carried chain", lineage: lineage, change: func(h []quotaHistorySample) { h[2].ContinuedFrom = time.Time{} }, want: 1},
		{name: "re-login not proven", want: 1},
		{name: "carried chain began later", lineage: lineage, change: func(h []quotaHistorySample) { h[2].ContinuedFrom = h[1].At }, want: 2},
		{name: "earlier response completed after the re-login", lineage: lineage, change: func(h []quotaHistorySample) { h[1].At = current.Add(time.Second) }, want: 1},
		{name: "earlier sample lost its marker", lineage: lineage, change: func(h []quotaHistorySample) { h[1].AccountGeneration = "" }, want: 1},
		{name: "earlier sample from the managed read", lineage: lineage, change: func(h []quotaHistorySample) { h[1].ClaudeSource = constants.QuotaHistoryClaudeManaged }, want: 1},
		{name: "earlier sample of another reset", lineage: lineage, change: func(h []quotaHistorySample) { h[1].Window.ResetsAt = reset.Add(time.Second) }, want: 1},
		{name: "current sample before its capture", lineage: lineage, change: func(h []quotaHistorySample) { h[2].At = current.Add(-time.Second) }, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := []quotaHistorySample{sample(earlier, 0, 10), sample(earlier, 10*time.Minute, 20), sample(current, 20*time.Minute, 30)}
			history[2].ContinuedFrom = history[0].At
			if tc.change != nil {
				tc.change(history)
			}
			got := recentQuotaSamples(history, key, accountGeneration(current), tc.lineage, window, reset, base.Add(30*time.Minute), time.Time{})
			if len(got) != tc.want {
				t.Fatalf("chain = %d points, want %d: %+v", len(got), tc.want, got)
			}
		})
	}
}

// claudeReloginWatch runs a watch over a saved Claude login re-logged in
// between ticks. The usage grows by 1% per minute, so a chain carried across
// the re-login is numeric at the new capture's first response.
type claudeReloginWatch struct {
	t       *testing.T
	app     *App
	start   time.Time
	clock   time.Time
	status  map[time.Duration]int
	other   map[time.Duration]string
	history quotaHistory
}

func newClaudeReloginWatch(t *testing.T) *claudeReloginWatch {
	w := &claudeReloginWatch{t: t, app: testApp(t, nil), status: map[time.Duration]int{}, other: map[time.Duration]string{}}
	w.history = quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{}}
	w.start = w.app.Now().UTC()
	w.clock = w.start
	w.app.Now = func() time.Time { return w.clock }
	w.capture("", nil)
	w.app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		elapsed := w.clock.Sub(w.start)
		if status := w.status[elapsed]; status != 0 {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}
		body := quotaResponse(constants.ToolClaude, 10+elapsed.Minutes(), w.start.Add(5*time.Hour), false)
		if other := w.other[elapsed]; other != "" {
			body = other
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	return w
}

func (w *claudeReloginWatch) capture(token string, lineage []time.Time) {
	w.t.Helper()
	ref := account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
	saveQuotaWatchClaudeCapture(w.t, w.app, "main", ref)
	if lineage != nil {
		dir := w.app.Paths.AccountDir(constants.ToolClaude, "main")
		acc, _, err := account.Load(dir)
		if err != nil {
			w.t.Fatal(err)
		}
		acc.QuotaLineage = lineage
		if err := account.Save(dir, acc); err != nil {
			w.t.Fatal(err)
		}
	}
	if err := testBackend(w.t, w.app).Set(w.t.Context(), ref, []byte(endOfLifeClaudeCred(w.start, 24*time.Hour, quotaTokenCanary+token))); err != nil {
		w.t.Fatal(err)
	}
}

func (w *claudeReloginWatch) tick(c *quotaCollector, at time.Duration) ([]usagelimit.Forecast, []quotaHistorySample) {
	w.t.Helper()
	w.clock = w.start.Add(at)
	report, samples, err := c.tick(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	w.history.Samples = append(w.history.Samples, samples...)
	return report.Accounts[0].Forecasts, samples
}

// elapsedClaudeBody reports the five-hour window with a reset in the past.
const elapsedClaudeBody = `{"five_hour":{"utilization":5,"resets_at":"2000-01-01T00:00:00Z"}}`

func TestQuotaWatchCarriesForecastAcrossProvenRelogin(t *testing.T) {
	const notContinued = -1
	for _, tc := range []struct {
		name string
		// The watch reads at 0 and 10 minutes, the re-login is at 15 and the
		// new capture's first response at 20, unless rejected then.
		unproven      bool
		rejectedAt    time.Duration
		rejectStatus  int
		holdCacheLock bool
		otherAt10     string        // another body for the watch's 10-minute read
		elsewhereAt   time.Duration // another process records an elapsed reading
		elsewhereOld  bool          // it reads the replaced capture, before the re-login
		rotateBefore  bool          // the saved credential changes within the first capture
		project       bool
		wantFrom      time.Duration // where the recorded continuation begins
		wantNumeric   bool
	}{
		{name: "proven re-login", wantFrom: 0, wantNumeric: true},
		{name: "proven re-login projected before the next request", project: true, wantFrom: 0, wantNumeric: true},
		{name: "unproven re-login", unproven: true, wantFrom: notContinued},
		{name: "rejected before the first new response", rejectedAt: 20 * time.Minute, wantFrom: notContinued},
		{name: "request failed before the first new response", rejectedAt: 20 * time.Minute, rejectStatus: http.StatusInternalServerError, wantFrom: notContinued},
		{name: "request failure could not be cached", rejectedAt: 20 * time.Minute, rejectStatus: http.StatusInternalServerError, holdCacheLock: true, wantFrom: notContinued},
		{name: "window missing before the re-login", otherAt10: `{"seven_day":{"utilization":5,"resets_at":"2099-01-01T00:00:00Z"}}`, wantFrom: notContinued},
		{name: "window elapsed before the re-login", otherAt10: elapsedClaudeBody, wantFrom: notContinued},
		{name: "elapsed reading elsewhere before the re-login", elsewhereAt: 20 * time.Minute, elsewhereOld: true, wantFrom: notContinued},
		{name: "elapsed reading elsewhere after the re-login", elsewhereAt: 17 * time.Minute, wantFrom: notContinued},
		{name: "request scope changed before the re-login", rotateBefore: true, wantFrom: 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newClaudeReloginWatch(t)
			if tc.rejectedAt != 0 {
				w.status[tc.rejectedAt] = cmp.Or(tc.rejectStatus, http.StatusUnauthorized)
			}
			if tc.otherAt10 != "" {
				w.other[10*time.Minute] = tc.otherAt10
			}
			if tc.elsewhereAt != 0 {
				w.other[tc.elsewhereAt] = elapsedClaudeBody
			}
			collector := newQuotaCollector(w.app)
			// Without a barrier, the new capture's first response stays within
			// twenty minutes of the earlier capture's last one.
			w.tick(collector, 0)
			if tc.rotateBefore {
				ref := account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
				if err := testBackend(t, w.app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(w.start, 24*time.Hour, quotaTokenCanary+"-rotated"))); err != nil {
					t.Fatal(err)
				}
			}
			w.tick(collector, 10*time.Minute)
			reloginAt, first := 15*time.Minute, 20*time.Minute
			switch {
			case tc.elsewhereOld:
				// The watch's own fresh reading defers the other read until then.
				reloginAt, first = tc.elsewhereAt+time.Minute, tc.elsewhereAt+5*time.Minute
			case tc.elsewhereAt != 0:
				first = tc.elsewhereAt + 10*time.Minute // its fresh reading defers the watch's request
			}
			relogin := func() {
				w.clock = w.start.Add(reloginAt)
				var lineage []time.Time
				if !tc.unproven {
					lineage = []time.Time{w.start}
				}
				w.capture("-relogin", lineage)
			}
			if !tc.elsewhereOld {
				relogin()
			}
			if tc.elsewhereAt != 0 {
				w.tick(newQuotaCollector(w.app), tc.elsewhereAt)
			}
			if tc.elsewhereOld {
				relogin()
			}
			if tc.project {
				w.clock = w.start.Add(16 * time.Minute)
				if _, err := w.app.projectQuotaSnapshot(t.Context(), new(sharedUsageOwners), collector); err != nil {
					t.Fatal(err)
				}
			}
			if tc.rejectedAt != 0 {
				var held *lock.Lock
				if tc.holdCacheLock {
					cache := w.app.Paths.UsageCacheFile()
					var err error
					held, err = lock.Acquire(filepath.Dir(cache), filepath.Base(cache))
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(held.Release)
				}
				w.tick(collector, tc.rejectedAt)
				held.Release()
				key := toolAccount{constants.ToolClaude, "main"}
				if !collector.attempts[key].at.Equal(w.start.Add(tc.rejectedAt)) {
					t.Fatal("the watch did not attempt the failed provider request")
				}
				first += 10 * time.Minute
			}
			forecasts, samples := w.tick(collector, first)
			if len(samples) != 1 || samples[0].AccountGeneration != accountGeneration(w.start.Add(reloginAt)) || len(forecasts) != 1 {
				t.Fatalf("new capture's response not recorded: samples %+v, forecasts %+v", samples, forecasts)
			}
			if numeric := forecasts[0].State == constants.ForecastNumeric; numeric != tc.wantNumeric {
				t.Fatalf("forecast = %+v, want numeric %t", forecasts[0], tc.wantNumeric)
			}
			want := time.Time{}
			if tc.wantFrom != notContinued {
				want = w.start.Add(tc.wantFrom)
			}
			if !samples[0].ContinuedFrom.Equal(want) {
				t.Fatalf("recorded continuation %v, want %v", samples[0].ContinuedFrom, want)
			}
		})
	}
}

// A restarted watch continues across the re-login only through the recorded
// continuation; its first new response after the re-login has none.
func TestRestartedQuotaWatchContinuesOnlyThroughARecordedRelogin(t *testing.T) {
	for _, tc := range []struct {
		name          string
		restartAt     time.Duration
		stripCarried  bool
		wantContinued bool
	}{
		{name: "after the carried response", restartAt: 30 * time.Minute, wantContinued: true},
		{name: "carried record removed", restartAt: 30 * time.Minute, stripCarried: true},
		{name: "before any new response", restartAt: 20 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newClaudeReloginWatch(t)
			running := newQuotaCollector(w.app)
			w.tick(running, 0)
			w.tick(running, 10*time.Minute)
			w.clock = w.start.Add(15 * time.Minute)
			w.capture("-relogin", []time.Time{w.start})
			if tc.restartAt > 20*time.Minute {
				w.tick(running, 20*time.Minute)
			}
			if tc.stripCarried {
				for i := range w.history.Samples {
					w.history.Samples[i].ContinuedFrom = time.Time{}
				}
			}
			restarted := newQuotaCollectorWithHistory(w.app, w.history.Samples)
			forecasts, samples := w.tick(restarted, tc.restartAt)
			if len(samples) != 1 || len(forecasts) != 1 {
				t.Fatalf("restarted watch recorded %d samples, forecasts %+v", len(samples), forecasts)
			}
			chain := restarted.series[toolAccount{constants.ToolClaude, "main"}].windows[quotaWindowKey{constants.UsageWindowFiveHour, 300}]
			reachesEarlier := len(chain) > 1 && chain[0].At.Before(w.start.Add(15*time.Minute))
			if reachesEarlier != tc.wantContinued || !samples[0].ContinuedFrom.IsZero() != tc.wantContinued {
				t.Fatalf("restarted chain %+v continued %v, want continued %t", chain, samples[0].ContinuedFrom, tc.wantContinued)
			}
		})
	}
}

// A listing shows the pace of a recorded response whose chain a watch carried
// across a proven re-login, and none from the new capture's lone sample.
func TestListingPaceContinuesAcrossRecordedRelogin(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	earlier, capture := at.Add(-time.Hour), at.Add(-5*time.Minute)
	w := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 65, ResetsAt: at.Add(time.Hour)}
	entry := usageEntry{
		Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
		CapturedAt: capture, ObservedAt: at, ResponseAt: at, SnapshotAt: at,
		ClaudeCaptureVerified: true, Windows: []usagelimit.Window{w},
	}
	lineage := quotaChainGenerations(account.Account{
		Tool: constants.ToolClaude, Name: "main", CapturedAt: capture, QuotaLineage: []time.Time{earlier},
		Artifacts: map[string]account.Artifact{credentialArtifactName(constants.ToolClaude): {
			Present: true, SecretRef: account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude)),
		}},
	})
	if len(lineage) != 2 {
		t.Fatalf("lineage = %v", lineage)
	}
	for _, tc := range []struct {
		name    string
		carried bool
		lineage quotaGenerations
		want    bool
	}{
		{name: "carried across the proven re-login", carried: true, lineage: lineage, want: true},
		{name: "not carried", lineage: lineage},
		{name: "re-login not proven", carried: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := accountItem{Tool: constants.ToolName(entry.Tool), Account: entry.Account, capturedAt: capture, quotaLineage: tc.lineage, Usage: cachedUsageView(entry, entry.Windows, at).report()}
			first := quotaHistorySample{
				Tool: constants.QuotaTool(entry.Tool), Account: entry.Account, AccountGeneration: accountGeneration(earlier), ClaudeSource: constants.QuotaHistoryClaudeSaved,
				Sample: usagelimit.Sample{At: at.Add(-10 * time.Minute), Window: w},
			}
			first.Window.UsedPercent = 55
			last := first
			last.AccountGeneration, last.At, last.Window = accountGeneration(capture), at, w
			if tc.carried {
				last.ContinuedFrom = first.At
			}
			labels := listingWindowForecasts(row, entry, []quotaHistorySample{first, last}, at)
			if (len(labels) != 0) != tc.want {
				t.Fatalf("labels = %v, want pace %t", labels, tc.want)
			}
		})
	}
}

func TestQuotaHistoryContinuedFromValidation(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	capture := at.Add(-5 * time.Minute)
	valid := quotaHistorySample{
		Tool: constants.ToolClaude, Account: "main", AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeSaved,
		ContinuedFrom: capture.Add(-10 * time.Minute),
		Sample:        usagelimit.Sample{At: at, Window: usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 20, ResetsAt: at.Add(time.Hour)}},
	}
	for _, tc := range []struct {
		name   string
		change func(*quotaHistorySample)
		want   bool
	}{
		{name: "earlier capture's observation", want: true},
		{name: "not before its own capture", change: func(s *quotaHistorySample) { s.ContinuedFrom = capture }},
		{name: "managed read", change: func(s *quotaHistorySample) { s.ClaudeSource = constants.QuotaHistoryClaudeManaged }},
		{name: "no generation", change: func(s *quotaHistorySample) { s.AccountGeneration = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := valid
			if tc.change != nil {
				tc.change(&s)
			}
			if got := validQuotaHistorySample(s); got != tc.want {
				t.Fatalf("valid = %t, want %t", got, tc.want)
			}
		})
	}
	h := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{valid}}
	if !h.revokeSeed(toolAccount{constants.ToolClaude, "main"}, valid.AccountGeneration) || !validQuotaHistorySample(h.Samples[0]) || !h.Samples[0].ContinuedFrom.IsZero() {
		t.Fatalf("revocation kept the continuation: %+v", h.Samples[0])
	}
}

// A carried chain waits for the new capture's accepted saved-login response:
// a listing's reading of the new capture is newer evidence, so the watch's
// replay of it does not use the chain.
func TestQuotaWatchDoesNotCarryOntoListingReading(t *testing.T) {
	w := newClaudeReloginWatch(t)
	c := newQuotaCollector(w.app)
	w.tick(c, 0)
	w.tick(c, 10*time.Minute)
	forecasts, _ := w.tick(c, 20*time.Minute)
	if len(forecasts) != 1 || forecasts[0].State != constants.ForecastNumeric {
		t.Fatalf("old capture did not warm up: %+v", forecasts)
	}
	w.clock = w.start.Add(21 * time.Minute)
	w.capture("-relogin", []time.Time{w.start})
	// A cooldown tick under the new capture sets up the carried series.
	if _, samples := w.tick(c, 22*time.Minute); len(samples) != 0 {
		t.Fatalf("cooldown tick recorded samples: %+v", samples)
	}
	w.clock = w.start.Add(32 * time.Minute)
	w.other[32*time.Minute] = quotaResponse(constants.ToolClaude, 30, w.start.Add(5*time.Hour), false)
	_, accounts, state, err := w.app.quotaInventory(t.Context(), w.clock)
	if err != nil {
		t.Fatal(err)
	}
	views := w.app.accountUsages(t.Context(), accounts, state)
	view := views[toolAccount{constants.ToolClaude, "main"}]
	if !view.ResponseAt.Equal(w.clock) || !view.savedClaudeResponse {
		t.Fatalf("listing did not record a verified response of the new capture: %+v", view)
	}
	w.clock = w.start.Add(33 * time.Minute)
	report, samples, err := c.tick(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	row := report.Accounts[0]
	if len(samples) != 0 || row.Usage == nil || row.Usage.Observation == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay {
		t.Fatalf("watch did not replay the listing receipt: row=%+v samples=%+v", row, samples)
	}
	if slices.ContainsFunc(row.Forecasts, func(f usagelimit.Forecast) bool { return f.State == constants.ForecastNumeric }) {
		t.Fatalf("watch emitted a numeric forecast from old-generation points over the new capture's cache replay: %+v", row.Forecasts)
	}
}

// The response that extends a carried chain stays a verified sampled row, so
// a gap refresh keeps its forecast and trend.
func TestQuotaWatchKeepsCarriedForecastOnGapsRefresh(t *testing.T) {
	w := newClaudeReloginWatch(t)
	c := newQuotaCollector(w.app)
	c.owners = new(sharedUsageOwners)
	c.retained = map[toolAccount]quotaSampledRow{}
	c.reportForecastTrend = true
	tick := func(at time.Duration, gapsOnly bool) quotaAccount {
		w.clock = w.start.Add(at)
		report, _, err := c.collectUsage(t.Context(), true, gapsOnly, nil)
		if err != nil {
			t.Fatal(err)
		}
		return report.Accounts[0]
	}
	tick(0, false)
	tick(10*time.Minute, false)
	w.clock = w.start.Add(15 * time.Minute)
	w.capture("-relogin", []time.Time{w.start})
	numeric := func(f usagelimit.Forecast) bool { return f.State == constants.ForecastNumeric }
	sampled := tick(20*time.Minute, false)
	if sampled.State != constants.QuotaSampled {
		t.Fatalf("carried response state = %s, want sampled", sampled.State)
	}
	if !slices.ContainsFunc(sampled.Forecasts, numeric) {
		t.Fatalf("sampled state %s did not show continuity: %+v", sampled.State, sampled.Forecasts)
	}
	refreshed := tick(21*time.Minute, true)
	if !slices.ContainsFunc(refreshed.Forecasts, func(f usagelimit.Forecast) bool { return numeric(f) && len(f.Trend) >= 2 }) {
		t.Fatalf("fresh forecast lost on refresh: sampled state=%s forecasts=%+v, projected state=%s forecasts=%+v", sampled.State, sampled.Forecasts, refreshed.State, refreshed.Forecasts)
	}
}
