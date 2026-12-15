package overview

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// 再ログインの一覧は、要対応（期限切れ → 承認が必要 → 期限間近 → 警告なし）の順に並べ、
// 状態の語を行に出す（DESIGN.md の re-login list）。
func TestReloginListOrdersRowsByTierAndNamesTheState(t *testing.T) {
	saved := func(tool, name, credential string) Account {
		return Account{Tool: tool, Name: name, GlobalMode: "shared", Credential: credential, ReloginBy: testNow.Add(72 * 3600e9), ReloginWarningStore: reloginWarningSavedCredential}
	}
	codexSignIn := saved("codex", "alt", "ok")
	codexSignIn.managedLogin = codexLoginObservation{codexLoginRequired, testNow}
	for _, tc := range []struct {
		name     string
		accounts []Account
		order    []string // 上から並ぶ行の名前
		words    map[string]string
	}{
		{
			name: "candidates",
			accounts: []Account{
				saved("claude", "main", "expiring"), saved("claude", "side", "stale"),
				saved("codex", "main", "expiring"), saved("codex", "side", "stale"), saved("codex", "alt", "ok"),
			},
			order: []string{"claude / side", "codex / side", "claude / main", "codex / main"},
			words: map[string]string{"claude / side": "rowReloginNeeded", "codex / side": "rowReloginNeeded", "claude / main": "savedAuthCompactExpiring", "codex / main": "savedAuthCompactExpiring"},
		},
		{
			name:     "all accounts",
			accounts: []Account{saved("claude", "main", "ok"), saved("codex", "main", "ok"), codexSignIn},
			order:    []string{"codex / alt", "claude / main", "codex / main"},
			words:    map[string]string{"codex / alt": "rowReloginNeeded", "claude / main": "authOK", "codex / main": "authOK"},
		},
	} {
		for _, japanese := range []bool{false, true} {
			for _, view := range []struct {
				width int
				scale float32
			}{{450, 1}, {360, 1}, {360, 1.5}} {
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					t.Error("showing the list invoked the CLI runner")
					return runner.ReadResult{}, nil
				})
				a.Manage = func() {}
				a.Japanese = japanese
				a.Accounts = append([]Account(nil), tc.accounts...)
				a.reloginOverviewOpen, a.reloginOverviewAll = true, tc.name == "all accounts"
				tt := ui.NewTesterWith(a.View, view.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
				var last float32 = -1
				for _, name := range tc.order {
					button, ok := tt.AccessByRole(ui.RoleButton, a.text("reloginGuide")+" · "+name)
					if !ok || button.Bounds.Y <= last {
						t.Fatalf("%s ja=%t %+v: %s is missing or out of order: %v", tc.name, japanese, view, name, tt.Texts())
					}
					last = button.Bounds.Y
					if word := a.text(tc.words[name]); !tt.HasText(word) {
						t.Fatalf("%s ja=%t %+v: %s lacks the state %q: %v", tc.name, japanese, view, name, word, tt.Texts())
					}
				}
				if tc.name == "candidates" {
					if _, ok := tt.AccessByRole(ui.RoleButton, a.text("reloginGuide")+" · codex / alt"); ok {
						t.Fatalf("%s: an account with no warning joined the candidates", tc.name)
					}
				}
				writeTestPNG(t, os.Getenv("KAE_RELOGIN_LIST_RENDER_DIR"), fmt.Sprintf("relogin-list-%s-%t-%d-%v", tc.name[:3], japanese, view.width, view.scale), tt.Image())
			}
		}
	}
}
