package overview

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// PreviousOverviewSnapshot is recorded evidence, independent of current account
// identity, authentication, selection and forecasts. It exists only in memory.
type PreviousOverviewSnapshot struct {
	ObservedAt time.Time
	Records    []PreviousOverviewRecord
}
type PreviousOverviewRecord struct {
	Tool, Name, Source string
	ObservedAt         time.Time
	RecordedAt         time.Time
	Windows            []Window
}

func (a *App) discardPrevious() { a.previousOverview = nil; a.previousOpen = false }

func inventoryKeys(rows []Account) []string {
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, row.key())
	}
	slices.Sort(keys)
	return keys
}

func (a *App) replaceOverview(rows []Account) {
	a.accountInventory.clearReading()
	a.replaceOverviewRows(rows)
}

func (a *App) replaceOverviewRows(rows []Account) {
	a.noteGlobalSelection(rows)
	a.reconcileOrdinaryClaudeStore(rows)
	a.sharedClaudeUsage = nil
	a.isolatedSelections = nil
	a.closeClaudeTimeline()
	inventoryChanged := !slices.Equal(inventoryKeys(a.Accounts), inventoryKeys(rows))
	if inventoryChanged {
		a.cancelOfficialQuotaCheck()
	}
	if preview := a.pinPreview; preview != nil &&
		(inventoryChanged || !slices.Equal(pinActiveUnboundAccounts(a.Accounts, preview.accounts), pinActiveUnboundAccounts(rows, preview.accounts))) {
		focusRead := a.projectPinPlanActionFocused()
		a.DismissProjectPinPreview()
		if focusRead {
			a.focusProjectRead()
		}
	}
	invalid := a.historyInvalid || !a.live || inventoryChanged
	lost := false
	now := a.Now()
	for i, row := range rows {
		var prior Account
		if a.previousOverview != nil && row.Usage != nil {
			for _, record := range a.previousOverview.Records {
				if record.Tool == row.Tool && record.Name == row.Name && record.Source != row.Usage.Source {
					invalid = true
				}
			}
		}
		if row.QuotaState == "credential_changed" {
			invalid = true
		}
		for _, old := range a.Accounts {
			if row.key() == old.key() {
				if a.live && !a.historyInvalid {
					prior = old
				}
				if a.live && a.claudeSessionSnapshot.supplied &&
					(old.GlobalMode == "shared" || old.GlobalMode == "isolated") &&
					(row.GlobalMode == "shared" || row.GlobalMode == "isolated") &&
					(old.Active != row.Active || old.GlobalMode != row.GlobalMode || old.IsolatedAccount != row.IsolatedAccount) {
					a.DismissClaudeSessionSnapshot()
				}
				if row.key() == a.selected && (old.Active != row.Active || row.QuotaState == "credential_changed") {
					a.cancelOfficialQuotaCheck()
				}
				if old.Usage != nil && len(old.Usage.Windows) > 0 && (row.Usage == nil || len(row.Usage.Windows) == 0) {
					lost = true
				}
				if row.Usage != nil {
					for _, previous := range pastWindows(old, now) {
						if !slices.ContainsFunc(row.Usage.Windows, func(w Window) bool {
							return windowKey(w.ID, w.Minutes) == windowKey(previous.ID, previous.Minutes) && w.ResetsAt.Equal(previous.ResetsAt)
						}) {
							lost = true
						}
					}
				}
				if old.Usage != nil && row.Usage != nil && old.Usage.Source != row.Usage.Source {
					invalid = true
				}
			}
		}
		// The projection remains independent of the retained display records.
		rows[i].Usage = cloneReading(row.Usage)
		if row.Usage != nil && len(row.Usage.WindowConflicts) != 0 {
			rows[i].QuotaHistory = slices.DeleteFunc(slices.Clone(row.QuotaHistory), func(period Forecast) bool {
				reset := row.Usage.conflictReset(period.ID)
				return !reset.IsZero() && (period.LatestResetsAt.IsZero() || period.LatestResetsAt.Equal(reset))
			})
		}
		// After a switch or clear, prior is empty and saved history waits for the
		// next report. The report's own validated CLI selection applies now.
		remembered := row
		if a.historyInvalid {
			remembered.QuotaHistory = nil
		}
		rows[i].rememberedPeriods = rememberClaudePeriods(remembered, prior, now)
	}
	if invalid {
		a.discardPrevious()
	} else if lost {
		previous := &PreviousOverviewSnapshot{ObservedAt: a.accountObservedAt}
		for _, old := range a.Accounts {
			if old.Usage == nil || len(old.Usage.Windows) == 0 {
				continue
			}
			previous.Records = append(previous.Records, PreviousOverviewRecord{
				Tool: old.Tool, Name: old.Name, Source: old.Usage.Source,
				ObservedAt: old.Usage.ObservedAt, RecordedAt: old.Usage.recordedAt(),
				Windows: append([]Window(nil), old.Usage.Windows...),
			})
		}
		if len(previous.Records) > 0 {
			a.previousOverview = previous
			a.previousOpen = false
		}
	}
	if previous := a.previousOverview; previous != nil {
		current := indexAccounts(rows)
		for i := range previous.Records {
			record := &previous.Records[i]
			row := current[record.Tool+"/"+record.Name]
			if row.Usage != nil && len(row.Usage.WindowConflicts) != 0 {
				record.Windows = slices.DeleteFunc(record.Windows, func(w Window) bool {
					return !w.ResetsAt.IsZero() && row.Usage.conflictReset(w.ID).Equal(w.ResetsAt)
				})
			}
		}
		previous.Records = slices.DeleteFunc(previous.Records, func(record PreviousOverviewRecord) bool { return len(record.Windows) == 0 })
		if len(previous.Records) == 0 {
			a.discardPrevious()
		}
	}
	a.historyInvalid = false
	a.Accounts = rows
}

