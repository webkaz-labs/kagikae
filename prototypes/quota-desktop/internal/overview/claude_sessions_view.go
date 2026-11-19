package overview

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type claudeSessionObservation struct {
	Preview    bool
	State      string
	ObservedAt time.Time
	Truncated  bool
	Rows       []claudeSessionDisplayRow
}

type claudeSessionDisplayRow struct {
	ID, JobID, Kind, Status, Lifecycle, WaitingFor, CWD string
}

type claudeTimelineSelection struct {
	row         claudeSessionDisplayRow
	observedAt  time.Time
	contextOpen bool
}

const claudeTimelineKey = "claude-timeline"

func (row claudeSessionDisplayRow) hasDemoSavedActivity() bool {
	return row.Kind == "interactive" && row.ID == demoClaudeSessionID && row.CWD == demoClaudeSessionCWD
}

func (a *App) claudeSessionsView(c *ui.Context, report claudeSessionObservation) {
	t := c.Theme()
	compact := report.Preview && (report.State == "available" || report.State == "partial")
	details := !compact || a.claudeSessionListDetailsOpen
	ui.Column(c).FillWidth().Gap(t.Space(2)).Padding(t.Space(3)).Radius(t.Radius).Background(t.Surface).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text("claudeSessionsTitle")).Bold().Role(ui.RoleHeading).Level(2)
			if report.Preview {
				ui.Text(c, a.text("claudeSessionsPreview")).FontSize(t.Rem(.85)).TextColor(t.Warning)
			}
			if compact {
				a.claudeObservationControl(c, "claude-session-list-details", &a.claudeSessionListDetailsOpen)
			}
		})
		if details {
			ui.Text(c, a.text("claudeSessionsSource")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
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
		ui.Text(c, a.text(stateLabel)).FillWidth().FontSize(t.Rem(.9)).TextColor(stateColor).Role(ui.RoleStatus)
		ui.Text(c, a.text("claudeSessionsAuth")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		if report.State != "available" && report.State != "partial" {
			return
		}
		if details && !report.ObservedAt.IsZero() {
			ui.Text(c, a.text("observed")+"  "+report.ObservedAt.Local().Format(time.RFC3339)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
		if report.Truncated {
			ui.Text(c, a.text("claudeSessionsTruncated")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
		}
		for _, row := range report.Rows {
			a.claudeSessionRowView(c, row, report, details)
		}
	})
}

func (a *App) claudeObservationControl(c *ui.Context, key string, open *bool) {
	button := actionButton(c.Key(key), "info", a.text("claudeObservationDetails"), false).Shrink(0).
		Role(ui.RoleDisclosure).Expanded(*open).FocusBind(&a.managementFocusTarget, key).
		OnClick(func() { *open = !*open })
	if *open {
		button.OnShortcut(0, ui.KeyEscape, func() { *open = false })
	}
}

func (a *App) claudeTimelineView(c *ui.Context, selection *claudeTimelineSelection) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2), t.Space(4)).Children(func() {
		source := a.text("claudeSessionsSource")
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.sessionLocation(&selection.row.CWD)).Bold().Grow(1).MinWidth(t.Rem(6)).SingleLine().
				Role(ui.RoleHeading).Level(2).Tooltip(selection.row.CWD)
			a.claudeSessionStatusView(c, selection.row.Status).Tooltip(source)
			a.claudeObservationControl(c, "claude-context", &selection.contextOpen)
		})
		a.sessionObservedView(c, selection.observedAt.Local(), false)
		if selection.contextOpen {
			ui.Text(c, selection.row.CWD).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, source).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, a.text("claudeSessionsAuth")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	})
	ui.Divider(c)
	ui.Box(c).FillWidth().Grow(1).Children(func() { a.claudeTimeline.View(c) })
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

func (a *App) claudeSessionRowView(c *ui.Context, row claudeSessionDisplayRow, report claudeSessionObservation, details bool) {
	t := c.Theme()
	kind := "claudeKindUnknown"
	switch row.Kind {
	case "interactive":
		kind = "claudeKindInteractive"
	case "background":
		kind = "claudeKindBackground"
	}
	ui.Divider(c)
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Row(c).FillWidth().Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
			location := a.text("sessionCWDUnknown")
			if row.CWD != "" {
				location = a.sessionLocation(&row.CWD)
			}
			ui.Text(c, location).Bold().Grow(1).MinWidth(0).SingleLine().
				Role(ui.RoleHeading).Level(3).Tooltip(row.CWD)
			ui.Text(c, a.text(kind)).FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		})
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			a.claudeSessionStatusView(c, row.Status)
			if row.JobID != "" {
				ui.Text(c, a.text(claudeJobLabel(row.Lifecycle))).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
		})
		if row.Status == "waiting" {
			if reason := claudeWaitingLabel(row.WaitingFor); reason != "" {
				ui.Text(c, a.text(reason)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.Warning)
			}
		}
		if report.Preview && row.hasDemoSavedActivity() && a.managementSection == managementTool {
			selection := claudeTimelineSelection{row: row, observedAt: report.ObservedAt}
			actionButton(c.Key(claudeTimelineKey), "activity", a.text("claudeTimeline"), true).
				Description(a.text("claudeSessionsPreview")).
				FocusBind(&a.managementFocusTarget, claudeTimelineKey).Disabled(a.switchApplying).OnClick(func() { a.openClaudeTimeline(selection) })
		}
		if details {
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
