package l10n

// jaWarnings renders the text after `kae: warning:`, `kae: note:` and the bare `kae:`
// line that continues a warning, with the message values those lines embed (a
// refusal reason, a remedy, a consequence). Keys are grouped by source file.
var jaWarnings = map[string]string{
	"some directory bindings could not be inspected":                                                                "一部のディレクトリの固定設定を確認できませんでした",
	"could not verify or update Claude plugin files; run: kae pin-plugins status":                                   "Claude のプラグインのファイルを確認または更新できませんでした。kae pin-plugins status を実行してください",
	"Claude pin plugin %s is %s; check with kae pin-plugins status and run kae pin-plugins apply in this directory": "Claude の固定ディレクトリ用プラグイン %s の状態は %s です。kae pin-plugins status で確認し、このディレクトリで kae pin-plugins apply を実行してください",
	"%s switching is stopped, so kae cannot log account %s in again (see docs/ADAPTERS.md)":                         "%[1]s の切替は停止中のため、kae はアカウント %[2]s にログインし直せません（docs/ADAPTERS.md を参照）",
	"%s switching is stopped, so kae captures no %s account; no command re-captures it (see docs/ADAPTERS.md)":      "%[1]s の切替は停止中のため、kae は %[2]s のアカウントを取り込みません。取り込み直すコマンドはありません（docs/ADAPTERS.md を参照）",
	// resume.go.
	"This conversation belongs to another account, so kae continues it in a copy. The original conversation stays.": "別のアカウントの会話なので、コピーして続けます。元の会話は残ります。",
	"Another Codex has this conversation open. Close it there, then run kae resume codex again.":                    "この会話はほかの Codex で開いています。そちらで閉じてから、kae resume codex をもう一度実行してください。",
	"kae could not read the saved login of codex/%s, so its conversations show no account.":                         "codex/%s の保存済みのログインを読み取れないため、その会話の始めたアカウントは表示しません。",
	"kae could not read the names of some conversations, so the list shows their first message: %v":                 "一部の会話の名前を読み取れないため、最初の発言を表示します: %v",
	"kae could not read the registered accounts, so the list does not say who started a conversation: %v":           "登録済みのアカウントを読み取れないため、会話を始めたアカウントは表示しません: %v",
	// ops.go: a tool left out of a profile-wide operation.
	"skipping %s, which cannot be switched here (%v); the other tools are applied. To silence this, run: kae profile unset %s %s (or set enabled = false under [tools.%s])": "%[1]s はここでは切り替えられないため除外します（%[2]v）。ほかのツールは適用します。この警告を止めるには kae profile unset %[3]s %[4]s を実行してください（または [tools.%[5]s] に enabled = false を設定します）。",
	"skipping %s in backup %s, which cannot be restored here (%v); the other tools are restored":                                                                            "バックアップ %[2]s の %[1]s はここでは復元できないため除外します（%[3]v）。ほかのツールは復元します。",
	// relogin_claude_in_place.go.
	"kae could not remove the temporary copy of a new login of claude/%s; nothing uses it, and the next re-login of the account tries again. To remove it yourself, delete the Keychain item %q and the directory %s": "claude/%s の新しいログインの一時的なコピーを削除できませんでした。このコピーを使うものはなく、そのアカウントの次の再ログインでもう一度削除を試みます。自分で削除するには、キーチェーンの項目 %q とディレクトリ %s を削除してください",
	// claude_credential_source.go.
	"kae could not update its record of the managed Claude login %s uses: %v":                                                                              "%s が使う管理対象の Claude ログインの記録を kae は更新できませんでした: %v",
	"could not update the bindings that use the managed Claude login of claude/%s: %v":                                                                     "claude/%s の管理対象のログインを指す固定の内容を更新できませんでした: %v",
	"kae could not record that claude/%s now uses the managed login under its own name: %v; to record it, run: %s":                                         "claude/%s が自分の名前の下の管理ログインを使うようになったことを記録できませんでした: %v。記録するには %s を実行してください",
	"%s now names the selected managed Claude login of claude/%s, but kae could not record it; the previous login stays referenced until you run: %s":      "%s は claude/%s の選択中の管理対象の Claude ログインを指すようになりましたが、kae はそれを記録できませんでした。%s を実行するまで、以前のログインは参照中として残ります",
	"the global isolated Claude home still names the previous managed login of claude/%s; kae could not update it; to adopt the selected login, run: %s":   "グローバル独立環境の Claude ホームは claude/%s の以前の管理対象のログインを指したままです。kae は更新できませんでした。選択中のログインに切り替えるには %s を実行してください",
	"the Claude user settings still name the previous managed login of claude/%s; kae could not update them; to point them at the selected login, run: %s": "Claude のユーザー設定は claude/%s の以前の管理対象のログインを指したままです。kae は更新できませんでした。選択中のログインを指すには %s を実行してください",
	"the new managed login of claude/%s is selected, but ordinary Claude terminals do not use it yet: %v; to point them at it, run: %s":                    "claude/%s の新しい管理ログインを選択しましたが、通常の Claude の端末はまだそれを使っていません: %v。新しい管理ログインを指すには %s を実行してください",
	"the new managed login of claude/%s is selected, but ordinary Claude terminals do not use it yet: %v":                                                  "claude/%s の新しい管理ログインを選択しましたが、通常の Claude の端末はまだそれを使っていません: %v",
	"%s still names the previous managed Claude login of claude/%s; kae could not update it; to adopt the selected login, run: %s":                         "%s は claude/%s の以前の管理対象の Claude ログインを指したままです。kae は更新できませんでした。選択中のログインに切り替えるには %s を実行してください",
	"kae could not update its record of the managed Claude login %s uses: %v; to record it again, run: %s":                                                 "%s が使う管理対象の Claude ログインの記録を kae は更新できませんでした: %v。記録し直すには %s を実行してください",
	"could not record the post-switch check of this switch; kae sessions codex reports its sessions unverified":                                            "この切替の後の確認を記録できません。kae sessions codex ではこの切替のセッションを未確認と表示します",
	"Codex: the turn check set the managed daemon's client name until its next restart.":                                                                   "Codex: ターンの確認で管理デーモンのクライアント名が設定されました。次にデーモンを再起動するまで保持されます。",
	"Waiting for active Codex turns (%d seconds elapsed).":                                                                                                 "実行中の Codex ターンが終わるのを待っています（%d 秒経過）。",
	// claude_plaintext_move.go.
	"moved the plaintext Claude credential at %s into preservation %s; Claude with Keychain access does not read it; to put it back, run: kae preservation restore %s":          "平文の Claude 認証情報 %s を保全記録 %s に移しました。キーチェーンを使える Claude はこのファイルを読みません。戻す場合は kae preservation restore %s を実行してください",
	"the plaintext Claude credential at %s holds a login of %s newer than kae's snapshot; kae keeps the file until it can import that login; see docs/CLI.md Recovery guidance": "平文の Claude 認証情報 %s には、kae のスナップショットより新しい %s のログインがあります。kae はこのログインを取り込めるようになるまでファイルを残します。docs/CLI.md の Recovery guidance を参照してください",
	"the plaintext Claude credential at %s changed while kae was moving it, so kae left it in place; preservation %s keeps the copy kae read":                                   "平文の Claude 認証情報 %s は kae が移している間に変わったため、そのまま残しました。kae が読んだ内容は保全記録 %s にあります",
	"Claude started renewing the plaintext credential at %s while kae was moving it, so kae left it in place; preservation %s keeps the copy kae read":                          "kae が移している間に Claude が平文の認証情報 %s の更新を始めたため、そのまま残しました。kae が読んだ内容は保全記録 %s にあります",
	"kae could not move the plaintext Claude credential at %s, so it is left in place":                                                                                          "平文の Claude 認証情報 %s を移せなかったため、そのまま残しました",
	"a plaintext Claude credential kae was moving is still at %s; compare it with kae preservation list before removing it":                                                     "kae が移している途中だった平文の Claude 認証情報が %s に残っています。削除する前に kae preservation list と照らし合わせてください",
	// preservation.go.
	"kae could not take back its record that the plaintext Claude credential at %s was put back; launches leave that file in place until it is gone": "平文の Claude 認証情報 %s を戻したという kae の記録を取り消せませんでした。そのファイルがなくなるまで、起動時に kae はこのファイルを移しません",
	// claude_keychain_access.go.
	"kae could not check the login Keychain (%s); starting Claude anyway":               "kae はログインキーチェーンを確認できませんでした（%s）。このまま Claude を起動します",
	"kae could not check the login Keychain in the last minute; starting Claude anyway": "kae は直前の 1 分以内にログインキーチェーンを確認できませんでした。このまま Claude を起動します",
	// run_codex_config.go.
	"kae kept %s, where a lock is held or something other than Codex writer locks is there, so the conversations of this account stay apart from those of the shared Codex home for now. Quit every Codex of this account, move anything else out of it, then start one again": "%s を残しました。使用中のロックか Codex の書き込みロック以外のものがあるため、このアカウントの会話は、共有の Codex ホームの会話とまだ分かれたままです。このアカウントの Codex をすべて終了し、ほかのものを外へ移してから、起動し直してください",
	"kae kept %s, where a lock is held or something other than Codex writer locks is there, so the conversations of this account are not kept off those of the shared Codex home. Quit every Codex of this account, move anything else out of it, then start one again":        "%s を残しました。使用中のロックか Codex の書き込みロック以外のものがあるため、このアカウントの会話は共有の Codex ホームの会話と排他されません。このアカウントの Codex をすべて終了し、ほかのものを外へ移してから、起動し直してください",
	"The Codex login for %s needs renewal. Approve in Chrome to continue launching Codex.": "%s の Codex 認証を更新します。Chrome で承認すると起動を続けます。",
	"Login complete. Starting Codex.":                                                             "ログイン完了。Codex を起動しています。",
	"Starting Codex and waiting for its app-server.":                                              "Codex を起動しています。app-server の接続待ちです。",
	"Waiting for the Codex app-server (%d seconds elapsed).":                                      "Codex app-server の接続を待っています（%d 秒経過）。",
	"Waiting for another Codex launch or the previous app-server to finish (%d seconds elapsed).": "別の Codex の起動か、前回の app-server の終了を待っています（%d 秒経過）。",
	"Codex is still finishing an authentication refresh for codex/%s, so kae left it running. Until it exits, usually within two minutes, other kae commands for Codex stop with exit code 4.": "codex/%s の認証のリフレッシュを Codex が続けているため、kae は実行したままにしました。終わるまで（通常 2 分以内）、Codex を対象にしたほかの kae の操作は終了コード 4 で止まります。",
	"Codex is indexing conversation history.":                "Codex が会話履歴を索引化しています。",
	"waiting for the app-server to accept connections":       "app-server の接続待ち",
	"preparing the account and shared app-server":            "アカウントと共有 app-server の準備",
	"starting the app-server process":                        "app-server のプロセス起動",
	"connecting the terminal to the app-server":              "端末と app-server の接続",
	"The Codex app-server startup failed.":                   "Codex app-server を起動できませんでした。",
	"Codex startup was canceled.":                            "Codex の起動をキャンセルしました。",
	"Codex startup timed out.":                               "Codex の起動がタイムアウトしました。",
	"The Codex app-server exited with code %d.":              "Codex app-server が終了しました（終了コード %d）。",
	"The Codex app-server was terminated by signal %d.":      "Codex app-server がシグナル %d で終了しました。",
	"Codex could not load its configuration.":                "Codex は設定を読み込めませんでした。",
	"Codex could not initialize its local session database.": "Codex は端末内のセッションデータベースを初期化できませんでした。",
	"Codex timed out waiting for the conversation index.":    "Codex の会話履歴の索引化がタイムアウトしました。",
	"The Codex executable could not be found.":               "Codex の実行ファイルが見つかりませんでした。",

	// claude_login_browser.go.
	"could not set the Chrome browser for %s/%s":                  "%s/%s のログインに使うブラウザーを設定できませんでした。",
	"Chrome profile %s (%s) is unavailable for %s/%s":             "%[3]s/%[4]s の Chrome プロファイル %[1]s（%[2]s）を利用できません。",
	"could not open the selected Chrome profile for Claude login": "Claude のログインに使う Chrome プロファイルを開けませんでした。",

	// backup.go.
	"could not resolve current %s artifacts (%v); the pre-rollback backup covers only what this backup recorded, and a stale %s identity cache is left unchanged — fix that, then %s": "現在の %s の認証要素を解決できませんでした（%v）。ロールバック前のバックアップはこのバックアップが記録した範囲しか対象にならず、古い %s のログイン中アカウントの記録はそのまま残ります。原因を解消してから、%s。",

	"backup %s recorded %s/%s as the active account and that snapshot is no longer captured, so kae is leaving %s with no active account rather than naming one that no longer exists; %s": "バックアップ %s は %s/%s を現在有効なアカウントとして記録していますが、そのスナップショットはもう登録されていません。そのため kae は、存在しないアカウントを指す代わりに、%s の有効なアカウントを未設定のままにします。%s。",

	// companion.go.
	"could not resolve the %s token's login for drift detection; expected_login left unset": "%s のトークンのログインを解決できなかったため、トークンの取り違えを検出するための expected_login は未設定のままです。",
	// dircred.go.
	"kae cannot bind %s's credential to this directory, so %s may have no login here until you log in inside it (its settings and sessions are still isolated)": "kae は %s の認証情報をこのディレクトリに固定できないため、このディレクトリ内でログインするまで、ここでは %s にログインがない場合があります（設定とセッションは引き続き独立しています）。",

	"%s/%s has no captured credential, so this directory binds %s without one; %s; then re-bind this directory": "%s/%s には登録済みの認証情報がないため、このディレクトリは %s を認証情報なしで固定します。%s。そのあと、このディレクトリを固定し直してください。",

	"%s — so kae kept it rather than replacing it: the store is %s/%s's and shared, so a copy in it is not this bind's to spend; until you log in inside this directory it will run that other account": "%s。そのため kae はそのコピーを置き換えずに残しました。このストアは %s/%s のものとして共有されており、中にあるコピーはこの固定が使ってよいものではありません。このディレクトリ内でログインするまで、このディレクトリは別のアカウントで動作します。",

	"%s — so kae kept it rather than replacing it: the store is %s/%s's and shared, so a copy in it is not this bind's to spend": "%s。そのため kae はそのコピーを置き換えずに残しました。このストアは %s/%s のものとして共有されており、中にあるコピーはこの固定が使ってよいものではありません。",

	"%s, so this write replaces it": "%s。そのため、この書き込みでそのコピーを置き換えます。",

	"the %s identity cache in this directory still names the account it was bound to before, and kae could not remove it (%v), so the next bind may read it as this directory's own and replace the credential kae just kept; in this directory, run: kae relogin %s": "このディレクトリの %s のログイン中アカウントの記録は以前に固定していたアカウントを指したままで、kae は削除できませんでした（%v）。そのため次に固定するとき、このディレクトリ自身のものと読み取られて、kae がいま残した認証情報を置き換えるおそれがあります。再ログイン: kae relogin %s（このディレクトリで実行します）",

	"could not apply %s's identity cache for account %s in this directory (%v); %s may display another account until you log in inside it": "このディレクトリで、アカウント %[2]s 用の %[1]s のログイン中アカウントの記録を適用できませんでした（%[3]v）。このディレクトリ内でログインするまで、%[4]s が別のアカウントを表示することがあります。",

	"could not migrate the pre-split %s credential in %s (%v); any copy still there is one nothing reads, and a refresh of it elsewhere would invalidate this account's": "分割前の %s の認証情報（%s）を移行できませんでした（%v）。まだそこに残っているコピーはどこからも読まれず、別の場所でそれをリフレッシュすると、このアカウントの認証情報が無効になります。",

	// dircred_checks.go.
	"to verify the bound account, in that directory run: kae status; stop other sessions using that account's credential; to log in inside that directory as the bound account, run: cd %s && kae relogin %s": "固定したアカウントを確認するには、そのディレクトリで kae status を実行してください。そのアカウントの認証情報を使っている他のセッションを止めてください。再ログイン: cd %s && kae relogin %s（そのディレクトリで、固定したアカウントとして実行します）",

	"a plaintext Claude credential is at %s; Claude started without Keychain access runs on it instead of the selected account; see docs/CLI.md Recovery guidance": "平文の Claude 認証情報が %s にあります。キーチェーンを使えない状態で起動した Claude は、選んだアカウントではなくこのファイルで動きます。docs/CLI.md の Recovery guidance を参照してください",

	// dircred_harvest.go.
	"kae could not read or date the %s credential in %s — nor tell which account it belonged to — so it is deleted without being kept anywhere; if that was a working login in a shape kae does not recognize, it is lost": "kae は %s の認証情報（%s）を読み取れず、新旧も判断できず、どのアカウントのものかも分からなかったため、どこにも残さず削除します。kae が認識できない形式の有効なログインだった場合、そのログインは失われます。",

	"kae cannot read or date the %s credential in %s, so it is left in place instead of deleted (a payload kae cannot judge may still be a working login); removing it tears the binding down too, so re-bind afterwards; if it is spent, in that directory run: kae unpin --purge": "kae は %s の認証情報（%s）を読み取れず新旧も判断できないため、削除せずそのまま残します（kae が判断できない中身でも、有効なログインの可能性があります）。削除すると固定も解除されるので、そのあとで固定し直してください。もう使えないものであれば、そのディレクトリで kae unpin --purge を実行してください。",

	"kae cannot tell which account the %s credential in %s belongs to, so it is left in place instead of deleted": "kae は %s の認証情報（%s）がどのアカウントのものか判断できないため、削除せずそのまま残します。",

	"account %s/%s no longer exists, so the %s credential this directory held for it is deleted without being kept anywhere (%s)": "アカウント %s/%s はもう存在しないため、このディレクトリがそのアカウント用に保持していた %s の認証情報（%s）は、どこにも残さず削除します。",

	"account %s/%s no longer exists, so the %s credential this directory held for it is left in place instead of deleted (%s); to remove it, run: kae unpin --purge, or re-bind to the account that holds it now and it is harvested": "アカウント %s/%s はもう存在しないため、このディレクトリがそのアカウント用に保持していた %s の認証情報（%s）は、削除せずそのまま残します。削除するには kae unpin --purge を実行してください。または、いまそれを保持しているアカウントに固定し直すと、退避されます。",

	"could not read snapshot %s/%s to harvest into, so the %s credential in %s is left in place instead of deleted (%v)": "退避先のスナップショット %s/%s を読み取れなかったため、%s の認証情報（%s）は削除せずそのまま残します（%v）。",

	"kae could not write it into that snapshot": "kae がそのスナップショットに書き込めなかった",

	"leaving the %s credential in %s in place instead of deleting it: it is newer than snapshot %s/%s and %s": "%s の認証情報（%s）は、スナップショット %s/%s より新しい一方で、%sため、削除せずそのまま残します。",

	"kae could not tell what reads the %s credential for %s/%s, so it did not harvest it before the rename; if a bound directory or an isolated home held a newer copy it stays under the old name (%s)": "kae は %[2]s/%[3]s の %[1]s の認証情報を何が読んでいるか判断できなかったため、アカウント名の変更前に退避しませんでした。固定したディレクトリか独立環境のホームにより新しいコピーがあった場合、それは古い名前（%[4]s）のまま残ります。",

	"%s; the rename leaves that copy under the old name, and re-binding will not reach it": "%s。アカウント名を変更しても、そのコピーは古い名前のまま残り、固定し直してもそこには届きません。",
	"so this bind leaves it in place": "この固定ではそのコピーをそのまま残します",
	"and this bind replaces it":       "この固定ではそのコピーを置き換えます",

	"the %s credential in %s belongs to an account other than %s/%s (%s), so kae is not harvesting it, %s": "%[2]s の %[1]s の認証情報は %[3]s/%[4]s とは別のアカウントのもの（%[5]s）のため、kae は退避しません。%[6]s。",

	"kae could not preserve the %s credential this directory held for %s/%s (%s), %s; %s": "このディレクトリが %[2]s/%[3]s 用に保持していた %[1]s の認証情報を、kae は保全できませんでした（%[4]s）。%[5]s。%[6]s。",

	"the %s credential already in %s is newer than snapshot %s/%s and kae is not harvesting it because %s": "%[2]s にすでにある %[1]s の認証情報はスナップショット %[3]s/%[4]s より新しいものの、%[5]sため、kae は退避しません",

	"kae is not harvesting the %s credential already in %s into snapshot %s/%s because %s": "%[5]sため、%[2]s にすでにある %[1]s の認証情報は、スナップショット %[3]s/%[4]s へ退避しません",

	"kae cannot read or date the copy already there, and a payload kae cannot judge may still be a login": "kae がすでにあるコピーを読み取れず新旧も判断できず、判断できない中身でも有効なログインかもしれない",

	"could not harvest the newer %s credential from %s into snapshot %s/%s: %v":                  "より新しい %s の認証情報（%s）をスナップショット %s/%s へ退避できませんでした: %v",
	"did not harvest the %s credential from %s into snapshot %s/%s: it holds other saved logins": "%[1]s の認証情報（%[2]s）は他の保存済みログインを持っているため、スナップショット %[3]s/%[4]s へ退避しませんでした",
	"harvested the %s credential for %s/%s but could not update its capture time: %v":            "%[2]s/%[3]s の %[1]s の認証情報は退避しましたが、登録日時を更新できませんでした: %[4]v",

	"harvested the newer %s credential from %s into snapshot %s/%s (it is the copy that can still refresh)": "より新しい %s の認証情報を %s からスナップショット %s/%s へ退避しました（まだリフレッシュできるのはこのコピーです）。",
	// dircred_identity.go.
	"no %s identity is recorded for that account":           "そのアカウントに %s のログイン中アカウントの記録が保存されていない",
	"kae could not resolve where its identity cache is":     "kae がログイン中アカウントの記録の場所を解決できなかった",
	"its identity cache is shared with the real tool home":  "ログイン中アカウントの記録が、本物のツールのホームと共有されている",
	"the directory holds no identity cache to compare":      "このディレクトリには、比較できるログイン中アカウントの記録がない",
	"that account's recorded identity cannot be read":       "そのアカウントに保存された記録を読み取れない",
	"kae cannot read the identity records it would compare": "比較に使うログイン中アカウントの記録を kae が読み取れない",
	"its identity names a different account":                "ログイン中アカウントの記録が別のアカウントを示している",
	"this platform records no identity for it":              "このプラットフォームでは、それに対応するログイン中アカウントの記録が残らない",

	"%s's identity cache in this directory is shared with the real %s home (%s), so kae is not writing it here; %s may display an account other than %s until you log in inside the directory": "このディレクトリの %s のログイン中アカウントの記録は、本物の %s のホーム（%s）と共有されているため、kae はここへ書き込みません。このディレクトリ内でログインするまで、%s がアカウント %s ではない別のアカウントを表示することがあります。",

	// dircred_store.go.
	"could not remove the superseded %s credential for %s: %v": "%s の置き換え済みの認証情報（%s）を削除できませんでした: %v",

	"kae could not tell whether another binding still uses the %s credential for %s, so it is left in place rather than deleted": "別の固定がまだアカウント %[2]s の %[1]s の認証情報を使っているか kae が判断できなかったため、削除せずそのまま残します。",

	"%d other binding(s) still use the %s credential for %s, so it is left in place instead of deleted": "ほかの %[1]d 件の固定がまだアカウント %[3]s の %[2]s の認証情報を使っているため、削除せずそのまま残します。",

	"kae could not tell which directories read this credential":                  "この認証情報の参照元がどのディレクトリか、kae が判断できなかった",
	"kae could not resolve where one directory that reads it keeps its identity": "参照元の 1 つがログイン中アカウントの記録をどこに置いているか、kae が解決できなかった",
	"the directories that read this credential disagree about whose login it is": "この認証情報の参照元のあいだで、誰のログインかが食い違っている",

	"the directories that read this credential say it belongs to another account, and this directory does not read it yet": "この認証情報の参照元は別のアカウントのものだと示しており、このディレクトリはまだ参照元になっていない",

	"no directory that reads this credential could attribute it":                   "この認証情報の参照元のどれも、誰のものか判断できなかった",
	"no directory reads this credential yet, so nothing can say whose login it is": "この認証情報をまだ読んでいるディレクトリがなく、誰のログインかを示すものがない",
	// doctor.go.
	"companion and bound-directory checks are not per-tool and were skipped; to include them, run: kae doctor": "周辺ツールと固定したディレクトリの検査はツールごとではないため、省略しました。含めるには kae doctor を実行してください。",

	// fragment.go.
	"could not tell git to ignore %s: %v":                                                   "%s を無視するよう git に伝えられませんでした: %v",
	"the binding is in place; ignore %s yourself (machine-specific; must not be committed)": "固定は完了しています。%s は自分で無視してください（このマシン固有のもので、コミットしてはいけません）。",
	// fragment.go: the causes the warning above embeds.
	"git rev-parse returned %q":                                             "git rev-parse の出力が想定外です: %q",
	"resolve git common dir %q: %w":                                         "git の共通ディレクトリ %q を解決できません: %w",
	"git named %q as its common dir, but that is not an existing directory": "git が共通ディレクトリとして %q を示しましたが、存在するディレクトリではありません",
	// freshness.go.
	"could not read live %s state to refresh %s/%s: %v":             "スナップショット %[2]s/%[3]s を更新するための、現在の %[1]s の状態を読み取れませんでした: %[4]v",
	"%s; snapshot %s/%s left unchanged":                             "%s。スナップショット %s/%s は変更していません。",
	"%s is logged out; snapshot %s/%s left unchanged":               "%s はログアウトしています。スナップショット %s/%s は変更していません。",
	"%s logged out during the run%s; snapshot %s/%s left unchanged": "%[1]s が実行中にログアウトしました%[2]s。スナップショット %[3]s/%[4]s は変更していません。",
	"recapture of %s/%s failed: %v":                                 "スナップショット %s/%s の更新に失敗しました: %v",

	"kae could not preserve the live %s login it declined to adopt; it is lost once the previous state is restored": "kae は、取り込まないと判断した現在の %s のログインを保全できませんでした。以前の状態を復元すると、そのログインは失われます。",

	"the live %s login kae declined to adopt is preserved only in backup %s (that backup covers only the tools whose recapture kae declined) — to keep it as its own account, run: kae rollback --to %s, then kae add --no-login %s <account>": "kae が取り込まないと判断した現在の %[1]s のログインは、バックアップ %[2]s にだけ保全されています（このバックアップの対象は、kae が取り込みを見送ったツールだけです）。別のアカウントとして残すには、kae rollback --to %[3]s を実行し、続けて kae add --no-login %[4]s <account> を実行してください。",

	"the live %s login kae declined to adopt is preserved only in backup %s (restoring it reverts this whole switch) — to keep it as its own account, run: kae rollback --to %s, then kae add --no-login %s <account>": "kae が取り込まないと判断した現在の %[1]s のログインは、バックアップ %[2]s にだけ保全されています（これを復元すると、今回の切替がすべて元に戻ります）。別のアカウントとして残すには、kae rollback --to %[3]s を実行し、続けて kae add --no-login %[4]s <account> を実行してください。",

	"kae cannot read the %s identity records it would compare for %s/%s, so it cannot tell whose login is live": "%[2]s/%[3]s について比較に使う %[1]s のログイン中アカウントの記録を kae が読み取れず、現在のログインが誰のものか判断できません",

	"the live %s identity is not the one kae applied for %s/%s; %s was probably logged in again outside kae": "現在の %[1]s のログイン中アカウントの記録は、kae が %[2]s/%[3]s 用に適用したものと違います。%[4]s は kae の外で再ログインされた可能性が高いです",

	"the live %s credential needs a re-login while snapshot %s/%s still holds a usable one": "現在の %s の認証情報は再ログインが必要ですが、スナップショット %s/%s にはまだ使えるものが残っています",

	"kae cannot order the live %s credential against snapshot %s/%s, so it cannot tell which of the two can still refresh": "現在の %s の認証情報とスナップショット %s/%s の新旧を kae が決められず、どちらがまだリフレッシュできるか判断できません",

	// credential_conflict.go: the sentence every message about a mixed login starts from, the
	// reason both recaptures give for one, and its remedy (freshness.go).
	"%s carries one account's tokens under another account's id": "%sは、あるアカウントのトークンを別のアカウントの ID のもとに持っています",
	"the live %s login":                  "現在の %s のログイン",
	"%s, so kae cannot file it as %s/%s": "%[1]s。そのため kae は %[2]s/%[3]s として保存できません",
	"the live %s login holds other saved logins, so kae cannot file it as %s/%s": "%[1]s の現在のログインは他の保存済みログインを持っています。そのため kae は %[2]s/%[3]s として保存できません",
	", or in the bound directory": "、または固定したディレクトリの中で",
	"the live %s login kae declined to adopt is kept in backup %s, but it holds other saved logins, so do not add it as an account; it is no longer live, so if the saved login of %s/%s stops refreshing, run: kae add %s %s": "kae が取り込みを見送った %[1]s の現在のログインはバックアップ %[2]s に残しましたが、他の保存済みログインを持っているため、アカウントとして登録しないでください。もう現在のログインではないため、%[3]s/%[4]s の保存済みのログインが更新されなくなったら、kae add %[5]s %[6]s を実行してください",

	"the live %s login is kept in backup %s; to save it as %s/%s, run: kae rollback --to %s, then kae add --no-login %s %s":                                          "%s の現在のログインは、バックアップ %s に残しました。%s/%s として保存するには、kae rollback --to %s を実行してから kae add --no-login %s %s を実行してください。",
	"the live %s login is kept in backup %s (restoring it reverts this whole switch); to save it as %s/%s, run: kae rollback --to %s, then kae add --no-login %s %s": "%s の現在のログインは、バックアップ %s に残しました（これを復元すると、今回の切替がすべて元に戻ります）。%s/%s として保存するには、kae rollback --to %s を実行してから kae add --no-login %s %s を実行してください。",
	"the new %s login stays live instead of the previous one, because kae could not back it up: %v":                                                                  "%s の新しいログインをバックアップできなかったため、元のログインに戻さず、現在のログインのままにしました: %v",
	"the older live %s login is kept in backup %s; to go back to it, run: kae rollback --to %s":                                                                      "%[1]s の現在のログイン（スナップショットより古いもの）は、バックアップ %[2]s に残しました。そのログインに戻すには、kae rollback --to %[3]s を実行してください。",
	"the older live %s login is kept in backup %s (restoring it reverts this whole switch); to go back to it, run: kae rollback --to %s":                             "%[1]s の現在のログイン（スナップショットより古いもの）は、バックアップ %[2]s に残しました（これを復元すると、今回の切替がすべて元に戻ります）。そのログインに戻すには、kae rollback --to %[3]s を実行してください。",
	"after that rollback, the live %s login is %s/%s's while kae still records %s/%s as the active account":                                                          "この復元の後は、現在の %[1]s のログインが %[2]s/%[3]s のものになりますが、kae が記録する有効なアカウントは %[4]s/%[5]s のままです。",

	"the live %s login kae declined to adopt is kept in backup %s, but it mixes two accounts, so do not add it as an account; an account whose login was overwritten may need a fresh %s login": "kae が取り込みを見送った現在の %[1]s のログインはバックアップ %[2]s に残しましたが、2 つのアカウントが混ざっているため、アカウントとして登録しないでください。ログインを上書きされたアカウントは、%[3]s に改めてログインする必要があるかもしれません。",

	"the saved login has expired or expires soon, and kae run codex %s has a newer login of its own, so codex may ask you to sign in; %s":               "保存済みのログインは期限切れか期限間近で、kae run codex %[1]s にはそれより新しい専用のログインがあります。そのため、Codex がログインを求めることがあります。%[2]s",
	"snapshot %s/%s holds a later %s login of the same account than the live store":                                                                     "スナップショット %[1]s/%[2]s には、現在のストアより新しい、同じアカウントの %[3]s のログインがあります",
	"snapshot %s/%s holds a later %s credential than the live store, and %s's refresh token rotates single-use, so the live copy can no longer refresh": "スナップショット %[1]s/%[2]s には現在のストアより新しい %[3]s の認証情報があり、%[4]s のリフレッシュトークンは 1 回限りで更新されるため、現在のコピーはもうリフレッシュできません",

	// identity.go.
	"no login identity could be detected for %s; %s/%s was captured without one (identity is optional). To add it anytime, run: kae account set-identity %s %s <value>": "%[1]s のログイン識別子を検出できませんでした。%[2]s/%[3]s は識別子なしで登録しました（識別子は省略できます）。あとから追加するには、kae account set-identity %[4]s %[5]s <value> を実行してください。",

	// list_diagnostics.go.
	"config is invalid or unreadable; listing metadata from the resolved state directory; check the selected config file and its permissions before recovery; run: kae doctor": "設定ファイルが不正か読み取れないため、解決した状態ディレクトリからメタデータを一覧しています。復旧の前に、選んだ設定ファイルとその権限を確認してください。kae doctor を実行してください。",

	"metadata listing is incomplete; readable records are shown": "メタデータの一覧が不完全です。読み取れた記録だけを表示しています。",
	// An issue's code and hashed entry are tokens; the remedy is a message.
	"%s %s; %s": "%s %s。%s。",
	"check the resolved state directory exists as a directory and is accessible; see docs/CLI.md Recovery guidance":       "解決した状態ディレクトリがディレクトリとして存在し、アクセスできることを確認してください。docs/CLI.md の Recovery guidance を参照してください",
	"check metadata file and parent-directory permissions; keep the entry while investigating":                            "メタデータのファイルと親ディレクトリの権限を確認してください。調べている間はその項目を残してください",
	"check metadata format against docs/DATA-MODEL.md; do not infer an account or delete the entry to clear this warning": "メタデータの形式を docs/DATA-MODEL.md と照らし合わせて確認してください。この警告を消すためにアカウントを推測したり、項目を削除したりしないでください",
	"inspect the entry type without following symlinks; keep unexpected entries until their purpose is verified":          "symlink をたどらずに項目の種類を確認してください。想定外の項目は、目的を確認できるまで残してください",
	"see docs/CLI.md Recovery guidance before recovery":                                                                   "復旧の前に docs/CLI.md の Recovery guidance を参照してください",
	// login.go.
	"complete the %s login flow; the result is captured as %s when it exits (previous state backed up as %s)":                   "%s のログイン手順を完了してください。終了すると、結果を %s として登録します（以前の状態はバックアップ %s に保存しました）。",
	"complete the %s login flow; the result is captured as the detected account when it exits (previous state backed up as %s)": "%s のログイン手順を完了してください。終了すると、結果を検出したアカウントとして登録します（以前の状態はバックアップ %s に保存しました）。",
	"%s exited with %d; capturing whatever auth state is live now":                                                              "%s が終了コード %d で終了しました。いまの認証状態をそのまま登録します。",
	// ls.go.
	"%s is bound but its fragment could not be read (%v), so it is not listed": "%s は固定されていますが、フラグメントを読み取れません（%v）。そのため一覧に載せていません。",
	// lsplace.go.
	"the %s group is not listed: %v": "%s のグループは一覧に載せていません: %v",
	// miseinit.go.
	"preview only; to apply, run: %s --write":                            "プレビューのみです。適用するには %s --write を実行してください。",
	"%s mode binds %s only, so %s keeps the real home (docs/ROADMAP.md)": "%s モードが固定するのは %s だけのため、%s は実ホームのままです（docs/ROADMAP.md）。",

	"the real %s home (%s) lists nothing to share, so kae cannot tell whether %d shared link(s) in %s are still wanted; leaving them in place. If that home is right, remove the links by hand; if it is not, unset %s (or fix it), then run: kae pin": "本物の %[1]s のホーム（%[2]s）に共有するものがないため、%[4]s にある %[3]d 件の共有リンクがまだ必要か kae は判断できません。リンクはそのまま残します。そのホームが正しい場合は、リンクを手動で削除してください。正しくない場合は、環境変数 %[5]s の設定を外すか修正してから kae pin を実行してください。",

	// modes.go.
	"this directory is bound (%s); you are changing GLOBAL state, which this directory will not see — to re-bind, run: kae pin": "このディレクトリは固定されています（%s）。いま変更しているのはグローバルの状態で、このディレクトリには反映されません。固定し直すには kae pin を実行してください。",

	// open.go.
	"no file manager opener on %s found, so the place is printed instead": "%s でファイルマネージャーを開くコマンドが見つからないため、代わりに場所を表示します。",
	"no %s found, so the place is printed instead":                        "%s が見つからないため、代わりに場所を表示します。",
	// ops.go.
	"could not re-resolve %s's credential store after the child (%v); continuing with the store resolved before it, which may no longer be the one %s reads": "子プロセスの終了後に %[1]s の認証ストアを解決し直せませんでした（%[2]v）。その前に解決したストアで続けますが、それはもう %[3]s が読んでいるストアではないかもしれません。",

	"could not take the backup lock: %v": "バックアップのロックを取得できませんでした: %v",
	"backup pruning failed: %v":          "バックアップの整理に失敗しました: %v",

	"could not resolve where %s keeps its credential now (%v), so this restore writes the store the backup recorded without checking whether %s has moved it": "いま %[1]s が認証情報をどこに置いているか解決できなかった（%[2]v）ため、この復元はバックアップが記録したストアへ、%[3]s がそれを移していないか確認せずに書き込みます。",

	"%s moved its credential to %s %q, which this backup has no record of; kae left it in place rather than deleting a credential it has no copy of, so %s stays logged in as whatever wrote it": "%[1]s は認証情報を %[2]s %[3]q に移しましたが、このバックアップにはその記録がありません。kae は、コピーを持っていない認証情報を削除せず、そのまま残しました。そのため %[4]s は、それを書き込んだアカウントのままログインした状態になります。",

	"re-apply it; run: kae use %s %s": "再適用するには kae use %s %s を実行してください",
	"re-apply the %s account you want; run: kae use %s <account> (kae accounts lists them)": "再適用したい %s のアカウントを指定して kae use %s <account> を実行してください（アカウントは kae accounts で一覧できます）",
	// pin.go.
	"this directory has a legacy overlay-mode block.":                             "このディレクトリには、古い overlay モードのブロックがあります。",
	"to migrate to isolated mode, run: kae unpin && kae pin --isolated <profile>": "独立モードへ移行するには、kae unpin && kae pin --isolated <profile> を実行してください。",
	"or, for shared-settings mode, run: kae unpin && kae pin --shared <profile>":  "共有モードにするには、kae unpin && kae pin --shared <profile> を実行してください。",
	"mise activation not detected; the binding takes effect once mise is active.": "mise の有効化を検出できませんでした。mise が有効になると、固定の内容が反映されます。",
	"to apply it in the current shell now, run:":                                  "いまのシェルにすぐ反映するには、次を実行してください:",

	"changing this directory from %s to %s moves no sessions; %s's stay in %s, which `kae pin %s` finds again": "このディレクトリを %[1]s から %[2]s に変えても、セッションは移動しません。%[3]s のセッションは %[4]s に残り、kae pin %[5]s で再び見つかります。",

	"the new tree store %s starts empty":                                                "ツリーモードの新しいストア %s は空の状態から始まります。",
	"could not resolve this directory (%v); removing the fragment without the pin lock": "このディレクトリを解決できませんでした（%v）。固定のロックを取らずにフラグメントを削除します。",

	"could not open the secret store (%v); this directory's per-directory credentials are left in place rather than deleted without being harvested": "シークレットストアを開けませんでした（%v）。このディレクトリ固有の認証情報は、退避しないまま削除することはせず、そのまま残します。",

	// pinindex.go.
	"%s is still bound to %s/%s, which no longer exists; to re-bind it, run: cd %s && kae pin %s %s": "%s は、もう存在しない %s/%s に固定されたままです。固定し直すには cd %s && kae pin %s %s を実行してください。",

	"%s is still bound to profile %s, which no longer exists; to re-bind it, run: cd %s && %s": "%s は、もう存在しないプロファイル %s に固定されたままです。固定し直すには cd %s && %s を実行してください。",

	// place.go.
	"%s is bound but its fragment could not be read (%v), so its binding is not applied here": "%s は固定されていますが、フラグメントを読み取れません（%v）。そのため、その固定の内容はここには適用されません。",

	"could not list the repository's files (%s), so project levels below this directory are not shown": "リポジトリのファイルを一覧できませんでした（%s）。そのため、このディレクトリより下のプロジェクトの階層は表示されません。",

	"the current directory could not be resolved (%v), so the claude session row is not listed": "カレントディレクトリを解決できませんでした（%v）。そのため claude のセッション記録の行は一覧に載せていません。",
	// preservation.go.
	"this may be the only surviving credential copy; deleting the explicitly selected ID": "これが残っている唯一の認証情報のコピーかもしれません。明示的に選ばれた ID を削除します。",
	// relogin.go.
	"preserved the existing credential as %s; its account ownership is unknown; run: kae preservation list":                              "既存の認証情報を %s として保全しました。どのアカウントのものかは不明です。kae preservation list を実行してください。",
	"complete the %s login flow; kae is running it against this directory's own store (%s), so it refreshes %s/%s and not the real home": "%s のログイン手順を完了してください。kae はこのディレクトリ専用のストア（%s）に対して実行するため、更新されるのは実ホームではなく %s/%s です。",
	"complete the Claude login for %s, then exit Claude to check the selected directory store":                                           "%s で Claude にログインし、Claude を終了してください。選択したディレクトリのストアを確認します。",
	"complete the Claude login for %s in the browser; kae will check the selected directory store afterwards":                            "ブラウザで Claude の %s にログインしてください。完了後に選択したディレクトリのストアを確認します。",
	"%s exited with %d; kae is checking what is in the store now":                                                                        "%s が終了コード %d で終了しました。kae はいまストアにあるものを確認します。",
	"kae could not read this directory's %s credential, so it cannot tell whether the login flow changed anything":                       "kae はこのディレクトリの %s の認証情報を読み取れなかったため、ログイン手順で何かが変わったか判断できません。",

	"kae found no %s credential where it resolves this directory's store, so it is not reporting a login — the flow may have left nothing there, or it may have moved the credential to a store kae does not resolve for this directory": "kae がこのディレクトリのストアとして解決した場所に %s の認証情報がないため、ログインとしては報告しません。ログイン手順が何も残さなかったか、kae がこのディレクトリ用に解決しないストアへ認証情報を移した可能性があります。",

	"kae read no usable %s token in the payload now in this directory's store, so it is not reporting a login — blank tokens are what a failed refresh leaves behind, and a payload whose token keys changed upstream reads the same way": "このディレクトリのストアにある認証情報の中身から、使える %s のトークンを kae は読み取れなかったため、ログインとしては報告しません。トークンが空になるのはリフレッシュに失敗したときの状態で、上流でトークンのキーが変わった中身も同じように見えます。",

	"kae could not resolve where %s keeps this directory's credential (%v), so it cannot capture the login back into the account snapshot": "%[1]s がこのディレクトリの認証情報をどこに置いているか kae は解決できなかった（%[2]v）ため、ログインをアカウントのスナップショットへ取り込み直せません。",

	"kae could not resolve where %s keeps this directory's credential, so it cannot tell what the login flow is about to replace": "%s がこのディレクトリの認証情報をどこに置いているか kae は解決できなかったため、ログイン手順が何を置き換えようとしているか判断できません。",

	"kae could not read snapshot %s/%s (%v), so it cannot tell what the login flow is about to replace in %s": "kae はスナップショット %[1]s/%[2]s を読み取れなかった（%[3]v）ため、ログイン手順が %[4]s で何を置き換えようとしているか判断できません。",

	"%s; completing the login flow replaces it, and kae has it in no snapshot": "%s。ログイン手順を完了するとそのコピーは置き換えられ、kae はどのスナップショットにも保持していません。",
	"kae could not read snapshot %s/%s to capture the login result (%v)":       "ログイン結果の取り込みに必要なスナップショット %s/%s を読み取れませんでした（%v）。",

	"the %s login now in this directory belongs to an account other than %s/%s (%s), so kae did not capture it into that snapshot; to re-bind, run: kae pin %s <account>": "このディレクトリにいまある %[1]s のログインは %[2]s/%[3]s とは別のアカウントのもの（%[4]s）のため、kae はそのスナップショットへ取り込みませんでした。固定し直すには kae pin %[5]s <account> を実行してください。",

	"kae cannot confirm the %s login now in this directory is %s/%s's (%s), so it did not capture it back and that snapshot still holds its own copy; kae read another account's name in %s — this login can be captured once %s/%s is the account named there; to apply the snapshot's own copy, run: kae use %s %s": "このディレクトリにいまある %[1]s のログインが %[2]s/%[3]s のものか kae は確認できません（%[4]s）。そのため取り込み直さず、そのスナップショットには元のコピーが残っています。kae は %[5]s で別のアカウントの名前を読み取りました。そこに名前があるアカウントが %[6]s/%[7]s になれば、このログインを取り込めます。スナップショット側のコピーを適用するには kae use %[8]s %[9]s を実行してください。",

	"kae cannot confirm the %s login now in this directory is %s/%s's (%s), so it did not capture it back and that snapshot still holds its own copy":                                                                                                           "このディレクトリにいまある %[1]s のログインが %[2]s/%[3]s のものか kae は確認できません（%[4]s）。そのため取り込み直さず、そのスナップショットには元のコピーが残っています。",
	"kae cannot confirm the %s login now in this directory is %s/%s's (%s), so it did not capture it back and that snapshot still holds its own copy; kae read another account's name in %s — this login can be captured once %s/%s is the account named there": "このディレクトリにいまある %[1]s のログインが %[2]s/%[3]s のものか kae は確認できません（%[4]s）。そのため取り込み直さず、そのスナップショットには元のコピーが残っています。kae は %[5]s で別のアカウントの名前を読み取りました。そこに名前があるアカウントが %[6]s/%[7]s になれば、このログインを取り込めます。",
	"kae cannot confirm the %s login now in this directory is %s/%s's (%s), so it did not capture it back and that snapshot still holds its own copy; to apply the snapshot's own copy, run: kae use %s %s":                                                     "このディレクトリにいまある %[1]s のログインが %[2]s/%[3]s のものか kae は確認できません（%[4]s）。そのため取り込み直さず、そのスナップショットには元のコピーが残っています。スナップショット側のコピーを適用するには kae use %[5]s %[6]s を実行してください。",

	// restorecred.go.
	"the live store": "現在のストア",
	"the newer copy is left only in backup %s (kae rollback --to %s)": "新しいコピーはバックアップ %s にだけ残ります（kae rollback --to %s）",
	"snapshot %s/%s": "スナップショット %s/%s",
	"to apply the newer copy afterwards, run: kae use %s %s":                              "あとで新しいコピーを適用するには、kae use %s %s を実行してください",
	"recorded an older %s credential for %s/%s than the one in %s":                        "%[2]s/%[3]s の %[1]s の認証情報として、「%[4]s」にあるものより古いものを記録しています",
	"so this rollback leaves %s without the copy that can still refresh":                  "このロールバックでは、%s にまだリフレッシュできるコピーが残らなくなります",
	"recorded a %s credential for %s/%s that carries no usable token, while %s holds one": "%[2]s/%[3]s の %[1]s の認証情報として、使えるトークンを含まないものを記録していますが、「%[4]s」には使えるものがあります",
	"recorded a %s credential for %s/%s that kae cannot compare with the one in %s":       "%[2]s/%[3]s の %[1]s の認証情報として、「%[4]s」にあるものと kae が比較できないものを記録しています",
	"so kae cannot tell which of the two %s can still refresh":                            "2 つのうちどちらの %s がまだリフレッシュできるか kae は判断できません",
	"backup %s recorded an older %s login of %s/%s than the one in %s, and %s may have replaced its refresh token since, so the restored login may be unable to refresh; %s": "バックアップ %[1]s は、%[3]s/%[4]s の %[2]s のログインとして、「%[5]s」にあるものより古いものを記録しています。その後 %[6]s がリフレッシュトークンを入れ替えた可能性があるため、復元したログインは更新できないかもしれません。%[7]s。",
	"backup %s %s, and %s's refresh token rotates single-use, %s; %s": "バックアップ %[1]s は、%[2]s。また、%[3]s のリフレッシュトークンは 1 回限りで更新されるため、%[4]s。%[5]s。",
	// resident_reconcile.go and resident_wording.go.
	"after the switch": "切替後、",

	"after kae add": "kae add の後、",

	"after kae rollback": "kae rollback の後、",

	"restart the managed daemon and ask whether to quit and relaunch the ChatGPT app": "管理デーモンを再起動し、ChatGPT アプリの再起動を確認します",

	"restart the managed daemon and quit and relaunch the ChatGPT app": "管理デーモンと ChatGPT アプリを再起動します",

	"restart the managed daemon": "管理デーモンを再起動します",

	"ask whether to quit and relaunch the ChatGPT app": "ChatGPT アプリの再起動を確認します",

	"quit and relaunch the ChatGPT app": "ChatGPT アプリを終了して再起動します",

	"codex: %s, kae will %s": "codex: %s%s。",

	"codex: %s, kae would %s": "codex: %s%s（--dry-run のため、実際には行いません）。",

	"the enter hook, --auto": "enter フック（--auto）のため、",

	"--no-restart": "--no-restart のため、",

	"codex: kae does not restart the managed daemon or the ChatGPT app (%s); to move them to the live account, quit and reopen the app, and run: %s": "codex: %[1]s管理デーモンと ChatGPT アプリを再起動しません。現在有効なアカウントに移すには、アプリを終了して起動し直し、%[2]s を実行してください。",

	"codex: kae does not restart the managed daemon (%s); to move it to the live account, run: %s": "codex: %[1]s管理デーモンを再起動しません。現在有効なアカウントに移すには、%[2]s を実行してください。",

	"codex: kae does not relaunch the ChatGPT app (%s); to move it to the live account, quit and reopen it": "codex: %sChatGPT アプリを再起動しません。現在有効なアカウントに移すには、アプリを終了して起動し直してください。",

	"codex: waiting up to %d seconds for the managed daemon to say which account it uses": "codex: 管理デーモンが使っているアカウントの返事を待っています（最長 %d 秒）。",

	"codex: could not read the managed daemon's account; if it is not on the live account, run: %s": "codex: 管理デーモンのアカウントを読み取れませんでした。現在有効なアカウントでない場合は、%s を実行してください。",

	"codex: kae's check was the first program to identify itself to the managed daemon, so the threads the daemon creates from now on name kae_probe as their client until it restarts; to clear it, run: %s": "codex: kae の確認が、管理デーモンに名乗った最初のプログラムになったため、デーモンがこれから作るスレッドは、デーモンを再起動するまでクライアント名が kae_probe になります。元に戻すには、%s を実行してください。",

	"codex: 1 open terminal outside the managed daemon keeps the account it started with; to move it to the live account, exit it once its turn ends and, in the same directory, run: codex --no-daemon resume <session-id>":     "codex: 管理デーモンに接続していない起動中の端末 1 件は、起動時のアカウントのままです。現在有効なアカウントへ移すには、ターンが終わってから終了し、同じディレクトリで次を実行してください: codex --no-daemon resume <session-id>",
	"codex: %d open terminals outside the managed daemon keep the account they started with; to move one to the live account, exit it once its turn ends and, in the same directory, run: codex --no-daemon resume <session-id>": "codex: 管理デーモンに接続していない起動中の端末 %d 件は、起動時のアカウントのままです。現在有効なアカウントへ移すには、ターンが終わってから終了し、同じディレクトリで次を実行してください: codex --no-daemon resume <session-id>",
	"codex: could not tell whether 1 open terminal keeps the account it started with":                                              "codex: 起動中の端末 1 件は、起動時のアカウントのままかどうか分かりません",
	"codex: could not tell whether %d open terminals keep the account they started with":                                           "codex: 起動中の端末 %d 件は、起動時のアカウントのままかどうか分かりません",
	"codex: 1 open terminal has a login of its own (kae run, a bound directory or an isolated home) and keeps it, as intended":     "codex: 起動中の端末 1 件は自分のログインを使っており（kae run、固定したディレクトリ、独立環境）、意図どおりそのままです",
	"codex: %d open terminals have a login of their own (kae run, a bound directory or an isolated home) and keep it, as intended": "codex: 起動中の端末 %d 件は自分のログインを使っており（kae run、固定したディレクトリ、独立環境）、意図どおりそのままです",
	"codex sessions started before the switch and not connected to the managed daemon may keep using the previous account":         "管理デーモンに接続していない既存の codex セッションは、前のアカウントを使い続ける場合があります。",

	"a codex session started with kae run keeps the account it was started with, as intended; to move a codex --no-daemon session to the live account, exit it once its turn ends and run: codex --no-daemon resume <session-id>": "kae run で起動した codex セッションは、意図どおり起動時のアカウントのまま動きます。codex --no-daemon のセッションは、ターンが終わってから終了してください。そのうえで codex --no-daemon resume <session-id> を実行し、現在有効な codex アカウントで同じ会話を開き直してください。",

	"if the switch is applied, existing codex sessions outside the managed daemon may keep using the previous account": "切替後も、管理デーモンに接続していない既存の codex セッションが前のアカウントを使い続ける場合があります。",

	"codex sessions started before kae add and not connected to the managed daemon may keep using the previous account": "kae add より前からあり、管理デーモンに接続していない codex セッションは、前のアカウントを使い続ける場合があります。",

	"codex sessions started before kae rollback and not connected to the managed daemon may keep using the previous account": "kae rollback より前からあり、管理デーモンに接続していない codex セッションは、前のアカウントを使い続ける場合があります。",

	"if kae rollback is applied, existing codex sessions outside the managed daemon may keep using the previous account": "kae rollback を実行しても、管理デーモンに接続していない既存の codex セッションが前のアカウントを使い続ける場合があります。",

	"restarted the managed daemon and the ChatGPT app": "管理デーモンと ChatGPT アプリを再起動しました",

	"restarted the managed daemon": "管理デーモンを再起動しました",

	"relaunched the ChatGPT app": "ChatGPT アプリを再起動しました",

	"  codex: %s": "  codex: %s",

	"codex: %s": "codex: %s。",

	"codex: kae cannot ask here whether to relaunch the ChatGPT app (no terminal, or --json); to move it to the live account, quit and reopen it, or pass --yes": "codex: ここでは ChatGPT アプリの再起動を確認できません（端末がないか、--json が指定されています）。現在有効なアカウントに移すには、アプリを終了して起動し直すか、--yes を指定してください。",

	"codex: could not tell whether the ChatGPT app is running; if it is, quit and reopen it to move it to the live account": "codex: ChatGPT アプリが起動中か判断できませんでした。起動中なら、現在有効なアカウントに移すために、アプリを終了して起動し直してください。",

	"codex: %s; %s, and the managed daemon may not be using the live account yet; to retry, run: %s": "codex: %s。%sが、管理デーモンは現在有効なアカウントをまだ使っていない可能性があります。再試行するには、%s を実行してください。",

	"codex: codex app-server daemon restart succeeded, but kae could not read its report or it named another socket, so kae cannot tell whether the managed daemon restarted; if it is not using the live account, run: %s": "codex: codex app-server daemon restart は成功しましたが、その報告を読み取れないか、報告が別のソケットを示していたため、管理デーモンが再起動したか判断できません。現在有効なアカウントを使っていない場合は、%s を実行してください。",

	"codex: codex app-server daemon restart did not finish in time, so kae left it running and stopped waiting; it may be waiting for running tasks to finish before it restarts the managed daemon; %s; if the managed daemon does not restart, run: %s": "codex: codex app-server daemon restart が時間内に終わらなかったため、kae は実行したままにして待つのをやめました。実行中のタスクの終了を待ってから管理デーモンを再起動する可能性があります。%s。管理デーモンが再起動されない場合は、%s を実行してください。",

	"could not run codex app-server daemon restart (%v)": "codex app-server daemon restart を実行できませんでした（%v）",

	"codex app-server daemon restart failed (exit %d)": "codex app-server daemon restart に失敗しました（終了コード %d）",

	"the switch is kept": "切替はそのまま有効です",

	"kae add's result is kept": "kae add の結果はそのまま有効です",

	"kae rollback's result is kept": "kae rollback の結果はそのまま有効です",

	// codex_app_watch.go.
	"kae could not check the logins of the ChatGPT apps it opened: %v": "kae が開いた ChatGPT アプリのログインを確認できませんでした: %v。",
	"kae did not renew the login of the ChatGPT app of codex/%s: %v":   "codex/%s の ChatGPT アプリのログインを更新しませんでした。%v",
	// codex_app_shared.go.
	"The shared ChatGPT app was open before kae last changed the Codex login, so it may still use the previous account. Quit it, then run kae app open codex.": "共通の ChatGPT アプリは kae が前回 Codex のログインを変える前から開いているため、前のアカウントのままの場合があります。終了してから kae app open codex を実行してください。",
	"kae could not record that it changed the Codex login (%v), so kae app list can name the wrong account for an open ChatGPT app":                            "kae が Codex のログインを変えたことを記録できませんでした（%v）。そのため kae app list は、開いている ChatGPT アプリのアカウントを誤って表示することがあります",
	// run_codex_copy.go.
	"kae could not start this Codex on a copy of the login of codex/%s: %v":                                                                                       "codex/%s のログインの写しで Codex を起動できませんでした: %v。",
	"codex/%s is already in use, so this Codex runs on a copy of its login, which works until %s.":                                                                "codex/%s は使用中のため、この Codex はログインの写しで起動します。写しは %s まで使えます。",
	"While the other Codex runs, only that one can renew the login. kae extends the copy after it does.":                                                          "もう一方の Codex の起動中は、その Codex だけがログインを更新できます。更新されると、kae が写しの期限を延ばします。",
	"Login maintenance extends the copy before it ends, if it can renew the login.":                                                                               "認証の自動更新がログインを更新できれば、期限の前に写しの期限も延びます。",
	"kae does not extend the copy, because login maintenance is off. To turn it on: kae relogin --automatic enable":                                               "認証の自動更新がオフのため、写しの期限は延びません。オンにするには kae relogin --automatic enable を実行してください。",
	"Login maintenance cannot renew the login of codex/%s as it is now. To continue after that, quit every Codex of this account, %s, then start this one again.": "認証の自動更新は、今の codex/%s のログインを更新できません。期限の後も使うには、このアカウントの Codex をすべて終了し、%sした後に、この Codex を起動し直してください。",
	"kae cannot renew the logins of codex/%s automatically. Each time one expires, quit every Codex of this account, %s, then start this one again.":              "kae は codex/%s のログインを自動では更新できません。期限が切れるたびに、このアカウントの Codex をすべて終了し、%sした後に、この Codex を起動し直してください。",
	"kae could not check the login copies of running Codex: %v":                                                                                                   "起動中の Codex が使うログインの写しを確認できませんでした: %v。",
	"kae did not extend the login copy that a running codex/%s uses: %v":                                                                                          "起動中の codex/%s が使うログインの写しの期限を延ばせませんでした: %v。",
	// codex_app.go.
	"Another ChatGPT app is open. While an app update is waiting, quitting one app can quit the other too, so finish the work in both first. Computer Use may act through the other app and leave \"Stop Using\" in the menu bar (openai/codex#67064). Use Computer Use in one app at a time.": "別の ChatGPT アプリも起動中です。アプリの更新が待機中のときは、片方を終了するともう片方も終了することがあるので、先に両方の作業を終えてください。Computer Use の操作が別のアプリ側で行われ、メニューバーに「使用を停止」が残ることがあります（openai/codex#67064）。Computer Use は 1 つのアプリでだけ使ってください。",
	"This login works in the app until %s. kae does not renew it, because login maintenance is off. To turn it on: kae relogin --automatic enable":                                                                                                                                             "このログインは %s までアプリで使えます。認証の自動更新がオフのため、kae はこのログインを更新しません。オンにするには kae relogin --automatic enable を実行してください。",
	"This login works in the app until %s. Login maintenance cannot renew the login of codex/%s as it is now. To continue after that, %s, then run kae app open codex %s.":                                                                                                                     "このログインは %s までアプリで使えます。認証の自動更新は、今の codex/%s のログインを更新できません。期限の後も使うには、%sした後に kae app open codex %s を実行してください。",
	"This login works in the app until %s. kae cannot renew the logins of codex/%s automatically. Each time one expires, %s, then run kae app open codex %s.":                                                                                                                                  "このログインは %s までアプリで使えます。kae は codex/%s のログインを自動では更新できません。期限が切れるたびに、%sした後に kae app open codex %s を実行してください。",
	"This login works in the app until %s, unless login maintenance renews it first.":                                                                                                                                                                                                          "このログインは %s までアプリで使えます。それまでに認証の自動更新が行われると、期限が延びます。",
	"This app keeps its own conversation history and settings. macOS and ChatGPT ask again for permissions such as controlling your Mac.":                                                                                                                                                      "このアプリの会話履歴と設定は、共通の ChatGPT アプリとは別に保存します。Mac の操作などの許可は、このアプリで改めて必要です。",
	"This app still has conversations of its own. To have them in %s with those of every codex account, quit it, then run kae app open codex %s.":                                                                                                                                              "このアプリには、まだ共有していない会話があります。全アカウントの会話と同じ %s に移すには、アプリを終了してから kae app open codex %s を実行してください。",
	"The conversations of this app move to %s, where every codex account has them.":                                                                                                                                                                                                            "このアプリの会話を %s に移し、すべての codex アカウントで共有します。",
	"This app shows the conversations of every codex account on this Mac. One you continue here is sent with codex/%s. The settings are its own, and macOS and ChatGPT ask again for permissions such as controlling your Mac.":                                                                "このアプリには、この Mac のすべての codex アカウントの会話が表示されます。ここで会話を続けると、codex/%s で送信します。設定は共通の ChatGPT アプリとは別で、Mac の操作などの許可は、このアプリで改めて必要です。",
	"The conversations in %s stay apart from those in %s for now, because a Codex may be using them. Quit every Codex of this account, then retry.":                                                                                                                                            "Codex が使用中の可能性があるため、%s の会話はまだ %s に移していません。このアカウントの Codex をすべて終了してから再試行してください。",
	"The conversations in %s stay apart from those in %s for now: %v":                                                                                                                                                                                                                          "%s の会話はまだ %s に移していません（%v）。",
	"%d conversations or other files are not shared, because %s already has a conversation with the same ID or kae does not know the file. kae kept them in %s.":                                                                                                                               "会話またはその他のファイル %d 件は共有していません。同じ ID の会話が %s に既にあるか、kae の知らないファイルです。%s に残しました。",
	"kae could not add conversations to the shared list: %v":                                                                                                                                                                                                                                   "共有の一覧に会話を追加できませんでした（%v）。",
	"Some conversations are in the shared history but not in its list yet (%v). None is lost: codex resume <session-id> opens one. kae tries again at a later start.":                                                                                                                          "共有の履歴にある会話の一部を、まだ一覧に追加できていません（%v）。会話は失われておらず、codex resume <session-id> で開けます。kae が後の起動でもう一度追加します。",
	"Codex could not read %d of the conversations in the shared history, so its list does not have them. Their files are kept there.":                                                                                                                                                          "共有の履歴にある会話のうち %d 件を Codex が読み取れなかったため、一覧に追加していません。ファイルは残っています。",
	"%d of the conversations in the shared history lost their names, because Codex does not name an archived conversation.":                                                                                                                                                                    "共有の履歴にある会話のうち %d 件は、名前を引き継げませんでした。アーカイブ済みの会話には Codex が名前を付けられないためです。",
	"Adding conversations to the list that every codex account shares. This can take up to %d seconds.":                                                                                                                                                                                        "すべての codex アカウントで共有する一覧に、会話を追加しています。最大 %d 秒かかります。",
	"%s had a login of codex/%s, from an earlier kae. kae moved it to preservation %s. The home that kae uses for this account now has no login. To use the moved one there, run: kae preservation restore %s":                                                                                 "%s に、以前の kae が使った codex/%s のログインがありました。保全記録 %s に移しました。このアカウントで今使うホームにはログインがありません。移したログインを使うには kae preservation restore %s を実行してください。",
	"%s had another login of codex/%s, from an earlier kae. kae moved it to preservation %s and goes on with the login it used until now. To use the other one instead, run: kae preservation restore %s":                                                                                      "%s に、以前の kae が使った codex/%s の別のログインがありました。保全記録 %s に移し、これまで使っていたログインを引き続き使います。移したログインに替えるには kae preservation restore %s を実行してください。",
	"%s has a login of codex/%s too, from an earlier kae, and kae could not move it to a preservation record: %v":                                                                                                                                                                              "%s に、以前の kae が使った codex/%s のログインが残っていますが、保全記録へ移せませんでした（%v）。",
	"The conversations of codex/%s stay apart until that login is gone from there.":                                                                                                                                                                                                            "そのログインがなくなるまで、codex/%s の会話は分かれたままです。",
	"%s was a second copy of the login that codex/%s uses, from an earlier kae. kae removed that copy.":                                                                                                                                                                                        "%s は、以前の kae が残した、codex/%s で使用中のログインと同じものでした。この重複を削除しました。",
	"The conversations of codex/%s stay shared for now, because a Codex runs on a copy of its login. Quit every Codex of this account, then start one again to keep them apart.":                                                                                                               "ログインの写しで動いている Codex があるため、codex/%s の会話はまだ共有のままです。分けるには、このアカウントの Codex をすべて終了してから、起動し直してください。",
	"The conversations of codex/%s stay apart for now, because a Codex runs on a copy of its login. Quit every Codex of this account, then start one again to share them.":                                                                                                                     "ログインの写しで動いている Codex があるため、codex/%s の会話はまだ分かれたままです。共有するには、このアカウントの Codex をすべて終了してから、起動し直してください。",
	"The conversations in %s stay apart from those of the other codex accounts, because kae does not share %s: it is a link or another user can change it.":                                                                                                                                    "%s の会話は、ほかの codex アカウントと共有していません。%s がリンクであるか、ほかのユーザーが変更できるためです。",
	"Your Codex settings changed, so this app starts with a new copy of them. The settings it had are kept in its %s.":                                                                                                                                                                         "Codex の設定が変わったため、このアプリの設定を新しい写しに替えます。これまでの設定は、アプリ側の %s に残します。",
	"After an app update, open this app again with kae app open codex %s.":                                                                                                                                                                                                                     "アプリの更新後は、kae app open codex %s でこのアプリを開き直してください。",
	"An earlier removal of the ChatGPT app of codex/%s did not finish. To finish it, run: kae app rm codex %s":                                                                                                                                                                                 "codex/%s の ChatGPT アプリの削除が途中で止まっています。続けるには kae app rm codex %s を実行してください。",
	// resident_desktop.go: the ChatGPT app's outcomes.
	"A ChatGPT app opened by kae is running, so kae did not restart ChatGPT. Quit the shared ChatGPT app yourself, then run kae app open codex.":     "kae が開いた ChatGPT アプリが起動中のため、ChatGPT を再起動しませんでした。共通の ChatGPT アプリを終了してから、kae app open codex を実行してください。",
	"codex: the ChatGPT app quit, but a ChatGPT app opened by kae is running now, so kae did not open it again. To open it, run kae app open codex.": "codex: ChatGPT アプリは終了しましたが、kae が開いた別の ChatGPT アプリが起動したため、開き直しませんでした。開くには kae app open codex を実行してください。",
	"codex: left the ChatGPT app running; it keeps the codex account it started with until you quit and reopen it":                                   "codex: ChatGPT アプリは起動したままにします。終了して起動し直すまで、起動時の codex アカウントを使い続けます。",

	"codex: the ChatGPT app is no longer running, so kae leaves it closed; it uses the codex account now live when you open it": "codex: ChatGPT アプリはもう起動していないため、閉じたままにします。次に起動すると、現在有効な codex アカウントを使います。",

	"codex: the ChatGPT app quit, but kae could not open it again (open -b %s); open it yourself": "codex: ChatGPT アプリは終了しましたが、kae は起動し直せませんでした（open -b %s）。アプリを手動で起動してください。",

	"codex: the ChatGPT app did not quit in time and kae left it running; it may be asking you to confirm the quit, and kae will not reopen it, so open it yourself after it quits; until then it keeps the codex account it started with": "codex: ChatGPT アプリが時間内に終了しなかったため、kae は起動したままにしました。アプリが終了の確認を求めている可能性があり、kae は起動し直さないので、終了した後に手動で起動してください。それまでは起動時の codex アカウントを使い続けます。",

	"codex: macOS did not let kae control the ChatGPT app; to use the codex account now live, quit it yourself (Command-Q in the app) and open it again": "codex: macOS が kae による ChatGPT アプリの操作を許可しませんでした。現在有効な codex アカウントを使うには、アプリで Command-Q を押して終了し、もう一度起動してください。",

	"codex: could not ask the ChatGPT app to quit; to use the codex account now live, quit it yourself (Command-Q in the app) and open it again": "codex: ChatGPT アプリに終了を要求できませんでした。現在有効な codex アカウントを使うには、アプリで Command-Q を押して終了し、もう一度起動してください。",

	// run.go.
	"%s has no home-isolation env var; it keeps the real home (%s isolates claude and codex only)": "%s にはホームを独立させる環境変数がないため、実ホームのままです（%s で独立させられるのは claude と codex だけです）。",

	"%s refreshed its login during the run and %s/%s was already the active account, so the live %s login stays as the child left it; backup %s holds the older one, which %s may be unable to refresh":               "実行中に %[1]s がログインを更新し、%[2]s/%[3]s はすでに有効なアカウントでした。そのため、現在の %[4]s のログインは子プロセスが残したままにします。バックアップ %[5]s には古いログインがありますが、%[6]s はそれを更新できないかもしれません。",
	"%s refreshed its credential during the run and %s/%s was already the active account, so restoring backup %s would put back a copy %s can no longer refresh; leaving the live %s credential as the child left it": "実行中に %[1]s が認証情報をリフレッシュし、%[2]s/%[3]s はすでに有効なアカウントでした。バックアップ %[4]s を復元すると、%[5]s がもうリフレッシュできないコピーを戻してしまうため、現在の %[6]s の認証情報は子プロセスが残したままにします。",

	"could not back up the live state kae declined to adopt: %v":                                                                               "kae が取り込まないと判断した現在の状態をバックアップできませんでした: %v",
	"run -i: %s runs in %s\n  (shared with `kae use -i %s`; concurrent `kae use -s` in other shells is not blocked)":                           "run -i: %s は %s で実行します。\n  （kae use -i %s と共有します。ほかのシェルで同時に実行する kae use -s はブロックされません）",
	"Claude account %s has local shared-settings overrides (%s); to back them up and relink, run: kae run --relink-shared-config claude %s":    "Claude アカウント %s にローカル設定（%s）があります。退避して共有に戻すには kae run --relink-shared-config claude %s を実行してください",
	"kae cannot confirm that the managed login of %s still belongs to that account after Claude exited; before other sessions use it, %s":      "Claude の終了後、%s の管理ログインがこのアカウントのものか確認できません。%s（ほかのセッションで使う前に実行します）",
	"kae could not confirm that the managed login of claude/%s belongs to that account, and goes on; if Claude shows another account, run: %s": "claude/%s の管理ログインがこのアカウントのものか確認できないまま続けます。再ログイン（Claude が別のアカウントを表示する場合）: %s",
	"run -i: claude uses the managed login of %s from %s":                                                                                      "run -i: claude は %s の管理対象のログインを %s から使います",
	"Claude shared-config backups: %s":                         "Claude の共有設定の退避先: %s",
	"Claude account %s has no local shared-settings overrides": "Claude アカウント %s に退避対象のローカル設定はありません",
	"Would restore shared links for Claude account %s: %s":     "Claude アカウント %s で共有リンクに戻す項目: %s",
	"Restored shared links for Claude account %s: %s":          "Claude アカウント %s で共有リンクに戻した項目: %s",
	"the account in %s changed while the child ran and kae wrote it back: claude records there the account it runs on, so the child's claude/%s most likely changed it": "子の実行中に %s のアカウント情報が変わったため、元に書き戻しました。claude は動いているアカウントをそこに記録するので、子の claude/%s が書き換えた可能性が高いです",
	"could not resolve the mise shim %s; a claude the child starts by name does not pass through kae's entry":                                                           "mise の shim %s を解決できませんでした。子が名前で起動する claude は kae の入口を通りません",
	"previous auth state restored (backup %s)": "以前の認証状態を復元しました（バックアップ %s）。",
	// storelink.go.
	"%s is not a kae link; leaving it unchanged. This directory's %s store is %s": "%[1]s は kae のリンクではないため、変更せずに残します。このディレクトリの %[2]s のストアは %[3]s です。",
	"could not update the store link %s: %v":                                      "ストアへのリンク %s を更新できませんでした: %v",
	// switch.go.
	"%s: %s": "%s: %s",
	"%d tools need a re-login before use: %s": "使う前に再ログインが必要なツールが %d 個あります: %s",
	// relogin_claude_renewal.go.
	"could not record the rejected Claude renewal for claude/%s in the state file": "提供元が拒否した claude/%s の Claude のリフレッシュを状態ファイルに記録できませんでした",
	"could not withdraw the rejected Claude login of claude/%s in the state file":  "無効と記録した claude/%s の Claude のログインを状態ファイルから取り消せませんでした",

	// kae approve claude (internal/cmd/approve.go) and its adapter writer.
	"%d pairs across organizations were left out; add --cross-organization to include them": "組織をまたぐ %d 組は含めていません。含めるには --cross-organization を付けてください。",
	"claude/%s has no organization in its saved login, so no pair with it can be written":   "claude/%s は保存済みログインに組織がないため、このアカウントを含む組は書き込めません。",

	// kae approve claude (internal/cmd/approve.go) and its adapter writer.
	"the account-move approval was not written (%s).":                                  "アカウント移動の許可は書き込んでいません（%s）。",
	"1 pair across organizations was left out; add --cross-organization to include it": "組織をまたぐ 1 組は含めていません。含めるには --cross-organization を付けてください。",

	// kae use's check of open Claude conversations (internal/cmd/claude_account_choice.go).
	"1 open Claude conversation may stop at Claude's account choice after this switch; to write its approvals with those of every other registered pair, run: %s":     "切替の後、開いている Claude の会話 1 件が Claude のアカウント選択で止まる可能性があります。足りない許可を、ほかの登録済みの組の分も含めて書き込むには次を実行してください: %s",
	"1 open Claude conversation may stop at Claude's account choice after this switch":                                                                                "切替の後、開いている Claude の会話 1 件が Claude のアカウント選択で止まる可能性があります",
	"%d open Claude conversations may stop at Claude's account choice after this switch; to write their approvals with those of every other registered pair, run: %s": "切替の後、開いている Claude の会話 %d 件が Claude のアカウント選択で止まる可能性があります。足りない許可を、ほかの登録済みの組の分も含めて書き込むには次を実行してください: %s",
	"%d open Claude conversations may stop at Claude's account choice after this switch":                                                                              "切替の後、開いている Claude の会話 %d 件が Claude のアカウント選択で止まる可能性があります",
	"could not tell whether 1 open Claude conversation would stop at Claude's account choice after this switch":                                                       "開いている Claude の会話 1 件は、切替の後に Claude のアカウント選択で止まるかどうか分かりません",
	"could not tell whether %d open Claude conversations would stop at Claude's account choice after this switch":                                                     "開いている Claude の会話 %d 件は、切替の後に Claude のアカウント選択で止まるかどうか分かりません",
	"could not read the registry record of a running Claude session, so its conversation was not checked":                                                             "起動中の Claude のセッションの登録を 1 件以上読み取れないため、その会話は確認していません",
	"could not read Claude's session registry, so open Claude conversations were not checked":                                                                         "Claude のセッション登録を読み取れないため、開いている Claude の会話は確認していません",
	"open Claude conversations that use your own CLAUDE_CONFIG_DIR were not checked; kae can check only those under ~/.claude":                                        "自分で設定した CLAUDE_CONFIG_DIR を使う Claude の会話は確認していません。kae が確認できるのは ~/.claude の会話だけです",
	"more Claude sessions are running than kae reads, so some open conversations were not checked":                                                                    "起動中の Claude のセッションが kae の読み取る上限より多いため、一部の会話は確認していません",

	// kae run --resume's check before a Claude resume (internal/cmd/run_resume_check.go).
	"could not check whether this conversation stops at Claude's account choice; launching it": "この会話が Claude のアカウント選択で止まるかどうか確認できませんでした。起動します",
	"this conversation may stop at Claude's account choice under claude/%s":                    "この会話は claude/%s では Claude のアカウント選択で止まる可能性があります",

	// What a Claude relogin could not carry (internal/cmd/claude_managed_activation.go).
	"kae cannot carry some of claude/%s's own Claude settings into the new login's store (%s); the previous store keeps them, so set them again in Claude after the re-login":                                                                                        "claude/%s だけの Claude の設定の一部（%s）は、新しいログインの保存先に引き継げません。前の保存先には残るので、再ログインの後に Claude でもう一度設定してください。",
	"the Claude configuration in the previous store of claude/%s is missing; the settings it had inherited (%s) follow the real home":                                                                                                                                "claude/%s の前の保存先に Claude の設定ファイルがありません。継承していた設定（%s）は実ホームの設定に従います。",
	"the Claude configuration in the previous store of claude/%s is missing; of the settings it had inherited (%s), workspace trust and account-move approvals are not inherited again and the others follow the real home, so accept again in Claude what you need": "claude/%s の前の保存先に Claude の設定ファイルがありません。継承していた設定（%s）のうち、作業先の信頼とアカウント移動の許可は引き継がず、ほかは実ホームの設定に従います。必要な許可は Claude でもう一度与えてください。",

	// What a Claude shared-config launch beside a running Claude could not add (internal/cmd/run_claude_inheritance.go).
	"kae could not add what changed in the real home's Claude configuration (%s) to claude/%s: %s; Claude starts without it, and the next kae run claude %s tries again": "実ホームの Claude の設定で変わったもの（%s）を claude/%s に追加できませんでした: %s。Claude は反映しないまま起動します。次の kae run claude %s でもう一度追加します。",
	"Claude's save lock stayed held, by a save in progress or a lock left behind":                                                                                        "Claude の保存のロックが外れません（保存中か、残ったロック）",
	"the write failed": "書き込みに失敗しました",
	"kae did not add settings the real home turns off in another workspace (%s) to claude/%s; to add them, close this account's other Claude conversations, then start Claude again": "実ホームの別の作業先で無効にしている設定（%s）は claude/%s に追加しませんでした。追加するには、このアカウントのほかの Claude の会話を閉じてから、もう一度起動してください。",
	"theme":                                 "テーマ",
	"onboarding":                            "初期設定",
	"onboarding version":                    "初期設定の版",
	"MCP servers":                           "MCP サーバー",
	"MCP servers turned off in a workspace": "作業先で無効にした MCP サーバー",
	"workspace trust":                       "作業先の信頼",
	"account-move approvals":                "アカウント移動の許可",
	"notice acknowledgements":               "案内への同意",
	"%s (%d)":                               "%s %d 件",
	"%s, %s":                                "%s、%s",
}
