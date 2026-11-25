package overview

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

const currentUnsafeBinding = "unsafe_binding"

type currentActivity struct {
	read                    func(context.Context) currentactivity.Result
	canRefresh              func() bool
	close                   func()
	cancel                  context.CancelFunc
	done                    chan struct{}
	generation              uint64
	started, loading        bool
	attempted               time.Time
	now                     func() time.Time
	reason                  string
	workingDirectory        string
	recordFilter            string
	contextOpen             bool
	mailboxMu               sync.Mutex
	mailbox                 *activity.Projection
	mailboxReason           string
	mailboxWorkingDirectory string
	topicInput              topic.Input
	mailboxTopicInput       topic.Input
	lunaOperations          []topic.Operation
	mailboxLunaOperations   []topic.Operation
}

// NewCurrentActivityPreview starts empty and performs no source or fixture IO.
func NewCurrentActivityPreview(japanese bool) *ActivityPreview {
	return &ActivityPreview{Japanese: japanese, current: &currentActivity{now: time.Now}, expanded: make(map[activity.SessionRef]bool), focusTarget: "activity-refresh"}
}

// AcceptsCurrentWorkName limits descriptor acquisition to the dedicated and verified Herdr views.
func (a *ActivityPreview) AcceptsCurrentWorkName() bool {
	return a.current != nil && !a.backToList && !a.noWorkName
}

// StartCurrent is called only after the native window exists and its publisher is ready.
func (a *ActivityPreview) StartCurrent(read func(context.Context) currentactivity.Result, closeSource func()) {
	if a.current == nil || a.current.started || a.closed {
		return
	}
	a.current.started, a.current.read, a.current.close = true, read, closeSource
	a.refreshCurrent(true)
}

func (a *ActivityPreview) ActivateCurrent() bool { return a.FollowCurrent() }
func (a *ActivityPreview) RefreshCurrent()       { a.refreshCurrent(true) }

// FollowCurrent refreshes from the focused window without interrupting a work name.
func (a *ActivityPreview) FollowCurrent() bool {
	return !a.topicLoading && !a.hasCurrentTopic() && a.refreshCurrent(false)
}

func (a *ActivityPreview) currentRefreshDisabled() bool {
	return a.closed || a.current.loading || a.current.reason == currentUnsafeBinding ||
		a.returnToSession != nil && len(a.projections) != 0 && a.projections[0].Availability == activity.Unavailable
}

