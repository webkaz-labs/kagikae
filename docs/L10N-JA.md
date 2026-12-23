# 日本語表示の用語・文体・文字

kae の人間向け出力を日本語で書く・直すときに読む文書です。英語が正本で、日本語が英語と食い違うときは英語に合わせて直します。

- この文書が持つもの: 英語の語の日本語表記、文体、使える文字。
- 持たないもの: 日本語表示の振る舞い（言語の選択、翻訳しないもの、1 行 1 言語、終了コードや JSON が言語で変わらないこと）は [CLI.md](CLI.md) § Localization が持つ。英語の語の定義と、語を足す・変えたときに表を揃える規則は [CONTEXT.md](CONTEXT.md) が持つ。

## 状態

次の表の「区分」は訳語の確定度を示します。

| 区分 | 意味 |
|---|---|
| 確定 | 既存の日本語文書（README.ja.md、GUIDE.ja.md、PRODUCT.ja.md）が既に使っている訳。変えると既存文書と食い違う |
| 決定 | operator が決めた訳 |
| 提案 | operator の判断待ちの案。決まるまで、これに依存する訳は確定しない |

## 用語表

### 利用者が打つ・読む語

| 英語 | 日本語 | 区分 | 備考 |
|---|---|---|---|
| thread (Codex observation) | スレッド | 確定 | 会話1件。スレッドIDとセッションIDを区別する |
| account | アカウント | 確定 | `claude/main` 形式の名前は訳さない |
| profile | プロファイル | 確定 | |
| tool | ツール | 確定 | `claude` `codex` 等の名前は訳さない。「対応ツール」「上流ツール」 |
| upstream | 上流 | 確定 | 「上流ツール」「上流サービス」 |
| adapter | アダプター | 確定 | |
| real home | 実ホーム | 決定 | 独立させていない本来のホーム。「本物のホーム」は使わない |
| memory | メモリ | 決定 | 長音を付けない |
| entry（保存データや一覧の 1 件） | 項目 | 決定 | 「エントリ」「エントリー」は使わない。「キーチェーン項目」「設定項目」と同じ語 |
| driver | ドライバー | 決定 | 既存なし。adapter（アダプター）と区別できる語。利用者向け出力にはほぼ出ない |
| artifact | 認証要素 | 決定 | 「成果物」は誤解を招くので使わない。JSON の artifact kind トークンは訳さない |
| companion | 周辺ツール | 決定 | コマンド名 `kae companion` は訳さない。PRODUCT.ja.md の用語表は英語の `companion` のままで、出力文字列では「周辺ツール」を使う |
| companion source（`kae companion show`） | 設定元 | 決定 | 値の出どころ。区分の語は `kae` を「kae の周辺ツール」、`other` を「kae 以外」、`unset` を「未設定」と書く |
| bound value（`kae companion show` の `bound`） | 固定の内容 | 決定 | 固定が設定する値。「固定の内容: side」のように書き、「kae の設定」は kae の config と読めるので使わない |
| git author / committer | 作成者 / コミッター | 決定 | git のコミットの 2 つの役割。名前とメールの組を指す「作者情報」とは区別する |
| companion knob | 設定項目 | 決定 | `kae companion add` に渡す KEY（`email` や `GH_TOKEN`）。KEY の名前は訳さない |
| place | 場所 | 確定 | 初出では「場所」を定義する形（GUIDE.ja.md）を踏襲する |
| session row | セッション記録の行 | 決定 | GUIDE.ja.md の「セッション記録を置く `projects/` 以下の行」に合わせる |
| session / transcript | セッション / セッション記録 | 確定 | |
| existing sessions (tool session list) | 起動済みセッション | 決定 | Claude と Codex のツール画面で一覧の見出しを揃える語。「Claude セッション」「起動中のセッション」は見出しに使わない |
| account choice (Claude) | アカウント選択 | 提案 | Claude Code が、会話を始めたアカウントと違うログインで送信する前に出す選択画面 |
| session registry (Claude) | セッション登録 | 提案 | Claude Code が `~/.claude/sessions/` に置く、起動中のセッションの記録。transcript（セッション記録）と区別する |
| mise | mise | 訳さない | 製品名 |

