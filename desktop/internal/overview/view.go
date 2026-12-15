package overview

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	overviewFilterKey         = "filter:"
	sharedClaudeDisclosureKey = "shared-claude-record"
	accountDrawerHeadingKey   = "account-drawer-heading"
	overviewSwitchSlotSize    = 28
	overviewSwitchBadgeSize   = 24
	overviewSwitchGlyphSize   = 16
)

func (a *App) View(c *ui.Context) {
	background := a.effectiveOverviewBackground(c)
	c.SetTheme(overviewTheme(c, background))
	t := c.Theme()
	now := a.Now()
	providers := a.overviewProviders(now)
	if !slices.Contains(providers, a.filter) {
		a.chooseFilter("")
	}
	shared := a.overviewSharedClaudeQuota(now)
	if shared == nil {
		a.sharedClaudeOpen = false
	}
	sharedFocusGone := a.focusTarget == sharedClaudeDisclosureKey && (shared == nil ||
		!slices.ContainsFunc(a.visibleAccounts(), func(row Account) bool { return row.Tool == "claude" }))
	claudeQuotaFocusGone := a.focusTarget == officialClaudeQuotaActionKey && !a.showOfficialClaudeQuota(now)
	if sharedFocusGone || claudeQuotaFocusGone {
		focused := ui.FocusedValue(c, &a.focusTarget)
		if focused == "" || focused == a.focusTarget {
			focused = overviewFilterKey + a.filter
		}
		a.focusTarget = focused
	}
	returningFromGuide := a.reloginGuideReturnPending
	a.reloginGuideReturnPending = false
	if key, wasGuide := strings.CutPrefix(a.focusTarget, reloginGuidePrefix); wasGuide {
		fallback := a.reloginGuideFocus(key)
		if !returningFromGuide && fallback != a.focusTarget {
			// A key event may have moved focus before the binding updates.
			if focused := ui.FocusedValue(c, &a.focusTarget); focused != "" && focused != a.focusTarget {
				fallback = focused
			}
		}
		a.focusTarget = fallback
	}
	wantedTool, wantsFilter := strings.CutPrefix(a.focusTarget, overviewFilterKey)
	if wantsFilter || a.focusTarget == "" {
		focused := ui.FocusedValue(c, &a.focusTarget)
		if tool, isFilter := strings.CutPrefix(focused, overviewFilterKey); isFilter && !slices.Contains(providers, tool) {
			a.focusTarget = overviewFilterKey + a.filter
		} else if wantsFilter && !slices.Contains(providers, wantedTool) {
			a.focusTarget = focused
		}
	}
	// Each account is judged once a frame; the key and the list share it.
	reloginStates := a.reloginOverviewStates()
	reloginAccounts, reloginCandidates := reloginStateRows(reloginStates)
	if len(reloginCandidates) != 0 {
		a.reloginOverviewAll = false
	}
	reloginListStates := a.reloginListStates(reloginStates)
	reloginRows, _ := reloginStateRows(reloginListStates)
	a.reconcileReloginOverview(c, reloginRows, reloginAccounts, reloginCandidates)
	if a.reloginOverviewOpen || a.accountInventory.watchConflict {
		a.readVisibleAccountInventory(c)
	}
	inlineRelogin, showInlineRelogin := a.inlineReloginAccount()
	if !showInlineRelogin {
		a.closeInlineRelogin()
	}
	var forecastAccount *Account
	if a.forecastDetail.event != "" {
		if a.live {
			for _, row := range a.visibleAccounts() {
				if row.key() == a.forecastDetail.account {
					forecastAccount = &row
					break
				}
			}
		}
		if forecastAccount == nil {
			a.returnToForecast()
		}
	}
	var forecastEvents []limitEvent
	if !a.quickSwitchOpen && forecastAccount == nil && (a.forecastOpen || a.live) {
		forecastEvents = a.limitEvents(now)
		if a.forecastOpen {
			a.revealForecastEvent(forecastEvents)
		}
	}
	showAccounts := !a.forecastOpen && forecastAccount == nil && !a.reloginOverviewOpen
	if c.WindowHidden() {
		// This also covers occlusion. Native hide events own the provider read.
		a.cancelSavedAuthCheck()
	} else {
		c.After(a.overviewFrameDelay(now))
	}
	lang, font := "en", ""
	if a.Japanese {
		lang = "ja"
		font = "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP"
	}
	c.OnShortcut(ui.Cmd, ui.KeyR, func() { a.refresh(a.cliIntent || a.live) })
	if !a.quickSwitchOpen && !a.reloginOverviewOpen {
		c.OnShortcut(ui.Cmd, ui.KeyF, a.openAccountSearch)
	}
	c.OnShortcut(0, ui.KeyEscape, func() {
		if c.ShortcutRepeated() {
			return
		}
		if a.quickSwitchOpen && a.quickSwitchDetails {
			a.quickSwitchDetails = false
			a.focusTarget = quickSwitchPreviewKey
		} else if a.quickSwitchOpen {
			a.backFromQuickSwitch()
		} else if a.reloginOverviewOpen {
			a.closeReloginOverview()
		} else if a.accountSearchOpen && a.focusTarget == "account-query" {
			a.closeAccountSearch()
		} else if a.forecastOpen {
			a.toggleForecast()
		} else if a.detailOpen {
			a.closeAccountDrawer(c)
		} else if a.Dismiss != nil {
			a.Dismiss()
		}
	})
	panel := ui.Column(c).Fill().Lang(lang).Font(font).TextColor(t.Text)
	overviewPanelBackground(c, panel, background)
	panel.Children(func() {
		if background == OverviewGlass {
			overviewGlassBezel(c)
		}
		a.quickSwitchPreviewNotice(c)
		if a.quickSwitchOpen {
			a.quickSwitchView(c, background)
			return
		}
		header := ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Padding(t.Space(2)).Gap(t.Space(1.5))
		header.Children(func() {
			switch {
			case a.reloginOverviewOpen:
				label := a.text("backToAccounts")
				actionButton(c.Key(reloginSummaryBackKey), "back", label, false).Tooltip(label).Shrink(0).
					FocusBind(&a.focusTarget, reloginSummaryBackKey).OnClick(a.closeReloginOverview)
			case forecastAccount != nil:
				actionButton(c.Key("back"), "back", a.text("forecastBackShort"), true).
					Label(a.text("forecastBack")).Tooltip(a.text("forecastBack")).Shrink(0).
					FocusBind(&a.focusTarget, "back").OnClick(a.returnToForecast).
					OnShortcut(0, ui.KeyEscape, func() {
						if !c.ShortcutRepeated() && a.forecastDetail.event != "" {
							a.returnToForecast()
						}
					})
			default:
				AppMark(c, 18)
			}
			ui.Row(c).Grow(1).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
				ui.Text(c, "kagikae").Bold().FontSize(t.Rem(1.05))
				if !a.live && len(a.Accounts) != 0 {
					ui.Text(c, a.text("managementDemo")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
				}
			})
			if a.reloginOverviewOpen {
				a.accountInventoryStatus(c)
			}
			ui.Toolbar(c, func() {
				actionButton(c.Key("sessions-open"), "sessions", a.text("sessionsAction"), false).
					FocusBind(&a.focusTarget, "sessions-open").
					Disabled(a.Manage == nil || !a.managementEnabled()).OnClick(a.requestSessions)
				settings := actionButton(c.Key("settings"), "settings", a.text("settingsAction"), false).
					MarginStart(t.Space(1.5)).FocusBind(&a.focusTarget, "settings").Disabled(a.Manage == nil).OnClick(a.requestAppSettings)
				if status := a.claudeRenewalOverviewStatus(); status != "" {
					help := a.text("settingsAction") + "\n" + status
					settings.Description(help).Tooltip(help)
				}
				if a.Dismiss != nil {
					actionButton(c.Key("hide"), "close", a.text("hide"), false).Tooltip(a.text("hide")).OnClick(a.Dismiss)
				}
			}).Label(a.text("actions"))
		})
		a.quickSwitchStatus(c)
		a.sessionWaitSummary(c, now)
		a.filters(c.Key("overview-filter-bar"), providers, now, forecastEvents, !a.reloginOverviewOpen, func(controls *ui.Context) {
			a.overviewUpdateControls(controls, !a.forecastOpen && forecastAccount == nil && len(reloginAccounts) != 0, reloginCandidateStates(reloginStates))
		})
		if !a.forecastOpen && forecastAccount == nil {
			if a.reloginOverviewOpen {
				if deadline := a.ordinaryClaudeDeadlineLabel(a.ordinaryClaudeStoreDeadline()); deadline != "" &&
					!slices.ContainsFunc(reloginRows, func(row Account) bool { return !a.ordinaryClaudeRowDeadline(row).IsZero() }) {
					ui.Text(c.Key("claude-ordinary-store-deadline"), "Claude"+a.separator()+deadline).FillWidth().
						Padding(t.Space(.5), t.Space(2)).FontSize(t.Rem(.82)).TextColor(t.TextMuted)
				}
				a.reloginOverviewList(c, reloginListStates)
				return
			}
		}
		if forecastAccount != nil {
			ui.Scroll(c.Key("forecast-account-detail")).FillWidth().Grow(1).Children(func() { a.detail(c, forecastAccount, now, true) })
		} else if a.forecastOpen {
			a.forecastPanel(c, now, forecastEvents)
		} else {
			a.claudePlaintextMovedNotice(c)
			a.claudePlaintextWarning(c)
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
				a.virtualAccounts(c, now, shared)
			})
			if a.detailOpen {
				a.accountDrawer(c, background, now)
			}
		}
	})
	a.commandPalette(c, background, showAccounts, len(reloginAccounts) != 0)
	if showInlineRelogin {
		a.inlineReloginPanel(c, inlineRelogin, background)
	}
}

