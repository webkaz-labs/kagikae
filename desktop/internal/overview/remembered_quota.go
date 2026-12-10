package overview

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// A recorded period is display evidence only. Keep it out of Usage, ETA
// calculations and reads that use the latest measurement to choose an account.
type rememberedQuotaPeriod struct {
	Window
	at            time.Time
	selectedByCLI bool
	callback      bool
	// supersedesReplay marks the CLI's replacement for a replayed usage window.
	supersedesReplay bool
}

const rememberedQuotaRetention = 7 * 24 * time.Hour

func (p rememberedQuotaPeriod) visibleAt(now time.Time) bool {
	return !p.selectedByCLI || !p.at.After(now) && now.Sub(p.at) < rememberedQuotaRetention
}

type quotaPreviousPeriod struct {
	Window     Window    `json:"window"`
	ObservedAt time.Time `json:"observed_at"`
	// Supersedes names the delivery of the current usage window this newer
	// saved provider observation replaces for display.
	Supersedes string `json:"supersedes,omitempty"`
	// marked records a present supersedes key; malformed records an entry that
	// failed decoding and only disputes its window.
	marked, malformed bool
}

// qualified reports whether p names a delivery it replaces, even an invalid one.
func (p quotaPreviousPeriod) qualified() bool { return p.marked || p.Supersedes != "" }

const supersedesCacheReplay = "cache_replay"

type quotaPreviousPeriods []quotaPreviousPeriod

func (periods *quotaPreviousPeriods) UnmarshalJSON(raw []byte) error {
	*periods = nil
	var elements []json.RawMessage
	if !strictJSON(raw, &elements) || elements == nil {
		return nil
	}
	decoded := make(quotaPreviousPeriods, 0, len(elements))
	for _, element := range elements {
		// Exact member names, no duplicates: a case alias or repeated key must
		// not turn a marked entry into a plain one or a null marker into a valid one.
		var wire struct {
			Window     jsontext.Value `json:"window"`
			ObservedAt jsontext.Value `json:"observed_at"`
			Supersedes jsontext.Value `json:"supersedes"`
		}
		var p quotaPreviousPeriod
		if jsonv2.Unmarshal(element, &wire, jsonv2.RejectUnknownMembers(true)) != nil {
			p.malformed = true
		} else {
			// A present qualifier must be a non-empty string: null, "" or another
			// type makes a marked entry, never a plain period.
			p.marked = wire.Supersedes != nil
			p.malformed = wire.Window == nil || wire.ObservedAt == nil || !strictJSON(wire.Window, &p.Window) ||
				!strictJSON(wire.ObservedAt, &p.ObservedAt) ||
				p.marked && (wire.Supersedes.Kind() != jsontext.KindString || !strictJSON(wire.Supersedes, &p.Supersedes) || p.Supersedes == "")
		}
		if p.malformed {
			// Keep a readable window ID so the malformed entry still disputes its window.
			var id struct {
				Window struct {
					ID string `json:"id"`
				} `json:"window"`
			}
			_ = json.Unmarshal(element, &id)
			p = quotaPreviousPeriod{Window: Window{ID: id.Window.ID}, marked: p.marked, malformed: true}
		}
		decoded = append(decoded, p)
	}
	*periods = decoded
	return nil
}

// quotaHistoryFrom is the earliest observation time a row's previous periods
// may have: the CLI's verified earlier capture when it precedes the current
// generation, otherwise the generation itself.
func quotaHistoryFrom(generation, since quotaRecordTime) time.Time {
	if generation.IsZero() || since.IsZero() || !since.Before(generation.Time) {
		return generation.Time
	}
	return since.Time
}

// checked keeps the previous periods observed at or after generation, the
// row's quotaHistoryFrom.
func (periods quotaPreviousPeriods) checked(tool string, generation time.Time, usage *Reading, now time.Time) quotaPreviousPeriods {
	if tool != "claude" || generation.IsZero() || generation.After(now) {
		return nil
	}
	var fallback *statuslineFallback
	if usage != nil {
		fallback = usage.StatuslineFallback
	}
	var accepted quotaPreviousPeriods
	if periods != nil {
		accepted = quotaPreviousPeriods{}
	}
	// Entries that disagree about one window leave that window unselected.
	entries := map[string]int{}
	for _, p := range periods {
		entries[p.Window.ID]++
	}
	// Each entry is checked alone, so a rejected one keeps the other window's entry.
	plainRejected := false
	for _, p := range periods {
		w, at := p.Window, p.ObservedAt
		valid := !p.malformed && (w.ID == "five_hour" && w.Minutes == 300 || w.ID == "seven_day" && w.Minutes == 10080) &&
			validQuotaWindow(w) && !at.IsZero() && !at.Before(generation) && !at.After(now) &&
			now.Sub(at) < rememberedQuotaRetention && entries[w.ID] == 1 &&
			!usage.conflictReset(w.ID).After(now) && !(fallback.openAt(now) && fallback.matches(w.ID))
		if p.qualified() {
			valid = valid && usage.supersededByPrevious(p, now)
		} else if usage != nil && slices.ContainsFunc(usage.Windows, func(primary Window) bool { return primary.ID == w.ID }) {
			valid = false
		}
		if valid {
			accepted = append(accepted, p)
		}
		plainRejected = plainRejected || !valid && !p.qualified()
	}
	if len(accepted) == 0 && plainRejected {
		return nil
	}
	return accepted
}

