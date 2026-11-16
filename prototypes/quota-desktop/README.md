# Native quota prototype

A separate Go module using MyGo **v0.9.1**, with native Go views and no web
frontend. It is a reviewable prototype, outside the released `kae` binary and
its dependency graph. See [DESIGN.md](DESIGN.md) for visual and interaction
acceptance.

Requires Go 1.27.4 and a supported desktop (macOS, Windows or Linux with GTK 3).
From this directory:

```sh
go run .
KAE_LANG=ja go run .
go run . --window
go test ./...
go vet ./...
go mod verify
go build -o /tmp/kagikae-quota-desktop .
```

Startup adds a menu-bar/tray icon without opening a window. Click it to open
the compact 450×500 account panel; on Linux, use its Open menu item. The
default screen uses synthetic `main`/`side` accounts. It makes no account or
credential reads. Select an account, filter by tool, use Tab and Enter/Space,
and choose System/Light/Dark from the settings menu. Account rows show a separate duration, used
percentage for every window. Windows below 100% have a meter; reached-limit windows
show a labelled countdown and local reset weekday/time on one line instead.
Other countdowns include the weekday; tooltips retain the full date and time zone. Old readings
use neutral colors with an inline stale label; missing readings show an empty outlined
placeholder. The recorded global account has an accent dot and an Active (global)
label, distinct from inspection selection and running-session authentication.
Tool identity and filters use supplied Claude, OpenAI and Cursor artwork beside visible
names, with initial badges for other tools. [Artwork sources](internal/overview/assets/README.md)
record the unmodified files and ownership. The static switch mark identifies
kagikae in the panel and tray.

Select a row to expand its source and reading age. Select it again, Back or Escape collapses the
evidence and restores the selected account. Manage opens a separate scrollable
window for global recorded selection, directory bindings, tool places and kae
locations. Opening a view does not collect data. Demo authentication and
management examples stay labelled synthetic.

Click outside the panel, press Escape in the list, or use Hide to dismiss it;
the app stays resident. Right-click the icon for Open and Quit (the standard
tray menu on Linux). `--window` opens an ordinary preview window instead; closing
the last preview window exits. If tray creation fails, the app opens that preview. Locale
and theme choices are temporary and are not written to settings. No login item
is installed.

To enable the separate **Read CLI** button:

```sh
go run . --kae-binary /absolute/path/to/kae
```

Startup still shows synthetic accounts. Only clicking that button runs the fixed
`kae ls account --json` command, with a 20-second timeout and a 1 MiB output
limit. The command uses that binary's current environment and normal account
lookup; it can update the CLI's usage cache or make its normal usage request.
Reading again respects that cache; it does not force a provider request.
The account projection retains tool/account/active/usage and the CLI's snapshot
credential classification/re-login deadline. Missing classification means unknown; an absent deadline supplies no countdown.
Neither absence is a healthy-login assertion. Live-store authentication is not
checked by this account projection. No account dump is
saved; upstream stderr and parse diagnostics are replaced with fixed errors.
Failures retain the previous readings and mark them stale. No switching,
credential mutations, notifications or background polling are provided. Display
ages/countdowns update once per minute while the panel is visible; expired
windows disappear. Opening the panel does not request data. No reading
means unknown capacity.

The management window has a separate manual read. It uses the fixed
`kae ls pin --json`, `kae ls <tool> --places-only --json`, and
`kae ls kae --json` reports. Choose an absolute project directory before resolving
its tool places; the subprocess uses that directory, not the desktop's cwd.
The CLI owns binding resolution and path discovery. Kae locations are directories,
not configuration values or an inferred exact settings file. The places projection
requires a CLI build supporting `--places-only`; an older CLI can still supply the
account view while unsupported management reads are unavailable.

Read requests are bounded to 20 seconds and 1 MiB per report. Successful groups
remain visible when another is unavailable; partial warnings and retained results
are marked with their source/context/time. Raw diagnostics are not displayed or
saved. Changing account/project or closing a view cannot relabel a late result as
another context. Settings values, subagent definitions, switching, history-based
forecasting and ACP connections are outside this read-only prototype.

Offline visual inspection uses only synthetic data:

