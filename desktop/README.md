# kagikae Desktop

A separate Go module using MyGo **v0.11.1**, with native Go views and no web
frontend. It is the macOS Native app that `mise run install` builds, outside the
released `kae` binary and its dependency graph. See [DESIGN.md](DESIGN.md) for visual and interaction
acceptance.

## macOS menu-bar quick start

From the repository root on macOS:

```sh
mise run install
```

The task uses the installed macOS SDK and the Go toolchain selected by mise.
It installs `kae` in `~/.local/bin`, puts the app in `~/Applications/kagikae.app`,
and opens the app in the background. Click the kagikae icon in the menu bar.
The interface follows the system language on launch, with English as the
fallback. Set `KAE_LANG=ja` or `KAE_LANG=en` when launching from a shell to
choose a language for that launch.
You can reopen the app from Finder. Its bundled CLI is built from the same
checkout, so reopening the app needs no path argument or shell setup.
Run the same command to update. If the running app is finishing an account
operation, wait for it to finish and repeat the install. Quit an older preview
before the first install if it uses the same menu-bar icon.
If you customize the XDG config, data, state or runtime directory, or
`MISE_CONFIG_DIR`, use absolute paths and install from that environment. Finder will use the same
account inventory and lock directory. Reinstall after changing those paths.
Use `mise run install --cli-only` for a headless Mac or a CLI-only installation.
Automatic renewal and Claude statusline commands use the matching CLI in
`~/.local/bin/kae`. To remove just the app, quit it and move it to the Trash.

macOS ではリポジトリのルートで `mise run install` を実行します。
導入には macOS SDK と mise が選択した Go を使います。
`~/.local/bin` に CLI、`~/Applications` に `kagikae.app` を置き、
背面で起動します。メニューバーのアイコンをクリックして概要を開けます。
終了後は Finder からアプリを開き直せます。同じソースからビルドした CLI を
同梱しているため、パス指定やシェルの設定なしで利用できます。
更新も同じコマンドを使います。アカウント操作の実行中は、終わってからもう一度
実行してください。同じアイコンの旧試作を起動中なら、初回だけ終了してから導入します。
XDG の設定・データ・状態・実行時ディレクトリや `MISE_CONFIG_DIR` は、変更する場合、
絶対パスで指定した環境で導入します。Finder からも同じアカウントとロックの保存先を使います。
パスを変更したときは同じコマンドで入れ直します。
CLI だけ導入する場合は `mise run install --cli-only` を使います。
認証の自動更新と Claude のステータスラインは、対応する `~/.local/bin/kae` を使います。
アプリだけ外すときは、終了してから Finder でゴミ箱に移します。

## Development and preview windows

Requires Go 1.27.5 and a supported desktop (macOS, Windows or Linux with GTK 3).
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

