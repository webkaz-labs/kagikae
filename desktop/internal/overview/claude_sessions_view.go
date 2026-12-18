package overview

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type claudeSessionObservation struct {
	Preview    bool
	State      string
	ObservedAt time.Time
	Truncated  bool
	Rows       []claudeSessionDisplayRow
	supplied   bool
	// live is the connected tab's registry reading (claudeLiveObservation).
	live            bool
	cliUnavailable  bool
	fixtureActivity func(bool) claudeFixtureActivity
}

type claudeSessionDisplayRow struct {
	ID, JobID, Kind, Status, Lifecycle, WaitingFor, CWD string
	locationOpen                                        bool
	locationOrdinal                                     int
	fixtureScope                                        claudeFixtureScope
	fixtureProcess                                      claudeFixtureProcess
	fixtureKey                                          string
	source                                              string
	observedAt                                          time.Time
	stale                                               bool
	otherObservations                                   []claudeStatusObservation
}

type claudeStatusObservation struct {
	status, waitingFor, source string
	observedAt                 time.Time
	stale                      bool
}

type claudeTimelineSelection struct {
	row         claudeSessionDisplayRow
	contextOpen bool
}

func (a *App) claudeSessionsView(c *ui.Context, report claudeSessionObservation) {
	a.claudeSessionsViewLed(c, report, nil)
}

