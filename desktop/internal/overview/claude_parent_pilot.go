package overview

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

const (
	claudeParentRowKey          = "claude-parent-row"
	claudeParentOpenKey         = "claude-parent-open"
	claudeDirectChildSectionKey = "claude-direct-child-section"
	claudeDirectChildBackKey    = "claude-direct-child-back"
)

const claudeSavedDelegation activity.Operation = "delegation"

type claudeParentBinding struct {
	row               claudeSessionDisplayRow
	projectName       string
	unavailableReason string
	read              func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData
}

type claudeParentData struct {
	rows              []claudeParentRecord
	children          *claudeChildLinks
	childProofLimited bool
}

type claudeChildLinks struct {
	times []time.Time
	read  func(context.Context, int) claudeChildData
}

type claudeChildData struct {
	rows          []claudeParentRecord
	parentChanged bool
}

type claudeParentRecord struct {
	operation activity.Operation
	at        time.Time
	requestAt time.Time
	result    string
	continues bool
}

type claudeParentRead struct {
	mu                sync.Mutex
	cancel            context.CancelFunc
	done              chan struct{}
	pending           claudeParentData
	pendingRecent     []claudeParentRecord
	loading           bool
	rows              []claudeParentRecord
	scroll            ui.ScrollState
	operation         activity.Operation
	expandedGroups    map[int]bool
	children          *claudeChildLinks
	directLaunchCount int
	childProofLimited bool
	childSectionOpen  bool
	childLinksScroll  ui.ScrollState
	child             *claudeChildRead
}

type claudeChildRead struct {
	mu             sync.Mutex
	cancel         context.CancelFunc
	done           chan struct{}
	number         int
	delegatedAt    time.Time
	pending        claudeChildData
	loading        bool
	data           claudeChildData
	scroll         ui.ScrollState
	operation      activity.Operation
	expandedGroups map[int]bool
}

// ConfigureClaudeParentPresentation binds saved-activity actions to the management window.
func (a *App) ConfigureClaudeParentPresentation(presented func() bool) {
	a.claudeParentPresented = presented
}

func (a *App) claudeParentVisible() bool {
	return a.claudeParentPresented == nil || a.claudeParentPresented()
}

func (a *App) standaloneClaudeParent() bool {
	return a.claudeParentBinding != nil && a.Reader == nil
}

func (a *App) connectedClaudeParent() bool {
	return a.claudeParentBinding != nil && a.cliIntent
}

func (a *App) canPublishClaudeParent(run *claudeParentRead) bool {
	if a.claudeParentRead != run {
		return false
	}
	if a.closed || !a.claudeParentVisible() {
		a.DismissClaudeParent()
		return false
	}
	return true
}

func (a *App) canOpenClaudeParent(binding *claudeParentBinding) bool {
	return binding != nil && a.claudeParentBinding == binding && a.claudeParentWorker == nil && a.claudeChildWorker == nil && a.claudeParentRead == nil &&
		a.claudeParentRowOpen && binding.read != nil && a.Publish != nil && !a.closed && !a.mutationRunning() &&
		(a.standaloneClaudeParent() || a.connectedClaudeParent()) &&
		a.managementSection == managementTool && a.managementTool() == "claude"
}

func (a *App) openClaudeParent(binding *claudeParentBinding) {
	if !a.canOpenClaudeParent(binding) || !a.claudeParentVisible() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &claudeParentRead{loading: true, cancel: cancel, done: make(chan struct{})}
	a.claudeParentRead, a.claudeParentWorker = run, run
	a.managementFocusTarget = "claude-parent-close"
	publish := a.Publish
	read := binding.read
	allowChild := !a.claudeChildAttempted
	go func() {
		defer func() {
			close(run.done)
			publish(func() {
				if a.claudeParentWorker != run {
					return
				}
				a.claudeParentWorker = nil
				if !a.canPublishClaudeParent(run) {
					return
				}
				run.mu.Lock()
				defer run.mu.Unlock()
				if ctx.Err() != nil {
					return
				}
				run.rows, run.children, run.loading = run.pending.rows, run.pending.children, false
				if run.children != nil {
					run.directLaunchCount = len(run.children.times)
				}
				run.childProofLimited = run.pending.childProofLimited
				run.pending = claudeParentData{}
				run.pendingRecent = nil
				cancel()
			})
		}()
		if ctx.Err() != nil {
			return
		}
		data := read(ctx, allowChild, func(rows []claudeParentRecord) bool {
			run.mu.Lock()
			active := ctx.Err() == nil
			if active {
				run.pendingRecent = rows
			}
			run.mu.Unlock()
			if active {
				// Close drains the reader on the UI thread, so the reader must
				// continue even while Publish waits for that thread.
				go publish(func() {
					if !a.canPublishClaudeParent(run) {
						return
					}
					run.mu.Lock()
					defer run.mu.Unlock()
					if ctx.Err() == nil {
						run.rows, run.pendingRecent, run.loading = run.pendingRecent, nil, false
					}
				})
			}
			return active
		})
		run.mu.Lock()
		defer run.mu.Unlock()
		if ctx.Err() == nil {
			run.pending = data
		}
	}()
}

