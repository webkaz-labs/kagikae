package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	pilotParentID  = "20000000-0000-4000-8000-000000000001"
	pilotSiblingID = "20000000-0000-4000-8000-000000000002"
	pilotCWD       = "/fixture/CWD_CANARY"
	pilotProject   = "COMPONENT_CANARY"
)

func pilotDescriptor(root, observedID, bindingID string) string {
	return fmt.Sprintf(`{"observation":{"source":"herdr","status":"busy","observed_at":"2026-11-21T02:04:00Z","session_id":%q,"launch_cwd":%q,"config_root":%q,"project_component":%q},"binding":{"session_id":%q,"launch_cwd":%q,"config_root":%q,"project_component":%q}}`,
		observedID, pilotCWD, root, pilotProject, bindingID, pilotCWD, root, pilotProject)
}

func pilotStatusDescriptor() string {
	return fmt.Sprintf(`{"observation":{"source":"herdr","status":"busy","observed_at":"2026-11-21T02:04:00Z","session_id":%q,"launch_cwd":%q},"binding":null}`, pilotParentID, pilotCWD)
}

func TestConnectedClaudeParentAndSessionList(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "projects", pilotProject)
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, pilotParentID+".jsonl"), []byte(pilotTranscript(pilotParentID, "Edit")), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := pilotDescriptor(root, pilotParentID, pilotParentID)
	list := fmt.Sprintf(`[
		{"kind":"interactive","sessionId":%q,"pid":22,"startedAt":1800000000000,"cwd":%q,"status":"waiting","waitingFor":"dialog open"},
		{"kind":"interactive","sessionId":%q,"pid":23,"startedAt":1800000001000,"cwd":%q,"status":"idle"}
	]`, pilotParentID, pilotCWD, pilotParentID, pilotCWD)
	combined := fmt.Sprintf(`{"parent":%s,"sessions":%s}`, parent, list)
	reader, err := overview.NewReader(filepath.Join(root, "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("supplied observations issued a CLI read")
		return runner.ReadResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := overview.New(false)
	t.Cleanup(a.Close)
	a.ConfigureOverview(reader)
	a.Manage = func() {}
	publication := make(chan func(), 1)
	a.Publish = func(fn func()) { publication <- fn }
	for _, invalid := range []string{
		combined + ` {}`,
		fmt.Sprintf(`{"parent":%s,"sessions":null,"sessions":%s}`, parent, list),
		fmt.Sprintf(`{"parent":%s,"sessions":null}`, parent),
		fmt.Sprintf(`{"parent":%s,"sessions":%s}`, `{}`, list),
	} {
		if configureClaudeSessionsAndParent(strings.NewReader(invalid), a) {
			t.Fatal("invalid combined input accepted")
		}
	}
	if !configureClaudeSessionsAndParent(strings.NewReader(combined), a) {
		t.Fatal("valid combined input refused")
	}
	pilotClick(t, ui.NewTester(a.View, 450, 520), "Sessions")
	view := ui.NewTester(a.ManagementView, 820, 650)
	const snapshot, open = "Claude session snapshot", "Open saved activity"
	title, hasList := view.AccessByRole(ui.RoleHeading, snapshot)
	button, hasParentAction := view.AccessByRole(ui.RoleButton, open)
	if !hasList || !hasParentAction || button.Bounds.Y >= title.Bounds.Y || !button.Focused ||
		!view.HasText("Dialog open") || !view.HasText("Idle (process report)") || !view.HasText("Imported from standard input") || len(publication) != 0 {
		t.Fatal("expected independent, inactive list and parent action", view.Texts())
	}
	locations := [...]string{"Working directory · 1 · CWD_CANARY", "Working directory · 2 · CWD_CANARY"}
	for clicked, label := range locations {
		pilotClick(t, view, label)
		for index, location := range locations {
			if node, ok := view.AccessByRole(ui.RoleDisclosure, location); !ok || node.Expanded != (index <= clicked) {
				t.Fatalf("location disclosure %q changed the wrong row: %+v", location, node)
			}
		}
	}
	if !view.HasText(pilotCWD) || strings.Contains(strings.Join(view.Texts(), "\n"), pilotParentID) {
		t.Fatal("location details must expose the working directory without the session ID")
	}
	actions := 0
	for _, node := range view.AccessAll() {
		if strings.Contains(fmt.Sprint(node), pilotParentID) {
			t.Fatal("the combined view exposed a session ID through accessibility")
		}
		if node.Name == open && node.Role == ui.RoleButton {
			actions++
		}
	}
	if actions != 1 || len(publication) != 0 {
		t.Fatal("list disclosure exposed another record action or acquired records")
	}
	pilotClick(t, view, open)
	select {
	case fn := <-publication:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("explicit parent action failed to publish")
	}
	view.Frame()
	if !view.HasText("Saved Claude activity") || view.HasText(snapshot) || !view.HasText("Edit") {
		t.Fatal("parent activity did not open independently", view.Texts())
	}
	assertPilotPrivate(t, view)
	view.Key(0, ui.KeyEscape)
	if !view.Focused(open) || !view.HasText(snapshot) {
		t.Fatal("return did not restore both groups and parent focus", view.Texts())
	}
	a.DismissClaudeSessionSnapshot()
	view.Frame()
	if view.HasText(snapshot) || !view.Focused(open) {
		t.Fatal("snapshot dismissal changed the parent observation", view.Texts())
	}
}

func pilotTranscript(id, tool string) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":%q,"cwd":%q,"timestamp":"2026-11-21T02:01:00.123456789Z","message":{"role":"assistant","content":[{"type":"text","text":"CONVERSATION_CANARY"},{"type":"tool_use","id":"TOOL_ID_CANARY","name":%q,"input":{"command":"echo COMMAND_CANARY","description":"LABEL_CANARY","file_path":"FILE_CANARY"}}]}}
{"type":"user","sessionId":%q,"cwd":%q,"timestamp":"2026-11-21T02:02:00Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"TOOL_ID_CANARY","is_error":true,"content":"OUTPUT_CANARY"}]}}
`, id, pilotCWD, tool, id, pilotCWD)
}

func TestClaudeParentPilotStartRoute(t *testing.T) {
	t.Setenv("KAE_LANG", "en")
	for _, tc := range []struct {
		name, bindingID, fileID, tool, result string
	}{
		{"selected parent", pilotParentID, pilotParentID, "Bash", ""},
		{"mismatched binding", pilotSiblingID, "", "", "Saved-record location does not match the launching session"},
		{"unavailable binding and root", "", "", "", "No verified saved-record location was supplied"},
		{"missing file", pilotParentID, "", "", "Saved activity unavailable"},
		{"mismatched file", pilotParentID, pilotSiblingID, "Bash", "Saved activity unavailable"},
		{"verified file without supported operations", pilotParentID, pilotParentID, "fixture-unsupported", "No supported operations in the retrieved records"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(tmp, "ROOT_CANARY")
			dir := filepath.Join(root, "projects", pilotProject)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, pilotSiblingID+".jsonl"), []byte(pilotTranscript(pilotSiblingID, "Edit")), 0o600); err != nil {
				t.Fatal(err)
			}
			descriptor := pilotStatusDescriptor()
			if tc.bindingID != "" {
				descriptor = pilotDescriptor(root, pilotParentID, tc.bindingID)
			}
			code := runPrototype("en", []string{"--claude-parent-pilot"}, strings.NewReader(descriptor), func(a *overview.App, _ func(string, string) string) error {
				callbacks := make(chan func(), 1)
				a.Publish = func(fn func()) { callbacks <- fn }
				view := ui.NewTester(a.ManagementView, 820, 650)
				assertPilotPrivate(t, view)
				const disclosure = "Claude parent session"
				const open = "Open saved activity"
				const status = "Busy (process report)"
				start := expectedPilotLocalTime(t, "2026-11-21T02:01:00.123456789Z")
				end := expectedPilotLocalTime(t, "2026-11-21T02:02:00Z")
				node, ok := view.AccessByRole(ui.RoleDisclosure, disclosure)
				if !ok || node.Expanded || view.HasText(open) || !view.HasText(status) ||
					!view.HasText("Herdr observation") || a.Reader != nil || a.Collector != nil {
					t.Fatal(view.Texts())
				}
				pilotClick(t, view, disclosure)
				node, ok = view.AccessByRole(ui.RoleDisclosure, disclosure)
				if !ok || !node.Expanded || len(callbacks) != 0 {
					t.Fatal("row selection failed or queued saved records")
				}
				if tc.bindingID != pilotParentID {
					if view.HasText(open) || !view.HasText(tc.result) || !view.HasText(status) {
						t.Fatal(view.Texts())
					}
					return nil
				}
				if tc.fileID != "" {
					// The selected file exists only after startup and selection completed.
					if err := os.WriteFile(filepath.Join(dir, pilotParentID+".jsonl"), []byte(pilotTranscript(tc.fileID, tc.tool)), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				pilotClick(t, view, open)
				select {
				case fn := <-callbacks:
					fn()
				case <-time.After(3 * time.Second):
					t.Fatal("saved projection remained pending")
				}
				view.Frame()
				observedAt := time.Date(2026, 11, 21, 2, 4, 0, 0, time.UTC)
				observed := "Observed " + observedAt.Local().Format("01/02 15:04")
				if _, ok := view.AccessByRole(ui.RoleGroup, observed); !ok || !view.HasText(status) ||
					!view.HasText("Herdr observation") {
					t.Fatal(view.Texts())
				}
				assertPilotPrivate(t, view)
				if tc.result != "" {
					if !view.HasText(tc.result) || strings.Contains(fmt.Sprint(view.AccessAll()), end) {
						t.Fatal(view.Texts())
					}
					return nil
				}
				for _, text := range []string{"Saved Claude activity", "Command", "No recorded outcome", "Tool error recorded"} {
					if !view.HasText(text) {
						t.Fatal(text, view.Texts())
					}
				}
				for _, label := range []string{"Command, Recorded " + start + ", No recorded outcome", "Command, Recorded " + end + ", Tool error recorded"} {
					if _, ok := view.AccessByRole(ui.RoleGroup, label); !ok {
						t.Fatal("missing exact record", label)
					}
				}
				if view.HasText("Edit") {
					t.Fatal("sibling transcript appeared")
				}
				pilotClick(t, view, "Back to Claude sessions")
				if btn, ok := view.AccessByRole(ui.RoleButton, open); !ok || !btn.Focused || strings.Contains(fmt.Sprint(view.AccessAll()), end) {
					t.Fatal("back retained a saved record or lost focus")
				}
				return nil
			})
			if code != 0 {
				t.Fatalf("valid startup exited %d", code)
			}
		})
	}
}

func assertPilotPrivate(t *testing.T, view *ui.Tester) {
	t.Helper()
	content := fmt.Sprintf("%v\n%+v", view.Texts(), view.AccessAll())
	for _, value := range []string{"CANARY", pilotParentID, pilotSiblingID, ".jsonl"} {
		if strings.Contains(content, value) {
			t.Fatalf("private data escaped: %s", value)
		}
	}
}

func pilotClick(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeParentPilotInvalidArguments(t *testing.T) {
	good := pilotDescriptor("/fixture/config", pilotParentID, pilotParentID)
	for _, tc := range []struct {
		name, input string
		extra       []string
	}{
		{"oversize", good + strings.Repeat(" ", claudeParentDescriptorLimit), nil},
		{"trailing object", good + "{}", nil},
		{"unknown field", strings.Replace(good, `"source":"herdr"`, `"source":"herdr","CANARY":"CANARY"`, 1), nil},
		{"duplicate field", strings.Replace(good, `"source":"herdr"`, `"source":"herdr","source":"herdr"`, 1), nil},
		{"wrong field spelling", strings.Replace(good, `"source"`, `"SOURCE"`, 1), nil},
		{"wrong source", strings.Replace(good, `"herdr"`, `"CANARY"`, 1), nil},
		{"invalid UUID", strings.Replace(good, pilotParentID, "CANARY", 1), nil},
		{"invalid launch cwd", strings.Replace(good, pilotCWD, "../CANARY", 1), nil},
		{"path as project label", strings.Replace(good, `{"observation":`, `{"project_label":"/fixture/CANARY","observation":`, 1), nil},
		{"unpaired surrogate in launch scope", strings.ReplaceAll(good, "/fixture/config", `/fixture/\uD800`), nil},
		{"invalid project", strings.Replace(good, pilotProject, "../CANARY", 1), nil},
		{"invalid time", strings.Replace(good, "2026-11-21T02:04:00Z", "CANARY", 1), nil},
		{"partial observation with binding", strings.Replace(good, `,"config_root":"/fixture/config","project_component":"COMPONENT_CANARY"`, "", 1), nil},
		{"unavailable binding with invalid launch cwd", strings.Replace(pilotStatusDescriptor(), pilotCWD, "../CANARY", 1), nil},
		{"unavailable binding with invalid UUID", strings.Replace(pilotStatusDescriptor(), pilotParentID, "CANARY", 1), nil},
		{"disallowed combined source", good, []string{"--kae-binary", "/fixture/kae"}},
		{"disallowed positional", good, []string{"CANARY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code := runPrototype("en", append([]string{"--claude-parent-pilot"}, tc.extra...), strings.NewReader(tc.input), rejectPilotStart(t)); code != 2 {
				t.Fatal(code)
			}
		})
	}
	if code := runPrototype("en", []string{"--claude-parent-pilot"}, nil, rejectPilotStart(t)); code != 2 {
		t.Fatal(code)
	}
	empty, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	if code := runPrototype("en", []string{"--claude-parent-pilot"}, empty, rejectPilotStart(t)); code != 2 {
		t.Fatal(code)
	}
	if parseClaudeParentPilot(io.LimitReader(strings.NewReader(good), 1), false) != nil {
		t.Fatal("truncated descriptor accepted")
	}
}

func TestResidentClaudeObservationRejectsIncompatibleLaunches(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no CLI", nil},
		{"render", []string{"--kae-binary=/fixture/kae", "--render=/fixture/overview.png"}},
		{"activity demo", []string{"--kae-binary=/fixture/kae", "--activity-demo"}},
		{"standalone parent", []string{"--claude-parent-pilot"}},
		{"standalone list", []string{"--claude-sessions-pilot"}},
		{"relative CLI", []string{"--kae-binary=relative/kae"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.NewReader(pilotStatusDescriptor())
			if code := runPrototype("en", append([]string{"--claude-parent-observation"}, tc.args...), input, rejectPilotStart(t)); code != 2 || int64(input.Len()) != input.Size() {
				t.Fatalf("incompatible launch exit=%d, bytes read=%d", code, input.Size()-int64(input.Len()))
			}
		})
	}
	args := []string{"--kae-binary=/fixture/kae", "--claude-parent-observation"}
	if code := runPrototype("en", args, strings.NewReader("{}"), rejectPilotStart(t)); code != 2 {
		t.Fatalf("invalid descriptor exit=%d", code)
	}
}

func rejectPilotStart(t *testing.T) func(*overview.App, func(string, string) string) error {
	return func(*overview.App, func(string, string) string) error {
		t.Fatal("invalid pilot requested a native launch")
		return nil
	}
}

func expectedPilotLocalTime(t *testing.T, value string) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return at.Local().Format("2006-01-02 15:04:05.999999999")
}