func (a *App) accountDrawer(c *ui.Context, background OverviewBackground, now time.Time) {
	for i := range a.Accounts {
		row := &a.Accounts[i]
		if row.key() != a.selected {
			continue
		}
		t := c.Theme()
		inset := t.Space(2)
		_, height := c.Size()
		fill, edge := overviewRaisedSurface(c, background)
		ui.Box(c.Key("account-drawer-dismiss")).Absolute().Top(0).Right(0).Bottom(0).Left(0).
			AccessHidden(true).OnClick(func() { a.closeAccountDrawer(c) })
		panel := ui.Column(c.Key("account-drawer")).Absolute().Left(inset).Right(inset).Bottom(inset).
			MaxHeight(min(height*.44, t.Rem(18))).Radius(t.Radius*2).Clip().
			Background(fill).Border(1, edge).Shadow(0, 2, 10, 0, t.Background.Alpha(.55)).
			OnShortcut(0, ui.KeyEscape, func() {
				if !c.ShortcutRepeated() {
					a.closeAccountDrawer(c)
				}
			})
		if c.KeyDown(ui.KeyTab) && !panel.FocusWithin() {
			a.cancelAccountDetailChecks()
			a.detailOpen = false
			return
		}
		headingFill := t.SurfaceHover
		if !c.Preferences().HighContrast {
			headingFill = headingFill.Alpha(.50)
		}
		panel.Children(func() {
			ui.Box(c).FillWidth().Padding(t.Space(1), t.Space(2)).Shrink(0).Background(headingFill).
				Children(func() { a.accountDetailHeading(c, row, true) })
			ui.Scroll(c.Key("account-detail:" + row.key())).Label(a.text("details")).FillWidth().MinHeight(0).Shrink(1).
				Children(func() { a.detail(c, row, now, false) })
		})
		return
	}
}

func (a *App) closeAccountDrawer(c *ui.Context) {
	a.back()
	row, list := a.selectedAccountButton.Bounds(c), a.accountList.Bounds(c)
	if row.H > 0 && row.Y < list.Y+list.H && row.Y+row.H > list.Y {
		a.revealAccountKey = ""
		a.selectedAccountButton.FocusWith(ui.FocusOptions{PreventScroll: true}, c)
	}
}

func (a *App) visibleSharedClaudeQuota(now time.Time) *Reading {
	if a.filter != "" && a.filter != "claude" {
		return nil
	}
	return a.currentSharedClaudeQuota(now)
}

func (a *App) overviewSharedClaudeQuota(now time.Time) *Reading {
	shared := a.visibleSharedClaudeQuota(now)
	if shared == nil {
		return nil
	}
	// A status line can publish the same windows to both stores. Suppress the
	// duplicate card without assigning the shared reading to any account.
	windows := currentWindows(Account{Usage: shared}, now)
	selected, known := recordedSwitchSelection(a.Accounts, "claude")
	for _, row := range a.visibleAccounts() {
		if row.Tool != "claude" || row.Usage == nil {
			continue
		}
		usage := row.Usage
		observedBy := now
		if !row.QuotaObservedAt.IsZero() && row.QuotaObservedAt.Before(observedBy) {
			observedBy = row.QuotaObservedAt
		}
		providerAt := usage.Observation.claudeProviderAt()
		// A current provider reading for the selected account answers the
		// same periods even if the independent shared file has other values.
		providerCovers := known && selected.Mode == switchShared && selected.Account == row.Name && !a.accountInventory.watchConflict &&
			!providerAt.IsZero() && !usage.ObservedAt.IsZero() && !providerAt.Before(usage.ObservedAt) &&
			!providerAt.After(observedBy) && !responseTooOld(providerAt, now) && !a.quotaReadingHeld(row)
		if !providerCovers && (!providerAt.IsZero() || !usage.hasLocalQuotaProvenance()) {
			continue
		}
		owned := currentWindows(row, now)
		if !providerCovers && len(owned) != len(windows) {
			continue
		}
		matches := func(window Window) bool {
			return slices.ContainsFunc(owned, func(other Window) bool {
				return window.ID == other.ID && window.Minutes == other.Minutes && (providerCovers || window.Used == other.Used) &&
					!window.ResetsAt.IsZero() && !other.ResetsAt.IsZero() && window.ResetsAt.Unix() == other.ResetsAt.Unix()
			})
		}
		if !slices.ContainsFunc(windows, func(window Window) bool { return !matches(window) }) {
			return nil
		}
	}
	return shared
}

func (a *App) currentSharedClaudeQuota(now time.Time) *Reading {
	if !a.live || len(currentWindows(Account{Usage: a.sharedClaudeUsage}, now)) == 0 {
		return nil
	}
	return a.sharedClaudeUsage
}

func (a *App) sharedQuotaDescription(reading *Reading) string {
	when := a.text("ageUnknown")
	if !reading.ObservedAt.IsZero() {
		when += a.separator() + a.quotaEvidenceTime(reading, "01/02 15:04")
	}
	return a.joinParts(a.text("sharedClaudeQuotaExplanation"), when)
}

