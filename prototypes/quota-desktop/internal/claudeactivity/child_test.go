package claudeactivity

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const childFixtureID = "a123fixture"

func TestProjectDirectChild(t *testing.T) {
	t.Parallel()
	launch := func(id string) string {
		return fixtureRecord("assistant", sessionMain, "", fixtureUse(id, "Agent", "{}")) +
			fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":"async_launched","agentId":"`+childFixtureID+`"}`, fixtureResult(id, ""))
	}
	bind := func(input string) string {
		return strings.ReplaceAll(input, `"message":`, `"cwd":"`+cwdMain+`","message":`)
	}
	parent := bind(launch("toolu_parent"))
	childRow := func(role, content string) string {
		return bind(fixtureRecord(role, sessionMain, `,"agentId":"`+childFixtureID+`","isSidechain":true`, content))
	}
	read := childRow("assistant", fixtureUse("toolu_read", "Read", `{"file_path":"`+cwdMain+`/fixture.txt"}`))
	reply := childRow("user", fixtureResult("toolu_read", ""))
	trace := strings.Replace(reply, `"type":"user"`, `"type":"api-request-blob"`, 1)
	trace = strings.Replace(trace, `"cwd":"`+cwdMain+`",`, "", 1)
	trace = strings.Replace(trace, `,"isSidechain":true`, "", 1)
	var crowded strings.Builder
	crowded.WriteString(launch("toolu_parent"))
	for i := 0; i < activity.MaxEvents-3; i++ {
		crowded.WriteString(fixtureRecord("assistant", sessionMain, "", fixtureUse(fmt.Sprintf("toolu_filler_%d", i), "Read", "{}")))
	}
	full := bind(crowded.String())
	crowded.WriteString(launch("toolu_other"))
	disputed := bind(launch("toolu_other") + fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_other", "Read", "{}")))
	foreignActor := strings.ReplaceAll(parent, `"sessionId":`, `"agentId":"another","sessionId":`)
	secondReply := fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":"async_launched","agentId":"`+childFixtureID+`"}`, fixtureResult("toolu_other", ""))
	disputedReply := bind(strings.ReplaceAll(launch("toolu_other"), childFixtureID, "another") + secondReply)
	cases := []struct {
		name, parent, child string
		linked, projected   bool
	}{
		{"trace does not duplicate child result", parent, read + reply + trace, true, true},
		{"missing launch", bind(fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_parent", "Agent", "{}"))), read + reply, false, false},
		{"parent request missing working directory", strings.Replace(parent, `"cwd":"`+cwdMain+`",`, "", 1), read + reply, false, false},
		{"duplicate launch", parent + bind(launch("toolu_other")), read + reply, false, false},
		{"disputed second launch request", parent + disputed, read + reply, false, false},
		{"disputed second launch response", parent + disputedReply, read + reply, false, false},
		{"launch attributed to another agent", foreignActor, read + reply, false, false},
		{"unique launch at display limit", full, read + reply, true, true},
		{"launch after display limit", bind(crowded.String()), read + reply, false, false},
		{"foreign child ID", parent, read + strings.ReplaceAll(reply, childFixtureID, "another"), true, false},
		{"foreign parent UUID", parent, read + strings.ReplaceAll(reply, sessionMain, sessionSide), true, false},
		{"different child working directory", parent, read + strings.ReplaceAll(reply, cwdMain, "/fixture/other"), true, false},
		{"unmarked sidechain", parent, read + strings.ReplaceAll(reply, `"isSidechain":true`, `"isSidechain":false`), true, false},
		{"partial final row", parent, read + strings.TrimSuffix(reply, "\n"), true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			batch, err := ProjectDirectChild(tc.parent, tc.child, sessionMain, cwdMain, childFixtureID, observedAt)
			if err != nil || (batch.Session.Parent != nil) != tc.linked {
				t.Fatalf("unexpected child binding: %+v, %v", batch.Session, err)
			}
			if !tc.linked {
				return
			}
			if batch.Session.Parent.ID != sessionMain || batch.Session.Ref.Kind != "agent" {
				t.Fatal("child lost its verified parent")
			}
			if !tc.projected {
				if batch.Availability != activity.Unavailable || len(batch.Events) != 0 {
					t.Fatal("a conflicting or incomplete child produced activity")
				}
				return
			}
			p, err := activity.Project(batch.Session.Ref, batch)
			if err != nil || p.Availability != activity.Partial || len(p.Rows) != 2 ||
				p.Rows[0].Phase != activity.Finished || p.Rows[0].Label != "fixture.txt" || p.Rows[1].Kind != activity.Gap {
				t.Fatal("child's own matching read and result were not projected", err)
			}
			raw, err := json.Marshal(batch)
			if err != nil || strings.Contains(string(raw), childFixtureID) || strings.Contains(string(raw), "toolu_read") ||
				strings.Contains(string(raw), cwdMain) || strings.Contains(string(raw), marker) {
				t.Fatal("source identifiers, path or payload escaped the projection")
			}
		})
	}
}
