package overview

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// readingFacts draws the open Reading and authentication section: one table
// of labels and values for the current reading, the saved credential, the
// sign-in and earlier readings, then the notes that are sentences.
func (a *App) readingFacts(c *ui.Context, row Account, now time.Time, past []Window, hasStatuslinePeriod bool) {
	t := c.Theme()
	var current, saved, signIn, earlier factList
	a.readingNoteFacts(c, &current, row, now)
	a.responseTimeFact(c, &current, row, now)
	update := a.quotaRowUpdate(row, now)
	showUpdate := update.reason != "" && row.RequestAuthentication != quotaRequestAuthRejected
	if showUpdate {
		current.text(c, a.text("factUpdate"), update.text(a.separator()), "")
	}
	if a.live {
		a.credentialFacts(c, &saved, &signIn, row)
	}
	for _, w := range past {
		earlier.timed(c, a.windowName(w), func(form timeForm) string { return a.previousWindowText(w, form) })
	}
	if row.Usage != nil {
		for _, conflict := range row.Usage.WindowConflicts {
			earlier.timed(c, a.windowName(Window{ID: conflict.ID}), func(form timeForm) string {
				return a.lastStatuslineReading(row, conflict, now, true, form)
			})
		}
	}
	for _, period := range row.rememberedPeriods {
		if period.visibleAt(now) {
			earlier.timed(c, a.windowName(period.Window), func(form timeForm) string {
				return a.rememberedQuotaDescription(period, now, form)
			})
		}
	}
	factsTable(c,
		factSection{a.text("usageCurrentTitle"), current},
		factSection{a.text("authSnapshot"), saved},
		factSection{a.text("factSignIn"), signIn},
		factSection{a.text("factEarlier"), earlier},
	)

	// Notes are sentences, so they follow the table at full width.
	note := func(text string) ui.Element {
		return ui.Text(c, text).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if showUpdate && row.UnavailableReason == quotaClaudeWorkerWaitEnded && !a.localQuotaOnly() {
		detail := a.text("quotaClaudeWorkerWaitEndedDetail")
		if row.Usage != nil && len(row.Usage.Windows) > 0 {
			// Only a rendered reading is described as kept.
			detail += " " + a.text("quotaClaudeWorkerWaitEndedPrevious")
		}
		note(detail)
	}
	if (row.Usage == nil || len(row.Usage.Windows) == 0) && !hasStatuslinePeriod {
		note(a.text("noReadingHint"))
	}
	if !a.live {
		if text, ok := timedTextIf(c, func(form timeForm) string {
			_, description, _ := a.quotaAuthText(row, form)
			return description
		}); ok {
			text.FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	}
	if a.live && a.Reader == nil {
		note(a.text("managementUnconnected"))
	}
}