func (a *App) sharedQuotaDisclosure(c *ui.Context, reading *Reading) {
	t := c.Theme()
	label := a.text("sharedClaudeQuotaCompact")
	description := a.sharedQuotaDescription(reading)
	actionButtonBase(c.Key(sharedClaudeDisclosureKey), "info", label, false).Role(ui.RoleDisclosure).
		Size(22, 22).Padding(0).Center().Shrink(0).TextColor(t.TextMuted).
		Expanded(a.sharedClaudeOpen).Description(description).Tooltip(label+"\n"+description).
		FocusBind(&a.focusTarget, sharedClaudeDisclosureKey).HandleInput(ignoreRepeatedActivation).
		OnClick(func() { a.sharedClaudeOpen = !a.sharedClaudeOpen })
}

func (a *App) sharedClaudeQuota(c *ui.Context, reading *Reading, now time.Time, inClaudeGroup, canCheck bool) {
	if reading == nil && !canCheck {
		return
	}
	row := Account{Tool: "claude", Usage: reading}
	t := c.Theme()
	ui.Column(c.Key("shared-claude-quota")).FillWidth().Padding(0, t.Space(2)).Gap(t.Space(.5)).Children(func() {
		check := a.officialQuotaCheck
		if reading != nil {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(.5)).Children(func() {
				if !inClaudeGroup {
					providerMark(c, row.Tool, 14)
				}
				description := a.sharedQuotaDescription(reading)
				ui.Text(c, a.text("sharedClaudeQuota")).FontSize(t.Rem(.78)).Bold().Role(ui.RoleHeading).Level(2).
					Description(description).Tooltip(description)
				if windows := currentWindows(row, now); len(windows) > 1 && a.displayReadingStale(row, windows, now) {
					ui.Text(c, a.text("staleCompact")).FontSize(t.Rem(.65)).TextColor(t.TextMuted)
				}
			})
			a.accountMeters(c, row, now)
		}
		if canCheck {
			a.officialQuotaStatus(c, check)
			a.officialQuotaResult(c, check, now)
		}
	})
}

func (a *App) overviewSourceLabel() string {
	if !a.cliIntent && !a.live {
		return a.text("demoCompact")
	}
	if a.localQuotaOnly() {
		return a.text("localQuotaCompact")
	}
	return a.text("liveCompact")
}

func (a *App) overviewProviders(now time.Time) []string {
	providers := []string{""}
	for _, row := range visible(a.Accounts, "") {
		if providers[len(providers)-1] != row.Tool {
			providers = append(providers, row.Tool)
		}
	}
	if a.currentSharedClaudeQuota(now) != nil {
		if index, found := slices.BinarySearch(providers, "claude"); !found {
			providers = slices.Insert(providers, index, "claude")
		}
	}
	return providers
}

func (a *App) filters(c *ui.Context, providers []string, now time.Time, events []limitEvent, showFilters bool, updateControls func(*ui.Context)) {
	if !showFilters {
		providers = nil
	}
	t := c.Theme()
	filters := ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Padding(0, t.Space(2), t.Space(1)).Gap(t.Space(.5)).Label(a.text("filter"))
	filters.Children(func() {
		tabPadding := t.Space(2)
		if len(providers) >= 4 {
			tabPadding = t.Space(1)
		}
		for _, tool := range providers {
			label := tool
			if tool == "" {
				label = a.text("allCompact")
			}
			focus := overviewFilterKey + tool
			button := ui.ButtonBase(c.Key(focus)).Label(label).MinWidth(26).MinHeight(24).FontSize(t.Rem(.8)).Padding(t.Space(1), tabPadding).Radius(t.Radius).
				AccessSelected(a.filter == tool).FocusBind(&a.focusTarget, focus).OnClick(func() { a.chooseFilter(tool) }).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Tooltip(label).Children(func() {
					if !providerMark(c, tool, 16) {
						ui.Text(c, label)
					}
					if tool == "" && len(a.Accounts) != 0 {
						ui.Text(c, fmt.Sprint(len(a.Accounts))).TextColor(t.TextMuted)
					}
				})
			})
			if tool == "" {
				button.Description(a.accountCountLabel(len(a.Accounts)))
			}
			rest := ui.Transparent
			if a.filter == tool {
				rest = t.SurfaceHover
				button.TextColor(t.Accent)
			} else {
				button.TextColor(t.TextMuted)
			}
			if _, iconOnly := providerIcons[tool]; iconOnly {
				iconActionFeedback(c, button, button, rest)
			} else {
				button.Background(rest)
			}
		}
		if showFilters {
			a.forecastClock(c.Key("forecast"), now, events)
			key, icon := "accountSearch", "search"
			if a.accountSearchOpen {
				key, icon = "accountSearchClose", "close"
			}
			button := actionButton(c.Key("account-search"), icon, a.text(key), false).Size(24, 24).Padding(0).
				FocusBind(&a.focusTarget, "account-search").HandleInput(ignoreRepeatedActivation)
			if !a.accountSearchOpen {
				button.KeyShortcuts(ui.Cmd, ui.KeyF)
			}
			button.OnClick(func() {
				if a.accountSearchOpen {
					a.closeAccountSearch()
					return
				}
				a.openAccountSearch()
			})
		}
		ui.Box(c).Grow(1)
		controls := c.Key("overview-update-controls")
		ui.Row(controls).AlignItems(ui.Center).Shrink(0).Gap(t.Space(.5)).Children(func() { updateControls(controls) })
	})
	if showFilters && a.accountSearchOpen {
		ui.Row(c).FillWidth().Padding(0, t.Space(2), t.Space(1)).Children(func() {
			ui.SearchField(c.Key("account-query"), &a.accountQuery).Label(a.text("accountSearch")).Placeholder(a.text("accountSearch")).FillWidth().FocusBind(&a.focusTarget, "account-query").OnChange(a.reconcile)
		})
	}
}

func (a *App) forecastClock(c *ui.Context, now time.Time, events []limitEvent) {
	t := c.Theme()
	label := a.text("forecastOverview")
	var compact, detail string
	if !a.forecastOpen {
		if i := slices.IndexFunc(events, func(event limitEvent) bool { return event.eta > 0 }); i >= 0 {
			event := events[i]
			basis := a.text("forecastAtCurrentPace")
			compact = forecastETALabel(event.eta)
			if event.rough {
				compact, _ = a.roughQuotaLimitLabel(event.eta, event.window.ResetsAt.Sub(now))
				basis = a.text("forecastRoughBasis")
			}
			account := strings.Replace(event.account, "/", " / ", 1)
			detail = a.text("forecastNext") + " " + compact + a.separator() + a.windowName(event.window) + a.separator() + account + "\n" + basis
		} else if len(events) > 0 && events[0].window.ResetsAt.After(now) {
			event := events[0]
			countdown := compactDuration(event.window.ResetsAt.Sub(now))
			account := strings.Replace(event.account, "/", " / ", 1)
			compact = a.text("resetHeading") + " " + countdown
			detail = account + a.separator() + a.windowName(event.window) + a.separator()
			if event.recorded {
				detail += a.text("forecastLocalReached") + a.separator()
			}
			detail += a.resetDescription(event.window, now, false)
		}
	}
	var clock ui.Element
	if compact != "" {
		clock = actionButtonBase(c, "clock", compact, true).Label(label).
			Tooltip(detail).
			Padding(t.Space(.75), t.Space(1)).Radius(t.Radius).Background(t.SurfaceHover)
	} else {
		clock = actionButtonBase(c, "clock", label, false).Size(24, 24).Padding(0)
		clock.Tooltip(label)
		if a.forecastOpen {
			clock.TextColor(t.Accent)
			iconActionFeedback(c, clock, clock, t.SurfaceHover)
		}
	}
	clock.AccessSelected(a.forecastOpen).FocusBind(&a.focusTarget, "forecast").
		HandleInput(ignoreRepeatedActivation).OnClick(a.toggleForecast)
}

