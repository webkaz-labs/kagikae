package l10n

// jaChecks renders the messages of `kae doctor` checks, `adapter.Check.Message`
// and `Info.Warnings` among them: the text that is a Msg and reaches JSON in
// English. Keys are grouped by source file.
var jaChecks = map[string]string{
	// freshness.go (shared with doctor and pin).
	"snapshot credential is stale: %s":               "スナップショットの認証情報が失効しています: %s。",
	"snapshot credential %s":                         "スナップショットの認証情報は、%s。",
	"%s; %s":                                         "%s。%s",
	"%s emptied it after a failed token refresh":     "トークンの更新に失敗し、%s が認証情報を空にしました",
	"it expired %s and its refresh token expired %s": "認証情報は %s に期限切れになり、リフレッシュトークンも %s に期限切れになりました",
	"it expired %s and has no refresh token":         "認証情報は %s に期限切れになり、リフレッシュトークンもありません",
	"needs an interactive re-login in %s (%s)":       "あと %sで対話的な再ログインが必要になります（%s）",
	"%d day(s)":     "%d 日",
	"%d hour(s)":    "%d 時間",
	"under an hour": "1 時間未満",
	" (%s)":         "（%s）",
	"confirm account %s and the intended global store outside a bound directory; stop other sessions using that credential, then, %s": "固定したディレクトリの外で、アカウント %s と意図したグローバルの認証ストアを確認してください。その認証情報を使っている他のセッションを止めてください。%s",
	"to log in again as the active account outside a bound directory, run: kae relogin %s (captures the new login and keeps it live)": "再ログイン: kae relogin %s（固定したディレクトリの外で実行します。新しいログインを登録し、そのまま使います）",
	"to log in as that account, run: kae add --restore %s %s (captures the new login and restores the previous live state)":           "そのアカウントでログインするには kae add --restore %s %s を実行してください（新しいログインを登録し、直前の状態に戻します）",
	"to log in as that account, run: kae add claude %s (captures the new login and restores the previous live state)":                 "そのアカウントでログインするには kae add claude %s を実行してください（新しいログインを登録し、直前の状態に戻します）",
	"switch to another account with kae use claude <account>, then run: kae add claude %s, and log in as claude/%s":                   "kae use claude <account> で別のアカウントに切り替えてから kae add claude %s を実行し、claude/%s でログインしてください",
	"to sign in again, run: kae relogin claude %s":                                    "再ログイン: kae relogin claude %s",
	"to sign in again, run: %s, then, so ordinary terminals use that login, run: %s":  "再ログイン: %s。続けて、通常の端末がそのログインを使うようにするには %s を実行してください",
	"Claude is signed in as claude/%s, not kae's current account claude/%s; %s":       "Claude が kae の現在のアカウント claude/%[2]s ではなく claude/%[1]s でログインしています。%[3]s",
	"Claude is signed in as another account than kae's current account claude/%s; %s": "Claude が kae の現在のアカウント claude/%s とは別のアカウントでログインしています。%s",

	// config (internal/config) and doctor.go.
	"unknown config key %q ignored":                                   "設定ファイルの不明なキー %q は無視しました。",
	"[tools.%s] ignored: %s was removed; use %s instead":              "[tools.%s] は無視しました。%s は削除されました。代わりに %s を使ってください。",
	"profiles.%s.accounts.%s ignored: %s was removed; use %s instead": "profiles.%s.accounts.%s は無視しました。%s は削除されました。代わりに %s を使ってください。",
	"config %s: %v":      "設定ファイル %s: %v",
	"config: %s":         "設定ファイル: %s",
	"secret backend: %s": "シークレットストア: %s",
	"secret backend: %s (plaintext file backend; secrets are stored unencrypted)": "シークレットストア: %s（平文のファイルバックエンドです。シークレットは暗号化されずに保存されます）",
	"%s not found in PATH; the %s binding has no effect until it is installed":    "%s が PATH に見つかりません。インストールするまで、%s の固定の内容は効果がありません。",
	"profile %s: %s token %s is not stored; run: kae companion add %s %s %s":      "プロファイル %s: %s のトークン %s が保存されていません。kae companion add %s %s %s を実行してください。",
	"snapshot %q is stale: %s": "スナップショット %q は失効しています: %s。",
	"%s uses the managed Claude login of claude/%s, but kae finds no selected managed login; run: %s":                                                                                                                                                       "%s は claude/%s の管理ログインを使っていますが、選択中の管理ログインが見つかりません。%s を実行してください",
	"the Claude user settings use the managed Claude login of claude/%s, but kae finds no selected managed login; run: %s":                                                                                                                                  "Claude のユーザー設定は claude/%s の管理ログインを使っていますが、選択中の管理ログインが見つかりません。%s を実行してください",
	"the Claude user settings do not name the selected managed Claude login of claude/%s as kae renders it; to point them at it, run: %s":                                                                                                                   "Claude のユーザー設定は、claude/%s の選択中の管理ログインを kae が書く形で指していません。そのログインを指すには %s を実行してください",
	"%s does not name the selected managed Claude login of claude/%s as kae renders it; to adopt it, run: %s":                                                                                                                                               "%s は claude/%s の選択中の管理ログインを kae が書き出す形で指していません。切り替えるには %s を実行してください",
	"the managed Claude login of claude/%s bound to %s passed its sign-in deadline (%s); to log in again, run: cd %s && kae relogin claude":                                                                                                                 "%[2]s に固定した claude/%[1]s の管理ログインはサインインの期限（%[3]s）を過ぎています。再ログイン: cd %[4]s && kae relogin claude",
	"the managed Claude login of claude/%s bound to %s needs an interactive re-login in %s (%s); to log in again, run: cd %s && kae relogin claude":                                                                                                         "%[2]s に固定した claude/%[1]s の管理ログインは %[3]s 以内（%[4]s）に対話的な再ログインが必要です。再ログイン: cd %[5]s && kae relogin claude",
	"automatic login maintenance for %s is on but its background job is not running, so no login is renewed; to resume, run: %s":                                                                                                                            "%s の認証の自動更新はオンですが、バックグラウンドの処理が停止しているため、ログインは更新されません。再開するには %s を実行してください。",
	"automatic login maintenance for %s is on but its background job is not running, so no login is renewed; kae starts it again by itself, from its other background job or the next time kae runs in a terminal without arguments":                        "%s の認証の自動更新はオンですが、バックグラウンドの処理が停止しているため、ログインは更新されません。kae が自動で再開します（もう一方のバックグラウンドの処理から、または次に端末で kae を引数なしで実行したとき）。",
	"automatic login maintenance for %s is on but waits: the %s executable is missing or no longer trusted, so no login is renewed; kae goes on by itself once it is back":                                                                                  "%s の認証の自動更新はオンですが、%s の実行ファイルが見つからないか、信頼できなくなったため、待っています。その間、ログインは更新されません。実行ファイルが戻ると、kae が自動で続けます。",
	"automatic login maintenance for %s is on but its background job could not be verified; to check it and start it if it is stopped, run: %s":                                                                                                             "%s の認証の自動更新はオンですが、バックグラウンドの処理を確認できませんでした。確認し、停止していれば再開するには %s を実行してください。",
	"automatic login maintenance for claude is on but stopped: the kae it was enabled with is missing or no longer trusted; to resume, run: %s, then: %s":                                                                                                   "claude の認証の自動更新はオンですが、停止しています。有効にしたときの kae が見つからないか、信頼できなくなりました。再開するには %s を実行し、続けて %s を実行してください。",
	"automatic login maintenance for %s is on but waits: its background job last did not find the %s that this terminal finds, so no login is renewed; kae registers that one the next time it runs in a terminal without arguments; to do it now, run: %s": "%s の認証の自動更新はオンですが、待っています。この端末から見つかる %s を、バックグラウンドの処理は前回見つけられませんでした。その間、ログインは更新されません。次に端末で kae を引数なしで実行すると、見つかったものを kae が登録します。すぐに登録するには %s を実行してください。",
	"managed launches through kae run %s %s still work: they use the account's managed login":                                                                                                                                                               "kae run %s %s の管理起動は、このアカウントの管理ログインを使うため引き続き使えます",
	"snapshot %q %s": "スナップショット %q: %s。",
	"the live %s credential of active account %s is stale: %s":                                                                                                                              "有効なアカウント %[2]s の現在の %[1]s の認証情報は失効しています: %[3]s。",
	"the live %s credential of active account %s %s":                                                                                                                                        "有効なアカウント %[2]s の現在の %[1]s の認証情報: %[3]s。",
	"could not read %s (%v), so kae cannot say which account is active for any tool; run: kae use <tool> <account> (rewrites it)":                                                           "%s を読み取れませんでした（%v）。そのため、どのツールでどのアカウントが有効か kae には判断できません。kae use <tool> <account> を実行してください（読み取れなかったファイルを書き直します）。",
	"state records %s/%s as active but its snapshot could not be read (%v), so kae cannot confirm it":                                                                                       "状態ファイルは %s/%s を有効なアカウントとして記録していますが、そのスナップショットを読み取れませんでした（%v）。そのため kae は確認できません。",
	"state records %s/%s as active but that snapshot no longer exists, so kae cannot say which %s account is live; to pick one, run: kae use %s <account> (kae ls shows the captured ones)": "状態ファイルは %s/%s を有効なアカウントとして記録していますが、そのスナップショットはもう存在しません。そのため、%s のどのアカウントが現在使われているか kae には判断できません。アカウントを選ぶには kae use %s <account> を実行してください（登録済みのアカウントは kae ls で確認できます）。",
	"the secret store has an item for %s/%s, but this data directory (%s) has no record of that account; another data directory may be using it, so kae does not remove it":                 "シークレットストアに %s/%s の項目がありますが、このデータディレクトリ（%s）にはそのアカウントの記録がありません。別のデータディレクトリで使っているアカウントかもしれないため、kae は削除しません。",
	"secret item for %s/%s has no snapshot dir; to remove it, run: kae account rm %s %s":                                                                                                    "%s/%s のシークレット項目に対応するスナップショットのディレクトリがありません。削除するには kae account rm %s %s を実行してください。",
	"snapshot %q declares a stored %s payload the secret backend does not have, so applying it cannot restore that artifact; %s":                                                            "スナップショット %q は %s の保存データを持つと記録していますが、シークレットストアにありません。そのため、このスナップショットを適用しても、その認証要素を復元できません。%s。",

	// credential_conflict.go.
	"%s, so kae will not file it under any account; %s":                           "%[1]s。そのため kae はどのアカウントとしても保存しません。%[2]s。",
	"log in to %s again as the account you mean to use":                           "使うつもりのアカウントで %s に改めてログインしてください",
	"%s, so switching to it applies a login that is partly another account's; %s": "%[1]s。そのため、このスナップショットに切り替えると、一部が別のアカウントのものであるログインが適用されます。%[2]s。",
	// The trailing space keeps the quoted name apart from the particle the fact appends.
	"snapshot %q": "スナップショット %q ",

	// dircred_checks.go.
	"the %s credential bound to %s is stale: %s; %s":                             "ディレクトリ %[2]s に固定した %[1]s の認証情報は失効しています: %[3]s。%[4]s。",
	"the %s credential bound to %s needs an interactive re-login in %s (%s); %s": "ディレクトリ %[2]s に固定した %[1]s の認証情報は、あと %[3]sで対話的な再ログインが必要になります（%[4]s）。%[5]s。",
	"the %s credential bound to %s is older than another copy of %s/%s (%s); %s's refresh token rotates single-use, so if the two are copies of one login only the newer one can still refresh and the session in that directory cannot be renewed past %s; %s": "ディレクトリ %[2]s に固定した %[1]s の認証情報は、%[3]s/%[4]s の別のコピー（%[5]s）より古くなっています。%[6]s のリフレッシュトークンは 1 回使うと入れ替わるため、2 つが同じログインのコピーであれば、更新できるのは新しいほうだけです。そのディレクトリのセッションは %[7]s を過ぎると更新できません。%[8]s。",
	"the store bound to %s": "%s に固定したストア",
	"re-bind that directory from the newer snapshot, no login needed; run: cd %s && kae pin %s %s":                                                                                                       "新しいスナップショットからそのディレクトリを固定し直してください。ログインは不要です。cd %s && kae pin %s %s を実行してください",
	"the directory bound to %s/%s (%s) keeps its own copy of that account's credential; another directory or `kae use -i` on the same account will invalidate it — to re-bind it, run: cd %s && kae pin": "%s/%s に固定したディレクトリ（%s）は、そのアカウントの認証情報を独自のコピーとして持っています。同じアカウントで別のディレクトリまたは kae use -i を使うと、このコピーは無効になります。固定し直すには cd %s && kae pin を実行してください。",
	"the %s identity cache in %s names an account other than %s/%s, which that directory binds: either something logged in there as another account — in which case that directory is running an account its binding does not name — or kae could not apply the identity when it bound the directory, and %s displays the wrong account while running the bound one (kae cannot tell those apart offline). To make the binding true again: %s; to keep what is there instead, bind the directory to that account": "%[2]s の %[1]s のログイン中アカウントの記録が、そのディレクトリが固定している %[3]s/%[4]s とは別のアカウントを指しています。原因は 2 つ考えられます。1 つは、そこで別のアカウントとしてログインした場合で、そのディレクトリは固定の内容に反するアカウントで動いています。もう 1 つは、ディレクトリを固定したときに kae がこの記録を適用できなかった場合で、%[5]s は固定したアカウントで動きながら別のアカウントを表示します。kae はオフラインでは両者を区別できません。固定を正しい状態に戻す手順: %[6]s。そのままにしておく場合は、そのディレクトリをそのアカウントに固定し直してください。",

	// claude_owner_mismatch.go.
	"snapshot %q holds a saved credential of another account than the one it records, so kae declines that account's own later logins; %s":        "スナップショット %q は、記録しているアカウントとは別のアカウントの認証情報を保存しています。そのため kae は、そのアカウント自身の以後のログインを取り込みません。%s。",
	"to replace it with a new login of that account, run outside a bound directory: kae relogin claude %s --scope global":                         "保存済みのログインは新しいログインで置き換えます。再ログイン: kae relogin claude %s --scope global（固定したディレクトリの外で実行します）",
	"to replace it with a new login of that account, run outside a bound directory: kae use claude %s, then kae relogin claude %s --scope global": "保存済みのログインは新しいログインで置き換えます。先に kae use claude %s を実行してください。続けて、再ログイン: kae relogin claude %s --scope global（どちらも固定したディレクトリの外で実行します）",

	"ordinary terminals, kae use and kae run -s use the managed login and are not affected, but kae use -i, kae run -i and directories bound to this account's own store (not its managed login) build the store from the saved credential and may run as that other account": "通常の端末、kae use、kae run -s は管理ログインを使うため影響しません。kae use -i、kae run -i、このアカウントの認証ストアに固定したディレクトリ（管理ログインに固定したものを除く）は、保存済みのログインから認証ストアを作るため、別のアカウントとして動くおそれがあります",

	// identity_drift.go.
	"account %s: the live %s login is another account's, so something outside kae signed in; to go back to %s, run: kae use %s %s (its backup keeps the other login); to register that login instead, run: kae add --no-login %s <account>": "アカウント %[1]s: 現在の %[2]s のログインは別のアカウントのものです。kae の外でログインした可能性があります。%[3]s に戻すには kae use %[4]s %[5]s を実行してください（もう一方のログインはそのバックアップに残ります）。そのログインを登録するには kae add --no-login %[6]s <account> を実行してください",
	"%s/%s: recorded identity is not an account record; kae cannot use it to attribute credentials; %s":                                                                                                                                     "%s/%s: 保存されたログイン識別子は、アカウントの記録の形式ではありません。そのため kae は、認証情報の持ち主の判断にそれを使えません。%s。",
	"account %s: no %s identity recorded yet; start %s only after verifying its account and global store, then %s":                                                                                                                          "アカウント %[1]s: %[2]s のログイン中アカウントの記録がまだ保存されていません。%[3]s を起動するのは、そのアカウントとグローバルの認証ストアを確認したあとにしてください。%[4]s。",
	"to re-apply it, run: kae use %s %s. If it drifts again, an upstream behaviour assumption may have changed (docs/VALIDATION.md \"Upstream Behaviour Assumptions\")":                                                                     "再適用するには kae use %s %s を実行してください。再びずれる場合は、上流の動作の前提が変わった可能性があります（docs/VALIDATION.md の Upstream Behaviour Assumptions を参照）",
	"account %s: the live %s identity is missing while this account is active; %s may rebuild it on its next run — otherwise %s":                                                                                                            "アカウント %[1]s: このアカウントが有効なのに、現在の %[2]s のログイン中アカウントの記録がありません。%[3]s は次回の実行時に再作成することがあります。再作成されない場合は、%[4]s。",
	"account %s: the live %s identity differs from the one kae applied, so %s can name the wrong account; something outside kae rewrote it (a manual login, or a change in how %s maintains it) — %s":                                       "アカウント %[1]s: 現在の %[2]s のログイン中アカウントの記録が、kae が適用したものと異なります。そのため %[3]s が別のアカウントを表示することがあります。kae の外で書き換えられています（手動のログイン、または %[4]s がこの記録を保守する方法の変更など）。%[5]s。",

	// upstream_version.go.
	"kae cannot read when %s's behaviour assumptions were last verified (%q is not YYYY-MM-DD), so their age is unknown":                                                                                                                                                                                                    "kae は %s の動作の前提を最後に検証した日付を読み取れません（%q は YYYY-MM-DD の形式ではありません）。そのため、検証からの経過日数が分かりません。",
	"kae's %s behaviour assumptions were last verified on %s (%d days ago) and nothing has re-checked them since; the version signal only fires when %s is upgraded, so re-verify the rows in docs/VALIDATION.md \"Upstream Behaviour Assumptions\"":                                                                        "kae の %s の動作の前提は、%s（%d 日前）に最後に検証されたきりで、その後は再確認されていません。バージョンの検出は %s をアップグレードしたときにしか働かないため、docs/VALIDATION.md の Upstream Behaviour Assumptions の各行を再検証してください。",
	"installed claude %s is newer than %s, the release kae's managed renewal, browser login and managed-store quota were last trialed on; kae still uses it, but its behaviour is unverified until those trials are repeated (docs/ADAPTERS.md \"Verified Upstream Versions\")":                                             "インストール済みの claude %s は、kae が管理対象のリフレッシュ、ブラウザーログイン、管理対象ストアの利用枠の読み取りを最後に試験したリリース %s より新しいバージョンです。kae は引き続き使用しますが、それらの試験を繰り返すまで動作は未検証です（docs/ADAPTERS.md の Verified Upstream Versions）。",
	"installed %s %s is past %s, the version kae's behaviour assumptions were last verified against; the layout guards still pass when only the behaviour changed (a field the tool stops maintaining, a cache it stops refreshing), so re-verify the assumptions in docs/VALIDATION.md \"Upstream Behaviour Assumptions\"": "インストール済みの %s %s は、kae が動作の前提を最後に検証したバージョン %s を超えています。動作だけが変わった場合（ツールが保守しなくなった項目や、更新しなくなったキャッシュなど）は、構造の検査は通り続けるため、docs/VALIDATION.md の Upstream Behaviour Assumptions の前提を再検証してください。",

	// resident_drift.go.
	"%s's managed daemon is not using the live credential's account, and neither are the sessions connected to it; to make it use the live account, run: %s": "%s の管理デーモンは現在の認証情報のアカウントを使っておらず、デーモンに接続したセッションも同じです。現在のアカウントを使わせるには %s を実行してください。",
	"kae cannot read which account %s's managed daemon holds, so it cannot tell whether the daemon uses the live account; if it does not, run: %s":           "kae は %s の管理デーモンが使っているアカウントを読み取れないため、デーモンが現在のアカウントを使っているか判断できません。使っていない場合は %s を実行してください。",

	// resident_daemon_version.go.
	"%s's managed daemon reports that it is running, but not at the socket kae looks for, so %s has changed where it puts the socket and a switch can no longer find the daemon to restart it; after each %s switch, run: %s": "%s の管理デーモンは起動中と報告していますが、kae が探すソケットにはありません。%s がソケットの置き場所を変えたため、切替でデーモンを見つけて再起動できなくなっています。%s を切り替えるたびに %s を実行してください。",

	// companion_drift.go and companion_token_drift.go.
	"profile %s: git %s is unset here but the binding sets %q; the binding is not active in this shell, so a commit would use the wrong identity; run: mise env, mise trust if untrusted, or kae pin if the binding itself no longer exists": "プロファイル %s: git の %s がここでは未設定ですが、固定の内容では %q が設定されています。このシェルでは固定の内容が有効になっていないため、コミットが別の作者情報で行われます。mise env を実行してください。信頼していない場合は mise trust を、固定自体がもう存在しない場合は kae pin を実行してください。",
	"profile %s: git %s is %q here but the binding sets %q; a repo-local override or an inactive binding makes commits use the wrong identity (check: git config --show-origin %s)":                                                          "プロファイル %s: git の %s はここでは %q ですが、固定の内容では %q が設定されています。リポジトリ固有の上書きか、有効になっていない固定の内容のため、コミットが別の作者情報で行われます（確認: git config --show-origin %s）。",
	"profile %s: %s is bound to login %q but %s is unset here; the binding is not active in this shell, so %s would act as the wrong account; run: mise env, or mise trust if untrusted":                                                     "プロファイル %s: %s はログイン %q に固定されていますが、ここでは %s が未設定です。このシェルでは固定の内容が有効になっていないため、%s は別のアカウントとして動作します。mise env を実行してください。信頼していない場合は mise trust を実行してください。",
	"profile %s: could not verify the %s token's login against the bound %q (%s); the token may be invalid or the network unreachable":                                                                                                       "プロファイル %s: %s のトークンのログインを、固定したログイン %q と照合して確認できませんでした（%s）。トークンが無効か、ネットワークに接続できない可能性があります。",
	"profile %s: the %s token resolves to login %q but the binding expects %q; this directory's token is for the wrong account":                                                                                                              "プロファイル %s: %s のトークンはログイン %q に解決されますが、固定の内容が期待するのは %q です。このディレクトリのトークンは別のアカウントのものです。",

	// pinindex.go.
	"the bound-directory index could not be read completely; some bound-directory checks could not run and shared credential attribution is unavailable; restore readable bound-directory records before retrying": "固定したディレクトリの索引を最後まで読み取れませんでした。一部の固定したディレクトリの検査を実行できず、共有している認証情報の持ち主の判断もできません。読み取れる固定したディレクトリの記録を復旧してから、もう一度実行してください。",
	"%s was bound with kae pin but its recorded path no longer exists; it may have been deleted or moved, so kae left its per-directory store unchanged":                                                           "%s は kae pin で固定されましたが、記録されたパスがもう存在しません。削除または移動された可能性があるため、kae はそのディレクトリ専用のストアを変更していません。",
	"%s is bound but its fragment could not be read (%v), so its binding was not checked":                                                                                                                          "%s は固定されていますが、フラグメントを読み取れませんでした（%v）。そのため固定の内容は検査していません。",
	"%s is bound to %s/%s, which is not captured; to re-bind it, run: cd %s && kae pin %s <account>":                                                                                                               "%s は %s/%s に固定されていますが、そのアカウントは登録されていません。固定し直すには cd %s && kae pin %s <account> を実行してください。",

	// adapter.go.
	"%s not found in PATH":                       "%s が PATH に見つかりません。",
	"%s found in PATH":                           "%s が PATH にあります。",
	"%s is group/world readable; expected 0600":  "%s がグループまたは全員に読み取れる権限になっています。0600 にしてください。",
	"%s is set and overrides the switched login": "%s が設定されているため、切り替えたログインより優先されます。",
	"driver: %s":                                 "ドライバー: %s",

	// claude.go.
	"CLAUDE_CONFIG_DIR is relative: claude resolves it against its own working directory, so kae writes the identity cache (and, under the file driver, the credential) where claude does not read it — set an absolute path. The keychain item is unaffected: its service name hashes the variable's raw value, not a resolved path.": "CLAUDE_CONFIG_DIR が相対パスです。claude は自身の作業ディレクトリを基準に解決するため、kae はログイン中アカウントの記録（ファイルドライバーでは認証情報も）を、claude が読まない場所に書きます。絶対パスを設定してください。キーチェーン項目は影響を受けません。サービス名は、解決後のパスではなく変数の値そのものから作られるためです。",
	"CLAUDE_SECURESTORAGE_CONFIG_DIR is relative: claude resolves it against its own working directory, so under the file driver kae writes the credential where claude does not read it — set an absolute path. The keychain item is unaffected: its service name hashes the variable's raw value, not a resolved path.":              "CLAUDE_SECURESTORAGE_CONFIG_DIR が相対パスです。claude は自身の作業ディレクトリを基準に解決するため、ファイルドライバーでは kae が認証情報を、claude が読まない場所に書きます。絶対パスを設定してください。キーチェーン項目は影響を受けません。サービス名は、解決後のパスではなく変数の値そのものから作られるためです。",
	"USER is unset or empty, so a Claude started here without kae does not read the Keychain item kae uses, that of your macOS user name; run export USER=\"$(id -un)\" before you start it. A Claude that kae starts gets USER from kae.":                                                                                             "USER が未設定か空のため、ここから kae を使わずに起動した Claude は、kae が使うキーチェーン項目（macOS のユーザー名の項目）を読みません。起動する前に export USER=\"$(id -un)\" を実行してください。kae が起動する Claude には、kae が USER を渡します。",
	"live subscription credential found": "現在のサブスクリプションの認証情報があります。",
	"the login Keychain refused access without user interaction (security exit 36): this process is outside the macOS login session, for example under ssh or mosh, so a Claude started from it cannot read the Keychain either and uses %s instead": "ログインキーチェーンが、ユーザー操作なしのアクセスを拒否しました（security の終了コード 36）。このプロセスは macOS のログインセッションの外（ssh や mosh の配下など）にあるため、ここから起動した Claude もキーチェーンを読めず、代わりに %s を使います",
	"a plaintext Claude credential is at %s while the Keychain is the primary store; Claude started without Keychain access runs on it; %s":                                                                                                          "平文の Claude の認証情報が %s にあります。主な保存先はキーチェーンですが、キーチェーンを使えない環境で起動した Claude はこのファイルで動きます。%s",
	"kae cannot attribute it to an account":                      "kae はこのファイルのアカウントを判定できません",
	"it matches registered account %s":                           "このファイルは登録済みのアカウント %s と一致します",
	"it matches no registered account":                           "このファイルは登録済みのどのアカウントとも一致しません",
	"no live subscription credential (log in with claude first)": "現在のサブスクリプションの認証情報がありません（先に claude でログインしてください）。",

	// codex.go.
	"CODEX_HOME is relative: codex canonicalizes it against its own working directory, so both the store kae writes and the keyring account it derives from that path can differ from codex's — set an absolute path. codex refuses to start outright when the relative path does not exist in its working directory.": "CODEX_HOME が相対パスです。codex は自身の作業ディレクトリを基準に正規化するため、kae が書く認証ストアも、そのパスから導くキーリングのアカウントも、codex のものと食い違う場合があります。絶対パスを設定してください。相対パスが codex の作業ディレクトリに存在しない場合、codex は起動を拒否します。",
	"no Codex Auth keychain item for this codex home; log in with codex first":                                             "この codex ホームに対応する Codex Auth のキーチェーン項目がありません。先に codex でログインしてください。",
	"no auth.json and no %s keychain item for this codex home; log in with codex first":                                    "auth.json も、この codex ホームに対応する %s のキーチェーン項目もありません。先に codex でログインしてください。",
	"no auth.json found; either codex is not logged in or a keyring kae cannot read on this platform holds the credential": "auth.json が見つかりません。codex がログインしていないか、このプラットフォームで kae が読めないキーリングに認証情報があります。",
	"credential store: %s (auth.json)":                            "認証ストア: %s（auth.json）",
	"credential store: %s (%s keychain item for this codex home)": "認証ストア: %s（この codex ホームに対応する %s のキーチェーン項目）",
	"%s keychain item for this codex home found":                  "この codex ホームに対応する %s のキーチェーン項目があります。",
	"auth.json found": "auth.json があります。",
	"no %s keychain item for this codex home; log in with codex first": "この codex ホームに対応する %s のキーチェーン項目がありません。先に codex でログインしてください。",
	"no auth.json; log in with codex first":                            "auth.json がありません。先に codex でログインしてください。",
	"a %s keychain item exists for this codex home, but kae resolved the %s store (auth.json) — so codex may be reading a credential kae does not switch; check cli_auth_credentials_store in config.toml and re-verify the store rows in docs/VALIDATION.md": "この codex ホームに対応する %s のキーチェーン項目がありますが、kae は %s ストア（auth.json）に解決しました。そのため codex は、kae が切り替えない認証情報を読んでいる可能性があります。config.toml の cli_auth_credentials_store を確認し、docs/VALIDATION.md のストアの行を再検証してください。",

	// codex_app_doctor.go.
	"kae could not read the ChatGPT apps it opened: %v":                                                                                            "kae が開いた ChatGPT アプリの情報を読み取れませんでした: %v。",
	"The ChatGPT app of codex/%s has a file that other users of this Mac can reach: %s. Remove their access with chmod go= on it.":                 "codex/%s の ChatGPT アプリに、この Mac の他のユーザーがアクセスできるファイルがあります: %s。chmod go= で権限を外してください。",
	"The ChatGPT app of codex/%s has its own login, which kae does not save or renew. To start over, quit that app, then run kae app rm codex %s.": "codex/%s の ChatGPT アプリには、アプリ内でログインした別の認証情報があります。kae はこれを保存も更新もしません。作り直すには、そのアプリを終了してから kae app rm codex %s を実行してください。",
	"The ChatGPT app of codex/%s is open with an older login than the saved one. To replace it, run kae app open codex %s.":                        "codex/%s の ChatGPT アプリは、保存済みのものより古いログインで起動中です。新しくするには kae app open codex %s を実行してください。",
	"The login of the ChatGPT app of codex/%s has expired. To renew it, %s, then run kae app open codex %s.":                                       "codex/%s の ChatGPT アプリのログインは期限切れです。更新するには、%sした後に kae app open codex %s を実行してください。",

	// copilot.go.
	"COPILOT_HOME is relative: copilot resolves it against its own working directory, so kae only writes the file copilot reads while both run from the same directory (set an absolute path)": "COPILOT_HOME が相対パスです。copilot は自身の作業ディレクトリを基準に解決するため、kae が copilot の読むファイルに書けるのは、両方が同じディレクトリから動いている間だけです（絶対パスを設定してください）。",
	"copilot's configuration sets storeTokenPlaintext, so copilot may keep its token in a plain-text config file; kae repoints only /lastLoggedInUser, so that token is not switched":          "copilot の設定で storeTokenPlaintext が有効なため、copilot はトークンを平文の設定ファイルに保存している可能性があります。kae が切り替えるのは /lastLoggedInUser だけなので、そのトークンは切り替わりません。",
	"config.json holds plain-text token keys (authTokens or copilotTokens); kae repoints only /lastLoggedInUser, so a plain-text token is not switched":                                        "config.json に平文のトークンキー（authTokens または copilotTokens）があります。kae が切り替えるのは /lastLoggedInUser だけなので、平文のトークンは切り替わりません。",
	"active account recorded in config.json":                              "config.json に有効なアカウントが記録されています。",
	"no active account in config.json; log in with `copilot login` first": "config.json に有効なアカウントがありません。先に copilot login でログインしてください。",

	// cursor.go.
	"access token found in the keychain":                                      "キーチェーンにアクセストークンがあります。",
	"no access token in the keychain; log in with `cursor-agent login` first": "キーチェーンにアクセストークンがありません。先に cursor-agent login でログインしてください。",

	// opencode.go.
	"the Claude configuration of claude/%s lacks notice acknowledgements the real home holds (%s); the next kae run claude %s adds them":                                                           "claude/%s の Claude の設定には、実ホームにある案内への同意（%s）がありません。次の kae run claude %s で追加します。",
	"the real Claude configuration holds true members that kae does not carry into claude/%s (%s); one that records an answered notice may let that notice appear there":                           "実ホームの Claude の設定には、kae が claude/%s に引き継がない true の項目（%s）があります。答えた案内を記録する項目なら、その案内が出ることがあります。",
	"the real Claude configuration holds true members that kae does not carry into the accounts' Claude configurations (%s); one that records an answered notice may let that notice appear there": "実ホームの Claude の設定には、kae がどのアカウントの Claude の設定にも引き継がない true の項目（%s）があります。答えた案内を記録する項目なら、その案内が出ることがあります。",
}
