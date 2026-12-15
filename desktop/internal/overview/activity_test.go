package overview

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/desktop/internal/topic"
)

func activityAccessibleName(t *testing.T, japanese bool, tt *ui.Tester, label string) string {
	t.Helper()
	var found string
	for _, node := range tt.AccessAll() {
		if node.Role != ui.RoleButton || (node.Name != label && !strings.HasPrefix(node.Name, label+testSeparator(japanese))) {
			continue
		}
		if found != "" && found != node.Name {
			t.Fatalf("activity label %q is ambiguous; supply its event time", label)
		}
		found = node.Name
	}
	if found == "" {
		t.Fatalf("activity button %q is missing", label)
	}
	return found
}

func TestClaudeStateTimelineUsesObservationTimes(t *testing.T) {
	a := NewActivityPreview(true)
	a.setScenario("claude-state")
	tt := ui.NewTester(a.View, 450, 500)
	for _, label := range []string{"side-project / 入力検証", "実行中", "入力待ち", "待機中"} {
		if !tt.HasText(label) {
			t.Fatalf("missing Claude state sequence label %q", label)
		}
	}
	for _, row := range a.projections[0].Rows {
		if row.Kind != activity.SessionState || row.OccurredAt != nil || row.Result != nil {
			t.Fatal("a state observation was represented as an action or result")
		}
	}
	writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "claude-state-ja", tt.Image())
}

