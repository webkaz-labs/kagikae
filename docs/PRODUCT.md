# kagikae Product

[日本語の製品概要](PRODUCT.ja.md) · [User entrypoint](../README.md)

Product scope, supported modes and capability boundaries.

## Mission

`kagikae` (command: `kae`) safely switches accounts, authentication state, and
execution environments for AI coding CLIs:

- Claude Code (`claude`)
- Codex CLI (`codex`)
- Antigravity CLI (`agy`) — credential switching is stopped for now (§ Tool Tiers)
- OpenCode (`opencode`) — credential switching is stopped for now (§ Tool Tiers)
- Cursor CLI (`cursor-agent`) — out of scope for now; see § Tool Tiers
- GitHub Copilot CLI (`copilot`)

How much surface each one gets is a tier: tier 1 targets every mode subject to capability guards, tier 2 gets
credential switching, and both get the same refusals. **§ Tool Tiers below is the
normative statement of which tool is in which tier** — prefer a pointer to it over
a fresh copy, and if a document does state the mapping (today `SCOPE-MODEL.md` §7
and `ROADMAP.md` § Tier-2 tools, where it is what the passage is *about*), that
copy moves in the same commit as this table. Nothing enforces that, which is the
reason to keep the copies few and named here.

The primary daily use case is switching subscription accounts:

```text
switch to your main Claude account
switch back to your side Claude account
switch to your main ChatGPT Codex account
switch back to your side ChatGPT Codex account
switch Google AI accounts for Antigravity
```

## Core Principle: Auth-Only Switching By Default

The default mode must **not** switch the upstream tool home/config directory.
Replacing `~/.claude` or `~/.codex` wholesale would also separate
skills, hooks, memory, MCP configuration, project trust, session history, and
working context. Users almost always want to keep that working environment and
replace only the subscription credential.

`kae` therefore patches or swaps only an explicit allowlist of authentication
artifacts and preserves everything else. Full isolation remains available as a
separate, explicit mode.

## Terminology

Every term this repository names — `account`, `profile`, `driver`, `artifact`,
`companion`, and the mechanism vocabulary underneath them — is defined in
[CONTEXT.md](CONTEXT.md), which is the authority on the vocabulary it holds. This
section held a second copy of the first five until they moved there: one name, one
place. It is not where a **JSON contract token** is named — that enum belongs to
`internal/constants`, and CONTEXT.md's routing table says so.

Single-tool and bundle switching both work:

```bash
kae use claude main
kae use codex side
kae use main                 # resolves the "main" profile
```

## Switching Surface

Every switch is one cell of **scope** (where it applies) × **environment**
(what is shared with the real home). Two verbs select the scope, flags the
environment:

|                               | `--shared` / `-s` (default)                                                                                | `--isolated` / `-i`                                                                  |
|-------------------------------|------------------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------|
| **`kae use`** / `u` — global  | switch every terminal's account in place; skills, hooks, memory, MCP, trust stay shared with the real home  | point every terminal at a per-account private home via a kae-owned global mise fragment (the real home untouched) |
| **`kae pin`** / `p` — per-dir | bind this directory; settings/sessions/memory shared with the real home, credential private                 | bind this directory; fully isolated, nothing shared unless opted in                  |

`kae pin` takes a third flag, **`--tree` / `-t`** (claude only): the bound directory
and everything below it keep one private store — sessions, history, memory,
settings — whichever account it runs, and nothing is shared with the real home
unless opted in. Switching account there changes only the credential and the
account label in the tree store. It has no global form. [ADAPTERS.md](ADAPTERS.md) § Per-directory
tree bind (`kae pin -t`) is what it switches.

Both verbs take `<profile>` (every tool it maps) or `<tool> <account>` (one
tool). `use` and `pin` both default to **shared**. The environment is a
per-invocation flag, deliberately not a profile property, so the same profile
serves a global switch and an isolated project home. Inside a bound directory,
re-running `kae pin <tool> <account>` changes that one tool's account without
disturbing the others or the sharing set.

**Bare `kae use` (no positional argument)** resolves the profile from explicit
`-P`, then `$KAE_PROFILE`, then `default_profile`. It applies the profile using
kae's recorded state; a matching active account alone does not establish live
credential health. Manual shared use clears the target tools' global isolation.
Enter hooks use `kae use --auto --quiet` to preserve manually selected global
isolation. [CLI.md](CLI.md) § kae use Semantics owns argument combinations,
no-op conditions and output behavior.

**`kae run`** applies a switch to one spawned child process only:

