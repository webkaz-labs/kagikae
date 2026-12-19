# kagikae

English | [日本語](README.ja.md)

`kae` switches saved accounts for AI coding CLIs while keeping your working setup.
For example, keep a `main` and a `side` account for Claude Code and Codex, switch
between them with one command, or give one project directory its own account,
while skills, hooks, memory, MCP configuration and sessions stay where they are.

Supported adapters cover Claude Code, Codex CLI, Antigravity, OpenCode
and GitHub Copilot CLI. Cursor CLI and Grok Build are out of scope for now.
Available modes and platforms differ; see [Tool Support](#tool-support) before
choosing a workflow.

## Why kae?

- **Switch without losing your setup.** By default kae changes only the
  allowlisted authentication artifacts; everything else in the tool's home is shared.
- **An account per project.** Bind a directory or a git worktree to an account, or
  run one process under another account, so several accounts can work at once.
- **One place to check accounts.** See each account's login state and
  subscription quota, re-login, and roll back a switch, from the terminal or the
  macOS menu-bar app.

## Concepts

| Term | Meaning |
|------|---------|
| Account | One saved login of one tool, named by you (`claude main`, `codex side`). `kae add` registers it. |
| Profile | A set of accounts, one per tool, switched together (`main` = `claude main` + `codex main`). |
| `use` / `pin` / `run` | The three scopes: `use` switches globally, `pin` binds the current directory (through [mise](https://mise.jdx.dev)), `run` starts one process under an account. |
| Shared / isolated / tree | `-s` (default) shares settings and sessions with your real home and switches only the login. `-i` uses a private home. `-t` (`pin`, Claude only) keeps one private home for a directory tree across account switches. |
| Managed login | For Claude on macOS, the login kae keeps for each account. Switching points Claude at it instead of copying a login (elsewhere a switch copies the saved login); `kae relogin claude <account>` enrolls and renews it. |

[docs/CONTEXT.md](docs/CONTEXT.md) defines the full vocabulary.

## Install

CLI only, latest release to `~/.local/bin/kae` (checksum-verified):

```bash
curl -fsSL https://raw.githubusercontent.com/webkaz-labs/kagikae/main/scripts/install.sh | sh
```

To pin a release or choose another directory:

```bash
curl -fsSL https://raw.githubusercontent.com/webkaz-labs/kagikae/main/scripts/install.sh |
  sh -s -- --version vX.Y.Z --install-dir ~/.local/bin
```

Menu-bar app (macOS, Apple Silicon; a release that lists `kagikae-X.Y.Z.zip`
in its `checksums.txt`): it is ad-hoc signed, with no Developer ID or
notarization, and these two paths install it without the quarantine attribute
that makes macOS block it. Add `--with-app` to the `install.sh` command above
(app in `~/Applications`), or with mise run
`mise x packslip:github.com/webkaz-labs/kagikae/desktop@X.Y.Z -- kagikae-desktop-install`,
which installs the app and `kae` together. If you downloaded the ZIP in a
browser, run `xattr -dr com.apple.quarantine ~/Applications/kagikae.app` or use
System Settings, Privacy & Security, Open Anyway. A Mac whose Gatekeeper is
restricted to App Store apps by MDM cannot use any of these, and Intel Macs are
unsupported. An update may be treated as a new app, so macOS can ask for its
privacy permissions again.

Managed with [mise](https://mise.jdx.dev), using the signed Packslip distribution
from v0.21.0 (minimum tested mise: 2026.9.3). Replace `X.Y.Z` with the
[latest release](https://github.com/webkaz-labs/kagikae/releases/latest):

```bash
mise use -g packslip:github.com/webkaz-labs/kagikae@X.Y.Z
kae version
kae init
```

From source with Go: `go install github.com/webkaz-labs/kagikae@latest` (the binary
is named `kagikae`; alias it to `kae`).

CLI and [menu-bar app](#menu-bar-app-macos) (macOS, from source; needs mise and the
macOS SDK). Published releases currently provide the CLI only:

```bash
git clone https://github.com/webkaz-labs/kagikae.git && cd kagikae && mise run install
```

Use `mise run install --cli-only` there for the CLI alone.

`kae` needs the official tool CLIs themselves for logging in — it snapshots and
restores what they create. Updates, signer checks, platform selection, the mise
lifecycle and migration from the GitHub backend are in
[docs/CLI.md](docs/CLI.md) § Installation and updates.

## Quick Start

```bash
kae init                       # create config
kae doctor                     # check environment and live auth

# register accounts (official login flow + snapshot; or --no-login to snapshot
# the login you are already on). The account name is optional — kae auto-detects
# it from the live login identity:
kae add claude main            # register the first account explicitly
kae add claude side            # register a second account explicitly
# Claude on macOS: enroll each account's managed login, which switches use
kae relogin claude main
kae relogin claude side

# build profiles after accounts are registered:
kae profile set main claude main
kae profile set side claude side
kae profile default main       # used when a command names no profile (pin, use, mise hooks)

# switch now (global):
kae use main                   # every tool in the "main" profile (alias: kae u)
kae use claude side            # one tool

kae ls                         # accounts, profiles and the places tools read here
kae                            # what is active
kae rollback                   # undo the last switch
```

Then keep launching the official `claude` and `codex` commands. `claude`
follows the account `kae use` selected, and so does `codex` while its
`daemon_auto_start` is on. A Codex session outside the managed daemon
(`--no-daemon`, or automatic start off) keeps the account it started with
([Ordinary claude and codex launches](docs/CLI.md#ordinary-claude-and-codex-launches)).

To add another tool, capture it separately (for example, `kae add --no-login
codex main`) and add that tool to the profile with `kae profile set main codex
main`. Use `kae add --no-login` only after verifying the existing live login
belongs to the account being captured.

If something looks off after a switch:

- Codex's managed daemon and the ChatGPT desktop app can keep the previous
  account; `kae use` restarts such a daemon and asks before relaunching the app
  ([§ kae use Semantics](docs/CLI.md#kae-use-semantics)).
- `kae use --dry-run` previews a switch. `kae rollback` restores a global backup;
  `kae backup list` and `kae rollback --to <backup-id>` pick another one
  ([§ `kae rollback --json`](docs/CLI.md#kae-rollback---json)).
- When a login expires, `kae relogin <tool> <account> --dry-run` shows which store
  needs it; for Claude on macOS, `kae relogin claude <account>` renews the account's managed
  login ([§ kae relogin Semantics](docs/CLI.md#kae-relogin-semantics)). On macOS you
  can enable [automatic login maintenance](docs/CLI.md#automatic-login-maintenance).
- Rollback and preservation restore recover saved bytes; they do not renew a login.
  For uncertain states, follow [Recovery guidance](docs/CLI.md#recovery-guidance).

## Pin a Directory

```bash
cd ~/code/side-project
kae pin side                   # this directory now uses the side profile
                               # (shared: settings/sessions shared; the credential
                               # and the account name it displays are private)
mise trust                     # mise refuses untrusted configs; its error
                               # between pin and trust is expected
```

Inside the bound directory (with [mise](https://mise.jdx.dev) activated) claude
and codex run as the `side` accounts. `kae pin` writes a kae-owned mise
fragment (`.config/mise/conf.d/kagikae.toml`) and `./.config/<tool>` links to the
tool's store, both kept out of `git status`; your `mise.toml` is never touched.
Read [docs/SECURITY.md](docs/SECURITY.md) § Store links in a bound directory before
binding a directory that something else syncs. Variants:

```bash
kae pin -i side                # isolated: nothing shared with the real home
kae pin -t side                # tree (claude only): one private home for this tree
kae pin --dry-run side         # preview
kae pin claude main            # re-bind one tool in this dir (sessions/settings kept)
kae unpin                      # remove the binding
kae use -i main                # global isolated home; `kae use -s main` tears it down
```

[docs/CLI.md](docs/CLI.md) § kae pin and mise init Semantics has every variant.

### One account per worktree

A binding belongs to a *directory*, and a `git worktree` is one more directory —
so each worktree of a repository can run a different account, which is what you
want when several agents work the same repository at once:

```bash
git worktree add ../main-app-review -b review
cd ../main-app-review && kae pin side   # this worktree only
kae ls --pins                           # every bound directory, from anywhere
```

`kae status` answers for the directory you are standing in; `kae ls --pins` lists
every current binding. Claude bindings for the same account share its credential
store ([ADAPTERS.md](docs/ADAPTERS.md) § Per-account credential store).

To reach the directories a tool reads here, list its places and print one path,
move there, or open it:

```bash
kae ls claude                          # its accounts, user level, session directory, project levels
cd "$(kae ls claude --current)"        # the bound store claude uses here
kae cd claude                          # the same move, through the kae shell function
kae open repo                          # the repository root, in the file manager
kae cd                                 # no target: choose among every place in the picker
```

`kae cd` needs the kae shell function that [shell completion](#shell-completion)
defines. See [docs/CLI.md](docs/CLI.md) § kae ls Semantics and § kae open and kae cd Semantics.

## Run One Process

```bash
# open Claude with another login while keeping your usual settings and sessions:
kae run claude side            # changes only this Claude launch
kae run -i claude side         # ⇒ runs `claude` in an isolated home
kae run -s claude side         # real home; on macOS this run's claude gets side's managed login and its own config dir

# run a specific command with the selected account's private login:
kae run codex main -- codex exec "go test ./..."

# every tool of a profile at once (a lone name is a profile, as in kae use):
kae run main -- mise run test

# API-key profiles, injected into the child process only:
kae env set claude ci ANTHROPIC_API_KEY      # value read from stdin
kae run --env claude ci -- claude -p "review this"
```

For concurrent sessions under different accounts, use `kae run -i`,
`kae run claude <account>`, or bind each directory with `kae pin`.
`kae run --resume <uuid> claude side` continues a saved conversation under another
account. See [the run contract](docs/CLI.md#kae-run-semantics),
[a second Codex on one account](docs/CLI.md#a-second-codex-on-one-account) and
[session handoff options](docs/CLI.md#resume-a-conversation-under-another-account).

Automatic hooks (`kae use --auto --quiet` from mise) need a profile: set
`kae profile default main`, or use `kae use --auto -P main --quiet`
([§ kae pin and mise init Semantics](docs/CLI.md#kae-pin-and-mise-init-semantics)).

## Menu-bar App (macOS)

The menu-bar app is a window onto the same `kae`: it uses the same account
inventory as the CLI and runs its bundled `kae`, built from the same checkout, for
its readings and actions. It shows Overview, the quota outlook and management, and starts Claude and
Codex re-logins from an account row's key. In Settings, choose the background for
Overview and management, and whether the menu bar shows only the logo or also
account quota. Reopening a window rechecks stale or missing information; Cmd+R
refreshes the current management tab.

It is macOS-only and installed from source (see [Install](#install)). Reopen it from
Finder. See the
[menu-bar quick start](desktop/README.md#macos-menu-bar-quick-start) for
prerequisites and updates.

## Common Commands

| Command | Purpose |
|---------|---------|
| `kae` / `kae status` (`kae s`) | Show what is active per tool, with subscription windows when a reading exists (`16% (2h13m)`: used, time to reset). `-f`/`--full` adds identity, driver, exact reset times and reading ages ([listing rules](docs/CLI.md#subscription-windows-in-listings)). |
| `kae use <profile\|tool account>` (`kae u`) | Switch globally (`-i` isolated; automatic hooks use `--auto --quiet`). |
| `kae pin [<profile>]` (`kae p`) | Bind the current directory (`-i` isolated, `-t` tree). |
| `kae unpin [--purge]` | Remove the directory binding; `--purge` also deletes its per-directory keychain credentials ([§ `kae unpin --json`](docs/CLI.md#kae-unpin---json)). |
| `kae run <tool> <account> [-- <cmd>]` (`kae r`) | Run one process under an account (`-s`/`-i`/`--env`). |
| `kae add <tool> [<account>]` | Register an account (login flow, or `--no-login`). `--restore` puts the previously live login back after capturing. |
| `kae relogin [<tool> [<account>]]` | Log in again to the current launch, binding or global account ([target selection](docs/CLI.md#kae-relogin-semantics)). |
| `kae approve claude [<from> <to>]` | Write account-move approvals for registered Claude accounts, so an open conversation in the same organization continues after a global switch without Claude's account choice ([§ kae approve Semantics](docs/CLI.md#kae-approve-semantics)). |
| `kae ls [<target>]` | Accounts, profiles and places; `--pins` lists bound directories; `--current` / `--at N` print one path. |
| `kae open` / `kae cd [<target>]` | Open a place in the file manager, or move the shell there (`--pick` for the picker). |
| `kae sessions claude\|codex [--json]` | List running sessions and whether they adopted a switch ([§ kae sessions Semantics](docs/CLI.md#kae-sessions-semantics)). |
| `kae quota watch / history / clear --yes` | Collect quota forecasts, read retained statistics, or delete them. |
| `kae statusline claude` | Opt in to Claude's statusline usage input (`--diagnose`, `--warning-only`). |
| `kae app open codex [<account>]` / `list` / `rm` | macOS: open the ChatGPT app with another saved codex account ([§ kae app Semantics](docs/CLI.md#kae-app-semantics)). |
| `kae account rm\|rename` | Delete or rename a captured account. |
| `kae profile list\|save\|set\|unset\|rm\|default` | List and manage profiles without editing TOML. |
| `kae env set\|...` | Manage API-key env profiles for `run --env`. |
| `kae preservation list / restore / rm` | Manage preserved original-store credentials. |
| `kae rollback` | Undo the last switch from its backup. |
| `kae doctor` (`kae d`) | Check environment, live auth, and credential health. |
| `kae completion <shell>` | Print or `--install` shell completion. |
| `kae mise init` | Generate mise tasks / completion for a project. |
| `kae uninstall` | Remove kae's integrations and, when recorded, its binary. |
| `kae version` (`kae -v`) | Print the CLI version. |

Commands that return reports support `--json`; completion scripts, interactive
flows and passthrough child output have their own contracts. See
[docs/CLI.md](docs/CLI.md) for every flag, report schemas and exit codes. The
version report labels v0.x as `pre_stable`; deterministic output is not a promise
of a frozen v1 API.

## More Features

- **Companion auth.** Bind `git` identity, `gh` and Cloudflare tokens, and
  `KUBECONFIG` to a profile, delivered through `kae pin` without capturing their
  credentials. `kae companion show` lists what takes effect in each bound directory
  ([ADAPTERS-COMPANION.md](docs/ADAPTERS-COMPANION.md)).

  ```bash
  kae companion add main git email=you@example.com name="Your Name"
  kae companion add main gh GH_TOKEN     # value read from stdin (kept in the secret store)
  kae pin main                           # the bound directory now commits and gh's as `main`
  ```

- **Quota and forecasts.** `kae quota codex` and `kae quota claude` check one login
  once; `kae quota list` and `kae quota pick` read saved quota and recommend an
  account; `kae quota watch` collects readings every ten minutes for conditional
  forecasts ([§ kae quota Semantics](docs/CLI.md#kae-quota-semantics)).
- **Claude statusline.** Set `statusLine.command` to `kae statusline claude` to use
  Claude Code's statusline input as a local usage source; kae never edits settings
  ([Claude statusline input](docs/CLI.md#claude-statusline-input)).
- **Sessions after a switch.** `kae sessions claude --json` and
  `kae sessions codex --json` show whether open conversations adopted the new login
  ([session adoption](docs/CLI.md#session-adoption-after-a-switch)).
- **ChatGPT apps per account.** On macOS, `kae app open codex side` opens the
  ChatGPT app with `side` beside the shared one.

## Shell Completion

`kae completion <bash|zsh|fish>` prints a **dynamic** completion script that
offers live profiles, accounts, tools and flags. Register it once, either from your
shell rc:

```bash
# ~/.zshrc (or ~/.bashrc); fish: kae completion fish | source
eval "$(kae completion zsh)"
```

Sourcing it this way (or through the mise hook) also defines the **kae shell
function**, which runs `kae cd` in your shell. Or install a completion file
interactively (the file holds the completion alone):

```bash
kae completion zsh --install
```

`mise run install` and `scripts/install.sh` refresh registered files after an
update; after a plain `go build`, run `kae completion --refresh`. See
[docs/CLI.md](docs/CLI.md) § Shell completion and § Keeping completion current.

> **zsh: completion installed but not showing?** zsh caches its completion
> index in a *compdump*; a newly added function will not load until that cache
> is rebuilt. Remove it and re-run `compinit`, then open a new shell:
>
> ```bash
> rm -f "${ZSH_COMPDUMP:-$HOME/.zcompdump}" && autoload -Uz compinit && compinit
> ```

## Configuration

Most workflows need only profiles. The config lives at:

```text
${XDG_CONFIG_HOME:-~/.config}/kagikae/config.toml
```

Profiles bundle per-tool accounts:

```toml
default_profile = "main"

[profiles.main.accounts]
claude = "main"
codex = "main"

[profiles.side.accounts]
claude = "side"
```

List them with `kae profile list`; manage them with `kae profile save|set|unset|rm|default` or `kae edit`. Full
schema: [docs/DATA-MODEL.md](docs/DATA-MODEL.md).

kae prints its human output in Japanese or English according to the locale.
`KAE_LANG=en` gets English back whatever the locale, for example for a bug report;
`KAE_LANG=ja` forces Japanese. `--json` output, completion and generated files are
always English. The selection rules are in [docs/CLI.md](docs/CLI.md#localization).

## Tool Support

`kae` switches the credential each tool actually uses, and preserves the rest.
The per-tool switched/preserved allowlist is the normative contract in
[docs/ADAPTERS.md](docs/ADAPTERS.md). Which tool is in which tier is normative in
[docs/PRODUCT.md](docs/PRODUCT.md) § Tool Tiers:

- **Tier 1** targets the full surface, subject to capability guards: global
  switching, global isolated homes, the per-directory binds, identity switching
  and drift detection.
- **Tier 2** gets global switching (`kae use`), `kae run --env`, backup/rollback,
  `kae doctor`, and identity detection where the tool exposes one. No `kae pin` and
  no `-i`. A tier never relaxes a safety rule.

| Tool | Switches | Login identity for `kae add` |
|------|----------|------------------------------|
| Claude Code (`claude`) | macOS: the `CLAUDE_SECURESTORAGE_CONFIG_DIR` entry in the `env` of `~/.claude/settings.json`, naming the account's managed login ([§ kae use Semantics](docs/CLI.md#kae-use-semantics)); Linux and other platforms: `/claudeAiOauth` in `~/.claude/.credentials.json`. Both: `/oauthAccount` in `~/.claude.json` (identity only, pointer patch) | `~/.claude.json` `oauthAccount.emailAddress` |
| Codex CLI (`codex`) | `CODEX_HOME/auth.json`, or this codex home's `Codex Auth` keychain item (`cli_auth_credentials_store = "keyring"`, or `"auto"` once the item exists) | `id_token` email / `account_id` |
| Antigravity CLI (`agy`) | nothing for now: switching is stopped because agy 1.5.x syncs its token between the Keychain item and a fallback file, which kae has not verified; every switching command exits `5` and a profile skips it with a warning | — |
| OpenCode (`opencode`) | nothing for now: switching is stopped because OpenCode 2.5.1 moved its credentials into a database kae has not verified; every switching command exits `5` and a profile skips it with a warning | — |
| Cursor CLI (`cursor-agent`) | out of scope for now: the adapter remains in the CLI but is unmaintained and hidden from the Desktop app | `cursor-agent status` email |
| GitHub Copilot (`copilot`) | `/lastLoggedInUser` in `$COPILOT_HOME/config.json`, default `~/.copilot/config.json` (all platforms) | `lastLoggedInUser.login` |

One account per tool at a time globally: running different accounts of the same
tool at once needs `kae pin`, `kae run` or `kae use -i`. Codex per-directory
keyring binding remains disabled pending its live capability check. opencode and agy
are unsupported everywhere for now. Linux support for a binary does not imply support
for every adapter.

| Platform | Status |
|----------|--------|
| macOS | Release binaries for Apple silicon (arm64); Intel (amd64) is unsupported from v0.24.0. Adapter-specific capability guards apply. |
| Linux | Release binaries available; libsecret or file backend, with adapter-specific limitations. |
| Windows | No release binaries; see [docs/ROADMAP.md](docs/ROADMAP.md) for deferred platform work. |

## Safety and Troubleshooting

- A saved credential can be reused only while the upstream service accepts it.
  Capture is not a promise of permanent login: expiry, revocation and refresh can
  require a new login. Backups recover saved bytes, not upstream token validity.
- Shared switching patches only the declared authentication artifacts. Mixed-state
  files use allowlisted JSON pointers rather than whole-file replacement. On macOS a
  Claude switch copies no saved login: it writes one `env` entry in
  `~/.claude/settings.json` naming the account's managed login, which
  `kae relogin claude <account>` enrolls. Elsewhere it copies the saved login.
- Secrets use macOS Keychain or Linux libsecret, or an explicitly selected file
  backend. Normal reports redact credential bytes; account names, identities and
  paths still need review before sharing.
- Global switches take backups; original-store preservation is a separate recovery
  mechanism ([§ kae preservation Semantics](docs/CLI.md#kae-preservation-semantics)).
  Both have admission and restoration conditions.
- Locks coordinate kae operations, not an upstream process's own refresh.
  Concurrent sessions should use the documented isolation workflow.
- Freshness reports describe what kae can observe. Unknown does not mean invalid,
  and a saved or restored credential is not guaranteed to remain usable.

When something looks wrong, start with the unfiltered health report so bound
directories and their bindings are included:

```bash
kae doctor --json
kae status --json
kae version
```

`kae backup list --json` and `kae preservation list --json` also work with an
invalid config. Before sharing output, redact identity or email values, account and
preservation IDs, absolute paths and other private metadata; do not attach raw JSON
or credential output. Read [Recovery guidance](docs/CLI.md#recovery-guidance)
before recapturing or restoring uncertain credentials, and
[SECURITY.md](docs/SECURITY.md) for the mutation, subprocess and concurrency boundaries.

## Uninstall

Preview removal with `kae uninstall --dry-run`; use `--dir ~/code/side-project`
for additional project locations. Apply the confirmed plan interactively, or use
`kae uninstall --yes`. It removes recognized generated integrations and, last,
the running direct-install binary when its installation receipt still matches.
Mise-managed and unrecorded executables receive manual removal guidance.
Configuration, credentials, snapshots, backups, working stores and removal
history remain. See [docs/CLI.md](docs/CLI.md) § kae uninstall Semantics for
recovery and scope.

## Documentation

日本語: [README](README.ja.md) · [製品概要](docs/PRODUCT.ja.md) ·
[利用ガイド](docs/GUIDE.ja.md)。These are localized user-facing guides; the English
contract documents below own detailed behavior.

Using kae:

| Document | Read it when |
|----------|--------------|
| [docs/PRODUCT.md](docs/PRODUCT.md) | you want the scope, the modes and the [target Claude and Codex workflow](docs/PRODUCT.md#target-account-workflow) |
| [docs/CLI.md](docs/CLI.md) | you need a command's flags, output, JSON, exit codes or recovery steps |
| [desktop/README.md](desktop/README.md) | you install or use the menu-bar app |
| [docs/CONTEXT.md](docs/CONTEXT.md) | a term is unclear |

Contracts and maintenance:

| Document | Purpose |
|----------|---------|
| [docs/ADAPTERS.md](docs/ADAPTERS.md) | Per-tool switched/preserved contract. |
| [docs/ADAPTERS-COMPANION.md](docs/ADAPTERS-COMPANION.md) | Companion-auth (git/gh/cloud CLI) switched/preserved contract. |
| [docs/CREDENTIAL-RULES.md](docs/CREDENTIAL-RULES.md) | Rules for writing, harvesting, attributing, ordering and deleting a credential copy. |
| [docs/DATA-MODEL.md](docs/DATA-MODEL.md) | Config, snapshots, state, backups, secrets, and the JSON status vocabulary. |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Package layout and boundaries. |
| [docs/SECURITY.md](docs/SECURITY.md) | Safety rules and secret handling. |
| [docs/SCOPE-MODEL.md](docs/SCOPE-MODEL.md) | Why the scope/isolation model is shaped the way it is. |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Later phases, and the near-term work order. |
| [docs/RELEASE.md](docs/RELEASE.md) | The release process, and where a shipped release's record is. |
| [docs/VALIDATION.md](docs/VALIDATION.md) | Pre-commit checks, smoke blocks and release-only smokes. |
| [docs/ACCEPTANCE.md](docs/ACCEPTANCE.md) | Real-machine release checks and where their results are recorded. |

## Development

```bash
mise run check        # see mise.toml [tasks.check] for what it depends on
git diff --check
```

Choose the pre-commit gate using [AGENTS.md](AGENTS.md) § Validation.
[docs/VALIDATION.md](docs/VALIDATION.md) describes what CI covers.

## License

[MIT](LICENSE)
