# Scope × Environment Model (design guidance)

> Implementation status is [ROADMAP.md](ROADMAP.md)'s. Normative parts live in
> PRODUCT.md / CLI.md / ADAPTERS.md / DATA-MODEL.md; this file keeps only the
> reasoning behind them.
>
> **The section numbers have gaps and must keep them.** Other documents and
> product code cite this file's sections by number, and some cite as a bare
> `§N` that names no file at all, so a grep built around this filename misses
> them: `git grep -n '§[0-9]'` is the superset to read, where a hit naming
> `RFC 6902` is unrelated. A bare `§N` is not a form `docs-check` resolves, so
> renumbering would repoint every one of them at the wrong section in silence.
> Removing a section leaves the numbers of the rest as they are.

## 1. Backbone principle

> **Only the credential follows the account. Sessions and settings follow the
> *sharing set of their scope*, and are never disturbed by a temporary account
> switch.**

"Switching an account" means swapping the credential only (for claude, the
token; `/oauthAccount` is a token-derived cache whose self-heal is gated behind a
24h TTL every token refresh renews, so the cache **is** switched too — §6). Where sessions/settings are shared is an
independent axis. This principle is what keeps the command surface coherent:
each mode decides only where sessions and settings live — its sharing set and
whether its store is keyed by the account (§5) — and `kae pin <tool> <account>`
handles the credential-only swap inside a bound directory.

## 5. Shared mechanism

All per-directory and global-isolated modes are one mechanism with different
parameters:

1. **Point the tool at an alternate config dir via its isolation env var**
   (claude `CLAUDE_CONFIG_DIR`, codex `CODEX_HOME`) — and, for a tool that can
   address its credential separately, at the account's credential store or
   managed login via a second variable (claude `CLAUDE_SECURESTORAGE_CONFIG_DIR`), so the sessions are
   the directory's and the credential is the account's. For per-directory modes
   these are mise `[env]` entries, so the scope is the directory automatically
   (set on enter, unset on leave; never touches global live state). For the
   global isolated home it is a global pointer (see §10).
2. **Symlink the sharing set** into the alternate dir from the real home — its
   whole listing minus a denylist (shared mode) or an opt-in list (isolated and
   tree modes).
3. **Materialise the credential and mixed-state files privately** (never
   symlinked — see §6), **reading each store before writing over it**: a private
   copy is not a free copy, because the tool refreshes the one inside the directory
   and for claude that makes every older copy invalid, so a newer copy is harvested
   into the account snapshot first ([CLI.md](CLI.md) § kae pin). A new mechanism
   inherits that only by routing through the same materializer (AGENTS.md).

The per-directory modes differ in two parameters: the **sharing set** (a
denylist over the real home, or an opt-in list) and whether the config store is
**keyed by the account** (a switch moves the directory to that account's own
store) or **account-agnostic** (a switch changes only the credential and its
identity cache, so sessions stay put):

- **shared** = *denylist*: share everything from the real home *except* the auth
  artifacts. The denylist is **hard-coded per tool** (claude `.credentials.json`
  — Linux only; on macOS the credential is keychain-only so there is no file to
  exclude; codex `auth.json`), not a dynamic scan. Unknown new files are shared
  (consistent with "same environment as global"); a newly discovered credential
  file must be added to the denylist *and* to the config-load refusal list in
  the same commit. Account-agnostic, with the real home's sessions through
  those links.
- **isolated** = *opt-in*: share nothing by default; the user adds specific
  files/directories via config. Keyed by the account.
- **tree** = *opt-in* like isolated, with an account-agnostic store like shared:
  one store for the bound directory's tree, private from the real home, that
  outlives an account switch. It exists because the other two force a choice
  between keeping sessions across a switch (shared, which also shares them with
  the real home) and keeping them private (isolated, which leaves them behind
  with the previous account).

## 6. Mixed-state files

Adapters declare their auth artifacts as `Target` + optional `Pointer`. The
easy case is a **whole-file/whole-store auth** artifact (codex `auth.json`,
claude keychain / Linux `.credentials.json`): it is **private** (never
symlinked), and its containing store has no shared content, so nothing is lost.

