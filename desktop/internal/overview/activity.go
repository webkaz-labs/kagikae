package overview

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/topic"
)

const codexMetadataScenario = "codex-metadata"

// ActivityPreview presents fictional examples or the restricted current-caller projection.
type ActivityPreview struct {
	current          *currentActivity
	Japanese         bool
	Publish          func(func())
	ReturnOverview   func()
	returnToTool     func()
	claudeFixture    claudeFixtureActivity
	returnToSession  func()
	backToList       bool
	fromDesktopLink  bool
	noWorkName       bool
	topicRequest     func(context.Context, topic.Input) topic.Result
	lunaTopicRequest func(context.Context, []topic.Operation) topic.Result
	topicUseLuna     bool
	selectedSession  activity.SessionRef
	topicSession     activity.SessionRef
	topicFingerprint string
	topicResult      *topic.Result
	topicLoading     bool
	topicCancel      context.CancelFunc
	topicDone        chan struct{}
	topicPending     *pendingTopic
	topicGeneration  uint64
	closed           bool

	projections   []activity.Projection
	scenario      string
	failed        bool
	expanded      map[activity.SessionRef]bool
	subagentsOpen map[activity.SessionRef]bool
	selected      *activitySelection
	focusTarget   string
	returnFocus   string
	listScroll    ui.ScrollState
	detailScroll  ui.ScrollState
}

type activitySelection struct {
	CurrentKey string

	Session activity.Session
	Row     activity.Row
}

func NewActivityPreview(japanese bool) *ActivityPreview {
	a := &ActivityPreview{Japanese: japanese}
	a.setScenario("parallel")
	return a
}

func (a *ActivityPreview) text(en, ja string) string {
	if a.Japanese {
		return ja
	}
	return en
}

func (a *ActivityPreview) separator() string { return catalogText(a.Japanese, "separator") }

func (a *ActivityPreview) joinParts(parts ...string) string {
	return joinParts(a.Japanese, a.separator(), parts)
}

func (a *ActivityPreview) itemSlash() string { return catalogText(a.Japanese, "itemSlash") }

func (a *ActivityPreview) joinSlashed(parts ...string) string {
	return joinParts(a.Japanese, a.itemSlash(), parts)
}

func (a *ActivityPreview) listSeparator() string { return catalogText(a.Japanese, "listSeparator") }

func (a *ActivityPreview) setScenario(scenario string) {
	a.setScenarioBatches(scenario, activityDemoBatches(scenario, a.Japanese))
}

func (a *ActivityPreview) setScenarioBatches(scenario string, batches []activity.Batch) {
	a.invalidateTopic()
	a.scenario = scenario
	a.projections = nil
	a.selectedSession = activity.SessionRef{}
	a.selected = nil
	a.expanded = make(map[activity.SessionRef]bool)
	a.subagentsOpen = nil
	if a.groupedSessions() {
		a.subagentsOpen = make(map[activity.SessionRef]bool)
	}
	a.focusTarget = "activity-examples"
	a.listScroll = ui.ScrollState{}
	a.detailScroll = ui.ScrollState{}
	a.failed = false
	for _, batch := range batches {
		projection, err := activity.Project(batch.Session.Ref, batch)
		if err != nil {
			a.failed = true
			a.projections = nil
			return
		}
		a.projections = append(a.projections, projection)
		if scenario == "claude-state" || (scenario == "claude-saved" && projection.Session.Parent == nil) {
			a.expanded[projection.Session.Ref] = true
		}
		if len(a.projections) == 1 {
			a.selectedSession = projection.Session.Ref
		}
	}
}

func (a *ActivityPreview) groupedSessions() bool {
	return a.current == nil && (a.scenario == "parallel" || a.scenario == "claude-saved" ||
		a.scenario == codexMetadataScenario)
}

func activitySessionKey(ref activity.SessionRef) string {
	return ref.Source + "/" + ref.Kind + "/" + ref.ID
}

func activityRowKey(ref activity.SessionRef, row activity.Row) string {
	id := row.ActionID
	if len(row.Events) > 0 {
		id = row.Events[0].ID
	}
	return "activity-row:" + activitySessionKey(ref) + ":" + id
}

func (a *ActivityPreview) back() {
	a.selected = nil
	a.focusTarget = a.returnFocus
	if a.current != nil {
		a.current.contextOpen = false
	}
}

