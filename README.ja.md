# kagikae

[English](README.md) | 日本語

`kae` は、AI コーディング CLI の保存済みアカウントを、作業環境を保ったまま切り替えるツールです。
たとえば Claude Code と Codex に `main` と `side` のアカウントを持ち、1 つのコマンドで
切り替えたり、プロジェクトのディレクトリごとにアカウントを固定したりできます。
スキル、フック、メモリ、MCP の設定、セッションはそのまま残ります。

Claude Code、Codex CLI、Antigravity、OpenCode、GitHub Copilot CLI の
アダプターがあります。Cursor CLI と Grok Build は当面、対象外です。
使えるモードと OS はツールごとに異なります。詳細は[対応範囲](#対応範囲)を確認してください。

## kae を使う理由

- **設定を失わずに切り替える。** 既定では、許可対象の認証要素だけを変え、
  ツールのホームのそれ以外は共有したままにします。
- **プロジェクトごとのアカウント。** ディレクトリや git の worktree をアカウントに固定したり、
  1 つのプロセスだけ別のアカウントで動かしたりできるので、複数のアカウントを同時に使えます。
- **アカウントを 1 か所で確認。** 各アカウントのログイン状態と利用枠の確認、再ログイン、
  切替の取り消しを、端末からも macOS のメニューバーのアプリからも行えます。

## 基本の考え方

| 用語 | 意味 |
|---|---|
| アカウント | 1 つのツールの保存済みのログイン。名前は自分で付けます（`claude main`、`codex side`）。`kae add` で登録します。 |
| プロファイル | ツールごとに 1 つずつのアカウントの組で、まとめて切り替えます（`main` = `claude main` + `codex main`）。 |
| `use` / `pin` / `run` | 3 つの範囲です。`use` はグローバル切替、`pin` は現在のディレクトリへの固定（[mise](https://mise.jdx.dev) を通じて適用）、`run` は 1 つのプロセスだけをアカウントで起動します。 |
| 共有 / 独立環境 / ツリーモード | `-s`（既定）は設定やセッションを実ホームと共有し、ログインだけを切り替えます。`-i` は専用のホームを使います。`-t`（`pin`、Claude のみ）は、アカウントを替えてもディレクトリ以下で 1 つの専用ホームを保ちます。 |
| 管理ログイン | macOS の Claude で、kae がアカウントごとに保つログインです。切替はログインを写さず、Claude をこのログインに向けます（macOS 以外では保存済みのログインを写します）。`kae relogin claude <account>` で登録・更新します。 |

用語の一覧は [docs/CONTEXT.md](docs/CONTEXT.md)（英語）にあります。

## インストール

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

メニューバーアプリ（macOS・Apple Silicon。`checksums.txt` に `kagikae-X.Y.Z.zip` を載せたリリース）は
アドホック署名で、Developer ID も公証もありません。次の 2 つの方法は、macOS がブロックする
隔離属性を付けずに導入します。上の `install.sh` に `--with-app` を付けるか（アプリは `~/Applications`）、
mise なら `mise x packslip:github.com/webkaz-labs/kagikae/desktop@X.Y.Z -- kagikae-desktop-install`
を実行すると、アプリと `kae` をまとめて導入します。ブラウザーで ZIP をダウンロードした場合は、
`xattr -dr com.apple.quarantine ~/Applications/kagikae.app` を実行するか、システム設定の
プライバシーとセキュリティで「このまま開く」を選びます。MDM で Gatekeeper を App Store アプリに
限っている Mac では、どちらも使えません。Intel Mac は対象外です。更新したアプリは別のアプリとして
扱われることがあり、プライバシーの許可を改めて求められる場合があります。

[mise](https://mise.jdx.dev) では v0.21.0 から署名付き Packslip 配布を使えます。
検証済みの最小 mise バージョンは 2026.9.3 です。`X.Y.Z` は
[最新リリース](https://github.com/webkaz-labs/kagikae/releases/latest)の版に置き換えます。

```bash
mise use -g packslip:github.com/webkaz-labs/kagikae@X.Y.Z
kae version
kae init
```

Go からビルドする場合は `go install github.com/webkaz-labs/kagikae@latest` です
（実行ファイル名は `kagikae` になるので、`kae` のエイリアスなどを用意してください）。

CLI と[メニューバーのアプリ](#メニューバーのアプリmacos)は、macOS でソースから導入します（mise と macOS SDK が必要です）。
公開リリースで導入できるのは現在 CLI だけです。

```bash
git clone https://github.com/webkaz-labs/kagikae.git && cd kagikae && mise run install
```

CLI だけ入れる場合は、そこで `mise run install --cli-only` を実行してください。

ログインには対象ツールの公式 CLI が必要です。kae はそれらが作るログインを保存・復元します。
更新、署名者の確認、対応プラットフォーム、mise での自動初期化や移行は
[導入の詳細](docs/GUIDE.ja.md#導入の詳細)と[mise での導入・更新・移行](docs/GUIDE.ja.md#mise-での導入更新移行)を参照してください。

## はじめに

```bash
kae init                       # 設定を作る
kae doctor                     # 環境と現在の認証を確認

# アカウントを登録（公式のログイン手順と保存。--no-login ならいまのログインを保存）。
# アカウント名は省略でき、現在のログインの識別子から決めます
kae add claude main            # 1 つ目のアカウントを名前を付けて登録
kae add claude side            # 2 つ目のアカウントを登録
# macOS の Claude: 切替が使う管理ログインをアカウントごとに登録
kae relogin claude main
kae relogin claude side

# 登録済みアカウントをプロファイルにまとめる
kae profile set main claude main
kae profile set side claude side
kae profile default main       # プロファイルを指定しないコマンドが使う既定（pin、use、mise フック）

# いま切り替える（グローバル）
kae use main                   # プロファイル main の全ツール（別名: kae u）
kae use claude side            # 1 つのツールだけ

kae ls                         # アカウント、プロファイル、ここでツールが読む場所
kae                            # 有効なアカウント
kae rollback                   # 直前の切替を戻す
```

あとは普段どおり公式の `claude` と `codex` を起動します。`claude` は `kae use` で選んだアカウントに従います。
`codex` も、Codex の設定 `daemon_auto_start` が有効なら従います。管理デーモンを通らない codex のセッション
（`--no-daemon`、または自動起動が無効）は、起動時のアカウントのまま動きます
（[普段の claude と codex の起動](docs/GUIDE.ja.md#普段の-claude-と-codex-の起動)）。

別のツールは個別に登録し（例 `kae add --no-login codex main`）、
`kae profile set main codex main` でプロファイルに加えます。`--no-login` は、
いまのログインが登録するアカウントのものだと確認してから使います。

切替の後に様子がおかしいときは、次を確認します。

- Codex の管理デーモンと ChatGPT アプリは、前のアカウントを使い続けることがあります。
  `kae use` はそのデーモンを再起動し、アプリの再起動は確認してから行います
  （[CLI 仕様](docs/CLI.md#kae-use-semantics)）。
- `kae use --dry-run` で切替の予定を確認できます。`kae rollback` はグローバルの
  バックアップから戻します。`kae backup list` と `kae rollback --to <backup-id>` で
  別のバックアップを選べます（[CLI 仕様](docs/CLI.md#kae-rollback---json)）。
- ログインが期限切れになったら、`kae relogin <tool> <account> --dry-run` で
  対象のストアを確認します。macOS の Claude では `kae relogin claude <account>` がアカウントの
  管理ログインを更新します（[CLI 仕様](docs/CLI.md#kae-relogin-semantics)）。macOS では
  [認証の自動更新](docs/CLI.md#automatic-login-maintenance)を有効にできます。
- `kae rollback` と保全記録の復元は保存したデータを戻すだけで、ログインを更新しません。
  状態が分からないときは[認証の復旧](docs/GUIDE.ja.md#認証の復旧)に従います。

## ディレクトリに固定

```bash
cd ~/code/side-project
kae pin side                   # このディレクトリは side プロファイルを使う
                               # （共有: 設定とセッションは共有し、認証と
                               # 表示するアカウント名はこのディレクトリ専用）
mise trust                     # pin から trust までの間の mise のエラーは想定どおり
```

固定したディレクトリでは（[mise](https://mise.jdx.dev) を有効にしたシェルで）、
claude と codex が `side` のアカウントで動きます。`kae pin` は kae が管理する mise の
フラグメント（`.config/mise/conf.d/kagikae.toml`）と、ツールのストアへの
`./.config/<tool>` のリンクを置き、どちらも `git status` に出ないようにします。
利用者の `mise.toml` は編集しません。同期フォルダ配下に固定する前に
[docs/SECURITY.md](docs/SECURITY.md) § Store links in a bound directory を参照してください。

```bash
kae pin -i side                # 独立環境: 実ホームと何も共有しない
kae pin -t side                # ツリーモード（claude のみ）: このディレクトリ以下で 1 つの専用ホーム
kae pin --dry-run side         # 予定を確認
kae pin claude main            # このディレクトリの Claude だけ変更（セッションと設定は残す）
kae unpin                      # 固定を解除
kae use -i main                # グローバルの独立環境。`kae use -s main` で戻す
```

すべての使い方は [docs/CLI.md](docs/CLI.md) § kae pin and mise init Semantics にあります。

### worktree ごとのアカウント

固定はディレクトリに属し、`git worktree` も 1 つのディレクトリです。
そのため、1 つのリポジトリの worktree ごとに別のアカウントを使えます。

```bash
git worktree add ../main-app-review -b review
cd ../main-app-review && kae pin side   # この worktree だけ
kae ls --pins                           # 固定したディレクトリをどこからでも一覧
```

`kae status` はいまいるディレクトリについて答え、`kae ls --pins` は現在の固定を
すべて一覧します。同じアカウントの Claude の固定先は、そのアカウントの認証ストアを共有します
（[ADAPTERS.md](docs/ADAPTERS.md) § Per-account credential store）。

ここでツールが読むディレクトリは、一覧してパスを取り出し、移動し、開けます。

```bash
kae ls claude                          # アカウント、ユーザーレベル、セッション記録、プロジェクトレベル
cd "$(kae ls claude --current)"        # ここで claude が使う固定先のストア
kae cd claude                          # 同じ移動を kae シェル関数で
kae open repo                          # リポジトリのルートをファイルマネージャーで開く
kae cd                                 # 対象なし: すべての場所からピッカーで選ぶ
```

`kae cd` には、[シェル補完](#シェル補完)が定義する kae シェル関数が必要です。
詳しくは [docs/CLI.md](docs/CLI.md) § kae ls Semantics と § kae open and kae cd Semantics を参照してください。

## 1 つのプロセスを実行

```bash
# 普段の設定とセッションのまま、別のログインで Claude を開く
kae run claude side            # この Claude の起動だけを変える
kae run -i claude side         # 独立環境で `claude` を起動
kae run -s claude side         # 実ホームのまま、macOS ではこの実行の claude を side の管理ログインと専用の設定ディレクトリで動かす

# 選んだアカウント専用のログインでコマンドを実行
kae run codex main -- codex exec "go test ./..."

# プロファイルの全ツールをまとめて適用する（`kae use` と同じく、名前 1 つはプロファイル）
kae run main -- mise run test

# API キーのプロファイル。値は標準入力から渡し、子プロセスにだけ渡す
kae env set claude ci ANTHROPIC_API_KEY
kae run --env claude ci -- claude -p "review this"
```

別のアカウントで同時に作業するには、`kae run -i`、`kae run claude <account>`、
またはディレクトリごとの `kae pin` を使います。
`kae run --resume <uuid> claude side` で保存済みの会話を別のアカウントで再開できます。
詳しくは[実行の仕様](docs/CLI.md#kae-run-semantics)、
[1 つのアカウントで 2 つ目の Codex](docs/CLI.md#a-second-codex-on-one-account)、
[別アカウントでの再開](docs/CLI.md#resume-a-conversation-under-another-account)を参照してください。

自動フック（mise からの `kae use --auto --quiet`）には、`kae profile default main` か
`kae use --auto -P main --quiet` のようにプロファイルが必要です
（[mise と補完の設定](docs/GUIDE.ja.md#mise-と補完の設定)）。

## メニューバーのアプリ（macOS）

メニューバーのアプリは、同じ `kae` を画面で操作するものです。CLI と同じアカウントの保存先を使い、
同じソースからビルドして同梱した `kae` で読み取りと操作を行います。
概要、利用枠の見通し、管理画面を表示し、Claude と Codex の再ログインは概要のアカウント行の鍵から始められます。
管理画面の「設定」で概要と管理画面の背景を選び、メニューバーにロゴだけを出すか、アカウントの利用枠も出すかを選べます。
画面を開き直すと、古い情報や未取得の項目を再確認します。管理画面の現在のタブは Cmd+R で更新できます。

macOS のみで、ソースから導入します（[インストール](#インストール)）。Finder から開き直せます。前提条件と更新は
[メニューバーで使う手順](desktop/README.md#macos-menu-bar-quick-start)を参照してください。

## よく使うコマンド

| コマンド | 内容 |
|---|---|
| `kae` / `kae status`（`kae s`） | ツールごとの有効なアカウントと、記録があれば利用枠の窓を表示（`16% (2h13m)` は使用率とリセットまでの時間）。`-f`/`--full` で識別子、ドライバー、リセットの日時、記録の経過を追加（[一覧の規則](docs/CLI.md#subscription-windows-in-listings)）。 |
| `kae use <profile\|tool account>`（`kae u`） | グローバルに切り替える（`-i` で独立環境。自動フックは `--auto --quiet`）。 |
| `kae pin [<profile>]`（`kae p`） | 現在のディレクトリを固定する（`-i` 独立環境、`-t` ツリーモード）。 |
| `kae unpin [--purge]` | 固定を解除する。`--purge` はディレクトリ別のキーチェーンの認証情報も削除（[CLI 仕様](docs/CLI.md#kae-unpin---json)）。 |
| `kae run <tool> <account> [-- <cmd>]`（`kae r`） | 1 つのプロセスをアカウントで実行する（`-s`/`-i`/`--env`）。 |
| `kae add <tool> [<account>]` | アカウントを登録する（ログイン手順、または `--no-login`）。`--restore` は保存後に元のログインへ戻す。 |
| `kae relogin [<tool> [<account>]]` | 現在の起動、固定、グローバルのアカウントに再ログインする（[対象の選び方](docs/CLI.md#kae-relogin-semantics)）。 |
| `kae approve claude [<from> <to>]` | 登録済みの Claude アカウント間の許可を書き込み、同じ組織の開いている会話がグローバルの切替の後もアカウント選択で止まらずに続くようにする（[CLI 仕様](docs/CLI.md#kae-approve-semantics)）。 |
| `kae ls [<target>]` | アカウント、プロファイル、場所を一覧する。`--pins` は固定したディレクトリ、`--current` / `--at N` は 1 つのパスを出す。 |
| `kae open` / `kae cd [<target>]` | 場所をファイルマネージャーで開く、またはシェルをそこへ移す（`--pick` でピッカー）。 |
| `kae sessions claude\|codex [--json]` | 起動中のセッションと、切替を取り込んだかを一覧する（[CLI 仕様](docs/CLI.md#kae-sessions-semantics)）。 |
| `kae quota watch / history / clear --yes` | 利用枠の予測を集める、保持した統計を読む、削除する。 |
| `kae statusline claude` | Claude の statusline の利用枠の入力を使う（`--diagnose`、`--warning-only`）。 |
| `kae app open codex [<account>]` / `list` / `rm` | macOS: 別の保存済み codex アカウントで ChatGPT アプリを開く（[利用ガイド](docs/GUIDE.ja.md#別アカウントの-chatgpt-アプリを開く)）。 |
| `kae account rm\|rename` | 登録済みアカウントを削除・改名する。 |
| `kae profile list\|save\|set\|unset\|rm\|default` | TOML を編集せずにプロファイルを一覧・管理する。 |
| `kae env set\|...` | `run --env` 用の API キーの環境変数プロファイルを管理する。 |
| `kae preservation list / restore / rm` | 元のストアの認証情報の保全記録を管理する。 |
| `kae rollback` | 直前の切替をバックアップから戻す。 |
| `kae doctor`（`kae d`） | 環境、現在の認証、認証情報の状態を確認する。 |
| `kae completion <shell>` | シェル補完を出力する、または `--install` で登録する。 |
| `kae mise init` | プロジェクトの mise タスクと補完を生成する。 |
| `kae uninstall` | kae の連携と、記録があれば実行ファイルを削除する。 |
| `kae version`（`kae -v`） | CLI のバージョンを表示する。 |

結果を返すコマンドは `--json` に対応します。補完スクリプト、対話の手順、子プロセスの出力は
それぞれの仕様に従います。すべてのフラグ、JSON、終了コードは [docs/CLI.md](docs/CLI.md) にあります。
バージョンの報告は v0.x を `pre_stable` とし、出力が決まっていても v1 の API を固定する約束ではありません。

## その他の機能

- **周辺ツール。** git の作者情報、gh と Cloudflare のトークン、`KUBECONFIG` をプロファイルに
  登録し、認証情報を保存せずに `kae pin` で適用します。固定したディレクトリごとに効く値は
  `kae companion show` で確かめられます（[ADAPTERS-COMPANION.md](docs/ADAPTERS-COMPANION.md)）。

  ```bash
  kae companion add main git email=you@example.com name="Your Name"
  kae companion add main gh GH_TOKEN     # 値は標準入力から（シークレットストアに保存）
  kae pin main                           # 固定したディレクトリのコミットと gh が main になる
  ```

- **利用枠と予測。** `kae quota codex` と `kae quota claude` は 1 つのログインを 1 回確認します。
  `kae quota list` と `kae quota pick` は保存済みの利用枠を読み、アカウントを提案します。
  `kae quota watch` は 10 分ごとに記録を集め、条件付きの予測を出します
  （[利用枠の取得と予測](docs/GUIDE.ja.md#利用枠の取得と予測)）。
- **Claude の statusline。** `statusLine.command` を `kae statusline claude` にすると、
  Claude Code の statusline の入力を利用枠のローカル記録に使えます。kae は設定を編集しません
  （[CLI 仕様](docs/CLI.md#claude-statusline-input)）。
- **切替後のセッション。** `kae sessions claude --json` と `kae sessions codex --json` で、
  開いている会話が新しいログインを取り込んだかを確認できます（[既存Codexセッション](docs/GUIDE.ja.md#既存codexセッション)）。
- **アカウントごとの ChatGPT アプリ。** macOS では `kae app open codex side` で、
  共通の ChatGPT アプリとは別に `side` のアプリを開けます。

## シェル補完

`kae completion <bash|zsh|fish>` は、現在のプロファイル、アカウント、ツール、フラグを
候補に出す動的な補完スクリプトを出力します。1 回だけ登録します。rc から読み込む場合です。

```bash
# ~/.zshrc（または ~/.bashrc）。fish: kae completion fish | source
eval "$(kae completion zsh)"
```

この読み込み（と mise フック）は、シェルで `kae cd` を動かす kae シェル関数も定義します。
補完ファイルを対話的に登録することもできます（ファイルには補完だけが入ります）。

```bash
kae completion zsh --install
```

`mise run install` と `scripts/install.sh` は更新後に登録済みファイルを更新します。
`go build` だけの場合は `kae completion --refresh` を実行します。詳しくは
[mise と補完の設定](docs/GUIDE.ja.md#mise-と補完の設定)を参照してください。

> **zsh で補完が出ない場合。** zsh は補完の索引を *compdump* にキャッシュするので、
> 新しい関数はキャッシュを作り直すまで読み込まれません。削除して `compinit` を
> 再実行し、新しいシェルを開きます。
>
> ```bash
> rm -f "${ZSH_COMPDUMP:-$HOME/.zcompdump}" && autoload -Uz compinit && compinit
> ```

## 設定

多くの使い方ではプロファイルだけで足ります。設定ファイルの場所です。

```text
${XDG_CONFIG_HOME:-~/.config}/kagikae/config.toml
```

プロファイルはツールごとのアカウントをまとめます。

```toml
default_profile = "main"

[profiles.main.accounts]
claude = "main"
codex = "main"

[profiles.side.accounts]
claude = "side"
```

`kae profile list` で一覧し、`kae profile save|set|unset|rm|default` か `kae edit` で管理します。
設定の全体は [docs/DATA-MODEL.md](docs/DATA-MODEL.md) にあります。

ロケールが日本語なら `kae` の表示は日本語になります。英語の表示が必要なときは
`KAE_LANG=en kae doctor` のように `KAE_LANG=en` を付けてください。`KAE_LANG=ja` は日本語に固定します。
`--json` の出力、補完、生成するファイルは常に英語です。選択の規則は [docs/CLI.md](docs/CLI.md#localization) にあります。

## 対応範囲

ツールごとの切替対象・保持対象は [ADAPTERS.md](docs/ADAPTERS.md)、どのツールがどの区分かは
[PRODUCT.md](docs/PRODUCT.md#tool-tiers) が正本です。

- **Tier 1** は、能力の確認を条件に、グローバル切替、グローバルの独立環境、ディレクトリ固定、
  識別子の切替と食い違いの検出までを対象にします。
- **Tier 2** は、グローバル切替（`kae use`）、`kae run --env`、バックアップと `kae rollback`、
  `kae doctor`、ツールが公開していれば識別子の検出が対象です。`kae pin` と `-i` はありません。
  どの区分でも安全上の拒否は緩めません。

| ツール | 切り替えるもの | `kae add` のログイン識別子 |
|---|---|---|
| Claude Code（`claude`） | macOS: `~/.claude/settings.json` の `env` の `CLAUDE_SECURESTORAGE_CONFIG_DIR`（アカウントの管理ログインを指す。[CLI 仕様](docs/CLI.md#kae-use-semantics)）。Linux などその他: `~/.claude/.credentials.json` の `/claudeAiOauth`。共通: `~/.claude.json` の `/oauthAccount`（識別子のみ、ポインターで書き換え） | `~/.claude.json` の `oauthAccount.emailAddress` |
| Codex CLI（`codex`） | `CODEX_HOME/auth.json`、またはこの codex ホームの `Codex Auth` キーチェーン項目（`cli_auth_credentials_store = "keyring"`、または項目がある場合の `"auto"`） | `id_token` のメール / `account_id` |
| Antigravity CLI（`agy`） | 当面なし。agy 1.5.x がトークンをキーチェーン項目とフォールバックのファイルの間で同期するため、kae は未確認で切替を止めています。切替系のコマンドは終了コード `5` で拒否し、プロファイルでは警告して除外します | — |
| OpenCode（`opencode`） | 当面なし。OpenCode 2.5.1 が認証情報を kae の未確認のデータベースへ移したため、切替を止めています。切替系のコマンドは終了コード `5` で拒否し、プロファイルでは警告して除外します | — |
| Cursor CLI（`cursor-agent`） | 当面は対象外です。CLI のアダプターは残りますが保守せず、Desktop アプリには表示しません | `cursor-agent status` のメール |
| GitHub Copilot（`copilot`） | `$COPILOT_HOME/config.json`（既定 `~/.copilot/config.json`）の `/lastLoggedInUser`（全 OS） | `lastLoggedInUser.login` |

グローバルには 1 つのツールで同時に 1 つのアカウントです。同じツールの別のアカウントを同時に
使うには、`kae pin`、`kae run`、`kae use -i` を使います。Codex のディレクトリ別 keyring 固定は、
実機での能力確認が済むまで無効です。opencode と agy は当面すべての OS で未対応です。Linux バイナリがあっても、
すべてのアダプターが利用できるわけではありません。

| OS | 状況 |
|---|---|
| macOS | Apple シリコン（arm64）向けのリリースバイナリ。Intel（amd64）は v0.24.0 から対象外。アダプターごとの能力の確認があります。 |
| Linux | リリースバイナリあり。libsecret かファイルのバックエンドで、アダプターごとの制限があります。 |
| Windows | リリースバイナリなし。保留中の対応は [docs/ROADMAP.md](docs/ROADMAP.md) にあります。 |

## 困ったとき・安全な利用

- 保存した認証情報が使えるのは、サービス側が受け付ける間です。期限切れ・失効・
  更新によって再ログインが必要になります。バックアップの復元は、認証の有効性を
  取り戻す操作ではありません。
- 共有切替では、宣言した認証要素だけを変更します。複数の情報を含むファイルは、ファイル全体ではなく
  許可した JSON ポインターだけを書き換えます。macOS の Claude の切替は保存済みのログインを写さず、
  `~/.claude/settings.json` の `env` に、そのアカウントの管理ログイン（`kae relogin claude <account>` で登録）を指す値を 1 つ書きます。macOS 以外では保存済みのログインを写します。
- シークレットは macOS のキーチェーン、Linux の libsecret、または明示的に選んだファイルの
  バックエンドに置きます。通常の報告は認証情報を伏せますが、アカウント名、識別子、パスは共有前に確認が必要です。
- グローバルの切替はバックアップを取ります。保全記録は別の復元の仕組みです（[CLI 仕様](docs/CLI.md#kae-preservation-semantics)）。どちらにも受け付けと復元の条件があります。
- ロックは kae の操作どうしを調整するもので、上流のプロセス自身のリフレッシュは調整しません。
  同時のセッションには、文書にある独立環境の使い方を選びます。
- 鮮度の表示は kae が観測できる範囲です。不明は無効という意味ではなく、保存・復元した認証情報が
  使い続けられる保証もありません。

困ったときは、固定状態も含めて確認するため、まずフィルターなしの `doctor` を実行します。

```bash
kae doctor --json
kae status --json
kae version
```

`kae backup list --json` と `kae preservation list --json` は、不正な設定ファイルがあっても使えます。
共有前にはアカウント名、メール、ID、絶対パスなどの個人情報を取り除き、
認証情報そのものや未加工の JSON は添付しないでください。不確かな認証情報を取り直す・復元する前に
[認証の復旧](docs/GUIDE.ja.md#認証の復旧)を、変更・子プロセス・同時実行の境界は
[セキュリティ仕様](docs/SECURITY.md)を読んでください。

## アンインストール

`kae uninstall --dry-run` で対象を確認します。追加のプロジェクトは
`--dir ~/code/side-project` で指定できます。対話的に確認して実行するか、
確認済みの内容を `kae uninstall --yes` で適用してください。
認識できる生成設定を解除した後、導入記録が一致する直接インストール版だけを
最後に削除します。mise 管理版・導入記録のない実行ファイルには手動手順を案内します。
設定、認証、スナップショット、バックアップ、作業ストア、削除履歴は保持します。
詳しくは[アンインストールと再導入](docs/GUIDE.ja.md#アンインストールと再導入)と
[CLI 仕様](docs/CLI.md#kae-uninstall-semantics)を参照してください。

## ドキュメント

日本語の文書は利用者向けです。内部設計、詳細な JSON の仕様、実機検証の記録は英語の正本を参照します。
JSON のトークンは英語のままです。

| 文書 | 読むとき |
|---|---|
| [製品概要](docs/PRODUCT.ja.md) | 目的、使い分け、対応範囲、[アカウント運用の完成時仕様と図解](docs/PRODUCT.ja.md#claude-と-codex-の完成時の仕様)を知りたいとき |
| [利用ガイド](docs/GUIDE.ja.md) | 日常操作、設定、診断、復旧、安全性を調べるとき |
| [英語 README](README.md) | 英語で同じ内容を読むとき |
| [CLI 仕様](docs/CLI.md) | コマンドのフラグ、出力、JSON、終了コードを調べるとき |
| [Desktop](desktop/README.md) | メニューバーのアプリを導入・利用するとき |

設計・検証・計画・リリースの文書は、[英語 README](README.md#documentation) の一覧と
[開発ガイド](AGENTS.md) から辿れます。

## 開発

開発時の全体検証は `mise run check`、説明文のみの検証は `mise run docs-check` です。
変更内容による追加検証は [AGENTS.md](AGENTS.md#validation) に従ってください。

## ライセンス

[MIT](LICENSE)
