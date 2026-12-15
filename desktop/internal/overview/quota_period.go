package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	// quotaPeriodMaxPoints matches the CLI bound for one reset period.
	quotaPeriodMaxPoints = 2048
	quotaPeriodTimeout   = 20 * time.Second
	quotaPeriodRecent    = 24 * time.Hour
)

const (
	quotaPeriodCumulativeView = iota
	quotaPeriodPaceView
)

const (
	quotaPeriodFullRange = iota
	quotaPeriodRecentRange
)

// quotaPeriodSegment is one continuous run of one source's observations.
// Segments are never joined.
type quotaPeriodSegment struct {
	source string
	points forecastTrend
	// rates is derived once at decode, not per frame.
	rates []quotaPeriodRate
}

type quotaPeriodRecord struct {
	resetsAt  time.Time
	truncated bool
	segments  []quotaPeriodSegment
	points    int
}

// quotaPeriodScenario is the CLI's "if the previous period repeats" reference:
// either the interval in which it reaches 100%, or the projected usage where
// the previous observations end.
type quotaPeriodScenario struct {
	anchorAt, limitAfter, limitBy, throughAt time.Time
	anchorUsed, throughUsed                  float64
}

// quotaPeriodSeries is one window's current reset period with the previous
// one aligned to the same elapsed time.
type quotaPeriodSeries struct {
	ID       string
	Minutes  int
	current  quotaPeriodRecord
	previous *quotaPeriodRecord
	scenario *quotaPeriodScenario
	peakRate float64
}

type quotaPeriodFetch struct {
	key, accountKey string
	generation      time.Time
	cancel          context.CancelFunc
	series          []quotaPeriodSeries
}

func (s quotaPeriodSeries) length() time.Duration { return time.Duration(s.Minutes) * time.Minute }

func (s quotaPeriodSeries) span() quotaChartSpan {
	return quotaChartSpan{s.current.resetsAt.Add(-s.length()), s.current.resetsAt}
}

// aligned places a previous observation at the same elapsed period time.
func (s quotaPeriodSeries) aligned(at time.Time) time.Time {
	return s.span().start.Add(at.Sub(s.previous.resetsAt.Add(-s.length())))
}

// view is the drawn time range: the whole period, or for seven days the
// latest 24 hours within it.
func (s quotaPeriodSeries) view(recent bool, now time.Time) quotaChartSpan {
	span := s.span()
	if !recent || s.length() <= quotaPeriodRecent {
		return span
	}
	end := now
	if end.After(span.end) {
		end = span.end
	}
	start := end.Add(-quotaPeriodRecent)
	if start.Before(span.start) {
		start = span.start
	}
	return quotaChartSpan{start, end}
}

type quotaPeriodWireRecord struct {
	ResetsAt  time.Time `json:"resets_at"`
	Truncated bool      `json:"truncated"`
	Segments  []struct {
		Source string `json:"source"`
		Points []struct {
			At   time.Time `json:"observed_at"`
			Used *float64  `json:"used_percent"`
		} `json:"points"`
	} `json:"segments"`
}

type quotaPeriodWireScenario struct {
	AnchorAt    time.Time `json:"anchor_at"`
	AnchorUsed  *float64  `json:"anchor_used_percent"`
	LimitAfter  time.Time `json:"limit_after"`
	LimitBy     time.Time `json:"limit_by"`
	ThroughAt   time.Time `json:"through_at"`
	ThroughUsed *float64  `json:"through_used_percent"`
}

