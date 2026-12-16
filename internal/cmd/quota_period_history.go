package cmd

import (
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// quotaPeriodMaxPoints bounds one reset period. A seven-day period sampled
// every five minutes has 2016 observations.
const quotaPeriodMaxPoints = 2048

// quotaAccountHistory is the account-scoped report of kae quota history
// --account. Native account details draw the same report.
type quotaAccountHistory struct {
	SchemaVersion   int                                  `json:"schema_version"`
	Tool            constants.QuotaTool                  `json:"tool"`
	Account         string                               `json:"account"`
	EvaluatedAt     time.Time                            `json:"evaluated_at"`
	QuotaGeneration string                               `json:"quota_generation,omitempty"`
	Periods         reportschema.List[quotaPeriodWindow] `json:"periods"`
}

// quotaPeriodWindow holds one standard window's current reset period, the
// immediately preceding one and the scenario that repeats the preceding one.
type quotaPeriodWindow struct {
	ID                string                 `json:"id"`
	Minutes           int                    `json:"minutes"`
	Current           quotaPeriodRecord      `json:"current"`
	Previous          *quotaPeriodRecord     `json:"previous,omitempty"`
	IfPreviousRepeats *quotaPreviousScenario `json:"if_previous_period_repeats,omitempty"`
}

// quotaPeriodRecord is every retained observation of one reset period. A
// segment ends at a gap, a decrease, a source change or an observation with
// another reset, so a consumer never joins unobserved or incompatible data.
type quotaPeriodRecord struct {
	ResetsAt           time.Time                             `json:"resets_at"`
	Truncated          bool                                  `json:"truncated,omitempty"`
	Segments           reportschema.List[quotaPeriodSegment] `json:"segments"`
	points             int
	firstLimitBySource map[constants.QuotaPeriodSource]time.Time
}

type quotaPeriodSegment struct {
	Source constants.QuotaPeriodSource                 `json:"source,omitempty"`
	Points reportschema.List[usagelimit.ForecastPoint] `json:"points"`
}

// quotaPreviousScenario adds the preceding period's later observed increments
// to the latest current observation at the same elapsed period time. It is a
// conditional reference, not a forecast.
type quotaPreviousScenario struct {
	AnchorAt          time.Time `json:"anchor_at"`
	AnchorUsedPercent float64   `json:"anchor_used_percent"`
	LimitAfter        time.Time `json:"limit_after,omitzero"`
	LimitBy           time.Time `json:"limit_by,omitzero"`
	ThroughAt         time.Time `json:"through_at,omitzero"`
	ThroughUsed       *float64  `json:"through_used_percent,omitempty"`
}

// quotaPeriodSource names the route that observed a sample. Observations of
// different routes are never joined or compared.
func (s quotaHistorySample) quotaPeriodSource() constants.QuotaPeriodSource {
	if s.Tool == constants.ToolCodex {
		return constants.QuotaPeriodSource(s.CodexSource)
	}
	return constants.QuotaPeriodSource(s.ClaudeSource)
}

func runQuotaAccountHistory(app *App, opts commonOpts, target string) int {
	tool, name, _ := strings.Cut(target, "/")
	report, err := app.quotaAccountHistory(tool, name)
	if err != nil {
		return finish(opts, err)
	}
	return encodeJSON(report)
}

// quotaAccountHistory reads the account's registration and stored history
// only: no saved login, usage cache or provider request.
func (app *App) quotaAccountHistory(tool, name string) (quotaAccountHistory, error) {
	report := quotaAccountHistory{SchemaVersion: constants.SchemaVersion, Tool: constants.Must[constants.QuotaTool](tool), Account: name, Periods: []quotaPeriodWindow{}}
	acc, found, err := account.Load(app.Paths.AccountDir(tool, name))
	if err != nil {
		return report, err
	}
	if !found || acc.Tool != tool || acc.Name != name {
		return report, errf(constants.ExitNotFound, "account %s/%s is not captured", tool, name)
	}
	history, err := loadQuotaHistory(app.quotaHistoryFile())
	if err != nil {
		return report, err
	}
	report.EvaluatedAt = app.Now().UTC()
	if acc.CapturedAt.IsZero() || acc.CapturedAt.After(report.EvaluatedAt) {
		return report, nil
	}
	history.prune(report.EvaluatedAt, true)
	report.QuotaGeneration = accountGeneration(acc.CapturedAt)
	report.Periods = quotaPeriodWindows(history.Samples, toolAccount{tool, name}, accountQuotaGenerations(acc), report.EvaluatedAt)
	return report, nil
}

func validQuotaAccountTarget(target string) bool {
	tool, name, ok := strings.Cut(target, "/")
	return ok && (tool == constants.ToolClaude || tool == constants.ToolCodex) && config.ValidFileName(name)
}

// quotaPeriodWindows projects each standard window's newest reset period and
// the preceding one for one registration's capture generations. Each sample
// must lie within its own generation's span. A window whose newest observation
// has no reset is omitted.
func quotaPeriodWindows(samples []quotaHistorySample, key toolAccount, generations quotaGenerations, now time.Time) []quotaPeriodWindow {
	windows := []quotaPeriodWindow{}
	// Provider readings with each other; Native's attachment uses the same
	// tolerance except against a local (statusline) reading.
	var tolerance time.Duration
	if key.tool == constants.ToolClaude {
		tolerance = usagelimit.ResetTolerance
	}
	var accountSamples []quotaHistorySample
	for _, s := range samples {
		if string(s.Tool) == key.tool && s.Account == key.account && generations.admits(s, now) {
			accountSamples = append(accountSamples, s)
		}
	}
	for _, window := range quotaPickWindows {
		var points []quotaHistorySample
		responses := make(map[quotaPeriodResponse]bool)
		for _, s := range accountSamples {
			response := quotaPeriodResponse{at: s.At.UTC(), source: s.quotaPeriodSource()}
			if s.Window.ID == window.id && (s.Window.Minutes == 0 || s.Window.Minutes == window.minutes) {
				points = append(points, s)
				responses[response] = true
			} else if _, included := responses[response]; !included {
				responses[response] = false
			}
		}
		if len(points) == 0 {
			continue
		}
		slices.SortStableFunc(points, func(a, b quotaHistorySample) int { return a.At.Compare(b.At) })
		latest := points[len(points)-1].At
		firstLatest := slices.IndexFunc(points, func(s quotaHistorySample) bool { return s.At.Equal(latest) })
		reset := points[firstLatest].Window.ResetsAt
		if reset.IsZero() {
			continue
		}
		length := time.Duration(window.minutes) * time.Minute
		omissions := quotaPeriodOmissions(responses)
		sortQuotaPeriodPoints(points, reset, tolerance)
		current := quotaPeriodRecordFor(points, reset, length, tolerance, omissions)
		if current.points == 0 {
			continue
		}
		firstAt := current.Segments[0].Points[0].ObservedAt
		current.boundPoints()
		period := quotaPeriodWindow{ID: window.id, Minutes: window.minutes, Current: current}
		allowInterrupted := key.tool == constants.ToolClaude
		previousReset := previousQuotaPeriodReset(points, reset, length, tolerance, firstAt, allowInterrupted)
		if !previousReset.IsZero() {
			sortQuotaPeriodPoints(points, previousReset, tolerance)
			previous := quotaPeriodRecordFor(points, previousReset, length, tolerance, omissions)
			previous.keepComparableSources(key.tool, current)
			previous.boundPoints()
			if previous.points != 0 {
				period.Previous = &previous
				period.IfPreviousRepeats = previousPeriodScenario(current, previous, length, generations.current(), now)
			}
		}
		windows = append(windows, period)
	}
	return windows
}

// previousQuotaPeriodReset picks the latest earlier reset of points whose
// period is comparable with the one ending at reset: it ends at most one
// window length before the current period starts or, for Claude, it is the
// period an early reset interrupted, all of whose observations precede the
// current period's first one (PRODUCT.md § Early provider resets). Codex
// relative resets move with each read, so a slightly earlier Codex reset is
// the same period rather than an interrupted one.
func previousQuotaPeriodReset(points []quotaHistorySample, reset time.Time, length, tolerance time.Duration, firstAt time.Time, allowInterrupted bool) time.Time {
	var lateResets []time.Time
	for _, s := range points {
		if !s.At.Before(firstAt) {
			lateResets = append(lateResets, s.Window.ResetsAt)
		}
	}
	slices.SortFunc(lateResets, time.Time.Compare)
	observedLate := func(r time.Time) bool {
		i, _ := slices.BinarySearchFunc(lateResets, r.Add(-tolerance), time.Time.Compare)
		return i < len(lateResets) && !lateResets[i].After(r.Add(tolerance))
	}
	var previous time.Time
	for _, s := range points {
		r := s.Window.ResetsAt
		inRange := r.After(reset.Add(-2*length+tolerance)) && r.After(previous)
		adjacent := !r.After(reset.Add(-length + tolerance))
		ended := allowInterrupted && r.Before(reset.Add(-tolerance)) && !observedLate(r)
		if inRange && (adjacent || ended) {
			previous = r
		}
	}
	return previous
}

type quotaPeriodResponse struct {
	at     time.Time
	source constants.QuotaPeriodSource
}

func quotaPeriodOmissions(responses map[quotaPeriodResponse]bool) map[constants.QuotaPeriodSource][]time.Time {
	omissions := make(map[constants.QuotaPeriodSource][]time.Time)
	for response, included := range responses {
		if !included {
			omissions[response.source] = append(omissions[response.source], response.at)
		}
	}
	for _, times := range omissions {
		slices.SortFunc(times, time.Time.Compare)
	}
	return omissions
}

func (previous *quotaPeriodRecord) keepComparableSources(tool string, current quotaPeriodRecord) {
	sources := make(map[constants.QuotaPeriodSource]bool)
	for _, segment := range current.Segments {
		if tool != constants.ToolClaude || segment.Source != "" {
			sources[segment.Source] = true
		}
	}
	previous.Segments = slices.DeleteFunc(previous.Segments, func(segment quotaPeriodSegment) bool {
		if sources[segment.Source] {
			return false
		}
		previous.points -= len(segment.Points)
		return true
	})
}

// sortQuotaPeriodPoints orders points by time and, at one time, puts an
// observation of reset before one of another reset, so the history file's
// order cannot break a segment.
func sortQuotaPeriodPoints(points []quotaHistorySample, reset time.Time, tolerance time.Duration) {
	rank := func(s quotaHistorySample) int {
		if delta := s.Window.ResetsAt.Sub(reset); delta >= -tolerance && delta <= tolerance {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(points, func(a, b quotaHistorySample) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return rank(a) - rank(b)
	})
}

// quotaPeriodRecordFor collects the observations of the period ending at
// reset from points sorted by time.
func quotaPeriodRecordFor(points []quotaHistorySample, reset time.Time, length, tolerance time.Duration, omissions map[constants.QuotaPeriodSource][]time.Time) quotaPeriodRecord {
	record := quotaPeriodRecord{ResetsAt: reset.UTC(), Segments: []quotaPeriodSegment{}}
	start := reset.Add(-length - tolerance)
	sameReset := func(s quotaHistorySample) bool {
		delta := s.Window.ResetsAt.Sub(reset)
		return delta >= -tolerance && delta <= tolerance
	}
	var segment *quotaPeriodSegment
	var last time.Time
	broken := false
	for _, s := range points {
		if s.At.Before(start) || !s.At.Before(reset) {
			continue
		}
		if !sameReset(s) {
			// An observation of another reset at an included time hides no interval.
			broken = broken || segment == nil || s.At.After(last)
			continue
		}
		if segment != nil && !s.At.After(last) {
			continue // a repeated observation time keeps the first
		}
		point := usagelimit.ForecastPoint{ObservedAt: s.At.UTC(), UsedPercent: s.Window.UsedPercent}
		source := s.quotaPeriodSource()
		missing := omissions[source]
		index, _ := slices.BinarySearchFunc(missing, last, time.Time.Compare)
		omitted := index < len(missing) && missing[index].Before(point.ObservedAt)
		if segment == nil || broken || segment.Source != source || point.ObservedAt.Sub(last) > quotaForecastMaxGap ||
			omitted || point.UsedPercent < segment.Points[len(segment.Points)-1].UsedPercent {
			record.Segments = append(record.Segments, quotaPeriodSegment{Source: source})
			segment = &record.Segments[len(record.Segments)-1]
		}
		broken = false
		segment.Points = append(segment.Points, point)
		if point.UsedPercent >= 100 && record.firstLimitBySource[source].IsZero() {
			if record.firstLimitBySource == nil {
				record.firstLimitBySource = make(map[constants.QuotaPeriodSource]time.Time)
			}
			record.firstLimitBySource[source] = point.ObservedAt
		}
		last = point.ObservedAt
		record.points++
	}
	return record
}

func (record *quotaPeriodRecord) boundPoints() {
	for record.points > quotaPeriodMaxPoints {
		record.Truncated = true
		first := &record.Segments[0]
		drop := min(record.points-quotaPeriodMaxPoints, len(first.Points))
		record.points -= drop
		if first.Points = first.Points[drop:]; len(first.Points) == 0 {
			record.Segments = record.Segments[1:]
		}
	}
}

// previousPeriodScenario anchors at the latest fresh current observation and
// follows the previous period's same-source segment from the same elapsed
// time. The anchor must be an observation of the current capture: an earlier
// capture's readings alone imply no new prediction. It stops at the segment's
// end, the current reset, a crossing of 100% or the previous period's first
// 100% observation.
func previousPeriodScenario(current, previous quotaPeriodRecord, length time.Duration, capturedAt, now time.Time) *quotaPreviousScenario {
	lastSegment := current.Segments[len(current.Segments)-1]
	anchor := lastSegment.Points[len(lastSegment.Points)-1]
	if capturedAt.IsZero() || anchor.ObservedAt.Before(capturedAt) ||
		!current.ResetsAt.After(now) || anchor.UsedPercent >= 100 || now.Sub(anchor.ObservedAt) >= usagelimit.ForecastMaxAge {
		return nil
	}
	currentStart := current.ResetsAt.Add(-length)
	previousStart := previous.ResetsAt.Add(-length)
	elapsed := anchor.ObservedAt.Sub(currentStart)
	if firstLimit := previous.firstLimitBySource[lastSegment.Source]; !firstLimit.IsZero() &&
		!firstLimit.After(previousStart.Add(elapsed)) {
		return nil
	}
	for _, segment := range previous.Segments {
		if segment.Source != lastSegment.Source {
			continue
		}
		points := segment.Points
		for i := 0; i+1 < len(points); i++ {
			from, to := points[i].ObservedAt.Sub(previousStart), points[i+1].ObservedAt.Sub(previousStart)
			if elapsed < from || elapsed > to || points[i].UsedPercent >= 100 {
				continue
			}
			// The previous usage at the anchor's elapsed time, within an observed bracket.
			fraction := float64(elapsed-from) / float64(to-from)
			base := points[i].UsedPercent + fraction*(points[i+1].UsedPercent-points[i].UsedPercent)
			if base >= 100 {
				return nil // the previous period was already at its limit
			}
			scenario := &quotaPreviousScenario{AnchorAt: anchor.ObservedAt, AnchorUsedPercent: anchor.UsedPercent}
			lastAt, lastUsed := anchor.ObservedAt, anchor.UsedPercent
			for _, point := range points[i+1:] {
				at := currentStart.Add(point.ObservedAt.Sub(previousStart))
				if !at.Before(current.ResetsAt) {
					break
				}
				if !at.After(lastAt) {
					continue
				}
				used := anchor.UsedPercent + point.UsedPercent - base
				if used >= 100 {
					scenario.LimitAfter, scenario.LimitBy = lastAt, at
					return scenario
				}
				lastAt, lastUsed = at, used
				if point.UsedPercent >= 100 {
					break
				}
			}
			if !lastAt.After(anchor.ObservedAt) {
				return nil
			}
			scenario.ThroughAt, scenario.ThroughUsed = lastAt, &lastUsed
			return scenario
		}
	}
	return nil
}
