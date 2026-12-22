package overview

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// 共有の切替の説明は、CLI が Claude を設定の参照で切り替える環境でだけ、
// 開いている会話が移ることを書く。確認・適用後の読み取り・管理画面で同じ文を使う。
func TestSharedSwitchImpactFollowsTheTool(t *testing.T) {
	const (
		moves  = "開いている会話は次のターンから side に移ります。固定した作業先と kae run の会話は変わりません。独立環境で開いている会話も変わりません。"
		login  = "通常の Claude が使うログインを、このアカウントの管理ログインに切り替え、グローバルの独立設定を解除します。作業先の固定は変わりません。"
		stays  = "固定のない作業先では、新規起動時に実ホームの認証情報を使います。実行中のセッションは元のログイン先を使い続ける場合があります。"
		manage = "実ホームの認証情報を置き換え、このツールのグローバルな独立環境を解除します。作業先の固定はそのままです。実行中のセッションは元のアカウントを使う場合があります。"
	)
	platform := claudeSwitchReference
	t.Cleanup(func() { claudeSwitchReference = platform })
	for _, tc := range []struct {
		name, tool string
		reference  bool
		moves      bool
	}{
		{"claude by reference", "claude", true, true},
		{"claude by copy", "claude", false, false},
		{"codex", "codex", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claudeSwitchReference = tc.reference
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(switchToolJSON(tc.tool, true, false))}, nil
			})
			a.Japanese = true
			a.Publish = func(fn func()) { fn() }
			target := switchTarget{Tool: tc.tool, Account: "side"}
			plan := a.Switcher.execute(context.Background(), target, true)
			if !plan.Confirmed {
				t.Fatal("fixture plan was not confirmed")
			}

			a.quickSwitchTarget, a.quickSwitchOpen, a.switchPlan = &target, true, &plan
			review := ui.NewTester(a.View, 450, 700)
			if review.HasText(moves) != tc.moves || review.HasText(login) != tc.moves || review.HasText(stays) == tc.moves {
				t.Fatal("the review describes another tool's switch", review.Texts())
			}

			a.quickSwitchTarget = nil
			a.switchResult = &switchOutcome{Target: target, Confirmed: true, Applied: true}
			a.quickSwitchReadStatus, a.quickSwitchObservedSelection = "quickSwitchSelectionMatches", target
			result := ui.NewTester(func(c *ui.Context) { a.quickSwitchReadFeedback(c) }, 450, 700)
			if result.HasText(moves) != tc.moves || result.HasText(stays) == tc.moves {
				t.Fatal("the result describes another tool's switch", result.Texts())
			}

			a.switchResult, a.quickSwitchOpen = nil, false
			a.ManagementAccount = tc.tool + "/side"
			management := ui.NewTester(func(c *ui.Context) { a.managementSwitchControls(c) }, 600, 900)
			if management.HasText(moves) != tc.moves || management.HasText(login) != tc.moves || management.HasText(manage) == tc.moves {
				t.Fatal("Management describes another tool's switch", management.Texts())
			}
		})
	}
}
