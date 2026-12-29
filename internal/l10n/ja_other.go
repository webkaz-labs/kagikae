package l10n

// jaOther renders the human output no other area owns: prompts, confirmations
// and the picker's text.
var jaOther = map[string]string{
	"Next %s account (Enter to finish): ":                                                       "次に使う %s アカウント（Enter で終了）: ",
	"Share the history of thread %s from codex/%s with codex/%s and reopen it here? [y/N]: ":    "スレッド %s の履歴を codex/%s から codex/%s に共有し、この端末で再開しますか？ [y/N]: ",
	"Share the history of session %s from claude/%s with claude/%s and reopen it here? [y/N]: ": "セッション %s の履歴を claude/%s から claude/%s に共有し、この端末で再開しますか？ [y/N]: ",
	"Sign-in account": "ログインするアカウント",
	"Use this account in the official sign-in tab next to this one.": "隣の公式ログインタブで、このアカウントを使ってください。",

	// completion_install.go: the registration menu and the shell steps after it.
	"Register kae %s completion:":                                                       "kae の %s 補完の登録先:",
	"  1) completion file in the shell's standard dir (%s) [default]":                   "  1) シェルの標準ディレクトリの補完ファイル（%s）[既定]",
	"  2) global mise [hooks.enter] (opt-in, experimental)":                             "  2) グローバル mise の [hooks.enter]（明示的に選んだ場合のみ、実験的）",
	"  2) global mise [hooks.enter] (opt-in, experimental) — mise not detected on PATH": "  2) グローバル mise の [hooks.enter]（明示的に選んだ場合のみ、実験的。PATH に mise が見つかりません）",
	"  3) print the script only":                                                        "  3) スクリプトを表示するだけ",
	"Choice [1]: ":                                                                      "選択 [1]: ",
	"zsh: if completion does not update, rebuild the cache:\n%s":                        "zsh: 補完が更新されない場合は、キャッシュを作り直してください:\n%s",
	"Open a new shell. If completion does not appear, your zsh completion\ncache is stale — remove your compdump and rebuild it:\n%s":       "新しいシェルを開いてください。補完が出ない場合は zsh の補完キャッシュが古くなっています。\ncompdump を削除して作り直してください:\n%s",
	"Ensure this is on your fpath, e.g. add to ~/.zshrc:\n  fpath=(%s $fpath)\n  autoload -Uz compinit && compinit\nThen open a new shell.": "次の行が fpath に入っていることを確認してください（例: ~/.zshrc に追加する）:\n  fpath=(%s $fpath)\n  autoload -Uz compinit && compinit\nそのあと新しいシェルを開いてください。",
	"Open a new shell to load it.": "読み込むには新しいシェルを開いてください。",

	// internal/picker: the empty result, the footer and the empty filter's placeholder.
	"no matching place": "一致する場所がありません",
	"up/down move   enter choose   esc clear or cancel": "上下 移動   Enter 決定   Esc 絞り込み解除またはキャンセル",
	"type to filter": "入力して絞り込み",

	// resume.go: the list of kae resume codex. A key keeps its name (docs/L10N-JA.md).
	"Codex conversations":                   "Codex の会話",
	"current account: %s":                   "今のアカウント: %s",
	"account to resume with: %s":            "再開するアカウント: %s",
	"Search: ":                              "検索: ",
	"Updated":                               "更新",
	"Started by":                            "始めたアカウント",
	"Folder":                                "フォルダー",
	"Conversation":                          "会話",
	"all folders":                           "すべてのフォルダー",
	"this folder":                           "今のフォルダー",
	"select":                                "選ぶ",
	"Enter resume with the current account": "Enter 今のアカウントで再開",
	"Enter resume with %s":                  "Enter %s で再開",
	"Ctrl-F continue in a copy":             "Ctrl-F コピーして続ける",
	"Esc close":                             "Esc 閉じる",
	"just now":                              "たった今",
	"%dm ago":                               "%d 分前",
	"%dh ago":                               "%d 時間前",
	"yesterday %s":                          "昨日 %s",
	"(no name)":                             "（名前なし）",
	"No conversation matches.":              "一致する会話はありません。",
	"No conversations in this folder. Tab shows those of all folders.": "このフォルダーの会話はありません。Tab ですべてのフォルダーの会話を表示します。",

	// uninstall.go.
	"Apply this exact removal plan? Type uninstall to confirm: ": "この削除計画をそのまま適用する場合は uninstall と入力してください: ",
	// preservation.go. The answer is the ID itself, in every language.
	"Preserved copy %s may be the only surviving credential copy. Permanently delete it? Type its ID to confirm: ": "保全したコピー %s は、残っている唯一の認証情報のコピーかもしれません。完全に削除する場合は、確認のためその ID を入力してください: ",
}