func cloneReading(reading *Reading) *Reading {
	if reading == nil {
		return nil
	}
	copy := *reading
	copy.Windows = slices.Clone(reading.Windows)
	copy.WindowConflicts = slices.Clone(reading.WindowConflicts)
	if reading.Observation != nil {
		observation := *reading.Observation
		copy.Observation = &observation
	}
	return &copy
}

func pastWindows(row Account, now time.Time) []Window {
	var out []Window
	if row.Usage != nil {
		for _, w := range row.Usage.Windows {
			if _, superseded := row.rememberedPeriod(w.ID); superseded {
				continue
			}
			if validQuotaWindow(w) && w.resetElapsed(now) {
				out = append(out, w)
			}
		}
	}
	return out
}

func (a *App) previousWindows(c *ui.Context, windows []Window) {
	for _, w := range windows {
		timedTextBy(c, func(form timeForm) string {
			return a.windowName(w) + a.separator() + a.previousWindowText(w, form)
		}).FontSize(c.Theme().Rem(.75)).TextColor(c.Theme().TextMuted)
	}
}

func (a *App) previousOverviewView(c *ui.Context) {
	p := a.previousOverview
	if p == nil {
		return
	}
	t := c.Theme()
	disclosure := ui.ButtonBase(c.Key("previous-overview")).FillWidth().Justify(ui.Start).Padding(t.Space(1)).Radius(t.Radius).Label(a.text("previousOverview")).Expanded(a.previousOpen).OnClick(func() { a.previousOpen = !a.previousOpen })
	if disclosure.Hovered() {
		disclosure.Background(t.SurfaceHover)
	}
	disclosure.Children(func() {
		ui.Row(c).Gap(t.Space(1)).Children(func() {
			angle := float32(180)
			if a.previousOpen {
				angle = -90
			}
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
			layout := "Jan 2 15:04"
			if a.Japanese {
				layout = "01/02 15:04"
			}
			snapshotTime := p.ObservedAt.Local().Format(layout)
			ui.Text(c, a.text("previousOverview")+a.separator()+snapshotTime).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		})
	})
	if !a.previousOpen {
		return
	}
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(1)).Children(func() {
		ui.Text(c, a.text("previousScope")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		for _, record := range p.Records {
			ui.Text(c, record.Tool+" / "+record.Name).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			a.previousWindows(c, record.Windows)
			a.readingEvidence(c, record)
		}
	})
}

func (a *App) readingEvidence(c *ui.Context, record PreviousOverviewRecord) {
	usage := Reading{Source: record.Source, ObservedAt: record.ObservedAt}
	if !record.RecordedAt.IsZero() {
		usage.Observation = &Observation{RecordedAt: quotaRecordTime{Time: record.RecordedAt}}
	}
	source := "sourceCache"
	switch usage.Source {
	case "local":
		source = "sourceLocal"
	case "app_server":
		source = "sourceAppServer"
	}
	text, exact := a.text(source)+a.separator()+a.text("ageUnknown"), ""
	if !usage.ObservedAt.IsZero() {
		text = a.text(source) + a.separator() + a.quotaEvidenceTime(&usage, localShortDateTime)
		exact = a.text(source) + a.separator() + a.quotaEvidenceTime(&usage, localDateTimeMinutes)
		if !record.RecordedAt.IsZero() {
			exact = a.quotaRecordingTimeDetails(&usage)
		}
	}
	if exact == "" {
		exact = text
	}
	timedText(c, text, exact).FontSize(c.Theme().Rem(.75)).TextColor(c.Theme().TextMuted)
}

func (a *App) previousWindowText(w Window, form timeForm) string {
	return a.text("previousReading") + " " + usagePercent(w.Used) + a.separator() + a.recordedResetDescription(w.ResetsAt, form)
}

func (a *App) nextWeeklyResetHint(row Account, w Window, now time.Time) string {
	const week = 7 * 24 * time.Hour
	// Claude's documented weekly cadence is fixed. Its five-hour window starts on use.
	if row.Tool != "claude" || w.ID != "seven_day" || w.Minutes != int(week/time.Minute) ||
		!w.resetElapsed(now) {
		return ""
	}
	next := w.ResetsAt.Add(week)
	if !next.After(now) {
		return ""
	}
	countdown := strings.Replace(compactDuration(next.Sub(now)), "d0h", "d", 1)
	if a.Japanese {
		countdown = japaneseResetDuration(countdown)
	}
	return a.text("estimatedNextReset") + a.separator() + countdown + a.separator() + a.exactMinuteTime(next)
}

func (a *App) previousDescription(row Account, now time.Time, includeUsage bool) string {
	windows := pastWindows(row, now)
	if len(windows) == 0 {
		return ""
	}
	description := a.text("previousPeriodHint")
	for _, w := range windows {
		description += a.separator() + a.windowName(w) + ": "
		if includeUsage {
			description += a.previousWindowText(w, exactForm)
		} else {
			description += a.recordedResetDescription(w.ResetsAt, exactForm)
		}
		if hint := a.nextWeeklyResetHint(row, w, now); hint != "" {
			description += a.separator() + hint
		}
	}
	if !row.Usage.ObservedAt.IsZero() {
		description += a.separator() + a.quotaEvidenceTime(row.Usage, localDateTimeMinutes)
	}
	return description
}
