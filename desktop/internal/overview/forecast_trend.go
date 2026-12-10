package overview

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

type forecastTrendPoint struct {
	at   time.Time
	used float64
}

type forecastTrend []forecastTrendPoint

type roughForecast struct {
	ResetAt time.Time `json:"reset_at,omitzero"`
	LimitAt time.Time `json:"limit_at,omitzero"`
}

func (rough *roughForecast) UnmarshalJSON(raw []byte) error {
	type wireRoughForecast roughForecast
	var wire roughForecast
	if !strictJSON(raw, (*wireRoughForecast)(&wire)) {
		wire = roughForecast{}
	}
	*rough = wire
	return nil
}

const quotaTrendMaxPoints = 12

func (trend *forecastTrend) UnmarshalJSON(raw []byte) error {
	*trend = nil
	var rows []struct {
		At   quotaRecordTime `json:"observed_at"`
		Used *float64        `json:"used_percent"`
	}
	if !strictJSON(raw, &rows) || len(rows) == 0 || len(rows) > quotaTrendMaxPoints {
		return nil
	}
	points := make(forecastTrend, 0, len(rows))
	for _, row := range rows {
		if row.At.IsZero() || row.Used == nil || math.IsNaN(*row.Used) || *row.Used < 0 || *row.Used > 100 {
			return nil
		}
		if len(points) > 0 {
			previous := points[len(points)-1]
			if !row.At.After(previous.at) || *row.Used < previous.used {
				return nil
			}
		}
		points = append(points, forecastTrendPoint{at: row.At.Time, used: *row.Used})
	}
	*trend = points
	return nil
}

func (a *App) currentQuotaTrend(row Account, w Window, now time.Time) forecastTrend {
	if a.localQuotaOnly() || row.QuotaState != "sampled" || w.Used >= 100 ||
		!w.ResetsAt.After(now) || !a.currentQuotaResponse(row, now) {
		return nil
	}
	f := windowForecast(row, w)
	if len(f.Trend) < 2 || f.Basis != "client_response" || !f.ResetsAt.Equal(w.ResetsAt) {
		return nil
	}
	switch f.State {
	case "numeric", "insufficient_history", "flat", "reset_first", "unstable":
	default:
		return nil
	}
	last := f.Trend[len(f.Trend)-1]
	if !last.at.Equal(row.Usage.Observation.At) || last.used != w.Used {
		return nil
	}
	return f.Trend
}

func (a *App) quotaTrendHint(trend forecastTrend) string {
	if len(trend) < 2 {
		return ""
	}
	first, last := trend[0], trend[len(trend)-1]
	from, to := usagePercent(first.used), usagePercent(last.used)
	if first.used != last.used && from == to {
		from, to = fmt.Sprintf("%g%%", first.used), fmt.Sprintf("%g%%", last.used)
	}
	return fmt.Sprintf(a.text("forecastObservedTrend"), duration(last.at.Sub(first.at)), from, to)
}

type forecastNote struct {
	label, description string
	refreshAfter       time.Duration
}

func (a *App) currentForecastNote(row Account, w Window, now time.Time, old bool) forecastNote {
	if old {
		return forecastNote{}
	}
	trend := a.currentQuotaTrend(row, w, now)
	f := windowForecast(row, w)
	if label, refreshAfter := a.roughQuotaOutlook(trend, f, now); label != "" {
		return forecastNote{label, a.text("forecastRoughBasis") + "\n" + a.quotaTrendHint(trend), refreshAfter}
	}
	if len(trend) >= 2 && (f.State == "flat" || f.State == "insufficient_history" && trend[0].used == trend[len(trend)-1].used) {
		return forecastNote{label: a.text("forecastFlatCompact"), description: a.quotaTrendHint(trend)}
	}
	return forecastNote{}
}

func (a *App) roughQuotaOutlook(trend forecastTrend, f Forecast, now time.Time) (string, time.Duration) {
	if len(trend) < 2 || (f.State != "insufficient_history" && f.State != "unstable") {
		return "", 0
	}
	rough := f.Rough
	last := trend[len(trend)-1]
	if !rough.ResetAt.After(now) || rough.ResetAt.After(f.ResetsAt) || now.Before(last.at) {
		return "", 0
	}
	if rough.LimitAt.IsZero() {
		return a.text("forecastRoughResetFirst"), rough.ResetAt.Sub(now)
	}
	if !rough.LimitAt.Before(rough.ResetAt) || !rough.LimitAt.After(now) {
		return "", 0
	}
	return a.roughQuotaLimitLabel(rough.LimitAt.Sub(now), rough.ResetAt.Sub(now))
}

func (a *App) roughQuotaLimitLabel(remaining, untilReset time.Duration) (string, time.Duration) {
	const smallStep = 5 * time.Minute
	display := "<5m"
	if remaining >= smallStep {
		step := smallStep
		if remaining >= time.Hour {
			step = 30 * time.Minute
		}
		rounded := remaining.Round(step)
		if rounded >= untilReset {
			rounded = remaining.Truncate(smallStep)
		}
		display = compactDuration(rounded)
	}
	return fmt.Sprintf(a.text("forecastRoughLimit"), display), remaining
}