func TestCodexMetadataTreeShowsNestedSessionStates(t *testing.T) {
	a := NewActivityPreview(true)
	a.setScenario(codexMetadataScenario)
	tt := ui.NewTester(a.View, 360, 440)
	for _, label := range []string{"Codex のセッションツリー・架空データ", "main-app / 入力検証", "ユーザーの入力待ち"} {
		if !tt.HasText(label) {
			t.Fatalf("missing session tree label %q", label)
		}
	}
	if tt.HasText("活動中") {
		t.Fatal("collapsed tree exposed a child status")
	}
	if err := tt.Click("サブエージェント（2 件）"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("活動中") || !tt.HasText("待機中") || tt.HasText("システムエラー") {
		t.Fatal("opening the parent did not show only its direct children's states")
	}
	if err := tt.Click("実装 / サブエージェント（1 件）"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("システムエラー") || !tt.HasText("に観測") || tt.HasText("操作を開く") || tt.HasText("AI 作業名") {
		t.Fatal("metadata-only state should show an observation without action or summary controls")
	}
	writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "codex-session-tree-ja", tt.Image())
	if err := tt.Click("サブエージェント（2 件）"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("ユーザーの入力待ち") || tt.HasText("活動中") || tt.HasText("システムエラー") {
		t.Fatal("closing the child tree did not keep the parent visible on its own")
	}
}

func TestClaudeSavedTimelineUsesOnlyProjectedActions(t *testing.T) {
	a := NewActivityPreview(true)
	a.setScenario("claude-saved")
	if a.failed || len(a.projections) != 5 {
		t.Fatal("saved Claude example did not project")
	}
	tt := ui.NewTester(a.View, 450, 570)
	for _, label := range []string{"Claude の保存作業記録・架空データ", "side-project / 入力検証", "編集: internal/input.go", "ツールの実行失敗"} {
		if !tt.HasText(label) {
			t.Fatalf("missing saved work label %q", label)
		}
	}
	input := activityTopicInput(a.projections[0])
	if _, err := topic.Encode(input); err != nil || len(input.Events) != 2 {
		t.Fatal("unexpected topic descriptors", err, input)
	}
	for _, event := range input.Events {
		if event.Label != "internal/input.go" {
			t.Fatal("only allowed action labels may reach the helper", event)
		}
	}
	writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "claude-saved-ja", tt.Image())
	if err := tt.Click("side-project / 入力検証 / 操作を閉じる"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("コマンド") || tt.HasText("編集: internal/input.go") {
		t.Fatal("collapsed card should show the latest saved action")
	}
	for _, name := range []string{"サブエージェント（2 件）", "境界値の確認 / 操作を開く"} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	read := activityAccessibleName(t, a.Japanese, tt, "読み込み: internal/input_test.go / 終了未観測")
	if err := tt.Click(read); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("side-project / 入力検証 > 境界値の確認") || !tt.HasText("Claude の保存履歴") ||
		!tt.HasText("読み込み: internal/input_test.go") || !tt.HasText("終了未観測") ||
		tt.HasText("parent_id: "+demoClaudeSessionID) || tt.HasText("agentId: "+claudeSavedChildID) {
		t.Fatal("the projected child detail did not retain the verified parent and its own activity")
	}
	if err := tt.Click("戻る"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(activityAccessibleName(t, a.Japanese, tt, "観測の欠落")); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("観測の欠落") || !tt.HasText("Claude の保存履歴") || tt.HasText("parent_id: "+demoClaudeSessionID) {
		t.Fatal("child coverage detail exposed internal fields instead of its source")
	}
	for _, name := range []string{
		"戻る", "境界値の確認 / 操作を閉じる",
		"境界値の確認 / サブエージェント（1 件）", "回帰ケースの確認 / 操作を開く",
	} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	nested := activityAccessibleName(t, a.Japanese, tt, "読み込み: internal/cases.go / 応答あり")
	if err := tt.Click(nested); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("side-project / 入力検証 > 境界値の確認 > 回帰ケースの確認") ||
		!tt.HasText("読み込み: internal/cases.go") || tt.HasText("読み込み: internal/input_test.go") {
		t.Fatal("grandchild detail lost the spawner chain or inherited the spawner's work")
	}
}

func TestClaudeSavedTimelineDistinguishesLaunchFromOutcome(t *testing.T) {
	a := NewActivityPreview(true)
	defer a.Close()
	parent := firstClaudeSavedLaunchPair(t)
	launchTime := parent.Events[0].OccurredAt.Add(200 * time.Millisecond)
	parent.Events[1].OccurredAt = &launchTime
	a.setScenarioBatches("claude-saved", []activity.Batch{parent})
	tt := ui.NewTester(a.View, 360, 610)
	label := activityAccessibleName(t, a.Japanese, tt, "サブエージェントへの委譲 / 起動の記録あり・結果不明")
	if tt.HasText("呼出の記録") || !tt.HasText("起動の記録あり・結果不明") {
		t.Fatal("the Claude list must fit the paired launch in one row")
	}
	if len(activityTopicInput(a.projections[0]).Events) != 0 {
		t.Fatal("delegation state must stay out of summary input")
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"呼出の記録", "起動の記録あり・結果不明", "Claude の保存履歴"} {
		if !tt.HasText(text) {
			t.Fatalf("delegation detail is missing %q", text)
		}
	}
	for _, event := range parent.Events {
		if event.OccurredAt == nil || !tt.HasText("記録 "+event.OccurredAt.Local().Format("15:04:05.999")) {
			t.Fatal("detail must distinguish source times within the same second")
		}
	}
	if tt.HasText("a123fixture") || tt.HasText("fixture launch response") {
		t.Fatal("the source identifier or response body reached the detail")
	}
}

func TestClaudeSavedDelegationDetailMarksUnknownRecordTime(t *testing.T) {
	a := NewActivityPreview(true)
	defer a.Close()
	parent := firstClaudeSavedLaunchPair(t)
	parent.Events[0].OccurredAt = nil
	a.setScenarioBatches("claude-saved", []activity.Batch{parent})
	tt := ui.NewTester(a.View, 360, 610)
	if err := tt.Click(activityAccessibleName(t, a.Japanese, tt, "サブエージェントへの委譲 / 起動の記録あり・結果不明")); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"記録時刻不明", parent.Events[0].ObservedAt.Local().Format("01/02 15:04") + " に観測"} {
		if !tt.HasText(text) {
			t.Fatalf("detail is missing %q", text)
		}
	}
}

func firstClaudeSavedLaunchPair(t *testing.T) activity.Batch {
	t.Helper()
	parent := claudeSavedExample(true)
	delegations := slices.DeleteFunc(parent.Events, func(event activity.Event) bool { return event.Label != "coordination" })
	if len(delegations) < 2 || delegations[0].Kind != activity.ToolRequest || delegations[1].Kind != activity.ToolResponse {
		t.Fatal("saved Claude fixture is missing its first launch pair")
	}
	parent.Events = delegations[:2]
	return parent
}

func TestUnverifiedClaudeFixtureDoesNotAttachSubagents(t *testing.T) {
	parent, err := claudeactivity.ProjectSelected(claudeSavedExampleJSONL, demoClaudeSessionID, "/code/main-app", testNow)
	if err != nil || parent.Availability != activity.Unavailable || parent.Session.Ref.ID != demoClaudeSessionID {
		t.Fatalf("wrong launch directory did not leave the selected history unavailable: %v, %+v", err, parent)
	}
	if batches := claudeSavedFixtureBatches(parent, false); len(batches) != 1 || len(batches[0].Events) != 0 {
		t.Fatalf("unverified history acquired related work: %+v", batches)
	}
}

func TestActivityPreviewProjectionAndHonestStates(t *testing.T) {
	a := NewActivityPreview(false)
	if a.failed || len(a.projections) != 3 || len(a.projections[0].Rows) != 4 || a.projections[0].Rows[0].Count != 8 {
		t.Fatal("fictional projection unavailable or ungrouped", a.projections)
	}
	if got := a.summary(a.projections[0]); got != "1 failed action(s) · End not observed" {
		t.Fatal(got)
	}
	if got := a.summary(a.projections[1]); got != "Recorded input request" {
		t.Fatal(got)
	}
	if got := a.summary(a.projections[2]); got != "Agent report" {
		t.Fatal(got)
	}
	for _, tc := range []struct{ scenario, want string }{{"empty", "No observed actions"}, {"unavailable", "Observation unavailable"}, {"gap", "Observation gap · End not observed"}, {"review", "Agent report"}, {"claude-state", "Session status observed"}} {
		a.setScenario(tc.scenario)
		if a.failed || a.summary(a.projections[0]) != tc.want {
			t.Fatal(tc, a.projections)
		}
		tt := ui.NewTester(a.View, 450, 500)
		if !tt.HasText(tc.want) {
			t.Fatal("observation state missing from view", tc.want)
		}
		writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "scenario-"+tc.scenario, tt.Image())
	}
	a.setScenario("review")
	rows := a.projections[0].Rows
	if got := a.resultLabel(rows[len(rows)-2]); got != "Command exit 0" {
		t.Fatal("exit code invented test completion", got)
	}
	a.setScenario("gap")
	rows = a.projections[0].Rows
	last := rows[len(rows)-1]
	if len(rows) != 3 || last.Count != 1 || len(last.Events) != 3 || !strings.HasPrefix(a.timeLabel(last), "Observed ") || a.resultLabel(last) != "End not observed" {
		t.Fatal("background command or observation time corrupted", rows)
	}
}

func TestActivityDisclosureMetadataAndEscapeFocus(t *testing.T) {
	a := NewActivityPreview(false)
	tt := ui.NewTester(a.View, 450, 700)
	open := "Parent session / Input validation / Show actions"
	if err := tt.Click(open); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "chronology-en-light", tt.Image())
	rowLabel := activityAccessibleName(t, a.Japanese, tt, "Related tests: go test ./internal/input/... / Command exit 1")
	if err := tt.Click(rowLabel); err != nil {
		t.Fatal(err)
	}
	local := time.Date(2026, 11, 17, 5, 32, 0, 0, time.UTC).Local().Format("2006-01-02 15:04:05")
	if a.selected == nil || !tt.Focused("Back") || !tt.HasText("original_time: "+local) {
		t.Fatal("metadata route or focus not preserved")
	}
	writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "metadata-en-light", tt.Image())
	tt.Key(0, ui.KeyEscape)
	if a.selected != nil || !tt.Focused(rowLabel) {
		t.Fatal("Back did not restore action focus")
	}
	tt.Key(0, ui.KeyEscape)
	if a.expanded[a.projections[0].Session.Ref] || !tt.Focused("Parent session / Input validation / Show actions") {
		t.Fatal("collapse did not restore disclosure focus")
	}
}

