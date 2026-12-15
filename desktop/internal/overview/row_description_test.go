package overview

import (
	"strings"
	"testing"
	"time"
)

// describeRow is the description the app draws for a row.
func describeRow(a *App, row Account) string {
	badge, _, dated := a.quotaAuthLabel(row)
	description, _ := a.rowDescription(row, testNow, "", false, a.rowFactsOf(row, testNow, badge, dated))
	return description
}

// useJST makes the local zone JST for the test, so that local times are fixed.
func useJST(t *testing.T) {
	t.Helper()
	original := time.Local
	time.Local = time.FixedZone("JST", 9*60*60)
	t.Cleanup(func() { time.Local = original })
}

// アカウント行の読み上げ説明は、先頭に行が語で示す状態を置き、残りを項目ごとの文に分ける。
// 時刻は画面と同じ短い形を先に、末尾の「正確な時刻」に各項目の名前と正確な時刻だけを置く。
func TestAccountRowDescriptionLeadsWithTheStateAndSplitsSentences(t *testing.T) {
	useJST(t)
	for _, tc := range []struct {
		japanese bool
		account  string
		want     string
	}{
		{
			true, "claude/side",
			"再ログインが必要。古い保存認証、保存済み認証の期限目安: 11/16 16:00、実行中のセッションの認証状態は不明。" +
				"5h リセットまで 2h13m、11/16 月 20:13。7d リセットまで 3d4h、11/19 木 22:00。記録 11/16 17:58。" +
				"正確な時刻: 保存済み認証の期限目安: 2026-11-16 16:00:00。5h リセットまで 2h13m、2026-11-16 20:13 月。7d リセットまで 3d4h、2026-11-19 22:00 木。記録 2026-11-16 17:58。",
		},
		{
			false, "claude/side",
			"Re-login needed. Saved auth stale · Saved expiry estimate: 11/16 16:00 · Running session sign-in: unknown. " +
				"5h Resets in 2h13m · 11/16 Mon 20:13. 7d Resets in 3d4h · 11/19 Thu 22:00. Recorded 11/16 17:58. " +
				"Exact times: Saved expiry estimate: 2026-11-16 16:00:00. 5h Resets in 2h13m · 2026-11-16 20:13 Mon. 7d Resets in 3d4h · 2026-11-19 22:00 Thu. Recorded 2026-11-16 17:58.",
		},
		{
			true, "cursor/main",
			"保存済み認証: 認証の判定不明、保存済み認証の期限目安なし、実行中のセッションの認証状態は不明。使用量の取得対象外。",
		},
	} {
		a := connectedApp(tc.japanese)
		for _, row := range a.Accounts {
			if row.key() != tc.account {
				continue
			}
			got := describeRow(a, row)
			if got != tc.want {
				t.Errorf("ja=%t %s description:\n got %q\nwant %q", tc.japanese, tc.account, got, tc.want)
			}
		}
	}
	// A login of another account leads the description of the row that shows it.
	a := connectedApp(true)
	a.setClaudeLoginMismatch(&claudeLoginMismatch{account: "main", signedInAs: "side"})
	if got := describeRow(a, a.Accounts[0]); !strings.HasPrefix(got, "side でログイン中。保存済み認証: ") {
		t.Errorf("the mismatch should lead the description: %q", got)
	}
}

// 行が語を出さない保存済み認証の期限間近（Codex）には、説明の先頭にも語を付けない。
// 語を出す行は、画面と同じ語を先頭に置く。
func TestAccountRowDescriptionLeadsOnlyWithAWordTheRowDraws(t *testing.T) {
	a := connectedApp(true)
	deadline := testNow.Add(72 * time.Hour)
	expiring := Account{
		Tool: "codex", Name: "side", GlobalMode: "shared", Credential: "expiring", ReloginBy: deadline,
		ReloginWarningStore: reloginWarningSavedCredential, managedLogin: codexLoginObservation{codexLoginSignedIn, testNow},
	}
	badge, _, dated := a.quotaAuthLabel(expiring)
	if lead := a.rowLoginState(expiring, badge, dated).lead(a); lead != "" {
		t.Errorf("a row that draws no word led with %q", lead)
	}
	if got := describeRow(a, expiring); strings.HasPrefix(got, "期限間近") || strings.HasPrefix(got, "再ログインが必要") {
		t.Errorf("the description names a state the row does not: %q", got)
	}
	stale := Account{Tool: "claude", Name: "side", Credential: "stale", ReloginWarningStore: reloginWarningSavedCredential}
	badge, _, dated = a.quotaAuthLabel(stale)
	if lead := a.rowLoginState(stale, badge, dated).lead(a); lead != "再ログインが必要" {
		t.Errorf("a stale login led with %q", lead)
	}
}

