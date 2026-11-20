package overview

import (
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
)

const claudeSavedExampleJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:29:00+09:00","requestId":"req_delegate","message":{"content":[{"type":"tool_use","id":"toolu_example_delegate","name":"Agent","input":{}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:29:01+09:00","toolUseResult":{"status":"async_launched","agentId":"` + claudeSavedChildID + `"},"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_delegate","content":"fixture launch response"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:29:06+09:00","requestId":"req_research","message":{"content":[{"type":"tool_use","id":"toolu_example_research","name":"Agent","input":{}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:29:07+09:00","toolUseResult":{"status":"async_launched","agentId":"` + claudeSavedResearchID + `"},"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_research","content":"fixture research launch"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","timestamp":"2026-11-17T14:30:00+09:00","requestId":"req_read","message":{"content":[{"type":"tool_use","id":"toolu_example_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/input.go"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:30:01+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_read","content":"fixture file body"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:31:00+09:00","requestId":"req_edit","message":{"content":[{"type":"tool_use","id":"toolu_example_edit","name":"Edit","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/input.go","new_string":"fixture edit body"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:31:01+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_edit","content":"fixture edit output"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:32:00+09:00","requestId":"req_command","message":{"content":[{"type":"tool_use","id":"toolu_example_command","name":"Bash","input":{"command":"fixture command body"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","timestamp":"2026-11-17T14:32:02+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_command","is_error":true,"content":"fixture error output"}]}}
`

const (
	claudeSavedChildID              = "a123fixture"
	claudeSavedGrandchildID         = "a456fixture"
	claudeSavedResearchID           = "a789fixture"
	claudeSavedResearchGrandchildID = "a246fixture"
)

const claudeSavedChildExampleJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedChildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:02+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_child_delegate","name":"Agent","input":{}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedChildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:03+09:00","toolUseResult":{"status":"async_launched","agentId":"` + claudeSavedGrandchildID + `"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_child_delegate","content":"fixture nested launch"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedChildID + `","isSidechain":true,"timestamp":"2026-11-17T14:33:00+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_child_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/input_test.go"}}]}}
`

const claudeSavedGrandchildExampleJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedGrandchildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:04+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_nested_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/cases.go"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedGrandchildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:05+09:00","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_nested_read","content":"fixture nested read"}]}}
`

const claudeSavedResearchJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedResearchID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:08+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_research_delegate","name":"Agent","input":{}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedResearchID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:09+09:00","toolUseResult":{"status":"async_launched","agentId":"` + claudeSavedResearchGrandchildID + `"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_research_delegate","content":"fixture examples launch"}]}}
{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedResearchID + `","isSidechain":true,"timestamp":"2026-11-17T14:32:04+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_research_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/requirements.go"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedResearchID + `","isSidechain":true,"timestamp":"2026-11-17T14:32:05+09:00","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_research_read","content":"fixture requirements read"}]}}
`

const claudeSavedResearchGrandchildJSONL = `{"type":"assistant","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedResearchGrandchildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:10+09:00","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_examples_read","name":"Read","input":{"file_path":"` + demoClaudeSessionCWD + `/internal/examples.go"}}]}}
{"type":"user","sessionId":"` + demoClaudeSessionID + `","cwd":"` + demoClaudeSessionCWD + `","agentId":"` + claudeSavedResearchGrandchildID + `","isSidechain":true,"timestamp":"2026-11-17T14:29:11+09:00","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_examples_read","content":"fixture examples read"}]}}
`

func claudeSavedExample(japanese bool) activity.Batch {
	observedAt := time.Date(2026, 11, 17, 5, 34, 0, 0, time.UTC)
	batch, err := claudeactivity.ProjectSelected(claudeSavedExampleJSONL, demoClaudeSessionID, demoClaudeSessionCWD, observedAt)
	if err != nil {
		return activity.Batch{}
	}
	batch.Session.Name = demoClaudeSessionName(japanese)
	return batch
}

func claudeSavedFixtureBatches(parent activity.Batch, japanese bool) []activity.Batch {
	return projectClaudeSavedBranches(parent, japanese, claudeSavedBranches())
}

type claudeSavedBranch struct {
	direct, nested         claudeactivity.ChildFixture
	directName, nestedName [2]string
}

func claudeSavedBranches() [2]claudeSavedBranch {
	return [2]claudeSavedBranch{
		{
			direct:     claudeactivity.ChildFixture{AgentID: claudeSavedResearchID, Transcript: claudeSavedResearchJSONL},
			nested:     claudeactivity.ChildFixture{AgentID: claudeSavedResearchGrandchildID, Transcript: claudeSavedResearchGrandchildJSONL},
			directName: [2]string{"Requirements", "仕様調査"},
			nestedName: [2]string{"Fixture check", "入力例の確認"},
		},
		{
			direct:     claudeactivity.ChildFixture{AgentID: claudeSavedChildID, Transcript: claudeSavedChildExampleJSONL},
			nested:     claudeactivity.ChildFixture{AgentID: claudeSavedGrandchildID, Transcript: claudeSavedGrandchildExampleJSONL},
			directName: [2]string{"Boundary cases", "境界値の確認"},
			nestedName: [2]string{"Regression cases", "回帰ケースの確認"},
		},
	}
}

func projectClaudeSavedBranches(parent activity.Batch, japanese bool, branches [2]claudeSavedBranch) []activity.Batch {
	batches := []activity.Batch{parent}
	if parent.Availability == activity.Unavailable || parent.Session.Ref.ID == "" {
		return batches
	}
	tr := (&ActivityPreview{Japanese: japanese}).text
	for i, branch := range branches {
		direct, nested, err := claudeactivity.ProjectNestedChild(claudeSavedExampleJSONL, branch.direct, branch.nested,
			demoClaudeSessionID, demoClaudeSessionCWD, parent.ObservedAt, branches[1-i].direct)
		if err != nil || direct.Session.Parent == nil || *direct.Session.Parent != parent.Session.Ref {
			continue
		}
		direct.Session.Name = tr(branch.directName[0], branch.directName[1])
		batches = append(batches, direct)
		if nested.Session.Parent != nil {
			nested.Session.Name = tr(branch.nestedName[0], branch.nestedName[1])
			batches = append(batches, nested)
		}
	}
	return batches
}