func (a *App) DismissClaudeParent() bool {
	run := a.claudeParentRead
	if run == nil {
		return false
	}
	a.dismissClaudeDirectChild(run)
	run.mu.Lock()
	run.cancel()
	run.pending, run.rows, run.children = claudeParentData{}, nil, nil
	run.pendingRecent = nil
	run.childProofLimited = false
	run.mu.Unlock()
	a.claudeParentRead = nil
	a.managementFocusTarget = claudeParentOpenKey
	if a.claudeParentWorker != nil || a.claudeChildWorker != nil {
		a.managementFocusTarget = claudeParentRowKey
	}
	return true
}

func (a *App) openClaudeDirectChild(parent *claudeParentRead, index int) {
	if a.closed || a.mutationRunning() || !a.claudeParentVisible() || a.claudeParentRead != parent || parent.child != nil || a.claudeChildAttempted ||
		a.Publish == nil || !parent.childSectionOpen || parent.children == nil || index < 0 || index >= len(parent.children.times) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &claudeChildRead{
		cancel: cancel, done: make(chan struct{}), loading: true,
		number: index + 1, delegatedAt: parent.children.times[index],
	}
	parent.child, a.claudeChildWorker, a.claudeChildAttempted = run, run, true
	read, publish := parent.children.read, a.Publish
	parent.children = nil
	a.managementFocusTarget = claudeDirectChildBackKey
	go func() {
		defer func() {
			close(run.done)
			publish(func() {
				if a.claudeChildWorker != run {
					return
				}
				a.claudeChildWorker = nil
				if !a.canPublishClaudeParent(parent) {
					return
				}
				run.mu.Lock()
				defer run.mu.Unlock()
				if ctx.Err() != nil || parent.child != run {
					return
				}
				run.data, run.pending, run.loading = run.pending, claudeChildData{}, false
				cancel()
			})
		}()
		data := read(ctx, index)
		run.mu.Lock()
		defer run.mu.Unlock()
		if ctx.Err() == nil {
			run.pending = data
		}
	}()
}

func (a *App) dismissClaudeDirectChild(parent *claudeParentRead) {
	run := parent.child
	if run == nil {
		return
	}
	run.mu.Lock()
	run.cancel()
	run.pending, run.data = claudeChildData{}, claudeChildData{}
	run.mu.Unlock()
	parent.child = nil
}

func (a *App) DisableClaudeParentSavedActivity() {
	a.DismissClaudeParent()
	if a.claudeParentBinding != nil && a.claudeParentBinding.read != nil {
		a.claudeParentBinding.read = nil
		a.claudeParentBinding.unavailableReason = "claudeParentUnavailable"
		if a.managementFocusTarget == claudeParentOpenKey {
			a.managementFocusTarget = claudeParentRowKey
		}
	}
}

func (a *App) claudeParentControl(c *ui.Context) {
	t := c.Theme()
	binding := a.claudeParentBinding
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		title := a.text("claudeParentSelect")
		ui.ButtonBase(c.Key(claudeParentRowKey)).Role(ui.RoleDisclosure).Label(title).Description(binding.projectName).Expanded(a.claudeParentRowOpen).
			FillWidth().Justify(ui.Start).Padding(t.Space(1)).Radius(t.Radius).
			FocusBind(&a.managementFocusTarget, claudeParentRowKey).HandleInput(ignoreRepeatedActivation).OnClick(func() {
			a.claudeParentRowOpen = !a.claudeParentRowOpen
		}).Children(func() {
			angle := float32(180)
			if a.claudeParentRowOpen {
				angle = -90
			}
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
			ui.Text(c, title).Bold().Margin(0, t.Space(1))
		})
		a.claudeParentObservationView(c, binding)
		if !a.claudeParentRowOpen {
			return
		}
		ui.Divider(c)
		if binding.read == nil {
			ui.Text(c, a.text(binding.unavailableReason)).Role(ui.RoleStatus)
			return
		}
		ui.Row(c).Children(func() {
			actionButton(c.Key(claudeParentOpenKey), "activity", a.text("claudeTimeline"), true).
				FocusBind(&a.managementFocusTarget, claudeParentOpenKey).Disabled(!a.canOpenClaudeParent(binding)).
				HandleInput(ignoreRepeatedActivation).
				OnClick(func() { a.openClaudeParent(binding) })
		})
		ui.Text(c, a.text("claudeSessionsAuth")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
	})
}