// supersededByPrevious reports whether p is a newer provider observation of
// the replayed window with the same open reset. validateRecordTime has kept
// the replay's provider receipt only for a Claude cache replay.
func (r *Reading) supersededByPrevious(p quotaPreviousPeriod, now time.Time) bool {
	if p.Supersedes != supersedesCacheReplay || !r.hasLocalQuotaProvenance() || r.Source != "cache" ||
		r.Observation.claudeProviderAt().IsZero() || r.ObservedAt.IsZero() || !p.ObservedAt.After(r.ObservedAt) ||
		!p.ObservedAt.After(r.Observation.claudeProviderAt()) || !p.Window.ResetsAt.After(now) {
		return false
	}
	return slices.ContainsFunc(r.Windows, func(w Window) bool {
		return w.ID == p.Window.ID && w.Minutes == p.Window.Minutes && w.ResetsAt.Equal(p.Window.ResetsAt)
	})
}

func claudeQuotaObservation(row Account, now time.Time) time.Time {
	if row.Usage != nil && row.Usage.Source == "local" {
		return row.Usage.displayObservationTime()
	}
	return row.quotaResponseAt(now)
}

func rememberClaudePeriods(row, prior Account, now time.Time) []rememberedQuotaPeriod {
	if row.Tool != "claude" || row.Name == "" || row.QuotaGeneration.IsZero() || row.QuotaState == "credential_changed" || row.QuotaState == "clock_reversed" {
		return nil
	}
	matchingRegistration := row.key() == prior.key() && row.QuotaGeneration.Equal(prior.QuotaGeneration.Time) &&
		row.SharedConfigLoginAt.Equal(prior.SharedConfigLoginAt) && prior.QuotaState != "credential_changed" && prior.QuotaState != "clock_reversed"
	previousAt := claudeQuotaObservation(prior, now)
	currentAt := claudeQuotaObservation(row, now)
	selected := row.QuotaPreviousPeriods.checked(row.Tool, quotaHistoryFrom(row.QuotaGeneration, row.QuotaHistorySince), row.Usage, now)
	hasPreviousSelection := slices.ContainsFunc(selected, func(p quotaPreviousPeriod) bool {
		return p.Supersedes == "" && p.Window.ResetsAt.After(p.ObservedAt)
	})
	var periods []rememberedQuotaPeriod
	for _, id := range []string{"five_hour", "seven_day"} {
		var latest rememberedQuotaPeriod
		if i := slices.IndexFunc(selected, func(p quotaPreviousPeriod) bool { return p.Window.ID == id }); i >= 0 {
			p := selected[i]
			latest = rememberedQuotaPeriod{Window: p.Window, at: p.ObservedAt, selectedByCLI: true}
			// checked matched the replacement to the replayed window, so no other
			// evidence reconsiders it.
			if p.Supersedes != "" {
				latest.supersedesReplay = true
				periods = append(periods, latest)
				continue
			}
		}
		if latest.ResetsAt.IsZero() && !row.Usage.conflictReset(id).IsZero() {
			continue
		}
		present := row.Usage != nil && slices.ContainsFunc(row.Usage.Windows, func(w Window) bool { return w.ID == id })
		var fallback *statuslineFallback
		if row.Usage != nil {
			fallback = row.Usage.StatuslineFallback
		}
		hasFallback := fallback.matches(id) && (latest.at.IsZero() || fallback.openAt(now))
		if hasFallback && !fallback.Window.resetElapsed(now) {
			continue
		}
		covered := present || hasFallback
		if hasPreviousSelection && covered {
			continue
		}
		// A replay yields only to the CLI's supersedes entry, selected above.
		if present && (row.Usage.PreviousVerified || row.Usage.Source == "cache" && row.Usage.hasLocalQuotaProvenance() &&
			!row.Usage.ObservedAt.IsZero() && !row.Usage.ObservedAt.After(now)) {
			continue
		}
		consider := func(period rememberedQuotaPeriod) {
			w, at := period.Window, period.at
			if w.ID == id && validQuotaWindow(w) && at.After(latest.at) &&
				!at.Before(row.QuotaGeneration.Time) && !at.After(now) && now.Sub(at) < rememberedQuotaRetention {
				latest = period
			}
		}
		if matchingRegistration {
			if prior.Usage != nil && prior.Usage.StatuslineFallback != nil && !prior.Usage.StatuslineFallback.PriorCallback {
				f := prior.Usage.StatuslineFallback
				consider(rememberedQuotaPeriod{Window: f.Window, at: f.ObservedAt, callback: true})
			}
			for _, previous := range prior.rememberedPeriods {
				if previous.callback || covered && !previous.selectedByCLI {
					consider(previous)
				}
			}
			if !previousAt.IsZero() {
				callback := prior.Usage.Source == "local"
				if callback || covered {
					for _, w := range prior.Usage.Windows {
						consider(rememberedQuotaPeriod{Window: w, at: previousAt, callback: callback})
					}
				}
			}
		}
		// History can disambiguate a retained primary reading.
		if covered {
			for _, h := range row.QuotaHistory {
				if h.ID == id && len(h.Trend) != 0 {
					last := h.Trend[len(h.Trend)-1]
					consider(rememberedQuotaPeriod{Window: Window{ID: h.ID, Minutes: h.Minutes, Used: last.used, ResetsAt: h.latestReset()}, at: last.at})
				}
			}
		}
		periodAt := currentAt
		if hasFallback {
			present, periodAt = true, fallback.ObservedAt
		}
		if !latest.ResetsAt.IsZero() && (!present || latest.at.After(periodAt)) {
			periods = append(periods, latest)
		}
	}
	return periods
}

