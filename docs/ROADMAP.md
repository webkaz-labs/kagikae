# Roadmap

Long-term work, ordered by user impact. [RELEASE.md](RELEASE.md) owns the release
procedure; § Current work order carries the near-term order.

An entry goes once it is *only* a record of what happened: what shipped is
recorded in the release tags and in git log, not here. **Being labelled
shipped, or struck through, is not that criterion and licenses no deletion** —
several entries below carry one label or the other and stay. An entry stops being
*only* a record as soon as removing it would cost the next reader something: work
still owed, a withdrawn prescription re-issued, a settled result re-measured, a
trap that is in neither the code nor git log re-discovered.

**Anything outside this file that defers a question here, or names an entry, is
repointed in the commit that removes the entry — repoint first, then it may go.**
`git grep -in roadmap -- ':!docs/ROADMAP.md'` is the superset to start from: it
held every reference the trims here had to repoint. For some the citation sits alone
on a wrapped continuation line, so the hit shows no content — read the neighbour.
No grep decides whether what a hit names still exists, so the work is
reading the hits, and filtering them by a list of phrases is how each miss
survived. In the trim that measured this, release notes held the largest group by a
wide margin — that group has since gone with the release entries themselves, so
re-run the grep rather than expecting it — and the rest were a design-rationale
document, an acceptance log, a user-facing error message and code comments. A net,
not a proof — a reference that defers a question here without naming the file is
stage 3 of the docs scan, filed below.

## Current work order