// decodeQuotaPeriods reads kae quota history --account JSON for one account.
func decodeQuotaPeriods(raw []byte, tool, name string, now time.Time) (time.Time, []quotaPeriodSeries, error) {
	var report struct {
		Schema     int             `json:"schema_version"`
		Tool       string          `json:"tool"`
		Account    string          `json:"account"`
		Generation quotaRecordTime `json:"quota_generation"`
		Periods    *[]struct {
			ID       string                   `json:"id"`
			Minutes  int                      `json:"minutes"`
			Current  quotaPeriodWireRecord    `json:"current"`
			Previous *quotaPeriodWireRecord   `json:"previous"`
			Scenario *quotaPeriodWireScenario `json:"if_previous_period_repeats"`
		} `json:"periods"`
	}
	if len(raw) > runner.QuotaPeriodOutputLimit || json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.Tool != tool ||
		report.Account != name || report.Generation.IsZero() || report.Periods == nil || len(*report.Periods) > 2 {
		return time.Time{}, nil, errRead
	}
	series := make([]quotaPeriodSeries, 0, len(*report.Periods))
	for _, period := range *report.Periods {
		minutes := map[string]int{"five_hour": 300, "seven_day": 10080}[period.ID]
		if minutes == 0 || period.Minutes != minutes || slices.ContainsFunc(series, func(s quotaPeriodSeries) bool { return s.ID == period.ID }) {
			return time.Time{}, nil, errRead
		}
		s := quotaPeriodSeries{ID: period.ID, Minutes: minutes}
		var ok bool
		if s.current, ok = decodeQuotaPeriodRecord(period.Current, s.length(), now); !ok {
			return time.Time{}, nil, errRead
		}
		if period.Previous != nil {
			previous, ok := decodeQuotaPeriodRecord(*period.Previous, s.length(), now)
			if !ok || previous.resetsAt.After(s.span().start.Add(time.Second)) && (tool != "claude" || !previous.interruptedBefore(s.current)) {
				return time.Time{}, nil, errRead
			}
			s.previous = &previous
		}
		if period.Scenario != nil {
			if s.scenario, ok = decodeQuotaPeriodScenario(*period.Scenario, s); !ok {
				return time.Time{}, nil, errRead
			}
		}
		for _, record := range []*quotaPeriodRecord{&s.current, s.previous} {
			if record == nil {
				continue
			}
			for _, segment := range record.segments {
				for _, rate := range segment.rates {
					s.peakRate = max(s.peakRate, rate.perHour)
				}
			}
		}
		series = append(series, s)
	}
	return report.Generation.Time, series, nil
}

// interruptedBefore reports whether r is a period that an early reset ended
// before current began: its reset is earlier than current's and all its
// observations precede current's first one.
func (r quotaPeriodRecord) interruptedBefore(current quotaPeriodRecord) bool {
	if !r.resetsAt.Before(current.resetsAt.Add(-time.Second)) || len(r.segments) == 0 || len(current.segments) == 0 {
		return false
	}
	last := r.segments[len(r.segments)-1].points
	return last[len(last)-1].at.Before(current.segments[0].points[0].at)
}

func decodeQuotaPeriodRecord(wire quotaPeriodWireRecord, length time.Duration, now time.Time) (quotaPeriodRecord, bool) {
	record := quotaPeriodRecord{resetsAt: wire.ResetsAt, truncated: wire.Truncated}
	if wire.ResetsAt.IsZero() || len(wire.Segments) == 0 {
		return record, false
	}
	start := wire.ResetsAt.Add(-length - time.Second)
	var previous time.Time
	for _, segment := range wire.Segments {
		if len(segment.Points) == 0 || record.points+len(segment.Points) > quotaPeriodMaxPoints {
			return record, false
		}
		trend := make(forecastTrend, 0, len(segment.Points))
		for _, point := range segment.Points {
			if point.Used == nil || math.IsNaN(*point.Used) || *point.Used < 0 || *point.Used > 100 || point.At.IsZero() ||
				point.At.After(now) || point.At.Before(start) || !point.At.Before(wire.ResetsAt) ||
				!previous.IsZero() && !point.At.After(previous) ||
				len(trend) > 0 && (point.At.Sub(previous) > 20*time.Minute || *point.Used < trend[len(trend)-1].used) {
				return record, false
			}
			previous = point.At
			trend = append(trend, forecastTrendPoint{at: point.At, used: *point.Used})
		}
		record.points += len(trend)
		record.segments = append(record.segments, quotaPeriodSegment{source: segment.Source, points: trend, rates: paceRates(trend)})
	}
	return record, true
}