// 句点は重ねない。入力が空なら何も書かない。
func TestSentencesDoNotDoubleTheFullStopAndWriteNothingForNothing(t *testing.T) {
	if got := (&App{}).sentences("A.", "B"); got != "A. B." {
		t.Errorf("English sentences = %q", got)
	}
	if got := (&App{Japanese: true}).sentences("甲。", "乙"); got != "甲。乙。" {
		t.Errorf("Japanese sentences = %q", got)
	}
	if got := (&App{}).sentences(); got != "" {
		t.Errorf("sentences of nothing = %q", got)
	}
}

// 正確な形が短い形と同じなら何も足さず、1 部分だけ違えばその部分、部分の数が違えば正確な形の全文を返す。
func TestDifferingPartsKeepsOnlyWhatTheExactFormChanges(t *testing.T) {
	a := &App{}
	for _, tc := range []struct{ short, exact, want string }{
		{"a · b", "a · b", ""},
		{"a · 11/16 17:58 · c", "a · 2026-11-16 17:58 · c", "a · 2026-11-16 17:58"}, // a bare instant brings the part that says what it is
		{"a: 11/16 17:58 · c", "a: 2026-11-16 17:58 · c", "a: 2026-11-16 17:58"},
		{"a · 11/16 17:58 · 11/17 08:00", "a · 2026-11-16 17:58:00 · 2026-11-17 08:00:00", "a · 2026-11-16 17:58:00 · 2026-11-17 08:00:00"},
		{"a · b", "a · b · 2026-11-16", "a · b · 2026-11-16"},
	} {
		if got := a.differingParts(tc.short, tc.exact); got != tc.want {
			t.Errorf("differingParts(%q, %q) = %q, want %q", tc.short, tc.exact, got, tc.want)
		}
	}
}

