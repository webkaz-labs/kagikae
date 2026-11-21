package overview

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const (
	claudeParentRowKey  = "claude-parent-row"
	claudeParentOpenKey = "claude-parent-open"
)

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
	if a.claudeParentWorker != nil {
		a.managementFocusTarget = claudeParentRowKey
	}
	return true
}

func (a *App) DisableClaudeParentSavedActivity() {
	a.DismissClaudeParent()
	if a.claudeParentBinding != nil {
		a.claudeParentBinding.read = nil
	}
}

func (a *App) claudeParentControl(c *ui.Context) {
	t := c.Theme()
	binding := a.claudeParentBinding
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		title := a.text("claudeParentSelect")
		ui.ButtonBase(c.Key(claudeParentRowKey)).Role(ui.RoleDisclosure).Label(title).Expanded(a.claudeParentRowOpen).
			FillWidth().Justify(ui.Start).Padding(t.Space(1)).Radius(t.Radius).
			FocusBind(&a.managementFocusTarget, claudeParentRowKey).OnClick(func() {
			a.claudeParentRowOpen = !a.claudeParentRowOpen
		}).Children(func() {
			angle := float32(180)
			if a.claudeParentRowOpen {
				angle = -90
			}
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
			ui.Text(c, title).Bold().Margin(0, t.Space(1))
		})
		a.claudeParentObservationView(c, binding.row)
		if !a.claudeParentRowOpen {
			return
		}
		ui.Divider(c)
		if binding.read == nil {
			ui.Text(c, a.text("claudeParentUnavailable")).Role(ui.RoleStatus)
			return
		}
		ui.Row(c).Children(func() {
			actionButton(c.Key(claudeParentOpenKey), "activity", a.text("claudeTimeline"), true).
				FocusBind(&a.managementFocusTarget, claudeParentOpenKey).Disabled(!a.canOpenClaudeParent(binding)).
				OnClick(func() { a.openClaudeParent(binding) })
		})
		ui.Text(c, a.text("claudeSessionsAuth")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
	})
}

func (a *App) claudeParentObservationView(c *ui.Context, observation claudeSessionDisplayRow) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		status := a.claudeSessionStatusView(c, observation.Status)
		if c.Preferences().HighContrast {
			status.TextColor(t.Text)
		}
		a.claudeObservationProvenance(c, a.text(observation.source), observation.observedAt, observation.stale)
	})
}

func (a *App) claudeParentSavedView(c *ui.Context, run *claudeParentRead) {
	t := c.Theme()
	ui.Column(c).Fill().Padding(t.Space(2), t.Space(3)).Gap(t.Space(2)).Children(func() {
		observation := a.claudeParentBinding.row
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			actionButton(c.Key("claude-parent-close"), "back", a.text("claudeParentBack"), false).
				FocusBind(&a.managementFocusTarget, "claude-parent-close").OnClick(func() { a.DismissClaudeParent() })
			ui.Text(c, a.text("claudeParentSelect")).Bold().Role(ui.RoleHeading).Level(2)
		})
		a.claudeParentObservationView(c, observation)
		ui.Divider(c)
		ui.Text(c, a.text("claudeParentSaved")).Bold().Role(ui.RoleHeading).Level(3)
		c.OnShortcut(0, ui.KeyEscape, func() { a.DismissClaudeParent() })
		switch {
		case run.loading:
			ui.Text(c, a.text("claudeParentReading")).Role(ui.RoleStatus)
		case len(run.rows) == 0:
			ui.Text(c, a.text("claudeParentUnavailable")).Role(ui.RoleStatus)
		default:
			ui.Text(c, a.text("claudeParentCoverage")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			ui.Scroll(c.Key("claude-parent-records")).TrackScroll(&run.scroll).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).Children(func() {
					for i, record := range run.rows {
						if i > 0 {
							ui.Divider(c)
						}
						operation, result := a.text("claudeParentOp:"+string(record.operation)), a.text(record.result)
						at := record.at.Local()
						clock := "15:04:05"
						observed := observation.observedAt.Local()
						if at.Year() != observed.Year() {
							clock = "2006-01-02 " + clock
						} else if at.YearDay() != observed.YearDay() {
							clock = "01/02 " + clock
						}
						recorded := a.text("claudeParentRecorded")
						exact := recorded + " " + record.at.Format(time.RFC3339Nano)
						ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Role(ui.RoleGroup).
							Label(operation + ", " + exact + ", " + result).Tooltip(exact).Children(func() {
							ui.Text(c, recorded+" "+at.Format(clock)).FontSize(t.Rem(.85)).TextColor(t.TextMuted).AccessHidden(true)
							ui.Text(c, operation).Bold().Grow(1).AccessHidden(true)
							label := ui.Text(c, result).FontSize(t.Rem(.85)).AccessHidden(true)
							if record.result == "claudeParentError" && !c.Preferences().HighContrast {
								label.TextColor(t.Warning)
							}
						})
					}
				})
			})
		}
	})
}