func (a *ActivityPreview) refreshCurrent(force bool) bool {
	state := a.current
	if state == nil || a.currentRefreshDisabled() || !state.started || state.read == nil || a.Publish == nil || state.canRefresh != nil && !state.canRefresh() {
		return false
	}
	now := state.now()
	if !force && !state.attempted.IsZero() && now.Sub(state.attempted) < time.Second {
		return false
	}
	if a.focusTarget == activityTopicKey || a.focusTarget == activityTopicCancelKey {
		a.focusTarget = currentContextHelpKey
	}
	a.invalidateTopic()
	state.topicInput = topic.Input{}
	state.lunaOperations = nil
	state.attempted, state.loading, state.reason = now, true, ""
	state.generation++
	generation := state.generation
	ctx, cancel := context.WithCancel(context.Background())
	state.cancel = cancel
	done := make(chan struct{})
	state.done = done
	read, publish, topicEnabled := state.read, a.Publish, a.topicRequest != nil
	lunaEnabled := a.lunaTopicRequest != nil && a.allowsCurrentLunaTopic()
	go func() {
		result := read(ctx)
		projection, reason := currentActivityProjection(result)
		workingDirectory := ""
		if projection.Availability != activity.Unavailable && absolutePath(result.WorkingDirectory) {
			workingDirectory = result.WorkingDirectory
		}
		state.mailboxMu.Lock()
		if ctx.Err() == nil {
			state.mailbox = new(activity.Projection)
			*state.mailbox = projection
			state.mailboxReason = reason
			state.mailboxWorkingDirectory = workingDirectory
			if topicEnabled && projection.Availability != activity.Unavailable {
				state.mailboxTopicInput = result.TopicInput
			}
			if lunaEnabled && projection.Availability != activity.Unavailable {
				state.mailboxLunaOperations = result.LunaOperations
			}
		}
		state.mailboxMu.Unlock()
		result, projection = currentactivity.Result{}, activity.Projection{}
		workingDirectory = ""
		// Close drains owned IO without depending on a main-thread callback.
		close(done)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != state.generation || state.canRefresh != nil && !state.canRefresh() {
				return
			}
			state.mailboxMu.Lock()
			projection, reason := state.mailbox, state.mailboxReason
			workingDirectory := state.mailboxWorkingDirectory
			topicInput := state.mailboxTopicInput
			lunaOperations := state.mailboxLunaOperations
			state.mailboxTopicInput = topic.Input{}
			state.mailboxLunaOperations = nil
			state.mailbox, state.mailboxReason = nil, ""
			state.mailboxWorkingDirectory = ""
			state.mailboxMu.Unlock()
			state.loading, state.cancel, state.reason = false, nil, reason
			cancel()
			if projection != nil {
				a.projections = []activity.Projection{*projection}
				a.selectedSession = projection.Session.Ref
				state.workingDirectory, state.topicInput = workingDirectory, topicInput
				if a.lunaTopicRequest != nil && a.allowsCurrentLunaTopic() {
					state.lunaOperations = lunaOperations
				}
				if projection.Availability == activity.Unavailable {
					state.recordFilter = ""
					state.contextOpen = false
					a.selected = nil
					a.listScroll, a.detailScroll = ui.ScrollState{}, ui.ScrollState{}
					if reason == currentUnsafeBinding {
						clear(a.expanded)
					}
					switch {
					case a.returnToSession != nil:
						a.focusTarget = "activity-session"
					case reason != currentUnsafeBinding:
						a.focusTarget = "activity-refresh"
					case a.ReturnOverview != nil:
						a.focusTarget = "activity-overview"
					default:
						a.focusTarget = currentContextHelpKey
					}
				} else if a.selected != nil {
					if _, row, ok := a.currentRow(a.selected.CurrentKey); !ok {
						a.selected = nil
						state.contextOpen = false
						a.detailScroll = ui.ScrollState{}
						a.focusTarget = "activity-refresh"
					} else if !currentRecordVisible(row, state.recordFilter) {
						state.recordFilter = ""
					}
				}
				a.reconcileCurrentFilter(*projection)
			}
		})
	}()
	return true
}

func (a *ActivityPreview) reconcileCurrentFilter(p activity.Projection) {
	filter := a.current.recordFilter
	category, chipFocused := strings.CutPrefix(a.focusTarget, currentFilterPrefix)
	if chipFocused {
		filter = category
	}
	if filter == "" {
		return
	}
	if _, row, ok := a.currentRow(a.focusTarget); ok && !currentRecordVisible(row, filter) {
		a.current.recordFilter = ""
		return
	}
	fallback := "activity-refresh"
	for _, row := range p.Rows {
		category := currentDigestCategory(row)
		if category == filter {
			return
		}
		if category != "" {
			fallback = "activity-expand:" + activitySessionKey(p.Session.Ref)
		}
	}
	a.current.recordFilter = ""
	if chipFocused || a.focusTarget == "record-filter-all" {
		a.focusTarget = fallback
	}
}

func (a *ActivityPreview) collapseCurrentRecords(ref activity.SessionRef) {
	a.collapseActivityActions(ref)
	if filter := a.current.recordFilter; filter != "" {
		a.current.recordFilter = ""
		a.focusTarget = currentFilterPrefix + filter
	}
}

func (a *ActivityPreview) closeCurrent() {
	state := a.current
	if state == nil {
		return
	}
	state.generation++
	if state.cancel != nil {
		state.cancel()
		state.cancel = nil
	}
	if state.done != nil {
		<-state.done
		state.done = nil
	}
	if state.close != nil {
		state.close()
		state.close = nil
	}
	state.mailboxMu.Lock()
	state.mailbox, state.mailboxReason = nil, ""
	state.mailboxWorkingDirectory = ""
	state.mailboxTopicInput = topic.Input{}
	state.mailboxLunaOperations = nil
	state.mailboxMu.Unlock()
	state.topicInput = topic.Input{}
	state.lunaOperations = nil
	state.loading, state.read, state.reason = false, nil, ""
	state.canRefresh = nil
	state.workingDirectory = ""
	state.recordFilter = ""
	state.contextOpen = false
	a.projections, a.selected, a.expanded = nil, nil, nil
	a.selectedSession, a.topicSession = activity.SessionRef{}, activity.SessionRef{}
	a.returnFocus, a.focusTarget = "", ""
	a.listScroll, a.detailScroll = ui.ScrollState{}, ui.ScrollState{}
}