func TestActivityParallelGroupingUsesFullParentIdentity(t *testing.T) {
	root := activity.SessionRef{Source: "fictional", Kind: "thread", ID: "root"}
	ref := func(id string) activity.SessionRef {
		return activity.SessionRef{Source: root.Source, Kind: root.Kind, ID: id}
	}
	projection := func(self activity.SessionRef, parent *activity.SessionRef) activity.Projection {
		return activity.Projection{Session: activity.Session{Ref: self, Parent: parent}}
	}
	left, right, nested := ref("left"), ref("right"), ref("nested")
	otherSource, otherKind := root, root
	otherSource.Source, otherKind.Kind = "different", "tree"
	widerScope, differentKind := ref("wider-scope"), ref("different-kind")
	self, cycleA, cycleB, cycleChild := ref("self"), ref("cycle-a"), ref("cycle-b"), ref("cycle-child")
	groups, valid := groupActivitySessions([]activity.Projection{
		projection(nested, &left), projection(left, &root), projection(widerScope, &otherSource), projection(self, &self),
		projection(root, nil), projection(right, &root), projection(differentKind, &otherKind),
		projection(cycleChild, &cycleA), projection(cycleA, &cycleB), projection(cycleB, &cycleA),
	})
	if !valid {
		t.Fatal("unresolved links should leave sessions visible")
	}
	var got []string
	var collect func([]activitySessionGroup, string)
	collect = func(groups []activitySessionGroup, prefix string) {
		for _, group := range groups {
			path := prefix + group.projection.Session.Ref.ID
			got = append(got, path)
			collect(group.children, path+"/")
		}
	}
	collect(groups, "")
	want := []string{"wider-scope", "root", "root/left", "root/left/nested", "root/right", "different-kind", "self", "cycle-child", "cycle-a", "cycle-b"}
	if !slices.Equal(got, want) {
		t.Fatalf("grouping followed an unresolved relation or lost a session: got %v, want %v", got, want)
	}
	for _, tc := range []struct {
		target activity.SessionRef
		want   []activity.SessionRef
	}{
		{nested, []activity.SessionRef{root, left, nested}},
		{widerScope, []activity.SessionRef{widerScope}},
		{cycleChild, []activity.SessionRef{cycleChild}},
	} {
		var trail []activity.SessionRef
		for _, session := range activitySessionTrail(groups, tc.target, nil) {
			trail = append(trail, session.Ref)
		}
		if !slices.Equal(trail, tc.want) {
			t.Fatalf("trail for %s = %v, want %v", tc.target.ID, trail, tc.want)
		}
	}
}

func TestActivityParallelDuplicateIdentityShowsUnavailable(t *testing.T) {
	a := NewActivityPreview(false)
	a.projections = append(a.projections, a.projections[0])
	tt := ui.NewTester(a.View, 450, 500)
	if _, ok := tt.AccessByRole(ui.RoleAlert, "Cannot display this fictional example"); !ok || tt.HasText("Parent session / Input validation") {
		t.Fatal("duplicate identities should not share card controls or accept an ambiguous parent link")
	}
}

