package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func TestClaudeStatuslineBindingOpensOnlyExactProject(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	launch := overview.ClaudeParentObservation{
		Source: "herdr", Status: "busy", ObservedAt: time.Date(2026, 11, 22, 4, 0, 0, 0, time.UTC),
		FileSelection: claudeactivity.FileSelection{
			ConfigRoot: root, ProjectComponent: "overridden-project", SessionID: pilotParentID, LaunchCWD: pilotCWD,
		},
	}
	paths := map[string]string{}
	for component, tool := range map[string]string{launch.ProjectComponent: "Bash", "other-project": "Edit"} {
		dir := filepath.Join(root, "projects", component)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, launch.SessionID+".jsonl")
		if err := os.WriteFile(path, []byte(pilotTranscript(launch.SessionID, tool)), 0o600); err != nil {
			t.Fatal(err)
		}
		paths[component] = path
	}
	callback, err := json.Marshal(map[string]any{
		"session_id":      launch.SessionID,
		"workspace":       map[string]string{"project_dir": launch.LaunchCWD},
		"transcript_path": paths[launch.ProjectComponent],
	})
	if err != nil {
		t.Fatal(err)
	}
	good := string(callback)
	descriptor := func(input string) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"observation": launch, "binding": json.RawMessage(input)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, tc := range []struct {
		name, input string
		bound       bool
	}{
		{"bound override", good, true},
		{"same UUID in a different project", strings.Replace(good, launch.ProjectComponent, "other-project", 1), false},
		{"different configuration root", strings.Replace(good, paths[launch.ProjectComponent], filepath.Join(root, "different", "projects", launch.ProjectComponent, launch.SessionID+".jsonl"), 1), false},
		{"other UUID", strings.Replace(good, `"session_id":"`+launch.SessionID+`"`, `"session_id":"`+pilotSiblingID+`"`, 1), false},
		{"other launch directory", strings.Replace(good, launch.LaunchCWD, "/fixture/other-app", 1), false},
		{"noncanonical path", strings.Replace(good, "/projects/", "/projects/../projects/", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := parseClaudeParentPilot(bytes.NewReader(descriptor(tc.input)), false)
			if app == nil {
				t.Fatal("scope mismatch discarded the status observation")
			}
			t.Cleanup(app.Close)
			published := make(chan func(), 1)
			app.Publish = func(fn func()) { published <- fn }
			view := ui.NewTester(app.ManagementView, 820, 650)
			pilotClick(t, view, "Claude parent session")
			if !view.HasText("Herdr observation") || !view.HasText("Busy (process report)") {
				t.Fatal("fixture lost status provenance")
			}
			const open = "Open saved activity"
			if !tc.bound {
				if view.HasText(open) || !view.HasText("Saved-record location does not match the launching session") || len(published) != 0 {
					t.Fatal("unbound status line exposed saved activity")
				}
				return
			}
			pilotClick(t, view, open)
			select {
			case fn := <-published:
				fn()
			case <-time.After(3 * time.Second):
				t.Fatal("exact fixture transcript did not publish")
			}
			view.Frame()
			assertPilotPrivate(t, view)
			if !view.HasText("Command") || !view.HasText("Tool error recorded") || view.HasText("Edit") {
				t.Fatal("wrong project was opened")
			}
			pilotClick(t, view, "Back to Claude sessions")
			if view.HasText("Tool error recorded") || !view.HasText(open) {
				t.Fatal("return left saved records open")
			}
		})
	}
	for _, tc := range []struct{ name, input string }{
		{"duplicate path", strings.TrimSuffix(good, "}") + `,"transcript_path":"CANARY"}`},
		{"ambiguous project", strings.Replace(good, `"project_dir":`, `"project_dir":"CANARY","project_dir":`, 1)},
		{"unsanitized callback", strings.TrimSuffix(good, "}") + `,"session_name":"CANARY"}`},
		{"current directory only", strings.Replace(good, `"project_dir"`, `"current_dir"`, 1)},
		{"missing project", strings.Replace(good, `"`+launch.LaunchCWD+`"`, "null", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if app := parseClaudeParentPilot(bytes.NewReader(descriptor(tc.input)), false); app != nil {
				app.Close()
				t.Fatal("malformed callback accepted")
			}
		})
	}
}

