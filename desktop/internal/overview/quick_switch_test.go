package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestOverviewOneClickHandsOffOpenCodex(t *testing.T) {
	for _, tc := range []struct {
		name             string
		desktopOpen      bool
		selectionChanged bool
	}{
		{name: "terminals with a concurrent quota update"},
		{name: "ChatGPT status changes after first preview", desktopOpen: true},
		{name: "selection changes before preview", selectionChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desktopOpen := tc.desktopOpen
			updates := make(chan func(), 4)
			requests := make(chan runner.ReadRequest, 4)
			a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				requests <- request
				preview := slices.Contains(request.Args, "--dry-run")
				raw := switchJSON(preview, true)
				if desktopOpen && !slices.Contains(request.Args, "--yes") {
					raw = strings.Replace(raw, `"residents":[`, `"residents":[{"kind":"desktop_app","observed":"running","outcome":"planned"},`, 1)
				}
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			reader, err := NewReader(a.Switcher.binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				requests <- request
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[{"tool":"codex","account":"main","active":false},{"tool":"codex","account":"side","active":true}],"global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"side"}]}`)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.Reader = reader
			a.connectOverview()
			a.Publish = func(fn func()) { updates <- fn }
			for i := range a.Accounts {
				a.Accounts[i].setGlobalSelection(map[string]string{})
			}
			setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
			a.chooseFilter("codex")
			view := ui.NewTester(a.View, 450, 620)
			if err := view.Click("Make active globally · codex / side"); err != nil {
				t.Fatal(err)
			}
			if a.quickSwitchOpen || !a.overviewSwitchPending("codex/side") {
				t.Fatal("the click should show progress in the list while checking")
			}
			mainActive, sideActive := !tc.selectionChanged, tc.selectionChanged
			selected := "main"
			if tc.selectionChanged {
				selected = "side"
			}
			a.applyQuota(quotaSnapshot{
				SelectionState: "known", Isolated: &[]isolatedSelection{},
				Selection: &[]globalSelection{{Tool: "codex", Mode: "shared", Account: selected}},
				Accounts: []quotaAccount{
					{Tool: "codex", Name: "main", Active: &mainActive},
					{Tool: "codex", Name: "side", Active: &sideActive},
				},
			})
			receiveUpdate(t, updates)()
			if req := <-requests; !slices.Equal(req.Args, []string{"use", "-s", "--json", "--dry-run", "codex", "side"}) {
				t.Fatal("unexpected one-click preview", req.Args)
			}
			if tc.selectionChanged {
				view.Frame()
				if !a.quickSwitchOpen || a.switchApplying || !view.HasText(a.text("quickSwitchReviewStale")) {
					t.Fatal("selection change should retain the target for review and prevent an automatic apply")
				}
				if err := view.Click(a.text("quickSwitchBack")); err != nil {
					t.Fatal(err)
				}
				if a.focusTarget != "account:codex/side" {
					t.Fatal("Back should focus the selected row, whose switch action is now a check")
				}
				return
			}
			if desktopOpen {
				if !a.quickSwitchOpen || a.switchApplying {
					t.Fatal("ChatGPT was not held for explicit confirmation")
				}
				receiveUpdate(t, updates)()
				if req := <-requests; !slices.Contains(req.Args, "--yes") || !slices.Contains(req.Args, "--dry-run") {
					t.Fatal("warning should be based on the desktop-restart preview", req.Args)
				}
				view.Frame()
				if !view.HasText(a.text("quickSwitchDesktopWarning")) {
					t.Fatal("explicit ChatGPT interruption warning is missing")
				}
				if err := view.Click(a.text("quickSwitchApplyDesktop")); err != nil {
					t.Fatal(err)
				}
			} else if !a.switchApplying || a.quickSwitchOpen || a.quickSwitchPrevious.Account != "main" {
				t.Fatal("the managed-terminal apply did not start inline")
			}
			receiveUpdate(t, updates)()
			if req := <-requests; slices.Contains(req.Args, "--no-restart") || slices.Contains(req.Args, "--dry-run") ||
				slices.Contains(req.Args, "--yes") != desktopOpen {
				t.Fatal("unexpected final apply arguments", req.Args)
			}
			if a.switchResult == nil || !a.switchResult.Applied || a.globalSwitchSelected(Account{Tool: "codex", Name: "side"}) {
				t.Fatal("CLI application alone must not mark an account as confirmed")
			}
			receiveUpdate(t, updates)()
			if req := <-requests; !slices.Contains(req.Args, "--cached-only") {
				t.Fatal("missing read-only selection confirmation", req.Args)
			}
			if desktopOpen {
				if err := view.Click(a.text("quickSwitchBack")); err != nil {
					t.Fatal(err)
				}
			}
			view.Frame()
			if !strings.Contains(accountDisclosure(t, a.Japanese, view, "codex / side").Name, a.text("activeCompact")) ||
				strings.Contains(accountDisclosure(t, a.Japanese, view, "codex / main").Name, a.text("activeCompact")) {
				t.Fatal("confirmed selection did not move the active marker")
			}
		})
	}
}