type quotaChartSpan struct {
	start, end time.Time
}

func verifiedQuotaChartPeriod(w Window, trend forecastTrend) quotaChartSpan {
	if len(trend) == 0 || w.Minutes == 0 || !validQuotaWindow(w) || w.ResetsAt.IsZero() {
		return quotaChartSpan{}
	}
	start := w.ResetsAt.Add(-time.Duration(w.Minutes) * time.Minute)
	last := trend[len(trend)-1].at
	if last.Before(start) || len(trend) > 1 && last.Equal(start) || !last.Before(w.ResetsAt) {
		return quotaChartSpan{}
	}
	return quotaChartSpan{start, w.ResetsAt}
}

func (a *App) quotaChartDescription(observed string, guide quotaChartSpan) string {
	if !guide.start.Before(guide.end) {
		return observed
	}
	return observed + "\n" + a.text("quotaEvenUseGuide")
}

func quotaChartDomain(trend forecastTrend, guide quotaChartSpan) quotaChartSpan {
	if len(trend) == 1 && guide.start.Before(guide.end) {
		return guide
	}
	return quotaChartSpan{trend[0].at, trend[len(trend)-1].at}
}

func (span quotaChartSpan) fraction(at time.Time) float64 {
	if !span.start.Before(span.end) {
		return 1
	}
	return float64(at.Sub(span.start)) / float64(span.end.Sub(span.start))
}

func (guide quotaChartSpan) visibleLine(domain quotaChartSpan) ([2]forecastTrendPoint, bool) {
	start, end := guide.start, guide.end
	if start.Before(domain.start) {
		start = domain.start
	}
	if end.After(domain.end) {
		end = domain.end
	}
	if !start.Before(end) {
		return [2]forecastTrendPoint{}, false
	}
	return [2]forecastTrendPoint{{at: start, used: 100 * guide.fraction(start)}, {at: end, used: 100 * guide.fraction(end)}}, true
}

func quotaSparkline(c *ui.Context, trend forecastTrend, detail bool, guide quotaChartSpan) {
	width, _ := c.Size()
	minWidth, chartWidth, chartHeight := float32(400), float32(48), float32(16)
	if detail {
		minWidth, chartWidth, chartHeight = 0, 78, 20
		if width < 360 || c.Preferences().TextScale > 1 {
			chartWidth = 52
		}
	}
	if len(trend) == 0 || (!detail && (len(trend) < 2 || width < minWidth || c.Preferences().TextScale > 1)) {
		return
	}
	t := c.Theme()
	color := t.Accent
	if c.Preferences().HighContrast {
		color = t.Text
	}
	ui.Box(c.Key("quota-sparkline")).Size(chartWidth, chartHeight).Shrink(0).PassThrough().AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
		const inset = 2
		plot := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}
		if detail {
			baseline := plot.Y + plot.H
			p.Line(plot.X, baseline, plot.X+plot.W, baseline, 1, t.Border.Alpha(.45))
		}
		domain := quotaChartDomain(trend, guide)
		position := func(point forecastTrendPoint) [2]float32 {
			x := float32(domain.fraction(point.at))
			y := float32(1 - point.used/100)
			return [2]float32{plot.X + x*plot.W, plot.Y + y*plot.H}
		}
		if line, ok := guide.visibleLine(domain); ok {
			guideColor := t.TextMuted
			if c.Preferences().HighContrast {
				guideColor = t.Text
			}
			drawDottedQuotaGuide(p, plot, position(line[0]), position(line[1]), guideColor)
		}
		points := [quotaTrendMaxPoints][2]float32{}
		for i, point := range trend {
			points[i] = position(point)
		}
		if len(trend) >= 2 {
			p.StrokePolyline(points[:len(trend)], 1.6, color)
		}
		end := points[len(trend)-1]
		p.Fill(ui.Rect{X: end[0] - 1.8, Y: end[1] - 1.8, W: 3.6, H: 3.6}, color, 1.8)
	})
}

func drawDottedQuotaGuide(p *ui.Painter, plot ui.Rect, start, end [2]float32, color ui.Color) {
	const diameter, spacing = 1.8, 4
	dx, dy := end[0]-start[0], end[1]-start[1]
	steps := max(1, int(math.Round(math.Hypot(float64(dx), float64(dy))/spacing)))
	p.Clip(plot, 0, func() {
		for i := 0; i <= steps; i++ {
			fraction := float32(i) / float32(steps)
			x, y := start[0]+fraction*dx, start[1]+fraction*dy
			p.Fill(ui.Rect{X: x - diameter/2, Y: y - diameter/2, W: diameter, H: diameter}, color, diameter/2)
		}
	})
}