```sh
/tmp/kagikae-quota-desktop --render /tmp/quota-light.png
KAE_LANG=ja /tmp/kagikae-quota-desktop --render /tmp/quota-dark.png --dark
KAE_LANG=ja /tmp/kagikae-quota-desktop --render /tmp/quota-narrow.png --width 360 --height 500
KAE_LANG=ja /tmp/kagikae-quota-desktop --render /tmp/quota-management.png --render-view management --width 820 --height 650
```

Render refuses `--kae-binary`. UI tests run in memory and never call a live
provider. Build and tester success do not establish actual desktop rendering,
platform accessibility integration, packaging or signing; open the built demo
panel and verify tray opening, dismissal, reopening and Quit as the separate
acceptance step. Repository smoke isolation is described
by [../../scripts/smoke-env.sh](../../scripts/smoke-env.sh).

## 日本語

MyGo v0.9.1のネイティブUIを使う、独立したGoモジュールの試作です。
通常起動ではメニューバーにアイコンだけを追加します。クリックすると450×500の
パネルに架空の`main`/`side`を表示します。Linuxではトレイの「概要を開く」を
使います。`KAE_LANG=ja go run .`で
日本語表示になります。設定メニューからシステム・ライト・ダークを選べます。
一覧でも期間ごとの使用率を独立して確認できます。100%未満はメーター、100%到達時は
リセットの見出しと残り時間・曜日付き時刻を一行で表示します。ほかの残り時間にも
曜日を添え、完全な日時とタイムゾーンはツールチップで確認できます。古い記録は行内のラベルと
無彩色で示し、記録なしは空の枠で示します。グローバルの選択の記録は色付きの印と
「全体で有効」で示し、詳細の選択や実行中のセッションの認証とは区別します。
ツールの見出しと絞り込みはClaude・OpenAI・Cursorの配布素材と名前で
識別し、ほかのツールは略字のバッジを使います。出典は
[素材の案内](internal/overview/assets/README.md)を参照してください。
パネルとメニューバーにはkagikaeの切り替えマークを使います。
行を選ぶと取得元と記録の経過だけを展開し、同じ行の再選択・「戻る」・Escapeで閉じます。
「管理...」は別のウィンドウで、グローバルの選択の記録・作業先の固定・
ツールの場所・kaeの保存先を表示します。画面を開くだけでは取得しません。
デモの認証状態や管理情報は、架空データと明示します。
内容が収まらない場合はスクロールできます。外側のクリック・一覧でのEscape・
「隠す」はパネルを隠し、常駐を続けます。アイコンの右クリックメニューから
終了できます。Linuxでは通常のトレイメニューを使います。`--window`は通常の
ウィンドウで開く確認用モードで、すべてのウィンドウを閉じると終了します。トレイ作成に失敗した場合も
通常ウィンドウで開きます。設定の保存やログイン時の自動起動登録は行いません。

`--kae-binary /absolute/path/to/kae`を指定すると「CLI から取得」が現れます。
起動やパネルを開くだけでは取得せず、押したときに限り`kae ls account --json`を実行します。
CLIの通常の使用量キャッシュ更新や通信は発生しえます。再取得もCLIのキャッシュに
従い、通信を強制しません。取得失敗時は前回の情報を古い情報として残します。
アカウントの切り替え・認証情報の変更・通知・定期取得は行いません。
各期間の上限は独立して表示し、アカウント間の残量を合算しません。
情報がない場合は残量不明です。画像出力とテストは架空データのみを使います。

認証表示はCLIが返す保存済み認証の分類と再ログイン期限を使います。不明な場合は
不明と表示し、実際に使われている認証が正常であるとはみなしません。
管理情報も明示的な手動取得で、`kae ls pin --json`、
`kae ls <tool> --places-only --json`、`kae ls kae --json`を使います。
作業先は絶対パスで選び、そのディレクトリをCLIの実行場所にします。
場所専用の取得には`--places-only`に対応するCLIが必要です。
一部の取得に失敗しても成功した情報は残し、取得元・対象・取得時刻とともに
取得不能や部分的な結果を表示します。生の診断文は表示・保存しません。
設定値・サブエージェントの定義内容・アカウント切り替え・履歴による予測・
ACP接続は、この読み取り専用試作には含みません。