func (row Account) rememberedPeriod(id string) (rememberedQuotaPeriod, bool) {
	for _, period := range row.rememberedPeriods {
		if period.ID == id {
			return period, true
		}
	}
	return rememberedQuotaPeriod{}, false
}

func (a *App) rememberedQuotaDescription(period rememberedQuotaPeriod, now time.Time) string {
	observed := a.text("observed") + " " + a.fullResetTime(period.at)
	if !period.ResetsAt.After(period.at) {
		return a.text("quotaResetElapsed") + " " + a.fullResetTime(period.ResetsAt) + " · " + observed
	}
	description := a.previousWindowText(period.Window) + " · " + observed
	if period.ResetsAt.After(now) {
		description += " · " + duration(period.ResetsAt.Sub(now))
	}
	return description
}

func (a *App) rememberedQuotaMeter(c *ui.Context, p overviewPeriod) {
	t := c.Theme()
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Tooltip(p.tooltip).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(t.TextMuted).Children(func() {
			ui.Text(c, windowName(p.window)).SingleLine().Shrink(0).FontSize(t.Rem(.85))
			a.overviewResetCountdown(c, p.countdown, p.description)
			ui.Text(c, p.value).SingleLine().Shrink(0).FontSize(t.Rem(.85)).Description(p.description)
		})
		a.meterBar(c, p.owner, p.window, true, p.held).Height(t.Space(.75)).Radius(t.Space(.375)).AccessHidden(true)
	})
}

// Keep a display-only local window out of provider forecasts and response history.
func (row Account) statuslinePeriod() *statuslineFallback {
	if row.Usage == nil || row.Usage.StatuslineFallback == nil {
		return nil
	}
	f := row.Usage.StatuslineFallback
	if _, superseded := row.rememberedPeriod(f.Window.ID); superseded {
		return nil
	}
	return f
}

func (row Account) openStatuslinePeriod(now time.Time) *statuslineFallback {
	f := row.statuslinePeriod()
	if !f.openAt(now) {
		return nil
	}
	return f
}

func (f *statuslineFallback) openAt(now time.Time) bool {
	return f != nil && (!f.PriorCallback || f.Window.ResetsAt.After(now))
}

func (f *statuslineFallback) matches(id string) bool { return f != nil && f.Window.ID == id }

func (f *statuslineFallback) localAccount(row Account) Account {
	return Account{Tool: row.Tool, Name: row.Name, Usage: &Reading{
		Source: "local", ObservedAt: f.ObservedAt, Windows: []Window{f.Window},
		Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
		fromWatch:   row.QuotaState != "",
	}}
}

func (a *App) statuslinePeriodDescription(f *statuslineFallback) string {
	return windowName(f.Window) + " " + usagePercent(f.Window.Used) + " · " + a.text("sourceLocal") + " · " + a.fullResetTime(f.ObservedAt)
}