func TestActivityParallelChildStatusUsesLatestRecord(t *testing.T) {
	a := NewActivityPreview(false)
	child := &a.projections[1]
	zero := 0
	event := activity.Event{ID: "finished-command", ObservedAt: child.ObservedAt}
	child.Rows = append(child.Rows, activity.Row{
		Kind: activity.Action, Operation: activity.Command, Phase: activity.Finished,
		Result: &activity.Result{ExitCode: &zero}, Label: "Validation command",
		ObservedAt: event.ObservedAt, Events: []activity.Event{event},
	})
	child.LatestEventID = event.ID
	tt := ui.NewTester(a.View, 450, 500)
	if err := tt.Click("Subagents (2)"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Command exit 0") || !tt.HasText("Recorded input request") || !tt.HasText("1 failed action(s) · End not observed") {
		t.Fatal("the child's latest outcome and earlier request should stay visible alongside the parent summary")
	}
}

func TestActivityParallelChildDisclosuresKeepDistinctActions(t *testing.T) {
	a := NewActivityPreview(false)
	parent, research, implementation := a.projections[0], a.projections[1], a.projections[2]
	tt := ui.NewTester(a.View, 450, 500)
	dir := os.Getenv("KAE_ACTIVITY_RENDER_DIR")
	writeTestPNG(t, dir, "parallel-subagents-default", tt.Image())
	if group, ok := tt.AccessByRole(ui.RoleGroup, "Subagents (2) / Parent session / Input validation"); !ok || group.Bounds.W >= 450 {
		t.Fatal("compact parent-labelled subagent section is missing", group)
	}
	const children = "Subagents (2)"
	const researchOpen = "Research / Show actions"
	_, childActionVisible := tt.AccessByRole(ui.RoleDisclosure, researchOpen)
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, children); !ok || !disclosure.Focusable || disclosure.Expanded || childActionVisible {
		t.Fatal("parallel child rows should start behind a focusable disclosure", disclosure)
	}
	for i := 0; i < 16 && !tt.Focused(children); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(children) {
		t.Fatal("keyboard did not reach the collapsed subagent section")
	}
	tt.Key(0, ui.KeyEnter)
	writeTestPNG(t, dir, "parallel-subagents-expanded", tt.Image())
	if err := tt.Click(researchOpen); err != nil {
		t.Fatal(err)
	}
	requestRow := activityAccessibleName(t, a.Japanese, tt, "Choose whether empty input is accepted / Recorded input request")
	if a.selectedSession != research.Session.Ref || a.expanded[parent.Session.Ref] || a.expanded[implementation.Session.Ref] || !tt.HasText("Read: internal/rules.go") || tt.HasText("Edit: internal/input_test.go") {
		t.Fatal("opening Claude child mixed session actions or selected the wrong topic target")
	}
	if err := tt.Click(requestRow); err != nil {
		t.Fatal(err)
	}
	if a.selected == nil || a.selected.Session.Ref != research.Session.Ref || !tt.HasText("parent_id: parent") || !tt.Focused("Back") {
		t.Fatal("child metadata lost the selected session or parent evidence")
	}
	if !tt.HasText("Parent session / Input validation > Research") {
		t.Fatal("child metadata lost the visible parent trail")
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatal(err)
	}
	if a.selected != nil || !tt.Focused(requestRow) {
		t.Fatal("Back did not restore the child action")
	}
	tt.Key(0, ui.KeyEscape)
	if a.expanded[research.Session.Ref] || !tt.Focused(researchOpen) {
		t.Fatal("Escape did not collapse the child or restore its disclosure")
	}
	if err := tt.Click("Implementation / Show actions"); err != nil {
		t.Fatal(err)
	}
	if a.selectedSession != implementation.Session.Ref || !tt.HasText("Edit: internal/input_test.go") || tt.HasText("Read: internal/rules.go") {
		t.Fatal("opening Codex child mixed session actions or selected the wrong topic target")
	}
	if err := tt.Click(children); err != nil {
		t.Fatal(err)
	}
	if a.selectedSession != parent.Session.Ref || tt.HasText("Implementation") {
		t.Fatal("closing the child section should return the topic target to the visible parent")
	}
}

