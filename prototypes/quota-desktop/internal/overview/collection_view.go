package overview

import (
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) collectionStatus() string {
	text := a.text("collection_" + a.collectionState)
	if a.collectionWarning {
		text += " · " + a.text("collectionWarning")
	}
	return text
}

func (a *App) collectionMenu(m *ui.Menu) {
	if a.Collector == nil {
		return
	}
	m.Separator()
	m.Item(a.collectionStatus()).Disabled(true)
	m.Item(a.text("collectionPolicy")).Disabled(true)
	m.Item(a.text("conditionalPace")).Disabled(true)
	enabled := a.collectionEnabled && a.collectionState != "demo"
	key := "collectionStart"
	if enabled {
		key = "collectionStop"
	}
	if m.Item(a.text(key)).Disabled(a.collectionBusy || a.switchApplying).Chosen() {
		a.SetCollectionEnabled(!enabled)
	}
	if m.Item(a.text("collectionClear")).Disabled(a.collectionBusy || a.switchApplying).Chosen() {
		a.ClearCollection()
	}
}

func (a *App) quotaDetail(c *ui.Context, row Account, now time.Time) {
	if row.QuotaState == "" {
		return
	}
	t := c.Theme()
	ui.Text(c, a.text("conditionalPace")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	for _, w := range currentWindows(row, now) {
		ui.Text(c, windowName(w)+": "+a.forecastExplanation(row, w, now)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if row.Usage != nil && row.Usage.Observation != nil {
		o := row.Usage.Observation
		if o.TimeBasis == "client_response" && !o.At.IsZero() {
			ui.Text(c, a.text("clientResponseTime")+": "+o.At.Local().Format("2006-01-02 15:04:05 MST (UTC-07:00)")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		} else {
			ui.Text(c, a.text("responseTimeUnknown")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		}
	}
	if row.GlobalMode == "unknown" {
		ui.Text(c, a.text("selectionUnknown")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if row.GlobalMode == "isolated" {
		ui.Text(c, a.text("isolatedGlobal")+": "+row.IsolatedAccount).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
}

func globalMarked(row Account) bool {
	return row.Active || row.GlobalMode == "isolated" && row.IsolatedAccount == row.Name
}
