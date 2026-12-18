# Companion Adapters

This document defines, per companion tool, what companion-auth lockstep
**switches** and what it must **preserve**. The allowlists here are the
normative contract; the companion specs in `internal/companion` implement
exactly this, and any change requires updating this document in the same commit.

Companions are auth-lockstep targets — `git`, `gh`, and cloud CLIs — whose
identity kae binds **per profile** so that an AI coding agent and the tools it
shells out to (git, gh, …) act under the same account. Unlike Tools
(see [ADAPTERS.md](ADAPTERS.md)), kae does **not** capture a companion's
credentials into a snapshot. It only **drives environment and config** to point
each companion at the profile's identity. The binding is:

- **opt-in** — a profile binds a companion only when its `[profiles.<name>.companions]`
  table names it; nothing is switched otherwise;
- **auth-only** — kae never reimplements git/gh/cloud behaviour, only sets the
  env/config those tools already read;
- **per-directory and reversible** — the binding is delivered through the
  kae-owned mise fragment (`kae pin`), scoped to the bound directory, and
  removed by `kae unpin`.

## Override kinds

How a companion's identity reaches the tool. One kind per companion
(`internal/constants` `Override*`).

| Kind | Delivery | Secret on disk? |
|------|----------|-----------------|
| `git-config` | Render a kae-owned git config file and point `GIT_CONFIG_GLOBAL` at it. The file `[include]`s the user's own `~/.gitconfig`, then overrides identity fields. | No (identity fields are not secrets) |
| `token` | Set the env var(s) to a secret resolved at mise eval time via an `exec()` lookup against the secret backend. | No — only the lookup invocation is written; the token never lands on disk |
| `config-dir` | Set the env var(s) to a user-provided config path kae only references. | No — kae neither generates nor copies the file |

### Secret handling

`token`-kind values are stored in the secret backend under
`companion/<profile>/<id>/<knob>` (base64-encoded, like every kae secret) and
are **never written to a fragment, stdout, JSON, metadata, or logs**. The mise
fragment carries an `exec()` template that invokes kae's credential-helper
subcommand at environment-evaluation time; kae reads the backend, decodes, and
prints the raw token to stdout **only** on that helper path — the documented,
narrow exception (a git-credential-helper-style seam invoked by mise), excluded
from every human/JSON reporting path. `mise env` dumping the resolved value is
inherent to requesting the environment; the token is still absent from disk.
Token knobs are added to the fragment's `redactions` so mise masks them in task
logs. See [SECURITY.md](SECURITY.md).

### mise trust

A `kae pin` fragment must be trusted before mise loads it (`mise trust`) — this
is the existing requirement for any kae pin fragment, not new to companions. A
token binding adds an `exec()` template to that fragment, so trusting it also
authorizes mise to run kae's `__companion-token` helper at eval time. The
fragment is kae-owned and git-ignored (never attacker-controlled), and the
helper only reads the secret backend, so this rides on the same trust the user
already grants the pin.

## Binding health (`kae doctor`)

`kae doctor` (unfiltered) reports companion binding health. The first two are
config-level and deterministic; the last two are live misidentity guards that
shell out only inside a bound directory (`companion_drift` is offline and
always runs; `companion_token_drift` makes a network call and is opt-in):

| Check | Meaning |
|-------|---------|
| `companion_missing` | a bound token knob has no stored secret; the mise `exec()` lookup would fail at eval time (run `kae companion add <profile> <id> <knob>`) |
| `companion_binary` | a bound companion's CLI is absent from PATH; the binding has no effect until it is installed |
| `companion_drift` | the identity git would actually commit with (effective `git config --get user.<knob>`) differs from the git companion's bound `email`/`name`/`signingkey` — a repo-local override or an inactive/untrusted pin. Runs only when pinned and `git` is on PATH; reads only non-secret git config (no network) |
| `companion_token_drift` | the login a token companion's token actually resolves to (e.g. `gh api user`) differs from the bound `expected_login`, or the token is absent from the env (an inactive pin) — the token-side analogue of `companion_drift`. **Opt-in** because it makes a network call: it runs only when the doctor prompt is answered yes or `--yes` is passed (skipped under `--json`/non-interactive). Recorded only for token companions that declare a login probe; currently **gh** (cloudflare is deferred — `wrangler whoami` needs the binary and a user-scoped API token, so its login is not reliably resolvable) |