// currentActivityProjection is the presentation allowlist, including private UI keys.
func currentActivityProjection(result currentactivity.Result) (activity.Projection, string) {
	batch := activity.Batch{Session: activity.Session{Ref: activity.SessionRef{Source: "current", Kind: "thread", ID: "current"}, Tool: "codex", Name: "current session"}, Availability: activity.Unavailable, ObservedAt: result.Batch.ObservedAt}
	if batch.ObservedAt.IsZero() {
		batch.ObservedAt = time.Now()
	}
	reason := "source_unavailable"
	switch result.Reason {
	case "context_unavailable", "platform_unavailable":
		reason = result.Reason
	case "binding_changed", "source_changed", "rotated", "shrunk", currentUnsafeBinding, "ambiguous", "unsafe_source", "ambiguous_session", "session_identity_mismatch":
		reason = currentUnsafeBinding
	}
	if result.Batch.Availability == activity.Partial || result.Batch.Availability == activity.Available {
		batch.Availability = activity.Partial
		seen := map[string]bool{}
		for _, event := range result.Batch.Events {
			projected := activity.Event{ID: event.ID, Kind: event.Kind, Label: event.Label, ObservedAt: event.ObservedAt, OccurredAt: event.OccurredAt}
			switch event.Kind {
			case activity.Gap:
				projected.Label = "partial_coverage"
			case activity.Action:
				if event.Operation != activity.Command || event.Phase != activity.Finished || event.Label != "" ||
					event.Result == nil || event.Result.ExitCode == nil || *event.Result.ExitCode < 0 || *event.Result.ExitCode > math.MaxInt32 {
					return activity.Projection{Session: batch.Session, Availability: activity.Unavailable, ObservedAt: batch.ObservedAt}, "invalid_projection"
				}
				projected.Operation, projected.Phase = activity.Command, activity.Finished
				projected.Result = &activity.Result{ExitCode: event.Result.ExitCode}
			case activity.AgentLifecycle:
				if !activity.ValidAgentLifecycle(event.Label) {
					return activity.Projection{Session: batch.Session, Availability: activity.Unavailable, ObservedAt: batch.ObservedAt}, "invalid_projection"
				}
			case activity.ToolRequest, activity.ToolResponse:
				if !currentToolCategory(event.Label) {
					return activity.Projection{Session: batch.Session, Availability: activity.Unavailable, ObservedAt: batch.ObservedAt}, "invalid_projection"
				}
			default:
				return activity.Projection{Session: batch.Session, Availability: activity.Unavailable, ObservedAt: batch.ObservedAt}, "invalid_projection"
			}
			if len(batch.Events) >= activity.MaxEvents || (len(batch.Events) >= activity.MaxEvents-1 && event.Kind != activity.Gap) {
				break
			}
			prefix := "record-"
			if event.Kind == activity.Gap {
				prefix = "coverage-"
			}
			suffix := strings.TrimPrefix(event.ID, prefix)
			offset, err := strconv.ParseUint(suffix, 16, 63)
			if err != nil || event.ID != prefix+strconv.FormatUint(offset, 16) || seen[event.ID] {
				return activity.Projection{Session: batch.Session, Availability: activity.Unavailable, ObservedAt: batch.ObservedAt}, "invalid_projection"
			}
			seen[event.ID] = true
			batch.Events = append(batch.Events, projected)
		}
		// The coverage marker counts toward the same 500-record memory limit.
		if len(batch.Events) == 0 || batch.Events[len(batch.Events)-1].Kind != activity.Gap {
			batch.Events = append(batch.Events, activity.Event{ID: "coverage", Kind: activity.Gap, Label: "partial_coverage", ObservedAt: batch.ObservedAt})
		}
		reason = "incomplete_coverage"
	}
	projection, err := activity.Project(batch.Session.Ref, batch)
	if err != nil {
		return activity.Projection{Session: batch.Session, Availability: activity.Unavailable, ObservedAt: batch.ObservedAt}, "invalid_projection"
	}
	return projection, reason
}

