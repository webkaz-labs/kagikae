package overview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const sampleQuotaTrend = `[{"observed_at":"2026-11-16T23:40:00Z","used_percent":8},{"observed_at":"2026-11-16T23:50:00Z","used_percent":20},{"observed_at":"2026-11-17T00:00:00Z","used_percent":30}]`

func readQuotaTrendFixture(t *testing.T, trend string) quotaSnapshot {
	t.Helper()
	line := strings.Replace(string(quotaFixture(t)), `"seconds_to_limit":3600`, `"trend":`+trend+`,"seconds_to_limit":3600`, 1)
	snapshot, err := decodeQuota([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestQuotaTrendMatchesItsCurrentForecastWindow(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		shown       bool
	}{
		{"matching", sampleQuotaTrend, true},
		{"future end", strings.Replace(sampleQuotaTrend, "T00:00:00Z", "T00:01:00Z", 1), false},
		{"wrong consumption at end", strings.Replace(sampleQuotaTrend, `"used_percent":30`, `"used_percent":35`, 1), false},
		{"decreasing consumption", strings.Replace(sampleQuotaTrend, `"used_percent":20`, `"used_percent":40`, 1), false},
		{"missing percentage", strings.Replace(sampleQuotaTrend, `,"used_percent":8`, "", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := readQuotaTrendFixture(t, tc.input)
			a := testApp()
			a.collectionState = "collecting"
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			w := row.Usage.Windows[0]
			now := snapshot.ObservedAt
			if got := len(a.currentQuotaTrend(row, w, now)) > 0; got != tc.shown {
				t.Fatalf("trend visible=%t, want %t", got, tc.shown)
			}
			if a.remainingForecast(row, w, now) != time.Hour {
				t.Fatal("optional chart affected ETA")
			}
			if len(a.currentQuotaTrend(row, w, now.Add(15*time.Minute))) != 0 {
				t.Fatal("expired response still supplied a trend")
			}
		})
	}
}

func TestQuotaOutlookAnnouncesObservedTrend(t *testing.T) {
	snapshot := readQuotaTrendFixture(t, sampleQuotaTrend)
	a := testApp()
	a.Japanese, a.collectionState = true, "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt }
	a.applyQuota(snapshot)
	a.toggleForecast()
	const description = "直近 20m の実測、8% から 30%"
	wide := ui.NewTester(a.View, 450, 500)
	usage, ok := wide.Find("30%")
	if !ok {
		t.Fatal("missing usage percentage")
	}
	wide.Move(usage.X-18, usage.Y+usage.H/2)
	wide.Advance(time.Second)
	if !wide.HasText("30% " + a.text("used") + testSeparator(a.Japanese) + a.text("conditionalPace") + "\n" + description) {
		t.Fatal("hovering the graph did not explain the observed usage", wide.Texts())
	}
	view := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	event, ok := view.AccessByRole(ui.RoleButton, ("claude / main" + testSeparator(a.Japanese) + "5h"))
	if !ok || !strings.Contains(event.Description, description) {
		t.Fatalf("missing trend in the outlook row description: %+v", event)
	}
	// The estimate (1h) falls before the reset (2h): the row says so in words, and
	// the same-pace note is on the list, not repeated in the row.
	for _, want := range []string{"リセットまで 2h", "リセット前に上限"} {
		if !view.HasText(want) || !strings.Contains(event.Description, want) {
			t.Fatalf("outlook row lacks %q: %+v %q", want, event, view.Texts())
		}
	}
	if strings.Contains(event.Description, a.text("conditionalPace")) {
		t.Fatalf("row repeats the list note: %+v", event)
	}
	if list, ok := view.AccessByRole(ui.RoleList, a.text("forecastEvents")); !ok || list.Description != a.text("conditionalPace") {
		t.Fatalf("list does not carry the same-pace note: %+v", list)
	}
}

func TestQuotaDetailsShowObservedTrendWithoutAnETA(t *testing.T) {
	flat := strings.NewReplacer(`"used_percent":8`, `"used_percent":30`, `"used_percent":20`, `"used_percent":30`).Replace(sampleQuotaTrend)
	snapshot := readQuotaTrendFixture(t, flat)
	forecast := &snapshot.Accounts[0].Forecasts[0]
	forecast.State, forecast.SecondsToLimit = "flat", nil
	a := testApp()
	a.Japanese, a.collectionState = true, "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt }
	a.applyQuota(snapshot)
	view := ui.NewTester(a.View, 450, 550)
	if err := view.Click(accountDisclosure(t, a.Japanese, view, "claude / main").Name); err != nil {
		t.Fatal(err)
	}
	heading, ok := view.AccessByRole(ui.RoleHeading, "5h、残り 70%")
	const description = "直近 20m の実測、30% から 30%\n点線は、期間の開始からリセットまで均等に使う場合の目安です（0% から 100%）。\n70%（使用 30%）"
	if !ok || heading.Description != description || !view.HasText(a.text("forecastFlatCompact")) {
		t.Fatalf("missing the flat period's observed trend or forecast state: %+v %q", heading, view.Texts())
	}

	reset := snapshot.ObservedAt.Add(5 * time.Hour)
	a.Accounts[0].Usage.Windows[0].ResetsAt = reset
	a.Accounts[0].Forecasts[0].ResetsAt = reset
	view.Frame()
	heading, ok = view.AccessByRole(ui.RoleHeading, "5h、残り 70%")
	if !ok || heading.Description != "直近 20m の実測、30% から 30%\n70%（使用 30%）" {
		t.Fatalf("expected only the observed line where it touches the guide: %+v", heading)
	}
}

func TestOverviewDescribesObservedForecastEvidence(t *testing.T) {
	snapshot := readQuotaTrendFixture(t, `[{"observed_at":"2026-11-16T23:50:00Z","used_percent":26},{"observed_at":"2026-11-17T00:00:00Z","used_percent":30}]`)
	account := &snapshot.Accounts[0]
	short := &account.Forecasts[0]
	short.State, short.SecondsToLimit = "insufficient_history", nil
	short.Rough.ResetAt = short.ResetsAt
	weekly := Window{ID: "seven_day", Minutes: 10080, Used: 45, ResetsAt: snapshot.ObservedAt.Add(49 * time.Hour)}
	account.Usage.Windows = append(account.Usage.Windows, weekly)
	account.Forecasts = append(account.Forecasts, Forecast{
		ID: weekly.ID, Minutes: weekly.Minutes, ResetsAt: weekly.ResetsAt, State: "insufficient_history", Basis: "client_response",
		Trend: forecastTrend{{at: snapshot.ObservedAt.Add(-10 * time.Minute), used: 45}, {at: snapshot.ObservedAt, used: 45}},
	})
	a := testApp()
	a.Japanese, a.collectionState = true, "collecting"
	a.applyQuota(snapshot)
	view := newOverviewClockTester(a, snapshot.ObservedAt.Add(readingFreshness-3*time.Second))
	const rough = "概算、リセットが先"
	const flat = "横ばい"
	description := accountDisclosure(t, a.Japanese, view, "claude / main").Description
	if !strings.Contains(description, "5h "+rough) || !strings.Contains(description, "7d "+flat) || strings.Contains(description, "観測中") {
		t.Fatalf("account description does not match the current forecasts: %q", description)
	}
	for _, meter := range []struct{ percent, forecast string }{{"30%", rough}, {"45%", flat}} {
		value, ok := view.Find(meter.percent)
		if !ok || view.HasText(meter.forecast) {
			t.Fatalf("meter changed the compact display for %s: %v", meter.percent, view.Texts())
		}
		view.Move(value.X+value.W/2, value.Y+value.H/2)
		view.Advance(time.Second)
		if !view.HasText(meter.forecast) {
			t.Fatalf("meter tooltip for %s lacks %q: %v", meter.percent, meter.forecast, view.Texts())
		}
	}
	view.Advance(time.Second)
	description = accountDisclosure(t, a.Japanese, view, "claude / main").Description
	if strings.Contains(description, rough) || strings.Contains(description, flat) || view.HasText(flat) {
		t.Fatalf("stale observations still describe a current forecast: %q", description)
	}
}

func TestQuotaDetailsEvenUseGuideWithOneReading(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		minutes    int
		haveReset  bool
		japanese   bool
	}{
		{"known bounds", "The dotted guide shows even use from 0% at the start to 100% at reset.", 300, true, false},
		{"missing duration", "", 0, true, false},
		{"missing reset", "", 300, false, false},
		{"Japanese", "点線は、期間の開始からリセットまで均等に使う場合の目安です（0% から 100%）。", 300, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := readQuotaTrendFixture(t, "[]")
			a := testApp()
			a.Japanese = tc.japanese
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			row.Forecasts = nil
			w := &row.Usage.Windows[0]
			w.Minutes = tc.minutes
			if !tc.haveReset {
				w.ResetsAt = time.Time{}
			}
			label := ("5h" + testSeparator(a.Japanese)) + a.quotaCapacity(*w, false)
			view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, snapshot.ObservedAt) }, 450, 240)
			heading, ok := view.AccessByRole(ui.RoleHeading, label)
			lines := strings.Split(heading.Description, "\n")
			if !ok || !strings.HasPrefix(lines[0], a.text("forecastHistoryOne")) {
				t.Fatalf("missing single observation: %+v", heading)
			}
			got := strings.Join(lines[1:len(lines)-1], "\n")
			if got != tc.want {
				t.Fatalf("guide = %q, want %q", got, tc.want)
			}
			if tc.want != "" {
				box, ok := view.Find(label)
				if !ok {
					t.Fatal("missing visible quota heading")
				}
				view.Move(box.X+box.W/2, box.Y+box.H/2)
				view.Advance(time.Second)
				if !view.HasText(heading.Description) {
					t.Fatalf("tooltip omitted chart description: %q", view.Texts())
				}
			}
		})
	}
}

