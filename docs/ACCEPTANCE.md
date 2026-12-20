# Release Acceptance

The real-machine checks a release runs, the open credential-expiry observation, and
the current release candidate's record. [VALIDATION.md](VALIDATION.md) owns the
commit gate and the smoke procedures beside the surfaces they check;
[RELEASE.md](RELEASE.md) owns when each check runs. A fixture result does not
establish live credential health.

Record each result under the check it settles, naming the exact candidate revision
and the release tag when one exists. Keep only the current candidate's record: a
release removes the previous one, and git history keeps it
([DOCUMENTATION.md](DOCUMENTATION.md) § Placement and retention). Facts a contract
rests on belong in that contract, not here.

## Real-Machine Acceptance (release only)

This run doubles as the re-verification pass for the **Upstream Behaviour
Assumptions** table: work each installed tool's rows, then re-record in the
same commit — [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions
carries what that means and routes on to the full copy set. `kae doctor` naming
`upstream_version` for a tool is the
signal that its rows are due.

**Which accounts to run any of this with, and it is the whole section's
precondition rather than one procedure's.** Every check below applies a
*capture-time* snapshot to a live credential store, and so does every check in
§ Optional account-combination checks. The one exception is § Bound-directory credential store's **shim
procedure**, which needs no account at all — but not that subsection as a whole:
its closing two-account pin needs the real keychain and real accounts, and so needs
this precondition like everything else. [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions records the measurement that makes it
consequential: a
refresh rotates the refresh token, the superseded one is single-use, so two stores
holding copies of one account's credential invalidate each other — the copy that
did not refresh last is dead, and offline it is indistinguishable from a healthy
one. So: **use a throwaway or second account, never one you are working in, and
re-capture with `kae add` immediately before the run** so the snapshot being
applied is live. Applying a snapshot captured days earlier breaks a working login, and only
`claude /login` recovers it.

Manual, on macOS, with real logged-in accounts and a fresh backup of
`~/.claude.json`:

1. `kae add --no-login claude <current-account>`
2. log in to the other account with the official CLI, `kae add --no-login` it
3. `kae use claude <first>` / back, verifying upstream CLI identity each
   time and `git`-diffing `~/.claude.json` for non-allowlist drift
   (`/oauthAccount` **is** the allowlist there; `projects`, `mcpServers`,
   onboarding and cache keys must be byte-identical)
4. `kae rollback` and verify identity returns

For claude, also confirm the identity cache tracks the credential, because a
correct token with a stale cache is the exact failure this switch exists to
prevent: after step 3, `~/.claude.json` `oauthAccount.emailAddress` must name
the account just applied, and the live token must resolve to the same account —
`curl -s -H "Authorization: Bearer <accessToken>" \
https://api.anthropic.com/api/oauth/profile` reports `account.email`. Do not
substitute "claude will fix it on the next run": it will not while its 24h
profile cache is warm (docs/ADAPTERS.md).

**Verifying identity means launching a fresh tool process and confirming it is
actually authenticated** — e.g. `claude -p "say hi" </dev/null` returns a
reply, not "Not logged in". Hash-comparing the stored credential or relying on
a still-running session is **not** sufficient: the payload can be byte-correct
yet unreadable by the tool (a re-serialized keychain payload, or one written by
a process outside the item's ACL, makes Claude Code report "not logged in"
despite an intact token).

For copilot (active-account pointer, all platforms — kae never touches the
per-account keychain tokens, only `~/.copilot/config.json` `/lastLoggedInUser`,
so it is safe on macOS):

1. `kae add --no-login copilot <current-account>`
2. `kae use copilot <account>`, then `git`-diff `~/.copilot/config.json`: only
   the `/lastLoggedInUser` value changes (re-compacted to one line is expected
   and harmless); the leading `//` comments, `trustedFolders`, and
   `loggedInUsers` must survive.
3. `kae rollback` and confirm the leading `//` comments still survive — this
   exercises the JSONC restore path (a backup whose JSONC flag was dropped
   patches through the plain-JSON path and fails on the comments).

copilot has no `whoami`/`status` subcommand, so the fresh-process auth check is
a non-interactive prompt: `copilot -p "say AUTH-OK" --no-color --allow-all-tools`
returns a reply when authenticated, an error/login prompt when not. The CLI
emits ANSI/spinner control codes, so strip them
(`sed 's/\033\[[0-9;]*[a-zA-Z]//g'`) before asserting on the output. Switching
between two accounts is the optional account-combination check below; with a single
account this release acceptance verifies the verbatim round-trip and comment
preservation.

### Bound-directory credential store (macOS, no login needed)

kae and claude must agree on the keychain service and account for a bound directory.
Run `mise run naming-agreement` from the repository with Go, Python 3.11 or newer,
and the reviewed macOS Claude binary installed. The task runs its refusal and
mismatch controls before comparing independently observed addresses.

The harness in `scripts/namingagreement/` reuses `scripts/smoke-env.sh` inside an
owned temporary directory. It intercepts the production adapter/artifact writer
through `internal/runner`, and observes Claude's reads through a non-forwarding
`security` shim. It refuses missing or unreviewed Claude bytes before launching
them, checks the shim and isolated roots before each case, and rejects missing
observations, mismatches and plaintext credential files. The digest and its
reachability provenance live beside the executable check; updating them requires
the [upstream measuring procedure](../.claude/skills/upstream-auth-drift/references/measuring.md).
An empty log does not establish containment.

This checks the production credential writer, not the full `kae pin` command or
its generated environment. The real-account bind below supplies that wiring and
payload/ACL evidence. Supply **both** `CLAUDE_CONFIG_DIR` and
`CLAUDE_SECURESTORAGE_CONFIG_DIR` from the generated fragment there: passing only
the former asks Claude about a different credential store. The harness does not
relax `smoke-run.sh`'s file-driver guard and is not an OS network sandbox.

This is a naming-agreement check. That the payload itself round-trips is the
separate verbatim/ACL assumption in [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions, and it needs the real keychain and a real
account — so the release run includes the two-account pin: re-bind in a pinned
directory, then launch claude there and confirm it reports the account kae bound.

## Optional account-combination checks

These checks are optional for a release. They are repeatable coverage for an
operator who has the required accounts; an incomplete or unrun checklist does not
block a release. A checked box marks a step that has been measured.

One boundary is not relaxed: the codex per-directory check is optional for a
release, but it remains the mandatory evidence for enabling that capability. Codex
stays in `bindableNotYetDeclared`, so kae warns and writes nothing to a bound
directory's keychain store, until the check passes.

**Copilot two-account pointer selection** (all platforms, two live accounts).
Repeat the Copilot procedure above for both accounts and verify a fresh prompt after
each switch. Only `/lastLoggedInUser` may change; the per-account keychain items and
all other config values remain untouched. Not yet measured.

**Codex keyring two-account round-trip** (macOS, real `Codex Auth` keychain).
Set `cli_auth_credentials_store = "keyring"` in `~/.codex/config.toml`, then:

- [ ] `kae add codex` (no name) on a live keyring login captures under the
      detected account (the `id_token` email / `account_id`), and `account.toml`
      holds no payload — nor a keychain account, which it deliberately does not
      record ([DATA-MODEL.md](DATA-MODEL.md)). The derived item account
      (`cli|` + 16 hex) is observable on the item itself:
      `security find-generic-password -s "Codex Auth"`, attributes only.
- [ ] Log in as a second account; `kae add codex` it.
- [ ] `kae use codex <first>`: a fresh `codex app-server --listen stdio://` answers
      `account/read` (after `initialize` and `initialized`) with the first account's
      email — the verbatim keyring round-trip restored it. `codex login status`
      prints only the login mode (rust-v0.160.1 `codex-rs/cli/src/login.rs` lines
      475 to 478), so it cannot show which account. The item's account attribute is
      unchanged (`security find-generic-password -s "Codex Auth"`, attributes only):
      one codex home has one item whichever account is logged into it.
- [ ] A **second `CODEX_HOME`** logged in at the same time still is afterwards:
      `account/read` on a fresh `CODEX_HOME=<other> codex app-server --listen
      stdio://` reports its own account (not `codex login status`, which shows only
      the login mode). It catches a switch that deletes the service's item by service name alone. The login-free half is covered by
      `TestKeychainCodexHomesCoexist`; this checks the real keychain.
- [ ] The payload read works without a keychain prompt. **Open**: codex writes its
      item through the Rust `keyring` crate (Security.framework directly, not
      `/usr/bin/security`), so whether `security -w` is in the item's ACL
      trusted-application list is unverified — if it prompts, the keyring driver
      needs the prompt documented or an ACL fix.
- [ ] No token value ever appeared in `kae` output, `--json`, or `account.toml`.

**Cursor full credential set** (macOS, two live `cursor-agent` logins):

- [ ] `kae add cursor <name>` records `access_token` and `refresh_token` present;
      `api_key` present only for an api-key login.
- [ ] After `kae use cursor <other>`, `cursor-agent status` reports
      `authenticated` (not `partially-authenticated`) **and** the other account,
      and `security find-generic-password -s cursor-refresh-token` (attributes
      only) shows an `mdat` newer than the switch.
- [x] A snapshot captured before the set was switched (no `refresh_token` entry,
      e.g. by deleting that key from `account.toml`) refuses the
      switch naming `kae add --no-login cursor <account>`, and the live items are
      unchanged afterwards.
- [ ] With an api key configured on one account only: after switching to the
      account **without** one, `cursor-api-key` is absent (kae removed it) rather
      than still holding the other account's key.

**codex per-directory keyring bind** (macOS, two codex homes; this is the
capability-enablement check that must pass **before** codex is dropped from
`bindableNotYetDeclared` in
`TestKeychainDirBindableMatchesTheItemIdentity`). The account derivation is measured
([VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions); the whole
round-trip has not run. The failure it would hide is kae writing an item under an
account codex does not look up from that directory:

- [ ] With `cli_auth_credentials_store = "keyring"` and two captured accounts,
      `kae pin -i <profile>` in a scratch directory reports no unisolatable-credential
      warning for codex, and
      `security find-generic-password -s "Codex Auth" -a "cli|<16 hex of sha256 of
      the realpath of the pin config dir>"` (attributes only, hash computed with
      `shasum` outside kae) finds the item.
- [ ] In that directory, with mise active, `account/read` on a fresh
      `codex app-server --listen stdio://` names the bound account — the check
      that kae's account and codex's agree (not `codex login status`, which shows
      only the login mode).
- [ ] The **global** `Codex Auth` item is untouched: its account attribute still
      resolves from `~/.codex` and its login still works outside the directory.
- [ ] `kae pin -s <profile>` in the same directory: the isolated store's item is
      gone (attributes probe returns not-found) and codex in the directory now reads
      the shared store's item.
- [ ] `kae unpin --purge`: both are gone, the global item survives, and the store
      directories remain.

Account choice for every optional check is § Real-Machine Acceptance's precondition
above, not a separate rule.

Never run real-machine acceptance or an optional account-combination check with
uncommitted work in progress in the live tool sessions.

## Original-store preservation

Use the session protections in § Real-Machine Acceptance (release only). For an
application change to preservation, test the candidate against a bound Claude
credential on macOS after the relevant sessions have stopped. Keep secret bytes
out of transcripts and repository files; compare payloads privately or by digest.

1. Record the original binding, addressed keychain item and credential digest.
   Run the candidate's `kae relogin claude` in that bound directory. Confirm that
   its preservation record exists before the upstream login can replace the item.
2. Complete the login or abort it deliberately, recording which case was exercised.
   Compare the stored pre-login copy with the original digest. An unchanged retry
   must reuse the matching record rather than consume another generation.
3. If login changed the credential, restore the original record without launching
   the upstream tool against it, confirm the original bytes are in the original
   store, then restore the displaced current copy. Leave the latest login in place.
   If login was aborted without a change, a same-copy restore checks addressing
   without replacing the credential with another generation.
4. Check list JSON for non-secret metadata and unknown ownership, preview deletion,
   and verify non-interactive deletion requires explicit acknowledgment. Do not
   delete the only record needed to return the operator to the pre-test state.
5. Record the candidate revision, upstream version, backend, exercised login outcome
   and restoration result here. Failed/preflight-refused paths, history pruning,
   quota and interrupted persistence also have isolated synthetic tests; do not
   describe those as a live upstream login. Codex's dynamic store resolution is
   covered by its synthetic adapter/command controls unless a live Codex run is
   explicitly recorded.

## Applicability for a maintainer-only release

A release that changes only maintainer tooling may reuse recorded live-account
acceptance for unchanged application behavior. Compare the candidate with the
accepted revision: relevant application sources, dependencies and build inputs
must be unchanged, apart from the reviewed version literal and its report test.
Confirm the reviewed upstream version and driver mechanism, and run the installed
behavior audit. Compare artifact digests when the earlier record contains them;
without an earlier digest, record version-level agreement rather than claiming
identical bytes. A contrary incident, relevant drift, changed assertion or unclear
impact requires the affected live check again, with the session protections in
§ Real-Machine Acceptance (release only).

Record which original results are reused, their original revision/date and the
release tag or commit whose ACCEPTANCE.md still holds them (a later release
removes the earlier candidate record), the comparison and its limits. Reuse is not a new live run or assurance that a current
login is healthy. Re-run affected maintainer checks and isolated smokes; verify the
newly published artifacts and installer. Application changes still require the
affected live acceptance before release.

## Credential-expiry observation — does `refreshTokenExpiresAt` predict the login's death? (**open**)

**If claude has just asked for a login it did not ask for before: read that account's
`relogin_by` out of `kae ls --json` before you log back in** ([CLI.md](CLI.md)
§ Credential freshness in listings). Logging in first destroys the measurement. What to
record is below.

**What the vendor documents, and it is worth having:**

> "Claude Code tried to renew your saved claude.ai or Claude Console login and the
> OAuth service rejected the stored refresh token, so Claude Code cleared the saved
> credentials. After that, each request stops locally before it reaches the API,
> because **only `/login` can create new credentials**."
> — [Login expired](https://code.claude.com/docs/en/errors#login-expired)

That settles the **consequence** half: a rejected refresh token ends in an interactive
login, with no automatic recovery, and the failed refresh clears the credential —
which is the behaviour kae already models as the tombstone (`Revoked`). So
`credential_stale`'s *remedy* (name the tool's login flow first, re-capture second) is
corroborated.

**What it does not settle, and what this gate is actually for:** that kae's locally
cached `refreshTokenExpiresAt` accurately predicts *when* that rejection happens. That
timing claim is what `credential_stale` and `credential_expiring` both rest on, and no
vendor page states it. It is settled only by a dated observation:
[ADAPTERS.md](ADAPTERS.md) § Verified Upstream Versions is explicit that kae depends
on undocumented upstream *behaviour*, and that where docs and the binary disagree the
binary wins.

**This is an observation to record when it happens, not a run to schedule.** It
blocks no release and stays open.

**Do not apply § Real-Machine Acceptance's account precondition here.** This observation
applies nothing and provokes nothing, and its "re-capture with `kae add` immediately
before the run" half destroys the record: the deadline under test is the one the
*existing* capture holds, and re-capturing replaces it.

**Either of two moments produces a record — whichever happens, it is the only one.**

1. **claude asks for a login it did not ask for before.** Record which account; the
   deadline kae was reporting for it; the moment of the refusal; and whether that copy
   had been switched to, or run under, since it was captured.
2. **the reported deadline passes and claude keeps serving.** Record the same first
   two, and how far past it the session went on working.

**The deadline is not in `kae doctor --json`**, which prints one only inside the two
freshness codes' messages — so doctor is silent about a snapshot still reading `ok`,
and that is the refusal earlier than the lead-time window, the under-warn outcome below.

The last item of record 1 is what decides whether it measures anything: a copy the tool
refreshed after capture is not the copy whose deadline was recorded, so the interval
compares two different things. Note the claude version, since this is an undocumented
upstream behaviour like every other in
[VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions.

**Every one of these is a result, and the under-warn case is the one with user harm.**
A refusal near the recorded deadline confirms the timing claim `credential_stale` and
`credential_expiring` rest on. A refusal well *past* it, or record 2, means
`refreshTokenExpiresAt` is pessimistic and kae **over**-warns. A refusal well *before*
it means kae **under**-warns — it was reporting `ok` for a login already dead, which is
the direction a user cannot see coming and cannot work around.

**A scheduled run needs an aged specimen**: capture immediately after a `/login`,
then leave that account untouched past `relogin_by` while working in another. An
account in rotation is refreshed before its deadline arrives, so this needs a spare
account nobody works in; without one, the opportunistic record above is what is
available.

## v0.28.0 candidate

At `a10c8869` (the version bump on top of the merged implementation),
`mise run check`, `mise run audit`, `mise run goreleaser-check` and
`mise run release-evidence` exited 0, as did the Desktop module's vet, tests
and build on the merge before it.

The candidate adds the `exhausted` quota status and the `credits` and
`stop_kind` row fields (CHANGELOG). Its isolated evidence is the Go suite:
`internal/cmd` holds the status, pick and one-account cases, the stop-kind
table validated against `kae schema`, and redaction through the root for
`quota list`, `quota pick --explain` and `--account`; the adapter cases parse
`rateLimitReachedType` and `credits` against the App Server schema of Codex
0.179.0. Two tests were checked by mutation: moving the `hasCredits` branch ahead
of the depleted check in `credits()`, and dropping the elapsed five-hour mark
from `decodeSavedUsage`, each failed its test.

A build of the candidate read the operator's saved quota on 2026-12-20 without
writing it. `kae quota list --tool claude --json` and `--tool codex` exited 0;
every row read `available` (none had a required window at zero) and `credits`
`unknown`, with no `stop_kind`. The Codex rows were `unknown` because their saved
App Server receipts were written by v0.27.0 without the new members, which the
candidate reads as `unknown` as designed; `kae quota pick --tool codex --explain`
showed the same row fields. A Codex row with a live `rateLimitReachedType` and a
row at zero were not observed.

The same day, before the candidate, the five-hour history of the active Claude
account crossed a reset: the previous period ended at its reset with its last
observation at 32%, the next period started as a separate period, and
`if_previous_period_repeats` read half an hour before that reset had projected
32% through its last segment five minutes before the reset. One period is not yet a measure of how often the previous
pattern repeats.

### v0.28.0 publication

The tag is on `fa759188`, which follows the candidate with the changelog,
release summary and this section's candidate record only. `main`'s CI passed
every job (check, linux-arm64 and darwin-arm64). The release workflow for
`v0.28.0` (run 50609430826) passed all five jobs: check, building the Desktop
app, release, and signing the published Desktop launcher and the published
archives. `KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify -- v0.28.0`
returned `success` using Packslip 1.12.1 and mise 2026.12.2; it verified the
three CLI archives, the Desktop ZIP and the launcher archive, and refused a
foreign signer identity.