func TestQuickSwitchListFirst(t *testing.T) {
	updates := make(chan func(), 4)
	requests := make(chan runner.ReadRequest, 4)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(switchJSON(slices.Contains(request.Args, "--dry-run"), false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	managed := false
	a.Manage = func() { managed = true }
	tt := ui.NewTester(a.View, 360, 1200)
	a.chooseFilter("codex")
	a.Japanese = true
	tt.Frame()
	if _, ok := tt.Access("切替の確認 codex / side (グローバル・共有モード)"); !ok {
		t.Fatal("Japanese list action omitted the localized scope")
	}
	a.Japanese = false
	tt.Frame()
	switchLabel := "Review switch to codex / side (Global / shared)"
	switchAction, ok := tt.Access(switchLabel)
	if !ok {
		t.Fatal("initial list has no dedicated global switch action")
	}
	row := accountDisclosure(t, a.Japanese, tt, "codex / side").Bounds
	button := switchAction.Bounds
	if button.W != 24 || button.H != 24 || math.Abs(float64(button.Y+button.H/2-row.Y-row.H/2)) > 1 {
		t.Fatalf("expected a 24-point switch centered on its account row, got %v with row %v", button, row)
	}
	for _, state := range []struct {
		loading, toDemo, failed, collecting, applyingPin bool
		reason                                           string
	}{
		{loading: true},
		{failed: true},
		{loading: true, toDemo: true, reason: "The overview is changing to the demo."},
		{collecting: true, reason: "Collection settings are changing."},
		{applyingPin: true, reason: "Another operation is in progress."},
		{},
	} {
		a.loading, a.cliIntent, a.failed, a.collectionBusy = state.loading, state.loading && !state.toDemo, state.failed, state.collecting
		a.pinOperation = nil
		if state.applyingPin {
			a.pinOperation = &projectPinOperation{running: true}
		}
		tt.Frame()
		action, found := tt.AccessByRole(ui.RoleButton, switchLabel)
		if !found || action.Bounds != switchAction.Bounds || action.Disabled != (state.reason != "") {
			t.Fatalf("state %+v moved the switch action from %v to %v or changed its availability (disabled=%t)", state, switchAction.Bounds, action.Bounds, action.Disabled)
		}
		if state.reason == "" {
			continue
		}
		x, y := action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2
		tt.Move(x, y)
		tt.Advance(time.Second)
		if action.Focusable || action.Description != state.reason || !tt.HasText("Switching is paused. "+state.reason) {
			t.Errorf("disabled switch did not explain %q: %+v, texts %q", state.reason, action, tt.Texts())
		}
		tt.ClickAt(x, y)
		tt.Move(0, 0)
		if a.quickSwitchOpen || len(requests) != 0 {
			t.Fatal("disabled switch accepted a click")
		}
	}
	tt.Move(switchAction.Bounds.X+switchAction.Bounds.W/2, switchAction.Bounds.Y+switchAction.Bounds.H/2)
	tt.Advance(time.Second)
	if !tt.HasText(switchLabel) {
		t.Fatal("global switch scope is missing from the icon tooltip")
	}
	tt.Move(0, 0)
	if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "codex / side").Name); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if len(requests) != 0 || len(updates) != 0 {
		t.Fatal("ordinary inspection requested a switch")
	}
	if err := tt.Click("Review switch to codex / side (Global / shared)"); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if !a.quickSwitchOpen || a.detailOpen || a.switchPlan == nil || !a.switchPlan.Confirmed || a.switchApplying || managed || !tt.Focused(a.text("quickSwitchBack")) {
		t.Fatal("dedicated action did not prepare a separate, focused in-panel review")
	}
	request := <-requests
	want := []string{"use", "-s", "--json", "--dry-run", "--no-restart", "codex", "side"}
	if !reflect.DeepEqual(request.Args, want) || request.Dir != filepath.Dir(a.Switcher.binary) || request.Binary != a.Switcher.binary || len(requests) != 0 {
		t.Fatalf("unexpected dedicated preview: %+v", request)
	}
	if apply, ok := tt.Access(a.text("quickSwitchApply")); !ok || apply.Disabled || tt.Focused(a.text("quickSwitchApply")) {
		t.Fatal("matching preview did not enable separate Apply without stealing focus")
	}
	if err := tt.Click(a.text("quickSwitchApply")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	request = <-requests
	want = []string{"use", "-s", "--json", "--no-restart", "codex", "side"}
	if !reflect.DeepEqual(request.Args, want) || len(requests) != 0 || managed || a.switchResult == nil || !a.switchResult.Applied || !appliedResult(tt, a) || tt.HasText(a.text("quickSwitchApply")) {
		t.Fatal("second intentional action did not apply exactly the reviewed operation", request)
	}
}

func TestQuickSwitchExplainsPreviewDiscardedByWatch(t *testing.T) {
	updates := make(chan func(), 2)
	requests := make(chan runner.ReadRequest, 2)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(switchJSON(true, false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.Japanese = true
	a.chooseFilter("codex")
	tt := ui.NewTester(a.View, 450, 500)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click(a.quickSwitchLabel(switchTarget{Tool: "codex", Account: "side"}))
	receiveUpdate(t, updates)()
	<-requests
	tt.Frame()
	click(a.text("quickSwitchDetails"))
	snapshot := quotaSnapshot{
		Phase: "complete", RefreshProjection: true, SelectionState: "unknown",
		Accounts: []quotaAccount{{Tool: "codex", Name: "main"}, {Tool: "codex", Name: "side"}},
	}
	const notice = "アカウント情報が更新されました。切替の計画をもう一度確認してください。"
	for range 2 {
		a.applyQuota(snapshot)
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleStatus, notice); !ok {
			t.Fatal("discarded preview has no explanation", tt.Texts())
		}
		if _, ok := tt.Access(a.text("switchPreview")); !ok {
			t.Fatal("preview retry is missing")
		}
		if button, ok := tt.Access(a.text("quickSwitchApply")); !ok || !button.Disabled || len(requests) != 0 {
			t.Fatal("a refresh enabled Apply or started a new command")
		}
	}
	if !tt.Focused(a.text("switchPreview")) {
		t.Fatal("the retry did not inherit focus from the discarded plan")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(ui.Shift, ui.KeyTab)
	restart := a.text("quickSwitchRestart")
	if !tt.Focused(restart) {
		t.Fatal("keyboard could not move away from the pending retry")
	}
	receiveUpdate(t, updates)()
	<-requests
	tt.Frame()
	if !tt.Focused(restart) {
		t.Fatal("completion of the replacement preview moved keyboard focus")
	}
	if tt.HasText(notice) || a.quickSwitchDetails {
		t.Fatal("replacement preview kept the prior plan's feedback or disclosure")
	}
	if button, ok := tt.Access(a.text("quickSwitchApply")); !ok || button.Disabled {
		t.Fatal("a fresh matching preview did not re-enable Apply")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("quickSwitchDetails")) {
		t.Fatal("keyboard could not return to the plan details")
	}
	missing := snapshot
	missing.Accounts = missing.Accounts[:1]
	a.applyQuota(missing)
	tt.Frame()
	if !tt.Focused(a.text("quickSwitchBack")) {
		t.Fatal("focus did not move to Back when the plan and its account disappeared")
	}
	a.applyQuota(snapshot)
	tt.Frame()
	if !tt.Focused(a.text("quickSwitchBack")) || !tt.HasText(a.text("switchPreview")) || len(requests) != 0 {
		t.Fatal("restoring the account moved focus or started another preview")
	}
}

func TestQuickSwitchRequiresPreviewForNewEnvironment(t *testing.T) {
	updates := make(chan func(), 4)
	requests := make(chan runner.ReadRequest, 4)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		preview := slices.Contains(request.Args, "--dry-run")
		if request.Args[1] == "-i" {
			return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"ok":true,"dry_run":%t,"fragment":"/test/mise/kagikae.toml","results":[{"tool":"codex","account":"side","home":"/test/global/codex/side"}]}`, preview)}, nil
		}
		return runner.ReadResult{Stdout: []byte(switchJSON(preview, false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.Japanese = true
	a.chooseFilter("codex")
	tt := ui.NewTester(a.View, 450, 500)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}

	click("切替の確認 codex / side (グローバル・共有モード)")
	lateShared := receiveUpdate(t, updates)
	if request := <-requests; request.Args[1] != "-s" {
		t.Fatal("initial review did not request shared preview", request)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("共有環境") {
		t.Fatal("keyboard traversal did not enter the selected environment")
	}
	tt.Key(0, ui.KeyRight)
	if !tt.Focused("独立環境") {
		t.Fatal("moving right did not focus the isolated environment")
	}
	lateShared()
	tt.Frame()
	if a.quickSwitchTarget.Mode != switchIsolated || a.switchPlan != nil || a.switchPreviewing || !tt.HasText(a.text("switchIsolatedImpact")) {
		t.Fatal("mode change did not discard the outstanding preview or show its impact")
	}
	if apply, ok := tt.Access(a.text("quickSwitchApply")); !ok || !apply.Disabled {
		t.Fatal("an unreviewed isolated switch could be applied")
	}
	if _, ok := tt.Access(a.text("quickSwitchRestart")); ok || len(requests) != 0 {
		t.Fatal("mode change offered restart or implicitly previewed isolated mode")
	}

	click(a.text("switchPreview"))
	receiveUpdate(t, updates)()
	tt.Frame()
	want := []string{"use", "-i", "--json", "--dry-run", "--no-restart", "codex", "side"}
	if request := <-requests; !slices.Equal(request.Args, want) {
		t.Fatal("wrong isolated preview", request)
	}
	click(a.text("quickSwitchApply"))
	receiveUpdate(t, updates)()
	tt.Frame()
	want = []string{"use", "-i", "--json", "--no-restart", "codex", "side"}
	if request := <-requests; !slices.Equal(request.Args, want) {
		t.Fatal("apply did not keep the preview environment", request)
	}
	if !tt.HasText(a.text("switchIsolatedApplied")) || tt.HasText(a.text("switchAppliedResult")) {
		t.Fatal("result did not explain how to use the isolated environment")
	}
}

func TestIsolatedSwitchManualReadbackWithoutCollection(t *testing.T) {
	for _, test := range []struct {
		name, isolated, wantMode string
	}{
		{"known selection", `,"global_isolated":[{"tool":"codex","account":"side","home":"/fixture/isolated/side"}],"global_selection":[{"tool":"codex","mode":"isolated","account":"side"}]`, "isolated"},
		{"missing selection", "", "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if !slices.Equal(request.Args, []string{"use", "-i", "--json", "--no-restart", "codex", "side"}) {
					t.Error("unexpected isolated apply", request.Args)
				}
				return runner.ReadResult{Stdout: []byte(strings.Replace(isolatedSwitchReportJSON, `"dry_run":true`, `"dry_run":false`, 1))}, nil
			})
			prefs := CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}
			if err := prefs.Save(false); err != nil {
				t.Fatal(err)
			}
			collector, err := NewCollector(a.Switcher.binary, func(string) (runner.WatchProcess, error) {
				t.Error("stopped collection started a watch")
				return nil, errRead
			}, a.Reader.run)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.ConfigureCollection(collector, prefs); err != nil {
				t.Fatal(err)
			}
			updates := make(chan func(), 1)
			requests := make(chan runner.ReadRequest, 1)
			a.Publish = func(fn func()) { updates <- fn }
			listing := `{"schema_version":1,"accounts":[{"tool":"codex","account":"main","active":true},{"tool":"codex","account":"side","active":false}]` + test.isolated + "}"
			a.Reader, err = NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				requests <- request
				return runner.ReadResult{Stdout: []byte(listing)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.chooseFilter("codex")
			target := switchTarget{Tool: "codex", Account: "side", Mode: switchIsolated}
			a.quickSwitchTarget = &target
			a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Preview: true}
			a.applySwitch()
			receiveUpdate(t, updates)()
			drainCollection(t, updates, func() bool { return !a.loading })
			if request := <-requests; !slices.Contains(request.Args, "--cached-only") {
				t.Fatal("automatic readback did not use the cached CLI listing", request.Args)
			}
			a.showQuickSwitchOperation()
			tt := ui.NewTester(a.View, 450, 500)
			if err := tt.Click(a.text("quickSwitchReadState")); err != nil {
				t.Fatal(err)
			}
			drainCollection(t, updates, func() bool { return a.quickSwitchReadStatus != "quickSwitchReading" })
			tt.Frame()
			if !tt.HasText(a.text("switchIsolatedApplied")) || a.collectionEnabled || a.collectionState != "stopped" {
				t.Fatal("manual read changed the collection choice or erased the switch report")
			}
			want := a.text("quickSwitchSelectionUnknown")
			if test.wantMode == "isolated" {
				want = fmt.Sprintf(a.text("quickSwitchSelectionMatches"), "codex / side", a.switchScope(target))
			}
			if _, ok := tt.AccessByRole(ui.RoleStatus, want); !ok {
				t.Fatal("the isolated readback was not reported", tt.Texts())
			}
			if err := tt.Click(a.text("quickSwitchBack")); err != nil {
				t.Fatal(err)
			}
			if len(a.Accounts) != 2 || a.Accounts[1].key() != "codex/side" {
				t.Fatalf("manual listing did not preserve the two fixtures and target: %v", a.Accounts)
			}
			if a.Accounts[1].GlobalMode != test.wantMode || !tt.HasText(a.text("sharedRecorded")) || tt.HasText(a.text("activeCompact")) ||
				tt.HasText(a.text("isolatedGlobal")) != (test.wantMode == "isolated") {
				t.Fatal("manual listing misidentified the effective global environment", tt.Texts())
			}
			if request := <-requests; !slices.Equal(request.Args, []string{"ls", "account", "--cached-only", "--json"}) {
				t.Fatal("switch readback did not use the local/cache account listing", request.Args)
			}
		})
	}
}

func TestQuickSwitchReadbackSeparatesApplyFromRecordedSelection(t *testing.T) {
	for _, tc := range []struct {
		name, anotherActive, globalIsolated, decision, want string
		partial, unconfirmed                                bool
	}{
		{"matches", "false", "[]", `"mode":"shared","account":"side"`, "Recorded selection confirmed: codex / side · Global / shared", false, false},
		{"matches after uncertain apply", "false", "[]", `"mode":"shared","account":"side"`, "Recorded selection confirmed: codex / side · Global / shared", false, true},
		{"different mode", "false", `[{"tool":"codex","account":"side","home":"/fixture/side"}]`, `"mode":"isolated","account":"side"`, "Recorded selection differs from the switch target: codex / side · Global / isolated", false, false},
		{"ambiguous shared account", "true", "[]", `"mode":"unknown"`, "Could not verify the recorded selection.", false, false},
		{"partial inventory", "false", "[]", `"mode":"shared","account":"side"`, "Could not verify the recorded selection.", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(false)
			a.switchResult = &switchOutcome{Target: switchTarget{Tool: "codex", Account: "side", Restart: true}, Confirmed: !tc.unconfirmed, Applied: !tc.unconfirmed}
			a.showQuickSwitchOperation()
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) {
					t.Error("unexpected readback command", req.Args)
				}
				inventory := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"codex","account":"side","active":true},{"tool":"codex","account":"main","active":%s}],"global_isolated":%s,"global_selection":[{"tool":"codex",%s}]}`, tc.anotherActive, tc.globalIsolated, tc.decision)
				return runner.ReadResult{Stdout: []byte(inventory), Warning: tc.partial}, nil
			})
			view := ui.NewTester(a.View, 360, 600)
			action := "quickSwitchCheckSelection"
			if tc.unconfirmed {
				action = "quickSwitchReadState"
			}
			if err := view.Click(a.text(action)); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			view.Frame()
			outcome := appliedResult(view, a)
			if tc.unconfirmed {
				outcome = view.HasText(a.text("switchUnknown"))
			}
			if _, ok := view.AccessByRole(ui.RoleStatus, tc.want); !ok || !outcome {
				t.Fatal("the explicit read must report selection separately from Apply", view.Texts())
			}
			known := !tc.partial && tc.anotherActive == "false"
			if view.HasText(a.text("quickSwitchSessionImpact")) != (known && tc.globalIsolated == "[]") ||
				view.HasText(a.text("switchIsolatedSessionImpact")) != (known && tc.globalIsolated != "[]") {
				t.Fatal("session guidance must follow the observed mode", view.Texts())
			}
			if known {
				impact := "quickSwitchSessionImpact"
				if tc.globalIsolated != "[]" {
					impact = "switchIsolatedSessionImpact"
				}
				for _, japanese := range []bool{false, true} {
					a.Japanese = japanese
					for _, width := range []int{360, 450} {
						scaled := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
						node, ok := scaled.Access(a.text(impact))
						if !ok || node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > float32(width)+1 {
							t.Fatalf("readback guidance exceeded width %d (Japanese=%t): %+v", width, japanese, node)
						}
					}
				}
			}
		})
	}
}