"Private" is a property of the *store*, and whether the store can be private at
all is the tool's decision, not kae's. claude namespaces its keychain item by a rule
the adapter owns (docs/ADAPTERS.md § "Credential storage resolution"), and kae uses the second variable in that rule to make the credential the
**account's** rather than the directory's — so a bound directory's sessions,
settings and identity are private to it while its credential is shared with every
other directory bound to the same account, on purpose: copies of one credential
invalidate each other. codex scopes its `Codex Auth` item by an **account**
derived from `CODEX_HOME` rather than by the service name — so the store *can* be
private, but kae has not verified a bound directory end to end there and does not
declare the capability: it warns and writes nothing rather than assuming
(docs/ADAPTERS.md "Per-directory credential store"). Never assume a store is
private because kae pointed an env var at a directory: a pinned directory can then
silently keep running the previous account.

The hard case is an auth value **embedded in an otherwise-shareable file**
(claude `~/.claude.json` `/oauthAccount`, which sits alongside `projects`,
`mcpServers`, project trust, etc.).

**Goal: the non-auth parts of such a file must stay *live-shared* with the real
home, not snapshotted.** A snapshot (copy at bind time) drifts — an mcp
server or a trusted project added in the real home would be invisible in the
directory, and vice versa — which is exactly the confusing state we want to
avoid.

**Real-machine findings (claude).** Auth comes from the **token alone**: removing
`/oauthAccount`, or injecting a wrong-account one, still gives a fresh-process
`AUTH-OK` (2026-06-14). The cache's self-heal is TTL-gated, and a credential in daily
use refreshes inside that gate, so a switched token leaves the previous account's
`emailAddress` in place indefinitely (Claude Code 2.1.220, 2026-07-29).
[VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions carries both findings
with the procedure that re-runs them. Which write renews which field, and the
consequences — a switched identity's lifetime is its snapshot's, and the payload is
comparable on the identifying keys only, never byte for byte — are normative in
[ADAPTERS.md](ADAPTERS.md) § claude.

Therefore the design is: **the token stays claude's sole auth artifact, and
`/oauthAccount` is switched alongside it as a second, identity-only artifact**
(`oauth_account`, patched by JSON pointer), so the identity is correct immediately.
The mixed-state goal above is unaffected: a pointer patch rewrites one key, so
`projects`, `mcpServers` and trust state stay live-shared. When the target turns out
to be a symlink, `ApplyLive` resolves it before reading and writing, so the atomic
rename lands on the linked file instead of forking it into a private copy.

Scope of the fix — **every mode**. Isolation modes point `CLAUDE_CONFIG_DIR` at a
kae-owned directory, and the identity cache claude uses there is
`<dir>/.claude.json` (`claudeJSONPath()` resolves it inside the config dir when
`CLAUDE_CONFIG_DIR` is set), so that is where a per-directory bind writes the bound
account's cache (`writeDirIdentity`, after the credential).

**In a bound directory the live-sharing goal cannot hold.** The goal is about the
*global* switch. A bound directory exists to name a different account than the real
home, and the file that records which account that is also holds `projects`,
`mcpServers`, trust state and whatever claude adds next. One file cannot be
live-shared with the real home *and* say something different in this directory. So
in a per-directory bind the file is **private**, by denylist
([ADAPTERS.md](ADAPTERS.md) "Per-directory shared bind"), for both placements of the
file: an entry of the user's own `CLAUDE_CONFIG_DIR` (which `prepareBond` would
otherwise link) and `$HOME/.claude.json` beside `~/.claude` (never enumerated). Do not
restore the sharing. A bond dir therefore starts from claude's defaults for that one
file, and a trust prompt reappears once per bound directory; the mechanics are in
[ADAPTERS.md](ADAPTERS.md) "Identity cache". Session history is unaffected — it lives
in `projects/` under the tool home (claude: `~/.claude/projects/`) and is still
symlinked.