// claudeSessionsViewLed is claudeSessionsView with lead, when not nil, drawn
// first under the heading: the action that reads the list belongs to the
// list's group.
func (a *App) claudeSessionsViewLed(c *ui.Context, report claudeSessionObservation, lead func()) {
	t := c.Theme()
	compact := report.Preview && (report.State == "available" || report.State == "partial")
	details := !compact || a.claudeSessionListDetailsOpen
	rowProvenance := slices.ContainsFunc(report.Rows, func(row claudeSessionDisplayRow) bool { return row.source != "" })
	title, source, auth, timestamp := "sessionsTitle", "claudeSessionsSource", "claudeSessionsAuth", "observed"
	// A supplied list without a CLI is the only content of its own window;
	// every other list is a group of a management tab.
	inManagement := !report.supplied || a.Reader != nil
	headingLevel := 2
	if !inManagement {
		headingLevel = 1
	}
	if report.supplied {
		title, source, auth, timestamp = "claudeSessionSnapshotTitle", "claudeSessionSnapshotSource", "claudeSessionSnapshotScope", "claudeSessionSnapshotImported"
	} else if report.live {
		source = "claudeRegistrySource"
	}
	status := func() {
		if report.Preview {
			ui.Text(c, a.text("claudeSessionsPreview")).FontSize(t.Rem(.85)).TextColor(t.Warning)
		}
		if compact {
			conflict := slices.ContainsFunc(report.Rows, claudeSessionDisplayRow.hasStatusConflict)
			a.claudeObservationControl(c, "claude-session-list-details", &a.claudeSessionListDetailsOpen, conflict)
		}
	}
	body := func() {
		if lead != nil {
			lead()
		}
		if details && !rowProvenance {
			ui.Text(c, a.text(source)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
		stateLabel, stateColor := "claudeSessionsUnavailable", t.Warning
		switch report.State {
		case "available":
			stateLabel, stateColor = "claudeSessionsObserved", t.TextMuted
			if len(report.Rows) == 0 && !report.Truncated {
				stateLabel = "claudeSessionsEmpty"
			}
		case "partial":
			stateLabel = "claudeSessionsPartial"
		}
		if (details && !report.supplied) || stateLabel != "claudeSessionsObserved" {
			ui.Text(c, a.text(stateLabel)).FillWidth().FontSize(t.Rem(.9)).TextColor(stateColor).Role(ui.RoleStatus)
		}
		if details {
			ui.Text(c, a.text(auth)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			if report.cliUnavailable {
				ui.Text(c, a.text("claudeSessionCLIUnavailable")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			}
		}
		if report.State != "available" && report.State != "partial" {
			return
		}
		if details && !rowProvenance && !report.ObservedAt.IsZero() {
			timedTextBy(c, func(form timeForm) string {
				return a.text(timestamp) + "  " + secondsTime(report.ObservedAt, form)
			}).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
		if report.Truncated {
			truncated := "claudeSessionsTruncated"
			if report.live {
				truncated = "claudeRegistryTruncated"
			}
			ui.Text(c, a.text(truncated)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
		}
		hint := "claudeSessionFilterHint"
		if report.supplied {
			hint = "claudeSnapshotFilterHint"
		}
		query := a.sessionSearch(c, "claude-session-filter", &a.claudeSessionFilter, hint, len(report.Rows))
		matched := false
		for index := range report.Rows {
			row := &report.Rows[index]
			if !a.matchesClaudeSession(*row, query) {
				continue
			}
			matched = true
			if report.supplied || report.live {
				a.suppliedClaudeRow(c.Key("snapshot-row-"+strconv.Itoa(index)), row, headingLevel+1)
			} else {
				a.claudeSessionRowView(c, *row, report, details, headingLevel+1)
			}
		}
		a.sessionSearchFeedback(c.Key("claude-session-filter-feedback"), len(report.Rows) > 0 && !matched)
	}
	// In a management tab the list is the tab's sessions panel, with the key
	// the panel has before a read, so what holds focus in it keeps it; in its
	// own window it keeps the window's title style.
	if inManagement {
		a.managementPanelOf(c, managementPanelHead{key: claudeSessionsPanelKey, icon: "sessions", title: a.text(title), tint: t.TextMuted, status: status}, body)
		return
	}
	ui.Column(c).FillWidth().Gap(t.Space(2)).Padding(t.Space(3)).Radius(t.Radius).Background(t.Surface).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text(title)).Bold().Role(ui.RoleHeading).Level(headingLevel)
			status()
		})
		body()
	})
}

// claudeSessionsPanelKey identifies the Claude sessions panel of a management
// tab before and after a read.
const claudeSessionsPanelKey = "sessions"

func (a *App) matchesClaudeSession(row claudeSessionDisplayRow, query string) bool {
	return matchesSessionFilter(row.ID, &row.CWD, query) ||
		strings.Contains(strings.ToLower(row.demoWorkName(a.Japanese)), query)
}

func (a *App) revealClaudeSession(row claudeSessionDisplayRow) {
	if !a.matchesClaudeSession(row, strings.ToLower(strings.TrimSpace(a.claudeSessionFilter))) {
		a.claudeSessionFilter = ""
	}
	a.managementFocusTarget = row.fixtureKey
}

func (row claudeSessionDisplayRow) hasStatusConflict() bool {
	states := []string{"busy", "waiting", "idle"}
	if !slices.Contains(states, row.Status) {
		return false
	}
	return slices.ContainsFunc(row.otherObservations, func(other claudeStatusObservation) bool {
		if !slices.Contains(states, other.status) {
			return false
		}
		primaryReason, otherReason := claudeWaitingLabel(row.WaitingFor), claudeWaitingLabel(other.waitingFor)
		return row.Status != other.status || (row.Status == "waiting" && primaryReason != "" && otherReason != "" && primaryReason != otherReason)
	})
}

func (a *App) claudeObservationControl(c *ui.Context, key string, open *bool, conflict bool) {
	icon := "info"
	label := a.text("claudeObservationDetails")
	if conflict {
		icon = "warning"
	}
	button := actionButton(c.Key(key), icon, label, false).Shrink(0).
		Role(ui.RoleDisclosure).Expanded(*open).FocusBind(&a.managementFocusTarget, key).
		OnClick(func() { *open = !*open })
	if conflict {
		reason := a.text("claudeObservationConflict")
		button.Description(reason).Tooltip(reason)
		if !c.Preferences().HighContrast {
			button.TextColor(c.Theme().Warning)
		}
	}
	if *open {
		button.OnShortcut(0, ui.KeyEscape, func() { *open = false })
	}
}

func (a *App) claudeTimelineView(c *ui.Context, selection *claudeTimelineSelection) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2), t.Space(4)).Children(func() {
		row := selection.row
		source := a.text(row.source)
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.sessionLocation(&selection.row.CWD)).Bold().Grow(1).MinWidth(t.Rem(6)).SingleLine().
				Role(ui.RoleHeading).Level(2).Tooltip(selection.row.CWD)
			a.claudeSessionStatusView(c, selection.row.Status).Tooltip(source)
			a.claudeObservationControl(c, "claude-context", &selection.contextOpen, row.hasStatusConflict())
			if row.fixtureProcess == demoClaudeLaunch && a.claudeFixtureStep < claudeFixtureCleared {
				const key = "claude-advance-observation"
				actionButton(c.Key(key), "refresh", a.text("claudeAdvanceObservation"), false).Shrink(0).
					FocusBind(&a.managementFocusTarget, key).OnClick(a.advanceClaudeFixtureObservation)
			}
		})
		a.sessionObservedView(c, row.observedAt, row.stale)
		a.claudeWaitingReason(c, row.Status, row.WaitingFor, t.Warning)
		if selection.contextOpen {
			ui.Text(c, selection.row.CWD).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, source).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, a.text("claudeSessionsAuth")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			a.claudeAdditionalStatusView(c, row.otherObservations)
		}
	})
	ui.Divider(c)
	ui.Box(c).FillWidth().Grow(1).Children(func() { a.claudeTimeline.contentView(c, ui.Transparent) })
}