// decodeQuotaPeriodScenario accepts only a scenario anchored at the newest
// current observation that ends within the current period.
func decodeQuotaPeriodScenario(wire quotaPeriodWireScenario, s quotaPeriodSeries) (*quotaPeriodScenario, bool) {
	last := s.current.segments[len(s.current.segments)-1].points
	anchor := last[len(last)-1]
	if s.previous == nil || wire.AnchorUsed == nil || !wire.AnchorAt.Equal(anchor.at) || *wire.AnchorUsed != anchor.used {
		return nil, false
	}
	scenario := &quotaPeriodScenario{anchorAt: anchor.at, anchorUsed: anchor.used}
	limit, through := !wire.LimitBy.IsZero(), !wire.ThroughAt.IsZero()
	reset := s.current.resetsAt
	switch {
	case limit && !through && wire.ThroughUsed == nil && !wire.LimitAfter.Before(anchor.at) &&
		wire.LimitAfter.Before(wire.LimitBy) && !wire.LimitBy.After(reset):
		scenario.limitAfter, scenario.limitBy = wire.LimitAfter, wire.LimitBy
	case through && !limit && wire.LimitAfter.IsZero() && wire.ThroughUsed != nil && wire.ThroughAt.After(anchor.at) &&
		wire.ThroughAt.Before(reset) && *wire.ThroughUsed >= anchor.used && *wire.ThroughUsed < 100:
		scenario.throughAt, scenario.throughUsed = wire.ThroughAt, *wire.ThroughUsed
	default:
		return nil, false
	}
	return scenario, true
}

func (r *Reader) quotaPeriods(ctx context.Context, tool, name string, now func() time.Time) (time.Time, []quotaPeriodSeries, error) {
	ctx, cancel := context.WithTimeout(ctx, quotaPeriodTimeout)
	defer cancel()
	result, err := r.run(ctx, runner.ReadRequest{
		Binary: r.binary, Dir: r.dir, Args: []string{"quota", "history", "--account", tool + "/" + name, "--json"},
	})
	if ctx.Err() != nil || err != nil || result.ExitCode != 0 {
		return time.Time{}, nil, errRead
	}
	return decodeQuotaPeriods(result.Stdout, tool, name, now())
}

// quotaPeriodKey changes when the account, its capture or its reading changes.
func quotaPeriodKey(row Account) string {
	stamp := row.Usage.displayObservationTime()
	return row.key() + "|" + row.QuotaGeneration.Format(time.RFC3339Nano) + "|" + stamp.Format(time.RFC3339Nano)
}

