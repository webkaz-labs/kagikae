package overview

var messages = map[string][2]string{
	"title":         {"Subscription overview", "サブスクリプション概要"},
	"subtitle":      {"See each account and its independent limits.", "アカウントごとの使用状況を確認できます。"},
	"demo":          {"Demo · synthetic accounts", "デモ: 架空のアカウント"},
	"live":          {"CLI · last manual reading", "CLI: 手動で取得した記録"},
	"liveAction":    {"Read live accounts", "実データを取得"},
	"refresh":       {"Refresh demo", "デモを更新"},
	"refreshLive":   {"Read CLI again", "CLI から再取得"},
	"loading":       {"Refreshing… Previous readings are stale.", "更新中。前回の記録を表示しています。"},
	"failure":       {"Refresh failed. Previous readings are stale. Retry when ready.", "更新に失敗しました。前回の記録を表示しています。再度お試しください。"},
	"empty":         {"No accounts in this view.", "表示するアカウントがありません。"},
	"select":        {"Select an account to inspect its windows.", "アカウントを選んで使用状況を確認できます。"},
	"unknown":       {"Unknown usage", "使用率不明"},
	"noReading":     {"No reading", "記録なし"},
	"noReadingHint": {"A binding or missing reading does not establish available capacity.", "固定の内容や記録の有無から、残量は判断できません。"},
	"stale":         {"Stale reading", "古い記録"},
	"active":        {"Recorded selection", "記録上の選択"},
	"inactive":      {"Captured account", "保存済みアカウント"},
	"used":          {"used", "使用"},
	"reset":         {"Resets in", "リセットまで"},
	"resetUnknown":  {"Reset time unknown", "リセット時刻不明"},
	"ageUnknown":    {"Reading time unknown", "取得時刻不明"},
	"age":           {"Reading age", "記録の経過"},
	"sourceLocal":   {"Source: local tool reading", "取得元: ツールの記録"},
	"sourceCache":   {"Source: remembered reading", "取得元: 保存された情報"},
	"independent":   {"Windows are independent. Capacity is never added across accounts.", "各期間の上限は独立しています。アカウント間の残量は合算しません。"},
	"cacheHint":     {"Manual reads respect the CLI cache; they do not force a provider request.", "手動取得でも CLI のキャッシュが適用されます。通信の強制更新ではありません。"},
	"legend":        {"Percentages show used quota.", "数字は使用率です。"},
	"accounts":      {"Accounts", "アカウント"},
	"all":           {"All tools", "すべてのツール"},
	"theme":         {"Appearance", "表示設定"},
	"system":        {"System", "システム"},
	"light":         {"Light", "ライト"},
	"dark":          {"Dark", "ダーク"},
	"filter":        {"Filter tools", "ツールで絞り込み"},
	"details":       {"Account details", "アカウント詳細"},
}

func (a *App) text(key string) string {
	index := 0
	if a.Japanese {
		index = 1
	}
	return messages[key][index]
}
