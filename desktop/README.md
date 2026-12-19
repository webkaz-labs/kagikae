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

## Where to read next

- [BUILD.md](BUILD.md): run from source, preview windows, release staging.
- [ACCOUNTS.md](ACCOUNTS.md): Codex sessions, CLI connection and collection, account switching, ChatGPT apps ([日本語](ACCOUNTS.ja.md)).
- [NATIVE-ACCEPTANCE.md](NATIVE-ACCEPTANCE.md): MyGo Automation and the native visual review.
- [PREVIEWS.md](PREVIEWS.md): fictional activity preview and the Apple helper.
- [PILOTS.md](PILOTS.md): Codex and Claude record pilots.
- [DESIGN.md](DESIGN.md): visual and interaction acceptance.
