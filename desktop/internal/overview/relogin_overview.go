package overview

import (
	"cmp"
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
	} else if row.Tool == "codex" && a.canBrowserRelogin(row) && a.browserReloginScope(row, true) == browserGlobalScope {
		a.focusTarget = ordinaryCodexCopyFocus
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
		switch {
		case a.switchReloginShown(key):
			a.focusTarget = switchReloginKey
		case a.quickSwitchOpen:
			a.focusTarget = quickSwitchBackKey
		default:
			a.focusTarget = a.reloginGuideFocus(key)
		}
	}
}

func (a *App) inlineReloginPanel(c *ui.Context, row Account, background OverviewBackground) {
	t := c.Theme()
	title := a.joinParts(a.text("reloginAction"), row.Tool+" / "+row.Name)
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
							credential := a.joinParts(a.reloginScopeText(row.Tool, a.browserReloginScope(row, true), "reloginInlineScope"), a.credentialSummary(row))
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

// reloginTier orders the re-login list: the logins to renew first, then an
// approval due, then a deadline coming, then no warning.
type reloginTier int

const (
	reloginTierExpired reloginTier = iota
	reloginTierApproval
	reloginTierExpiring
	reloginTierClear
)

// reloginState is how the list sees one account. The word and its warning come
// from accountAuthWord, the judgement the Overview row and the Management
// accounts table share, so the three never disagree; the tier follows from them.
type reloginState struct {
	row  Account
	tier reloginTier
	word string
	// seen is the Overview row's own word when the saved credential's state
	// replaced it, kept for the detail line.
	seen      string
	candidate bool
}

func (a *App) reloginStateOf(row Account) reloginState {
	word, _, kind := a.accountAuth(row)
	state := reloginState{row: row, word: word}
	state.tier = reloginTierOfKind(kind)
	saved := savedCredentialForReloginWarning(row)
	// A Codex sign-in that is needed, with no saved credential to renew, shows
	// in the all-accounts list only.
	signInOnly := kind == authKindSignIn && !a.reloginApprovalPending(row) && saved != "stale" && saved != "expiring"
	candidate := state.tier != reloginTierClear && !signInOnly
	// A saved credential to renew keeps its account a candidate, as the key
	// counts it, when the Overview row words something else (an estimate, a
	// signed-in server login). The tier then follows the saved state, worded as
	// the accounts table words it.
	if savedWord, savedKind, ok := a.savedCredentialWord(row); ok && state.tier == reloginTierClear {
		state.tier, state.seen, state.word = reloginTierOfKind(savedKind), word, savedWord
		candidate = true
	}
	state.candidate = candidate && a.reloginGuideAvailable(row)
	return state
}

func reloginTierOfKind(kind authKind) reloginTier {
	switch kind {
	case authKindApproval:
		return reloginTierApproval
	case authKindRenew, authKindSignIn:
		return reloginTierExpired
	case authKindExpiring:
		return reloginTierExpiring
	}
	return reloginTierClear
}

// reloginOverviewStates is every account with a guide, ordered by tier (the
// account order within one), each judged once.
func (a *App) reloginOverviewStates() []reloginState {
	var states []reloginState
	for _, row := range a.Accounts {
		if a.reloginGuideAvailable(row) {
			states = append(states, a.reloginStateOf(row))
		}
	}
	slices.SortStableFunc(states, func(x, y reloginState) int { return cmp.Compare(x.tier, y.tier) })
	return states
}

func (a *App) isReloginOverviewCandidate(row Account) bool {
	return a.reloginStateOf(row).candidate
}

// reloginStateRows lists the accounts of states, and those that are candidates.
func reloginStateRows(states []reloginState) (accounts, candidates []Account) {
	for _, state := range states {
		accounts = append(accounts, state.row)
		if state.candidate {
			candidates = append(candidates, state.row)
		}
	}
	return accounts, candidates
}

// reloginOverviewAccounts returns every account with a guide and those that
// need attention, both in tier order.
func (a *App) reloginOverviewAccounts() (accounts, candidates []Account) {
	return reloginStateRows(a.reloginOverviewStates())
}

// reloginListStates is the states the list shows: the candidates, or every
// account when none is.
func (a *App) reloginListStates(states []reloginState) []reloginState {
	if a.reloginOverviewAll {
		return states
	}
	return reloginCandidateStates(states)
}

// reloginCandidateStates is the candidates among states, in their order.
func reloginCandidateStates(states []reloginState) []reloginState {
	return slices.DeleteFunc(slices.Clone(states), func(state reloginState) bool { return !state.candidate })
}

func (a *App) reloginSummaryReturnFocus(key string) string {
	states := a.reloginOverviewStates()
	rows, _ := reloginStateRows(a.reloginListStates(states))
	_, candidates := reloginStateRows(states)
	if len(rows) == 0 {
		return overviewFilterKey + a.filter
	}
	if a.reloginOverviewOpen && slices.ContainsFunc(rows, func(row Account) bool { return row.key() == key }) {
		return reloginSummaryRowPrefix + key
	}
	return reloginToggleKey(candidates)
}

func reloginToggleKey[T any](candidates []T) string {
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

func (a *App) reloginOverviewToggle(c *ui.Context, candidates []reloginState) {
	label := a.text("reloginAction")
	key := reloginToggleKey(candidates)
	if len(candidates) != 0 {
		var stale, approval, soon int
		ordinary := false
		for _, state := range candidates {
			due := a.ordinaryClaudeReloginDue(state.row)
			ordinary = ordinary || due
			switch state.tier {
			case reloginTierExpired:
				if !due {
					stale++
				}
			case reloginTierApproval:
				approval++
			case reloginTierExpiring:
				soon++
			}
		}
		labels := []string{label}
		if stale > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryExpired"), stale))
		}
		if approval > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryApproval"), approval))
		}
		if soon > 0 {
			labels = append(labels, fmt.Sprintf(a.text("reloginSummaryExpiring"), soon))
		}
		if ordinary {
			labels = append(labels, a.text("reloginOrdinaryClaudeDue"))
		}
		label = a.joinParts(labels...)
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

// reloginOverviewStatus is the account's status text, its parts joined.
func (a *App) reloginOverviewStatus(row Account, savedWarning bool) string {
	parts, _ := a.reloginOverviewStatusParts(row, savedWarning, false)
	return a.joinParts(parts...)
}

// reloginOverviewStatusParts is the status as its parts. savedOnly says the
// only part is the saved credential's own summary.
// With snapshotOnly the saved credential's part names the snapshot and not its
// value, for a row whose word already is the saved credential's state.
func (a *App) reloginOverviewStatusParts(row Account, savedWarning, snapshotOnly bool) (parts []string, savedOnly bool) {
	deadline := a.ordinaryClaudeDeadlineLabel(a.ordinaryClaudeRowDeadline(row))
	if a.ordinaryClaudeReloginDue(row) {
		parts = []string{a.text("reloginOrdinaryClaudeDue")}
		if deadline != "" {
			parts = append(parts, deadline)
		}
		return parts, false
	}
	if deadline != "" {
		return []string{deadline}, false
	}
	if usesClaudeSharedLoginForWarning(row) {
		return []string{a.sharedLoginCompact(row)}, false
	}
	saved := a.credentialSummary(row)
	if !a.live || row.Tool != "codex" {
		return []string{saved}, true
	}
	now := a.Now()
	parts = []string{a.text("codexLoginScope"), a.codexLoginLabel(row)}
	if row.managedLogin.stateAt(now) == "" {
		at := a.quotaAuthenticationAt(row, now)
		switch {
		case row.LiveFileStatus == quotaLiveFileSampled && !at.IsZero():
			parts = []string{a.text("quotaLiveFileAuthCompact")}
		case row.Credential != "":
			return []string{saved}, true
		case a.collectionState == "collecting" && !a.failed && !a.accountInventory.watchConflict && !at.IsZero() && !responseTooOld(at, now):
			return []string{a.text("quotaRequestAuthCompact")}, false
		}
	}
	if savedWarning {
		if snapshotOnly {
			parts = append(parts, a.text("authSnapshot"))
		} else {
			parts = append(parts, a.text("authSnapshot")+": "+saved)
		}
	}
	return parts, false
}

func (a *App) reloginOverviewList(c *ui.Context, states []reloginState) {
	t := c.Theme()
	ui.Scroll(c.Key("relogin-overview-list")).FillWidth().Grow(1).Label(a.text("reloginGuide")).Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(2), t.Space(2)).Gap(t.Space(1)).Children(func() {
			for _, state := range states {
				row := state.row
				label := a.joinParts(a.text("reloginGuide"), row.Tool+" / "+row.Name)
				key := reloginSummaryRowPrefix + row.key()
				description := a.credentialDescription(row)
				quotaRejected := a.live && row.Tool == "codex" && row.RequestAuthentication == quotaRequestAuthRejected
				if quotaRejected {
					description = a.joinParts(description, a.text("quotaRowAuthRejected"))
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
					ui.Column(c).FillWidth().Gap(t.Space(.5)).Children(func() {
						ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
							toolIdentity(c, row.Tool)
							ui.Text(c, row.Name).Bold().Grow(1)
							color := t.TextMuted
							if state.tier != reloginTierClear {
								color = t.Warning
							}
							stateWord(c, state.word, color, state.tier != reloginTierClear)
							ui.Icon(c, actionIcons["back"]).Size(11, 11).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
						})
						// The detail line keeps what the word does not say: the scope,
						// the deadline or a rejected quota request. It leaves out the
						// saved credential's summary, which the word restates, and any
						// part equal to the word.
						parts, savedOnly := a.reloginOverviewStatusParts(row, state.candidate, state.seen != "")
						if savedOnly && state.tier != reloginTierClear {
							parts = nil
						}
						// The Overview row's own word stays a part unless the parts already
						// carry it or an ordinary login deadline that elaborates it.
						if state.seen != "" && !slices.Contains(parts, state.seen) && a.ordinaryClaudeRowDeadline(row).IsZero() {
							parts = append([]string{state.seen}, parts...)
						}
						parts = slices.DeleteFunc(parts, func(part string) bool { return part == state.word })
						color := t.TextMuted
						if quotaRejected {
							color = t.Warning
							parts = append(parts, a.text("quotaRowAuthRejected"))
						}
						if len(parts) != 0 {
							ui.Text(c, a.joinParts(parts...)).FillWidth().FontSize(t.Rem(.75)).TextColor(color)
						}
					})
				})
			}
		})
	})
}
