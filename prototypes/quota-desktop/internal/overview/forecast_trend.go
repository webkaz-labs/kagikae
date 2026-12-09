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
	present bool
}

func (rough *roughForecast) UnmarshalJSON(raw []byte) error {
	type wireRoughForecast roughForecast
	var wire roughForecast
	if !strictJSON(raw, (*wireRoughForecast)(&wire)) {
		wire = roughForecast{}
	}
	*rough = wire
	rough.present = true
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

func (a *App) roughQuotaOutlook(trend forecastTrend, f Forecast, now time.Time) (string, time.Duration) {
	if len(trend) < 2 || (f.State != "insufficient_history" && f.State != "unstable") {
		return "", 0
	}
	first, last := trend[0], trend[len(trend)-1]
	if rough := f.Rough; rough.present {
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
	span, increase := last.at.Sub(first.at), last.used-first.used
	if span < 5*time.Minute || increase <= 0 {
		return "", 0
	}
	seconds := (100 - last.used) * span.Seconds() / increase
	if seconds >= f.ResetsAt.Sub(last.at).Seconds() {
		return a.text("forecastRoughResetFirst"), 0
	}
	remaining := time.Duration(seconds*float64(time.Second)) - now.Sub(last.at)
	if remaining <= 0 {
		return "", 0
	}
	return a.roughQuotaLimitLabel(remaining, f.ResetsAt.Sub(now))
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

func quotaSparkline(c *ui.Context, trend forecastTrend, detail bool) {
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
		if detail {
			baseline := r.Y + r.H - inset
			p.Line(r.X+inset, baseline, r.X+r.W-inset, baseline, 1, t.Border.Alpha(.45))
		}
		points := [quotaTrendMaxPoints][2]float32{}
		first, last := trend[0], trend[len(trend)-1]
		span := float64(last.at.Sub(first.at))
		for i, point := range trend {
			x := float32(1)
			if span > 0 {
				x = float32(float64(point.at.Sub(first.at)) / span)
			}
			y := float32(1 - point.used/100)
			points[i] = [2]float32{r.X + inset + x*(r.W-2*inset), r.Y + inset + y*(r.H-2*inset)}
		}
		if len(trend) >= 2 {
			p.StrokePolyline(points[:len(trend)], 1.6, color)
		}
		end := points[len(trend)-1]
		p.Fill(ui.Rect{X: end[0] - 1.8, Y: end[1] - 1.8, W: 3.6, H: 3.6}, color, 1.8)
	})
}
