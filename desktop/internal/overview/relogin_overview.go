package overview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	reloginSummaryKey          = "relogin-summary"
	reloginQuickKey            = "relogin-quick"
	reloginSummaryBackKey      = "relogin-summary-back"
	reloginSummaryRowPrefix    = "relogin-summary:"
	inlineReloginAdvancedFocus = "inline-relogin-advanced"
)

func (a *App) inlineReloginAccount() (Account, bool) {
	if a.inlineReloginKey != "" {
		for _, row := range a.visibleAccounts() {
			if row.key() == a.inlineReloginKey && a.reloginGuideAvailable(row) &&
				(a.canBrowserRelogin(row) || a.canCopyInlineClaudeRelogin(row)) {
				return row, true
			}
		}
	}
	return Account{}, false
}

func (a *App) openInlineRelogin(row Account, anchor ui.Rect) {
	a.reloginGuideGeneration++
	a.inlineReloginKey = row.key()
	a.inlineReloginAnchor = anchor
	a.focusTarget = browserPrimaryFocus
	if action := a.browserReloginFor(row.key(), a.browserReloginScope(row, true)); action != nil {
		if action.cancel != nil && action.mode != "preview" {
			a.focusTarget = browserCancelFocus
			return
		}
		if action.status == "reloginBrowserApplyUnknown" {
			a.focusTarget = inlineReloginAdvancedFocus
			return
		}
	}
	if a.preferOrdinaryClaudeRelogin(row) || !a.canBrowserRelogin(row) && a.canCopyInlineClaudeRelogin(row) {
		a.focusTarget = claudeReloginCopyFocus
	}
}

func (a *App) preferOrdinaryClaudeRelogin(row Account) bool {
	return a.ordinaryClaudeReloginDue(row) && claudeReloginCommand(row) != "" && !a.reloginApprovalPending(row) &&
		a.browserReloginFor(row.key(), a.browserReloginScope(row, true)) == nil
}

func (a *App) canCopyInlineClaudeRelogin(row Account) bool {
	if !a.canCopyClaudeRelogin(row) {
		return false
	}
	if a.ordinaryClaudeReloginDue(row) || a.ordinaryUsesManagedCommand(row) != "" {
		return true
	}
	// A completed global review that cannot update here, or a refused global
	// Apply, routes to the terminal.
	if action := a.browserReloginFor(row.key(), browserGlobalScope); action != nil &&
		action.cancel == nil && a.browserReloginReviewCurrent(action, true) &&
		(action.mode == "preview" && a.browserReloginApplyMode(row, true) == "" || action.status == "reloginGlobalClaudeTerminalOnly") {
		return true
	}
	if action := a.browserReloginFor(row.key(), browserSharedScope); action != nil && action.status == "reloginBrowserApplyUnknown" {
		return false
	}
	return !a.ordinaryClaudeRowDeadline(row).IsZero()
}

func (a *App) closeInlineRelogin() {
	if key := a.inlineReloginKey; key != "" {
		a.inlineReloginKey = ""
		a.inlineReloginAnchor = ui.Rect{}
		a.discardBrowserReloginReview(true)
		a.focusTarget = a.reloginGuideFocus(key)
	}
}

func (a *App) inlineReloginPanel(c *ui.Context, row Account, background OverviewBackground) {
	t := c.Theme()
	title := a.text("reloginAction") + " · " + row.Tool + " / " + row.Name
	fill, edge := overviewRaisedSurface(c, background)
	_, height := c.Size()
	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("inline-relogin-backdrop")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Modal()
		if backdrop.OverlayShortcut(0, ui.KeyEscape) && !c.ShortcutRepeated() {
			a.closeInlineRelogin()
			return
		}
		inset := t.Space(2)
		backdrop.Children(func() {
			panel := ui.Column(c.Key(row.key())).Absolute().Left(inset).Right(inset).
				Radius(t.Radius*2).Clip().Background(fill).Border(1, edge).
				Shadow(0, 2, 10, 0, t.Background.Alpha(.55)).Role(ui.RoleDialog).Label(title)
			anchor := a.inlineReloginAnchor
			above, below := anchor.Y-2*inset, height-anchor.Y-anchor.H-2*inset
			switch {
			case anchor.H == 0 || max(above, below) < t.Rem(13):
				panel.Bottom(inset).MaxHeightPercent(85)
			case below >= above:
				panel.Top(anchor.Y + anchor.H + inset).MaxHeight(below)
			default:
				panel.Bottom(height - anchor.Y + inset).MaxHeight(above)
			}
			panel.Children(func() {
				ui.Row(c).FillWidth().Padding(t.Space(1), inset).Gap(t.Space(1)).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Text(c, title).Bold().Grow(1).Role(ui.RoleHeading).Level(2)
					label := a.text("reloginAdvanced")
					advanced := actionButtonBase(c.Key(inlineReloginAdvancedFocus), "settings", label, false).
						FocusBind(&a.focusTarget, inlineReloginAdvancedFocus).HandleInput(ignoreRepeatedActivation).OnClick(func() {
						if current, ok := a.inlineReloginAccount(); ok && current.key() == row.key() {
							a.closeInlineRelogin()
							a.showReloginGuide(row.key(), reloginFromOverview)
						}
					})
					ui.TooltipBase(c, advanced, func(tip ui.Element) {
						tip.Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius).
							Background(t.Text).TextColor(t.Background).FontSize(t.Rem(.85)).
							Children(func() { ui.Text(c, label) })
						if tip.OverlayShortcut(0, ui.KeyEscape) && !c.ShortcutRepeated() {
							a.closeInlineRelogin()
						}
					})
					actionButton(c.Key("inline-relogin-close"), "close", a.text("closeReloginPanel"), false).
						HandleInput(ignoreRepeatedActivation).OnClick(a.closeInlineRelogin)
				})
				ui.Scroll(c.Key("inline-relogin-content")).FillWidth().MinHeight(0).Shrink(1).Children(func() {
					ui.Column(c).FillWidth().Padding(0, inset, inset).Gap(t.Space(1)).Children(func() {
						ordinaryFirst := a.preferOrdinaryClaudeRelogin(row)
						if ordinaryFirst {
							a.claudeTerminalReloginView(c, row, true)
						}
						if a.canBrowserRelogin(row) {
							credential := a.reloginScopeText(row.Tool, a.browserReloginScope(row, true), "reloginInlineScope") + " · " + a.credentialSummary(row)
							if row.Tool == "codex" {
								// The managed login status does not describe the ordinary login.
								if a.browserReloginScope(row, true) != browserGlobalScope {
									ui.Text(c, a.loginStatusDescription(row)).FontSize(t.Rem(.85))
								}
								credential = a.text("authSnapshot") + ": " + a.credentialSummary(row)
							}
							ui.Text(c, credential).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
							if row.RequestAuthentication == quotaRequestAuthRejected {
								ui.Text(c, a.text("reloginRequestRejected")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
							}
							a.browserReloginView(c, row, true)
						}
						if !ordinaryFirst && a.canCopyInlineClaudeRelogin(row) {
							a.claudeTerminalReloginView(c, row, true)
						}
					})
				})
			})
		})
	})
}

