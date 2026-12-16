package overview

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	sessionWaitSummaryKey    = "session-waits"
	sessionWaitRowPrefix     = "session-wait:"
	sessionWaitPreviewMax    = 3
	sessionIDMaxWidthPercent = 42
)

func (a *App) visibleSessionWaitRows(now time.Time) (int, []sessionRow) {
	count := a.freshSessionWaitCount(now)
	if count == 0 {
		return 0, nil
	}
	rows := make([]sessionRow, 0, min(count, sessionWaitPreviewMax))
	for _, row := range a.sessions.Sessions {
		if sessionRowWaiting(row) {
			rows = append(rows, row)
			if len(rows) == sessionWaitPreviewMax {
				break
			}
		}
	}
	return count, rows
}

func (a *App) sessionWaitRowVisible(threadID string) bool {
	_, rows := a.visibleSessionWaitRows(a.Now())
	return slices.ContainsFunc(rows, func(row sessionRow) bool { return row.ThreadID == threadID })
}

func (a *App) canOpenSessionWaitRow() bool {
	return a.Manage != nil && a.managementIsCLI() && a.managementTool() == "codex" && !a.sessionLoading && !a.mutationRunning() && !a.collectionBusy
}

func (a *App) canFocusSessionWaitSummary() bool {
	return !a.quickSwitchOpen && !a.sessionLoading && a.canOpenSessionWaitRow()
}

// FocusSessionWaitSummary targets the existing count on a shortcut-driven open.
func (a *App) FocusSessionWaitSummary() bool {
	if !a.canFocusSessionWaitSummary() || a.freshSessionWaitCount(a.Now()) == 0 {
		return false
	}
	a.focusTarget = sessionWaitSummaryKey
	a.sessionWaitShortcutFocus = true
	return true
}

func (a *App) openSessionWaitRow(threadID string, report *sessionReport, generation uint64) {
	if generation != a.sessionGeneration || report != a.sessions || !a.canOpenSessionWaitRow() || !a.sessionWaitRowVisible(threadID) {
		return
	}
	a.setManagementSection(managementTool)
	a.managementOrigin = sessionWaitRowPrefix + threadID
	id := sessionIdentity{threadID: threadID}
	a.openSessionDetail(id)
	a.revealSessionKey = id.key()
	a.Manage()
}