func (a *ActivityPreview) summary(p activity.Projection) string {
	if a.current != nil {
		if p.Availability == activity.Unavailable {
			return a.text("Observation unavailable", "観測できません")
		}
		count, lifecycle := 0, false
		for _, row := range p.Rows {
			if currentDigestCategory(row) != "" {
				count++
			}
			lifecycle = lifecycle || row.Kind == activity.AgentLifecycle
		}
		if count == 0 {
			return a.text("No tool records in the bounded read · incomplete evidence", "取得範囲にツールの記録なし・不完全な観測")
		}
		if lifecycle {
			return a.text(fmt.Sprintf("%d activity records · incomplete evidence", count), fmt.Sprintf("作業記録 %d 件・不完全な観測", count))
		}
		return a.text(fmt.Sprintf("%d tool records · incomplete evidence", count), fmt.Sprintf("ツールの記録 %d 件・不完全な観測", count))
	}
	if p.Availability == activity.Unavailable {
		return a.text("Observation unavailable", "観測できません")
	}
	if len(p.Rows) == 0 {
		return a.text("No observed actions", "観測した操作はありません")
	}
	parts := a.activityWarnings(p, false, "")
	if len(parts) > 0 {
		latest := a.latestActivityRow(p)
		if latest.Kind == activity.Action && latest.Phase != activity.Finished {
			parts = append(parts, a.text("End not observed", "終了未観測"))
		}
		return strings.Join(parts, a.listSeparator())
	}
	return a.resultLabel(latestProjectedActivityRow(p))
}

func projectedCoverage(row activity.Row) bool {
	return row.Kind == activity.Gap && row.Label == "partial_coverage" && len(row.Events) == 0
}

func (a *ActivityPreview) activityWarnings(p activity.Projection, sharedCoverage bool, shownKind activity.Kind) []string {
	input, failures, gaps := 0, 0, 0
	for _, row := range p.Rows {
		if row.Kind == activity.InputRequest {
			input++
		}
		if row.Kind == activity.Gap && !(sharedCoverage && projectedCoverage(row)) {
			gaps++
		}
		if rowFailed(row) {
			failures++
		}
	}
	parts := []string{}
	if input > 0 && shownKind != activity.InputRequest {
		parts = append(parts, a.text("Recorded input request", "入力要求の記録"))
	}
	if failures > 0 {
		parts = append(parts, a.text(fmt.Sprintf("%d failed action(s)", failures), fmt.Sprintf("実行失敗 %d 件", failures)))
	}
	if gaps > 0 && shownKind != activity.Gap {
		parts = append(parts, a.text("Observation gap", "観測に欠落"))
	}
	return parts
}

func (a *ActivityPreview) latestActivityRow(p activity.Projection) activity.Row {
	if a.scenario == "claude-saved" && len(p.Rows) > 1 {
		last := p.Rows[len(p.Rows)-1]
		if last.Kind == activity.Gap && len(last.Events) == 0 {
			p.Rows = p.Rows[:len(p.Rows)-1]
		}
	}
	return latestProjectedActivityRow(p)
}

func (a *ActivityPreview) resultLabel(row activity.Row) string {
	switch row.Kind {
	case activity.ToolRequest:
		return a.text("Request record", "呼出の記録")
	case activity.ToolResponse:
		if row.Result != nil && row.Result.ToolError {
			return a.text("Tool failed", "ツールの実行失敗")
		}
		if row.Result != nil && row.Result.DelegationRequestID != "" {
			return a.text("Launch recorded · Outcome unknown", "起動の記録あり・結果不明")
		}
		return a.text("Response record", "応答の記録")
	case activity.InputRequest:
		return a.text("Recorded input request", "入力要求の記録")
	case activity.SessionState:
		return a.text("Session status observed", "状態の観測")
	case activity.AgentLifecycle:
		return a.text("Lifecycle record", "活動通知の記録")
	case activity.AgentReport:
		return a.text("Agent report", "エージェントの報告")
	case activity.Gap:
		return a.text("Missing observations", "観測に欠落")
	}
	if row.Phase != activity.Finished {
		return a.text("End not observed", "終了未観測")
	}
	if row.Result == nil {
		if a.scenario == "claude-saved" {
			if row.Operation == activity.Command {
				return a.text("Response recorded · Exit code unknown", "応答あり・終了コード不明")
			}
			return a.text("Response recorded", "応答あり")
		}
		return a.text("Outcome unknown", "結果不明")
	}
	if row.Result.ToolError {
		return a.text("Tool failed", "ツールの実行失敗")
	}
	if row.Result.ExitCode != nil {
		return a.text(fmt.Sprintf("Command exit %d", *row.Result.ExitCode), fmt.Sprintf("コマンド終了 %d", *row.Result.ExitCode))
	}
	return a.text("Outcome unknown", "結果不明")
}