func (a *App) openAccountSearch() {
	a.accountSearchOpen = true
	a.focusTarget = "account-query"
}

func (a *App) closeAccountSearch() {
	a.accountSearchOpen = false
	a.accountQuery = ""
	a.reconcile()
	a.focusTarget = "account-search"
}

type overviewRowRef struct{ kind, key string }

func (a *App) virtualAccounts(c *ui.Context, now time.Time, shared *Reading) {
	t := c.Theme()
	rows := a.visibleAccounts()
	refs := make([]overviewRowRef, 0, len(rows)+8)
	if a.automaticRenewalAvailable() &&
		(a.automaticRenewal.report.status == "pending" || a.claudeRenewal.report.status == "pending") {
		refs = append(refs, overviewRowRef{"renewal", ""})
	}
	counts := make(map[string]int)
	accountIndex := make(map[string]int, len(rows))
	actionSlots := 0
	last := ""
	claudeInList := slices.ContainsFunc(rows, func(row Account) bool { return row.Tool == "claude" })
	sharedCard := shared
	if claudeInList && !a.sharedClaudeOpen {
		sharedCard = nil
	}
	canCheckClaude := a.showOfficialClaudeQuota(now)
	showShared := sharedCard != nil || canCheckClaude && a.officialQuotaCheck != nil
	sharedInClaudeGroup := false
	if canCheckClaude && !claudeInList {
		refs = append(refs, overviewRowRef{"provider", "claude"})
		if showShared {
			refs = append(refs, overviewRowRef{"shared-claude", ""})
			sharedInClaudeGroup = true
		}
	}
	for i, row := range rows {
		counts[row.Tool]++
		key := row.key()
		accountIndex[key] = i
		slots := 0
		if a.reloginGuideAvailable(row) {
			slots++
		}
		if a.claudeApprovalDue(row) {
			slots++
		}
		actionSlots = max(actionSlots, slots)
		if row.Tool != last {
			if last == "claude" && showShared {
				refs = append(refs, overviewRowRef{"shared-claude", ""})
				sharedInClaudeGroup = true
			}
			refs = append(refs, overviewRowRef{"provider", row.Tool})
			last = row.Tool
		}
		if key == a.revealAccountKey {
			a.accountList.ScrollIntoView(len(refs))
		}
		refs = append(refs, overviewRowRef{"account", key})
	}
	if showShared && !sharedInClaudeGroup {
		refs = append(refs, overviewRowRef{"shared-claude", ""})
		sharedInClaudeGroup = last == "claude"
	}
	a.revealAccountKey = ""
	showSearchEmpty := a.accountQuery != "" && len(a.Accounts) != 0
	if len(rows) == 0 && (shared == nil || showSearchEmpty) && !a.overviewPending && !a.failed && !a.loading {
		refs = append(refs, overviewRowRef{"empty", ""})
	}
	if a.previousOverview != nil {
		refs = append(refs, overviewRowRef{"previous", ""})
	}
	a.accountList.Key = func(i int) any { return refs[i] }
	a.accountList.Label = func(i int) string { return refs[i].key }
	ui.List(c.Key("accounts"), &a.accountList, len(refs), func(i int) {
		ref := refs[i]
		item := ui.Column(c).FillWidth().Gap(t.Space(1))
		item.Children(func() {
			switch ref.kind {
			case "renewal":
				if a.automaticRenewal.report.status == "pending" && a.claudeRenewal.report.status == "pending" {
					ui.Text(c.Key("renewal-background-note"), a.text("automaticRenewalBackground")).
						FillWidth().FontSize(t.Rem(.85))
				}
				a.automaticRenewalConsent(c)
				a.claudeRenewalOverview(c)
			case "provider":
				a.providerRow(c, ref.key, counts[ref.key], shared, canCheckClaude)
			case "account":
				a.accountRow(c, rows[accountIndex[ref.key]], now, actionSlots)
			case "shared-claude":
				a.sharedClaudeQuota(c, sharedCard, now, sharedInClaudeGroup, canCheckClaude)
			case "empty":
				key := "empty"
				if showSearchEmpty {
					key = "accountSearchEmpty"
				}
				ui.Text(c, a.text(key)).TextColor(t.TextMuted)
			case "previous":
				a.previousOverviewView(c)
			}
		})
	}).Label(a.text("accounts")).TrackScroll(&a.listScroll).Grow(1).FillWidth().Padding(t.Space(1), t.Space(2)).Gap(t.Space(1))
}

func (a *App) accountCountLabel(count int) string {
	if count == 1 {
		return a.text("oneProviderAccount")
	}
	return fmt.Sprintf(a.text("providerAccountCount"), count)
}

