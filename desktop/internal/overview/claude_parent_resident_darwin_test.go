package overview

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestResidentClaudeParentSharesConnectedManagement(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	requested := make(chan []string, 1)
	var cliReads, parentReads atomic.Int32
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if cliReads.Add(1) == 1 {
			requested <- request.Args
		}
		return runner.ReadResult{Stdout: []byte(sessionsJSON)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.Manage = func() {}
	published := make(chan func(), 2)
	a.Publish = func(fn func()) { published <- fn }
	deliver := func(view *ui.Tester) {
		t.Helper()
		select {
		case fn := <-published:
			fn()
			view.Frame()
		case <-time.After(3 * time.Second):
			t.Fatal("session data did not publish")
		}
	}

	selection := claudeactivity.FileSelection{
		ConfigRoot: "/fixture/ROOT_CANARY", ProjectComponent: "PROJECT_CANARY",
		SessionID: "20000000-0000-4000-8000-000000000001", LaunchCWD: "/fixture/CWD_CANARY",
	}
	obs := ClaudeParentObservation{FileSelection: selection, Source: "herdr", Status: "busy", ObservedAt: testNow}
	a.setManagementSection(managementProject)
	a.setManagementTool("codex")
	a.managementFocusTarget = projectReadFocus
	if !a.ConfigureClaudeParentPilot(obs, &selection) || a.managementSection != managementProject ||
		a.managementTool() != "codex" || a.managementFocusTarget != projectReadFocus {
		t.Fatal("Claude binding redirected resident management")
	}
	a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
		parentReads.Add(1)
		return claudeParentData{rows: []claudeParentRecord{{operation: activity.Edit, at: testNow, result: "claudeParentResponse"}}}
	}

	a.filter = "codex"
	a.requestSessions()
	view := ui.NewTester(a.ManagementView, 820, 650)
	if !view.Focused("codex") || !view.HasText(a.text("sessionsRead")) || view.HasText(a.text("claudeParentSelect")) {
		t.Fatal("resident Sessions did not open its Codex filter", view.Texts())
	}
	openManagementTab(t, view, a, "sessionsRead")
	deliver(view)
	if args := <-requested; !slices.Equal(args, []string{"sessions", "codex", "--json"}) {
		t.Fatal("wrong request for the Codex source", args)
	}
	if !view.HasText(a.text("sessions:available")) {
		t.Fatal("Codex result missing with Claude binding installed", view.Texts())
	}

	if err := view.Click("claude"); err != nil {
		t.Fatal(err)
	}
	// The tool places sit in Settings; the session page keeps the status.
	if !view.HasText(a.text("claudeParentSource")) || !view.HasText(a.text("claudeStatusBusy")) ||
		view.HasText(a.text("projectPlacesNeedDirectory")) || view.HasText(a.text("claudeSessionsUnavailable")) {
		t.Fatal("resident Claude lost its status controls or kept the tool places", view.Texts())
	}
	openManagementTab(t, view, a, "claudeParentSelect")
	if a.claudeParentRead != nil {
		t.Fatal("viewing the observation opened saved activity")
	}
	presented := false
	a.ConfigureClaudeParentPresentation(func() bool { return presented })
	a.openClaudeParent(a.claudeParentBinding)
	if a.claudeParentRead != nil {
		t.Fatal("a retained action read saved activity while the window was hidden")
	}
	presented = true
	openManagementTab(t, view, a, "claudeTimeline")
	deliver(view)
	record := "Edit, Recorded " + expectedLocalTime(t, "2026-11-16T09:00:00Z") + ", Response recorded"
	if _, ok := view.AccessByRole(ui.RoleGroup, record); !ok {
		t.Fatal("saved activity unavailable in resident Claude", view.Texts())
	}
	if rendered := fmt.Sprint(view.Texts(), view.AccessAll()); strings.Contains(rendered, "CANARY") || strings.Contains(rendered, selection.SessionID) {
		t.Fatal("resident saved activity exposed the descriptor")
	}
	openManagementTab(t, view, a, "managementProject")
	_, hasRefresh := view.AccessByRole(ui.RoleButton, a.text("refreshProject"))
	if _, ok := view.AccessByRole(ui.RoleGroup, record); ok || a.claudeParentRead != nil || !hasRefresh {
		t.Fatal("Project navigation retained saved rows or hid the CLI read control", view.Texts())
	}
	deliver(view)
	projectReads := cliReads.Load()
	a.filter = "claude"
	a.claudeParentRowOpen = false
	a.requestSessions()
	view.Frame()
	if !view.Focused(a.text("claudeTimeline")) || !view.HasText(a.text("claudeParentSource")) {
		t.Fatal("resident Claude Sessions did not open the observation and focus Saved activity", view.Texts())
	}
	if a.claudeParentRead != nil || parentReads.Load() != 1 || cliReads.Load() != projectReads {
		t.Fatal("resident Claude Sessions started a read during navigation")
	}
	view.Key(0, ui.KeyEnter)
	presented = false
	deliver(view)
	if _, ok := view.AccessByRole(ui.RoleGroup, record); ok || a.claudeParentRead != nil {
		t.Fatal("a delayed result was delivered to a hidden window")
	}
	presented = true

	a.Publish = nil
	a.requestSessions()
	view.Frame()
	if !view.Focused(a.text("claudeParentSelect")) || !view.HasText(a.text("claudeSessionsAuth")) {
		t.Fatal("blocked Saved activity did not focus the observation and show its source guidance", view.Texts())
	}
	a.Publish = func(fn func()) { published <- fn }
	a.Manage = a.DisableClaudeParentSavedActivity
	a.requestSessions()
	view.Frame()
	if !view.Focused(a.text("claudeParentSelect")) || !view.HasText(a.text("claudeParentUnavailable")) {
		t.Fatal("disabling Saved activity during window setup did not focus the observation", view.Texts())
	}
	a.Manage = func() {}

	selection.ProjectComponent = "OTHER_PROJECT_CANARY"
	if !a.ConfigureClaudeParentPilot(obs, &selection) {
		t.Fatal("status-only observation was refused")
	}
	a.DisableClaudeParentSavedActivity()
	a.requestSessions()
	view.Frame()
	if !view.Focused(a.text("claudeParentSelect")) || !view.HasText(a.text("claudeStatusBusy")) ||
		!view.HasText(a.text("claudeParentBindingMismatch")) || view.HasText(a.text("claudeTimeline")) {
		t.Fatal("mismatched binding hid the status or offered saved activity", view.Texts())
	}
}