func claudeParentProjectName(c *ui.Context, project string) {
	if project == "" {
		return
	}
	t := c.Theme()
	color := t.TextMuted
	if c.Preferences().HighContrast {
		color = t.Text
	}
	ui.Text(c, project).MaxWidthPercent(100).FontSize(t.Rem(.85)).TextColor(color)
}

func (a *App) claudeParentObservationView(c *ui.Context, binding *claudeParentBinding) {
	observation := binding.row
	remaining := sessionFreshnessRemaining(observation.observedAt, a.Now())
	stale := observation.stale || remaining == 0
	if !stale && !c.WindowHidden() {
		c.After(remaining)
	}
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		claudeParentProjectName(c, binding.projectName)
		status := a.claudeSessionStatusView(c, observation.Status)
		if c.Preferences().HighContrast {
			status.TextColor(t.Text)
		}
		a.claudeObservationProvenance(c, a.text(observation.source), observation.observedAt, stale)
	})
}

func (a *App) claudeParentSavedView(c *ui.Context, run *claudeParentRead) {
	back := func() { a.DismissClaudeParent() }
	routeKey := "claude-parent-saved-activity"
	backKey, backLabel, title := "claude-parent-close", a.text("claudeParentBack"), a.text("claudeParentSaved")
	loading, rows, scroll := run.loading, run.rows, &run.scroll
	operation := &run.operation
	expanded := &run.expandedGroups
	child := run.child
	if child != nil {
		routeKey = "claude-child-saved-activity"
		back = func() {
			a.dismissClaudeDirectChild(run)
			a.managementFocusTarget = claudeDirectChildSectionKey
		}
		backKey, backLabel = claudeDirectChildBackKey, a.text("claudeDirectChildBack")
		title = fmt.Sprintf(a.text("claudeDirectChildSaved"), child.number)
		loading, rows, scroll = child.loading, child.data.rows, &child.scroll
		operation = &child.operation
		expanded = &child.expandedGroups
	}
	t := c.Theme()
	ui.Column(c.Key(routeKey)).Fill().Padding(t.Space(2), t.Space(3)).Gap(t.Space(2)).Children(func() {
		binding := a.claudeParentBinding
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			actionButton(c.Key(backKey), "back", backLabel, false).
				FocusBind(&a.managementFocusTarget, backKey).HandleInput(ignoreRepeatedActivation).OnClick(back)
			providerMark(c, "claude", 16)
			ui.Text(c, title).Grow(1).MinWidth(0).Bold().Role(ui.RoleHeading).Level(2)
		})
		if child == nil {
			a.claudeParentObservationView(c, binding)
		} else {
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(1.5)).Children(func() {
				claudeParentProjectName(c, binding.projectName)
				summary, description := a.claudeDirectLaunchSummary(child.delegatedAt)
				ui.Text(c, summary).
					FontSize(t.Rem(.85)).TextColor(t.TextMuted).Label(description).Tooltip(description)
			})
		}
		ui.Divider(c)
		c.OnShortcut(0, ui.KeyEscape, func() {
			if !c.ShortcutRepeated() {
				back()
			}
		})
		if child == nil {
			if run.directLaunchCount > 0 {
				a.claudeDirectChildSection(c, run)
			} else if run.childProofLimited {
				reason := a.text("claudeChildProofLimitDetail")
				ui.Text(c, a.text("claudeChildProofLimit")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).
					Role(ui.RoleStatus).Description(reason).Tooltip(reason)
			}
		}
		switch {
		case loading:
			ui.Text(c, a.text("claudeParentReading")).Role(ui.RoleStatus)
		case child != nil && child.data.parentChanged:
			ui.Text(c, a.text("claudeChildParentChanged")).Role(ui.RoleStatus)
		case rows == nil:
			ui.Text(c, a.text("claudeParentUnavailable")).Role(ui.RoleStatus)
		case len(rows) == 0:
			ui.Text(c, a.text("claudeParentNoOperations")).Role(ui.RoleStatus)
		default:
			ui.Text(c, a.text("claudeParentCoverage")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			a.claudeSavedOperationFilters(c, rows, operation, scroll)
			ui.Scroll(c.Key("claude-saved-records")).TrackScroll(scroll).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).Children(func() {
					shown := false
					for i := 0; i < len(rows); {
						end := i + 1
						for end < len(rows) && rows[end].continues {
							end++
						}
						if *operation != "" && *operation != rows[i].operation {
							i = end
							continue
						}
						if shown {
							ui.Divider(c)
						}
						shown = true
						if end == i+1 {
							a.claudeSavedRecordView(c, rows[i], binding.row.observedAt)
						} else {
							a.claudeSavedGroupView(c, rows[i:end], binding.row.observedAt, i, expanded)
						}
						i = end
					}
				})
			})
		}
	})
}

