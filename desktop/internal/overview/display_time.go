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

// shortTimes and exactTimes name the two forms a text helper writes its
// instants in: short for body text, exact for tooltips and accessibility
// descriptions.
const (
	shortTimes = true
	exactTimes = false
)

// timeLayout is the layout of an instant in the chosen form.
func timeLayout(short bool) string {
	if short {
		return localShortDateTime
	}
	return localDateTimeSeconds
}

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

// observedTime writes an observation instant: the short form, or the exact
// date, minute and weekday.
func (a *App) observedTime(at time.Time, short bool) string {
	if short {
		return shortTime(at)
	}
	return a.fullResetTime(at)
}

// resetMoment writes a reset instant: the short form with its weekday, or the
// exact date, minute and weekday.
func (a *App) resetMoment(at time.Time, short bool) string {
	if short {
		return a.localResetTime(at, true)
	}
	return a.fullResetTime(at)
}

// timedBy draws body text built in both forms.
func timedBy(c *ui.Context, build func(short bool) string) ui.Element {
	return timedText(c, build(shortTimes), build(exactTimes))
}

// timedText draws body text that writes its instants in the short form, with
// the exact form as its tooltip and accessibility description when they differ.
func timedText(c *ui.Context, text, exact string) ui.Element {
	if text == exact {
		return ui.Text(c, text)
	}
	return ui.Text(c, text).Description(exact).Tooltip(exact)
}
