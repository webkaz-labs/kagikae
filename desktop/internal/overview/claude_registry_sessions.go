package overview

import (
	"context"

	"github.com/egoist/mygo/ui"
)

// claudeLiveReading is the connected Claude tab's explicit read of the
// offline `kae sessions claude --json` (desktop/DESIGN.md, the Claude tab of
// the connected app). It lives in memory only.
type claudeLiveReading struct {
	report     *claudeAdoptionReport
	failed     bool
	generation uint64
	cancel     context.CancelFunc
}

// resetClaudeLive drops the list and cancels a read in flight; a callback of
// the cancelled read is rejected by its generation.
func (a *App) resetClaudeLive() {
	if a.claudeLive.cancel != nil {
		a.claudeLive.cancel()
	}
	a.claudeLive = claudeLiveReading{generation: a.claudeLive.generation + 1}
}

func (a *App) canReadClaudeLive() bool {
	return !a.closed && !a.mutationRunning() && a.Reader != nil && a.Publish != nil && a.claudeLive.cancel == nil &&
		a.managementIsCLI() && a.managementTool() == "claude"
}

// readClaudeLive runs only on the read action; navigation does not read.
func (a *App) readClaudeLive() {
	if !a.canReadClaudeLive() {
		return
	}
	previous := a.claudeLive.report
	a.resetClaudeLive()
	a.claudeLive.report = previous
	ctx, cancel := context.WithCancel(context.Background())
	a.claudeLive.cancel = cancel
	generation, reader, publish := a.claudeLive.generation, a.Reader, a.Publish
	go func() {
		report, err := reader.claudeAdoption(ctx)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.claudeLive.generation {
				return
			}
			cancel()
			a.claudeLive.cancel = nil
			if err != nil {
				a.claudeLive.failed = true
				return
			}
			a.claudeLive.failed = false
			a.claudeLive.report = &report
		})
	}()
}

// claudeLiveObservation is the list a reading shows: the registry's running
// sessions only. A CLI without a registry reading shows as unavailable.
func claudeLiveObservation(report claudeAdoptionReport) claudeSessionObservation {
	state := report.RegistryState
	if state != "available" {
		state = "unavailable"
	}
	observation := claudeSessionObservation{live: true, State: state, ObservedAt: report.ObservedAt, Truncated: report.RegistryTruncated}
	if state != "available" {
		return observation
	}
	for _, row := range report.Running {
		observation.Rows = append(observation.Rows, claudeSessionDisplayRow{ID: row.ID, Status: row.Status, CWD: row.CWD})
	}
	return observation
}

// claudeLiveSessionsView is the connected Claude tab without a supplied list
// or parent: the read action, its progress or failure, and the last list.
func (a *App) claudeLiveSessionsView(c *ui.Context) {
	t := c.Theme()
	const key = "claude-sessions-read"
	if a.claudeLive.report == nil {
		ui.Text(c, a.text("claudeSessionsTitle")).Bold().Role(ui.RoleHeading).Level(2)
		ui.Text(c, a.text("claudeSessionsReadHint")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		ui.Text(c, a.text("claudeSessionsAuth")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		actionButton(c.Key(key), "refresh", a.text("claudeSessionsRead"), true).FocusBind(&a.managementFocusTarget, key).
			Disabled(!a.canReadClaudeLive()).OnClick(a.readClaudeLive)
		switch {
		case a.claudeLive.cancel != nil:
			ui.Text(c, a.text("claudeSessionsReading")).FontSize(t.Rem(.82)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		case a.claudeLive.failed:
			ui.Text(c, a.text("claudeSessionsReadFailed")).FontSize(t.Rem(.82)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
	})
	if a.claudeLive.report != nil {
		a.claudeSessionsView(c, claudeLiveObservation(*a.claudeLive.report))
	}
}