func (a *App) sessionWaitSummary(c *ui.Context, now time.Time) {
	count, rows := a.visibleSessionWaitRows(now)
	if count == 0 || a.Manage == nil {
		a.sessionWaitShortcutFocus = false
		if a.focusTarget == sessionWaitSummaryKey && a.Manage != nil && a.managementEnabled() {
			a.focusTarget = "sessions-open"
		}
		return
	}
	t := c.Theme()
	report, generation := a.sessions, a.sessionGeneration
	ui.Row(c).FillWidth().Wrap().Padding(0, t.Space(2), t.Space(1)).Gap(t.Space(1)).Children(func() {
		button := actionButton(c.Key(sessionWaitSummaryKey), "sessions", fmt.Sprintf(a.text("sessionWaitSummary"), count), true).Disabled(a.sessionLoading).
			FocusBind(&a.focusTarget, sessionWaitSummaryKey).OnClick(func() {
			a.sessionWaitShortcutFocus = false
			if !a.sessionLoading && a.freshSessionWaitCount(a.Now()) > 0 {
				a.setManagementTool("codex")
				a.setManagementSection(managementTool)
				a.sessionFilter = ""
				a.managementOrigin = sessionWaitSummaryKey
				a.managementFocusTarget = "sessions-read"
				a.Manage()
			}
		})
		if a.sessionWaitShortcutFocus && (a.focusTarget != sessionWaitSummaryKey || !a.canFocusSessionWaitSummary() || button.FocusLeft()) {
			a.sessionWaitShortcutFocus = false
		}
		if a.sessionWaitShortcutFocus {
			// Programmatic FocusBind leaves MyGo's keyboard focus visibility unchanged.
			button.ObserveInput(func(event ui.InputEvent) {
				if event.Kind == ui.InputPointerDown {
					a.sessionWaitShortcutFocus = false
				}
			}).DrawOver(func(p *ui.Painter, bounds ui.Rect) {
				if button.Focused() && !button.FocusVisible() {
					p.FocusRing(bounds, [4]float32{t.Radius, t.Radius, t.Radius, t.Radius})
				}
			})
		}
		a.sessionObservedTime(c, report.ObservedAt)
	})
	for _, row := range rows {
		key := sessionWaitRowPrefix + row.ThreadID
		var short, full []string
		for _, flag := range row.ActiveFlags {
			short = append(short, a.text("sessionWait:"+flag))
			full = append(full, a.text("sessionFlag:"+flag))
		}
		reason := a.joinParts(short...)
		fullReason := a.joinParts(full...)
		description := fullReason
		var title, shortID string
		tooltip, label := row.ThreadID, row.ThreadID
		if row.CWD == nil || count > 1 {
			shortID = report.threadIDLabel(row.ThreadID)
		}
		if row.CWD == nil {
			title = shortID
		} else {
			title, tooltip = filepath.Base(*row.CWD), *row.CWD
			label = a.joinParts(title, fullReason)
			if shortID != "" {
				label = a.joinParts(label, shortID)
			}
			description = a.joinParts(row.ThreadID, *row.CWD)
		}
		ui.ButtonBase(c.Key(fmt.Sprintf("%s@%p", key, report))).Role(ui.RoleButton).
			Label(label).Description(description).FillWidth().Gap(t.Space(1)).
			Padding(t.Space(.5), t.Space(2)).Radius(t.Radius).FocusBind(&a.focusTarget, key).
			Disabled(!a.canOpenSessionWaitRow()).OnClick(func() { a.openSessionWaitRow(row.ThreadID, report, generation) }).Children(func() {
			ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Bold().FontSize(t.Rem(.8)).Tooltip(tooltip).AccessHidden(true)
			if row.CWD != nil && shortID != "" {
				ui.Text(c, shortID).Shrink(0).MaxWidthPercent(sessionIDMaxWidthPercent).SingleLine().FontSize(t.Rem(.75)).Tooltip(row.ThreadID).AccessHidden(true)
			}
			background := t.Warning.Alpha(.12)
			if c.Preferences().HighContrast {
				background = t.SurfaceHover
			}
			ui.Box(c).Shrink(0).Padding(0, t.Space(1)).Radius(t.Radius).Background(background).
				Tooltip(fullReason).AccessHidden(true).Children(func() {
				ui.Text(c, reason).SingleLine().FontSize(t.Rem(.75)).TextColor(t.Text)
			})
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Shrink(0).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
		})
	}
}