func TestQuickSwitchReadbackWaitsForItsOwnInventoryDuringCollection(t *testing.T) {
	a := New(false)
	a.switchResult = &switchOutcome{Target: switchTarget{Tool: "codex", Account: "side"}, Confirmed: true, Applied: true}
	a.showQuickSwitchOperation()
	a.Collector = &Collector{}
	a.collectionEnabled = true
	a.collectionState = "collecting"
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) {
			t.Error("unexpected CLI route", req.Args)
		}
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[{"tool":"codex","account":"side","active":true}],"global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"side"}]}`)}, nil
	})
	view := ui.NewTester(a.View, 450, 600)
	if err := view.Click(a.text("quickSwitchCheckLocalSelection")); err != nil {
		t.Fatal(err)
	}
	active := true
	snapshot := quotaSnapshot{
		ObservedAt: time.Now().Add(time.Minute), SelectionState: "known", Isolated: &[]isolatedSelection{},
		Selection: &[]globalSelection{{Tool: "codex", Mode: "shared", Account: "main"}},
		Accounts:  []quotaAccount{{Tool: "codex", Name: "main", Active: &active}},
	}
	a.applyQuota(snapshot)
	if a.quickSwitchReadStatus != "quickSwitchReading" {
		t.Fatal("scheduled watch update affected the explicit readback")
	}
	receiveUpdate(t, updates)()
	if a.quickSwitchReadStatus != "quickSwitchSelectionMatches" || a.quickSwitchObservedSelection.Account != "side" ||
		a.quickSwitchReadCancel != nil || !a.Accounts[0].Active || a.Accounts[0].Name != "main" {
		t.Fatal("explicit readback borrowed or replaced the watch selection", a.quickSwitchReadStatus)
	}
	a.accountInventory.watchConflict = true
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.accountInventory.cancel = cancel
	view.Frame()
	if err := view.Click(a.text("quickSwitchCheckLocalSelection")); err != nil {
		t.Fatal("an inventory check must not disable the completed result's selection check", err)
	}
	receiveUpdate(t, updates)()
	if a.quickSwitchReadStatus != "quickSwitchSelectionMatches" || a.quickSwitchObservedSelection.Account != "side" || !a.accountInventory.watchConflict {
		t.Fatal("the completed result check did not preserve its independent readback and feedback", a.quickSwitchReadStatus)
	}
}

func TestQuickSwitchReviewIndependentOfManagement(t *testing.T) {
	for _, tool := range []string{"codex", "claude"} {
		for _, change := range []string{"account", "tool", "project", "management closed"} {
			t.Run(tool+"/"+change, func(t *testing.T) {
				updates := make(chan func(), 2)
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					return runner.ReadResult{Stdout: []byte(switchToolJSON(tool, true, false))}, nil
				})
				a.Publish = func(fn func()) { updates <- fn }
				a.startQuickSwitch(tool + "/side")
				switch change {
				case "account":
					a.SetManagementAccount(map[string]string{"codex": "claude/main", "claude": "codex/side"}[tool])
				case "tool":
					a.setSessionTool(map[string]string{"codex": "claude", "claude": "codex"}[tool])
				case "project":
					a.setProject(t.TempDir())
				case "management closed":
					a.CloseManagement()
				}
				receiveUpdate(t, updates)()
				if a.switchPlan == nil || !a.switchPlan.Confirmed || a.switchPlan.Target != (switchTarget{Tool: tool, Account: "side"}) {
					t.Fatal("unrelated inspection cancelled or retargeted quick review")
				}
				if tool == "claude" {
					plan := a.switchPlan
					a.setSwitchRestart(true)
					if a.quickSwitchTarget.Restart || a.switchPlan != plan {
						t.Fatal("Claude policy setter created a restart intent or invalidated an unchanged policy")
					}
				}
				a.backFromQuickSwitch()
				if a.switchPlan != nil || a.quickSwitchTarget != nil || a.quickSwitchOpen {
					t.Fatal("Back retained an applicable quick preview")
				}
			})
		}
	}
}

func TestQuickSwitchPolicyRequiresAnotherExplicitPreview(t *testing.T) {
	updates := make(chan func(), 4)
	requests := make(chan runner.ReadRequest, 4)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(switchJSON(true, slices.Contains(request.Args, "--yes")))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.Japanese = true
	a.startQuickSwitch("codex/side")
	receiveUpdate(t, updates)()
	<-requests
	tt := ui.NewTester(a.View, 360, 500)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("共有環境") {
		t.Fatal("keyboard did not reach the selected environment")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("quickSwitchRestart")) {
		t.Fatal("keyboard did not reach the restart choice")
	}
	tt.Key(0, ui.KeySpace)
	apply, ok := tt.Access(a.text("quickSwitchApply"))
	if !ok || !apply.Disabled || a.switchPlan != nil || a.switchPreviewing || !a.quickSwitchTarget.Restart || len(requests) != 0 {
		t.Fatal("restart choice reused a preview, applied, or requested an implicit preview")
	}
	a.applySwitch()
	if a.switchApplying {
		t.Fatal("invalidated policy preview applied")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("switchPreview")) {
		t.Fatal("keyboard did not reach Preview")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.Focused(a.text("switchPreviewing")) {
		t.Fatal("focus left the pending review")
	}
	tt.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	tt.Frame()
	request := <-requests
	if !reflect.DeepEqual(request.Args, []string{"use", "-s", "--json", "--dry-run", "--yes", "codex", "side"}) {
		t.Fatal("restart preview changed more than policy", request)
	}
	details := a.text("quickSwitchDetails")
	if !tt.Focused(details) {
		t.Fatal("focus did not stay with the completed review")
	}
	tt.Key(0, ui.KeySpace)
	if !a.quickSwitchDetails {
		t.Fatal("keyboard did not expand the review details")
	}
	tt.Key(0, ui.KeyTab)
	plan := a.switchPlan
	tt.Key(0, ui.KeyEscape)
	if !a.quickSwitchOpen || a.quickSwitchDetails || a.switchPlan != plan || !tt.Focused(details) || len(requests) != 0 {
		t.Fatal("Escape did not collapse details and restore focus without changing the plan")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("quickSwitchApplyDesktop")) || a.switchApplying || len(requests) != 0 {
		t.Fatal("keyboard did not reach Apply without issuing it")
	}
	a.backFromQuickSwitch()
	a.startQuickSwitch("codex/side")
	receiveUpdate(t, updates)()
	if request = <-requests; !slices.Contains(request.Args, "--no-restart") || a.quickSwitchTarget.Restart {
		t.Fatal("another operation silently retained restart opt-in")
	}
}

func TestQuickSwitchLatePreviewAndInventoryLoss(t *testing.T) {
	for _, change := range []string{"back", "restart", "inventory", "demo", "demo loading"} {
		t.Run(change, func(t *testing.T) {
			updates := make(chan func(), 2)
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
			})
			a.Publish = func(fn func()) { updates <- fn }
			a.startQuickSwitch("codex/side")
			late := receiveUpdate(t, updates)
			switch change {
			case "back":
				a.backFromQuickSwitch()
			case "restart":
				a.setSwitchRestart(true)
			case "inventory":
				a.Accounts = nil
			case "demo":
				a.live = false
			case "demo loading":
				a.loading = true
			}
			late()
			a.applySwitch()
			if a.switchApplying || a.switchPreviewing || a.switchPlan != nil {
				t.Fatal("late or unavailable-inventory review became applicable")
			}
		})
	}
}

