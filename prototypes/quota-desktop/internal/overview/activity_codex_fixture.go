package overview

import (
	"encoding/json"
	"path"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const codexMetadataFixtureCWD = "/code/main-app"

const codexMetadataFixtureJSON = `[
	{"thread":{"id":"main-thread","parentThreadId":null,"cwd":"` + codexMetadataFixtureCWD + `","status":{"type":"active","activeFlags":["waitingOnUserInput"]},"preview":"fixture-preview-canary","name":"fixture-name-canary","title":"fixture-title-canary","turns":[]}},
	{"thread":{"id":"implementation-thread","parentThreadId":"main-thread","cwd":"` + codexMetadataFixtureCWD + `","status":{"type":"active","activeFlags":[]},"turns":[]}},
	{"thread":{"id":"review-thread","parentThreadId":"main-thread","cwd":"` + codexMetadataFixtureCWD + `","status":{"type":"idle"},"turns":[]}},
	{"thread":{"id":"tests-thread","parentThreadId":"implementation-thread","cwd":"` + codexMetadataFixtureCWD + `","status":{"type":"systemError"},"turns":[]}}
]`

func codexMetadataFixtureBatches(japanese bool) []activity.Batch {
	return projectCodexMetadataFixture(codexMetadataFixtureJSON, japanese)
}

func projectCodexMetadataFixture(raw string, japanese bool) []activity.Batch {
	var responses []struct {
		Thread struct {
			ID             string  `json:"id"`
			ParentThreadID *string `json:"parentThreadId"`
			CWD            string  `json:"cwd"`
			Status         struct {
				Type        string   `json:"type"`
				ActiveFlags []string `json:"activeFlags"`
			} `json:"status"`
		} `json:"thread"`
	}
	if json.Unmarshal([]byte(raw), &responses) != nil {
		return nil
	}
	roles := map[string][2]string{
		"main-thread":           {"Input validation", "入力検証"},
		"implementation-thread": {"Implementation", "実装"},
		"review-thread":         {"Review", "レビュー"},
		"tests-thread":          {"Tests", "テスト"},
	}
	language := 0
	if japanese {
		language = 1
	}
	observed := time.Date(2026, 11, 17, 5, 34, 0, 0, time.UTC)
	batches := make([]activity.Batch, 0, len(responses))
	for _, response := range responses {
		thread := response.Thread
		role, known := roles[thread.ID]
		if !known || thread.CWD != codexMetadataFixtureCWD {
			return nil
		}
		ref := activity.SessionRef{Source: "fictional", Kind: "thread", ID: thread.ID}
		var parent *activity.SessionRef
		if thread.ParentThreadID != nil {
			parentRef := ref
			parentRef.ID = *thread.ParentThreadID
			parent = &parentRef
		}
		name := role[language]
		if thread.ID == "main-thread" {
			name = path.Base(thread.CWD) + " / " + name
		}
		label := messages[codexMetadataFixtureStatusKey(thread.Status.Type, thread.Status.ActiveFlags)][language]
		batches = append(batches, activity.Batch{
			Session:      activity.Session{Ref: ref, Parent: parent, Tool: "codex", Name: name},
			Availability: activity.Available,
			ObservedAt:   observed,
			Events:       []activity.Event{{ID: "state", Kind: activity.SessionState, ObservedAt: observed, Label: label}},
		})
	}
	return batches
}

func codexMetadataFixtureStatusKey(status string, flags []string) string {
	switch status {
	case "active":
		if len(flags) == 0 {
			return "sessionStatus:active"
		}
		if len(flags) == 1 {
			switch flags[0] {
			case "waitingOnUserInput":
				return "sessionFlag:waiting_on_user_input"
			case "waitingOnApproval":
				return "sessionFlag:waiting_on_approval"
			}
		}
	case "idle":
		return "sessionStatus:idle"
	case "systemError":
		return "sessionStatus:system_error"
	case "notLoaded":
		return "sessionStatus:not_loaded"
	}
	return "sessionStatus:unknown"
}