func (a *App) sessionsView(c *ui.Context) {
	t := c.Theme()
	herdr := a.sessionSource == sessionSourceHerdr
	entry := a.managementSessionsEntry()
	a.managementPanelOf(c, managementPanelHead{key: "sessions-panel", icon: "sessions", title: a.text("sessionsTitle"), tint: t.TextMuted, dense: true}, func() {
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			a.desktopLinkControl(c)
			managedResult := !herdr && a.sessions.hasObservation()
			readKey := "sessions-read"
			if managedResult {
				a.sessionDisclosure(c, readKey, a.sessionActionsLabel(), &a.sessionControlsOpen)
				readKey = "sessions-reread"
			}
			if !managedResult || a.sessionControlsOpen {
				a.sessionReadControls(c, herdr, readKey)
			}
			if (!herdr || a.herdrCallerPresent) && (!managedResult || a.sessionLoading || a.sessionState == "unavailable" || a.sessionState == "unsupported") {
				a.sessionReadStatus(c)
			}
			if a.canReadHerdrAfterManagedFailure() {
				generation := a.sessionGeneration
				actionButton(c.Key("sessions-read-caller"), "sessions", a.text("sessionsReadCaller"), true).
					Description(a.text("herdrSessionsScopeShort")).Tooltip(a.text("herdrSessionsScopeShort")).
					FocusBind(&a.managementFocusTarget, "sessions-read-caller").OnClick(func() {
					a.readHerdrAfterManagedFailure(generation)
				})
			}
			if a.canOpenCallerActivityAfterManagedFailure() {
				generation, activityGeneration := a.sessionGeneration, a.sessionActivityGeneration
				actionButton(c.Key(callerActivityListKey), "activity", a.text("activityAction"), true).
					FocusBind(&a.managementFocusTarget, callerActivityListKey).HandleInput(ignoreRepeatedActivation).OnClick(func() {
					a.openCallerActivityAfterManagedFailure(generation, activityGeneration)
				})
			}
		})
		if herdr {
			a.herdrSessionsView(c)
		} else {
			a.managedSessionsView(c)
		}
		if !entry {
			a.sessionSourceDetails(c, true)
		}
	})
	// Entered for the sessions, the list comes first and the global selection
	// follows it, since the entry asked for the sessions; the notes on reading
	// the list qualify both, so they close the tab as a panel of their own.
	if entry {
		a.managementGlobalView(c)
		a.managementPanelOf(c, managementPanelHead{key: "sessions-notes", icon: "info", title: a.text("sessionsPointsTitle"), tint: t.TextMuted}, func() {
			a.sessionSourceDetails(c, false)
		})
	}
}