The symlink-following rule above still matters as a **guard**. Following a link is
right for a global switch and wrong for a bind, where it would relabel the real home
with one directory's account, so `identityTargetEscapes` declines any per-directory
identity write resolving outside the store and warns; the credential still lands.
With the file denied it should not normally fire, and it is kept because the hazard
is severe and reachable by other routes — a hand-made link, an
`isolated_shared_items` entry naming the file, a future tool kae has not denied.

Where the cache *is* shared with the real home, its `/oauthAccount` names whichever
account `kae use` applied last; running claude corrects it only once the applied
`profileFetchedAt` is over 24h old.

**A tool whose auth pointer is authoritative.** For claude no copy+patch and no sync
strategy is needed. A future tool whose auth pointer is *not* token-derived would
need the real file copied into the alternate dir with the pointer overwritten, and a
plain copy drifts, so it needs a sync strategy: enter/leave hook sync through mise
(preferred: no daemon; in-session real-home changes land on the next entry), a
tool-launch wrap (misses direct launches), or a watcher daemon (conflicts with the
CLI-only design). All three need a bidirectional 3-way JSON merge with race
handling, which is why live symlink sharing is strongly preferred. Verify such a tool
with a fresh-process auth check; never assume.

## 7. Applicability

The per-directory binds (`pin -s`/`-i`/`-t`) and the global isolated home
(`use -i` / `run -i`) all require a home-isolation env var, so they apply to
**claude and codex only**, and `pin -t` to claude only; codex waits on
measurements ([ROADMAP.md](ROADMAP.md) § Place navigation and the tree mode).
Tools without one (copilot, and cursor, opencode and agy while those are out of scope or stopped) support
**global shared (`kae use`) and `kae run --env` only** — there is no way
to make their credential private without redirecting their home. For a `-i`
*profile* that also maps such a tool, it is skipped with a warning (claude/codex
stay isolated); a single explicit unsupported tool exits `5`.

That split is a scope decision: claude and codex are **tier 1**, copilot is **tier 2**, opencode and agy have no
switching for now (neither has an isolation variable, and `kae run --env` is all they
keep), and cursor and Grok Build are out of scope for now,
defined normatively in [PRODUCT.md](PRODUCT.md) § Tool Tiers. Read it before treating
a tier-2 tool's missing isolation as a gap to close — the mechanism in §5 would
work for any tool with a verified isolation env var, and copilot has one, but
building it is demand-gated. What the tier does *not* change is any refusal: an
unmeasured store still gets a warning rather than a guessed artifact, at either
tier.

## 9. Store layout

`pin-id` = SHA-256 of the bound directory's absolute path, hex, truncated to 16
chars (stable, deterministic, rename-proof). All stores live under
`isolation/<pin-id>/` (per-directory) and `isolation/global/` (global isolated).
No copy+patch anywhere — the mixed-state finding (§6) removed that need.

The current per-mode paths, the segment names (`shared` / `isolated` / `tree` / `global`),
and the kae-owned mise-fragment delivery (a fragment merged by mise, **not** a
`~/.claude` symlink-swap) are normative in [DATA-MODEL.md](DATA-MODEL.md); this
section keeps only the `pin-id` rationale above.

## 10. Global isolated home pointer (`kae use -i`)

To make a global isolated home visible to every terminal **without touching the
real `~/.claude`**, point the tool at a kae-managed
`isolation/global/<tool>/<account>/` via a kae-owned global mise fragment
(`~/.config/mise/conf.d/kagikae.toml`) exporting `CLAUDE_CONFIG_DIR` /
`CODEX_HOME`. mise re-evaluates env on every prompt and directory change, so the
change reaches all mise-activated terminals on their next prompt — close to the
immediacy of swapping the home, without the risk. The teardown is `kae use -s`
(or bare `kae use`): drop the tool from `state.synced`, regenerate or delete the
fragment, then switch the real home in place. kae never symlink-swaps `~/.claude`
itself: claude's auth fragility makes that too risky.
Real-machine fresh-process auth validation remains a release gate (see
[VALIDATION.md](VALIDATION.md)).
