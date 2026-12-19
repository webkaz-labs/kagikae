# kagikae Desktop: previews and the Apple helper

Fictional activity preview and the optional Apple helper build. Part of [kagikae Desktop](README.md).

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

The [signed bundle build](PILOTS.md#current-caller-records-trial) enables the manual AI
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
実ログを使う場合は、[Claude親セッションの試行](PILOTS.md#selected-claude-parent-pilot)を使います。
「Claude の保存作業記録」では、架空の Claude JSONL から操作を表示します。ツールの応答が
記録されたことと、終了コードが確認できたことを区別します。作業名には同じ Apple ヘルパーを使えます。
「サブエージェント」を開くと、架空の記録から照合できた兄弟や入れ子の作業が表示されます。
子ごとの操作と、親からたどった名前を確認できます。
すべての子孫に共通する記録範囲の注記は、見出しに一度だけ表示します。
個別の結果や警告は各カードで確認できます。

Apple SDK 26 以降で[署名付きアプリをビルド](PILOTS.md#current-caller-records-trial)すると、同梱の Apple ヘルパーで手動の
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

The [signed bundle build](PILOTS.md#current-caller-records-trial) includes and verifies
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

Apple SDK 26 以降では[署名付きアプリのビルド手順](PILOTS.md#current-caller-records-trial)で同梱ヘルパーを検証します。
アプリ内の実行ファイルを `--activity-demo` で起動してください。開発用に別途ビルドする
場合は、導入済みの Apple SDK 26 以降と Swift コンパイラで上記のスクリプトを使います。
生成には macOS 26 以降で Apple Intelligence と端末内モデルが利用可能である必要があります。
利用できなくてもタイムラインは参照できます。クラウドへの自動切替は行いません。
ヘルパー自体のメモリ使用量には、共有されるシステムのモデルサービスは含まれません。