// ensureQuotaPeriod reads the selected account's periods once per reading. The
// previous result stays visible for the same capture until the new one arrives.
func (a *App) ensureQuotaPeriod(row Account) {
	if !a.live || a.closed || a.Reader == nil || a.Publish == nil || a.Now == nil || row.QuotaGeneration.IsZero() ||
		row.Tool != "claude" && row.Tool != "codex" || !pinAccountName(row.Name) {
		return
	}
	key := quotaPeriodKey(row)
	current := a.quotaPeriod
	if current != nil && current.key == key {
		return
	}
	if current != nil && current.cancel != nil {
		current.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	fetch := &quotaPeriodFetch{key: key, accountKey: row.key(), generation: row.QuotaGeneration.Time, cancel: cancel}
	if current != nil && current.accountKey == fetch.accountKey && current.generation.Equal(fetch.generation) {
		fetch.series = current.series
	} else {
		a.quotaPeriodPoint = nil
	}
	a.quotaPeriod = fetch
	reader, publish, now := a.Reader, a.Publish, a.Now
	go func() {
		generation, series, err := reader.quotaPeriods(ctx, row.Tool, row.Name, now)
		publish(func() {
			defer cancel()
			if a.quotaPeriod != fetch || ctx.Err() != nil {
				return
			}
			fetch.cancel = nil
			if err != nil || !generation.Equal(fetch.generation) {
				fetch.series = nil
				return
			}
			fetch.series = series
		})
	}()
}

func (a *App) cancelQuotaPeriod() {
	if fetch := a.quotaPeriod; fetch != nil && fetch.cancel != nil {
		fetch.cancel()
	}
	a.quotaPeriod, a.quotaPeriodPoint = nil, nil
}

// quotaPeriodFor attaches a series only to the same account capture, window
// and reset as the displayed window.
func (a *App) quotaPeriodFor(row Account, w Window) (quotaPeriodSeries, bool) {
	fetch := a.quotaPeriod
	if fetch == nil || fetch.accountKey != row.key() || row.QuotaGeneration.IsZero() ||
		!fetch.generation.Equal(row.QuotaGeneration.Time) || w.ResetsAt.IsZero() {
		return quotaPeriodSeries{}, false
	}
	for _, s := range fetch.series {
		if windowKey(s.ID, s.Minutes) != windowKey(w.ID, w.Minutes) {
			continue
		}
		if withinResetTolerance(row, s.current.resetsAt, w.ResetsAt) {
			if s.scenario != nil && row.Usage.displayObservationTime().After(s.scenario.anchorAt) {
				s.scenario = nil
			}
			return s, true
		}
	}
	return quotaPeriodSeries{}, false
}

// quotaPeriodRate is the observed pace between two adjacent readings of one segment.
type quotaPeriodRate struct {
	from, to time.Time
	perHour  float64
}

func paceRates(segment forecastTrend) []quotaPeriodRate {
	rates := make([]quotaPeriodRate, 0, max(len(segment)-1, 0))
	for j := 1; j < len(segment); j++ {
		previous, point := segment[j-1], segment[j]
		rates = append(rates, quotaPeriodRate{
			from: previous.at, to: point.at, perHour: (point.used - previous.used) / point.at.Sub(previous.at).Hours(),
		})
	}
	return rates
}

// quotaPeriodScale rounds the highest pace up to 1, 2 or 5 times a power of ten.
func quotaPeriodScale(highest float64) float64 {
	if highest <= 0 {
		return 1
	}
	step := math.Pow(10, math.Floor(math.Log10(highest)))
	for _, m := range []float64{1, 2, 5, 10} {
		if m*step >= highest {
			return m * step
		}
	}
	return 10 * step
}

func quotaPeriodPaceNumber(v float64) string {
	return strconv.FormatFloat(v, 'g', 3, 64)
}

func quotaPeriodTime(at time.Time) string { return at.Local().Format("01/02 15:04") }

// quotaPeriodShortTime drops the date when at falls on the same local day as ref.
func quotaPeriodShortTime(at, ref time.Time) string {
	ay, am, ad := at.Local().Date()
	if ry, rm, rd := ref.Local().Date(); ay == ry && am == rm && ad == rd {
		return at.Local().Format("15:04")
	}
	return quotaPeriodTime(at)
}

// quotaPeriodSelection is a current observation the reader can step through,
// with the pace of the interval that ends at it.
type quotaPeriodSelection struct {
	point forecastTrendPoint
	rate  *quotaPeriodRate
}

func (choice quotaPeriodSelection) markerValue(pace bool) (float64, bool) {
	if !pace {
		return choice.point.used, true
	}
	if choice.rate == nil {
		return 0, false
	}
	return choice.rate.perHour, true
}

func (s quotaPeriodSeries) selections(view quotaChartSpan) []quotaPeriodSelection {
	var out []quotaPeriodSelection
	for _, segment := range s.current.segments {
		for i, point := range segment.points {
			if point.at.Before(view.start) || point.at.After(view.end) {
				continue
			}
			selection := quotaPeriodSelection{point: point}
			if i > 0 {
				selection.rate = &segment.rates[i-1]
			}
			out = append(out, selection)
		}
	}
	return out
}

// quotaPlotHeight is the height of a reset-period plot at standard size.
const quotaPlotHeight = 72

// quotaPeriodCharts draws the reset-period charts; estimates holds, by window
// key, the saved estimate each chart carries under it.
func (a *App) quotaPeriodCharts(c *ui.Context, row Account, current []Window, now time.Time, estimates map[string]savedEstimate) {
	if !slices.ContainsFunc(current, func(w Window) bool {
		return (w.ID == "five_hour" || w.ID == "seven_day") && !w.ResetsAt.IsZero()
	}) {
		return
	}
	// A user can open the detail through accessibility while the OS considers
	// the window occluded. Fulfill that read and pause subsequent refreshes.
	if !c.WindowHidden() || a.quotaPeriod == nil && (a.detailOpen || a.forecastDetail.event != "") {
		a.ensureQuotaPeriod(row)
	}
	var shown []quotaPeriodSeries
	weekly := false
	for _, id := range [...]string{"five_hour", "seven_day"} {
		if i := slices.IndexFunc(current, func(w Window) bool { return w.ID == id }); i >= 0 {
			if s, ok := a.quotaPeriodFor(row, current[i]); ok {
				shown = append(shown, s)
				weekly = weekly || s.ID == "seven_day"
			}
		}
	}
	if len(shown) == 0 {
		return
	}
	t := c.Theme()
	ui.Column(c.Key("quota-period")).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Wrap().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			// The short heading leaves room for the controls on one line; the
			// section's name is the accessible name.
			ui.Text(c, a.text("quotaPeriodTitleShort")).Bold().Role(ui.RoleHeading).Level(3).FontSize(t.Rem(.85)).Label(a.text("quotaPeriodTitle"))
			ui.Row(c).Wrap().Gap(t.Space(.75)).Children(func() {
				if weekly {
					ui.Segmented(c.Key("quota-period-range"), &a.quotaPeriodRange,
						a.text("quotaPeriodFull"), a.text("quotaPeriodRecent")).Label(a.text("quotaPeriodRange"))
				}
				ui.Segmented(c.Key("quota-period-view"), &a.quotaPeriodView,
					a.text("quotaPeriodCumulative"), a.text("quotaPeriodPace")).Label(a.text("quotaPeriodView"))
			})
		})
		// The charts keep a gap between them, so the 7d chart does not read as
		// the 5h chart's continuation.
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			for _, s := range shown {
				a.quotaPeriodChart(c.Key("quota-period:"+s.ID), s, now, estimates[windowKey(s.ID, s.Minutes)])
			}
		})
	})
}

