package overview

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// 切替の確認は、重要な影響を注意の帯に、常駐プロセスを表（対象／現状／計画）に出し、
// 再起動の長い説明は計画の詳細へ置く（DESIGN.md の compact review）。
func TestQuickSwitchReviewPutsImpactsInABandAndResidentsInATable(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, view := range []struct {
			width int
			scale float32
		}{{450, 1}, {360, 1}, {360, 1.5}} {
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
			turns, hasTurns := tt.Find(a.text("quickSwitchTurnNotice"))
			residents, hasHeading := tt.Find(heading)
			if !hasBand || !hasTurns || !hasHeading || bandNode.Y >= turns.Y || turns.Y >= residents.Y {
				t.Fatalf("%s: the impacts should lead as a band above the residents: %v", where, tt.Texts())
			}
			if tt.HasText(a.text("switchRestartClients")) || tt.HasText(a.text("switchAdvisory")) {
				t.Fatalf("%s: the long explanations should wait in the plan details: %v", where, tt.Texts())
			}
			columns := []string{a.text("residentColumnTarget"), a.text("residentColumnObserved"), a.text("residentColumnPlan")}
			if table := view.width >= 440 && view.scale <= 1; table {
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
			if !tt.HasText(a.text("switchRestartClients")) || !tt.HasText(a.text("switchAdvisory")) {
				t.Fatalf("%s: the plan details lost the explanations: %v", where, tt.Texts())
			}
		}
	}
}
