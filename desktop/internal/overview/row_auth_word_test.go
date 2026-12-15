package overview

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// 認証の注意を色だけでなく語で示し、行の高さと列の位置は変えない（DESIGN.md の Overview 行）。
func TestOverviewRowNamesLoginWarningInWords(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, width := range []int{450, 360} {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("render invoked the CLI runner")
				return runner.ReadResult{}, nil
			})
			a.Japanese = japanese
			a.Manage = func() {}
			a.accountObservedAt = testNow
			usage := a.Accounts[0].Usage
			a.Accounts = []Account{
				{Tool: "claude", Name: "main", Usage: usage, Credential: "ok", GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential},
				{Tool: "claude", Name: "side", Usage: usage, Credential: "stale", GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential},
				{Tool: "claude", Name: "alt", Usage: usage, Credential: "expiring", ReloginBy: testNow.Add(72 * time.Hour), GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential},
			}
			a.reconcile()
			tt := ui.NewTesterWith(a.View, width, 620, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			if !tt.HasText(a.text("rowReloginNeeded")) {
				t.Fatalf("ja=%t width=%d: stale login has no word on its row", japanese, width)
			}
			expiring := a.text("savedAuthCompactExpiring") + " " + testNow.Add(72*time.Hour).Local().Format("01/02")
			if !tt.HasText(expiring) {
				t.Fatalf("ja=%t width=%d: expiring login lacks %q", japanese, width, expiring)
			}
			main := accountDisclosure(t, tt, "claude / main").Bounds
			for _, name := range []string{"side", "alt"} {
				row := accountDisclosure(t, tt, "claude / "+name).Bounds
				if math.Abs(float64(row.H-main.H)) > .01 || row.X != main.X || row.W != main.W {
					t.Fatalf("ja=%t width=%d: %s row %+v changed shape from %+v", japanese, width, name, row, main)
				}
			}
		}
	}
}
