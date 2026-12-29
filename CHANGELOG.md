# Changelog

## Unreleased

- [Codex connection status](docs/CLI.md#codex-connection-status) can report
  the App Server's queue directories for a verified controlling terminal.
  Check `kae version --json` for `codex-terminal-queue-v1`. With
  `codex-terminal-resume-queue-v1`, a terminal that resumes an unloaded
  thread can receive queued input before its first turn.
- The Desktop app starts its quota collection again when it stops on its own, after 5 s, 30 s,
  2 min and then every 10 min; before, it stayed stopped until the app was reopened. The account
  list says why it stopped and offers **Restart now**. After a usage, configuration or
  unsupported-platform exit the app waits for that button ([desktop/DESIGN.md](desktop/DESIGN.md)).
- Codex and Claude can reopen a shared session once in the same terminal after exit,
  or accept one new instruction without a terminal under a configurable account policy.
- On macOS `kae pin` binds a Claude account that has a managed login to that login, so automatic
  login maintenance keeps a bound directory signed in too. An account without one is bound to its
  credential store as before. For a directory that is already bound, run `kae pin claude <account>`
  there; its conversations and settings stay ([ADAPTERS.md](docs/ADAPTERS.md) § Managed login source).
- `kae pin` and the Desktop app bind a Claude account to its managed login while `kae run`
  conversations of that account are open, also from inside one; before, they stopped with `lock_busy`
  until every one was closed. A bind that writes the account's credential store still does, and so does
  any bind under the explicit macOS file driver. When a bind of a Claude account is refused over a
  lock, the app says that the account may be in use, not only the folder
  ([ADAPTERS.md](docs/ADAPTERS.md) § Managed login source).
- Commands that run at the same time no longer lose the latest login of a Claude account. When two
  of them saved copies of one login, such as two `kae pin`, `kae use -i`, `kae unpin --purge` or
  a capture, the older copy could be saved last and the newer one deleted. A command now keeps a copy
  whose login it could not save. `kae unpin --purge`, and a `kae pin` after which the directory would
  no longer use that login, then stop with nothing changed. `kae run -s`, `kae add --restore` and a
  switch name the backup that holds it ([CREDENTIAL-RULES.md](docs/CREDENTIAL-RULES.md) § One writer per
  snapshot).
- On macOS, a kae started with `USER` absent or empty (`env -i`, a hook that clears the environment)
  gives `USER` to the programs it starts, so a Claude that it starts uses the same Keychain item as
  kae and as an ordinary terminal. Before, a Claude of `kae run` there looked at another item. A
  Claude started there without kae still does; `kae status`, a switch and `kae doctor`
  (`env_conflict`) warn about it ([ADAPTERS.md](docs/ADAPTERS.md) § Credential storage resolution).
- `kae relogin claude <account>` and the Desktop app log a Claude account in again while its
  `kae run` conversations are open; before, they stopped with `lock_busy` until every one was closed.
  An open conversation keeps its previous login while that login works, and the next one uses the new
  login. The preview can report `apply_supported` together with `in_use`
  ([CLI.md](docs/CLI.md) § Claude shared-config relogin).
- When a managed Claude login is signed out and its conversations stop with `Login expired`,
  `kae relogin claude <account>` and the Desktop app put the new login into the same store, so those
  conversations continue about a minute later without being reopened (`login_replaced_in_place`). The
  scheduled browser login renews such a login while conversations are open; for a login that still
  works it waits until none is open ([CLI.md](docs/CLI.md) § Automatic login maintenance).
- The scheduled Claude check waits up to 2 s, not 200 ms, for each read of a login's revision. On a
  loaded Mac the shorter limit could give `unavailable` or `retry_later` and keep a due login from
  being renewed. A login that is not due reads `not_due` also while conversations of the account are open.
- The browser login of `kae relogin claude` no longer leaves `claude auth login` running when kae
  is killed or its terminal closes while the approval page is open.
- Automatic login maintenance that is on keeps working without a command. The Codex job waits while
  Codex is missing, as during its update, or the config cannot be read, and goes on afterward. Before,
  it could end as if it had finished, and macOS never started it again. When a job is stopped, the
  other tool's job or a bare `kae` in a terminal starts it again, but never one that is off or not
  set up ([CLI.md](docs/CLI.md) § Automatic login maintenance). The Codex job now finds a Codex
  that mise manages. When only a terminal's `PATH` leads to the updated Codex or Claude, a bare `kae`
  there gives it to the job. Only a kae that moved, or a job that kae cannot verify, still needs
  a command.
- `kae doctor` warns about a managed Claude login that the provider rejected
  (`managed_login_rejected`), bound to a directory or not, and about automatic login maintenance that
  is on while its background job does not run (`login_maintenance_stopped`), with the command
  that repairs it unless kae goes on by itself. It no longer says that managed launches still work with a rejected login.
  `kae status` prints the rejected login too, and `kae relogin --automatic status` how a
  stopped job goes on and when kae last started it again.
- The menu-bar app shows a managed Claude login that the provider rejected as "Login no longer
  valid", with a warning, instead of an unverified deadline.
- Login maintenance renews the Codex login of an account also when the saved login or the ordinary
  `~/.codex/auth.json` has no `login_owner_id`, as files from an earlier Codex do, if it names
  another user or another sign-in time. Before, such a login expired with the check result
  `unavailable`. The same rule lets `kae relogin codex <account>` renew it without the browser.
  `--scope global --browser-login prepare`, and applying an approval while the Codex of the account
  is open, go on next to such files where they refused.
- Login maintenance removes the reference of an earlier Codex server, as one that a restart of the
  Mac left, once it confirms that the server is gone. Before, renewal waited for a new
  `kae run codex <account>`. It keeps a reference that it cannot confirm. On macOS, a later process
  with the process ID of that server no longer keeps the reference, for a launch too, if none uses
  the server's socket or the account's home.
- When login maintenance cannot renew a Codex login, `kae relogin --automatic status`, `kae doctor`
  (new check `login_not_renewed`) and the desktop app say what prevents it and what to do. In
  JSON, the check has one of the new `reason` values `ownership_unverified`, `store_in_use`,
  `store_unverified` and `retry_record_unusable`. A login that is not due reads `not_due` also while
  something would prevent its renewal ([CLI.md](docs/CLI.md) § Automatic login maintenance).
- `kae relogin codex <account>` and the Desktop app apply a browser approval while Codex 0.180.0 is
  open. For a version that kae has not verified, they now name it and say until when the approval
  stays saved, to be applied after Codex is closed. Before, they did not name the version, and on a
  pre-release the approval was lost. In JSON, `unverified_codex_version` has the version, and every
  saved approval has `expires_at` ([CLI.md](docs/CLI.md) § Prepare a managed Codex browser login).
- Automatic login maintenance says why it could not check a Claude login and what to do, instead of
  a bare `unavailable`. An account without a managed login reads `not_covered`, not `not_due`, with
  the command that makes one. When checks or renewals keep failing for 30 minutes, `kae doctor`
  (`login_not_renewed`), the Claude statusline and the Desktop app report it. In JSON, a check can
  have new `reason` values and `failing_since` ([CLI.md](docs/CLI.md) § Automatic login maintenance).
- The scheduled browser login tries again after 15 minutes when the Mac could not connect to the
  approval page. Before, one pass without a network left an approval waiting, and the job stopped
  signing in until someone ran the re-login ([CLI.md](docs/CLI.md) § Login maintenance watch).

## v0.29.0

- Every codex account has the same conversations on this Mac: the apps of `kae app` and
  `kae run codex` use those of the real Codex home, with its databases, so memories and goals are
  shared from now on too. The conversations an app kept for itself move there when it is next
  opened, and earlier conversations of `kae run codex` enter the shared list. The memories and
  goals in the earlier databases and the names of archived conversations are not carried over.
  `sessions` in `shared_denylist_extra` of codex keeps the conversations apart
  ([CLI.md](docs/CLI.md) § Open an account's app). kae has no command that moves shared
  conversations back. A conversation that is open in one Codex, the ChatGPT app included, is
  refused in another until the first lets it go.
- `kae app rm` keeps the shared conversations, and first moves there those that the app still has
  for itself. When it cannot, it removes nothing and exits `10`. Only an app that
  `shared_denylist_extra` keeps apart loses the conversations that it alone has, which the
  question says.
- `kae resume codex [<account>]` lists the Codex conversations of every account, with the account
  that started each, and continues the chosen one; Ctrl-F continues it in a copy. `--json` prints
  the list ([CLI.md](docs/CLI.md) § kae resume Semantics).
- When Codex refuses to resume a conversation of another account (a check that is off by default
  in codex 0.179.0), `kae run --resume <id> codex <account>` and `kae resume codex` continue it in a
  copy. The JSON of `kae run --resume --dry-run` says so for codex in the new field `action`.
- `kae <command> --help` (or `-h`) and `kae help <command>` print that command's lines, examples
  and flags on stdout and exit `0`. Before, the first printed the flags on stderr and exited `64`,
  and the second printed the whole help. `kae help` with an unknown command now exits `64` instead
  of `0`; a wrong flag or argument still exits `64` ([CLI.md](docs/CLI.md) § Help).
- `kae use`, `kae rollback` and `kae run -s` wait for another kae process, up to five seconds for a
  tool and two for the state, before they exit `4` (`lock_busy`). `kae use --auto` still fails at
  once. A bare `kae rollback` also exits `4` when the newest backup changed while it waited.
- Ctrl-C, SIGTERM and a closed terminal no longer leave the wrong login live. `kae run -s` waits for
  its child and puts the previous login back; `kae add` and the global `kae relogin` finish the
  capture or the restore, except that a Ctrl-C during the official login of
  `kae relogin claude <account> --scope global` ends that login and captures nothing; `kae use`
  and `kae rollback` finish once they have written a login. A signal before the child or the login
  starts exits `128` plus its number, and so does a `kae run -s` with a login to put back whose
  child a signal ended; in other runs such a child still gives `255`. A login flow that ends with
  no login live restores the previous one without `--restore` too ([CLI.md](docs/CLI.md) § kae run Semantics and § kae add Semantics).
- The error report of a failed shared `kae use` adds `live_state`: `unchanged`, or `restored` from
  the backup. Without it kae cannot tell; check with `kae status`.
- On macOS, a shared `kae use`, `kae run -s` and `kae run claude <account>` check whose credential the
  account's managed login holds. Another account's stops them with exit `10` (`ownership_mismatch`);
  one kae cannot read gives a warning. `kae use --auto` does not check. A switch to a login that
  kae recorded as rejected warns and goes on.
- A Claude account whose capture records no identity gets the login that captures it again, in the
  message and as `recapture` in the error report in place of `relogin_command`;
  `kae relogin claude <account>` stops for it with exit `10` before Chrome opens. A saved identity
  that cannot be read now stops a switch, a bind or `kae run -s` with the reason `login_unverified`
  instead of `ownership_unverified`: run the command again. The errors of `kae run claude` for an
  expired or unverified login add `relogin_command` ([CLI.md](docs/CLI.md) § Output Rules).
- `kae add` and the global `kae relogin` refuse, with exit `10`, another account's login for an account
  whose capture records no identity, when another record of kae names its owner. They also refuse a
  Claude login whose credential and identity record name different users.
- A Claude shared-config relogin carries the account's own theme, onboarding, MCP servers and
  workspace trust into the new store instead of stopping with exit `10`
  (`claude_settings_conflict`). What it cannot carry is a warning, and `uncarried_settings` in the
  JSON preview (`kind`, `count`, `outcome`). `conflicts` no longer has the kinds
  `private_setting`, `inherited_setting` and `removed_inherited_setting`; the schema keeps them.
  The relogin also records the new login's deadline, so `kae ls` shows it at once.
- `kae run claude <account>` applies workspace trust, MCP servers and other settings added to the real
  home while another Claude of the account runs, instead of exiting `4`. A setting removed or turned
  off there still exits `4`, and the message names its kind.
- `kae doctor` adds the warnings `managed_login_missing` (a Claude account that `kae use` would refuse
  until its re-login) and `account_unreadable` (a damaged account record, before reported as
  `secret_orphan`). A Codex login that cannot be read, such as a Keychain item, is now an `error` of
  `auth_present`, and doctor exits `1`; before, it counted as absent and doctor exited `0`.
  `identity_drift` also covers a live Codex login of another account.
- `kae account rm` removes the leftover secret items that `kae doctor` reports as `secret_orphan` and
  names them in `orphan_keys`, only with the `file` backend; before, it exited `7`. With another
  backend it still does, because the items can belong to another data directory.
- The text of `kae`, `kae status` and `kae doctor` leaves out the tools not in use and names them in one
  line; `kae status --full` and `kae doctor <tool>` show them. JSON is unchanged. Without an account,
  `kae` ends with the first step.
- The check for running Codex turns before a shared switch no longer stops on one unreadable
  conversation or a daemon that was replaced. It reads Codex's own count of turns and tries again
  for up to 30 seconds, and a refusal names `--no-restart` as a way on.
- A switch, a rollback or `kae doctor --yes` right after Codex's managed daemon restarted waits up to
  ten seconds for the account it holds. Before, a second `kae use codex` within seconds of the first
  could give up after two, warn, and leave the daemon on the previous account.
- kae no longer writes an older Codex login over a newer one of the same owner in a saved account. A
  switch warns when only `kae run codex` holds the newer login, and `kae rollback` when it restores
  an older one. Outside macOS, `kae run -s claude` keeps a login that the child refreshed for the
  active account.
- `kae sessions claude` gives `reason: account_choice` also when the usage windows cannot tell the two
  logins apart.
- The menu-bar app switches while the account list refreshes or after a refresh failed, and says why
  a switch stopped, what it left and what to do next. During the wait for a Codex turn it offers a
  switch without a restart, and before a Claude re-login it names the settings that are left out.

## v0.28.0

- `kae quota list --json` and the one-account report (`kae quota list --account`)
  give a fresh row whose required window has zero remaining the status
  `exhausted` instead of `available`, whether its reset is known or not; the
  required windows and the order (`blocked`, then `stale`/`unknown`, then
  `exhausted`) follow `kae quota pick` ([CLI.md](docs/CLI.md) § kae quota
  Semantics). `quota pick` still gives such a row the reason `exhausted` with
  `recheck_at`, or `missing_reset` when the reset is unknown.
- Those reports and `kae quota pick --explain` add `credits` (`depleted`,
  `not_depleted` or `unknown`) to every row and `stop_kind` (`time_based`,
  `credits_depleted` or `unknown`) to a stopped row. Codex rows derive both from
  the App Server's rate-limit response that carried the windows; Claude rows and
  Codex rows observed only from the rollout read `unknown`. Watch launch
  candidates carry neither.
- `kae schema` adds `exhausted` to `quota_account_status` and
  `quota_saved_status`, and the definitions `quota_credits` and
  `quota_stop_kind`. Enum values may now be added without a schema version
  change, and readers must accept unknown values ([CLI.md](docs/CLI.md) § kae
  schema Semantics).

## v0.27.0

- Cursor CLI and Grok Build are out of scope for now ([PRODUCT.md](docs/PRODUCT.md)
  § Tool Tiers): the menu-bar app no longer shows cursor, and the `cursor-agent`
  adapter stays in the CLI unmaintained, with no support promise and not
  re-verified (cursor-agent 2026.12.15 added a DPoP key that may not be exportable
  and rotates refresh tokens, so restoring a saved login no longer holds).
- `scripts/install.sh --with-app [--app-dir DIR]` also installs the Desktop app
  (macOS, Apple Silicon only; app in `~/Applications`, or `KAE_APP_DIR`) from a
  release whose `checksums.txt` lists `kagikae-X.Y.Z.zip`. It checks the ZIP's
  SHA-256, extracts it, removes the quarantine attribute, verifies the signature
  before it places the CLI, and any refusal installs nothing
  ([DISTRIBUTION-VERIFY.md](docs/DISTRIBUTION-VERIFY.md) § Desktop app through
  install.sh). The Desktop declaration's install task now clears the attribute too.
  v0.27.0 is the first release that publishes the app ZIP (`kagikae-0.27.0.zip`,
  ad-hoc signed, without a Developer ID or notarization) and the launcher archive
  signed as the Packslip project `github.com/webkaz-labs/kagikae/desktop`
  ([DISTRIBUTION-VERIFY.md](docs/DISTRIBUTION-VERIFY.md) § Desktop release publication).
- agy switching is stopped for now: agy 1.5.x mirrors and heals its token between
  the keychain item and a fallback file, so a keychain-only switch can be reverted
  from a stale file. `kae use`, `kae add`, `kae relogin` and `kae run -s` refuse agy
  with exit `5` (`unsupported`), a profile skips it with a warning, and
  `kae doctor agy` reports an `unsupported` warning and exits `0`. Accounts captured
  before stay listed, and `kae env` / `kae run --env` are unchanged.
- `kae doctor` no longer reports an `upstream_version` warning (installed version
  past the verified one, or assumptions unchecked for months) for a tool its adapter
  refuses as a whole: opencode, agy, and cursor off macOS keep their single
  `unsupported` check.
- `kae doctor` and a copilot switch warn when copilot may keep its token in plain
  text, which a switch does not move; the exit code is unchanged
  ([ADAPTERS.md](docs/ADAPTERS.md) § Plain-text token store).
- `kae use`, `kae run -s`, `kae use -i`, `kae run -i`, `kae pin`, `kae run
  --shared-config` (the saved login) and `kae add` refuse a codex login whose
  `auth.json` carries `other_sessions`, the second saved login of codex's
  `chatgpt_account_switching` feature, with exit `10` (`unsafe_refused`), and the
  recaptures decline it. The switches refuse before a backup or a write; `kae add`
  refuses after its login flow (the backup and the new codex login are already written,
  and without `--restore` it stays current); a refused profile bind may already have
  written the tools before it; `kae rollback` is not refused
  ([CLI.md](docs/CLI.md) § kae use Semantics).
- OpenCode switching is stopped for now: OpenCode 2.5.1 moved its credentials from
  `auth.json` into a database kae has not verified, so `kae use`, `kae add`,
  `kae relogin` and `kae run -s` refuse opencode with exit `5` (`unsupported`).
  `kae doctor opencode` reports an `unsupported` warning and exits `0`. Accounts
  captured before stay listed, and `kae run --env opencode` is unchanged.
- A profile-wide `kae use` (bare and `--auto` too), `kae run -s <profile>` and
  `kae rollback` now drop a tool its adapter refuses as a whole, with one warning,
  and apply the rest ([CLI.md](docs/CLI.md) § Exit Codes). This covers opencode and
  also cursor off macOS, which before failed the whole command with exit `5`.

## v0.26.0

- `kae approve claude <from> <to>` writes the account-move approval of one
  named pair of registered Claude accounts and no other; a pair across
  organizations still needs `--cross-organization` (usage error `64` without it,
  nothing written), an approved pair writes nothing and says so, and an
  unregistered account is `not_found`. `--dry-run`, `--yes` and `--json` work as
  before, and Tab completion offers the accounts. `kae ls` names this form
  beside its note that the approvals command covers every pair.
- `kae run claude <account>` gives the account's private Claude configuration
  the real home's acknowledgements of Claude's screen notices, such as Code
  Mode's caveats, so a launch or resume under another account no longer stops at
  a notice already answered. The members are chosen by a tested name shape, so a
  notice Claude adds later is carried too; consents to dangerous modes, billing,
  organizations and data use are not. They are added only where the account has
  no value of its own, also while another Claude of the account runs (under
  Claude Code's save lock), and never make a launch return `lock_busy`; a held
  save lock leaves them to a later launch with a warning. `kae doctor` names
  the ones still missing and the `true` members kae does not carry
  (`claude_acknowledgement`).
- A shared-config launch renders the account's copy of the real
  `~/.claude/settings.json` again whenever it differs from the real file, also
  while other launches of the account run, so an edit of the user settings
  reaches the account's next launch; before, the copy waited for a launch that
  prepared the home exclusively. A copy whose digest file a crash lost is kae's
  again when its content matches.

- The menu-bar app's Project page binds a folder that has no binding of its own:
  choose one profile and shared or isolated (shared first), review the plan of
  `kae pin --dry-run --json` (per tool what applies now and after, what stays on a
  binding above, the paths written and the Git exclusion), and Bind applies it with
  `kae pin --json --expect-plan <digest>`. The folder shows as Bound once the
  bindings read again list it; a refusal returns to the form with its reason and
  asks for a new check.
- `kae profile list` (`ls`) lists the profiles with their accounts and the
  default, and `--json` gives the new `profile_list_report`; before, the
  subcommand exited `64` with a pointer to `kae status`. `kae profile
  save|set|unset|rm` name each bound directory that records the profile with the
  `kae pin` that re-binds it in its mode, since an edit reaches a bound directory
  only at its next `kae pin`; `profile_report` adds `bound_directories`
  (`directory`, `mode`), `bound_directories_incomplete`, `removed_profile`,
  `removed_companions` and `cleared_default`. `unset` of a profile's last
  mapping deletes the profile with its companion settings, and now says so and
  warns per bound directory as `rm` does. The menu-bar app's Management gets a
  Profiles page that creates, changes and deletes profiles and sets the default
  through these commands, each reviewed with its dry run and checked again on
  Apply.
- `kae pin --dry-run [-s|-i] <profile>` previews binding a directory that has no
  binding yet: each tool's account, a tool with no saved login, and per tool what
  applies there now and after. A binding above is replaced only for the tools the new
  binding sets; the others stay on it. `--json` adds a store an earlier binding left,
  the companion variables the binding above keeps setting, the paths the apply writes
  and the Git exclude file. `kae pin --json --expect-plan <digest> [-s|-i] <profile>`
  binds it only when, checked again under the directory's lock, the directory, its
  fragment, the profile, the binding above and the saved accounts are as previewed,
  and otherwise writes nothing. A failure before the fragment reports `not_bound`
  with its cause. `kae pin <profile>` and the one-tool re-bind are unchanged.
- The menu-bar app shows, on each Claude row that offers a shared global
  switch, how many open conversations that switch may stop at Claude's account
  choice: a short warning line in Overview and the full sentence in the row's
  and the switch action's description, in Overview and in the account table.
- After a shared Claude switch, `kae sessions claude` adds `reason:
  account_choice` to a `pending` row whose conversation may be stopped at
  Claude's account choice, judged as the check before `kae use` judges it, and
  human output says so beside "waiting for the next request" with a count under
  the summary line. The menu-bar app shows the same reason in the switch
  details.
- `kae run --resume <uuid> claude <account>` stops before launching, exit `10`
  (`claude_account_choice`), when the conversation may stop at Claude's account
  choice under that account, and names the pair and the `kae approve claude`
  command (with `--cross-organization` across organizations). The JSON error
  report adds `resume_account_choice`, the preview's object. On a terminal, a
  pair in one organization is offered once with the write of `kae approve
  claude`; `--no-prompt`, `--exec`, `--json` and no terminal stop without
  asking. The new `--force` resumes anyway; an answer kae cannot judge warns
  and launches. The explicit form `kae run claude <account> -- claude --resume`
  is not checked.
- `kae app open codex <account>` opens the ChatGPT app with another saved codex
  account beside the shared one (macOS). The app gets a copy of the saved login
  without its refresh token, so no browser approval is needed, and keeps its own
  conversations and settings. `kae relogin --watch` and the automatic job keep the
  copy of an open app current when they can renew the account's shared-config login;
  otherwise `kae app open` names the deadline and the commands. `kae app list` shows
  these apps and the shared one, with its account when kae can confirm it, and
  `--light` leaves out the logins and the sizes. `kae app rm codex <account>` deletes one with its
  conversations on this Mac, and `kae app open codex` opens the shared app, the one on
  the real Codex home, which the Dock may not do while another one runs, or brings it
  to the front. On macOS the menu-bar app opens both from the codex accounts and shows
  which are open. While such
  an app runs, `kae use`, `kae add` and `kae rollback` neither quit nor relaunch
  ChatGPT and warn instead. `kae account rm` refuses an account that has an app, a
  codex command typed in a terminal inside such an app exits `10`, and `kae doctor` reports
  `chatgpt_app`.
- `kae account`, `profile`, `env`, `companion` and `preservation` answer `--help` and `-h`
  with their usage instead of an unknown-subcommand error.
- `kae run codex <account>` starts another Codex while the account is in use,
  instead of exiting `4`. The command is the same. The further Codex runs on a copy
  of the login without its refresh token, with the settings and conversations of a
  direct launch. A note says when the copy expires and what extends it:
  `kae relogin --watch` and the automatic job replace the copy of a running Codex
  when they can renew the login, otherwise log in again and start that Codex again.
  Logging out in it deletes only the copy. A launch that requires the
  terminal-local connection (`--terminal-local`, `--pass-env` or
  `terminal_local = "always"`), `codex login`, `codex logout` and a child other than
  `codex` still exit `4`, and so does a launch for which kae cannot make the copy,
  after a warning that says why. While such a Codex runs, `kae account rm` and
  `kae account rename` of the account exit `4`, and in a shell started from it, the
  commands that a terminal inside an app of `kae app` refuses exit `10`. The JSON
  shapes do not change: `kae run --connection-status` lists it as `direct`.
- Canceling or timing out an AI task label in the Desktop Luna trials no longer
  ends Codex in the middle of a login renewal, which could sign the account out.
  The trial reports at once, but generation goes on in the background and can use
  quota: Codex gets up to five minutes from its start to finish,
  and a second request waits for it. After the app quits, nothing enforces that
  limit. The guarded Luna pilot still cannot save a renewal.
- A codex capture no longer replaces a saved login that can be renewed with one that
  has no refresh token. It exits `10` and keeps the saved login.
- The menu-bar app chooses a project with **Choose folder** in the system's folder
  dialog. A folder with no binding of its own shows whether a newly started Claude or
  Codex uses the binding of a folder above, with a button that goes there, or the
  global selection. Another spelling of a bound folder shows the recorded binding.
- The note after Ctrl-C in `kae relogin --watch` says that Codex usually finishes
  within two minutes; it can take longer.
- Removed: `kae mise shared-login`, `kae completion <shell> --shared-login` and
  `kae run --current`. Start `claude` and `codex` by name: `claude` follows
  `kae use`, and so does `codex` while its `daemon_auto_start` is on. A Codex
  session outside the managed daemon (`--no-daemon`, or automatic start off)
  keeps the account it started with. No earlier release had these commands; only
  development builds did. Aliases such a build registered now stop every
  `claude` and `codex` in a mise shell, so run
  `kae mise shared-login disable` before you upgrade, or afterwards delete the lines from
  `# >>> kae mise shared-login >>>` to `# <<< kae mise shared-login <<<` in
  `config.local.toml` of mise's global directory (`MISE_CONFIG_DIR`, or
  `$XDG_CONFIG_HOME/mise`, by default `~/.config/mise`), and
  `conf.d/kagikae-shared-login.toml` there if it exists, then open a new shell.
  Of these aliases, `kae uninstall` removes only the ones kae registered; delete
  the same aliases written by hand yourself. In a shell startup file, drop
  `--shared-login` from the `kae completion` line.
- A `kae use` that changes codex's account counts the open codex terminals
  outside the managed daemon, which keep the account they started with, and
  says how to move one, in place of the fixed warning. The `session` item of
  `residents` adds `terminals` (`staying`, `own_login`, `unknown`), and its
  `observed` and `outcome` can now also be `present` or `absent` and `none`. The
  switch and its exit code do not change. Without a readable process list the
  fixed warning and the previous item stay.
- `kae use` checks open Claude conversations before a shared switch that changes
  the Claude account. When one may stop at Claude's account choice, because its
  owner has no approval for the target account, the switch exits `10`
  (`claude_account_choice`) before it writes anything, and the error report
  carries `account_choice` with the count, the pairs and the `kae approve claude`
  command. The new `--force` switches anyway; `--yes` does not. `--auto` and
  `--dry-run` only report. A conversation kae cannot judge is a warning. Claude
  results add `results[].account_choice`, and the registry object of `kae
  sessions claude` adds `unreadable_records`. `--force` with `-i` exits `64`.
- `kae ls` and `kae quota pick --tool claude` show how many open Claude
  conversations a shared switch to each account may stop: Claude rows add
  `account_choice` with the count, the pairs and the approval command. A
  `kae quota watch` with `KAE_QUOTA_LAUNCH_CANDIDATES=2` adds it to its Claude
  launch candidates; `1` is unchanged. The preview of a Claude resume
  (`kae run --dry-run --resume`) adds `account_choice`, whose `stop` is
  `possible`, `none` or `unknown`. With your
  own `CLAUDE_CONFIG_DIR`, kae cannot check these conversations: `kae use` warns
  and switches.
- kae no longer cuts off a Codex login renewal, which could sign the account
  out. An idle renewal (`kae relogin codex <account>`, the watch and the
  automatic job) waits up to 75 seconds, and a renewal or a standalone
  `kae quota codex` read that kae stops waiting for, by timeout, Ctrl-C or
  kae's own exit, is left to finish while the Codex lock stays held. A shared
  App Server gets a minute instead of three seconds to exit after its last
  client, and a launch for that account waits up to 75 seconds and says so.
  Scheduled Codex renewals start up to 30 minutes before access expiry (a
  quarter of the token's lifetime when that is shorter) instead of five.
- The automatic Claude job no longer leaves a signed-out login silent. When
  official Claude Code reports the selected login signed out, the pass records
  a provider rejection and goes on to the browser re-login, which waits for
  your approval, but only when the status names the selected generation and the
  Keychain item revision, read as before around the status, is unchanged
  across it and newer than the one kae last recorded for the generation;
  otherwise its row in `kae relogin --automatic status claude` is
  `unavailable` with the new reason `signed_out_unverified`. A row also
  reports `reference_stale` when the user settings still name an earlier
  generation after a re-login, naming `kae use claude <account>`, and then
  shows no deadline. `kae statusline claude` appends a short note for the
  account it names while the job is enabled: an approval is waiting, the login
  is no longer valid or may be signed out, the settings name the previous
  login, the login ends within seven days, or the job has stopped (no pass for
  15 minutes while the Mac was awake). It reads only the job's record, with no
  Keychain read, lock or child process.
- On macOS, `kae use claude <account>` switches by reference. It no longer copies the saved
  login into the global Keychain item; it writes the
  `CLAUDE_SECURESTORAGE_CONFIG_DIR` entry in the `env` of
  `~/.claude/settings.json` to the account's selected managed login, which
  ordinary Claude and open conversations use from their next turn. An account
  with no selected managed login exits `10` (`managed_login_required`, naming
  `kae relogin claude <account>`); one whose managed login
  signs in as another account or cannot be checked exits `10`
  (`ownership_mismatch`, `ownership_unverified`). `--dry-run` lists the settings
  entry in `actions`, and claude results add `results[].account_store`. Backups
  and `kae rollback` record and restore the entry. On macOS a claude `kae run -s`, and a
  profile run that includes claude, now always runs on the account's selected
  managed login, whatever the user settings hold. An account with no selected
  managed login exits `10` (`managed_login_required`) even if `kae use claude`
  never ran; select one first with
  `kae relogin claude <account>`. A `claude` child gets the
  login through `--settings`, merged with a `--settings` the command already has;
  one kae cannot merge exits `10`. Any other child (a shell, `codex`, a profile
  run) gets kae's claude entry first on its `PATH`, so a `claude` it starts by name
  runs on the run's login too. The run exits `10` when the entry directory
  (`run-entry/` under the data directory) is a link, another kind of file or
  another user's; remove it, then run the command again. The entry stops a
  `claude` with exit `10` when its `CLAUDE_CONFIG_DIR` names another kae Claude home,
  when its `--settings` cannot be merged, or after 16 entries in one chain of
  processes. The child's `CLAUDE_CONFIG_DIR`, and that of a `claude` the entry starts
  without one, names the managed login's directory, the private configuration
  directory `kae run claude <account>` uses, prepared as that launch prepares it,
  without its sign-in status check or its refusal of authentication overrides in
  the environment; a preparation that fails stops the run with that launch's exit.
  The child's `claude` keeps its account record there, so `~/.claude.json` does not change
  during or after the run and kae writes nothing back. With the user's own
  `CLAUDE_CONFIG_DIR` the child keeps it; when the identity record there changed
  during the run, kae writes it back and warns that the run's `claude` most likely
  changed it; the warning does not change the exit code. `kae account rm claude`
  exits `10` for the account the entry or
  kae's record names, even with `--force`. While the entry holds a non-empty
  value, or the settings cannot be read, `kae add claude <account>` without
  `--restore` for an inactive account restores the previous login instead of
  making it active and names `kae relogin claude <account>`
  and `kae use claude <account>`. `kae uninstall` lists the entry as
  `kind: "claude_user_settings"`. Only the macOS relogin enrolls a managed
  login, so on Linux and other platforms `kae use claude`, its `--dry-run` and
  a claude `kae run -s` or profile switch or run keep copying the saved login
  (`claude-file-patch`) as in v0.25.0, need no managed login and write no
  settings reference. There they copy the snapshot as it is and do not read
  or harvest the account's credential store.

- `kae ls account --json` and `kae quota watch` rows add
  `user_settings_reference: true` for the claude account whose managed login the
  user settings name and kae's `real-home` record names.

- One Claude re-login. The desktop app reads the new fields and tokens below.
  - JSON: `relogin_command` (an argument vector) on Claude account rows, on
    errors such as `managed_login_required` and on doctor checks;
    `claude_login_mismatch` in `kae ls account --json` and
    `kae status --json`; the doctor check code `current_login_other_account`;
    the managed-login observation state `rejected`; in
    `kae relogin --automatic status [claude] --json`, `last_checks` (with
    the check reasons `browser_profile_not_ready` and `login_rejected`),
    `job_stopped_reason` and `job_stopped_at`, an enumerated `reason`, and in
    the Claude report `ordinary_relogin_command`, the re-login the ordinary
    sign-in reminder names.
  - Exit codes: while the real Claude user settings name a managed login,
    `kae relogin claude` outside a bound directory, its `--scope global`
    form (also with `--dry-run`), `kae add --restore claude` and
    `kae add claude <account>` for the active account exit `10`
    (`ordinary_uses_managed_login`) before any lock, backup or login. For the
    active account this changes `kae add --restore claude` from exit `64` to
    `10`. A `kae add claude` without a name whose login is the active account
    captures it, restores the previous login and names
    `kae relogin claude <account>` instead of keeping the new login live.
  - `kae relogin claude <account>` without `--scope` outside a bound
    directory now renews the account's managed login, and enrolls the first
    one, on macOS where that relogin can run and wherever the real Claude user
    settings name a managed login; elsewhere it keeps the earlier inference,
    and the re-login messages and `relogin_command` name the global login
    (`kae relogin claude` for the active account,
    `kae add --restore claude <account>` otherwise). Where that relogin
    renews the managed login and the real Claude user settings name no
    credential directory, the messages for the active account
    add `kae use claude <account>` after that re-login; `relogin_command`
    stays the re-login.
  - Text output: a Claude statusline now starts with `kae:<account>`, the
    launch's account or, in an ordinary terminal, kae's current Claude
    account, whenever kae knows it, so a statusline that combines kae's with
    its own shows that label first. A `/login` as another account than kae's
    current one adds a warning to the ordinary terminal's statusline and to
    the stderr of `kae ls`, `kae status` and `kae use`, naming
    `kae relogin claude <account>`, followed, on macOS, by
    `kae use claude <account>` while the real Claude user settings name no
    credential directory.
  - The automatic job's worker exits `0` (Codex) or `5` (Claude) when it
    stops on a stale executable binding. The Codex stop clears on the job's
    next pass or `kae relogin --automatic enable`.

- Update the CLI and the app together: the app reads the JSON fields and
  tokens above. `state.json` moves to `state_version` `3`
  for the `real-home` record of the switch by reference. kae v0.25.0 and
  earlier, including the kae an older app bundles
  (`kagikae.app/Contents/Helpers/kae`), read that file and drop the record when
  they rewrite `state.json`; a later relogin then no longer moves the reference,
  and ordinary terminals stay on the old login. On macOS, after the update,
  ordinary Claude terminals still read the global login: run
  `kae relogin claude <current account>` once, then
  `kae use claude <current account>`, so that they read the account's managed
  login. An automatic re-login job finds Codex and Claude again on each run but
  keeps the kae path it was enabled with, so after the update run
  `kae relogin --automatic disable` and `enable` again (with `claude` after the
  action for Claude) when the job names an older kae.

- `kae schema --json` now describes every JSON report kae prints, not only the
  error object and the `kae quota` and `kae ls` reports.

- Bindings on a Claude managed login: `kae doctor --json` adds the check code
  `managed_binding` for a bound directory that names a previous generation,
  another spelling of the selected one, or an account with no selected login,
  and reports the selected login's deadline as `credential_stale` or
  `credential_expiring`. The statusline reports such a shell with the scope
  `managed_login`. Unnamed `kae relogin` there renews the managed login, and
  `--scope directory` there exits `7`; a generation of another account exits
  `10`. `kae preservation restore` into such a directory exits `10`. Re-running
  `kae pin` or `kae use -i` keeps the binding on the managed login and exits
  `10` (`managed_login_required`) without a selected login, or `4` while the
  native lease is busy. Adopting a managed login exits `10` when its
  selected generation signs in as another account (`ownership_mismatch`)
  or its identity cannot be read (`ownership_unverified`); the message names
  `kae relogin claude <account>`, or a new capture when the saved capture records
  no identity. `kae pin --expect-plan` makes that check before it writes the
  pin record.

- `kae account rename claude` keeps a managed login reachable: the login stays
  under the old name, `state.json` records it as the new name's place
  (`claude_login_places`, and `bound_as` on directory records). Launch, quota,
  deadline observation and renewal of the new name use that login. The new
  name's next login that makes a generation under it (the named shared-config
  relogin, unnamed `kae relogin` in a bound directory, or scheduled browser
  renewal) moves its bindings and drops the place. Until then, capturing or
  renaming another account to the old name exits `10`, also under
  `--dry-run`; a named `kae add` refuses before its backup and browser login.
  The rename exits `4` while a launch, adoption or renewal of either name
  holds its native lease. Commands that decide from these records exit `10`
  when `state.json` cannot be read.

- `state.json` carries `state_version` `3` while it holds the `real-home`
  managed-binding record and `2` while it holds other managed-binding
  records or login places. kae refuses a file with a higher version; kae v0.25.0 and earlier
  read the file and drop the records when they rewrite it.

- `kae quota watch` explains by default, in JSON and text, why a row obtained
  no new reading: an unreadable, missing or expired saved credential, a
  managed Claude read that could not start (lease held, Keychain item not
  verified, Claude Code missing or slow, owner mismatch, time budget used), an
  unreadable usage cache or a tool without a quota source. Codex, Cursor and
  Copilot rows are included. The former `KAE_QUOTA_*_REASON` opt-in variables
  have no effect. Update Native together with the CLI.

- After a shared Claude or Codex switch, `kae use --json` reports
  `session_adoption` as `pending`, `unknown` or `unverified` instead of always
  `unverified`. The new `kae sessions claude [--json]` lists the real-home
  shared sessions the opt-in statusline bridge recorded, and both
  `kae sessions claude` and `kae sessions codex` add an `adoption` object per
  conversation (`pending`, `adopted`, `not_adopted` or `unknown`) and for the
  report. Claude compares rate-window reset times only; Codex reads turn times
  and states and probes the daemon's account once after the switch; the switch
  itself never connects to a daemon it restarted. Native shows the rows in the switch
  details.

- Native account details and the quota outlook repeat less text. A charted
  period's saved estimate sits under its chart instead of on a second saved
  line. An unavailable reason is a short word or info icon beside its period;
  a failed, refreshing, waiting or inactive reading keeps a short word in the
  warning color. The reasons and an unknown response time move into Estimate
  and response details. The previous-period legend and the "Previous pace" line
  are shorter, with the full sentence in the tooltip and for assistive
  technology. An outlook card shows a shared recording time once.

- Native account details chart every saved reading of the current 5h or 7d
  reset period with the previous period dashed at the same elapsed time, in
  Cumulative and Pace (percentage points per hour) views. Seven-day charts
  offer the last 24 hours, and arrow keys or the pointer show one reading's
  exact time and value. "If the previous period repeats" gives the interval in
  which usage would reach 100%, or the usage where the previous readings end.
  Gaps, decreases and readings from another capture, reset or source are not
  joined. `kae quota history --account <tool>/<account> --json` provides the
  same report.

- `kae quota list --account <tool>/<account> --json` reports the saved quota of
  one registered Claude or Codex account as `quota_saved_account_report`:
  `status` (`available`, `stale`, `unavailable` or `unknown`), the reading's
  times and the current windows. It reads no credentials or history and sends no
  provider request. An unregistered account exits `7`.

- The Overview re-login panel of the selected global Codex account reviews the
  ordinary login, saves its browser approval with application pending, and
  discards that approval explicitly. `--browser-login discard:<id>` removes
  only the named Codex approval. It reports `prepared_login_changed` when a
  different approval stays in place. Repeating ordinary prepare keeps a still
  applicable approval with its original ID and deadline. Chrome opens when a
  new approval is needed.

- A verified Codex App Server reading that denies included usage
  (`ordinaryUsageAllowed: false`, Codex 0.175.0) makes the account's pick and
  watch launch candidate `ordinary_usage_denied` even when its percentages
  have room or reset. A newer verified allowance clears the denial, and a new
  capture does not inherit it. The watch can record a verified permission
  without a current window.
  `kae quota codex --json` adds `ordinary_usage_allowed` when the response
  states it. Native shows the reason in candidate details.

- The menu-bar app distinguishes a verified Codex turn wait from a Chrome
  approval wait. Account operations can report stages on an opt-in pipe
  while keeping the final JSON report unchanged.

- `kae quota pick --explain` names each account's required and limiting
  windows and, for exhausted accounts, when their exhausted windows reset.
  Without an eligible account, the report returns the earliest future recheck
  time among exhausted accounts with known resets. `recheck_timing` identifies
  incomplete reset timing. Weekly-only Codex readings remain ineligible.

- Account listings and quota watches emit the CLI's account decisions and
  available previous-period projections without compatibility environment
  variables. Native uses the matching CLI for quota forecasts, warning targets
  and the recorded starting selection. Update the CLI and app together.

- macOS listings and the menu-bar watch can use a registered account's managed
  Claude login to obtain quota when the saved credential cannot make a
  request or receives HTTP 401. Claude Code can renew its own login. Quota retains previous
  readings when renewal overlaps a read, and the watch reports the
  corresponding reason `claude_store_revision_changed`.

- A failed `kae relogin claude <account> --scope global` leaves the registered
  snapshot in place. If the current credential passes the existing checks,
  kae leaves the live store in place and returns `auth_unchanged` with a retry
  command.

- Codex shared switches distinguish the updated default login from a daemon
  restart and unverified adoption by open sessions in the CLI and Native.

- Manual shared profile switches that include Codex wait for active turns,
  then recheck the daemon before applying the profile. A refusal leaves all
  profile accounts in place and uses the existing switch reason codes.

- `kae quota claude --json` reports a reason when the one-shot quota check
  fails. The menu-bar overview shows the corresponding message.

- Ordinary listings can refresh due Codex quota through the same verified
  App Server and file sources as the menu-bar watch. Cached-only listings stay offline.
  Listing JSON includes the original App Server receipt time on replay by default.

- Usage-window JSON omits an unknown reset time while preserving the reported
  percentage. Existing records with an explicit zero time remain readable.

- Display the last verified Claude quota for a still-open disputed window
  when the account's statusline has no usable percentage.

- The menu-bar app retains a verified Codex App Server quota reading at its
  original time when the watch restarts or the server is temporarily unavailable.

- Claude automatic maintenance can check the sign-in deadline for an idle,
  verified shared-config login even before dedicated Chrome setup.

- The menu-bar overview and re-login list can show fresh Codex file login
  evidence from a verified quota response when App Server login is unverified.

- Claude shared-config expiry observations can include a reason when verification
  fails. Account listings include available reasons. JSON quota watches opt in
  with `KAE_CLAUDE_LOGIN_OBSERVATION_REASON=1`.

- Claude account listings and the menu-bar app show the verified usage for each
  window. If the statusline readings disagree and no verified value is available,
  the affected window keeps its reset time while its usage is unknown. JSON reports
  the affected periods in `window_conflicts`. A partial statusline update can
  retain a still-open, undisputed window as a display fallback aged from its
  original record.

- The Native quota watch can replace stale Codex quota from a verified
  terminal-local App Server when automatic Codex login maintenance is enabled.
  It tries an available verified server before other eligible acquisition routes.
  Opted-in CLI watches identify this reading as `app_server`.

- On macOS, Codex shared-config startup can recover an orphaned App Server
  reference when the process checks find no matching socket or working directory
  even if a process has the directory open through a file descriptor.

- `KAE_QUOTA_REFRESH_PROJECTION=1` enables the existing `refresh_projection`
  JSON field for requested quota watch snapshots in every watch mode.

- Codex connection status with `--thread` reports `turn_state` in JSON.
  Agents can discover this support through `kae version --json`.

- `kae run --resume <uuid> <claude|codex> <account>` opens a saved conversation
  under the selected account. Claude supports `--no-prompt`. Codex defaults to
  a daemonless launch and accepts `--terminal-local` for a compatible shared server.

- Codex shared app-server launches show elapsed startup time in the terminal.
  Startup failures add a reason and optional `codex_startup` details to the
  existing JSON error report.

- On macOS, CLI and menu-bar users can opt into background renewal for
  eligible managed Codex logins with `kae relogin --automatic`.

- On macOS, `kae add --no-login` prepares a dedicated Chrome profile for a
  recognized Claude or Codex account without opening Chrome. A named relogin
  can set up and use the profile when browser approval is needed.
  `--setup-browser` explicitly opens the dedicated profile for a registered
  account.

- Named Codex relogin can apply a new Chrome approval to an eligible running
  terminal-local App Server with stock Codex 0.172.0. JSON reports
  `app_server_reauth` after confirming the server loaded the new login.
  `--browser-login apply` can also use this route for a prepared approval.

- Named Codex relogin can save Chrome approval while clients are open and
  apply it after the clients close or the next eligible interactive launch.
  `--browser-login` still exposes prepare, apply and discard separately.

- `kae relogin --watch` renews eligible running and idle Codex logins before access
  expiry and reports deadlines for saved Claude logins.

- Named Codex relogin can renew an independently verified login on the
  running shared App Server or through a short-lived App Server when the
  shared-config store is idle. JSON reports `app_server_refresh`.

- `kae relogin codex <account> --device-code` supports official approval
  from another device for idle shared-config stores on macOS and Linux.

- Codex terminal-local clients cannot switch the shared server’s workspace.

- Managed Codex relogin and preservation restore coordinate the final file
  write with Codex's native authentication commit lock.

- On macOS, interactive `kae run codex <account>` can open the configured
  Chrome profile to renew the managed login before starting its shared server.
  The launch report adds the `codex_shared_login_required` reason.

- `kae relogin codex <account>` targets the managed shared-config login even
  when there is also a global or bound login for the account.
  `--scope shared-config` remains supported. If the managed store is missing,
  the command exits 7 with `scope_unavailable` on macOS.

- On macOS, Claude relogin and `/login` in Claude Code launched by `kae run`
  open the account's configured Chrome profile.

- The native overview separates Codex managed shared-config login state from
  the saved relogin deadline. The opt-in watch stream adds `managed_login`.

- Codex shared-config launch reports `codex_shared_refresh_conflict` with
  recovery guidance when an expired captured refresh token differs from a
  newer, matching global file login.

- `kae relogin` shows an account picker in interactive terminals when several
  current targets qualify. Automation can specify the tool to choose a target.

- `kae relogin --due --dry-run` reviews stale, expiring, and unknown Claude
  and Codex snapshots with store resolution and configured browser profiles.
  Add `--json` for a versioned report.

- On macOS, `kae relogin codex <account>` can refresh an existing managed
  shared-config login through its configured Chrome profile. A successful JSON
  report identifies the store and the saved recovery record when present.

- `kae run claude <account>` and file-backed `kae run codex <account>` now default
  to a process-scoped login with shared configuration and sessions. Codex
  Keychain captures default to isolation. Pass `-s` to temporarily switch the
  normal-home login as before. See [Run semantics](docs/CLI.md#kae-run-semantics).
- Codex shared-config can share symlinked `AGENTS.md` and
  `AGENTS.override.md` from safe home-directory Markdown files. Refused
  symlinks are identified in the error.
- Allow Codex terminal-local joins across login shells and direct launches
  with matching server settings. Mismatch diagnostics name the affected
  environment variables without showing values.
- Allow a separate startup window for Codex shared-config servers to index
  saved sessions. A compatible retry can join the same starting server.
- Shared-config launches support `--exec`. Claude also supports `--no-prompt`
  with structured login and setup refusals, permission-only `--settings`, and
  `--relink-shared-config` with a dry-run preview and a backup of local overrides.
- Added quota watch and history, one-shot native-client quota reads, and versioned
  `quota list` and `quota pick` reports with per-window reset times. Listings keep
  the five-hour and weekly windows together in human output. See
  [Quota semantics](docs/CLI.md#kae-quota-semantics).
- `kae quota list` and `kae quota pick` JSON account rows include
  `relogin_by` when the saved login's deadline is known.
- `kae quota pick --json --explain` includes each account's selection or skip
  reason with its recorded windows and timestamps.
- Added local Claude statusline input, explicit Codex session observation and
  guarded single-tool Pin preview and Apply. See [Claude statusline input](docs/CLI.md#claude-statusline-input),
  [Session observation](docs/CLI.md#kae-sessions-semantics) and
  [Pin preview](docs/CLI.md#kae-pin---dry-run---json-tool-account).

- Codex terminal-local selection defaults to terminal and Codex support checks.
  Set `[tools.codex].terminal_local` to `auto`, `always` or `never`.
- Added `[tools.codex].terminal_local_env` for additional executor-only environment names.

- Added versioned Codex connection status with PID, account, route, thread load
  and terminal-local control ownership. Use `kae run --connection-status --json codex <account>`.
- Added repeatable `kae run --pass-env NAME` for caller context in terminal-local
  Codex executors. Callers supply their variable names explicitly.
- `kae version --json` lists the `codex-terminal-local-v1` capability so
  integrations can detect support for the Codex launch and connection contract.
- Added machine-readable `reason` values for terminal-local launch refusals.
  Existing exit-code classes and the process-replacement meaning of `--exec`
  are preserved. Codex shared-config launches report `lock_busy` as the reason
  for other lock-busy refusals. See [Codex connection status](docs/CLI.md#codex-connection-status).
- A named-account `kae relogin --dry-run --json` report can include optional
  `chrome_profile` metadata for a configured account. See
  [Targeted preview](docs/CLI.md#targeted-preview).
- On macOS, `kae relogin claude <account> --verify-browser` checks the configured
  Chrome login against the registered capture and discards the temporary store.
- On macOS, `kae relogin codex <account> --verify-browser` checks that a login
  from the configured Chrome profile matches both the saved user and workspace.
  See [Codex browser login verification](docs/CLI.md#codex-browser-login-verification).
- Japanese re-login guidance now reads `再ログイン: <command>` in CLI output, the
  Claude statusline and Desktop; English output is unchanged.
- While the Claude user settings name a managed login, `kae doctor` keeps reporting
  `credential_owner_mismatch` (`kae use -i`, `kae run -i` and bound directories still
  build the account's store from the saved credential) but says only that ordinary
  terminals, `kae use` and `kae run -s` are not affected and that `kae use -i`,
  `kae run -i` and bound directories may run as the other account. It names no repair, since the global relogin
  exits `10` under a reference.
- Desktop Settings shows **Resume automatic renewal** for a stopped Claude job
  (`job_binding_stale`). It runs `kae relogin --automatic disable claude` and then
  `kae relogin --automatic enable claude`.
