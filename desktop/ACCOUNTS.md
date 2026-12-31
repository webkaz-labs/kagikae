# kagikae Desktop: accounts, sessions and CLI connection

Existing Codex sessions, CLI connection and collection, global account switching and the ChatGPT apps. Part of [kagikae Desktop](README.md).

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
While renewal is on, Settings says in one short line when each job acts;
hover over it for the full sentence of what the job does. If an
update moved or removed the kae, Codex or Claude executable a job was enabled
with, Settings shows that job as on but stopped, with the reason and the
commands that resume it: `kae relogin --automatic enable` for Codex (or
**Start background watcher**), and `kae relogin --automatic disable claude`
followed by `kae relogin --automatic enable claude` for Claude (or **Turn off
automatic renewal**, then enable). Below each status, Settings lists the job's
last check of every account as a table: its name, check time and result, and
for Claude the login deadline.
When a job stopped, waits for approval in Chrome, or found an account that
needs re-login, the menu bar icon's tooltip and its menu add one line each,
with the command that fixes it (for a Claude account, `kae relogin claude
<account>`). They also add a line when the checks or renewals of a Claude account
keep failing. That line names `kae doctor claude`, which gives the cause and the
command for it. There is no macOS notification.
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
overview. The app starts the watch again after a growing delay, up to once every
10 minutes. After a usage, configuration or unsupported-platform exit it waits
for you instead. The account list says why collection stopped and offers
**Restart now**.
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
using that store, then select **Apply saved approval**. If kae has not verified the running
Codex version for this, the guide says so and shows the version; within 30 minutes of
the approval, close those clients and select **Apply saved approval**. Applying uses the saved
approval without opening Chrome. While that account has an approval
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
Conversations open from `kae run` do not stop it and stay on their previous login.
If the same store was renewed in place, wait about a minute and retry.
A pinned conversation may still use a different store. If signed out, close it,
enter the original directory in a fresh mise-enabled terminal, verify the active
pin, original account and `CLAUDE_CONFIG_DIR`, then choose the conversation with `claude --resume`.
If the review says the store is in use and offers no **Continue in Chrome**, close the
Claude sessions using it and review it again.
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
panel starts with `kae relogin codex` and **Copy command**, unless a shared-config
approval is pending or saved. Stop the Codex sessions that use the login, run
the command in a terminal outside bound directories and sign in as the same
account; the new login takes effect at once. The panel can also save an approval
in Chrome, but this version cannot apply it to the ordinary login. When the CLI review allows it, **Save approval in Chrome**
opens the reviewed profile and saves the approval for 30 minutes. If a matching
approval is already saved, for example after the app restarted, the panel shows
it with its original deadline without opening Chrome. The panel
then says that this version cannot apply it yet; the current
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
can reconnect to the same conversation. During the wait, **Switch now without
restarting** and **Stop switch** end it. A switch stopped at the turn check
explains why and offers **Review switch again** and **Switch without restarting**. Without
the restart, the managed daemon and ChatGPT keep running, and their open sessions
keep the previous account until they restart. An open ChatGPT app prompts for confirmation before
it quits and reopens. Open Switch options from the account details to choose
a different environment or restart policy. A review applies only a matching
successful plan. Back before Apply restores the list position and source control.
You can switch while the list refreshes or after a refresh failed, as long as an
earlier list is shown; the CLI checks the target again. Until the list is current,
the switch icon opens the review instead of switching at once. When switching is
stopped, the reason is shown below the list, or in the selected account's switch
panel in Management. During execution, Back returns to the list. The overview keeps the original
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
tool's global isolation setting; on macOS, Claude instead uses the account's managed login. Isolated configures an account-specific home.
Outside a bound directory, start a new client from the next prompt in a
mise-enabled terminal. Directory bindings stay in place, and running Codex sessions
can keep their original account. On macOS, open Claude conversations move to the new account
at their next turn after a shared switch; those in bound directories, in an isolated
environment or started with `kae run` do not change.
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
reports that the switch stopped. Leave the current terminal open and choose
**Review switch again** in the result after its work finishes, or switch without the
restart from the result. The check covers sessions on the global daemon. Terminal-local
managed servers and direct `codex --no-daemon` sessions are outside its scope.
Claude shows that CLI-managed restart does not apply and always uses
`--no-restart`; a prior Codex choice does not carry into its operation.
A Claude account without a managed login (`managed_login_required`), or whose
managed login is another account's (`ownership_mismatch`) or names no account
kae can read (`ownership_unverified`), stops the switch before it writes. The
switch screen says which, and names
`kae relogin claude <account>` with the target account's name. **Copy command**
copies it, and **Open re-login steps** opens that account's re-login in the app.
If instead kae has no saved identity for the account, a re-login does not help. The
screen says so and gives the command from the CLI that logs in as that account and
saves it again. For the account in use, it can ask you to switch to another one
first. If the account has no managed login either, review the switch again after
that: the screen then offers the re-login. An older CLI gives no command; update kae, then review the switch again.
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
1 MiB, with stderr retained only as notice presence.

When a shared switch fails, the result says what it left: the current login was not
changed, or it was put back from the backup. When the CLI does not say, as with an older
CLI, a timeout or an unreadable report, the app says that it could not confirm this;
check with `kae status` before deciding the next action. There is no automatic retry. If
another kae operation held a lock, an open conversation stopped the switch, or kae could
not read the account's saved identity, the result
offers **Review switch again**. It reads a new plan and opens the review in Overview;
nothing is applied until you confirm there. For a lock this needs a CLI that says what
the switch left.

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
KAE_LANG=ja /tmp/kagikae-quota-desktop --render /tmp/quota-settings.png --render-view settings --width 820 --height 650
```

`--render-view settings` draws the Settings page of the synthetic demo, so it
has no automatic renewal group and its version line says kae is not
connected.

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
