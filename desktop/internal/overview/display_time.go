package overview

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	localDateTimeMinutes = "2006-01-02 15:04"
	localDateTimeSeconds = "2006-01-02 15:04:05"
	localDateTimePrecise = "2006-01-02 15:04:05.999999999"
	// localShortDateTime is how body text writes an instant.
	localShortDateTime = "01/02 15:04"
)

// shortTime is the body form of an instant; exactTime is the form its tooltip
// and accessibility description give.
func shortTime(at time.Time) string { return at.Local().Format(localShortDateTime) }

func exactTime(at time.Time) string { return at.Local().Format(localDateTimeSeconds) }

// timeForm is how a text helper writes its instants: short for body text,
// exact for tooltips and accessibility descriptions. Each helper below decides
// which exact layout its purpose gets.
type timeForm int

const (
	exactForm timeForm = iota
	shortForm
)

// deadlineDay is the date alone a status word gives a deadline.
func deadlineDay(at time.Time) string { return at.Local().Format("01/02") }

// expiringWord is the Overview and Management word for a saved login close to
// its deadline: "Expiring 01/02", or the word alone while the deadline is
// unknown.
func (a *App) expiringWord(deadline time.Time) string {
	word := a.text("savedAuthCompactExpiring")
	if deadline.IsZero() {
		return word
	}
	return word + " " + deadlineDay(deadline)
}

// timeLayoutOf is the layout of secondsTime, for a caller that formats through
// a layout.
func timeLayoutOf(form timeForm) string {
	if form == shortForm {
		return localShortDateTime
	}
	return localDateTimeSeconds
}

// secondsTime writes a saved login deadline, a check time or a response time:
// the short form, or the exact form with seconds.
func secondsTime(at time.Time, form timeForm) string {
	return at.Local().Format(timeLayoutOf(form))
}

// minuteLayout is the layout of a time written to the minute: the short form,
// or the exact date and minute.
func minuteLayout(form timeForm) string {
	if form == shortForm {
		return localShortDateTime
	}
	return localDateTimeMinutes
}

// minuteTime writes a shared-login or ordinary-deadline time: the short form,
// or the exact date and minute.
func minuteTime(at time.Time, form timeForm) string {
	if form == shortForm {
		return shortTime(at)
	}
	return at.Local().Format(localDateTimeMinutes)
}

// observedTime writes a reading's observation instant: the short form, or the
// exact date, minute and weekday.
func (a *App) observedTime(at time.Time, form timeForm) string {
	if form == shortForm {
		return shortTime(at)
	}
	return a.exactMinuteTime(at)
}

// resetTime writes a reset instant: the short form with its weekday, or the
// exact date, minute and weekday.
func (a *App) resetTime(at time.Time, form timeForm) string {
	if form == shortForm {
		return a.localResetTime(at, true)
	}
	return a.exactMinuteTime(at)
}

// exactMinuteTime is the exact date, minute and weekday of an instant.
func (a *App) exactMinuteTime(at time.Time) string {
	return at.Local().Format(localDateTimeMinutes) + " " + a.localWeekday(at)
}

// timedTextBy draws body text built in both forms.
func timedTextBy(c *ui.Context, build func(form timeForm) string) ui.Element {
	return timedText(c, build(shortForm), build(exactForm))
}

// timedTextIf is timedTextBy that draws nothing, and reports false, when the
// text is empty.
func timedTextIf(c *ui.Context, build func(form timeForm) string) (ui.Element, bool) {
	short, exact := build(shortForm), build(exactForm)
	if exact == "" {
		return ui.Element{}, false
	}
	return timedText(c, short, exact), true
}

// timedText draws body text that writes its instants in the short form, with
// the exact form as its tooltip and accessibility description when they differ.
func timedText(c *ui.Context, text, exact string) ui.Element {
	if text == exact {
		return ui.Text(c, text)
	}
	return ui.Text(c, text).Description(exact).Tooltip(exact)
}
