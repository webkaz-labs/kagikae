package overview

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// rowItem is one thing an account row says beyond its title. text writes it
// with its instants in the given form and without its name; name, when it has
// one, leads the item in the sentence and again in front of its exact instants.
// An instant with a meaning of its own is an item of its own, so that every
// instant is named once.
type rowItem struct {
	name string
	text func(form timeForm) string
}

func plainRowItem(text string) rowItem { return rowItem{text: func(timeForm) string { return text }} }

// write is the item as a sentence in form: its name, then its text.
func (i rowItem) write(form timeForm) string { return joinName(i.name, i.text(form)) }

func joinName(name, text string) string { return strings.TrimSpace(name + " " + text) }

// rowDescription is an account row's accessible description. It opens with the
// login state the row names in words, then gives each item as a sentence of its
// own, with the instants in the short form the screen shows. The exact instants
// follow last, each under the name of its item, only for the items that have
// one. refreshAfter lists when a forecast note changes.
func (a *App) rowDescription(row Account, now time.Time, indicator string, marked bool, login rowLogin) (description string, refreshAfter []time.Duration) {
	var sentences []string
	if lead := login.lead(a); lead != "" {
		sentences = append(sentences, lead)
	}
	if mismatch := a.claudeLoginMismatchFor(row); mismatch != nil {
		sentences = append(sentences, a.claudeLoginMismatchBadge(mismatch))
	}
	items, refreshAfter := a.rowDetailItems(row, now, indicator, marked, login.badge)
	var exact []string
	for _, item := range items {
		short := item.text(shortForm)
		sentences = append(sentences, joinName(item.name, short))
		if instants := a.differingParts(short, item.text(exactForm)); instants != "" {
			exact = append(exact, joinName(item.name, instants))
		}
	}
	if len(exact) > 0 {
		sentences = append(append(sentences, a.text("exactTimes")), exact...)
	}
	return a.sentences(sentences...), refreshAfter
}

// differingParts is what the exact form of an item says in place of its short
// form: the separated parts that differ. A part that is a bare instant (it
// begins with a digit) brings the part before it, which says what the instant
// is. An item whose parts do not line up gives its whole exact text. It is ""
// when the two forms agree.
func (a *App) differingParts(short, exact string) string {
	if short == exact {
		return ""
	}
	separator := a.separator()
	shortParts, exactParts := strings.Split(short, separator), strings.Split(exact, separator)
	if len(shortParts) != len(exactParts) {
		return exact
	}
	keep := make([]bool, len(exactParts))
	for i := range exactParts {
		if shortParts[i] == exactParts[i] {
			continue
		}
		keep[i] = true
		if first, _ := utf8.DecodeRuneInString(exactParts[i]); i > 0 && unicode.IsDigit(first) {
			keep[i-1] = true
		}
	}
	var differing []string
	for i, part := range exactParts {
		if keep[i] {
			differing = append(differing, part)
		}
	}
	return a.joinParts(differing...)
}