func (a *App) providerRow(c *ui.Context, tool string, count int, shared *Reading, canCheckClaude bool) {
	t := c.Theme()
	countLabel := a.accountCountLabel(count)
	heading := tool + a.separator() + countLabel
	if count == 0 {
		heading = a.text("claudeQuota")
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Role(ui.RoleHeading).Level(2).Label(heading).Children(func() {
			if count == 0 {
				providerMark(c, tool, 14)
				ui.Text(c, heading).FontSize(t.Rem(.78)).Bold()
			} else {
				toolIdentity(c, tool)
				ui.Text(c, fmt.Sprint(count)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		})
		if tool == "claude" && count > 0 && shared != nil {
			a.sharedQuotaDisclosure(c, shared)
		}
		ui.Box(c).Grow(1).Height(1).Background(t.Border.Alpha(.4)).AccessHidden(true)
		if tool == "claude" && canCheckClaude {
			a.officialQuotaButton(c, a.officialQuotaCheck)
		}
	})
}

// rowAuthWarningWord is the name line's word for a login that needs action, so
// the row's warning does not rest on color alone (desktop/DESIGN.md, overview
// rows). The caller shows "Approval needed" first for a row offering the
// one-step approval. A badge-less row otherwise gets a word only for an
// expiring saved credential outside Codex, whose row shows its server login and
// leaves the saved deadline to details; a rejected quota request alone keeps
// its own indicator.
func (a *App) rowAuthWarningWord(row Account, badge string) (word string, kind authKind) {
	switch badge {
	case a.text("savedAuthStale"), a.text("reloginAction"):
		return a.text("rowReloginNeeded"), authKindRenew
	case a.text("codexLoginRequired"):
		return a.text("rowReloginNeeded"), authKindSignIn
	case a.text("savedAuthExpiring"):
		return a.expiringWord(time.Time{}), authKindExpiring
	case "", a.text("authUnknown"):
		if row.Tool == "codex" || savedCredentialForReloginWarning(row) != "expiring" {
			return "", authKindNone
		}
		return a.expiringWord(row.ReloginBy), authKindExpiring
	}
	return badge, warningKind(row)
}

// warningKind is the kind of a warning that has no word of its own: a saved
// credential only expiring is a coming deadline, anything else asks to renew.
func warningKind(row Account) authKind {
	if savedCredentialForReloginWarning(row) == "expiring" {
		return authKindExpiring
	}
	return authKindRenew
}

// rowAuthWord is the login word of an account row, as a text word or, when
// icon names one, as that icon. ownEvidence says the tooltip is the row's
// credential description rather than the badge's.
type rowAuthWord struct {
	text, icon  string
	kind        authKind
	warn        bool
	ownEvidence bool
	shown       bool
}

// rowAuthPresentation decides the login word of an account row that does not
// offer the one-step approval, from the badge and dated flag quotaAuthLabel
// returned. A saved-auth-expired badge has its own line and gets no word here.
// The Overview rows draw it; the Management accounts table starts from it.
func (a *App) rowAuthPresentation(row Account, badge string, dated bool) rowAuthWord {
	if badge == "" || badge == a.text("authUnknown") {
		if word, kind := a.rowAuthWarningWord(row, badge); word != "" {
			return rowAuthWord{text: word, kind: kind, warn: true, ownEvidence: true, shown: true}
		}
		return rowAuthWord{}
	}
	if badge == a.text("savedAuthExpired") {
		return rowAuthWord{}
	}
	warn := !(dated && a.live && (usesClaudeSharedLoginForWarning(row) || !a.ordinaryClaudeRowDeadline(row).IsZero()) ||
		a.live && row.Tool == "codex" && row.managedLogin.stateAt(a.Now()) != codexLoginRequired && !a.reloginApprovalPending(row))
	switch {
	case dated:
		kind := authKindNone
		if warn {
			kind = warningKind(row)
		}
		return rowAuthWord{text: badge, kind: kind, warn: warn, shown: true}
	case a.live && badge == a.text("codexLoginSignedIn"):
		return rowAuthWord{text: badge, icon: "key", shown: true}
	case warn:
		word, kind := a.rowAuthWarningWord(row, badge)
		return rowAuthWord{text: word, kind: kind, warn: true, shown: true}
	}
	return rowAuthWord{text: badge, icon: "info", shown: true}
}

// accountAuthWord is the word and warning flag the Management accounts table
// gives an account. The Overview row's verdict decides it. Where the row says
// nothing about a Codex saved credential, the CLI's own saved-credential
// judgment fills in, because Management is the place for details: stale or
// expiring read like a Claude row, and a warning color only when the
// inspector's re-login key would warn. A row whose warnings come from another
// source, or from none, is not filled in (savedCredentialForReloginWarning).
func (a *App) accountAuthWord(row Account) (word string, warn bool) {
	word, warn, _ = a.accountAuth(row)
	return word, warn
}

// authKind is what a row's login word asks of the person.
type authKind int

const (
	authKindNone     authKind = iota // no warning
	authKindRenew                    // a login to renew
	authKindApproval                 // an approval due
	authKindExpiring                 // a deadline coming
	authKindSignIn                   // a Codex sign-in that is needed
)

// accountAuth is accountAuthWord with the kind of its word, so a screen that
// orders accounts by need does not read the kind back from the words.
func (a *App) accountAuth(row Account) (word string, warn bool, kind authKind) {
	if a.claudeApprovalDue(row) {
		return a.text("rowApprovalNeeded"), true, authKindApproval
	}
	badge, _, dated := a.quotaAuthLabel(row)
	if badge == a.text("savedAuthExpired") {
		return badge, true, authKindRenew
	}
	if shown := a.rowAuthPresentation(row, badge, dated); shown.shown {
		return shown.text, shown.warn, shown.kind
	}
	if badge != "" {
		return badge, false, authKindNone
	}
	if a.live {
		if word, kind, ok := a.savedCredentialWord(row); ok {
			return word, a.reloginRowWarns(row), kind
		}
	}
	return a.text("authOK"), false, authKindNone
}

// savedCredentialWord is the word for a saved credential that needs renewing
// or is about to expire, with its kind: the one place the table and the
// re-login list build it. ok is false for a credential with no such state.
func (a *App) savedCredentialWord(row Account) (word string, kind authKind, ok bool) {
	switch savedCredentialForReloginWarning(row) {
	case "stale":
		return a.text("rowReloginNeeded"), authKindRenew, true
	case "expiring":
		return a.expiringWord(row.ReloginBy), authKindExpiring, true
	}
	return "", authKindNone, false
}

func (a *App) quotaAuthLabel(row Account) (label, description string, dated bool) {
	return a.quotaAuthText(row, exactForm)
}

// quotaAuthText is quotaAuthLabel with every instant in its description
// written in the chosen form (credentialText, sharedLoginText and the saved
// login helpers decide the layout); the label never carries a time of day.
func (a *App) quotaAuthText(row Account, form timeForm) (label, description string, dated bool) {
	if a.reloginApprovalPending(row) || a.ordinaryClaudeReloginDue(row) {
		return a.text("reloginAction"), a.credentialText(row, form), false
	}
	if deadline := a.ordinaryClaudeRowDeadline(row); !deadline.IsZero() {
		return fmt.Sprintf(a.text("claudeOrdinaryDeadlineCompact"), deadlineDay(deadline)), a.credentialText(row, form), true
	}
	if a.live && row.Tool == "codex" {
		label := ""
		now := a.Now()
		if row.managedLogin.stateAt(now) != "" {
			label = a.codexLoginLabel(row)
		} else if a.hasFileQuotaAuthentication(row, now) {
			label = a.text("quotaLiveFileAuthCompact")
		}
		return label, a.credentialText(row, form), false
	}
	if a.live && usesClaudeSharedLoginForWarning(row) {
		return a.sharedLoginCompact(row), a.credentialText(row, form), true
	}
	state, deadline := savedCredentialForReloginWarning(row), row.ReloginBy
	if !a.live {
		fixture := a.fixture.auth[row.key()]
		state, deadline = fixture.state, fixture.by
	}
	switch state {
	case "stale":
		label = a.text("savedAuthStale")
		if row.Tool == "cursor" && !deadline.IsZero() {
			label = a.text("savedAuthExpired")
		}
	case "expiring":
		label = a.text("savedAuthExpiring")
	default:
		if a.live {
			return "", a.credentialText(row, form), false
		}
		label = a.authBadge(row)
		return label, label, false
	}
	fields := []string{label}
	if !deadline.IsZero() {
		fields = append(fields, a.text("savedAuthDeadline")+": "+secondsTime(deadline, form))
		if state == "expiring" {
			dated = true
			label = a.expiringWord(deadline)
		}
	} else if a.live {
		fields = append(fields, a.savedExpiryText(row, form))
	}
	if shared := a.sharedLoginText(row, form); shared != "" {
		fields = append(fields, shared)
	}
	if checked := a.credentialCheckedText(row, form); checked != "" {
		fields = append(fields, checked)
	}
	return label, strings.Join(append(fields, a.loginStatusText(row, form)), a.separator()), dated
}

func (a *App) accountRow(c *ui.Context, row Account, now time.Time, actionSlots int) {
	t := c.Theme()
	rowKey := row.key()
	quickTarget, quickEligible := a.switchTargetForAccount(row, false)
	authEligible := a.reloginGuideAvailable(row)
	identity := row.Tool + " / " + row.Name
	label := identity
	var details []string
	advice := row.currentLaunchAdvice(now)
	if advice != nil && advice.Reason == "selected" {
		label += a.separator() + a.text("launchCandidate")
	}
	update := a.quotaRowUpdate(row, now)
	indicator := update.text(a.separator())
	if indicator != "" {
		details = append(details, indicator)
	}
	marked := globalMarked(row)
	effective := marked && row.GlobalMode != "unknown" &&
		(row.GlobalMode != "isolated" || row.IsolatedAccount == row.Name)
	selectionLabel := a.activeLabel(row)
	if a.switchApplying && a.quickSwitchPrevious.Tool == row.Tool && a.quickSwitchPrevious.Account == row.Name {
		marked, effective = true, true
		selectionLabel = a.text("quickSwitchPrevious")
	}
	if marked {
		label += a.separator() + selectionLabel
		if row.GlobalMode == "" {
			details = append(details, a.text("globalRecorded"))
		}
	}
	label += a.separator() + a.summary(row, now)
	mismatch := a.claudeLoginMismatchFor(row)
	if mismatch != nil {
		details = append(details, a.claudeLoginMismatchBadge(mismatch))
	}
	badge, authDescription, dated := a.quotaAuthLabel(row)
	savedAuthExpired := badge == a.text("savedAuthExpired")
	if authDescription != "" {
		details = append(details, authDescription)
	}
	hasForecast := false
	old := a.readingStale(row, now)
	windows := currentWindows(row, now)
	for _, window := range windows {
		details = append(details, a.windowName(window)+" "+a.resetDescription(window, now, a.displayWindowStale(row, window, now)))
		if estimate := a.numericForecast(row, window, now); estimate != "" {
			details = append(details, a.windowName(window)+" "+estimate)
			hasForecast = true
		} else {
			note := a.currentForecastNote(row, window, now, old)
			status := note.label
			if status == "" {
				status = a.compactForecastLabel(a.currentForecastState(row, window, now, old))
			}
			if status != "" {
				details = append(details, a.windowName(window)+" "+status)
			}
			if note.refreshAfter > 0 && !c.WindowHidden() {
				c.After(note.refreshAfter)
			}
		}
	}
	if hasForecast {
		details = append(details, a.text("conditionalPace"))
	}
	const readingTimeLayout = localDateTimeMinutes
	previous := a.previousDescription(row, now, len(windows) > 0)
	if previous != "" {
		details = append(details, previous)
	} else if len(windows) == 0 && !expectsOverviewPeriods(row) {
		details = append(details, a.text("quotaUnsupported"))
	} else if len(windows) > 0 && (a.live || old) && !row.Usage.ObservedAt.IsZero() && indicator == "" {
		details = append(details, a.quotaEvidenceTime(row.Usage, readingTimeLayout))
	}
	for _, id := range overviewMissingPeriods(row, windows, now) {
		if reset := row.Usage.conflictReset(id); reset.After(now) {
			details = append(details, a.windowName(Window{ID: id})+" "+a.statuslineConflictHint(row, id, now))
		} else if period, known := row.rememberedPeriod(id); !known || !period.visibleAt(now) {
			details = append(details, a.windowName(Window{ID: id})+" "+a.text("unknown"))
		}
	}
	if f := row.openStatuslinePeriod(now); f != nil && (len(windows) > 0 || len(pastWindows(row, now)) > 0) {
		details = append(details, a.statuslinePeriodDescription(f, exactForm))
	}
	for _, period := range row.rememberedPeriods {
		if !period.visibleAt(now) {
			continue
		}
		description := a.rememberedQuotaDescription(period, now, exactForm)
		if !period.ResetsAt.After(now) {
			if period.ResetsAt.After(period.at) {
				description = a.text("quotaResetElapsed") + a.separator() + description
			}
			if hint := a.nextWeeklyResetHint(row, period.Window, now); hint != "" {
				description += a.separator() + hint
			}
		}
		details = append(details, a.windowName(period.Window)+" "+description)
	}
	sharedOnly := len(windows) == 0 && row.Tool == "claude" && a.currentSharedClaudeQuota(now) != nil
	if sharedOnly {
		details = append(details, a.text("claudeSharedOnlyHint"))
	}
	expanded := a.detailOpen && rowKey == a.selected
	if a.live && row.RequestAuthentication == quotaRequestAuthRejected && row.Usage != nil &&
		len(row.Usage.Windows) > 0 && !row.Usage.ObservedAt.IsZero() {
		readingTime := a.quotaEvidenceTime(row.Usage, readingTimeLayout)
		indicator += a.separator() + readingTime
		if previous == "" {
			details = append(details, readingTime)
		}
	}
	if badge != a.text("quotaLiveFileAuthCompact") && a.hasFileQuotaAuthentication(row, now) {
		fileSource := a.text("quotaLiveFileSampled")
		details = append(details, fileSource)
		if indicator == "" {
			indicator = fileSource
			update.icon = "check"
		} else {
			indicator += a.separator() + fileSource
		}
	}
	if len(windows) == 0 && !expectsOverviewPeriods(row) && indicator == a.text("quotaRowUnavailable") {
		indicator = ""
	}
	stale := a.displayReadingStale(row, windows, now)
	staleInIndicator := stale && indicator != "" && update.icon == "clock"
	if staleInIndicator {
		indicator += a.separator() + a.text("stale")
	}
	width, _ := c.Size()
	largeType := c.Preferences().TextScale > 1
	edge := t.Border.Mix(t.Surface, .65)
	if c.Preferences().HighContrast {
		edge = t.Border
	}
	container := ui.Row(c).FillWidth().AlignItems(ui.Center).Radius(t.Radius)
	background := a.effectiveOverviewBackground(c)
	selected := rowKey == a.selected
	surface := t.Surface
	if selected {
		surface = t.SurfaceHover
	}
	switch background {
	case OverviewTranslucent:
		container.Background(surface.Alpha(.55)).Border(1, edge.Alpha(.50))
	case OverviewWhiteText, OverviewGlass:
		fill := surface.Alpha(.38)
		if selected {
			fill = t.Surface.Mix(t.Accent, .18).Alpha(.74)
		}
		container.Background(fill).Border(1, edge.Alpha(.38))
	default:
		container.Background(surface).Border(1, edge)
	}
	container.Children(func() {
		mode := row.GlobalMode
		if a.switchApplying && a.quickSwitchPrevious.Tool == row.Tool && a.quickSwitchPrevious.Account == row.Name {
			mode = "shared"
			if a.quickSwitchPrevious.Mode == switchIsolated {
				mode = "isolated"
			}
		}
		inset := t.Space(.5)
		slot := ui.Column(c).MinWidth(overviewSwitchSlotSize+inset).
			AlignItems(ui.Center).Shrink(0).Padding(0, 0, 0, inset)
		slot.Children(func() {
			switch {
			case a.overviewSwitchPending(rowKey):
				ui.Box(c.Key("quick-switch:"+rowKey)).Size(overviewSwitchBadgeSize, overviewSwitchBadgeSize).Center().Role(ui.RoleStatus).
					Label(a.text("quickSwitchRunning")).FocusBind(&a.focusTarget, "quick-switch:"+rowKey).
					Children(func() { ui.Spinner(c).Size(14, 14).AccessHidden(true) })
			case marked && ((effective && (mode == "shared" || mode == "isolated")) || !quickEligible):
				status := ui.Box(c).Size(overviewSwitchBadgeSize, overviewSwitchBadgeSize).Center().Tooltip(selectionLabel)
				if effective && mode == "shared" {
					status.TextColor(t.Accent.Mix(t.Text, .25))
					if c.Preferences().HighContrast {
						status.Radius(overviewSwitchBadgeSize/2).Background(t.Text).TextColor(t.Surface).Border(1, t.Text)
					}
				}
				status.Children(func() {
					if effective && mode == "shared" {
						ui.Icon(c, actionIcons["check"]).Size(overviewSwitchGlyphSize, overviewSwitchGlyphSize).AccessHidden(true)
					} else {
						icon := "mark"
						if effective && mode == "isolated" {
							icon = "key"
						}
						ui.Icon(c, actionIcons[icon]).Size(14, 14).TextColor(t.TextMuted).Label(selectionLabel)
					}
				})
			case quickEligible:
				a.quickSwitchRowAction(c, rowKey, quickTarget)
			default:
				ui.Box(c).Size(overviewSwitchBadgeSize, overviewSwitchBadgeSize).AccessHidden(true)
			}
		})
		button := ui.ButtonBase(c.Key("account:"+rowKey)).Role(ui.RoleDisclosure).Label(label).Grow(1).Basis(0).MinWidth(0).
			MinHeight(overviewActionSize).Padding(t.Space(.75), t.Space(1.5)).Radius(t.Radius).AccessSelected(rowKey == a.selected).Expanded(expanded).
			FocusBind(&a.focusTarget, "account:"+rowKey).Description(strings.Join(details, a.separator())).
			HandleInput(ignoreRepeatedActivation)
		if rowKey == a.selected {
			button.Bind(&a.selectedAccountButton)
		}
		button.OnClick(func() {
			if expanded {
				a.closeAccountDrawer(c)
				return
			}
			a.openDetail(rowKey)
		})
		button.Children(func() {
			ui.Column(c).FillWidth().Gap(t.Space(.5)).Children(func() {
				heading := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1))
				if largeType && actionSlots > 0 {
					heading.MinHeight(overviewActionSize).Padding(0, overviewActionSize+t.Space(1), 0, 0)
				}
				heading.Children(func() {
					if largeType || width < 420 {
						ui.Box(c).Label(identity).Tooltip(row.Tool).Shrink(0).Children(func() {
							if !providerMark(c, row.Tool, 14) {
								ui.Text(c, row.Tool).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
							}
						})
					}
					ui.Text(c, row.Name).Grow(1).Basis(0).MinWidth(0).SingleLine().Tooltip(row.Name).Bold().FontSize(t.Rem(.9))
					if advice != nil && advice.Reason == "selected" {
						ui.Icon(c, actionIcons["play"]).Size(14, 14).Shrink(0).TextColor(t.TextMuted).Label(a.text("launchCandidate")).Tooltip(a.text("launchCandidate"))
					}
					if stale && !staleInIndicator {
						help := a.text("stale")
						if !row.Usage.ObservedAt.IsZero() {
							help += a.separator() + a.quotaEvidenceTime(row.Usage, readingTimeLayout)
						}
						ui.Icon(c, actionIcons["clock"]).Size(14, 14).Shrink(0).TextColor(t.TextMuted).Label(a.text("staleCompact")).Tooltip(help)
					}
					authWord := func(text string, color ui.Color, help string) {
						ui.Text(c, text).SingleLine().Shrink(0).FontSize(t.Rem(.75)).TextColor(color).Tooltip(help)
					}
					approval := a.claudeApprovalDue(row)
					if approval {
						help := authDescription
						if badge != "" && badge != a.text("authUnknown") {
							help = badge + "\n" + help
						}
						authWord(a.text("rowApprovalNeeded"), t.Warning, help)
					}
					if !approval {
						shown := a.rowAuthPresentation(row, badge, dated)
						color := t.Warning
						if !shown.warn {
							color = t.TextMuted
						}
						switch {
						case !shown.shown:
						case shown.icon == "key":
							ui.Icon(c, actionIcons["key"]).Size(14, 14).TextColor(t.Success).Label(badge).Tooltip(authDescription)
						case shown.icon != "":
							ui.Icon(c, actionIcons[shown.icon]).Size(14, 14).TextColor(color).Label(badge).Tooltip(authDescription)
						case shown.ownEvidence:
							authWord(shown.text, color, a.credentialDescription(row))
						default:
							authWord(shown.text, color, authDescription)
						}
					}
					if indicator != "" {
						color := t.TextMuted
						if c.Preferences().HighContrast {
							color = t.Text
						} else if update.icon == "warning" {
							color = t.Warning
						}
						ui.Icon(c, actionIcons[update.icon]).Size(14, 14).Shrink(0).TextColor(color).
							Role(ui.RoleImage).Label(indicator).Tooltip(indicator)
					}
					if sharedOnly {
						ui.Icon(c, actionIcons["info"]).Size(14, 14).Shrink(0).TextColor(t.TextMuted).
							Role(ui.RoleImage).Label(a.text("claudeSharedOnly")).Tooltip(a.text("claudeSharedOnlyHint"))
					}
					angle := float32(180)
					if expanded {
						angle = -90
					}
					ui.Icon(c, actionIcons["back"]).Size(10, 10).Shrink(0).Rotate(angle).TextColor(t.TextMuted).AccessHidden(true)
				})
				if savedAuthExpired {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(t.Warning).Tooltip(authDescription).Children(func() {
						ui.Icon(c, actionIcons["warning"]).Size(14, 14).Shrink(0).AccessHidden(true)
						ui.Text(c, badge).MinWidth(0).Grow(1).FontSize(t.Rem(.75))
					})
				}
				if mismatch != nil {
					ui.Row(c.Key("claude-login-mismatch-badge")).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(t.Warning).Children(func() {
						ui.Icon(c, actionIcons["warning"]).Size(14, 14).Shrink(0).AccessHidden(true)
						ui.Text(c, a.claudeLoginMismatchBadge(mismatch)).MinWidth(0).Grow(1).FontSize(t.Rem(.75))
					})
				}
				a.overviewMeters(c, row, now)
			})
		})
		if actionSlots > 0 {
			actions := ui.Row(c).Shrink(0).Gap(t.Space(.5)).Padding(0, t.Space(1))
			if largeType {
				actions.Absolute().Top(t.Space(1)).Right(t.Space(1))
			} else {
				actions.Width(float32(actionSlots)*overviewActionSize + float32(actionSlots-1)*t.Space(.5) + t.Space(2))
			}
			actions.Children(func() {
				if a.claudeApprovalDue(row) {
					a.approveInChromeIcon(c, row)
				}
				if authEligible {
					key := reloginGuidePrefix + rowKey
					label := a.text("reloginGuide") + a.separator() + row.Tool + " / " + row.Name
					evidence := a.credentialDescription(row)
					control := reloginIconButton(c.Key(key), label, a.reloginRowWarns(row)).
						Description(evidence).Tooltip(label+"\n"+evidence).FocusBind(&a.focusTarget, key).
						HandleInput(ignoreRepeatedActivation)
					control.OnClick(func() { a.openReloginGuide(rowKey, control.Bounds()) })
				}
			})
		}
	})
}

