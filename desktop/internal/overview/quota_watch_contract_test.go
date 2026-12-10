package overview

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// The CLI test TestQuotaWatchSnapshotContract writes this stream through the
// production watch encoder; every expected value below comes from that test's
// fixed provider responses, not from the CLI output itself.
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
}

type watchContractAdvice struct {
	eligible         bool
	reason, limiting string
	required         []string
	minRemaining     float64
	validUntil       time.Time
}

type watchContractRow struct {
	tool, name, state    string
	windows              []watchContractWindow
	observedAt, response time.Time
	forecasts            []watchContractForecast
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
	start := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	at := func(k int) time.Time { return start.Add(time.Duration(k) * 10 * time.Minute) }
	claudeShort, claudeWeek := start.Add(3*time.Hour), start.Add(50*time.Hour)
	codexWeek, codexShort, codexNextShort := start.Add(100*time.Hour), start.Add(15*time.Minute), start.Add(5*time.Hour+15*time.Minute)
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
			{tool: "claude", name: "alt", state: "unavailable", rowReason: "quotaRowUnavailable", advice: watchContractAdvice{reason: "unavailable"}},
			{
				tool: "claude", name: "main", state: "sampled", observedAt: at(k), response: at(k),
				windows:   []watchContractWindow{{"five_hour", 10 + 4*f, claudeShort}, {"seven_day", 30 + f, claudeWeek}},
				forecasts: mainForecasts, current: both,
				menu:   [2]MenuBarQuotaGauge{{true, 10 + 4*f}, {true, 30 + f}},
				advice: watchContractAdvice{eligible: true, reason: "selected", limiting: "seven_day", required: both, minRemaining: 70 - f, validUntil: at(k + 1)},
			},
		}
		side := watchContractRow{tool: "claude", name: "side", current: both}
		switch k {
		case 0, 3:
			side.state, side.observedAt, side.response = "sampled", at(k), at(k)
			side.windows = []watchContractWindow{{"five_hour", 40 + 2*f, claudeShort}, {"seven_day", 60 + f, claudeWeek}}
			side.forecasts = []watchContractForecast{{id: "five_hour", state: "insufficient_history"}, {id: "seven_day", state: "insufficient_history"}}
			side.menu = [2]MenuBarQuotaGauge{{true, 40 + 2*f}, {true, 60 + f}}
			side.advice = watchContractAdvice{eligible: true, reason: "lower_headroom", limiting: "seven_day", required: both, minRemaining: 40 - f, validUntil: at(k + 1)}
		default:
			// The failed request keeps the first response at its original time.
			side.state, side.observedAt = "request_failed", at(0)
			side.windows = []watchContractWindow{{"five_hour", 40, claudeShort}, {"seven_day", 60, claudeWeek}}
			side.menu = [2]MenuBarQuotaGauge{{true, 40}, {true, 60}}
			side.previous, side.stale, side.rowReason = true, true, "quotaRowFailed"
			side.advice = watchContractAdvice{reason: "stale"}
		}
		rows = append(rows, side)
		codexMain := watchContractRow{
			tool: "codex", name: "main", state: "sampled", observedAt: at(k), response: at(k),
			windows: []watchContractWindow{{"seven_day", 25 + f, codexWeek}}, current: weekly,
			menu: [2]MenuBarQuotaGauge{{}, {true, 25 + f}}, omitted: [2]bool{true, false},
			forecasts: [][]watchContractForecast{
				{{id: "seven_day", state: "insufficient_history"}},
				{{id: "seven_day", state: "insufficient_history", roughLimit: at(1).Add(740 * time.Minute), roughReset: codexWeek, trend: 2}},
				{{id: "seven_day", state: "numeric", seconds: 730 * 60, trend: 3}},
				{{id: "seven_day", state: "numeric", seconds: 720 * 60, trend: 3}},
			}[k],
			advice: watchContractAdvice{eligible: true, reason: "selected", limiting: "seven_day", required: weekly, minRemaining: 75 - f, validUntil: at(k + 1)},
		}
		codexSide := watchContractRow{tool: "codex", name: "side"}
		switch k {
		case 0, 1:
			codexSide.state, codexSide.observedAt, codexSide.response, codexSide.current = "sampled", at(k), at(k), both
			codexSide.windows = []watchContractWindow{{"five_hour", 50 + f, codexShort}, {"seven_day", 20 + f, codexWeek}}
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
			codexSide.menu = [2]MenuBarQuotaGauge{{}, {true, 21}}
			codexSide.previous, codexSide.stale, codexSide.rowReason = true, true, "quotaRowFailed"
			codexSide.advice = watchContractAdvice{reason: "stale"}
		case 3:
			codexSide.state, codexSide.observedAt, codexSide.response, codexSide.current = "sampled", at(3), at(3), both
			codexSide.windows = []watchContractWindow{{"five_hour", 3, codexNextShort}, {"seven_day", 22, codexWeek}}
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
			checkWatchContractRow(t, a, a.Accounts[j], w, k, now)
		}
	}
}

func checkWatchContractBaseline(t *testing.T, a *App, snapshot quotaSnapshot, start time.Time) {
	t.Helper()
	if snapshot.Phase != "baseline" || !snapshot.ObservedAt.Equal(start) || len(a.Accounts) != 5 {
		t.Fatalf("baseline: phase=%q at=%v rows=%d", snapshot.Phase, snapshot.ObservedAt, len(a.Accounts))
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

func checkWatchContractRow(t *testing.T, a *App, row Account, w watchContractRow, k int, now time.Time) {
	t.Helper()
	name := w.tool + "/" + w.name
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("snapshot %d %s: "+format, append([]any{k, name}, args...)...)
	}
	if row.key() != name || row.QuotaState != w.state || !row.QuotaGeneration.Equal(time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)) {
		fail("row %s state=%q generation=%v, want state %q", row.key(), row.QuotaState, row.QuotaGeneration, w.state)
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
	ids := func(windows []Window) []string {
		var out []string
		for _, x := range windows {
			out = append(out, x.ID)
		}
		return out
	}
	if got := ids(currentWindows(row, now)); !slices.Equal(got, w.current) {
		fail("current windows %v, want %v", got, w.current)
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
		advice.Limiting != w.advice.limiting || !slices.Equal(advice.Required, w.advice.required) || !advice.ValidUntil.Equal(w.advice.validUntil) {
		fail("launch advice %+v, want %+v", advice, w.advice)
	}
	if w.advice.eligible {
		if advice.MinRemaining == nil || *advice.MinRemaining != w.advice.minRemaining || row.currentLaunchAdvice(now) != advice {
			fail("eligible advice %+v is not current with %g%% remaining", advice, w.advice.minRemaining)
		}
	} else if advice.MinRemaining != nil {
		fail("ineligible advice reports %g%% remaining", *advice.MinRemaining)
	}
}