func TestQuickSwitchEligibilityAndPreviewFailure(t *testing.T) {
	for _, name := range []string{"-", "--", "--config", "--yes", "missing"} {
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Error("unsupported quick target invoked the runner")
			return runner.ReadResult{}, nil
		})
		a.Publish = func(fn func()) { fn() }
		if name != "missing" {
			a.Accounts = []Account{{Tool: "codex", Name: name}}
		}
		a.startQuickSwitch("codex/" + name)
		if a.quickSwitchOpen || a.switchPreviewing {
			t.Fatal("unsupported quick target opened execution review", name)
		}
	}
	for _, state := range []string{"demo", "unsupported tool", "missing switcher", "failed preview", "cancelled preview"} {
		t.Run(state, func(t *testing.T) {
			updates := make(chan func(), 2)
			a := switchApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
				if state == "cancelled preview" {
					<-ctx.Done()
					return runner.ReadResult{}, ctx.Err()
				}
				return runner.ReadResult{Stdout: []byte("private credential diagnostic")}, nil
			})
			a.Publish = func(fn func()) { updates <- fn }
			key := "codex/side"
			switch state {
			case "demo":
				a.live = false
			case "unsupported tool":
				key = "opencode/main"
			case "missing switcher":
				a.Switcher = nil
			}
			a.startQuickSwitch(key)
			if !strings.Contains(state, "preview") {
				if a.quickSwitchOpen || a.switchPreviewing {
					t.Fatal("ineligible quick target opened review")
				}
				return
			}
			if state == "cancelled preview" {
				a.switchCancel()
			}
			receiveUpdate(t, updates)()
			tt := ui.NewTester(a.View, 360, 500)
			apply, ok := tt.Access(a.text("quickSwitchApply"))
			if !ok || !apply.Disabled || !tt.HasText(a.text("switchPreviewFailed")) || !tt.HasText(a.text("switchPreview")) || tt.HasText("private credential diagnostic") {
				t.Fatal("failed preview enabled Apply or removed retry")
			}
		})
	}
}

func TestQuickSwitchRunningAndHiddenResult(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirmed%t", confirmed), func(t *testing.T) {
			updates := make(chan func(), 4)
			requests := make(chan runner.ReadRequest, 4)
			started, release := make(chan struct{}), make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			a := switchApp(t, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				requests <- request
				preview := slices.Contains(request.Args, "--dry-run")
				if !preview {
					if _, deadline := ctx.Deadline(); deadline {
						t.Error("quick Apply inherited a read deadline")
					}
					close(started)
					<-release
					if ctx.Err() != nil {
						t.Error("hiding cancelled app-owned Apply")
					}
					if !confirmed {
						return runner.ReadResult{Stdout: []byte("private credential diagnostic")}, errRead
					}
				}
				return runner.ReadResult{Stdout: []byte(switchJSON(preview, false))}, nil
			})
			a.Publish = func(fn func()) { updates <- fn }
			a.chooseFilter("codex")
			a.startQuickSwitch("codex/side")
			receiveUpdate(t, updates)()
			a.applySwitch()
			waitSignal(t, started, "quick Apply did not start")
			if a.CanQuit() {
				t.Fatal("quick Apply bypassed Quit guard")
			}
			a.backFromQuickSwitch()
			a.CloseOverview()
			a.CloseManagement()
			a.SetManagementAccount("claude/main")
			a.openDetail("codex/main")
			a.startQuickSwitch("codex/main")
			a.refresh(false)
			tt := ui.NewTester(a.View, 450, 500)
			_, progressAction := tt.AccessByRole(ui.RoleButton, a.text("quickSwitchViewProgress"))
			if !a.live || !a.switchApplying || !progressAction || !tt.HasText(a.text("quickSwitchRunning")) || a.switchRunningTarget != (switchTarget{Tool: "codex", Account: "side"}) {
				t.Fatal("navigation retargeted, hid or cancelled quick Apply")
			}
			close(release)
			receiveUpdate(t, updates)()
			tt.Frame()
			if !a.CanQuit() || a.switchResult == nil || a.switchResult.Target != (switchTarget{Tool: "codex", Account: "side"}) || a.switchResult.Confirmed != confirmed || len(requests) != 2 {
				t.Fatal("hidden terminal outcome lost its original target/policy")
			}
			node, ok := tt.Access(a.text("quickSwitchViewResult"))
			outcome := "Outcome unconfirmed"
			if confirmed {
				outcome = "CLI reported credentials applied · No restart · Some sessions may need reopening"
			}
			summary := "Last switch · codex / side / " + outcome + " / Global / shared"
			if !ok || node.Description != summary {
				t.Fatal("overview result did not show the original target and outcome", node)
			}
			if _, ok := tt.AccessByRole(ui.RoleStatus, summary); !ok {
				t.Fatal("overview status omitted the original target and outcome")
			}
			if a.detailOpen {
				tt.Key(0, ui.KeyEscape)
			}
			if err := tt.Click(a.text("quickSwitchViewResult")); err != nil {
				t.Fatal(err)
			}
			shown := tt.HasText(a.text("switchUnknown"))
			if confirmed {
				shown = appliedResult(tt, a)
			}
			context := tt.HasText("Global / shared · Restart not allowed")
			if confirmed {
				context = appliedContext(tt, a, "Global / shared", "Restart not allowed")
			}
			if !shown || !tt.HasText("Last operation · codex / side") || !context || tt.HasText(a.text("quickSwitchApply")) || tt.HasText("private credential diagnostic") || len(requests) != 2 {
				t.Fatal("reopening repeated execution or misreported its outcome", tt.Texts())
			}
			if confirmed {
				// The result adds one Tab stop for its help, and Escape still returns from it.
				// One cycle runs from Back until focus returns to it.
				stops := tabStops(tt, 8)
				cycle := slices.IndexFunc(stops, func(n ui.AccessInfo) bool { return n.Name == a.text("quickSwitchBack") })
				if cycle < 0 {
					t.Fatalf("Tab did not cycle back to Back: %+v", stops)
				}
				help, helpAt := 0, -1
				for i, stop := range stops[:cycle] {
					if strings.Contains(stop.Description, "Restart not allowed") || strings.Contains(stop.Description, a.text("quickSwitchApplied")) {
						help, helpAt = help+1, i
					}
				}
				if help != 1 || stops[helpAt].Role != ui.RoleStatus || stops[helpAt].Name != a.text("switchAppliedResult") {
					t.Fatalf("result help needs exactly one Tab stop, on the status: %+v", stops[:cycle])
				}
				for i := 0; i < len(stops) && !tt.Focused(a.text("switchAppliedResult")); i++ {
					tt.Key(0, ui.KeyTab)
				}
				if !tt.Focused(a.text("switchAppliedResult")) {
					t.Fatal("Tab did not return to the result status")
				}
				tip := a.text("quickSwitchApplied") + " · Restart not allowed"
				tt.Advance(time.Second)
				if !tt.HasText(tip) {
					t.Fatal("keyboard focus did not show the result help", tt.Texts())
				}
				// Escape first hides that help in place, as other focused help does.
				tt.Key(0, ui.KeyEscape)
				tt.KeyUp(ui.KeyEscape)
				tt.Frame()
				if tt.HasText(tip) || !a.quickSwitchOpen || !tt.Focused(a.text("switchAppliedResult")) {
					t.Fatal("Escape did not dismiss the result help in place")
				}
			}
			tt.Key(0, ui.KeyEscape)
			if a.quickSwitchOpen || !tt.Focused(a.text("quickSwitchViewResult")) {
				t.Fatal("returning from result lost its source action")
			}
			if err := tt.Click(a.text("quickSwitchViewResult")); err != nil {
				t.Fatal(err)
			}
			if !tt.Focused(a.text("quickSwitchBack")) {
				t.Fatal("opening the result did not focus Back")
			}
			tt.KeyDown(ui.KeyEnter)
			tt.KeyRepeat(0, ui.KeyEnter)
			tt.KeyUp(ui.KeyEnter)
			if a.quickSwitchOpen || !tt.Focused(a.text("quickSwitchViewResult")) || len(requests) != 2 {
				t.Fatal("holding Enter on Back reopened the result or lost its source focus")
			}
		})
	}
}

func TestQuickSwitchBackRestoresSourceAndRejectsLatePreview(t *testing.T) {
	updates := make(chan func(), 2)
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.chooseFilter("codex")
	a.selected = "codex/main"
	for i := range 8 {
		row := a.Accounts[2]
		row.Name = fmt.Sprintf("alt%d", i)
		a.Accounts = append(a.Accounts, row)
	}
	tt := ui.NewTester(a.View, 360, 500)
	a.listScroll.Y = a.listScroll.MaxY
	tt.Frame()
	scroll := a.listScroll.Y
	if scroll <= 0 {
		t.Fatal("scroll regression fixture did not scroll")
	}
	if err := tt.Click("Review switch to codex / side (Global / shared)"); err != nil {
		t.Fatal(err)
	}
	late := receiveUpdate(t, updates)
	tt.Key(0, ui.KeyEscape)
	late()
	tt.Frame()
	if a.quickSwitchOpen || a.switchPlan != nil || a.filter != "codex" || a.selected != "codex/main" || !tt.Focused("Review switch to codex / side (Global / shared)") || math.Abs(float64(a.listScroll.Y-scroll)) > 1 {
		t.Fatal("Escape did not restore the source action or accepted a late preview")
	}
	const source = "Review switch to codex / side (Global / shared)"
	if err := tt.Click(source); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if a.switchPlan == nil || !tt.Focused(a.text("quickSwitchBack")) {
		t.Fatal("reopening the review did not focus Back on a completed plan")
	}
	tt.KeyDown(ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyEnter)
	tt.KeyUp(ui.KeyEnter)
	if a.quickSwitchOpen || a.switchPreviewing || a.switchPlan != nil || !tt.Focused(source) || math.Abs(float64(a.listScroll.Y-scroll)) > 1 {
		t.Fatal("holding Enter on Back reopened the review or lost its source focus")
	}
}

