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

func (a *App) claudeSessionsView(c *ui.Context, report claudeSessionObservation) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(t.Space(2)).Padding(t.Space(3)).Radius(t.Radius).Background(t.Surface).Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text("claudeSessionsTitle")).Bold()
			if report.Preview {
				ui.Text(c, a.text("claudeSessionsPreview")).FontSize(t.Rem(.85)).TextColor(t.Warning)
			}
		})
		ui.Text(c, a.text("claudeSessionsSource")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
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
		if !report.ObservedAt.IsZero() {
			ui.Text(c, a.text("observed")+"  "+report.ObservedAt.Local().Format(time.RFC3339)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
		if report.Truncated {
			ui.Text(c, a.text("claudeSessionsTruncated")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
		}
		for _, row := range report.Rows {
			a.claudeSessionRowView(c, row, report.Preview)
		}
	})
}

func (a *App) claudeSessionRowView(c *ui.Context, row claudeSessionDisplayRow, preview bool) {
	t := c.Theme()
	color := t.TextMuted
	status := "claudeStatusUnknown"
	switch row.Status {
	case "busy":
		status, color = "claudeStatusBusy", t.Success
	case "waiting":
		status, color = "claudeStatusWaiting", t.Warning
	case "idle":
		status = "claudeStatusIdle"
	}
	kind := "claudeKindUnknown"
	switch row.Kind {
	case "interactive":
		kind = "claudeKindInteractive"
	case "background":
		kind = "claudeKindBackground"
	}
	ui.Divider(c)
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text(status)).Bold().TextColor(color).FontSize(t.Rem(.9))
			ui.Text(c, a.text(kind)).FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		})
		if row.Status == "waiting" {
			if reason := claudeWaitingLabel(row.WaitingFor); reason != "" {
				ui.Text(c, a.text(reason)).FillWidth().FontSize(t.Rem(.82)).TextColor(t.Warning)
			}
		}
		if row.JobID != "" {
			ui.Text(c, a.text(claudeJobLabel(row.Lifecycle))).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			ui.Text(c, a.text("claudeJobID")+"  "+row.JobID).FillWidth().FontSize(t.Rem(.85))
		}
		if row.ID != "" {
			ui.Text(c, a.text("sessionID")+"  "+row.ID).FillWidth().FontSize(t.Rem(.85))
		}
		if row.CWD != "" {
			ui.Text(c, row.CWD).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
		if preview && row.Kind == "interactive" && row.ID == demoClaudeSessionID && a.managementSection == managementTool {
			actionButton(c.Key("claude-timeline"), "activity", a.text("claudeTimeline"), true).
				FocusBind(&a.managementFocusTarget, "claude-timeline").Disabled(a.switchApplying).OnClick(a.openClaudeTimeline)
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