func currentToolCategory(category string) bool {
	switch category {
	case "read", "search", "edit", "command", "coordination", "code_unclassified", "other":
		return true
	}
	return false
}

func (a *ActivityPreview) currentStatus() string {
	if !a.current.started {
		return a.text("Waiting for the current caller context", "現在の呼出元の確認待ち")
	}
	if a.current.loading {
		if len(a.projections) > 0 && a.projections[0].Availability != activity.Unavailable {
			return a.text("Previous records · refreshing…", "前回の記録・再取得中…")
		}
		return a.text("Reading saved records…", "保存された記録を取得中…")
	}
	if len(a.projections) == 0 {
		return a.text("Saved records unavailable", "保存された記録を取得できません")
	}
	if a.projections[0].Availability != activity.Unavailable {
		return a.text("Partial saved activity", "保存された作業記録の一部")
	}
	if a.fromDesktopLink {
		return a.text("Saved records could not be verified for this link. Return to sessions to try again.", "このリンクの保存記録を確認できません。セッション一覧に戻ってもう一度お試しください。")
	}
	switch a.current.reason {
	case "context_unavailable":
		return a.text("Current caller identity or store is unavailable. Restart with an unambiguous caller context.", "現在の呼出元または保存先を確認できません。呼出元が明確な状態で再起動してください。")
	case "platform_unavailable":
		return a.text("This source is unavailable on this platform.", "この環境ではこの取得元を利用できません。")
	case currentUnsafeBinding:
		if a.backToList {
			return a.text("Source binding is unsafe or changed. Return to sessions and reopen the current records.", "取得元を安全に確認できません。セッション一覧に戻り、現在の Codex の記録を開き直してください。")
		}
		if a.returnToSession != nil {
			return a.text("Source binding is unsafe or changed. Use Back to session, then reopen saved activity.", "保存記録とセッションの対応を確認できません。セッション詳細に戻り、作業記録を開き直してください。")
		}
		if a.ReturnOverview != nil {
			return a.text("Source binding is unsafe or changed. Return to overview and reopen Current Codex records.", "取得元を安全に確認できません。概要に戻り、「現在の Codex の記録」を開き直してください。")
		}
		return a.text("Source binding is unsafe or changed. Close this window and reopen it from the same Codex session.", "取得元を安全に確認できません。このウィンドウを閉じ、同じ Codex セッションから開き直してください。")
	default:
		if a.backToList {
			return a.text("Saved records are unavailable. Return to sessions and reopen the current records to try again.", "保存された記録を取得できません。セッション一覧に戻り、現在の Codex の記録を開き直してください。")
		}
		if a.returnToSession != nil {
			return a.text("Saved records are unavailable. Return to the session and reopen saved activity to try again.", "保存された記録を取得できません。再試行するには、セッション詳細に戻って作業記録を開き直してください。")
		}
		return a.text("Saved records unavailable. Reading stopped; restart may be required.", "保存された記録を取得できません。取得を停止しました。再起動が必要な場合があります。")
	}
}

// The callback owns only a key; replacement resolves against the current projection.
func (a *ActivityPreview) currentRow(key string) (activity.Session, activity.Row, bool) {
	if a.closed {
		return activity.Session{}, activity.Row{}, false
	}
	for _, p := range a.projections {
		if p.Availability == activity.Unavailable {
			continue
		}
		for _, row := range p.Rows {
			if activityRowKey(p.Session.Ref, row) == key {
				return p.Session, row, true
			}
		}
	}
	return activity.Session{}, activity.Row{}, false
}

func (a *ActivityPreview) currentRowClick(key, returnKey string) func() {
	return func() {
		session, _, ok := a.currentRow(key)
		if !ok {
			return
		}
		a.selectActivitySession(session.Ref)
		a.current.contextOpen = false
		a.selected = &activitySelection{CurrentKey: key}
		a.detailScroll = ui.ScrollState{}
		a.returnFocus, a.focusTarget = returnKey, "activity-back"
	}
}
