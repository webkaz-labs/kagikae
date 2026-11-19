package overview

import (
	"fmt"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func activityDemoBatches(scenario string, japanese bool) []activity.Batch {
	tr := func(en, ja string) string {
		if japanese {
			return ja
		}
		return en
	}
	base := time.Date(2026, 11, 17, 14, 30, 0, 0, time.FixedZone("JST", 9*60*60))
	root := activity.SessionRef{Source: "fictional", Kind: "thread", ID: "parent"}
	makeBatch := func(ref activity.SessionRef, tool, name string, parent *activity.SessionRef) activity.Batch {
		return activity.Batch{Session: activity.Session{Ref: ref, Tool: tool, Name: name, Parent: parent}, Availability: activity.Available, ObservedAt: base.Add(4 * time.Minute)}
	}
	batch := makeBatch(root, "codex", tr("Parent session / Input validation", "親セッション / 入力検証"), nil)
	event := func(id string, kind activity.Kind, operation activity.Operation, phase activity.Phase, label string, minute int) activity.Event {
		original := base.Add(time.Duration(minute) * time.Minute)
		actionID := id
		if kind != activity.Action {
			actionID = ""
		}
		return activity.Event{ID: id, Kind: kind, ObservedAt: original.Add(2 * time.Second), OccurredAt: &original, ActionID: actionID, ActorRef: "parent-actor", TurnID: "turn-1", Operation: operation, Phase: phase, Label: label}
	}
	if scenario == "claude-saved" {
		parent := claudeSavedExample(japanese)
		child := func(parent activity.SessionRef, id, name string, record activity.Event) activity.Batch {
			ref := activity.SessionRef{Source: "fictional", Kind: "agent", ID: id}
			b := makeBatch(ref, "claude", name, &parent)
			record.ActorRef = id
			b.Events = []activity.Event{record}
			return b
		}
		research := child(parent.Session.Ref, "saved-research", tr("Requirements", "仕様調査"),
			event("report", activity.AgentReport, "", "", tr("Checked input requirements", "入力条件を確認"), 2))
		boundaries := child(parent.Session.Ref, "saved-boundaries", tr("Boundary cases", "境界値の確認"),
			event("read", activity.Action, activity.Read, activity.Started, "internal/input_test.go", 3))
		verification := child(research.Session.Ref, "saved-verification", tr("Fixture check", "入力例の確認"),
			event("read", activity.Action, activity.Read, activity.Finished, "internal/examples.go", 2))
		return []activity.Batch{parent, research, boundaries, verification}
	}
	if scenario == "claude-state" {
		ref := activity.SessionRef{Source: "fictional", Kind: "session", ID: demoClaudeSessionID}
		claude := makeBatch(ref, "claude", tr("side-project / Input validation", "side-project / 入力検証"), nil)
		labels := map[string]string{
			"busy": tr("Running", "実行中"), "waiting": tr("Waiting for input", "入力待ち"), "idle": tr("Idle", "待機中"),
		}
		for i, status := range demoClaudeProcessStates {
			report := demoClaudeSessions(demoClaudeObservedAt(i), status)
			var observedStatus string
			for _, row := range report.Rows {
				if row.SessionID == ref.ID && row.Kind == "interactive" {
					observedStatus = row.ProcessStatus
					break
				}
			}
			if observedStatus != status {
				claude.Availability = activity.Unavailable
				claude.Events = nil
				break
			}
			claude.Events = append(claude.Events, activity.Event{
				ID: fmt.Sprintf("state-%d", i), Kind: activity.SessionState, ObservedAt: report.ObservedAt, Label: labels[status],
			})
		}
		return []activity.Batch{claude}
	}
	if scenario == "empty" {
		return []activity.Batch{batch}
	}
	if scenario == "unavailable" {
		batch.Availability = activity.Unavailable
		return []activity.Batch{batch}
	}
	if scenario == "gap" {
		batch.Availability = activity.Partial
		batch.Events = []activity.Event{event("read-1", activity.Action, activity.Read, activity.Finished, "internal/input.go", 0), event("gap-1", activity.Gap, "", "", tr("Source unavailable between observations", "観測の間に取得元が利用できませんでした"), 1)}
		for i, phase := range []activity.Phase{activity.Started, activity.Updated, activity.Updated} {
			e := event(fmt.Sprintf("command-%d", i), activity.Action, activity.Command, phase, "go test ./internal/input/...", 3)
			e.ActionID = "background-command"
			e.OccurredAt = nil
			e.ObservedAt = e.ObservedAt.Add(time.Duration(i) * time.Second)
			batch.Events = append(batch.Events, e)
		}
		return []activity.Batch{batch}
	}
	for i, name := range []string{"README.md", "go.mod", "internal/input.go", "internal/input_test.go", "internal/parse.go", "internal/rules.go", "internal/errors.go", "internal/format.go"} {
		batch.Events = append(batch.Events, event(fmt.Sprintf("read-%d", i), activity.Action, activity.Read, activity.Finished, name, 0))
	}
	batch.Events = append(batch.Events, event("edit-1", activity.Action, activity.Edit, activity.Finished, "internal/input.go", 1))
	exit := 1
	if scenario == "review" {
		exit = 0
	}
	test := event("test", activity.Action, activity.Command, activity.Finished, tr("Related tests: go test ./internal/input/...", "関連テスト: go test ./internal/input/..."), 2)
	test.Result = &activity.Result{ExitCode: &exit}
	batch.Events = append(batch.Events, test)
	if scenario == "review" {
		batch.Events = append(batch.Events, event("review-report", activity.AgentReport, "", "", tr("Review is ongoing", "レビューを進めています"), 3))
		return []activity.Batch{batch}
	}
	batch.Events = append(batch.Events, event("correction", activity.Action, activity.Edit, activity.Started, "internal/input.go", 3))
	if scenario == "repair" {
		return []activity.Batch{batch}
	}
	research := makeBatch(activity.SessionRef{Source: "fictional", Kind: "thread", ID: "research"}, "claude", tr("Research", "調査"), &root)
	e := event("research-read", activity.Action, activity.Read, activity.Finished, "internal/rules.go", 1)
	e.ActorRef = "research-actor"
	research.Events = append(research.Events, e)
	e = event("input-request", activity.InputRequest, "", "", tr("Choose whether empty input is accepted", "空欄を許可するか選んでください"), 2)
	e.ActorRef = "research-actor"
	research.Events = append(research.Events, e)
	implementation := makeBatch(activity.SessionRef{Source: "fictional", Kind: "thread", ID: "implementation"}, "codex", tr("Implementation", "実装"), &root)
	e = event("fixture-edit", activity.Action, activity.Edit, activity.Finished, "internal/input_test.go", 1)
	e.ActorRef = "implementation-actor"
	implementation.Events = append(implementation.Events, e)
	e = event("fixture-report", activity.AgentReport, "", "", tr("Input fixtures are prepared", "入力例の準備を終えました"), 2)
	e.ActorRef = "implementation-actor"
	implementation.Events = append(implementation.Events, e)
	return []activity.Batch{batch, research, implementation}
}