func TestQuotaDetailsSingleRolloutPointRequiresRecordTime(t *testing.T) {
	a := testApp()
	recorded := testNow.Add(-6 * time.Minute)
	row := Account{Tool: "codex", Name: "main", Usage: &Reading{
		Source: "local", ObservedAt: testNow.Add(-2 * time.Minute),
		Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown", RecordedAt: quotaRecordTime{Time: recorded}},
		Windows:     []Window{{ID: "five_hour", Minutes: 300, Used: 30, ResetsAt: testNow.Add(time.Hour)}},
	}}
	withCLIDeadlines(row.Usage, testNow)
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 450, 240)
	const label = "5h · 70% left"
	heading, ok := view.AccessByRole(ui.RoleHeading, label)
	guide := a.text("quotaEvenUseGuide")
	if !ok || !strings.Contains(heading.Description, a.exactMinuteTime(recorded)) || !strings.Contains(heading.Description, guide) {
		t.Fatalf("rollout observation lost its original recorded time or guide: %+v", heading)
	}
	row.Usage.Observation.RecordedAt = quotaRecordTime{}
	withCLIDeadlines(row.Usage, testNow)
	view.Frame()
	heading, ok = view.AccessByRole(ui.RoleHeading, label)
	if !ok || !strings.Contains(heading.Description, a.text("forecastHistoryOne")) || strings.Contains(heading.Description, guide) {
		t.Fatalf("rollout reading treated file mtime as measurement time: %+v", heading)
	}
}

