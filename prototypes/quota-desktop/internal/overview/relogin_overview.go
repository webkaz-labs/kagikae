package overview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	reloginSummaryKey       = "relogin-summary"
	reloginQuickKey         = "relogin-quick"
	reloginSummaryBackKey   = "relogin-summary-back"
	reloginSummaryRowPrefix = "relogin-summary:"
)

func (a *App) isReloginOverviewCandidate(row Account) bool {
	credential := savedCredentialForReloginWarning(row)
	return a.reloginGuideAvailable(row) && (credential == "stale" || credential == "expiring")
}

func usesClaudeSharedLoginForWarning(row Account) bool {
	return row.Tool == "claude" && !row.SharedConfigLoginAt.IsZero() &&
		(row.GlobalMode != "isolated" || row.IsolatedAccount != row.Name)
}

func savedCredentialForReloginWarning(row Account) string {
	if usesClaudeSharedLoginForWarning(row) {
		return ""
	}
	return row.Credential
}

func (a *App) reloginOverviewAccounts() (accounts, candidates []Account) {
	var expiring []Account
	for _, row := range a.Accounts {
		if !a.reloginGuideAvailable(row) {
			continue
		}
		accounts = append(accounts, row)
		switch savedCredentialForReloginWarning(row) {
		case "stale":
			candidates = append(candidates, row)
		case "expiring":
			expiring = append(expiring, row)
		}
	}
	return accounts, append(candidates, expiring...)
}

func (a *App) reloginOverviewRows(accounts, candidates []Account) []Account {
	if a.reloginOverviewAll {
		return accounts
	}
	return candidates
}

func (a *App) reloginSummaryReturnFocus(key string) string {
	accounts, candidates := a.reloginOverviewAccounts()
	rows := a.reloginOverviewRows(accounts, candidates)
	if len(rows) == 0 {
		return overviewFilterKey + a.filter
	}
	if a.reloginOverviewOpen && slices.ContainsFunc(rows, func(row Account) bool { return row.key() == key }) {
		return reloginSummaryRowPrefix + key
	}
	return reloginToggleKey(candidates)
}

func reloginToggleKey(candidates []Account) string {
	if len(candidates) == 0 {
		return reloginQuickKey
	}
	return reloginSummaryKey
}

func (a *App) reconcileReloginOverview(c *ui.Context, rows, accounts, candidates []Account) {
	wasOpen := a.reloginOverviewOpen
	if len(rows) == 0 {
		a.reloginOverviewOpen = false
		a.reloginOverviewAll = false
	}
	validFocus := func(focus string) bool {
		key, row := strings.CutPrefix(focus, reloginSummaryRowPrefix)
		if row {
			return a.reloginOverviewOpen && slices.ContainsFunc(rows, func(row Account) bool { return row.key() == key })
		}
		switch focus {
		case reloginSummaryKey, reloginQuickKey:
			return len(accounts) != 0 && focus == reloginToggleKey(candidates)
		case reloginSummaryBackKey:
			return a.reloginOverviewOpen
		default:
			return true
		}
	}
	if validFocus(a.focusTarget) {
		return
	}
	if focused := ui.FocusedValue(c, &a.focusTarget); focused != "" && validFocus(focused) {
		a.focusTarget = focused
	} else if len(rows) != 0 || !wasOpen && len(accounts) != 0 &&
		(a.focusTarget == reloginSummaryKey || a.focusTarget == reloginQuickKey) {
		a.focusTarget = reloginToggleKey(candidates)
	} else {
		a.focusTarget = overviewFilterKey + a.filter
	}
}

func (a *App) closeReloginOverview() {
	a.reloginOverviewOpen = false
	a.reloginOverviewAll = false
	_, candidates := a.reloginOverviewAccounts()
	a.focusTarget = reloginToggleKey(candidates)
}

func (a *App) openReloginOverview() {
	accounts, candidates := a.reloginOverviewAccounts()
	if len(accounts) == 0 {
		return
	}
	a.reloginOverviewOpen = true
	a.reloginOverviewAll = len(candidates) == 0
	a.focusTarget = reloginToggleKey(candidates)
	if a.reloginOverviewAll {
		a.focusTarget = reloginSummaryRowPrefix + accounts[0].key()
	}
}

func reloginIconButton(c *ui.Context, label string, warning bool) ui.Element {
	t := c.Theme()
	button := managementIconAction(c, "key", label)
	if c.Preferences().HighContrast {
		if warning {
			button.TextColor(t.Surface)
			drawIconCircle(button, t.Text, t.Text)
		}
		return button
	}
	if warning {
		return button.TextColor(t.Warning)
	}
	return button.TextColor(t.TextMuted)
}

func (a *App) reloginOverviewToggle(c *ui.Context, candidates []Account) {
	label := a.text("reloginAction")
	key := reloginToggleKey(candidates)
	if len(candidates) != 0 {
		stale := 0
		for _, row := range candidates {
			if row.Credential == "stale" {
				stale++
			}
		}
		labels := []string{label}
		if stale > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryExpired"), stale))
		}
		if soon := len(candidates) - stale; soon > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryExpiring"), soon))
		}
		label = strings.Join(labels, " · ")
	}
	reloginIconButton(c.Key(key), label, len(candidates) != 0).
		Role(ui.RoleDisclosure).Expanded(a.reloginOverviewOpen).Description(a.text("reloginScope")).
		FocusBind(&a.focusTarget, key).HandleInput(ignoreRepeatedActivation).OnClick(func() {
		if a.reloginOverviewOpen {
			a.closeReloginOverview()
		} else {
			a.openReloginOverview()
		}
	})
}

func (a *App) reloginOverviewList(c *ui.Context, rows []Account) {
	t := c.Theme()
	ui.Scroll(c.Key("relogin-overview-list")).FillWidth().Grow(1).Label(a.text("reloginGuide")).Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(2), t.Space(2)).Gap(t.Space(1)).Children(func() {
			for _, row := range rows {
				label := a.text("reloginGuide") + " · " + row.Tool + " / " + row.Name
				key := reloginSummaryRowPrefix + row.key()
				ui.ButtonBase(c.Key(key)).FillWidth().Radius(t.Radius).Padding(t.Space(1.5)).Background(t.Surface).
					Label(label).Description(a.credentialDescription(row)).FocusBind(&a.focusTarget, key).
					HandleInput(ignoreRepeatedActivation).OnClick(func() {
					for _, current := range a.Accounts {
						if current.key() == row.key() && a.reloginGuideAvailable(current) &&
							(a.reloginOverviewAll || a.isReloginOverviewCandidate(current)) {
							a.showReloginGuide(current.key(), reloginFromOverviewSummary)
							return
						}
					}
				}).Children(func() {
					ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
						toolIdentity(c, row.Tool)
						ui.Text(c, row.Name).Bold().Grow(1)
						status := a.credentialSummary(row)
						if usesClaudeSharedLoginForWarning(row) {
							status = a.text("claudeSharedLoginDeadlineUnknown")
						}
						if status != "" {
							statusColor := t.TextMuted
							if a.isReloginOverviewCandidate(row) {
								statusColor = t.Warning
							}
							ui.Text(c, status).FontSize(t.Rem(.8)).TextColor(statusColor)
						}
						ui.Icon(c, actionIcons["back"]).Size(11, 11).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
					})
				})
			}
		})
	})
}