| Flag | Environment | Behavior |
|------|-------------|----------|
| `-s` | real home | Claude on macOS: the child alone runs on the account's selected managed login; the global login, the real user settings and `~/.claude.json` stay unchanged ([CLI.md](CLI.md) § kae run Semantics). Claude elsewhere and other tools: temporarily applies the account, then reconciles refreshes and restores the previous login where safe. Either way the run holds a per-tool lock for the child run. Default for profiles and tools other than Claude and Codex. |
| `-i` | global isolated home | reuses `isolation/global/<tool>/<account>/` shared with `kae use -i`; no live-store lock or live mutation. A shared path-lifecycle lock permits concurrent `run -i` children while excluding rename — the right choice for concurrent interactive sessions |
| `--shared-config` | account-scoped launch | Uses the selected account's own login and shares supported configuration and saved sessions. Default for explicit Claude accounts and Codex file captures. Codex Keychain captures use `-i` by default. |
| `--env` | env vars only | injects the profile's env vars; no home redirect, no lock |

`run -i` prints the exact isolated home path and that it is shared with
`kae use -i <account>`, so the shared state is never invisible. The isolation
scopes are global (`use -i` / `run -i` share one home per account), per-directory
shared (`pin -s`), per-directory isolated (`pin -i`) and per-directory tree
(`pin -t`).

[CLI.md](CLI.md) § kae run Semantics defines route selection, concurrency and
restore conditions. [ARCHITECTURE.md](ARCHITECTURE.md) § Switch Mechanisms
describes the transaction.

Automatic profile application (`kae use --auto`) preserves each tool's manually
selected global isolated mode and account. Manual shared use clears the selected
tools' global isolation. Recovery metadata lists remain available when config is
invalid and distinguish readable records from an incomplete enumeration; the
command and report contracts are in [CLI.md](CLI.md).

## Tool Tiers

Six tools: three in two tiers, and agy, opencode and cursor outside them for now (below). A tier says **how much surface kae pursues** for a tool. It
is a scope decision, and it is written down because without it the difference
between the tools reads as a backlog that someone will eventually feel obliged to
close.

| Tier | Tools | Surface kae commits to |
|------|-------|------------------------|
| **1 — full surface** | claude, codex | target modes: global shared (`use`), global isolated (`use -i` / `run -i`), the per-directory binds (`pin -s` / `pin -i`, and `pin -t` for claude only; codex waits on measurements, [ROADMAP.md](ROADMAP.md) § Place navigation and the tree mode), identity switching and drift detection, per-directory credential stores, and the re-login flow (`kae relogin`: per directory, or the active global account outside one). Where the tool can address its credential separately from its home, a **per-account** credential store as well, so two directories on one account run at once (claude only — [ADAPTERS.md](ADAPTERS.md) § Per-account credential store). Gaps here are debt with a plan (see [ROADMAP.md](ROADMAP.md)) |
| **2 — credential switching** | copilot | global shared (`kae use`), `kae run --env`, capture / apply / backup / `kae rollback`, `kae doctor`, and identity detection as far as the tool exposes one. Nothing else, and that is the specification — not a backlog |

**opencode and agy are outside both tiers for now.** Their switching is stopped
(2026-12-19). OpenCode 2.5.1 moved its credentials from `auth.json` into a
database table that kae has not verified. agy 1.5.x mirrors and heals its token
between the keychain item and a fallback file, so a keychain-only switch can be
reverted from a stale file, and kae has not measured that sync
([ADAPTERS.md](ADAPTERS.md) § Antigravity CLI). Every operation that would write
their credentials is refused as unsupported (exit `5`), and a profile skips the
tool with a warning ([CLI.md](CLI.md) § Exit Codes). OpenCode usage display is not
built (decided 2026-12-19: not now). [ROADMAP.md](ROADMAP.md) § Tier-2 tools holds
the condition for each.

**Out of scope for now: cursor and Grok Build** (operator decision, 2026-12-19).
cursor leaves Tier 2: it is not maintained or re-verified, and the Desktop app
does not show it. The `kae` CLI keeps the `cursor-agent` adapter as it is, but
that adapter is unmaintained and carries no support promise. Grok Build is not
supported. The reasons and the condition for re-adding either are in
[ROADMAP.md](ROADMAP.md) § Tier-2 tools — described, not queued.

What Tier 2 does **not** get, deliberately: `kae pin` in any mode, and
`kae use -i` / `kae run -i`. All of those redirect the tool's home, which requires
an isolation env var kae has verified end to end for that tool; a profile-wide
`-i` skips such a tool with a warning and a single-tool `kae use -i copilot <acct>`
exits `5` (§ Switching Surface, [SCOPE-MODEL.md](SCOPE-MODEL.md) §7).

**Why these two.** Both failures that actually cost a user a wrong-account session
were kae's own modelling errors in the Tier-1 tools — the per-directory claude
keychain item modelled as a constant, and a codex switch deleting another
`CODEX_HOME`'s login — not upstream changes in the Tier-2 ones. Detection is the
least valuable of the four ways kae learns about upstream drift
([.claude/skills/upstream-auth-drift/](../.claude/skills/upstream-auth-drift/SKILL.md));
a human noticed both. Surface spent on a tool nobody switches daily is surface not
spent on the two that carry the daily use case.

