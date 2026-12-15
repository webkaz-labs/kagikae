package overview

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// testScreens are the layouts the list and review screens are checked in: the
// table at standard size, then the stacked cards at a narrow width and at
// larger text.
var testScreens = []struct {
	width int
	scale float32
}{{450, 1}, {360, 1}, {360, 1.5}}

// 切替の確認は、重要な影響を注意の帯に、常駐プロセスを表（対象／現在／計画）に出し、
// 再起動の長い説明は計画の詳細へ置く（DESIGN.md の compact review）。
func TestQuickSwitchReviewPutsImpactsInABandAndResidentsInATable(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, view := range testScreens {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("render invoked switch runner")
				return runner.ReadResult{}, nil
			})
			a.Japanese = japanese
			a.quickSwitchOpen = true
			a.quickSwitchTarget = &switchTarget{Tool: "codex", Account: "side", Restart: true}
			a.switchPlan = &switchOutcome{Target: *a.quickSwitchTarget, Confirmed: true, Residents: []switchResident{
				{Kind: "daemon", Observed: "differs", Outcome: "planned"}, {Kind: "desktop_app", Observed: "present", Outcome: "none"},
			}}
			tt := ui.NewTesterWith(a.View, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
			where := fmt.Sprintf("ja=%t %+v", japanese, view)
			band, heading := a.text("quickSwitchDesktopWarning"), a.text("switchResidentsTitle")
			bandNode, hasBand := tt.Find(band)
			turns, hasTurns := tt.Find(a.text("switchRestartTurns"))
			residents, hasHeading := tt.Find(heading)
			if !hasBand || !hasTurns || !hasHeading || bandNode.Y >= turns.Y || turns.Y >= residents.Y {
				t.Fatalf("%s: the impacts should lead as a band above the residents: %v", where, tt.Texts())
			}
			if _, ok := tt.AccessByRole(ui.RoleStatus, band+" "+a.text("switchRestartTurns")); !ok {
				t.Fatalf("%s: the impacts are not announced as a status", where)
			}
			if tt.HasText(a.switchPolicyText(policyRestartClients)) || tt.HasText(a.text("switchAdvisory")) {
				t.Fatalf("%s: the long explanations should wait in the plan details: %v", where, tt.Texts())
			}
			columns := []string{a.text("residentColumnTarget"), a.text("residentColumnCurrent"), a.text("residentColumnPlan")}
			if view.width >= 440 && view.scale <= 1 {
				for _, title := range columns {
					if !tt.HasText(title) {
						t.Fatalf("%s: the table lacks the column %q: %v", where, title, tt.Texts())
					}
				}
			} else if !tt.HasText(columns[1]+": "+a.text("residentObserved:differs")) || !tt.HasText(columns[2]+": "+a.text("residentOutcome:planned")) {
				t.Fatalf("%s: the card lacks its labelled values: %v", where, tt.Texts())
			}
			writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), fmt.Sprintf("review-%t-%d-%v", japanese, view.width, view.scale), tt.Image())
			tt.Scroll(float32(view.width)/2, 250, 0, 500)
			if err := tt.Click(a.text("quickSwitchDetails")); err != nil {
				t.Fatalf("%s: %v", where, err)
			}
			if !tt.HasText(a.switchPolicyText(policyRestartClients)) || !tt.HasText(a.text("switchAdvisory")) {
				t.Fatalf("%s: the plan details lost the explanations: %v", where, tt.Texts())
			}
		}
	}
}

// 適用後の表は、現在の列を「適用前」、計画の列を「結果」と呼ぶ。
func TestQuickSwitchResultTableNamesTheStateBeforeApplying(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, view := range testScreens {
			a := New(japanese)
			a.switchResult = &switchOutcome{
				Target:    switchTarget{Tool: "codex", Account: "side"},
				Confirmed: true, Applied: true,
				Residents: []switchResident{{Kind: "daemon", Observed: "present", Outcome: "opted_out"}},
			}
			a.showQuickSwitchOperation()
			a.LiveSource = func(context.Context) ([]Account, error) { return nil, context.DeadlineExceeded }
			defer a.Close()
			tt := ui.NewTesterWith(a.View, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
			where := fmt.Sprintf("ja=%t %+v", japanese, view)
			before, result := a.text("residentColumnBefore"), a.text("residentColumnResult")
			observed, outcome := a.text("residentObserved:present"), a.text("residentOutcome:opted_out")
			if view.width >= 440 && view.scale <= 1 {
				if !tt.HasText(before) || !tt.HasText(result) || !tt.HasText(observed) || !tt.HasText(outcome) || slices.Contains(tt.Texts(), a.text("residentColumnCurrent")) {
					t.Fatalf("%s: the applied table lacks its columns or one row: %v", where, tt.Texts())
				}
			} else if !tt.HasText(before+": "+observed) || !tt.HasText(result+": "+outcome) {
				t.Fatalf("%s: the applied card lacks its labelled values: %v", where, tt.Texts())
			}
		}
	}
}