func TestQuickSwitchApplyPreservesKeyboardPathDuringReadback(t *testing.T) {
	updates := make(chan func(), 2)
	requests := make(chan runner.ReadRequest, 2)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(switchJSON(slices.Contains(request.Args, "--dry-run"), false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.chooseFilter("codex")
	a.selected = "codex/main"
	tt := ui.NewTester(a.View, 360, 500)
	if err := tt.Click("Review switch to codex / side (Global / shared)"); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	<-requests
	apply, back := a.text("quickSwitchApply"), a.text("quickSwitchBack")
	for i := 0; i < 10 && !tt.Focused(apply); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(apply) || a.switchApplying {
		t.Fatal("Tab did not reach the reviewed Apply action")
	}
	tt.KeyDown(ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyEnter)
	tt.KeyUp(ui.KeyEnter)
	if !a.quickSwitchOpen {
		t.Fatal("holding Enter during Apply left the switch progress view")
	}
	if !a.switchApplying || !tt.Focused(back) {
		t.Error("Apply removed keyboard focus instead of moving it to the stable Back action")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if req := <-requests; !slices.Equal(req.Args, []string{"use", "-s", "--json", "--no-restart", "codex", "side"}) {
		t.Fatal("keyboard Apply changed the reviewed scope or policy", req.Args)
	}
	if a.switchResult == nil || !a.switchResult.Confirmed || !tt.Focused(back) {
		t.Error("completed Apply lost its result or moved focus")
	}
	a.loading = true
	tt.KeyDown(ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyEnter)
	tt.KeyUp(ui.KeyEnter)
	if a.quickSwitchOpen || a.detailOpen || a.selected != "codex/main" || !accountDisclosure(t, a.Japanese, tt, "codex / side").Focused {
		t.Fatal("return during inventory read did not focus the originating account row")
	}
}

func TestQuickSwitchOverviewSeparatesRestartIssuesFromCredentialApplication(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resident switchResident
		notice   string
		japanese bool
	}{
		{"absent", switchResident{Kind: "daemon", Observed: "absent", Outcome: "none"}, "No restart", false},
		{"restarted", switchResident{Kind: "daemon", Observed: "differs", Outcome: "restarted"}, "Daemon restarted · ChatGPT reopened", false},
		{"pending", switchResident{Kind: "daemon", Observed: "differs", Outcome: "restart_pending"}, "Daemon restart pending", false},
		{"unverified", switchResident{Kind: "daemon", Observed: "differs", Outcome: "restart_unverified"}, "Daemon restart unverified", false},
		{"unknown", switchResident{Kind: "daemon", Observed: "unknown", Outcome: "warned"}, "Daemon state unknown", false},
		{"closed before restart", switchResident{Kind: "desktop_app", Observed: "running", Outcome: "none"}, "ChatGPT already closed", false},
		{"declined", switchResident{Kind: "desktop_app", Observed: "running", Outcome: "declined"}, "ChatGPT relaunch declined", false},
		{"relaunch skipped", switchResident{Kind: "desktop_app", Observed: "running", Outcome: "warned"}, "ChatGPT relaunch skipped", false},
		{"failed to reopen", switchResident{Kind: "desktop_app", Observed: "running", Outcome: "relaunch_failed"}, "ChatGPT は終了、再起動に失敗", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = tc.japanese
			target := switchTarget{Tool: "codex", Account: "side", Mode: switchShared, Restart: true}
			residents := []switchResident{tc.resident}
			restarted := tc.resident.Outcome == "restarted"
			if restarted {
				residents = append(residents, switchResident{Kind: "desktop_app", Observed: "running", Outcome: "relaunched"})
			}
			// The CLI marks every applied shared Codex result unverified for open
			// sessions, whatever the daemon reported, so decode its real shape.
			reported, err := json.Marshal(append(residents, switchResident{Kind: "session", Observed: "unknown", Outcome: "warned"}))
			if err != nil {
				t.Fatal(err)
			}
			raw := `{"schema_version":1,"ok":true,"dry_run":false,"profile":null,"results":[{"tool":"codex","account":"side","driver":"codex-auth-json","applied":true,"session_adoption":"unverified","actions":[{"kind":"file","target":"~/.codex/auth.json"}],"warnings":["restart notice"],"residents":` + string(reported) + `}]}`
			switcher, err := NewSwitcher(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			result := switcher.execute(t.Context(), target, false)
			if !result.Confirmed || !result.Applied || !result.Warning || result.SessionAdoption != "unverified" {
				t.Fatalf("CLI report did not decode as an applied, unverified switch: %+v", result)
			}
			a.switchResult = &result
			view := ui.NewTester(a.View, 360, 500)
			summary := ("Last switch" + testSeparator(a.Japanese) + "codex / side / CLI reported credentials applied" + testSeparator(a.Japanese)) + tc.notice + testSeparator(a.Japanese) + "Some sessions may need reopening"
			const adoption = "New login in open sessions unverified"
			summary += " / Global / shared"
			if tc.japanese {
				summary = "前回の切替、codex / side、CLI が認証情報の適用を報告しました、" + tc.notice + "、端末によっては要再開、グローバル・共有モード"
			}
			status, ok := view.AccessByRole(ui.RoleStatus, summary)
			if !ok || status.Offscreen {
				t.Fatalf("overview did not expose both outcomes: %+v", status)
			}
			button, ok := view.AccessByRole(ui.RoleButton, a.text("quickSwitchViewResult"))
			if !ok || button.Description != summary {
				t.Fatalf("result action did not expose the full summary: %+v", button)
			}
			if !view.HasText(tc.notice) || !view.HasText(a.text("quickSwitchSessionNotice")) ||
				view.HasText(adoption) || view.HasText(a.quickSwitchPolicy(target)) {
				t.Fatalf("visible result did not prioritize the outcome: %q", view.Texts())
			}
			if err := view.Click(a.text("quickSwitchViewResult")); err != nil {
				t.Fatal(err)
			}
			if !appliedResult(view, a) || !view.HasText(a.text("switchSessionAdoptionCheck")) {
				t.Fatalf("result detail did not report open-session adoption: %q", view.Texts())
			}
			assertSessionAdoptionStatedOnce(t, a, view.Texts())
		})
	}
}

func TestQuickSwitchBackAfterSourceDisappears(t *testing.T) {
	for _, tc := range []struct {
		name       string
		searchOpen bool
		key        ui.Key
	}{
		{"Enter with search closed", false, ui.KeyEnter},
		{"Enter with search open", true, ui.KeyEnter},
		{"Space with search open", true, ui.KeySpace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan func(), 1)
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
			})
			a.Publish = func(fn func()) { updates <- fn }
			a.chooseFilter("codex")
			if tc.searchOpen {
				a.openAccountSearch()
				a.accountQuery = "side"
				a.reconcile()
			}
			tt := ui.NewTester(a.View, 360, 500)
			if err := tt.Click("Review switch to codex / side (Global / shared)"); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			a.Accounts = slices.DeleteFunc(a.Accounts, func(row Account) bool { return row.key() == "codex/side" })
			a.reconcile()
			tt.Frame()
			if !tt.Focused(a.text("quickSwitchBack")) {
				t.Fatal("inventory change lost focus on Back")
			}
			if tc.key == ui.KeySpace {
				tt.KeyDown(ui.KeySpace)
				// Native blur can reach the app before the next view frame.
				a.BlurOverview()
				tt.KeyUp(ui.KeySpace)
				if !a.quickSwitchOpen || !tt.Focused(a.text("quickSwitchBack")) {
					t.Fatal("a release after window blur activated Back")
				}
			}
			tt.KeyDown(tc.key)
			tt.KeyRepeat(0, tc.key)
			if tc.key == ui.KeySpace {
				// The platform sends repeated Space as text whenever a search field has focus.
				if active, _ := tt.TextInputActive(); active {
					tt.Type(" ")
				}
				if !a.quickSwitchOpen || !tt.Focused(a.text("quickSwitchBack")) {
					t.Error("holding Space navigated before release")
				}
			}
			tt.KeyUp(tc.key)
			role := ui.RoleButton
			if tc.searchOpen {
				role = ui.RoleTextField
			}
			control, ok := tt.AccessByRole(role, a.text("accountSearch"))
			if a.quickSwitchOpen || !ok || !control.Focused || a.accountSearchOpen != tc.searchOpen {
				t.Fatalf("Back did not return focus to the account search: %+v", control)
			}
			if tc.searchOpen && a.accountQuery != "side" {
				t.Fatalf("returning to search changed the query to %q", a.accountQuery)
			}
			if tc.key == ui.KeySpace {
				tt.Type(" x")
				if a.accountQuery != "side x" {
					t.Fatalf("search did not accept intentional text after Back: %q", a.accountQuery)
				}
			}
		})
	}
}