### 仕組みの語

| 英語 | 日本語 | 区分 | 備考 |
|---|---|---|---|
| snapshot | スナップショット | 確定 | kae 自身の保存コピー。ツール側の login state と混ぜない |
| credential | 認証情報 | 確定 | 「資格情報」「クレデンシャル」は使わない |
| auth / authentication | 認証 | 確定 | |
| credential store | 認証ストア | 確定 | 短縮の「ストア」は文脈が自明なときだけ |
| secret store | シークレットストア | 決定 | kae が保存コピーを置くバックエンド（キーチェーン、libsecret、ファイル）。ツール側の認証ストアと混ぜない |
| payload | 保存データ | 決定 | シークレットストアに置いたスナップショット・バックアップ・ログイン識別子の中身。「ペイロード」は使わない |
| isolation store / working store | 作業ストア | 確定 | |
| bound directory | 固定したディレクトリ | 決定 | 英語の散文は bound directory / bind に統一する（pin はコマンド名 `kae pin` だけ）。「固定ディレクトリ」とは書かない。PRODUCT.ja.md の「ディレクトリ固定」は機能名として残す。日本語では bound と pinned の区別が出ない |
| bind（動詞） | 固定する | 確定 | |
| binding（名詞） | 固定の内容 | 決定 | 「バインディング」は既存ゼロなので使わない |
| unpin / unbind | 固定を解除する | 確定 | GUIDE.ja.md「`kae unpin` は固定を解除します」。コマンド名は訳さない |
| mode | モード | 確定 | |
| `shared` mode | 共有モード / 共有環境 | 確定 | フラグ・設定値 `-s` `shared` は訳さない |
| `isolated` mode | 独立モード / 独立環境 | 確定 | 「隔離」は mode 名に使わない |
| `tree` mode | ツリーモード | 確定 | 「ツリー」単独で mode を指さない |
| fragment | フラグメント | 確定 | パス `.config/mise/conf.d/kagikae.toml` と併記する |
| store link | ストアへのリンク | 確定 | GUIDE.ja.md の「そのツールのストアへの symlink も張ります」に合う。symlink は技術語として訳さない |
| bond dir | 利用者向けでは出さない | 決定 | CONTEXT.md の shared config dir と同一物。見せるならパス（`shared`）を出す |
| pin-id | 訳さない | 確定 | パス断片（`isolation/<pin-id>/`）として英語のまま出る |
| breadcrumb | 固定したディレクトリの記録 | 決定 | 内部語。「パンくず」は誤解を招くので不可。fragment と混ぜない |
| reader | 参照元 | 決定 | credential store を読んでいる設定ディレクトリ。「証人」系の語は避ける |
| harvest | 退避 | 決定 | 失う前に残る場所へコピーする意味（元は残る）。「退避コピー」「退避する」。「回収」は元を取り去る含みがあるので使わない |
| target recapture | 切替先のスナップショット更新 | 提案 | 切替先アカウント自身のより新しい現在のログインで、そのスナップショットを更新すること。capture back（取り込み直し）や session adoption と混ぜない |
| capture back | 取り込み直し | 決定 | `kae relogin` が再ログイン後に行う harvest 1 回。harvest（退避）の同義語ではないので訳語を分ける |
| preservation record | 保全記録 | 確定 | コマンド `kae preservation restore <id>` は訳さない |
| backup | バックアップ | 確定 | 保全記録とは別の復元経路。混ぜない |
| plaintext fallback (Claude) | 平文の認証ファイル | 提案 | Claude Code がキーチェーンを使えないときに書く `.credentials.json`。Native の短い行では「平文の Claude のログイン」 |
| restore / rollback | 復元 / `kae rollback` | 確定 | rollback はコマンド名なので訳さない。「復旧」は障害対応の見出し語（「認証の復旧」）として復元と区別する |
| tombstone | 失効マーカー | 決定 | ツール自身が、自分のログインが失効したと記録するために上書きした認証情報 |
| identity cache | ログイン中アカウントの記録 | 決定 | credential ではなく account の証拠であることが読める。短縮は「アカウント記録」 |
| login identity | ログイン識別子 | 決定 | ツールが報告するログインの識別値（メールアドレスや UUID）。identity cache（ログイン中アカウントの記録）とは別 |
| supersedes / orderable | 訳さない | 決定 | 述語名は利用者向けでない。文では「新しい」「新旧を決められない」と書く |
| dry-run | `--dry-run` | 確定 | 名詞としては「変更予定の確認」。「ドライラン」は使わない |
| lock | ロック | 確定 | 「ロック競合」 |
| picker | ピッカー | 確定 | |
| usage quota | 利用枠 | 確定 | |
| Other windows / Reading age（見出し） | その他の枠 / 記録の経過 | 確定 | 表示の仕様は [CLI.md](CLI.md#subscription-windows-in-listings) |
| window（利用枠の） | 窓 | 確定 | 「利用枠の窓」（GUIDE.ja.md、README.ja.md）。`5h` `7d` は訳さない |
| Current usage / History (reset period) / Forecast / Reading and authentication（見出し） | いまの利用枠 / 履歴（リセット期間） / 予測 / 読み取りと認証 | 決定 | Desktop のアカウント詳細の区分。構成は [desktop/DESIGN.md](../desktop/DESIGN.md#account-detail-sections)。いまの利用枠は読み取りと認証の先頭の小見出し |
| Reset period（見出しの表示） | リセット期間 | 決定 | 履歴（リセット期間）の見出しは操作の横に収めるため短く表示し、読み上げの名前は全体 |
| Forecast conditions and reasons（見出し） | 予測の条件と理由 | 決定 | Desktop のアカウント詳細の折りたたみ |
| Limit before reset / Near limit（状態の語） | リセット前に上限 / 上限に近い | 決定 | Desktop の窓ごとの状態の段。カードは上限に近いだけ、見通しはリセット前に上限。上限と正常は語を出さない |
| as of T（記録の時刻） | T 時点 | 決定 | T は `11/16 17:58` の形。例: `11/16 17:58 時点` |
| in N（リセットまでの時間） | N 後 | 決定 | N は `3h0m` の形のまま。例: `3h0m 後` |
| N more（残りの件数） | ほか N 件 | 決定 | 「代替表記」の「…」の言い換えと同じ語 |
| Show fewer（件数のボタンを開いたあと） | 表示を減らす | 提案 | Desktop の注意の帯。「ほか N 件」を開いた状態から戻す |
| Exact times:（読み上げの正確な時刻） | 正確な時刻: | 提案 | Desktop のアカウント行の説明。短い形の時刻の後ろに、正確な形をまとめる |
| Sun / Mon / Tue / Wed / Thu / Fri / Sat（曜日） | 日 / 月 / 火 / 水 / 木 / 金 / 土 | 確定 | [GUIDE.ja.md](GUIDE.ja.md#登録と日常操作) の曜日表示 |
| no reading | 記録なし | 確定 | 利用枠の記録が無い。取得できなかった理由は含めない |
| authentication rejected | 認証を拒否 | 提案 | 利用枠の取得先が、取得に使った認証を拒否した状態を示す |
| included usage denied | 通常の利用枠を拒否 | 提案 | 取得先が、契約に含まれる利用枠の使用を拒否した状態を示す。残りの割合とは別 |
| login / relogin | ログイン / 再ログイン | 確定 | `kae relogin` は訳さない |
| current account (kae's Claude account) | 現在のアカウント | 提案 | kae の記録上で全体に選択中のアカウント。Claude の `/login` でログインすべきアカウントを示す文で使う。active / live の区別（下の行）が決まるまで提案 |
| managed login (Claude) | 管理ログイン | 決定 | Claude アカウントの選択中の管理ログイン。「共有実行用ログイン」は使わない。Codex の shared-config store は「共有実行用ストア」のまま |
| expire / revoke（live login） | 失効 | 確定 | 期限切れは「期限切れ」 |
| switch | 切替 / 切り替える | 決定 | 名詞は送り仮名なしの「切替」、動詞は送って「切り替える」に固定する |
| config file | 設定ファイル | 確定 | |
| env var | 環境変数 | 確定 | `KAE_LANG` 等の名前は訳さない |
| child process | 子プロセス | 確定 | |
| refresh token | リフレッシュトークン | 決定 | 動詞の refresh は「リフレッシュ」。スナップショットを取り直す recapture は「更新」 |
| adopt / declined to adopt | 取り込む / 取り込みを見送る | 決定 | |
| pre-split | 分割前 | 決定 | |
| capture time / Captured（見出し） | 登録日時 | 決定 | |
| Identity（見出し） | 識別子 | 決定 | 本文の login identity は「ログイン識別子」 |
| Active / In effect（見出し） | 有効 | 決定 | |
| active / live / global | 有効（kae の記録上）/ 現在の（ツールがいま読む）/ グローバル | 提案 | CONTEXT.md の 3 語。active は記録、live は実際の認証。決まるまで、この区別に依存する新しい訳は確定しない |
| Notes / Current / Source / Applies / Level / Kind / Root（見出し） | 備考 / 現在 / 取得元 / 適用先 / レベル / 種別 / ルート | 決定 | |
| present / absent | あり / なし | 決定 | 人向けのセル語。JSON は bool |
| re-login now / N day(s) left | 今すぐ再ログイン / 残り N 日 | 決定 | |
| N ago（利用枠の記録の経過時間） | N 前 | 決定 | N は `22h13m` の形のまま。例: `22h13m 前` |
| keychain item / keyring | キーチェーン項目 / キーリング | 決定 | |
| codex home | codex ホーム | 決定 | |
| file driver | ファイルドライバー | 決定 | |
| env profile | 環境変数プロファイル | 決定 | |
| secret backend | シークレットストア | 決定 | secret store と同一視する |
| cancel | キャンセル | 確定 | |
| resident process | 常駐プロセス | 決定 | 切替の後も動作し、前のアカウントを使い続ける場合がある上流のプロセス。子プロセスと混ぜない。管理デーモンを指す行では「管理デーモン」を使う |
| managed daemon | 管理デーモン | 確定 | GUIDE.ja.md が既に使っている。文書の初出は「管理デーモン（`codex app-server daemon`）」と併記する。端末の出力では併記しない（手動手順を示す警告では、そのコマンドが名前を示す） |
| ChatGPT desktop app | ChatGPT アプリ | 確定 | GUIDE.ja.md が既に使っている。製品名 ChatGPT は訳さない |
| the ChatGPT app of codex/side / app home | codex/side の ChatGPT アプリ | 提案 | `kae app` が開くアプリとその置き場所。app home は出力に出さない |
| the shared ChatGPT app | 共通の ChatGPT アプリ | 決定 | 実ホームの Codex のログインで動き、共有モードの `kae use` に合わせて使うアプリ。画面では「共通の ChatGPT（今は main）」、アカウントを確かめられないときは「共通の ChatGPT（未確認）」（2026-12-17 に人が決めた）。`kae app` が開くアプリと区別するときだけ「共通の」を付ける。「共有設定」とは別の語 |
| side's own ChatGPT | side 専用の ChatGPT | 決定 | Desktop の行のアイコンの名前。「共通の」と対にする |
| login copy | ログインの写し | 提案 | `kae app` がアプリに、`kae run codex` が使用中のアカウントの Codex に渡す、リフレッシュトークンのない写し。スナップショット（保存コピー）と混ぜない |

### 型と記号

| 項目 | 現在の案 | 区分 | 備考 |
|---|---|---|---|
| did-you-mean | 「もしかして: X」 | 決定 | X は候補をそのまま入れる |
| 確認プロンプト | 「続行する場合は y を入力してください [y/N]」 | 決定 | 受け付ける答えが言語で変わらないことは [CLI.md](CLI.md) § Localization が持つ。例外は ChatGPT アプリの確認の短い疑問文（下記）だけで、それ以外の疑問文は作らない |
| 対処コマンドの囲み | バッククォートで囲まない | 決定 | 端末出力は Markdown ではない |
| 利用枠のセルの区切り `·`（U+00B7） | 変えない | 決定 | 「使える記号」の節を参照 |

英語の確認が疑問文でも、日本語は確認プロンプトの型に訳します。理由や影響を先に敬体の文で書き、最後を「〜場合は y を入力してください [y/N]: 」で終えます。既存の例は doctor の確認（`internal/l10n/ja_reports.go`）です。

例外は ChatGPT アプリの確認（[CLI.md](CLI.md) § kae use Semantics）で、切替のたびに出るので短い疑問文にします（operator 決定）。問いを敬体の疑問文で書き、影響を全角括弧で続け、`[y/N]: ` で終えます。全角括弧と `[y/N]` の間に空白は入れません。

「ChatGPT アプリを終了して再起動しますか（実行中のタスクは中断されます）[y/N]: 」

### 訳さないもの

訳さない集合は [CLI.md](CLI.md) § Localization の "What is never localized" が持ちます。ここでは日本語の文に埋め込むときの書き方だけを決めます。

- コマンド名・フラグ名・tool 名・account 名・profile 名は、文中の日本語に埋め込んでもそのまま書く（「アカウント `claude/main`」）。
- usage の synopsis（`usage: kae use <tool>/<account> [flags]` の `usage:` 以外）は訳さない。接頭辞は「使い方:」と書く。
- フラグの説明は英語に合わせ、文末に「。」を付けない体言止めの 1 句にする。説明には英日どちらもバッククォートを含めない（`--help` の値の名前として誤って取り出されるため。カタログテストが検査する）。

## 文体

### 敬体と体言止め

既存の日本語文書は敬体（です・ます）で統一されているので、人間向け出力も合わせます。

| 場面 | 規約 | 例 |
|---|---|---|
| 説明・警告・note の文 | 敬体 | 「設定は変更しません。」 |
| 表の見出し・ラベル・箇条書き | 体言止め | 「アカウント」「利用枠」 |
| 失敗の述語 | 「〜できません」。英語が `failed` と明記する文だけ「〜に失敗しました」 | 原因のつなぎ方 § 参照 |
| 対処（次にすること） | 「〜してください」。命令形と依頼形を混ぜない。再ログインの案内は下の「再ログインの案内」の形にする | 「kae add claude main を実行してください」 |
| 文末の句点 | 警告・note・check の message は句点で終える（「再ログイン: <コマンド>」で終える文は除く）。stdout の報告行（reportf）は英語の句点の有無に合わせる（英語に句点が無ければ付けない） | 「環境変数プロファイル claude/main を削除しました」 |

### 対処の書き方

英語側は対処を `; run: kae X` の形に統一します（operator 決定）。日本語は同じ内容を「…してください」型で書き、コマンドは英語のまま訳しません。

- 理由を先、対処を後に置く。「A は B のため C できません。D を実行してください」。
- 条件は「〜の場合は」で前置し、対処を文末に置く。
- 複数の手順は番号でなく別の行にし、1 行に 1 手順とする。
- 対処コマンドはバッククォートで囲まない（「型と記号」の表）。

#### 再ログインの案内

再ログインのコマンドを案内する文は、「再ログイン: <コマンド>」の 1 句に統一します。「〜するには <コマンド> を実行してください」とは書きません。対象は CLI の出力（check・warning・error・report・statusline）と Desktop の日本語です。

- 理由や前提は前の文に置き、案内の句は文末に置く。例: 「…ログインを開始しませんでした。再ログイン: kae relogin claude main --scope global」。
- コマンドの実行場所や条件は、コマンドの後ろに全角括弧で足す。例: 「再ログイン: kae relogin claude（固定していないディレクトリで実行します）」。対象を限るときは「再ログイン」の直後に全角括弧で書く。例: 「再ログイン（現在のグローバルまたは固定先）: kae relogin codex」。
- コマンドで文を終えるときは、その後ろに句点を付けない（コピーしたコマンドに句点が混ざるため）。外側の文が付ける句点のうち、文末のものだけを `l10n.Bare` が外す（文中の句点は残る）。括弧で終わる案内（「再ログイン: <コマンド>（…）」）は特別扱いせず、外側の文が句点を付けるなら付け、付けないなら付けない。
- 続けて別のコマンドを案内するときは、再ログインの句の後で文を切る。例: 「再ログイン: kae relogin claude main。続けて kae use claude main を実行してください」。
- 再ログインでないコマンド（`kae add`、`kae rollback`、`kae doctor` など）の案内は、上の「〜してください」型のままにする。

### エラー・警告の書き出し

英語の `kae: cannot <do X>: <cause>` に対応させます。接頭辞は英語固定です。

| 英語の型 | 日本語の型 |
|---|---|
| `kae: cannot X: <cause>` | `kae: Xできません: <原因>`（X は体言） |
| `kae: warning: X` | `kae: warning: X。`（敬体、文末は句点） |
| 原因が外部エラー | `kae: Xできません: <英語の原因をそのまま>` |

コロンは ASCII の `: `（半角コロンと半角空白）を使い、全角の「：」は使いません。

### 原因のつなぎ方

区分は「決定」です。英語の `<verb> <object>: <cause>`（`read %s: %w`、`parse config: %w`、`create lock dir: %w` のように、`cannot` を書かずに失敗した手順だけを名指す前置き）を、上の表の `kae: cannot X: <cause>` と同じ型で訳します。

| 英語 | 日本語 |
|---|---|
| `read %s: %w` | `%s を読み取れません: %w` |
| `parse %s: %w` | `%s を解析できません: %w` |
| `create lock dir: %w` | `ロックのディレクトリを作成できません: %w` |
| `write config: %w` | `設定ファイルに書き込めません: %w` |
| `%w: <detail>`（センチネルが先頭） | `%w: <詳細>`（センチネルを先頭に残す） |

- 原因の前は ASCII の `: ` でつなぎ、括弧や「。」で区切らない。原因が kae のメッセージなら原因も日本語になり、外部エラーなら英語のまま入る（[CLI.md](CLI.md) § Localization が定める）。
- 失敗の述語は「〜できません」に揃える。英語の文が `failed` と明記する場合（`X failed (previous state is in backup %s): %w`）だけ「〜に失敗しました」を使う。可能形のある動詞は可能形（読み取れません、書き込めません）、サ変動詞は「〜できません」（解析できません、作成できません）。
- 前置きが何段も重なる場合も各段を同じ型で訳し、`: ` で順につなぐ（「A を読み取れません: B を解析できません: 原因」）。
- エラー行なので文末に句点を付けない。

### 句読点・括弧・空白

- 句読点は「、」「。」のみ。「，」「．」は使わない。
- 日本語の行で名前や値を並べる区切りは「、」とする（英語の `, `。「bash、zsh、fish」）。operator 決定。
- 日本語の文中の括弧は全角「（ ）」。括弧内のコロンは ASCII（「（例: …）」）。半角 `( )` は、コマンド出力例のように verbatim の部分と、名前やパスの直後だけに使う。
- 半角英数と全角文字の間には半角空白を入れる。句読点・括弧・バッククォートの隣には入れない。
- 引用は鉤括弧「 」を使う。曲線引用符は使わない。
- 数値は算用数字、助数詞は漢字またはかな（「1 つ」「3 回」）。
- 確認プロンプトと did-you-mean の型は「型と記号」の表に従い、それ以外の疑問文は作らない（ChatGPT アプリの確認は表の備考の例外）。

## 使える文字

### 事実

`internal/cmd/text.go` の `displayWidth` は、SGR を除去し、結合文字（`Mn` `Me`）と U+200D を幅 0 とし、残りを `golang.org/x/text/width` の `LookupRune(r).Kind()` で分類します。`EastAsianWide` と `EastAsianFullwidth` だけを 2、それ以外（Ambiguous を含む）をすべて 1 と数えます（x/text の版は go.mod が決める）。表の列はこの幅で揃えられます（[CLI.md](CLI.md) § Output Rules、§ Localization）。

Ambiguous は 1 と数えられますが、East Asian Ambiguous を 2 桁で描く端末では列が右へずれます。日本語の文字列は日本語ロケールで読まれる前提なので、Ambiguous を使いません。

次の分類は x/text の `width.LookupRune` を引いた結果の例です。Ambiguous の判定の正本は [VALIDATION.md](VALIDATION.md) § Output language in tests のカタログテストで、それ以外の不可は文体規約です。

| 範囲または文字 | 分類 | 可否 |
|---|---|---|
| ひらがな、カタカナ（「・」(U+30FB)「ー」(U+30FC) を含む）、CJK 統合漢字 | Wide | 可 |
| 全角形 U+FF01 から U+FF60 | Fullwidth | 幅計算上は可。ただし「，」「．」と全角英数は文体規約で不可 |
| 半角カナ U+FF61 から U+FF9F | Halfwidth（幅 1） | 可だが使わない |
| ASCII | Narrow | 可 |
| 列挙した記号: Latin-1 補助「× ÷ ° ± · § ¼ ½ é ü」、「…」「‥」「—」「―」「–」「※」、曲線引用符、矢印「→ ← ↑ ↓ ⇒ ⇔」、数学記号「≠ ≦ ≧ ∴ ∞ ≈」、罫線「─ │ ┌」、幾何図形「○ ● □ ■ △ ▲ ◆」、囲み数字「① ②」、「℃」「№」「™」「®」 | Ambiguous | 不可 |
| 「、」「。」「「」」「『』」「【】」「〜」(U+301C) など U+3000 から U+303F の記号（U+303F を除く） | Wide（U+3000 は Fullwidth） | 可 |
| 「（）」「！」「？」「％」「＋」「－」「＝」「／」と「～」(U+FF5E) | Fullwidth | 可 |
| 「：」「；」 | Fullwidth | 幅計算上は可。ただしコロン類は ASCII を使う規約で不可 |
| 「✓」「✗」「⚠」「➜」「⋯」 | Neutral（幅 1） | 計算は通るが、端末が絵文字幅（2）で描く場合があるので使わない |

中黒は U+30FB（Wide）を使い、U+00B7（Ambiguous）は使いません。

### 代替表記

| 英文の記号 | 日本語での代替 |
|---|---|
| `—` 区切り・補足 | 文を分けて「。」にする。または「、」「: 」、全角括弧 |
| `…` 省略 | 文中は「など」「ほか」。記号が必要なら ASCII の `...` |
| `→` 対応 | 「a から b」「a を b に」。機械的な矢印は ASCII の `->` |
| `×` 個数 | 「3 回」「3 件」 |
| `※` 注記 | 「注: 」または別の文 |
| `°` | 「度」 |
| `·` 区切り | 「、」または `/`。語の連結には「・」(U+30FB) |
| 曲線引用符 | 「 」。コード風の値は ASCII の `"` |

### 使える記号

- ASCII のすべて
- 日本語: 、 。 「 」 『 』 （ ） 【 】 ・ ー 〜 ～ ！ ？ ％ ＋ － ＝ ／
- ひらがな、カタカナ、漢字、々、〇
- 規約で避ける: 全角英数、半角カナ、Neutral の記号

この規約は kae が出す日本語の文字列に掛かります。Desktop の日本語も同じで、Desktop 固有の規則は [desktop/DESIGN.md](../desktop/DESIGN.md#japanese-text) が持ちます。英語側の出力やコメントが使う `—` `…` `→` `×` `·` は対象外です。既存の日本語文書にある `·` は、kae の出力例の引用か文書内のナビゲーション行です。

この規約の例外が 1 つあります。利用枠の短縮表記を作る helper は `internal/usagelimit/limit.go` の `Separator`（`" · "`、U+00B7）で部品を連結します。これは言語に依存しない値で、日本語でもそのまま使います。一覧の表示は [CLI.md](CLI.md) § Subscription windows in listings を参照してください。VALIDATION の機械検査が見るのは日本語カタログの文字列なので、この値は検査の外にあります。operator の決定で変えません。Ambiguous を 2 桁で描く端末では、この区切りの分だけ列が 1 桁ずれますが、許容します。

`kae resume` の画面の足元の案内も例外です。キーの名前 `↑↓` を英語と同じ表記で出し、案内の部品と見出しの部品を同じ `Separator` で連結します。どちらも日本語カタログの外の値です。

### 機械検査

日本語文字列に East Asian Ambiguous の文字が含まれないことは、[VALIDATION.md](VALIDATION.md) § Output language in tests のカタログテストが検査します。Desktop の日本語は、同じ節の Desktop の検査が見ます。分類器は `displayWidth` と同じ `width.LookupRune` で、規約と検査が一致します。この文書は検査を持ちません。
