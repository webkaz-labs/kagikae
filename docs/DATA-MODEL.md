# Data Model

Config schema, on-disk layout, state, backups, secret references, and status
vocabulary for `kae`.

Persistent files have no JSON Schema: `TestPersistentKeySets` pins the key set
of the Go type behind state, the usage caches, quota history, the relogin watch
retries, the Claude Keychain access record, the installation receipt, backup and
preservation metadata and the TOML config, account and env files as
`internal/cmd/testdata/persistent-keys.golden`, and the statusline session
records and `usage-exact.json` as
`internal/adapter/claude/testdata/persistent-keys.golden`, and the Codex
connection record as `internal/runner/testdata/persistent-keys.golden`. Each key records its
kind after following pointers, with a list's or map's element kind, so a renamed,
removed or retyped key shows in review; a type that encodes itself is recorded
as `custom`, without its contents.

The optional `queue_ready` flag on a Codex connection records whether the
relay has established the controlling terminal's executor for queued turns.
An absent flag gives no evidence of readiness. The
[connection status](CLI.md#codex-connection-status) report checks the live
server and directories before returning queue paths.

## Directory Layout (XDG)

`kagikae` itself is XDG-compliant on every platform, including macOS:

| Purpose | Path |
|---------|------|
| config | `${XDG_CONFIG_HOME:-~/.config}/kagikae/config.toml` |
| account snapshots (metadata) | `${XDG_DATA_HOME:-~/.local/share}/kagikae/accounts/<tool>/<account>/account.toml` |
| env profiles (metadata) | `${XDG_DATA_HOME:-~/.local/share}/kagikae/env/<tool>/<account>/env.toml` |
| companion generated files | `${XDG_DATA_HOME:-~/.local/share}/kagikae/companion/<profile>/<id>/config` (git-config kind only; token and config-dir kinds generate no file) |
| bound-directory record | `${XDG_DATA_HOME:-~/.local/share}/kagikae/isolation/<pin-id>/dir` (the absolute path `<pin-id>` hashes, written by `kae pin`) |
| per-dir store links | `<bound directory>/.config/<tool>` — a symlink to the store that tool's isolation variable is pointed at (`isolation/<pin-id>/…`, the store of the binding's mode), written by `kae pin` and removed by `kae unpin`. A pointer, not a copy: the store is never moved into the working tree. `kae pin --no-link` leaves none and removes kae's. See [CLI.md](CLI.md) § kae pin and mise init Semantics, and [SECURITY.md](SECURITY.md) § Store links in a bound directory for what following one reaches |
| per-dir ignore rules | `$GIT_COMMON_DIR/info/exclude` of the bound directory's repository — entries anchored at the repository root naming `.config/mise/conf.d/kagikae.toml` and each store link above. Both halves come from `git rev-parse`, never from an assumed layout, and nothing is written outside a repository. **Not** a tracked `./.gitignore`: one entry here covers the main checkout and every linked worktree, and leaves no working tree dirty. See [CLI.md](CLI.md) § kae pin |
| per-dir shared (`pin -s`) homes | `${XDG_DATA_HOME:-~/.local/share}/kagikae/isolation/<pin-id>/<tool>/shared/` |
| per-dir isolated (`pin -i`) config dirs | `${XDG_DATA_HOME:-~/.local/share}/kagikae/isolation/<pin-id>/<tool>/isolated/<account>/config/` |
| per-dir tree (`pin -t`) stores | `${XDG_DATA_HOME:-~/.local/share}/kagikae/isolation/<pin-id>/<tool>/tree/` (`0700`) — one store for the bound directory's tree, whichever account it runs; claude only. See [ADAPTERS.md](ADAPTERS.md) § Per-directory tree bind (`kae pin -t`) |
| per-account credential stores | `${XDG_DATA_HOME:-~/.local/share}/kagikae/credstore/<tool>/<account>/` — the directory a bind points the tool's **credential** variable at (claude's `CLAUDE_SECURESTORAGE_CONFIG_DIR`) unless it uses the account's [managed login](ADAPTERS.md#managed-login-source), so every directory bound to one account reads one credential while keeping its own sessions. Deliberately outside `isolation/`: nothing here is a tool home, and the classifier that reads that tree by path would treat it as a tool home (or misclassify it, when the account name happens to be a mode segment). On a keychain platform the directory itself is empty — its *name* is what the item's service hashes from. Only claude has such a variable; every other tool's credential stays in its store. See [ADAPTERS.md](ADAPTERS.md) § Per-account credential store |
| global-isolated (`use -i` / `run -i`) homes | `${XDG_DATA_HOME:-~/.local/share}/kagikae/isolation/global/<tool>/<account>/` (a kae-owned mise fragment points `CLAUDE_CONFIG_DIR` / `CODEX_HOME` here; the real `~/.<tool>` is never touched) |
| ChatGPT app homes | `${XDG_DATA_HOME:-~/.local/share}/kagikae/apps/codex/<id>/` (`0700`) — one per codex account that `kae app open` started the ChatGPT app for; see § ChatGPT app homes |
| further Codex homes | `${XDG_DATA_HOME:-~/.local/share}/kagikae/apps/codex-run/<account>/` (`0700`) — the `CODEX_HOME` of every `kae run codex` that runs on a login copy of the account. `auth.json` is the copy; the settings, conversations and writer locks are links to what a direct launch of the account reads. `apps/codex-run-split/<account>/` takes its place while the account has `.shared-run-split`. See [ADAPTERS.md](ADAPTERS.md) § Codex shared-config launch |
| Codex index home | `${XDG_DATA_HOME:-~/.local/share}/kagikae/apps/codex-index/` (`0700`) — a Codex home without a login, on which kae has Codex enter conversations into the shared databases. It holds links to the shared conversations and stays, because Codex recorded those conversations by their path in it. `unindexed.json` (`0600`) is there while some are still to enter; its fields are below. See [ADAPTERS.md](ADAPTERS.md) § Codex conversations |
| Codex home kept apart | `isolation/global/codex/<account>/.shared-run-split/` under the data directory. The account's shared-config home, with its login, after its conversations were shared and the configuration keeps them apart. While it exists it is the one in use wherever these documents say `.shared-run`, and `.shared-run/` has only the links `sessions` and `archived_sessions`. `earlier-databases/` in it, and in an app home that was split the same way, has the `state_*.sqlite` files from before; a further split adds `earlier-databases-2/`. See [ADAPTERS.md](ADAPTERS.md) § Codex conversations |
| Codex database mark | `.kae-shared-databases` in the `.shared-run/` of an account and in the home of its login copies. An empty file: kae noted the conversations of the home's own database for the shared list. See [ADAPTERS.md](ADAPTERS.md) § Codex conversations |
| Codex placeholder | `isolation/global/codex/<account>/.shared-run/<item>/.kae-placeholder` under the data directory. An empty file that marks a directory kae made for a Codex on a login copy and nothing uses yet. See [ADAPTERS.md](ADAPTERS.md) § Codex shared-config launch. |
| Codex shared-config source | `isolation/global/codex/<account>/.shared-run/.kae-shared-source` under the data directory. This private file holds the resolved absolute source path as text. A fresh launch records it after validating the shared links. See [Codex shared-config relogin](CLI.md#codex-shared-config-relogin) for earlier stores. |
| Codex queue directories | `.kae-app-server-queue` (`0600`) in the account's managed Codex home. A fresh terminal-local App Server launch can record a fingerprint followed by a newline and the absolute SQLite directory path. The fingerprint binds the server generation to the paths, resolved paths, devices and inodes of the managed home and SQLite directory for [connection status](CLI.md#codex-connection-status). |
| claude run entry | `run-entry/claude` under the data directory (directory and script `0700`; the directory holds only `claude`). A claude `kae run -s` writes it when its bytes differ and puts the directory first on its child's `PATH`; the script calls `kae __claude-run-entry`. See [CLI.md](CLI.md) § kae run Semantics. |
| selected Claude shared-config login | `isolation/global/claude/<account>/.shared-run/.native-login/` under the data directory. The private `active` file names the selected `store-<id>` directory. Each directory has its own Claude credential namespace. An empty `moving-store-<id>` file marks a directory whose login moves into the selected one and that the next relogin removes ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md#moving-an-approved-login-into-a-signed-out-one)). See [Claude shared-config relogin](CLI.md#claude-shared-config-relogin). |
| observed Claude shared-config login deadline | Private `login-deadline.json` beside the selected Claude store's `active` file. It holds the official date or null, observation time and local binding digest. See [Claude shared-config relogin](CLI.md#claude-shared-config-relogin). |
| observed ordinary Claude login deadline | Private `ordinary-login-deadline.json` in the registered account directory. It holds the stored date or null, observation time and a local binding to the verified Keychain item revision. The date is the sign-in's upper bound, not evidence that the login still works. See [Automatic login maintenance](CLI.md#automatic-login-maintenance). |
| Claude login revisions | Private `claude-login-revisions.json` in the data directory: when each managed Claude login item last changed, recorded when kae publishes its deadline, without any credential value. See § Claude login revisions |
| file-backend secrets (opt-in) | `${XDG_DATA_HOME:-~/.local/share}/kagikae/secrets/...` |
| state | `${XDG_STATE_HOME:-~/.local/state}/kagikae/state.json` |
| last change of the Codex login | state directory `codex-login-change.json`; see § Codex login change |
| scheduled Codex renewal retries | state directory `relogin-watch-retry.json` |
| scheduled Claude renewal cursor | canonical data directory `claude-renewal-cursor` |
| automatic job check records | state directory `relogin-automatic-claude.json` and `relogin-automatic-codex.json`, with the adjacent `relogin-automatic-checks.lock` |
| quota history | `${XDG_STATE_HOME:-~/.local/state}/kagikae/quota/history.json` — usage statistics only; see § Quota history |
| managed Codex quota display cache | state directory `managed-codex-usage.json` |
| Claude statusline session records | state directory `claude-sessions.json`, with the adjacent `claude-sessions.json.lock`; see § State |
| direct installation receipt | state directory `installations/<path-sha256>.json`; previous records under `installations/history/<path-sha256>/<record-sha256>.json` |
| preservation records (metadata) | `${XDG_STATE_HOME:-~/.local/state}/kagikae/preservations/<id>.json` |
| backups (metadata) | `${XDG_STATE_HOME:-~/.local/state}/kagikae/backups/<id>.json` |
| locks | `${XDG_RUNTIME_DIR}/kagikae/locks/` (per-tool `<tool>.lock`, isolation lifecycle `isolation-<tool>.lock`, per app home `codex-app-<account>.lock`, per further Codex home `codex-run-setup-<account>.lock` and `codex-run-clients-<account>.lock`, plus state and pin locks), falling back to `${XDG_STATE_HOME:-~/.local/state}/kagikae/locks/` when `XDG_RUNTIME_DIR` is unset. The config lock is adjacent to the config file, `config.toml.lock` by default. |
| completion script (`completion --install`, default) | bash: `${XDG_DATA_HOME:-~/.local/share}/bash-completion/completions/kae`; zsh: the first existing user `fpath` dir (`${XDG_CONFIG_HOME:-~/.config}/zsh/completions`, `~/.zsh/completions`, `~/.zfunc`), else `${XDG_DATA_HOME:-~/.local/share}/zsh/site-functions/_kae`; fish: `${XDG_CONFIG_HOME:-~/.config}/fish/completions/kae.fish` (the dynamic script; calls `kae __complete` at completion time; the completion alone, without the kae shell function) |
| completion mise hook (`completion --install`, opt-in) | `$MISE_CONFIG_DIR/conf.d/kagikae.toml`, else `${XDG_CONFIG_HOME:-~/.config}/mise/conf.d/kagikae.toml`; shared with global isolated settings |
| completion migration intent | state directory `mise-completion-migration.json`: source/destination paths and selected shell, removed after successful migration; no config content or credential payload |

`unindexed.json` of the Codex index home has `schema_version` `1` and:

- `threads`: the name of each conversation still to enter, or `""`, by its ID
- `homes`: the paths of homes whose database has more of them
- `pages`: by such a path, how far kae read that database: `cursor`, and `archived` for the archived
  ones. Without it, or when it is damaged, kae reads from the start
- `tries`: failures by ID or path
- `failures`: launches in a row that got no further, and `retry_at`, the end of the wait after them

Directories holding metadata or secrets are created `0700`; secret and
metadata files are written `0600`. Windows paths are defined in the design
but Windows release support remains deferred; see [ROADMAP.md](ROADMAP.md).

The scheduled renewal retry file is an atomically published, private
JSON object with `schema_version` and an `attempted_at` map from registered
Codex labels to UTC timestamps. Its size is capped at 64 KiB. Expired entries
have no effect and are pruned on the next write. If the clock moves back
before a recorded attempt, the next scheduled reservation rebases the
future timestamp to the current time. A missing file starts with an empty
history. Unsafe, malformed and unsupported records are kept for inspection
and suspend scheduled attempts. Manual login uses separate state.

The scheduled Claude cursor contains the last dispatched account name.
The scheduler writes it privately before dispatch under an adjacent lock.
Each pass starts with the first name after that label in the current
inventory and wraps when needed, including when the previous account was removed.

Each automatic job keeps its last result per account in its tool's check
record, a private, atomically published JSON object capped at 64 KiB. It has
`schema_version`, an `accounts` array and, while the job waits for its tool, a
`job_stopped_reason` with `job_stopped_at`. After kae tried to start a stopped job again it has
`job_resumed_at`, `job_resume_tries` counts the tries in a row that no completed pass
followed, and `job_resume_failed` is true when the last one did not start it. An account row has `account`,
`checked_at`, `result` and the optional `reason` and `login_expires_at`;
[Automatic login maintenance](CLI.md#automatic-login-maintenance) defines the
values. The Claude record can also have `claude_failures`: by account, the failed `checks` and the
failed `renewals` that count towards a lasting failure, each with the last `reason`, the times of the
`first` and the `last` one and their `count`. A status report has `failing_since` instead, for a
lasting failure only. A completed pass replaces the rows of the accounts it checked, drops the
rows of accounts no longer registered and clears the stop, so the record does
not grow beyond the registered accounts. The record holds account names, tokens
and times only: no credential, email address or path. A missing or invalid
record shows no checks; the next pass starts it again.

## Installation receipts

`internal/installation.Receipt` owns schema version 1. The record contains the
canonical absolute `destination`, `source` (`release` or `local_build`), `version`,
executable `sha256`, `os`, `arch`, `status`, and the parent directory's
`parent_device`/`parent_inode`. Its filename is SHA-256 of the destination bytes.
Records are owner-only regular files (0600) in private directories (0700).

`installing` precedes replacement and `active` follows successful receipt
finalization. Removal writes `removing` before unlink and `removed` afterward.
A supported reinstall retains the preceding record in content-addressed history,
including a removed or interrupted record. Multiple destinations have independent
records; changing the state root does not rediscover receipts in another root.
These records are bookkeeping, not authenticated provenance or deletion consent.

An `installing` record for `__install --expected-sha256` also carries
`replaced_sha256` when the prior record owns the executable being replaced.
It stores that executable's digest. Finalizing to `active` removes it, and
`Load` refuses it on any other status. A present `replaced_sha256` must be a
lowercase 64-hex digest; `""` and `null` are refused. `Load` matches member
names exactly and refuses unknown or duplicate members, so no field can be
given under another letter case.

`kae __install --expected-sha256 HEX` is a stable placement through the same
transaction. Under the installation lock it replaces only an absent
destination or a kae binary the current record owns for the same destination
and parent directory: an `active` record for its digest, or an `installing`
record with a matching `replaced_sha256` for an interrupted replacement.
Matching only the pending new digest does not prove who published the file.
History records are not ownership. The
staged bytes must match the digest the caller has already authenticated.
Invalid inputs are refused before changing the executable, receipt or history.
A stable placement holds the destination directory open for locking, checks and
publishing, so it needs read and search access to that directory. Plain
`__install` and removal also work through the path of a directory that grants
only write and search. A stable placement into a previously empty destination
uses no-replace publication. A collision or parent change during publication
can leave an `installing` record. Writers updating an existing executable must
respect the installation lock. Go install and removal open the state directory
once and keep the record lock, reads and writes in that directory, so replacing
its path mid-operation cannot split them. The record lock is an advisory lock on
the state directory itself and adds no file there. On one host, install and
removal transactions under the same state root run one at a time. The
installation lock also excludes earlier releases sharing a destination.
A retry of the active digest, version and source over a verified owned file
with mode 0755 leaves the executable, record and history unchanged. A verified
owned file with another accepted mode is republished with mode 0755. When the
file matches only the pending new digest, or an
interrupted record owns neither digest, plain `__install` is the explicit
recovery: it replaces the owned file. Plain `__install` keeps replacing any
owned regular file.

## Config Schema

`config.toml`, created by `kae init`:

```toml
version = 1
default_profile = "side"   # optional
# Optional private Claude pin policy (see CLI.md, kae pin-plugins).
# pin_plugins_revision = 0  # maintained by kae on each save (0..9007199254740991)
# pin_plugins_mode = "ask"   # off (default), ask, auto
# pin_plugin = "orch-hooks@dotfiles"   # required for ask and auto

[security]
secret_backend = "auto"        # auto | keychain | libsecret | file
backup_keep = 30               # backups retained per pruning pass
preservation_max_bytes = 10485760 # logical preservation payload budget (10 MiB)

[tools.claude]
enabled = true
# Force the file-patch credential driver (.credentials.json under
# CLAUDE_CONFIG_DIR) even on macOS — the persisted, explicit opt-in
# counterpart to the KAE_CLAUDE_DRIVER=file env var (claude only; the env var
# takes precedence). Only "file" is accepted. Persisting it breaks a real macOS
# login (live claude reads the keychain), so it is for smoke/container use:
# driver = "file"

[tools.codex]
enabled = true
# headless_resume = "same"  # same | explicit | allowed, also under tools.claude
# headless_pairs = ["main>side"]  # recorded creator to destination, no wildcards
# headless_thread = "<uuid>"  # required with explicit, omit with allowed
# terminal_local = "auto"  # auto | always | never
# terminal_local_env = ["APP_TAB_ID"]  # additional names scoped to the terminal executor

[tools.agy]
enabled = true

[tools.opencode]
enabled = true

[tools.cursor]
enabled = true

[tools.copilot]
enabled = true

# Per tool (any [tools.<tool>] section):
# Extra items to exclude from per-directory shared-bind symlinking
# (kae pin -s), on top of the built-in denylist
# (claude: .credentials.json; codex: auth.json). Bare file names only;
# the built-in auth artifacts are refused to prevent misconfiguration:
# shared_denylist_extra = ["custom-session.json"]
# Items to share (symlink) from the real home into the per-directory
# isolated-bind config dir (kae pin -i) and tree store (kae pin -t).
# Default is empty (full isolation).
# Bare file names only; credential files
# (.credentials.json, auth.json) are refused at config load:
# isolated_shared_items = ["settings.json", "CLAUDE.md"]

[profiles.main]
label = "Main"

[profiles.main.accounts]
claude = "main"
codex = "main"

[profiles.side]
label = "Side"

[profiles.side.accounts]
claude = "side"
codex = "side"

# Optional: bind companion-tool auth (git/gh/cloud CLIs) to this profile so an
# agent and the tools it shells out to act under the same account. Managed with
# `kae companion add|rm|list`; delivered per-directory by `kae pin`. See
# docs/ADAPTERS-COMPANION.md.
[profiles.main.companions]
git.email = "you@example.com"     # non-secret knobs are stored inline
git.name = "Your Name"
gh.GH_TOKEN = ""                  # token marker: the value lives in the secret backend
gh.expected_login = "main"        # recorded at add time; the login the token must resolve to
kubectl.KUBECONFIG = "~/.kube/main-config"  # config-dir path (non-secret)
```

References to removed tools (e.g. `gemini`) load with a warning and are ignored.

**Renamed and removed per-tool keys:** The old per-tool keys
`bond_denylist_extra`, `pin_shared_items`, `overlay_extra_shared`,
`overlay_mode_enabled`, and `home_mode_enabled` are not accepted. Config load
errors naming the replacement:

| Old key | Replacement |
|---------|-------------|
| `bond_denylist_extra` | `shared_denylist_extra` |
| `pin_shared_items` | `isolated_shared_items` |
| `overlay_extra_shared` | *(removed — overlay mode gone; use `kae pin -s|-i`)* |
| `overlay_mode_enabled` | *(removed — overlay mode gone)* |
| `home_mode_enabled` | *(removed — home mode gone; use `kae use -i` / `kae pin -i`)* |

The surviving per-tool keys are: `enabled`, `shared_denylist_extra`,
`isolated_shared_items`, `driver` (claude only).

Precedence: defaults, then config file, then environment overrides
(secrets/CI only), then CLI flags. Unknown keys usually produce a warning.
Unknown keys under `[browser]` and the removed or renamed keys above cause
a config error. A `version` greater than the supported schema also causes
an error (`invalid_config`).

A profile may omit tools; `switch all <profile>` switches only the tools the
profile maps and reports the others as `skipped`.

`[profiles.<name>.companions]` is an additive table (schema 1; older kae
tolerates it as an unknown key) mapping a companion id (`git`, `gh`,
`cloudflare`, `kubectl`) to its knob values. Non-secret knobs (git identity
fields, config-dir paths) hold their value inline; a token knob holds an empty
string marker and its value lives in the secret backend. A token companion may
also carry a reserved non-secret `expected_login` knob: kae records it at
`kae companion add` time (from the token's live login, via the companion's login
probe) and `doctor`'s `companion_token_drift` check compares the live login
against it. It is not user-settable. Companion ids and knob names are validated;
a value may not contain a newline or NUL. The switched/preserved contract per
companion is [ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md).

### Automatic login maintenance preference

The top-level `automatic_login_maintenance` setting is absent until the
first choice. `true` permits the background watch and `false` turns it off.
The menu-bar app and CLI use the same configuration. Use
[automatic login maintenance](CLI.md#automatic-login-maintenance) to manage
the setting and the macOS user job.

The top-level `claude_ordinary_login_observation` boolean authorizes the
existing Claude job to check the ordinary global login for deadline reminders.
Explicit Claude enablement records the choice. Disable clears it. A missing
value limits the job to managed logins.

The top-level `claude_automatic_login_maintenance` boolean stores Claude's
own choice. Absence means the user has yet to choose, `true` permits
scheduled Claude passes when the route is available, and `false` revokes
that permission. The existing `automatic_login_maintenance` setting applies
to Codex alone. A saved choice and a registered job are separate state.

### Chrome profiles for account login

Use [dedicated Chrome profile setup](CLI.md#set-up-a-dedicated-chrome-profile)
on macOS to create a separate browser data directory for a registered account.
A private `chrome-profile` file in the account's metadata directory binds an
opaque profile identifier to a digest of the saved identity. Chrome owns the
contents of its private `$XDG_DATA_HOME/kagikae/chrome/<id>/` directory.
Account removal or rename drops the selection and retains the browser files.
If the saved identity changes, the old selection cannot open. Setup can assign
a new profile.

Alternatively, add the following to `config.toml` to select an existing Chrome
profile for an account. An explicit mapping takes precedence over a dedicated
profile. Each alias can be shared across tool accounts.

```toml
[browser.profiles.work]
directory = "Profile 2"

[browser.accounts.claude]
main = "work"

[browser.accounts.codex]
side = "work"
```

Open `chrome://version` in the selected Chrome profile and use the final
component of its profile path for `directory`. Use `Default` or `Profile N`,
where `N` is a positive number of up to ten decimal digits without leading
zeros. Aliases and registered account names use the normal account-name
character set and exclude `.` and `..`. Browser
account tables accept `claude` and `codex`. Each mapping must reference a
defined alias. Use the exact spelling in the example for `browser`,
`profiles`, `directory`, and `accounts`. Unknown keys under `[browser]`
and invalid selections cause a config error. Update these mappings by hand when renaming or removing an
account. See [Targeted preview](CLI.md#targeted-preview) for the directory check
and [Claude Chrome profile](CLI.md#claude-chrome-profile) or
[Codex shared-config relogin](CLI.md#codex-shared-config-relogin)
for when a login uses the mapping.

## Account Snapshot Metadata

`accounts/<tool>/<account>/account.toml` holds metadata only — never secret
values:

```toml
version = 1
tool = "claude"
account = "main"
driver = "claude-keychain-patch"
identity = "you@example.com"  # optional: the raw detected login identity
captured_at = 2026-06-11T01:23:45Z
quota_lineage = [2026-06-01T08:00:00Z]  # optional: § Quota history

[artifacts.claude_ai_oauth]
kind = "keychain"              # json-pointer | file | keychain
# The recorded target is the name resolved at capture time, not a constant:
# claude namespaces its keychain service by the credential base dir, so a capture
# taken inside a bound directory records `Claude Code-credentials-<sha8>`
# (docs/ADAPTERS.md "Credential storage resolution"). Applying resolves the spec
# fresh from the adapter for the environment it is applying to; this field
# records what was read.
target = "Claude Code-credentials"
pointer = "/claudeAiOauth"
# No keychain *account* is recorded; see the keychain paragraph below.
secret_ref = "claude/main/claude_ai_oauth"

[artifacts.oauth_account]
kind = "json-pointer"
target = "~/.claude.json"
pointer = "/oauthAccount"
secret_ref = "claude/main/oauth_account"
```

A `[claude_store_harvest]` table an earlier kae wrote is ignored and dropped at the
next save ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking the switch target's account store).

`tool` names the `<tool>` directory the file sits in. Reading a file whose `tool`
is empty or names another tool is an error, as for a file that does not parse.
An inventory command (`kae ls`, `kae status`) fails with that file named; a
best-effort reader, such as a freshness or statusline check, treats the account
as absent.

`[artifacts.oauth_account]` (claude only) is claude's identity cache, not a
credential — it is switched so the UI and `kae add` report the applied account
([ADAPTERS.md](ADAPTERS.md)). It is the one artifact the adapter declares
**identity-only**: a snapshot captured before it existed simply has no such
table, and applying that snapshot removes `/oauthAccount` live instead of
refusing the switch. That property is not recorded here — it is policy, read from
today's adapter, so an old snapshot cannot pin a decision kae has since changed.
Its payload is identity metadata (email, account/org uuid, plan fields), stored
in the secret backend like every other artifact payload so no code path
special-cases it; it is PII and is never printed, exactly like `identity` below.

`identity` (optional) is the raw login identity detected at capture
(an email or account id), separate from the sanitized account `account` name —
it disambiguates accounts whose identities sanitize to the same name. It is PII
but **not** a secret (plaintext metadata, exactly like the account name; never a
token). Every tool exposes an identity (agy reads the active Google account
from `~/.gemini/google_accounts.json`); it is best-effort:
blank for a detection failure and for any snapshot captured before its tool
gained identity. For a snapshot without an identity record `kae add` also compares it with
the live login, when both are email addresses ([CLI.md](CLI.md) § kae add Semantics).
Auto-detection is not always possible — on current Antigravity
agy's account is resolved server-side from an opaque token and never written to
disk (docs/ADAPTERS.md) — so it is settable explicitly: `kae add
--identity <value>` at capture, or `kae account set-identity <tool> <account>
<value>` to backfill without re-capturing the credential. `kae ls` /
`kae accounts` / `kae status` show it in an additive `identity` field in `--json`
(`omitempty`, `schema_version` still `1`) and, with `--full`, in an `Identity`
column; the default tables leave that column out ([CLI.md](CLI.md) § Output Rules).

A `keychain` artifact records no **account** — which item of the service the
payload came from (claude `$USER` or, without it, the macOS user name, cursor
`cursor-user`, codex keyring's
`cli|<16 hex of sha256(CODEX_HOME)>`). Where a keychain item lives is the adapter's
answer for the environment being *written*, while a snapshot can only hold the
answer for the environment it was captured in, and applying the recorded one would
make a snapshot taken under one `CODEX_HOME` write the item of another. A **backup** record is the opposite case and does carry the
account (§ Backups): a restore addresses the item it captured, by identity.

`kind` semantics:

| Kind | Capture | Apply |
|------|---------|-------|
| `json-pointer` | read pointer value from JSON file | patch pointer in JSON file atomically, preserving all other keys |
| `file` | read whole file | atomic replace, mode `0600` |
| `keychain` | read whole item payload verbatim (pointer guards the shape; an empty pointer marks an opaque non-JSON payload, e.g. a raw token, guarded as non-empty **and single-line**) | write captured bytes back verbatim via `security -U`; absent value deletes the item. An item identified by service **and** account (`KeychainMatchAccount`) scopes read/write/delete to that account (`-a`) so a sibling item is never touched — used where the service holds more than one legitimate item: shared with another tool (agy's `gemini`/`antigravity`) or one item per tool home (codex's `Codex Auth`, account derived from `CODEX_HOME`). No path deletes by service name alone before writing: that would delete another codex home's login |

A snapshot is rewritten by `kae add`, `run -s`'s post-child recapture,
`kae use`/bare `use`'s switch-away recapture of the currently-active
account when its live credential diverges from the snapshot — which
declines a live credential the snapshot itself supersedes (for codex, an older login of the
same owner), so a copy an earlier
rollback put back cannot be laundered over the newer one, and both recaptures
decline one they cannot attribute to the account they would file it under — and
`kae use`'s **target recapture** of the switch target from a live login that is that
account's own and later ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Recapturing the
switch target's own live login), which writes the live `/oauthAccount` as the
identity and resets `captured_at`. Like both recaptures it records `quota_lineage` only
when § Quota history's identity proof holds. It
is also rewritten by the **harvest** performed before overwriting or deleting a store that holds a *newer*
copy of that account's credential — by every per-directory materializer, by the
superseded-credential sweep, and by the pin-level pass `kae pin` / `kae pin <tool>
<account>` run over *every* store of the directory first. That last one has a
property worth knowing before reading `kae ls`: it can rewrite the snapshot of an
account the **command did not name**, because the store it harvests belongs to
whichever account the binding being replaced bound there. The harvest rewrites the credential payload and
`captured_at` and nothing else — the identity it recorded is deliberately kept, the
same rule both recaptures follow — and it is claude-only, because
ordering two copies requires a measured rotation (docs/CLI.md § kae pin,
docs/ROADMAP.md). The snapshot's
credential expiry, refresh-token state, and explicit invalidation are read (never
stored separately) for the switch-time warnings, the `doctor` `credential_stale`
and `credential_expiring` checks, and the freshness column of `kae ls` /
`kae accounts` / `kae status`. `credential_superseded` reads the same bytes for a
different question — it *orders* this snapshot against the copies in bound
directories rather than measuring it against a deadline — which is why the two
cannot be one check: the field that answers "is it expired" is not the field that
moves when a copy is invalidated.

**"Never stored separately" is a rule, not an accident.** The obvious way to give
the listing commands a freshness column with no IO is to record the expiry in
`account.toml` at capture time, and it would even be accurate — a snapshot's bytes
only change when kae rewrites them. It is refused because it is a *second record of
the same fact*: a recapture path that forgot to refresh the copy would make
`kae ls` report a healthy account that is dead, and nothing would detect the
disagreement.
Reading the payload costs one secret-store read per account — what `kae doctor`
already does — and the reads are concurrent, so the wall clock is one read.

The per-tool reader is the adapter's
`Freshness(payload)` capability, built from the shared primitives in
`internal/freshness`: claude `claudeAiOauth.expiresAt` (Unix ms) +
`refreshToken` + `refreshTokenExpiresAt` (Unix ms), codex
`tokens.access_token`/`id_token` JWT `exp` + `refresh_token`, opencode `/openai`
`expires` (Unix ms) + `refresh`, cursor's opaque JWT `exp` (a refresh token exists
and is switched, but cursor-agent never redeems it — see docs/ADAPTERS.md).
copilot's `/lastLoggedInUser` and agy's encrypted blob carry no datable token
(no `Freshness` method), so they are never flagged.

A refresh token has its own expiry, and for claude that expiry is the **login's**
deadline rather than the token's own rolling window — the access token moves forward
on every refresh, this one is fixed when `/login` runs, and upstream warns ahead of it
(the threshold is version-dependent; see the claude row in
[VALIDATION.md](VALIDATION.md)). So "a refresh
token is present" is not "recoverable". Where the payload publishes a refresh expiry,
kae uses it; where it does not (codex, opencode), presence is all there is. claude also **tombstones** a credential whose
refresh failed (blank `accessToken`/`refreshToken`, `expiresAt: 0`): the adapter
reports that as invalid rather than as "no expiry recorded", which is what the
bytes literally say. Deciding which bytes mean that is per-tool knowledge and
lives in the adapter; `internal/freshness` stays a pure parser.

## Secret References

Secret payloads live in the secret backend, keyed by:

```text
service: kagikae
key:     <tool>/<account>/<artifact>          # account snapshots
key:     backup/<backup-id>/<tool>/<artifact> # backups
key:     preservation/<id>/payload            # original-store preservation
key:     prepared-login/<data-root-digest>/<account> # pending managed Codex approval
key:     prepared-login/<data-root-digest>/global/<account> # pending ordinary Codex approval
key:     env/<tool>/<account>/<VAR>           # env-profile variables
key:     companion/<profile>/<id>/<knob>      # companion token knobs
```

The account namespace is the **un-prefixed** one, so `secret.AccountKey` tells the
namespaces apart by the absence of a reserved first segment. The reserved
prefixes and account-key classification are defined together in `internal/secret`.
Two consequences: a tool id must never equal one of those prefixes
(`TestToolIDsDoNotCollideWithKeyNamespaces` guards it), and a new namespace must
be prefixed and registered there — a key parsed as `<tool>/<account>` by mistake
is reported as an orphaned account by `doctor`.

An account snapshot's `secret_ref` is derived metadata, not an authority for which
backend item an account lifecycle command may touch. `kae account rm` and
`kae account rename` recompute `<tool>/<account>/<artifact>` from the canonical command
arguments and artifact map key, and refuse the whole operation if any recorded value
differs. They repeat the check after locking and re-reading the snapshot so a concurrent
replacement cannot redirect a later backend operation.

Backends:

| Backend | Platform | Mechanism |
|---------|----------|-----------|
| `keychain` | macOS | `security` CLI generic passwords (via `Env.Proc`) |
| `libsecret` | Linux | `secret-tool` (via `Env.Proc`) |
| `file` | any (opt-in) | plaintext JSON under `data/secrets/`, file mode `0600` |

`auto` resolves to `keychain` on macOS, `libsecret` on Linux when
`secret-tool` is available, otherwise the command fails with exit code 9 and
guidance to either install libsecret tools or opt in to the file backend with
`secret_backend = "file"`.

## Preservation records

Preservation is independent of global backup history. Each record describes the
original store mapping and adapter-resolved credential locator, together with
creation order, payload size, digest and persistence state. For a bound-store
record, the directory identifies the binding. For Codex `shared-config`, the
directory identifies the managed account store. For a plaintext Claude credential
that a launch or a quota watch moved, the mode is `claude-plaintext`, the directory is the
credential base dir, the locator is the file and the account label is the name of
the account store that held it, or `-` for the real home. The account label records the
mapping. It does not establish ownership of the bytes. Secret references are derived
from the record ID; record metadata must not redirect reads or deletion to arbitrary
backend keys. Payloads use the configured secret backend.

`security.preservation_max_bytes` is a positive integer limiting the aggregate
credential payload bytes, including incomplete storage/deletion records until they
are reconciled. It does not include metadata, backend encoding or filesystem
allocation. Lowering the value below existing usage preserves existing records and
blocks new distinct copies. History keeps the latest three distinct copies per
credential locator and configured binding account, including sibling directories
that share them; [CLI.md](CLI.md) § kae preservation Semantics owns the
save-before-prune order, exact-copy reuse and protected-source refusal.

Record state tokens are `pending`, `ready` and `deleting`, defined by
`internal/constants`. They describe persistence, not credential validity. List JSON
uses `schema_version` and an always-present `preservations` array; each item reports
`id`, `created_at`, `tool`, `directory`, `bound_account`, `state`, `identity` and
`size_bytes`. `identity` is `unknown`, including when the binding account is known.
Mutation reports carry `schema_version`, `ok`, `dry_run` and `preservation_id`.

Global `backup_keep` and `kae rollback` do not consume these records. Their recovery
path is explicit original-store restore; no driver migration, global active-state
restore or identity-cache sweep is applied to them.

## State

`state.json`:

```json
{
  "schema_version": 1,
  "active_profile": "main",
  "active": {"claude": "main", "codex": "main"},
  "synced": {"claude": "main"},
  "updated_at": "2026-06-11T01:23:45Z"
}
```

Every write to this file is a read-modify-write under its own `state` lock,
because the per-tool locks do not cover it and switches on different tools run
concurrently — see [ARCHITECTURE.md](ARCHITECTURE.md) § Locking.

`active` records what kae last applied (or captured from a matching live
state); it is kae's belief, not upstream truth. `status` re-verifies
`auth_present` against the live state. `active_profile` is set by a
profile-wide `use` and cleared when a single-tool switch makes the active set
diverge from that profile's mapping. Bare `kae use` (no positional, idempotent
apply) decides its no-op by comparing the target profile against `active`
(belief only — external drift is neither verified nor repaired).

The optional `claude_plaintext_restored` maps the path of a plaintext Claude
credential to the time `kae preservation restore` put it back. A launch does not
move a listed path ([CLI.md](CLI.md) § kae run Semantics) and removes the entry
once it finds the path absent. A quota watch tick that moves files
([CLI.md](CLI.md) § Watch plaintext moves) reads and updates this entry and
`claude_plaintext_kept` the way a launch does.

The optional `claude_plaintext_kept` maps the path of a plaintext Claude
credential a launch left in place after the file passed its own conditions to
that file's identity (`device`, `inode`, `size`, `modified_at`), the outcome
(`newer`, `unconfirmed` or `failed`), the names of the registered accounts
whose newer login it holds (`accounts`) and when kae decided (`checked_at`).
While the file keeps that identity, a launch within an hour of `checked_at`
repeats the outcome instead of deciding again. A launch replaces the entry when it
decides again and removes it once it finds the path absent or moves the file.
An older kae that rewrites `state.json` drops both `claude_plaintext_restored`
and `claude_plaintext_kept`, so a file you put back may be moved again by the
next launch of a newer kae.

The optional `claude_renewal_rejections` keeps, per Claude account name, the
latest managed renewal the provider rejected: when kae saw it (`at`), the access
expiry and sign-in deadline read before the attempt (`access_expires_at`,
`login_ends_at` when known) and the registration's `identity_digest`. It holds
no token. Reports carry the same values without the digest. The optional
`binding` is a digest of the selected login it was seen on: the account's
selected generation and its selector publication, and that login's Keychain
item revision. A rejection the automatic Claude pass records from a signed-out
status has a zero `access_expires_at` and no `login_ends_at`. With
`from_status` `true` it rests on the status and the revision record: the pass reads the status again
on its next check of the account and withdraws the rejection when the same
item revision reports a signed-in login. Without `from_status` the pass read the
item itself emptied, which no later status changes. While the same login is selected and unchanged, listings show
it as rejected and the scheduled Claude pass treats it as due for browser
re-login; another selected generation or a rewritten item ends that. No
path or credential goes into the digest's record.

The optional `claude_signed_out_checks` keeps, per Claude account name, the automatic
pass's last read of the selected login's Keychain item: when (`at`), the `binding` it holds
for, as above, and `signed_out` when Claude Code had emptied the tokens or `unread` when
kae could not read the item. The pass reads one binding once, and an `unread` one again
after 24 hours. It holds no token. An older kae that rewrites `state.json` drops the map; the item is then read once
more. Until then the strict state reader for the quota sources of shared-config and managed
Codex logins in an older kae treats the file as unsafe.

The optional `claude_managed_bindings` maps each Claude binding that uses the
[managed login source](ADAPTERS.md#managed-login-source) to its record. The key
is `global` for the global isolated binding and the pin id for a bound
directory. A record has the Claude `account`, the `login_dir` its fragment
exports, and the bound `dir` for a directory. A directory record has
`bound_as` when the fragment still names an account's earlier name after
`kae account rename`. The global record applies only while `synced` names its
account. `kae account rename` moves the `account` of every record of the old
name to the new one and keeps `login_dir`. The key `real-home` records the
reference kae wrote into the real Claude home's user settings
([ADAPTERS.md](ADAPTERS.md#user-settings-reference)): `login_dir` is the value
written, empty after a restore of an absent entry, and `previous` the value it
replaced, both of which kae treats as its own. `previous_absent` is `true` when
that write replaced no entry; `previous` then names no value of kae's.

The optional `claude_login_places` maps a renamed Claude account to `from`, the
account name whose shared-run home still holds its managed login
([ADAPTERS.md](ADAPTERS.md#managed-login-source)). kae drops the entry when the
account's own login publishes a generation under its own name, when the
account is renamed back to `from`, and when the account is removed.

`state_version` is the state file's own version, separate from the report
`schema_version`. kae writes `3` while `claude_managed_bindings` holds the
`real-home` entry, which a kae that knows version `2` would take for a bound
directory, `2` while `claude_managed_bindings` or `claude_login_places`
holds another entry, and omits the field otherwise, which reads as `1`. Decoding refuses a
higher version, saying a newer kae wrote it, so no command drops records it
does not know; the strict readers of quota sources and managed renewal treat
such a file as unsafe. kae v0.25.0 and earlier do not know the field and read
the file anyway: one that rewrites `state.json` drops the records and the
version mark, and the bound directories' fragments still name the
generation. For the global binding, an older kae's write of `synced`
regenerates the fragment with the credential store line. Any other older-kae
state write leaves the fragment naming the generation, so the global fragment
no longer matches state: commands that require that match, such as
`kae use --auto`, `kae account rm`, `kae account rename` and the relogin
preview, refuse until the next write of `synced` regenerates the fragment.
An older kae also reads this field as an unknown member, and its Codex quota
reads that reject unknown state members stop as unsafe.

The optional `claude_shared_selection` records the time of the last Claude
shared selection and a scope identifier derived from its account and environment;
with no `CLAUDE_CONFIG_DIR` set, a credential directory that the real Claude user
settings name (or named before) counts as none, since an ordinary Claude carries it.
The statusline uses it for later direct launches. Its `temporary_runs` are the
intervals during which a claude `run -s` copied a login into the global login,
which it does where kae cannot enroll a managed login; on macOS it changes no
global login and adds none. An
ordinary Claude process launched or running during a recorded one cannot claim the
shared account. Linux uses the boot-time
clock and boot identifier for these comparisons. Account-owned statusline
windows are stored at `accounts/claude/<account>/usage-exact.json` with an
opaque owner tag tied to Claude's account and organization identity. A token
refresh leaves that identity unchanged. New captures keep a digest of the
identity with the account metadata, and older snapshots use the saved identity
artifact.

The optional `session_adoption` object holds one receipt per tool from the last
applied shared switch of Claude or Codex; the next switch of the tool replaces
it. Each receipt has `switched_at`, taken before the switch writes its first
credential store, and `account`, the target. A Claude receipt
lists at most 32 `sessions` the bridge saw in the 24 hours before the switch, each a `session_id` with that session's window
reset times before the switch. A Codex receipt has a `target_login` digest and
an optional `probe` with `at`, the daemon process `generation` and a
`login` digest, absent when the run recorded no probe. The switch writes the
receipt with its active selection; the post-switch check later adds the probe
only to that same receipt. A digest is a SHA-256 of
the account and user identifiers the adapter compares; no identifier, email or
credential is stored. [CLI.md](CLI.md) § Session adoption after a switch owns the
reading.

`claude-sessions.json` holds the statusline bridge's session records for the
real-home shared store. It is private, atomically replaced and limited to 32
sessions; the bridge drops the least recently seen session beyond that and any
session not seen for seven days. Each record has `session_id` (letters, digits,
`-` and `_`, at most 128 bytes), `five_hour_resets_at` and
`seven_day_resets_at` (Unix seconds, each optional), `changed_at` when this
value was first seen, an optional `previous` value with its own `changed_at`,
and `seen_at`. `seen_at` advances at most once a minute while the value is
unchanged. Malformed files are read as unavailable and replaced by the
next valid write. A path that is not a private regular file owned by the current
user is neither read nor replaced.

`usage-cache.json` sits in the same directory. It remembers subscription windows
per tool and account: `origin` (`local` or `remote`), the source path and mtime
of a local file, `observed_at`, the windows, and an optional `probed_at`: when a
usage request for the account last gave no reading, which holds the next request
back for ten minutes. A local Codex reading can also carry `recorded_at`, the
original quota event time, for display age and freshness after the rollout is
out of view. Source path and mtime still identify the file for ownership checks.
The remaining fields stay usable when the optional event time is missing or
invalid.
An outgoing Codex account can keep this source association alongside a newer
provider reading. Its provider windows carry the provider time. A Codex
provider entry can record `codex_five_hour_elapsed` when its response included a
five-hour window that had already reset at receipt. Launch advice uses the flag
to require a new observation. The flag leaves the acquisition cooldown intact.
New Codex failures also carry `probe_captured_at`, including
entries with no windows, to bind the attempt to the capture generation. Older
markers retain their original cooldown. An unrelated rollout append preserves
this cooldown. A provider response records
the account capture's `captured_at`. A response with this field must be from
the current capture and observed between capture time and now. Older entries
without a capture timestamp keep their existing replay rules. It holds no credential and no
account id, and never a reading the codex veto rejects.
Watch responses using the saved login can also record `response_at` and
`snapshot_at`. Claude listings and watch set `claude_capture_verified` for
responses obtained from the current canonical capture under its lock. The flag
allows a later listing or watch to reconcile a conflicting statusline for the
same reset period. Older Claude cache entries keep their windows and original
`observed_at` for ordinary replay. Their `response_at` and `snapshot_at` do not
establish verified provenance. Forecast replay also requires matching history
and uses `snapshot_at` to preserve the original snapshot time.
Verified Claude responses can retain previous standard-window receipts, each
with its original response time and capture generation. The cache writes
`claude_previous_period` for one receipt and `claude_previous_periods` for two.
A local projection carries the receipts independently of its own windows.
An explicit elapsed window can replace its receipt and supersede an older
reset in the listing.

A verified response whose windows have all elapsed records
`claude_history_cutoff` with `captured_at` and `observed_at`. A restarted
watch seeds forecasts only from after this cutoff for the same capture.
An optional `latest_response_at` advances after another verified response
and prevents a wall-clock rollback from replacing newer evidence. Local
writes and successful replies carry the cutoff within the same capture.
Stored historical samples keep their original observations.
`kae`, `kae ls` and `kae accounts` write it when a reading is new, and `kae use`
records a shared home's current local reading under the outgoing active account
(one entry per account, so a newer entry of that account is kept). Cache
writers share the adjacent `usage-cache.json.lock`. Each writer applies its
changes to records that still match what it read. A concurrent update to
`probed_at` alone can be superseded by a fresh response or a verified
invalidation of that reading. A busy lock or a failed write leaves the exit
code intact. The listing rules are in [CLI.md](CLI.md)
§ Subscription windows in listings.
The explicit `kae quota watch` collector also updates the same remote reading
and failed-request fields. Cache replay is not
a history sample ([CLI.md](CLI.md) § kae quota Semantics).

The watch and ordinary account listings share `claude-quota.lock` and
`codex-quota.lock` in the state directory. Each nonblocking lock covers one
provider's quota acquisition and cache updates. Both commands can write
`managed-codex-usage.json` beside the listing cache.
This private, atomically replaced file is limited
to 64 KiB. Its `schema_version` is 1 and `accounts` maps a registered Codex
label to `captured_at`, and `received_at` and normalized `windows` when the
verified App Server supplies measurements. The same response's statement is kept
with those windows and replaced with them: `stop_kind` is `time_based` for
`rate_limit_reached` and `credits_depleted` for depleted credits, and is absent
otherwise; `credits_available` is `true` when the response states `unlimited`
or `hasCredits` as `true`. The credit balance is not stored. A reader treats a
`stop_kind` it does not know as absent. The optional `ordinary_usage`
object stores `observed_at` and the explicit `allowed` boolean for the same
capture. Each observation keeps its own time. A response without a boolean
leaves the prior permission in place. Readers accept a permission observed
between capture time and now. It remains meaningful after the windows expire,
and readers disregard it after a recapture. An independent listing can update a shared rollout's assignment in
`usage-cache.json` while the watch writes the receipt. Readers require the current
capture and a receipt between capture time and now. Receipts older than ten
minutes stay usable as stale display values until their windows reset. Readers
ignore window readings that are seven days old or older. These receipts supply display
values without changing rollout ownership or forecast sampling.

`synced` records, per tool, the account whose private home the **global** mise
fragment (`~/.config/mise/conf.d/kagikae.toml`) currently points the tool at
(global isolated, `kae use -i` / `kae run -i`). kae regenerates that
fragment's isolated settings from `synced`. `kae use -s` clears the tool's entry
and regenerates that portion, retaining recognized completion. An empty ordinary
fragment is deleted; an existing symlink is retained with an empty target. The real `~/.<tool>` is never modified. `kae status` surfaces
`synced` as a `global_isolated` array of `{tool, account, home}` so the shared
state between `use -i` and `run -i` is always visible. `kae use --auto` reads this
selection to retain its mode/account; it introduces no additional persisted
selection field.

## Claude login revisions

`claude-login-revisions.json` in the data directory records which Claude login
item changed when, so a report can say which login was updated last
([ADAPTERS.md](ADAPTERS.md#user-settings-reference)). It is a private JSON
object, written atomically with mode `0600` under its own lock, with
`schema_version` `1` and a `revisions` list. Each entry has:

- `place`: `managed:<account>/<generation>` for a generation of an account's
  managed login;
- `service`: the SHA-256 of the item's Keychain service name, never the name
  or a path;
- `modified`: the item's whole-second modification time, read without the
  password;
- `observed_at` and `observer`: when and by which kae route the time was
  read.

Only routes that already write publish an entry: at the moment they publish a
login deadline observation for the generation, `relogin` (`kae relogin` of a
managed login), `relogin_watch` (the scheduled browser renewal) and `launch`
(a managed launch's deadline check: `--shared-config` and
`run -i --managed-login`); and `use`, after `kae use` points the user settings
at the generation. Read-only commands, such as
`kae ls`, `kae doctor`, `kae quota`, `kae quota watch --local-only` and the
Desktop app's reads, neither write the file nor take its lock. The places of an
account's credential store and of the ordinary login, and the `kae run -s`
observer, come with those callers.

The automatic Claude pass reads the file, without its lock, to tell a login
Claude Code signed out from a status that could not read the item: only an
item revision newer than the generation's latest entry from a signed-in
deadline (`relogin`, `relogin_watch` or `launch`; a `use` entry is not
read, because `kae use` records the revision without reading the status)
counts as signed out ([CLI.md](CLI.md#automatic-login-maintenance)).

An entry is added only when the place's modification time or service differs
from its latest entry; an entry other than `use` is compared with the latest
entry other than `use`, so a revision `kae use` recorded first still gets its
signed-in entry, which the automatic Claude pass compares against. Each place
keeps its latest eight entries. A busy lock or a failed write skips the entry
without a warning; the only decision that reads the file is that pass's
sign-out check. An unreadable or unknown file is
replaced by the next entry.

## Codex login change

`codex-login-change.json` in the state directory says when the login of the user's own
Codex home was last written or removed by kae or by a command it ran for that. `kae app list` compares it with the start of the shared
ChatGPT app, which keeps the login it started with ([CLI.md](CLI.md) § List and remove).
It is a private, atomically replaced JSON object without any credential value or account name:

- `schema_version`: `1`.
- `at`: the UTC time.
- `unfinished`: `true` from just before the change until it ended. It stays after a write that
  failed and after kae was killed, and `at` is then no time to trust.

Two functions record every such change:

| Function | Changes |
|---|---|
| `applyLive`: kae writes the login | the switch and its undo, both writes of `kae run -s`, `kae rollback`, and the restore of `kae add` and `kae run -s` |
| `runLoginWriter`: a child of kae writes it | `codex login` under `kae add codex` and `kae relogin codex` for the real home, and the command of `kae run -s`, for as long as it runs and however it ends |

A later change, such as the command that repairs an interrupted one, ends the unfinished
record. Logins into a home of kae's or a bound directory, and commands under
`kae run --env`, which leaves the login to the user, are not recorded.

A file that is missing, malformed, unfinished or of another format leaves the account of an
open app unconfirmed and stops nothing. An older kae does not write the file. Its
`kae use` is seen all the same, through the switch record in `state.json`; its other writes
are not. The time is not a member of `state.json` because older readers refuse members they
do not know, and because a login must be restorable while that file is locked.

## ChatGPT app homes

`apps/codex/<id>/` in the data directory is the place of one account's ChatGPT app
([CLI.md](CLI.md) § kae app Semantics). `<id>` is 16 random hex digits, so renaming
the account moves no path the app has stored. It holds:

- `app.json` (`0600`): `schema_version` `1`, `account`, and `config_digest`, a
  SHA-256 over the version of kae's filter and the settings of the real `config.toml` the
  app's copy was made from, without those that do not cause a new copy
  ([CLI.md](CLI.md) § Open an account's app). The record is written last, so a directory without one is not listed: it is an unfinished
  creation that holds nothing, or what a removal left. A record kae cannot read stops the
  command instead of being guessed at.
- `home/` (`0700`): the app's `CODEX_HOME`. kae writes `auth.json`, `config.toml` and
  `config.toml.previous` there, each `0600`, with `sqlite_home` in `config.toml` set to
  the place of the shared databases, and links the shared conversations, instructions, skills,
  rules and prompts. An app that keeps its conversations apart has them, and the databases, in
  `home/` itself. `kept-conversations/` holds files of the app that kae could not share. The
  rest is the app's, and so are the databases an earlier kae left there, which kae keeps.
- `user-data/` (`0700`): the app's browser data. The app keeps a `SingletonLock` link
  there while it runs, and kae tells from it whether the app is open.

The data directory may be reached through a link, but `apps` and `apps/codex` must be real
directories of the user: kae refuses to use an app home behind a link there, creates none,
and counts it as a running app.

`.removing-<id>` is an app home whose removal started. An app home that shared its conversations
and is to keep them apart gets a new `<id>`; `moved_from` in `app.json` has the old one until the
links there are made. Such a move and a removal leave `<id>/home/` with the
links `sessions` and `archived_sessions`, and `kept-conversations/` when there is one: Codex
finds a conversation only by the path that its database has, which can be one in this home.
Deleting or moving the data directory therefore hides conversations from Codex until these
paths exist again. Their files are in the real Codex home all the while. `kae uninstall` keeps app homes and
further Codex homes with the other data.

## Quota history

`quota/history.json` under the state directory is separate from
`usage-cache.json`. `kae quota watch` appends only its own successful client
response points. Each record has tool/account/window context, consumed
percentage, client response time and reset information:

```json
{
  "schema_version": 1,
  "samples": [{
    "tool": "claude",
    "account": "main",
    "account_generation": "2026-06-11T01:00:00Z",
    "observed_at": "2026-06-11T01:20:00.000000123Z",
    "window": {"id": "five_hour", "minutes": 300, "used_percent": 30, "resets_at": "2026-06-11T06:00:00Z"}
  }]
}
```

`samples` is `[]` when empty. Sample `observed_at` is UTC RFC3339Nano from the
client clock after the response body is read; it is not a provider measurement
timestamp or the listing cache's legacy request-start `observed_at`. The window
shape is the usage window from [CLI.md](CLI.md) § Subscription windows in listings.
An absent reset or a zero time in an older record indicates an unknown deadline.
`account_generation` is the captured
account's `CapturedAt` timestamp. It is a snapshot-generation marker, not an
identity proof or credential fingerprint. History contains no identity, email,
credential, source path, request value/hash, active selection or global isolated
home. Records without this field remain readable as statistics but cannot seed
a forecast after restart. The marker prevents samples from a replaced kae
account snapshot with the same tool/account label from joining its new series.
The optional `quota_lineage` in `account.toml` lists earlier `captured_at`
values, oldest first, whose history continues into the current capture. Every
Claude capture over an existing registration of the same label records it, the
harvest excepted, and only when the credentials prove the same account. The
replaced snapshot's saved credential and the replacement being captured must
both carry `accountUuid` and `organizationUuid` with the same values and the
same set of scopes, including `user:inference`. The captured `/oauthAccount`
must name that user and organization and match the replaced snapshot's
`claude_identity_digest`. A matching cached profile alone proves nothing
([ADAPTERS.md](ADAPTERS.md) § Live auth locations). A credential without the
identifiers, including one captured before they were saved, starts a new
series. Existing history is not migrated: a registration whose earlier
capture omitted the list keeps those samples under their own generation. The
harvest proves no identity and omits it. Entries whose successor
capture is older than fourteen days are dropped, and at most 128 are kept.
`kae quota history --account` reads each listed generation's samples from that
generation's own capture time until the next capture in the list, or the
current capture. A response of an earlier capture that completes after the
next capture stays out, so it cannot replace a newer reading. Its
`if_previous_period_repeats` anchors only at an observation of the current
capture. Samples keep their own marker and are never rewritten. Revocations
and listing previous-period readings still use the current generation only.
The `quota_history` trend projection reads each listed generation's samples
within its span, like the history report. A forecast chain reaches a listed
generation only through `continued_from`. A snapshot without the field, or an
older history record, reads as one generation; the history schema version is
unchanged.
The optional `continued_from` on a Claude `saved_get` sample is the
observation time of the oldest earlier-capture point that a running watch
carried into that sample's forecast chain across such a re-login. The watch
carries only the in-memory chain it held for the replaced capture, so a `401`,
an omitted or elapsed window, a scope or clock break, or a restart before the
new capture's first accepted saved-login response leaves the field absent. The
carried chain waits for that response and is dropped when
the usage cache records a provider outcome for the account newer than its last
point, including a failed request or a reading another process recorded; a
cache replay never uses it. A restarted watch, its restored replay and listing
paces use a listed generation's samples only within that generation's span
and at or after the `continued_from` of a later sample
already in the chain. The value is an observation time, not identity or request
data. A revocation removes it with the marker. A record carrying it on another
source, without a marker, or not before its own generation is invalid.
A scheduled saved-credential check with no usable request scope, a same-capture
scope change on a scheduled tick, or HTTP `401` removes the generation marker
from prior forecast-eligible samples for that tool, account and capture.
Their consumption, observation and reset values remain readable. A later
successful response may carry its capture generation again.
The optional `claude_source` identifies how a Claude watch observed a sample:
`saved_get` for the saved-login GET or `managed_sdk` for the Claude Agent SDK.
Only `saved_get` can seed a restarted Claude watch's live forecast. SDK and
older Claude records without a source remain available as history.
The optional `codex_source` is `app_server` for a verified managed Codex App
Server response; unmarked Codex samples come from saved-login or file GETs.
Each kind seeds only a restarted watch's series of the same kind. A restart
chain skips the other route's records, so they neither end nor bridge it,
while its own unusable records still end it. The GET revocations above leave App Server
samples unchanged: the App Server read checks its login against the capture
at each response. Records with an unknown `codex_source` are invalid.

The file has a 16 MiB read/write cap and compact JSON storage. Oversize input
or output fails with a fixed safe error; a rejected write keeps the prior file.
This is a capacity bound, not a guarantee that an unlimited number of accounts
can retain seven full days. Reads reject malformed samples rather than returning
their fields: tools must be `claude` or `codex`, account names pass the existing
file-name validation, and windows have a canonical id/length, a finite consumed
percentage in 0–100, a valid nonzero observation time and either an unknown reset
or a valid deadline after that observation. Historical resets may be past the
current clock; they only need to have been future when observed. Invalid content
is not echoed in errors. `quota history --json` still uses normal report JSON
formatting; compact storage does not change that output contract.

Scheduled history writes prune observations after the current client clock and
ordinarily retain seven days. For previous-period comparison, they retain
attributed weekly observations in the preceding period while its reset lies
within the last seven days, up to fourteen days from the observation. When
the added records would exceed the history byte limit, the write keeps just
the ordinary seven-day records. A generation-marker revocation removes
eligibility for the extension. The
ordinary history command and current forecast eligibility retain the
seven-day horizon.
When watch starts and the file contains an observation ahead of a new response,
that record prevents the same account and window from seeding a forecast.
Collection must be running to prune stored observations. The quota directory
is `0700`, the file is `0600`, and writes use a same-directory temporary file
and atomic rename. History reads
reject a symlink history file or quota directory. Writes and clear reject a
symlink quota directory.

The dedicated nonblocking `quota-history.lock` under the existing runtime locks
directory serializes watch and actual clear deletion. Watch holds it for its
lifetime, without holding the shared state lock. A busy writer makes deletion fail;
stop and await watch exit before `kae quota clear --yes`. Clear removes the history
file. Both listing display caches retain their original expiry rules. `clear --dry-run` previews that operation without reading
history contents, acquiring this lock or changing storage. Cancellation is checked
after an in-flight response and before history writing, and the writer lock prevents
a clear from racing that response. Forced termination limits are in
[SECURITY.md](SECURITY.md)
§ Quota collection.

Recent history can support a forecast for a new provider response or a cache
replay that matches a recorded response time and windows. The chain must have
the same tool/account snapshot generation (or a re-login continuation recorded
by `continued_from`), the same window id/length and the exact reset deadline.
Only the newest contiguous chain is
eligible, and each adjacent observation must be no more than 20 minutes apart.
This lets a quick restart retain an estimate while longer gaps, snapshot
replacement and quota-window resets begin a fresh series. Cache replays add no
samples, and local statusline files supply display data. Request-scope comparison remains in memory; the
persisted generation marker stores no identity or credential material. The
common estimator's conditions and unavailable states are in [CLI.md](CLI.md)
§ Conditional forecasts. `kae quota history --account` (CLI.md § kae quota
Semantics) reads one account's current and previous reset periods from this
file and adds no samples.

## Backups

Before any live mutation, `switch`, `rollback`, `run -s` (real-home mode), and
`login` capture the current live artifacts into a backup, so every mutation is
reversible. The `reason` field's vocabulary is
`internal/constants` (the `BackupReason*` block); read it there. One of them is **not**
a pre-mutation record and a consumer must not treat it as an undo target:
`run-unattributable` is the post-child state `kae run -s` declined to adopt, or a new Claude
login that `kae add --restore` could not save, kept so that a refusal is not a deletion
([CLI.md](CLI.md) § kae run Semantics). A bare
`kae rollback` therefore skips it (`latestRestorable`) even though it is the newest;
`kae backup list` still shows it:

- metadata: `backups/<id>.json` (id format `YYYYMMDDTHHMMSSZ`, suffixed
  `-2`, `-3`, ... on collision)
- payloads: secret backend under `backup/<id>/...`

```json
{
  "schema_version": 1,
  "id": "20260611T012345Z",
  "created_at": "2026-06-11T01:23:45Z",
  "reason": "switch",
  "tools": ["claude"],
  "active_before": {"claude": "side"},
  "artifacts": [
    {"tool": "claude", "name": "claude_ai_oauth", "kind": "keychain",
     "target": "Claude Code-credentials", "pointer": "/claudeAiOauth",
     "keychain_account": "main",
     "secret_ref": "backup/20260611T012345Z/claude/claude_ai_oauth",
     "present": true},
    {"tool": "claude", "name": "oauth_account", "kind": "json-pointer",
     "target": "~/.claude.json", "pointer": "/oauthAccount",
     "secret_ref": "backup/20260611T012345Z/claude/oauth_account",
     "present": true}
  ]
}
```

`keychain_account`, `keychain_replace`, `keychain_match_account`, and `jsonc` are
optional restore-fidelity fields: `keychain_account` recreates a deleted
keychain item under the tool's own account (e.g. `cursor-user`, or codex
keyring's derived `cli|<16 hex>`) instead of the generic fallback;
`keychain_match_account` marks an item identified by service **and** account,
because the service holds more than one legitimate item — a service shared with
another tool (agy's `gemini`/`antigravity`) or one item per tool home (codex's
`Codex Auth`) — so a rollback scopes its read/write/delete to that account and
never touches a sibling; `keychain_replace` is **legacy and no longer written**
(it meant "delete every item of the service, then write", which deletes another
`CODEX_HOME`'s codex login), and a record carrying it restores as
`keychain_match_account`; `jsonc`
routes a JSONC target (e.g. Copilot's commented `config.json`) through
the comment-preserving patch on restore instead of the plain-JSON path, which
would reject the leading `//` comments. All are omitted for artifacts that do not
need them and are absent in backups written before the field existed.

Every backup that covers claude — a switch, `kae run -s`, `kae add` and the
pre-rollback backup of a rollback — also carries `claude_user_settings`, the user
settings reference ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)) as the backup
found it: `present` and, when present, `value`, the login directory path, or
`unread: true` when kae could not read the settings, which a restore then leaves as
they are. It is no secret and lives in the metadata. A failed switch and a rollback
write it back through the reference writer as [CLI.md](CLI.md) § kae use Semantics
describes; `kae run -s` and `kae add`, which never write the reference, leave it
alone when they restore their own backup. The field's absence is what marks a backup
from before it existed, when every transaction that covered
claude wrote the global login item: a rollback to such a backup turns a reference kae
wrote into the empty value, which selects the global login item that backup
restored.

Every field here is a **fact about the captured artifact**, needed to write it
back. Restore *policy* is deliberately not recorded: whether losing a payload is
survivable comes from today's adapter spec (`IdentityOnly`), and so does which of
its keys identify the account (`IdentityKeys`), so an old backup cannot pin a
decision kae has since changed. That is also why a rollback can
clear an identity-only artifact the backup has no record of at all — it cannot be
restored, and a stale identity cache would mislabel the restored account.

`present: false` records that the artifact did not exist live (so rollback
removes/skips it instead of writing an empty value). After a successful
switch, backups beyond `backup_keep` are pruned oldest-first (metadata and
secret payloads together).

A record carries the store its payload came from, and a tool can move its
credential between stores while kae is not looking: codex under
`cli_auth_credentials_store = "auto"` creates its keychain item and deletes
`auth.json` on its first save, which a `kae run -s` child or a `kae add` login flow
is enough to trigger. A restore therefore lets the **payload follow the tool** — a
whole-document payload is written through today's spec, the same bytes in either
store — instead of writing the recorded store, which would put the credential where
nothing reads it while kae reported success. A move between shapes that are *not*
interchangeable (a whole document and a JSON pointer value) cannot be redirected
and is refused with exit `10`, exactly as the equivalent snapshot transition is.

**A redirect only ever writes; it never deletes.** An absent record restores as
"logged out", and redirecting that would delete the store the tool moved to — a
credential the backup has no copy of, and on the paths that most need the redirect,
one nothing else has a copy of either (a login flow that succeeded and then failed
before kae captured it). Such a record keeps the recorded store, so the abandoned
one is removed and the live one is left alone, with a warning on stderr that the
restore was partial. Leaving a credential kae cannot account for is recoverable;
deleting it is not.

A *move* means the same artifact of the same tool home changing store kind. A
record that names the same kind is restored as recorded even when the live spec
points elsewhere — a different `CODEX_HOME` resolves a different `Codex Auth` item,
and that is another home's credential store, not a place this backup belongs.

Two further supports back the write case: the flows that run a child re-resolve
their specs afterwards, so the credential the child left behind is captured before
anything overwrites it, and a rollback's pre-rollback backup is captured through
**the same resolution the rollback will write through**, so what it overwrites is
exactly what it backed up. Resolving those two independently breaks the pairing:
preferring today's spec by artifact name alone makes the pre-rollback backup capture
one codex home's item while the rollback deletes another's.

A legacy `keychain_replace` record with **no** recorded account is refused
outright: without the account it cannot name its own item, and widening the delete
to the whole service would delete another codex home's login.

A restore is therefore not automatically the *right* thing to write. A backup's
credential is a copy of one that was live at some earlier moment, and for a tool
whose refresh token rotates single-use only the copy that refreshed last can still
refresh — so a backup can hold a payload that is well-formed, unexpired and dead.
`run -s` leaves such a tool's credential as the child left it and `kae rollback`
warns and restores anyway ([CLI.md](CLI.md) § kae run Semantics, § `kae rollback
--json`). Two records of the backup carry that decision: the credential record's
payload, which is the copy being compared, and `active_before`, which names the
account the comparison is about — a backup with no `active_before` for a tool cannot
say whose chain its credential belongs to, and nothing is claimed about it.

**`account rm`/`rename` do not rewrite existing backups**, deliberately: a backup
is the record of what was true when it was taken, and rewriting every stored
`Meta` on an account edit would make two commands walk and mutate the whole backup
directory — a new half-finished state to worry about, in exchange for a value the
restore can simply re-check.

So the re-check is where the guard lives. A backup's `active_before` keeps the
name it had at capture time, and `kae rollback` restores it into `state.json` only
if a snapshot by that name is still captured; otherwise it drops the entry and says
so on stderr ([CLI.md](CLI.md) § `kae rollback --json`). What a stale
`active_before` costs is therefore the *label* — the tool comes back with no active
account recorded rather than with one that is gone. Everything else in the backup is
still restored, and `kae use <tool> <account>` sets the pointer again.

## Status Vocabulary

Defined in `internal/constants`; JSON uses exactly these tokens:

- metadata-list diagnostics and warnings: `ListIssue*` and `ListWarning*` in
  `internal/constants`; report fields are defined in [CLI.md](CLI.md) § `kae backup list --json`
- session observation: the `Session*` constants; report fields and runtime status
  meanings are in [CLI.md](CLI.md) § Session observation JSON. These reports are not persisted.
- check status: `ok`, `warn`, `error`, `skipped`
- error codes: `ok`, `error`, `invalid_config`, `auth_missing`, `lock_busy`,
  `unsupported`, `cli_missing`, `not_found`, `permission`, `secret_store`,
  `unsafe_refused`, `auth_unchanged`, `usage`
- what a failed switch left (`live_state` of an error): `unchanged`, `restored`
- artifact kinds: `json-pointer`, `file`, `keychain`
- drivers: `claude-file-patch`, `claude-keychain-patch`, `codex-auth-json`,
  `codex-keyring`, `agy-keychain`, `agy-file-snapshot` and `opencode-file-patch`
  (the last three only in accounts captured before that tool's switching stopped),
  `cursor-keychain`, `copilot-config-pointer`
- internal mechanisms: `auth`, `env`, `shared`, `isolated`, `tree`, `sync`
  (`shared`/`isolated`/`tree` back per-dir `pin -s`/`-i`/`-t`; `sync` is the
  global-isolated mechanism behind `kae use -i` / `kae run -i`, delivered as a
  kae-owned mise fragment)
- status `pinned.mode` (user-facing environment): `shared`, `isolated`, `tree`, `auth`
- `kae ls` places: groups `account`, `pin`, `repo`, `kae` (a tool group is named
  by the tool); kinds `user`, `session`, `project`, `below`, `home`, `bound-directory`,
  `repository-root`, `config`, `data`, `state`; sources `pin`, `global`,
  `explicit`; claude project `applies` `settings`, `local-settings`,
  `skills-agents`, `instructions` (the `Place*` blocks; rows in [CLI.md](CLI.md)
  § `kae ls --json`)
- resident processes in `residents` (a switch report's results, a
  `kae add --no-login` capture report's results and a rollback report's `restored`
  entries): `kind`, `observed` and `outcome` tokens, listed in
  [CLI.md](CLI.md) § `kae use ... --json` (the switch report)
- backup reasons: the `BackupReason*` block in `internal/constants` (one of them records a state kae *declined*, not one it is about to change — see § Backups)

## Env Profiles

`env/<tool>/<account>/env.toml` holds variable **names** only:

```toml
version = 1
tool = "claude"
account = "ci"
updated_at = 2026-06-11T01:23:45Z
vars = ["ANTHROPIC_API_KEY"]
```

Values live in the secret backend under `env/<tool>/<account>/<VAR>`.
Variable names must match `[A-Z_][A-Z0-9_]{0,127}`.