Because companions are profile-scoped and delivered per-directory, both
`kae pin <profile>` and a single-tool `kae pin <tool> <account>` re-bind keep the
fragment's companion block in lockstep: the re-bind recomputes the directory's
effective profile and re-applies that profile's companions (regenerating the
git-config file). When the new account set matches no named profile (an ad-hoc
re-bind, `KAE_PROFILE` empty) the companion bindings are cleared, so a stale
identity never lingers behind a one-tool re-bind.

## Effective identity (`kae companion show`)

`kae companion show` reports, for every bound directory, the git commit identity and
the GitHub CLI login that take effect there and where each comes from. It only
reads: it writes no config, state, fragment, git config or gh config, makes no
network call, and reads no token.

**The environment it judges** is the one mise gives the directory: kae runs
`mise env --json-extended` there with `MISE_OFFLINE=1`, which evaluates the kae
fragment and every other mise config that applies there (an ancestor's
`mise.toml`, the global config) and names the file that set each variable. The
variables that pick an identity are removed from what mise and git inherit from
kae — every `GIT_*` and `GH_*` variable, `GITHUB_TOKEN`, `EMAIL` and mise's
activation state (`__MISE_*`) — because the shell kae runs in carries the values of
its own directory, not of the one being judged. The report therefore describes a
shell in which only mise sets them: a variable a shell startup file exports
outside mise is not seen, and Desktop, which has no shell environment, gets the
same answer as the CLI.

During that evaluation kae's token helper (`__companion-token`) runs with
`KAE_COMPANION_TOKEN_WITHHOLD=1`, prints nothing on stdout and opens no secret
backend, so kae learns that its token variable is set and which file sets it,
never the token. It says on stderr that the token is withheld, so a shell that
sets the variable by mistake learns why gh got no token. The templates of other
mise configs are evaluated as a shell's `cd` would evaluate them; kae keeps every
variable's name and file, and the value only of `GIT_*`, `EMAIL`,
`GH_CONFIG_DIR` and `XDG_CONFIG_HOME`, dropping the rest as it decodes.