func TestClaudeSavedChildPairsLatestOutcomeWithItsTime(t *testing.T) {
	a := NewActivityPreview(true)
	a.setScenario("claude-saved")
	index := slices.IndexFunc(a.projections, func(p activity.Projection) bool { return p.Session.Name == "仕様調査" })
	if index < 0 {
		t.Fatal("requirements child is missing from saved history")
	}
	child := &a.projections[index]
	index = slices.IndexFunc(child.Rows, func(row activity.Row) bool {
		return row.Operation == activity.Read && row.Phase == activity.Finished && row.Label == "internal/requirements.go"
	})
	if index < 0 {
		t.Fatal("requirements child is missing its finished read")
	}
	latest := child.Rows[index]
	failure := activity.Row{
		Kind: activity.Action, Phase: activity.Finished, Operation: activity.Edit,
		Result: &activity.Result{ToolError: true}, ObservedAt: latest.ObservedAt.Add(-time.Minute),
	}
	earlierFailure := failure
	earlierFailure.ObservedAt = failure.ObservedAt.Add(-time.Minute)
	gap := activity.Event{ID: "recorded-gap", Kind: activity.Gap, Label: "partial_coverage", ObservedAt: latest.ObservedAt.Add(time.Minute)}
	child.Rows = []activity.Row{earlierFailure, failure, latest, {Kind: gap.Kind, Label: gap.Label, ObservedAt: gap.ObservedAt, Events: []activity.Event{gap}}}
	tt := ui.NewTester(a.View, 450, 620)
	if err := tt.Click("サブエージェント（2 件）"); err != nil {
		t.Fatal(err)
	}
	wantLatest := a.timeLabel(latest) + "、応答あり"
	node, ok := tt.AccessByRole(ui.RoleDisclosure, "仕様調査 / 操作を開く")
	const warnings = "実行失敗 2 件・観測に欠落"
	if !ok || !tt.HasText("応答あり") || !strings.HasPrefix(node.Description, wantLatest) ||
		!tt.HasText(warnings) || !strings.Contains(node.Description, warnings) {
		t.Fatal("child timestamp and outcome were not tied to the latest record, or prior warnings were lost", node, tt.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR"), "claude-child-outcome-and-warnings-ja", tt.Image())
}

func TestClaudeSavedSharedChildCoverageAtLargeText(t *testing.T) {
	const (
		children = "サブエージェント（2 件）"
		shared   = "子の記録は一部"
		gap      = "観測に欠落"
		failure  = "実行失敗 1 件"
		pending  = "終了未観測"
		// A closed section also names the child that holds a failure.
		failedChild = "境界値の確認・実行失敗"
	)
	for _, tc := range []struct {
		name              string
		leafAvailability  activity.Availability
		recordedGap       bool
		emptyLeaf         bool
		wantSignal        string
		wantIndividualGap int
	}{
		{"all partial", activity.Partial, false, false, shared, 0},
		{"partial with a coverage-only descendant", activity.Partial, false, true, shared, 0},
		{"recorded gap", activity.Partial, true, false, "", 2},
		{"mixed coverage", activity.Available, false, false, "", 2},
		{"unavailable history", activity.Unavailable, false, true, "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewActivityPreview(true)
			defer a.Close()
			batches := claudeSavedFixtureBatches(claudeSavedExample(true), true)
			for i := range batches {
				batch := &batches[i]
				switch batch.Session.Name {
				case "境界値の確認":
					batch.Events = slices.Insert(batch.Events, 0, activity.Event{
						ID: "prior-failure", Kind: activity.Action, Operation: activity.Edit, Phase: activity.Finished,
						Result: &activity.Result{ToolError: true}, ObservedAt: batch.ObservedAt,
					})
				case "入力例の確認":
					batch.Availability = tc.leafAvailability
					if tc.recordedGap {
						batch.Events = append(batch.Events, activity.Event{
							ID: "recorded-gap", Kind: activity.Gap, Label: "partial_coverage", ObservedAt: batch.ObservedAt,
						})
					}
					if tc.emptyLeaf {
						batch.Events = nil
					}
				}
			}
			a.setScenarioBatches("claude-saved", batches)
			tt := ui.NewTesterWith(a.View, 360, 620, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
			if err := tt.Click("side-project / 入力検証 / 操作を閉じる"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyTab)
			closedDescription := failedChild
			if tc.wantSignal != "" {
				closedDescription = tc.wantSignal + testSeparator(a.Japanese) + failedChild
			}
			if node, ok := tt.AccessByRole(ui.RoleDisclosure, children); !ok || node.Expanded || node.Description != closedDescription || !tt.Focused(children) {
				t.Fatalf("collapsed subagent disclosure: %+v, want keyboard focus and description %q", node, closedDescription)
			}
			if bounds, ok := tt.Find(shared); ok != (tc.wantSignal == shared) || ok && (bounds.X < 0 || bounds.X+bounds.W > 360) {
				t.Fatalf("collapsed coverage label: bounds %+v, found %t, want %q", bounds, ok, tc.wantSignal)
			}
			baseline := strings.Join(tt.Texts(), "\n")
			tt.Key(0, ui.KeyEnter)
			if node, ok := tt.AccessByRole(ui.RoleDisclosure, children); !ok || !node.Expanded || node.Description != tc.wantSignal {
				t.Fatalf("expanded subagent disclosure: %+v, want description %q", node, tc.wantSignal)
			}
			visible := strings.Join(tt.Texts(), "\n")
			if strings.Count(visible, shared) != strings.Count(tc.wantSignal, shared) || strings.Count(visible, gap)-strings.Count(baseline, gap) != tc.wantIndividualGap ||
				strings.Count(visible, pending)-strings.Count(baseline, pending) != 1 || strings.Count(visible, failure)-strings.Count(baseline, failure) != 1 {
				t.Fatalf("subagent status or coverage warning was repeated or lost: %v", tt.Texts())
			}
			for _, child := range []struct{ name, at, status, warnings string }{
				{"仕様調査", "2026-11-17T05:32:05Z", "応答あり", gap},
				{"境界値の確認", "2026-11-17T05:33:00Z", pending, failure + "・" + gap},
			} {
				at, err := time.Parse(time.RFC3339, child.at)
				if err != nil {
					t.Fatal(err)
				}
				want := "記録 " + at.Local().Format("15:04") + testSeparator(a.Japanese) + child.status + "、時系列の操作を開閉、" + child.warnings
				if node, ok := tt.AccessByRole(ui.RoleDisclosure, child.name+" / 操作を開く"); !ok || node.Description != want {
					t.Fatalf("%s disclosure: %+v, want description %q", child.name, node, want)
				}
			}
			if tc.emptyLeaf && tc.leafAvailability == activity.Partial {
				if err := tt.Click("仕様調査 / サブエージェント（1 件）"); err != nil {
					t.Fatal(err)
				}
				leaf, ok := tt.AccessByRole(ui.RoleDisclosure, "入力例の確認 / 操作を開く")
				const empty = "観測した操作はありません"
				if !ok || !tt.HasText(empty) || !strings.Contains(leaf.Description, empty) || strings.Count(leaf.Description, gap) != 1 {
					t.Fatal("coverage-only descendant lost its empty status or recorded coverage", leaf)
				}
			}
		})
	}
}

func TestActivityCompactBoundsAndRenders(t *testing.T) {
	for _, tc := range []struct {
		name           string
		ja, dark, high bool
		width          int
		scale          float32
	}{{"en-light", false, false, false, 450, 1}, {"ja-light", true, false, false, 450, 1}, {"ja-dark", true, true, false, 450, 1}, {"ja-narrow-large-high", true, true, true, 360, 1.5}} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewActivityPreview(tc.ja)
			tt := ui.NewTesterWith(a.View, tc.width, 500, ui.TesterOptions{Dark: tc.dark, Preferences: ui.Preferences{TextScale: tc.scale, HighContrast: tc.high}})
			viewport, _ := tt.Access(a.text("Activity content", "操作の記録"))
			children := a.text("Subagents (2)", "サブエージェント（2 件）")
			signal := a.text(("Research" + testSeparator(a.Japanese) + "Recorded input request"), "調査・入力要求の記録")
			label := a.text(("Research" + testSeparator(a.Japanese) + "Input request"), "調査・入力要求")
			disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, children)
			caption, captionFound := tt.Find(label)
			if !ok || disclosure.Description != signal || disclosure.Bounds.X+disclosure.Bounds.W > float32(tc.width)+1 || disclosure.Bounds.Y+disclosure.Bounds.H > viewport.Bounds.Y+viewport.Bounds.H || !captionFound || caption.W <= 0 || caption.X+caption.W > disclosure.Bounds.X+disclosure.Bounds.W {
				t.Fatalf("collapsed group lost its input request signal: %+v", disclosure)
			}
			writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), tc.name, tt.Image())
			if err := tt.Click(children); err != nil {
				t.Fatal(err)
			}
			for _, p := range a.projections[:2] {
				heading, hasHeading := tt.AccessByRole(ui.RoleHeading, p.Session.Name)
				node, ok := tt.Access(a.summary(p))
				if !hasHeading || !ok || heading.Bounds.Y >= node.Bounds.Y || node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > float32(tc.width)+1 || node.Bounds.Y+node.Bounds.H > viewport.Bounds.Y+viewport.Bounds.H {
					t.Fatalf("critical status outside compact viewport: %+v viewport=%+v", node.Bounds, viewport.Bounds)
				}
			}
			clock := time.Date(2026, 11, 17, 5, 33, 0, 0, time.UTC).Local().Format("15:04")
			if !tt.HasText(a.text("Recorded "+clock, "記録 "+clock)) {
				t.Fatal("parent event time missing its record label")
			}
			if tc.width == 360 {
				if err := tt.Click(children); err != nil {
					t.Fatal(err)
				}
				name := strings.Repeat("longbranch", 12)
				a.projections[1].Session.Name = name
				tt.Frame()
				disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, children)
				caption, found := tt.Find(name + "・入力要求")
				if !ok || disclosure.Description != name+"・入力要求の記録" || !found || caption.W <= 0 ||
					caption.X+caption.W > disclosure.Bounds.X+disclosure.Bounds.W || caption.Y+caption.H > disclosure.Bounds.Y+disclosure.Bounds.H {
					t.Fatalf("long branch name escaped its disclosure or lost its full accessible description: %+v in %+v", caption, disclosure)
				}
			}
		})
	}
}

