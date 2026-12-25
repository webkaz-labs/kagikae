package overview

import (
	"context"
	"math"
	"regexp"
	"runtime"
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
	codex := func(state string, credential string) Account {
		row := Account{Tool: "codex", Name: "side", GlobalMode: "shared", Credential: credential, ReloginBy: deadline, ReloginWarningStore: reloginWarningSavedCredential}
		if state != "" {
			row.managedLogin = codexLoginObservation{state, testNow}
		}
		return row
	}
	shared := Account{
		Tool: "claude", Name: "side", Active: true, GlobalMode: "shared", Credential: "ok",
		SharedConfigLoginAt: testNow.Add(-time.Hour), ReloginWarningStore: reloginWarningManagedLogin,
	}
	sharedRejected := shared
	sharedRejected.SharedLoginObservation = &claudeLoginObservation{State: claudeLoginRejectedState, CheckStartedAt: testNow, CheckedAt: testNow}
	rejected := saved("ok", time.Time{})
	rejected.RequestAuthentication = quotaRequestAuthRejected
	checkDue := func(a *App) {
		a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "relogin_needed", CheckedAt: testNow}}
	}
	for _, tc := range []struct {
		name   string
		row    Account
		setup  func(a *App) // 承認の経路を使う行（darwin のみ）
		word   string
		wordOf func(a *App) string
		tip    func(a *App, row Account) string // 語の tooltip に含まれるもの
	}{
		{name: "ok", row: saved("ok", time.Time{})},
		{name: "stale", row: saved("stale", time.Time{}), word: "rowReloginNeeded"},
		{name: "expiring without a deadline", row: saved("expiring", time.Time{}), word: "savedAuthCompactExpiring"},
		{name: "expiring with a deadline", row: saved("expiring", deadline), wordOf: func(a *App) string {
			return a.text("savedAuthCompactExpiring") + " " + deadline.Local().Format("01/02")
		}},
		{name: "codex sign in again", row: codex(codexLoginRequired, "ok"), word: "rowReloginNeeded"},
		{name: "codex signed in with an expiring saved credential", row: codex(codexLoginSignedIn, "expiring")},
		{name: "codex unverified with an expiring saved credential", row: codex("unverified", "expiring")},
		{name: "codex without a server login and an expiring saved credential", row: codex("", "expiring")},
		{name: "rejected quota request alone", row: rejected},
		{name: "rejected shared login", row: sharedRejected, word: "renewalAttention:login_rejected"},
		{name: "approval due", row: Account{Tool: "claude", Name: "side"}, setup: checkDue, word: "rowApprovalNeeded"},
		{name: "approval due on a shared login", row: shared, setup: checkDue, word: "rowApprovalNeeded", tip: func(a *App, row Account) string {
			return a.sharedLoginCompact(row) // 置き換えたバッジ
		}},
		{name: "codex pending approval", row: codex("unverified", "ok"), setup: func(a *App) {
			a.automaticRenewal.report.pendingBrowserAccounts = []string{"side"}
		}, word: "rowReloginNeeded"},
	} {
		if tc.setup != nil && runtime.GOOS != "darwin" {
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
				if tc.setup != nil {
					a.Publish = func(func()) {}
					tc.setup(a)
				}
				usage := a.Accounts[0].Usage
				row := tc.row
				row.Usage = usage
				a.Accounts = []Account{{Tool: row.Tool, Name: "main", Usage: usage, Credential: "ok", GlobalMode: "shared"}, row}
				a.reconcile()
				var nameW float32
				tt := ui.NewTesterWith(func(c *ui.Context) {
					a.View(c)
					nameW, _ = c.MeasureText(0, ui.Span{Text: "side", Size: c.Theme().Rem(.9), Weight: 700})
				}, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
				want := ""
				switch {
				case tc.wordOf != nil:
					want = tc.wordOf(a)
				case tc.word != "":
					want = a.text(tc.word)
				}
				for _, key := range []string{"rowReloginNeeded", "rowApprovalNeeded", "savedAuthCompactExpiring"} {
					// 行の語は「語」か「語 MM/DD」だけ。上部の要約（「期限間近 1件」）は数えない。
					shown := regexp.MustCompile("^" + regexp.QuoteMeta(a.text(key)) + "( [0-9]{2}/[0-9]{2})?$")
					for _, text := range tt.Texts() {
						if shown.MatchString(text) && text != want {
							t.Fatalf("%s ja=%t %+v: unexpected word %q", tc.name, japanese, view, text)
						}
					}
				}
				if want != "" && !tt.HasText(want) {
					t.Fatalf("%s ja=%t %+v: row lacks %q", tc.name, japanese, view, want)
				}
				if name, ok := tt.Find("side"); !ok || name.W+.5 < nameW {
					t.Fatalf("%s ja=%t %+v: the word squeezed the account name to %+v (needs %.1f)", tc.name, japanese, view, name, nameW)
				}
				if tc.tip != nil {
					word, _ := tt.Find(want)
					tt.Move(word.X+word.W/2, word.Y+word.H/2)
					tt.Advance(time.Second)
					if tip := tc.tip(a, a.Accounts[1]); !tt.HasText(tip + "\n") {
						t.Fatalf("%s ja=%t %+v: the word's tooltip lacks the replaced badge %q", tc.name, japanese, view, tip)
					}
					tt.Move(0, 0)
					tt.Advance(time.Second)
				}
				main := accountDisclosure(t, a.Japanese, tt, row.Tool+" / main").Bounds
				got := accountDisclosure(t, a.Japanese, tt, row.Tool+" / side").Bounds
				if math.Abs(float64(got.H-main.H)) > 1 || got.X != main.X || got.W != main.W {
					t.Fatalf("%s ja=%t %+v: row %+v changed shape from %+v", tc.name, japanese, view, got, main)
				}
			}
		}
	}
}