**A tier never relaxes a refusal.** Every safety rule applies identically at both
tiers, because the cost of getting one wrong does not scale with how popular the
tool is:

- never declare an artifact for a location kae could not measure — an unmeasured
  store gets a warning, never a guessed path (agy's fallback file, opencode's DB
  table);
- never fall back to a secondary store when the authoritative write fails;
- never derive a keychain item's account from the live item or a foreign snapshot;
- refuse, rather than approximate, an upstream config value that selects a store
  kae cannot switch;
- never adopt a credential copy kae cannot attribute to an account — a copy filed
  under the wrong name is undetectable afterwards, because the token is opaque;
- emit warnings before the write they warn about, and never let one change the
  exit code.

A Tier-2 tool gets the same guarantees about what kae will *not* do. It gets less
of what kae *will* do.

**Two tools worth naming, for opposite reasons.** copilot is the one Tier-2 tool where
isolation is *possible* today — `COPILOT_HOME` is a verified config-dir variable
that kae already reads — and it is still not built: demand-gated, not blocked.
agy, while its switching is stopped, is the floor and is unlikely to move: it has no scriptable login flow to drive,
its identity comes only from a file upstream appears to have left behind
(`google_accounts.json` is a recorded-zero row even though kae reads it — see
§ Upstream Literal Fingerprints in
[VALIDATION.md](VALIDATION.md), which carries the count and the build it was taken
on), its keychain use is conditional on
detectors kae cannot observe, and its file-store path is not derivable from the
environment. agy's open items are recorded facts about the tool, not work queued
against kae.

**Promoting a tool** takes three things, in this order: a home-isolation env var
whose resolution rule is measured (not assumed), the tool's full credential set
enumerated — every store one login writes — and a real-machine round trip proving a
bound directory authenticates as the bound account in a fresh process. Until all
three exist, the tool stays at Tier 2 and kae writes nothing it cannot verify.

## Subscription-First Authentication Model

`kae` assumes login/subscription accounts as the primary target, not API keys:

| Tool | Primary assumption |
|------|--------------------|
| Claude Code | Claude Pro / Max / Team / Enterprise OAuth login |
| Codex CLI | ChatGPT Plus / Pro / Team / Business / Enterprise login |
| Antigravity CLI | Google login (Google AI Pro / Ultra) |

API-key and Vertex-style profiles are handled later by `env` mode, not by
mutating live credential stores.

## Target account workflow

