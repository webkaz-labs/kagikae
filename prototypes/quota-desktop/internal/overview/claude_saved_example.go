package overview

import (
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
)

const claudeSavedExampleID = "19bd6470-1727-43e1-b58b-a0c1a1c563a1"

const claudeSavedExampleJSONL = `{"type":"assistant","sessionId":"19bd6470-1727-43e1-b58b-a0c1a1c563a1","timestamp":"2026-11-17T14:30:00+09:00","requestId":"req_read","message":{"content":[{"type":"tool_use","id":"toolu_example_read","name":"Read","input":{"file_path":"/example/side-project/internal/input.go"}}]}}
{"type":"user","sessionId":"19bd6470-1727-43e1-b58b-a0c1a1c563a1","timestamp":"2026-11-17T14:30:01+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_read","content":"fixture file body"}]}}
{"type":"assistant","sessionId":"19bd6470-1727-43e1-b58b-a0c1a1c563a1","timestamp":"2026-11-17T14:31:00+09:00","requestId":"req_edit","message":{"content":[{"type":"tool_use","id":"toolu_example_edit","name":"Edit","input":{"file_path":"/example/side-project/internal/input.go","new_string":"fixture edit body"}}]}}
{"type":"user","sessionId":"19bd6470-1727-43e1-b58b-a0c1a1c563a1","timestamp":"2026-11-17T14:31:01+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_edit","content":"fixture edit output"}]}}
{"type":"assistant","sessionId":"19bd6470-1727-43e1-b58b-a0c1a1c563a1","timestamp":"2026-11-17T14:32:00+09:00","requestId":"req_command","message":{"content":[{"type":"tool_use","id":"toolu_example_command","name":"Bash","input":{"command":"fixture command body"}}]}}
{"type":"user","sessionId":"19bd6470-1727-43e1-b58b-a0c1a1c563a1","timestamp":"2026-11-17T14:32:02+09:00","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_example_command","is_error":true,"content":"fixture error output"}]}}
`

func claudeSavedExample(japanese bool) activity.Batch {
	observedAt := time.Date(2026, 11, 17, 5, 34, 0, 0, time.UTC)
	batch, err := claudeactivity.Project(strings.NewReader(claudeSavedExampleJSONL), claudeSavedExampleID, "/example/side-project", observedAt)
	if err != nil {
		return activity.Batch{}
	}
	batch.Session.Name = "side-project / Input validation"
	if japanese {
		batch.Session.Name = "side-project / 入力検証"
	}
	return batch
}