func TestResidentClaudeParentDismissedOnDemoSelection(t *testing.T) {
	t.Run("connecting", func(t *testing.T) { testResidentClaudeParentDismissedOnDemoSelection(t, false) })
	t.Run("connected", func(t *testing.T) { testResidentClaudeParentDismissedOnDemoSelection(t, true) })
}

func testResidentClaudeParentDismissedOnDemoSelection(t *testing.T, connected bool) {
	t.Helper()
	a := testApp()
	t.Cleanup(a.Close)
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("switch to Demo should not run the CLI")
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.live, a.managementCLI = connected, connected
	releaseDemo := make(chan struct{}, 1)
	a.DemoSource = func(ctx context.Context) ([]Account, error) {
		select {
		case <-releaseDemo:
			return demo(testNow), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	selection := claudeactivity.FileSelection{
		ConfigRoot: "/fixture/config", ProjectComponent: "fictional",
		SessionID: "20000000-0000-4000-8000-000000000001", LaunchCWD: "/fixture/project",
	}
	obs := ClaudeParentObservation{FileSelection: selection, Source: "herdr", Status: "busy", ObservedAt: testNow}
	if !a.ConfigureClaudeParentPilot(obs, &selection) {
		t.Fatal("Claude binding was refused")
	}
	started := make(chan context.Context, 1)
	published := make(chan func(), 1)
	a.Publish = func(fn func()) { published <- fn }
	binding := a.claudeParentBinding
	binding.read = func(ctx context.Context, _ bool, _ func([]claudeParentRecord) bool) claudeParentData {
		started <- ctx
		<-ctx.Done()
		return claudeParentData{rows: []claudeParentRecord{{operation: activity.Edit, at: testNow, result: "claudeParentResponse"}}}
	}
	view := ui.NewTester(a.ManagementView, 820, 650)
	openManagementTab(t, view, a, "claudeParentSelect")
	openManagementTab(t, view, a, "claudeTimeline")
	var ctx context.Context
	select {
	case ctx = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("Claude saved activity did not start")
	}
	a.refresh(false)
	waitSignal(t, ctx.Done(), "Claude saved activity cancellation on Demo selection")
	select {
	case fn := <-published:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("canceled reader did not publish completion")
	}
	a.openClaudeParent(binding)
	view.Frame()
	if a.claudeParentRead != nil || view.HasText(a.text("claudeParentSelect")) || view.HasText(a.text("claudeParentSource")) {
		t.Fatal("switching to Demo still offered the connected observation", view.Texts())
	}
	releaseDemo <- struct{}{}
	receiveUpdate(t, published)()
	view.Frame()
	if !view.HasText(a.text("claudeSessionsPreview")) ||
		!view.HasText(a.text("managementDemo")) {
		t.Fatal("resident Demo retained the connected Claude observation or hid the fictional session view", view.Texts())
	}
	openManagementTab(t, view, a, "managementProject")
	if !view.HasText("~/code/side-project") {
		t.Fatal("resident Demo lost the fictional Project tab", view.Texts())
	}
}