// quotaPeriodDescription summarizes the readings the view shows.
func (a *App) quotaPeriodDescription(s quotaPeriodSeries, view quotaChartSpan, choices []quotaPeriodSelection, pace bool) string {
	segments := s.current.segments
	text := fmt.Sprintf(a.text("quotaPeriodSpan"), a.windowName(Window{ID: s.ID}), a.exactMinuteTime(view.start), a.exactMinuteTime(view.end)) +
		a.separator() + fmt.Sprintf(a.text("quotaPeriodObservations"), len(choices))
	if len(choices) > 0 {
		text = a.joinParts(text, fmt.Sprintf(a.text("quotaPeriodUsage"), usagePercent(choices[0].point.used), usagePercent(choices[len(choices)-1].point.used)))
	}
	if breaks := len(segments) - 1; breaks > 0 {
		text += "\n" + fmt.Sprintf(a.text("quotaPeriodBreaks"), breaks)
	}
	if s.current.truncated {
		text += "\n" + a.text("quotaPeriodOmitted")
	}
	if s.previous != nil {
		_, full := a.quotaPeriodPreviousLegend(s)
		text += "\n" + full
	}
	if !pace {
		return text + "\n" + a.text("quotaEvenUseGuide")
	}
	if s.peakRate <= 0 && s.current.points == len(segments) {
		return text + "\n" + a.text("quotaPeriodNoPace")
	}
	return text + "\n" + fmt.Sprintf(a.text("quotaPeriodPaceBasis"), fmt.Sprintf(a.text("quotaPeriodRateUnit"), quotaPeriodPaceNumber(s.peakRate)))
}

