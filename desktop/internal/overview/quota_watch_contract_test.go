package overview

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The CLI test TestQuotaWatchSnapshotContract writes this stream through the
// production watch encoder; every expected value below comes from that test's
// fixed provider responses. Only the base time comes from the baseline line,
// because the CLI test takes it from testApp's fixed clock.
var quotaWatchContractFile = filepath.Join("testdata", "quota-watch-snapshots.jsonl")

type watchContractWindow struct {
	id    string
	used  float64
	reset time.Time
}

type watchContractForecast struct {
	id, state              string
	seconds                int64
	roughLimit, roughReset time.Time
	trend                  int
	// noLiveTrend marks a forecast whose trend the detail chart does not draw
	// live, as for a window that has reached its limit.
	noLiveTrend bool
}

type watchContractAdvice struct {
	eligible         bool
	reason, limiting string
	required         []string
	minRemaining     float64
	validUntil       time.Time
	recheck          time.Time
	// detail is the fixed start of the details text in Japanese; the times
	// that follow are local.
	detail string
}

// watchContractHistory is the latest overview segment for one window.
type watchContractHistory struct {
	id          string
	points      int
	at          time.Time
	used        float64
	latestReset time.Time
}

type watchContractRow struct {
	tool, name, state    string
	active               bool
	windows              []watchContractWindow
	observedAt, response time.Time
	forecasts            []watchContractForecast
	history              []watchContractHistory
	current, past        []string
	menu                 [2]MenuBarQuotaGauge
	omitted              [2]bool
	previous, stale      bool
	rowReason            string
	advice               watchContractAdvice
}