// 過去のリセット（記録上のリセット）と次のリセットの目安、記憶した期間は、時刻ごとに自分の名前を 1 回だけ持つ。
func TestAccountRowDescriptionNamesEachExactInstantOnce(t *testing.T) {
	useJST(t)
	for _, tc := range []struct {
		name     string
		japanese bool
		row      func(a *App) Account
		want     string
	}{
		{"past reset", true, pastResetRow, "保存済み認証: 認証の判定不明、保存済み認証の期限目安なし、実行中のセッションの認証状態は不明。5h リセットまで 2h0m、11/16 月 20:00。記録上のリセット時刻を過ぎました。現在の残量は不明です。詳細で記録の日時とリセット日時を確認できます。7d: 前回の記録 95%、記録上のリセット 11/16 月 17:00。7d 次のリセットの目安 6 日 23 時間、11/23 月 17:00。記録 11/16 17:58。正確な時刻: 5h リセットまで 2h0m、2026-11-16 20:00 月。7d: 記録上のリセット 2026-11-16 17:00 月。7d 次のリセットの目安 6 日 23 時間、2026-11-23 17:00 月。記録 2026-11-16 17:58。"},
		{"past reset", false, pastResetRow, "Saved credential: Credential status unknown · No saved expiry estimate · Running session sign-in: unknown. 5h Resets in 2h0m · 11/16 Mon 20:00. The recorded reset times have passed. Current capacity is unknown. Open details for the recorded dates and reset times. 7d: Previous 95% · Recorded reset 11/16 Mon 17:00. 7d Estimated next reset 6d23h · 11/23 Mon 17:00. Recorded 11/16 17:58. Exact times: 5h Resets in 2h0m · 2026-11-16 20:00 Mon. 7d: Recorded reset 2026-11-16 17:00 Mon. 7d Estimated next reset 6d23h · 2026-11-23 17:00 Mon. Recorded 2026-11-16 17:58."},
		{"remembered period", true, rememberedPeriodRow, "保存済み認証: 認証の判定不明、保存済み認証の期限目安なし、実行中のセッションの認証状態は不明。5h リセットまで 2h0m、11/16 月 20:00。記録 11/16 17:58。7d 記録上のリセット時刻を経過、前回の記録 95%、記録上のリセット 11/16 月 17:00、観測時刻 11/16 15:00。7d 次のリセットの目安 6 日 23 時間、11/23 月 17:00。正確な時刻: 5h リセットまで 2h0m、2026-11-16 20:00 月。記録 2026-11-16 17:58。7d 記録上のリセット 2026-11-16 17:00 月、観測時刻 2026-11-16 15:00 月。7d 次のリセットの目安 6 日 23 時間、2026-11-23 17:00 月。"},
		{"remembered period", false, rememberedPeriodRow, "Saved credential: Credential status unknown · No saved expiry estimate · Running session sign-in: unknown. 5h Resets in 2h0m · 11/16 Mon 20:00. Recorded 11/16 17:58. 7d Recorded reset time passed · Previous 95% · Recorded reset 11/16 Mon 17:00 · Observed 11/16 15:00. 7d Estimated next reset 6d23h · 11/23 Mon 17:00. Exact times: 5h Resets in 2h0m · 2026-11-16 20:00 Mon. Recorded 2026-11-16 17:58. 7d Recorded reset 2026-11-16 17:00 Mon · Observed 2026-11-16 15:00 Mon. 7d Estimated next reset 6d23h · 2026-11-23 17:00 Mon."},
		{"statusline conflict", true, statuslineConflictRow, "保存済み認証: 認証の判定不明、保存済み認証の期限目安なし、実行中のセッションの認証状態は不明。7d リセットまで 3d0h、11/19 木 18:00。記録 11/16 17:58。5h 同じリセット日時のステータスライン記録で使用率が一致しません。記録上のリセット 11/16 月 19:00、前回の記録 48%、観測時刻 11/16 17:12。正確な時刻: 7d リセットまで 3d0h、2026-11-19 18:00 木。記録 2026-11-16 17:58。5h 記録上のリセット 2026-11-16 19:00 月、観測時刻 2026-11-16 17:12 月。"},
		{"statusline conflict", false, statuslineConflictRow, "Saved credential: Credential status unknown · No saved expiry estimate · Running session sign-in: unknown. 7d Resets in 3d0h · 11/19 Thu 18:00. Recorded 11/16 17:58. 5h Claude statusline readings disagree for this reset. Usage is unknown. · Recorded reset 11/16 Mon 19:00 · Previous 48% · Observed 11/16 17:12. Exact times: 7d Resets in 3d0h · 2026-11-19 18:00 Thu. Recorded 2026-11-16 17:58. 5h Recorded reset 2026-11-16 19:00 Mon · Observed 2026-11-16 17:12 Mon."},
		{"early reset", true, earlyResetRow, "保存済み認証: 認証の判定不明、保存済み認証の期限目安なし、実行中のセッションの認証状態は不明。7d リセットまで 3d0h、11/19 木 18:00。記録 11/16 17:58。5h 古い値 89%、観測時刻 11/16 17:12、記録上のリセット 11/16 月 18:00。5h リセットされた可能性 0%（未確認: 提供元の新しい値を未取得） 観測時刻 11/16 17:58。正確な時刻: 7d リセットまで 3d0h、2026-11-19 18:00 木。記録 2026-11-16 17:58。5h 古い値 観測時刻 2026-11-16 17:12 月、記録上のリセット 2026-11-16 18:00 月。5h リセットされた可能性 0%（未確認: 提供元の新しい値を未取得） 観測時刻 2026-11-16 17:58 月。"},
		{"early reset", false, earlyResetRow, "Saved credential: Credential status unknown · No saved expiry estimate · Running session sign-in: unknown. 7d Resets in 3d0h · 11/19 Thu 18:00. Recorded 11/16 17:58. 5h Stale 89% · Observed 11/16 17:12 · Recorded reset 11/16 Mon 18:00. 5h Possibly reset to 0% (unconfirmed: no newer provider reading) Observed 11/16 17:58. Exact times: 7d Resets in 3d0h · 2026-11-19 18:00 Thu. Recorded 2026-11-16 17:58. 5h Stale Observed 2026-11-16 17:12 Mon · Recorded reset 2026-11-16 18:00 Mon. 5h Possibly reset to 0% (unconfirmed: no newer provider reading) Observed 2026-11-16 17:58 Mon."},
	} {
		a := connectedApp(tc.japanese)
		if got := describeRow(a, tc.row(a)); got != tc.want {
			t.Errorf("%s ja=%t:\n got %q\nwant %q", tc.name, tc.japanese, got, tc.want)
		}
	}
}

// pastResetRow has a current 5h window and a 7d window whose reset has passed.
func pastResetRow(a *App) Account {
	row := a.Accounts[0]
	usage := *row.Usage
	usage.Windows = []Window{
		{ID: "five_hour", Minutes: 300, Used: 16, ResetsAt: testNow.Add(2 * time.Hour)},
		{ID: "seven_day", Minutes: 10080, Used: 95, ResetsAt: testNow.Add(-time.Hour)},
	}
	row.Usage = &usage
	return row
}

