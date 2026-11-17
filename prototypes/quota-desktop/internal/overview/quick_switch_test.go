package overview

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestQuickSwitchListFirst(t *testing.T) {
	updates := make(chan func(), 4)
	requests := make(chan runner.ReadRequest, 4)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(switchJSON(slices.Contains(request.Args, "--dry-run"), false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	managed := false
	a.Manage = func(string) { managed = true }
	a.chooseFilter("codex")
	tt := ui.NewTester(a.View, 450, 500)
	if _, ok := tt.Access("Switch codex / side (global / shared)"); !ok {
		t.Fatal("initial list has no dedicated global switch action")
	}
	for _, label := range []string{"codex / side", "Back"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if len(requests) != 0 || len(updates) != 0 {
		t.Fatal("ordinary inspection requested a switch")
	}
	if err := tt.Click("Switch codex / side (global / shared)"); err != nil {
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
	if !reflect.DeepEqual(request.Args, want) || len(requests) != 0 || managed || a.switchResult == nil || !a.switchResult.Applied || !tt.HasText(a.text("switchApplied")) || tt.HasText(a.text("quickSwitchApply")) {
		t.Fatal("second intentional action did not apply exactly the reviewed operation", request)
	}
}

func TestQuickSwitchReviewIndependentOfManagement(t *testing.T) {
	for _, change := range []string{"account", "tool", "project", "management closed"} {
		t.Run(change, func(t *testing.T) {
			updates := make(chan func(), 2)
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
			})
			a.Publish = func(fn func()) { updates <- fn }
			a.startQuickSwitch("codex/side")
			switch change {
			case "account":
				a.SetManagementAccount("claude/main")
			case "tool":
				a.setManagementTool("claude")
			case "project":
				a.setProject(t.TempDir())
			case "management closed":
				a.CloseManagement()
			}
			receiveUpdate(t, updates)()
			if a.switchPlan == nil || !a.switchPlan.Confirmed || a.switchPlan.Target != (switchTarget{Tool: "codex", Account: "side"}) {
				t.Fatal("unrelated inspection cancelled or retargeted quick review")
			}
			a.backFromQuickSwitch()
			if a.switchPlan != nil || a.quickSwitchTarget != nil || a.quickSwitchOpen {
				t.Fatal("Back retained an applicable quick preview")
			}
		})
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
	a.startQuickSwitch("codex/side")
	receiveUpdate(t, updates)()
	<-requests
	tt := ui.NewTester(a.View, 360, 500)
	if err := tt.Click(a.text("quickSwitchRestart")); err != nil {
		t.Fatal(err)
	}
	apply, ok := tt.Access(a.text("quickSwitchApply"))
	if !ok || !apply.Disabled || a.switchPlan != nil || a.switchPreviewing || !a.quickSwitchTarget.Restart || len(requests) != 0 {
		t.Fatal("restart choice reused a preview, applied, or requested an implicit preview")
	}
	a.applySwitch()
	if a.switchApplying {
		t.Fatal("invalidated policy preview applied")
	}
	if err := tt.Click(a.text("switchPreview")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	request := <-requests
	if !reflect.DeepEqual(request.Args, []string{"use", "-s", "--json", "--dry-run", "--yes", "codex", "side"}) {
		t.Fatal("restart preview changed more than policy", request)
	}
	a.backFromQuickSwitch()
	a.startQuickSwitch("codex/side")
	receiveUpdate(t, updates)()
	if request = <-requests; !slices.Contains(request.Args, "--no-restart") || a.quickSwitchTarget.Restart {
		t.Fatal("another operation silently retained restart opt-in")
	}
}

func TestQuickSwitchLatePreviewAndInventoryLoss(t *testing.T) {
	for _, change := range []string{"back", "restart", "inventory", "demo", "failed inventory"} {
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
			case "failed inventory":
				a.failed = true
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
				key = "cursor/main"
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
			if !a.live || !a.switchApplying || !tt.HasText(a.text("quickSwitchViewProgress")) || a.switchRunningTarget != (switchTarget{Tool: "codex", Account: "side"}) {
				t.Fatal("navigation retargeted, hid or cancelled quick Apply")
			}
			close(release)
			receiveUpdate(t, updates)()
			tt.Frame()
			if !a.CanQuit() || a.switchResult == nil || a.switchResult.Target != (switchTarget{Tool: "codex", Account: "side"}) || a.switchResult.Confirmed != confirmed || len(requests) != 2 {
				t.Fatal("hidden terminal outcome lost its original target/policy")
			}
			if err := tt.Click(a.text("quickSwitchViewResult")); err != nil {
				t.Fatal(err)
			}
			status := "switchUnknown"
			if confirmed {
				status = "switchApplied"
			}
			if !tt.HasText(a.text(status)) || !tt.HasText("codex / side (global / shared)") || tt.HasText(a.text("quickSwitchApply")) || tt.HasText("private credential diagnostic") || len(requests) != 2 {
				t.Fatal("reopening repeated execution or misreported its outcome", tt.Texts())
			}
			tt.Key(0, ui.KeyEscape)
			if !tt.Focused(a.text("quickSwitchViewResult")) {
				t.Fatal("returning from result lost its source action")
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
	if err := tt.Click("Switch codex / side (global / shared)"); err != nil {
		t.Fatal(err)
	}
	late := receiveUpdate(t, updates)
	tt.Key(0, ui.KeyEscape)
	late()
	tt.Frame()
	if a.quickSwitchOpen || a.switchPlan != nil || a.filter != "codex" || a.selected != "codex/main" || !tt.Focused("Switch codex / side (global / shared)") || math.Abs(float64(a.listScroll.Y-scroll)) > 1 {
		t.Fatal("Escape did not restore the source action or accepted a late preview")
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
				a.Japanese = japanese
				a.chooseFilter("codex")
				target, _ := a.switchTarget()
				a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Actions: []switchAction{{Kind: "file", Target: "~/.codex/auth.json"}}, Residents: []switchResident{{Kind: "daemon", Observed: "differs", Outcome: "opted_out"}}}
				for _, phase := range []string{"list", "review"} {
					a.quickSwitchOpen = phase == "review"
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
	for _, width := range []int{450, 360} {
		for _, japanese := range []bool{false, true} {
			for _, large := range []bool{false, true} {
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Error("view or keyboard navigation invoked runner")
					return runner.ReadResult{}, nil
				})
				a.Japanese = japanese
				a.quickSwitchOpen = true
				a.quickSwitchTarget = &switchTarget{Tool: "codex", Account: "side"}
				a.focusTarget = "quick-switch-back"
				a.switchPlan = &switchOutcome{Target: *a.quickSwitchTarget, Confirmed: true, Actions: []switchAction{{Kind: "file", Target: "/code/" + strings.Repeat("side-project/", 12) + "auth.json"}}, Residents: []switchResident{{Kind: "daemon", Observed: "differs", Outcome: "opted_out"}}}
				prefs := ui.Preferences{HighContrast: large, Accent: ui.Hex("#0066cc")}
				if large {
					prefs.TextScale = 1.5
				}
				tt := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Dark: japanese, Preferences: prefs})
				apply, ok := tt.Access(a.text("quickSwitchApply"))
				if !ok || !apply.Focusable || apply.Disabled || apply.Bounds.X < 0 || apply.Bounds.X+apply.Bounds.W > float32(width)+1 || apply.Bounds.Y+apply.Bounds.H > 500 || !tt.Focused(a.text("quickSwitchBack")) {
					t.Fatalf("Apply/focus not reachable at width=%d Japanese=%t large=%t: %+v", width, japanese, large, apply)
				}
				if !tt.HasText(a.text("switchImpact")) || !tt.HasText(a.text("switchLeave")) {
					t.Fatal("compact review omitted effects or default policy")
				}
				if err := tt.Click(a.text("quickSwitchDetails")); err != nil {
					t.Fatal(err)
				}
				if !tt.HasText(a.text("switchAdvisory")) || !tt.HasText(a.text("switchAction:file")+": "+a.switchPlan.Actions[0].Target) || !tt.HasText(a.text("residentKind:daemon")+": "+a.text("residentOutcome:opted_out")) {
					t.Fatal("full plan/resident evidence is not reachable")
				}
				writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), fmt.Sprintf("details-%d-ja%t-large%t", width, japanese, large), tt.Image())
			}
		}
	}
}
