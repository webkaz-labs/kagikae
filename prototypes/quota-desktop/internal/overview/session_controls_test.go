package overview

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestManagedSessionReadDisclosure(t *testing.T) {
	updates := make(chan func(), 2)
	calls := 0
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		if calls > 1 {
			return runner.ReadResult{}, errRead
		}
		partial := strings.NewReplacer(`"truncated":false`, `"truncated":true`, `"state":"available"`, `"state":"partial"`).Replace(sessionsJSON)
		return runner.ReadResult{Stdout: []byte(partial)}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.setManagementSection(managementTool)
	tt := ui.NewTester(a.ManagementView, 450, 1400)
	read, actions, warning := a.text("sessionsRead"), a.text("sessionsManagedActions"), a.text("sessionsConnectionWarning")
	if !tt.HasText(warning) || tt.HasText(actions) {
		t.Fatal("first read lacks its explicit source and warning")
	}
	if err := tt.Click(read); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(a.text("sessionsLoading")) {
		t.Fatal("first read lost loading status")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, actions)
	if !ok || disclosure.Expanded || !tt.Focused(actions) || tt.HasText(read) || calls != 1 {
		t.Fatalf("first observation did not land on the compact source control, target=%q, focused=%v", a.managementFocusTarget, tt.Focused(actions))
	}
	tt.Key(0, ui.KeySpace)
	if !tt.Focused(actions) || !tt.HasText(read) || !tt.HasText(warning) || !tt.HasText(a.text("sessionsSource:herdr")) {
		t.Fatal("source/retry keyboard reveal lost focus, source or warning")
	}
	if err := tt.Click(read); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(actions); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(read) || a.sessionControlsOpen {
		t.Fatal("fixture did not collapse the source controls while retrying")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("thread-main")
	if !tt.HasText(a.text("sessionsLoading")) {
		t.Fatal("refresh hid loading state")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	for _, key := range []string{"sessionFailed:managed_server", "sessions:partial", "sessionsStale", "sessionsTruncated", "sessionsSource:herdr"} {
		if !tt.HasText(a.text(key)) {
			t.Fatal("lost retained evidence or attempt result", key)
		}
	}
	if !tt.Focused(a.text("sessionFilter")) || a.sessionFilter != "thread-main" || !a.sessionControlsOpen || calls != 2 {
		t.Fatal("refresh completion changed filter, disclosure, or focus", a.sessionFilter, a.managementFocusTarget)
	}
	if err := tt.Click(a.text("sessionsSourceDetails")); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(a.text("sessionsAuth")) {
		t.Fatal("source details lost actual login uncertainty")
	}
	if err := tt.Click(a.text("sessionsSource:herdr")); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(actions) || !tt.HasText(a.text("herdrCallerMissingShort")) || !tt.Focused(a.text("sessionsSource:herdr")) || a.sessionControlsOpen || a.sessionFilter != "" || calls != 2 {
		t.Fatal("source change retained result controls, concealed the unavailable caller, or issued a read")
	}
}

func TestManagedSessionControlsAtLargeText(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, width := range []int{360, 450} {
			a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("synthetic rendering issued a read")
				return runner.ReadResult{}, errRead
			})
			a.Japanese = japanese
			a.setManagementSection(managementTool)
			path := "/code/main/side-project"
			truncated := true
			a.sessions = &sessionReport{ObservedAt: testNow, State: "partial", Truncated: &truncated, Sessions: []sessionRow{{ThreadID: "main-123456789abc", CWD: &path, Status: "active", ActiveFlags: []string{"waiting_on_approval"}}, {ThreadID: "side-thread", Status: "idle"}}}
			a.sessionState = "partial"
			tt := ui.NewTesterWith(a.ManagementView, width, 560, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
			row, visible := tt.AccessByRole(ui.RoleButton, "side-project / 123456789abc")
			field, ok := tt.Access(a.text("sessionFilter"))
			flag, found := tt.Find(a.text("sessionFlag:waiting_on_approval"))
			if !visible || !ok || !found || flag.Y+flag.H >= 560 || row.Bounds.H < flag.H || field.Bounds.Y >= row.Bounds.Y {
				t.Fatalf("large text first wait clipped at %d: row=%+v wait=%+v", width, row.Bounds, flag)
			}
			t.Logf("width=%d filter_y=%.0f row_y=%.0f row_height=%.0f", width, field.Bounds.Y, row.Bounds.Y, row.Bounds.H)
			writeTestPNG(t, os.Getenv("KAE_SESSION_CONTROLS_RENDER_DIR"), fmt.Sprintf("managed-list-ja%t-%d", japanese, width), tt.Image())
		}
	}
}