func TestActivityTopicDescriptorBoundary(t *testing.T) {
	a := NewActivityPreview(false)
	input := activityTopicInput(a.projections[0])
	if len(input.Events) != 11 {
		t.Fatal("expected eight reads, edit, command and correction", input)
	}
	encoded, err := topic.Encode(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"session", "actor", "observed", "occurred", "exit", "result", "parent-actor", "fictional"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("private metadata reached topic input", forbidden)
		}
	}
	a.setScenario("gap")
	if got := activityTopicInput(a.projections[0]); len(got.Events) != 2 {
		t.Fatal("polls or gaps became descriptors", got)
	}
	a.setScenario("review")
	if got := activityTopicInput(a.projections[0]); len(got.Events) != 10 {
		t.Fatal("agent report became descriptor", got)
	}
	projection := activity.Projection{}
	for i := 0; i < 20; i++ {
		projection.Rows = append(projection.Rows, activity.Row{Kind: activity.Action, Events: []activity.Event{{Kind: activity.Action, ActorRef: "actor", ActionID: string(rune('a' + i)), Operation: activity.Read, Label: strings.Repeat("語", 150)}}})
	}
	input = activityTopicInput(projection)
	if len(input.Events) != 12 || len([]rune(input.Events[0].Label)) != topic.MaxLabelRunes {
		t.Fatal("descriptor limits missing")
	}
	if _, err := topic.Encode(input); err != nil {
		t.Fatal(err)
	}
}

