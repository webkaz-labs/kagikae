# kagikae

[English](README.md) | 日本語

`kae` は、AI コーディング CLI の保存済みアカウントを切り替えるツールです。
普段の設定や作業環境を共有したまま認証を切り替え、必要ならプロジェクトごとの
アカウント固定や、独立した作業環境も選べます。

Claude Code、Codex CLI、Antigravity、OpenCode、Cursor CLI、GitHub Copilot CLI の
アダプターがあります。使えるモードと OS はツールごとに異なります。
詳細は[対応範囲](#対応範囲)を確認してください。

保存した認証情報が使えるのは、サービス側が受け付ける間です。期限切れ・失効・
更新によって再ログインが必要になります。バックアップの復元は、認証の有効性を
取り戻す操作ではありません。

## インストール

macOS ではリポジトリのルートで `mise run install` を実行すると、CLI を導入し、ネイティブ版をメニューバーに起動します。
公開リリースから mise で導入できるのは現在 CLI です。
ソースから CLI だけ入れる場合は `mise run install --cli-only` を実行してください。
前提条件と再起動の方法は [メニューバーで使う手順](desktop/README.md#macos-menu-bar-quick-start)を参照してください。
管理画面の「設定」で概要と管理画面の背景を選び、メニューバーにアカウントの利用枠を表示できます。
概要、見通し、管理画面を開き直すと、古い情報や未取得の項目を再確認します。管理画面の現在のタブは Cmd+R で更新できます。
Claude と Codex の再ログインは、概要のアカウント行の鍵から始められます。
対象の認証先を確認して進み、プロファイル変更や復旧が必要な場合は「管理画面で詳細を開く」を選びます。

公開リリースから CLI だけを `~/.local/bin/kae` に配置する方法です。インストーラーは
リリースのチェックサムを検証してからコピーします。

```bash
curl -fsSL https://raw.githubusercontent.com/webkaz-labs/kagikae/main/scripts/install.sh | sh
```

バージョンと配置先を指定する場合は、`vX.Y.Z` を実在するリリースタグに置き換えます。

```bash
curl -fsSL https://raw.githubusercontent.com/webkaz-labs/kagikae/main/scripts/install.sh |
  sh -s -- --version vX.Y.Z --install-dir ~/.local/bin
```

[mise](https://mise.jdx.dev) では v0.21.0 から署名付き Packslip 配布を使えます。
検証済みの最小 mise バージョンは 2026.9.3 です。`X.Y.Z` は
[最新リリース](https://github.com/webkaz-labs/kagikae/releases/latest)の版に置き換えます。

```bash
mise use -g packslip:github.com/webkaz-labs/kagikae@X.Y.Z
kae version
kae init
```

mise が署名とアーカイブを検証します。`mise packslip pins` で受理済みの署名者を
確認でき、検証エラー時に信頼記録や公開後待機・lockfile の方針を緩める必要は
ありません。旧リリースには Packslip がないため、
`mise use -g github:webkaz-labs/kagikae@vX.Y.Z` を使います。
Packslip の選択対象は macOS の arm64 と GNU/Linux の amd64/arm64 です。v0.24.0 より前の
リリースは macOS の amd64 も選択対象です。musl 環境は
この選択対象に含めず、直接アーカイブを使う導入経路とは区別します。
任意の自動初期化、更新、バックエンド移行、削除は
[利用ガイド](docs/GUIDE.ja.md#mise-での導入更新移行) を参照してください。

Go からビルドする場合は次のとおりです。実行ファイル名は `kagikae` になるので、
以下の利用例に合わせるには `kae` のエイリアスなどを用意してください。

```bash
go install github.com/webkaz-labs/kagikae@latest
```

更新時は、利用したインストール方法で目的のバージョンを再指定します。
シェルが参照する実行ファイルも確認してください。

```bash
command -v kae
kae version
```

`~/.local/bin` を使う場合は、そのディレクトリを `PATH` に追加してください。
シェルインストーラーは登録済みの補完ファイルも更新します。mise 経由の更新や
ローカルビルドでは、kae 管理の補完ファイルに必要な場合だけ
`kae completion --refresh` を実行します。mise 2026.9.3 を有効化したシェルでは、
Packslip の補完ローダーが選択中の版に追従します。このローダーは補完だけを読み込み、
`kae cd` に必要な kae シェル関数は定義しません。`kae cd` を使う場合は rc に
`eval "$(kae completion zsh)"` も追加してください。競合する kae の更新フックや
静的登録は整理してください。手動で読む場合は bash/zsh で
`eval "$(mise completion bash --tool kae)"`（zsh は `bash` を `zsh` に変更）、
fish で `mise completion fish --tool kae | source` を使い、版変更後に再実行します。
動的候補も選択中の `kae` を使うよう、mise の環境を有効化してください。
隔離検証では Bash・Zsh の登録と版切り替えを実行しています。fish は補完資材の取得だけを
確認し、実シェルでの動作は検証しません。

macOS の arm64 と Linux の amd64/arm64 向けバイナリ、チェックサム、ビルド来歴の証明は
[GitHub Releases](https://github.com/webkaz-labs/kagikae/releases) にあります。
Intel Mac（darwin/amd64）は v0.24.0 から対象外です。これ以降のリリースには
darwin/amd64 のアーカイブが無く、シェルインストーラーも導入を拒否します。`go install` による
ソースからのビルドも Intel Mac では未検証です。それより前の
リリースで公開済みの darwin/amd64 アーカイブはそのまま残ります。
Windows 向けリリースは保留中です。ログインには対象ツールの公式 CLI が必要です。

## 最初の設定

`use` はグローバル切替、`pin` は現在のディレクトリへの固定、`run` は子プロセスの
実行です。既定は共有環境の `-s`、独立した環境を選ぶ場合は `-i` を付けます。
`pin` にはもう 1 つ、アカウントを替えても同じ環境を保つツリーモードの `-t` があります。

```bash
kae init
kae doctor

# 公式のログイン手順を通して、それぞれのアカウントを保存
kae add claude main
kae add claude side

# 登録済みアカウントをプロファイルにまとめる
kae profile set main claude main
kae profile set side claude side
kae profile default main

kae use main
kae use claude side
kae ls
kae status
```

`kae`、`kae ls`、`kae accounts` は、認証の表とは別の「利用枠:」にアカウントごとの行を出します。
`5h` と `7d` の列で、使用率とリセットまでの時間を比較できます（例 `16% (2h13m)`）。
記録が無いときは「記録なし」で、余裕があるという意味ではありません。
`kae`、`kae ls`、`kae accounts` の表は、既定ではドライバー（`Driver`）列と識別子（`Identity`）列（ログインしたメールアドレスなど）を省きます。
`--full`（`-f`）を付けると表示し、`--json` には常に含まれます。
ツールが手元に書いた記録を優先し、それが無いときは前回の記録を使います。
前回の記録が古いとき、またはどれかの枠がリセットされたときは、トークンが有効なら通信で取り直します（取り直しの条件は [docs/CLI.md](docs/CLI.md) § Subscription windows in listings）。
前回の記録として扱う枠には、`--full` なしでも「記録の経過」列に経過時間が出ます（例 `22h13m 前`）。前回の記録になるのは、多くの取得元で、リセットが先にある枠は記録から 1 時間後、それ以外の枠は 10 分後です（規則は [docs/CLI.md](docs/CLI.md) § Quota freshness deadlines）。異なる時点の記録を使う枠には `5h`、`7d` を添えます。`--full` では新しい記録にも出ます。
`--full` は各枠に、実行環境のタイムゾーンで年月日・曜日・時刻・UTC オフセットも出します（例 `2026-09-29 火 21:13 +09:00`）。日時が不明なら `-` です。

すでにログインしている状態を保存する場合は、本人の意図したアカウントであることを
確認してから `--no-login` を使います。macOS では、識別できる Claude と Codex の
アカウントにブラウザーの紐づけがなければ、Chrome を開かずに専用プロファイルも準備します。
別のツールは個別に登録します。

```bash
kae add --no-login codex main
kae profile set main codex main
```

`kae use --dry-run` で変更予定を確認できます。`kae rollback` は復元可能な
グローバルバックアップから戻す操作です。
`kae approve claude` は、同じ組織の登録済みアカウント間の許可を、Claude Code が記録するのと同じ形で書き込みます（`--dry-run` で確認、組織をまたぐ組は `--cross-organization`）。`kae approve claude <from> <to>` と 2 つのアカウントを指定すると、`<from>` から `<to>` への 1 組だけを書き込みます。組織をまたぐ組なら、このときも `--cross-organization` が要ります。同じ組織の組では、開いている会話が全体切り替えの後も選択画面で止まらずに続くことを確かめました。組織をまたぐ組は、まだ確かめていません。
端末での `kae use claude <account>` は、足りない組の許可を書き込むかを確認します。開いている会話が選択画面で止まりうるときは、`kae use` は何も切り替えずに件数と許可のコマンドを示します。`--force` を付けるとそのまま切り替えます。`kae ls` は、止まる可能性がある会話の件数をアカウントごとに出します。
Claude と Codex では `kae relogin <tool> <account> --dry-run` で認証ストアの範囲と使用状況を確認できます。
候補が複数ある場合は `--scope` で指定します。引数なしの `kae relogin` では、対象が複数あるときに端末で選べます。
Codex の共有実行環境では、`kae relogin` または `kae relogin codex` が管理ストアを確認し、
起動時のアカウントを選択します。
macOS では、`kae relogin claude <account>` を実行すると（固定したディレクトリの中でも同じです）、ブラウザー承認を行い、
そのアカウントの管理ログインを選択します。通常の端末を含め、そのアカウントを使うすべての Claude がこのログインを使います。kae が案内する Claude の再ログインはこの 1 つです。
kae の現在の Claude アカウントでは、Claude のユーザー設定がまだログインを指していなければ、通常の端末もそのログインへ移します。
`kae relogin claude <account> --scope directory` または `--scope global` で、
固定先またはグローバルのストアに再ログインできます。失効した認証の更新方法は
[復旧ガイド](docs/GUIDE.ja.md#認証の復旧)を参照してください。
[Native の再ログイン案内](desktop/README.md)でも、CLI の読み取り専用プレビューが
対象アカウントの更新に対応していれば、同じ操作を行えます。認証は CLI が選択し、以後の共有設定での起動に使われます。
macOS では `kae relogin <claude|codex> <account> --setup-browser` でアカウント専用の Chrome を開けます。
`kae relogin <claude|codex> <account> --verify-browser` で、[Claude](docs/CLI.md#claude-browser-login-verification) または [Codex](docs/CLI.md#codex-browser-login-verification) のブラウザーログインを確認できます。

macOS では端末とメニューバーで設定を共有し、対応する Claude と Codex の認証を
[自動更新](docs/CLI.md#automatic-login-maintenance)できます。初回はツールごとに利用するかを選びます。

codex の管理デーモンは、切替後も前の認証情報を使い続ける場合があります。`kae use`、
`kae add`、`kae rollback` は、アカウントが食い違うデーモンとアカウントを持たないデーモンを実行の後に自動で再起動し、
そのことを標準エラー出力に表示します。`--no-restart` を付けた場合と、mise の enter フック
（`kae use --auto`）では、`--yes` があっても警告だけになり、`--dry-run` では行う予定の再起動を
表示します。この 3 つはどれもデーモンに接続せず、デーモンがあってコマンドで codex のアカウントが
変わる場合に、その警告か予定を表示します。
`kae add --no-login` はログイン中の状態を変えないので、デーモンには何もしません。コマンドで codex のアカウントが変わった場合は、
`kae use` は、管理デーモンに接続していない起動中の codex の端末を数え、起動時のアカウントのまま残る件数を警告します。
ターンが終わってから終了し、同じディレクトリで `codex --no-daemon resume <session-id>` を実行すれば、
現在有効なアカウントに移ります。`kae run` で起動した端末は別に数え、
意図どおり起動時のアカウントのまま動きます。数えられないときと、`kae add`・`kae rollback` の後は、
既存の codex セッションが前のアカウントを使い続ける場合があることを警告します。ChatGPT アプリも前のアカウントを使い続ける場合があるため、コマンドで codex の
アカウントが変わり、アプリが起動している場合（macOS）は、アプリを終了して再起動するかを
端末で確認します。アプリで実行中のタスクが中断されるため、既定は「しない」です。`--yes` を
付けると確認せずに終了・再起動するので、すでに `--yes` を付けているスクリプトも起動中のアプリを
終了します。`--no-restart`、enter フック、`--dry-run` は、`--yes` があってもアプリをそのままにして
警告か予定の表示だけを出します。端末がない実行と `--json` の実行も、`--yes` がなければ同じです。
`kae app open` で開いた ChatGPT アプリの起動中も、終了も再起動もせず警告します。
`kae doctor` は、codex がデーモンのソケットを切替から見つからない場所に移した場合に
警告します。`kae doctor --yes` は、デーモンが現在の認証情報とは別のアカウントを使っているか
アカウントを持っていない場合と、使っているアカウントを読み取れない場合にも警告します。
doctor 自身はデーモンを再起動しません。詳細は[復旧ガイド](docs/GUIDE.ja.md#認証の復旧)にあります。

## プロジェクト・worktree ごとに固定

```bash
cd ~/code/side-project
kae pin side
mise trust
```

mise の有効化と設定への信頼が必要です。`pin` の直後から `trust` までの間は、
mise が未信頼の設定を拒否することがあります。その間の `kae status` はこのディレクトリの
固定を表示せず、`kae status --json` の `pinned` は `null` です。`kae status` が答えるのは
mise がシェルに反映した固定だからです。固定したディレクトリは `kae ls pin` で一覧できます。

`pin` はプロジェクト内の `.config/mise/conf.d/kagikae.toml` を管理します。
利用者の `mise.toml` は編集しません。このフラグメントはマシン固有なので、
Git リポジトリ内では共通の exclude ファイルを使って追跡対象から除外します。

あわせて `./.config/<tool>` から、そのツールのストア
（`~/.local/share/kagikae/isolation/<pin-id>/` 以下）への symlink を張ります。
ストアの場所はディレクトリのパスのハッシュで決まるため、リンクがないと、ここから
ストアを名指すのはフラグメントの `[env]` 行だけになります。リンクも同じ仕組みで
除外します。実体のコピーではありませんが、symlink を辿ってコピーするプログラムは
ストアそのものを読みます。同期フォルダ配下に固定する前に
[docs/SECURITY.md](docs/SECURITY.md) § Store links in a bound directory を
参照してください。

```bash
kae pin -i side          # 設定やセッションも独立させる
kae pin -t side          # ツリーモード（Claude のみ）: このディレクトリ以下で 1 つの
                         # 環境を保ち、アカウントを替えても会話や設定を残す
kae pin --dry-run side   # まだ固定していないディレクトリを固定する予定を確認
kae pin --dry-run claude main  # このディレクトリの Claude だけ変更する予定を確認
kae pin claude main      # このディレクトリの Claude だけ変更
kae pin side --no-link   # このディレクトリにストアへのリンクを置かない
kae ls --pins            # ディレクトリをまたいで固定状態を一覧（kae ls pin と同じ）
kae unpin               # 現在のディレクトリの固定を解除
```

`kae ls` は、アカウントとプロファイルに続けて「場所」（ツールが設定を読むディレクトリ、
固定したディレクトリ、リポジトリのルート、kae 自身のディレクトリ）を番号付きで一覧します。
`kae ls claude` のように対象を 1 つ指定でき、パスは次のように取り出せます。

```bash
kae ls claude --places-only --json              # 場所のみ。アカウントや利用量は取得しない
cd "$(kae ls claude --current)"                  # ここで claude が使うユーザーレベル
cd "$(kae ls codex --current --project --root)"  # .codex/ を持つ最も近いプロジェクト
kae ls claude --at 2                             # kae ls claude の 2 番目の場所
kae cd claude                                    # 同じ移動を kae シェル関数で
kae open repo                                    # リポジトリのルートをファイルマネージャーで開く
kae cd                                           # 対象なし: すべての場所からピッカーで選ぶ
kae cd claude --pick                             # 現在の場所があっても claude の場所から選ぶ
```

ユーザーレベルはシェルの環境ではなく、そのツールを固定している最も近い固定ディレクトリに
記録された固定から決まります。claude の一覧にはユーザーレベルの直後にもう 1 行あり、
このディレクトリのセッション記録を置く `projects/` 以下のディレクトリです（claude が
まだ書き込んでいなければ `(missing)`）。ユーザーレベルに従って動きます。
`.claude/` と `.codex/` の探索規則は
[docs/CLI.md](docs/CLI.md) § kae ls Semantics にあります。`kae cd` と `kae open` は
同じ対象と選択子を取り、既定は現在の場所です。対象がない場合や複数の場所に一致した
場合、または `--pick` を付けた場合は、端末上に絞り込めるピッカーを開きます（文字入力で
絞り込み、Enter で決定、Esc で絞り込みの解除かキャンセル。キャンセルは終了コード `130`）。
端末がない場合（標準入力を `/dev/null` にした場合など）は、候補を一覧して使い方エラー
になります（[docs/CLI.md](docs/CLI.md) § kae open and kae cd Semantics）。`kae cd` には、`eval "$(kae completion zsh)"` などで補完スクリプトを
読み込むと定義される kae シェル関数が必要です。関数がないと、代わりに実行する
`cd "$(kae ls … --current)"` を表示します。

worktree も別のディレクトリとして扱います。

```bash
git worktree add ../main-app-review -b review
cd ../main-app-review
kae pin side
```

同一アカウントの Claude の固定先は、そのアカウントの認証ストアを共有します。
これは上流プロセスの同時更新やログイン継続を保証するものではありません。
仕組みは [ADAPTERS.md](docs/ADAPTERS.md) を参照してください。

## プロセス単位の実行と自動切替

```bash
kae run claude main
kae run -i claude side
kae run --shared-config claude side
kae run codex main -- codex exec "go test ./..."

# プロファイルの全ツールをまとめて適用する（`kae use` と同じく、名前 1 つはプロファイル）
kae run main -- mise run test

# 値は標準入力から渡す
kae env set claude ci ANTHROPIC_API_KEY
kae run --env claude ci -- claude -p "review this"
```

macOS では、`kae app open codex side` で、共通の ChatGPT アプリとは別に `side` のアプリを開けます。会話履歴と
設定はアプリごとに分かれます。使い方は[利用ガイド](docs/GUIDE.ja.md#別アカウントの-chatgpt-アプリを開く)にあります。

共有モードの `run` は子プロセスの実行中、そのツールの共有ストアをロックします。
同じツールを別アカウントで同時利用する場合は、対応している `run -i` や
ディレクトリ固定を選びます。
Claude の `kae run claude <account>` と `kae run -i` は、使うホームの準備ができていれば同じアカウントでも並行起動できます。
macOS での並行起動には既定のキーチェーンドライバーを使います。
Claude の設定や保存済みセッションを共有し、起動した Claude だけの認証を
切り替えるには `kae run claude side` を使います。子は実際のホームのまま、その実行の
Claude（そこから名前で起動した `claude` も含みます）だけを管理ログインとその専用の
設定ディレクトリで動かす場合は `kae run -s claude side` と明示します。
Claude の終了後に `kae run --relink-shared-config claude side` を実行すると、
ローカルの変更を退避して共有リンクに戻せます。
`--dry-run` を付けると、退避対象を先に確認できます。

自動化には `kae run --exec --no-prompt --json claude side` を使えます。
ログインと作業先を起動前に確認し、同じ PID で Claude に置き換わります。
ファイル型の ChatGPT ログインを保存したアカウントでは、`kae run codex side` が
そのアカウント専用の認証を使い、保存済みセッションを共有します。対応する対話起動で、
端末間の起動環境と接続方式が一致すると、同じアカウントで並行して作業できます。
`codex exec` など、それ以外の起動も、アカウントが使用中なら一時的なログインの写しで動くので、
同時に使えます（[詳細](docs/GUIDE.ja.md)）。
`kae run --connection-status codex side` で実行中の接続を確認できます。
`kae run --resume <uuid> claude side` または `kae run --resume <uuid> codex side`
で保存済みの会話を別のアカウントで再開できます。
Claude の再開がアカウント選択で止まる可能性があるときは、起動の前に止まり、`kae approve claude` のコマンドを示します。`--force` を付けるとそのまま再開します。
詳しくは [別アカウントでの再開](docs/CLI.md#resume-a-conversation-under-another-account) を参照してください。

自動切替には既定プロファイルか明示的な `-P` 指定が必要です。

```bash
kae profile default main
kae use --auto --quiet
```

`--auto` は手動で選択したグローバル独立環境を維持します。
プロファイル内のツールを共有環境に戻すには `kae use -s -P main` を使います。
フックの設定方法は[利用ガイド](docs/GUIDE.ja.md#mise-と補完の設定)にまとめています。

## 周辺ツールとシェル補完

プロファイルには、git の署名設定、gh・Cloudflare のトークン、kubectl の
設定パスも必要なものだけ登録できます。ディレクトリへの `pin` を通じて適用します。

```bash
kae companion add main git email=you@example.com name="Your Name"
kae companion add main gh GH_TOKEN
kae pin main
```

固定したディレクトリごとに実際に効く git の名前・メールと gh のアカウント、その設定元
（kae の周辺ツール・kae 以外・未設定）は `kae companion show` で確かめられます。設定は書き換えず、
kae 自身はネットワークを使いませんが、判定のために各ディレクトリの mise の設定を評価するので、ほかの
mise の設定のテンプレート（`exec()` など）が実行されることがあります。
各ツールの適用範囲は [ADAPTERS-COMPANION.md](docs/ADAPTERS-COMPANION.md) が正本です。
補完は bash・zsh・fish に対応しています。

```bash
kae completion zsh --install
```

対話的に登録先を選びます。設定ファイルに直接読み込みを書く場合は、zsh なら
`eval "$(kae completion zsh)"` を利用できます。この読み込み（と mise フック）は
`kae cd` を動かす kae シェル関数も定義しますが、補完ファイルには含まれません。
補完ファイルを手で書く場合は `kae completion zsh --no-function > ~/.zfunc/_kae` の
ように `--no-function` を付けます。登録済みファイルの更新は `kae completion --refresh` です。

普段は公式の `claude` と `codex` をそのまま起動します。`claude` は `kae use` で選んだアカウントに従います。
`codex` も、Codex の設定 `daemon_auto_start` が有効なら従います。管理デーモンを通らない codex のセッション
（`--no-daemon`、または自動起動が無効）は、起動時のアカウントのまま動きます。
[普段の claude と codex の起動](docs/GUIDE.ja.md#普段の-claude-と-codex-の起動)

## 既存Codexセッションの参照

`kae sessions codex --json`で、実ホームの既存管理サーバー1つの読み込み済みスレッドを
手動で参照できます。新規起動・再開はせず、実際のログイン先は不明と表示します。
初期接続によりCodex側の通信や保存済み認証の再読込・更新が起きる場合があります。
結果はID・状態・作業ディレクトリ・観測時刻へ絞り、セッションの履歴は保存しません。
ほかの端末やデスクトップ内のサーバーは対象外です。制限と取得不能時の扱いは
[CLIの契約](docs/CLI.md#kae-sessions-semantics)を参照してください。

Claude と Codex の共有切替の後、`kae use` は `session_adoption` を返します。開いているセッションを観測できるときは `pending`、確認に失敗したときは `unknown`、観測できないときは `unverified` です。
その後 `kae sessions claude --json` と `kae sessions codex --json` で、会話ごとに後の要求が新しいログインを使ったか（`pending`・`adopted`・`not_adopted`・`unknown`）を確認できます。
Claude は任意設定の `kae statusline claude` が必要で、利用枠の窓のリセット時刻だけを比べます。Codex はターンの時刻と状態だけを読み、内容は読みません。
statusline の連携が無くても、Claude の切替が `unverified` のときは起動していたセッションの件数を表示し、`kae sessions claude` は Claude のセッション登録から起動中のセッションを一覧します。新しいログインを使っているかは判定しません。
詳しくは[切替後の採用の確認](docs/CLI.md#session-adoption-after-a-switch)を参照してください。

Herdr 内の Codex からは `kae sessions codex --source herdr --json` で、継承した呼び出し元ペインだけを参照できます。
ペイン・ソケットの情報と想定する現在の Codex セッション ID が必要で、情報がなければ問い合わせず取得不能にします。
Herdr の状態は Codex server の活動や認証とは区別し、既定の取得元から自動で代替しません。
詳しくは[呼び出し元ペインの契約](docs/CLI.md#herdr-current-pane-source)を参照してください。

## 利用枠の取得と予測

通常の一覧は、更新が必要な Codex の利用枠を照合済みの App Server や認証から取得できます。
保存済みの値だけを表示するには `kae ls account --cached-only` を使います。

`kae quota codex` は、ログイン中の Codex の利用枠を1回取得します。必要に応じて
Codex が自身の認証を更新します。この結果は予測用の履歴には入りません。
`--shared-config` の専用認証ストアでは、そのアカウントの App Server が稼働中で、
接続先を確認できる場合に利用枠を取得できます。
`kae quota claude` では、Claude Code の標準ログインの利用枠を1回取得できます。
認証は Claude Code が扱い、取得した利用枠は登録済みアカウントや予測履歴に紐づけません。
対応する Claude Code のバージョンは[利用枠の仕様](docs/CLI.md#kae-quota-semantics)で確認できます。

`kae quota list --tool claude --json` は登録済みアカウントの保存済みと端末内の利用枠を表示し、
`kae quota pick --tool claude --json` は新しい記録からアカウントを提案します。
`--explain` を追加すると、アカウントごとの選定理由を確認できます。
どちらも `--tool codex` に対応し、端末内の記録だけを使います。
`kae quota list --account codex/main --json` または `--account claude/main --json` では、
指定したアカウントの保存済み利用枠だけを表示します。認証情報や履歴は含みません。
詳しくは[利用枠の仕様](docs/CLI.md#kae-quota-semantics)を参照してください。

```bash
kae quota watch
# Ctrl-C で停止し、watch の終了を待ってから次を実行します。
kae quota history --json
kae quota clear --dry-run
kae quota clear --yes
```

watch は最初に取得を試み、その後は10分ごとに Claude/Codex の利用枠を確認します。
既定では、保存済みの有効なトークンを使います。共有のキャッシュや失敗後の待機時間を守り、
トークンの更新やアカウント切替はしません。`--json` は1行ごとのスナップショットを
流す NDJSON です。通常の一覧は引き続きローカル記録を優先します。
Codex のファイル取得試行を明示的に有効にすると、保存済みトークンの期限切れ時に、
選択中の管理対象の独立ホームから、同じアカウントの現在の認証を使える場合があります。
条件は[利用枠取得の仕様](docs/CLI.md#kae-quota-semantics)を参照してください。

Claude Code の statusline が渡す JSON を利用枠のローカル記録として使うには、対象の
Claude 設定ファイルで `statusLine.command` を `kae statusline claude` に設定します。
この設定は任意で、kae が設定や hook を編集することはありません。独自の statusline
をすでに使っている場合は、既存表示を保つよう自分で組み合わせてください。kae の警告だけを
表示したいときは、同じ入力で `kae statusline claude --warning-only` を実行します（記録は通常と同じで、
警告がなければ何も出力しません）。入力の
セッション情報はアカウントの特定に使わず、transcript の場所も保存しません。実ホームの共有セッションでは、
切替後の採用確認のためにセッション ID と窓のリセット時刻だけを記録します。
起動時のアカウントとローカルのログイン情報が一致すると、利用枠をアカウント別に記録します。
`kae statusline claude --diagnose` を同じ起動環境で実行すると、利用枠を記録せずに
アカウントの照合結果や確認できなかった理由を表示します。
通常起動した Claude の確認は、Claude が呼び出す statusline スクリプトの中で実行します。
`KAE_CLAUDE_SHARED_QUOTA=1` を設定すると、共有ホームに残っている利用枠の記録を別に表示できます。
設定例と共有ホームでの帰属ルールは[CLI仕様](docs/CLI.md#claude-statusline-input)を参照してください。

「このペースで上限まで約…」は、同じ取得範囲とリセット期間で、
20分以上にわたり3点以上集まった応答から出す条件付きの目安です。キャッシュの
再表示は点を増やしません。認証情報・取得範囲・リセットの変化などで
数値を出せないことがあります。使用ペースがばらつくときは概算を表示します。応答の成功はサービス内部の新しい計測を証明せず、
次の急増を予測するものでもありません。
使用率の横に、その枠の予測や予測を出せない理由を表示します。上限に達し、次のリセットが分かる枠には、残り時間と現地の年月日・曜日・時刻・UTC オフセットを表示します。リセット表示は `--local-only` も同様です。
既定モードでは、再起動後に新しい応答が届くと、同じアカウントのスナップショットとリセット期間で
連続した直近の履歴を使って予測を再開できます。

履歴には、ツール・アカウント・期間の名前と、使用率・クライアントでの応答時刻・
リセット情報を7日分保存します。認証情報は含めず、専用の権限で保護します。
watch を停止している間は、ファイルを保持し、期限切れの整理も止まります。
削除する前に watch を停止し、終了を待ってください。
取得中の削除は失敗します。`clear --dry-run` は `--yes` を必要とせず、ロックの取得や
保存データの変更をせずに削除予定を確認します。取得中でも確認できます。
保持・停止・削除の制約と詳細な状態は
[CLI仕様](docs/CLI.md#kae-quota-semantics)と[履歴の仕様](docs/DATA-MODEL.md#quota-history)、
nativeへの接続は[残作業](docs/ROADMAP.md#native-management-sequence)を参照してください。

## 対応範囲

ツールごとの切替対象・保持対象は [ADAPTERS.md](docs/ADAPTERS.md)、対応する
モードの区分は [PRODUCT.md](docs/PRODUCT.md#tool-tiers) が正本です。

- 共有切替では、認証に必要な許可対象だけを変更します。Claude の切替は保存済みのログインを写さず、`~/.claude/settings.json` の `env` に、そのアカウントの管理ログイン（`kae relogin claude <account>` で登録）を指す値を 1 つ書きます。
- ディレクトリ固定と `-i` は、対応するツールで利用できます。
- Codex のディレクトリ別 keyring 固定は、実機での能力確認が済むまで無効です。
- Cursor の Linux アダプターは未対応です。Linux バイナリがあっても、すべての
  アダプターが利用できるわけではありません。

## 困ったとき・安全な利用

```bash
kae doctor --json
kae status --json
kae version
```

まずフィルターなしの `doctor` で、固定状態も含めて確認します。
`kae` や `kae ls` の「保存済み認証が古い」は、`kae` が保存した認証の状態です。
`kae status` で現在のログインの失効を確認できた場合は「今すぐ再ログイン（現在のログイン）」と表示します。
終了コードと標準エラー出力も残してください。
ロケールが日本語なら `kae` の表示は日本語になります。英語の表示が必要なときは
`KAE_LANG=en kae doctor` のように `KAE_LANG=en` を付けてください（`--json` の出力は常に英語です）。
共有前にはアカウント名、メール、ID、絶対パスなどの個人情報を取り除き、
認証情報そのものは添付しないでください。

バックアップ一覧と保全記録一覧は、不正な設定ファイルがあってもメタデータを
確認できます。一覧が不完全なら、読めた行と問題を報告して非ゼロで終了します。
読めない行を削除して済ませず、[診断と一覧の問題](docs/GUIDE.ja.md#診断と一覧の問題)
に従って確認してください。

削除・復元前には対象と保存先を確認します。`--yes` や `--force` は、あらゆる
拒否条件を解除する指定ではありません。詳細は[利用ガイド](docs/GUIDE.ja.md)と
[セキュリティ仕様](docs/SECURITY.md)を参照してください。

## アンインストール

`kae uninstall --dry-run` で対象を確認します。追加のプロジェクトは
`--dir ~/code/side-project` で指定できます。対話的に確認して実行するか、
確認済みの内容を `kae uninstall --yes` で適用してください。
認識できる生成設定を解除した後、導入記録が一致する直接インストール版だけを
最後に削除します。公式 installer と `mise run install` は v0.21.0 から記録を残します。
mise 管理版・導入記録のない実行ファイルには手動手順を案内し、カスタム設定や
実行ファイルの削除が残れば未完了として報告します。設定、認証、スナップショット、
バックアップ、作業ストア、削除履歴は保持します。独自のシェル設定も確認し、
解除後は新しいシェルを開いてください。復旧と対象範囲は
[CLI 仕様](docs/CLI.md#kae-uninstall-semantics)を参照してください。

## ドキュメントと開発

| 文書 | 内容 |
|---|---|
| [製品概要](docs/PRODUCT.ja.md) | 目的、使い分け、対応範囲、[アカウント運用の完成時仕様と図解](docs/PRODUCT.ja.md#claude-と-codex-の完成時の仕様) |
| [利用ガイド](docs/GUIDE.ja.md) | 日常操作、設定、診断、復旧、安全性 |
| [英語 README](README.md) | コマンド一覧と詳しい導入説明 |
| [CLI 仕様](docs/CLI.md) | コマンドの詳細、終了コード、JSON 契約 |
| [開発ガイド](AGENTS.md) | 設計・検証・計画・リリース文書への案内 |

日本語文書は利用者向けです。内部設計、詳細 JSON 仕様、実機検証記録は英語の
正本を参照します。JSON のトークンは英語のままです。CLI の表示言語はロケールに従います（[利用ガイド](docs/GUIDE.ja.md)）。

開発時の全体検証は `mise run check`、説明文のみの検証は `mise run docs-check`。
変更内容による追加検証は [AGENTS.md](AGENTS.md#validation) に従ってください。

ライセンスは [MIT](LICENSE) です。