The target for Claude and Codex is to register an account once, see its
authentication and quota in the CLI and menu bar, and reuse that registration
when launching, renewing, re-signing in, or switching. This section defines
the intended behavior. [CLI.md](CLI.md) documents the commands available today,
and [ROADMAP.md](ROADMAP.md#authentication-maintenance) tracks the remaining work.
The [illustrated Japanese overview](PRODUCT.ja.md#claude-と-codex-の完成時の仕様)
shows the complete workflow from first launch.

### Launch and scope

- Retain direct `claude` and `codex` as the default daily workflow. Register
  an existing verified login once, keep using the official launcher, and see
  its attributable quota and authentication in `kae ls` or Overview. Verify
  registration, quota, global switching, re-login and scheduled maintenance
  from an unconfigured shell with no `claude` or `codex` aliases. An account's
  first registration reuses its verified login wherever the intended store
  already has it.
- A shared global switch (`kae use -s`, the default mode, or the corresponding
  Overview action) changes the upstream default for subsequent ordinary
  launches and the recorded global selection for subsequent managed launches.
  `kae run <tool> <account>` selects an account for that process tree. An active
  `kae pin` selects the account for its directory. A configured independent home
  follows its own scope.
- Desktop launches and clients started outside the configured shell use
  their own upstream login routes. Use evidence about the store or connection
  they actually use to determine which readouts and actions apply to them.

### Account and credential store

- The account identity includes the provider user and the organization or
  workspace where applicable. Resolve the ordinary default, managed launch,
  directory binding and explicitly named launch using the same identity and
  store-selection rules. Converge supported launches on the account's active
  provider-managed credential store wherever the client can use it safely.
  The upstream default store and independently issued logins remain distinct
  where the client uses them separately. Report their authentication evidence
  under the same account only after verifying ownership.
- Keep each launch mode's project settings, working directory, approvals and
  conversation storage. Share the selected account's credential by reference.
  Coordinate updates with the users of that store. A rotating grant has one
  authoritative writer at a time. Keep independently issued logins separate
  and prevent a recovery copy from becoming a second active writer or
  overwriting a newer login.
  Keep a verified recovery copy when the existing preservation rules allow it.
  A legacy store with ambiguous ownership stays identifiable until verified.
- Apply the same identity and store checks to a new account as to existing ones.
  Report saved authentication, verified live authentication, and global account
  selection independently. An estimated expiry identifies its source, time and
  applicable store. Show an unresolved store or unknown session adoption as
  such, and keep store detail available from the account row.

### Target behavior for account quota refresh

The CLI and menu-bar overview use the same account attribution, source
selection, period and freshness rules, including for inactive accounts. Show
one row per registered account, with the freshest eligible observation per
window across verified ordinary, managed and bound sources. Select the five-hour
and seven-day readings independently so an available sibling does not hide an
independently verified value for the same still-open reset. The resident CLI
watch owns native acquisition, scheduling and per-account cooldown. The app
requests work from that watch and displays its snapshots. The watch discovers
the current attributable login automatically, including when an older saved
capture has expired. A mismatched or unverified login leaves that account's
new reading unavailable. Report a provider rejection without starting
re-login or changing the account selection.

| Trigger | Required behavior |
| --- | --- |
| Open or reopen Overview | Show the previous readings immediately and check stale or missing periods in the background. |
| Press Refresh | Request an immediate check through the same watch. Coalesce concurrent requests and honor the provider cooldown. |
| Scheduled tick | Check eligible accounts with the same source selection, ownership checks and cooldown. |
| Paused or local-only collection | Show local and saved readings while honoring the saved collection preference. |

- Claude's target live source is the official client's Agent SDK usage read.
  Use it automatically for eligible managed logins after verifying the
  identity used by the quota request itself, distinguishing a new response
  from replay and checking for prompts. The official client may renew its
  selected login. If the store changes during acquisition, keep the previous
  readings and verify the next acquisition against the new store revision.
  Codex uses its verified
  App Server where available and retains eligible existing sources. The verified
  server can renew within a quota read under the Codex automatic-maintenance
  choice. Keep the default-login Claude check as a separately labeled diagnostic while the SDK
  cannot return a reading that can be attributed to a registered account.
  A shared watch dispatches each source only on its verified triggers.
- Retain usable statusline, rollout and saved provider readings through a refresh
  or failure. Preserve each original source, observation time and reset time.
  Show stale, missing, elapsed, unsupported and rejected results distinctly.
  A new attributable observation advances the observation time. Forecasts use
  eligible past measurements from the same account, verified login scope and
  reset period. A verified re-login of the same account and organization keeps
  eligible earlier observations with their original sources and times. Reuse
  requires the same quota scope and a compatible reset period. Replaying a
  measurement adds no point. After a reset, elapsed values remain historical.

Native account details overlay a dotted even-use guide on the recorded history
of a verified quota period. This reference is available without a forecast.
Keep the Overview rows compact. See the [Native detail design](../desktop/DESIGN.md#even-use-guide-in-quota-details).

### Previous quota period comparison

In Native account details, compare the current period with the latest recorded
earlier period of the same registration and quota window. Its reset must fall
within one window length before the current period's start, unless a confirmed
[early reset](#early-provider-resets) interrupted it. The interrupted period is
the latest earlier reset whose observations all precede the current period's
first observation. Compare observations
from a verified source also present in the current period. Align samples by
elapsed time from the start of each period.
Use a solid line for current observations, a dashed line for the previous
period and a dotted line for the even-use guide. Leave gaps in the recorded
series visible. The cumulative view uses the 0–100% scale. The pace view
shows usage increase per hour only where successive observations support it.
Keep the full period as the initial range. A shorter range and point readouts
make small changes in a weekly period easier to inspect.

The previous-period scenario starts at the latest fresh current observation
and adds the increments observed later in the preceding period. Present it as
“If the previous period repeats” alongside the current forecast. Native account
details shorten the visible label to “Previous pace” and keep the full wording
available on demand. Stop at missing continuity or unverifiable boundaries and at
a previous observation that first reaches 100%. Report a crossing only within the interval that
contains it. If the available tail is incomplete, show the projected usage
through its last supported point. Keep the existing current forecast and
launch recommendation based on current evidence. Keep the default CLI
listings compact. Provide the same current and previous evidence, with a
separate scenario result, in the account-scoped CLI detail and JSON. The
Native chart uses the CLI's projection.

### Early provider resets

A provider can reset a window before its scheduled reset, for example during a
campaign or when the user redeems a reset ticket. The CLI and Overview accept
such a reset without letting a misattributed, stale or replayed record overstate
the remaining quota. While a reset is unconfirmed, showing less remaining quota
is the safe direction.

- Attribute a reading only through the route that recorded it: the
  registration and its capture. Reset times do not identify an account; a
  campaign can move many accounts to the same reset. A record that the route
  misattributed, such as another account's ordinary reset, can look like an
  early reset; it stays unconfirmed, and a provider reading before R rejects
  it. After R, or without an open provider reading to compare with, such a
  record is an attribution error that these rules cannot detect.
- The reset tolerance is one second for Claude until the
  [measurements](ROADMAP.md#early-provider-resets-and-reset-tickets) set
  others. The statusline reset tolerance, between a Claude statusline reset
  and a provider reset, is one and a half seconds: provider resets were
  measured up to about one second either side of the whole-minute reset the
  statusline reported. For a window of length L, a reading whose reset R′ is
  later than the open period's scheduled reset R by more than the reset
  tolerance, or the statusline reset tolerance when one of R and R′ is a
  statusline reset and the other a provider reset, while R′ − L is before R,
  indicates an early reset. Reset times can be rounded, so R′ − L
  only approximates the start of the new period.
- A Claude statusline record is not kept when its reset differs by more than
  the statusline reset tolerance from a still-open window of the account's own verified
  provider response for the same capture. While such a window is open, the
  statusline cannot indicate an early reset, and the next provider reading
  confirms one. For a statusline record, the unconfirmed state below therefore
  arises only for an R′ compared with an open provider reading of the capture
  that is not verified; a Claude configuration directory's record can also be
  unconfirmed beside a verified one. Without any
  provider reading of the capture there is nothing to compare, and the record
  is shown as current
  ([ROADMAP](ROADMAP.md#early-provider-resets-and-reset-tickets)).
- A provider response made with the registration's own login confirms R′: the
  Claude managed SDK or saved-login request, or the Codex App Server or
  saved-login request, attributed to the current capture. The confirmed
  reading is current for listings, watches, picks and forecasts. The
  interrupted period becomes the previous period of R′. A cache replay
  confirms nothing new.
- Any other reading of R′, such as the Claude statusline or a Codex rollout,
  leaves the early reset unconfirmed. That window's earlier reading for R,
  from the provider or a local record, is then stale: it supplies no pick
  eligibility and no forecast. The unconfirmed value enters no current meter,
  pick or forecast. Listings and Overview keep the earlier reading in the
  window's place, labelled stale, and show the unconfirmed value beside it,
  labelled as a possible reset that no provider reading has confirmed yet.
- The unconfirmed state ends at the next provider reading for the
  registration, which confirms or rejects it. While it lasts, listings and the
  watch request that reading within the usual cooldown. Without a readable
  provider route, for example an expired saved login with no usable managed
  login, an unreadable Keychain item or no running watch or listing, it lasts
  until R. Once R has passed, the earlier period has ended and the unconfirmed
  reading is a normal rollover.
- A provider response for R that is newer than the unconfirmed record, or a
  provider observation of R made at or after R′ − L, rejects the unconfirmed
  early reset. The provider reading stays in the window's place, and the local
  value is dropped while that provider reading is the latest one.
- Once a provider reading reports R′, a local reading of the earlier,
  still-open R cannot become current: the early reset ended that period.
- A provider reading older than the local record rejects it only toward more
  usage. When the local record is newer than the provider reading it would
  reject and reports more usage, the window is a conflict with its usage unknown
  instead, and any newer provider reading settles it. Showing an older, lower
  provider value would overstate the remaining quota.
- After a window's local record has moved to R′, confirmed or not, a local
  callback for an earlier, still-open reset makes that window a conflict,
  whatever its value. A callback cannot restore the earlier period. A verified
  provider reading of the earlier, open period that is newer than the record,
  or any verified reading of R′, releases the conflict.
  Without such a reading it lasts until R′ passes or a later reset arrives. A
  lower percentage at the same reset keeps the existing statusline rules.
- A local reading with a later reset replaces a provider reading only as a
  normal rollover: R′ − L is at or after R and the reading was observed at or
  after R, within the reset tolerance, or once R has passed. A reading of a
  period that has not started is discarded.
- Forecasts start again from provider responses for R′. Points of the
  interrupted period never join the new series.

### Quota candidates for the next launch

- Evaluate Codex on the weekly window alone when a fresh, attributed reading
  supplies that window and has no verified five-hour window. When the reading
  supplies both windows, use both. An elapsed five-hour window in the reading requires a
  new observation. Claude requires both windows. Conflicting or stale evidence
  leaves eligibility unconfirmed.
- Judge a Claude account whose launches use its selected managed login by that
  login's deadline. Keep an expired saved login's deadline in details; on macOS
  a switch with `kae use` and `kae run -s` use the managed login too, so the
  expired saved login does not stop them.
- Reuse the evidence behind `kae quota pick --explain` in CLI and Overview.
  Return each account's eligibility with the contributing windows,
  limiting window or reason, source, observation time and any evidence-backed
  next check time. Show a short candidate or re-login status with the reason
  in details. Keep the default pick advisory. Agents and orchestrators can
  use the same JSON evidence to apply their own policy and explicitly choose
  a different eligible account.
- When quota blocks all otherwise eligible accounts, determine when all
  exhausted required windows of each account with known timings have reset.
  The earliest of those account times is a time to recheck. Indicate incomplete
  timing evidence when other accounts have unknown reset times. Confirm quota
  with a new observation before treating a reset account as usable.

### Renewal and re-login

- Show access-token state separately from the estimated end of the subscription
  sign-in. On supported platforms, offer automatic maintenance in
  the CLI and menu bar using one saved choice and the same renewal job per
  tool. Either surface can enable the job. Once enabled, use
  official renewal for eligible ordinary and managed stores with verified
  ownership and coordination with existing writers. Use Claude's ordinary
  Keychain routing with its existing access policy. Use an eligible existing
  Codex App Server or a verified idle store. Continue the supported background
  job with Overview closed, coalesce work, and give each eligible account a
  turn. Preserve the account selection and ongoing sessions during renewal.
  If silent verification is unavailable, offer the explicit browser flow.
  Show one sign-in deadline for an account whose launch routes share a
  verified store. Show separate stores and their deadlines in the details when
  independent logins are required.
- Make `kae relogin` and the overview action choose the effective account and
  store when they are unambiguous. An explicit account targets that account.
  Present the target before a change when the caller must choose among several
  scopes. A non-interactive caller receives the reason and next available action
  in structured output. Continue the same pending Claude re-login operation
  from the usual `kae relogin claude` or Overview re-login action. Start a fresh
  official approval when required. Proceed without another selection when the
  verified target is unique. Overview starts ordinary re-login and shows
  progress. Detailed inspection belongs in management.
- Proactive maintenance of the ordinary upstream login is a completion
  requirement for both tools on supported platforms. With maintenance enabled,
  the worker uses the same login as plain `claude` or `codex` from an
  unconfigured shell. Apply a verified extension wherever a managed or bound
  client shares that login. A separate managed enrollment alone does not meet
  this requirement. Where the upstream tool requires independent logins,
  maintain each verified store without copying its rotating grant.
- When renewal needs sign-in, use the official flow and the account's mapped
  Chrome profile from CLI and Overview for any launch mode. Reuse an existing
  mapping, including dedicated Chrome for manual re-login. When unmapped,
  offer an existing or dedicated profile when a browser is first needed.
  Register a verified login without opening Chrome. The dedicated profile
  can be prepared in advance. Both CLI and Native can edit the association.
  An in-client login on a directly launched tool uses its existing browser setup.
- Claude's scheduled sign-in renewal must support automatically submitting the
  official approval for the verified account on a supported route, with
  provider permission and a separate user opt-in for unattended approval.
  Keep focus during unattended preparation and submission. When submission
  is unavailable, fails, or needs additional user action, persist the handoff.
  Open the official page in the mapped Chrome profile and prompt the user
  once per handoff when the desktop is available. Otherwise keep continuation
  available from CLI and Overview. Interactive challenges remain with the user.
  Retry confirmed transient failures before approval with backoff and retain
  uncertain approval across restarts. When a verified approval is waiting to
  apply to a busy store, report that wait. Recheck ownership and read back the
  usable credential in the intended store before reporting completion.
  A failed or canceled flow leaves the existing selection and login in place.
  Subscription operations stay on the subscription route on failure.

### Account switching and running sessions

- A shared global switch selects the new account for subsequent ordinary and
  managed launches and applies it to eligible running sessions that follow
  the global selection. A directory binding or an
  explicitly named `kae run` keeps its own selection. Renewing the same account
  can update its verified credential across those contexts without changing
  their selection. Shared authentication for the same account does not bind a
  fixed client to a global slot that can switch to a different account.
- For Claude clients that use the effective global shared store, apply the
  selected login to that store as soon as the switch is validated. Keep the
  running client and conversation open. A request already sent keeps its
  original authorization. The shared write and the client's adoption can occur
  at different times. Show the session as pending until adoption is observed.
- Claude Code 2.1.346 and later binds a conversation to the account and
  organization it started as. After a switch, such a conversation does not
  send its next request under the new login unless the pair has a persistent
  approval: it stops before sending, at a choice made by the person (observed
  2026-12-14,
  [ACCEPTANCE.md](ACCEPTANCE.md#claude-conversation-account-binding-2026-12-14)).
  Which pairs offer a persistent approval is not settled: one resume at
  startup across organizations offered none, while the real home holds an
  approval for a pair across organizations. Such a conversation is pending
  until the person chooses. Resuming a conversation under another account
  stops the same way, at startup. The stored approvals are upstream's, in the
  record [ADAPTERS.md](ADAPTERS.md) § Verified Upstream Versions describes.
  Kae writes them with `kae approve claude`, and counts the open conversations
  a global switch may stop before it switches and beside the accounts it lists
  as switch candidates ([CLI.md](CLI.md) § kae use Semantics). What remains is
  in [ROADMAP.md](ROADMAP.md) § Current work order.
- For Codex clients connected to the eligible shared daemon, including ordinary
  launches, let the active turn finish under the previous account and reattach
  the same conversation in the same terminal when supported. Use the resume
  route when a client has to reopen its conversation, including direct
  `--no-daemon` clients that retain their login.
  Ask for confirmation before interrupting an application or terminal with
  user work. Preserve the working directory and required launch settings when
  resuming.
- Use the same evidence-backed progress in CLI text, CLI JSON and Overview
  for switching and re-login. Report the stages that apply, such as waiting
  for a turn to finish, waiting for approval in Chrome, credential saved, and
  applied to a session. Identify the affected account and scope. Keep global
  selection, verified store writes and each
  eligible session's adoption distinct. Report pending or unknown adoption
  and the next action when evidence is missing. Confirm the login serving a
  later request before claiming session adoption. For renewal of the same
  account, establish that the request used the renewed login generation.

### Acceptance for the complete workflow

| Scenario | Evidence required |
| --- | --- |
| Register and launch | Reuse an existing verified login without opening a browser. Verify a new registration, ordinary launch without shell integration, an active binding and a named launch. Verify the real request identity and preserved settings and history. |
| Refresh quota | Verify a single account row from multiple attributable launch modes. Exercise reopen, manual and scheduled triggers, selected and unselected accounts, missing windows, stale/replayed readings, cooldown and paused collection. Read original times and values through CLI and Native. |
| Quota candidates | Compare fresh weekly-only Codex, missing weekly or expired reported 5h evidence, both windows present, exhausted windows with different reset times, unknown deadlines and accounts needing re-login. Verify CLI and Native share reasons and times, and a caller can choose a different eligible account without a selection side effect. |
| Quota detail guide | Compare the guide with observations on the same axes. Cover one observation without a forecast, a reset boundary, an unknown period, light and dark appearances, and an accessible explanation. |
| Proactive renewal from ordinary launch | For each tool on a supported platform, start an ordinary client without shell integration. With maintenance enabled, exercise the actual scheduled renewal before expiry and verify the new deadline or credential in the store that client reads. Verify that later provider requests from the ordinary client and an eligible managed or bound client sharing its login use the renewed credential without a second sign-in. In a fixture, the provider can reject the previous credential to distinguish adoption from cached authentication. For Claude, verify automated official approval where permission and consent allow it, and a one-time Chrome handoff when it cannot complete. Exercise both surfaces on the same job and continuation after restart. |
| Renew or re-login | Open the mapped browser from CLI and Overview for ordinary and managed stores. Verify natural renewal and later turns on existing sessions, including overlapping same-account clients. Exercise real Keychain where used, browser approval, cancellation, wrong user or organization, ambiguous scope and a busy store. Verify persistence and readback before success. |
| Switch with ongoing work | Verify the upstream default in a new direct launch after a shared global switch. For Claude, verify the stop before sending for an unapproved account pair and next-request adoption for an approved or same-account one in an open file-backed client. Measure adoption with the real Keychain, and verify that a delayed session stays pending until adoption is confirmed. Check that a request already sent retains its original authorization. For Codex shared-daemon clients, check that the original account finishes the turn and the new account serves the next turn. Switch the default from `main` to `side` while a named or pinned `main` session keeps using `main`, even if it shared the previous default login. Check same-organization and supported cross-organization switches, direct `--no-daemon` resume, and the desktop confirmation when applicable. |

## Product Boundaries

One boundary is what can run at the same time. A global shared switch
(`kae use -s`, the default) mutates the live credential
store shared by every terminal, so two different accounts of the same tool
cannot run concurrently this way. `kae` holds a per-tool lock during the switch
and documents that concurrent multi-account work needs an isolated environment
— `kae pin` per directory, or `kae use -i` for a global per-account home.

**A second concurrency limit was measured on 2026-08-04 and is now lifted for claude**: two
directories bound to the *same* account could not run at the same time, because each
held its own **copy** of that account's credential and claude's refresh token rotates
single-use — so whichever session refreshed first invalidated the other's copy, which
then failed up to an access token's lifetime later, mid-session, with nothing offline
able to say why ([VALIDATION.md](VALIDATION.md) owns both that measurement and the
one the fix rests on). Two answers, deliberately different, and both are shipped:
kae keeps a *sequence* of such directories working by harvesting the newest copy
before it overwrites one ([CLI.md](CLI.md) § kae pin), and it makes them work
**concurrently** by giving each account one credential store that every directory
bound to it reads, while sessions, settings and memory stay per directory
([ADAPTERS.md](ADAPTERS.md) § Per-account credential store — claude's
`CLAUDE_SECURESTORAGE_CONFIG_DIR` moves the credential without moving anything else,
which is what makes that possible without giving up per-directory isolation).

The limit still stands for any tool with no such variable, and that is the honest
shape of it: it was never a boundary of the design, it is a property of what each
tool lets kae address separately. Directories bound before v0.17.0 also still have
the old layout until they are re-pinned, which `kae doctor` names. Different accounts
in different directories are unaffected either way — that is what per-directory
binding is for.

```text
OK:  kae use main && claude
OK:  cd ~/code/main-app && kae pin main   # this dir uses main; another dir can pin side
NG:  two terminals both relying on a global shared switch for different accounts
     of the same tool at the same time
```

The others are what `kae` will not do:

- `kae` never reimplements upstream login flows. It snapshots and restores the
  artifacts the official CLIs create.
- `kae` never edits upstream settings, skills, hooks, memory, MCP config, or
  project trust during a global shared switch.
- A mixed-state file (for example `~/.claude.json`) is never replaced, and only
  an explicitly allowlisted pointer inside it is written. Today that is claude's
  `/oauthAccount` identity cache, switched with the credential because claude's
  self-heal of it is gated behind a 24h TTL that every token refresh renews
  ([ADAPTERS.md](ADAPTERS.md)); every other key —
  `projects`, `mcpServers`, onboarding, trust state — is left exactly as found.
  The private copy a shared-config launch gives another Claude account is the
  one place the allowlist holds a name rule rather than names: a top-level
  member shaped like the acknowledgement of a screen notice (tested names, never
  dangerous-mode, billing, organization or data-use consents) is added there as
  `true` when the real home holds it as `true` and the copy has no such member
  ([ADAPTERS.md](ADAPTERS.md#claude-shared-config-launch)).
  The per-directory materializers write the same pointer, in the bound directory's
  **own** copy of that file: a directory cannot both name its own account and
  live-share the file that records which account it is, so there the file is private
  rather than shared ([SCOPE-MODEL.md](SCOPE-MODEL.md) §6).
- Secrets are stored in the OS credential store by default; a plaintext file
  backend exists only as an explicit opt-in.
- Every mutation is preceded by a backup, and `kae rollback` puts the recorded bytes
  back. One backup is not that: a `run-unattributable` backup records a post-child copy
  kae **declined to adopt**, kept so that a refusal is not a deletion, so a bare
  `kae rollback` deliberately skips it and `--to <id>` is how you reach it
  ([CLI.md](CLI.md) § kae rollback, § kae run Semantics). What a backup does **not**
  promise either way is that a restored credential still works:
  claude invalidates the older copies of a login when it refreshes, so a backup can
  hold a payload that is well-formed, unexpired and dead. kae rolls back anyway and
  says so when it can prove it ([CLI.md](CLI.md) § `kae rollback --json`) — reversible
  is a property of kae's records, not of an upstream token.
- One action after a switch is outside that backup-and-rollback promise, because
  it acts on a process rather than files: `kae use`, `kae add` and `kae rollback`
  may restart codex's managed daemon, and quit and relaunch the ChatGPT desktop app
  when the user agrees on the terminal or passes `--yes`. kae never signals a
  process, and `--no-restart` turns both off ([SECURITY.md](SECURITY.md) § Resident
  processes, [CLI.md](CLI.md) § kae use Semantics).
- `kae app` opens the ChatGPT desktop app with another saved codex account beside the
  shared one (macOS), with its own login copy, conversations and settings. It is an
  explicit start, not a switch: it changes no live login, and `kae use` leaves such an app
  alone. kae quits none of these apps, and does not merge their conversations with the
  shared history ([CLI.md](CLI.md) § kae app Semantics).
- Companion-auth lockstep is **opt-in and auth-only**: kae drives the env/config
  the companion CLIs already read (a kae-owned `GIT_CONFIG_GLOBAL` that includes
  the user's own `~/.gitconfig`, an env token resolved at mise eval time, or a
  `KUBECONFIG`-style path) and never reimplements git/gh/cloud behaviour. The
  binding is per-directory (via `kae pin`) and reverts on `kae unpin`.

## Non-Goals

- Managing API usage, billing, or model selection. Showing the subscription
  windows a tool has already recorded — or a cached reading when it has not —
  is not that management: `kae` does not change a plan, a cap, or a model.
- Proxying or wrapping the upstream CLIs' normal execution (except the
  `kae run` transaction).
- Supporting simultaneous different accounts of one tool within a single global
  shared switch (use an isolated environment instead).
- Syncing accounts across machines.

## Completion Goal

A developer can register accounts, switch profiles, choose an appropriate
isolation mode, and diagnose or recover a failed operation through the documented
commands. Recovery retains its store, attribution and freshness conditions;
this goal does not promise permanent authentication or recovery from every failure.
Machine-readable consumers use the versioned contracts in [CLI.md](CLI.md).

## Current State

Use the command contracts in [CLI.md](CLI.md) and the per-tool allowlists in
[ADAPTERS.md](ADAPTERS.md) to determine the available workflow. The tier table
above sets scope; it does not override a disabled capability.

Codex per-directory keyring binding is disabled pending the capability check in
[ACCEPTANCE.md](ACCEPTANCE.md) § Optional account-combination checks. Cursor Linux
support and Windows release binaries are not enabled; Intel macOS (darwin/amd64)
is unsupported and ships no release binary from v0.24.0. Deferred work and its
prerequisites live in [ROADMAP.md](ROADMAP.md); the current release and proposed
next work live in [RELEASE.md](RELEASE.md).
