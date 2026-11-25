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

const quotaTrendMaxPoints = 12

func (trend *forecastTrend) UnmarshalJSON(raw []byte) error {
	*trend = nil
	var rows []struct {
		At   quotaRecordTime `json:"observed_at"`
		Used *float64        `json:"used_percent"`
	}
	if !strictJSON(raw, &rows) || len(rows) < 2 || len(rows) > quotaTrendMaxPoints {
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
	return fmt.Sprintf(a.text("forecastObservedTrend"), duration(last.at.Sub(first.at)), usagePercent(first.used), usagePercent(last.used))
}

func quotaSparkline(c *ui.Context, trend forecastTrend) {
	width, _ := c.Size()
	if len(trend) < 2 || width < 400 || c.Preferences().TextScale > 1 {
		return
	}
	t := c.Theme()
	color := t.Accent
	if c.Preferences().HighContrast {
		color = t.Text
	}
	ui.Box(c.Key("quota-sparkline")).Size(48, 16).Shrink(0).PassThrough().AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
		const inset = 2
		points := [quotaTrendMaxPoints][2]float32{}
		first, last := trend[0], trend[len(trend)-1]
		span := float64(last.at.Sub(first.at))
		for i, point := range trend {
			x := float32(float64(point.at.Sub(first.at)) / span)
			y := float32(1 - point.used/100)
			points[i] = [2]float32{r.X + inset + x*(r.W-2*inset), r.Y + inset + y*(r.H-2*inset)}
		}
		p.StrokePolyline(points[:len(trend)], 1.6, color)
		end := points[len(trend)-1]
		p.Fill(ui.Rect{X: end[0] - 1.8, Y: end[1] - 1.8, W: 3.6, H: 3.6}, color, 1.8)
	})
}
