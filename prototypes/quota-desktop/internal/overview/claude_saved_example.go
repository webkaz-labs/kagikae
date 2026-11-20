package overview

import (
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
)

const claudeSavedExampleJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:29:00+09:00","requestId":"req_delegate","message":{"content":[{"type":"tool_use","id":"toolu_example_delegate","name":"Agent","input":{}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:29:01+09:00","toolUseResult":{"status":"async_launched","agentId":"` + claudeSavedChildID + `"},"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_delegate","content":"fixture launch response"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:30:00+09:00","requestId":"req_read","message":{"content":[{"type":"tool_use","id":"toolu_example_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/input.go"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:30:01+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_read","content":"fixture file body"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:31:00+09:00","requestId":"req_edit","message":{"content":[{"type":"tool_use","id":"toolu_example_edit","name":"Edit","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/input.go","new_string":"fixture edit body"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:31:01+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_edit","content":"fixture edit output"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:32:00+09:00","requestId":"req_command","message":{"content":[{"type":"tool_use","id":"toolu_example_command","name":"Bash","input":{"command":"fixture command body"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:32:02+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_command","is_error":true,"content":"fixture error output"}]}}
`

const (
	claudeSavedChildID      = "a123fixture"
	claudeSavedGrandchildID = "a456fixture"
)

const claudeSavedChildExampleJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedChildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:02+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_child_delegate","name":"Agent","input":{}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedChildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:03+09:00","toolUseResult":{"status":"async_launched","agentId":"` + claudeSavedGrandchildID + `"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_child_delegate","content":"fixture nested launch"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedChildID + `","isSidechain":true,"timestamp":"2026-11-17T14:33:00+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_child_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/input_test.go"}}]}}
`

const claudeSavedGrandchildExampleJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedGrandchildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:04+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_nested_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/cases.go"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedGrandchildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:05+09:00","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_nested_read","content":"fixture nested read"}]}}
`

func claudeSavedExample(japanese bool) activity.Batch {
	observedAt := time.Date(2026, 11, 17, 5, 34, 0, 0, time.UTC)
	batch, err := claudeactivity.ProjectSelected(claudeSavedExampleJSONL, demoClaudeSessionID, demoClaudeSessionCWD, observedAt)
	if err != nil {
		return activity.Batch{}
	}
	batch.Session.Name = "side-project / Input validation"
	if japanese {
		batch.Session.Name = "side-project / 入力検証"
	}
	return batch
}

func claudeSavedFixtureBatches(parent activity.Batch, japanese bool) []activity.Batch {
	if parent.Availability == activity.Unavailable || parent.Session.Ref.ID == "" {
		return []activity.Batch{parent}
	}
	tr := (&ActivityPreview{Japanese: japanese}).text
	child := func(ref activity.SessionRef, id, name string, record activity.Event, minutesBefore int) activity.Batch {
		at := parent.ObservedAt.Add(-time.Duration(minutesBefore) * time.Minute)
		record.ActorRef, record.TurnID = id, "turn-1"
		record.OccurredAt, record.ObservedAt = &at, at.Add(2*time.Second)
		return activity.Batch{
			Session:      activity.Session{Ref: activity.SessionRef{Source: "fictional", Kind: "agent", ID: id}, Tool: "claude", Name: name, Parent: &ref},
			Availability: activity.Available, ObservedAt: parent.ObservedAt, Events: []activity.Event{record},
		}
	}
	research := child(parent.Session.Ref, "saved-research", tr("Requirements", "仕様調査"),
		activity.Event{ID: "report", Kind: activity.AgentReport, Label: tr("Checked input requirements", "入力条件を確認")}, 2)
	verification := child(research.Session.Ref, "saved-verification", tr("Fixture check", "入力例の確認"),
		activity.Event{ID: "read", Kind: activity.Action, ActionID: "read", Operation: activity.Read, Phase: activity.Finished, Label: "internal/examples.go"}, 2)
	batches := []activity.Batch{parent, research}
	boundaries, nested, err := claudeactivity.ProjectNestedChild(claudeSavedExampleJSONL,
		claudeactivity.ChildFixture{AgentID: claudeSavedChildID, Transcript: claudeSavedChildExampleJSONL},
		claudeactivity.ChildFixture{AgentID: claudeSavedGrandchildID, Transcript: claudeSavedGrandchildExampleJSONL},
		demoClaudeSessionID, demoClaudeSessionCWD, parent.ObservedAt)
	if err == nil && boundaries.Session.Parent != nil && *boundaries.Session.Parent == parent.Session.Ref {
		boundaries.Session.Name = tr("Boundary cases", "境界値の確認")
		batches = append(batches, boundaries)
		if nested.Session.Parent != nil {
			nested.Session.Name = tr("Regression cases", "回帰ケースの確認")
			batches = append(batches, nested)
		}
	}
	return append(batches, verification)
}