func TestQuotaChartGuideSharesObservedTimeAxis(t *testing.T) {
	w := Window{ID: "five_hour", Minutes: 300, ResetsAt: testNow.Add(5 * time.Hour)}
	for _, tc := range []struct {
		name            string
		sinceStart      []time.Duration
		wantGuide       [2]float64
		wantLastX       float32
		wantGuideStartX float32
	}{
		{"one point", []time.Duration{3 * time.Hour}, [2]float64{0, 100}, .6, 0},
		{"observed span", []time.Duration{time.Hour, 90 * time.Minute, 3 * time.Hour}, [2]float64{20, 60}, 1, 0},
		{"span starts before quota window", []time.Duration{-time.Hour, 3 * time.Hour}, [2]float64{0, 60}, 1, .25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var trend forecastTrend
			for _, offset := range tc.sinceStart {
				trend = append(trend, forecastTrendPoint{at: testNow.Add(offset), used: 35})
			}
			guide := verifiedQuotaChartPeriod(w, trend)
			domain := quotaChartDomain(trend, guide)
			line, ok := guide.visibleLine(domain)
			if !ok || [2]float64{line[0].used, line[1].used} != tc.wantGuide {
				t.Fatalf("visible guide = %+v, want percentages %v", line, tc.wantGuide)
			}
			last := trend[len(trend)-1]
			if got := float32(domain.fraction(last.at)); got != tc.wantLastX {
				t.Fatalf("latest observation at x=%g, want %g", got, tc.wantLastX)
			}
			if got := float32(domain.fraction(line[0].at)); got != tc.wantGuideStartX {
				t.Fatalf("guide starts at x=%g, want %g", got, tc.wantGuideStartX)
			}
		})
	}
}

