# CLI Contract

Command surface, flags, exit codes, and output contracts for `kae`.
Login, editing, completion installation and some confirmation flows are interactive.
`--yes` behavior is command-specific; it does not bypass credential safety guards.
For Japanese usage and recovery guidance, see [GUIDE.ja.md](GUIDE.ja.md).

## Commands

Two verbs by scope, flags by environment: `use` switches globally, `pin`
binds the current directory; `-s`/`--shared` (default) shares the real home,
`-i`/`--isolated` keeps a private home, and `-t`/`--tree` (`pin` only) keeps one
private home for the directory's tree whichever account it runs. `run` wraps one
process.

```bash
kae [-f|--full]                      # status summary (same as kae status)
kae init                             # create config and data directories
kae edit                             # open the config in $VISUAL / $EDITOR, then re-validate
kae doctor [tool] [--json]           # environment / auth health checks (alias: kae d)
kae add <tool> [<account>] [--restore] # register an account: official login flow + snapshot
kae add --no-login <tool> [<account>]  # snapshot the current live auth state instead
                                     #   (account name optional: auto-detected from the live login)
kae add [...] --identity <value>     # record an identity kae cannot auto-detect
                                     #   (a login whose identity the tool does not keep on disk)
kae use [-s|-i] [-P <profile>]       # bare: resolve the profile and apply it idempotently
                                     #   (--quiet suppresses success report; folds kae apply)
kae use [-s|-i] <profile>            # switch every enabled tool now, global (alias: kae u)
kae use [-s|-i] <tool> <account>     # switch one tool now, global
kae approve claude [<from> <to>] [--cross-organization] [--dry-run] [--yes] [--json]
                                     # let Claude conversations move between registered accounts
kae pin [-s|-i|-t] [<profile>]       # bind this directory (alias: kae p; default shared)
kae pin <tool> <account>             # re-bind one tool in this directory (keeps its mode)
kae pin --dry-run <tool> <account>   # preview that re-bind (add --json for the report)
kae pin --json --expect-plan <digest> <tool> <account>  # apply a reviewed re-bind
kae pin --dry-run [-s|-i] <profile>  # preview a first binding of this directory
kae pin --json --expect-plan <digest> [-s|-i] <profile>  # apply a reviewed first binding
kae pin [...] --no-link              # leave no ./.config/<tool> store links here
                                     # (and remove the ones kae made)
kae unpin [--purge] [--json]         # delete the kae-owned mise fragment
                                     # --purge: also delete this directory's
                                     # per-directory keychain credentials
kae uninstall [--dry-run] [--yes] [--dir <path> ...] # remove owned integrations, then an owned direct binary
kae relogin [<tool>]                 # log in again to the current launch, binding, or global selection
                                     # (captured back into the snapshot); elsewhere, the
                                     # tool's active global account
kae relogin [<tool>] --dry-run [--json]  # preview the current account's store
kae relogin <tool> <account> --dry-run [--scope <scope>]  # preview the account's store and its use
kae relogin claude <account> [--scope directory|global]  # log in again to the account's managed login
kae relogin claude <account> --scope shared-config [--json]  # select a login for Claude shared-config
kae relogin codex <account> [--scope shared-config] [--json]  # refresh a managed shared-config store
kae relogin codex <account> [--scope shared-config|global] --browser-login <prepare|apply|discard> [--json]
kae relogin codex <account> --device-code [--json]
kae relogin <claude|codex> <account> --setup-browser [--dry-run] [--json]
kae relogin <claude|codex> <account> --verify-browser [--json]   # verify the configured Chrome profile
kae relogin --due --dry-run [--json]
kae relogin --automatic status|enable|disable [claude] [--json]
kae relogin --watch [--json]
kae run [-s|-i|--env] [-P <profile>] <tool|all> <name> -- <cmd...>
                                     # run cmd with an account applied (alias: kae r)
kae run [-s|-i|--env] <profile> -- <cmd...>
                                     # a lone <profile>, as in kae use <profile>
kae run [--dry-run] [--no-prompt] [--force] --resume <session-uuid> claude <account>
kae run [--dry-run] [--terminal-local] --resume <thread-uuid> codex <account>
kae resume codex [<account>] [--json] # choose a saved Codex conversation and continue it
kae run --connection-status [--pid <pid>] [--thread <uuid>] [--json] codex <account>
kae env set <tool> <account> KEY=VALUE...          # store env-mode variables
kae env set <tool> <account> KEY                   # value read from stdin
kae env unset <tool> <account> [KEY...]            # remove variables / the profile
kae env list [--json]                              # profiles (names only, no values)
kae companion add <profile> <id> KEY=VALUE...      # bind non-secret knobs (git identity, config paths)
kae companion add <profile> <id> KEY               # bind a token knob; value read from stdin
kae companion rm <profile> <id> [KEY...]           # drop knobs, or the whole companion
kae companion list [--json]                        # bindings (knob names + non-secret values)
kae mise init [-P <profile>] [--auto] [--write]    # auth-mode tasks + opt-in hook
                                                   # (bind directories with kae pin instead)
kae sessions codex [--source managed_server|herdr] [--json] # explicit session metadata source
kae sessions claude [--json]                       # running and recorded Claude sessions
kae accounts [-f|--full] [--json]    # registered accounts, active markers
kae ls [-f|--full] [--json]          # places and accounts: account, pin, relevant tools, repo, kae
kae ls account|pin|repo|kae|<tool> [-f|--full] [--json]
                                     # one group; <tool> may be a prefix of a tool name
kae ls <tool> --places-only [--json]  # places without accounts or usage lookup
kae ls -s <tool> | -i <tool> <account> [--json]
                                     # a tool group with its user level named explicitly
kae ls <target> --current [--project|--below|--home] [--root] [--json]
kae ls <target> --at N [--root] [--json]
                                     # print one place's path
kae ls --pins [--json]               # alias of kae ls pin
kae open [<target>] [--project|--below|--home] [--root] [--at N | --pick]
                                     # open a place in the file manager
                                     #   (the current place unless --at or --pick; no account)
kae cd [<target>] [--project|--below|--home] [--root] [--at N | --pick]
                                     # move the shell to a place (the kae shell function)
kae account rm <tool> <account> [--force]      # delete a captured account
kae account rename <tool> <old> <new>          # rename a captured account
kae account set-identity <tool> <account> <value>  # set/replace a captured account's identity
kae profile list [--json]            # list profiles, their accounts and the default
kae profile save <name>              # snapshot the active accounts into a profile
kae profile set <name> <tool> <account>        # set one profile mapping
kae profile unset <name> <tool>      # drop one profile mapping
kae profile rm <name> [--force]      # delete a profile
kae profile default [<name>|--clear] # show or set default_profile
kae status [-f|--full] [--json]      # status report (alias: kae s; same as bare kae)
kae backup list [--json]             # list switch backups
kae quota watch [--json]             # collect subscription usage and conditional forecasts
kae quota watch --local-only [--json] # watch local and cached subscription readings
kae quota codex [--json]             # read the signed-in Codex quota once
kae quota claude [--json]            # read the default Claude Code login's quota once
kae statusline claude               # accept Claude's statusline JSON on stdin, save local quota windows
kae statusline claude --diagnose [--json]  # explain local Claude launch attribution
kae statusline claude --warning-only  # print only the statusline warning, for a custom statusline script
kae quota list --tool <claude|codex> --json # list account quota from saved and local readings
kae quota pick --tool <claude|codex> --json [--explain] # recommend one account from available quota
kae quota list --account <claude|codex>/<account> --json # read one account's saved quota
kae quota history [--json]           # read seven days of usage samples
kae quota history --account <claude|codex>/<account> --json # current and previous reset periods of one account
kae quota clear [--dry-run] [--yes] [--json] # preview deletion, or delete with --yes after stopping
kae app open codex [<account>] [--dry-run] [--json]
                                     # open the ChatGPT app with another saved codex account,
                                     #   beside the shared one (macOS); without an account,
                                     #   open the shared app or bring it to the front
kae app list [--light] [--json]      # list the shared ChatGPT app and the ones kae opens
kae app rm codex <account> [--dry-run] [--yes] [--json]
                                     # delete that app's place with its settings; its conversations stay
kae preservation list [--json]       # list preserved credential records
kae preservation restore <id>        # put a preserved credential back in its original store
kae preservation rm <id>             # delete a preserved record, with confirmation
kae rollback [--to <backup-id>]      # restore the most recent restorable (or given) backup
kae use|add|rollback [...] --no-restart
                                     # leave codex's managed daemon and the ChatGPT app
                                     #   running as they are (warn instead)
kae completion <bash|zsh|fish> [--install|--refresh|--no-function]
                                     # print (or register) a dynamic completion script;
                                     #   printed, it also defines the kae shell function
kae schema --json                    # print the JSON Schema of the --json reports
kae version | --version | -v
kae help [<command> [<subcommand>]] | --help | -h
                                     # every command, or one command's lines, examples and flags
```

Tool names: `claude`, `codex`, `agy`, `opencode`, `cursor`, `copilot`.
Any unambiguous prefix is accepted in tool positions of `use`, `pin`, `run`,
`add`, `app`, `account`, and `env` (e.g. `cl`→`claude`, `cod`→`codex`, `cu`→`cursor`,
`cop`→`copilot`, `o`→`opencode`, `a`→`agy`). Ambiguous prefixes (`c`, `co`)
are a usage error naming the candidate list. Prefixes are resolved to the
canonical name; they are never stored.
Account and profile names must match `[a-zA-Z0-9._-]+` (max 64 chars);
anything else is a usage error.
`gemini` (removed in v0.6.0) fails as an unknown tool naming its successor
`agy`.

Removed commands print their replacement and exit `64`:
- `apply` (v0.8.0) → bare `kae use [--quiet]`
- `bond`, `as` (v0.7.2) → `pin --shared`, `pin <tool> <account>`
- `switch`, `login`, `capture`, `current` (v0.5.0) → `use`, `add`,
  `add --no-login`, bare `kae`

`use` has no `--global` flag; it is always global. `sync` is an unknown command.

Aliases: `u`=`use`, `p`=`pin`, `r`=`run`, `d`=`doctor`, `s`=`status`.

## Help

`kae help`, `kae --help` and `kae -h` print every command. `kae help <command>` and
`kae <command> --help` (or `-h`) print one command, on stdout with exit `0`: its
lines of the full help, examples and the flags its parser takes. A subcommand
(`kae quota watch --help`) narrows the lines and examples to it where the full help
lists it on its own; the flags stay those of the whole command, and their heading
says so. The help flag counts anywhere among kae's own arguments: before
`--`, and not as another flag's value. Nothing else runs. `kae help` with an unknown
command exits `64` with a suggestion, a wrong flag or argument stays `64` on stderr,
and a group without a subcommand (`kae env`) prints its usage line and exits `64`.

## Global Flags

| Flag | Commands | Meaning |
|------|----------|---------|
| `--json` | structured commands | shorthand for `--format json` |
| `--format text\|json` | structured commands | output format |
| `--shared` / `-s` | `use`, `pin`, `run` | use shared settings; `run -s` temporarily changes the real login (for claude, only the child's login and configuration directory). On `kae ls` it names the tool's user level in the real home (`kae ls -s <tool>`, near `--home`); as a command, `kae s` is `status` |
| `--isolated` / `-i` | `use`, `pin`, `run` | private home via a kae-owned mise fragment (global: `~/.config/mise/conf.d/kagikae.toml`; per-dir: `./.config/mise/conf.d/kagikae.toml`) |
| `--tree` / `-t` | `pin` | one private store for the bound directory's tree, kept across account switches; claude only |
| `--env` | `run` | inject env-profile vars only (no home redirect, no lock) |
| `--no-link` | `pin` | leave no `./.config/<tool>` links to this directory's stores, and remove the ones kae made here |
| `--dry-run` | `add --no-login`, `use`, `pin <tool> <account>`, `run --relink-shared-config`, `run --resume`, `rollback`, `uninstall`, `account`, `app open`, `app rm`, `profile`, `preservation`, `quota clear` | print planned actions, write nothing |
| `--yes` | all | answer a command's confirmation yes without asking; what that consents to is per command — for example, `doctor` runs the networked `companion_token_drift` probe and `resident_drift`'s connection to codex's managed daemon, `preservation rm`, `app rm` and `uninstall` proceed past their confirmation, and `use`, `add` and `rollback` **quit and relaunch the ChatGPT desktop app** when the command changed codex's account (§ kae use Semantics) — so a script that already passes `--yes` to `kae use` quits a running app — unless `--no-restart`, `--dry-run` or the hook shape (`--auto`) is also given, each of which wins over `--yes` |
| `--no-restart` | `use`, `add`, `rollback` | do not restart codex's managed daemon when it is not using the account the command leaves live, or quit the ChatGPT app when the command changed codex's account; warn instead (§ kae use Semantics) |
| `--force` | `use`, `run --resume`, `account rm`, `profile rm` | on `use`, switch even when open Claude conversations may stop at Claude's account choice (§ kae use Semantics); on `run --resume`, resume a Claude conversation that may stop at Claude's account choice (§ kae run Semantics); on `account rm`, remove even the active account; on `profile rm`, even the default profile |
| `--no-color` | all | disable color in human text output |
| `--full` / `-f` | `status` (and bare `kae`), `accounts`, `ls` | add the `Identity` and `Driver` columns to the account tables (§ Output Rules), on `status` also the tools not in use (§ Human Text), and each window's absolute reset time and reading's age (§ Subscription windows in listings); `--json` is unchanged |
| `--config <path>` | all | explicit config file path (overrides XDG lookup) |
| `--auto` | bare `use` | preserve global isolated selections when applying a resolved profile; also marks the run as the hook shape, so codex's managed daemon and the ChatGPT app get a warning only, even with `--yes` (§ kae use Semantics) |
| `--quiet` | bare `use` | suppress the success report (for hooks); errors still reported |
| `--profile <name>` / `-P <name>` | bare `use`, `run`, `mise init` | resolve a named profile instead of the default; `-P` is the short form |
| `--restore` / `--no-login` | `add` | `--restore`: after capturing `<account>`, put the previously live login back, so `<account>` is **not** made live (login flow only); `--no-login`: snapshot the current login without a login flow |
| `--auto` / `--write` | `mise init` | add the enter hook (`kae use --auto --quiet`); write/update `.mise.toml` |
| `--to <backup-id>` | `rollback` | backup to restore (default: the most recent **restorable** one — the newest that records a state kae was about to change. A `run-unattributable` backup is skipped by the default because it records a state kae *declined to adopt*, or a new Claude login that `kae add --restore` could not save, not one it changed; `--to` still reaches it, which is what the refusal that created it tells you to type) |

## Working directory

A command reads its working directory once, when it starts, and uses that
directory for everything it does in "the current directory": the binding it
resolves, the programs it runs there (git, mise, `kae run` children and login
flows) and the paths it derives. When the directory no longer exists (it was
deleted, or deleted and made again at the same path, after the shell entered
it), every command except `--help` (`kae <command> --help` too) and `--version` refuses before it reads or
changes anything, with `the current directory no longer exists; change to an
existing directory and run the command again` (in JSON mode, as the `message`
of the error report). Change to an existing directory and run it again. Any
other failure to resolve the directory (a parent that cannot be read, for
example) refuses the same way, with `resolve the current directory:` and the
cause. The one exception is `kae unpin`, the escape hatch: when the directory
exists but cannot be resolved, it still removes the fragment, without the pin
lock and with a warning, and refuses `--purge`, which needs the absolute path.

## kae use Semantics

`kae use` switches in global scope (alias `kae u`). It always acts on the real
home — inside a bound directory it ignores the directory's isolation env vars
and prints a one-line warning that the change is global (the directory keeps
its binding; re-bind it with `kae pin`).

**Bare `kae use [-s|-i] [-P <profile>]`** (no positional): resolves the
profile from `--profile`/`-P`, then `$KAE_PROFILE`, then config
`default_profile` (none of them set is a usage error), and applies it
**idempotently**. When kae's recorded active state (`state.json active`) already
matches and no target has global isolation selected, it exits `0` with
`"changed": false`, taking no locks and writing no
backups; external drift is neither verified nor repaired. The human line says the
profile is active in kae's recorded state and names `kae use <profile>`, which
applies it anyway. Otherwise it performs a
full apply. `--quiet` suppresses the human success report (for enter hooks);
with `--json` the report is still emitted so a script can read `changed`.
Errors are still reported. Manual shared use clears the target tools' global
isolation even when their recorded active accounts match.

**A busy lock.** While another kae process holds a tool that the command changes,
shared `kae use` (`--quiet` included, `--auto` not), `kae rollback` and
`kae run -s` try again for up to five seconds, and for up to two when it is
recording state. They then read the accounts and the live login again and go on.
When the time runs out they exit `4` (`lock_busy`) before they change a login. For a
tool, the message says that a login may be in progress or a `kae run -s` open; for the
state, that another kae process is recording state. A Ctrl-C ends the wait. State is
recorded once more after the logins are written: when that wait runs out, `kae use` puts
the logins back, and `kae rollback` keeps them and names the command that undoes it. A bare `kae rollback` also exits `4` when the newest backup changed while
it waited: run it again to undo the newer change. `kae use --auto` fails at once. Other
commands wait only where their own section or [ARCHITECTURE.md](ARCHITECTURE.md) § Locking
says so.

**Interrupting a switch.** From the first write to a current login until the switch is
recorded, or the logins are back after a failure, SIGINT, SIGTERM and SIGHUP do not end
a shared `kae use` or a `kae rollback`, and one sent then is dropped. Before that,
while it waits for a lock, for Codex turns or for an answer, and afterwards, while it
waits for a daemon restart, they end it as usual. A Keychain dialog that nobody answers
holds the switch: answer or cancel it. SIGKILL and a power loss still end it midway;
`kae rollback --to <id>` with its backup (`kae backup list`) puts the logins back.

**`kae use --auto [-P <profile>]`** uses the same profile resolution, but preserves
the mode and account of each target recorded in `state.synced`. It accepts
`--quiet`, `--json` and `--dry-run`; positional arguments and explicit `-s`/`-i`
are rejected. Quiet changes output only. A retained tool receives no credential
write or backup. Other profile tools retain the shared application behavior and
are applied together in one transaction; tools outside the profile are untouched.
A missing retained account/store or inconsistent global fragment refuses with
exit `10` and explicit-operation guidance, without reconstructing credentials.
The report describes recorded selections, not verified upstream identity.

Auto retains isolation lifecycle readers through inspection and application, so
an overlapping `use -i` or account mutation returns lock-busy rather than changing
the inspected selection. Existing `run -i` readers may coexist. The ordinary
shared no-op stays lock-free; dry-run creates no locks or writes. A directory's
binding still supplies its environment and profile independently of the global
selection; leaving the directory exposes the retained global fragment again.

**`kae use [-s|-i] <profile>`** or **`kae use [-s|-i] <tool> <account>`**
(explicit positional): always applies, even when the recorded state already
matches.

- `--shared` / `-s` (default): patch the credential in place; skills, hooks,
  memory, MCP, and trust stay shared with the real home. Same JSON report shape,
  exit codes, and backups as the removed `switch`. This is also the teardown of
  `kae use -i`: after patching the real home in place, it drops the tool from
  `state.json synced` and regenerates the isolated portion of the global mise
  fragment, preserving completion.

  **On macOS, Claude switches by reference.** There a shared claude switch copies
  no login into the global Keychain item `Claude Code-credentials`. It points the real home's
  user settings at the selected generation of the target account's
  [managed login](ADAPTERS.md#managed-login-source)
  ([ADAPTERS.md](ADAPTERS.md#user-settings-reference) § User settings reference)
  and writes the snapshot's identity (`oauthAccount` in `~/.claude.json`). The
  global item is neither written nor backed up. Under the Claude tool lock the
  switch takes the account's relogin and native leases shared
  ([ARCHITECTURE.md](ARCHITECTURE.md) § Locking) and checks the selected
  generation as `kae use -i` does, before its backup: exit `10` with
  `managed_login_required` when the account has no selected managed login,
  naming `kae relogin claude <account>` (also as `relogin_command`), or first the
  login that captures the account again when its capture records no identity
  (`recapture`, § Output Rules); exit `10` with
  `ownership_mismatch` or `ownership_unverified` when the generation does not
  sign in as the account, or `login_unverified` when kae cannot read the identity
  the account's capture saved (§ Output Rules); exit `4` (`lock_busy`) while a selection change
  holds the lease. Under the same lease it then reads once who owns the credential
  the generation holds, except under `--auto` (§ Claude login of another account, **Who owns the
  credential**). A settings file the writer refuses stops the switch the same
  way. `--dry-run` makes these checks without the lease and lists the settings
  entry in `actions`. The backup records the reference, its value or its
  absence, beside the identity; so does every other backup that covers claude, such
  as those of `kae run -s` and `kae add`, which leave the reference as they found
  it. A failed switch and `kae rollback` write the
  recorded value back; an entry that was absent comes back as an empty value,
  which selects the ordinary login, because a running Claude keeps the last
  value of a removed entry. A reference that still holds the recorded value is
  left as it is, so a switch that failed before writing it stops for nothing
  else. Otherwise a recorded generation of an account's managed login
  comes back as the generation the account selects at the restore, resolved and
  checked under the same shared leases as the switch does, since a relogin can
  have moved the selection since the backup; with no selected managed login the
  restore stops with exit `10`, naming
  `kae relogin claude <account>`. A running Claude, open conversations included,
  takes the new reference at its next turn. The switch records the selected
  generation's item revision with the observer `use`
  ([DATA-MODEL.md](DATA-MODEL.md) § Claude login revisions). The snapshot no
  longer decides what goes live, so a claude switch gives no stale-snapshot
  warning. It warns instead when kae has recorded that the selected login was
  rejected and the login has not changed since, the state `kae ls` shows as
  `No longer valid`: the text is that of `kae ls`, naming
  `kae relogin claude <account>`, it rides in the claude result's `warnings`, a
  `--dry-run` included, and the switch goes on with its exit code. Only with such a
  record does kae look the item up here, by its modification time and never its secret. The check of the selected generation resolves its directory as
  `kae use -i` does, so when kae's isolation root is a symbolic link to another
  place the switch stops with exit `10` and `cannot verify the selected Claude
  login directory`, as `kae use -i` does.

  **Elsewhere, Claude switches by copying the saved login.** Only the managed
  relogin enrolls a managed login, and it runs only on macOS
  (§ Named Claude relogin). On every other platform, Linux included, a shared
  claude switch, its `--dry-run` and the claude target of `kae run -s` and of
  profile switches and runs copy the snapshot as for every other tool, through
  `claude-file-patch` ([ADAPTERS.md](ADAPTERS.md) § Claude Code): `/claudeAiOauth`
  in `~/.claude/.credentials.json` and `/oauthAccount` in `~/.claude.json`. They
  need no managed login, so they never stop with `managed_login_required`, and
  they never write the user settings reference or its `real-home` record. The
  recaptures and the stale-snapshot warning below apply to claude as to other
  tools. A route that does need a managed login there, such as a binding that opts
  into one, stops with `managed_login_required`; its message says that managed
  logins are enrolled only on macOS and names no re-login.

  **Claude recaptures only while the global item is live.** While the user
  settings name a login, a claude switch recaptures nothing from the global
  item, into the account it leaves or the one it selects. Ordinary claude does
  not read that item then, and `~/.claude.json` names the account the reference
  selects, not the owner of the login the item still holds, so a recapture would
  file one account's login under another's name. The recaptures below run for
  claude only while the entry is absent or empty, which selects the global item:
  at the first switch by reference, and after a rollback that put that state
  back. The managed login is not recaptured into the snapshot either: it is an
  independently issued login ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md)
  § Harvesting before a write or a delete), and the snapshot stays the copy that
  recovery restores.

  **Codex says when only its runs hold the newer login.** `kae run codex <account>`
  renews a login of its own (§ Codex shared-config relogin), and nothing copies it back.
  When a codex switch applies a snapshot whose access token has expired, or has reached the
  time at which login maintenance would renew it, and the account's shared-config login is
  the later one of the same owner ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Ordering
  two copies of one credential), the switch adds a warning that names `kae relogin codex`,
  the re-login of the now active account. It copies neither login and still exits `0`. With
  time left on the snapshot, and when kae cannot compare the two, it says nothing.

  **Codex refuses a login that holds more than one.** A codex login whose `auth.json`
  (or keychain item) carries `other_sessions`, the second saved login of codex's
  `chatgpt_account_switching` feature, is not one account's login, and a whole-file
  switch would move the other account's refresh token away or in. `kae use` and its
  `--dry-run`, and `kae run -s`, therefore check the saved login they would apply
  and then the live login they would replace, and refuse with exit `10` before the
  backup and the first write; the message names which of the two holds it. Only a tool
  whose adapter can hold such a login is read, and only its credential artifact.
  `kae use -i`, `kae run -i` and `kae pin` write the saved login into a store of
  their own and refuse the same way, before they write, when the saved login holds one,
  and also when the store they would write already does. A refused profile bind
  behaves like the other bind refusals: a tool bound before the refused one may already
  be written. `kae use -i --dry-run` does not predict this refusal; `kae pin
  --dry-run` does. An empty `other_sessions` is no second login. A profile switch (or
  bare `kae use`, `--auto`) that holds such a codex fails whole with nothing written,
  as for any other refusal of a saved login; it is not dropped like a tool unsupported
  as a whole (§ Exit Codes), because the login at fault is one the user can change, as
  with a Codex store setting. The refusal comes after the wait for Codex turns, as the
  refusals of a saved login do. `kae run --shared-config` refuses a saved login that
  holds one, with exit `10`; it does not refuse the private home's own login, which
  kae does not move.

  Not refused: `kae rollback` and a restore of a preserved copy, which put a recorded
  copy back as it is, and a relogin or an app login copy, which replace a login only
  after its old document is kept in a preservation record or after a login copy that
  kae made itself ([ARCHITECTURE.md](ARCHITECTURE.md) § Adapter Interface lists the
  boundaries and these classes). Removing a bound or isolated store's login refuses a
  store that holds one before deleting, with the store remedy below: the caller skips
  that removal and reports it as a warning, and the exit code is unchanged; `kae unpin --purge` and a re-bind never delete codex's store today, because
  `kae unpin` keeps a file store and codex's keychain item is not bound to a directory,
  and `kae account remove` removes no store.

  The remedy depends on the side that holds the login. A saved login is replaced by
  logging in again: `kae add codex <account>`. A live login needs a sign-out in Codex,
  which revokes every saved login, including the one kae saved for the current account,
  and then `kae add codex <account>` for each account again. A store is signed out
  inside itself, with `CODEX_HOME=<store> codex logout` (the message quotes the path),
  or in the bound directory for a bound store
  ([ADAPTERS.md](ADAPTERS.md) § Live auth locations says why no narrower step exists).

  The same login is never filed as an account. `kae add` refuses it with exit `10` and
  writes no snapshot: with a login flow the refusal follows the flow, so the backup and
  the new codex login already exist, and without `--restore` that new login stays
  current; `--restore` puts the previous login back. Both recaptures, the switch-away
  one and the one after `kae run -s`, decline it as they decline a mixed login: the
  account's snapshot is left unchanged and the live login is kept in the backup, which
  the switch or the run then replaces, so it is no longer live. The message says to run
  `kae add codex <account>` if that account's saved login stops refreshing. A switch
  refuses before its recaptures, so the switch-away one meets such a login only when it
  appeared after that check.

  Before overwriting the live store, a shared switch **recaptures the
  currently-active account** (claude: only while the global item is live, above)
  when its live credential diverges from its snapshot
  (symmetric with `run -s`), so a later switch back applies the token that was
  live at switch-away rather than a stale capture. It is divergence-gated (no
  write when they match) and best-effort: it never aborts the switch, and it is
  skipped with a warning when the live state cannot be trusted as that account's —
  a logged-out tool, a live identity whose identifying keys name a different
  account (someone ran the tool's own login outside kae), a live identity that
  **differs** from the recorded one where kae cannot read either as an account record
  (so it cannot tell whose login is live — worded weaker than the previous case,
  because kae has observed a change and not an account), a live credential the owner
  comparison finds to be another account's than the snapshot it would overwrite (codex
  in [ADAPTERS.md](ADAPTERS.md) § Recapture attribution, claude's account and
  organization ids in § Claude Code; declined and worded like the login outside kae
  above, and for claude also when the live identity record is absent), a live
  credential that needs a re-login while the snapshot still holds a usable one, a
  live credential the
  snapshot **provably supersedes** (for a tool whose refresh token rotates single-use the
  older copy cannot refresh at all; for codex, an older login of the same owner), one kae cannot **order** against the snapshot
  because it carries no deadline kae can use, or a codex login that carries one
  account's tokens under another account's id (the conflict verdict of
  [ADAPTERS.md](ADAPTERS.md) § Resident processes).
  `keepSnapshotIdentity`, `liveOwnerDiffers`, `recaptureWouldDowngrade` and
  `credentialConflicted` are normative for the set — read them rather than this list.
  The freshness guard is one-directional: kae never prefers the older value. What it
  refuses is wider than "a dead credential over a working one" — a usable but *older*
  copy is refused too, and so is one kae cannot judge, which is reported as exactly that
  rather than as dead.

  **What a refusal costs, and where the copy goes.** Declining to recapture means the
  live copy is not preserved in the snapshot. A codex switch then overwrites the live
  store — so the refusal names the backup this switch already took, which holds that
  copy, and the two-step that turns it into an account of its own. A claude switch by
  reference writes no login and backs none up, so the declined copy stays in the
  global item and the refusal says only that the snapshot was left unchanged, with no
  backup and no two-step. A claude login of the account itself that kae could not save, such as
  with its snapshot lock busy, is reported with the backup and the pair that saves it from there.
  A codex login that
  mixes two accounts is the exception to the two-step: adopting it under any name files
  a login that is partly another account's ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md)),
  so its remedy says only that the backup keeps it and that an account whose login was
  overwritten may need a fresh codex login. A claude snapshot whose saved credential
  names another account than its identity record declines its own account's later
  logins the same way; `kae relogin claude <account> --scope global` replaces that
  credential (§ Named Claude relogin). Only readable
  identities that *agree* let the recapture proceed; two payloads kae cannot read that
  are byte-identical are treated as agreement, deliberately, because a login always
  rewrites the identity (see § kae run Semantics for what happens when it does not).
  The owner comparison is the other way round: it declines only on a value it reads
  on both sides and finds different, so a login it cannot judge goes on to the guards
  that follow it.

  **The target's own later login.** When the global item is live (above) and the
  live claude login is the target account's own and later than its snapshot, the switch refreshes the target's
  snapshot from it and keeps it live instead of applying the older snapshot over it.
  stderr says `refreshed claude/<account> snapshot from the live store, which holds a later login of that account; the switch keeps it live`,
  the target's stale-snapshot warning describes the refreshed snapshot, and the
  switch-away recapture skips that tool. Every form above that switches does this,
  `--auto` included; [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Recapturing the
  switch target's own live login owns the conditions. A codex switch does the same for a
  live login that names the target's owner itself. `--dry-run` does not simulate
  it, so a dry-run can show a stale-snapshot warning the real switch would not.

  **The target's account store.** On macOS, before its backup, a claude switch reads the
  target account's own credential store, which the account's bound directories and
  isolated homes read and refresh. When that store holds a later login of the account
  than its snapshot, the switch saves it into the snapshot and goes on: it copies no
  login, so the store and the global login never hold one login between them. Elsewhere
  the switch copies the snapshot and neither reads nor saves the store, so
  `results[].account_store` is absent there. `--dry-run` reads
  the store and saves nothing; `results[].account_store` reports what the check found.
  `kae run -s` reads the store the same way and goes on (§ kae run Semantics).
  The credential's recorded owner must also match the snapshot's before
  kae saves it. [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking the switch
  target's account store owns the conditions.

  If the account being switched **to** needs a re-login (expired with no usable
  refresh token, or emptied by the tool), kae warns, except for claude (above),
  and still proceeds; a snapshot whose refresh token is still usable proceeds
  silently — the tool self-refreshes.
  Warnings go to **stderr, before anything is applied**, so they survive a pipe and
  `--quiet` (which suppresses the success report, never a warning), and a switch of
  several tools closes with one roll-up line naming those that need a re-login. The
  exit code stays `0` — the switch itself succeeded. The same warnings also ride in
  each result's `warnings` array for `--json`. A Claude switch on macOS under the
  Keychain driver also warns when a plaintext `.credentials.json` exists in the real
  home's `~/.claude` or the target account's credential store: Claude started
  without Keychain access runs on that file, not on the account the switch selects
  (§ Recovery guidance, **Plaintext Claude credential**). The check is the existence
  test of `plaintext_fallback` (§ `kae doctor --json`): a stat that reads no content
  and starts no process, with one warning per file naming its path and never a token,
  id or email. A dry-run reports it too, and so does the `--auto` hook form, like
  every other switch warning. The switch does not remove or move the file; a kae
  launch of Claude does (§ kae run Semantics).
  Only `kae use` / bare `use` recapture *the real store*; `use -i` / `pin` / `run -i` write kae-owned isolation
  dirs and never touch it — but they do write the account snapshot when they harvest
  a newer credential out of a directory's own store (§ kae pin).
- `--isolated` / `-i`: point every terminal at a per-account private home
  **without touching `~/.claude`**. kae prepares
  `isolation/global/<tool>/<account>/` (docs/DATA-MODEL.md) and writes a
  kae-owned global mise fragment `~/.config/mise/conf.d/kagikae.toml` exporting
  `CLAUDE_CONFIG_DIR` / `CODEX_HOME`, regenerated from `state.json synced`. For a
  tool whose credential can move on its own (claude) the fragment exports that
  variable too, pointed at the **account's** credential store — the same one the
  bound directories of that account read unless they use its managed login, so a globally isolated home is not a second
  copy of a credential that only refreshes once ([ADAPTERS.md](ADAPTERS.md)
  § Per-account credential store). `kae run -i` adds the same pair to its child.
  claude and codex only; a profile that also maps a tool with no home-isolation
  env var (agy, opencode, cursor, copilot) skips it with a warning and isolates
  claude/codex only — a single explicit unsupported tool exits `5`. Requires
  global `mise activate` (otherwise kae warns and prints the `export` line).
  Teardown is `-s` / bare `kae use`.

  The materialize → `state.synced` → fragment update holds the exclusive side
  of a per-tool isolation-lifecycle lock. This serializes it with an account
  rename and with another `use -i` for that tool, while unrelated tools remain
  independent. A busy lifecycle lock exits `4` (`lock_busy`).

  When the global record names the Claude account `use -i` selects again, the
  global home stays on that account's
  [managed login](ADAPTERS.md#managed-login-source) and adopts the selected
  generation under the account's shared relogin and native leases. That `use -i` fails
  rather than fall back to the credential store: with exit `10`
  (`managed_login_required`) when the account has no selected managed login,
  with exit `10` when the selected generation does not sign in as the
  account (`ownership_mismatch` for another account, `ownership_unverified`
  when it names none; both name
  `kae relogin claude <account> --scope shared-config`) or when the capture
  records no identity (`ownership_unverified`, naming the login that captures
  the account again and never the managed relogin, which stops at the same
  check, so the report has `recapture` (§ Output Rules) and no
  `relogin_command`) or saved one that kae cannot read now (`login_unverified`,
  § Output Rules), and with exit `4` (`lock_busy`) while a selection
  change holds the lease. While the user settings name a managed login, that
  login is `kae add claude <account>`. It refuses the active account, so that
  one needs another account with a managed login to switch to first; if there
  is none, add one with `kae add claude <other>`, then
  `kae relogin claude <other>`. Otherwise the login is
  `kae add --restore claude <account>`, which keeps the active account's
  login live, or `kae relogin claude` for the active account.

  `kae pin` of a Claude account that has a managed login refuses a selected generation the
  same way. Its
  `--dry-run` reads no secret backend and leaves a capture without a recorded
  identity digest to the apply; `kae pin --expect-plan` checks it under the pin
  lock before the pin record is written, so that refusal leaves the binding
  unchanged.

**Resident processes (codex).** codex's managed daemon, the ChatGPT desktop app and
long-running codex sessions may keep using their previous account after kae rewrites
the live credential ([ADAPTERS.md](ADAPTERS.md) § Resident processes). For a switch
that writes codex's real home (a shared `use`, explicit or bare), kae reconciles
them as follows; tools without resident processes are unaffected.

A manual shared switch that applies a Codex account checks the real-home
managed daemon when its socket exists and the command may restart it. This
includes `kae use codex side`, `kae use side`, and `kae use -P side` when the
profile selects Codex and is being applied. Kae waits up to five minutes until
the daemon runs no turn. Text mode announces verified active work on stderr and
repeats with elapsed time at least 30 seconds apart while checks still find
active turns. Native displays elapsed time during the verified wait and can end
it with an interrupt (`codex_turn_wait_canceled`).

A daemon that cannot be identified or read, or that was replaced or started
meanwhile, is checked again from the start every second, and the switch stops with
`codex_turn_status_unavailable` after 30 seconds without a readable result. Kae
does not announce this as waiting for a turn; after five seconds text mode says
once on stderr that it is checking again. [SECURITY.md](SECURITY.md) § Active Codex
turns before a shared switch owns what counts as a running turn, what makes a
check unreadable and which answers end it at once.

Under the switch lock kae checks the daemon and its turns again before creating a
backup, for up to ten seconds in all. A daemon that replaced the first one or
started since passes on its own answers, and kae plans its restart from the
account it holds. An interrupt stops a switch that Native runs with its progress pipe
only until this final check ends, also while kae waits for that account. The switch
ignores a later interrupt, which therefore cannot stop it between the backup and the
last write. Hooks, previews, isolated switches and `--no-restart` skip both checks.

These refusals stop the entire switch, including the other tools in a profile,
before backup, credential or state writes.
The command exits with code `10` and reports `unsafe_refused` in JSON with a reason:

- `codex_turn_started` if the final check finds active work.
- `codex_turn_status_unavailable` if Kae cannot verify the daemon or its turn
  status within the limits above, or the socket disappears and stays away.
- `codex_turn_wait_timeout` or `codex_turn_wait_canceled` if the wait times out
  or the check is canceled.

The text message of each refusal ends with its next step: retry after the work
finishes, or run the same command with `--no-restart`. That run skips both
checks and leaves the managed daemon and the ChatGPT app running; their sessions
keep the previous account until they restart.

The daemon can accept a new turn after the final read. The checks cover only
sessions on that daemon. To give an active turn time to finish, leave its
terminal open and avoid submitting new work while the switch runs. Codex can
refuse to reopen a thread across accounts when its account-bound resume check
is active.
When the daemon and saved login both provide verified user and workspace
identifiers, their comparison also distinguishes users in the same workspace.
Older responses that omit the user identifier retain workspace-only comparison.

A direct terminal started with `codex --no-daemon` is outside the managed
handoff. In a loopback trial with Codex 0.173.0 (2026-12-02), a fresh direct terminal used the
selected login while the original terminal kept its outgoing login. To use the new account in a direct session, exit
the terminal session once the turn ends, then run
`codex --no-daemon resume <session-id>` to reopen that conversation.

1. **Probe, before anything is written.** Without a lock, kae looks for the daemon
   socket of the real codex home. It connects to the daemon only in a run that may
   restart it, one that none of `--dry-run`, `--no-restart` and the hook shape
   suppresses (below): such a run asks the daemon which account it holds, compares it
   with the account the switch will leave live, and reads `absent` (no daemon
   socket), `matches`, `differs` (the daemon holds another account, or answers that
   it holds none — `account` null with `requiresOpenaiAuth` true — while the
   credential names one) or `unknown` (the socket exists but kae could not read the
   daemon's answer, which includes `account` null without `requiresOpenaiAuth` true,
   or the credential it is compared with names no account, as an API-key login does,
   whatever the daemon answers; [ADAPTERS.md](ADAPTERS.md) § Resident processes has
   the shapes). A daemon that has just started can answer late: such a run waits up to
   ten seconds, and after two it says so once on stderr
   ([SECURITY.md](SECURITY.md) § Resident processes has the rules). A run that cannot
   restart the daemon connects to nothing and reads `absent`, `present` (the socket
   exists; kae did not ask the daemon anything) or `unknown` (the declared path resolves to something other than a socket owned by
   the current user, or cannot be resolved). It also asks whether this command
   changes codex's account at all: it does when the live credential and the target's
   name different accounts. When either names none or cannot be read,
   byte-identical credentials count as no change and anything else as a change, so a
   switch kae cannot judge still gets the warning of step 6. Only when it does, kae
   asks whether the ChatGPT app is running (macOS only): an app that keeps the
   account it already holds needs nothing. Only a run that may restart the daemon
   connects to it; why, and what a connection does to the daemon, is
   [ADAPTERS.md](ADAPTERS.md) § Resident processes (client name). Such a run
   connects once more in step 4's post-switch check when it does not restart the
   daemon.
2. **Notice, before the write.** What kae is about to do goes to stderr ahead of the
   transaction, under the warning rules of § Output Rules, in the lines
   **How the lines read** below sets out. `--dry-run` stops here:
   it writes nothing and reconciles nothing, its notice goes to stderr as a real
   run's does, and its plan carries the `planned` outcome. A run that waited for a
   busy lock probes again once it holds the lock, acts on that answer and says only
   what it has not said yet; it keeps the lock while it waits for that answer.
3. **The transaction** applies the switch ([ARCHITECTURE.md](ARCHITECTURE.md)
   § Switch Transaction), including the teardown of global isolation.
4. **Restart, after the locks are released.** When the daemon `differs` and nothing
   below suppresses it, kae runs `codex app-server daemon restart` with `CODEX_HOME`
   set to the real codex home — never the value a bound directory exports — and
   reads the report the command prints on stdout. It does not connect to the
   restarted daemon: upstream's restart returns only once the new daemon answers,
   and the new daemon reads the login on disk when it starts
   ([ADAPTERS.md](ADAPTERS.md) § Resident processes, restart and client name). The
   outcome is `restarted` when the command exits 0 and its report reads `status`
   `restarted` with a `socketPath` that is the socket kae looked for (compared after
   resolving symlinks), `restart_unverified` when it exits 0 but its report cannot
   be read or names another socket — kae does not check which account the daemon
   then holds, in either case — `restart_failed` when the command cannot be started
   or exits non-zero, and `restart_pending` when it has not finished within 30 s.
   kae then stops waiting and leaves the command running, never killing it. The
   command runs in a session of its own, so the interrupt (Ctrl-C) and hangup of
   kae's terminal do not reach it: one that ends kae while it waits, which then
   reports nothing, leaves the command running too. Upstream's restart stops the old
   daemon, waiting up to its `shutdownGraceSeconds` (60 s by default, 0 to 300 s)
   for running tasks before it forces the daemon down, and then starts the new
   daemon itself (upstream source at rust-v0.160.1, read 2026-10-06), so a command
   killed midway could leave no daemon running. A command kae left running was seen
   to go on and start the new daemon after kae returned, interrupting a task that
   ran past the grace (codex 0.160.1, 2026-10-06). A failed, pending or unverified
   restart is a warning: the switch stays applied and is not rolled back, and the
   exit code stays `0`. When the transaction failed or rolled any tool back, there
   is no restart. A profile switch reconciles once, after the whole transaction.
   Which sessions go through the daemon, and what a restart did to them, is in
   [ADAPTERS.md](ADAPTERS.md) § Resident processes. What is still open is in [ROADMAP.md](ROADMAP.md) § Current work order.

   **Post-switch adoption check.** An applied switch that wrote codex's real home
   then records the first adoption probe for § Session adoption after a switch.
   After a `restarted` outcome kae still does not connect to the new daemon: it
   records the new process generation from the daemon's PID file and process start,
   because the new daemon read the login on disk when it started. When this run
   connected in step 1 and did not restart the daemon, kae connects once more with
   the same fixed requests, reads the account the daemon holds, and disconnects.
   A run that did not connect in step 1 (`--no-restart`, the hook shape) does not
   connect here and reports `unverified`. A `restart_pending`, `restart_unverified`
   or `restart_failed` outcome, or a probe without an answer, reports `unknown`
   without another connection. The check runs once per switch; later readings are
   manual.
5. **The ChatGPT app**, when it is running and this command changed codex's account:
   kae asks on the terminal, default No:
   `Quit and relaunch ChatGPT now? Running tasks will be interrupted. [y/N]: `. The
   Japanese rendering is the short question [L10N-JA.md](L10N-JA.md) fixes for this
   prompt. `--yes` answers yes without asking, on a terminal or not. On yes, kae
   first asks again whether the app is running: an app the user has closed since the
   probe is left closed — kae does not start an app the user quit — and one kae
   cannot tell about is treated as below. Otherwise kae asks the app to quit, waits
   for it to stop running (every 250 ms, at most 20 s counted from the quit request,
   so an app slow to answer it shortens the wait rather than extending it), and
   relaunches it only once it has stopped. It never forces the quit: an app still
   running at the deadline is left running with a warning, and kae does not relaunch
   it if it quits later. An app with a running task did answer the quit with a
   confirmation dialog when observed (2026-10-06). When macOS refuses
   kae permission to control the app, kae says how to quit and reopen it by hand. An
   app that is not installed counts as not running. When kae cannot tell whether the
   app is running at all, it warns and does nothing to it. Without `--yes`, a run
   that cannot ask — no terminal, `--json` — warns instead.

   **While a ChatGPT app that `kae app open` started is running, kae sends neither the
   quit nor the open**, because macOS addresses both by bundle id and either could
   reach that app. It asks nothing, warns, and names the way by hand: quit the
   shared ChatGPT app, then `kae app open codex`. kae checks this when it plans the step,
   again after the consent, and again between the quit and the relaunch; in the last
   case the shared app stays closed and the warning says so. An app kae cannot tell
   about counts as running (§ kae app Semantics), and so does one that another kae
   command is opening, removing or giving a login, which kae tells without waiting for it.
6. **Sessions.** When a switch changes codex's account, kae counts the codex
   processes on a terminal that the switch does not move, and says so before the
   write, under `--dry-run` and in the hook shape too. The switch goes on and the
   exit code stays as it is: such a conversation is not interrupted, it keeps the
   account it started with. One process counts once, whatever conversations and
   subagents it has open. It counts
   - as **staying** when its codex home is the real one and it has a conversation
     open itself, so not through the managed daemon (`codex --no-daemon`, for
     example). The warning gives the number and how to move one to the live
     account: exit it once its turn ends and, in the same directory, run
     `codex --no-daemon resume <session-id>`;
   - as having **its own login** when its codex home is another one or its working
     directory is inside a directory bound for codex: `kae run` and isolated
     homes. A note says that these keep their account, as intended;
   - as **unknown**, with a warning of its own, when its open files do not tell the
     home.

   A process on the real home without an open conversation of its own is not
   counted: it goes through the managed daemon or has not started one. A
   `codex --no-daemon` that has not started one is left out although a message sent
   there still runs on the account it started with; exit it and start codex again.
   A codex started in a bound directory without the binding's environment counts as
   having its own login although it uses the real home's. Processes
   without a terminal are not looked at: the managed daemon, the ChatGPT app's
   server and a `codex exec` in the background. Neither are codex's helper
   processes. A `kae run --env codex` counts as staying, because it uses the real
   codex home. How kae reads this, and what it does not read, is in
   [SECURITY.md](SECURITY.md#process-list); the files are in
   [ADAPTERS.md](ADAPTERS.md) § Resident processes.

   When kae cannot read the process list or the open files within two seconds,
   when more than 64 such processes run, or on a platform other than macOS and
   Linux, the switch gives two fixed warnings
   instead: codex sessions started before the switch and not connected to the
   managed daemon may keep using the previous account; and a `kae run` session
   keeps its account, while `codex --no-daemon resume <session-id>` moves a
   `codex --no-daemon` session. `kae add` and `kae rollback` do not count and give
   the first of the two when they changed codex's account. A staying session's
   token refreshes after a switch are described in [ADAPTERS.md](ADAPTERS.md)
   § Resident processes; kae does not detect a refresh in flight across the switch.

Nothing is restarted or quit, and a warning names the manual step instead, when:

- `--no-restart` is given (`use` in every form, `add`, `rollback`);
- the run is the hook shape, `--auto` (the mise enter hook runs
  `kae use --auto --quiet`). `--yes` does not change this. `--quiet` alone is not
  the hook shape: it changes output only, so a bare `kae use` or `kae use --quiet`
  typed by hand reconciles like an explicit switch;
- `--dry-run` is given (step 2).

A daemon that reads `unknown` is never restarted on a guess; kae warns that it
could not read the daemon's account and names
`codex app-server daemon restart`. A daemon that reads `present` is reported as
the daemon's `outcome` below says. `absent` and `matches` print nothing. A socket
upstream has moved also reads `absent`, so the switch is silent about it;
`resident_drift`'s `daemon version` half reports that case.

**The manual step.** Every warning that names the manual restart names it as
`codex app-server daemon restart`, or as
`CODEX_HOME='<real codex home>' codex app-server daemon restart` when the shell kae
runs in resolves another codex home — it exports a bound directory's or a global
isolation's `CODEX_HOME` — because the bare command typed there would restart
that home's daemon instead. The prefix is the POSIX shell form of a variable
assignment for one command, as bash and zsh read it.

The daemon's `outcome` is `none` for `absent` and `matches` and `warned` for
`unknown`; for `differs`, and for `present` when this command changes codex's
account, it is `opted_out` under `--no-restart`, otherwise `warned` in the hook
shape, otherwise `planned` under `--dry-run`, otherwise what the restart of step 4
settled (a `present` daemon is never restarted, since only a run that cannot
restart reads it). That `present` daemon gets the same lines as one that
`differs`: kae did not ask it, so a daemon that already holds the target account
gets them too. `present` when the command does not change the account is `none`
and prints nothing.

The ChatGPT app's `outcome` by condition, for a run where the app is running and
this command changed codex's account:

| Condition | `outcome` |
|---|---|
| `--no-restart` | `opted_out` |
| hook shape (`--auto`), with or without `--yes` | `warned` |
| an app that `kae app open` started is running, also under `--dry-run` | `warned` |
| `--dry-run` | `planned` |
| no terminal or `--json`, without `--yes` | `warned` |
| asked and answered no | `declined` |
| consented, but no longer running when kae asks again | `none` |
| quit observed, then relaunched | `relaunched` |
| quit observed, then an app that `kae app open` started is running | `warned` |
| quit observed, `open -b` failed | `relaunch_failed` |
| still running at the deadline | `quit_timeout` |
| macOS refused permission (`-1743`) | `quit_denied` |
| the quit request failed otherwise | `quit_failed` |

When kae cannot tell whether the app is running, at the probe or when it asks again
after consent, the entry is `observed: unknown`, `outcome: warned`, whatever the
condition.

**How the lines read.** Each line is one `kae: note:` or `kae: warning:` line,
except the success, which sits under the command's result line:

- Before the write, one note says what kae will do to the daemon and the ChatGPT
  app together, naming only what it acts on: the restart it owes, and the app it
  will ask about or, under `--yes`, quit and relaunch. Under `--dry-run` the same
  note says what the run would do, and the app's consent is judged as a real run
  would judge it, so a dry run that could not ask gets the warning below too; the
  app's `outcome` stays `planned`.
- `--no-restart` and the hook shape give one warning for both instead, with the
  manual steps: the restart command for the daemon, quitting and reopening for the
  app.
- A daemon whose account kae cannot read, an app kae cannot tell about, and an app
  it cannot ask about (no terminal, `--json`, without `--yes`) each get a warning
  of their own.
- A daemon kae connected to and does not restart — one that reads `matches` or
  `unknown` — gets a warning, naming the manual restart, when the `userAgent` of
  its answer to `initialize` begins with `kae_probe/`: kae became the daemon's
  originator ([ADAPTERS.md](ADAPTERS.md) § Resident processes, client name). kae
  prints nothing of the `userAgent` itself. A daemon kae restarts (`differs`) gets
  no such warning; a restart that fails or is still pending already names the
  manual restart.
- After the transaction, every outcome but the success is a line of its own, as it
  settles: `restart_unverified`, `restart_failed`, `restart_pending`, `declined` and
  the quit outcomes are warnings naming the manual step, and `none` for an app
  closed meanwhile is a note.
- The success — a daemon `restarted`, an app `relaunched`, or both as one line — is
  held until the command prints its result, and then goes to stderr, indented and
  without a prefix, right after the line of that result: `Switched codex -> <account>`,
  `Captured codex/<account> ...` (which `kae add` prints after the reconcile), or
  the codex item of `kae rollback`. A run that prints no result line (`--json`,
  `--quiet`) says it as a `kae: note:` line instead. An interrupt before the result
  line says nothing of a success that had already happened.
- Which words a line uses, and where it names the command, is set by
  `internal/cmd/resident_wording.go`, whose doc comment states the rules.

**Reporting.** The notices and outcomes go to stderr, not stdout, so `--quiet` does
not suppress them, and they never change the exit code. With `--json`, each result
carries them in `residents` (§ `kae use ... --json` (the switch report)), and no
prompt is shown. The warning that kae became the daemon's first client is the
exception: it goes to stderr only, and nothing in the JSON report carries it. Only
the global, real-home codex daemon is concerned: `use -i`, `run -i` and `pin -i` run
codex under their own `CODEX_HOME`, which has its own daemon socket, and kae neither
probes nor restarts those. `kae run -s` writes the real codex home for the child's
lifetime and is outside this reconcile: its child runs under the real `CODEX_HOME`,
so a codex session it starts reaches the global daemon if it uses the daemon at all.
Whether a session in a `pin -s` directory reaches the global daemon is not measured
([ROADMAP.md](ROADMAP.md) § Hardening backlog — daily-use robustness).

**Open Claude conversations before a switch.** Claude binds a conversation to
the account and organization it started as, and after a switch an open one can
stop at Claude's account choice before it sends (observed with Claude Code
2.1.346, 2026-12-14).
Before a shared `kae use` that changes the live Claude account writes anything,
kae counts the open conversations that may stop. It compares each conversation's
owner with the target account and looks for an approval of that move in the real
home's configuration. The form can be `kae use claude <account>`, a profile or
a bare `kae use`. The count says that conversations may stop, not that they will:
a conversation whose owner lacked an approval was also seen to continue.

When at least one may stop, kae switches nothing and exits `10` with the reason
`claude_account_choice`. The refusal covers the other tools of a profile too. It
gives the count, each unapproved pair by label, and the command that writes their
approvals: `kae approve claude`, with `--cross-organization` when a pair crosses
organizations. That command covers every other pair of registered accounts too;
`kae approve claude <from> <to>` writes one pair only. An owner that is not a registered account has no such command.
`--force` switches anyway and warns with the same count. `--yes` does not stand in
for it, as it does not for `kae account rm --force`. With `-i` it is a usage error,
because an isolated switch reaches none of these conversations.

- **The question on a terminal.** Without `--dry-run`, `--json` or `--force`,
  `kae use claude <account>` first shows the approvals it lacks and asks once
  whether to write them, with the same write as
  [`kae approve claude`](#kae-approve-semantics). They are the move from the live
  account, also when no conversation is open, and one per owner of a conversation
  that may stop, all inside one organization. Yes writes them, and only
  conversations still without an approval count. After no, or a failed write (a
  warning), kae stops if a conversation may stop and otherwise switches. When a
  pair across organizations or an unregistered owner would stop the switch
  anyway, kae asks nothing. A live account kae cannot match is labelled "the
  current account". An approval is written before the switch, so it stays when the
  switch itself then fails. The profile forms never ask.
- **The hook shape** (`--auto`) warns and switches. A refusal would fail again
  each time the shell enters the directory; after the switch the recorded
  accounts match, so the next run says nothing.
- **`--dry-run`** reports the count as a warning and exits `0`.
- **What kae cannot judge never refuses a switch.** A conversation whose
  transcript or owner it cannot read, every conversation of another owner when the
  approvals are in an unknown format, and a target whose saved login names no
  organization count as unknown, with a warning. A registry that is
  unreadable or longer than kae reads, or in which the record of a live process
  is unreadable, is a warning too. A missing registry directory means that no
  Claude that keeps one has run, and says nothing. With the user's own
  `CLAUDE_CONFIG_DIR` set to another directory than `~/.claude`, the switch edits
  that directory's configuration while kae reads the registry and the transcripts
  under `~/.claude`: kae checks no conversation, reports the registry as
  `unavailable`, warns that the conversations of that directory were not checked,
  and switches. Off macOS kae cannot match
  the registry's processes; JSON reports `unsupported` without a warning.
- **The same account is never checked.** When the live login already is the
  target's account and organization, kae reads no conversation. A conversation
  whose owner is the target does not count. `kae add`, `kae rollback`, `kae use -i`
  and the switch inside a re-login make no such check.

The open conversations are the running sessions of the
[session registry](#claude-sessions), which `kae run` launches share. kae leaves
out a session only when it can show that the session has a login of its own:
its working directory is inside a directory bound for claude, or the process list
has it as a direct child of a running `kae run` that keeps its launch guard
([SECURITY.md](SECURITY.md#process-list)). Sessions of an isolated home keep
another registry. Every other session counts, which includes some the switch
does not reach: one launched with `kae run -s` or `kae run --exec`, one inside a
shell that `kae run claude` started, and one with its own `CLAUDE_CONFIG_DIR` or
an API key. A Claude started inside `kae run codex` uses the real home's login
and counts. Two sessions the switch reaches are left out: one started in a bound
directory without the binding's environment, and a `claude` that
`kae run codex <account> -- claude` starts directly. The check is one reading,
repeated after a wait for Codex turns; a conversation opened later is not
covered.

**Stop counts beside switch candidates.** Commands that list Claude accounts to
choose from show the same count for each one: what the check above would find for
a shared `kae use claude <account>` now. They are `kae quota pick` (§ Account
recommendation), the watch's `launch_candidates` (§ Watch launch candidates) and
`kae ls` (§ kae ls Semantics). The count changes no order, recommendation or exit
code, because a new launch is not stopped. The Native global switch candidates
show the same count ([desktop/DESIGN.md](../desktop/DESIGN.md)). For the
candidates of `kae use` itself, `kae ls` shows every account's count and
`kae use --dry-run` the target's; Tab completion shows none. In JSON a Claude row carries
`account_choice` with these members:

- `conversations`: how many may stop. It is `0` when kae checked every open
  conversation and none may, and absent when kae found none that may stop but
  could not check some. Two rows are `0` whatever `registry` says: the account
  the real home is signed in to, since switching to it changes no account, and
  every row when the registry directory does not exist (no Claude that keeps one
  has run), which `registry` reports as `unavailable`. Above `0`, more may stop
  when `unknown` is above `0` or `registry` is incomplete.
- `unknown`, `registry`, `pairs` and `approve_command`: as in the switch report
  (§ `kae use ... --json` (the switch report)). When kae cannot locate the real
  home's Claude configuration or open its secret store, every open conversation is
  `unknown`.

A row without `account_choice` was not checked. With no open conversation, and
off macOS, kae reads no saved login for the count; otherwise it reads the saved
identity of each listed account, once per command together with the listing.
Off macOS no row has `conversations`. Human output says when a counted pair
crosses organizations.

## kae approve Semantics

`kae approve claude [<from> <to>] [--cross-organization] [--dry-run] [--yes] [--json]`
writes account-move approvals into the real home's `.claude.json` in the form Claude
Code records when a person chooses not to be asked again for a pair
([ADAPTERS.md](ADAPTERS.md) § Verified Upstream Versions). An approval kae wrote
for a pair in one organization let an open conversation continue under the
other account without Claude's account choice (Claude Code 2.1.346, 2026-12-14).
That trial moved from the starting account to the other one only; whether the
opposite direction takes effect is not yet verified, and neither is a pair across
organizations ([ROADMAP.md](ROADMAP.md) § Current work order). It pairs
every registered Claude account with every other one in both directions, from
the account and organization in each saved login. Pairs in one organization are
written by default; pairs across organizations only with
`--cross-organization`, and they are marked on the confirmation screen. An
account whose saved login names no organization forms no pair and is reported.
Pairs the file already approves are left out.

Naming two registered accounts, `kae approve claude <from> <to>`, plans only the
directed pair from `<from>` to `<to>`; in the report that pair is in `pending`
or `approved`, and the other arrays are empty. The confirmation, `--dry-run`, `--yes` and `--json` work as for
every pair. A pair the file already approves is reported under `approved`, and
the command writes nothing and exits `0`. A pair across organizations without
`--cross-organization` writes nothing and is a usage error `64` that names the
flag, under `--dry-run` too. One account, more than two, or the same account
twice is a usage error `64`. An account that is not registered is `7`
(`not_found`). An account whose saved login names no organization, or two
accounts with the same Claude login, is `10`. `kae ls` names this form below
the counts beside switch candidates.

`--dry-run` reports the plan and writes nothing; a file the write would refuse
(below) is refused by the plan too. Without `--yes` a terminal
shows the pairs and asks `[y/N]`; outside a terminal, or with `--json`,
`--yes` is required (usage error `64`). A declined confirmation is `10` and
writes nothing. When there is nothing to write it exits `0` without asking.

The write takes the claude tool lock, reads the file again and adds members
only; [SECURITY.md](SECURITY.md) § Claude conversation owner and account-move
approvals owns its limits. An approvals value in an unknown format, a missing
file, a path that is a symlink, not a regular file, unreadable or over 8 MiB,
and a write that does not read back are `10`, each with its own message; a
file Claude changed during the write is `4`; a failure to write the file
itself is `1`. Text output lists the pairs written; `pending` and the count
name the pairs the write added after reading the file again. Output names
accounts by label only, never by identifier or email.

`--json` prints `approve_report` (`kae schema`): `dry_run`, `pending` (the
pairs written, or under `--dry-run` to be written), `approved` (already
approved), `cross_organization` (pairs left out without
`--cross-organization`), each an array of `{from, to, cross_organization}` by
label, and `without_organization`, the labels of accounts without an
organization.

A shared-config run (`kae run claude <account>`) inherits each approval of the
real home into its private `.claude.json` at launch, member by member, and only
from a reading in the known format. When the private approvals are not in that
form, none is inherited and the launch goes on. An approval the real home
withdraws, or that becomes unreadable there, is removed from the private file
at the next launch. Approvals the run's store made itself are not inherited
records: a launch leaves them, but a relogin does not carry them into the new
store ([ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch).

## kae run Semantics

`kae run [-s|-i|--env] [-P <profile>] <tool|all> <name> [-- <cmd...>]` (or
`kae run [-s|-i|--env] <profile> [-- <cmd...>]`) executes the child with
inherited stdio and returns the **child's exit code verbatim** on
success; the exit-code table below applies only to failures before the child
starts and to a failed restore afterwards (which returns the kae error code of
the failure cause, with `kae rollback` guidance); an interrupted run is described
under **Interrupting a run that restores** below. `-P <profile>` is sugar for
`all <profile>` and takes no positional. A lone positional is a profile too, as in
`kae use <profile>`: `kae run <profile> -- <cmd...>` is
`kae run all <profile> -- <cmd...>`. So a lone tool name (`kae run claude`) is an
undefined profile: it exits `7` (`not_found`), as `kae use claude` does, and names
`kae run <tool> <account>` (§ Did-you-mean hints). Otherwise exactly one tool/account
pair is required. At most one of `-s`, `-i`, `--env`, `--shared-config`, and
`--relink-shared-config` may be set.

The child receives `KAE_ACCOUNT=<tool>/<account>` when exactly one
account is selected. Multi-account launches clear the inherited variable.
This label records the selection for a later resume. It does not prove
which credential the upstream process actually uses.
For a Codex shared-config launch, `CODEX_HOME` names the canonical private
home. See [Codex shared-config relogin](#codex-shared-config-relogin) for how
kae verifies both variables before using them to select a login target.

**Interrupting a run that restores.** While `-s` has something to put back, which
is every `-s` run except one of claude alone on macOS without the user's own
`CLAUDE_CONFIG_DIR`, SIGINT, SIGTERM and SIGHUP do not end kae between its backup
and the end of the restore. Kae waits for the child, then recaptures and restores as
after any other run, also when the terminal has closed and nothing can be printed.

- A Ctrl-C and a closing terminal reach a child in kae's process group from the
  terminal, and kae does not repeat them. A child that has left the group, as
  `timeout` does, gets them from kae. A signal sent to kae alone is passed on to the
  child. Kae cannot tell
  who sent one, so an interrupt that another process sends to a kae in the
  terminal's foreground is taken for a Ctrl-C and not passed on, and one sent to the
  whole process group can reach the child twice. A hangup that kae's parent sends to
  kae alone as the terminal closes is taken for the terminal's and not passed on.
- A Keychain dialog that nobody answers holds the run, and these signals do not end
  the wait; answer or cancel the dialog.
- A signal before the child starts keeps it from starting: kae restores and exits
  `128` plus the signal's number (`130` for a Ctrl-C). One during the recapture or the
  restore is dropped.
- A child that exits by itself after the signal keeps its exit code. A child that a
  signal ended gives `128` plus that signal's number, whoever sent it. In the other
  runs that kae waits for, such a child gives `255` and a Ctrl-C ends kae as well.
- A signal ignored when kae started, as SIGHUP is under `nohup`, stays ignored.

SIGKILL, SIGQUIT and a power loss still end kae without the restore; `kae rollback
--to <id>` with the run's backup (`kae backup list`) puts the login back.

**Keychain access before a Claude launch.** On macOS, when Claude's credential
lives in the Keychain (the default driver), every kae launch of Claude — `-s`,
`-i`, `--shared-config` including a managed login, and the login flows of
`kae add`, `kae add --restore` and `kae relogin` — first checks once whether the login
Keychain can be used without a dialog: `security show-keychain-info`, bounded to one
second, before any backup or state change. `kae relogin claude <account> --scope
shared-config`, whose managed login does not use the login Keychain from this
terminal, is not checked. Exit 36 ("User interaction is not allowed") means this
terminal's session cannot use the Keychain — one started from ssh or mosh, for example
— and Claude would run on a plaintext fallback instead
([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution). Kae then starts
nothing and exits `10` with reason `keychain_unavailable`, asking for a
terminal in the macOS login session, such as one inside a terminal server started
from the desktop. An ordinary `claude` does not pass this check; with
`kae statusline claude` set as its statusline, that warns instead (§ Claude
statusline input). Any other failure of the check, a timeout included, is reported on
stderr and the launch proceeds: it does not prove the Keychain unusable. Such a
failure is kept for this session as long as the statusline's answer (§ Claude
statusline input), so a launch within that time repeats the warning without asking
again. `--env` launches, the file driver and other platforms skip the check. The
result also refreshes the cached answer the statusline warning reads.

**Moving the plaintext fallback.** When the check of that launch answers that the
Keychain is usable, the launch then looks at each file the `plaintext_fallback`
check of § `kae doctor --json` reports. A cached answer never leads to a move. A
file is moved into a preservation record when all of these hold:

- `kae preservation restore` has not put it back (§ kae preservation Semantics).
- No other kae process is moving or restoring that file, and Claude's own renewal
  lock in its directory is not held.
- The Keychain item Claude reads for that store exists. kae looks it up by its
  attributes alone (`security find-generic-password` without `-w`).
- It is a regular file of at most 1 MiB, not a symlink.
- It is not in use: its access token expired at least 15 minutes ago and the file
  was not rewritten, or, without a date kae can read, it was last modified at least
  9 hours ago. A Claude process running on the file renews it before it expires,
  so a move can wait up to the access token's life, about 8 hours.
- It is not a registered account's login newer than kae's snapshot of that
  account, and kae could compare it with every registered account. kae keeps a
  newer login until it can import it
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Moving Claude's plaintext fallback into preservation),
  and each such launch warns that the file is kept and why.

Before it takes the lock, kae reads the file to check the conditions that need
no process — its type and size, the access token's expiry it reads from the file,
and its modification time — and it checks all of them again under the lock. A
file that passed them and was still left in place — a newer login, a missing
Keychain item, a comparison or a copy that failed — is remembered
([DATA-MODEL.md](DATA-MODEL.md) § State, `claude_plaintext_kept`). While it is
the same file, launches within an hour repeat the earlier outcome and its warning
without looking up the item or reading any account's payloads again.

The move saves the whole file and reads the copy back. It then renames the file
to `.credentials.json.kae-<id>` in the same directory, compares the renamed bytes
with the copy and deletes it. A file that changed after the copy, or whose
directory shows Claude's renewal lock after the copy, stays in place, and the
warning says which. A file written to the path after the rename stays for a later launch. A renamed
file left by an interrupted move is deleted by a later launch when its bytes match
its record, and kept with a warning otherwise. One warning names the path, the
record and `kae preservation restore <id>`. A failure is a warning too: the
launch proceeds and the exit code stays the child's. A launch has no `--dry-run`.
`kae doctor` lists the files a launch looks at, but not whether a launch would
move one. A Claude
process started later without Keychain access finds no file and asks for
`/login`. Such a session cannot restore the record either, because kae's secret
store is the Keychain. `--env` launches, the file driver, other platforms and the
login flows of `kae add` and `kae relogin` do not move the file.
A quota watch that the menu-bar app runs makes the same move at each scheduled
tick, under these conditions and with its own Keychain check
(§ Watch plaintext moves). Its decisions and the launches' share one memory.

Shared-config changes the home variables of the newly launched process and its
descendants. It leaves the calling shell's login selection in place. To change
a saved session's account, see [Resume a conversation under another account](#resume-a-conversation-under-another-account).

### Ordinary claude and codex launches

Start `claude` and `codex` by name for everyday use. `claude` follows the account
`kae use` selected without a kae launcher in front. An open Claude conversation uses
the new account from its next turn, unless it stops at Claude's account choice. A
Codex session on the managed daemon moves too, because kae restarts the daemon after
the switch (§ kae use Semantics). An ordinary `codex` goes through that daemon while Codex's
`daemon_auto_start` is on, as
observed on codex-cli 0.177.3 (2026-12-16).
A Codex session outside the managed daemon (`--no-daemon`, or automatic start off) keeps
the account it started with: exit it once its turn ends and, in the same directory,
run `codex --no-daemon resume <session-id>`.

A bound directory or an independent home keeps its own selection in a shell where
mise has loaded it. To keep one launch on a named account whatever `kae use`
selects, use `kae run <tool> <account>`. For Claude,
`kae relogin claude <account> --scope shared-config` signs in to the managed login it
uses, the first time and later. For Codex, when the saved login was captured from a
file, the first `kae run codex <account>` creates the private store from it, and
`kae relogin codex <account>` renews it afterwards; before the store exists it exits
`7`. A login captured from the Keychain runs in the account's independent home
instead ([ADAPTERS.md](ADAPTERS.md) § Codex shared-config launch). An app started
outside the shell uses its own authentication route.

**Default child**: with no `-- <cmd>`, a single-tool target runs that tool's
upstream binary (`kae run claude main` ⇒ runs `claude`; cursor ⇒ `cursor-agent`;
agy ⇒ `agy`), so opening a session under another account no longer needs the
redundant trailing `-- <tool>`. An explicit `-- <cmd>` still wins. A profile
(`-P` / `all`) target or a tool with no launchable binary has no single default
and still requires `-- <cmd>`, erroring (exit `64`) when it is missing.

- `-s` (the default for profiles and other tools), **for claude** on macOS: the child
  alone runs on the account's selected managed login, and kae changes nothing the global login or
  open conversations read: not the real user settings, the global login item or
  `~/.claude.json`. The child's `CLAUDE_CONFIG_DIR` names the directory of that
  managed login, the private configuration directory `kae run claude <account>`
  uses. Before the backup kae prepares it under that launch's leases with that
  launch's preparation (the links, the check of authentication settings, inherited
  approvals and trust, the recheck of the selection), but not that launch's sign-in
  status check or its refusal of authentication overrides in the environment: its
  own `.claude.json` keeps Claude's account record, existing settings, saved
  projects and sessions are linked from the normal Claude home, and approvals,
  trust, user-scope MCP definitions and notice acknowledgements are inherited
  ([ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch). A preparation that
  fails stops the run with that launch's exit, such as `4` (`lock_busy`) when the
  real home withdrew an inherited setting and other launches of the account run.
  Under the explicit macOS file driver the run holds the account's native lease
  exclusively until the child exits, so a quota read of the managed store or the
  maintenance job's deadline check returns `lock_busy` meanwhile.
  When the user's own `CLAUDE_CONFIG_DIR` (not a kae home) is set, the child keeps
  it instead and only the credential variable points at the login. kae passes a
  `claude` child `--settings` whose `env` names that login in
  `CLAUDE_SECURESTORAGE_CONFIG_DIR`, and sets the same variable in the child's
  environment. A `--settings` the command already has, as `--settings <value>`
  or `--settings=<value>` with inline JSON or a settings file path, is read and merged
  into one inline JSON value that keeps the command's other keys and `env` entries; one
  kae cannot merge (no value, a second `--settings`, a file kae cannot read, or JSON
  that is not an object or whose `env` is not one) stops the run with exit `10` before
  anything is written. Claude
  prefers `--settings` over the real user settings and the process environment
  (observed with Claude Code 2.1.346 and fictional credentials, 2026-12-14).
  Any other child (a shell, codex, a wrapper, a profile run such as `kae run -s -P
  <profile> -- codex`) starts as given, and a `claude` that it or a descendant starts
  by name runs on the same login, although an `env` entry for that variable in the
  real user settings (§ kae use Semantics) wins over the process environment. Before
  it takes its locks kae resolves the real `claude` on the `PATH` without its entry
  directory (for a mise shim, as the managed launch does) and makes its claude entry:
  `run-entry/` under the data directory, which holds only `claude`, a script that
  calls kae. The script names the kae on `PATH` when that is a link to this
  executable, since that name outlives an upgrade. When it is a mise shim that mise
  resolves to this executable, the script starts this executable while it exists
  and the shim only after it is gone, since a shim resolves per directory and a
  project that pins another kae would otherwise reach that one. Otherwise the
  script names this executable. Two kae processes that see different `PATH`s
  rewrite it in turn, each write whole. When `run-entry/` is a link, another kind of
  file or another user's, the run stops with exit `10` before its locks, naming the
  directory; remove it, then run the command again. It puts that directory first on the
  child's `PATH` and marks the child's environment with `KAE_CLAUDE_RUN_LOGIN`
  (the login), `KAE_CLAUDE_RUN_EXECUTABLE` (the real `claude`) and
  `KAE_CLAUDE_RUN_PID` (the run's process: its pid and, where kae can read it, its
  start time, so a later process that reuses the pid does not keep the mark
  applying). Under a mark whose run is still running, the entry `claude` merges
  the same `--settings` into its arguments as above, sets
  `CLAUDE_SECURESTORAGE_CONFIG_DIR` to the login, sets `CLAUDE_CONFIG_DIR` to the
  login's directory when it is unset or empty, and starts the real executable in
  its place. A `CLAUDE_CONFIG_DIR` that names another kae-owned Claude home stops
  that `claude` with exit `10`, since that home keeps its own login (a `claude`
  child of the run gets the login's directory in its place); the login's directory
  and the user's own value stay, as they do for a `claude` child; a `--settings`
  kae cannot merge stops that `claude` with exit `10`. Without a mark, or after its run has ended (a
  terminal multiplexer server started in the child outlives it), the entry starts the
  first other `claude` on `PATH` with its arguments unchanged and without the mark,
  and without `CLAUDE_SECURESTORAGE_CONFIG_DIR` or `CLAUDE_CONFIG_DIR` while it
  still names the run's login (a value of the user's own stays).
  It never starts itself: a `claude` on `PATH` that starts `claude` by name again
  reaches the entry once more each time, and after 16 entries in one chain of
  processes the entry stops with exit `10`.
  Every other kae command run in the child leaves the entry: it removes the mark from
  its own environment and the entry directory from its `PATH`, so a `claude` kae
  starts or checks on its own (a launch of another account, an isolated run, a
  relogin) is the real one and does not carry the outer run's login. A child such a
  command starts (the child of a run, the executor of a terminal-local Codex
  connection, the editor of `kae edit`) gets the mark and the entry back while the run
  is still running, unless that command points claude at a login of its own (a claude
  target or a claude launch), whose mark then applies: a nested `kae run -s codex
  <account> -- zsh` hands them on, so a `claude` started below it still runs on the
  run's login. A Codex app server that kae shares between terminals does not take
  them, since they would reach the other terminals' sessions: an interactive `codex`
  on the shared connection (not terminal-local, as with `tools.codex.terminal_local =
  "never"` or a Codex before 0.172.0) runs its commands in that server, so a `claude`
  they start runs on the login the real user settings name. On the terminal-local
  connection each terminal's executor runs them and takes the mark. kae changes no
  global `PATH` or shell configuration: only the child's environment carries the
  entry, and a `claude` child gets it too, so a `claude` its tools start runs on the
  same login. With no `claude` on `PATH` kae adds no entry; when mise cannot resolve
  its shim kae adds none and warns. The entry is reached only through `PATH`. A
  `claude` that bypasses it (started by absolute path, under a `PATH` without the
  entry, or in an interactive shell whose startup files put another `claude` before
  the entry) still inherits the child's `CLAUDE_CONFIG_DIR` and
  `CLAUDE_SECURESTORAGE_CONFIG_DIR`, so it runs in the login's directory on the
  run's login. With the user's own `CLAUDE_CONFIG_DIR`, or once a process removes
  those variables, it runs on the login the real user settings name. Under the user's own
  `CLAUDE_CONFIG_DIR` kae does not prepare the login's directory, so a `claude` the
  entry starts there after a process removed that value runs without the shared links.
  A wrapper `claude` ahead of the real one on `PATH` is what kae resolves as the real
  `claude`, so when it starts `claude` by name again, even after it removes its own
  directory from `PATH`, the entry starts the wrapper again each time until the
  16-entry stop; such a wrapper has to start the real `claude` by its path. A bypass
  is not detected while it runs. Claude records the account it runs on in the
  `.claude.json` of its configuration directory: on 2026-12-15 the `claude -p` child
  of a `kae run -s claude <account>` that used the real home rewrote `oauthAccount` in
  `~/.claude.json` to that account while it ran. kae therefore never writes back
  `~/.claude.json` after a run in the login's directory: a change there during the run
  comes from another process, such as a `/login` in another terminal, and stays. With
  the user's own `CLAUDE_CONFIG_DIR`, the record in that directory, which ordinary
  Claude reads too, is the run's to put back: when it changed during the run, kae
  writes it back as below and warns after the child that `claude` records there the
  account it runs on, so the run's `claude` most likely changed it. The warning does
  not change the exit code.
  An account with no selected managed login stops with exit `10` and
  reason `managed_login_required`, naming
  `kae relogin claude <account>`, as a switch does. When the account's capture
  records no identity, that error, or `ownership_unverified` when there is a
  managed login to compare, carries `recapture` instead of `relogin_command`
  (§ Output Rules); a saved identity that kae cannot read now stops it with
  `login_unverified`. kae checks
  that the managed login signs in as the account and holds that account's credential
  (§ Claude login of another account, **Who owns the credential**), holds its native lease shared for the
  child run, so the scheduled browser renewal of that account waits until the child
  exits unless the login is signed out, while a relogin that a person starts goes on
  and leaves the child on its store ([Claude shared-config relogin](#claude-shared-config-relogin)),
  and holds the claude lock
  throughout, as below. It reads the account's credential store as a switch does and
  files a later login there into the snapshot
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking the switch target's account
  store). After the child it recaptures nothing for claude, since the child refreshed
  the managed login, not the snapshot, and it writes back only the identity record
  of the user's own `CLAUDE_CONFIG_DIR`, from its backup and only when that record
  changed during the run. The child's status line reads the local login record of
  the child's configuration directory, so in the login's directory it records the
  account's windows, and with the user's own `CLAUDE_CONFIG_DIR` only while that
  record names the account (§ Claude statusline input).
- `-s` for every other tool, and for claude on every other platform, Linux included,
  where kae cannot enroll a managed login (§ kae use Semantics): the claude target copies
  its snapshot into the global login as below, the child runs on it with the claude
  configuration variables a bound directory exported taken out, and kae puts the
  previous login back after it. That run does not check open Claude conversations
  first, although they read the copied login while it runs. Per-tool locks are held for the entire child run; the live
  state is backed up (`reason: "run"`), the target accounts applied, and after
  the child exits kae **re-resolves each tool's credential store**, then
  **recaptures refreshed credentials into the account snapshots** and restores the
  previous live state. What the re-resolution buys is visible from the command
  line: without it a child that moved its credential to the tool's other store
  leaves kae reading the one the tool abandoned, so `kae run` reports the tool
  logged out and restores into a file nothing reads.
  [ARCHITECTURE.md](ARCHITECTURE.md) § Run Transaction owns which upstream behaviour makes
  that reachable and what the restore then reconciles. (This is the former `auth`
  mode.)
  That recapture applies **the same guards a shared switch applies to its own**
  (above), and no other: a child that logged in as another account (by the identity
  record, or by the owner comparison of the credential itself), or one that changed
  the identity cache to something kae cannot read as a record, leaves the snapshot alone
  with a warning rather than filing a foreign credential and identity under the target's
  name; a child whose refresh failed leaves the tombstone live rather than over a
  snapshot that still works; and a codex login the child changed into one that mixes
  two accounts is declined with the remedy the switch gives it (a live login still
  byte-equal to its snapshot has nothing to recapture, as on the switch). It also keeps the account's **recorded login identity**,
  which is a separate field from the identity payload.
  A refusal here would otherwise **destroy** what it declines, which is the one thing
  this path does not inherit from the switch: its backup was taken before the child, so
  the child's copy lives only in the store the restore is about to overwrite. So when a
  recapture is refused for unattributability or for a mixed codex login, kae takes a
  second backup — reason `run-unattributable` — of the post-child state and names it in
  the warning. For an unattributable copy the warning adds the `kae rollback --to <id>`
  then `kae add --no-login` pair that turns it into an account; for a mixed codex login
  it gives no `kae add` (§ kae use Semantics). A claude login of the account itself that kae could
  not save, such as with its snapshot lock busy, goes into that backup too, with the pair that
  puts it back under the same account. When another kae saved a later login meanwhile, the warning
  names only the `kae rollback --to <id>` that goes back to the older one.
  A tombstone, or a copy that is **provably** older and can no longer refresh, gets no such
  backup: there is nothing there to keep. An older codex login of the same owner gets it:
  whether it still refreshes is unmeasured ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md)
  § Ordering two copies of one credential). For it the warning names the `kae rollback
  --to <id>` that goes back to it and no `kae add`, which would refuse it. When kae records
  another account of the tool as active, the warning adds that the rollback leaves that
  record, which then does not match the live login. A copy kae cannot *order* is a third case and takes the backup — `supersedes`
  lets an undated copy lose to anything, which is right for deciding an overwrite and
  wrong for telling the user the copy is finished, so that refusal says only that kae
  cannot tell which of the two can still refresh.
  Three things about that second backup, stated because nothing else would say them. It
  covers **only** the tools whose recapture was declined, unlike the switch's backup, and
  the warning says so — restoring it does not revert the rest of the run. A bare
  `kae rollback` will not target it (§ kae rollback): it records a state kae *declined*,
  not one it changed, so `--to <id>` is the way in. And `backup_keep` counts undo targets
  only, so a preserved copy sits beside the run's own backup rather than evicting it —
  but it is still pruned once `backup_keep` newer undo targets exist, which makes
  "preserved only in backup `<id>`" true and **time-limited**. That matters most in the
  one case that produces it repeatedly: after an upstream `expiresAt` format change every
  live copy is undated, so every run declines, and the only live copies accumulate in
  these backups while the snapshot keeps its last datable one. Adopt one deliberately
  (`kae rollback --to <id>`, then `kae add --no-login`) rather than leaving them to age
  out.
  The restore then puts every copied tool back as the backup recorded it, so `run -s`
  never leaves an account applied permanently, except that a codex login, and off macOS a
  claude one, that the child refreshed for the already active account stays live, with a warning
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § A restore is not unconditional).
- `-i`: runs the child with the per-account global isolated home
  (`isolation/global/<tool>/<account>/`) injected via the tool's home-isolation
  env var. This home is **shared with `kae use -i`** for the same account; it takes
  no live-store tool lock and makes no mutation of the *live* store, so a concurrent
  shared `kae use` in another terminal is never blocked and never sees the isolated
  process. It holds the shared side of the per-tool isolation-lifecycle lock for the
  duration of a supervised child run. Account rename and `use -i` fail with
  `lock_busy` while this lock is held. Claude runs also hold the account's
  credential lease and can hand both locks to a process-exit guard.
  Claude `run -i` refuses (`unsafe_refused`, exit `10`) when the
  `settings.json` in the launch's configuration directory sets
  `CLAUDE_SECURESTORAGE_CONFIG_DIR` in `env`, including an empty value,
  because Claude applies that setting over the launcher's credential
  directory; it checks this before preparing the account store. A
  `--shared-config` launch refuses the same only for a private override in
  its own home. When the real user settings set it, the shared-config home
  holds a copy without the entry and the launch names its own credential
  directory in `--settings`, which wins over the user settings
  ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)). Claude arguments
  after `--` on `run -i`, such as `--settings`, stay under the caller's
  control and are not checked.
  Same-account launches can overlap when they
  can reuse prepared homes with a verified login that matches or supersedes
  the saved snapshot. If preparation is needed during another
  same-account run, retry after it exits. On macOS the explicit file driver
  allows one run per account. Preparing the isolated home can write the account
  snapshot by harvesting a newer credential (§ kae pin). `run -i` prints the exact
  home and that it is shared with `kae use -i`, so the shared state is never
  invisible. claude and codex only; a profile including an unsupported tool
  skips it with a warning, an explicit unsupported tool exits `5`. (This is the
  former `home` mode, reusing the global-isolated store.)
- `-i --managed-login claude <account>` (opt-in) keeps that isolated home's
  settings, identity file and history and reads the credential from the
  account's selected provider-owned login instead of the account store. It
  requires a [shared-config relogin](#claude-shared-config-relogin) selection;
  without one it exits `3` with the relogin command and does not fall back to
  the account store or a saved login. It also exits `3` when the account's
  capture records no identity, naming the login that captures the account again
  (`recapture`, § Output Rules). The launch shares the managed login's
  account lease, which a shared-config relogin of that account shares; only the
  scheduled browser renewal of a login that is not signed out waits until Claude exits. It applies the shared-config launcher's
  checks for authentication overrides, the foreground Claude Code session and
  `--settings`, and checks the selected directory's and the project's settings
  before sign-in status. The selected profile, the home's identity file and
  the credential itself must name the saved account; a credential without its
  user and organization exits `3`. On macOS kae reads the selected Keychain
  item through `/usr/bin/security` with a three-second limit, so its two reads
  before launch can add about six seconds; a dialog, timeout or absent item
  exits `3`.
  Preparation writes only the home's identity file from the selected profile
  and leaves the account store and any legacy copy untouched. If the session
  signs the shared credential out or into another account, kae warns after
  Claude exits and the next launch is refused until a shared-config relogin.
  Profiles, other tools and the other run modes refuse the flag with exit `64`.
  [ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch describes the route.
- `--env`: injects the tool/account env profile (`kae env set`) into the child
  only; no home redirect, no lock. (This is the former `--mode env`.)
- `--shared-config` is the default for `kae run claude <account> [-- <cmd...>]`.
  It runs Claude with
  the selected account's credential store and links existing settings and
  saved projects from the normal Claude home. The shared login stays in place.
  If [Claude shared-config relogin](#claude-shared-config-relogin) selected a
  provider-owned login, the launcher verifies and uses that store. This
  route requires a foreground Claude Code process.
  Runs can overlap for the same account. Kae waits briefly for initial
  preparation. While other runs are active, a new run checks the prepared login
  without rewriting it, and applies what the real home added: workspace trust,
  MCP servers and other inherited settings, changed values of settings still
  inherited, links of shared items the account lacks, notice acknowledgements
  and a lagging copy of the user settings. Claude's save lock held for over a
  second, by a save in progress or left behind, or a failed write leaves the
  settings and acknowledgements to a later run with one warning that names the
  cause and the kinds; `kae doctor` names the acknowledgements. An MCP server
  the real home turns off in any workspace is not added while other runs are
  active; a warning names the kind and the step. A setting the real home removed
  or turned off, or a stale shared link, returns `lock_busy` with its kind, the
  cause and the step until the account's other conversations close
  ([ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch).
  On macOS, the
  explicit file driver still allows one run per account. Use the default
  Keychain driver for concurrent launches.
  A same-account run requiring preparation, or another kae operation that
  takes this store's exclusive credential lease, returns `lock_busy` while the
  lease is held.
  If Claude launch preparation for `run -i` or `run --shared-config` finds
  different credentials with the same known expiry in the live and saved
  stores, it preserves both copies and refuses to start (`unsafe_refused`,
  exit `10`). A read error for the live store also stops preparation.
  See [ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch for the linked
  items and local overrides.
- To supply session-specific Claude permissions, pass `--settings` after
  `-- claude`, for example
  `kae run --exec claude side -- claude --settings '{"permissions":{"deny":["Write(//repo/.git/**)"]}}'`.
  Pass a JSON object inline or as a regular file, up to 64 KiB. The only
  top-level key is `permissions`, which accepts `allow`, `ask`, and `deny`
  rule arrays and the `denyInsteadOfPrompting` boolean. Prefix relative paths
  that resemble inline JSON or an option with `./`. Kae reads a file once and
  passes the checked JSON to Claude without changing shared settings.
  Keep long Claude options and the `--` separator separate from short options.
  `--setting-sources` is unsupported in this mode.
- Add `--no-prompt` to a Claude shared-config launch for automation.
  Kae checks the effective saved login, onboarding and accepted workspace trust
  before starting the child. It uses local login data, including the refresh
  deadline if known. Upstream rejection of a locally valid login can still occur.
  Exit `3` (`auth_missing`) reports `reason` as `login_missing`,
  `login_expired` or `login_unverified`; the message names the account and its
  re-login, also as `relogin_command`. When the launch uses the account's
  managed login and its capture records no identity, `login_unverified` comes with
  `recapture` instead (§ Output Rules), and the message names the login that
  captures the account again. When Claude does not report its sign-in
  status in time, the reason is `login_unverified` too, without a re-login: run the
  same command again. An incomplete setup or untrusted
  workspace exits `10` (`unsafe_refused`) with `setup_required` or
  `workspace_untrusted`.
- `kae run codex <account> [-- <cmd...>]` selects the captured account.
  File logins use `--shared-config`. Keychain captures use `-i`.
  Use `-s` to switch the shared login for the duration of the child.
  It keeps a private `auth.json` per account and shares saved sessions and
  supported settings with the normal Codex home. It retains refreshes in
  the private home and refuses incompatible authentication overrides.
  Regular files and directories selected for sharing must be owned by the
  current user and must have no group or other write permission. The only
  shared source entries that can be symlinks are `AGENTS.md` and
  `AGENTS.override.md`. Each link must be owned by the user and point directly
  to a readable, regular `.md` file inside the user's home and outside kae's
  data directory. An absolute link must name the resolved home path. Kae
  checks the target and the ownership and permission bits of the source and
  target parent directories inside the home. A dangling or
  unsafe link reports `unsafe_refused` and identifies the symlink. Private
  regular overrides still take precedence.
  Pass Codex `-c` or `--config` after `-- codex` for
  `check_for_update_on_startup`, `notice.hide_rate_limit_model_nudge`,
  `model_reasoning_effort`, `approval_policy`, `approvals_reviewer`,
  `sandbox_mode`, or `sandbox_workspace_write.writable_roots`.
  Kae maps `hide_rate_limit_model_nudge` to the key under `notice`.
  With a terminal on stdin, a fresh `codex` launch can share one local
  app-server with other terminals using the same account and launch
  environment. Kae starts the server on demand. Codex can index saved
  sessions before publishing its listener. Each launch waits up to five
  minutes for the listener, with a separate setup-lock wait of up to 75
  seconds.
  Compatible launches can wait for the same starting server, including after
  the first launch is canceled. If no clients remain, the server stops once
  the listener is published or five minutes have elapsed since it started.
  Kae asks the server to stop and gives it up to a minute to finish, so that
  a login renewal in flight is saved. A turn still running when the last terminal
  closes can go on for that minute. A launch for the same account meanwhile
  waits on the setup lock and says so after five seconds.
  Put an initial prompt after Codex's own `--`, for
  example `kae run codex side -- codex -- "Review this change"`.
  The shared route accepts `--model`, `--no-alt-screen`, and the
  model-effort and display overrides above. The terminal-local connection
  requires Codex 0.172.0 or later. For supported interactive launches,
  `[tools.codex].terminal_local` defaults to `"auto"` and selects the connection
  when standard input is a terminal and Codex supports it. It uses the compatible
  shared or direct route when the version cannot be verified, is too old, or the
  account already has a private `environments.toml` override. Set `"always"` to
  require it for supported interactive launches, or `"never"` to use the
  existing shared or direct connection. `kae run --terminal-local codex side`
  explicitly requires it and takes precedence over the setting. Fresh terminals
  also share the account's server while a separate Codex executor runs
  commands in each terminal. This route supports `--approve-for-me` and its
  `--add-dir` options. It reapplies the terminal's executor, workspace and
  writable directories on each turn. Repeat `--pass-env NAME` before the first
  `--` to pass a caller environment variable to this terminal's executor only.
  Add recurring names with `[tools.codex].terminal_local_env` in the
  configuration. Names use uppercase environment-variable syntax. Kae refuses reserved runtime,
  authentication and credential-like names. Unset variables stay unset.
  `--pass-env` requires the terminal-local connection. With `terminal_local = "never"`,
  also specify `--terminal-local`. Configured names alone leave non-interactive launches
  on their existing routes. Specify
  non-secret task context, such as `TASK_CONTEXT`. The terminal executor
  inherits its caller's environment, including its own `PATH` and shell
  settings. Explicit task context stays out of the foreground client.
  The terminal-local shared server compares the resolved Codex executable and
  these environment settings when a terminal joins:

  - `HOME`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, and
    `XDG_RUNTIME_DIR`
  - `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, and `NO_PROXY`, in uppercase
    and lowercase
  - `CODEX_CA_CERTIFICATE`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, and `CURL_CA_BUNDLE`

  The server also receives `PATH`, `SHELL`, `USER`, `LOGNAME`, `LANG`,
  `LC_ALL`, `LC_CTYPE`, `TMPDIR`, `TMP`, `TEMP`, and `XDG_CACHE_HOME`
  from the first launcher for its own subprocesses. Reuse depends on the
  compared settings above. Kae
  supplies the account home and disables the implicit server executor.
  Other ambient variables, including shell session metadata, stay in their
  own terminal. Server-level integrations that need additional variables
  must set them explicitly in their own configuration. Where a name is
  eligible for `--pass-env`, selecting it removes it from the effective
  shared environment. Joining terminals must agree on any such exclusion
  of the shared locale variables `LANG`, `LC_ALL`, and `LC_CTYPE`.
  Close the terminals on an older running server and start a new one to use
  the new comparison. An orchestrator can pass the
  account selected by the parent and require that connection with the
  same flag. Use `kae run --terminal-local --resume <thread-uuid> codex <account>`
  to open a saved thread through this connection. While the controlling terminal
  is open, another terminal can view the thread. To send input from a different terminal,
  close the other terminals on that thread and reopen it once the server
  has unloaded the thread. Other conversations can stay open.
  All terminals sharing this account server must use the same connection mode.
  A launch that cannot join runs on a
  [login copy](#a-second-codex-on-one-account) instead, unless the terminal-local
  connection is required.
  The selected workspace is shared. Terminal-local clients cannot switch it
  because a switch unloads threads on the shared server.
  Unsupported launches fail when `--terminal-local` is explicit. Without
  that flag, `--no-daemon`, `exec` and resume forms outside the supported
  terminal-local route use the exclusive direct connection, or a
  [login copy](#a-second-codex-on-one-account) while the account is in use.
- `--exec` replaces kae with the shared-config child on macOS and Linux
  hosts that can establish a process-exit watcher. The child keeps the
  original PID and terminal. A detached guard holds the launch locks until
  the child exits. For example, run
  `kae run --exec --no-prompt --json claude side -- claude --resume <session>`.
  Ordinary Codex direct and shared-config launches and Claude shared-config
  and `run -i` launches also use a guard where the host supports process-exit
  observation. On other hosts, the launcher holds the locks while it waits.
- `kae run --relink-shared-config [--dry-run] claude <account>` restores an existing account's
  links without launching Claude. It moves each overridden item with an
  available shared source to a private backup directory and prints the backup
  location. It also recreates missing links to available sources. Stop the
  corresponding `kae run` first. `--dry-run` lists the candidates without
  modifying files. Items whose shared source is unavailable
  stay in the account directory. With `--json`, `items` lists the item names and
  `backup_dir` is present when a backup was made.

The former `--mode` flag and its values (`auth|env|home|overlay|bond|pin`) are
**removed** in v0.8.0. A command using `--mode` exits `64` with a usage error.
`overlay` and per-directory `bond`/`pin` via `run` are retired; bind a
directory with `kae pin -s|-i|-t` instead.

### A second Codex on one account

One process at a time can hold an account's shared-config login: a direct launch, or the
server that the account's terminals share. While it is held, `kae run codex <account>`
starts a further Codex on a copy of the login that cannot be renewed
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Login copies). The command is the same, and any
number of launches can run this way, of one account or of several.

- **When.** A direct launch (`exec`, `--no-daemon`, a resume) whose account is in use, and a
  launch on a terminal that cannot join the account's server because its connection mode or
  environment differs. A compatible terminal joins the server as before, and the first launch
  of a free account uses the login itself.
- **What stays refused** with the reasons of [connection status](#codex-connection-status): a
  launch that requires the terminal-local connection (`--terminal-local`, `--pass-env` or
  `terminal_local = "always"`), `codex login` and `codex logout`, a child other than
  `codex`, and a launch while a setup or lifecycle lock is busy. When kae cannot make the copy, a
  warning says why and the launch ends with the same refusal.
- **What it reads.** The same settings, instructions, rules and saved conversations as a
  direct launch of the account, so it never runs with looser settings than that one: the
  account's own file where it has one, and the shared one otherwise
  ([ADAPTERS.md](ADAPTERS.md) § Codex shared-config launch has the items). A resume finds every
  conversation that a resume by a direct launch finds. Codex refuses to open a conversation
  that another Codex, of whichever account, has open. When an item is not what kae expects, such
  as a file in place of a link, kae makes no copy and the warning names the path. Sign-ins to MCP
  servers that Codex keeps in a file are separate for these launches. The conversation
  databases, with the memories and goals, are the shared ones
  ([ADAPTERS.md](ADAPTERS.md) § Codex conversations).
- **How long it works.** Until the access token of the copy expires; a note at the start gives
  the time and what extends it. [The watch](#login-maintenance-watch) and the automatic job
  replace the copy once the account's login lasts longer, and a running Codex uses the new one
  from its next turn. A direct launch that holds the login is the only one that can renew it;
  after it ends, the watch can. For a login nothing renews by itself, the note names the same
  [steps](#renew-the-login-of-an-accounts-app) as for the app; then start this Codex again.
  When every login of the account has expired already, there is no copy to make: the warning
  says to quit every Codex of the account first, because a re-login needs the login to itself.
- **When the first Codex ends,** the others go on, and the next launch uses the login itself.
- **Signing out** in such a Codex deletes the copy, which the account's other launches on a copy
  share, and revokes nothing. The next launch makes a new one. A login made there is not kae's:
  kae leaves it unchanged and starts no further Codex on a copy until it is signed out with the
  command in the warning.
- **A shell started from it** refuses the codex commands that a terminal inside an app refuses
  (§ kae app Semantics).

[Connection status](#codex-connection-status) lists such a Codex as `direct`.

### Resume a conversation under another account

Wait for the current turn to finish or hit its limit. Exit that conversation's
client and wait for it to release the saved session. From the same working
directory, restart in the same terminal or pane with the recorded session ID:

```sh
kae run --resume <session-uuid> claude side
kae run --no-prompt --resume <session-uuid> claude side
kae run --resume <thread-uuid> codex side
kae run --terminal-local --resume <thread-uuid> codex side
```

The shortcut uses shared-config. Claude receives its native `--resume` option.
Kae's `--no-prompt` checks the destination login, onboarding and workspace trust
before launching. Codex uses the file-backed account's exclusive lease, or a
[login copy](#a-second-codex-on-one-account) while the account is in use, and runs `codex --no-daemon resume <thread-uuid>` with its configured approval and
sandbox defaults. Where Codex would refuse to resume the conversation because another
account started it, kae continues it in a copy instead (§ kae resume Semantics). [`kae resume codex side`](#kae-resume-semantics)
shows the conversations to choose from and then does the same. Add `--terminal-local` to require the terminal-local route.
That route verifies Codex support and can join a compatible server for the
destination account. Query [connection status](#codex-connection-status) if
the previous controller may still be attached.

During a terminal launch on the shared app-server route, kae reports verified
browser logins as complete and shows elapsed time on stderr while waiting
for the app-server process and its connection endpoint. An explicit upstream
history-index message adds an indexing notice.
The startup message supplies no completed and total counts, so the notice uses
elapsed time alone. The direct route uses Codex's own terminal output.

If shared startup fails, the result gives the stage and any observed
app-server exit code, signal or recognized diagnostic. For `--json`, the
failure keeps the standard envelope and can add `codex_startup` with
`stage` (`setup`, `server_launch`, `server_ready`, or `session_attach`),
optional `exit_code` or `signal`, and optional `diagnostic`
(`configuration`, `state_database`, `history_index_timeout`, or
`executable_unavailable`).
The `reason` distinguishes `codex_startup_failed`, `codex_startup_exited`,
`codex_startup_timeout`, and `codex_startup_canceled`. An exit status belongs
to the observed app-server child, while the command's exit code describes
the failure of the launch. A caller joining another launch can only report
its own wait and whether the shared server became reachable.

For another launch mode, per-launch `--pass-env`, or custom upstream
arguments, use the explicit child command form and put the upstream resume
option after `--`. Keep applicable options from the original launch.

```sh
kae run claude side -- claude --resume <session-uuid> --settings ./permissions.json
kae run --terminal-local --pass-env TASK_CONTEXT codex side -- codex resume <thread-uuid>
kae run codex side -- codex --no-daemon -c 'sandbox_mode="read-only"' resume <thread-uuid>
```

The new process uses the selected account and shared saved history on the
shared-config route. For Codex the history comes with the conversation writer
locks ([ADAPTERS.md](ADAPTERS.md) § Codex shared-config launch), so a
conversation that another Codex on the shared home has open, such as the
ChatGPT app's, is refused until that one lets it go; Codex reports that the
conversation already has an active writer. The caller's global account
selection stays in place.
With `--json`, an invalid UUID or incompatible target or option combination
exits `64` with `error_code` set to `usage`. The `reason` is
`invalid_resume_id` for an invalid UUID or `unsupported_option` for a conflicting invocation.

A Claude conversation is bound to the account and organization it started as
(§ kae use Semantics). Resuming it under another account stops at
startup, before any request, at a choice made by the person; the observed
choices were exit, change login and copy the conversation to the new account.
The observed resume across organizations offered no persistent approval, while
the real home holds one for a pair across organizations; what separates the
two is not settled (observed with Claude Code 2.1.346, 2026-12-14).

**The check before a Claude resume.** Before it launches, the short form
`kae run --resume <session-uuid> claude <account>` makes the judgement its
preview reports as `account_choice` (below). The explicit child form
(`kae run claude <account> -- claude --resume …`) is not checked.

- A `stop` of `possible` launches nothing and exits `10` with the reason
  `claude_account_choice`. The message gives the count (one conversation) and
  the pair, followed by the command that writes the approval when one helps:
  `kae approve claude`, with `--cross-organization` for a pair across
  organizations. The JSON error report carries the preview's object as
  `resume_account_choice`.
- **The question on a terminal.** Without `--no-prompt`, `--exec`, `--json`
  or `--force`, and with a terminal, a pair in one organization whose command
  helps is first shown and offered once, with the same write as
  [`kae approve claude`](#kae-approve-semantics) for that pair. Yes writes it
  and the check runs again; no, or a failed write (a warning), stops as above. A
  pair across organizations and an owner that is no registered account are never
  offered.
- `--force` resumes anyway and warns that the conversation may stop. It is
  accepted only with `--resume` and a Claude account; otherwise it is a usage
  error (`unsupported_option`). `--dry-run` with it reports as without it.
- A `stop` of `unknown` warns and launches; `none` says nothing.

The check comes before the launch verifies the account's saved login, so a
launch it lets through, and an approval written at its question, can still end
in that verification's refusal.

Add `--dry-run --json` to inspect the resume target and route from a registered
account's snapshot metadata and saved identity without opening the provider or preparing
the target store. For Claude it reads no credential contents. The schema-version-1 object contains
`ok`, `dry_run`, `tool`, `account`, `route`, `conversation_id`, `no_prompt`,
`conversation_store` and `conversation_record`, for Claude `account_choice` and for Codex
`action`: `resume`, or `copy` when the launch would continue the conversation in a copy
(§ kae resume Semantics). For `action` kae reads the start of the conversation's file and the
account's saved login, and only when the two differ it runs `codex features list` on an
empty temporary home with a link to the settings. That home has no login, so the settings of
a managed workspace are not in the answer; the launch asks again with the login.
The route is `shared-config` for Claude and `direct` or `terminal-local` for
Codex. The preview shows the requested route.

`conversation_store` names the saved history the launch would read. `shared`
is the history of the tool's ordinary home: the real home, or the user's own
`CLAUDE_CONFIG_DIR` or `CODEX_HOME`. `account` is the account's own
shared-config home, which keeps its own history. `conversation_record` is
`present` when that history holds a regular-file record for the conversation
ID, `absent` when it does not, and `unknown` when the check could not tell.
When the record is `unknown`, the store is the best available estimate. The
record check itself tests path existence only and opens no record; which paths it reads and
when each answer applies are in [SECURITY.md](SECURITY.md) § Resume record
lookup. `present` does not prove that the client can open the record.

`account_choice` is whether the resume may stop at Claude's account choice:

- `stop`: `possible` when the conversation started as another account and the
  launch would see no approval for the move; `none` when it started as this
  account or the move is approved in one organization; `unknown` when kae cannot
  tell. An approved move across organizations is `unknown`: the observed resume
  across organizations stopped. That an approval inside one organization lets a
  resume start without the choice was observed for an open conversation of the
  real home only, not yet for a resume. It is also
  `unknown` for a `conversation_record` other than `present`, a conversation
  that records no account sign-in as its owner, an account whose saved login
  names no organization, and approvals kae cannot read in the form it knows.
- `pairs` and `approve_command`: as in the switch report
  (§ `kae use ... --json` (the switch report)), with one pair at most. The
  command writes the real home's approvals, which the launch inherits
  (§ kae approve Semantics). It is absent when it would not help: the real home
  already has the approval, kae cannot write that configuration (a symbolic link,
  for example), or the private configuration would not take it, as after its
  removal there.

The approvals are those of the account's private configuration after the launch
inherits the real home's, computed without writing it. Human output says when the
stop is `possible`, and then whether the pair crosses organizations, or
`unknown`. The preview's answer changes no exit code; the launch uses it
(**The check before a Claude resume**).
Terminal compatibility and launch permissions are checked separately when
launching.

#### Reopen in this terminal or send one new turn

For an interactive session start with `kae run --switch-on-exit --terminal-local --resume <uuid> codex main`
or `kae run --switch-on-exit --resume <uuid> claude main`. After a clean exit, enter the
next account and confirm sharing the conversation. Enter alone finishes. The second client
opens once in the same terminal. This requires a real terminal and an existing shared
conversation. A copy cannot stand in for the original. Claude's account approval still applies.

For a single unattended turn, pipe a **new** instruction to
`kae run --headless --resume <uuid> codex side` or substitute `claude`. Use a pipe or a file.
The terminal and stdin forms each accept a single tool account. The caller owns retries.
Check whether the turn completed before sending anything again.

In the user's config.toml, set `headless_resume` under `[tools.codex]` or `[tools.claude]`.

| Value | Permission for the shared history |
| --- | --- |
| `same` (default) | Only the account identified as the creator. |
| `explicit` | Also permit exactly one directed pair such as `headless_pairs = ["main>side"]` for `headless_thread = "<uuid>"`. Replace the placeholder with the exact conversation ID. |
| `allowed` | Permit the directed pairs in `headless_pairs` automatically across conversations. Remove `headless_thread` first. |

A grant stays in effect until edited. Reverse direction needs its own entry. The account on
the left is the recorded creator, which may differ from the most recent runner. A target
argument alone grants nothing. Missing or ambiguous creator identity stops the launch.
Claude grants use the first recorded login owner in the transcript head. Claude's
separate account choice still checks the latest owner. These launches stop when the
managed Claude credential owner cannot be verified.
A separate orchestrator may further restrict which account it starts.

#### Managed headless resume

An orchestrator can pass the arguments of one new turn through the same headless
resume checks. Pass the prompt as an argument and use non-terminal standard input.

```sh
kae run --exec --headless codex side -- codex exec resume "<uuid>" --json -- "A new instruction" </dev/null
kae run --exec --headless claude side -- claude -p --resume "<uuid>" --output-format json -- "A new instruction" </dev/null
```

The child command names one tool, one existing conversation and one instruction.
Kae takes the UUID from that child's resume selector. It accepts the model, effort,
approval policy and reviewer, sandbox and writable roots for Codex, and the model, effort, permission mode,
inline permissions and additional directories for Claude. It refuses other child
options, including additional conversation selectors and copy requests.
Codex runs directly with `--no-daemon`. Claude's two headless forms share a lease on
the conversation UUID across accounts. Both tools require the original shared
history and apply the same account grants as the stdin form.

The caller supplies the working directory, environment and inherited descriptors.
On success kae replaces its process with the child, retaining the PID and
inherited descriptors. The child owns its standard streams and returns its own
exit code. Put `--json` before the tool name to get a structured kae launch refusal.
Check for `managed-headless-resume-v1` in `kae version --json` before using this form.

#### Resume from an external caller

An external caller, such as an orchestrator, that restarts a stopped
conversation under another account uses the forms in this section. Kae adds no
separate command. Kae does not find, end or type into the terminal that holds
the conversation, and does not decide why the conversation stopped
([SECURITY.md](SECURITY.md) § Resident processes). The caller owns those steps
and the confirmation shown before them. It refuses a stop that it cannot
confirm as a usage limit unless a person explicitly states that the
conversation stopped at its limit
([recorded approval](ROADMAP.md#approval--external-conversation-resume-2026-12-10)).

1. From the conversation's working directory and environment, preview with
   `--dry-run --json` and the same tool, account and conversation ID. Resume
   only when `conversation_record` is `present`. For Claude, also read
   `account_choice`: with a `stop` of `possible`, the managed launch below
   exits `10` without launching (§ Resume a conversation under another
   account, **The check before a Claude resume**), and `--force` launches a
   resume that can wait at Claude's account choice for a person; `unknown` does
   not rule that out.
2. The managed launch is the default. From the conversation's working
   directory, in the same terminal, run one of:

   ```sh
   kae run --exec --no-prompt --resume <session-uuid> claude <account>
   kae run --exec --resume <thread-uuid> codex <account>
   ```

   Add `--terminal-local` for that Codex route. The caller's global account
   selection and other conversations stay unchanged.
3. The ordinary launch runs `kae use -s <tool> <account> --json`, then the
   upstream resume form: `claude --resume <session-uuid>`,
   `codex resume <thread-uuid>` or `codex --no-daemon resume <thread-uuid>`.
   The switch changes the login that every other conversation on that store
   reads, and it leaves global isolated mode (§ kae use Semantics). Kae does not
   list those conversations. Show that impact in the confirmation and stop
   unless the ordinary launch was explicitly chosen. The preview's record
   answer applies to an ordinary launch only when `conversation_store` is
   `shared`, the ordinary client runs outside any bound directory, and it
   has the same tool home (`CLAUDE_CONFIG_DIR` or `CODEX_HOME`). An ordinary
   Claude client without `CLAUDE_CONFIG_DIR` ignores
   `CLAUDE_CODE_PROJECT_DIR_NAME`, which the preview honours. When any of these
   conditions fails, the answer does not apply: refuse the ordinary launch.
   `account_choice` never applies to an ordinary launch: it is judged with the
   approvals of the account's private configuration.
4. The shortcut carries none of the original launch options. Carry them with
   the explicit child form above, such as `--settings`, `--add-dir` or the
   Codex sandbox and approval settings. Refuse to resume when an option of the
   original launch cannot be carried. The shortcut preview still answers the
   record question for an explicit form on the shared-config route (without
   `-s`, `-i` or `--env`), because both read the same history.

### Codex connection status

`kae run --connection-status codex <account>` reads the current local
shared-config connections for a registered account. Connection rows are
published by launches that support this report and can verify the process identity.
The query starts no Codex process or model turn. Use `--pid <pid>` to select a
launched Codex process, or `--thread <uuid>` to see a particular thread and its
controller. Both can be used together. The terminal-local launch still enforces
control ownership if the state changes after the query.

With `--json`, schema version 1 contains `account` and `connections`.
Each connection has `pid`, `account`, `route` (`terminal-local`, `shared`
or `direct`), `thread` (UUID or `null`) and `controller` (boolean).
`shared` is the app-server connection without a terminal-local executor.
A connecting process can appear before it has a thread. Thread IDs and
control leases are tracked for terminal-local connections. When `--thread`
is supplied, the response also has `thread.id`, `thread.loaded`,
`thread.controller_pid` (PID or `null`), and `thread.turn_state`.
Before sending RPC, the query verifies that the connected Unix peer matches
the managed engine generation and a live launch record for the selected
account, home and route. `thread.loaded` is `true` when a verified server's
list includes the thread. It is `false` when the account has no managed
server reference or a verified server's complete list excludes the thread.
Otherwise, it is `null`.
`turn_state` is `active` or `idle` when the selected account's managed App Server
explicitly reports that state for the exact loaded thread. It is `null` if the
thread is absent or unloaded, the server reports a system error or unknown
state, the server cannot be verified, or the read fails or returns an invalid
or mismatched reply. The loaded field retains a confirmed list match when the
read fails or reports that the thread has since unloaded. The thread entry
refers to the account's managed server and control lease, independently of the
PID filter. The server can unload an idle thread while its controlling
terminal is still open.

Automation can check `kae version --json` for `codex-thread-turn-state-v1`,
then query the exact account and thread with `--connection-status --thread <uuid>
--json`. Treat only explicit `idle` as evidence that the turn was idle at the
time of the read. Check it just before requesting ownership release and keep
the existing release and acquisition checks. A new turn can start after the
snapshot, and the controlling terminal can still hold its lease.

For queue integration, check `kae version --json` for `codex-terminal-queue-v1` and query
`kae run --connection-status --pid <pid> --thread <uuid> --json codex <account>`.
The matching connection can include `queue.codex_home` and `queue.sqlite_home`,
the absolute paths of the managed Codex home and SQLite directory at App Server
startup. Kae returns `queue` only for the sole `terminal-local` controller of
that loaded thread, with a verified server generation, matching directories
and an explicit `active` or `idle` turn state. Query again before each use.
Skip queueing if `codex-terminal-queue-v1` or `queue` is missing.

Normally the server must first accept a turn from this terminal. To queue
input immediately after `kae run --terminal-local --resume <uuid> codex <account>`,
also check for `codex-terminal-resume-queue-v1`. If the original thread was
unloaded, kae can set and verify this terminal's execution environment while
the resumed thread is idle, without calling the model. If verification fails,
`queue` stays absent until the server accepts a turn from that terminal.
Unsubscribing or closing the thread also clears readiness.

For a launch, `--json` leaves the child's terminal output on its normal
streams. Kae's pre-launch error has `schema_version: 1` and, when classified,
a `reason` token. The existing exit code retains its class.

| Reason | Condition |
|---|---|
| `codex_version_too_old` | The installed Codex is below 0.172.0. |
| `codex_version_unknown` | Kae could not verify the installed Codex version. |
| `unsupported_option` | The supplied option or invocation cannot use the terminal-local connection. |
| `terminal_required` | Standard input is not a terminal. |
| `connection_mode_mismatch` | The same account already has a verified launch using another connection mode, and this launch cannot run on a [login copy](#a-second-codex-on-one-account). |
| `launch_environment_mismatch` | The active app-server and requested launch have different effective environments, and this launch cannot run on a [login copy](#a-second-codex-on-one-account). For terminal-local launches, the message lists the changed variable names when the comparison can establish them. |
| `codex_shared_refresh_conflict` | Exit `3`. The expired shared-config login has the captured refresh token, and the global file has a newer login for the same user and workspace with a different refresh token. Renew the shared-config login. |
| `codex_shared_login_required` | Exit `3`. A managed login is missing or expired without a refresh token. |
| `keychain_unavailable` | Exit `10`. A Claude launch on macOS found that this session cannot use the login Keychain (§ kae run Semantics). The message points to a terminal in the macOS login session. |
| `lock_busy` | A Codex shared-config launch exits `4` (`lock_busy`) without a more specific reason, such as when an account, setup, or lifecycle lock is busy or a previous server's cleanup is pending. |

## Installation and updates

[README.md](../README.md#install) gives the common install commands. This section
holds the details for each source; § kae uninstall Semantics owns removal.

**Packslip with mise.** The signed Packslip distribution starts at v0.21.0; the
minimum tested mise is 2026.9.3. Mise verifies the signed manifest and selected
archive. Inspect accepted signers with `mise packslip pins`; investigate
verification failures without forgetting pins or changing release-age/lockfile
policies. Earlier releases use `mise use -g github:webkaz-labs/kagikae@vX.Y.Z`;
they have no Packslip bundle. The Packslip manifest selects macOS on arm64 and
GNU/Linux on amd64/arm64; releases before v0.24.0 also select macOS on amd64. Its
Linux selection does not cover musl; direct archives remain a separate
installation path.

**Go.** `go install github.com/webkaz-labs/kagikae@latest` builds the binary as
`kagikae`; alias it to `kae` to follow the examples.

**Updates.** To update an existing install, repeat the corresponding
source-specific command with the desired release version (the shell installer
accepts `--version`; mise accepts a new exact version). After installing, check
which binary the shell will run:

```bash
command -v kae
kae version
```

If the installer placed `kae` in `~/.local/bin` and that directory is not on
`PATH`, add it to the shell configuration before running the check. The shell
installer refreshes already-registered completion files; after a mise-managed
update or a local build, run `kae completion --refresh` if kae-managed files need
refreshing. With mise 2026.9.3 activated, Packslip completion loaders follow the
selected installation. They load the completion alone, so `kae cd` still needs
the rc line that defines the kae shell function (§ Shell completion). Remove
competing kae refresh hooks or static registrations. For manual loading in bash/zsh:

```bash
# bash; for zsh use `zsh` in the same expression
eval "$(mise completion bash --tool kae)"
```

For fish use `mise completion fish --tool kae | source`. These manual commands
load a snapshot: repeat them after changing the selected version. Dynamic
candidates call `kae` on PATH, so activate mise's selected environment as well.
The isolated acceptance runs exercise Bash and Zsh registration and switching.
For fish they check only that its completion resource is retrieved; fish runtime
behavior is not verified.

### Mise lifecycle

Initialization is explicit by default. For opt-in automatic setup, put this in
the user-owned `conf.d/kagikae-install.toml` beside the global mise `config.toml`
(honor `MISE_CONFIG_DIR` or your XDG config root), with `X.Y.Z` replaced by the
[latest release](https://github.com/webkaz-labs/kagikae/releases/latest):

```toml
[tools]
"packslip:github.com/webkaz-labs/kagikae" = { version = "X.Y.Z", postinstall = '"$MISE_TOOL_INSTALL_PATH/kae" init' }
```

Keep only one request for this tool in that scope. Never put `[tools]` or this
recipe in `conf.d/kagikae.toml`: that file belongs to kae's generated isolation
and completion settings. Run `mise install` after saving the recipe. A tool-level
postinstall runs for an actual install; adding it to an already installed version
does not run setup retroactively. Run `kae init` explicitly in that case. Init
preserves valid existing config and refuses malformed config; a failed hook does
not authorize deleting that config or reinstalling credentials.

Preview only this tool's updates with
`mise upgrade --dry-run packslip:github.com/webkaz-labs/kagikae`. Ordinary upgrade
keeps the configured range; `--bump` changes it. For a deliberate exact version,
use `mise use --dry-run --path <owning-config> packslip:github.com/webkaz-labs/kagikae@X.Y.Z`,
inspect the write target, then repeat without `--dry-run`. Preserve any postinstall
options in that request, and retain your pruning and lockfile choices. Project
requests may select different versions; do not globally remove a version another
project still uses.

To migrate from the GitHub backend, first use that backend to install v0.21.0,
then inspect `kae uninstall --dry-run` for old registrations. Apply only after
reviewing its scope: it also removes recognized directory/global integrations,
which you can reapply afterward using retained account data. Customized content
needs manual resolution. Identify the old request with `mise config ls --tracked-configs`,
then remove its exact request using
`mise unuse --path <owning-config> --no-prune github:webkaz-labs/kagikae` and add
the Packslip request for the same signed version to that file (or the separate
install fragment above). Avoid competing backend requests. If verification fails,
restore the old request and investigate; do not silently fall back to unsigned
distribution. This retains the old installed version for deliberate recovery.

For removal, clean up with `kae uninstall` before using the reported
`mise unuse --path` step. `--no-prune` retains installed versions; removing a
specific installed version is a separate `mise uninstall <tool>@<version>` action.
If the binary is already gone, reinstall through the same manager and run the
cleanup. Remove an unwanted postinstall recipe deliberately, so later installs
cannot re-enable setup. Config, credentials and accepted signer records are retained.

### Release assets and platforms

Prebuilt archives and `checksums.txt` for macOS (arm64) and Linux (amd64/arm64)
are on [GitHub Releases](https://github.com/webkaz-labs/kagikae/releases); release
assets carry build-provenance attestations. Intel Macs (darwin/amd64) are not
supported from v0.24.0: those releases ship no darwin/amd64 archive, and the
shell installer refuses them there; a source build with `go install` is not
tested there. Earlier releases keep their published darwin/amd64 archives.
Windows is not built yet ([ROADMAP.md](ROADMAP.md)).

## kae uninstall Semantics

`kae uninstall` previews generated integration removal and the selected executable
before asking for confirmation. `--dry-run` only inspects; `--json` does not imply
consent. Non-interactive mutation requires `--yes`. Repeat `--dir` to include
project paths beyond the retained bound-directory breadcrumbs.

Discovery covers those directories, the supported completion locations, the
global mise config, `conf.d/kagikae.toml`, the `claude` and `codex` shell aliases an
earlier kae registered in mise's global `config.local.toml` or
`conf.d/kagikae-shared-login.toml` (`kind: "mise_shell_aliases"`), and the
`CLAUDE_SECURESTORAGE_CONFIG_DIR` entry kae wrote into the real Claude user settings
(`kind: "claude_user_settings"`, an `edit` that removes only that entry; a value kae
did not write is left alone, [ADAPTERS.md](ADAPTERS.md#user-settings-reference)).
After that edit a new ordinary `claude` reads the default login item again, which kae
no longer keeps current once `kae use` points at managed logins, and a running Claude
keeps the last value until it restarts; the `real-home` record and kae's copies in its
configuration directories stay with the rest of kae's data. Exact generated content is eligible
for removal; modified, symlinked, missing-directory or inaccessible targets remain
unresolved. Unregistered projects and custom shell rc code require manual inspection.
The user-owned `conf.d/kagikae-install.toml` recipe is reported for manual removal
so reinstall cannot silently recreate setup. An outstanding completion migration
must be resolved first; uninstall does not run refresh as cleanup.

The JSON report separates `discovery`, `integrations` and `binary`. Each `items`
entry carries `kind`, `path`, `action`, `outcome` and `reason`; `retained` names
data roots and `manual_actions` gives the remaining instructions. A successful
preview means inspection completed within the reported scope, not that removal
occurred. Applied `ok: true` requires completed in-scope cleanup and executable
removal. A managed or unrecorded executable remains `pending`, with exit 10;
partial file failures use the existing error/permission/lock categories.
Changed targets need another preview; completed and remaining targets are reported.
On macOS, a loaded Claude maintenance label with a missing plist is reported
as an unresolved `job_binding_missing` item and blocks executable removal.

Removal retains config, credentials, snapshots, backups, preservation records,
working stores, app homes, the Codex homes of [further launches](#a-second-codex-on-one-account),
breadcrumbs and installation history. It clears global isolated
selection without switching credentials into the real home. Git exclude entries
and parent directories remain. Close existing tool processes and start a new
shell: teardown cannot replace current-shell exports, functions or completion caches.

Official direct installs from v0.21.0 and repository local installs record a
receipt. Automatic removal requires a matching record, safe destination and kernel
identity for the running image. Mise-owned binaries/shims and plain `go install`
outputs are not inferred to be direct installs. Follow the reported manager
configuration; `mise unuse --path <config> <tool>` removes the configured request
and may prune versions, while `mise uninstall` only removes an installed version.
Keep other projects' requests and the operator's pruning policy intact.

If the executable was removed first, reinstall through its existing management
method and run integration cleanup. A failed receipt finalization after replacement
requires a supported direct reinstall; it must not delete the replacement as rollback.
An invalid or unsupported receipt is reported separately from a missing record;
the installer also refuses it. Preserve the record and inspect its schema/content,
using a compatible installer or explicit metadata repair before retrying. An image
mismatch requires checking the current file, links and owner before selecting its
installation manager.
If deletion succeeded but metadata finalization failed, the report says the binary
was removed and directs inspection of retained metadata rather than retrying it.
Legacy installer versions are selected before execution. They refuse a destination
with receipt/recovery history; use another destination or explicitly remove the old
installation and its non-secret records before a deliberate legacy reinstall.

## kae init Semantics

`kae init` takes the shared config mutation lock before inspecting or creating
configuration. A concurrent config writer returns `lock_busy` (exit 4); retry
after it finishes. Repeated initialization validates the existing config and
preserves its bytes. Invalid config returns `invalid_config` (exit 2), and an
unreadable path, dangling symlink or non-regular file fails instead of reporting
successful setup. A readable symlink to valid configuration is retained.
Initialization creates missing kae directories and initial configuration; it
does not register accounts or select credentials. The text output ends with the
next steps. Where Claude switches use managed logins and that re-login can run
(`managed_login_missing`, § kae doctor --json), they include
`kae relogin claude <account>`: once in that form while no Claude account is
registered, then one line for each registered account the check would name.

## kae edit Semantics

`kae edit` opens the config file in `$VISUAL`, then `$EDITOR`, then `vi`
(the value may carry arguments, e.g. `code --wait`), and re-validates the
result: parse or validation problems exit `2` (`invalid_config`) with the
error, soft issues print as warnings. A missing config exits `7` pointing
at `kae init`; an editor that exits non-zero is reported with exit `1`
(the file is left as the editor last saved it; nothing is rolled back).
Other kae config updates report the lock as busy while the editor is open. Use an editor command that waits for its
window when it otherwise launches in the background.

## kae add Semantics

`kae add <tool> <account>` backs up the live state (`reason: "login"`),
launches the official login flow (`claude /login`, `codex login`,
`cursor-agent login`, `copilot login`; opencode and agy are refused, § Exit Codes), captures
the result into the account, and makes it active — or restores the previous login with
`--restore`. While the real Claude user settings name a managed login (§ kae use
Semantics), the Claude login gets `--settings` with the empty value of that entry,
which selects the global login item, so the login lands where kae compares and
captures it and not in the managed login the settings name. Ordinary Claude
keeps the login a non-empty value names, so while the entry holds one, or the
settings cannot be read, a `kae add claude <account>` without
`--restore` for an account other than the active one captures the login and then
restores the pre-login backup, identity included, instead of making the account
active, and names `kae relogin claude <account>`, which
enrolls the account's managed login on macOS, and `kae use claude <account>`. An empty
value selects the global login item, so the account becomes active as usual. Under a managed-login reference kae refuses the Claude logins into the global item that the ordinary terminal no longer reads: `kae relogin claude` outside a bound directory (also the ordinary sign-in reminder's continuation), its `--scope global` form, also with `--dry-run`, `kae add --restore claude`, and `kae add claude <account>` for the active account. Each exits `10` (`unsafe_refused`) with reason `ordinary_uses_managed_login` before any backup, lock or login, naming `kae relogin claude <account>` (also as `relogin_command`). `kae add claude <account>` without `--restore` for another account still registers it through the global item. A `kae add claude` without a name whose login turns out to be the active account cannot be refused before it starts: kae captures the login, restores the pre-login backup and names `kae relogin claude <account>`. If the flow exits
without changing the live auth state (login refused, window closed, already
cancelled), kae refuses to capture and exits `11` (`auth_unchanged`) instead
of recording a duplicate of the previous account. The message first asks the
user to confirm the live login is the intended account and global store, and only
then names `kae add --no-login`; a global `kae relogin` of the active account
names `kae relogin <tool>` instead, because capturing the stale copy again
changes nothing. That comparison, the capture, and
`--restore` all run against **re-resolved** specs, because the login flow itself can
move the credential to the tool's other store (codex under
`cli_auth_credentials_store = "auto"`): compared against the store the tool
abandoned, a successful login looks like no change at all. **agy has no login flow**
(GUI/browser OAuth, no kae-drivable login subcommand); while its switching is
stopped (§ Exit Codes) `kae add agy` exits `5` before any of this, with or
without a name.

`kae add --no-login <tool> <account>` snapshots the current live auth state
under the name without launching anything (it supports `--dry-run`; the
login flow does not, and `--restore` requires the login flow).

**`--restore` refuses the active account.** For the account that is already the
tool's active one, the previous login `--restore` puts back is that same account's
older copy — when its login expired, the expired copy goes back live and the new
login stays only in the snapshot. So `kae add --restore <tool> <account>` with a named
account equal to the active one exits `64` before the backup and the login flow,
changing nothing, and names `kae relogin <tool>` (§ kae relogin Semantics), which logs
the active account in again and keeps the new login live. With the account name
omitted the account is known only after the flow: when the detected account is the one
that was active before it, kae captures the login and keeps it live instead of
restoring, and the result line says so and names the backup holding the previous copy.

**Interrupting a login.** From the start of the login flow until the login is captured
and recorded, or the previous login is back, SIGINT, SIGTERM and SIGHUP do not end kae.
They reach the official login as they reach the child of
[§ kae run Semantics](#kae-run-semantics) (**Interrupting a run that restores**), and
kae then goes on as after any other login:

- a login that had changed nothing exits `11` (`auth_unchanged`);
- one that had finished is captured, and `--restore` puts the previous login back. If writing a
  Claude login to the account's snapshot fails, such as with its lock busy, kae first keeps it in a
  backup with reason `run-unattributable` and names the commands that save it from there. If that
  backup fails too, the new login stays live. A failure before that write, such as an account
  name kae cannot detect, takes no such backup. This holds without an interrupt as well;
- one that had logged the tool out and left no login fails `auth_missing` (exit `3`), and
  the previous login is restored from the backup without `--restore` too. This holds for
  a login that ends so without an interrupt as well. Without an account name kae cannot
  detect one then, so it exits `64` instead, after the same restore.

A signal before the login starts keeps it from starting, changes nothing and exits `128`
plus the signal's number. One during the capture or the restore is dropped. SIGKILL,
SIGQUIT and a power loss still end kae midway; `kae rollback --to <id>` with the login's
backup (`kae backup list`) puts the previous login back. What the official login did at
its provider stays done: `codex login` can revoke the previous login before the browser
approval ([ROADMAP.md](ROADMAP.md)), and a restored copy of a revoked login needs a new
login. The global `kae relogin <tool>` runs the same flow.

`kae relogin claude <account> --scope global` differs while the official login runs:
SIGINT and SIGTERM end that login, and kae captures nothing, even when the login had
finished just before. The login of the same account then stays live without being
registered (exit `11`), and another account's is replaced by the previous login (exit
`10`; § Named Claude relogin). Once the official login has ended by itself, a signal
stops neither the capture nor the restore.

**An existing account is not given another account's login.** When the named (or
detected) account already has a snapshot, kae compares the live login with it before
capturing, through the switch-away recapture's attribution guards: claude's identity
record (`accountUuid`, `emailAddress`, `organizationUuid`) and the owner comparison of
claude's and codex's credentials ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md)). When
the live login is another account's than the one the snapshot records — or the
snapshot holds an identity record and the live identity is not one — kae refuses
with exit `10`
(`unsafe_refused`) and writes no snapshot. The login form then restores the pre-login
live state from its backup **with or without** `--restore`, so the other account's
login is not left live; that login is not kept (it is a fresh login, so no earlier copy
of anything is lost). `--no-login` changes nothing. The message names no id or email;
it names `kae add <tool> <account>` for keeping that login under another name and
`kae account rename` / `kae account rm` for giving this name to it on purpose. When
the refused login is the account's own and only the snapshot's saved claude credential
names another account, `kae relogin claude <account> --scope global` repairs the
snapshot (§ Named Claude relogin). Not refused: an account never captured, and,
against a snapshot that records an identity, a live login whose identity record is
absent, unless the owner comparison finds its credential to be another account's.

First, for every existing claude account, kae compares the ids that the live credential
carries with the live identity record. When they name different users, one of the two is
older than the other, and kae refuses whatever the snapshot says, because the capture
would save the login of one account with the record of another.

A snapshot that records no identity, or whose recorded identity is not a record (which
the `identity_record_invalid` remedy `kae add --no-login` repairs), is compared through
kae's other records that are no secrets, unless the owner comparison finds the saved
credential to be the same account's. The first that decides counts:

1. claude: the identity digest in the snapshot's metadata. One captured without an
   organization matches the account in any organization. The digest covers the address,
   so the same user under another address does not match, as in the identity record.
2. claude: the account that the identity file of the account's managed login names, by
   user id and organization id and not by address. Another organization is another
   account, as in the identity record. A managed login of another user does not count
   when the address recorded for the account or the one `--identity` gives is the live
   login's: a `/login` inside the managed login can have changed it.
3. Every tool that reports an email: the `identity` in the snapshot's metadata, when it
   and the live login's are both email addresses, letter case aside. A label or a login
   handle is not compared, so kae cannot tell two copilot accounts apart here, and
   neither is an older address when the command gives `--identity`.

Each refusal has the same exit code and consequences as above, and the message says
which record it is. What it names next depends on that record:

- **An address settles it**: 3, and 2 for another user whose live identity record has an
  address. An address can change, so the message also names
  `kae account set-identity <tool> <account> <its address>`, after which that login is
  accepted.
- **No address settles it**: 1, and 2 otherwise. The message names only the steps above:
  another name for the login, or `kae account rename` or `kae account rm` to give this
  name to it. After a rename, the managed Claude login of the renamed account still holds
  the name, and the next `kae add` names the command that frees it.
- **The credential and the identity record differ**: the message names only the login that
  captures the account again, which writes both. `kae account rm` and a capture without a
  login would delete the saved login and then save the two together under the name.

When none of them decides, the capture proceeds. The comparison reads no further
credential; with no live identity record it reads the saved one, once, to see that the
snapshot records none.

An auto-detected name takes the email's local part, so two accounts can land on one name;
the second is refused by these checks. With no live credential at all, the capture fails
`auth_missing` (exit `3`) as for a new name.

**Nor a copy worse than the one it holds.** In the same place and with the same
consequences (exit `10`, no snapshot written, the login form restoring its backup), kae
refuses a live copy that needs a re-login while the snapshot's copy is usable, and,
for a tool whose refresh token rotates single-use, one the snapshot's copy supersedes
or that kae cannot order against it, and for codex an older login of the snapshot's own
owner — the switch-away recapture's downgrade guard
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Ordering two copies of one credential).
Nothing backs up a snapshot, so that overwrite could not be undone. The message carries
the guard's reason and names `kae relogin <tool>` for the active account and
`kae add --restore <tool> <account>` otherwise; for a Claude account whose managed
relogin runs here it names `kae relogin claude <account>`, or, while the snapshot
records no identity, the login that captures the account again (`recapture`,
§ Output Rules). A newer copy is captured as before.
`--dry-run` runs neither check.

**A global login refuses kae's isolation in the shell.** The `kae add` login flow and
`kae relogin` outside a bound directory (§ kae relogin Semantics) run the login with the
shell's environment, so where that environment carries kae's isolation the tool would
write into the store kae's own variable names while kae compares and captures the
global store. Where any tool's per-directory isolation variable, or this tool's
isolation or credential variable, points into kae's stores, both exit `64` before the
backup and the flow, naming the variable. Below or inside a bound directory (mise
active) the message points `kae add` at a shell outside the bound directory and
`kae relogin <tool>` at the bound directory itself. Under this tool's global isolated
home (`kae use -i`) there is no bound directory to point at: the message says that
kae's isolation for the tool is active in this shell and that kae cannot log the tool
in globally until it is off ([ROADMAP.md](ROADMAP.md) § Re-login under global isolated
mode). Another tool's global isolated home does not redirect this tool's login and is
not refused. `kae add --no-login` is not refused either: it reads the global store with
kae's own variables hidden.

**A codex login that mixes two accounts is refused.** When the live codex login's
conflict verdict is a Conflict ([ADAPTERS.md](ADAPTERS.md) § Resident processes), both
forms refuse the capture with exit `10` (`unsafe_refused`), write no snapshot and leave
the active account as it was; the message names the tool and the account and no id or
email, and its remedy is `kae add <tool> <account>` without `--restore`, which would
put the mixed login back live. The login form's failure then follows its usual path (`--restore` puts the
previous login back). `--dry-run` does not run the check, so it does not report the
conflict.

**codex resident processes.** `kae add codex` reconciles codex's managed daemon and
the ChatGPT app by the rules of § kae use Semantics, with two differences. The login
flow decides the account, so the probe runs after the flow and after the lock is
released, and compares the daemon with the account finally left live — the
restored one under `--restore`, so a restore back to the daemon's own account does
nothing. An `auth_unchanged` exit, and a flow whose capture or restore fails,
reconcile nothing. `kae add --no-login` leaves the live login as it is, so it
restarts and quits nothing, gives no session warning and, like every run that
cannot restart the daemon, does not connect to it; its JSON result's `residents`
is `[]` (§ `kae use ... --json` (the switch report)), with `--dry-run` too.
`kae doctor --yes` reports a daemon that is not using the live login's account
(§ `kae doctor --json`, `resident_drift`). `--no-restart` and `--yes` mean what
they mean for `kae use`. The notices of `kae add` and `kae rollback` name
the command they come from rather than a switch.

**Account name auto-detection.** The account name is optional. With it omitted
(`kae add <tool>`), kae derives a default from the live login identity: the
`--no-login` form reads the current live state, the login form reads the
post-login state (the name is resolved only after the flow exits). The raw
identity is sanitized to `[a-zA-Z0-9._-]` (an email keeps only its local part
before `@`), capped at 64 chars. An explicit name always wins. Detection per
tool: claude `~/.claude.json` `oauthAccount.emailAddress`; codex `auth.json`
(or the keyring payload) `id_token` email claim, else `account_id`; opencode
the `/openai` access token's `https://api.openai.com/profile` email claim, else
its `accountId` UUID; copilot `config.json`
`/lastLoggedInUser.login`; cursor `cursor-agent status` (`✓ Logged in as
<email>`); agy the active Google account in `~/.gemini/google_accounts.json`
(`.active`; `kae add` refuses opencode and agy before it reads either).
Every tool exposes an identity. A detection failure
(logged out, unreadable), or an identity that sanitizes to empty, is a usage
error (`64`) naming the explicit form — never a silent fallback.

**Detected identity is recorded.** At capture (both the explicit-name and
auto-detect forms, login and `--no-login`), kae stores the raw detected identity
(the full email or account id) in the snapshot's `identity` field, separate from
the sanitized account name, so accounts that sanitize to the same name stay
distinguishable. It is best-effort: a detection failure leaves it blank and
never errors, and a snapshot captured before the tool gained identity stays
blank until re-captured (`kae add --no-login <tool> <name>` while logged into
that account backfills it). `kae ls` / `kae accounts` / `kae status` show it with
`--full` or `--json` (§ Output Rules); use either to tell such accounts apart.

## Recovery guidance

Choose the destination before changing authentication. Check `kae status` in the
intended directory and `kae ls --pins` for bindings. A snapshot name is not proof
that the current live login belongs to it. If the account or store is uncertain,
verify both in the tool and its environment before login or capture.

| Situation | Next step |
|---|---|
| Claude login expired, expiring or missing, any registered account | Run `kae relogin claude <account>`, in a bound directory as well, and approve as that account. Claude's own `/login` as kae's current account (the statusline and `kae ls` name it) also works; the kae command is recommended because it checks the account before it selects the login. While the real Claude user settings name a managed login, kae refuses the Claude logins into the global item that the ordinary terminal no longer reads ([§ kae add Semantics](#kae-add-semantics) lists them). It renews the account's managed login, which every Claude using the account reads, ordinary terminals included, and enrolls the first one (it enrolls one only on macOS: § kae use Semantics). Whether the account is active does not change the command. With no credential directory entry in the real user settings (after updating from a kae that copied logins into the global item), the re-login of the active account also points ordinary terminals at the managed login it renewed (§ Named Claude relogin). After a restore (a failed switch or `kae rollback`) the entry can hold the empty value, which selects the global login: after the re-login, run `kae use claude <account>` so that they read the managed login it renewed. The messages for the active account then add that step; `relogin_command` stays the re-login. Kae names this one command in every Claude re-login message, and JSON reports that name it carry it as `relogin_command`, an argument vector (account rows, and errors such as `managed_login_required` on macOS; off macOS that error carries none, and for an account whose capture records no identity it carries `recapture` instead: § Output Rules). Where the managed relogin cannot run and the real user settings name no managed login (§ Named Claude relogin), the messages and an account row's `relogin_command` name the global login instead: `kae relogin claude` for the active account, `kae add --restore claude <account>` otherwise. A directory bound to its own store (not the managed login) renews that store with `kae relogin` without an account, or the named form with `--scope directory` (the bound-directory row below). |
| A re-login or restore cannot confirm the bound credential mapping of a directory | The directory's kae fragment does not name its store the way kae writes it, after a hand edit for example. Run `kae pin <profile>` there, with the `-i` or `-t` it was bound with: it writes the whole fragment again, with the accounts of the profile, so an account set there with `kae pin <tool> <account>` has to be set again. `kae pin <tool> <account>` edits the existing one and keeps the problem |
| The Claude user settings file is a link (exit `10`) | kae writes the managed login's reference into `~/.claude/settings.json` and does not write through a link. Replace the link with a copy of the file it points to, then run the command again |
| Other tool: global snapshot stale or expiring, account active | Confirm the account and intended global store outside a bound directory, stop other sessions using its credential, then run `kae relogin <tool>`. Select that account in the official login flow; kae captures it and keeps it live. Do not use `--restore` here: it would put the account's own older copy back, so kae refuses it. |
| Other tool: global snapshot stale or expiring, account not active | The same prerequisites, then `kae add --restore <tool> <account>`. Select that account in the official login flow; kae captures it and restores the previous live state. |
| Snapshot, payload or recorded identity missing/invalid | Verify that the live tool is logged into the intended account in the global store before `kae add --no-login <tool> <account>`. Capture records that login; it does not renew expired authentication. If logged out, first take the login path above. |
| Bound-directory credential needs login | Check the bound account with `kae status` there, stop other sessions using its credential, then run `kae relogin <tool>` in that directory and select the bound account. It selects the bound store itself and retains its attribution/refusal checks. |
| `kae doctor` reports `plaintext_fallback` (macOS Claude) | Follow the plaintext Claude credential steps below the table. |
| Tool has no kae-driven login | For global recovery, log into that account through the tool first, then verify the global store and capture with `--no-login`. Before manual bound-directory login, verify mise activation, trust and the effective tool environment select the bound store; changing directory alone is insufficient. See § kae add Semantics and § kae relogin Semantics for supported flows. |

**Plaintext Claude credential.** On macOS, `plaintext_fallback` names a
`.credentials.json` in Claude's credential base dir that Claude Code itself wrote
without Keychain access ([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution).
A kae launch of Claude from a terminal in the macOS login session moves the file
into a preservation record once it is no longer in use (§ kae run Semantics), and
`kae preservation restore <id>` from such a terminal puts it back. The steps below
are for a file kae keeps: one you restored, a registered account's login newer
than kae's snapshot of that account, or one in a store whose Keychain item is
missing. Such a file may hold the newest copy of a login, and one kae cannot
attribute must be kept until you know whose it is
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Never harvest a copy you cannot attribute).
1. Quit the Claude processes started without Keychain access — under ssh or mosh,
   or under a terminal server started from one. Use Claude from a terminal in the
   macOS login session; `keychain_interaction` in `kae doctor` identifies a
   session without that access.
2. Read which registered account the file matches in `kae doctor`. For a match,
   confirm that account's own login still works — `kae status` without a stale
   credential, or its managed launch for a Claude account with a managed login —
   before treating the file as redundant. When it matches no registered account or
   cannot be attributed, keep the file until you know whose login it is.
3. Move the file into a private (`0700`) directory outside the credential base
   dir instead of deleting it. Do not capture it with `kae add --no-login`: capture
   reads the Keychain item, not this file.
4. Run `kae doctor` again and confirm `plaintext_fallback` is gone, then run
   `claude auth status` from a login-session terminal and confirm the selected
   account. Delete the moved copy only after the matched account's login is
   confirmed.

codex's resident processes — the ChatGPT app, the managed daemon
(`codex app-server daemon`) and long-running codex sessions — keep running after a
login and may keep using the previous account. `kae use`, `kae add` and
`kae rollback` restart the daemon themselves when it is not using the account they leave live, and
offer to quit and relaunch the ChatGPT app (§ kae use Semantics); long-running
sessions still have to be restarted by hand. The manual steps are for a login made
without kae, a run with `--no-restart` or a hook, and a restart kae reported as
failed or unverified: quit the app and the long-running sessions and run
`codex app-server daemon restart`, in the form § kae use Semantics gives under
**The manual step** when the shell exports another `CODEX_HOME`. If codex says "Your access token could not be
refreshed because you have since logged out or signed in to another account.
Please sign in again." right after a switch or login, restart the same processes.
On 2026-10-05 that message after a `kae add` cleared once the app and the daemon
were restarted; a daemon refusing to adopt the account on disk
([ADAPTERS.md](ADAPTERS.md) § Resident processes) is the likely, unconfirmed cause.

`kae backup list` supports choosing an explicit global rollback target;
`kae preservation list` supports choosing an explicit original-store restore.
Neither list establishes credential ownership, payload availability or successful
restoration, and neither restoration path renews an expired login. Read
§ `kae rollback --json` and § kae preservation Semantics before restoring.

For list diagnostics, use the HOME/XDG locations in
[DATA-MODEL.md](DATA-MODEL.md) § Directory Layout (XDG), preserving the environment
used for the failed command. `config_invalid` calls for checking the selected
config and permissions with `kae doctor`; `enumeration_failed` calls for checking
that the resolved state directory is a directory and accessible.
`metadata_unreadable` calls for checking file and parent-directory permissions;
`metadata_invalid` calls for comparing metadata format with the data model;
`unexpected_entry` calls for inspecting the entry type without following symlinks.
Keep damaged or unexpected entries while investigating, rather than deleting them
to clear a warning. An entry digest is an anonymous filename reference, not an
account or a restore ID. Human list guidance remains on stderr; JSON retains the diagnostic codes without adding action fields.

### Claude login of another account

Claude's own `/login` writes where the ordinary terminal's Claude reads, and
kae does not stop it. A `/login` as kae's current Claude account is the same
renewal as `kae relogin claude <account>`. A `/login` as another account
leaves the current account's login with that other account until it is
renewed; kae reports it and changes nothing back.

Kae compares the account the real home's `~/.claude.json` records
(`oauthAccount`) with the identity digest captured for kae's current Claude
account. The comparison reads that file and kae's own metadata only: no
credential, no Keychain item and no secret backend. It is skipped while Claude
has a global isolated selection, when the current account has no captured
digest, and when the file records no account or cannot be read. A capture
that recorded no organization matches its account's login in any
organization, since it cannot tell them apart. Whether
Claude rewrites `oauthAccount` when its `/login` writes the managed login
the user settings name has not been measured; the comparison sees only what
the file records.

**Who owns the credential.** On macOS, a shared `kae use`, `kae run -s` and
`kae run claude <account>` also read the credential in the managed login they are
about to use and compare the user and organization stored beside it with the
account's ([SECURITY.md](SECURITY.md#unattended-keychain-reads) owns the read and
its three-second limit). Another account's credential stops them with exit `10`
and `ownership_mismatch`, naming `kae relogin claude <account>`, before a backup
and before the child starts, so the notices below stay until that re-login. A
credential kae cannot read, or one without those ids, is not called another
account's: one warning on stderr, and the command goes on with its exit code. A
switch also puts that warning in the `warnings` of its claude result. A
switch to the current account that got that warning while the user settings already
name its login and `~/.claude.json` records another account leaves that record as
it is, since it is the only trace of the `/login`, and its `actions` do not list
that file. `kae use --auto`, which no
person starts, does not read the credential: it neither stops nor warns for the
owner, and leaves that same record as it is, and out of its `actions`. The switch `kae relogin claude <account>` makes
for an ordinary terminal does not read it either, since the re-login just verified
the account. `--dry-run` does not read the
credential and predicts neither the refusal nor a record left as it is. `kae rollback` and the restore of a
failed switch do not check it. `kae run -i --managed-login` checks more strictly
([ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch).

When the two differ, kae names the registered account that matches the
recorded one, or says "another account" for an account kae has not
registered, and ends with the one re-login for the current account
(§ Recovery guidance). On macOS, while the real user settings hold the empty
value a restore writes, the message and the statusline then add
`kae use claude <account>`, which moves the ordinary terminal to the managed
login that re-login renews; `relogin_command` stays the re-login. It never
prints the email address or provider IDs.
The finding appears in:

- `kae ls` and `kae status` as a warning on stderr after the report, and
  `kae use` after a switch that includes Claude. Warnings do not change the
  exit code.
- `kae ls account --json` and `kae status --json` as
  `claude_login_mismatch`: `tool`, `account` (kae's current account),
  `signed_in_as` (only for a registered account) and `relogin_command`.
  The desktop app reads it from its account listing.
- `kae doctor` as `current_login_other_account` (§ `kae doctor --json`), also when
  only the credential in the current account's managed login is another account's.
- The Claude statusline of an ordinary real-home session
  (§ Claude statusline input).

Every surface reports it only while Claude is enabled in the configuration.

## kae ls Semantics

`kae ls` lists **places** — directories a user wants to reach — beside the
account view. Bare, it shows these groups in order: `account` (every captured
account, with its detected `identity` (table column: `--full`), blank when absent, and every defined
profile, each with an active marker and, when kae has one, that account's
subscription windows — the data otherwise split across `kae accounts` and
`kae status`), `pin` (every bound directory), a group for each **relevant** tool,
`repo` (the Git repository root of the current directory) and `kae` (kae's
config, data and state directories; the credential store and file-backend secrets
live under data and get no row of their own). A tool is relevant when it has a
governing binding (below), an effective project level at the current directory,
or (claude) an existing session directory. It takes no locks and does not change
accounts, credentials, or config. It may update the usage cache described in "Subscription windows in
listings"; a failure to write that file does not change the exit code.

**Targets.** `kae ls <target>` shows one group. The target words are `account`,
`pin`, `repo`, `kae` and a tool name. Exact words match first; a prefix resolves
against tool names only (`cl` is `claude`, `a` is `agy`, and `c` is an ambiguous
usage error naming its matches). `kae ls <tool>` shows that tool's accounts and
its places; `kae ls account` is the account group alone, and its JSON is the
accounts-and-profiles report without `places`. `kae ls --pins` is an alias of
`kae ls pin`, and `kae accounts` keeps its accounts-only output.

`kae ls account --cached-only [--json]` returns the same account/profile shape
using the existing local/cache usage resolver without provider requests or usage
cache writes. It preserves ownership, attribution, veto, expiry and reset checks;
missing readings remain missing. It does not save quota history or refresh a
credential. The flag is valid only for the exact `account` target; other targets
are usage errors before store or provider work. Ordinary listings are unchanged.

The untargeted text listing keeps each tool's places compact. The number carries
an asterisk for an effective place. A terminal can abbreviate the middle of a
long path. Use `kae ls --full` or `kae ls <tool>` for complete paths and place
details. The JSON paths and `--at` numbers have the same meaning in each view.

The `kae ls account --json` report, including `--cached-only`, includes
`global_isolated` from the same state as the accounts' shared `active` flags.
The array uses the `{tool, account, home}` shape from `kae status --json`.
An empty array means no global isolated selection is recorded.

The same report includes `claude_plaintext_fallback`, the path of each file
the `plaintext_fallback` check of § `kae doctor --json` would report, in its
order: the real home's `~/.claude` first, then the registered Claude accounts'
credential stores. Each path is found by an `lstat` alone; the field carries no
attribution and nothing read from the file. Each path is absolute, ends in
`.credentials.json` and appears once. It is `[]` when there is none,
including off macOS, outside the Keychain driver and with Claude disabled.
`kae doctor` names whose login a file holds, and § Recovery guidance gives the
cleanup.

Each Claude account row's `relogin_command` is the argument vector of the
re-login the row's messages name: `kae relogin claude <account>`, or where the
managed relogin cannot run (§ Named Claude relogin) `kae relogin claude` for
the active account and `kae add --restore claude <account>` otherwise
(§ Recovery guidance); readers run it rather than composing one. Each account row's `relogin_warning_store` names the
store whose health decides that row's re-login warning. `managed_login` marks
a Claude account whose selected provider-owned login
(`shared_config_login_at`) serves its launches, unless that account is the
tool's global isolated selection. `saved_credential` marks every other row,
judged by `credential` and `relogin_by`. The field is absent when the
recorded selection is unreadable and in a watch `baseline`, which is written
before the managed-login lookup. An absent value supplies no warning target.

A Claude row carries `user_settings_reference: true` when the real Claude user
settings name a generation of that account's managed login (§ kae use Semantics)
and kae's `real-home` record names the account, so ordinary terminals use the managed login and a shared-config relogin of the
account also renews theirs. The field is absent otherwise, including when the
entry is absent, holds the empty value or a value that is not a managed login,
the settings cannot be read, or the record is missing or names another account,
as after an older kae rewrote `state.json` ([DATA-MODEL.md](DATA-MODEL.md) § State). Adding it kept `schema_version` at `1`.

**Open conversations a switch may stop.** Each Claude account row of `kae ls`,
`kae ls account` (with `--cached-only` too) and `kae ls claude` carries
`account_choice` in JSON (§ kae use Semantics, **Stop counts beside switch
candidates**); `kae accounts` rows do not. When a switch to a listed account may
stop a conversation, or kae cannot tell, human output adds the count of every
Claude account below the accounts table: the number, `N or more` when some
conversations could not be checked, or `not known`, with the command that writes
the approvals where one exists. Otherwise it adds nothing. With the user's own
`CLAUDE_CONFIG_DIR` no count is known, and one line says so instead of a row per
account; JSON keeps `account_choice` on each row. Off macOS kae cannot
match the session registry's processes: the row's `registry` has the state
`unsupported` with no `conversations`, and human output says nothing.

The report also includes `global_selection`, with one entry per listed tool containing
`tool`, `mode` and, unless `mode` is `unknown`, `account`. It is the
recorded global selection a switch for that tool starts from. A recorded global
isolated account gives `isolated`; otherwise the single shared `active`
account gives `shared`. A selection naming an account outside the report, or
no single active account, gives `unknown`. Like `global_isolated`, it is
recorded state, not a running session's login, and it does not change which
store an ordinary or isolated launch reads. The field is absent when the
recorded selection is unreadable; a watch `baseline` carries it.

**Places-only tool listing.** `kae ls <tool> --places-only` lists that tool's
places without building account or subscription readings. It does not query the
secret backend or usage providers. Explicit user-level forms (`-s <tool>` and
`-i <tool> <account>`) also accept it. The target must be a tool; bare listings,
`account`, `pin`, `repo`, `kae`, `--pins`, and combinations with `--current` or
`--at` are usage errors. Other selector validation stays the same. `--full` adds
no columns to this projection. Text uses the existing place table; JSON contains
`schema_version`, `tool`, and `places`, without `accounts`. Existing place order,
missing-path markers, warnings and exit behavior are retained. Tools without
place discovery return an empty `places` array.

**Places and numbers.** Only place rows are numbered, per group from `1` in list
order; the text tables mark a path that does not exist `(missing)`. Account and
profile rows are shown but are not places. `--at N` prints the
path of the row `kae ls <target>` numbers `N` (a number past the end is a usage
error). Numbers change as places come and go; agents read `--json` paths instead.
`--current` prints the target's current place: for a tool its effective user
level, for `pin` the nearest ancestor bound directory (binding any tool), for
`repo` the repository root.
No current place (no governing binding, no repository, no matching level) exits
`7` (`not_found`); `kae` has three places and no current one, so `--current` on
it is the several-matches usage error below. `--current` and `--at` need a
target, and `account` rows are refused.

**Tool levels**, in list order: the effective user level, claude's session row,
the effective ancestor project levels (nearest first), the project levels below
the current directory, and the real home when another user level is in effect.
kae resolves places for claude and codex, whose project levels are `.claude/` and `.codex/`; the other
tools list their accounts and no places until a documented or measured discovery
rule exists. Ancestors stop before HOME, whose `.claude/` and `.codex/` are the
real homes; when the repository root is HOME or above it, every ancestor below
HOME is inside the repository. Ancestors are walked through the current
directory's physical parents, so a directory reached through a symlink into a
repository finds that repository's levels; a path keeps the spelling the current
directory was reached by for as long as that spelling names the same directory.

- **User level**: `-i <tool> <account>` names that account's global-isolated
  home and `-s <tool>` the real home (source `explicit`). Without them, the
  tool's **governing binding** decides — the recorded binding (fragment) of the
  nearest ancestor bound directory whose fragment binds that tool, not the
  shell's environment — giving that directory's store (source `pin`, and that
  directory's mode `shared`, `isolated` or `tree`). It is per tool because mise merges
  nested fragments per variable (mise 2026.9.17, 2026-09-30): under an inner fragment
  that exports only `CODEX_HOME`, the outer fragment's `CLAUDE_CONFIG_DIR` still
  applies, and a fragment exports variables only for the tools it binds.
  A bound directory reached under another spelling (a symlink, `/tmp` against
  `/private/tmp`) is named by the path its breadcrumb records, so its store and
  its `pin` row are the recorded ones.
  Otherwise what applies globally: the `kae use -i` home recorded in state (source
  `global`, mode `sync`), else the real home (source `global`, mode `auth`);
  only this last step reads `state.json`, so an unreadable one fails a tool's
  user level and not the `pin`, `repo` or `kae` groups. A
  fragment that cannot be read is warned about on stderr and passed over, and
  kae's global mise fragment — which the default XDG layout puts at HOME's
  fragment path — is not a binding.
- **claude session row** (kind `session`): `<user level>/projects/<name>`, the
  directory holding the transcripts of claude sessions started in the current
  directory. It follows the effective user level, `-s` and `-i` included, comes
  right after it, and is not added for the real-home row listed beside another user
  level. It is always listed and marked `(missing)` until claude has written there;
  a missing one is reached by neither `cd` nor `open` (§ kae open and kae cd
  Semantics). No selector chooses it (`--current` is the user level; `--project`,
  `--below` and `--home` name other levels) and it has no root, so `--root` leaves
  it out. codex stores sessions by date and has no such row.
  `<name>` is claude's name for the working directory, which kae derives instead
  of listing `projects/`:
  - The directory is the process's **physical** working directory as the kernel
    names it (`getcwd`), so a symlink is resolved (`/tmp` is `/private/tmp`) and a
    case-insensitive filesystem gives the on-disk case, whatever `PWD` or the
    typed path says. If it cannot be read, only this row is left out, with a
    warning that does not change the exit code.
  - The path is NFC-normalised (a decomposed name and its composed spelling are one
    directory). Each UTF-16 code unit that is not `[A-Za-z0-9]` becomes `-`: an
    astral character gives two dashes, and CJK or accented letters, `.`, `_` and
    spaces each give one.
  - A converted name over 200 characters is its first 200 characters, `-`, and the
    base 36 of the absolute value of Java's `String.hashCode` (`h = h*31 + unit`,
    int32, widened to 64 bits before the absolute value) over the NFC path's
    UTF-16 units; the suffix is at most 6 characters.
  - `CLAUDE_CODE_PROJECT_DIR_NAME` in kae's environment replaces the name when it is
    1-64 of `[A-Za-z0-9_-]` and not a device name (`con`, `prn`, `aux`, `nul`,
    `com0`-`com9`, `lpt0`-`lpt9`, any case), and only where claude would honour it,
    which is with `CLAUDE_CONFIG_DIR` in the launching environment: for a
    binding, a `kae use -i` home and an explicit `-i`, which export it, and for the
    real home only when the user's own `CLAUDE_CONFIG_DIR` named it. The variable a
    binding exported is not counted under an explicit `-s`. An invalid value, or a
    valid one without `CLAUDE_CONFIG_DIR`, leaves the derived name.
  - The rule is claude's, measured, and re-verified on upgrade
    ([VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions). Transcripts
    sit in the directory named for the working directory itself, so a
    subdirectory and a linked worktree each have their own row and their own name.
    claude's `memory/` sits only under the repository root's name and is not a row.
- **codex** reads `.codex/` from the current directory up to the repository root,
  and outside a repository only the current directory's: documented
  (https://learn.chatgpt.com/docs/config-file/config-advanced, read 2026-09-30) and
  measured with codex 0.159.0 on 2026-09-30, where an empty `.git` directory did not
  count as a root. The root is resolved through
  `git rev-parse`, never from a `.git` layout. Project trust is not consulted.
- **claude** counts the current directory's own `.claude/`, every `.claude/` from
  the current directory up to the repository root (in a linked worktree, the
  worktree root), and — above the root or outside any repository — an ancestor
  `.claude/` only when it holds `CLAUDE.md` or `AGENTS.md`. Each claude project
  row says what claude reads there (`applies`): `settings` (`settings.json`, the
  current directory's only), `local-settings` (`settings.local.json`, the
  repository root's when the current directory is inside a repository whose root
  is not HOME, else the current directory's), `skills-agents` (`skills/`,
  `agents/` or `commands/`, from the current directory up to the repository root,
  or the current directory's alone outside a repository) and `instructions`
  (`CLAUDE.md` or `AGENTS.md`, from the current directory and every directory
  above). The two settings rules were measured with claude 2.1.283 on 2026-09-30;
  the `skills-agents` and `instructions` rules are documented, not measured. Sources,
  read 2026-09-30:
  https://code.claude.com/docs/en/settings, https://code.claude.com/docs/en/skills,
  https://code.claude.com/docs/en/sub-agents and
  https://code.claude.com/docs/en/memory. The documented exception that keeps
  `settings.local.json` in the current directory when the root or its `.git` or
  `.claude` entry is not owned by the user is not modelled, and `applies` lists
  only what exists.
- **Below the current directory**, a repository's tracked and non-ignored files
  under a `.claude/` or `.codex/` directory (`git ls-files --cached --others
  --exclude-standard` with `:(glob)**/.claude/**` and `:(glob)**/.codex/**`
  pathspecs) name the levels; outside a repository a walk finds them in
  directories up to three levels down, following no symlink, entering no hidden
  directory, visiting at most 5000 directories and never reporting the real
  homes. A listing git refuses is warned about and leaves the below rows out.
  Files such as `CLAUDE.md` are not places.

**Selectors** apply to a tool target with `--current`: `--project` is the nearest
effective ancestor project level, `--below` a project level below the current
directory, and `--home` the real home. `--root` on a project or below place
prints the directory holding its `.claude/` or `.codex/`, with `--current
--project|--below` or with `--at N`. When a selector matches several places,
`--current` is a usage error naming each with its number. Usage errors (`64`):
`-s` with `-i`; `-i` without both a tool and an account; an account without `-i`
(a shared home holds whichever account is active, so `kae ls claude side` and
`kae ls -s claude side` are refused); `-s` or `-i` on a non-tool target; `-i`
with `--home` (`-i` resolves the user level, `--home` selects the real home); two
level selectors; a selector without `--current`; a selector on a non-tool target;
`--current` with `--at`; `--pins` with another target.

**Errors.** When `config.toml` cannot be read, the rows that need it — the
account group and a tool group's accounts — report the error on stderr, the other
groups are still shown, and the exit code is `2`. A request that needs no config
(`kae ls pin`, `repo`, `kae`, `--current`, `--at`) exits `0`. With `--json`, a
config error is the JSON error object with exit `2`, never a partial report. In
bare `kae ls`, any other group that fails — the bound-directory index or the
current directory — is left out with a warning on stderr, in human output and
`--json` alike: `accounts`, `profiles` and the other groups are still emitted and
the exit code does not change. The account group also reads `state.json`, so an
unreadable one fails bare `kae ls` as a config error does — the error on stderr
with its exit code in human output, the JSON error object with `--json` — and the
tool groups are left out with it. A one-group request (`kae ls pin`,
`kae ls repo`, `--current`, `--at`) whose own group fails still fails with that
error.

`--json` keeps `schema_version: 1` and `[]` arrays; the reports are in
§ `kae ls --json`.

`kae ls pin` (and its alias `kae ls --pins`) lists every directory bound with
`kae pin`, from anywhere: its number, directory, a `*` for the current one,
profile (`(ad-hoc)` when the account set matches no named profile), mode, and the
bound account per tool. It
is the answer `kae status` cannot give — `status` reports the directory it is run
in, which is the wrong question once a repository has one worktree per agent and
each binds a different account. Read-only, no locks, and `--json` publishes
`bound_directories` (`[]` when empty).

**A store is not a binding.** A directory is listed only while it still has a
fragment to read: `kae unpin` deliberately keeps the store so a re-pin restores
the directory's sessions, and a single-tool re-bind leaves the previously bound
tools' stores behind, so listing stores would name directories that are not bound
and re-binds that land where nothing reads. A directory whose recorded path is absent
is likewise left out here — `kae doctor`'s `pin_stale` reports that it may have been
deleted or moved and leaves its store untouched. `--json` does publish the store
path each listed binding names (`stores`, below), which is still the fragment's
reading: a path there is where the tool is pointed, not a directory kae looked for.

An **unreadable** fragment is a different case from an absent one and is not
silently dropped: the directory is left out of the listing with a stderr warning
naming it and the error, and the exit code stays `0`. It reads no config either,
so a malformed `config.toml` — which makes plain `kae ls` exit `2` — does not stop
`kae ls --pins` answering which account each directory is running.

## kae open and kae cd Semantics

`kae open` opens one place in the platform file manager and `kae cd` moves the
shell to one. Both take `kae ls`'s target words (without `account`, whose rows
are not places), explicit resolution, level selectors, `--root` and `--at N`,
with the rules and usage errors of § kae ls Semantics, and add `--pick` (below).
They always choose one
place, so they take no `--current` — it is their default — and no `--pins`; they
print no report, so `--json` is a usage error (`kae ls <target> --current --json`
publishes the path). Neither takes a lock or changes anything.

**Selection.** Without `--at`, the target's current place is the one `kae ls
<target> --current` prints, with the same selectors. A level selector without a
target applies to the one tool kae resolves places for (claude, codex) that a
governing binding binds here. A place whose directory does not exist — `kae ls`
marks it `(missing)` — exits `7`.

**No single place.** No target; a level selector without a target when zero or
several such tools are bound; a selection that matches several places (`kae`,
several `--below` levels); or a target with no current place here (`pin` outside
every bound directory, `--below` with no level below), whose candidates are the
places `kae ls <target>` lists — with `--root`, those that have a root; for the level
selector without a target, every place of that level of each bound tool, or of both
place tools when none is bound. Only a
target with no candidate at all (`repo` outside a repository, `pin` with nothing
bound, a tool kae resolves no places for) exits `7`; `kae ls --current` keeps its
`7` for every case without a current place. Every candidate set leaves out places
whose directory does not exist, since choosing one exits `7`, and keeps `kae ls`'s
numbers for the rest; with none left, the request exits `7`. A set goes to the
picker, or without a terminal to a list.

**The picker** opens when all four hold: stdin is a terminal (asked by ioctl, so
`</dev/null` is not one), the controlling terminal `/dev/tty` opens for reading and
writing, `TERM` is not `dumb`, and the terminal reports a size (0 rows or columns
counts as no terminal). Stdout is not consulted, because `kae cd`'s is
read through `$(…)`: the picker is drawn on `/dev/tty`, inline without taking over
the screen, and erases itself on exit, so stdout carries only the chosen path
(`open` opens it). It opens even over one candidate.

- **Rows.** The candidate set under a heading per group: groups holding a place
  relevant to the current directory (the binding governing here, a tool `kae ls`
  shows, the repository) first, each in `kae ls` order, then the rest (a pin group
  with no governing binding, then kae). A project or below place is its root with the
  `.claude/` or `.codex/` directory indented beneath it as its bare name; choosing the
  root gives the root and choosing the level its own path, and with `--root` only the
  root lines are shown. A row shows the displayed path, its kind, the dimmed `kae ls`
  number and the account when set; the level directory's line carries none of these,
  its root line's being the place's. Account rows never appear, and the same path can
  appear under two groups. Headings are not selectable.
- **Filter.** Typing filters at once. Terms are separated by whitespace, all must be
  substrings of the row's displayed path, absolute path, kind and group, case
  insensitively; so `q` and `/` are filter text, not commands (a deliberate
  departure from the Go CLI standard's `/` filter and `q` quit: a path filter
  needs `/`), and a terminal paste filters like typing. A group with no match hides its heading, a matching level
  keeps its root row (dimmed, and the cursor lands on the level that matched), and
  with no match the picker says `no matching place` and Enter does nothing.
- **Keys.** Up, Down, Ctrl-P and Ctrl-N move over the rows (headings skipped, no
  wrap), PgUp, PgDn, Home and End jump, and the cursor starts on the first row. Enter
  chooses. Backspace and Ctrl-U edit the filter. Esc clears a filter, and cancels when
  there is none; Ctrl-C cancels.
- **Layout.** At most the terminal height minus 2 lines, scrolling within, but never
  fewer than the filter line and one row (the hint line goes first when space is
  short). A path too long for the width is cut
  from the left with `…`. Widths follow the renderer: East Asian ambiguous
  characters such as `…` take one column unless `RUNEWIDTH_EASTASIAN` is true,
  whatever the locale. `NO_COLOR` and `--no-color` draw
  no color.
- **Cancelling** exits `130` (`cancelled`) with nothing on stdout or stderr. A
  terminal failure exits `1`.

**Without a terminal**, including `</dev/null` — which keeps scripts and the smoke
block deterministic from an interactive shell — the set is a usage error on stderr
followed by the candidates, one per line as the command that reaches it (`kae open
claude --at 3` and the path), and exits `64`. A level selector without a target lists
each tool's places of that level in the same form.

**`--pick`** opens the picker over the places `kae ls <target>` lists even when the
target has a current place; without a target, over every place; with a level
selector, over every place of that level (not only the first one a plain request
takes), of the bound tools or of both place tools when none is bound; with `--root`,
over the rows that have a root. `--pick` with `--at` is a usage error, and without a
terminal it lists the same rows under exit `64`.

**`open`** runs `open` on macOS and `xdg-open` on Linux, found on `PATH`, with the
path as its one argument, and prints nothing on success. kae waits for the opener
process to exit, not for a file manager it starts: the opener's stdin and stdout
are the null device and its stderr is kae's, none of them a pipe a lingering file
manager could hold. Without that opener, or on another platform, it prints the
path on stdout and a warning on stderr and exits `0`. An opener that exits
non-zero exits `1`; its own error output has already reached stderr.

**`cd`** is the **kae shell function**, which `kae completion <shell>` prints after
the completion script — so rc eval (`eval "$(kae completion zsh)"`), the mise
enter hook and `--install`'s print-only choice define it, and a completion file
does not (§ Shell completion). The function passes every command but `cd` to the
binary (`command kae`). It is defined with the `function` keyword so that a
user's `alias kae=…` does not break the eval. For `cd` it runs the hidden `kae __cd` with the same
words, which resolves exactly as `kae open` does and prints the path on stdout,
and changes directory (`builtin cd --`; fish: its `cd` function, which keeps
`$dirprev` and `cd -` working) only when that exits
`0` with a path. Otherwise it returns that exit code, and the entry's stderr
reaches the terminal unchanged. `kae __cd` is internal to the function, like
`kae __complete`, and hidden from `kae help`. Without the function, `kae cd`
reaches the binary, which cannot move its parent shell: it exits `64` and
suggests `cd "$(kae ls … --current)"` with the words it was given (`--at N` in
place of `--current` when given; `--json` and `--format` left out, and `--pick`, which
`kae ls` has no spelling for).

## kae app Semantics

`kae app` runs the ChatGPT desktop app with a saved codex account beside the **shared
ChatGPT app**, the one on the real Codex home, whose account `kae use` changes. Each has its
own login and settings, and all show the same conversations. It works on macOS
only: elsewhere every form exits `5`. The one tool is `codex`; another tool exits
`5` too. kae never quits an app here.

Each account has one **app home**, a Codex home and a browser data directory under
kae's data directory ([DATA-MODEL.md](DATA-MODEL.md) § ChatGPT app homes). Nothing
in it is read as a saved login, a quota source or a session of the account.

### Open an account's app

`kae app open codex <account>` writes the login copy, prepares the settings, starts
the app and waits up to 15 seconds for it to run. The account must be saved
(exit `7` otherwise).

- **Login.** The app gets a copy of the account's login without its refresh token
  ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Login copies),
  so no browser approval is needed. kae takes the copy from the login that lasts
  longest among the saved login, the account's shared-config login and the one in
  the real Codex home, and only from a login of the same user and workspace as the
  saved one. When all of them have expired kae opens nothing, exits `3` and names the
  commands that renew the login. A login kae cannot copy, such as an API key, one
  with `other_sessions` or one kept in the Keychain, exits `5`. When kae cannot read
  the saved login from the secret store it exits `9` and names no re-login, because the
  login itself may be valid. Each open brings the copy up to date; a copy that already
  lasts as long is kept.
- **How long the login lasts.** The copy works until its access token expires, and the
  app cannot renew it. kae renews it only through the account's shared-config login, and
  only when that login has a grant of its own, independent of the saved login and of the
  one in the real Codex home ([Codex shared-config relogin](#codex-shared-config-relogin)).
  The [steps below](#renew-the-login-of-an-accounts-app) renew it otherwise. After them,
  `kae app open codex <account>` gives the app the new login; while the watch runs, an
  open app gets it without that.
- **A login made inside the app.** When the app holds anything other than kae's copy
  for this account, kae leaves it unchanged, opens nothing and exits `10`. To start
  over, quit the app and run `kae app rm codex <account>`.
- **Settings.** The app works on its own copy of `config.toml`; kae never writes to the real
  one. Left out of the copy are the settings the app writes with paths of its own home: a
  `notify` of its Computer Use, three variables of its `node_repl` server and its bundled
  marketplaces. The app adds its own. `sqlite_home` names the place of the shared databases
  (below), also when the real file has none. `AGENTS.md`, `AGENTS.override.md`,
  `skills`, `rules` and `prompts` are links to the real ones, under the checks of a
  shared-config launch.
- **Conversations.** Every codex account has the same ones: those of the real Codex home,
  or of the user's own `CODEX_HOME` ([ADAPTERS.md](ADAPTERS.md) § Codex conversations). The app
  lists them whichever account they began under, and what is sent in one goes out with the
  app's account. Codex keeps its memories and goals with them, so those are shared too. A
  conversation that is open in one app or terminal is refused in another until the first lets
  it go. In a terminal, the list of `codex resume` shows only the conversations of the
  signed-in account (codex 0.179.0). [`kae resume codex`](#kae-resume-semantics) lists those of
  all accounts, and `codex resume <session-id>` opens one by its ID.
- **Conversations an app kept for itself** under an earlier kae move there when the app is
  opened while closed. kae replaces no file. One whose ID is there already, and a file kae
  does not know, stay in `kept-conversations` of the app home, with a warning. Codex then
  enters each into its list, with its name; an archived one loses its name, because Codex
  names none. When that fails, the conversations have moved all the same, a warning says so,
  and the next Codex that kae starts goes on. While a Codex still uses one of them, nothing
  moves and the warning says to quit it. For an app that is open, the warning says to quit it
  and open it again.
- **Conversations of an earlier `kae run codex <account>`** are in the shared directory
  already, but not in its list. The first launch of the account enters them with their names.
  Entering takes at most 20 seconds of a launch, begins with the conversations that began last
  and goes on at the next launch, so a long history needs several. It goes on also after you keep the conversations apart. What Codex fails on
  stays for a later launch, after three failures in a row only after a wait of an hour up to a
  day; its file stays, and `codex resume <session-id>` can open it. Conversations of subagents
  are not entered.
- **To keep the conversations apart**, name `sessions`, `archived_sessions` or
  `thread-writer-locks` in `shared_denylist_extra` of codex: one of them keeps all three and
  the databases apart, in the apps and in `kae run codex`, from the next start of each. A
  conversation that is shared already stays in the shared history and opens there as before,
  also after `kae app rm`. The apps and runs that are apart do not list or open it. While a
  Codex of the account runs on a copy of its login, its `kae run` keeps what it had and a
  warning says so. The conversations stay apart, with a warning, as well when one of the three
  is a link in the real Codex home or another user can change it.
- **When the settings are copied again.** At an open of a closed app, and only when a setting
  in the real `config.toml` changed since the last copy. kae keeps the copy it replaces as
  `config.toml.previous` and says so, because changes made inside the app are in that file.
  An open app keeps the settings it started with. These do not count as a change:
  - comments, spacing, the order of settings, and the settings left out of the copy;
  - `BROWSER_USE_CODEX_APP_VERSION` of the `node_repl` server and a project's
    `trust_level = "trusted"`, added or removed: the shared app and other tools rewrite them
    on their own. They reach the app with the next copy that another change causes.

  So deleting a project's `trusted` line does not stop the app from trusting it until that
  next copy. To stop it at the next open, write `trust_level = "untrusted"`: any value
  other than `trusted` counts as a change, and so does going back from it to `trusted`.

  When the place of the databases changes, as when an app begins to share its conversations or
  the data directory of one that keeps them apart has moved, the next open of a closed app puts
  the new path in `sqlite_home` and leaves the rest of the copy as it is, which the report
  counts as `kept`.
- **Already open.** The same command brings the login copy up to date and opens the
  app again, which shows the window that exists.
- **Signing out in the app** deletes the copy on this Mac only: the app is started
  with a revocation address that leads nowhere, so the saved login stays valid. That
  also holds for a login made inside the app. The next `kae app open` signs the app
  in again; the watch does not.

Warnings do not change the exit code. One names the time until which the login works, the
`access_expires_at` of the report. When login maintenance cannot renew the login, it names
the commands to go on after that time
([Renew the login of an account's app](#renew-the-login-of-an-accounts-app)); when
maintenance could but is off, it names `kae relogin --automatic enable`; otherwise it
appears only when the login ends within 24 hours. One says that
Computer Use in one of two open ChatGPT apps can act through the other and leave
"Stop Using" in the menu bar (openai/codex#67064), and that quitting one of them while an app
update is waiting can quit the other too. kae does not see such an update: finish the work in
both before quitting one or updating. The first open adds that the app shows the conversations of every account and sends with its
own, that its settings are its own, that permissions such
as controlling the Mac are asked for again, and to open the app again with `kae app open` after an app update.
ChatGPT reopening by itself after an update can do so with the shared app's account
(openai/codex#63039 reports it on Windows); in the one update
seen on macOS (ChatGPT app 26.1212, 2026-12-17) neither app reopened.

While the app is open, [the login maintenance watch](#login-maintenance-watch) and
the automatic job replace the copy once the account's login lasts longer.

### Renew the login of an account's app

`kae app open`, its error for an expired login and `kae doctor` name the commands for the
state the account's shared-config login is in:

| Shared-config login | Commands |
|---|---|
| none, because the account was only added | `kae run codex <account>`, which creates it as a copy of the saved login, quit Codex, then the two `--browser-login` commands of the next row. When it exits `3` because the saved login has expired and the real Codex home has a newer one, go on with those two all the same |
| kae cannot verify that it is independent, or it is not a plain ChatGPT login | `kae relogin codex <account> --browser-login prepare`, then `kae relogin codex <account> --browser-login apply` |
| a copy of the saved login or of the one in the real Codex home, signed out, expired without a refresh token, or independent | `kae relogin codex <account>` |
| kae cannot verify the store, or it holds another account's login | `kae add --restore codex <account>`, or `kae relogin codex` for the active account; both renew the saved login instead |

`kae relogin codex <account>` exits `7` in the first state and `10` with
`ownership_unverified` in the second, so kae does not name it alone there. Without a Chrome
profile for the account, kae names `kae relogin codex <account> --device-code` in place of
the two `--browser-login` commands.

Whether login maintenance renews the new login from then on depends on the saved login
and on the one in the real Codex home, when there is one. kae must be able to tell each
apart from the new one by the rule of
[Codex shared-config relogin](#codex-shared-config-relogin). While one of them is the same
user's and records neither `login_owner_id` nor its sign-in time, nothing renews the new login
automatically: the warning then says that the commands are needed each time a login
expires. The same holds in the last state of the table. An approval in a browser that is
still signed in can carry the sign-in time of an earlier login; nothing renews the new login
then either, although no warning said so before the approval.

### Open the shared app

`kae app open codex` without an account opens the app on the real Codex home. It
exists because macOS answers an ordinary open, `open -b` and, as expected but not
observed, the Dock, with the app that already runs, even when that is one kae
started. While none of kae's apps runs, this is that ordinary open. While one runs, kae
asks macOS for the process IDs of the open ChatGPT apps and starts another copy only
when every one of them is an app kae started. When it cannot tell, kae opens
nothing and exits `10`; while another kae command is opening or removing one of its apps it
exits `4`.

When the shared app is open beside one kae started, kae starts nothing and brings the shared
app's window to the front. It does so only when exactly one open copy is not an app kae
started, and it reads that process's start time before and after, so that a process ID that
changed hands is not reported as the app. kae says the app is in front only after macOS
names that process as the frontmost one. Otherwise it says to switch to the window
yourself. A window that is closed or minimized to the Dock can stay so, because macOS is
asked to activate the app and not to open it again. No Accessibility or Automation
permission is needed ([SECURITY.md](SECURITY.md) § Resident processes).

### List and remove

`kae app list` shows each app home: whether the app is open, its login (`copy`,
`expired`, `missing` after a sign-out, `own_login` for one made inside the app), the
time until which a copy works, and the size on disk. `--light` is for a caller that reads the
list often. It leaves out the size, which takes a walk of every file in each app home, and the
login with its time, which needs the saved login, so it never reads the Keychain.

It also shows the shared app: whether it is open and which account it uses. No interface
tells kae which login a running app holds, so the account is named only when all of this
holds, and is **unconfirmed** otherwise:

- the recorded global selection of codex is a shared one (`global_selection` of
  `kae ls account`), because under global isolated mode the selected account is not the one
  in the real Codex home;
- the login in the real Codex home is that account's: the same user and workspace as the
  login of the last switch to it or, without a record of one and without `--light`, as its
  saved login;
- macOS says whether the app is open; and
- for an open app, only one is open, and its process started after the last switch of codex and
  after the last time kae, or a login it ran, wrote the login in the real Codex home, both of which kae recorded.

An app that was open before either can still use the previous account. `kae use` leaves the
app alone while an app kae opened runs, with `--no-restart`, or when the quit is declined or
fails. `kae run -s codex`, `kae rollback`, and the login that `kae add codex` or
`kae relogin codex` runs change it too ([DATA-MODEL.md](DATA-MODEL.md) § Codex login
change). The report marks that case. Quit the
app and open it again to use the selected account. A switch to the account that was already
selected counts as well, and so does a login to it or one that changed nothing, so the mark
can appear on an app that is right. After an update
from a kae that did not record its writes, the account of an open app stays unconfirmed
until kae next writes the login. kae does not see a login that was changed outside kae, or
by an older kae other than with `kae use`, and changed back. It compares clock times, so it
can also name the wrong account when the clock was set back after the app started.

`kae app rm codex <account>` deletes the app home with the app's settings and
browser data. The conversations stay in the shared history. Those the app still has for itself
move there first, as at an open; when they cannot, kae removes nothing and exits `10`. Only
an app that keeps its conversations apart loses those that it alone has, which the question
says, and only when `shared_denylist_extra` keeps them apart. An app that has some because kae
cannot share a directory of the real Codex home stays, with exit `10`, also with `--dry-run`. It asks first; without a terminal it needs `--yes`, otherwise
it exits `10`. It refuses with exit `10` while the app is open, checked again after the
answer and once more after the app home has been renamed, before anything in it is deleted. When the
app turns out to be open at that point, kae gives the app home its name back; if it cannot, it says
so, and the same command finishes the removal once the app is closed. Only the directory kae created is deleted, and a link in it is removed,
never what it names. What stays at its path are links to the shared conversations, which Codex
finds by that path, and `kept-conversations` when there is one. A removal that stops halfway names the first path that stayed; the
app home is no longer offered by then, and the same command goes on with it. The
saved login is not touched.

### Codex commands inside such an app

A terminal inside an app kae started inherits the app home as `CODEX_HOME`. The login
there is a copy, so `kae use`, `kae add`, `kae relogin` and `kae run -s` refuse with
exit `10` when they would act on codex, under `--dry-run` too. Run them in a terminal
outside that app. Commands for other tools work as usual, and the app home counts
neither as a bound directory nor as the real Codex home.

### Reports

Every form takes `--json` (§ kae schema Semantics). `kae app open` reports
`already_running`, `opened`, `login_copy` (`created`, `replaced` or `kept`),
`access_expires_at`, `config` (`copied` for the first copy of the settings, `replaced` for a
new copy with the previous settings kept beside it, or `kept`) and `warnings`; without an
account, the login and settings fields and `account` are absent. Under `--dry-run` the same
fields say what an open would do.

`opened` is whether kae asked macOS to open the app, or under `--dry-run` would ask. A
caller decides by it and not by the text of a message:

| `already_running` | `opened` | Meaning |
|---|---|---|
| `false` | `true` | the app was started, or, for the shared app, macOS did not say whether it was open already and was asked to open it |
| `true` | `true` | the app was open already, and macOS was asked to show its window; for the shared app beside one kae started, macOS then named it as the frontmost app |
| `true` | `false` | the shared app is open beside one kae started, and kae could not bring its window to the front: the first entry of `warnings` says to switch to it |

An open that fails, or that kae refuses, is an error report and not one of these. `kae app list` reports `apps` and `shared`, and leaves
out one whose removal is unfinished, which the text output and `kae doctor` name. `size_bytes`,
`login` and `access_expires_at` are absent with `--light`. In `shared`, `running` is absent
when kae cannot tell, `account` is absent while it is unconfirmed, and
`started_before_switch` is there, as `true`, only for an app that was open before the last
switch or the last time kae wrote the login.
`kae app rm` reports `removed` and `size_bytes`. No report carries a token, an email
address or a path.

One example of each:

<!-- schema: #/$defs/app_open_report -->
```json
{
  "schema_version": 1,
  "dry_run": false,
  "tool": "codex",
  "account": "side",
  "already_running": false,
  "opened": true,
  "login_copy": "created",
  "access_expires_at": "2026-12-20T01:23:45Z",
  "config": "copied",
  "warnings": []
}
```

<!-- schema: #/$defs/app_list_report -->
```json
{
  "schema_version": 1,
  "apps": [
    {"tool": "codex", "account": "side", "running": true, "login": "copy",
     "access_expires_at": "2026-12-20T01:23:45Z", "size_bytes": 188000000}
  ],
  "shared": {"tool": "codex", "running": true, "account": "main"}
}
```

<!-- schema: #/$defs/app_rm_report -->
```json
{"schema_version": 1, "dry_run": false, "tool": "codex", "account": "side",
 "removed": true, "size_bytes": 188000000}
```

## kae account Semantics

`kae account rm <tool> <account>` deletes a captured account: its snapshot
directory and every secret-backend item. It refuses the **active** account
with exit `10` (`unsafe_refused`) unless `--force`, which also drops the tool
from `state.json` `active` and recomputes the active profile. Any `[profiles]`
entry that maps the tool to the account has that `accounts.<tool>` key removed
in the same run (the profiles are named in the output); `kae account rm` never
refuses on a profile reference. Unknown account exits `7` (`not_found`).
`--dry-run` prints the plan (including the profile edits) and writes nothing.

With the `file` secret backend, an account that has no record but still has secret
items under its exact name (`secret_orphan` in `kae doctor`) is removed the same way,
with the same locks, refusals and codex cleanup. Those items are deleted and named, by
key and never by value, in the output and as `orphan_keys` in the JSON report, and
`secrets_removed` counts them; the text output also names the directory that has no
record. kae deletes only keys of the account namespace that the backend listed for that
tool and name, and lists them again under the locks. `accounts/` has to be a directory
kae can read, and the account's snapshot directory confirmed gone: one that is there
without an `account.toml`, or that kae cannot check, refuses with exit `10` and removes
nothing. So does a name that was registered between kae's first look and its locks. A
listing that fails exits `9`.

Only a store inside the data directory is cleaned up this way. The macOS keychain and
libsecret hold the items of every data directory of the user, such as one under another
`XDG_DATA_HOME`, so an item without a record here can be another data directory's
account. There such a name stays unknown (exit `7`) and nothing is removed.

Removal refuses with exit `10` when global isolated mode selects the account,
or when the generated global fragment is unreadable or differs from
`state.json synced`. This applies to `--dry-run` and is not bypassed by
`--force`; that flag permits only removal of the active account. Stop isolated
children and terminals, run `kae use -s <tool> <account>` to tear down or
reconcile global isolation, then switch away or intentionally retry removal
with `--force`. For claude, removal also refuses, with or without `--dry-run`
and not bypassed by `--force`, while the real Claude user settings name a
generation of the account's managed login, or kae's `real-home` record names
the account ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)): switch the
global login to another account, or remove that `env` entry, first. A settings
file kae cannot read does not stop the removal. A real removal also takes the exclusive per-tool isolation
lifecycle lock before the tool, config, and state locks. A concurrent `run -i`
child or `use -i` operation therefore returns `lock_busy` (exit `4`) without a
write. Dry-run remains lock-free and does not promise the later real run will
find those locks free.

Removal of a codex account also refuses with exit `10`, under `--dry-run` and with
`--force` too, while the account has an app home (§ kae app Semantics), because the
login copy and the settings in it would be left without an account. Run `kae app rm codex <account>`
first. A rename keeps the app home and records the new name in it, also while the
app is open, and refuses a `<new>` that an earlier account's app home still carries.
Both take the app locks of the names they touch. A rename interrupted between the
account and the record leaves the app home under `<old>`; `kae app list` shows it
and `kae app rm codex <old>` removes it.

Removal and rename of a codex account also delete the
[login copy](#a-second-codex-on-one-account) under the name that goes away. A Codex running on it
holds the lifecycle lock, so both exit `4` until it ends. A login that is not kae's copy stays there,
as do the other files.

Removal does not harvest credentials and does not migrate or delete retained
global-isolation homes, credential stores, or their path-derived keychain
items. After logical config/state removal it deletes the snapshot's recorded
secret refs before removing the snapshot directory. If backend deletion fails,
the metadata remains so the same command can be retried after recovery.
Before any of those mutations, removal requires every recorded `secret_ref` to
equal the value derived from `<tool>`, `<account>`, and its artifact name. A
foreign or malformed value is refused with `unsafe_refused` (exit `10`), including
under `--dry-run`; `--force` does not bypass this metadata-integrity guard.

`kae account rename <tool> <old> <new>` renames a captured account: it
copy-then-deletes each secret item (backend keys cannot be renamed in place),
moves the snapshot directory and metadata, updates `state.json active[tool]`
if it pointed at `<old>`, and rewrites every `[profiles]` reference from
`<old>` to `<new>` (named in the output). It refuses an existing `<new>` with
exit `10`, an unknown `<old>` with exit `7`, and sanitizes `<new>` with the
account-name rule. `--dry-run` writes nothing.

If global isolated mode currently selects `<old>` in `state.json synced`, rename
refuses before its first mutation with exit `10` (`unsafe_refused`), including
under `--dry-run`. Stop every process using the old isolated home (both `run -i`
children and terminals activated by `use -i`), run
`kae use -s <tool> <old>`, then retry the rename. For claude — currently the
only tool whose rotating credential harvest is enabled — the retried rename
harvests a newer attributable credential from the retained old home before
copying the account. Other tools still retain the home, but do not harvest it.
Rename does not migrate or delete that old home, its sessions, or its
path-derived keychain item.
For claude, rename also gives every `claude_managed_bindings` record of
`<old>` the account `<new>` ([DATA-MODEL.md](DATA-MODEL.md) § State). The
generation each record names is unchanged, and the
[managed login](ADAPTERS.md#managed-login-source) stays under `<old>`: kae
records it as `<new>`'s login place, so `<new>`'s bindings, launches, quota,
deadline observation and renewal keep using it. A login that makes a
generation under `<new>` moves the bindings and drops the place:
`kae relogin claude <new> --scope shared-config`, unnamed `kae relogin` in a
directory bound to the login, or scheduled browser renewal;
`--renew-managed` refreshes in place and keeps it. Until then, capturing an
account named `<old>`, or renaming another claude account to `<old>` (also
under `--dry-run`), refuses with exit `10` and names that relogin; a named
`kae add claude <old>` refuses before its backup and browser login. A claude
rename refuses with exit `4` (`lock_busy`), before any change, while a
launch, adoption or renewal holds the native lease of `<old>` or `<new>`.

Rename also refuses if the global fragment cannot be read or does not exactly
match the fragment derived from `state.json synced`. This is the crash boundary
between the two atomic file writes: state may have been saved while the previous
fragment remains. The same `kae use -s <tool> <old>` remedy regenerates the
fragment from current state while holding the state lock, even when `<tool>` is
already absent from `synced`; retry rename after it succeeds.

Rename likewise requires every old snapshot `secret_ref` to equal the value derived
from `<tool>`, `<old>`, and its artifact name. A foreign or malformed value is
`unsafe_refused` (exit `10`) before harvest, backend copy/delete, destination snapshot,
profile, or state mutation. A real run repeats this check after taking its locks and
re-reading the old snapshot; dry-run performs the initial check without locking.

The order is three stages, and it is a contract rather than an implementation
detail, because it is what an interrupted rename leaves behind: **(1)** copy every
payload to the new refs and complete the new snapshot dir, **(2)** move the
logical pointers (`[profiles]` references, then `state.json`), **(3)** delete the
old refs and remove the old snapshot dir. Thus the logical pointers never name an
incomplete snapshot. An interruption in stage 3 can leave both directories after
some old refs were already deleted; the new snapshot and its copied refs remain
complete, while doctor can report the old snapshot's missing refs.

An interruption after stage 1 leaves **both** snapshots present, and re-running
the same rename then refuses with exit
`10` (`<new>` already exists). That refusal is deliberately not relaxed — a
half-written rename target is indistinguishable from a name that is genuinely
taken, so tolerating it would mean guessing. Recover by choosing which copy to
keep — `kae ls` shows both:

- **discard the new one** and re-run the rename: `kae account rm <tool> <new>`.
  `<new>` is not active in this window (the flip had not happened), so this needs
  no `--force`, and it removes only the copies stage 1 made.
- **keep the new one**: `kae use <tool> <new>` **first**, then
  `kae account rm <tool> <old>`. The order matters — until the pointer moves,
  `<old>` is still the active account and `kae account rm` refuses it with exit
  `10` unless you pass `--force`.

For claude, stage 3 first moves a later login that another kae saved under `<old>`
meanwhile to `<new>`. When it cannot check for one, such as with that account's snapshot
lock busy (exit `4`), the old snapshot stays and may hold the only later login. The error says so:
make sure that `<new>` still works, or sign in to it again, before the removal below.

If the pointers already select `<new>`, stage 2 completed and `<old>` is a cleanup
remnant, possibly with some missing secret refs from a partial stage 3. Resolve
the error reported by rename, for claude check `<new>` as above, then run
`kae account rm <tool> <old>`; no `--force` is needed. Re-running rename cannot
perform this cleanup because the existing-target guard still applies.

Both hold the per-tool lock plus the config lock, and edit `config.toml`
through a comment-preserving writer (comments, field order, and unrelated keys
survive). Existing backups are **not** rewritten — a backup's `Meta.ActiveBefore`
keeps the old account name, and `kae rollback` re-checks it rather than trusting it
(see [DATA-MODEL.md](DATA-MODEL.md) § Backups).
Rename additionally holds the exclusive isolation-lifecycle lock outside those
locks; `run -i` holds its shared side, so the old path cannot be refreshed while
rename copies and retires the account name.

## kae profile Semantics

`kae profile` manages `[profiles]` entries without hand-editing TOML (the
scriptable, validated counterpart to `kae edit`); every mutation goes through
the comment-preserving writer under the config lock and supports `--dry-run`:

- `save <name>` overwrites profile `<name>` from the current `state.json`
  active accounts (a hand-written `label` is preserved; stale tool mappings are
  not). No active accounts exits `7`.
- `set <name> <tool> <account>` sets one `accounts.<tool>` mapping, creating
  the profile if absent. The account must be captured (else exit `7`); the
  profile name, tool, and account are validated.
- `unset <name> <tool>` drops one mapping; if it was the last, the now-empty
  profile is removed (and `default_profile` cleared if it pointed there).
  Unknown profile or tool exits `7`.
- `rm <name>` deletes the whole profile. Removing the `default_profile` exits
  `10` unless `--force`, which also clears `default_profile`. Unknown exits `7`.
- `default <name>` sets `default_profile` (unknown profile exits `7`); bare
  `default` prints the current value; `default --clear` empties it.
- `list` (alias `ls`) prints every profile with its accounts and marks the
  default; `--json` gives `profile_list_report` (below). It reads the
  configuration only and takes no lock.

`default_profile` is the profile `kae pin` binds when none is named, the one bare
`kae use` applies when neither `-P` nor `KAE_PROFILE` names one, and the one
`kae mise init` uses.

A profile edit never rewrites a bound directory. Its fragment keeps the accounts
it was bound with and still exports `KAE_PROFILE=<name>`, so the edited mapping
reaches that directory at its next `kae pin <name>` with the flag of its mode
(`-i`, `-t`; without one `kae pin` binds shared), or where bare `kae use`
resolves the profile there. When the edit removes the profile (`rm`, or `unset`
of its last mapping), the directories stay bound to a profile that no longer
exists, and the profile's companion bindings are deleted with it. `save`, `set`,
`unset` and `rm` name each directory with the `kae pin` that re-binds it: on
stdout, and after a real removal as a warning on stderr. Their JSON report
(`profile_report`, the same with `--dry-run`) carries:

- `bound_directories`: the bound directories whose fragment records the profile,
  sorted by `directory`, each with the `mode` it was bound in (absent when the
  fragment records none kae writes).
- `bound_directories_incomplete`: `true` when the bound-directory index or a
  fragment could not be read, so the list may miss one.
- `removed_profile`: `true` when the edit deletes the profile.
- `removed_companions`: the companion ids deleted with the profile, sorted.
- `cleared_default`: `true` when the edit empties `default_profile` (`rm --force`
  of the default, or `unset` of the default's last mapping).

<!-- schema: #/$defs/profile_list_report -->
```json
{
  "schema_version": 1,
  "default_profile": "main",
  "profiles": [
    {"name": "main", "accounts": {"claude": "main", "codex": "main"}, "default": true},
    {"name": "side", "label": "Side", "accounts": {"claude": "side"}, "default": false}
  ]
}
```

<!-- schema: #/$defs/profile_report -->
```json
{"schema_version": 1, "ok": true, "dry_run": true, "action": "rm", "profile": "main",
 "cleared_default": true, "removed_profile": true, "removed_companions": ["git"],
 "bound_directories": [{"directory": "/work/main-app", "mode": "isolated"}]}
```

## kae pin-plugins

For Claude tree and isolated bindings, select an enabled local user plugin to
install separately in each private configuration. This works with kae alone.
Initialize the configuration with `kae init` before saving a preference.
Close Claude in the target before changing plugin files.

- `kae pin-plugins set ask orch-hooks@dotfiles` saves a preference. Substitute
  your trusted `plugin@marketplace`. A successful ordinary pin or Claude rebind
  reports missing or stale files. Approve by running `kae pin-plugins apply`
  in the directory with the binding. Use `apply --dry-run` to inspect it first.
- `kae pin-plugins set auto orch-hooks@dotfiles` also applies the selection on
  those future bindings, including repeat pins. A plugin warning leaves a
  successful binding in place. Preview, guarded plan, custom `--config` and JSON binding paths
  do not install plugins. Inspect those bindings separately.
- `kae pin-plugins set off` clears the selection and leaves installed files in
  place. The default is off. Use `set --dry-run` with the same arguments to
  preview a preference change.
- `kae pin-plugins status [--json]` reads the policy and indexed private
  bindings. JSON includes `schema_version`, `mode`, `plugin`, `revision`, `pins` (directory
  and state) and `incomplete`. An incomplete scan can omit bindings. States
  are `off`, `missing`, `disabled`, `stale`, `unsafe` and `ready`. Check the
  source installation as well as the destination for missing or disabled
  entries. Resolve conflicting or linked files manually. After an upstream
  update, inspect status and apply in each affected directory.

For a conditional save, pass the revision from status, for example
`kae pin-plugins set auto --expected 2 -- orch-hooks@dotfiles`.
Each successful save, including `off`, advances the revision. A stale
revision returns exit 12 without changing the policy. An explicit `apply`
also refuses a selection changed since the command started. Reread status
and review the current choice before saving again. The CLI accepts
unconditional changes when `--expected` is omitted. A revision tracks
saves through `pin-plugins set`. Editing TOML directly or with `kae edit`
does not advance it automatically. To check the effective policy too,
pass `--expected N:MODE:PLUGIN`, e.g. `--expected 2:ask:orch-hooks@dotfiles`
or `--expected 0:off:`. Both comparisons run under the config lock.

`ready` describes the files. Restart Claude and check `claude plugin list`
and the hook's behavior in that directory. See [supported packages](ADAPTERS.md#private-claude-pin-plugins).

## kae pin and mise init Semantics

`kae pin [-s|-i|-t] [<profile>]` binds the current directory to a profile by
writing a kae-owned mise fragment `./.config/mise/conf.d/kagikae.toml`; the
user's `mise.toml` is **never** touched.

The fragment is kept out of `git status` by an entry in the repository's shared
exclude file — `$GIT_COMMON_DIR/info/exclude`, resolved by asking git rather than
by assuming a layout — **not** by editing a tracked `./.gitignore`. Two
consequences worth knowing:

- **One entry covers the main checkout and every linked worktree.** A worktree's
  own `$GIT_DIR/info/exclude` is not consulted at all, while the common one is
  honoured everywhere, so binding a repository plus its worktrees leaves none of
  them dirty.
- **Outside a repository (or with no `git` on `PATH`) kae writes no ignore rule
  and says so by omission** — the report names the exclude file it used, and
  simply does not mention ignoring when there was none to record. Nothing is
  watching the fragment there, so this is not an error.
- **Failing to record the rule never fails `kae pin`.** It is the last step, so
  by then the stores are materialized, the credential is written and the fragment
  is in place — the directory *is* bound. An error there would skip the
  superseded-credential sweep below and swallow the export fallback a non-mise
  shell needs, on every re-run, since the cause does not go away. So kae warns on
  stderr (naming the reason, and that the fragment still needs ignoring some other
  way), leaves the exit code at `0`, and omits the `ignored via` clause. This is
  reachable: the exclude file lives **outside** the directory being pinned, so
  binding a linked worktree writes into the *main checkout's* `.git`, which can be
  unwritable while the worktree is fine.

A directory name is interpolated into a *pattern*, not a path, so kae escapes the
wildmatch metacharacters (`\ * ? [ ]`) in it. Without that, pinning a
subdirectory called `[wip]-feature` writes a rule git reads as a character class,
which matches nothing — while `kae pin` reports the fragment as ignored.

**Store links.** A bind also leaves one symlink per tool in the bound directory:
`./.config/<tool>` → the store that tool's isolation variable is pointed at, the
same absolute directory the fragment's `[env]` block exports (the store of the
binding's mode). A store is named after a hash of the directory's absolute path, so
without the link the only thing here that names it is the fragment's `[env]`
line — a path to read out and retype rather than one to open. The links are
recorded in the exclude file exactly as the fragment is.

- **They are pointers; the store is never moved into the directory.** What that
  does and does not expose — and the one setting where it is a real hazard — is in
  [SECURITY.md](SECURITY.md) § Store links in a bound directory.
- **`--no-link` leaves none here**, and removes the ones kae already made: it is a
  statement about the directory rather than about this run, so an earlier pin's
  link does not survive it still naming a store. On `kae pin <tool> <account>` it
  therefore covers the whole directory, not only the re-bound tool.
- **Anything kae did not write is left alone.** A real directory, a real file, or
  a symlink aimed outside kae's isolation root at `./.config/<tool>` stays exactly
  as it is: kae warns on stderr, names the store there instead, skips that one
  link, and the bind still succeeds with exit `0`.
- **A bind converges on the tools it binds.** A tool dropped from the profile has
  its link retracted rather than left naming a store this directory no longer
  binds, and a re-bind moves only the re-bound tool's. A tool with no store — one
  that keeps its real home, an uncaptured account, a credential that cannot be
  isolated — gets no link, because a link must not name a directory that does not
  exist.
- **`kae unpin` removes them and keeps the stores.** The link belongs to the
  binding, not to the store: a kept store a re-pin restores from is not a reason
  to keep a pointer to it in a directory that is no longer bound. Only kae's own
  links are removed.

`kae unpin` leaves the exclude entry in place, symmetrically with the store it
keeps for a re-pin. A `./.gitignore` line written by an older kae is also left
alone: a duplicate ignore rule is harmless, and removing a line from a tracked
file is a change kae was not asked to make. The profile defaults
to `default_profile`. `kae pin <tool> <account>` re-binds **one** tool in
the directory, leaving the others, the mode and the sharing set intact; a mode flag there is a usage error (`64`), because the mode is the
directory's. It recomputes `KAE_PROFILE` from the new account set and re-applies
that profile's companions in lockstep (cleared when the set is ad-hoc), so a
one-tool re-bind never leaves a stale git/token identity bound; see
[ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md). In a directory with no binding,
`kae pin <tool> <account>` exits `7` (`not_found`), as `kae unpin` does, and says
how to bind one tool there: create a profile with
`kae profile set <name> <tool> <account>`, then run `kae pin <name>`. `kae p` is
the alias. `kae unpin` deletes the kae-owned fragment and
also strips a pre-v0.7.2 kagikae marker block from `mise.toml` (so `kae unpin &&
kae pin` migrates cleanly), leaving the user's own `mise.toml` content and any
isolation directories (with their login state) intact. With `--json` it prints the
report in § `kae unpin --json` instead of the lines above.

`kae pin --dry-run <tool> <account>` previews a re-bind in the directory where
the command runs. The directory itself must already bind that tool. A binding
in an ancestor alone gives `not_found` (exit `7`). The preview reports the
current mode, the accounts, and the resulting profile and companion bindings.
The fragment must have unique binding records and a valid `[env]` table with a
home export for every bound tool. Incomplete or unrecognized fragments give
`unsafe_refused` (exit `10`). Older fragments without a separate credential
export can still be previewed.
It reads the target account's capture metadata without opening the secret
backend or taking a pin lock. It writes nothing. A successful preview is
advisory. Credential availability, write permissions and concurrent changes can
still affect a later re-bind. Mode flags and `--no-link` are rejected in the
single-tool preview with exit `64`.

To apply a reviewed re-bind, pass its `review_digest` as
`kae pin --json --expect-plan <digest> <tool> <account>` from the same working
directory. The account, mode, and reviewed effects must still match. Guarded
Apply rejects `--dry-run`, mode flags and `--no-link`.
The CLI checks the plan before acquiring the existing pin lock and checks again
under the lock before writing the pin record, stores or credentials. It
checks that the target tool's current home is the one its mode uses and
validates the complete proposed fragment before the first mutation. It can
create internal lock files while acquiring the lock, including when a change
between the first and second check causes refusal. A refusal leaves the project
binding and credential data unchanged.

The lock serializes other cooperating operations for the same pin ID.
Other directories, global config/account operations and upstream refreshes do
not share that lock. Apply uses the rechecked profile and companion plan for
this invocation. A preview reserves neither a binding nor a credential.

**A first binding with a preview.** `kae pin --dry-run [-s|-i] <profile>` previews
binding the directory where the command runs, which has no binding of its own yet.
It is the confirmation a caller such as the Desktop app shows before it binds a
folder; the profile form without `--dry-run` keeps binding with no preview. The
profile is required, because a `default_profile` edited between the preview and
the apply would change what was confirmed. `-s` (the default) and `-i` choose the
mode; `-t` and `--no-link` are usage errors (`64`). An unknown profile is
`not_found` (`7`), as for `kae pin <profile>`.

The preview writes nothing, takes no lock and opens no secret backend. It reads the
configuration, each account's capture metadata, the fragments of the directories
above, and asks git for the repository's common directory. It refuses with
`unsafe_refused` (`10`) when:

- the directory already has a fragment, whatever its content and whether or not it
  can be read: a change to an existing binding goes through the single-tool
  re-bind above;
- `.mise.toml` holds a pre-v0.7.2 kagikae block, which would bind the directory
  twice;
- `.config`, `.config/mise` or `.config/mise/conf.d` exists as anything but a real
  directory. Apply checks this again just before it writes the fragment; a symlink
  put in place after that check is not caught;
- the directory is HOME, or its fragment path is kae's global mise fragment;
- an account's capture metadata names another account's secrets;
- no tool of the profile has a saved login kae can bind here.

The report lists each of the profile's enabled tools with its account and what the
binding does for it: `bind` (a saved login is bound), `no_saved_login` (its own
settings and sessions are bound with no login, which `kae pin` warns about too) or
`not_supported` (the tool keeps its usual home under this mode). `bind` is read from
the saved login alone: a credential store kae finds it cannot give the directory
(codex on the keychain store) is still a warning of the apply, as of `kae pin`. A tool that gets a
store says whether it is `new` or `existing`: an earlier binding of this
directory, since removed with `kae unpin`, left its store, and its sessions come
back.

mise merges nested fragments one variable at a time, so a binding above keeps
applying here to every variable the new binding does not set. Each tool row says
what applies to the tool here `now` and `after` the binding: the account of the
nearest bound directory that binds it, or its usual home. A tool the new binding
does not set and a directory above binds is listed as `kept_above`, and a
companion variable a directory above sets and the profile does not is listed in
`companion_env_kept`: the binding above keeps applying to them. `governing_binding`
names the nearest bound directory above. `writes` lists what the apply writes, in
order. A preview reserves nothing.

To apply it, pass the preview's `review_digest` as
`kae pin --json --expect-plan <digest> [-s|-i] <profile>` from the same directory
with the same mode flag. The digest covers the directory's path and device and
inode, the absence of a fragment and a legacy block, the mode, the profile's
definition and the tool and security configuration that decide its stores and
fragment, the complete fragment the apply would write, each tool's store and
whether it exists, each account's capture time and artifact presence, the companion
plan, every binding above and the Git exclude file's path. It contains no credential
payload or companion value. Apply plans again before it takes the pin lock and once
more under it, and refuses with `unsafe_refused` (`10`) when either plan differs;
a refusal leaves the directory, its stores and the credential data unchanged, apart
from the internal lock files that taking the lock can create. The lock serializes
cooperating operations for this directory only: the directories above, global
configuration and upstream logins are not locked, which is why their state is in
the digest. They are compared when the apply plans under the lock; a change after
that plan, such as an account saved again in the moments before the write, is not
caught. Whether a secret can be read, write permissions, the content of the Git
exclude file and an upstream tool refreshing its login concurrently are not covered.

Apply then binds exactly as `kae pin <profile>` does, in the same order: the
directory's record, the stores and the credential copies, the profile's companion
files, and the fragment last, followed by the store links and the Git exclude entry.
Just before it writes the fragment it checks again that there is none, that the
fragment's parents are real directories, and that both the directory's path and the
working directory are still the reviewed directory, so a directory removed and
created again at that path during the apply is not bound. A failure before the fragment leaves the directory
unbound: the report says `not_bound` after reading that no fragment exists. The
record, the stores and the credential copies stay, as after `kae unpin`, because
other directories bound to the same account read those credential copies; preview
and apply again to continue. Store links and the Git exclude entry keep their
existing warnings and never fail the apply. The binding reaches Claude and Codex
started after it through mise, which may first ask for `mise trust` in the
directory; sessions already running keep their environment.


A per-directory credential kae **cannot read or date** is the one case where the two
commands differ on more than which stores they look at. A bind's sweep keeps it — it may be
a working login in a shape kae has not been taught, and a bind was not asked to destroy
anything — and says that `kae unpin --purge` removes it. `--purge` does, and says what it is
destroying, because keeping it there strands a secret nothing else kae offers can address.
Same asymmetry as an account that no longer exists, for the same reason: it turns on what
was asked for, not on the state.

**Scoped to the cases the sweep reaches at all**, which is where that "nothing else can
address it" holds: a **keychain item** (reachable only from the string kae hashes its
service name from), the credential of a per-account store, and a file a migration just
moved out of its store. A file credential still sitting in a per-directory store that
`unpin` keeps is not swept in either mode — see the two-case file rule below — and it needs
no escape, because a path the user can name is one the user can delete.

Both commands sweep a **superseded per-directory credential**: a re-bind to another
account re-keys the credential store, and a mode change (`-s`, `-i`, `-t`) moves
every tool it binds to the new mode's config store — which since the per-account
credential store leaves that account's credential where it is, but still moves the
directory off a store a **pre-split** binding left a credential in. Either way the
store the directory used before is unreachable, and its credential would otherwise
be one nothing points at. A tool the new mode does not bind (codex, when `-t`
replaces an `-s` or `-i` binding) is treated as a tool dropped from the profile.
Its store link is retracted, its store is kept, and a file credential in it
(codex's `auth.json`) is kept by the two-case file rule below. A keychain item is
the case that is easiest to miss, and the common one: it lives
under a per-directory service name that appears nowhere in kae's data dir, and no
kae check reports the item itself — `credential_unsplit` names the *directory* whose
re-bind would remove it, which is the closest thing there is. Only the credential goes — the store directory, its
sessions and its settings stay. **Which store kinds a file credential is taken
from is stated once, below**, with the migration case that made it more than the
item; do not read the keychain wording here as the rule. The sweep runs after the
new binding is in place, reports each removal, and never changes the exit code.

**A deletion here is final, so the sweep harvests too**, by the same rule and with
the same refusals as a bind (above): the item can hold the copy that refreshed
last, and nothing rebuilds a credential that was never in an account snapshot. An
item holding a usable copy kae cannot preserve is therefore **kept, not deleted**,
with the reason on stderr — a leftover secret is a smaller fault than a cleanup that
destroys a login. Known ways to reach that, and **not a closed list**: kae could not
**read** the item, or its payload is not a shape kae recognizes (which may still be a
working login, and is what an upstream format change looks like); kae cannot
**attribute** the store to an account — an isolated store names its account in its own
path, while a shared store's comes from the binding being replaced, so one left over
from an older binding may have no name kae can read; no account of that name exists any
more; the account's snapshot exists but could not be read, so a later run may still
manage it; or the harvest itself declined, for one of the reasons above.

One usable copy *is* deleted, and only by `kae unpin --purge`: one belonging to an
account that no longer exists (`kae account rm`, or a `rename` that moved it). There
is nowhere to preserve it now or ever, and a purge is where the user asked for these
credentials to go, so keeping it would strand a live token no kae command can address.
The sweep a **bind** runs makes the opposite call on the same state and keeps it: that
command was asked to bind something, not to destroy a login — deleting there destroyed
the newest copy of a renamed account's credential, which is the defect the asymmetry
closed. Both arms name the account.

Which of the two a given store gets turns on where its credential lives, and neither
catches a `kae account rename`, which harvests for itself before it writes —
[CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Never harvest a copy you cannot attribute
states both.

One store the binding **does** still point at is swept as well, and only in this
shape: a directory bound before v0.17.0, whose credential has just moved into the
account's own store. Its per-directory copy is then addressed by a name nothing
resolves any more, so leaving it is a full copy of a live account that no reader can
see — and one a shell exporting only `CLAUDE_CONFIG_DIR` would find and refresh,
invalidating the copy every other directory now shares. That is the whole migration:
re-running `kae pin` moves the credential and takes the old copy with it.

`kae unpin --purge` extends that to the directory's *current* stores, which plain
`unpin` deliberately keeps so a re-pin restores the directory. Sessions and
settings survive `--purge` too; only the credentials go, and a re-pin restores them
from the account snapshots. Because the sweep harvests first, `--purge` needs kae's
secret store: if it cannot be opened, kae warns and leaves the credentials in place
rather than deleting logins it has no way to preserve. A newer Claude login in the directory's own
store is saved before the binding goes. When that save fails, such as with the account's snapshot
lock busy (exit `4`), nothing changes and the command can be run again; if it keeps failing, plain
`kae unpin` removes the binding and keeps the login. When the account was removed or renamed
meanwhile (exit `10`), a second run deletes the login. When `kae ls` shows the account under a new
name, make sure first that its login works, or sign in to it again.

A **file** credential is deleted in exactly the two cases where it is not the copy
its own store still reads: the account's credential store, which holds the credential
and nothing else, and a store the migration above just moved the credential out of.
What is kept is a per-directory store's file that is still the one that store reads —
it sits beside the sessions and settings that survive an unpin. The unit is the
artifact, which for claude is a pointer inside `.credentials.json`, so the document
is left behind without it.

An account's **shared** credential store is a separate case with its own rule
([ADAPTERS.md](ADAPTERS.md) § Per-account credential store). It is not one
directory's to delete, so a bind's sweep never touches it, and `--purge` takes it
only once nothing points at it any more: every bound directory's fragment and
`state.synced`, counted after this directory's own binding is gone. A count kae
could not complete keeps the credential and says so, because "no reference found"
and "kae could not look" differ by exactly one logged-out sibling. Known sources —
**not a closed set**: an unreadable fragment, an unreadable state file, and a store
whose breadcrumb cannot be read (one bound by a kae older than that record). The last
does not clear itself, so a single legacy store leaves `--purge` permanently unable
to remove a per-account credential; `kae doctor`'s `pin_stale` is what names it. When
kae keeps a credential because bindings still use it, it prints how many.
For Claude, purge also needs the exclusive account lease. If the store is
busy, kae removes the binding and keeps the credential, with a warning.
A fragment that names a managed Claude login generation does not reference the
store, and purge never deletes that generation's directory or Keychain items. Purge
of such a binding removes the account's store under the same rule
([ADAPTERS.md](ADAPTERS.md) § Managed login source).

`kae pin` defaults to **shared** (`-s`); pass `-i` for isolated or `-t` for tree.
The three are mutually exclusive (passing two is a usage error, `64`), and `-t`
is `kae pin`'s alone: `kae use -t` and `kae run -t` exit `64`.

- **`-s` / `--shared`** (default): the fragment points each tool at a
  per-directory shared home (`isolation/<pin-id>/<tool>/shared/`): every
  real-home file except the hard-coded denylist (`.credentials.json` and
  `.claude.json` for claude, `auth.json` for codex) is symlinked in; the account's
  credential and identity are written privately (same rule as `-i` below). Every
  symlink whose name is not in the intended share set is retracted, so the bind
  converges on that set instead of only growing: that covers an entry which is now
  **denied** (the denylist governs existing bound directories, not only new ones)
  and one the real home **no longer has**. When
  that real home cannot be enumerated, or lists nothing shareable at all, kae has no
  intent to converge on: it warns on stderr and retracts nothing (docs/ADAPTERS.md
  § Per-directory shared bind for why that way round).
  Settings, sessions, and memory are shared with the real home while who the
  directory is logged in as is private to it. The bound account is recorded in
  the fragment so `kae status` and the profile match survive re-entry. See
  docs/ADAPTERS.md for the per-tool denylist and `shared_denylist_extra`.
- **`-i` / `--isolated`**: the fragment points `CLAUDE_CONFIG_DIR` / `CODEX_HOME`
  at the per-account isolated config dirs
  (`isolation/<pin-id>/<tool>/isolated/<account>/config/`): all state (auth,
  sessions, memory, settings) is private to the account. Items listed in
  `tools.<tool>.isolated_shared_items` are symlinked from the real home; the
  account's credential is written privately. Re-running refreshes the opt-in
  links and the credential, and retracts the link of an item removed from the
  list. The configured list is the statement of intent here, so an item still on
  it keeps its link even when its source is missing.

  The credential comes from **the account's own snapshot**, so binding an account
  that is not currently active is exact. It is written to the
  *account's* credential store rather than the directory's, and the fragment carries
  a second env entry pointing at it, so every directory bound to one account reads
  one credential while keeping its own sessions ([ADAPTERS.md](ADAPTERS.md)
  § Per-account credential store). On macOS a Claude account with a selected managed
  login is bound to that login instead, and kae writes no copy of the credential, so the
  account's `kae run` conversations can stay open; a bind that writes the credential store,
  and any bind under the explicit macOS file driver, exits `4` (`lock_busy`) until they are closed
  ([ADAPTERS.md](ADAPTERS.md#managed-login-source)). A directory bound before v0.17.0 keeps its
  own copy until it is re-pinned; `kae doctor` names it (`credential_unsplit`). It is
  written where the tool bound to that directory actually reads it — a file at
  `0600`, or the keychain item that binding resolves, with any superseded plaintext
  copy removed. What decides which item is the adapter's rule, stated once in
  docs/ADAPTERS.md § "Credential storage resolution".

  **Except where a store already holds a newer copy, which kae harvests into the
  snapshot first.** The tool refreshes the credential inside the directory, in
  place, and claude's refresh token is single-use: the copy that refreshed last is
  then the only one that can refresh again. Overwriting it with an older snapshot
  therefore logs the directory out rather than merely dating it back, and nothing
  offline says so until the tool fails mid-session (docs/VALIDATION.md). So kae reads
  the copy that is there, compares `expiresAt`, copies the newer one into the account
  snapshot — reporting `kae: harvested …` on stderr — and then writes that.

  When it declines a copy it could not **attribute** in the account's own credential
  store, the bind leaves that copy in place instead of writing the snapshot over it, and
  says so — every directory bound to the account reads that one copy, so a bind is not
  entitled to replace it on missing evidence. The binding is still written and the exit code
  is still `0`; nothing else of kae's is, for that artifact: no credential, no superseded
  plaintext copy removed, and no identity label (which is what a later bind would otherwise
  attribute against) — and where the bind is moving this directory to a *different* account,
  the label the previous binding left is **removed**, so the tool shows no cached account
  there until it runs. That is the honest record rather than a fault: leaving it is how a
  keep destroys what it kept, because the next run reads it as this directory's own reading
  of the new account's store. A directory bound in isolated mode keeps its label, which
  belongs to the account that dir is keyed by; a tree-bound one is treated as a shared
  one, because its store is account-agnostic too.
  Whose the copy is, is answered by the directories **currently reading
  that store** — so binding a second directory to an account you are already using is not a
  refusal at all: the sibling agrees, and the bind harvests the copy and writes it back. The
  refusal is for a store nothing reads yet, and for readers that disagree with each other. A
  remedy is named only where the pin-level pass reported that store, because only it knows
  the bound directory a login would have to happen in; where nothing reads the store there
  is no such directory and the message is the fact alone. A copy that **every** reader says
  is another account's is still replaced, since this account's credential is elsewhere and
  the bind has to take effect.

  It covers **every store the bound directory has, not only the one being written** —
  which is what a re-bind to another account needs, since that binds the directory to a
  *different* credential store, and what reaches the credential a pre-split binding left
  in a config store a mode toggle moves off — and it **refuses rather than guesses**: an
  unusable copy is never harvested, and neither is one kae cannot attribute to the
  account it would be filed under. [ADAPTERS.md](ADAPTERS.md) § Per-directory
  credential store is normative for the mechanism and the full list of refusals; what
  is visible from the command line is that kae reports `kae: harvested …` when it
  moves a copy, says so and names a login remedy when it declines one it may have
  needed, and says only the fact when the copy demonstrably belongs to another account
  (logging that account in again would be the wrong advice). **One store that was not
  harvested produces exactly one message**, whichever of the two harvests reached it
  first — the store a bind overwrites is looked at twice. The bind proceeds either way. claude only, because no other tool's rotation has been measured
  ([ROADMAP.md](ROADMAP.md) § Rotation is measured for claude only).

  The account's **identity cache** is written with it, after it, so the tool names
  the account the directory is authenticated as rather than whichever one first ran
  there. For claude that cache lives in the mixed-state `.claude.json`, which is
  therefore **private** to a bound directory rather than shared — a directory cannot
  both name its own account and live-share the file recording which account it is.
  If you set `CLAUDE_CONFIG_DIR` yourself, that file is not shared into a bound
  directory, so `projects`, `mcpServers` and project trust start from
  claude's defaults there (sessions are unaffected; they live in `projects/` and are
  still shared). A write that would land outside the directory's own store is
  declined with a stderr warning instead, leaving the credential in place. So is one
  that fails for any other reason — an identity is a label the tool can rebuild, and
  a bind must not be abandoned half-done over it.

  Binding a profile whose account has no captured credential warns and binds the
  rest; `kae pin <tool> <account>` on an uncaptured account fails (exit `7`). A
  tool whose credential store kae cannot bind per directory (codex with
  `cli_auth_credentials_store = "keyring"`) warns the same way and binds without a
  credential, with its settings and sessions still isolated — kae writes no
  keychain item unless the adapter declares that the item moves with the isolation
  variable. For codex that means the bound directory may have no login until you
  log in inside it (docs/ADAPTERS.md "Per-directory credential store").
- **`-t` / `--tree`**: the fragment points claude at one store
  (`isolation/<pin-id>/claude/tree/`), whichever account the directory runs, for
  the bound directory and every directory below it except where a nearer binding
  governs claude (the governing binding of § kae ls Semantics). As with `-i`,
  nothing is shared with the real home except the items in
  `tools.claude.isolated_shared_items`, and the credential and identity follow the
  rules under `-i` above. Switching account is `kae pin claude <account>`, which
  keeps the tree store. [ADAPTERS.md](ADAPTERS.md) § Per-directory tree bind
  (`kae pin -t`) owns what the store keeps across a switch, what the switch writes,
  and what is and is not claimed about when it takes effect.

  **claude only.** A profile that maps codex binds claude and leaves codex on the
  real home with a warning, as it does a tool with no isolation variable, and
  `kae pin codex <account>` in a tree-bound directory exits `5` (`unsupported`)
  with a message naming that reason (tree mode binds claude only), rather than the
  `7` an unbound tool otherwise gets, because re-pinning the profile would not bind
  it either.

**Changing an existing binding's mode moves no sessions.** `kae pin -s`, `-i` or `-t`
over a directory bound in another mode points each tool at the new mode's store and
leaves the old store in place; a later pin in that mode finds it again, and a new
tree store starts empty. Every mode change, `-s` ↔ `-i` included, prints a note on
stderr naming the store it left and, for `-t` when the tree store is new, that it starts empty (redacted like other output, § Output Rules; the
exit code is unaffected). The old store's credential is handled by the
superseded-credential sweep above.

`kae mise init [-P <profile>] [--auto] [--write]` renders auth-mode tasks and
the opt-in enter hook into a marker-delimited block in `.mise.toml`. Default
prints the snippet to stdout; `--write` creates `.mise.toml` or replaces an
existing kagikae block. `--auto` adds a `[hooks.enter]` entry running
`kae use --auto --quiet`. Re-run `kae mise init --auto --write` (with `-P`
when needed) to migrate a kae-owned marker block. Update handwritten hook lines
explicitly; initialization does not search other files. `-P` selects the profile
(falls back to `default_profile`).

The block carries the fixed-profile tasks (`ai-use`, `ai-current`, and a per-
enabled-tool `run` task) plus two argument-taking tasks with dynamic
completion: `ai-switch <profile>` (switch all tools to a profile) and
`ai-switch-tool <tool> <account>` (switch one tool). Their `usage`
`complete "<arg>" run="kae __complete …"` directives resolve candidates from
the same backend as kae's own shell completion, so `mise run ai-switch <TAB>`
offers live profiles and `mise run ai-switch-tool <TAB>` offers live tools and
accounts. Account completion in the task is **not** tool-scoped — mise's
`complete run` does not expose the prior `tool` argument, so it lists every
account; kae's own shell completion keeps the tool-scoped behavior. Task-
argument completion is project-scoped (it lives in the project's `.mise.toml`),
the opposite of kae's own completion, which is global (see "Shell completion").

The former isolation modes (`--mode bond|pin|home|overlay`) are **removed** in
v0.8.0 — passing any of them exits `64`. Bind a directory with `kae pin -s|-i|-t`
instead (which writes a kae-owned fragment, not via `mise init`).

Isolation requires the profile to be defined (its accounts pick the per-account
paths). Tools without a stable home env var (agy, opencode, cursor, copilot)
keep their real home and are noted with an inline warning comment, as are tools
with the per-tool mechanism disabled in config. The environment is
per-invocation (per directory), deliberately not a profile property: the same
profile stays usable for global switching and isolated project homes.

Directories pinned before v0.7.2 carry a kagikae marker block inside their
`mise.toml`; run `kae unpin && kae pin` once to move it to the fragment. § Commands
lists the removed `bond`, `as` and `apply` commands.

## kae relogin Semantics

`kae relogin [<tool>]` first checks for a
[Codex shared-config launch](#codex-shared-config-relogin) when the tool is
omitted or is `codex`. In other contexts, it runs the tool's own login flow **into the store the current
directory is bound to**, then captures the result back into that account's
snapshot. It is the bound-directory counterpart of `kae add`, and it is the remedy
every bound-credential finding names. Outside a bound directory it logs the tool's
**active global account** in again (§ Outside a bound directory below), so
`kae relogin <tool>` is the one re-login command in both places.

It exists because the string it replaced asked the user to remember two things a
message cannot enforce.

- **The login has to land in the bound store.** `cd <dir> && claude /login` does
  that only while the pin is active in that shell; with mise activation absent or
  the config untrusted the isolation variable is unset and the same command
  refreshes the **real home** — the wrong account moves and the bound one is still
  stale. kae exports the variables itself (`CLAUDE_CONFIG_DIR=<the bound store>`
  **and the binding's credential variable**, appended to the child's environment so
  they win over whatever the shell has), so this hazard cannot happen rather than
  needing a caveat. Both, because the login writes the credential where the
  credential variable points: exporting one half sends the new token somewhere kae
  does not read it back from, and the command then reports a login that changed
  nothing while the directory is still stale. A directory bound before v0.17.0 has
  no credential entry, and kae exports what that binding actually says rather than
  what a current bind would say. mise activation is therefore **not** required, and
  not checked.
- **Something has to capture it back.** A login made inside a bound directory only
  reaches the account snapshot when a bind or a sweep next runs, so until then
  `kae use <tool> <account>` applies the older copy globally. This captures it at
  the moment it is the newest copy.

Contract:

- In the tool-only login form, a verified Codex shared-config launch takes
  precedence over the current binding and the active global selection.
  To require an exact account, use [named Claude
  relogin](#named-claude-relogin) or [Codex shared-config relogin](#codex-shared-config-relogin).
- Without `<tool>`, kae uses the single bound candidate with a login command.
  If several qualify, an interactive terminal shows the tool and account for
  each choice. Without a terminal, or with `--json` or `--yes`, specify the
  tool when several qualify (exit `64`). Esc cancels before login (exit `130`)
  when the filter is empty.
- Not pinned → the global form below. A tool this directory does not bind → exit
  `7`, naming `kae relogin <tool>` outside a bound directory for the tool's active
  global account. An unpinned directory whose store tree survives (`kae unpin` keeps
  it on purpose) is **not** pinned for this purpose: what is bound comes from the mise
  fragment, so it gets the global form, which writes nothing into that store.
- The bound store not being there → exit `7`, naming `kae pin <tool> <account>`.
  kae recomputes the store path from a hash of the directory's *current* path, while
  what the tool reads there is the literal value the fragment exports; a directory
  that moved keeps its fragment and gets a different hash, so logging in would create
  a store nothing reads. `kae pin` always materializes the store, so its absence is
  the signal the two have diverged. This refusal comes before the secret backend is
  opened and before the pin lock is taken.
- A bound directory whose Claude credential line names a generation of its
  account's [managed login](ADAPTERS.md#managed-login-source) has no store of
  its own. `kae relogin` there renews that login as
  `kae relogin claude <account> --scope shared-config` does, beside open
  conversations too, and `--dry-run` there previews that login. The named form counts
  the directory as that shared-config target; `--scope directory` there finds
  no store (exit `7`). A line naming another account's generation is refused
  (exit `10`) before any login starts. The global isolated home on a managed
  login keeps the global form.
- When the binding uses Claude's account-keyed credential store, an active
  kae launch holding that account's lease stops relogin before preservation
  or login (`lock_busy`, exit `4`). Close other sessions using the same
  credential before retrying.
- The flow leaving the store's credential byte-identical → exit `11`
  (`auth_unchanged`), the same code `kae add` uses. An aborted or failed login must
  not be reported as a login, because the reason to run this is that the directory
  was already stale.
- Kae reports `Captured the changed <tool> credential for <tool>/<account> from
  this directory's store` when it reads different credentials before and after
  the flow, finds a usable login, and saves those post-login bytes to the
  selected account's snapshot. A sibling can refresh the shared store while
  relogin runs, including when the login process exits non-zero.
- For other unconfirmed outcomes after login, named Claude relogin exits `10`.
  Unnamed relogin reports `Ran the <tool> login flow in this directory` and exits `0`.
  Warnings are conditional. Kae can warn about an unreadable store, a missing or
  unusable credential, or an account it could not confirm. Kae can keep a newer snapshot
  without a warning. Missing token fields can also reflect a change
  in the provider's credential format (§ `kae rollback --json`).
- **A harvest runs before the flow as well, and that is the one with something to
  lose.** The login is a write kae does not perform, so whatever the store held is
  gone the moment the tool finishes; the capture back can only ever see what the login
  wrote. Since the credential split that copy belongs to the **account**, read by every
  directory bound to it, so it can be a login this directory's binding says nothing
  about — the ordinary way there is the tool's own `/login` run inside a bound
  directory as another account, which is also the state `kae pin` declines to overwrite
  in order to preserve while naming *this* command as the remedy. Same guards as the
  capture back, so it is silent whenever the snapshot already holds something at least
  as new. When it cannot keep the copy it says so on stderr **before the flow is
  launched**, carrying the harvest's own reason and that completing the login replaces
  it; it may not say whose the copy is, which on the arm that matters is exactly what
  kae could not establish. Before this harvest, an independent preservation record
  keeps the existing credential without assigning ownership (§ kae preservation
  Semantics). Failure to resolve, read or preserve that copy stops the login; the
  harvest's own refusal after successful preservation remains a warning.
- The capture back is `harvestDirCredential` with every guard it already has: it
  declines a copy that does not supersede the snapshot, and one it cannot attribute
  to this account. It runs whatever the comparison said — a flow kae could not
  compare may still have left a copy worth harvesting.
  **The refusal a user is most likely to meet here names where it comes from.** Where
  another directory reading the same account's store disagrees about whose login it
  holds, the harvest declines — running the login itself buys this command no exception,
  and `docs/ADAPTERS.md` § Per-directory credential store carries what was measured when
  one was built. What it costs is real: the account snapshot keeps a copy this
  login has invalidated, so `kae use <tool> <account>` would apply a dead one.
  While the real user settings name a managed login, `kae use` applies no snapshot
  copy, so neither this warning nor the other refusals name it. Instead the warning
  names the **directory** that disagrees and what has to become true — that it name this
  account too — rather than a command: that directory may be a bound one, where
  `kae relogin` inside it is the fix, or a globally isolated home, where it is not, and
  only the user knows which account they meant it to run. It names no remedy command for
  the same reason `kae doctor` is not cited here: doctor's identity checks reach bound
  directories and the *active* account's real home, so a drifted isolated home — enough
  on its own to produce this refusal — is reported by neither. A login as **another** account
  is left in the store (it is that account's, and it is where it belongs) and
  reported, with `kae pin <tool> <account>` as the remedy — never another login,
  which would mint a fresh chain and invalidate the copy just left in place.
- The capture back is claude-only, like every other harvest
  (docs/ROADMAP.md § Rotation is measured for claude only). For any other bound tool
  the login still runs into the right store; nothing is harvested because nothing
  older is invalidated by it.
- Holds the **pin** lock across the flow, so a re-bind of this directory cannot
  overwrite the store mid-login.

### Outside a bound directory

Outside a Codex shared-config launch, where the current directory has no mise fragment, `kae relogin [<tool>]` is
`kae add <tool> <active account>` without `--restore`: the account is the tool's
active one in the state, and the rest is § kae add Semantics — the
tool lock held across the flow, the `login` backup, `auth_unchanged` (exit `11`) for a
flow that changed nothing, the refusal of another account's login (exit `10`, the live
state restored from the backup), the capture, and the codex resident-process
reconcile. The new login stays live and the active account does not change.

- For Claude this form is refused while the real user settings name a managed
  login ([Recovery guidance](#recovery-guidance)).
- Claude can continue a verified ordinary sign-in reminder using the
  [named global login flow](#automatic-login-maintenance). If kae cannot
  verify that a pending reminder still applies, the command exits `10` with
  `scope_unavailable` before opening Chrome. The
  [maintenance section](#automatic-login-maintenance) describes the
  recovery it names.
- `<tool>` named with no active account → exit `7`, naming `kae add <tool> <account>`.
  An active account with no snapshot → exit `7`, naming `kae add <tool> <account>`
  for that account. A tool with no login command → exit `5`.
- `<tool>` omitted: kae uses the single tool with an active account and a
  login command. No candidate exits `7`. Several candidates use the same
  terminal selection and non-interactive rules as a bound directory. If a binding
  appears during selection, kae refuses before starting global login.
- Refused where the shell carries kae's isolation (exit `64`, before the backup and the
  flow), as § kae add Semantics states for the global login. Here that is typically a
  directory below a bound one with mise active: it is not bound itself, its parent's
  fragment exports the variables.
- The active account is read again under the tool lock; if it changed in between,
  exit `10` before the flow.

### Due-account preview

`kae relogin --due --dry-run` lists registered Claude and Codex accounts
whose saved snapshot is stale, is within the existing seven-day relogin
window, or has unknown freshness. Fresh snapshots are omitted. Rows are
ordered by stale, expiring, then unknown, with tool and account order
within each group.

This report reads saved credentials from the configured local secret store
to classify snapshot freshness. It opens no browser, launches no provider,
changes no login, and makes no provider request. The saved expiry estimate
comes from snapshot metadata. Unknown freshness needs review. Review the current
directory's binding from that directory.

Add `--json` for `schema_version` and an `accounts` array. Rows include
`tool`, `account`, `snapshot_credential` (`stale`, `expiring`, `unknown`),
and `snapshot_relogin_by` when the deadline is known. `scope_state` is
`resolved`, `ambiguous`, `absent`, or `unverified`. Only a resolved target
includes `scope` and `occupancy`, with the [targeted preview](#targeted-preview)
meanings. A configured `chrome_profile` carries the same fields as that
preview. Account emails, absolute paths, and credential contents are not in
the report. An empty review exits 0 with an empty array.

`--due` requires `--dry-run` and accepts no tool or account, `--scope`,
or `--verify-browser` (exit 64). Use an existing single-account command
to perform a relogin.

### Automatic login maintenance

On macOS, the interactive bare `kae` command offers automatic login
maintenance for registered Codex and Claude accounts when the environment
supports it and the tool has no saved choice. The menu-bar app uses the same
setting for each tool. Accepting the prompt registers a background job that
can run while signed into macOS, including when the menu-bar app is closed.
Choosing No records the opt-out. A first-use prompt only applies while the
choice is unset. To change the choice, use
`kae relogin --automatic enable` or `kae relogin --automatic disable`
for Codex. Add `claude` after the action for Claude.
`kae relogin --automatic status` reads the setting and job status.
The Claude variant can also read the ordinary login deadline.

What the job does fits in one sentence per tool, which the text status prints.
For Claude: kae signs each Claude account in again with its own Chrome profile
from 7 days before its login ends. When approval is needed, it waits for you.
For Codex: kae renews a Codex login up to 30 minutes before its access token
expires, using the account's own Chrome profile when the browser is needed.
When approval is needed, it waits for you. The Claude half needs an initialized
dedicated Chrome profile, as described below.

The job uses the same Codex eligibility checks as [Login maintenance watch](#login-maintenance-watch).
Claude login deadlines remain available in the menu-bar app and foreground
watch. Provider browser approval takes place in the official sign-in flow.
The background job requires the default macOS login home, kagikae roots,
and global Codex home, plus installed kae and Codex executables. On disable,
an in-progress renewal can finish. Run disable again once it finishes to
remove a remaining job, including before `kae uninstall`.

The job does not stay on the versioned Codex or Claude path it was enabled
with. The Codex worker looks for Codex again each time it needs it, and each
one-minute Claude pass looks for Claude again once. The search is the one
enable uses: the executable on `PATH` (the worker's `PATH` is the system
path), `~/.local/bin`, `/opt/homebrew/bin` and `/usr/local/bin`. It
then tries mise: the tool's shim on `PATH`, else the one in mise's
default shim directory `~/.local/share/mise/shims`, resolved with
`mise which <tool>` by a trusted `mise` from the same directories. The Codex worker
keeps what it found for half a minute while that still passes. Every
candidate passes the same trust check as enable
([SECURITY.md](SECURITY.md) § Concurrency). When the search finds nothing
that passes, the job keeps the enabled path while that path still passes.
The registration, the job plist's arguments, stays while the job finds its
tool, so a job registered by an earlier version keeps working after an update
without enable.

While the choice is on, the job goes on without a command:

- When Codex is missing or no longer passes the check, as during its update, the
  worker records `job_binding_stale` in its check record, writes one line to
  standard error and keeps its process. It looks again every minute, runs no
  pass until then, and goes on once Codex is back. It waits in the same way
  while it cannot read the config, while another watcher runs, and after a pass
  that failed. A Claude pass that finds no Claude records the same reason and
  exits 5 (`unsupported`); the pass of the next minute looks again.
- When only the `PATH` of a terminal leads to the tool, as with a versioned
  directory that a shell adds, the job cannot find an updated one. A bare `kae` in a terminal then
  registers the tool that enable would find there, for the same kae and after the same trust
  checks, and starts the job again. It does so only for a job that finds none, or whose last look
  found none, and never during a pass.
- launchd restarts the Codex worker only after a failed exit, at most once a minute.
  The worker exits 0 when the choice is off. A replaced kae image and a signal
  are failed exits. An in-place kae update restarts the worker after its current
  renewal settles.
- When launchd runs no job although the choice is on, as after a worker of an earlier
  version exited 0 or a registration was lost, kae starts it again: each
  completed pass of the Codex worker, and each look while it waits, checks the Claude job,
  each Claude pass the Codex job, and a bare `kae` in a terminal both. It starts the registered
  executables, or registers the running kae when the job's plist is missing, after
  the same trust checks as enable. It takes enable's locks, reads the choice again
  under them, and changes no choice: it turns on neither a job that is off or
  unset nor the ordinary-login reminders. It leaves a running job, except one that waits for
  a tool only a terminal finds (above), one that
  launchd is about to start, and one it cannot verify as they are. A Claude job whose
  registration broke off before kae confirmed it does nothing; the same callers confirm it when
  launchd shows the registered job.
  When no completed pass follows a start, the next start waits 2 minutes, then 4, 8
  and so on up to an hour, and kae asks launchd nothing before that.
  No other command starts a job: `status`, `kae doctor` and the listings only read.

A command is needed only in two cases. When the kae the job was registered with is
missing or no longer trusted, for example because kae moved, enable Codex again to bind the
current installed paths; for Claude, disable, then enable. When kae cannot verify the
job, enable checks it and starts it if it is stopped, for either tool. When a previous version is still running, disable it before enabling the
new version.
The command does not offer the choice in non-interactive
output or other status and automation invocations. On Linux,
`kae relogin --watch` remains available as a foreground command.

With `--json`, the Codex report has `schema_version`, `status`, and `running`.
`status` is `pending`, `enabled`, `disabled`, or `unsupported`.
`running` reports the observed user job. An `enabled` report whose job is
bound to a kae or Codex executable that is now missing or untrusted adds
`reason` `job_binding_stale`, with `running` false also while its worker waits for the
executable. Status looks where the job looks, not on the caller's `PATH`. While the check record
holds a stop, the report keeps that reason, for Claude too while its job is loaded. The job clears
the stop when it finds its tool, and enable clears it. For both tools the text status says that
kae goes on by itself when the tool is missing or the job is not running, that kae registers the
tool of this terminal when only the terminal finds one, with the enable command, and that it tried and
will try again, with the enable command, once a start failed. It names the commands of the
previous paragraph for a missing kae, and enable for a job it could not verify. After kae
started a stopped job again, the text status says when; the JSON does not carry it.
`kae doctor` warns about the same states in the same way (`login_maintenance_stopped`,
§ kae doctor --json).

Both reports carry the job's check record when one exists. Each pass
overwrites the row of every account it checked. `last_checks` lists one row
per registered account with `account`, `checked_at`, `result` and the
optional `reason`, `login_expires_at` and `failing_since`. `result` is the watch status that
account's last pass reached, in the vocabulary of
[Login maintenance watch](#login-maintenance-watch): `not_due`, `refreshed`,
`refresh_unconfirmed`, `retry_later`, `relogin_needed` or `unavailable`, plus
`not_covered` for a Claude account that has no managed login. The job renews only managed
logins, so that row has the reason `managed_login_missing`, and the text status names the
command that makes one, `kae relogin claude <account>`, after a capture when the saved account
lacks its identity.
`reason` is `browser_profile_not_ready` when a Claude login ends within seven
days and the account has no initialized dedicated Chrome profile (not when
the profile is ready but background browser login is off), and
`login_rejected` when the pass found a recorded provider rejection of the
selected login and did not renew it (a `refreshed` or
`refresh_unconfirmed` row carries no rejection); the text status then says the login is no longer valid and
names `kae relogin claude <account>`.
`signed_out_unverified` marks an `unavailable`, `retry_later` or `relogin_needed` row whose official status
reported the selected login signed out without the evidence that records a
rejection (below); the text status says the login may be signed out and names
the same re-login. `reference_stale` marks a row whose account the real user
settings reference names, or the real-home binding record names, at a
generation other than the selected one: the re-render after a re-login could
not update it, so ordinary terminals still read the earlier login. The pass
only reports it and changes no settings; the text status names
`kae use claude <account>`, which points the settings at the selected login.
A row carries one reason, in this order: `login_rejected`,
`signed_out_unverified`, `reference_stale`, `browser_profile_not_ready`.
An `unavailable` Claude row is the exception: it carries
`signed_out_unverified`, `reference_stale` or, without those, why the check failed, even while a
rejection is recorded. A `retry_later` row carries that cause too, after the reasons above:

| `reason` | What failed in the Claude check |
|---|---|
| `identity_missing` | the saved account lacks the email address or the identity to compare the login with |
| `client_missing` | kae found no Claude Code |
| `store_unverified` | the login's store or its selection could not be verified, or another setting overrides it |
| `keychain_item_unverified` | the version of the login's Keychain item could not be read, or it changed during the check |
| `check_timed_out` | `claude auth status` or the whole check took too long |
| `status_failed` | `claude auth status` gave no usable answer |
| `renewal_failed` | the login was read, and renewing it failed or ran out of time, before the browser opened or in it. An attempt that found no network or could not start Chrome gives this with `retry_later` |

For a row with one of these reasons, the text status says in one sentence what failed and what to
do, while `status` is `active`. A pass reads an unread Keychain item version once more before it
fails. It does not repeat `claude auth status`, because the first client can still be renewing the
login.
A loaded Mac can fail a few checks and recover. So `kae doctor` (`login_not_renewed`), the
statusline and the Desktop menu bar report only a lasting failure: at least three failures, with 30
minutes or more between the first and the last. The row then has `failing_since`, the time of the
first one. If its own `reason` is absent or in the table above, `reason` names the lasting failure.

- Only a failure counts. A `retry_later` whose check did not fail and that did not try to renew, as
  between two attempts, is a wait: it neither counts nor makes the time longer.
- A failure also counts when the row shows `reference_stale` or `login_rejected` as its `reason`:
  the first one's next step does not end the failure, and the second does not say that the job
  tried and failed. `signed_out_unverified` alone is no failure: its next step is the re-login.
- Failed checks and failed renewals (`renewal_failed`) count apart. A failed renewal ends the count
  of failed checks. So does a check that read the login, or found it signed out, and did not fail
  after that. A failed check between two renewals does not end the count of failed renewals.
- Any result but `retry_later` and `unavailable` ends both counts: the login was renewed
  (`refreshed`, `refresh_unconfirmed`) or is not due, the account has no managed login
  (`not_covered`), or a person has to act (`relogin_needed`).
- A Mac without a network for that long is reported too when a login is due: the job cannot renew it
  until the network is back, and the message says to check the connection first. The next attempt
  that succeeds, or that needs a person, ends it.
- A failure is current for ten minutes plus two per account, because the job checks one account per
  pass, and a failed renewal for 15 minutes more, because the job waits that long before it tries
  again. When the last failure is older, as after conversations that keep the job from trying, it is
  no longer reported. A failure that comes later than that, as after a sleep, starts the count again,
  and so does a clock set back.

While conversations of the account are open, a login that works gives `not_due`, or
`retry_later` once it is due. One that the pass could not verify gives `retry_later`, with
`signed_out_unverified` when that applies; while a browser login waits for a person
it gives `relogin_needed`, also with that reason.
For Codex, `reason` says why an `unavailable` row's login was not renewed. The text
status and `kae doctor` (`login_not_renewed`) then say, while the job runs, in one
sentence what prevents it and what to do:

| `reason` | What prevents the renewal |
|---|---|
| `ownership_unverified` | kae cannot tell the login apart from the saved login or the ordinary one, or cannot confirm whose it is |
| `store_in_use` | a direct client or a daemon uses the store, an earlier App Server is not confirmed stopped, or another kae command holds it |
| `store_unverified` | the store, its login or the Codex executable could not be verified |
| `retry_record_unusable` | the record that spaces the attempts cannot be read or written |

A readable Codex login that is not due yet reads `not_due` whatever would prevent its renewal, and a
check that ran out of time reads `retry_later`; neither has a `reason`.

`login_expires_at` is the Claude shared-config login deadline the pass read
through official Claude Code. A `reference_stale` row omits it: the selected
generation's deadline is not the deadline of the login ordinary terminals
read, and kae reads no other generation's item to learn that one. Codex rows have none: the Codex check reads the
access token deadline, not the end of the sign-in. `job_stopped_reason`
(`job_binding_stale`) and `job_stopped_at` say that the job waits for its tool, and
since when, until it finds one. Rows of accounts no longer registered are left out. The
text status prints one line per row. The record's file is listed in
[DATA-MODEL.md](DATA-MODEL.md) § Directory Layout (XDG). Set `KAE_RELOGIN_PENDING_BROWSER_ACCOUNTS=1`
on a JSON status read for the optional `pending_browser_accounts` array.
It lists accounts whose recorded browser handoff still matches the selected
login and Chrome profile. The Claude
report uses the same field. The two first-use actions are
`accept` and `decline`. They apply the choice only while it is pending.

Add `claude` after the action to select Claude's independent choice. The
Claude job requires the default macOS login home, kagikae roots and Claude
home, plus trusted installed kae and Claude executables. When available,
`enable claude` registers a per-user job for one bounded pass every minute.
The job records a trusted Claude executable at registration. For a
recognized mise shim, kae resolves the installed executable with
`mise which claude` before registering the job. Passes look for Claude
again as described above. Enable keeps an existing registration of the same
kae when only the Claude path differs, unless the job misses the Claude that enable finds. If the job is bound to another kae
installation, disable it before enabling the new paths.
Enable requires access to the installation lock beside the resolved kae
executable. Pending and confirmed job plists must each fit in 4,096 bytes
after XML escaping.
If registration fails, enable restores a previously unset or disabled choice.
The unverified binding stays inactive and available for a retry or disable.
`disable claude` saves revocation before retiring the job. Retry disable
after an in-progress pass settles if cleanup reports a failure. If the
plist is missing and launchd reports the label loaded, disable returns
exit 10 with `job_binding_missing` and leaves the job loaded. Cleanup
requires verifying the job's ownership. The
first-use actions `accept claude` and `decline claude` only record a
previously unset choice. Use `enable claude` to register the job.

Claude reports add an optional `reason` token. `unconfigured` means there
is no saved choice in a supported setup. `disabled` means the saved choice
is off. A disabled report can carry `job_cleanup_failed` for a remaining
job file, `job_binding_missing` for a loaded label without its file, or
`job_unverified` if registration could not be checked.
`active` means the job and its interval are verified in the user session.
`running` is true only during an observed pass. `unsupported` gives a
reason such as `unsupported_environment`, `executable_untrusted`,
`job_not_registered` or `job_binding_stale`. `job_binding_stale` means
the choice is on but the job is bound to a kae or Claude executable that is
now missing or untrusted and the job finds no other trusted Claude, for example
after Claude was uninstalled. A job that misses only Claude goes on once it is back.
Enable refuses a job bound to another kae installation, so when kae is the missing
one, resume with `kae relogin --automatic disable claude`, then
`kae relogin --automatic enable claude`. Status is read-only and exits 0. Each pass selects
one registered Claude account in rotation. For a previously enrolled
shared-config store whose owner and path match, the job checks the sign-in
deadline through official Claude Code. The check can run while a managed
session holds shared leases, before a dedicated Chrome profile is set up
or while a browser attempt is on hold. Browser
renewal requires an initialized dedicated Chrome profile and a verified
deadline within seven days, or a recorded provider rejection of the
selected login (the `rejected` state of the
managed login estimate in
[Claude shared-config relogin](#claude-shared-config-relogin)), which counts
as due before its deadline. A rejected login skips the official status
read, except a rejection the pass itself recorded from a signed-out status
(below). When the official status of the selected login reports `loggedIn`
false, the pass records a provider rejection, as a managed renewal does, and
continues as for any rejected login. It does so on either of two proofs. The first
is that all of these hold: the status
names the selected generation as its `configDirectory`; the Keychain item
revision the pass read before the status is the same after it, which also
shows that the login Keychain was usable and the item exists; and that
revision is newer than the latest revision kae recorded for the generation
when it read a signed-in deadline
([DATA-MODEL.md](DATA-MODEL.md#claude-login-revisions)). Claude Code
rewrites the item when it signs a login out, while a status that merely could
not read the item leaves it unchanged. A newer revision is not proof on its
own, because Claude Code also rewrites the item at each ordinary token
renewal; so a rejection recorded this way is not final. Each later pass of
the account reads the official status again, and a signed-in status for the
same item revision withdraws the rejection, with the browser handoff it asked
for unless the deadline it reads is within seven days. A client that prints the status and
then exits non-zero counts the same. The second proof is the item itself: when the
first is missing, for example because kae never read a signed-in deadline of this
store, the account was renamed, or the status names no directory, the pass reads the
item once and records the rejection when Claude Code emptied its tokens. Such a
rejection needs no later status; another revision of the item ends it. The pass reads
one revision of the item once
([SECURITY.md](SECURITY.md#unattended-keychain-reads)), and not while the next browser attempt
waits. Without either proof the row has `signed_out_unverified`. The job uses the official browser login, checks
the staged credential and account, and selects the new store only while
the same account is idle and maintenance remains enabled. The exception is a selected
login that is signed out: an item whose tokens Claude Code
emptied, which the pass reads itself. No conversation can use such a login, so the
job renews it while conversations of the account are open, and moves the new login into the
same item as [the named relogin](#claude-shared-config-relogin) does. It checks that the
item is still signed out up to the write. When a `/login` in a conversation
repaired it meanwhile, the job discards its approval, writes and selects nothing, and
reports `not_due`. The retry wait and the browser handoff are those of any other
attempt. When the browser
requires user action, the job waits for named relogin and skips repeat
browser attempts for the same selected store and profile. A Mac that cannot connect to the
approval page is not such a case ([Login maintenance watch](#login-maintenance-watch)).

Claude enablement also authorizes reminders for the ordinary global login.
If you enabled the preceding managed-only feature, run
`kae relogin --automatic enable claude` again to opt in to the additional
check. The job verifies that the default Keychain item can be read silently
and the current refresh grant matches the active registration's saved
grant. Without that match, the ordinary reminder is unavailable. An
elapsed deadline or one within seven days prompts manual re-login.
Outside a directory binding, `kae relogin claude` continues the verified
ordinary sign-in using the registered account and its Chrome profile.
The command checks the registration and reminder again before opening the
official login. When it cannot verify that a pending reminder still
applies, such as after Claude replaced the saved grant, it stops before
opening Chrome. When the refusal names a global re-login, run the command it
prints (with the same `--config` when you passed one); the named form runs
its usual checks without the reminder. For a status-only hint, inspect
`kae relogin --automatic status claude` before choosing an account.
Status validates that the default item is
still the observed revision. Set `KAE_CLAUDE_ORDINARY_RELOGIN_STATUS=1` on
a Claude JSON status read for the optional `ordinary_relogin_account` field.
It names the current ordinary registration only while the reminder applies.
Set `KAE_CLAUDE_ORDINARY_RELOGIN_STATUS=3` to also receive the optional
`ordinary_relogin_generation` registration timestamp with the account. The
menu-bar app checks both fields against its current inventory before offering
the command for that registration. With the account, the report carries
`ordinary_relogin_command`, the argument vector of the re-login that renews the
login ordinary terminals read: `kae relogin claude <account>` while the real
user settings name a managed login, otherwise `kae relogin claude` outside a
bound directory. The text status names the same command. The menu-bar app's
re-login panel copies it while the reminder is due, and the account's
`relogin_command` otherwise.
The managed-store browser handoff remains in `pending_browser_accounts`.

The text status, account listings and the menu-bar status read can also show
the official estimate for the ordinary default login. JSON readers opt in with
`KAE_CLAUDE_ORDINARY_STORE_DEADLINE=1` to receive the optional
`ordinary_store_deadline` timestamp. Set `KAE_CLAUDE_ORDINARY_STORE_DEADLINE=2`
to also receive `ordinary_store_account` and `ordinary_store_generation` when
a complete account and organization record matches the ordinary configuration.
The generation is the registration timestamp in RFC 3339 with fractional
seconds when available. Consumers match both fields against the account name
and `quota_generation` in their current
[account inventory](#conditional-forecasts) before labelling the estimate. The named re-login reminder
still requires a verified grant match. The estimate is checked on a status
read after ordinary observation consent.
For a cached display, `KAE_CLAUDE_ORDINARY_STORE_DEADLINE=eligibility` on a JSON
status read returns `ordinary_store_observation_allowed: true` only while
ordinary observation is enabled and the maintenance job is active. It skips
the official deadline query. Clear the cached display if the field is absent
on a successful read.

For troubleshooting, set `KAE_CLAUDE_ORDINARY_RELOGIN_STATUS=2` on a JSON
status read to get `ordinary_observation`. It reports `consent_required`,
`ordinary_route_unverified`, `keychain_item_unverified`,
`registered_credential_unavailable`, `keychain_read_unavailable`,
`credential_unmatched`, `observation_changed`, `observation_unavailable`,
`deadline_not_reported`, `deadline_not_published`, or `verified`.
This diagnostic checks the consented ordinary route without publishing a
deadline observation.

### Login maintenance watch

`kae relogin --watch` checks registered Claude and Codex accounts immediately
and once per minute while the command runs. Only one watch runs per kae runtime lock
directory. Use Ctrl-C to stop it.

While the automatic worker holds the renewal lease, the foreground watch
still reports Claude deadlines. Its Codex rows show `relogin_needed` when a
browser attempt still matches the current managed credential and profile,
`retry_later` for a recorded retry window, `unavailable` if the retry record
cannot be read, or `automatic` otherwise. These rows describe local evidence while the worker
owns the lease. Use `kae relogin --automatic status` to observe the background
job. The foreground watch runs its own Codex checks when it acquires the lease.

For Codex the watch can renew a verified independent shared-config login from
30 minutes before its current access token expires, or from the last quarter of
the token's lifetime when that is shorter, and after it has expired. The
lifetime runs from the token's issue time to its expiry. When the issue time is
unreadable, or a quarter of the lifetime is under five minutes, the renewal is
due five minutes before expiry, when Codex itself renews.
It uses the running terminal-local App Server if available. If the managed
store is idle, kae holds its exclusive credential lease and runs a short-lived
official App Server on standard input and output. A normal managed App Server
shutdown clears its reference so the idle route can run after the clients
close. A reference from an earlier launch that ended without that, as when the
Mac restarted, is removed by the watch under the same lease when a renewal is due and
the local process check confirms that its server is gone, and the idle route goes on. Its
runtime directory counts as left behind when no process has the recorded process ID and none
listens on the server's socket or, on macOS, when a process that started later has that ID and
none uses the socket or the account's home. Until a renewal is due, a leftover reference does not affect scheduled renewal: the watch leaves it, and
what `kae app open` and a login copy of `kae run codex` say about the login does not count
it. Without
that confirmation the reference stays and the row is `unavailable`. Both renewal
routes verify persistence in the managed store. The watcher checks independence
from the saved capture and the default live file. A direct shared-config
launch holds its credential lease, so the watch defers renewal for that
store while the direct client runs. The watch can renew an eligible managed
store after the client exits. Codex may renew its own login from a direct
client, as observed with Codex 0.173.0 and a loopback provider (2026-12-02). An unexpired browser
approval that still matches the store defers renewal until it is applied,
discarded, or expires. Before attempting a scheduled renewal, the watch
records the registered account label and the attempt time. An eligible
account reports `retry_later` until fifteen minutes after that time, even if
the watch restarts or the login changes under the same label. If the record
cannot be safely read or written, the watch skips the renewal and reports
`unavailable`. Use [named relogin](#codex-shared-config-relogin) when the
login needs attention before the watch can retry. Manual relogin and
browser approval use their own checks and leases. One pass spends up to 90
seconds on Codex. It starts an account only while 75 seconds remain, the time
it waits for one idle renewal, and reports the others as `retry_later`; the
next pass starts with them. A renewal that outlasts that wait is not stopped:
the row is `refresh_unconfirmed` and the App Server finishes on its own. Ctrl-C
does not stop one either. The interrupted pass prints no rows, and one line on
stderr says that Codex was left running. Until it exits, it holds the Codex lock,
so other kae commands for Codex exit `4`.
An account being recaptured can be absent until the next pass.

After its Codex checks, the pass that holds the renewal lease also looks at each
ChatGPT app that `kae app open` started and that is open now. When the account's
login lasts longer than the app's copy, it replaces the copy, so the app does not reach the
last five minutes of a login it cannot renew. It creates no copy in an app that was
signed out, leaves a login made inside the app unchanged, and skips an app
another kae command is using until the next pass. What it could not replace is one
warning per account and process; the rows do not change. The automatic job does
the same under its consent. It treats the
[login copies](#a-second-codex-on-one-account) that a running `kae run codex` uses the same way.

For Claude the watch checks the saved expiry estimate and reports when a
re-login is approaching or needed. For the effective Claude Code store, run
`claude auth status --text` directly from the intended launch environment.
Claude Code 2.1.318 or later reports a date for a dated Claude subscription
sign-in. Renew before the earlier date when it reports an estimated range.
The JSON field `loginExpiresAt` carries the latest expected end, or `null`
when no date is known for the credential. That
observation applies to the store Claude Code actually reads. Its cached account
label does not prove who owns the credential.
[Claude Code authentication guide](https://code.claude.com/docs/en/authentication#check-when-a-stored-login-ends)
· [CLI reference](https://code.claude.com/docs/en/cli-reference#cli-commands)

The foreground watch opens no browser. With automatic Codex maintenance
enabled, an idle, verified managed login that needs browser authorization can
use the account's initialized dedicated Chrome profile with background tabs
and no startup window. If the flow needs user action, the worker leaves a
pending result for named relogin and does not retry the same profile and
credential after restart. The worker does not activate a browser window.
A failure before navigating to a supported approval
page can be retried after the cooldown. So can a navigation that Chrome ends because it could
not connect: no network, a name that does not resolve, an unreachable address or a refused
connection, for the one request of the page and before any redirect. The provider received
nothing then, so the job removes the handoff it had recorded for this attempt and reports
`retry_later`. Any other unconfirmed result after navigation starts, such as a timeout or a
connection that broke off, keeps the handoff for the same credential and profile, because the
provider may have the request.
Claude applies a fifteen-minute cooldown to due browser login attempts for
the same registered name. The foreground watch starts no Claude process and
runs no model requests. A Claude row can include `managed_renewal_status:
"relogin_needed"` when its selected store has a matching pending browser
attempt, or when a scheduled renewal found the grant rejected. The latter row
also carries `managed_renewal_rejected`, as described under
[Claude shared-config relogin](#claude-shared-config-relogin). Use it separately from `kae quota watch --local-only`, which remains
read-only. In JSON mode, each check emits one line with `schema_version`,
`checked_at`, and an `accounts` array. Each row has `tool`, `account`,
and `status`. Codex rows include `scope: "shared-config"` and report
`refreshed`, `refresh_unconfirmed`, `retry_later`, `relogin_needed`,
`not_due`, `automatic`, or `unavailable`. Claude rows include `snapshot_credential` and optionally
`snapshot_relogin_by` with status `relogin_soon`, `relogin_needed`,
`not_due`, or `unavailable`.

### Targeted preview

`kae relogin [<tool>] --dry-run` previews the verified Codex shared-config
launch when applicable, then checks the current Claude or Codex binding or the
recorded active global account outside a bound directory. Add `--json`
for the target and usage report described below. If multiple tools qualify,
specify the tool. Both preview and non-interactive relogin return exit `64`
with JSON reason `relogin_tool_required` when a tool is needed.

`kae relogin <tool> <account> --dry-run` inspects the recorded store selection
for a registered Claude or Codex account. It reads metadata and observes local
usage evidence without opening the credential backend, reading credential
contents, launching the provider, or creating files.

| `--scope` | Store that qualifies |
|---|---|
| `directory` | The current directory's verified binding names the account and its store exists. Run the preview in that directory. The fragment is read through its regular file and directories without following project symlinks. |
| `global` | The account is the tool's recorded active global account. |
| `isolated` | The account is the tool's recorded globally isolated selection, the mise fragment agrees, and the store exists. A private home created only by `run -i` does not establish this selection. |
| `shared-config` | A verified account store for shared-config launches. Codex requires its seed marker and a file-backed configuration. An explicit Claude preview can also name an eligible first enrollment. |

If more than one distinct store qualifies, specify `--scope` (exit `64`,
reason `ambiguous_scope`). Scopes with the same recorded Claude credential
directory count once when auto-selecting. An unavailable requested scope or
the absence of candidates exits `7`. A mapping that cannot be verified exits
`10`. Both errors carry reason `scope_unavailable`.

Add `--json` for `schema_version`, `tool`, `account`, `scope` and
`occupancy`. A held kae lock for the target or observed Codex connection in
the shared-config scope reports `in_use` with optional `evidence` set to
`kae_lock` or `codex_connection`. Otherwise occupancy is `unknown`. A Codex that runs on a
[login copy](#a-second-codex-on-one-account) does not use the store and does not count.
For `isolated`, `isolation_busy: true` means a process held the tool-wide
isolation lock. That lock can cover other accounts and launch modes, so the
account's occupancy is reported independently. A successful preview exits
`0` for either occupancy. For a Claude shared-config target `in_use` can come with
`apply_supported: true`, because that relogin runs beside open conversations;
`apply_supported` alone tells whether it can start. The observations cover
managed usage at the time of the preview. They cannot establish a store is idle,
verify its credential's owner, or authorize a later login.

With a [Chrome profile configured](DATA-MODEL.md#chrome-profiles-for-account-login)
for the named account, the preview also reports the selected alias and directory.
On macOS it checks directory metadata in
`~/Library/Application Support/Google/Chrome`, refusing symlinks in the Chrome
path under the home directory. JSON includes an optional `chrome_profile`
object with `alias`, `directory` and `directory_status`. The status is
`directory_present` for an observed directory, `directory_missing` for an
absent entry, `unverified` when the path cannot be verified, or `unsupported`
outside macOS. A directory observation leaves Chrome availability and the
browser's signed-in account unverified. The preview checks directory metadata
only. Starting a login is a separate operation. For a dedicated profile,
the preview also sets `dedicated: true` and does not include the data path.
A shared-config preview sets `prepare_on_relogin: true` when the confirmed
relogin can prepare a missing dedicated profile. Shared-config previews also include an
opaque `chrome_review_id` when they report a profile. The native confirmation
passes it to kae as `KAE_RELOGIN_REVIEWED_CHROME_PROFILE`. The identifier
covers the registered snapshot, the shared login store and the selected
Chrome directory. If any of them changes before relogin, kae returns
`browser_profile_changed` and the user can review the new selection. The native
confirmation requires this identifier. A newly prepared Codex browser approval
keeps its binding when applied separately.
An explicit Claude `--scope global` preview returns a Chrome review identifier
for a mapped profile. It covers the registration metadata and the selected
profile. The global relogin rechecks the active selection before it opens
Claude.
An explicit ordinary Codex `--scope global` preview can also return a Chrome
review identifier for a file-backed destination. It covers the store and
registration metadata and the selected profile. `prepare` verifies the current
credential separately before starting the browser exchange.
On macOS, an account with a known identity and no configured mapping or dedicated
profile reports `dedicated: true` with `directory_missing`. A profile that cannot
be verified is not reported as missing.

On macOS, a sign-in started by the user asks Chrome to show the approval tab
in the foreground in the selected profile. Scheduled sign-in maintenance
uses background tabs and leaves any interactive approval for the user to open.

If browser approval is needed, a user-initiated shared-config relogin opens
a fresh official approval in the account's dedicated Chrome profile. The
Native overview shows pending accounts and its review opens the same profile.
An explicitly mapped profile keeps its configured Chrome routing.
`KAE_RELOGIN_HEADLESS=0` disables the background browser attempt.
`KAE_RELOGIN_HEADLESS=1` selects the experimental headless attempt.

### Set up a dedicated Chrome profile

On macOS, capturing a Claude or Codex account with `kae add --no-login`
prepares a dedicated Chrome profile if the account has a known login identity
and no browser mapping. This does not open Chrome or run a login. A successful
standard `kae add` also prepares the profile when no mapping exists.

An interactive named relogin can prepare a dedicated Chrome profile for
an account with no browser mapping. Named shared-config relogin can also
prepare the profile when called with `--json`, including from the Native
overview. Codex prepares the profile if official token refresh cannot finish
and browser approval is needed. Claude opens its official login in the
selected profile. Preview and `--yes` leave profile setup off.

To open the profile yourself, run
`kae relogin claude main --setup-browser` or
`kae relogin codex main --setup-browser` for a registered account.
Sign in to Claude or ChatGPT in the Chrome window that opens, then run
`kae relogin <tool> <account>` when you need to renew the tool login.
Run the setup command again to reopen the dedicated window.

Setup and visible approvals open the official page in a new dedicated Chrome
window and request placement on the primary display. The adjacent account tab
names the tool and registered alias. A running Chrome instance can reuse its
previous placement.
When macOS already allows Accessibility access, kae tries to move and raise
the window it opened for this attempt. Approval can continue if placement or
focus cannot be confirmed.
Scheduled approvals leave the user's focus alone.

Setup creates one private Chrome data directory for the account. An explicit
mapping to a regular Chrome profile takes precedence for manual relogin.
Scheduled browser approval uses an initialized dedicated data directory.
Chrome limits remote debugging in its
[default data directory](https://developer.chrome.com/blog/remote-debugging-port).
To opt into a dedicated profile for a mapped account, remove that account's
mapping in `kae edit` first.
Subsequent browser approvals use the dedicated window, including Claude
`/login` in a new account-specific `kae run` process. Other accounts keep
their existing Chrome setup.

To change an account's selection in the native app, open **Chrome profile**
in its account or re-login guide, choose an existing verified Chrome
directory or **Dedicated Chrome**, and save. This edits the browser mapping;
the next browser login uses the new selection. The paired native app talks
to its CLI through `__chrome-profiles <tool> <account>`. The JSON response
contains `schema_version`, `tool`, `account`, `selection`, `directories`,
and `selection_revision`. To save, append a directory from the list or
`dedicated`, followed by the returned revision. If existing directories cannot
be inspected, the response sets `directories_unavailable: true`. For a
linked config or syntax the comment-preserving editor cannot edit,
`mapping_read_only: true` directs changes to `kae edit`. The CLI rejects a
stale selection or a missing profile directory.

`--dry-run` previews the setup without opening Chrome or writing the profile.
JSON reports `schema_version`, `tool`, `account`, and `status`.
The status is `browser_setup_opened` after sending the open request to Chrome
or `browser_setup_planned` for the dry run. A configured mapping causes exit
`10` with reason `browser_profile_configured`. Setup leaves browser sign-in
unverified. To check the signed-in account, use `--verify-browser`.

### Named Claude relogin

Without `--scope`, the named form selects the
account's [managed login](#claude-shared-config-relogin), which every Claude
using the account reads, the ordinary terminal included. It does so for the
globally selected account too and enrolls the first managed login when the
account has none (§ kae use Semantics says where a switch uses it). It does so
in a bound directory as well, whatever account
the directory binds: the directory's own store is updated only with
`--scope directory`. This holds where the managed relogin can run: on macOS,
without the Claude authentication overrides or system-managed settings it
refuses. It also holds wherever the real user settings name a managed login,
which the ordinary terminal then reads and whose global counterpart kae
refuses (§ Recovery guidance): where the managed relogin cannot run, the form
exits with what stops it, such as the authentication overrides to remove.
Elsewhere, Linux included, the form infers among every scope outside a bound
directory, so for the globally selected account it is the global relogin, and
kae's Claude re-login messages and the account rows' `relogin_command` name
the global login (`kae relogin claude` for the active account,
`kae add --restore claude <account>` otherwise) instead of a relogin that
would exit 5. In a bound directory there it infers among the directory,
isolated and shared-config scopes, never the global store, and the name must
match its verified binding; if more than one distinct store qualifies, choose
one with `--scope` (exit `64`, reason `ambiguous_scope`).

The managed relogin compares the new login with the identity the account's capture
records. When the capture records none, it stops with exit `10` and
`ownership_unverified` before Chrome and before any write, naming the login that
captures the account again (`recapture`, § Output Rules).

Isolation and credential values that point into kae's own directories, such as
those a bound directory's mise fragment or the global fragment of
`kae use -i` exports into an activated shell, or the home `kae run -i` gives
its child, are kae's: the managed relogin and its checks run without them, as
a global switch does, so they are not counted as authentication overrides.
Overrides the user set still stop it.

When the renewed managed login is kae's current Claude account and the real
user settings have no `CLAUDE_SECURESTORAGE_CONFIG_DIR` entry yet, such as
before the first `kae use claude <account>` by reference, the re-login then points
them at the new login as `kae use claude <account>` does
([§ kae use Semantics](#kae-use-semantics)): the same switch under the Claude
tool lock and the account's shared leases, with its backup and
recaptures, its refusal of a settings file or value kae did not write, its
`real-home` record that `kae uninstall` removes, its restore when the
switch fails, and `kae rollback` restoring the absent entry as the empty
value. The conditions are read again under the Claude tool lock, and the
switch writes nothing when they no longer hold. This follows
`kae relogin claude <account>`, its `--scope shared-config` form and
`kae relogin` in a directory on the managed login, once the new login is
selected. An entry that exists is left to the re-render every selection
change makes ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)), which
leaves the empty value a restore writes as it is. A re-login of another
account, a global isolated selection and the scheduled browser renewal write
no reference. When the switch cannot run, the re-login keeps its result and
exit code and warns: a settings file the writer refuses (a link, another hard
link, another owner) is named with its reason, since
`kae use claude <account>` would stop the same way, and other failures name
`kae use claude <account>`. The text output then adds `Ordinary Claude
terminals now use the managed login of claude/<account> (backup <id>).`,
and the JSON result adds `user_settings_reference_written: true` and
`backup_id`, the switch's backup.
For directory and global relogin, the current store selection must match the
registered account name. In a bound directory, the name must match its
verified binding. Elsewhere, it must match the active global account. Use
`--scope directory` to require a bound store or `--scope global` to require
the global store from outside a bound directory. A store outside the requested
scope or a different account makes the command stop before opening Claude.
A named global login also refuses a recorded global isolation selection or a
Claude storage override in the shell. The named form refuses explicit OAuth
refresh grants from the environment or inspected settings, as well as known
local authentication overrides. It verifies that existing authentication and
account identity files are regular, single-link files. Claude Code still
applies its organization settings. Kae checks the configured store after login.
Use [Targeted preview](#targeted-preview) to inspect other scopes and their
observed use.

Stop other sessions using the credential. When the selected OAuth credential
includes the Claude.ai inference scope, `claude auth login --claudeai`
opens the browser and exits after approval. In the interactive login flow, complete the login
and exit Claude. Kae compares and captures the result after the command exits.
With `--scope directory`, kae
[reports whether it captured the changed credential](#kae-relogin-semantics).
With `--scope global`, an open Claude session can refresh the stored login
while the official sign-in fails or is canceled. If the official command
exits non-zero and the live login passes the usual checks, kae keeps the live
login and exits 11 with the retry command. The registered snapshot changes
only when the official command succeeds.
In the global scope, a Claude.ai inference credential with provider user and
organization IDs must agree with the account profile. If the captured profile
is incomplete, kae checks the credential against the verified registered profile
when available. A confirmed mismatch restores the previous login and returns
`ownership_mismatch`. When the credential's IDs are confirmed against a complete
captured profile that is the registered one, or against the verified registered
profile, the IDs of the snapshot's saved credential do not decide, so the login
replaces a saved credential that names another account. Otherwise kae compares the
credential with the saved one as `kae add` does (§ kae add Semantics) and refuses
another account's.
The binding and global selection keep their current account names.
With `--scope global` and `--json`, kae withholds the official command's own
output and reports only its own result and diagnostics. After kae captures the
changed login as the registered account, stdout reports `schema_version: 1`,
`tool: "claude"`, `account`, `scope: "global"` and `status: "applied"`.
Other outcomes return the usual JSON error. When the saved login leaves only
Claude's interactive `/login`, the JSON form refuses before launching it and
names the terminal command. If the caller cancels, kae still compares the live
login under its locks and captures nothing (§ kae add Semantics, **Interrupting a login**, says
from when on a cancellation no longer counts). Kae attempts the comparison and
any restoration within a 10-second budget and names the backup when the
restoration fails. When the credential is unchanged but the account profile now
names another account, kae restores only that profile.
The result also reports `login_deadline` from Claude's official status, read
before the login and again after the capture. Kae runs the status command only
when the ordinary default route is verified for the registration and the
default Keychain item last changed in an earlier second. `extended` means both
reads were verified and the later deadline is later. `not_extended` means both
were verified and the deadline did not move. `unverified` means the item or
route changed around the read after the capture. `unknown` means kae could not
compare verified reads, for example because a credentials file exists beside
the default Keychain item. `login_expires_at` appears only with `extended` or
`not_extended`. Only `extended` confirms renewal; `status: "applied"` confirms
only that kae saved the changed login.

From a directory pinned to the same Claude account, `kae relogin claude main
--scope isolated` can update the credential also used by `kae use -i` and
`kae run -i`. Kae requires the recorded global isolation selection, a matching
pin and agreement between both adapter-resolved credential addresses. The
preview reports `apply_supported: true` when it can establish that route and
detects no active lease. The command uses the directory's existing login,
preservation and readback checks. Close sessions that use the shared store
before updating it. An enrolled native shared-config login uses its own renewal
route.

### Claude shared-config relogin

On macOS, run `kae relogin claude <account> --scope shared-config` to select an
official Claude Code login for that account's shared-config launches. If there
is no browser mapping and no dedicated profile, the named command prepares
one before opening the official login. Approve the login in the selected
profile. Claude Code 2.1.339 or later is
supported for this flow. Kae checks first-party subscription status, the exact
private configuration directory and its credential location, and the registered
user and workspace before selecting the new login.
Known local authentication overrides and system-managed settings locations
block this flow and launches using the selected store. See
[Claude shared-config launch](ADAPTERS.md#claude-shared-config-launch) for
the verification boundary.

`kae relogin claude <account>` selects this scope without `--scope`, in a
bound directory as well and for the first managed login
([Named Claude relogin](#named-claude-relogin)); `--scope directory` selects
a bound directory's own store. The targeted preview can check first enrollment
before the account has a shared-config store. Run
`kae relogin claude <account> --dry-run --json`, or add
`--scope shared-config` where the named form does not select this scope.
It includes `apply_supported: true` when local checks support that exact
route, including the platform, routing policy, executable, system `security`
on `PATH`, first-launch settings, Chrome profile directory, saved identity
metadata, and observed locks. When private
settings conflict, the preview includes `reason: "claude_settings_conflict"`.
With no existing store, other ineligible first-enrollment previews return
`scope_unavailable`. Scope inference uses existing store mappings.

The relogin runs beside open conversations of the account. What it does with their
login depends on whether that login still works:

- **Signed out.** Claude Code empties the selected login's tokens when the provider
  rejects it, and its conversations then stop with `Login expired`. On macOS the
  relogin moves the login it verified into that same Keychain item and removes the
  temporary one, so everything on that store continues without being reopened: wait
  about a minute, then send the next message. The text output says so, and the JSON
  result has `login_replaced_in_place: true`. The selected store, its settings and
  what refers to it stay as they are.
- **Anything else**, a login that still works included. The relogin selects a new
  store and never writes the one before it. An open `kae run` conversation keeps its
  previous login, because it stays on the store it started with; the next launch uses
  the new one. The text output says so, and that a conversation whose login has
  expired has to be closed and started again.

In a pinned directory, an open process can still point to a different
store even after a successful renewal. If it reports a sign-out, close
that conversation, enter the same directory in a fresh mise-enabled
terminal, verify the pin is active and the account and `CLAUDE_CONFIG_DIR`
match the original launch, then run `claude --resume` to choose it.
A login renewed in place helps only processes using that item.

kae replaces a login in place only when it can prove that nothing is lost
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md#moving-an-approved-login-into-a-signed-out-one)).
When it cannot read the item, reading it asks for permission or takes too long, the
item holds a login again, for example through `/login` in a conversation, or the write
fails, kae selects a new store as above. When kae wrote the login but cannot read it back
within about 20 seconds, the relogin exits `3`
with reason `managed_refresh_unconfirmed`, removes the temporary login and selects
nothing; run it again. A temporary login that kae could not remove after the move is
a warning, and the exit code stays `0`: nothing uses it, and the account's next relogin
removes it. The warning says how to remove it by hand. A conversation still on an
earlier store than the selected one is not reached; close it and start it again.

A setting changed in such a conversation
after the relogin stays in the previous store, withdrawn workspace trust and an MCP
server turned off included; make the change again in a new conversation. An
ordinary Claude terminal, which reads the login from the user settings, moves to
the new login at its next turn ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)).

The relogin exits `4` (`lock_busy`) while another login of the account
or a change to what uses its login runs, while a launch prepares the account's
store, and while a conversation holds the store alone: on macOS with the explicit
file driver, and a `kae run -i` or `--shared-config` conversation an older kae
started exclusively. The message says what to close. Current kae binaries
share the account's leases across runtime roots when they use the same
data directory. A changed selection, or a shared link or settings file kae cannot
read, also stops publication.
Kae retains the previous login and discards an unsuccessful candidate when
cleanup can be confirmed. If cleanup cannot be confirmed, kae reports a
failure and retains the candidate directory. Previous selected directories
are retained at their original paths. Account removal and rename retain the
selection under the old name. A registration under that name still needs
the same user and workspace to use the retained login. Run scoped relogin
under a new name to select its own provider login.

Apply checks settings before opening Chrome and rechecks them under the
account's leases, reading the outgoing store's file under Claude Code's own save
lock when it can take it. The account's settings in the outgoing store do not block
renewal; kae settles each in the new store:

| Setting in the outgoing store | In the new store |
|---|---|
| Set there: theme, onboarding, user-scope MCP servers, a workspace's disabled MCP servers and its accepted or declined trust | The same value, over anything the official login wrote |
| Inherited from the shared source and unchanged | The shared source's current value; absent when the source withdrew it |
| Inherited, then deleted there | Absent, and recorded as deleted so no later launch inherits it again |
| An account-move approval the store made or changed itself | Not carried |

When the outgoing store's `.claude.json` itself is missing, a value it had
inherited does not count as deleted: the shared source decides theme, onboarding
and MCP servers. Inherited workspace trust and account-move approvals stay
absent and are recorded as deleted. A warning names the kinds the store had
inherited.

When kae cannot copy a setting, such as one in an unknown form, or an inherited
approval the store changed, the relogin goes on and a warning names the kinds in
words with their counts: theme, onboarding, onboarding version, MCP servers, MCP
servers turned off in a workspace, workspace trust and account-move approvals.
The previous store keeps them. Both warnings come before Chrome opens and in the
text `--dry-run` preview. Only a setting that the new store turns out to have no
place for is named after the approval.

The `--json` preview writes neither warning to stderr. It gives the same settings
in the optional array `uncarried_settings`, present only when there are some. Each
entry has a `kind`, its `count` and an `outcome`, and never a name, a value or a
path; an MCP server list kae cannot read counts as one:

| `outcome` | Meaning |
|---|---|
| `left_behind` | kae cannot copy it. The previous store keeps it; set it again in Claude after the relogin |
| `not_inherited` | The outgoing `.claude.json` is missing, and this consent is not inherited again; accept it again in Claude |
| `follows_shared` | The outgoing `.claude.json` is missing, and the shared source decides it |

`kind` is `theme`, `onboarding`, `onboarding_version`, `mcp_servers`,
`disabled_mcp_servers`, `workspace_trust` or `account_move_approvals`.
`apply_supported` does not depend on the array. The preview reads no password, so it lists
what a new store would lack. It leaves the array and the warnings out once the scheduled pass has
found the selected login signed out, because the login then goes into the same store, whose
settings stay.

Shared links and files kae cannot read still stop the relogin with exit
`10` (`unsafe_refused`) and reason `claude_settings_conflict`. The text output
and the JSON `conflicts` array (error report and preview) list each blocking
item with `kind` and `item`. An `unreadable_config` entry about the outgoing
store also carries `path`, that store's `.claude.json` or inheritance record;
the new store is discarded on failure, so it is never named. The schema keeps
`count` and the kinds `private_setting`, `inherited_setting` and
`removed_inherited_setting` of earlier versions, which kae no longer reports.
Workspace paths and MCP server names are not
printed. Every refusal lists at least one entry. The text output ends with the
step that clears each kind, with the account name filled in:

| `kind` | `item` | Step |
|---|---|---|
| `shared_link` | shared setting name | A local override or stale link. Run `kae run --relink-shared-config claude <account>` (preview with `--dry-run`) |
| `shared_source` | shared setting name | The shared source under the real home cannot be resolved. Repair that link, then retry |
| `unreadable_config` | `.claude.json`, the inheritance record, or a shared setting name | Repair the file at `path` so that kae can read it, then retry. An entry with no `path` concerns the new store, which kae discards |

To apply, run the same scoped command with `--json` and without `--dry-run`.
The command needs no terminal input. Approve the login in Chrome.
Once the new store is selected, the JSON result reports `schema_version: 1`,
`tool: "claude"`, `account`, `scope: "shared-config"`, and `status: "applied"`.
When the relogin also pointed the real user settings at the new login
([Named Claude relogin](#named-claude-relogin)), it adds
`user_settings_reference_written: true` and `backup_id`, the switch backup
that `kae rollback` restores. `login_replaced_in_place: true` says that the login
went into the signed-out store that was already selected, so open conversations
continue; without it a new store was selected.
Subsequent `kae run claude <account>` and explicit
`--shared-config` launches use the selected store.
Before it releases its account leases, the relogin reads the new login's
sign-in deadline with official `auth status --json` for the selected directory
and records it as the managed login observation, bound to that login's
Keychain item revision, so `kae ls` shows it at once instead of a check of
the login it replaced. When kae cannot read or bind that deadline, the
relogin keeps its result and exit code and records nothing; the listing then
shows the estimate as unverified until the next check records one.

`kae ls account --cached-only --json` and `kae quota watch --json` can include
`shared_config_login_at` (RFC3339) on Claude accounts with a managed selection
whose recorded workspace matches the registered account’s local identity digest.
The value is the local update time of the selected shared-config login record. `credential` and `relogin_by`
still describe the saved snapshot. The selection time is local metadata and
can appear in `--local-only` output. It does not report a login expiry or session
health and is not saved in quota history.

In the human account table, **Login ends by** is the latest a sign-in can last,
the date its `/login` set. It is an upper bound and not a check that the login still
works: a copy of the same login that refreshed elsewhere ends it earlier without
changing the date ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking the switch
target's account store). The column prefers the ordinary estimate
for the matching global Claude registration and otherwise uses the managed login
observation for that account. It labels each estimate by launch mode. When the
Claude account has neither estimate, the cell reports an unverified deadline.
When an ordinary estimate matches the active registration and has elapsed or
ends within seven days, the table suggests `claude auth login` in the shell
that starts Claude. Naming a registered account requires a verified grant match.
For other tools, the cell labels a known snapshot state as saved.
`--full` shows **Saved credential** and the separate **Managed login estimate**
when there is a result for the account's macOS shared-config login. A future
estimate shows the local date and time. An elapsed estimate shows **Past
estimate**. The account's JSON uses `shared_config_login_observation` for the
managed result.
`KAE_CLAUDE_LOGIN_OBSERVATION=1` also enables the field on the cached-only JSON
listing and eligible scheduled reports from
`quota watch --include-local-usage --json`. The native app requests value `2` on
its ordinary and cached account listings and its eligible scheduled reports.
For each reported lookup this includes `check_started_at` and `checked_at` in
RFC 3339 UTC, including an unverified or missing observation. A detected
clock rollback produces `unverified` with no check times.
`dated` includes `observed_at` and `latest_expires_at` in RFC 3339 UTC.
`date_not_reported` includes the observation time when the official client
returned `null`. `not_observed` means the selected store has no observation.
`rejected` means the provider rejected the selected login and the same
login is still selected: kae recorded the rejection with the selected
generation's publication and Keychain item revision, and a newly selected
generation or a sign-in that rewrites the item ends it. The listing shows
**No longer valid** in the cell and, after the table, that the account's
login is no longer valid with `kae relogin claude <account>`. A managed
renewal that sees Claude Code sign the login out records a rejection (see
`--renew-managed` below), and so does the automatic Claude pass when the
official status reports the selected login signed out under the conditions of
[Automatic login maintenance](#automatic-login-maintenance); quota reads do
not observe one.
`unverified` means the stored observation or its current binding could not
be verified. Its optional `reason` can be `shared_selection_unverified`
(could not verify the selected account or login route), `observation_unusable`
(could not read or use the stored observation), `login_metadata_unavailable`
(could not obtain the current login revision), `observation_binding_unverified`
(could not match the observation to the current login), or `clock_reversed`
(the local clock moved backward). Account listings include the reason when
available. Where the human account table shows an `unverified` managed
estimate with a reason, a line after the table names the account, the reason
and what clears it: for `observation_binding_unverified` and
`observation_unusable`, the next check, which a `kae run claude <account>`
launch or the next pass of [Automatic login maintenance](#automatic-login-maintenance)
makes; for `login_metadata_unavailable`, running `kae ls` again; for
`clock_reversed`, running it again once the clock is correct.
`shared_selection_unverified` names no step. The line does not change the
exit code. Eligible scheduled watch reports include it when observations are
enabled and `KAE_CLAUDE_LOGIN_OBSERVATION_REASON=1`. The native app requests
this capability on its eligible watches. A read checks only local metadata for
this field. The baseline, stdin-only projections and `quota watch --local-only`
omit the observation.

`kae relogin claude <account> --renew-managed --dry-run --json` checks whether
the selected macOS Keychain login is eligible and due. Preview uses local
reads and can check existing locks. It creates no lock files and starts no
Claude process. Replacing `--dry-run` with `--yes` confirms one foreground
attempt for the named account. Claude and Codex consent are separate. A due
attempt starts Claude Code's own `auth status --json` for the selected login,
and Claude Code renews it under its own lock; kae never sends the grant itself.
A login is due within five minutes of access expiry, when Claude Code renews.
Eligible results are `renewal_due`, `not_due`, or `refreshed`. Exit 3 with
status `relogin_needed` means the provider rejected the grant and Claude Code
signed the selected login out. Kae leaves the store as Claude Code wrote it;
sign in again with `kae relogin claude <account>`. The
report's `managed_renewal_rejected` object gives the access expiry
(`access_expires_at`) and the sign-in deadline (`login_ends_at`, when known)
read before the attempt. Only `state.json` keeps the identity digest with them
([State](DATA-MODEL.md#state)).
Exit 10 with `managed_login_required` means no managed
login is selected for the registered account. Use
`kae relogin claude <account>` for initial enrollment, after the login in
`recapture` when the report has one (§ Output Rules).
Exit 10 with `managed_keychain_unverified` indicates that
kae could not verify its first time-limited read of the selected login from the
ordinary login Keychain; a dialog or timeout counts as unverified. A selected
login whose stored user or organization differs from the registered account,
or is absent, reports `unavailable`.
`managed_namespace_unverified` indicates missing evidence for the stock
Claude renewal route or the ability to verify the replacement grant's
user and workspace. Normal builds report this refusal after a verified
read and owner check of the selected login pending
[live acceptance](ROADMAP.md#authentication-maintenance).
An item that changed in a way kae cannot verify exits 3 with
`managed_refresh_unconfirmed`. Kae refuses an attempt when it cannot verify
that no writer that renews without Claude Code's lock can run on the data
directory, or cannot attribute the relevant credential stores.
The scheduled worker records each turn in a verified data directory and uses
that directory and the selected account for the attempt. If the configured
alias changes to a different directory after the turn is recorded, that
turn reports `unavailable`.
Kae holds shared leases, so open sessions and new launches for the account
continue during an attempt. The writer guard keeps Claude Code running for up
to one minute after kae stops waiting.
An attempt waits briefly while Claude Code renews the same login itself. If
that renewal has not finished, or Claude Code leaves the login unchanged, a
foreground attempt exits 4 and the scheduled worker reports `retry_later`
([details](ADAPTERS.md#claude-shared-config-launch)).

### Claude Chrome profile

On macOS, `kae relogin` uses the selected Claude account's
[configured Chrome profile](DATA-MODEL.md#chrome-profiles-for-account-login)
for the official Claude login, whether the account is global or pinned.
When `kae run claude <account>` selects a login, Claude Code in the launched
process tree uses the same profile for `/login`, including after `kae run --exec`.
`kae run --env` uses its environment profile as configured.
Kae sets `BROWSER` for the launched process only. Other web links opened by
that hook use the system browser. Accounts without a profile use Claude's
normal browser selection. If a configured profile is unavailable, the
official flow still supplies a sign-in URL that you can open manually.

### Codex shared-config relogin

`kae relogin` and `kae relogin codex` inside a Codex shared-config launch
select the account exported by `kae run`. Kae requires a valid
`KAE_ACCOUNT=codex/<account>` label and an exact `CODEX_HOME` match to that
account's canonical managed home, then verifies the shared-config store.
For a path identified as managed, an invalid, missing or conflicting label
or a noncanonical path spelling exits `10` with reason
`scope_unavailable`. With a `codex/` account declaration, a nonempty
`CODEX_HOME` that cannot be resolved also exits `10`, including a dangling
alias to a removed store. A missing store at the declared account's exact
canonical path exits `7`. An existing distinct ordinary home uses ordinary
target selection. If the configured root is redirected or the store directory
is replaced after selection, kae refuses to continue. These errors end
inference before any binding or global account is considered. The same
inference applies to `--dry-run` and `--dry-run --json`. A named preview
with an explicit valid scope selects that scope directly.

A new launch records the original Codex source home in the private store,
including a custom `CODEX_HOME`. Kae uses that record to verify the source
and any linked settings during relogin. When an older launch's linked
settings cannot be matched to a known source, relogin reports
`scope_unavailable`. From outside the launch, set `CODEX_HOME` to the
original source and run `kae relogin codex <account>`, or close its clients
and relaunch with that source.

`kae relogin codex <account>` selects the managed `shared-config` store
even when the account is also used globally or in a bound directory.
`--scope shared-config` is optional. To preview the target, use
`--dry-run --scope shared-config`.

- **While clients are open.** The command asks a verified terminal-local
  server to refresh its existing login. Kae checks the user, workspace, and
  grant against the private file and requires an independent grant from the
  saved capture and global file login. It confirms a new saved refresh time.
  On macOS, if an eligible native renewal leaves the login expired or indicates sign-in is needed,
  the command verifies a new browser approval in the configured Chrome profile and a temporary
  store. For a terminal-local App Server whose identity kae confirmed and whose stock Codex
  release is [verified for this](ADAPTERS.md#verified-upstream-versions), it can preserve the
  previous login, replace the private login with the original login owner, and confirm the running
  server loaded the new credential. This requires the running server to retain the matching login
  owner. Other supported browser flows keep the approval in the configured secret store for up to
  30 minutes. The result gives the time until which the approval stays saved. It also names a
  running version that kae has not verified, except for a shared connection or a login that shares
  its grant with the saved capture or the global file. The first result also omits it when the
  server was already signed out before the approval; repeating the command names it. Repeat the
  same command after the clients close to apply it. If they close during Chrome approval, the same
  invocation can apply it. The next eligible interactive launch also uses a valid saved approval
  without opening Chrome again.
- **After the clients close.** The command applies a valid pending approval
  or attempts official renewal of an independent login using a short-lived
  App Server and the same managed store. A login counts as independent when it
  records `login_owner_id` and differs from both the saved capture and the ordinary
  `auth.json`: in `login_owner_id`, or, against one that lacks it, in the user or in the
  sign-in time of the ID token (`auth_time`). A sign-in time of the same user that is
  unreadable or at most 60 seconds apart is no evidence; the command then refuses with `ownership_unverified`
  and `--browser-login prepare` followed by `--browser-login apply` renews the
  store. The command waits up to 75 seconds for the renewal. If it is still
  running then, or you press Ctrl-C, kae leaves the server to finish and save
  the login, exits `3` with `managed_refresh_unconfirmed` and says to wait two
  minutes. The server keeps the store's lease and the Codex lock until it exits,
  so other kae commands for Codex exit `4` meanwhile. If a fresh approval is
  needed, macOS opens the configured Chrome profile and applies the verified
  login in the same command.
  On macOS, this command and `--browser-login apply` can clear a leftover
  terminal-local reference when its runtime directory is gone and no process
  still uses the recorded socket path or the shared home as its working
  directory. A fresh shared-config launch and the login maintenance watch can also clear
  a leftover reference after the local process check confirms that the previous server is absent.
  On macOS, an interactive relogin with no browser mapping first prepares a
  dedicated profile. On Linux, or when macOS has no selectable profile or the
  configured directory is missing, device-code approval is available. An unconfirmed
  refresh or a failed approval is reported without starting another sign-in.
  Kae confirms the user, workspace and target store, then preserves the prior credential and commits
  under Codex's `auth.lock`. If Codex is writing that file, the command exits
  `4`. Run clients for this store through kae so they share the managed lease.

Browser approval changes the Codex login grant. The default command can
apply a saved approval after the managed store's clients close. To apply one
while clients are open, see [Prepare a managed Codex browser login](#prepare-a-managed-codex-browser-login).
Applying any approval to a running server requires a verified same-account login and a private grant
independent of the saved capture and global file login. An unverified server or
account is reported as `scope_unavailable` or `ownership_unverified`. An
unconfirmed refresh exits `3` with `managed_refresh_unconfirmed`. An
unconfirmed browser reauthentication exits `3` with
`managed_reauth_unconfirmed`. It can leave a new login on disk. Check the
managed login before retrying. When kae preserved the previous login, the
error includes the preservation ID.

Both flows use the account's private shared-config store. The saved capture
is used for ownership verification. Use `kae relogin codex` for the current
global or bound login.

When `kae run codex <account>` starts a new shared App Server from an
interactive macOS terminal, it can open the same registered Chrome profile
before launching Codex. It does so if the managed login is missing, expired
without a refresh token, or has the local evidence of refresh rotation
described below. After approval and account verification, startup continues
with the original launch arguments. Cancelling the login stops startup.
The same interactive launch consumes an applicable saved browser approval
before starting the new server.
Joining a running server, direct launches, `--json`, and `--yes` do not
start browser approval. To refresh an account already in use, run
`kae relogin codex <account>`.

Global status and doctor check the active global or bound Codex login. The
shared-config launch checks its private store separately. A launch with
`codex_shared_refresh_conflict` found local evidence of possible token
rotation. This check cannot establish provider revocation. Close the store's
clients and run `kae relogin codex <account>` in a terminal. Kae chooses the
available approval method for the managed store. Keep the global login in
its own store.

On success, `--json` reports `schema_version`, `tool`, `account`, `scope`
and, for a confirmed App Server refresh, `method: "app_server_refresh"`.
`status: "prepared"` means approval succeeded and the existing login is
still active. `status: "applied"` confirms a browser approval was applied.
A confirmed browser reauthentication on a running server also reports
`method: "app_server_reauth"`. Browser login includes `preservation_id` when the previous credential was
present. Pass that ID to `kae preservation restore` to recover the previous credential in its
original managed store. `expires_at` beside `status: "prepared"` is the time until which the approval
stays saved. `unverified_codex_version` gives the running Codex version that kae has not verified, whenever the
text names it: beside `status: "prepared"`, and in the error object of a refused `--browser-login
apply`. Raw authorization URLs and credential data are omitted.

### Device-code approval for a managed Codex login

On macOS and Linux, run `kae relogin codex <account> --device-code` from
a terminal after closing clients that use the managed store. Follow the
official address and one-time code shown on the terminal. Approval can be
completed in a browser on another device. Device code sign-in must be allowed
by the account or workspace.

Kae starts the device-code flow in a temporary App Server and applies the
login only after matching the registered user and workspace. The code is
shown only on the requesting terminal, even when `--json` is used for the
final report. A verified success reports `method: "device_code"` and
a `preservation_id` when a previous credential was preserved.

### Prepare a managed Codex browser login

On macOS, run `kae relogin codex <account> --browser-login prepare` to
complete Chrome approval while the managed store's clients remain open.
Kae checks the user and workspace in the isolated App Server and saves one
prepared login for this account in its configured secret backend. Repeating
`prepare` replaces the stored preparation after successful approval.

Run `kae relogin codex <account> --browser-login apply` within 30 minutes. Apply rechecks the
target directory and the captured and current credentials, then preserves the previous login
before applying the prepared one. A terminal-local server whose identity kae confirmed and whose
stock Codex release is [verified for this](ADAPTERS.md#verified-upstream-versions) can take the
login without closing its clients. On another version, a pre-release included, the command exits
`4` (`lock_busy`), leaves the approval saved, and names the running version and the time until
which closing the clients and repeating the command applies it. If the command asks you to close
the managed store's clients, do so and retry before the preparation expires. If the native auth
lock is busy, retry after the credential update completes. Kae consumes a running-store
preparation before replacing the file. If acknowledgement fails after that point, check the
managed login and use the reported preservation ID for recovery. Apply requires another approval
if the target or credential changes, or the preparation expires. Use `--browser-login discard` to
remove a preparation explicitly, including an expired one. Removing or renaming the account also
discards its preparation.

Without `--scope`, these actions select the existing `shared-config` store. In JSON, they add
`status` set to `prepared`, `applied`, or `discarded`. New preparations also
return a `prepared_id`. Clients that apply a specific approval can pass its
ID with `--browser-login apply:<id>`. If the pending approval
has changed, apply requires another review. `--browser-login discard:<id>`
removes only that approval, including an expired one. When a different
approval is saved, it stays in place and the command exits 10 with
`prepared_login_changed`. When none is saved, it exits 7 with
`prepared_login_unavailable`. If the saved approval cannot be read or its ID
is invalid, the command leaves it in place without confirming a replacement.
Apply reports
`preservation_id` when it preserved a previous credential. If kae can verify
the target store and its owner, a missing or expired preparation, or a
preparation that no longer matches the observed store, reports
`prepared_login_unavailable`. An unverified store or owner reports
`scope_unavailable` or `ownership_unverified`. A change detected by the final
store or capture recheck can also report `scope_unavailable`.

Both named Codex re-login and apply-only can use a saved approval.
`reason: "prepared_login_retryable"` means the attempt stopped before
consuming the approval or updating the managed login. The error code is
`cancelled` (exit 130) for a confirmed interruption or `secret_store`
(exit 9) when the saved approval could not be read. Retry with apply-only
once the cause clears. Each attempt rechecks expiry, ownership and the target.
If a managed write fails after kae preserves the previous login, both commands
include the available `preservation_id` in the JSON error. Check the managed
login before retrying any unconfirmed outcome, including an interrupted command
that returns no usable result.

### Prepare an ordinary Codex browser login

`kae relogin codex <account> --scope global --browser-login prepare` saves
approval for the verified ordinary file-backed login for 30 minutes. Preview
the destination with `--scope global --dry-run`. The account must match the
selected global login and its saved capture. The official browser exchange
takes place in a temporary App Server. Success reports `scope: "global"`,
`status: "prepared"`, its own `prepared_id`, and the approval's `expires_at`.

Repeating `prepare` keeps a saved approval without opening Chrome when it can
still be applied. It must be unexpired and match the same account's selected
global login, saved capture and reviewed Chrome profile. With an explicit
Chrome review, the approval must have been saved for that profile, and a
configuration that leaves it during the check refuses with
`browser_profile_changed` before Chrome opens. Its credential must
belong to the same user and workspace, with a grant independent of both logins by the
rule of [Codex shared-config relogin](#codex-shared-config-relogin), which also accepts one
without `login_owner_id` when the sign-in time differs.
The report returns the original `prepared_id` and `expires_at`; the deadline
is not extended. Otherwise, `prepare` asks for a new browser approval and
replaces the saved approval only after it succeeds. That includes an approval
that is expired, changed or unreadable. If the preflight sees a writer
updating the ordinary login or its saved capture, `prepare` exits 4 with
`lock_busy` before opening Chrome, and `apply` exits 4 before checking the
approval. Both leave the approval in place.

Application to the ordinary login is pending. For a valid preparation,
`--scope global --browser-login apply` returns exit 10 and
`reason: "ordinary_login_awaiting_safe_application"`.
`--scope global --browser-login discard` removes the ordinary preparation.
`discard:<id>` limits removal to that preparation, as for the managed store.
If a preparation write starts and its result cannot be confirmed, exit 9
reports `reason: "ordinary_login_preparation_unconfirmed"`. The approval may
be present in the secret store. Discard it before repeating the browser approval.

### Codex browser login verification

On macOS, `kae relogin codex <account> --verify-browser` opens the official
ChatGPT authorization page in the registered account's
[configured Chrome profile](DATA-MODEL.md#chrome-profiles-for-account-login).
Review the account and approve the login in Chrome. kae uses a temporary
file-backed Codex store for the new login. It compares both the user and the
workspace with the saved credential for the named account and removes the
temporary store. The command leaves the saved credential and active login intact.

The command requires a configured Chrome profile and a saved Codex login with
verifiable user and workspace identifiers. `--verify-browser` cannot be combined
with `--dry-run` or `--scope`. If you cancel, the selected account or workspace
differs, or evidence is missing, the command fails with a structured error in
JSON mode. The output omits credential contents and user and workspace identifiers.
kae allows one browser verification at a time and refuses an occupied Codex
callback port. Run it separately from interactive Codex logins started by
other clients, which can claim the callback port after the check.

On success, `--json` writes a schema version `1` report.

<!-- schema: #/$defs/relogin_verification_report -->
```json
{"schema_version":1,"tool":"codex","account":"side","status":"verified"}
```

### Claude browser login verification

On macOS, `kae relogin claude <account> --verify-browser` opens the
official Claude authorization page in the account's
[configured Chrome profile](DATA-MODEL.md#chrome-profiles-for-account-login).
Review the account and approve in Chrome. Claude Code uses a temporary
file-backed store. After the login command exits, kae checks first-party
subscription sign-in in the expected configuration directory, compares the
email with the registered capture, and removes the store before returning. A
matching identity digest with a user and organization in the fresh login
reports `verified`.
A matching email alone reports `email_matched`. Applying a credential to an
active store is a separate operation.

The command requires Claude Code 2.1.339 or later and a captured email.
An unsupported version emits reason `browser_version_unsupported` in JSON. Kae
resolves a mise shim to the installed executable before isolating the login.
`--verify-browser` cannot be combined with `--dry-run` or `--scope`.
The result omits the email, authorization URL and credential contents.

<!-- schema: #/$defs/relogin_verification_report -->
```json
{"schema_version":1,"tool":"claude","account":"side","status":"email_matched"}
```

## kae preservation Semantics

Preservation records keep a credential's bytes without adopting them as an account
snapshot. `kae relogin` creates a record before starting the bound Claude or Codex
login flow when the resolved credential exists. Absence creates no record; an
unreadable credential or unverified destination stops the flow. Preservation does
not establish the owner, validity or refreshability of the saved bytes.

The preserved unit is the adapter's artifact, not necessarily the containing
file. Claude's file driver selects `/claudeAiOauth`: an unfamiliar object or
unknown deadline inside that member can be retained, but malformed containing
JSON fails the read and stops login. kae has no raw-file recovery for a broken
document: kae never writes a unit it cannot read, and claude 2.1.288 copies a
corrupted `~/.claude.json` aside itself and treats an unreadable
`.credentials.json` as no login (a static read of its binary). Reconsider it on a reported case
where an unreadable unit held a recoverable login that the tool's own login then
overwrote, or on an upstream release that drops the corrupted-config copy.
`TestPreservationUnknownFormatInterruptedLoginAndRecovery`
and `TestReloginRefusesUnreadableAndMalformedCredentialBeforeFlow` exercise that
boundary with synthetic files.

| Observation | Recovery boundary |
|---|---|
| Credential cannot be read or its containing JSON cannot be parsed | Login is refused before replacement (`unsafe_refused`). The refusal names the location — the file path, or for a keychain item its service and, when the service is shared between items (codex), the item's account attribute — and says kae left it unchanged; it does not echo the content or the parser's detail. For a file, copy it before logging in again with the tool itself, because that login replaces it. Do not export a keychain item to keep a copy: the export prints the secret. This refusal does not pronounce the login invalid. |
| Readable artifact has an unfamiliar shape or unknown deadline | Preservation does not require account adoption or freshness ordering. An explicit restore still needs the original matching binding and readable destination. |
| Login is interrupted with unchanged bytes | `auth_unchanged` describes the observed bytes. Retrying the same copy and mapping reuses its preservation ID; it does not establish a successful login. |
| Record state is `pending` or `deleting` | The metadata remains visible, but is not a ready restore source. Inspect before explicit removal; clearing a record may discard the only surviving copy. Repeating login does not repair incomplete inventory. |
| Original directory moved, or credential path was retargeted | Restore refuses when its original mapping/address cannot be confirmed. There is no alternate-destination restore or automatic migration. |

```text
kae preservation list [--json]
kae preservation restore <id> [--dry-run] [--json]
kae preservation rm <id> [--dry-run] [--yes] [--json]
```

The list reads non-secret record metadata without selecting a secret backend or
reading payloads; it does not verify payload availability. Diagnostic completeness
and config warnings follow § `kae backup list --json`. A binding's account label describes
its configuration, not verified ownership of the credential. Restore and removal
require an explicit full ID; there is no implicit latest record or alternate
restore destination. Removal warns that the record may be the only surviving
copy and requires confirmation; `--yes` explicitly acknowledges that warning.
Non-interactive removal without that acknowledgment refuses. Dry-run does not
write a credential, create a record, prune history or delete a record.

Restore rechecks the original store and adapter-resolved artifact address.
For a bound directory, it verifies the current binding and credential driver.
Restore to a bound Claude account-keyed credential store requires the same
exclusive account lease as relogin, including with `--dry-run`. An active
kae launcher holding the lease causes `lock_busy` (exit `4`).
For a Codex `shared-config` record, `directory` is the managed store itself.
Restore requires the same managed home and file-backed credential address.
The preserved user and workspace must match the current registered account. Close terminals using that account's shared store before
restoring. kae holds the account's credential lease and refuses a remaining
managed app-server without stopping it. Removal of a managed record uses the
same lease so the recovery copy survives an in-progress relogin.
If Codex holds the native `auth.lock` at commit time, restore exits `4`
and leaves the credential in place. A preservation record created before
the contention remains available.

Restore never writes a generation of a Claude
[managed login](ADAPTERS.md#managed-login-source). When the record or the
directory's current Claude credential line names one, restore refuses (exit
`10`), including with `--dry-run`, and names
`kae relogin claude` in that directory, which renews the managed login.

A missing directory, changed mapping, changed driver/address, or a mapping
kae cannot verify causes refusal. This compares the current mapping and does
not track an intervening change that was later undone. Restoration never
redirects to the global home, changes the active account, adopts a snapshot, or
restores an identity cache. The destination's different current credential is
preserved before writing the selected copy. If that preservation fails,
restoration does not start. The selected source record is protected during
the operation.

A plaintext Claude credential moved by a launch (§ kae run Semantics) or a quota
watch (§ Watch plaintext moves) has a record
whose `directory` is the credential base dir that held the file and whose
`bound_account` is the account whose credential store it was, or `-` for the
real home's `~/.claude`. Neither says whose login the file is. Restore writes
the file back to the same path, atomically and with mode `0600`, only while that
path is still in a store kae keeps in the Keychain alone, the account of an
account store is still registered, and the path is not a symlink. A file already
at the path is preserved first. Restore never writes Claude's Keychain item
([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Moving Claude's plaintext fallback into preservation).
It records that you put the file back, so launches leave that path alone until
one finds it absent. The record is made before the write; when the write fails,
restore takes the record back, and warns when it cannot. It takes the
lock the move takes, for an account store the account's exclusive lease too,
and the state lock for that record; any of them held elsewhere causes
`lock_busy` (exit `4`). Such a record is subject to the history retention below,
so restore can put back only a copy retention still keeps. An older kae lists
such a record and refuses to restore it.

Identical bytes with identical original-store and mapping evidence reuse a record.
Distinct captures share a latest-three history when their credential locator and
configured binding account match, even across sibling directories. New copies
must fit `security.preservation_max_bytes` before any older copy is removed; the
initial logical payload budget is 10 MiB. Only after the new record is saved does
history pruning remove excess older generations. This is a user-selected history
policy, not a claim that older credentials are invalid. If retaining the destination
before a restore would prune the selected source, restore refuses before mutation;
explicitly remove an unwanted record or choose another source before retrying.

Partial storage/cleanup failures stop the operation and remain charged against the
budget until reconciled or explicitly removed. Increasing the limit permits more
payload bytes; lowering it does not delete existing records. Record and backend
metadata overhead is outside this logical budget. `backup_keep` controls a different
history and does not apply here. Stop other sessions using the affected credential
before relogin or restore; kae's locks do not stop an upstream refresh.

## kae quota Semantics

`kae quota codex [--json]` reads the signed-in Codex account selected by
`CODEX_HOME` or Codex's default home. For a private `--shared-config` store,
it uses the account's verified running App Server when a terminal is already
connected. If ownership or connection cannot be established, it returns an
error without starting a subprocess for that store. The standalone
subprocess requires an existing, unambiguous home and an absent App Server
control path.

Both routes require one matching registered account. Codex may renew its
login during the request. The command gives up after 20 seconds, but a
standalone App Server that has not answered is left to finish any renewal and
keeps the Codex lock until it exits; the error then says to wait two minutes.
The command displays the windows once, writes no
quota cache or history, and starts no model turn. JSON includes
`schema_version`, the tool and registered account label, `received_at` on
the client clock and normalized `windows`, with `resets_at` when known.
`ordinary_usage_allowed` appears only when the verified response states the
App Server's `ordinaryUsageAllowed` as `true` or `false`; Codex 0.175.0
validates it against the active account
([protocol](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server-protocol/src/protocol/v2/account.rs)).
An absent field, `null` or an older server omits it. Neither value states
which windows apply to the account. This one-shot window report requires at
least one current window.
The JSON error `reason` can be
`codex_app_server_unverified` when the selected home, possible writer or
server connection cannot be verified, `codex_store_exclusivity_unverified` for a private store without
a verified writer, or `codex_quota_unverified` when the reading or account
could not be verified.

`kae quota claude [--json]` checks the default native subscription login
through installed Claude Code. Versions 2.1.339 and later can use the
structured Agent SDK control request, as can 2.1.332 and 2.1.337. Versions
2.1.327 and 2.1.330 use the structured `/usage`
result. Claude Code can renew its own login during this action. The result
is separate from kagikae's registered accounts and
forecast history. JSON contains `schema_version`, `tool`, the client
`received_at` and normalized `windows`. A report without supported subscription
windows is unavailable. A percentage with an explicitly unknown reset remains
available with `resets_at` omitted. A meter with an invalid percentage or reset
is omitted from an otherwise valid report. Duplicate standard meters or duplicate JSON
fields make the whole report unavailable. [Agent SDK usage method](https://github.com/anthropics/claude-agent-sdk-typescript/releases/tag/v0.3.169)

When this check fails, the command exits with code `1` and the JSON error
report includes `reason`.

| Reason | Meaning |
|---|---|
| `claude_quota_setup_failed` | Kae could not create the temporary working directory |
| `claude_quota_client_unavailable` | Kae could not locate Claude Code or verify its version |
| `claude_quota_client_version_unsupported` | Kae verified a numeric Claude Code release outside the supported set above |
| `claude_quota_login_unavailable` | Kae could not confirm the default first-party subscription login |
| `claude_quota_reading_unavailable` | The usage exchange failed or returned no eligible window |

`kae quota list --tool <claude|codex> --json` emits one schema-version-1 JSON
object with `tool`, `evaluated_at` and `accounts` in account-name order. It uses
the existing read-only account attribution and local/cache projection. An
unattributed shared Claude reading stays outside the account list. Each row
includes `account`, `status`, saved `credential` status and `windows`. When the
recorded selection is readable, each row also carries `relogin_warning_store`
as in [kae ls Semantics](#kae-ls-semantics). A `managed_login` row adds
`shared_config_login_observation` for its selected managed login, in the
listing's shape without check times. Each
window contains its ID, duration in minutes when known, `used_percent`,
`remaining_percent` (100 minus the used percentage), and `resets_at` when known.
Elapsed windows are omitted. Missing readings have an empty array.

The optional `relogin_by` is the captured credential's deadline in UTC
(RFC3339), as defined in [Credential freshness in listings](#credential-freshness-in-listings).
Kae omits it when the snapshot yields no deadline. The field describes the
saved login independently of live authentication and quota evidence.

The store that `relogin_warning_store` names decides whether a row is
`blocked`. A row without that field uses the saved credential. A
`managed_login` row is blocked when its managed login's dated
`latest_expires_at` has passed. Its `credential` and `relogin_by` still
describe the saved login. The managed login serves `kae run claude <account>` and
`--shared-config` launches. `kae use` and `kae run -s`, including a profile run, use
the managed login too (§ kae use Semantics, § kae run Semantics), so a stale saved
login does not stop them. `kae use -i`, `kae run -i` and bound directories read the
account's credential store ([ADAPTERS.md](ADAPTERS.md) § Per-account
credential store), which can hold a newer login than the saved one. A stale
saved login does not block the row. A managed login without a dated
observation leaves the decision unknown and does not block the row.

Consumers that also read Codex rollout `rate_limits` can match windows by
duration (300 or 10080 minutes) or by the named IDs `five_hour` and
`seven_day`. Both formats express `used_percent` on the 0–100 scale.
Kae's `minutes` corresponds to rollout `window_minutes`. Parse Kae's
RFC 3339 `resets_at` and convert it to Unix seconds to compare with
rollout `resets_at`. The same field units apply to `kae quota codex --json`.
A missing duration or reset time is unknown.

`source` identifies the evidence as `remote`, `claude_statusline` (the
account-owned bridge record), `codex_rollout`, or `unknown` (including legacy
local records without specific provenance). `delivery`, when present, is
`cache_replay` or `local_file`. `observed_at` carries the cached client time for the
start of a remote read. It carries receipt time for a verified managed Codex App
Server reading or a verified Claude response replayed alongside an account-owned
configuration or statusline reading.
`recorded_at` is the Codex rollout event time when known,
or the update time of the attributed Claude bridge record. `file_updated_at`,
when known, is local file metadata.
`app_server_received_at` identifies an App Server receipt in `list` and `pick`
while retaining `source: "remote"`. These fields describe the stored evidence
and provide no upstream measurement timestamp. Unavailable timestamps are omitted.

| Account status | Meaning |
|---|---|
| `available` | A projected window has dated evidence from the current capture, less than ten minutes old. |
| `exhausted` | The evidence is fresh as for `available`, and a required window has zero remaining quota. |
| `stale` | The evidence predates the capture or is at least ten minutes old. |
| `unknown` | Windows exist and the time of the observation or record cannot establish freshness. |
| `unavailable` | No usable window remains. |
| `blocked` | The credential of the deciding store is known stale. This takes precedence over the reading status. |

`exhausted` reads the required windows of [Account recommendation](#account-recommendation):
`five_hour` and `seven_day`, or `seven_day` alone for a Codex reading without a
five-hour window. A window whose reset has passed does not count. A required
window at zero remaining makes the row `exhausted` whether or not its reset is
known. A row missing a required window keeps its freshness status. The order is
`blocked`, then `stale` or `unknown`, then `exhausted`, then `available`, so a stale
or blocked row with a window at zero keeps that status.

Every row carries `credits`, whatever its windows read. Only a verified Codex
App Server response states it, and only the response that supplied the row's
windows counts ([ADAPTERS.md](ADAPTERS.md#codex-cli)).

| Credits | Meaning |
|---|---|
| `depleted` | That response's `rateLimitReachedType` ends in `_credits_depleted`. |
| `not_depleted` | That response states `unlimited` or `hasCredits` as `true` and does not report depleted credits. |
| `unknown` | Anything else: a Claude row, a Codex rollout record, an HTTP reading, no windows, or `hasCredits: false` alone, which can mean the account never had credits. |

A stopped row adds `stop_kind`: how it lifts. In the list and the one-account
report a stopped row is an `exhausted` one; in `kae quota pick --explain` an
`ordinary_usage_denied` explanation is stopped too. The kind comes from the same
response as the windows. Kae never combines a rollout's zero with an App Server
value from another time.

| Stop kind | Meaning |
|---|---|
| `time_based` | That response's `rateLimitReachedType` is `rate_limit_reached`; the stop lifts at the window's reset. |
| `credits_depleted` | That response reports depleted credits; only a refill lifts the stop. |
| `unknown` | Anything else, including a workspace usage limit, a value Kae does not know, a Claude row and a rollout record. An `ordinary_usage_denied` explanation uses the response's type only when that response also denied the usage. |

`credential: "unknown"` means the local credential check could not establish
freshness. Codex, for example, can store a refresh token with no stated expiry.

#### Saved quota for one account

`kae quota list --account codex/main --json` reads saved quota for the specified
registration. To read a Claude registration, use
`kae quota list --account claude/main --json`. The command requires JSON
output. Use `--account` by itself as the selector.

The schema-version-1 `quota_saved_account_report` contains `tool`, `account`,
`status`, `evaluated_at`, and the same `windows` and `credits` fields as the
tool-wide list, with `stop_kind` on an `exhausted` report.
Claude uses verified saved provider responses. Codex uses saved-login responses
from `quota watch` and verified App Server receipts, tied to the current
registration. A Codex HTTP listing cache entry without a receipt time can
come from either a saved or a live login. A watch receipt requires times
ordered from capture to request start, response receipt, completed snapshot,
and evaluation. If the only reading lacks that evidence, the report gives
`unknown` with no windows.

The stored request-start time is `observed_at` when present. The client receipt
time is `received_at`, and the time of this command's evaluation is
`evaluated_at`. For App Server receipts with only a receipt time,
`observed_at` is omitted. A report without windows carries neither time.

When both a watch receipt and an App Server receipt still have a current window,
the one received later supplies the report, and the watch receipt on a tie. A
receipt whose windows have all elapsed is passed over, as in the tool-wide list.
A window without `resets_at` counts as current in both reports, because its
reset is unknown.

| Status | Meaning |
|---|---|
| `available` | A window is still current and its receipt is less than ten minutes old. A window the tool does not require, or any window when the required windows are incomplete, may have zero remaining. |
| `exhausted` | As `available`, and a required window has zero remaining quota, by the rule of the tool-wide list. |
| `stale` | A window is still current and its receipt is at least ten minutes old. |
| `unavailable` | No saved response or current window was found. An App Server receipt seven days old or older counts as not saved. |
| `unknown` | No current window can be reported, and ownership or time could not be confirmed for a saved value. This takes precedence over `unavailable`, even when that value's windows have elapsed. |

An absent or elapsed window is omitted. A saved window must contain a numeric
usage percentage between 0 and 100. An unreadable or invalid saved source
returns a JSON error with a nonzero exit code. An unregistered account exits
`7` (`not_found`). This route reads neither credentials nor history and makes
no provider request or storage changes.

<!-- schema: #/$defs/quota_saved_account_report -->
```json
{
  "schema_version": 1,
  "tool": "codex",
  "account": "main",
  "status": "exhausted",
  "evaluated_at": "2026-06-11T01:23:45Z",
  "received_at": "2026-06-11T01:20:00Z",
  "windows": [
    {"id":"five_hour","minutes":300,"used_percent":100,"remaining_percent":0,"resets_at":"2026-06-11T06:00:00Z"},
    {"id":"seven_day","minutes":10080,"used_percent":40,"remaining_percent":60,"resets_at":"2026-06-15T00:00:00Z"}
  ],
  "credits": "not_depleted",
  "stop_kind": "time_based"
}
```

#### Account recommendation

`kae quota pick --tool <claude|codex> --json` emits one schema-version-1 JSON
object with `tool`, `evaluated_at`, `status` and `selected`. It considers only
`available` and `exhausted` rows with one of each required window, positive remaining quota for
every required window, and for each a future reset unless the window has not
started. A window with `used_percent` 0 and no `resets_at` has not started. It
counts as 100% remaining and sets no reset deadline. It ranks accounts by their
minimum remaining percentage across those windows, highest first, with account name
breaking ties in ascending order. On success, `status: "selected"` includes the
account row in `selected` and its `min_remaining_percent`. If there is no eligible
account, the command exits 0 with `status: "no_eligible_account"` and
`selected: null`. The result is a recommendation from recorded data and makes
no account selection change. With Codex rollout evidence, the session creator
can differ from the account that generated an event after a cross-account
resume. See the Codex attribution limits in § Claude statusline input and
[Quota collection](SECURITY.md#quota-collection)
for the read boundary.

Add `--explain` to include `explanations`, an array of account rows in
`quota list` order with the evidence used to make the recommendation.
A verified Claude receipt can fill a disputed or omitted window in the list
while the recommendation still evaluates the original observation. Each row adds
a `reason` and, for eligible accounts, `min_remaining_percent`. A row whose
windows were evaluated adds `required_windows` and `limiting_window`.
`required_windows` lists every window the recommendation requires, in
evaluation order. It states the requirement and does not report which windows
apply to the account. `limiting_window` sets the minimum remaining percentage
for an eligible or exhausted row. A tie names the earlier window.
`ordinary_usage_denied` follows only `statusline_conflict`,
`early_reset_unconfirmed` and `blocked`, so
spare percentages cannot make that row eligible. The row includes
`permission_observed_at` for the App Server response that denied ordinary
usage. The observation time of any quota window stays separate. Otherwise
the reasons apply in this order: `invalid_required_window` when any required
window is duplicated or has another duration, then `missing_required_window`,
then `missing_reset`. `limiting_window` names the first required window, in
evaluation order, that has the reported problem.
An `exhausted` row adds `recheck_at`, the latest reset among its exhausted
windows. The evaluation ignores a window whose reset is not after
`evaluated_at`, as the listing does, so every `recheck_at` is in the future.
An empty inventory produces `"explanations": []`. The field is
omitted by default.

A row's `status` states its reading; `reason` states what the pick does next
with the row. An `exhausted` row reaches the window reasons: `exhausted` with
`recheck_at` when the reset of each required window is known, or
`missing_reset` when a window with usage has none. A conflict or a denial still
comes first, as for an `available` row.

With `--tool claude`, `selected` and each explanation carry `account_choice`: how
many open conversations a shared switch to that account may stop, and the command
that writes their approvals (§ kae use Semantics, **Stop counts beside switch
candidates**). It is counted after the recommendation is made.

Only `exhausted` and `missing_reset` give a recheck time. The other
reasons, such as `blocked`, `statusline_conflict`, `stale`,
`missing_required_window` and `ordinary_usage_denied`, need re-login or a new observation, and a reset
does not clear them. `early_reset_unconfirmed` needs a new provider observation
and clears at the latest when the stale reading's reset passes, without a
`recheck_at`. Without a selection, the report adds `recheck_timing`
when an account has a time-dependent reason. `known` means every such account
is `exhausted` with known reset times. `incomplete` means at least one is
`missing_reset`. When an account is `exhausted`, the report also adds
`recheck_at`, the earliest account `recheck_at`. These fields appear with or
without `--explain` and change no recommendation. A recheck time confirms
nothing about the account's quota after reset. Read quota again before treating
that account as usable.

Codex requires the weekly window. It also requires the five-hour window when
the account's current reading includes it. An elapsed five-hour window in
that reading still requires a new observation. With a fresh weekly-only
reading the advice reports `required_windows: ["seven_day"]`. This describes
the evidence used for the advice. A malformed five-hour reading rejected by
the adapter provides no verified window. The App Server protocol represents
`primary` and `secondary` as optional windows
([Codex 0.174.0 protocol](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/protocol/src/protocol.rs),
[backend mapping](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/backend-client/src/client.rs)).

A verified managed App Server reading for the current capture that states
`ordinaryUsageAllowed: false` records a denial with its receipt (see
[DATA-MODEL.md](DATA-MODEL.md#state)). The pick and the watch's launch
candidates then report `ordinary_usage_denied` for that account from any
source. A later verified `true` clears it. `null`, an absent field or an
older server keeps an earlier denial, because the protocol says such a value
is unavailable rather than recovered. A window reset or an old measurement
does not end the denial. A new capture stops using the previous permission.
The watch records a verified permission even without a current window, with
no extra request.

| Reason | Meaning |
|---|---|
| `selected` | Won the headroom ranking and any account-name tie. |
| `lower_headroom` | Eligible, with a lower minimum remaining percentage than the selected account. |
| `account_name_tiebreak` | Eligible, with the same minimum remaining percentage and a later account name. |
| `blocked`, `stale`, `unknown`, `unavailable` | The account status above rules out the row. |
| `invalid_required_window` | A required window appears more than once or has an incompatible duration. |
| `missing_required_window` | A required window is absent from the projected row, which excludes elapsed windows. |
| `missing_reset` | A required window with usage above 0% has no known reset time. |
| `exhausted` | A required window has zero remaining quota. |
| `ordinary_usage_denied` | The verified Codex App Server denied included usage for this capture. |

`kae quota watch [--json]` is an explicit, foreground collector for captured
accounts. It takes an initial tick and schedules the next one ten minutes
after that tick's last account acquisition cycle begins. If no request runs,
it uses the tick's start time. The Claude and Codex usage GETs require an unexpired captured
access token. When a Claude GET cannot be formed or returns HTTP 401, watch can
try the official SDK through the verified managed login. Claude Code can renew
that login itself while handling the read. Accounts without usable observations
remain in the inventory. Watch does not initiate sign-in or switch accounts.

By default, unlike a listing, watch does not read local usage files or replay local-origin
cache entries. A fresh shared **remote** cache entry or a recent failed request
can delay acquisition. Watch runs at most one acquisition cycle per account
per ten minutes. For Claude, a rejected saved-login GET and one eligible SDK
attempt can belong to the same cycle. A successful response, even at the same percentage, supplies a point
timed by the client clock after reading the response. A replay may reuse
existing history when the saved response time, current capture and reported
windows match recorded observations. It adds no point. Existing listings keep their local-first, cache/backoff and Codex-veto
rules (§ Subscription windows in listings).

`kae quota watch --codex-live-file` opts into the Codex isolated file trial.
When a saved Codex access token has expired, an eligible scheduled tick can
read the currently selected managed global-isolated file store. The current
token and captured login must agree on the user and workspace. The normal
cadence and backoff apply to the same usage endpoint. The trial does not combine
with `--local-only`. A cache replay or stdin refresh may show historical usage
with its original timestamp. A forecast using the live file requires a scheduled
response and starts a new series after restarting the watch. A stdin refresh can
retain an eligible numeric forecast by revalidating the live file. The source and
request boundary are described in [Quota collection](SECURITY.md#quota-collection).
When a scheduled tick cannot use a saved Codex login, the human report can
identify an account outside the isolated selection or a file trial that could
not verify a usable login.
With `KAE_QUOTA_LIVE_FILE_STATUS=1`, JSON consumers can opt into
`live_file_status` on unavailable Codex rows from scheduled trial ticks.
Its values are `outside_isolated_selection` and `file_login_unverified`.
These values describe local eligibility separately from an HTTP authentication
rejection. With `KAE_QUOTA_LIVE_FILE_USED=1`, consumers can also request
`file_login_sampled` in the same field when a new accepted response used the
current file login. The row can report `credential_changed` when the credential
changed and the new response was accepted. Baselines, cache replay and stdin
refresh omit the success value. Human watch output shows the source of the
new response.

`kae quota watch --codex-shared-file main` opts into a separate trial for one
named Codex registration. The account must already be selected in shared
mode, and the default Codex home must resolve to the file-based login.
Only that account receives scheduled requests, after the expired capture
and current file agree on the user and workspace. The watch stops sampling
that account when the recorded selection changes. Scheduled ticks use the
same cadence and forecast continuity rules as the isolated trial and may
report `file_login_unverified` or `file_login_sampled`. Combine it with
`--include-local-usage --full-inventory` to show the entire account inventory with in-memory
local and cached readings. Other rows omit request authentication,
credential freshness and forecasts. With stdin refresh, the shared watch
shows that same inventory and its local/cache projection until the next
scheduled file verification.
The shared-file trial cannot be combined with
`--local-only` or `--codex-live-file`.

`kae quota watch --include-local-usage [--json]` opts into the listing's bounded
local/cache display resolver. It emits an initial inventory and saved-reading
snapshot before provider probes. The same tick owns the loaded cache and all
provider requests: local/cache fallback adds no GET, does not postpone a scheduled
remote probe, and cannot replace a successful remote reading. Missing remote
readings may use the validated fallback with its original source and time.
When an account-owned local reading is stale, the fallback can show a more
recent provider cache entry from the current capture while all its windows remain valid.
Local files supply display data. On an eligible cache replay, watch can restore
the matching recorded observations as a forecast with their original response
time. Neither path adds a history sample.
Existing ownership, attribution, Codex veto and reset rules still apply. This is
the native overview's explicit opt-in; ordinary watch keeps its default boundary.
This opt-in adds `phase: "baseline"` and `phase: "complete"` to snapshots.
The initial baseline may mark provider-eligible rows `pending`, including
selected Codex file-trial candidates awaiting verification. It neither opens
the live credential file nor reports a successful response. Its forecasts are
empty. Complete snapshots have no pending rows. Default watch omits `phase`
and retains its existing states and one-snapshot-per-tick behavior.

`kae quota watch --local-only [--json]` emits one `phase: "complete"` snapshot
immediately and on each ten-minute tick. It uses the same local/cache projection
as `kae ls account --cached-only`, including existing account attribution and
reset rules. During a running watch, changing the selection alone leaves an
already attributed shared usage file with the same path and modification time
under its previous account. The watch keeps that attribution in memory.
For Codex, it also keeps the previous account across an unrelated append when
the bounded reader still selects the same complete record in the same file.
This comparison retains a known display assignment. New records still follow
the existing attribution and veto rules.
It makes no provider requests, reports no request authentication or
saved-credential freshness, and leaves the usage cache and quota history untouched.
It does not take the history lock. Each account has empty `forecasts`. `usage`
identifies local or cached readings, independently of provider `state`. A local
file or missing reading has `state: "unavailable"`, and an actual saved cache
reading has `state: "cache_replay"`. `--local-only` cannot be combined with
`--include-local-usage`.

`kae quota watch --local-only --json --refresh-stdin` accepts an owned stdin
pipe that only the watch reads. Each ASCII newline requests a complete snapshot
from the same watch and its in-memory attribution. The watch coalesces pending
requests and serializes them with scheduled ticks. Other bytes are ignored.
The stream keeps the same schema. On pipe EOF the watch handles a pending refresh
and exits. Without the flag, the watch leaves stdin alone. Across watch modes, consumers
can set `KAE_QUOTA_REFRESH_PROJECTION=1` to receive `refresh_projection: true`
on complete snapshots requested through stdin. Scheduled snapshots and
consumers without the opt-in omit the field.

`kae quota watch --include-local-usage --json --refresh-stdin` uses the same
pipe for read-only refreshes by default. A refresh reads
the current inventory and local/cache view with the watch's shared-file
attribution. Both scheduled and requested snapshots keep an already observed
Codex record on its previous account across unrelated appends, under the same
record comparison as `--local-only`. The watch retains the assignment in
memory. After a shared Codex switch, the
[macOS overview can pass it to its replacement child](../desktop/DESIGN.md#operation-navigation-and-feedback)
through an app-owned local connection. A retained sampled row keeps its original response time and
includes `sampled_snapshot_at`, the time of the complete scheduled snapshot that
supplied it. The envelope's `observed_at` is the refresh time. Retention requires
the same capture generation and request scope, an unexpired window and compatible
reset evidence. A read-only refresh adds no provider request or history sample
and leaves the cache and history files untouched. Rows without a retained sample
show the local/cache state. Scheduled ticks report their provider request outcomes.
When a refresh row's reading is equivalent to the row of the last complete
scheduled snapshot, for the same registration, selection, credential and
re-login deadline and while that snapshot is under ten minutes old, the
refresh carries that row's `unavailable_reason`
`saved_credential_unreadable` or `live_file_status` `file_login_unverified`
(with that row's `saved_access_token_expired`),
its `state` and `sampled_snapshot_at`, so a consumer does not compare
the two snapshots itself. The comparison uses `quota_generation`, which this
watch reports on every row with `KAE_QUOTA_OVERVIEW_HISTORY=1`, except in a
snapshot after a clock reversal; a refresh row without a generation carries
nothing.
For the Codex file trial, revalidate only when the selected isolated account has
an eligible numeric forecast from a retained live-file response. Use the existing
state lock and retain the same response and snapshot times only on a matching
request scope. The refresh omits the scheduled success marker.
Observed account or request-scope changes, including a missing credential or
header, invalidate the corresponding in-memory forecast evidence and history seed.

`KAE_QUOTA_REFRESH_GAPS=1` lets this provider-enabled watch service missing or
stale readings on a stdin refresh. It first reads the local/cache view, then
tries eligible saved-login or normal overview file routes after the cache
freshness and per-account cooldown checks. An elapsed Codex window, a Codex
rollout without an event timestamp, or a Claude local record missing either
standard window can qualify. Codex can report just a weekly limit. An accepted
response keeps its actual observation time and can add a history sample.
Explicit file trials keep their documented refresh rules. `--local-only`
remains read-only.

`KAE_QUOTA_SELECTED_CODEX_FILE=1` lets the normal macOS overview watch use
the verified shared or global-isolated Codex file after its captured access
token has expired. Both a due scheduled tick and an eligible stdin refresh can
use this source. It checks the current selection, user and workspace under the
same file rules. Other accounts remain eligible through their saved logins.

`KAE_QUOTA_MANAGED_CODEX_FILE=1` allows the provider-enabled overview watch to
try an inactive Codex account's dedicated shared-config file store when the
saved access token has expired. It uses the same triggers, local identity
checks and cooldown as the selected file route. The source requires a verified
account store and file configuration. With the existing opt-ins, a successful
response can supply `file_login_sampled` and a forecast sample. With
`KAE_QUOTA_LIVE_FILE_STATUS=1`, a completed check that cannot verify the
eligible selected or dedicated file reports
`live_file_status: "file_login_unverified"` with `state: "unavailable"`.
This state can accompany previously verified quota windows and their original
time. The native Overview requests this diagnostic. Cache-only projections
leave these stores unopened. See [Quota collection](SECURITY.md#quota-collection).

The collector compares the actual GET endpoint, Authorization value and, for
Codex, account header in memory. A missing credential/header, changed request
scope or disappeared account discards the corresponding live buffer. A renamed
account starts a new buffer. An HTTP `401` clears the account's forecast buffer
and disables its history seed. A `401`, a scheduled saved-credential check
with no usable request scope, or a same-capture scope change on a scheduled tick
removes the restart forecast marker from its prior samples. The
usage history remains readable and new successful responses can supply a new
series. A failed history write stops the watch with a storage error. Matching request
fields establish only request-scope continuity. They cannot establish owner
identity or detect a replacement between ticks with the same label and request
bytes. History stores the
snapshot capture time as `account_generation` for continuity checks. See
[DATA-MODEL.md](DATA-MODEL.md#quota-history) for the stored fields. Request
values, hashes and provider identity claims stay out of history and reports.

### Watch stream

Human output is a timestamped stream of usage and conditional forecast states.
The usage line puts each matching forecast beside its window's usage, including
the reason when a numerical estimate is unavailable. The countdown is relative
to the printed snapshot time. If a numerical estimate expires while the
snapshot is being assembled, the line shows that it is waiting for a new reading.
A reached window's future reset appears once, with remaining time and local
date, weekday, time and UTC offset. This reset format also applies to
`--local-only` and saved baseline readings. Forecasts that lack a matching
displayed window remain labelled by window below it.
For provider state `unavailable`, a snapshot with usage has a human heading
that identifies a local reading or a saved reading. A `request_failed` heading
keeps the failure or authentication rejection and identifies any local or saved
reading shown below it.
An authentication rejection also identifies any retained reading when the
heading reports a change in credentials.
For Claude, a saved access-token expiry reason appears in the heading while
either standard window is missing or its reading is stale. Existing readings
remain visible according to the same retention rules.
If the usage cache cannot be read, the human watch output explains why
scheduled requests are paused. The collector checks the cache again on its
next scheduled tick.
When saved-login freshness is available, the account heading shows `snapshot auth`
using the listing freshness formatter (§ Credential freshness in listings), timed
from the snapshot. This classification describes the saved login and also appears
alongside usage failure or cache replay.
`--json` emits NDJSON: one complete snapshot object per tick, on one line. This
example is formatted for reading; the actual event is compact:

<!-- schema: #/$defs/quota_watch_snapshot -->
```json
{
  "schema_version": 1,
  "event": "snapshot",
  "observed_at": "2026-06-11T01:20:00Z",
  "selection_state": "known",
  "global_isolated": [],
  "global_selection": [{"tool": "claude", "mode": "shared", "account": "main"}],
  "claude_plaintext_fallback": [],
  "accounts": [{
    "tool": "claude", "account": "main", "active": true, "state": "sampled",
    "relogin_warning_store": "saved_credential",
    "usage": {
      "source": "cache", "observed_at": "2026-06-11T01:20:00Z",
      "observation": {"delivery": "remote_response", "time_basis": "client_response", "at": "2026-06-11T01:20:00Z"},
      "windows": [{"id": "five_hour", "minutes": 300, "used_percent": 30, "resets_at": "2026-06-11T06:00:00Z"}]
    },
    "forecasts": [{"id": "five_hour", "minutes": 300, "state": "numeric", "basis": "client_response", "seconds_to_limit": 4200, "resets_at": "2026-06-11T06:00:00Z"}]
  }]
}
```

Accounts keep canonical tool/name order; windows keep listing order. `accounts`
and each `forecasts` are arrays, including `[]` when empty. `usage` is omitted
without a reading; otherwise it uses the listing usage object, including its
legacy `observed_at` meaning and its
[freshness deadlines](#quota-freshness-deadlines). The event's `observed_at` is the client snapshot
time. New sample times are `usage.observation.at`, UTC RFC3339Nano response
completion times, not provider measurement timestamps. A replay has
`cache_replay`/`unknown` and no `at`, even if another invocation fetched it.

Account `state` is `sampled`, `cache_replay`, `cooldown`, `unavailable`,
`request_failed`, `credential_changed` or `clock_reversed`. It describes this
collector's outcome, not authentication health or upstream availability in
general. `sampled` means a successful client response; it does not guarantee a
new internal provider measurement. `credential_changed` can accompany a new
first sample or a cache replay, with the previous buffer discarded. After a
proven Claude re-login the series is held until the first accepted response,
and a response that extends it stays `sampled` (§ Conditional forecasts).
Human output describes the change without claiming that the forecast restarted.
When a quota request returns HTTP 401 and no verified SDK reading replaces it,
the account also has optional `request_authentication: "rejected"`.
The saved credential's offline freshness classification stays as recorded.
The optional retry uses the selected managed Claude login and lets Claude
Code renew that login. The watch never starts re-login or switches accounts.
When the saved rejection remains, it takes precedence over an SDK failure
reason. The authentication field is independent of `state`, which may remain
`credential_changed` when the request scope changed.

A completed scheduled watch snapshot explains each provider outcome that
obtained no new reading with `unavailable_reason`, in JSON and text alike.
The human watch shows a short phrase for the same reason. Baselines and stdin
refreshes omit the reasons, except the carried saved-credential diagnosis
described above and `saved_access_token_expired`, which a provider gap
refresh can also report. Reasons are stream-only and add no history sample. Rows keep
their prior readings under the usual retention rules.

On a row with state `unavailable`:

| Reason | Meaning |
|---|---|
| `saved_access_token_expired` | The read of the saved Claude or Codex credential confirmed at request admission that its access token had expired, so no authenticated quota request could be sent. On a Codex file-trial row, `live_file_status` can add why the file login was not used. |
| `saved_credential_unreadable` | Reading the current registration's saved credential failed, or the secret store could not be opened, before a quota request. It carries `quota_generation` to bind it to the registration. |
| `saved_credential_missing` | The registration has no saved credential to form a quota request. |
| `saved_credential_unusable` | The saved credential was read but formed no quota request, and expiry was not established. |
| `capture_unverified` | The registration's own credential could not be confirmed: its capture could not be confirmed under the capture lock (for example because it changed during the tick), its saved read failed before that confirmation, or it names a credential that is not its own. |
| `usage_cache_unreadable` | The usage cache could not be read, so scheduled requests are paused until the next tick. |
| `quota_source_unsupported` | kae has no provider quota request for this tool. |
| `no_quota_windows` | Claude answered the quota request without any quota window. |
| `claude_store_disabled` | On macOS, `KAE_QUOTA_CLAUDE_STORE=0` turned the managed-store source off. |
| `claude_store_login_unavailable` | No verified managed login belongs to this registration, including when the selection names no login or another account. |
| `claude_store_read_busy` | An earlier managed-store read still holds this account's read lease. |
| `claude_store_login_busy` | Re-login or restore holds this account's managed-login lease. |
| `claude_store_owner_mismatch` | The selected managed login no longer names this registration's owner. |
| `claude_store_keychain_unverified` | The worker could not verify the selected login Keychain item. |
| `claude_store_client_unavailable` | The Claude Code executable could not be found or verified, or its version is unsupported. |
| `claude_store_client_timeout` | The Claude Code version check did not answer in time. |
| `claude_store_deferred` | Earlier accounts used this tick's managed-store time budget; the next tick starts with another account. |
| `claude_store_not_started` | The managed-store read failed before the client started for another reason. |

The `claude_store_*` reasons above leave the cooldown untouched, because no
SDK exchange started. A row has one reason, the first that applies:

1. A managed-store reason for a read that could not start.
2. `saved_credential_unreadable`.
3. `capture_unverified`.
4. `claude_store_disabled`, `claude_store_login_unavailable` or a
   `claude_store_not_started` found before any read began. It outranks an
   expired saved access token, because the managed store was that row's way
   to read quota without the saved token.
5. `saved_access_token_expired`.
6. `saved_credential_missing` or `saved_credential_unusable`.

A provider gap refresh omits `claude_store_*` reasons, so it still reports
`saved_access_token_expired` when its own saved read found the expiry.

After HTTP 401 the row reports `request_authentication` instead of a
managed-store reason.

On a row with state `request_failed` from the managed-store SDK read:

| Reason | Meaning |
|---|---|
| `claude_store_credential_fallback` | The worker found an entry at a temporary credential path. The report omits file contents and paths. |
| `claude_store_revision_changed` | The same selected login's Keychain revision changed during the read. |
| `claude_store_worker_wait_ended` | The read stopped waiting at its time budget after the detached SDK worker had started. The worker keeps its own leases and may finish separately, but its only output is a receipt to the caller that stopped waiting, so kae records no quota from it. The reason claims neither a running worker nor a renewal. No further request is sent for the account in that tick. |

A canceled watch emits no row. The former opt-in variables
`KAE_QUOTA_SAVED_CREDENTIAL_REASON`, `KAE_QUOTA_CLAUDE_STORE_REASON`,
`KAE_QUOTA_CLAUDE_REVISION_REASON` and `KAE_QUOTA_CLAUDE_WORKER_REASON` are
still accepted and have no effect. A strict consumer that predates these
reasons must be updated together with the CLI.

`selection_state` is `known` when the tick loads recorded state successfully;
a missing `state.json` uses the existing known-empty default.
Account `active` then describes the shared active selection, and
`global_isolated` uses status's `{tool, account, home}` shape for global isolated
selections. Known none is `[]`. Known-selection snapshots also include
`global_selection`. Complete snapshots include each row's
`relogin_warning_store` and, for Claude, `relogin_command`. These fields follow `kae ls account --json`.
A known-selection snapshot also carries each row's `user_settings_reference` as
`kae ls account --json` does.
A state read or parse failure yields `selection_state: "unknown"` and omits the
selection fields, each row's `active` flag and warning target.
Every snapshot carries `claude_plaintext_fallback` as `kae ls account --json`
does, checked again for each snapshot. Selection metadata, identities and credential-health
classifications are not saved in quota history.

A terminal error uses the standard error-report fields (`schema_version`, `ok`,
`error_code`, `message`) as one compact JSON line, without `event`, followed by a
nonzero exit. A consumer must accept that object as well as snapshot events.
A consumer that restarts the watch can treat `usage`, `invalid_config` and
`unsupported` (§ Exit Codes) as not cleared by another run.
SIGINT/SIGTERM cancellation exits normally and does not emit a partial tick.
A failed restart-marker revocation is still reported as a terminal error.

Saved-credential metadata is independent of account `state` and usage success.
Optional `credential` (`ok`, `expiring` or `stale`) and `relogin_by` (RFC3339)
use the existing offline classifier (§ Credential freshness in listings) on
captured credentials read during this tick. Missing fields retain that section's
unknown meaning; they are not healthy-login assertions. A known classification
can have no deadline. This is the saved snapshot kae would apply, not a check of
the live store or a running session. It does not refresh credentials or add a
provider request. `credential`, `relogin_by` and `request_authentication` are
stream-only and are not saved in history. Strict consumers must support these
optional fields, including `shared_config_login_at`, before adopting this producer; use a compatible native build or
update CLI and native together. A consumer that ignores unknown fields may omit
`request_authentication`, `unavailable_reason` and their details; a strict older consumer may
reject the snapshot.

`KAE_QUOTA_MANAGED_LOGIN=1` opts `quota watch --include-local-usage --json`
into the optional Codex-only `managed_login` field on completed scheduled reports.
`signed_in` identifies a matching login in the account's initialized
kae-managed shared-config App Server. `login_required` requires an explicit
signed-out response from that verified route. Omission means unverified.
This field is independent of saved expiry and quota request rejection. It is
never persisted or reported by `--local-only`. See [SECURITY.md](SECURITY.md)
§ Quota collection.

`KAE_QUOTA_MANAGED_CODEX_SERVER=1` enables existing verified App Server quota
reads in a regular `quota watch --include-local-usage --json`. The native app
uses this route for `terminal-local` servers when Codex automatic login
maintenance is enabled. It can replace an older cache for the same registered account
with `usage.source: "app_server"` and the original client receipt time. It
tries the verified server first when the account is due for collection. If
that route cannot begin a quota request, eligible saved-login or file routes
can still run in the same pass. Listings and watch leave time for later
accounts within the shared server-probe deadline. An App Server request
consumes the account's cooldown. A failed response reports `request_failed`
with any usable previous data. Each accepted response records one forecast
sample per window open at its client receipt time. The App Server series is
separate from saved-login and file GETs, so neither route resets, extends or
seeds the other. The snapshot forecasts only the windows still open when it
completes. The past-window option can retain elapsed windows for display. Replays, failed or
clock-reversed exchanges and later projections of the same response add no
sample. A clock rollback found before the history write drops that tick's App
Server samples and forecasts. A later projection, including a stdin refresh,
can retain forecasts while the response is fresh and its windows are open.
A failed retry or a clock rollback suppresses those forecasts.
Regular `quota watch --include-local-usage` and account listings replay those
windows for the same capture. Ordinary listings can also query an eligible
App Server under [the listing rules](#subscription-windows-in-listings).
Cached listings and local-only quota views replay the receipt without opening
the server. After
ten minutes, usable windows remain visible as stale until reset or the
seven-day receipt limit. A replay uses `cache_replay` with the original receipt
time in `observed_at`. Account listing JSON includes the original UTC
RFC3339Nano receipt time in `usage.observation.app_server_received_at`.
Watch JSON includes the field when a consumer sets `KAE_QUOTA_APP_SERVER_RECEIPT=1`,
as the menu-bar app does. The source stays `cache` and the observation has no
`at`. The receipt adds no current login evidence and leaves the watch's
acquisition cadence independent of the displayed fallback.

On macOS, ordinary listings and provider-enabled `quota watch` can read a
canonical Claude registration through its selected managed login store when
the saved credential yields no request or its request returns HTTP 401.
After a verified reading, the watch continues through that store while the
registration and store selection match. Forecasts start a new series when
the request source changes. Managed SDK observations remain in display history
after a restart. A new watch builds its forecast from the next verified SDK
responses. The same rule applies to selected,
unselected and newly registered accounts. Set `KAE_QUOTA_CLAUDE_STORE=0`
to skip this source. Request-free listings and local-only watch still use
saved and local observations. The client and the login checks around it get an
environment kae builds, so a `CLAUDE_SECURESTORAGE_CONFIG_DIR` that kae inherits
from an ordinary Claude, the reference kae wrote into the real user settings or
the value that reference replaced
([ADAPTERS.md](ADAPTERS.md#user-settings-reference) § User settings reference),
does not stop this source while no `CLAUDE_CONFIG_DIR` is set, as when the
menu-bar app is opened from a Claude terminal. Any other value, and any other
authentication override in kae's environment, still does. This route accepts
Claude Code 2.1.339 or later. The client runs the Agent SDK usage request in a new private
configuration directory, with `CLAUDE_SECURESTORAGE_CONFIG_DIR` naming the
store. Kae accepts the windows only when the profile written there during the
read names the registration's user and organization, and the store's Keychain
item has the same revision before the client starts and after it exits. The
read shares the account's managed-login lease with a running managed client and
skips an account during re-login or restore. A separate kae worker process
supervises the client and keeps both leases, so a CLI or app that returns at its
deadline or exits does not end the client. A later refresh skips the store while
the worker holds its read lease. After the quota reply, the worker keeps the
client's input open while the client or an unattributed process holds the store's
renewal lock. It waits for the observed renewal before closing input or
stopping the client. A renewal lock or its
owner record still in the store after the worker finishes supervising the group
discards the reading. A matching reading is
recorded like a saved-credential response for that capture, including its
receipt time and forecast sample. The official client can renew the login.
When the selected login's Keychain revision changes during a read, the
collector keeps the previous reading at its original time. The next eligible
collection checks the new revision. The watch reports the change with the
reason described under [Watch stream](#watch-stream). A failed SDK exchange
consumes the cooldown, reports `request_failed` and also keeps previous
readings. If the SDK exchange cannot start and no saved request was sent,
the watch reports `unavailable` with a `claude_store_*` reason and leaves the
cooldown untouched. An
unsuccessful retry after HTTP 401 keeps the saved request's failure and
cooldown. The worker uses a private home with a link to
the verified login Keychain so the managed client can read its selected item
while the normal Claude home keeps its own files. See
[Quota collection](SECURITY.md#quota-collection).

### Watch launch candidates

Set `KAE_QUOTA_LAUNCH_CANDIDATES=1` (or `2`, below) on the regular
`kae quota watch --include-local-usage --json` stream to receive an optional
`launch_candidates` object on complete snapshots, including stdin refreshes.
Baseline snapshots, other watch modes and evaluations affected by a clock
rollback omit it. This schema-version-1 projection uses the watch inventory
and quota evidence already read for the snapshot. It adds no provider request
or credential read. For a `managed_login` row it checks the selected managed
login's deadline observation (§ kae quota Semantics) when the snapshot has not
already checked it; that check reads only local metadata of the login. Each
scheduled tick checks again. A gaps-only tick or a refresh reuses a check
verified since the last scheduled tick while the stored observation and its
binding are unchanged, and checks again when either changes. A Keychain
revision that changes without a new observation keeps the earlier dated
deadline until the next scheduled tick.

- `evaluated_at` is the UTC time when the watch evaluates advice. `tools` is an
  array in canonical tool order for Claude and Codex registrations.
- Each tool entry contains `tool`, the pick `status`, optional `recheck_at` and
  `recheck_timing`, and `accounts` in account-name order. Ranking, reasons and
  recheck times follow `kae quota pick --explain`.
- Each account entry contains `account`, `eligible`, `reason`, `source`, and the
  evaluated `windows` in the pick's window format. `quota_generation` is present
  when the capture date is known and at or before the snapshot time. It includes `observed_at` when the observation or record
  is dated, and the applicable pick details `required_windows`,
  `limiting_window`, `recheck_at`, `min_remaining_percent` and
  `permission_observed_at`. An eligible
  account includes `valid_until`. Expire the affirmative decision at that
  timestamp, which is the earliest of the observation freshness boundary, its
  known required window resets and any known re-login deadline of the
  deciding store (§ kae quota Semantics). Timestamps are
  UTC RFC3339Nano. The corresponding snapshot account carries the same
  `quota_generation` when known. Consumers match the account and capture
  generation before using its advice.
- An account entry carries neither `credits` nor `stop_kind` (§ kae quota
  Semantics). A reader that needs them reads `kae quota list` or
  `kae quota pick --explain`.

The evidence can differ from the displayed reading or a separate read-only
pick. A live watch can evaluate an accepted new response at its response time.
Both paths use the primary observation, including generation-checked stored
provider observations when eligible. Previous periods, secondary display
readings and retained forecast rows supply no new eligibility evidence. A
watch keeps an unrecovered HTTP 401 as an account blocker across refreshes
and cooldowns in the same registration and request scope. Fresh accepted
quota evidence or a verified change of registration or request scope clears
this blocker. The `selected` reason identifies the advisory default. All accounts with
`eligible: true` remain available for the caller's own policy.

With `KAE_QUOTA_LAUNCH_CANDIDATES=2` each Claude account entry also carries
`account_choice` (§ kae use Semantics, **Stop counts beside switch candidates**).
It is a separate value because a reader that asked for `1` may refuse an entry
with a field it does not know. Each complete snapshot, including a stdin refresh,
counts again: the session registry, and when a conversation is open also the
process list, the owner lines of each open conversation (at most 2 MiB of each),
the approvals, and the saved identity of each Claude account from the secret
store. It makes no provider request and reads no credential. With four open
conversations of 5 MB and four accounts, one count took 22 ms, and 102 ms with
the most kae reads, 32 (2026-12-17, with an in-memory secret store: a Keychain
read per account adds to it).

### Watch plaintext moves

Set `KAE_QUOTA_CLAUDE_PLAINTEXT_MOVE=1` on the regular
`kae quota watch --include-local-usage --json` stream to move each plaintext
Claude credential that is no longer in use into a preservation record at every
scheduled tick, under the conditions of a launch (§ kae run Semantics). The
menu-bar app sets it. The tick moves after it has collected the rest of its
complete snapshot and leaves a moved file out of that snapshot's
`claude_plaintext_fallback`. A tick that fails or is stopped before then moves
nothing. Only when a file is due, or a renamed file of an interrupted move is
present, does the tick check that its own session can use the login Keychain
(`security show-keychain-info`, bounded to one second), and only after that
check does it delete such a renamed file. A watch started from ssh or mosh
therefore moves and deletes nothing, and a cached answer never leads to a move.
A watch stopped while it moves can exit before it prints the snapshot; the
record stays in `kae preservation list`. Baseline snapshots, stdin refreshes,
other watch modes and human output do not move.

The complete snapshot of a tick that decided about a file carries
`claude_plaintext_moves`, one entry per file. Each entry has `path`, an absolute
path, and `outcome`. `preservation_id` names the record that holds a copy, and
`accounts` lists registered account names, when they apply.

| `outcome` | Meaning |
|---|---|
| `moved` | the file is gone; `kae preservation restore <preservation_id>` puts it back |
| `kept_newer` | the file holds a login of `accounts` newer than kae's snapshot and stays |
| `changed` | the file changed during the move and stays; the record keeps the copy kae read |
| `renewing` | Claude started renewing the file during the move; it stays; the record keeps the copy kae read |
| `failed` | kae could not move the file; it stays |
| `leftover_kept` | `path` is a renamed file an interrupted move left whose bytes do not match its record |

A file that a condition left in place, such as one still in use, has no entry.
`kept_newer` repeats while kae remembers that decision
([DATA-MODEL.md](DATA-MODEL.md) § State, `claude_plaintext_kept`). The move
needs no ordinary-observation consent
([SECURITY.md](SECURITY.md) § Unattended Keychain reads).

### Conditional forecasts

`KAE_QUOTA_FORECAST_TREND=1` opts a `quota watch --include-local-usage --json`
consumer into an optional `trend` array on each forecast. It contains the newest
two to twelve observations from the current continuous window in chronological
order. Each point contains `observed_at` (client response time, UTC RFC3339Nano)
and `used_percent`. The final point matches the displayed response and window.
The series uses a known reset time, excludes earlier points before a decrease,
and is absent from local-only readings and stale or invalid responses. A verified
replay or retained response can keep its original points on a
read-only refresh. The optional projection does not change quota history or the
forecast calculation.

`KAE_QUOTA_OVERVIEW_HISTORY=1` adds `quota_generation` to account rows from
`kae ls account --json` and overview JSON watches. The generation is the
registered capture's RFC 3339 UTC time at full precision. It lets the overview
match consecutive readings of the same registered account, including when
history is empty. Cached-only account reads and overview watches can also
include `quota_history`.
The optional read-only history projection contains at most twelve observations for each
standard quota window in the registered account's current capture generation and the
earlier ones listed in `quota_lineage` ([DATA-MODEL.md](DATA-MODEL.md) § Quota history).
Each entry uses the forecast shape and describes the latest recorded segment.
`latest_resets_at` records the reset from the final `trend` point, when known.
Any estimate is anchored to that point. A Claude segment may span
up to one second across recorded reset deadlines. Use the earliest reported
deadline when estimating. Gaps, rollover and decreases end the segment, as does
a change between Codex GET and App Server responses.
This field is independent from the current reading and its `forecasts`.

The account-scoped period report is `kae quota history --account`
(§ kae quota Semantics). It does not change history, forecasts or the live
trend's twelve-point limit.

Forecasts with projected trend or history can include a `rough` object when
the primary state is `insufficient_history` and the validated trend endpoints
show increasing consumption over at least five minutes, or when the state is
`unstable` only because the adjacent-rate spread exceeds the endpoint pace.
An `unstable` rough estimate uses the estimator's endpoint pace; an invalid
or decreasing percentage has none. The object
is present when the CLI has a rough estimate. `reset_at` alone means reset first. `limit_at` gives the estimated arrival time when it precedes
`reset_at`. The timestamps are UTC RFC3339Nano. The estimate uses the original
last observation and the earliest applicable reset. This object keeps the
primary forecast state and ETA and changes no stored data.

Claude account listings, `kae quota list --tool claude --json` and quota
watches with local usage can include `quota_previous_periods` with the
applicable `quota_generation`. The CLI selects the
latest saved provider observation for each missing standard period in that
capture, from quota history, a cached provider response or a verified
previous period retained alongside that response. An account-owned local
record can supply a still-open sibling period when the saved response covers
only the other period. Each source keeps its original observation time.
If no saved provider observation covers a missing period, an undisputed
account-owned callback omitted from the latest statusline can supply its
elapsed reset. It keeps the original callback time and stays out of live
usage, picks and forecasts.
An explicit elapsed reset in a verified response supersedes older readings
for that window. An elapsed-only response can show a reset even
when current usage is unavailable. Forecast data resumes with the next
verified current observation. A current reading or statusline fallback takes
priority. For an open conflict, the text listing can show a previous provider
reading for the same reset, labeled as previous. JSON supplies the open
conflict for that period. Each previous period has
a `window` and its original UTC
`observed_at`. Show an elapsed reset as a reset state, including when its
deadline had already passed at observation. The previous percentage stays
outside current quota, account picks and forecasts.

An empty array means the CLI reconciled its stored evidence and found no
previous period for the capture. An absent array means the projection is
unavailable. An entry with a missing `resets_at` records a newer measurement
with an unknown reset and can supersede an older reset. The client can retain
a newer callback it already accepted for the same registration.

Account listings, `kae quota list --tool claude --json` and quota watches
with `--include-local-usage` or `--local-only` can also list a period whose
window is current as a Claude cache replay. That entry has
`"supersedes": "cache_replay"`. The CLI selects it only
when the latest saved provider observation for that period in the same capture
is strictly newer than the replay's original provider receipt. It must also have
the same window ID and length and the exact, still-open reset. The replayed window stays
current when it comes from the statusline or a conflict covers it. It also stays
when only a callback or an equal or older observation exists. `usage`, or the
`quota list` row's `windows`, keeps the replay. A bare `kae quota watch`
projects no previous periods and makes no such selection. Text listings, text
watches with local usage and `kae status` always apply this selection and show the
entry as previous instead of the replayed window and its forecast. A text watch
lists each window once in window order, 5h before 7d, whether a current
reading, a conflict, a statusline fallback or a previous period supplies it.
The entry stays out of picks and forecasts. A client ignores an entry whose `supersedes` value it
does not recognize and keeps the replay current.

`internal/usagelimit` supplies the shared estimator. Its input is the current
watch run's successful responses plus an eligible recent chain from quota
history. A live forecast uses historical points after a new successful
provider response confirms the current tool/account snapshot generation, window id/length
and exact reset deadline. No adjacent point gap may exceed 20 minutes. Cache
replays, local usage files and Claude statusline records are not forecast input.
Ordinary watch can display an estimate next to a cache replay when the cached
percentage and reset deadline match that window's last successful response in
the watch. A different percentage or deadline suppresses the previous forecast
for that window.
A successful response that records other windows and omits a window breaks
that window's series, including when restoring history after a restart.
After a Claude capture over an existing registration (the harvest excepted) proven to continue the same account and grant,
a running watch keeps the saved-login GET series it held for the replaced
capture under the same window, exact-deadline and gap rules. The series waits
for the new capture's first accepted saved-login response; a barrier before
it, including HTTP 401, a failed request, a newer reading recorded by another
process or a watch restart, starts a new series. How far a restarted watch and
listing paces follow a carried series is in [DATA-MODEL.md](DATA-MODEL.md)
§ Quota history.
In the Codex live-file trial, a newer remote cache entry also invalidates a
window it omits or reports with a different reset or lower usage.
Unaffected windows keep their series. The newer cache entry contributes no point.
A missing reset, discontinuous deadline, percentage decrease or backward clock
prevents a numeric forecast. Discontinuities discard the previous live series.
Within a Claude five-hour or weekly series, deadlines from this watch's own
successful responses can span at most one second in total. Estimate against the earliest
deadline in the retained points and publish the last response's original
deadline in `resets_at`. Series containing restored points still require exact
deadlines. Other windows require exact deadlines as well. This leaves moving
relative Codex resets continuity-unknown.
When comparing Claude's account-owned local reading to the saved response, a
reset difference of up to one and a half seconds (the statusline reset
tolerance, [PRODUCT.md](PRODUCT.md#early-provider-resets)) leaves live
continuity in place.

The endpoint candidate requires at least three distinct response times spanning
at least twenty minutes. It uses the nearest earlier endpoint at least twenty
minutes before the latest response. The endpoint percentage increase divided
by elapsed time is the pace. A numeric result requires a positive pace, no
negative adjacent change, and an adjacent-rate spread no greater than that
endpoint pace. The spread allows one percentage point of reporting resolution
in each adjacent change: each rate's range spans that change plus or minus one
point over its interval, and the spread is the gap between the highest range
minimum and the lowest range maximum. A slow window reported in whole percent,
such as 83, 83 and 84% ten minutes apart, keeps a numeric result; a burst, stop
or acceleration beyond that resolution and the endpoint pace is `unstable`
with a rough estimate at the endpoint pace (`rough` above). Human quota text
shows that estimate, labeled rough, in place of the `unstable` reason until
its response is fifteen minutes old. A latest
observation fifteen minutes old or older is stale.
These are initial estimation rules, not a prediction-accuracy guarantee; a new
burst, stop or acceleration can change the result immediately.

Each forecast carries `id`, optional `minutes`, `state`, `basis` and
`resets_at`. A zero reset (`0001-01-01T00:00:00Z`) is unknown. `basis` is
`client_response` when the live buffer contains such a point, otherwise
`unknown`. Only `numeric` includes `seconds_to_limit`, rounded up to whole
seconds at estimation time. The rounded ETA must fall strictly before the
earliest applicable reset. Human wording is conditional: "at this pace, about
… until the limit". When `used_percent` is 100, the reached state prioritizes
the reset countdown. A window at 0% without a reset has not started. Its
forecast follows the other rules instead of `missing_reset` and, without
usage, is never `numeric`.

| Forecast state | Meaning |
|----------------|---------|
| `numeric` | Conditional positive-pace estimate reaches the limit before reset |
| `reached` | Latest usable reading is at 100%; no numeric ETA |
| `insufficient_history` | Not enough eligible live points/span, including warmup after restart |
| `flat` | Eligible endpoint usage has no increase |
| `stale` | Latest point is too old, or the projected crossing has passed without a new point |
| `missing_reset` | No usable reset deadline while usage is above 0% |
| `reset_continuity_unknown` | Deadlines are discontinuous or the earliest applicable reset has passed |
| `reset_first` | The applicable reset deadline occurs before or at the projected crossing or the required whole-second ETA |
| `unstable` | Percentage/rate changes are invalid, decreasing or too uneven; too uneven alone keeps a rough estimate |
| `clock_reversed` | Response times repeat or move backward, or the client clock moves backward |

`kae quota history [--json]` reads retained statistics; it does not request usage
or make a forecast by itself. Its schema and retention are in
[DATA-MODEL.md](DATA-MODEL.md) § Quota history. After a restart, only the newest
same-generation, same-source, same-window, same-reset chain with gaps of at most
20 minutes, or its recorded re-login continuation, can seed a forecast, and
only after a new provider response from that source. A Codex App Server chain
seeds only the App Server series. Longer gaps and
resets warm up from new responses. The human summary counts samples excluded
from restart forecasts, including records without an account-generation
marker and Claude records without a verified saved-login GET source.
Invalid or oversize history is rejected with
a safe error; the 16 MiB capacity bound can stop collection before seven days
fill for a sufficiently large account set.

`kae quota history --account <claude|codex>/<account> --json` reports one
registered account's reset periods for account details; Native reads the same
report. It reads the account's registration and quota history only: no saved
login, usage cache or provider request. `--account` is valid only for
`history`, requires `--json`, and takes a tool and a valid account name;
otherwise the command is usage error `64`. An account that is not captured is
`not_found`. The unscoped `quota history --json` keeps its ordinary shape.

The report has `schema_version`, `tool`, `account`, `evaluated_at`,
`quota_generation` and `periods`. `periods` is empty and the generation absent
when the capture time is unknown or in the future. For each standard window
whose newest observation in the registration's capture generations has a known
reset (the current capture and the earlier ones in `quota_lineage`, each up to
the next capture, [DATA-MODEL.md](DATA-MODEL.md) § Quota history), an entry has `id`, `minutes`, `current` and, when observed,
`previous` and `if_previous_period_repeats`. `current` holds every retained
observation of the newest reset period. `previous` holds comparable sources
from the latest earlier period of the same window and generations. Its reset
must be at the current period's start or less than one window length earlier,
unless, for Claude, an early reset interrupted it: then it is earlier than the
current reset and every observation of it precedes the current period's first
observation.
The one-second Claude tolerance applies at the period boundaries. Each period has `resets_at`, `segments` and `truncated: true`
when it keeps only its newest 2048 points. Each segment has `source` (the
route that observed it, such as `managed_sdk` or `app_server`; absent when
the route has no marker) and chronological `points` of `observed_at` and `used_percent`. A
segment ends at a gap of more than twenty minutes, a decrease, a source change,
an observation with another reset (more than one second apart for Claude), or
a response from that source that omitted the window.
An observation of another reset at an included observation's time does not end
a segment. A decrease stays visible as the first point of the next segment. A
repeated observation time keeps the first point. Consumers must not join
segments. How much of the previous period remains depends on history retention.

`if_previous_period_repeats` is a conditional reference, not a forecast or
pick input. Before the current reset, it starts from the newest observation
when it is less than fifteen minutes old, below 100% and made by the current
capture, as `anchor_at` and `anchor_used_percent`. The previous period must have two observations of the
same source in one segment around the same elapsed period time; usage there is
interpolated. Later observed increases of that segment are added to the
anchor, aligned by elapsed time, until the segment ends, the previous period
first reaches 100%, or the current reset. When the sum reaches 100%,
`limit_after` and `limit_by` give the observed interval that contains the
crossing. Otherwise `through_at` and `through_used_percent` give the
projected usage at the last supported point; this does not claim that the
reset comes first. The field is absent when any condition fails. It claims no
calibrated accuracy and changes no forecast or recommendation.

To stop collection, interrupt/terminate watch and wait for it to exit. Then
`kae quota clear --yes [--json]` removes its history file and reports
`{"schema_version":1,"ok":true}`. Without `--yes` or `--dry-run` it is usage error `64`.
Watch and actual deletion share a dedicated nonblocking writer lock; while either
holds it, another watch or deletion fails with `lock_busy`/`4` and a message naming
both. Clearing does not stop a process or clear the existing listing usage cache. A supervising UI must cancel and await its one
watch process before clearing; it must not restart that process during deletion.

`kae quota clear --dry-run [--json]` previews deletion without requiring `--yes`,
including when `--yes` is also given. It does not delete or write data, acquire
the writer lock, read history contents or request usage. It can run while watch
is active; it describes the intended deletion, not whether a later deletion can
acquire the lock. Human output is `Would clear quota history`; JSON is
`{"schema_version":1,"ok":true,"dry_run":true}`. `watch` and `history` reject
`--dry-run` as usage error `64`.

## kae resume Semantics

`kae resume codex` shows the saved Codex conversations of every account and continues the one
that you choose, with the account that Codex in this shell uses. `kae resume codex <account>`
continues it with that account, as `kae run --resume` does, and leaves the global selection
alone.

```text
Codex conversations · ~/code/side-project · current account: main
Search:

  Updated          Started by   Conversation
> 12m ago          main         Fix the login screen
  yesterday 21:40  side         Find out why the tests are slow
  12/20            side         Tidy the README
  10/03            unknown      Update dependencies

↑↓ select · Enter resume with the current account · Ctrl-F continue in a copy · Tab all folders · Esc close
```

- **What it lists.** The conversations of this folder, newest first. Tab switches to those of all
  folders, with a folder column, and back. They are those of the shared history
  ([ADAPTERS.md](ADAPTERS.md) § Codex conversations) that began in a terminal or an editor or app
  and are not archived, for every model provider. `codex resume` leaves out those of other accounts and
  providers. Codex itself supplies the list. With `sessions` in `shared_denylist_extra` of codex,
  conversations that are only in an account's own home are not in it. Those that kae could not
  enter into Codex's list yet are missing until a later run enters them; this command also goes on
  with that.
- **Started by** names a registered account when both the user and the workspace that the
  conversation records are those of its saved login. When the conversation records neither, only one
  of them matches, or no registered account does, it says `unknown`. Two names with one login show as
  the active one.
- **Typing** narrows the list by name and folder. Esc clears what was typed, and with nothing
  typed cancels with exit `130`, as Ctrl-C always does. In a narrow terminal the folder, the
  account and the time give way to the name, in that order.
- **Enter** starts `codex resume <id>` in this terminal, with the home and connection of a
  `codex resume` that you type yourself. With `<account>` it is the launch of
  [`kae run --resume`](#resume-a-conversation-under-another-account). What Codex says, a refusal
  included, stays on the screen, and its exit code is that of kae.
- **Ctrl-F** starts `codex fork <id>` instead: Codex continues in a copy with all turns so far.
  The original stays. Both are in the list then, and what follows is only in the copy, which belongs to
  the account that made it. The copy needs the file of the original, so do not delete that.
- **Another account's conversation.** Codex has a check, off by default in 0.179.0, that refuses to
  resume one. When the conversation's recorded user or workspace differs from the login that would resume
  it, kae asks `codex features list`, with the same home and settings, whether the check is on. If so,
  kae continues in a copy, as Ctrl-F does, and says so first. When kae cannot read the login or
  the answer, it resumes, and a refusal of Codex is shown as it is.
- **Nothing to choose.** When this folder has no conversation but others do, the list says to press
  Tab. Without any, kae says so and exits `0`. When Codex does not give the list, kae says that and
  exits `1`. Without `codex` it exits `5`. A conversation that is gone after you choose it gives `7`. When
  another Codex has it open, Codex says so; when it then fails, and kae did not start a copy, kae
  adds that it has to be closed there.
- **Where it cannot continue.** Where Codex in this shell, or the codex accounts by
  `shared_denylist_extra`, keep their conversations apart, the listed ones do not open there. kae
  then exits `5` before the list, with the command that works. In a shell on the home of an app of
  `kae app` or of a copy of a login it exits `10`, because Codex there cannot renew the login.
- **What it checks before the list for `<account>`.** What the launch would refuse for any
  conversation and what takes no lock: an authentication variable in the environment (`10`),
  settings of the shared home, the account or the project that shared-config does not support and
  a saved login that is no ChatGPT login in a file (`5`). Any other of these refusals has the exit
  code that it has when the launch starts. The rest comes when it starts, such as an
  expired login that nothing can renew.
- **Without a terminal** kae waits for nothing: it exits `64` and names `--json`.

`kae resume claude` does not exist yet and is a usage error; Claude has its own list,
`claude --resume`.

`--json` prints the list of all folders, newest first, and starts nothing. It also works where
kae could not continue a conversation. `account` is the one that a choice would continue with, or
`null` (`unknown` on the screen) when Codex has no login, one that is no ChatGPT login, or one of
no registered account. Only when kae cannot read the login does it take the active account of its own
record. `folder` is the current folder.
`started_account` is `null` where the screen says `unknown`. `name` is the name of the
conversation, or without one its first message, in one line of at most 300 characters. A folder is
the path as it is, except that a `?` is there for each control or format character. No email address and no account ID of
the provider is in the output, and kae keeps none of it: the names and folders go to the
terminal alone.

<!-- schema: #/$defs/resume_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "tool": "codex",
  "account": "main",
  "folder": "<home>/code/side-project",
  "conversations": [
    {
      "id": "12345678-1234-7234-8234-123456789abc",
      "name": "Fix the login screen",
      "folder": "<home>/code/side-project",
      "in_current_folder": true,
      "updated_at": "2026-12-23T02:48:00Z",
      "started_account": "main"
    }
  ]
}
```

## kae sessions Semantics

`kae sessions codex [--source managed_server|herdr] [--json]` selects an
explicit manual observation source. The default `managed_server` source observes
loaded threads in the existing real-home Codex managed server. It does not start a server, resume a thread,
send input, modify settings or read credentials. Apart from the second account
probe below (`account/read` with `refreshToken: false`), it calls no account or
auth API. It ignores inherited `CODEX_HOME` when selecting the server. While a
Codex switch receipt applies, the same manual run also reads turn times and
states and makes that second account probe (§ Session adoption after a switch). `kae sessions claude [--json]` reads
Claude's session registry and recorded statusline sessions without any
connection (§ Claude sessions).
Other tools, `--source` with `claude`, and `--dry-run` are usage
errors before connection. Common `--yes` has no confirmation to bypass and
does not broaden this operation. No ordinary listing, collection tick or native
window opening calls this command. Initialization can cause Codex-side network
access and stored-login reload/refresh; summaries can transiently include content
that the decoder discards. [SECURITY.md](SECURITY.md) § Existing Codex session observation
owns the exact allowlist, ownership checks and resource limits.

Human output names the managed-server scope, observation state/time, thread IDs,
reported runtime states and working directories. Actual login remains unknown.
A loaded thread is not necessarily busy; an empty successful result covers only
this server, not every terminal or desktop agent. Runtime statuses are observed
facts, not a continuous activity monitor. The command does not associate an
account by directory or by the current active-account record.

### Session observation JSON

The report has `schema_version: 1`, `tool: "codex"`, `source: "managed_server"`,
`scope: "real_home_managed"`, nonzero RFC3339Nano `observed_at`,
`actual_auth: "unknown"`, boolean `truncated`, and `sessions` as an array, including
`[]`. `state` is `available`, `partial`, `unavailable` or `unsupported`.
A failed observation is distinct from a successful empty list. Observation states
return exit 0; malformed arguments use normal error reports/exits. Configuration
and recorded account selection do not select or attribute the observed server.

Each row contains `thread_id`, optional supplied `session_id`, `status`,
`active_flags` (an array, including `[]`), and optional valid absolute `cwd`.
Thread IDs identify individual conversations; a session-tree ID can be shared by
several threads and is never synthesized from a thread ID. Status is `idle`,
`active`, `not_loaded`, `system_error` or `unknown`. Active flags are
`waiting_on_approval` and `waiting_on_user_input`; missing/unknown upstream status
is not idle. Failed metadata reads can retain the safely listed thread ID with
unknown status and mark the report partial. Rows are deterministically ordered.

For managed JSON output, a reader can set `KAE_SESSIONS_PARENT_THREAD_ID=1` to
request optional `parent_thread_id` alongside its existing fields. Both endpoint
rows must have validated metadata in the same observation. Omit absent or
invalid links, including links in or leading into a cycle. Existing CLI versions
return the base rows, and base requests continue to use the existing report
shape. The opt-in keeps the same server request sequence.

Pagination, concurrent thread unloads and resource bounds prevent a complete
machine-wide snapshot guarantee. `truncated` marks bounded output/pagination;
it does not mean the omitted sessions are idle. No title, preview, conversation
history, token, account/email/plan, raw error, socket path or session snapshot
is written to a cache or history by this command. The explicit row IDs and cwd
are user-visible metadata, not login evidence. Native consumption is manual and
in-memory; failed refreshes cannot silently make an old reading fresh.

### Claude sessions

`kae sessions claude` lists real-home Claude sessions from two sources: the
session registry Claude Code keeps in the real home's `~/.claude/sessions/`,
and the session records that `kae statusline claude` keeps for the real-home
shared Claude store (§ Claude statusline input). It ignores
`CLAUDE_CONFIG_DIR`. It connects to nothing, starts no process and reads no
credential, so a Native detail may call it when opened. Only for a row whose
adoption is `pending` and whose session runs in the registry does it also make
the reads of the check before a switch (§ Session adoption after a switch). The envelope is the
Codex one with `tool: "claude"`, `source: "statusline"`,
`scope: "real_home_shared"` and `actual_auth: "unknown"`. `source` and
`state` keep describing the statusline records: `state` is `available`
(including no records) or `unavailable` (the record file is unreadable or
invalid).

The envelope's `registry` object describes the registry reading. Its `state`
is `available` (including no running session), `unavailable` (the directory
is missing or unreadable) or `unsupported` (kae cannot match the records'
processes on this platform; only macOS is supported). Its `truncated` is true
when a resource bound cut the reading, and `unreadable_records` appears as true
when the record of a live process could not be read; omitted sessions are not
idle or closed.
A registry record lists a session as running only while its process exists,
belongs to the current user and started in the same second as the record says.
A record left by an exited process, or by an earlier process with the same PID,
lists nothing. A malformed record lists nothing; when its process is running,
`unreadable_records` is true and the rows are not every running session. `kae run` Claude launches
share the real-home registry, so running sessions can include them.
[SECURITY.md](SECURITY.md) § Claude session registry observation owns the files
read, the fields kept and the resource bounds.

Each row has `session_id`. A session running in the registry has a `registry`
object with `status` (`busy`, `idle`, or `unknown` when the record names
neither), `started_at` and an optional valid absolute `cwd`. A row the
statusline bridge recorded has `seen_at`, the latest callback time. A recorded
session that is not running in the registry keeps its row without `registry`;
while the reading is complete, human output marks it as not running. Rows
of running sessions come first, newest `started_at` first, then the other
recorded rows, newest `seen_at` first. A session ID is Claude's conversation
identifier, not login evidence. Rate-window values, session names and
account/email/plan are not printed. Adding `registry` kept `schema_version`
at `1`; only a row without a statusline record omits `seen_at`.

### Session adoption after a switch

An applied Claude or Codex shared switch keeps a private receipt for that tool:
the switch time, the target account and the tool's first evidence
([DATA-MODEL.md](DATA-MODEL.md) § State). A later switch of the tool replaces
it. A receipt applies only while its account is the tool's recorded active
account; after a rollback, login, capture or rename changes that, readers
ignore it. While a receipt applies, `kae sessions claude` and `kae sessions codex` add an
`adoption` object to each row the receipt covers, and a report-level
`adoption` with `account`, `switched_at` and `state`. A row object has
`state`, optional `reason` and optional `evidence_at`, the time of the value
or turn that settled it.

| `state` | Meaning and next action |
|---|---|
| `pending` | The new login is applied and no response of this conversation since the switch is attributed yet. Send the next input. A Keychain store can take tens of seconds to reach Claude. See the note below the table for a conversation held at an account choice. |
| `adopted` | A response that started after the switch was attributed to the new login. |
| `not_adopted` | Codex only: a turn that started after the switch completed under the previous login. Restart the daemon or resume the conversation. A Claude conversation still on the previous login stays `pending`. |
| `unknown` | The evidence cannot tell the logins apart. Check the account the conversation uses. |

A Claude conversation that started as another account and has no persistent
approval for the move (Claude Code 2.1.346 and later) stops at a choice before
it sends, and reads as `pending` too. Such a row adds `reason:
account_choice` when kae can show all of these, with the reads and exclusions
of the check before a switch (§ kae use Semantics, **Open Claude conversations
before a switch**): the session runs in the registry and the switch reaches it,
its conversation started as an account sign-in other than the real home's live
login, and the real home's approvals, in the form kae knows, do not cover that
move. The state stays `pending`, because kae cannot see whether the choice is on
screen or comes at the next send. These conditions do not depend on the windows:
a row that meets them reads `pending` with `account_choice` also when the
windows cannot tell the logins apart (`no_window`, `indistinguishable`), since
a held conversation has not answered under the new login. A row the windows
show `adopted` stays `adopted`. What kae cannot judge adds no reason. The
next action there is to choose in that conversation's own screen; sending
input does not move it. Human output adds the possibility to the row, and the
summary line counts such rows.

`reason` accompanies `unknown`, and `account_choice` (above) a Claude
`pending`: `indistinguishable` (both accounts show the same
reset times), `no_window` (an account has no usable window), `server_replaced`
(another daemon process answered), `login_moved` (the daemon's login changed
between the probes) or `probe_failed` (a probe had no answer). The report
`state` is `not_adopted` when a row is, else `pending` when a row is, else
`unknown` when a row is, else `adopted`; without covered rows it is
`unverified`. It covers the observed rows only, never every terminal.
Rows never name an account, email or plan.

Claude rows cover the up to 32 sessions the bridge saw in the 24 hours before
the switch. A session the registry lists without such a record carries no
`adoption`: kae does not observe whether it moved to the new login.
Windows match by reset time
within two seconds, comparing only the windows both accounts have; percentages
are ignored because they move with use. The
previous login's windows are the session's own last value before the switch.
The new login's windows come from the target account's account-owned statusline
record, ignoring windows that had already reset at the switch. A window the record
disputes (a `statusline_conflict`, § Claude statusline input) still gives its
recorded reset time while it is still open when kae reads: the dispute withholds the
percentage, and the reset came from callbacks attributed to that account. A disputed
window that reset after the switch drops out, and after a rewind the record keeps the
later reset, so a later reset wrongly attributed from another account can leave a
session that answered under the new login `pending`. A session value
first seen after the switch that matches only the new login's windows is
`adopted`. Timer and UI callbacks repeat the last response's value, so a value
matching only the previous windows stays `pending`, as does a value matching
neither. An adopted session stays adopted when the value before it returns. Equal
common windows, or no window both accounts have, give `unknown`. The match never establishes account
identity. Renewing the same account cannot be told apart and stays `unknown`.

Codex rows cover the loaded threads of the observed managed server. The first
probe is the receipt's: the post-switch check of § kae use Semantics step 4.
After a `restarted` outcome its login is taken to be the target login, not
read, because kae does not connect to the daemon it restarted.
The manual run reads up to four recent turns per listed thread with
`thread/turns/list` and `itemsView: "notLoaded"`, keeping only status, start
and completion seconds. It then makes a second account probe on a separate
connection. Both probes and the observation connection must reach the same
process generation, or the row reads `server_replaced`. When both probes report
the new login, a completed turn that started after the switch and the first
probe and completed before the second probe gives `adopted`. Same-second times
do not order. When both report the previous login, such a turn gives
`not_adopted`. Failed, interrupted and running turns leave the row `pending`.
A login that changed between the probes reads `login_moved`. `--no-daemon` clients have no row; a `pending` switch value covers only the
managed daemon's threads.
A `kae run` account server keeps its own selection, so a shared switch records
no receipt for it. Kae does not observe adoption on that server either: a re-login
leaves the same account before and after, so no row could tell `adopted` from
`not_adopted`.

### Herdr current-pane source

`--source herdr` observes only the inherited caller pane of an existing local
Herdr server. It is never an automatic fallback for `managed_server`. Require
`HERDR_ENV=1`, a safe nonempty `HERDR_PANE_ID`, a clean absolute
`HERDR_SOCKET_PATH` addressing a current-UID Unix socket, and a safe nonempty
`CODEX_SESSION_ID` before invoking Herdr. Missing or invalid context returns
`unavailable` with no query. Do not choose a focused pane, enumerate agents or
infer a caller from the desktop. A desktop app without inherited context reports
unavailable for the explicit Herdr source. The managed-source choice remains
independent.

The fixed `herdr pane current --current` query must return `result.type:
"pane_current"`, agent `codex`, and a session reference with `source:
"herdr:codex"`, `agent: "codex"`, `kind: "id"` and `value` exactly matching the
captured expected session ID. A replaced, detached or nonmatching caller returns
`unavailable`, not a fresh empty success. Returned pane IDs can change after a
move and are not compared to the inherited opaque caller ID. Path references are
not opened or converted into IDs. [SECURITY.md](SECURITY.md) § Herdr session observation
owns the subprocess and resource boundaries.

The nine-field envelope retains schema version 1, `tool: "codex"`, observation
state/time, `actual_auth: "unknown"`, `truncated: false` and a `sessions` array.
For this source, `source` is `herdr` and `scope` is `current_caller_pane`. At most
one row contains `session_ref` (the four supplied reference fields above),
`herdr_status`, and optional valid absolute `cwd`. It has no `thread_id`,
Codex runtime `status` or `active_flags`. Preserve Herdr's `idle`, `working`,
`blocked`, `done` and `unknown` tokens; a future status projects only to `unknown`
and marks the observation `partial`. `done` does not prove task completion,
`blocked` does not identify an approval, and `working` is not verified Codex
server activity. Authentication remains unknown. Malformed, unsafe, oversized,
failed or interrupted replies return `unavailable` and `[]`, never raw errors.
Human output identifies the Herdr source and its reported status explicitly.
No title, terminal contents, raw process data or session snapshot is persisted.

## kae companion Semantics

`kae companion` binds companion-tool auth (git/gh/cloud CLIs) to a profile so an
agent and the tools it shells out to act under the same account. The profile
must already exist. Bindings live in `[profiles.<name>.companions]` (edited
through the comment-preserving config editor) and are **delivered per-directory
by `kae pin`** — `kae companion` itself only records them; re-run `kae pin` in a
bound directory to refresh its fragment. The global fragment (`kae use -i`)
carries no companions, since it has no single profile.

- **add**: non-secret knobs (git `email`/`name`/`signingkey`, config-dir paths
  like `KUBECONFIG`) take `KEY=VALUE` and are written inline. A token knob
  (`GH_TOKEN`, `CLOUDFLARE_API_TOKEN`) takes a single bare `KEY`; its value is
  read from stdin, stored in the secret backend, and left as an empty marker in
  config. The two forms cannot be mixed, and a token passed as `KEY=VALUE` is
  refused so secrets never reach argv/shell history.
- **rm**: drops the named knobs, or the whole companion when no `KEY` is given;
  a removed token knob's secret is deleted from the backend.
- **list**: shows knob names with non-secret values inline and token knobs as
  `(secret)`; token values are never printed.
- **show**: for every bound directory (the directories `kae ls --pins` lists), the
  git author and committer and the gh login that take effect there, each with its
  source — `kae` (the companion binding), `other` (anything kae does not write) or
  `unset` — and the value the profile binds when another source overrides it. It
  runs `mise env` and `git config` in each directory, offline, reads no token and
  writes nothing; how it judges, and what it does when mise is missing or a
  config is untrusted, is
  [ADAPTERS-COMPANION.md § Effective identity](ADAPTERS-COMPANION.md#effective-identity-kae-companion-show).
  The human report gives each directory a title line (the directory and its
  profile), then one line each for git and gh with the source word, and a
  `committer:` line under git when the committer's values, sources or the bound
  values it shows differ from the author's. Name and email share one line and one source word when
  they share a source, as on Desktop; `(bound: …)` follows with the parts the
  binding sets that are not in effect. A directory whose kae binding mise does not apply says why on an
  indented line under its title.

`kae doctor` reports companion binding health on the unfiltered report: a bound
token knob with no stored secret (`companion_missing` — the binding would fail
at mise eval) and a bound companion whose CLI is absent from PATH
(`companion_binary` — the binding has no effect). Inside a bound directory that
binds git it also runs the live commit-misidentity guard: it shells out to
`git config` and compares the identity git would actually commit with against the
profile's bound `user.email`/`name`/`signingkey`, flagging a repo-local override
or an inactive binding (`companion_drift`). The
switched/preserved contract per companion is [ADAPTERS-COMPANION.md](ADAPTERS-COMPANION.md).

## Shell completion

`kae completion <bash|zsh|fish>` prints a **dynamic** completion script: instead
of baking a word list at generation time, the script calls the hidden
`kae __complete <kind>` backend at completion time, so candidates always track
the live router, config, and captured state. Word 1 completes commands; the
argument positions complete tools/profiles, and `kae use claude <TAB>` scopes to
claude's accounts (the tool word is passed to `kae __complete accounts <tool>`).
Subcommand groups complete their sub-verbs and arguments too: `kae account
<TAB>` → `rm`/`rename`/`set-identity`, and `kae companion <TAB>` →
`add`/`rm`/`list`/`show`, then a profile, a companion id (`kae __complete companions`),
and that companion's knob names (`kae companion add main git <TAB>` →
`email`/`name`/`signingkey`, via `kae __complete companion-knobs git`).
`kae ls <TAB>` → the target words (`kae __complete ls-targets`); after `-s` or
`-i` only tools, and a tool's accounts only after `-i` (`kae ls -i claude <TAB>`).
`kae open <TAB>` and `kae cd <TAB>` complete the same positions, with the target
words that name places (`kae __complete place-targets`: no `account`).
`kae resume <TAB>` → `codex`, then its accounts.
`kae app <TAB>` → `open`/`list`/`rm`, then for `open` and `rm` a tool and that tool's
accounts.
`kae env <TAB>` → `set`/`unset`/`list`, then — after `set` or `unset` only — a
tool and that tool's accounts, since `env list` takes no arguments and offering
one would suggest a word the command rejects. `kae backup <TAB>` → `list`.
`kae help <TAB>` → the commands.
`kae quota list --account <TAB>` and `kae quota history --account <TAB>`
→ captured Claude and Codex accounts as
`<tool>/<account>` (`kae __complete quota-accounts`).
Positions are computed after excluding flags and the values consumed by the
command's registered valued flags. Thus `kae env --config /p set <TAB>` still
completes tools, and `kae use -i claude <TAB>` completes claude's accounts.
An attached `=` value is excluded too. While a valued flag's argument is being
entered, the scripts do not offer unrelated positional or flag-name candidates.
When the current word starts with `-`, the command's **flag names** are
completed (`kae add --<TAB>` → `--no-login` / `--restore`; `kae run -<TAB>` →
`-s` / `-i` / `--env` / `-P`).

`kae __complete <commands|tools|ls-targets|place-targets|companions|companion-knobs <id>|profiles|accounts [<tool>]|quota-accounts|preservations <restore|rm>|flags <command>|valued-flags <command>>`
is read-only, takes no locks, prints one candidate per line, and is
intentionally hidden from `kae help`. The `flags` kind lists a command's flags from the same
per-command registrars the parser uses. `valued-flags` reads their arity and
returns the accepted dash spellings for the scripts to consume values. Its
line-oriented output is an internal contract consumed by the generated scripts
and the `kae mise init` task `complete` directives — it is not the JSON contract
(`schema_version` is unaffected).

**The printed script defines the kae shell function** (§ kae open and kae cd
Semantics) after the completion, because printing is what the paths that source
it in the current shell use: rc eval and the mise enter hook. A completion file is
the completion alone: `--install`'s completions-dir file, every `--refresh`
rewrite, and `kae completion <shell> --no-function`, which the release archive's
packaged completions are generated with. A shell loads such a file lazily, at the
first completion, so a function in it would appear mid-session.

**bash and zsh are the verified shells.** `kae completion fish` stays available
as a best-effort generator — unit-tested, and parsed by `fish --no-execute` on any
machine that has fish, which the release machine may not — but is not a
release-gated, officially-verified surface.

### Keeping completion current

Because the script is dynamic, new candidates (a
profile, account, companion) appear with no action. Only a **structural** change
— a new command/subcommand `case` or a new `__complete` kind — alters the script
body, and that is refreshed automatically:

- The **mise-hook** registration sources from the binary in the active shell on
  directory entry, so its completion script is always current. The hook uses
  mise's current-shell `shell` + `script` form; a spawned `run` cannot retain the
  function it defines. `kae completion --refresh` also migrates the exact legacy
  current or legacy marker block from the global config into
  `conf.d/kagikae.toml`; foreign or edited blocks are left for manual migration.
- For the **fpath/completions-file** registration, `kae completion --refresh`
  rewrites every already-registered file from the current binary (it never
  creates a new one). The installers run it for you: `mise run install` and
  `scripts/install.sh` refresh after placing the binary, so an upgrade or a local
  rebuild propagates a structural change without a manual re-install.
- `go build` by itself does not (it does not invoke kae); run `kae completion
  --refresh` if you build that way.

For zsh under `compinit -C` (a speed-tuned cache that skips the rescan) the
rewritten file may not load until the compdump is rebuilt; `--refresh` prints the
command (`rm -f "${ZSH_COMPDUMP:-$HOME/.zcompdump}" && autoload -Uz compinit &&
compinit`) when it changed a zsh file. **A guard reaches only what its table names.**
Two test-side guards hold the script from drifting, keyed differently on purpose: a
`subcommandVerbs` parity test over each group's sub-verbs, and `positionalCommands`, a
classification of **every** command as taking a positional or not, which requires each
one that does to have a branch that offers candidates in all three shells. Neither
closes the class on its own, and neither sees a command dropped from both the command
list and that classification ([ROADMAP.md](ROADMAP.md) § Command-system expansion).
Both live in `internal/cmd/completion_install_test.go` and are together
normative for what each does and does not see — including why the gap is not closed by
dispatching each command from a test, and what deleting an entry from `subcommandVerbs`
silently takes with it. Read them before weakening either.

**What a new command or subcommand has to touch, in the same commit.** The `case` in
all three scripts in `internal/cmd/completion.go`; any new `kae __complete` kind in
`internal/cmd/complete.go`; the parity guard `subcommandVerbs` (its sub-verbs) and the
classification `positionalCommands` (whether it takes a positional at all); plus
`completionCommands` and `printHelp`, neither of which any guard checks against the
router. `kae <cmd> <TAB>` must never be a dead end.

**Adding a shell reaches much further than the scripts**, and no guard checks any of it
against `completionScript` — so find the copies rather than trust a list of them:
`grep -rn fish internal/`. Two kinds fail *silently* rather than loudly, which is why
the grep is worth running: the installer's `--refresh` walk
(`completion_install.go`), or the new shell's registered file is never rewritten again;
and the per-shell loops and table rows in the tests, which leave every guard here blind
to it.

kae's own completion is **binary-scoped**, so it is registered globally, never
per-directory (a per-directory registration would make `kae <TAB>` blink in and
out by directory). Three registration paths, non-mise first:

1. **rc eval** — add `eval "$(kae completion zsh)"` (bash/zsh) or
   `kae completion fish | source` to your shell rc. No files written; this also
   defines the kae shell function that `kae cd` needs.
2. **completion file** — write the script to the shell's standard completions
   dir (bash-completion and fish auto-load it). For zsh, `--install` prefers an
   existing user completions dir already on `fpath` (`~/.config/zsh/completions`,
   `~/.zsh/completions`, `~/.zfunc`), so the file auto-loads in a new shell; if
   none exists it falls back to `$XDG_DATA_HOME/zsh/site-functions` and prints
   the `fpath=(…)` line to add. `kae completion <shell> --install` does this for
   you (the default).
3. **`kae completion <shell> --install`** — interactive: it detects whether mise
   is active, then offers (1) the completions-dir file [default], (2) a global
   mise `[hooks.enter]` that sources the script (opt-in), or (3) print-only. The
   install is idempotent and **never** mutates the global mise config unless you
   pick option 2. The file (1) holds the completion alone; the mise hook (2) and
   print-only (3) carry the kae shell function too. Completion lives in the kae-owned `conf.d/kagikae.toml`,
   alongside global isolated settings; unrelated hooks in global config coexist.
   A customized kae marker block requires manual migration. The owned hook
   names the selected shell and runs its `script` in that current shell; this is
   what makes the registered completion function survive the hook.

The mise enter-hook path is an opt-in convenience, not the primary route: mise
hooks are experimental and need `mise activate`, a trusted config, and
`mise settings experimental=true`. Distinct from §"kae pin and mise init": that
project-scoped task-argument completion lives in the project's `.mise.toml`;
this is kae's own global shell completion.

**zsh: installed but completion does not appear.** zsh caches its completion
index in a *compdump*; a newly added `_kae` is not loaded until that cache is
rebuilt (frameworks that run `compinit -C` skip the rescan). The on-fpath
`--install` note says so; the fix is to remove the compdump and re-run
`compinit`, then open a new shell:

```bash
rm -f "${ZSH_COMPDUMP:-$HOME/.zcompdump}" && autoload -Uz compinit && compinit
```

## Did-you-mean hints

When an unknown command, tool, or profile is close to a real one, the usage
error names the single nearest match — `kae uze` → "did you mean `use`?",
`kae add clade` → "did you mean `claude`?", `kae use mian` → "did you mean
`main`?". The hint is **suggestion-only**: the command still fails with its
original exit code (`64`/`usage` for a command or tool, `7`/`not_found` for a
profile) and the JSON contract is unchanged; only the human-facing message gains
the hint.

The candidate lists are exactly the ones `kae __complete commands|tools|profiles`
returns (commands include the one-letter aliases `u`/`p`/`s`/`d`/`r`), so a
suggestion never drifts from the real surface. To avoid noise a hint appears only
when the best edit distance is both `<= 2` and `<= len(input)/3 + 1`; a tie for
the best distance, an exact match, or a wildly different token (`kae zzzzz`)
appends nothing. Account names and flags are not suggested, and only one
best-match candidate is named (no multi-candidate list). An account name kae has not
registered gets the command that lists the registered ones, `kae accounts`, instead.
Only an account whose record kae still has (its directory, or `state.json` naming it
active or isolated) and whose snapshot is gone gets the re-capture steps of
[Recovery guidance](#recovery-guidance): under a mistyped name they would save the
current login as another account.

Two other usage mistakes get the command that works, with the same exit codes.

- A lone name that is no profile but is a tool (or a unique prefix of one) or a
  captured account name (`kae use main`, `kae use claude`) is read as a profile,
  so the `7`/`not_found` error also names the one-tool form for the command that
  failed, keeping the mode flags the user typed (`kae use -i main` names
  `kae use -i claude main`): `kae use <tool> <account>`,
  `kae run <tool> <account>`. For `pin` it depends on the directory. Where one is
  bound, `kae pin <tool> <account>` re-binds that tool, whereas pinning a new
  profile there would replace the whole binding. Where none is, create a profile
  with `kae profile set` and pin it.
- An unknown subcommand of `kae account` or `kae profile` that users expect
  (`add`, `new`, `create`, and `list`, `ls` of `kae account`) is named back as
  typed and the real command follows: `kae add <tool> <account>`, `kae accounts`,
  `kae profile set <name> <tool> <account>`.

## Exit Codes

| Code | Token | Meaning |
|------|-------|---------|
| `0` | `ok` | success |
| `1` | `error` | general/runtime error |
| `2` | `invalid_config` | config file unreadable or invalid |
| `3` | `auth_missing` | live auth state not found for the requested tool |
| `4` | `lock_busy` | another kae process holds the per-tool, config, state, or per-directory pin lock; `kae use`, `kae rollback` and `kae run -s` first wait a few seconds for it (§ kae use Semantics) |
| `5` | `unsupported` | platform or tool operation not supported |
| `6` | `cli_missing` | upstream CLI binary not found when required |
| `7` | `not_found` | account / profile / backup not found, or the directory is not bound (`unpin`, `pin <tool> <account>`) |
| `8` | `permission` | file permission or access error |
| `9` | `secret_store` | secret backend unavailable |
| `10` | `unsafe_refused` | an operation was refused as unsafe or could not verify its result: a structure guard failed, a capture found a codex login that mixes two accounts, a codex switch, bind or capture met a live or saved login, or a bound store, with `other_sessions` (§ kae use Semantics), another account's login or a worse copy than an existing snapshot (§ kae add Semantics), the active account changed before a global `kae relogin`, a named Claude relogin could not confirm capture from a directory store, open Claude conversations may stop after a `kae use` or a `kae run --resume` (no `--force`), an account remove/rename would hit the active account (no `--force`) or overwrite an existing one, or `kae app` met a login made inside the app, an open app it would delete, or a codex command typed inside such an app (§ kae app Semantics) |
| `11` | `auth_unchanged` | the login flow left auth unchanged, or the official Claude global sign-in failed and the live credential passed the capture checks. Neither case captures a new snapshot. |
| `12` | `config_conflict` | the expected pin plugin policy revision no longer matches |
| `64` | `usage` | usage / flag error |
| `130` | `cancelled` | a Ctrl-C kept the child of `kae run -s` from starting (§ kae run Semantics), the `kae open`, `kae cd` or `kae relogin` picker was cancelled, or a prepared Codex apply stopped before consumption and update. In text mode, `kae relogin` reports cancellation on stderr. `kae open` and `kae cd` stay silent |

These codes diverge intentionally from the minimal shared standard (`0/1/2/64`)
because agents need to branch on switch failures; the token column appears as
`error_code` in JSON error reports.

`doctor` exits `0` when no error-severity findings exist (warnings allowed)
and `1` when at least one check has `status: "error"`. The specific codes above
are reserved for operations where a single cause fails the command.

A profile-wide `use` (and bare `use` when it applies) applies per-tool
results independently; if any tool fails, the command exits with the first
failing tool's code after attempting rollback of the tools already switched
in the same transaction.

**A tool unsupported as a whole** is the one failure a profile does not carry.
Its adapter declares it so (`WholeToolRefuser`, [ARCHITECTURE.md](ARCHITECTURE.md)
§ Adapter Interface) when no setting of the user can make it switchable:
opencode and agy on every platform while their switching is stopped
([ADAPTERS.md](ADAPTERS.md) § OpenCode, § Antigravity CLI), and cursor off macOS. It is refused with
exit `5` (`unsupported`) when named — `kae use <tool> <account>`,
`kae use -i`, `kae add`, `kae relogin`, `kae run -s <tool> <account>` — and
`kae doctor <tool>` reports it as an `unsupported` check (§ `kae doctor --json`) and no `upstream_version` check: the version and age warnings below say nothing for a tool kae does not switch. When a profile
resolves to it — `kae use <profile>`, bare `kae use`, `kae use --auto`,
`kae run -s <profile>` — kae drops that tool before anything is written, warns
once on stderr (`skipping <tool>, which cannot be switched here`, naming
`kae profile unset <profile> <tool>` and `[tools.<tool>] enabled = false` as the
ways to silence it; the warning never changes the exit code) and applies the rest; a profile left with no tool
exits `5`. `kae rollback` does the same with a backup that recorded such a
tool: its records are left unwritten and the other tools are restored; a backup
that recorded only such tools exits `5`, and so does a bare `kae rollback` whose
latest backup is one. A tool
that is unsupported only because of a setting (a Codex store such as `ephemeral`,
`KAE_CLAUDE_DRIVER`) stays an error for the whole profile. `kae run --env` and
`kae env` never touch the live credential and are not affected.

## Output Rules

- Human reports go to stdout; usage and runtime errors go to stderr. So do
  warnings: they must survive a piped stdout and `--quiet`, and they are emitted
  before the write they warn about, not after it. One exception: what happens to a
  resident process after the transaction (§ kae use Semantics) can only be known
  once it has happened, so kae gives the advance notice before the write and the
  outcome after it — a restart's result, a declined or timed-out app quit — once
  that outcome is settled; the success follows the result line (§ kae use Semantics,
  **How the lines read**). Where the account is not known before the write — the
  login flow of `kae add`, which decides it — there is no advance notice: the
  probe and its outcome both follow the flow (§ kae add Semantics).
- JSON mode never emits color, progress, prompts, or localized text (§ Localization), on stdout or stderr.
- The account tables print their default columns unless `--full` (`-f`) adds
  the rest (§ Human Text lists the tables and both column sets). This holds
  whether or not stdout is a terminal and in the stacked layout below; the
  omitted columns are left out before the width is measured. `--json` is
  unchanged by `--full`. The subscription section adds absolute reset times
  (§ Subscription windows in listings), before measuring its width. Place
  tables do not change with `--full`.
- Human tables fit the terminal. When stdout is a terminal narrower than the
  table, each row prints as a block instead: the first two cells as a title line,
  then an indented `Header  value` entry per remaining non-empty cell.
  Subscription blocks can pair their primary windows (§ Subscription windows in
  listings). Managed login estimates and subscription values that need more space use
  continuation lines. Non-TTY output keeps the table layout. Columns align by
  display width.
  With color (not `--no-color`, `NO_COLOR` unset, stdout a terminal), headers and
  row titles are bold, stacked labels and `-` placeholders are dim, and an
  active `*` is green.
- Secret values never appear in any output, log, error message or metadata file;
  artifacts
  are referenced by name and location only.
- Agent-facing arrays encode as `[]`, never `null`.
- All stable reports carry integer `schema_version` (currently `1`).
- The shapes of the JSON reports are owned by one closed JSON Schema; see
  § kae schema Semantics.
- JSON errors: `{"ok": false, "error_code": "<token>", "message": "..."}` on
  stdout with the matching exit code. An error that a Claude re-login clears
  adds `relogin_command` (§ Recovery guidance). The managed re-login refuses a
  Claude account whose capture records no identity, so these errors add
  `recapture` instead for such an account: one that has no identity to compare
  its managed login with, the managed re-login's own refusal, one that finds no
  managed login where kae enrolls them (macOS), and a refused capture of a worse
  copy (§ kae add Semantics) that would name the managed re-login. `recapture` holds `command`, the argument vector
  of the login that captures the account again, and `switch_first: true` when
  the account is active and `command` needs a switch to another account first.
  Without a managed login, the message also names the
  `kae relogin claude <account>` that has to follow, which the next try reports
  as `relogin_command`. An identity kae cannot read now, as while the secret
  backend does not answer or the account's record cannot be read, is not reported as missing: a command that compares
  with it says to run it again first, with reason `login_unverified`; a switch,
  a bind and `kae run -s` add neither field then.
  A reader runs that command and does not compose its own: another login can
  replace the active account's live one. An error of a shared switch (`kae use`
  with a tool, a profile or neither, not `-i`) adds `live_state` when kae knows
  what it left: `unchanged` when it failed before the first write to a current
  login, and `restored` when it had written one and put every one of them back
  from the backup. The field covers the current login of each tool and the
  selection `state.json` records; a backup, a refreshed snapshot and, after
  `restored`, the record of an intended Claude user settings write in
  `state.json` can remain. It is absent when kae cannot tell: the restore failed
  or could not resolve where a tool keeps its login, the Claude user settings
  could not be read for the backup, or the switch itself succeeded and removing
  the global isolated selection failed. A reader treats an absent or unknown
  value as "check with `kae status`".

## Account operation progress

Callers that launch a single `kae use` or `kae relogin` can read progress
from a dedicated pipe. Pass its write end to kae as file descriptor 3 with
`KAE_OPERATION_PROGRESS_FD=3`, then read the pipe while the command runs.
Each byte reports an observed stage for that invocation.

| Byte | Observed stage |
|---|---|
| `0x01` | Waiting for a verified active Codex turn on the shared daemon |
| `0x02` | Initial Codex turn check finished |
| `0x03` | Visible Chrome handoff succeeded and login is awaiting approval |
| `0x04` | The CLI finished waiting on that Chrome login |
| `0x05` | A reviewed global Claude login passed its final checks and the official login is starting |
| `0x06` | That official login returned without a launch failure or cancellation, and kae is checking its result |

`0x05` and `0x06` do not say that Chrome opened, that approval is pending,
or that the login succeeded. A failed official login exit also sends `0x06`.

The command arguments identify the intended account and scope. A caller can
time the Codex wait locally from receipt of `0x01` until `0x02` or the
final result. Keep the operation pending until the normal result arrives.
A progress byte neither confirms a credential write nor establishes session adoption. Keep reading
the command's single final JSON report and exit status for its result. A
command without a usable progress pipe runs normally. No credentials,
approval URL, or browser contents travel over the pipe.

## kae schema Semantics

`kae schema --json` prints the JSON Schema (draft 2020-12) of kae's `--json`
reports: the document embedded in the binary from
`internal/reportschema/kae-1.json`, byte for byte. It reads no config or state
and takes no locks. Without `--json`, or with an argument, it is a usage error.
The output is the schema document itself, not a report; its `$id` ends in
`kae-1.json` for `schema_version` 1.

The schema is the single source of truth for each report's shape: each
report is a `$defs` entry whose `description` names its command. Every struct
object is closed and maps constrain their values: an object with fixed keys sets
`additionalProperties: false`, or composes parts through `allOf` and sets
`unevaluatedProperties: false`, where each branch is an open `$defs` entry used
only as an `allOf` branch or adds `required` keys alone, and a map names its
values' schema in `additionalProperties`, so it accepts any key. Adding a key
updates the schema without changing `schema_version`, so a reader validating
against a copy of the schema must expect an unknown key from a newer kae and
must decode tolerantly. A new value of an enumerated field is added the same
way, without changing `schema_version`, so a reader must accept an enum value it
does not know. Each enumerated field has a named token type in
`internal/constants` whose tokens are exactly the enum. Its typed constants and
the checked conversions `constants.Parse` and `constants.Must` are bound by the
type; an untyped constant or a literal still converts implicitly, so producers
write the type's own constants, a rule review holds rather than the compiler.
Persistent files have no schema ([DATA-MODEL.md](DATA-MODEL.md)).

It covers every JSON report kae prints: the error object, each report this
document describes, each line of `kae quota watch --json` and
`kae relogin --watch --json`, and the internal `kae __install` and
`kae __chrome-profiles` replies. The prose here owns what the schema cannot
say, such as when a field is present and what its values mean. Every JSON
example in this document follows a marker line: `<!-- schema: #/$defs/X -->`
names the entry a test validates the example against, and
`<!-- schema: none, <reason> -->` marks one that is not a kae report.

## JSON Reports

### `kae status --json`

<!-- schema: #/$defs/status_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "pinned": {"profile": "side", "mode": "shared"},
  "active_profile": "main",
  "mode": "auth",
  "global_isolated": [
    {"tool": "claude", "account": "main", "home": "/Users/you/.local/share/kae/isolation/global/claude/main"}
  ],
  "tools": [
    {
      "tool": "claude",
      "enabled": true,
      "account": "main",
      "driver": "claude-keychain-patch",
      "auth_present": true,
      "accounts": ["side", "main"],
      "credential": "expiring",
      "relogin_by": "2026-06-14T01:23:45Z",
      "warnings": []
    }
  ],
  "profiles": [
    {"name": "side", "label": "Side",
     "accounts": {"claude": "side"}, "active": false},
    {"name": "main", "accounts": {"claude": "main"}, "active": true}
  ]
}
```

`account` is `null` when kae has not registered this tool yet.
`active_profile` prefers the recorded profile (state.json) and falls back to
matching the per-tool accounts; it is `null` when neither resolves. `pinned`
is `null` outside bound directories; inside one it reflects the exported
`KAE_PROFILE` and the environment inferred from where the tools' env vars point
(`shared`, `isolated`, `tree`, `sync` for a global isolated home, or `auth`
when only the profile is exported). It is read from the environment the command
runs in, not from the directory's fragment, because that environment is what the
tools started from the same shell use: in a bound directory whose fragment mise has
not applied — mise not activated, or the config not yet trusted with
`mise trust` — `KAE_PROFILE` is unset, `pinned` is `null` and the tools show
their global accounts. `kae ls pin` lists the bindings whatever the shell exports,
and marks the current directory (§ `kae ls --pins --json`).
The bound
account shown for each tool is the real per-tool account (resolved from the
isolated path or the recorded shared-dir account), never a stale profile label.
`profiles` lists every defined profile (name ascending) with its mapping and an
`active` marker. `global_isolated` lists every tool currently pointed at a
global isolated home by `kae use -i` or `kae run -i`, with its private home
path; it is `[]` when no tool is globally isolated. `credential` / `relogin_by`
describe the **active** account's snapshot freshness (see "Credential freshness
in listings" below); both are absent when no account is active.
`live_credential` / `live_relogin_by` are the same pair read from the live store
the tool uses for that account (same section, "The active account's live login").
`usage`, when present, is that same account's subscription windows (see
"Subscription windows in listings" below). The human text leads with the same data:
the global-isolated homes (if any), the pin banner, the global active profile, the
per-tool table, then the profiles list. For each registered Claude account whose selected
managed login kae recorded as rejected, active or not, it also prints the line and re-login that
`kae ls` prints.

### `kae accounts --json`

<!-- schema: #/$defs/accounts_report -->
```json
{
  "schema_version": 1,
  "accounts": [
    {
      "tool": "claude",
      "account": "main",
      "identity": "you@example.com",
      "driver": "claude-keychain-patch",
      "active": true,
      "captured_at": "2026-06-11T01:23:45Z",
      "credential": "ok",
      "relogin_by": "2026-07-11T01:23:45Z"
    }
  ]
}
```

Ordering: tool (claude, codex, agy, opencode, cursor, copilot), then
account name ascending. `identity` (the raw detected login identity) is
additive and `omitempty` — absent for pre-v0.8.3 snapshots and tools with no
readable identity; `schema_version` stays `1`. `credential` / `relogin_by` are
additive and `omitempty` too — see "Credential freshness in listings" below.

#### Credential freshness in listings

`kae ls`, `kae accounts` and `kae status` rows carry two additive, `omitempty`
fields describing the **snapshot** kae would apply — a different question from
`auth_present` / the `Auth` column, which report the live store. A tool can be
logged in right now while the snapshot kae would re-apply is already dead.

- `credential`: `ok`, `expiring`, or `stale`. The last two mirror the
  `credential_expiring` / `credential_stale` doctor checks exactly (same
  predicates, same seven-day lead time), so a row and a check can never disagree
  about the same account.
- `relogin_by`: RFC3339 estimate from the stored credential metadata. With a
  refresh token and both expiries recorded, it uses the later expiry. Without
  a refresh token, it uses the access-token expiry when known. An upstream
  grant can become unusable earlier.

**Both fields absent means kae could not judge the snapshot, never that it is
fine.** Three ways to get there: a payload kae cannot parse (copilot's pointer,
agy's blob), one it parses but that records no deadline it can trust (codex stores
a refresh token without publishing an expiry; an `auth.json` holding only an API
key has no expiry at all), and a secret backend it could not read. That last case
is deliberately not an error: these commands answer from metadata and are what a
user reaches for when something is already wrong, so an unreadable secret store
drops the two fields and the listing still succeeds.

Cost: one secret-store read per captured account **of a tool whose credential kae
can date at all**, which is what `kae doctor` already does. copilot and agy expose
no expiry, so their accounts are skipped before any read rather than read and then
discarded, and the remaining reads run concurrently so the wall clock is one read
rather than the sum. The expiry is read from the payload every time rather than cached
into `account.toml`, because a copy of a fact is a second source of truth — a
recapture path that forgot to refresh it would have `kae ls` reporting a healthy
account that is dead. Snapshot bytes only change when kae rewrites them, so
reading them is exactly as accurate and cannot fall out of step.

The human tables render this as a `Credential` column with the time left
(`3 day(s) left`), `saved login stale` for a stale snapshot, and `-` when kae
could not judge the saved login.

**The active account's live login** (`kae status` only). The snapshot is not what the
tool runs on: for the account a row names, the tool reads its live store, and that copy
can die — claude tombstones it after a failed refresh — while the snapshot still
reports `ok`. So a `kae status` row also carries `live_credential` and
`live_relogin_by`, additive and `omitempty`: the same vocabulary and the same
classifier, applied to the credential artifact `Detect` reads for `auth_present`.
Both are absent when kae could not judge the live copy, for the same reasons as
above, and when the row is not about the real home: a tool kae has pointed at one of
its own homes in this shell (a bound directory) or in global isolated mode
(`kae use -i`) is skipped, because the row may name another account than the store
holds. For Claude, both `kae status` and `kae doctor` also omit account-scoped
live freshness when the local login record conflicts with the account's saved
identity digest. Two matching records cannot establish which grant a running
Claude process is using. A bound directory's live copy is
reported by `kae doctor` instead ("Bound-directory credentials").

**Which value status shows.** A confirmed stale live copy displays
`re-login now (live login)`. An expiring live copy displays
`N day(s) left (live login)` when it is worse than the snapshot. Other cells
show the snapshot. Under the **worse-of-two rule**, `kae doctor` reports a
separate live finding only when the live copy needs attention and is worse than
the snapshot. A snapshot kae could not judge or read ranks below both `expiring`
and `stale`.

**Cost.** One store read, coalesced through the command's keychain read cache with
the reads of the same item that already happen — `Detect` in `kae status`;
`auth_present` and, for codex, `credential_account_conflict`'s live read in
`kae doctor` — including the attribute-only probe that resolves codex's `auto` store.
On darwin that is no extra `security` call, with one exception: `kae doctor` inside a
bound directory for claude, where `auth_present` reads the bound store and nothing
else reads the real home's item, so that item is one more read. No network and no
token refresh; nothing of the credential but its state and deadline reaches the
output. `kae ls` and `kae accounts` stay snapshot-only — they do not read live
stores, and reading one there would add the read this avoids.

#### Subscription windows in listings

`kae`, `kae ls` and `kae accounts` show a separate `Subscription usage:`
section after their account table. Authentication and credential health stay in
that table. The same JSON rows add an optional `usage` object. `kae` shows the
windows for the account that row already names (the active account, or the bound
one inside a pinned directory). `kae ls` and `kae accounts` show them for every
captured account. `kae ls --pins` does not: a binding is not a usage reading.

Each account gets one row with adjacent `5h` and `7d` columns. For example,
`16% (2h13m)` under `5h` shows the percentage consumed and the time until reset.
When a Codex-only listing has readings for just one of these periods, it shows
that period's column alone. A row without a reading still says `no reading`.
In `kae ls` and `kae accounts`, a `*` marks the active account. Account/tool order
follows the account table.
Human `kae ls` shows forecasts beside the usage and reset countdown with a
legend below the table. A red `!35m` means the limit is expected in about
35 minutes, before the reset. The `!` remains when color is disabled.
`R` means a reset is expected first, `=` means usage is steady, and `?` means
the evidence is insufficient. A suffix of `a` denotes a window
average and `p` denotes an estimate from a previous observation.
If the marks would make the table too wide, the primary periods get a separate
forecast table in the same order. Estimates use watch observations from the
same account capture and reset period. A Codex App Server receipt can serve
as the last point of its App Server series, even between watch observations.
GET estimates use their own series. Claude SDK estimates stay within that
source and permit up to one second of reset variation. The live watch has its
own restart eligibility requirements.

With one usable reading, a window average estimates pace from the usage percentage
and the elapsed time since the reset timestamp minus the window length. This
assumes the average since opening continues. A saved estimate keeps the
observation's original time. An estimate may need a recent observation with an
open reset and positive usage. This display adds no provider requests or history samples.
Additional windows, such as `90m`, appear with their labels in `Other windows`.
Missing windows show `-` in displayed columns. When Claude statusline readings
disagree and only the reset is known, the countdown remains visible, for
example `- (2h13m)`.

Reset countdowns use the two largest time units (`3d4h`, `2h13m`, `45m`; under
a minute reads `1m`). A window with an unknown reset time shows the percentage
and can show a `?` forecast in the listing.
Each window's percent has its own color: green below 80%, a warning color from
80%, and an error color at 100%; reset countdowns are dim. Color follows the
same `NO_COLOR` rule as the rest of the table. A narrow terminal shows one
block per account. The displayed standard periods stay together beside the
account or on the next line when they fit with a two-column indent. Additional
windows and reading age go below the standard periods. With `--full`, if they fit
only without the dates, keep the percentages and countdowns together and show
each window's labeled reset date below. If the compact pair still needs more
space, each window gets its own entry with continuation lines as needed.
Non-TTY output keeps the table (§ Output Rules).

With `--full`, a window cell includes its local reset date, localized abbreviated
weekday, time and UTC offset, for example `16% (2h13m, 2026-09-29 Tue 21:13 +09:00)`.
The offset belongs to the reset instant, including a future daylight-saving
change. The date is dim, like the countdown. A window without a reset time shows
`(-)` after its percentage. Each window keeps its own countdown and reset instant.
Displayed windows require a used percentage from 0 through 100. The input
decoders distinguish an explicit zero from a missing or null percentage.

The `Reading age` column shows how long ago data was recorded. A shared
observation time shows one age, including for a recent reading. When observation
times differ, the compact table labels windows shown as previous readings and
windows with unknown times. A window is a previous reading under the rule of
the JSON [freshness deadlines](#quota-freshness-deadlines), from that window's
own observation time: a window with a future recorded reset from its display
deadline, and any other window from its recheck deadline. A window recorded
earlier than the others can therefore be labelled before the reading-level
`fresh_until`. The JSON values do
not change with the display. With `--full` it lists each period's
age, for example `5h (3m ago) · 7d (14m ago)`. The compact table says
`recent readings` when none of the different ages belongs to a previous reading.
Retained readings keep their
original times. Durations use the two largest units and round readings under
a minute to `1m ago`. A missing reading shows `no reading`. A value with no
usable observation time shows `time unknown`.

The age column uses the Codex rollout recording time or the verified Claude
statusline window time when available. It also uses the original event time
for a cached Codex rollout. An untimed Codex rollout can still supply a value.
The age of that value remains unknown. Some local Claude files supply only a
file modification time. Rewriting the file can advance the age reference
without a new measurement. The formatted cells
are human output. `--json` continues to provide the raw fields, including
when combined with `--full`.

<!-- schema: #/$defs/usage -->
```json
"usage": {
  "source": "local",
  "observed_at": "2026-09-28T01:00:00Z",
  "observation": {"delivery": "local_file", "time_basis": "unknown"},
  "windows": [
    {"id": "five_hour", "used_percent": 16, "resets_at": "2026-09-28T12:00:00Z", "minutes": 300},
    {"id": "seven_day", "used_percent": 95, "resets_at": "2026-10-01T00:00:00Z", "minutes": 10080}
  ]
}
```

`source` is `local` when this process read a file the tool wrote, `cache`
for cached or HTTPS-provider values, and `app_server` for a verified Codex App
Server response obtained by this listing. Local readings use the file
modification time for `observed_at`. `id` is `five_hour`, `seven_day`, or
`window_<minutes>` when the length is neither. `minutes` is the length the
tool stated, in minutes. A window whose
`resets_at` is already past is dropped; a window with no `resets_at` is kept.
The whole object is omitted when nothing remains. `schema_version` stays 1.

The optional `observation` object describes how this invocation obtained the
reading, separately from `source` and `observed_at`:

| Field | Values and meaning |
|-------|--------------------|
| `delivery` | `local_file` for a local file read, `cache_replay` for a remembered reading, or `remote_response` for a successful usage request in this invocation |
| `time_basis` | `client_response` for the client clock after a successful remote response; `unknown` when no such time is available |
| `at` | UTC RFC3339Nano time, present only with `client_response`; not the provider's measurement time |
| `recorded_at` | UTC RFC3339Nano time of the Codex rollout record supplying the windows, including a replay of that record, when the reader requests it and the timestamp is usable |
| `app_server_received_at` | Original UTC RFC3339Nano receipt time of a replayed Codex App Server reading, included by default in listings and opt-in for watch JSON |
| `claude_provider_received_at` | Original UTC RFC3339Nano receipt time for live or replayed Claude provider windows verified for the recorded account capture. It describes `usage.windows` and excludes `statusline_fallback`. Included in listings and in watch JSON with `KAE_QUOTA_CLAUDE_PROVIDER_RECEIPT=1`. |

The native reader requests `recorded_at` with `KAE_LOCAL_USAGE_RECORDED_AT=1`
for its listing and watch children. That field remains opt-in. Older readings
may omit the field. A malformed recording
time, a time after the file modification or a future time is omitted. Replaying
the original event time adds no forecast sample.

Local file modification times are not promoted to `at`. Cache replays use
`unknown` and omit `at`. When a verified Claude receipt is replayed alongside an
account-owned configuration or statusline reading, `usage.observed_at` carries
the original client receipt time. The usage cache stores eligible Claude receipt
times and omits the invocation's `observation` object.
A receipt timestamp does not turn replay into a new response or forecast sample.
A missing object from an older CLI, an
unknown value, or a missing/invalid time is unknown evidence for a consumer.
There is no shared `is_new` flag: each consumer has its own receipt history.

This metadata describes delivery. Provider measurement, account continuity,
forecast eligibility and request cadence follow their own rules. An undated
rollout can serve as display fallback. Polling honors the usual
source and cooldown checks.

##### Quota freshness deadlines

The CLI owns the freshness of a quota reading. With `KAE_QUOTA_FRESHNESS=1`,
the listing `usage` object, the watch stream's `usage` object, the
`shared_claude_usage` object of listings and watch snapshots, and the
`kae status --json` tool `usage` add two UTC RFC3339Nano deadlines. A
`statusline_fallback` adds the same pair for its own observation:

| Field | Meaning |
|-------|---------|
| `fresh_until` | Ten minutes after the reading's freshness time. From then on the reading is due for a recheck, and a window without a future recorded reset is shown as a previous reading. |
| `display_fresh_until` | When a window with a future recorded reset stops being shown as current. It equals `fresh_until` for an `app_server` reading, a verified previous Claude reading or a replayed App Server receipt, and is one hour after the freshness time otherwise. The CLI decides this class from the evidence itself, also when other opt-ins omit `previous_verified` or `app_server_received_at` from the output. A window without a recorded reset, or whose reset has passed, uses `fresh_until`. |

The freshness time is `observation.recorded_at` when present and the usage
`observed_at` otherwise; a fallback uses its own `observed_at`. Both fields
are omitted when that time is unknown or later than the output time.
Consumers compare the current time with the deadlines and treat a missing
deadline as stale; they do not recompute thresholds or choose another time.
A current time earlier than the emitted `observed_at` of the reading or
fallback is also stale, because the clock went back after the output.
The deadlines describe the evidence alone: a consumer's own state, such as a
switch in progress, can still hold a fresh reading.

### Claude statusline input

To opt in, set Claude Code's `statusLine` command to `kae statusline claude` in
the settings file for the intended config directory. For example:

<!-- schema: none, Claude Code's settings -->
```json
{
  "statusLine": {
    "type": "command",
    "command": "kae statusline claude"
  }
}
```

This command reads Claude Code's JSON from stdin and prints valid 5-hour and
7-day rate-limit windows. It names the account first, as `kae:main`: the launch's
own account, or kae's current Claude account in an ordinary real-home session,
which is the account a `/login` there should use. In an ordinary real-home session it appends a short
warning such as `signed in as side, not main; run kae relogin claude main` when
the real home's Claude records another account than kae's current one
([Claude login of another account](#claude-login-of-another-account)); the
Keychain warnings below take its place when they apply. On macOS under the Keychain driver, including a
driver chosen in the configuration, it appends a short warning when a
`plaintext_fallback` file exists for the launch (§ `kae doctor --json`) or
when this session cannot use the login Keychain. The file is checked by
`lstat` alone. The Keychain answer is the `security show-keychain-info`
check of § kae run Semantics, kept for 60 seconds in a state-directory file
named after a hash of the macOS security session, so parallel sessions keep
separate answers and a callback starts `security` at most once a minute per
session. A check that fails without exit 36 adds no warning. The warning
changes neither the exit code nor what is recorded.

After Keychain and account mismatch warnings, the statusline compares a
pinned Claude process's account store or managed login path with the
same account's recorded pin. A different literal path gets a resume note
even without automatic maintenance. This compares launch settings only.
A pin record can lag behind its fragment and says nothing about whether
a provider accepted the login.

The statusline also keeps the login the automatic Claude job maintains in
view ([Automatic login maintenance](#automatic-login-maintenance)). It reads
only the job's check record, within its 64 KiB limit, and the job's plist by
`lstat`: no Keychain, lock or child process. It applies only while the
job's plist exists, to the account whose managed login the session runs on:
the account the label names for a `kae run -s` child or a managed-login
launch, and in an ordinary real-home session the account whose managed login
the user settings name. It appends one short note, the first that
applies: the browser re-login waits for approval (`relogin_needed`); the
login is no longer valid (`login_rejected`) or may be signed out
(`signed_out_unverified`); the user settings still name the previous login
(`reference_stale`, naming `kae use claude <account>`); the login ends
within seven days; the job waits for Claude, because its
record holds a stop (the note says to run `kae` in a terminal if this lasts); the job has stopped;
or checks or renewals of the account keep failing (`failing_since`), with the cause in a few words and
`kae doctor claude`. The job counts as stopped when neither the record nor the plist changed for 15
minutes while the Mac has been up and awake for at least as long (boot and
wake times from `sysctl`), so a Mac that slept is not reported. Every note
but the settings one, the waiting one and the failing one ends in `kae relogin claude <account>`. The Keychain and
login-mismatch warnings take its place when they apply.

When the process carries a managed per-account
credential path or a `kae run -s` account and its local login identity agrees,
the command writes those windows atomically to
`accounts/claude/<account>/usage-exact.json` under the kagikae data directory.
This includes Claude launched in a current shared pin, an isolated home, or
`kae run --shared-config`. A `run -s` account applies only to the
config and credential scope it launched with, including when started inside a
pin; its child reads the login record of the managed login's directory, which
names the account, and with the user's own `CLAUDE_CONFIG_DIR` records only while
that directory's record names the account (§ kae run Semantics). For ordinary `claude` launches, kae uses the last recorded Claude
selection for that scope if the calling Claude process started after the
selection and the live login identity agrees. An ordinary Claude that follows
the managed login the real user settings name (or the one they named before)
carries that credential directory in its environment; it is the same scope as
a shell without one, so the selection recorded from a shell, or from a shell
inside such a Claude, applies to it when that managed login is the selected
account's. A pre-existing or unrecognised
process still displays its windows in Claude. Input with no valid windows
preserves the previous record.
On macOS a claude `run -s` leaves the global login alone, so ordinary Claude
processes running beside it record as before. Where it copies the saved login into
the global login instead (§ kae use Semantics), it records the child's run as a
temporary interval (DATA-MODEL § State, `claude_shared_selection`), opened before
the copy and closed after the restore, and a process that ran during an interval
does not record until Claude is started again.
Before writing, the command compares each window's reset time with the
account's verified provider response for the same capture. When that response
still has the window open and the callback names a reset more than one and a
half seconds apart (the statusline reset tolerance,
[PRODUCT.md](PRODUCT.md#early-provider-resets)), the callback is left
unattributed: Claude still displays its windows and the account record is not
written. Another account's session that reaches
this account's scope produces such a callback. An early provider reset leaves
callbacks display-only until the next verified provider response.
Input with one valid window records that window only. When the latest private
record is safe to read and its bytes match the normalized input, the command
keeps the file and its modification time.
It prints a compact summary for the status line. No settings or hooks
are installed or edited by kae. If a custom statusline command already exists,
compose it with this reader yourself so its current display is preserved.
A custom script that keeps its own display and wants only kae's warning
runs `kae statusline claude --warning-only` with the same stdin. The command
records exactly as it does without the flag and prints the warning alone: no
summary, and nothing at all when there is no warning. Its output ends in one
newline like the summary, with the same exit code. Combining the flag with
`--diagnose`, `--json` or `--config` is a usage error.
For a real-home shared session, the command also keeps the session's last
window value for § Session adoption after a switch. It records only when the
launch scope is direct shared, no authentication override or credential
directory is set, and `CLAUDE_CONFIG_DIR` is unset or names the real-home
`~/.claude`. The record holds the `session_id`, the reset times of the valid
windows, when that value was first seen, the previous distinct value with its
first-seen time, and the latest callback time
([DATA-MODEL.md](DATA-MODEL.md) § State). It holds no
percentage, path, transcript or credential. Other session metadata is ignored.
Callback timing does not establish when
the quota was measured. For a registered account and the same reset deadline,
a callback alternating back to the previous percentage makes that window
ambiguous. The CLI and Native overview withhold the current percentage until
the recorded reset elapses, a later reset arrives, or an independently verified
provider result covers the window. The account listing can show the last
accepted callback from before the disagreement, labelled as a previous reading.
The age column uses its original receipt time. Native shows the reading and
receipt time in details and tooltips. The previous value does not enter the current meters, forecasts or
account picks. After a later reset arrives, a delayed callback
cannot restore the disputed percentage. Other windows remain eligible.
An account-owned callback for an already elapsed reset does not replace a
still-open window of the same registration. The retained window keeps its
original receipt time and stays omitted if the preceding callback omitted it.
After the record has moved to a later reset, a callback for a still-open
reset more than one second earlier makes that window ambiguous in the same
way, whatever its value, and cannot restore the earlier period. A verified
provider receipt of that earlier, still-open period that is newer than the
record, or any verified receipt of the later reset, also releases the conflict;
without one, the conflict lasts until the later reset passes or a still later
reset arrives.
A correction to a later reset follows the early-reset rules below.
Cached account JSON and watch JSON
can include `usage.window_conflicts` with the window `id`,
`reason: "statusline_conflict"`, and `resets_at`, including when `usage.windows`
is empty. Set `KAE_CLAUDE_STATUSLINE_HISTORY=1` to include an optional
`last_callback` with the pre-conflict `used_percent` and UTC `observed_at`
for the same registration and reset. The native overview can display this
value with a previous-reading label in the same slot. The tooltip includes
the original observation time. Older strict readers can use the default
`statusline_conflict` shape.

When the account's verified provider response for the capture has no such
window still open (compared before writing, above), a recorded callback can
still indicate an early reset
([PRODUCT.md](PRODUCT.md#early-provider-resets)); one that stays unconfirmed
leaves `usage.windows`.
`usage.window_conflicts` carries it with `reason: "early_reset_unconfirmed"`,
`resets_at` for the unconfirmed reset, `stale_reading` with the provider's
`used_percent`, `resets_at` and UTC `observed_at`, and `unconfirmed_reading`
with the record's `used_percent` and `observed_at`. Because the window is
absent from `usage.windows`, a reader that ignores the reason still keeps it
out of current quota; a reader that rejects unknown fields must accept the two
added ones. PRODUCT.md states how picks, forecasts and text output treat the
entry. When the provider reading that would reject a newer record reports less
usage than the record, the window is a `statusline_conflict` instead, and any
newer provider reading settles it; such a `statusline_conflict` comes from this
comparison rather than from callbacks alternating at one reset, and can also
arise for a Claude configuration directory's record.

When a provider response or eligible current cache entry covers only
one window, `usage.windows` contains the provider result. The other usable
window from the same account's statusline can appear in
`usage.statusline_fallback` with its original `window` and `observed_at`.
A current cache entry may supplement a statusline record with a different
window when both belong to the same capture and the record has no superseded
window to reconcile. A verified saved provider response can show a disputed
window when the registration and still-open reset match, even after another
window in that response resets or the response ages out of current quota.
The other usable window carries its callback time, or the local record time
when its reset is unknown. The display uses
`cache_replay` and the original response time. Listings with `usage` and
watches that include local usage compare a verified provider receipt with the
dated, account-owned callback for each still-open window of the same capture.
They use the newer receipt for its matching window even when the latest
callback includes both windows. Matching reset times allows one and a half
seconds of difference. When that comparison uses a fresh verified receipt
newer than the callback, the receipt can also show a window whose reset is
unknown if the callback has no current reading for that window. Such a receipt window
replaces an elapsed `statusline_fallback` of the same window, so a retained
watch row stays `sampled`. A remaining statusline window can keep its own
time in `statusline_fallback`, including an elapsed window in the desktop
overview.
Quota picks and forecasts keep using their primary observations.
A local callback can
also omit a window. When its earlier reading belongs to the same registration
and the same window is still open and undisputed, the listing can show it in
`statusline_fallback` at its original recorded time. `kae ls` includes this case
in text and JSON. Other JSON readers can request it with
`KAE_CLAUDE_STATUSLINE_LINEAGE=1`.
`KAE_CLAUDE_PREVIOUS_VERIFIED=1` adds `usage.previous_verified: true` for the
historical provider replay and for a current verified cache replay that
resolves a disputed statusline window for the same still-open reset. The
marked windows have known reset times and use the original provider receipt
time for display age.
A fallback from an
earlier callback carries `prior_callback: true`. The menu-bar app requests it,
and ordinary text output includes it. A later verified provider observation
for the same unelapsed reset can replace that omitted callback while the
observation is fresh or retained. The other window keeps its own callback time.
An omitted primary window
still qualifies for refresh. Quota picks, provider samples and forecasts
continue to use the primary observations.
`quota list` puts `window_conflicts` and `statusline_fallback` on the account row.
A single decrease remains eligible. Existing records in Claude config directories retain
their account-owned read rules. An unowned legacy record can be shown
separately with the option below. The new per-account records are local display data for
`kae ls`, `kae quota list`, `kae quota pick`, `kae quota watch` with local usage
included, and the Native overview.
They do not enter the quota history or seed predictions.

Run `kae statusline claude --diagnose` from the same Claude callback or launch
scope to see the local attribution decision without reading stdin, requesting
quota, or saving a record. Because it reads no stdin, it does not include the
comparison with the provider's reset times. An ordinary terminal without a Claude ancestor
cannot verify a direct shared launch. A managed account store or temporary
shared launch uses the inherited scope. A match checks the saved account
against the local login record. The report applies only to the caller's scope.
Provider identity and the login of another running process require their own
evidence.

`--json` (or `--format json`) always emits `schema_version`, `ok`, `status`,
`scope` and `reason`. It includes `account` on a match. A completed diagnostic
exits 0 with `ok: true` even when the evidence is unavailable.

| `scope` | Evidence checked |
|---|---|
| `account_store` | Inherited managed per-account credential directory |
| `managed_login` | Inherited generation of the account's [managed login](ADAPTERS.md#managed-login-source), in any spelling of kae's data directory |
| `temporary_shared` | Inherited `kae run -s` account bound to this scope |
| `direct_shared` | Recorded shared selection for this scope and the calling Claude process's start time |
| `unmanaged_store` | Credential directory outside the managed per-account layout |
| `unknown` | An environment authentication override vetoes account attribution |

| `status` | `reason` | Meaning |
|---|---|---|
| `matched` | `identity_matches` | The local login record agrees with the saved account |
| `unavailable` | `authentication_override` | A known authentication override is set |
| `unavailable` | `unmanaged_credential_store` | The inherited credential directory cannot name a managed account |
| `unavailable` | `shared_selection_unavailable` | The selection for the shared scope is missing, changed, or cannot be read under its existing lock |
| `unavailable` | `launch_start_unverified` | The calling Claude process cannot be shown to have started under that selection, or was running during a temporary `run -s` interval an earlier kae recorded |
| `unavailable` | `saved_identity_unavailable` | The account or its saved identity cannot be read |
| `unavailable` | `local_identity_unavailable` | The local login record cannot be read |
| `unavailable` | `identity_mismatch` | The local and saved login records disagree |
| `unavailable` | `plaintext_credential_present` | On macOS under the Keychain driver, a `.credentials.json` exists in the launch's credential base dir — the real home's default or an account's credential store — so the process may run on it instead of the selected login |

For `launch_start_unverified` from a Claude callback, open a new ordinary
Claude session after selecting the intended account. For `identity_mismatch`,
check the login in that launch scope with `claude auth status` and compare it
with the registered account. For `authentication_override` or
`unmanaged_credential_store`, check the launching environment for an
authentication override or a custom Claude configuration directory.
For `plaintext_credential_present`, follow the plaintext Claude credential
steps in § Recovery guidance. The check applies to every scope but `unknown`
and `unmanaged_store`, and only where kae keeps the credential in the Keychain
alone: another configuration directory, such as a managed launch's home, may
hold its login in that file on purpose. It reads whether the file exists, and
the configured driver only when it does, never the file's content.
An unattributed callback still shows the usage in the terminal status line.

Set `KAE_CLAUDE_SHARED_QUOTA=1` on `kae ls`, `kae ls account`,
`kae ls claude`, or `kae quota watch` with `--local-only` or
`--include-local-usage` to display the latest shared Claude reading separately.
For example, `KAE_CLAUDE_SHARED_QUOTA=1 kae ls account --cached-only` uses
only local and saved sources. In JSON, the optional top-level
`shared_claude_usage` uses the same window shape as `usage` and carries
`source: "local"`, `delivery: "local_file"` and `time_basis: "unknown"`.
It carries no account or path. Its `observed_at` is the file's update time.
The shared Claude config directory is eligible even before a Claude account
has been captured. The reading appears only while the selected record has a
window that has yet to reset.

Account rows use current account-owned local stores and saved
provider readings. A window can report usage without a reset time. Account
listings and watch snapshots omit that window's `resets_at` when it is unknown.
When a file is reachable through a shared home or through
homes for different accounts in the same projection, the record is shared.
The projection checks open-file identity and rechecks candidate paths after
reading. This covers hard links and symbolic aliases. The underlying shared
Claude home also participates when a managed config directory is active. The account
projection omits legacy local Claude cache entries, whose stored timestamps
cannot establish ownership. The flag also disables Claude provider requests
from listings.
Scheduled provider watch requests keep their existing behavior. Shared
readings do not feed account forecasts or quota history.

The desktop also sets `KAE_QUOTA_PAST_WINDOWS=1` for its account listing and
watch. That projection retains elapsed windows from account-owned Claude
statusline records and attributed Codex records in `usage.windows`, with their
original reset times, for historical display. A Codex cache replay can include
elapsed windows when the same cached reading still has a current window. Quota
selection, forecasting, and acquisition decisions use only current windows.
`kae quota list` reports current windows.


Where the number comes from, in order:

1. **Local records.** Claude account records from `kae statusline claude`
   display in the corresponding account row. A current provider cache can take
   precedence. A newer account-attributed statusline record with a still-open
   five-hour window can replace a cache replay. Each displayed reading keeps its
   source and windows together. A successful response in the current request
   takes precedence. Older integrations that write `<config dir>/usage-exact.json`
   (`fiveHour` / `sevenDay`) can still be read.
   Codex appends `rate_limits` to the newest session rollout under
   `<CODEX_HOME>/sessions`. A shared home does not
   name an account. kae keeps that file attributed to the account that owned it
   at that mtime, so switching accounts does not relabel the previous windows
   onto the new account until the tool rewrites the file. An isolated home
   belongs to the account in its path.

   `kae use` records a shared home's current reading under the outgoing active
   account before it switches. The cache write is best-effort. When the
   recording succeeds, the next listing keeps that file under the outgoing
   account. The switch can continue even if the write fails.
   The cache holds one entry per account. A Codex switch can keep both the
   outgoing rollout's ownership and a newer provider reading for that account.
   If the source association is missing at the next listing, the file is
   attributed as a file kae has not seen.

   **Codex veto.** A process that still holds the previous account after a
   switch (§ kae use Semantics, **Resident processes (codex)**) keeps appending
   that account's windows to a shared home's rollout, which the rule above would
   attribute to the new account. A rollout's first line, `session_meta`, records
   the account id of the login that created the session (`creator_account_id`).

   - **When kae vetoes.** A shared home's reading would be attributed to an
     account whose captured credential names another account id than the
     creator, **and** the creator is the account id of another captured codex
     account. kae then neither shows nor caches the reading for that account,
     and drops that account's remembered reading from the same rollout, whatever
     its mtime: the creator does not change within a file. The account shows
     what the cache or the usage request below gives it, or `no reading`. kae
     does not move the reading onto the creator's account.
   - **When it does not.** A rollout whose first line names no creator (codex
     0.154 and earlier), a creator that matches no captured account, an
     attributed account whose credential names no account id, and an isolated
     home keep the attribution above.
   - **What it reads.** The account id of each captured codex credential, from
     kae's own secret store, only when a shared home's rollout names a creator.
     The ids are compared in memory and never printed or stored.
   - **Limits.** The creator is the session's, not each reading's: a session
     resumed under another account can have correct readings vetoed (shown as
     `no reading` if no other source answers), and a held-over process writing
     into a session the new account created is not caught. That `creator_account_id` and the credential's
     `tokens.account_id` are one namespace rests on rollouts whose creator equalled
     the live `tokens.account_id` (with codex 0.160.1 on 2026-10-06, 7 of the shared
     home's 60 newest rollouts; the rest did not).
2. **The usage cache** (`usage-cache.json` next to `state.json`;
   [DATA-MODEL.md](DATA-MODEL.md) § State). A local reading is remembered so the
   account still shows it after the shared home moves on. A remembered reading
   can satisfy acquisition for ten minutes while its recorded windows stay open.
   Still-open windows can remain visible after that, with their original age.
   A current provider cache entry from the current capture can replace a stale
   account-owned local reading. An ordinary listing or overview can keep the
   still-open windows of a newer Codex provider response when the timestamp of
   the attributed rollout quota event establishes that it is older. An unrelated
   file append changes neither the event's age nor the failed-request cooldown.
   All listings also compare managed Codex App Server receipts with the rollout
   event time when known, including after the rollout moves out of view.
   Without an event time, a rollout can fill the display while a verified
   provider observation is unavailable. In ordinary listings an undated
   cached rollout is eligible for rechecking, subject to the usual cooldown.
   An eligible provider observation supplies its available windows, including
   weekly-only replies. File modification time cannot establish when a session
   measured its windows.
   If a receipt is ten minutes old or a window has reset, normal listings may
   attempt a new read and keep the still-valid value and its original time if
   the attempt fails.
3. **One acquisition cycle**, when the cache cannot answer: it is missing, any
   window in it has reset, or it is ten minutes old or older. A complete current
   local reading can answer on its own. An account-owned Claude reading,
   including one in a Claude configuration directory, can use the saved-login
   read when a standard window is missing or the observation is old, subject to
   the request cooldown. If the saved login cannot supply a request or the GET
   returns HTTP 401, one eligible managed Claude SDK attempt can run in the same
   cycle. The listing keeps the last eligible reading if acquisition fails. An
   account-owned configuration reading can replay a newer verified provider
   receipt from the same capture while its windows are open.
   Codex can recheck a local reading when its event time is missing or old,
   or a recorded window has reset. A fresh returned set of windows can answer
   even when it contains only the weekly window.
   If automatic login maintenance is enabled, the ordinary listing first
   tries the account's verified existing `terminal-local` App Server. It uses
   the same quota verification as watch. An immediate response carries
   `usage.source: "app_server"`, `delivery: "remote_response"` and the client
   receipt time. If no quota RPC could be sent, an eligible saved login can
   supply the HTTPS read. When the saved login's access token has expired,
   an existing, verified selected or dedicated Codex credential file can supply
   that same read. HTTPS reads require an unexpired token. Codex itself may
   renew its login while handling its App Server RPC. A failure, a timeout,
   or an offline machine leaves the previous still-valid windows and their
   original age in place, or `-` when there are none. The exit code is unchanged.
   After a request that was sent and gave no reading, kae does not ask for that
   account again for ten minutes (`probed_at`, [DATA-MODEL.md](DATA-MODEL.md)
   § State). An expired token that cannot supply a request adds no mark. For
   Codex, the cooldown follows the verified capture generation. A new reading
   can clear the mark. An already elapsed window in a new App Server response
   does not make its still-open sibling due again.

Ordinary listings and quota watch coordinate acquisition with separate Claude
and Codex locks in the state directory. Watch publishes the initial baseline
before taking the locks and reloads cache and cooldown evidence. A busy provider
keeps its display values and defers requests and cache changes. The other
provider can still refresh. `kae ls account --cached-only` stays offline.
The cache write is best-effort. An update checks each account's stored
reading before saving. A new reading or a verified invalidation can supersede
a concurrent backoff update for the same reading. `--pins` skips this cache.

The human account section in `kae ls`, `kae ls account`, and
`kae ls claude` can show one ordinary Claude login deadline when automatic
maintenance and ordinary observation are enabled. The usual table shows it
on the matching globally selected row. The full table and a result without a
matching row show it above the table. It uses the same default-store estimate
as [Automatic login maintenance](#automatic-login-maintenance). JSON readers
can opt in with `KAE_CLAUDE_ORDINARY_STORE_DEADLINE=1` for the optional
`ordinary_store_deadline` timestamp or `=2` for the timestamp, registration
name, and registration generation. These fields sit outside the account
rows.
Interactive listings cancel the check after three seconds and wait for
subprocess cleanup. Cached-only listings and place selectors skip it.

### `kae ls --json`

<!-- schema: #/$defs/ls_report -->
```json
{
  "schema_version": 1,
  "accounts": [
    {"tool": "claude", "account": "main", "identity": "you@example.com",
     "driver": "claude-keychain-patch", "active": true,
     "captured_at": "2026-06-11T01:23:45Z",
     "credential": "ok", "relogin_by": "2026-07-11T01:23:45Z"}
  ],
  "profiles": [
    {"name": "main", "accounts": {"claude": "main"}, "active": true}
  ],
  "places": [
    {"group": "pin", "number": 1, "kind": "bound-directory",
     "path": "/Users/you/code/main-app", "exists": true, "in_effect": true,
     "source": "pin", "mode": "isolated"},
    {"group": "claude", "number": 1, "kind": "user",
     "path": "/Users/you/.local/share/kagikae/isolation/0f2a1c9b4d7e6a83/claude/isolated/main/config",
     "exists": true, "in_effect": true, "source": "pin", "mode": "isolated", "account": "main"},
    {"group": "claude", "number": 2, "kind": "session",
     "path": "/Users/you/.local/share/kagikae/isolation/0f2a1c9b4d7e6a83/claude/isolated/main/config/projects/-Users-you-code-main-app",
     "exists": true, "in_effect": true, "source": "pin", "mode": "isolated", "account": "main"},
    {"group": "claude", "number": 3, "kind": "project",
     "path": "/Users/you/code/main-app/.claude", "root": "/Users/you/code/main-app",
     "exists": true, "in_effect": true, "applies": ["settings", "local-settings"]},
    {"group": "claude", "number": 4, "kind": "home", "path": "/Users/you/.claude",
     "exists": true, "in_effect": false},
    {"group": "repo", "number": 1, "kind": "repository-root",
     "path": "/Users/you/code/main-app", "exists": true, "in_effect": true},
    {"group": "kae", "number": 1, "kind": "config",
     "path": "/Users/you/.config/kagikae", "exists": true, "in_effect": true}
  ]
}
```

`accounts` reuses the `kae accounts` row shape (same ordering); `profiles`
reuses the `kae status` profile row shape (name ascending). Both are `[]` when
empty. The `kae ls account --json` report uses those account and profile
rows and includes the `global_isolated`, `global_selection` and
`claude_plaintext_fallback` arrays.
[kae ls Semantics](#kae-ls-semantics) describes the selection fields and each
row's `relogin_warning_store`.

`places` holds every other group's rows, in the order bare `kae ls` shows them
(pin, the relevant tools, repo, kae), and is `[]` when empty. Each row has:

- `group`: `pin`, `repo`, `kae` or the tool name; `number`: its `--at` number in
  `kae ls <group>`.
- `kind`: `bound-directory` (pin), `repository-root` (repo), `config`, `data` or
  `state` (kae), and for a tool `user` (the effective user level), `session`
  (claude's session directory for the current directory, under the user level; it
  carries the `in_effect`, `source`, `mode` and `account` its user level has), `project` (an
  effective ancestor level), `below` (a level below the current directory, not in
  effect) or `home` (the real home, listed when another user level is in effect).
- `path`, `exists` (a directory is there now) and `in_effect` (the level applies
  at the current directory; for `pin`, the governing binding).
- `source` (`pin`, `global` or `explicit`) and `mode` (`shared`, `isolated`,
  `tree`, `sync` or `auth`) on a user level, and `source: "pin"` with the binding's mode
  on a bound directory; `account` on a user level that names one. A binding whose
  fragment records no mode or one kae does not recognize has no `mode` and governs
  no tool's user level.
- `root` on `project` and `below` rows: the directory holding the level.
- `applies` on claude `project` rows that have something claude reads:
  `settings`, `local-settings`, `skills-agents`, `instructions`.

The tokens are defined in `internal/constants`; no kind reuses the companion
override kind `config-dir`.

`kae ls <tool> --json` is `{"schema_version", "tool", "accounts", "places"}` with
that tool's account rows and place rows. With `--places-only`, the `accounts` key
is absent and no account readings are collected; `kae ls repo|kae --json` is
`{"schema_version", "group", "places"}`. `--current` and `--at` with `--json`
print `{"schema_version": 1, "path": "…", "place": {…}}`: `path` is what the text
form prints (the place's `root` with `--root`), and `place` is the row, whose
`number` is `0` for a governing bound directory kae has no breadcrumb for.

### `kae pin --dry-run --json <tool> <account>`

<!-- schema: #/$defs/pin_preview_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "dry_run": true,
  "directory": "/Users/you/code/main-app",
  "tool": "claude",
  "account": "side",
  "before_account": "main",
  "mode": "isolated",
  "before_profile": "main",
  "after_profile": "side",
  "after_accounts": {"claude": "side", "codex": "main"},
  "companion_env": ["GH_TOKEN", "GIT_CONFIG_GLOBAL"],
  "review_digest": "28565095d7f4c1a0bcf13529ab2a2748ccb09f4ac7cbe85665dc15ded6020b28"
}
```

`directory` is the exact absolute working directory. `tool` is the canonical
tool name, `account` the requested account, and `mode` the existing
`shared`, `isolated` or `tree` mode. `after_accounts` covers the directory's
bindings after the proposed change. An empty profile means the account set is
ad hoc. `companion_env` lists the environment variable names the resulting
profile would set and is `[]` when none apply. The report contains no
credential references or companion values.

`review_digest` is a hexadecimal consistency check for this reviewed request,
directory, binding and applicable configuration. It does not include credential
payloads and does not grant authorization. Carry it unchanged from the preview
into guarded Apply. A stale digest is refused with `unsafe_refused` (exit `10`).

### `kae pin --json --expect-plan <digest> <tool> <account>`

<!-- schema: #/$defs/pin_apply_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "outcome": "applied",
  "directory": "/Users/you/code/main-app",
  "tool": "claude",
  "account": "side",
  "mode": "isolated",
  "binding": {
    "profile": "side",
    "mode": "isolated",
    "accounts": {"claude": "side", "codex": "main"}
  }
}
```

`applied` is returned after the CLI reads back the validated fragment and the
target's expected home and credential exports. It does not verify live login or successful link and Git exclude
maintenance. Those retain the existing stderr warnings. `refused` means the
guard stopped before the project binding or credentials could change. That includes a
bind that would leave a store whose login kae cannot confirm as the account's
([ADAPTERS.md](ADAPTERS.md#managed-login-source)); a newer login of the account that
another store of the directory held may then already be in its saved login. An error
after the mutation phase starts gives `indeterminate`; some changes may already
have occurred. Both failures set `ok: false`, include `error_code` and a message,
and omit `binding`. Requested scope is included once established. If the
result is indeterminate, missing or unreadable, refresh `kae ls pin --json`
for the exact directory before deciding whether any retry is needed.

### `kae pin --dry-run --json [-s|-i] <profile>`

<!-- schema: #/$defs/pin_create_preview_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "dry_run": true,
  "directory": "/home/you/code/side-project",
  "profile": "side",
  "mode": "shared",
  "tools": [
    {
      "tool": "claude", "account": "side", "result": "bind", "store": "new",
      "now": {"source": "binding", "directory": "/home/you/code", "account": "main"},
      "after": {"source": "binding", "directory": "/home/you/code/side-project", "account": "side"}
    },
    {
      "tool": "codex", "result": "kept_above",
      "now": {"source": "binding", "directory": "/home/you/code", "account": "main"},
      "after": {"source": "binding", "directory": "/home/you/code", "account": "main"}
    }
  ],
  "governing_binding": {
    "directory": "/home/you/code",
    "profile": "main",
    "mode": "shared",
    "accounts": {"claude": "main", "codex": "main"}
  },
  "companion_env": ["GIT_CONFIG_GLOBAL"],
  "companion_env_kept": [{"name": "GH_TOKEN", "directory": "/home/you/code"}],
  "writes": [
    {"path": "/home/you/.local/share/kagikae/isolation/1f2e3d4c5b6a7980/dir", "kind": "record"},
    {"path": "/home/you/.local/share/kagikae/isolation/1f2e3d4c5b6a7980/claude/shared", "kind": "store"},
    {"path": "/home/you/.local/share/kagikae/credstore/claude/side", "kind": "credential_store"},
    {"path": "/home/you/.local/share/kagikae/companion/side/git/config", "kind": "companion_config"},
    {"path": "/home/you/code/side-project/.config/mise/conf.d/kagikae.toml", "kind": "fragment"},
    {"path": "/home/you/code/side-project/.config/claude", "kind": "store_link"}
  ],
  "git_exclude": {"state": "will_record", "file": "/home/you/code/side-project/.git/info/exclude"},
  "review_digest": "9f0c5e1b2a7d4c3e8f6a1b0d9c2e7f4a5b3c8d1e6f0a9b2c7d4e1f8a3b6c5d02"
}
```

`directory` is the exact absolute working directory and `mode` is `shared` or
`isolated`. `tools` lists the profile's tools in the configured tool order, then the
`kept_above` tools in kae's tool order. `result` is `bind`, `no_saved_login`,
`not_supported` or `kept_above`; `account` and `store` are absent for `kept_above`,
and `store` (`new` or `existing`) is absent for `not_supported` too. `now` and
`after` have `source` `binding` with that directory and account, or `home` with
neither. `governing_binding` is absent when no directory above is bound; its
`profile` is empty for an ad hoc account set and `mode` is absent for a fragment
whose mode kae does not recognize. `companion_env` lists the environment variable
names the profile's companions set, and `companion_env_kept` each companion variable
the nearest directory above that sets it keeps setting here; both are `[]` when
empty. `writes` has a `kind` of `record` (the directory's record in kae's data),
`store`, `credential_store` (the account's credential copy, for a tool with a saved
login that is not bound to a managed login), `companion_config`, `fragment` or `store_link` (left only where the store
exists after the apply), each with its absolute `path`. `git_exclude.state` is `will_record` with the exclude `file` the apply
records the fragment and store links in, `no_repository` outside a repository or
without git, or `unknown` when git's answer cannot be used; `file` is present only
with `will_record`. The report contains no credential references or companion
values. `review_digest` is carried unchanged into the guarded apply, as for the
single-tool preview.

### `kae pin --json --expect-plan <digest> [-s|-i] <profile>`

<!-- schema: #/$defs/pin_create_apply_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "outcome": "applied",
  "directory": "/home/you/code/side-project",
  "profile": "side",
  "mode": "shared",
  "binding": {
    "profile": "side",
    "mode": "shared",
    "accounts": {"claude": "side", "codex": "side"}
  },
  "git_exclude": "recorded"
}
```

`applied` is returned after the CLI reads back the fragment and finds the reviewed
content. `git_exclude` is then `recorded`, `not_recorded` (the warning on stderr
says why, and `git status` shows the fragment) or `no_repository`. `refused` means
the guard stopped before anything was written. `not_bound` means writing began and
stopped before the fragment, and no fragment exists; `indeterminate` means the CLI
cannot tell whether the directory is bound. All three set `ok: false`, include
`error_code` and a message, and omit `binding` and `git_exclude`. The directory,
profile and mode are included once established. After `indeterminate`, a missing
or an unreadable report, read `kae ls pin --json` for the exact directory before
offering a retry.

### `kae unpin --json`

<!-- schema: #/$defs/unpin_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "directory": "/home/you/code/side-project",
  "fragment_removed": true,
  "legacy_block_removed": false,
  "store_links_removed": [".config/claude", ".config/codex"],
  "credentials_removed": 0
}
```

`directory` is the absolute working directory, absent when it cannot be resolved
(§ Working directory). `fragment_removed` and `legacy_block_removed` say which of
the kae-owned fragment and the pre-v0.7.2 block in `.mise.toml` were removed; at
least one is `true`, since a directory with neither is the `not_found` error.
`store_links_removed` lists kae's store links taken out of the directory, relative
to it, and is `[]` when there were none. `credentials_removed` counts the
credentials `--purge` deleted and is `0` without it. Kept credentials and the
other warnings stay on stderr and do not change the exit code.

### `kae ls --pins --json`

<!-- schema: #/$defs/ls_pins_report -->
```json
{
  "schema_version": 1,
  "bound_directories": [
    {"directory": "/Users/you/code/main-app", "profile": "main",
     "mode": "shared", "accounts": {"claude": "main"},
     "stores": {"claude": "/Users/you/.local/share/kagikae/isolation/0f2a1c9b4d7e6a83/claude/shared"},
     "current": true, "governing": true},
    {"directory": "/Users/you/code/main-app-wt1", "profile": "side",
     "mode": "isolated", "accounts": {"claude": "side"},
     "stores": {"claude": "/Users/you/.local/share/kagikae/isolation/9c4b2e57a01d3f68/claude/isolated/side/config"},
     "current": false, "governing": false}
  ]
}
```

`bound_directories` is ordered by `directory` ascending (so sibling worktrees sort
together) and is `[]` when nothing is bound; that order is the pin group's `--at`
numbering. `current` marks the directory `kae ls` runs in exactly; `governing`
marks the binding that applies there — the nearest ancestor bound directory — so
it is also set from a subdirectory. `profile` is empty for an ad-hoc
account set; `mode` is the binding's mode, `shared`, `isolated` or `tree`, which is
also the human table's mode column, and is left out when the fragment records no
mode or one kae does not recognize (the table shows `-`); `accounts` covers every
tool the directory binds, in any mode.

`stores` maps each of those tools to the config store its binding names — the
path that directory's fragment exports in its `[env]` block, laid out as
[DATA-MODEL.md](DATA-MODEL.md) § Directory Layout (XDG) describes. It is additive
and `omitempty`, like `identity` in § `kae accounts --json`, and `schema_version`
stays `1`; the human table does not carry it. It is published because a store sits
under a directory named after a hash of the bound directory's absolute path, so a
consumer reading a row cannot derive one from `directory`; `kae status --json`
publishes the globally isolated homes the same way. A tool the fragment binds in a
mode kae does not recognize is left out rather than given a guessed path.

This listing stats nothing, so **a row keeps naming its store after that store has
been removed.**

### `kae companion show --json`

<!-- schema: #/$defs/companion_show_report -->
```json
{
  "schema_version": 1,
  "bound_directories": [
    {
      "directory": "/home/you/code/main-app",
      "profile": "main",
      "mise": "applied",
      "git": {
        "state": "read",
        "author": {
          "name": {
            "value": "main",
            "source": "kae",
            "file": "/home/you/.local/share/kagikae/companion/main/git/config",
            "bound": "main"
          },
          "email": {
            "value": "you@example.com",
            "source": "kae",
            "file": "/home/you/.local/share/kagikae/companion/main/git/config",
            "bound": "you@example.com"
          }
        },
        "committer": {
          "name": {
            "value": "main",
            "source": "kae",
            "file": "/home/you/.local/share/kagikae/companion/main/git/config",
            "bound": "main"
          },
          "email": {
            "value": "you@example.com",
            "source": "kae",
            "file": "/home/you/.local/share/kagikae/companion/main/git/config",
            "bound": "you@example.com"
          }
        }
      },
      "gh": {
        "login": {
          "value": "main",
          "source": "kae",
          "variable": "GH_TOKEN",
          "file": "/home/you/code/main-app/.config/mise/conf.d/kagikae.toml",
          "bound": "main"
        }
      }
    },
    {
      "directory": "/home/you/code/side-project",
      "profile": "side",
      "mise": "applied",
      "git": {
        "state": "read",
        "author": {
          "name": {
            "value": "main",
            "source": "other",
            "variable": "GIT_AUTHOR_NAME",
            "file": "/home/you/code/mise.toml",
            "bound": "side"
          },
          "email": {
            "value": "you@example.com",
            "source": "other",
            "variable": "GIT_AUTHOR_EMAIL",
            "file": "/home/you/code/mise.toml"
          }
        },
        "committer": {
          "name": {
            "value": "main",
            "source": "other",
            "variable": "GIT_COMMITTER_NAME",
            "file": "/home/you/code/mise.toml",
            "bound": "side"
          },
          "email": {
            "value": "you@example.com",
            "source": "other",
            "variable": "GIT_COMMITTER_EMAIL",
            "file": "/home/you/code/mise.toml"
          }
        }
      },
      "gh": {
        "login": {
          "value": "side",
          "source": "other",
          "variable": "GH_CONFIG_DIR",
          "file": "/home/you/.config/gh-side/hosts.yml"
        }
      }
    }
  ]
}
```

`bound_directories` lists the directories `kae ls --pins` lists, in its order, and is
`[]` when nothing is bound. `mise` is `applied`, `untrusted`, `missing` or `failed`
and `git.state` is `read`, `no_binary` or `failed`
([ADAPTERS-COMPANION.md § Effective identity](ADAPTERS-COMPANION.md#effective-identity-kae-companion-show)
says what each means). Every value object has `source` (`kae`, `other` or `unset`);
`value` is left out when nothing supplies it, and for a gh token whose login kae cannot
know (another config's token, or kae's with no recorded `expected_login`). `variable`
names the environment variable that supplies it and `file` the file that sets that
variable or holds the value; both are left out when there is none. `bound` is the
value the binding sets (git `name`/`email` for author and committer, gh
`expected_login`): the nearest binding at or above the directory whose profile binds
that companion, left out when none does. The report never carries a token.
Values from files kae does not own are sanitized like `companion_drift`'s.

### `kae doctor --json`

<!-- schema: #/$defs/doctor_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "platform": "darwin",
  "secret_backend": "keychain",
  "checks": [
    {
      "tool": "claude",
      "code": "binary_present",
      "status": "ok",
      "message": "claude found in PATH"
    },
    {
      "tool": "claude",
      "code": "env_conflict",
      "status": "warn",
      "message": "ANTHROPIC_API_KEY is set and overrides the switched login"
    }
  ]
}
```

Check `status` vocabulary: `ok`, `warn`, `error`, `skipped`.
Stable check codes include: `binary_present`, `auth_present`, `driver`,
`env_conflict`, `credential_store`, `secret_backend`, `config_valid`,
`unsupported`, `file_mode`, `credential_stale`, `credential_expiring`,
`credential_superseded`, `secret_orphan`, `account_unreadable`, `secret_missing`,
`companion_missing`, `companion_binary`, `companion_drift`,
`companion_token_drift`, `identity_drift`, `upstream_version`, `pin_stale`,
`active_orphan`, `credential_unsplit`, `pin_index_incomplete`, `identity_record_invalid`,
`resident_drift`, `credential_account_conflict`, `credential_owner_mismatch`,
`plaintext_fallback`, `keychain_interaction`, `managed_binding`,
`managed_login_missing`, `managed_login_rejected`, `login_maintenance_stopped`, `login_not_renewed`,
`claude_acknowledgement`, `current_login_other_account`, `chatgpt_app`.

`env_conflict` also reports copilot's plain-text token store, and a copilot switch
prints the same text as a warning before it writes; the exit code is unchanged
([ADAPTERS.md](ADAPTERS.md) § Plain-text token store). It likewise reports, for claude with
the Keychain driver, that `USER` was absent or empty when kae started
([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution).

A `(tool, code)` pair is **not** unique in one report: a code is emitted per subject,
and several subjects can share a tool. `credential_stale` is reported once per account
snapshot and once per bound **credential** — so one finding for *all* the
directories bound to an account, since they read one store, plus a separate one for
any directory still holding its own pre-v0.17.0 copy, plus one for the active
account's live store — `identity_drift` once for the active
account's live state and once per bound directory whose store disagrees with its
binding, and `credential_superseded` once per bound directory that a newer copy
overtook. A bound directory whose Claude credential names a managed login
generation of its own account is left out of the bound `credential_stale`, `credential_expiring`
and `credential_superseded` findings
([ADAPTERS.md](ADAPTERS.md) § Managed login source). `managed_binding` and the
managed login's own deadline findings below report it instead.
Consumers must read the list, not index it by code.

Credential-health checks (warn-level):
- `credential_stale`: a captured snapshot cannot open a session again without an
  interactive re-login — its access token expired and no **usable** refresh token
  is left (absent, or itself past `refreshTokenExpiresAt`), or the tool emptied
  the credential itself after a failed refresh. Names the global login path and
  its verification prerequisites in § Recovery guidance. Uses the same freshness
  predicate as the switch-time warning. An expired snapshot whose refresh token
  is still usable is not flagged (the tool refreshes it). For a Claude account
  whose `relogin_warning_store` would be `managed_login`
  (§ kae quota Semantics), the snapshot half adds that managed launches through
  `kae run claude <account>` still work, unless the managed login's dated
  `latest_expires_at` has passed or kae recorded it as rejected.

  The **account-snapshot** half inspects only stored bytes — no live read, so no
  extra keychain prompt. The managed launch note is the exception: it checks the
  managed login's deadline observation, which reads only local metadata of the
  login. The same code also reports the credential of a **bound
  directory** (see "Bound-directory credentials" below), and that half does read
  live, because a bound directory does not use a snapshot. A third half reads the
  **live store of each tool's active account** in the real home, the credential the
  tool runs on outside a bound directory (a tool in global isolated mode is skipped),
  and reports it under the worse-of-two rule and at the cost "The active account's
  live login" states, so both copies of one login nearing one deadline stay one
  finding. Its remedy is `kae relogin <tool>`, through the active branch of
  § Recovery guidance, and it needs no secret backend. The halves are told apart by
  the message:
  the snapshot one names `snapshot "<account>"`, the directory one `bound to <dir>`,
  the live one `the live <tool> credential of active account <account>`.
- `credential_expiring`: the lead-time half of the same question — the snapshot
  still opens a session, but the point where it stops doing so is **less than
  seven days away**. It names the remaining days, the deadline, and the login
  command § Recovery guidance gives for that account: `kae add --restore <tool>
  <account>` for an account that is not active — it runs the tool's login flow for
  *that* account and puts the currently-live login back afterwards, so the account
  needing attention is refreshed without disturbing the one in use — and
  `kae relogin <tool>` for the active account, whose previous live login is its own
  older copy. `credential_stale` chooses the same way.
  Mutually exclusive with `credential_stale` by construction — both read one
  deadline through one classifier, which is why this is a separate code and not a second band of that
  one: a consumer filtering on `credential_stale` to find broken accounts must not
  start matching accounts that are fine for another five days.

  Claude stores the sign-in estimate as `refreshTokenExpiresAt` when `/login`
  runs. Routine token refresh advances the separate access-token `expiresAt`.
  For a credential without a refresh token, such as Cursor's access-token JWT,
  the estimate comes from the access-token expiry.

  Seven days is a judgement, not a measurement: upstream's own warning is enough for
  the account you are *using* (you see that tool daily), while a kae account that is
  not active is only shown to you when you run kae. It is deliberately not
  longer — against a login lifetime of roughly a month, seven days keeps the check
  silent for most of a credential's life, so it still reads as "act now" rather than as
  wallpaper. Both failure directions have been shipped once and are pinned by tests:
  firing for every account, and firing for none.

  It is also silent where the deadline is **unknowable**, a separate case from the
  no-refresh-token one above: a tool that stores a refresh token but publishes no
  expiry for it (codex, opencode) leaves `refreshTokenExpiresAt` at zero, and zero
  means *unknown*, never "never expires". Guessing the access-token expiry is the
  deadline there would warn every few hours about a perfectly healthy credential.

  The same lead-time notice is emitted at switch time next to the stale one
  (stderr, before the write, surviving `--quiet`), but it is **not** counted in
  the "N tools need a re-login before use" roll-up: that switch works today.
- `managed_binding`: the shell's Claude login path differs from the recorded
  pin as described under [Claude statusline input](#claude-statusline-input).
  This shell check also runs with `kae doctor claude`. The unfiltered
  command also checks for a bound directory whose Claude credential line names a
  generation of its account's managed login other than the selected one in the
  exact spelling kae renders, with the remedy `cd <dir> && kae pin claude
  <account>`, or whose account has no selected managed login, with `kae relogin
  claude <account> --scope shared-config`. Claude names the Keychain item from
  the literal path, so another spelling of the selected generation reads
  another item and gets the same remedy. A directory on the selected generation
  is judged instead by that login's dated deadline observation, read once per
  account: `credential_stale` or `credential_expiring` naming `the managed
  Claude login of claude/<account> bound to <dir>` and `cd <dir> && kae relogin
  claude`. The reference kae wrote into the real Claude user settings is
  reported the same way when it names a generation other than the selected one,
  with `kae use claude <account>`, or an account without a selected managed
  login, with `kae relogin claude <account> --scope shared-config`
  ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)). No secret is read; the observation checks the item's metadata as
  the per-account deadline findings do.
- `claude_acknowledgement`: the real Claude configuration holds a top-level
  member that is `true` and that the private configuration of a Claude
  account's shared-config home or selected managed login lacks. `warn` names
  the notice acknowledgements the next `kae run claude <account>` adds (one
  that Claude's held save lock kept out); `ok` names the other members kae
  does not carry, with several such accounts in one line for the names every
  one lacks and one per account for the rest, so a new kind of notice that
  stops that account's Claude can be recognized ([ADAPTERS.md](ADAPTERS.md)
  § Claude shared-config launch).
  Names only, never a value; offline.
- `credential_unsplit`: a bound directory still keeps its own copy of an account's
  credential, because it was bound before kae gave each account one shared
  credential store ([ADAPTERS.md](ADAPTERS.md) § Per-account credential store). Every
  such copy is invalidated the moment any other binding of that account refreshes,
  and nothing else can see the state — the copy is healthy until it is not, so this
  reports the *shape* of the binding rather than the health of the credential.
  Reported once per bound directory and tool; the remedy is to re-run `kae pin`
  there. Offline and backend-free.
- `credential_superseded`: another copy of one account's credential carries a
  **later** `expiresAt` than the copy in a bound directory. For a tool whose refresh
  token rotates single-use (claude — docs/VALIDATION.md owns the measurement), if the
  two are copies of **one** login then only the newer one can still refresh, so the
  session in that directory cannot be renewed past its access-token expiry. The
  message states it that way, conditionally, and the condition is the honest part:
  `expiresAt` orders two payloads, it does not say whether they are one chain or two
  independent logins of the same account. Copies of one login is the ordinary case —
  a bind writes the snapshot into every store — and this release adds a way to make
  the other one (`kae relogin` in one directory mints a fresh chain there), which is
  measured as open in docs/VALIDATION.md rather than asserted either way.

  Names where the newer copy is (`snapshot <tool>/<account>`, or the store bound to
  another directory), because that is the cause the user cannot otherwise see — "I
  used claude in the other worktree and this one logged out hours later" — and
  because it decides the remedy, the same way `kae rollback`'s warning branches on it:
  - newer copy in the **snapshot** → `cd <dir> && kae pin <tool> <account>`. A re-bind
    materializes it into the store with no browser round-trip. This is the one case
    the "deliberately not `kae pin`" reasoning below does not cover — its objection is
    that the snapshot may be just as expired, and here kae has proved otherwise.
  - newer copy in **another directory's store** → `cd <dir> && kae relogin <tool>`.
    The snapshot is not known to be newer, so a re-bind could write something older
    still; a login is the only answer that certainly produces a usable credential.

  Its own code, and not a band of `credential_stale`, for two reasons. The
  consumer-filtering one that separates `credential_expiring` from it, and a
  stronger one: the two read **different fields**. A superseded copy reports `ok` on
  every freshness surface, because the deadline they judge by
  (`refreshTokenExpiresAt`) is precisely what an invalidation does not move.

  **Reported only where kae can prove it**, which is narrower than it may look, and
  deliberately so — a warning that fires on a healthy binding is worth less than
  none.
  - Both copies must be *orderable*: parsed, not a tombstone, and carrying a real
    `expiresAt`. In particular a bound copy kae cannot order is not reported —
    that is kae unable to judge it, not evidence it is dead — even though the
    ordering comparator elsewhere lets such a copy lose to anything (there the
    question is "may I overwrite it", where a copy with no comparable deadline is
    nothing to lose).
  - Both must be *attributed* to the account, and what answers that depends on where
    the credential lives: the account's own credential store is answered by the
    directories reading it, a per-directory store by its own identity cache. Ordering
    never establishes whose login two copies are, and a store legitimately holds a
    previous account's credential. docs/ADAPTERS.md § Per-directory credential store is
    normative for that taxonomy.
  - Naming those readers means enumerating kae's bound-directory index, which is **machine-wide**:
    one directory under the isolation root whose pin record kae cannot read makes the
    enumeration incomplete, and then no shared store is attributed and no superseded
    finding about one is reported, for any account. `pin_index_incomplete` reports
    that missing evidence without relaxing attribution.
  - Equal deadlines are not overtaken, so a directory pinned moments ago — whose
    store holds exactly what the snapshot does — reports nothing.
  - A tombstoned or unreadable bound copy is left to `credential_stale`, which
    already names it.

  Unfiltered like the other bound-directory checks, and it needs the secret backend
  (for the snapshot it compares against and for attribution), so it is skipped when
  that is unavailable — unlike the `credential_stale` half, which is deliberately
  outside that gate.
- `active_orphan`: `state.json` records an account as active for a tool, but no
  snapshot by that name exists — so kae cannot say which account is live, and
  `kae status` would display a name that is not there. Offline and backend-free.
  Known ways to get here, not a closed set — the check compares the two records
  rather than watching for a cause. A writer outside kae reaches it: a test or smoke
  run that isolated `HOME` but inherited a real `XDG_STATE_HOME` will capture
  straight into the live state file. kae's own commands do not — `kae account
  rm` clears the pointer before removing anything, `kae account rename` completes
  the new snapshot before moving the pointer to it, and `kae rollback` restores a
  backup's `active_before` only when its snapshot is still captured (all three
  above) — but a `state.json` written by an older kae can still hold the result,
  which is why the check compares records rather than trusting the writers.
  The same code also fires when `state.json` itself cannot be read, or when the
  active account's snapshot metadata will not parse: nothing else in doctor looks at
  either. Names `kae use <tool> <account>` to settle it. Warn, never error: the
  recorded name is bookkeeping and the live credential may well be fine.
- `secret_orphan`: a stored secret item **of the account namespace**
  (`<tool>/<account>/<artifact>`) has no matching snapshot dir — names
  `kae account rm` for the `file` backend. For a store outside the data directory
  (libsecret) it names this data directory and no removal, since another one may use
  the account. Backup, companion, and env-profile keys have no snapshot dir
  by design and are never reported. Detected only where the backend lists its items:
  `file` does; `libsecret` tries, but may list nothing (docs/SECURITY.md § Secret
  enumeration); the darwin keychain cannot list by service, so the check is silently
  skipped there.
- `account_unreadable`: the account a stored secret item belongs to has an
  `account.toml` that kae cannot read, or, for a store inside the data directory only,
  a snapshot directory that is there without one or cannot be checked, so the item is
  not called an orphan. Warn;
  names the path and the cause, to correct by hand; `kae account rm` only as the
  step after deleting a directory that has no `account.toml`.
  Reported where `secret_orphan` is.
- `secret_missing`: the mirror of `secret_orphan` — a snapshot declares a stored
  payload (an artifact recorded `present`) that the secret backend does not have,
  so applying that account cannot restore the artifact. Names the snapshot, the
  artifact, and the verified-capture prerequisites in § Recovery guidance. Unlike `secret_orphan` it
  needs no enumeration — it looks up the refs the snapshots themselves name — so
  it works on the darwin keychain, where it is the only one of the two that
  reports anything. An artifact captured as **absent** is never reported: there is
  no payload for it to be missing. A backend that errors on the read is not
  reported here either; `secret_backend` already reports an unusable store, and
  blaming every account for one broken backend would bury it.
- `identity_record_invalid`: a snapshot's recorded identity payload exists and is
  readable, but cannot be decoded as an account record (a JSON object). Warn once
  per tool/account, including inactive snapshots, and honor the tool filter.
  Name the account and a recapture remedy without including payload or identity
  values. Unrecorded identities retain their existing behavior; missing payloads
  belong to `secret_missing`. Do not also report the invalid recorded side as
  `identity_drift`: comparisons need a usable recorded side, and attribution
  continues to refuse an unusable one.
- `credential_account_conflict`: a login carries one account's tokens under another
  account's id — the conflict verdict of [ADAPTERS.md](ADAPTERS.md) § Resident
  processes (codex today). Warn once for the live login of the real home, which a
  global switch acts on, and once per snapshot that holds one, inactive ones included;
  honor the tool filter. Offline. The snapshot half runs with the other snapshot checks
  and, like them, needs the secret backend (`credentialHealthChecks` says how their
  reads are shared); the live half needs none, so an unavailable backend does not hide
  it. The message names the tool, or the snapshot and its relogin remedy, and no id or
  email. The live finding tells the user to log in again as the account they mean to
  use; kae repairs neither.
- `managed_login_missing`: a registered Claude account that `kae use claude` would
  refuse with `managed_login_required` (§ kae use Semantics). Warn once per account,
  with `relogin_command`; honor the tool filter. Only where kae enrolls managed
  logins and its managed re-login can run, and not for a capture that records no
  account identity, which that re-login refuses. Offline; needs no secret
  backend. The text output of `kae add` for the account just registered, `kae ls` and
  `kae status` gives the reason once and lists the re-login of each such account; their
  JSON does not carry it.
- `managed_login_rejected`: the provider rejected the selected managed login of a
  registered Claude account, and the login has not changed since (the `rejected` state of
  [Claude shared-config relogin](#claude-shared-config-relogin)). Warn once per account,
  whether or not a directory is bound to it, in the words of `kae ls` and with
  `relogin_command`; honor the tool filter. It reads only local metadata of a login with such
  a record, and needs no secret backend.
- `login_maintenance_stopped`: automatic login maintenance is on for `codex` or `claude`, but
  its background job does not run, or could not be verified
  ([Automatic login maintenance](#automatic-login-maintenance)). Warn once per tool and
  say that kae goes on by itself, or name the command when it cannot; honor the tool filter. Only where the job is supported. A
  Claude job between two passes is no finding. Doctor changes no job.
- `current_login_other_account`: the real home's `~/.claude.json` records another
  account than kae's current Claude account, as after a `/login` as that account
  ([Claude login of another account](#claude-login-of-another-account)). Warn once,
  with `relogin_command`; honor the tool filter. Offline; needs no secret backend.
  When the record names the current account and the user settings name its managed
  login, doctor reads that login's credential once and reports another account's the
  same way, naming no account; one it cannot read is no finding.
- `credential_owner_mismatch`: a claude snapshot's saved credential names another
  account than the snapshot's own identity record: its account id differs, or its
  organization id differs from the one the record holds. The state arises when a
  recapture filed another account's credential while `~/.claude.json` had no
  `oauthAccount`; the owner comparison declines that account's own later logins
  (§ kae add Semantics). Warn once per snapshot, inactive ones included; honor the
  tool filter. While the real user settings name a managed login
  (§ Recovery guidance) the finding stays, because `kae use -i`, `kae run -i` and
  directories bound to the account's own store still build that store from the saved
  credential (§ kae quota Semantics, [ADAPTERS.md](ADAPTERS.md) § Per-directory
  credential store) and can then run as the other account. Its message then says only
  that the ordinary terminal, `kae use` and `kae run -s` use the managed login and
  are not affected and that `kae use -i`, `kae run -i` and directories bound to the
  account's own store may run as the other account. It names no repair: the global relogin exits `10` (`ordinary_uses_managed_login`)
  there and `kae add` declines the login. `kae pin claude <account>` moves a bound directory to
  the managed login. The cause goes away when `kae use -i` and `kae run -i` refer to it too
  ([ROADMAP.md](ROADMAP.md) § Per-account credential store convergence, S3).
  Offline; it runs with the other snapshot checks and needs the secret
  backend. Doctor's snapshot readers share one read cache (`credentialHealthChecks`
  says how), so this check adds no read of a saved credential and
  `identity_record_invalid` reads no identity record a second time. Only positive
  evidence counts: both ids readable on both sides, from the identity record the
  snapshot recorded at capture, which requires its recorded digest to match — the
  named relogin trusts the recorded profile only on that condition. A credential
  without ids, an absent or unreadable identity record, a snapshot without a
  recorded digest and a record whose digest no longer matches report nothing. The
  message names the snapshot and the repair, `kae relogin claude <account> --scope
  global` outside a bound directory (§ Named Claude relogin), preceded for an
  inactive account by `kae use claude <account>`, because the named global relogin
  acts only on the active account. It names no id or email.

Claude Keychain fallback checks (warn-level, macOS under the Keychain driver,
honoring the tool filter):
- `plaintext_fallback`: a `.credentials.json` exists in Claude's credential base
  dir ([ADAPTERS.md](ADAPTERS.md) § Credential storage resolution), which Claude
  Code started without Keychain access runs on instead of the selected login.
  Checked where kae keeps the credential in the Keychain alone — the real home's
  default `~/.claude` and every registered Claude account's credential store,
  wherever doctor runs, a bound directory included — and not in another
  configuration directory, which may hold its login in that file on purpose. The
  existence check is a stat alone and starts no process; for a file it finds,
  the attribution reads each registered account's saved identity and credential
  once. One finding per file. The message names
  the path and says whether the file's account matches a registered Claude
  account (by name), matches none, or cannot be attributed. A match is the file's
  `accountUuid` equal to an account's recorded identity, with its
  `organizationUuid` when the record has one, or both equal to the attribution
  saved with the account's credential. An unavailable secret backend, or a read
  it fails, leaves the file unattributed rather than unmatched. No token, id or
  email reaches the output. A kae launch of Claude moves the file into a
  preservation record under the conditions of § kae run Semantics; § Recovery
  guidance covers a file kae keeps.
- `keychain_interaction`: kae's own `security` read of Claude's Keychain item
  returned exit 36 ("User interaction is not allowed"). The process is outside the
  macOS login session — under ssh or mosh, for example — so neither kae nor a
  Claude process started from it can read the login Keychain. `auth_present`
  still reports the failed read itself.

Bound-directory checks (warn-level, unfiltered like the companion ones — a
binding is a property of the directory, not of one tool):
- `pin_index_incomplete`: kae could not enumerate the complete bound-directory index. Report
  this machine-wide warning once, including with a tool filter, and continue
  diagnosing readable pins. Attribution and credential reference-counting retain
  their existing refusals when enumeration is incomplete.
- `pin_stale`: a directory bound with `kae pin` either no longer exists at its
  recorded path — it may have been deleted or moved — or it is still bound to
  an account that is no longer captured, which is what `kae account rm`/`rename` and
  `kae profile rm` leave behind. Names the directory and the `kae pin` that
  re-binds it for the missing-account case. For an absent recorded path it reports
  the ambiguity and leaves the per-directory store untouched; it never recommends
  reclaiming that store, because a moved directory's fragment may still point at it.
  Offline: it reads the breadcrumb each store carries, the fragment in the directory
  it names, and the account snapshots. A directory that was simply `kae unpin`-ed is
  **not** reported: unpin keeps the store on purpose so a re-pin restores its sessions
  and settings.

**Bound-directory credentials** (reported under `credential_stale` /
`credential_expiring`, also unfiltered): a bound directory reads a **live copy** of
the credential — the account's own store, shared with every directory bound to it —
and the tool refreshes *that copy* in place, so it can die while every account
snapshot kae has still looks fine. Sharing does not weaken the reason for the check;
it is why one finding covers all of those directories.

- The remedy is a login **inside** that directory: `cd <dir> && kae relogin <tool>`
  (§ kae relogin Semantics), not the tool's own login command: the isolation
  variable is what makes a login land in the bound store, so outside a shell where
  the pin is active that command refreshes the real home instead. `kae relogin` exports the variable
  itself, and captures the new login back. Deliberately **not** `kae pin`: that
  re-copies the account snapshot, which may be just as expired, and would report
  success while changing nothing.
- Reads live, unlike the snapshot half: up to one store read per bound directory
  per tool that has a credential kae materializes — claude and codex only, so the
  fan-out is small. On darwin a claude store read is the same single `security`
  call `Detect` already makes for the global item.
- The location comes from the adapter (`dirCredentialSpec`), asked with an
  environment pointed at that store, and a keychain item is read **only** where the
  adapter declares it bindable — the same gate the write side uses. Without it, a
  tool whose item does not move with its isolation variable (codex under the
  keyring store) would have its *global* login read and reported as the
  directory's: a healthy global login blamed on an unrelated directory, or a stale
  one reported once per bound directory.
- What counts as bound comes from the directory's **mise fragment**, not from the
  store tree: `kae unpin` keeps a store on purpose, and
  re-binding one tool of a profile leaves the previous tools' stores in place — so a
  walk of it returns stores nothing points at any more. A check that says "bound to"
  has to mean it, or its remedy sends the user to a login the tool will not read.
- Silent, therefore, for a directory whose recorded path is **gone** (`pin_stale`
  already reports the ambiguity; naming it twice would be one problem reported as two), for one
  that was `kae unpin`-ed, for a tool the directory **no longer binds**, and for a
  store whose tool has never been started in it (no credential there yet).
- These checks do not recapture — they report: doctor is read-only, and recapturing
  belongs on a write path, where the harvest orders copies on `expiresAt` wherever a
  copy is about to be destroyed. `kae relogin` is the command that both logs in
  and captures back.
- The identity half of the same binding is reported under **`identity_drift`**, not
  here — a store whose identity names an account other than the one the directory
  binds. It shares the gate above (the fragment decides what is bound) but not the
  backend one: see `identity_drift` below.

Upstream-assumption checks (warn-level, per-tool so they honor `kae doctor
<tool>`):
- `identity_drift`: the live value of a tool's identity-only artifact (claude's
  `/oauthAccount`) no longer names the account kae applied for the active account,
  or has disappeared. Offline by construction: stored bytes against live bytes, no
  subprocess and no network. Only the artifact's **identifying** keys are compared
  (`IdentityKeys`: for claude `accountUuid`, `emailAddress`, `organizationUuid`) —
  the rest of that payload is bookkeeping the tool rewrites on its own schedule
  (`profileFetchedAt`, plan fields), and comparing it would flag correct switches as
  drift. Since kae applies the identity together with the credential, a
  divergence in those keys means it was rewritten outside kae — a manual login, or
  upstream changing how it maintains the field. Names `kae use <tool> <account>` to
  re-apply, and points at docs/VALIDATION.md "Upstream Behaviour Assumptions" if
  it drifts again. The identity value itself is never printed (it is PII), in either
  frame of this check: a message names what is enough to act on — the tool, the
  account, and the artifact or the bound directory the finding is about — and never a
  value from either side of the comparison. Skipped when the tool
  has no active account, and inside a kae-owned isolated home (`kae pin`,
  `kae use -i`) — there the live identity is the **bound directory's** while
  `state.Active` names the **global** account, so the two sides are different
  frames and comparing them would warn on every bound directory whose binding is
  not also the global selection, which is the normal case. (kae does write the
  identity there; that frame is a separate check, below.)

  **Codex has no such artifact**: its credential names its owner. For it the check
  compares the live login of the active account with the snapshot through
  `CompareOwner` ([ADAPTERS.md](ADAPTERS.md) § Recapture attribution) and reports only
  another owner, under the same skips. An owner kae cannot read on either side is silent,
  and so is a difference seen while a kae process holds codex's lock: an open
  `kae run -s` keeps another account's login live until its restore. A difference seen while
  the lock is free is reported only when a second read of `state.json` and the live login
  still shows it, since such a command can end between the reads.
  The message names `kae use codex <account>`, whose backup keeps the other login, and
  `kae add --no-login codex <account>` to register it. `kae status` adds the same message
  to the `warnings` of the codex row.

  **The bound-directory frame** of the same code, reported unfiltered with the rest
  of the bound-directory checks: a bound directory whose *own store* holds an
  identity naming an account other than the one its fragment binds. Read by store
  path rather than from the current shell, so one run answers for every binding. It
  reports **only what it can prove**: it reads the same attribution predicate the
  per-directory harvest uses, and reports only that predicate's positive-evidence
  answer — both sides readable as account records and their `IdentityKeys`
  disagreeing. Every other answer is missing evidence and stays silent; docs/ADAPTERS.md
  § Per-directory credential store is normative for that taxonomy and is not restated
  here. Restraint is the point rather than a detail: the ordinary states are in that
  list (a store whose tool has not run there yet, a directory bound before v0.16.0),
  so warning on them would fire on healthy directories. The message states both causes, because kae cannot tell them
  apart offline — the token is opaque — and they point opposite ways: something
  logged in there as another account (so that directory is *running* an account its
  binding does not name), or kae could not apply the identity when it bound the
  directory (so only the label is wrong). Remedy `cd <dir> && kae relogin <tool>`,
  which repairs both causes; keeping what is there means binding the directory to that
  account instead. Not `kae pin`: that is a **no-op in the state
  this check reports most often**: the credential store is the account's, so while a
  sibling directory still confirms the account the readers disagree, the bind keeps the
  copy, and a bind that keeps writes no identity label either — the finding then repeats
  unchanged after the remedy the user was given. Unlike the
  other bound-directory checks this one **needs the secret backend**, to read the
  account's recorded identity, so an unavailable backend skips it while the bound
  credential checks still run.

  When the active account's snapshot has **no** identity recorded yet (captured
  before kae switched it), the same code reports it at **`ok`** level instead: not
  a problem — a switch clears the stale cache and the tool refetches it, so the
  account still displays correctly — but worth knowing, because kae has no copy to
  apply offline. The message names the one-time fix (start the tool once, then
  `kae add --no-login <tool> <account>`).
- `resident_drift`: codex's managed daemon for the real codex home holds an account
  other than the live credential's, or none while the credential names one, kae
  cannot read which account it holds, or kae cannot find it where the adapter says
  it is (§ kae use Semantics, **Resident processes (codex)**, which defines
  `differs` and `unknown` for both). It is a **local probe**, not an offline
  comparison, in two halves, and kae makes no network call for either:
  - **Off by default; `--yes` turns it on**, as it does `companion_token_drift`,
    and doctor does not ask for it. kae connects to the daemon's socket and sends
    the requests [SECURITY.md](SECURITY.md) § Resident processes allows, which
    only read auth state. Connecting has the side effects
    [ADAPTERS.md](ADAPTERS.md) § Resident processes (client name) describes; that is
    what `--yes` consents to here, and doctor does not warn about them.
    It waits for the answer as a switch does (§ kae use Semantics, step 1). A readable
    `differs` warns and names the manual restart as § kae use Semantics gives it (**The
    manual step**);
    `unknown` warns that the
    daemon's answer could not be read — doctor is where a protocol change has to
    surface, and a switch warns on `unknown` for the same reason. Without `--yes`
    this half says nothing.
  - **On by default**, because `codex app-server daemon version` starts no daemon
    when none runs and answers with IP traffic denied
    ([ADAPTERS.md](ADAPTERS.md) § Resident processes); its non-zero exit then is
    skipped. kae runs
    `codex app-server daemon version` with `CODEX_HOME` set to the real codex home,
    in the same concurrent round as `upstream_version`'s `--version` probes and
    under that round's 5 s deadline, and reads its `status` and `socketPath`. A daemon that reports itself running at an
    existing `socketPath` other than the one the adapter declares, or at an existing
    one while the declared socket is absent, warns that codex's socket rule has
    changed; the two paths are compared after resolving symlinks, a reported path
    that does not exist is no evidence and is skipped, and neither path is printed. That is the case a
    switch cannot see: a moved socket reads `absent` there and prints nothing.
    Output kae cannot parse — a running daemon without an absolute `socketPath`
    included — is skipped, like a failing `--version`.

  No socket with no running daemon, and a matching account, are silent. Neither
  account is printed. Doctor never restarts anything. The socket half only reads
  codex's auth state, and kae itself connects to nothing but the socket.
  When the daemon contacts the network to answer `account/read` is in
  [SECURITY.md](SECURITY.md) § Resident processes; an error answer that
  remains after its one repeat reads `unknown`.
- `chatgpt_app`: an app home of `kae app` needs the user (§ kae app Semantics): one of
  kae's own files in it is open to other users, the app holds its own login, the app is
  open with an older copy than the account's login or with an expired one, a removal did
  not finish, or the records cannot be read. A healthy app has no entry, and neither has a
  closed one whose copy is old, because the next open replaces it. It reads files only, in
  the full report and for `kae doctor codex`.
- `login_not_renewed`: automatic login maintenance is on, and it could not renew an account's
  login. For Codex it reports the last check, at most ten minutes old, by its `reason`. For Claude
  it reports the lasting failure of each account with `failing_since`, by the cause of that
  failure, which can differ from the row's `reason`. The message says what prevents the renewal and
  what to do ([Automatic login maintenance](#automatic-login-maintenance)). It is left out while
  `login_maintenance_stopped` reports the job. It reads the check record, in the full report and
  for `kae doctor` of the tool.
- `upstream_version`: the installed tool's `--version` is a newer **major or
  minor** than the version its adapter's behaviour assumptions were verified
  against (`VerifiedVersion()`). A patch bump is silent by design, except that
  Claude Code also warns when it is newer than the release its renewal, browser
  login and managed-store quota paths were trialed on (docs/ADAPTERS.md "Verified
  Upstream Versions"); the release is still accepted. An older
  installed version is fine, and an unparseable or failing `--version` is skipped
  rather than warned about. It exists because kae's structure guards only catch
  layout changes: a behaviour-only upstream change passes all of them and breaks
  switching silently, so the version is the sole offline signal. **cursor is
  exempt** (it declares no version): its date-based version would read every new
  build month as a minor bump and warn monthly — see docs/ADAPTERS.md "Verified
  Upstream Versions". It launches the upstream CLIs: one `<binary> --version` per
  installed tool, run **concurrently** under a 5s deadline for the whole round.
  Among the doctor checks that launch an upstream AI CLI, the only other one is
  `resident_drift`'s `daemon version` half, which runs codex alone in the same
  round (companion checks such as `companion_drift` launch git or gh, which are
  not upstream AI CLIs). They are assumed offline, but that is a
  property of the third-party binaries rather than of kae (copilot's already
  prints an update hint), so the deadline is what guarantees `kae doctor` cannot
  hang on one; a probe it kills is skipped like any other failing `--version`.

  `upstream_version` also carries the **age** half, which the version comparison
  cannot see: every adapter declares when its assumptions were last verified
  (`VerifiedOn()`), and doctor warns once that is more than six months ago. That
  is the only signal a user who never upgrades the tool ever gets — and the only
  one cursor gets at all, since its date versions make the comparison useless. A
  date kae cannot parse is reported as such rather than skipped, because a typo
  would otherwise read as "nothing to report".

  `kae doctor <tool>` runs the per-tool checks plus the machine-wide
  `pin_index_incomplete` check. Companion and individual bound-directory checks
  are skipped, and a note on stderr says so: silence about those filtered checks
  must not read as "they are fine".

  A tool its adapter refuses as a whole (§ Exit Codes) reports one
  `unsupported` check: a warning for opencode and agy, so the default config does not
  fail `kae doctor`, and an error (exit `1`) for cursor off macOS. Such a tool
  gets no `upstream_version` check either (neither the installed-version probe nor
  the assumption-age check), so a release past its verified one adds no noise.

Companion-binding checks (warn-level, unfiltered report only):
- `companion_missing`: a bound token knob has no stored secret, so the mise
  `exec()` lookup would fail at eval — names `kae companion add`.
- `companion_binary`: a bound companion's CLI is absent from PATH, so the
  binding has no effect until it is installed.
- `companion_drift`: the live git commit identity differs from the bound one.
  Only inside a bound directory binding git, and only when `git` is on PATH; it
  shells out to `git config --get user.<knob>` (offline, non-secret) and compares
  the effective value against the profile's `email`/`name`/`signingkey`. Flags a
  repo-local override (`git config --local`) or an inactive/untrusted pin — both
  of which would commit as the wrong identity. Names the diagnostic
  `git config --show-origin`.
- `companion_token_drift`: the live login a token companion's token resolves to
  differs from the bound `expected_login`, or the token is absent from the env
  (an inactive binding). The token-side analogue of `companion_drift`. **Opt-in**: it
  makes a network call (e.g. `gh api user`), so doctor runs it only when its
  prompt is answered yes or `--yes` is passed; `--json`/non-interactive runs skip
  it. `expected_login` is recorded automatically at `kae companion add` time for
  companions that declare a login probe — currently **gh** only (cloudflare is
  deferred; see ADAPTERS-COMPANION.md).

### `kae use ... --json` (the switch report)

<!-- schema: #/$defs/switch_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "dry_run": false,
  "profile": "main",
  "backup_id": "20260611T012345Z",
  "results": [
    {
      "tool": "claude",
      "account": "main",
      "driver": "claude-keychain-patch",
      "applied": true,
      "session_adoption": "unverified",
      "actions": [
        {"kind": "keychain", "target": "Claude Code-credentials", "pointer": "/claudeAiOauth"},
        {"kind": "json-pointer", "target": "~/.claude.json", "pointer": "/oauthAccount"}
      ],
      "warnings": [],
      "residents": []
    }
  ]
}
```

An applied Claude or Codex shared switch reports `session_adoption`.
`applied` confirms the default credential and recorded selection. The
session field describes whether open sessions have adopted the credential.
Codex reports the daemon restart separately. Session adoption requires evidence
that an open session used the new login on a later request, so the switch
itself reports one of three values:

| Value | Claude | Codex |
|---|---|---|
| `pending` | The statusline bridge recorded at least one real-home shared session in the 24 hours before the switch | The post-switch check of § kae use Semantics step 4 recorded the managed daemon's first adoption probe |
| `unknown` | — | The daemon socket exists, but the restart did not finish verifiably, the restarted daemon's process generation could not be read, or the probe did not answer |
| `unverified` | No readable recorded session, so no route observes open sessions | No managed daemon socket, or the run did not probe it |

An `unverified` Claude result adds `open_sessions`, the number of sessions
running in the registry (§ Claude sessions) when the switch started, read
before the switch writes anything. Whether they moved to the new login is not
observed. The count can include `kae run` launches, which a shared switch does
not change. Without a readable registry, or when its reading is incomplete (a resource
bound or an unreadable record), the field is absent, which differs from `0`.
Human output adds a line with the count under the same condition.
A `pending` result is decided by the statusline records alone and has no
`open_sessions`.

A claude result adds `account_store` when the target account's credential store had
something to report (§ kae use Semantics, **The target's account store**): `state` is
`newer` (a later login of the account), `same_login` (the snapshot's own
login), `unattributed` (a later login kae cannot attribute) or `unknown` (kae could not
enumerate the store's readers or read its copy); `readers` counts the bound directories
and isolated homes that read the store; `harvested` says this switch saved the later
login into the snapshot. The field is absent when there was nothing to report. Adding it kept
`schema_version` at `1`.

A claude result adds `account_choice` when the check of open conversations had
something to report (§ kae use Semantics, **Open Claude conversations before a
switch**); the error report of a switch it refused carries the same object.
`conversations` may stop and `unknown` are those kae could not judge. `registry`
has the `state`, `truncated` and `unreadable_records` of § Claude sessions:
unless it is `available` and neither of the others is true, some open
conversations were not checked. `pairs` is an array
of `{from, to, cross_organization, conversations}` by label, without `from` for an
owner that is not a registered account. `approve_command` is the argument vector
that writes the approvals between registered accounts, absent when no pair has
one. Adding the object kept `schema_version` at `1`.

`adopted` and `not_adopted` come only from a later reading by
§ Session adoption after a switch; the switch finishes before any later request.
Codex `--no-daemon` clients have no observation route. Readers treat values they
do not know as not verified. Adding values kept `schema_version` at `1`.
An older report may omit the field. A preview omits the field.

`residents` is always an array, `[]` for a tool without resident processes. A codex
result lists what § kae use Semantics observed and did, one entry per process kind,
for example
`{"kind": "daemon", "observed": "differs", "outcome": "restarted"}`. The tokens are
defined in `internal/constants`:

| Field | Tokens |
|---|---|
| `kind` | `daemon` (codex's managed daemon), `desktop_app` (the ChatGPT app, macOS), `session` (codex on a terminal, outside the managed daemon) |
| `observed` | `absent`, `matches`, `differs`, `unknown`, `present` (the socket exists and a run that cannot restart did not connect to it) (daemon); `running`, or `unknown` when kae could not tell (desktop app, listed only in those two cases); `present` (a terminal keeps its account), `unknown` (kae could not tell, or did not count) or `absent` (session) |
| `outcome` | `none` (nothing to do), `planned` (`--dry-run`: would restart or quit), `restarted` (the restart command exited 0 and reported the restart at kae's socket), `restart_unverified` (it exited 0, but its report could not be read or named another socket), `restart_failed`, `restart_pending` (the restart command had not finished at kae's 30 s limit, and kae left it running), `opted_out` (`--no-restart`), `warned` (a warning instead of an action, also when an app `kae app open` started is running), `declined` (the app prompt answered no), `relaunched`, `relaunch_failed` (the quit was observed, `open -b` failed), `quit_timeout` (the app was still running at the deadline), `quit_denied` (macOS refused permission to control the app), `quit_failed` (the quit request failed for another reason) |

A `daemon` entry is present for every codex result whose switch writes the real
codex home, or under `--dry-run` would write it. A `session` entry is
present when the command changes codex's account, or under `--dry-run` would
change it. When a switch counted the terminals (§ kae use Semantics, step 6), it
carries `terminals` with `staying`, `own_login` and `unknown`. It is then `present`
and `warned` when one stays, `unknown` and `warned` when kae could not tell one's
home and none stays, and otherwise `absent` with outcome `none`. Without a count it
is `unknown` and `warned`, without `terminals`. A `desktop_app` entry, listed after the daemon's and before the
sessions', is present under the same condition when the app reads `running` or
`unknown`; an app that is not running, and any app off macOS, has none. Which
`outcome` the app gets under which condition is the table in § kae use Semantics. No entry carries an account, email or plan. Adding the field kept
`schema_version` at `1`.

`profile` is `null` for the tool+account form. `kae add --no-login --json`
uses the same shape with `"captured": true` instead of `"applied"` and no
`backup_id`. Its `residents` is always `[]`: it changes no login and does not
connect to the daemon (§ kae add Semantics). With `--dry-run`, `ok` reflects whether
the plan is valid and `actions` lists what would change.

### Bare `kae use --json` (the idempotent apply report)

The switch report plus a `changed` boolean (no `dry_run`):

<!-- schema: #/$defs/apply_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "changed": false,
  "profile": "main",
  "results": [],
  "preserved": []
}
```

With `--auto`, `preserved` contains `{ "tool": "claude", "account": "side" }`
for each retained selection, in canonical tool order. `profile` names the requested
profile, while `results` covers only shared application targets. A mixed result
does not claim that the requested profile was fully applied. An all-retained run
has `changed: false` and no `backup_id`.

When the profile is applied, `changed` is `true` and `backup_id` / `results`
carry the same per-tool shape as explicit `kae use`. `--quiet` suppresses the
human (text) report only; `--json` still emits the report shown above.

### `kae backup list --json`

<!-- schema: #/$defs/backup_list_report -->
```json
{
  "schema_version": 1,
  "complete": true,
  "issues": [],
  "warnings": [],
  "backups": [
    {
      "id": "20260611T012345Z",
      "created_at": "2026-06-11T01:23:45Z",
      "reason": "switch",
      "tools": ["claude", "codex"]
    }
  ]
}
```

Ordering: newest first. Both `backup list` and `preservation list` include
`complete`, `issues` and `warnings`; the existing normal-row fields are retained.
An invalid or unreadable config adds `config_invalid` to `warnings` but does not
change the exit code. Metadata locations come from HOME/XDG path resolution,
independent of config; lists neither select a backend nor read credential payloads.

An incomplete enumeration exits `1`, retaining readable rows and setting
`complete: false`. Issues contain `code` and, for a particular entry, `entry`:
a `sha256:` digest of the filename, never its raw bytes or a parser error.
Codes are `enumeration_failed`, `metadata_unreadable`, `metadata_invalid` and
`unexpected_entry`. Arrays are `[]` when empty. Human output shows normal rows,
with warnings and incomplete-list diagnostics on stderr. Completeness refers to
metadata enumeration, not payload availability or a concurrent snapshot guarantee.
Pending/deleting preservation records remain normal metadata rows. Rollback,
restore, removal and retention keep their strict checks; a broken newest backup
does not cause rollback to silently select an older one.

### `kae rollback --json`

<!-- schema: #/$defs/rollback_report -->
```json
{
  "schema_version": 1,
  "ok": true,
  "dry_run": false,
  "backup_id": "20260611T012345Z",
  "restored": [
    {"tool": "claude", "artifacts": 2, "residents": []}
  ]
}
```

`kae rollback --dry-run` reports the backup ID and artifact counts before checking
the backend, the current store or superseded credentials; it does not establish
that restoration can succeed.

A rollback that restores codex's live credential reconciles codex's managed daemon
and the ChatGPT app after its locks are released, by the rules of § kae use
Semantics (`--no-restart`, `--yes` and `--dry-run` included), and each `restored`
entry carries the same `residents` array as the switch report.

`restored` counts the backup's own records. Rollback restores **global** live
state, so it ignores a kae-managed isolation env var the way `use` and `add` do:
recorded artifacts carry absolute targets, but the pre-rollback backup and the
cleanup of an artifact the backup never recorded resolve today's adapter specs,
which inside a pinned shell would otherwise follow `CLAUDE_CONFIG_DIR` into the
isolation tree. Restoring a backup taken before an optional artifact existed also
removes that artifact live (it cannot be restored) — for claude that means the
identity cache is cleared and refetched, never left naming the account the
rollback just left. When the tool has moved the credential between its stores since
the backup (codex between `auth.json` and its keyring item under
`cli_auth_credentials_store = "auto"`), the payload is restored into the store the
tool reads **now** rather than the recorded one — restoring the recorded one would
report success while the live session kept the other account. A move between
payload shapes that are not interchangeable cannot be redirected and is refused
with exit `10`, pointing at `kae use` instead. The same redirect applies to the
restores in `kae run -s` and `kae add --restore`, whose child process is the usual
reason the store moved in the first place. A backup that recorded **no** credential
is never redirected: kae leaves the moved-to store alone rather than delete a
credential it has no copy of, and warns on stderr that the restore was partial.

A rollback **says when the credential it restores is already dead**, and restores it
anyway. Going back is what the user asked for; what kae adds is that claude's refresh
token rotates single-use, so once anything refreshed that account after the backup was
taken, the recorded copy is no longer the one that can refresh and "Rolled back to"
would otherwise be a success report for a rejected token. kae warns only when it can
*prove* the finding — an unconditional version of this would fire on every rollback —
and the warning names where the newer copy is, because that decides the remedy: in the
account **snapshot** it survives the rollback untouched, so `kae use <tool> <account>`
applies it; in the **live store** the rollback overwrites it, so only the pre-rollback
backup still holds it (`kae rollback --to <that id>`). When both hold a later copy the
live store wins the message, since that is the one being overwritten.

A recorded credential kae cannot *order* at all is reported in different words, and which
words depends on **why** — the same distinction kae draws for a bound directory's store. A
**tombstone** is reported as what kae read and no more — "carries no usable token, while
… holds one" — and **never** "cannot log in". `Revoked` is derived from the token fields
being empty *or absent*, so a login whose token keys were renamed upstream reads
identically to a tombstone while working perfectly, and the stronger wording would tell
that user to undo a rollback that was fine.
A payload kae cannot **parse** — one whose `expiresAt` no longer decodes,
say — may still be a working login in a shape kae has not been taught, so kae claims only
that it "cannot compare" the two and that it cannot tell which can still refresh. The
remedy is the same in every case, because where the other copy is, is what a user acts on.
A backup that recorded **no** credential is silent: removing the credential is what that
backup says, and nothing is being handed back. Warning only —
stderr, no change to the exit code or the JSON report. This wording is claude's, because it is
the only tool whose rotation has been measured ([ROADMAP.md](ROADMAP.md) § Every
credential copy). For codex kae reports only an older login of the same owner, names the
newer copy and its remedy the same way, and says that the restored login may be unable to
refresh. The snapshot's copy is named unless the live one is later than it. The counterpart on the other side of the same fact: a `kae use` that
switches away does not recapture a live credential its own snapshot supersedes, so
the copy a rollback leaves live cannot be laundered over the newer one.

The **active-account pointer** is restored only when its snapshot is still
captured. A backup's `active_before` keeps the name it had at capture time, so a
rollback across a `kae account rm`/`rename` would otherwise record an account that
no longer exists — `kae status` naming a phantom and the next `kae use <tool>`
failing for want of that snapshot. kae drops the entry for
that tool instead (the same "no active account" state `kae account rm` leaves) and
warns on stderr, naming the account it could not restore. Never fatal and never a
non-zero exit: the credentials are already rolled back, and what was lost is a
label. Existing backups are **not** rewritten when an account is removed or renamed
(see [DATA-MODEL.md](DATA-MODEL.md) § Backups) — the guard is at the restore, so a
backup stays the record of what was true when it was taken.

### `kae env list --json`

<!-- schema: #/$defs/env_list_report -->
```json
{
  "schema_version": 1,
  "profiles": [
    {"tool": "claude", "account": "ci", "vars": ["ANTHROPIC_API_KEY"],
     "updated_at": "2026-06-11T01:23:45Z"}
  ]
}
```

Variable values never appear in any output.

### `kae version --format json`

Template-standard shape: `schema_version`, `tool`, `version`, `major`,
`minor`, `patch`, `contract` (`pre_stable` for v0.x). The report also includes
`capabilities`, an array of stable string tokens for contracts supported by
this kae binary. `kae version --json` returns the same report.

- `codex-terminal-local-v1` advertises the `kae run codex <account>` launch
  contract with `--exec`, `--shared-config`, `--terminal-local` and repeatable
  `--pass-env NAME`. It also covers `--connection-status` with
  optional `--pid` and `--thread` filters and the JSON status and launch refusal
  contracts in [Codex connection status](#codex-connection-status).
- `codex-thread-turn-state-v1` advertises `thread.turn_state` in the JSON
  [Codex connection status](#codex-connection-status) report for `--thread`.
- `codex-terminal-queue-v1` advertises the optional `connections[].queue` in
  [Codex connection status](#codex-connection-status) with both `--pid` and `--thread`.
- `codex-terminal-resume-queue-v1` adds support for reporting `queue` on a
  verified resume before the terminal starts a turn.
- `managed-headless-resume-v1` advertises the process replacement and child
  arguments of [Managed headless resume](#managed-headless-resume).

Check for the token before using the contract. Treat a missing field or token
as no advertised support and ignore unrecognized tokens. Development builds
with the same `version` can advertise different capabilities. Launch readiness
still depends on the host, terminal, installed Codex, configuration and account.

## Human Text

- Summary first: active profile, then a per-tool table. The account tables'
  columns, in order (§ Output Rules):

  | Table | Default | Added by `--full` |
  |---|---|---|
  | `kae` / `kae status` | `Tool / Account / Auth / Credential / Notes` | `Identity` after `Account`, `Driver` before `Auth` |
  | `kae accounts` | `Tool / Account / Active / Credential / Captured` | `Identity` after `Account`, `Driver` after `Active` |
  | `kae ls` Accounts (bare, `account` or a tool target) | `Tool / Account / Global selection / Login ends by` | `Identity` after `Account`, `Driver` after `Global selection`. Replaces `Login ends by` with `Saved credential` and adds `Managed login estimate` when available. |
- `kae` / `kae status` and an unfiltered `kae doctor` leave out the tools not in use:
  no account is registered, selected or globally isolated, and kae found no login it
  can use, which includes a tool whose switching is stopped (§ Exit Codes). One line
  names them and the command that shows them, `kae status --full` or
  `kae doctor <tool>`. Left out are the tool's row and warnings, and doctor's
  `binary_present`, `auth_present`, `driver`, `credential_store`, `unsupported` and
  `upstream_version` findings. Every other finding shows, `env_conflict` and
  `file_mode` among them, and a tool with an `error` finding or a login that could not
  be read is not left out. JSON always carries every enabled tool.
- While no enabled tool has an account, `kae` / `kae status` end with the first step:
  `kae init` and then `kae add <tool>`, or `kae add <tool>` alone once the config
  exists.
- `use --dry-run` prints a `Would switch` plan grouped per tool with the
  patched targets and an explicit `preserved` reminder line.
- Color is semantic only (ok green, warn yellow, error red) and disabled for
  non-TTY or `--no-color` / `NO_COLOR`.

## Localization

kae writes its human output in English or Japanese. **English is normative**: the
English text is the contract, the messages this file and the other contract
documents quote are their English rendering, and a Japanese rendering that
disagrees with the English is a defect resolved toward the English.

**Selection.** The first of these variables that is set to a non-empty value
decides, once per process:

1. `KAE_LANG`
2. `LC_ALL`
3. `LC_MESSAGES`
4. `LANG`

- A value that is `ja`, or that starts with `ja_`, `ja-`, `ja.` or `ja@`
  (`ja_JP.UTF-8`), selects Japanese, compared case-sensitively as locale names are.
  Any other value selects English, and so does none of them being set.
- The deciding variable wins even when it selects English: `LC_ALL=C` gives English
  whatever `LANG` says.
- `KAE_LANG=en` forces English and `KAE_LANG=ja` Japanese whatever the locale, for a
  bug report, an agent or a test. There is no flag or config key for the language.
- kae writes UTF-8 whatever the locale's codeset; `KAE_LANG=en` gives English on a
  non-UTF-8 terminal.

**What is localized** is every line kae writes for a person to read: reports on
stdout, errors, warnings and notes on stderr, prompts and confirmations, the
picker's text, and `--help` and usage text.

**What is never localized** stays as specified in every language:

- **JSON.** Nothing a JSON-mode process writes is localized, its stderr warnings and
  errors and the usage errors raised while parsing its command line included
  (§ Output Rules). A process is in JSON mode when, among kae's own arguments before
  any `--`, it has:
  - `--json` or `-json`, with or without a true value such as `=true`; or
  - `--format` or `-format` given `json`, as `--format json` or `--format=json`.

  The value of another flag and a child command after `--` do not count.
- **Machine lines.** `kae __complete` output, completion scripts, generated files
  (mise fragments and blocks, task descriptions and the `# warning:` comments kae
  writes into them), the `export` lines kae prints for a shell to run, the shell
  functions it prints, and the paths and commands a place lookup prints
  (`--current`, `--at`, the picker's candidates without a terminal).
- **Line prefixes.** `kae:`, `kae: warning:` and `kae: note:` stay English; only the text after the prefix is localized.
- **Tokens and names.** JSON contract tokens, status vocabulary, command and flag
  names, tool, account and profile names, keychain services, variable names and
  paths are inserted verbatim, and so is a usage synopsis (command words, flags and
  placeholders such as `<tool>` and `KEY=VALUE`): only the `usage:` prefix of the
  line is localized. So is kae's `[redacted]` marker. The parenthesised cell words `(missing)`, `(ad-hoc)`
  and `(secret)` are tokens too; the words only a person reads (`present`, `absent`,
  `re-login now`, the days left, warning counts and the `ago` of a subscription
  reading's age) are localized. Subscription window labels and durations
  (`5h`, `2h13m`) are not.
- **Embedded external errors.** Text produced by the OS, an upstream tool or the Go
  standard library appears verbatim.

**One language per line.** A line kae writes is wholly in the selected language
apart from the verbatim parts above. An embedded external cause is quoted whole in
English rather than translated in part.

**Where messages are composed.** kae's own messages are localized wherever they are
composed, those built in packages below the command layer included. A message that
reaches a JSON field or a generated file renders English there (VALIDATION
§ Output language in tests). An error kae never shows a person is not a message
and stays English: one a command replaces with its own message without printing it
(the preservation store's errors, which may carry credential material, and the
daemon probe's WebSocket errors, which it reduces to `unknown`), and a
programmer error that panics at start-up.

**The `flag` package.** The usage block it prints (`Usage of`, `(default ...)`) is
rendered by kae in the selected language, and the flag descriptions are kae's own
messages. The errors `fs.Parse` returns (`flag provided but not defined`, `flag needs
an argument`, `invalid value`) are rendered by kae per kind, never by matching the
standard library's text. An error of a kind kae does not render appears verbatim as
an embedded external error.

**Behavior does not depend on the language.** Exit codes, the split between stdout and stderr, which warnings appear and when, redaction, the answers a prompt accepts (`y`, `yes`, a menu number) and every JSON byte are the same in both. Layout can differ: a table whose localized headers are wider switches to the block form at a different terminal width. Japanese text follows the display-width layout of § Output Rules.

Japanese documentation is available in [README.ja.md](../README.ja.md),
[PRODUCT.ja.md](PRODUCT.ja.md) and [GUIDE.ja.md](GUIDE.ja.md); it does not affect
which language kae prints. The English contract documents own detailed behavior.
Japanese terms, style and the characters Japanese strings may use are in
[L10N-JA.md](L10N-JA.md).
Update affected Japanese usage guidance in the same change as its English source,
retaining commands, flags and JSON tokens verbatim.


## Global mise integration ownership

The global `conf.d/kagikae.toml` holds recognized completion and isolated
settings together. Completion updates preserve isolated settings; shared teardown
removes isolated settings and keeps completion. Auto and account lifecycle checks
compare the isolated portion against `state.synced`. Unknown owned-file content
is refused before isolated preparation rather than silently replaced.

The directory is `MISE_CONFIG_DIR`, falling back to the XDG mise directory.
Migration reads `MISE_GLOBAL_CONFIG_FILE` when set, otherwise that directory's
`config.toml`. Completion refresh/install moves exact generated current or legacy
blocks, preserving other source bytes, permissions and symlinks. A customized
source block is untouched by refresh and refused by explicit installation.

Writers share the state lock. Migration records shell and source/destination paths
under the state directory before removing the old block, then writes the combined
fragment. Ordinary destination failure attempts to restore an unchanged source;
the journal remains for retry. A crash between writes can temporarily leave
completion absent; `kae completion --refresh` resumes the recorded migration.
It reports success only after removing the journal. Conflicting registrations,
invalid journals and changed paths require explicit resolution. Migration does
not contain credential payloads or copy global config content into its journal.
