package l10n

// jaHelp renders `--help`, usage synopses and what a flag parse failure prints
// (internal/cmd/flagusage.go); the flag descriptions are jaFlags.
var jaHelp = map[string]string{
	"flag provided but not defined: %s":          "定義されていないフラグです: %s",
	"flag needs an argument: %s":                 "フラグに値が指定されていません: %s",
	"invalid value %q for flag %s: %s":           "フラグ %[2]s の値 %[1]q は無効です: %[3]s",
	"invalid boolean value %q for %s: %s":        "フラグ %[2]s の真偽値 %[1]q は無効です: %[3]s",
	"Examples:":                                  "例:",
	"Flags:":                                     "フラグ:",
	"Flags of kae %s, all subcommands together:": "フラグ（kae %s の全サブコマンド分）:",
	"Usage of %s:":                               "%s の使い方:",
	"usage: %s":                                  "使い方: %s",
	"usage: %s companion add <profile> <id> KEY=VALUE... (or one bare KEY for a token, value on stdin)": "使い方: %s companion add <profile> <id> KEY=VALUE...（トークンは KEY を 1 つだけ指定し、値は標準入力から渡します）",
	"usage: %s env set <tool> <account> KEY=VALUE... (or one bare KEY with the value on stdin)":         "使い方: %s env set <tool> <account> KEY=VALUE...（KEY を 1 つだけ指定し、値は標準入力から渡すこともできます）",
	"(default %s)": "（既定値: %s）",

	// kae help (printHelp in internal/cmd/cmd.go): one entry per section. The
	// synopsis column and the flag names are verbatim, and the descriptions start
	// at the column the English pads to.
	`kae - switch AI coding CLI subscription accounts (kagikae)

Two verbs by scope plus run: use = switch now (global), pin = bind this
directory (-s/--shared default, -i/--isolated), run = one process.
`: `kae - AI コーディング CLI のサブスクリプションアカウントの切替（kagikae）

範囲で分かれた 2 つの動詞と run があります。use は今すぐの切替（グローバル）、
pin はこのディレクトリの固定（既定は -s/--shared、-i/--isolated）、run は
1 つのプロセスだけへの適用です。
`,
	`Usage:
  kae [-f|--full]                      status report (same as kae status): this
                                       directory's pin, global profile, tools,
                                       profiles
  kae init                             create config and directories
  kae edit                             open the config in $VISUAL / $EDITOR
  kae doctor [tool] [--json]           environment / auth health checks (alias: kae d)
  kae add <tool> [<account>]           register an account (official login
                                       flow + snapshot; --no-login snapshots
                                       the current login instead; --restore
                                       puts the previous login back afterwards,
                                       so <account> is not made live)
  kae use [-s|-i] [-P <profile>]       bare: resolve the profile and apply it
                                       idempotently (the former kae apply)
  kae use --auto [-P <profile>]       automatic apply; retain global isolation
                                       (--quiet suppresses success output)
  kae use [-s|-i] <profile>            switch every tool now (alias: kae u)
  kae use <tool> <account>             switch one tool now
  kae pin [-s|-i|-t] [<profile>]       bind this directory (alias: kae p);
                                       -s shares settings/sessions with the real
                                       home (credential private), -i isolates,
                                       -t keeps one store for the directory's
                                       tree across account switches (claude only)
  kae pin <tool> <account>             re-bind one tool inside a bound dir
  kae pin-plugins status [--json]     audit Claude plugins in private pins
  kae pin-plugins set <off|ask|auto> [--expected N] [<plugin@marketplace>]
                                      choose a private-pin plugin policy
  kae pin-plugins apply              apply that policy in this directory
  kae pin --dry-run <tool> <account>   preview that re-bind without writing
  kae pin --json --expect-plan <digest> <tool> <account>
                                       apply one reviewed re-bind
  kae pin --dry-run [-s|-i] <profile>  preview a first binding of this dir
  kae pin --json --expect-plan <digest> [-s|-i] <profile>
                                       apply that reviewed first binding
  kae unpin [--purge] [--json]         delete this directory's kae-owned mise
                                       fragment (--purge: also its per-directory
                                       credentials); your mise.toml is untouched
  kae uninstall [--dry-run] [--yes]    remove owned integrations and a recorded direct binary
  kae relogin [<tool>]                 log in again: in a bound directory, into
                                       its store, capturing the result back into
                                       that account's snapshot; elsewhere, the
                                       tool's active global account
  kae relogin [<tool>] --dry-run [--json]
  kae relogin <tool> <account> --dry-run [--scope <scope>]
                                       preview the account's store and its use
  kae relogin claude <account> [--scope directory|global]
                                       log in again to the account's managed login
  kae relogin codex <account> [--scope shared-config] [--json]
                                      log in again to a managed shared-config store
  kae relogin codex <account> --browser-login prepare|apply|discard [--json]
                                      prepare or apply a browser approval separately
  kae relogin claude <account> --scope shared-config [--json]
                                      select a new Claude shared-config login
  kae relogin claude <account> --renew-managed (--yes|--dry-run) [--json]
                                      check eligibility for managed Keychain renewal
  kae relogin codex <account> --device-code [--json]
                                      approve an idle Codex shared-config login with a device code
  kae relogin <claude|codex> <account> --setup-browser [--dry-run] [--json]
  kae relogin <claude|codex> <account> --verify-browser [--json]
                                       verify the configured Chrome login on macOS
  kae relogin --due --dry-run [--json]
                                       list saved logins to review
  kae relogin --automatic status|enable|disable [claude] [--json]
  kae relogin --watch [--json]          refresh due managed Codex logins and watch
                                       saved Claude login deadlines
  kae run [-s|-i|--env] <t|all> <n> -- C
  kae run [-s|-i|--env] <profile> -- C
  kae run [--exec] [--no-prompt] --shared-config claude <account> [-- C]
  kae run [--exec] --shared-config codex <account> [-- C]
                                       run C with an account applied (alias: kae r);
                                       -s uses the real home and restores
                                       the previous login after; -i runs in the
                                       per-account isolated home (shared with use -i,
                                       no lock); --env injects env-profile vars only
                                       Claude account targets default to --shared-config,
                                       sharing settings and sessions via the selected login
  kae run [--dry-run] [--no-prompt] [--force] --resume <session-uuid> claude <account>
  kae run [--dry-run] [--terminal-local] --resume <thread-uuid> codex <account>
  kae run --switch-on-exit --resume <session-uuid> claude <account>
  kae run --switch-on-exit --terminal-local --resume <thread-uuid> codex <account>
                                       offer one account switch after a clean exit
  kae run --headless --resume <uuid> <claude|codex> <account>
                                       send one prompt from stdin to an authorized account
  kae run -i --managed-login claude <account> [-- C]
                                       isolated home with the selected managed login
  kae run --relink-shared-config [--dry-run] claude <account>
                                       back up local overrides and restore shared links
  kae env set|unset|list ...           env-mode profiles (API keys)
  kae companion add|rm|list|show ...   bind git/gh/cloud CLI auth to a profile
                                       (per-directory; takes effect via kae pin)
                                       show: the git/gh identity in effect
  kae mise init [-P profile] [--auto] [--write]
                                       render the auth-mode tasks + opt-in hook
                                       (bind directories with kae pin instead)
  kae accounts [-f] [--json]           registered accounts
  kae account rm|rename|set-identity ...
                                       manage a captured account: rm <tool>
                                       <account> [--force], rename <tool> <old>
                                       <new>, set-identity <tool> <account> <value>
  kae profile list|save|set|unset|rm|default ...
                                       list or define profiles: list, save
                                       <name> (from the active accounts), set
                                       <name> <tool> <account>, unset <name>
                                       <tool>, rm <name>, default [<name>|--clear]
  kae ls [<target>] [-f] [--json]      places and accounts: groups account, pin,
                                       each relevant tool, repo, kae; a target
                                       (account|pin|repo|kae|<tool>) shows one
  kae ls <tool> --places-only [--json]
                                       places without account or subscription readings
  kae ls account --cached-only [--json]
                                       account readings without provider requests or cache writes
  kae ls <target> --current|--at N     print one place's path; a tool target
                                       takes -s <tool>, -i <tool> <account>,
                                       --project|--below|--home and --root
  kae open [<target>] [--at N|--pick]  open a place in the file manager (the
                                       current place unless --at or --pick; same
                                       targets and selectors as kae ls, no
                                       account; several places open the picker)
  kae cd [<target>] [--at N|--pick]    move the shell to a place; needs the kae
                                       shell function that eval "$(kae
                                       completion zsh)" (or bash) defines
  kae app open codex [<account>] [--dry-run] [--json]
                                       open the ChatGPT app with another account
                                       beside the shared one (macOS); without an
                                       account, open the shared app or bring it
                                       to the front
  kae app list [--light] [--json]      list the shared one and those ChatGPT apps
  kae app rm codex <account> [--dry-run] [--yes] [--json]
                                       delete one with its settings; the shared
                                       conversations stay
  kae status [-f] [--json]             status report (alias: kae s);
                                       -f/--full on status, accounts and ls adds
                                       Identity and Driver, absolute reset times
                                       and reading ages
  kae preservation list [--json]       list preserved credential records
  kae preservation restore <id>        restore to the original credential store
  kae preservation rm <id>             delete a preserved record with confirmation
  kae backup list [--json]             list switch backups
  kae resume codex [<account>] [--json]
                                       choose one of the codex conversations of all
                                       accounts and go on with it under the current
                                       account or the one you name; --json lists them
  kae sessions codex [--source managed_server|herdr] [--json]  observe existing sessions from an explicit source
  kae sessions claude [--json]         list running and recorded real-home Claude sessions, offline
  kae quota watch [--include-local-usage] [--codex-live-file|--codex-shared-file ACCOUNT] [--json]
                                      collect quota and conditional forecasts every 10 minutes
  kae quota watch --local-only [--json]
  kae quota codex [--json]             read the signed-in Codex account quota once
  kae quota claude [--json]            read quota for the default Claude Code login once
  kae quota list --tool <claude|codex> --json
                                      list saved and local account quota
  kae quota list --account TOOL/ACCOUNT --json
                                      show saved quota for one account
  kae quota pick --tool <claude|codex> --json [--explain]
                                      recommend an account from available quota
  kae quota history [--json]           show seven days of quota samples
  kae quota clear [--dry-run] [--yes] [--json]
                                      preview deletion; stop watch and use --yes to delete
  kae statusline claude               read Claude statusline JSON, save quota windows and print them
  kae statusline claude --diagnose [--json]
                                      explain local Claude account attribution
  kae statusline claude --warning-only
                                      save quota windows and print only the warning
  kae approve claude [<from> <to>] [--cross-organization] [--dry-run] [--yes] [--json]
                                      let Claude conversations move between registered accounts
  kae rollback [--to <backup-id>]      restore a backup
  kae completion <bash|zsh|fish>       print a shell completion script and the
                                       kae shell function (--no-function: the
                                       completion alone, for a completion file)
  kae schema --json                    print the JSON Schema of the --json reports
  kae version | --version | -v
  kae help [<command> [<subcommand>]] | --help | -h
                                       this list, or one command's lines, examples
                                       and flags (same as kae <command> --help)
`: `使い方:
  kae [-f|--full]                      状態の報告（kae status と同じ）: このディレクトリの
                                       固定、グローバルなプロファイル、ツール、
                                       プロファイル
  kae init                             設定ファイルとディレクトリを作成
  kae edit                             設定ファイルを $VISUAL / $EDITOR で開く
  kae doctor [tool] [--json]           環境と認証の健全性の検査（別名: kae d）
  kae add <tool> [<account>]           アカウントを登録（公式のログインと
                                       スナップショット。--no-login は現在の
                                       ログインをそのままスナップショットに保存。
                                       --restore は登録の後に直前のログインへ戻す
                                       ので、<account> は有効にならない）
  kae use [-s|-i] [-P <profile>]       引数なし: プロファイルを解決して、何度
                                       実行しても同じ結果になるよう適用（以前の
                                       kae apply）
  kae use --auto [-P <profile>]       自動の適用。グローバルな独立環境は保持
                                       （--quiet は成功時の出力を抑止）
  kae use [-s|-i] <profile>            すべてのツールを今すぐ切り替え（別名: kae u）
  kae use <tool> <account>             1 つのツールを今すぐ切り替え
  kae pin [-s|-i|-t] [<profile>]       このディレクトリを固定（別名: kae p）。
                                       -s は設定とセッションを実ホームと共有
                                       （認証情報は専用）、-i は独立環境、-t は
                                       アカウントを切り替えてもこのディレクトリの
                                       ツリーに 1 つのストアを保持（claude のみ）
  kae pin <tool> <account>             固定したディレクトリの中で 1 つのツールを
                                       固定し直し
  kae pin-plugins status [--json]     固定ディレクトリの Claude プラグインを確認
  kae pin-plugins set <off|ask|auto> [--expected N] [<plugin@marketplace>]
                                      固定ディレクトリ用プラグインの方針を選ぶ
  kae pin-plugins apply              このディレクトリに方針を適用
  kae pin --dry-run <tool> <account>   固定し直した場合の変更予定を確認
  kae pin --json --expect-plan <digest> <tool> <account>
                                       確認した内容で 1 つのツールを固定し直し
  kae pin --dry-run [-s|-i] <profile>  このディレクトリを初めて固定する予定を確認
  kae pin --json --expect-plan <digest> [-s|-i] <profile>
                                       確認した内容でこのディレクトリを固定
  kae unpin [--purge] [--json]         このディレクトリの kae 専用の mise フラグメントを
                                       削除（--purge: ディレクトリごとの認証情報も
                                       削除）。mise.toml には触れない
  kae uninstall [--dry-run] [--yes]    kae が管理する連携と、記録された直接配置の
                                       バイナリを削除
  kae relogin [<tool>]                 再ログイン。固定したディレクトリでは
                                       そのストアにログインし、結果をそのアカウントの
                                       スナップショットに取り込み直し。それ以外では
                                       ツールのグローバルで有効なアカウント
  kae relogin [<tool>] --dry-run [--json]
  kae relogin <tool> <account> --dry-run [--scope <scope>]
                                       認証ストアの範囲と使用状況を確認
  kae relogin claude <account> [--scope directory|global]
                                       アカウントの管理ログインに再ログイン
  kae relogin codex <account> [--scope shared-config] [--json]
                                      管理対象の shared-config ストアに再ログイン
  kae relogin codex <account> --browser-login prepare|apply|discard [--json]
                                      ブラウザ承認の準備、適用、または破棄
  kae relogin claude <account> --scope shared-config [--json]
                                      共有起動用の Claude ログインを選択
  kae relogin claude <account> --renew-managed (--yes|--dry-run) [--json]
                                      管理対象のキーチェーン認証がリフレッシュの条件を満たすか確認
  kae relogin codex <account> --device-code [--json]
                                      使用中でない Codex の shared-config ストアにデバイスコードで再ログイン
  kae relogin <claude|codex> <account> --setup-browser [--dry-run] [--json]
  kae relogin <claude|codex> <account> --verify-browser [--json]
                                       macOS で設定済みの Chrome プロファイルのログイン先を確認
  kae relogin --due --dry-run [--json]
                                       保存済み認証を確認する候補を一覧表示
  kae relogin --automatic status|enable|disable [claude] [--json]
  kae relogin --watch [--json]
                                       期限が近い管理下の Codex ログインをリフレッシュし、
                                       保存した Claude ログインの期限を監視
  kae run [-s|-i|--env] <t|all> <n> -- C
  kae run [-s|-i|--env] <profile> -- C
  kae run [--exec] [--no-prompt] --shared-config claude <account> [-- C]
  kae run [--exec] --shared-config codex <account> [-- C]
                                       アカウントを適用して C を実行（別名: kae r）。
                                       -s は実ホームを使い、終了後に元の
                                       ログインを復元。-i はアカウントごとの独立した
                                       ホームで実行（use -i と共有、ロックなし）。
                                       --env は環境変数プロファイルの変数だけを注入
                                       Claude の単一アカウント指定では --shared-config が既定。
                                       設定とセッションを共有し、指定の認証で起動
  kae run [--dry-run] [--no-prompt] [--force] --resume <session-uuid> claude <account>
  kae run [--dry-run] [--terminal-local] --resume <thread-uuid> codex <account>
  kae run --switch-on-exit --resume <session-uuid> claude <account>
  kae run --switch-on-exit --terminal-local --resume <thread-uuid> codex <account>
                                       正常終了後、別のアカウントで再開するか一度だけ確認
  kae run --headless --resume <uuid> <claude|codex> <account>
                                       許可済みのアカウントへ標準入力から一度だけ送信
  kae run -i --managed-login claude <account> [-- C]
                                       独立ホームで、選択中の管理対象のログインを使って起動
  kae run --relink-shared-config [--dry-run] claude <account>
                                       ローカル設定を退避して共有リンクを復元
  kae env set|unset|list ...           環境変数プロファイル（API キー）
  kae companion add|rm|list|show ...   git/gh/クラウド CLI の認証をプロファイルに
                                       結び付け（ディレクトリごと。kae pin で有効）
                                       show: 効いている git/gh の値を表示
  kae mise init [-P profile] [--auto] [--write]
                                       auth モードのタスクと任意のフックを生成
                                       （ディレクトリの固定には kae pin を使用）
  kae accounts [-f] [--json]           登録済みのアカウント
  kae account rm|rename|set-identity ...
                                       登録済みアカウントの管理: rm <tool> <account>
                                       [--force]、rename <tool> <old> <new>、
                                       set-identity <tool> <account> <value>
  kae profile list|save|set|unset|rm|default ...
                                       プロファイルの一覧と定義: list、save
                                       <name>（有効なアカウントから）、set <name>
                                       <tool> <account>、unset <name> <tool>、
                                       rm <name>、default [<name>|--clear]
  kae ls [<target>] [-f] [--json]      場所とアカウント: account、pin、関係する
                                       各ツール、repo、kae のグループ。対象
                                       （account|pin|repo|kae|<tool>）を指定すると
                                       その 1 つだけを表示
  kae ls <tool> --places-only [--json]
                                       アカウントや利用枠の記録を調べずに場所だけを表示
  kae ls account --cached-only [--json]
                                       取得とキャッシュ書き込みなしでアカウントの記録を一覧
  kae ls <target> --current|--at N     1 つの場所のパスを表示。ツールの対象には
                                       -s <tool>、-i <tool> <account>、
                                       --project|--below|--home と --root を指定
  kae open [<target>] [--at N|--pick]  場所をファイルマネージャーで開く（--at と
                                       --pick がなければ現在の場所。対象と選択は
                                       kae ls と同じで、account はなし。場所が
                                       複数ならピッカーを表示）
  kae cd [<target>] [--at N|--pick]    シェルを場所へ移動。eval "$(kae
                                       completion zsh)"（または bash）が定義する
                                       kae のシェル関数が必要
  kae app open codex [<account>] [--dry-run] [--json]
                                       共通のアプリとは別に、指定したアカウントで
                                       ChatGPT アプリを開く（macOS）。アカウントを
                                       省略すると、共通のアプリを開くか前面に出す
  kae app list [--light] [--json]      共通と専用の ChatGPT アプリの一覧
  kae app rm codex <account> [--dry-run] [--yes] [--json]
                                       設定ごと削除（共有の会話は残る）
  kae status [-f] [--json]             状態の報告（別名: kae s）。status、
                                       accounts、ls の -f/--full は識別子と
                                       ドライバーの列、リセット日時、記録の経過を追加
  kae preservation list [--json]       保全記録の一覧
  kae preservation restore <id>        元の認証ストアへ復元
  kae preservation rm <id>             確認のうえ保全記録を削除
  kae backup list [--json]             切替のバックアップの一覧
  kae resume codex [<account>] [--json]
                                       全アカウントの Codex の会話から 1 つを選び、
                                       今のアカウントか指定したアカウントで再開。
                                       --json は一覧だけを出力
  kae sessions codex [--source managed_server|herdr] [--json]  指定した取得元の起動済みセッションを確認
  kae sessions claude [--json]         起動中と記録済みの実ホームの Claude セッションを接続せずに表示
  kae quota watch [--include-local-usage] [--codex-live-file|--codex-shared-file ACCOUNT] [--json]
                                      10分ごとに利用枠を取得し、このペースでの予測を表示
  kae quota watch --local-only [--json]
  kae quota codex [--json]             ログイン中の Codex の利用枠を1回取得
  kae quota claude [--json]            Claude Code の既定のログインの利用枠を1回取得
  kae quota list --tool <claude|codex> --json
                                      保存済みと端末内のアカウント別利用枠を表示
  kae quota list --account TOOL/ACCOUNT --json
                                      指定したアカウントの保存済み利用枠を表示
  kae quota pick --tool <claude|codex> --json [--explain]
                                      利用枠の残量をもとにアカウントを提案
  kae quota history [--json]           7日分の利用枠の記録を表示
  kae quota clear [--dry-run] [--yes] [--json]
                                      削除予定を確認。削除には取得を止めて --yes を指定
  kae statusline claude               Claude の statusline JSON から利用枠を保存して表示
  kae statusline claude --diagnose [--json]
                                      Claude の起動環境とアカウントの照合結果を表示
  kae statusline claude --warning-only
                                      利用枠を保存し、警告だけを表示
  kae approve claude [<from> <to>] [--cross-organization] [--dry-run] [--yes] [--json]
                                      登録済みアカウント間で Claude の会話を移せるよう許可
  kae rollback [--to <backup-id>]      バックアップを復元
  kae completion <bash|zsh|fish>       シェル補完のスクリプトと kae のシェル関数を
                                       表示（--no-function: 補完だけ。補完ファイル用）
  kae schema --json                    --json の報告の JSON Schema を表示
  kae version | --version | -v
  kae help [<command> [<subcommand>]] | --help | -h
                                       この一覧。コマンドを付けると、その書式、例、
                                       フラグ（kae <command> --help と同じ）
`,
	`Flags (structured commands):
  --json                shorthand for --format json
  --format text|json    output format
  --dry-run             preview without writing (add --no-login/use/rollback;
                        also uninstall, app, account, profile, preservation,
                        quota clear)
  --yes                 answer confirmations yes without asking
  --no-restart          warn instead of restarting codex's managed daemon (use/add/rollback)
  --force               switch even when open Claude conversations may stop (use);
                        remove an active account or default profile (account rm/profile rm)
  --no-color            disable color
  --config <path>       explicit config file path
`: `フラグ（構造化出力に対応するコマンド）:
  --json                --format json の短縮形
  --format text|json    出力形式
  --dry-run             書き込まずに確認（add --no-login/use/rollback。
                        uninstall、app、account、profile、preservation、
                        quota clear も）
  --yes                 確認を求めずに yes と回答
  --no-restart          codex の管理デーモンを再起動せずに警告（use/add/rollback）
  --force               開いている Claude の会話が止まりうる場合も切り替え（use）。
                        有効なアカウントや既定のプロファイルも削除（account rm/profile rm）
  --no-color            色の無効化
  --config <path>       明示する設定ファイルのパス
`,
	"Tools: %s": "対応ツール: %s",
}
