package overview

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 一覧の上の警告は 1 つの帯に重大度順で集め、2 行を見せて残りを数える。件数を押すと
// 残りが開き、閉じるまで消えない移動済み通知の操作もそこにある（DESIGN.md の list notices）。
func TestListNoticesShareOneBandAndCountTheRest(t *testing.T) {
	const path = "/fixture-home/.claude/.credentials.json"
	for _, tc := range []struct {
		japanese                                       bool
		plaintext, mismatch, moved, more, fewer, close string
	}{
		{
			false, "Plaintext Claude login found. Check kae doctor.", "claude / main: Signed in as side",
			"Moved a plaintext Claude login into kae's preservation.", "1 more", "Show fewer", "Dismiss",
		},
		{
			true, "平文の Claude のログインがあります。kae doctor を確認してください。", "claude / main: side でログイン中",
			"平文の Claude のログインを kae の保全記録へ移しました。", "ほか 1 件", "表示を減らす", "閉じる",
		},
	} {
		for _, view := range testScreens {
			a := connectedApp(tc.japanese)
			a.claudePlaintext = []string{path}
			a.setClaudeLoginMismatch(&claudeLoginMismatch{account: "main", signedInAs: "side", command: "kae relogin claude main"})
			a.claudePlaintextMovedFiles = []claudePlaintextMovedFile{{path: path, id: "0c876c55deb23caf7e19c2d1fc886a1c"}}
			where := fmt.Sprintf("ja=%t %+v", tc.japanese, view)
			tt := ui.NewTesterWith(a.View, view.width, testViewHeight, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
			writeTestPNG(t, os.Getenv("KAE_LIST_NOTICES_RENDER_DIR"), fmt.Sprintf("notices-%t-%d-%v", tc.japanese, view.width, view.scale), tt.Image())
			first, hasFirst := tt.Find(tc.plaintext)
			second, hasSecond := tt.Find(tc.mismatch)
			if !hasFirst || !hasSecond || first.Y >= second.Y || tt.HasText(tc.moved) || !tt.HasText(tc.more) {
				t.Fatalf("%s: the band should show the two most severe lines and count the third: %v", where, tt.Texts())
			}
			info, ok := tt.AccessByRole(ui.RoleStatus, tc.plaintext)
			if !ok || !strings.Contains(info.Description, path) || !strings.Contains(info.Description, "kae doctor") {
				t.Fatalf("%s: the plaintext line lost its help: %+v", where, info)
			}
			if err := tt.Click(tc.more); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleStatus, tc.moved); !ok || !tt.HasText(tc.fewer) || !tt.HasText(tc.close) {
				t.Fatalf("%s: the count did not open the moved notice: %v", where, tt.Texts())
			}
			writeTestPNG(t, os.Getenv("KAE_LIST_NOTICES_RENDER_DIR"), fmt.Sprintf("notices-open-%t-%d-%v", tc.japanese, view.width, view.scale), tt.Image())
			if err := tt.Click(tc.close); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if tt.HasText(tc.moved) || tt.HasText(tc.fewer) || tt.HasText(tc.more) || !tt.HasText(tc.mismatch) {
				t.Fatalf("%s: Dismiss should leave the two lines without a count: %v", where, tt.Texts())
			}
			if !tt.Focused(a.text("allCompact")) {
				t.Fatalf("%s: Dismiss should send focus to the active filter, which is always drawn", where)
			}
		}
	}
}

// 警告がなければ帯は出ない。状態の領域がどの警告にも無いことで確かめる。
func TestListNoticesAreAbsentWithoutWarnings(t *testing.T) {
	a := connectedApp(false)
	tt := ui.NewTester(a.View, 450, testViewHeight)
	for _, key := range []string{"claudePlaintextFallback", "claudePlaintextMoved"} {
		if _, ok := tt.AccessByRole(ui.RoleStatus, a.text(key)); ok {
			t.Fatalf("an app with no warning drew %s: %v", key, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleStatus, "claude / main: Signed in as side"); ok || tt.HasText("1 more") {
		t.Fatalf("an app with no warning drew a mismatch line or a count: %v", tt.Texts())
	}
}

// 帯は渡された順によらず重大度の順に並べる。危険、注意、情報の順で、2 行を見せて残りを数える。
func TestNoticeBandOrdersLinesBySeverity(t *testing.T) {
	a := testApp()
	notices := []notice{{text: "info line", level: noticeInfo}, {text: "warning line", level: noticeWarning}, {text: "danger line", level: noticeDanger}}
	tt := ui.NewTester(func(c *ui.Context) { a.noticeBand(c, notices) }, 450, 300)
	danger, hasDanger := tt.Find("danger line")
	warning, hasWarning := tt.Find("warning line 1 more")
	if !hasDanger || !hasWarning || danger.Y >= warning.Y || tt.HasText("info line") {
		t.Fatalf("the band did not sort its lines: %v", tt.Texts())
	}
}

// 開いた帯も、行が 2 つ以下になれば閉じた状態に戻り、また増えたときに開いたままにならない。
func TestNoticeBandClosesWhenItsLinesFit(t *testing.T) {
	a := testApp()
	three := []notice{{text: "one", level: noticeWarning}, {text: "two", level: noticeWarning}, {text: "three", level: noticeWarning}}
	notices := three
	tt := ui.NewTester(func(c *ui.Context) { a.noticeBandIn(c, notices, true) }, 450, 300)
	if err := tt.Click("1 more"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("three") {
		t.Fatalf("the count did not open the band: %v", tt.Texts())
	}
	notices = three[:2]
	tt.Frame()
	notices = three
	tt.Frame()
	if tt.HasText("three") || !tt.HasText("1 more") {
		t.Fatalf("the band stayed open after its lines fit: %v", tt.Texts())
	}
}