func (a *App) quickSwitchRowAction(c *ui.Context, rowKey string, target switchTarget) {
	label := a.quickSwitchLabel(target)
	if _, known := recordedSwitchSelection(a.Accounts, target.Tool); known {
		label = a.text("quickSwitchDirect") + a.separator() + target.Tool + " / " + target.Account
	}
	reason := a.quickSwitchDisabledReason()
	button := actionButtonBase(c.Key("quick-switch:"+rowKey), "mark", label, false).
		Size(overviewSwitchBadgeSize, overviewSwitchBadgeSize).Shrink(0).Padding(0).Center().Disabled(reason != "").
		FocusBind(&a.focusTarget, "quick-switch:"+rowKey).HandleInput(ignoreRepeatedActivation).
		OnClick(func() { a.startOverviewSwitch(rowKey) })
	if !c.Preferences().HighContrast {
		muted := c.Theme().TextMuted
		button.TextColor(muted)
		if reason != "" {
			button.Draw(nil).TextColor(muted.Alpha(.6))
		}
	}
	if reason != "" {
		button.Description(reason).Tooltip(label + a.separator() + reason)
	} else {
		button.Tooltip(label)
	}
}

func (a *App) summary(row Account, now time.Time) string {
	windows := currentWindows(row, now)
	previous := len(windows) == 0
	if previous {
		windows = pastWindows(row, now)
	}
	if len(windows) == 0 {
		if f := row.openStatuslinePeriod(now); f != nil {
			return a.statuslinePeriodDescription(f, exactForm)
		}
		return a.text("noReading")
	}
	out := ""
	for _, w := range windows {
		if out != "" {
			out += a.separator()
		}
		out += a.windowName(w) + " " + usagePercent(w.Used)
	}
	if previous {
		return a.text("previousReading") + a.separator() + out
	}
	if a.displayReadingStale(row, windows, now) {
		out += a.separator() + a.text("stale")
	}
	return out
}

