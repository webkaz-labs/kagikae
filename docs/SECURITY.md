# Security

`kae` reads, stores, and writes live credentials for other tools. Safety rules
here are part of the command contract.

## Mutation Safety Rules (mandatory)

- Never replace a tool home or a mixed-state file wholesale. Mixed-state files
  (`~/.claude.json`) are patched only through the JSON Pointer allowlist
  defined in [ADAPTERS.md](ADAPTERS.md). The allowlist of a shared-config
  launch's private `.claude.json` includes one name rule instead of a list of
  names: a top-level member with the tested shape of an acknowledgement, added as
  `true` only when the real home holds it as `true` and the private file has
  no such member ([ADAPTERS.md](ADAPTERS.md#claude-shared-config-launch)).
  A relogin copies an account's own values of the same allowlist, and its
  workspaces' disabled MCP servers, from its previous private store into its new
  one, both `0600`. An MCP definition can hold a secret, so messages give only
  kinds and counts, never a name, value or workspace path. Trust and approvals
  that were withdrawn or deleted are not restored.
- A [private Claude pin plugin](ADAPTERS.md#private-claude-pin-plugins)
  runs code with the destination account's access when Claude loads it.
  Select only a trusted plugin and local marketplace. Automatic mode trusts
  future supported updates of that selection. Inspect the source package
  before enabling it. Hold the pin lock for installation, refuse linked
  targets and explicit disables, and preserve unrelated registry entries.
  Individual file publication is atomic. Close Claude first to avoid
  competing writes. Recheck status after interruption. If a temporary file
  remains inside a package, the cache check refuses it as unknown. Inspect
  the package and recover it through Claude's plugin management before
  retrying. Do not remove unrecognized files automatically.

- Never delete unknown keys; preserve everything outside the allowlist.
- Preserve the live artifacts before a write. Global transactions use
  `kae rollback`; original-store preservation uses `kae preservation restore`
  with the mapping and retention conditions in [CLI.md](CLI.md) § kae preservation Semantics.
- Hold the applicable locks for the read-modify-write window: per-tool locks
  for global transactions and the origin lease plus the preservation lock for
  original-store restore ([ARCHITECTURE.md](ARCHITECTURE.md) § Locking). Restarting a resident
  process is not part of that window (§ Resident processes).
- All file writes are atomic (temp file + rename, same directory) and set
  mode `0600` for credential files. The temp file is created `0600` and holds
  data only after that mode is enforced. A temp file orphaned by a killed
  process is removed only under the conditions in
  [ARCHITECTURE.md](ARCHITECTURE.md) § Atomicity And Guards; it can remain
  until then, with the written file's mode (`0600` for credential files).
- The real Claude user settings (`~/.claude/settings.json`) are user-owned.
  kae writes one `env` entry there, `CLAUDE_SECURESTORAGE_CONFIG_DIR`, only
  through the user settings reference writer: under its own lock, JSONC
  preserved, atomic with the file's own mode, and only over a value kae wrote.
  It refuses a link, a file of another user or with another hard link, and an
  unrecognized `env`. Before the write, every kae-owned configuration
  directory that links the file takes a copy without the entry, and a link it
  cannot replace refuses the write
  ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)).
- Validate structure before writing; refuse with `unsafe_refused` (exit 10)
  when the live layout is unrecognized.
- Treat an account snapshot's `secret_ref` as derived metadata: account removal and
  rename recompute every ref from the named account and artifact, then refuse the whole
  operation before any mutation if one differs.
- Support `--dry-run` on every mutating command.

## Direct executable removal

Receipt-backed removal checks schema/path binding, owner and permissions, module
identity, binary digest, regular-file type, link count and parent identity. Managed
locations and changed images are refused. The kernel identity comes from
`/proc/self/exe` on Linux and the executing code region's vnode on macOS;
`TestRunningImageIdentity` replaces a running temporary binary with identical
bytes in a new inode to check that pathname/hash equality does not authorize it.
The shared installer lock excludes cooperating writers. Rechecks are not an
atomic conditional unlink against arbitrary external writers, nor a defense
against a malicious process with the same user's write access.

## Secret Handling

- Secret values never enter stdout, stderr, logs, JSON reports, error
  messages, or metadata files. Reports reference artifacts by name, kind,
  target path, and pointer only.
- A parse diagnostic for a document a tool or the user writes (JSON, JSONC,
  TOML) never quotes its content: it names the location and a fixed reason, at
  most a line and column number (`patch.RedactParseError`,
  `patch.RedactTOMLError`, `patch.RedactTOMLEditError`).
- **One documented exception** to the stdout rule: the hidden
  `kae __companion-token <profile> <id> <knob>` credential helper prints a
  single companion token to stdout. It is a git-credential-helper-style seam
  invoked **only** by the mise `exec()` template a companion binding writes
  (see [ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md)); it resolves the value
  from the secret backend at environment-evaluation time so the token is never
  written to disk in the fragment. It is never reached on a human or JSON
  reporting path, and the token's env var is added to the fragment's mise
  `redactions` so task logs mask it. `kae companion list` shows knob names and
  non-secret values only; token values are never printed.
- Account snapshot, backup and preservation payloads are stored in the secret
  backend (OS credential store by default; see
  [DATA-MODEL.md](DATA-MODEL.md#secret-references)).
- The plaintext `file` backend requires explicit
  `security.secret_backend = "file"` in config. It writes `0600` files under
  a `0700` directory and `doctor` permanently warns while it is active.
- `kae` never stores secrets in TOML and never echoes captured values back
  for confirmation.
- The `kae status` `global_isolated` field and `run -i`'s home-path message
  contain only directory paths and account names — never secret values.
- The detected login `identity` (an email or account id stored in
  `account.toml` and shown by `kae ls`/`kae accounts`) is **PII but not a
  secret**: it is plaintext metadata exactly like the account name, never a
  token. It is read from already-trusted live state and never derived from a
  credential value.
- claude's `oauth_account` artifact (the `/oauthAccount` identity cache) is
  **PII but not a credential**: email, account/org uuid, plan fields, no token.
  It is stored in the secret backend anyway, because every artifact payload goes
  there — no path special-cases it, so it inherits the same
  never-to-stdout/JSON/logs treatment as a credential. It is captured from
  already-trusted live state, never derived from a token value.
- The codex keyring payload (the `Codex Auth` keychain item) **is** a
  credential and is treated like every other secret: captured verbatim into the
  secret backend, never written to stdout/JSON/logs/metadata; only the item's
  account attribute (`cli|<16 hex of sha256(CODEX_HOME)>` — derived from a path,
  not a secret) is recorded in `account.toml`.
- The agy keychain payload (the `gemini`/`antigravity` item) **is** a
  credential. kae does not capture or write it while agy switching is stopped
  ([ADAPTERS.md](ADAPTERS.md) § Antigravity CLI; the item's address is in that file
  at commit 946336dc);
  accounts captured earlier keep their saved payload under the same rules as every
  other secret (secret backend only, never stdout/JSON/logs/metadata).

### Unattended Keychain reads

The exact macOS reader is the sole in-process owner of the legacy
Security.framework interaction switch. It serializes native access, verifies
that interaction is disabled before opening the selected store, and restores
and checks the original policy before returning. A failed restoration
discards the result and disables further silent reads in that process.
Existing interactive Keychain commands run in separate processes. Any new
in-process use of legacy Keychain APIs must coordinate with the same owner.

The reader returns an opaque, bounded Go-owned byte copy to its caller.
The caller keeps it in memory and reports fixed errors without the path,
item address, or payload. An ACL denial or ambiguous route stops the read.
The reader verifies the modern database format before a legacy search can
trigger automatic migration. The local reader leaves the ACL intact.
Managed renewal requires evidence for the Keychain namespace Claude Code
renews in and evidence tying the replacement grant to the registered user and
workspace. Cached identity and official sign-in status provide additional
checks. Kae never passes the grant to a process: Claude Code renews its own
item. Normal builds withhold the renewal pending both forms of evidence. The
intended release binary must be verified under its existing signing and
notarization conditions. The native calls are synchronous, so a Go context
deadline can prevent the next action but cannot interrupt a call in progress.

Every read of the selected Claude managed login item that the managed
renewal decision makes goes through `/usr/bin/security`, for a person's
command and for watch and scheduled checks alike: the owner check, the
replacement check, the check that sign-out cleared the grant and the check
that the item stayed unrenewed. The owner check of that item for a
person-started `kae run -i --managed-login` launch takes the same route,
under the 2026-12-11 approval in
[ROADMAP.md](ROADMAP.md#per-account-credential-store-convergence): before
preparation, before the child starts and after it exits. Under the same approval,
which covers what a person starts, so does the owner check of a `kae run -s`
claude target, of a `kae run claude <account>` launch on a managed login and of
`kae doctor` for kae's current account while Claude is enabled. A shared claude
switch that a person starts (`kae use`) takes it under the 2026-12-22 approval
there. Each reads the item once, the switch and the two runs under the account's
native lease, and gives up after the same three seconds in all. A `--dry-run`, a
restore, `kae use --auto`, which runs with no person to answer a dialog, and the
switch a re-login makes right after it verified the account read nothing.
A relogin reads the selected item to see whether Claude Code signed it out, under the
2026-12-13 approval there for that question, and, when it did, the staged login it
then moves into that item, under the 2026-12-25 one
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md#moving-an-approved-login-into-a-signed-out-one)).
A person's relogin reads the selected item once before the approval. The scheduled
pass reads it only when it has a reason to suspect the login: a recorded rejection, or
an official status that says signed out. It keeps the answer with the item revision
and reads that revision no second time; an item it could not read, for example because
macOS asked for permission, waits a day. It starts no read while its next browser attempt
waits for the retry time or for a person. Both read the item again right before the
write, and after it until a read succeeds, for at most about 20 seconds. A dialog,
timeout or failure before the write means that kae does not write the item.
No other item takes this route; comparison items and saved captures keep the in-process reader. That reader first
verifies the route and a unique match from the item's metadata, without the
password; an empty search counts as unverified, because it cannot prove
absence. The command then reads only the explicit login Keychain file, and
the item revision must be the same afterwards. The revision has one-second
resolution, so an in-place change within the same second goes undetected,
and a concurrent renewal that crosses a second leaves the read unverified.
Kae runs the absolute path, never a `PATH` lookup. `security` has no option
that refuses a dialog for this read (`man security`: its `-u` interaction
option belongs to `authorize`), so the read ends after three seconds
(`keychain.SecurityReadLimit`). A dialog, timeout, non-zero exit or changed
revision leaves the read unverified. That stops the renewal decision and the
`--managed-login` launch there; the switch, `kae run -s` and `kae run claude`
warn once and go on, and `kae doctor` says nothing, since only a credential read
and found to be another account's is one. Kae does not wait for an answer to a
dialog. Stdout stays in memory, and the error
names neither the address nor the command's output.

The Claude deadline observation reuses the official status response from
managed-store maintenance or managed launch preflight. While the account is
in use, maintenance can observe under shared lifecycle, runtime
and native store leases. Scheduled browser renewal requires the exclusive account
leases, unless the selected login is signed out. A person's relogin, and the scheduled one
of a signed-out login, share them and change the login under the
exclusive relogin lease ([ARCHITECTURE.md](ARCHITECTURE.md) § Locking). Require the same exact Keychain item revision
across the observation. Keep the official
date or explicit null, observation time and local binding digest in the
private selector root. Writers serialize publication and retain newer
observations of the same revision that agree with the current clock.
Before reuse, verify the registered account, selector publication, selected store, routing and exact item
revision. The automatic Claude pass decides that a login Claude Code reports
signed out was signed out ([CLI.md](CLI.md#automatic-login-maintenance))
from reads of the selected item's revision, as a pass that reads a deadline
makes and no more often, and kae's own revision record. When these do not show it, the
pass reads the item itself, once per revision and not while its next browser attempt
waits, and an item it could not read again after a day (above). A quota watch can reuse a check without the item revision lookup
until its next scheduled tick; [CLI.md](CLI.md#watch-launch-candidates) owns
when. Such a reuse keeps the deadline that the reused check verified.
Maintenance observation, launch and display, including the managed launch note
of `kae doctor`, run the synchronous Keychain metadata lookup in a bounded
child with a private pipe. Display starts no Claude process.
The digest and item address remain private. See [CLI.md](CLI.md) § Claude shared-config relogin.

The Claude worker checks separate ordinary-observation consent before
accessing the default item through the exact login Keychain reader. The
bounded child compares the current and captured refresh grants in memory,
and returns only the parsed date and item revision on the private pipe.
The worker revalidates consent, the ordinary account binding and the
item revision before writing the private date receipt. Ordinary status
uses item metadata to revalidate a saved receipt. An explicit diagnosis can
repeat the consented silent read if the receipt is unavailable.
The ordinary observation triggers a manual re-login reminder without a
provider exchange or a Keychain write.

The quota watch's move of a plaintext Claude credential
([CLI.md](CLI.md) § Watch plaintext moves) is not an ordinary observation and
needs no such consent. Like a launch, it reads the plaintext file itself and
copies it into a preservation record in kae's configured backend. From the
Keychain it reads only kae's own snapshot payloads, which every quota watch
reads for its requests, and it confirms the default item from its attributes
alone (`security find-generic-password` without `-w`) without reading its
secret.

The consented status read can also run the registered executable's official
`auth status` for the ordinary default store. The bounded child output
contributes only the estimate on a matching first-party configuration and
an unchanged Keychain item revision. The display may label the estimate with
the registration that matches the ordinary configuration's local account and
organization record. The label authorizes display only. Re-login handoff and
renewal keep their own grant and store verification.

### Secret enumeration (v0.8.1 `secret_orphan`)

The base `Backend` interface is get/set/delete by key only. `secret.Enumerator`
(optional, `Keys(ctx)`) adds listing, used by the `doctor` `secret_orphan`
check (a secret item with no matching `accounts/<tool>/<account>` snapshot dir).

The mirror check needs no listing and therefore has no such gap: `secret_missing`
asks whether the payload a snapshot *declares* is still in the backend,
which is a lookup of keys the snapshots name. On darwin it is the only one of the
two that reports anything. What enumeration is still required for is the direction
below — a stored key kae has no snapshot for cannot be found by asking snapshots:

- **darwin keychain: cannot enumerate via the `security` CLI**, so
  `keychainBackend` does **not** implement `Enumerator` and the orphan check is
  silently skipped there. `security find-generic-password -s kagikae` returns
  only the **first** matching item; `security dump-keychain` dumps the entire
  login keychain, prompts per item, and is brittle — not a stable path.
- **`file`** (`readdir` over `*.secret`) implements `Enumerator`, so the check
  runs there.
- **Linux `libsecret`** (`secret-tool search --all`, parsing `attribute.key` from
  standard output) implements it too, but the check is not known to work there: by its
  source, upstream `secret-tool` prints the attribute lines on standard error, which
  would leave the list empty. This has not been run on a real machine
  ([ROADMAP.md](ROADMAP.md)). The search output also carries `secret = ...` lines;
  only `attribute.key` is read and the raw output is never logged, so no secret
  value leaks.

`kae account rm` deletes every recorded secret ref before deleting the snapshot
directory. A backend failure therefore retains the metadata needed to retry;
successful deletion followed by a directory-removal failure is also retryable
because deleting a missing backend ref is idempotent. The command first excludes
isolated children/updates and refuses a target still selected by global isolation,
including under `--force`. It does not harvest or delete retained isolation homes.
Where the backend lists its items, the orphan check catches leftovers from manual
cleanup.

`kae account rm` removes such leftovers only from a store inside the data directory
(`secret.DirStore`, the `file` backend). An OS store is shared by every data
directory of the user, so a key without a record here is not proof of an orphan:
deleting it could lose an account registered under another `XDG_DATA_HOME`. Inside the
data directory it removes only listed account keys of exactly that tool and account,
once `accounts/` is readable and the snapshot directory is confirmed gone
(docs/CLI.md § kae account Semantics). The output names the keys, never a value.

The check reads **only the account namespace** (`secret.AccountKey`): a backup,
companion, or env-profile key has no `accounts/<tool>/<account>` dir behind it by
design, so it is skipped rather than reported (docs/DATA-MODEL.md § Secret
References).

### Per-switch `security` read coalescing (v0.8.1)

A single switch reads one tool's keychain service several times (`Detect`, the
backup, and the switch-away recapture). `keychain` provides a context-scoped
read cache (`WithReadCache`) wired into the switch path so those collapse to one
`security` invocation (and at most one auth prompt); writes invalidate the
cached service. The final Codex turn check starts the cache anew, so a switch that
makes it reads once more afterwards ([ARCHITECTURE.md](ARCHITECTURE.md) § Switch
Transaction). Most drivers match by service alone, so the cache is keyed by
service; an account-scoped match (codex's per-`CODEX_HOME` `Codex Auth` item) keys
the cache by service **and** account so a shared service stays correctly partitioned. The
cache is per-command and never spans a child process run (`run -s`), where the
child could rotate the live credential unseen — a cached value would be stale.

## Subprocesses

For a terminal-local Codex launch, `kae run --pass-env NAME` and
`[tools.codex].terminal_local_env` select task context.
Kae keeps those names out of the shared server and foreground client,
and passes their caller-local values to that terminal's executor. Keep credentials
out of this interface. The terminal-local server inherits only the server
settings listed in [CLI.md](CLI.md) § kae run Semantics. The private
comparison record contains socket-scoped digests of the compared settings.
Launch diagnostics show known variable names without their values.
A launching client receives startup events from its own app-server guard over
a private inherited pipe. The guard sends exit status and recognized diagnostic
codes. It classifies a bounded line of startup stderr in memory and discards
the bytes after parsing. It forwards neither raw lines nor paths. After the
listener appears it discards subsequent stderr. Leaving startup closes the
client's observer independently of the server and the credential leases.
The read-only connection report exposes process IDs, account labels, route,
thread IDs, control state and a turn-state snapshot. Turn observation uses the
selected account's existing local App Server. Before any RPC, the connected
Unix peer's generation must match the guarded engine and a live launch record
for that account, home and connection mode. The observer reads only runtime
metadata to verify the peer and takes no exclusive process lease. The
loaded-thread list and the exact-ID `thread/read` with `includeTurns: false`
share a deadline and response budget. The observer requests no turns or items
and sends no resume or start request. It accepts a reply only with a matching
canonical `id` and projects only supported state tokens. Runtime connection
records contain no prompts, credentials, environment values or socket paths.
The relay records queue readiness as a boolean. On a controlling terminal's
explicit resume, only the relay may send `thread/settings/update` to the
verified server to apply that terminal's turn settings. The relay rejects
this method from the client. The
[queue paths](CLI.md#codex-connection-status) come from the managed home and
a separate private launch record. Kae checks the server generation and each directory's device
and inode before returning paths to a query for the controlling PID and thread.

- `security`, `secret-tool`, and binary detection run through
  `internal/runner` (the secret store's `security` and `secret-tool`, and the
  `security` calls of `keychain`, through `runner.ProcLocal` over the bundled
  `proc.Local`) with argv arrays (no shell strings).
- Keychain payloads are passed to `security` via argv: the security CLI has
  no non-interactive stdin password input. This is an accepted, documented
  trade-off — on macOS, another user cannot read a process's argv
  (`ps -E`/`ps -ww` show arguments only for the same user or root), and any
  same-user process could read the keychain through `security` anyway, so
  argv exposure grants no privilege beyond what the keychain itself grants.
  stdout of `security find-generic-password -w` is treated as secret and
  redacted from any diagnostics.
- `kae open` runs the platform opener (`open` on macOS, `xdg-open` on Linux)
  through `runner.Launch`: argv `[opener, <path>]`, no shell, the path a resolved
  place and never a credential. stdin and stdout are the null device and stderr is
  kae's own, none of them a pipe, so kae waits for the opener process only and not
  for a file manager it leaves running.
- User-controlled account/profile names are validated against
  `[a-zA-Z0-9._-]{1,64}` before use in paths, lock names, or secret keys.
- The `companion_drift` doctor check shells out to `git config --get
  user.<knob>` through `internal/runner` (argv array, no shell). It reads only
  non-secret git identity fields, never a credential, and makes no network
  call. The live value it reads back is sanitized (control characters dropped,
  length-capped) before it reaches doctor output, so a hostile repo-local
  `.git/config` cannot inject terminal escapes.
- `kae companion show` runs `mise env --json-extended` (again for each config
  mise does not trust, at most 8 runs) and `git config --show-origin -z
  --get-regexp` (and, for a repository config, `git rev-parse --show-toplevel`)
  in each bound directory through `internal/runner` (argv arrays, no shell), with
  `MISE_OFFLINE=1`. A directory's mise runs share a 10-second deadline and its git
  runs another, so one directory takes at most about 20 seconds, and the command
  stops at 45 seconds. The runs are in a process group of their own that a
  deadline or an interrupt kills whole. kae's own token helper runs with
  `KAE_COMPANION_TOKEN_WITHHOLD=1` under it, prints nothing on stdout and opens no
  secret backend. Other mise configs' templates run as they would on a shell's
  `cd`; kae keeps only variable names, their files and the non-secret identity
  values ([ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md) § Effective identity
  (`kae companion show`)), and from gh's `hosts.yml` only the active `user`.
  Identity values it prints are sanitized like `companion_drift`'s, and a test pins
  that a token that reaches the decoder appears in no output.
- The `identity_drift` doctor check compares the stored identity payload against
  the live one. It is **offline** — a comparison of state already on the
  machine, no probe and no network call — so nothing about the login is
  transmitted. Neither value reaches the output: an identity is PII (an email
  address), so a finding names only the tool, the account, and the artifact or the
  bound directory it is about. The check has two frames and both obey that rule:
  the active account's live state, and a bound directory's own store. For codex it
  compares the owner the two credentials name, and `kae status` shows that finding too.
- The `resident_drift` doctor check is a **local probe** of codex's managed daemon
  under the rules of § Resident processes: under `--yes` only, it connects to the
  daemon's Unix socket, and by default it
  runs `codex app-server daemon version`, which the local acceptance observed
  to start no daemon when none runs and to answer with IP traffic denied
  ([CLI.md](CLI.md) § `kae doctor --json`). kae makes no network call for it;
  the daemon itself may connect to answer when its routing cache has no answer,
  sending the request it also sends on its own when it starts (§ Resident
  processes). Neither
  account it compares reaches the output.
- The `upstream_version` doctor check runs `<binary> --version` through
  `internal/runner` (argv array, no shell) and reads only the version string.
  **Offline**, no credential in the environment, nothing to redact.
- The `credential_stale` / `credential_expiring` / `credential_superseded` doctor
  checks parse a credential payload to read its expiry. **Offline**, no network.
  Their messages carry only timestamps, a tool name, an account name or a directory
  path, and a suggested command — never a token, and a redaction test pins each of
  the three message builders, the active account's live-login half and the
  switch-time warning against exactly that.
  `credential_superseded` reads more payloads than the other two — the account
  snapshot **and** every bound store of that account, since it compares copies rather
  than reading one deadline — so it is the widest of the three, and its canary is a
  sibling test rather than a case in the other's table (it needs a bound directory
  and two copies before it has anything to say). It also reads outside the credential
  payloads, and further outside than the finding's own subject: to attribute the
  account's own credential store it enumerates kae's bound-directory index and reads every pinned
  directory's breadcrumb and fragment, whatever account they belong to, then the
  **identity cache** of the ones that read that store, plus every globally isolated home
  of that account on disk — files carrying an account label, not a token. Nothing from
  them is printed.
- The `credential_account_conflict` doctor check, and the recapture and capture
  refusals that share its verdict, decode the JWT claims of the live codex login and
  of each codex snapshot to compare workspace ids with `tokens.account_id`.
  **Offline**, no network, no signature check: kae only reads claims of payloads it
  already holds. The adapter returns a verdict with no id in it, and the messages name
  only the tool, the account or snapshot, and a suggested command — never an id, an
  email or a token.

  Two payload sources, and one of them reads live. The account-snapshot half reads
  kae's own secret store; the **bound-directory** half reads the per-directory
  credential store itself, which on darwin is one `security find-generic-password
  -w` per bound directory per tool — the same call `Detect` already makes for the
  global item, through `internal/runner`. It resolves the item only via the
  adapter (`dirCredentialSpec`, asked with an environment pointed at that store),
  and only where the adapter declares the item moves with its isolation variable,
  so a tool whose item is global (codex under the keyring store) is never read —
  that gate is what keeps a bound-directory finding from being about the global
  login. Read-only throughout: the sweep never writes or deletes an item.
- The `credential_owner_mismatch` doctor check reads each claude snapshot's saved
  credential and recorded identity from kae's secret store and compares their account
  and organization ids. **Offline** and read-only; the message names only the snapshot
  and a suggested command — never an id, an email or a token.
- The `companion_token_drift` doctor check resolves a token companion's live
  login (e.g. `gh api user`) and compares it to the recorded `expected_login`.
  It is the one doctor check that makes a **network call**, so it is **opt-in**
  (the doctor prompt or `--yes`; never under `--json`/non-interactive). The login
  it records and reads back is a public handle, not a credential — sanitized
  before output and safe in logs/JSON. The token reaches the probe only through
  the env var the pin already injects (at `kae companion add` time, through
  `internal/runner`'s env seam); it is never written to argv or stdout. The same
  recorded login (`expected_login`) is non-secret config.toml inline.
- `kae`, `kae ls` and `kae accounts` may read subscription windows, and `kae use`
  reads a shared home's local record (and, for codex, the veto's account ids)
  to remember it under the outgoing account; it sends nothing. The local
  read (`usage-exact.json` when a statusline script or explicit `kae statusline claude` command writes it, Codex session rollouts) is offline and
  does not open the live credential. The codex veto ([CLI.md](CLI.md)
  § Subscription windows in listings) reads the captured codex snapshots'
  account ids from kae's own secret store, only when a shared home's rollout
  names a creator; no account id is written to the usage cache, argv, stdout,
  or stderr, and a redaction test pins that. The network read runs only when the cache cannot answer
  (CLI.md § Subscription windows in listings, **One acquisition cycle**), at most
  once per ten minutes for an account whose request failed. An eligible HTTPS
  read sends the access token in the `Authorization` header to
  `api.anthropic.com` or `chatgpt.com`
  only, does not follow redirects, and times out after two seconds. The token
  is not written to the usage cache, argv, stdout, or stderr. A redaction test
  pins that. Claude's request uses the `User-Agent` of the verified Claude Code
  release because that endpoint throttles other agents before it returns the
  windows. See [Quota collection](#quota-collection) for the verified Codex
  App Server and file routes.
- `codex app-server daemon restart` and `codex app-server daemon version` (the
  managed daemon's own lifecycle commands), `osascript` and `open -b` (the ChatGPT
  app on macOS) run through
  `internal/runner` with argv arrays and no shell, under the limits of
  § Resident processes: the restart through `runner.LaunchWithEnv`, whose stdin
  and stderr are the null device and whose stdout is an unlinked temporary file
  rather than pipes, because the daemon the restart leaves running would inherit a
  pipe and hold kae past the restart's 30 s limit, and in a session of its own, so
  the interrupt and hangup of kae's terminal do not reach it; kae never kills it
  (§ Resident processes), reads at most 1 MiB of its output once it has exited, and
  takes only `status` and `socketPath` from it; a temporary file kae cannot make
  stops the restart from starting, which reads `restart_failed`;
  `daemon version` through `runner.QueryWithEnv`, whose stdout is an
  unlinked temporary file rather than a pipe and whose stdin and stderr are the null
  device, for the same reason — a daemon it started would otherwise hold doctor —
  and of whose output kae reads at most 1 MiB; `osascript` through `runner.Run`, and
  `open -b` through `runner.Launch`.

## Quota collection

`kae quota codex` is an explicit read, separate from the watch. For a selected
private `--shared-config` credential store, kae verifies the running managed
App Server using the account's lease, a bounded reference to an owned socket
and the engine identity from a live terminal's connection record. The record ties the terminal's
successful launch exchange to the socket, peer PID and process birth. Quota
verifies the connected peer before it sends initialization. The setup lock
protects route selection. A shared client lease prevents idle shutdown during
the exchange and lets another terminal proceed with launch setup. A missing,
stale, or unverified server makes the private-store read unavailable. Records
from an earlier engine or without an engine identity leave the read
unavailable. A declared upstream daemon control path indicates a possible
writer and causes refusal. For a standalone read, kae resolves an existing
directory, checks that it is distinct from a managed account store and passes
that directory to the guarded Codex subprocess, which
[finishes a renewal](#concurrency) even when kae stops waiting. A dangling or
ambiguous path makes the read unavailable. The per-tool lock excludes
concurrent kagikae account operations. Standalone Codex, desktop clients without a declared control
path and external logins can access a store outside that lock.

The exchange sends initialization, an account read with `refreshToken: false`,
a quota read after a unique capture match, and a second account read with
`refreshToken: false`. The reported user and workspace must agree before and
after the quota read, and the response must name that workspace. Both account
reads must report the exact official backend origin. For a private store,
the account must also match its live file and registered label. Codex can
refresh its own login internally. The managed connection opens and closes
its own client without issuing thread requests. Initialization can update
the server's user-agent suffix. A standalone child can perform startup
discovery using its effective configuration before the first origin check.
The command records no credentials, provider identifiers or response bodies,
and adds no forecast sample.

Opted-in scheduled native watch reports can query already-initialized kae-managed
shared-config Codex App Servers. This path reuses the private-store route
checks and leases above. It identifies an account from the managed file and
unique registered capture. The capture must be the generation used by the
current quota report. It rechecks the file after the exchange and connects
only to the verified engine. It performs initialization and one `account/read`
with `refreshToken: false`. Account observations divide the remaining time
in a shared two-second budget across candidates with a local server reference.
Time unused by an earlier observation stays available to later candidates.
It sends no usage, session or login requests. It does not create a server or
connect to the real-home upstream daemon. Codex retains control of its own
discovery and automatic renewal. The only exported evidence is the
account-scoped state described in [CLI.md](CLI.md) § kae quota Semantics.
A failed observation supplies no state. The login-only probe runs on scheduled
reports. Local-only mode runs neither probe.

The regular native and opt-in CLI watches and ordinary account listings can
also read quota from the verified App Server. A combined login and quota check
reuses one connection and a shared time budget. It reads the principal on both
sides of the quota request and
requires the exact registered capture generation. The quota RPC is limited to
terminal-local connections, where the terminal policy rejects account switching,
and checks existing Codex automatic login maintenance consent immediately before
sending. Codex may renew its own login within a quota request. The watch tries
this verified connection to an existing server first within the account's
request cooldown.
Eligible saved-login and file routes can run in the same pass if the App Server
quota request cannot begin. A debounced gap refresh can attempt the first
resident check even when a recent reading from another source exists.
The resident check interval starts once the verified terminal-local route
reaches the status exchange. A gap refresh can use a terminal that finished
initializing after the previous check.
Both callers save normalized windows, the original client receipt time and the
same response's stop kind and credit availability, without the credit balance, in
a private display cache under the registered label and capture timestamp.
Listings and regular watches with local usage replay this quota for the same capture and
retain still-open windows as stale after ten minutes, up to the seven-day
receipt limit. The watch replays windows for display, and candidate advice
can also use the [recorded permission](DATA-MODEL.md#state) of the same
capture. Login results stay in memory. A replayed receipt contributes no
forecast history. The regular watch records each response it accepts from this
route once in quota history, marked as App Server evidence
([DATA-MODEL.md](DATA-MODEL.md#quota-history)), without another request.
The ordinary listing uses the same file checks described below when the
App Server route could not send a quota request and the saved access token
has expired. Before a listing or watch sends the saved GET, it verifies the
current capture generation and canonical secret reference under the Codex tool
lock. It reads the credential and sends the GET under that lock. Listings and
watch use the corresponding Claude tool lock to recheck the capture, read the
canonical saved credential and send its request before recording eligible
Claude receipt times. A Claude request from a legacy noncanonical capture carries
no verified receipt timestamps. Listings and watch coordinate Claude and Codex
acquisition under separate nonblocking
private locks in the state directory. Watch publishes its baseline before taking
the locks and then reads current admission evidence. A busy provider keeps its
display values and defers its cache changes. A provider outside the watch scope
also keeps its cache entries. Cached-only listings and local-only watches skip
these locks.

`kae quota claude` is an explicit one-shot request through installed Claude
Code. The child starts in an empty temporary working directory with its native
login environment and omits token and provider override environment variables.
It checks the verified client version and first-party subscription login.
The SDK route sends fixed `initialize` and `get_usage` requests over standard
input and skips the local behavior scan. The older releases run the fixed
`/usage` command. Both disable tools, user/project settings sources and
session persistence. Claude Code
manages its own login and may renew it during this operation. Kagikae reads only
the bounded command stream, extracts the supported quota windows and leaves
them detached from the registered account list. The version check runs as an
ordinary child. Every later client can renew, so a detached guard lets it run
for up to one minute after kae stops waiting; a client still running keeps the
working directory, which a later read removes 30 minutes after its last change. It saves no provider output,
cache entry or forecast sample and makes no direct authenticated Claude request
on this path.

The managed-store read uses the same SDK requests in a child process
group. The child's HOME is a new private directory whose only entry is
`Library/Keychains/login.keychain-db`, a symbolic link to the effective login
user's exact login Keychain. The system `security` tool then resolves that
Keychain as the login and default store. No other file in the user's home is
reachable through HOME. Before creating the link and after the client exits,
the worker checks that the user's HOME is the effective login user's home and
verifies the exact path and the presence of the selected item with
the [unattended login route checks](CREDENTIAL-RULES.md#exact-keychain-address-for-an-unattended-read)
and without reading the password. A failed check before the start prevents the
client from starting; a failed check afterwards discards the result. The child
starts with a private work directory and an empty `CLAUDE_CONFIG_DIR`. `CLAUDE_SECURESTORAGE_CONFIG_DIR` names the
registration's selected managed store. Kae never reads that store's password.
Claude Code reads and may renew its own Keychain item. The quota read
never starts re-login or changes the active account. Kae reads only the new
account profile's identity and the
item's metadata revision. A plaintext credential in the default Claude home
stays outside the child's HOME and does not block this read. If a plaintext
file appears at a credential path in the private working or configuration
directories, including the private HOME, the SDK result is discarded. When
the client group stops, the worker checks those paths by metadata even when
the SDK call fails. It reports the presence of an entry without reading it
and removes its private work directory through the normal cleanup. This is
not evidence of why the provider or Keychain failed. The result is also
discarded if the link no longer names the verified path, the item's revision
changes, or the identity differs. The
client runs under a detached kae worker in its own session. The worker
inherits the shared managed-login lease and an exclusive per-account read
lease. Before starting the client, the worker checks the named lock files and
asserts shared and exclusive ownership on the respective inherited descriptors.
The client does not inherit them. The request names no work directory
or environment: the worker builds the client's environment and owns the
client's pipes. It removes only the private work directory it created, after the
client exits. The caller's deadline, cancellation or exit ends only the
caller's wait and the worker ignores hangup and interrupt signals, so a running
managed client does not block the read, a re-login or restore does, and a second
read of the same store does not start while the worker runs. Claude Code renews
through a lock in the store, which the stock 2.1.339 client takes before its
quota reply. While the client holds that lock, or a lock appeared during the
read whose owner record cannot be attributed, the worker keeps the client's
input open and never signals it; closing the input during a renewal can lose
the rotated grant. A lock held by another live client does not block closing.
One loop supervises the client from its start: without a reply, the worker
stops it a minute after the last renewal lock it attributed to this read, so a
client that stalls after its renewal ends is still stopped. After the input
closes or the client exits, the worker stops the client's process group if
the exchange or the client has not ended ten seconds after the later of the
close and the last observed renewal. This covers a client that ignores EOF,
a client that closes its output but keeps running, and a descendant that
keeps the output open. A
client that exited but has not been reaped counts as exited. Its renewal can
still be in flight in another member of its process group: until the worker's
runner reaps the exited client, its process ID stays allocated, so its group ID
still names the client's group. A lock held by a live member of that group,
including one reparented when the client exited, counts as the client's
renewal. A newly appeared lock with an inconclusive owner record also delays
cleanup while a live group member could be renewing. The exchange ends only
after the leader exits and those renewals end, or after the worker stops an
unresponsive group. If the runner
cannot confirm that the group stopped, the worker keeps its work directory
and holds the leases while the group still has members, for at most ten
minutes; the runner identifies such a member only by its group. A client that hangs while holding its lock keeps the worker and its
leases until it exits. A short quiet period without a lock is not treated as
proof that no renewal will start. A lock or owner record left after group
supervision, a changed revision, or an expired caller deadline discards the reading.
If the runner confirms a known client process group has no live members, the
worker can close the input even if the lock or its owner record remains.
An inconclusive group check keeps the existing wait while the lock is held.

`kae statusline claude` is an explicit local bridge for Claude Code's documented
statusline stdin. It accepts at most 1 MiB, extracts only the 5-hour and 7-day
`rate_limits` windows, and atomically writes the account's `usage-exact.json`
record with mode `0600` when the launch scope and identity agree. For a
real-home shared session it also keeps the session ID and window reset times
that [CLI.md](CLI.md) § Claude statusline input lists, in a private file with
no percentage. It ignores transcript paths, credentials, and all other input
fields. It makes
no provider request and reads only identity metadata from older snapshots
that lack an identity digest. Input with no valid windows keeps the previous
record. Input with one valid window stores just that window. Owned callbacks
serialize updates and retain at most two distinct percentages per current reset
deadline for the verified registration. An elapsed reset cannot replace a
still-open window of the same registration. If the callbacks alternate in that
window, the local percentage is withheld. Independently attributed quota can
supply that window. For display, a historical verified provider response for
the same capture can supply a still-open disputed window independently of
the account's other window. It can also supersede an older dated account-owned
callback for the same undisputed window. A verified provider response can fill
an omitted callback while the response is fresh or retained. These projections
require a matching future reset and keep the original response time.
Apart from the real-home shared session record above, no session identifier or
input payload is retained.
For a real-home shared session it also reads the real home's `~/.claude.json`
(at most 8 MiB, regular file, no link followed) to compare the account it
records with kae's current Claude account; the result is shown and not kept
([CLI.md](CLI.md) § Claude login of another account).
The command never edits Claude settings or hooks. The user opts in by configuring
their statusline and must compose an existing custom statusline themselves. The
payload carries no account identity. For direct launches, the bridge takes a
shared lock on the Claude store and checks the calling process's local ancestry
and start time against the latest Claude selection for that scope and its
temporary runs. Process metadata is discarded after the check. Before writing,
it reads the account's saved provider reset times from the usage cache and
leaves a callback unattributed when it names another reset for a still-open
provider window. When launch scope cannot establish an
account, the bridge displays the windows without updating an account file.
Existing statusline files in Claude config directories retain their legacy
read rules. The new files are local display data.

`kae statusline claude --diagnose` uses the same local attribution checks
without reading stdin, writing state or usage records, launching Claude, or
contacting a provider. For direct shared launches it opens and acquires the
shared side of the existing tool lock without creating it. Attribution requires
a supported Claude credential namespace. Reports expose a
registered account name only on a match, and omit paths, identity fields and
digests, credential bytes, and process identifiers. A match describes scope
and login record agreement. The identity cache can change independently of
the credential Claude uses.

`kae quota watch` is an explicit, foreground subscription-usage collector
([CLI.md](CLI.md) § kae quota Semantics). It reads captured credentials to build
the existing usage GET requests at ten-minute ticks, even when a local file
could answer an ordinary listing. By default it does not read session transcripts/local
usage files or connect to a running agent. Fresh shared remote cache and failed
request backoff delay acquisition, which runs at most once per account per ten
minutes. Claude may try its official SDK in that cycle after HTTP 401 or when
the saved login cannot supply a GET. The SDK uses the verified managed store,
where Claude Code may renew its own login. Cache replay adds no observation point.

The explicit `--include-local-usage` mode additionally uses the listing's existing
bounded local-usage readers and attribution/veto rules for display fallback.
It retains only normalized usage metadata, not conversation contents. It shares
the tick's captured inventory, secret-read context and loaded cache; provider
probing remains solely in the collector. Local fallback provides display data.
Cache replay can reuse matching history with its original response time and
adds no response evidence or history sample. Fallback cannot overwrite a successful remote
reading or suppress the scheduled GET through a local file timestamp.

`kae ls account --cached-only` uses that listing projection without provider
requests or cache persistence. Local/cache metadata may be read using the normal
attribution checks, but no credential is refreshed, no history is saved and no
running agent is contacted. It is suitable for foreground overview revalidation
without competing with the watch's provider probes or cache writer.

`kae quota list --tool` and `kae quota pick` project saved and local quota once.
They use the same attribution checks as above and the read-only saved credential
freshness check. They make no provider requests, refresh no credentials, and
leave accounts, cache and history unchanged. Reports omit credential values,
provider identifiers, source paths and raw records. Picking reports a
recommendation without switching accounts or launching an agent. The saved
credential check can invoke the configured Keychain or libsecret helper. For an
account whose `relogin_warning_store` is `managed_login`, they also check the
selected managed login's deadline observation from local metadata, as
`kae ls` does; the login itself is not read. That check starts kae's own
bounded child process, which reads only the login item's attributes. A Claude
pick also counts the open conversations a switch may stop (§ Claude conversation
owner and account-move approvals).

`kae quota list --account` reads the explicitly named account's registration
and selects its entries from the saved quota caches. It uses responses tied
to the registration's current capture generation. Shared files and
unverified quota readings cannot establish attribution for this report. The
route leaves authentication, provider connections, account selection, cache
and history untouched. The report contains quota readings and times for the
named account.

`kae quota watch --local-only` repeats the local/cache projection without the
provider request pipeline or the history lock. It leaves the cache and history
unchanged. The opt-in overview display projection reads saved quota history and
returns bounded per-window summaries matched to the current capture generation and the earlier ones in `quota_lineage`.
It contributes no sample or live forecast. The local projection may
read saved account keys for the existing Codex attribution check. The watch
keeps the last attributed file path, modification time and account per shared
home in process memory. Local and replayed data produce no forecast samples.
The opt-in local JSON refresh pipe accepts only newline triggers. It does not
parse commands or carry account or credential data. A requested refresh uses
the same read-only projection and retention as a scheduled tick.

In `--include-local-usage --json --refresh-stdin` mode, an input trigger may
recheck saved credentials through the existing backend to verify continuity of
the watch's previously sampled rows. That recheck uses request fields only in
memory. By default it leaves the provider cadence and persisted quota data unchanged.
Reports carry the original sample timestamps and the current projection time.
With gap refresh enabled, the collector can attempt a read for missing or
stale rows through the saved-login routes and the verified normal Overview file
routes below. Both use the existing rate limits. An input trigger carries
only a newline.

The request keeps the existing HTTPS host allowlist (`api.anthropic.com` and
`chatgpt.com`), two-second client timeout, 1 MiB response read cap and no redirects.
The ordinary watch requires a captured access token that is still unexpired
when it prepares that account's scheduled request. A request-free baseline may
precede that check. The watch does not refresh a token or change a credential.
Tokens stay in the Authorization header,
with Codex's existing account header used for that request. Network errors and
response bodies are not echoed into watch errors.

The [Codex isolated file trial](ROADMAP.md#approval--codex-isolated-file-quota-trial-2026-11-22)
is an explicit `--codex-live-file` opt-in. After the existing cadence and cache
checks permit a scheduled GET, a dated expired Codex capture may qualify the
currently selected managed global-isolated file store. Hold the standard state
lock in shared mode while checking the owned state, fragment and file-store
configuration and reading the exact file. Create an empty private runtime lock
file if it is missing. Skip the attempt if a writer holds the lock. Release
the lock before the network request. Require
the captured and candidate ID and access claims from the owned inputs to agree
on user and workspace. Compare those claims locally without verifying JWT
signatures. Check the candidate expiry after the read, then construct the
existing GET from that bearer and workspace header. Baseline and cache-only
projections leave that credential store unopened. For an
[approved stdin refresh](ROADMAP.md#approval--codex-refresh-verification-and-one-standalone-claude-parent-2026-11-23),
the selected account's retained live-file response must still have an eligible
numeric forecast. Resolve the same file under the existing shared state lock
without creating the lock. Compare the actual request scope in memory and
reuse the original response and snapshot times only after an exact match.
The refresh makes no provider request and writes no credential, state, cache
or history. The trial performs no
credential, selection or config write, login, token refresh or keychain
fallback. Keep credentials and identities out of persistence, logs and reports.

The normal macOS watch can opt into both existing file rules for the selected
Codex account. It applies the same selection, store configuration, expiry and
identity checks on scheduled ticks and on gap-enabled stdin refreshes.
Provider locking, cache freshness and per-account cooldown apply to both
triggers. When app startup inherits the same account's canonical `kae run`
home, shared-file eligibility follows the recorded global selection and reads
the verified default shared store. The launch home supplies no credential to
this route.

The provider-enabled macOS watch can also opt into an inactive Codex
registration's dedicated shared-config home. Require a dated expired capture,
an eligible scheduled or foreground quota request and a recorded global
selection that excludes the account. Under the shared state lock, recheck the
account registration, selection and global fragment. Verify the private store,
seed, recorded source home and file-backed configuration. Read the private
regular credential file and compare user and workspace against the capture
before using the existing GET. Baseline, local-only and cache-only projections
leave the dedicated store unopened. The source leaves credentials and
configuration unchanged and uses the selected file source's request and response
identity checks.

The explicit `--codex-shared-file ACCOUNT` trial selects only the named
Codex registration. Require the same recorded shared selection in the tick
and locked state, no global isolated Codex entry, and the default Codex
home with its owned file store. An inherited custom home or provider
override makes that source ineligible. Apply the same captured and live
identity checks, expiry rules and scheduled cadence. A selection mismatch
makes no provider request for any account. An explicit local usage
projection includes the full inventory and retains the existing creator
attribution checks. Its local readings stay in memory. A stdin refresh
shows that projection without opening the shared live credential file or
carrying forward a forecast from it.

The file trials check any supplied non-null response `account_id` or
`user_id` against the login verified for that GET. Conflicting, malformed or
ambiguous identity, and a response that reaches the byte cap, add no usage or
forecast evidence. The watch drops that account's live forecast series and
uses the existing failed-request cadence. An omitted or null identity field
leaves the request-side verification in force. Keep response identity fields
in memory for this comparison only.

Only actual endpoint/Authorization/account-header values are retained for
in-memory request-scope comparison; they are not written. Each successful quota
history sample also stores the captured account's `CapturedAt` timestamp as its
snapshot-generation marker. It is not an identity proof or credential
fingerprint. A newly successful provider response must match that generation,
window and reset deadline before recent history can seed a forecast. A fresh
secret read cache is scoped to each tick. The offline saved-credential classifier
reuses this cache independently of usage success and adds no provider GET or
token refresh. Dateable tools without a usage prober can require an additional
secret read. Read errors are not cached and may be retried; this is not an atomic
snapshot of external credential stores. Missing/changed request scope or a
disappeared account drops its live forecast buffer. The exception is a Claude
re-login whose credentials prove the same account and grant
([DATA-MODEL.md](DATA-MODEL.md) § Quota history): that proof stands in for the
request-scope match, the saved-login buffer continues under the new capture,
and history records only the observation time where the carried chain began.
Matching request fields are
not owner identity proof and cannot reveal an unobserved replacement with
identical fields. A successful response is client-response provenance, not a
guarantee of a new provider internal measurement. Unknown continuity supplies no
numeric forecast.
The [Claude weekly deadline range](CLI.md#conditional-forecasts) applies only to
successful responses in the same running watch and request scope. History
keeps each original deadline and needs exact matching for seeding.

Watch output excludes credential values, private account ids, usage-source paths,
identities and raw snapshot data. Stream-only selection metadata uses the existing
status global isolated `{tool, account, home}` shape; that published home path is
not a usage provenance path. Disk history contains only the statistics/context
in [DATA-MODEL.md](DATA-MODEL.md) § Quota history, under its private permissions.
No request ledger, persistent request-scope anchor or identity key is added.
The watch atomically revokes prior samples' restart eligibility on provider
`401`, a scheduled saved-credential check with no usable request scope, or a
same-capture scope change on a scheduled tick. This removes the generation
marker for the affected capture. A skipped check supplies no scope evidence.
A received `401` adds no sample and revokes even during graceful
cancellation. A failed rewrite leaves the previous file and stops the watch
with a storage error.
History reads/writes enforce the bounded file size and sample validation in that
contract; malformed fields and oversize contents are not echoed into output.

One writer owns the dedicated quota-history lock. The watch checks for
cancellation before saving a successful response and releases the lock on exit.
A supervising UI must stop the writer and await exit before clear,
and must not restart it during deletion. Actual deletion refuses while the writer
holds the lock, so a slow old response cannot recreate history after an admitted clear.
Force-killing a writer cannot guarantee which last complete tick reached disk or
stdout and can leave a private temporary file; atomic rename preserves a complete
history file. Await process death before clearing or starting a replacement.
Stopping collection does not itself delete history or run retention without a
process; use explicit clear for deletion.

`clear --dry-run` only previews deletion: it does not read history contents,
request usage, acquire the writer lock or change storage, even with `--yes`.

## File Permissions

- `~/.claude/.credentials.json` and `~/.codex/auth.json` are written `0600`; kagikae metadata/state dirs `0700`. `$COPILOT_HOME/config.json` (default `~/.copilot/config.json`) is
  owned by copilot (kae only patches its `/lastLoggedInUser` pointer); `doctor`
  warns if it is not `0600`. opencode's `auth.json` and agy's credential files
  are no longer written by kae while their switching is stopped
  ([ADAPTERS.md](ADAPTERS.md) § OpenCode, § Antigravity CLI).
- `doctor` warns when live credential files are group/world readable.
- On macOS a `.credentials.json` beside Claude's Keychain store is Claude Code's
  own fallback; `doctor` reports it as `plaintext_fallback`
  (docs/ADAPTERS.md § "Credential storage resolution"). A kae launch of Claude
  moves it into a preservation record after reading the copy back, and kae writes
  it only when `kae preservation restore` puts back a record you name
  (docs/CLI.md § "kae run Semantics", § "kae preservation Semantics").
- Isolated homes (`isolation/global/<tool>/<account>/`) are created `0700`
  and treated as credential-bearing. Credential files within them (e.g.
  `.credentials.json`, `auth.json`) are written `0600`. The real
  `~/.claude`/`~/.codex` and the tool's *unsuffixed, globally shared* keychain item
  are never touched by isolation. That global item is a different thing from the
  account's own item below, and the two are easy to read as one.
- App homes of `kae app` (`apps/codex/<id>/`) are created `0700` and treated as
  credential-bearing; `auth.json`, `config.toml` and `app.json` in them are written `0600`,
  and `doctor` reports one that others can reach (`chatgpt_app`).
- The home of a further Codex of an account (`apps/codex-run/<account>/`) is created `0700`
  and treated as credential-bearing. `auth.json` in it is written `0600` and has no refresh
  token; the access token is live until it expires. Its settings are links to what a direct
  launch of the account reads, checked as for that launch, so a copy never runs with a looser
  sandbox or approval setting. kae refuses to launch on a home that others can reach
  ([CLI.md](CLI.md) § A second Codex on one account).
- Where the tool namespaces its keychain item at all (claude on macOS), a bound
  directory's credential is written to an **item rather than to a file**, and any
  superseded plaintext copy is removed. Both halves are conditional on the write actually
  happening: a bind that **keeps** an unattributable newer copy writes no item, so it runs
  no sweep either, and a plaintext copy a pre-split binding left in that config dir is
  retained until something can attribute the store (docs/ADAPTERS.md). Otherwise, on macOS
  an isolation directory normally holds no credential on disk at all — the reason is correctness (a plaintext file
  there is a credential the tool stops reading), and one less plaintext secret is the
  side benefit. **Which** item is not this document's to state: what namespaces it is
  a rule the adapter owns, and for claude the answer is the account's
  credential store rather than the directory's. docs/ADAPTERS.md § "Credential
  storage resolution" states it once; § "Per-account credential store" says what
  follows for a bound directory.

## Environment Conflicts

`doctor` warns when environment variables override the subscription login the
user thinks they are switching: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`,
`CLAUDE_CODE_OAUTH_TOKEN`, `GEMINI_API_KEY`, `GOOGLE_APPLICATION_CREDENTIALS`,
`COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN`, and — for Claude Code's
host-managed provider, whose token variable the host may rename —
`ANTHROPIC_UNIX_SOCKET`, `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`,
`CLAUDE_CODE_HOST_CREDS_FILE`, `CLAUDE_CODE_HOST_AUTH_ENV_VAR`
(docs/ADAPTERS.md "Environment conflicts").

## Concurrency

`kae use` (shared mode, `-s`) and `kae run -s` mutate shared live state.
Per-tool locks serialize kae against itself, but cannot stop the upstream CLI
from refreshing tokens concurrently. Therefore:

- locks are held across the whole switch transaction (`use -s`), and across
  the entire child run for `kae run -s`;
- simultaneous different accounts for one tool are unsupported in shared
  mode (documented; isolated mode via `use -i` / `run -i` is the supported
  path for parallel sessions);
- a claude `kae run -s` changes no shared login: its child reads the account's
  managed login through `--settings` and, unless the user's own `CLAUDE_CONFIG_DIR`
  is set, keeps its account record in that login's directory rather than
  `~/.claude.json` ([CLI.md](CLI.md) § kae run Semantics);
- for other tools, `kae run -s` recaptures refreshed credentials into the account snapshot
  before restoring the previous state, so a token refresh during the child run is
  not lost — except where kae cannot show the live state is that account's, which
  is a refusal rather than a gap: a child that logged in as somebody else, one that
  changed the identity cache to something kae cannot read as a record, and one whose
  refresh failed all leave the snapshot alone with a warning. Because the restore then
  overwrites the live store, a refusal on the first two takes a **second backup** of the
  post-child state (reason `run-unattributable`) and names it, so nothing kae declines to
  adopt is destroyed ([CLI.md](CLI.md) § kae run Semantics). `kae add --restore` does the same
  for a new Claude login it could not save. The restore
  itself is skipped for a tool where putting the
  pre-child copy back would overwrite a credential the child superseded — for claude
  that is a logout rather than a regression, because its refresh token rotates
  single-use, and for codex it could be one ([CLI.md](CLI.md) § kae run Semantics).
- `kae use -s` / bare `use` recapture the currently-active account before
  switching away when its live credential diverges from the snapshot, so a
  token rotated in-tool is not silently lost on the next switch back. This is
  best-effort and divergence-gated — a logged-out account is left untouched
  with a warning. It cannot track a refresh-token rotation that happens entirely
  outside kae; that case surfaces as the `credential_stale` warning, not a
  silent repair. For claude and codex it declines a login whose credential names
  another owner ([ADAPTERS.md](ADAPTERS.md) § Claude Code, § Recapture attribution),
  and for codex a login that a codex refresh in flight across a switch left with one
  account's tokens under another's account id ([ADAPTERS.md](ADAPTERS.md) § Resident
  processes).

`kae run -i` operates in the global isolated home (`isolation/global/<tool>/<account>/`).
Shared `kae use -s` can still switch the real home in another terminal.
The launcher holds a path-lifecycle reader while it supervises the child so
account rename cannot retire the home. For Claude it also holds the account
credential lease shared with `--shared-config`. This excludes writers that
take its exclusive side, including a `kae pin` that writes the store, bound relogin and preservation
restore for that account's shared credential store. Where process-exit
watching is available, a detached guard retains these locks for Claude
`run -i` and `--shared-config` even if the launcher is killed. With launcher-only
supervision on other hosts, an orphaned child can outlive the locks.

Claude shared-config relogin checks launch prerequisites and outgoing settings
before browser approval. It stages a new provider-owned namespace and checks
again under the exclusive relogin lease before publishing the verified
selection. It never writes an outgoing namespace whose login works, which open
conversations can still use; a signed-out item can take the approved login instead of a new selection.
The write goes through the existing `security` writer (§ Subprocesses) and is limited to six
seconds. Cancellation is checked immediately before renaming the selector.

Claude shared-config enrollment, renewal and launches share the native
account lease across runtime roots. Global, bound and `run -i` launches
keep their existing credential routes. During renewal the detached guard
retains its copies of the leases until it confirms that the writer and its
process group have stopped. The transaction also holds its copies through
readback. On macOS the guard observes the original process group, so the
provider's process lifetime must stay within that boundary.
Older kae binaries only participate in runtime locking. Stop sessions
launched with older binaries before using the same managed store from a
different runtime root. Direct Claude processes and server-managed routing
changes are outside that coordination.

Managed Claude renewal relies on Claude Code's own renewal lock and holds only
shared kae leases. Before starting the client, kae needs confirmation that no
writer that renews without that lock, such as an older kae build with the
direct refresh-grant exchange, can run on the data root.

The internal Claude scheduler requires a verified maintenance boundary
before advancing the private account cursor. It publishes the turn under
a data-root lock and carries that root's verified identity and the selected
account into renewal. Under the native account lease, the worker checks
ownership and the selected generation before accessing credentials and
revalidates the selection through dispatch and readback. It checks consent
and that the configured alias still reaches the same root before opening
renewal locks and again before starting Claude Code. Manual
previews and the foreground watch leave the cursor untouched.

Original-store preservation for a bound directory uses the pin and preservation
inventory locks. The inventory lock stays held during explicit restore and is released
before interactive login. Named Claude relogin requires the expected account
and scope under the applicable pin or tool lock before starting the provider.
A sibling directory or upstream process can still
change a bound credential store; stop sessions using that credential before
relogin or restore. For a Codex `shared-config` store, the credential lease
excludes managed client launches and the detached app-server. During cleanup,
the guard removes its own unchanged private reference after reaping the App
Server and before releasing the lease. On macOS, manual managed relogin and
prepared approval apply can remove a private terminal-local reference when its
runtime directory is gone and the OS finds no process using its socket path
or shared home as a working directory. The command rechecks the store,
reference and runtime directory. Managed launch preparation opens and
verifies the private store under the data-root credential lease. It writes
through the held directory and refuses dispatch if the selected path no
longer reaches that directory. When the runtime directory is missing, a new
launch retires the unchanged reference only if the local process check
confirms that the recorded server is absent. When the directory is still there, the server
counts as gone if no process has its recorded process ID and its socket is missing or refuses a
connection; kae closes a connection it gets without sending anything, and any other failure keeps the
reference. On macOS it also does if the process
with that ID started after the ID was recorded and the local process check finds none that uses
the socket or the home. A refused signal is no evidence, and a process whose start kae cannot read keeps the
reference. Scheduled renewal does the same
before it uses an idle store. Inconclusive evidence blocks launch and renewal. The data-root lease serializes managed launches, idle credential
writers, and reference recovery across runtime directories.
Device-code login and restore leave that reference in place. A direct launch outside kae
can bypass these protections.

Relogin inferred from a Codex shared-config launch verifies the same canonical
directory and filesystem identity under the exclusive credential lease or the
running server's client lease before refreshing or applying a login. The
launch writes its resolved settings source to a private, user-owned record
after checking the shared links. Relogin validates the record, source ownership, path
separation, and the exact destination of a linked `config.toml`. A config link
alone cannot establish a custom source.

Preservation records recover bytes. A copied rotating token may no longer be usable.

Explicit `--setup-browser` opens the provider's public website in a dedicated
private Chrome data directory. Kae manages only the routing marker and checks
its ownership, permissions, account identity binding, and directory metadata
before reuse. Chrome handles the browser login and keeps its data within the
dedicated root. Kae neither imports nor reads browser credentials. Named login
and verification still use the documented provider-specific credential checks.
The Native review binds the account, Chrome directory, and managed login
destination. For a first Claude enrollment, it also binds the empty selector
directory or confirms its absence. Creating an absent selector directory
publishes a pinned directory under the account lease with an exclusive
rename. The official login starts only while the reviewed destination
matches. Activation and cleanup also check the identity of the generation
that the official client verified. Scheduled Claude cleanup retains a
candidate if the observed Keychain item or its revision has changed.

Manual dedicated foreground activation requires a unique live Chrome
process owned by the current user, with the expected bundle and executable
and an exact data-directory argument. The lookup parses only the bounded
argument vector and discards the raw process data without logging it.
It rechecks process identity before requesting activation by PID.

The background relogin probe runs dedicated Chrome without a startup window
and creates background tabs using a private DevTools pipe. Its HTTP blocker
is scoped to that Chrome process. Kae forwards an approved callback
from the verified top-level tab to the original loopback address after checking
the request and the current authorization. On macOS, kae verifies that the
receiving side of each established TCP connection belongs to the login client's
owned process group before sending request data. For Codex, the same check
covers the success page at the original loopback address. Chrome receives an
empty response, and the official client owns the exchange and stores the login.

`claude auth login` keeps waiting for the approval after kae and its input are gone
(measured with 2.1.355 on macOS), so a small watcher in a session of its own stops the
client's process group when kae ends without stopping it, as after `SIGKILL` or a
closed terminal (`WithGroupEndingWithCaller` in `internal/runner`). kae then runs no
cleanup: the private temporary directory of the login stays. For a managed login the
candidate configuration directory stays too, and with it the candidate Keychain item if
the client had already written it.

A prepared Codex browser login stores one credential and the target and capture
fingerprints in kae's configured secret backend per managed account. With the
file backend, each approval operation uses a handle to the verified parent
directory through the read, atomic replacement, or deletion. Idle application
checks the fingerprints under the exclusive managed credential lease.
Running application verifies them under a client lease against the authenticated server. An unused
preparation can be replaced or explicitly discarded. The time limit controls
eligibility for application. It does not schedule deletion.
The retryable reason for named re-login and apply-only requires evidence that
the operation stopped before both consuming the approval and updating the
managed login. Preservation can complete before that point. Both routes report
an available preservation ID on a write failure. A missing or unusable result
from either route leaves the managed write unconfirmed. Check the managed
login before repeating an unconfirmed operation.

Ordinary Codex preparation uses a separate secret for the selected global
file-backed login. The target includes the default store, registration and
both existing credential fingerprints. The browser exchange takes place in
a temporary store and the new grant must be independent of both the saved
capture and live file when present. Preparation and discard operate on the
separate pending approval. An unconfirmed preparation write may have replaced
the previous ordinary approval. Use scoped discard to clear it before a new
browser approval. Ordinary `apply` reports the verified approval as pending
until ordinary-store coordination and readback are supported.

A named Codex relogin and the explicit [maintenance watch](CLI.md#login-maintenance-watch)
can ask a verified kae-managed App Server to refresh its current login over the
terminal-local route. The server must have the same user, workspace, and
login grant as its private file. This route rejects grants that could be copies
of the saved capture or the global file login. It holds a client lease and
verifies the socket's peer generation. It sends no tokens to the App Server.
For an idle managed store, the same refresh exchange uses a private stdio
session with the official executable. The lease excludes managed launches
and is held until the authentication writer stops, including if the launcher
exits. A failed persistence check leaves the outcome unconfirmed.

Kae does not stop a Codex App Server that may be renewing a login. The
provider can have replaced the login before Codex saves it, so ending the
process between the two loses the login: with Codex CLI 0.177.3 and a loopback
provider (2026-12-16), `SIGKILL`, or `SIGTERM` just after start, lost it every time.
The idle renewal and the standalone quota read run under a detached guard that
holds the leases. When kae stops waiting or exits with a request unanswered,
the guard keeps the server's input open for 50 more seconds, past the 45
seconds Codex gives the provider, and then closes it so that the server exits on
its own. The private work directory stays while the server runs. A server that
has not exited five minutes after its start is stopped, so that it cannot hold
the account forever. The guard of a shared App Server sends `SIGTERM` once the last
client has left and allows it a minute before `SIGKILL`.

The Desktop Luna trials (`codex exec` in `desktop/internal/topic`) follow the
same rule without that guard: the guard is a mode of the kae binary and holds
kae's leases, and the Desktop module has neither. Desktop cannot tell whether
the process is renewing, so it assumes it may be. When the 85-second deadline
passes or the user cancels, the request reports the outcome at once and Desktop
sends the process no signal. Generation goes on in the background and can use
quota. The process reads its prompt from an unlinked file and writes to
unlinked files rather than pipes, so it does not depend on the app staying
open, and it runs in its own process group. It is killed with its group only
five minutes after Codex started, the limit the kae guard uses, which is far
past the 45 seconds Codex gives the provider. A root-module test keeps the
limit equal to the CLI's and longer than twice the answer time it allows. A renewal that begins
close to that limit, or a retry after a failed answer, can still be cut. The
private work directory stays while the process runs, and the next trial
removes work directories that earlier runs left for over 15 minutes, except
ones this app process still uses. A directory left by a process that outlived
an app that quit stays until a later trial sweeps it.
One process runs at a time inside the running app, because a second client
would renew with the refresh token the first may have just replaced; a later
request waits for the earlier process to exit, within its own deadline, and can
time out while it waits. The limit is per app process: after the app quits and
starts again, a new trial can run beside a process the earlier app left, and
nothing enforces the five minutes for it.

The guarded Luna trial is different: its sandbox denies writes to the login
file, so waiting does not let a renewal be saved, and a renewal that begins
there loses the login. It exists only in a build that links the verified
guard digest, never in the regular app. Use it only with a login that is not
about to expire.

These limits do not cover every loss. A shared server still running a turn
after that minute is killed, whether or not the turn is renewing the login.
A shared server that never publishes its listener gets `SIGTERM` after five
minutes, possibly before it handles the signal. Codex 0.177.3 waits 30 seconds
for the requests of a closed connection, so a provider answer that takes longer
can be lost when a shared server stops. A shared server whose process ID the
guard cannot record is killed right after it starts. A machine shutdown, a crash
or a signal from outside kae ends the server at once.

Default named relogin and explicit prepared approval can apply a browser login to a verified
managed terminal-local App Server running a stock Codex release that kae verified
([ADAPTERS.md](ADAPTERS.md#verified-upstream-versions)). Another version is refused before the
approval is consumed or a file is written. For explicit apply, kae rechecks the preparation
deadline and consumes the pending secret before replacing the file under the native commit locks.
The official approval completes in a separate temporary store. Kae rechecks the initial private
file, saved capture, and authenticated socket peer after approval. The old and new credentials
must share the verified user and workspace and use grants independent of the saved capture and
global file login. Kae verifies the server's active login owner, preserves the previous private
credential, and replaces the unchanged private file while retaining that owner. The file writer
takes the home `auth.lock` followed by the resolved file's `auth.json.lock` and rechecks both
locks before replacing the file. The reload takes place after releasing the write locks. A refresh
can exchange a token before it takes these commit locks.

These refresh and running-server browser flows check the recorded launch
source, when present, and the effective global home for shared grants. After
the credential comparisons and file rechecks, kae resolves the original
effective-home path again and verifies the observed directory identity or
continued absence before accepting independence.

The acknowledgement uses the stock `getAuthStatus` call on that same verified
local connection. Kae compares the returned access token against the approved
token in memory. It requests a forced reload only when the approved token
has not yet been observed and the read returned the old token or a managed
login with its token withheld. A native refresh racing these separate
requests can rotate the replacement before acknowledgement. The RPC token, request details, and provider diagnostics
are omitted from output and reports. Kae also rechecks the active login owner
and confirms the expected private file after the acknowledgement. It reports
an unconfirmed outcome without staging or retrying after an ambiguous
operation. An explicit pre-write compatibility refusal leaves the approval
eligible for the existing staged flow.

[Device-code approval](CLI.md#device-code-approval-for-a-managed-codex-login)
uses a separate temporary store and verifies the new grant before modifying
the managed store. The short-lived code is written to the caller's terminal
and omitted from the JSON or text result and secret storage.
The macOS [automatic maintenance job](CLI.md#automatic-login-maintenance)
requires a saved affirmative choice. It uses a per-user LaunchAgent and the
same Codex leases as the foreground watch. It checks the current choice
before each pass and each eligible renewal. Disabling the setting lets an
authorized refresh already in progress settle before the worker exits.
The job uses fixed arguments and does not take shell authorization tokens.
Its executable and LaunchAgent paths must be owned by the user or root.
For installed Codex under a standard macOS Homebrew prefix, directory writes
by the local admin group are also allowed.

The plist's tool argument records the path enable found; it is not pinned.
Before using Codex or Claude, a worker searches again in the fixed places
enable searches ([CLI.md](CLI.md) § Automatic login maintenance) and applies
the same check to each candidate after resolving symbolic links: an
absolute, clean path to a regular executable file owned by the user or root
and not writable by group or others, in directories owned by the user or
root and not writable by others, where group write is allowed only for the
macOS admin group under `/opt/homebrew` or `/usr/local`. A
candidate in a `shims` directory or named `mise` never counts. The mise
route runs a `mise` that passed the same check, with `which` and the tool name only,
from the home directory with the worker's environment, and the path it
prints goes through the check again. A status read (`kae relogin --automatic
status`, `kae doctor`, and `kae ls` or `kae status` while the ordinary deadline is
observed) runs the same search from the home directory and on the system path, with the caller's
other environment. Only when that finds nothing, or the job recorded that it found nothing, it
also searches as enable does, from the caller's working directory and `PATH`, to say whether a
terminal finds the tool. A worker never runs an executable that
failed the check: with no candidate and no passing enabled path it records
`job_binding_stale` and runs no pass until one passes. The kae path is not searched again, because
launchd starts the program the plist names.

kae starts a stopped job again only while its saved choice is on
([CLI.md](CLI.md) § Automatic login maintenance). The registered executables, or for a
missing plist the running kae and the tool enable would find, pass the check above first. For a
job that misses its tool, a bare `kae` in a terminal registers the tool enable would find there,
with the registered kae, so a project's mise configuration can choose it as it can for enable. It
unloads the old job under that job's pass lock, which a waiting worker does not hold. It
holds the kae installation lock, then the configuration lock, and reads the choice and the
job again under them, so an opt-out or an uninstall in progress wins. It writes no choice, replaces
no registered kae and no tool the job still finds, except in the minute before a job clears its record
that it found none, and leaves a job whose registration it cannot verify alone.

The Claude LaunchAgent uses its own affirmative choice, label, and pass
lock. It binds canonical kae and Claude executable paths in a private
plist and validates the worker's running image. A pending plist preserves
the job's ownership for cleanup. The worker only accepts the binding after
enable verifies the loaded schedule and publishes the confirmed plist.
Both forms of the plist use the same serialized byte cap as the reader,
including the pending marker. Enable takes the canonical kae installation
lock, then the configuration lock, then the Claude pass lock. It
revalidates the executable binding under those locks before publishing.
Uninstall repeats read-only integration discovery under the installation
lock and holds it through the final receipt and running-image recheck
and unlink. Disable takes the configuration and pass locks in that order.
When the Claude plist is missing, cleanup and uninstall require launchd
to confirm that the label is absent. A loaded label without the plist
leaves ownership unresolved and blocks both bootout and executable removal.
The worker runs one
noninteractive pass with a 45-second context deadline, after which it can take up to
5 seconds more to record the result. It reads persisted
consent and confirms the current plist binding under the pass lock
immediately before invoking the pass. The pass must use the same guard
immediately before each exchange. Disable revokes future
exchanges before attempting to unload the job. An exchange already
authorized can settle. See [Authentication maintenance](ROADMAP.md#authentication-maintenance)
for the prerequisites to register the Claude job.

The maintenance watch serializes scheduled checks with manual relogin. While
holding the existing renewal and Codex tool locks, it records the attempt
before explicitly requesting renewal from a verified resident server or
starting an idle-store server, which can renew during startup. The private
record contains only registered Codex account labels and attempt times
with a schema version. The watch skips a scheduled request when it cannot
safely read or durably publish retry evidence. Publication requires syncing
user-owned ancestor entries before both creation and replacement, and syncing
the state directory after writing. The watch defers renewal if a user-owned
ancestor is writable by another user or group. The record authorizes no
credential write by itself. The watch reads only saved credential state for
Claude.
Browser approval uses an isolated server, including with explicit
`--browser-login prepare`. Ordinary daemon probes and quota watches retain
their read-only requests.

## Resident processes

Some upstream processes outlive a switch and may keep using the previous account:
codex's managed daemon (`codex app-server daemon`), the codex server embedded in
the ChatGPT desktop app, and long-running codex sessions. [CLI.md](CLI.md)
§ kae use Semantics owns when kae acts on them and what it reports; this section
owns the limits on how.

**kae sends no signal to a resident process and never acts on one it found by
name, argv or pid.** What it reads of the process list only counts and
leaves out sessions (§ Process list). It reads no other process's argv or
environment here. It observes a resident process through the credential probe
below, the count of terminals (§ Process list), the separate session observations
(§ Existing Codex session observation
and § Active Codex turns before a shared switch),
`codex app-server daemon version` (doctor and manual shared switches),
the report `codex app-server daemon restart` prints, and an `osascript` query
of whether the app is running. For account switches it acts through two paths:

1. **The owner's lifecycle command.** `codex app-server daemon restart`, run with
   `CODEX_HOME` set explicitly to the codex home kae switched. Inheriting
   `CODEX_HOME` from a bound directory's environment would restart a different
   daemon, so the variable is always set, never inherited. The argv and the
   environment come from the adapter (`ResidentDaemon`), not from the command line.
2. **Apple Events to the adapter's fixed bundle-id allowlist** (`DesktopApps`,
   today `com.openai.codex`), macOS only, and only with consent ([CLI.md](CLI.md)
   § kae use Semantics): `quit`, wrapped in an `is running` test so that the request
   cannot launch an app that is not running, and `open -b <bundle id>` to relaunch
   it once the quit has been observed. A quit that is not observed within the wait
   is reported, never escalated. Neither is sent while a ChatGPT app that `kae app`
   started is running, because the bundle id cannot tell the two apart; kae checks
   again after the consent and before the relaunch.

**ChatGPT apps kae started** ([CLI.md](CLI.md) § kae app Semantics). kae starts them
with `open` and never quits one.

- Whether one is running comes from the `SingletonLock` link in that app's own browser data, which
  names a process ID. kae tests that the process exists (signal 0, which delivers
  nothing), belongs to the user, and started no later than 10 seconds after the link was
  made; a process that fails one of these took the ID later. The 10 seconds allow for
  rounding and small clock corrections, and a process that took the ID within them counts
  as the app. kae reads no argv or environment of it. A link or a directory kae cannot read counts as a
  running app, and for `kae use` so does an app whose lock another kae command holds. The process ID is used for nothing
  but this and the comparison with the process IDs macOS lists for the bundle id.
- `kae app open codex` brings the shared app to the front when it is open beside one kae
  started. That is the one act kae takes on an app by process ID, and it is limited to
  activation: no quit, input, window control or signal. The ID must be the only one macOS lists for the
  bundle id that is not an app kae started, must belong to the user, and must have the same
  start time before and after. The fixed script takes the running application for that ID,
  compares its bundle id itself, and asks that object to activate, so a process that took the ID
  from another program is never activated. `NSRunningApplication` needs neither the
  Accessibility nor the Automation permission; kae asks for none, and does not fall back to
  a way that would.
- The login in an app home is a copy without a refresh token
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Login copies), a
  file of mode `0600`. The access token in it is live until it expires, as in the
  saved login.
- The app sends the token of its login for revocation when the user signs out
  (observed 2026-12-17 with the app's bundled Codex 0.178.0-alpha.5 against a local
  provider, as are the proxy results below). kae starts it with
  `CODEX_REVOKE_TOKEN_URL_OVERRIDE` naming a closed port of this Mac, so signing out
  deletes the copy and revokes nothing. A login made inside the app is not revoked
  either; to revoke it, sign out of the session in the ChatGPT account's own settings.
- That address is an `https` one because the app's Codex follows `HTTP_PROXY`,
  `HTTPS_PROXY` and `ALL_PROXY` for it too. With `http` a proxy received the token in
  plain text. With `https` it receives a request to connect to port 9 of the machine it runs
  on and no token. A proxy that answers that request itself with a certificate the Mac
  trusts could still read it; every request of the app passes through such a proxy anyway.
- The argv and environment given to `open` carry paths and that address, never a token.
  kae removes `CODEX_HOME`, `CODEX_SQLITE_HOME` and the OpenAI and Codex key and token
  variables from the environment it starts the app from. That covers only what kae
  passes: the app reads the environment of the user's login shell itself, so a variable a shell
  startup file exports can still reach it.
- The apps of all accounts, and `kae run codex`, use one conversation history, so an app shows
  what was written under another account and sends it on with its own when the user continues it
  ([CLI.md](CLI.md) § Open an account's app has the way to keep them apart). To enter
  conversations into the history kae runs Codex on a home without a login, with an environment
  of its own that has no token and only the caller's `PATH`, and asks it for each by ID. It
  turns the plugins of that Codex off, and then it connects to nothing. kae reads no
  conversation text, only file names and the names the user gave, and compares two files of one
  name byte for byte.
- `kae app rm` deletes one directory that kae named, opened below its parent, and
  follows no link. It deletes no conversation unless the user's configuration keeps them apart; one that kae
  cannot share for another reason stops it. It adds write permission only to directories the user owns in it,
  because the app leaves some without.

**Observing the daemon** is a local IPC probe that reads codex's auth state and
changes none of it. Its `initialize` still has side effects on the daemon — the
client name of the threads it creates, the user agent of its requests, its
automatic login ([ADAPTERS.md](ADAPTERS.md) § Resident processes) — so kae connects
only in a run that may restart the daemon (a `use`, the login flow of `add` or a
`rollback` that none of `--dry-run`, `--no-restart` and the hook shape suppresses)
and in `doctor --yes`. Such a run's post-switch check reconnects once only when
it did not restart the daemon. The separate metadata-only connection in § Existing
Codex session observation, and its second account probe, are explicit manual use;
other runs only check that the socket exists. Every limit below governs the credential probe:

- kae connects only to the socket of the real codex home — the one a switch
  writes and doctor inspects — and only after
  checking that the socket's resolved path is owned by the current uid. It does not
  connect to the daemon its own restart has just started.
- kae sends a fixed request sequence and nothing else: `initialize`, the
  `initialized` notification, and `account/read` with `refreshToken: false`. The
  sequence is a constant the command layer cannot change. Methods that change auth
  state — `account/logout`, `account/login/*`, `refreshToken: true` — and
  `getAuthStatus`, which can return a token, are never sent. kae answers no request
  the server sends.
- The probe before a switch or a rollback, the one after a login flow and that of
  `doctor --yes` wait up to ten seconds, because a daemon that has just started answers
  late. After an internal error (`-32603`), and no other answer, kae sends the same
  sequence once more: one second later, on a new connection, after checking the socket
  and its owner anew. The other probes (inside the final check of running turns, after a
  switch, and that of `kae sessions codex`) are sent once, for two seconds at most. Each
  message is limited to 1 MiB.
- The answer's email, account id and plan are PII. kae compares the account id in
  memory. A manual shared switch also compares the opaque user digests when the
  daemon supplies its first-party user ID and the saved login proves the same
  claim shape. Kae writes no user or account identifier, email, or plan to
  stdout, stderr, logs, JSON reports, caches
  or error messages. A finding names the tool, the daemon or app, and the command
  to run. The `userAgent` of the answer to `initialize` is read only to tell
  whether kae became the daemon's first client, and is not written anywhere
  either.
- kae makes no network call for the probe. The daemon itself was not seen to
  contact the network to answer `account/read` with `refreshToken: false` in its
  steady state (observed on codex 0.160.1, 2026-10-06). When its workspace-routing cache has no answer — for
  example when its own discovery at start-up has not succeeded, as offline, or its
  auth has changed since — the probe's `initialize` alone makes the daemon send its
  discovery request to the backend, the request it also sends on its own when it
  starts. On a 401 the daemon reloads its own stored login and, if that still
  meets a 401, refreshes it, only while the stored login names the account it
  holds, as it does for any client. A failing discovery makes `account/read` answer with an
  error (observed on codex 0.160.1 in an isolated home, 2026-10-06), which kae reads as
  `unknown` and does not restart on. The repeat after an internal error can make the
  daemon send its discovery request once more. The probe carries no credential; the
  daemon sends its own.

**The restart runs outside the per-tool locks.** The locks serialize kae's own
read-modify-write of the credential store (§ Mutation Safety Rules); restarting the
daemon is not part of that read-modify-write, and codex does not take kae's locks,
so holding them would only turn the restart's seconds into `lock_busy` for other kae
commands. The restart therefore follows the transaction, after state is saved and
the locks are released: a restart before the state save would, if the save failed,
leave the backup restored on disk while the daemon ran the new account. kae never
kills the restart command (its own child): one still running at its 30 s limit is
left running and kae stops waiting for it, for the reason [CLI.md](CLI.md) § kae
use Semantics, step 4, gives. It runs in a session of its own, so the interrupt or
hangup of kae's terminal does not reach it either. A failed restart does not roll
the switch back. That is not the mixed-state rule of § Mutation Safety Rules,
which governs files kae writes; the daemon's memory is not one of them.

### Process list

A shared Claude switch with a running session in the registry, the count of open
Claude conversations beside switch candidates (§ Claude conversation owner and
account-move approvals), the reason beside a waiting conversation of
`kae sessions claude`, and a switch that changes codex's account read the list
of the current user's processes: on macOS one `kern.proc.uid` sysctl, on Linux `/proc/<pid>/stat`. One switch reads the list at most four times: for the check of Claude
conversations, for its repeat after a wait for Codex turns, for the count of
codex terminals, and once more when the files of a counted process could not be
read, as when it exited. A reading keeps the PID, the parent PID, the process name and
whether the process has a terminal, for at most 16384 processes; a longer or
unreadable list counts as not read. It never reads an argument or the
environment of a process, which can hold a prompt or a token. The names and PIDs
decide only which sessions to count, and nothing of the list is printed, cached
or persisted. A name can be another program's, so kae sends
nothing to a process it finds here, and a session it cannot place stays in the
count.

For the count of codex terminals ([CLI.md](CLI.md) § kae use Semantics, step 6)
kae also reads where the files and sockets of the processes named `codex` with a
terminal are: the paths of their open descriptors and their working directory,
not what the files hold. It takes at most 64 processes, with one run of
`/usr/sbin/lsof -d '^txt,^mem' -F fn` for their PIDs on macOS, or two when the
first fails, and the links
`/proc/<pid>/fd` and `/proc/<pid>/cwd` on Linux, and stops after two seconds or
1 MiB of `lsof` output. A process whose open files it may not read, such as one
that may not be dumped on Linux, counts as unknown. Those paths hold thread IDs and project directories. They
stay in memory, and the report carries three counts only. A list or a read that
fails gives the fixed warning; it never stops a switch.

Outside this list, kae looks at a process it already has the PID of. `kae
statusline claude` and the launch diagnosis read the name, parent and start time
of at most four of their own ancestors to find the Claude that called them
([CLI.md](CLI.md) § Claude statusline input).

<a id="active-codex-turns-before-a-named-shared-switch"></a>

### Active Codex turns before a shared switch

A manual global shared `kae use` that applies a Codex account and can restart
its daemon checks only the declared real-home socket. When that socket exists, Kae checks
current-UID ownership and requires the official `codex app-server daemon
version` command to report a running PID-managed backend at that socket, with
`CODEX_HOME` set explicitly to the real home and a five-second command deadline.
The report's managed executable path selects the stock daemon's PID record.
Kae opens the state directory without following a symlink and checks the open
directory for current-UID ownership and owner-only mode permissions. It opens
the record relative to that directory, also without following a symlink. The
record must be a current-UID regular file with one hard link and no world write
bit. This permits stock record modes such as `0644` and `0664` inside the
private directory.
Kae checks that the record identifies the same process generation before and
after the management query. It checks the declared socket's identity before and
after each observation and verifies the kernel peer PID and process generation
on the same connection before sending any WebSocket or RPC bytes.

Each observation uses the metadata-only thread requests and the 1 MiB message
limit of § Existing Codex session observation, with no parent projection. On
this connection only, `initialize` declares `experimentalApi`, and a
`server/diagnostics` request with empty parameters, sent at most twice, reads the server's own count
of running turns, the gauge `core.turns.active`. Kae uses that number alone; it
discards the process ID, memory sizes and other gauges, and neither logs nor
prints any of them. The observation's other limits are larger, because without a
count a thread it leaves out stops the switch: three seconds, 8 MiB of received
frame bytes, 512 threads and 16 pages. From `thread/read` it uses only the
thread ID, which must match, and the status type; an invalid working directory,
session ID or active flag does not make a thread unreadable.

The order is fixed: the thread list and each thread's status, then the count, and
only without a usable count the turns of the threads whose status is
`systemError`. The last thing read of a server that answers with its diagnostics
is always the count: when the first answer only lacked the gauge and turns were
read since, Kae asks once more, because the server's first turn can have begun
meanwhile in a thread already read as idle. A second count of 1 or more is
verified active work. A count of 0 or a gauge still missing leaves the verdict to
the threads, and a second answer that is refused or invalid makes the observation
unreadable. An error event during a running turn also produces that status, so
Kae then sends one metadata-only turn listing for each (`itemsView` `notLoaded`,
newest first). Such a thread counts as stopped only when its newest turn
completed, was interrupted or failed and has a completion time. Without one the
turn can still be running: Codex 0.179.0 returns the running turn of such a
thread as `interrupted` with no `completedAt` (upstream source,
`normalize_thread_turns_status` and `resolve_thread_status`, read 2026-12-22).

The threads and the count of one connection decide together:

- A thread read as active is verified active work, and the observation ends there.
- A count of 1 or more is verified active work, whatever the threads show.
- A first count of 0 without an active thread verifies that no turn runs, even when
  some threads could not be read or were beyond the thread or page limit, as long
  as the first page of the thread list was read.
- Without a usable count, every thread must be read as stopped; anything else
  makes the observation unreadable. A missing gauge is not 0: Codex 0.179.0 lists
  it only once the first turn has started (upstream source,
  `diagnostics/src/lib.rs` and `core/src/tasks/mod.rs`, read 2026-12-22). A first
  request the server does not support, a value that is not a non-negative integer
  and a gauge listed twice count as missing. So does a count that the time or size
  limits leave unread, because they end the connection. Unsupported means error
  `-32601`, or `-32600`, with which Codex 0.179.0 answers a method it does not
  know (observed 2026-12-22 on an isolated server).
- A first request refused with any other error, such as `-32001` of an overloaded
  server, makes the observation unreadable, also when every thread was read as
  stopped, and no turns are read: the next attempt can read the count.

An attempt that verifies nothing is repeated from the start: Kae identifies the
daemon again with every check above, connects anew and combines no results across
attempts. That covers a failed management query, a PID record or process
generation that cannot be read or does not match, and a socket or daemon that was
replaced or appeared meanwhile; what the previous daemon answered is not used for
the new one. The initial check gives up after 30 seconds without a verified
observation, at one-second intervals; each verified one restarts that limit.

Three answers end the check at once: no `codex` command on the path, the
management command reporting twice in a row a running server that is not
PID-managed, and a thread method that the server does not support, unless the
count settles the observation. The second needs two answers because upstream
reads the PID record after it has reached the socket, so a daemon that stops in
between looks unmanaged once. A socket that disappears after Kae found one does
not show that its daemon's turns ended, so it is unreadable too.

Only the activity, client-name and unsupported-method verdicts leave the
observer. Kae warns if its observer sets the daemon's client name. No thread
identifiers, response payloads or daemon status output are logged or persisted.
Observations of active work are also one second apart, and the whole initial
check has a five-minute deadline.

Immediately before creating a backup, while holding the per-tool transaction
lock, Kae makes the same check again from the daemon's identity on, repeating an
unverified attempt at half-second intervals. The whole final check has a
ten-second deadline. The daemon may be another one than before, or have appeared
since: every check then applies to it, Kae reads its account again to plan the
restart ([CLI.md](CLI.md) § kae use Semantics), and the turn check runs once more
so that it comes last. If Kae has found no socket in this run and there still is
none, it does not connect. Active work, or a check still unverified at its
deadline, stops the switch before backup or any store write.

The credential probe's request sequence remains fixed. Each metadata connection
can trigger the initialization effects documented for the existing reader. The
tool lock serializes Kae operations only. A new turn can start after its thread
was last read, and an upstream lifecycle operation can race the switch. The
check covers sessions on the declared managed daemon.

### Current Codex saved-event trial

The [recorded decision](ROADMAP.md#approval--current-codex-saved-event-trial-2026-11-17)
governs this separate activity source; it does not expand the managed-server or
hook observers. Prepare and independently review the bounded reader before live
activation. Select only the current caller's supplied Codex session identity.
Resolve its declared store, use bounded filename/metadata lookup, and verify the
selected regular file's ownership and embedded session identity before projecting
events. Do not choose a session by account, working directory, newest file or
process discovery. Missing or ambiguous identity remains unavailable.

The indexed bundle uses the exact caller ID with the bundled read-only SQLite
helper. The app checks the helper digest and the identity of the database and
sidecars around acquisition. The helper's policy denies network and file writes.
It restricts content reads under the declared store, caller home and standard
user and temporary roots to the exact index files and signed helper. System
access outside those roots follows the platform defaults. An index error stops
that indexed view. Pathname checks bound the approved lookup and rollout
selection; they do not attest the descriptors SQLite opens internally.

Keep source files read-only and do not open credential stores, start/resume an
agent or connect to a server. Treat log contents as untrusted data, never code.
Temporarily parse only to project tool category, safe relative target, explicit
lifecycle, source-supplied exit information and the
[working-location metadata](../desktop/DESIGN.md#current-session-working-location).
Unknown/code-mode structure stays
unclassified; command output text alone does not verify an exit code or test
result. A same-thread structured `FileChange` completion contributes only the
fixed edit category and timestamp. Codex omits the execution environment from
this item, so its paths do not establish a local project target for work-name
input. A same-thread structured `CommandExecution` completion contributes the
command category, record time and explicit exit code when the code agrees with
the completed or failed status. Accept agent and unified execution startup
sources. Ignore user shell and interaction records, missing codes and negative
startup sentinels. Its arguments, output and paths stay outside the projection
and model inputs. A structured `SubAgentActivity` item with a matching thread
contributes only its fixed activity kind and timestamp. Child references are used transiently
to validate the record and are discarded with other source fields. Do not retain
or display conversation, reasoning, progress comments,
full commands/output or credentials. The [local work-name trial](ROADMAP.md#approval--current-codex-local-work-name-2026-11-22)
uses a separate, bounded descriptor projection in an explicitly opened
current-caller activity view. This can be the dedicated records window or the
saved activity view reached through the verified Herdr caller. The two views
do not retain activity simultaneously. Start the bundled on-device helper only at the user's
generation action. It receives fixed categories of recent supported operations, optional validated
file targets relative to an explicitly supplied project root, and per-request
ordinal references. Include a target only when the root exactly matches the
validated saved-session working directory and lexical validation confirms the
target stays under it. Omit ambiguous or credential-like targets. Keep
absolute paths, working location, raw arguments, tool outputs and source
identities out of the helper input. The activity view holds the descriptors and result
in memory only. Generate only from the current published records while refresh
is idle. On refresh start or dismissal, cancel generation, clear its descriptors
and result, and reject any late completion.

A fresh managed observation can offer a manual saved-activity action in the
detail for the exact launching thread when its declared store matches the
managed CLI's default home. Match the thread ID and the inherited launch
identity. A session-tree ID or working directory alone is insufficient.
An unavailable or unsupported managed read can offer the existing manual
route to that caller. Both actions use the same bounded neutral projection
and inline disposal rules. Work-name descriptors and generation remain
scoped to the dedicated and matched Herdr views.

Update only while the activity view is open. Apply the
[refresh handoff decision](ROADMAP.md#approval--current-record-refresh-handoff-2026-11-18):
each generation contains at most 500 normalized records, including coverage
markers. During refresh, the previous and incoming generations may together hold
up to 1000 distinct record identities. Publication drops the previous generation
and returns to at most 500 records. No third generation may accumulate. Discard
retained generations on view disposal and application exit. The combined identity
limit applies to the records represented across both generations, regardless of
internal copies; it does not bound total heap size.
Bound metadata enumeration,
initial/tail reads and individual records; truncation, rotation and unsupported
records are incomplete evidence, never completion. Do not log raw events,
paths, parse diagnostics or source errors. A read-only preflight may retain only
nonidentifying availability/schema counts, not copies of real events. Actual
session authentication remains unknown. No automatic source fallback is provided.

### Selected desktop Codex saved-record pilot

The macOS indexed bundle makes the selector available in interactive Codex
Sessions. A submitted canonical local chat link selects one exact thread
ID in `.codex` under the app process's home (`HOME`). Require the existing digest-verified
index helper, readable and owned nonempty SQLite database, WAL and SHM files,
a bound rollout under the normal `sessions` directory, and the matching
embedded identity. Missing, archived or unverified results leave the selected
activity unavailable without fallback.

On the initial link read, a database generation advance with the same exact
indexed rollout path permits one retry within the original read deadline.
Discard the first projection, keep the verified rollout, header and index file
bindings, and repeat the full acquisition through the same helper connection.
Publish only after stable index samples and the same binding pass verification.
Current-caller reads and later
refreshes retain strict generation checks.

Use the bounded neutral projection and record limits in
[Current Codex saved-event trial](#current-codex-saved-event-trial), including
validated working-location metadata where available. The selector
does not enumerate threads, connect to a server or prepare model inputs.
Clear the pasted link and editor history when disposing of the draft. Clear
projected records on return, dismissal or when invalidating the selected view.

### Supplied Claude session list

The [metadata snapshot](../desktop/PILOTS.md#supplied-claude-session-list)
accepts one bounded JSON array. Standard input carries either the array itself
or the array as `sessions` beside one `parent` descriptor in the connected app's
combined input. The app projects reported
working directories, states, kinds and supported waiting reasons. It displays
the import time and leaves the configuration root and account unverified.
The supplied array is the view's only source. The app keeps the projected
metadata in memory on this device. Closing, hiding or minimizing the window
discards it.
In the connected app the same scope applies to the Management window.
Application Hide, applying an account switch, observing a changed selection in
comparable account readings and entering the demo also discard the snapshot.
Keep the supplied metadata separate from the Herdr parent descriptor.

### Claude parent saved activity pilot

The [recorded decision](ROADMAP.md#approval--one-session-claude-saved-activity-pilot-2026-11-21)
governs the Herdr source for this prototype. The launcher supplies one Herdr
observation and may supply an independently verified binding. Match the full Claude UUID,
launch directory, configuration root and project component before offering the
saved-activity action. Keep the supplied status visible when saved activity is
unavailable. The entry handles one supplied observation and performs no source
discovery. This scope also applies when the launcher explicitly supplies the
descriptor to the [connected overview](../desktop/PILOTS.md#selected-claude-parent-pilot).
The binding may consist of the reduced Claude status-line fields `session_id`,
`workspace.project_dir` and `transcript_path`. Compare them to the independently
supplied launch fields and the exact path computed from those fields. A mismatch
leaves status visible without saved activity. The path comes from the verified
launch scope.

The [standalone Claude trial](ROADMAP.md#approval--codex-refresh-verification-and-one-standalone-claude-parent-2026-11-23)
requires the reduced status-line fields as the binding for an independently
verified launch scope. It reports the supplied status line with unknown process
state. The read is limited to one exact parent transcript, with the same
projection and disposal rules. The direct-child trial remains exclusive to the
Herdr source.

On the explicit saved-activity action, open the exact owned parent transcript
read-only with symlink checks and validate its embedded identity. Project at most
500 operation types, recorded times and recorded results. Reduce the batch before
queueing UI publication. Keep source paths, operation targets, raw identifiers,
conversations, commands and output out of the projection. The view retains only
the reduced records in memory and submits no model requests. Dismissal, hide,
minimize, close or navigation away cancels the parent read, invalidates
publication and clears the rows. The reader checks cancellation after each
bounded read and between records. A filesystem operation already in progress
can finish before the worker observes cancellation and closes the file.

The [direct child trial](ROADMAP.md#approval--one-direct-claude-subagent-trial-2026-11-22)
permits one explicit selection of one direct child of this verified Herdr parent.
Consume the selection for the trial, including after failure or Back. Verify the
recorded delegation against the exact selected parent transcript. The
[long parent read decision](ROADMAP.md#approval--long-parent-read-for-the-direct-claude-subagent-trial-2026-11-22)
allows reading that same file up to 8 MiB for delegation uniqueness alone. Keep
the ordinary parent projection and its display window. Withhold the link when
complete bounded evidence is unavailable. Recheck the
binding before a bounded, read-only open of the exact owned child transcript in
that parent scope with the same symlink checks. Require the matching parent
session, actor, launch directory and sidechain marker. Recheck the parent's
metadata after opening the child and before reading its content, and again
before returning reduced rows. Withhold the child if
any link or identity is ambiguous or mismatched. Parent view and link disclosure
do not open child files. Directory enumeration and fallback discovery stay
outside this trial. Apply the same publication exclusions as for the parent and
publish at most 500 reduced rows with operation, recorded time and recorded
result fields. Keep source material
and reduced rows out of persistence and model requests. After child acquisition,
retain only reduced child rows in memory. Clear them on Back, dismissal,
hide, minimize, close or selection change. Cancel work and reject late results.

### One-shot original progress display

The separate [recorded decision](ROADMAP.md#approval--one-shot-original-progress-display-2026-11-18)
governs the isolated original-progress trial. The ordinary saved-event projection
above continues to exclude raw progress and embedded content. This trial displays
supported assistant commentary verbatim, including any embedded code, output or
credentials, as untrusted text in the local native view. Do not execute it or
infer verified results from it. Other message types remain excluded.

Use the same supplied current-session identity, read-only binding checks and
bounded source window as the saved-event reader. One explicit manual invocation
performs one read after the native window is visible. Within the existing final
499 complete raw-line window, select at most the latest three supported comments,
each at most 1000 Unicode scalars. Skip unsupported or oversized records without
refilling from older source regions. No automatic refresh, activation read,
retry, fallback discovery, collector or model call is part of this trial.

Keep bodies only in the transient application view. Do not send them to models,
logs, files, exports, screen-capture or accessibility-inspection tools. The local
user can read them through the native UI. Observation receipts contain only fixed
phase labels, invocation/report counts and lifecycle booleans. Source closure
precedes UI publication; close, application/window Hide, return and quit cancel
and drain acquisition and discard retained references. An applicable account or
session switch must dispose and drain this lifetime before switching. The
isolated standalone entry has no switching control. This is reference disposal,
not a claim of physical heap erasure. The integrated Hide acceptance prerequisite
in [Activity timeline and local summaries](ROADMAP.md#activity-timeline-and-local-summaries)
also applies before this live trial.

### Existing Codex session observation

`kae sessions codex` is a separate manual connection to one existing real-home
managed server. Its observation connection is separate from the credential probe
and `doctor --yes`; while a switch receipt applies, the same manual run also makes
one credential probe on its own connection.
The [recorded approval](ROADMAP.md#approval--manual-existing-codex-session-observation-2026-11-17)
contains the connection decision, and the
[session adoption approval](ROADMAP.md#approval--session-adoption-observation-2026-12-10)
adds turn reads, the manual second account probe and the post-switch check. The interface is default-disconnected:
no startup, window-open, account-selection or quota-tick request may trigger it.
The only automatic connection after a switch is the post-switch check of
[CLI.md](CLI.md) § kae use Semantics step 4. It is the credential probe's fixed
sequence, once per switch, never to a daemon kae's own restart started.
Inherited `CODEX_HOME`, arbitrary endpoints and process discovery do not select
this server. Resolve the declared real-home socket, verify socket type and
current-UID ownership, and connect to that checked path only. Missing, refused,
unowned or unreadable sockets never cause server launch or fallback discovery.

The separate fixed request allowlist is `initialize` (minimal client identity,
no capabilities), `initialized`, bounded `thread/loaded/list`, then
`thread/read` with `includeTurns: false` only for IDs returned by that list.
While a Codex switch receipt applies, it also sends `thread/turns/list` with
`itemsView: "notLoaded"`, `sortDirection: "desc"` and `limit: 4` for the same
IDs. The schema that Codex CLI 0.174.0 generated on 2026-12-10
(`codex app-server generate-json-schema`, `v2/ThreadTurnsListParams.json`)
lists `sortDirection` as `asc` or `desc`, defaulting to descending, and
`itemsView` as `notLoaded`, `summary` or `full`. This is schema evidence, not
a live-server check. After this connection closes, a second account probe uses the credential
probe's separate connection and fixed sequence. It reads no credential and
compares a digest of the daemon's answer with the receipt.
One connection performs the dependent exchanges; it never reconnects per thread
or retries. On the observation connection, no account/authentication, history,
start, resume, load, fork, input, subscription or unsubscribe method is sent, and
server requests are not answered.
Existing credential-probe requests remain unchanged. Bound the whole connection
to two seconds, individual messages to 1 MiB, cumulative received frame bytes to
2 MiB and output to 32 threads; truncation and failed per-thread reads are partial,
not evidence of an empty server. These are initial resource bounds, not latency
or coverage guarantees. Unsupported methods/shapes do not broaden the allowlist.

Initialization can affect upstream client identity/routing and can cause Codex's
own network requests, stored-login reload or refresh, as described above for the
credential probe. Kae calls no auth API and reads no credential for this path;
that does not guarantee zero upstream auth effects. Metadata summaries can
contain a first-message preview or title even with turns excluded. Project
immediately to thread ID, supplied session-tree ID, allowlisted runtime status
and flags, valid working directory and observation time. Project turns to status
and start and completion seconds; discard items, previews and errors. For an opted-in managed
JSON client, also project a supplied immediate parent thread ID only when both
endpoints have validated metadata in this observation. Reject self-links and
cycles, including links leading into a cycle. Missing or invalid links leave
the ordinary rows visible. The metadata-only [recorded decision](ROADMAP.md#approval--parent-relationships-in-the-codex-observation-2026-11-22)
does not change the request sequence. Discard other fields and never log raw
responses, notifications, parse diagnostics or server errors.
Transient input buffers are bounded; no session snapshot is persisted. Cancelling
the client only stops its own exchange; upstream discovery or refresh may keep
running. Draining this client is not proof that upstream credential work stopped.

The result covers loaded threads in that server only. A thread's session-tree ID
is not inferred from its thread ID. Loaded/idle/active and a current directory or
recorded account do not establish actual login, all terminal sessions or spare
subscription quota. Actual authenticated account remains unknown. Adoption rows
report only whether bracketed turns ran under the receipt's login. Native views
retain a previous successful observation only with its original timestamp and
an explicit stale/failed-refresh indication, and reject superseded callbacks.

### Claude session registry observation

`kae sessions claude`, the check of open conversations before a shared Claude
switch and the applied switch read Claude Code's
session registry, `sessions/` under the real home's `~/.claude`
([CLI.md](CLI.md) § Claude sessions). Inherited `CLAUDE_CONFIG_DIR` does not
select it; when the user's own one names another directory than `~/.claude`, the
check before a switch and the counts beside candidates use no session of it. The read connects to nothing, starts no process and writes nothing.
Open the directory without following a final symlink. Consider only names of
the form `<pid>.json` whose directory entry is a regular file. Never open or
stat the adjacent `<pid>.<hex>.key` files, which are private, or any other
name. Open each candidate without following symlinks and require a regular
file owned by the current user, at most 16 KiB.

Decode only `pid`, `sessionId`, `cwd`, `startedAt`, `procStart`,
`status` and `pidDomain`. Other fields, including `name`,
`messagingSocketPath` and the `peer` fields, are discarded unread. Drop a
record whose `pid` differs from its file name, whose session ID or start
times do not parse, whose `pidDomain` names another platform, or whose
`cwd` is not an absolute, clean path of at most 4096 bytes without control
characters (the Codex row rule). A dropped record never becomes a row or a
count. The reading keeps only whether one was dropped although its process is
live and may be the one it names: not a record whose `procStart` is another
process's, and not one of another platform.

A record counts as running only when one `kern.proc.pid` sysctl for its PID
finds a live process owned by the current user whose start second equals
`procStart`, read as UTC. The check starts no `ps` or other process and runs
on the PID of the file name before the file is opened, so a record left by an
exited process is dropped unread. Other platforms report `unsupported` without
reading. Bound the scan to 1024 directory entries and 64 records whose PID is
live, and the output to 32 running sessions; hitting a bound marks the reading
truncated. Nothing read is cached
or persisted; a switch keeps only the count in its report. The registry's
shape is undocumented: [ADAPTERS.md](ADAPTERS.md) § Verified Upstream Versions
records the observed key set.

### Claude conversation owner and account-move approvals

Two reads decide whether a Claude conversation may stop at a choice when its
account changes, and `kae use` makes them before a shared Claude switch
([CLI.md](CLI.md) § kae use Semantics). [ADAPTERS.md](ADAPTERS.md) § Verified
Upstream Versions owns the observed shapes. Neither read connects to anything,
starts a process or writes.

The approvals read opens one `.claude.json` without following a final symlink
and requires a regular file of at most 8 MiB. The document is parsed whole, but
only the `/approvedAccountMoves` value reaches the result. Identifiers are
accepted only as lower-case hexadecimal 8-4-4-4-12 UUIDs; anything else,
including upper case, reads as unknown, never as an empty set, and a later
writer must stop on it. An error never carries a key, a UUID or file content.

The owner read opens one conversation transcript without following a final
symlink, requires a regular file, and reads at most the first and last 1 MiB.
A line is parsed only when it contains the `session-owner` marker, and only its
`type`, `accountUuid`, `organizationUuid` and `via` leave the parser; other lines are not
parsed. The last owner line of the tail window wins, else of the head window,
and a winning line that is not in the observed form reads as unknown rather
than falling back to an earlier line. The result is never printed or
persisted by the read.

`kae use` finds the transcripts of the running sessions the registry lists (at
most 32, § Claude session registry observation) under the real home's
`~/.claude/projects`: the project directory the session's `cwd` names, else the
only directory that holds `<sessionId>.jsonl`, by listing at most 4096 entries
and testing path existence. Its report carries counts, account labels and
whether a pair crosses organizations; no session ID, working directory, UUID or
email. To leave out a session with a login of `kae run`, it reads the process
list (§ Process list).

`kae quota pick --tool claude`, `kae ls` with a Claude account, and each complete
snapshot of a watch with `KAE_QUOTA_LAUNCH_CANDIDATES=2` make the same reads for
the accounts they list ([CLI.md](CLI.md) § kae use Semantics), with the same
limits and the same report. With an open conversation, or
a registry they could not read in full, they also read the saved identity record
of each listed Claude account, and of every registered one when a conversation
may stop, from kae's secret store. They write nothing.

`kae sessions claude` makes the owner and approvals reads, with the same limits,
the same exclusions and the process list, only for a row whose adoption is
`pending` and whose session runs in the registry. It compares the owner with
the account and organization of the live login in the same `.claude.json`,
reads no secret store and writes nothing. Its rows carry only the reason
`account_choice`; no UUID or account label.

The approvals writer (`kae approve claude` and the confirmation of
`kae use claude <account>`) holds the claude tool lock and reads the file again
under it, so the plan shown before the lock is never what is written. It adds
members with the value `true` only: it never removes a member and never changes
one, so an existing `false` (an unknown format) stops it rather than turning
true. It writes nothing when the reading is unknown, the file is missing, a
symlink, not a regular file, unreadable or over 8 MiB, or a move is not between
well-formed UUIDs. Outside
`/approvedAccountMoves` the decoded document must be equal before and after,
and every byte outside that member is kept. Because Claude Code writes the file
without kae's lock, the file is compared with the version read just before the
atomic replace, and a difference writes nothing. After the write the file must
read back with every added key `true`. Output and errors carry labels only.
A shared-config run inherits approvals member by member through the
inheritance journal, which accepts only keys in the observed form; a private
configuration whose approvals are not in that form gets none and keeps its
records. Before `kae use claude <account>` the check reads the saved
identity of `<account>`, of the account recorded as active when it asks, and of
every registered Claude account when a conversation may stop, to label its
owner.

### Herdr session observation

The explicit `herdr` source is separate from the default managed-server source.
It requires the inherited caller and expected-session context specified by
[CLI.md](CLI.md) § Herdr current-pane source. Resolve the declared inherited
socket and verify current-UID ownership and socket type before the query; missing
or invalid context never causes default socket discovery or a CLI invocation.
Do not manufacture caller environment, read global configuration or transfer a
focused desktop pane into this scope.

Run only `herdr pane current --current`, once. No `--machine`, `--session`,
`--remote`, process inspection, terminal read, input, lifecycle, configuration or
trust command is sent. The checked Herdr 0.9.5 command path performs its protocol
Ping and PaneCurrent query; failed connection or protocol mismatch returns an
error without entering server launch. This source does not start or restart a
Herdr or Codex server. The source-specific metadata does not establish account
identity, Codex runtime activity or an externally attachable Codex endpoint.

Use the dedicated runner seam for bounded transient stdout capture, not the
unbounded Run buffer or the file-backed QueryWithEnv. Inherit the caller context;
stdin and stderr are the null device. Capture at most 1 MiB in memory and fail
closed on overflow, nonzero exit, malformed/unsafe metadata or cancellation.
The query context has a two-second deadline; a 100 ms WaitDelay bounds pipe
cleanup after cancellation or child exit. These are configured resource bounds,
not a real-time latency guarantee. Cancellation acts only on the spawned CLI
query child, never the Herdr server, observed agent or their process groups.
No raw stdout/stderr/error text, files, titles, process arguments or transcripts
are retained by the observer. Project only the allowlisted metadata before
constructing a report. There is no retry, fallback, hook or background polling.


## Isolation Safety

The isolation scopes and their credential boundaries are:

| Scope | Command | Config store (sessions, settings, identity) | Credential store | Live home touched? |
|-------|---------|------|------------------|--------------------|
| Global isolated | `use -i` / `run -i` | `isolation/global/<tool>/<account>/` | claude: `credstore/<tool>/<account>/`; other tools: the config store | No |
| Per-directory shared | `pin -s` | `isolation/<pin-id>/<tool>/shared/` (symlinks to the real home) | same, or claude's managed login if the account has one | No (symlink source only) |
| Per-directory isolated | `pin -i` | `isolation/<pin-id>/<tool>/isolated/<account>/config/` | same | No |
| Per-directory tree (claude only) | `pin -t` | `isolation/<pin-id>/<tool>/tree/`, one for the directory's tree whichever account it runs | same | No |

**A tree store has no account boundary; its boundary is the directory tree.** Every
account the directory is switched to runs in the same store, so one account's
transcripts, memory and `.claude.json` are readable while another account runs
there. Only the credential stays per account.

**The credential column is deliberately not private per directory**, and reading it
as private is the mistake this table exists to prevent. For a tool that can address
its credential separately from its home (claude), every scope bound to one account
reads **one** credential, because copies of it invalidate each other — a directory's
sessions, settings and identity stay its own. A directory bound before v0.17.0 still
has its own copy until it is re-pinned. docs/ADAPTERS.md § "Per-account credential
store" is normative for the boundary and for why it is drawn there.

One hard-coded set governs both config keys (`shared_denylist_extra` and
`isolated_shared_items`, enforced at config load), and it covers two kinds of file
for two different reasons. Credential files (`.credentials.json`, `auth.json`) must
stay private so a directory authenticates as its own account — refusing them keeps a
credential from leaking across directories. claude's `.claude.json` must stay private
so a directory can *name* its own account: shared back to the real home, it makes
every bound directory display whatever the real home displays, whichever account it
is logged in as. Both keys read one table (`constants.PrivateBindItems`), which is
also what the shared bind builds its symlink denylist from, so a name cannot be
denied in one place and permitted in another; a guard test pins that wiring.

### Store links in a bound directory

`kae pin` leaves `./.config/<tool>` pointing at the store above
([CLI.md](CLI.md) § kae pin and mise init Semantics owns the behavior). A symlink
is a pointer, so the store is not copied into the working tree and the usual
working-tree hazards reach the pointer only: removing the link (`git clean -xdf`
and friends) removes a pointer a re-pin restores, and committing one commits the
target path — a pin id and an account name, which is why `kae pin` records the
link in the exclude file rather than relying on nobody running `git add -A`.

**The hazard is a program that follows the link while copying.** Dereferenced,
the link is the store, and two things about the store make that sharper than it
first looks: for a tool that cannot address its credential separately from its
home the store *is* the credential store (the table above), and a **shared**
store is itself built from symlinks into the real home, so a follower that
dereferences twice reaches the real tool home as well.

kae has measured none of the programs below; this is the class to check, not a
finding, and each tool's own documentation for the current version is the answer:

- File-sync clients that replicate a folder (Dropbox, iCloud Drive, OneDrive,
  Google Drive) are the case worth checking first. A bound directory inside a
  synced tree, with a client that follows the link, uploads the store's contents —
  a credential, not a path.
- Copying, archiving and search tools each document a flag for following a
  symlink (`tar -h`, `rsync -L`, `rg -L`; `cp` differs between implementations in
  what `-r` does with one), so the question for each is whether the invocation
  that reads your project tree passes it. The setting this section is about is a
  tree something copies *through*, not an ordinary checkout.

**kae does not detect sync roots, deliberately.** A detector that misses one
would be worse than none: it would make "kae did not warn" read as "this location
is safe", which is a claim nothing can support across products, versions and
per-folder settings. The rule is stated here instead, and `--no-link` is the
control — bind with it in a directory you sync, or in any tree something else
copies by following links.

**A per-directory credential is removed once nothing points at it.** Two kinds,
two rules, stated once in `removeDirCredential` and summarized here because this
section owns what kae deletes: a **keychain item** where the adapter declares it
bindable, and a **file** credential only where it is no longer the copy its own store
reads — the account's own credential store, which holds nothing else, and a store a
migration has just moved the credential out of. A file that is still the one its
store reads is kept, with the sessions and settings beside it. The rest of this
section describes the item, which is the case that most needs the sweep. A re-bind to
another account supersedes a credential store, and a `-s` ↔ `-i` toggle supersedes a
config store, which holds a credential only when the binding predates the
per-account credential store. Either way the superseded store's item would otherwise
keep a credential that cannot be found again: it lives under a per-directory
service name, so it appears nowhere in kae's data dir, and no kae check reports one
(`secret_orphan` covers kae's own secret store, not the per-directory items; a doctor
check that attributes them is queued in [ROADMAP.md](ROADMAP.md)). The sweep is
scoped by the item identity the adapter resolves for that directory, so it can only
reach the directory's own item and never a global login; store directories, with
their sessions and settings, are left intact. `kae unpin` keeps the current
credentials (a re-pin restores the directory); `kae unpin --purge` removes them.

**Removing one is preceded by a harvest, and refused when that is not possible.**
The item can hold the only copy of an account's credential that still refreshes
(claude's refresh token rotates single-use), so the sweep copies a newer usable one
into the account snapshot first and **keeps** an item it could not preserve — a
leftover secret being the smaller fault. One exception, and it is opt-in: `kae unpin
--purge` deletes a usable copy whose account no longer exists (`kae account rm`, or a
`rename`), because there is nowhere to preserve it and a purge is the command that
asked for the credential to go. The sweep a *bind* runs keeps that same copy. Two consequences worth stating here. A
`--purge` therefore needs kae's secret store, and warns and keeps everything rather
than deleting logins it cannot preserve when that store cannot be opened. And a
copy kae cannot attribute to an account is never *adopted* into some other account's
snapshot to make it deletable: the hash-derived service name does not say whose
credential it holds, and a mislabelled token is undetectable afterwards
([ADAPTERS.md](ADAPTERS.md) § Per-directory credential store).

## Env Profiles And kae run

- `kae env set ... KEY=VALUE` receives the value via argv, which also lands
  in shell history. For secrets prefer the stdin form
  (`kae env set <tool> <account> KEY < file`, or piped).
- Profile metadata stores variable names only; values live in the secret
  backend and are injected solely into the child process environment of
  `kae run --env`. `kae env list` never prints values.
- `kae add` (login flow) and `kae run` launch upstream CLIs, and `kae edit`
  launches `$VISUAL`/`$EDITOR`, all with inherited stdio; kae passes no
  secrets on their command lines.
- A claude `kae run -s` changes `PATH` for its child only: it puts kae's claude
  entry directory first there and never edits the global `PATH` or a shell
  configuration ([CLI.md](CLI.md) § kae run Semantics). Before it does, kae checks
  that the directory is a real directory (not a link or another kind of file)
  owned by the user, refusing anything else with exit `10`; sets any other mode
  of it to `0700`; and rewrites the entry script when its bytes or mode differ from
  what kae would write, so nothing placed there by another user or an earlier
  version runs in the child's place. The entry and the variables kae sets beside
  it carry paths and a process identity only: the login directory, the real
  `claude`, which the entry starts only when it is not the entry itself, and the
  run's process (its pid and, where kae can read it, its start time). Every other
  kae command removes them, and the entry directory from its `PATH`, when it
  starts, so a `claude` kae starts or checks on its own never carries an outer
  run's login. While the outer run is still running, kae hands them back to a child
  that does not point claude at a login of its own (the child of a run, a
  terminal-local Codex executor, the editor of `kae edit`). It
  never hands them to a Codex app server it shares between terminals, which would
  carry one run's login into other terminals' sessions.

### Resume record lookup

[Headless resume](CLI.md#reopen-in-this-terminal-or-send-one-new-turn) shares the conversation
with the destination. Protect the configuration as a grant and review it before reusing
account names. A saved creator identity must resolve to a unique registered name and the
destination must be known. A directed grant does not approve Claude account moves or a
Codex fork. The interactive exit prompt authorizes one reopening and writes no headless grant.
In the [managed form](CLI.md#managed-headless-resume), an allowlist binds the
explicit child command to the checked UUID and selected tool. Kae rechecks the
shared record and grant under launch leases. Both Claude headless forms hold
one lease per conversation across accounts for their full run. A caller must
confirm that any earlier process outside those forms has stopped before
starting the headless turn.

`kae run --resume --dry-run --json` reports whether the destination's saved
history holds a record of the requested conversation ([CLI.md](CLI.md)
§ Resume a conversation under another account). This read surface was
[approved](ROADMAP.md#approval--external-conversation-resume-2026-12-10)
on 2026-12-10 and is limited to path existence, except for Claude's `account_choice` and
Codex's `action` below:

- The conversation ID must be a UUID before it forms a path. Codex IDs are
  lowercased.
- The history is the one the shared-config launch would read, chosen by the
  launch's own rule for the item (`projects` for Claude, `sessions` for
  Codex): a local copy in the account's shared-config home stays and is read
  (`account`), except that a Codex launch moves it to the shared history (`shared`, and the
  record counts from either place) and a Codex placeholder ([ADAPTERS.md](ADAPTERS.md) § Codex
  shared-config launch) counts as missing; a denied item (`shared_denylist_extra`) leaves no history,
  because the launch removes an earlier link; otherwise the launch links the
  real tool home's history (`shared`), creating it empty when it is missing.
  A Claude source inside kae's data is never linked, so the account's own home
  is written (`account`). Codex refuses a link that
  points anywhere but the shared source, and a shared history that is not a
  directory, which give `unknown`.
- Choosing it reads kae's own Claude login selector under the account's home,
  takes one `Lstat` of the item there (and a `Readlink` of a Codex link, or the
  entry names of a Codex directory),
  and resolves the real tool home and its item. The preview creates no
  directory and takes no lock.
- Claude: one `Lstat` of `projects/<project>/<session-uuid>.jsonl`, where
  `<project>` is the current directory's project name (CLI.md § kae ls
  Semantics) or a valid `CLAUDE_CODE_PROJECT_DIR_NAME`, as the shared-config
  launch uses. A Claude `absent` covers that project only; `claude --resume`
  can still open a unique match in another project directory.
- Codex: one `Stat` of `sessions`, then directory entries below it down to
  the `<year>/<month>/<day>` directories, whose names must be digits, newest
  first. It matches the file name `rollout-<time>-<thread-uuid>.jsonl`, also with `.zst`, follows no
  symlink below `sessions`, stops after 100,000 entries and opens no file.
  Archived threads are not looked for.
- A record that is not a regular file gives `unknown` for both tools.
- Claude's `account_choice`
  ([approved](ROADMAP.md#approval--claude-conversation-account-binding-2026-12-14)
  on 2026-12-14) reads more than existence, and only when the record is
  `present`: the owner line of that transcript, the saved identity of the target
  account, the real home's and the account's private `.claude.json` with its
  inheritance record, and the saved identity of every registered Claude account
  when the resume may stop. The owner line is read within the limits of § Claude
  conversation owner and account-move approvals. The configurations are read as
  the launch reads them to inherit settings: at most 32 MiB each, following a
  symbolic link of the real home's file but not of the private one, and refusing
  a link into kae's data. To decide whether to name the approval command, the
  real home's file is also read as the approvals writer reads it. The answer
  reports account labels, whether the pair
  crosses organizations and the approval command. The launch of the short form
  `kae run --resume <uuid> claude <account>` makes the same reads before it
  starts, to decide whether to stop ([CLI.md](CLI.md) § Resume a conversation
  under another account); an approval it writes after the question is the write
  of `kae approve claude` for that one pair.
- Codex's `action` reads more too, and only when a record is found: the creator in the first
  line of that file (§ Codex conversation list) and the account's saved login, for the comparison of
  § Codex conversation list. The preview prints `resume` or `copy`. The launch of
  `kae run --resume <uuid> codex <account>` reads the same two before it starts Codex, to decide
  whether to continue in a copy; it takes the login from the home that Codex starts on.
- Record contents, other file names and paths are never printed. A failed or
  incomplete check gives `unknown` and does not fail the preview.

### Codex conversation list

`kae resume codex` ([CLI.md](CLI.md) § kae resume Semantics) reads the following:

- Codex gives the list: `codex app-server` on the index home, which has no login, answers
  `thread/list` from its database alone. kae opens no database.
- For a conversation without a name in that list, kae looks in `session_index.jsonl` of the shared
  home, where Codex keeps the names of its older conversations. It reads that file only then, and
  takes the IDs and names from it.
- From each listed file, kae reads the start: the first line, at most 1 MiB, of a regular file whose
  name has the ID of that conversation. It takes `creator_user_id` and `creator_account_id` from it
  and drops the rest. A compressed file is unpacked in memory, up to the same limit.
- It compares them with the user and workspace of each saved codex login, and of the login that
  Codex in this shell has. Only the registered names leave that comparison.
- The names and folders of conversations go to the terminal or to stdout alone, never to a log,
  a cache or kae's state. In a name, control characters, line breaks and characters that change the
  direction of text are taken out before; in a folder, a `?` takes the place of each.
- When Codex does not give the list, kae says only whether it ran out of time, gave an answer that
  kae does not know or none. What Codex wrote is not in the message.
- `codex features list` runs with the environment of the `codex` to be started, and kae reads one
  line of its output. In a preview it runs on an empty temporary home without a login, which kae
  removes.

## External Tools

| Tool | Use | Trust boundary |
|------|-----|----------------|
| `security` (macOS) | keychain read/write | output of `-w` is secret |
| `secret-tool` (Linux) | libsecret read/write | stdin used for store; output of lookup is secret |
| upstream CLIs | detection, official login flows and `kae run` child execution | inherited stdio and command-specific store/environment; `run --env` exposes selected secrets to the child |
| `codex app-server daemon restart` | restart codex's managed daemon after a switch changed the account it holds | argv and environment from the adapter; `CODEX_HOME` set to the switched home, never inherited; no credential in argv or environment (§ Resident processes) |
| `codex app-server daemon version` | `doctor resident_drift`: read the managed daemon's reported status and socket path; enabled by default (§ Subprocesses, `resident_drift`) | `CODEX_HOME` set to the real home, never inherited; 5 s deadline; only `status` and `socketPath` are read from its output, and neither is printed (§ Resident processes) |
| `lsof` (macOS) | count the codex terminals a switch leaves: the open file paths and the working directory of at most 64 processes named `codex` | `/usr/sbin/lsof` with PIDs only in argv; two-second deadline and 1 MiB of output; the paths hold thread IDs and project directories, stay in memory and are never printed (§ Process list) |
| `osascript` (macOS) | ask whether the ChatGPT app is running, and which copies; bring one to the front; quit it with consent | fixed script per allowlisted bundle id. A second fixed script lists the process IDs of the copies of the app that run (`NSRunningApplication`), read by `kae app open` and `kae app list`; any other answer means kae cannot tell. A third brings one copy, named by process ID, to the front for `kae app open codex` and prints whether macOS then names it as the frontmost app. For the first, with exit 0, stdout `true` means running, and `false` or `absent` (the app is not installed) not running; anything else means kae cannot tell, and it then acts on nothing; stderr is localized, so the only things read from it are the Apple Events error numbers `-1743` (automation not permitted) and `-1712` (the quit request timed out; kae keeps waiting) (§ Resident processes) |
| `open -b` (macOS) | relaunch the ChatGPT app after its quit was observed; open it for `kae app open`, with `-n` for another copy | allowlisted bundle id only, through `runner.Launch`; for an app home, `--env` and `--args` carry its two paths and the revocation address, no credential (§ Resident processes) |
