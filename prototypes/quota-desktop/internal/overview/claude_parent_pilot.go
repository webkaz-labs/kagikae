package overview

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const claudeParentOpenKey = "claude-parent-open"

type claudeParentBinding struct {
	row  claudeSessionDisplayRow
	read func() []claudeParentRecord
}

type claudeParentRecord struct {
	operation activity.Operation
	at        time.Time
	result    string
}

type claudeParentRead struct {
	mu        sync.Mutex
	cancelled bool
	pending   []claudeParentRecord
	loading   bool
	rows      []claudeParentRecord
	scroll    ui.ScrollState
}

func (a *App) canOpenClaudeParent(binding *claudeParentBinding) bool {
	return binding != nil && a.claudeParentBinding == binding && a.claudeParentWorker == nil && a.claudeParentRead == nil &&
		a.claudeParentRowOpen && binding.read != nil && a.Publish != nil && !a.closed && !a.switchApplying &&
		a.managementSection == managementTool && a.managementTool() == "claude"
}

func (a *App) openClaudeParent(binding *claudeParentBinding) {
	if !a.canOpenClaudeParent(binding) {
		return
	}
	run := &claudeParentRead{loading: true}
	a.claudeParentRead, a.claudeParentWorker = run, run
	a.managementFocusTarget = "claude-parent-close"
	publish := a.Publish
	read := binding.read
	go func() {
		defer publish(func() {
			if a.claudeParentWorker != run {
				return
			}
			a.claudeParentWorker = nil
			run.mu.Lock()
			defer run.mu.Unlock()
			if run.cancelled || a.claudeParentRead != run {
				return
			}
			run.rows, run.pending, run.loading = run.pending, nil, false
		})
		run.mu.Lock()
		cancelled := run.cancelled
		run.mu.Unlock()
		if cancelled {
			return
		}
		rows := read()
		run.mu.Lock()
		defer run.mu.Unlock()
		if !run.cancelled {
			run.pending = rows
		}
	}()
}

func (a *App) DismissClaudeParent() bool {
	run := a.claudeParentRead
	if run == nil {
		return false
	}
	run.mu.Lock()
	run.cancelled, run.pending, run.rows = true, nil, nil
	run.mu.Unlock()
	a.claudeParentRead = nil
	a.managementFocusTarget = claudeParentOpenKey
	return true
}

func (a *App) DisableClaudeParentSavedActivity() {
	a.DismissClaudeParent()
	if a.claudeParentBinding != nil {
		a.claudeParentBinding.read = nil
	}
}

func (a *App) claudeParentControl(c *ui.Context) {
	binding := a.claudeParentBinding
	const rowKey = "claude-parent-row"
	a.sessionDisclosure(c, rowKey, a.text("claudeParentSelect"), &a.claudeParentRowOpen)
	if !a.claudeParentRowOpen {
		return
	}
	if binding.read == nil {
		ui.Text(c, a.text("claudeParentUnavailable")).Role(ui.RoleStatus)
		return
	}
	actionButton(c.Key(claudeParentOpenKey), "activity", a.text("claudeTimeline"), true).
		FocusBind(&a.managementFocusTarget, claudeParentOpenKey).Disabled(!a.canOpenClaudeParent(binding)).
		OnClick(func() { a.openClaudeParent(binding) })
}

func (a *App) claudeParentSavedView(c *ui.Context, run *claudeParentRead) {
	t := c.Theme()
	ui.Column(c).Fill().Padding(t.Space(2), t.Space(3)).Gap(t.Space(2)).Children(func() {
		observation := a.claudeParentBinding.row
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.text("claudeParentSaved")).Bold().Role(ui.RoleHeading).Level(2).Grow(1)
			a.claudeSessionStatusView(c, observation.Status)
			actionButton(c.Key("claude-parent-close"), "back", a.text("claudeParentBack"), true).
				FocusBind(&a.managementFocusTarget, "claude-parent-close").OnClick(func() { a.DismissClaudeParent() })
		})
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			a.claudeObservationProvenance(c, a.text(observation.source), observation.observedAt, observation.stale)
		})
		c.OnShortcut(0, ui.KeyEscape, func() { a.DismissClaudeParent() })
		switch {
		case run.loading:
			ui.Text(c, a.text("claudeParentReading")).Role(ui.RoleStatus)
		case len(run.rows) == 0:
			ui.Text(c, a.text("claudeParentUnavailable")).Role(ui.RoleStatus)
		default:
			ui.Text(c, a.text("claudeParentCoverage")).TextColor(t.TextMuted).Role(ui.RoleStatus)
			ui.Scroll(c.Key("claude-parent-records")).TrackScroll(&run.scroll).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
					for _, record := range run.rows {
						ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
							ui.Text(c, a.text("claudeParentOp:"+string(record.operation))).Bold()
							ui.Text(c, record.at.Format(time.RFC3339Nano))
							ui.Text(c, a.text(record.result))
						})
					}
				})
			})
		}
	})
}