1. Complete the [quota refresh acceptance](PRODUCT.md#target-behavior-for-account-quota-refresh)
   in `kae ls` and the menu-bar Overview. The CLI projects the retained windows
   through listing and watch. Compare both windows on the same live account
   with and without a shared lease, and verify the fallback after a failed
   acquisition. Exercise reopen, manual refresh and the scheduled tick with
   active and inactive registrations. Cover the existing SDK shutdown path
   with a renewal in progress and a cancelled caller.
2. Complete [ordinary launch renewal and switching](#authentication-maintenance).
   Verify a full sign-in renewal with the actual store an ordinary client uses,
   the mapped Chrome handoff and the client’s next request. For Codex, verify
   the authorized official daemon route and direct resume separately. Keep
   store writes, selection and session adoption distinct in the shared operation
   reports. Verify [session adoption](CLI.md#session-adoption-after-a-switch) on
   the real machine: Claude's first-party windows per conversation with the
   Keychain delay held as pending, and the Codex shared daemon's bracketed
   turns after a restart. Codex `--no-daemon` clients remain unverified. Confirm that launch routes sharing a verified store show one
   sign-in deadline and that independent deadlines are available in details.
   Once the live checks establish the preconditions of
   [per-account credential store convergence](#per-account-credential-store-convergence),
   implement that convergence next as core work.
   For scheduled Claude renewal of the ordinary Keychain item, a verified
   exact-route writer or an upstream change is still needed. The item's
   modification time has one-second resolution, so a revision check cannot
   rule out another writer in the same second. Restoring a generic backup can
   overwrite a concurrent rotation. A plaintext fallback file found after the
   login cannot be attributed to the login's child. The stock login route
   prototype that bounds these cases (it refuses to capture and stops the
   route) is on branch `feat/opus-stock-claude-scheduled-renewal`
   (`d8d6e92f`).
   Claude's conversation binding under the
   [2026-12-14 approval](#approval--claude-conversation-account-binding-2026-12-14)
   is implemented in the CLI and Native.
   `kae approve claude` writes the approvals and
   `kae use claude <account>` offers those it lacks inside one organization on a
   terminal; a shared-config run inherits the real home's approvals at launch. A shared
   `kae use` stops before it switches when an open conversation may stop at the
   choice, and the Native global switch shows the count and continues only on an
   explicit Apply ([CLI.md](CLI.md#kae-use-semantics)). `kae quota pick`,
   `kae quota watch`, `kae ls` and `kae use --dry-run` show the count; Tab
   completion shows none. A resume under
   another account is previewed, and the short form stops before it launches with
   exit `10`, or resumes with `--force`
   ([CLI.md](CLI.md) § Resume a conversation under another account). `kae sessions`
   and Desktop read such a waiting conversation as `pending` with the reason
   `account_choice` ([CLI.md](CLI.md#session-adoption-after-a-switch)). What
   remains is the real-machine check:
   the stop of a resume before it launches, with and without `--force` and with the
   question on a terminal; the `account_choice` reason on a live conversation after a
   switch; and why one conversation without an approval continued after a switch across
   organizations. Also confirm whether the opposite direction needs its own approval,
   whether a same-account relogin stops, where a shared-config conversation
   keeps an approval, what decides whether a pair offers a persistent
   approval, and whether an approval kae writes for a pair across
   organizations lets an open conversation continue after a global switch (a
   pair in one organization did).
3. Keep [attributed quota history](PRODUCT.md#target-behavior-for-account-quota-refresh)
   through a verified re-login. Compare the chart and forecast before and
   after renewal. Cover a different account or organization under the same
   label, a changed quota scope and a reset boundary. Check the
   remaining [launch candidate cases](PRODUCT.md#quota-candidates-for-the-next-launch).
   The CLI and Native use shared candidate evidence, and the
   [even-use detail guide](../desktop/DESIGN.md#even-use-guide-in-quota-details)
   uses the recorded period. Verify a fresh weekly-only Codex reading
   alongside a reading that reports both windows.
   Verify the [previous quota period comparison](PRODUCT.md#previous-quota-period-comparison)
   with a live account once a complete previous weekly period is available.
   Compare the account-scoped CLI report with the Desktop chart and check how
   often the previous usage pattern resembles the new period.
4. Continue the [Desktop delivery order](#desktop-delivery-order), [native
   management sequence](#native-management-sequence) and [session source
   integration checks](#session-source-integration-checks) independently.
   Confirm Desktop discovery and install alongside the existing CLI.
   Assess MyGo beta visually and by keyboard on the production panel.

Daily recovery guidance is documented in [CLI.md](CLI.md) § Recovery guidance.
Global mise tasks are excluded from priority work; direct `kae` commands and
completion serve the agreed usage.

The offline recovery assessment is recorded in [ACCEPTANCE.md](ACCEPTANCE.md)
§ Offline recovery and validation assessment, which also records why kae has no
raw rescue for a credential it cannot read and the condition that reopens it.
Existing relogin and original-store restore are described in [CLI.md](CLI.md)
§ kae preservation Semantics. Do not widen those mutation paths without affected
acceptance.

The uninstall/Packslip release is recorded in [RELEASE.md](RELEASE.md), with
lifecycle evidence and limitations in [ACCEPTANCE.md](ACCEPTANCE.md)
§ Uninstall and Packslip assessment. The operator-requested tree mode is implemented
for claude, with its R3 real-machine check recorded through § Place navigation and the
tree mode; its codex slice stays gated on R1 and R2 there.

Localized human output (Japanese), requested by the operator on 2026-09-30, is
implemented and accepted. [CLI.md](CLI.md) § Localization is the contract and
[VALIDATION.md](VALIDATION.md) § Output language in tests how it is tested; the
catalog test fails on every finding outside its two permanent allowlists. A change
that adds or rewords a message updates its Japanese string, the smoke assertions and
the documents that quote it in the same commit.

**codex resident processes**, requested by the operator on 2026-10-06, are
implemented and accepted. codex's managed daemon, the ChatGPT desktop app and
long-running codex sessions may keep using the previous account after a switch
([ADAPTERS.md](ADAPTERS.md) § Resident processes). The contract is
[CLI.md](CLI.md) § kae use Semantics (**Resident processes (codex)**),
[SECURITY.md](SECURITY.md) § Resident processes and
[ARCHITECTURE.md](ARCHITECTURE.md) § Switch Transaction, and the operator's
decisions it specifies are not reopened. The acceptance is recorded in
[ACCEPTANCE.md](ACCEPTANCE.md) from § codex resident processes — local acceptance
(2026-10-06) on, and it ran against codex 0.160.1. What
invalidated the left account's token in [ACCEPTANCE.md](ACCEPTANCE.md) § Second
part: switch round trips is not established. The login a refresh in flight across a
switch leaves is handled under [ADAPTERS.md](ADAPTERS.md) § Resident processes, and an
outside login as another account under [ADAPTERS.md](ADAPTERS.md) § Recapture attribution;
what stays open around them is **A codex process left on the previous account, when
both accounts share one workspace** in § Hardening backlog — daily-use robustness.

- **Switch open Codex sessions on the shared daemon.** The target is
  `kae use codex side` in global shared mode, including when the selected
  account uses a different workspace. The [isolated managed-daemon trial](ACCEPTANCE.md#shared-codex-daemon-account-switch-with-open-terminals)
  establishes that stock clients can reconnect to the same threads after
  a graceful drain and continue under the new account. Manual shared switches wait
  for observed active turns and recheck the daemon just before taking a backup
  ([CLI.md](CLI.md) § kae use Semantics). A new turn can start after the last
  read. For a coordinated handoff, establish lifecycle coordination that leaves the outgoing
  credential in place through drain, prevents a competing start under it,
  and does not force an active turn to stop. The same fixture section records
  that an explicit start and a separate implicit terminal start each waited
  while the stock daemon's operation lock was held. Each trial's first turn
  used the replacement credential.
  The combined drain and startup trial resumed both original terminals under
  a new fictional user and workspace while a competing official start waited.
  Cover embedded fallback and standalone credential writers before adopting
  the sequence for ordinary launches.
  Recovery remains to be measured on client disconnect, updater activity and
  a failed switch transaction. Codex 0.172.0 daemon recovery selects persisted root
  threads. Verify separately whether loaded children and runtime settings
  survive handoff. Its account-session API selects a workspace inside the
  current login. A cross-account handoff needs an owner-controlled drain
  with a restart barrier and recovery that can distinguish a committed switch,
  a rolled-back switch, and an indeterminate store. The current operating limits remain in
  [SECURITY.md](SECURITY.md#resident-processes).

§ Agent orchestration and remote authentication — deferred exploration tracks the remaining launch acceptance and remote design work.
The upstream detector remains conditional on reviewed artifact pairs under
§ Upstream-drift automation — what is left.

The offline-recovery candidates have their accepted/deferred verdicts in the
assessment linked above; they are not a fresh implementation queue. Evaluate
reproducible upgrade inputs and the existing-check workflow before adding another
detector. Continue to maintain the current release if no bounded improvement
qualifies; this ordering does not relax the research gates below.

Moving kae onto the shared subprocess library runs alongside these priorities
under § Shared subprocess library (extern).

After the current priorities, the remaining lanes follow in this order.
Each entry retains its own prerequisites.

1. **Research only** — do not schedule implementation for **A moved bound directory does
   not count as a reader, and its absence does not make the reader set incomplete**,
   **Attribution reads a label kae may have written itself**, **Every credential copy kae keeps
   can be killed by another copy refreshing, and four kae commands do the killing**, **A
   payload kae can neither read nor date is still overwritten by a bind, and that is a
   decision rather than an oversight**, or **`PinID` does not resolve symlinks, and
   changing that needs a migration** until the mechanism or measurement named by each
   entry exists.
2. **Drift automation** — investigate **Behaviour-site hashes** in
   § Upstream-drift automation — what is left, and widen CI
   only through the per-step decisions in **CI runs a subset of the gate; `docs-check` was
   the one step whose price fell**.
3. **Demand and platform work** — take § Command-system expansion, § Platform coverage,
   **TUI**, **Remote share-list definitions (ship)**, and § Tier-2 tools —
   described, not queued only when their own demand or evidence gate opens. Tier 2 is not a parity backlog.

## Authentication maintenance

Maintain Claude and Codex subscription logins through each tool's official
login and renewal. Reuse the existing account stores, Codex's account-scoped
App Server and the local quota watch. Keep observation separate from operations
that renew or replace a login. A failed login or quota read must never switch to
API billing.
The [target account workflow](PRODUCT.md#target-account-workflow) defines the
behavior and acceptance for ordinary and managed launch, quota, re-login and
switching.

**承認（2026-12-16）:** Codex のログインの更新を kae が途中で打ち切らないようにする（待機中の更新、共有 App Server の停止、利用枠の読み取り）。あわせて、更新を始める時期を Codex 自身より前（期限の 30 分前と、トークンの寿命の一定割合の、短い方）に早める。

- **The guarded Luna trial cannot save a renewal.** Its sandbox makes the login read-only ([why](SECURITY.md#concurrency)). Before launching, decline when the login's access token expires within the renewal window ([CLI.md](CLI.md#login-maintenance-watch)); this needs the Desktop module to read the token's expiry from the pinned login, which no check there does yet.

### Batch approval of near-expiry Claude logins

**人の要件（2026-12-15）:** 約 30 日のサインインの上限までは認証が切れないこと。承認は 7 日前から知らせ続け、1 操作で済むこと。

The automatic Claude job and the statusline already keep a due login in view
([CLI.md](CLI.md#automatic-login-maintenance)), one account at a time. Still
owed: when one account enters the seven-day window, also ask for the accounts
whose login ends within a further window (for example 14 days) in the same
approval session, so the deadlines line up and approvals come about once a
month. Before building it, confirm on a throwaway setup whether a same-account
re-login stops an open conversation of that account and whether another
account's re-login affects it (the open question in § Current work order, item
2). If it stops, an earlier re-login adds stops instead of removing work, and
the batch is not built.

### Account workflow delivery order

Before choosing or changing a quota, renewal, or session-adoption route,
check the official client interface and the version being tested. Verify in
an isolated trial which account and store the request uses, what it can write,
and whether an already-open client adopts the result. Reuse the existing
provider adapter and the verified official route where they cover the operation.

- **Claude.** Check [Agent SDK `accountInfo()`](https://code.claude.com/docs/en/agent-sdk/typescript#query-object)
  and [structured usage](https://code.claude.com/docs/en/agent-sdk/typescript#sdkusagereport)
  against the actual request's identity. Account metadata alone cannot bind a
  reading to the selected credential. For renewal, check the official
  [`claude auth` flow and sign-in deadline](https://code.claude.com/docs/en/authentication#check-when-a-stored-login-ends)
  on the ordinary macOS Keychain item. Measure the subscription sign-in deadline
  separately from access-token expiry, and verify adoption in an open client.
- **Codex.** Check the [official App Server account methods](https://learn.chatgpt.com/docs/app-server#api-overview)
  on the stock server the client actually uses. Verify `account/read` with
  refresh for a Codex-managed ChatGPT login, and check the official login flow
  when approval is needed. Confirm account, grant, persisted renewal, and
  subsequent request identity. Qualify the official default daemon separately
  from the account-scoped server used by `kae run`. In Codex 0.173.0 and
  [0.174.0](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/app-server/src/request_processors/account_processor/workspace_routing.rs#L251-L295),
  `account/read` can return account details after an unsuccessful refresh.
  Check persisted renewal and the original client's next request. Include
  cold workspace discovery in testing because it can trigger the server's
  [401 recovery](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/app-server/src/request_processors/account_processor/workspace_routing.rs#L418-L454)
  even when the caller did not request a refresh.
  Decide whether [idle shared-config refresh](CLI.md#codex-shared-config-relogin)
  may accept a saved capture or ordinary `auth.json` without `login_owner_id`.
  The ordinary file usually lacks it, so the route did not pass for the account tried.

1. **Preserve the direct-launch journey.** Exercise registration of an existing
   login, ordinary `claude` and `codex` without shell integration, `kae ls` and
   Overview, and global switching on a stock client. Check open sessions using
   the shared store or daemon and the direct `--no-daemon` resume route. Keep the
   existing switch transaction and backup. Use the same CLI results in Overview
   to describe the recorded default, a pending transition, and verified adoption.
   Unify re-login, switch and connection observations for the
   [target progress report](PRODUCT.md#account-switching-and-running-sessions).
   Verify turn wait, browser handoff, store readback and confirmed or unknown
   session adoption on both surfaces.
2. **Consolidate CLI decisions.** Share account attribution and source selection
   across listings and the existing quota watch. Use the verified CLI snapshot in
   Native and retire its source-specific watch branches as equivalent cases pass.
   For quota display, project each period once per registration in the CLI.
   Carry the original source, observation and reset times into the overview,
   detail and menu bar. Keep replays available as previous readings while
   the period is open and keep display-only evidence out of picks and
   forecasts. Compare partial Claude readings from the same input records
   through `kae ls`, `kae quota list`, watch refresh, overview, detail and menu
   bar. Cover a disputed five-hour callback with a
   matched provider receipt and an independently usable seven-day callback,
   then repeat after cache expiry, a new reset, and an account recapture.
   Verify restart with the matching CLI and Native builds, including a callback
   retained on screen for the same account registration.
   Extend the existing re-login target resolution across preview, apply and
   maintenance preflight. Exercise a single resolvable store, distinct valid
   stores, identity mismatch and a target that changes before apply. Quota
   projection and re-login target work can run in parallel. Use the
   [watch launch candidates](CLI.md#watch-launch-candidates) in Native details
   and compare reasons and next-check times with `quota pick --explain`.
   Verify that weekly-only Codex advice uses the windows in the current
   attributed observation and that an exhausted reported window still blocks
   eligibility.
3. **Make the official browser route consistent.** Reuse the account's profile
   selection for ordinary Codex re-login alongside the existing ordinary Claude
   route. Prove the CLI and Overview journey before extending unattended
   maintenance to verified ordinary stores. Gate that extension separately for
   each provider on ownership, safe coordination with existing writers, and
   readback using the store the normal client actually uses. Check that both
   surfaces use the same consent, job, and handoff. Exercise first-browser-use
   profile selection and continuation in the mapped profile after restart.
   In stock Codex 0.173.0,
   [`codex login` attempts to revoke the prior login before browser approval](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/cli/src/login.rs#L119-L162).
   Stage approval separately and verify cancellation, the default store's
   coordination with other writers, and adoption by a plain Codex launch before
   using it for the ordinary re-login action.
4. **Converge eligible stores and remove redundant routes.** Share the
   verified Claude store by reference among the launch modes that can honor its
   lease. For Codex, use the existing private home and App Server where the launch
   needs them and avoid activating copied refresh grants. Remove legacy store
   preparation or snapshot seeding from migrated routes once renew, launch and
   recovery tests pass. Keep recovery and separately verified ordinary stores
   usable during migration.

Provider trials can run alongside the CLI consolidation when they use separate
stores. Start the ordinary-store renewal and sharing trials alongside the
direct-launch journey. Verify the stock clients' actual credential routes,
refresh ownership, and how another launch can share the login without copying
it. For Claude, include the actual Keychain routing. For Codex, an isolated
worker trial confirmed adoption on two original terminals through the
official shared daemon. Keep the ambient daemon out of scheduled renewal
until the caller can verify its startup store and grant before the connection
triggers provider work. See the [daemon connection evidence](ACCEPTANCE.md#codex-official-live-quota-read-2026-11-23).
In Codex 0.175.0, the daemon's version probe
[sends `initialize`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server-daemon/src/client.rs#L23-L53).
Initialization can [schedule workspace discovery](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/message_processor.rs#L857-L872),
so establish the startup store and grant before using that probe during
scheduled maintenance.
For a default daemon started by an authorized switch, test reusing the
connection initialized during that operation. Reuse the managed adapter's
cached login ID, user and workspace check on that connection before renewal.
Stock Codex 0.175.0 answers
[`accountSession/list` with metadata refresh disabled](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/request_processors/account_processor/workspace_switching.rs#L11-L91)
from cached authentication. Verify that path near expiry in the ordinary
store, then read back the stored replacement. If the connection drops, use
the existing re-login guidance until a later authorized operation establishes
a new connection. Test competing login changes between verification and
refresh and coordinate embedded clients that use the same store.
The idle ordinary store and the application of a prepared ordinary browser
approval need separate verification.
The [stock browser RPC trials](ACCEPTANCE.md#codex-official-live-quota-read-2026-11-23)
show that direct approval between turns can keep the thread and server. A
separate client can start a turn while browser approval is pending. The
callback can fail that turn even when login succeeds. A resident browser
login path needs to coordinate turn admission and authentication activation
across connected clients.

Use the ordinary-renewal and global-switch cases in the
[complete acceptance matrix](PRODUCT.md#acceptance-for-the-complete-workflow)
to scope when managed startup adds useful lifecycle coordination. Keep the
existing routes through that evaluation.

### Per-account credential store convergence

Converge supported launches, including direct launches of the client without
kae, on the account's verified provider-managed store where the client can use
it safely. Independently issued logins retain their own stores and
renewal paths. Group their display evidence by account when ownership is
verified. Keep project settings and conversation storage in their existing
scopes. Retain saved captures for recovery.

**承認（2026-12-11）:** 収束の前提（本番の Keychain 項目を確認なしで読めること、更新しても user と組織が変わらないこと、使うたびの結び付き、Pin と `use -i` の lease）を実機で確かめたら、すぐに収束を実装し、中核の作業として扱う。到達形は全起動が管理ログインを参照で使う形で、single-use の rotation で logout になるため保存済みのログインを写す形は採らない。

**承認（2026-12-11）:** 管理ログインの持ち主確認は `/usr/bin/security` 経由の読み取りを認め、人が起動するときと watch・定期の確認の両方で使ってよい。読み取りには時間の上限を設け、ダイアログ・timeout・失敗は unverified として判定を進めない。この読み取りについて、[SECURITY.md](SECURITY.md) § Unattended Keychain reads と [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Exact Keychain address for an unattended read が定める in-process の silent reader だけを使う境界を変える。

**承認（2026-12-11）:** kae を経ない素の `claude` も収束の対象にする。別アカウントへの `/login` による差し替わりは防がず、次の kae の起動が上の持ち主確認で検知して知らせる。

**承認（2026-12-13）:** `/usr/bin/security` の時間上限つき読み取りを、持ち主の確認に加えて、管理ログインの更新で Claude Code が使う Keychain の領域の確認にも使ってよい。条件は 2026-12-11 の承認と同じ（ダイアログ・timeout・失敗は unverified として判定を進めない）。

**承認（2026-12-13）:** 管理ログインの更新判定で行う、選んだ管理ログインの項目の読み取り（持ち主の確認、置き換えの確認、認証が空になったかの判定、更新されなかったかの判定）は、すべて `/usr/bin/security` の時間上限つき読み取りを使ってよい。条件は 2026-12-11 の承認と同じ。

**承認（2026-12-13）:** 既存の per-account store を export するピンの移行は、`use -i`・`run -i` は次の準備で自動、Pin は `kae pin` の再実行で移り、加えて dry-run つきの一括移行コマンドを用意する。旧 store は復旧用に残し、`unpin --purge` だけが消す。

**承認（2026-12-13）:** 移植する `kae run -i --managed-login` は opt-in として docs に書き、Pin・`use -i`・`run -i` が既定で管理ログインを参照する段（S3）で取り除く。

**承認（2026-12-15）:** S3 では、設定が管理ログインを指している間の `credential_owner_mismatch` の警告（`kae use -i`・`kae run -i`・固定したディレクトリが保存済みのログインから store を作るため別のアカウントで動くおそれがある、という文面）も不要になるので、あわせて取り除く。それまでこの警告は修復の手順を案内しない。

**承認（2026-12-14）:** `kae use` と `kae run -s` の到達形は、本番の Keychain での前提確認（[ACCEPTANCE.md](ACCEPTANCE.md#managed-login-named-in-claudes-user-settings)）を行わず、Claude の設定の env で管理ログインへ向ける参照の形に決める。実装には、どのログインが要求を受けて更新されたかを後から確かめられる記録を含め、使って問題が出たら再検討する。

The live procedures for these premises are in
[ACCEPTANCE.md](ACCEPTANCE.md#per-account-credential-store-convergence--live-premises).
Two consequences follow from the approved target. An account with no managed
login stops at launch and names `kae relogin claude <account> --scope shared-config`;
kae does not fall back to a saved login. After convergence every route of one
account reads one login, so that login's sign-in deadline ends all of them at
the same time. An existing binding that still exports the legacy
per-account store moves to the managed login on its next preparation for
`use -i` and `run -i`, and when `kae pin` runs again for a Pin; a bulk
migration command with `--dry-run` covers the rest. The legacy store remains
for recovery, and only `unpin --purge` removes it.

The acceptance includes the case that a Claude account's saved login has
expired while its selected managed login remains valid, as observed on
2026-12-11: a saved login that expired on 2026-12-09 beside a managed login
valid until 2027-01-04. `kae use` and `kae run -s` use the managed login, so
the expired saved login no longer stops them; `kae use -i`, `kae run -i` and
bound directories depend on the account's credential store until they converge.
Launch candidates follow the managed login, and the saved deadline remains in
details. After convergence, every supported launch uses the managed login.

Claude routes share a credential by reference within two groups. Pinned
directories and isolated routes point `CLAUDE_SECURESTORAGE_CONFIG_DIR` at the
account's credential store, so one refresh rotates the copy they all read; the
[file-store fixture](ACCEPTANCE.md#claude-same-store-relogin-with-ordinary-launches)
verified adoption across separate configuration directories. After
enrollment, `kae run --shared-config` uses the selected native generation as its
configuration directory, and the managed renewal action replaces only that
generation's item. The two groups remain separate stores with independent renewal.
Within the pinned group, a stock `/login` or `/logout` in one directory replaces the
credential the others read while each keeps its own cached profile, and
`claude auth status` reports that profile rather than the credential owner.
Routing separate-profile launches to the selected generation would extend this
to open shared-config processes. Kae reads the selected production Keychain
item without a dialog through `/usr/bin/security`, as the
[silent-read result](ACCEPTANCE.md#silent-read-of-the-selected-managed-login-item)
showed. One production renewal kept the grant's user and organization
([result](ACCEPTANCE.md#user-and-organization-across-a-managed-renewal),
observed once). Keep the default separate-profile launches off the selected
generation until live proof shows that every reuse binds the credential,
including open shared-config processes. The opt-in `kae run -i --managed-login`
is the exception: a `/login` inside its session replaces the credential other
sessions read, and kae detects that only with the warning after the session
exits. Pin activation and `use -i` also have no process
to hold the generation's lease. Verify that the deadline
observation from a normal launch is visible in the installed CLI and panel
for the selected generation.
The [split-store fixture](ACCEPTANCE.md#claude-same-store-relogin-with-ordinary-launches)
verified provider identity for a fresh launch with a separate settings directory
and credential store. Managed renewal checks the credential owner, the stored
user and organization, separately from the configuration identity that
`claude auth status` reads. The opt-in `kae run -i --managed-login` route
holds the selected generation's lease in an explicitly isolated run, keeps the
isolated settings and makes the same owner check of the item before launch and
after the session exits
([Claude shared-config launch](ADAPTERS.md#claude-shared-config-launch));
other launches do not read the item yet. Real Keychain selection and
overlapping renewal remain acceptance cases for this route.

`kae ls` does not mark a login date unverified after a store overtake: the reference
form below removes the overtake, and the mark would read the store's Keychain item at
every listing.

`kae use` (with `--auto`, bare `use` and the Desktop app's global switch) points
the real home's user settings at the target's managed login and copies no saved
login ([CLI.md](CLI.md) § kae use Semantics), through the writer, its `real-home`
record, the copies without the entry in kae-owned configuration directories, the
`--settings` override of shared-config launches and the readers that treat it as
kae's ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)). It records the selected
generation's item revision after the write. A claude `kae run -s` points its child
alone at the managed login through `--settings` and runs it in that login's
directory, reaches a `claude` that a child of another command starts through kae's
entry on the child's `PATH`, and changes no global login, `~/.claude.json` included.
Still open: a `claude` started without the entry and without the run's
`CLAUDE_CONFIG_DIR` is not detected while it runs. Still
open: `kae ls --full` and `kae doctor` do not yet show the last updated login. The live acceptance of the reference
([ACCEPTANCE.md](ACCEPTANCE.md#managed-login-named-in-claudes-user-settings)) is a
person's `kae use` after installation.

The shared mechanism for the default switch is in place:
[Managed login source](ADAPTERS.md#managed-login-source) resolves a binding's
credential source, records the bindings that opt in, re-renders them when the
selection changes and defines which generations stay referenced. No command
offers the opt-in yet, and kae removes no generation. The prerequisites the
2026-12-13 decisions below settled are in the owning docs; a renamed account
reaches its managed login under the old name through a recorded login place
until its next login of its own ([ADAPTERS.md](ADAPTERS.md#managed-login-source)).
Before Pin, `use -i` and `run -i` refer to the managed login by default, this
remains open: what `kae relogin` without an account does for the global
isolated binding on a managed login. It keeps the global form today, which the
decision below leaves undecided.

Before any generation is removed, resolve use of a previous generation that
holds no native lease: `claude` started directly in a bound directory and
`kae run -i` children under a global binding. Candidates are keeping the
previous generation in the record for a grace period, or counting a
generation as referenced for a time window after a selection change.

**承認（2026-12-13）:** fragment が世代を指す束縛ディレクトリでアカウント名なしの `kae relogin` は、そのディレクトリに結び付いたアカウントの管理ログインを、アカウントの native lease を取って更新する（`kae relogin claude <account> --scope shared-config` と同じ動き）。同じディレクトリの `kae preservation restore` は世代を上書きせず、断って指し直し方を案内する。global の束縛での扱いはこの承認に含めない。

**承認（2026-12-16）:** 束縛したディレクトリの中の名前付き `kae relogin claude <account>` は、`--scope` を求めずにそのアカウントの管理ログインを更新する（`--scope shared-config` と同じ動き）。ディレクトリ自身の store を更新するのは `--scope` で明示したときだけとする。

**承認（2026-12-16）:** 選択中のアカウントの管理ログインを再ログインで更新し、実 `~/.claude/settings.json` に参照がまだ無いときは、`kae use` と同じ書き方と安全条件（ロック、利用者が書いた値を上書きしない、uninstall で消せる、rollback）で参照を新しい管理ログインへ向ける。参照が既にあれば今の書き直しのままとし、選択中でないアカウントの再ログインは参照を書かない。

**承認（2026-12-13）:** `kae account rename` は、`claude_managed_bindings` の記録（global と束縛ディレクトリの両方）の `account` を新しい名前へ引き継ぎ、改名したアカウントは同じ管理ログインを参照し続ける。

**承認（2026-12-13）:** `claude_managed_bindings` の記録を持つ `state.json` は、報告の `schema_version` とは別に持つ状態の版を上げ、記録を知らない古い kae には読ませない（新しい kae が書いたと断って止まる）。拒否が効くのはこの版の確認を実装した kae からで、確認を持たない既存の古い kae は引き続き記録を落とす（[DATA-MODEL.md](DATA-MODEL.md) § State を参照）。

**承認（2026-12-13）:** 古い世代の扱いは、切り替えてから一定の時間窓のあいだ参照中とみなして残し、期間が過ぎてから消す。期間の長さは設計で決めて docs に書く。世代（Keychain の項目とディレクトリ）を削除する起動条件と対象は、削除を実装するスライスで docs に書いたうえで別途承認を取る。

Codex's managed launches and App Server already use the same account home.
Test whether the other managed entry points can use that engine while
preserving their settings, working directory and session semantics. Keep
unmanaged launches and legacy stores identifiable during migration.

Validate with two registered accounts and a new registration. Show that the
first request after rotation reaches the selected account from each supported
mode, and that concurrent launches and unavailable store references preserve
the account and settings of each session. Verify quota response attribution
independently of the launch configuration and use the collected account state
for auth and quota display. See [Claude shared-config launch](ADAPTERS.md#claude-shared-config-launch)
and [Quota collection](SECURITY.md#quota-collection).

One global switch from `kae use` or the menu bar should also reach open sessions
that follow the global selection. Follow the distinct Claude in-place and Codex
managed-handoff behavior in the
[switching target](PRODUCT.md#account-switching-and-running-sessions).
The [Claude shared-switch trials](ACCEPTANCE.md#global-shared-switch-in-a-running-claude-client)
verified next-request adoption in the file driver and delayed adoption in a
simulated Keychain. Verify the production Keychain and switching during an
in-flight request separately.
[Claude Code 2.1.339](https://code.claude.com/docs/en/changelog#2-1-339)
adds a terminal confirmation for continuing a conversation under a different
account or organization. The 2.1.339 loopback trial observed next-request and
resume adoption without a prompt while the saved conversation owner stayed the
same. Verify when Claude prompts on the first-party route. Preserve the pending
state until evidence from the next request confirms adoption.
Test ordinary `claude` and `codex` launches both with and without the managed
shell setup. Verify the subsequent request's account and preservation of the
same conversation. Exercise the existing
[resume route](CLI.md#resume-a-conversation-under-another-account) for clients
that need to reopen their conversation. Verify that a pinned session and an
explicitly named `kae run` keep their account selections.

### Start in parallel

- **Codex quota routing.** The explicit `kae quota codex` path reuses a
  verified, initialized App Server for the selected kae-managed shared-run
  store. It retains the user, workspace and official-origin checks around
  the request and refuses a second process for that managed store when
  the server cannot be verified. The existing
  [loopback result](ACCEPTANCE.md#codex-official-live-quota-read-2026-11-23)
  shows that a quota read can trigger renewal attempts. The
  [two-terminal trials](ACCEPTANCE.md#managed-codex-quota-with-two-terminal-local-clients)
  cover routing with a fixture and continuity of the original threads
  through a live quota read. Unrelated homes retain the
  one-shot path when no conflicting
  writer is known. Establish exclusivity for unmanaged stores before
  extending this protection to them. See [Quota collection](SECURITY.md#quota-collection).
- **Saved browser profile.** The [targeted preview](CLI.md#targeted-preview)
  reports the selected Chrome profile per registered account and checks its
  directory on macOS. For dedicated profiles and manual mappings, see
  [Set up a dedicated Chrome profile](CLI.md#set-up-a-dedicated-chrome-profile).
  [Dedicated profile verification](ACCEPTANCE.md#dedicated-chrome-profile-verification)
  covers official browser approval and identity matching for both tools.
  Codex's
  [browser login RPC](https://learn.chatgpt.com/docs/app-server#3-log-in-with-chatgpt-browser-flow)
  supplies the login URL and completion event. The
  [offline trial](ACCEPTANCE.md#saved-browser-profile-for-relogin--offline-trial-2026-11-27)
  covers fixture handoff and ownership refusal. The
  [installed-binary trials](ACCEPTANCE.md#installed-chrome-profile-selection-and-codex-browser-login-setup)
  verify Codex URL delivery and cancellation in a disposable profile, and
  interactive approval from an existing profile into a temporary store.
  [Codex browser login verification](CLI.md#codex-browser-login-verification)
  has verified a live user and workspace against the saved credential.
  The real-browser different-account check is part of the managed relogin
  trial below.
  For Claude, the [opener trial](ACCEPTANCE.md#claude-browser-opener-in-an-isolated-terminal)
  observed `BROWSER` on 2.1.330. The documented manual handoff remains
  available. The operator observed one approval click in a Claude flow
  using a profile signed into the intended account. The manual handoff
  verified a disposable credential store on Linux and macOS. The macOS
  automatic browser flow also saved to a private file using Claude's
  fallback. The test confirmed the temporary Keychain item was absent.
  The Claude verification command distinguishes captured email matches
  from user and workspace matches. Before adding an apply path, cover all
  users of the target credential with store locking. Direct Claude launches
  from a pin or an exported global isolation binding use the same credential
  without a kae launch lease. Claude `--shared-config` and `run -i` retain the
  account lease after launcher loss where process-exit watching is available.
  Bound relogin, preservation restore and purge take the exclusive lease for
  the account-keyed store. Before Apply, establish a
  store boundary that also excludes unmanaged clients and ensure the next
  launch cannot restore a superseded snapshot. Keep the existing [equal-expiry
  refusal on relaunch](ACCEPTANCE.md#claude-credential-selection-on-relaunch)
  when validating the independently provisioned credential store.
  The [isolated browser trial](ACCEPTANCE.md#claude-browser-opener-in-an-isolated-terminal)
  covers cancellation after the real browser opens and refusal after approval
  with a different account. Keep provider confirmation in the browser and
  preserve the system browser preference.
- **Live renewal acceptance.** Observe a natural Claude renewal with
  concurrent same-account clients. For Codex, check natural renewal and
  renewal during overlapping turns as separate cases. Verify subsequent turns
  on the original sessions without restarting a client. The prior
  [Claude](ACCEPTANCE.md#concurrent-claude-shared-config-launch) and
  [Codex](ACCEPTANCE.md#concurrent-codex-file-login-refresh) checks establish
  the starting baseline. Schedule observations independently of the shipping
  work and avoid competing exercises against the same live store. The
  [maintenance watch](CLI.md#login-maintenance-watch) uses the running Codex
  server or an exclusive idle-store connection for near-expiry renewal.
  The [idle-store trials](ACCEPTANCE.md#idle-managed-codex-login-renewal)
  verify explicit renewal and fresh-process readback against the live
  provider. The provider fixture covers the near-expiry trigger and the
  next noninteractive managed turn. Verify those two cases against the
  live provider when a managed login naturally approaches expiry.
- **Managed Claude sessions left open.** Measure background quota reads and
  sign-in renewal with an existing Claude process waiting for input. Deadline
  observation and status-line collection can continue while it holds a
  shared lease. Compare the stock SDK's short-lived quota process against
  a foreground client using the same Keychain item, including an access
  token expiring during both requests. The [loopback trials](ACCEPTANCE.md#concurrent-claude-shared-config-launch)
  confirm a common refresh lock. Killing the quota process during a
  refresh lost the fixture login. Separate the deadline for a displayed
  result from the SDK's lifetime, or verify a provider-supported read
  that cannot refresh the store. The fixture also lost the login after
  EOF and graceful signals during refresh. A quota response can arrive
  before the new login is saved. Verify a separate completion check,
  including a refresh that starts near shutdown, caller exit and a stalled
  response. Keep duplicate reads for the same store from accumulating.
  Regular collection and live quota under a shared lease are already allowed
  ([approval](#approval--live-claude-quota-under-a-shared-lease-2026-12-14));
  these checks harden them and do not gate them. For browser renewal,
  evaluate preparing a new login independently of the active store. Before allowing it to update an
  existing session, verify the delayed-writer cases and the next request
  on the original session. Selection of a new managed directory alone
  establishes the login for future launches.
- **Claude sign-in maintenance with ordinary launches.** Follow
  [ADAPTERS.md](ADAPTERS.md#claude-login-maintenance-and-ordinary-launches).
  The [same-store trial](ACCEPTANCE.md#claude-same-store-relogin-with-ordinary-launches)
  shows stock clients can use a replacement credential from an external
  official login without changing their launch route. Verify the existing
  store and its ownership before an unattended attempt. Test real macOS
  login Keychain routing, settings that redirect secure storage, and a
  request already in flight. The
  [Claude Code 2.1.337 release](https://github.com/anthropics/claude-code/releases/tag/v2.1.337)
  reports a fix for one case where `claude auth login` lost the new sign-in
  after slow token renewal. Compare
  the earlier verified release with the deployment candidate. Hold a
  refresh response from an already-open client until official browser
  sign-in has saved its result. Verify that the later deadline and the
  new login survive the delayed response and serve the next request.
  A matching `auth status` email and configuration
  directory can still hide a secure-storage redirect. Team and Enterprise
  [server-managed settings](https://code.claude.com/docs/en/server-managed-settings#fetch-and-caching-behavior)
  can change configuration and provider environment during a session.
  Record a bounded retry for confirmed pre-approval transient failures.
  An uncertain approval stays pending for the user across restarts.
  Complete the [required automated approval and human handoff](PRODUCT.md#renewal-and-re-login).
  Confirm Anthropic's permission and the user's separate consent before
  enabling unattended browser approval. Exercise the approved flow and the
  visible Chrome fallback against a real login. Verify the later sign-in
  deadline in the ordinary Keychain and its adoption by an already-open
  `claude` on a later request.
- **Dedicated Chrome login for both tools.** Use the account's dedicated
  profile with the official login flow. Check the OAuth callback with the
  original state and bound loopback address. Verify real Claude and Codex
  callbacks and the normal-window handoff for additional approval in the same
  profile. Use the shared-config relogin entry point from CLI and Native,
  including first-time profile preparation. Verify the Codex idle-store
  background route and Claude's consented maintenance with a live provider and
  verified Keychain routing. A scheduled pass
  that needs user action persists the result so another pass does not reopen
  the same challenge. The official client writes the isolated login.
  kae verifies identity and controls adoption into the managed store.
  The [live provider check](ACCEPTANCE.md#dedicated-chrome-callback--live-providers-2026-12-03)
  verified interactive approval for both tools and background page access
  with a non-headless dedicated Chrome. Use a private DevTools pipe to
  prepare the official page without activating Chrome. Keep the provider's
  interactive checks in Chrome. If user action is required, persist the
  handoff and use the same mapped profile. Start a fresh official flow
  when the provider requires it to continue the same operation. Verify the
  installed CLI and native menu bar with both tools.
  Use Claude Code's existing login and normal renewal without asking the
  user to change Keychain access settings. If a background read cannot
  verify the selected login, report that result and offer explicit
  browser sign-in without changing the Keychain access policy.
- **Claude periodic job acceptance.** Verify the [per-user job](CLI.md#automatic-login-maintenance)
  with a live provider and the ordinary login Keychain. Confirm the selected
  store receives a usable replacement, and that an unavailable profile or an
  interactive approval does not change the selection. Confirm two eligible
  accounts can each receive a turn across separate worker invocations.
- **Claude access-token renewal.** The short-lived access token and stored
  subscription sign-in have different deadlines. Ordinary use can renew
  the access token. The [Claude authentication guide](https://code.claude.com/docs/en/authentication#check-when-a-stored-login-ends)
  directs the user to sign in again before the earlier date in the sign-in
  estimate. The [confined trials](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
  verified short-token renewal, persistence and readback with fictional
  credentials. The [official refresh-token option](https://code.claude.com/docs/en/env-vars)
  exchanges the supplied grant. Copying a live grant does not create an
  independent renewal route. Verify an attributable natural rotation and
  subsequent requests on the original real sessions.

### Integrate the single-account workflow

The read-only [relogin preview](CLI.md#kae-relogin-semantics) reports the
resolved store and available usage evidence for `kae relogin <tool> <account>
--dry-run`. It requires an explicit scope when multiple stores qualify.
[Codex shared-config launch selection](CLI.md#codex-shared-config-relogin)
takes precedence over the directory and global defaults for `kae relogin`
and `kae relogin codex`. Develop the watch presentation alongside the trials.
[Named Claude relogin](CLI.md#named-claude-relogin) narrows the existing official
login flow to the specified bound or active global account.
A selected Claude.ai login can return directly to kae after browser approval.
[Claude shared-config relogin](CLI.md#claude-shared-config-relogin) selects a
separate provider-owned login for foreground shared-config launches. Durable
continuation after a busy lease and retirement of retained generations remain
follow-up work. The consented browser worker is covered by the Claude periodic
job acceptance above. The [Native account guide](../desktop/ACCOUNTS.md)
requires explicit CLI preview support for Claude Apply. Verify the preview
and Apply reports together, including first enrollment, before closing native
acceptance.
For the ordinary global store, the overview offers the scoped terminal
command. Native Apply needs a scope-specific result after official approval
and readback from the ordinary store. Stage approval before replacing its
credential and verify that cancellation, a different identity, a changed
Keychain item, or a busy writer preserves the original login.
The [settings fixture](ACCEPTANCE.md#claude-dedicated-credential-store-pilot)
shows why named relogin checks for explicit refresh grants in its environment
and inspected settings. Production Keychain and consistently attributable
live stores remain part of ordinary-launch acceptance.

Before enabling managed Claude renewal in a normal build, replay it with the
stock macOS binary and real Keychain routing on a separately enrolled,
naturally near-expiry subscription grant: kae starts `auth status --json` for
the selected configuration directory and Claude Code renews under its own lock.
Every read of the selected item that the renewal decision makes goes through
`/usr/bin/security`; the silent-read result covers attended and LaunchAgent
reads. A locked screen, a wake from sleep, and scheduled checks after the
item's ACL stops trusting `/usr/bin/security`, which would show a dialog on
every tick until each read times out, remain untested.
Verify that the intended release binary can use its in-process silent reader
on the ordinary macOS login Keychain for comparison items and saved capture
under its existing signing and notarization conditions.
Establish positive read or independently verified absence for comparison
items whose legacy search yields no match.
Before enabling it on a data root, establish that every writer that renews
without Claude Code's lock is stopped: older kae builds with the direct
refresh-grant exchange and the Claude Code releases they launched. Without that
evidence the renewal stays unavailable.
Establish the destination and effect of the client's Keychain reads and verify
they cannot substitute another grant or allow a write outside the selected
service and account. Verify one client renewal, replacement and later access
expiry in the addressed item, stable user and workspace, a `.claude.json`
write only in the selected directory, and absence of fallback files, other
credential writes, model requests, browser launches, or secrets in argv and
diagnostics. Repeat with a grant the provider rejects and confirm that kae
reports `relogin_needed` without writing the store. Kae recognizes the
rejection by the emptied token pair a file store showed; confirm the same shape
in the Keychain item, because a removed item reports
`managed_refresh_unconfirmed` and records no rejection. Compare the sign-in
deadline reported by the official CLI before and after the renewal. The
[same-store controls](ACCEPTANCE.md#claude-same-store-relogin-with-ordinary-launches)
show that a successful grant exchange can advance access expiry while
the sign-in deadline gets shorter or becomes unavailable. `refreshed` requires
a sign-in deadline that does not move earlier, so such a renewal reports
`managed_refresh_unconfirmed`; settle that rule from the live deadline result.
Status checks for launches, quota and deadline observation run their client
without kae's leases, so a renewal one starts can continue beside browser
staging, selection or restore; decide whether those guards need the leases. Unattended
activation additionally requires independent Claude action consent.
The internal watch gives one Claude account a bounded turn per pass. Its
durable data-root cursor advances before dispatch, including for busy or
interrupted attempts. The [separate-process trial](ACCEPTANCE.md#claude-same-store-relogin-with-ordinary-launches)
verified successive selections and continuation after account removal.
Production intake still needs verified provider namespace evidence, a verified
worker binding and fresh Claude consent before advancing the cursor, and
a source of account-scoped consent, which no build provides yet, checked before
credential access and before starting the client. Until that source exists, the
automatic job's browser pass starts no renewal.

The named [Codex shared-config relogin](CLI.md#codex-shared-config-relogin)
targets the managed store and holds the exclusive managed credential lease
through the write. An idle one-shot login also holds that lease during approval. It checks the temporary file against both the provider
identity and the saved login, then rechecks the current file and saved capture
before replacing the managed credential. The
[preservation contract](CLI.md#kae-preservation-semantics) governs recovery.
The [managed cancellation trial](ACCEPTANCE.md#managed-codex-browser-relogin-cancellation)
covers the official browser handoff and interruption before approval.
The [managed relogin and restore trial](ACCEPTANCE.md#managed-codex-browser-relogin-and-restore)
covers matching-account approval, application and restore with the stock
opener and a signed-in Chrome profile. A separate trial with a substituted
opener covers real-browser refusal of a different account.
Interactive shared-config startup uses the same scoped renewal before launching
the server when the local login check requires it. A named relogin against a
running managed terminal-local server can renew a verified, independent grant using its own
App Server. The same command can [save browser approval](CLI.md#prepare-a-managed-codex-browser-login)
while clients are open and apply it after they close, including at the next
eligible interactive launch.
The remaining browser login targets share the official verification step and
have distinct apply conditions:

- **Running managed server.** The [browser callback trial](ACCEPTANCE.md#browser-approval-on-a-running-codex-app-server)
  verified that retaining the login owner keeps the same-account turn running
  in a stock Codex 0.172.0 fixture. A live-provider trial confirmed explicit
  application during input wait and completion of the original turn. Verify
  overlapping turns against a naturally expired test login before
  broadening the supported server versions or launch modes. The
  [shared-config relogin contract](CLI.md#codex-shared-config-relogin) owns the
  current eligibility and recovery behavior.
- **Global store.** Require a pre-save check for the expected user and
  workspace, plus exclusion across the effective credential store, including
  direct CLI, IDE, and desktop writers. The
  [browser callback trial](ACCEPTANCE.md#browser-approval-on-a-running-codex-app-server)
  accepted another user in the same workspace and saved it before notifying
  the client. In the [file-store fixture](ACCEPTANCE.md#concurrent-codex-file-login-refresh),
  a refresh reached the provider while the storage commit lock was held.
- **Directory binding.** Establish the same exclusion for the resolved
  credential store and recheck the directory binding before applying the
  verified login. Follow the [credential rules](CREDENTIAL-RULES.md).

Extend the existing watch and native overview as the single-account flow is
built. Show saved-login freshness, verified live account status, and request
rejection distinctly. Treat an unverified live status as unknown. Claude's
existing automatic check can publish an expiry observation for the verified
shared-config selection. See [Claude shared-config relogin](CLI.md#claude-shared-config-relogin).
Verify readback from the installed native version for selected and inactive
registrations after a qualifying scheduled check. The
[isolated file fixture](ACCEPTANCE.md#claude-cli-login-expiry-in-a-file-fixture-2026-11-27)
observed both a stored deadline and an unknown deadline. Its cached account
label cannot establish identity for a credential write. Keep
`quota watch --local-only` free of provider calls, credential refresh and
login side effects. The macOS re-login guide uses the CLI preview for managed
Codex updates and can start isolated browser verification for both tools.

[Due-account preview](CLI.md#due-account-preview) lists snapshot freshness
and store information without starting a login. Defer batch execution,
Herdr.app and soba relogin actions, remote browser authentication and
long-lived tokens until the single-account workflow is stable. When adding
batch execution, complete and verify one account before opening the next
browser flow. This plan adds no new daemon or OAuth client
and does not expand the scope of real-account trials.

## Quota comparison and Desktop app

Improve the human subscription-window listings and the macOS menu-bar app in
parallel. The listing contract lives in [CLI.md](CLI.md)
§ Subscription windows in listings. Keep account selection, credential health
and subscription readings distinct; unknown readings are not spare capacity.
The [even-use guide](../desktop/DESIGN.md#even-use-guide-in-quota-details)
uses the recorded period in quota details. The Native suite covers one
measurement, an unknown reset, and the visible dotted guide.

The Desktop app lives in `desktop/`, with its own Go module and pinned
MyGo version. On macOS, `mise run install` builds and launches it with a bundled
CLI. Connected views load local account and quota records automatically and use
the CLI for account operations. The offline demo uses fictional data. The CLI
release archives are separate from this installation path. Compare light and
dark themes, Japanese and English, narrow layouts and keyboard navigation when
changing the app. Native window acceptance remains separate from headless
rendering and unit tests.

### CLI-owned quota reconciliation

Remaining work under the
[2026-12-10 approval](#approval--cli-owned-quota-freshness-and-reconciliation-2026-12-10).
The CLI publishes [freshness deadlines](CLI.md#quota-freshness-deadlines) for
usage readings. This entry is done when the app keeps none of the following
rules and only compares CLI-published fields:

- whether an elapsed reset beside a current window keeps a sampled reading
  current (`readingStale`);
- the fifteen-minute forecast freshness (`currentQuotaResponse`);
- a row without a capture generation, or a row whose listing and watch fields
  keep disagreeing, is held again by each listing and shows the "checking"
  hold for most of each scheduled interval; decide whether such a row should
  show the listing reading instead;
- the listing-versus-watch compatibility check (`watchQuotaCompatible`) still
  compares registration, selection and activity in the app, duplicating the
  CLI's diagnosis carry. A CLI-published token, such as the generation with a
  selection digest, would leave the app an equality check;
- the ten-minute age of other evidence (`responseFreshness`): a Claude
  provider receipt covering the shared Claude reading, the standalone
  `kae quota claude` result, and request-authentication responses in the
  management and re-login views.

The offline demo keeps its own copy of the ten-minute and one-hour deadlines
(`demoFreshFor`, `demoDisplayFor`) because it has no CLI; that copy is
accepted and does not block this entry.

### Early provider resets and reset tickets

**人の要件（2026-12-11）:** Claude や Codex は、キャンペーンなどで予定より前に利用枠をリセットすることがあり、利用者が好きな時にリセットできるリセットチケットを配ることもある。kae はこれを考慮した作りにする。

The target behavior is [PRODUCT.md § Early provider resets](PRODUCT.md#early-provider-resets).
The CLI implements it for Claude listings, watches, picks, forecasts and the
account period history, and Native shows unconfirmed early resets and reads an
interrupted previous period. As an intended limit, an account with no provider
reading of the capture has nothing to compare a statusline record with, so its
value is taken as the current reading. This entry is done when the open items
below are closed. Open:

- Accept the Native display on the real machine.
- Codex compares no rollout or cache reading against the App Server reset.
- Measure before fixing tolerances, which use the one-second Claude reset
  tolerance (one and a half seconds against a statusline reset) until then:
  how providers round reset times (on 2026-12-16, one machine's saved Claude
  provider resets lay from 0.894 s before to 1.003 s after the whole-minute
  reset its statusline reported), whether
  a window starts at first use or a fixed anchor, whether idle Claude sessions
  resend older `rate_limits` to the statusline, how soon the managed SDK
  reports the new reset, whether a reset ticket moves the reset or only
  lowers usage, and how far a Codex relative reset moves between reads.

### Desktop delivery order

1. Verify the Desktop build, test and local install baseline on the pinned
   MyGo release. Confirm the linked helper digests, menu-bar startup and the
   offline Overview and Management views.
2. Continue the [account workflow delivery order](#account-workflow-delivery-order)
   on that baseline. Use the [MyGo Automation test build](../desktop/NATIVE-ACCEPTANCE.md#drive-the-demo-with-mygo-automation)
   to verify navigation, accessible names, focus and operation results with
   fixture data. Exercise
   provider adoption and spoken VoiceOver in separate acceptance checks.
3. Migrate to MyGo 1.0 only after its stable release; the API can still change
   before then, and the beta prototype branches are not reused as code. The
   [MyGo 1.0 trial approval](#approval--mygo-10-migration-dependencies-2026-12-13)
   covers fetching it. A beta.10 trial of the full app (commit `284ac954`, kept
   as the reference until garbage collection and recoverable with `git branch`
   while it exists) is compared with v0.11.1 in
   [ACCEPTANCE.md](ACCEPTANCE.md#mygo-10-beta-full-app-comparison-2026-12-11).
   Use the
   [upstream migration and UI checks](https://mygo.run/blog/introducing-mygo-1-0-beta#migrating-from-0x)
   to evaluate signals for changing rows, shared styles and standard controls.
   The [beta quota-row fixture](ACCEPTANCE.md#mygo-10-beta-account-focus)
   keeps row identity and keyboard focus through updates and detail dismissal;
   apply that pattern to the account list first.
   The [paired tray fixtures](ACCEPTANCE.md#paired-mygo-tray-fixtures)
   compare process size, readiness and resource use during an inactive
   lifecycle. Compare visible quota updates, focus, themes, cold startup,
   idle CPU and memory, and package size on both production panel builds.
   Adopt the new version once the existing journeys and packaging checks pass.
   Checklist for the stable migration:
   - A per-window compatibility layer that rebuilds each unmigrated screen lets
     screens move one at a time, but 0.x behavior then has to be restored case
     by case. Check kept focus and focus-leave rebuilds; Escape priority against
     focused tooltips and inline re-login panels; command-palette close and
     opener restore; tooltip descriptions for assistive technology; timers
     scheduled on a hidden window.
   - Each screen leaving the layer needs its styles turned into bound attributes
     (signals, functions or `s.Dynamic`); branches and loops over state turned
     into `ui.Show`, `ui.For` or `ui.Dynamic` with stable keys; context-taking
     helpers, `HandleInput` and window shortcuts moved to keyed handlers and
     `ui.Shortcut`; and one focus-keeping helper in place of the several
     compatibility ones.
   - Tests call `Invalidate` after mutating app state directly. The app clock
     advances only through the Tester's `Advance`, which the test wrapper
     mirrors. Tests reading accessibility state distinguish `Checked` from
     `Selected` (an option reads as a list item) and adjust position-in-set
     checks.
   - The beta.10 development build reports signal reads and writes outside
     bindings in the command palette layer and the account drawer heading.
   - Open check: confirm natively that Escape on the history deletion
     confirmation in Settings clears it.

Prepare public macOS packaging alongside account workflow work. The
published `packslip:` mise install remains the default CLI path; adding a Desktop
artifact must leave its selection unchanged. Under the Packslip specification, a
consumer that is not asked for a variant selects only artifacts without one
([Platform, format, and variant](https://github.com/jdx/packslip/blob/v1.11.5/docs/spec/packslip.md#platform-format-and-variant)).
The complete Desktop app, with its bundled CLI, is a separate explicit choice.
Publish an ad-hoc signed Desktop artifact, with no Developer ID and no
notarization, with the matching CLI and validated helper digests. Sign the
macOS CLI before packaging the same executable in both artifacts. Validate the
public bundle without checkout-install metadata or build-machine paths. The
[release-shaped staging build](../desktop/BUILD.md#stage-a-release-bundle) stamps
the version and omits checkout-install keys. The
[Desktop app pairing](DISTRIBUTION-VERIFY.md#desktop-app-pairing) consistency
check covers a staged bundle's CLI bytes against a verified archive digest,
helper digest literals, version and install keys. Its
[ZIP staging](DISTRIBUTION-VERIFY.md#desktop-zip-staging) runs the same check on
the extracted release ZIP before placing it. Runtime binding, the ad-hoc signature and
build-machine strings remain separate acceptance.
The [Desktop release rehearsal](DISTRIBUTION-VERIFY.md#desktop-release-rehearsal)
runs build, staging, declaration and launcher on one ad-hoc signed
production-shape build, without a Developer ID, in the darwin/arm64 platform job.

The candidate installs the application with a pinned, checksummed
[`macos-app` declaration](https://mise.jdx.dev/bootstrap/packages/macos-app.html#declare-a-download)
and uses [`kae __install`](DATA-MODEL.md#installation-receipts) to put the bundled
CLI at a stable path for statusline and renewal jobs. The installer requires
the authenticated digest and an empty destination or a receipt-owned executable.
[`--desktop-declaration`](DISTRIBUTION-VERIFY.md#desktop-mise-declaration)
composes that declaration and its CLI digest check from a successful ZIP
staging result. The file is staging output; mise must not read it before an
authenticated entry point supplies its digest.
[`--desktop-launcher`](DISTRIBUTION-VERIFY.md#desktop-launcher) packs it with
that entry point, `kagikae-desktop-install`, which pins its SHA-256 and lets
mise read only a verified private copy with the fixed-file combination below.
The archive is for the separate Packslip project
`github.com/webkaz-labs/kagikae/desktop`, run as
`mise x packslip:github.com/webkaz-labs/kagikae/desktop@X.Y.Z -- kagikae-desktop-install`;
the CLI project and its default selection are unchanged. The
[local launcher trial](ACCEPTANCE.md#desktop-launcher-pair-with-actual-mise)
ran the unsigned pair with actual mise.

Desktop distribution has no Apple signing: the app is ad-hoc signed, and both
install paths place it without the `com.apple.quarantine` attribute. The
declaration's `install` task removes it itself instead of relying on mise,
which strips it today
([download](https://github.com/jdx/mise/blob/74b6b5fbcb361acb59705d3468a1f961f3444bac/crates/mise-system-packages/src/brew/cask/fetch.rs#L351-L358),
[placement](https://github.com/jdx/mise/blob/74b6b5fbcb361acb59705d3468a1f961f3444bac/crates/mise-system-packages/src/brew/cask/mod.rs#L2135-L2146), at mise `74b6b5fb`).
[`install.sh --with-app`](DISTRIBUTION-VERIFY.md#desktop-app-through-installsh)
covers a Mac without mise. Intel Macs are out of scope. Known cost: an ad-hoc
signature carries no stable signing identity, so an update may be treated as a
new app and reset its privacy permissions and keychain access; the permission
acceptance below measures it.

Open release-workflow work: the workflow does not yet build, sign or publish
the app ZIP or the launcher archive. `install.sh --with-app` needs the ZIP's
entry in `checksums.txt`, but GoReleaser builds and attests that file on
ubuntu from the `kae` archives only, so adding the macOS-built ZIP changes an
attested manifest. The release-workflow task must decide how, for example by
building the app before GoReleaser or by publishing a separate attested digest
file. The README gains the install steps once a release ships the ZIP and the
permission acceptance below passes.

In mise 2026.12.2, the Packslip backend extracts to its versioned tool directory
and has no handling for app placement. A `postinstall` command would have to
provide that placement in the user's tool configuration.
([mise backend](https://github.com/jdx/mise/blob/v2026.12.2/src/backend/packslip.rs),
[resource handling](https://github.com/jdx/mise/blob/v2026.12.2/src/packslip.rs))

The [synthetic one-step trial](ACCEPTANCE.md#desktop-app-with-stable-cli--synthetic-zip-trial-2026-12-10)
verified fresh installation, retry and upgrade with fixture checksums. Its
follow-up found a synthetic combination that reads one fixed declaration file
and places the app under `$HOME/Applications`. It also recovered from a refused
CLI placement after a different app version had been installed. Sign the
launcher archive as `packslip.desktop.sigstore.json` in the release workflow
and check it locally with the
[Desktop launcher signature verifier](DISTRIBUTION-VERIFY.md#desktop-launcher-signature)
before publishing it beside the ZIP. Then confirm with actual mise under name
discovery that `packslip:github.com/webkaz-labs/kagikae` still installs only
the CLI and `/desktop` only the launcher, and that a foreign signer, project
or digest is refused. Confirm on a Mac with an existing global mise
configuration that it still reads only that file. Verify the CLI against the release's signed digest. Confirm that statusline and renewal jobs keep working
after a mise upgrade and prune. Accept settings and privacy permissions after
app replacement (the cost above), menu-bar launch and a direct browser download
before documenting the public install.
([mise configuration loading](https://mise.jdx.dev/bootstrap/from-repository.html#bootstrap-project-from))

### Native management sequence

The list-first global switch review and related operation feedback are in
progress under the [native design](../desktop/DESIGN.md#operation-navigation-and-feedback).
Accept the dedicated row action, matching preview/Apply, focus restoration,
collection feedback and project-read guidance with inert interactions and the
actual desktop; synthetic checks alone do not close native acceptance.

Automatic overview acquisition and stale-record presentation follow the
[collection design](../desktop/DESIGN.md#collection-and-forecasts).
The [bounded overview acceptance](ACCEPTANCE.md#automatic-overview-and-previous-period-records)
distinguishes normal-window fixture checks from the real menu-bar launch.
The Japanese demo has passed the physical tray open, dismiss, reopen and Quit
checks recorded there. Complete live-provider acceptance and physical keyboard
traversal separately from the isolated startup, foreground
freshness, late-result, reset/backoff and historical-retention regressions.
Defer spoken VoiceOver acceptance and live Pin Apply for now.
An inactive AppKit fixture verified automatic management reads with collection
stopped. Session connections remain explicit.

The [Desktop accounts guide](../desktop/ACCOUNTS.md) owns account, binding
and place views, resident collection and explicit global switching. Switch plans
show target, scope, effects and applicable restart choices before execution.
The [synthetic AppKit and CLI trial](ACCEPTANCE.md#global-isolated-switch-with-synthetic-accounts-2026-11-21)
covers isolated preview, Apply, watch readback and manual readback with
collection stopped, including hiding and reopening the native flyout during
the synthetic switch flow. The [isolated Codex client check](ACCEPTANCE.md#global-isolated-switch-read-by-a-new-codex-client-2026-11-22)
covers local credential selection in the mise-resolved environment with fabricated
accounts. Physical keyboard, live authentication and managed restart remain separate.
The operator owns the real-account switch after local installation.
The [operator-confirmed switch](ACCEPTANCE.md#operator-confirmed-codex-account-switch-2026-11-25)
covers readback in a newly opened Codex client and macOS keyboard navigation
through a restart-enabled preview. The operator confirmed the ChatGPT desktop
relaunch from that flow. The [managed daemon trial](ACCEPTANCE.md#managed-codex-daemon-restart-through-kae-2026-11-25)
verifies that the installed CLI and native Apply can restart the official
daemon with a disposable login and that the same socket accepts a new
connection. Current-session app-server observation is tracked separately.

> 実アカウント切り替えは、ローカルインストール後、こちらで行う。その他を完了させて。

The [shared restart review trial](ACCEPTANCE.md#shared-codex-restart-review-with-synthetic-credentials-2026-11-22)
covers the explicit second preview and shared Apply through the CLI in a headless
fixture.
The [single-tool re-bind preview](CLI.md#kae-pin---dry-run---json-tool-account)
provides the machine-readable plan for a directory binding change. The Native
Project view uses the [guarded result](CLI.md#kae-pin---json---expect-plan-digest-tool-account).
The [menu-bar Pin keyboard preview](ACCEPTANCE.md#menu-bar-pin-keyboard-preview-2026-11-25)
covers opening the preview and restoring focus on Escape.
The [signed Pin fixture](ACCEPTANCE.md#project-pin-preview-with-synthetic-bindings-2026-11-21)
establishes external macOS roles and labels while the window is inactive.
The [live preview trial](ACCEPTANCE.md#native-read-only-reviews-with-real-account-data-2026-11-23)
verifies the installed CLI's read-only plans and the native Codex restart
choice and Pin review against real account data.

Usage history feeds the CLI forecast after a new response verifies a recent,
same-generation and same-reset history chain; agent activity remains a separate
slice. The native lifecycle delegates to one [CLI collector](CLI.md#kae-quota-semantics); its
[collection and switch contracts](../desktop/DESIGN.md) govern
temporary suspension, exit confirmation and stale-result rejection. Compare the endpoint estimator against
actual usage before treating its initial thresholds as settled; synthetic
fixtures do not establish operational accuracy. Keep cache replay, unknown local
timing and unavailable continuity distinct from new client responses. Native
connection and live-provider validation remain separate from the CLI's fake
clock/HTTP checks.

### Create a binding from Desktop

Requested by the operator on 2026-12-17
([approval](#approval--project-folder-in-desktop-2026-12-17)). The CLI previews and
applies a first binding: `kae pin --dry-run [-s|-i] <profile>` and its guarded apply
([CLI.md](CLI.md) § kae pin and mise init Semantics). The Project page offers it for a
folder with no record, as
[approved](#approval--create-a-binding-from-desktop-2026-12-18)
([desktop/DESIGN.md](../desktop/DESIGN.md) § Operation navigation and feedback). Open: a
check in the real app with the installed CLI: binding a folder chosen in the folder
dialog, under a binding above and outside a Git repository, the `mise trust` step and the
reread that shows the folder as bound.

### Native usability follow-up

[Native usability acceptance](ACCEPTANCE.md#native-re-login-and-wait-visibility-2026-11-29)
covers the overview re-login shortcut, session navigation and status, collection
settings, demo storage paths and quota freshness.

The Project page's folder dialog still needs a check in the real app: the spelling
of the path it returns, the focus after it closes, opening it while the selected
directory is on a disconnected network volume, and hiding or closing the window
during the second in which that directory is checked. The real-app checks of binding a
folder, the Profiles list and creation form up to its review, and the hover hint on
quitting an open ChatGPT app are recorded in [ACCEPTANCE.md](ACCEPTANCE.md); applying a
profile creation, change, deletion or default from the Profiles page has no real-app check yet.

Account detail layout (decided 2026-12-10; implement after the MyGo 1.0
migration): replace the two detail paths (the inset account detail card and the
outlook's event detail) with one detail pane. The Overview panel widens to the left by about 380 while the
account list keeps its screen position, so any row opens its detail with one click
and the detail stays open. Period values read as usage. Narrow screens and Linux
fall back to the full-panel detail. Before implementation, settle whether the
widened state persists, whether arrow keys move the detail with the row, and
whether to ship the single detail first.

### Account attribution and switch clarity

Use the current [Claude statusline input](CLI.md#claude-statusline-input)
with existing custom status lines. Consume the same input with the visible
status line and the account-record bridge. Only a verified launch and login
may label the reading; keep legacy shared readings separate from account rows.
See the [native acceptance](ACCEPTANCE.md#native-account-attribution-and-switch-clarity)
for shared-record presentation and global switch feedback.
The [statusline composition check](ACCEPTANCE.md#claude-statusline-composition-and-forecast-comparison)
verifies account-owned display and the synthetic forecast comparison. Change
forecast thresholds only after comparison against observed usage and a known stop.

Use the [quota recommendation explanation](CLI.md#kae-quota-semantics)
when reviewing an account choice. Keep unknown windows out of available
capacity. Use the [read-only launch diagnostic](CLI.md#claude-statusline-input)
to inspect the local account match or missing evidence. Herdr account labels
still require evidence that binds a login to the selected running session.
In the 2026-12-11 case of a Claude process started after the selection still
answering as `main`, Claude ran under a mosh-started terminal server on a
plaintext fallback that held `main`
([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution). Observed
2026-12-11 on one Mac: under that server `security` returned exit 36, a new
`~/.claude/.credentials.json` appeared four seconds after a Claude process
started there, and it held another account than the default item and
`/oauthAccount`. The statusline
now leaves callbacks unattributed while such a file exists. How `main`'s login
reached that file is still unidentified. Without such a file and without a
verified provider window that is still open, a callback started after the
selection can still be attributed to the selected account.

A kae launch of Claude moves a plaintext fallback that is no longer in use into
a preservation record ([CLI.md](CLI.md) § kae run Semantics), and the menu-bar
app's quota watch does the same ([CLI.md](CLI.md) § Watch plaintext moves). One
part remains.

- **Import a newer login.** A file holding a registered account's login newer than
  kae's snapshot of that account is kept, because whether the file holds the bytes
  in the Keychain item's format is unmeasured and Claude rejects a re-serialized
  item. Compare both formats on one Claude version. If they match, import such a
  file through the ordinary harvest and then move it.

### Required — automatic quota credential acquisition

> これって自動でできないと現実的ではないのでは？
> では忘れないようにロードマップか何かに入れといて必須だねこれは。

The [quota refresh target](PRODUCT.md#target-behavior-for-account-quota-refresh)
defines when new observations are needed and how existing readings are shown.

Quota observation must not depend on the operator manually rerunning
`kae add --no-login` whenever a saved access token is no longer usable. The
collector needs a safe way to find a current credential for each account and
verify that it belongs to that account before requesting usage. A mismatched or
ambiguous credential must not be attributed to another account. Decide whether
the source is the live account store or a verified update to the captured copy.
The collector must not log in or globally switch the selected account. The
saved-login requests use unexpired access without renewal. Existing verified
terminal-local Codex App Servers can handle their own renewal while reading
quota only under the existing Codex automatic login maintenance choice. If the provider rejects a request as
unauthorized, report that separately from offline credential freshness and do
not start a login flow. When no safely attributable credential is available,
report why and keep the reading unavailable.

Acceptance must cover an aged capture with a current matching login becoming
`sampled` without a manual recapture, a different account's live login remaining
unavailable, and credential rotation without exposing or persisting token bytes.
It must also cover an optional `request_authentication: "rejected"` field on a
provider `401`, without a login, global account switch or credential write;
other failed responses must not set that field. This signal is independent of
the account `state`, so it preserves `credential_changed` precedence, and is
not a claim that the saved credential's offline expiry metadata changed.
This requirement does not settle whether one live store can serve inactive
accounts; account-specific source coverage is part of the design work.

The watch revokes [restart forecast eligibility](DATA-MODEL.md#quota-history)
after a provider `401`, a scheduled saved-credential check with no usable
scope, or a same-capture scope change on a scheduled tick. The usage
statistics remain readable.
The earlier [restart fixture](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
explains why a rejection that predates this handling cannot be recovered from
history. A failed rewrite or force kill before commit can leave the previous
file eligible. An uninterrupted quick restart can still reuse recent points.

The [credential-source feasibility check](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
covers strict user and workspace matching and the selected file through the
explicit Codex watch trial. The normal overview watch can also use either
eligible selected Codex file on scheduled ticks. Request-free refresh projects
retained usage with its original timestamp. Validate real rotation and forecast
continuity across the selected routes. See [kae quota Semantics](CLI.md#kae-quota-semantics).
The explicit shared-file watch is scoped to one already-selected account in
the default Codex home, as defined in [Quota collection](SECURITY.md#quota-collection).
Settings exposes this trial and keeps the full inventory visible. The
[collection checks](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
cover a live shared weekly reading through resident Settings and the in-process
overview tester. The [November 26 account-attributed quota watch](ACCEPTANCE.md#native-local-quota-outlook-with-existing-readings-2026-11-23)
verified the conditional numeric ETA and trend display from real Claude
responses. Validate a Codex numeric ETA and credential rotation separately.
The [Codex 0.171.0 backend model](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/codex-backend-openapi-models/src/models/rate_limit_window_snapshot.rs#L16)
uses whole percentages. A longer synthetic replay shows that a constant pace
and a stop can produce the same rounded readings and the same conditional ETA
range. The retained-history replay found reached readings but no eligible
below-limit and reached pair. Before changing the forecast threshold, compare
independently observed sustained account usage and a known stop against the
current estimator. Use an observed threshold crossing or finer quota readings
to check ETA accuracy.
Claude statusline file time cannot establish the time
or account of a provider observation. A rotated Claude credential still needs an
identity source bound to that credential.
When account-owned callbacks disagree within the same reset window, their
arrival order cannot resolve the disagreement. Preserve the original evidence
and verify against a matching provider response before promoting a replay as a
new reading. Keep genuine provider corrections and transitions to a new reset
window eligible for display.
The [Claude status readback](ACCEPTANCE.md#global-shared-switch-read-by-a-new-claude-client-2026-11-22)
shows that `claude auth status` can report different account details for an
identical credential when the local identity cache changes.
The [confined statusline trial](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
confirmed the installed client's subscription callback can feed the local watch
with fictional OAuth state and mock quota responses. Keep those observations
outside forecast history until their origin can be verified.
The same section covers Claude's print-mode JSON stream. Its quota event
follows a model response and identifies the session that emitted the
account-level reading. The stream initialization can report an account label
from the local cache, with the same attribution weakness as `claude auth status`.
For already-running sessions, account attribution and the provider's
observation time still need independent evidence.
The official [Agent SDK `usage_report`](https://code.claude.com/docs/en/agent-sdk/typescript#sdkusagereport)
is an on-demand candidate. Installed Claude Code 2.1.327 returned the
subscription windows in a [confined `/usage` trial](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22).
A follow-up on 2.1.330 obtained them when the mock response supplied
structured meters. A legacy response without those meters yielded no windows.
The route can replace stored credentials after expiry or rejection.
Repeated reports can reuse the same response. A scheduled collector needs a
separate way to establish account binding, identify a fresh response and avoid
renewal.
The shared-home switch trial reproduced a callback from a previous session
being shown under the incoming shared account. Separate configured homes kept
the readings apart in the isolated-switch control.
The [separate shared-record view](CLI.md#claude-statusline-input) leaves this
record visible without projecting it onto an account. A
[read-only live probe](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
matched the selected shared login using the Anthropic profile endpoint, then
received both quota windows with the same bearer. Keep that as feasibility
evidence. Use output from the official Claude Code client for the replacement
collector, in view of [Anthropic's authentication rules for third-party tools](https://code.claude.com/docs/en/legal-and-compliance#authentication-and-credential-use).
The replacement must work for registered accounts without requiring additional
Claude configuration homes. The official one-shot CLI checks the default
login through the SDK usage request on supported releases. The SDK response
also needs independent account attribution for a registered-account collector
and may reuse a prior response or trigger a renewal.
A targeted read requires a verified store owner and coordination with other
processes using that login. The confined 2.1.330 trial confirms healthy
credential selection from a separate store. Keychain behavior and renewal
while another process uses the same login still require acceptance.
The confined 2.1.332 access-only trial in the same acceptance section confirms
that a pristine Claude client can fetch profile and usage with the same access
token while leaving the source without a renewal grant. An account-bound route
must require a new matching user and organization and keep already-authorized
credential reads within their storage boundary. For the ordinary store
path, verify the production credential source, behavior on an unreadable or
expired source, and coordination with any official renewal.
The same acceptance section shows that server-managed settings can replace the
active token after the client verifies the original account. It also shows a
temporary file replacement changing the request's account while SDK settings
stay stable. Verify the live store revision across the request in addition to
checking effective settings. The collector needs evidence for the account used
by the quota request itself, while retaining managed authentication policy.
The current Mac refuses non-interactive password reads of the registered
capture items, as a read-only check recorded. The scoped access-token runner
prototype built for that route, with its sandbox and loopback CONNECT proxy,
was added in commit `903c0017`; its branch tip `f293b19f` is recoverable with
`git branch` until garbage collection. The managed route instead lets the
official client use its selected account store and verify which login
supplied the quota response.
Test unattended Keychain behavior across supported client releases.
The [ordinary service-name trial](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
confirms the stock client can select the unsuffixed service with a fresh
configuration in a confined SDK child. Check the ordinary store and payment
route through the stock lookup before using this for registered accounts.

The managed login enrolled for an account is its default SDK quota source on
eligible macOS paths when the saved credential yields no request or its request
is rejected with HTTP 401.
[The watch contract](CLI.md#watch-stream) owns admission and opt-out.
A detached worker keeps an observed renewal alive when the caller stops
waiting. Continue validating when renewal can start after the SDK replies,
and how the worker should recover a hanging renewal. The [Agent SDK shutdown sequence](https://code.claude.com/docs/en/agent-sdk/typescript#spawnoptions)
gives the client a grace period after closing stdin. It provides no signal
that a store renewal finished, so it does not settle when a quota worker can
close stdin without losing an update.
The client runs in a new configuration with the store named by
`CLAUDE_SECURESTORAGE_CONFIG_DIR`, because the exact managed directory reuses
its cached profile and quota on a repeated read. The [confined tests](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22)
confirm selection and profile attribution with competing file logins and
disposable Keychain logins behind a read-only broker. The supervised
user-HOME trial in the same section obtained both windows without a prompt
and rejected a changed store revision. A separate one-pass helper trial
verified the native handoff. Verify regular unattended Keychain behavior
and collection for selected, inactive and newly added registrations.
Registrations without a selected managed store, including those used only
through ordinary launches, still need an attributable source for the default
login.

[Claude's official Usage settings](https://claude.ai/settings/usage) provide
a manual check across Claude surfaces. Cached local login metadata and a
browser profile association do not establish which account or organization
owns the displayed meters. Personal and organization accounts can use the
same email. Keep automated collection on the official client path, with
account and workspace evidence bound to its quota response.
[Account switching](https://support.claude.com/en/articles/13189465-log-in-to-your-claude-account)
· [Usage limits](https://support.claude.com/en/articles/11647753-how-do-usage-and-length-limits-work)

The official status-line `prompt_id` correlates a user prompt with multiple
request events. The quota windows carry no response identifier, and callbacks
also run for timer and UI changes. Leave these records out of forecast history
until a supported source can tie a quota observation to a specific response
and account. [Status-line updates](https://code.claude.com/docs/en/statusline#when-the-status-line-updates)
· [Event correlation attributes](https://code.claude.com/docs/en/monitoring-usage#event-correlation-attributes)
The official Mods `session.measure` event carries the displayed meters and
changed categories. Its [input type](https://raw.githubusercontent.com/anthropics/claude-code/main/mods/types/claude-code.d.ts)
has no request or account key for a join with OpenTelemetry.

Claude's organization analytics report historical usage and cost. An account
can refill its five-hour or weekly allowance through a courtesy reset while
those totals stay the same. Historical totals alone cannot reconstruct
subscription headroom. [Usage and Cost Analytics](https://platform.claude.com/docs/en/manage-claude/usage-cost-analytics-api)
· [Courtesy resets](https://support.claude.com/en/articles/17007452-what-is-a-limit-reset)

Codex's [`account/rateLimits/updated` notification](https://learn.chatgpt.com/docs/app-server#api-overview-1)
reached the subscribed thread clients that had left it enabled in the
[isolated delivery trial](ACCEPTANCE.md#codex-quota-notification-schema-preflight).
The client that initialized, listed loaded threads and read the selected
thread's metadata received no quota updates in that trial.
`thread/resume` delivered turn activity alongside quota updates and falls
outside [existing session observation](SECURITY.md#existing-codex-session-observation).
An already subscribed client needs an account and workspace binding for each
quota observation. The notification schema carries neither identifier, and
matching account reads before and after a notification leave its origin
ambiguous. Codex 0.169.0 can emit cached limits after response processing, so
delivery time alone cannot establish a new quota reading either.
[Notification emitter](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/app-server/src/bespoke_event_handling.rs#L1653-L1679) ·
[Deferred emission](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/core/src/session/turn.rs#L3804-L3810) ·
[Cached limits](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/core/src/state/session.rs#L400-L410)

The `account/rateLimits/read` request triggered renewal attempts near expiry
on Codex 0.171.0 in the [loopback trial](ACCEPTANCE.md#codex-official-live-quota-read-2026-11-23).
That effect exceeds the collector's read-only scope.
The [official live quota trial](ACCEPTANCE.md#codex-official-live-quota-read-2026-11-23)
received a current window on Codex 0.171.0. The response identifier matched
the workspace from the surrounding account reads, and their user and workspace
matched one kagikae registration. The explicit `kae quota codex` command uses
this route for a one-shot display of the current login. The connected overview
and its account detail use account-attributed readings from overview collection.
The scheduled collector calls the same RPC on verified terminal-local servers
with existing login maintenance consent.
It dates the client receipt and retains quota for display. Ordinary shared connections and
notifications still need response-bound attribution across same-workspace user
changes. The quota notification does not carry the
response's account identifier.
Codex 0.171.0 supplies cached quota windows to an explicitly selected MCP
statusline provider as thread-scoped display state. The quota payload has no
account or workspace identifier, observation timestamp or response identifier.
Repeated deliveries cannot establish account attribution or new observations.
[Statusline quota projection](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/tui/src/chatwidget/statusline_state/account.rs#L8-L71)
· [Statusline provider call](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/tui/src/statusline_provider.rs#L198-L220)

For passive forecasts, validate the time and identity of each quota-bearing
record before collecting a series. The upstream
[Codex rollout fixture](https://github.com/openai/codex/blob/35145aba212e923f987ccefaf9086ceba31e3b7c/codex-rs/rollout/src/tests.rs#L50-L54)
shows a `token_count` event with quota windows, a timestamp and an ordinal.
The [rollout writer](https://github.com/openai/codex/blob/35145aba212e923f987ccefaf9086ceba31e3b7c/codex-rs/rollout/src/recorder.rs#L1998-L2014)
sets the timestamp when it writes the record. Establish event continuity across
polls, unrelated appends and rollout rotation. A file modification time or
repeated record does not establish a new quota observation. Verify account and
workspace attribution separately before using those records for estimates.
In the [isolated Codex trial](ACCEPTANCE.md#codex-quota-rollout-evidence), equal
usage in different responses produced distinct records, and reverting the
same paginated thread created another rollout with a lower quota ordinal.
Treat the ordinal as scoped to the rollout.
The [bounded reader fixture](ACCEPTANCE.md#codex-quota-rollout-evidence)
exercises absolute line position on the same append-only file, including
identical records and a moving tail boundary. The same-file rewrite fixture
shows that a match at one retained line can survive a rewrite of earlier bytes.
Verify the writer's lifecycle or a source-supplied generation signal across
polls before treating that match as continuity evidence.
The paginated revert trial supplies a separate rollout ID and a source-named
prefix. The confined standard-input/output trials compare unchanged prefixes
across same-connection resume and restart of both ordinary and reverted
history. Keep rollout identity in any continuity comparison, including when
the usage and reset match. Verify the writer's operations before treating
snapshot agreement as an append-only guarantee.
Test that continuity checks recognize the physical file replacement paths in the
[Codex 0.169.0 source check](ACCEPTANCE.md#codex-quota-rollout-evidence).
Keep physical file generations distinct even when the logical rollout ID matches.
The [watch display contract](CLI.md#kae-quota-semantics) retains an observed
Codex record's previous assignment across unrelated appends in a running
watch. The [private-pipe trial](ACCEPTANCE.md#codex-quota-rollout-evidence)
exercises a switch and subsequent projections in separate processes.
The peer-verified socket and AppKit fixtures exercise shared Apply,
replacement watch startup and stopped-mode readback. The CLI process fixture
also covers rapid switches and a legacy cache write between appends.
Establish account and workspace attribution independently before accepting a
new passive sample into forecast history. In Codex 0.169.0, provider authentication
selects and retains an owner. The token-count event carries cached quota windows
without that owner or a response identifier. An account read describes current
routing and cannot link the emitted windows to the original response. A passive
source needs that link for equal, delayed and replayed readings across switches.
[Request authentication selection](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/core/src/client.rs#L894-L915)
· [Token-count event construction](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/core/src/session/mod.rs#L5876-L5882)

Saved-credential expiry visibility during collection follows the existing offline
classifier ([CLI.md](CLI.md) § Credential freshness in listings), independently
of usage success. Validate its operational read cost and live-provider behavior
separately from fake-backend tests. Manual existing Codex observation follows
[Existing Codex session observation](SECURITY.md#existing-codex-session-observation).
Positive live-server and native-window acceptance remain distinct from schema and
fake-socket checks; an absent declared socket does not authorize a new server.
Direct app-server coverage of the current owner-hosted session remains open when
that runtime has no established external listener. The separate explicit Herdr
source has its own current-task evidence below. Direct-server acceptance must observe that exact current task;
a new unrelated server or a manually exported last-observed snapshot is not
independent current-session monitoring.
The [desktop local daemon path](ACCEPTANCE.md#desktop-local-daemon-path-2026-11-25)
identifies a build-specific opt-in to the default socket that kae already
observes. For ordinary desktop launches, prioritize a saved-record timeline.
The [selected desktop pilot](SECURITY.md#selected-desktop-codex-saved-record-pilot)
resolves an exact thread ID from a
[local Codex chat link](https://learn.chatgpt.com/docs/app/commands#deep-links).
The [acceptance record](ACCEPTANCE.md#selected-desktop-saved-record-preflight)
covers a selected real CLI thread and a normally launched Desktop thread. The
operator confirmed first-open display on an ordinary launch of the indexed
bundle with the bounded retry change. Treat shared-daemon
observation as opt-in live status. Verify one new desktop task on that daemon
before adding launcher support.
ACP context usage is not subscription capacity, and an active account record is
not evidence of a running session's login. The policy decisions are recorded in the approval sections below.

### Approval — native prototype dependencies (2026-11-16)

> native試作のビルド用に、確認時点の最新安定版 MyGo v0.9.1 とその依存を、試作用の独立したGoモジュールに取得してよいですか？ グローバルインストールや既存CLIの依存更新は行いません。AGENTS.md「パッケージの install / uninstall は原則ユーザー承認必須」による確認です。

> 試作用モジュールへの依存取得を承認する

### Approval — native prototype dependency update (2026-11-17)

> native試作用の独立GoモジュールをMyGo v0.9.1から最新安定版v0.9.2へ更新するため、v0.9.2と必要な依存の取得を承認しますか？ 変更案は /private/tmp/kagikae-mygo-092-proposal/proposal.diff に用意しました。グローバルインストールと既存CLIの依存変更は行わず、nativeのテスト・表示・ビルドを比較してから採用します。AGENTS.md「パッケージの install / uninstall は原則ユーザー承認必須」と、前回承認がv0.9.1限定だったための確認です。

> 試作モジュールのv0.9.2への更新・依存取得を承認する

### Approval — native prototype dependency update (2026-11-19)

> MyGo の公式最新版 v0.10.0 には、macOS のメニューバーパネルのホバーとツールチップ、および狭い画面のポップアップの修正があります。試作専用の Go モジュールを一時ディレクトリに複製し、v0.10.0 と必要な依存を取得して現行版と比較してよいですか？ AGENTS.md のパッケージ取得の承認が必要です。既存 CLI とグローバル環境の依存は対象外です。

> Mygoは最新版を取得して使って良い

### Approval — MyGo 1.0 migration dependencies (2026-12-13)

**承認（2026-12-13）:** stable の MyGo 1.0 への移行のために、Desktop の Go モジュールへ MyGo 1.0 とその依存を取得してよい。CLI 側の `go.mod` とマシン全体の環境（グローバルツール）は変えない。移行は stable の 1.0 が出てから行い、それまでは API の変更がありうる。

### Approval — inert native interaction checks (2026-11-17)

> このセッション中、架空CLIに接続したkagikae試作だけを対象に、座標クリック・キー入力による実機UX確認を継続してよいですか？ 実アカウントの切替・削除、ほかのアプリの操作、OS権限設定の変更は行いません。撮影はできていますが、このnativeウィンドウはアクセシビリティ操作に非対応です。Agent Desktop内蔵の操作規則は、物理入力への明示許可を要求し、失敗後の自動切替を禁止しているため、今回の確認方法として許可を求めています。規則の抽出先: /private/tmp/kagikae-agent-desktop/skills/agent-desktop/SKILL.md

> 架空CLIの試作に限り、このセッション中の操作を許可する

### Approval — native panel entry point (2026-11-16)

> 小型UIの開き方は、メニューバー常駐から開くパネルを標準にしますか？ 現行READMEは通常ウィンドウで「Closing the last window exits the app」としているため、閉じた後の動作を決める確認です。一覧のコンパクト化は先に進めます。

> メニューバーから開くパネルを標準にする

See [native overview design](../desktop/DESIGN.md) for the panel
interaction and acceptance checks.

### Approval — native forecast collection policy (2026-11-17)

> 予測の初期仕様は、常駐中に10分間隔で取得し、使用率・観測時刻・リセット情報だけを端末内に7日分保存、設定から停止・削除できる形で進めますか？ 現行 DESIGN.md の「not automatic data collection」から変わる点です。まず試作で精度・負荷を比較してから取得方法を決める形も選べます。

> 常駐中の自動取得を標準にする（推奨）

### Approval — CLI-owned quota freshness and reconciliation (2026-12-10)

**承認（2026-12-10）:** 利用枠の鮮度の判定と、複数の取得元の突き合わせは CLI が行い、結果を JSON で出す。Native はその結果を表示するだけにし、同じ判定を自前で持たない。

**承認（2026-12-10）:** 突き合わせは watch 1 か所に集め、Native の突き合わせは消す。切替や再ログインの直後に変わった行が一時的に「確認中」になることは受け入れ、その表示は短く理由が分かる文言にする。端末向けの `kae ls` の表示も JSON の鮮度の判定と同じ規則に揃え、JSON の値は変えない（人の「揃えた方が便利なら揃えたい」という答えを受けて採った範囲）。

### Approval — default quota unavailable reasons (2026-12-11)

**承認（2026-12-11）:** `kae quota watch` は既定の出力（JSON と text）で、取得できなかった行の理由を区別して出す。資格情報を読めない、SDK を開始できない、lease を待っている、Keychain の経路を確かめられない、claude 実行ファイルが無い・遅い、owner が一致しない、などを分け、Codex など他のツールの行も含める。理由の値と優先順位は [Watch stream](CLI.md#watch-stream) が持つ。これまでの opt-in の環境変数は受け付けて何もしない。

### Approval — live Claude quota under a shared lease (2026-12-14)

**Approved (2026-12-14):** A quota read for a Claude account may reach the
provider while a managed client holds that account's shared lease, as the
scheduled `kae quota watch` tick already does. The checks in § Managed Claude
sessions left open remain as hardening, not as a precondition.

### Approval — Claude conversation account binding (2026-12-14)

Context: Claude Code 2.1.346 binds a conversation to the account and organization
it started as ([ACCEPTANCE.md](ACCEPTANCE.md#claude-conversation-account-binding-2026-12-14)).

1. **Approved (2026-12-14):** kae writes a persistent approval only through an
   explicit command that covers every directed pair of registered Claude
   accounts, shows the pairs it would write and asks for confirmation first.
   Approvals a person made in Claude's own screen are read as the same record.
   The record is upstream's undocumented format, so kae stops when the format
   differs from the one it expects.
2. **Approved (2026-12-14):** `kae use claude <account>` stops when an open
   conversation would stop at the choice, reporting how many and the command
   that creates the approval. An explicit force option switches anyway.
3. **Approved (2026-12-14):** every place that offers switch candidates shows,
   per candidate, how many conversations a global switch would stop and the
   approval command: `kae quota pick` (agent JSON and `--explain`),
   `kae quota watch` `launch_candidates`, the candidates of `kae use`, the
   Native global switch and `kae ls`. The order of `pick` and
   `launch_candidates` does not change, because a new launch is not stopped.
4. **Approved (2026-12-14):** the approvals kae writes cover pairs in one
   organization by default. A pair across organizations is shown on the
   confirmation screen and written only with a separate option.
5. **Approved (2026-12-14):** a resume under another account
   (`kae run --resume … claude <account>`) is checked before launching: the
   dry-run JSON reports the stop and the approval command, and without an
   approval the resume stops unless forced.
6. **Approved (2026-12-14):** the first slice covers the observation of a live
   machine, the policy documents, and the reader of approvals and of the
   conversation owner with its format check. Writing, the switch check, the
   candidates and the resume check come after it.
7. **Approved (2026-12-14):** the writer is the next slice, ahead of the
   switch check, the resume check and the candidates.
8. **Approved (2026-12-14):** the writer has two entry points that run the same
   write: the explicit `kae approve claude` (with `--dry-run` and `--json`),
   and the confirmation of `kae use claude <account>`, which offers the pair
   that switch is about to cross.
9. **Approved (2026-12-18):** the stop counts of the candidates of `kae use` are
   seen in `kae ls` and `kae use --dry-run`; Tab completion does not show them
   and does not change.
10. **Approved (2026-12-18):** the short form `kae run --resume <id> claude
    <account>` stops before launching when the resume may stop at the account
    choice (exit `10`, the count and the `kae approve claude` command), and
    `--force` resumes anyway; an answer kae cannot judge warns and resumes. For a
    pair in one organization it asks once whether to write the approval, with the
    write of `kae approve claude`, except under `--no-prompt`, `--exec`,
    `--json` or without a terminal, where it stops without asking; a pair across
    organizations is never asked and only names the command with
    `--cross-organization`.
11. **Approved (2026-12-18):** a conversation that may be stopped at the account
    choice after a switch keeps its "waiting for the next request" state, with
    that possibility shown as its reason, in the CLI (`kae sessions claude`) and
    in Desktop.
12. **Approved (2026-12-18):** the Native global switch candidates show the
    same per-candidate count as the other places of approval 3.
13. **Approved (2026-12-18):** `kae approve claude <from> <to>` writes only the
    one directed pair it names, with the same confirmation, `--dry-run`,
    `--yes` and `--json`; a pair across organizations still needs
    `--cross-organization` (approval 4). Without accounts the command still
    covers every pair (approval 1). `kae ls` names this form beside the note
    that the approvals command covers every other pair.

### Approval — Claude acknowledgements in shared-config launches (2026-12-18)

**Approved (2026-12-18):** a shared-config launch gives the private configuration of
another Claude account, even one in another organization, the acknowledgements of the
real home's screen notices and caveats, including Code Mode's
`codeModeCaveatsAcceptedV1` and `codeModeAutoModeCaveatAcceptedV1`. Consents to
dangerous modes, billing, organizations and data use are not given.

**Approved (2026-12-18):** kae may write a top-level member of that private
`.claude.json` whose name has the tested shape of an acknowledgement and whose value in
the real home is `true`, only while the private configuration lacks the member
([SECURITY.md](SECURITY.md) § Mutation Safety Rules, [PRODUCT.md](PRODUCT.md)).

**Approved (2026-12-18):** a missing acknowledgement does not make a new launch,
unattended or interactive, refuse because another Claude of the same account is
running; kae adds the acknowledgements while that Claude runs when it can do so safely,
so the notice is not shown. Workspace trust and the other inherited settings still
return `lock_busy` while that Claude runs, as before.

### Approval — Codex conversations left on the previous account (2026-12-16)

**Approved (2026-12-16):** `kae use` and the Native global switch report how many
open Codex conversations stay on the previous account after a Codex switch, and
how to move them, in place of the fixed warning. The switch still goes on.

**Approved (2026-12-16):** kae reads the current user's process list (PID, parent
PID, name, start time, whether it has a terminal) and where the files and sockets
codex has open are. It does not read arguments, environments or the content of a
conversation. The list serves this count and leaves Claude conversations with a
login of `kae run` out of the check before a switch; the open files and sockets
serve the Codex count only. [SECURITY.md](SECURITY.md#process-list) owns
the limits.

### Approval — project folder in Desktop (2026-12-17)

**Approved (2026-12-17):** the Project page gets a button beside the path field that
chooses the directory in the system's folder dialog. A path that only spells a bound
folder differently is treated as its recorded binding.

**Approved (2026-12-17):** a folder inside a bound one stays selected. The page shows that
the binding above applies and offers a button that moves to it.

**Approved (2026-12-17):** a folder with no binding can be bound from the page. It needs a
new confirmation in the CLI first, so it follows as separate work
([Create a binding from Desktop](#create-a-binding-from-desktop)).

### Approval — create a binding from Desktop (2026-12-18)

**Approved (2026-12-18):** a binding created from Desktop takes its accounts from one
profile the operator chooses; changing one tool afterwards stays the existing re-bind.

**Approved (2026-12-18):** each creation chooses whether conversations and settings are
shared with the usual ones or isolated, with shared selected first; the tree mode is not
offered.

**Approved (2026-12-18):** a folder where a binding above applies can get its own binding;
the confirmation shows which tools the new one replaces and which stay on the binding above.

### Approval — companion identity view (2026-12-18)

**Approved (2026-12-18):** the companion screen starts as a view only: it adds, removes
and takes no token. For each bound directory it shows the git name and email and the gh
account that take effect there, each with where it comes from: kae's companion binding,
something other than kae (an environment variable or git configuration kae does not
write, such as a dotfiles mise config that sets `GH_CONFIG_DIR` and `GIT_AUTHOR_*` under a
directory tree), or not set. It follows the management decisions of the same day: the
points first, controls as wide as their content, details closed.

**Approved (2026-12-18), when it reads:** entering the page runs nothing; the reading,
which runs each bound directory's mise configs, starts only from its read action (and
the existing Cmd+R and reread), and the unread page says so briefly.

### Approval — profiles in Desktop (2026-12-18)

**Approved (2026-12-18):** binding a folder from the Project page means choosing one
profile, the profile that `kae pin <profile>` binds; the modes and the confirmation are
recorded in [Approval — create a binding from Desktop (2026-12-18)](#approval--create-a-binding-from-desktop-2026-12-18).

**Approved (2026-12-18):** Desktop gets a Profiles page that creates, changes and deletes
profiles and sets the default, through the CLI's profile commands, each reviewed
with its dry run first.

### Approval — removal of the launch aliases and `kae run --current` (2026-12-16)

**Approved (2026-12-16):** kae removes `kae mise shared-login`,
`kae completion --shared-login` and `kae run --current`, with no compatible alias
or special message, because an ordinary `codex` follows `kae use` with Codex's
`daemon_auto_start` on and an open Claude conversation switches on its next turn.
`kae run <tool> <account>`, `kae use`, the other `kae mise` subcommands and the
completion itself stay.

### Approval — ChatGPT apps of other codex accounts (2026-12-17)

**Approved (2026-12-17):** kae adds `kae app open codex <account>`, `kae app list` and
`kae app rm codex <account>`. The app uses a copy of the saved login without its refresh
token, made at each open with no browser approval; a re-login is asked for only when the
saved login has expired.

**Approved (2026-12-17):** each account's app keeps its own Codex history on this Mac.
Signing out in the app deletes the copy only and sends no revocation to the server. kae
does not quit the app on its own.

**Approved (2026-12-17):** the menu-bar app opens them from a speech-bubble icon beside each
codex account's name, and the codex heading carries 「共通の ChatGPT（今は main）」 for the app on
the real Codex home. With two open, the app shows the notes and blocks nothing. Pressing the
shared one always brings it to the front, which kae gained for it. Deleting an app home stays a
CLI command ([desktop/DESIGN.md](../desktop/DESIGN.md) § ChatGPT apps in the overview).

### Approval — several Codex at once (2026-12-17)

**Approved (2026-12-17):** when the same codex account is in use, `kae run codex <account>`
goes on automatically with a copy of the login that cannot be renewed. The commands stay as
they are and the conversation history stays shared
([CLI.md](CLI.md) § A second Codex on one account).

**Approved (2026-12-17):** kae does not add `kae use -c codex`.

### A second Codex on one account

Open: record with a real login what
[ACCEPTANCE.md](ACCEPTANCE.md) § Login copies for a further Codex lists as not yet observed.

### ChatGPT apps of other codex accounts

The CLI is in place ([CLI.md](CLI.md) § kae app Semantics). Open, in this order:

1. Record on the real app what
   [ACCEPTANCE.md](ACCEPTANCE.md) § Finished commands on the real app lists as not yet
   observed. Opening both apps and quitting one are recorded there.
2. Check the menu-bar app on the real app: the shared app coming to the front beside another,
   also when its window is minimized or closed, and the account it shows after a switch.
   `kae app list --json` leaves out an app whose removal is unfinished, and the menu-bar app
   does not show one; `kae doctor` reports it.

### Approval — external conversation resume (2026-12-10)

**Approved (2026-12-10):** kae adds a read that checks whether the destination's
saved history holds a conversation record by path existence alone, without
reading contents, and reports it in `kae run --resume --dry-run --json`.
External callers may resume through both a managed launch and an ordinary
launch (`kae use -s`, then the upstream resume). Because an ordinary launch
reaches every conversation on that store, the caller shows that impact and
stops without an explicit choice. The caller refuses a stop it cannot confirm
as a usage limit unless a person explicitly states that the conversation
stopped at its limit, and refuses to resume when it cannot carry the original
launch options. Confirmed on 2026-12-11 as within the path-existence scope: for
Codex, where kae cannot derive the dated directory from a thread ID, the lookup
may read directory entries (names only) below `sessions`, newest date first and
at most 100,000 entries in total, without opening files.

See [Resume from an external caller](CLI.md#resume-from-an-external-caller) and
[Resume record lookup](SECURITY.md#resume-record-lookup).

### Approval — Codex isolated file quota trial (2026-11-22)

> Codexの利用枠watchで、手動の再取り込みを減らす次の試行を進めてよいですか？ 現行SECURITYは「unexpired captured access-token requirement」です。今回は、保存済みアクセストークンが期限切れで、kagikaeのグローバル独立モードで選択中のファイル型ストアが同じユーザー・ワークスペースだと確認できた場合だけ、その現在のトークンを次の定期取得で使います。送信先は従来のwatchと同じchatgpt.comの利用枠エンドポイントで、公開APIではありません。ログイン・更新・切替や認証情報の保存は行いません。

> この範囲でCodexの試行を承認する

See [Quota collection](SECURITY.md#quota-collection) and
[kae quota Semantics](CLI.md#kae-quota-semantics).

#### Approval — Codex refresh verification and one standalone Claude parent (2026-11-23)

> Codexの予測を画面更新後も残すため、すでに数値予測が出た選択中の独立アカウントに限り、手動・前面復帰の更新時にも同じ認証か端末内で読み取り照合してよいですか？ 一致した場合だけ元の時刻付きで表示します。通信・ログイン・認証の書き換えはありません。現行の docs/SECURITY.md § Quota collection は認証ファイルを読むのを定期取得時に限っています。

> HerdrなしのClaude実機確認では、対象の1セッションについて、Claudeが出したセッションID・作業先・保存先の3項目を照合し、一致した親ログ1件を開いて操作の種類・時刻・結果だけを一時表示してよいですか？ 現行の docs/SECURITY.md § Claude parent saved activity pilot の実ログ範囲はHerdrで確認したセッションです。

> さっきの確認2件は許可する

### Approval — native switch interaction policy (2026-11-17)

> アカウント切り替え画面では、既存クライアントの再起動をどのように扱いますか？ docs/SECURITY.md の「keep the account they started with」のとおり、既存セッションへの反映は別に扱う必要があります。これは画面の動作方針の選択です。

> 操作ごとに影響を示して選べるようにする（推奨）

### Approval — existing session visibility priority (2026-11-17)

> エージェントの活動表示は、どちらを優先しますか？ docs/ROADMAP.md の「Session-to-account visibility」は参照の検討項目です。既存セッションの監視には連携の追加検証が必要で、標準ACPだけで全プロセスを監視することはできません。

> 今使っているセッションの参照を優先する（推奨）

See [native subsequent management](../desktop/DESIGN.md#subsequent-management)
for the existing-session visibility design. Collection and switching follow the
current native management sequence above; live-provider forecast accuracy and
existing-session connections still need separate validation.

### Approval — manual existing Codex session observation (2026-11-17)

> 既存セッション表示は、まず起動済みのCodex管理サーバー1つへ手動で接続し、セッションID・状態・作業ディレクトリ・観測時刻を表示する連携の実装と実機検証を承認しますか？ 新規起動・再開・入力送信・設定変更・認証API呼び出しは行いません。会話の全履歴は取得せず、要約応答に含まれるタイトル等は一時受信して破棄し、実際のログイン先は不明と表示します。ただし初期接続により、Codex側の通信や保存済み認証の再読込・更新が起きる可能性があります。
> 確認の根拠は docs/SECURITY.md「Resident processes」の “kae sends a fixed request sequence and nothing else” です。既存の「今使っているセッションの参照を優先する」という承認では、この追加接続範囲までは決まっていないため確認しています。CLIとデザインの改善は回答を待たず続けます。

> この範囲で既存Codex連携を承認する（推奨）

See [Existing Codex session observation](SECURITY.md#existing-codex-session-observation)
and [native subsequent management](../desktop/DESIGN.md#subsequent-management).

#### Approval — parent relationships in the Codex observation (2026-11-22)

> Codexの実セッション一覧で、既存の読み取り応答にある親スレッドIDを使い、同じ一覧内の親子関係を表示する実装と実機検証を進めてよいですか？ 現行の docs/SECURITY.md「Existing Codex session observation」は “Discard other fields” としているため、この1項目だけ確認しています。追加のサーバー呼び出し、会話・子ログの取得、永続保存はありません。

> 親子関係の表示と実機確認を承認する

See [Existing Codex session observation](SECURITY.md#existing-codex-session-observation)
and [Subagent activity](../desktop/DESIGN.md#subagent-activity).

#### Approval — session adoption observation (2026-12-10)

**承認（2026-12-10）:** Codex の共有 daemon と `kae run` の daemon へは切替直後に一度だけ自動で接続して採用を確かめて切断し、それ以外の Codex 観測は手動・既定切断のままターンの時刻と状態だけを読む（本文は読まない）。Claude は statusline の bridge が会話ごとの最後の値（session_id・窓の resets_at・時刻、秘密なし）を記録して窓の一致だけで判定し（身元は主張せず、区別できなければ unknown）、実機確認と Codex `--no-daemon` の観測はこの承認に含まない。

Confirmed on 2026-12-10: after kae's own restart the post-switch check records
the new daemon without connecting (client name in
[ADAPTERS.md](ADAPTERS.md) § Resident processes), and the manual second probe may send
the credential probe's `account/read`. A named `kae run` account server is out
of scope: a shared switch does not change its selection, and a re-login keeps the
same account before and after, so the turn bracket
could not tell adoption from no adoption. A stale token there surfaces as the
client's own authentication error. This narrows the approval above: the
automatic post-switch connection does not apply to a named `kae run` account
server. See
[Session adoption after a switch](CLI.md#session-adoption-after-a-switch) and
[Existing Codex session observation](SECURITY.md#existing-codex-session-observation).

### Explicit Herdr current-pane source

The explicit CLI source follows [its CLI contract](CLI.md#herdr-current-pane-source)
and [subprocess boundary](SECURITY.md#herdr-session-observation), with a bounded
current-task read recorded in [ACCEPTANCE.md](ACCEPTANCE.md) § Herdr current-pane metadata.
The native manual selector keeps the real-home managed server as its default and
decodes Herdr rows separately. Genuine direct-launch context and missing-context
results have bounded evidence in [ACCEPTANCE.md](ACCEPTANCE.md) § Native Herdr manual source.
Context transfer into an already resident app and automatic monitoring remain
outside this slice; manual metadata does not establish either.

### Activity timeline and local summaries

The [timeline design](../desktop/DESIGN.md#activity-timeline-and-summaries)
separates observed actions, agent-authored reports and generated descriptions.
First compare bounded fictional timelines and Japanese Apple-model summaries,
including failed tests, incomplete commands, parallel agents and observation gaps.
Keep execution and result states deterministic; schema-valid model text can
still falsely claim completion. The [local activity model trial](ACCEPTANCE.md#local-activity-model-and-material-trials)
compares helper latency and RSS with sampled shared-service CPU and RSS.
Total inference memory and energy remain unmeasured. Establish the exact real
source, content projection, update trigger and retention contract before live
activation; the existing observers do not authorize broader reads.

Integrate the existing bounded current-record window through an explicit resident
overview action, following [Current-caller tool records](../desktop/DESIGN.md#current-caller-tool-records).
Accept single-window ownership, return focus, hide/close disposal, fresh reopen
and the Apply read guard with inert native interactions before resident rollout.
This entry work does not activate a model or change the recorded source decisions.

The [integrated native Hide evidence](ACCEPTANCE.md#original-progress-display-preparation-2026-11-18)
records cancellation, source drain, retained-data disposal and fresh reopen
without queued UI publication for standard application Hide and explicit window
Hide using an inert delayed reader. The one-shot original-report invocation
followed that pass. Preserve this acceptance when changing the saved-source
lifetime. Tray and physical input acceptance remain separate.

The [local model trial](ACCEPTANCE.md#local-activity-model-and-material-trials)
supports testing a narrower topic-only model role with deterministic status.
The [current-caller work-name check](ACCEPTANCE.md#native-activity-preview-and-current-session-preflight)
records signed standalone and connected overview generation using a
provider-produced direct `apply_patch` request from a disposable signed-in
Codex session. The trial used the recognized request shape.
Evaluate meaningful work units and project/theme presentation before
extending to other sources. Keep source and model-input selection within their
recorded decisions. The overview background choices are specified in the
[native design](../desktop/DESIGN.md). Measure compositor
cost separately from model or helper performance.

#### Approval — summary model priority (2026-11-17)

> AI要約はmacの場合は標準のモデルが無料で使えるのでそれが第一優先だね。オプションでlunaとか

See [Activity timeline and summaries](../desktop/DESIGN.md#activity-timeline-and-summaries).

#### Approval — current Codex local work name (2026-11-22)

The received question ends mid-sentence.

> Native版で現在のCodexセッションの作業名を生成するとき、明示操作で開いた作業記録画面に限り、操作の種類と、取得できた安全なプロジェクト相対パス（例 `internal/overview/session_detail.go`）を、Mac内蔵のモデルに一時的に渡す試行を進めてよいですか？ 現行DESIGN.md「Current-caller tool records」は “Exclude these records from the existing action-only model descriptors.” としているため、入力範囲だけ確

> 操作の種類と相対パスで端末内試行を承認する

See [Current-caller tool records](../desktop/DESIGN.md#current-caller-tool-records)
and [Current Codex saved-event trial](SECURITY.md#current-codex-saved-event-trial).

### Session source integration checks

Apply [Session sources and activity correlation](../desktop/DESIGN.md#session-sources-and-activity-correlation)
when attaching saved activity to session rows. Use the overview → Tool → row
detail route, retaining the observed row and its status when activity is
unavailable. Verify with fixtures that a Claude UUID
in the same verified scope joins once, and that a short job ID, uncertain or
different scope, and conflicting identities remain separate. Exercise two
Codex threads sharing a session-tree ID, so a pane or saved record with only
that tree ID cannot select either thread. Also exercise conflicting status,
stale and missing sources, and source changes during refresh. Verify that
missing or mismatched saved history leaves the selected session's status visible
without opening a different transcript.

For Codex, validate an explicit thread-to-caller or thread-to-log binding on
the intended app-server and Herdr combination before widening the existing
[current-caller trial](#current-codex-saved-event-trial). For Claude, the
[Herdr saved-work evidence](ACCEPTANCE.md#claude-saved-work-preflight-2026-11-18)
and [standalone trial](ACCEPTANCE.md#claude-standalone-session-and-subagent-trial-2026-11-18)
establish an identity link for each interactive launch route. Verify wider
coverage, startup effects, and the permitted fields and lifetime of the
selected transcript before activation. Expanded live access requires
separate source-specific approval for either provider.
The [managed caller fixture](ACCEPTANCE.md#codex-subagent-metadata-schema-preflight-2026-11-18)
opens the already bound launching thread's activity from its exact managed
row in the default store. Verify that path against an existing real-home
managed server when the caller is listed.
The [supplied Claude session list](../desktop/PILOTS.md#supplied-claude-session-list)
uses an explicit metadata snapshot in either the standalone or connected Sessions
view. Automatic root selection and saved activity for those rows still need
verified bindings. The [live CLI check](ACCEPTANCE.md#claude-standalone-session-and-subagent-trial-2026-11-18)
matched the Herdr PID and session UUID. Its `claude agents --json` row supplied
no transcript path. The same-directory
trial can produce the same UUID in two roots. Match the selected row to an
independently scoped launch and recheck its current conversation and exact
transcript path when opening saved activity.

For [Subagent activity](../desktop/DESIGN.md#subagent-activity),
test parallel siblings, nested delegation, resumed children, missing parent
links and missing end records. Confirm that both tool variants retain the
parent view and keep each child's timeline distinct. Verify a source-supplied
parent/child link for each provider and the approved fields before connecting
live child activity. Check child transcripts separately from parent logs.
The [Claude saved-work checks](ACCEPTANCE.md#claude-saved-work-preflight-2026-11-18)
cover explicit direct-child selection and return to the parent from a live
Herdr session with a supplied binding. The
[standalone trial](ACCEPTANCE.md#claude-standalone-session-and-subagent-trial-2026-11-18)
also covers disposal during a synthetic Native binding change with a child
open. Repeat the disposal check on any multi-session live entry point before
activating it.
For Codex, the [Herdr app-server trial](ACCEPTANCE.md#codex-subagent-metadata-schema-preflight-2026-11-18)
confirms that the installed server supplies a matching `parentThreadId` on the
metadata-only read. The fictional session tree exercises sibling and nested
links from that field. Apply the [parent relationship decision](#approval--parent-relationships-in-the-codex-observation-2026-11-22)
to the managed-server observation and verify the live metadata path separately
from any child activity source.
For Claude, the [standalone trial](ACCEPTANCE.md#claude-standalone-session-and-subagent-trial-2026-11-18)
verified direct and nested delegation, overlapping siblings and continuation
of an existing child in an isolated run. Child files can share the same session
directory. Bind each edge to the matched `Agent` result in the spawner's own
transcript. The prototype exercises both the direct and grandchild links and
rejects competing claims among supplied sibling fixtures.
Verify live source binding and its permitted coverage before connecting
[nested subagents](https://code.claude.com/docs/en/sub-agents#let-subagents-spawn-their-own-subagents).
An `async_launched` result describes launch. The tested continuation appended
operations to the original child transcript. A different lineage needs its own
evidence. The [official `PostToolUse` hook for `Agent`](https://code.claude.com/docs/en/hooks#agent)
remains a candidate for cases without a saved link.

The TypeScript SDK's [saved-message reader](https://code.claude.com/docs/en/agent-sdk/typescript#getsessionmessages)
exposes the parent tool call and, for nested children, the parent agent. It
returns raw message payloads. Its documented limit bounds the returned message
count. Before considering it for an existing Herdr session, verify with
disposable transcripts which files it opens and whether reading can stop at
the approved byte cap. Keep the bounded direct file path until that is verified.

Python SDK 0.2.140's `get_session_info(session_id, directory=...)` can fall
back to a sibling worktree when the requested project has no matching file.
It reads transcript head and tail for a title and can return the first user
prompt. Its working directory can come from the transcript or the lookup
scope, so a result cannot independently bind the transcript to a live
foreground process. Keep the independently supplied launch and transcript
binding for this trial.
[Lookup](https://github.com/anthropics/claude-agent-sdk-python/blob/v0.2.140/src/claude_agent_sdk/_internal/sessions.py#L664-L725)
· [Read and field extraction](https://github.com/anthropics/claude-agent-sdk-python/blob/v0.2.140/src/claude_agent_sdk/_internal/sessions.py#L314-L455)

Claude Code also writes separate child metadata in an
[`agent-<id>.meta.json` file](https://github.com/anthropics/claude-agent-sdk-python/blob/main/src/claude_agent_sdk/_internal/sessions.py#L1478-L1489).
The [isolated trial](ACCEPTANCE.md#claude-standalone-session-and-subagent-trial-2026-11-18)
matched a nested child's metadata to its spawning tool call and agent even
when the saved result omitted the child's structured ID. A matching sidecar
and recent parent records corroborate a candidate. The oversized-parent fixture
showed that they cannot distinguish a conflicting claim outside the read window.
The Python SDK enumerates child files and reads the chosen transcript before
paging. Keep the complete bounded proof for existing live sources. A different
source would need verifiable coverage of all competing claims for the exact
parent generation.

### Return-to-session checks

Follow [Return to a running session](../desktop/DESIGN.md#return-to-a-running-session).
The [Herdr return-to-session trial](ACCEPTANCE.md#herdr-return-to-session-trial-2026-11-18)
verifies same-server focus, a detected replacement and a disconnected query.
Before enabling it, verify a destination handle or server-side guard that
rejects a replacement between lookup and focus. Herdr 0.9.5
[`agent.focus`](https://herdr.dev/tui/docs/socket-api/#raw-methods) takes a
target without an expected session reference. The installed CLI's bundled
`herdr api schema --json` describes this request with only `target`.
The isolated two-client trial
observed both clients moving to the target. A return action also needs a
verified way to choose the intended client and handle host-window activation.
In the same setup, `tab.focus` and `pane.focus` updated server selection
while both attached clients kept their previous views. The v0.9.5 server can
also apply those public focus operations to all shell clients.
[Herdr public focus dispatch](https://github.com/herdrdev/herdr/blob/v0.9.5/src/server/headless/client_views.rs#L817-L897)
Direct attachment and terminal observation can open a separate view without
changing those views. Both continued delivering output after the selected
pane's reported session reference changed in fixtures. A session-scoped
handoff still needs a guard at the receiver.
The existing wait implementation checks terminal identity, optional agent
name and agent kind. Its identity check omits the provider session reference.
A focus guard needs to compare that reference to cover conversation changes
within the same terminal.
[Herdr 0.9.5 wait identity check](https://github.com/herdrdev/herdr/blob/v0.9.5/src/api/wait.rs#L537-L550)
This path is separate from the existing current-pane-only observer.
The upstream client-shell handler already scopes some view operations to the
connected client. The selected pane within a tab is shared. For a first
guarded return trial, require that the intended pane is already selected in
its tab. Check the intended connection, terminal generation and full
provider-session reference before promoting a client or changing navigation.
Report success after the intended host view acknowledges activation.
[Client focus projection](https://github.com/herdrdev/herdr/blob/v0.9.5/src/server/headless/client_views.rs#L328-L391)

Test a Codex TUI that switches its displayed thread while Herdr still reports
the first thread and the PID and terminal remain the same. A stale request
must leave both clients unchanged, including when the clients share a
multi-pane tab. Compare the active TUI thread and its presentation
generation through the activation boundary. Codex's terminal-title
`session-id` segment truncates the identifier, and lifecycle hooks run
in the app-server. A hook-updated reference alone also leaves a gap for
Claude's `/clear` because its startup hook runs in the background.
[Current client dispatch](https://github.com/herdrdev/herdr/blob/master/src/server/headless/client_views.rs#L843-L903)
· [Codex terminal title](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/tui/src/chatwidget/status_surfaces.rs#L891-L893)
· [Codex client attribution](https://github.com/openai/codex/issues/48500)
· [Claude SessionStart ordering](https://code.claude.com/docs/en/hooks#sessionstart)

Herdr desktop has a separate command surface. Its command inventory in
`herdr-app` 0.1.16 lists `agent.focus` with a terminal ID and `pane.focus`
with a pane or terminal ID. These selectors identify a view destination.
A conditional return still needs the expected conversation at dispatch.
[Herdr desktop command reference](https://github.com/herdrdev/herdr-app/blob/master/docs/commands.md)

For a standalone macOS terminal, use the
[process metadata preflight](ACCEPTANCE.md#macos-terminal-destination-preflight-2026-11-18)
to test one exact tab or split in Ghostty or Terminal.app. Compare the source
PID and start time with the process, then match the terminal TTY. The
[Ghostty focus trial](ACCEPTANCE.md#ghostty-terminal-focus-trial-2026-11-18)
and [Terminal.app trial](ACCEPTANCE.md#terminalapp-focus-and-claude-process-binding-2026-11-18)
verified the correct tab with fixtures sharing a working directory. The latter
also verified a standalone Claude session's reported PID against the kernel
TTY. Connect the Claude route and verify missing TTY, stale registry rows,
PID or TTY reuse and denied Automation. Follow the
[process binding criteria](../desktop/DESIGN.md#return-to-a-running-session).
The PTY case in the Terminal.app trial shows that
a TTY match and an unchanged PID and start time can survive a foreground group
change. The same trial verifies that Claude's `/clear` can replace the
conversation while those fields remain stable and no process event fires.
Recheck the exact conversation reference at activation as well as the kernel
and terminal binding.
Codex's installed `thread/read`
schema provides neither PID nor TTY; verify an explicit client-to-thread
binding before offering a standalone Codex destination. iTerm2's
[session activation API](https://iterm2.com/python-api/session.html#iterm2.Session.async_activate)
selects an exact terminal session. Its
[transaction](https://iterm2.com/python-api/transaction.html) serializes iTerm2
state only. A Claude conversation change in the same terminal still needs a
guard that covers activation.
Validate the minimal metadata scope and focus action before enabling either
route in the native app.

Ghostty 1.4.0 restores the surface UUID and queues focus after checking tree
membership. Its queued focus does not revalidate the foreground process or
TTY. The app identifier and UUID therefore leave a replacement window.
[Surface restoration](https://github.com/ghostty-org/ghostty/blob/v1.4.0/macos/Sources/Ghostty/Surface%20View/SurfaceView_AppKit.swift#L1713-L1751)
· [Focus invocation](https://github.com/ghostty-org/ghostty/blob/v1.4.0/macos/Sources/Features/Terminal/BaseTerminalController.swift#L292-L304)

### Native workflow candidates

Follow [Native workflow entry points](../desktop/DESIGN.md#native-workflow-entry-points).
The [native trials](ACCEPTANCE.md#native-shortcut-and-notification-preflight-2026-11-18)
verify macOS key conflict reporting, in-process reopen and key release,
and tray expiry against a synthetic explicit observation. Verify end-to-end
key delivery with another app in front, focus and selection restoration,
and display against a real observation with approval or input waiting.
Use the existing explicit observations.

Defer the saved return target, notifications, App Shortcuts and WidgetKit.
When resumed, compare a saved return target with normal app switching, and
one-shot per-session notifications with global alerts. Include stale and
replaced targets in both comparisons.

### Current Codex saved-event trial

Follow [Current Codex saved-event trial](SECURITY.md#current-codex-saved-event-trial)
for the separate bounded source. Use the
[bounded preflight evidence](ACCEPTANCE.md#native-activity-preview-and-current-session-preflight)
to establish a normalized projection for the reviewed timeline; file access alone
does not establish supported event semantics. Keep the window-open lifetime,
memory limit and stop/error behavior explicit. A successful file lookup alone
does not establish command-result coverage, runtime activity or authentication.

The [packaged index fixture](ACCEPTANCE.md#codex-quota-rollout-evidence)
selects the exact working generation from a fictional WAL with the writer
stopped or in a separate open process. A committed change between acquisitions
clears the old view and a deliberate reopen acquires the new generation.
An instrumented acquisition with the signed helper also discarded its result
when a commit changed the index version between its two queries. The packaged
helper allowed the named files and denied the checked off-list paths.
The bounded standalone and in-process management views returned partial
projections from the current caller's real store. Verify physical tray
navigation and event-kind coverage separately before extending the activity
integration.

#### Approval — current Codex saved-event trial (2026-11-17)

> 次の実機試行では、現在のCodexセッション1つについて、メタデータ索引と保存ログを一時解析し、ツールの種類・対象の相対パス・開始終了・終了コードだけを表示してよいですか？ タイムラインを開いている間だけ更新し、アプリが保持するのは最大500件の整形済み情報で、終了時に破棄します。会話・思考・進捗コメント・コマンド全文・出力全文・認証情報は表示や保存をせず、モデルへは短い作業名用の項目だけを端末内で渡します。現行 docs/ROADMAP.md「Current-session event trial」は “never open transcript paths” としているため、実ログへのアクセス範囲だけ確認しています。画面とモデル接続の改善は並行で続けます。

> この範囲で実機試行する（推奨）

See [Current Codex saved-event trial](SECURITY.md#current-codex-saved-event-trial).

#### Approval — current-session working location (2026-11-18)

> PJを見分けるため、現在のCodexセッション1件が記録した作業ディレクトリを、一覧では短い場所名、詳細ではパスとして表示する試行を承認しますか？ 画面を開いている間だけ保持し、閉じたら破棄します。モデルには渡さず、別ディレクトリの探索もしません。現行 docs/SECURITY.md「Current Codex saved-event trial」は取得項目を “tool category, safe relative target, explicit lifecycle and source-supplied exit information” に限定しているため、作業場所の表示追加だけ確認しています。テーマ生成の架空データ試験と他のUX改善は並行で続けます。

> 現在の1セッションの作業場所表示を承認する

See [Current-session working location](../desktop/DESIGN.md#current-session-working-location).

#### Approval — current-record refresh handoff (2026-11-18)

The delivered question text ends inside an image reference.

```text
タイムラインの再取得中も直前の表示を残すため、更新中だけ旧記録500件と新記録500件を一時保持し、反映後に旧記録を破棄する方式へ変更してよいですか？ 上限は異なる記録を最大1000件と数えます。対象は承認済みの操作メタデータで、保存・モデル送信は増やしません。  架空データでは、[現在の空になる表示](/private/tmp/kagikae-timeline-preserved-refresh-trial/renders/pending-450-preserve-fa
```

> 更新中だけ最大1000件を許可する

See [Current-caller tool records](../desktop/DESIGN.md#current-caller-tool-records)
and [Current Codex saved-event trial](SECURITY.md#current-codex-saved-event-trial).

#### Approval — one-shot original progress display (2026-11-18)

> 進捗コメント原文にコード・出力・認証情報などが混じっていても、内容を検査・編集せず、この端末の画面だけに一時表示する扱いで進めますか？ [架空の原文画面](/private/tmp/kagikae-reported-progress-view-trial/renders/quote-detail-450-1.png) のような表示です。承認済みの条件（現在の1セッション・手動取得1回・直近最大3件・各1000文字以内・閉じる／隠す／切替で破棄・保存もモデル送信もしない）は維持し、実本文は画面確認ツールにも渡しません。[SECURITY.md](SECURITY.md)〔リンク先のローカルパスを省略〕 の「full commands/output or credentials」を表示しない規則と原文表示が衝突する場合の扱いだけを確認しています。

> 原文を端末内だけに一時表示する

See [One-shot original progress display](SECURITY.md#one-shot-original-progress-display)
and [Original progress trial](../desktop/DESIGN.md#original-progress-trial).

### Claude existing-session observation candidate

Evaluate the official [`claude agents --json` interface](https://code.claude.com/docs/en/agent-view#list-sessions-as-json)
before introducing a cooperative observer. Its documented interactive/background
rows have distinct IDs and states; an account, directory or separate CLI auth
result must not establish a running session's login. Verify the installed version,
configuration-root scope, current-task coverage and service/configuration side
effects in isolation before activating a live source. Discard names and content;
keep only bounded, validated session metadata with explicit provenance.
`kae sessions claude` and the Native Claude list read the real-home session
registry directly ([CLI.md](CLI.md) § Claude sessions), matching each record's
PID and process start. That covers running real-home sessions without starting
Claude.
`claude agents --json` remains the candidate for background jobs, other
configuration roots, and a registry shape that the direct read no longer
accepts.
The [project-filter trial](ACCEPTANCE.md#claude-session-list-source-preflight-2026-11-18)
verified that `--cwd` includes descendants for interactive sessions.
Use that filter to narrow provider output and retain exact session identity
and directory checks for saved activity.
The documented JSON fields include an optional session `name`. The Agent View
[row summary](https://code.claude.com/docs/en/agent-view#row-summaries) is a
separate display feature outside the documented JSON fields. Herdr exposes an
[optional terminal title](https://herdr.dev/tui/docs/socket-api/#agent-state-reporting)
as display metadata. A future work-label trial needs an explicit source and
field scope for either label. Keep both out of identity and status matching.
The dated [Claude session-list source preflight](ACCEPTANCE.md#claude-session-list-source-preflight-2026-11-18)
records startup and cleanup paths, and a read-only macOS trial for a running
interactive PTY. It matched the launch UUID, PID and working directory,
excluded an exited process whose registry entry remained, and returned a row
with no state at startup. Render an absent state as unknown. The native
prototype projects fictional Claude lists in Tool and shows fictional
process-state observations in the activity preview. The
[standalone trial](ACCEPTANCE.md#claude-standalone-session-and-subagent-trial-2026-11-18)
confirms interactive list coverage and reports an empty-root write. Its
same-directory fixture lists both interactive clients and attaches saved work
to the single independently bound row. The registry-only direct reader
preflight covers interactive metadata under a narrower file policy. The
session-list preflight also verifies a configured status line's transcript
path against the specified root and the saved record, with a custom project
component. Verify root selection and process matching with existing
supervisors before live activation. Use a separately verified binding for
saved activity.

The separate [saved-work preflight](ACCEPTANCE.md#claude-saved-work-preflight-2026-11-18)
uses a Herdr-reported session UUID to validate the bounded JSONL projection.
The activity preview exposes this projection on fictional records. For a
non-Herdr source, validate the full `sessionId`, launch root and project
directory before opening the exact transcript. The [places-only tool
listing](CLI.md#kae-ls-semantics) resolves Claude's project session directory
for its own effective launch context, as verified by the standalone trial.
The saved-work preflight replayed a Claude-generated fixture transcript using
a supplied root and project component. The bounded suffix recovered a recent
tool request and response after leading padding exceeded the complete-input
limit. The [single-session AppKit pilot](ACCEPTANCE.md#claude-saved-work-preflight-2026-11-18)
verified the launch root and partial coverage for one Herdr parent session.
The [explicit Management entry](../desktop/PILOTS.md#selected-claude-parent-pilot)
has a signed-window check for an independently bound live Herdr parent. The same
supplied descriptor can open the activity from the connected Sessions tab.
The standalone trial opens one actual parent transcript through both the
standalone and connected Sessions entries in signed Japanese windows. Automatic
source discovery and physical keyboard checks on these routes remain open.
Follow the [summary model design](../desktop/DESIGN.md#activity-timeline-and-summaries).
The [signed-in Luna check](ACCEPTANCE.md#optional-codex-luna-transport-preflight-2026-11-22)
returned a label for fictional operations and verified publication in the
Japanese native preview and its macOS accessibility tree. Real activity input
still requires an outbound request without global instructions or tool
definitions. With fabricated auth, a temporary direct-mode catalog, feature
overrides and a fixed instruction file produced tool-free messages through the
built-in provider's WebSocket and HTTP routes, including an HTTP 401 sequence.
A fabricated Enterprise configuration added its managed instructions to the
inference even with a fixed instruction file. A startup config print detected
that requirement without sending a prompt. In 0.171.0, the app-server's
requirements read and thread start also load policy separately. A prior read
cannot attest the later load. Codex's `PreModelRequest` hook receives attempt
metadata and cannot inspect or block the outgoing request. Before adopting real
input, verify effective requirements for the inference itself and the generated
metadata in the signed-in configuration. The
[guarded signed-in trial](ACCEPTANCE.md#guarded-signed-in-luna-transport-2026-11-25)
validated a current-session label with only operation types and ordinals.
The signed standalone Native pilot exercises the guard with a pinned Codex
executable and catalog. General distribution is a separate decision.
[Configuration loading](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/app-server/src/config_manager.rs#L632-L711)
· [Thread start](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/app-server/src/request_processors/thread_processor.rs#L1421-L1426)
· [Model-request hooks](https://learn.chatgpt.com/docs/hooks#premodelrequest-and-postmodelrequest)

The inspected [c9watch CLI detector](https://github.com/minchenlee/c9watch/blob/fb4768ce926b78dbe51b5ec0400df73017075e1e/src-tauri/core/src/session/detector_cli.rs#L337)
uses this command with a timeout and checks PID liveness and process start
time. Its additional process and transcript discovery is outside this
candidate. [agent-top's Claude reader](https://docs.rs/agent-top-core/latest/src/agent_top_core/harness/claude.rs.html#677)
discovers child JSONL files in the parent transcript's `subagents/` directory.
[Claude Code Agent Monitor's importer](https://github.com/hoangsonww/Claude-Code-Agent-Monitor/blob/master/server/README.md#import-history)
uses the saved `toolUseResult.agentId` to recover the actual spawner for
nested children, matching the direct-delegation field in the standalone trial.
[claude-monitor's hooks](https://github.com/cliq/claude-monitor/blob/2139d0e3965193e1b5f1aeb89720b9ad4e8aa631/scripts/hook.sh)
and [ccstatusline's JSON consumer](https://github.com/sirmalloc/ccstatusline/blob/0c94df755665ed7794f082863821fd5f428cdf60/src/ccstatusline.ts#L82)
are alternative references, not interchangeable observation sources.
[Official statusline data](https://code.claude.com/docs/en/statusline#available-data)
feeds the opt-in `kae statusline claude` stdin bridge for local rate-limit
windows; it does not install or edit statusline settings or hooks. Existing
custom statuslines require user composition. Context usage and subscription
limits remain different measurements, and statusline input does not establish
account identity. [Session adoption](CLI.md#session-adoption-after-a-switch)
compares only window reset times between accounts and claims no identity. The statusline's documented rate windows provide usage and
the reset deadline. UI updates and timers can deliver the same value again,
so statusline invocations do not establish distinct quota observations.
The bridge preserves the modification time of safely matched identical records
under [CLI.md](CLI.md) § Claude statusline input. The file time is a write time.
Even with a verified launch receipt, keep this source display-only until the
reading can be timed at its source and independently attributed to an account
and workspace. Claude's documented OpenTelemetry request events can carry a
request ID when the response supplies one. Statusline documents a prompt ID,
which can span multiple requests, so that ID cannot join a quota reading to
exactly one request. In the [confined telemetry trial](ACCEPTANCE.md#automatic-quota-credential-source-feasibility-2026-11-22),
the quota event omitted the response request ID and the telemetry account UUID
followed the local identity cache with the bearer held fixed. Before reopening
this route, verify a response identifier in both records and a credential-bound
account attribute.
[Telemetry correlation](https://code.claude.com/docs/en/monitoring-usage#event-correlation-attributes)
· [Statusline fields](https://code.claude.com/docs/en/statusline#available-data)
Codex continues to use local session rollout rate limits.

#### Approval — one-session Claude saved activity pilot (2026-11-21)

> **今決めるならClaudeの1件だけです。** Herdrで稼働を確認できる既存セッションを1件選び、画面から明示的に開いた時だけ親セッションの保存ログ1ファイルを読みます。表示は操作の種類・時刻・記録された結果の最大500件で、画面を閉じる・隠す・最小化する・セッションを切り替えると破棄します。会話、コマンド全文、出力、ファイル名は表示せず、保存やモデル送信も行いません。この範囲で実機試行を進めてよいですか？

> 実機試行を進めて良い。自律的に進めて

The pilot follows the [native source and activity design](../desktop/DESIGN.md#session-sources-and-activity-correlation).

#### Approval — one direct Claude subagent trial (2026-11-22)

> Claudeの実サブエージェント表示を試行してよいですか？ ROADMAPの承認は「親セッションの保存ログ1ファイル」までです。今回は、Herdrで確認済みの親画面から明示的に選んだ直属の子1件について、照合済みの保存ログを開き、操作の種類・時刻・記録上の結果だけを端末内に一時表示する範囲です。画面を閉じる、隠す、最小化する、別セッションへ移ると破棄します。会話・コマンド・出力・ファイル名は表示せず、保存やモデル送信もしません。

> 直属の子1件の試行を承認する

See [Claude parent saved activity pilot](SECURITY.md#claude-parent-saved-activity-pilot)
and [Subagent activity](../desktop/DESIGN.md#subagent-activity).

#### Approval — long parent read for the direct Claude subagent trial (2026-11-22)

> さきほど承認いただいたClaudeの直属の子1件の試行で、照合のために同じHerdr親ログ1ファイルを最大8 MiBまで読み取ってよいですか？ 現行SECURITYの「Use the already permitted parent read」に従い、現在は2 MiBを超える親では子を開けません。追加の読み取りは子の委譲が一意かを確認するためだけに使い、親の表示範囲・直属の子1件・一時表示の条件は先ほどと同じです。読み取った本文をログやファイルに残したり、モデルへ送ったりはしません。

> 同じ親ログの最大8 MiBの読み取りを承認する

See [Claude parent saved activity pilot](SECURITY.md#claude-parent-saved-activity-pilot).

The standalone trial follows the [recorded decision](#approval--codex-refresh-verification-and-one-standalone-claude-parent-2026-11-23).

### Current-session event trial

The current owner-hosted task can be observed through its injected owner tools,
but an externally usable endpoint is not established. The
[current launch check](ACCEPTANCE.md#codex-subagent-metadata-schema-preflight-2026-11-18)
found no declared Codex listener and found the earlier temporary hook helper
missing. Keep that proof separate
from the real-home managed-server source. The project-local cooperative trial
follows [its recorded decision](#approval--project-local-current-session-event-trial-2026-11-17).
Before activation, prepare and independently review a silent, bounded observer
and additive configuration. Preserve existing hooks and the runtime's trust
checks. Retain only the supplied session ID, lifecycle event and observer time
in a private latest-only temporary snapshot; never open transcript paths.
Use documented root lifecycle events, not tool/subagent events. A missing event
is stale/unknown evidence, not a stopped or healthy session. Confirm a genuine
post-registration event from the exact current task without a new task or
restart; hot installation is unproven. If no such event is observed, leave
current-session coverage unconfirmed. A manual owner snapshot does not replace
an automatic event source, and neither establishes actual login.

### Approval — project-local current-session event trial (2026-11-17)

> この実行中のセッションを再起動せずに観測できるか確かめるため、このプロジェクトだけに状態通知の設定と短時間の観測処理を追加する試行を承認しますか？ 既存設定を保持し、受け取ったイベントからセッションID・開始／終了等のイベント名・観測時刻だけを専用の一時ファイルに残します。会話本文・ツール引数・認証情報は保存せず、Codexやサーバーの新規起動・再開はしません。Codex側のフック信頼確認を経て、今のセッションに反映されなければ未対応と報告します。
> 前の承認は docs/ROADMAP.md「Approval — manual existing Codex session observation」の「設定変更…は行いません」という範囲でした。今回は設定追加が必要です。公式Hooks文書も “Non-managed hooks must be reviewed and trusted before they run.” としています。稼働中セッションへの即時反映は保証されていないため、まず限定試行にします。

> このプロジェクト限定の試行を承認する（推奨）

See [Current-session event trial](#current-session-event-trial).

## Place navigation and the tree mode

Requested by the operator on 2026-09-29. The first item is implemented; the second
is implemented for claude, with its codex slice still gated below.

1. **List, open and move to places.** Implemented: [CLI.md](CLI.md) § kae ls
   Semantics and § kae open and kae cd Semantics are the contracts, and
   [VALIDATION.md](VALIDATION.md) § Picker PTY suite holds the picker's terminal
   tests. `kae cd` is the first of the wrappers named by the `kae shell init` entry
   under § Exploratory. A mise `[shell_alias]` in the fragment was rejected for it
   because an alias cannot place arguments inside `cd "$(…)"`.

2. **Tree mode (`kae pin -t`).** Implemented for claude: [CLI.md](CLI.md) § kae pin
   and mise init Semantics for the command, [ADAPTERS.md](ADAPTERS.md)
   § Per-directory tree bind (`kae pin -t`) for what it switches,
   [DATA-MODEL.md](DATA-MODEL.md) § Directory Layout (XDG) for the store and
   [CONTEXT.md](CONTEXT.md) for the term. R4, the fragment's `[env]` in nested
   directories, is [VALIDATION.md](VALIDATION.md) § Tree mode in nested directories
   (`kae pin -t`, R4). R3, a switch and a claude already running in the tree, is the
   dated observation in [ADAPTERS.md](ADAPTERS.md) § Per-directory tree bind
   (`kae pin -t`). What remains:

   - **Not scheduled: R3 past a token refresh.** [ADAPTERS.md](ADAPTERS.md)
     § Per-directory tree bind (`kae pin -t`) records a claude running across a switch
     only up to its next token refresh; what it does then is unmeasured.

   - **codex waits for R1 and R2.** codex keeps its credential inside `CODEX_HOME`,
     so a tree store would hold a per-directory copy. **R1**: whether copies of one
     codex account invalidate each other through refresh-token rotation (the research
     entry **Every credential copy kae keeps can be killed by another copy
     refreshing, and four kae commands do the killing**, and the source reading in
     § Hardening backlog — daily-use robustness, **Rotation is measured for claude
     only**, which says separate copies are at risk and one shared file is not).
     **R2**: what a switch that overwrites the copy in place does to a codex process
     running in the tree. Until both are measured, `kae pin -t` binds no codex.
   - **Candidate, not scheduled: bare `kae pin` keeps the directory's existing
     mode.** Today bare `kae pin` in a tree- or isolated-bound directory falls back
     to the default `-s` (a mode change). Recorded 2026-09-30 for the operator to
     decide.

## Agent orchestration and remote authentication — deferred exploration

The local launch and quota commands in [CLI.md](CLI.md) provide the inputs
an orchestrator needs to start a selected account and distinguish local setup
and login failures. The uninstall/Packslip release prerequisite is recorded
in [RELEASE.md](RELEASE.md).

| Idea | Scenario and potential benefit to investigate |
|---|---|
| Account-aware Herdr launch | Isolated Herdr verified that same-account `run --exec --no-prompt` launches reach idle, work concurrently, and return to idle as Claude foreground processes. The live subscription check covered two prepared interactive launches and both replies. See [Concurrent Claude shared-config launch](ACCEPTANCE.md#concurrent-claude-shared-config-launch). |
| Concurrent Claude launch for one account | Parallel launch and a shared refresh passed with fictional OAuth and an emulated macOS Keychain. In the forced-file repeat with the real Keychain, Claude saved there and removed the file. Live-provider renewal is tracked in [Authentication maintenance](#authentication-maintenance). Reopen explicit macOS file-driver concurrency when a supported Claude configuration lets two overlapping clients persist and use the shared rotation in the file. See [Concurrent Claude shared-config launch](ACCEPTANCE.md#concurrent-claude-shared-config-launch). |
| Codex shared-config default | Explicit Codex accounts keep credentials private. File captures use shared-config and Keychain captures use isolation. Live renewal checks in [Authentication maintenance](#authentication-maintenance) and the separate explicit-resume check remain release acceptance for the shared-config default. |
| Concurrent Codex launch for one account | Fresh terminal launches share an account-scoped app-server. In Herdr.app each terminal supplies its own executor and turn sandbox. An explicit live-provider renewal preserved both terminal sessions. See the remaining renewal checks in [Authentication maintenance](#authentication-maintenance) and the [Concurrent Codex file-login refresh](ACCEPTANCE.md#concurrent-codex-file-login-refresh) and [Interactive Codex clients on a shared app-server](ACCEPTANCE.md#interactive-codex-clients-on-a-shared-app-server). |
| Codex resume and terminal integrations | The [interactive shared-server checks](ACCEPTANCE.md#interactive-codex-clients-on-a-shared-app-server) cover concurrent viewing, active-turn isolation, and saved-thread resume after the executor exits. External launchers use the [connection status](CLI.md#codex-connection-status) report to inspect the selected account and thread. |
| Session-to-account visibility | Show the intended account and credential-store scope associated with an agent, with evidence and freshness limits. Investigate whether this helps operators assess the impact of relogin or configuration changes without implying that a running process changed accounts. |
| Execution where authentication resides | Explore local-to-remote and remote-to-local job dispatch using credentials already held at the execution destination. Compare this with moving credentials, including reconnect, interruption and authorization behavior. |
| Container and remote credential access | Assess Git/SSH helper or forwarding mechanisms separately from AI-tool OAuth stores. Consider both directions of access; investigate storage compatibility, token refresh ownership and concurrent use before proposing copying or synchronization. |
| Agent-facing usage skill | If the workflows establish a concrete need, assess a user-facing kae skill distributed through Packslip. Keep its scope distinct from the repository's maintainer-only upstream investigation skill. |

At that time, use Matt's Wayfinder, Finder and Grilling skills as requested, plus
relevant architecture skills. Resolve the exact installed skill names and read
their instructions before use; these names record the operator's requested
workflow, not an assertion that every skill is currently available. Explore real
user scenarios and alternatives, challenge the need for new features, and compare
composition with extending kae or Herdr. Do not start agents or remote sessions
merely to record or discuss these ideas.

The output of that investigation is an explicit adopt/defer/reject decision per
candidate, followed by an implementation plan for accepted work: ownership between
kae and Herdr, credential and process lifetimes, platform scope, acceptance evidence
and release ordering. Consult [PRODUCT.md](PRODUCT.md) for current product limits
and [ADAPTERS.md](ADAPTERS.md) for per-tool storage and refresh contracts. Decide
which additional real-machine checks are necessary before scheduling them.
Close this entry by transferring accepted work to the release plan and retaining
only deferred questions with their reopening conditions; do not leave a second
implementation backlog here.

## Upstream-drift automation — what is left

The response workflow lives in the `upstream-auth-drift` skill. Version/date
agreement, age checks, offline store contradictions and literal fingerprints have
executable checks routed from [VALIDATION.md](VALIDATION.md). The login-free Claude
naming comparison is `mise run naming-agreement`; its scope and digest update
precondition are in [ACCEPTANCE.md](ACCEPTANCE.md) § Bound-directory credential store.
It does not establish PATH-shim reachability for other tools.

The 2026-09-09 candidate assessment in [ACCEPTANCE.md](ACCEPTANCE.md)
§ Uninstall and Packslip assessment established no reviewed old/new Claude pair.
Start with explicit existing artifact paths and recorded source/version/digest.
Compare a maintainer-only structured report at the existing fingerprint/naming
seams with direct command use before retaining a wrapper. Do not add an automatic
cache/downloader, infer unchanged authentication from a green fingerprint, or
update verified versions/dates without the upstream re-verification procedure.

The remaining investigation is:

- **Behaviour-site hashes** for the sites that encode real
   behaviour, then a bundle-pair diff on upgrade. The
   `oauthAccount?.profileFetchedAt` site hash was identical across three claude
   releases even though the TTL identifier went `TSg` → `sxg`, so the hash sees
   through minification where a name grep does not. Before implementation, obtain
   reproducible old/new artifacts and compare detection and cost with the existing
   fingerprints; a current-version artifact alone is insufficient.
- **Code-level claude rows on bytecode builds.** The code-reading rows named in
   [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions ("Not
   re-established") cannot be re-read on Bun bytecode builds. Done when a bytecode
   reading method exists or those rows are re-anchored to behaviour runs.

**Confirmed clean, recorded so nobody re-audits** (four read-only audits,
2026-07-30): backup-before-write ordering in the switch/run transaction
(including restoring *all* tools when the state write fails); lock acquisition in
canonical order (no deadlock); pin materializes directories before writing the
fragment that points at them; the TOCTOU between a switch's `account.Load` and a
concurrent `account rm` fails loudly and restores; atomic writes chmod before
writing bytes; metadata files never carry secret bytes; `runner.Snippet` is never
applied to a credential read's stdout; rebind round-trips and full re-pin are
idempotent and self-healing; `run --env` fails loud on a missing env profile. The
`security -w` argv exposure is a real but unavoidable macOS CLI constraint,
already accepted in [SECURITY.md](SECURITY.md), and kae uses stdin wherever an
alternative exists (`secret-tool`).

## Shared subprocess library (extern)

The dotfiles repository builds `extern`, a library whose `proc` package runs an
external program from one `Request` (name, arguments, an explicit working
directory, the whole environment and stdin). Its roadmap's stage 7 bundles the
production packages kae needs into `internal/extern` and moves kae's ordinary
child runs onto `proc.Runner`. This section tracks the kagikae side.

**State.** The bundle is in `internal/extern` (`proc` and its internal
packages, generated from dotfiles commit `a0d54c3e2f3bb0fa64ddf1551244902e3b781415`,
recorded as `source_commit` in its `MANIFEST.json`), and `mise run check` and
`check.yml` verify it against that manifest
([VALIDATION.md](VALIDATION.md) § Bundled extern tree check). Refreshing it
follows § Taking an upstream update there. What remains is the call-site moves
below.

**Ownership.** The kagikae session owns stages 6 and 7 as far as they concern
kagikae: the bundle in this repository, its checks and the moves of kae's call
sites. The dotfiles side owns the `extern` core and the bundling generator, and
notifies kagikae when a bundled file changes upstream.

Slices, in order:

1. **K0** — this entry and the decisions below.
2. **K1 — request shape.** `internal/runner` gains a `Request` whose `Check`
   refuses an empty or relative `Dir`, as `proc` does; every call site passes an
   absolute `Dir` and the whole environment, with no inherited working directory.
3. **K2 — fake and conformance table.** A sequential expectation fake in
   `internal/testutil/runnertest` that checks name, arguments, `Dir`, an
   environment subset and stdin, and a conformance table that the local runner
   and the fake both pass. The canned-response fake stays until the adapters move.
4. **K7 and later — move adapters onto `proc.Runner`, one at a time.** Done:
   `secret` (the seam it uses is in [ARCHITECTURE.md](ARCHITECTURE.md)
   § Layering), `adapter.Env.Proc` as the carrier, `keychain` and the test doubles
   of those calls. Still to move: `desktopapp`, `adapter/cursor`, the `cmd` git and
   mise calls, the `RunWithEnv` probes, `kae open`'s `Launch`, and the owned stdio
   through `proc.Opener`. The exec guard, the lock and lease
   stdio, the terminal guard, the Codex connection policy, `LaunchWithEnv` and
   `QueryWithEnv` stay kae's. Open:
   - **The carrier into adapters.** The single carrier is
     `adapter.Env.Proc`: after the moves a program reaches a process only
     through `Env.Proc`, with no `App` field, no context-carried runner and no
     package variable. `keychain` is a value type built from it
     (`keychain.Keychain{Run}` through `Env.Keychain()`); `artifact`'s live
     read and apply take the keychain as a parameter. A nil runner refuses with
     `keychain.ErrNoRunner` and never falls back to `runner.ProcLocal`. The
     smoke fixture `internal/cmd/testdata/claude-managed-cli` calls
     `cmd.RootWithProc` with a runner of its own that answers the Keychain's
     `security` calls; it stubs `runner`'s package seams for the programs that
     have not moved. The ad-hoc `adapter.Env` literals that carry no `Proc`
     (for example `resolveQuotaFileSource`, `checkClaudeAuthSettingsFiles`,
     `codexSharedFileSpecAt`, `codexQuotaResidentWriter`, and `adapter/claude`'s
     `storeLoginRouteVerified` and `NativeConfigKeychainNamespace`, and the `App`
     literal of `relogin_verify_browser.go`) read no Keychain item: they derive
     a path, an environment judgement or a name. A new
     use of `Env.Keychain()` on one of them refuses with `keychain.ErrNoRunner`.
   - **Test doubles of the moved calls.** A `cmd` test App's `Env.Proc` refuses
     every call but the login Keychain check until the test installs its own
     double on that App (`testProc` in `integration_test.go` documents the
     helpers), so no moved call reaches `runner.Default` or `runner.With`;
     `adapter` and `artifact` tests give their `Env` or `Keychain` theirs. What
     stays on `runner.With` is the unmoved call sites: the `cmd` git and mise
     calls, `desktopapp`, `adapter/cursor`, `launchctl` and the probes behind
     `RunWithEnv`.
   - **The next move.** `adapter/cursor`: its one `runner.Run` call is
     `cursor-agent status`, so its tests move to `Expect` and `cmd`'s
     `cursorAgentLoggedIn` goes. Then `desktopapp`, the `cmd` git and mise
     calls, the `RunWithEnv` probes, `Launch` and the owned stdio. The last move
     deletes `Proc`, `Fake`, `Answer`, `AnswerProc` and the fail-loud guard of
     `cmd`'s `TestMain`.
   - **Positional seams.** `QueryBounded` and the owned and leased stdio entry
     points still take `dir` apart from a `Request`, and `ExecInteractive` (the
     exec guard) takes no directory; move each when its adapter moves.
   - **The legacy fakes.** `runnertest.Fake` (canned reply) and
     `runnertest.Answer` (adapts a fake written as `(stdout, stderr, code)`
     answers; `runnertest.AnswerProc` is its `proc.Runner` form) check no `Dir` or
     `Env`; new tests use `runnertest.Expect`. Delete them once no test uses them.
     `runnertest.Proc` and `TestRunnerConformance` go with `runner.Runner`; a `proc.Runner` double then replaces `Proc`.
   - **Structural test blind spots.** `TestEveryRunnerCallNamesItsDir` reads
     syntax only: a seam passed as a function value (the Herdr query), a dir
     built at run time, a call through an injected `runner.Runner` or
     `proc.Runner`, and a `proc.Request` literal are not checked beyond
     `Request.Check` and `runner.CheckProc`.
   - **Divergences of the unmoved call sites.** kae's own `Result` lacks
     `Signaled`, `TimedOut`, `Stopped`, `PipesCut`, `StdinCut`, `Overflow` and
     `Elapsed`; its `Request` lacks `Stdout`/`Stderr` writers, `Timeout`,
     `OutputLimit`, `Group` and `ExtraFiles`. Its refusals are its own errors,
     not `proc`'s, and a missing program is the start's error rather than
     `proc.ErrNotFound`. `Launch` and `LaunchWithEnv` have no `proc.Runner`
     counterpart: they return before the program's descendants and do not
     capture output.

**承認（2026-12-13）:** 作業ディレクトリに意味のないツール（`security`、`secret-tool`、`osascript`、`launchctl`、`open -b`）には `Dir` として `/` を渡す。

**承認（2026-12-13）:** 上の `/` は、kae が自分のために動かす作業ディレクトリに意味のない OS の道具すべてに広げる（`getconf`、`ps`、`pgrep`、`lsof`、URL を開く `open`、`open -n -a` を含む）。一覧は `runner.SystemDir` のコメントが持つ。

**承認（2026-12-13）:** extern の kagikae 側の作業はこの台帳で追い、dotfiles の段 2 を待たずに K0〜K2 の準備を進める。

**承認（2026-12-13）:** 束ねたファイルの更新の知らせは dotfiles の中に閉じる（dotfiles の push 前の警告と、dotfiles の台帳の row）。GitHub の issue は作らない。

**承認（2026-12-13）:** 作業ディレクトリの継承は、人が求めた「使いやすさを保つ良い設計」として、kagikae では明示の継承を一切使わない。`kae open` は開く場所（存在する絶対パス）をどのセレクタでも `Dir` に渡す。

## JSON report schema

`internal/reportschema/kae-1.json` is the shape source for every JSON report
([CLI.md](CLI.md) § kae schema Semantics), published by `kae schema --json`;
persistent files keep key-set goldens ([DATA-MODEL.md](DATA-MODEL.md)).
Remaining slices, in order:

- **S3** — round-trip a sample of each report: decode the validated
  output into the production type, re-encode it and compare.
- **S4** — the Codex App Server replies read outside the quota, login and
  browser-apply exchanges still have no schema: the session observer's
  (`internal/adapter/codex/sessions.go`), the terminal's thread status and the
  connection check's `thread/loaded/list` (`internal/runner`), and the TUI's
  `thread/start` (`internal/cmd`). The other replies `internal/cmd`'s resident
  browser fake gives (`account/read`, `accountSession/list`) are not validated
  against the App Server schema.
- **S5** — validate the Desktop decoders against `kae schema --json` in the
  desktop module and decode tolerantly there.

Alongside the slices:

- The generic schema test helpers stay in this repository:
  `internal/testutil/jsonkeys` (key paths), `internal/testutil/golden`, and from
  `internal/cmd/report_schema_test.go` the validate, NDJSON and strict-decode
  helpers, the closed check, the Go type comparison and the Markdown example
  check. The operator decided on 2026-12-19 that public tools do not share a
  `schematest` package for now; each tool keeps its own test helpers. Revisit
  the shared form when the dotfiles side starts using kagikae's helpers.
- Bind the token fields still typed as plain strings to enum types in
  `internal/constants` and their schema entries. `unboundTokenFields` in
  `internal/cmd/report_schema_test.go` lists them, and `TestTokenFieldsAreBound`
  fails a name- or path-listed, plain or nullable string field missing from
  it; the item is done when the list is empty.

### Approval — JSON report schema (2026-12-13)

**承認（2026-12-13）:** スキーマの検証に `github.com/santhosh-tekuri/jsonschema/v6` v6.0.3（Apache-2.0、`github.com/dlclark/regexp2` を伴う）を使ってよい。テスト専用で kae のバイナリには入れず、`_test.go` だけが import することを検査で保つ。

**承認（2026-12-13）:** kae の JSON 報告は手書きの閉じた JSON Schema 1 つを形の正本とし、すべての object に `additionalProperties: false` を置く。キーの追加は `schema_version` を上げずにスキーマを更新し、読み手は未知のキーを許して decode する。永続ファイルにはスキーマを置かず、Go 型のキー集合を golden で固定する。

**承認（2026-12-13）:** 上の「閉じる」は、構造体にあたる object をすべて閉じ（`allOf` で合成した object は `unevaluatedProperties: false`）、キーが自由な map は値の型を縛る、と読む（[CLI.md](CLI.md) § kae schema Semantics）。

**承認（2026-12-13）:** スキーマはリポジトリに置き、新しいコマンド `kae schema --json` が binary に埋め込んだものを出力する。新コマンドなので補完・help の golden・CLI.md・l10n を同じコミットで更新する。

## Hardening backlog — daily-use robustness

- **Codex's whole-file switch carries `auth.json`'s `other_sessions`** (recorded 2026-12-19).
  Codex's `chatgpt_account_switching` feature (off by default in the CLI; unverified
  whether the ChatGPT app enables it) lets `auth.json` hold a second saved login, which a
  whole-file switch would move with the account while login copies already refuse it
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Login copies; the first row of
  [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions for codex). Done when
  the switch path refuses or warns on `other_sessions`, or the reason it does not is
  recorded.

- **A test that forgets to install a runner must fail before it reaches a credential
  program** (recorded 2026-08-09, closed for `internal/cmd` in v0.18.1).
  `runner.Default` otherwise falls back to
  `runner.Local`, so a test that never calls `runner.With` executes the real program and
  passes on a developer's laptop. Two live instances were found the day CI first ran
  on the v0.17.0 branch, and only one of them failed anything: `pinHereAs` ran the
  real `security` and wrote **956** items into the operator's login keychain across
  two days of `mise run check` — the gate AGENTS.md says must never touch the real
  environment — while on linux the same call had no `security` and failed two tests.
  The second, `TestR6OnlyClaudeCanBeDeclined`, only *read*, so nothing failed
  anywhere; what it silently did was let the operator's login state decide which
  tools the guard inspected.
  Both are fixed at their call sites, and that is what makes this worth recording:
  **a per-site fix does not close the class**, because the next omission is just as
  quiet. `internal/cmd` therefore installs a process-wide baseline in `TestMain`:
  unstubbed credential programs fail loudly at `runner.Default`, and the independent
  `RunInteractive` and `RunWithEnv` seams reject every unstubbed call. Diagnostics name
  the seam and redacted argv without stdin or extra environment values;
  `TestRunnerGuardRefusesCredentialProgramsWithoutLeakingPayloads` keeps that boundary.
  Three measurements explain why the baseline has this shape. All three are from
  the 2026-08-09 recording above and move with the suite — they are why the
  baseline is shaped this way, not counts anything keeps current.
  First, `go test ./...` issued **171** real `git rev-parse --git-common-dir
  --show-prefix` calls through the seam, all legitimate — `ensureGitExcluded` needs a
  real repository layout — so the guard has to name the credential programs
  (`security`, `secret-tool`) rather than refuse everything, or it fails the wrong
  things. (`TestEnsureGitExcludedLeavesEveryWorktreeClean` makes nine more deliberate
  git calls, but through `exec.Command` directly rather than the runner, so they would
  be invisible to such a guard and cannot constrain its design either way.)
  Second, **that exemption leaves a hole in the same breath**: real git means
  `ensureGitExcluded` appends to the `$GIT_COMMON_DIR/info/exclude` of whatever
  repository contains the temp dir — measured at **292 lines, 146 entries, per suite
  run**, and it accumulates run over run. The defaults on macOS and ubuntu put
  `TMPDIR` outside any repository, which is the only reason this is not already
  happening — but `mise.toml` reads `TMPDIR` in many places, so a per-project value
  would write those lines into kagikae's own `.git/info/exclude`. A denylist that
  exempts git cannot see it; bounding `TMPDIR` for tests is the separate half.
  Third, `runner.Default` is **one of three seams**. `runner.RunInteractive` and
  `runner.RunWithEnv` are their own package-level vars with their own overrides
  (`withInteractive`, `withRunWithEnv`), and a `TestMain` on the first would not touch
  them. `RunInteractive` inherits the operator's stdio and takes an arbitrary child
  command, so a forgotten override there is worse than a forgotten `runner.With`;
  instrumenting all three seams shows no live instance of either today (the only
  non-git execs through `runner.Default` are `cat` and `false`, from
  `internal/runner`'s own tests).
  `TestTMPDIRGuardRejectsAWorktreeBeforeTestsRun` keeps the separate half: the package
  refuses to start when `os.TempDir()` is inside a Git worktree, before any test can
  append to that worktree's common exclude file. It ignores inherited `GIT_DIR` and
  `GIT_WORK_TREE`, which describe a caller-selected repository rather than the temp
  directory; `TestTMPDIRGuardIgnoresInheritedGitRepositoryOverrides` is the positive
  control.
  A **separate** gap surfaced by the same review and older than it: `keychainSim` could
  catch a keychain item deleted under the *wrong* account but not one deleted with **no
  account scoping at all**. Dropping `-a` used to short-circuit to a match, record the
  delete, and let `TestUnpinPurgeRemovesACredentialNothingElseBinds` pass. Measured:
  replacing
  `DeleteItemForAccount(…, sp.KeychainAccount)` with `DeleteItem(ctx, sp.Target)`
  survived the whole suite, identically before and after the fixture work. That is the
  v0.12.0 defect's own shape (an item addressed by service alone). The simulator now
  refuses that unscoped delete without changing its item or operation log;
  `TestKeychainSimRejectsUnscopedDelete` keeps both the refusal and an account-scoped
  positive control.

- **Two assertions in the harvest block still pass when the thing that reads the
  snapshot is broken** (recorded 2026-08-09, **fixed 2026-09-05**). In
  [VALIDATION.md](VALIDATION.md) § Harvesting a credential, A3, B3, B2 and E now pair
  each negative `snap … | grep -c …` with a tagged positive consumer of the same
  account's snapshot. `scripts/harvest-smoke-selftest.sh` replaces that section's
  `snap()` with an empty reader, runs the block through `smoke-run.sh`, and requires all
  four tagged lines to fail. `mise run release-evidence` runs that bounded mutation.

- **The smoke guards have no test, and four changes switched one off without
  anything noticing** (recorded 2026-08-09, **fixed 2026-09-05**).
  `scripts/smoke-run-mutations.sh` is a closed table pairing each current guard with a
  bounded mutation and the exact failure diagnostic it must produce. The four historical
  defect shapes run in the commit gate through `smoke-selftest-mutations-fast`; the full
  table has one pair for each current guard and runs at release time through
  `mise run release-evidence`. The runner's own baseline is required to pass before
  either set mutates it.

- **[ACCEPTANCE.md](ACCEPTANCE.md)'s `## Real-…` headings confirm each other's
  citations** (measured 2026-08-16, **fixed 2026-09-05**). The expiry-observation
  heading now starts with `Credential-expiry`, leaving one declared `Real-machine` name.
  `TestTheCitedAcceptanceSectionsHaveNoFirstWordRival` keeps both citation words unique
  across headings and line-opening bold labels.

- **`derived_cleared` reads the whole file, so a comment can satisfy it** (recorded
  2026-08-10, **fixed 2026-09-05**). The derivation is limited to the runner's `env -u`
  stanza, from its opening through the following `HOME=` assignment. The fast
  `drop-cleared` mutation removes one real unset while leaving the header's mention in
  place and requires the disagreement guard to fail.

- **CI runs a subset of the gate; `docs-check` was the one step whose price fell**.
  Compare `mise.toml`'s local gate with `check.yml`'s and `platforms.yml`'s steps for
  current coverage.
  Further admission requires per-step detection controls, Linux cost measurements
  and a decision about cache and runner writes. The
  [validation rationale](VALIDATION.md#check-retention-and-ci-admission) covers
  formatter, docs-selftest, build and signing-test admission and the arm64 build/vet/test jobs.
  Those decisions do not admit the remaining local checks. The arm64 jobs'
  cold and warm runner costs are recorded there. Within
  `platforms.yml`, build, vet and test share one job's `GOCACHE` by operator
  direction (2026-10-05), backed by a local same-condition comparison.
  `check.yml` also uses the job's default Go build cache, including its formatter,
  picker and docs checks. The docs checks use a separate empty module-cache
  location to verify that they need no external modules. Changes to cache sharing
  between jobs or workflows remain deferred pending a same-condition runner
  measurement.
  Descriptions of CI, including release procedures, must preserve the subset distinction.

- ~~**One paragraph in `PRODUCT.md` is architecture**~~ (recorded 2026-08-11, **fixed
  2026-08-14**). The `**Mechanisms.**` paragraph is now
  [ARCHITECTURE.md](ARCHITECTURE.md) § Switch Mechanisms, and § Concurrency Boundary is
  folded into § Product Boundaries as its opening paragraphs.
  What is kept is why the first draft of this entry was wrong, since nothing in the
  result records it: that draft named § Switching Surface and § Concurrency Boundary as
  whole sections and priced a section-level move, because it classified by the **topic
  word** (*locks*, *mechanisms*) rather than
  by the question the passage answers. Reading them said otherwise — a scope ×
  environment table plus verb semantics is a primary journey, which the standard's
  charter for `PRODUCT.md` explicitly includes, and a user-visible limit on what can run
  at once is a product boundary, while its mechanism was already owned separately by
  [ARCHITECTURE.md](ARCHITECTURE.md) § Locking with no overlap. So the work was a
  paragraph move plus a same-file fold, and it cost nothing in citations: everything
  `git grep 'Switching Surface'` finds names the heading, or the table under it that
  `tools/devtools/cmd/docscan/main.go`'s calibration note recorded pairing against a `RELEASE.md`
  entry since deleted, and the move leaves both in place — while no citation anywhere resolved to § Concurrency Boundary,
  which is why folding it repointed nothing. Derive both rather than reading a count
  here; what counts as a citation is where the figures in this tree disagree. Both greps
  also match this entry's own prose, which names both sections, so neither is ever empty
  and neither answer is the hit count.
  One thing the entry never mentioned and the fix had to carry: `PRODUCT.md`'s own
  opening still said both sections read as architecture and were queued for a move, a
  claim this entry had already withdrawn above. That is the instance;
  [DOCUMENTATION.md](DOCUMENTATION.md) § References and content moves owns the resulting check.

- **The standard's own docs check cannot run clean, and this repository forked it instead
  of fixing it** (recorded 2026-08-11, **not fixed here** — the fix belongs upstream; the
  duplication half is gone, see the end of this entry).
  `scripts/check-docs.sh` kept the required-file list and the link walk from the standard's
  `assets/template-project/scripts/check-docs.sh` — reachable in the user-level
  `go-cli-tooling` skill, since this repository no longer carries a copy of the standard
  ([AGENTS.md](../AGENTS.md) says why). It re-implemented both, because both are wrong
  there, and every tool on this standard will hit the same two defects. First: that script
  asserts only the files under `docs/`, while its own § Required Files also names
  `README.md`, `AGENTS.md` and `CLAUDE.md` — described and then checked by nothing.
  Second: its link extractor is a bare `grep -Eo` with no fence or code-span stripping, so
  it reported the bracketed example inside `` `[X.md](X.md)` `` formerly used in
  `AGENTS.md` as a broken target — **the standard's script cannot pass on a repository that uses
  the citation idiom the standard itself teaches**, and since the template wires it into
  `mise run check` the symptom is a gate blocking a commit on correct prose.
  Both fixes are properties of markdown rather than of kae, so they belong in the chezmoi
  source.
  What is already settled: dropping the bundle removed the required-file half of the
  duplication rather than fixing it. That half existed only to track the standard's
  § Required Files, which cannot be tracked from here now, and re-deriving it from a
  hand-copied literal is the defect the derivation was built to avoid — so the check
  shrank to what is genuinely kae's, the Documentation Map shape plus the root documents whose
  content no link walk vouches for, and its header records what deleting the derivation
  cost. The link walk is still a second implementation, which is why this entry stays open. Note that
  `mise run docs-scan` cannot see any of it: that program compares `.md` files, and this
  duplication lives in a shell header and a Go package comment. It said "shell and Python
  headers" until the link extractor stopped being Python — the concept survived the sweep
  that repointed the two hits naming the old directory, which is the class this file's own
  entries keep describing.

- **This repository has no `CLAUDE.md`, which the upstream standard's § Required Files
  still requires as a thin import of `AGENTS.md`** (operator request, 2026-09-30; the
  standard itself is not edited here). Claude Code >= 2.1.277 reads `AGENTS.md` directly
  when no `CLAUDE.md`, `.claude/CLAUDE.md` or `CLAUDE.local.md` is at or above the working
  directory ([memory docs](https://code.claude.com/docs/en/memory.md) § AGENTS.md; the
  [changelog](https://code.claude.com/docs/en/changelog) lists 2.1.281 as extending it to
  further providers and gateways). It does not load when the built-in agents-md plugin is
  disabled or `/config` "Project instructions" is `claude-md` or `managed-only`, and may
  not in the first session after upgrading from 2.1.276 or earlier. Closes when the upstream standard
  makes `CLAUDE.md` conditional on the agent version.

- **The claim-reconciliation stage has one slice in the gate and no general
  implementation** (recorded 2026-08-10 as unbuilt, **partly built** 2026-08-13).
  `tools/devtools/cmd/docscan/main.go`'s header names a
  four-stage docs scan; stage 2 (duplication) is what that program does, and stage 3 —
  reconciling a claim one document makes *about another* against what the other one says
  — has no general implementation. One slice of it is now in the gate:
  `tools/devtools/cmd/docrefs` refuses a citation naming a section its target declares
  nowhere, which is the narrowest claim-about-another-document there is — the target's
  own headings answer it, with no reading needed. **Read its header for what it does not
  reach before trusting a clean run**; the list is there rather than here because it has
  already grown once, and a copy of it would go short the way every enumeration in this
  tree has. What that slice does **not** touch is the shape the rest of this
  entry describes: whether the content under a name that does exist still says what the
  citation claims.
  [DOCUMENTATION.md](DOCUMENTATION.md) § Evidence and mutable claims covers one shape
  of it: a quantity written beside a `§` citation, swept for by
  `scripts/sweep-quantities.sh` over the diff's added lines and triaged by hand. That sweep
  is a net rather than a proof by its own admission, and what it still misses is the
  argument for tooling rather than prose — **that script's header** is normative for the
  list, and listing it here as well would go short the moment a review round finds another,
  which has happened. Two of the holes it used to disclose were
  closed instead, by joining each line to its predecessor and allowing words between the
  number and the noun; what no widening of an added-lines sweep can reach is the shape
  this entry exists for, **a quantity on a line the diff never touches**.
  Stage 3 needs a definition covering the claim-forms seen so far, and they do not all
  have the same standing: a quantity beside a `§` citation and a count of something in the
  writer's *own* file — which one diff can change while writing it — have each been
  measured here, and so, since 2026-08-13, has the file-level analogue of it: a
  reference naming *content* of a document that still exists, after a trim removed
  the content. Trimming this file's shipped records left one in every surface that
  cited this file at the time — release notes by a wide margin then, though that class
  has since gone with the release entries, and a design-rationale document,
  an acceptance log, a user-facing error message and code comments — each found only
  by reading every reference to this file, after a detector written for the class
  failed its own positive control. Count them from the diff rather than from a number
  written here. The `§`-heading form above stays unobserved and is the harder one: a
  `§` grep sees that the heading exists and never what is under it.
  Not queued, and that header is
  where the yield argument is normative rather than here: every release-breaking docs
  defect so far came from stage 4, running the executable blocks.

- **A sourced smoke HOME needs an owner**. `scripts/smoke-env.sh` now uses an
  explicit template under `TMPDIR`, so a block run through `scripts/smoke-run.sh`
  allocates inside the runner's cleanup tree on macOS as well as Linux.
  `smoke-run-selftest.sh` checks source success/failure, preservation of an outside
  sentinel, and unchanged caller roots when allocation fails; the mutation table
  checks that those controls reject the corresponding broken implementations.
  Standalone sourcing still installs no exit trap: its caller owns the allocation
  and cleanup. This distinction matters because a bare macOS `mktemp -d` ignored
  `TMPDIR` in the recorded reproduction, so merely assigning that variable did
  not put a nested HOME under the runner's ownership.

- **Upstream now documents parallel sessions racing on one credential store**
  (recorded 2026-07-31). Claude Code v2.1.211: *"Fixed parallel Claude Code sessions
  all logging out simultaneously after wake-from-sleep when many sessions share one
  credential store"*
  ([changelog](https://code.claude.com/docs/en/changelog)). That is kae's own
  territory — several accounts through one store, and `kae run` can have more than one
  session live at once — and it is the strongest published evidence that the refresh
  token is **single-use/rotating** (one session's refresh invalidating the others is
  what that failure mode means). **Measured directly on 2026-08-04** and no longer an
  inference: the refresh token rotates and the superseded one is rejected, so the row
  this entry asked for is now in [VALIDATION.md](VALIDATION.md)'s claude assumptions,
  which owns the facts and the procedure. Note the direction the changelog points —
  upstream *fixed* many sessions sharing **one** store, so that configuration is the
  supported one, while kae's per-directory binds keep a **copy per store**, which is
  the configuration nothing upstream is defending.
  Still open from this entry: whether `keychain.WithReadCache` / the per-tool locks
  are enough when a switch overlaps a live session's own refresh.

- **Re-login UX: the bound-directory path is the one a human has to think about**
  (measured 2026-08-04; the bound-directory path **fixed in v0.17.0** by
  `kae relogin`; the global paths settled on 2026-11-15, below). The three expiry
  paths were not equally finished, and the worst one was the per-directory/per-worktree
  case:
  - *Global accounts* — **settled 2026-11-15**: the remedy follows active-ness, and
    the contract is [CLI.md](CLI.md) § Recovery guidance, § kae add Semantics and
    § kae relogin Semantics.
  - *Bound directory* — was `cd <dir> && <tool login>` (`pinLoginRemedy`), and it
    carried two hazards neither the message nor the docs mentioned. Both are closed;
    the remedy is now `cd <dir> && kae relogin <tool>` ([CLI.md](CLI.md) § kae
    relogin Semantics). ~~**(1)** It does not say the pin has to be active in that
    shell. With mise activation absent or the config untrusted, the isolation
    variable is unset, so the login lands in the **real home**: the wrong account is
    refreshed and the bound one is still stale.~~ — **fixed in v0.17.0**, and note
    *how*, because the plan below said something else. The plan was to refuse with
    the mise remedy, matching `companion_token_drift`'s wording and reusing
    `miseActivated`. What shipped instead **exports the isolation variable itself**,
    appended to the login child's environment, so the login lands in the bound store
    whether or not mise is active — the hazard cannot occur rather than being warned
    about, and the command works in exactly the shell where the old remedy failed.
    `miseActivated` is not consulted by `kae relogin` at all. ~~**(2)** Nothing
    captures the in-directory login back, so a later `kae pin` overwrites the fresh
    login with the older snapshot~~ — **fixed in v0.17.0** (the credential-copy entry
    below): a bind now harvests the copy in the store into the account snapshot
    before writing, so the in-directory login *is* captured back, and the 2026-08-04
    measurement that upgraded this hazard from "regresses" to "destroys" no longer
    applies to it. The remainder of (2) — that nothing captured it back
    **proactively**, so between the login and the next bind or sweep the snapshot
    still held the older copy and `kae use <tool> <account>` would apply it — is
    closed by the same command, which harvests as its last step.

  **On doing it without typing a command.** There is still no `kae doctor --fix` and
  no path that offers to run a remedy; every remedy is a string the human retypes.
  `kae relogin` is a verb they retype it into, not an offer. The surface question
  ("a new verb, versus `--fix` on `doctor`, versus `kae add --restore` learning about
  bindings") was decided for the new verb: `--fix` would have to decide which of
  several findings to act on, and `kae add --restore` is about the *global* store,
  where its backup-and-restore is the whole point and means nothing per directory.

  **And the detection hook is already in the right place but blind.** The mise
  `[hooks.enter]` runs `kae use --auto --quiet` on every directory change — the exact
  moment a human arrives in the worktree — and `--quiet` suppresses success reports
  but never warnings. Today that path does not look at the bound credential's
  freshness at all; inside a bound directory it instead warns about *itself*
  (`pinnedGlobalScope`: "you are changing GLOBAL state, which this directory will
  not see"). Surfacing an expiring bound credential there would tell the user at the
  only moment they do not have to remember anything — but it runs on every `cd`, so
  it needs a rate limit or a state-recorded last-warned stamp, and it must stay
  silent for a healthy login or it becomes wallpaper (the mistake v0.15.0/v0.15.1
  made in both directions).

- **Re-login under global isolated mode** (open, recorded 2026-11-15). Under
  `kae use -i`, every mise-activated shell carries the tool's isolation variable
  pointing at its global isolated home, so the global login of `kae add` and
  `kae relogin` refuses there ([CLI.md](CLI.md) § kae add Semantics) and the
  stale/expiring remedy has no shell in which it runs. Undecided: whether kae should
  log that home's account in again itself (exporting the variable as the bound form
  does) and capture it back, or name a supported way out of the isolation first; and
  whether `kae use -s` followed by `kae relogin` re-logs the intended store, which has
  not been verified.

- **Every credential copy kae keeps can be killed by another copy refreshing, and
  four kae commands do the killing** (measured 2026-08-04; the two write paths are
  **fixed** in v0.17.0, the rest is **not**). claude's refresh token rotates single-use
  ([VALIDATION.md](VALIDATION.md) owns the measurement), so of all the copies of one
  account's credential, only the one that refreshed last can still refresh. kae's
  architecture is copies with lazy sync: the account snapshot, each bound directory's
  store, the global isolated home, and every backup. The global loop closes itself
  (`recaptureActiveBeforeSwitch` harvests the live store before switching away, and
  that mechanism is now load-bearing rather than an optimisation). Nothing harvested
  *across* mechanisms until v0.17.0, and the exceptions that remain are named below
  rather than covered by that sentence.
  What the user sees, worst first. ~~**kae destroys a live login**: `kae pin` re-run,
  `kae use -i` / `kae run -i` re-materialized, and `kae unpin --purge` all write or
  delete without harvesting~~ — **fixed in v0.17.0**, see below. **Two copies are a
  time bomb**: the first refresh silently kills the others. ~~so "I used claude in the
  other worktree and this one logged out hours later" has no visible cause~~ — the
  *cause* became visible in v0.17.0: `kae doctor` reports `credential_superseded` for
  a bound directory whose copy another copy of the same account provably overtook,
  names where the newer one is, and points at the remedy that where decides
  ([CLI.md](CLI.md) § `kae doctor --json`). The bomb itself is unchanged — only one copy can refresh, and the entry
  that makes that stop being true is the SSCD split below. Nor does the check see an
  invalidation kae has no second copy of: a refresh in a directory kae does not know
  about, or in the real home under an account it is not tracking, leaves nothing to
  compare.
  ~~**`kae rollback` reports success restoring a rejected token** whenever anything
  refreshed after the backup, and `kae run -s <tool> <the active account>` writes the
  pre-child backup back over a credential the child refreshed~~ — **fixed in v0.17.0**,
  see below. **And every freshness
  surface misreports**: doctor's `credential_stale` / `credential_expiring`, `kae ls`,
  `kae status` and the switch-time warning all judge by `refreshTokenExpiresAt`, which
  invalidation does not move. That is still true of all of them; what v0.17.0 added is
  a *different* code beside them (`credential_superseded`) that reads `expiresAt`
  across copies instead, which is why it is not a band of the stale one.
  **Built in v0.17.0**, as a two-pass harvest plus a harvest in the delete sweep;
  [ADAPTERS.md](ADAPTERS.md) § Per-directory credential store is normative for the
  mechanism and the refusals, and [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § A credential that belongs to an
  account, not a directory carries the traps. Two
  things the plan above did not name, recorded because both were found by review
  *after* a version that looked complete and passed its tests: **attribution** (a
  shared store is account-agnostic, so a re-bind finds the previous account's copy
  there and filing it under the new name would be undetectable afterwards), and that
  **a chokepoint is not coverage** (the write path cannot see the store a re-bind to
  another account is moving *off*, which is why there is a pin-level pass at all; this
  said "a mode toggle or an isolated re-key" until 2026-08-08, and a toggle for one
  account moves only the sessions).
  **The two restore paths landed next, also in v0.17.0**, and they answer differently
  because what the user asked for differs. `run -s` **skips** the restore of a tool
  whose live credential the backup's copy would supersede — it put that account there
  itself, so the restore is a no-op apart from destroying the newest copy. `rollback`
  **warns and restores anyway**, naming where the newer copy is, because that decides
  the remedy (in the snapshot it survives; in the live store only the pre-rollback
  backup keeps it). [CLI.md](CLI.md) § kae run Semantics and § `kae rollback --json`
  are the contracts. The `run -s` skip applied only to claude, and was removed once
  claude's `run -s` ran its child on the managed login and copied nothing. Three things this cost, all found while building it rather than
  planned: the *ordering* comparison had to be extracted and shared (`supersedes`),
  since a third hand-written copy of the `expiresAt` cutoff is the drift this repo
  bleeds on; the switch-away recapture needed the **same** comparison, or the very next
  `kae use` launders a rolled-back copy over the snapshot that still worked — an
  invalidation `recaptureWouldDowngrade`'s usability test cannot see; and the two
  candidates for "newest" have to be compared **against each other**, or the remedy
  names a copy that is not the newest.
  One thing deliberately left where it is: the "carries no usable token" half of the
  rollback warning (this entry named it after a wording the code has not used since the
  item-5 review; `docs/CLI.md` § `kae rollback --json` is normative and was itself wrong
  about it until 2026-08-06)
  is claude-only like the rest, although the fact it reports — a rollback writing
  a dead recorded copy over a working login destroys that login — holds for **every**
  tool and needs no rotation measurement. Widening it would add a warning to five tier-2
  tools in a release about claude's rotation, so it waits; the gate to move is the
  `rotatesSingleUse` check at the top of `warnRestoringSupersededCredential`, and only
  the not-`Orderable` branch may move, never the ordering one.
  **Still open after it**, smallest first: the freshness surfaces still judge by
  `refreshTokenExpiresAt` (no offline fix exists for *them* — this is a wording and
  expectation-setting problem, not a detection one; the detectable subset, where kae
  holds a second copy to compare against, is `credential_superseded`);
  ~~**`run -s`'s own recapture goes
  through neither guard the switch-away recapture applies**~~ and ~~**the switch-away
  recapture's attribution guard has no decodability gate**~~ — **both fixed 2026-08-07**,
  and together, because the first newly depends on the second. `run -s` called
  `captureSnapshot` directly, so a child that logged in as another account filed that
  credential *and* that identity under the target account's name, and a child whose
  refresh failed filed the tombstone; it now applies `keepSnapshotIdentity` and
  `recaptureWouldDowngrade` among the switch-away recapture's guards, and no guard of its own.
  **And the prescription this entry used to carry for the second half was wrong — it is
  withdrawn, measured.** It said `keepSnapshotIdentity` should "route that comparison
  through `identityComparable` too", adding a refusal to `kae use`. Built that way, the
  only newly-refusing shape is two identity payloads that are both non-records **and
  byte-identical** — and that is the shape *kae itself* produces, because applying a
  snapshot writes its recorded identity into the live cache, so a recorded
  `/oauthAccount: null` makes both sides that same non-record. No login can leave it,
  since `/login` rewrites accountUuid/emailAddress unconditionally. So the refusal fired
  exactly where nothing had happened, and on `run -s` it **destroyed the child's
  refreshed credential** — a logout reported as success, reproduced against `bf77135`
  where the unguarded recapture had kept it. Every other combination (a record against a
  non-record, two different non-records) already refused through `identityDiffers`' byte
  fallback and was unchanged.
  What shipped instead: the gate decides the **wording, not the decision**. The refusal
  set is exactly what it was — `identityDiffers`, byte fallback included — and
  `identityComparable` only chooses between "somebody else is logged in" and "kae cannot
  read the records it would compare", so a claim kae cannot support is no longer made
  about the ordinary case where claude has cleared its cache. The general lesson is the
  one [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § When a refusal destroys instead of
  preserving already states and this entry did not apply: refusing is
  the conservative answer for the two sibling guards, which decline to *overwrite* or
  *delete*, and the destructive answer for a recapture, which declines to *preserve*.
  Porting a predicate across that asymmetry needs the caller's question re-asked.
  The reporting this leaves undone is the other entry below (a recorded identity that is
  not an account record), whose prescription — report the broken **label**, not the
  comparison — is the right home and is unaffected.
  Separately, a refusal on `run -s` was destructive even where refusing is *correct* (a
  child that really did log in as somebody else): its backup predates the child, so the
  declined copy lived only in the store the restore overwrites. It now takes a second
  backup (reason `run-unattributable`) of the post-child state and names it in the
  warning. `kae use` needed nothing — `createBackup` already runs before its recapture,
  which is the difference "the same two guards and no third" silently assumed.
  Three things worth keeping. The plan named two defects and there were **three**:
  `persistSnapshot` builds the snapshot from `plan.Identity`, which the run paths never
  set, so every `run -s` blanked the account's *recorded* login identity — a different
  field from the identity payload, found by measuring rather than by reading, and fixed by
  carrying `plan.Meta.Identity`. `docs/VALIDATION.md` case H asserted the defect's shape,
  so it flipped in the same commit as predicted. And the 2026-08-05 measurement still
  stands as the reason this mattered: `kae doctor` did report `identity_drift` afterwards,
  but its remedy was `kae use <tool> <account>`, which put the foreign credential into the
  real home — the reporting surface made it worse, so detection was never the fix.
  The restore skip above is gated on attribution so it did not compound this, and it
  reads the **backup** rather than the snapshot precisely because the snapshot may
  already be wrong by then. **A
  superseded *global* isolated home is never harvested** — `kae use -i <a>` then
  `kae use -i <b>` leaves `isolation/global/<tool>/<a>/` holding a's newest copy, and
  because there is no pin, neither the pin-level pass nor any sweep ever looks at it
  (the write-path harvest only covers the home being materialized). **Resolved for
  claude by the credential split**: a's credential is now a's own store, which the
  home switch does not touch and any later bind of a reads directly, so there is no
  second copy left to strand. It stands for a tool that cannot separate its
  credential from its home, which today is every other one; and the harvest
  writes an account snapshot under a per-directory lock that no tool lock covers, so a
  concurrent `kae add` or switch-away recapture of the same account can leave the
  snapshot holding the copy that **cannot** refresh — not merely the older of two good
  ones, since rotation makes at most one refreshable
  ([ARCHITECTURE.md](ARCHITECTURE.md) § Locking states why that is recorded rather than
  locked, and that it self-heals on the next bind of the directory that still holds the
  live copy).
  What it does **not** fix, by construction: two sessions live at once on one account
  in two stores. The refresh happens inside the tool with kae absent, so there is no
  moment to intervene; only one copy of the credential can. That is the entry below,
  and any message about this must not imply otherwise.

- ~~**One credential per account, sessions still per directory — via
  `CLAUDE_SECURESTORAGE_CONFIG_DIR`**~~ (designed and gated 2026-08-04, **built**
  in v0.17.0 — see
  [ADAPTERS.md](ADAPTERS.md) § Per-account credential store, which is normative for
  the mechanism. The design below is kept because it records *why*, and because the
  premise it rests on is an upstream measurement that has to be re-checked, not a
  decision that can be re-read from the code). The entry above keeps a *sequence* of
  directories working; it cannot make two worktrees bound to one account run at the
  same time, because each store holds its own copy and the first refresh invalidates
  the rest. Only one copy fixes that.
  The obvious form — every directory of an account sharing one store — trades away
  what the store holds besides the credential. It does not have to: claude has a
  **second** variable that moves the credential alone. `CLAUDE_SECURESTORAGE_CONFIG_DIR`
  displaces `CLAUDE_CONFIG_DIR` as the keychain service name's hash input *and* as the
  `.credentials.json` directory, while sessions, settings and the `.claude.json`
  identity keep following `CLAUDE_CONFIG_DIR`. So a bind can export a per-directory
  config dir and a per-account credential dir, and nothing that is private today
  becomes shared. Both halves are run-confirmed ([VALIDATION.md](VALIDATION.md)).
  **The premise was the gate, and it is green**: two processes with *different* config
  dirs sharing one credential store both authenticate and the shared item rotates
  once, with no tombstone — measured against a negative control (separate stores, same
  credential) that fails 1/2 in the same session, so the result discriminates. That
  was the specific fear worth measuring: a loser tombstoning the *shared* item would
  log out every directory at once.
  What makes the bet acceptable is that the failure is **observable offline**. The
  variable is undocumented, so upstream could stop honoring it — but then the
  credential lands at `sha8(CLAUDE_CONFIG_DIR)` instead of `sha8(SSCD)`, two
  separately addressable places, and kae already computes both hashes. An item
  appearing at the config-dir name *is* the signal; the write path deletes that name
  after harvesting it, so in steady state its presence means something wrote there
  since the last bind. Note what the detector actually reports — divergence to the
  config-dir side — because the common cause is not an upstream regression but a shell
  where only `CLAUDE_CONFIG_DIR` was exported. Note too that the regression's shape is
  a **loud logout, not a silent wrong account**: the config dir still points at kae's
  own store, so no other account's credential is ever reached.
  Sequencing, all measured or read rather than assumed: the write path must harvest
  before it overwrites (the entry above) *first*, or the migration's re-pin destroys
  the login it is migrating. In the same release as the split: the adapter honoring
  SSCD; the refusal in `driver()` becoming a carve-out that compares the value against
  the binding the fragment describes — **a prefix test is not enough**, since a
  mismatch that passes is the silent-wrong-account class this repo has bled on; a
  second env entry per tool (`isolationEntry` is singular today, and `rebindFragment`
  currently leaves shared-mode env lines alone, which stops being true when the
  account selects the credential dir); `dirSpecs` and `applyGlobalScope` handling two
  variables; and a **refcount** before deleting a shared item, or one directory's
  `unpin --purge` logs out its siblings. Migration is "re-run `kae pin`", with the
  doctor check naming directories whose fragment has no SSCD line yet.
  Deliberately **not** built: `SSCD=""`. It collapses a bound directory onto the
  global item, so `kae use <other>` would silently change what that directory runs
  while its fragment and identity still claim the bound account — kae breaking its own
  binding invariant. Record it as a trap, do not measure it further.
  This is claude-only by construction. codex has no equivalent variable; its item
  account comes from the **canonicalized** `CODEX_HOME`, so symlinking two homes onto
  one directory does share the item — but it shares the whole home with it (history,
  sessions, logs), which is the thing this design exists to avoid. A per-account store
  is the option there, if codex's rotation is ever measured.
  Two things the build settled that the plan above left open, recorded because the
  reasoning is not visible in the result. Globally isolated homes (`kae use -i`,
  `kae run -i`) read the account's store too — their home is already per-account, so
  leaving them out was tempting, and it would have made them the one copy the design
  forgot; that also closes the "superseded global isolated home is never harvested"
  entry below for claude, since there is no second copy left to harvest. And a bind's
  sweep no longer deletes the credential of a store it moves off: the credential is
  the account's, so only `kae unpin --purge` may take it, refcounted. What is still
  swept unchanged is the per-directory item a **pre-split** binding left behind,
  which is what makes re-running `kae pin` a migration rather than a leak.

- **The pin index can be incomplete with nothing saying so** — implemented for the
  v0.18.2 target as `pin_index_incomplete`; [CLI.md](CLI.md) § `kae doctor --json`
  owns the finding. `TestSupersededGoesSilentWhenThePinIndexCannotBeEnumerated`
  keeps the attribution refusal in place while checking that doctor reports the
  incomplete index. The shared observation lifetime is described in [ARCHITECTURE.md](ARCHITECTURE.md)
  § Caching, including the decision against command-wide memoization.

- **A mode toggle and a same-mode re-pin answer a poisoned store differently** (recorded
  2026-08-08 by a reading-type review, **not fixed, and deliberately so**). `Conflicting`
  — the refusal that still overwrites — requires the directory the operation acts for to be
  one of the readers that disagree. A same-mode re-pin satisfies that (its config dir is the
  reader); a `-s` ↔ `-i` toggle does not, because the reader is derived from the fragment
  and still names the *previous* mode's config dir while the operation acts for the new
  one. So a directory someone logged into as another account is switched back by
  `kae pin <same mode>` and kept by `kae pin -i`. Aliasing the previous-mode dir would make
  the toggle replace, and what it would replace is a live login with no snapshot anywhere;
  keeping is the answer [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Never harvest a copy
  you cannot attribute settles on, and the one the code before the reader model
  also gave (a fresh isolated config dir has no cache, so attribution refused for missing
  evidence). What would settle it properly is deciding whether `Conflicting` should
  overwrite at all when the account it names has no snapshot to fall back on — which is the
  same question the `--purge` exceptions turn on, and a wider change than this one.

- **A moved bound directory does not count as a reader, and its absence does not make the
  reader set incomplete** (recorded 2026-08-08 by a reading-type review, **not fixed**).
  `credStoreReaders` skips a pin whose recorded directory is gone and leaves `complete`
  true. For a *deleted* directory that is right and there is no alternative: `kae unpin`
  removes the fragment but never the breadcrumb, so one deleted temp worktree would
  otherwise mark the set incomplete forever and silently stop every harvest for every
  account. A directory that was **moved** is the case that pays for it — the fragment
  travelled with it and still exports the old credential store, so it is a live reader kae
  cannot read at the path it recorded, and a stale confirming reader elsewhere can license
  a harvest it would have disagreed with. What would settle it is a reader set that does
  not depend on the recorded path, or a breadcrumb that `unpin` removes so absence can
  mean incompleteness again.
  `pinChecks` still reports that the recorded path is absent, but no longer calls the
  store orphaned or recommends reclaiming it: the command cannot distinguish these two
  cases, and a moved directory's fragment may still point at that store. That removes
  the destructive advice without settling the reader-set question this entry asks.

- **Why preservation is separate from global backup**. Independent preservation
  addresses the pre-login loss without treating a bound copy as global backup state.
  [CLI.md](CLI.md) § kae preservation Semantics owns the accepted recovery and
  retention policy. The earlier failed approach remains relevant to future backup
  changes because its global-state assumptions must not be reintroduced.
  **It was built and then withdrawn before v0.17.0 shipped** (2026-08-09), and what the
  attempt measured is worth more than the entry above. The restore-landing hazard is *not*
  what stopped it: a recorded `BoundStore` field on the meta, read at one predicate, gated
  it — and gating one consumer was the first defect, because the hazard is a **class**, not
  a check. kae's backup subsystem rests on an unstated invariant, *a backup records the
  tool's global live state*, which 7 of its 13 consumers had encoded; four independent
  execution reviews each surfaced one more consumer still assuming it (an identity sweep
  that cleared the **real home's** cache, an `ActiveBefore` restore that moved the globally
  active account, a superseded-credential warning that ordered two unrelated chains, and a
  producer handing a global record to a meta marked not-global). Two of those compose into
  filing one account's token under another's name.
  One question the withdrawn attempt never settled was what a bounded preserved
  side should evict. Bounding it made an aborted `kae relogin` — a run that
  changed nothing — evict the previous run's preserved copy, and eviction is purely
  positional, so it took the *irreplaceable* copy (another account's only login) and kept
  one still live in the store. Retention has no notion that a preserved copy whose payload
  is still live is worth less.
  The replacement keeps separate original-store records, deduplicates exact captures
  and applies the user's latest-three history rule only after durable admission.
  That is an explicit retention tradeoff, not a proof that an evicted copy is invalid.
  Attribution and moved-reader questions remain separate research items above.

- **`kae relogin` declines to capture a login it watched happen when a *sibling* directory
  has drifted** (recorded 2026-08-08 by a reading-type review; **measured, and the fix it
  prescribed refused, 2026-08-16**). Two worktrees bind one account and the second one's
  identity cache names another. `kae relogin` in the first runs the tool's own login flow,
  the store now holds the fresh login — but the reader set disagrees, so the harvest
  refuses and the account snapshot keeps a copy the new login has already invalidated. The
  entry's own fix was to let the directory the flow ran in answer for a login kae itself
  performed there, as evidence of a different class from a walk of everyone's caches.
  **There is no such evidence, and that is a measurement rather than an implementation
  difficulty** — [ADAPTERS.md](ADAPTERS.md) § Per-directory credential store states what was
  measured, beside the rule it settles. A version was built and reverted after a review
  reproduced it filing a sibling's refreshed token into this account's snapshot from a flow
  that logged nobody in, which is the shape § Attribution reads a label kae may have written
  itself predicts, from the caller's side.
  Two things did land: the refusal now names the directories that disagree, so the user
  has somewhere to go ([CLI.md](CLI.md) § kae relogin Semantics), and the sibling need not
  be a worktree at all — one stale `kae use -i` home is a reader by the same walk, which
  is also why the message cannot route through `kae doctor`. What would settle the entry
  is evidence timed against the **store** rather than against a cache; nothing here
  proposes one, and the wrong version of it is cheap to build and undetectable when wrong.

- **`kae relogin`'s success line reports a login for a store somebody *else* refreshed**
  — implemented for the v0.18.2 target by reporting the observed credential capture.
  [CLI.md](CLI.md) § kae relogin Semantics owns the wording and observation gates;
  `TestReloginReportsCaptureWhenASiblingRefreshesDuringFailedFlow` covers a sibling
  refreshing the shared store during a failed login flow. Establishing which process
  changed the store would require evidence beyond those gates; this release adds no
  causal-observation interface.

- **A payload kae can neither read nor date is still overwritten by a bind, and that is
  a decision rather than an oversight** (recorded 2026-08-08, **not fixed**). The bind now
  keeps a newer copy it could not *attribute* in the account's credential store, because
  refusing there would otherwise destroy it. The sibling refusal — a payload kae cannot
  parse or date, which [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § What kae observed is not
  what the tool can do is explicit may be a working login in a shape kae has not
  been taught — deliberately kept the old behaviour: extending "keep" to it makes a
  corrupted or upstream-changed account store **unrepairable by `kae pin`**, leaving manual
  deletion of a path the warning names as the only way out. Both readings destroy
  something, which is why this is recorded rather than decided in a release fix. What would
  settle it is a way to repair without a destructive default — an explicit
  `kae pin --replace-credential`, or letting `kae relogin` own that repair — at which point
  "keep" becomes the safe default for this arm too. The warning is loud and precedes the
  write, so nothing here is silent.

- **Attribution reads a label kae may have written itself** (recorded 2026-08-08,
  **narrowed and still not fixed**). A successful bind writes the account's recorded
  identity into that directory's store, and attribution then compares the account's
  recorded identity against exactly that — so a reader whose tool has never actually run
  there confirms by construction. The second of the two candidate fixes below is the one
  that shipped (attribute from the directories currently reading the store,
  `credStoreReaders`), and it narrows this without closing it: the readers are now a set
  rather than the one directory being bound, so a directory that *has* run the tool
  disagrees and the harvest refuses — but a store all of whose readers are kae-labelled
  still confirms. Reachable: bind A to an account and never run the tool there, bind B and
  log in as somebody else, then re-bind B elsewhere; A is now the only reader, it agrees
  with kae's own label, and B's token is harvested under A's account. A **globally isolated
  home** is a strictly easier A than a bound directory: `prepareGlobalIsolatedHome` writes
  the label on every `kae use -i` / `kae run -i`, nothing ever removes such a home, and the
  reader walk reads them from disk without any liveness gate (deliberately — that source is
  what gives `kae run -i` a reader at all). One class of kae-written label **is** retracted now — a shared config dir's,
  once the bound account changes — but that is the leftover kind, and this entry is about the
  kind a *current* binding wrote, which stays.
  **The heading understates it, and the candidate fix below does not close what it
  says it closes** (measured 2026-08-08 by an independent review, both variants of the
  sequence above end to end, plus the globally-isolated one). Run A's sequence with a
  label the **tool** wrote — an honest one, naming A's own account, carrying keys kae
  never writes — and the harvest mis-files exactly the same. Provenance is not the
  property that fails: an identity cache records the last login *observed in that
  directory*, and the store it is being read as evidence about can have been rewritten
  since by somebody else. So a marker saying "the tool wrote this" would be read as
  trustworthy on precisely the run that mis-files. Whatever settles this has to make a
  reader's silence depend on **when** it last observed the store rather than on who
  wrote its cache — which is a different mechanism from the one below, and the reason
  this entry stays open rather than shrinking to an implementation task. Recorded
  because the wrong fix here is cheap to build, looks like it worked, and its failure
  is the undetectable kind. What remains of the
  first candidate fix — record whether a cache was written by kae or observed from the tool
  — is what would let `identity_drift` tell a stale label from a real one, which is worth
  having for its own sake. Do
  not "fix" it by removing the confirmation: that would make every bind keep forever.
  **The reachable sequence is more ordinary than the one written above, and the ordinary
  one is the silent one** (reproduced 2026-08-16 by probes written for it and
  not kept, each of the sequences below filing the other account's token under this
  account's name: the re-bind above, the deletion described here, and the
  globally-isolated home). The sequence above ends
  with re-binding B elsewhere, which is a kae command; but the disagreeing reader also
  leaves the set when its directory is simply **deleted**, because `credStoreReaders`
  skips a pin whose recorded directory is gone (§ A moved bound directory) — and
  removing a temp worktree is not a kae command at all. That matters for what the user
  is told, which is the difference between the two: while the disagreeing directory
  still exists, `pinIdentityChecks` reports `identity_drift` against it with a remedy;
  once it is deleted, `kae doctor` says nothing about the attribution at all, and the
  harvest that follows prints its ordinary success line. `credential_superseded` cannot
  fill the gap either, since after the harvest the snapshot and the store agree. Note
  also that the drift report is per-directory, so `kae doctor <tool>` skips it: the one
  detection window there is needs the bare form.
  What this does **not** change is the one non-everyday precondition, which is worth
  stating because it is what keeps this off a release gate: something has to have logged
  into one of those directories as a *different* account. Every other step — two
  directories reading one account, one of them going away, a later `kae pin` /
  `kae use -i` / `kae run -i` — is ordinary use.
  **An attempt to answer the *when* question was made and withdrawn** (2026-08-16), and
  it sharpens what this entry asks for. `kae relogin` compared the write time of the label
  in the directory it ran the flow in, across the flow, and let a label written while kae
  watched outweigh a sibling reader's disagreement. Two things killed it. The time belongs
  to the **file**, not to the record — claude's is a pointer into the mixed-state
  `~/.claude.json`, which any startup rewrites — and a review reproduced a sibling's token
  being filed under this account through exactly that gap. And the record's own bytes are
  no better: `/login` rewrites its three identity keys unconditionally and to the same
  values, so the ordinary relogin leaves them unchanged. The cache cannot date the store
  under either reading, which is this entry's point restated from the other end: whatever
  settles it has to time the **store**, and a marker on the cache will look like it did.

- **A leftover label across a mode round trip is read as evidence** (recorded 2026-09-30,
  unmeasured). The retraction named in **Attribution reads a label kae may have written
  itself** does not reach an account-agnostic store left over across a mode round trip
  (`-t side` → `-s main` → `-t main`, or `-s side` → `-i main` → `-s main`):
  `modeLabelStale` compares the previous binding's account, not the account whose label the
  store holds, so the leftover label is read as evidence — on the keep path only; a
  pre-existing shape to which the tree mode adds a path, recorded rather than fixed.

- **A store bound before the credential split, unbound, then re-bound after it keeps
  its pre-split item** (recorded 2026-08-07, **not fixed** — deliberately). The
  migration sweep is scoped to the store the *previous binding* pointed at
  (`credentialMovedOutOf`), and after an unpin there is no previous binding to name
  it, so a three-step history leaves the item behind. Nothing is lost: the pin-level
  pass still harvests that copy into the account snapshot, so it is a leftover secret
  rather than a lost login.
  It is deliberately not fixed by widening the sweep a third time. Two weaker rules
  were already wrong the same way — every store of a pre-split binding shares the
  "no recorded credential entry" shape, so acting on it means deleting without
  evidence that no binding reads it, and a per-directory item is precisely the thing
  that cannot be counted. The right home is the entry below: **this leftover is
  attributable**, unlike the four found on a real machine, because its hash input is
  `store.Dir` and the pin index still names that directory. So it lands in the
  reportable half of that feature, not the leave-it-alone half.

- **Per-directory keychain items outlive everything that could name them, and now
  they can be found** (measured on a real machine 2026-08-04, **not fixed**). Five
  `Claude Code-credentials-<sha8>` items were on the operator's machine. Hashing every
  path kae knows attributed four: one to a global isolated home (live), one to a
  pre-v0.8.0 `bond` store and one to a `overlays` store — both from mechanisms whose
  vocabulary was renamed away, so current kae cannot reach them at all — and the last
  two to nothing kae owns. Of those two, one had been **modified three weeks earlier**
  (so something still uses it) and one predates kae entirely. The two legacy-kae items
  were deleted by hand; the unattributable ones were deliberately left.
  That is the whole design constraint in one observation. Enumeration is now available
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Removing a per-directory credential carries
  the correction and its two caveats), so a doctor check can list
  these items, attribute each by hashing the strings kae wrote into fragments, and
  report what is left over. But **attribution failure must never authorize deletion**:
  the hash is one-way, a candidate could be the operator's own `CLAUDE_CONFIG_DIR` or
  an item synced from another machine, and deleting it destroys a login kae has no
  snapshot of. Nor may an unattributable payload be adopted into a snapshot — same
  silent-adoption defect kae already retired elsewhere. Report and name the manual
  command; that is the whole feature.
  Two prerequisites it exposes: stores in the pre-rename vocabulary are invisible to
  every current sweep, so a migration (or an explicit "these are not mine any more"
  report) is needed for them; and the attribution table should be built from the
  strings recorded in fragments rather than paths re-derived from the tree, since the
  hash is over the string kae actually exported.

- **A `run -s` backup that fails half-way now leaves payloads nothing points at**
  (recorded 2026-08-07, **not fixed**). `createBackup` writes the secret payloads first
  and the metadata last, and every other call site aborts its command when it errors. The
  refusal backup added in v0.17.0 deliberately does not — a warning and a continue, because
  failing the whole run would be worse than losing the preserved copy — so a failure
  between the first payload write and `backup.Save` leaves `backup/<id>/…` entries in the
  secret store with no metadata naming them. Nothing sweeps or reports those: `Prune` and
  `Delete` walk metadata, and `doctor`'s `secret_orphan` skips every key that is not an
  account key by construction (a backup key has no snapshot dir behind it, so it cannot be
  judged the way an account key can). Recorded rather than fixed because the leftover is a
  secret nobody reads, which is smaller than the logout the backup prevents, and because
  the fix belongs with whatever next audits "which keys can kae account for" — the same
  question the per-directory keychain-item entry above asks about items.

- **An upstream `expiresAt` format change would make every recapture decline, forever**
  (recorded 2026-08-07, **deliberately not fixed**). `orderable` requires a deadline kae can
  read, and every consumer that cannot order two copies now declines rather than guessing —
  which is right, and self-limiting only as long as the undated shape is rare. If upstream
  changed the field's type or units, *every* live copy would be undated: each `kae use` and
  `kae run -s` would refuse its recapture, the account snapshot would keep the last datable
  copy (dead after one in-tool refresh), and the live copies would accumulate in
  `run-unattributable` backups that `backup_keep` ages out. The offline signals exist — the
  refusals name the condition, and `doctor` has `upstream_version` — but nothing aggregates
  them into "kae can no longer date this tool's credentials at all", which is the finding a
  user would need. Not fixed because the trigger is a specific upstream change that has not
  happened, and a detector for it is a guess about the shape it would take; the assumption
  and how to re-measure it live in docs/VALIDATION.md's claude `expiresAt` row, which is the
  thing to check when a version bump makes this concrete.

- **A zero `expiresAt` is indistinguishable from one kae could not parse, and the adapter's
  comment claimed otherwise** (recorded 2026-08-07, **not fixed**). `EpochToTime` maps both
  `n <= 0` and a non-number to the zero time, so downstream nothing can tell claude's
  measured death certificate (`expiresAt: 0`) from a value whose type changed upstream. That
  cost nothing while both were swept; it started mattering when the per-directory sweep
  learned to keep everything it cannot judge, because a payload with a zero deadline and a
  token still in it is now retained rather than swept. The claude adapter's `Freshness`
  comment asserted that the zero was "translated here into `Revoked`" — it is not; the blank
  tokens are what set `Revoked` — and that comment is corrected, since the line it described
  is now load-bearing. Representing numeric zero separately requires an accepted consumer of the
  distinction before changing `freshness.Info`. Revocation and deletion remain a
  separate decision requiring tool-specific evidence; a numeric non-positive
  deadline alone is not permission to sweep. The synthetic control
  `TestClaudeFreshnessDeadlineUncertaintyDoesNotRevokeTokens` retains that boundary.

- **Rotation is measured for claude only** (recorded 2026-08-04). codex, cursor,
  copilot, opencode and agy have not been measured, so none of the copy-safety work
  above may be ported to them: "the newest copy" is unknowable without it, and
  declaring a rule kae cannot measure is the defect the refusals elsewhere exist to
  prevent. **A measurement is necessary and not sufficient**: the harvest attributes a
  copy through an identity-only artifact, so a tool that declares none (codex today)
  would carry a harvest that can never fire — adding one to `rotatesSingleUse` means
  measuring its rotation *and* giving it an identity artifact, which
  `TestHarvestIsDeclaredForMeasuredToolsOnly` refuses to let drift apart. codex's *file* store is the first one worth measuring, because unlike its
  keyring store it is already copied into bound directories and isolated homes today.
  Also unmeasured, and cheap to fold in: whether a fresh login revokes the previous
  login's chain, which is what decides whether `expiresAt` can order copies **across**
  logins rather than only within one.

  **codex source reading, not a measurement** (openai/codex `main` at 193632d and
  tag `rust-v0.159.0`, `codex-rs/login/src/auth/manager.rs`, identical constants
  and messages in both, line numbers from `main`; read 2026-09-30; codex was not
  run). It shows a refresh response can replace the refresh token
  (`RefreshResponse.refresh_token`, 1709-1714; `persist_tokens`, 1598-1621) and
  that the server error `refresh_token_reused` is surfaced as "your refresh
  token was already used" (207, 1687, 1701), so a copy holding a superseded
  refresh token is expected to fail. Before refreshing, codex re-reads the
  auth file and, when it changed for the same account, adopts it and skips the
  network refresh (2848-2885, "Skipping token refresh because auth changed after
  guarded reload", 2871), so processes sharing one file tolerate each other and
  separate copies, whose files never change, do not; there is no cross-process
  lock, only a per-process semaphore. A refresh is due when the access token's
  `exp` is within 5 minutes (`should_refresh_proactively`, 3004-3026; 204), or,
  only when `exp` cannot be parsed, when `last_refresh` is over 8 days old (203),
  and it is checked when a request needs the token, not on a timer, so
  `last_refresh` alone does not predict a refresh. OpenAI's CI guidance
  (https://learn.chatgpt.com/docs/auth/ci-cd-auth, read 2026-09-30) advises not
  sharing one file across concurrent jobs or machines.
  **Still to measure before codex joins `rotatesSingleUse`**, with a throwaway
  login and scratch `CODEX_HOME` copies: whether the old refresh token is
  rejected immediately or within a grace window, whether presenting it revokes
  the newer copy too (the cascade), whether a fresh login or logout revokes the
  previous chain, and the access token's lifetime (`exp` minus `iat`).
  [ACCEPTANCE.md](ACCEPTANCE.md) § Fifth part: an old-account process refreshing its
  token measured codex's client against a mock token endpoint, so it settles none of
  these server-side questions.

- **A codex process left on the previous account, when both accounts share one
  workspace** (not scheduled). The [Codex 0.171.0 fixture](ACCEPTANCE.md#shared-codex-refresh-across-a-switch-2026-11-22)
  covers refresh after a switch and a delayed response crossing it. The target's
  credential bytes survive both in the standalone fixture. A refresh requested
  after the switch can change the old server's reported user and the bearer
  used by a later turn on its existing thread within the same workspace.
  Keep a model request already in flight separate from the server's account
  report. Live authenticated turns, managed daemon replacement and
  older versions with a mixed login follow the existing
  [resident-process contract](ADAPTERS.md#resident-processes).

- **A recorded identity that is not an account record silently disables attribution
  for that account** — implemented for the v0.18.2 target as
  `identity_record_invalid`; [CLI.md](CLI.md) § `kae doctor --json` owns the finding.
  Attribution still requires an account record. The diagnostic belongs to the
  snapshot, including when inactive, rather than to each bound store that carries
  its unusable identity.

- **`kae account rename` leaves `state.synced` and the global fragment on the old
  name** (measured 2026-08-16, **shipped in v0.18.0**).
  Before the fix, rename updated `state.Active` and the profile references and harvested
  the credential, but never touched `st.Synced` or re-ran `regenGlobalFragment`. After
  `kae use -i <tool> <old>` then a rename, the
  kae-owned global fragment kept exporting `isolation/global/<tool>/<old>` and
  `credstore/<tool>/<old>` — an account no longer captured — so a refresh the tool
  performed afterwards landed in a store nothing would harvest.
  `TestAccountRenameHarvestsWhatAGloballyIsolatedHomeReads` asserted the snapshot and
  deliberately stopped short of this. The settled contract is **fail closed rather than
  migrate paths live**: if any `st.Synced[tool]` selects `<old>`, reject with
  `unsafe_refused` before the first rename mutation. Tell the user to stop every process
  using the old isolated home, run `kae use -s <tool> <old>` to return that tool to shared
  mode, then retry the rename. The shared switch does not harvest the isolated store, but
  it leaves the old home and credential store in place; for claude — currently the only
  tool with rotating credential harvest enabled — the retried rename's existing
  disk-reader harvest captures that copy before changing the account.
  The check and rename commit are interlocked with the `kae use -i` operation and with the
  full lifetime of `kae run -i`. Checking `state.synced` under a separate lock
  lifetime leaves a race that can recreate the old-name fragment, while `run -i` never
  records `state.synced` and can refresh the old store until its child exits. A dedicated
  per-tool isolation-path reader/writer lock preserves concurrent isolated runs; reusing
  the existing exclusive tool lock would unnecessarily serialize unrelated shared
  switches or two `run -i` calls.
  Pointing the fragment at `<new>` instead is not the small fix it appears to be: it also
  requires moving the isolated home and re-keying the credential store while processes may
  still hold the old paths. That migration remains a separate product decision; do not
  smuggle it into the refusal implementation. The old home, session files, and keychain
  item remain recoverable after rename. Remapping `st.Synced` alone is still wrong,
  because it would point the fragment at a home that does not exist.
  **Before the fix, for claude this lost a login rather than leaving a leftover, and the
  wording above
  ("a store nothing will harvest") is too mild for it** (measured 2026-08-16). The
  rename did harvest the copy that was live at the time, into the snapshot under the
  new name. What happened next was the rotation row: the tool kept running against the
  fragment's old-name store, refreshed there, and that refresh invalidated the copy the
  rename had preserved. So the snapshot under the new name held a credential that could
  no longer refresh, and the copy that could was in a store no kae command named any more —
  `credStoreRefs` counted `st.Synced`, so even `kae unpin --purge` kept it, and nothing
  offered it back. The user saw nothing until the next `kae use -i` / `kae run -i` /
  `kae pin` materialized the snapshot, at which point claude asked for a login: the
  symptom [ACCEPTANCE.md](ACCEPTANCE.md) § Credential-expiry observation — does
  `refreshTokenExpiresAt` predict the login's death? asks to be read before logging back
  in. Two asymmetries made it quiet. `warnPinnedAccountGone` matched directories that
  had a fragment, and a globally isolated home had none, so the pinned case warned on
  exactly this and the `-i` case did not. And `kae doctor` did not read `st.Synced`,
  while `kae status` printed it — so in the defective sequence `status` named an account
  `kae ls` did not have, and nothing called that a finding.
  Scope: `isolationEnvVar` covers claude and codex, and codex takes the
  `!rotatesSingleUse` early return in the rename harvest, so the lost-login half was
  claude's and the leftover half was everyone's. The refusal therefore applies to the
  shared `state.synced` condition rather than to a tool-specific rotation rule.

- **`kae account rm` can remove an account while an isolated process still uses its
  path** (measured from the command and lock paths 2026-09-04, **shipped in v0.18.0**).
  Before the fix, `buildAccountRm` refused only when
  `state.active[tool]` named the account (unless `--force`), then took the ordinary tool
  and config locks. It neither checked `state.synced` nor took the
  `isolation-<tool>` lifecycle lock. `kae use -i` can select an account different from
  `state.active`, and `kae run -i` records no `state.synced` entry at all; the latter
  holds only the shared lifecycle lock while its child runs. Therefore the old
  `account rm` could delete the snapshot and its secret-backend refs while the global fragment or a child
  still names the account-derived home and credential store. A later refresh can leave
  the only usable copy under a name kae no longer captures, while the persistent fragment
  can keep exporting that removed name.
  This is not the rename fix repeated. Rename has a destination and can harvest into the
  old snapshot before its copy stage carries that credential forward; `account rm` has no
  destination, and [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Never harvest a copy you
  cannot attribute explicitly forbids preserving by recreating the account being removed.
  The v0.18.0 fix takes the exclusive `isolation-<tool>` lifecycle lock outside the
  existing tool, config and state locks. When removal races a `run -i` child or `use -i`
  mutation, the command that arrives second returns `lock_busy` (exit `4`) without
  changing anything. Once the locks are held, removal re-reads the account and refuses
  both a target named by `state.synced` and any mismatch between that state and the
  generated global fragment with `unsafe_refused` (exit `10`). Neither refusal is
  bypassed by `--force`: its existing meaning remains limited to removing the active
  account and clearing `state.active`.
  The remedy for a globally isolated target is to stop its isolated processes and
  activated terminals, return it to shared mode with `kae use -s`, and retry.
  Removal does not harvest, delete or move a retained global-isolation home, credential
  store or path-derived keychain item; it deletes only the captured snapshot and its
  secret refs after those guards pass. `--dry-run` performs the state/fragment preflight
  and writes nothing, but does not acquire a lifecycle lock or claim that a later real run
  will find it free. These boundaries are the implementation contract, not a description
  of the code before the fix lands.

- **An account lifecycle command must not trust a recorded `SecretRef` as an
  address** (recorded 2026-07-31, closed in v0.18.1). `kae account rm` and
  `kae account rename` derive the only valid ref for every artifact from the command's
  canonical tool/account and the artifact map key, then require the recorded value to
  equal it. A foreign or malformed ref is `unsafe_refused` before secret-backend,
  config or state mutation. Real runs repeat the check on the snapshot re-read after
  taking the lifecycle, tool and config locks; the earlier check supplies the same
  refusal to dry-run and the common error path. This closes the case reachable by
  hand-copying an account directory, where the copied metadata used to redirect
  deletion into the source account's payload.
  `TestAccountMutationsRefuseInconsistentSecretRefsBeforeMutation` and
  `TestAccountMutationsRecheckSecretRefsAfterTakingLocks` keep the refusal and its
  no-mutation boundary; the paired `AcceptsConsistentSecretRefs` tests keep the normal
  remove and copy-then-delete paths live.

- **`applySnapshot`'s refusals could be raised one step earlier, in
  `loadPlansWithSnapshots`** (recorded 2026-07-31, deliberately not done). Both
  refusals — a snapshot missing an artifact today's adapter declares
  (`!ok && !sp.IdentityOnly`) and `checkPayloadShape` — need only `plan.Specs` and
  `plan.Meta`, which `loadPlansWithSnapshots` already has, so a profile switch could
  fail before it takes a backup, runs `recaptureActiveBeforeSwitch`, and applies the
  first tool of several.
  Not done because the defect that motivates it is already closed: every refusal is
  raised before the *first live write* of its own tool, and a multi-tool switch that
  refuses on tool two restores tool one from the backup it just took. What is left to
  win is a wasted backup entry, and the cost of winning it is that `applySnapshot`
  stops being safe to call on its own — it would rely on an unenforced ordering
  invariant with every caller, and the refusals would no longer sit next to the
  writes they protect. **Whichever way this is taken, do not copy the tolerance rule
  into both layers**: two copies of `!ok && !sp.IdentityOnly` is how the identity-only
  case drifts apart. Move it, or leave it.

- **`run -i` inside a `pin -i` directory keeps a second credential copy**
  (recorded 2026-07-31, deliberately not fixed). The two mechanisms own separate
  stores by design — `isolation/global/<tool>/<account>` for global isolation and
  `isolation/<pin-id>/<tool>/isolated/<account>/config` for the directory's — so
  asking for `run -i` inside a bound directory materializes both, and they never
  sync. Coupling them would tie two deliberately independent mechanisms together
  for a combination that is a mistake to begin with (`kae run` with no `-i` uses
  the directory's binding, which is what the user wants there). If it turns out to
  bite in practice, the answer is a warning at `run -i` inside a bound directory,
  not synchronization.

- **`PinID` does not resolve symlinks, and changing that needs a migration**
  (recorded 2026-07-31, deliberately not fixed). `paths.PinID` hashes
  `filepath.Abs` only, so two path aliases for one directory — a symlinked
  project dir, `/tmp` on macOS — are two pins. In practice they still share one
  store, because the fragment that selects it lives *in* the directory; the split
  only appears when `kae pin` is re-run through the other alias, which orphans
  the first store, and `kae unpin --purge` through that alias then sweeps nothing.
  Canonicalizing would fix that but re-key the store of **every** user whose path
  contains a symlink, moving their sessions and per-directory credential and
  stranding the old keychain items (which are named by the old path). So the
  prerequisite is a migration: at pin time, detect a store under the unresolved id
  with no resolved counterpart, sweep its items *before* renaming the directory,
  and say so. Note that codex parity is **not** a reason to hurry — `codex.storeKey`
  already resolves symlinks itself, so kae's keyring account matches whatever shape
  `PinID` takes. `doctor`'s `pin_stale` now makes an absent recorded path visible,
  while deliberately not calling its store orphaned because the directory may have
  moved. **Worktrees add nothing to this** (checked
  2026-08-04): a linked worktree is an ordinary directory with its own real path, so
  it gets its own pin-id by the same rule as any other directory, and the only way a
  worktree meets this entry is the way any directory does — by being reached through
  a path alias. Deleting a worktree is the "bound directory is gone" case, which the
  breadcrumb plus `pin_stale` already report.

- **A directory-scoped keychain item keeps a stale account attribute** — closed;
  `TestKeychainKindRoundTrip` guards the adapter-resolved account taking precedence
  over a stale live item's account in `ApplyLive`. Before scheduling this again,
  read that test: the old prescription to change the write precedence describes
  the behavior it already guards. The publication boundary can be checked with
  `git tag --contains 4dbbdac`: the local tags checked on 2026-09-05 include
  v0.14.0 through v0.18.1.
- **codex's keyring store is not yet isolated per directory** — a *capability gap*
  now, not an upstream limitation. codex scopes the `Codex Auth` item by an account
  derived from the canonical `CODEX_HOME` (see [ADAPTERS.md](ADAPTERS.md)), so a
  bound directory could have its own item; kae warns and writes nothing because the
  end-to-end path is unverified. Three things it needs, in order:
  1. ~~**Confirm the paths agree.**~~ **Done** (2026-07-30). Measured with the
     login-free procedure in [VALIDATION.md](VALIDATION.md) against a bond-dir-shaped
     `CODEX_HOME` reached through a symlink: codex created the item under the account
     derived from the **resolved** path (the raw-path account was absent), matching
     `storeKey`. Expected values computed outside kae; cleaned up with `codex logout`.
  2. ~~**Fix what the flag measures.**~~ **Done** (2026-07-30). The field is now
     `Spec.KeychainDirBindable` and its parity guard derives the truth from the whole
     item identity (`Target` + `KeychainAccount`), so an adapter that binds by
     account can declare it honestly — under the old Target-only derivation, doing so
     **failed** the guard. Fixing it exposed a second defect: the guard had never
     examined codex at all, because its probe directories held no `config.toml` and
     the store therefore defaulted to `file`. It now selects the keyring store
     explicitly and fails when a tool with an isolation variable yields no keychain
     spec. codex is carried as a named exception (`bindableNotYetDeclared`) pending
     the capability check below. It is not pending step 3, which has shipped;
     [ACCEPTANCE.md](ACCEPTANCE.md) § Optional account-combination checks owns the
     check's release classification.
  3. ~~**Own the item's lifecycle.**~~ **Done** (2026-07-30). A `pin -s` ↔ `pin -i`
     toggle and an isolated re-bind now sweep the keychain item of the store they
     supersede, and `kae unpin --purge` sweeps the current ones (plain `unpin` still
     keeps everything, so a re-pin restores the directory). The sweep covers a keychain
     item where the adapter declares it bindable — so it starts covering codex the
     moment the capability is declared, with no further work — and, since v0.17.0, a
     file credential that is no longer the copy its own store reads
     (`removeDirCredential` is normative). It also closed the same gap for claude, which had been creating
     per-directory items since v0.12.0 with nothing removing them.
  What is left is neither of those: the pin round-trip is the optional real-machine
  capability check in [ACCEPTANCE.md](ACCEPTANCE.md)
  § Optional account-combination checks, and it has never been run. Declaring
  the capability (dropping codex from `bindableNotYetDeclared`) is what that result
  unblocks. Until it passes a bound directory has no codex login until you log in
  inside it.
- **Does a codex session in a `pin -s` directory reach the global managed daemon?**
  (recorded 2026-10-06, not measured). codex's daemon socket lives under
  `CODEX_HOME` ([ADAPTERS.md](ADAPTERS.md) § Resident processes), and `use -i`,
  `run -i` and `pin -i` homes each have their own. A shared bind's codex home is built
  from symlinks into the real home, so if `app-server-control` is among them, a
  session in a `pin -s` directory talks to the global daemon and runs the global
  account rather than the bound one. Whether it does depends first on whether a codex
  session uses the managed daemon at all, which § Current work order's acceptance
  answers. `kae run -s` is a different case: it applies the account to the real home
  in place, so its child already runs under the real `CODEX_HOME` and the global
  daemon's socket. It writes the real codex home but is outside the resident-process
  reconcile by the operator's decision ([CLI.md](CLI.md) § kae use Semantics).
  Done when a measurement in a scratch codex home records which socket a session in
  a `pin -s` directory connects to and which account it runs. If it reaches the
  global daemon, the decision of what kae does about it (deny the link in the shared
  bind, warn, or accept) becomes its own entry.
- **A tool that resolves its store from live state is modelled per artifact, not as
  a set.** codex's `auto` is the only such artifact today (the adapter probes and
  returns one spec), and the restore path reconciles a backup record against it.
  What would justify a deeper model — `Spec` carrying an ordered list of stores, the
  primitives resolving at write time, and `restoreSpec`/`refreshPlan` both going
  away — is a *second* liveness-resolved store: a third codex store, or any tool
  that migrates its own credential. Note the reconciliation would not fully
  disappear even then: "an absent record must never delete the store the tool moved
  to" and the whole-document-vs-pointer refusal are properties of the payload.
- **claude's OAuth build suffix: the environment half is refused, the build half is
  undetectable.** The suffix sits in both store names — keychain service
  `Claude Code<suffix>-credentials[-<sha8>]` and identity file
  `.claude<suffix>.json` — and kae hard-codes the production spelling (empty
  suffix). *(2026-07-30)* The one source the environment exposes,
  `CLAUDE_CODE_CUSTOM_OAUTH_URL`, now makes the adapter report claude unsupported
  instead of reading and writing the wrong item. What remains is the build channel
  (`-local-oauth`, `-staging-oauth`): a released binary hard-codes it to production
  and **nothing in the environment reveals it**, so a locally built or staging
  claude is still switched against the wrong names silently. Closing it means
  fingerprinting the binary (the channel function is a `return"prod"` in the
  bundle) — the same offset-read the assumption row records — or asking the user.
  Measured on 2.1.220 (docs/VALIDATION.md).
- ~~**A re-bind leaves the previous account's per-directory keychain item**~~
  *(fixed 2026-07-30)*: it does not any more. The record of "which dirs were
  previously bound" that this was waiting on turned out to be unnecessary for the
  cases that matter: every command that supersedes a store is standing *in* the
  bound directory, so walking `isolation/<pinID>` — computed from its own cwd —
  finds the stores, and anything the new binding does not point at is stale by
  definition. The store directory still stays (it holds sessions and settings a
  re-pin restores); what is removed is the credential, which for a keychain store is
  the invisible half and since v0.17.0 can also be a file the store no longer reads
  ([CLI.md](CLI.md) § kae pin, `removeDirCredential` for the rule). What an index would
  still add is the *other* direction —
  reaching a bound directory from outside it — which **landed on 2026-07-31** as a
  breadcrumb inside each store (`isolation/<pin-id>/dir`), so `kae account rm` /
  `rename` / `kae profile rm` now name the directories they invalidate and
  `kae doctor`'s `pin_stale` reports a bound directory that is gone. The keychain
  items of a *deleted* bound directory are still unreachable — they are named by
  the path that no longer exists — so the store can be removed but its items
  cannot; `kae unpin --purge` before deleting a directory is the way to avoid it.
- **Bound directories never refresh their snapshot** *(detection shipped; the
  recapture is deliberately still open)*: a bound directory's tool refreshes its own
  token in place, so kae's snapshot for that account ages and the directory's own
  copy ages independently of it.
  `kae doctor` **reports** a bound directory whose credential is stale or within the
  lead time (`credential_stale` / `credential_expiring`, message `bound to <dir>`),
  and since v0.17.0 one that a newer copy of the same account overtook
  (`credential_superseded`); see [CLI.md](CLI.md) "Bound-directory credentials".
  The remedy for all three is `cd <dir> && kae relogin <tool>`.
  **What is closed and what is not.** The premise this entry rested on — that
  recapture "has no non-arbitrary definition" because nothing says which of several
  bound stores the single snapshot should take — was answered in v0.17.0 by ordering
  on `expiresAt` (`supersedes`, guarded by `orderable` and by attribution): of all
  copies of one account's credential under single-use rotation, at most one can still
  refresh, so "the newest" is the answer rather than a preference. The harvest applies
  it wherever a copy is about to be destroyed, and `kae relogin` applies it for the
  directory the user is standing in, which is the case with a person present to say
  which store is authoritative.
  A switch now reads its target account's own credential store, one store per account
  since the per-account store, and harvests a later login from it; neither `kae use`
  nor a claude `kae run -s` copies the snapshot to the global login ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking
  the switch target's account store). What stays open is a bound directory whose
  credential still lives in its own per-directory store (`credential_unsplit`): a
  switch does not read those, because that would be a `security` call per such
  directory. Re-running `kae pin` there moves it to the account's store.
- **TUI**: an interactive mode (profiles/accounts browser, pin status,
  config maintenance) on top of the stable JSON surface, so daily
  switching does not require remembering flags. Candidate once the
  v0.5.0 command system has settled.
- **Remote share-list definitions (ship)**: implement the v0.6.0 design if
  it holds — published defaults for the overlay share list, explicit
  fetch, diff-before-adopt, hard-coded auth denylist.
- **Codex keyring driver** *(shipped v0.8.3; item contract corrected 2026-07-30)*:
  `cli_auth_credentials_store = "keyring"` switches this codex home's `Codex Auth`
  item, identified by service **and** the account codex derives from `CODEX_HOME`
  (see [ADAPTERS.md](ADAPTERS.md)). The optional two-account real-keychain check
  remains unrun, and also covers "a second `CODEX_HOME`'s login survives a switch".
- **cursor off macOS is unblocked but unimplemented** (out of scope for now,
  PRODUCT § Tool Tiers; kept as a description of the platform gap): the adapter refuses
  non-darwin because the storage was undocumented. It no longer is — cursor-agent
  picks its store by platform alone (keychain on darwin, a file everywhere else,
  with no fallback either way) and writes one JSON object
  `{accessToken, refreshToken, apiKey, bedrockCredentials}` to
  `${XDG_CONFIG_HOME:-~/.config}/cursor/auth.json` on Linux (`%APPDATA%/Cursor/`
  on Windows, mode 0600, dir 0700). A Linux driver is therefore three artifacts
  under one `KindJSONPointer` file (`/accessToken`, `/refreshToken`, `/apiKey`) so
  `bedrockCredentials` survives, mirroring the keychain set. What is missing is a
  Linux box to verify it on: the paths come from reading the installed macOS
  bundle's platform switch, and the file store has never been exercised
  ([ADAPTERS.md](ADAPTERS.md) records the layout).
- **`kae env export --dotenv --reveal`** *(deferred — no current use)*:
  explicit-flag value export for CI bootstrapping (today values are
  injection-only by design). Considered for v0.8.6 but dropped: CI does not use
  kae, so there is no consumer for a value-reveal path. Revisit only if a
  kae-driven CI flow emerges.
- **Opening Claude.app per account** *(deferred — not needed now, operator decision
  2026-12-19)*: launching Claude.app with a per-account data directory, the way kae
  opens the ChatGPT apps (unverified whether Claude.app accepts one). Observed
  2026-12-19 on Claude.app 19.39161.4: its login lives in the app's Chromium cookie store,
  encrypted with its `Claude Safe Storage` keychain key, apart from Claude Code's OAuth
  item, so kae could not reuse a saved login and each account would need its own
  in-app sign-in; judged moderate effort. Revisit if keeping several Claude.app
  accounts open becomes a need.
- **Copilot's plain-text token store is unmodelled** (recorded 2026-12-19).
  Copilot 1.0.129's login help text says it stores the token in a plain-text config
  file under `~/.copilot/` instead of the credential store when the
  `storeTokenPlaintext` setting is true, or when the credential store is unusable and
  the user agrees; kae repoints only `/lastLoggedInUser` and assumes the token is
  the per-account keychain item
  ([VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions, copilot).
  Detection is done (2026-12-19): `kae doctor` and a copilot switch warn, without a
  login, when copilot may keep its token in plain text ([ADAPTERS.md](ADAPTERS.md) § Plain-text token store). Still open, and done
  when a login-backed measurement records where the token goes on both paths and the
  copilot adapter follows it, refuses it, or records why the warning is enough.

## Command-system expansion

Daily-use ergonomics, designed together as mise-style verbs so the surface
stays coherent rather than accreting ad hoc. Most of what is left is the
completion surface those verbs are reached through, and two unbuilt candidates:

- ~~**`kae env` and `kae backup` have no completion case**~~ (found 2026-08-06 while
  wiring `kae relogin`'s, **fixed in v0.17.0**). Both are subcommand groups —
  `env set|unset|list`, `backup list` — and neither appeared in `subcommandVerbs` nor
  in the `case` blocks of the three generated scripts, so `kae env <TAB>` and
  `kae backup <TAB>` offered nothing at the first positional: the same defect class
  the v0.10.0 companion gap was, past the guard that exists precisely to catch it,
  because that guard iterates its own table rather than the router and a group
  missing from *both* is invisible to it.
  Both now have a case in all three scripts and an entry in `subcommandVerbs`, and
  the second half of the fix is the guard the entry asked for: `positionalCommands`
  classifies **every** command in `completionCommands` as taking a positional or not,
  and `TestEveryPositionalCommandCompletes` requires a branch for each one that does
  — a branch that emits candidates, since a case label in front of an empty body is
  the same dead end — and, from the other side, no branch for one that does not, so
  a stale classification is loud rather than quietly weakening the first half. Being
  keyed by `completionCommands` is what makes it a guard rather than a second opt-in
  table. Review of the fix turned up two more holes of the same family and closed
  them: `kae mise` had a case but no `subcommandVerbs` entry, so its sub-verb was
  asserted nowhere; and the whole of `env`'s new routing could be deleted with every
  test green, because the constructs it uses (`accounts "${pos[1]}"` and friends)
  recur in other branches and were matched against the whole script —
  `TestCompletionPositionalRouting` now asserts each one inside the branch that owns
  it.
  What it still does not see, because nothing machine-checks either list against
  `Root()`: a command dropped from `completionCommands` and the classification
  together. Until a test closes *that* by dispatching each command through
  `root(args, testNewApp)`, whose runner refuses the credential and desktop
  programs, a verb with no sub-verbs keeps its own test naming it literally
  (`TestCompletionScriptsCompleteRelogin`).

- **The completion scripts are hand-written text, so the tests parse them back**
  (raised 2026-08-07 by review of the entry above, **not started** — advisory, not
  a defect). `completion.go` holds three hand-maintained scripts whose `case`
  blocks encode the same routing three times in three array conventions, and the
  guards therefore reconstruct label→branch from the generated text
  (`completionCaseBlocks`). Holding the per-command spec as data and rendering
  each shell from it would let the guards read the spec instead of re-parsing the
  output, and would make a new command one entry rather than three edits. The
  cost is why it has not been done: rewriting all three generators is an order of
  magnitude more than the change that raised it, and their current output has
  real-machine acceptance behind it. Worth doing when the next command lands or a
  fourth shell is added — not on its own.
- **Global mise tasks**: `kae mise init` writes the `ai-switch` / `ai-switch-tool`
  tasks (and their dynamic completion) into the project's `.mise.toml` only, so
  they exist where the tasks live. A `--global` option emitting them into the
  global mise config (`~/.config/mise/config.toml` or `~/.config/mise/tasks/`)
  would make `mise run ai-switch <TAB>` available in every directory. Scope
  addition; design before implementing.

## Platform coverage

- **Windows**: `%APPDATA%` layout, Credential Manager secret backend, lock
  implementation, `%USERPROFILE%\.claude` file-patch driver.

## Tier-2 tools — described, not queued

Everything in this section concerns copilot, agy and opencode (both outside the tiers
while their switching is stopped) or (out of scope for now) cursor, which are or were **tier 2** ([PRODUCT.md](PRODUCT.md) § Tool Tiers): kae commits to global credential
switching for them and to nothing more. These entries are therefore *descriptions
of those tools*, kept so a future session recognizes a symptom rather than
rediscovering it — not work queued against kae. Each says what would make it
matter, and none of them relaxes a guard in the meantime: an unmeasured store gets
a warning, never a guessed artifact.

Promotion out of tier 2 needs all three of: a measured home-isolation env var, the
tool's full credential set enumerated, and a real-machine round trip. Only copilot
is anywhere near that, and only by demand.

- **copilot isolation** (possible, deliberately not built): `COPILOT_HOME` is a
  verified config-dir variable (re-verified on 1.0.79, 2026-08-17), so copilot
  could join claude and codex in `isolationEnvVar` and become `use -i` /
  `pin -i`-capable. Reading the
  variable was not enough on its own: the per-account keychain items coexist and
  are never switched, so what a second home actually changes — and whether
  copilot's own hidden `--config-dir` can defeat it, which nothing in the
  environment reveals — has to be established first. **Demand-gated**: build it
  when someone needs a per-directory copilot account, not for parity.
- **agy switching is stopped** (2026-12-19): agy 1.5.x mirrors and heals its token
  between the keychain item and a fallback file (`composite_token_storage`;
  [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions records the 1.5.32
  facts), so a keychain-only switch can be reverted from a stale file. The adapter
  refuses the tool as unsupported on every platform; the keychain and file code it
  replaced is in git history before this change. **Done when** agy's 1.5.x
  keychain/file sync is measured on a real install (needs a real login and a keychain
  approval: which store wins after a keychain-only write, whether the heal reverts it,
  the fallback file's path and format) and switching is re-enabled; the VALIDATION
  rows for agy are re-run then. The two entries below describe the pre-stop
  state and stay as the starting point for that measurement.
- **agy's file store on macOS** (recorded gap, 2026-07-31; re-read on 1.1.23,
  2026-09-04): agy skips the keychain under ssh/wsl/container/dbus detection, on a
  keyring timeout, on any keyring failure, and — new since 1.0.10 — for a window
  after a timeout it *persists*, so the file store is reachable on macOS too and a
  bypass can outlive one run. The fallback file's path is still not derivable from
  the binary, so kae warns instead of switching it ([ADAPTERS.md](ADAPTERS.md),
  [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions owns the
  measurement). Blocked on a way to make agy write a token without a real login: it
  has no kae-drivable login. **The `security` PATH shim is not that way**, which
  this entry claimed it was; the derivation lives once, in
  [measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md)
  § Does a `PATH` shim reach this tool? — agy is the tier floor and this is the
  reason.
- **agy home isolation**: no stable home/config env var is known, so the isolation
  modes refuse it. Revisit only if upstream ships one *and* the file-store gap
  above is closed — a redirected home whose fallback store kae cannot find would
  isolate nothing while reporting success.
- **opencode switching is stopped** (2026-12-19): OpenCode 2.5.1 moved its
  credentials from `auth.json` into the `credential` table of `opencode.db`
  (through 1.18.5 `auth.json` was the live store and the table a dormant
  one-shot import), so the pointer patch no longer matches upstream. The adapter
  refuses the tool as unsupported on every platform; the file patch it replaced
  is in git history before this change. Two separate conditions, each closing
  only its half:
  - **Switching returns** when the 2.5.x credential table has been measured on a
    real install (which row is the live credential, how a login and a logout
    write it, whether a running opencode rereads it) and the VALIDATION rows for
    opencode are re-run against it. Until then no store is declared for it.
  - **Usage display for OpenCode** is not built (operator decision, 2026-12-19:
    not now). Investigated: `opencode stats` gives local cost history only, and
    usage limits exist only behind an experimental Console/Go/Zen endpoint. Done
    when the operator asks for OpenCode usage display (Go/Zen plans only, moderate
    size); it does not depend on the first condition.
- **cursor and Grok Build are out of scope** (operator decision, 2026-12-19; see
  [PRODUCT.md](PRODUCT.md) § Tool Tiers). Done when the operator decides to
  re-add cursor and/or Grok Build. Measured reasons: Cursor became Grok Build on
  2026-11-30; cursor-agent 2026.12.15 added a DPoP key that may be hardware-backed
  (not exportable) and refresh-token rotation, so restoring a saved login no
  longer holds; the `grok` CLI keeps an xAI account in `~/.grok/auth.json` and
  would be a separate tool. cursor was not re-verified. The CLI adapter stays,
  unmaintained; the Desktop app hides cursor.
- **cursor off macOS** is unblocked but unimplemented; see the entry under
  Hardening backlog for the Linux layout.

## Exploratory

- richer TTY (routed review surface) if daily use shows the need
- `kae shell init` convenience wrappers
- list and filter every tool project directory on the machine (every `.claude/`,
  not only those around the current directory)

## Delete the prose that is not load-bearing

**A standing criterion, not owed work.** The pass ran in two stages: the docs and the
scripts, then RELEASE.md's shipped-release entries together with the citations into
them. What is left is the criterion. The measurements that motivated it are in the
commit that filed this entry and are deliberately not repeated, since a reading taken
on a later tree answers a different question.

**Keep** what a wrong sentence costs a credential or a user: `docs/ADAPTERS.md`'s
allowlists, `docs/CREDENTIAL-RULES.md`, `docs/CLI.md`'s contract, `AGENTS.md`'s safety
rules, a trap in neither the code nor git log, and **anything a program parses or
executes** — `git grep ReadFile -- '*.go' | grep docs`, plus `docs/VALIDATION.md`'s
fenced blocks, which `scripts/smoke-run.sh` runs: emptying one exits 2, *thinning* one
passes green with fewer assertions.

**Delete** the rest rather than declaring it best-effort: rationale narration,
epistemology in script headers, and measurement stories about **this repository's own
history** — not the upstream ones in [VALIDATION.md](VALIDATION.md) § Upstream
Behaviour Assumptions, which are the re-verification instrument and are not in git log.
The workable form of that: a sentence goes when it reports
what a past session did or found **and** the reason, rule or trap around it still stands
without it. A rule stays; the round that produced it does not.

**A citation is prose with a consumer, and this kind has no guard at all.** The
release-entry stage was mostly a change to `internal/`, and the two greps that sized
it were both keyed on the filename — the incomplete form
[AGENTS.md](../AGENTS.md) already names, and here the larger half was a bare
`§<letter>`, which carries no filename to key on. What that rule does not cover,
because it is written for renaming a section rather than deleting one: `docs-check`
resolves neither a bare `§A` nor a version name, so nothing was checking any of them.
Repoint to a form the gate does resolve whenever one exists.

Rules adopted with it, from the branch that closed `adapter.VersionVerifier`:

- **Review the affected scope** — [AGENTS.md](../AGENTS.md) § Review scope owns
  the correctness and independent quality stages and their targeted fix verification.
  Unchanged material does not require a new full review round.
- **No new prose-verifier** unless the defect it catches has a product consumer.
  `docs-check`'s link and citation resolution stays; it is decidable and cheap.

## Review Triggers

- First credential-layout change in any upstream tool: add a regression
  fixture and bump the adapter guard before widening support.