func (a *App) accountDetailHeading(c *ui.Context, row *Account, compact bool) {
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		heading := a.text("details") + ": " + row.key()
		title := heading
		if compact {
			if providerMark(c, row.Tool, 16) {
				title = row.Name
			} else {
				title = row.key()
			}
		}
		name := ui.Text(c, title).Grow(1).Basis(0).MinWidth(0).Bold().Role(ui.RoleHeading).Level(2).
			Label(heading).Tooltip(row.Name).FontSize(t.Rem(.95))
		if compact {
			name.MaxLines(2).TabStop(false).FocusBind(&a.focusTarget, accountDrawerHeadingKey)
		}
		if _, ok := a.switchTargetForAccount(*row, false); ok {
			managementIconAction(c.Key("detail-switch-options"), "mark", a.text("quickSwitchOptions")).
				Disabled(a.quickSwitchDisabledReason() != "" || a.switchPreviewing).
				FocusBind(&a.focusTarget, "detail-switch-options").OnClick(func() {
				if a.startQuickSwitch(row.key()) {
					a.quickSwitchReturnFocus = "detail-switch-options"
				}
			})
		}
		if !compact {
			label := a.text("manageAccountAction")
			actionButton(c.Key("detail-manage"), "manage", label, true).Shrink(0).
				FocusBind(&a.focusTarget, "detail-manage").Disabled(!a.managementEnabled()).
				OnClick(func() { a.requestManagementFor(managementAccount, row.key(), "detail-manage") })
		}
	})
}

