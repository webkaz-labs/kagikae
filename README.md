# kagikae

English | [日本語](README.ja.md)

`kae` switches saved accounts for AI coding CLIs while keeping the working
setup shared by default. Use a profile to switch several tools together, or bind
a project directory to an account where the tool supports isolation.

Supported adapters cover Claude Code, Codex CLI, Antigravity, OpenCode, Cursor CLI
and GitHub Copilot CLI. Available modes and platforms differ; see
[Tool Support](#tool-support) before choosing a workflow.

## Why kae?

Keep skills, hooks, memory, MCP configuration and sessions while changing the
allowlisted authentication artifacts. Explicit isolated modes provide private
homes when you need separate working environments.

A saved credential can be reused only while the upstream service accepts it.
Capture is not a promise of permanent login: expiry, revocation and refresh can
require a new login. Backups recover saved bytes, not upstream token validity.

## What stands out

- Global account switching with `kae use` and multi-tool profiles.
- Directory bindings and isolated processes for supported tools.
- Opt-in git, gh and cloud companion configuration for a bound directory.
- Backups, original-store preservation, diagnostic reports and dynamic completion.
- A standalone Go executable. Optional macOS login maintenance runs as a user job.
  Official CLIs and the selected
  secret backend are still required for the workflows that use them.

## Install

On macOS, run `mise run install` from the source checkout to install the CLI
and start the native menu-bar app. Published mise installs currently provide the CLI.
Use `mise run install --cli-only` on a Mac where you only need the CLI.
See the [menu-bar quick start](desktop/README.md#macos-menu-bar-quick-start)
for prerequisites and how to open the app again. In Settings, choose the
background for Overview and management, and whether the menu bar shows only
the logo or also displays account quota.
Reopening Overview, the quota outlook or management rechecks stale or missing
information. Press Cmd+R in management to refresh the current tab.

CLI-only shell install (latest release, checksum-verified):

```bash
curl -fsSL https://raw.githubusercontent.com/webkaz-labs/kagikae/main/scripts/install.sh | sh
```

This installs the latest GitHub release to `~/.local/bin/kae` and verifies the
release checksum before copying. To pin a release or choose another directory:

```bash
curl -fsSL https://raw.githubusercontent.com/webkaz-labs/kagikae/main/scripts/install.sh |
  sh -s -- --version vX.Y.Z --install-dir ~/.local/bin
```

Managed with [mise](https://mise.jdx.dev), using the signed Packslip distribution
from v0.21.0 (minimum tested mise: 2026.9.3). Replace `X.Y.Z` with the
[latest release](https://github.com/webkaz-labs/kagikae/releases/latest):

```bash
mise use -g packslip:github.com/webkaz-labs/kagikae@X.Y.Z
kae version
kae init
```

Mise verifies the signed manifest and selected archive. Inspect accepted signers
with `mise packslip pins`; investigate verification failures without forgetting
pins or changing release-age/lockfile policies. Earlier releases use
`mise use -g github:webkaz-labs/kagikae@vX.Y.Z`; they have no Packslip bundle.
The Packslip manifest selects macOS on arm64 and GNU/Linux on amd64/arm64;
releases before v0.24.0 also select macOS on amd64. Its Linux selection does not
cover musl; direct archives remain a separate installation path.

From source with Go (builds the binary as `kagikae`; alias it to `kae`):

```bash
go install github.com/webkaz-labs/kagikae@latest
```

To update an existing install, repeat the corresponding source-specific command
with the desired release version (the shell installer accepts `--version`; mise
accepts a new exact version). After installing, check which binary the shell will
run:

```bash
command -v kae
kae version
```

If the installer placed `kae` in `~/.local/bin` and that directory is not on
`PATH`, add it to the shell configuration before running the check. The shell
installer refreshes already-registered completion files; after a mise-managed
update or a local build, run `kae completion --refresh` if kae-managed files need
refreshing. With mise 2026.9.3 activated, Packslip completion loaders follow the
selected installation. Remove competing kae refresh hooks or static registrations.
For manual loading in bash/zsh:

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
(honor `MISE_CONFIG_DIR` or your XDG config root):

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

Prebuilt archives and `checksums.txt` for macOS (arm64) and Linux (amd64/arm64)
are on [GitHub Releases](https://github.com/webkaz-labs/kagikae/releases); release
assets carry build-provenance attestations. Intel Macs (darwin/amd64) are not
supported from v0.24.0: those releases ship no darwin/amd64 archive, and the
shell installer refuses them there; a source build with `go install` is not
tested there. Earlier releases keep their published darwin/amd64 archives.
Windows is not built yet ([docs/ROADMAP.md](docs/ROADMAP.md)).

`kae` needs the official tool CLIs themselves for logging in — it snapshots and
restores what they create.

Preview removal with `kae uninstall --dry-run`; use `--dir ~/code/side-project`
for additional project locations. Apply the confirmed plan interactively, or use
`kae uninstall --yes`. It removes recognized generated integrations and, last,
the running direct-install binary when its installation receipt still matches.
The official installer and `mise run install` record receipts from v0.21.0.
Mise-managed and unrecorded executables receive manual removal guidance; a
pending binary step or customized integration keeps the result incomplete.
Configuration, credentials, snapshots, backups, working stores and removal
history remain. Inspect custom shell code and open a new shell afterward.
See [docs/CLI.md](docs/CLI.md) § kae uninstall Semantics for recovery and scope.

## Quick Start

Two verbs by scope: **`use`** switches globally, **`pin`** binds the current
directory. Add **`-i`** for an isolated (private) home, or keep the default
**`-s`** (shared with your real home); `pin` also takes **`-t`** (tree: one private
home for the directory's tree, kept across account switches). **`run`** wraps one
process.

```bash
kae init                       # create config
kae doctor                     # check environment and live auth

# register accounts (official login flow + snapshot; or --no-login to snapshot
# the login you are already on). The account name is optional — kae auto-detects
# it from the live login identity:
kae add claude main            # register the first account explicitly
kae add claude side            # register a second account explicitly

# build profiles after accounts are registered:
kae profile set main claude main
kae profile set side claude side
kae profile default main       # default used by automatic hooks

# switch now (global):
kae use main                   # every tool in the "main" profile (alias: kae u)
kae use claude side            # one tool

kae ls                         # accounts, profiles and the places tools read here
kae                            # what is active
kae rollback                   # undo the last switch
```

To add another tool, capture it separately (for example, `kae add --no-login
codex main`) and add that tool to the profile with `kae profile set main codex
main`.

codex's managed daemon may keep using its previous credential. When `kae use`,
`kae add` or `kae rollback` leaves it holding another account or
none, kae restarts it
afterwards and says so on stderr. `--no-restart` turns that into a warning, and so
does the mise enter hook (`kae use --auto`), even with `--yes`, and `--dry-run`
notes the restart it would make instead. None of those three connects to the
daemon: each gives its warning or note whenever the command changes codex's
account while a daemon is there. `kae add --no-login` leaves the live login
as it is, so it leaves the daemon alone. When the command changes codex's
account, `kae use` counts the open codex terminals outside the managed daemon, which
keep the account they started with. One moves to the live account when you exit it
once its turn ends and, in the same directory, run
`codex --no-daemon resume <session-id>`. A terminal started with `kae run` is
counted apart and keeps its account as intended. When kae cannot count, and after
`kae add` and `kae rollback`, a fixed warning says that such sessions may keep using
the previous account ([docs/CLI.md](docs/CLI.md) § kae use Semantics, § kae add
Semantics). The ChatGPT desktop app may also keep using its previous account. When the
command changes codex's account and the app is running (macOS), kae asks on the
terminal whether to quit and relaunch it, default No, because tasks running in it are
interrupted. `--yes` answers yes without asking, so a script that already passes
`--yes` quits a running app. `--no-restart`, the enter hook and `--dry-run` leave the
app running with a warning or a plan, even with `--yes`, and so does a run without a
terminal or with `--json` unless it passes `--yes`. While a ChatGPT app opened with
`kae app open` is running, kae neither quits nor opens the app and warns instead.
`kae doctor` warns when codex has
moved the daemon's socket where a switch cannot find it, and `kae doctor --yes` also
when the daemon holds another account than the live credential or none, or when kae
cannot read which one it holds; doctor itself never restarts it.

`kae use` backs up the live artifacts it is about to change; `kae rollback`
restores a selected restorable global backup. `kae use --dry-run` previews its
planned artifact changes.
`kae rollback --dry-run` reports the backup ID and artifact counts before checking
the backend, current store or superseded credentials; it does not establish that
restoration can succeed. A rollback goes back
even when the credential it restores has since been superseded — claude invalidates
older copies of a login when it refreshes — but it says so first, and names where the
newer copy still is ([docs/CLI.md](docs/CLI.md) § `kae rollback --json`).

If the default rollback has no target, inspect `kae backup list` and use
`kae rollback --to <backup-id>` for an explicit global backup. A preservation
record is a separate original-store recovery path: use `kae preservation list`
then `kae preservation restore <id>`; it never redirects to the global home
([docs/CLI.md](docs/CLI.md) § kae preservation Semantics).

For expired authentication, first confirm which account and store need attention.
For Claude and Codex, `kae relogin <tool> <account> --dry-run` previews the
store scope and observed use. If several stores qualify, select one with
`--scope`. On macOS, [verify a Codex browser login](docs/CLI.md#codex-browser-login-verification)
with `kae relogin codex <account> --verify-browser`, or [check a Claude browser login](docs/CLI.md#claude-browser-login-verification)
with `kae relogin claude <account> --verify-browser`.
On macOS, `kae relogin <tool> <account> --setup-browser` opens a
[dedicated Chrome profile](docs/CLI.md#set-up-a-dedicated-chrome-profile)
for a registered Claude or Codex account.

Inside a Codex shared-config launch, `kae relogin` or `kae relogin codex`
selects the launched account after verifying its managed store.
In other contexts, `kae relogin <tool>` logs in again as the bound account
inside a bound directory and as the tool's active global account elsewhere.
On macOS, `kae relogin claude <account>`, inside a bound directory as well, approves and
selects the account's managed login, which every Claude using the account reads,
ordinary terminals included; it is the one Claude re-login kae names. For kae's
current Claude account it also points ordinary terminals at that login when the
Claude user settings do not name one yet. Use
`kae relogin claude <account> --scope directory` or `--scope global` to require
the corresponding current store. See
[Named Claude relogin](docs/CLI.md#named-claude-relogin) and
[Claude shared-config relogin](docs/CLI.md#claude-shared-config-relogin).
The [Native account guide](desktop/README.md) also offers this
update when the connected CLI's read-only preview supports it for the account.
The CLI selects the login for subsequent shared-config launches.
For a global account that is not active, use `kae add --restore <tool> <account>`, which puts the
active login back afterwards. kae refuses to file another account's login, or a worse
copy, under an existing account name; [docs/CLI.md](docs/CLI.md) § kae add Semantics
and § Recovery guidance give the refusals and the next step.
On macOS, capturing a known Claude or Codex account with `--no-login` also
prepares its dedicated Chrome profile when it has no browser mapping. Chrome
stays closed.

On macOS, you can enable [automatic login maintenance](docs/CLI.md#automatic-login-maintenance)
for eligible Codex and Claude accounts from the terminal or the menu-bar app.
Each tool asks for consent separately.

Use `kae add --no-login` only after verifying the existing live login belongs to
the account being captured. Stop other sessions using the credential before login.
Rollback and preservation restore recover saved bytes; they do not renew a login.
For incomplete lists, unavailable login flows and uncertain destinations, follow
[Recovery guidance](docs/CLI.md#recovery-guidance).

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
fragment (`.config/mise/conf.d/kagikae.toml`); your `mise.toml` is never touched.
The fragment is machine-specific, so kae keeps it out of `git status` through the
repository's own exclude file (`$GIT_COMMON_DIR/info/exclude`) rather than through
a tracked `.gitignore` — nothing to commit, and one entry covers the main checkout
and every linked worktree. It also leaves `./.config/<tool>` pointing at that
tool's store, so the directory can name the store kae keeps under
`~/.local/share/kagikae/isolation/<pin-id>/`; the links are excluded the same way.
They are pointers rather than copies, but a program that *follows* one while
copying reads the store itself — see
[docs/SECURITY.md](docs/SECURITY.md) § Store links in a bound directory before
binding a directory that something else syncs. Variants:

```bash
kae pin -i side                # isolated: nothing shared with the real home
                               # (opt in via isolated_shared_items)
kae pin -t side                # tree (claude only): one private home for this
                               # directory and everything below it; switching
                               # account keeps its sessions and settings
kae pin --dry-run side         # preview binding a directory that has no binding yet
kae pin --dry-run claude main  # preview a one-tool re-bind in this directory
kae pin claude main            # re-bind one tool in this dir (sessions/settings kept)
kae pin side --no-link         # no ./.config/<tool> store links here (removes kae's)
kae unpin                      # remove the binding (deletes the kae-owned fragment)
kae relogin                    # log in again to the current launch, binding, or global account
                               # if several qualify, choose one in the terminal
kae use -i main                # global isolated: point every mise-activated
                               # terminal at a per-account private home;
                               # `kae use -s main` tears it down
```

### One account per worktree

A binding belongs to a *directory*, and a `git worktree` is one more directory —
so each worktree of a repository can run a different account, which is what you
want when several agents work the same repository at once:

```bash
git worktree add ../main-app-review -b review
cd ../main-app-review && kae pin side   # this worktree only
kae ls --pins                           # every bound directory, from anywhere
```

`kae status` answers for the directory you are standing in, as mise has applied
its binding to your shell (after `mise trust`); `kae ls --pins` (or `kae ls pin`)
is the view across all of them (directory, profile, mode, bound account per tool,
and a `*` on the current one). It lists what is bound **now**: a
directory you unpinned keeps its store so a re-pin restores its sessions, but it
is not a binding and is not listed.

To reach the directories a tool reads in this worktree, list its places and print
one path, move there, or open it:

```bash
kae ls claude                          # its accounts, user level, session directory, project levels
kae ls claude --places-only --json      # places only; no account or usage reads
cd "$(kae ls claude --current)"        # the bound store claude uses here
cd "$(kae ls codex --current --project --root)"   # the nearest project holding .codex/
kae cd claude                          # the same move, through the kae shell function
kae cd codex --project --root
kae open repo                          # the repository root, in the file manager
kae cd                                 # no target: choose among every place in the picker
kae cd claude --pick                   # choose among claude's places, even with a current one
```

The user level follows the recorded binding of the nearest bound directory that
binds that tool, not the shell's environment. Claude's list has one more row after
it, the `projects/` directory holding this directory's session transcripts (marked
`(missing)` until claude has written there), which follows the same user level.
[docs/CLI.md](docs/CLI.md) § kae ls Semantics has the
discovery rules for `.claude/` and `.codex/`. `kae cd` and `kae open` take the same
targets and selectors and default to the current place. When a request names several
places or none, or with `--pick`, they open a filterable picker on the terminal (type to
filter, Enter to choose, Esc to clear or cancel; cancelling exits `130`). Without a
terminal (stdin from `/dev/null`, for example) they list the candidates with a usage
error instead ([docs/CLI.md](docs/CLI.md) § kae open and kae cd Semantics). `kae cd` needs the
**kae shell function**, which sourcing `kae completion` defines (§ Shell Completion);
without it, `kae cd` prints the `cd "$(kae ls … --current)"` to run instead.

Claude bindings for the same account share its credential store, while their
working homes follow the chosen shared/isolated/tree mode. This avoids independent
copies of the rotating credential in each directory; it does not serialize
upstream processes or guarantee that a session stays logged in.
[ADAPTERS.md](docs/ADAPTERS.md) § Per-account credential store owns the mechanism.
Re-run `kae pin` when `kae doctor` reports a legacy per-directory copy.

## Beyond Switching

```bash
# open Claude with another login while keeping your usual settings and sessions:
kae run claude side           # changes only this Claude launch
kae run -i claude side         # ⇒ runs `claude` in an isolated home
kae run -s claude side         # real home; this run's claude gets side's managed login and its own config dir

# run a specific command with the selected account's private login:
kae run codex main -- codex exec "go test ./..."

# every tool of a profile at once (a lone name is a profile, as in kae use):
kae run main -- mise run test

# API-key profiles, injected into the child process only:
kae env set claude ci ANTHROPIC_API_KEY      # value read from stdin
kae run --env claude ci -- claude -p "review this"

# automatic apply preserves each tool's global isolated account:
kae use --auto --quiet
```

For concurrent sessions under different accounts, use `kae run -i`,
`kae run claude <account>`, or bind each directory with `kae pin`.
Claude shared-config runs and `kae run -i` can overlap on the same account
when their homes are ready. On macOS, use the default Keychain driver.
`kae run -s` holds the tool's shared-store lock for the child lifetime,
so another shared switch of that tool exits lock-busy; retry after the child exits.
If Claude creates an account-local settings file, run
`kae run --relink-shared-config claude side` after it exits to back up the
local file and restore the shared link. Add `--dry-run` to preview the repair.

For automation, `kae run --exec --no-prompt --json claude side` checks local
login and workspace readiness and replaces the launcher with Claude.
With a captured ChatGPT file login, `kae run codex side` uses that account's
private login and shares saved sessions. Compatible interactive launches in
two terminals can run in parallel when their launch environments and connection
modes match. While the account is in use, any other launch, such as
`codex exec`, runs on a temporary copy of the login, so several Codex can work
at once ([details](docs/CLI.md#a-second-codex-on-one-account)). Run
`kae run --connection-status codex side` to inspect active connections.
Use `kae run --resume <uuid> claude side` or `kae run --resume <uuid> codex side`
to continue a saved conversation under another account. A Claude resume that
may stop at Claude's account choice stops before launching and names the
`kae approve claude` command; `--force` resumes anyway.
See [the run contract](docs/CLI.md#kae-run-semantics) and
[session handoff options](docs/CLI.md#resume-a-conversation-under-another-account).

Automatic hooks need a profile: set `kae profile default main`, or use
`kae use --auto -P main --quiet`. Creating a profile with `profile set` alone
sets no default. `--auto` preserves a manually selected global isolated account;
manual `kae use -s -P main` returns the profile's tools to shared mode.
Regenerate an existing kae-owned hook block with
`kae mise init --auto --write -P main`. For a handwritten hook, replace its
`kae use --quiet` line with `kae use --auto --quiet`. Mise activation and trust
are required; see [docs/CLI.md](docs/CLI.md) § kae pin and mise init Semantics.

## Companion Auth

An AI agent rarely acts alone — it shells out to `git`, `gh`, `wrangler`,
`kubectl`. kae binds those companion tools to the same profile so they act under
the account you pinned, without capturing their credentials:

- **git** — drives `GIT_CONFIG_GLOBAL` to a kae-owned file that `[include]`s your
  `~/.gitconfig` and overrides only `user.email`/`name`/`signingkey`; your
  gitconfig is never modified and the override is scoped to the bound directory.
- **gh / cloudflare** — set `GH_TOKEN` / `CLOUDFLARE_API_TOKEN` from the secret
  store, resolved at mise eval time so the token never lands on disk.
- **kubectl** — points `KUBECONFIG` at a path you supply.

```bash
kae companion add main git email=you@example.com name="Your Name"
kae companion add main gh GH_TOKEN     # value read from stdin (kept in the secret store)
kae pin main                           # the bound directory now commits and gh's as `main`
```

Companion settings are opt-in per profile, delivered through `kae pin`, and
removed from the directory on `kae unpin`. `kae companion show` lists, for every bound
directory, the git name and email and the gh login that take effect there and whether
kae, something else (another mise config, your git config) or nothing sets each. It
writes nothing and kae makes no network call, but it evaluates each directory's mise
configs, so another config's templates (such as `exec()`) may run. Run unfiltered
`kae doctor` for binding
health and git identity drift. A token companion's live identity check may require
a network call and confirmation (`--yes` accepts that check).
See [ADAPTERS-COMPANION.md](docs/ADAPTERS-COMPANION.md) for each companion's scope.

## Shell Completion

`kae completion <bash|zsh|fish>` prints a **dynamic** completion script: it calls
a hidden `kae __complete` backend at completion time, so it always offers live
profiles, accounts, tools, and a command's flags. It also completes subcommand
groups — `kae companion <TAB>` → `add`/`rm`/`list`/`show`, then a profile, a companion
id, and that companion's knobs. Completion is flag-aware
(`kae add --no-login <TAB>` still completes tools) and completes flag names
(`kae add --<TAB>` → `--no-login` / `--restore`).

Register it once. Either source it from your shell rc:

```bash
# ~/.zshrc (or ~/.bashrc); fish: kae completion fish | source
eval "$(kae completion zsh)"
```

Sourcing it this way (or through the mise hook below) also defines the **kae shell
function**, which runs `kae cd` in your shell and passes every other command to the
binary. A completion file holds the completion alone, and so do the Packslip
completion loaders above; add the rc line for `kae cd`. To write a completion file
by hand, use `kae completion zsh --no-function > ~/.zfunc/_kae` (the completion
alone).

Keep launching the official `claude` and `codex` commands for everyday use. `claude`
follows the account `kae use` selected, and so does `codex` while its
`daemon_auto_start` is on. A Codex session outside the managed daemon
(`--no-daemon`, or automatic start off) keeps the account it started with.
See [Ordinary claude and codex launches](docs/CLI.md#ordinary-claude-and-codex-launches).

…or install a completion file:

```bash
kae completion zsh --install
```

`--install` is interactive: it writes a completion file to your shell's standard
dir (the default), registers a global [mise](https://mise.jdx.dev)
`[hooks.enter]` in `conf.d/kagikae.toml` (opt-in), or prints the script. For **zsh** it prefers an
existing directory already on your `fpath` (`~/.config/zsh/completions`,
`~/.zsh/completions`, `~/.zfunc`) so the file auto-loads in a new shell.

After this one-time registration, structural changes in a later `kae` version (a
new subcommand or `__complete` kind) propagate without re-installing: `mise run
install` and `scripts/install.sh` run `kae completion --refresh`, which rewrites
already-registered files from the new binary (it never creates one, so the
initial `--install` above is still required). A plain `go build` skips this — run
`kae completion --refresh` yourself in that case. The mise-hook registration
loads the script in the active shell, so it is always current; refresh also
moves exact kae-owned current/legacy blocks from global config into that fragment.
The fragment also holds global isolated settings; returning to shared mode keeps
the completion hook. Customized blocks need manual migration; see
[docs/CLI.md](docs/CLI.md) § Global mise integration ownership.

> **zsh: completion installed but not showing?** zsh caches its completion
> index in a *compdump*; a newly added function will not load until that cache
> is rebuilt. Remove it and re-run `compinit`, then open a new shell:
>
> ```bash
> rm -f "${ZSH_COMPDUMP:-$HOME/.zcompdump}" && autoload -Uz compinit && compinit
> ```

`kae mise init` separately generates project-scoped completion for
`mise run <task> <TAB>` in the directory's `.mise.toml` — distinct from this
binary-scoped shell completion.

## Troubleshooting

Start with the unfiltered health report so bound directories and their bindings
are included:

```bash
kae doctor --json
kae status --json
kae version
```

`kae backup list --json` and `kae preservation list --json` also work with
an invalid config: they report a warning and list metadata from the resolved
state directory. A partial list retains readable rows, reports `complete: false`
and classified `issues`, and exits nonzero. Problem-entry names are hashed;
ordinary metadata still needs redaction before sharing.

Before sharing output, redact identity or email values, account and preservation IDs, absolute paths
(including preservation directories), and other private metadata; do not attach
raw JSON or credential output.

## Tool Support

`kae` switches the credential each tool actually uses, and preserves the rest.
The per-tool switched/preserved allowlist is the normative contract in
[docs/ADAPTERS.md](docs/ADAPTERS.md).

Two tiers, a deliberate scope decision rather than a to-do list. **Which tool is
in which tier — with the rationale and the promotion criteria — is normative in
[docs/PRODUCT.md](docs/PRODUCT.md) § Tool Tiers**; this file deliberately does not
repeat the mapping:

- **Tier 1** targets the full surface, subject to capability guards: global switching, global isolated homes, the
  per-directory binds, identity switching and drift detection.
- **Tier 2** gets global switching (`kae use`), `kae run --env`, backup/rollback,
  `kae doctor`, and identity detection where the tool exposes one. No `kae pin` and
  no `-i`: those redirect the tool's home, which needs an isolation variable
  verified end to end for that tool.

A tier never relaxes a safety rule. At both tiers kae refuses to write to a store
it has not measured, never falls back to a secondary store when the authoritative
write fails, and warns before the write rather than after.

| Tool | Switches | Login identity for `kae add` |
|------|----------|------------------------------|
| Claude Code (`claude`) | `/claudeAiOauth` (macOS Keychain item / Linux `.credentials.json`) and `/oauthAccount` in `~/.claude.json` (identity only, pointer patch) | `~/.claude.json` `oauthAccount.emailAddress` |
| Codex CLI (`codex`) | `CODEX_HOME/auth.json`, or this codex home's `Codex Auth` keychain item (`cli_auth_credentials_store = "keyring"`, or `"auto"` once the item exists) | `id_token` email / `account_id` |
| Antigravity CLI (`agy`) | macOS `gemini`/`antigravity` Keychain item (verbatim token); Linux file driver | active Google account in `~/.gemini/google_accounts.json` |
| OpenCode (`opencode`) | the `/openai` entry of `auth.json` (other providers preserved) | access-token email, else `accountId` |
| Cursor CLI (`cursor-agent`) | the access-token, refresh-token and api-key Keychain items (macOS), which cursor-agent writes as one unit | `cursor-agent status` email |
| GitHub Copilot (`copilot`) | `/lastLoggedInUser` in `$COPILOT_HOME/config.json`, default `~/.copilot/config.json` (all platforms) | `lastLoggedInUser.login` |

One account per tool at a time globally: a shared switch (`kae use`) changes the
live credential store, so running different accounts of the same tool at once
needs an isolated environment — `kae pin` per directory, or `kae use -i`
globally. Two directories bound to the *same* account is a different case that
must follow the tool's credential-store model — see [One account per worktree](#one-account-per-worktree).
Codex per-directory keyring binding remains disabled pending its live capability
check. Cursor's adapter remains unsupported on Linux; Linux support for the
binary does not imply support for every adapter.

## Common Commands

The subscription section in `kae`, `kae ls` and `kae accounts` shows the five-hour
and weekly windows side by side for each account. A cell such as `16% (2h13m)`
shows the percentage used and time until reset. The age column labels windows
that come from separate readings.

| Command | Purpose |
|---------|---------|
| `kae` / `kae status` (`kae s`) | Show what is active per tool, including subscription windows when a reading exists. Its `Credential` cell distinguishes a stale saved login from a confirmed stale live login (`re-login now (live login)`; remedy `kae relogin <tool>`). `-f`/`--full` (also on `ls`, `accounts`) adds the Identity and Driver columns, each window's local reset date/weekday/time/UTC offset, and how long ago each subscription-window reading was taken (a window past its [freshness deadline](docs/CLI.md#quota-freshness-deadlines) shows its age without `--full`: ten minutes after the reading, or one hour while a recorded reset is still ahead for most sources). |
| `kae use <profile\|tool account>` (`kae u`) | Switch globally (`-i` isolated; automatic hooks use `--auto --quiet`). |
| `kae approve claude [<from> <to>] [--dry-run]` | Write account-move approvals for registered Claude accounts in the same organization, in the form Claude Code records (`--cross-organization` adds pairs across organizations). Naming two accounts writes only the move from `<from>` to `<to>`; a pair across organizations still needs `--cross-organization`. For a pair in one organization they let an open conversation continue after a global switch without Claude's account choice; pairs across organizations are not yet verified. `kae use claude <account>` offers the pairs it lacks on a terminal, and a `kae use` stops before switching when an open conversation may stop at that choice (`--force` switches anyway). `kae ls` shows how many may stop for each account. |
| `kae pin [<profile>]` (`kae p`) | Bind the current directory (`-i` isolated, `-t` tree). |
| `kae unpin [--purge] [--json]` | Remove the directory binding. `--purge` also deletes this directory's per-directory keychain credentials, harvesting each into its account snapshot first and keeping any it could not (sessions and settings are kept). One copy it deletes without keeping: one whose account no longer exists, because there is no snapshot to keep it in — it says so, and [docs/CLI.md](docs/CLI.md) § kae pin says why. |
| `kae relogin [<tool>]` | Refresh the verified Codex shared-config launch when the tool is omitted or is `codex`. Otherwise, renew the directory's bound login if present and capture it into the account snapshot, or renew the active global login and keep it live. See [relogin semantics](docs/CLI.md#kae-relogin-semantics) for target selection and preservation. |
| `kae run <tool> <account> [-- <cmd>]` (`kae r`) | Run one process under an account (`-s`/`-i`/`--env`). |
| `kae add <tool> [<account>]` | Register an account (login flow, or `--no-login`). `--restore` puts the previously live login back after capturing, so `<account>` is not made live. |
| `kae ls` | List accounts and profiles, with each snapshot's credential freshness and subscription windows, then the places: bound directories, the directories each relevant tool reads settings from here, the repository root and kae's own directories. |
| `kae ls <target>` | One group: `account`, `pin`, `repo`, `kae` or a tool (a prefix of its name works). `-s <tool>` / `-i <tool> <account>` name the tool's user level explicitly. |
| `kae ls <target> --current` / `--at N` | Print one place's path: the current one (with `--project`, `--below` or `--home` for a tool, and `--root` for the directory holding `.claude/`/`.codex/`), or the one numbered `N` in `kae ls <target>`. |
| `kae ls --pins` | Alias of `kae ls pin`: every directory bound with `kae pin` — one row per bound directory or worktree. |
| `kae sessions codex [--source herdr] [--json]` | Observe the existing managed server by default, or explicitly read inherited Herdr caller metadata; login stays unknown. |
| `kae sessions claude [--json]` | List running real-home Claude sessions from Claude's session registry and the sessions the statusline bridge recorded, offline. |
| `kae quota watch / history / clear --yes` | Collect conditional quota forecasts, read retained statistics, or delete them after stopping the collector. Watch `--json` is an NDJSON stream. |
| `kae statusline claude` | Opt in to Claude's local statusline usage input; reads JSON from stdin and writes only the 5-hour / 7-day windows. |
| `kae statusline claude --diagnose [--json]` | Explain local launch attribution without recording usage. |
| `kae statusline claude --warning-only` | Record as above but print only the statusline warning, for a custom statusline script. |
| `kae open [<target>]` | Open a place in the file manager (`open` on macOS, `xdg-open` on Linux; without one, print the path): the current place, `--at N`, or `--pick` (the picker), with `kae ls`'s targets and selectors. |
| `kae cd [<target>]` | Move the shell to a place, chosen as `kae open` chooses (including `--pick`); needs the kae shell function that sourcing `kae completion <shell>` defines. |
| `kae app open codex [<account>]` / `list [--light]` / `rm codex <account>` | macOS: open the ChatGPT app with another saved codex account beside the shared one, with its own conversations and settings and without a browser approval; list those apps and the shared one; delete one with its conversations on this Mac. Without an account, `open` opens the shared app or brings it to the front. See [docs/CLI.md](docs/CLI.md) § kae app Semantics. |
| `kae account rm\|rename` | Delete or rename a captured account. Both refuse while the account is selected by global isolation and print the safe teardown-and-retry sequence; `--force` on removal permits only the active-account case. |
| `kae profile list\|save\|set\|unset\|rm\|default` | List and manage profiles without editing TOML. |
| `kae env set\|...` | Manage API-key env profiles for `run --env`. |
| `kae preservation list / restore / rm` | List preserved credentials, restore an explicit record to its original store, or remove a record with confirmation. Same-origin history retains the latest three distinct copies; see [CLI.md](docs/CLI.md) § kae preservation Semantics. |
| `kae rollback` | Undo the last switch from its backup. |
| `kae doctor` (`kae d`) | Check environment, live auth, and credential health. |
| `kae completion <shell>` | Print or `--install` shell completion. |
| `kae mise init` | Generate mise tasks / completion for a project. |
| `kae version` (`kae -v`) | Print the CLI version. |

Commands that return reports support `--json`; completion scripts, interactive
flows and passthrough child output have their own contracts. See
[docs/CLI.md](docs/CLI.md) for report schemas and exit codes. The version report
labels v0.x as `pre_stable`; deterministic output is not a promise of a frozen v1 API.

## Existing Codex sessions

`kae sessions codex --json` manually reads loaded-thread metadata from one
existing real-home managed server. It never starts or resumes a server/thread;
actual login remains unknown. Initialization may cause Codex-side communication
and stored-login reload/refresh. Responses are filtered to IDs, runtime status,
working directory and observation time; no session history is saved. Other
terminal/desktop servers are outside this view. See the
[session contract](docs/CLI.md#kae-sessions-semantics) for limits and failure states.

After a shared Claude or Codex switch, `kae use` reports `session_adoption` as
`pending` when it can observe open sessions, `unknown` when its check failed and
`unverified` when it cannot observe them. `kae sessions claude --json` and
`kae sessions codex --json` then show per conversation whether a later request
used the new login: `pending`, `adopted`, `not_adopted` or `unknown`. Claude
needs the opt-in `kae statusline claude` bridge and compares rate-window reset
times only. Without it, an `unverified` Claude switch reports how many sessions
were running, and `kae sessions claude` still lists them from Claude's session
registry, without telling whether they use the new login.
Codex reads turn times and states, never their content. See
[session adoption](docs/CLI.md#session-adoption-after-a-switch).

From a Codex task running inside Herdr, `kae sessions codex --source herdr --json`
reads only its inherited caller pane. Pane/socket context and the expected current
Codex session ID are required; other contexts return unavailable without querying.
Herdr-reported states stay distinct from Codex server activity and authentication.
The default source never falls back to Herdr. See [the caller-pane contract](docs/CLI.md#herdr-current-pane-source).

## Quota collection and forecasts

Ordinary account listings can refresh due Codex quota through a verified App
Server or an eligible login. Use `kae ls account --cached-only` to display
recorded values without a provider request.

Use `kae quota codex` to check the signed-in Codex account once. Codex may renew
its own login, and the result stays out of forecast history. The private
shared-config store needs a verified running App Server for that account.
Use `kae quota claude` to check the default Claude Code login once. Claude Code
manages its login, and its readings stay separate from registered accounts and
forecast history. See [quota semantics](docs/CLI.md#kae-quota-semantics) for
supported Claude Code versions.

Use `kae quota list --tool claude --json` to read saved and local quota for
registered accounts, and `kae quota pick --tool claude --json` to recommend an
account from fresh readings. Add `--explain` to the pick command to see why each
account was selected or skipped. Both commands also accept `--tool codex` and run locally.

Use `kae quota list --account codex/main --json` or
`kae quota list --account claude/main --json` for one account's saved quota.
The report contains no credentials or history.

```bash
kae quota watch
# Stop with Ctrl-C and wait for watch to exit before the following commands.
kae quota history --json
kae quota clear --dry-run
kae quota clear --yes
```

Watch makes an initial tick, then checks Claude/Codex usage every ten minutes.
By default it uses an unexpired saved token. It respects shared cache/backoff,
does not refresh tokens, and does not switch accounts. `--json` streams one
snapshot per line. Ordinary listings keep their local-first behavior. The
opt-in Codex file trial can use a matching current login in the selected managed
isolated home when the saved token expires. See
[the watch contract](docs/CLI.md#kae-quota-semantics).

"at this pace, about … until the limit" is a conditional estimate from eligible
responses, with a stable reset and at least three points spanning twenty minutes.
A cache replay adds no point. Changes in credentials, scope or
reset can prevent a number, and an uneven pace shows a rough estimate instead;
a successful response does not prove a new
provider measurement or predict the next burst. Watch shows a window's forecast
or why it is unavailable beside its usage. A recorded 100% window with a known
future reset shows the countdown and local date, weekday, time and UTC offset,
including in `--local-only` mode.
In the default mode, watch can resume forecasts after restart once it receives
a new provider response for the same account snapshot and reset period as its
recent, continuous history.

To use Claude Code's documented statusline input as a local usage source, set
`statusLine.command` to `kae statusline claude` in the intended Claude settings
file. This is opt in; kae never edits settings or hooks. If you already have a
custom statusline, compose it yourself so its existing display remains; its
script can run `kae statusline claude --warning-only` to show only kae's
warning. The
command does not use session metadata to match accounts and ignores transcript
paths; for real-home shared sessions it keeps only the session ID and window
reset times for session adoption. It records usage when it can match the launch
to an account. Use `kae statusline claude --diagnose` from
the same launch scope to inspect the match or find the missing evidence. Set
`KAE_CLAUDE_SHARED_QUOTA=1` to display existing shared-home records separately. See
[the CLI contract](docs/CLI.md#claude-statusline-input).

History keeps consumed percentages, client response times and reset information
with tool/account/window labels for seven days, under private file permissions.
It contains no credential. Stopping watch keeps history on disk and suspends
pruning. Stop and await watch before deletion. A running collector makes
deletion fail.
`clear --dry-run` previews deletion without requiring `--yes`. It does not acquire
a writer lock or change storage, even while collection is running. For the stream,
unavailable states, retention and deletion limits, see
[CLI contract](docs/CLI.md#kae-quota-semantics) and
[quota history](docs/DATA-MODEL.md#quota-history). Native collector integration is
tracked in [the native management sequence](docs/ROADMAP.md#native-management-sequence).

## Safety Model

- Shared switching patches only the declared authentication artifacts. Mixed-state
  files use allowlisted JSON pointers rather than whole-file replacement. A Claude
  switch copies no saved login: it writes one `env` entry in
  `~/.claude/settings.json` naming the account's managed login, which
  `kae relogin claude <account>` enrolls.
- Secrets use macOS Keychain or Linux libsecret, or an explicitly selected file
  backend. Normal reports redact credential bytes; account names, identities and
  paths still need review before sharing.
- Global switches take backups; original-store preservation is a separate recovery
  mechanism. Both have admission and restoration conditions.
- Locks coordinate kae operations, not an upstream process's own refresh.
  Concurrent sessions should use the documented isolation workflow.
- Freshness reports describe what kae can observe. Unknown does not mean invalid,
  and a saved or restored credential is not guaranteed to remain usable.

Read [Recovery guidance](docs/CLI.md#recovery-guidance) before recapturing or
restoring uncertain credentials, and [SECURITY.md](docs/SECURITY.md) for the
mutation, subprocess and concurrency boundaries.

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

## Platform Support

| Platform | Status |
|----------|--------|
| macOS | Release binaries for Apple silicon (arm64); Intel (amd64) is unsupported from v0.24.0. Adapter-specific capability guards apply. |
| Linux | Release binaries available; libsecret or file backend, with adapter-specific limitations. |
| Windows | No release binaries; see [docs/ROADMAP.md](docs/ROADMAP.md) for deferred platform work. |

## Development

```bash
mise run check        # see mise.toml [tasks.check] for what it depends on
git diff --check
```

Choose the pre-commit gate using [AGENTS.md](AGENTS.md) § Validation.
`mise run check` remains the full authoritative gate. CI
([.github/workflows/ci.yml](.github/workflows/ci.yml)) runs a **subset** of it:
`check.yml` on linux/amd64, plus the full picker PTY suite
([docs/VALIDATION.md](docs/VALIDATION.md) § Picker PTY suite) and the Packslip
signing test ([docs/VALIDATION.md](docs/VALIDATION.md) § Packslip consumer smoke), and
`platforms.yml`'s build, vet and tests on darwin/arm64 and linux/arm64. Static analysers,
`shellcheck` and smoke selftests remain in the local gate. Compare both workflows'
steps with `mise.toml`'s `[tasks.check]` for the current coverage.
The release procedure requires `ci.yml` green on the commit before tagging `vX.Y.Z`
([docs/RELEASE.md](docs/RELEASE.md) § Release procedure). The tag then runs
[GoReleaser](https://goreleaser.com) to publish the binaries, behind `check.yml`
alone.

## Documentation

日本語: [README](README.ja.md) · [製品概要](docs/PRODUCT.ja.md) ·
[利用ガイド](docs/GUIDE.ja.md)。These are localized user-facing guides; the English
contract documents below own detailed behavior and verification procedures.


| Document | Purpose |
|----------|---------|
| [docs/PRODUCT.md](docs/PRODUCT.md) | Mission, modes, boundaries, and the [target Claude and Codex workflow](docs/PRODUCT.md#target-account-workflow). |
| [docs/CONTEXT.md](docs/CONTEXT.md) | The vocabulary — what each term names. Naming only; it states no rule. Not for JSON contract tokens: those are `internal/constants`', documented in docs/DATA-MODEL.md. |
| [docs/ADAPTERS.md](docs/ADAPTERS.md) | Per-tool switched/preserved contract. |
| [docs/ADAPTERS-COMPANION.md](docs/ADAPTERS-COMPANION.md) | Companion-auth (git/gh/cloud CLI) switched/preserved contract. |
| [docs/CREDENTIAL-RULES.md](docs/CREDENTIAL-RULES.md) | Rules for writing, harvesting, attributing, ordering and deleting a credential copy. |
| [docs/CLI.md](docs/CLI.md) | Commands, flags, exit codes, JSON contracts, completion. |
| [docs/DATA-MODEL.md](docs/DATA-MODEL.md) | Config, snapshots, state, backups, secrets, and the JSON status vocabulary. |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Package layout and boundaries. |
| [docs/SECURITY.md](docs/SECURITY.md) | Safety rules and secret handling. |
| [docs/SCOPE-MODEL.md](docs/SCOPE-MODEL.md) | Why the scope/isolation model is shaped the way it is — rationale only, never the rules themselves. |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Later phases, and the near-term work order. |
| [docs/RELEASE.md](docs/RELEASE.md) | The release process, and where a shipped release's record is. |
| [docs/VALIDATION.md](docs/VALIDATION.md) | Pre-commit checks, the smoke blocks that run from them, and two release-only smokes. |
| [docs/ACCEPTANCE.md](docs/ACCEPTANCE.md) | Real-machine release checks, optional account-combination checks, where their results are recorded, and the observation to record when claude asks for a login it did not ask for before. |

## License

[MIT](LICENSE)