// rememberedPeriodRow has a remembered 7d period whose reset has passed.
func rememberedPeriodRow(a *App) Account {
	row := a.Accounts[0]
	usage := *row.Usage
	usage.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 16, ResetsAt: testNow.Add(2 * time.Hour)}}
	row.Usage = &usage
	row.rememberedPeriods = []rememberedQuotaPeriod{{
		Window: Window{ID: "seven_day", Minutes: 10080, Used: 95, ResetsAt: testNow.Add(-time.Hour)}, at: testNow.Add(-3 * time.Hour),
	}}
	return row
}

// statuslineConflictRow has a 7d window and a 5h window whose statusline disagrees with its reading.
func statuslineConflictRow(a *App) Account {
	row := a.Accounts[0]
	used := func(v float64) *float64 { return &v }
	usage := *row.Usage
	usage.Windows = []Window{{ID: "seven_day", Minutes: 10080, Used: 34, ResetsAt: testNow.Add(72 * time.Hour)}}
	usage.WindowConflicts = []windowConflict{{
		ID: "five_hour", Reason: statuslineConflictReason, ResetsAt: testNow.Add(time.Hour),
		LastCallback: &callbackReading{UsedPercent: used(48), ObservedAt: testNow.Add(-48 * time.Minute)},
	}}
	row.Usage = &usage
	row.QuotaGeneration = quotaRecordTime{Time: testNow.Add(-24 * time.Hour)}
	return row
}

// earlyResetRow has a 5h window that may have reset early: a stale value and an unconfirmed one, each observed at its own time.
func earlyResetRow(a *App) Account {
	row := a.Accounts[0]
	used := func(v float64) *float64 { return &v }
	usage := *row.Usage
	usage.Windows = []Window{{ID: "seven_day", Minutes: 10080, Used: 34, ResetsAt: testNow.Add(72 * time.Hour)}}
	usage.WindowConflicts = []windowConflict{{
		ID: "five_hour", Reason: earlyResetReason, ResetsAt: testNow.Add(3 * time.Hour),
		StaleReading: &staleReading{UsedPercent: used(89), ResetsAt: testNow.Add(30 * time.Second), ObservedAt: testNow.Add(-48 * time.Minute)},
		Unconfirmed:  &callbackReading{UsedPercent: used(0), ObservedAt: testNow.Add(-2 * time.Minute)},
	}}
	row.Usage = &usage
	return row
}

// 架空データの行は、認証の項目が空でも空の文で始まらない。先頭の語がある行は、認証の項目で同じ語を繰り返さない。
func TestAccountRowDescriptionSkipsEmptyItemsAndRepeatsNoLeadWords(t *testing.T) {
	useJST(t)
	expired := func(a *App) Account {
		return Account{
			Tool: "cursor", Name: "main", Credential: "stale", ReloginBy: testNow.Add(-2 * time.Hour),
			ReloginWarningStore: reloginWarningSavedCredential, GlobalMode: "shared",
		}
	}
	demo := func(a *App) Account { return a.Accounts[0] }
	for _, tc := range []struct {
		name     string
		live     bool
		japanese bool
		row      func(a *App) Account
		want     string
	}{
		{"demo claude/main", false, true, demo, "5h リセットまで 2h13m、11/16 月 20:13。7d リセットまで 3d4h、11/19 木 22:00。正確な時刻: 5h リセットまで 2h13m、2026-11-16 20:13 月。7d リセットまで 3d4h、2026-11-19 22:00 木。"},
		{"demo claude/main", false, false, demo, "5h Resets in 2h13m · 11/16 Mon 20:13. 7d Resets in 3d4h · 11/19 Thu 22:00. Exact times: 5h Resets in 2h13m · 2026-11-16 20:13 Mon. 7d Resets in 3d4h · 2026-11-19 22:00 Thu."},
		{"expired cursor", true, true, expired, "保存済み認証の期限切れ。保存済み認証の期限目安: 11/16 16:00、実行中のセッションの認証状態は不明。使用量の取得対象外。正確な時刻: 保存済み認証の期限目安: 2026-11-16 16:00:00。"},
		{"expired cursor", true, false, expired, "Saved credentials expired. Saved expiry estimate: 11/16 16:00 · Running session sign-in: unknown. Quota tracking unsupported. Exact times: Saved expiry estimate: 2026-11-16 16:00:00."},
	} {
		a := testApp()
		a.Japanese, a.live = tc.japanese, tc.live
		if got := describeRow(a, tc.row(a)); got != tc.want {
			t.Errorf("%s ja=%t:\n got %q\nwant %q", tc.name, tc.japanese, got, tc.want)
		}
	}
}
