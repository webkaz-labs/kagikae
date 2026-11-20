package claudeactivity

import (
	"encoding/json"
	"fmt"
	"slices"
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

func TestProjectNestedChild(t *testing.T) {
	t.Parallel()
	const grandchildID = "a456fixture"
	row := func(role, actor, extra, content string) string {
		scope := `,"cwd":"` + cwdMain + `"`
		if actor != "" {
			scope += `,"agentId":"` + actor + `","isSidechain":true`
		}
		return fixtureRecord(role, sessionMain, scope+extra, content)
	}
	launch := func(actor, target, tool string) string {
		return row("assistant", actor, "", fixtureUse(tool, "Agent", "{}")) +
			row("user", actor, `,"toolUseResult":{"status":"async_launched","agentId":"`+target+`"}`, fixtureResult(tool, ""))
	}
	read := func(actor, file string) string {
		return row("assistant", actor, "", fixtureUse("toolu_read", "Read", fmt.Sprintf(`{"file_path":%q}`, cwdMain+"/"+file))) +
			row("user", actor, "", fixtureResult("toolu_read", ""))
	}
	root := launch("", childFixtureID, "toolu_launch")
	middle := launch(childFixtureID, grandchildID, "toolu_launch")
	leafRead := read(grandchildID, "leaf.txt")
	cases := []struct {
		name, root, middle, leaf string
		linked, history          bool
	}{
		{"independent records at each depth", root, middle, leafRead, true, true},
		{"competing direct launch", root + launch("", grandchildID, "toolu_other"), middle, leafRead, false, false},
		{"disputed direct launch", root + row("user", "", `,"toolUseResult":{"status":"async_launched","agentId":"`+grandchildID+`"}`, `{}`), middle, leafRead, false, false},
		{"missing middle launch", root, "", leafRead, false, false},
		{"incorrect middle actor", root, launch("unrelated", grandchildID, "toolu_launch"), leafRead, false, false},
		{"wrong leaf transcript", root, middle, strings.ReplaceAll(leafRead, grandchildID, "unrelated"), true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			direct, leaf, err := ProjectNestedChild(tc.root,
				ChildFixture{AgentID: childFixtureID, Transcript: tc.middle},
				ChildFixture{AgentID: grandchildID, Transcript: tc.leaf}, sessionMain, cwdMain, observedAt)
			if err != nil || direct.Session.Parent == nil || direct.Session.Parent.ID != sessionMain ||
				(leaf.Session.Parent != nil) != tc.linked {
				t.Fatalf("unexpected chain: direct=%+v leaf=%+v err=%v", direct.Session, leaf.Session, err)
			}
			if tc.linked && (*leaf.Session.Parent != direct.Session.Ref || leaf.Session.Ref == direct.Session.Ref) {
				t.Fatal("grandchild was not bound to its own spawner")
			}
			if !tc.history {
				if len(leaf.Events) != 0 {
					t.Fatal("an unavailable grandchild produced events")
				}
				return
			}
			p, err := activity.Project(leaf.Session.Ref, leaf)
			if err != nil || len(p.Rows) != 2 || p.Rows[0].Label != "leaf.txt" || p.Rows[0].Phase != activity.Finished {
				t.Fatal("grandchild did not retain its own read and result", err)
			}
			raw, err := json.Marshal(leaf)
			if err != nil || strings.Contains(string(raw), childFixtureID) || strings.Contains(string(raw), grandchildID) {
				t.Fatal("a provider actor identifier escaped projection")
			}
		})
	}

	const siblingID = "a789sibling"
	const quietSiblingID = "a124quiet"
	parallelRoot := root + launch("", siblingID, "toolu_sibling")
	var crowdedRoot strings.Builder
	crowdedRoot.WriteString(root)
	for i := range activity.MaxEvents - 3 {
		crowdedRoot.WriteString(row("assistant", "", "", fixtureUse(fmt.Sprintf("toolu_root_read_%d", i), "Read", "{}")))
	}
	crowdedRoot.WriteString(launch("", siblingID, "toolu_sibling"))
	first := ChildFixture{AgentID: childFixtureID, Transcript: read(childFixtureID, "first.txt") + middle}
	second := ChildFixture{AgentID: siblingID, Transcript: read(siblingID, "second.txt") + launch(siblingID, grandchildID, "toolu_leaf")}
	unrelated := ChildFixture{AgentID: siblingID, Transcript: launch(siblingID, "unrelated", "toolu_leaf")}
	incomplete := ChildFixture{AgentID: siblingID, Transcript: strings.TrimSuffix(unrelated.Transcript, "\n")}
	quiet := ChildFixture{AgentID: quietSiblingID, Transcript: read(quietSiblingID, "other.txt")}
	grandchild := ChildFixture{AgentID: grandchildID, Transcript: leafRead}
	for _, tc := range []struct {
		name, root, directRead string
		selected               ChildFixture
		siblings               []ChildFixture
		linked                 bool
	}{
		{"first sibling's competing claim", parallelRoot, "first.txt", first, []ChildFixture{second}, false},
		{"second sibling's competing claim", parallelRoot, "second.txt", second, []ChildFixture{first}, false},
		{"verified sibling delegates to another actor", parallelRoot, "first.txt", first, []ChildFixture{unrelated}, true},
		{"verified sibling transcript is incomplete", parallelRoot, "first.txt", first, []ChildFixture{incomplete}, false},
		{"supplied actor with no root launch", root, "first.txt", first, []ChildFixture{second}, true},
		{"root also launches the selected grandchild as a sibling", root + launch("", grandchildID, "toolu_root_leaf"), "first.txt", first, []ChildFixture{grandchild}, false},
		{"root sibling launch falls beyond displayed actions", crowdedRoot.String(), "first.txt", first, []ChildFixture{second}, false},
		{"later sibling claims the selected grandchild", parallelRoot + launch("", quietSiblingID, "toolu_quiet"), "first.txt", first, []ChildFixture{quiet, second}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direct, leaf, err := ProjectNestedChild(tc.root, tc.selected, grandchild, sessionMain, cwdMain, observedAt, tc.siblings...)
			if err != nil || direct.Session.Parent == nil || direct.Session.Parent.ID != sessionMain {
				t.Fatalf("selected sibling lost its parent: %+v, %v", direct.Session, err)
			}
			projected, err := activity.Project(direct.Session.Ref, direct)
			var reads []string
			for _, row := range projected.Rows {
				if row.Operation == activity.Read && row.Phase == activity.Finished {
					reads = append(reads, row.Label)
				}
			}
			if err != nil || !slices.Equal(reads, []string{tc.directRead}) {
				t.Fatalf("selected sibling lost its own read: %+v, %v", projected.Rows, err)
			}
			if !tc.linked {
				if leaf.Session.Parent != nil || leaf.Session.Ref.ID != "" || len(leaf.Events) != 0 {
					t.Fatal("competing sibling claims produced a grandchild link or history")
				}
				return
			}
			if leaf.Session.Parent == nil || *leaf.Session.Parent != direct.Session.Ref {
				t.Fatal("an unrelated claim suppressed the verified grandchild link")
			}
		})
	}
}
