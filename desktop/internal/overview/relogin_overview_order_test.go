package overview

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func reloginListApp(t *testing.T, japanese, all bool, accounts []Account) *App {
	t.Helper()
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("showing the list invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Manage = func() {}
	a.Japanese = japanese
	a.Accounts = slices.Clone(accounts)
	a.reloginOverviewOpen, a.reloginOverviewAll = true, all
	return a
}

func reloginSaved(tool, name, credential string) Account {
	return Account{Tool: tool, Name: name, GlobalMode: "shared", Credential: credential, ReloginBy: testNow.Add(72 * time.Hour), ReloginWarningStore: reloginWarningSavedCredential}
}

// 再ログインの一覧は、要対応（期限切れ → 承認が必要 → 期限間近 → 警告なし）の順に並べる
// （DESIGN.md の re-login list）。
func TestReloginListOrdersRowsByTier(t *testing.T) {
	codexSignIn := reloginSaved("codex", "alt", "ok")
	codexSignIn.managedLogin = codexLoginObservation{codexLoginRequired, testNow}
	for _, tc := range []struct {
		accounts []Account
		all      bool
		order    []string // 上から並ぶ行
		absent   []string // 候補に入らない行
	}{
		{
			accounts: []Account{
				reloginSaved("claude", "main", "expiring"), reloginSaved("claude", "side", "stale"),
				reloginSaved("codex", "main", "expiring"), reloginSaved("codex", "side", "stale"), reloginSaved("codex", "beta", "ok"), codexSignIn,
			},
			order:  []string{"claude / side", "codex / side", "claude / main", "codex / main"},
			absent: []string{"codex / beta", "codex / alt"},
		},
		{
			// 警告のない一覧では、Codex のサインイン要求が先頭に来る。
			accounts: []Account{reloginSaved("claude", "main", "ok"), reloginSaved("codex", "main", "ok"), codexSignIn},
			all:      true,
			order:    []string{"codex / alt", "claude / main", "codex / main"},
		},
	} {
		for _, japanese := range []bool{false, true} {
			for _, view := range testScreens {
				a := reloginListApp(t, japanese, tc.all, tc.accounts)
				tt := ui.NewTesterWith(a.View, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
				var last float32 = -1
				for _, name := range tc.order {
					button, ok := tt.AccessByRole(ui.RoleButton, a.text("reloginGuide")+testSeparator(a.Japanese)+name)
					if !ok || button.Bounds.Y <= last {
						t.Fatalf("ja=%t %+v: %s is missing or out of order: %v", japanese, view, name, tt.Texts())
					}
					last = button.Bounds.Y
				}
				for _, name := range tc.absent {
					if _, ok := tt.AccessByRole(ui.RoleButton, a.text("reloginGuide")+testSeparator(a.Japanese)+name); ok {
						t.Fatalf("ja=%t %+v: %s joined the candidates", japanese, view, name)
					}
				}
				writeTestPNG(t, os.Getenv("KAE_RELOGIN_LIST_RENDER_DIR"), fmt.Sprintf("relogin-list-%t-%t-%d-%v", tc.all, japanese, view.width, view.scale), tt.Image())
			}
		}
	}
}

// 一覧の各行は、表と Overview の行と同じ判定（accountAuthWord）の語を、行にちょうど 1 回だけ出す。
// 行ごとに 1 件だけの一覧を描いて数える。
func TestReloginListRowShowsItsStateWordOnce(t *testing.T) {
	checkDue := func(a *App) {
		a.Publish = func(func()) {}
		a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "relogin_needed", CheckedAt: testNow}}
	}
	codex := func(state, credential string) Account {
		row := reloginSaved("codex", "side", credential)
		if state != "" {
			row.managedLogin = codexLoginObservation{state, testNow}
		}
		return row
	}
	stale := reloginSaved("claude", "side", "stale")
	// 通常ログインの期限目安が Overview の語になる行（main が選択中）。保存済みは期限間近。
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	estimate := reloginSaved("claude", "main", "expiring")
	estimate.Active, estimate.QuotaGeneration = true, generation
	withEstimate := func(a *App) {
		a.claudeRenewal.report = automaticRenewalReport{status: "active", ordinaryStore: ordinaryClaudeStoreEstimate{
			account: "main", generation: generation, deadline: time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local),
		}}
	}
	signedInStale := codex(codexLoginSignedIn, "stale")
	for _, tc := range []struct {
		name      string
		row       Account
		setup     func(a *App) // 承認の経路を使う行（darwin のみ）
		tier      reloginTier
		candidate bool
		word      string // 期待する語のキー。空なら accountAuthWord の語
		wordOf    func(a *App) string
		seen      string // 語が置き換えた Overview の語（日本語・英語とも同じ字面ではないので存在だけ見る）
	}{
		{name: "stale", row: stale, tier: reloginTierExpired, candidate: true},
		{name: "approval due", row: Account{Tool: "claude", Name: "side"}, setup: checkDue, tier: reloginTierApproval, candidate: true},
		{name: "expiring", row: reloginSaved("claude", "side", "expiring"), tier: reloginTierExpiring, candidate: true},
		{name: "stale and approval due", row: stale, setup: checkDue, tier: reloginTierApproval, candidate: true},
		{name: "no warning", row: reloginSaved("claude", "side", "ok"), tier: reloginTierClear},
		{name: "rejected shared login", row: Account{
			Tool: "claude", Name: "side", Credential: "ok", GlobalMode: "shared", ReloginWarningStore: reloginWarningManagedLogin,
			SharedConfigLoginAt: testNow.Add(-time.Hour), SharedLoginObservation: &claudeLoginObservation{State: claudeLoginRejectedState, CheckStartedAt: testNow, CheckedAt: testNow},
		}, tier: reloginTierExpired, candidate: true, word: "renewalAttention:login_rejected"},
		{name: "codex stale", row: codex("", "stale"), tier: reloginTierExpired, candidate: true},
		{name: "codex expiring", row: codex("", "expiring"), tier: reloginTierExpiring, candidate: true},
		{name: "codex sign in again", row: codex(codexLoginRequired, "ok"), tier: reloginTierExpired},
		// 承認待ち（ブラウザでの再ログイン）の Codex は候補に入る。
		{name: "codex pending approval", row: codex("unverified", "ok"), setup: func(a *App) {
			a.Publish = func(func()) {}
			a.automaticRenewal.report.pendingBrowserAccounts = []string{"side"}
		}, tier: reloginTierExpired, candidate: true},
		// 保存済み認証が期限間近なら、サインインが必要な Codex も候補に入る。
		{name: "codex sign in again with an expiring snapshot", row: codex(codexLoginRequired, "expiring"), tier: reloginTierExpired, candidate: true},
		// Overview の語が別でも、保存済み認証の状態で段と語を決める。
		{name: "codex signed in with a stale snapshot", row: signedInStale, tier: reloginTierExpired, candidate: true, word: "rowReloginNeeded", seen: codexLoginSignedIn},
		{
			name: "claude estimate with an expiring snapshot", row: estimate, setup: withEstimate, tier: reloginTierExpiring, candidate: true, seen: "estimate",
			wordOf: func(a *App) string {
				return a.text("savedAuthCompactExpiring") + " " + estimate.ReloginBy.Local().Format("01/02")
			},
		},
	} {
		if tc.setup != nil && runtime.GOOS != "darwin" {
			continue
		}
		for _, japanese := range []bool{false, true} {
			for _, view := range testScreens {
				a := reloginListApp(t, japanese, !tc.candidate, []Account{tc.row})
				if tc.setup != nil {
					tc.setup(a)
				}
				state := a.reloginStateOf(a.Accounts[0])
				word, _ := a.accountAuthWord(a.Accounts[0])
				switch {
				case tc.wordOf != nil:
					word = tc.wordOf(a)
				case tc.word != "":
					word = a.text(tc.word)
				}
				if state.tier != tc.tier || state.candidate != tc.candidate || state.word != word || (state.seen != "") != (tc.seen != "") {
					t.Fatalf("%s: tier %v candidate %t word %q seen %q, want %v %t %q", tc.name, state.tier, state.candidate, state.word, state.seen, tc.tier, tc.candidate, word)
				}
				tt := ui.NewTesterWith(a.View, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
				// 部分一致の重複も数える: 語はこの 1 行の中にちょうど 1 回だけ出る。
				// (The key's own label in the header names the state too; it is not the row.)
				count := 0
				for _, text := range tt.Texts() {
					if !strings.HasPrefix(text, a.text("reloginAction")+testSeparator(a.Japanese)) {
						count += strings.Count(text, word)
					}
				}
				if count != 1 {
					t.Fatalf("%s ja=%t %+v: the word %q shows %d times: %v", tc.name, japanese, view, word, count, tt.Texts())
				}
			}
		}
	}
}