func (a *App) claudeSessionStatusView(c *ui.Context, state string) ui.Element {
	t := c.Theme()
	color := t.TextMuted
	status := "claudeStatusUnknown"
	switch state {
	case "busy":
		status, color = "claudeStatusBusy", t.Success
	case "waiting":
		status, color = "claudeStatusWaiting", t.Warning
	case "idle":
		status = "claudeStatusIdle"
	}
	return ui.Text(c, a.text(status)).Bold().TextColor(color).FontSize(t.Rem(.9))
}

func claudeKindLabel(kind string) string {
	switch kind {
	case "interactive":
		return "claudeKindInteractive"
	case "background":
		return "claudeKindBackground"
	default:
		return "claudeKindUnknown"
	}
}

func numberedClaudeLocation(separator, location string, ordinal int) string {
	return strconv.Itoa(ordinal) + separator + location
}

// suppliedClaudeRow is a supplied or live row. A live registry row reports no
// kind.
func (a *App) suppliedClaudeRow(c *ui.Context, row *claudeSessionDisplayRow, headingLevel int) {
	t := c.Theme()
	location := a.text("sessionCWDUnknown")
	if row.CWD != "" {
		location = a.sessionLocation(&row.CWD)
	}
	if row.locationOrdinal > 0 {
		location = numberedClaudeLocation(a.separator(), location, row.locationOrdinal)
	}
	ui.Column(c).FillWidth().Children(func() {
		ui.Divider(c)
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
			ui.Text(c, location).Bold().Grow(1).MinWidth(t.Rem(5)).SingleLine().Role(ui.RoleHeading).Level(headingLevel)
			if row.Kind != "" {
				ui.Text(c, a.text(claudeKindLabel(row.Kind))).FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			}
			a.claudeSessionStatusView(c, row.Status)
			a.claudeWaitingReason(c, row.Status, row.WaitingFor, t.Warning)
			if row.Kind == "background" && row.Lifecycle != "" {
				ui.Text(c, a.text(claudeJobLabel(row.Lifecycle))).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
			if row.CWD != "" {
				label := a.joinParts(a.text("sessionCWD"), location)
				actionButton(c.Key("location"), "info", label, false).Role(ui.RoleDisclosure).Expanded(row.locationOpen).
					OnClick(func() { row.locationOpen = !row.locationOpen })
			}
		})
		if row.locationOpen {
			ui.Text(c, row.CWD).FillWidth().Selectable().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
	})
}

