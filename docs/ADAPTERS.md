# Tool Adapters

This document defines, per upstream tool, what shared switching changes and what it
must preserve. The allowlists here are the normative contract; the adapters
implement exactly this and refuse anything outside it.

Upstream credential layouts are not stable public APIs. Every adapter must
guard on the expected structure (`kae doctor <tool>` reports what was
detected) and refuse to write when the live layout is unrecognized
(exit code 10, `unsafe operation refused`).

**How much surface a tool gets is a tier decision**, and which tool is which is
stated only in [PRODUCT.md](PRODUCT.md) § Tool Tiers — read it there rather than
inferring it from this document. The tier decides which *modes* apply
(§ Isolation below), never which guards apply: every allowlist, refusal and
structure guard in this document holds identically for all six tools. A gap
recorded against a tier-2 tool here is a description of that tool, not a task.

## Claude Code

The explicit quota read uses installed Claude Code's default native login and
its structured Agent SDK usage control request or the earlier structured
`/usage` result. The explicit and managed SDK reads share a minimum version.
The explicit read also accepts some older releases. It sets `CLAUDE_CODE_TMPDIR`
and `TMPDIR` to the private work directory. The adapter validates each supported
usage window individually. Listings and watch can use the managed-store read
when the saved request cannot start or returns HTTP 401. The managed-store
read runs the SDK request in a new
configuration directory with `CLAUDE_SECURESTORAGE_CONFIG_DIR` set to the store,
and returns the identity digest of the profile the client wrote there. The
client's HOME is a private directory whose only entry links
`Library/Keychains/login.keychain-db` to the login user's exact login
Keychain. In 2.1.339 fixture trials with a disposable database, the system
`security` tool resolved that link as the login and default store for the
item read and for a renewal's write. The worker verifies that route and the selected item before the client starts
and after it exits, and rejects the result if the link changed. Claude Code
may renew its own login. The collector keeps the previous reading when the
Keychain revision changes and checks the new revision on the next eligible
read. The client runs under kae's detached `__claude-store-quota` worker, which outlives
the caller. It keeps the input open after the quota reply while the client, or
an owner it cannot attribute, holds the store's `.oauth_refresh.lock` with its
`.owner` record, as observed on 2.1.339. It rejects the result if either
remains after the worker finishes supervising the group. A renewal held by
a process group member counts as the client's while the leader is running or
exited and unreaped. If the runner confirms the client's known group has no
live members, a leftover renewal lock no longer blocks the worker from
closing the exchange. After the client group stops, the worker checks the
private paths where a plaintext credential may have been left, even if the
SDK exchange failed. A confirmed entry at one of those paths has a dedicated
rejection reason. The worker does not read its contents.
An explicit null reset carries the percentage with an unknown reset. An invalid
meter can be omitted while the other window remains available in an unambiguous
report. See
[kae quota](CLI.md#kae-quota-semantics) for version eligibility and output, and
[Quota collection](SECURITY.md#quota-collection)
for subprocess and retention boundaries.

The quota version check applies to this read alone. The
[Verified Upstream Versions](#verified-upstream-versions) table covers the
adapter's other upstream assumptions.

The adapter distinguishes an unavailable client, an unsupported verified
version, a version check that did not answer in time, a login Keychain item
the store-read worker could not verify before starting the client, an
unverified subscription login, and an unavailable usage result.
These failures omit subprocess output.

The quota watch uses the saved access token's deadline when deciding whether
it can send an authenticated request. It can report a confirmed expired access
token independently of any refresh token or saved re-login deadline. See the
[watch stream contract](CLI.md#watch-stream).

[Claude browser login verification](CLI.md#claude-browser-login-verification)
uses the `BROWSER` delegate in Claude Code 2.1.339 or later on macOS.
The child has a
disposable home and separate `CLAUDE_CONFIG_DIR` and
`CLAUDE_SECURESTORAGE_CONFIG_DIR` directories. A private `security`
command reports the item absent on reads and refuses writes. This causes
the verified CLI to save through its own file fallback. The adapter
accepts an official HTTPS authorization URL with a loopback callback.
It reports the end of the official login wait before checking subscription
sign-in from the expected configuration directory and owner-only file
permissions, then removes the temporary store. It returns the email and, when the new
login contains a user and an organization, a digest for comparison with
the registered capture.

### Claude login maintenance and ordinary launches

The maintenance design keeps the normal Claude launcher and existing
credential store. Claude Code handles access-token renewal during ordinary
use. For renewal of the stored subscription sign-in, use the official
browser login in the selected store. Before launching it automatically, the
maintenance worker must identify the exact backend and address and rule out
unresolved routing or a competing writer. A local settings scan and the
`configDirectory` field alone cannot prove the secure-storage route.

For the managed macOS renewal check, kae uses the [exact Keychain address](CREDENTIAL-RULES.md#exact-keychain-address-for-an-unattended-read)
and the [silent read boundary](SECURITY.md#unattended-keychain-reads). The
login Keychain must match the OS user's home and the ordinary user
preference scope. The search targets one store and an exact service and
account. The selected login's grant is read through `/usr/bin/security` with
a time limit, and its `accountUuid` and `organizationUuid` must equal the
selected directory's `oauthAccount`; comparison items use the in-process
reader. Scheduled browser renewal checks the selected and new login items
without reading their passwords, unless a rejection of the selected login is
recorded; it then reads both through `/usr/bin/security` to move the new login into
the signed-out item. It requires a unique match and refuses
file fallback. Before selecting a successor, verify that the persistent item
reference and modification time still match the item whose deadline Claude
reported. Read the deadline after the item's recorded second has ended.
Cleanup addresses the same verified Keychain explicitly.
Other routes and Claude's file fallback require separate evidence.

The adapter retains whether the official status returned an expiry estimate,
explicit null or an absent field. A scheduled check or a normal managed launch
can publish a revalidated date or explicit null for the verified shared-config
selection. Launch uses the existing preflight status response. It skips
publication when the exact Keychain item revision or account selection cannot
be confirmed. The date is the official client's latest expected sign-in end.
See [Claude shared-config relogin](CLI.md#claude-shared-config-relogin).

For an ordinary global login, the scheduled worker can read the stored
sign-in estimate from the verified default Keychain item using the same
silent reader. It checks the global registration, compares the live refresh
grant to its saved capture within the helper, and revalidates the item
revision before saving an observation. A rotated grant without a match
leaves the ordinary reminder unavailable. The date comes
from Claude's `refreshTokenExpiresAt` field. The reminder can route a manual
`kae relogin claude` outside a binding to the verified global account.

An open Claude session can refresh credentials while the official login
command fails or is cancelled. The global re-login runs its usual
attribution and freshness checks. When they pass, it leaves the live store
as it stands. Capturing requires exit code zero from the official command.

The consented status read can get the default-store estimate from stock
`claude auth status --json` when it verifies the ordinary route, the current
global registration agrees with the local identity cache, and the Keychain item
revision remains stable. The command runs from an empty
temporary directory with the storage overrides unset. The adapter checks the
reported configuration directory and first-party sign-in before returning
the date. The status report can display the date beside the matching
registration even after normal credential rotation. The match describes
the local identity record and the default store used for this observation.

After approval, read the selected store again and verify the registered
identity and a later sign-in deadline before reporting renewal. A JSON named
global relogin compares official status reads taken before the login and after
the capture. Each read runs only after the ordinary observation's route and
identity checks pass and the default Keychain item settled in an earlier
second. It counts only when the item stays the same around the command.
The comparison authorizes no write and does not qualify the store for
unattended renewal. A reviewed Overview start launches the official login
only while its apply route is enabled, the exact default Keychain item probe
succeeds, the Claude executable resolves and the review still matches after
the status read. It resolves the Claude executable once and uses that absolute path for the
status reads and the launch. It reports success only when Claude's live account
record has a provider account ID and email, and its digest matches the
registration. The digest includes the organization when the record supplies
one. Kae verifies and saves the same profile value, and uses its email for
the capture metadata. The Chrome opener
checks the review again and refuses any page other than the recognized
approval page. In-flight
work and existing sessions may still hold the previous credential. Leave
their lifecycle to Claude Code and report when live adoption is unverified.
The backends differ: with stock 2.1.332 (2026-12-02 and 2026-12-07, fictional
credentials and a loopback provider), an open process used a new credential or a
`kae use -s` switch on its next turn on the file fallback, and on a scoped
Keychain item on a turn about 32–34 seconds later. The production Keychain and a
switch during an in-flight request are untested. See [ROADMAP.md](ROADMAP.md#authentication-maintenance)
for the remaining verification.

### Live auth locations

| Platform | Credential storage |
|----------|--------------------|
| macOS | Keychain generic password, service `Claude Code-credentials`; payload is JSON containing `claudeAiOauth` |
| Linux | `~/.claude/.credentials.json` (mode `0600`), key `claudeAiOauth` |
| Windows | `%USERPROFILE%\.claude\.credentials.json` (Windows is not a supported release platform) |

`~/.claude.json` is **mixed state**: it contains `projects`, `mcpServers`,
onboarding, cache keys, and `oauthAccount`. kae switches `/oauthAccount` — the
identity claude displays — and nothing else in that file, by JSON pointer only.
The credential is still claude's sole *auth* artifact; the identity cache is
switched for correct attribution, because claude's **self-heal of it is
TTL-gated, not unconditional**:

- on startup it refetches the profile and rewrites `emailAddress` (and
  `profileFetchedAt`) only when the cached object is incomplete **or** its
  `profileFetchedAt` is more than **24h** old;
- a **token refresh** renews `profileFetchedAt` and the org/plan fields but
  rewrites neither `emailAddress` nor `accountUuid`;
- `claude /login` rewrites `accountUuid` / `emailAddress` / `organizationUuid`
  unconditionally — the TTL does not apply to it.

Since a credential in daily use refreshes well inside 24h, the cache is
effectively never stale and a switched token would leave the previous account's
identity on screen indefinitely (measured on Claude Code 2.1.220).

After official sign-in, Claude Code can save the provider's user and
organization IDs and granted scopes beside the credential in
`claudeAiOauth`. `ParseOAuthCredentialAttribution` reads those fields from
the bare or wrapped payload. Account quota history requires them to verify
continuity across captures. Named global re-login also uses those IDs
to check the exact credential and profile it would capture.
Both recaptures and `kae add` into an existing account ask the adapter's owner
comparison (`OwnerComparer.CompareOwner`) whether the live credential belongs to
the account whose snapshot it would overwrite, as for codex in § Recapture
attribution: when both payloads carry both IDs, either ID different is Different
and both equal is Same; a payload without them is Unknown. It decides from the
credential alone, so it refuses another account's credential even when the live
identity record is absent, which the identity-record comparison takes as no
evidence. It assumes a renewal keeps both IDs, a row of [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions. `kae doctor` reports a snapshot whose saved
credential's IDs name another account than its identity record
(`credential_owner_mismatch`, [CLI.md](CLI.md) § `kae doctor --json`).
See [Quota history](DATA-MODEL.md#quota-history). Stock 2.1.339 against a loopback
provider (2026-12-10) saved both IDs at sign-in and neither after a refresh
exchange whose provider omitted account metadata, while still reporting a login;
the live provider and Keychain storage are unchecked.

Two consequences of the TTL that are easy to misread as an upstream change:

- **A switched identity's lifetime is its snapshot's.** kae applies the
  `profileFetchedAt` that was live at capture time, so applying a snapshot older
  than 24h makes claude refetch on its next start — and write the right email for
  the applied token by itself. kae's switch is what makes the identity correct
  *immediately*; a stale-but-correctly-switched snapshot converges either way.
- **Comparisons of that payload must be keyed, not byte-exact.** The refetch
  rewrites `profileFetchedAt` and the plan fields, so only the identifying keys
  may be compared when asking "is the live identity still the one kae applied?".
  The adapter declares them on the spec (`IdentityKeys`: `accountUuid`,
  `emailAddress`, `organizationUuid` — exactly what `/login` writes and a refresh
  does not), and `doctor identity_drift` compares only those. A credential is
  still compared byte for byte.

**Switched in every mode.** `kae use` / `kae add` switch the cache, and so do the
per-directory materializers (`writeDirIdentity`, alongside the credential and only
after it succeeds). Isolation modes point `CLAUDE_CONFIG_DIR` at a kae-owned
directory, where claude keeps its cache at `<dir>/.claude.json`, so that is where
the bound account's cache is written. A snapshot with no recorded identity applies
as **absent** — the cache is removed and claude refetches it — never left naming
the account the bind replaced.

**That file is therefore private in a bound directory, by denylist**, and the
reason is not shared by any other entry: a directory cannot both name its own
account and live-share the file that records which account it is. Where the file
sits depends on the environment — inside `CLAUDE_CONFIG_DIR` when the user sets one
(so an entry of the real home, which `prepareBond` would link) and at
`$HOME/.claude.json` when they do not (so not an entry at all, and never linked).
Denying it makes both configurations behave the same. The cost falls on whatever
else claude keeps in that file — `projects`, `mcpServers`, onboarding, project
trust, and anything it adds later — which is not live-shared into a bond dir
([SCOPE-MODEL.md](SCOPE-MODEL.md) §6).

A guard behind it (`identityTargetEscapes`) declines any per-directory identity
write whose target resolves *outside* the store, warning on stderr and leaving the
credential in place. With the denylist it should not normally be reached; it stays
because the hazard it prevents is severe and reachable by other routes — a
hand-made symlink, `tools.claude.isolated_shared_items` naming the file, a future
tool with a mixed-state file kae has not denied. What it prevents: the pointer patch
resolves a symlink before reading and writing, so the shared file is updated rather
than forked by the atomic rename (an unresolvable link is refused, exit 10). That
is right for a global switch and wrong for a bind, where it would relabel the
**real** home with one directory's account — turning one directory's attribution
gap into a global one.

If `CLAUDE_CONFIG_DIR` is already set in the environment, the adapter uses it
as the live base path — for `.credentials.json`, for `.claude.json`, **and for
the keychain service name**, which claude namespaces as
`Claude Code-credentials-<sha8>` over the raw value of that variable (see
"Credential storage resolution" below). Global shared switching never sets or changes
`CLAUDE_CONFIG_DIR` itself.

`CLAUDE_SECURESTORAGE_CONFIG_DIR` displaces `CLAUDE_CONFIG_DIR` for both
credential stores at once — the keychain service name's hash input and the
`.credentials.json` directory — while sessions, settings and the `.claude.json`
identity keep following `CLAUDE_CONFIG_DIR`. A **non-empty** value is modelled
(`claude.credentialBaseDir`), the same way a user-set `CLAUDE_CONFIG_DIR` is:
that separation is what lets one account's credential be shared by every
directory bound to it while everything else stays private per directory
(§ "Per-account credential store").

Set to the **empty string** it is a different mechanism, not a smaller one: it
removes the namespacing entirely, collapsing every config dir onto claude's one
global item. A bound directory under it runs whatever `kae use` last made
globally active while its fragment and identity still name the bound account, so
the adapter reports the tool as unsupported (exit `5`) for that value alone. kae
never writes it.

`CLAUDE_CODE_CUSTOM_OAUTH_URL` renames both stores a second way: with a non-empty
value the build's OAuth suffix becomes `-custom-oauth`, which goes into the
keychain service name (`Claude Code-custom-oauth-credentials[-<sha8>]`) **and**
into the identity file name (`.claude-custom-oauth.json`). The adapter reports the
tool as unsupported (exit `5`) for the same reason. Unlike
`CLAUDE_SECURESTORAGE_CONFIG_DIR` an *empty* value is harmless — claude tests this
one for truthiness — so the refusal is on a non-empty value only. kae refuses
instead of computing the suffix because its other two values (`-local-oauth`,
`-staging-oauth`) come from the build channel, which a released binary hard-codes
and which no environment variable exposes ([ROADMAP.md](ROADMAP.md)).
The Claude statusline bridge and launch diagnostic leave the account
unattributed for either unsupported namespace.

### Drivers

| Driver | Platform | Switched artifacts |
|--------|----------|--------------------|
| `claude-file-patch` | Linux | `~/.claude/.credentials.json` pointer `/claudeAiOauth`; `~/.claude.json` pointer `/oauthAccount` |
| `claude-keychain-patch` | macOS | Keychain item `Claude Code-credentials[-<sha8>]` payload pointer `/claudeAiOauth`; `~/.claude.json` pointer `/oauthAccount` |

`kae use` and `kae run -s` write both artifacts only off macOS. On macOS a shared
claude switch writes `/oauthAccount` alone and points the user settings at the
account's managed login instead (§ User settings reference), and a claude
`kae run -s` child runs on that login; capture, restore and rollback still go
through the driver ([CLI.md](CLI.md) § kae use Semantics).

### Credential storage resolution

Where claude's credential lives is a **rule**, not a constant, and kae's own
isolation modes are what make the difference visible:

| Credential base dir | Keychain service | Plaintext fallback |
|---|---|---|
| neither variable set | `Claude Code-credentials` | `~/.claude/.credentials.json` |
| `<dir>` | `Claude Code-credentials-<sha8>` | `<dir>/.credentials.json` |

The **credential base dir** is `CLAUDE_SECURESTORAGE_CONFIG_DIR` when that holds
a non-empty value, otherwise `CLAUDE_CONFIG_DIR` — one rule, one place
(`claude.credentialBaseDir`). It decides the credential and nothing else; the
identity file and everything the tool keeps beside it follow `CLAUDE_CONFIG_DIR`
whatever this says.

`<sha8>` is the first 8 hex characters of `sha256` over the value of the
variable, **NFC-normalized** — no path resolution and no cleaning, so `/x/y` and
`/x/y/` are different items. Anything computing the name must hash exactly the
string it puts in the environment; `claude.keychainService` is the only place that
derives it.

The NFC step matters on macOS, where a path component with non-ASCII characters
(a home or `XDG_DATA_HOME`) can come back decomposed: claude normalizes before
hashing, so kae must too, or it writes an item claude never reads. Only the hash
input is normalized — the path itself stays byte-exact so it still resolves on
disk. This is the one thing kae needs `golang.org/x/text/unicode/norm` for.

Reads try the keychain first and fall back to the file. A write goes to the
keychain, and **deletes the plaintext file** when the item was absent
immediately before it. So a freshly materialized directory does authenticate
from a file kae wrote — until the first token refresh, after which only the
per-directory item is read. That is why kae writes the item, not the file, and
removes the superseded copy (see "Per-directory credential store").

**A session without Keychain access runs on the plaintext fallback.** A process
outside the macOS login session — under ssh or mosh, or a server started from
one — gets `security` exit 36 ("User interaction is not allowed") for the login
Keychain. Claude Code started there cannot read its item, so it reads the
fallback file, and its Keychain write fails, so a renewed or new login is written
to the file instead (a fixture that refused the write caused that fallback:
[ACCEPTANCE.md](ACCEPTANCE.md) § Bound-directory credential store (macOS, no login needed)).
Under `claude-keychain-patch` the file is not a kae artifact: kae captures and
restores the item and `/oauthAccount` (a switch writes `/oauthAccount` and the
reference of § User settings reference), and the switch neither writes nor deletes the file, so it
keeps whichever account last wrote it across switches. Claude in such a session then
runs as that account while `/oauthAccount`, `/status` and kae name the selected
one. kae does not start Claude from a session that cannot use the Keychain. A kae
launch of Claude from a session that can use it moves the file into a preservation
record once the file is no longer in use ([CLI.md](CLI.md) § kae run Semantics;
[CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Moving Claude's plaintext fallback into preservation).
What kae reports about it, and where, is owned by [CLI.md](CLI.md) § `kae doctor --json` (`plaintext_fallback`,
`keychain_interaction`), § Claude statusline input and § kae use Semantics (the switch warning); the observed case is in
[ROADMAP.md](ROADMAP.md) § Account attribution and switch clarity.

**Without `USER`, kae keeps the item of the macOS user name and gives `USER` to the
Claude it starts.** Claude names the item's account after `USER`; with `USER` absent or
empty it uses a fixed name instead (measured:
[VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions, the account-attribute
row). A kae started that way (`env -i`, a hook or a job with a cleared environment) uses
the macOS user name, so it finds the logins saved from an ordinary terminal, and sets
`USER` to that name in its own environment, so a Claude it starts on the Keychain reads and
writes the same item. It does not follow Claude to the fixed names: a login written there
is one no ordinary terminal reads. Nor does it read or delete the items there. A Claude
started from the same place without kae still uses a fixed name, which `kae doctor`
(`env_conflict`) and the switch warning say; only the user can set `USER` for it. A
non-empty `USER` is never changed. Two cases give no warning, and kae uses
`claude-code-user` in both: macOS gives no name for the user, where kae sets nothing, and
a user name that Claude does not accept as an account, where kae sets `USER` to it and the
Claude it starts falls back the same way (one started without kae uses `unknown` when
`USER` is absent).

**Neither this formula nor codex's ports to the other tool.** codex hashes
a canonicalized `CODEX_HOME` into the item's **account** under one shared service
(§ Keyring item contract); claude hashes this variable, uncleaned and unresolved, into
the **service** instead. Same idea, two incompatible derivations: each stays in its own
adapter.

The service name also carries the build's OAuth suffix (empty for the production
build, non-empty for a local build or with `CLAUDE_CODE_CUSTOM_OAUTH_URL` set).
kae models the production spelling only; a build with a non-empty suffix is
outside what it can switch ([ROADMAP.md](ROADMAP.md)).

The identity artifact (`oauth_account`) is declared **identity-only**: it records
who is logged in without being part of what authenticates. Losing it is therefore
safe, so a snapshot or backup that has no copy of it — captured before it existed,
or with its payload gone from the secret store — *removes* `/oauthAccount` rather
than failing the switch, and claude refetches the profile from the applied token
on its next run.

**An account captured before this artifact existed keeps working.** Switching to
it removes the stale cache (there is nothing recorded to apply) and claude
refetches the profile on its next start, so the account still displays correctly.
What is missing is only kae's own copy, which matters when claude cannot refetch
(offline) and for the moment right between the switch and claude's next start.

Recording it is a **one-time step per account**: start claude once, *then*
`kae add --no-login claude <account>`. In that order — re-capturing before the
refetch would store whatever account the stale cache still names. `kae doctor`
reports an active account that is still untracked, at `ok` level.

Note what is deliberately *not* done: the switch-away recapture does not adopt a
live identity into a snapshot that has none. It could, and that would migrate
accounts silently — but with nothing recorded to compare against there is also no
way to notice that the live identity belongs to a different account (someone
logged in outside kae), and adopting it would make the wrong identity this
account's recorded truth. A once-per-account manual step is the cheaper trade.

Two more consequences of kae switching a field claude maintains only lazily:

- **`kae add` still requires a credential.** An `/oauthAccount` alone is not a
  login — it outlives a logout — so capture refuses (`auth_missing`, exit 3)
  when the identity cache is the only live artifact.
- **A recapture keeps the recorded identity.** `kae use` refreshes the snapshot of
  the account it switches *away* from, and `kae run -s` refreshes the snapshot of the
  account it ran as, but neither imports the live `/oauthAccount`: it may name a
  different account than the live credential (exactly the drift this artifact fixes),
  and importing it would pin the wrong identity onto that account permanently. Two
  exceptions skip the recapture **entirely** with a warning rather than filing the new
  credential under the old account's name (offline, nothing could detect that
  afterwards — the access token is opaque): a live identity whose *identifying* keys
  changed, which since `/login` writes them unconditionally means the live credential
  belongs to another account; and a live identity that **differs** from the recorded one
  where kae cannot read either as an account record, which proves a change but names
  nobody. The second is worded weaker than the first for that reason, though the
  consequence is the same.
  The one recapture that does import the live `/oauthAccount` is a switch's target
  recapture, and only when it confirms the recorded one
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Recapturing the switch target's own
  live login).
  Two payloads kae cannot read that are **identical** are not an exception, and that is
  load-bearing rather than an oversight: applying a snapshot writes its recorded
  identity into the live cache, so a recorded non-record makes both sides that same
  non-record — and no login can leave that state, because `/login` rewrites the keys.
  Treating it as a refusal logs out `run -s`. `keepSnapshotIdentity` is
  normative, and it is where the ordering of the two predicates is explained; every
  refusal there also owes the caller somewhere for the declined copy to survive
  ([CLI.md](CLI.md) § kae use / § kae run Semantics).

The macOS driver reads and writes the keychain through the `security` CLI via
`Env.Keychain()`, which runs it through `Env.Proc`
([ARCHITECTURE.md](ARCHITECTURE.md) § Layering). The captured keychain item is stored and restored
**verbatim** — the pointer `/claudeAiOauth` is only a structure guard (the
payload must parse as a JSON object containing it; otherwise the driver
refuses), never an extraction-and-re-encode path. Claude Code stores compact,
unsorted JSON and rejects a re-serialized payload, so the bytes must round-trip
unchanged. Because the claude keychain item has `claudeAiOauth` as its single
top-level key, capturing the whole item is equivalent to capturing that key. The one
write that replaces only that key is a relogin into a signed-out managed item
(§ Claude shared-config launch): it takes the member from the approved item and leaves
every other byte, in case Claude Code adds a key.

#### File-driver override

`KAE_CLAUDE_DRIVER=file` forces `claude-file-patch` even on macOS, so the whole
round-trip (capture on `kae add`, restore on `kae rollback`, and apply on `kae use`
where a switch copies the saved login, § Drivers) closes on
`.credentials.json` under `CLAUDE_CONFIG_DIR` with no `security` subprocess and
no real keychain access. It is read inside the adapter's `driver(env)`, so it
applies to both the capture and apply paths; overriding only one side would
break the round-trip. The only accepted value is `file` — any other value is
refused as unsupported rather than silently ignored. This is an **ephemeral
smoke/container escape hatch**: a live macOS claude reads the keychain, not the
file, so persisting it would silently break a real login. The persisted,
explicit opt-in counterpart is `[tools.claude]` `driver = "file"` (claude only;
the env var takes precedence; see [DATA-MODEL.md](DATA-MODEL.md)).

### Preserved (never touched in auth mode)

```text
~/.claude/settings.json        ~/.claude/CLAUDE.md
~/.claude/skills/              ~/.claude/agents/
~/.claude/.credentials.json    -> all keys except /claudeAiOauth
~/.claude.json                 -> all keys except /oauthAccount (projects,
                               mcpServers, onboarding, caches). kae writes only
                               that pointer in a bound directory too, but there
                               the file is <dir>/.claude.json and is *private*
                               (denylisted), so its other keys start from
                               claude's defaults rather than tracking the real
                               home's — see "Per-directory shared bind".
project/.claude/  project/CLAUDE.md  project/.mcp.json
MCP / hooks / permissions / trust state / session history / plugins
```

### Environment conflicts

`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, and `CLAUDE_CODE_OAUTH_TOKEN`
override subscription login inside Claude Code. `kae doctor` warns when any of
them is set, because a switch would silently have no effect.

So does a **host-managed provider**, which is a third credential source rather
than an override of the switched one: with `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`
truthy, Claude Code reads the JSON file `CLAUDE_CODE_HOST_CREDS_FILE` names and
injects its token into the variable `CLAUDE_CODE_HOST_AUTH_ENV_VAR` names —
defaulting to `ANTHROPIC_AUTH_TOKEN`, but the host may name any variable, so kae
warns on `ANTHROPIC_UNIX_SOCKET`, `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`,
`CLAUDE_CODE_HOST_CREDS_FILE` and `CLAUDE_CODE_HOST_AUTH_ENV_VAR` — the mechanism
— instead of a destination a fixed list cannot know. These warn rather than making
the tool unsupported because they do not move kae's stores.

## Codex CLI

The explicit `kae quota codex` command reuses the managed App Server for a
selected private shared-config store and requires the official routing origin
in both account reads. See [quota semantics](CLI.md#kae-quota-semantics).
The provider-enabled watch can use the same principal and quota exchange on
an existing verified managed engine. The adapter reports a completed WebSocket
upgrade independently of the login and quota results. The watch's receipt
time describes when kae obtained the windows. See
[Quota collection](SECURITY.md#quota-collection). The quota result's optional
`ordinaryUsageAllowed` is read as allowed or denied only when it is a JSON
boolean inside that same verified account bracket. A case or snake-case
variant invalidates the result; `null`, an absent field or another type stays
unknown. The adapter can return a verified permission when both optional
windows are unusable. Conflicting measurements still invalidate the response.
The same result's `rateLimits.rateLimitReachedType` and `rateLimits.credits`
are read as part of that measurement ([Codex 0.179.0 schema](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/app-server-protocol/schema/json/v2/GetAccountRateLimitsResponse.json)).
`rate_limit_reached` is a time-based stop and `workspace_owner_credits_depleted`
or `workspace_member_credits_depleted` a credit stop. A workspace usage limit, a
value added later, another JSON type and a case or snake-case variant of the key
are an unknown stop rather than a failed read. `credits` counts as available only
when `unlimited` or `hasCredits` is JSON `true`; a variant key leaves it unknown.
`balance` is not read.

[Browser login verification](CLI.md#codex-browser-login-verification) runs
an owned stdio App Server with an empty temporary file-backed store. It
checks the effective file store and backend configuration before starting
login. It reports the end of the browser wait before the final account
read, which also checks the official origin. Only a confirmed user and workspace can be
compared to the registered capture.

### Live auth locations

Codex keeps everything under `CODEX_HOME` (default `~/.codex`). Credentials
live in `~/.codex/auth.json` or in the OS credential store, selected by
`cli_auth_credentials_store = "file" | "keyring" | "auto" | "ephemeral"` in
`~/.codex/config.toml`. `auth.json` contains only authentication state
(tokens, account id, last refresh), so unlike `~/.claude.json` it may be
swapped as a whole file. Codex's under-development `chatgpt_account_switching`
feature (off by default) lets that file also hold a second saved login under
`other_sessions`. kae's whole-file switch does not model it, so a switch or a bind
refuses (exit `10`) when the live file it would replace, the store it would write or
the saved login it would apply carries `other_sessions`
([CLI.md](CLI.md) § kae use Semantics). Codex reads the exact name, so kae asks for
no other spelling. Codex has no command that removes one saved login: at
`rust-v0.179.0` its app-server offers `accountSession/add`, `list` and `switch` only,
and `codex logout` deletes the store and revokes every saved login, `other_sessions`
included, so that is the only remedy kae names. A whole-file swap is
only known to be safe while the feature is off ([VALIDATION.md](VALIDATION.md) §
Upstream Behaviour Assumptions). Login copies refuse it too
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Login copies). An empty value (`null`,
`[]`, `{}` or `""`) is no second login.

Global shared switching never sets or changes `CODEX_HOME`. If it is already set in the
environment, the adapter uses it as the live base path.

### Drivers

| Driver | Status | Switched artifacts |
|--------|--------|--------------------|
| `codex-auth-json` | implemented | whole `~/.codex/auth.json` (file mode `0600`) |
| `codex-keyring` | implemented | this codex home's `Codex Auth` keychain item (service + derived account), captured and restored verbatim |

Store selection by `cli_auth_credentials_store`, which is **upstream's four-value
enum**, not "keyring or else file":

| Value | What codex does | What kae switches |
|---|---|---|
| absent (the upstream default) or `file` | `CODEX_HOME/auth.json` | the file |
| `keyring` | the `Codex Auth` keychain item only | the item — **macOS only**: kae reads a keyring through the `security` CLI, so elsewhere this store is refused as unsupported (exit `5`) instead of yielding a spec whose every operation fails |
| `auto` | the item when it exists, `auth.json` when it does not | whichever one is live: kae probes for the item (attributes only) and resolves the same store codex will read. Off macOS it resolves to `auth.json` with no probe — that is where codex falls back with no keyring, but kae **cannot verify** that a Linux Secret Service is not holding the credential instead (an open row in [VALIDATION.md](VALIDATION.md)) |
| `ephemeral` | keeps it in memory for one process | nothing — refused as unsupported (exit `5`) |

Anything else, an unreadable/unparseable `config.toml`, and
`[features] secret_auth_storage = true` (which moves the credential into an
encrypted secrets file whose key alone is in the keyring) are **refused** rather
than treated as the file store. Folding every non-`keyring` value into the file
store is the codex-shaped version of the macOS pin defect: kae writes
`auth.json`, codex reads the item first, and every offline guard stays green.

With `auto` and neither store populated, "not logged in" is indistinguishable
from "not yet captured", so `capture` fails with `auth_missing` (exit 3) while
`switch` proceeds — switching to a captured account legitimately creates the live
state. `doctor` and `status` carry the same hint as a warning. A keychain item or an
`auth.json` that cannot be read is neither: `doctor` reports `auth_present` as an
`error` with the cause (exit `1`), as for the other tools, and `status` warns.

The [quota watch file trial](SECURITY.md#quota-collection) uses the file driver
and has its own eligibility checks. The initial watch baseline checks whether
the saved capture is an eligible expired login for the selected account before
marking it pending.

#### Keyring item contract

Source-confirmed; **which release against** is [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions, not a tag here.

- **service** `Codex Auth` — shared by **every** codex home.
- **account** `cli|` + the first **16** hex characters of
  `sha256(canonical CODEX_HOME)`, where canonical means symlink-resolved and
  absolute (`codex-rs/login/src/auth/storage.rs`, `compute_store_key`). kae
  **derives** it (`codex.storeKey`) and never captures it from the live item.
- **payload** the whole `auth.json` JSON (`tokens`, `OPENAI_API_KEY`,
  `auth_mode`, `last_refresh`) — file-mode-equivalent content.

**Every** keychain artifact kae ships is identified by **service + account**, and
kae derives the account from the environment rather than reading it off the live
item: claude's is `$USER` (its own validated rule, falling back to
`claude-code-user`; without `USER`, the macOS user name, § Credential storage resolution),
cursor's the build-time constant `cursor-user`, codex's the hash below.
Preferring the live item's account would make one item created under a stale
account capture every later write while the tool reads the account its rule names. `TestKeychainSpecsAreAccountScoped` refuses a spec that is not
scoped.

For codex specifically the item is identified by **service + account**, and one
service legitimately holds one item per codex home. Every read, write and delete is scoped to this
home's account (`KeychainMatchAccount`); the structure guard is that the payload
parses as a JSON object containing `/tokens`. Identity auto-detection reads that
payload's `id_token` email / `account_id` just like the file store.

A codex switch issues no delete at all — an upsert of one item — because a delete
by service alone removes another `CODEX_HOME`'s login, and a `Codex Auth` item
belonging to another home is not capturable as this home's credential.

Also confirmed in the same file: after a successful keyring write codex
**deletes its `auth.json` fallback**, so a plaintext copy left beside a live item
is a credential nothing reads.

### Resident processes

On codex 0.160.0 (2026-10-06) a running codex kept the credential it
read when it started: it re-read `auth.json` only on its own recovery path and
discarded what it read when the account id on disk differed (its log said
`Skipping auth reload due to account id mismatch`); on 0.160.1 (the same day) a
daemon answered after a switch that it held no account. Upstream declined to let a running session follow
a changed `auth.json` (openai/codex#43010, closed as not planned; read 2026-10-06).
What that leaves running, and how kae reaches each one:

| Process | What kae does |
|---|---|
| managed daemon (`codex app-server --managed-daemon`, controlled by `codex app-server daemon`) | probes the account it holds and restarts it when that differs ([CLI.md](CLI.md) § kae use Semantics) |
| the codex server embedded in the ChatGPT desktop app (macOS) | quits and relaunches the app with consent; it speaks stdio to the app, so kae cannot ask it which account it holds |
| a long-running codex session (an open TUI, `codex resume`) that does not go through the daemon | counts those on a terminal and says how to move one; a fixed warning when it cannot count ([CLI.md](CLI.md) § kae use Semantics, step 6). It neither stops nor restarts one. On codex 0.160.1 (2026-10-06) a newly started `codex` TUI went through the daemon, and after a restart showed the new account and still answered; `codex exec` and an already running `codex resume` TUI did not. A task running in a connected TUI finished before the new daemon started (about 22 s) |

The ChatGPT app can run more than once, each copy with its own home: a ChatGPT app 26.1212.32238
started with `CODEX_HOME`, `CODEX_ELECTRON_USER_DATA_PATH` and `--user-data-dir` uses
that Codex home and that browser data, beside the shared one (observed 2026-12-17).
`kae app` relies on it ([CLI.md](CLI.md) § kae app Semantics). macOS answers the
bundle id for all copies together, so kae quits and relaunches none while one it
started is running.

The count reads which files a codex process has open. On 2026-12-16 (codex-cli
0.177.3, macOS) every codex process held `tmp/arg0-macos/codex-arg0*/.lock` in its
codex home, and one with a conversation also held
`thread-writer-locks/<thread>.lock` there and the conversation's rollout under
`sessions/`. The `codex-arg0` lock names the home, since kae never links `tmp/`. A
rollout does not: a `kae run` process had its rollouts under the real home's
`sessions/`, which its home links. Its home links `thread-writer-locks/` too
(§ Codex shared-config launch), so a writer lock names the home only when no
`codex-arg0` lock is open. The numbered SQLite files of the home (`state_5.sqlite`,
`logs_2.sqlite`) name it when no lock does; a Codex on another home of kae's has the shared
ones open (§ Codex conversations), so for it only the `codex-arg0` lock tells. On the same day one terminal
(codex-cli 0.177.3) connected to a managed daemon (0.178.0) held no writer lock
and no rollout, so it did not count; that is a single observation. Compare these names again when codex moves to a new
minor release: a process none of them fits counts as unknown.

A switch during the outgoing account's in-flight refresh left a mixed file (the new
workspace ID beside the outgoing account's rotated tokens) with codex-cli 0.160.1
(2026-10-07, mock provider); the same fixture preserved the target file with Codex
0.171.0 (2026-11-22). A refresh requested after a shared switch can also make the old
server adopt the target user's login within the same workspace for later turns; TUI
and ChatGPT desktop behavior are unverified. When a mixed file does occur, kae detects it by the conflict verdict below and refuses to file it
under an account ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § When a refusal destroys
instead of preserving; the commands' behavior is in [CLI.md](CLI.md)).

Manual loaded-thread observation is separate from account comparison and lifecycle
handling. It uses the same declared real-home socket with the fixed metadata-only
request path in [SECURITY.md](SECURITY.md) § Existing Codex session observation.
After a shared switch the same run also reads turn status and times and makes a
second account probe ([CLI.md](CLI.md) § Session adoption after a switch).
The offline stable schemas generated from installed Codex CLI 0.169.0 on
2026-11-17 expose `thread/loaded/list` pagination and `thread/read` summaries with
runtime status, cwd and session-tree ID. This is schema evidence, not proof of the
running server's version or live behavior; `Thread.cliVersion` is creation metadata.
The public [App Server documentation](https://learn.chatgpt.com/docs/app-server)
describes metadata reads without resuming; excluded turns do not exclude previews.
The observer's client name is `kagikae_session_observer`, distinct from `kae_probe`;
the initialization effects described under client name apply to both connections.

The turn check before a shared switch uses the same client name and thread
requests, and adds the experimental `server/diagnostics` for its
`core.turns.active` gauge. In Codex 0.179.0 that gauge counts the running tasks of
the whole server process: it rises when a turn's task starts, falls when the task
is dropped, and is listed only after the first one (upstream source,
`core/src/tasks/mod.rs` and `diagnostics/src/lib.rs`, read 2026-12-22). The task is
dropped before the turn's end hooks and its end event are finished, so the count can
read 0 while that cleanup runs; the model's work is over by then. A server
without the method or the gauge is judged by its threads alone. The verdicts and
limits are in
[SECURITY.md](SECURITY.md#active-codex-turns-before-a-shared-switch).

The explicit Herdr source observes the inherited caller's Codex reference rather
than this managed server. Its separate typed projection and scope are defined in
[CLI.md](CLI.md) § Herdr current-pane source and [SECURITY.md](SECURITY.md)
§ Herdr session observation. Source inspection at Herdr v0.9.5 tag commit
`2ecf19a92fc3a7fff75b6ce3655ef04f4625ec01` traces PaneCurrent through protocol Ping
and local socket connection, with connection/mismatch errors returning before
TUI launch. The inspected installed macOS arm64 binary matched that release asset's
published digest. This is bounded Herdr-command evidence, not a change to Codex's
credential-adapter verification metadata or a future-version guarantee.

The adapter implements `ResidentHolder` ([ARCHITECTURE.md](ARCHITECTURE.md)
§ Adapter Interface) and declares:

- **socket** `<CODEX_HOME>/app-server-control/app-server-control.sock`, one per
  codex home, with `CODEX_HOME` canonicalized by the same symlink resolution as the
  keyring item's store key (§ Keyring item contract). On macOS it is a symlink to a
  socket under a per-uid temporary directory. kae follows that symlink rather than
  re-deriving the target's name.
- **protocol** JSON-RPC over a WebSocket on that Unix socket (`GET /` with
  `Upgrade: websocket`). For the credential probe, kae sends `initialize`, the `initialized` notification and
  `account/read` with `refreshToken: false`, and reads the account id from the
  answer's `result.workspaceRouting.chatgptAccountId` (`ParseDaemonAccount`). An
  answer whose `account` is null, whose `workspaceRouting` is null or absent and
  whose `requiresOpenaiAuth` is the literal `true` is a daemon that holds no
  account, which is not the same as one kae cannot read: it compares as `differs`
  with a credential that names an account ([CLI.md](CLI.md) § kae use Semantics).
  Any other shape without a string `chatgptAccountId` is unreadable — an API-key
  login's, and the same nulls with `requiresOpenaiAuth` false, absent or not a
  boolean, which upstream answers for a model provider that needs no OpenAI login
  whatever the credential (`account_state()` in upstream's `provider.rs`, read
  2026-10-06), so a restart would not change it. Per the same source, a daemon whose
  own token refresh failed also answers no account with `requiresOpenaiAuth` true;
  kae then restarts it, and does not ask the restarted daemon whether it now
  holds the account (step 4 of [CLI.md](CLI.md) § kae use Semantics); the next
  switch or `doctor --yes` would read it as `differs` again. A daemon without a cached answer
  asks its backend for the workspace before it answers `account/read`. Upstream gives
  that question 15 seconds and answers its timeout or failure, a login the backend
  refuses (a 401, a refused refresh) and a change of login or configuration meanwhile
  with an internal error (`-32603`). An invalid request (`-32600`) is a ChatGPT login
  without a plan, a Bedrock key it does not support, or a workspace that must be a
  government one (`workspace_routing.rs` of the app server and `provider.rs` of
  the model provider at 0.179.0, read 2026-12-24). On that day a daemon could not be read within two seconds about 6 seconds
  after its restart, and could about 8 seconds later. [SECURITY.md](SECURITY.md)
  § Resident processes owns the limits.
- **client name** `kae_probe`, the `clientInfo.name` of kae's `initialize`. In
  upstream's source a daemon takes the originator of the threads it creates from
  the first client that initializes it under a name other than its reserved ones,
  once per process; those threads carry it in the rollout, in codex's state and in
  their requests to the backend until the daemon next restarts, and a thread whose
  originator is not a first-party client's is not offered the installation of a
  skill's MCP dependencies. Every such `initialize`, first or not, also replaces
  the suffix of the user agent of the daemon's later HTTP requests, with
  `(kae_probe; 0)` for kae's. The first such client also settles the legacy
  automatic login: unless it asks for explicit gateway OAuth, which kae's probe
  does not, it allows automatic login, and a later client that asks for explicit
  login overrides that; what this changes in practice is not established. The
  originator was observed on codex 0.160.1 (2026-10-06): threads took the name of
  the first client that initialized, also when it closed before another client
  started the thread. A client cannot avoid this once it
  connects: the daemon answers nothing but `initialize` before a client has
  initialized, and nothing says beforehand whether the client is the first. The
  answer to `initialize` does say it afterwards: its `userAgent` is built once the
  originator is settled and begins with `<originator>/`. So kae connects only in a
  run that may restart the daemon (including that run's post-switch check when it
  did not restart the daemon), in `doctor --yes` and in a manual
  `kae sessions codex` ([CLI.md](CLI.md) § kae use Semantics,
  [CLI.md](CLI.md) § kae sessions Semantics), does not connect within a switch run
  to the daemon its own restart started (upstream's restart waits for the new daemon to answer under a
  reserved name, so kae's restart leaves it uninitialized), and warns, naming the
  manual restart, when a run that does not restart the daemon finds a `userAgent`
  beginning with `kae_probe/`. What remains: such a run, and `doctor --yes`, which
  does not warn, still leave kae's name on the daemon until it restarts, and any of
  them leaves the user-agent suffix until another client initializes. kae does not
  name itself after another client to avoid it: a client's name would pass kae off
  as that client and attribute threads to it that it did not start, and upstream's
  reserved names that leave the originator unchanged (`codex_app_server_daemon`,
  `codex-backend`) are the daemon's and the backend's own, not an interface offered
  to other clients. Upstream sources (rust-v0.160.1, read 2026-10-07):
  `app-server/src/request_processors/initialize_processor.rs`,
  `login/src/auth/default_client.rs`, `core/src/thread_manager.rs`,
  `core/src/mcp_skill_dependencies.rs` and `app-server/src/message_processor.rs`.
- **account key** the credential's account id, `tokens.account_id` in either
  store (`CredentialAccount`), compared with the daemon's. The key is opaque and never
  printed.
- **conflict verdict** (`CredentialConflict`) whether one payload names one account
  throughout. It decides only for a ChatGPT login, an `auth_mode` of `chatgpt` or none;
  any other mode, `chatgptAuthTokens` included, is Unknown. It compares
  `tokens.account_id`, the id_token's `"https://api.openai.com/auth".chatgpt_account_id`
  claim and the access token's, an empty value or a JWT that does not decode counting as
  absent: fewer than two present is Unknown, any two that differ is a Conflict, all
  equal is Consistent. Why a login codex wrote has them equal is a row of
  [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions. Unknown changes no
  decision. The verdict carries no id. Two emails in one workspace share one workspace
  id, so a file mixing those two is Consistent.
- **restart** `codex app-server daemon restart` with `CODEX_HOME` set to the
  switched home. In upstream's source it stops the old daemon, starts the new one,
  waits until the new one answers, and only then prints one JSON object and exits 0;
  any failure exits non-zero. The object has the shape `daemon version` prints,
  with `status` `restarted` and a `socketPath` under `CODEX_HOME` canonicalized,
  read by `ParseDaemonRestart` from the first JSON value printed. The new daemon
  reads the login on disk when it starts; the wait connects as
  `codex_app_server_daemon`, a reserved name. Upstream sources (rust-v0.160.1, read
  2026-10-07): `cli/src/main.rs`, `app-server-daemon/src/lib.rs`,
  `app-server-daemon/src/client.rs`, `app-server-transport/src/transport/mod.rs`,
  `utils/home-dir/src/lib.rs` and `login/src/auth/manager.rs`.
- **status** `codex app-server daemon version`, whose JSON names `status` and
  `socketPath`, read by `ParseDaemonStatus` from the first JSON value printed
  (what follows it is ignored): `status` `running` with an absolute
  `socketPath` is a running daemon, another `status` is not, and anything else is
  unreadable. Doctor runs it by default. A manual shared switch also reads
  `backend` and `managedCodexPath`. In stock 0.173.0 this command omits `pid`.
  Upstream leaves `backend` out for a running server it does not manage by PID
  (`app-server-daemon/src/lib.rs` at 0.179.0, read 2026-12-22).
  The managed package path selects the PID record under `app-server-daemon`.
  Codex uses `app-server.pid` for a path under `packages/standalone` in the
  Codex home and `daemon.pid` otherwise. See the
  [turn check](SECURITY.md#active-codex-turns-before-a-shared-switch)
  for how Kae binds that record to the observation connection.
  With no daemon running the command exits 1
  without starting one, and it answers with IP traffic denied (observed on codex
  0.160.1, 2026-10-06).
- **desktop app** bundle id `com.openai.codex`, darwin only.

None of this is a documented upstream interface, and two kinds of upstream change
fail differently. A changed protocol or answer shape makes the probe answer
`unknown`: kae restarts only on a readable `differs`, and a switch and doctor both
warn on `unknown`. A **moved socket** is the likelier change and the quieter one:
the probe finds no socket, reads `absent`, and a switch says nothing, so the
restart silently stops happening. `doctor resident_drift` is what catches it, by
comparing the `socketPath` that `codex app-server daemon version` reports for a
running daemon with the declared one ([CLI.md](CLI.md) § `kae doctor --json`);
`upstream_version` flagging a newer codex is the prompt to re-check these rows.

On codex 0.160.0 (2026-10-06, macOS) the daemon listened on the symlink's target,
plain JSONL through `codex app-server proxy` got no answer while a WebSocket
handshake did (an `account/updated` notification can precede the `account/read`
answer), the experimental schema listed no method that re-reads `auth.json`, and the
ChatGPT app ran its own `codex … app-server` over stdio as its child. No re-executor
reaches these observations, so they are not in [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions.

The scheduled managed-login projection uses the shared-config quota transport
for a bounded `account/read` with `refreshToken: false`. It compares both
user and workspace for a signed-in result and uses the same explicit no-account
shape for a login-required result. Store and client checks are described in
[SECURITY.md](SECURITY.md) § Quota collection.

### Recapture attribution

codex has no identity-only artifact: the login names its owner inside the credential.
So both recaptures ([CLI.md](CLI.md) § kae use Semantics) ask the adapter's owner
comparison (`OwnerComparer.CompareOwner`) whether the live login belongs to the account
whose snapshot it would overwrite, comparing it with that snapshot's stored payload
rather than with the recorded identity. A Different verdict declines the recapture with
the reason and remedy of claude's login outside kae; Unknown declines nothing, and Same
declines a login older than the snapshot
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Ordering two copies of one credential).
The verdict carries no value of either payload.

- **Mode.** It decides only when both payloads are ChatGPT logins (`auth_mode`
  `chatgpt` or none) and neither mixes two accounts (the conflict verdict of
  § Resident processes is not a Conflict); an API-key login on either side, any other
  mode, and a mixed login are Unknown.
- **Workspace.** `tokens.account_id`, or the id_token's
  `"https://api.openai.com/auth".chatgpt_account_id` when it is empty. Readable on both
  sides and different is Different: the same user in another workspace is another kae
  account.
- **User.** The id_token's `"https://api.openai.com/auth".chatgpt_user_id`, or
  `user_id` in the same object. Readable on both sides: different is Different, equal is
  Same.
- **Email**, only when a user id is unreadable on either side: the id_token's top-level
  `email`, or `"https://api.openai.com/profile".email`. Readable on both sides and
  different, ignoring case, is Different. Equal emails are not evidence of the same
  owner, because an address can change.
- Anything else is Unknown. A JWT that does not decode or claims of the wrong type count
  as absent, and a stored payload kae cannot read is not compared.

Where these claims come from upstream, and what was observed of them, is a row of
[VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions. Because the user id
decides before the email, a changed email under the same user and workspace compares
Same.

### Preserved

`kae app` copies and links some of these into an app home and writes to none of them.

```text
~/.codex/config.toml  ~/.codex/*.config.toml  ~/.codex/hooks.json
~/.codex/history.jsonl  ~/.codex/logs/  ~/.codex/cache
project/.codex/  AGENTS.md  rules / hooks / MCP / skills
```

## Antigravity CLI (`agy`)

### Switching is stopped

Operator decision, 2026-12-19: agy credential switching is stopped for now, the same
way opencode's is (§ OpenCode). agy 1.5.32 mirrors and heals its token between the
keychain item and a fallback file, so a keychain-only switch can be reverted from a
stale file, and it falls back to a file in further cases; the findings are the agy
1.5.32 row of [VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions.
`ROADMAP.md` § Tier-2 tools holds the condition for switching again.

Until then the adapter declares no artifact and refuses the tool as **unsupported on
every platform**, the same way it refuses cursor off macOS; [CLI.md](CLI.md) § Exit
Codes lists what is refused and how a profile skips it, and no refused operation
writes agy's keychain item or files. `kae doctor agy` reports one `unsupported`
warning. Accounts captured earlier stay listed, their driver tokens
(`agy-keychain`, `agy-file-snapshot`) stay readable in `account.toml`, and
`kae env set agy …` / `kae run --env` are unchanged. `Identity` still reads
`google_accounts.json`, a legacy file that current agy, which resolves the
account server-side, no longer writes, so it may be stale; record the identity with
`kae add --identity` or `kae account set-identity`. The former drivers are described in this file at commit
946336dc.

## OpenCode

### Switching is stopped

OpenCode 2.5.1 moved its credentials from `auth.json` into a credential table of
its database, so kae's former file patch no longer matches upstream, and the new
store has not been verified ([ROADMAP.md](ROADMAP.md) § Tier-2 tools holds the
conditions for switching again). Until then the adapter declares no artifact and
refuses the tool as **unsupported on every platform**, the same way it refuses
cursor off macOS; [CLI.md](CLI.md) § Exit Codes lists what is refused and how a
profile skips it, and no refused operation writes opencode's files.
`kae run --env opencode` and `kae env` keep working: API-key environment
variables never touch the store. Accounts captured earlier stay listed, and their
expiry still reads from the saved snapshot. `Identity` reads the live
`$XDG_DATA_HOME/opencode/auth.json` (default `~/.local/share/opencode/auth.json`;
an absolute `XDG_DATA_HOME` only). The former driver is described in this file at
commit 946336dc.

## Cursor CLI (`cursor-agent`)

### Live auth locations

| Platform | Credential storage |
|----------|--------------------|
| macOS | Keychain generic passwords, all under account `cursor-user`: `cursor-access-token`, `cursor-refresh-token`, `cursor-api-key`; each payload is an opaque token (the access token is a raw JWT), not JSON |
| Linux | `${XDG_CONFIG_HOME:-~/.config}/cursor/auth.json`, one JSON object `{accessToken, refreshToken, apiKey, bedrockCredentials}` — known but **not implemented** ([ROADMAP.md](ROADMAP.md)) |
| Windows | `%APPDATA%/Cursor/auth.json`, same object; unsupported |

cursor-agent picks the store by platform alone — keychain on darwin, the file
everywhere else — so there is **no file fallback on macOS** to check.
`AGENT_CLI_CREDENTIAL_STORE=memory` makes a single invocation persist nothing;
kae never sets it, and a shell that exports it makes any switch invisible to that
process.

`cursor-agent login` (browser flow) creates the access and refresh items;
`cursor-api-key` appears only for an api-key login (or after an api-key
exchange). There is no mixed-state file to patch.

**The three items are one credential.** cursor-agent's `setAuthentication` writes
access + refresh (+ the api key when the login had one) together and its
`clearAuthentication` deletes all three, so kae switches the set. Switching a
subset is not merely untidy:

- `cursor-agent status` reports `authenticated` only when the access **and** the
  refresh item exist (access alone is `partially-authenticated`), so a leftover
  refresh token from the previous account makes a mixed pair look consistent;
- with an api key present, cursor-agent re-mints an expiring access token from it
  — the **only** way it mints one, see the Freshness note below — and writes all
  three items back, so an unswitched api key silently restores the previous
  account.

Three further services exist under the same account —
`cursor-bedrock-access-key`, `cursor-bedrock-secret-key`,
`cursor-bedrock-session-token` — and kae deliberately **does not** switch them:
upstream writes them through a separate path (`setBedrockCredentials`, behind the
`cli_bedrock` feature), and they hold AWS keys rather than a cursor identity, so
one set can legitimately serve several cursor accounts of the same organization.
They are preserved, not captured. Their behaviour is unverified; switching them
would be widening the contract on an assumption.

`~/.cursor/agent-cli-state.json` holds only UI tip flags, not auth, and the
rest of `~/.cursor` belongs to the Cursor IDE (extensions, hooks); all of it
is preserved. The separate `Cursor Safe Storage` keychain item is the IDE's
Electron safeStorage key and is never touched.

### Driver

| Driver | Platform | Switched artifacts |
|--------|----------|--------------------|
| `cursor-keychain` | macOS | Keychain items `cursor-access-token` (`access_token`), `cursor-refresh-token` (`refresh_token`), `cursor-api-key` (`api_key`), captured and restored verbatim |

Each payload round-trips verbatim through the `security` CLI, ACL-preserving,
exactly as for claude — but they are opaque (raw tokens, not JSON), so there is no
JSON-pointer structure guard (an empty pointer marks the opaque payload; see
docs/DATA-MODEL.md). On a non-darwin platform capture / switch refuse with
exit `5` (unsupported).

None of the three is `IdentityOnly`: all are credentials, so an artifact absent at
capture (the usual case for `api_key`) is applied as absent and the live item is
**removed**. That is what stops a switch leaving the previous account's token
behind, and it is why a snapshot captured before kae switched the set — which has
no `refresh_token` or `api_key` entry at all — is refused with
`kae add --no-login cursor <account>` rather than partially applied. Recapturing
requires being logged in as that account, so migrating means one
`cursor-agent login` per account.

`access_token` is `specs[0]` by contract: `Detect` reads it as the artifact whose
presence means "logged in" (the api key is normally absent, and a refresh token
alone is not a login).

### Preserved

```text
~/.cursor/                     -> IDE extensions, hooks, agent-cli-state.json
Cursor Safe Storage (keychain) -> the IDE's Electron key, never touched
cursor-bedrock-* (keychain)    -> AWS keys behind the cli_bedrock feature,
                                  written by a separate upstream path
```

The Cursor IDE does not use the `cursor-*` services at all (it stores its login
through Electron safeStorage), so the switch reaches the CLI only.

## GitHub Copilot CLI (`copilot`)

Copilot is the odd one out: each account's OAuth token lives in its **own**
OS-keychain item (service `copilot-cli`, account `<host>:<user>`, e.g.
`https://github.com:main`) and the items **coexist** — logging into a second
account does not evict the first. "Switching accounts" is therefore not a
credential swap; it repoints the active account recorded in
`~/.copilot/config.json`.

### Live auth locations

`~/.copilot/config.json` (mode `0600`) is **JSONC** (a leading `//` comment
block) and mixed-state:

```jsonc
// User settings belong in settings.json.
// This file is managed automatically.
{
  "trustedFolders": ["/workspaces"],
  "lastLoggedInUser": {"host": "https://github.com", "login": "main"},
  "loggedInUsers": [{"host": "https://github.com", "login": "main"}]
}
```

**`COPILOT_HOME` moves that directory**, and kae honors it: the value replaces
`~/.copilot` outright — it is the config directory itself, not a parent — and it
is copilot's own sanctioned mechanism (the deprecated, hidden `--config-dir`
flag, which outranks it, tells users to "use COPILOT_HOME env var" instead).
kae passes it through verbatim, with no normalization and no absolute-path
check, because copilot applies none either — the resolution kae reproduces, and
which build it was read from, are in [VALIDATION.md](VALIDATION.md) § Upstream
Behaviour Assumptions, which is the one copy of the expression.
Setting it also disables copilot's one-way migrations into `~/.copilot`, which
are `$XDG_STATE_HOME/.copilot` and `$XDG_CONFIG_HOME/.copilot`, each with its own
file list.

A **relative** value is followed but **warned** about (`kae doctor`,
`env_conflict`): copilot resolves it against *its* working directory and kae is
invoked from anywhere in the project, so the file kae writes is the file copilot
reads only while both run from the same directory. Verbatim is still the closest
kae can get — with the variable set there is no default to fall back to — so the
warning is the guard, and `kae rollback` inherits
the same condition because the backup records the target as given.

One branch of the precedence is **invisible to kae**: `--config-dir` is a CLI
flag, so a session that passes it reads a directory no environment can reveal.
That is recorded here rather than turned into a warning on `COPILOT_HOME`
([AGENTS.md](../AGENTS.md)).

kae targets `config.json` and not the bare `config` file copilot's
settings-migration loader falls back to when `config.json` is absent: the 1.0.61
bundle's auth write was `writeKey("lastLoggedInUser", …)` into `config.json`, with
no auth path reaching that fallback. On 1.0.129 the write is untraced — the key
survives only as a native-module string and a global-state schema field
([VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions).

The CLI has no native account-switch or logout command (only `copilot login`,
an OAuth device flow). Tokens are env-overridable, precedence
`COPILOT_GITHUB_TOKEN` → `GH_TOKEN` → `GITHUB_TOKEN`.

### Driver

| Driver | Platform | Switched artifacts |
|--------|----------|--------------------|
| `copilot-config-pointer` | all | `$COPILOT_HOME/config.json` (default `~/.copilot/config.json`) pointer `/lastLoggedInUser` (JSONC; comments preserved) |

Only `/lastLoggedInUser` is switched. The per-account keychain tokens are
**never touched** (they coexist), so a switch only works between accounts
already present in `loggedInUsers` (logged in once via `copilot login`); kae
does not move tokens. The file is patched as JSONC so the leading comments,
trailing commas, and formatting survive (docs/DATA-MODEL.md). An unparseable
config refuses with exit `10`; a config without `/lastLoggedInUser` is
"not logged in" (`auth_missing`, exit 3).

Switching is verified on a single account only; whether repointing
`/lastLoggedInUser` makes copilot use the other keychain token is unverified.

### Plain-text token store

Copilot 1.0.129's login help text says the token goes to a plain-text config file
instead of the credential store when the `storeTokenPlaintext` setting is true (or
when the store is unusable and the user agrees). kae repoints only
`/lastLoggedInUser`, so a token copilot keeps in plain text is **not switched**: the
token may not follow the switch.
kae does not refuse. It **warns** (`kae doctor`, `env_conflict`, and as a warning
printed before any write of a copilot switch; the exit code is unchanged) when:

- `storeTokenPlaintext` — or its snake_case spelling `store_token_plaintext` — is
  `true` in `$COPILOT_HOME/settings.json` (the user-settings document, per the package's `runtime-contracts.schema.json`) or in `config.json`; or
- `config.json` holds a non-empty `authTokens` or `copilotTokens` — keys the
  1.0.129 native module lists beside `lastLoggedInUser` among the global state.

The snake_case spelling rests on 1.0.129's `changelog.json`, which names this key
among the settings that "now use camelCase names (snake_case still accepted)"; the
literal `store_token_plaintext` was not found in the package (2026-12-19).

The check reads those two files and no token: it tests the setting's boolean and
whether the two keys are non-empty, and the warning text names neither a value nor
a path. An unreadable or unparseable file gives no warning here: copilot itself
ignores a broken config and uses defaults (its native module's "Failed to load
config file, using defaults"), and the broken-config refusal above owns the rest.
Where the token goes on each path is **not measured**; the open item is the
ROADMAP row "Copilot's plain-text token store is unmodelled".

### Preserved

```text
~/.copilot/config.json -> /loggedInUsers, /trustedFolders, /firstLaunchAt
~/.copilot/settings.json (hooks), AGENTS.md, hooks/, skills/, ide/, mcp config
the per-account keychain items (service copilot-cli) — never touched
```

### Environment conflicts

`COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN` outrank the keychain login;
`kae doctor` warns when any is set. The gh CLI's own auth is separate and out
of scope.

## Isolation

`kae` isolates at two levels: **per-directory** (`kae pin -s|-i|-t`) and
**global** (`kae use -i` / `kae run -i`).
`kae mise init` generates project tasks and an optional automatic profile hook;
use `kae pin -s|-i|-t` for a directory binding.

### Isolation env vars

The env var kae uses to redirect a tool to an alternate home directory. An empty
cell means kae declares none, and the reason column says whether that is because
none is known or because one is known and deliberately not wired up — the two look
identical from the outside and are not the same fact:

| Tool | Isolation env var kae uses | Why |
|------|----------------------------|-----|
| claude | `CLAUDE_CONFIG_DIR` | verified, including how the keychain service name derives from it (§ Credential storage resolution) |
| codex | `CODEX_HOME` | verified, including the canonicalized-path rule behind the keyring account |
| agy | — | none known; agy's store choice depends on detectors kae cannot observe, and its file-store path is not derivable |
| opencode | — | none known for the *home*; no store is modelled while switching is stopped (§ OpenCode) |
| cursor | — | none known; the keychain service names come from a build-time constant, not the environment |
| copilot | — | **one exists and is verified** (`COPILOT_HOME`, the config dir itself, honored by kae for *reads*), but the isolation modes are not built for it. Demand-gated, not blocked — see [ROADMAP.md](ROADMAP.md) |

A tool with no isolation env var declared is skipped with an inline warning
comment in `kae pin` (it keeps the real home). For `kae use -i` / `kae run -i`
with a **profile**, such tools are also skipped with a warning while claude/codex
are still isolated (exit `0`). A single-tool explicit invocation on an unsupported
tool exits `5`. This is the tier boundary in mechanical form: the mechanism in
§ Per-directory shared bind would work for any tool with a verified variable, so
what is missing for copilot is the verification round trip and the decision to
build it, not the mechanism.

### Real-home resolution

When resolving the **real** home for shared-bind linking, an isolation env var
that points inside kae's own isolation data dirs is ignored (that is kae's own
redirection — e.g. exported by a bound directory's mise fragment). Honoring
it would create self-referential symlinks (ELOOP); re-running `kae pin` repairs
any such stale links. A global command run inside a bound directory (`kae use`
/ `kae add`) resolves the real home automatically — it ignores **every** variable
the binding set, the credential one included, through both the `Getenv` and the
`LookupEnv` seams. A credential variable that names a managed login
generation of any account counts as kae-set too
([Managed login source](#managed-login-source)). Masking one of the pair and
not the other is worse than masking neither: a bound directory then reads as a credential variable *set to empty*,
which is the one value claude refuses, so every global command there would report
the tool unsupported. `kae use` warns that the change is global.

### Per-directory credential store

Every isolation mechanism — `kae pin -s`, `kae pin -i`, `kae pin -t`, `kae use -i`,
`kae run -i` — works by pointing the tool's isolation env var at a kae-owned
directory. For a tool whose credential store is namespaced by that variable
(claude on macOS, see "Credential storage resolution"), one helper
(`writeDirCredential`) is the only thing that writes the credential — plus the
identity cache that names it — for all of them.

**Which store it writes it to depends on the tool.** For a tool that can move its
credential without moving its home, that is the *account's* store and not the
directory's (§ Per-account credential store); for every other tool it is the
directory's own. Both are the same helper and the same rules below; where the rules
say "the store", read it as whichever of the two that tool resolves:

- the location comes from the adapter, resolved against an env whose isolation
  variable points at the bound directory **and whose credential variable points at
  the credential store** — never recomputed. The two are a pair (`bindDirs`) rather
  than one value everywhere, because the attribution below reads the identity cache,
  which stays with the config dir whatever the credential does;
- on a keychain platform the per-directory **item** is written and the plaintext
  copy in the directory is removed, because **while the tool keeps preferring the
  item** nothing reads that file and it cannot hold anything newer than what was just
  written — claude's first refresh promotes a file store to an item and deletes the
  file, so a file beside a live item is not a state upstream produces. Stated as the
  condition rather than as an absolute, because if it ever stops holding, this removal
  is a harvest kae skips: the harvest reads the credential artifact the adapter
  resolves, which is the item, never this file;
- a failed keychain write is an error. It is never downgraded to a file write:
  that would report success while leaving the directory reading something else;
- the payload comes from the **account's snapshot**, never the *global* live store
  — that one holds whichever account is globally active, which is the account being
  bound only by coincidence;
- but **a store is read before it is written over, and a newer copy in it is
  harvested into the account snapshot first**, for a tool whose refresh token is
  measured to rotate single-use (claude only — see "Credential storage resolution"
  and docs/VALIDATION.md). The tool refreshes that copy in place, so an older
  snapshot written over it does not date the directory back, it logs it out. Newer
  means the larger `expiresAt`, which a refresh always moves forward.
  It happens in several places, because none of them can see what the others can —
  **not a closed set**, and each is named where it lives rather than counted here.
  Here, for the store being written. Once per bound directory before any store is
  materialized, over *every* store that directory has, which is what covers a binding
  whose credential moves to a **different** store: a re-bind to another account, in
  any mode — the isolated one, and the shared and tree ones, whose single config
  store stays while the credential entry is re-keyed to the new account's store.
  A `-s` ↔ `-i` toggle for the **same** account is not such a case: both modes name
  that account's store, so the toggle moves the sessions and leaves the credential
  where it is. The pass still has to walk that
  directory's other stores, because a binding from **before** the split left its
  credential in the config store it is moving off, and reaching that is what makes a
  re-pin a migration rather than a leak.
  Once more for a **globally isolated home** that predates the per-account credential
  store, which has no bound directory and therefore no pass of its own
  (`migratePreSplitHome`; see § Per-account credential store for why its migration is
  silent where a bound directory's is prompted). And in the superseded-credential
  sweep, where a delete is final (docs/CLI.md § kae pin, docs/DATA-MODEL.md).
  And on **both** sides of `kae relogin`'s flow, which is the one site where the write
  that replaces the copy is the *tool's* rather than kae's: the pass after it can only
  see what the login wrote. A separate original-store preservation record precedes
  this harvest; a harvest refusal remains a warning after preservation succeeds
  (docs/CLI.md § kae relogin Semantics and § kae preservation Semantics);
- and it **refuses rather than guesses**, in every one of these places. An unusable
  copy is not harvested — the tombstone a failed refresh leaves behind is a
  fully-formed payload, so presence proves nothing. A copy kae cannot *attribute* is
  not harvested, and **which identity cache answers that depends on whose the store is**.
  For a per-directory store the credential and the cache sit in one directory, so that
  directory's cache is evidence about it. For the account's own credential store they are
  different objects — the store is the account's, the cache is the directory's — and the
  evidence is the caches of the directories **currently reading that store**: every bound
  directory whose fragment names it (read before a bind rewrites it, so a directory being
  re-bound to another account is not yet one of them) plus every globally isolated home of
  that account on disk. They confirm only if every reader that can speak names the account
  being harvested into; if they disagree the copy is kept, deliberately *not* reported as a
  conflict, because a live login's owner is not one bind's decision and nothing backs it up.
  **Nothing outvotes that, including a `kae relogin` that ran the login itself**: letting
  the acting directory's own confirmation win would need kae to see the tool write its
  identity label there, and kae cannot. claude's identity artifact is a JSON pointer into
  the mixed-state `~/.claude.json`, so the **file's** write time says only that claude
  wrote something — a startup does — while the **record's** own bytes do not move at all
  for a relogin as the account that directory is already labelled with, since `/login`
  rewrites `accountUuid`, `emailAddress` and `organizationUuid` unconditionally and to
  the same values. An override keyed on the file time files a sibling's refreshed token
  into this account's snapshot, from a flow that exited non-zero and logged nobody in.
  So the disagreement refuses for every caller, and what the refusal carries instead is
  the **directories that disagree** (`harvestRefusal.Disagreeing`), because that is
  somewhere the user can go; `docs/CLI.md` § kae relogin Semantics is normative for what
  the message says.
  A copy every reader says is **another** account's may be replaced — but only where the
  directory the operation acts for is itself one of those readers. A sibling's disagreement
  is evidence that the copy is somebody's live login, not a licence for an unrelated bind to
  spend it, and a majority of one is no different from a majority: without that condition a
  brand-new directory's first bind destroys the only copy of a sibling's login.
  A caller that has just torn a binding down says so, because otherwise the delete path
  erases its own evidence — `kae unpin --purge` may only delete once nothing points at the
  store, which is the moment there is no reader left to confirm the copy it is about to
  destroy. What a reader is **not** is an independent observer: a bind writes the account's
  recorded identity into that directory's store, so a reader whose tool has never run there
  agrees with a label kae planted ([ROADMAP.md](ROADMAP.md) § Attribution reads a label kae
  may have written itself).
  Whichever cache answers, **absence is not
  agreement** — no recorded identity, no live cache, an unreadable one, one that is
  well-formed JSON but not an account record (`null`, a string, a number, an array:
  it names no account, so neither a difference from it nor a match with it is
  evidence, and the rule applies to the **recorded** side as much as the live one), a
  path kae
  could not resolve, or a target that resolves outside the store (a pre-v0.16.0 bind
  linked it to the real home, so it labels *that*) all refuse. With one reader its own
  reason is the refusal's reason; summarising them all as "no cache to compare" would claim
  something kae has not observed about a reader whose cache is there and unreadable.
  This matters most for a store that is shared —
  by every account a `-s` directory ever bound, and by every directory bound to one
  account: its credential can legitimately belong
  to another account, and filing that under this one's name is undetectable
  afterwards — the token is opaque, so live, snapshot and doctor would all agree on a
  label that is simply wrong. That attribution answer is read outside the harvest too,
  and its consumers read opposite sides of it: `kae doctor` reports the one refusal
  that is *positive* evidence — the store's identity naming a different account — as
  `identity_drift` for that bound directory, while `credential_superseded` requires the
  confirming answer before it may say anything about a copy at all
  (docs/CLI.md § `kae doctor --json`). It is one predicate, so what the harvest may act
  on and what
  doctor may report cannot drift apart; and `identity_drift` reports **only** that
  branch, because every other refusal above is missing evidence and would fire on
  healthy directories;
- and **where refusing to harvest would otherwise mean destroying, the write is skipped
  instead.** A refusal leaves the newer copy where it is — the write does not proceed
  with the older snapshot — on exactly one condition: the refusal is the *attribution*
  one (kae read a usable, newer copy and could not establish whose it is) **and** the
  store being written is the account's own credential store. That store is read by every
  directory bound to the account, so overwriting it is not the binding directory's call,
  and under single-use rotation it ends the login everywhere. Reachable on **every first
  bind**, because the config dir attribution reads is created moments earlier and a shared
  bind links no identity cache into it: without the skip, binding a second worktree to an
  account in daily use destroys the only copy that can still refresh.
  Every refusal other than the attribution one still overwrites, deliberately — stated as
  the condition rather than as a count, since a new reason would otherwise become an
  uncounted third: a `Conflicting` copy is provably another account's, so this account's
  credential is elsewhere and the bind must take effect; and a payload kae can neither read
  nor date keeps the older behaviour because keeping it would leave a corrupted store
  unrepairable by `kae pin`
  ([ROADMAP.md](ROADMAP.md) owns that trade-off). Nothing of kae's is written for that artifact when the copy is kept — not the credential,
  not the stale-file sweep, and **not the identity label**: kae's own label is the evidence
  a later bind's attribution reads, so writing it would let the next `kae pin` confirm
  against a cache kae had planted and harvest the very copy the first bind refused, filing
  another account's token under this one's name. Absence is the honest record, and the next cache in that directory is the
  tool's own. **A keep also retracts a label it can show is stale**, and that is not the
  same statement as "writes nothing": leaving one there is the way a keep destroys what it
  kept — the next run's fragment names the new account, so the directory is one of the
  store's readers, its stale label is its only reading, and `Conflicting` overwrites the
  copy the first run preserved (two identical `kae pin` calls). What
  makes a label stale is the **mode**, not the reader set: a shared config dir is one per
  pin×tool, so a change of account leaves kae's own label from the previous one; an
  account-keyed dir (isolated, and the globally isolated home) only ever held labels
  written while bound to that account, so a disagreement there is a live login and
  retracting it deletes the only record of whose the credential is. Among stale ones, only
  a label that *disagrees* goes: one that agrees is evidence, and one kae cannot read is
  left for the same reason an unreadable credential is. The pin-level pass says *this bind leaves it in place* only where that is
  true — when the write will keep, or when the store it is talking about is not the one the
  write touches at all (a pre-split store, whose copy the write leaves alone because it
  writes to the account's store instead). Where the write does replace, it still says so: a
  message that implies a copy survived when kae could not back it up is the thing AGENTS.md
  forbids, in the unreadable arm too.
  A kept copy is not stranded: once the tool has run there, attribution has honest evidence
  and the next bind harvests it — **unless the readers disagree**, which no bind resolves
  and `kae relogin` in the drifted directory does, at a price the command states
  rather than implies: the login replaces whatever is in the store, and the copy the
  disagreement is about is precisely the one kae could not attribute. Relogin
  preserves it independently before the harvest and refuses to launch if preservation
  fails (docs/CLI.md § kae preservation Semantics).
  The last binding's `kae unpin --purge` harvests before it deletes: purging a sibling
  keeps the copy and names the refcount, and purging the last one harvests it into the
  snapshot, then removes it;
- the pair kae holds to: never file a copy it cannot attribute under an account, and never
  destroy one either. Attribution for the account's shared store reads the *readers*, not
  the acting directory's identity cache, which is evidence about a different object: in
  shared mode it carries the **previous** binding's label, so a re-bind between two
  accounts would read `Conflicting` (the arm that overwrites) about a store the label
  says nothing about, and a cache that legitimately names this account would confirm a
  copy another directory had poisoned. The residue is stated where it belongs rather than
  as a caveat on the pair: a reader kae labelled itself
  ([ROADMAP.md](ROADMAP.md) § Attribution reads a label kae may have written itself) and a
  bound directory that was **moved** (§ A moved bound directory);
- the snapshot's payload **shape** must match the artifact being written.
  `KindFile` and `KindKeychain` hold a whole document, `KindJSONPointer` holds only
  the value under its pointer, and the two are not interchangeable: applying a
  whole document through a pointer spec nests it under its own key
  (`{"claudeAiOauth":{"claudeAiOauth":…}}`) and succeeds, which the tool reads as
  malformed. Capturing under one claude driver and applying under the other is
  enough to reach it, so a mismatch is refused (exit `10`) with recapture guidance,
  on this path and on the global switch alike. Rollback needs no check: it rebuilds
  the spec from the backup record, so the kind is the captured one by construction;
- a keychain item is written **only** when the spec marks it
  `KeychainDirBindable`, i.e. the adapter declares that the **identity** of the
  item kae resolves — its service name, its account attribute, or both — moves
  with the isolation env var. Anything else is reported as unisolatable and
  nothing is written to it;
- the account's **identity-only** artifacts follow, last and only once the
  credential write has succeeded, so the directory names the account it is
  authenticated as. The order is not interchangeable: a directory labelled with an
  account whose credential kae could not put there is worse than an unlabelled one,
  because the label is what a user checks. Every early exit above skips the identity
  too, and so does a target that resolves outside the store (see "Identity cache"
  under claude); that one warns;
- an identity write that fails for any *other* reason — a malformed mixed-state
  file the tool left behind, a momentarily unreadable secret store — also warns
  rather than failing. The credential is already written and correct, an identity is
  a label the tool can rebuild, and returning here would abandon the caller
  mid-bind: `kae pin` gives up before writing its mise fragment, leaving a fresh
  private credential with no binding pointing at it.

That last rule is a hard safety boundary, not a nicety, and the declaration is
per-adapter with the safe default (`false`). codex is why: `kae pin -s` symlinks
`config.toml` from the real home into the bound directory, so a user who set
`cli_auth_credentials_store = "keyring"` resolves the keyring there too. Its item
*is* scoped by `CODEX_HOME` — through the account attribute rather than the
service name — but kae has never verified a bound directory end to end there (does
codex canonicalize the bond dir to the same path kae hashes?), so the capability
stays **undeclared rather than assumed**. Nothing is written, not even the
credential *file*: codex reads the keyring first and deletes that file on its next
write, so a file would be a plaintext secret nothing reads. The warning says the
directory may have no codex login until you log in inside it — which is what
actually happens, since the bound directory resolves a different item.

Two situations are tolerable rather than fatal, and both warn: an account with no
captured credential, and a tool whose credential store kae cannot bind per
directory. Binding a set
of tools resolved from a profile continues past either — the other tools bind,
the tool's own settings and sessions are still isolated, and the directory works
once the account is captured. An operation naming one tool and account
(`kae pin <tool> <account>`, or `kae run -i <tool> <account>`) fails instead:
there the unisolatable tool is the whole request, not one row of it.

### Per-account credential store

One account, one credential — shared by every directory bound to it, while each
directory keeps its own sessions, settings and identity cache. The store is
`credstore/<tool>/<account>/` under kae's data dir, and a bind points the tool's
**credential** variable at it (claude's `CLAUDE_SECURESTORAGE_CONFIG_DIR`; no other
tool has one, see § Credential storage resolution).

It exists because copies of one credential cannot coexist. claude's refresh token
rotates single-use, so of all the copies of one account's login only the one that
refreshed last still works: two worktrees bound to one account that each hold their own
copy log each other out at the first refresh — up to eight hours later, inside the
tool, with every offline check in kae green. The harvest
([ROADMAP.md](ROADMAP.md)) keeps a *sequence* of directories working; only one copy
makes them work at the same time.

What follows from that, and what a change here must keep:

- **the account selects the store, so every bind mode carries the entry.** A shared
  (`-s`) or tree (`-t`) bind's config dir is account-agnostic by design, and its
  credential entry is not — which is why `kae pin <tool> <account>` rewrites that
  entry in those modes even though it leaves the config entry alone;
- **a globally isolated home reads the same store.** `kae use -i` and `kae run -i`
  export the pair as well. Their home is already per-account, but leaving them out
  would make that home a second copy;
- **it is the account's, not the directory's, so a bind never deletes it.** The
  sweep that removes a superseded per-directory item does not apply: that item is
  addressable from nowhere once its binding is gone, while this store is a path kae
  can name and re-use. Only `kae unpin --purge` may take it, and only once nothing
  points at it — every bound directory's fragment plus `state.synced`. A source kae
  could not read means it keeps the credential: "kae found no reference" and "kae
  could not look" are the same answer only if logging a sibling out is acceptable.
  Purge then takes the exclusive account lease before reading, harvesting or
  deleting the credential. If the lease is busy, the directory is unpinned and
  the credential is kept;
- **where a store's credential lives is read from the binding, never derived from
  the account.** A directory bound before v0.17.0 keeps its credential inside its
  store, and the store walk returns stores of older bindings forever — so a leftover
  store bound to one account would otherwise be handed another account's credential
  store to harvest from, and a matching identity cache would file one account's token
  under the other's name. The recorded entry counts only when it names that store's
  own account; anything else falls back to the store directory, where a pre-split
  credential is and where a post-split store simply has none;
- **migration is to re-run `kae pin`** in the directory. `kae doctor` names every
  directory that still needs it (`credential_unsplit`,
  docs/CLI.md § `kae doctor --json`), because nothing else can see the state: such a
  copy is healthy right up to the moment
  another binding of that account refreshes.
  A **globally isolated home** migrates on its own instead, silently, the next time
  `kae use -i` or `kae run -i` prepares it, and the asymmetry is deliberate: that
  path re-materializes the home on every invocation, so there is a moment to do it
  in and nothing for a user to act on, while a bound directory is only re-materialized
  when the user asks. It follows that `credential_unsplit` reports bound directories
  only — a globally isolated home is never in that state for longer than one command;
- **a switch to the account reads it before writing the global login.** Its readers
  refresh it in place, so it can hold a later login than the account's snapshot, and
  `kae use` and `kae run -s` harvest that login into the snapshot; neither copies the
  snapshot to the global login ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking the switch target's
  account store);
- **`CLAUDE_SECURESTORAGE_CONFIG_DIR=""` is deliberately not built.** It collapses
  every config dir onto claude's one global item, so `kae use <other>` would silently
  change what a bound directory runs while its fragment and identity still name the
  bound account. The adapter refuses that value (§ Environment conflicts); kae never
  writes it;
- **claude only, by construction.** codex's item account comes from the canonicalized
  `CODEX_HOME`, so sharing its item shares the whole home; a per-account store is the
  option there if codex's rotation is ever measured.

The failure mode if upstream stops honoring the variable is **observable offline and
loud**: the credential lands at `sha8(CLAUDE_CONFIG_DIR)` instead, which is a
different item kae also knows how to compute, and the config dir still points at
kae's own store — so it is a logout, never another account's session. The common
cause of that divergence is not an upstream regression but a shell where only
`CLAUDE_CONFIG_DIR` was exported. The write path deletes that name after harvesting
it, so an item at the config dir's name means something wrote there since the last
bind: that is the offline signal.

#### Managed login source

A Claude binding's credential variable has one of two sources: the account's
credential store above, or the managed source, the generation of the account's
[managed login](CLI.md#claude-shared-config-relogin) that its selector names,
as the exact path. Claude derives the Keychain service from a hash of that
path, so a stable link cannot stand in for the generation. On macOS `kae pin`, in either form and in every mode, uses the
managed source for an account that has a selected managed login, so automatic
renewal covers the directory, and the credential store for an account that has
none. Such a binding gets the account's identity cache and no copy of the
credential, and the pin neither writes nor deletes the account's credential store. A
directory that moves from that store, or from a copy of its own, has a newer login there
harvested first. When kae cannot attribute that login to the account, or cannot read the store
or the saved login, the pin refuses (exit
`10`) before it changes the fragment or the identity cache, which is the evidence of whose
login it is. It names `kae relogin claude` in the directory, or the directory whose identity
cache names another account. The preview does not read the
store, so only the apply reports this, as `refused` under `--expect-plan`. The generation's own item is not read either: a
`/login` as another account inside a bound directory is not noticed by a pin.

A `kae pin` to the managed login runs beside open `kae run` conversations of the account, also
from inside one, because it writes no login that they use. A `kae run -i` without
`--managed-login`, and a conversation that started before the account had a managed login, use
the credential store. The pin leaves that store as it is, and a login that Claude renews there
after the harvest stays in it.

The cases in which the pin returns `lock_busy` include:

- a re-login of the managed login goes on, its browser approval included. That re-login replaces
  the login the pin would name;
- the pin harvests a store of the account, and another kae holds the account alone, such as a
  re-login into that store;
- the pin leaves a store whose login is to be saved, and another kae keeps that account's snapshot
  busy for two seconds ([ARCHITECTURE.md](ARCHITECTURE.md) § Locking);
- the explicit macOS file driver is set and a conversation of the account is open.

An account with no
selected managed login refuses `use -i` of a global binding on it, and `kae pin` over a
directory already on it, with `managed_login_required`, and is not given its credential store instead. On macOS that refusal points to
`kae relogin claude <account>`, and first to capturing the account again when its
metadata records no identity. Adoption, that of `kae pin` included, also refuses (exit `10`)
a selected generation that does not sign in as the account captured under the
name: a name freed after a rename can still hold the earlier account's
generations. A generation that signs in as another account
(`ownership_mismatch`) or names no account (`ownership_unverified`) points to
`kae relogin claude <account> --scope shared-config`; a capture whose metadata
records no identity points to capturing the account again
(`ownership_unverified`), since a relogin would stop at the same check. An
identity that kae cannot read now, because the secret backend or the account's
metadata cannot be read, points to running the command again first, then to that
capture (`login_unverified`).
A preview reads no secret backend, so for a capture that records no identity
digest it leaves that comparison to the apply, which makes it before it
writes anything. What remains before `use -i` and `run -i` use the managed source by default is in
[ROADMAP.md](ROADMAP.md#per-account-credential-store-convergence).

`state.json` records each binding on the managed source with the generation its fragment
names ([DATA-MODEL.md](DATA-MODEL.md) § State). The global fragment remains
derived from state: its credential line follows the record while the record
names the synced account. Every synced write drops a record for another
account, so a later `kae use -i` of the earlier account does not re-apply it.

A selection change from `kae relogin claude <account> --scope shared-config`
or from scheduled browser renewal re-renders every managed-source binding of that
account before it releases the account leases. A relogin that replaced a signed-out
login in place keeps the generation and the login place of a renamed account; its
re-render only catches up a binding an earlier one left behind. Other accounts' bindings and
store-source bindings stay as they are. A binding whose directory exists
without a fragment, or whose fragment no longer names a generation of that
account, has left the managed source, and its record is dropped. A missing
directory may be an unmounted volume or a temporary rename, so its record is
kept. A missing directory, a busy pin lock, an unreadable fragment or a
failed fragment write leaves the binding on the earlier generation, and kae
names it in a warning without changing the exit code. When only the record
cannot be written, the fragment already names the selected generation while
the record still names the earlier one, and kae warns that the record lags.
Each warning names the adoption that catches the binding up: `kae pin claude
<account>` in that directory, or `kae use -i claude <account>` for the global
binding. Re-running `kae pin`, in either form, over a directory whose fragment
names a generation of the account it binds keeps the managed source, and one
that names the credential store or another account moves to it when the account
being bound has a selected managed login: under
the shared relogin and native leases it renders the selected generation and records it.
Otherwise the binding gets the credential store, and a record left for the
directory is dropped. `kae use -i` of the account the global record names keeps the
managed source for the global binding. Managed renewal replaces the item of the selected generation in
place and re-renders nothing.

`kae account rename` leaves the managed login where the old name placed it,
because its Keychain item is named from the generation path, and copies or
moves no credential. It records the old name as the new name's login place
(`claude_login_places`), gives every binding record of the old name the new
account name and keeps the generation it names; a bound directory's record
also keeps the name its fragment still names (`bound_as`), since rename does
not rewrite fragments. While the place is recorded, the selection, adoption,
re-render, re-pin, unnamed relogin, preservation restore, doctor, statusline
and `kae uninstall` attribute a generation under the old name to the renamed
account through these records, so the binding stays on the managed login.
Shared-config launch, quota, deadline observation, deadline revision, resume,
the re-login preview and managed renewal of the new name resolve its login
through the same place; `kae relogin claude <new> --renew-managed` refreshes
the generation in place and keeps the place. One rule holds for every reader:
a recorded place wins over the account's own name. Every login that publishes
a new generation under the new name drops the place: the named
`kae relogin claude <new> --scope shared-config`, unnamed `kae relogin` in a
directory bound to that login, and scheduled browser renewal. Each makes the
generation under the new name, inheriting the settings of the login it
replaces under the old name, drops the place, then re-renders the bindings
onto it; a binding the re-render leaves on the earlier place stays attributed
to the account through its record, which names that exact generation. While
the place is recorded, capturing an account under the old name, or renaming
another account to it, also in a dry run, is refused (exit `10`), so two
accounts never share one login; a named `kae add claude <old>` refuses before
the backup and the browser login, and every capture checks again before it
saves. The old name resolves to no managed login of its own. Renaming the
account back drops the place. A rename after the account's own login records
the place again, pointing at the newer login. The rename holds the native
leases of the old and the new name across its state commit and refuses with
`lock_busy` while a launch, adoption or renewal holds either. `kae account rm`
drops the removed account's place. A command that decides or writes from these
records refuses (exit `10`) when kae cannot read `state.json`; the statusline
and doctor's text attribute a line by the name in its path instead.

A generation other than the selected one stays referenced while a binding
record names it, or a bound directory's fragment or the global fragment
exports it. Fragments are read as well as records because an older kae drops
the record when it rewrites `state.json`. A fragment kae cannot read, or a
bound directory kae cannot name, counts as a reference. A moved directory
takes its fragment where the index cannot find it, the limit `credStoreRefs`
also has. The check sees records and fragments, not processes. A shared-config
launch holds the account's native lease, but `claude` started directly in a
bound directory through the fragment's environment holds no kae lease, and a
`kae run -i` child without `--managed-login` holds the account's credential
lease rather than the native lease. Either can still use a generation the check
reports as unreferenced.

A managed line is a credential value that names a generation of the binding's
own account, under any spelling of kae's data directory that resolves to the
configured one. One helper owns that rule for every reader below; managed
renewal checks each spelling against the data directory handle it holds.
Spellings stay distinct where Claude hashes them: renewal compares a binding
that spells the renewed generation differently as a separate item. These
readers of rendered fragments recognize one:

- managed renewal does not compare a binding that exports the generation it
  renews, because that binding shares the renewed login. A line naming another
  generation is compared like a store, and a line naming a generation of another
  account than the binding's is inconsistent evidence
  ([Claude shared-config launch](#claude-shared-config-launch));
- `kae uninstall` reconstructs a managed line as generated content. After
  `synced` was cleared, a global managed line is inferred with the account the
  fragment names. The generation is retained. Clearing `synced` drops the
  global record, and a bound directory's record stays until a re-render finds
  its fragment gone;
- a managed line neither references nor reads the account's credential store
  (§ Per-account credential store). The per-directory sweep never resolves a
  generation, so prune and purge cannot delete its Keychain items or
  directory. `kae unpin --purge` there may still remove the store the binding left, under
  the count, lease and harvest of § Per-account credential store, but the directory's
  identity cache does not attribute that store's login. `state.synced` still counts as a reference to the store, which a
  global binding returns to when its record is dropped;
- `kae doctor` leaves a managed binding out of the bound-credential
  freshness and supersession checks. The generation is a separate login, and
  kae reads its item only through managed renewal's verified silent read.
  It reports the binding instead: a line other than the selected generation
  as kae renders it, including another spelling of that generation, or no
  selected login as `managed_binding`, and the selected login's dated deadline
  ([CLI.md](CLI.md) § `kae doctor --json`);
- the re-render, and the retention check, which counts a generation as
  referenced under any spelling;
- unnamed `kae relogin` in a bound directory renews the managed login of the
  bound account under its leases, and `kae preservation restore` there
  refuses rather than write a generation ([CLI.md](CLI.md) § kae relogin
  Semantics, § kae preservation Semantics);
- the statusline attributes a shell whose credential variable names a
  generation to the generation's account with the `managed_login` scope;
- a global command hides a managed line as it hides a credential store path
  (§ Real-home resolution);
- the isolated quota file source accepts a global fragment whose managed line
  follows the global record, and still reads the tool's own global home.

#### User settings reference

Claude applies the `env` of its user settings, `settings.json` in the
configuration directory, over the process environment, and a `--settings`
value over both (observed 2026-12-14 with stock Claude Code 2.1.346 and fictional
credentials). An ordinary `claude` started without kae therefore
follows a `CLAUDE_SECURESTORAGE_CONFIG_DIR` entry that kae writes into the
real Claude home's `settings.json`. That entry is the reference through
which `kae use` on macOS points it at a generation of the account's managed login
([CLI.md](CLI.md) § kae use Semantics), which a re-login of kae's current Claude
account also writes through that switch while the entry is absent
([CLI.md](CLI.md) § Named Claude relogin), and `kae run -s` on macOS points its child
alone at that managed login through `--settings` (§ kae run Semantics in
[CLI.md](CLI.md)). A running Claude, open conversations included, reads a changed
value at its next turn. When the entry is removed, a running Claude keeps the
last value, so kae changes the reference only by writing another value; a
failed switch and `kae rollback` restore it as [CLI.md](CLI.md) § kae use
Semantics describes. Only such a restore writes the empty value, which selects
the ordinary login; the `real-home` record then names it, and kae treats it as
its own.

A process an ordinary Claude starts, kae included, carries that value, or until
that Claude's next turn the value it replaced, in its environment. While no
`CLAUDE_CONFIG_DIR` is set, checks whose Claude child gets an environment kae
builds do not count it as an authentication override: the managed-store quota
read and the selected managed login's deadline and revision checks. The
shared-config launch and `kae run -i --managed-login` pass their environment to
Claude and still refuse it.

The writer refuses (exit `10`) a settings file that is a link, that is not a
regular file of the current user, that has another hard link, whose `env` is
not an object, or whose entry holds a value kae did not write, and it refuses
an empty login directory, which would select the ordinary login. A value kae
wrote is the one the `real-home` record of `claude_managed_bindings` names,
the one that record replaced unless the entry was absent then
([DATA-MODEL.md](DATA-MODEL.md) § State), so an empty value written by hand over
an absent entry stays the user's, or a
generation of a registered account's managed login, which only kae renders;
the last keeps the reference kae's when an older kae rewrote `state.json`
without the record. An absent file is created with mode `0600`. The write
keeps comments, formatting and the file's mode, and is atomic. It reads the
file again right before the replace and starts over, up to three times, when
Claude or the user changed it meanwhile, so a setting written in that window is
not lost. The record is written before the file, naming the value it replaces,
so a crash between the two leaves a value kae still owns. A selection change of
the account re-renders the reference with the account's other bindings; a
reference it cannot update is a warning naming `kae use claude <account>`.
The retention check counts the generation the file names even when the record
is lost.

Every kae-owned Claude configuration directory that takes the real
`settings.json` would otherwise take the entry over its own credential
directory: a bound directory's shared, tree or isolated store, a global
isolated home, a shared-config home and a managed login generation. While
the real file has the entry, each of them holds a copy of it without the
entry instead of a link, with a `settings.json.kae-copy` file beside it
holding the copy's digest. A regular file whose digest does not match is a
private override, which kae leaves as it is. When the real file has no entry,
the copy turns back into the link. A link counts as a link to the real file
when it reaches the same file (`os.SameFile`), whatever spelling of the
home, the data directory or `/var` it was written with.

Copies are rendered:

- before each write of the reference, from the document about to be written.
  A link to the real file or a copy kae cannot replace refuses the write, and
  so does a link it cannot resolve. A link to nothing counts as a link to the
  real file when the real file is absent and the link's target, resolved
  through its directory, is the real file's path, so a deleted real file does
  not stop the write;
- after each write of the reference, from the written file;
- whenever kae prepares one of those directories: `kae pin` and a
  shared-config launch's preparation. The global isolated home of
  `kae use -i` and `kae run -i` takes no link to the real file. A preparation that has just linked the file reads the real file
  again, so a reference written meanwhile turns the link into a copy. A real
  `settings.json` kae cannot read, such as a link to nothing, is linked as
  before, since Claude reads the same file.

An edit the user makes to the real `settings.json` therefore reaches a copy at
the next switch that writes the reference, the next preparation of that
directory, or the next shared-config launch through that directory, not at once.
A launch that does not prepare the directory, such as one under the shared side
of the account's lease, takes the reference writer's lock
(`claude-user-settings`) and renders kae's copy again when it differs from the
copy the real file calls for, or turns a copy or a link to the real file of the
wrong kind into the right one; a busy lock leaves the item as it is for that
launch. A running Claude of the directory then reads the new file as it would
through the link. Settings that Claude writes inside a bound directory stay in
its copy and do not reach the real home. Such a write turns the copy into a
private override that kae no longer renders, and the rendering reads the item
again right before its rename and leaves it when it changed, so a write made
meanwhile stays; remove it (or run `kae run --relink-shared-config claude
<account>` for a shared-config home) to get the rendered copy back. A copy whose
digest file a crash left out or behind is kae's again when its bytes are the
copy the real file calls for: the next rendering writes the digest file. When
the entry is removed from the real file by hand, the next shared-config launch
turns the copy back into the link through a temporary link it renames over the
copy (one a stopped kae left beside it is removed by the next preparation and is
not a stale link to a launch's check); while the lock is busy, a concurrent
launch that does not prepare the home stops with `lock_busy`, and `kae relogin
--scope shared-config` reports the home's `settings.json` as a local change
until then. A shared-config launch whose child is `claude` also passes its
credential directory in `--settings`, merged with the permission rules the
caller supplied, while the real file names a credential directory. The native
launch and `kae run -i --managed-login` add it the same way with the generation
as the directory. Both add it after the preparation has fixed the directory, so
the entry is merged into the one `--settings` value the shared-config argument
rules left.

Other readers treat the reference as kae's generated content:

- `kae uninstall` removes the entry when it holds a value kae wrote
  (`claude_user_settings` item, [CLI.md](CLI.md) § kae uninstall Semantics)
  and leaves any other value and the rest of the file;
- `kae doctor` reports a reference that names a generation other than the
  selected one, or an account with no selected managed login, as
  `managed_binding`;
- the statusline takes a Claude process whose credential variable equals the
  reference, or the value the `real-home` record says it replaced, with no isolation
  variable, as the ordinary global Claude, not as a bound shell: a running Claude
  keeps the replaced value until its next turn;
- `kae account rm claude <account>` refuses (exit `10`, not bypassed by
  `--force`) while the readable reference or its record names the account;
  switching the global login to another account or removing the entry by hand
  lifts it;
- kae records when a managed login item changed in
  `claude-login-revisions.json` ([DATA-MODEL.md](DATA-MODEL.md) § Claude
  login revisions) when a writing route publishes its deadline observation
  and after `kae use` writes the reference, without any credential value;
- the authentication override checks leave a value kae wrote out where the
  route does not follow it: the activation of a managed login (its relogin, the
  scheduled browser renewal and the Desktop app's update), whose settings come
  from a copy without the entry; a named global relogin; and the managed
  launches (`--shared-config` and `run -i --managed-login`), including one
  started from the home directory, where the real file is also the project's
  settings. A fixed-store launch, a directory-scope relogin and the read of the
  ordinary login's deadline still count it;
- the official Claude login of `kae add` (a new account or `--restore`) and of
  `kae relogin claude <account> --scope global` gets `--settings` with the empty
  value of the entry while the real file names a credential directory, so the
  login lands in the global login item that kae compares and captures. Under a
  managed-login reference, `--restore` and the `--scope global` relogin are
  refused before the login ([CLI.md](CLI.md) § Recovery guidance), so only a new
  account's `kae add` takes this route.

### Per-directory shared bind (`kae pin -s`)

Uses a *denylist*: every real-home entry is symlinked into the shared directory
(`isolation/<pin-id>/<tool>/shared/`) **except** the entries below. Those are
private-copied (not symlinked), so who the directory is logged in as is private to
it while all other files — settings, sessions, memory, MCP configs — stay shared
with the real home.

Hard-coded denylist (always excluded from symlink sharing) — one table in the code,
`constants.PrivateBindItems`, shared with the config validation below so a name
cannot be denied here and permitted there:

```text
claude: .credentials.json  (Linux-only; macOS uses keychain — harmless to list)
        .claude.json       (the /oauthAccount identity cache — see "Identity
                            cache"; only an entry of the real home when the user
                            sets CLAUDE_CONFIG_DIR, denied on all platforms so
                            both configurations behave the same)
codex:  auth.json
```

Unknown files a future tool version adds are **shared by default** (the inverse
of isolated-bind's fail-safe), because shared-bind's purpose is sharing — a new
file is more likely config or memory than an auth secret.

To add extra items to the denylist:
`tools.<tool>.shared_denylist_extra` (bare file names; the hard-coded entries
above are refused at config load to avoid confusion).

A real file already present in the shared directory is treated as a private
override and is never replaced or linked over. Every **symlink** whose name is not
in the intended share set is retracted instead, so a re-bind converges on that set
rather than only adding to it. Known ways a name leaves that set — not a closed
list: it becomes **denied** (otherwise the denylist would govern only new bond dirs,
and a directory bound before an entry was denied — by an upgrade, or by
`shared_denylist_extra` gaining a name — would go on sharing what it was told to
stop sharing), and the real home **no longer has it at all**.

In shared mode the real home's own listing is what states the intent, so an entry
that has left it is no longer intended: bond a directory with `CLAUDE_CONFIG_DIR` set
and then unset it, and the retraction removes `<bondDir>/.claude.json`'s link into the
old config dir, which the identity-write guard would otherwise decline on every pin.

**A real home kae cannot enumerate, or one that lists nothing shareable, is not an
intent.** Both leave the intended set empty without meaning "share nothing" — an
absent home, an unmounted `$HOME`, an isolation variable naming a directory that does
not exist, a tool kae has no real-home rule for, or a config dir that exists and is
empty. kae warns on stderr, naming the home and how many links it left alone, and
retracts nothing.

That way round because the two mistakes are not symmetric. A link kae **keeps** by
mistake is repaired by the next pin. A link kae **retracts** by mistake is not: the
fragment still points the tool at this directory, so the tool re-creates that file
here as a **real file**, and a real file is a private override every later bind
leaves alone — one momentarily unreadable home would silently make a shared bind stop
sharing, permanently. The isolated bind has no equivalent case, because there an
empty list is the configured default and states full isolation positively.

### Per-directory isolated bind (`kae pin -i`)

Uses a per-account *private config dir*
(`isolation/<pin-id>/<tool>/isolated/<account>/config/`): nothing is shared
with the real home by default. Items explicitly listed in
`tools.<tool>.isolated_shared_items` (bare file names) are symlinked from the real
home; the credential and identity are private-copied.

The opt-in list refuses **the same set the shared bind denies** — the same table, not
a copy of it — and for the same two reasons: `.credentials.json` / `auth.json`
because the directory must authenticate as its own account, and `.claude.json`
because it must be able to *name* its own account: an identity cache linked back to
the real home would make every isolated directory display whatever the real home
displays, whichever account it is logged in as.

`isolated_shared_items` is the opt-in share list: default is empty (full
isolation). Re-running `kae pin` refreshes opt-in shared-item links and the
credential copy, and retracts the link of an entry you have *removed* from the
list — the same reconcile the shared bind does, against a different statement of
intent. **Here the intent is the configured list, not the real home's contents**: an
item still on the list keeps its link even when its source is currently missing,
because a missing source is already treated as transient (only what exists is
linked) and retracting it would just re-create it on the next pin.

Two consequences worth stating rather than discovering. A **symlink an operator
placed in this directory by hand is not an override** and is retracted like any
other unintended one — only a *real file* is a private override, because the stale
links this removes are exactly the ones pointing somewhere kae would not point
today, so kae cannot tell one from the other by its target. And an **empty
`isolated_shared_items` still reconciles**, since empty is this field's default and
states full isolation positively — the opposite of the shared bind, where a real
home listing nothing shareable means kae could not establish the intent at all and
says so on stderr instead of retracting.

Re-bind one tool to another account with `kae pin <tool> <account>`:

- **shared (`pin -s`)**: the credential file is overwritten in the
  account-agnostic shared dir (`isolation/<pin-id>/<tool>/shared/`); the new
  account is recorded in the kae-owned mise fragment.
- **isolated (`pin -i`)**: a new per-account config dir is prepared
  (`isolation/<pin-id>/<tool>/isolated/<account>/config/`) with opt-in shared
  links and the new credential; the kae-owned mise fragment's env entry is
  updated to point at it.
- **tree (`pin -t`)**: the tree store stays; the writes are listed in
  § Per-directory tree bind (`kae pin -t`).

In each case the tool picks up the new account on next launch with no change
to sessions or settings, and `KAE_PROFILE` is recomputed (ad-hoc when no
profile matches).

### Private Claude pin plugins

The optional [pin plugin policy](CLI.md#kae-pin-plugins) reads a user-scope
installation under the real `~/.claude/plugins`. The local directory
marketplace and the repository of its local `file:` Git subdirectory
(`git-subdir`) must resolve under the user's home. Reject relative package
sources because they can load code from the shared directory at startup.
The supported package layout is `.claude-plugin/plugin.json`,
`hooks/hooks.json` and direct shell or Python scripts in `scripts/`.
Claude's cache-root `.in_use` marker can be a regular file or a directory.
Skip it on both sides without traversing or copying it. Reject linked markers.
Unsupported layouts require separate management. No marketplace download or
Claude launch is part of this operation.

Within the derived tree or isolated configuration, the write scope is the
selected version's private plugin cache, its marketplace entry in
`plugins/known_marketplaces.json`, its user registration in
`plugins/installed_plugins.json` and its key under `enabledPlugins` in
`settings.json`. Register files before enabling. Other plugins, login data,
conversation history and the real home remain outside the write scope.
The tree binding retains its plugin across account changes. An isolated
binding checks the newly selected account's configuration.

### Per-directory tree bind (`kae pin -t`)

One store for the bound directory's tree, whichever account the directory runs:
`isolation/<pin-id>/<tool>/tree/` ([CLI.md](CLI.md) § kae pin and mise init
Semantics states which directories the tree covers). Sessions, history,
memory and settings stay in it across an account switch; only the credential and
the identity cache that names it change. It takes the shared bind's
account-agnostic store and the isolated bind's opt-in sharing:

| mode | config store | keyed by account | linked from the real home | config entry on an account switch |
|---|---|---|---|---|
| shared | `isolation/<pin-id>/<tool>/shared/` | no | the real home's listing minus the denylist | unchanged |
| isolated | `isolation/<pin-id>/<tool>/isolated/<account>/config/` | yes | `isolated_shared_items` | repointed |
| tree | `isolation/<pin-id>/<tool>/tree/` | no | `isolated_shared_items` | unchanged |

**Linking is the isolated bind's**: the same `tools.<tool>.isolated_shared_items`
list, the same refusals, and the same reconcile, with the configured list as the
statement of intent (§ Per-directory isolated bind).

**claude only.** claude's credential lives in the per-account credential store
(§ Per-account credential store), so a tree binding adds no copy of it: the
fragment exports `CLAUDE_CONFIG_DIR` at the tree store and
`CLAUDE_SECURESTORAGE_CONFIG_DIR` at `credstore/claude/<account>/` or at the
account's managed login (§ Managed login source). codex keeps its
credential inside `CODEX_HOME`, so `kae pin -t` binds no codex until the
measurements in [ROADMAP.md](ROADMAP.md) § Place navigation and the tree mode
exist; [CLI.md](CLI.md) § kae pin and mise init Semantics states what the user
sees.

**An account switch** (`kae pin claude <account>` in a tree-bound directory) keeps
the fragment's `CLAUDE_CONFIG_DIR` entry and the tree store's contents, and writes
what names the account, beside what every re-bind rewrites (`KAE_PROFILE` and the
companions, [CLI.md](CLI.md) § kae pin and mise init Semantics):

- the per-pin harvest pass over every store the directory has
  (§ Per-directory credential store);
- the new account's credential store, from its snapshot under the same harvest
  and attribution rules as any bind, unless the account has a managed login;
- `/oauthAccount` in `tree/.claude.json`, after the credential and re-read
  immediately before the patch under the pin lock
  ([ARCHITECTURE.md](ARCHITECTURE.md) § Known Traps), since every claude in the
  tree writes that one file;
- the fragment's `CLAUDE_SECURESTORAGE_CONFIG_DIR` entry and its account record.

The switch takes the locks of every `kae pin` ([ARCHITECTURE.md](ARCHITECTURE.md) § Locking).

The identity cache is one per tree, so when the account changes the label there is the
previous account's; it follows the shared bind's rule ([CLI.md](CLI.md) § kae pin
and mise init Semantics). The switch reaches the next claude launched in the tree.
Observed once (Claude Code 2.1.284, macOS, 2026-10-03): a claude already running in
the tree kept showing the previous account and kept working for several minutes with
no login prompt, while one launched after the switch showed the new account and
listed the first one's conversation in `/resume`. Whether the first refreshed its
token in that window was not observed, so kae makes no claim about what a running
claude does when its token next refreshes.

Every other command treats a tree fragment and its store as it treats the other
modes' ([CLI.md](CLI.md) § kae pin and mise init Semantics, § kae uninstall
Semantics and § kae ls Semantics); `kae doctor` has no finding of its own for it.

### Global isolated home (`kae use -i` / `kae run -i`)

Both `kae use -i` and `kae run -i` use the same per-account store:
`isolation/global/<tool>/<account>/`. State written by one is visible to the
other, so the shared location is never invisible: `kae run -i` prints the exact
home and that it is shared with `kae use -i <account>`, and `kae status`
surfaces the global-isolated homes.

`kae run -i` holds a shared path-lifecycle lock while it supervises the child.
Concurrent shared `kae use -s` in other terminals can still switch the real home.

For Claude, `run -i` also holds the per-account credential lease used by
`--shared-config`. Both modes retain their locks through child exit using the
process guard described in [ARCHITECTURE.md](ARCHITECTURE.md) § Locking.
A concurrent launch can reuse the
isolated home when it has a private identity file, the verified login matches
or supersedes the saved snapshot, and no pre-split credential needs migration. It leaves the account snapshot,
credential, and identity file untouched during reuse. Preparation is exclusive.
Exclusive launch preparation for either mode refuses to replace a live
credential when the saved copy has the same known expiry and different
credential contents.
The macOS explicit file path keeps the lease exclusive. A `kae pin` that writes the
account's credential store returns `lock_busy` while the lease is held; one that binds to the
managed login goes on beside open conversations (§ Managed login source).

`kae run -s` uses the real home and holds the per-tool lock for the full child run.
For claude it changes no global login: its child reads the managed login through
`--settings` and runs in that login's directory
(§ Claude shared-config launch); other tools have their previous login restored.

### Claude shared-config launch

`kae run claude <account>` defaults to `--shared-config` and uses the account's existing credential
store and a separate config directory under
`isolation/global/claude/<account>/.shared-run/`. Claude's identity cache stays
private to that directory. After [shared-config relogin](CLI.md#claude-shared-config-relogin)
selects a provider-owned login, the configuration and credential namespace
both come from that selected private directory. Kae uses the exact selected
`CLAUDE_CONFIG_DIR`, with no secure-storage override, and checks the
registered user and workspace, the scoped Keychain item or private file,
Claude's sign-in status, and who owns the credential itself. An invalid selection
or failed verification stops the launch, except that an owner kae cannot read is a
warning ([CLI.md](CLI.md#claude-login-of-another-account)). Claude owns credential writes in this directory, and kae leaves the
saved snapshot and the account credential store used by other modes intact.
A relogin a person starts shares the account's leases with foreground launches
([ARCHITECTURE.md](ARCHITECTURE.md) § Locking). An open conversation keeps the
directory it started with. While that directory's login works, kae writes nothing
there, because two directories that renew one login would end it for each other, and
the next launch uses the newly selected directory. When the selected directory's login is
signed out, kae moves the approved login into that directory's item and removes the
staged one, so one store holds it
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md#moving-an-approved-login-into-a-signed-out-one)).
Open conversations then use it. Observed on 2026-12-25 with stock 2.1.355, fictional
credentials, a fake `security` and a loopback provider, not with the production
Keychain:

- A signed-out item has empty `accessToken` and `refreshToken` and `expiresAt` 0; a
  test member beside `claudeAiOauth` stayed.
- A valid login written into the item reached an open conversation after 22 to 30
  seconds of trying, or at the first message after 45 quiet seconds, whether or not its
  `--settings` named the store. Changing the store in a `--settings` file, or in the
  configuration directory's `settings.json` of a conversation started with
  `--settings`, never reached it (about 110 seconds, 16 messages).
- A login written while a renewal of the old one was in progress stayed, both when the
  provider then rejected that renewal and when it accepted it (two runs each). Claude
  writes the old login back just before it renews, so kae reads the item again after
  writing.
- The conversation's `/status` can keep showing the earlier organization name.

A launch that finds the selection
moved after its checks stops with `lock_busy`. A setting that an open conversation
changes after the relogin stays in its own directory and does not reach later
launches, which includes withdrawn workspace trust and an MCP server turned off.
Whether the provider ends the previous login when the same account approves a new
one is unverified. These
checks establish local routing and sign-in evidence. Attribution of a live
model request is tracked in [ROADMAP.md](ROADMAP.md#authentication-maintenance).
A claude `kae run -s` names the same selected directory as its child's
`CLAUDE_CONFIG_DIR` unless the user's own value is set, and prepares it before the
child starts under the same leases with the same preparation (links, authentication
settings, inherited approvals and trust, the recheck of the selection) and the same
owner check, without the sign-in status check or the refusal of authentication overrides in the
environment, so the child's account record stays in that directory's
`.claude.json` (§ kae run Semantics in
[CLI.md](CLI.md)).

The opt-in `kae run -i --managed-login claude <account>` shares that selected
login with the account's global isolated home until Pin, `use -i` and `run -i`
use it by default
([ROADMAP.md](ROADMAP.md#per-account-credential-store-convergence)). Its
`CLAUDE_CONFIG_DIR` stays the isolated home, and
`CLAUDE_SECURESTORAGE_CONFIG_DIR` carries the exact selected path spelling,
which Claude resolves to the same Keychain service or file as the
shared-config launch (§ Credential storage resolution). After the run lease,
kae takes the managed login's account lease in the order renewal uses. It
holds that lease shared through child exit, so managed renewal and a person's
relogin can proceed while a scheduled browser renewal of a working login waits; under the
explicit macOS file driver it holds the lease exclusively, and a relogin returns
`lock_busy`. Before official
sign-in status kae checks the selected directory's and the project's
settings, requires the selected profile to name the saved account's user and
organization, and checks the credential's owner as managed renewal does: the
user and organization stored beside the grant at the address Claude reads
must equal those the selected directory records. Kae reads the Keychain item
only through `/usr/bin/security`
([SECURITY.md](SECURITY.md#unattended-keychain-reads)); each read ends after
three seconds, so these two reads before launch can add about six seconds
beyond the store lookups and sign-in status. A dialog, timeout or failed read,
an absent item under the Keychain driver, a credential without those
identifiers, or a macOS item beside the selected file, which stock Claude
reads first, is unverified. The profile and status cannot attest the credential:
in a 2026-12-10 trial of stock 2.1.339, status reported the configuration
directory's cached identity while the provider saw the redirected store's login.
Preparation writes only the isolated home's identity file, from the selected
profile, and never reads or writes the account store or a legacy copy in the
home. Before launch kae rechecks the selection, that the home and generation
stay inside the data directory, the home's settings and identity, and the
credential's owner. A failed check stops the launch without falling back to
the account store or a saved login. After Claude exits, still under the
leases, kae checks the owner again. A session can sign the shared credential
out or into another account, for example with `/login`, and other sessions of
the account then pair it with their own profile, so kae warns and names the
shared-config relogin. The next launch through this route is refused until
the credential matches. Plain `run -i` and bindings keep the account store.

Cached account listings and watch reports can expose the last matching
managed selection update using local metadata. See
[Claude shared-config relogin](CLI.md#claude-shared-config-relogin).

The [per-user browser maintenance job](CLI.md#automatic-login-maintenance)
uses official `auth status --json` to check the subscription deadline for
a verified managed store before considering browser eligibility. The
deadline check can run under shared leases while a managed session
is open. Scheduled browser renewal acquires exclusive account leases, or the
shared ones when the selected login is signed out, and
stages an eligible official browser login in a new private configuration
directory and requires a later deadline before selecting that directory.
A missing deadline or an unverified store leaves the current selection in place.
A foreground managed relogin reads the same official deadline for the
directory it has just selected, after that item's revision has settled; what
it records is in [Claude shared-config relogin](CLI.md#claude-shared-config-relogin).
A status that reports `loggedIn` false is read as a sign-out, also when the
client then exits non-zero; it counts as the selected store's only when its
`configDirectory` names that store. The job records it as a provider rejection
only under the further conditions of
[Automatic login maintenance](CLI.md#automatic-login-maintenance).

The [managed renewal action](CLI.md#claude-shared-config-relogin) checks an
existing selected macOS login Keychain item and requires an independent grant.
Saved comparisons use the same silent reader for Keychain snapshots or a
private file read for the configured file backend. Comparison tokens must
either form a valid distinct pair or both be explicitly empty. Account
metadata and authentication settings use bounded, owner-checked reads.
Settings links are resolved before the bounded read.
The comparison covers the ordinary Claude service, both the canonical and
configured spellings of the legacy per-account store, and paths exported
by supported managed directory and global bindings. A binding that exports
the selected generation shares the login being renewed and is not compared
([Managed login source](#managed-login-source)). A pre-split binding
uses its recorded config directory as the credential base. Each service
is derived from the exact spelling. Kae also checks the corresponding file
fallbacks. Missing or inconsistent binding evidence stops the comparison
when kae cannot establish the full set of addresses.
Kae does not exchange the grant itself. A due renewal starts stock Claude
Code 2.1.339 or later as `auth status --json` for the selected configuration
directory, and that client renews under its own `.oauth_refresh.lock`, as it
does at any launch within about five minutes of access expiry (a confined
2.1.339 trial on 2026-12-10 against a loopback provider renewed with 295 seconds
or less left and not with 305 or more).
Kae therefore treats a grant as due only within five minutes of access expiry.
The child's environment names the selected directory as `CLAUDE_CONFIG_DIR`
and carries no token. Its JSON must report that directory, because the client
also writes its account cache to `.claude.json` there.
Before starting it, kae requires the independent-grant comparison above and
evidence that no writer that renews without that lock can run on this data
root: older kae builds that exchanged a grant directly, and the Claude Code
releases they launched. Without that evidence the attempt is unavailable.
Kae holds shared runtime, account and native leases, so open managed sessions
and launches continue, and gives the detached writer guard copies of them.
Once the client starts, the guard lets it run for up to one minute, the age
after which Claude Code abandons a renewal lock, even when kae stops waiting or
exits. A client still running keeps the attempt's private work directory; a
later attempt removes such directories 30 minutes after their last change. A
guard that never starts reports the attempt unavailable. Kae stops waiting when
the client exits, then reads the item. A
replacement pair with a later access expiry, whose grant and local identity
still match the registration, reports `refreshed`. An unchanged item, or a
client still running when the attempt's time ends, reports retry-later. When the
provider rejects the grant, Claude Code empties the stored token pair; kae then
reports `relogin_needed` without writing the store, leaves the new sign-in to
the browser path, and reports the access expiry and sign-in deadline it read
before starting the client. `state.json` keeps them with the identity digest
([State](DATA-MODEL.md#state)). Any other change reports
`managed_refresh_unconfirmed`.
Before it reads the grant, a non-preview renewal waits up to 5 seconds
while Claude Code's `.oauth_refresh.lock` or its `.owner` record in the
selected configuration directory exists and was touched within the last
minute, the age after which the client itself treats the lock as abandoned.
Unlike the quota reader, which treats either entry as pending at any age,
renewal applies that age so an owner record left by an abnormal exit cannot
block it indefinitely.
Kae never takes or removes either entry. A grant that another client
extended meanwhile is then not due. A lock still held after the wait reports
retry-later.
The candidate refuses a file fallback.
The internal scheduled watch checks Claude consent for the named account at
dispatch and again before starting the client. It uses the same transaction
and reports the managed-store outcome separately from the saved login's expiry
estimate. The browser pass of the automatic job tries a renewal only with the
same account-scoped consent; no build provides one yet, so it starts none.

The launcher links existing `settings.json`,
`settings.local.json`, `CLAUDE.md`, `keybindings.json`, `projects`, `sessions`,
`commands`, `agents`, `skills`, `plugins`, and `rules` from the normal
Claude home, subject to `shared_denylist_extra`. A regular local override
takes precedence. If Claude replaces a file link with a local file, subsequent
runs keep that override. Kae prepares `projects/` when it is absent so
new saved sessions use the shared directory. The launcher is for subscription
login and checks the environment and local settings for known authentication
overrides. A `CLAUDE_SECURESTORAGE_CONFIG_DIR` entry, including an empty value,
in the `env` of the configuration directory's `settings.json` is refused because
Claude applies it over the launcher's value. The linked real file never
reaches that check with the entry: the directory holds a copy without it
(§ User settings reference). `run -i` applies the same check
before it prepares the account store. Managed settings still follow Claude Code's own precedence.
The resume preview's record lookup is in [SECURITY.md](SECURITY.md)
§ Resume record lookup.
Claude launch arguments may supply a session-local `--settings` object
containing only `permissions`. Kae passes the checked JSON inline so Claude
uses the same policy even if the source file changes.
An exclusive account lock protects link and credential preparation. The
launcher then holds the shared side while Claude runs, so more launches of the
same account can verify and reuse the prepared stores without rewriting them.
A newer saved snapshot requires exclusive preparation for the snapshot-backed
route. Claude coordinates refreshes in the credential directory used by the
launch.
Other kae commands that prepare credentials for that store take the exclusive
side of the same account lock, or a tool-wide isolation writer lock, before
they write it. They return `lock_busy` while a
Claude account lease is held by `--shared-config` or `run -i`.
Relink takes the exclusive account lease.
The explicit macOS file driver holds the account lock exclusively for the
whole run. This driver selects the store used by kae. On macOS, Claude controls
where it saves refreshed credentials. A successful Keychain write can remove
the credential file, while a write timeout can leave stale credentials in
the file after the provider accepts a refresh (loopback trials with fictional
credentials).
An ordinary launch reports overrides for items with a shared source.
`kae run --relink-shared-config claude <account>` backs them up to a private
`.shared-run-backup-*` sibling directory before restoring the links.
The account's statusline record is tracked separately
as described in [CLI.md](CLI.md) § Claude statusline input.

Claude's shared global configuration can supply completed onboarding, theme,
accepted trust for the current workspace, user-scope MCP definitions and
account-move approvals (`/approvedAccountMoves` members in the observed form).
An approval the shared source withdraws, or whose record there becomes unknown,
is removed from the private configuration at the next launch; private approvals
not in the observed form receive none and keep their value. Inherited approvals
are inheritance records, so a relogin takes them from the shared source again and
a withdrawn one stays out of the new store; an approval the store made itself is
not carried into it.
Kae copies those fields into the private configuration while preserving local
values. Launch and relogin retain previously inherited workspace trust while
the shared source still confirms it. Relogin uses the outgoing store's
inheritance records to revalidate trust for workspaces beyond the current one.
Relogin also carries the outgoing store's own values, those no inheritance
record covers, into the new store: theme, onboarding, user-scope MCP servers, and
for any workspace its disabled MCP servers and its accepted or declined trust. A
workspace's record moves whether or not its directory still exists or the shared
source has it, and kae does not prune it. A value the outgoing store deleted after
inheriting it is recorded in the new store's inheritance records as deleted, so the
shared source does not bring it back. When the outgoing `.claude.json` itself is
missing, only inherited workspace trust and account-move approvals count as
deleted; the shared source decides the rest. What cannot be copied is a warning
([Claude shared-config relogin](CLI.md#claude-shared-config-relogin)).
A launch does not inherit which MCP servers a workspace turns off: the servers
the current workspace turns off in the shared source are left out of what it
inherits.

A launch while another Claude of the account runs adds the settings the shared
source gained, and replaces the values it changed that are still the inherited
ones, under Claude Code's save lock described below: it reads the shared source,
the private configuration and the inheritance records again under the lock, and
the lock also serializes the records between launches. When the lock stays held
for a second, or the write fails, one warning gives the cause and the kinds left
out, acknowledgements included, and the launch goes on; `--no-prompt` still
checks the workspace trust the private configuration then holds. The private
configuration serves every workspace, so an MCP server that any workspace turns
off in the shared source is not added beside a running Claude: a warning names
the kind, and a launch with no other Claude of the account running adds it. Once
such a launch from one workspace has added a server that another workspace turns
off, a launch from that other workspace returns `lock_busy` until no other Claude
of the account runs; starting from the workspace that turns it off first avoids that. A launch
also closes inheritance records an earlier one left open, under the same lock,
so a value removed afterwards stays removed. A value the shared source withdrew
or turned off is not taken back from a running Claude: the launch returns
`lock_busy`, names the kinds and changes no setting. Names, values and paths are
in none of these messages. Before it judges the settings, the same launch
creates the links of shared items the directory lacks, and they stay when it
then stops. A link to another target or of an item no longer shared still
returns `lock_busy` with the item's name.

Each launch also gives the private configuration the real home's
acknowledgements of Claude's screen notices, such as Code Mode's
`codeModeCaveatsAcceptedV1` and `codeModeAutoModeCaveatAcceptedV1`, whatever
organization the account is in. One is a top-level member that holds exactly
`true` in the shared source and whose name has the tested shape: camelCase ASCII
whose last word, before an optional `V` and digits, is `Accepted`,
`Acknowledged`, `Dismissed`, `Seen` or `Shown`, or that starts with `hasSeen`,
or has the form `hasCompleted…Onboarding`. A name with a denied word is not one,
compared word by word ignoring case and a plural `s`: Org, Organization,
Account, Subscription, Plan, Billing, Cost, Usage, Pricing, Credit, Overage,
Migration, Migrated, Reset, Cache, Cached, UUID, Id, Bypass, Permission,
Dangerous, Trust, Data, Privacy, Terms, Grove, Policy, Consent, Training,
Upload; nor is `claudeInChromeAccepted`, the consent to let Claude operate the
browser. Code Mode's two names of the 2026-12-18 approval in
[ROADMAP.md](ROADMAP.md) are acceptance rows of `TestClaudeAcknowledgementName`.
kae adds such a member as `true` only while the private configuration has no
member of that name, and keeps no inheritance record of it: a private value
stays, the shared source withdrawing it removes nothing, and neither a relogin
nor a launch's check of the inherited settings looks at it, so a new
acknowledgement never makes a launch return `lock_busy`. The launch adds them
under the shared side of the lease too, while another Claude of the account may
run and save the same file, so kae writes it under Claude Code's own save lock:
the directory `.claude.json.lock` beside the file in its resolved directory,
made with `mkdir`. Claude Code takes that lock for its saves of the file and
re-reads the file under it. While another holder keeps it, Claude waits; once
that lasts about 1.5 seconds, some saves, such as those at the start of an
interactive session, go ahead without the lock and others are skipped (observed
2026-12-22 with 2.1.353 to 2.1.355 in an isolated home; 12 of 12 holds of up to
1.5 seconds saw no write). So kae holds the lock only while it re-reads the
files, computes the change, replaces the file and writes its records: it starts
no process, reads no Keychain item and waits for no other lock meanwhile. kae
waits up to one second while the lock is held, reads the files again under the lock and
replaces it atomically, then removes the lock only while it is still the
directory kae made. When the lock stays held, by a save in progress or a lock a
stopped Claude left behind, or the write fails, kae adds nothing, warns in the
same line as for the settings (the exit code is unchanged), leaves the lock as it is and launches. `kae doctor`
names, per account, the acknowledgements still missing from the private
configuration (`claude_acknowledgement`, warn), and the other `true` members of
the shared source that kae does not carry (`claude_acknowledgement`, ok: with
several accounts, one line for the names every account lacks and one per account
for the rest), never a value. The credential and identity data stay in the
stores selected for the launch.

### Codex shared-config launch

`kae run codex <account>` defaults to `--shared-config` for a captured file
login and uses a separate, private
`.shared-run` under the account's global isolated directory. It bootstraps
`auth.json` from a captured ChatGPT file login and checks that later copies
still match the account. Before launching or copying an expired capture, the
launcher checks for the same captured refresh token and a newer file login
for the same user and workspace in the shared source home. A different
refresh token there is evidence of possible rotation. The launcher returns
the recovery reason in [CLI.md](CLI.md#codex-connection-status) without
starting Codex or copying the obsolete capture. A refresh written there is
retained, and deleting
the private login does not reapply the capture on the next run. The launcher
links `config.toml`, `AGENTS.md`, `AGENTS.override.md`, `sessions`,
`archived_sessions`, `thread-writer-locks`, `skills`, `rules`, and `prompts`
when supported by the effective configuration and the shared denylist. When the
shared home has no `sessions`, `archived_sessions` or `thread-writer-locks`, kae
creates it empty there, as Codex would. The conversations go together with the databases
(§ Codex conversations). The local Codex home and the private
home each maintain their own session indexes.

Codex keeps a second process off a conversation by an exclusive lock on
`thread-writer-locks/<thread>.lock` in its own home, so the locks go with the
conversations. With codex 0.179.0 (2026-12-20, two app-servers on two homes
that shared `sessions`), separate locks let both write one conversation,
neither saw the other's turn, and a later reading of its history lost a turn;
shared locks refused the second with `already has an active writer` until the
first let the conversation go, 60 seconds after its last client left. A
`thread-writer-locks` directory of `.shared-run`'s own, left by an earlier
launch, is moved over. Codex takes `.coordination.lock` there, shared, before it
creates a conversation's lock and exclusively before it removes one, so kae first
takes it exclusively: while kae holds it, no conversation lock appears or goes.
When kae can take it and the lock of every conversation, and the directory holds
nothing but `.lock` files, kae removes them and the directory while it holds the
locks, then links the shared one. When a lock is held, anything else is there, or
Codex creates the directory again before the link, the directory stays as any
local copy does, and kae warns that the account's conversations are not kept off
those of the shared home. The resume
preview's record lookup is in [SECURITY.md](SECURITY.md) § Resume record
lookup. The shared
instruction sources support the symlink exception in [CLI.md](CLI.md)
§ kae run Semantics.
A new launch records the resolved shared source in the private store for
[Codex shared-config relogin](CLI.md#codex-shared-config-relogin).
The launcher passes the session options listed in [CLI.md](CLI.md)
§ kae run Semantics. Other runtime configuration overrides are refused at
this entry point to preserve the selected account and file credential store.
Supported fresh terminal launches share an app-server under the same
exclusive account lease that a direct launch needs. Each terminal holds a
separate client lease. The server uses a private local Unix socket and
prepares a fresh thread with that terminal's working directory before the
stock Codex UI attaches. Terminal-local launches
use a private relay to route each turn to an authenticated executor in that terminal. The account
server holds the credential lease and the executor inherits the terminal's
environment. The terminal-local server applies the environment allowlist and
reuse rules in [CLI.md](CLI.md) § kae run Semantics. The ordinary shared
route continues to compare its inherited environment. A failed or
unconfirmed startup never falls back to a second engine.

For [queue integration](CLI.md#codex-connection-status), the relay needs to
establish which executor will run the next queued turn. An accepted
`turn/start` from the controlling terminal establishes that selection.
On an explicit resume of the original, unloaded thread, the relay can also
prepare it without starting a turn. Once the terminal holds the control lease,
the relay verifies the App Server generation and checks that the resumed
thread is idle. It sends `thread/settings/update` with the same settings it
applies to a turn from this terminal. It then requires `thread/read` to show
the same idle thread with only this executor and its working directory.
If this fails, queueing still requires an accepted `turn/start`.
Unsubscribing or observing thread closure clears readiness and invalidates
outstanding turn replies.

The [exit and headless resume modes](CLI.md#reopen-in-this-terminal-or-send-one-new-turn)
require the original shared record. The interactive route waits for release before
starting a second client on the destination account's server. Selecting another
workspace on the source server could close other clients' threads. Saved logins
on a server do not establish per-thread account isolation. The unattended form
runs `codex --no-daemon exec resume <uuid> -` or `claude --print --resume <uuid>`
with caller input. The [managed headless form](CLI.md#managed-headless-resume)
accepts a restricted child command and reuses the same checks. Its process
replacement uses the existing run-lock guard, which holds kae's leases while
the child retains the caller's PID and inherited descriptors. Both Claude
headless forms hold the same conversation lease across accounts. For Claude grants the
first session-owner entry in the head window must identify the requested session
and a login. A later session-owner never replaces it for this check.

#### Codex conversations

The app homes of `kae app`, `.shared-run` and the homes of login copies have one set of
conversations: `sessions`, `archived_sessions` and `thread-writer-locks` of the shared Codex
home as links, and the databases of its `sqlite_home`. A home has all of it or none. Denying
one of the three items denies all, and so does one that is a link in the shared Codex home or that
another user can change. A home that still has conversations of its own gets no
new link, nor does one whose own writer locks are in use: its Codex would write shared files that
only its own database lists. The databases are where a Codex on the shared home keeps them: `sqlite_home` of
its `config.toml`, else `CODEX_SQLITE_HOME`, else that home. An app home gets the path in its own
`config.toml`. A direct launch, one on a login copy and the account's server get it as
`-c sqlite_home=…`, because `config.toml` is a link there and a variable would reach a Codex that
is started inside on another home; a child other than `codex` gets the variable.

Measured with codex 0.179.0 on macOS (2026-12-22 and 2026-12-23, isolated homes, a local
provider, no real login):

- Two app-servers on two homes used the shared set at once. The conversation that one had
  open was refused in the other (`already has an active writer`), others opened.
- The database has a conversation by its path in the home that wrote or first read it. When
  that path is gone the conversation leaves the list and does not open by ID, though its file is
  there under another path; with a link at the old path it lists, reads and resumes. So kae
  leaves links where a home was ([DATA-MODEL.md](DATA-MODEL.md) § ChatGPT app homes).
- A file that is only put in place is not in the list of a client that reads the database
  alone, as the ChatGPT app does. `thread/read` by ID enters it, archived, compressed and
  `exec` ones too, in about 0.02 seconds. The listing that scans files did not enter three new
  files among 13,000, and its scan stops at 10,000 files, so kae asks by ID.
- `thread/name/set` gives a name to a conversation and refuses an archived one.
- A conversation that was only entered lists with its name, but `thread/read` and
  `thread/turns/list` give no turn of it until Codex opens it (`thread/resume`), which makes all of
  them. An archived one does the same after `thread/unarchive` (also with 0.180.0-alpha.5,
  2026-12-23).
- The list of `codex resume` has the `cli` and `vscode` conversations that are not archived, of the
  signed-in account and the configured model provider. `thread/list` without `currentAccountOnly`
  and with an empty `modelProviders` has those of all.

Codex compresses older conversations. The feature for it, `local_thread_store_compression`, is under
development and off by default in the source, but in a `~/.codex` in daily use the conversations that
are about a week old were `.jsonl.zst`, with the same content (seen 2026-12-23, where codex 0.179.0
and 0.180.0-alpha.5 are in use). So whatever reads these files takes both forms.

**Continuing a conversation of another account.** The first line of a conversation's file can
have `creator_user_id` and `creator_account_id`. Codex has a feature for its terminal clients,
`cli_resume_account_check`, that refuses `thread/resume` of a conversation when either differs from
the ChatGPT login (`-32600`, `This thread was created with a different ChatGPT account or
workspace.`). It is under development and off by default. A conversation without either opens, and
`thread/fork` has no such check. The fork has all turns, an ID of its own, `forked_from_id` and the
present login as its creator. Its file continues that of the original (`history_base`), which has to
stay. Measured with codex 0.179.0 and 0.180.0-alpha.5 (2026-12-23, isolated homes, fictional
logins); with 0.179.0 also through `codex resume` and `codex fork` in a terminal, with a local
model provider, because the terminal client does not start without a ChatGPT backend otherwise.

`codex features list` prints the state of the feature for the home and settings it runs with. That
it covers everything a server decides on is not verified. For a workspace login it asks the
ChatGPT backend for the workspace's settings, and exits 1 when it gets none.

On an upgrade of codex, check these three: the stage and default of `cli_resume_account_check` in
`codex features list`, the refusal of `codex resume` with it on, and that `codex fork` of the same
conversation works.

**Moving a home's own conversations.** kae does this at `kae app open` for a closed app, at
`kae app rm`, and at a direct launch under the account's lease. It first moves over the home's
own writer locks as above, then takes the shared lock of each conversation that has one; when
either is held, everything stays. All files of one conversation (by the ID in the file name,
in both directories, `.jsonl` and `.jsonl.zst`, rewound ones included) move together to the same
relative path. Each gets its second name by a hard link, or on another volume by a copy that
appears whole, before it loses the first, so an interrupted move leaves every conversation in
place and the next one goes on. A file already there with the same content counts as moved; one
with other content, or any other file of that ID, keeps the home's conversation in
`kept-conversations`. kae writes to no database and leaves the home's earlier ones.

A volume without hard links gets such a copy too, on the disk before the first file goes.

**Entering them into the database.** Then kae starts `codex app-server` on the
[index home](DATA-MODEL.md), which has no login, and sends `thread/read` for each conversation and
`thread/name/set` where the last line for it in the old home's `session_index.jsonl` has a name and
the database has none. The program is the ChatGPT app's own Codex, else the one on `PATH`; for a
direct launch, the one on `PATH`. A mise shim is resolved first, because it finds no tool under the
`HOME` of the index home, and `PATH` is the caller's. With `features.plugins=false` the server
opens no connection; without it, it asks github.com, api.github.com and chatgpt.com for plugins
(0.179.0, 2026-12-23).

A conversation that an earlier kae wrote through `.shared-run`'s link is in the shared directory
already, but only the database of the home it ran on lists it. So the first launch notes each home of
the account that has one, `.shared-run` and that of the login copies while none runs, with the names
in its `session_index.jsonl`, and marks it with an empty `.kae-shared-databases`. A launch that is to
keep the conversations apart does so too, before the home moves, unless the home never had the shared
ones. The same server then reads the IDs from that database with `thread/list` (`useStateDbOnly`),
every source but subagents. `unindexed.json` keeps the cursor of the last page it read, and the next
launch goes on there. With one that Codex does not take (`-32600`), kae starts again. The database
that a moved home gets for its own conversations is noted each time the home is about to share them
again, for the names that only it has, and not while they stay apart.

What is still to do is in `unindexed.json`. Every launch goes on with it, also one that keeps its own
conversations apart, unless kae does not share the directories because they are unsafe. It spends at
most 20 seconds, only half of them on the databases when conversations wait, and asks first for what
failed least, then for the conversation that began last. An answer `-32600` is final, as for a file
Codex cannot read. After any other failure the conversation or database stays there for a later
launch; after three launches in a row that entered nothing, kae waits an hour, and twice as long
after each further one, up to a day. Not carried over: the names of archived conversations, the
memories and goals in a home's earlier databases, and the names that only the database of a home
has when the home is split again before that database was read to the end.

**Keeping apart what was shared.** The links at a path that Codex recorded have to stay, so a home
that is to keep its own conversations moves instead, before its next Codex starts. An app home gets
a new ID. `.shared-run` becomes `.shared-run-split` with the login and everything else in it, and the
home of the login copies `apps/codex-run-split/<account>`; `.shared-run` then has only the links. When
the conversations are shared again, `.shared-run-split` gets its first name back once its own have
moved. A login at `.shared-run` meanwhile is from an earlier kae. The next launch keeps it in a
preservation record, with a notice, and goes on with the login of `.shared-run-split`, or says that
there is none; a second copy of that login it only removes. One it cannot read safely stays, with a
warning that says what to do, and
until it is gone the home does not move back. Both moves need the account's lease
and no Codex on a copy of the login; otherwise the home stays as it is, with a warning. A Codex never
runs on `.shared-run-split` with shared conversations.

Before such a move, kae puts the home's `state_*.sqlite` files into `earlier-databases` there, and
Codex makes a new database from the home's own files. The earlier one has the shared conversations by
paths that go on working. Codex would open one from it and lock it in the home's own
`thread-writer-locks`, which a Codex on the shared home does not look at: of four turns that two
Codexes completed that way, two were readable afterwards (0.179.0, 2026-12-23). Without that
database the split home neither lists nor opens it (`no rollout found`).

#### A Codex on a login copy

While the account lease is held, a launch that cannot join runs on a login copy
([CLI.md](CLI.md) § A second Codex on one account) with its own `CODEX_HOME`,
`apps/codex-run/<account>/` in the data directory. kae writes `auth.json` there in the
shape of [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § The copy for a further Codex. Everything
else that decides how Codex runs is a link to what a direct launch on `.shared-run` reads:

- An item that such a launch shares leads to the shared Codex home, or to `.shared-run` when
  the account has its own there. The decision and its checks are the direct launch's.
- An item that neither has, or that `shared_denylist_extra` keeps apart and the account lacks,
  leads to its place in `.shared-run`, where a direct launch would create it. Codex creates a
  file through such a link but not a directory: it would warn and lose an approval rule it
  saves. So kae makes the directory, a **placeholder** that holds only `.kae-placeholder`. What
  Codex saves there makes it the account's own, as after a direct launch. Until then
  every launch treats it as missing, so a shared directory that appears later, or is shared
  again, is used.
- When a link in `.shared-run` leads to a shared item that is gone, maybe for a moment, kae
  leaves it, because the running Codex reads the item there once it is back. The copy leads to
  that link, so neither can save an approval rule while a shared `rules` is gone. The next direct
  launch removes the link, and the copy then reads what the account has in its place.
- `environments.toml`, `hooks.json` and `.env`, which Codex reads from its home and no launch
  shares, are linked to `.shared-run` only when the account has them there. The directories
  `agents` and `plugins` always are; kae creates them there when they are missing.

Each launch on a copy puts these links right again, by rename. kae starts no Codex there when an
item in `.shared-run` is one a direct launch refuses, when one changes meanwhile, when a link
to a shared item remains that `shared_denylist_extra` now denies (the conversations keep their link
then, as said above), or when the copy's home has a
file of its own in place of a link. A relative path in the account's own `config.toml` is the
exception: Codex looks for it beside the link, and stops when a file it needs is not there.
The child gets `--no-daemon`, and
`CODEX_REVOKE_TOKEN_URL_OVERRIDE` at a closed port as a second guard against a revocation. A
shell started from a login copy passes that address on, so kae removes it from every launch on
a home with a login of its own: there, signing out has to end the login.

#### Codex login maintenance

Codex refreshes a login by rotating its refresh token, so two copies of one login cannot both be
refreshed. Before kae refreshes a managed login, it compares it with the saved capture and the
ordinary `auth.json` (`CompareManagedLoginGrants`). `login_owner_id` identifies one completed
login, and a rotation keeps it. A login from an earlier Codex has none, and an earlier Codex that
rewrites the file drops it, so a missing mark alone never proves a separate login. Against such a
file kae takes a different user, or an `auth_time` more than 60 seconds apart in the two ID tokens,
as the evidence: a refresh keeps both. The margin covers a provider that rounds the time. Two
sign-ins from one browser session can have the same `auth_time`, which leaves them unverified ([VALIDATION.md](VALIDATION.md) § Other tools).

For authentication maintenance in an existing managed Codex store, see
[Codex shared-config relogin](CLI.md#codex-shared-config-relogin). The browser
flow checks that the exact staged file contains a renewable login for the
registered user and workspace before replacing the managed credential.
The running-server refresh path renews the server's existing ChatGPT grant.
It checks the cached active login ID, user, and workspace through
`accountSession/list` with workspace metadata refresh disabled before asking
`account/read` to verify the login. It repeats the cached check before and
after one `account/read` request with `refreshToken: true`. This is the same
cached identity check as for browser-approved replacement. The initial
refresh check can lead to an isolated browser approval on macOS when the
cached list and `account/read` both report that the server is signed out. A known
copy of a captured or global grant can be staged separately after checking
the running server. Refreshing that copied grant in place is refused.
With a stock Codex of a verified release
([Codex browser apply](#verified-upstream-versions)), default named relogin and explicit prepared
approval can apply a browser login to the original terminal-local App Server
after verifying the saved and active login. For any other release the adapter
returns `ManagedBrowserApplyVersionError` with the running version before it asks
for the active login or writes anything. The adapter retains the original
owner ID and uses
`getAuthStatus` to confirm the exact replacement access token in memory,
then checks the active owner again. [Security](SECURITY.md#concurrency)
owns the limits on this exchange.
The [maintenance watch](CLI.md#login-maintenance-watch) reads the access
deadline from coherent claims in the verified live login and schedules
the same exchange ahead of Codex's own, at the time given there. Codex renews
from five minutes before access expiry, so a watch that waited for that point
would race it. The running route records the scheduled attempt after
verifying the active login and before sending the refresh request. With
the exclusive credential lease and a verified idle store, a short-lived
owned App Server uses the same protocol over stdio. That route records
the attempt before starting the process. Codex 0.177.3 allows the provider 45
seconds to answer a renewal (`login/src/auth/manager.rs`) but, once its input
ends, waits only 30 seconds for a request in flight
(`CONNECTION_RPC_DRAIN_TIMEOUT`, `app-server/src/message_processor.rs`). The
adapter therefore closes the input only when no request is unanswered and
otherwise leaves it to the guard ([Security](SECURITY.md#concurrency)).
Device-code approval runs on an isolated App Server and uses the same principal
verification as browser approval before adopting a new grant.

## Login Commands

`kae add` launches the official flow and captures the result, and `kae relogin`
launches the same flow against a bound directory's own store, or, outside a bound
directory, for the tool's active global account (docs/CLI.md § kae relogin Semantics).
The [named Claude form](CLI.md#named-claude-relogin) uses standalone
`claude auth login --claudeai` when the selected OAuth credential has
the Claude.ai `user:inference` scope. This covers subscription logins
including Team and Enterprise independently of the stored plan label.
Console and unclassified logins use the interactive flow. A tool with no entry here is one `kae relogin` declines to drive.

| Tool | Command |
|------|---------|
| claude | `claude /login` |
| codex | `codex login` |
| agy | none while its switching is stopped (§ Antigravity CLI) |
| opencode | none while its switching is stopped (§ OpenCode) |
| cursor | `cursor-agent login` |
| copilot | `copilot login` |

On macOS, kae sets `BROWSER` for the official Claude flow when the target
account has a configured Chrome profile. The same environment applies to the
process tree when `kae run` selects a Claude login. See
[Claude Chrome profile](CLI.md#claude-chrome-profile).

Dedicated Chrome setup and visible named browser approval request foreground
activation after a successful open. The handoff targets the unique running
Chrome process for the selected data directory and checks which process
receives keyboard input. An unconfirmed handoff keeps the original open
request and approval attempt available.

While switching is stopped (§ Antigravity CLI, § OpenCode), `kae add` and
`kae relogin` for agy and opencode exit `5`.

## Account Identity (auto-detection)

`kae add <tool>` with no account name defaults it to the live login identity,
read through the optional `adapter.Identifier` capability
(`Identity(ctx, env) (string, error)`). The raw identity is sanitized into an
account name by `cmd` (`[a-zA-Z0-9._-]`, email → local part before `@`, capped
at 64); an explicit name always wins. The per-tool source:

| Tool | Identity source |
|------|-----------------|
| claude | `~/.claude.json` `oauthAccount.emailAddress` — also a switched artifact, so it names the account kae last applied, not the one that logged in last |
| codex | `auth.json` `id_token` email claim (JWT), else `tokens.account_id`. A login whose conflict verdict is a Conflict (§ Resident processes) is refused at capture, whatever account name its email would give |
| opencode | the `/openai` access token's `https://api.openai.com/profile` email claim (JWT), else `/openai` `accountId` (an opaque UUID) |
| copilot | `config.json` (JSONC) `/lastLoggedInUser.login` |
| agy | `~/.gemini/google_accounts.json` `.active` — the active Google account email an older Antigravity login last wrote (legacy, may be stale; the keychain token itself is opaque) |
| cursor | `cursor-agent status` prints `✓ Logged in as <email>` (observed 2026-06-16: single line, no ANSI, exit 0); the `Identifier` parses the text after `Logged in as ` through the runner seam. A non-zero exit, a missing marker, an empty identity, or no answer within 10 seconds is a detection failure. `cursor-agent status` may hit the network — acceptable on the interactive `kae add` path. The limit is there because an interrupt does not end kae while it captures a login ([CLI.md](CLI.md) § kae add Semantics). |

A detection failure (logged out, unreadable, or sanitizes to empty) is a usage
error naming the explicit form, never a silent fallback. Identity reads only
already-trusted live state; it never verifies a JWT signature (the shared JWT
claims decoder is `internal/jwt`).

## Adding A New Adapter

1. Document the live auth locations, drivers, preserved paths, and environment
   conflicts in this file first.
2. Implement `adapter.Adapter` with capture/apply/verify built from `artifact`
   primitives (`json-pointer`, `file`, `keychain`) so backup/rollback and
   redaction come for free.
3. Add structure guards: refuse unknown layouts instead of writing.
4. If the credential is a refreshable OAuth/JWT token, implement
   `adapter.Fresher` (`Freshness(payload) freshness.Info`) using the primitives
   in `internal/freshness` (JWTExpiry / EpochToTime / DecodeObject / …) so the
   switch-time stale warning and `doctor credential_stale` can read its expiry
   and refresh-token state; a static API key or a pointer-only artifact stays
   not-datable — just omit the method (Known=false). Fill
   `RefreshExpiresAt` when the payload publishes the refresh token's own expiry,
   and set `Revoked` for a payload the tool has explicitly emptied or revoked.
   Both are per-tool readings and belong here, not in `internal/freshness`, which
   holds no per-tool knowledge. See the per-tool field map in
   [DATA-MODEL.md](DATA-MODEL.md).
5. Optionally implement `adapter.Identifier` so `kae add <tool>` can default the
   account name (above). Skip it when the tool exposes no readable identity.
6. Implement `VerifiedVersion() string` with the upstream version you verified
   the adapter against, and add that tool's behaviour assumptions to the table in
   [VALIDATION.md](VALIDATION.md) "Upstream Behaviour Assumptions". This one is a
   method of `adapter.Adapter`, not an optional interface — see "Verified Upstream
   Versions" below. Then measure that tool's literals into
   [VALIDATION.md](VALIDATION.md) "Upstream Literal Fingerprints" — or, if the tool
   has no readable artifact, record why in `fingerprintExclusions`. This is enforced:
   `TestUpstreamLiteralFingerprints` fails for a tool that has neither.
7. Add fake-runner / temp-HOME tests for capture, apply, missing-auth, and
   guard-refusal paths.

## Subscription windows

`kae`, `kae ls` and `kae accounts` show the windows a tool's local record holds.
The listing rules, the cache, and the network fallback are in
[CLI.md](CLI.md) § Subscription windows in listings. This section is only where
each tool's local record lives and how its adapter parses reset times.

| Tool | Local record | What kae reads |
|------|----------------|----------------|
| claude | `<config dir>/usage-exact.json`, written by a user's statusline command (including opt-in `kae statusline claude`) from the statusline `rate_limits` input. Claude Code does not write it. | `schemaVersion: 2` with optional `fiveHour` / `sevenDay` objects containing `usedPercent` and `resetsAt` (Unix seconds or milliseconds). The explicit command stores only valid windows and preserves the last record when input has none. For account-owned records, see [Claude statusline input](CLI.md#claude-statusline-input) for handling late callbacks. The config dir is `configDir` (`CLAUDE_CONFIG_DIR`, otherwise `~/.claude`). Names like `usage-exact.json.<suffix>` are temp files and are ignored. |
| codex | newest regular `sessions/**/*.jsonl` file under `CODEX_HOME` | the last `payload.rate_limits` in the bounded file tail: `primary` / `secondary` with `used_percent`, `window_minutes`, `resets_at`. 300 minutes is `five_hour`; 10080 minutes is `seven_day`. From the file's first line, when it is `session_meta`, `payload.creator_account_id`, used only for the codex veto below; rollouts of 0.154 and earlier have none. |

The shapes are what the parsers accept. They are not a claim that every
installed build was re-measured.

The Claude statusline writes Unix seconds for new reset times and preserves
subsecond precision when it keeps an existing deadline expressed in milliseconds.
The local read checks that the stable path still names the opened
file with the same size and modification time. A replacement or detected
change during the read supplies no local windows for that lookup.
The separate shared Claude projection groups successful reads by the opened
file's device and inode before associating them with accounts. It rechecks the
candidate paths after collection to detect replacements and shared aliases.
The identity stays in memory.
The usage reader skips records larger than 1 MiB and non-regular files,
including named pipes. The statusline bridge preserves the modification time
of an identical canonical record when the latest file is a user-owned regular
file with mode `0600` and one hard link, in a user-owned config directory with no
group or other write bits set. It opens the directory and file without following
their final symlinks and checks that they still match before skipping the write. See
[CLI.md](CLI.md) § Claude statusline input for the shared-home scope, the
attribution checks and equal window ambiguity. Account-owned bridge records can include private per-window
lineage tied to the registered capture generation. A repeated alternation for
one reset is exported as a conflict for that window only. The read can
include the last accepted callback and its original time for that capture
and reset. Listings can also use lineage to display an open, undisputed
window omitted by the latest callback.
An omitted window keeps its last undisputed callback through later callbacks
that also omit it. The reader supplies elapsed omissions separately from open
windows, so listings can show each recorded reset time.
The adapter also supplies the original per-window observation time for an
elapsed window with verified lineage. Elapsed windows do not set the reading's
observation time.
Legacy records without lineage continue to use the original window fields.

For Codex, the tail and any creator check use one open rollout, bounded by
its size at the start of the read. The reading carries the modification time
from that same point. The reader skips the candidate if validation finds a
different file at that path, truncation, or a same-size change in modification time.
When the selected quota record is a `token_count` event with a timestamp
at or before that modification time, the reader also carries its recording time.
For a watch's in-memory display assignment, a complete selected line can carry
the opened file identity, absolute byte offset and a digest of the line.
A tail boundary inside a line or a missing terminating newline leaves that
identity unavailable.

Both tools' local and provider inputs require an explicit numeric used
percentage from 0 through 100 for each window, including zero. The decoders
validate each percentage separately so a malformed value leaves other valid
windows eligible. A Codex primary and secondary pair with the same window
length contributes one reading if the normalized percentage and reset match.
If two valid windows of the same length disagree, that pair supplies no reading.

For Codex **network** usage responses, reset precedence is a valid legacy
`resets_at`, then a positive integer `reset_at` within the upstream signed
32-bit Unix-seconds range, then a positive `reset_after_seconds` relative to the
caller's injected request time. `reset_at` strings, fractions, millisecond-scale
values, null and unknown aliases are not guessed or converted. Missing/null
relative values supply no countdown. This normalization applies only to the
network decoder: local rollouts keep their existing absolute `resets_at` parsing
and do not acquire a `reset_at` alias.

The network `reset_at` basis is OpenAI Codex source pinned at
`35145aba212e923f987ccefaf9086ceba31e3b7c`: its
[backend client mapping](https://github.com/openai/codex/blob/35145aba212e923f987ccefaf9086ceba31e3b7c/codex-rs/backend-client/src/client.rs#L879)
copies `snapshot.reset_at` into `resets_at`; the
[protocol window](https://github.com/openai/codex/blob/35145aba212e923f987ccefaf9086ceba31e3b7c/codex-rs/protocol/src/protocol.rs#L2725)
defines that field as Unix seconds, and the
[network snapshot type](https://github.com/openai/codex/blob/35145aba212e923f987ccefaf9086ceba31e3b7c/codex-rs/codex-backend-openapi-models/src/models/rate_limit_window_snapshot.rs#L21)
uses `i32`. These source semantics are not installed-upstream re-verification.
The collector requires exact reset continuity; moving relative-only deadlines
remain unavailable for a forecast ([CLI.md](CLI.md) § Conditional forecasts).

The [isolated Codex file trial](SECURITY.md#quota-collection) checks optional
top-level `account_id` and `user_id` values against the verified login before
using the response. Codex 0.171.0's
[usage response type](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/backend-client/src/types.rs#L44-L67)
defines both values as optional. A missing or null value supplies no
additional identity evidence.

A shared home's file does not name an account. kae keeps it attributed to the
account that owned that mtime, so a switch does not move the previous account's
windows onto the new one until the tool rewrites the file. An isolated home
belongs to the account in its path. A codex rollout's `creator_account_id` can
veto that attribution, never re-attribute it; the rule and its limits are in
[CLI.md](CLI.md) § Subscription windows in listings (**Codex veto**). The adapter
reads the creator as an opaque key (`UsageCreator`), compared with
`CredentialAccount`'s, and never returns the id.

## Verified Upstream Versions

Each adapter declares, via the `Adapter` method `VerifiedVersion()`, the upstream
release its behaviour assumptions were last verified against. `kae doctor`
compares the installed `<binary> --version` against it and warns
(`upstream_version`) when the installed tool is a newer **major or minor**; a
patch bump is silent, except for the Claude trial release described under
**Claude minimum release** below.

This table is **machine-checked**: `TestVerifiedVersionsMatchTheDocs` parses it
and fails when a cell disagrees with the adapter, so the lockstep below cannot be
half-done. Do not reformat the rows without updating that test.

| Tool | `VerifiedVersion()` | `VerifiedOn()` | `--version` output shape |
|------|---------------------|----------------|--------------------------|
| claude | `2.1.355` | `2026-12-23` | `2.1.355 (Claude Code)` |
| codex | `0.179.0` | `2026-12-19` | `codex-cli 0.179.0` |
| agy | `1.2.12` | `2026-10-05` | not re-run; last executed shape was `1.1.24` |
| opencode | `1.18.32` | `2026-09-29` | `1.18.32` |
| cursor | `""` (no signal — see below) | `2026-09-29` | `2026.09.08-6caf4ff` (date-versioned) |
| copilot | `1.0.129` | `2026-12-19` | `GitHub Copilot CLI 1.0.129.` (note the trailing period; an advisory line followed it when measured) |

`VerifiedOn()` is the half the version cannot supply. `upstream_version` only
fires when the installed tool moves past the verified release, so a user who
never upgrades gets **no signal at all** — and cursor, which declares no usable
version, would get none ever. The date closes both: `kae doctor` warns once an
assumption set has gone unchecked for six months. Six, not one or three, because
the version check already covers the case where something actually changed; this
one exists for the case where nothing did, and a warning that fires while the
answer is still right is the kind users learn to scroll past.

The parser takes the leftmost `<major>.<minor>.<patch>` triple of stdout, which
reads all of the shapes above; `TestParseUpstreamVersion` pins the real outputs so
a new shape cannot silently start reporting the wrong version.

**Claude minimum release.** Claude's managed renewal, browser login and
managed-store quota read accept Claude Code 2.1.339 or later instead of
exact releases. The evidence for that floor is confined trials of 2.1.339 on
2026-12-08 and 2026-12-10 with fictional credentials and a loopback provider:
renewal under the refresh lock, renewal timing, and `claude auth login`
passing one HTTPS authorization URL to the executable in `BROWSER`. A later release is accepted without its own
trial. Because Claude Code advances by patch, `kae doctor` also warns
(`upstream_version`) when the installed Claude Code is newer than that trial
release, patch releases included. The warning neither refuses the release nor
changes the exit code. Raising the floor needs a confined trial of the new
release for each of those paths.

**Codex running-turn count.** The turn check before a shared switch lets
`core.turns.active` decide over threads it cannot read
([SECURITY.md](SECURITY.md#active-codex-turns-before-a-shared-switch)), so a
release that changed its meaning could let a switch pass over a running turn.
Before raising the codex version in the table, run the check of that release in
[VALIDATION.md](VALIDATION.md) § Other tools, the row that names `core.turns.active`.

**Codex browser apply.** kae applies a browser login to a running Codex only for the exact
releases 0.172.0, 0.173.0 and 0.180.0 (`managedBrowserApplyReleases`), whatever
`VerifiedVersion()` says. A newer release and a pre-release are not accepted. The exchange relies
on this of the release: `accountSession/list` without a metadata refresh gives the cached login
owner, user and workspace; `getAuthStatus` gives the access token the server holds; and the same
request with `refreshToken: true` loads a changed `auth.json`, without a renewal request to the
provider. On 2026-12-26 Codex 0.180.0 on macOS passed `TestUpstreamRunningCodexBrowserApply` with
fictional logins and a loopback provider: the server held the old token until that request and the
new one after it, and an open conversation sent its next request with the new token. A model
request that was open during the exchange completed; one that the provider then rejected was
repeated with the new token. kae read the previous login back from its preservation record, also
when the server ended before it confirmed. A server that held another login was refused before any
write. The earlier releases have not run that test and rest on other fixture trials: on 2026-12-01
a turn in Codex 0.172.0 kept running while the login changed under the same owner, and on
2026-12-08 Codex 0.173.0 loaded a file replaced under the same owner while a turn was held; the
turn completed and the next one used the new token. Before adding a release, run its check in
[VALIDATION.md](VALIDATION.md) § Other tools, the row that names `getAuthStatus`.

**Claude session registry.** The registry read of
[SECURITY.md](SECURITY.md) § Claude session registry observation depends on an
undocumented layout. On 2026-12-11 the real-home registry of Claude Code
2.1.339 and 2.1.332 held `<pid>.json` files (mode 0644) beside private
`<pid>.<hex>.key` files (0600). Each record had the keys `pid` (number),
`sessionId`, `cwd`, `startedAt` (Unix milliseconds), `procStart`,
`version`, `peerProtocol`, `peerFeatures`, `kind` (`interactive`),
`entrypoint` (`cli`), `pidDomain` (`darwin`), `asksForConvertedSkills`,
`messagingSocketPath`, `name`, `nameSource`, `nameSince`, `updatedAt`,
`status` (`idle` or `busy`) and `statusUpdatedAt`. `procStart` is the
process start in the C `ctime` form, in UTC (`Fri Dec 11 10:28:54 2026`);
it matched the `ps` start time of the running records to the second. Only key
names and these comparisons were inspected, not values. A changed shape drops
records, so rows and counts disappear rather than being misattributed, and the
reading says that a live process's record was unreadable.
Compare the key set again when Claude Code moves to a new minor release.

**Claude account-move approvals and conversation owner.** On 2026-12-14 Claude
Code 2.1.346 on macOS bound each conversation to the account and organization
it started as. The record of an approved move is the top-level object
`approvedAccountMoves` of the config directory's `.claude.json` (`~/.claude.json`
for an ordinary launch). Its keys have the form
`login:<accountUuid>:<organizationUuid>>login:<accountUuid>:<organizationUuid>`,
the first pair being where the conversation started and the second the login
it would move to, and its values are `true`. The key is directed, so a pair and
its reverse are two keys. The real home held one entry, for a pair across
organizations. The owner of a conversation is a
`{"type":"session-owner","accountUuid","organizationUuid","sessionId","via"}`
line in `projects/<project>/<sessionId>.jsonl`, repeated through the
conversation; `via` was `login`. Every line observed in one conversation
had the same values, so that the last line decides is an assumption, not an
observation. Only key names, the key shape and counts were inspected; no
identifiers were recorded. The open questions, including where a shared-config
conversation stores an approval, are in
[ROADMAP.md](ROADMAP.md) § Current work order. kae's reader
([SECURITY.md](SECURITY.md) § Claude conversation owner and account-move
approvals) treats any other shape as unknown. `kae use` compares the two before
a shared Claude switch and stops when an open conversation lacks an approval
([CLI.md](CLI.md#kae-use-semantics)). kae's writer (`kae approve
claude`, [CLI.md](CLI.md#kae-approve-semantics)) adds keys of this form with
the value `true` to the real home's file and refuses any other shape; a
shared-config run's private `.claude.json` inherits them at launch. Compare these shapes again when
Claude Code moves to a new minor release. The table above is unchanged:
this observation is not a trial of the managed paths it names.

**cursor is deliberately exempt.** Its date version parses as a triple, so the
comparison reads the *month* as the minor: the first build of any new month is
"past" the verified one, and doctor would warn every month about a tool built
daily until a human edited the constant. A monthly nag is exactly what the silent
patch bump exists to avoid — a false warning trains the user to ignore the real
ones — so cursor returns `""` and doctor skips it. Its verified date stays
recorded in [VALIDATION.md](VALIDATION.md). It is not re-verified while it is out of scope
([PRODUCT.md](PRODUCT.md) § Tool Tiers).

**Every other adapter must declare one**: `VerifiedVersion()` is a method of
`adapter.Adapter`, so the compiler stops a new tool that omits it, and
`TestVerifiedVersionFormat` (driven off `constants.Tools`) rejects a value that is
neither a triple nor `""` — `VerifiedOn()` is a method of the same interface, and
the same test parses its `YYYY-MM-DD`. kae depends on undocumented upstream
*behaviour* as well as layout, and a behaviour-only change passes every structure
guard. When you re-verify a tool's rows in [VALIDATION.md](VALIDATION.md), bump the
pair and its cells above in the same commit — the check is only as honest as those
staying in step, and the rest of the copy set is in
[.claude/skills/upstream-auth-drift/SKILL.md](../.claude/skills/upstream-auth-drift/SKILL.md)
§ Re-record.