func TestActivityManualTopicLifetimeReuseAndRetry(t *testing.T) {
	a := NewActivityPreview(false)
	before := a.summary(a.projections[0])
	published := make(chan func(), 4)
	a.Publish = func(fn func()) { published <- fn }
	calls := make(chan topic.Input, 4)
	results := make(chan topic.Result, 4)
	a.ConfigureTopic(func(ctx context.Context, input topic.Input) topic.Result {
		calls <- input
		return <-results
	})
	t.Cleanup(a.Close)
	apply := func() {
		t.Helper()
		select {
		case fn := <-published:
			fn()
		case <-time.After(time.Second):
			t.Fatal("topic completion not published")
		}
	}
	getCall := func() topic.Input {
		t.Helper()
		select {
		case input := <-calls:
			return input
		case <-time.After(time.Second):
			t.Fatal("manual request not invoked")
			return topic.Input{}
		}
	}
	a.requestTopic()
	input := getCall()
	a.requestTopic()
	select {
	case <-calls:
		t.Fatal("busy request started a second child")
	default:
	}
	for _, response := range []struct {
		result topic.Result
		want   string
	}{
		{topic.Result{Availability: topic.AvailabilityUnavailable, Reason: topic.ReasonModelUnavailable}, "AI task label unavailable"},
		{topic.Result{Availability: topic.AvailabilityError, Reason: topic.ReasonGenerationFailed}, "Cannot generate an AI task label"},
	} {
		results <- response.result
		apply()
		if a.topicStatus() != response.want {
			t.Fatal(a.topicStatus())
		}
		a.requestTopic()
		getCall()
	}
	results <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "All work completed", EvidenceIDs: []string{input.Events[0].ID}}
	apply()
	a.requestTopic()
	select {
	case <-calls:
		t.Fatal("identical successful input reran helper")
	default:
	}
	if a.summary(a.projections[0]) != before {
		t.Fatal("AI topic altered deterministic state")
	}
	a.selectActivitySession(a.projections[1].Session.Ref)
	a.requestTopic()
	getCall()
	a.setScenario("gap")
	a.requestTopic()
	select {
	case <-calls:
		t.Fatal("new child started before cancelled child was reaped")
	default:
	}
	results <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Old session label"}
	apply()
	if a.topicResult != nil || a.topicLoading {
		t.Fatal("old session result survived scenario change")
	}
	a.requestTopic()
	replacedInput := getCall()
	a.ConfigureTopic(func(_ context.Context, input topic.Input) topic.Result {
		calls <- input
		return topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Selected model label"}
	})
	blockedDuringDrain := a.topicDisabled()
	results <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Outgoing model label"}
	apply()
	if !blockedDuringDrain {
		t.Fatal("provider replacement allowed a request before the outgoing helper drained")
	}
	if a.topicStatus() != "" {
		t.Fatal("outgoing result survived provider replacement")
	}
	select {
	case <-calls:
		t.Fatal("selecting a provider started automatic generation")
	default:
	}
	a.requestTopic()
	if selectedInput := getCall(); !slices.Equal(replacedInput.Events, selectedInput.Events) {
		t.Fatal("provider replacement changed the selected session's input")
	}
	apply()
	if got := a.topicStatus(); got != "AI task label: Selected model label" {
		t.Fatalf("the manual action did not use the selected provider: %q", got)
	}
	encoded, _ := json.Marshal(a.projections)
	if strings.Contains(string(encoded), "All work completed") || strings.Contains(string(encoded), "Selected model label") {
		t.Fatal("AI result entered activity projection")
	}
}

func TestActivityLatestFollowsSourceOrderRatherThanClockOrRowPosition(t *testing.T) {
	a := NewActivityPreview(false)
	batch := activityDemoBatches("repair", false)[0]
	start := batch.Events[len(batch.Events)-1]
	start.ID = "background-start"
	start.ActionID = "background"
	start.Operation = activity.Command
	start.Label = "command"
	start.Phase = activity.Started
	middle := start
	middle.ID = "later-read"
	middle.ActionID = "read-later"
	middle.Operation = activity.Read
	middle.Phase = activity.Finished
	middle.Label = "later read"
	middleAt := start.OccurredAt.Add(5 * time.Minute)
	middle.OccurredAt = &middleAt
	middle.ObservedAt = middleAt.Add(time.Second)
	finish := start
	finish.ID = "background-finish"
	finish.Phase = activity.Finished
	finishAt := start.OccurredAt.Add(-5 * time.Minute)
	finish.OccurredAt = &finishAt
	finish.ObservedAt = finishAt.Add(time.Second)
	code := 0
	finish.Result = &activity.Result{ExitCode: &code}
	batch.Events = []activity.Event{start, middle, finish, middle}
	projection, err := activity.Project(batch.Session.Ref, batch)
	if err != nil {
		t.Fatal(err)
	}
	if projection.LatestEventID != "background-finish" || len(projection.Rows) != 2 || projection.Rows[0].Label != "command" {
		t.Fatal("fixture no longer covers retained command position")
	}
	// The preview uses the domain-owned latest identity rather than row position.
	if got := latestProjectedActivityRow(projection); got.ActionID != "background" || a.resultLabel(got) != "Command exit 0" {
		t.Fatal(got)
	}
	batch.Availability = activity.Partial
	batch.Events = []activity.Event{middle}
	projection, err = activity.Project(batch.Session.Ref, batch)
	if err != nil {
		t.Fatal(err)
	}
	if projection.LatestEventID != middle.ID || latestProjectedActivityRow(projection).Kind != activity.Gap {
		t.Fatal("synthetic partial gap lost priority over source identity", projection)
	}
}

