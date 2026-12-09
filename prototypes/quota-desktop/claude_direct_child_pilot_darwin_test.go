package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func directPilotLaunch(tool, actor, operation string, second int, intervening string) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":%q,"cwd":%q,"timestamp":"2026-11-21T02:02:%02dZ","message":{"role":"assistant","content":[{"type":"tool_use","id":%q,"name":%q,"input":{}}]}}
%s{"type":"user","sessionId":%q,"cwd":%q,"timestamp":"2026-11-21T02:02:%02dZ","toolUseResult":{"agentId":%q,"status":"async_launched"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":"LAUNCH_CANARY"}]}}
`, pilotParentID, pilotCWD, second, tool, operation, intervening, pilotParentID, pilotCWD, second+3, actor, tool)
}

func directPilotChild(actor string) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":%q,"cwd":%q,"agentId":%q,"isSidechain":true,"timestamp":"2026-11-21T02:03:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"READ_CANARY","name":"Read","input":{"file_path":"FILE_CANARY"}}]}}
{"type":"user","sessionId":%q,"cwd":%q,"agentId":%q,"isSidechain":true,"timestamp":"2026-11-21T02:03:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"READ_CANARY","content":"RESULT_CANARY"}]}}
`, pilotParentID, pilotCWD, actor, pilotParentID, pilotCWD, actor)
}