func (a *App) sessionReadControls(c *ui.Context, herdr bool, readKey string) {
	t := c.Theme()
	ui.Row(c.Key("sessions-source-selector")).FillWidth().Wrap().Gap(t.Space(1)).Role(ui.RoleGroup).Label(a.text("sessionsSource")).Children(func() {
		for _, option := range []struct{ source, icon string }{{sessionSourceManaged, "manage"}, {sessionSourceHerdr, "sessions"}} {
			key := "sessions-source:" + option.source
			a.managementChoice(c.Key(key), a.text("sessionsSource:"+option.source), option.icon, a.sessionSource == option.source, a.mutationRunning() || a.collectionBusy).
				FocusBind(&a.managementFocusTarget, key).
				OnClick(func() { a.setSessionSource(option.source) })
		}
	})
	scope := "sessionsScopeShort"
	if herdr {
		scope = "herdrSessionsScopeShort"
	}
	ui.Text(c, a.text(scope)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	missingCaller := herdr && !a.herdrCallerPresent
	var notice string
	if missingCaller {
		notice = a.text("herdrCallerMissingShort")
	} else if !herdr {
		notice = a.text("sessionsConnectionWarning")
	}
	if notice != "" {
		color := t.Warning
		if c.Preferences().HighContrast {
			color = t.Text
		}
		ui.Text(c, notice).FillWidth().FontSize(t.Rem(.85)).TextColor(color).Role(ui.RoleStatus)
	}
	generation := a.sessionGeneration
	reason := a.sessionReadBlockedReason()
	var description []string
	if reason != "" {
		description = append(description, a.text(reason))
	}
	if notice != "" {
		description = append(description, notice)
	}
	actionButton(c.Key(readKey), "refresh", a.text("sessionsRead"), true).AlignSelf(ui.Start).
		Description(a.joinParts(description...)).
		FocusBind(&a.managementFocusTarget, readKey).
		Disabled(missingCaller || a.sessionLoading || reason != "").
		OnClick(func() {
			if generation == a.sessionGeneration {
				a.readSessions()
			}
		})
	a.sessionReadBlockedNote(c, reason)
}

// sessionReadBlockedReason is the catalog key of the reason the Codex read
// action cannot run now: another operation, or a collection, is running. A
// loading read and a missing caller say so in their own status, so they give
// none. It is "" when nothing is in the way.
func (a *App) sessionReadBlockedReason() string {
	if a.sessionLoading || (a.sessionSource == sessionSourceHerdr && !a.herdrCallerPresent) {
		return ""
	}
	if a.sessionRequestBusy() || a.mutationRunning() || a.collectionBusy {
		return "sessionsReadBusy"
	}
	return ""
}

// sessionActionsLabel names the disclosure of the source and refresh actions
// after the source it holds.
func (a *App) sessionActionsLabel() string {
	return fmt.Sprintf(a.text("sessionsManagedActions"), a.text("sessionsSource:"+a.sessionSource))
}

// sessionLoginNote is what a session's login line says on demand: the login is
// unknown, and the session context is not the quota.
func (a *App) sessionLoginNote() string {
	return a.joinParts(a.text("sessionsLoginBody"), a.text("sessionsContextNote"))
}

// sessionReadBlockedNote says, beside a read action that cannot run, why it
// cannot. An empty key draws nothing.
func (a *App) sessionReadBlockedNote(c *ui.Context, key string) {
	if key == "" {
		return
	}
	t := c.Theme()
	ui.Text(c, a.text(key)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted).Role(ui.RoleStatus)
}

func (a *App) sessionReadStatus(c *ui.Context) {
	t := c.Theme()
	if a.sessionLoading {
		ui.Text(c, a.text("sessionsLoading")).FillWidth().Role(ui.RoleStatus)
	} else if a.sessionState != "" {
		color := t.TextMuted
		if a.sessionState != "available" {
			color = t.Warning
		}
		label := "sessions:" + a.sessionState
		if a.sessionState == "unavailable" {
			label = "sessionFailed:" + a.sessionSource
		}
		ui.Text(c, a.text(label)).FillWidth().TextColor(color).Role(ui.RoleStatus)
	} else {
		managementEmptyState(c, a.text("notRead"))
	}
}

func (a *App) sessionDisclosure(c *ui.Context, key, label string, open *bool) {
	t := c.Theme()
	ui.ButtonBase(c.Key(key)).Role(ui.RoleDisclosure).FillWidth().Justify(ui.Start).
		Padding(t.Space(1)).Radius(t.Radius).Label(label).Expanded(*open).FocusBind(&a.managementFocusTarget, key).
		OnClick(func() { *open = !*open }).Children(func() {
		ui.Row(c).Gap(t.Space(1)).Children(func() {
			angle := float32(180)
			if *open {
				angle = -90
			}
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
			ui.Text(c, label).FontSize(t.Rem(.85))
		})
	})
}

// sessionReadingPoints states the two points that change how a session list
// is read, under a heading: what the list is not filtered by, and that the
// login of each session is unknown. They stay visible; the supplement below
// them folds.
// sessionReadingPoints lists what changes how the list is read; headed is
// false when a panel around it already carries the heading.
func (a *App) sessionReadingPoints(c *ui.Context, headed bool) {
	t := c.Theme()
	lead, body := "sessionsNoFilterLead", "sessionsNoFilterBody"
	if a.sessionSource == sessionSourceHerdr {
		lead, body = "sessionsHerdrPaneLead", "sessionsHerdrPaneBody"
	}
	ui.Column(c.Key("sessions-reading-points")).FillWidth().Gap(t.Space(.75)).Children(func() {
		if headed {
			sectionHeading(c, a.text("sessionsPointsTitle"))
		}
		for _, point := range [...][2]string{{lead, body}, {"sessionsLoginLead", "sessionsLoginBody"}} {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(t.Space(1.5)).Children(func() {
				ui.Box(c).Size(5, 5).Shrink(0).Margin(t.Rem(.45), 0, 0, 0).Radius(3).Background(t.TextMuted).AccessHidden(true)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(t.Space(.25)).Children(func() {
					ui.Text(c, a.text(point[0])).Bold().FontSize(t.Rem(.85))
					ui.Text(c, a.text(point[1])).FillWidth().FontSize(t.Rem(.85))
				})
			})
		}
	})
}

func (a *App) sessionSourceDetails(c *ui.Context, headed bool) {
	t := c.Theme()
	a.sessionReadingPoints(c, headed)
	a.sessionDisclosure(c, "sessions-source-details", a.text("sessionsSourceDetails"), &a.sessionSourceDetailsOpen)
	if !a.sessionSourceDetailsOpen {
		return
	}
	scope, connection := "sessionsScope", "sessionsConnection"
	if a.sessionSource == sessionSourceHerdr {
		scope, connection = "herdrSessionsScope", "herdrSessionsConnection"
	}
	for _, key := range []string{scope, "sessionsContextNote", connection} {
		ui.Text(c, a.text(key)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	if a.sessionSource == sessionSourceHerdr && !a.herdrCallerPresent {
		ui.Text(c, a.text("herdrCallerMissing")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
}

func (a *App) managedSessionsView(c *ui.Context) {
	t := c.Theme()
	result := a.sessions
	if result == nil {
		return
	}
	stale := a.managedSessionsStale(result)
	if result.State == "available" || result.State == "partial" {
		statusColor := t.TextMuted
		if result.State == "partial" {
			statusColor = t.Warning
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text("sessions:"+result.State)).FontSize(t.Rem(.85)).TextColor(statusColor).Role(ui.RoleStatus)
			if *result.Truncated {
				ui.Text(c, a.text("sessionsTruncated")).FontSize(t.Rem(.85)).TextColor(t.Warning)
			}
			if stale {
				ui.Text(c, a.text("sessionsStale")).FontSize(t.Rem(.85)).TextColor(t.Warning)
			}
			a.sessionObservedTime(c, result.ObservedAt)
		})
	} else {
		a.sessionObservedView(c, result.ObservedAt, stale)
	}
	if len(result.Sessions) == 0 && result.State == "available" && !stale {
		managementEmptyState(c, a.text("sessionsEmpty"))
	}
	rows := result.Sessions
	childCounts := make(map[string]int)
	for _, row := range rows {
		if row.ParentThreadID != "" {
			childCounts[row.ParentThreadID]++
		}
	}
	query := a.sessionSearch(c, "managed-session-filter", &a.sessionFilter, "sessionFilterHint", len(rows))
	if slices.ContainsFunc(rows, sessionRowWaiting) {
		// Rows that wait come first; the rest keep the observed order.
		rows = slices.Clone(rows)
		slices.SortStableFunc(rows, func(left, right sessionRow) int {
			switch leftWaits, rightWaits := sessionRowWaiting(left), sessionRowWaiting(right); {
			case leftWaits == rightWaits:
				return 0
			case leftWaits:
				return -1
			}
			return 1
		})
	}
	matched := false
	generation := a.sessionActivityGeneration
	for _, row := range rows {
		if !matchesSessionFilter(row.ThreadID, row.CWD, query) {
			continue
		}
		matched = true
		var links []string
		if row.ParentThreadID != "" {
			links = append(links, a.text("sessionSubagentRole"))
		}
		if count := childCounts[row.ThreadID]; count > 0 {
			links = append(links, fmt.Sprintf(a.text("sessionDirectChildren"), count))
		}
		observed := managedSession(row, result.ObservedAt, stale)
		var openActivity func()
		if a.managedCallerActivityAvailable(observed.id, result) {
			openActivity = func() { a.openManagedActivityFromList(observed.id, result, generation) }
		}
		a.sessionListRow(c, observed, a.joinParts(links...), openActivity)
	}
	a.sessionSearchFeedback(c.Key("managed-session-filter-feedback"), len(rows) > 0 && !matched)
}

func (a *App) sessionSearch(c *ui.Context, key string, filter *string, hint string, count int) string {
	if count > 1 || *filter != "" || a.managementFocusTarget == key {
		c.OnWindowShortcut(ui.Cmd, ui.KeyF, func() { a.managementFocusTarget = key })
		ui.SearchField(c.Key(key), filter).FillWidth().
			Label(a.text("sessionFilter")).Placeholder(a.text(hint)).
			FocusBind(&a.managementFocusTarget, key)
	}
	return strings.ToLower(strings.TrimSpace(*filter))
}

func (a *App) sessionSearchFeedback(c *ui.Context, empty bool) {
	ui.Column(c).FillWidth().Role(ui.RoleStatus).Children(func() {
		if empty {
			ui.Text(c, a.text("sessionFilterEmpty")).FillWidth().TextColor(c.Theme().TextMuted)
		}
	})
}

func matchesSessionFilter(threadID string, cwd *string, normalizedQuery string) bool {
	return normalizedQuery == "" || strings.Contains(strings.ToLower(threadID), normalizedQuery) ||
		cwd != nil && strings.Contains(strings.ToLower(*cwd), normalizedQuery)
}

func (a *App) managedSessionsStale(result *sessionReport) bool {
	return a.sessionLoading || a.sessionStale || result.hasObservation() && sessionFreshnessRemaining(result.ObservedAt, a.Now()) == 0
}

func (a *App) herdrSessionsView(c *ui.Context) {
	result := a.herdrSessions
	if result == nil {
		return
	}
	stale := a.herdrStatusStale(result)
	a.sessionObservedView(c, result.ObservedAt, stale)
	generation := a.sessionActivityGeneration
	for _, row := range result.Sessions {
		observed := herdrSession(row, result.ObservedAt, stale)
		var openActivity func()
		if a.callerActivityAvailable(observed.id, result) {
			openActivity = func() { a.openCallerActivityFromList(observed.id, result, generation) }
		}
		a.sessionListRow(c, observed, "", openActivity)
	}
}

func (a *App) sessionListRow(c *ui.Context, row observedSession, relationship string, openActivity func()) {
	if openActivity == nil {
		a.sessionRowView(c, row, relationship)
		return
	}
	ui.Row(c.Key(row.id.key() + ":actions")).FillWidth().AlignItems(ui.Center).Gap(c.Theme().Space(1)).Children(func() {
		a.sessionRowView(c, row, relationship).Grow(1).Shrink(1).MinWidth(0)
		actionButton(c.Key("session-list-activity"), "activity", a.text("sessionActivityOpenFromList"), false).
			OnClick(openActivity)
	})
}

func sessionIDSuffix(identifier string) string {
	return identifier[max(0, len(identifier)-12):]
}

func (r *sessionReport) threadIDLabel(identifier string) string {
	start := len(identifier) - len(sessionIDSuffix(identifier))
	// Use the full observation so search does not rename the remaining rows.
	for start > 0 && slices.ContainsFunc(r.Sessions, func(row sessionRow) bool {
		return row.ThreadID != identifier && strings.HasSuffix(row.ThreadID, identifier[start:])
	}) {
		start--
	}
	return identifier[start:]
}

func (a *App) sessionRowView(c *ui.Context, row observedSession, relationship string) ui.Element {
	t := c.Theme()
	key := row.id.key()
	location := a.sessionLocation(row.cwd)
	identifier := row.id.threadID
	if identifier == "" {
		identifier = row.id.herdrRef.Value
	}
	suffix := sessionIDSuffix(identifier)
	if row.id.threadID != "" && a.sessions != nil {
		suffix = a.sessions.threadIDLabel(identifier)
	}
	label := location + " / " + suffix
	title, titleTooltip := location, location
	shortIDOnly := row.parentThreadID != "" && row.cwd == nil
	if shortIDOnly {
		label, title, titleTooltip = suffix, suffix, identifier
	}
	description := a.sessionStatusDescription(row)
	// The label already names the identifier when its short form is the whole.
	if suffix != identifier {
		description = a.joinParts(description, identifier)
	}
	if row.cwd != nil {
		description = a.joinParts(description, *row.cwd)
	}
	if relationship != "" {
		description = a.joinParts(description, relationship)
	}
	if row.stale {
		description = a.joinParts(description, a.text("sessionsStale"))
	}
	disabled := a.mutationRunning() || a.collectionBusy
	generation := a.sessionGeneration
	fill, _ := overviewRaisedSurface(c, a.effectiveOverviewBackground(c))
	button := ui.ButtonBase(c.Key(key)).Label(label).Description(description).FillWidth().Padding(t.Space(2), t.Space(3)).Radius(t.Radius).
		HandleInput(ignoreRepeatedActivation).Disabled(disabled).OnClick(func() {
		if generation == a.sessionGeneration && a.managementWindowPresented() {
			a.openSessionDetail(row.id)
		}
	})
	if !disabled && button.Hovered() {
		fill = t.SurfaceHover
	}
	button.Background(fill)
	if a.managementFocusTarget == key {
		button.Focus(ui.FocusOptions{PreventScroll: a.revealSessionKey != key})
		a.revealSessionKey = ""
		a.managementFocusTarget = ""
	}
	button.Children(func() {
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				ui.Text(c, title).Grow(1).MinWidth(0).Bold().SingleLine().Tooltip(titleTooltip)
				if !shortIDOnly {
					ui.Text(c, suffix).MaxWidthPercent(sessionIDMaxWidthPercent).SingleLine().FontSize(t.Rem(.75)).TextColor(t.TextMuted).Tooltip(identifier)
				}
				ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180).AccessHidden(true)
			})
			a.sessionStatusView(c, row, relationship, true)
		})
	})
	return button
}