func (a *App) claudeSavedOperationFilters(c *ui.Context, rows []claudeParentRecord, selected *activity.Operation, scroll *ui.ScrollState) {
	counts := make(map[activity.Operation]int)
	for _, row := range rows {
		counts[row.operation]++
	}
	if len(counts) < 2 {
		return
	}
	counts[""] = len(rows)
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Role(ui.RoleGroup).Label(a.text("claudeSavedOperationFilters")).Children(func() {
		for _, operation := range []activity.Operation{"", activity.Read, activity.Search, activity.Edit, activity.Command, claudeSavedDelegation} {
			count := counts[operation]
			if count == 0 {
				continue
			}
			label := a.text("claudeSavedOperationAll")
			if operation != "" {
				label = a.text("claudeParentOp:" + string(operation))
			}
			key := "claude-operation-filter:" + string(operation)
			button := ui.Button(c.Key(key), fmt.Sprintf("%s %d", label, count)).FontSize(t.Rem(.8)).
				Padding(t.Space(.7), t.Space(1.5)).Role(ui.RoleToggleButton).Checked(*selected == operation).
				FocusBind(&a.managementFocusTarget, key).OnClick(func() {
				*selected = operation
				*scroll = ui.ScrollState{}
			})
			if *selected == operation {
				button.Bold().Background(t.SurfaceHover).TextColor(t.Text)
			}
		}
	})
}

func (a *App) claudeSavedRecordView(c *ui.Context, record claudeParentRecord, observedAt time.Time) {
	t := c.Theme()
	operation, result := a.text("claudeParentOp:"+string(record.operation)), a.text(record.result)
	recorded := a.text("claudeParentRecorded")
	exact := recorded + " " + record.at.Local().Format(localDateTimePrecise)
	row := ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Role(ui.RoleGroup).
		Label(operation + ", " + exact + ", " + result)
	var request string
	if !record.requestAt.IsZero() {
		request = a.text("claudeParentDelegationRequest")
		requestDetail := request + " " + record.requestAt.Local().Format(localDateTimePrecise)
		row.Description(requestDetail)
		exact += "\n" + requestDetail
	}
	row.Tooltip(exact).Children(func() {
		ui.Text(c, recorded+" "+claudeSavedClock(record.at, observedAt)).FontSize(t.Rem(.85)).TextColor(t.TextMuted).AccessHidden(true)
		ui.Text(c, operation).Bold().Grow(1).AccessHidden(true)
		label := ui.Text(c, result).FontSize(t.Rem(.85)).AccessHidden(true)
		if record.result == "claudeParentError" && !c.Preferences().HighContrast {
			label.TextColor(t.Warning)
		}
		if request != "" {
			ui.Text(c, request+" "+claudeSavedClock(record.requestAt, observedAt)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).AccessHidden(true)
		}
	})
}

// claudeSavedSpan is the clock of a group of records: one clock when they share
// a minute, else the range.
func (a *App) claudeSavedSpan(first, last, observed time.Time) string {
	span := claudeSavedClock(first, observed)
	if end := claudeSavedClock(last, observed); end != span {
		span += a.text("rangeSeparator") + end
	}
	return span
}

func claudeSavedClock(at, observed time.Time) string {
	at, observed = at.Local(), observed.Local()
	if at.Year() != observed.Year() {
		return at.Format(localDateTimeMinutes)
	}
	if at.YearDay() != observed.YearDay() {
		return at.Format(localShortDateTime)
	}
	return at.Format("15:04")
}