A config mise does not trust fails `mise env` as a whole, while a shell's mise
(`hook-env`) warns, skips that one file and applies the rest. kae does what the
shell does: it reads the file from mise's error (`Config files in <file> are not
trusted.`, one file per run), adds it to `MISE_IGNORED_CONFIG_PATHS` after any the
user already ignores, and runs `mise env` again, at most 8 runs in all. mise
trusts a config root (a directory), but names one file per run, so that file and
not its directory is left out; ignoring a directory would also drop the configs
of directories below it.

| `mise` | Meaning |
|--------|---------|
| `applied` | `mise env` was read, with any untrusted config other than kae's left out; its variables are part of the judgment |
| `untrusted` | mise does not trust the directory's own kae fragment, so the kae binding there is not in effect. The other configs mise trusts are applied, as in a shell |
| `missing` | mise is not on PATH; judged without mise |
| `failed` | `mise env` failed for another reason, or the runs took longer than 10 seconds; judged without mise |

**git.** Author and committer are resolved in git's order: the `GIT_AUTHOR_*` or
`GIT_COMMITTER_*` variable, then `author.*` or `committer.*`, then `user.*` as
`git config --show-origin -z --get-regexp` reads them in the directory with the
variables mise set (the last occurrence wins), then `EMAIL` for an email. git
names a repository's own config relative to the top of its worktree, which kae
asks with `git rev-parse --show-toplevel` only when such a name appears. Exit 1
from `git config` means no identity is configured, and every value is unset. A
value git would only guess from the host is reported unset. Without git on PATH
the git part says so instead.

**gh.** `github.com` only. A token variable wins (`GH_TOKEN`, else
`GITHUB_TOKEN`): set by a kae fragment, the login is the `expected_login` that the
gh companion of that fragment's binding recorded (absent when none is recorded),
which in nested bindings can be a binding above the directory; set by anything
else, the login is unknown, since learning it needs a network call. Without one,
gh's config directory decides (`GH_CONFIG_DIR`, then `$XDG_CONFIG_HOME/gh` with
the value mise sets before kae's own, then
`%AppData%\GitHub CLI` on Windows, then `~/.config/gh`): the `user` of the
`github.com` entry of its `hosts.yml` is the active login. The reader keeps that
one field and nothing else of the file.

| Source | Meaning |
|--------|---------|
| `kae` | kae's companion binding supplies the value: a kae fragment sets the variable, or git reads the value from kae's generated config (`DataDir/companion/<profile>/git/config`) |
| `other` | something kae does not write supplies it: another mise config's variable, the user's git config (including `~/.gitconfig` reached through kae's `[include]`), gh's own config |
| `unset` | nothing supplies it |

When a binding sets the value (git `name`/`email`, gh `expected_login`), the
report carries that as `bound`, so a binding another source overrides shows
both. The binding is the nearest one at or above the directory whose profile binds
that companion: a profile that does not bind a companion leaves the binding above
it in effect, as mise applies the nearest config that sets a variable.

**Time.** One directory's mise runs share a 10-second deadline and its git runs
another. Up to 4 directories are judged at once, and the whole command stops at 45
seconds: a directory not finished by then is reported `failed`, so a caller that
waits a minute still gets the rest. mise and git run in a process group of their
own, and a deadline or an interrupt kills the group, so a program a mise template
started (a secret reader) ends with them.

## git (`git-config`)

### Switched

| Knob | git config key | Notes |
|------|----------------|-------|
| `email` | `user.email` | commit/author identity |
| `name` | `user.name` | commit/author identity |
| `signingkey` | `user.signingkey` | optional; omitted when empty |

Delivered by pointing `GIT_CONFIG_GLOBAL` at a kae-owned file under
`DataDir/companion/<profile>/git/config`.

### Preserved

- `~/.gitconfig` is **never modified**. The kae-owned file `[include]`s it, so
  aliases, `core.*`, and every other global setting survive in the bound
  directory.
- Outside the bound directory `GIT_CONFIG_GLOBAL` is unset, so git reads the
  real `~/.gitconfig` unchanged. `kae unpin` removes the fragment and reverts.
- Repository-local config (`.git/config`) and any `GIT_CONFIG_*` the user sets
  themselves take precedence as git defines; when that precedence makes the
  effective identity diverge from the binding, `kae doctor` reports it as
  `companion_drift`.

## gh (`token`)

### Switched

| Knob | Env var | Notes |
|------|---------|-------|
| `GH_TOKEN` | `GH_TOKEN` | GitHub CLI token; secret, resolved via `exec()` lookup |

### Preserved

- `~/.config/gh/hosts.yml` is **never written**; kae does not touch gh's own
  config dir. The token is delivered purely through `GH_TOKEN`.

## cloudflare (`token`)

### Switched

| Knob | Env var | Notes |
|------|---------|-------|
| `CLOUDFLARE_API_TOKEN` | `CLOUDFLARE_API_TOKEN` | used by wrangler/flarectl/terraform-cloudflare; secret, resolved via `exec()` lookup |

The upstream env-var name can vary across CLI versions; `kae doctor` reports
when the `wrangler` binary is absent (`companion_binary`).

### Preserved

- No cloudflare config file is generated or copied.

## kubectl (`config-dir`)

### Switched

| Knob | Env var | Notes |
|------|---------|-------|
| `KUBECONFIG` | `KUBECONFIG` | path to a user-provided kubeconfig; non-secret, set directly |

### Preserved

- kae **references** the user's kubeconfig path; it never generates, copies, or
  reads the file (which may hold cluster credentials).