// quotaPeriodPreviousLegend gives the previous period's visible short legend,
// which omits the end's date on the start's day, and its full sentence.
func (a *App) quotaPeriodPreviousLegend(s quotaPeriodSeries) (short, full string) {
	end := s.previous.resetsAt
	start := end.Add(-s.length())
	return fmt.Sprintf(a.text("quotaPeriodPreviousShort"), quotaPeriodTime(start), quotaPeriodShortTime(end, start)),
		fmt.Sprintf(a.text("quotaPeriodPrevious"), quotaPeriodTime(start), quotaPeriodTime(end))
}

// quotaPeriodScenarioFreshness matches the CLI: the scenario starts from a
// reading less than fifteen minutes old, and stops showing once that is past.
const quotaPeriodScenarioFreshness = 15 * time.Minute

// quotaPeriodScenarioText gives the visible short form, which drops today's
// date, and the full sentence for the tooltip and assistive technology.
func (a *App) quotaPeriodScenarioText(s quotaPeriodSeries, now time.Time) (short, full string) {
	if s.scenario == nil || now.Sub(s.scenario.anchorAt) >= quotaPeriodScenarioFreshness {
		return "", ""
	}
	if after, by := s.scenario.limitAfter, s.scenario.limitBy; !by.IsZero() {
		return fmt.Sprintf(a.text("quotaPeriodScenarioLimitShort"), quotaPeriodShortTime(after, now), quotaPeriodShortTime(by, after)),
			fmt.Sprintf(a.text("quotaPeriodScenarioLimit"), quotaPeriodTime(after), quotaPeriodTime(by))
	}
	used, at := usagePercent(s.scenario.throughUsed), s.scenario.throughAt
	return fmt.Sprintf(a.text("quotaPeriodScenarioThroughShort"), used, quotaPeriodShortTime(at, now)),
		fmt.Sprintf(a.text("quotaPeriodScenarioThrough"), used, quotaPeriodTime(at))
}

func (a *App) quotaPeriodReadout(selection quotaPeriodSelection, pace bool) string {
	if pace {
		if selection.rate == nil {
			return fmt.Sprintf(a.text("quotaPeriodPointNoPace"), quotaPeriodTime(selection.point.at))
		}
		return fmt.Sprintf(a.text("quotaPeriodPointPace"), quotaPeriodTime(selection.rate.from), quotaPeriodTime(selection.rate.to),
			fmt.Sprintf(a.text("quotaPeriodRateUnit"), quotaPeriodPaceNumber(selection.rate.perHour)))
	}
	used := math.Round(selection.point.used*100) / 100
	return fmt.Sprintf(a.text("quotaPeriodPoint"), quotaPeriodTime(selection.point.at), strconv.FormatFloat(used, 'f', -1, 64)+"%")
}

// quotaPeriodSelected is the chosen observation, or the newest one shown.
func (a *App) quotaPeriodSelected(id string, choices []quotaPeriodSelection) int {
	if at, ok := a.quotaPeriodPoint[id]; ok {
		if i := slices.IndexFunc(choices, func(s quotaPeriodSelection) bool { return s.point.at.Equal(at) }); i >= 0 {
			return i
		}
	}
	return len(choices) - 1
}

func (a *App) selectQuotaPeriodPoint(id string, choice quotaPeriodSelection) {
	if a.quotaPeriodPoint == nil {
		a.quotaPeriodPoint = map[string]time.Time{}
	}
	a.quotaPeriodPoint[id] = choice.point.at
}

