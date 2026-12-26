package overview

import (
	"github.com/egoist/mygo/ui"
)

// listNoticeBand is the attention band above the account list. It gathers the
// stopped quota watch, the plaintext Claude login, the Claude login of another account and the moved
// plaintext login warnings, shows two and
// counts the rest; the count opens them. The band sorts by severity; the order
// below only breaks ties.
func (a *App) listNoticeBand(c *ui.Context) {
	var notices []notice
	for _, line := range []func() (notice, bool){
		func() (notice, bool) { return a.watchStoppedNotice(c) },
		a.claudePlaintextWarning,
		a.claudeLoginMismatchWarning,
		func() (notice, bool) { return a.claudePlaintextMovedNotice(c) },
	} {
		if n, ok := line(); ok {
			notices = append(notices, n)
		}
	}
	if len(notices) == 0 {
		return
	}
	t := c.Theme()
	ui.Box(c.Key("list-notices")).FillWidth().Padding(t.Space(.5), t.Space(2)).Children(func() { a.noticeBandIn(c, notices, true) })
}