func (a *App) sessionStatusLabel(row observedSession) string {
	if row.id.threadID == "" {
		return a.text("herdrStatus") + ": " + a.text("herdrStatus:"+row.status)
	}
	return a.text("sessionStatus:" + row.status)
}

func (a *App) sessionStatusDescription(row observedSession) string {
	var parts []string
	if !row.stale && !a.sessionLoading {
		for _, flag := range row.flags {
			parts = append(parts, a.text("sessionFlag:"+flag))
		}
	}
	return strings.Join(append(parts, a.sessionStatusLabel(row)), a.separator())
}

func (a *App) sessionStatusView(c *ui.Context, row observedSession, relationship string, compact bool) {
	t := c.Theme()
	color := t.TextMuted
	if row.id.threadID != "" && !row.stale && !a.sessionLoading {
		switch row.status {
		case "active":
			color = t.Success
		case "system_error":
			color = t.Danger
		}
	}
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(t.Space(2)).GapY(t.Space(.5)).Children(func() {
		if !row.stale && !a.sessionLoading {
			for _, flag := range row.flags {
				text := ui.Text(c, a.text("sessionFlag:"+flag)).Bold().TextColor(t.Warning)
				if compact {
					text.MaxWidthPercent(100).FontSize(t.Rem(.85))
				} else {
					text.FillWidth()
				}
			}
		}
		ui.Row(c).MinWidth(0).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Box(c).Size(7, 7).Shrink(0).Radius(4).Background(color).AccessHidden(true)
			ui.Text(c, a.sessionStatusLabel(row)).MinWidth(0).FontSize(t.Rem(.85)).TextColor(color)
		})
		if relationship != "" {
			ui.Text(c, relationship).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		}
	})
}

func (a *App) sessionObservedView(c *ui.Context, observedAt time.Time, stale bool) {
	t := c.Theme()
	if stale {
		ui.Text(c, a.text("sessionsStale")).FillWidth().TextColor(t.Warning)
	}
	a.sessionObservedTime(c, observedAt)
}

func (a *App) sessionObservedTime(c *ui.Context, at time.Time) {
	observationTimeView(c, a.text("observed"), at)
}

func observationTimeView(c *ui.Context, label string, at time.Time) {
	t := c.Theme()
	full := observationTimeLabel(label, at, localDateTimePrecise)
	short := observationTimeLabel(label, at, "01/02 15:04")
	ui.Box(c).Role(ui.RoleGroup).Label(short).Tooltip(full).Children(func() {
		ui.Text(c, short).FontSize(t.Rem(.8)).TextColor(t.TextMuted).AccessHidden(true)
	})
}

func (a *App) sessionObservationLabel(at time.Time, layout string) string {
	return observationTimeLabel(a.text("observed"), at, layout)
}

func observationTimeLabel(label string, at time.Time, layout string) string {
	return label + " " + at.Local().Format(layout)
}
