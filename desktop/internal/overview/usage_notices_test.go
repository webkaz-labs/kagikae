package overview

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 保存済み認証の期限切れは、アカウント詳細の帯に出る。新しい認証の行には出さない。
// 期限切れの行が上限到達でもあるときは、期限切れが上限の行より先に 1 行目へ出る（DESIGN.md の attention band）。
func TestAccountDetailBandReportsAnExpiredSavedLogin(t *testing.T) {
	for _, tc := range []struct {
		japanese      bool
		expiry, limit string
	}{
		{false, "The saved credentials have expired.", "5h: Limit reached."},
		{true, "保存済み認証の期限が切れています。", "5h: 上限に達しています。"},
	} {
		a := connectedApp(tc.japanese)
		reached := a.Accounts[1]
		usage := *reached.Usage
		usage.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(3 * time.Hour)}}
		reached.Usage = &usage
		for _, row := range []struct {
			name         string
			account      Account
			expired, hit bool
		}{
			{"expired", a.Accounts[1], true, false},
			{"fresh", a.Accounts[0], false, false},
			{"expired and at the limit", reached, true, true},
		} {
			account := row.account
			tt := ui.NewTester(func(c *ui.Context) { a.detail(c, &account, testNow, true) }, 450, 800)
			expiry, limit := -1, -1
			for i, text := range tt.Texts() {
				switch {
				case strings.Contains(text, tc.expiry):
					expiry = i
				case strings.Contains(text, tc.limit):
					limit = i
				}
			}
			if (expiry >= 0) != row.expired || (limit >= 0) != row.hit || row.hit && expiry > limit {
				t.Errorf("ja=%t %s: expiry at %d, limit at %d: %v", tc.japanese, row.name, expiry, limit, tt.Texts())
			}
		}
	}
}

// 記録のない行の詳細カードは内容の高さで止まり、枠は下の端から 30% を超えない。
func TestAccountDrawerFitsItsContentWithoutAReading(t *testing.T) {
	for _, view := range testScreens {
		a := connectedApp(true)
		a.openDetail("cursor/main")
		tt := ui.NewTesterWith(a.View, view.width, testViewHeight, ui.TesterOptions{Preferences: ui.Preferences{TextScale: view.scale, ReduceMotion: true}})
		writeTestPNG(t, os.Getenv("KAE_ACCOUNT_DRAWER_RENDER_DIR"), fmt.Sprintf("drawer-%d-%v", view.width, view.scale), tt.Image())
		note, ok := tt.Find("記録なし")
		heading, hasHeading := tt.Find("いまの利用枠")
		if !ok || !hasHeading || note.Y < testViewHeight*.7 || heading.Y < testViewHeight*.7 {
			t.Fatalf("%+v: the card should sit as low as its content allows: %v", view, tt.Texts())
		}
	}
}
