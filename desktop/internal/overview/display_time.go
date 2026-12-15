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

// timedText draws body text that writes its instants in the short form, with
// the exact form as its tooltip and accessibility description when they differ.
func timedText(c *ui.Context, text, exact string) ui.Element {
	if text == exact {
		return ui.Text(c, text)
	}
	return ui.Text(c, text).Description(exact).Tooltip(exact)
}