func (a *App) claudeSavedGroupView(c *ui.Context, rows []claudeParentRecord, observedAt time.Time, index int, expanded *map[int]bool) {
	t := c.Theme()
	title := fmt.Sprintf(a.text("claudeParentGroup:"+string(rows[0].operation)), len(rows))
	first, last := rows[0].at, rows[len(rows)-1].at
	span := a.claudeSavedSpan(first, last, observedAt)
	exact := a.text("claudeParentRecorded") + " " + first.Local().Format(localDateTimePrecise)
	if !first.Equal(last) {
		exact += a.text("rangeSeparator") + last.Local().Format(localDateTimePrecise)
	}
	key := c.Key("claude-saved-group-" + strconv.Itoa(index))
	open := (*expanded)[index]
	ui.ButtonBase(key).Role(ui.RoleDisclosure).Label(title + a.separator() + span).Expanded(open).
		Description(a.text("claudeParentResponse") + a.separator() + exact).Tooltip(exact).FillWidth().Padding(t.Space(1)).
		Radius(t.Radius).Background(t.SurfaceHover).Justify(ui.Start).OnClick(func() {
		if *expanded == nil {
			*expanded = make(map[int]bool)
		}
		(*expanded)[index] = !(*expanded)[index]
	}).Children(func() {
		angle := float32(180)
		if open {
			angle = -90
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
			ui.Text(c, title).Bold().Grow(1).AccessHidden(true)
			ui.Text(c, span).FontSize(t.Rem(.85)).TextColor(t.TextMuted).AccessHidden(true)
		})
	})
	if open {
		for _, record := range rows {
			a.claudeSavedRecordView(c, record, observedAt)
		}
	}
}

func (a *App) claudeDirectLaunchSummary(at time.Time) (visible, exact string) {
	launch := a.text("claudeParentDelegationLaunch") + a.separator()
	visible = launch + shortTime(at)
	return visible, visible + a.separator() + at.Local().Format(localDateTimePrecise) + a.separator() + a.text("claudeDirectLaunchSource")
}

func (a *App) claudeDirectChildSection(c *ui.Context, run *claudeParentRead) {
	t := c.Theme()
	label := a.text("claudeDirectChildSection")
	count := fmt.Sprintf(a.text("claudeDirectLaunchCount"), run.directLaunchCount)
	ui.ButtonBase(c.Key(claudeDirectChildSectionKey)).Role(ui.RoleDisclosure).
		Label(label).Description(count).Expanded(run.childSectionOpen).
		Justify(ui.Start).Padding(t.Space(1)).Radius(t.Radius).Background(t.SurfaceHover).
		FocusBind(&a.managementFocusTarget, claudeDirectChildSectionKey).
		HandleInput(ignoreRepeatedActivation).
		OnClick(func() { run.childSectionOpen = !run.childSectionOpen }).
		Children(func() {
			angle := float32(180)
			if run.childSectionOpen {
				angle = -90
			}
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
				ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
				ui.Text(c, label).Bold().AccessHidden(true)
				ui.Text(c, strconv.Itoa(run.directLaunchCount)).TextColor(t.TextMuted).AccessHidden(true)
			})
		})
	if !run.childSectionOpen {
		return
	}
	if run.children == nil {
		ui.Text(c, a.text("claudeDirectChildUsed")).Role(ui.RoleStatus)
		return
	}
	ui.Text(c, a.text("claudeDirectChildLimit")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	ui.Scroll(c.Key("claude-direct-child-links")).Label(a.text("claudeDirectChildChoices")).
		MaxHeight(t.Rem(10)).FillWidth().TrackScroll(&run.childLinksScroll).Children(func() {
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			for i, at := range run.children.times {
				number := i + 1
				label := fmt.Sprintf(a.text("claudeDirectChildOpen"), number)
				summary, exact := a.claudeDirectLaunchSummary(at)
				button := ui.ButtonBase(c.Key("claude-direct-child-" + strconv.Itoa(number))).Label(label).Description(exact).
					FillWidth().Justify(ui.Start).Padding(t.Space(1.5)).Radius(t.Radius).Tooltip(exact).
					HandleInput(ignoreRepeatedActivation).
					OnClick(func() { a.openClaudeDirectChild(run, i) })
				if button.Hovered() {
					button.Background(t.SurfaceHover)
				}
				button.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
						ui.Row(c).Grow(1).MinWidth(0).Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
							ui.Text(c, fmt.Sprintf(a.text("claudeDirectChildName"), number)).Bold().AccessHidden(true)
							ui.Text(c, summary).
								FontSize(t.Rem(.8)).TextColor(t.TextMuted).AccessHidden(true)
						})
						ui.Icon(c, actionIcons["back"]).Size(14, 14).Shrink(0).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
					})
				})
			}
		})
	})
}
