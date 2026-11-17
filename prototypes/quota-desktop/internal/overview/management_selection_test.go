package overview

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestManagementAccountChoiceIsExplicitAndInvalidatesPlan(t *testing.T) {
	var calls atomic.Int32
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	})
	a.Reader.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	}
	a.Publish = func(fn func()) { fn() }
	a.SetManagementAccount("claude/main")
	a.switchPlan = &switchOutcome{Target: switchTarget{Tool: "claude", Account: "main"}, Confirmed: true}
	tt := ui.NewTester(a.ManagementView, 450, 1000)
	if err := tt.Click("codex"); err != nil {
		t.Fatal(err)
	}
	if a.ManagementAccount != "claude/main" || a.switchPlan != nil {
		t.Fatal("tool choice selected an account or kept its previous plan")
	}
	if _, ok := a.switchTarget(); ok || !tt.HasText(a.text("accountNotRead")) {
		t.Fatal("tool-only view became an execution target")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Inspect account") {
		t.Fatal("management has no keyboard-accessible account choice after tool choice")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyEnter)
	if a.ManagementAccount != "codex/main" {
		t.Fatal("keyboard choice did not select the loaded main account", a.ManagementAccount)
	}
	a.switchPlan = &switchOutcome{Target: switchTarget{Tool: "codex", Account: "main"}, Confirmed: true}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	if a.ManagementAccount != "codex/side" || a.switchPlan != nil {
		t.Fatal("account choice did not change the inspection target and invalidate its preview")
	}
	a.applySwitch()
	target, ok := a.switchTarget()
	if !ok || target.Tool != "codex" || target.Account != "side" || !tt.HasText(a.text("globalRecorded")+": main") || !tt.HasText(a.text("authSnapshot")+": "+a.credentialSummary(a.Accounts[3])) {
		t.Fatal("inspection, saved authentication and recorded global selection were conflated")
	}
	if calls.Load() != 0 || a.switchApplying {
		t.Fatal("navigation or Apply without a matching new preview invoked CLI IO")
	}
}

func TestManagementAccountChoicePreservesEligibility(t *testing.T) {
	for _, name := range []string{"-", "--", "--config", "--yes"} {
		t.Run(name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("unsupported selected account reached switch runner")
				return runner.ReadResult{}, errRead
			})
			a.Accounts = []Account{{Tool: "codex", Name: name}}
			a.ManagementAccount = ""
			a.ManagementTool = "codex"
			tt := ui.NewTester(a.ManagementView, 360, 1000)
			if err := tt.Click(a.text("chooseAccount")); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(name); err != nil {
				t.Fatal(err)
			}
			if a.ManagementAccount != "codex/"+name || !tt.HasText(a.text("switchNameUnsupported")) {
				t.Fatal("unsupported account cannot be inspected or lacks its refusal label")
			}
			if _, ok := a.switchTarget(); ok {
				t.Fatal("account choice bypassed the existing switch eligibility")
			}
			a.previewSwitch()
			a.applySwitch()
		})
	}
	for _, state := range []string{"empty", "other-tool", "synthetic", "unread"} {
		t.Run(state, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("nonlive or absent inventory reached switch runner")
				return runner.ReadResult{}, errRead
			})
			a.ManagementTool = "codex"
			switch state {
			case "empty":
				a.Accounts = nil
			case "other-tool":
				a.Accounts = []Account{{Tool: "claude", Name: "main"}}
			case "synthetic", "unread":
				a.live = false
				a.managementCLI = state == "unread"
			}
			tt := ui.NewTester(a.ManagementView, 360, 1000)
			if _, ok := tt.AccessByRole(ui.RolePopUpButton, "Inspect account"); ok {
				t.Fatal("account choice offered absent or synthetic inventory")
			}
			if _, ok := a.switchTarget(); ok {
				t.Fatal("absent or synthetic inventory became an execution target")
			}
			a.previewSwitch()
			a.applySwitch()
		})
	}
}

func TestManagementAccountChoiceViews(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, width := range []int{360, 450} {
				name := fmt.Sprintf("ja%v-dark%v-%d", japanese, dark, width)
				t.Run(name, func(t *testing.T) {
					a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
						t.Error("synthetic view invoked switch runner")
						return runner.ReadResult{}, errRead
					})
					a.Japanese = japanese
					a.ManagementTool = "codex"
					a.ManagementAccount = "claude/main"
					view := func(c *ui.Context) {
						ui.Column(c).Fill().Children(func() {
							ui.Text(c, "Synthetic / 架空データ").Padding(8)
							ui.Box(c).Grow(1).FillWidth().Children(func() { a.ManagementView(c) })
						})
					}
					tt := ui.NewTesterWith(view, width, 1000, ui.TesterOptions{Dark: dark})
					choice, ok := tt.AccessByRole(ui.RolePopUpButton, a.text("inspectAccount"))
					if !ok || !choice.Focusable || choice.Value != a.text("chooseAccount") || choice.Bounds.X < 0 || choice.Bounds.X+choice.Bounds.W > float32(width)+1 {
						t.Fatal("account choice is missing, not focusable or overflows narrow management", choice)
					}
					if err := tt.Click(a.text("chooseAccount")); err != nil {
						t.Fatal(err)
					}
					tt.Key(0, ui.KeyEnd)
					tt.Key(0, ui.KeySpace)
					if a.ManagementAccount != "codex/side" || !tt.HasText(a.text("globalRecorded")+": main") {
						t.Fatal("localized account choice failed or overwrote recorded global account")
					}
					if output := os.Getenv("KAE_MANAGEMENT_SELECTION_RENDER_DIR"); output != "" {
						if !absolutePath(output) {
							t.Fatal("render directory must be absolute")
						}
						file, err := os.Create(filepath.Join(output, name+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(file, tt.Image())
						closeErr := file.Close()
						if err != nil || closeErr != nil {
							t.Fatal(err, closeErr)
						}
					}
				})
			}
		}
	}
}