func TestQuotaChartGuidePaintsSeparatedDots(t *testing.T) {
	trend := forecastTrend{
		{at: testNow.Add(time.Hour), used: 10},
		{at: testNow.Add(4 * time.Hour), used: 10},
	}
	w := Window{ID: "five_hour", Minutes: 300, ResetsAt: testNow.Add(5 * time.Hour)}
	withGuide := ui.NewTester(func(c *ui.Context) {
		quotaSparkline(c, trend, true, verifiedQuotaChartPeriod(w, trend))
	}, 120, 32).Image()
	withoutGuide := ui.NewTester(func(c *ui.Context) {
		quotaSparkline(c, trend, true, quotaChartSpan{})
	}, 120, 32).Image()

	runs, previous := 0, false
	for x := range withGuide.Bounds().Dx() {
		different := false
		for y := range withGuide.Bounds().Dy() {
			if withGuide.RGBAAt(x, y) != withoutGuide.RGBAAt(x, y) {
				different = true
				break
			}
		}
		if different && !previous {
			runs++
		}
		previous = different
	}
	if runs < 5 {
		t.Fatalf("guide should paint repeated dots with visible gaps, got %d separated runs", runs)
	}
}

func TestRoughQuotaOutlookLabel(t *testing.T) {
	a := testApp()
	last := forecastTrendPoint{at: testNow, used: 20}
	for _, tc := range []struct {
		name, state, want      string
		resetAfter, limitAfter time.Duration
	}{
		{"reset first", "insufficient_history", "Rough pace · reset first", time.Hour, 0},
		{"rounding keeps limit before reset", "insufficient_history", "Rough limit · 1h20m", 85 * time.Minute, 80 * time.Minute},
		{"numeric estimate takes precedence", "numeric", "", 2 * time.Hour, time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Forecast{State: tc.state, ResetsAt: testNow.Add(tc.resetAfter)}
			f.Rough.ResetAt = f.ResetsAt
			if tc.limitAfter != 0 {
				f.Rough.LimitAt = testNow.Add(tc.limitAfter)
			}
			got, _ := a.roughQuotaOutlook(forecastTrend{{at: testNow.Add(-10 * time.Minute), used: 10}, last}, f, testNow)
			if got != tc.want {
				t.Fatalf("rough estimate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRoughQuotaOutlookRequiresUsableCLIResult(t *testing.T) {
	a := testApp()
	now := time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC)
	trend := forecastTrend{{at: now.Add(-10 * time.Minute), used: 10}, {at: now, used: 20}}
	for _, tc := range []struct {
		name, wire, want string
		after            time.Duration
	}{
		{"missing rough estimate", "", "", 0},
		{"CLI withheld estimate", `{}`, "", 0},
		{"null estimate", `null`, "", 0},
		{"invalid CLI estimate", `{"reset_at":"2026-11-17T00:30:00Z","limit_at":"invalid"}`, "", 0},
		{"CLI estimate and reset bound", `{"reset_at":"2026-11-17T00:30:00Z","limit_at":"2026-11-17T00:10:00Z"}`, "Rough limit · 10m", 0},
		{"CLI estimate expires", `{"reset_at":"2026-11-17T00:30:00Z","limit_at":"2026-11-17T00:10:00Z"}`, "", 10 * time.Minute},
		{"CLI reset-first expires at bound", `{"reset_at":"2026-11-17T00:30:00Z"}`, "", 30 * time.Minute},
		{"reset after forecast window", `{"reset_at":"2026-11-17T01:30:00Z"}`, "", 0},
		{"before latest observation", `{"reset_at":"2026-11-17T00:30:00Z"}`, "", -time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f Forecast
			raw := `{"state":"insufficient_history","resets_at":"2026-11-17T01:00:00Z"`
			if tc.wire != "" {
				raw += `,"rough":` + tc.wire
			}
			if !strictJSON([]byte(raw+"}"), &f) {
				t.Fatal("optional rough field invalidated forecast")
			}
			if got, _ := a.roughQuotaOutlook(trend, f, now.Add(tc.after)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestQuotaDetailRoughOutlookExpires(t *testing.T) {
	for _, tc := range []struct {
		name       string
		used       int
		age, limit time.Duration
		label      string
		after      string
	}{
		{"projected limit", 96, 140 * time.Second, 150 * time.Second, "概算、上限まで <5m", "5h、残り 4%"},
		{"reading becomes stale for rough outlook", 85, readingFreshness - 10*time.Second, 30 * time.Minute, "概算、上限まで 20m", "5h、85% 使用"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trend := fmt.Sprintf(`[{"observed_at":"2026-11-16T23:50:00Z","used_percent":80},{"observed_at":"2026-11-17T00:00:00Z","used_percent":%d}]`, tc.used)
			snapshot := readQuotaTrendFixture(t, trend)
			account := &snapshot.Accounts[0]
			account.Usage.Windows[0].Used = float64(tc.used)
			f := &account.Forecasts[0]
			f.State, f.SecondsToLimit = "insufficient_history", nil
			f.Rough = roughForecast{ResetAt: f.ResetsAt, LimitAt: snapshot.ObservedAt.Add(tc.limit)}
			a := testApp()
			a.Japanese, a.collectionState = true, "collecting"
			a.applyQuota(snapshot)
			view := newOverviewClockTester(a, snapshot.ObservedAt.Add(tc.age))
			hasRough := func() bool { return strings.Contains(strings.Join(view.Texts(), " "), "概算 ·") }
			if hasRough() {
				t.Fatal("rough estimate appeared on the overview")
			}
			a.toggleForecast()
			view.Frame()
			if hasRough() {
				t.Fatal("rough estimate appeared in the outlook")
			}
			a.toggleForecast()
			view.Frame()
			if err := view.Click(accountDisclosure(t, a.Japanese, view, "claude / main").Name); err != nil {
				t.Fatal(err)
			}
			item, ok := view.Access(tc.label)
			basis := fmt.Sprintf("80%% から %d%%", tc.used)
			capacity := fmt.Sprintf("5h、残り %d%%", 100-tc.used)
			if !ok || !strings.Contains(item.Description, basis) || !view.HasText(capacity) {
				t.Fatalf("remaining capacity or basis is missing: %+v", item)
			}
			view.Advance(9 * time.Second)
			if !view.HasText(tc.label) {
				t.Fatal("rough estimate disappeared before its deadline")
			}
			view.Advance(time.Second)
			if hasRough() {
				t.Fatal("rough estimate stayed visible past its deadline")
			}
			if !view.HasText(tc.after) {
				t.Fatalf("measured usage disappeared when rough estimate expired: %q", view.Texts())
			}
		})
	}
}
