# kagikae Desktop: Codex and Claude record pilots

Current-caller records trial, supplied Claude session list and selected Claude parent pilot. Part of [kagikae Desktop](README.md).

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
[macOS menu-bar quick start](README.md#macos-menu-bar-quick-start). This development build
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
普段使う常駐版の導入・更新は [メニューバーで使う手順](README.md#macos-menu-bar-quick-start) に従います。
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