// rowDetailItems lists what an account row says beyond its title, in the order
// the row reads. indicator is the row's update indicator before the reading and
// source notes join it; badge is the row's login badge.
func (a *App) rowDetailItems(row Account, now time.Time, indicator string, marked bool, badge string) (items []rowItem, refreshAfter []time.Duration) {
	if indicator != "" {
		items = append(items, plainRowItem(indicator))
	}
	if marked && row.GlobalMode == "" {
		items = append(items, plainRowItem(a.text("globalRecorded")))
	}
	items = append(items, rowItem{text: func(form timeForm) string {
		_, description, _ := a.quotaAuthText(row, form)
		return description
	}})
	hasForecast := false
	old := a.readingStale(row, now)
	windows := currentWindows(row, now)
	for _, window := range windows {
		name := a.windowName(window)
		displayStale := a.displayWindowStale(row, window, now)
		items = append(items, rowItem{name: name, text: func(form timeForm) string {
			return a.resetDescriptionIn(window, now, displayStale, form)
		}})
		if estimate := a.numericForecast(row, window, now); estimate != "" {
			items = append(items, rowItem{name: name, text: func(timeForm) string { return estimate }})
			hasForecast = true
			continue
		}
		note := a.currentForecastNote(row, window, now, old)
		status := note.label
		if status == "" {
			status = a.compactForecastLabel(a.currentForecastState(row, window, now, old))
		}
		if status != "" {
			items = append(items, rowItem{name: name, text: func(timeForm) string { return status }})
		}
		if note.refreshAfter > 0 {
			refreshAfter = append(refreshAfter, note.refreshAfter)
		}
	}
	if hasForecast {
		items = append(items, plainRowItem(a.text("conditionalPace")))
	}
	previous := a.previousItems(row, now, len(windows) > 0)
	items = append(items, previous...)
	if len(previous) > 0 {
		// The previous periods carry their own reading time.
		if !row.Usage.ObservedAt.IsZero() {
			items = append(items, a.evidenceItem(row))
		}
	} else if len(windows) == 0 && !expectsOverviewPeriods(row) {
		items = append(items, plainRowItem(a.text("quotaUnsupported")))
	} else if len(windows) > 0 && (a.live || old) && !row.Usage.ObservedAt.IsZero() && indicator == "" {
		items = append(items, a.evidenceItem(row))
	}
	for _, id := range overviewMissingPeriods(row, windows, now) {
		name := a.windowName(Window{ID: id})
		if reset := row.Usage.conflictReset(id); reset.After(now) {
			items = append(items, rowItem{name: name, text: func(form timeForm) string { return a.statuslineConflictHintIn(row, id, now, form) }})
		} else if period, known := row.rememberedPeriod(id); !known || !period.visibleAt(now) {
			items = append(items, rowItem{name: name, text: func(timeForm) string { return a.text("unknown") }})
		}
	}
	if f := row.openStatuslinePeriod(now); f != nil && (len(windows) > 0 || len(pastWindows(row, now)) > 0) {
		items = append(items, rowItem{text: func(form timeForm) string { return a.statuslinePeriodDescription(f, form) }})
	}
	for _, period := range row.rememberedPeriods {
		if !period.visibleAt(now) {
			continue
		}
		name := a.windowName(period.Window)
		items = append(items, rowItem{name: name, text: func(form timeForm) string {
			description := a.rememberedQuotaDescription(period, now, form)
			if !period.ResetsAt.After(now) && period.ResetsAt.After(period.at) {
				description = a.joinParts(a.text("quotaResetElapsed"), description)
			}
			return description
		}})
		if !period.ResetsAt.After(now) {
			if next, ok := a.nextResetItem(row, period.Window, now); ok {
				items = append(items, next)
			}
		}
	}
	if len(windows) == 0 && row.Tool == "claude" && a.currentSharedClaudeQuota(now) != nil {
		items = append(items, plainRowItem(a.text("claudeSharedOnlyHint")))
	}
	if a.live && row.RequestAuthentication == quotaRequestAuthRejected && row.Usage != nil &&
		len(row.Usage.Windows) > 0 && !row.Usage.ObservedAt.IsZero() && len(previous) == 0 {
		items = append(items, a.evidenceItem(row))
	}
	if badge != a.text("quotaLiveFileAuthCompact") && a.hasFileQuotaAuthentication(row, now) {
		items = append(items, plainRowItem(a.text("quotaLiveFileSampled")))
	}
	return items, refreshAfter
}

// previousItems says that the readings are of periods that have ended, then
// gives each such window with its recorded reset (and its usage when the row
// has current windows) and, for a weekly window, the estimated next reset.
func (a *App) previousItems(row Account, now time.Time, includeUsage bool) []rowItem {
	windows := pastWindows(row, now)
	if len(windows) == 0 {
		return nil
	}
	items := []rowItem{plainRowItem(a.text("previousPeriodHint"))}
	for _, w := range windows {
		items = append(items, rowItem{name: a.windowName(w) + ":", text: func(form timeForm) string {
			if includeUsage {
				return a.previousWindowText(w, form)
			}
			return a.recordedResetDescription(w.ResetsAt, form)
		}})
		if next, ok := a.nextResetItem(row, w, now); ok {
			items = append(items, next)
		}
	}
	return items
}

// nextResetItem is the estimated next reset of a window, named as such so that
// its instant is not read as the window's own reset.
func (a *App) nextResetItem(row Account, w Window, now time.Time) (rowItem, bool) {
	next, countdown, ok := a.nextWeeklyReset(row, w, now)
	if !ok {
		return rowItem{}, false
	}
	return rowItem{name: joinName(a.windowName(w), a.text("estimatedNextReset")), text: func(form timeForm) string {
		return a.joinParts(countdown, a.resetTime(next, form))
	}}, true
}

// evidenceItem is the time of the row's reading.
func (a *App) evidenceItem(row Account) rowItem {
	return rowItem{text: func(form timeForm) string { return a.quotaEvidenceTime(row.Usage, minuteLayout(form)) }}
}