func TestQuickSwitchAnnouncesCompletedPreviewWithoutMovingFocus(t *testing.T) {
	updates := make(chan func(), 1)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if slices.Contains(request.Args, "--yes") {
			return runner.ReadResult{}, errRead
		}
		return runner.ReadResult{Stdout: []byte(switchJSON(true, false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.Japanese = true
	a.chooseFilter("codex")
	tt := ui.NewTester(a.View, 360, 500)
	tt.UseScreenReader()
	// The automatic preview can finish before the first review frame.
	a.startQuickSwitch("codex/side")
	receiveUpdate(t, updates)()
	tt.Frame()
	want := "切替の計画を確認できます。codex / side。グローバル・共有モード。再起動を許可しない。"
	if got := tt.Announcements(); !slices.Equal(got, []string{want}) || !tt.Focused(a.text("quickSwitchBack")) {
		t.Fatalf("completed preview without pending frame: announcements=%q, back focused=%v", got, tt.Focused(a.text("quickSwitchBack")))
	}
	a.setSwitchRestart(true)
	tt.Frame()
	for range 2 {
		if err := tt.Click(a.text("switchPreview")); err != nil {
			t.Fatal(err)
		}
		receiveUpdate(t, updates)()
		tt.Frame()
		want = "切替の計画を確認できませんでした。codex / side。グローバル・共有モード。再起動を許可。"
		if got := tt.Announcements(); !slices.Equal(got, []string{want}) || !tt.Focused(a.text("switchPreview")) {
			t.Fatalf("failed preview: announcements=%q, retry focused=%v", got, tt.Focused(a.text("switchPreview")))
		}
		tt.Frame()
		if got := tt.Announcements(); len(got) != 0 {
			t.Fatalf("unchanged preview announced again: %q", got)
		}
	}
	if err := tt.Click(a.text("switchPreview")); err != nil {
		t.Fatal(err)
	}
	late := receiveUpdate(t, updates)
	tt.Key(0, ui.KeyEscape)
	late()
	tt.Frame()
	if got := tt.Announcements(); len(got) != 0 || !tt.Focused("切替の確認 codex / side (グローバル・共有モード)") {
		t.Fatalf("discarded preview announced or source focus lost: %q", got)
	}

	a.startQuickSwitch("codex/side")
	tt.SetWindowHidden(true)
	receiveUpdate(t, updates)()
	tt.Frame()
	if got := tt.Announcements(); len(got) != 0 {
		t.Fatalf("hidden preview announced: %q", got)
	}
	tt.SetWindowHidden(false)
	apply, ok := tt.Access(a.text("quickSwitchApply"))
	if got := tt.Announcements(); len(got) != 0 || !ok || apply.Disabled {
		t.Fatalf("reopen announced or lost its completed preview: %q", got)
	}
}

func TestQuickSwitchLongAccountName(t *testing.T) {
	for _, width := range []int{450, 360} {
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Fatal("render invoked CLI")
			return runner.ReadResult{}, nil
		})
		row := a.Accounts[3]
		row.Name = strings.Repeat("side", 16)
		a.Accounts = []Account{row}
		a.Japanese = true
		target, ok := a.switchAccountTarget(row.key(), false)
		if !ok {
			t.Fatal("valid maximum-length account became unavailable")
		}
		for _, phase := range []string{"list", "review"} {
			a.quickSwitchOpen = phase == "review"
			if a.quickSwitchOpen {
				a.quickSwitchTarget = &target
			}
			tt := ui.NewTester(a.View, width, 500)
			writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), fmt.Sprintf("long-%s-%d", phase, width), tt.Image())
			if phase == "list" {
				action, ok := tt.Access(a.quickSwitchLabel(target))
				if !ok || action.Bounds.X < 0 || action.Bounds.X+action.Bounds.W > float32(width)+1 {
					t.Fatal("long account hid its switch action", action)
				}
			}
		}
	}
}

func TestQuickSwitchBindingNavigation(t *testing.T) {
	for _, project := range []string{"", "/code/side-project", "/code/side-project/nested"} {
		for _, width := range []int{360, 450} {
			t.Run(fmt.Sprintf("%s/%d", project, width), func(t *testing.T) {
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Fatal("binding navigation invoked switch runner")
					return runner.ReadResult{}, nil
				})
				a.Publish = func(func()) { t.Error("navigation published a CLI result") }
				a.Japanese = true
				a.chooseFilter("codex")
				a.selected = "codex/main"
				a.Project = project
				result := &switchOutcome{Target: switchTarget{Tool: "codex", Account: "side"}, Confirmed: true, Applied: true}
				a.switchResult = result
				scope := a.managementScope()
				a.management = &managementResult{Scope: scope, InventoryDir: "/fixture", ObservedAt: testNow, PinsState: "available", Pins: []binding{
					{Directory: "/code/main-app", Mode: "isolated", Profile: "main"},
					{Directory: "/code/side-project", Mode: "isolated", Profile: "side"},
				}}
				opened := false
				a.Manage = func() { opened = true }
				a.ReturnOverview = func() { opened = false; a.RestoreManagementFocus() }
				for i := range 12 {
					row := a.Accounts[2]
					row.Name = fmt.Sprintf("alt%d", i)
					a.Accounts = append(a.Accounts, row)
				}
				overview := ui.NewTester(a.View, width, 500)
				destination, focus := a.text("quickSwitchDirectoryList"), "この作業先を選択、/code/main-app"
				if project != "" {
					destination, focus = a.text("quickSwitchProjectBinding"), a.text("project")
				}
				a.listScroll.Y = a.listScroll.MaxY
				overview.Frame()
				if a.listScroll.Y == 0 {
					t.Fatal("fixture must exercise nonzero overview scroll")
				}
				scroll := a.listScroll.Y
				if width == 360 && project == "/code/side-project" {
					a.focusTarget = "quick-switch-operation"
					overview.Frame()
					overview.Key(0, ui.KeyTab)
					if !overview.Focused(destination) {
						t.Fatal("the folder shortcut is not a separate keyboard target")
					}
					overview.Key(0, ui.KeySpace)
				} else if err := overview.Click(destination); err != nil {
					t.Fatal(err)
				}
				management := ui.NewTester(a.ManagementView, width, 600)
				if !opened || a.managementLoading || a.managementSection != managementProject || !management.Focused(focus) || !management.HasText(a.text("switchBindingContext")) {
					t.Fatal("destination or focus was lost", management.Texts(), focus)
				}
				if !management.HasText("独立モード / main") || !management.HasText("独立モード / side") || management.HasText(a.text("projectBindingAbsent")) != (project == "/code/side-project/nested") {
					t.Fatal("recorded inventory was presented under the wrong project", management.Texts())
				}
				if management.HasText(a.text("storeUninspected")) {
					t.Fatal("binding without store paths displayed a store disclaimer")
				}
				name := fmt.Sprintf("binding-%s-%d", filepath.Base(project), width)
				writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), name, management.Image())
				if width == 360 && project == "/code/side-project" {
					management.Key(0, ui.KeyEscape)
				} else if err := management.Click(a.text("managementOverview")); err != nil {
					t.Fatal(err)
				}
				overview.Frame()
				if opened || a.filter != "codex" || a.selected != "codex/main" || a.listScroll.Y != scroll || !overview.Focused(destination) || a.managementScope() != scope || a.switchResult != result {
					t.Fatal("return lost overview or changed the original operation or read scope")
				}
				chooseOverviewCommand(t, overview, a, a.text("managementProject"))
				management.Frame()
				if management.HasText(a.text("switchBindingContext")) {
					t.Fatal("palette Project inherited the switch route's context")
				}
			})
		}
	}
}

func TestQuickSwitchComparisonImages(t *testing.T) {
	directory := os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR")
	if directory == "" {
		return
	}
	for _, width := range []int{450, 360} {
		for _, japanese := range []bool{false, true} {
			for _, dark := range []bool{false, true} {
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Fatal("render invoked switch runner")
					return runner.ReadResult{}, nil
				})
				a.Manage = func() {}
				a.Japanese = japanese
				a.chooseFilter("codex")
				target, _ := a.switchTarget()
				a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Actions: []switchAction{{Kind: "file", Target: "~/.codex/auth.json"}}, Residents: []switchResident{{Kind: "daemon", Observed: "differs", Outcome: "opted_out"}}}
				for _, phase := range []string{"list", "review", "pending", "applied", "unconfirmed"} {
					a.quickSwitchOpen = phase == "review"
					a.switchApplying = phase == "pending"
					a.switchRunningTarget = target
					if phase == "applied" || phase == "unconfirmed" {
						a.switchResult = &switchOutcome{Target: target, Confirmed: phase == "applied", Applied: phase == "applied"}
					}
					if a.quickSwitchOpen {
						a.quickSwitchTarget = &target
					}
					tt := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Dark: dark})
					writeTestPNG(t, directory, fmt.Sprintf("%s-%d-ja%t-dark%t", phase, width, japanese, dark), tt.Image())
				}
			}
		}
	}
}