func (a *App) isReloginOverviewCandidate(row Account) bool {
	credential := savedCredentialForReloginWarning(row)
	return a.reloginGuideAvailable(row) && (a.ordinaryClaudeReloginDue(row) || credential == "stale" || credential == "expiring")
}

func (a *App) reloginOverviewAccounts() (accounts, candidates []Account) {
	var expiring []Account
	for _, row := range a.Accounts {
		if !a.reloginGuideAvailable(row) {
			continue
		}
		accounts = append(accounts, row)
		switch {
		case a.ordinaryClaudeReloginDue(row), savedCredentialForReloginWarning(row) == "stale":
			candidates = append(candidates, row)
		case savedCredentialForReloginWarning(row) == "expiring":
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
	a.requestAccountInventory()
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
		var stale, soon int
		ordinary := false
		for _, row := range candidates {
			ordinary = ordinary || a.ordinaryClaudeReloginDue(row)
			switch savedCredentialForReloginWarning(row) {
			case "stale":
				stale++
			case "expiring":
				soon++
			}
		}
		labels := []string{label}
		if stale > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryExpired"), stale))
		}
		if soon > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryExpiring"), soon))
		}
		if ordinary {
			labels = append(labels, a.text("reloginOrdinaryClaudeDue"))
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

func (a *App) reloginOverviewStatus(row Account, savedWarning bool) string {
	deadline := a.ordinaryClaudeDeadlineLabel(a.ordinaryClaudeRowDeadline(row))
	if a.ordinaryClaudeReloginDue(row) {
		label := a.text("reloginOrdinaryClaudeDue")
		if deadline != "" {
			label += " · " + deadline
		}
		return label
	}
	if deadline != "" {
		return deadline
	}
	if usesClaudeSharedLoginForWarning(row) {
		return a.sharedLoginCompact(row)
	}
	saved := a.credentialSummary(row)
	if !a.live || row.Tool != "codex" {
		return saved
	}
	now := a.Now()
	status := a.text("codexLoginScope") + " · " + a.codexLoginLabel(row)
	if row.managedLogin.stateAt(now) == "" {
		at := a.quotaAuthenticationAt(row, now)
		switch {
		case row.LiveFileStatus == quotaLiveFileSampled && !at.IsZero():
			status = a.text("quotaLiveFileAuthCompact")
		case row.Credential != "":
			return saved
		case a.collectionState == "collecting" && !a.failed && !a.accountInventory.watchConflict && !at.IsZero() && !responseTooOld(at, now):
			return a.text("quotaRequestAuthCompact")
		}
	}
	if savedWarning {
		status += " · " + a.text("authSnapshot") + ": " + saved
	}
	return status
}

func (a *App) reloginOverviewList(c *ui.Context, rows []Account) {
	t := c.Theme()
	ui.Scroll(c.Key("relogin-overview-list")).FillWidth().Grow(1).Label(a.text("reloginGuide")).Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(2), t.Space(2)).Gap(t.Space(1)).Children(func() {
			for _, row := range rows {
				label := a.text("reloginGuide") + " · " + row.Tool + " / " + row.Name
				key := reloginSummaryRowPrefix + row.key()
				description := a.credentialDescription(row)
				savedWarning := a.isReloginOverviewCandidate(row)
				quotaRejected := a.live && row.Tool == "codex" && row.RequestAuthentication == quotaRequestAuthRejected
				if quotaRejected {
					description += " · " + a.text("quotaRowAuthRejected")
				}
				ui.ButtonBase(c.Key(key)).FillWidth().Radius(t.Radius).Padding(t.Space(1.5)).Background(t.Surface).
					Label(label).Description(description).FocusBind(&a.focusTarget, key).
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
						status := a.reloginOverviewStatus(row, savedWarning)
						if quotaRejected {
							status += " · " + a.text("quotaRowAuthRejected")
						}
						if status != "" {
							statusColor := t.TextMuted
							if savedWarning && (a.ordinaryClaudeReloginDue(row) || a.ordinaryClaudeRowDeadline(row).IsZero()) ||
								row.managedLogin.stateAt(a.Now()) == codexLoginRequired || quotaRejected {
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
