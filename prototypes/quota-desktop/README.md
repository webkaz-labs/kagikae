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
go test ./...
go vet ./...
go mod verify
go build -o /tmp/kagikae-quota-desktop .
```

The default screen uses synthetic `main`/`side` accounts. It makes no account or
credential reads. Select an account, filter by tool, use Tab and Enter/Space,
and choose System/Light/Dark. Account rows show a separate duration, used
percentage and meter for every window. Old readings use neutral meters with a
stale label; missing readings show an empty outlined placeholder. Narrow windows
stack the list above the details;
scroll to reach all content. Closing the last window exits the app. Locale and
theme choices are temporary and are not written to settings.

To enable the separate **Read live accounts** button:

```sh
go run . --kae-binary /absolute/path/to/kae
```

Startup still shows synthetic accounts. Only clicking that button runs the fixed
`kae ls account --json` command, with a 20-second timeout and a 1 MiB output
limit. The command uses that binary's current environment and normal account
lookup; it can update the CLI's usage cache or make its normal usage request.
Read CLI again respects that cache; it does not force a provider request.
Only tool/account/active/usage fields are projected in memory. No account dump is
saved; upstream stderr and parse diagnostics are replaced with fixed errors.
Failures retain the previous readings and mark them stale. No switching,
credential mutations, notifications or background polling are provided. Display
ages/countdowns update once per minute; expired windows disappear. No reading
means unknown capacity.

Offline visual inspection uses only synthetic data:

```sh
/tmp/kagikae-quota-desktop --render /tmp/quota-light.png
KAE_LANG=ja /tmp/kagikae-quota-desktop --render /tmp/quota-dark.png --dark
KAE_LANG=ja /tmp/kagikae-quota-desktop --render /tmp/quota-narrow.png --width 600
```

Render refuses `--kae-binary`. UI tests run in memory and never call a live
provider. Build and tester success do not establish actual desktop rendering,
platform accessibility integration, packaging or signing; open the built demo
window as the separate acceptance step. Repository smoke isolation is described
by [../../scripts/smoke-env.sh](../../scripts/smoke-env.sh).

## 日本語

MyGo v0.9.1のネイティブUIを使う、独立したGoモジュールの試作です。
通常起動では架空の`main`/`side`を表示します。`KAE_LANG=ja go run .`で
日本語表示になります。テーマはシステム・ライト・ダークから選べます。
一覧でも期間ごとの使用率を独立したメーターで確認できます。古い記録は
ラベルと無彩色のメーターで示し、記録なしは空の枠で示します。
狭い画面では一覧と詳細が縦に並び、スクロールして確認できます。
最後のウィンドウを閉じると終了します。設定は保存しません。

`--kae-binary /absolute/path/to/kae`を指定すると「実データを取得」が現れます。
起動だけでは取得せず、押したときに限り`kae ls account --json`を実行します。
CLIの通常の使用量キャッシュ更新や通信は発生しえます。再取得もCLIのキャッシュに
従い、通信を強制しません。取得失敗時は前回の情報を古い情報として残します。
アカウントの切り替え・認証情報の変更・通知・定期取得は行いません。
各期間の上限は独立して表示し、アカウント間の残量を合算しません。
情報がない場合は残量不明です。画像出力とテストは架空データのみを使います。