func (a *App) detail(c *ui.Context, row *Account, now time.Time, showHeading bool) {
	t := c.Theme()
	past := pastWindows(*row, now)
	hasStatuslinePeriod := row.openStatuslinePeriod(now) != nil
	content := ui.Column(c).FillWidth().Gap(t.Space(1.5))
	if showHeading {
		content.Padding(t.Space(2), t.Space(3)).Background(t.Surface).Radius(t.Radius)
	} else {
		content.Padding(t.Space(2))
	}
	content.Children(func() {
		if showHeading {
			a.accountDetailHeading(c, row, false)
		}
		a.claudeLoginMismatchDetail(c, *row)
		a.quotaDetail(c, *row, now)
		evidence := func() {
			if update := a.quotaRowUpdate(*row, now); update.reason != "" && row.RequestAuthentication != quotaRequestAuthRejected {
				ui.Text(c, update.text(a.separator())).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				if row.UnavailableReason == quotaClaudeWorkerWaitEnded && !a.localQuotaOnly() {
					detail := a.text("quotaClaudeWorkerWaitEndedDetail")
					if row.Usage != nil && len(row.Usage.Windows) > 0 {
						// Only a rendered reading is described as kept.
						detail += " " + a.text("quotaClaudeWorkerWaitEndedPrevious")
					}
					ui.Text(c, detail).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				}
			}
			if (row.Usage == nil || len(row.Usage.Windows) == 0) && !hasStatuslinePeriod {
				ui.Text(c, a.text("noReadingHint")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
			a.responseTimeLine(c, *row, now)
			if !a.live {
				if text, ok := timedTextIf(c, func(form timeForm) string {
					_, description, _ := a.quotaAuthText(*row, form)
					return description
				}); ok {
					text.FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				}
			}
			a.previousWindows(c, past)
			if row.Usage != nil {
				for _, conflict := range row.Usage.WindowConflicts {
					if text, ok := timedTextIf(c, func(form timeForm) string {
						previous := a.lastStatuslineReading(*row, conflict, now, true, form)
						if previous == "" {
							return ""
						}
						return a.windowName(Window{ID: conflict.ID}) + a.separator() + previous
					}); ok {
						text.FontSize(t.Rem(.75)).TextColor(t.TextMuted)
					}
				}
			}
			for _, period := range row.rememberedPeriods {
				if period.visibleAt(now) {
					timedTextBy(c, func(form timeForm) string {
						return a.windowName(period.Window) + a.separator() + a.rememberedQuotaDescription(period, now, form)
					}).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
				}
			}
			if a.live {
				a.credentialDetail(c, *row)
				if a.Reader == nil {
					ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted).FontSize(t.Rem(.8))
				}
			}
		}
		label := a.text("accountReadingDetails")
		if a.forecastDetail.event != "" {
			sectionHeading(c, label)
			evidence()
			return
		}
		key := "account-reading-details:" + row.key()
		section := ui.Column(c.Key(key)).FillWidth().Gap(t.Space(1))
		open := ui.Local(section, "open", func() bool { return false })
		section.Children(func() {
			// The section heading is the disclosure's trigger.
			var disclosure ui.CollapsibleParts
			ui.Row(c).FillWidth().Role(ui.RoleHeading).Level(3).Children(func() {
				disclosure = ui.CollapsibleBase(c, open)
				trigger := disclosure.Trigger.Label(label).FocusBind(&a.focusTarget, key).
					AlignItems(ui.Center).Gap(t.Space(1)).Padding(t.Space(1)).Radius(t.Radius)
				if trigger.Hovered() {
					trigger.Background(t.SurfaceHover)
				}
				trigger.Children(func() {
					ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180 + 90*disclosure.Progress()).AccessHidden(true)
					ui.Text(c, label).Bold().FontSize(t.Rem(.85))
				})
				if *open {
					trigger.OnShortcut(0, ui.KeyEscape, func() {
						if c.ShortcutRepeated() {
							return
						}
						if showHeading {
							*open = false
						} else {
							a.closeAccountDrawer(c)
						}
					})
				}
			})
			if a.savedAuthAvailable(row.key()) {
				a.savedAuthAction(c, row.key(), open)
			}
			disclosure.Panel(evidence).FillWidth().Gap(t.Space(1))
		})
	})
}