func (a *App) claudeSessionRowView(c *ui.Context, row claudeSessionDisplayRow, report claudeSessionObservation, details bool, headingLevel int) {
	t := c.Theme()
	workName := ""
	if report.Preview {
		workName = row.demoWorkName(a.Japanese)
	}
	ui.Divider(c)
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Row(c).FillWidth().Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
			location := a.text("sessionCWDUnknown")
			if row.CWD != "" {
				location = a.sessionLocation(&row.CWD)
			}
			help := row.CWD
			if workName != "" {
				location = workName
				help = workName + "\n" + row.CWD
			}
			ui.Text(c, location).Bold().Grow(1).MinWidth(0).SingleLine().
				Role(ui.RoleHeading).Level(headingLevel).Tooltip(help)
			ui.Text(c, a.text(claudeKindLabel(row.Kind))).FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		})
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			a.claudeSessionStatusView(c, row.Status).Tooltip(a.text(row.source))
			if row.stale && !details {
				ui.Text(c, a.text("sessionsStale")).FontSize(t.Rem(.8)).TextColor(t.Warning)
			}
			if row.JobID != "" {
				ui.Text(c, a.text(claudeJobLabel(row.Lifecycle))).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
		})
		a.claudeWaitingReason(c, row.Status, row.WaitingFor, t.Warning)
		if report.Preview && row.fixtureKey != "" && a.managementSection == managementSessions {
			selection := claudeTimelineSelection{row: row}
			label := a.text("claudeTimeline")
			name := label
			if workName != "" {
				name = a.joinParts(name, workName)
			}
			actionButton(c.Key(row.fixtureKey), "activity", label, true).AlignSelf(ui.Start).Label(name).
				Description(a.text("claudeSessionsPreview")).
				FocusBind(&a.managementFocusTarget, row.fixtureKey).Disabled(a.switchApplying).
				OnClick(func() { a.openClaudeTimeline(selection, report.fixtureActivity) })
		}
		if details {
			if row.source != "" {
				ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
					a.claudeObservationProvenance(c, a.text(row.source), row.observedAt, row.stale)
				})
			}
			a.claudeAdditionalStatusView(c, row.otherObservations)
			if row.JobID != "" {
				ui.Text(c, a.text("claudeJobID")+"  "+row.JobID).FillWidth().FontSize(t.Rem(.85))
			}
			if row.ID != "" {
				ui.Text(c, a.text("sessionID")+"  "+row.ID).FillWidth().FontSize(t.Rem(.85))
			}
			if row.CWD != "" {
				ui.Text(c, row.CWD).FillWidth().Selectable().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			}
		}
	})
}

func (a *App) claudeAdditionalStatusView(c *ui.Context, observations []claudeStatusObservation) {
	t := c.Theme()
	for _, observation := range observations {
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			source := a.text(observation.source)
			a.claudeSessionStatusView(c, observation.status).Tooltip(source)
			a.claudeWaitingReason(c, observation.status, observation.waitingFor, t.TextMuted)
			a.claudeObservationProvenance(c, source, observation.observedAt, observation.stale)
		})
	}
}

func (a *App) claudeWaitingReason(c *ui.Context, status, waitingFor string, color ui.Color) {
	if reason := claudeWaitingLabel(waitingFor); status == "waiting" && reason != "" {
		ui.Text(c, a.text(reason)).FontSize(c.Theme().Rem(.82)).TextColor(color)
	}
}

func (a *App) claudeObservationProvenance(c *ui.Context, source string, observedAt time.Time, stale bool) {
	t := c.Theme()
	ui.Text(c, source).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	if !observedAt.IsZero() {
		a.sessionObservedTime(c, observedAt)
	}
	if stale {
		ui.Text(c, a.text("sessionsStale")).FontSize(t.Rem(.8)).TextColor(t.Warning)
	}
}

func claudeWaitingLabel(reason string) string {
	switch reason {
	case "permission prompt":
		return "claudeWaitingPermission"
	case "input needed":
		return "claudeWaitingInput"
	case "sandbox request":
		return "claudeWaitingSandbox"
	case "worker request":
		return "claudeWaitingWorker"
	case "dialog open":
		return "claudeWaitingDialog"
	default:
		return ""
	}
}

func claudeJobLabel(state string) string {
	switch state {
	case "working":
		return "claudeJobWorking"
	case "blocked":
		return "claudeJobBlocked"
	case "done":
		return "claudeJobDone"
	case "failed":
		return "claudeJobFailed"
	case "stopped":
		return "claudeJobStopped"
	default:
		return "claudeJobUnknown"
	}
}