func TestQuotaWatchContractMatchesCLI(t *testing.T) {
	raw, err := os.ReadFile(quotaWatchContractFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	const ticks = 4
	if len(lines) != ticks+1 {
		t.Fatalf("contract fixture lost its cases: %d lines, want a baseline and %d complete snapshots", len(lines), ticks)
	}
	// The CLI test fixes its clock through testApp; the baseline carries it.
	baseline, err := decodeQuota(lines[0])
	if err != nil {
		t.Fatalf("native rejected the CLI baseline: %v", err)
	}
	start := baseline.ObservedAt
	at := func(k int) time.Time { return start.Add(time.Duration(k) * 10 * time.Minute) }
	claudeShort, claudeWeek := start.Add(3*time.Hour), start.Add(50*time.Hour)
	codexWeek, codexShort, codexNextShort := start.Add(100*time.Hour), start.Add(15*time.Minute), start.Add(5*time.Hour+15*time.Minute)
	codexAltReset := start.Add(2 * time.Hour)
	both := []string{"five_hour", "seven_day"}
	weekly := []string{"seven_day"}
	expected := func(k int) []watchContractRow {
		f := float64(k)
		mainForecasts := [][]watchContractForecast{
			{{id: "five_hour", state: "insufficient_history"}, {id: "seven_day", state: "insufficient_history"}},
			{{id: "five_hour", state: "insufficient_history", roughReset: claudeShort, trend: 2}, {id: "seven_day", state: "insufficient_history", roughLimit: at(1).Add(690 * time.Minute), roughReset: claudeWeek, trend: 2}},
			{{id: "five_hour", state: "reset_first", trend: 3}, {id: "seven_day", state: "numeric", seconds: 680 * 60, trend: 3}},
			{{id: "five_hour", state: "reset_first", trend: 3}, {id: "seven_day", state: "numeric", seconds: 670 * 60, trend: 3}},
		}[k]
		rows := []watchContractRow{
			{tool: "claude", name: "alt", state: "unavailable", rowReason: "quotaReason_saved_credential_missing", advice: watchContractAdvice{reason: "unavailable"}},
			{
				tool: "claude", name: "main", active: true, state: "sampled", observedAt: at(k), response: at(k),
				windows:   []watchContractWindow{{"five_hour", 10 + 4*f, claudeShort}, {"seven_day", 30 + f, claudeWeek}},
				forecasts: mainForecasts, current: both,
				history: []watchContractHistory{{"five_hour", k + 1, at(k), 10 + 4*f, claudeShort}, {"seven_day", k + 1, at(k), 30 + f, claudeWeek}},
				menu:    [2]MenuBarQuotaGauge{{true, 10 + 4*f}, {true, 30 + f}},
				advice:  watchContractAdvice{eligible: true, reason: "selected", limiting: "seven_day", required: both, minRemaining: 70 - f, validUntil: at(k + 1)},
			},
		}
		side := watchContractRow{tool: "claude", name: "side", current: both}
		switch k {
		case 0, 3:
			side.state, side.observedAt, side.response = "sampled", at(k), at(k)
			side.windows = []watchContractWindow{{"five_hour", 40 + 2*f, claudeShort}, {"seven_day", 60 + f, claudeWeek}}
			side.forecasts = []watchContractForecast{{id: "five_hour", state: "insufficient_history"}, {id: "seven_day", state: "insufficient_history"}}
			// The thirty-minute gap after the failures starts a new segment.
			side.history = []watchContractHistory{{"five_hour", 1, at(k), 40 + 2*f, claudeShort}, {"seven_day", 1, at(k), 60 + f, claudeWeek}}
			side.menu = [2]MenuBarQuotaGauge{{true, 40 + 2*f}, {true, 60 + f}}
			side.advice = watchContractAdvice{eligible: true, reason: "lower_headroom", limiting: "seven_day", required: both, minRemaining: 40 - f, validUntil: at(k + 1)}
		default:
			// The failed request keeps the first response at its original time.
			side.state, side.observedAt = "request_failed", at(0)
			side.windows = []watchContractWindow{{"five_hour", 40, claudeShort}, {"seven_day", 60, claudeWeek}}
			side.history = []watchContractHistory{{"five_hour", 1, at(0), 40, claudeShort}, {"seven_day", 1, at(0), 60, claudeWeek}}
			side.menu = [2]MenuBarQuotaGauge{{true, 40}, {true, 60}}
			side.previous, side.stale, side.rowReason = true, true, "quotaRowFailed"
			side.advice = watchContractAdvice{reason: "stale"}
		}
		rows = append(rows, side)
		codexMain := watchContractRow{
			tool: "codex", name: "main", active: true, state: "sampled", observedAt: at(k), response: at(k),
			windows: []watchContractWindow{{"seven_day", 25 + f, codexWeek}}, current: weekly,
			history: []watchContractHistory{{"seven_day", k + 1, at(k), 25 + f, codexWeek}},
			menu:    [2]MenuBarQuotaGauge{{}, {true, 25 + f}}, omitted: [2]bool{true, false},
			forecasts: [][]watchContractForecast{
				{{id: "seven_day", state: "insufficient_history"}},
				{{id: "seven_day", state: "insufficient_history", roughLimit: at(1).Add(740 * time.Minute), roughReset: codexWeek, trend: 2}},
				{{id: "seven_day", state: "numeric", seconds: 730 * 60, trend: 3}},
				{{id: "seven_day", state: "numeric", seconds: 720 * 60, trend: 3}},
			}[k],
			advice: watchContractAdvice{eligible: true, reason: "selected", limiting: "seven_day", required: weekly, minRemaining: 75 - f, validUntil: at(k + 1)},
		}
		// An exhausted five-hour window is no candidate and names when to check
		// again; at 20 minutes its reset is unknown, so there is nothing to check.
		codexAlt := watchContractRow{
			tool: "codex", name: "alt", state: "sampled", observedAt: at(k), response: at(k),
			windows: []watchContractWindow{{"five_hour", 100, codexAltReset}, {"seven_day", 40, codexWeek}}, current: both,
			history: []watchContractHistory{{"five_hour", k + 1, at(k), 100, codexAltReset}, {"seven_day", k + 1, at(k), 40, codexWeek}},
			menu:    [2]MenuBarQuotaGauge{{true, 100}, {true, 40}},
			forecasts: [][]watchContractForecast{
				{{id: "five_hour", state: "reached"}, {id: "seven_day", state: "insufficient_history"}},
				{{id: "five_hour", state: "reached", trend: 2, noLiveTrend: true}, {id: "seven_day", state: "insufficient_history", trend: 2}},
				{{id: "five_hour", state: "reset_continuity_unknown"}, {id: "seven_day", state: "flat", trend: 3}},
				{{id: "five_hour", state: "reset_continuity_unknown"}, {id: "seven_day", state: "flat", trend: 3}},
			}[k],
			advice: watchContractAdvice{reason: "exhausted", limiting: "five_hour", required: both, recheck: codexAltReset, detail: "利用枠を使い切りました (5h)、利用枠の取得 "},
		}
		if k == 2 {
			codexAlt.windows[0].reset = time.Time{}
			codexAlt.history[0] = watchContractHistory{"five_hour", 1, at(k), 100, time.Time{}}
			codexAlt.advice = watchContractAdvice{reason: "missing_reset", limiting: "five_hour", required: both, detail: "利用枠のリセット時刻は不明 (5h)、利用枠の取得 "}
		}
		if k == 3 {
			codexAlt.history[0].points = 1
		}
		rows = append(rows, codexAlt)
		codexSide := watchContractRow{tool: "codex", name: "side"}
		switch k {
		case 0, 1:
			codexSide.state, codexSide.observedAt, codexSide.response, codexSide.current = "sampled", at(k), at(k), both
			codexSide.windows = []watchContractWindow{{"five_hour", 50 + f, codexShort}, {"seven_day", 20 + f, codexWeek}}
			codexSide.history = []watchContractHistory{{"five_hour", k + 1, at(k), 50 + f, codexShort}, {"seven_day", k + 1, at(k), 20 + f, codexWeek}}
			codexSide.menu = [2]MenuBarQuotaGauge{{true, 50 + f}, {true, 20 + f}}
			codexSide.forecasts = []watchContractForecast{{id: "five_hour", state: "insufficient_history"}, {id: "seven_day", state: "insufficient_history"}}
			codexSide.advice = watchContractAdvice{eligible: true, reason: "lower_headroom", limiting: "five_hour", required: both, minRemaining: 50 - f, validUntil: at(k + 1)}
			if k == 1 {
				codexSide.forecasts = []watchContractForecast{{id: "five_hour", state: "insufficient_history", roughReset: codexShort, trend: 2}, {id: "seven_day", state: "insufficient_history", roughLimit: at(1).Add(790 * time.Minute), roughReset: codexWeek, trend: 2}}
				codexSide.advice.validUntil = codexShort
			}
		case 2:
			// The retained five-hour window reset between the response and this snapshot.
			codexSide.state, codexSide.observedAt, codexSide.current, codexSide.past = "request_failed", at(1), weekly, []string{"five_hour"}
			codexSide.windows = []watchContractWindow{{"five_hour", 51, codexShort}, {"seven_day", 21, codexWeek}}
			codexSide.history = []watchContractHistory{{"five_hour", 2, at(1), 51, codexShort}, {"seven_day", 2, at(1), 21, codexWeek}}
			codexSide.menu = [2]MenuBarQuotaGauge{{}, {true, 21}}
			codexSide.previous, codexSide.stale, codexSide.rowReason = true, true, "quotaRowFailed"
			codexSide.advice = watchContractAdvice{reason: "stale"}
		case 3:
			codexSide.state, codexSide.observedAt, codexSide.response, codexSide.current = "sampled", at(3), at(3), both
			codexSide.windows = []watchContractWindow{{"five_hour", 3, codexNextShort}, {"seven_day", 22, codexWeek}}
			// The new five-hour window starts its own segment; the weekly one
			// continues across the twenty-minute gap.
			codexSide.history = []watchContractHistory{{"five_hour", 1, at(3), 3, codexNextShort}, {"seven_day", 3, at(3), 22, codexWeek}}
			codexSide.menu = [2]MenuBarQuotaGauge{{true, 3}, {true, 22}}
			codexSide.forecasts = []watchContractForecast{{id: "five_hour", state: "reset_continuity_unknown"}, {id: "seven_day", state: "insufficient_history", roughLimit: at(3).Add(1170 * time.Minute), roughReset: codexWeek, trend: 3}}
			codexSide.advice = watchContractAdvice{eligible: true, reason: "selected", limiting: "seven_day", required: both, minRemaining: 78, validUntil: at(4)}
			codexMain.advice.reason = "lower_headroom"
		}
		return append(rows, codexMain, codexSide)
	}

	a := testApp()
	a.Accounts = nil
	a.Japanese = true
	a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
	for i, line := range lines {
		snapshot, err := decodeQuota(line)
		if err != nil {
			t.Fatalf("line %d: native rejected the CLI snapshot: %v", i, err)
		}
		now := snapshot.ObservedAt
		a.Now = func() time.Time { return now }
		a.applyQuota(snapshot)
		if i == 0 {
			a.collectionState = "starting"
			checkWatchContractBaseline(t, a, snapshot, start)
			continue
		}
		a.collectionState = "collecting"
		k := i - 1
		if !now.Equal(at(k)) {
			t.Fatalf("snapshot %d observed at %v, want %v", k, now, at(k))
		}
		want := expected(k)
		if len(a.Accounts) != len(want) {
			t.Fatalf("snapshot %d: %d rows, want %d", k, len(a.Accounts), len(want))
		}
		for j, w := range want {
			checkWatchContractRow(t, a, a.Accounts[j], w, k, now, start)
		}
	}
}

func checkWatchContractBaseline(t *testing.T, a *App, snapshot quotaSnapshot, start time.Time) {
	t.Helper()
	if snapshot.Phase != "baseline" || len(a.Accounts) != 6 {
		t.Fatalf("baseline: phase=%q rows=%d", snapshot.Phase, len(a.Accounts))
	}
	for _, row := range a.Accounts {
		state, reason := "pending", "quotaRowPending"
		if row.key() == "claude/alt" {
			state, reason = "unavailable", "quotaRowUnavailable"
		}
		if row.QuotaState != state || row.Usage != nil || len(row.Forecasts) != 0 || row.currentLaunchAdvice(start) != nil ||
			a.quotaRowUpdate(row, start).reason != a.text(reason) {
			t.Fatalf("baseline %s: state=%q usage=%v forecasts=%v reason=%q", row.key(), row.QuotaState, row.Usage, row.Forecasts, a.quotaRowUpdate(row, start).reason)
		}
	}
}

func checkWatchContractRow(t *testing.T, a *App, row Account, w watchContractRow, k int, now, start time.Time) {
	t.Helper()
	name := w.tool + "/" + w.name
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("snapshot %d %s: "+format, append([]any{k, name}, args...)...)
	}
	if row.key() != name || row.Active != w.active || row.QuotaState != w.state || !row.QuotaGeneration.Equal(start) {
		fail("row %s active=%t state=%q generation=%v, want active=%t state %q", row.key(), row.Active, row.QuotaState, row.QuotaGeneration, w.active, w.state)
	}
	// On macOS the CLI names the re-login the app copies.
	if row.Tool == "claude" && claudeReloginCommand(row) != "kae relogin claude "+row.Name {
		fail("relogin_command %q is not the named re-login the app copies", row.ReloginCommand)
	}
	if w.windows == nil {
		if row.Usage != nil {
			fail("unexpected reading %+v", row.Usage)
		}
	} else {
		u := row.Usage
		if u == nil || len(u.Windows) != len(w.windows) || !u.ObservedAt.Equal(w.observedAt) || u.Observation == nil {
			fail("reading %+v, want windows %v observed at %v", u, w.windows, w.observedAt)
		}
		for i, want := range w.windows {
			got := u.Windows[i]
			if got.ID != want.id || got.Used != want.used || !got.ResetsAt.Equal(want.reset) {
				fail("window %d = %+v, want %+v", i, got, want)
			}
		}
		if w.response.IsZero() {
			if u.Observation.Delivery != "cache_replay" || u.Observation.TimeBasis != "unknown" || !u.Observation.At.IsZero() {
				fail("observation %+v, want a cache replay", u.Observation)
			}
		} else if !u.Observation.hasResponseBy(now) || !u.Observation.At.Equal(w.response) {
			fail("observation %+v, want a response at %v", u.Observation, w.response)
		}
		// The app reads the CLI's deadlines: ten minutes and an hour after the
		// reading for these provider responses and replays.
		if !u.FreshUntil.Equal(w.observedAt.Add(10*time.Minute)) || !u.DisplayFreshUntil.Equal(w.observedAt.Add(time.Hour)) {
			fail("deadlines fresh=%v display=%v for a reading at %v", u.FreshUntil, u.DisplayFreshUntil, w.observedAt)
		}
	}
	if len(row.Forecasts) != len(w.forecasts) {
		fail("forecasts %+v, want %+v", row.Forecasts, w.forecasts)
	}
	for i, want := range w.forecasts {
		got := row.Forecasts[i]
		seconds := int64(0)
		if got.SecondsToLimit != nil {
			seconds = *got.SecondsToLimit
		}
		if got.ID != want.id || got.State != want.state || seconds != want.seconds ||
			!got.Rough.LimitAt.Equal(want.roughLimit) || !got.Rough.ResetAt.Equal(want.roughReset) || len(got.Trend) != want.trend {
			fail("forecast %d = %+v, want %+v", i, got, want)
		}
		if n := len(got.Trend); n > 0 {
			window := row.Usage.Windows[slices.IndexFunc(row.Usage.Windows, func(x Window) bool { return x.ID == want.id })]
			if last := got.Trend[n-1]; !last.at.Equal(w.response) || last.used != window.Used {
				fail("trend ends at %v %g, want the response %v %g", last.at, last.used, w.response, window.Used)
			}
		}
	}
	// The overview sparkline in the details reads the history segments.
	history := row.QuotaHistory.through(now)
	if len(row.QuotaHistory) != len(w.history) || len(history) != len(w.history) {
		fail("overview history %+v (%d through now), want %+v", row.QuotaHistory, len(history), w.history)
	}
	for i, want := range w.history {
		got := history[i]
		if got.ID != want.id || len(got.Trend) != want.points || !got.LatestResetsAt.Equal(want.latestReset) {
			fail("overview history %d = %+v, want %+v", i, got, want)
		}
		if last := got.Trend[len(got.Trend)-1]; !last.at.Equal(want.at) || last.used != want.used {
			fail("overview history %s ends at %v %g, want %v %g", want.id, last.at, last.used, want.at, want.used)
		}
	}
	ids := func(windows []Window) []string {
		var out []string
		for _, x := range windows {
			out = append(out, x.ID)
		}
		return out
	}
	current := currentWindows(row, now)
	if got := ids(current); !slices.Equal(got, w.current) {
		fail("current windows %v, want %v", got, w.current)
	}
	// The detail chart shows the live trend only for a fresh response.
	for _, window := range current {
		points := 0
		if i := slices.IndexFunc(w.forecasts, func(f watchContractForecast) bool { return f.id == window.ID }); i >= 0 {
			points = w.forecasts[i].trend
			if w.forecasts[i].noLiveTrend {
				points = 0
			}
		}
		if got := len(a.currentQuotaTrend(row, window, now)); got != points {
			fail("live %s trend has %d points, want %d", window.ID, got, points)
		}
	}
	if got := ids(pastWindows(row, now)); !slices.Equal(got, w.past) {
		fail("elapsed windows %v, want %v", got, w.past)
	}
	if got := a.readingStale(row, now); w.windows != nil && got != w.stale {
		fail("stale=%t, want %t", got, w.stale)
	}
	wantReason := ""
	if w.rowReason != "" {
		wantReason = a.text(w.rowReason)
	}
	if got := a.quotaRowUpdate(row, now).reason; got != wantReason {
		fail("row reason %q, want %q", got, wantReason)
	}
	a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: w.tool, Account: w.name}
	tray := a.MenuBarQuota()
	if tray.Account != name || tray.Periods != w.menu || tray.Omitted != w.omitted || tray.Previous != w.previous {
		fail("menu bar %+v, want periods %v omitted %v previous %t", tray.MenuBarQuotaBars, w.menu, w.omitted, w.previous)
	}
	advice := row.launchAdvice
	if advice == nil || advice.Eligible == nil || *advice.Eligible != w.advice.eligible || advice.Reason != w.advice.reason ||
		advice.Limiting != w.advice.limiting || !slices.Equal(advice.Required, w.advice.required) || !advice.ValidUntil.Equal(w.advice.validUntil) || !advice.RecheckAt.Equal(w.advice.recheck) {
		fail("launch advice %+v, want %+v", advice, w.advice)
	}
	if w.advice.detail != "" {
		detail := a.launchAdviceDetail(advice)
		if !strings.HasPrefix(detail, w.advice.detail) || strings.Contains(detail, a.separator()+strings.Split(a.text("launchRecheck"), " %s")[0]+" ") != !w.advice.recheck.IsZero() {
			fail("launch advice details %q, want start %q and a next check %t", detail, w.advice.detail, !w.advice.recheck.IsZero())
		}
	}
	if w.advice.eligible {
		if advice.MinRemaining == nil || *advice.MinRemaining != w.advice.minRemaining || row.currentLaunchAdvice(now) != advice {
			fail("eligible advice %+v is not current with %g%% remaining", advice, w.advice.minRemaining)
		}
	} else if advice.MinRemaining != nil {
		fail("ineligible advice reports %g%% remaining", *advice.MinRemaining)
	}
}
