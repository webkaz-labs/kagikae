package overview

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestChromeMappingSavesOnlyReviewedAccount(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Chrome profile selection is available on macOS")
	}
	revision := strings.Repeat("a", 64)
	requests := make(chan runner.ReadRequest, 2)
	published := make(chan func(), 2)
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		requests <- req
		choice := "Profile 2"
		if len(req.Args) == 5 {
			choice = req.Args[3]
		}
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","selection":"` + choice +
			`","directories":["Default","Profile 2"],"selection_revision":"` + revision + `"}`)}, nil
	})
	a.Publish = func(fn func()) { published <- fn }
	a.cliIntent = true
	a.accountObservedAt = a.Now()
	a.ConfigureAutomaticRenewal(a.Switcher.run)
	a.automaticRenewal.report.pendingBrowserAccounts = []string{"main", "side"}
	a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"}
	a.Japanese = true
	row := Account{Tool: "codex", Name: "side"}
	statusCtx, cancelStatus := context.WithCancel(t.Context())
	defer cancelStatus()
	a.automaticRenewal.request = &automaticRenewalRequest{action: "status", cancel: cancelStatus}
	a.browserApprovalOutcomes = map[string]*browserRelogin{
		row.key():     {key: row.key(), status: "reloginBrowserPrepared", preparedID: "fixture"},
		"claude/side": {key: "claude/side"},
	}
	a.browserRelogin = a.browserApprovalOutcomes[row.key()]
	a.setManagementSection(managementAccount)
	view := ui.NewTester(a.ManagementView, 820, 720)
	complete := func(want string) {
		t.Helper()
		select {
		case fn := <-published:
			req := <-requests
			if strings.Join(req.Args, " ") != want || req.BrowserRelogin {
				t.Fatalf("unexpected command: %+v", req)
			}
			fn()
			view.Frame()
		case <-time.After(3 * time.Second):
			t.Fatal("no Chrome mapping response")
		}
	}
	details, mapping := a.text("toolReadingDetails"), a.text("chromeMapping")
	if err := view.Click(details); err != nil {
		t.Fatal(err)
	}
	if err := view.Click(mapping); err != nil {
		t.Fatal(err)
	}
	complete("__chrome-profiles codex side")
	if !view.Focused(a.text("chromeMappingClose")) {
		t.Fatal("opening Chrome mapping did not focus its close action")
	}
	picker, ok := view.AccessByRole(ui.RolePopUpButton, mapping)
	if !ok {
		t.Fatal("Chrome profile selector is missing")
	}
	view.ClickAt(picker.Bounds.X+picker.Bounds.W/2, picker.Bounds.Y+picker.Bounds.H/2)
	if picker, _ := view.AccessByRole(ui.RolePopUpButton, mapping); !picker.Expanded {
		t.Fatal("Chrome profile picker did not open")
	}
	view.Key(0, ui.KeyEscape)
	if picker, _ := view.AccessByRole(ui.RolePopUpButton, mapping); picker.Expanded || a.chromeMapping == nil || !view.Focused(mapping) {
		t.Fatal("Escape must close only the picker and retain the editor's focus", picker)
	}
	a.projectAccountReturn = &projectAccountReturn{directory: "/code/side-project", tool: "codex", account: "side"}
	view.Frame()
	view.Key(0, ui.KeyEscape)
	if node, ok := view.AccessByRole(ui.RoleDisclosure, details); !ok || !node.Expanded || a.chromeMapping != nil || !view.Focused(mapping) || a.projectAccountReturn == nil {
		t.Fatal("Escape did not close the inner editor and return focus to its entry", node)
	}
	view.Key(0, ui.KeyEscape)
	if node, ok := view.AccessByRole(ui.RoleDisclosure, details); !ok || node.Expanded || !view.Focused(details) {
		t.Fatal("second Escape did not close reading details and return focus to the disclosure", node)
	}
	if err := view.Click(details); err != nil {
		t.Fatal(err)
	}
	if err := view.Click(mapping); err != nil {
		t.Fatal(err)
	}
	if err := view.Click(details); err != nil {
		t.Fatal(err)
	}
	if node, ok := view.AccessByRole(ui.RoleDisclosure, details); !ok || !node.Expanded || !view.HasText(a.text("readingManagement")) {
		t.Fatal("reading details must remain open while the editor is active", node)
	}
	complete("__chrome-profiles codex side")
	if a.chromeMapping.choice != "Profile 2" {
		t.Fatal("current profile was not preselected")
	}
	picker, ok = view.AccessByRole(ui.RolePopUpButton, a.text("chromeMapping"))
	if !ok {
		t.Fatal("Chrome profile selector is missing")
	}
	view.ClickAt(picker.Bounds.X+picker.Bounds.W/2, picker.Bounds.Y+picker.Bounds.H/2)
	view.Key(0, ui.KeyUp)
	view.Key(0, ui.KeyUp)
	view.Key(0, ui.KeyEnter)
	if a.chromeMapping.choice != ownChromeProfile {
		t.Fatal("the keyboard selection was not applied")
	}
	if err := view.Click(a.text("chromeMappingSave")); err != nil {
		t.Fatal(err)
	}
	if a.CanQuit() {
		t.Fatal("saving did not own the mutation")
	}
	complete("__chrome-profiles codex side dedicated " + revision)
	if a.automaticRenewal.request != nil || a.claudeRenewal.request != nil || statusCtx.Err() != context.Canceled ||
		a.browserRelogin != nil || a.browserApprovalOutcomes[row.key()] != nil || a.browserApprovalOutcomes["claude/side"] == nil ||
		!slices.Equal(a.automaticRenewal.report.pendingBrowserAccounts, []string{"main"}) ||
		!slices.Equal(a.claudeRenewal.report.pendingBrowserAccounts, []string{"side"}) {
		t.Fatal("saving must only invalidate the edited account's cached approval, without an authentication read")
	}
	if !view.HasText(a.text("chromeMappingSaved")) || !a.CanQuit() {
		t.Fatal(view.Texts())
	}
	uncertain := &browserRelogin{key: row.key(), status: "reloginBrowserApplyUnknown", preservation: "fixture"}
	a.browserRelogin = uncertain
	a.browserApprovalOutcomes[row.key()] = uncertain
	a.chromeMapping.choice = "Default"
	a.requestChromeMapping(row, true)
	complete("__chrome-profiles codex side Default " + revision)
	if a.browserRelogin != uncertain || a.browserApprovalOutcomes[row.key()] != uncertain {
		t.Fatal("changing the profile cleared the recovery guard for an unconfirmed credential write")
	}
	returnedToOverview := false
	a.ReturnOverview = func() { returnedToOverview = true }
	retainedEditor := a.chromeMapping
	reader := a.Reader
	a.Reader = nil // The fixture has no App settings inventory runner.
	a.projectAccountReturn = nil
	a.managementSection = managementApp
	view.Frame()
	view.Key(0, ui.KeyEscape)
	if !returnedToOverview || a.chromeMapping != retainedEditor {
		t.Fatal("a hidden Chrome editor intercepted Escape in App settings")
	}
	a.Reader = reader
	a.managementSection = managementAccount
	view.Frame()
	closeButton, ok := view.AccessByRole(ui.RoleButton, a.text("chromeMappingClose"))
	if !ok {
		t.Fatal("the editor's close action disappeared with reading details collapsed")
	}
	view.ClickAt(closeButton.Bounds.X+closeButton.Bounds.W/2, closeButton.Bounds.Y+closeButton.Bounds.H/2)
	if node, ok := view.AccessByRole(ui.RoleDisclosure, details); !ok || !node.Expanded || !view.Focused(mapping) {
		t.Fatal("closing the editor did not reveal and focus its entry", node)
	}
}