func TestClaudeStandaloneStatuslineParentStartRoute(t *testing.T) {
	t.Setenv("KAE_LANG", "en")
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	launch := overview.ClaudeParentObservation{
		Source: overview.ClaudeParentSourceStatusline, Status: "unknown",
		ObservedAt: time.Date(2026, 11, 22, 4, 0, 0, 0, time.UTC),
		FileSelection: claudeactivity.FileSelection{
			ConfigRoot: filepath.Join(tmp, "ROOT_CANARY"), ProjectComponent: pilotProject, SessionID: pilotParentID, LaunchCWD: pilotCWD,
		},
	}
	transcript := launch.TranscriptPath()
	for _, tc := range []struct {
		name, path, tool string
	}{
		{"selected", transcript, "Bash"},
		{"same ID in another root", filepath.Join(tmp, "other", "projects", pilotProject, pilotParentID+".jsonl"), "Edit"},
	} {
		if err := os.MkdirAll(filepath.Dir(tc.path), 0o700); err != nil {
			t.Fatal(err)
		}
		record := pilotTranscript(pilotParentID, tc.tool)
		if tc.name == "selected" {
			record += directPilotLaunch("DELEGATION_CANARY", "ACTOR_CANARY", "Agent", 1, "")
		}
		if err := os.WriteFile(tc.path, []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	descriptor := func(observation overview.ClaudeParentObservation, binding any) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"observation": observation, "binding": binding})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	inputBinding := func(id, cwd, path string) map[string]any {
		return map[string]any{"session_id": id, "workspace": map[string]string{"project_dir": cwd}, "transcript_path": path}
	}
	good := inputBinding(pilotParentID, pilotCWD, transcript)
	for _, tc := range []struct {
		name    string
		binding any
		matches bool
	}{
		{"matching launch", good, true},
		{"different root with same session", inputBinding(pilotParentID, pilotCWD, filepath.Join(tmp, "other", "projects", pilotProject, pilotParentID+".jsonl")), false},
		{"different session", inputBinding(pilotSiblingID, pilotCWD, transcript), false},
		{"different project directory", inputBinding(pilotParentID, "/fixture/other-app", transcript), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := runPrototype("en", []string{"--claude-parent-pilot"}, bytes.NewReader(descriptor(launch, tc.binding)), func(a *overview.App, _ func(string, string) string) error {
				published := make(chan func(), 1)
				a.Publish = func(fn func()) { published <- fn }
				view := ui.NewTester(a.ManagementView, 820, 650)
				pilotClick(t, view, "Claude parent session")
				const open = "Open saved activity"
				if !view.HasText("Supplied Claude status line") || !view.HasText("Process state unknown") ||
					view.HasText("Herdr observation") || len(published) != 0 {
					t.Fatal(view.Texts())
				}
				if !tc.matches {
					if view.HasText(open) || !view.HasText("Saved-record location does not match the launching session") {
						t.Fatal("unmatched Claude status line offered saved activity")
					}
					return nil
				}
				pilotClick(t, view, open)
				select {
				case fn := <-published:
					fn()
				case <-time.After(3 * time.Second):
					t.Fatal("selected transcript did not publish")
				}
				view.Frame()
				assertPilotPrivate(t, view)
				if _, ok := view.AccessByRole(ui.RoleGroup, "Command, Recorded "+expectedPilotLocalTime(t, "2026-11-21T02:02:00Z")+", Tool error recorded"); !ok ||
					view.HasText("Edit") || view.HasText("Subagents") || view.HasText("Subagent links unverified") {
					t.Fatal(view.Texts())
				}
				if _, ok := view.AccessByRole(ui.RoleGroup, "Subagent delegation, Recorded "+expectedPilotLocalTime(t, "2026-11-21T02:02:04Z")+", Launch recorded · Outcome unknown"); !ok {
					t.Fatal("fixture did not expose the recorded parent delegation")
				}
				pilotClick(t, view, "Back to Claude sessions")
				if view.HasText("Tool error recorded") || !view.HasText(open) {
					t.Fatal("return left saved activity open")
				}
				return nil
			})
			if code != 0 {
				t.Fatalf("valid standalone descriptor exited %d", code)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		status string
		input  any
	}{
		{"mirrored launch fields", "unknown", launch.FileSelection},
		{"missing callback", "unknown", nil},
		{"asserted process state", "busy", good},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := launch
			observation.Status = tc.status
			if code := runPrototype("en", []string{"--claude-parent-pilot"}, bytes.NewReader(descriptor(observation, tc.input)), rejectPilotStart(t)); code != 2 {
				t.Fatalf("invalid standalone descriptor exited %d", code)
			}
		})
	}
	connected := overview.New(false)
	t.Cleanup(connected.Close)
	if !configureClaudeParentPilot(bytes.NewReader(descriptor(launch, good)), connected) {
		t.Fatal("connected observation rejected the matching Claude status line")
	}
}
