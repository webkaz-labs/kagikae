package overview

import (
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
