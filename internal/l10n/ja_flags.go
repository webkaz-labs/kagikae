package l10n

// jaFlags renders the flag descriptions a usage block prints (FlagUsage). Each is
// one noun phrase without a closing 「。」 and without backquotes, which the
// flag package would take as the value's name (docs/L10N-JA.md § 訳さないもの).
var jaFlags = map[string]string{
	"save only when the pin plugin policy revision matches":                                    "固定ディレクトリ用プラグイン設定のリビジョンが一致するときだけ保存",
	"show or change automatic login maintenance":                                               "認証の自動更新の設定を表示または変更",
	"open a dedicated Chrome profile for this account on macOS":                                "macOS でこのアカウント専用の Chrome プロファイルを開く",
	"record as usual but print only the statusline warning":                                    "通常どおり記録し、statusline の警告だけを表示",
	"explain local Claude launch attribution without recording usage":                          "利用枠を記録せずに Claude の起動環境とアカウントの照合結果を表示",
	"store scope for preview or named relogin":                                                 "プレビューまたはアカウント名を指定した再ログインのストアの範囲",
	"refresh due managed Codex logins and watch saved Claude login deadlines":                  "期限が近い管理下の Codex ログインをリフレッシュし、保存した Claude ログインの期限を監視",
	"preview accounts whose saved login needs review; requires --dry-run":                      "保存済み認証を確認する候補を表示（--dry-run が必要）",
	"approve an idle managed Codex login using a device code":                                  "使用中でない管理対象の Codex ストアにデバイスコードで再ログイン",
	"check or renew a managed Claude Keychain login":                                           "管理対象の Claude キーチェーン認証を確認またはリフレッシュ",
	"verify the login from the configured Chrome profile on macOS":                             "macOS で設定済みの Chrome プロファイルのログイン先を確認",
	"prepare, apply, or discard a verified Codex browser login":                                "本人確認済みの Codex ブラウザ認証を準備、適用、または破棄します",
	"include the reason for each account (pick only)":                                          "アカウントごとの選定理由を追加（pick のみ）",
	"TOOL/ACCOUNT for saved quota (list) or reset periods (history)":                           "保存済み利用枠（list）またはリセット期間（history）の対象 TOOL/ACCOUNT",
	"subscription tool for quota list or pick (claude or codex)":                               "quota list または quota pick の対象ツール（claude または codex）",
	"try the selected managed Codex file store for an expired capture (watch only)":            "保存済みの認証情報が期限切れの場合に、選択中の Codex の管理対象ファイル認証ストアを試す（watch のみ）",
	"try the active shared Codex file for the named account's expired capture (watch only)":    "指定したアカウントの保存済み認証情報が期限切れの場合に、使用中の共有 Codex の認証ファイルを試す（watch のみ）",
	"show what is open and the shared app's account only; read no saved login (list only)":     "どのアプリが開いているかと共通のアプリのアカウントだけを表示し、保存済みのログインを読まない（list のみ）",
	"include all account rows in a shared Codex local projection":                              "共有 Codex の端末内の記録と、すべてのアカウントの行を表示",
	"include validated local or cached readings without adding provider requests (watch only)": "追加のプロバイダー取得なしでローカルまたは保存済みの記録を表示（watch のみ）",
	"trigger a read-only JSON watch snapshot on a newline from a pipe":                         "パイプから改行を受け取ると観測結果を読み取り JSON で出力",
	"watch local or cached readings without provider requests or persistence":                  "プロバイダーへの問い合わせや保存をせず、端末内の利用枠を定期表示",
	"list account readings without provider requests or usage cache writes":                    "プロバイダー取得と利用枠キャッシュの書き込みなしでアカウントの記録を一覧",
	"session observation source (managed_server or herdr)":                                     "セッションの取得元（managed_server または herdr）",
	// Common flags (internal/cmd/app.go).
	"output format: text or json":             "出力形式: text または json",
	"shorthand for --format json":             "--format json の短縮形",
	"answer confirmations yes without asking": "確認を求めずに yes と回答",
	"disable color in human text output":      "人向けテキスト出力の色の無効化",
	"explicit config file path":               "明示する設定ファイルのパス",
	"print planned actions without writing":   "書き込まずに変更予定を表示",
	"shared environment (default)":            "共有環境（既定）",
	"alias for --shared":                      "--shared の別名",
	"isolated environment":                    "独立環境",
	"alias for --isolated":                    "--isolated の別名",
	"profile to resolve (default: $KAE_PROFILE, then config default_profile)": "解決するプロファイル（既定: $KAE_PROFILE、次に設定の default_profile）",
	"alias for --profile": "--profile の別名",

	// kae add.
	"restore the previous login after capturing (login flow only)":                  "登録後に元のログインを復元（ログインを伴う登録のみ）",
	"snapshot the current live auth state without launching a login flow":           "ログインを起動せず、現在の認証状態をスナップショットとして保存",
	"record this login identity for the account when auto-detection is unavailable": "自動検出できない場合にアカウントに記録するログイン識別子",

	// kae use.
	"switch even when open Claude conversations may stop at Claude's account choice":                               "開いている Claude の会話が Claude のアカウント選択で止まりうる場合も切り替え",
	"apply a resolved profile while preserving global isolated selections":                                         "グローバルな独立環境の選択を保ったまま、解決したプロファイルを適用",
	"suppress the success report (for hooks; bare use)":                                                            "成功の報告の抑止（フック用、引数なしの kae use のみ）",
	"do not restart codex's managed daemon when it is not using the account the command leaves live; warn instead": "codex の管理デーモンがコマンドの後に有効なアカウントを使っていなくても再起動せず、警告だけを表示",

	// Account tables (status, accounts, ls).
	"show all account columns (Identity, Driver), absolute reset times and reading ages": "アカウント表の全列（識別子、ドライバー）、リセット日時、記録の経過を表示",
	"alias for --full": "--full の別名",

	// Places (ls, open, cd).
	"list every directory bound with kae pin (alias of kae ls pin)":                    "kae pin で固定したディレクトリをすべて一覧（kae ls pin と同じ）",
	"list a tool's places without account or subscription readings":                    "アカウントや利用枠の記録を調べずにツールの場所だけを表示",
	"print the current place's path for the target":                                    "対象の現在の場所のパスを表示",
	"the place number N of the target's kae ls listing":                                "対象の kae ls の一覧での場所の番号 N",
	"the nearest effective ancestor project level":                                     "上位のディレクトリで最も近い有効なプロジェクトレベル",
	"a project level below the current directory":                                      "現在のディレクトリより下のプロジェクトレベル",
	"the tool's real home":                                                             "ツールの実ホーム",
	"the directory holding a project level's .claude/ or .codex/":                      "プロジェクトレベルの .claude/ または .codex/ を持つディレクトリ",
	"choose among the target's places in the picker, even when it has a current place": "現在の場所があっても、対象の場所からピッカーで選択",

	// kae pin, kae unpin.
	"one private store for this directory's tree, kept across account switches (claude only)": "アカウントの切替をまたいで保つ、このディレクトリのツリー専用のストア（claude のみ）",
	"alias for --tree": "--tree の別名",
	"do not leave ./.config/<tool> links to this directory's stores (and remove the ones kae made here)": "このディレクトリのストアへの ./.config/<tool> のリンクの抑止（kae がここに作ったリンクも削除）",
	"also delete this directory's per-directory keychain credentials (sessions and settings are kept)":   "このディレクトリ専用のキーチェーンの認証情報も削除（セッションと設定は保持）",

	// kae run.
	"inject the env-profile vars only (no home redirect, no lock)":                                  "環境変数プロファイルの変数だけを注入（ホームの差し替えなし、ロックなし）",
	"share settings and sessions with a private account login":                                      "設定とセッションを共有し、指定アカウントの認証で起動",
	"with -i, use the Claude account's selected managed login for credentials":                      "-i と併用し、Claude アカウントで選択中の管理対象のログインを使う",
	"require verifiable Claude login and workspace setup before launch":                             "Claude のログイン、初期設定、作業先の信頼を起動前に確認",
	"replace kae with the shared-config command":                                                    "kae のプロセスを共有設定で起動するコマンドに置き換える",
	"require the terminal-local Codex connection":                                                   "端末内の Codex 接続を必須にする",
	"with --resume, offer to reopen the conversation here under another account after a clean exit": "--resume での正常終了後、同じ端末で別のアカウントに切り替えて会話を再開するか確認する",
	"with --resume, send one prompt from standard input to an authorized account":                   "--resume とともに指定し、許可済みのアカウントに標準入力から一度だけ送信する",
	"pass a named environment variable only to the terminal-local Codex executor (repeatable)":      "指定した環境変数を端末内の Codex 実行プロセスだけに渡す（複数指定可）",
	"report existing Codex connections without starting one":                                        "起動せずに既存の Codex 接続を表示",
	"filter Codex connection status by terminal launch PID":                                         "起動時の PID で Codex 接続を絞り込む",
	"reopen a saved Claude or Codex conversation by UUID under the selected account":                "選択したアカウントで保存済みの Claude または Codex の会話を UUID で開く",
	"filter Codex connection status by thread UUID":                                                 "スレッド UUID で Codex 接続を絞り込む",
	"back up Claude's local overrides, restore shared links, and exit":                              "Claude のローカル設定を退避し、共有リンクを復元して終了",

	// kae mise init.
	"rendered integration (auth only; bind directories with kae pin)": "生成する連携（auth のみ、ディレクトリの固定は kae pin で）",
	"add a [hooks.enter] running kae use --auto --quiet":              "kae use --auto --quiet を実行する [hooks.enter] を追加",
	"write/update .mise.toml in the current directory":                "現在のディレクトリの .mise.toml を書き込みまたは更新",

	// kae account rm, kae profile rm.
	"remove even the active account, dropping it from state":    "有効なアカウントも含めて削除（状態からも除去）",
	"remove even the default profile, clearing default_profile": "既定のプロファイルも含めて削除（default_profile も解除）",

	// kae profile default.
	"clear default_profile": "default_profile の解除",

	// kae rollback.
	"backup id to restore (default: most recent restorable)": "復元するバックアップの ID（既定: 復元できる最新のもの）",

	// kae completion.
	"register the completion script interactively":                                                                  "補完スクリプトを対話的に登録",
	"print the completion alone, without the kae shell function (the shape of a completion file)":                   "kae のシェル関数を含めず、補完だけを表示（補完ファイルの形）",
	"rewrite already-registered completion files from this binary (no shell arg; never creates a new registration)": "登録済みの補完ファイルをこのバイナリで書き直し（シェルの引数なし、新規の登録はしない）",

	// kae __install, kae uninstall.
	"absolute direct executable destination": "実行ファイルを直接置く先の絶対パス",
	"release or local_build":                 "release または local_build",
	"required release version":               "必須のリリースバージョン",
	"stable placement: required staged SHA-256; replaces only an empty or receipt-owned destination": "配置する実行ファイルの SHA-256。配置先が空か、一致するインストール記録がある場合に更新",
	"additional project directory to inspect (repeatable)":                                           "追加で調べるプロジェクトのディレクトリ（複数指定可）",

	"apply a reviewed binding or one-tool re-bind using the review digest from its preview": "確認した値を使い、確認した内容でディレクトリを固定するか 1 つのツールを固定し直す",

	// kae approve claude (internal/cmd/approve.go) and its adapter writer.
	"also approve pairs whose accounts are in different organizations": "組織が異なるアカウントの組も許可する",

	// kae run --resume's check before a Claude resume (internal/cmd/run_resume_check.go).
	"with --resume, resume a Claude conversation that may stop at Claude's account choice": "--resume で、Claude のアカウント選択で止まる可能性がある会話も再開する",
}