func (a *ActivityPreview) rowLabel(row activity.Row) string {
	if row.Kind == activity.AgentLifecycle {
		switch row.Label {
		case "started":
			return a.text("Subagent started", "サブエージェントを開始")
		case "interacted":
			return a.text("Subagent interaction", "サブエージェントと連携")
		case "interrupted":
			return a.text("Subagent interrupted", "サブエージェントを中断")
		case "completed":
			return a.text("Subagent completion notice", "サブエージェントの完了通知")
		}
	}
	if row.Kind == activity.ToolRequest || row.Kind == activity.ToolResponse {
		if a.scenario == "claude-saved" && row.Label == "coordination" {
			return a.text("Subagent delegation", "サブエージェントへの委譲")
		}
		return a.currentCategoryLabel(row.Label)
	}
	if row.Kind == activity.Gap {
		return a.text("Observation gap", "観測の欠落")
	}
	if row.Kind == activity.AgentReport {
		return a.text("Report: ", "報告: ") + row.Label
	}
	if row.Kind == activity.InputRequest {
		if row.Label == "claude_input_requested" {
			return a.text("Claude asked for input", "Claude が入力を要求")
		}
		return row.Label
	}
	if row.Count > 1 && (row.Operation == activity.Read || row.Operation == activity.Search) {
		return a.text(fmt.Sprintf("Reads / searches · %d actions", row.Count), fmt.Sprintf("読み込み・検索 %d 件", row.Count))
	}
	if row.Label != "" {
		switch row.Operation {
		case activity.Edit:
			return a.text("Edit: ", "編集: ") + row.Label
		case activity.Read:
			return a.text("Read: ", "読み込み: ") + row.Label
		case activity.Search:
			return a.text("Search: ", "検索: ") + row.Label
		}
		return row.Label
	}
	if a.scenario == "claude-saved" || a.current != nil && row.Operation == activity.Command {
		return a.currentCategoryLabel(string(row.Operation))
	}
	return a.text("Recorded action", "記録された操作")
}

func (a *ActivityPreview) timeLabel(row activity.Row) string {
	return a.timeLabelWithClock(row, "15:04")
}

func (a *ActivityPreview) timeLabelWithClock(row activity.Row, clock string) string {
	if row.OccurredAt != nil {
		recorded := row.OccurredAt.Local()
		if a.current != nil || a.scenario == "claude-saved" {
			observed := row.ObservedAt.Local()
			layout := clock
			switch {
			case observed.IsZero() || recorded.Year() != observed.Year():
				layout = "2006-01-02 " + clock
			case recorded.YearDay() != observed.YearDay():
				layout = "01/02 " + clock
			}
			return a.text("Recorded ", "記録 ") + recorded.Format(layout)
		}
		return recorded.Format(clock)
	}
	observed := row.ObservedAt.Local()
	return a.text("Observed "+observed.Format(clock), observed.Format(clock)+" に観測")
}

func activityTime(value *time.Time) string {
	if value == nil {
		return "unknown"
	}
	return value.Local().Format(localDateTimePrecise)
}

func latestProjectedActivityRow(projection activity.Projection) activity.Row {
	latest := projection.Rows[len(projection.Rows)-1]
	if latest.Kind == activity.Gap && len(latest.Events) == 0 {
		return latest
	}
	for _, row := range projection.Rows {
		for _, event := range row.Events {
			if event.ID == projection.LatestEventID {
				return row
			}
		}
	}
	return latest
}

func (a *ActivityPreview) currentCategoryLabel(category string) string {
	switch category {
	case "read":
		return a.text("Read", "読み込み")
	case "search":
		return a.text("Search", "検索")
	case "edit":
		return a.text("Edit", "編集")
	case "command":
		return a.text("Command", "コマンド")
	case "coordination":
		return a.text("Coordination", "連携")
	case "code_unclassified":
		return a.text("Code · unclassified", "コード・未分類")
	default:
		return a.text("Other", "その他")
	}
}
