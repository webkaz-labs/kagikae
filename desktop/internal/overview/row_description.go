package overview

import (
	"fmt"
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

func plainRowItem(text string) rowItem { return namedRowItem("", text) }

// namedRowItem is an item whose text has no instant.
func namedRowItem(name, text string) rowItem {
	return rowItem{name: name, text: func(timeForm) string { return text }}
}

// rowFacts are the facts of an Overview row that both its drawing and its
// description use, worked out once.
type rowFacts struct {
	windows         []Window
	mismatch        *claudeLoginMismatch
	login           rowLogin
	sharedOnly      bool // no window of its own, only the shared Claude reading
	rejectedReading bool // a rejected quota request over a reading that has a time
	fileSampled     bool // the reading came from the sampled live file, which the badge does not already say
}

func (a *App) rowFactsOf(row Account, now time.Time, badge string, dated bool) rowFacts {
	windows := currentWindows(row, now)
	return rowFacts{
		windows:    windows,
		mismatch:   a.claudeLoginMismatchFor(row),
		login:      a.rowLoginState(row, badge, dated),
		sharedOnly: len(windows) == 0 && row.Tool == "claude" && a.currentSharedClaudeQuota(now) != nil,
		rejectedReading: a.live && row.RequestAuthentication == quotaRequestAuthRejected && row.Usage != nil &&
			len(row.Usage.Windows) > 0 && !row.Usage.ObservedAt.IsZero(),
		fileSampled: badge != a.text("quotaLiveFileAuthCompact") && a.hasFileQuotaAuthentication(row, now),
	}
}

// write is the item as a sentence in form: its name, then its text.
func (i rowItem) write(form timeForm) string { return joinName(i.name, i.text(form)) }

func joinName(name, text string) string { return strings.TrimSpace(name + " " + text) }

// rowDescription is an account row's accessible description. It opens with the
// login state the row names in words, then gives each item as a sentence of its
// own, with the instants in the short form the screen shows. The exact instants
// follow last, each under the name of its item, only for the items that have
// one. refreshAfter lists when a forecast note changes.
func (a *App) rowDescription(row Account, now time.Time, indicator string, marked bool, facts rowFacts) (description string, refreshAfter []time.Duration) {
	var sentences []string
	lead := facts.login.lead(a)
	if lead != "" {
		sentences = append(sentences, lead)
	}
	if facts.mismatch != nil {
		sentences = append(sentences, a.claudeLoginMismatchBadge(facts.mismatch))
	}
	items, refreshAfter := a.rowDetailItems(row, now, indicator, marked, facts, lead)
	var exact []string
	for _, item := range items {
		short := item.text(shortForm)
		if short == "" {
			continue
		}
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
// form: the parts that differ, split where joinParts joins (at a separator, and
// after a Japanese sentence). A part that is a bare instant (it
// begins with a digit) brings the part before it, which says what the instant
// is. An item whose parts do not line up gives its whole exact text. It is ""
// when the two forms agree.
func (a *App) differingParts(short, exact string) string {
	if short == exact {
		return ""
	}
	shortParts, exactParts := a.splitParts(short), a.splitParts(exact)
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

// splitParts splits text at the boundaries joinParts joins at: its separator,
// and in Japanese the end of a sentence, which takes no separator.
func (a *App) splitParts(text string) []string {
	var parts []string
	for _, part := range strings.Split(text, a.separator()) {
		if a.Japanese {
			for part != "" {
				sentence, rest, found := strings.Cut(part, "。")
				if !found {
					parts = append(parts, part)
					break
				}
				parts = append(parts, sentence+"。")
				part = rest
			}
			continue
		}
		parts = append(parts, part)
	}
	return parts
}

// rowDetailItems lists what an account row says beyond its title, in the order
// the row reads. indicator is the row's update indicator before the reading and
// source notes join it; lead is what the description already opened with.
func (a *App) rowDetailItems(row Account, now time.Time, indicator string, marked bool, facts rowFacts, lead string) (items []rowItem, refreshAfter []time.Duration) {
	if indicator != "" {
		items = append(items, plainRowItem(indicator))
	}
	if marked && row.GlobalMode == "" {
		items = append(items, plainRowItem(a.text("globalRecorded")))
	}
	items = append(items, rowItem{text: func(form timeForm) string {
		_, description, _ := a.quotaAuthText(row, form)
		return a.withoutLead(description, lead)
	}})
	hasForecast := false
	old := a.readingStale(row, now)
	windows := facts.windows
	for _, window := range windows {
		name := a.windowName(window)
		displayStale := a.displayWindowStale(row, window, now)
		items = append(items, rowItem{name: name, text: func(form timeForm) string {
			return a.resetDescriptionIn(window, now, displayStale, form)
		}})
		if estimate := a.numericForecast(row, window, now); estimate != "" {
			items = append(items, namedRowItem(name, estimate))
			hasForecast = true
			continue
		}
		note := a.currentForecastNote(row, window, now, old)
		status := note.label
		if status == "" {
			status = a.compactForecastLabel(a.currentForecastState(row, window, now, old))
		}
		if status != "" {
			items = append(items, namedRowItem(name, status))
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
			if early := a.earlyResetItems(name, row.Usage.windowConflict(id), now); len(early) > 0 {
				items = append(items, early...)
				continue
			}
			items = append(items, rowItem{name: name, text: func(form timeForm) string { return a.statuslineConflictHintIn(row, id, now, form) }})
		} else if period, known := row.rememberedPeriod(id); !known || !period.visibleAt(now) {
			items = append(items, namedRowItem(name, a.text("unknown")))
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
	if facts.sharedOnly {
		items = append(items, plainRowItem(a.text("claudeSharedOnlyHint")))
	}
	if facts.rejectedReading && len(previous) == 0 {
		items = append(items, a.evidenceItem(row))
	}
	if facts.fileSampled {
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
		// The colon keeps the "window: value" form the row's help has always used.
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

// withoutLead drops the lead's words from the start of a description that
// opens with them, so that the description does not say them twice.
func (a *App) withoutLead(description, lead string) string {
	if lead == "" {
		return description
	}
	if description == lead {
		return ""
	}
	return strings.TrimPrefix(description, a.joinParts(lead, ""))
}

// earlyResetItems gives an unconfirmed early reset as two items, the stale
// value and the unconfirmed one, each named and each with its own observation
// time. It gives none when the conflict is no unconfirmed early reset.
func (a *App) earlyResetItems(window string, conflict windowConflict, now time.Time) []rowItem {
	if !conflict.isEarlyReset() {
		return nil
	}
	stale, unconfirmed, ok := conflict.earlyReset(now)
	if !ok {
		return nil
	}
	observed := a.text("observed") + " "
	return []rowItem{
		{name: joinName(window, a.text("earlyResetStale")), text: func(form timeForm) string {
			return a.joinParts(usagePercent(stale.Used), observed+a.observedTime(conflict.StaleReading.ObservedAt, form), a.recordedResetDescription(stale.ResetsAt, form))
		}},
		{name: joinName(window, fmt.Sprintf(a.text("earlyResetUnconfirmed"), usagePercent(unconfirmed.Used))), text: func(form timeForm) string {
			return observed + a.observedTime(conflict.Unconfirmed.ObservedAt, form)
		}},
	}
}
