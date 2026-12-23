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

**Accounts for every check in this section and in § Optional account-combination checks:**

- Use a throwaway or second account, never one you are working in. Each check
  applies a capture-time snapshot to a live credential store, and a refresh
  rotates the single-use refresh token, so of two stores holding one account's
  credential the one that did not refresh last is dead, and offline it looks
  healthy ([VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions).
- Re-capture with `kae add` immediately before the run, so the applied snapshot
  is live. A snapshot captured days earlier breaks a working login, and only
  `claude /login` recovers it.
- The one exception is the shim procedure of § Bound-directory credential store,
  which needs no account; its closing two-account pin still needs this.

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
§ Credential freshness in listings). Logging in first destroys the measurement. The
deadline is not in `kae doctor --json`, which prints one only inside the two
freshness codes' messages.

This checks whether kae's cached `refreshTokenExpiresAt` predicts when the provider
rejects the refresh token, the timing `credential_stale` and `credential_expiring`
rest on. No vendor page states it; the vendor's
[Login expired](https://code.claude.com/docs/en/errors#login-expired) page documents
only the consequence: a rejected refresh token clears the saved credentials, and
only `/login` creates new ones. It blocks no release and stays open. Record it
when it happens, or measure it with the scheduled form below. Do not re-capture
an existing copy first: the deadline under test is the one that capture holds.

Record whichever of these happens, with the claude version:

1. **claude asks for a login it did not ask for before:** the account, the deadline
   kae reported, the moment of the refusal, and whether that copy had been switched
   to or run under since capture (a copy the tool refreshed after capture is not the
   one whose deadline was recorded).
2. **the reported deadline passes and claude keeps serving:** the account, the
   deadline, and how far past it the session went on working.

A refusal near the deadline confirms the timing. A refusal well past it, or record 2,
means kae over-warns. A refusal well before it means kae under-warns: it reported
`ok` for a dead login, the direction with user harm.

**Scheduled form**, with a spare account nobody works in (an account in rotation is
refreshed before its deadline):

1. `/login` the spare account and capture it with `kae add` immediately.
2. Leave it untouched, with no switch to it and no run under it, past the
   `relogin_by` that `kae ls --json` reports, while working in other accounts.
3. Run one `claude -p` under it and record record 1 or record 2 above.

Which outcome of step 3 could cost a working credential is not established.

## v0.29.0 candidate

The candidate changes application behavior, so § Applicability for a
maintainer-only release does not apply. A row reads "not run" until its result is
recorded here with the exact revision; a check left out needs the operator's
decision, recorded in its row. The installer, the release workflow, its signer and
`.goreleaser.yaml` are unchanged since v0.28.0
(`git diff --stat v0.28.0..HEAD -- scripts/install.sh scripts/packslipverify .github .goreleaser.yaml`
lists only the version literal in `fixtures.go`), so the signer checks of
[RELEASE.md](RELEASE.md) § Release procedure are not due.

### Observed before the candidate

On the operator's Mac on 2026-12-23, with builds before the version bump:

- At `9564410d5`, an earlier separate Codex history was merged into the shared one, and
  every conversation file matched.
- At `b2575cdce`, `kae resume codex` showed the list. The operator chose a conversation that another
  account had started, sent a message and got an answer.

### Checks by machine, without an account

| Check | Result |
|---|---|
| `mise run check` (with the Desktop module) and `git diff --check` | passed at `6e31b85bb` |
| `mise run audit` (network for the vulnerability data; reads the installed tools) | passed at `6e31b85bb` |
| `mise run goreleaser-check` | passed at `6e31b85bb` |
| `mise run release-evidence` | passed at `6e31b85bb` |
| `mise run release-smoke` ([VALIDATION.md](VALIDATION.md) § Completion real-machine smoke (required before release) and § Real-machine smoke for the per-account store (required before release)) | passed at `6e31b85bb` |
| `mise run tui-e2e`, every scenario | passed at `6e31b85bb` |
| `bash scripts/smoke-run.sh` for the changed surfaces: `## Smoke Checks`, `## Lead time`, `## Harvesting a credential`, `## Conversation resume preview`, ``## `kae relogin` and``, `## Automatic selection and diagnostic lists`, `## Due-account relogin preview` | passed at `6e31b85bb` |
| After the push of `main`, before the tag: CI on that commit, `check.yml` and both arm64 jobs of `platforms.yml` | passed at `79ab8cbdd` |
| After the tag: `KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify -- v0.29.0` | passed on 2026-12-24 with a zero minimum release age, which is not a default-policy pass |

### Checks on this Mac, without a login or a switch

| Check | Result |
|---|---|
| `mise run naming-agreement` (needs the reviewed Claude binary) | passed at `6e31b85bb` |
| `KAE_CODEX_UPSTREAM=<absolute path of codex> go test -count=1 -run '^TestUpstreamActiveTurnCount$' ./internal/adapter/codex` (temporary home, no login) | passed at `6e31b85bb` with codex 0.179.0 |
| A candidate build reads the live accounts: `kae ls`, `kae status`, `kae doctor`, `kae resume codex --json` | passed at `6e31b85bb`: each exited 0 |
| [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions: `kae doctor` names a tool with `upstream_version` when its rows are due; cursor is out of scope ([PRODUCT.md](PRODUCT.md) § Tool Tiers). Work those rows and record them again in one commit. A row that needs a login belongs to the operator's checks | claude was due and is recorded on 2.1.355 at `0e92ee5cc`; its rows that need a login were not run |

### Checks that need the operator

Accounts and session protections are those of § Real-Machine Acceptance (release only).

| Check | Passes when | Result |
|---|---|---|
| Claude with two accounts: the numbered steps of § Real-Machine Acceptance (release only) | A fresh `claude -p` answers as the expected account after each switch and the rollback, and `~/.claude.json` changes only in `/oauthAccount` | in part, at `1edb78ab3`: a switch and the switch back each exited 0, `claude auth status` was signed in after both, and the only changes were `/oauthAccount` and the settings reference, which returned to their first values. By the operator's decision no message was sent, so no fresh `claude -p`; the rollback was not run |
| Copilot with one account: the numbered steps of the same section | A fresh prompt answers, only `/lastLoggedInUser` changes, and the comments of `config.json` survive the rollback | left out by the operator, 2026-12-24 |
| The two-account pin of § Bound-directory credential store (macOS, no login needed) on the real Keychain | `claude` in the pinned directory reports the account kae bound | left out by the operator, 2026-12-24 |
| § Original-store preservation with a bound Claude login | The restored login has the digest recorded before the re-login, and the latest login is live at the end | left out by the operator, 2026-12-24 |
| `kae use codex <account>` with the shared daemon, once idle and once during a turn | The idle switch applies; the other waits until the turn ends and does not interrupt it; a fresh Codex then uses the new account | in part, at `47b26777b`: an idle switch and the switch back seconds later each restarted the daemon, which then used the first account again. At `1edb78ab3` the switch back had left it on the other account with a warning, fixed since. No message was sent and no turn was running |
| `kae relogin claude <account>` for an account with settings of its own | It is not stopped by them, they are in the new store, and `kae ls` shows the new deadline at once | left out by the operator, 2026-12-24 |
| Ctrl-C during `kae run -s codex <account>` and during the login of `kae add --restore` | The previous login is live again and works in a fresh process | left out by the operator, 2026-12-24 |
| ChatGPT app of another account: the list, a message in another account's conversation, then `kae app rm` | The app lists the shared conversations and gets an answer, and after the removal the shared app still lists and opens them | left out by the operator, 2026-12-24 |
| Menu-bar app: a shared Claude switch, a switch during a Codex turn and a stopped switch | The first two end on the chosen account; the stopped one names its reason, what it left and the next step | left out by the operator, 2026-12-24 |

| Approval | Given |
|---|---|
| The version v0.29.0 and the push of `main` | 2026-12-24 |
| The tag, after the checks above and CI | 2026-12-24 |
