# kagikae Desktop: build, run and release staging

Running the app from source, preview windows, keeping a Mac awake for a test session and staging a release bundle. Part of [kagikae Desktop](README.md).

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
Tool headings and filters use supplied Claude, OpenAI and GitHub Copilot artwork, with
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
reading's time, source and age open **Reading and authentication**. Body text writes times in a short form, and the exact times are in tooltips and accessibility descriptions, in Management as well: the saved login deadline and check time, the previous windows and remembered periods in **Reading and authentication**. [CLI connection and collection](ACCOUNTS.md#cli-connection-and-collection)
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
the last preview window exits unless a switch is in flight (see [Explicit global account switch](ACCOUNTS.md#explicit-global-account-switch)). If tray
creation fails, the app opens that preview. The shell's locale override and
the System, Light and Dark selection apply to the current launch. The macOS
menu-bar app saves the window background and menu-bar quota preferences.
The collection choice described in [CLI connection and collection](ACCOUNTS.md#cli-connection-and-collection) is saved separately. No login item is installed.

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
`X.Y.Z` as the bundle version, and the app embeds it as the version Settings
shows; any other build shows as a local build. The build writes no local
install or XDG and mise settings keys, and the app must pass
`native/index/verify-bundle.sh --public X.Y.Z` against the given CLI. The
result is ad-hoc signed and is not a release: it has no Developer ID,
notarization or installation. Without `--release`, the build is unchanged.
Check the staged app against the verified CLI archive with
[Desktop app pairing](../docs/DISTRIBUTION-VERIFY.md#desktop-app-pairing).

Apple Silicon 向けの配布物を確認するときは、上のようにリリースの版と
署名済み arm64 CLI を渡します。CLI はそのまま同梱します。
アプリの版は MyGo が `X.Y.Z` に設定し、設定画面に出す版としてアプリにも埋め込みます。
それ以外のビルドはローカルビルドと表示します。ローカル導入用の印や XDG・mise の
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