Use MyGo's bundle builder for external macOS accessibility checks. The
app's `mygo.json` sets the bundle identity. This build writes a locally
signed app under the specified output directory. [MyGo distribution guide](https://github.com/egoist/mygo/blob/v0.11.1/docs/distribution.md#macos)

```sh
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 build -skip-dmg -skip-notarize -sign - -o /tmp/kagikae-app
KAE_LANG=ja '/tmp/kagikae-app/darwin-arm64/kagikae.app/Contents/MacOS/kagikae' --window
```

The example uses Apple Silicon. Use `darwin-amd64` on an Intel Mac. Launch the
executable inside the bundle directly when it needs to inherit a Codex caller's
environment.

macOSで外部のアクセシビリティを確認する場合は、上のコマンドで署名付きの
`.app` をビルドします。上の起動例はApple Silicon向けです。Intel Macでは
`darwin-amd64` を使ってください。Codexの呼出元の環境を引き継ぐ場合は、
アプリ内の実行ファイルを直接起動します。

For an optional smaller executable, keep a separate copy:

```sh
go build -trimpath -ldflags '-s -w' -o /tmp/kagikae-quota-desktop-small .
```

This omits the symbol table and DWARF debugging data; use the normal build above
for debugging. The [bounded size comparison](../docs/ACCEPTANCE.md#native-executable-size-and-resident-memory-2026-11-18)
measures file size and one fictional render, not RAM or startup time.

Startup adds a menu-bar/tray icon without opening a window. Click it to open
the compact 450×620 account panel; on Linux, use its Open menu item. The
default screen uses synthetic `main`/`side` accounts. It makes no account or
credential reads. Select an account, filter by tool, use Tab and Enter/Space,
and choose System, Light, or Dark directly in Settings. When the CLI is
connected and a normal startup window is open, the app can load saved readings
while waiting for the first watch result. Each outlined account row shows
its reported quota windows at a glance. Claude keeps the 5h and 7d positions
visible. If the latest statusline percentage is unclear, the last verified
callback can appear as a previous value in the same slot. A dash indicates
that no usable measurement is available. Codex shows reported periods.
Fresh readings show the time
until reset alongside usage. A measured 0% keeps its number and meter. Reached
limits also show the local reset time. After a recorded reset, a small reset
glyph and an empty track take the place of usage. A Claude weekly window can
show an approximate time until the next scheduled reset. Open the row for the
previous reading.
If a Claude refresh omits one window, a saved reading tied to that registration
can keep its original reset visible. A clock identifies a previous measurement
that still has a future reset. The next measurement takes its place.
The search icon or Command+F (Ctrl+F on Windows and Linux) narrows the current
tool filter by account name. Search uses case-insensitive partial matching.
Command+K (Ctrl+K on Windows and Linux) opens the command palette when
the overview has no text field focused. Return to the list first if a switch
review is open. Search for quota outlook, sessions, account review or settings,
then press Enter to open the selected screen. The palette's **Review switch**
action opens the switch review.
Open the row for reset details, reading age and forecasts. Quota tooltips
show reset information. Older readings have a clock icon and neutral colors.
Automatic update issues have an icon with a description on hover. The effective
global account carries an accent marker with a readable label. A shared
selection shown only from the saved record uses a neutral icon.
Both indicators are separate from inspection selection and running-session
authentication.
Tool headings and filters use supplied Claude, OpenAI, GitHub Copilot and Cursor artwork, with
short labels for other tools. [Artwork sources](internal/overview/assets/README.md)
record the unmodified files and ownership. The key-shaped K identifies kagikae
in the app and menu bar. A fresh managed Codex session reading with an approval
or input wait adds a small mark to the tray icon for up to one minute from
observation. The panel shows the waiting count, observation time and each shown
session's reported reason. The count opens the session list. Select a waiting
row to open its observed session detail. An expired or
invalidated observation clears the mark. Read session status using the explicit
management action.

In the macOS menu-bar app, choose **Window background** in **Settings** to apply Opaque,
Frosted glass, Dark glass or Clear glass to the overview and management window.
Clear glass follows the selected System, Light or Dark appearance.
Under **Menu bar quota**, choose
**Logo only**, **Global account** followed by a tool, or **Fixed account**
followed by the account. The global tool picker shows the current account when
known. The upper and lower gauges show five hours and seven days respectively.
Choose **Used** (the default, matching the overview) or **Remaining**.
In **Color**, the logo turns orange when either current window reaches 80%
and red when either reaches the limit. A cross marks an exhausted window;
with **Used**, its bar still fills to the end. Faded bars show previous
readings and hollow bars mark unavailable values. After a switch, the bar can show a
cached reading for the selected account. When a value is missing or old, the
app checks local records shortly. Hover over the icon to see the target,
values by window and reading time.
When Claude Code has saved a plaintext login outside the Keychain, the Overview
shows a warning above the accounts and the icon's tooltip adds the same line.
Once no Claude uses the file, the app's quota watch has kae move it into a
preservation record, and the Overview says so with the `kae preservation restore`
command that puts it back. To act sooner, run `kae doctor` and follow its
plaintext Claude credential steps.
When Claude's own `/login` signed the ordinary terminal in as another account
than kae's current one, that account's row shows **Signed in as side** (or
**Signed in as another account** for an account kae has not registered), its
details offer **Re-login as main** to copy `kae relogin claude main`, and the
icon's tooltip and menu add a line. kae changes nothing back; see
[Claude login of another account](../docs/CLI.md#claude-login-of-another-account).
These settings persist across restarts.

The All filter shows the registered account count. Scroll the Overview to see
the remaining accounts in tool and account-name order. The count beside each
tool reflects the current search. Choose **Accounts** in the command palette to
open Management's account table on the selected account's row. An account's
details give its name room and group its authentication actions and status icons.
In Management, settings are grouped by purpose. Compact actions sit beside
their setting when there is room. In smaller windows or at larger text sizes,
actions can move below the label and status. Hover over an icon for its action name.
On macOS, the window controls sit in the header above the sidebar and content.
Drag the free space in the header to move the window.
Open **Credential check evidence and time** for exact status and timestamps. Global
switching has its own panel beside them at wider sizes and below them in a narrow
layout or with larger text. Review the switch plan to see its impact before
applying it.

The overview puts the account name above its quota meters. Hover to read the
full name when it is shortened. Select an account to open a card at the
bottom while keeping overview rows in place. Compare remaining quota, resets,
and available estimates by period. The cards stack when space is tight.
A row shows a short expiry date
when available, as **Expiring 11/19**. A login that needs action is named in
words on the name line, such as **Re-login needed**. Its tooltip
gives the full estimate. Details start with quota and account actions. Open the
supporting information for the reading source, age and saved credential status.
The detail header offers **Switch options** when available. Click outside the
card or press Escape to dismiss it and restore focus to the selected account.
For a Codex quota record with a timestamp, details show when it was recorded.
The timestamp's tooltip also shows when the file was updated.
The refresh icon sits beside the filters and stays in place while the overview
loads. Hover over it for the reading source, collection state,
progress or the reason a refresh failed. Switch icons stay in place and are
disabled until a usable account reading is available. Account details open with
any limit warning, then one card per window (remaining capacity, a small trend chart,
the reset, and the limit estimate when there is one), **Reset period** (its accessible name is History (reset period)), **Forecast**
and **Reading and authentication**. Two windows sit side by side at standard text size and a
wide window, and the large reset-period chart follows directly under the cards. The
reading's time, source and age open **Reading and authentication**. Body text writes times in a short form, and the exact times are in tooltips and accessibility descriptions, in Management as well: the saved login deadline and check time, the previous windows and remembered periods in **Reading and authentication**. [CLI connection and collection](#cli-connection-and-collection)
describes the update and estimate information available in each mode.
As source updates add, remove or resize
rows above the viewport, the list keeps its place by a surviving row's identity.
Eligible live rows have a separate **Switch** icon that can apply the switch
directly, including a managed daemon restart for shared Codex. To review
first, use **Switch options** in the account detail or
**Review switch** in the palette. Hover over Switch or Re-login to see the
named action and account. Use Left and Right within the toolbar to move between
**Sessions**, **Settings** and **Hide**. The command palette sits beside
the refresh controls with its keyboard shortcut. The palette's
**Project** command opens the directory bindings tab. The window also shows recorded
global selection, tool places and kae locations. Local management metadata loads in the relevant views. Session
connections have explicit controls. Demo authentication and management
examples stay labelled synthetic.

Click outside the panel, press Escape in the list, or use Hide to dismiss it;
the app stays resident. Right-click the icon for Open and Quit (the standard
tray menu on Linux). `--window` opens an ordinary preview window instead; closing
the last preview window exits unless a switch is in flight (see below). If tray
creation fails, the app opens that preview. The shell's locale override and
the System, Light and Dark selection apply to the current launch. The macOS
menu-bar app saves the window background and menu-bar quota preferences.
The collection choice described below is saved separately. No login item is installed.

To open the existing menu-bar panel from the keyboard, launch with
`--shortcut 'CmdOrCtrl+Shift+Space'` or another free combination. The shortcut
is opt-in for that launch. On macOS, the app reserves the configured keys
exclusively and reports registration conflicts. The tray remains usable if
registration fails.
Settings shows the registration or key assignment status when `--shortcut`
is supplied.
If the panel has a current Codex approval or input wait count, the shortcut can
focus the count. Press Enter or Space to open the existing observations.

### Keep macOS awake for a test session

Use [Apple's `caffeinate`][awake-caffeinate] for the duration of a test session:

```sh
caffeinate -diu -t 3600   # live menu-bar checks: keep the display and Mac awake for one hour
caffeinate -i -t 28800    # background CLI and UI tests: keep only the Mac awake for eight hours
```

The assertions are released when `caffeinate` exits, including after Ctrl+C.
Use the first command with an unlocked desktop. The second lets the display
sleep, so use it only for tests that do not need the live screen.

テスト中に Mac をスリープさせないには [Apple の `caffeinate`][awake-caffeinate] を使います。
メニューバーの実画面を確認するときは、ロックを解除して `caffeinate -diu -t 3600`（画面と Mac を 1 時間起こしておく）を実行します。
実画面が要らない CLI や表示のテストでは `caffeinate -i -t 28800`（Mac だけを 8 時間起こしておき、画面は消灯できる）を使います。
`caffeinate` が終わると、Ctrl+C で止めた場合も含めて設定は解除されます。

[awake-caffeinate]: https://github.com/apple-oss-distributions/PowerManagement/blob/main/caffeinate/caffeinate.8

## Stage a release bundle

To stage a release-shaped app for packaging checks, pass a release version and
the already signed macOS CLI:

```sh
bash native/index/build.sh --release X.Y.Z /absolute/new-output-directory /absolute/kae
```

This mode copies the signed Apple Silicon CLI bytes unchanged. MyGo stamps
`X.Y.Z` as the bundle version. The build writes no local install or XDG and
mise settings keys, and the app must pass
`native/index/verify-bundle.sh --public X.Y.Z` against the given CLI. The
result is ad-hoc signed and is not a release: it has no Developer ID,
notarization or installation. Without `--release`, the build is unchanged.
Check the staged app against the verified CLI archive with
[Desktop app pairing](../docs/DISTRIBUTION-VERIFY.md#desktop-app-pairing).

Apple Silicon 向けの配布物を確認するときは、上のようにリリースの版と
署名済み arm64 CLI を渡します。CLI はそのまま同梱します。
アプリの版は MyGo が `X.Y.Z` に設定します。ローカル導入用の印や XDG・mise の
設定は書き込まず、渡した CLI と `verify-bundle.sh --public X.Y.Z` で照合できる必要があります。
出力はアドホック署名で、リリースではありません（Developer ID・公証・導入は含みません）。
`--release` を付けないビルドは変わりません。

Once the app is signed, package it from the repository root:

```sh
go run ./scripts/releaseverify --desktop-stage vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/kagikae.app /absolute/existing-staging-directory
```

The command zips the app with `ditto`, extracts that ZIP privately and runs
the same pairing check on the extracted tree. Only on success does it place
`kagikae-X.Y.Z.zip` in the existing private staging directory, without
replacing an entry of that name; its JSON reports the ZIP's SHA-256. The ZIP
is staging for publication, not a published release. A notarized app changes
when its ticket is stapled; stage the stapled app again into another staging
directory. [Desktop ZIP staging](../docs/DISTRIBUTION-VERIFY.md#desktop-zip-staging)
states the directory prerequisites and cleanup.

To run this build and the commands below on one ad-hoc signed build of the
checkout, without a Developer ID, use `mise run desktop-rehearsal -- /absolute/new-output-directory`
([Desktop release rehearsal](../docs/DISTRIBUTION-VERIFY.md#desktop-release-rehearsal)).

Save, unchanged, the JSON of the successful run that staged the exact ZIP to be
published; after stapling, that is the run that re-staged the stapled app.
Pass it to compose the version-pinned mise declaration:

```sh
go run ./scripts/releaseverify --desktop-declaration /absolute/desktop-stage-result.json /absolute/existing-staging-directory
```

It writes `kagikae-desktop-X.Y.Z.toml` into the staging directory given as the
second argument, which need not hold the ZIP. Do not let mise read the file, by
any command, before its SHA-256 matches an independently authenticated digest;
[Desktop mise declaration](../docs/DISTRIBUTION-VERIFY.md#desktop-mise-declaration)
states what it holds and checks.

Save that run's JSON unchanged too, and pack the declaration with its
installer:

```sh
go run ./scripts/releaseverify --desktop-launcher /absolute/desktop-declaration-result.json /absolute/staging-directory-with-the-declaration
```

It writes `kagikae-desktop_X.Y.Z_darwin_arm64.tar.gz` beside the declaration.
The archive holds `kagikae-desktop-install` and the declaration whose SHA-256
that installer pins. It is unsigned staging output for the Packslip project
`github.com/webkaz-labs/kagikae/desktop`;
[Desktop launcher](../docs/DISTRIBUTION-VERIFY.md#desktop-launcher) states what
the installer runs.

署名済みのアプリは、上の `--desktop-stage` で ZIP にします。`ditto` で作った ZIP を
非公開の場所に展開し、展開した中身が同じペア照合に通ったときだけ、
既存の非公開の置き場に `kagikae-X.Y.Z.zip` を置きます。
同じ名前が既にあれば置き換えずに断ります。JSON に ZIP の SHA-256 が出ます。公開前の置き場で、
リリースそのものではありません。
公証のチケットを staple するとアプリの中身が変わるので、
staple 後のアプリを別の置き場へもう一度 stage します。置き場の前提と片付けは
[Desktop ZIP staging](../docs/DISTRIBUTION-VERIFY.md#desktop-zip-staging) にあります。

チェックアウトから Developer ID を使わずアドホック署名で 1 回ビルドし、このビルドと以下のコマンドを通しで
試すときは `mise run desktop-rehearsal -- /absolute/new-output-directory` を使います
（[Desktop release rehearsal](../docs/DISTRIBUTION-VERIFY.md#desktop-release-rehearsal)）。

公開する ZIP そのものを stage した成功時の JSON を、そのまま保存します。
staple した場合は、staple 後のアプリをもう一度 stage したときの JSON です。
これを `--desktop-declaration` に渡すと、版を固定した mise の宣言
`kagikae-desktop-X.Y.Z.toml` を、2 番目の引数で指定した置き場に書きます。
この置き場に ZIP がある必要はありません。
独立に認証した SHA-256 と一致するまで、どの mise コマンドにもこの宣言を読ませないでください。
中身と照合内容は
[Desktop mise declaration](../docs/DISTRIBUTION-VERIFY.md#desktop-mise-declaration) にあります。

その実行の JSON もそのまま保存し、上の `--desktop-launcher` で宣言と導入スクリプトをまとめます。
宣言のある置き場に `kagikae-desktop_X.Y.Z_darwin_arm64.tar.gz` を書きます。
中身は `kagikae-desktop-install` と、その SHA-256 をスクリプトが固定している宣言です。
Packslip のプロジェクト `github.com/webkaz-labs/kagikae/desktop` 用の未署名の staging 出力です。
スクリプトが実行する内容は
[Desktop launcher](../docs/DISTRIBUTION-VERIFY.md#desktop-launcher) にあります。

## Existing Codex sessions

### Saved records from a local Codex chat link

On macOS, the indexed bundle shows **Codex chat link** in Management → Existing
sessions → Codex on ordinary interactive launches. Copy a local ChatGPT Codex
chat link with ⌘⌥L, paste the `codex://threads/…` link, and choose
**Open saved records**. This opens the selected chat's bounded operation
timeline from the default Codex home. For a locally saved CLI thread in the
same index, use `codex://threads/<exact-thread-id>`. The selector requires a
matching non-archived record and a readable, owned, nonempty SQLite database,
WAL and SHM. Use **Back to sessions** to close the timeline and return to the
cleared input field.

macOS の索引付きビルドを通常起動すると、管理 → 起動済みセッション → Codex に
「Codex チャットのリンク」が出ます。ChatGPT の Codex
チャットで ⌘⌥L を押し、`codex://threads/…` のローカルリンクを貼り付けて
「保存記録を開く」を選びます。同じ索引に保存された CLI のスレッドも、正確な
スレッド ID を使った `codex://threads/<thread-id>` で開けます。既定の Codex
保存先に、自分が所有して読み取れる空でない SQLite DB・WAL・SHM と、
アーカイブされていない一致する記録が必要です。「セッション一覧に戻る」で
記録を閉じ、空の入力欄に戻ります。

### Running sessions

The overview's **Sessions** action opens the management **Existing sessions** page. It carries
the Claude or Codex filter when one is selected. **Return to overview** restores
the previous filter and account view. Navigation does not request session data.

In Codex management, an in-memory source selector defaults to the managed
server on each launch. Selecting a source performs no read. The separate manual
session action runs `kae sessions codex --json` for the managed source. It observes
only the existing real-home managed server; it does not start a server or resume/send input to a thread. Initialization
can cause Codex-side network access and stored-login reload/refresh, as the notice
before the action explains. **Scope and connection** below the results explains the
full scope of the selected source; the two points that change how to read the
list (it is not filtered by account or project, and each session's login is
unknown) stay visible above it. Opening windows, ordinary management reads and quota
collection do not request sessions. The supplied CLI must support this command.
After the first managed observation, open **Source: Real-home managed server (change or refresh)** to change the source or read again. A completed observation retains its
original validity when you reopen the window, including when there were no waits. The observation time, coverage
and refresh errors stay visible when the options are closed.
On macOS, when the managed source is unavailable, a verified launch from Codex also
offers **Current Codex records**. Open it to view the launching session's saved
activity, and use **Back to sessions** or Escape to return to the same action.
When a fresh managed row is the app's launching thread and its saved records
use the default Codex home, use the activity icon beside the row or **Open saved
activity** in its detail. Back from the timeline opens the matching session
detail. The timeline keeps the managed observation visible as separate context.
When the managed list has multiple observations, filter them by reported
working directory or thread ID. Command+F (Ctrl+F on Windows and Linux) focuses
the search field while it is visible. Searching uses the rows already loaded.
Within a managed session's subagent list, the reported work directory name
leads each row when available. A short thread ID helps distinguish subagents
in the same directory. Open the row for the full thread ID and work path.

Choose **Herdr caller pane** for the separate fixed
`kae sessions codex --source herdr --json` read. This source uses only genuine
caller context inherited when a new executable starts directly from the exact
Herdr Codex task. The expected session ID is captured at launch; the returned
reference must match it. A normal desktop launch may show caller context
unavailable. A resident app cannot acquire another pane's context, and account
or project choices do not change it. The CLI validates the full caller context
and socket; missing context makes no request. No pane discovery or fallback is
provided. Switching sources cancels pending reads and clears previous rows.

Herdr rows show the supplied session reference and Herdr-reported status,
working directory and observation time. `working` is not verified Codex runtime
activity, `done` does not prove task completion, and `blocked` does not identify
an approval. This explicit manual read does not provide automatic monitoring.

The managed section distinguishes thread and session-tree IDs and shows status, working
directory and observation time. Actual login remains unknown; recorded account
selection is separate. An empty available server, a partial result and a failed
request are different. A previous reading retained after failure of the same
source keeps its time and is marked stale. These observations stay in memory and do not feed forecasts.
The interface cannot inventory other terminal or embedded desktop servers.

Open a row from either Codex source to see its working location, source, observed
state, timestamp and full identifiers in the same window. Observation times use
a short local format, with the full local date and time in the tooltip and
accessibility description. Back or Escape returns
to the row. On macOS, a validated Herdr row matching the app's launching Codex
session offers a separate saved-work action beside the row and in its detail.
Both open that caller's records in the same window. The Herdr status stays visible if the saved file
cannot be verified. Back and Escape return one level at a time, from a saved
record's details to the activity list, then to the session detail. The separate current-caller
action is also available from the overview.

## CLI connection and collection

Codex account details show readings attributed by overview collection. To
check the Codex login selected by your shell once, use [`kae quota codex`](../docs/CLI.md#kae-quota-semantics).

Codex のアカウント詳細には、概要で取得した、そのアカウントの利用枠を表示します。
シェルで選択されている Codex のログイン先の利用枠を1回取得するには、
[`kae quota codex`](../docs/CLI.md#kae-quota-semantics) を使います。

In All or Claude, the Claude group heading offers the default-login quota
action when the selected account has a missing or stale period or the selection
is unknown. With no Claude accounts in view, the action appears on its own.
It checks the default Claude Code login once.
It shows the receipt separately from registered accounts and estimates. Claude
Code manages its login and may renew it. Local-only launches omit this action.
On failure, the overview shows the stage when the CLI reports a recognized
reason. Otherwise it shows a general failure message. A failed retry keeps
the previous reading and its receipt time visible.

「すべて」または「Claude」の一覧で、選択中のアカウントに未取得・古い利用枠があるか、
選択先が不明なときは、Claude の見出しから標準ログインの利用枠を1回取得できます。
Claude のアカウント行が表示されていない場合は、専用の項目に操作が出ます。
結果は登録済みアカウントや予測と分けて表示します。Claude Code が認証を更新する場合が
あります。取得に失敗した場合、対応する理由を CLI が返せば失敗した段階を表示します。
理由を特定できないときは取得に失敗したことを表示します。再試行が失敗しても、前回の記録と
取得時刻を残します。端末内の記録のみで起動した場合、この操作は表示しません。

For an account and usage overview in a development build, use a CLI built from
the same checkout as the app:

```sh
go run . --kae-binary /absolute/path/to/kae
```

With this explicit binary, collection starts after the desktop is ready unless
previously stopped in settings. By default the app owns one
`kae quota watch --include-local-usage --json --refresh-stdin` child. Its initial saved-reading
baseline precedes provider requests; completed ticks follow the CLI cadence,
including while the panel is hidden or the management window is closed. The
connected app starts with an empty pending overview and displays readings without
a button press. A failed first read and a successful empty inventory are distinct;
neither uses synthetic accounts. A development launch with no CLI path, or an
offline render, uses synthetic data and leaves the collection preference alone.

The first connected overview offers **Automatic login renewal** if the CLI
supports it and the choice is still pending. **Enable automatic renewal** lets
kae renew eligible managed Codex logins near expiry through a user background
watcher that can continue after the app quits. **Keep off** saves a decline.
Settings shows whether renewal is on and whether the watcher is running.
You can change the shared CLI setting there after making the initial choice.
If renewal is on and the watcher is stopped, choose **Start background watcher**.
With a CLI that supports scheduled Claude renewal, the overview reads the
separate Claude choice when shown, even if the window opens in the background.
The Claude-only prompt explains that the job renews eligible managed Claude
logins near expiry and can run after the app quits. If both choices are pending,
the overview shows a shared note about background renewal.
After the initial choice, the Settings icon's tooltip in the overview carries
the Claude renewal status. Settings shows **Scheduled** between passes and offers **Register scheduled
job** if registration is missing. When the CLI reports that Claude renewal is
off with cleanup pending, Settings shows **Off** and **Retry turning off**,
including on the first read after launch. If a pass is in progress, retry when
it finishes. If job ownership is uncertain, verify it before retrying removal.
Enable becomes available after a successful retry.
While renewal is on, Settings says in one sentence what each job does. If an
update moved or removed the kae, Codex or Claude executable a job was enabled
with, Settings shows that job as on but stopped, with the reason and the
commands that resume it: `kae relogin --automatic enable` for Codex (or
**Start background watcher**), and `kae relogin --automatic disable claude`
followed by `kae relogin --automatic enable claude` for Claude (or **Turn off
automatic renewal**, then enable). Below each status, Settings lists the job's
last check of every account: its name, result and time, and for Claude the
login deadline.
When a job stopped, waits for approval in Chrome, or found an account that
needs re-login, the menu bar icon's tooltip and its menu add one line each,
with the command that fixes it (for a Claude account, `kae relogin claude
<account>`). There is no macOS notification.
Per-account re-login deadlines stay in account details.
See [Automatic login maintenance](../docs/CLI.md#automatic-login-maintenance).

With a compatible CLI, the info icon in the Claude group opens the latest
**Shared usage record** when there are visible Claude account rows. The tooltip
explains that the shared file lacks an account label. The overview omits the
disclosure for identical local readings or when the selected shared account has
fresh provider readings for all the periods in the file. The disclosure stays
available if the file can show an additional period.
The limit outlook can show the shared record separately. Its reset time
remains visible when available.
On macOS and Linux, open **Claude quota via statusline** in Settings to copy
a `statusLine` snippet for the connected CLI. Merge it into Claude Code's `settings.json`
for the intended config directory. If you already use a statusline, combine
the commands. See [Claude statusline input](../docs/CLI.md#claude-statusline-input).

Account details show measured usage as a small chart. When a live trend is
unavailable, use the saved segment and its timestamp. A single reading appears
as a dot. A saved estimate describes the pace at the observation time. With
flat usage or too few readings, the view gives the corresponding status. When
there are no live events, Outlook shows the saved trends separately; select an
account's card there to open its details, and the **Outlook** arrow or Escape
returns to the card, or to the clock when the card is gone.
For a current 5h or 7d window, account details also chart every saved reading of
that reset period, with the previous period dashed at the same elapsed time.
Choose Cumulative for usage percent or Pace for the observed rate in percentage
points per hour, and Last 24h to zoom a 7d chart. Focus the chart and use the
arrow keys, or point at it, to read one observation's time and rounded value.
"If the previous period repeats" shows when usage would reach 100%, or where the
previous readings end, if this period follows the previous one; it is not a
forecast. The chart shows it briefly, such as "Previous pace: limit 20:30–20:40";
hover or assistive technology gives the full sentence. A saved estimate for a
charted period appears under its chart instead of on a separate saved line, and
its tooltip gives the recording time. Gaps, decreases and source changes are not
joined.
`kae quota history --account <tool>/<account> --json` gives the same report.

Add `--quota-local-only` to use local records and the saved CLI cache for quota
updates. The app runs `kae quota watch --local-only --json --refresh-stdin`
and requests a new snapshot from that child on refresh after its first snapshot.
While the stream is starting, stopped or unavailable, it can use the cached-only
listing. Quota updates make no provider
requests or writes to the cache or history. The overview identifies the mode.
Settings explains estimate availability. History deletion is available in the
default mode.

Add `--quota-codex-live-file` with `--kae-binary` to opt this launch into the
existing CLI trial. You can also select **Use current Codex login (trial)** in
Settings after stopping collection, then resume collection. The choice
applies to this launch. With the trial selected, Settings distinguishes a
recorded isolated selection, no selection and an unknown state. A scheduled
request can use the selected managed Codex isolated file login after the saved
access token expires, when the user and workspace match. The CLI applies the
existing usage endpoint and cadence.
The account detail labels a new reading fetched with the current Codex login.
`--quota-local-only` and `--quota-codex-live-file` are mutually exclusive.
Manual and foreground refreshes can keep an eligible estimate at its original
response time after verifying the same selected file login locally.
If the CLI rejects the trial option, collection is unavailable and the
cached-only overview remains available. See [quota collection](../docs/SECURITY.md#quota-collection).

The normal watch can use the selected Codex account's verified shared or
global-isolated file login on a scheduled update when its saved access token
has expired. Other registered accounts with usable saved logins continue to
receive updates. Settings also offers **Use shared Codex login** to
restrict live requests to one named shared account. The full inventory remains
visible in that mode.

At readiness with collection stopped, the app reads the saved overview once.
Opening Overview or restoring it after hiding the app checks for new readings
in the background. A reviewed switch preview stays available when the selection
and target still match. Opening account details or Outlook, or returning
ordinary focus, revalidates missing or stale readings. Tooltips and account
details show the observation time, including the original receipt for verified
Claude provider replays.
A refresh-capable watch checks eligible gaps using its configured sources and
retains eligible estimates at their original times. A refresh replays the
normal watch's selected Codex file reading as cached usage. It can retry a
known reset or an incomplete Claude local reading within the existing cooldown
rules. Account details identify the source of a fallback reading. Otherwise foreground refresh uses
`kae ls account --cached-only --json`. A watch that exits, including one that
rejects the refresh flag, leaves collection unavailable and keeps the displayed
overview; the app does not start another watch command.
Refresh is bounded to 20 seconds and coalesced while running. Refresh
triggered by focus or detail navigation is throttled to one attempt per 30
seconds. Cached-only refresh reads local and
saved data without provider requests or writes. Foreground refresh keeps the
saved collection choice. A newer watch snapshot cancels an older foreground
read. Explicit demo selection stays synthetic. Management and session views
use their own reads. Returning to Overview can run the normal activation reads
for automatic-renewal status and cached account data.

Each reading keeps its original source and timestamp. For a local file, the
account details show the update time and the unknown reading time side by side.
After a reset, the row uses a reset glyph and an empty track until the next
usage measurement. This layout is the same across providers. Row details keep
previous usage with its original evidence. Account-owned Claude statusline records provide this on
startup. A weekly Claude estimate comes from the most recent recorded reset
plus one week and expires with that date. Its tooltip shows the date and time.
In the default mode the source label's help explains retained readings. The
refresh control's help describes how the selected mode updates the overview.
Select the row for its original source and full observation/reset dates. If a later projection
loses readings, a separate collapsed **Previous overview** disclosure retains at
most one in-memory record of names, usage sources, windows and original times.
These names do not establish current account identity, login or capacity.
Inventory/source changes, credential-change evidence, switching, demo selection
and clearing discard that retained display record.

In the default mode the CLI collects Claude/Codex usage with existing captured
access tokens and includes validated local/cache readings in the baseline.
Other tools can remain unavailable. The collector follows the remote cache and
backoff policy without logging in or renewing credentials. The desktop retains
the latest projection in memory. The default-mode CLI writes
`quota/history.json` under its state directory. History keeps
tool/account/window context, used percentage, client response time and reset
information, with seven-day retention applied on writes and reads. Stopping
does not run retention or delete existing history. The 16 MiB capacity bound may
prevent retaining seven full days. See [the CLI collector contract](../docs/CLI.md#kae-quota-semantics)
and [history storage](../docs/DATA-MODEL.md#quota-history).

Settings provides **Stop automatic collection** and **Resume automatic collection**.
It shows progress, results and preference warnings. Open **Collection schedule and history**
for the collection policy and estimate availability in the selected mode.
Stop signals the owned child and waits for exit.
In the default mode, **Stop and delete quota history** in those details opens a confirmation with
Cancel selected by default. Confirmed deletion
waits for the child to exit before running the fixed
`kae quota clear --yes --json`, and keeps collection stopped. A failed clear is
shown as a failure; it does not clear the separate listing usage cache. Quit also
signals and waits for the child. The runner falls back to killing only its own
child if an interrupt fails or the child does not exit within three seconds;
force termination cannot guarantee the last tick or cleanup of CLI temporary
files. It does not discover or stop a watch started elsewhere. Another writer
can make clear fail with lock contention.

The saved preference is only `{"enabled":true}` or `{"enabled":false}` at
`kagikae-quota-desktop/collection.json` under Go's `os.UserConfigDir()` (for
example, `~/Library/Application Support` on macOS or `$XDG_CONFIG_HOME` / `~/.config`
on Linux). The app writes a private directory/file using `0700`/`0600` and atomic
rename. An absent file enables collection by default; unreadable or invalid
preferences leave it stopped. A save warning means the choice may not survive
restart. Locale and appearance are not stored there. Pressing **Synthetic demo** in the Overview source choice
pauses the current watch and rejects its late results without changing the saved
choice; use Resume to collect again. Quitting alone retains the saved choice.
The Overview source choice (**CLI reading**, **Synthetic demo**) switches only when a
button is pressed, and **Read CLI** beside it retries a CLI read that failed.
When the overview shows the demo but management holds a CLI reading, **Use synthetic demo** beside the choice returns to the demo.

A CLI build needs the watch flags for the selected mode and
`ls account --cached-only --json`. Deleting history in the default mode requires
`quota clear --yes --json`. The default stream accepts baseline and complete
phases, with pending rows allowed in the baseline. The local-only stream accepts
only complete snapshots. Unsupported or invalid streams show collection unavailable.
Manual reads remain available with a CLI that supports the selected listing mode.
The stream accepts schema version 1
snapshots with the known fields and states, bounded to 1 MiB per line. Raw CLI
diagnostics are replaced with fixed errors. A stopped or unavailable collector
marks retained watch readings stale rather than claiming ongoing collection.

In the default mode, the Overview clock shows the shortest available CLI
estimate. Expand an account for estimates, such as `Limit ~1h` / `上限目安 ~1h`,
and unavailable reasons beside the relevant periods. The estimates assume the
current pace continues. The desktop ages
the CLI's ETA from each account's
client-response time, including collection time before the snapshot; it does not
calculate a second pace estimate. The CLI can seed a fresh watch from a recent,
same-generation, same-reset history chain after a successful provider response.
Numeric labels need a recent client-response observation, a matching future
reset and a positive ETA before that reset. Cache replays, unknown/future timing, a response after its
snapshot, stale/elapsed estimates and unavailable continuity supply no numeric
label. Response time is the client's receipt time, not proof of a new provider
measurement. At 100% with a known future reset, the compact account row shows
the reset weekday and time beside the recorded percentage. For current readings,
the reset tooltip and account details also show the countdown in both modes.
An elapsed ETA never changes a reading into 100%.
In the default mode, **Forecast** gives each period's estimate or the reason
there is none, and **Forecast conditions and reasons** shows the estimate's
assumptions and lists each period's unavailable reason. **Reading and
authentication** shows the recorded response time, or that it is unknown. In
the period's row, the reason is a short word or an info icon with the full text
in its tooltip. A failed,
refreshing, waiting or inactive reading, and a rejected authentication, keep
a short word such as "Reading failed" in the warning color. When a charted
period's saved estimate sits under its chart, a reason of another kind shows
nothing beside the period. With focus on the expanded disclosure, Escape closes
it first.
The clock icon opens **Quota outlook** for the current tool and account search.
When a current estimate is available, the clock in the account list shows the
shortest one. The estimate tooltip identifies the account and window and
explains the same-pace condition. Otherwise the clock shows the nearest known
reset among eligible reached windows, including local-only readings. The reset
tooltip marks recorded limits and includes the account, window, date and time.
The default mode shows reached windows with their resets and available conditional
estimates. A recent local reading at 100% with a known reset can also appear as
**100% recorded** for its account. When limits and estimates both appear,
**Next estimate** shows the shortest estimate and its window. Its tooltip
explains the same-pace condition. Select it to jump to that row.
Each row shows the time until its window resets; an estimate that falls before
the reset is marked **Limit before reset**, and a percentage from 80% is
emphasized without changing the order.
From an account's inline details, select its estimate to open the same window in
the outlook. Close the outlook to return to the estimate in the account details.
Account details show remaining capacity, the reset, and the observed usage
trend for each window. Windows at the limit come first, then windows expected
to reach it before their reset, then windows at 80% or more. When a regular estimate is unavailable, increasing
usage over a short observation period can give a rough time to the limit.
The period heading's tooltip and accessibility description give the span and endpoint
usage percentages, including at small widths or with enlarged text.
The local-only outlook shows fresh local or cached readings at 100%
when a future reset is known. A recorded reset shows its countdown and local
date, weekday and time. Empty and failed reads retain their own messages.
Select an event to open account details with its window first, outlined and
labelled **From outlook**. If that period disappears, the account details
stay open and identify the missing window. A current reached window's known
reset is prominent in the details.
If the reset is unknown, selection follows the response you opened.
The **Outlook** arrow or Escape returns to its event,
or to the clock if that event has expired or been removed.
Close the outlook with the clock or Escape. While the search field has focus,
Escape clears the query if present. When the field is empty, Escape closes the
field and focuses the search button.

Watch selection distinguishes the shared recorded account from global isolated
selection; unknown selection/mode remains unknown. Neither proves a running
session's login. The default watch projects the CLI's optional saved-credential classification
and re-login deadline independently of usage success. Missing fields replace
prior values with unknown. Older CLI streams without these fields remain
supported; update the native consumer before the producer, or update both
together, because older native builds reject unknown stream fields.

Clicking **Read CLI** or pressing **Cmd+R** runs the foreground refresh
described above: the collecting watch when it can refresh, otherwise the
cached-only listing. Listings and stream lines are limited to 1 MiB.
The account projection retains tool/account/active/usage and the CLI's snapshot
credential classification/re-login deadline. Missing classification means unknown; an absent deadline supplies no countdown.
Neither absence is a healthy-login assertion.
Hover over the account's key or open **Reading and authentication** in details
for the saved credential status, local expiry estimate and check time recorded
with the CLI result; the details give the exact times in tooltips.
Available estimates also appear as compact local dates for eligible accounts.
Details flag an unavailable expiry estimate and show the evidence available for
the shared-config login.
The clock does not reclassify a
retained credential snapshot.
In local-only mode, **Check expiry** in account details reads the saved
accounts listing and displays the selected account's verdict, deadline and
check time. Leaving the detail or losing window visibility clears the result.
For Codex, the overview shows the checked shared-config login state when a
kae-managed server is already running. Details show the saved relogin deadline
separately. Local-only mode leaves the live login unverified.

When there are eligible accounts, the key beside Refresh and the palette's
**Review re-login** open the re-login list across tool filters, ordered by need
(re-login needed, approval needed, expiring, no warning) with the state word on each row. A highlighted key shows the counts of stale and expiring saved
Claude and Codex logins and of approvals due in its tooltip and accessible name. Claude accounts
with a recorded shared-config login show the saved credential's expiry in
details. The saved expiry can trigger an alert when that account is selected
in global isolated mode. The neutral key
opens all registered Claude and Codex accounts, including unknown verdicts.
Returning from a guide restores focus and preserves the filter. Both entries
use the account list already loaded in the app.
With no CLI connected, **Try batch re-login** in Management → Account
lets you select fictional accounts from a table of their credential status and
deadline, and review approval, failure, and skip
results one account at a time. The demo stays within the window.

Each connected Claude and Codex account row has a key, regardless of the
global selection. On macOS it opens re-login beside the row. Review the login
destination, then confirm the update. The app brings the reviewed Chrome profile
forward when approval is needed. Close the panel with Escape to return to the key.
**Advanced options in Management** opens profile setup, other destinations and
terminal recovery. A highlighted key indicates an
expiry warning, a saved approval waiting to be applied or, when browser sign-in
is available, stale credentials or a rejected usage request. Other rows use a neutral key.
**Recover from the terminal** expands the instructions for shared and
directory-bound stores. For Claude it shows the one re-login command the CLI
names, `kae relogin claude <account>`, with **Copy command**, and the command
to run inside a directory bound to an older per-account store. A refresh updates the verdict in place.
On macOS, **Browser sign-in** in Management → Account also opens the guide for
the selected account. In the guide, choose **Review login destination** to check the
shared-config destination.
The sign-in action can prepare a missing dedicated Chrome profile. If the
review offers **Open dedicated Chrome**, use it to set up the profile, then
close Chrome and review the destination again. If the review cannot confirm
the profile or a first-time Claude destination, look under **Other sign-in
options** for setup. For an existing profile mapping, check the folder and its
mapping in `kae edit`.
To change the browser used next time, open **Chrome profile** under
**Credential check evidence and time** in Account or **Other sign-in options** in the re-login guide. Select an
existing Chrome profile or **Dedicated Chrome**, then save.

To set up dedicated Chrome ahead of time or verify a temporary login, open
**Other sign-in options**.
For a managed Codex shared-config login, review the destination and choose
**Update shared login**. Approve in Chrome if prompted. If the CLI saves the approval, the
guide tries applying it automatically while the same guide is open. If the
store is busy, wait for the current login update or close the Codex clients
using that store, then select **Apply saved approval**. This action uses
the saved approval without opening Chrome. While that account has an approval
to apply, its guide defers temporary verification.
After a confirmed update, the overview refreshes automatically. For Codex,
the shared login status is verified again when collection is running.
If the CLI confirms that Apply was interrupted before updating the login or
could not read the approval, **Apply saved approval** remains available when
you return to the guide. If the result is unconfirmed, check the managed login
in a terminal. The guide shows the recovery ID when available and suspends
sign-in actions for that account for the rest of the app session.
The Claude guide shows **Continue in Chrome** when the connected CLI's
read-only shared-config preview supports it for the selected account and the
Chrome profile is available or can be prepared by that action. This can include
a first managed login.
If the store is in use, close the Claude sessions using it and review it again.
Approve in Chrome to select the login for subsequent `kae run claude <account>`
shared-config launches. The guide confirms selection from the CLI's Apply
result. Older CLI previews still let you verify a temporary login.
On a Claude account's Overview row, the key is **Approve in Chrome**; Settings
also shows **Approve <account> in Chrome** for each Claude account. The key is highlighted, and the row reads
"Approval needed", when the account waits for browser approval or its last
automatic check needs a person. Its tooltip names the account and where the login
is saved. One press reviews the managed login and, when that review would offer
**Continue in Chrome**, opens the approval page in the dedicated profile, which
the CLI prepares when none is mapped; otherwise it stops at the usual review
result in the sign-in panel and says so. This includes the active account in
shared global mode. Each account is approved by its own press.
When the panel opens without a result of its own, as when the review could not
start, for the active Claude account in shared global mode its **Review login
destination** asks the CLI to review the global login unless a shared-config
approval is pending or saved. **Continue in Chrome**
appears only when that CLI preview supports Apply; the result says the login
was renewed only when the CLI verified a later deadline, and otherwise that it
was saved. When the preview cannot update the login here, or the CLI refuses
Apply with its terminal-only reason, the panel shows **Copy re-login command**,
which copies the command the CLI names for the account,
`kae relogin claude <account>`. The panel also shows it for a
matching ordinary deadline or reminder.
The Management guide shows the command directly for an ordinary reminder or
when browser re-login is unavailable. Otherwise it appears under **Other
sign-in options**. Paste it in a terminal outside bound directories after
stopping sessions that use the global login.
For the active Codex account in shared global mode, the Overview sign-in
panel also reviews the ordinary login unless a shared-config approval is
pending or saved. When the CLI review allows it, **Save approval in Chrome**
opens the reviewed profile and saves the approval for 30 minutes. If a matching
approval is already saved, for example after the app restarted, the panel shows
it with its original deadline without opening Chrome. The panel
then shows that application to the ordinary login is pending; the current
login is unchanged. **Discard saved approval** removes only that approval. If
a different approval is saved by then, the app leaves it in place and says so.
If the app could not confirm whether an approval was saved, run the displayed
discard command in a terminal before approving again.
Use **Cancel sign-in** to interrupt browser approval. Check the saved login
before retrying with **Review destination again**. Back from an Overview entry
preserves its filters. Back from a guide opened directly in Management reveals
the selected account in Overview, adjusting the filters if it was hidden.
Opening or leaving the guide adds no re-login preview or provider request.
Other running sessions have their own authentication. No account dump is
saved; upstream stderr and parse diagnostics are replaced with fixed errors.
Failures retain the previous readings and mark them stale. These reads do not
switch accounts. No notifications are provided. Display
ages/countdowns update once per minute while the panel is visible. Expired usage
windows follow the previous-period presentation above. Activation without a
refresh-capable watch uses only local and cached evidence. No reading means
unknown capacity.

The management sidebar lists Account, Profiles, Project, Companions, Existing sessions and Settings.
Select a section to open its detail pane on the right. In narrow windows the
sections appear as tabs above the detail. With a section in
focus, use the arrow keys, Home or End to change sections. Account leads with
the table of every account; choose an account in it to see its details
(quota, global switch, authentication and the projects bound to it).
Existing sessions shows the Claude and Codex session lists and reads nothing
when it opens. Project holds the shared binding inventory.
Use the refresh icon beside the directory field to read that scope again.
The palette's **Project** command opens that section. Settings holds appearance,
collection and source controls, kae locations and the chosen tool's
directories. Refresh kae locations from the icon beside that group. The
overview Settings button opens Settings and focuses its settings control.
Connected Project and Settings views load their shared inventories automatically.
Tool places load in Settings after you select an absolute project directory in
Project. Returning to a section or restoring management rechecks its data.
Cmd+R requests a refresh of the current section. The Account page and re-login
list recheck the account inventory and
saved authentication from local records, including while collection is stopped.
These metadata reads use the fixed
`kae ls account --cached-only --json`, `kae ls pin --json`,
`kae ls <tool> --places-only --json`, and `kae ls kae --json` reports.
Choose an absolute project directory before resolving
its tool places; the subprocess uses that directory, not the desktop's cwd.
Hover over the project field or move keyboard focus to it for path guidance.
The bound directories are always listed as a table of project, account, mode and
store under their count; each row leads with its project path on a line of its
own and has a **Select** action. Demo
shows its synthetic bindings in the same table without actions. A binding with no
store says so in words: the CLI's record shows a muted **No recorded store**, and a
demo binding shows **No store** in the warning color. At narrow widths or with larger text the rows stack as
cards, with the Account, Mode and Store titles beside their values when there is
room. Directory selection buttons include the full path in their accessible
names, and binding modes follow the language of the UI.
The Project tab also shows the selected path's exact binding above the table, or
whether the available reading has no matching entry. While its first reading is
in progress, it says so.
Select a bound account to open its status when that account is loaded.
**Back to Project** returns to the binding.
Choosing a directory returns focus to the project field and starts a scoped read. For a typed path, press Enter or leave the field to confirm it.
**Choose folder** beside the field picks the directory in the system's folder dialog instead.
A folder with no binding of its own shows, for Claude and Codex, whether a newly started tool
uses the binding of a folder above or the global selection. The account is named for a binding and for an isolated global selection.
**Go to main-app**, named after the folder above, selects that folder.
If the chosen path is another spelling of a bound folder, the field changes to the recorded path.
**Bind this folder** binds a folder with no binding of its own: choose a profile and
**Shared** or **Isolated** (Shared is selected first), then **Check** shows what
[`kae pin --dry-run --json -s|-i <profile>`](../docs/CLI.md#kae-pin---dry-run---json--s-i-profile)
plans: the binding above, per tool whether it is replaced or stays on that binding, the
companion variables the binding above keeps setting and the Git exclusion; the paths kae writes
open under **Details: what kae writes**. A folder chosen under another spelling gets a line with
the path kae records it at. Paths under your home, in that list, the Git exclusion and that line,
are shown as `~/…`.
**Bind** applies that reviewed plan and the page reads the bindings again; the folder is
shown as **Bound** once that reading lists it. Open sessions keep their environment, and
mise may ask for `mise trust` in the folder. A kae too old for the preview is named as
needing an update.
Existing results keep their original scope while the new reading is pending.
With an exact binding and loaded accounts, choose a tool and account in Project
and press **Preview project rebind**. The preview uses
[`kae pin --dry-run --json <tool> <account>`](../docs/CLI.md#kae-pin---dry-run---json-tool-account)
and shows the planned bindings and companion variable names. The action is
read-only. Close the preview with its close icon or Escape to keep your selection
and return focus to **Preview project rebind**. The preview clears when the scope or a recorded global account used
by the plan changes, when bindings are reread or when management is dismissed.
**Apply project rebind** uses the reviewed plan in that exact directory and
requires a CLI with guarded rebind support. The status stays with that project
if you hide the window. After Apply, **Reread project binding** compares the
selected project's recorded account and mode with those from the Apply result.
After an unknown result, reread to see whether the recorded binding matches
the request while the Apply outcome remains unconfirmed. After a refusal or an
unknown result, reread before reviewing another change.
Expand **Locations and reading time** or the configuration location in Settings to select
and copy a path. Copy uses the displayed path;
it does not reread files or change settings.
The CLI owns binding resolution and path discovery. Kae locations are directories,
not configuration values or an inferred exact settings file. The places projection
requires a CLI build supporting `--places-only`; an older CLI can still supply the
account view while unsupported management reads are unavailable.

Read requests are bounded to 20 seconds and 1 MiB per report. Successful groups
remain visible when another is unavailable; partial warnings and retained results
are marked with their source/context/time. Raw diagnostics are not displayed or
saved. Changing account/project or closing a view cannot relabel a late result as
another context. Settings values, subagent definitions,
history charts and ACP connections are outside
this app.

### Explicit global account switch

The switch icon at the start of the row applies the target in the current
known global environment. If the global selection is unknown, that icon opens
a review. Shared Codex switches wait for running turns. Managed-daemon terminals
can reconnect to the same conversation. An open ChatGPT app prompts for confirmation before
it quits and reopens. Open Switch options from the account details to choose
a different environment or restart policy. A review applies only a matching
successful plan. Back before Apply restores the list position and source control.
During execution, Back returns to the list. The overview keeps the original
target, environment, restart policy and reported outcome together, including
after hiding and reopening. When the CLI reports a failed, pending or unverified
restart, **Check restart** appears beside the credential result. Open the result
for the client's specific status. The result details also show open-session
adoption: one row per conversation, waiting for the next request, handled with
the new login, still on the previous login, or unknown. Claude rows need the
opt-in statusline bridge; Codex rows appear after a manual session refresh.
Watch refresh and a current CLI both confirm the
recorded global environment. With collection stopped, **Read CLI state** uses
local and cached data. If that listing succeeds without the global selection
field, it shows the recorded shared account and leaves the global mode unknown.
Select the result row to open its details. The explicit state check reports
whether the recorded account and mode match the switch target and identifies a
different selection. An incomplete or ambiguous record stays unverified.
The folder shortcut opens the selected
project's exact binding record or the list of bound directories when no project
is selected. Use the Project tab's explicit
read to obtain an inventory. Returning restores focus to the result's shortcut.
Project shows a matching selected binding above the bindings table.
Management → Profiles lists each profile with its accounts and marks the default.
**New profile**, **Change**, **Make default** / **Clear default** and **Delete**
open a review of what `kae profile` would do before its button (**Create**,
**Apply changes**, **Delete** and so on): the accounts that change, the projects
bound to the profile with the `kae pin` that re-binds each in its mode (they keep
the accounts they were bound with until it runs there, or stay bound to a deleted
profile), the companion settings a deletion removes, and whether the default is
cleared. Apply checks again and returns to the review, applying nothing, when the
change no longer does what was reviewed. Changes need a connected CLI recent
enough to have `kae profile list`, and an older one is named as needing an
update; the demo shows fictional profiles without actions.
Management → Companions shows, for every bound folder, the git name and email and
the gh login that take effect there, each with its source: **kae companion**, **Not
kae** (another mise config, your git config, gh's own login) or **Not set**, and what
the binding sets (**Bound**) when something else overrides it. Reading runs each
bound folder's mise configs, so the page reads `kae companion show --json` only when
you press **Read**, its reread action or Cmd+R, and it changes nothing;
**Details: sources** names the variable and file behind each value. A folder where
mise does not trust kae's config says so beside its name.
Management → Account leads with a table of all loaded accounts (account,
login state in its Overview row's words, filled in from the CLI's saved-credential judgment where the row says nothing such as a Codex saved credential, deadline, global selection).
Choose an account in the table to open its details: beside the table in a wide
window, or in place of the table in a narrow window or with larger text, where
**Back to account list** or Escape returns to the row. Narrow windows stack the
rows as cards. Each row also offers the Overview row's switch action, where the
Overview row offers it, and the re-login guide. The account chosen in Management
and the one chosen in Overview are the same: opening Management shows the
Overview selection, and an account chosen in the table becomes the Overview
selection at once (not while a switch or another operation runs); if Overview's
filter hides it, Overview shows All. A switch that
needs its review brings Overview forward on that review from the Account page;
on another page, **Review in Overview** at the top shows it. The details show the account's state as an icon with its word, the
tool's recorded global selection, the current quota windows with an action to
open history and forecasts in Overview, the switch controls, authentication and
the projects already read that bind the account. The re-login guide
leads with the table's word for the account.
Management retains the advanced switch
controls. Demo accounts cannot be used. The table uses the already-loaded
live inventory; choosing an account selects it in Management and Overview and
invalidates its switch preview, and leaves the session list and its tool in
place. It does not fetch data or apply a switch.
Recorded global selection remains separate. This native slice also refuses account
names starting with `-` (including `-`, `--`, `--config` and `--yes`) before any
switch request, even when present in the inventory, and labels them unavailable for
switching. The switch section identifies the tool, account, global scope and
selected environment. Shared replaces real-home credentials and removes that
tool's global isolation setting. Isolated configures an account-specific home.
Outside a bound directory, start a new client from the next prompt in a
mise-enabled terminal. Directory bindings stay in place, and running sessions
can keep their original account.
The CLI owns the credential-store work in both modes.

The explicit review defaults to leaving clients running. Safety flags precede
the validated target. The default preview uses
`kae use -s --json --dry-run --no-restart <tool> <account>`; the separate Apply
uses the same target and policy without `--dry-run`. The managed-restart choice
is available for Codex and replaces `--no-restart` with `--yes`: this allows the CLI's managed codex daemon
restart and, where applicable, ChatGPT quit/relaunch, potentially interrupting work.
Both switch screens show the possible impact on Codex and ChatGPT when restart is allowed.
In the Overview review, a confirmed plan shows those interruptions as a short band,
the resident processes as a table (target, current state, plan) and the long restart explanation in the plan details.
For shared Codex with restart allowed, Apply waits for active turns on the
verified global daemon and checks again before writing credentials. If the final
check finds active work or Kae cannot verify the daemon's turn status, Apply
reports that the switch stopped. Leave the current terminal open and retry after
its work finishes. The check covers sessions on the global daemon. Terminal-local
managed servers and direct `codex --no-daemon` sessions are outside its scope.
Claude shows that CLI-managed restart does not apply and always uses
`--no-restart`; a prior Codex choice does not carry into its operation.
A Claude account without a managed login stops the preview and Apply with
`managed_login_required`, and the switch screen names
`kae relogin claude <account>` with the target account's name.
For isolated, select the environment in the review and preview again. The command
uses `-i` and `--no-restart`; `.` and `..` are unavailable as isolated account names.
Target, environment, and restart policy changes require another preview. A preview
is advisory, not a reservation or a complete-preflight guarantee.

Apply pauses the app-owned watch, waits for child exit, then invokes the CLI.
The saved collection preference stays unchanged. Reads, source changes, collection
controls and further switch requests are blocked through that drain and execution.
Late readings from the old generation are discarded. After any terminal outcome,
collection resumes once in the selected mode if enabled and the app remains open.
The default mode can resume an eligible forecast chain from history.
Independently started watchers are outside this scope.

Apply runs once at a time and survives closing/hiding a view or changing the
inspected account. Switching to Demo is disabled while it runs. Ordinary Quit
is blocked during execution and opens management status; quit again after
completion. OS session ending cannot be prevented. Apply has no read-only 20-second deadline. Output remains capped at
1 MiB, with stderr retained only as notice presence. A nonzero exit, external
timeout or an interrupted/unreadable execution report does not establish that nothing changed;
there is no automatic retry. Check the CLI state before deciding the next action.

Credential application and resident-client outcomes are shown separately; a
restart failure does not erase reported credential success, nor does success mean
every session changed. The running operation and its results retain their original target and policy,
even when another account is inspected.
Selection, global mode and authentication become unknown; usage stays stale
without a numerical estimate until a new observation. The app rechecks the
recorded selection and mode through the watch or, when collection is off or
fails to restart, the cached CLI listing.
The default watch and **Read CLI** can provide the saved-credential
classification. Tests and synthetic renders use fixture accounts for switching
and restarts.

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
by [../scripts/smoke-env.sh](../scripts/smoke-env.sh).

### Open the ChatGPT apps

On macOS, the speech bubble beside a codex account opens that account's own ChatGPT app, and
**Shared ChatGPT** in the codex heading opens the one that goes with account switching. A press
on an open app brings it to the front; a window that is closed or minimized to the Dock can
stay hidden then. Closing the window does not quit the app: hover over an open app's control to see
that **⌘Q in ChatGPT** quits it completely. **(unconfirmed)** means that kae cannot tell which account the shared app
uses. If the app was open before kae changed the Codex login, quit it and press again. The other cases are in [docs/CLI.md](../docs/CLI.md#list-and-remove), and the commands,
the limits and how to delete an app in its [kae app section](../docs/CLI.md#kae-app-semantics).

### Drive the demo with MyGo Automation

On macOS, build both test executables from this module so they use the same MyGo
version. The `e2e` build tag enables Automation in a developer build.

```sh
qa_dir=$(mktemp -d /tmp/kagikae-ui.XXXXXXXX)
go build -mod=readonly -tags e2e -o "$qa_dir/kagikae" .
go build -mod=readonly -o "$qa_dir/mygo-automation" github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
mkdir "$qa_dir/home"
printf '%s\n' "$qa_dir"
env -i PATH=/usr/bin:/bin HOME="$qa_dir/home" \
  KAE_LANG=en MYGO_AUTOMATION="$qa_dir/ui.sock" "$qa_dir/kagikae" --window
```

In another terminal, set `qa_dir` to the printed directory. Connect only to
this demo socket. Use the control reference shown in the snapshot.

```sh
export MYGO_AUTOMATION_SESSION=kagikae-ui
HOME="$qa_dir/home" "$qa_dir/mygo-automation" open --socket "$qa_dir/ui.sock"
HOME="$qa_dir/home" "$qa_dir/mygo-automation" snapshot -i
```

Replace `@eN` with the **Command palette** button's reference, then open and
dismiss the palette.

```sh
HOME="$qa_dir/home" "$qa_dir/mygo-automation" press @eN --settle
HOME="$qa_dir/home" "$qa_dir/mygo-automation" key Escape --settle
```

Verify that the palette closes, then close the demo window. The Automation
client uses the app's accessibility tree.
Keep the physical menu-bar lifecycle and spoken VoiceOver in the
native acceptance checks.
[MyGo v0.11.1 Automation](https://github.com/egoist/mygo/blob/v0.11.1/docs/plugins/automation.md)

### Repeat a native visual review

1. Read [Visual hierarchy across screens](DESIGN.md#visual-hierarchy-across-screens)
   and name the issue and the affected surfaces. Capture the current result
   and the candidate with the same fixture, window size, language, text scale
   and backdrop. Record the revision and appearance alongside each capture.
2. Use the offline render examples above to compare alignment and density.
   For materials, launch the unpackaged development binary without
   `--kae-binary` or `--window`, with temporary HOME and XDG roots.
   Use the shared Go caches for the build. Open Overview and Settings.
   Change **Appearance** and **Window background** there
   and verify that the open windows update. Compare Light and Dark for
   Opaque, Frosted glass and Clear glass, and confirm that Dark glass keeps
   white text in either appearance. Use both light and dark backdrops.
   A per-window capture can omit desktop composition. Use the visible
   macOS window to judge the blur and how much of the backdrop shows through.
3. Exercise the changed surface. In Overview, compare a selected account,
   a long name and a row with missing or stale readings. Open and dismiss
   account detail, check hover and keyboard focus, and confirm that rows
   and controls stay in place. In Management, check the title, sidebar
   and grouped settings at regular and narrow widths. Include Reduce
   Transparency and Increase Contrast when changing materials or color.
   The [filter contrast test](internal/overview/appearance_test.go)
   checks the theme's text and selection colors separately from compositing.
4. Compare the captures against the stated issue and keep the smallest
   change that resolves it. Close the demo windows and quit the demo
   menu-bar instance. Run the development checks above and the
   [repository gate](../docs/VALIDATION.md#standard-suite) for code changes.

## 日本語

MyGo v0.11.1のネイティブUIを使う、独立したGoモジュールのネイティブアプリです。
外観を調整する際は、同じ架空データで変更前後を見比べ、概要と管理画面で表示の切替や
キーボード操作を確認します。手順は [ネイティブ画面の比較確認](#repeat-a-native-visual-review) にあります。

小さい実行ファイルが必要なら、このディレクトリで別のコピーを作れます。

```sh
go build -trimpath -ldflags '-s -w' -o /tmp/kagikae-quota-desktop-small .
```

シンボルテーブルとDWARFのデバッグ情報を省くため、デバッグには冒頭の通常ビルドを使います。
[限定したサイズ比較](../docs/ACCEPTANCE.md#native-executable-size-and-resident-memory-2026-11-18)は
ファイルサイズと架空の画面1枚を測ったもので、メモリ使用量や起動時間の改善を示しません。

通常起動ではメニューバーにアイコンだけを追加します。クリックすると450×620の
パネルに架空の`main`/`side`を表示します。Linuxではトレイの「概要を開く」を
使います。起動時はシステムの言語設定に従います。シェルから起動する場合は
`KAE_LANG=ja` または `KAE_LANG=en` でその起動の言語を指定できます。
設定でシステム・ライト・ダークを直接選べます。
CLI に接続して通常ウィンドウで起動した場合、最初の計測結果を待つ間に保存済みの記録を表示できます。
虫眼鏡または Command+F（Windows・Linux は Ctrl+F）で、選択中のツールのアカウント名を部分一致で検索できます。
大文字と小文字は区別しません。
概要で入力欄にフォーカスがないときに Command+K（Windows・Linux は Ctrl+K）を押すと、
見通し、セッション、アカウント切替の確認、設定などを検索できます。切替を確認中の場合は一覧に戻ってから開きます。
Enter で選択した画面を開きます。
Codexの観測で待機を確認すると、パネルに件数・観測時刻・各行の承認待ちや入力待ちを表示します。
件数を押すとセッション一覧が開き、待機中の行を選ぶとその観測の詳細が開きます。
枠線で区切ったアカウント行で、期間ごとの使用率を確認できます。Claude は5時間枠と週間枠の位置を保ち、
「—」で記録がない枠を示します。Codex は記録に含まれる利用枠を表示します。
取得した使用率の横にリセットまでの時間を表示します。100%に達した枠では時刻も表示します。
記録されたリセット時刻を過ぎた枠はリセットの印と空のバーで示し、以前の使用率は行の詳細で確認できます。
Claude の再取得で片方の枠が抜けたときも、同じ登録に照合できた前回の記録があれば、リセットの情報を表示します。
時刻がまだ先の記録には時計の印を付け、新しい計測が入ると切り替えます。
アカウントを照合できた Claude のステータスライン記録では、起動時から表示します。
Claude の週間枠では、記録されたリセットの1週間後を目安として表示し、日時をツールチップで確認できます。
行を開くと、リセット・取得時刻・予測を詳しく確認できます。ツールチップにも
リセット情報が出ます。古い記録は時計と無彩色で示し、自動更新できない場合は
状態アイコンのツールチップで理由を確認できます。有効なグローバルの
アカウントには色付きの印と読み上げラベルが付きます。共有先の記録だけを表示する場合は、
控えめなアイコンで示します。詳しく参照している行と実行中のセッションの認証は別に扱います。
ツールの見出しと絞り込みにはClaude・OpenAI・GitHub Copilot・Cursorの配布素材を使い、
ほかのツールは短い名前で表示します。出典は
[素材の案内](internal/overview/assets/README.md)を参照してください。
アプリとメニューバーには、鍵をかたどった K のロゴを使います。
macOS の「設定」にある「ウィンドウの背景」で、不透明・すりガラス・
ダークガラス・クリアガラスを選べます。選んだ背景は概要と管理画面に適用されます。
クリアガラスの色は「システム」「ライト」「ダーク」の表示設定に従います。
「メニューバーの利用枠」では、
「ロゴのみ」「グローバル」「固定」を選びます。「グローバル」ならツールを、
「固定」ならアカウントを続けて選びます。グローバルでは確認できた使用中アカウントも表示します。
上段は5時間枠、下段は7日間枠です。初期設定の「使用済み」は概要と同じ向きに伸び、
「残り」にすると、バーの長さは残量を表します。「カラー」では、現在の計測値でどちらかの枠が80%以上なら
ロゴがオレンジ、上限に達すると赤になります。×は上限到達で、「使用済み」ではバーが端まで伸びます。薄いバーは前回の記録、輪郭だけのバーは未確認です。
切替後も、切替先アカウントの保存済みの値があれば前回の記録として表示します。
値がない場合や古い場合は、手元の記録を早めに確認します。
アイコンにポインタを合わせると、アカウント、各枠の表示値と取得時刻を確認できます。
これらの設定は再起動後も引き継ぎます。
「すべて」には登録数、各ツールの見出しには絞り込み後の件数を表示します。
一覧をスクロールすると、ツール名、アカウント名の順で全件を確認できます。
コマンドパレットの「アカウント」で、選択中のアカウントの行にフォーカスした表を開きます。
管理の「プロファイル」は、各プロファイルのアカウントと既定かどうかを一覧にします。
「プロファイルを作成」「変更」「既定にする」・「既定を解除」「削除」は、実行のボタン（「作成」「変更を適用」「削除」など）の前に kae profile が行う内容の確認を開きます。
確認には、変わるアカウント、そのプロファイルで固定した作業先と、固定したときのモードで固定し直す `kae pin`（その作業先で実行するまで固定したときのアカウントのまま、削除の場合はなくなるプロファイルに固定されたまま）、削除で消える周辺ツールの設定、既定の解除の有無が出ます。
適用の前にもう一度確認し、内容が確認したときと変わっていれば何も適用せずに確認に戻ります。
変更には、`kae profile list` を持つ CLI との接続が必要で、古い CLI では更新が必要と表示します。デモでは架空のプロファイルを操作なしで表示します。
管理の「周辺ツール」は、固定したフォルダごとに実際に効く git の名前・メールと gh のログインを、設定元（「kae の周辺ツール」「kae 以外」（ほかの mise の設定、git の設定、gh 自身のログイン）「未設定」）とともに表示し、ほかが上書きしているときは固定の内容も並べます。
読むと固定した各フォルダの mise の設定を実行するので、`kae companion show --json` は「読む」、読み直し、Cmd+R を押したときだけ実行し、何も変更しません。「詳細: 設定元」で各値の変数とファイルを確認できます。mise が kae の設定を信頼していないフォルダは、名前の横にそう表示します。
管理の「アカウント」は、読み込み済みの全アカウントの表（アカウント・概要の行の語を使い、行が語を出さない Codex の保存済み認証などは CLI の判断で補った認証の状態・期限・全体での選択）から始まります。
表でアカウントを選ぶと詳細を開きます。幅が広いときは表の右に、狭いときや文字が大きいときは表の代わりに開き、
「アカウント一覧に戻る」または Escape で元の行に戻ります。幅が狭いときは行をカードに積みます。
各行には概要の行と同じ切替操作（概要の行に出る場合）と再ログイン案内があります。
管理画面と概要は選択中のアカウントを共有します。管理画面を開くと概要で選んだアカウントを表示し、
表で選んだアカウントはその場で概要でも選択されます（切替などの操作中は選べません）。概要の絞り込みで隠れる場合は「すべて」に戻します。
アカウントを選んでも、切替の計画が取り消されるだけで、データの取得や切替は行わず、セッション一覧とそのツールはそのまま残ります。
行の切替で確認が必要なときは、「アカウント」を表示していれば概要が前に出て確認を開きます。ほかのページでは上端の「概要で確認」から開けます。
詳細は名前・表と同じ認証の語・全体の選択の記録から始まり、利用枠（いまの期間の棒と、概要で履歴と予測を開く操作）、
「claude / side を全体に切り替える」、「認証と再ログイン」、「このアカウントを固定した作業先」が続きます。
各状態はアイコンと語で示し、再ログイン案内の先頭には表と同じ語を表示します。
管理画面の設定は用途ごとにまとまっています。余裕があれば操作アイコンは項目の右に並び、名前はツールチップで確認できます。
幅が狭いときや文字が大きいときは、操作が項目名と状態の下に並びます。
正確な状態や確認時刻は「認証の確認の根拠と時刻」にあります。
切替の計画で適用前に影響範囲を確認できます。

一覧では利用枠の上に名前を表示し、省略された名前はツールチップで確認できます。
アカウントを選ぶと、一覧の行を動かさずに下部に詳細カードが開きます。期間ごとに残量・リセット・取得できた予測を確認できます。
幅が狭いときは期間のカードが縦に並びます。期限目安のある行には短い日付を出し、
ツールチップで日時を確認できます。詳細には利用枠とアカウント操作をまとめ、
取得元・記録の経過・保存済み認証は必要なときに開いて確認できます。
Codex の利用枠に時刻の記録があれば「記録時刻」を表示し、そのツールチップで
ファイル更新時刻も確認できます。記録時刻がない場合は「ファイル更新」と「取得時刻不明」を表示します。
通常モードでは予測の条件も表示します。詳細の見出しには、利用できるときに「切替オプション」が出ます。
カードの外側をクリックするか Escape を押すと閉じ、元の行にフォーカスが戻ります。
取得結果の更新で画面より上の行が追加・削除されたり高さが変わっても、位置の基準となる行が
残る場合は、その行を目印にスクロール位置を保ちます。
対象の行には「切替」と「再ログイン」のアイコンがあり、カーソルを合わせると操作名と対象が出ます。
行頭の「切替」はそのまま切り替える場合があり、共有環境の Codex では管理デーモンが再起動することがあります。
先に確認するには、行の詳細の「切替オプション」か、
コマンドパレットの「切替の確認」を開きます。
右上には「セッション」「設定」「隠す」が並び、左右の矢印キーで移動できます。
再読み込みの横に、コマンドパレットのアイコンとショートカットを表示します。
コマンドパレットの「作業先」は作業先タブを開きます。このウィンドウには、グローバルの選択の記録・作業先の固定・
ツールの場所・kae の保存先を表示します。管理情報は必要な画面で自動取得し、セッション接続は専用の操作から始めます。
作業先の情報を読み直すには、パス欄の横の更新アイコンを使います。
再読み込み中もボタンと一覧の位置を保ちます。取得元・計測状態・失敗の理由は、
フィルター横の再読み込みアイコンのツールチップで確認できます。
デモの認証状態や管理情報は、架空データと明示します。
内容が収まらない場合はスクロールできます。外側のクリック・一覧でのEscape・
「隠す」はパネルを隠し、常駐を続けます。アイコンの右クリックメニューから
終了できます。Linuxでは通常のトレイメニューを使います。`--window`は通常の
ウィンドウで開く確認用モードで、切替実行中を除き、すべてのウィンドウを閉じると終了します。トレイ作成に失敗した場合も
通常ウィンドウで開きます。言語のシェル指定とシステム・ライト・ダークの選択は、その起動に適用します。
macOS のメニューバー版は、ウィンドウ背景とメニューバーの利用枠の設定を保存します。自動計測の選択も別に保存します。
ログイン時の自動起動登録は行いません。
`--shortcut` を指定したときは、設定でショートカットの登録・割り当て結果を確認できます。
Codex の新しい承認・入力待ちの件数が利用できる場合は、ショートカットで件数に
フォーカスし、Enter または Space で観測済みのセッションを開けます。

Codex の管理画面では、取得元を選んで専用の手動取得操作で既存セッションを参照できます。
起動時の取得元は管理サーバーで、選択だけでは取得しません。
`kae sessions codex --json` に対応する CLI が必要です。対象は実ホームの既存管理サーバー 1 つで、
新規起動・再開・入力送信はしません。初期接続によりCodex側の通信や保存済み認証の再読込・更新が
起きる場合があることを、操作前に表示します。画面を開く操作や通常の管理情報取得、自動計測では接続しません。
スレッドID・別途提供されたセッションID・状態・作業ディレクトリ・観測時刻を表示し、実際のログイン先は
不明とします。空の成功結果と取得不能を区別し、失敗後に残す前回の結果は元の時刻と古い表示を保ちます。
管理サーバーの観測が複数ある場合は、作業ディレクトリやスレッド ID で絞り込めます。
検索欄の表示中は Command+F（Windows・Linux は Ctrl+F）で入力欄に移動できます。検索に再取得は不要です。
管理サーバーのサブエージェント一覧では、作業ディレクトリ名と短いスレッド ID を表示します。
行を開くと完全な ID と作業ディレクトリのパスを確認できます。
取得後は「取得元: 実ホームの管理サーバー（選択と再取得）」から取得元を変更・再取得できます。
閉じていても観測時刻、観測範囲、再取得時のエラーは表示されます。
macOS で管理サーバーから取得できず、このアプリの起動元が確認できる場合は「現在の Codex の記録」が表示されます。
選ぶと起動元の保存された作業記録が開き、「セッション一覧に戻る」または Escape で元の操作に戻ります。
新しい管理サーバーの観測行が起動元のスレッドと一致し、保存先が既定の Codex ホームの場合、行の横の作業記録アイコンか、
詳細の「保存された作業記録を開く」から開けます。作業記録から戻ると、同じセッションの詳細が開きます。
開いた画面では、管理サーバーの観測と保存された作業記録を区別します。
別の端末やデスクトップアプリ内のサーバーは対象外で、結果を保存したり利用枠の予測に使ったりしません。
「Herdr 呼び出し元ペイン」を選ぶと、手動操作で固定の
`kae sessions codex --source herdr --json` を実行します。対象の Herdr 内の Codex タスクから
新しい実行ファイルを直接起動し、実際に引き継いだ呼び出し元情報のみを使います。
起動時のセッション ID と返された参照が完全一致する必要があります。通常のデスクトップ起動では
呼び出し元情報がない場合があり、その場合は取得しません。常駐中のアプリに別ペインの情報は取り込まず、
アカウントや作業先の選択でも対象は変わりません。CLI が呼び出し元とソケットを検証し、
ペインの探索や他の取得元への自動切替は行いません。取得元を切り替えると進行中の取得を取り消し、
前の行を消去します。同じ取得元の再取得に失敗して残す記録は、元の時刻と古い表示を保ちます。
Herdr から提供されたセッション参照・状態・作業ディレクトリ・観測時刻を表示します。
working は Codex の活動を検証した状態ではなく、done は作業完了の証明ではなく、
blocked は承認待ちの判定ではありません。手動の参照であり、自動監視は行いません。

開発時に `--kae-binary /absolute/path/to/kae` を指定する場合は、アプリと同じ
チェックアウトからビルドした CLI を使います。設定で停止していなければ、準備完了後に通常は `kae quota watch --include-local-usage --json --refresh-stdin` を 1 つ起動します。
提供元への通信前に保存済みの記録を受け取り、その後は CLI の間隔で計測します。
パネルを隠したり管理ウィンドウを閉じたりしても続けます。接続する起動では最初の結果を
待つ空の一覧を表示し、ボタンを押さずに記録が届きます。初回の取得失敗と正常な空の一覧を
区別し、架空データでは補いません。指定なしの起動と画像出力では、計測の設定も読み書きしません。

対応する CLI に通常モードで接続し、選択がまだ保存されていないと、最初の概要で
「ログインの自動更新」を確認できます。「自動更新を有効にする」を選ぶと、kae が対象となる
管理下の Codex ログインを期限の近くに更新します。バックグラウンド監視はアプリの終了後も
動作できます。「オフのままにする」を選ぶと、オフの設定を保存します。
初回の選択後は設定で切り替え、監視の実行状態を確認できます。
自動更新がオンで監視が停止中の場合は「バックグラウンド監視を開始」を選べます。
Claude の定期更新に対応する CLI では、概要を表示したときに Claude の設定を別に読み取ります。
ウィンドウが背面で開いた場合も読み取ります。Claude だけが未選択の場合は、対象の管理下にある
Claude ログインを期限が近づいたときに更新し、アプリの終了後もジョブが動作することを選択肢のそばに表示します。
両方が未選択の場合は、バックグラウンド更新について共通の説明を表示します。
初回の選択後は、概要の設定アイコンにカーソルを合わせるとClaudeの更新状態が分かります。
設定では、実行の合間も「定期実行」と表示します。ジョブが未登録の場合は「定期実行ジョブを登録」を選べます。
CLI が Claude の更新はオフでジョブの削除が未完了と報告すると、起動後の初回読み取りでも
「オフ」と「オフにする操作を再試行」を表示します。更新処理が実行中の場合は、終了後に再試行してください。
ジョブの所有者が不明な場合は、確認してから削除を再試行してください。再試行に成功すると有効にできます。
自動更新がオンの間は、それぞれのジョブが何をするかを設定に 1 文で表示します。
有効にしたときの kae・Codex・Claude の実行ファイルが更新などで見つからなくなると、そのジョブを「オン、停止中」と表示し、
理由と再開のコマンドを示します。Codex は `kae relogin --automatic enable`（または「バックグラウンド監視を開始」）、
Claude は `kae relogin --automatic disable claude` の後に `kae relogin --automatic enable claude`
（または「自動更新をオフにする」の後に有効化）です。
状態の下には、ジョブがアカウントごとに最後に確認した結果を、名前・結果・時刻（Claude はログイン期限も）で 1 行ずつ表示します。
ジョブが停止した、Chrome での承認を待っている、再ログインが必要なアカウントを見つけた、のいずれかの場合は、
メニューバーのアイコンのツールチップとメニューに、直すコマンド（Claude のアカウントは `kae relogin claude <account>`）とともに 1 行ずつ表示します。
macOS の通知は出しません。
アカウントごとの再ログイン期限は詳細で確認できます。

対応する CLI では、概要の Claude 見出しにある情報アイコンから「共有利用枠の記録」を開けます。
Claude の行がないときは共有ストアの記録を一覧に表示します。
共有ファイルにアカウント情報がないことはツールチップで確認できます。
同じ端末内の記録が一覧にあるか、選択中の共有アカウントに同じ期間の新しい提供元データがすべてそろっている場合は、
概要の情報アイコンを省きます。共有ファイルだけにある枠は確認できます。
上限の見通しでは共有記録をアカウント別の枠と区別して表示できます。
リセット時刻が分かる場合はカードに表示します。
macOS と Linux では、設定の「Claude の利用枠連携」から、接続中の CLI を使う `statusLine` 設定をコピーできます。
対象の設定ディレクトリの `settings.json` に追加してください。既存のステータスラインを使い続けるには、現在のコマンドに組み込んでください。
[Claude ステータスラインの入力仕様](../docs/CLI.md#claude-statusline-input)を参照してください。

アカウントの詳細には利用枠の推移を小さなグラフで表示します。新しい応答から推移を出せないときは、
保存済みの実測を記録時刻と一緒に表示します。記録が1件なら点で示します。
保存済みの予測は観測時点の目安です。横ばい、または実測不足の枠にはその状態を表示します。
現在の上限到達や予測がない場合は、「上限の見通し」にも保存済みの推移を表示します。アカウントのカードを選ぶと詳細が開き、「見通し」の矢印か Escape でカードに戻ります。カードが無くなっていれば時計に戻ります。
現在の 5h と 7d の枠では、そのリセット期間の保存済みの実測をすべてグラフにし、前回の期間を同じ経過時間に破線で重ねます。
「累積」は使用率、「ペース」は1時間あたりの増加（ポイント/時）を示し、7d は「直近 24 時間」に拡大できます。
グラフにフォーカスして矢印キーを使うか、ポインタを合わせると、1件の実測の時刻と値を正確に表示します。
「前回と同じ使い方なら」は、今回が前回と同じように進んだ場合に 100% に達する時間帯、または前回の観測が終わる時点の使用率を示します。予測ではありません。
グラフの下には「前回ペース: 20:30〜20:40 に上限」のように短く表示し、ポインタを重ねるか読み上げで全文を確認できます。
グラフがある枠の保存済みの予測は、別の行ではなくそのグラフの下に表示し、ポインタを重ねると記録時刻を確認できます。
間隔の空き、減少、取得経路の変化はつなげません。同じ内容は `kae quota history --account <tool>/<account> --json` で確認できます。

`--quota-local-only` を追加すると、端末内の記録と CLI のキャッシュから利用枠を表示します。
常駐時は `kae quota watch --local-only --json --refresh-stdin` を使います。最初の結果が届いた
後は、更新を同じ watch に依頼します。起動中、停止中、または計測を利用できない場合は、
キャッシュ専用の一覧から取得できます。
利用枠の更新時に提供元への通信やキャッシュ・履歴への書き込みは行いません。
一覧にモード名を表示します。上限の目安が出る条件は設定で確認できます。履歴を削除する操作は通常モードで使えます。

`--kae-binary` と `--quota-codex-live-file` を指定すると、この起動で CLI の試行を使います。
設定では計測を停止して「現在の Codex 認証を使う（試行）」を選び、計測を再開できます。
選択は今回の起動中のみ有効です。試行を選ぶと、Codex の独立環境の選択記録、未選択、または不明の状態を表示します。
保存済みアクセストークンが期限切れで、選択中の管理対象の独立ファイル型認証と
ユーザー・ワークスペースが一致したとき、定期取得で現在の認証を使えます。取得先と間隔は
既存の CLI に従います。現在の認証で新しく取得したときは、アカウントの詳細に表示します。
`--quota-local-only` とは併用できません。手動更新や前面復帰では、選択中のファイル認証が一致し、
予測が引き続き有効なら、元の応答時刻で表示します。CLI が試行オプションを拒否した場合は
取得不能と表示し、保存済みの一覧は参照できます。[利用枠の取得範囲](../docs/SECURITY.md#quota-collection)

通常モードの定期取得では、Codex の保存済みアクセストークンが期限切れの場合、
選択中の共有または全体の独立環境のファイル認証を、同じユーザーとワークスペースだと確認して使います。
有効な保存済み認証を持つほかのアカウントも、引き続き取得対象です。
設定の「Codex の共有ログインを使う」は、問い合わせを指定した共有アカウント1件に絞る試行です。
概要にはすべてのアカウントが表示されます。

計測が停止中でも、準備完了時に保存済みの一覧を一度取得します。概要を開くときやアプリを非表示から戻すときは、
表示を保ったまま新しい記録を確認します。選択と切り替え先が変わらなければ、確認済みの切り替えプレビューを保持します。
通常のフォーカス復帰や詳細を開くときは、記録が古いか不足していれば再確認します。
照合済みの Claude の提供元データを再表示する場合、ツールチップと詳細には元の受信時刻が出ます。対応する watch が計測中なら、
自動更新と ⌘R は同じ watch に更新を依頼します。片方の枠がリセット済みの取得結果や、一部の枠が欠けた
Claude の端末内記録も、既存の再試行間隔に従って取り直します。条件を満たす予測は元の時刻で表示します。
通常の watch が Codex のファイル認証で取得した値は、再確認時に元の取得時刻を付けて表示します。
watch が終了した場合は、更新オプションを拒否した場合も含めて計測不能と表示し、表示中の一覧を残します。別の watch コマンドは起動しません。
対応する watch を利用できない場合の自動更新には `kae ls account --cached-only --json` を使います。
20 秒で打ち切り、進行中の取得を重ねません。フォーカスや詳細表示による再確認は 30 秒に 1 回までです。
キャッシュ専用の再確認はローカルとキャッシュを読み、提供元への通信や
キャッシュの保存、計測の再開、停止設定の変更は行いません。新しい計測結果が届けば古い
再確認を取り消します。明示的にデモを選んだ後は自動取得しません。管理画面の端末内の
情報取得とセッション接続は、概要の再確認とは別の経路です。

記録の取得元と元の観測時刻を保ちます。行を選ぶと、リセット前の使用率・取得元・観測時刻・
リセットの日時を詳細で確認できます。現在の残量と上限到達の予測には、新しい計測が必要です。
後の一覧から記録がなくなった場合は、独立した折り畳みの「前回の概要」に、名前・取得元・
期間・元の時刻だけを最大 1 回分、メモリに保持します。記録時の名前から現在のアカウントの
同一性・ログイン先・残量は判断しません。一覧や取得元の変更、認証情報変更の通知、切替、
デモの選択、削除操作で、この表示用の記録を破棄します。
通常モードでは、CLI が登録済みの Claude/Codex の認証情報で取得し、キャッシュと再試行の待ち時間に従います。
ログインや認証情報の更新は行わず、ほかのツールは取得不能になる場合があります。

通常モードの履歴は CLI の状態ディレクトリの `quota/history.json` に保存します。
ツール・アカウント・期間に対応する使用率、クライアントの応答受信時刻、リセット情報を
保持し、読み書き時に7日間の範囲へ整理します。停止中には整理も削除も行いません。
16 MiBの容量上限があるため、必ず7日分保存できるとは限りません。
保存形式は[履歴の契約](../docs/DATA-MODEL.md#quota-history)を参照してください。

設定の「自動計測を停止」は子プロセスへ停止を求め、終了を待ちます。
計測操作の進行・結果・設定保存の警告は管理画面に表示します。「計測の間隔と履歴」を開くと、計測方針と、
通常モードでは上限の目安が成り立つ条件を、端末内モードでは予測が出ない理由を確認できます。
通常モードでは、この詳細にある「停止して使用率の履歴を削除」で確認画面が開きます。「キャンセル」が初期選択です。削除を選ぶと子プロセスの終了を待ち、
`kae quota clear --yes --json`を実行して
計測を停止したままにします。削除失敗は失敗と表示し、一覧用の使用量キャッシュは削除しません。
アプリ終了時も子プロセスの停止と終了を待ちます。停止要求が失敗するか3秒で終了しない場合は
自分が起動した子だけを強制終了します。最後の記録や一時ファイルの後始末は保証できません。
別に起動した計測は停止しないため、ロック競合で削除できない場合があります。

保存する設定は`{"enabled":true}`または`{"enabled":false}`だけです。
Goの`os.UserConfigDir()`配下の`kagikae-quota-desktop/collection.json`を使います。
macOSでは通常`~/Library/Application Support`、Linuxでは`$XDG_CONFIG_HOME`または
`~/.config`です。ディレクトリは`0700`、ファイルは`0600`で書き、置き換えには
atomic renameを使います。未作成なら計測を標準で有効にし、読めない設定や不正な値なら停止します。
保存の警告が出た場合、次回起動時には選択が戻る場合があります。
取得元の選択（「CLI の記録」「架空のデモ」）の「架空のデモ」を押すと、保存済みの選択を変えずに計測を一時停止し、遅れて届いた結果も捨てます。
「自動計測を再開」で戻れます。アプリの終了だけでは保存済みの選択は変わりません。
取得元の選択は、ボタンを押したときだけ切り替わります。CLI の取得に失敗した場合は、横の「CLI から取得」で再試行できます。
概要がデモで管理画面だけが CLI の取得結果を持つ場合は、「架空のデモに切替」でデモに戻せます。

自動取得には選択中のモードの `quota watch` オプションと
`ls account --cached-only --json` に対応する CLI が必要です。通常モードは baseline と complete を受け付け、
取得中の行は baseline だけに含まれます。端末内モードは complete のみ受け付けます。
古い CLI や不正な結果では計測不能と表示します。
「CLI から取得」と ⌘R は、上記の再確認と同じ経路を使います。更新できる watch が計測中ならその watch、
そうでなければキャッシュ専用の一覧です。一覧と各行の上限は 1 MiB です。取得失敗時や計測停止時は前回の計測結果を
古い情報として残します。生の診断文は表示・保存しません。
アカウントや場所の手動取得では、切替・認証情報の変更・通知は行いません。既存セッション参照の初期接続に伴う影響は、専用操作の説明に従います。
各期間の上限は独立して表示し、アカウント間の残量を合算しません。
情報がない場合は残量不明です。画像出力とテストは架空データのみを使います。

通常モードでは、概要の時計に最短の上限目安が出ます。行を開くと、期間ごとの
「上限目安 ~1h」や予測できない理由を確認できます。上限目安は今のペースが
続く場合の予測です。
CLIの予測を各アカウントの応答受信時刻から経過した時間で補正し、ほかのアカウントの取得中に
経過した時間も差し引きます。UI側で別の予測式や保存履歴から計算しません。
応答時刻が不明・未来・全体の結果時刻より後の場合、キャッシュの再表示、古い予測や過ぎた予測、連続性が不明な結果では
数値を出しません。応答受信時刻は提供元の測定時刻を保証しません。
どちらのモードでも、アカウント一覧では 100% の枠に曜日付きのリセット表示を優先します。
目安の時間が過ぎても使用率は変えません。
通常モードのアカウント詳細では、「予測」で期間ごとの予測か予測できない理由を、「予測の条件と理由」で予測の前提と期間ごとの予測できない理由を確認できます。記録された応答時刻（不明な場合はその旨）は「読み取りと認証」にあります。
期間の行には理由を短い語か情報アイコンで示し、ポインタを重ねると全文を確認できます。
取得の失敗、更新中、取得待ち、計測の停止と認証の拒否は、「取得失敗」のような短い語を警告色で表示します。
グラフがある枠で保存済みの予測をグラフの下に表示しているときは、それ以外の理由を期間の横に表示しません。
展開した見出しにフォーカスしているときは、Escape で先にその詳細を閉じます。
予測があると一覧の時計に「~1h」のように最短の目安を表示します。
ポインタを重ねると、対象のアカウントと利用枠に加え、今のペースが続く場合の目安だと確認できます。
予測がないときは、端末内モードでも、上限に達した枠のうち最も近いリセットまでの時間を表示します。
その場合は、ポインタを重ねるとアカウントと利用枠、リセットの月日・曜日・時刻を確認できます。端末内の記録には「記録 100%」が付きます。
時計アイコンで「上限の見通し」を開きます。通常モードでは選択中のツールとアカウント検索の範囲で、
到達済みの枠とリセット、数値の目安がある枠を確認できます。アカウントを確認できた直近の端末内記録も、
使用率が 100% でリセット時刻が分かれば「記録 100%」と表示します。両方がある場合は「次の上限目安」に
最短の目安と枠が表示されます。ポインタを重ねると、今のペースが続く場合の目安だと確認できます。選ぶと該当する行に移動します。
各行には窓のリセットまでの時間を表示し、リセットより前に上限に達する見込みの目安には「リセット前に上限」と表示します。使用率が 80% 以上なら、並び順を変えずに強調します。
一覧から開いたアカウント詳細で上限の目安を選ぶと、見通しの同じ枠に移動します。見通しを閉じるとアカウント詳細に戻ります。
アカウント詳細では、枠ごとの残量、リセット、使用率の推移を確認できます。上限に達した枠、リセット前に上限に達する見込みの枠、使用が 80% 以上の枠の順に並びます。
通常の予測に必要な履歴が揃う前でも、使用率の増加を観測できれば上限までの概算を表示します。
画面が狭い場合や文字を拡大している場合も、各枠の見出しのツールチップと読み上げ用の説明で観測期間と最初・最後の使用率を確認できます。
端末内モードでは、新しい端末内の記録やキャッシュで
100% に達し、今後のリセット時刻が分かる枠を表示します。リセットまでの時間と月日・曜日・時刻を確認できます。
枠を選ぶとアカウント詳細が開き、選んだ枠を先頭に「見通しで選択」と表示して輪郭を強調します。
選んだ期間が現在の表示から外れた場合は、アカウント詳細に元の枠名を表示します。
リセット時刻が不明な枠の選択は、開いた応答の記録にひも付きます。
上限に達した現在の枠は、分かっているリセット時刻と残り時間を詳細でも強調します。
「見通し」の矢印か Escape で元の枠にフォーカスし、その枠が表示されなくなった場合は時計アイコンに戻ります。
同じ時計アイコンまたは Escape でアカウント一覧に戻ります。検索欄にフォーカスしている間、Escape は入力済みの検索語を消去します。空欄で押すと検索欄を閉じ、虫眼鏡ボタンにフォーカスを戻します。
保持した利用枠には元の観測時刻を表示します。一覧全体の更新状態は上部に表示します。
記録されたリセット時刻がこれからの枠は、観測から最長1時間、概要とメニューバーで通常の見た目を保ちます。
再取得と予測はそれぞれの短い期限に従います。観測時刻はツールチップや詳細で確認できます。
通常モードはアカウントの行に取得状態を表示し、取得元の表示から保持した記録の説明を確認できます。
再取得ボタンの案内は選択中のモードの更新方法を説明します。
アカウント詳細は、上限の注意があればその帯、枠ごとのカード、「リセット期間」（読み上げの名前は「履歴（リセット期間）」）「予測」「読み取りと認証」の順に並びます。
カードは枠ごとに残量、小さな推移の図、リセット、上限の目安があればその操作を表示します。標準の文字サイズで幅があれば 2 枠は横に並び、カードのすぐ下に大きなリセット期間の推移グラフが続きます。記録の時刻、取得元、経過は「読み取りと認証」の先頭に表示します。
本文の時刻は短い形で表示し、正確な時刻はツールチップと読み上げで確認できます。管理画面でも同じで、保存済み認証の期限や確認時刻、「読み取りと認証」の前回の窓・記憶した期間も短い形です。

自動計測の結果では、共有先の選択の記録と全体の独立モードを区別し、不明なモードは不明とします。
通常モードの自動計測では CLI が返す保存済み認証の分類と
再ログイン期限を利用量の取得成否とは別に表示し、項目がなければ前回の値を不明へ置き換えます。
これらの項目がない古いCLIの結果も読み取れます。古いnative版は未知の項目を拒否するため、
native版を先に更新するか、CLIと同時に更新してください。
手動取得も同じ保存済み認証の分類と期限目安を使います。
概要の対象行には、期限間近の保存済み認証の月日が「期限間近 11/19」の形で表示されます。対応が要るログインは、名前の行に「再ログインが必要」などの語でも表示されます。行の鍵にポインタを重ねるか、
詳細の「読み取りと認証」を開くと、保存済み認証の状態、端末の時刻に合わせた期限目安、確認時刻が分かります。
期限目安がない場合は、その旨を表示します。共有実行用認証については、確認できたログイン状態や記録上の更新日時を示します。
時計が進んでも、保持した記録の認証分類を再判定しません。
端末内の記録のみを表示するモードでは、アカウント詳細の「期限を確認」で保存済みの一覧を読み、
選んだアカウントの判定・期限・確認時刻を表示します。詳細を閉じるか、ウィンドウが見えなくなると結果を破棄します。
再ログイン案内を開いたまま新しい判定を受け取ると、そのアカウントの判定を更新します。
Codexの概要には、kagikaeで管理している稼働中の共有設定サーバーのログイン状態を表示します。
保存済みの再ログイン期限は詳細に表示します。端末内の記録だけを表示するモードでは、
稼働中のログイン状態は未確認です。

対象アカウントがある場合は、再取得の隣の鍵や、コマンドパレットの「再ログインを確認」から、
現在の絞り込みにかかわらず再ログインの候補を開けます。
一覧は、再ログインが必要・承認が必要・期限間近・警告なしの順に並び、各行に状態の語を表示します。
鍵が強調されているときは、ツールチップと読み上げで Claude と Codex の失効・期限間近・承認が必要な件数を確認できます。
Claude で共有実行用ログインの記録がある行は、保存済み認証の期限目安を詳細に表示します。
そのアカウントを全体の独立モードで選択した場合は、保存済み認証の期限を警告にも使います。
案内から戻ると元の項目にフォーカスが戻り、絞り込みも保たれます。
CLI に未接続のときは「管理」→「アカウント」の「一括再ログインを試す」で、
認証の状態と期限の表から架空アカウントを選び、1件ずつ承認して成功・失敗・スキップを確認できます。

CLI に接続した Claude と Codex では、全体の選択にかかわらず、各行の鍵から再ログイン案内を開けます。
期限間近、保存済みの承認の適用待ち、またはブラウザログインを利用できる状態で認証が古い・拒否された行では、鍵を強調します。
ほかの行では通常色の鍵を使います。
共有先・固定先のコマンドは「端末での復旧手順」を開くと表示します。
Claude では、CLI が示す再ログインのコマンド `kae relogin claude <account>` を「コマンドをコピー」とともに 1 行で表示し、
旧形式の専用ストアに固定したディレクトリ内で実行するコマンドも表示します。
Claude の `/login` で kae の現在のアカウントとは別のアカウントにログインした場合は、そのアカウントの行に
「side でログイン中」（kae に登録していないアカウントなら「別のアカウントでログイン中」）と表示し、
詳細の「main で再ログイン」で `kae relogin claude main` をコピーできます。メニューバーのツールチップとメニューにも 1 行表示します。
kae は元に戻す操作をしません。
macOSでは「管理」→「アカウント」の「ブラウザでログイン」からも、選んだアカウントの案内を開けます。
案内の「保存先を確認」で共有実行用認証の保存先を確認します。
専用プロファイルがまだない場合は、再ログインの操作で準備できます。
「専用 Chrome を開く」が表示された場合は、そこで Chrome にログインしてからウィンドウを閉じ、保存先を確認し直します。
プロファイルや Claude の初回の保存先を確認できない場合は、「その他のログイン操作」から設定できます。
Chrome プロファイルを紐づけ済みの場合は、フォルダと `kae edit` の紐づけを確認してください。
次に使う Chrome を変更するには、アカウント画面の「認証の確認の根拠と時刻」か再ログイン案内の
「その他のログイン操作」から「Chrome プロファイル」を開きます。既存プロファイル
または「専用 Chrome」を選び、保存します。

先に専用 Chrome を設定する場合や、一時ログインを確認する場合は「その他のログイン操作」を開きます。
Codex の共有実行用認証は、保存先を確認してから「共有実行用認証を更新」を選びます。
Chrome が開いたらログインを承認してください。CLI が承認を保存すると、
同じ案内を開いている間は自動で適用を試みます。保存先が使用中の場合は、認証の更新が終わるまで待つか、
その保存先を使う Codex クライアントを終了してから「保存済みの承認を適用」を選択します。
この操作は保存済みの承認を使うため、Chrome を開かずに適用できます。
適用できる承認が残っている間は、そのアカウントの一時ログインの確認を保留します。
更新が確認できたら概要を自動で読み直します。Codex の共有実行用のログイン状態は、計測中なら改めて照合します。
Claude では、CLI のプレビューで更新できることと、Chrome プロファイルを使えるか自動で準備できることを確認すると、
「Chrome で続ける」が表示されます。初回の登録にも使えます。
保存先が使用中の場合は、その保存先を使う Claude セッションを終了してから、もう一度確認してください。
Chrome で承認し、CLI が選択した認証は、以後の `kae run claude <account>` で共有設定を使う起動に適用されます。
古い CLI を使う場合も一時ログインを確認できます。
Claude アカウントの一覧の行では、鍵のボタンが「Chrome で承認」です。設定にも Claude のアカウントごとに「<アカウント> を Chrome で承認」が出ます。
自動の再ログインが人の操作を待っているとき（ブラウザでの承認待ち、または直近の確認が人の操作を要するもの）は、
鍵が強調され、行に「承認が必要」と出ます。ツールチップでアカウントと保存先を確認できます。1 回押すと管理ログインの保存先を確認し、
「Chrome で続ける」が出る結果なら専用プロファイルで承認ページを開きます。紐づけたプロファイルが無ければ CLI が用意します。
それ以外の結果では再ログインパネルの通常の確認結果で止まり、その旨を示します。
グローバルの共有モードで有効なアカウントも同じです。アカウントごとに 1 つずつ押します。
確認を始められなかったときなど、パネルが自身の結果なしで開いた場合、グローバルの共有モードで有効な Claude アカウントの「保存先を確認」は、
共有設定での承認が保留中または保存済みでない限り、グローバルのログインを確認します。
グローバルの共有モードで有効な Codex アカウントは、概要の再ログインパネルから通常起動のログイン先を確認できます。
「Chrome で承認を保存」で、登録済みのプロファイルを使って承認します。通常起動の認証への反映は保留中と表示します。
条件に合う承認が保存済みなら、アプリを再起動した後でも Chrome を開かずに、元の期限とともに表示します。
同じアカウント・選択が続く間は、パネルから保存済みの承認を破棄できます。共有実行用認証は管理画面から更新できます。
グローバルの共有モードで有効な Claude アカウントに通常起動の期限や案内がある場合は、
概要の再ログインパネルで「再ログインコマンドをコピー」を選べます。CLI が示す `kae relogin claude <account>` をコピーします。
通常起動の再ログイン案内がある場合やブラウザで再ログインできない場合は、管理画面にも直接表示します。
それ以外の場合は、管理画面の「その他のログイン操作」にあります。
対象の認証を使うセッションを終了してから、固定したディレクトリの外でコマンドを実行してください。
「ログインを中止」でブラウザでの承認を中断できます。
再試行する場合は保存済み認証を確認してから「保存先を再確認」を選んでください。
概要から案内を開いた場合は、戻っても絞り込みが保たれます。管理から直接開いた場合は、
選んだアカウントが概要に表示されるよう、必要に応じて絞り込みを調整します。
案内の開閉では再ログインのプレビューやプロバイダーへの要求は発生しません。
概要に戻ると、通常どおり自動更新の設定やキャッシュ済みのアカウント情報を確認する場合があります。
管理画面の左側に「アカウント」「プロファイル」「作業先」「周辺ツール」「起動済みセッション」「設定」が並び、右側に詳細が開きます。
ウィンドウが狭いときは、詳細の上にタブが並びます。項目にフォーカスがあるときは、
矢印・Home・End キーで切り替えられます。「アカウント」は全アカウントの状態の表から始まり、
表でアカウントを選ぶと、利用枠・全体の切替・認証・そのアカウントを固定した作業先を詳細に表示します。
「起動済みセッション」は Claude と Codex のセッション一覧を表示し、開いただけでは取得しません。
「作業先」に全ツール共通の固定一覧と再取得操作をまとめます。「設定」には外観、自動計測、
取得元の設定と kae の場所、選んだツールのディレクトリを置きます。kae の場所は、項目の右にあるアイコンから再取得できます。
概要の「設定」は管理画面の「設定」を開き、設定操作にフォーカスを移します。
概要の「セッション」は、「起動済みセッション」を開きます。Claude または Codex で絞り込んでいる場合は、そのツールを選びます。
「概要に戻る」で直前の絞り込みとアカウント表示に戻れます。画面移動だけではセッション情報を取得しません。
Codex のセッション行を開くと、作業場所・取得元・観測時の状態・観測時刻・識別子を同じ画面で確認できます。
観測時刻は端末の現地時刻で短く表示します。年や時差を含む日時はツールチップとアクセシビリティ情報で確認できます。
「セッション一覧に戻る」または Escape で元の行に戻ります。macOS では、Herdr の行がアプリを起動した
Codex セッションと一致すると、一覧の行の横とセッション詳細から、同じウィンドウで保存された作業記録を開けます。
保存ファイルを照合できない場合も、Herdr が観測した状態は残ります。「戻る」と Escape は一段ずつ戻ります。
記録の詳細から作業記録の一覧へ、一覧からセッション詳細へ戻れます。
取得ボタンの直前に接続時の注意を表示し、一覧の読み方（アカウントや作業先で絞り込まないこと、各セッションのログイン先は不明であること）は一覧の下に表示し、取得範囲と接続の説明は「取得範囲と接続」で確認できます。
起動元を対象にした「現在の Codex の記録」は、概要から引き続き開けます。
「作業先」と「設定」は共通の一覧を自動取得します。ツールの場所は作業先の絶対パスが決まると「設定」で取得します。
パスをコピーするときは、「設定」で取得結果の詳細や kae の設定場所を開きます。
固定の一覧は、件数の下に作業先・アカウント・モード・保存先の表として常に表示します。各行は作業先のパスを 1 行目に全幅で示し、「選択」を置きます。
デモの固定は、操作のない同じ表で表示します。保存先は列に出し、CLI の記録に保存先がない行は「保存先の記録なし」、デモの保存先がない行は警告色の「保存先なし」と表示します。
幅が狭いときや文字を大きくしたときは、行をカードに積みます。余裕があれば、アカウント・モード・保存先の列名は値の横に並びます。
作業先を選ぶボタンの読み上げ名には完全なパスを含め、固定のモードは画面の言語で表示します。
選択中のパスと完全に一致する固定は表の上に表示し、取得結果に一致がなければその旨を表示します。
最初の取得が終わるまでは、取得中であることを表示します。
固定先のツールとアカウントがアカウント一覧に読み込まれている場合は、固定先を選んでその状態を確認できます。
「作業先に戻る」で元の固定に戻れます。
作業先を選ぶとパス入力欄にフォーカスが戻り、読み込みを始めます。入力欄にパスを打った場合は、Enter を押すか
入力欄から移動すると読み込みを始めます。前の結果は元の取得対象を表示します。
固定の変更後に「固定の内容を読み直す」を選ぶと、取得した作業先のアカウントと固定モードを
変更時の内容と照合します。
変更操作の結果が不明なときも、読み直した固定が依頼内容と一致するか確認できます。その場合、変更操作の結果は未確認と表示します。
ツールと kae の場所のパスは、文字列を選択してコピーできます。
表示中のパスをコピーするだけで、再取得や設定変更は行いません。
管理情報の自動取得と手動の再取得には、`kae ls pin --json`、
`kae ls <tool> --places-only --json`、`kae ls kae --json`を使います。
作業先は絶対パスで選び、そのディレクトリをCLIの実行場所にします。
パス欄の横の「フォルダを選ぶ」を押すと、パスを入力せずに macOS の画面でフォルダを選べます。
選んだフォルダに固定の記録がなければ、新しく起動する Claude と Codex に上のフォルダの固定と全体の選択のどちらが効くかを、ツールごとに表示します。アカウント名は、固定と独立モードの全体の選択で表示します。
「main-app へ移る」のように上のフォルダの名前が付いたボタンを押すと、そのフォルダを選べます。
固定済みのフォルダを別の表記のパスで選んだときは、記録されたパスに置き換えて表示します。
固定のないフォルダは「このフォルダを固定する」から固定できます。プロファイルと「共有」「独立」（最初は共有）を選んで「確認する」を押すと、`kae pin --dry-run --json` の計画として、上の固定、ツールごとに置き換わるか上の固定のまま残るか、上の固定のまま残る周辺ツールの環境変数、git の除外先を表示します。kae が書くパスは「詳細: kae が書くもの」を開くと表示します。別の表記で選んだフォルダには、kae が記録するパスを示す行が付きます。その一覧、git の除外先、その行のパスは、ホームの下なら ~/… と短く出します。
「固定する」は確認した計画を適用し、作業先の固定の一覧を読み直して、一覧に出てから「固定済み」と表示します。開いているセッションは変わりません。mise が確認を求めたら、そのフォルダで mise trust を実行します。確認に対応しない古い kae では、更新が必要と表示します。
入力方法は、作業先の欄にポインタを置くか、Tab でフォーカスすると確認できます。
場所専用の取得には`--places-only`に対応するCLIが必要です。
一部の取得に失敗しても成功した情報は残し、取得元・対象・取得時刻とともに
取得不能や部分的な結果を表示します。生の診断文は表示・保存しません。
設定値・サブエージェントの定義内容・履歴のグラフ・
ACP接続は、このアプリには含みません。

### グローバルのアカウント切替

行の左の切替アイコンを押すと、確認できた現在のグローバル環境で対象アカウントに切り替えます。
Claude の行は、共有の切替で開いている会話がアカウント選択で止まる可能性があれば、その件数を行の警告と切替アイコンの説明に出します。件数は順番を変えず、切替は確認画面を通ります。
グローバルの選択が不明なら確認画面を開きます。共有環境の Codex は実行中のターンが終わるまで待ち、
管理デーモンを使う端末は同じ会話に再接続できます。
ChatGPT が開いている場合は、終了して開き直す前に確認を出します。
環境や再起動方針を選ぶには、行の詳細から「切替オプション」を開きます。
確認画面では、対象・環境・再起動方針が一致する計画を実行できます。実行前に一覧へ戻ると確認を取り消し、
元の位置と操作へフォーカスを戻します。実行中も一覧へ戻れます。パネルを隠して開き直した後も、
一覧で元の対象・環境・再起動方針・報告された結果をまとめて確認できます。
再起動の失敗・未完了・未確認などを CLI が報告した場合は、認証情報の適用結果の横に「再起動を確認」と表示します。
結果を開くと、クライアントごとの状態を確認できます。
結果の詳細には、開いている会話ごとに「次のリクエスト待ち」「新しいログインで処理済み」「前のログインのまま」「確認できません」を表示します。
Claude のアカウント選択で止まっている可能性がある会話は、「次のリクエスト待ち」の下にその理由を添えます。その会話の画面で選んでください。
Claude の行には任意設定の statusline の連携が必要で、Codex の行は既存セッションを手動で更新した後に表示します。
グローバルの環境は利用枠の収集結果や対応 CLI で確認できます。収集を停止している場合は、
「CLI の状態を取得」が端末内のデータで更新します。取得に成功してグローバルの選択情報が
含まれない場合は、共有先の記録を表示し、グローバルのモードは不明です。
管理画面にも詳細な切替操作があります。
切替結果の行を押すと詳細が開きます。状態の確認では、選択の記録にあるアカウントとモードが切替先と一致するかを表示します。
異なる場合は記録されている選択を表示し、記録が不完全な場合や選択が一意に定まらない場合は未確認と表示します。
フォルダーのアイコンから、選択中の作業先と一致する固定の記録を開けます。
作業先が未選択の場合は固定一覧を開きます。
一覧は作業先タブで読み込みます。概要に戻ると切替結果の操作にフォーカスが戻ります。
作業先タブでは、選択したパスに完全一致する固定先があれば、表の上に表示します。
固定変更の確認は、閉じるアイコンか Escape で閉じられます。選択した作業先とアカウントを保ち、
「作業先の固定変更を確認」にフォーカスが戻ります。
架空のデモアカウントからは実行できません。管理画面のアカウント選択には、
選んだツールの取得済み一覧を使います。選択は確認対象だけを変え、計画を無効にします。
情報取得や切替は実行せず、グローバルの選択の記録は別に表示します。
このアプリでは、一覧に取得済みでも、
`-`で始まる名前（`-`、`--`、`--config`、`--yes`など）のアカウントは切替コマンドを
呼ぶ前に拒否し、この名前での切替には未対応と表示します。独立環境では `.` と `..` も使えません。
共有環境は実ホームの認証情報を置き換え、ツールのグローバルな独立環境の指定を解除します。
独立環境はアカウントの専用ホームを設定します。mise が有効なターミナルで、
固定のない作業先の次のプロンプトからツールを起動してください。作業先の固定はそのままです。
実行中のセッションは元のアカウントを使い続ける場合があります。認証ストアは CLI が管理します。

確認画面では、初期状態で既存クライアントを再起動しません。安全用のフラグを検証済みの対象名より
前に置きます。初期状態の計画は
`kae use -s --json --dry-run --no-restart <tool> <account>`で取得し、別の実行ボタンが
同じ対象・方針から`--dry-run`だけを外して実行します。再起動の選択は共有環境の Codex に表示し、許可する場合は
`--no-restart`を`--yes`に置き換えます。これは CLI による codex の管理デーモンの再起動と、
該当する場合の ChatGPT の終了・再起動を許可するため、作業を中断する可能性があります。
再起動を許可すると、どちらの切替画面にも Codex と ChatGPT への影響が表示されます。
一覧の確認画面では、確定した計画に対して、作業の中断を短い帯で、常駐プロセスを表（対象・現在・計画）で表示し、再起動の長い説明は計画の詳細に置きます。
Claude は CLI による再起動の対象外であることを示し、常に `--no-restart` を使います。
前に選んだ Codex の再起動方針を Claude の操作へ引き継ぎません。
独立環境の切替は `-i` と `--no-restart` を使います。対象・環境・再起動方針を変えると、
計画を再取得する必要があります。
計画は参考情報で、予約や完全な事前検査の保証ではありません。

実行前に、このアプリの計測だけを一時停止し、子プロセスの終了を確認します。
保存済みの計測設定は変えません。停止待ちと実行中は情報取得・デモへの切替・計測の操作・
新たな計画や実行を無効にし、古い世代の結果は捨てます。成功・失敗・結果不明のいずれでも、
計測が有効でアプリが開いていれば、選択中のモードで一度だけ再開します。
通常モードの予測は条件を満たす履歴を引き継げます。
別に起動した計測は操作しません。

切替は同時に一件だけ実行します。画面を閉じたり隠したり、別のアカウントを参照しても
実行を中止したり対象を変えたりしません。実行中はデモへの切替を無効にします。
通常の終了要求は実行中は受け付けず、管理画面に状態を表示します。完了後に改めて
終了してください。OS によるセッション終了は止められません。実行には情報取得用の20秒制限を使いません。出力は1 MiBまでとし、
標準エラー出力は通知の有無だけを保持します。非ゼロの終了コード、外部での時間切れ、
実行の中断、結果を読み取れない場合を「変更なし」とは断定せず、自動で再試行しません。
次の操作を決める前に CLI の状態を取得してください。

認証情報の適用結果と、常駐プロセスの結果は別に表示します。再起動の失敗は
CLI が報告した適用の成功を取り消すものではなく、成功も全セッションの切替を示しません。
別のアカウントを参照しても、実行中の表示と結果は元の対象・方針を保持します。選択・全体のモード・保存済み認証は不明に戻し、
新しい観測までは使用率を古い記録として残し、数値の予測は隠します。
切替後は収集結果で記録上の選択とモードを確認します。計測を停止している場合や
再開できなかった場合は、CLI の保存済み情報を自動で読み直します。
保存済み認証の分類は、通常モードの収集結果または
「CLI から取得」で確認できます。架空データのテストや画像出力は、実アカウントの切替や
再起動を検証したものではありません。

### ChatGPT アプリを開く

macOS では、codex のアカウント名の右にある吹き出しを押すと、そのアカウント専用の ChatGPT アプリを開きます。
codex の見出しにある「共通の ChatGPT」は、アカウントの切り替えに合わせて使うアプリを開きます。開いているアプリの
吹き出しを押すと、そのアプリを前面に出します。閉じたウィンドウや Dock にしまったウィンドウは出ないことがあります。
ウィンドウを閉じてもアプリは終了しません。開いているアプリの印にマウスを重ねると、「完全に閉じるには ChatGPT で ⌘Q を押します」と表示されます。
「（未確認）」は、共通のアプリがどのアカウントを使っているかを
kae が確かめられないという意味です。kae が Codex のログインを変える前から開いていたアプリなら、終了してから
もう一度押してください。ほかの場合や、コマンドと制限、アプリの削除は
[ガイド](../docs/GUIDE.ja.md)の「別アカウントの ChatGPT アプリを開く」にあります。

## Fictional activity preview

`--activity-demo` opens a separate normal window titled `Activity preview · fictional data`
(`タイムライン試作・架空データ` in Japanese).
It uses fixed fictional session/action batches and never connects to the `kae` CLI,
reads session sources, loads collection preferences, or changes the quota view.
In a session list that holds a recorded input request or a failed action,
those sessions come first. A band under the session count states each count above zero;
pressing it moves focus to the first such session. The same list under the
Existing sessions page of Management behaves the same way. The note on observed times
is the tooltip of each time, not a footer.
Choose a fictional example from its menu, expand a session's actions, and open
recorded metadata. In **Parallel work**, the parent's collapsed **Subagents**
section shows the direct child count and names the child branch with a recorded
input request or failed action. If several branches have them, it shows their count. Expand
the section to open each subagent's own activity. Child record details
display the path from the parent session by name. Back and Escape restore the originating
control. **Codex session tree** shows a fictional project. Expand **Subagents**
to follow nested delegations. Each card shows its state and observation time.
The Claude session example shows observed state changes
for a fictional project. The Existing sessions
page uses the same fixture format to show session type, process state, job state
and waiting reason. The identified fictional Claude session shows its project
and work name in the list. Its activity button opens with the latest saved
action inside management. Open the action history or switch to **Process
observations** for the same session. The short location, process state and
observation time stay above both tabs. The refresh control advances the
fictional observation. A change within the same conversation keeps the
selected tab. When the launch reports a new conversation, the view returns
to Existing sessions with focus on the new session. Older pane observations keep a stale
marker. A warning icon marks a disagreement
between the fictional CLI and Herdr observations. Open **Observation details**
for source states, times, waiting reasons and login/scope notes. Hover over the
location or status for the full path or source. If saved work is unavailable,
the selected session's status stays visible.
Escape closes the focused observation disclosure in place. In the saved-work
list, Escape first looks for open actions on the focused subagent, then on the
selected subagent. When it closes actions, focus returns to that subagent's
disclosure. If neither has open actions, Escape returns to the session card.
**Back to Existing sessions** also returns to the session card.
Live Claude reads are unavailable in this preview.
**Claude saved work records** projects fictional Claude JSONL into the timeline.
The **Subagents** disclosure opens the sibling and nested activity from
those fictional records. Each verified child has its own timeline and parent trail.
A default partial-coverage note shared by all descendants appears once on the disclosure.
Individual outcomes and warnings stay with each child.
The example distinguishes a recorded tool response from a verified exit code
and can use the same manual Apple task-label helper.

```sh
KAE_LANG=ja /tmp/kagikae-quota-desktop --activity-demo
KAE_LANG=ja /tmp/kagikae-quota-desktop --activity-demo --render /tmp/activity.png
```

The [signed bundle build](#current-caller-records-trial) enables the manual AI
task-label action using its bundled Apple helper with Apple SDK 26 or newer.
A development build can use
a separately built helper via `--summary-helper` and an absolute path. The
helper runs when the user requests a label. Only the selected fictional session's
bounded operation descriptors are sent; session/actor identities, times, results and agent
reports are excluded. The generated AI task label does not change recorded
execution/result states. A failed or unavailable request remains manually
retryable; an unchanged successful result is reused. Scenario/session changes
cancel a pending request and discard late output. No automatic scheduler or
cloud fallback is included.

--activity-demo rejects --kae-binary and explicit --render-view. --summary-helper
requires --activity-demo and a normalized absolute path. The regular quota
startup and its existing session observers are separate.

To try GPT-6 Luna with an existing file-backed Codex ChatGPT login, add
`--luna-codex /absolute/path/to/codex` to the interactive `--activity-demo`.
Select **GPT-6 Luna** and request an **AI task label**. The app sends the
fictional operation types and generated ordinals through Codex. The on-device
model is the initial selection. The Luna request deadline is 85 seconds,
including Codex startup. Use **Cancel task label generation** beside the request
control to stop waiting and keep the selected model. Cancelling or timing out
takes effect at once, but generation goes on in the background and can use
quota: Codex is left to finish, for up to five minutes from when Codex starts, so that a login renewal in flight is saved
([why](../docs/SECURITY.md#concurrency)). A new request waits for it and can
time out while it waits. After the app quits, nothing enforces the five minutes.

### 日本語

--activity-demo は「タイムライン試作・架空データ」という別の通常ウィンドウを開きます。
固定した架空のセッションと操作だけを表示し、`kae` への接続、実際のセッション情報の参照、
利用枠の計測設定の読込は行いません。メニューから例を選び、セッションの操作と記録の詳細を
開けます。「戻る」と Escape は元の操作へフォーカスを戻します。
入力要求の記録または実行失敗を含むセッション一覧では、該当するセッションを先頭に並べます。
セッション数の下の帯には、件数のある方を表示し、押すと最初の該当セッションへ移ります。
管理画面の「起動済みセッション」の一覧も同じです。
観測した時刻についての注記は、画面の下端ではなく各時刻のツールチップに表示します。
「並行作業」では、親セッションの下に折りたたんだ「サブエージェント」を表示します。
直属の件数に加え、入力要求の記録または実行失敗を含む子の名前を表示します。該当する子が複数なら、その件数を表示します。
展開すると、各エージェントの操作を開けます。
子の操作の詳細には、親からたどったセッション名が表示されます。
「Codex のセッションツリー」では、架空のプロジェクトを表示します。
「サブエージェント」を開くと入れ子の委譲をたどれます。各カードで状態と観測時刻を確認できます。
「Claude の状態観測」では架空のプロジェクトについて、観測した状態を時系列で確認できます。
管理画面の「起動済みセッション」も同じ架空データ形式を使い、セッションの種別、プロセスとジョブの状態、
待機理由を表示します。対応する架空の Claude セッションには、一覧にプロジェクト名と作業名が表示されます。
タイムラインを開くと、最新の保存作業が表示されます。
操作の履歴を開いたり、同じセッションの「プロセスの観測」に切り替えたりできます。
どちらのタブでも、選んだセッションの作業場所・プロセス状態・観測時刻を上部で確認できます。
更新アイコンを押すと架空の観測が進みます。同じ会話なら選んだタブを維持します。
起動中のプロセスが新しい会話に切り替わると、ツール一覧へ戻り、新しいセッションにフォーカスが移ります。
以前のペインから残る状態には「古い観測記録」が付きます。
架空の CLI と Herdr の観測が食い違うと警告アイコンが表示されます。
「観測の詳細」では取得元ごとの状態・時刻・待機理由と、ログイン先や取得範囲についての補足を確認できます。
作業場所やプロセス状態にポインタを置くと、完全なパスや取得元が分かります。保存作業を取得できない場合も、選んだセッションの状態は表示されます。
「観測の詳細」にフォーカスしている間は Escape で説明を閉じます。
保存作業の一覧では、Escape でフォーカス中の子エージェントの操作を閉じます。そこに閉じる操作がなければ、選択中の子の操作を閉じます。
閉じた子の開閉ボタンにフォーカスが戻ります。どちらにも閉じる操作がなければ、Escape でセッション欄に戻ります。「起動済みセッションに戻る」アイコンも使えます。
実ログを使う場合は、[Claude親セッションの試行](#selected-claude-parent-pilot)を使います。
「Claude の保存作業記録」では、架空の Claude JSONL から操作を表示します。ツールの応答が
記録されたことと、終了コードが確認できたことを区別します。作業名には同じ Apple ヘルパーを使えます。
「サブエージェント」を開くと、架空の記録から照合できた兄弟や入れ子の作業が表示されます。
子ごとの操作と、親からたどった名前を確認できます。
すべての子孫に共通する記録範囲の注記は、見出しに一度だけ表示します。
個別の結果や警告は各カードで確認できます。

Apple SDK 26 以降で[署名付きアプリをビルド](#current-caller-records-trial)すると、同梱の Apple ヘルパーで手動の
「AI 作業名」を利用できます。開発用ビルドでは、別途ビルドしたヘルパーの絶対パスを
`--summary-helper` で指定できます。ユーザーが作業名を求めたときに生成します。送る内容は選択した
架空セッションの操作の説明だけで、セッションやアクターの識別子、時刻、実行結果、エージェントの報告は含めません。
AI 作業名は記録された実行状態や結果を書き換えません。失敗時や利用できない場合は手動で
再試行でき、同じ入力で生成に成功した作業名は再利用します。例やセッションを変えると、
進行中の要求を取り消して古い結果を破棄します。自動生成やクラウドへの自動切替は行いません。

Codex に保存済みのファイル型の ChatGPT ログインで GPT-6 Luna を試すには、架空のタイムラインを
`--activity-demo --luna-codex /absolute/path/to/codex` で起動します。初期選択は「端末内」です。
「GPT-6 Luna」を選んで「AI 作業名」を押すと、架空の操作の種類と連番を Codex 経由で送信します。
Codex の起動を含め、Luna の応答は最長 85 秒待ちます。「作業名の生成を中止」で、モデルの選択を保ったまま待つのをやめられます。中止や時間切れは画面にすぐ反映されますが、生成は裏で続き、利用枠を使うことがあります。ログインの更新を途中で切らないよう、Codex は起動から最長 5 分、終わるまで残します。その間の新しい要求は終了を待つため、待つ間に時間切れになることがあります。アプリの終了後は、この 5 分の上限は効きません。

### Build the optional Apple helper

The [signed bundle build](#current-caller-records-trial) includes and verifies
the Apple helper when using Apple SDK 26 or newer. Launch its executable with
`--activity-demo`. To build the helper separately for a development executable,
use the installed Apple SDK and Swift compiler from this module directory.

```sh
bash native/topic/build.sh /tmp/kagikae-topic-build
KAE_LANG=ja /tmp/kagikae-quota-desktop --activity-demo --summary-helper /tmp/kagikae-topic-build/kagikae-topic-helper
```

Generation requires macOS 26 or newer, Apple Intelligence and an available
on-device model. On an unsupported system, the action reports unavailability
and the observed timeline stays usable. The Apple helper runs on-device.
A helper process uses the system model service, so its own memory is not total
model memory.

Apple SDK 26 以降では下記の署名付きアプリのビルド手順で同梱ヘルパーを検証します。
アプリ内の実行ファイルを `--activity-demo` で起動してください。開発用に別途ビルドする
場合は、導入済みの Apple SDK 26 以降と Swift コンパイラで上記のスクリプトを使います。
生成には macOS 26 以降で Apple Intelligence と端末内モデルが利用可能である必要があります。
利用できなくてもタイムラインは参照できます。クラウドへの自動切替は行いません。
ヘルパー自体のメモリ使用量には、共有されるシステムのモデルサービスは含まれません。

## Current-caller records trial

On macOS, the overview's **Current Codex records** action opens a separate
window for the app's launching Codex task's saved activity records. Standalone
`--activity-current` opens the same view. Start a newly built executable directly
from a command issued by that task to inherit its caller context:

```sh
KAE_LANG=ja /tmp/kagikae-quota-desktop --activity-current
```

For the index-backed trial, build a signed bundle into a new directory using
the installed Apple SDK. Launch its executable from the selected Codex task:

```sh
bash native/index/build.sh /private/tmp/kagikae-indexed
KAE_LANG=ja '/private/tmp/kagikae-indexed/kagikae.app/Contents/MacOS/kagikae' --activity-current
```

For everyday installation and upgrades, use the
[macOS menu-bar quick start](#macos-menu-bar-quick-start). This development build
links the signed helper digests into the main executable and verifies them before
writing the output bundle. The trial resolves the supplied
thread through the Codex SQLite index using the bundled helper. Use canonical
absolute home and store paths with readable, owned database, WAL and
shared-memory files. A missing helper, unsupported index or changed
binding makes the saved records unavailable in the indexed build. If the reader
rejects its binding, start a fresh read by returning and reopening saved activity,
or by closing and reopening the standalone window from the same caller.
The ordinary development build uses the original
bounded filename lookup.

索引を使う試行版は、上のコマンドで署名付きアプリをビルドします。
普段使う常駐版の導入・更新は [メニューバーで使う手順](#macos-menu-bar-quick-start) に従います。
この手順は同梱ヘルパーの検証用ハッシュをアプリ本体に埋め込み、出力前に確認します。対象の
Codexセッションからアプリ内の実行ファイルを直接起動してください。ホームと
保存先はシンボリックリンクを含まない正規の絶対パスを使い、DB・WAL・共有メモリ
ファイルは自分が所有し、読み取れる必要があります。索引ファイルや同梱ヘルパーを
確認できない場合は、記録を取得できません。
取得元の照合に失敗した場合は、元の画面へ戻って作業記録を開き直します。
単独ウィンドウは、いったん閉じて同じ Codex セッションから開き直します。

The resident entry uses the existing app and event loop. Opening it again focuses
the visible records window. **Return to overview** preserves the account, filter
and scroll position and restores focus to **Current Codex records**. Hiding or
closing the records window, returning to the overview or quitting disposes the
source and clears records and working location; reopening creates a fresh view.
Before switch Apply, the app disposes and drains that view and blocks new opens
throughout switch drain and execution. App startup, account selection and opening
management do not read these records. The caller remains the app's launching
context, independently of account selection or the currently focused agent.
See [resident entry acceptance](../docs/ROADMAP.md#activity-timeline-and-local-summaries)
for the checks required before resident rollout.

The separate window reads on opening, on return and every 15 seconds while
focused. It pauses automatic updates during work-name generation and while the
label is shown. Refresh is also available. The inline Sessions view refreshes
on request. A normal desktop or terminal launch may lack caller
context and remains unavailable. Both inherited `CODEX_SESSION_ID` and
`CODEX_THREAD_ID` must be present and equal. The declared `CODEX_HOME`, or the
home's `.codex` default, selects the store; account, directory and newest-file
discovery do not select a session.

The read-only source checks ownership, identity and path binding. It shows fixed
tool categories, request/response times and recorded subagent activity with
incomplete-coverage labels. Select the last-record card to open its details
directly. The header's Back arrow restores focus to the card. The collapsed view
shows counts for reading/search, editing, commands, agent coordination and
remaining records. Agent coordination includes lifecycle notices. The remaining group includes
unclassified code and other tools. Select a count to open the corresponding
category. Observation gaps and recorded failures stay visible. Show all records
removes the filter. Closing the filtered list or pressing Escape returns focus to its count.
Expand the disclosure to see all records in source
order, with a shared heading for adjacent neutral records in the same supported
category. Command outcomes have their own rows. Open a record to see its category
and kind, followed by record and observation times. Missing record time is labelled unknown.
Observation gaps stay visible while the list is
collapsed. A valid supplied working directory's basename is the prominent
working-location heading, including when no tool records are available. When
the Apple helper is missing, a compact label beside the heading marks the
missing work theme. Project and theme
availability and the limits of what the records reveal are in **About
these records**, the circled `i` beside the heading or status. The source caption identifies the launching
session, and the record count remains visible. The record disclosure's accessibility description
also includes the location; its path is available in record details. Missing or
invalid location metadata leaves the location unknown. This does not verify a
project identity, account association or theme, and the directory is not inspected.
Authentication remains unknown. Codex's structured command completion records
can show an explicit exit code in the timeline and its detail. A process exit
does not determine whether a test or task completed. Details exclude raw names,
identifiers, saved-event file paths, commands, output and conversation text.
The latest complete records within a bounded tail are considered. Truncation
and unsupported records remain explicit limits.

Choose **Generate AI task label** below the working location in the open records
window to use the signed bundle's Apple on-device helper. If the helper is
unavailable, **About these records** explains why the action is missing. The
helper receives recent supported operation types. To include validated relative
file targets, pass
`--activity-current-project "$PWD"` when launching the bundle from the project
root. The specified root must match the recorded working directory exactly.
The helper input excludes absolute paths, commands, output and conversation.
Cancel pending generation from either the timeline or an open record.
Refresh or dismissal clears the label and cancels pending generation.

The isolated Luna pilot uses a build with the validated guard digest linked
into the executable. In standalone `--activity-current` mode, pass
`--activity-current-luna-codex` and `--activity-current-luna-catalog` with
the absolute paths of the matching verified artifacts. Open it from the
current authenticated Codex task. The on-device model starts selected.
With **GPT-6 Luna** selected, **Generate AI operation summary** sends the
recent operation types and generated ordinals via Codex. This pilot cannot
save a login renewal: the guard makes the login read-only, so use it only with
a login that is not about to expire, and see the
[concurrency notes](../docs/SECURITY.md#concurrency) for what stays running
after a cancel.

With the verified guard and catalog paths and the reviewed binary SHA-256
already set as shell variables, build into a new output directory:

```sh
MYGO_LDFLAGS="-X github.com/webkaz-labs/kagikae/desktop/internal/topic.guardedLunaBinarySHA256=$verified_luna_sha" \
  bash native/index/build.sh "$output_dir"
KAE_LANG=ja "$output_dir/kagikae.app/Contents/MacOS/kagikae" \
  --activity-current --activity-current-luna-codex "$guarded_codex" \
  --activity-current-luna-catalog "$luna_catalog"
```

The [saved-event retention limits](../docs/SECURITY.md#current-codex-saved-event-trial)
bound the in-memory records and temporary refresh handoff. During refresh, the
previous reading stays visible with a refreshing label; selected details survive
when the same record remains. An unavailable replacement clears the previous
reading. Closing or hiding cancels and drains the read, clears records and closes
the source. A changed or unsafe binding stops
reading without selecting a replacement; reopen from the same task to retry.

Standalone `--activity-current` rejects `--kae-binary`, `--activity-demo`,
`--render`, `--render-view` and `--summary-helper`. The records view does not
start quota collection or connect to a server.
Other operating systems report unavailable.

macOS では、概要の「現在の Codex の記録」から、アプリの起動元 Codex の保存された
作業記録を別のウィンドウで開きます。単独起動の `--activity-current` も同じ画面を
開きます。呼出元の情報を引き継ぐには、新しくビルドした実行ファイルを、その Codex が
実行するコマンドから直接起動します。通常のデスクトップや端末からの起動では、呼出元の情報がなく、
取得できない場合があります。引き継いだ2つの識別子があり、一致することが必要です。
保存先は指定された `CODEX_HOME`、指定がなければホームの `.codex` です。
アカウント・作業先・最新ファイルから対象を推測しません。

常駐版の入口は既存のアプリとイベントループを使い、繰り返し開くと表示中の記録画面へ
フォーカスを移します。「概要に戻る」はアカウント・絞り込み・スクロール位置を保ち、
「現在の Codex の記録」へフォーカスを戻します。記録画面を隠す・閉じる・概要へ戻る・
アプリを終了する際は、取得元と記録・作業場所を破棄し、開き直すと新たに取得します。
切替の実行前にも記録画面を破棄して読取終了を待ち、停止待ちと切替実行中は新たに開けません。
アプリ起動・アカウント選択・管理画面を開く操作では、この記録を取得しません。
対象はアプリ起動元の Codex のままで、選択アカウントや現在フォーカス中のエージェントとは別です。
常駐版への反映前に必要な確認は、[入口の受入条件](../docs/ROADMAP.md#activity-timeline-and-local-summaries)を参照してください。

別ウィンドウを開いた時と戻った時に取得し、フォーカス中は15秒ごとに更新します。
作業名を生成中または表示中は自動更新を止めます。手動で「再取得」もできます。
セッション画面内で開いた記録は「再取得」で更新します。
閉じた状態でも、取得範囲で最後に保存された操作の記録と件数が見えます。最後の記録を選ぶと直接詳細が開き、
ヘッダーの戻る矢印で元のカードにフォーカスが戻ります。
件数は「読み込み・検索」「編集」「コマンド」「エージェント連携」「残りの記録」に分けます。
「エージェント連携」では、連携ツールの呼び出しと、サブエージェントの開始・中断・完了などの活動通知を区別して表示します。
コード未分類とその他のツールは「残りの記録」に含めます。
分類の件数を選ぶと該当する記録を開きます。観測の欠落と記録された失敗は、絞り込んでも表示します。「全件を表示」で解除できます。
絞り込んだ一覧を閉じるか Escape を押すと、選んだ件数にフォーカスが戻ります。
「記録を開く」で保存順にたどれます。同じ分類の呼出・応答・活動通知が続く場合は共通の見出しが付きます。コマンドの結果は単独の行に表示し、どの記録も個別に開けます。
詳細には操作の分類・記録の種類を見出しに出し、その下に記録時刻と観測時刻を表示します。元の時刻がない場合は「記録時刻不明」と表示します。
観測の欠落は閉じた状態でも示します。有効な作業ディレクトリが記録されていれば、
末尾の名前を作業場所の主見出しにし、ツール記録がない場合も表示します。作業場所の
見出しの横には、同梱ヘルパーを利用できない場合に「テーマ未取得」と表示します。一覧を閉じているときは、最後の保存記録を見出しの下で確認できます。
見出しや状態表示の横にある丸囲みの `i` を開くと、PJ・テーマの取得状況や作業内容・ログイン先について分かる範囲を確認できます。
取得元の説明でアプリを起動した Codex セッションを示し、記録数も表示します。
記録を開閉する親コントロールのアクセシビリティ説明にも作業場所を含め、詳細ではパスを確認できます。
場所の情報がないか無効な場合は不明のままです。PJの同一性・アカウントとの対応・テーマを確定するものではなく、
そのディレクトリの中身は調べません。ログイン先は不明です。Codex が終了コードを明示した
コマンドは、タイムラインと詳細で確認できます。テストや作業の完了は終了コードから判定しません。
詳細には生のツール名・識別子・記録ファイルの場所・コマンド・出力・会話を含めません。
容量を制限した末尾から完全な記録を選び、欠落や未対応の記録を表示します。

署名付きアプリで記録画面を開き、作業場所の下にある「AI 作業名を生成」を選ぶと、Mac 内蔵モデルが
直近の対応する操作の種類から作業名を生成します。同梱ヘルパーを利用できない場合は「この記録について」で
確認できます。ファイルの相対パスも使う場合は、プロジェクトのルートから
`--activity-current-project "$PWD"` を付けて起動します。指定したルートは記録された作業ディレクトリと
完全に一致する必要があります。絶対パス・コマンド・出力・会話はモデルに渡しません。
生成中は、タイムラインと個別の記録のどちらからでも中止できます。
再取得を始めるか画面を閉じると、生成中の要求を取り消し、作業名を消去します。

Luna の隔離試用には、検証済みガードのハッシュを埋め込んだビルドを使います。
ログイン済みの Codex セッションから単独の `--activity-current` を起動し、
`--activity-current-luna-codex` と `--activity-current-luna-catalog` に
対応する検証済みファイルの絶対パスを渡します。初期選択は端末内モデルです。
「GPT-6 Luna」を選び「AI で操作を要約」を押すと、最近の操作の種類と連番を Codex 経由で送ります。
この試用ではログインを読み取り専用にするため、ログインの更新を保存できません。期限が近くないログインでだけ使ってください。中止後に残る処理は[同時実行の注記](../docs/SECURITY.md#concurrency)を参照してください。
検証済みのハッシュとファイルのパスをシェル変数に設定して、上のビルド・起動コマンドを使います。

記録は端末内のメモリだけに保持し、[保存記録の保持上限](../docs/SECURITY.md#current-codex-saved-event-trial)を適用します。
再取得中は前回の記録であることを明示して表示を残し、同じ記録が残れば選択した詳細も維持します。
再取得に失敗した場合は前回の表示を消します。画面を閉じる・隠す際は取消しと読取終了を待ち、記録を破棄します。
保存先の対応が変わるなど安全に確認できない場合は停止し、別の記録へ切り替えません。
同じ Codex から開き直すと再試行できます。単独起動の `--activity-current` と
`--kae-binary`・`--activity-demo`・`--render`・`--render-view`・`--summary-helper` は併用できません。
記録画面から利用枠の計測・サーバー接続は開始しません。
ほかの OS では取得不能と表示します。

## Supplied Claude session list

On macOS, open a one-time snapshot from a list you supply on stdin:

```sh
claude agents --json | KAE_LANG=ja /tmp/kagikae-quota-desktop --claude-sessions-pilot
```

Run the Claude command in the existing configuration you want to inspect.
Claude Code can initialize an empty configuration when run there. The window
shows reported locations and statuses with the time the app received the
list. Use the search field or ⌘F to filter multiple rows by working directory.
Rows with the same short location name are numbered in the supplied list's
order. Open a row's location control to see the full reported path.
The app accepts the list option by itself and discards the snapshot
when the window closes, hides or minimizes. Configuration-root verification
and saved activity use separate source bindings. [Claude CLI reference](https://code.claude.com/docs/en/cli-reference)

For the connected menu-bar app, supply the list on stdin and open
**Sessions → Claude**. The Management window releases the list when you close,
hide or minimize it.

```sh
claude agents --json | KAE_LANG=ja /tmp/kagikae-quota-desktop \
  --kae-binary /absolute/path/to/kae --claude-sessions-observation
```

macOS では `--claude-sessions-pilot` で、渡したセッション一覧を一度だけ表示できます。Claude CLI は
確認したい既存の設定で実行してください。空の設定を指定すると、Claude側で初期化される
場合があります。アプリは作業場所・状態・取り込み時刻を表示します。複数行あるときは
検索欄か ⌘F で作業ディレクトリを絞り込めます。同じ短縮名の作業場所には取り込み順に番号が付きます。
フルパスは各行の作業場所から表示できます。
閉じる・隠す・最小化で一覧を破棄
します。保存された作業記録を開くには、別途セッションとの照合が必要です。

CLI 接続済みのメニューバー版では、2つ目のコマンドで一覧を渡し、「セッション →
Claude」を開きます。管理画面を閉じる、隠す、最小化する操作で一覧を破棄します。

## Selected Claude parent pilot

On macOS, launch the app with `--claude-parent-pilot` and pass one JSON
descriptor on standard input. This opens the Management window for one supplied
Claude observation. Use this flag by itself and close input after the object.

```sh
KAE_LANG=ja /tmp/kagikae-quota-desktop --claude-parent-pilot < descriptor.json
```

To open the same observation from the menu bar, supply it when starting a
CLI-connected app, then choose **Sessions → Claude**.

```sh
KAE_LANG=ja /tmp/kagikae-quota-desktop --kae-binary /absolute/path/to/kae \
  --claude-parent-observation < descriptor.json
```

To show the parent above a supplied session list in the same tab, pass both
`--claude-parent-observation` and `--claude-sessions-observation`. Supply one
JSON object on stdin with the existing descriptor as `parent` and the
`claude agents --json` array as `sessions`. Only the independently bound parent
offers saved activity.

The app shows the supplied observation time. When the Sessions shortcut lands
on this Claude observation, it expands the row and focuses **Open saved activity**
if the binding is available. Activating that action reads the saved activity.
Leaving the activity view clears its records.

The descriptor contains `observation` and `binding`. For saved activity,
provide independently verified launch evidence for the selected observation.
Add an optional `project_label` to the parent descriptor, for example
`"side-project"`, to name its card and parent and child timelines. With both
options, put the label inside `parent`.
Use a single display name of up to 80 characters without a path or surrounding spaces.
For an original Herdr binding, use the same complete lowercase Claude UUID,
canonical absolute launch directory and configuration root, and exact
component below `projects/` in both objects.

| Object | Fields |
|---|---|
| `observation` | `source` (`herdr` or `statusline`), `status` (`busy`, `waiting` or `idle` for Herdr, `unknown` for status line), `observed_at` (RFC 3339), `session_id`, `launch_cwd`, `config_root`, `project_component` |
| `binding` (original Herdr format) | `session_id`, `launch_cwd`, `config_root`, `project_component` |

As an alternative, `binding` can carry a reduced Claude status-line object
containing only `session_id`, `workspace.project_dir` and `transcript_path`.
Keep all the launch fields in `observation`, verified independently of the
status line. The app checks the ID, original project directory and exact
transcript path against that observation before offering saved activity.
[Claude status-line fields](https://code.claude.com/docs/en/statusline#available-data)

For one standalone Claude session, use `source: "statusline"` and
`status: "unknown"` in `observation` with its independently verified launch
fields. Supply the three reduced status-line fields as `binding`. The same
actions open the verified parent in the standalone and connected views.
Child logs are available only through the separate Herdr trial.

For a status-only Herdr observation, set `binding` to `null` and omit `config_root`
and `project_component` from `observation`. The expanded row explains that no
verified saved-record location was supplied. If a supplied binding differs
from the observation, it shows a mismatch and keeps the status visible.
The parent descriptor is limited to 16 KiB.

When the binding matches, expand the row and select **Open saved activity**
to read the selected parent log. The operation type, recorded time
and recorded result remain visible until you leave the view. The reader uses
the [approved pilot scope](../docs/SECURITY.md#claude-parent-saved-activity-pilot).
If the retrieved records contain no supported operations, the view says so.
When several operation types are present, select a count to filter the parent
or child records. Returning from the child restores the parent's filter.
The timeline shows recorded subagent requests and launches with their times.
A launch leaves the outcome unknown. A matching request and launch share one
row when they are adjacent.

When a Herdr parent read verifies a direct delegation, **Subagents** shows
the count of recorded direct launches. Expand it for numbered choices with
the launch time and an unknown outcome. The tooltip and accessibility
description identify the parent Claude record as the source. Selecting a
child opens its saved activity and consumes the trial's single selection.
Use **Back to parent saved activity** to return and clear the child view.

macOS で `--claude-parent-pilot` を単独で指定し、標準入力から JSON を1件渡すと、提供した
Claude の観測1件を管理画面で開きます。メニューバー版では、上の `--claude-parent-observation` で
同じ JSON を渡し、「セッション → Claude」を開きます。観測時刻も表示します。
親セッションを一覧と同時に表示するには、`--claude-parent-observation` と
`--claude-sessions-observation` の両方を指定します。標準入力に JSON オブジェクトを1件渡し、
`parent` に親の記述子、`sessions` に `claude agents --json` の配列を入れます。
親は一覧の上に表示され、保存した作業記録は照合済みの親からだけ開けます。
「セッション」からこの Claude の観測を開くと、行が展開されます。照合済みの保存先があれば
「保存した作業記録を開く」にフォーカスが移り、その操作で記録を読み込みます。
親セッションの行と親子のタイムラインにプロジェクト名を表示するには、親の記述子に
`"project_label": "side-project"` のように表示名を指定します。両方のオプションを使う場合は
`parent` の中に指定します。表示名は80文字以内で、改行、パス、前後の空白は使えません。
親の記述子は16 KiBまでです。
Herdr の稼働状態だけを表示するには、`binding` を `null` にし、
`observation` の `config_root` と `project_component` を省きます。行を展開すると、照合済みの保存先が
指定されていないことを表示します。指定した情報が一致しない場合は、その旨と稼働状態を表示します。

従来の Herdr の形式では、`observation` と `binding` に同じ起動情報を指定します。完全な
UUID、起動ディレクトリ、設定ルート、`projects/` 直下のディレクトリ名を照合します。

`binding` には、Claudeのステータスラインから `session_id`、
`workspace.project_dir`、`transcript_path` だけを抜き出した JSON も使えます。
`observation` には独立して確認した起動情報を渡してください。ID・起動時の作業
ディレクトリ・保存記録のパスがすべて一致した場合に、保存記録を開く操作が表示されます。

Herdr を使わない Claude では、起動情報を独立に確認した `observation` に
`source: "statusline"` と `status: "unknown"` を指定し、ステータスラインの3項目を
`binding` に渡します。単独・接続済みのどちらの画面でも、照合済みの親の記録を開けます。
子ログを開く機能は Herdr での試行が対象です。

「保存した作業記録を開く」を選択すると親の記録を読み取り、操作の種類・記録時刻・
記録された結果を表示します。画面を離れると記録を破棄します。
取得した記録に表示できる操作がない場合は、その旨を表示します。
複数の種類がある場合は、読み取り・検索・編集・コマンド・サブエージェントへの委譲の件数から表示を絞り込めます。
子の記録にも同じ操作があり、親に戻ると親の絞り込みが復元されます。
委譲の依頼と起動を記録時刻付きで表示します。起動後の結果は不明として扱い、対応する依頼と起動が連続するときは1行にまとめます。

Herdr の親の記録から直属の委譲を確認できた場合は、「サブエージェント」に起動記録の件数を表示します。
開くと、番号・記録上の起動時刻・結果不明の状態を確認できます。ツールチップと読み上げ用の説明には、
Claude の親セッションの保存記録が取得元であることも表示します。
この試行で選べる子は1件です。「親セッションの保存記録へ戻る」を選ぶと、子の表示を破棄して親の記録に戻ります。