func TestActivityRecordedInputRequestSurvivesLaterCommandWithoutWaitingClaim(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := NewActivityPreview(japanese)
		batch := activityDemoBatches("parallel", japanese)[1]
		request := batch.Events[len(batch.Events)-1]
		command := activity.Event{ID: "after-request", Kind: activity.Action, ActionID: "after-request", ActorRef: request.ActorRef, TurnID: request.TurnID, Operation: activity.Command, Phase: activity.Finished, Label: "recorded command", ObservedAt: request.ObservedAt.Add(time.Minute)}
		exit := 0
		command.Result = &activity.Result{ExitCode: &exit}
		batch.Events = append(batch.Events, command)
		projection, err := activity.Project(batch.Session.Ref, batch)
		if err != nil {
			t.Fatal(err)
		}
		a.projections[1] = projection
		want := a.text("Recorded input request", "入力要求の記録")
		if got := a.summary(projection); got != want {
			t.Fatalf("historical request became a runtime waiting state: %q", got)
		}
		tt := ui.NewTester(a.View, 450, 700)
		if !tt.HasText(a.text(("Research" + testSeparator(a.Japanese) + "Input request"), "調査・入力要求")) {
			t.Fatal("collapsed card hid the recorded input request")
		}
		children := a.text("Subagents (2)", "サブエージェント（2 件）")
		if err := tt.Click(children); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click(projection.Session.Name + " / " + a.text("Show actions", "操作を開く")); err != nil {
			t.Fatal(err)
		}
		question := a.text("Choose whether empty input is accepted", "空欄を許可するか選んでください")
		if !tt.HasText(question) {
			t.Fatal("later command hid the actual request")
		}
		texts := strings.Join(tt.Texts(), "\n")
		for _, unsupported := range []string{"Waiting for your answer", "Input requested", "入力待ち", "回答待ち"} {
			if strings.Contains(texts, unsupported) {
				t.Fatal("unsupported current-waiting claim", unsupported)
			}
		}
		if err := tt.Click(children); err != nil {
			t.Fatal(err)
		}
		requestRow := activity.Row{Kind: activity.InputRequest}
		implementation := a.projections[2].Session
		a.projections = append(a.projections, activity.Projection{
			Session: activity.Session{
				Ref:    activity.SessionRef{Source: "fictional", Kind: "thread", ID: "regression"},
				Parent: &implementation.Ref,
				Name:   a.text("Regression review", "回帰確認"),
			},
			Rows: []activity.Row{requestRow, requestRow},
		})
		a.projections[1].Rows = nil
		tt.Frame()
		descendant := a.text(("Implementation" + testSeparator(a.Japanese) + "Recorded input request"), "実装・入力要求の記録")
		if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, children); !ok || disclosure.Description != descendant {
			t.Fatal("parent did not name the branch containing only nested requests", disclosure)
		}
		a.projections[1].Rows = projection.Rows
		tt.Frame()
		multiple := a.text("Recorded input requests in 2 child branches", "子 2 件の配下で入力要求を記録")
		label := a.text(("Input requests" + testSeparator(a.Japanese) + "2 branches"), "入力要求・子 2 件")
		if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, children); !ok || disclosure.Expanded || disclosure.Description != multiple || !tt.HasText(label) {
			t.Fatal("collapsed group did not distinguish requests across children", disclosure)
		}
		if err := tt.Click(children); err != nil {
			t.Fatal(err)
		}
		nested := implementation.Name + " / " + a.text("Subagents (1)", "サブエージェント（1 件）")
		description := a.text(("Regression review" + testSeparator(a.Japanese) + "Recorded input request"), "回帰確認・入力要求の記録")
		if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, nested); !ok || disclosure.Expanded || disclosure.Description != description {
			t.Fatal("nested section did not name its own branch", disclosure)
		}
	}
}

func TestActivityGroupedMixedResultsStayUnknown(t *testing.T) {
	zero := 0
	for _, results := range [][]*activity.Result{{{ExitCode: &zero}, nil}, {nil, {ExitCode: &zero}}} {
		a := NewActivityPreview(false)
		batch := activityDemoBatches("repair", false)[0]
		batch.Events = batch.Events[:2]
		for index := range batch.Events {
			batch.Events[index].Result = results[index]
		}
		projection, err := activity.Project(batch.Session.Ref, batch)
		if err != nil {
			t.Fatal(err)
		}
		if len(projection.Rows) != 1 || projection.Rows[0].Count != 2 || projection.Rows[0].Result != nil {
			t.Fatal("group retained an individual action result", projection)
		}
		if a.resultLabel(projection.Rows[0]) != "Outcome unknown" || a.summary(projection) != "Outcome unknown" {
			t.Fatal("grouped latest representation claimed a command result")
		}
		for index, event := range projection.Rows[0].Events {
			if (event.Result == nil) != (results[index] == nil) {
				t.Fatal("member result was not preserved", index)
			}
		}
	}
}
