package main

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/jsoncheck"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

// statuslinePilotFixture converts the status line of an instrumented Claude
// fixture for which the launcher already knows the exact launch scope. The
// real pilot still accepts only an independently supplied descriptor.
func statuslinePilotFixture(t *testing.T, launch overview.ClaudeParentObservation, input io.Reader) []byte {
	t.Helper()
	selection := statuslineFixtureSelection(launch.FileSelection, input)
	observation := any(launch)
	if selection == nil {
		observation = map[string]any{
			"source": launch.Source, "status": launch.Status, "observed_at": launch.ObservedAt,
			"session_id": launch.SessionID, "launch_cwd": launch.LaunchCWD,
		}
	}
	descriptor, err := json.Marshal(map[string]any{"observation": observation, "binding": selection})
	if err != nil {
		t.Fatal(err)
	}
	return descriptor
}

func statuslineFixtureSelection(launch claudeactivity.FileSelection, r io.Reader) *claudeactivity.FileSelection {
	const limit = 1 << 20
	if !launch.Valid() || r == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(raw) > limit || !jsoncheck.SurrogateEscapesValid(raw) {
		return nil
	}
	var callback struct {
		Session string `json:"session_id"`
		CWD     string `json:"cwd"`
		Path    string `json:"transcript_path"`
	}
	want := filepath.Join(launch.ConfigRoot, "projects", launch.ProjectComponent, launch.SessionID+".jsonl")
	if jsonv2.Unmarshal(raw, &callback) != nil || callback.Session != launch.SessionID ||
		callback.CWD != launch.LaunchCWD || callback.Path != want {
		return nil
	}
	return &launch
}

func TestClaudeStatuslineBindingFixtureOpensOnlyExactProject(t *testing.T) {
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
	callback, err := json.Marshal(map[string]string{
		"session_id": launch.SessionID, "cwd": launch.LaunchCWD,
		"transcript_path": paths[launch.ProjectComponent], "session_name": "CANARY_ignored",
	})
	if err != nil {
		t.Fatal(err)
	}
	good := string(callback)
	for _, tc := range []struct {
		name, input string
		bound       bool
	}{
		{"bound override", good, true},
		{"same UUID in a different project", strings.Replace(good, launch.ProjectComponent, "other-project", 1), false},
		{"different configuration root", strings.Replace(good, paths[launch.ProjectComponent], filepath.Join(root, "different", "projects", launch.ProjectComponent, launch.SessionID+".jsonl"), 1), false},
		{"other UUID", strings.ReplaceAll(good, launch.SessionID, pilotSiblingID), false},
		{"other CWD", strings.Replace(good, launch.LaunchCWD, "/fixture/other-app", 1), false},
		{"noncanonical path", strings.Replace(good, "/projects/", "/projects/../projects/", 1), false},
		{"duplicate path", strings.TrimSuffix(good, "}") + `,"transcript_path":"CANARY"}`, false},
		{"missing callback", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			descriptor := statuslinePilotFixture(t, launch, strings.NewReader(tc.input))
			if bytes.Contains(descriptor, []byte("CANARY_ignored")) {
				t.Fatal("fixture descriptor retained unrelated callback data")
			}
			app := parseClaudeParentPilot(bytes.NewReader(descriptor), false)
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
				if view.HasText(open) || !view.HasText("No verified saved-record location was supplied") || len(published) != 0 {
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
}