func TestQuickSwitchReviewAccessibilityAndDetails(t *testing.T) {
	for _, tool := range []string{"codex", "claude"} {
		for _, state := range []string{"ready", "loading", "failed"} {
			for _, width := range []int{450, 360} {
				for _, japanese := range []bool{false, true} {
					for _, large := range []bool{false, true} {
						a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
							t.Error("view or keyboard navigation invoked runner")
							return runner.ReadResult{}, nil
						})
						a.Japanese = japanese
						a.loading = state == "loading"
						a.failed = state == "failed"
						// Here loading is a move to the demo; a failed refresh keeps the review.
						ready := state != "loading"
						a.quickSwitchOpen = true
						account := "side"
						if large {
							account = strings.Repeat("side-", 12)
							for index := range a.Accounts {
								if a.Accounts[index].key() == tool+"/side" {
									a.Accounts[index].Name = account
								}
							}
						}
						a.quickSwitchTarget = &switchTarget{Tool: tool, Account: account, Restart: large}
						a.focusTarget = "quick-switch-back"
						effective := *a.quickSwitchTarget
						if tool == "claude" {
							effective.Restart = false
						}
						a.switchPlan = &switchOutcome{Target: effective, Confirmed: true, Warning: true, Actions: []switchAction{{Kind: "file", Target: "/code/" + strings.Repeat("side-project/", 12) + "auth.json"}}, Residents: []switchResident{{Kind: "daemon", Observed: "differs", Outcome: "opted_out"}}}
						prefs := ui.Preferences{HighContrast: large, Accent: ui.Hex("#0066cc")}
						if large {
							prefs.TextScale = 1.5
						}
						tt := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Dark: japanese, Preferences: prefs})
						applyLabel := a.text("quickSwitchApply")
						if ready && tool == "codex" && large {
							applyLabel = a.text("quickSwitchApplyDesktop")
						}
						apply, ok := tt.Access(applyLabel)
						if !ok || apply.Focusable != ready || apply.Disabled != !ready || apply.Bounds.X < 0 || apply.Bounds.X+apply.Bounds.W > float32(width)+1 || apply.Bounds.Y+apply.Bounds.H > 500 || !tt.Focused(a.text("quickSwitchBack")) {
							t.Fatalf("Apply/focus not reachable at width=%d Japanese=%t large=%t: %+v", width, japanese, large, apply)
						}
						policy, fullPolicy := "Restart not allowed", "switchLeave"
						if large {
							policy, fullPolicy = "Restart allowed", "policyRestartClients"
						}
						if japanese {
							policy = "再起動を許可しない"
							if large {
								policy = "再起動を許可"
							}
						}
						if tool == "claude" {
							policy, fullPolicy = "No managed restart", "switchRestartUnavailable"
							if japanese {
								policy = "再起動の対象外"
							}
						}
						if choice, exists := tt.Access(a.text("quickSwitchRestart")); exists != (tool == "codex") || (exists && choice.Disabled != !ready) {
							t.Fatal("restart choice does not match the tool or availability", tool, state)
						}
						// A reviewed plan states an allowed restart in the band and the table, and
						// leaves the long explanation to the plan details.
						credential, session := a.switchImpactTexts(effective)
						describePolicy := tool == "claude" || large && !ready
						if !tt.HasText(credential) || !tt.HasText(session) || tt.HasText(a.switchPolicyText(fullPolicy)) != describePolicy {
							t.Fatal("compact review omitted effects or repeated the default policy")
						}
						resident := a.text("residentOutcome:opted_out") // the table's plan cell for the daemon row
						if tt.HasText(resident) != ready || !tt.HasText(policy) || !strings.Contains(apply.Description, tool+" / "+account) || !strings.Contains(apply.Description, policy) {
							t.Fatal("decision context or resident effect requires opening details", tt.Texts())
						}
						if !ready {
							if !tt.HasText(a.text("switchUnavailable")) || a.quickSwitchTarget.Restart != large || a.switchPlan.Target != effective {
								t.Fatal("unavailable inventory changed the pending intent or preview")
							}
							a.Publish = func(fn func()) { fn() }
							a.applySwitch()
							if a.switchApplying {
								t.Fatal("unavailable inventory authorized Apply")
							}
						} else {
							tt.Scroll(float32(width)/2, 250, 0, 500)
							details := a.text("quickSwitchDetails")
							if control, ok := tt.AccessByRole(ui.RoleDisclosure, details); !ok || !control.Focusable || control.Expanded {
								t.Fatal("plan details did not expose a closed, focusable disclosure")
							}
							if err := tt.Click(details); err != nil {
								t.Fatal(err)
							}
							if control, ok := tt.AccessByRole(ui.RoleDisclosure, details); !ok || !control.Expanded {
								t.Fatal("plan details did not expose its expanded state")
							}
							if !tt.HasText(a.text("switchAdvisory")) || !tt.HasText(a.text("switchResidents")) || !tt.HasText(a.text("switchAction:file")+": "+a.switchPlan.Actions[0].Target) || !tt.HasText(a.text("residentKind:daemon")) || !tt.HasText(resident) || (tool == "codex" && large) != tt.HasText(a.switchPolicyText(policyRestartClients)) {
								t.Fatal("full plan/resident evidence is not reachable")
							}
							texts := strings.Join(tt.Texts(), "\n")
							if strings.Count(texts, resident) != 1 || strings.Count(texts, a.text("switchWarnings")) != 1 {
								t.Fatal("expanded details duplicated resident evidence or warnings")
							}
						}
						tt.Scroll(float32(width)/2, 250, 0, 1000)
						after, _ := tt.Access(applyLabel)
						policyNode, ok := tt.Access(policy)
						if after.Bounds != apply.Bounds || !ok || policyNode.Offscreen || policyNode.Bounds.Y+policyNode.Bounds.H > after.Bounds.Y {
							t.Fatal("scroll hid the fixed target/policy decision area")
						}
						footerTarget := false
						for _, node := range tt.AccessAll() {
							if node.Name == tool+" / "+account && node.Bounds.Y > after.Bounds.Y-50 && node.Bounds.Y < after.Bounds.Y {
								footerTarget = !node.Offscreen && node.Bounds.X >= 0 && node.Bounds.X+node.Bounds.W <= float32(width)+1
							}
						}
						if !footerTarget {
							t.Fatal("footer lost its full accessible target or horizontal bounds")
						}
						writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), fmt.Sprintf("details-%s-%s-%d-ja%t-large%t", tool, state, width, japanese, large), tt.Image())
					}
				}
			}
		}
	}
}

func TestQuickSwitchResidentEffectsRequireMatchingPlan(t *testing.T) {
	for _, state := range []string{"matching", "empty residents", "unconfirmed", "different target", "updating"} {
		t.Run(state, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("render invoked switch runner")
				return runner.ReadResult{}, nil
			})
			a.quickSwitchOpen = true
			a.quickSwitchTarget = &switchTarget{Tool: "codex", Account: "side", Restart: true}
			a.switchPlan = &switchOutcome{Target: *a.quickSwitchTarget, Confirmed: true, Residents: []switchResident{{Kind: "daemon", Observed: "differs", Outcome: "planned"}, {Kind: "desktop_app", Observed: "present", Outcome: "none"}}}
			switch state {
			case "empty residents":
				a.switchPlan.Residents = nil
			case "unconfirmed":
				a.switchPlan.Confirmed = false
			case "different target":
				a.switchPlan.Target.Account = "main"
			case "updating":
				a.switchPreviewing = true
			}
			tt := ui.NewTester(a.View, 450, 500)
			if _, choice := tt.Access(a.text("quickSwitchRestart")); !choice {
				t.Fatal("Codex restart choice depends on observed residents")
			}
			matching := state == "matching" || state == "empty residents"
			heading, hasHeading := tt.Access(a.text("switchResidentsTitle"))
			if hasHeading != matching || hasHeading && heading.Description != a.text("switchResidents") || tt.HasText(a.text("switchNoResidents")) != (state == "empty residents") {
				t.Fatal("resident evidence appeared without a matching confirmed plan")
			}
			// The table names each process, its current state and its plan in cells.
			for _, resident := range []string{
				a.text("residentKind:daemon"), a.text("residentOutcome:planned"), a.text("residentObserved:differs"),
				a.text("residentKind:desktop_app"), a.text("residentOutcome:none"), a.text("residentObserved:present"),
			} {
				if tt.HasText(resident) != (state == "matching") {
					t.Fatal("resident evidence was omitted or inferred", resident)
				}
			}
			if tt.HasText(a.text("residentKind:session")) || strings.Count(strings.Join(tt.Texts(), "\n"), a.text("residentOutcome:planned")) > 1 {
				t.Fatal("restart permission invented another client or planned restart")
			}
		})
	}
}

func TestSwitchFailureReasons(t *testing.T) {
	for _, test := range []struct{ code, en, ja string }{
		{"error", "CLI report: A runtime error occurred.", "CLI の報告: 実行時エラーが発生しました。"},
		{"invalid_config", "CLI report: The CLI configuration is unreadable or invalid.", "CLI の報告: CLI の設定を読み取れないか、設定が無効です。"},
		{"unsupported", "CLI report: The platform or tool operation is unsupported.", "CLI の報告: この環境またはツールの操作はサポートされていません。"},
		{"cli_missing", "CLI report: A required upstream CLI binary was not found.", "CLI の報告: 必要な連携先 CLI の実行ファイルが見つかりませんでした。"},
		{"secret_store", "CLI report: The secret backend is unavailable.", "CLI の報告: 認証情報の保管先を利用できません。"},
		{"auth_unchanged", "CLI report: The login flow exited without changing authentication; nothing was captured.", "CLI の報告: ログイン処理は認証状態を変更せずに終了し、認証情報は保存されませんでした。"},
		{"usage", "CLI report: A command or flag usage error occurred.", "CLI の報告: コマンドまたはオプションの指定エラーが発生しました。"},
		{"cancelled", "CLI report: The picker was cancelled.", "CLI の報告: 選択操作がキャンセルされました。"},
		{"lock_busy", "CLI report: Another kae operation holds a required lock. When it finishes, review the switch again.", "CLI の報告: 別の kae 操作が必要なロックを保持しています。終わってから、切替をもう一度確認してください。"},
		{"not_found", "CLI report: The requested target was not found.", "CLI の報告: 指定した対象が見つかりませんでした。"},
		{"unsafe_refused", "CLI report: A write was refused as unsafe.", "CLI の報告: 安全でないと判断した書き込みが拒否されました。"},
		{"permission", "CLI report: A file permission or access error occurred.", "CLI の報告: ファイルの権限またはアクセスのエラーが発生しました。"},
		{"auth_missing", "CLI report: Live authentication state was not found for the requested tool.", "CLI の報告: 指定したツールの現在の認証状態が見つかりませんでした。"},
		{"CANARY/private/credential", "The CLI did not provide a confirmed reason.", "CLI から確認できる理由を取得できませんでした。"},
		{"", "The CLI did not provide a confirmed reason.", "CLI から確認できる理由を取得できませんでした。"},
	} {
		for _, japanese := range []bool{false, true} {
			for _, width := range []int{360, 450} {
				for _, phase := range []string{"quick", "advanced", "result", "wrong target"} {
					t.Run(fmt.Sprintf("%s/ja%t/%d/%s", test.code, japanese, width, phase), func(t *testing.T) {
						a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
							t.Error("reason display or Back invoked runner")
							return runner.ReadResult{}, nil
						})
						a.Japanese = japanese
						a.quickSwitchOpen = true
						target := switchTarget{Tool: "codex", Account: "side", Restart: true}
						a.quickSwitchTarget = &target
						a.switchPlan = &switchOutcome{Target: target, Preview: true, ErrorCode: test.code}
						view := a.View
						switch phase {
						case "advanced":
							a.quickSwitchTarget = nil
							a.switchRestartAccount = "codex/side"
							a.setManagementSection(managementAccount)
							a.managementAccountDetail = true
							view = a.ManagementView
						case "result":
							a.quickSwitchTarget = nil
							a.switchPlan = nil
							a.switchResult = &switchOutcome{Target: target, ErrorCode: test.code}
						case "wrong target":
							a.switchPlan.Target.Account = "main"
						}
						tt := ui.NewTesterWith(view, width, 700, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
						reason := test.en
						if japanese {
							reason = test.ja
						}
						if tt.HasText(reason) != (phase != "wrong target") {
							t.Fatal("incorrect reason attribution", tt.Texts())
						}
						if test.code == "" || test.code == "CANARY/private/credential" {
							texts := strings.Join(tt.Texts(), "\n")
							if strings.Contains(texts, "CLI report:") || strings.Contains(texts, "CLI の報告:") {
								t.Fatal("unknown reason asserted a CLI report")
							}
						}
						if strings.Contains(strings.Join(tt.Texts(), "\n"), "CANARY") {
							t.Fatal("unrecognized diagnostic displayed")
						}
						// Only a refusal without a reason of its own needs the CLI's message.
						if tt.HasText("kae use -s --dry-run codex side") != (test.code == "unsafe_refused" && phase != "wrong target") {
							t.Fatal("the terminal preview does not follow the refusal", tt.Texts())
						}
						if strings.Contains(strings.Join(tt.Texts(), "\n"), a.text("switchCheckPassed")) != (test.code == "unsafe_refused" && phase == "result") {
							t.Fatal("a result alone says that a passing preview clears nothing", tt.Texts())
						}
						if phase == "result" {
							contextLabel := ("Global / shared" + testSeparator(a.Japanese) + "Restart allowed")
							if japanese {
								contextLabel = "グローバル・共有モード、再起動を許可"
							}
							band := strings.Join(ui.NewTester(a.quickSwitchStatus, width, 300).Texts(), "\n")
							if named := strings.Contains(band, reason); !strings.Contains(band, a.text("quickSwitchUnconfirmed")) || named != strings.HasPrefix(reason, a.text("switchReasonReport")) {
								t.Fatal("the Overview status does not name the reported reason", band)
							}
							if !tt.HasText(a.text("switchUnknown")) || !tt.HasText(contextLabel) || !tt.HasText("codex / side") {
								t.Fatal("reason changed unconfirmed outcome or provenance")
							}
						} else if phase != "advanced" {
							apply, ok := tt.Access(a.text("quickSwitchApply"))
							if !ok || !apply.Disabled || !tt.HasText(a.text("switchPreview")) {
								t.Fatal("failure authorized Apply or hid explicit Preview")
							}
						} else if tt.HasText(a.text("switchConfirm")) {
							t.Fatal("advanced failure authorized Apply")
						}
						a.backFromQuickSwitch()
					})
				}
			}
		}
	}
}

