package overview

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	_ "github.com/egoist/mygo/locales/ja"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestManagedSessionFilter(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("filtering issued a read")
		return runner.ReadResult{}, errRead
	})
	a.Japanese = true
	a.setManagementSection(managementSessions)
	mainPath, sidePath := "/code/main/side-project", "/code/side/side-project"
	tree := "tree-only"
	mainID, sideID := "main-123456789abc", "side-123456789abc"
	truncated := true
	a.sessions = &sessionReport{ObservedAt: testNow, State: "partial", Truncated: &truncated, Sessions: []sessionRow{
		{ThreadID: mainID, CWD: &mainPath, SessionID: &tree, Status: "idle"},
		{ThreadID: sideID, CWD: &sidePath, SessionID: &tree, Status: "active", ActiveFlags: []string{"waiting_on_approval"}},
		{ThreadID: "unknown-alt", Status: "idle"},
	}}
	a.sessionState = "partial"
	tt := ui.NewTesterWith(a.ManagementView, 360, 1100, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	renderDir := os.Getenv("KAE_SESSION_FILTER_RENDER_DIR")
	tt.SetLocale("ja")
	writeTestPNG(t, renderDir, "managed-sessions", tt.Image())
	tt.UseScreenReader()
	label := a.text("sessionFilter")
	field, ok := tt.Access(label)
	if !ok || !field.Search || !field.Focusable || field.Bounds.X < 0 || field.Bounds.X+field.Bounds.W > 361 {
		t.Fatalf("filter at large text: %+v", field)
	}
	const mainLabel, sideLabel = "side-project / n-123456789abc", "side-project / e-123456789abc"
	for _, tc := range []struct {
		query string
		ids   []string
	}{
		{"  SIDE-PROJECT  ", []string{sideID, mainID}},
		{"123456789abc", []string{sideID, mainID}},
		{"unknown-alt", []string{"unknown-alt"}},
		{"tree-only", nil},
		{"/main/", []string{mainID}},
	} {
		tt.Key(ui.Cmd, ui.KeyF)
		tt.Frame()
		if !tt.Focused(label) {
			t.Fatalf("shortcut focus %q, target %q", label, a.managementFocusTarget)
		}
		tt.Type(tc.query)
		tt.Frame()
		if a.sessionFilter != tc.query {
			t.Fatalf("field has %q, want %q", a.sessionFilter, tc.query)
		}
		var ids []string
		for _, node := range tt.AccessAll() {
			if node.Role != ui.RoleButton ||
				(node.Name != mainLabel && node.Name != sideLabel && node.Name != a.text("sessionCWDUnknown")+" / unknown-alt") {
				continue
			}
			for _, id := range []string{mainID, sideID, "unknown-alt"} {
				if strings.Contains(node.Name+" "+node.Description, id) {
					ids = append(ids, id)
				}
			}
		}
		if !slices.Equal(ids, tc.ids) || tt.HasText(a.text("sessionFilterEmpty")) != (len(tc.ids) == 0) || !tt.HasText(a.text("sessionsTruncated")) || !tt.HasText(a.text("sessions:partial")) {
			t.Fatalf("query %q got %v, want %v: %v", tc.query, ids, tc.ids, tt.Texts())
		}
		if len(tc.ids) == 0 && !slices.Contains(tt.Announcements(), a.text("sessionFilterEmpty")) {
			t.Fatal("no matching sessions was not announced")
		}
		if a.sessionFilter == "/main/" {
			break
		}
		if err := tt.Click("消去"); err != nil {
			t.Fatal(err)
		}
		if a.sessionFilter != "" || !tt.Focused(label) {
			t.Fatal("clear lost input focus or retained the query")
		}
	}
	writeTestPNG(t, renderDir, "managed-sessions-filtered", tt.Image())
	if err := tt.Click(mainLabel); err != nil {
		t.Fatal(err)
	}
	if a.sessionDetail.threadID != mainID || !tt.Focused(a.text("sessionDetailBack")) {
		t.Fatal("opened the wrong thread with the shared suffix")
	}
	tt.Key(0, ui.KeyEscape)
	if a.sessionFilter != "/main/" || !tt.Focused(mainLabel) {
		t.Fatal("return lost filtered list or row focus")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(0, ui.KeyEscape)
	if a.sessionFilter != "" || !tt.Focused(label) {
		t.Fatal("Escape failed to clear and refocus the input")
	}
	tt.Type("missing")
	a.sessionStale = true
	tt.Frame()
	if !tt.HasText(a.text("sessionsStale")) || !tt.HasText(a.text("sessionFilterEmpty")) || tt.HasText(a.text("sessionsEmpty")) {
		t.Fatal("no matches hid the stale observation or reported an empty source")
	}
	a.sessions.Sessions = a.sessions.Sessions[:1]
	tt.Frame()
	if err := tt.Click("消去"); err != nil || !tt.Focused(label) {
		t.Fatal("clear lost search focus after the source shrank", err)
	}
	tt.Type("missing")
	a.setSessionSource(sessionSourceHerdr)
	tt.Frame()
	if _, found := tt.Access(label); found || a.sessionFilter != "" {
		t.Fatal("switching source retained the managed filter")
	}
	a.setSessionSource(sessionSourceManaged)
	a.sessionFilter = "previous"
	a.refresh(false)
	if a.sessionFilter != "" {
		t.Fatal("demo transition retained the former live filter")
	}
}