// quotaPeriodChart draws one period; saved is the estimate of the saved segment
// the chart replaces, shown on its own line.
func (a *App) quotaPeriodChart(c *ui.Context, s quotaPeriodSeries, now time.Time, saved savedEstimate) {
	t := c.Theme()
	pace := a.quotaPeriodView == quotaPeriodPaceView
	view := s.view(a.quotaPeriodRange == quotaPeriodRecentRange, now)
	top, topLabel, bottomLabel := 100.0, "100%", "0%"
	if pace {
		top = quotaPeriodScale(s.peakRate)
		topLabel = fmt.Sprintf(a.text("quotaPeriodRateUnit"), quotaPeriodPaceNumber(top))
		bottomLabel = fmt.Sprintf(a.text("quotaPeriodRateUnit"), "0")
	}
	choices := s.selections(view)
	selected := a.quotaPeriodSelected(s.ID, choices)
	readout := ""
	if selected >= 0 {
		readout = a.quotaPeriodReadout(choices[selected], pace)
	}
	description := a.quotaPeriodDescription(s, view, choices, pace)
	width, _ := c.Size()
	height := float32(quotaPlotHeight)
	if width < 360 || c.Preferences().TextScale > 1 {
		height = 56
	}
	color, previousColor, muted := t.Accent, t.TextMuted, t.TextMuted
	if c.Preferences().HighContrast {
		color, previousColor, muted = t.Text, t.Text, t.Text
	}
	small := t.Rem(.7)
	const inset = 3
	var plotWidth float32
	ui.Column(c).FillWidth().Children(func() {
		// The reading count is in the chart's accessible label and tooltip.
		ui.Text(c, a.windowName(Window{ID: s.ID})).
			FontSize(t.Rem(.8)).TextColor(t.TextMuted).AccessHidden(true)
		ui.Row(c).FillWidth().Gap(t.Space(.75)).Children(func() {
			ui.Column(c).Height(height).Justify(ui.SpaceBetween).Shrink(0).AccessHidden(true).Children(func() {
				ui.Text(c, topLabel).FontSize(small).TextColor(t.TextMuted)
				ui.Text(c, bottomLabel).FontSize(small).TextColor(t.TextMuted)
			})
			ui.Box(c.Key("chart")).FillWidth().MinWidth(0).Height(height).Role(ui.RoleImage).Label(description).Tooltip(description).
				Value(readout).Focusable().
				HandleInput(func(ev ui.InputEvent) bool {
					if len(choices) == 0 {
						return false
					}
					next := selected
					switch {
					case ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyLeft:
						next = max(selected-1, 0)
					case ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyRight:
						next = min(selected+1, len(choices)-1)
					case ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyHome:
						next = 0
					case ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEnd:
						next = len(choices) - 1
					case (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputPointerMove) && plotWidth > 0:
						at := view.start.Add(time.Duration(float64(view.end.Sub(view.start)) * float64((ev.X-inset)/plotWidth)))
						next = 0
						for i, choice := range choices {
							if choice.point.at.Sub(at).Abs() < choices[next].point.at.Sub(at).Abs() {
								next = i
							}
						}
						// A frame follows only the events this takes, so a move
						// that changes the reading is taken to update the readout.
						if next == selected && ev.Kind == ui.InputPointerMove {
							return false
						}
						a.selectQuotaPeriodPoint(s.ID, choices[next])
						return true
					default:
						return false
					}
					a.selectQuotaPeriodPoint(s.ID, choices[next])
					return true
				}).
				Draw(func(p *ui.Painter, r ui.Rect) {
					plot := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}
					plotWidth = plot.W
					p.Line(plot.X, plot.Y+plot.H, plot.X+plot.W, plot.Y+plot.H, 1, t.Border.Alpha(.6))
					p.Line(plot.X, plot.Y, plot.X, plot.Y+plot.H, 1, t.Border.Alpha(.6))
					x := func(at time.Time) float32 { return plot.X + float32(view.fraction(at))*plot.W }
					y := func(v float64) float32 { return plot.Y + float32(1-min(v, top)/top)*plot.H }
					// Ticks mark each elapsed day, or every six hours in a 24-hour view.
					tick := 24 * time.Hour
					if view.end.Sub(view.start) <= quotaPeriodRecent {
						tick = 6 * time.Hour
					}
					span := s.span()
					for at := span.start.Add(tick); at.Before(view.end); at = at.Add(tick) {
						if at.After(view.start) {
							p.Line(x(at), plot.Y, x(at), plot.Y+plot.H, 1, t.Border.Alpha(.35))
						}
					}
					clip := new(ui.Path).MoveTo(plot.X, r.Y).LineTo(plot.X+plot.W, r.Y).LineTo(plot.X+plot.W, r.Y+r.H).LineTo(plot.X, r.Y+r.H).Close()
					p.ClipPath(clip, func() {
						if !pace {
							position := func(point forecastTrendPoint) [2]float32 { return [2]float32{x(point.at), y(point.used)} }
							if line, ok := span.visibleLine(view); ok {
								drawDottedQuotaGuide(p, plot, position(line[0]), position(line[1]), muted)
							}
						}
						if s.previous != nil {
							path := a.quotaPeriodPath(*s.previous, pace, s.aligned, x, y)
							p.StrokePath(path.Dash(0, 5, 3), 1.3, previousColor)
							if !pace {
								for _, seg := range s.previous.segments {
									if len(seg.points) == 1 {
										point := seg.points[0]
										p.StrokePath(new(ui.Path).Circle(x(s.aligned(point.at)), y(point.used), 2), 1.3, previousColor)
									}
								}
							}
						}
						p.StrokePath(a.quotaPeriodPath(s.current, pace, func(at time.Time) time.Time { return at }, x, y), 1.6, color)
						for i, segment := range s.current.segments {
							at := segment.points[0]
							// A lone observation has no line; a dot keeps it visible.
							if len(segment.points) == 1 && !pace {
								p.Fill(ui.Rect{X: x(at.at) - 1.6, Y: y(at.used) - 1.6, W: 3.2, H: 3.2}, color, 1.6)
							}
							// A ring marks where a gap, decrease or source change
							// restarts the line, which a long range may draw less
							// than a pixel apart.
							if i > 0 && !pace {
								p.StrokePath(new(ui.Path).Circle(x(at.at), y(at.used), 3), 1.2, color)
							}
						}
						if selected >= 0 {
							choice := choices[selected]
							px := x(choice.point.at)
							p.Line(px, plot.Y, px, plot.Y+plot.H, 1, t.Border)
							if value, ok := choice.markerValue(pace); ok {
								p.Fill(ui.Rect{X: px - 2.2, Y: y(value) - 2.2, W: 4.4, H: 4.4}, color, 2.2)
							}
						}
					})
				})
		})
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Gap(t.Space(1)).AccessHidden(true).Children(func() {
			ui.Text(c, quotaPeriodTime(view.start)).FontSize(small).TextColor(t.TextMuted)
			end := quotaPeriodTime(view.end)
			if view.end.Equal(s.span().end) {
				end = fmt.Sprintf(a.text("quotaPeriodReset"), end)
			}
			ui.Text(c, end).FontSize(small).TextColor(t.TextMuted)
		})
		// The previous period's full sentence is in the chart's accessible label.
		ui.Row(c).FillWidth().Wrap().Justify(ui.SpaceBetween).GapX(t.Space(1)).Children(func() {
			if readout != "" {
				ui.Text(c, readout).FontSize(small).AccessHidden(true)
			}
			if s.previous != nil {
				short, full := a.quotaPeriodPreviousLegend(s)
				ui.Text(c, short).FontSize(small).TextColor(t.TextMuted).AccessHidden(true).Tooltip(full)
			}
		})
		if saved.text != "" {
			ui.Text(c, saved.text).FontSize(small).TextColor(t.TextMuted).Description(saved.description).Tooltip(saved.description)
		}
	})
}

// quotaPeriodPath draws each segment separately: every segment starts with
// MoveTo, so the path never joins segments.
func (a *App) quotaPeriodPath(record quotaPeriodRecord, pace bool, place func(time.Time) time.Time,
	x func(time.Time) float32, y func(float64) float32,
) *ui.Path {
	path := new(ui.Path)
	for _, segment := range record.segments {
		if pace {
			for i, rate := range segment.rates {
				if i == 0 {
					path.MoveTo(x(place(rate.from)), y(rate.perHour))
				} else {
					path.LineTo(x(place(rate.from)), y(rate.perHour))
				}
				path.LineTo(x(place(rate.to)), y(rate.perHour))
			}
			continue
		}
		for i, point := range segment.points {
			if i == 0 {
				path.MoveTo(x(place(point.at)), y(point.used))
			} else {
				path.LineTo(x(place(point.at)), y(point.used))
			}
		}
	}
	return path
}