func TestClaudeDirectChildPilotStartRoute(t *testing.T) {
	t.Setenv("KAE_LANG", "en")
	const firstActor, secondActor = "FIRST_CANARY", "SECOND_CANARY"
	paddingRecord := `{"type":"system","padding":"` + strings.Repeat("x", 48<<10) + "\"}\n"
	padding := strings.Repeat(paddingRecord, (2<<20)/len(paddingRecord)+2)
	for _, tc := range []struct {
		name, prefix string
		available    bool
		conflict     bool
		aboveCap     bool
	}{
		{name: "selected child", available: true},
		{name: "selected child unavailable"},
		{name: "selected child from long parent", prefix: padding, available: true},
		{name: "parent exceeds delegation proof cap", prefix: strings.Repeat(padding, 4), aboveCap: true},
		{
			name: "competing launches before the parent display window", conflict: true,
			prefix: directPilotLaunch("EARLY_FIRST_CANARY", firstActor, "Agent", 1, "") +
				directPilotLaunch("EARLY_SECOND_CANARY", secondActor, "Task", 5, "") + padding,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "ROOT_CANARY")
			project := filepath.Join(root, "projects", pilotProject)
			subagents := filepath.Join(project, pilotParentID, "subagents")
			if err := os.MkdirAll(subagents, 0o700); err != nil {
				t.Fatal(err)
			}
			read := strings.NewReplacer("02:01:00.123456789Z", "02:02:06Z", "02:02:00Z", "02:02:07Z", "FILE_CANARY", "coordination").Replace(pilotTranscript(pilotParentID, "Read"))
			parent := tc.prefix + directPilotLaunch("FIRST_LAUNCH_CANARY", firstActor, "Agent", 1, "") +
				directPilotLaunch("SECOND_LAUNCH_CANARY", secondActor, "Task", 5, read)
			if err := os.WriteFile(filepath.Join(project, pilotParentID+".jsonl"), []byte(parent), 0o600); err != nil {
				t.Fatal(err)
			}
			descriptor := strings.Replace(pilotDescriptor(root, pilotParentID, pilotParentID), `{"observation":`, `{"project_label":"side-project","observation":`, 1)
			code := runPrototype("en", []string{"--claude-parent-pilot"}, strings.NewReader(descriptor), func(a *overview.App, _ func(string, string) string) error {
				var (
					parentTitle  = "Saved Claude activity"
					disclosure   = "Subagents"
					openFirst    = "Open saved activity for subagent 1"
					openSelected = "Open saved activity for subagent 2"
					childTitle   = "Subagent 2 · Saved activity"
					parentRecord = "Read, Recorded " + expectedPilotLocalTime(t, "2026-11-21T02:02:07Z") + ", Tool error recorded"
					childRecord  = "Read, Recorded " + expectedPilotLocalTime(t, "2026-11-21T02:03:02Z") + ", Response recorded"
				)
				callbacks := make(chan func(), 1)
				a.Publish = func(fn func()) { callbacks <- fn }
				view := ui.NewTester(a.ManagementView, 450, 650)
				publish := func() {
					t.Helper()
					select {
					case fn := <-callbacks:
						fn()
					case <-time.After(3 * time.Second):
						t.Fatal("saved projection remained pending")
					}
					view.Frame()
				}
				pilotClick(t, view, "Claude parent session")
				pilotClick(t, view, "Open saved activity")
				publish()
				if tc.prefix != "" && !tc.aboveCap {
					publish() // The long read also publishes its recent rows.
				}
				var (
					delegation    = "Subagent delegation, Recorded "
					firstLaunch   = delegation + expectedPilotLocalTime(t, "2026-11-21T02:02:04Z") + ", Launch recorded · Outcome unknown"
					firstRequest  = "Request recorded " + expectedPilotLocalTime(t, "2026-11-21T02:02:01Z")
					secondRequest = delegation + expectedPilotLocalTime(t, "2026-11-21T02:02:05Z") + ", Request recorded"
					secondLaunch  = delegation + expectedPilotLocalTime(t, "2026-11-21T02:02:08Z") + ", Launch recorded · Outcome unknown"
				)
				merged, mergedOK := view.AccessByRole(ui.RoleGroup, firstLaunch)
				_, duplicatedRequest := view.AccessByRole(ui.RoleGroup, delegation+expectedPilotLocalTime(t, "2026-11-21T02:02:01Z")+", Request recorded")
				request, requestOK := view.AccessByRole(ui.RoleGroup, secondRequest)
				intervening, readOK := view.AccessByRole(ui.RoleGroup, parentRecord)
				launch, launchOK := view.AccessByRole(ui.RoleGroup, secondLaunch)
				if !mergedOK || merged.Description != firstRequest || duplicatedRequest || !requestOK || !readOK || !launchOK ||
					!(merged.Bounds.Y < request.Bounds.Y && request.Bounds.Y < intervening.Bounds.Y && intervening.Bounds.Y < launch.Bounds.Y) {
					t.Fatal("saved activity did not combine adjacent delegation records and preserve intervening operations", view.Texts())
				}
				linked, ok := view.AccessByRole(ui.RoleDisclosure, disclosure)
				limit, limited := view.AccessByRole(ui.RoleStatus, "Subagent links unverified")
				if limited != tc.aboveCap || limited && limit.Description != "The parent record exceeds the read limit for verifying links." {
					t.Fatal("wrong reason for missing subagent links")
				}
				if tc.conflict || tc.aboveCap {
					if _, parentVisible := view.AccessByRole(ui.RoleGroup, parentRecord); !parentVisible || ok {
						t.Fatal("an out-of-window competing claim hid the parent or disclosed children")
					}
					assertPilotPrivate(t, view)
					return nil
				}
				if !ok || linked.Expanded || view.HasText(openSelected) {
					t.Fatal("verified child link section should start collapsed")
				}
				pilotClick(t, view, disclosure)
				if _, ok := view.AccessByRole(ui.RoleButton, openSelected); !ok || len(callbacks) != 0 {
					t.Fatal("disclosure did not reveal the numbered action or initiated acquisition")
				}
				// A different actor already exists. The chosen file appears only after disclosure.
				if err := os.WriteFile(filepath.Join(subagents, "agent-"+firstActor+".jsonl"), []byte(directPilotChild(firstActor)), 0o600); err != nil {
					t.Fatal(err)
				}
				if tc.available {
					if err := os.WriteFile(filepath.Join(subagents, "agent-"+secondActor+".jsonl"), []byte(directPilotChild(secondActor)), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				pilotClick(t, view, openSelected)
				publish()
				_, childVisible := view.AccessByRole(ui.RoleGroup, childRecord)
				_, parentVisible := view.AccessByRole(ui.RoleGroup, parentRecord)
				if !view.HasText(childTitle) || !view.HasText("side-project") || view.HasText(pilotCWD) ||
					view.HasText("Herdr observation") || parentVisible ||
					childVisible != tc.available || view.HasText("Saved activity unavailable") == tc.available {
					t.Fatal("wrong child activity, availability or parent provenance")
				}
				assertPilotPrivate(t, view)
				pilotClick(t, view, "Back to parent saved activity")
				linked, ok = view.AccessByRole(ui.RoleDisclosure, disclosure)
				_, parentVisible = view.AccessByRole(ui.RoleGroup, parentRecord)
				if !ok || !linked.Focused || !parentVisible || !view.HasText(parentTitle) || !view.HasText("Herdr observation") ||
					!view.HasText("Subagent read used") ||
					view.HasText(openFirst) || view.HasText(openSelected) || len(callbacks) != 0 {
					t.Fatal("Back lost the parent or restored the consumed trial actions")
				}
				pilotClick(t, view, "Back to Claude sessions")
				pilotClick(t, view, "Open saved activity")
				publish()
				if view.HasText(disclosure) {
					t.Fatal("reopening the parent restored a consumed child trial")
				}
				return nil
			})
			if code != 0 {
				t.Fatalf("selected route exited %d", code)
			}
		})
	}
}
