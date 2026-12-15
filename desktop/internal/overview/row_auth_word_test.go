package overview

import (
	"context"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// 認証の注意を色だけでなく語で示し、行の高さと列の位置は変えない（DESIGN.md の Overview 行）。
// 高さは 1 DIP まで許す: 見出しのアイコン（14 DIP）と文字の行の高さの差は 1 行の追加とは別物。
func TestOverviewRowNamesLoginWarningInWords(t *testing.T) {
	deadline := testNow.Add(72 * time.Hour)
	saved := func(credential string, by time.Time) Account {
		return Account{Tool: "claude", Name: "side", Credential: credential, ReloginBy: by, GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential}
	}
	codex := func(state string) Account {
		row := Account{Tool: "codex", Name: "side", GlobalMode: "shared"}
		row.managedLogin = codexLoginObservation{state, testNow}
		return row
	}
	expiringCodex := Account{Tool: "codex", Name: "side", GlobalMode: "shared", Credential: "expiring", ReloginBy: deadline, ReloginWarningStore: reloginWarningSavedCredential}
	rejected := saved("ok", time.Time{})
	rejected.RequestAuthentication = quotaRequestAuthRejected
	for _, tc := range []struct {
		name   string
		row    Account
		due    bool // Chrome での承認を出す行（darwin のみ）
		word   string
		wordOf func(a *App) string
	}{
		{name: "ok", row: saved("ok", time.Time{})},
		{name: "stale", row: saved("stale", time.Time{}), word: "rowReloginNeeded"},
		{name: "expiring without a deadline", row: saved("expiring", time.Time{}), word: "savedAuthCompactExpiring"},
		{name: "codex sign in again", row: codex(codexLoginRequired), word: "rowReloginNeeded"},
		{name: "codex signed in", row: codex(codexLoginSignedIn)},
		{name: "codex unverified with an expiring saved credential", row: expiringCodex, wordOf: func(a *App) string {
			return a.text("savedAuthCompactExpiring") + " " + deadline.Local().Format("01/02")
		}},
		{name: "rejected quota request alone", row: rejected},
		{name: "approval due", row: Account{Tool: "claude", Name: "side"}, due: true, word: "rowApprovalNeeded"},
	} {
		if tc.due && runtime.GOOS != "darwin" {
			continue
		}
		for _, japanese := range []bool{false, true} {
			for _, view := range []struct {
				width int
				scale float32
			}{{450, 1}, {360, 1}, {360, 1.5}} {
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Error("render invoked the CLI runner")
					return runner.ReadResult{}, nil
				})
				a.Japanese = japanese
				a.Manage = func() {}
				a.accountObservedAt = testNow
				if tc.due {
					a.Publish = func(func()) {}
					a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "relogin_needed", CheckedAt: testNow}}
				}
				usage := a.Accounts[0].Usage
				row := tc.row
				row.Usage = usage
				a.Accounts = []Account{{Tool: row.Tool, Name: "main", Usage: usage, Credential: "ok", GlobalMode: "shared"}, row}
				a.reconcile()
				tt := ui.NewTesterWith(a.View, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
				want := ""
				switch {
				case tc.wordOf != nil:
					want = tc.wordOf(a)
				case tc.word != "":
					want = a.text(tc.word)
				}
				for _, key := range []string{"rowReloginNeeded", "rowApprovalNeeded", "savedAuthCompactExpiring"} {
					if word := a.text(key); !strings.HasPrefix(want, word) && tt.HasText(word) {
						t.Fatalf("%s ja=%t %+v: unexpected word %q", tc.name, japanese, view, word)
					}
				}
				if want != "" && !tt.HasText(want) {
					t.Fatalf("%s ja=%t %+v: row lacks %q", tc.name, japanese, view, want)
				}
				if !tt.HasText("side") {
					t.Fatalf("%s ja=%t %+v: the word squeezed the account name", tc.name, japanese, view)
				}
				main := accountDisclosure(t, tt, row.Tool+" / main").Bounds
				got := accountDisclosure(t, tt, row.Tool+" / side").Bounds
				if math.Abs(float64(got.H-main.H)) > 1 || got.X != main.X || got.W != main.W {
					t.Fatalf("%s ja=%t %+v: row %+v changed shape from %+v", tc.name, japanese, view, got, main)
				}
			}
		}
	}
}