func TestQuickSwitchResultReadActionAtNarrowWidth(t *testing.T) {
	for _, tc := range []struct {
		locale, label string
		japanese      bool
	}{
		{"en", "Check selection and saved credentials", false},
		{"ja", "現在の選択と保存済み認証を確認", true},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			a := New(tc.japanese)
			a.switchResult = &switchOutcome{
				Target:    switchTarget{Tool: "codex", Account: "side"},
				Confirmed: true, Applied: true,
				Residents: []switchResident{{Kind: "daemon", Observed: "present", Outcome: "opted_out"}},
			}
			a.showQuickSwitchOperation()
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			a.LiveSource = func(context.Context) ([]Account, error) { return nil, context.DeadlineExceeded }
			defer a.Close()
			tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			tt.SetLocale(tc.locale)
			node, ok := tt.AccessByRole(ui.RoleButton, tc.label)
			if !ok || node.Offscreen || node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > 361 {
				t.Fatalf("read action outside the narrow panel: %+v", node)
			}
			if !appliedResult(tt, a) || tt.HasText(a.text("switchAppliedCheck")) ||
				!tt.HasText(a.text("residentObserved:present")) || tt.HasText(a.text("switchResidents")) {
				t.Fatal("short result or resident observation missing", tt.Texts())
			}
			heading, ok := tt.Access(a.text("switchResidentsTitle"))
			if !ok || heading.Description != a.text("switchResidents") {
				t.Fatal("resident report scope missing from the accessible description")
			}
			if directory := os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"); directory != "" {
				writeTestPNG(t, directory, "read-result-360-"+tc.locale, tt.Image())
			}
			if !tt.Focused(a.text("quickSwitchBack")) {
				t.Fatal("result opened without focus on Back")
			}
			tt.Key(0, ui.KeyTab)
			if !tt.Focused(tc.label) || len(updates) != 0 {
				t.Fatal("keyboard focus bypassed the read action or requested data early")
			}
			tt.Key(0, ui.KeyEnter)
			receiveUpdate(t, updates)()
			a.Collector = &Collector{localOnly: true}
			a.collectionState = "collecting"
			tt.Frame()
			if !tt.HasText(a.text("quickSwitchCheckLocalSelection")) || tt.HasText(tc.label) {
				t.Fatal("local-only watch read advertised a saved credential check", tt.Texts())
			}
			a.Collector = nil
			a.LiveSource = nil
			tt.Frame()
			if !appliedResult(tt, a) || !tt.HasText(a.text("switchAppliedCheck")) || tt.HasText(tc.label) {
				t.Fatal("result lost its explicit status guidance without a read action", tt.Texts())
			}
		})
	}
}

func TestQuickSwitchResultCLIReadFeedback(t *testing.T) {
	a := New(false)
	result := &switchOutcome{Target: switchTarget{Tool: "codex", Account: "side"}, Confirmed: true, Applied: true}
	a.switchResult = result
	a.showQuickSwitchOperation()
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	a.LiveSource = func(context.Context) ([]Account, error) { return nil, context.DeadlineExceeded }
	tt := ui.NewTester(a.View, 450, 500)
	clickRead := func() {
		t.Helper()
		if err := tt.Click(a.text("quickSwitchCheckSelection")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(a.text("quickSwitchReading")) || tt.HasText(a.text("quickSwitchReadFailure")) {
			t.Fatal("missing read progress or stale failure", tt.Texts())
		}
	}
	clickRead()
	receiveUpdate(t, updates)()
	tt.Frame()
	if !tt.HasText(a.text("quickSwitchReadFailure")) || !appliedResult(tt, a) || a.switchResult != result {
		t.Fatal("read failure and original outcome must remain visible", tt.Texts())
	}
	snapshot := quotaSnapshot{SelectionState: "unknown"}
	a.applyQuota(snapshot)
	tt.Frame()
	if !tt.HasText(a.text("quickSwitchReadFailure")) || !appliedResult(tt, a) {
		t.Fatal("watch snapshot erased completed read feedback", tt.Texts())
	}
	clickRead()
	a.applyQuota(snapshot)
	receiveUpdate(t, updates)()
	tt.Frame()
	if tt.HasText(a.text("quickSwitchReading")) || tt.HasText(a.text("quickSwitchReadFailure")) {
		t.Fatal("a watch-replaced read announced a late outcome", tt.Texts())
	}
	clickRead()
	a.backFromQuickSwitch()
	a.showQuickSwitchOperation()
	receiveUpdate(t, updates)()
	tt.Frame()
	if tt.HasText(a.text("quickSwitchReadFailure")) || tt.HasText(a.text("quickSwitchReading")) {
		t.Fatal("a dismissed read announced its outcome on reentry", tt.Texts())
	}
}

func TestUnconfirmedSelectionConflictBlocksSwitchApply(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	binary := filepath.Join(t.TempDir(), "kae")
	reader, err := NewReader(binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan runner.ReadRequest, 1)
	a.Switcher, err = NewSwitcher(binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		requests <- req
		return runner.ReadResult{}, runner.ErrSwitch
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.Collector, a.collectionState = &Collector{}, "collecting"
	now := testNow
	a.Now = func() time.Time { return now }
	generation := quotaRecordTime{Time: now.Add(-time.Hour)}
	rows := []Account{
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared", Credential: "ok", QuotaGeneration: generation},
		{Tool: "codex", Name: "side", GlobalMode: "shared", Credential: "ok", QuotaGeneration: generation},
	}
	setFixtureSwitchSelection(rows, "codex", "main", switchShared)
	a.applyAccountInventory(accountResult{accounts: rows, isolatedSelections: map[string]string{}}, now)
	target := switchTarget{Tool: "codex", Account: "side", Mode: switchShared, Restart: true, KeepDesktop: true}
	a.quickSwitchTarget, a.quickSwitchAuto, a.switchPreviewing = &target, true, true
	now = now.Add(time.Second)
	isolation := []isolatedSelection{{Tool: "codex", Account: "main", Home: filepath.Dir(binary)}}
	active, inactive := true, false
	a.applyQuota(quotaSnapshot{
		ObservedAt: now, SelectionState: "known", Isolated: &isolation,
		Selection: &[]globalSelection{{Tool: "codex", Mode: "isolated", Account: "main"}},
		Accounts: []quotaAccount{
			{Tool: "codex", Name: "main", Active: &active, Credential: "ok", QuotaGeneration: generation},
			{Tool: "codex", Name: "side", Active: &inactive, Credential: "ok", QuotaGeneration: generation},
		},
	})
	if !a.accountInventory.watchConflict || !a.accountInventory.revalidate {
		t.Fatal("fixture did not leave a selection conflict pending confirmation")
	}
	if a.quickSwitchAuto && a.switchPreviewing {
		a.switchPreviewing = false
		result := switchOutcome{Target: target, Preview: true, Confirmed: true}
		a.switchPlan = &result
		a.finishQuickSwitchPreview(target, result)
	}
	if a.switchApplying || a.switchPreviewing || a.quickSwitchAuto || !a.quickSwitchOpen {
		t.Fatal("conflict did not move the in-flight switch to review")
	}
	view := ui.NewTester(a.View, 450, 600)
	if preview, ok := view.Access(a.text("switchPreview")); !ok || !preview.Disabled || !view.HasText(a.text("quickSwitchBlockedSelection")) {
		t.Fatal("the review must identify the pending confirmation and disable Preview")
	}
	if err := view.Click(a.text("quickSwitchReadState")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if retry, ok := view.Access(a.text("quickSwitchReadState")); !ok || retry.Disabled || !view.HasText(a.text("quickSwitchReadFailure")) {
		t.Fatal("the failed confirmation did not leave an actionable cached-only retry")
	}
	// A stale confirmed plan must also be refused at the final Apply boundary.
	a.switchPlan = &switchOutcome{Target: target, Preview: true, Confirmed: true}
	a.applySwitch()
	if a.switchApplying {
		select {
		case request := <-requests:
			t.Fatalf("unconfirmed selection authorized inline Apply with %v", request.Args)
		case <-time.After(3 * time.Second):
			t.Fatal("unconfirmed selection entered the Apply workflow")
		}
	}
}
