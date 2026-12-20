# Release Acceptance

Release-specific assessments distinguish isolated fixtures, installed-tool
observations and live account checks. Read the applicable section before running
it: a fixture result does not establish live credential health. Account
combinations outside the release run are classified in
§ Optional account-combination checks. [VALIDATION.md](VALIDATION.md) owns the
commit gate and the smoke procedures beside the surfaces they check.

**Every result is recorded here, under the check it settles, naming the exact
candidate revision it was run against and the release tag when one exists.** This
document owns the results; results recorded elsewhere are invisible to the next run.

## Desktop app with stable CLI — synthetic ZIP trial (2026-12-10)

A fictional package ran through mise 2026.12.2 on macOS arm64. The CLI was
built from `fac13e78`, the revision with
`__install --expected-sha256`. HOME, XDG roots, `MISE_*` directories,
`TMPDIR` and `MISE_BREW_CASK_OPT_APPDIR` were in one owner-only (0700)
directory, and outbound proxies were blocked except loopback. Two synthetic ZIPs
(1.0.0 and 2.0.0) held `kagikae.app` with that CLI at `Contents/Helpers/kae` and
a top-level `NOTICE`. The 2.0.0 CLI was built with `-ldflags='-s -w'` for a
different digest. A loopback HTTP server served them. The synthetic `mise.toml`
declared `macos-app:kagikae-mock` with the ZIP's SHA-256. Its one task ran
`mise bootstrap packages apply macos-app:kagikae-mock`, then the bundled
`kae __install --yes --source-kind local_build --destination
"$HOME/.local/bin/kae" --expected-sha256 "$KAE_EXPECTED_SHA256"`. The task read
the expected CLI digest from the fixture's `[env]`. That fixed value stands in
for a release's signed digest and is not provenance. The app was not launched.

Results, each from one `mise run` of the task:

| Step | Exit | Observation |
|---|---|---|
| Fresh install | 0 | App 1.0.0 placed; stable CLI equals the bundled CLI; mode 0755; active receipt; no history |
| Retry, same declaration | 0 | mise reported the package already installed; executable and receipt byte-identical |
| Declaration updated to 2.0.0 | 0 | App replaced with 2.0.0; stable CLI equals the new bundled CLI; one history record |
| Same app declaration, wrong expected CLI digest | 10 | `unsafe_refused`; app, stable CLI and receipt unchanged |
| `mise prune --yes`, then mise cache and downloads removed | 0 | Stable `kae version` printed `kae v0.25.0`; it still equals the bundled CLI |

Replacing the app made mise warn that macOS may revoke privacy permissions for
it. Before `MISE_CEILING_PATHS` was set to the synthetic directory, a dry run
below the user's home directory also read the user's global mise configuration.
A dry run writes nothing. The trial then checked `mise config ls` with the same
configuration, and it listed only the synthetic `mise.toml`. An application
directory below the world-writable `/private/tmp` was refused with
`brew-cask: refusing operation through untrusted directory /private/tmp`. No
`kagikae.app` appeared in `/Applications`.

A follow-up trial on the same day, beside checkout `5c18e969`, again used a CLI
built from `fac13e78`. It kept `MISE_CEILING_PATHS` at the synthetic root for
every run. The declarations moved from a project `mise.toml` into one fixed file,
`~/Downloads/kagikae/kagikae-desktop.toml`. Unrelated `macos-app` declarations
and `[env]` sentinels were placed in these locations:

- the global `config.toml`, `conf.d`, `config.override.toml`, and a
  `miserc.toml` environment variant
- a system configuration directory
- `~/mise.toml`, a parent project, the working directory, and `~/Downloads`

Only one combination read the fixed file alone:

- `MISE_GLOBAL_CONFIG_FILE` set to the fixed file
- `MISE_SYSTEM_CONFIG_FILE` set to a nonexistent path
- `MISE_CEILING_PATHS` including the fixed file's directory
- that directory as the working directory or `-C` target

With that combination, `mise config ls`, `mise bootstrap plan` and
`mise bootstrap packages apply --dry-run` showed only that file and
`kagikae-mock`. Adding `MISE_ENV` loaded no variant. No trust prompt appeared.

Each other combination read more configuration:

| Combination | What else mise read |
|---|---|
| `-C` alone, with the declarations in that directory's `mise.toml` | Every fixture file, planning seven unrelated applications once trusted |
| No ceiling, or a ceiling that is not an ancestor of the working directory | Configuration below the home directory as project configuration |
| No `MISE_SYSTEM_CONFIG_FILE` | The system file |
| No `MISE_GLOBAL_CONFIG_FILE` | The four global files |

`MISE_SYSTEM_CONFIG_FILE=/dev/null` failed with `unknown config file type`.

The fixed file's `[env]` set
`MISE_BREW_CASK_OPT_APPDIR = "{{env.HOME}}/Applications"` while the launcher left
it unset. Inside `mise run`, the `macos-app` apply and the bundled CLI path
both used `$HOME/Applications`. The same dry run outside a task would link
`/Applications/kagikae.app`, so the entry point must run through a task. Before
each install, a guard required `mise config ls` to list only the fixed file and
the task's dry run to link only below `$HOME/Applications`.

| Step | Exit | Observation |
|---|---|---|
| Fresh 1.0.0 | 0 | App in `$HOME/Applications`; stable CLI equals the bundled CLI; active receipt |
| Declaration updated to 2.0.0, expected CLI digest still 1.0.0's | 10 | App 2.0.0 placed; `unsafe_refused`; stable CLI and receipt byte-identical to before |
| Same command after correcting only the digest | 0 | mise reported the package already installed, with no new download; stable CLI equals the 2.0.0 bundled CLI; one history record |

Writes stayed within these locations:

- `$HOME/Applications/kagikae.app`
- `$HOME/.local/bin/kae` and its receipt
- the mise state and cache directories, including `tracked-configs`

Release acceptance still needs signed digests and a prune of the previous mise
tool version used by scheduled jobs. Existing settings, menu-bar launch and an
actual user install need separate checks. The app has no Apple notarization
([ROADMAP](ROADMAP.md#desktop-delivery-order)).

### Desktop ZIP pairing and menu-bar start

On 2026-12-10, the macOS arm64 build from `3a9f662e` produced an ad-hoc
signed app and a separately packaged CLI. After ZIP extraction,
`releaseverify --desktop-pair` verified the CLI bytes, helper digests,
version, and absence of checkout-install metadata. A copy of the unpacked app
with a dedicated test bundle identifier signaled menu-bar readiness with an
isolated HOME and local-only collection. It then exited. The readiness check
covers startup of that copy. Launch from the actual per-user application
directory remains release acceptance; there is no public Apple signing or
notarization.

On the same day, mise 2026.12.2 installed a ZIP made from that build with a
dedicated test identifier and an ad-hoc signature. Desktop staging at
`b7d74134` verified the ZIP before a loopback server supplied it to mise. The
fixed declaration installed the app in the isolated home's Applications
directory and placed the same CLI bytes in its stable command path. Launching
the placed executable with local-only collection signaled menu-bar readiness.
It then exited normally. This connects the fixed-declaration install and
startup in the isolated fixture. Public release authorization and Finder
startup on the real per-user installation remain separate checks.

On 2026-12-10 the Apple Silicon rehearsal at `c13a7ce0` completed the
ZIP staging, mise declaration and launcher checks. Their results recorded
the same CLI SHA-256 as the CLI in the release-shaped archive. The
`security` shim recorded no invocations. A separate run with a deliberately
incorrect archive digest stopped at ZIP staging and kept both the JSON and
the terminal diagnostic. This verifies the ad-hoc-signed package assembly.
Hosted CI remains a separate check; the app has no public signature or
notarization.

### Desktop mise declaration shape

On 2026-12-10, `releaseverify --desktop-declaration` from `91c082ab` composed
`kagikae-desktop-0.25.0.toml` from a synthetic stage result with fixture
digests. With HOME, XDG roots and `MISE_*` directories in a temporary
directory, proxies pointed at a closed loopback port, and the fixed-file
combination of the trial above, mise 2026.12.2 read it. `mise config ls`
listed only that file. `mise tasks info install` showed the task script
unchanged, including `${sum%% *}`. `mise env` set
`MISE_BREW_CASK_OPT_APPDIR` to the temporary home's `Applications`.
`mise bootstrap packages status` listed `macos-app kagikae@0.25.0 missing`.
Nothing was installed or downloaded, and no task ran. The fixture digests are not release values.

On the same day, the task from `36f6d12d` ran through `mise run install` in a
fresh temporary home with the same isolation. A stub `mise` earlier on
`PATH` replaced only the package step: it copied a CLI into
`$HOME/Applications/kagikae.app/Contents/Helpers/kae` and passed other calls
to mise 2026.12.2. The real task parser ran the script. The declared CLI
digest was that of a `kae` built from the same commit.

| Step | Exit | Observation |
|---|---|---|
| Bundled CLI with the declared digest | 0 | `~/.local/bin/kae` byte-identical to that CLI, mode 0755; receipt with `source` `release`, `version` `v0.25.0` and the same SHA-256 |
| Bundled CLI built with `-ldflags='-s -w'` | 1 | `differs from the declared SHA-256; it was not run`; stable CLI unchanged |
| Bundled CLI with the declared digest again | 0 | Placement reported as matching `--expected-sha256` |

Each run left the temporary `TMPDIR` empty. The replacement of the installed
app between the check and execution is covered by
`TestDesktopDeclarationTaskRunsOnlyTheVerifiedCopy`, not by this run.

A separate run from `2b0c5689` paired a test ZIP with its CLI archive and
produced the declaration from the actual staging result. The harness checked
the declaration digest and changed only the ZIP URL to use a loopback server.
In an isolated HOME, mise 2026.12.2 installed the ZIP, and the generated task
placed the byte-identical CLI with a release receipt. A retry kept the CLI and
receipt byte-identical. The installed test bundle reported menu-bar readiness
in local-only mode and exited normally. The test covered task execution and
bundle startup. A literal-byte check of the main executable, bundled helper
executables and `Info.plist` found no match for the test builder's home,
checkout root or temporary build-directory prefix. Release discovery,
production signatures and a scan of the final public bundle remain separate
checks.

The same generated-declaration journey passed on `3d2a9706` with MyGo
v0.11.1, the staged CLI and app from that revision, and mise 2026.12.2.
The staging command produced the paired ZIP, declaration and launcher
archive. The declaration's test copy fetched the ZIP over loopback. The
installed CLI matched the app's bundled CLI byte for byte. A retry kept the
installation receipt unchanged, and the app reported menu-bar readiness before
exiting normally. A scan of the executable, the three bundled helpers and
`Info.plist` found no literal builder home or temporary build path. The bundle
used a separate test identifier and an ad hoc signature.

### Desktop launcher pair with actual mise

On 2026-12-10, `releaseverify` from this change composed
`kagikae-desktop-0.25.0.toml` and `kagikae-desktop_0.25.0_darwin_arm64.tar.gz`
from the saved stage result of the signed-shape fixture recorded above. That
result's archive `kae` has the declared `desktop_cli_sha256`. The archive
was extracted beside a `.mise-bins` link, as mise's Packslip backend lays out
an install; it was not signed and mise did not install it. The launcher ran
through that link with mise 2026.12.2 inside an owner-only temporary root:

- HOME was a canonical path there, since `__install` refuses a destination
  whose directory resolves through a link. The XDG roots were unset, so mise
  used its defaults below that HOME.
- `TMPDIR` was private, proxies pointed at a closed loopback port, and
  `MISE_URL_REPLACEMENTS` sent the declared GitHub URL to a loopback server
  holding that fixture's ZIP. The declaration bytes kept the release URL.
- The user-like environment set `MISE_ENV=sentinel`, a system configuration
  file and `MISE_TRUSTED_CONFIG_PATHS` covering HOME.
- Unrelated configurations were the global `config.toml`, `conf.d`,
  `config.override.toml` and `config.sentinel.toml`, that system file,
  `~/mise.toml`, a parent project, the working directory and `~/Downloads`.
  Each declared an unrelated `macos-app` and an `install` task, and sourced
  a script writing a marker. In the working directory, the user's own
  `mise config ls` listed all but `~/Downloads`.

A `miserc.toml` is read before configuration, even with the fixed-file
combination: one with an `[env]` table made the user's `mise` and the
launcher's inner `mise` both fail to parse it. A valid one selecting another
variant was not listed even by the user's `mise config ls`, so it tested
nothing.

A first run with the declaration from `809a2eff` exposed a gap. Its task ran
in the global configuration's root, the home directory. The nested
`mise bootstrap packages apply` there read the global `config.toml` and
`conf.d`, `~/mise.toml` and the `MISE_ENV` variant. The `config ls` of
`mise run` in the private directory had listed only the copy. Adding
`dir = "{{cwd}}"` to the task fixed it; the results below use that
declaration.

| Run | Exit | Observation |
|---|---|---|
| Direct, from the working directory | 0 | App placed in `~/Applications`; `~/.local/bin/kae` equals the bundled and archive CLI, mode 0755; active `release` receipt; one loopback download; no marker |
| Retry | 0 | Package already installed; receipt byte-identical; no marker |
| Under `mise x --` of the user configuration, a pass-through `mise` wrapper logging | 0 | `mise run install` and the nested apply both ran in the private directory, each listing only the copy, with `MISE_ENV` and `__MISE_DIFF` inherited; no marker during the inner run |
| One byte of the adjacent declaration changed | 1 | `differs from the pinned SHA-256; mise did not read it`; a spy `mise` was never called; HOME paths and app bytes unchanged |

After the first run, the new paths outside `~/Applications/kagikae.app`
and mise's state and data directories were `~/.local/bin/kae`, its receipt
and mise's cache in `~/Library/Caches/mise`. mise's state listed only
`kagikae` under `macos-apps`. Each run left `TMPDIR` empty. With the launcher
passing its private directory as `TMPDIR` to the inner mise, the four runs
passed again, also with `TMPDIR=tmp` relative to the working directory,
which was empty after each run. No signature,
name discovery or Packslip install was exercised, and the app was not
launched.

### Direct CLI removal with a simulated launchd registration

On 2026-12-10, the CLI entry point from `3a9f662e` ran with an isolated
test build substituting the launchd registration query. With an absent
registration, the executable was installed, previewed for removal, removed
and installed again without changing the configuration. A simulated loaded
Claude maintenance job with no local binding produced `job_binding_missing`
and exit 10. The binary and its active receipt were unchanged. The substitute
answered only the expected launchd query. This recorded installed-binary
behavior leaves actual launchd responses and the public release bytes to
separate checks.

## Saved browser profile for relogin — offline trial (2026-11-27)

An offline macOS trial beside checkout `3bd29136` used a fake Codex App
Server, a fake browser launcher and a disposable provider store. The launcher
received the Chrome user-data directory, `Profile 2` and the fixture login URL
as separate arguments. A missing profile, a symlink and a traversal input
stopped before either subprocess started. A rejected URL and a launcher
failure requested cancellation for the login ID returned by the fake server.
[Codex App Server browser flow](https://learn.chatgpt.com/docs/app-server#3-log-in-with-chatgpt-browser-flow)

The fixture ignored a completion for another login ID. A cancellation
injected before browser launch kept the saved account unchanged even when
the fake callback succeeded before the cancel response. A different user, a different workspace and missing
owner evidence each blocked adoption. Only a completion for the expected
login ID with a matching user and workspace made the staged result eligible
for adoption. The trial exercised no credential promotion.

Claude Code 2.1.330's `claude auth login --help` lists subscription, Console,
email and SSO options. Anthropic documents copying the URL from interactive
login when automatic opening fails, then pasting it into the operator's
chosen browser. Automatic browser-profile selection for the Claude CLI
remains unverified.
[Claude Code authentication](https://code.claude.com/docs/en/authentication#log-in-to-claude-code)

This trial used empty fixture directories and synthetic login data. Live
acceptance still needs the official flow in a disposable credential store,
including proof of storage isolation for Claude, and Chrome handoff with
the browser closed and already running. Include a profile signed into a
different provider account and confirm the saved login is preserved. The
operator completes any provider approval in the browser.

### Dedicated Chrome callback — local provider fixture (2026-12-03)

The macOS trial at `0cf0990d` exercised Chrome 158.0.8127.89 in a
disposable profile with its mock Keychain. The Go test ran with the race
detector against a local TLS authorization page and a loopback provider
fixture. The Claude path forwarded the approved top-level callback and
the Codex path also verified the success redirect. A popup, an
unexpected callback process group, an ineffective proxy, and a revoked
authorization each failed closed. Refusals before and after navigation
both kept the callback from reaching the local provider. This result
covers browser routing and callback handling with synthetic credentials.
Real-provider sign-in, macOS login Keychain adoption, and scheduled
renewal remain separate acceptance checks.

### Dedicated Chrome callback — live providers (2026-12-03)

On macOS with Chrome 158.0.8127.89, the `6b0a308b` candidate
automatically prepared a dedicated profile for Claude Code 2.1.332.
Operator approval applied the new Claude shared-config login. A second
official login handed off to the same profile and applied after approval.
The managed renewal preview still returned `managed_keychain_unverified`
for a silent Keychain read.

A separate Codex 0.173.0 trial prepared a dedicated profile and verified
the official sign-in against the registered user and workspace in an
isolated store. It discarded the new login after verification. Chrome's
background launch needed the operator's dedicated browser instance
brought forward before approval.

A diagnostic build of the same candidate emitted only stages and HTTP
status. With the Claude profile occupied by its normal Chrome process,
the headless browser did not answer the DevTools pipe. After quitting the
dedicated Chrome instances, each headless trial verified its profile and
reached the provider. Each received HTTP 403 before any validated
loopback callback. The diagnostic build suppressed visible fallback and
made no managed credential changes. A follow-up captured only the
status and selected header indicators. Both 403 responses carried
`cf-mitigated: challenge`, which identifies a
[Cloudflare Challenge Page](https://developers.cloudflare.com/cloudflare-challenges/challenge-types/challenge-pages/detect-response/).
The evidence identifies the challenge layer. The rule that triggered it
is unknown. Keep manual approval available while this remains reproducible.

A separate observation-only trial started Chrome without headless mode,
with no startup window and background CDP targets. Both dedicated
profiles matched. Codex reached an HTTP 200 document without a challenge
header. Claude's first attempt yielded no observed provider response in
the original interval. A longer observation reached the authorization
document with HTTP 200 and no challenge header. No Chrome activation
event was observed during any of the three attempts. The diagnostic
blocked OAuth callbacks and submitted no approval. This establishes
background page access in these trials. It leaves unattended approval and
credential adoption unverified.

At `ce969a51`, installed Chrome also completed both callback shapes through
the background targets against local fixtures. Those profiles used a mock
Keychain and the callbacks used synthetic login data. Separately, the
official Claude CLI returned first-party login status and an expiration date
for the selected shared configuration after interactive re-login. The
reported directory and account matched the registered selection. This check
ran without changing Keychain settings.

A read-only diagnostic of the same managed login at `32ce7d5c`
confirmed the ordinary login Keychain was unlocked and resolved correctly.
The direct renewal preview stopped at `SecKeychainItemCopyContent` when
it requested the credential with interaction disabled. Using the
scheduled browser path's preflight checks, the diagnostic read the exact
item's revision, read the sign-in deadline using official `auth status`,
and confirmed the same revision again. The deadline was outside the renewal
window. The signed `8bc7cd63` CLI subsequently reported `unconfigured` for
Claude automatic renewal from a verified directory under the user's home,
using the bundle's Finder-style executable search order. The temporary
copy under the world-writable system temp ancestor reported
`executable_untrusted`. The selected store's direct renewal preview still
reported `managed_keychain_unverified`. These checks used the existing
Keychain settings and started no login or model request. Scheduled renewal
and adoption at a due deadline remain unverified.

### Scheduled Claude adoption — local provider fixture (2026-12-03)

At candidate `8bc7cd63`, a Go test overlay extended the scheduled success
case of `TestManagedClaudeReloginSelectsOnlyVerifiedStore`. Installed Chrome
158.0.8127.89 started with no startup window, using a disposable dedicated
profile and its mock Keychain. The scheduled browser route delivered one
validated callback to the loopback listener. The managed renewal then
selected the new store after matching the fixture identity and observing a
later deadline and stable credential revision. This trial used a local
authorization page and simulated Claude status and Keychain responses.
Unattended renewal with a real Claude account remains an acceptance check.

### Installed Chrome profile selection and Codex browser login setup

These installed-binary checks ran on 2026-11-27 independently of a kagikae
candidate build.

On macOS, Google Chrome 158.0.8127.37 started in headless mode with a new
user-data directory containing spaces in its path. Separate launches
selected `Default` and `Profile 2` and rendered the same local test page.
Chrome recorded the requested profile as last used on each launch and
wrote its Preferences in that profile's own directory. The fixture used
disposable browser data and a mock Keychain. The warm-launch trials below
use two invocations against a running disposable instance.

A separate sandboxed Codex 0.172.0 App Server with a new file-backed home
returned an HTTPS authorization URL at the official OpenAI authentication
host with a loopback callback. `account/login/cancel` accepted the same
login ID. Account reads before and after returned no account and no
`auth.json` was created. The sandbox allowed the local callback listener
and blocked external network access. The first probe ended before browser
navigation.

A second probe passed the server-issued URL to installed headless Chrome
with a disposable `Profile 2`. Chrome selected that profile and rendered
provider challenge markers. The App Server remained limited to its local
callback listener. Chrome could reach the authorization host. The App
Server canceled the login. The fixture still had no account or credential
file.

A warm headless trial reused one disposable Chrome user-data directory for
both launches. The original process retained its first local test page.
The second launcher failed at ProcessSingleton and the second local test
URL did not appear in the running process. Chrome's Local State listed
the requested `Profile 2` as last used. That value alone cannot establish
URL delivery to the selected profile.

In a separate background GUI trial with the same Chrome version,
`open -gnj` started Chrome in the disposable `Default` profile and then
delivered a second loopback URL using `--profile-directory=Profile 2`.
The original Chrome process stayed running through both launches. After a
graceful exit, each disposable profile's history contained only its
assigned test URL of the two. This confirms warm URL delivery for this
Chrome version and launch form.

A warm official-URL trial passed the URL from Codex 0.172.0 to the same
background Chrome launch form. The exact server-issued authorization URL
appeared only in the disposable `Profile 2` history, and the original
Chrome process remained active through the handoff. The tab used the
official authorization host. The trial did not identify the content as
a challenge or sign-in form. The App Server canceled the pending login,
still reported no account, and left no `auth.json`.

On 2026-11-27, a separate Codex 0.172.0 App Server used a fresh file-backed
home for browser login. The operator approved the official flow in their
selected Chrome profile. The App Server reported a completed ChatGPT login.
The returned email matched the registered account metadata and the
response included a workspace ID. The trial did not compare the user and
workspace IDs against the captured credential. The temporary credential was
discarded with its store after verification. No credential was applied to the
registered account or its active clients.

On 2026-11-27, the built `kae relogin codex <account> --verify-browser
--json` command returned `status: verified` after the operator approved
the login in the configured Chrome profile. The owned Codex 0.172.0 App
Server verified the effective temporary file store before starting.
The new login's user and workspace matched the registered capture, which
was read again before success. The command discarded the temporary store
without applying the login. A separate built-binary fixture sent SIGTERM
after the mock App Server wrote a temporary credential. The command
refused the verification, removed that store, and preserved the saved
credential.

### Dedicated Chrome profile verification

On 2026-12-02, the macOS onboarding candidate opened new, separate Chrome
user-data directories through `kae relogin <tool> <account> --setup-browser
--json`. Both setup requests returned `browser_setup_opened`. The
`--dry-run` previews returned `browser_setup_planned` before either
directory existed. For each profile, the operator approved the official
login started by `--verify-browser --json`. Stock Claude Code 2.1.332 and
Codex CLI 0.172.0 each returned a verified identity. Kae returned
`status: verified` for the registered user and organization or workspace,
respectively.

The trial used private kagikae and tool directories initialized from account
metadata. For Codex, the trial limited access to the existing Keychain
snapshot to read-only lookups for the one registered item. The disposable
HOME could not resolve the login Keychain without that adjustment. Both verification runs
discarded their temporary tool credentials. The trial covers the CLI's
browser handoff and verification. Application of a credential, natural
renewal, and installed menu-bar interaction are separate acceptance cases.

### Managed Codex browser relogin cancellation

On 2026-11-28, the installed Chrome opener accepted the official login URL
from stock Codex for the managed `kae relogin codex side --scope shared-config
--json` path on candidate `a8849a1a`. The account capture and managed store
used a fictional login under a disposable home, with a separate Chrome profile.
After the CLI announced the handoff, the probe sent SIGINT before provider
approval. The CLI exited 10 with `browser_verification_failed`. The managed
store, isolated global store, account capture and preservation inventory
were byte-identical, and the one-time staging root was removed. The probe
did not complete a provider approval.

### Managed Codex browser relogin and restore

On 2026-11-28, Codex CLI 0.172.0 completed two official browser approvals on
macOS with an existing signed-in Chrome profile. The first seeded a disposable
file-backed Codex home. The second ran
`kae relogin codex side --scope shared-config --json` against an isolated
managed store. The build from `af23df84` overrode only the Chrome opener to
use the existing browser profile while the Codex, kagikae and preservation
stores stayed under the disposable home.

The managed relogin returned a preservation ID and changed the managed
credential. The isolated global credential and saved account capture were
byte-identical. Restoring the reported preservation ID recovered the original
managed bytes and left both other copies unchanged. The staging directory
was removed after approval and the disposable home was removed at exit.
This run covered matching-account approval and restore with a trial opener.

A separate run on the same date used the same command and store isolation.
It seeded the capture from one signed-in Chrome profile and the operator
approved the managed relogin as a different account in a second profile.
The trial build from `863a0b9c` changed only the Chrome opener. The command exited
10 with `ownership_mismatch`. The managed credential, isolated global
credential, saved account capture, and preservation inventory matched
their pre-approval state. The staging directory and disposable home were
removed.

On 2026-11-28, the unmodified `2d83415d` build ran the same managed relogin
command on macOS with Codex CLI 0.172.0. The seed login used an existing
Chrome profile and the managed flow used a disposable Chrome profile. The
operator signed into ChatGPT in the disposable profile before kae opened the
official approval page with its configured Chrome opener. The browser
fixture used Chrome's mock Keychain switch.

The command returned a preservation ID and changed the managed credential.
Restoring that ID recovered the original managed bytes. The isolated global
credential and saved capture matched their initial bytes after both steps.
The staging directory and disposable home were removed. This run covers
approval in an already signed-in browser profile.

On 2026-12-01, the locally installed `05d72461` build and Codex CLI 0.172.0
completed `kae relogin codex <account> --json` on macOS using the registered
Chrome profile. The managed update returned a preservation ID. A separate
`kae run --json codex <account> -- codex login status` reported a ChatGPT login.
This exercised the explicit relogin command against the existing managed store.

### Claude browser opener in an isolated terminal

On macOS, a network- and GUI-confined Claude Code 2.1.330
`claude auth login --claudeai` ran in a disposable PTY. It invoked
the executable in `BROWSER` with one HTTPS argument and displayed
its manual paste prompt. The probe recorded only the argument shape.
It stopped the process before approval and observed no credential file
or stored OAuth account in the temporary config. Anthropic documents the
[manual browser handoff](https://code.claude.com/docs/en/troubleshoot-install#oauth-login-fails-in-wsl2-ssh-or-containers).
The [CLI reference](https://code.claude.com/docs/en/cli-reference#cli-commands)
and [environment reference](https://code.claude.com/docs/en/env-vars)
do not document `BROWSER` or account-login profile selection.

On 2026-12-01, Claude Code 2.1.330 passed a single HTTPS authorization URL to
an executable in `BROWSER` both when launched as `claude /login` and when
`/login` was entered in the terminal UI. The executable path with a space
also worked. The disposable probe recorded only the URL scheme, host, path
and argument count. It opened no browser and submitted no approval.

On 2026-12-10, stock Claude Code 2.1.339 ran `claude auth login --claudeai`
with a disposable home, configuration and XDG directories, and a substitute
`security` command that refused every Keychain operation. It reported its
release in the expected `--version` shape and passed one HTTPS authorization
URL to the executable in `BROWSER`. The URL named the official authorization
page and a loopback callback. The harness refused the page, so no request
reached the callback, and the client saved no credential file in the home or
either configuration directory. The delegate shape matches the 2.1.330
result above. This check covers neither approval, the real login Keychain nor
the provider.

A later preflight permitted network access with the real home, Keychain IPC
and writes outside the temporary directory still denied. The confined
`claude auth status --json` reported no login and exited 1. An
unauthenticated HTTPS request to the public Claude site completed with
HTTP 403. The preflight did not attempt provider approval or token exchange.

On 2026-11-28, an isolated Claude Code 2.1.330 login delegated an official
HTTPS URL with a loopback callback to an existing Chrome profile. The
operator continued in Chrome. The confined login exited unsuccessfully
and the temporary store was removed. This run does not identify which
step failed. A separate unauthenticated HEAD to the official token
endpoint in the confined environment received HTTP 405. That establishes
HTTPS reachability.

On 2026-11-28, the documented manual handoff completed a live Claude Code
2.1.330 subscription login in a disposable Linux ARM64 container. A new
CLI invocation reported first-party subscription auth and the isolated
credential file had mode `0600`. The container discarded its temporary
store on exit.

On the same date, macOS manual login with a temporary `HOME` failed at
credential save. A read-only `security default-keychain -d user` probe
found the login Keychain with the normal home and found none with the
temporary home. Keeping the normal `HOME` and using disposable
`CLAUDE_CONFIG_DIR` and `CLAUDE_SECURESTORAGE_CONFIG_DIR` values let
Claude Code 2.1.330 complete the login. The trial started with an empty
store, verified the new item by its scoped service and account, and
confirmed the subscription in a separate CLI invocation. The email matched
the registered capture. The capture had no full identity digest for a
workspace comparison. The trial removed the temporary Keychain item and
verified its absence. Neither successful trial applied a credential to a
registered account.

A repeat macOS 2.1.330 trial used the official CLI's browser delegate with
the same temporary store settings and the selected Chrome profile.
After approval, the new login matched the captured email and the scoped
Keychain item was confirmed removed. An independent non-PTY probe
invoked the browser delegate with piped standard input and no browser
launch. The probe stopped before provider approval.

A later macOS 2.1.330 approval used a disposable home and a private
`security` command that returns an ordinary failure for writes. After
automatic Chrome handoff, the official CLI completed the login and a
separate status check confirmed first-party subscription authentication.
There was one private credential file with mode `0600`. The registered
email matched and the temporary Keychain item was absent at inspection.
The trial discarded the directory after verification.

On 2026-11-30, macOS candidate `6be2b2a8` ran
`kae relogin claude <account> --scope shared-config --json` with stock
Claude Code 2.1.330. The harness verified the disposable default Keychain
and used private HOME and XDG directories. An acceptance-only build
redirected Chrome to the existing profile. The relogin matched the
registered user and workspace and exited 0 with scope `shared-config`.
A subsequent `kae run --shared-config claude <account> -- claude --version`
exited 0 and reported the stock version. The harness removed the
disposable Keychain. Model requests, the regular login Keychain, and
concurrent renewal were outside this trial.

On 2026-12-02, a macOS loopback fixture ran kagikae based on
`39a6a55d`, with browser adapter blob
`42f0ad3c9801b4b022fde6ef17e54584e1313f63` and status parser blob
`d6db9181c2243dc6d53286b6c87aba68c4f88490`. The fixture binary had
SHA-256 `89f91ef9666f1772415a598890d627f067106826ea34140e86144dc79577204c`.
It sent a fictional authorization code
to stock Claude Code 2.1.332 through the browser-verification adapter. It
checked the expected email, a nonempty user-and-organization digest, and
removal of the adapter's temporary directory. With writes blocked at both
candidate credential paths, the same approval returned an error without
an identity and the directory was removed. A shim trace recorded only
the command names: Claude attempted `add-generic-password` during login
and ran `find-generic-password` during the successful readback. A separate
standalone check confirmed the mode-0600 credential file and fresh
`claude auth status` readback from the exact configuration directory.
These checks isolated the real home and Keychain and opened no Chrome
window.

On 2026-12-02, a macOS build with the Claude browser adapter in
`60b8e177` and SHA-256
`a15e45a8abef20fc86dba6db37349cc788fbf89bad938c982e85c9f86324e0c7`
ran `kae relogin claude <account> --verify-browser` with stock Claude
Code 2.1.332 and the configured Chrome profile. A frontmost-application
sampler observed the same non-Chrome process through tab opening and the
following two seconds, before the operator selected Chrome. After the
operator approved the login, the command exited 0 without terminal input
and verified the registered user and organization. A successful result
requires the disposable store to have been removed. The test exercised
disposable verification, with no application to the registered store.

On 2026-11-29, `kae relogin claude <account> --verify-browser` opened
Claude Code 2.1.330's official login in a Chrome profile for a different
registered user. After browser approval, the command reported an email
mismatch and exited 10. The temporary login directory was removed, and
both registered account metadata files were unchanged. The trial used a
copy of the target's identity metadata in isolated XDG directories.

In a separate trial on 2026-11-29, the same command opened the official
approval page in the registered user's Chrome profile. After the handoff
and before browser approval, the operator harness sent `SIGTERM`.
The command refused verification with exit 10, removed the temporary
login directory, and left the registered account metadata unchanged.

### Installed Claude browser relogin

On 2026-12-01, the locally installed `05d72461` build started Claude Code
2.1.330 with `kae run claude <account>` on macOS and a registered Chrome
profile. The operator approved `/login` from the running session. Claude
reported success and returned to the prompt. A separate launch for the
same account ran `claude auth status --json` and reported an active
Claude subscription login.

## Codex session observation — bounded local acceptance (2026-11-17)

The CLI was built from candidate `fe4fd6f` on macOS and invoked once with
`kae sessions codex --json` against the existing real-home managed-server source.
It exited 0 with `state: unavailable`, an empty `sessions` array,
`actual_auth: unknown`, `truncated: false`, and no stderr. The declared socket was
absent at the earlier metadata-only preflight. No server was started or restarted.
This establishes the unavailable-source result on this machine, not positive
server interoperability or absence of running Codex sessions.

The already-running owner-hosted task was separately visible through its injected
owner tool, which supplied its ID, `active` status and working directory. That
owner surface is not an external endpoint for the desktop prototype; its status
does not establish app-server activity or authentication. Current-task coverage
remains open under [ROADMAP.md](ROADMAP.md) § Current-session event trial.

The installed Codex CLI 0.169.0 generated the referenced request/response schemas
in an isolated empty Codex home without starting a server. Its version does not
establish the version of any existing server. Native unit/race tests and synthetic
renders cover the manual action, bounds and retained stale data. A positive
live-server read and an actual native manual-action interaction have not been
established by this run; synthetic results do not settle them.

### Managed observation fallback with the current Codex caller (2026-11-24)

The local CLI at `7fc80226` returned `unavailable` from the declared
real-home managed source. A signed instrumented Japanese management window
built from `baf60ff5` used that CLI read result and then opened the approved
launching caller's records on an explicit action. The direct file reader returned
saved activity with 216 projected records. An app-local Escape restored focus
to the current-records action, and the window stayed inactive and closed.
This checks the saved-record path when the managed source is unavailable.

The same trial on `e37c3c77` used the digest-verified bundle index helper and
returned saved activity with 212 projected records. Escape again restored
focus to the current-records action. The app stayed inactive and exited.

### Desktop local daemon path (2026-11-25)

On `8192c08b`, the running ChatGPT desktop app 26.1120.50957 had an App
Server child with connected standard streams, no named Unix socket and no
TCP listener. The parent app's named sockets included Electron single-instance,
app-tools and browser-use endpoints. This inspection read only process and
socket metadata.

Static inspection of that installed app found a launcher branch gated by
`CODEX_APP_SERVER_USE_LOCAL_DAEMON=1`. For an eligible local launch, the app
checks `codex app-server daemon version` and uses the default control socket
after its compatibility check. This establishes an opt-in path for this
desktop build. The running app was left connected to its original child.
Replaying the installed launch branch with a compatible daemon fixture and
the ordinary launch environment selected stdio without consulting the
daemon. Setting the flag selected the Unix socket, with stdio as the fallback
when the daemon check failed. The bundle and macOS launch environment had no
default flag. This check did not relaunch the desktop app.
The separate 0.171.0 terminal CLI probes the default daemon socket during
eligible normal launches, as shown in its startup orchestration.

### Selected desktop saved-record preflight

On 2026-11-25, a Japanese MyGo prototype accepted the documented local chat
link through a one-line field. A keypress and a button opened the selected
fictional thread. Editing and submitting an HTTPS share link did not open a
source. Returning cleared the previous selection and its records before
opening a different thread.

A separate macOS check used the bundled index helper and a disposable SQLite
database with an active WAL. Two exact local links resolved to different
project locations and operation categories. A missing ID returned
unavailable, and the database, WAL and rollouts retained their contents.
This establishes lookup and projection for the fixture.

A signed, instrumented Japanese AppKit window used the Management entry with
that fixture and verified that Back discarded the projected records and
restored link-field focus. A separate run submitted the verified launching
CLI thread's exact link and displayed its work location and last-record
action. Back cleared the view and restored focus to the input. Both windows
stayed inactive and unfocused and closed normally.

On 2026-11-25, the operator selected a local Codex chat in the normally
launched ChatGPT desktop app. The Japanese menu-bar pilot initially reported
that saved records were unavailable. A local diagnostic with the same signed
index helper and production reader found the exact indexed rollout and
successfully projected operation records. The operator returned to Sessions,
opened the same link and confirmed that the app displayed the work records.
The reason for the initial unavailable result was not established. The
diagnostic retained only the outcome and did not report the link, path, or
record content.

On 2026-11-26, a disposable SQLite fixture committed an unrelated thread
between reads of the same selected path. The signed helper stayed connected
while the selected-link reader repeated the read and projected that thread's
operations. The strict current-caller path continued to reject a changed
generation. In a separate live check, the signed indexed bundle launched
without application arguments. The operator reported that the same local
ChatGPT desktop link displayed work records on the first attempt.
The same revision's read-only diagnostic also projected operation records
from the verified existing CLI thread with the signed helper.

In a disposable Apple SQLite 3.54.0 fixture, the production Seatbelt profile
denied the ordinary reader and an exclusive-locking variant when database
sidecars were absent. An immutable connection returned the prior rollout
path after another process committed a new one. The ordinary active read saw
the new path. This leaves the pilot's sidecar checks in place.

### Herdr current-pane metadata

With the kagikae checkout based on `8632295`, installed Herdr 0.9.5 reported
Codex in the caller's current pane, `working`, a matching current session ID
and the repository working directory. These are Herdr observations, not Codex
server activity or authentication. No conversation or terminal contents were read.
A scoped inspection of that foreground Codex process found connected unnamed Unix
peers but no filesystem endpoint to attach to; this does not establish that
external attachment is impossible. This run did not add a Herdr source to kae.

The CLI built from `8921980` was subsequently invoked once with
`kae sessions codex --source herdr --json` against the inherited caller context.
It exited 0 without stderr and returned one `herdr:codex` reference whose ID
matched this exact running task and whose directory matched the project. Herdr
reported `working`; the envelope identified `herdr`, `current_caller_pane` and
`actual_auth: unknown`. Only projected match booleans and allowlisted metadata
were retained as evidence. No terminal or conversation body was requested, and
no session, server or client was started, resumed or restarted. This establishes
the explicit CLI current-task read on this machine; it does not establish native
source selection, automatic monitoring or the running session's login.

## Native menu-bar launch — bounded local acceptance (2026-11-17)

The native prototype and CLI were built from `73401b0` on macOS. The previous
preview accepted a normal quit, and its owned CLI child exited. The updated
bundle passed ad-hoc signature verification and was launched without `--window`,
with the exact-candidate CLI supplied through `--kae-binary`. Process metadata
confirmed one matching app and its owned CLI child running. No account-switch
preview, Apply or client/server restart was invoked by the agent.

OS automation returned hidden, inaccessible menu-bar-sized windows for that app.
The app was left running; actual panel opening, native popup/keyboard interaction
and live switching remain unverified. Synthetic interaction/renders and the full
native race tests do not close those acceptance items.

### List-first inert interaction and accessibility

The native build from `b2ecbec`, still using MyGo v0.9.1, was opened with
`--window` and an inert CLI fixture in an isolated home. Codex's standard computer
use obtained actual macOS accessibility buttons, descriptions, scroll areas and
the restart checkbox value. Its accessibility click opened the codex/side review;
Back followed by Enter reopened the same target with leave-running selected.
Applying to the fixture showed a busy state; returning to the list retained
progress and disabled conflicting actions. Reopening showed the completed result
and its original target/policy. The fixture changed only its private state.

Agent Desktop had failed to resolve this window's accessibility element. The
successful standard-tool read and action establish that this observation does
not mean MyGo lacks native accessibility. VoiceOver, complete keyboard traversal,
tray hide/reopen and Quit during Apply remain unverified by these interactions.

On `b6687d5`, Agent Desktop 1.3.0 found the signed, inactive Japanese fixture
window and returned `window_without_accessibility_element` for its snapshot.
Its menu-bar extras query returned `ELEMENT_NOT_FOUND`. A separate
`AXUIElementCopyAttributeValue` call for the exact same process returned an
entry in `AXWindows`. A follow-up checked its role and title and identified it
as the application object. A plain AppKit accessory window reproduced the
same result. The fixture's AppKit view exposed named buttons within the process
after its first render. The external check skipped the press on the
application object. Both fixtures used fictional data.
VoiceOver speech and menu-bar interaction remain open.

The polished native build from `817db6e`, using MyGo v0.9.2, was also opened
against the inert fixture. Actual screenshots showed the circular switch actions
and provider-marked review. After removing an extra no-argument instance of the
same temporary bundle, standard computer use obtained the AX tree, opened the
codex/main review, observed a matching preview with Apply enabled and opened its
plan-details disclosure. Back restored the source action; Enter and Space each
reopened that target. The earlier lookup timeout does not establish a MyGo AX
regression. This run did not exercise VoiceOver or a full keyboard traversal.

The inert app then accepted a graceful quit with verified process exit. The
same native build and its exact-candidate CLI were launched without `--window`
for real-data menu-bar use. Process metadata confirmed one app and its owned
`quota watch --json` child. No real-account preview or Apply was performed.
Tray hide/reopen and Quit during Apply remain separate acceptance items.

On 2026-11-21, a normal-window fixture built from `01f717f` with MyGo v0.10.0
exposed separate AppKit account disclosures. The active account's `AXHelp`
included `No reading`, `Unknown usage` and `Active (global)`. The measured
account's `AXHelp` included `5h 0%` and its reset time. The visual layout
showed both `No reading` and `0%`. Neither disclosure exposed child elements.
A standalone test meter exposed `AXProgressIndicator` and value `0`, verifying
that the probe could detect that role. This was an in-process read of AppKit
elements in a temporary home. The app exited normally. External AX delivery,
physical keyboard traversal and VoiceOver remain separate checks.

An inactive signed Japanese AppKit fixture exposed the four management tabs,
their selected state and the active tab's relationship to its named panel.
Right, End and Home sent through the window's automation interface switched
the panel and reported focus on the new tab. An inert Account preview failure
exposed an alert and a retry action. The fixture ran one dry run and closed
while inactive. The view tester verifies the one combined announcement. Native
VoiceOver speech and physical keys remain separate checks.

An inactive normal-window fixture on `90facf1` with the account label change
exposed `codex / main · Active (global) · No reading` and
`codex / side · 5h 0%` on the two AppKit disclosures. Their native disclosure
values stayed `0` while closed. Reset and credential details remained in
help. The before and after window captures matched, and the probe observed
no app activation before it exited. This checks AppKit's labels and states.
Actual VoiceOver speech and navigation remain open.

On 2026-11-21, a normal-window trial used the Back labels from `cc3a4d5`
and one synthetic CLI forecast. The inline account detail showed `Accounts`
with the AppKit accessibility name `Back to account list`. The forecast detail
showed `Outlook` with the name `Back to quota outlook`. An in-process AppKit
press on each button returned to the originating account or forecast event and
restored its reported accessibility focus. The window was unfocused and the
probe captured a frame at each stage to expose the updated view. It exited 0.
The trial covers the native button actions and names. The focused-view test
covers one-press Escape. Physical input and normal foreground redraw remain
separate checks.

### Switch decision context and resident update (2026-11-18)

An isolated inert harness preserved the production switch views from `1ace85a`
and added publication-stage diagnostics. The normal window showed the target,
leave-running default and resident effects without opening plan details. Changing
the restart permission invalidated Apply; an explicit preview produced the new
plan. After raising the window, preview and fake Apply results appeared without
another key press, with CLI-reported resident outcomes kept distinct from the
unverified existing sessions. Only fictional in-memory fixture state changed.

Before raising that window, both accessibility and keyboard preview actions
reached mutation and invalidation, but its view did not rebuild until input or
Raise. MyGo v0.9.2's `ui/runtime.go` `holdFrame` suppresses occluded
frames except after input. The foreground comparison supports occlusion as an
explanation for this run; it does not establish a general queue or SDK defect.
No SDK workaround was adopted. VoiceOver and menu-bar panel interaction remain
outside this normal-window check.

A signed switch fixture on `8003c40` exercised the keyboard model against
the real CLI and fictional Codex accounts. Leave running was the default.
Changing restart permission immediately cleared the prior plan and disabled
Apply. An explicit dry run produced the matching replacement. Back and Escape
restored the source row's action. The native inactive window did not reach
that action by Tab. The fixture sent only dry runs and retained its files.

On 2026-11-22, a signed fixture on `41e53c4` exercised the updated review with
MyGo's keyboard tester and the actual CLI against fictional accounts. Return
after the replacement preview opened Plan details, Tab reached Apply after the
details closed, and Escape returned to the originating account action. The CLI
received the leave-running and opt-in restart dry runs, and the fixture files
retained their contents and metadata. The inactive AppKit window exposed an
accessibility tree, but local native Tab events did not reach the originating
action. The window closed without becoming active. Native keyboard traversal
and VoiceOver remain open.

An instrumented Japanese AppKit build on `e45af4d` used a fictional CLI and
in-process Escape events. The first Escape collapsed quick-review details
and kept Apply available. The next returned to the account list. Escape
also collapsed the Account plan and kept Confirm available. The app and
both windows stayed inactive at the sampled stages and closed normally.
The CLI received two dry runs and no Apply. Focus restoration and preserving
focus on the restart control during a replacement preview were tested in
the view tester. Physical keys and VoiceOver were outside these checks.

The operator then quit the older resident preview. Process inspection found both
it and its owned watch absent. The signed native build from `b12c341`, with the
existing CLI from `a323c1d`, was launched without `--window` under the same app ID.
Process metadata confirmed one app and its owned CLI child; the launch log was
empty at that check. This establishes launch and process ownership, not panel
visibility, live switching or forecast accuracy. No real-account preview or
Apply ran.

A later signed `35efc39` build was launched in Japanese under the same resident
app ID, still using CLI `a323c1d`. The previous owned app and watch exited before
replacement. Process metadata confirmed one new app and its owned CLI child;
the inspected launch log was empty. This verifies launch ownership, not panel
visibility, live switching, timeline rollout or forecast accuracy.

On 2026-11-24 the Japanese resident app moved from `400abb90` to the signed
`15f331b8` bundle under the same app ID. AppKit reported the old app inactive
with no visible panel before a normal quit. The old app and its watch exited.
The replacement used the existing `7fc80226` CLI and the same local-only
collection and current-activity project arguments. Process inspection found
one resident app and one owned local-only watch. AppKit reported no activation
or visible panel at the verification point. The startup log was empty. This
verifies background launch and watch ownership.

Later on 2026-11-24, the signed `49fb08f7` bundle replaced `15f331b8` with the
same app ID and Japanese local-only settings. The previous app exited via a
normal quit while inactive with its panel closed. AppKit and process checks
found the replacement inactive with no visible panel and one owned local-only
watch. The startup log was empty.

On `65f1ed21`, a signed Japanese AppKit fixture supplied a fictional current
weekly Codex response without a reset time. Outlook exposed the missing-reset
message as an accessibility status. The window stayed inactive and unfocused
and closed normally. The signed resident replacement used the same app ID and
Japanese local-only arguments. AppKit and process checks found it inactive,
with its panel closed and one owned local-only watch.

On `2f971df1`, a signed inactive Japanese AppKit fixture at 360 points with
large text showed Resume updates while a fictional task label paused the
timeline. The in-process tester read the effect through accessibility help,
activated the control and verified that the label cleared, focus stayed on
Refresh, and the automatic update entry point accepted a later read. The fixture
closed without activation. The resident replacement started with its panel
closed and one owned local-only watch under the same app ID.

The `059baacb` update used the signed index bundle build. Both bundled helper
digests were present in the main executable and matched the shipped files.
The Apple helper returned a result for fictional descriptors. An inactive
probe with the same helper pins read the launching Codex session through the
index and displayed partial saved activity. That observation supplied no
eligible work-name descriptors and made no model request. The resident
replacement kept the same app ID and Japanese local-only arguments. It started
inactive with its panel closed and one owned watch.

On `4c7bc40c`, the indexed bundle build emitted the signed bundle normally.
Separate runs omitted one linker digest at a time while still packaging both
helpers. Each exited with the missing helper's name and left the requested
output directory absent. The check covers omitted digest bytes. The app still
verifies each helper when it uses it.

The signed `fea14e39` build replaced `059baacb` under the same app ID and
Japanese local-only arguments. AppKit reported the old app inactive with its
panel closed before a normal quit. Process inspection confirmed that the old
app and watch exited. The replacement was inactive, with no visible panel,
one owned local-only watch and an empty startup log. The Japanese forecast
tooltips were rendered from fictional data in the headless tester. Physical
tray interaction and VoiceOver speech are separate checks. The
[live forecast check](#native-local-quota-outlook-with-existing-readings-2026-11-23)
covers the numeric display.

The signed `5fe29343` runtime bundle replaced `fea14e39` with the same app ID
and Japanese local-only launch. AppKit and process inspection found the new app
inactive with its panel closed, one owned local-only watch and an empty startup
log. The previous app and watch had exited. The resident started without
supplied Claude data. The Herdr metadata preflight found no Claude observation
with a full session ID for the selected-parent trial, and opened no transcript.

On `57450bf4`, an external macOS accessibility client read the Japanese
switch-result button in a signed fixture. Its help contained one complete
summary of the account, scope, restart policy and recorded outcome. The
fixture used synthetic data, stayed inactive and unfocused, and closed
normally. The resident then moved to the signed candidate under the same app ID
and Japanese local-only arguments. AppKit reported the panel closed and the app
inactive. Process inspection found one owned watch and an empty startup log.
Spoken VoiceOver output remains a separate check.

The signed `bbae5e26` bundle replaced `57450bf4` under the same app ID
and Japanese local-only launch. Both helper files passed signature and linked
digest checks. AppKit confirmed the resident inactive with the panel closed
before and after replacement. The old app and its owned watch exited. The new
resident had one local-only watch and an empty startup log.

### Global isolated switch with synthetic accounts (2026-11-21)

A Japanese AppKit normal window from `670566b` exercised the native switch
handlers through a temporary overlay. The app ran the actual CLI against two
synthetic Codex accounts in a separate HOME and XDG roots using the file backend.
The commands were the shared dry run, the isolated dry run and the isolated
Apply in that order, each with `--no-restart`. The isolated choice invalidated
the shared plan. The local-only watch resumed, and the overview marked the
isolated target as effective and the original account as the recorded shared
selection. The synthetic shared auth file was byte-identical after Apply. The
harness closed its window and exited.

A second Japanese AppKit trial started with collection stopped. The same
synthetic switch and `kae ls account --cached-only --json` showed the isolated
target in the overview. The command trace contained only the preparations,
Apply and cached account listings. The stopped preference and synthetic shared
auth file retained their bytes. The app closed its window and exited.
`TestIsolatedSwitchManualReadbackWithoutCollection` covers the manual action
with and without the CLI's selection metadata.

The compact result row was also rendered in the stopped-collection AppKit
trial. The recorded target and outcome were visible beside the disclosure
and separate Project shortcut. Narrow Japanese fixture tests covered keyboard
activation of the Project shortcut and focus restoration.

A menu-bar build from `9e892f8` opened its real flyout in the same synthetic
configuration. The harness issued the isolated Apply, hid the native panel
while the operation was in flight, and observed completion while it stayed
hidden. Reopening the same panel showed the retained result and accepted a
cached account refresh. The trace recorded one isolated Apply and a normal
process exit, with the stopped preference and synthetic shared auth unchanged.
In a separate input trial, Codex computer use could not acquire the flyout.
Agent Desktop could see the application but could not obtain an actionable
status item. A pointer event at the reported item position did not produce
an observed application click or open the panel.

`TestQuickSwitchRequiresPreviewForNewEnvironment` covers keyboard traversal and
late-plan rejection. The AppKit trials used handler calls for activation.
Native keyboard traversal, VoiceOver, menu-bar interaction for this flow,
real-account switching and a new client's login after the mise prompt remain
outside this evidence.

### Global shared switch read by a new Codex client (2026-11-21)

On `b2d701a`, a fixture captured two fabricated API-key accounts in a separate
home with file storage. The installed Codex 0.169.0 `login status` returned the
expected masked suffix for the outgoing account. After
`kae use -s --json --no-restart codex main`, a newly started `login status`
returned the expected target suffix, and the fixture's shared credential file
matched the target. The report marked the fixture daemon absent, the running
desktop app restart as opted out, and the session status as unknown. macOS
sandboxing denied network access and reads and writes in the real user's home
throughout the run. This verifies a new client's local read with restart disabled.
In a separate fixture using the same kagikae candidate and Codex version, an
already-running stdio App Server reported synthetic ChatGPT account `main`
before and after `kae use -s --json --no-restart codex side` on the same
connection. A fresh stdio App Server reported `side`, and the shared credential
file continued to match `side` after the original server was queried again.
`account/read` with `refreshToken: false` and `experimentalApi: false` exposed
the user and workspace identifiers needed to distinguish the two accounts. In a
separate protocol check, both values of `experimentalApi` returned the expected
identifiers and left the synthetic auth files byte-identical.

The App Servers could reach only a fixture loopback endpoint. The fixture
substituted the desktop running-state check and observed no managed daemon.
Both App Servers exited cleanly. Managed-daemon replacement, desktop app
restart and real-account authentication remain separate acceptance checks.

On 2026-11-23, the CLI built from `787ecf30` previewed a switch to a
registered, non-active Codex account with `--dry-run --no-restart`
and then with `--dry-run --yes`. Both plans succeeded. The daemon was
absent and each plan warned about the unknown session state. The recorded
account selection matched before and after the previews.

A managed-daemon startup trial used the `43feb01` CLI, the same Codex version
and synthetic file credentials. In the restricted test environment, Codex
could identify its launched child using a fixture helper that read kernel
process metadata for the fixture executable. Startup then failed before the
control socket was ready. The upstream listener prepares a fixed host-local
socket directory regardless of `CODEX_HOME` or `TMPDIR`. The fixture permits
only sockets inside its isolated home, which is consistent with that failure.
The fixture stop completed and the socket stayed unavailable. The trial did
not reach the restart branch.
[Codex 0.169.0 listener](https://github.com/openai/codex/blob/rust-v0.169.0/codex-rs/app-server-transport/src/transport/unix_socket.rs#L93-L115)
· [Host-local directory](https://github.com/openai/codex/blob/rust-v0.169.0/codex-rs/uds/src/daemon_directory.rs#L10-L23)

### Global shared switch read by a new Claude client (2026-11-22)

A macOS file-driver fixture used two fabricated credentials and the installed
Claude Code 2.1.323. A newly launched `claude auth status --json` showed the
outgoing email and organization. `kae use -s --no-restart --json --dry-run`
left the credential and identity files byte-identical. After Apply, a fresh
Claude process reported the target email and organization. The live credential
contained the target payload before and after that Claude startup. Unrelated
identity-file data and both accounts' saved artifacts were preserved.

The same fixture tested `claude auth status` with independent credential and
identity files. An identity file alone reported `loggedIn: false`; the
fabricated credential alone reported `loggedIn: true` without an email or
organization. Two separate identity files produced different emails and
organizations with identical credential bytes. The sandbox denied network,
Mach lookups and Apple Events and confined file reads and writes. This verifies
new-process local readback and shows why the status output cannot bind a
credential to an account. Provider authentication and the macOS Keychain
switch path remain separate checks.

### Global shared switch in a running Claude client

On 2026-12-07, `5f54e544` and stock Claude Code 2.1.332 ran against a
confined loopback provider on macOS arm64 with two fictional file-backed
accounts. After the first response in an interactive terminal,
`kae use -s --no-restart --json --dry-run claude side` left the shared
files unchanged. The same command without `--dry-run` applied the target
credential and identity. The next input in the same interactive process
completed normally, and the provider attributed the two requests to the
outgoing and incoming accounts respectively. No client restart or resume
command occurred. This checks adoption between turns in the file driver.

The same stock client and command also ran with a scoped, simulated macOS
Keychain service and file fallback disabled. The shared item and identity
changed when the command completed. The immediate next turn still used the
outgoing account. A turn entered about 34 seconds after the switch used the
new account in the original process. This bounds the observed transition
in that fixture. The production Keychain and a switch during an in-flight
request remain outside these trials.

On 2026-12-10, the stock 2.1.339 client and `62b9fbab` repeated the file-backed
trial using the loopback provider as a `customEndpoint`. The provider saw a
request with the renewed `main` credential, then a request with `side` in the
same process after `kae use -s --no-restart`. A new process opened with
`--continue` and used `side` under the same conversation ID. Neither client
showed a cross-account prompt, although the conversation's saved owner stayed
`main`. The switch command reported `session_adoption: "unverified"`, since the
provider observed adoption after the command exited. This trial covers the
custom endpoint and file driver. The first-party route, production Keychain,
and switching during an in-flight request need separate evidence.

### Claude CLI login expiry in a file fixture (2026-11-27)

Claude Code 2.1.330 ran `claude auth status --json` with a temporary home
and fictional file credentials. With no login it exited 1, reported logged
out and returned a null `loginExpiresAt`. With a login present it exited 0.
A dated refresh credential returned the stored expiry, while an undated one
returned null. The macOS sandbox policy blocked network access and Keychain
service lookup. Startup and outside-file read and write denial controls
passed. The check establishes the
field behavior for the isolated file fixture. Keychain behavior and the
identity of a live login require separate evidence.

### Global isolated switch read by a new Codex client (2026-11-22)

A fixture using the `733cacc` CLI applied `kae use -i --json codex main` with
fabricated API-key accounts and file storage. On mise 2026.11.3, `mise env --json`
resolved `CODEX_HOME` from the generated global fragment. A newly started Codex 0.169.0
reported the target's masked key suffix under that environment. Temporarily
holding the fragment restored the original shared read. The shared credential's
contents, inode, mode and modification time matched their pre-switch values.
The macOS sandbox denied access to the real home and a test network connection.
This checks local credential selection by a new client. Provider authentication,
continued sessions, managed restart and physical keyboard remain open.

### Shared Codex restart review with synthetic credentials (2026-11-22)

On 2026-11-22, an isolated headless Native tester on `e2c574c` exercised the
shared Codex restart choice through the actual CLI. Selecting Restart discarded
the first preview and made Apply unavailable. An explicit second preview included
the selected policy. The original file credential was still active afterward.
Explicit Apply switched the synthetic credential, confirmed by file readback.
The CLI reported an absent managed daemon, and the fixture denied network and
Apple Events.

A separate run used the same headless model and actual CLI with a synthetic
Unix-socket peer and a fixture lifecycle helper. Declining restart changed the
shared credential, kept the old account in the peer, and sent neither a
credential probe nor a lifecycle command. Opting in sent one read-only account
probe and one restart command. The helper checked the new shared credential
and recorded it for the peer. Independent socket readback confirmed the target
account. Daemon replacement and provider authentication remain live checks.

The signed `9b93940` fixture drove the compact review with MyGo's in-process
keyboard tester and the built CLI. It reviewed both restart policies, applied
the matching no-restart plan and kept focus on Back through completion. Escape
during a simulated inventory read focused the original account row. An inactive
AppKit window rendered the result and closed. Independent file readback
confirmed the target shared selection and credential and the unchanged saved
credential copies. With network denied, a new Codex 0.171.0 process reported the
target's masked synthetic key. Physical keys and real authentication remain open.

On 2026-11-22, a signed inactive normal-window fixture delivered synthetic
AppKit key events directly to its MyGo surface and captured frames after
input and publication. Tab and Return reached the account action and opened
the real CLI preview. Space changed the restart choice, cleared the first
plan and sent no command. A second preview used the restart policy. Return
opened and closed Plan details, Tab reached Apply, and Escape restored the
source action. The fixture reopened the review, applied only the no-restart
plan, and kept Back focused. Independent file readback confirmed the target
shared selection and credential and preserved saved account data. With
network access denied, a new Codex reported the target's masked synthetic key.
No physical input or VoiceOver session was used.

On 2026-11-24, signed inactive Japanese AppKit fixtures exercised the
Account view against a synthetic switch runner. In-process keyboard events
moved focus from Apply to progress. The result kept that position in one
run and kept the newly selected Overview button in the other. Both windows
exited inactive and unfocused.

A signed Japanese AppKit fixture on `1bf5815b` compared completed, pending
and failed restart reports from a synthetic runner. The window-scoped MyGo
automation selected restart, requested a new preview and applied that plan.
Escape returned to the compact overview. Its status and result button
description separated reported credential application from restart attention.
The rendered overview showed the attention text for pending and failed
restarts, and the result detail exposed the corresponding outcomes. The
windows closed inactive and unfocused. Physical keyboard delivery, VoiceOver
speech and actual client restart remain separate checks.

#### Shared Codex refresh across a switch (2026-11-22)

The `4c79ba3` CLI switched between fictional ChatGPT accounts with
`kae use -s --json --no-restart` while a Codex 0.171.0 stdio App Server was
running. The trial used an isolated home, a loopback routing and OAuth fixture,
and a macOS profile denying other network traffic and Apple Events.
`account/read` without refresh still showed the outgoing user in that server
and the target user in a new server. This held with shared or distinct
workspace IDs.

With the switch already complete, `account/read` with `refreshToken: true`
sent no refresh request and left the credential file unchanged in both cases.
For a shared workspace the old server then reported the target user. For
distinct workspaces it still reported the outgoing user. An unchanged-login
control sent a refresh and persisted the fixture's returned token rotation.

In two further controls, the fixture held the outgoing user's OAuth response
until the switch had written the target's file. After release, that file was
byte-identical to its post-switch state and both stored tokens belonged to the
target, with shared and distinct workspace IDs. The old server still reported
the outgoing user at response completion. This observes standalone App Server
state and persistence against fabricated tokens.

A follow-up used the same installed App Server and a loopback HTTPS model
fixture with a private test CA. It completed a turn on the original thread
before a shared switch, after the switch, and after an explicit credential
refresh request. Before the refresh request, both turns used the outgoing
user's bearer at the model endpoint. The next turn on that same thread used
the target's bearer when both users shared one workspace. With distinct
workspaces it used the outgoing user's bearer. A new process used the target
in both runs. Each request's workspace header matched the fixture identity.
Neither post-switch refresh request reached the OAuth fixture. This measures
turns started sequentially with fabricated tokens. Provider sign-in, a model
request already in flight, and managed daemon replacement remain live checks.

### Automatic quota credential source feasibility (2026-11-22)

An offline Codex adapter overlay on `733cacc` built requests using fictional
JWTs. It required the saved and candidate login to agree on the user and
workspace in both the ID and access token, then checked that the existing GET
builder used the candidate bearer and the matching workspace header. An aged
capture with a matching current bearer passed. A different bearer user in the
same workspace, incomplete claims and mixed identities failed. The fixture
compared claims from known inputs.

A disposable collector candidate on `e2fd6b4` used a fictional credential reader
and mock HTTP transport. An expired capture produced a numeric forecast from
three same-reset responses using the matched bearer. The refresh projection
rechecked the scope without a request, and an unrelated bearer produced no
request. A separate restart case detected that the first verified response after
an identity gap could seed from prior history. The candidate now starts a fresh
in-memory series for that source. Switching to a changed bearer and receiving a
mock HTTP 401 preserved the independent request rejection signal. Snapshot bytes
remained unchanged. The stream, cache and history excluded credential canaries.
Its final adapter fixture also rejected duplicate and case-colliding fields in
credential and JWT documents. The corrected adapter passed the same mocked
collector run.

On `70612d2`, the opt-in command path used a disposable managed Codex home and a
fake HTTP transport. With persistent selection and a fresh runtime directory,
the first tick created the empty state lock and sent one mock request. The
ordinary watch and candidates in a shared or keyring store, with a
redirected capture reference, or with a different user sent none. An exclusive
state writer prevented the live-file read. The fake transport could acquire the
writer lock, confirming release before dispatch. A real metadata-only preflight
found no selected managed Codex isolated account. Live rotation and provider
responses remain open.

In a disposable Native wire trial based on `877bc0c`, a test-only runner method
passed `--codex-live-file` to the existing subprocess runner. The unchanged
strict decoder accepted the resulting stream. The actual CLI in an empty
isolated home emitted baseline and complete snapshots and accepted an stdin
refresh. The collector then stopped and reaped the CLI child. A separate
executable with synthetic credentials and a fake HTTP transport sampled only
the selected account. Its next stdin refresh preserved the prior
`usage.observed_at` with empty forecasts. A fake HTTP 401 produced a request
rejection independently of saved authentication freshness. This trial tested
stream compatibility and teardown.

On 2026-11-22, a disposable collector overlay based on `b15f60c` exercised
the default shared Codex file with fictional credentials. It required the
recorded shared selection and matching user and workspace. Two saved aliases
held the same fictional identity. Only the selected alias sampled. At dispatch,
the mock transport acquired the state writer lock, checked the request against
the verified bytes and replaced the shared file. The next
scheduled tick withheld an observation from the replacement login. Baseline
and cache replay skipped the shared reader. Mismatched or missing identity,
automatic or keyring storage, changed selection, a conflicting isolation
fragment and a symlink all withheld the request. The saved snapshots stayed
unchanged. The overlay used a mock transport and a temporary Codex home.

An instrumented AppKit launch based on `877bc0c` exercised the Native
`--quota-codex-live-file` implementation from `8dff422` with the actual CLI and
an empty isolated home. It observed the owned watch's explicit trial argument
and accepted its baseline and complete snapshots. The visible window was
inactive and unfocused when the complete snapshot arrived. The fixture closed
the window and reaped the CLI child. Both processes exited successfully. Live
provider and rotation acceptance remain open.

A disposable headless Native fixture based on `0fa79f4` connected the trial
collector to the real CLI command path through a test-only overlay that injected
the app, clock, scheduled ticks and mock HTTP transport. Scheduled samples of
20%, 25% and 30% showed an estimate only on the third sample. The overview and
outlook, including its accessibility description, showed `上限目安 ~2h34m` in
Japanese and `Limit ~2h34m` in English. Cmd+R then showed the 30% reading with
its original timestamp and cleared the estimate. The refresh made no provider
request and left the cache and history unchanged. The fixture ran with `TZ=UTC`
and reaped its CLI subprocess. It covers the CLI-to-view path with synthetic
rate-limit data.

An offline overlay on `d0fdb36` ran the real `kae use -i` handler between two
disposable Codex accounts in the same fictional workspace. Both saved
credentials were expired. The fixture supplied current file credentials and
returned mocked quota responses. After the switch, a new collector loaded the
prior history from disk. The newly selected account showed insufficient history
until it had three readings of its own, then produced an estimate using those
readings. Only the selected account's bearer reached the mock at each tick.
The persisted observations stayed under their respective accounts, and the
saved credentials stayed byte-identical. This covers forecast separation
across a switch and collector restart with synthetic quota data.

An isolated file replacement control exercised the production Codex reader
within a single collector. After the file inode changed to a new fictional
bearer for the same user and workspace, the next scheduled probe used it
without a new capture. The reset deadline stayed fixed. The first new reading
reported `credential_changed` and insufficient history. Later responses
restored the estimate using only observations after the replacement.
The saved login and selection stayed byte-identical. The in-memory HTTP
fixture verified the expected header at each tick. Reports, cache and
history contained no fixture credentials or identity strings.

The [same-bearer recovery regression](../internal/cmd/quota_live_candidate_test.go)
covers an atomic replacement with a different fictional user in the same
workspace, followed by restoration of the original login. The intervening
tick makes no request and adds no history sample. Once the original bearer
is restored, the forecast requires fresh responses even though the gap
between verified responses is within the estimator's accepted interval.

An isolated collector restart fixture on `9406c10` compared a mock `401` with an
omitted tick between the same successful readings. After the next success, the
two cases had byte-identical quota history and usage cache files. A new
collector seeded from those files and produced the same estimate in both
cases, using a point before the gap and two after it. The running-watch
rejection test separately confirms that the estimate waits for a third new
reading when the collector that observed the `401` stays alive.

The same-account rotation fixture on `441645c` replayed the scheduled CLI
snapshots through the Native decoder and overview in Japanese and English.
The 5-hour estimate showed `~2h45m` before replacement, disappeared from the
account row and Quota Outlook at `credential_changed`, and returned as
`~1h28m` after the third post-replacement sample. The restored estimate also
appeared in the Outlook button's accessibility description. This replay used
fictional credentials, mock quota responses and MyGo's in-process tester.

A headless Native replay on `e3ca772` fed the CLI's switch report and quota
snapshots from that fixture through the Native switch and collection handlers.
Apply cleared the outgoing estimate and stopped its watch before starting the
replacement. The outgoing reading remained visible as stale. The selected
account's estimate appeared only after its third response, both in the list
and in the event button's accessibility description in Quota Outlook. The replay passed
in English and Japanese and closed both fixture streams. It used MyGo's
in-process tester and did not drive the macOS menu-bar panel or VoiceOver.

The CLI built from `733cacc` ingested fictional Claude statusline callbacks.
Changing the supplied owner, workspace and observation-time canaries while
keeping normalized windows equal left the stored record untouched. After a newer
different reading, replaying an older callback replaced the windows with a new
filesystem timestamp. This demonstrates why the file time cannot identify an
ordered, account-attributable series.

An installed Claude Code 2.1.323 PTY ran the real `kae statusline claude`
bridge under macOS confinement with a loopback model fixture. Before the first
response the callback had no quota windows. A fictional API-key launch still
had no windows after a mock response supplied subscription limit headers.
With fictional subscription OAuth state, the same response delivered the
five-hour and seven-day windows to the callback. The bridge wrote their
normalized percentages and reset times. A separate network-denied
`kae quota watch --local-only --json` run read that record for the fixture
account, marked its time basis unknown, and emitted empty forecasts without
creating history. This verifies the installed client-to-bridge-to-watch path
with disposable inputs. The callback did not establish the owner or time of
each quota measurement, and no real subscription was used.

In a separate confined trial on November 22, Claude Code 2.1.323 ran
`--print --verbose --output-format stream-json` with a loopback model.
With fictional subscription OAuth state, the model response produced a
`rate_limit_event` whose `unifiedWindows` contained utilization, reset time and
status for both the five-hour and weekly windows. The stream carried a session
ID. The unsolicited `system` init and quota event supplied no account identifier or
provider observation time. The same model response with fictional API-key
authentication produced no quota event. A separate `/usage` invocation
returned session cost and token totals, with no model requests or quota event.
The confinement preflight permitted the mock endpoint and denied a second
local port and access to an outside file canary.

On 2026-11-24, installed Claude Code 2.1.327 returned a structured
`usage_report` from a confined `/usage` invocation. The trial used fictional
subscription OAuth state, a temporary trust certificate and a loopback TLS
proxy that served the provider hostnames locally. An isolated request reached
the quota fixture with its expected fictional bearer and returned the
five-hour and weekly meters. No model call was observed. The report did not
contain an account identity or measurement time. Setting a custom model base
URL in a separate loopback trial returned a report with no rate limits.

On 2026-11-30, Claude Code 2.1.330 returned the same structured report in
a confined trial with a fictional subscription. With the two supported
meters in the mock response's `limits` array, the report returned both
percentages and reset times. With only the legacy `five_hour` and `seven_day`
fields, the report returned `limits: null`. The two invocations used fresh
temporary homes. Each made one usage request. Neither sent a model request,
attempted credential renewal or wrote a transcript. The credential fixtures
were unchanged. This trial verified the installed client against a local
fixture, with no measurement of current production response coverage.
A separate healthy-login invocation selected a private credential directory
with a different fictional credential present in the config directory. The
proxy saw the selected credential on the usage request and both credential
files stayed unchanged. This did not test macOS Keychain access, concurrent
processes or renewal for the selected store.

With an hour of credential lifetime, the proxy observed no renewal. With
30 seconds remaining or an expired credential, it observed two refresh-token
requests per invocation. It also observed one after a quota response of 401.
The fixture declined renewal and the isolated credential file stayed byte-identical.
The 401 trial exited successfully with no rate limits in the report. The expiry
fixtures accepted the pre-existing fictional bearer at the usage endpoint even
after the mock renewal failed. This is evidence about CLI behavior, not about
whether a production endpoint would accept that bearer.

In a follow-up, the same loopback proxy accepted fictional OAuth renewal and
returned the corresponding fictional profile. Both the expired-credential
and initial-401 runs stored the replacement access and refresh tokens in the
disposable credential file. The usage request used the replacement bearer,
with a retry after the initial-401 response. Both returned the plan meters
without a model request. A separate fixture containing only
`CLAUDE_CODE_OAUTH_TOKEN`, with no stored credentials or identity cache,
emitted no structured usage report and made no quota or refresh request.

A stream-JSON trial then sent `/usage` twice in the same disposable Claude
process. The second report repeated the first response's percentages, and the
proxy saw only one quota request even though a second request would have returned
different values. Receipt time alone cannot identify a new quota sample. These
results used no real login or external network destination.

On 2026-12-06, stock Claude Code 2.1.332 on macOS returned both supported
quota meters using the adapter's `/usage` arguments and a fictional subscription.
The confined loopback fixture saw one quota request, no model request and no
refresh during the read. The disposable credential file stayed byte-identical
and no transcript was written. Production quota response coverage was outside
the trial. A separate installed-bundle run verified the default native
subscription login and returned both window IDs from the real provider.
The installed overview displayed the selected registered Claude account's two
windows and omitted the default-login action.

The stock 2.1.332 client also returned both windows to `kae quota claude --json`
through the SDK `get_usage` control request against the confined loopback
provider. The successful read made one usage request with no model call or
transcript and left the fictional credential unchanged. A 401 triggered a
renewal attempt and changed the fictional credential file even though the
provider refused the exchange. Kae reported quota unavailable. Consecutive
requests on one SDK session reused the provider response. In a separate SDK
session with only a fictional access token supplied in the environment, the
client reported quota unavailable and made no quota request.

An access-only variant kept the subscription and scope fields in the native
credential shape and omitted the refresh token. Starting with no account cache,
the stock client used that access token for both its profile and quota requests.
The account cache then contained the user and organization reported by the
fixture. A quota 401 produced no refresh request and left the disposable
credential unchanged. A separate variant returned the access-only payload from
the fixture's `security` command at the exact disposable service address. Claude
Code obtained both windows without writing a credential file. A profile with the
same email and different user and organization, and a refused profile request,
both still yielded windows in the detached command. An account-bound consumer
therefore needs the new profile's user and organization as well as the windows.
These variants used fictional credentials and a loopback provider. The `security`
variant did not exercise the Mac's actual Keychain.

Later on 2026-12-06, `kae ls account --cached-only --json` showed owned
statusline readings for inactive registered accounts. The saved five-hour
windows had elapsed and the weekly windows still had future resets. The
selected managed generations and shared-run roots had no newer usage file.
For the same accounts, `kae relogin claude <account> --renew-managed --dry-run
--json` returned `managed_keychain_unverified` in the desktop login session.
An exact, metadata-only Keychain lookup found the expected generic password
items. This established item presence while the unattended credential check
remained unavailable.

On 2026-12-07 (JST), the installed menu-bar build `ed10bffa` exposed the
same readings through accessibility as the cached CLI listing. Both inactive
Claude accounts showed their older weekly windows. Both Codex account rows
matched the CLI. The active Claude account showed no percentages because both
reset periods had conflicting callbacks. The cached report retained both reset
times and the overview omitted the conflict label. The supported one-shot
Claude command independently returned both windows for the default login. Its
response carried no registered account identity. The separate official Codex
command returned a current weekly window and identified its registered account
through the running App Server.

After upgrading the locally installed CLI and menu-bar app to `d47f6a87`,
the resident collector saved one verified App Server weekly window. Ordinary
`kae ls --json` replayed the same 80% usage and reset for the same registration.
Its `observed_at` matched the App Server receipt to the listing's second
precision. A separate Codex registration retained its own weekly reading.

The same installed build showed an account-attributed Claude response for the
selected account and a new statusline record for one inactive Claude account.
The overview and `kae ls account --cached-only --json` matched after the panel
was closed and reopened without a manual refresh. The selected Claude account
showed 45% for five hours and 38% for seven days. The inactive account showed
0% and 97% with its own reset times, which a later scheduled provider response
confirmed. Another inactive account still showed only its earlier weekly
record and was marked stale. Both Codex weekly windows matched the CLI. The
inactive Codex detail separated an unverified shared App Server login from the
absence of a saved expiry estimate.

A confined fictional test on stock Claude Code 2.1.332 returned an organization
setting that supplied a different access token. The original profile still
matched the requested user and organization, while the usage request used the
other token and returned its meters. The documented host-provider option kept
the original token in the Max and Team fixtures by taking precedence over that
managed setting. The route remains experimental pending an account-binding
check that respects managed policy. Neither test sent a model request, renewed
credentials, or created a transcript.

The confined client with an empty policy response also wrote an empty policy
record and a fresh sync marker before the quota request. Both remained
unchanged through the reply and process exit. The files were absent with an
immediate or delayed authentication override and with a failed policy fetch.
This provides a possible admission check for the pinned client in a fresh
directory. Account-specific real reads through that route remain unverified.

On 2026-12-08, a confined stock Claude Code 2.1.332 process read settings before
and after the SDK usage request. An empty policy returned `ok` with no setting
source. An immediate override and an override delivered before initialization
finished returned `ok` with a policy source and a different effective
credential. A failed policy fetch left the state `failed` even though the
usage response succeeded. Repeating the usage call in the same process returned
the same windows without a new provider request. In fresh profiles, the saved
usage timestamp and windows appeared by process exit. The saved entry used the
original profile UUID even when the request used the alternate credential.
The timestamp can help detect replay. Binding the result to an account still
requires evidence about the active credential and effective settings. These
trials used fictional logins and did not cover a policy change after the
precheck or reading a registered macOS Keychain store.

In a follow-up confined trial on Claude Code 2.1.332, the mock provider
returned identical percentages and reset times for the original and
overriding credentials. With empty policy, profile and quota used the
original credential. With the policy response held for eight seconds,
the client had not reported successful initialization when the hold ended.
The quota request used the overriding credential. The profile request used
the original.
Both SDK calls succeeded with identical window values. The trial observed
no credential refresh, credential file, or transcript. This control shows
why matching the values cannot attribute an SDK response. It did not
exercise a policy change after initialization.

A follow-up confined trial offered alternate fictional policy after successful
initialization. Stock Claude Code 2.1.332 made no post-initialization settings
request during a four-second hold. The settings snapshots stayed empty and the
profile and quota requests used the original credential. The stock client's
polling timer uses a one-hour interval. This verifies the short-lived process
behavior in the empty-policy fixture. Attribution after a delivered policy
change and real Keychain admission remain open.

In a separate confined 2026-12-08 run, stock Claude Code 2.1.337 used a
fictional native file login. With Team labels in the saved file and provider
profile, the client requested server-managed settings before reading quota.
Changing only the saved plan hint to Max left the provider profile on Team.
The client then skipped the settings endpoint and the SDK reported Max in
both its initialization and usage replies. The quota request still used the
selected file in both cases. An immediate Team settings response containing
a competing OAuth token did not change the token on the first quota request
in this native-file fixture. These runs also saw ancillary GETs that the
loopback fixture rejected. The trials sent no inference or refresh
exchange or wrote a credential. The result disqualifies the reported plan
label as an independent check of the effective account and settings route.

On 2026-12-08, the installed kae `4506e705` command `kae quota claude --json`
returned both subscription windows and reset times through the ordinary
Claude Code 2.1.332 login. The response exposed no registration label or
request owner. This verifies the live read through the official SDK path.
When the selected registration's disputed five-hour reset elapsed, a
subsequent `kae ls account --cached-only --json` stopped reporting that
conflict. Its weekly reading remained available. The next five-hour value
had not arrived from an attributable source.

A separate Claude Code 2.1.332 trial used a named synthetic file store with a
competing login in the home and a fresh client configuration. Process isolation
denied writes and renames to both stores, and the loopback proxy did not
forward requests. In both runs the profile and quota requests used the
selected store and both stores remained unchanged. The healthy response yielded
both windows. On a quota `401`, the SDK reported availability without either
window. The proxy saw no refresh attempt or model request in either run.
Both runs also made ancillary GET requests, so the fixture's narrower network
assertion failed. Repeating the same cases with Claude Code 2.1.337 confirmed
the selected file and the same distinction between two meters on success and
an availability flag with empty meters on `401`. Follow-up 2.1.337 runs on
2026-12-08 exercised an unexpired credential with a quota `401`, a credential
within 30 seconds of expiry, and an expired credential. The loopback proxy
observed no renewal connection or model request. The selected and competing
stores stayed unchanged, and the latter two runs returned meters because the
fixture accepted the bearer. Ancillary GETs still failed the narrow network
assertion. The trials used fictional file stores. A native Keychain read and
the production provider's handling of expired credentials remain unverified.

Two confined stock 2.1.337 runs used the exact `CLAUDE_CONFIG_DIR` of a
fictional account without a separate secure-storage override, matching the
managed launch's environment selection. A different fictional login was
readable in the fixture home. Each run obtained a profile and one quota
response under the selected login, despite both accounts returning equal
meters. The selected configuration was read-only. The client left both
stores unchanged, made no model request or grant exchange, and contacted
only the loopback provider. A third run denied reads of the selected file
while leaving the other login readable. The SDK reported no meters and made
no provider request. This verifies the tested file-backed route with a stable
managed selection. The trials did not access macOS Keychain or exercise an
account lease or remote policy override.

The same stock Claude SDK read both fictional accounts from separate
disposable macOS Keychains through a read-only test broker. Each
`CLAUDE_CONFIG_DIR` selected its own Keychain service. The loopback provider
observed the same account on the profile and quota requests even though both
accounts had equal meters. With the selected Keychain unreadable and the
other still available to the broker, the SDK made no provider request and
returned no meters. The Keychain payloads, default store and search list
remained unchanged. This trial exercised native Keychain storage and the
client's service selection. It used a broker in place of the stock `security`
lookup, so ordinary login-Keychain access and its prompts remain open.

In a confined Claude Code 2.1.339 trial on 2026-12-08, an explicitly empty
`CLAUDE_SECURESTORAGE_CONFIG_DIR` selected the ordinary unsuffixed service
while `CLAUDE_CONFIG_DIR` pointed at a fresh isolated configuration. The
system `security` executable read the fictional item in a disposable database
through a broker restricted to the fixture. The loopback provider received
the same login on the profile and quota requests. When the ordinary item was
unavailable, the client returned no meters and made no provider request even
though the alternate broker item was readable. The alternate account
returned the same percentages in its own test. All fixture databases kept
their original bytes. These runs establish selection by service name within
the fixture. Search-list resolution and prompts on the real login Keychain
remain separate acceptance cases.

A separate stock 2.1.339 loopback run used a mock `security` lookup with the
ordinary service and a clean configuration. A fresh profile request and the
quota request used the same fictional account, despite a different cached
profile in the fixture home. With the item absent, near expiry or expired,
the client sent neither request and returned no meters. When quota returned
`401`, the client returned no meters despite reporting availability. No
credential writes or grant exchanges occurred in these cases. With a
competing home credential file present, separate runs observed both possible
sources. A clean probe must exclude the file fallback before attributing a
reading to the ordinary Keychain service.

The same mock Keychain routes were tried with fictional Team records and a
loopback server-managed settings response. Under empty settings, the ordinary
and managed probes both obtained current windows under the selected login.
When settings supplied a competing OAuth token, both probes still fetched
the selected profile and reported the override in SDK settings. Neither made
a quota request or returned windows. The fixture's expectation of a quota
response for every case failed. No credential writes or grant exchanges were
observed. This covers the tested configuration differences with mock Keychain
lookups. Prompt-free operation and prevention of writes on the actual
Keychain remain separate checks.

In a stock 2.1.339 loopback trial, a session-only Mod returned the official
authorization handle's kind for fictional Max and Team logins. Both reported
`bearer` and neither reported an account ID from the identity method. The
Mod command sent no model request and recorded no token or handle value.
In separate SDK runs, a user-tier pass-through Mod started successfully but
did not report the fixture quota response marker. The provider returned the
expected windows in the ordinary Max and the ordinary and managed Team
cases. Authorization for a new quota request and silent startup with the
actual Keychain remain unverified.

A follow-up read the decrypt ACL metadata of the disposable items with
Keychain interaction disabled. The trusted-app identity matched the fixture
creator in both items and differed from the system `security` tool. The
fixture files stayed byte-identical. The stock `security` trial stopped at
preflight because the host session provided GUI access and creation of a
separate non-graphical security session was denied. The metadata result covers
only the helper-created items. See [Apple's ACL contents API](https://developer.apple.com/documentation/security/secaclcopycontents%28_%3A_%3A_%3A_%3A%29?language=objc).

On 2026-12-08, a supervised macOS trial used signed Claude Code 2.1.339
with a fresh configuration and the selected managed credential directory.
Both the selected registration and an inactive registration returned
five-hour and seven-day windows with a matching profile and stable item
revision. A second inactive registration returned both windows and the
expected profile, but the item revision changed and the probe discarded
the first result. A supervised retry returned both windows with stable
revision and matching identity. The cause of the initial change remains
unverified. The operator saw no Keychain prompt in these runs. With the
same managed configuration and a temporary HOME, a supervised trial
could not obtain a profile or usage. The system `security default-keychain
-d user` command then found no default Keychain. Retaining the user's HOME
keeps the Keychain search configuration visible to the client.

On 2026-12-09, stock 2.1.339 ran a one-shot `/usage` with a fictional
managed Keychain item and a loopback quota fixture. With ample access-token
lifetime, the structured reply contained the session and weekly meters.
The profile and quota requests used the same fixture login, and the renewal
lock was absent after exit. With the token near expiry and renewal configured
to respond slowly, the process exited successfully without a quota request
or a structured meter. The renewal lock remained and the fixture still held
its original grant. A successful one-shot exit alone cannot establish either
a current reading or completed renewal.

In a confined 2.1.339 trial with both directory variables unset, changing
only HOME reached the standard Keychain service and obtained both windows.
The client also attempted to update that item. When the fixture denied the
update, the client wrote a private fallback file and attempted to delete the
standard item. A fixture with initial setup completed behaved the same way.
This configuration is unsuitable for ordinary login observation.

A confined follow-up on 2.1.339 compared writable and read-only fixture homes
while explicitly selecting the ordinary Keychain service. With a writable
home, the client tried to update the standard item even with a healthy grant.
When the Keychain stub denied that update, the client created a fallback
credential file and attempted to delete the item. With home writes blocked,
the same client obtained both windows without those operations. That
restriction was measured with a stub and does not establish real Keychain
access or prompt behavior. This trial gives no basis for enabling the ordinary
SDK route on an unrestricted home.

A separate supervised run exercised the managed-store collector in
`6df1ac96` for an inactive registration on macOS. The stock 2.1.339 client
returned both windows and a weekly reset time, and the collector accepted
them after validating the profile and Keychain revision. The five-hour
window arrived without a reset time. Replay of the response verified the
overview, account detail and menu-bar gauges in the native UI. The targeted
collector did not write into the live quota cache. This run covers the
managed store for that registration.

A supervised follow-up launched the installed menu-bar executable with
`--kae-binary` pointing to a one-pass helper. The app started its watch
without opening the overview. The helper reused the same managed-store read
and emitted the normal watch snapshot shape. Registrations with held leases
were skipped. An available inactive store returned both windows. Replaying
that snapshot in the overview test verified the account row, detail and
menu-bar gauges. The scope was the SDK read and native handoff. The regular
collector's persistence and unattended browser or Keychain behavior
were outside this trial.

The confined 2.1.337 client preserved mock account, organization and
observation fields placed in the usage response body. The proof fields
placed only in HTTP headers did not reach the SDK response. The built
`kae quota claude --json` adapter against the confined stock 2.1.337
client returned both fixture windows on a successful read and rejected a
401 with no meters. The fixture saw one quota request per invocation,
unchanged credential stores, and no grant exchange or model request.

In a separate confined 2.1.337 trial, the SDK reported a settings change
after initialization and before quota collection. Two clean processes used
their respective fictional file logins and received identical quota values.
A third run reported a flag-setting override for the alternate fictional
credential while the initial profile and quota requests both used the
original file login. Effective settings alone cannot identify the credential
used for a quota request. The fixture made no grant exchange or model request
and kept both credential stores unchanged. Delivery of a server-managed
change after initialization remains unverified.

In the same harness, the parent atomically replaced the selected fictional
credential file after the profile response and before the quota request.
Claude Code used the replacement credential for quota and kept the original
profile in its cache. The meters were identical in both control accounts and
the replacement case. The child made no credential write. A named file and
a fresh profile cannot establish account ownership if the file can change
before the quota request.

A confined file-alias comparison on Claude Code 2.1.337 tested how to hold
the selected credential across the exchange. A normal symlink to the
fictional credential file worked. A symlink to an inherited read-only
descriptor under `/dev/fd` yielded no profile or quota request. A hard link
to the original file kept both requests on the original account after the
parent atomically replaced the original pathname. Overwriting that same
inode in place instead sent quota under the replacement account and left the
original profile cached. The child made no credential writes, renewal or
model requests. This comparison covers fixture file binding on macOS.
It leaves the real login Keychain and concurrent production writers unverified.

In a confined 2.1.337 run, the selected fictional login file was unreadable,
the cached profile still named that account, and a second fictional login file
was readable. The SDK reported rate limits unavailable and returned no meters.
The loopback provider received no request, and both credential stores stayed
unchanged. This establishes the tested file behavior on denied reads. A named
Keychain test that denied every credential read observed two calls naming the
selected service, one unclassified call, and no calls naming the default service.
The SDK again returned no meters
and made no provider request. The test emulated Keychain. The behavior of an
actual Keychain store and the identity of a successful quota response remain
separate acceptance cases.

On 2026-12-08, the signed macOS arm64 Claude Code 2.1.339 from the
[latest channel](https://downloads.claude.ai/claude-code-releases/latest)
passed the confined SDK exchange for two fictional accounts with equal
meters. The loopback provider observed the selected login on the quota
request. Denial of the selected file yielded no request or meters despite
the readable competing login. Checks found the original credential stores
unchanged and no refresh or inference. The structured quota result carried
the two meter values and resets. It supplied no account, organization, or
observation time fields. The built `kae quota claude --json` returned the
two meters on success and `claude_quota_reading_unavailable` with no meters
on an HTTP 401. Each invocation made one quota request in the fixture.
The production Keychain and per-request identity remain separate checks.

A confined follow-up on 2.1.339 compared a fictional Team login with empty
server-managed settings and with settings providing a competing access token.
Both runs received settings before SDK initialization completed. The latter
SDK settings snapshot showed the competing credential, while the loopback
server observed the selected native file login on both quota requests.
The reports had identical percentages and resets. With only `TMPDIR` set,
the client first tried to use the shared macOS temporary directory and exited
before reading quota. Setting `CLAUDE_CODE_TMPDIR` to the existing private
work directory let both runs finish under the same sandbox profile. The
normal `kae quota claude --json` entry point also returned both windows with
the fix, after the prior build exited without sending a quota request. The
selected and competing files stayed unchanged. This comparison covers those
fixture settings and file routing. Production Keychain remains a separate case.

A separate 2.1.339 Team fixture compared the SDK settings before and after
quota. A failed managed-settings fetch produced `served_settings_state:
"failed"` and still returned both quota windows. In an empty-policy run,
temporarily replacing the selected credential file made quota use the
competing fictional login. The fixture restored the original inode and bytes
before the quota reply. Both settings snapshots reported `ok`, identical
effective settings and the same sources. The original file's metadata had
changed. The provider observed exactly one quota request in each run, with no
renewal or inference. The SDK settings and matching endpoint values alone
cannot identify the account used for the request.

On 2026-12-08, one-shot checks of the default login with the installed
Claude Code 2.1.332 and a signature-verified 2.1.337 binary both returned
the two subscription windows. The 2.1.337 check used kagikae source at
`b7360521` with a diagnostic overlay for the SDK usage response parser.
The diagnostic reported whether the tested identity and observation fields
had non-null values. All those fields were absent or null in the response
and its rate-limit objects. Account attribution and provider observation time
still need independent evidence.

A local read-only check found the exact saved Claude Keychain items for three
registrations. The non-interactive password read was refused for each item.
The check recorded only the refusal class and did not call the provider. This
applies to kagikae's captured items and does not establish the access policy
for Claude Code's own managed login items.

On 2026-12-08, `kae ls account --cached-only --json` showed a verified
managed login deadline for every registered Claude account. Quota windows
were still stale or missing on these rows. The `--renew-managed --dry-run`
check returned `managed_keychain_unverified` for the idle registration and
`lock_busy` for the two registrations with an active lease. The preview made
no provider request. The ordinary `kae quota claude --json` check returned both
subscription windows in the same session. The Go adapter still lacks evidence
to attribute that response to a registered row. Verify the stock Claude child
with its own Keychain item to establish whether this route can read an idle
managed login without prompting.

The installed `ba8b8e3f` CLI and menu bar on 2026-12-07 showed the selected
Claude account's previous verified weekly reading at 41%, with a receipt time
of 03:35 JST. The overview marked it stale and kept it after closing and
reopening. The five-hour window had elapsed and supplied no current value.
The two nonselected Claude accounts still displayed older weekly observations.
The selected and nonselected Codex accounts both had recent weekly readings.
This check covers display and reopening. Fresh Claude quota, a new
account switch and a new provider-authenticated expiry check were outside
this readback.

In a menu bar readback that same day, the CLI and native overview both displayed
the registered active account's five-hour and weekly readings. The two inactive
Claude accounts had only their previous weekly readings. The inactive Codex
account displayed a fresh weekly response at its limit and identified the
accepted quota authentication in the details, with zero reported managed
terminal connections. The live App Server login remained unverified.

A separate readback that evening identified a stale-source lag on the
active Codex account. Its native weekly display and cached listing used a
48% reading from 14:17 UTC. `kae quota codex --json` at 14:25 UTC obtained
51% used for the same registered account and reset from its running managed
App Server. No model turn was needed. The CLI reports used percentage, so
the newer result corresponds to 49% remaining.

On 2026-12-08, a normal Japanese `kae ls` on the installed `b8d796de`
build showed 41% for the selected Claude account's weekly window.
`kae quota claude --json` read 49% for the same reset from the ordinary
login. Its response did not identify the registered account. The selected
account's latest owned callback supplied only the five-hour window. One
inactive account's callback supplied only the weekly window, and both
windows in the other inactive account's latest callback had already reset.
This comparison locates the missing fresh readings before text formatting.
In a separate build with only the text formatter fix, a real listing kept
the two percentages and countdowns adjacent and labeled the weekly reading's
age separately. `--full` showed both observation ages.

On 2026-12-08, local install of `895dc868` started the menu-bar app
and its bundled CLI matched the installed executable byte for byte. The
ordinary Japanese `kae ls account` showed the selected Claude account's
previous weekly callback at 38%, with a separate age. The opted-in JSON
included the original receipt time and the default JSON retained the
existing conflict shape. The bundled helper's local watch returned the same
callback receipt for the current registration with no weekly current value
or forecast. The selected account and one inactive account still lacked a
usable five-hour reading. The other inactive account lacked a weekly
reading. Both Codex rows showed their weekly readings in the normal
listing. The native fixtures checked receipt time in the expanded detail and
kept the corresponding menu-bar gauge unknown. Agent Desktop
1.4.0 could see the running app, but enumerated no display or overview
surface in that inspection. The installed panel contents remain unverified.

The confined elapsed-only fixture shows verified resets in both the listing
and watch without a failed-request warning or new forecast samples. A clock
rollback at watch completion preserves the previous receipt and the cooldown
for another account whose request failed in the same pass.

Another read-only comparison of the active Claude account found a five-hour
statusline value of 89%, followed by 48%, then 89% again. The account-owned
record and the CLI projection were examined separately. All three reported the
same reset at 14:50 UTC. The independent shared Claude record also reported the
48% value on a subsequent read. This establishes that the displayed changes
can come from the local input. The callback does not identify the provider's
measurement time or establish which conflicting percentage was newer upstream.
The cached CLI then showed 97% used for the same five-hour period at 14:48 UTC.
After the 14:50 UTC reset the five-hour value was absent. The weekly reading
went from 29% to 21% and back to 29% by 14:53 UTC with the same weekly reset.

The next desktop readback at 15:27 UTC returned `dated` for the active Claude
account and both inactive accounts through the opted-in cached CLI report. The
inactive accounts still had only their previous weekly windows. The renewal
preview continued to report `managed_keychain_unverified` for each of these
accounts. This verifies the current deadline observations independently of
unattended credential access for a new quota read.

On 2026-12-08 the installed CLI returned an ordinary Claude deadline with
the selected registration and its generation. The managed-store metadata
read reported an unverified observation binding for the selected registration
and one inactive registration. The other inactive managed store reported a
dated observation. A managed renewal preview for the inactive registration
with an unverified binding returned `lock_busy`. These reads verified status
and metadata without starting renewal.

On 2026-12-01, a confined Claude Code 2.1.330 `/usage` trial began with
30 seconds of access-token lifetime. Its loopback provider accepted one
renewal before expiry. Claude Code wrote the new access and refresh pair
to the selected mode-0600 split credential file and left the other config
directory's credential unchanged. Two usage requests used the new bearer,
including one from a second process with fresh HOME and XDG directories
sharing only the selected credential directory. The processes sent no model
requests and wrote no transcripts. This trial used a fixture Keychain shim
and fictional credentials. It does not establish real Keychain persistence
or exclusion of other writers through the managed store.

A separate confined macOS trial used the documented refresh-token
environment variables with `claude auth login --claudeai` on 2.1.330.
A loopback OAuth fixture accepted a single fictional grant and verified the
profile request used the replacement access token. The selected private
file and the explicitly addressed disposable Keychain each retained the
replacement pair in separate runs. The Keychain run used a local broker,
created no plaintext fallback, and left the user-domain default and search list
settings as they were. A new `claude auth status` accepted each saved login
without the refresh-token environment variables. With storage deliberately
blocked, Claude still printed `Login successful` and exited successfully
after obtaining the profile. No credential persisted and a new process
reported itself signed out. Success therefore requires independent
readback of the selected store. All grants were fictional.

The same installed CLI answered the stream control `initialize` while using
fictional OAuth state, before any model request. Its `account` response reported
the email from the local identity cache when the credential came from the
isolated file store. Swapping only the cache changed the email with an
identical credential. Removing the cache left the email absent. When the same
credential was passed through `CLAUDE_CODE_OAUTH_TOKEN`, the control response
reported the token source and omitted the email across those cache variations.
The SDK exposes this initialization field through
[`initializationResult()`](https://code.claude.com/docs/en/agent-sdk/typescript#sdkcontrolinitializeresponse).

On 2026-11-24, Claude Code 2.1.327 sent a single fictional request in
each of two confined runs. The loopback endpoint supplied request IDs and
five-hour and weekly rate-limit headers, and received Claude's OTLP JSON
logs. Each `api_request` event had the supplied response request ID and
no quota fields. The stream's `rate_limit_event` had `unifiedWindows` and a
session ID, with no occurrence of that response request ID. Changing only
the local identity cache changed the account UUID in the telemetry event
while the fixture accepted the identical bearer in both cases. The
credential file remained unchanged and no real account or external endpoint
was used. This rules out those two producer fields as proof of response
correlation and credential identity on the tested route.

On 2026-11-25, a read-only collector overlay resolved the live OAuth
credential of the already selected account in the default shared Claude
home. The unexpired bearer returned HTTP 200 from the Anthropic profile route.
The returned account UUID and organization UUID matched the local record, and
the email matched both that record and the captured registration. The overlay
then used the same bearer for a single GET to the existing usage endpoint. It
received HTTP 200 with five-hour and weekly windows, a recent response Date,
a request ID, and no Age header. The checks establish account binding for that
request and provide client response timing. Provider measurement timing and
forecast acceptance remain open. The overlay performed no login, refresh,
credential write, or watch-history write. Its receipt retained only match
booleans, status codes and the window count.

On 2026-11-25, the installed Claude Code 2.1.327 also returned a structured
`/usage` report with a percentage and reset for both subscription windows in
the existing signed-in environment. The first confined run omitted the macOS
login environment and produced no report. Restoring that environment without
passing authentication variables let `claude auth status --json` recognize the
native login with networking denied. One `/usage` invocation in an empty
temporary directory returned the report, with no ordinary assistant event and
with session persistence disabled. The receipt records only result status,
window kinds and field presence. This confirms that Claude Code can supply both
windows for a one-shot display. Scheduled forecasts still need account binding
and observation freshness.

The connected Japanese Native flyout used its built CLI to request the same
live subscription report. The action appeared after the saved overview loaded.
An app-local accessibility activation returned both windows in the separate
official Claude Code card. The flyout remained inactive and unfocused, then
closed with the trial app. The receipt contains no account identity or values.

A disposable Native replay on `190a35b` connected the ordinary local-only
collector to that CLI. It opened a Japanese overview with the first Claude
record and refreshed via the running watch after installing a second record
from the same fixture. The five-hour window changed from 25% to 100% and the
weekly window stayed at 40%. The reached window alone appeared in Quota Outlook
with an accessible reset countdown and date. Choosing it opened the matching
account period and focused the return action. The watch exited without writing
forecast history. The replay used the MyGo tester and a network-denied CLI.

An offline overlay on `7810d42` used the real shared and isolated switch
handlers with two disposable Claude accounts. In shared mode, both a running
watch and a fresh watch attributed a changed callback from the previous
session to the incoming account. In isolated mode, the same delayed callback
updated the outgoing account's usage in its private Claude configuration.
The incoming account received usage only after its own callback. Neither
mode created forecast history. The callbacks and credentials were fictional.
The isolated contrast verifies directory ownership in the configured fixture;
it does not attest the authenticated account behind a callback.

On 2026-11-23, one completed `kae quota watch --codex-live-file --json`
tick on `787ecf30` produced successful client responses for one registered
Claude account and one registered Codex account. Readback through
`kae quota history --json` found account-generation markers on the new
points. The Codex weekly window was reached. The normalized Claude reading
had a weekly reset and an unknown five-hour reset. Numeric forecasting and
recovery from an expired Codex capture remain separate acceptance checks.

The next scheduled provider sample, after the watch was reopened, carried the
same account-generation markers. Its recorded Claude weekly reset differed
from the previous one by 270,418,000 ns within the same wall-clock second.
Its usage was unchanged. The estimator at the time required an exact deadline,
which prevented this pair from supplying continuous weekly history.

The reopened watch exited normally after three scheduled snapshots with
successful responses. Across the original and reopened runs, the four Claude
weekly points had reset times spanning about 600 ms on both sides of a
whole-second boundary. An offline comparison using a maximum one-second range
across the whole sequence retained all four points. Usage was flat throughout
that comparison. The Codex weekly window stayed at its limit.

On 2026-11-25, the first watch cycle reused cache and the next two cycles
received new responses. A Claude registration's five-hour deadline shifted
by 199 ms and then 79 ms over its latest three saved points. Its weekly
deadline moved by the same intervals. Five-hour usage was unchanged and had a
known deadline. Exact deadline comparison reported uncertain continuity.
The replay of these deadline offsets covers continuing a flat series and
estimating a rising fixture series, while still rejecting drift outside the
tolerance. The live usage did not produce a numerical ETA.

The watch on `9eb6a24f` then received new responses for two Claude and two
Codex registrations in all three scheduled cycles and exited normally. For
one Claude registration, `kae quota history --json` showed three five-hour
observations over 1,202.511 seconds, with a 545.865 ms spread in reported
reset times and unchanged usage. The live forecast progressed from
`insufficient_history` to `flat`. The other Claude registration reported no
five-hour reset, and its forecast stayed `missing_reset`. None of these
responses produced a numerical ETA.

On 2026-11-25, the opt-in trend stream on `3d3d19c0` completed three
scheduled cycles. The second cycle supplied observed points for Claude's
five-hour and weekly windows and Codex's weekly window. The final point
matched the corresponding response time and displayed percentage for every
reported series. On the third cycle, Claude reported `flat` and `reached`
windows, and Codex reported `unstable` and `insufficient_history` windows
with trends. The watch exited normally. Native graph rendering and keyboard
navigation were verified separately with synthetic watch input. The live
stream did not produce a numerical ETA.

On 2026-11-25, the ordinary watch reported an unavailable Claude registration.
A read-only check found an expired saved access token and a refresh deadline
still in the future. After the operator used that account for a normal Claude
request, the saved access token was usable and a complete watch snapshot
sampled both Claude registrations. No additional Claude configuration home
was created. The refreshed registration had one reached window and one with
insufficient history for an estimate.

On `1a670418` the live watch completed three scheduled samples in a single
run. Each contained new responses for one Claude and one Codex registration.
The Claude weekly forecast progressed from insufficient history to flat usage.
Its five-hour reset remained unknown, and the Codex window stayed at its limit.
The watch exited normally. This run did not exercise numeric forecast accuracy
or establish that an expired Codex capture was replaced by a current login.

The opt-in source label on `b8aabb7e` distinguished a new accepted
file-login response from cache replay in a Japanese macOS fixture. A real
scheduled watch tick returned one sampled Codex row without the success
label and one row outside the isolated selection. The watch exited normally.
That isolated-mode run left file-login acquisition after capture expiry open.

On 2026-11-24, a disposable shared Codex probe matched the current default
file login to the captured user and workspace and received a weekly window
at each scheduled observation. Offline replay classified the pace as unstable.
The probe did not seed the watch history or exercise credential rotation.
In a separate fictional run the new CLI preserved all account rows through
baseline, scheduled completion and stdin refresh. The earlier binary rejected
the full-inventory option before output. A Japanese AppKit fixture opened the
native Settings view without activation or focus and closed on exit.

A signed, instrumented Japanese AppKit fixture chose the shared-file mode
in Settings and received a snapshot with all fictional registrations from
its owned CLI watch. The window was visible while the app remained inactive
and unfocused. The fixture exited normally.

A separate 2026-11-24 collector run used the live shared file with the
captured login already expired. A disposable build opened the existing locks
without creating them and kept the selection and credential checks. It
redirected the quota cache and history to private temporary storage. The
process sandbox blocked filesystem writes outside the trial directory
apart from the null device. The scheduled response carried the file-login
source marker and a weekly window. The temporary history contained a sample
with its capture-generation marker. The collector exited normally.
This run covers integrated CLI acquisition, with numeric
forecast and credential rotation still open.

On the same day, a confined collector built from `44983eeb` with the
disposable IO overlay completed three scheduled shared-file reads over twenty
minutes. Each was a fresh provider response for the same selected account
and weekly reset. The temporary history held all three samples. The forecast
moved from insufficient history to unstable pace when usage rose in the first
interval and stayed level in the second. No numeric estimate was returned.
The CLI exited normally and the harness removed the temporary quota cache and
history. This exercises live data through the forecast state calculation.

On `721a8483` with a disposable IO overlay, the live shared watch stored
four new weekly samples and finished normally. The pace moved from insufficient
history to unstable and then flat as the later readings held steady. The watch
reported no numeric estimate and the harness removed its temporary cache and
history. This confirms that a later flat interval can replace an unstable forecast.

On `56d441a4`, an inactive signed Japanese window opened Settings with
collection stopped. It read the real cached account inventory, selected the
already active shared Codex login and started the owned CLI watch. The account
count stayed the same, and the in-process overview tester found the live weekly
response's current-login source label in the accessibility description. The CLI
used the disposable IO overlay and kept stored writes in the trial directory.
Its temporary history contained one generation-tagged weekly sample. The harness
destroyed the Settings window and shut down the app, draining the watch. It
deleted the temporary cache and history. This covers live delivery from resident
Settings to the overview view model.
Numeric forecast accuracy and credential rotation remain separate checks.

The confined shared-file collector based on `721a8483` completed another
series on 2026-11-24. It received eight fresh responses for the same selected
account and weekly reset at ten-minute intervals. Reported usage was
`52, 52, 52, 53, 53, 54, 54, 54` percent. The forecast first reported
insufficient history, then flat and unstable pace, and finally flat again.
The process exited with eight temporary history entries and the harness removed
that history and cache. The series did not exercise numeric forecast accuracy.

An offline comparison intersected the constant-rate bounds from each pair of
whole-percent readings. A steady synthetic trajectory with underlying usage
`52.2 + 0.0375 × elapsed minutes`, rounded down, matched the observed sequence
at all scheduled times. Freezing that trajectory after minute 50 produced the
same displayed sequence through minute 70 and the same conditional range. The
fixtures first diverged on the next observation at minute 80. The real series
has no independent stop marker. The comparison leaves numeric forecast criteria
unchanged.

On 2026-11-25, a read-only `kae quota history --json` replay used the
collector's restart seeding and estimator at each saved response. Of 75 Codex
observations, 28 kept an account-generation marker. The replay classified those
as insufficient history (11), reached (9), unstable (6), and flat (2).
None paired a below-limit response with a later reached response in the same
generation and reset within the collector's maximum gap. The 48 Claude
observations carried no generation marker. A synthetic control with stable
increases and a reached response produced forecasts within the crossing
interval. The test kept only aggregate results and made no provider request.
The real history establishes the observed forecast states. It leaves numeric
accuracy and credential rotation open.

The local install at `7fc80226` completed one scheduled shared-file observation
on 2026-11-24. The baseline showed a weekly window from the local file. The
complete snapshot showed a remote response for the same window marked
`file_login_sampled`. Neither snapshot listed a five-hour window. The forecast
reported `insufficient_history`. The watch exited after the first complete
snapshot.

A second watch from the same local install completed four scheduled responses
on 2026-11-24 at ten-minute intervals and exited successfully. All four were
fresh `file_login_sampled` responses for the selected shared account's weekly
window with the same reset. Usage was `58, 58, 59, 59` percent. The forecasts
reported `insufficient_history` twice and then `unstable` twice, with no
numeric estimate. The run saw no credential change and did not exercise
rotation or numeric forecast accuracy.

The same `7fc80226` install completed another scheduled shared-file watch on
2026-11-24 using the selected shared account and ordinary quota storage.
Three fresh `file_login_sampled` responses at ten-minute intervals provided
only the weekly window, at `62, 62, 62` percent with the same reset. The
forecast moved from `insufficient_history` to `flat` without a numeric
estimate. No response reported rejected authentication. The bounded watch
exited normally. This exercises scheduled acquisition and the forecast state
transition with unchanged reported usage. Credential rotation and numeric
accuracy remain open.

A follow-up shared-file watch on the same install began with a 62% cache
reading and received fresh weekly readings of `63, 63, 63, 64` percent at
ten-minute intervals against the same reset. The cache baseline supplied no
forecast. The scheduled forecast moved from `insufficient_history` to `flat`,
then `unstable` when the reported usage changed. It supplied no numeric estimate.
The watch exited normally. No response reported rejected authentication.

On 2026-11-24, the same local install ran a shared-file watch with
`--include-local-usage --full-inventory --json --refresh-stdin`. The first
scheduled complete snapshot reported a verified remote response for the
weekly window with `insufficient_history`. A newline on the same process
returned a complete snapshot in 91 ms with the same inventory and selected
account. Its weekly window came from the local file, and the snapshot
contained neither a live-file success marker nor a forecast. Cache and
history file contents, inode and modification time were unchanged across
that refresh. The watch exited successfully when stdin closed.
The refresh reported `state: "unavailable"` together with
`delivery: "local_file"`. This state describes the local projection. The
scheduled snapshot in the same process had reported `state: "sampled"`.

The CLI change in `08a684d6` was exercised with the same selected
shared account and the new refresh marker enabled. The initial scheduled
snapshot replayed a local weekly reading without the marker. The stdin
snapshot retained the reading, inventory and selection, and returned
`refresh_projection: true`. Cache and history contents, inode and
modification time were unchanged across the refresh.
The native view test passed that projection and a scheduled failure with the
same reading through the decoder. It verified their different labels and
checked forecast warmup after a separate sampled response. The signed
resident was upgraded to this revision with a CLI built from the same
commit. It stayed inactive with the panel closed and one owned local-only
watch.

### Concurrent Claude shared-config launch

On macOS with Claude Code 2.1.329, two stock Claude processes used the same
isolated file credential store and a confined loopback OAuth fixture with
an expired fictional access token. The first refresh stayed in flight until
both processes were active. The fixture received one refresh grant and both
usage requests carried the replacement token. Both commands exited 0, the
replacement token pair persisted, and the refresh locks were removed.
The isolation controls allowed the fixture and blocked another local port
and a file outside the sandbox. This trial used no real credentials and
does not establish login renewal against the live provider or OS Keychain.

A separate subprocess check ran the same kagikae account in both normal and
`--exec` mode. Both children saw the same credential generation after a
simulated refresh. A subsequent run reused that generation without rewriting
the live files. Relink and account rename remained blocked until the last
child exited.

In the same confinement, two stock Claude processes launched by
`kae run --exec` used one emulated macOS Keychain item and split directories
for configuration and credentials. The fixture accepted one refresh grant.
Both processes obtained usage data using the replacement token, and the
original mock login stayed byte-identical without a plaintext fallback file.
The OS Keychain itself was inaccessible to the trial.

A follow-up on 2026-12-08 used stock Claude Code 2.1.339 with two SDK
clients, separate configuration directories, and one credential directory
backed by an emulated Keychain item. With a valid access credential, both
clients read quota without changing the item. In the completed concurrent
expiry cases, the fixture observed a single refresh, no use of the stale
refresh grant, and only the successful refresher writing the replacement.
The second client either read quota with the replacement or returned no
windows. The clients wrote the refresh lock under the shared credential
directory. When the fixture delayed the response past client completion,
the original pair remained and an owner file was left behind. This checks
the SDK paths against a loopback provider. An interactive foreground
session, the system Keychain and browser sign-in renewal are separate cases.

A follow-up used the same stock release and loopback fixture with an
interactive Claude terminal and a separate quota SDK client. Both used
the same credential directory and its refresh lock. When either client
completed the refresh, the terminal continued on the replacement and the
SDK read quota. Ending the SDK after the terminal's refresh left the
replacement usable. A separate delayed-response case killed the SDK
during its own refresh. The fixture had invalidated the old grant, and
the new one was never stored. The terminal's next refresh was rejected
and a subsequent turn required sign-in. This result depends on the
fixture's one-time grant rotation and does not establish the live
provider's retry policy. It exposes a cancellation risk even if no
interactive client is open when the quota reader starts.

The same 2.1.339 fixture compared shutdown methods while the quota SDK
was waiting for a delayed refresh. EOF, SIGINT, and SIGTERM also ended the
SDK before it saved the replacement. A quota response had already
arrived, so waiting for that response before sending EOF also lost the
fixture login. Keeping the input open and draining the output until the
new item revision was saved and the refresh locks disappeared allowed
normal exit. The interactive client then completed both turns with the
stored replacement. This tests an SDK shutdown sequence after a known
refresh started. Detecting the safe point when a refresh starts late
or a child remains stuck is outside that trial.

A boundary trial on the same stock release saw the quota process's
refresh lock appear before the early quota response. The control with
a healthy credential did not start a refresh while waiting after its
response. A silent loopback provider caused the refresh lock to clear
while the SDK process stayed alive. With the terminal holding the
refresh lock, closing a separate quota reader left the terminal's
refresh intact. The observed lock owner record distinguished the two
processes. The file names, ownership format and timing are observations
of this release. They are outside the public client contract.

A Go prototype using fictional child processes let the caller stop
waiting or exit abruptly while a detached supervisor retained the SDK
pipes and leases. A second quota reader for the same account was
refused. In the completion case, the child saved after the caller
exited and then acknowledged EOF. In the failure case, the provider
fixture ended without a replacement and the quota lease was released.
This verifies the supervision structure separately from Claude's
refresh-completion check. A separate overlay exercised the actual SDK
stream parser with a simulated completion notification. A successful quota
reply or an initialization failure could arrive while the notification was
pending. In both cases the parser kept stdin open and drained stdout until
the notification. Malformed background output invalidated the reading while
still letting the simulated refresh finish. A fixture using the normal
quota watch collection loop also confirmed that a timed-out worker retained
its quota lease and finished without queuing a duplicate read. The
notification was supplied by the fixture. The prototype has no stock SDK
source for it yet.

A combined fixture based on `34e8c213` connected the SDK parser, the detached
supervisor and refresh ownership observation. It saved a delayed rotation
after the caller cancelled and refused a duplicate quota worker. A separate
case started the rotation at stdin close. The item stayed on its old revision
and the owner record remained after the child exited. The fixture could
detect that case after exit. A finite interval without a visible refresh lock
left the race open. Another case left an unrecognized lock and required a
fixture cleanup because the worker continued to wait. Both cases remain
deployment checks for automatic collection.

The detached-worker candidate `5cf3dfec` kept both account leases while a
fictional SDK client finished its refresh after the caller exited. A
second read was refused during that refresh. The next read used the saved
replacement. The process fixtures also exercised a client that ignored
EOF, a descendant that kept stdout open, and a renewal that finished before
a stalled client was stopped. The worker retained its private directory
when the runner could not confirm process group shutdown. Automatic
collection still requires checks with the stock client and its live store.

The CLI regression on `5cf3dfec` used a managed-store SDK fixture with an
idle five-hour window at zero and no reset. `kae`, `kae ls` and
`kae ls account` put both windows on the account row. `kae ls --json` and
the quota watch agreed on the windows and original observation time,
including when either command read first. The listings replayed the
receipt after the store opt-in was removed and the reading aged.
Ordinary acquisition from the SDK remains subject to the
[automatic acquisition checks](ROADMAP.md#required--automatic-quota-credential-acquisition).

In a private Herdr session, two panes launched the same fixture account with
`kae run --exec --no-prompt`. With onboarding and project trust inherited,
both reached the prompt without an interactive setup step. Herdr identified
Claude as the foreground process in each pane and reported both as working
while their responses were held by the local fixture. Both returned to idle
after the responses completed.

A trial build enabled parallel file-driver launches through `kae run --exec`
with separate configuration and credential directories. With an immediate
Keychain write rejection, one refresh supplied a replacement token to both
processes and the shared credential path held the replacement pair. Even with
a reader holding the original file open, Claude replaced the file at that path.
With an injected Keychain write timeout, the fixture accepted one refresh,
the file kept the original pair, and both processes exited successfully
without quota data.

In a repeat using the same loopback OAuth fixture, a trial broker forwarded
only a disposable item to the real macOS login Keychain. The temporary HOME
made default Keychain lookup fail, so the broker addressed the real Keychain
explicitly. The Keychain saved the replacement pair, Claude removed the
credential file, and only one of the overlapping processes returned quota
data, although both exited successfully. The source fixture was unchanged and
the disposable Keychain item was removed. This measures actual Keychain
persistence, with fictional OAuth credentials and no live-provider renewal.
The explicit macOS file driver retains exclusive launches. Linux was outside
this trial.

On 2026-11-27, kae candidate `f4dea3aa` and Claude Code 2.1.330
ran two interactive `kae run --exec --no-prompt claude` launches against
one real subscription login. Each isolated work directory was prepared
before the paired launch. Both distinct sessions returned their expected
replies while both processes were alive. The account used one namespaced
macOS Keychain item, with explicit routing to that item for the trial.
The account credential directory contained no plaintext fallback. The
access credential was still valid, so live renewal remains open.

#### Claude dedicated credential store pilot

On 2026-12-01, a test-only overlay against kae `1fce3d8e` used the
existing account lease with a dedicated mode-0600 credential file.
Stock Claude Code 2.1.330 renewed a fictional independent grant through
a loopback provider and persisted it. Renewal and readback held the
exclusive lease, which refused another renewal or a shared launch lease
for the same account. An unrelated account could still acquire its lease.
After release, two shared leases could coexist and block renewal. A fresh
Claude process under a shared lease recognized the managed subscription.
The ordinary per-account fixture credential stayed unchanged, and the
pilot's launch policy did not replace the dedicated grant with a snapshot.
The pilot forced file fallback and did not exercise production launch
routing or live Keychain renewal.

On 2026-12-01, a Linux ARM64 smoke test used stock Claude Code 2.1.330
and a modified kae build based on `222556b2`, SHA-256
`1014fadaa823a8fd029769a081f602900c3d083294b1387a117f7a4c2166c711`.
The container had external networking disabled. The fixture replaced
browser approval with a loopback callback. The loopback provider
accepted one fictional authorization-code exchange and reported the user
and workspace. A separate stock status process exercised fresh-file
readback. The named apply and discard commands succeeded. The direct
shared-config child read the dedicated file and the isolated child read
the conventional store. Both reported subscription login. The dedicated
file had mode `0600` and the real-home fixture credential stayed unchanged.

Companion runs with that build reproduced two routing blockers. A user
`settings.json` redirected a managed launch to the conventional file.
A system-managed settings file redirected enrollment writes outside the
disposable store. The guarded build from the same base revision, SHA-256
`cc92eeb8aa281e51198b18994848998f7de43e84c509274acffe7d2ae9c4805a`,
passed the happy path and refused both local fixtures before the affected
operation. Whether server-delivered settings can override the credential
namespace remains unverified.

On 2026-12-01, `claude auth status --json` in isolated, network-denied
fixtures reported the stored sign-in end estimate on stock Claude Code
2.1.330 (Linux) and 2.1.332 (macOS). A fixture with a dated refresh grant
reported its sign-in deadline, even though the access token expired sooner.
The empty and undated fixtures returned a null deadline. On Linux, the
status read left the private file untouched. User settings could redirect
the effective configuration directory, and the stock status reported that
different directory. The macOS fixture denied access to the machine
Keychain. A separate macOS 2.1.332 loopback run exchanged a single-use
grant through `claude auth login` and verified the saved pair in a fresh
process. With persistence blocked, both the login command and fresh
status check exited with failure. The checks used fictional credentials.
The same macOS fixture supplied the refresh token and scopes through its
user `settings.json` with neither variable inherited by the process.
`claude auth login --claudeai` exchanged the grant without browser approval,
and a fresh stock process read the saved login. Supplying both variables as
empty values in the process environment produced the same result.

On 2026-12-02, the network-denied Linux 2.1.330 fixture exercised three
sign-in expiry bands. Its text output showed a range, a date with imminent
expiry, and possible expiry. Its JSON still described a local login in all
three cases. The dated checks left the fixture file's contents and metadata
unchanged.

A separate macOS fixture used stock Claude Code 2.1.332 and a loopback
provider. With a simulated browser callback, the stock sign-in wrote a
private file in a fresh credential directory while the process could not
reach the machine Keychain or write to the previous store. A fresh status
process recognized the staged login. A settings override could point the
secure-storage directory at a second file that status accepted for the same
account. Status still reported the expected configuration directory and
identity. A model request sent the alternate credential, and the fixture
provider rejected it.

The fixture then applied a rule denying access to Claude's credential
basename outside the selected path. Claude completed one tool turn with
the staged credential, read from the declared project, and wrote the result
there. A second store under the project was refused as a regular file, a
symlink, a hardlink and a differently cased name. The rejected routes sent
no model request, and the old and selected files retained their contents.
The fixture used fictional credentials and exercised a one-shot CLI turn.
Normal interactive tools, live browser approval, and a periodic run on
macOS remain unverified.

### Claude same-store relogin with ordinary launches

On 2026-12-06, stock Claude Code 2.1.332 on macOS completed one official
shared-config relogin without manual input. The installed CLI started the same
active account through the mise shell alias and through an explicit
`kae run --shared-config` invocation. Each launch completed one short live
subscription request after relogin with tools disabled and session persistence
off. The CLI bundled with the menu-bar app reported the updated
`shared_config_login_at`. This checks relaunch and helper readback. Existing
foreground turns were outside this check. A follow-up opened and dismissed
the installed menu-bar overview through the app's accessibility status item.
Its rows exposed the active Claude and Codex accounts and their reported quota
windows. The Claude helper returned the updated shared login time alongside
the earlier saved-snapshot expiry estimate. The window capture did not expose
readable pixels, so the rendered login timestamp was not verified.

On 2026-12-08, the installed scheduled job at `811d0449` published current
managed sign-in deadline observations for the registered Claude accounts. An
account with an active shared lease had previously reported
`observation_binding_unverified`. After its turn in the job, it reported
`dated` in the bundled CLI's cached listing. This verifies a current deadline
observation while a managed session holds a lease. Credential replacement and
adoption were outside this observation.

On 2026-12-14, Claude Code 2.1.346 on macOS completed one official shared-config
relogin for `main` with a build of `7d626c16`. The outgoing store held
private workspace trust outside the current directory, which earlier builds
refused with `claude_settings_conflict`. The preview then reported
`apply_supported: true`. The apply opened the dedicated Chrome profile,
selected a new store and reported `status: "applied"`. The new store held the
outgoing store's five accepted workspaces plus the trial directory. The cached listing reported the new
`shared_config_login_at`, and the `kae ls` login estimate moved to a later date. A foreground `kae run claude
main` then completed one short live request, and its statusline showed the
same quota windows as before. The next `kae quota list` reading kept the account's
`quota_generation` and later reported a `dated` login observation. A
running conversation, Keychain adoption timing and the Desktop chart were
outside this check.

On the same day, stock Codex 0.177.3 renewed the idle shared-config login of
`side` with a build of `2826511c`. Plain `kae relogin codex side` refused with exit `10` and
`ownership_unverified` because neither the saved capture nor the ordinary
`~/.codex/auth.json` recorded `login_owner_id`. `--browser-login prepare`
then opened the mapped Chrome profile and reported `prepared`. After the
person approved the login, `--browser-login apply` reported `applied` with a
`preservation_id`. `kae run codex side` completed one short turn through the
shared App Server. After that client exited, `kae run --resume <thread>
codex side` ran `codex --no-daemon resume` and completed another turn in the
same conversation. `kae quota list` then reported a weekly-only reading for
`side`. Whether a later plain relogin would pass was not checked. The ordinary
default daemon of the globally selected account was outside this check.

The bundled CLI's cached account JSON was also fed into the native account
decoder in a headless test. The available windows and reset times reached
the Overview and account detail. Both selected and nonselected
Codex rows supplied their weekly gauge to the menu-bar model. The re-login
list showed the managed deadlines for the Claude rows. This checks the real
CLI data against the native presentation. The installed tray panel was closed
during this test.

On 2026-12-02, stock Claude Code 2.1.332 used a temporary default HOME
on macOS arm64 and a loopback provider. Two official browser login
callbacks enrolled the same fictional account into the same store. With
file fallback, the original interactive terminal used the new credential
on its next turn. With a broker scoped to one disposable Keychain item,
a fresh process used the new credential immediately. The original
interactive terminal used the old credential on the next turn and the
new one on a turn about 32 seconds later. The turns completed without
restarting that terminal. The trials leave an in-flight request and the
production login Keychain unverified.

On 2026-12-07, stock Claude Code 2.1.332 ran in two confined terminal
processes against a loopback provider with fictional credentials. The first
used the default credential directory under a disposable HOME. The second
used separate configuration and project directories and pointed
`CLAUDE_SECURESTORAGE_CONFIG_DIR` to the first client's credential directory.
Both clients first completed a turn with the original access credential. A
separate official `claude auth login --claudeai` process exchanged the file's
refresh grant once and saved the replacement pair in that file, with a later
access expiry and the same owner. The provider rejected the original access
credential on a control request. Both original terminal processes then
completed their next turn using the replacement, with no additional exchange.
A competing login in the second configuration directory stayed byte-identical.
This tests file-store sharing and adoption after an explicitly triggered
official exchange. The scheduled worker, kae-managed launch, production
provider and real Keychain remain separate checks. For Keychain, the adapter
addresses the default login and the explicit directory override as different
items. See [credential resolution](CREDENTIAL-RULES.md#resolving-a-credentials-location).

On 2026-12-10, stock Claude Code 2.1.339 beside checkout `4c3d5324` used
separate configuration and credential directories with fictional file
credentials and a loopback custom endpoint. With `CLAUDE_SECURESTORAGE_CONFIG_DIR`
set to the credential directory, the provider saw that directory's login.
`claude auth status --json` still reported the identity cached in the
configuration directory, even when the two identities differed. Leaving
the override unset made the provider see the configuration directory's own
login.
This verifies which file supplied the request in the fixture and shows why
status alone cannot attest the request's identity. First-party requests,
real Keychain routing and overlapping refresh remain separate checks.

On 2026-12-10, stock Claude Code 2.1.339 ran with a non-empty
`CLAUDE_SECURESTORAGE_CONFIG_DIR` in its process environment, fictional file
credentials and a loopback custom endpoint. A sandbox denied the real Keychain,
and a substitute `security` command reported each requested service as absent.
An empty value in the `env` of `settings.json` in the configuration directory
moved the request to the ordinary default service and the default
credential file. A different directory in that file moved it to the
other directory's login. Passing the same value through `--settings` had
the same effect. The same empty value in `settings.local.json` in the
configuration directory, or in either project settings file, left the request
on the process's directory. This checks request routing with fictional
credentials only.

On 2026-12-14, stock Claude Code 2.1.346 repeated that setup with three
credential directories, a sandbox that denied the Keychain and a loopback
custom endpoint. At start, `--settings` won over the user settings, and the
user settings won over the process environment. This held for `--settings`
given as inline JSON and as a file. A `--settings` value without `env` left
the user settings in effect. One running `-p --input-format stream-json`
process then received turns while the user settings changed between them.
When the value changed to another directory, the next turn used that
directory's login. When the key was removed, the process stayed on the last
value and did not return to the process environment. With `--settings`, the
process kept the `--settings` directory through a change of the user
settings. This checks precedence and live rereading with fictional
credentials only.

A 2026-12-07 follow-up used a broker to map stock Claude Code 2.1.332's
default logical Keychain service to one item in a disposable macOS Keychain.
Creating the disposable Keychain left the default and search list unchanged.
Two ordinary clients without storage overrides completed turns as the original
fictional login. An official `claude auth login --claudeai` exchanged its
grant once and the broker read the replacement back from the same item, with
a later access expiry. On their next turns, both original processes received
a fixture HTTP 401 for the old token, reread the item, and retried successfully
with the new token. No extra grant exchange or plaintext fallback occurred.
Naming the default directory explicitly selected a different logical item.
An empty secure-storage override in a separate configuration selected the
ordinary global item, so it cannot establish a pinned account. This trial
covers the brokered macOS store and access-token adoption. It leaves the
ordinary login Keychain, scheduled renewal, subscription sign-in extension,
and concurrent credential writers unverified.

On 2026-12-09, stock Claude Code 2.1.339 on macOS reported the same
subscription login method and sign-in deadline from its ordinary configuration
and from an empty temporary configuration with an explicitly empty
secure-storage override. The temporary configuration acquired no credential
file. The ordinary configuration also contained a credential file with a
different deadline. This checks official status reporting for two routes in a
real login environment. It does not establish account attribution, which
store handles a model request, or adoption after renewal.

In a separate 2026-12-07 loopback trial, stock Claude Code 2.1.332
exchanged one fictional grant per case against the emulated default Keychain
address. All cases advanced the access expiry. With the sign-in TTL omitted
from the response, the existing sign-in deadline disappeared from the stored
item and `claude auth status --json` reported no date. A shorter or longer
`refresh_token_expires_in` shortened or extended both the stored and reported
sign-in deadline, respectively. The trial held the response access TTL fixed
and made no model requests. The responses were fixture-controlled. The live
provider's lifetime policy and scheduled browser renewal still need verification.

On 2026-12-10, stock Claude Code 2.1.339 signed in through both a simulated
browser approval and a refresh-token exchange against a loopback provider.
Both runs started with a populated profile for another fictional account.
The replacement credential recorded the new user and organization IDs and
the scopes granted by the provider. The profile in the same configuration
matched those IDs. In a refresh-token control, the provider omitted account
metadata and refused the profile request. The CLI exited successfully and
reported a login, but the replacement credential carried no user or
organization ID. These trials used an isolated configuration and file
storage with the real Keychain blocked.

On 2026-12-08, stock Claude Code 2.1.339 exchanged a fictional grant through
`auth login --claudeai` using a loopback provider. The client made one exchange
and saved the replacement once at the selected managed Keychain address in the
simulator. The access expiry advanced. A fresh `auth status --json` process
read that item and reported the expected configuration and identity without
making a provider request. The fixture denied access to the real Keychain and
observed no plaintext fallback or model request.

A separate stock 2.1.339 trial used two configuration directories and the
same explicit credential directory. While the fixture held one refresh
connection, both processes used the single refresh lock in that credential
directory. The second began its exchange only after the lock cleared. In a
successful exchange trial, Claude saved one replacement in the shared file
before the second client started. Requests from both clients used that
replacement and their configuration files retained distinct settings. These
used fictional credentials and a confined provider. Adoption by a client
already waiting on the lock and real Keychain persistence remain acceptance
cases.

On 2026-12-10, stock Claude Code 2.1.339 ran the refresh-grant
`claude auth login --claudeai`, with the grant and its scopes in its
environment, against a fictional file store and a loopback provider. A
sandbox denied the real Keychain and non-loopback connections. In one run a
fixture held `.oauth_refresh.lock` and its `.owner` record in the credential
directory for 4 seconds. The client exchanged the grant and saved the
replacement after about 0.4 seconds, while the lock was still held. In
another run the provider delayed its response by 3 seconds and the client
created no renewal lock during the exchange, only a storage write lock
when saving. This shows that the refresh-grant login neither takes nor waits
for the renewal lock in that fixture. A login Keychain and concurrent
in-session renewals remain separate checks.

On 2026-12-10, stock Claude Code 2.1.339 ran with fictional file credentials
and a loopback provider. A sandbox denied the real Keychain and non-loopback
connections. The SDK quota reader's arguments and environment were used. With
295, 290, 240, 120, 60 or 20 seconds of access lifetime left, or with an
expired access token, the client renewed at startup, before answering
`initialize`. It created `.oauth_refresh.lock` and its `.owner` record,
saved the replacement and removed both. With 305, 330, 600 or 3600 seconds
left it made no renewal request. The client also renewed on startup when it
received no request. `claude auth status --json` renewed at 240 seconds,
requesting only the token and profile endpoints, and made no renewal request at
3600 seconds. `claude --version` made no request. With the token response
delayed by 8 seconds, `auth status` printed its JSON at once but exited only
after saving the replacement. While a fixture held the lock and then wrote a
newer pair, the client waited and used that pair without its own exchange.
After three HTTP 500 responses the original pair remained. An `invalid_grant`
response emptied the stored access and refresh tokens and set the access
expiry to zero. The fixture controlled every response, so the production
provider's threshold and lifetimes remain unverified.

The 2026-12-07 comparison repeated the sign-in-deadline controls on stock
Claude Code 2.1.337 and observed the same shortened, extended, and absent
deadlines. In a separate simulated Keychain trial on both 2.1.332 and
2.1.337, two ordinary terminals sent their next turns concurrently after
one explicit grant renewal. Each used the replacement credential and
retained its own prior conversation. Both releases retried after the
loopback provider rejected the old credential. The comparison disabled
terminal title generation so the recorded requests represented the turns.
The two terminals shared the fixture item and did not compete to write it.

A follow-up on 2026-12-07 exercised stock Claude Code 2.1.332 and
2.1.337's official browser sign-in with a simulated loopback approval.
Both ordinary clients stayed open during sign-in. A broker mapped their
default logical service to one item in a disposable macOS Keychain.
For both releases, sign-in replaced the fictional login for the same user
and organization, and a fresh `claude auth status --json` reported the
longer deadline persisted in that item. Both original terminals then
retried after a fixture 401, completed their next turns under the new
credential, and retained their prior conversation context. The callback
was simulated, and the only credential writer was the official login
process. The ordinary login Keychain, a concurrent token exchange, and
scheduled renewal against the live provider remain unverified.

On 2026-12-07, the installed kagikae build from `5e7ad209` successfully
enabled ordinary deadline observation on the existing Claude job.
`claude auth status --json` from the ordinary route reported a first-party
login and a date. The default login Keychain was the only user search
entry, and no file fallback existed. The launchd run counter advanced
from 4571 to 4575, the account cursor advanced, and the most recent
pass exited 0. No ordinary deadline receipt appeared for the active
registration during a full account rotation. This verified the
installation, running job and ordinary CLI status. The reason why the
job could not publish a deadline remains undetermined. Agent Desktop
opened and closed the installed Japanese Overview and verified that
there were no open kagikae windows afterward.

The follow-up build `2e99d1ef` reported
`registered_credential_unavailable` for the silent verification of the
saved grant. Its official default-store estimate was present in the
opt-in CLI status JSON. The Japanese Overview re-login list showed the
same date in local time. Agent Desktop hid the panel and confirmed zero
open kagikae windows. Isolated dispatch fixtures cover the account
listings and their cached-only and place-only exclusions.

The installed `c5423c2f` build returned the ordinary estimate, matching
registration name and generation through the opt-in CLI status read.
The installed CLI matched the menu-bar helper byte for byte. The Native
fixtures verified the compact estimate and its withdrawal on registration
or selection changes. Agent Desktop found the installed menu-bar item.
Its semantic press timed out waiting for the Overview panel, so the new
placed row was verified in the fixture only.

On 2026-12-08, the installed `b8d796de` Claude automatic-status command
with `KAE_CLAUDE_ORDINARY_STORE_DEADLINE=2` returned the current registration
and generation. Its date matched `loginExpiresAt` from the stock Claude Code
2.1.332 default login exactly. In the same environment, the cached listing
reported `observation_binding_unverified` for two managed-store observations,
including the selected registration. The third managed store still had a
dated observation. A managed-renewal dry run returned `lock_busy` for the
first two stores and `managed_keychain_unverified` for the third. The checks
exercised the ordinary estimate, local managed-store diagnostics and renewal
admission. They did not establish a renewal or equivalence between stores.

A follow-up exercised the uncommitted named-relogin candidate based on
`875ba205` through `kae relogin claude main --scope global --yes`. A
temporary registered account had no dedicated browser mapping. The
fixture's browser opener delivered an official callback and the command
exited successfully. Both a fresh request and the next turn in the
already-running terminal used the new credential from the same file.
The fixture leaves the registered Chrome opener and production Keychain
for real-environment verification.

A follow-up with stock Claude Code 2.1.332 used fictional Team and
Enterprise organizations. Before each named relogin the fixture removed
the stored plan label and retained the OAuth scopes. The official flow
exited after approval and wrote a new credential to the same file. The
original terminal and a fresh process then completed a turn with the
new credential for each organization. Live organization SSO and real
Keychain storage were outside the fixture.

A separate controlled comparison served two valid fictional identities.
Without a storage override, both model requests used the original
account. When user settings redirected secure storage to the second
fixture credential, `claude auth status --json` kept the original email,
organization and configuration directory. Both model requests used the
second account's credential and completed. A control with the same
override in the project settings alone used the original credential.
This compares fresh processes and local settings. It does not measure
live managed settings changes.

On 2026-12-07, stock Claude Code 2.1.332 on macOS arm64 used separate
launcher-provided configuration and secure storage directories in a confined
loopback trial. The selected credential and the competing credential in the
configuration directory represented different fictional users and organizations.
The official client completed a turn as the selected user and kept its project
working directory. Both credential files were unchanged. A separate run with
two simulated Keychain services and no credential files selected the intended
service, left the competing service untouched and completed a turn under the
selected identity. These trials cover a fresh launch. The real Keychain,
concurrent launches and natural token renewal remain unverified for this
split configuration.

With combined candidate `5bfa8cc5`, stock Claude Code 2.1.332 started a
file-backed Enterprise fixture request under the outgoing credential. The
loopback provider held its response until an official named relogin
completed and saved the replacement credential. The original terminal
completed the held request and used the new credential for its next turn.
This covers one overlapping request with explicitly delivered approval.
The production Keychain, dedicated Chrome profile, and additional sign-in
challenges remain outside this observation.

On 2026-12-02, stock Claude Code 2.1.332 performed two official
`auth login --claudeai` grant exchanges with a loopback provider. The second
used the rotating grant from the same private `CLAUDE_CONFIG_DIR` store.
A fresh `auth status --json` without grant inputs confirmed the subscription
without a provider call. Credential readback found the replacement pair in
the same `0600` file and a later access deadline. The user, email, and
organization matched, although auxiliary cached account fields changed.
No alternate credential file was written, and no model request was made.
Neither status report included a sign-in deadline.

When the fixture allowed the second exchange but blocked credential writes,
Claude exited 1 and the old credential stayed unchanged. A fresh status
still reported the subscription. The accepted but unpersisted replacement
cannot be inferred from status alone. These trials used fictional credentials,
blocked real Keychain and external traffic, and did not exercise natural
renewal or concurrently running Claude clients.

With an emulated macOS Keychain, the same stock release replaced the
credential in the original scoped item and advanced the access deadline.
The fixture denied reads of two requests outside that item during renewal.
It observed no writes to another item, no fallback file, and no model request.
The verified user, email, and organization remained the same. The real
Keychain operation and production provider renewal remain unverified.

A follow-up used the stock 2.1.332 binary with the same loopback confinement
and supplied a second valid-shaped fictional credential to the broker.
Claude read a different namespace twice. The loopback provider received the
explicitly supplied grant and a profile request with its replacement access
token. The broker accepted writes only to the selected item and rejected an
additional write attempt for which it could not establish the exact scope.
No credential fallback file or model request appeared. The trial did not
pass the strict store-boundary check. A successful provider exchange and
profile lookup therefore leave the production Keychain route unverified.

A separate test overlay backed the one-shot Claude watch with three
fictional account records and no credential access. Six worker processes
with independent runtime and state directories shared the same data-root
cursor. They selected alt, main, side, then wrapped to alt and selected main.
After main was removed, the last worker selected side while alt was still
available. Each pass persisted its selection. Production service registration
and credential renewal have separate acceptance requirements.

### Claude credential selection on relaunch

On 2026-11-28, a test-only overlay against kae `7db7d790` called the handlers
for `kae run -i` and `kae run --shared-config` with fictional same-account
OAuth credentials in temporary homes. It modeled the Linux file driver and
read the selected credential from the file in a stubbed Claude runner. With an
attributed, dated live credential and an older snapshot or a snapshot with
a malformed expiry, both routes launched with the live credential and
captured it. With a strictly newer snapshot, both used the snapshot.

`TestClaudeRelaunchPreservesDistinctCredentialsAtEqualExpiry` covers this
case on both launch routes with fictional credentials. When the live
credential and snapshot have the same known expiry and different credential
contents, relaunch refuses before starting a child and preserves both
copies. The isolated route also preserves a pre-split copy when migrating it
would produce the tie. Identical credentials still allow relaunch.

### Concurrent Codex file-login refresh

Codex CLI 0.172.0 ran in a temporary home with fictional OAuth credentials
and a loopback provider. The test held the first refresh response until a
second rate-limit lookup could request a refresh. Two separate app-server
processes sharing one `auth.json` submitted overlapping refresh requests.
One stored the new credentials and returned rate-limit data. The other
did not return rate-limit data, including in the trial where the provider
accepted both refresh requests and returned the same replacement pair.
With both lookups sent to one app-server process, one refresh sufficed and
both returned rate-limit data. No live provider was contacted.

On 2026-11-27, kae candidate `f4dea3aa` and stock Codex CLI 0.172.0 ran
two terminal-local clients for one subscription login in an isolated
configuration. Both completed a turn before one explicit
`account/read` request with `refreshToken: true`. The private login's
`last_refresh` advanced from 06:59:41 to 07:04:46 UTC. Both clients completed
another turn on their original threads, with the same account server and
controller PIDs. The two terminals exited normally and the connection list
emptied. The test exercised an explicit renewal between turns.

On 2026-12-01, stock Codex CLI 0.172.0 ran with synthetic credentials in a
temporary home, with workspace discovery served only by a loopback fixture.
The fixture replaced the file with a new `login_owner_id` for the same user
and workspace. A plain `account/read` still reported the original fixture login.
With `refreshToken: true`, the server adopted the replacement. The process
and both idle thread IDs remained available. A separate trial held
`auth.lock` and observed a refresh request reach the loopback provider.
The fixture replaced the file under the lock and released a delayed
refresh response. The replacement survived. These trials covered idle
threads and a refresh racing a file replacement in 0.172.0.
In a control run with the same stock binary, the fixture sent a successful
refresh response while an exclusive `auth.lock` was held. The RPC and
file update completed after the fixture released the lock.

Another stock 0.172.0 trial held a synthetic Responses stream open while
the server adopted a fresh login for the same user and workspace.
The active turn failed. The server and both original thread IDs survived,
and the next turn on each thread completed with the new fixture credential.
The idle and active adoption trials emitted no `account/updated`
notification during the observed requests. A separate idle trial kept the
email, user, and workspace unchanged. The experimental
`accountSession/list` reported the original `activeSessionId` after the disk
replacement and the new ID after the explicit refresh. Both IDs matched
the corresponding fixture's `login_owner_id`. Both threads remained available.
All responses came from the loopback fixture and no live credential was used.

On 2026-12-01, a separate stock 0.172.0 loopback trial used
`account/read` with `refreshToken: true` during a synthetic Responses stream.
The login ID was unchanged in `accountSession/list` and the stored refresh
time advanced. The active turn completed with the original fixture token.
Both original threads then completed a turn with the refreshed token on the
same server process. This trial covered renewal of the existing grant.

#### Idle managed Codex login renewal

On 2026-12-01, built kae `4e1abf52` ran
`kae relogin codex main --json` with stock Codex CLI 0.172.0,
fictional subscription credentials, and an idle managed store. The
disposable launcher supplied a loopback proxy and temporary CA to the stock
binary. Its sandbox denied a connection to a separate loopback listener.
The command reported `app_server_refresh`. The provider fixture observed one
exchange against the managed grant. The stored refresh time advanced, the
rotated tokens kept the existing login ID, and the saved capture and global
credential remained byte-identical. A fresh stock App Server read the
same user, workspace, and login ID using the rotated access token without
another refresh. The provider and credential data were simulated.

A follow-up with built kae `1fce3d8e` and stock Codex 0.172.0 kept the
same loopback confinement. The watch reported `not_due` for a healthy
access token without a network request. With four minutes remaining it
reported `refreshed` following one OAuth exchange. The file retained the
same login ID and recorded a newer refresh time. The subsequent
noninteractive `kae run` completed a synthetic model turn with the new
access token without another OAuth exchange. The saved capture and global
credential stayed byte-identical. This exercised the watch's initial check
against the fixture.

On the same date, stock Codex CLI 0.172.0 completed two official browser
approvals for the same account in private stores under temporary HOME and XDG roots.
The first supplied the saved capture and the second provisioned an
independent managed login. Built kae `4e1abf52` then ran the same named
relogin command against the idle store, returned `app_server_refresh`,
and advanced the stored refresh time. The isolated global credential
remained byte-identical. A fresh stock `codex login status` recognized the
managed login. The trial removed the temporary stores. It exercised an
explicit provider renewal and did not start a model turn.

On 2026-12-03, the installed CLI at clean revision `1a9a3495` ran the
same idle-store route against stock Codex 0.173.0 and fictional credentials.
The loopback provider returned HTTP 503. The stock App Server retried within
the first pass, then kae reported `refresh_unconfirmed` and preserved the
original credential. A new watch process reported `retry_later` with no
provider request. After the fixture aged its own retry record beyond the
15-minute interval, the next pass rotated the credential in one provider
exchange. The next normal managed launch completed a synthetic turn with
the rotated token and made no additional exchange. The saved capture and
global fixture login remained byte-identical.

A repeat with signed CLI `8bc7cd63` and the scheduled trial's stock
Codex 0.172.0 used the loopback provider with fictional credentials.
The first JSON report in each case matched the scheduled trial's account,
scope, and status checks. A healthy token made no provider request.
A temporary provider failure preserved the credential, and a new watch
process honored the saved retry interval. Once eligible, one exchange
renewed the managed login. The next managed launch used that login
without a second exchange. The saved capture and global fixture
credential stayed byte-identical. This repeat used a disposable store
and made no changes to the scheduled live trial.

#### Codex processes ending during a login renewal

On 2026-12-16, stock Codex CLI 0.177.3 ran with fictional credentials, a
loopback provider and a sandbox that denied other network access and the real
Codex home. The fixture accepted a renewal, delayed its answer by 1.5 to 3
seconds and ended the process before the answer arrived, 12 times per row.
The other clients then used the same `auth.json`.

| How the process ended | Login on disk |
|---|---|
| Input closed just after start | Renewed; the process waited for the answer |
| Input closed once running | Renewed; the process waited for the answer |
| `SIGTERM` once running | Renewed; the process waited for the answer |
| `SIGTERM` just after start | Lost in 12 of 12; the process exited at once |
| `SIGKILL` | Lost in 12 of 12 |

After a loss the file kept the replaced refresh token, and every client failed
once the old access token was refused. An idle App Server also renewed on its
own inside the last five minutes before access expiry, in 3 of 3 runs. There,
three initialized stdio servers shared one home and received no other request;
the first renewed 90 seconds before expiry, 270 seconds after it started. No
answer took longer than 3 seconds, so the 30-second limit Codex's source sets
on a closed connection was not reached. The provider's behavior was simulated.
Kae was not part of this trial; its guard is covered by tests with stand-in
processes.

#### Browser approval on a running Codex App Server

On 2026-12-01, stock Codex 0.172.0 ran in a temporary home with a
loopback OAuth and Responses fixture. The test opened the official
`account/login/start` flow while a synthetic turn was streaming. It returned
a valid local callback and the fixture completed it. The credential file
already held the replacement before the success redirect was followed and
before `account/login/completed` was available. The streaming turn failed.
Both original thread IDs and the same server process remained available.

A second run returned a different synthetic user in the same workspace.
The official callback saved that login and the `account/login/completed`
notification reported success. The active turn failed again. These runs used fictional credentials
and no live browser profile or provider.

A follow-up used a separate stock App Server to complete the simulated
official browser callback into its own store while a turn streamed on the
resident server. Installing those credentials with their new login-owner
ID failed the active turn. With the same user and workspace verified and
the resident login-owner ID retained, the active turn completed. The next
turn on each original thread used the new access token on the same
resident process. The prototype replaced the private file under
`auth.lock` after comparing the expected revision, then made the
resident reload it. The original turn also completed a tool call and sent
its next model request with the new access token before completing.
The prototype refused a different user, a different workspace, and a
replacement made stale by a native refresh. When a late native refresh
raced with the write, the replacement survived on disk. Subsequent turns
still used the old access token. A repeat with an explicit reload used the
replacement token. These cases used fictional credentials and a loopback
provider.

A stock 0.172.0 stdio follow-up compared the legacy local `getAuthStatus`
result with the candidate token in memory. After the guarded file replacement
and before reload, the cached token was still the old token. The reload
returned the exact candidate. The held turn finished a tool call and its
next model request used the replacement token. Both original threads
completed another turn on the same process using that token. The no-reload
control held the same candidate on disk and used the old token through the
held and subsequent turns. Both runs used loopback fixtures and recorded
only equality outcomes and fixture token labels.

A repeat held two overlapping turns on the same stock server. Both next
requests within those original turns used the approved token and both
turns completed. A subsequent turn on each original thread used that
token. The no-reload control kept using the original token for all four
continuations. In both cases a fresh server read the exact persisted
candidate with the original login owner. The OAuth and model endpoints
were loopback fixtures.

On 2026-12-08, a disposable macOS default home ran stock Codex 0.173.0
with two ordinary terminal clients. A fixture replaced the file login while
retaining the verified user, workspace and login-owner ID. The running
daemon read back the replacement access token after a local refresh request
while one turn was still held at the loopback provider. That turn completed,
and the next turn from each original terminal used the replacement token on
its original thread and the same daemon. The fixture made no OAuth exchange.
This checks the in-place stock reload for the same account. It does not
qualify the application command or coordinate unrelated store writers.

A separate stock 0.173.0 run kept the same fictional user and workspace
and replaced the login-owner ID. While the model response was held, the
App Server returned the new access token and reported the new owner as
active. The original turn then emitted an application network permission
error. Reading its original thread from the same App Server returned turn
status `failed`. No OAuth exchange occurred, and the fixture stopped the
daemon and reaped both terminals. A positive token and owner readback is
therefore insufficient evidence that a change of owner preserves an
active turn.

On 2026-12-01, kae `44525299` and stock Codex 0.172.0 ran a single
live-provider turn in an isolated terminal-local session. The turn was
waiting for input when Chrome approved a new login for the same user and
workspace. `--browser-login apply` reported `app_server_reauth`, and the
server acknowledged the replacement token while the same turn was still
waiting. The prior credential was preserved. After the fixed answer was
sent, the same turn completed with the requested response on the original
controller and server. The saved capture and isolated global login stayed
byte-identical. This exercised explicit apply with a valid existing login.

### Managed Codex quota with two terminal-local clients

On 2026-12-06, a stock Codex 0.173.0 launch on macOS recovered an orphaned
shared App Server reference after `kae` confirmed there was no matching
process. A new mise shell ran `codex`, and a second terminal selected the same
account using `kae run --shared-config --terminal-local codex <account> -- codex -c check_for_update_on_startup=false`.
The connection status reported both clients and their threads at the same time
under that account. Token renewal was outside this trial.

On 2026-12-08, the installed kae `4506e705` command `kae quota codex --json`
returned a weekly window from an existing stock Codex CLI 0.173.0
terminal-local App Server.
`KAE_QUOTA_APP_SERVER_RECEIPT=1 kae ls codex --json` showed the same usage
and reset from an earlier watch receipt, with its original receipt time in
`usage.observation.app_server_received_at`. A second registered account had no
terminal-local connection and showed a cached weekly window without a server
receipt. This verifies the
live read and ordinary listing replay for the connected account.

The installed `fb94ab1f` build was checked with both registered Codex accounts
on 2026-12-08. `kae ls codex --json` returned distinct weekly values and reset
times for the selected and nonselected rows. The selected row retained its
App Server receipt. A headless run with the same listing showed both values
in the native overview and account details and verified each menu-bar gauge
with its account selected. The panel was closed during the check.

On 2026-11-27, the built `93fd03f2` kae CLI started two
`kae run --exec --terminal-local` clients in separate PTYs against a
disposable Unix-socket App Server fixture. With the same private store
selected, `kae quota codex --json` returned the fixture's quota window
through a separate short-lived connection on the same server. It performed
initialize, account read, rate-limit read, and account recheck, and issued
no thread requests. Both terminals completed a fixture turn before and
after the quota read. They kept their original thread IDs, executor IDs
and controller PIDs. Both exited cleanly, the socket and connection rows
were reclaimed, and the fixture credential remained unchanged. This verifies
kae's routing and connection lifecycle against an emulated Codex peer.

On 2026-11-28, unmodified kae build `0032d493` and Codex CLI 0.172.0
ran two terminal-local clients in separate macOS PTYs with one real
subscription login in a disposable home. Both threads completed a live
turn before `kae quota codex --json` queried the selected shared-run
store. The command returned a live quota window on the existing App
Server. Both threads completed another turn with their original thread
IDs, controller PIDs and server PID. The managed credential was
byte-identical across the quota read. The disposable home was removed
after the test. This run did not verify token renewal.

### Interactive Codex clients on a shared app-server

The earlier trials in this section used stock Codex and temporary kae builds.
Exact kae build revisions were not retained for those runs. The results describe
the fixture behavior and leave candidate-specific and live-provider acceptance open.

On macOS with Codex CLI 0.172.0 and a temporary home, two stock terminal
clients reached the idle prompt on distinct threads of one app-server over a
private Unix socket. The prep connection used `thread/start` with each
child's working directory, approval reviewer and report directory, then
`thread/name/set` to make the empty thread resumable before opening each
terminal. The initial resume response reported the prepared sandbox roots
and approval policy.

In separate trials using a fictional model, a resumed thread wrote to its own
report directory and could not write to its sibling's. A sandboxed command
could not connect to a test Unix socket that the parent could reach. Tool
subprocesses on two threads received their own task-context values through
`shell_environment_policy.set`. The launch and shell trials used temporary
homes and did not submit any user data to the live provider.

A temporary build of `kae` started two Codex terminals under the same
fixture account. Both reached the idle prompt, one shared app-server
started, an exclusive launch was refused while it was active, and the
socket directory was removed after both clients exited. Killing the guard
left the engine fenced while it was running. After killing the engine,
the next launch retired the stale socket directory and Codex reached its
idle prompt again.

Codex 0.172.0 also accepted an authenticated loopback executor selected via
`environment/add` and `thread/start.environments`. A turn submitted
directly through the app-server used the selected executor and confined
writes to the specified report directory. A turn submitted through the
stock terminal client after `resume` lost the executor and report
environment. With trusted fixture projects it also restored temporary
directory access, allowing writes to a sibling's fixture report directory.
Keeping the preparation connection open did not retain these settings.

The terminal-local relay lets Codex start its own fresh thread and reapplies
its terminal's executor, working directory and writable roots on each
`turn/start`. In an isolated real `hc` core, two terminals used one
app-server with fictional login data. Each command received its own
`HC_TERMINAL_ID` and task context, wrote its own report fixture, and
could not write to the other terminal's report directory.
With the account handoff in place, a fixture parent started both Codex
children and received both reports. The children used one
app-server, and their tool commands could not write to the fixture path
outside their worktrees and report directories. After
one child closed, another turn completed and returned a report from the
remaining child.
The rerun used the explicit `--terminal-local` handshake and the relay's
filesystem and thread-list RPC restrictions.

The exclusive route passed a turn in an isolated `hc` terminal. Kae
added `--no-daemon`, and the tool command received that terminal's
`HC_TERMINAL_ID` and the fixture child's task context.

A stock Codex 0.172.0 PTY trial held a turn open with a fictional provider.
A terminal in a different directory viewed the same thread. Its input was
refused, and the controlling terminal kept its original executor and
working directory after the viewer closed. A separate trial observed the
first executor exit, reopened the saved thread and completed a turn in
the new terminal while a sibling shared the same account server. The
account socket was removed after the last terminal exited.

An isolated stock Codex PTY trial ran two `--exec --terminal-local` launches
with different `--pass-env` values. Each executor saw its own value, and the
connection report returned both actual Codex PIDs and their own controller
leases. The reported thread load agreed with the local server's loaded-thread
list. Reopening one thread changed its controller PID while the other terminal
stayed open, and the report was empty after both clients exited.

A named Herdr TUI 0.9.5 fixture detected Codex started through the same
`--terminal-local` entry point. `herdr agent prompt` completed two turns.
Closing the identified pane left the fixture's workspace root pane intact.

### Herdr TUI orchestration launch with a symlinked Codex source

On 2026-11-28, a local build of `7570c6ba` tried to start a registered
file-login account in a disposable Git repository. The launch used
`kae run --exec --shared-config --terminal-local --json codex side`
with two additional `--pass-env` options for test paths. Herdr
TUI and its server were both 0.9.5. The launch returned `unsafe_refused`
for the symlinked `AGENTS.md` in the normal Codex home. The account's
connection status was empty before and after. The parent never reached
the Codex UI, so this run did not reach child launch or provider renewal.

A later Herdr.app run on `23757be9` passed instruction validation. The real
account's shared app-server timed out before the Codex UI appeared. Its
SQLite backfill state had changed to `running` during the attempt. Codex
0.172.0 indexes rollout metadata before opening its Unix listener. See
[server startup](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server/src/lib.rs#L643-L824)
and [state database initialization](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/rollout/src/state_db.rs#L87-L179).

An isolated PTY comparison with Codex 0.172.0 used a private fixture home,
fake credentials and blocked outbound IP traffic. Holding a synthetic
SQLite backfill lease past the previous startup deadline reproduced exit 5
on the installed build. With the fix, both compatible launches waited on
the same starting process until it published its listener. Canceling the
initiating launch and starting another also preserved that process.
In a later Herdr.app run, the parent reached the terminal-local connection
and a child launched without the login shell returned
`launch_environment_mismatch`. The child environment was not captured.
An isolated PTY test with Codex 0.172.0, fake credentials and blocked outbound
IP traffic reproduced the refusal with synthetic launcher differences.
Under the terminal-local allowlist, a parent and both children registered
on the same engine. Changing only `HTTPS_PROXY` returned the same reason
and named the variable without showing the fixture value.
### Herdr.app launches two Codex children on one shared account

On 2026-11-28, the operator's Herdr.app trial passed with locally installed
kae `3ea00f28` and a registered account. A parent started by
`kae run --exec --shared-config codex side -- codex` spawned two Codex children
in independent worktrees. The account's connection report showed the parent
and both children on the `terminal-local` route while both children were
working. Each child completed its own initial turn and returned its own
report. Each executor received a different child identifier via `--pass-env`
and the same parent identifier and `KAE_ACCOUNT`. After cleanup, the account
reported no connections and the original terminal list was restored. This
trial covers launch, report delivery and executor environment isolation.

### Project Pin preview with synthetic bindings (2026-11-21)

A disposable AppKit overlay of the Project preview on `b2d701a` used the actual
CLI with two synthetic Claude accounts and two independently bound fixture
directories. The English and Japanese windows opened without activation.
An in-process keyboard harness selected an account and invoked one preview.
The actual command used the selected project as its working directory. The
window showed the expected account and profile changes, and the hide handler
cleared the plan. Both project trees, configuration and account stores retained
their content, file modes, modification times and symlink targets. The windows
closed on exit. This check uses simulated keys and covers the preview path.

An English fixture on `3c0b0ee` delivered keys to an inactive AppKit window.
Tab entered the overview toolbar, Right reached Bindings & locations, and
Return opened Project. The probe completed the Tab and Shift-Tab cycles before
and after the account picker and Space-triggered preview. Focus reached Apply
after review. Return on Back restored the originating toolbar control, and
Return reopened Project from that control. The actual CLI received one dry run
in the selected synthetic project. Both windows closed, the process exited
normally, and the fixture retained its files. The probe used local window events
and focus observers. Physical keyboard and VoiceOver remain separate checks.

On `e7647d4`, the same English Project view was inspected by an external trusted
macOS accessibility client. The unbundled inactive probe exposed an application
object where the window was expected. An ad-hoc signed test bundle exposed the
Project window, the account pop-up and the Preview button. After the sole
synthetic dry run, its accessibility tree also exposed the plan group and Apply
button. The view stayed inactive and non-key throughout, so no focused control
was observed. The window closed and the fixture retained its files. VoiceOver
speech remains a separate check.

MyGo 0.10.0 built the unchanged prototype with its configured bundle identity.
The resulting local bundle passed strict signature verification and its
executable printed Japanese help and rendered the Japanese synthetic
management view to a PNG. This checked packaged launch and rendering on Apple
Silicon.

On 2026-11-23, `kae pin --dry-run --json <tool> <account>` on
`787ecf30` previewed a change in an existing live binding's exact directory.
The report matched the prior and requested selections and included a review
digest. The binding inventory matched before and after the preview.

### Native read-only reviews with real account data (2026-11-23)

The installed CLI reported build revision `10ef8c89` with
`vcs.modified=true`. Its SHA-256 was
`6537000944660ea4de9415480fc1ad2438f83d1f1979461f541aa30969b7c958`.
It returned successful shared dry-run plans for one registered
Codex target and one registered Claude target. For one existing directory
binding, the Pin dry run returned the expected directory and mode, preserved
the other tool bindings and included a review digest. Inventory reads before
and after those previews agreed on the active selections and directory bindings.

A signed Japanese AppKit fixture on `133a92a2` used the installed CLI and the
real cached account and binding inventory. Its runner admitted read-only
inventory commands and forwarded only dry runs for switch and Pin. In-process
view controls opened the Codex shared switch review with restart disabled by
default. Selecting restart invalidated that plan and the second preview
reflected the new policy. The Pin preview matched the selected directory,
included the review digest and offered a separate Apply action. The runner
received exactly three dry runs. Neither Apply action was invoked. The app
was inactive and the window unfocused at opening and closing. This covers
live preview data and the review controls. Real Apply, managed restart,
physical keyboard interaction and VoiceOver speech remain outside this trial.

On 2026-11-24 the local CLI at `7fc80226` returned successful isolated
dry-run plans for registered Claude and Codex targets. Each plan matched its
target and supplied an absolute private home and mise fragment. Cached
inventory reads before and after the two plans agreed on the recorded global
selections. A signed Japanese AppKit fixture at `4ced476b` then exercised the
compact Codex review with that CLI. Changing from a seeded shared plan to
isolated disabled Apply until an explicit preview. The runner forwarded one
isolated dry run with `--no-restart`. The review showed the expected scope,
new-process policy and both plan paths. The window stayed inactive and
unfocused, then closed. This checks the read-only review with in-process view
actions; real Apply and physical keyboard input remain separate.

After installing `5a50a3e0` on 2026-11-24, the CLI previewed the same
non-active Codex registration in shared mode with and without restart
permission, and in isolated mode. The shared previews reported the running
ChatGPT desktop app as `opted_out` with `--no-restart` and `planned` with
`--yes`. Both described the absent managed socket and warned about existing
sessions. The isolated preview supplied the private home and mise fragment.
The trial blocked network access and Apple Events and checked that the
recorded account selection, binding inventory, config and state were unchanged.
Real Apply remained with the operator.

### Operator-confirmed Codex account switch (2026-11-25)

The operator confirmed that a newly opened Codex client used the selected
account after a real-account switch. This records operator-reported readback
for a new client. The switch mode, restart choice and keyboard path were
unspecified.

In the running Japanese menu-bar panel, Computer Use sent Tab and Return to
open a different Codex account's shared switch review. Space enabled the restart
choice and disabled Apply until a new preview. Tab and Return requested that
preview, which listed the ChatGPT desktop app for restart and found no CLI-managed
daemon. Shift+Tab and Tab moved focus between the restart choice and plan
details. This run used macOS keyboard events and stopped at the preview.

The operator then applied the restart-enabled switch and reported that the
ChatGPT desktop app closed and reopened. The reported result covers the app
relaunch. The plan had no CLI-managed daemon to restart.

### Managed Codex daemon restart through kae (2026-11-25)

The installed `kae` and Codex 0.171.0 ran on macOS in a disposable HOME with
fabricated accounts, blocked IP networking and blocked Apple Events. The
trial started the official managed daemon before restoring the fictional
shared login. After a dry run, `kae use -s codex main --yes --json` applied the
target login and reported the daemon restarted. The daemon PID changed; the
same declared socket answered `kae sessions codex --json` before and after.
The trial stopped the daemon and verified the socket was gone. A fixture-only
process helper verified UID, executable, working directory and start time
through macOS process metadata. The trial covers the CLI's actual daemon
lifecycle with a disposable login and an empty session list.

An ad-hoc-signed Japanese AppKit fixture used the same installed CLI and
official daemon with a fresh disposable HOME. Window-scoped input opened the
shared switch review, enabled restart, requested a new preview and applied
the switch. The result showed 「再起動完了（CLI の報告）」. Independent
checks found a changed daemon PID, the selected fictional login on disk
and a healthy `kae sessions codex --json` response. The fixture stayed
inactive and unfocused, then closed. The daemon stopped and its socket
disappeared.

### Shared Codex daemon account switch with open terminals

On 2026-12-02, stock Codex 0.172.0 ran on macOS with a disposable
home, a managed Unix socket and a loopback Responses fixture. Network
access outside the fixture and access to the real home were blocked.
A fixture-only process helper checked the daemon's UID and executable
location. Two ordinary Codex TUIs shared that
daemon and held concurrent turns on separate threads. The fixture
requested a graceful drain with SIGHUP. Both turns completed using the
outgoing fictional account.

After the daemon process exited, the fixture replaced the stored login
with a fictional account in another workspace and invoked the stock
daemon restart command. Both original TUIs reconnected and continued
their original thread IDs. Each next turn used the replacement user and
workspace, and each original terminal displayed the result. The
isolated daemon was stopped after the test.

A follow-up with stock Codex 0.172.0 and the guarded
`kae use codex side --json` used two ordinary TUIs and a different fictional
account and workspace. During the wait, the outgoing daemon and credential
stayed in place beyond the fixture's one-second shutdown grace. Both turns
finished before kae committed the switch and reported the managed restart.
Two original terminal processes resumed their original threads on the new
daemon. Both next turns used the new user and workspace. The official stop
command retired the fixture socket.

The same fixture also switched between two fictional users in the same
workspace. With requests served by a loopback-only TLS proxy, stock
`account/read` reported the first-party backend origin and the held user
identifier. Both
original turns completed under the outgoing user. The restarted daemon
resumed the two original threads, and both next turns used the selected user
in the unchanged workspace. The fixture did not forward outside traffic.

These runs leave concurrent daemon startup, updater activity, experimental
account-bound resume, runtime settings and loaded child threads unverified.
See [ROADMAP.md](ROADMAP.md#current-work-order) for remaining acceptance.

With candidate `5bfa8cc5` and stock Codex 0.173.0, a loopback test held
two active turns and canceled `kae use codex side --json`. Kae exited 10,
the stored login and selection remained byte-identical, and the same
socket peer completed both original turns. A separate run completed the
switch between two fictional users in the same workspace. The original
terminal processes reconnected to their original threads and the next
turns completed under the selected user. Both runs used the temporary
home and stopped its managed daemon after the check.

On 2026-12-02, the pre-write recheck candidate ran against stock Codex
0.173.0 on macOS with temporary file logins and a loopback provider. The
fixture held two outgoing turns beyond the daemon's one-second grace
period. `kae use codex side` waited, reported a verified restart, and both
original terminals resumed their threads. Their next turns used the
selected fictional user in the same workspace. The diagnostic repeat
also completed and verified socket retirement. The uninstrumented run
completed the switch but timed out waiting for fixture socket retirement.
A separate uninstrumented attempt refused before writing after turn-status
verification failed. Targeted tests inject a late turn and a changed socket
at the pre-write boundary. Stock Codex can still admit a turn after that
check, so these results do not establish an atomic admission barrier.

A follow-up against stock Codex 0.173.0 with `umask 0002` observed a
`0664` PID record in the private daemon-state directory. Kae verified the
kernel PID and process generation of each turn-check connection. Both outgoing turns
completed, the two terminals resumed their original threads, and their
next turns used the selected fictional user. The fixture stop command
reported `stopped`, the daemon process exited, and the socket was retired.
A local regression test substitutes another listening process just for the
last turn check while preserving the socket pathname and inode before and
after it. The updated switch refused before creating a backup or writing
credentials. No real credentials or external provider were used.

On 2026-12-03, the locally installed CLI at clean revision `1a9a3495`
passed both the completed switch and cancellation cases against Codex
0.173.0 in the loopback fixture. The completed switch retained both terminal
processes and resumed their two threads with the selected fictional user.
Cancellation returned exit 10 and left the original login, selection and
daemon in place while both outgoing turns finished. Both fixture daemons
exited and removed their sockets after the stop command.

On 2026-12-08, a disposable macOS default home held the stock 0.173.0
daemon's operation lock while a separate `codex app-server daemon start`
ran. The start waited without creating its control socket. The fixture
replaced the fictional file login while holding the lock, then released it.
The official startup succeeded and the first turn from a plain Codex terminal
used the replacement access token at the loopback provider, with no OAuth
exchange.
The terminal was reaped and the stock stop retired the fixture socket and
socket lock. The trial excludes real home, Keychain and network egress.
It verifies explicit managed startup after publication.

A follow-up held a fixture turn in the provider while the outgoing daemon
received `SIGHUP`. An independent managed start waited on the operation lock.
The old credential stayed in place until the turn response was released and
the kernel reported the old process had exited. After shutdown, the operation
lock path still named the held inode. The fixture published the replacement
before releasing the lock, and the waiting command started a new verified
daemon. Socket retirement came before process exit in an earlier run.
An initial test did not see the expected response in the original TUI.
A repeat timed out waiting for a transcript redraw before submitting a turn.
With the stock test's `--no-alt-screen` mode, both original terminals redrew
and the outgoing turn was recorded as completed on the same thread. Each
original terminal then completed a new turn on its own original thread with
the replacement access token at the loopback provider. This run used the
same fictional account and a new login-owner ID. It made no OAuth exchange,
and the stock stop retired the fixture socket and lock.

The same stock 0.173.0 drain trial also passed with two distinct fictional
users in distinct workspaces. The provider accepted an old-user request
only with the old workspace header, and a new-user request only with the
new workspace header. The in-flight turn completed with the old login.
After drain, both original terminals completed a new turn on their original
threads with the new login, while a competing official start waited until
publication. No OAuth exchange occurred.

A separate trial launched only the stock terminal with implicit daemon
selection while holding the operation lock. The terminal rendered its startup
wait, and the fixture saw neither a control socket nor a turn request before
publication. After the fixture replaced the file login and released the lock,
the terminal started a daemon with a verified socket peer and completed its
first turn using the replacement access token. No OAuth exchange occurred.
The trial reaped the terminal and retired the fixture socket and socket lock.
This result covers successful implicit daemon attachment. The
[stock TUI can fall back to an embedded server](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/tui/src/lib.rs#L506-L526)
when the implicit connection fails. A competing explicit startup and changes
by separate login writers remain unverified. The trial that started both
the explicit command and the terminal timed out in the isolated process
verification setup before either demonstrated which credential it used.

### Codex direct launch without the shared daemon

On 2026-12-02, stock Codex 0.173.0 ran as `codex --no-daemon` on macOS
with a temporary HOME, file credentials and a loopback provider. During
`kae use codex side`, kae reported the shared daemon absent and saved
the selected login. On its next successful turn, the original terminal
still used the outgoing fictional account. A new direct terminal used the
selected account. After a graceful exit,
`codex --no-daemon resume <session-id>` reopened the same thread and
completed a turn with the selected account. Both outcomes held for two
users in one workspace and for accounts in different workspaces.

In a separate run, the fixture rejected the direct client's original
access credential with HTTP 401. The same process sent a refresh for the
same account, saved the replacement, and completed the turn using it.
There was no shared daemon. In the account-switch fixture, a 401 recovery
used the newly selected login for two users in the same workspace. With
accounts in different workspaces, recovery asked for sign-in again.
These loopback trials cover those responses. Real-provider responses and
natural expiry remain unverified.

A 2026-12-07 feasibility check started the stock 0.173.0 stdio App Server
with a disposable default HOME. The sandbox denied real-home reads,
unapproved TCP and Unix sockets, and Keychain access. The first read-only
`account/read` failed after managed-preference synchronization failed.
A repeat permitting only the system preferences daemon's Mach lookup still
returned `-32603` before reaching the loopback provider. In the repeat,
Codex logged that its own refresh failed because the application network
policy was unavailable. The fixture stopped both stdio servers before
sending `account/read` with `refreshToken: true`. The default-daemon trial
stopped in preflight without launching Codex.

On 2026-12-08, stock Codex 0.173.0 used its default file login in a
disposable macOS home and a loopback provider over stdio. With both the
system and user preferences lookups permitted, the initial account read
completed without a refresh. Both threads first completed a turn with the
original credential. After the access expiry approached within five minutes,
their next turns used the replacement credential on the same process and
threads. One OAuth exchange advanced the stored refresh time for the same
login owner. The stock client made the exchange without an explicit refresh
request from the fixture. A separate control obtained the same adoption after
one explicit `account/read` refresh. The fixtures used fictional credentials
and stopped their App Server and loopback provider.

The first confined default-daemon repeat stopped before either terminal
opened because the daemon could not verify its child's start time. A repeat
with a bounded, verified child process lookup opened two ordinary Codex
terminals on the stock 0.173.0 default daemon. One explicit
`account/read` refresh saved the replacement credential for the same fictional
login. Both original terminals completed their next turns on their original
threads and daemon using the replacement credential. The fixture stopped
the daemon and provider and verified removal of its socket and lock.
This qualifies the stock default daemon's explicit renewal route with a
loopback provider.

In an isolated default-home trial on 2026-12-08, a candidate kae watch loop
ran with consent and an ordinary terminal attached to the same stock 0.173.0
daemon. Before the renewal window, the worker made no exchange and the
ordinary credential file stayed unchanged. Inside the window the worker
caused one OAuth exchange for the same fictional login. It advanced the
file revision and retained the owner and workspace. The fixture kept the
ordinary terminal and daemon open throughout. In a follow-up, two ordinary
terminals kept their original threads on the same daemon. Each next turn
used the replacement credential after the fixture rejected old access.
The worker caused one exchange for both terminals. The harness invoked
the worker loop directly. This route remains a trial because the stock daemon
can begin discovery during initialization, before the caller can establish
the resident store and authorization. LaunchAgent scheduling and the live
provider remain separate acceptance cases.

A repeat used the production LaunchAgent `PATH` with an executable bound
through the application's resolver. The original candidate bypassed that
resolver, made no scheduled exchange and left the credential unchanged.
An explicit refresh on the same stock daemon made one exchange and persisted
the replacement for the same login. The fixed worker resolved the bound
executable once inside the renewal window and made one scheduled exchange.
Two ordinary terminals then completed their next turns on the same threads
using the replacement access. Both fixtures used a loopback provider.

With candidate `5bfa8cc5`, the first terminal also ran through
`kae run codex main -- codex --no-daemon`. After its normal exit,
`kae run --resume <thread-uuid> codex side` completed a turn in the
original rollout. This held for fictional accounts both within one
workspace and across workspaces. The global credential stayed unchanged.

### Resume a `kae run` conversation under another account

On 2026-12-02, combined candidate `6f128404` ran stock Codex 0.173.0
with fictional logins, temporary state and a loopback provider. After
the outgoing terminal-local client exited normally, the same thread
resumed through `kae run --terminal-local` under the selected account.
A terminal already on the destination server stayed open and completed
another turn. Connection status reported the resumed thread on the
destination account and the default credential stayed unchanged.

The macOS loopback trial also used `kae run --terminal-local --resume
<thread-uuid> codex side` with stock Codex 0.173.0. The resumed thread
and the already-open destination terminal each finished a turn under the
destination account. The default login and its daemon state stayed unchanged.
The December 2 loopback repeat held a fictional provider response in flight.
The account-scoped connection report returned `idle`, `active`, then `idle`
for the same thread and controller. Filtering by another PID removed the
connection row while preserving the thread-level report.

With stock Claude Code 2.1.332, a separate loopback trial launched
account `main` through `kae run` and reopened its session under account
`side` through the native `--resume` flag. The resumed request included
the prior turn and used the destination login. The client denied a
fixture Bash call under the passed permissions before and after resume.
The macOS loopback rerun used `kae run --exec --no-prompt --resume
<session-id> claude side` with its fixture permissions in the shared user
settings. The resumed request retained the previous turn, used the
destination credential and still refused the fixture Bash call. The client
exited normally.

On 2026-12-03, both loopback trials passed with the CLI from the local
menu-bar installation. Its Go build information identified clean revision
`1a9a3495`. The Claude 2.1.332 Enterprise fixture kept the original conversation
history and rejected the same Bash request before and after the handoff.
The Codex 0.173.0 fixture resumed the same thread with the destination account,
while a terminal already on that account completed another turn.
Both used temporary homes and fictional logins.

These trials cover account selection, conversation continuity and the
shared-server and permission cases above. Pane reuse, waiting for a
safe boundary in an orchestrator, and recovery when a relaunch fails
require end-to-end checks by the orchestrator.

### Menu-bar Pin keyboard preview (2026-11-25)

The operator opened the Pin preview with the keyboard from the Japanese
menu-bar prototype. Escape closed the preview and returned focus to
「作業先の固定変更を確認」. This preview trial leaves VoiceOver speech
and live Apply unverified.

### Project Pin Apply with synthetic bindings (2026-11-21)

The `e5770f0` Project view was exercised in English and Japanese AppKit
windows against the `43feb01` guarded CLI. An in-process keyboard harness
selected the account, previewed its effects and invoked a single Apply from
the reviewed project directory. The harness then hid management and observed
the confirmed account and mode after completion. An independent CLI read
reported the new binding in the selected directory and the original binding
in the sibling directory. The sibling tree and fixture configuration retained
their contents, modes, modification times and symlink targets. The windows
stayed inactive and closed on exit. Physical keys, menu-bar interaction,
VoiceOver speech and real-account Apply remain separate acceptance checks.

On `0a08cd9`, a separate inactive AppKit fixture changed a comment in the
selected project's binding fragment after preview. The guarded CLI refused
Apply from both the Japanese and English views. The preview cleared and
keyboard focus moved to Reread. A simulated Space reloaded the selected project.
Independent CLI readback confirmed the original bindings in both fixture
directories. Across the project trees, configuration and account stores, the
planned comment edit was the sole change.

On 2026-11-22, an instrumented AppKit fixture on `f8a5adf` exercised stale Pin
reviews in English and Japanese. It changed the selected fixture's fragment
after preview. The app sent one guarded Apply and the actual CLI returned a
refusal. An explicit reload reread the selected project, and the account picker
was reachable afterward in the in-process tester. Separate CLI readback
confirmed both original bindings. The selected and sibling fixture trees,
configuration and data matched the expected state after the injected edit.
Before reload, both native accessibility trees exposed the refusal message and
reload control. Both runs exited with inactive windows.

The keyboard handoff on `877bc0c` used the same guarded refusal in English and
Japanese. With the AppKit window inactive, a fresh Space in the in-process
tester started reload directly after the refusal. The actual CLI reread the
selected project, and both original bindings remained in place. Separate
view tests exercised held Space and Enter across completion and preserved focus
when the user moved it during Apply. Physical key delivery and VoiceOver
speech remain open.

On 2026-11-22, an ad-hoc signed AppKit fixture on `3eecb95` used the MyGo
automation socket to preview a fictional Japanese binding, focus Apply within
the fixture and invoke its accessibility press action. The fixture reader
and switcher verified the preview and guarded Apply arguments. After refusal,
the automation tree exposed the notice and reread action. Its focus field
did not identify the reread action. The window remained inactive and non-key
and closed normally. VoiceOver cursor movement and speech remain open.

The `e79a453` fixture exposed the Japanese refusal notice in the reread
button's accessibility description. With Apply focused in the fixture,
Space delivered through the MyGo automation socket moved the fixture's focus
to Reread after refusal. The semantic press left Reread unfocused. Both runs
verified the guarded Apply arguments and closed the window while it was still
inactive and non-key. Physical key delivery and VoiceOver navigation and
speech remain open.

On 2026-11-24, an inactive Japanese AppKit fixture for `5d827c5a` used
the actual CLI with two synthetic bindings. The automation tree exposed
the Close button and its help naming the Preview action. An app-local press
closed the preview, restored focus to Preview and left both bindings
unchanged. The fixture exited normally. The signed Japanese resident was
replaced with the same change using its existing CLI and one local-only
watch. The updated resident stayed inactive with the panel closed.

On 2026-11-23, the signed Japanese AppKit fixture applied a guarded rebind
using the real CLI and synthetic accounts. An explicit reread confirmed the
applied account and mode for the selected project. A separate run changed
that fixture binding through the CLI before reread and displayed the mismatch.
The MyGo automation tree exposed each result in the Project read control's
accessibility description. Both runs preserved the sibling project tree and
its binding. The windows closed inactive.

A separate inactive AppKit fixture discarded the successful CLI Apply reply
after the guarded write in a temporary home. In two runs, the explicit reread
reported a matching recorded binding and a different recorded binding. Both
messages kept the Apply outcome unconfirmed and appeared in the read control's
accessibility description. The sibling project tree and binding stayed intact.

### Native folder binding, Profiles and ChatGPT quit hint on the real app (2026-12-18)

A Japanese macOS build of `67535e3a` (kagikae v0.25.0) ran against the real CLI.

- Project, 「このフォルダを固定する」: in a temporary folder, 「確認する」 stayed
  disabled until a profile was chosen; choosing side showed 「アカウント: claude / side」.
  The confirmation named no binding above, claude on account side with the global
  selection applying now and the earlier working store coming back, five paths kae
  writes, no Git exclusion outside a repository, and the `mise trust` note. 「固定する」
  showed 「固定済み」 with the new row highlighted among two bindings; `kae unpin`
  removed it. Right after binding, mise stopped with `not trusted`, as the note says.
- Profiles: the list showed main and side with Change, Make default and Delete. The
  creation form offered claude, codex, cursor and copilot; an empty name said
  「名前を入力してください」 and no account said 「アカウントを 1 つ以上選んでください」.
  The review of a new profile named the account change and that no folder was bound to
  it; Cancel wrote nothing.
- Overview: hovering over 「開いています」 of a codex account named its own ChatGPT app and
  said that closing the window does not quit it and that ⌘Q in ChatGPT does.

The person found the confirmation hard to read as one run of lines and the account
choices too wide, one per line; the decisions of 2026-12-18 in
[desktop/DESIGN.md](../desktop/DESIGN.md) answer both.

### Native executable size and resident memory (2026-11-18)

An isolated same-source build comparison used `9beb3d4`, Go 1.27.4 and MyGo
v0.9.2, retaining the same `-buildvcs=false` and injected package identifier.
Adding `-trimpath` and linker `-s -w` reduced the executable from 16,777,378 to
11,491,442 bytes (31.5%). Both binaries produced byte-identical PNGs for one
Japanese fictional 450×500 overview. This establishes file size and that render
only; native interaction equivalence, RAM, startup, signing and packaging were
not measured. The normal build remains the debugging option. A same-source
repeat producing no file-size reduction would overturn the size benefit; a
changed PNG for this fixture would overturn its render-equivalence result.

A separate single sample of the already running `35efc39` resident app and its
owned `a323c1d` CLI used Darwin `proc_pid_rusage` with `rusage_info_v4`, after
checking exact executable paths (2026-11-17 22:05:51 UTC):

| Owned process | Resident bytes | Physical-footprint bytes |
|---|---:|---:|
| Native app | 32,718,848 | 24,839,320 |
| CLI child | 21,233,664 | 18,563,768 |

A separate `ps` snapshot reported RSS of 31,840 and 20,656 KiB respectively.
These are different metrics and sampling instants, not an Activity Monitor
memory equivalence or a causal before/after reduction. Foreground panel use,
startup peak and shared/GPU/service cost were not measured; another sample can
change these values. This resident sample is separate from the executable-size
trial and does not establish a RAM benefit from the smaller build.

### MyGo upgrade resource comparison (2026-11-19)

On one M4 Mac, isolated Japanese fictional-data fixtures used the same app
source at `39b90b2` and `0b270e0` with the corresponding modules. Each version
ran three times in the tray with the panel unopened and once with the regular
overview visible. The fixtures made no CLI calls and quit after the last
sample. Process memory uses `proc_pid_rusage` v4. Idle CPU is the change in
`getrusage` user plus system time over about five seconds, as a percentage of
one core. Ready time runs from entry into `run` to the fixture sample after
native setup in `WhenReady`.

| MyGo | Mode | Ready (ms) | RSS at 7 s (MiB) | Physical footprint at 7 s (MiB) | Idle CPU |
|---|---|---:|---:|---:|---:|
| 0.9.2 | Tray median | 89 | 90.8 | 22.9 | 0.047% |
| 0.10.0 | Tray median | 94 | 91.8 | 23.2 | 0.039% |
| 0.9.2 | Visible window | 101 | 106.7 | 48.4 | 0.057% |
| 0.10.0 | Visible window | 99 | 104.8 | 36.0 | 0.062% |

Window peak physical footprint was 93.7 and 94.5 MiB in the single launches.
The uninstrumented stripped executables measured 11,358,498 and 11,393,666
bytes with Go 1.27.4, `-buildvcs=false`, `mygo_noinspector` and `-trimpath`.
These samples compare short app-only runs. Disk-cold launch, first paint,
interaction, collector, model-service and long-running costs remain unmeasured
in this comparison. A single visible-window sample cannot establish a memory
improvement from the upgrade.

### MyGo v0.10.0 tray resource comparison (2026-11-21)

On 2026-11-21, the same resource fixture compared `54137fe` with `0b270e0` on
the same Mac. Both used the identical MyGo v0.10.0 module and Go 1.27.4. Each
revision ran three times with the tray panel unopened, no CLI child, and an
isolated home. Launch order alternated and every fixture quit normally.
The instrumented tray medians and separate uninstrumented stripped sizes were:

| Revision | Ready (ms) | RSS at 7 s (MiB) | Physical footprint at 7 s (MiB) | Idle CPU | Stripped executable (bytes) |
|---|---:|---:|---:|---:|---:|
| `0b270e0` | 89.5 | 92.4 | 22.4 | 0.037% | 11,393,666 |
| `54137fe` | 87.9 | 92.2 | 22.1 | 0.036% | 11,796,322 |

These short app-only measurements leave first paint, panel use and collector
cost open. They do not establish a change in startup time or idle memory.

### MyGo 1.0 beta account focus

On 2026-12-10, MyGo 1.0.0-beta.10 rendered a three-account quota fixture on
macOS. The virtual list used stable registration keys and a usage signal per
row. A refresh filled in a missing five-hour value and moved its row. MyGo
Automation saw the same accessibility ID and focus on that account. Return
opened its details, a second reading updated the open detail, and Escape
closed it and restored the original row's focus. The fixture used fictional
readings, ran in an inactive window, and closed after the check. The app's own
views, tray lifecycle, and spoken VoiceOver still need acceptance on MyGo 1.0.

A headless comparison on the same Mac used the Overview at `cb3de738` with
MyGo v0.11.1 and a separate row fixture on MyGo 1.0.0-beta.10. At 360 and 450 DIP
in light and dark appearance, the account rows had the same vertical spacing.
The fixture kept a long account name, a reached 5h window and a weekly-only
row visible. Refresh preserved the focused row as its numbers changed. Escape
and Back each restored focus from the account details. `mygo vet -json` on the
beta fixture reported no Go or native UI diagnostics. This comparison covers the
tested row layout and keyboard journey. The full Overview remains on v0.11.1.

An offline migration of the Desktop module at `fd5665bb` built on v0.11.1.
With v1.0.0-beta.10, `go build -gcflags=-e ./...` first reported 2,541 errors
in the Overview package. Running beta.10's `mygo migrate-ui -write` in a
second copy reduced that count to 439. The remaining work includes input
handlers, focus, timers and changes in when a view evaluates branches and
loops. The beta build stopped in Overview before checking the root package.

On the same beta, a headless command palette using `ui.DialogBase` and
signals retained Japanese labels, the Close icon and focus restoration.
The fixture ignored Enter repeats after IME confirmation and Escape repeats
after the palette closed. The comparison with beta.10's built-in
`ui/command.Palette` found that it lacks a Close control, runs a command on the
Enter repeat after IME confirmation, and drops restored focus on an Escape
repeat. The fixture passed `go test -race` and `mygo vet -json`. Native IME and
focus in the real tray panel, account actions and theme parity need separate
checks.

### Paired MyGo tray fixtures

On 2026-12-10, the same Mac ran separate menu-bar fixtures for MyGo v0.11.1
and v1.0.0-beta.10. Both used two fictional quota rows, the same timer schedule
and Go 1.27.4. Each mode ran three times per build. The panel either stayed
closed or opened and hid without taking focus five times, with a new reading
between each show and hide. All runs exited normally.

| MyGo | Panel | Launch to tray ready (ms) | Physical footprint (MiB) | Idle CPU, one core |
| --- | --- | ---: | ---: | ---: |
| v0.11.1 | Closed | 114.6 | 20.8 | 0.0046% |
| v1.0.0-beta.10 | Closed | 118.9 | 20.6 | 0.0068% |
| v0.11.1 | After five cycles | 571.9 | 33.8 | 0.0094% |
| v1.0.0-beta.10 | After five cycles | 146.2 | 41.6 | 0.0101% |

Values are medians. First launch with the panel closed took 2,152.6 ms on
v0.11.1 and 563.1 ms on beta; those runs did not control OS caches or concurrent
activity. CPU was measured over five idle seconds after the updates. The beta
executable was 9,671,680 bytes, 5.7% smaller than the stable fixture's
10,252,896 bytes. The beta's view binding observed all five updates per cycle
run. The stable view callback recorded none in these inactive runs, so the
cycle results cover AppKit show and hide and resource use under different
rendering work. Physical repaint and full-app beta parity need separate checks.

### MyGo 1.0 beta full-app comparison (2026-12-11)

On 2026-12-11 the same Mac compared the full Desktop app built from `main` at
`125f53b3` (MyGo v0.11.1) with the beta trial at `5e10828d`
(v1.0.0-beta.10, account list in the 1.0 form, other screens in the
compatibility layer; the trial's final commit is `284ac954`). Both ran the built-in synthetic overview from a plain
`go build` executable with a temporary HOME, `KAE_LANG=en` and no CLI. Each
copy carried the same uncommitted one-line marker after `StartOverview` in
`WhenReady`, because the release readiness marker needs the bundled CLI.
Runs alternated between the builds. Load averages were recorded around each
run, and the table keeps runs that started with a one-minute load of 8 or less
on this 10-core machine.

| Build | Panel | Runs | Launch to ready (ms) | Idle CPU, one core | Physical footprint (MiB) |
| --- | --- | ---: | ---: | ---: | ---: |
| v0.11.1 | Closed | 4 | 105.1 (89.1–113.0) | 0.067% (0.000–0.233) | 26.5 (25.8–26.5) |
| v1.0.0-beta.10 | Closed | 3 | 105.7 (102.5–179.6) | 0.100% (0.000–0.167) | 27.2 (26.1–27.3) |
| v0.11.1 | Overview open | 3 | 126.7 (126.4–172.7) | 0.100% (0.033–0.400) | 45.0 (40.0–53.8) |
| v1.0.0-beta.10 | Overview open | 3 | 137.2 (111.1–220.1) | 0.133% (0.033–0.933) | 39.8 (39.0–42.3) |

Values are medians with the range in parentheses. CPU was the process CPU time
from two to thirty-two seconds after ready; `ps` reports it in 10 ms steps, so
the earlier five-second window would only resolve 0.2% of a core. The footprint
is `footprint -f bytes` at thirty-two seconds. The first launch of each build
in the session, with OS caches not controlled, took 650.8 ms on v0.11.1 and
619.1 ms on beta.

Packaged with each version's `mygo build -skip-dmg -skip-notarize -sign -`
(no bundled CLI, three identical builds each), the app measured 15,799,549
bytes on v0.11.1 and 17,847,725 bytes on beta, with executables of 14,928,928
and 16,977,104 bytes and `ditto` ZIPs of 7,005,139 and 7,737,827 bytes.

MyGo Automation drove e2e builds of both versions with the same fixture. Each
account row kept its accessibility ID through the command palette, opening and
closing its details and a demo refresh. Escape from the details returned focus
to the row on beta; v0.11.1's Automation does not report focus. The v0.11.1
Overview showed its refreshing status and stale row labels while the demo read
ran; three beta refreshes finished before the next snapshot. Light Overview
captures matched apart from the two header actions, which sat about 6 points
further right on beta. In the dark appearance, beta drew a focus ring on the
control that kept focus after the palette and appearance choices, and dimmed
the app mark and the selected filter while its window was inactive; v0.11.1
showed neither. Selected account rows and filters read as checked on v0.11.1
and as selected on beta. The comparison covers the synthetic overview and App
settings, not the tray lifecycle, connected CLI data or spoken VoiceOver.

### Pinned Desktop build and placement

A separate stable baseline measured the release-shaped v0.11.1 app built from
`3a9f662e` and installed from the generated declaration. The arm64 app and ZIP
measured 32,983,239 and 13,047,982 bytes. In three local-only runs with the
panel closed, time from process launch to the menu-bar readiness marker was
1,237, 149 and 140 ms. At seven seconds, the app's median physical footprint
was 29,541,552 bytes. The change in app CPU time from two to seven seconds
rounded to 0.000% of one core in each run. The measurement includes the tray
startup and excludes CLI child resources, a visible panel and provider
requests. The readiness boundary differs from the earlier MyGo tests.

The v0.11.1 placement fixture behind `727a6395` used two synthetic displays.
Showing the already created flyout after the tray anchor changed left its old
frame in place. Updating the anchor while hidden moved it to the new display
before show. An inactive AppKit fixture reused the same window through open,
hide and reopen, confirmed the window stayed non-key, and then quit. The
synthetic fixture exercised the two-display geometry. Physical clicks on two
monitors remain a separate acceptance check.

An inactive Japanese AppKit build from `c2efdd12` rendered the connected
Overview from a fictional CLI at 5h 61% and 7d 26%. MyGo Automation opened
and dismissed the command palette, read re-login status and returned to the
same quota readings. It then opened Management, selected the dark appearance
and returned to Overview with focus on Settings. The palette's opener also
regained focus after Escape. The application and its CLI child exited;
the fixture used no account mutation commands.

### Compact management and credential dates (2026-11-18)

The management change adopted as `c1764d6` was compared with 20 fictional
bindings, English and Japanese, text scale 1.5 and widths 360, 450 and 820 DIP. Reaching settings took 20–32
scrolls of 250 DIP with expanded bindings and 2–5 with the collapsed disclosure.
In the native inert journey, selecting the twentieth binding collapsed the
section, brought the explicit read action into view and focused it. The fixture
CLI log stayed empty before that action; pressing Return then issued only the
existing account, binding and place reads for the chosen directory. Previous
results retained their original scope until the replacement read. The window
closed normally. This does not verify VoiceOver or real filesystem/credential IO.

For saved-credential deadlines, the comparison behind `4344ebd` found that a
separate date line increased some tested row heights by 17–21 pixels. Putting the date inside the existing re-login badge retained the
baseline row heights across 24 fixture conditions. The visible date depends on
the supplied expiring classification and recorded deadline; full local timestamp,
offset and saved-account scope remain in accessibility metadata and details.
These are headless layout checks and image inspection, not live expiry validation.

### Native session-navigation clicks (2026-11-18)

The Japanese macOS prototype built from the runtime changes in `64dab2a` and
`f4466bd` opened as a normal window with an inert CLI. Computer use clicked
the Codex filter, Sessions, the explicit session read, and two rows sharing a
session-tree ID. Each detail showed the correct thread ID and working directory.
The Back button and Escape restored the respective row's focus. Returning to the
overview restored the Codex filter and the Sessions button's focus. The settled
wait remained visible on return and disappeared at expiry. This exercised the
native window and focus with synthetic metadata. The menu-bar panel and real
providers were outside this check.

### Native re-login and wait visibility (2026-11-29)

In a Japanese normal-window trial with an inert CLI, the overview re-login
button opened the selected account. The update button appeared only after
reviewing the shared store, alongside the separate temporary-login check.
Returning focused the same overview button. A fixture session displayed its
input wait before activity in the list and detail. The overview wait preview
showed the project and wait reason. Narrow headless tests covered competing
project names and retained short IDs. The Japanese session detail showed the
full project name and put the unknown work theme and input wait before activity.
The Session identifiers disclosure revealed the full reference and working
directory. Headless tests covered Japanese and English at 360 and 450 px,
and kept the subagent identifier inside the disclosure. These trials used
fictional data.

Headless tests of the collection controls and demo Project display covered
Japanese and English at 360 and 450 px. During collection the focused Stop
action stayed above the hint about changing the Codex source. After stopping,
the hint cleared. The demo Storage paths disclosure exposed the recorded
fixture paths and their status.

The Tool list placed the recorded selection before sessions in CLI-connected
and demo views at 360 and 450 px in English and Japanese. The direct Sessions
entry retained its read action within the initial viewport at 360 px with
1.5× text scaling. The Herdr fixture displayed its reported `blocked`
state in both languages without displaying managed Codex approval or input
waits.

The overview used one visible stale label for two retained quota windows and
kept the percentage and recorded reset for each. The English and Japanese
360 and 450 px fixtures exercised the grouped label. The official quota test
aged one window before the other and kept the per-window marker until both
were stale. Ageing the result issued no further CLI request.

### Native renewal consent and pending-account review (2026-12-03)

The macOS fixture at `8bc7cd63` used the MyGo v0.10.0 automation plugin on
a private Unix socket. A temporary build showed the Japanese tray panel
without keyboard focus. The inert CLI received only the selected tool's
first-use enable or decline request. With a fictional pending browser
approval, the overview marked the affected account and opened that
account's re-login guide. Its primary action issued the matching
`relogin --scope shared-config --dry-run` for both providers. Continuing in
Chrome passed the reviewed profile identifier alongside the same account
and scope. The panel displayed completion after each provider's expected
fixture response and refused a Claude response with Codex preservation
metadata.

The temporary app opened the panel programmatically and showed the
management window without requesting focus. The checks cover the native
controls and CLI routing with synthetic responses. Opening the shipped
tray item, saving live consent, and completing a live renewal from that
build remain separate checks.

### Native account attribution and switch clarity

Japanese and English fixture renders at 360 and 450 px put the unverified
Claude quota below the account rows. Opening it revealed its usage without
changing the account row. Expiry transferred focus to the selected filter;
a later record left focus there. The independent official-check control retained
its behavior. The switch review and readback distinguished shared and isolated
session effects at both widths with 1.5× text. The trials used fictional accounts.

### Claude statusline composition and forecast comparison

On macOS the existing Claude status line forwarded its callback to `kae` as
well as rendering its terminal status. A previously cache-only registered
account acquired an account-owned local reading on a normal callback. Other
registered account rows and the legacy shared reading retained their previous
sources. The verification used the cached-only account listing; it issued no
provider request. Isolated Bash fixtures retained identical terminal output
and legacy cache contents with both windows, one valid weekly window, an
unrelated display parsing error, no quota and a stalled optional helper.

The offline estimator comparison replayed fixed sequences with the Go estimator
and the clauth Rust rate fit. With observations ten minutes apart, steady usage
produced the same estimate in both fits when both received the raw observations.
Adding clauth's single-window history bridge shortened its predicted time in that
fixture. After a known stop, its raw fit still predicted exhaustion at the next
read. Kagikae marked the series unstable. It also withheld numbers after a
changed reset boundary without a corroborating drop. These results cover the rate
fit and the bridge input, separate from clauth's UI and collection gates. They do
not establish real-provider accuracy.

### Native Herdr row to Codex saved activity (2026-11-18)

The Japanese normal-window build used an inert CLI and a fixture-only Codex
store. Computer use selected the Herdr source, explicitly read its observation,
then opened saved activity from the matching session detail. The saved command
request and coverage gap appeared after the load without another action. The
Herdr status and observation time stayed visible. Back restored focus first to
the saved-activity action and then to the Herdr row. A fresh process with a
filename match but a different embedded session ID kept the Herdr observation
visible and showed unavailable history, omitting the other file's activity.
Hiding and showing the app returned to the session detail with the saved records
closed. The window checks used synthetic records.

A separate read of the genuine calling Herdr pane returned one available
observation with a reference matching the current Codex launch ID. The check
reported only availability, scope, row count and the match result. It did not
open saved activity from that pane.

On 2026-11-22, a MyGo in-process trial on clean candidate `3025f3e` used the
genuine caller context for both sources. One explicit CLI read returned one
matching live Herdr row with authentication unknown. Opening the detail did
not read the Codex store. The explicit saved-activity action ran one bounded
read of the same current caller and produced a partial activity projection.
The Japanese view displayed its observation-gap marker. Back disposed the
reader and restored focus to the detail's activity action in the tester.
The receipt retained only status and reason codes, counts and outcome flags.
The fixture used the bounded direct reader with generation disabled.
The packaged index and physical desktop were outside this trial.

### Native Herdr manual source

The native app and CLI built from `e123432` were launched directly from the
current task's genuine environment, without assigning caller variables. In the
normal management window, selecting Herdr left the observation unread; the
explicit read returned available with a matching launching-session reference,
the project directory, observation time and unknown authentication. Herdr
reported `blocked`; this is not a Codex approval classification. Returning to
the managed source cleared those rows. Its explicit read returned unavailable
for the real-home endpoint, not evidence that this running session lacks a server.
No server/session was started, resumed or restarted by either read.

On 2026-11-22, a MyGo in-process management fixture and CLI based on `99af837`
used the inherited caller context, the installed Herdr 0.9.5 binary and an
isolated HOME and XDG roots. Selecting Herdr left the source unread. The
explicit read returned a matching caller, and opening the Japanese detail
showed its reported working directory and status with authentication unknown.
The detail caused no second request. The check retained only outcome flags and
counts, and it did not read saved activity or use the physical desktop.

On 2026-11-22, a signed AppKit fixture on `4311feb` used the inherited caller
context and the built CLI to read the matching live Herdr pane. After one
explicit read, the fixture set the display clock relative to that observation
and requested a redraw. At 59 seconds the Japanese list exposed the reported
status. At 60 seconds the list and detail exposed that same status with the
stale marker. The receipt retained the status value, outcome flags and counts.
The window stayed inactive and closed normally. The fixture covered status
expiry with a requested redraw.

On 2026-11-23, a signed instrumented Japanese Management window used the
built CLI and inherited Herdr caller context for the running Codex task.
Selecting Herdr left the list unread. An explicit read returned one row
with the caller's session reference and project directory name. A
semantic press opened the row and a separate press opened the saved
activity with the pinned index helper. The published projection contained
131 rows. Back returned to the same session detail. The window remained
inactive and unfocused at the sampled stages and closed normally. The
receipt retained only outcome flags and the row count. It did not exercise
VoiceOver, account attribution, or another session.

A separate inert normal-window launch omitted the caller variables. Its Herdr
selection showed the missing-context notice; the explicit action returned
unavailable and the fixture's Herdr command count stayed zero. A delayed fake
Apply then exercised ordinary Quit: the app remained alive and opened management
with the running operation and conflicting reads disabled. After completion,
the result remained visible and collection resumed. A new Quit request then
completed with verified process exit; its owned watch reported stop and exit.
Only the private fixture state changed.

The menu-bar fixture's flyout could not be obtained by the automation tools,
including after the operator opened it. Their window/owner lookup timed out;
this does not establish an application failure. That run left tray hide/reopen,
full Tab traversal and VoiceOver unverified. The normal-window checks do not close
those items or prove automatic monitoring, live-account mutation or an externally
attachable Codex app-server endpoint.

After the scope-label correction, native and CLI builds from `4afd9c2` were
launched for real-data menu-bar use. Process metadata confirmed one native app
and its owned `quota watch --json` child. The icon's on-screen visibility was not
verified by the automation tools. No real-account switch preview or Apply ran.

### Automatic overview and previous-period records

The native candidate `8becdf7`, using MyGo v0.9.2, was opened in an isolated
normal window against an inert CLI fixture. Without pressing manual refresh,
the account overview appeared from the opt-in watch. Stopping collection ended
its owned child and retained display data. A separate launch with a saved stop
preference read only the cached listing and started no watch.

With all fixture periods expired, the compact rows kept the previous percentages
neutral, all account rows remained visible, and expanded details and accessibility
help retained original observation/reset dates. Selecting the same row closed
its details. This is normal-window fixture evidence, not live-provider or tray
hide/reopen acceptance. Candidate `a323c1d` additionally passed the independent
mixed-window regression: an expired five-hour record remains independently
available when the next projection keeps only a weekly window. Retained records
do not restore current capacity or forecasts.

On 2026-11-22, the signed `2628532` synthetic overview fixture exposed the
next-estimate shortcut as an AppKit button. In Japanese and English, its
accessible title included the ETA, window and account. The accessible help
identified the jump and the estimate's same-pace condition. The fixture stayed
inactive and closed after inspection. The trusted external client returned an
application object in place of the window for both this fixture and the
previously successful signed Pin control. VoiceOver speech and navigation remain
open.

The native app and CLI built from `a323c1d` were then launched for real-data
menu-bar use. Agent Desktop could not request quit because its Accessibility
permission was absent. A public AppKit normal-quit request, after matching the
fixed bundle identity and URL, observed the old app exit; its owned watch also
exited. No force termination or OS permission change was used. The replacement
bundle passed ad-hoc signature verification. Process metadata confirmed the
new app and its owned `quota watch --include-local-usage --json` child. That proof
does not establish icon visibility or successful live-provider readings. No
real-account switch preview or Apply was performed.

On `cec1cea`, the indexed bundle passed strict signing verification with
both native helpers. In an isolated home with fictional Claude quota data,
the bundle launched in menu-bar mode and stayed inactive at inspection.
Process metadata confirmed that its owned CLI ran
`quota watch --local-only --json --refresh-stdin`. Normal app termination
also ended that child. The fixture blocked network access and checked
the app's bundle identity and path before requesting termination.
The bundled Apple topic helper also returned an available result for the
fictional read and edit descriptors with networking denied.

On 2026-11-23, the local-only CLI watch emitted an initial real saved-data
snapshot and another after one explicit stdin refresh. Both passed the Native
local-only decoder, and three account readings retained their original
observation times across refresh. A Japanese headless overview identified the
local source and opened Outlook without producing a numerical forecast. The
watch exited successfully on pipe close. The probe kept only aggregate results
and did not exercise remote sampling or an AppKit window.

On 2026-11-21, two instrumented `54137fe` launches used a synthetic CLI child
in separate temporary homes. The model in normal-window mode applied the
initial 30% sample. Its overview accessibility tree still showed the startup state.
The tray case opened the overview, opened Management, hid the overview and
applied a new 45% sample. It used the app's show path to reopen the overview.
AppKit reported both overview windows occluded, including after a normal-window
focus request and after tray reopen. Both checks timed out waiting for updated
accessibility values while occluded. Both app processes exited. The tray check
establishes collection and model update while the panel was hidden.

On 2026-11-23, an ad-hoc-signed AppKit fixture based on `691be56` opened the
ordinary Japanese overview window using accessory activation and an inactive
show. Its CLI child ran `quota watch --local-only --json --refresh-stdin`
against the current local records. An in-process capture succeeded, and the
window's accessibility tree exposed the local-source label and a usage
percentage without UI input. The app was inactive and the window was non-key
at data publication and close. Normal exit reaped the CLI child. The probe
retained aggregate results.

A separate signed fixture on `cb63cbc` opened the Japanese tray flyout through
the app's panel show path after the resident local-only watch published usage.
The fixture used an inactive show for the flyout. Its first capture succeeded
and the accessibility tree exposed the local-source label and a usage
percentage without UI input. The app and flyout were inactive and non-key
at open and close. The fixture quit normally and reaped its only CLI child.

On `f566dd2`, a signed inactive-show fixture used an isolated synthetic watch
to emit 30% and then 45% after the first capture. The same visible flyout
exposed 45% in its accessibility tree and dropped 30% without UI input. An
immediate capture after the model update still matched the first image. Waiting
for the requested MyGo frame to settle before capturing returned a different
image. The panel stayed non-key at the sampled stages; normal exit reaped the
same watch child. Physical menu-bar activation, live provider sampling and
VoiceOver speech require separate checks.

On 2026-11-21, a normal-window trial compared `3d6f0de` with the startup
fallback from `c8b3a1f`. An isolated CLI fixture withheld the first watch result.
The old build waited without starting a cached read. The candidate made one
`ls account --cached-only --json` request after the grace period and applied
the saved 30% reading. The same watch then returned a 45% reading and replaced
the saved result. The fixture sent no user input. It captured the occluded
window only after each CLI response had been emitted to inspect the updated
accessibility tree. Both app processes and their owned watchers exited.

On candidate `775c972` with MyGo v0.10.0, an isolated LaunchServices tray fixture
received its automatic watch snapshot before it had a panel. The harness opened
the anchored native panel through the app's show function, closed the window
through its native close path, and reopened the same instance. The query and
quota outlook survived the round trip, and Escape returned focus to the outlook
control in the test view. The fake CLI recorded one watch process for the run.
The fixture quit normally. In a separate run the native Management window showed
the Account tab, and a MyGo tester drove the switch disclosure and confirmation.
The disclosure sent no command. The fixture recorded one dry run and one explicit
fake Apply with `--no-restart` and exited normally. A repeat run of the tray
fixture recorded that the macOS event-posting preflight returned false. No input
events were sent.

On 2026-11-20, the Japanese demo build from `fe7c51f` passed the macOS tray
interaction checks with Agent Desktop v1.3.1. The app's status item was absent
from the accessibility snapshot. Comparing the menu bar with the test process
running and stopped identified the icon for a coordinate click. The click
opened the Japanese overview. Both the panel's Hide control and a click outside
the panel dismissed it while the same process remained resident. Clicking the
icon again and choosing Open from its context menu each reopened the panel.
Choosing Quit from the context menu removed the process and its window. Full
Tab traversal, VoiceOver and live account changes remain open.

On 2026-11-20, candidate `cd2339a` opened a Japanese normal window with a
disposable fake CLI and the local-only option. The fixture logged one
`quota watch --local-only --json` invocation. A window capture showed the
reached five-hour limit with its weekday and reset time, and a below-limit
weekly meter. Agent Desktop v1.3.1 captured the identified window. Its window
accessibility and focus checks returned `ACTION_NOT_SUPPORTED`. Account detail
input was unverified. The fixture app quit normally, and its watch child exited.

On 2026-11-20, candidate `ff73c44` used the built `kae` with a disposable HOME
and file backend. Claude's fixture windows entered through `kae statusline
claude`. Codex's fixture windows came from supplied rollout records. Both
`kae ls account --cached-only --json` and `kae quota watch --local-only --json`
returned the expected five-hour and weekly readings for shared and isolated
homes of both tools. The reads preserved the input files, usage cache and
quota history. The Japanese normal window started that same `kae` as its local
watch child and displayed four accounts, with Claude's five-hour window and
Codex's weekly window reached. The app and child exited after a normal quit.
Account detail input and live-provider readings were unverified.

On 2026-11-21, the quota collector built from `af82847` generated a numeric
five-hour forecast from synthetic HTTP responses. A Japanese native normal
window received the unmodified snapshot through its owned watch process.
The overview showed the estimate and the outlook opened the same five-hour
period. Expanding the prediction and response disclosure in the view
harness showed the conditional pace and original response time.
With the display clock advanced to the end of the forecast freshness period,
the number and outlook item disappeared while the response time remained
unchanged. The harness opened views through their handlers and closed the
window and watch process. This exercises the wire and presentation with a
fixture. Live forecast accuracy remains open.

On 2026-11-21, an isolated Japanese native harness built from `595a191`
opened both a normal window and the menu-bar flyout. It invoked the account
detail's expiry-check handler and captured the result in each window. The
fixture returned 42% and an active account from the watch, then 99%, an inactive
account and an expiring saved credential from the cached-only listing. The
detail showed the deadline and check time while the overview retained 42% and
the recorded active account. Each launch logged one local-only watch and one
cached-only listing and exited normally. Actual pointer activation and
VoiceOver were outside this harness. A follow-up native run confirmed that
minimizing the window, hiding the app and dismissing the flyout each cleared a
completed check. The view test also confirmed cancellation of an in-flight
read when the window became hidden.

On 2026-11-20, `kae quota history --json` built from `dbc002b` was used to
assess whether the existing machine history could validate the forecast.
The read-only aggregation grouped samples by tool, account, window duration
and ID, and exact reset time. Claude and Codex had observations, but no group
contained both a below-limit reading and a reached reading. No record carried
an `account_generation` value. This history cannot establish arrival-time
accuracy or forecast continuity after a collector restart. No provider request
was made for this assessment.

On 2026-11-21, a build of `3c0b0ee` ran
`kae quota watch --local-only --json --refresh-stdin` with an empty stdin pipe
and recorded-time projection enabled. It emitted one complete snapshot and exited
normally. Grouping accounts by provider and `usage.observation.delivery` showed
one Claude local reading and a cache replay for each provider. The Codex rows
had no local reading or rollout record time. Grouping that day's
`kae quota history --json` samples by tool and presence of `account_generation`
still found no generation-tagged samples for either provider. These read-only
checks establish delivery for the available sources and leave live forecast
validation open.

The synthetic shared-switch regression for `fb76a2b` reproduced relabeling
after an identical Claude timer callback on the prior writer. The candidate
kept the same private record and modification time, preserving the outgoing
account assignment. Changed windows followed the existing shared-home rule.
The receiver still reported unknown observation timing. Path fixtures checked
that the comparison uses the existing write destination even when the input
includes a symlink and `..` or ends in a slash.

On 2026-12-10, an isolated AppKit window opened the re-login list through
MyGo Automation. It consumed an older `ls account --cached-only --json`
reading after a newer watch reading. The original receipt times differed
within the same second. Returning to Overview lost the five-hour value on
`6dbf344a`; `ba666607` kept both window values at the watch reading. The
harness used fictional accounts and a non-activating test window. Each run
closed its window and ended its owned CLI.

An inactive AppKit switch fixture at `8f70ebf0` received one initial watch
report and then one after the fictional global switch. The first post-switch
report's selected five-hour value replaced a 49% replay with 50%. An
unusable seven-day history entry did not change the displayed 41% weekly
reading. The CLI fixture log contained the preview, Apply and the two watch
starts. The older `ee9607e3` run held both values at 49% and 41% through
the same sequence. Both apps exited normally. A separate settings journey
on `8f70ebf0` verified the aligned 34-DIP retry icons. Each issued one
provider-specific read-only status request and stayed within the isolated
application.

An inactive AppKit fixture on `0f786dbc` kept the five-hour and seven-day
values for two fictional Claude accounts, one selected and one unselected,
while each read was pending. A manual refresh and a hide/reopen through the
native window lifecycle each sent one request to the same watch process.
Each response replaced both displayed values for both accounts. The fixture
called the normal window hide and reopen handlers through a scratch overlay
and left desktop focus with the previous application. On `dcff0ae5`, the
manual path kept both values during the read and exposed the refresh status
and source explanation once each in MyGo Automation's accessibility tree.

On 2026-12-10 the staged CLI (`086147ab`) read the installed accounts'
local usage twice through `kae quota watch --local-only --json --refresh-stdin`.
The initial snapshot and explicit refresh returned the same per-account usage.
An isolated Japanese AppKit overview (`dcff0ae5`) displayed a replay of the
CLI's refresh snapshot with account aliases. MyGo Automation checked every
displayed usage percentage.
All eight windows matched across the five Claude and Codex accounts. The two
Codex rows omitted the absent five-hour window. The fixture app exited normally.
This checks the display of locally recorded usage for selected and unselected
accounts. Provider freshness and session authentication were outside this run.

### Codex quota notification schema preflight

On 2026-11-20, `codex app-server generate-json-schema --out <temporary-directory>`
from installed Codex CLI 0.169.0 generated the V2
`AccountRateLimitsUpdatedNotification` schema. The notification requires
`rateLimits`. Its snapshot has quota and plan fields. Its window schema has
`usedPercent`, `windowDurationMins`, and `resetsAt`. The notification, snapshot,
and window declare no account or workspace identifier. Schema generation opened
no App Server connection.

On 2026-11-20, a disposable Codex 0.169.0 App Server with no account login ran
two turns against a loopback model fixture. The fixture reported 37% and 54%
usage in that order through Responses headers. A separate loopback proxy recorded
and refused outbound attempts. The trial used a temporary home and
repeated the scenario over loopback WebSocket and a custom Unix socket.
Both transports produced the same results through 300 ms after the second
turn completed:

| Client | Usage notifications |
|---|---|
| Started and ran the thread | 37%, 54% |
| Initialized, then resumed that thread after the first turn | 54% |
| Initialized, listed loaded threads and read metadata for that thread | None |
| Connected without initialization | None |
| Resumed the thread and opted out of `account/rateLimits/updated` | None |

The resumed connection also received the second turn's item and completion
events. The opted-out client received the completion event, confirming it
participated in the second turn's notification stream. These results cover
synthetic model-response notifications on a new fixture server. They establish
neither real-daemon behavior after connecting nor account identity across
login changes. The clients sent no auth API or quota request.

On candidate `6f493fd`, an isolated fixture opened the native Management window
on its settings view and drove collection controls through a MyGo tester. Both
launches shared a temporary preference directory. The first run stopped the
watch and quit. The second initially requested only the
cached listing. Explicit Resume started one new watch. Canceling deletion left
it running. After explicit confirmation, the fake clear recorded that its owned
watch PID had already exited. The generic failure appeared in the test view,
the raw fake diagnostic stayed out of the UI, and collection was stopped. Both
launches quit.

On candidate `5b80fca`, another isolated native window received no watch stream
from its fake CLI. The app loaded a cached listing and showed that collection was
unavailable. A MyGo tester activated manual refresh. The next listing replaced
the cached value, collection remained unavailable, and the fixture quit.

### Narrow subscription listings on the local CLI (2026-11-24)

`mise run install` installed the local CLI from `5a50a3e0`. Its completion
refresh step exited successfully. The active local-build receipt matched the
destination and the installed executable digest. Go build metadata reported
that revision with `vcs.modified=true`. The tracked worktree was clean.

The installed executable ran bare `kae --full` and `kae ls --full` on
Japanese pseudo-terminals at 52, 80 and 120 columns using a disposable account
and statusline data. Both commands showed adjacent percentages and countdowns
with separate labeled dates at 52 and 80 columns, and the table at 120.
Parsed `--full --json` output matched the previous build in the same fixture.
The repeat blocked network and real keychain access.

### Native local quota outlook with existing readings (2026-11-23)

The installed CLI's local-only watch returned an unassigned shared Claude
reading and a Codex local reading. A signed, non-activating macOS fixture used
the production Native local collector with that CLI. The Japanese Overview
showed the shared Claude card and distinguished the file update from the
unknown measurement time. No Claude account row took ownership of the shared
reading. In the below-limit case, opening Outlook showed no recorded limit
with a known reset time and offered no numeric forecast. The fixture closed
its window and drained the watch. This covers existing local records and the
UI fallback; it supplies no evidence of a new provider observation or of
forecast accuracy.

On 2026-11-24, a signed Japanese Native fixture on `49fb08f7` used its own
local-only collector with the installed CLI. The real shared Claude reading
appeared in All and the Claude filter. It disappeared under the Codex filter.
The accessibility description reported an unknown measurement time, and the
reading remained separate from account records and forecasts. The regression
test also covered the Claude filter without a registered Claude account,
including concurrent keyboard movement at the last window reset. When the
record reappeared, the focused filter stayed in place.
The real-data fixture closed its window and its one owned watcher without
activating or taking focus.

Later on 2026-11-24, the local-only CLI watch from `08a684d6` saw both
shared Claude windows. An external write changed the selected file's
metadata while the same watch was running. A newline refreshed the
snapshot in 189 ms with the newer file timestamp and the same window
values. The time basis remained unknown, forecasts stayed empty and cache
and history contents, inode and modification time matched before and
after the refresh. The watch exited successfully at stdin EOF. The
probe did not identify the writer or the quota measurement time.

On 2026-11-26, a CLI candidate based on `6b0f2509` with the quota trend
code in `3d3d19c0` collected fresh account-attributed Claude and Codex
readings. The same-window trend points ended at the corresponding observed
percentage and client response time. In the follow-up watch, the initial tick
replayed cached results and later ticks sampled both providers. Claude's
weekly window remained at the limit and its sampled five-hour window had no
usable reset deadline. Codex's sampled weekly windows went from flat or
unstable to flat by the final tick. Both watches exited successfully without
a numeric ETA. An estimator probe based on `e4d5c2ca` replayed the retained,
generation-bound account samples and also yielded no numeric ETA for either
provider.

Later on 2026-11-26, an instrumented CLI based on `7f261a7d` sampled one
active Claude account after its saved login was recaptured. Three successful
responses in one watch showed 64%, 74%, and 78% for the same five-hour window
over about 20 minutes. The last response produced a conditional ETA of
1,890 seconds. A Japanese AppKit fixture using the Native overview at that
revision rendered the live five-hour reading and forecast in a redacted,
single-account snapshot.
The accessibility tree showed `上限目安 ~29m` when checked after the countdown
had aged, with the same-pace condition and the observed 64% to 78% trend.
The fixture remained inactive and unfocused and closed after the check.
This verifies the conditional display from real account data.

On 2026-12-08, `mise run install` placed and started candidate `34e8c213`.
Go build metadata and byte comparison matched the installed CLI and the app's
bundled CLI, and the installer received the app's menu-bar readiness signal.
A native rendering test read redacted output from
`kae ls account --cached-only --json` on that installation, with
`KAE_QUOTA_OVERVIEW_HISTORY=1` and `KAE_CLAUDE_STATUSLINE_HISTORY=1`.
It rendered the previous Claude weekly percentage beside the reset countdown,
an independent Claude five-hour reading and the retained weekly readings for
both Codex accounts. The previous Claude weekly value left its tray gauge
unknown. This measures installed-CLI data through the native renderer.
The desktop tool observed the background process.

A follow-up on `0d06cf40` connected the shared-store fixture's actual watch
JSON to the native decoder. After the first successful sample, a request
failure replayed its two windows. The Overview and tray retained both values
at the original observation time. The native regression includes a replay
whose receipt time has been truncated to seconds. The cached observation
does not produce a new forecast sample. The fixture used fictional account
data and exercised the watch-to-display boundary.

### Codex official live quota read (2026-11-23)

On candidate `aa55518`, the real-home managed control socket was absent.
The requested real-account check used installed Codex CLI 0.171.0 as an owned
`codex app-server --listen stdio://` process, with an empty working directory
and the existing Codex-managed login. The client sent `initialize`,
`initialized` and one `account/rateLimits/read`. The official endpoint returned
a nonempty `accountId` and one current quota window. Closing the pipe ended
the owned server. The client retained only aggregate results. The test did
not measure Codex's internal refresh behavior, match the returned identity to
a kagikae registration, or feed the response into forecast history.

The same CLI generated the V2 schemas in a disposable home. The
`GetAccountRateLimitsResponse` schema describes optional `accountId` as
“Account associated with this usage snapshot, when supplied by the backend.”
The notification schema still only contains `rateLimits`. Its snapshot and
window definitions carry neither account identity nor an observation timestamp.

A disposable-home schema generation on Codex 0.173.0 included experimental
fields. `GetAccountRateLimitsResponse` still contains `accountId` and
carries no quota-response user or session identifier.
The `chatgptAuthTokens` login variant is marked for internal OpenAI use.
This inspection generated schemas and made no requests to an App Server.

A separate confined Codex 0.173.0 trial used scratch homes with an empty
refresh token and with a full fictional grant. The App Server exited with
`Operation not permitted` before answering `initialize` in both cases.
The confinement controls denied access outside the fixture and permitted
the fixture's loopback port. Neither run reached the quota endpoint or
changed its credential file. This leaves access-only quota reads unverified.

On candidate `93e6d3e`, a follow-up bracketed the official quota read with
`account/read` requests using `refreshToken: false`. Both reported the same user
and workspace. The quota response's `accountId` matched that workspace. A
disposable executable reused kagikae's configured secret backend and strict
Codex quota-login parser for the registered captures. Both Codex registrations
had coherent user and workspace claims. Exactly one matched both live values.
The trial kept identifiers and payloads in memory and recorded aggregate counts.
It ended the owned app-server. This establishes a unique registration for the
observed account. A same-workspace user change within the quota call remains
an open attribution case.

On 2026-12-08, a confined stock Codex 0.173.0 default daemon served an
explicit App Server quota read while two ordinary terminals remained open.
The surrounding account reads agreed on user, workspace and official origin.
The quota request used the same fictional login, and its response named the
workspace and returned both fixture windows and reset times. The credential
file and its revision stayed unchanged, and the provider observed no OAuth
exchange. The official stop retired the fixture daemon, socket and lock.
This covers a healthy ordinary connection against the loopback provider.
The ordinary daemon route remains a trial. Its `initialize` can set the
originator of later threads when the daemon has no initialized terminal.
In [0.173.0](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/app-server/src/request_processors/initialize_processor.rs#L121-L187)
and [0.174.0](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/app-server/src/request_processors/initialize_processor.rs#L121-L187),
an originating client also sets a process-wide User-Agent suffix, even
after another terminal has connected. A successful WebSocket initialization
can schedule workspace discovery before the caller can check store ownership.
See the [connection initialization](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/app-server/src/lib.rs#L1249-L1269)
and [workspace routing](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/app-server/src/request_processors/account_processor/workspace_routing.rs#L223-L249).
The shipped quota command retains the managed and standalone routes. The
ordinary daemon needs a connection with its own client name that preserves
process metadata and lets the caller check ownership before provider work.

On 2026-12-08, a confined stock Codex 0.173.0 fixture used the default file
store in an isolated home. A stock `exec --no-daemon` turn used the original
fictional grant. Discarding a staged replacement left that file unchanged,
and a new invocation still used the original grant. After an atomic
same-account replacement under the native file lock, stock
`exec --no-daemon resume` reopened the original thread and used the new grant
for its loopback request. The replacement stayed unchanged, and the fixture
saw no OAuth exchange. This checks a reopened conversation with the new
credential.

A separate 2026-12-08 stock 0.173.0 stdio run held the original grant's
refresh response at the loopback provider until after a same-user,
same-workspace replacement under `auth.lock`. The replacement bytes and new
login-owner ID survived the delayed refresh. The already-open server
completed another turn on the original thread with the original access
token. The trial checked that the child could use only the fixture provider
and could not access the real home or Keychain. This bounds the evidence to
disk persistence and the observed request behavior of the stock client.
Live browser cancellation and coordination with ordinary login writers
remain acceptance cases.

A 2026-12-08 stock Codex 0.173.0 file-store trial paused
`codex logout` at the loopback provider while it revoked a fictional grant.
A same-account replacement was written and read back under `auth.lock`
and `auth.json.lock`. The replacement survived in the control, where no
logout ran. After the trial released the revocation response, stock logout
exited successfully and removed the replacement file. The disposable home
contained no daemon artifacts. The result shows that reading back a
replacement under both locks cannot establish that a prior logout has
settled. See [logout and file removal](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/login/src/auth/manager.rs#L1024-L1049).

In confined macOS trials on 2026-12-08, stock Codex 0.173.0 served a
conversation from its default file-backed login over stdio. The browser
login RPC returned its authorization URL without opening a browser. After
`account/login/cancel`, the store was byte-identical and the next request on
the original thread used the original login. The fixture saw no credential
exchange. A separate trial completed the local callback and success redirect
after the original turn had completed. The server saved the new login for the
same user and workspace with a different login-owner ID. The original thread
and process used the new login on the next request.

When the fixture held an existing model request open, completing the same
browser flow failed that turn with `application network permission was revoked`.
The server still reported successful login. There was no browser, provider
egress or real credential access in these trials. They exercised the stock
browser RPC on an owned stdio server. Admission of new turns by other clients
during approval and connection to an existing default daemon remain separate
checks. See the [browser login RPC implementation](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/app-server/src/request_processors/account_processor.rs#L674-L746).

A follow-up on 2026-12-08 used the same stock version with a private loopback
WebSocket and separate RPC clients. After the first client started browser
login, the second reached the fixture provider under the old login while
approval was pending. Completing the synthetic callback saved the new login
and failed the second client's in-flight turn with
`application network permission was revoked`. The next turn on that
client's same thread used the new login on the same server process. The
fixture blocked real home, Keychain and provider access. This covers admission
and failure across connections on the stock App Server. Discovery of an
existing ordinary daemon and attachment from the terminal UI remain separate
checks.

The command candidate based on `98ba111` ran `kae quota codex --json` using
installed Codex 0.171.0 and an existing login. The first strict envelope refused
the installed server's notifications with additive metadata. Ignoring bounded
one-way notifications permitted the public command to exit successfully with
one registered account and one current quota window. The receipt kept only the
exit code and aggregate results. A fresh binary built from `3c291f56` also
returned a window after matching the live login to a registered account.
The older installed `kae` on this host refused the subcommand.
The command race fixture separately refused
a duplicate registration before quota dispatch and withheld the reading when
the user changed between the surrounding account reads.

The Native candidate based on `735ec20` opened a signed Japanese AppKit
fixture without activation. A fixture watch supplied a resident comparison
reading. Before the explicit in-process accessibility action, opening the
registered Codex account detail made no official call. Pressing the action
ran the real `kae quota codex --json` once and rendered its matching result in
the detail. The resident reading stayed visible independently. Collapsing the
detail removed the official card, and normal quit reaped both owned CLI
processes. Focus remained unchanged at the sampled stages. The fixture kept
aggregate evidence and did not verify physical menu-bar or VoiceOver input.
An earlier inactive-window run exposed MyGo's occlusion signal as an
immediate cancellation. The successful run used native hide and close events
to end the official read.

A disposable loopback fixture sent `account/rateLimits/read` on Codex 0.171.0
after initialization. With a fictional login whose access token expired in an
hour, the local quota endpoint received one request and no renewal request.
With 30 seconds remaining, it received one quota request and the local token
endpoint received eight rejected renewal requests. Both quota calls succeeded.
The login file was unchanged because the fixture declined renewal. With the
longer-lived login and a quota response of `401`, the quota call failed without
a renewal request. The fixture used no real account or external endpoint.

### Codex quota rollout evidence

On 2026-11-21, installed Codex 0.169.0 ran through a Unix socket in a disposable
home with no account login. Its model endpoint was a loopback Responses fixture.
The observer read only generated fixture rollouts. The original thread logged
five `token_count` records with parseable timestamps and increasing ordinals:

| Response | Recorded usage | Recorded reset |
|----------|----------------|----------------|
| Initial | 37% | Original deadline |
| Changed | 54% | Original deadline |
| Flat | 54% | Original deadline |
| Missing quota headers | Unavailable | Unavailable |
| New reset | 54% | New deadline |

Both 54% responses on the original deadline had their own record. Rereading
unchanged rows across turns preserved their timestamps and ordinals. The
observed records carried no account or workspace field in their quota
metadata. A persistent fork had one quota record from its new 63% response.
Reverting the original paginated thread before its third turn produced a new
rollout for the same thread. Its new 71% response had ordinal 26, below the
original file's last quota ordinal, 38. The fork and revert rollouts contained
no inherited quota records in this trial. After shutdown, an unrelated fixture
append advanced the file's modification time with no change to the quota rows.

In the same paginated revert fixture, the new filename carried a distinct
rollout ID and the session metadata kept its original thread ID. Its
`history_base` named the original rollout and the exclusive byte position
recorded after the second turn. The pinned
[HistoryPosition definition](https://github.com/openai/codex/blob/35145aba212e923f987ccefaf9086ceba31e3b7c/codex-rs/protocol/src/protocol.rs#L3491-L3504)
describes the referenced rollout as an immutable prefix.

The fixture received seven loopback model requests. Its separate proxy refused
three requests. Real subscribed account and workspace attribution remains
unverified.

On 2026-11-21, a separate Go overlay used synthetic files and the existing
bounded rollout reader to test identifying the selected line. Appending an
unrelated record slid the tail boundary and kept the selected line's absolute
byte position. Appending an identical quota record moved that position. The
fixture gave position evidence only to complete newline-terminated records.
The existing reader detected replacement during a read. A later read of the
replacement could select the same position on a different file. The trial
covers local record identity within an append-only file, with attribution and
continuity across rollouts still open.

A separate synthetic filesystem trial on the same date compared an append
with a truncate-and-regrow operation on the same open file. With controlled
modification times, both operations could yield identical device, inode, size,
modification time and byte position observations. A digest of the last known
line exposed a change to that line. When the rewrite preserved that line and
changed earlier bytes, the bounded observations still matched the append, even
through an open file descriptor.

A follow-up filesystem-only fixture modeled the `cec57c8` comparison and
hashed the whole prior prefix. It
detected a middle rewrite outside both bounded comparison regions. A
truncate-and-regrow that restored the exact prior bytes passed even the full
prefix comparison through the original descriptor. The fixture compared
local file contents and identity. Writer lifecycle and account attribution
remain open.

For a follow-up resume trial, the isolation control reached both fixture
endpoints, refused unlisted TCP and Unix sockets and bound the fixture Unix
socket. The Codex process exited with an operation-permission error before its
listener was available. The standard-input/output transport started Codex
0.169.0 under the same isolation controls with a loopback model fixture and
an empty credential store.

On the same connection, `thread/resume` kept the rollout byte-for-byte.
EOF stopped the first server. The thread was unloaded at the start of the
second process. Resuming by ID preserved the same rollout path, device and inode
and its exact byte prefix. Later turns extended that prefix and added their
quota records. Both server processes exited successfully. This trial compared
snapshots of one ordinary rollout.

A second confined stdio trial reverted the thread to its second turn and
found a distinct rollout with the same thread ID. The new `history_base`
pointed to the original rollout at the exact retained prefix. After restarting
the server, resuming by thread ID kept the new rollout's path, file identity
and bytes. Each later turn appended to the new rollout, including equal usage
at the same reset with distinct ordinals. The original rollout stayed
byte-for-byte unchanged through the second process exit. This trial compared
snapshots of the fixture files. Writer-level tracing remains open.

A cold metadata-only trial copied both hashed fixture rollouts and the stopped
server's SQLite state to a new isolated home. The single indexed path was
rebased into that home. With network access blocked, Codex 0.169.0 returned
the replacement path and an empty `turns` array for the exact thread in
`thread/read` with `includeTurns: false`. The original same-thread rollout was
also present. This checks the persisted locator on a cold server. The active
writer's path and the running managed observer's projection remain separate
checks.

A follow-up Codex 0.169.0 trial kept the fictional writer open while reading
its exact thread with `includeTurns: false`. The response agreed with the
observed rollout before revert, after the replacement turn, and after a
restart and resume. At all three checkpoints, an equality query through
macOS SQLite under a write-denying sandbox selected the same path. On a
separate synthetic WAL database, the restricted reader left the existing
database and sidecars unchanged and failed when the copy lacked its `-shm`
sidecar. The unrestricted `-readonly` shell can modify or create that sidecar.
The checked states were between transitions in isolated fixtures.

A Native fixture exercised matching generation changes through an injected
exact-index lookup. It discarded the projection when the supplied path
disappeared or changed during the read. It had no production SQLite connection
or app-server binding, and changes between lookups remain possible.

A combined fixture ran that Native projection with macOS SQLite under
write-denying confinement. It selected the replacement path committed only in
the WAL and rejected a different path committed before its second lookup.
A missing row, WAL or shared-memory sidecar produced unavailable with no
events. The reader left the fixture files unchanged. Two path samples missed
a change that restored the first path before the second lookup. A confined
helper kept one read-only SQLite connection for both samples and compared
`PRAGMA data_version` as well as the path. That rejected both the intervening
change-and-return and an unrelated commit. A change after the final sample
still allowed publication. The cost of rejecting unrelated writes remains open.

The Native controller fixture cleared the rows, selected detail and working
location when the verified path or its inode changed. Reopening the session
created a new source and displayed only the replacement generation. The
test supplied its own exact locator and used in-memory view interaction.

An ad-hoc signed scratch app opened the headless current-caller route with
the helper in `Contents/Helpers`. A split launch seeded a fictional indexed
rollout, stopped the fixture writer, then ran the embedded helper with the bound
absolute SQLite path. Both helper and app exited successfully. The app showed
the replacement generation and its partial-coverage marker. The corresponding
combined live-writer wrapper did not complete. A separate-process fixture kept
the fictional SQLite writer open while the same signed app read the replacement
generation. The database, sidecars and rollouts retained their hashes and
metadata across the read. The writer then read its own row and exited cleanly.
The stopped-image controls returned no events for missing helper, mismatched
caller IDs, missing row, incompatible schema or index filename, and missing or
linked WAL. Separate controls denied reading the off-list sentinel, opening the
database for writing and creating a sidecar. The packaged checks cover a committed
fictional WAL with or without an open writer.

The integrated indexed build from `49b7945` used the same startup command in
an instrumented, inactive AppKit probe. The signed helper produced the
replacement record and partial-coverage marker. A signed copy with its helper
withheld showed no records. Both windows closed, and the fictional store
retained its files.
A separate signed controller fixture used the `49b7945` helper. With a SQLite
writer open, it committed a new locator between acquisitions and refreshed.
Refresh cleared the old rows, selected detail and location. A deliberate reopen
projected only the new generation. The controller test used in-memory UI interaction.

An exact-ID helper fixture covered a case-insensitive text index and an
integer-affinity index. The earlier query returned a path for both mismatched
inputs. The corrected query in `d8905ba` returned no path for either and still
resolved the exact text ID. The signed inactive AppKit probe also passed with
the corrected helper and with that helper withheld.

In a signed controller fixture using the corrected helper, the idle writer
control kept both samples unchanged and returned the two projected rows.
The mutation case committed to a different fictional thread before the
second sample on the same SQLite connection. The selected path remained
unchanged and `data_version` advanced. The controller returned `source_changed`
with no records or working location and reaped the helper. The scratch fixture
synchronized only the second request through the production launcher seam.

The exact signed `d8905ba` helper ran under the production index sandbox
profile against a fictional WAL with the writer open. Policy queries on the
running child allowed content access to the named DB, WAL, SHM and helper.
They denied content access to the rollout and off-list sentinel files in the
store, declared home and temporary tree, and denied writing the DB or creating
a new file in the store. The default system read control remained allowed.
Two ordinary queries found the same exact locator and the child exited cleanly.
Hashes, file identities, modes, sizes and timestamps of the checked files matched
before and after the run. This check queried the child profile and exercised
the normal read-only SQL. It did not trace every file open by the app or SQLite.

On 2026-11-21, an instrumented signed build from `8d27430` used the inherited
current caller and its configured store in the Japanese native records window.
An earlier fictional preflight detected activation during regular MyGo
startup. The accessory build first passed the same fictional check, then
reported partial coverage and 140 normalized records for the current caller.
The window was visible and inactive when the result was observed and closed on completion.
The trial recorded only outcome, coverage, count and window lifecycle flags.
It exercised the standalone records window. The receipt contained no raw
content or screenshots, and the trial did not invoke the topic model.

A follow-up instrumented bundle from `4ffc62a` drove the Native overview and
Codex Tool views through MyGo's in-process tester. The exact-caller Herdr case
kept its status visible while the indexed source returned partial coverage.
Opening a recorded action and going back restored focus to that action.
Returning to the session detail disposed the source once. Going back again
restored the row and then the overview action in the view tester.
Fictional controls covered both available and unavailable records. In the
unavailable case, the session status remained
visible, refresh was disabled and no alternate record was offered. The
current-caller run used the real CLI query and returned 134 normalized events.
The probe observed both native windows inactive and confirmed they closed.
No physical input, raw content receipt, screenshot or model call was used.
Event-kind coverage and physical tray navigation remain separate checks.

The Codex 0.169.0 release source opens an already-plain rollout in append
mode on ordinary resume. It can append a missing final newline before the
next response, so a newly complete line alone does not prove a new quota
observation. [Resume file operations](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/rollout/src/recorder.rs#L1996-L2035)

The same release can replace the physical file for a logical rollout.
Compression removes the plain file and later materialization publishes a new
one at the plain path. Legacy migration can rename a staged replacement over
its original path. These source checks leave runtime tracing and event-time
account and workspace attribution open.
[Compression](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/rollout/src/compression.rs#L925-L972) ·
[Materialization](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/rollout/src/compression.rs#L115-L172) ·
[Migration](https://github.com/openai/codex/blob/d32063f96c2dff1dc96af839b3952abb6acfeda4/codex-rs/thread-store/src/local/rollout_migration.rs#L831-L869)

An isolated local-only watch projection then switched its synthetic selection
with a Codex quota row already observed in the shared home. The same-workspace
fixture kept the original row after selection alone. An unrelated append moved
the reading to the new selection while its quota record and recording time
stayed the same. With distinct workspace keys, the creator veto suppressed
the shared reading after that append. The isolated-home control kept the
display on its path owner. All fixture forecasts were empty, and the cache and
history remained byte-for-byte unchanged.

On 2026-11-21, an overlay on `f0c146e` exercised the CLI's shared-switch
handler with synthetic Codex accounts and a fresh collector. The unchanged-file
control kept the old account's local reading. An unrelated append between
switch and first snapshot replayed the old account's cache and also placed
the local reading on the incoming account.

A disposable Darwin candidate on the same revision passed a bounded record
match from the successful switch through inherited anonymous pipes. It used
separate processes for the switch, default watch projection, local-only
projection and cached-only projection. With an unrelated append and a later
legacy cache write, the same reading stayed on its original account across
two rapid switches. An unsuccessful switch returned no handoff. Identical
quota bytes at a new line position and a same-path replacement file at the
original modification time followed the new active account. A separate pipe
probe timed out an unanswered read, rejected a regular file and verified that
a subsequent exec did not inherit the descriptor. These are isolated transport
and projection results. The application runner and native Apply integration
were outside that fixture.

A Japanese AppKit window used overlays on `cb56d06` to drive shared Apply
against the CLI in a synthetic home. The fixture appended an unrelated line
after Apply and before the replacement watch's first read. The local-only
watch displayed the original reading on the outgoing row and marked the
incoming row active. The isolated window closed. A reused fixture had also
displayed an earlier cached reading on the incoming row. The repeat used a
fresh cache to isolate the switch.

An isolated macOS transport probe verified the kernel-reported direct-child
PID on an accepted Unix connection and the parent PID on the connecting
side. This supports testing a peer-verified handoff. It does not establish
that the app's pipe transport verifies the connecting process.

On 2026-11-21, AppKit overlays on the `4397af7` transport passed the
synthetic shared Apply with local-only collection, standard collection and
collection stopped. The stopped case refreshed the cached-only listing
after Apply. A menu-bar trial opened the flyout through its show handler and
ran the same local-only case. In all cases the fixture appended an unrelated
line after Apply, the incoming account became active, and the original
five-hour and weekly readings stayed on the outgoing account row. Each
window closed. The CLI and native process tests cover the direct-child
socket and legacy fallback. Physical pointer input was outside this trial.

AppKit overlays on `c14f64d` repeated the synthetic shared Apply in Japanese.
The result action offered a selection check while the local-only watch was
running and included saved authentication for the standard watch. Both runs
returned to the account list and closed. A separate tester check
covered the narrow result layout and keyboard activation in Japanese
and English, including the accessible resident report description.

### Local activity-model and material trials

On macOS 27.2.1 with the installed Swift 6.4.2 toolchain, an isolated Foundation
Models trial used fictional events only. The two-prompt/full-summary comparison
produced unsupported completion claims, so neither prompt was adopted. A separate
frozen topic-only trial returned short Japanese topics for four examples,
including failed tests, an observation gap and an incomplete background command.
Observed inference time was 0.817–2.435 seconds; the helper's maximum RSS was
21.86–22.59 MB, excluding shared Apple model services. Residency was uncontrolled;
these observations establish neither general accuracy nor total model cost.
Execution state remains a deterministic event-projection responsibility. No
real transcript reader, resident AI integration or external-model call was added.

On 2026-11-24, the signed helper from `08a684d6` ran on macOS 27.2.1
with the same two fictional Japanese descriptors in three calls, interleaved
with empty-event controls. All three returned a label with valid evidence
IDs. The first took 3.21 s and the next two took 1.01 s and 0.99 s. Helper
peak RSS was 21.1–21.8 MiB, compared with 8.7 MiB for the controls.
Sampling the existing Apple service processes separately, the first call
coincided with peak RSS increases of 21.9 MiB for `aned`, 11.1 MiB for
`modelmanagerd` and 7.3 MiB for `modelcatalogd`. Those processes accumulated
0.60 CPU seconds over the same interval. In later calls, their individual
RSS increases were at most 1.25 MiB and their combined CPU time increments
were 0.20 and 0.23 s. Service residency was uncontrolled. The distinct
process peaks may occur at different times. RSS includes shared pages and
the measurements cover the selected processes, without device memory.
They leave total inference memory and energy unmeasured.

The Apple helper in `1b2aac7` sorts JSON keys and asks for the subject of
the work. In two runs per variant across nine fictional examples, the
candidate repeated its prompt and topic-and-evidence response for each input.
In two examples it returned `入力` and `スレッドID照合` consistently, where
the baseline varied. Some titles remained generic. The production helper
also returned the expected response schema on one fictional input and the
existing `invalid_request` response on malformed input.

An additional fictional comparison held the operation categories constant
across quota forecasting, account switching and subagent timeline work.
The category-only input was identical and produced one generic topic.
Supplying fictional relative targets separated the cases, but some output
copied English identifiers. A more explicit localization instruction improved
one result while leaving another in English and dropping the subagent qualifier.
The trial kept the current helper instructions. It used Apple's on-device model
with fictional inputs only. [Apple Foundation Models](https://developer.apple.com/documentation/foundationmodels/systemlanguagemodel)

A scratch copy of the signed index bundle included the Apple helper built from
`4ffc62a` at a fixed relative path and passed strict verification of both helpers
and the bundle.
In a matched host run on two fictional inputs, the signed bundled and standalone
Apple helpers returned the same topics and evidence IDs. Both locations returned
`generation_failed` under the development sandbox. The bundled result verifies
packaging and a direct model invocation, with no live timeline, native UI wiring
or alternate backend in this trial.

An instrumented signed copy based on `a21f514` used the bundled helper from
the fictional activity view. The in-process native accessibility action
produced a task label and retained the failed-action and end-not-observed
states. With a missing helper, a digest-mismatched helper or a missing explicit
helper path, the UI showed the unavailable label and the timeline remained
usable. The copy used accessory activation policy and closed its inactive
window after returning to the timeline. The stock build was verified separately
for bundle signatures and embedded helper digests.

An arm64 Swift build with SDK 27.2 and deployment target 13.0 had a weak
Foundation Models dependency in its Mach-O load commands. On the current macOS
host it returned a topic for one fictional request. The compatibility fallback
has not been exercised on an older installed macOS.

An instrumented signed copy based on `0e2f29b` exercised the corrected Apple
helper through the same fictional activity window. An accessibility press was
accepted while the window was occluded, and the helper request remained pending
until the next view frame. Capturing the inactive window's own content let the
pending action run. The generated topic appeared alongside the deterministic
failure and end-not-observed status. The probe returned to the timeline and
then closed the window without activating it. This check used in-process
accessibility actions.

An on-device helper comparison used fictional quota edits, session-detail
edits and category-only records in English and Japanese. The example-bearing
prompt returned a session-detail title for the category-only input. An example-free
candidate yielded a generic title there and also dropped the concrete subject
from the Japanese session-detail edit. The current-caller view checks for a
named target before requesting generation. The regression test verifies that
category-only records remain visible and show the missing-subject reason.

A follow-up on-device comparison added fictional scrollbar and build-manifest
records and a verified file called `read`. Removing examples reduced unrelated
subjects and lost some specificity on named inputs. Qualifying the examples
still let their subjects appear in unrelated results and failed to return an
English scrollbar topic. The existing prompt remains in use. A candidate also
returned `action-1_read` as a topic. The response decoder rejects this form.

On 2026-11-22, an ad-hoc signed instrumented copy built from `e9162ad` used
the bundled index helper and the actual launching Codex session in the
in-process view tester. The recorded working directory matched the explicit
project root. The bounded view had no eligible named target and exposed the
unknown-subject state. The Apple helper was never called. The test recorded
only outcomes and closed the view and source. A live named-target generation
and its result in the native window remain open.

A signed bundle on `cac12d5` opened an indexed fixture with a named file
target. The Japanese records view displayed the attributed task label returned
by the bundled Apple on-device helper. A separate
read of the actual launching session displayed its working location and the
absence of eligible operations. It did not call the helper. The trials used
in-process native accessibility actions, retained only aggregate outcomes,
and closed their inactive windows.

On 2026-11-24, the packaged Apple helper from `f7162a3e` returned a Japanese
and an English work name for their respective fictional named-file inputs.
Both responses named only the supplied evidence ID. A separate inactive
instrumented bundle based on `4c030ee7` read the actual launching session.
The bounded projection was partial and contained no eligible work-name
descriptors. Records remained available and the explanation for unavailable
generation was present in the accessibility description. The window stayed
unfocused and closed without calling the model for the live session.
Codex 0.171.0's paginated command completion stores a parsed command and
working directory without the selected executor ID. The parsed read path is
a best-effort command interpretation, and a `file:///` URI also appears in
Codex's remote-environment fixtures. These fields do not establish a local work
target for the tested view.
[Command item](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/protocol/src/items.rs#L257-L295)
· [Parsed commands](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/protocol/src/parse_command.rs#L7-L25)
· [Remote environment fixture](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/core/src/agents_md_tests.rs)

A separate MyGo v0.9.2 copy based on `8becdf7` compared opaque, regular Glass and
clear Glass over a fictional app-owned backdrop, with unchanged list structure.
Actual window captures preserved numerical values, bars and controls; clear
Glass had poor contrast with the existing light text. Per-window capture may
omit WindowServer backdrop composition. No Glass variant was adopted, and
anchored-tray optics, light/dark material tuning, accessibility settings and
compositor/energy cost remain unverified. All comparison windows were normally
closed; the running real-data prototype retains its existing opaque appearance.

### Optional Codex Luna transport preflight (2026-11-22)

Loopback tests of `codex exec` 0.171.0 used fictional operations and credentials.
An ephemeral invocation in an empty working directory returned a structured
label for `gpt-6-luna`. The receiver saw `store: false` and JSON Schema output.
The final label was readable from standard output without `--json`. Cancellation
while the provider held its response reaped the process and closed its connection.

`--ignore-user-config` dropped an instruction from the fictional `config.toml`.
An instruction in the fictional Codex home's `AGENTS.md` still reached the
provider with `project_doc_max_bytes=0`. Even in an empty Codex home, Codex added
developer messages and advertised tool namespaces. Disabling agents removed
the collaboration namespace. The functions namespace remained.

A separate loopback invocation on 2026-11-23 disabled environment context,
permission, app and collaboration instructions through the Codex configuration.
The request excluded the disposable working directory and environment-context
block. It still included a marker from the fictional global `AGENTS.md` and an
`additional_tools` item inside `input`, even though the top-level `tools` field
was absent. Check the nested input when evaluating this boundary. The invocation
returned the fixture label using the loopback provider's dummy key.

A further loopback check on Codex 0.171.0 denied reads of both global
instruction files in the disposable Codex home and disabled the code-mode
and executor feature overrides. One request returned the fictional label
without the instruction-file marker or working directory. It still carried
an `additional_tools` item with the `functions` namespace and four tools.
The [release catalog](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/models-manager/models.json#L1045-L1061)
sets Luna's tool mode to `code_mode_only`. The
[mode selection](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/core/src/tools/mod.rs#L69-L90)
consults feature flags only when the model leaves the mode unset. This
verifies elimination of the test instruction-file content under the read
restriction. It leaves the Luna tool-definition boundary unsatisfied.

With a fabricated Codex-managed login, an HTTP 200 response yielded a label
from one request. An HTTP 401 yielded no label after two requests despite
zero transport retries. The fixture auth file was unchanged. The tests cover
the fictional provider and leave behavior with the signed-in subscription
and the full outbound request check open.

On 2026-11-24, a disposable 0.171.0 catalog selected direct tool mode and
disabled the model's shell, patch, search and experimental tools. Feature
overrides disabled the remaining utility tools. A custom loopback provider
using fabricated ChatGPT auth still received an image-generation namespace
until `features.image_generation=false` was set.

With that override, a local TLS fixture also completed the built-in ChatGPT
provider's workspace discovery. It refused WebSocket upgrades and decoded
the resulting zstd-compressed HTTP request to `/backend-api/codex/responses`.
The request had `store: false` and no top-level or nested tools. It contained
the fictional operation prompt and the stock Codex developer message. Using
`model_instructions_file` for a fixed label instruction replaced that message
with the file's exact text. The fictional instruction marker and local working
path were absent, the fabricated auth file was unchanged, and the CLI returned
the fixture label. This exercised HTTP fallback after local WebSocket upgrade
failures. In the fictional HTTP 401 trial, the fixture received twelve response
POSTs with identical parsed bodies and zero tools. The CLI exited without a
label, and the fabricated auth file was unchanged.

A successful loopback WebSocket trial returned the fixture label through the
built-in provider. The prewarm frame contained the fixed developer text. The
inference frame contained the same developer text and the fictional prompt.
Both frames had `store: false`, no tools and no fictional instruction-file
marker or working path. Codex also sent message and client metadata, including
installation, thread and turn identifiers. The fixture used a clean temporary
home. Actual signed-in metadata remains open.

A follow-up used fabricated Enterprise auth against the same built-in provider
route. It compared an empty cloud configuration bundle with a bundle containing
`additional_developer_instructions`. Both calls fetched the bundle and returned
the fixture label. Only the instructed case included the fictional managed text,
as a separate developer message in the inference frame. Both were tool-free.
`codex app-server --print-startup-config` detected that managed field in a
separate trial without sending an inference frame. These reads used isolated
temporary homes. A startup print does not establish the effective requirements
of a later inference invocation.

The native preview's launcher was also run without a window using the
existing file-backed ChatGPT login and two fictional operation types. The
owned Codex process reached the deadline without a validated label, including
when launched outside the automation sandbox. This run does not establish
subscription inference. The matching CLI environment reported a ChatGPT
login through `codex login status`. A process sample with networking denied
showed SQLite activity in the disposable database directory before any turn
output. The [installed release's state initialization](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/rollout/src/state_db.rs)
can backfill the selected Codex home's rollout index when using a new
database. This makes initialization a candidate cause. The loopback test with
synthetic saved-session metadata returned a schema-conforming label both
with a fresh database and with the initialized database. That test did not
reproduce the live delay. A comparison using the operator's existing state
database has not run.

On 2026-11-23, the same native launcher configuration with an 85-second
deadline returned a validated label for two fictional operations using the
existing Codex login and a disposable SQLite directory. The child exited zero
after 44.7 seconds and the result cited both generated action IDs. This is
end-to-end evidence for the launcher outside the native window.

A Japanese AppKit trial dispatched model selection and generation through the
app's view controls, using fictional operations and the same signed-in CLI.
The validated Luna label reached the view after publication. The inactive
window did not redraw during the observation interval, so this does not
verify the result in its native accessibility tree. A separate in-process
accessibility press reported success without changing the selected model.
The trial windows closed without becoming active or focused. A subsequent
console-state check reported the screen locked.

An instrumented follow-up on `a68eca29` exercised the same signed-in Codex CLI 0.171.0
through the Japanese AppKit preview. The view initially selected the on-device
model. The test selected GPT-6 Luna and requested a label through the app's
view controls using fictional operations. The MyGo view's accessible
description identified Codex and Luna. After content capture on the locked
display, the native accessibility tree contained the result. The app was
inactive and the window unfocused at opening and closing. This covers the
result's native publication. Physical input, VoiceOver speech and the
outbound boundary for real records remain separate acceptance checks.

### Guarded signed-in Luna transport (2026-11-25)

A disposable Codex 0.171.0 build checked each inference request immediately
before dispatch. It rejected unexpected fields and tools, removed generated
message and client identifiers, and sent no prompt to a redirect destination.
Loopback checks covered successful generation, unexpected instructions and
operation data, managed routing, retries, and bootstrap destination checks.

On macOS the first signed-in attempt failed during TLS verification for
workspace discovery. Using the system public CA bundle in the confined
process produced a validated label for fictional input. The first
current-session trial returned no usable label. A retry returned a validated
label with evidence IDs from the supplied list. The request used only the
allowed operation types and newly assigned ordinals as session data. The
launcher reported a validation outcome without saving the label or changing
the login file.

The standalone Native pilot pins a build that reads the current login through
an inherited read-only descriptor. A loopback trial exercised repeated reads
and returned a validated label using only its fictional login. A separate
macOS sandbox trial allowed the descriptor reads and refused direct access to
the source path, auth writes, and child processes. It confirmed core dumps
were disabled. A signed Japanese AppKit trial selected Luna from the default
on-device setting and requested one summary of the current Codex session.
The MyGo view reported a validated operation summary with Codex and Luna
attribution. The window and app remained unfocused and inactive and the
window closed. The regular menu-bar app continues to use its on-device path.

### Native activity preview and current-session preflight

On 2026-11-23, an instrumented signed AppKit trial opened the Japanese
fictional Claude Management view inactive. Semantic presses opened the
timeline and advanced the fixture. A status change in the same conversation
kept the saved-work tab visible. A conversation change returned to the list,
discarded the previous timeline and marked the older Herdr observation.
The trial closed its window and recorded the application and window as
inactive on opening and closing. Headless MyGo tests separately checked the
row focus and the same-UUID reconnect under a different PID.

On 2026-11-22, an instrumented signed build on `ae4d670` opened the Japanese
overview in normal-window mode and used its current-records callback. The
current-records window used the pinned Apple helper and a disposable indexed
rollout. The helper received only the expected read and edit descriptors,
their ordinal IDs and the approved project-relative example. One request
returned a label that appeared in the native accessibility tree. Refresh
cleared it. A separate rollout with no eligible operation displayed the empty
state without a helper request. Both runs stayed inactive and closed normally.
The probe checked the visible actions and invoked their handlers directly
after in-process presses failed to dispatch in the inactive fixture. This
checks the overview-to-model path with fictional input. Physical interaction,
menu-bar mode and real current-caller generation remain open.

On 2026-11-24, the signed helper bundled with `96aaaf39` ran on this Mac
with fictional read and edit descriptors for `internal/overview/session_detail.go`.
The default Japanese request returned `セッション詳細の確認`, with evidence IDs
from the supplied descriptors, and the helper exited zero without stderr.
This invocation exercised the bundled on-device model outside the app view.

On 2026-11-23, an inactive signed AppKit probe on `5d5cf7b1` used the
validated launch identity of the current Codex session. The indexed reader
published a partial saved-record view. Its selected range contained tool
records and yielded no eligible task-label descriptors, so the view withheld
the Apple generation action. No model request ran. The probe recorded
availability and action presence, and closed without activating the window.

A later inactive signed AppKit check used the namespace-aware tool classifier
with the same current-caller entry. The Japanese agent-coordination count was
visible for the loaded records and its action opened the filtered list with
the coverage marker still visible. No eligible file target was projected and
the Apple helper was not invoked. The probe closed without activating the
window and recorded only counts and UI outcomes.

On `5fe29343`, the signed inactive probe with both helper pins opened the
launching Codex session and displayed a partial saved-record view. The reader
supplied no eligible work-name descriptors. The generation action was absent,
and no Apple model request ran. The probe closed normally while inactive and
unfocused. This checks the generation gate for that live observation.

A signed current-caller check on 2026-11-23 used the same indexed reader and
counted 11 edit records from same-thread structured file-change items in the
bounded range. The read reported partial coverage and zero work-name targets.
The window stayed inactive and closed. The trial recorded counts and view
outcomes, and did not invoke a model.

A subsequent signed check on the same current caller projected eight
structured subagent notices. The Japanese coordination filter exposed all
eight as separate controls and retained the coverage marker. Escape closed
the filtered list and restored its count control. The probe stayed inactive,
closed the window, and used in-process view actions.

A signed Japanese Management window opened with the launcher's approved Codex
caller context and the Herdr variables removed. A fixture managed-server report
was unavailable. The explicit current-records action opened real saved work
through the bundled indexed reader. Escape closed the reader and restored focus
to the action. The window stayed inactive and unfocused, the model action was
absent, and the process closed normally. The probe used in-process view actions.

On 2026-11-24, an instrumented signed Japanese AppKit window at `9530886e`
opened the approved launching caller's records through the pinned index helper.
An in-process action opened the last record, then explicitly refreshed. The
view kept that detail while showing the previous-records refresh status and
retained the same record after publication. Both projections contained 204
reduced records. Escape returned focus to the last-record action and closing
cleared the projection. The window stayed inactive and unfocused. The receipt
contains only counts and status flags. This covers a live refresh with the same
record available before and after.

On `f8e7f62a`, two bounded live refresh trials compared the normalized record
keys in the same caller source. The count stayed at 197 in the first trial and
198 in the second. Each refresh exposed five previously unseen operation records
and changed the last-record action's target. In the second trial the greatest
recorded byte position also advanced. This confirms newly visible records in
saved-source order. The detail retained its original key during and after both
refreshes. Escape restored the last-record action's focus. Closing cleared the
projection, and both windows stayed inactive and unfocused. The probe output
kept only counts and booleans.

On 2026-11-25, the signed-in Codex 0.171.0 client used direct tool mode in a
disposable project and saved one `apply_patch` request targeting
`notes.txt`. The edit did not write a file. After removing the temporary
login reference, the signed Japanese standalone window read the exact
caller via a copy of its index with a live WAL. It matched the working
directory and offered work-name generation. An explicit in-window action
returned and displayed a label from the bundled Apple helper. The window
closed inactive and unfocused. This covers the provider-produced request
shape and on-device generation from a disposable real session.

The same provider-produced record also generated a label from the connected
Japanese overview's 「現在の Codex の記録」 action. A signed AppKit fixture
opened the tray panel with focus disabled and the real CLI in local-only mode.
The activity window used the indexed caller reader and bundled Apple helper.
Window-scoped automation selected generation and observed the work name.
Both windows stayed inactive and unfocused. The fixture closed its windows
and removed its tray item.

On 2026-11-17, native candidate `04bf150` opened the separate Japanese fictional
activity window. Expanding a session, inspecting a failed command and pressing
Escape returned focus to that command. Manual Apple topic generation returned
`input`; the failure and end-not-observed states remained independent. After
adding explicit native invalidation, the result and enabled action appeared
without another input action. The earlier comparison retained the generating
display until a row was clicked. This supports the local redraw workaround,
not an SDK-only diagnosis or a model-quality guarantee. Both windows quit
normally; the real quota app was not replaced by this fictional preview.

On 2026-11-22, an instrumented signed build from `adff768` opened the
standalone current-caller window in Japanese with a fictional indexed rollout.
The probe showed the window inactive and captured its content to advance native
frames. An in-process accessibility press displayed the generated work name.
The probe recorded one completed bundled Apple helper request using two validated
descriptors, including the approved example `internal/overview/session_detail.go`.
Refresh cleared the label. The window closed without taking focus in this pass.
The fictional SQLite WAL connection stayed open during the standalone run.
Physical keyboard and VoiceOver acceptance remain open.

On 2026-11-22, a signed Japanese management fixture opened saved activity
from a synthetic verified Herdr caller. The pinned reader's read-only
sandbox acquired the disposable SQLite index while its WAL connection was
open. A second rollout filename with the same caller suffix was present.
The indexed records supplied the Apple helper's descriptors on explicit
generation. The work name appeared in the native accessibility tree and was
cleared on return to session detail. The window stayed inactive and closed.
The rollout and SQLite file checksums were unchanged. An outer test sandbox
prevented the helper from applying its own sandbox, so the successful
fixture launched normally and retained the helper's production sandbox.

An instrumented signed probe in the same slice used the existing indexed reader
on the launching real Codex session. The initial native run timed out before it could
invoke generation. The count-only probe returned `incomplete_coverage`, 145
normalized events and zero eligible work-name descriptors. It issued no model
request and retained only the outcome and counts. Real-session generation
remains open for a verified session with supported requests.

An inactive signed AppKit probe on `1d8b970` repeated the current-caller window
trial with the bundled Apple helper. The fictional fixture generated a work name
on one explicit action and cleared it on Refresh. The live caller returned
partial coverage with no eligible operations. Its window showed the no-operations
state, made no model request and closed. The probe reported the window inactive.
The live receipt retained only fixed states and booleans.

On 2026-11-24, a signed Japanese current-caller window built from `4c030ee7`
with the work-name accessibility change and pinned helpers returned partial
coverage and no eligible file target. Its view tester found
the blocked-generation reason in the record information control's accessible
description. Saved records remained available. The inactive window closed
normally. VoiceOver speech and model generation remain separate checks.

The signed `e37c3c77` work-name probe loaded a partial view of the current
caller through the digest-verified index helper. It found no eligible operation
descriptors in the retained range. The inactive Japanese window displayed saved
records, withheld generation, and closed without a model request.

On 2026-11-23, an inactive signed Japanese AppKit trial read the current Herdr
caller with the CLI and opened its actual saved records from the new list
action. The pinned indexed reader exposed the records, and Back returned to
the corresponding session detail. The label-generation action was unavailable
in this observation. The fixture supplied quota data, kept only aggregate
results and closed its owned processes. A separate existing managed-server
read was unavailable in the same environment.

A separate, independently reviewed, count-only reader trial used source digest
`4d72342b36f3ab924b9a5a2ed3ec7cf83b370a546e05adc0f1220804bf400cf0`.
With the activity window open, its single read matched the current runtime's
supplied identity to one owned regular file and verified its embedded identity.
Only nonidentifying availability/schema counts were retained. The bounded
sample reached its record limit, clipped the tail prefix and contained oversized
and unsupported records. Code-mode records remained unclassified, and no explicit
structured command-exit field was observed in that sample. This establishes
bounded file access, not full coverage, task state or authenticated identity.
No real events were sent to a model or integrated into the fictional window.

On 2026-11-18, native candidate `6498d2c` opened the separate current-caller
window using genuine inherited caller context. Its first automatic read displayed
80 neutral tool records, with partial coverage and unknown authentication and
command outcomes. Returning focus refreshed the bounded sample. The repetitive
request/response list did not communicate the project's theme or meaningful work
units; source access alone does not satisfy timeline usability. This trial did
not verify the current-record detail route or continuous updates while focused.
The window quit normally, and no real records were sent to a model. Mixed UTC
and device-local short clocks observed in this view have a regression check;
`661eb9f` normalizes current-source short labels to the device clock. Its full
native race suite and repository check passed; independent correctness and
quality reviews found no blocking findings. A subsequent real-source window built from
`661eb9f` displayed local record labels alongside the local observation clock
and quit normally after inspection.

After the working-location display decision, the reviewed `3ee6d0a` build
showed the selected session's short reported location in the native list and its
path only in restricted details. Escape restored the list without the full path.
The window quit normally. This verifies the reported location display, not a
verified project identity, generated theme or a connection to a model.

A separate fictional native harness used the same production `3ee6d0a` views
and estimator. The duration-first estimate badge was readable in the dark view;
account accessibility descriptions included each eligible duration/ETA and the
same-pace condition. Reached-limit and stale examples had no numeric ETA. This
checks presentation and accessibility, not real forecast availability or accuracy.
The harness quit normally; the resident real-data app was not replaced by it.

On 2026-11-18, two isolated Apple-model purpose-input candidates used fictional
initial requests, retained purpose anchors and later user updates. The first
passed four of six predeclared checks. The simpler output candidate passed four
of those six and one of four new held-out cases; it missed purpose changes,
returned generic topics and dropped a workflow qualifier. These were not
adopted as a real-session theme source. Eligible inference calls in the second
comparison took about 0.7–2.7 seconds, with helper peak RSS about 22–23 MB;
shared model-service resources were not measured. Long-input and coverage-gap
cases returned before inference. No real user text or working location was sent
to either experimental helper.

Further fictional Japanese report-heading comparisons on 2026-11-18 kept
source text, expected outcomes and helper inputs frozen before each one-time run:

| Candidate | Original six | First held-out four | New held-out four |
|---|---|---|---|
| Caller-bound single-field heading | 6/6 | 1/4 | Not run |
| Exact UTF-8 substring heading | 4/6 | 2/4 | 2/4 |
| Literal first-sentence baseline | 3/6 | 2/4 | 1/4 |

The unadopted schema-4 and schema-5 candidates are bound by their frozen-input
manifest SHA-256 values, respectively:
`4a9aa9f9d899401b9f8517cf25ed788bfb14cf12587a48e09e4da667f4c3b4f9`
and `1da837bc56012b3ca170efb1b20a5d8756c88ab6c8487cb3baa3b04ff0ce3624`.

These are the trials' common content/specificity checks, not a general accuracy
estimate. The extractive candidate attempted all 14 cases without execution or
availability failure. Its guard rejected one non-substring proposal, but accepted
literal vague phrases in the deliberately underspecified cases. Safe rejection
and protocol validity do not establish a useful heading. Neither candidate was
adopted, and no real report text was acquired or sent to a model.

A separate schema-6 report-summary trial on 2026-11-18 used the same fourteen
fictional notes plus four longer notes, with frozen-input manifest SHA-256
`fb3f954c3a9a2f38eb6dbecf69bede92796e28617a86b6448374126694c6c0af`.
All eighteen responses passed the protocol-shape check, but inspection found a
future comparison described as already in progress, an embedded instruction
described as an executed change, a missing withdrawal and a changed intention
to continue. The caller-bound wrapper did not prevent these semantic errors.
No automatic summary publication was adopted. The full original note was the
zero-inference baseline; neither blind reading accuracy nor shared model-service
cost was measured, and no actual progress text was acquired.

The frozen resident activity-entry candidate based on `ed05205`, bound by
source-manifest SHA-256
`56bdc0f44d46a5651d57a242258ebe878980a6f0c607ea9136bd3d2c8035186a`,
passed repository checks, native race
tests, build and vet, with no blocking static correctness or quality findings.
Actual route acceptance remains pending: computer use returned `cgWindowNotFound`
for the candidate and an older known-working inert control under reused app IDs.
This does not establish an application regression or a successful opening.
Single-window ownership, Return, hide/close disposal, fresh reopen and the Apply
drain boundary still require the planned inert native journeys before rollout.

The same frozen resident entry was then exercised through an isolated native
`App.Run` harness, source correspondence manifest SHA-256
`7ba90cedfa60b7026eed445d8c2df6866aa294efdf9e61e7c98dd0041c6c6fd3`.
Only its external entrypoint and instrumentation differed; production window,
controller and source files matched the frozen input. SDK show/visibility events
and window inventory confirmed repeated open reused one owner, Return restored
an overview before destroying activity, and reopen created a fresh owner. Return
also recreated an overview after its original window was destroyed. Closing
activity left overview alive; ordinary Quit closed all four activity lifetimes
and left no SDK windows. The process exited 0 with all twelve fixed observations
passing. Callback invocation and SDK Window.Close do not establish actual
button/key input, return focus, visual/AX, tray, hide or Apply-boundary acceptance;
those rollout checks remain open.

On 2026-11-18, a separate isolated native hide/focus harness used base
`9beb3d4` with an external entrypoint and two added harness/observation files;
all other original module files matched that base. Its signed binary SHA-256 was
`a6dfbc5a22e3407ffc02c63843ff5fb5c0390edb7637be2737eccecacaf4cace`.
Seventeen observations passed, including reuse of one owner/window, completed
fixture reads before disposal, SDK Hide clearing controller retention, fresh
reopen, Return restoring overview before disposal, and Quit clearing all owners
with no SDK windows left. Native focus-away, repeated-open focus and return-focus
checks failed; the overall run failed with exit 1. This is SDK callback and
controller-retention evidence, not physical input, visual/AX/tray acceptance,
direct source/file-descriptor closure, in-flight cancellation/drain or the Apply
boundary. Native focus and resident rollout acceptance remain open.

On 2026-11-18, static correctness review of the separate, unlaunched schema-count
preflight based on `d9f46dd` found an application-Hide lifetime gap. Candidate
patch SHA-256 was
`c4b96f91ed20a2803352394f6f652a0d046bd271384a86a24fa9620d84eb1a40`.
In the inspected MyGo v0.9.2 sources, `Window.Hide` emits `OnHide`, whereas the
default native Hide menu uses `NSApplication hide:` without that callback.
The candidate relies on `Window.OnHide` for cancellation/disposal; a final
visibility check cannot cancel an active read. The repository's
`current_activity_preview.go` uses the same window callback, so its standard
application-Hide path also needs the delayed-reader acceptance before rollout.
This is a static finding, not a completed native interaction or an actual-source
observation. The count preflight was not launched; its correctness review has one
Important finding and its quality review remains pending. The preceding SDK
window-Hide harness does not cover this separate native application-Hide path.

The `33963f3` header probe was compared against its `739522e` baseline on an
Apple M4 using Go 1.27.4, one benchmark worker and a reported 30-iteration
pass per subcase, plus Go's initial probe. Fixtures were synthetic, filesystem caches uncontrolled, and compile
was separate from execution. Warm unchanged-read allocation was:

| Fixture | Baseline bytes/read | Probe bytes/read |
|---|---:|---:|
| 20 tool records | 2,174,552 | 68,931 |
| 499 tool records | 3,291,853 | 1,186,257 |
| Bounded 2 MiB tail | 15,351,496 | 13,246,047 |

The near-maximum metadata header allocated 8,192 more bytes and added two ReadAt
calls per read. Both candidates passed all twelve benchmark subcases. The probe
was slower for the large-tail latency sample, so this supports reduced allocation
and overread, not uniformly faster reads, lower resident-app RSS, disk-cold
performance or a continuous-refresh interval. Native visual/interaction and
continuous-update acceptance remain separate.

The source's continuous open-view lifetime and meaningful project/theme
presentation remain open under
[Current Codex saved-event trial](ROADMAP.md#current-codex-saved-event-trial).

The `7cbbf6e` working-location heading was compared with its `9148616` baseline
using fictional records at Japanese and English sizes, including an empty sample
and a narrow enlarged-text resident context. The basename remains explicitly a
reported working location. In the narrow resident case the baseline required
16.17 DIPs of scroll and the candidate required none. An initial candidate hid
the nested heading from accessibility; adding the basename to the containing
control's description restored access without exposing the full path. Final
headless accessibility checks passed, but actual VoiceOver, physical input and
resident rollout acceptance remain unverified.

### Retained current-record timeline integration (2026-11-18)

Candidate `c89b105` passed the repository gate, native race tests, vet, formatting
and builds with Go 1.27.4. Cross-builds linked macOS arm64/amd64, Linux arm64/amd64
and Windows amd64; foreign desktop windows were not run. Independent correctness
and quality reviews closed with no blocking findings. The non-Darwin entry keeps
its existing unavailable view; a Darwin Hide-observer registration failure still
closes before caller resolution. The parser, source binding and model inputs are
unchanged. Source-backed tests cover retained detail, expired handlers,
unavailable replacement and the bounded refresh handoff.

A frozen fictional header comparison retained source/account ambiguity, unknown
project/theme and visible gaps. At 450 by 500 DIP the expanded resident view held
five complete record controls rather than four; at 360 by 500 with 1.5 text scale
it held three rather than one. Proposal SHA-256 was
`b9726ee595d2542deb0dffbe6f3137437e9f360172bb0d4b56a49626c996e51d`.
This measures layout capacity, not comprehension or actual VoiceOver behavior.

The integrated pre-header fictional native build, signed SHA-256
`3dd79aa3bc25e4518ab4ca1df44b0642eb813b47e9ac7f2745e9fadd0539d3ad`,
opened records and details, retained details during refresh, and returned to a
fresh collapsed view after the standard macOS Hide menu and explicit reopen.
An earlier isolated native Hide bridge exercise cancelled and drained an inert
blocked read with no UI publication. These separate observations do not prove
in-flight production-file closure, all Apply boundaries or pixel anchoring.
The schema-count preflight with patch SHA-256
`c4b96f91ed20a2803352394f6f652a0d046bd271384a86a24fa9620d84eb1a40`
remains unlaunched.
The [historical finding](#native-activity-preview-and-current-session-preflight)
explains why these separate observations left the held-read check open. The
[original-progress evidence](#original-progress-display-preparation-2026-11-18)
records the subsequent integrated fixture pass.

On 2026-11-20, candidate `8cbc2cd` opened the standalone Japanese record view
from one disposable rollout. An Agent Desktop v1.3.1 click on the last-record
card opened its detail directly. The captured detail showed the supplied
working directory under the record heading. The detail remained visible after
a separate Back click. The subsequent Escape request was refused before key
delivery when window focus could not be confirmed. The focused MyGo test
verified Escape and focus restoration. Only the newly launched fixture process
was terminated.

On 2026-11-20, candidate `728ae9a` used the same isolated rollout in the
standalone Japanese view. Agent Desktop v1.3.1 confirmed the foreground window
before each coordinate click. The latest-record card opened its detail.
Clicking the header Back arrow returned to the collapsed list. A separate run
opened the detail, sent Escape to the fixture window, then sent Enter without
pointer input between the keys. The captures showed the collapsed list after
Escape and the same record detail after Enter, confirming keyboard activation
of the original card. Both newly launched fixture processes exited.

Two extracted publisher diagnostics completed their state callbacks without an
immediate ready View at particular idle checkpoints; exposure was unmeasured.
A separately instrumented SDK copy observed an exposed manual refresh rebuild
its ready View about 13 ms after the pending View. The earlier delay remains
unclassified. No publisher change, SDK replacement, uncapped rendering or wake
workaround is included in the candidate.

The Japanese menu-bar trial was started with the same
`dev.kagikae.forecast-preview` identifier and a CLI built from the same candidate.
Signed native SHA-256 was
`4fb2da36085885cc055f1843b91ffe597d4ea6436420662a0b0299fc10e0ad45`.
The old resident and its watcher were absent before startup. A subsequent process
snapshot found one resident and one owned watcher, with empty startup stderr and
no tray-fallback diagnostic. The windowless resident could not be acquired by
computer use; this is not visual tray acceptance. This launch did not exercise
account switching or continuous activity updates. It did not display real
progress comments; the [saved-event content restrictions](SECURITY.md#current-codex-saved-event-trial)
remain in place.

### Original progress display preparation (2026-11-18)

The separate original-report candidate uses the existing guarded source and one
manual read, with fixed lifecycle receipts. The focused race tests passed again,
as did all native-module tests run with `mygo_noinspector`. Independent
correctness and quality reviews closed with no blocking findings for the signed
executable SHA-256
`a4c2fff31eedd24c1b9dd8d945471c0be318b8d22dd137e5bb956be4225e490d`.
The prior default Go build included an inspector that could copy report text;
the reviewed package excludes that facility at compile time. These are synthetic
and static checks, not a real report display observation.

Earlier runs left the integrated Hide prerequisite open. These external harnesses
use the `c89b105` runtime. An isolated fixture-backed native run, signed SHA-256
`1381cca0d3389dc654bd0e3fa6dd681bf8a5bbddc78d62f308ed6e0182bf1bb2`,
reached the production overview and current-record owner, completed its
read, and applied the expected projection, but did not build a ready View before
the deadline. Its application was inactive at the recorded milestones. An
instrumented repeat, signed SHA-256
`325a1be8ea8eb6fc9cc24219e8458e3b5dd78371a3e99247e67a9749ed444a90`,
with a computer-use acquisition attempt built the ready View and held the second
fixture result before it returned to the controller. The native application Hide
request returned with
no observed Hide or disposal. Ordinary Quit drained and cleared that owner. The
computer-use attempt returned `cgWindowNotFound`. These observations do not
establish the cause of missing activation or Hide, nor a production cleanup
failure after a genuine Hide event. A subsequent run, signed SHA-256
`33228119b6d168edd3183c9684e1d1c0f3a00bf508867ffac6a02572efd57ca4`,
waited for the native activation event before opening an activity owner; that event did not arrive
before the deadline, and no activity source was created. No SDK pacing or
production publisher change is adopted from these comparisons.

An event-driven fixture run based on `c89b105`, signed SHA-256
`99edf1bd9f97ed389d71e8bc93d9916251b1725f9efe56b3b9b5b3e319e5e184`,
passed after requesting app and window focus on reopen. Both standard AppKit
Hide and explicit window Hide cancelled the held read, drained the controller
and cleared the source and retained records before the queued publication
was rejected. Each reopened window built a fresh fixture View. The AppKit
notification arrived after the application Hide call returned. This exercise
uses native API calls and an inert fixture. It supplies no physical menu input
or real file-descriptor measurement.

The reviewed original-report package was then invoked once under the
[original-progress contract](SECURITY.md#one-shot-original-progress-display).
Its ready receipt recorded one read, three projected reports, a built view and
source closure. This receipt does not verify pixels or disposal on exit.

### Codex subagent metadata schema preflight (2026-11-18)

Installed Codex CLI 0.169.0 reported its version and ran
`codex app-server generate-json-schema --out <temporary-directory>` with a
disposable HOME and Codex home. Both commands exited 0. The generated
`ThreadReadResponse.json` defines `thread.parentThreadId` as a string or null.
The schema describes populated turns on `thread/read` only when `includeTurns`
is true.

On candidate `7ca8c3e`, the running task's owner-server `list_threads` call
with `limit: 32` returned 32 rows. All omitted `parentThreadId` and
`parent_thread_id`. A separate metadata check found the declared real-home
managed control socket absent, so the direct probe ended before connection.
The trial retained aggregate results only.

On candidate `40cf2ed`, Herdr 0.9.5 hosted a Codex 0.169.0 app-server with a
Unix socket, its `codex --remote` terminal UI and the kagikae observer in
separate panes. A disposable HOME and a loopback model fixture supplied a
synthetic delegation request. The installed server created the child thread.
In the same observation window, three loaded threads answered
`thread/read` with `includeTurns: false`. One had a non-null
`parentThreadId` that matched another loaded thread. The kagikae
`managed_server` command reported `available` and returned three rows with
the current projection omitting the parent ID. This verifies the field on the
installed server with a newly created child. The owner-hosted task's direct
socket was outside this trial.

On 2026-11-22, a built CLI on `e14cefa` observed a disposable Unix peer
with three synthetic threads. Both base and opted-in JSON calls sent
`initialize`, `initialized`, one loaded-list request and three metadata reads
with `includeTurns: false`. The base report omitted parent fields. The opted-in
report exposed the two supplied edges and discarded the content canary.
An instrumented signed macOS window used that CLI to read the peer. In-process
native accessibility actions followed parent, child and grandchild, returned
through both parent links, and returned directly from a child to the session
list. The child button exposed its status and observation time. The peer
received no extra requests during detail navigation. The window was unfocused
and the app inactive at each sampled stage. The fixture closed and exited zero.
Focused view tests also restored the original filtered row and the pending
reveal from a waiting session. The declared real-home managed control socket
was absent during preflight. The mock-peer result verifies CLI and native
integration with synthetic data.

On `49e886c`, Japanese fixture views at 450 and 560 points placed the
parent and list-return actions on the same line. The expanded child cards
placed status and observation time together at both widths. The second
sibling's status and time were visible in the 450-by-500-point view.
A signed inactive AppKit fixture using the isolated peer still followed
parent and descendant links, returned to the list and exited zero. The
headless layout and native fixture used synthetic data.

On `4dc7dbc`, installed Codex CLI 0.171.0 created a disposable parent and child
using a local model fixture. Its running app-server returned both loaded IDs
and a matching `parentThreadId` on the child's metadata read. A signed Native
trial used the current CLI to display that edge. The CLI omitted the edge
without its opt-in. Native accessibility actions opened the child, returned to
its parent's expanded section and restored focus to the child action, then
returned to the session list. The window remained inactive and closed normally.
The confined server's Unix listener failed during startup, so the successful
trial used its [local WebSocket transport](https://learn.chatgpt.com/docs/app-server#protocol)
through a transparent Unix-socket relay in the fixture home. The trial reaped
the app-server. No user's session or real-home managed daemon was involved.

A follow-up placed the relay socket outside the fixture's Codex home and
published a symlink at the managed path. The CLI and signed Native build
resolved the alias and displayed the same parent link. Replacing the alias
with a dangling one returned `unavailable` with an empty session list.
The [0.171.0 Unix listener](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/app-server-transport/src/transport/unix_socket.rs)
binds a physical socket before publishing its alias. Its
[rendezvous directory](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/uds/src/daemon_directory.rs)
is per user under canonical `/tmp`, independent of `HOME`, `CODEX_HOME` and
`TMPDIR`. The relay exercised the alias without writing in that shared
directory. A metadata check found no declared socket in the operator's real
home at that time. Direct managed-daemon acceptance remains open.

On 2026-11-22, the CLI from `066932c` read a loaded synthetic thread directly
from Codex 0.171.0's Unix listener in a disposable home. The confined listener
could bind the socket derived from that home's alias. `kae sessions codex --json`
returned `available` with the expected thread ID and working directory and
reported `actual_auth: unknown`. The fixture denied IP traffic. The server
exited cleanly and removed its socket and alias. In a separate startup attempt,
the managed daemon failed before publishing a socket because macOS denied its
`ps` process-identity probe. Managed restart and real-session checks remain open.

On the same CLI revision, a model fixture on a single loopback port supplied
the delegation request and synthetic responses. The installed server created a
child, and the CLI's direct Unix connection returned the loaded parent and
child with their expected working directory. The explicit parent-field opt-in
reported the child's exact parent ID. The default projection omitted the
field, and both reports omitted the prompt marker and reported the login as
unknown. The confined server exited and removed its socket and alias.
The opt-in report replayed through the Native in-process tester opened the
child detail and returned to the parent with focus on the original child action.

An isolated Codex 0.171.0 follow-up on the direct Unix listener read the
fictional parent and child individually with `thread/read` and
`includeTurns: false`. Each reply matched the requested ID, had an empty
`turns` array and named a distinct existing rollout under the disposable
Codex home. Each rollout filename contained its thread ID. The
probe checked file metadata and left rollout contents unread. Both CLI views
included the matching thread IDs and omitted the rollout paths. The server
exited and removed its sockets. This covers the installed Unix listener with
fictional threads. The live Herdr binding remains open.

On 2026-11-24, a signed instrumented Japanese window consumed a fictional
managed report and opened the launching thread's saved activity from its
default-store rollout fixture. The sibling shared the reported session-tree
ID and working directory. The window offered activity only for the exact
launching thread. Back disposed of its source and restored the opener.
The window stayed inactive and unfocused and the fixture exited normally.
The operator's default managed socket was absent at preflight.
An inactive follow-up drove the managed list shortcut through the view tester.
Escape returned from the activity to its detail action and then to the matching
list row. The signed window closed and the test exited normally. A separate
read of the installed CLI still reported the real managed source unavailable.
On `78179e1a` with the keyboard fix, the same signed fixture used test key
events for held Enter and Space. Each navigated only once. A fresh Escape
returned to the originating row. The inactive window closed normally.

On 2026-11-25, one explicit read of the existing real-home managed source
returned unavailable. A separate read of the inherited Herdr caller returned
the exact current Codex session reference, with no parent metadata and unknown
account. The current tool process's Codex ancestor had no explicit listener,
remote, or proxy option. The tool's inherited environment advertised no Codex
socket or endpoint. The project's existing lifecycle hook declarations all
pointed to the same missing temporary executable. The launch check covered only
the current process context. It did not change hooks, start a server, or
inspect any transcript.

### Claude session-list source preflight (2026-11-18)

The [official JSON interface](https://code.claude.com/docs/en/agent-view#list-sessions-as-json)
documents interactive and background rows. Its JSON coverage must not be
confused with the agent-view UI's narrower inclusion rules. Installed Claude
Code 2.1.312 returned successful version/help output advertising `agents --json`.
This preflight stopped at help and static inspection.

A read-only static inspection of that installed binary, SHA-256
`6b5ec691195e551b02c41df9f7d723f4ea61eaa03c2df90acefe3736f1aeb620`,
found common startup paths capable of configuration migrations and a listing
path capable of registry cleanup, conditional job-pin repair and connection to
an existing configuration-root-specific control socket. The directly inspected
listing path did not explicitly start a daemon; this is not proof that the full
startup or service request has no side effects. Current-task coverage, root
confinement, freshness and authentication remain unverified. The
[Claude existing-session observation candidate](ROADMAP.md#claude-existing-session-observation-candidate)
still requires isolated side-effect and coverage checks before live activation.

On 2026-11-21, Claude Code 2.1.323
(`5432918d904a9b6afef7bb79d20df24d76052eabc1f41bceb84091d21f8889a7`)
repeated the empty-root behavior with disposable HOME, XDG and working-directory
inputs. `claude agents --json` returned an empty array from each fresh
`CLAUDE_CONFIG_DIR` and created `.claude.json` and a backup inside that root.
A repeat against the first root left the scanned tree unchanged. This comparison
measures empty-root writes only. Running-session coverage, existing-supervisor
effects and OS-enforced confinement remain unverified by it.

The same Claude Code build was also exercised with disposable interactive PTYs
in sibling and nested projects. `claude agents --json --cwd <path>` included
sessions started at the path and in its descendants, excluded the sibling,
and returned an empty list for an absent path. Each returned fixture session
matched its launch UUID, PID and CWD. With the fixture PTY groups suspended,
the same filter results held and the bounded configuration metadata and content
comparison found no changes. Earlier samples during concurrent PTY activity
showed changes, with the writer unconfirmed. The launcher reaped its tracked
PTY children.
This establishes interactive path filtering and observed file differences in
the disposable root. Existing supervisor coverage and confinement remain open.

On 2026-11-22, Claude Code 2.1.327 ran two standalone interactive clients in
one disposable working directory, with separate `CLAUDE_CONFIG_DIR` roots.
The read-only `claude agents --json --cwd` command against each root returned
only that root's PID, session UUID and matching working directory, including
when both roots were readable. The narrower command still listed its own
session while a control read from the other root and a control write to its
own root were denied. With the two PTY processes suspended, the comparison
found no configuration-tree content or file modification time changes during
observation. The launcher reaped both clients. This verifies explicitly
supplied scope for the fixture. Root selection for an arbitrary running
session remains open.

A separate Claude Code 2.1.327 fixture used the status line as the only callback
in two disposable roots, with different `CLAUDE_CODE_PROJECT_DIR_NAME` values
and the same working directory. The callback confirmed the expected
session UUID, working directory and exact `transcript_path` including the
overridden component. The temporary callback saved only the match booleans.
Each client made one request to a loopback model fixture. The named transcript
then contained an assistant record with the expected session UUID and working
directory. With both clients suspended, the per-root CLI listing still
returned only the matching session and process. The launcher reaped the clients.
This establishes a binding signal for a configured status line. Acquiring
the binding from an unconfigured live session and integrating the signal
remain separate checks.
[Claude statusline input](https://code.claude.com/docs/en/statusline#available-data)

The same confined Claude Code 2.1.327 fixture also started two clients with
the same UUID and working directory in separate configuration roots. Each
root's CLI list returned its own PID. Both statusline callbacks matched
their own exact transcript path, including the distinct project components.
Each transcript carried the shared UUID and working directory. The read-only
listings left the compared regular-file paths, modification times and contents
unchanged while both clients were suspended. The launcher reaped both clients.
The supplied snapshot view keeps observations with a shared UUID and location
separate.

A follow-up connected a statusline-verified descriptor from an isolated
Claude Code 2.1.327 launch to the existing parent pilot. Two temporary
clients shared a working directory and used distinct roots and custom
project components. Each recorded a Read against a disposable file after a
loopback response. The launcher independently supplied the expected scope
and a fictional Herdr observation. An inactive signed Japanese AppKit
fixture opened one matched parent on explicit selection and showed the
read and recorded response. Its accessibility tree excluded the file
and session identifiers and the test file's content. Back cleared the rows,
the transcript remained byte-identical and the window closed unfocused. The
[repository fixture](../desktop/claude_statusline_binding_darwin_test.go)
also checks that an absent callback or conflicting scope preserves status
alone. Live discovery and activation remain open.

A separate confinement-helper controls preflight used helper SHA-256
`cf255a440a113509ff59a0b5dddce7fd70ef8bd40288eb5f585bb6872086d98b`
and stopped with helper SIGABRT
(exit -6; parent runner exit 1). Its controls did not pass and Claude CLI was
not executed. The macOS crash report matches the helper's Mach-O UUID and test
time. Its stack places the abort in dyld shared-cache initialization, before
the helper entry point. The active cache resolved outside the profile's
declared cache roots. A kernel-log query for the helper's PID and the matching
crash interval later found denials for metadata reads, sysctl reads and
`file-read-data` on `/`. None identified an exact shared-cache file. The cause
of the abort remains unknown, including whether the cache-root mismatch
contributed. This result establishes neither confinement nor session coverage,
freshness or authentication.

On 2026-11-22, Claude Code 2.1.323 ran `agents --json --cwd` in a separate
macOS sandbox against the configuration of a disposable non-Herdr PTY.
The observer's control could read a fixture file and was denied opening it
for writing, reading the outside canary, and connecting to either test port.
With the fixture PTY paused for each observation, the returned interactive
row matched the launch UUID, PID and working directory. Its state was absent
at the first prompt and `busy` during a held mock request. An excluded
directory returned no rows. After the PTY was reaped, the registry file still
existed and the same query returned no rows. The populated configuration
tree stayed unchanged across those observations. Against an empty root, the
read-only observer returned no rows and created no files. The write-enabled
control against a separate empty root created `.claude.json` and `backups/`.
This covers interactive listing under the tested boundary. Existing background
supervisors and the user's configured roots were outside the trial.

A disposable Native candidate on `217a3f9` connected that observer directly to
the Japanese Management parent view while the confined non-Herdr Claude
process still existed. The launcher supplied the exact fixture binding and
checked the CLI row against the known process and its owner. The candidate used
the metadata projector and displayed Claude CLI as the source. Mismatched PID,
session UUID and launch directory inputs were rejected before opening a window.
The exact parent transcript exposed both child actions. A native accessibility
press selected the continued child and showed its two recorded Read responses.
Back cleared the child rows. The window closed unfocused and inactive, and the
fixture configuration tree stayed unchanged. The standalone route was built in
scratch with the fixture launcher. Product activation and user roots remain
open.

On 2026-11-22, Claude Code 2.1.327 ran a foreground supervisor with a
disposable configuration and its derived Unix socket. A background launch
returned a job ID and the worker exited before executing the fixture command.
The separately confined observer failed a write canary and returned no rows
for `agents --json --cwd` in the fixture directory. Adding `--all` returned
the failed job with the expected working directory. Querying an excluded
directory returned no rows. The compared configuration tree retained its
contents and modification times during the read-only calls. The supervisor
exited and its control socket disappeared. Replaying the captured JSON through
the Native Japanese session view showed the recorded job failure with unknown
process state and authentication, and offered no saved activity action.
Working and blocked background sessions remain unverified.

### Claude session registry preflight (2026-12-11)

On 2026-12-11 the real-home registry of Claude Code 2.1.339 and 2.1.332 still
held records of exited processes. One record named a PID that now belonged to
a different process started days after the record's `procStart`. A PID alone
therefore does not show a running session; the
[direct registry read](SECURITY.md#claude-session-registry-observation) also
compares the process start second. Only key names, PIDs and start times were
compared; no values were printed.

### Claude saved-work preflight (2026-11-18)

An isolated count-only runner matched a Herdr-reported Claude session UUID
to the embedded identity in one owned regular transcript. It opened the file
read-only, without following symlinks, and inspected a bounded prefix. The
projection distinguished command, edit and read tool responses, a read with no
matched response in the prefix, and a tool error. No numeric exit was projected.
The runner reported partial coverage, closed the file and recorded aggregate evidence only. This
trial does not establish freshness, general session coverage or authentication.
The native preview uses fictional records and does not acquire a live source.

On 2026-11-20, a macOS fixture opened one exact JSONL constructed from a supplied
configuration root, project component and session UUID. It matched the UUID
and launch directory in the transcript and projected one read operation.
When the selected path was absent, a same-UUID file in another project was
ignored.
Identity conflicts, oversized or unfinished input, a FIFO, and symlinks at
the file, project or root all produced no activity. Reopening the path and
checking the open file's stamp refused rewrites and inode replacement. The same
symlink cases were traversable through Go's `os.OpenRoot` alone. This trial supplied a
fictional project component and tested the complete-input limit. The earlier
real Herdr transcript exceeded that limit.

A separate synthetic comparison on 2026-11-20 used candidate `1771283` with
a disposable suffix prototype. The source manifest SHA-256 was
`15c2aad762b837d4a41c27fc9bb62331a21303c59fcb52a089333d40a4380fba`.
The 6.1 MiB input contained a matching read request and result near the end.
The complete-input parser reported unavailable. The suffix prototype read at
most 2 MiB and reported the
read as finished with partial coverage. The request and result independently
matched the supplied UUID and launch directory. A conflict in an inspected
complete record produced no activity. A conflict outside the inspected range
did not affect the suffix result.
An orphaned response, a response without a matching directory and an earlier
response replayed across the display cutoff did not establish completion.
Separate synthetic tests exercised the checked-file reader and rendered the
Japanese timeline. Real launch-root selection, recent-record coverage and live
activation remain open.

On 2026-11-20, the disposable suffix candidate based on `1771283` replayed
the parent transcript generated by the standalone loopback fixture below. The
replay manifest SHA-256 was
`7834c2fe07036628083105a6fbfad674f329188c3b81bc8700b15a84094def4d`.
From the original 138314-byte input, both readers projected one tool request,
one response and one coverage gap. After synthetic leading padding increased the
input to 2960014 bytes, the complete-input reader reported unavailable and the
suffix reader projected the same row types and counts with partial coverage.
The fixture supplied the launch root, project component and session UUID.

On 2026-11-21, a synthetic view test on `664a92c` connected the existing Claude
fixture row action to the selected-file reader with a temporary root. Opening
the row initiated the first read and showed the selected transcript's action.
Hiding management discarded the timeline. After the selected file was removed,
reopening reported unavailable saved activity and kept the idle session status.
Same-UUID files in another root and another project stayed out of the timeline
throughout. The unavailable CLI-backed view exposed no fixture read action.
The test supplied the root and project and used a synchronous fixture reader.
Real launch-root selection and provider coverage remain open.

On 2026-11-21, an isolated AppKit comparison opened the fictional Claude
activity in the management window. With `e8b392f` the selected timeline
survived native application Hide. With `467131b` the selection and projected
records were clear when the application became hidden and stayed clear after
Show. Both prototypes exited after the check. The trial did not measure
physical keyboard focus or exercise a live transcript.

A separate AppKit comparison minimized and restored the management window.
The selected activity survived on `2daa022`. On `e710542` it was cleared while
the window was minimized and remained clear on restore. Both trials exited
normally.

Two disposable fixtures on 2026-11-21 exercised cancellation separately.
A file-reader overlay on `2b07447` canceled after the first file read returned
in each of the complete and recent reader modes. It discarded the result and
closed the selected file before returning. A view overlay on `b975df2` queued
the first selection's result, dismissed the timeline, and reopened the same
session before invoking that callback. The new result, session location and
idle status remained visible.
The fixtures cover cancellation after a read returns and disposal before UI
publication. Interrupting an outstanding OS read and live integration remain open.

The isolated macOS [pilot](ROADMAP.md#approval--one-session-claude-saved-activity-pilot-2026-11-21)
exercised its launch and dismissal paths with a fictional parent transcript.
The build used `cec57c8` with disposable application source SHA-256
`cb166247d5ff6df15824b00e3b0a946e5c29f0ef384bfb0d219d0e2e7dde23fb`.
The window started with zero read attempts. Invoking its open handler loaded
the reduced operation, time and result rows. Back, application Hide,
minimize, close and Quit cleared them. A late callback did not publish after
dismissal. A second open attempt kept the view cleared in a separate overlay
on the same revision with source SHA-256
`f71e98c014e21154678dd886a75dff0e34e01743abf2571a384e937d2c62d4c4`.
These checks invoked the window's open handler from the fixture.

The selected-session pilot used `cec57c8` with disposable application source
SHA-256 `8c020df7877bb99dc1bb20e6e1fc22578ad511ab9ec9ecf11640de35bdf61bb9`.
A fictional transcript verified the named native button's accessibility
press and the close path in this build. The real trial matched a single Herdr
session to its foreground Claude process and checked the exact file location
from the process's allowed launch settings. The native press started one
read attempt and published `unavailable` with no rows. Closing cleared the
view and its owner, and the app exited normally. The result verifies the
selected-source activation and unavailable state. The reason for unavailability,
projection of supported live records and physical input remain open.

A diagnostic rerun used `d86cd1d` and a disposable reader overlay. A new
one-session selection was verified against the foreground Claude process and
its exact launch configuration. The inactive AppKit window used an in-process
keyboard action to start one read. The recent reader reached framing and
returned `unavailable` with no rows. This locates the rejection in recent
framing, without identifying which boundary check failed. A fictional
control supported four rows in complete mode. Both runs closed the window,
released the reader, and retained only stage, coverage and count evidence.
The diagnostic executable's SHA-256 was
`e1c1829474f23ab123e210cac8108a2ce1c730b5747d236ec4423a9cd9341234`.

On `e5774ae`, an inactive window displayed four operation rows with partial
coverage from a fictional saved transcript. The selected suffix contained a
complete oversized JSON line followed by the supported records. Closing the
overlay disposed of the rows and reader, and the process exited normally.
This isolates the oversized-line case. A follow-up single-session trial with
the revised reader still returned `unavailable` with no rows. The process
disposed of its reader and closed the inactive window. The framing subtype
and a successful live projection remain open.

Two aggregate diagnostics on `10720bc` localized the subsequent empty result.
The recent reader passed framing. Independently bound operation records were
present before the last oversized line and absent from the remaining pairing
segment. Each trial selected one foreground Herdr-backed Claude session and
released its reader on close.

An inactive AppKit pilot using the reader in `8380560` displayed 119 operation
starts with partial coverage after one read of a selected foreground Claude
session in Herdr. The earlier starts carry their recorded times and no inferred
outcome. Closing the window cleared its rows and released the reader. This
trial covered one parent transcript.

The connected Sessions route in `552a9dd` opened a fictional parent and one
direct child in an inactive Japanese AppKit fixture. Back restored the parent,
then the Codex observation action remained available. A separate run displayed
one live Herdr Claude status with independently matched process and registry
metadata. The transcript path was unverified, so the native view did not offer
saved activity. Both runs closed their windows and exited. The runs used
in-process accessibility actions and did not exercise physical input.

An instrumented management trial based on `0f47675` supplied one fictional
parent and an exact file scope. In a hidden, inactive macOS window, the row's
native disclosure exposed the saved-activity action without reading the file.
Pressing the action published operations with recorded times and an explicit
tool error. Closing the window cleared the result. The fixture checked the
callback and view for sensitive-field canaries. Its in-process tests covered
focus on Back, stale callbacks, a wrong scope and disposal handlers for hide,
minimize and selection changes. The native run exercised the close route and
used fictional data.

The signed macOS management fixture on `23ff2f9` exercised the
`--claude-parent-pilot` entry with a supplied fictional Herdr observation.
In-process native accessibility actions opened the row and then the saved
activity. The selected file existed only after row disclosure. The view kept
the observation source visible and showed the operation time and recorded tool
error without exposing sensitive fixture fields. Closing the inactive window
cleared the rows and returned exit zero without a separate Quit action. The
route tests kept the observation source and time visible when the transcript
was missing or its identity did not match. Complete and recent reader tests
kept the parent request and excluded the competing result and another actor's
activity.

On 2026-11-21, a signed instrumentation build on `a9d5e2b` used the same
Management entry for a live Herdr parent. The executable SHA-256 was
`f88d4af1e720183c3610bb03c769a0a4335412dfa979c2826d362894e889c47f`.
The launcher took the session UUID from Herdr and matched its working directory
to the foreground Claude process. It checked the default launch root and
derived the project component, then rechecked the process before supplying the
descriptor on stdin. An in-process native accessibility press opened the
saved-activity view, which published 16 reduced operation rows. The window was
unfocused and the app inactive at each sampled stage. The probe closed the
window programmatically, verified that the rows were cleared, and observed
exit zero. The receipt retained aggregate results. Automatic source discovery,
physical input, and child transcripts remain outside this check.

On 2026-11-22, the signed fictional management fixture on `049a269`
opened the Claude parent disclosure and then its saved-activity action. A
native accessibility group exposed the exact UTC record timestamp and result.
Back restored the expanded session, disposed of the rows and left the read
count unchanged. The app was inactive at each sampled stage and exited
normally. Headless Japanese tests on `93f2890` at 360 and 450 points exercised
keyboard focus on the disclosure, the open action and Back. A separate 450-point
render checked light and dark high contrast at normal and 1.5× text size.
The light high-contrast status text and local background measured at least
16:1 after the correction. These fixtures used synthetic data, local test
keys and in-process native accessibility actions. VoiceOver speech and
physical keyboard input remain separate checks.

On 2026-11-22, a signed, instrumented Japanese AppKit fixture opened the
existing Claude parent pilot with a fictional Herdr observation, a null
binding and no configuration root or project component. The accessibility
tree retained the supplied busy state and Herdr source. Expanding the row
showed that saved activity was unavailable and exposed no action to open it.
The fixture closed itself while inactive and unfocused.

On 2026-11-23, consecutive live Herdr reads agreed on the selected Claude
observation. The signed, instrumented Japanese AppKit pilot used that observation
with a null binding. Its accessibility tree showed the reported busy state and
Herdr source. Expanding the row exposed no saved-activity action, raw session
UUID or full working directory. The app closed while inactive and unfocused
and exited successfully. A separate metadata probe could not open the default
session registry under its read restrictions, so saved-activity attribution
was unverified in this trial.

A follow-up on 2026-11-23 used the same-user Claude process list to open
only the corresponding owned, regular PID entries in the default session
registry. The full session UUID and working directory matched each currently
observed Herdr Claude row uniquely. A second observation confirmed the same
Herdr pane and terminal and an unchanged OS-reported process start time.
The probe did not open any transcript. This verifies the metadata join for
these sessions. For one row, `herdr pane process-info` also returned a unique
foreground Claude PID whose registry entry matched the UUID and directory.
The derived default project component contained an owned regular file for the
exact UUID. Its metadata alone does not establish the transcript's embedded
identity or a recorded child relationship.

The signed Japanese AppKit pilot then opened that parent through the saved
activity action. It displayed supported operation records from the recent
window. The parent exceeded the approved delegation-proof size limit, so the
view displayed the unverified-link status and did not offer a child action.
The accessibility check found neither the raw session UUID nor the full
working directory. The window opened and closed inactive and unfocused,
and the process exited normally. This verifies live parent activity and the
limit state for this source. Live child activity remains unverified.

A separate signed Japanese AppKit run selected a live Herdr parent whose
file metadata passed the delegation-proof size limit. The probe selected
the parent from metadata before opening any transcript. The view displayed
supported operations without the size-limit status. No verified child was
offered, so the probe did not open a child transcript. The inactive,
unfocused window closed normally. The result does not establish whether this
session ever delegated work outside the inspected range.

On 2026-11-24, a private Herdr 0.9.5 server ran Claude Code 2.1.327 in a
disposable pane against synthetic loopback replies. The bundled Claude hook
reported the session UUID to Herdr. `herdr pane get` and
`herdr pane process-info` agreed on the session UUID and working directory
through the hook report and foreground Claude launch. For this noninteractive
run, `herdr agent list` returned no rows and the pane state was unknown.
The headless MyGo test supplied an idle state and the known fixture project
location. The production parent pilot exposed the verified child action and
showed the recorded Read response. Back removed the child view. The visible
text excluded the session UUID, transcript filename and fixture content.

A follow-up used the same isolated versions and synthetic replies in an
interactive pane. `herdr agent list` and `herdr pane get` reported the same
Claude session UUID and working directory. The foreground Claude PID matched
the `claude agents --json` row in the disposable configuration root. The
reduced status line matched that UUID, working directory, and the generated
parent transcript path. While the startup permission dialog was open, Herdr
reported `idle` and Claude reported `waiting`. After the synthetic turn, the
headless MyGo test used the observed Herdr state and the matched location to
open the child, display the recorded Read response and return to the parent.
The launcher supplied these fields to the pilot.

On 2026-11-26, the native candidate in `47faa42c` was tested with Claude
Code using its existing login in a short Herdr pane.
The Herdr session UUID and working directory matched the selected foreground
process and the corresponding Claude PID metadata. The launcher passed that
verified descriptor to an inactive Japanese AppKit pilot with a MyGo
inspector. Native accessibility actions opened the selected parent and then
its sole direct child from Claude's actual saved records. The child showed
a Read operation, its recorded timestamp, and a recorded response. Back
cleared the child and returned to the parent without exposing a repeat
selection. The accessibility tree excluded the fixture name and contents,
the transcript location, and the session UUID. The pane and pilot window
were closed.

On `5fe29343`, the connected launch accepted one supplied parent descriptor
and a separate Claude CLI array on stdin. The signed fixture opened the
Japanese Management view without activating or focusing the app. Its
accessibility tree showed both sources and one saved-activity action. The
action displayed the fictional parent's recorded Read response. Back
restored both groups and removed the record. The fixture then closed normally.
This check used the local MyGo inspector and fictional input.

On `af162f77`, a signed Japanese AppKit fixture supplied the same session
UUID and working directory in two snapshot rows with different fictional
process IDs and in the verified parent. Both numbered location disclosures
were operable. Only the parent exposed a saved-activity action. The action
showed its recorded Read response, and Back restored both groups. The
fixture stayed inactive and closed normally.

### Claude standalone session and subagent trial (2026-11-18)

On 2026-11-24, Claude Code 2.1.327 ran in a disposable configuration against
synthetic loopback replies. The sandbox refused a second port and an unrelated
file. Separate runs produced a direct child and a nested pair. Claude wrote a
metadata sidecar for each child. The direct sidecar's tool-use ID matched the
parent tool result, which also named the child. The nested sidecar named its
spawning agent and matched the tool call and response in that agent's saved
records. The nested response omitted the child's structured ID. Its own saved
file recorded the synthetic Read response. Both processes exited normally.
This checks the installed producer and the matching fields with fixture data.
It leaves live sidecar discovery and binding open.

An overlay using the generated direct-child files tested the bounded parent
suffix plus exact sidecar as a candidate. The matching files corroborated the
visible launch. An incorrect tool-use ID, nested parent ID and oversized
sidecar were rejected. A second parent had the same suffix and sidecar with
a competing claim in the unread prefix. The candidate could not distinguish
the two, while the complete projection rejected the conflict when it was in
range. For the oversized input, the production entry displayed parent activity,
reported the proof-size limit and withheld the child link. This rejects the
bounded suffix and sidecar as a replacement for the complete uniqueness check.

On candidate `ec6733a`, Claude Code 2.1.312 ran in an interactive PTY without
Herdr, with a disposable HOME, a separate configuration root, hooks disabled,
and synthetic model replies from a loopback fixture. In that root,
`claude agents --json` returned the interactive session with the supplied
full `sessionId`, matching `cwd`, and `idle` before the prompt and `busy`
while the child request was held. In a different empty configuration root
under the same HOME, the command returned an empty array and created
`.claude.json` and `backups/`. The trial covers an interactive session and an
empty-root contrast. It does not validate the earlier confinement controls,
background sessions, actual account authentication, or all startup effects.

`kae ls claude --places-only --json` returned the project directory holding
the exact parent transcript. Its embedded session UUID and working directory
matched the listing. Claude linked the saved parent `Agent` call to its tool
result by tool-use ID. The result's `toolUseResult.agentId` matched the filename
and embedded `agentId` of the child under the parent session's `subagents/`
directory. The child records carried the same embedded parent `sessionId`,
and the child transcript contained its own assistant record after the run.
The parent result had `status: async_launched`, which establishes the
delegation link and launch, with completion requiring separate evidence.

On 2026-11-21, the standalone trial was repeated with Claude Code 2.1.323
and `CLAUDE_CODE_PROJECT_DIR_NAME=fixture`. In the populated configuration
root, the listing returned the expected UUID and CWD as `idle` and then
`busy`. Its PID, owner and controlling terminal matched the disposable
process. An empty configuration root returned no rows and created
`.claude.json` and `backups/`. The parent transcript was written under
`projects/fixture/`. The parent tool result again linked by ID to the child
filename and embedded child ID. The child carried the parent session UUID.

A macOS preview harness passed that exact parent file to the native timeline
with its known UUID and launch directory. The 360-point Japanese preview
rendered a coordination request, its response and a coverage gap, then
closed. Child linkage was checked separately in the fixture. This trial
covers disposable roots and synthetic model replies.

A second isolated Claude Code 2.1.323 run let the child read a disposable
file. The child's assistant request and user result carried the same tool
ID, parent session UUID, child ID, launch directory and sidechain marker.
The parent transcript had no Read request. The child transcript also had an
`api-request-blob` copy of the same result without a launch directory or
sidechain marker. The fixture projector uses the sidechain messages and
excludes the trace copy. A matching result establishes the recorded read,
while the child's final outcome remains unknown.

An isolated interactive run with Claude Code 2.1.323 and
`CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH=2` exercised a child delegating to a
grandchild. Claude saved their transcripts under the same `subagents/`
directory. The main transcript's paired `Agent` result identified the direct
child. The direct child's transcript contained a separate paired `Agent`
result identifying the grandchild. Each link carried `status: async_launched`.
The grandchild's transcript contained its own matched `Read` request and
response, with the same main session UUID and working directory and the
grandchild's own actor identifier. The main transcript contained no direct
launch for the grandchild. The run used a disposable configuration and
loopback model fixture, as in the direct-child trial.
On `51d7eb9`, the fixture replay projected the direct child and returned no
binding when given the grandchild as a direct child of the main transcript.
The nested fixture was then replayed in the 360-point Japanese macOS preview.
The grandchild appeared under its spawner. Its detail showed the full
parent trail and the grandchild's `Read` request and response.

Replaying those saved fixture bytes on `e7647d4` preserved the verified nested
link and the matching Read. Separate fictional sibling records with a shared
tool-use ID stayed with their own actors. Missing and competing parent links
withheld the affected child.

On 2026-11-22, installed Claude Code 2.1.323 ran without Herdr in a private
PTY against a loopback model fixture. The test used a disposable configuration
and the documented [`CLAUDE_CODE_TMPDIR`](https://code.claude.com/docs/en/env-vars)
to keep Claude's temporary files under the test root. Before launch, the
isolation control passed a write inside the fixture and a connection to the
mock provider, and rejected the outside canary, a second local port and fork.
Two sibling agents overlapped at the mock provider and each saved a completed
Read with the same tool-use ID. The parent recorded distinct `async_launched`
results binding the two actors. The next parent turn used the exposed
`SendMessage` tool to continue the first child. Its additional Read was saved
under the original actor in the same file and inode, preserving the original
byte prefix. The current projector gave each sibling only its own Reads and
kept the continued Read on the first sibling. The harness reaped the confined
process after forced termination. This verifies the saved lineage and replay
for the tested client and mock replies. A separate [saved-work check](#claude-saved-work-preflight-2026-11-18)
covers a live Herdr session supplied by a launcher. Automatic discovery remains open.

A signed, instrumented Native build on `c11020a` replayed byte-identical copies
of these Claude-generated transcripts through the explicit Management parent
entry with a fictional Herdr observation. Both child actions were visible.
Separate launches selected the continued child in Japanese and the sibling in
English. The continued child showed two recorded Read responses. The sibling
showed one. Native accessibility actions opened each record view and returned
to the parent, clearing the child's rows and consuming that window's one read.
The accessibility tree exposed no fixture filenames or tool-use IDs. Both
windows stayed inactive and unfocused, closed normally and left the test files
byte-identical. This covers the window's projection and cleanup for the saved
fixture. Live source selection and VoiceOver speech remain open.

On 2026-11-22, a disposable Management overlay on `e2fd6b4` exercised the
existing Claude parent entry with fictional files at exact paths. Opening the
parent and expanding its links left the child file untouched. Choosing one
verified direct child opened its own records, and Back restored the parent and
the originating control in the headless UI. Missing, malformed and mismatched
child files preserved the parent view. This fixture used synchronous reads.

An instrumented signed build from `fd8f70d` opened an inactive Management
window with fictional parent and child files. It exercised one explicit child
action, displayed two reduced child rows and returned to the parent. The Back
action cleared the child rows and left no second action available. The window
closed without taking focus. Separate runs closed, hid or minimized the
inactive window with a child open and confirmed row disposal. Selecting the
Account section in that window also disposed of the child rows. A 360-point
headless keyboard fixture reached the last of several equal-time child choices,
opened it and restored disclosure focus on Escape. Delayed and queued results
were exercised in lifecycle tests.

A separate run of that build matched one existing Herdr parent's launch scope.
Its parent file exceeded the complete-input window, so no eligible child action
appeared and no child transcript opened. The inactive window closed and the
probe retained counts and fixed statuses. The pilot exposes one bound session.
The [saved-work check](#claude-saved-work-preflight-2026-11-18) also covers a
short live parent whose direct child could be verified.

A signed, instrumented window replaced one fictional binding with another
while the first child records were visible. The replacement cleared the
child and opened only the second parent's Search record. The window kept the
one-child allowance consumed, stayed inactive and unfocused, and closed
normally. Native view tests also cover a queued child result and keyboard
focus on the replacement row. The instrumented transition does not add a
multi-session live entry point.

On `c68f6c2`, synthetic tests exercised the extended delegation proof at 8 MiB,
one byte over the cap and with a conflicting delegation outside the displayed
tail. The cap and conflict cases preserved the parent view and withheld the
affected child. A signed, instrumented Native fixture with a 2,462,103-byte
parent opened one direct child and showed two reduced rows. Back cleared those
rows, then the window closed. It stayed inactive and unfocused. The confirmed
Herdr parent's file size was above 8 MiB at the metadata preflight. No transcript
content was read in that preflight. Live direct-child acceptance remains open.

A follow-up on 2026-11-22 ran two independently started Claude Code
2.1.323 interactive clients in the same disposable working directory
with loopback model replies. Under the read-only observation policy,
`claude agents --json` returned both rows with distinct PIDs and session
UUIDs. A signed, instrumented Japanese window gave only the row with the
launcher's matching PID, UUID, working directory and supplied file binding
a saved-activity action. Both rows stayed visible. Wrong PID, working
directory or UUID and a duplicate UUID with a different PID were rejected
before opening a window.

The same window opened the matched parent's saved records and selected one
of its two direct children. It rendered two recorded Read responses and
discarded the child on return to Sessions. The window stayed inactive
and unfocused and closed normally. The disposable configuration tree was
unchanged during observation, and the launcher reaped both clients. This
covers a same-directory collision using the installed CLI with a confined
fixture. It does not establish how to discover or verify a live multi-session
configuration root.

On 2026-11-23, a signed Japanese connected Management fixture supplied one
standalone status-line binding. Its explicit parent action showed a recorded
tool error, and Escape cleared the records and returned focus to the action.
The view showed status-line provenance and withstood the check for absent child
controls. The instrumented window stayed inactive and unfocused. Both the
descriptor and transcript were fictional.

On 2026-11-24, a standalone Claude session supplied the reduced status-line
binding for one live parent. The read-only agent list and process metadata
matched the session and launch directory independently. The exact parent
contained several lines over the per-line limit. The Japanese in-process view
showed one command with a recorded response through the bounded projection,
then discarded it and restored focus on Back. This trial exercised the live
file and standalone route through the view harness.

The standalone and connected Sessions entries were then opened in signed,
instrumented Japanese AppKit windows from `ca74301e`. Both used that same
status-line observation and approved parent transcript. The connected entry
used a fictional quota CLI. The work-record action received focus, and
app-local Enter opened the saved activity with a recorded command response.
App-local Escape removed the records and restored focus to the action.
The accessibility trees omitted the checked session identifier, transcript
path and command string. The windows stayed inactive and closed.

With the read policy narrowed to the registry directory, the installed CLI
failed to start the listing even though a control could read the target
registry file. A temporary bootstrap home with a registry link and minimal
fictional settings allowed startup from that home but did not reproduce the
two observed rows. Passing the real fixture working directory instead
produced a permission error while reading that directory. The narrowed
policy continued to deny file writes, the configuration canary and both
network probes. Neither check used a real home.

A separate disposable macOS reader observed the two interactive clients
directly through the owned registry directory. It compared the named PID
with the running process's UID, executable and kernel start time. It also
checked file identity and refused symlinks. The observer passed controls
for registry reads, denied configuration-canary reads, denied writes and
denied both network probes. Both running entries appeared. In separate
controls the reader withheld a record claiming a different executable, a
timestamp from before the named process started, a symlink and a retained
record for an exited PID. These checks used a disposable registry and
did not establish a saved-transcript binding.

A follow-up on `fb7b51a` compared the reported working directory with macOS
`PROC_PIDVNODEPATHINFO` before and after reading each disposable registry entry.
Both interactive Claude Code 2.1.323 entries matched the kernel directory.
Changing only one entry's reported directory withheld that entry while its
Claude process was still running. The observer's control allowed registry
reads and denied configuration-canary reads, writes and both network probes.
Configuration-root selection still requires separate evidence.

A signed Japanese fixture received the reduced snapshot through stdin.
It displayed the work locations, observation time and idle or unknown
states. No saved-activity action or raw UUID appeared in the accessibility
tree. The window stayed inactive and unfocused, closed normally and the
configuration tree remained unchanged. This checks the metadata-only
route from a confined fixture. Actual root selection and live activation
remain separate checks.

The [supplied Claude session list](../desktop/PILOTS.md#supplied-claude-session-list)
also accepted output from installed Claude Code 2.1.327 observing an
interactive process in a confined, disposable launch root. The signed Japanese
window displayed the reported work location and its import time while
inactive and unfocused. The accessibility tree withheld the session identifier
and any saved-activity action. The fixture closed the window and reaped its
Claude processes. Separate fictional window trials verified dismissal on app
hide, window hide and minimize.

On 2026-11-23, an overlapping macOS sandbox rule denied opening both the
fixture and live registry directories. Excluding the permitted paths from
that deny rule opened both directories while a fixture parent directory
remained blocked. A separate probe then allowed only the registry directory
and the file for the selected Herdr foreground Claude PID. It matched the
exact conversation UUID and working directory, checked the registry start
time against the process start, and rechecked the foreground identity after
reading. A fixture denied access to a neighboring registry file. The live
receipt kept only match results. No transcript or account data was read, and
the result does not establish the saved project component or transcript path.

The same restricted probe supplied a matched live row to the signed Japanese
session snapshot over standard input. The accessibility tree showed the short
work location, import time, standard-input source and unknown process state.
The view kept the unverified scope label and exposed neither a session ID nor
a saved-activity action. The app opened and closed inactive and unfocused,
and the instrumented launch exited successfully.

On 2026-11-23, a macOS descriptor probe recognized a fixture transcript
while its owner held the matching path open. It returned no match after
close, for a different UUID or root, or for a nested subagent path. In the
selected live Herdr foreground Claude process, the same probe found no open
descriptor for its UUID under the default root that held its registry entry.
The foreground identity matched before and after the sample. This probe
queries open-file metadata only. It leaves the live transcript path unknown.

On 2026-11-24, a signed instrumented Japanese window from `9cc09d1f`
displayed the combined Sessions input using an actual Herdr Claude observation
and its matching registry entry. The foreground process, full session ID,
working directory and startup time matched across the restricted registry read.
The native window exposed both source groups and the missing-binding status.
The accessibility tree omitted the raw ID and the saved-activity action.
The open-file metadata check yielded no matching transcript handle. No
transcript was opened. The foreground Claude process stayed the same and
the inactive window closed normally.

On 2026-11-25, Claude Code 2.1.327's `claude agents --json --cwd` returned a
row matching the verified live Herdr PID and session UUID while networking and
file writes were denied. The matched row supplied no transcript path. Herdr
and the kernel still reported the same foreground identity after the read.
The official listing establishes a corroborating live row in this setup.
The explicit saved-activity action still requires a transcript binding.

### macOS terminal destination preflight (2026-11-18)

On candidate `53f0be2`, a disposable child launched with `forkpty` reported
the current UID, a stable process start time, and a controlling device
matching the PTY's character-device ID via `proc_pidinfo(PROC_PIDTBSDINFO)`.
After terminating and reaping that child, the lookup returned no record.
The installed Ghostty 1.4.0 scripting dictionary exposes foreground `pid`,
`tty`, and terminal `focus`. The installed Terminal.app dictionary exposes
tab `tty` and `selected`. This preflight exercised process metadata and
inspected the dictionaries. The
[return-to-session checks](ROADMAP.md#return-to-session-checks) cover
matching a real app tab and changing its focus.

### Herdr return-to-session trial (2026-11-18)

On candidate `59f3534`, Herdr 0.9.5 hosted a disposable Codex terminal in a
sibling pane. The trial supplied synthetic session references via
`pane report-agent-session`. After verifying the exact reference against
`pane get`, `agent focus` moved focus to the selected pane. After replacing
Codex in the same pane with a different reported session, the trial detected
the stale reference and skipped focus. A query against a missing socket failed.
The trial restored caller focus and closed its pane.

The installed `herdr api schema --json` exposes only a `target` string for
`agent.focus`. It provides no expected session reference with which the
server could reject a replacement between the read and the focus request.

On 2026-11-23, Herdr 0.9.5 returned the inherited Codex conversation for
the current pane. The pane's sole matching foreground Codex process agreed
with macOS on the foreground process group. Its owner, kernel start time
and controlling terminal were stable across repeated reads. The pane shell
shared the controlling terminal but belonged to a different process group.
The probe retained match results only. The terminal verified here is the
pane PTY. Host client selection and focus remain separate checks.

On 2026-11-22, an isolated Herdr 0.9.5 server ran with two pseudo-terminal
clients and two fixture tabs. The server accepted a request that included an
unsupported, deliberately mismatched `expected_session_id` field and selected
the requested pane. Both clients rendered newly emitted text from the target
after the request. Before the request, both displayed the original pane and
neither received new text from the target. The fixture server and clients all
exited. The trial did not involve a terminal window or macOS activation.
A follow-up in the same isolated setup compared `agent.focus`, `tab.focus`
and `pane.focus`. Each accepted requests containing unsupported mismatched
session and client fields and selected the target in the server. Only
`agent.focus` made the target text appear in both attached client views.
The other methods left both views on their previous tabs in this trial.
After each attempt both clients received a fresh marker from the restored
original pane. Client-specific focus and host-window activation remain open.

In a separate Herdr 0.9.5 fixture, `herdr agent attach` opened the target in
a new pseudo-terminal. The original clients still displayed the first tab
and the server selection stayed on it. When the reported session ID in
the target pane changed, the new client kept receiving that pane's output.
A second fixture decoded the frames from `herdr terminal session observe`.
The existing direct writer's input reached the target before and during
observation. Input sent to the observer stayed local. The observer also
received output after the target's reported session ID changed. Both
fixtures closed their clients and server.

On 2026-11-22, a static check of the installed Herdr 0.9.5 schema found
only a target for `agent.focus`, `pane.focus` and `tab.focus`. Neither an
existing-client selector nor an expected conversation reference appeared.
The [tagged one-shot pane reader](https://github.com/herdrdev/herdr/blob/v0.9.5/src/app/api/panes.rs#L1461-L1499)
also returns text without a conversation reference. The schema check used
no live socket or focus operation.

On 2026-11-23, `herdr pane process-info --current` identified the caller's
foreground Codex process. A read-only macOS process query for that PID
confirmed the same process group and found a controlling TTY and start time.
The commands queried state only. Identifying the attached terminal client
and guarding against a later replacement remain separate checks.

On 2026-11-24, the installed CLI and running Herdr server agreed on protocol
22. The current pane still matched the exact calling Codex conversation.
The pane lookup supplied a revision and terminal ID, and the process lookup
supplied one foreground process and a process group. The installed request
schema lists `target` for `agent.focus`, `tab_id` for `tab.focus`, and
`pane_id` for `pane.focus`. It lists only an `active` boolean for
`client_shell.surface.set`, which applies to the requesting
client shell. The focus requests have no condition for the reported revision
or conversation and no selector for the intended client. No focus call was made.
See the [Herdr socket API](https://herdr.dev/tui/docs/socket-api/#schema).

A follow-up on `5e5cb42f` compared the active Herdr Claude observation
with the selected PID's restricted Claude registry entry. The session ID and
working directory matched, and the registry timestamp was consistent with the
process launch. The macOS kernel reported a stable
start time and controlling TTY for the matched Claude process and for the
calling Codex process. Each Herdr foreground group matched the kernel group.
Their TTY devices differed, and each pane shell shared its own pane's TTY
while belonging to a different process group. This identifies the two
inner pane terminals. The live Herdr session snapshot exposed no host-client
selector, and the trial invoked no focus operation.

A separate prompt-free macOS Apple Events preflight from the command runner
returned `procNotFound` for both Ghostty and Terminal.app. This result leaves
GUI-runner authorization and terminal focus unverified.

On candidate `1da9d7d`, a named disposable agent received focus through its
name. After Codex exited and a new Codex process occupied the same pane,
the old name failed to focus a target and the replacement stayed unfocused.
Assigning that name to the replacement made it resolve again. A name can
protect against ordinary process replacement while it remains assigned to one
occupant. This trial does not verify conversation changes within one process.

An ad-hoc-signed accessory app launched in the GUI session found both Ghostty
and Terminal.app running. Its prompt-free Apple Events preflight returned
`errAEEventWouldRequireUserConsent` for both focus calls. The probe did not
request consent or send a focus event. Authorization is specific to the
sending app.

### Ghostty terminal focus trial (2026-11-18)

On candidate `2293125`, the signed disposable GUI probe received macOS
Automation consent for Ghostty 1.4.0. It created two tabs with the same
working directory and distinct test processes. The processes independently
reported their PIDs and TTYs. `proc_pidinfo(PROC_PIDTBSDINFO)` and the terminal
device numbers confirmed both process-to-TTY bindings. From the second tab,
the probe looked up the first tab's exact TTY in the fixture window, focused
that surface, and verified its TTY and stable surface ID in Ghostty's front
window. Both test processes exited.

The initial probe could switch tabs but failed to validate the PIDs supplied
by Ghostty. The successful run used the fixture processes' own PIDs for
verification. It covers the Ghostty focus path; the production binding from
provider session to process and the Terminal.app focus path remain open.

### Terminal.app focus and Claude process binding (2026-11-18)

On candidate `494e363`, the disposable GUI probe received Terminal.app
Automation consent. It verified each new fixture window's selected tab by
TTY before recording its window ID. Both tabs shared the same working
directory. With the second window in front, the probe resolved the first
tab by exact TTY within its verified window, selected it, and confirmed the
front window ID and selected TTY. Both fixture PIDs matched the respective
TTYs by device number, and cleanup of the fixture windows succeeded.

An isolated macOS PTY check of the native process guard accepted the
same-owner foreground process and its exact device. It rejected another TTY,
the original process after the foreground group moved to a different process
on the same TTY, and the original PID after exit. No terminal window was used.

Separately, Claude Code 2.1.312 ran in an isolated interactive PTY with
loopback model replies. The exact UUID in `claude agents --json` returned the
spawned Claude PID when idle and busy. The macOS process lookup matched the
owner and controlling TTY, and found no process after that PID was reaped.
Claude's `startedAt` was 611 ms later than the kernel start in this run.
The kernel value supplies an observed process identity to recheck. The
single observed offset does not establish a tolerance for stale registry rows.

On 2026-11-21, a standalone PTY fixture at `6c4d63c` used the same process
lookup to match a child to its controlling TTY and reject a second TTY. One
terminal session stayed open while its child exited and was replaced. The
lookup rejected the reaped PID, while the new child matched the original TTY.
The captured process identity check rejected the replacement with a different
PID. Window activation and reuse of the same PID are separate checks.

On 2026-11-22, a disposable `forkpty` fixture put two processes in separate
groups on the same controlling TTY. `proc_pidinfo(PROC_PIDTBSDINFO)` returned
the same device for both, with only one process group matching the TTY's
foreground group. After `tcsetpgrp` changed the fixture's foreground group, both
PIDs and their start seconds and microseconds stayed the same. The lookup
identified the original group's loss of foreground status. The fixture exited
successfully.

In a separate disposable PTY on 2026-11-22, executing the same binary again
preserved its PID, owner, start time, controlling TTY, foreground process
group and executable path. Executing a separate copy changed only the path
among those fields. A registered `EVFILT_PROC` observer received `NOTE_EXEC`
and then `NOTE_EXIT` in both runs. Both children exited and were reaped.

Claude Code 2.1.327 then ran in a separate, network-denied interactive PTY
with a disposable configuration. A write-denied `agents --json --cwd`
observer returned the supplied session UUID and the running Claude PID.
After `/clear` in that PTY, the same query returned a new UUID for the same
PID and working directory. The kernel start time, owner, controlling TTY
and foreground process group stayed the same. The registered process
observer received no execution or exit event across `/clear`. The child was
reaped. This verifies a conversation change within the same process. No
terminal app was opened or focused.

On 2026-11-23, an isolated Claude Code 2.1.327 fixture used two PTYs in the
same working directory with the same starting conversation UUID and separate
configuration roots. A return-action probe re-read the exact conversation and
compared the process identity, foreground group and controlling device with the
selected slave TTY. The exact match reached an inert callback and the other
TTY was refused. After `/clear`, the PID, kernel start, CWD and TTY stayed the
same. The old conversation was refused and the new binding reached the
callback. Both clients were reaped. Host-window selection, macOS Automation
and the interval between validation and a terminal's focus action remain open.

In a separate Claude Code 2.1.327 PTY fixture on 2026-11-22, the scoped
`agents --json --cwd` query reported the new UUID after `/clear`, with the same
PID, reported start time and working directory. Before the next prompt, the
configured statusline callback reported the new UUID and its exact transcript
path, both the old and new transcript files existed, and the loopback provider
received no additional request. The next fictional turn produced an assistant
record bound to the new UUID. This checks the callback in the configured fixture
and shows why the old file's continued existence is insufficient evidence that
it belongs to the current conversation.

A follow-up with the isolated launcher examined the first fictional Read tool
call and its result after `/clear`. Both records used the new UUID in
`sessionId` and the previous UUID in `session_id`. A separate control reached
the selected-file reader after selecting the new UUID. Its log also contained
the conflicting secondary ID and the reader withheld activity. In the
disposable copy, changing only the secondary ID values to the new UUID
restored the expected projection. The two fields can disagree in this
installed Claude version even when the current conversation and transcript
path match.

In a disposable Claude setup, the configured `PreToolUse` and `PostToolUse`
callbacks for a fictional Read both reported the new conversation UUID and
the exact path after `/clear`. The saved operation records in that run
still contained both UUIDs. The callback projection kept the event type
and identity-comparison results. This tests the callbacks as an independent
event source in the fixture.

### Native shortcut and notification preflight (2026-11-18)

On candidate `1da9d7d`, a disposable accessory app built with the prototype's
MyGo v0.9.2 dependency registered a global shortcut in the GUI session,
rejected a duplicate registration in the same app, and released the shortcut
before exit. The packaged app reported notification support. The trial did
not send a notification or a keypress. Delivery, click routing, collisions
with another app, and focus transfer to the kagikae panel remain unverified.

On candidate `63e0dce`, Codex computer use sent the configured shortcut to the
packaged synthetic menu-bar app. Its Japanese overview became visible and
exposed its account rows through accessibility. A repeated interaction timed
out in the automation tool. A separate native harness using the same tray and
shortcut functions delivered an in-process Carbon event, opened the panel,
reopened the same panel after hiding it, and confirmed unregister on quit.
The harness also rendered distinct neutral and waiting icons. Focused tests
cover explicit observations, unknown and expired evidence, and invalidated
callbacks.

On candidate `331510d`, a separate app reserved the test shortcut and the
prototype reported the native registration conflict in Japanese. In the
GUI harness, a synthetic managed-server report activated the AppKit tray
indicator and the real expiry timer cleared it. An in-process Carbon event
opened and reopened the same panel, and the key could be registered again
after quit. The updated production app launched, while computer use timed
out attaching to its hidden panel. End-to-end keyboard delivery on this
candidate and focus restoration to another app remain to verify.

On 2026-11-19, two isolated kagikae fixtures from `0b270e0` launched via
LaunchServices. The tray registered the configured shortcut while its panel
stayed closed. The other fixture displayed its window without gaining
foreground focus. Both fixtures reached their planned quit callbacks. The
test stopped before sending a key, leaving external key delivery and focus
restoration unverified.

## ChatGPT apps opened by kae

The premises of `kae app` ([CLI.md](CLI.md) § kae app Semantics). Only the last trial below ran
the finished commands, and no re-executor in this repository reaches any of them.

### Login copy without a refresh token — isolated provider (2026-12-17)

Two Codex builds, the app's bundled 0.178.0-alpha.5 and 0.177.3, ran with fictional
logins against a local provider that stood in for OpenAI, five times per condition.
Both behaved alike except where noted.

| Condition | Result |
|---|---|
| sign out with the copy | the access token was sent for revocation once; no refresh request |
| sign out, with `other_sessions` in the file | 0.178.0-alpha.5 also sent the other account's refresh token; 0.177.3 did not |
| sign out, `CODEX_REVOKE_TOKEN_URL_OVERRIDE` at a closed port (Codex CLI only) | nothing reached the provider; the local file was deleted |
| copy replaced by rename before its last five minutes | no refresh request; the new token was used |
| copy left into its last five minutes | a refresh was tried, and `account/read` answered "not signed in" while turns still ran |
| copy expired, then replaced by rename | the next turn worked |
| copy of another workspace put in its place | not adopted; turns failed |
| `last_refresh` absent | turns failed |

What the real provider answers to a refresh with an empty token, and whether revoking an
access token ends the login it came from, was not tried.

### Revocation address and proxies — isolated provider (2026-12-17)

The app's bundled Codex 0.178.0-alpha.5 signed out of a fictional copy, once with
`codex logout` and once with `account/logout` of its app-server per condition, with
`CODEX_REVOKE_TOKEN_URL_OVERRIDE` at port 9 of `127.0.0.1`, where nothing listened. A fake
proxy on another local port kept every byte it was sent and answered `CONNECT` with success.
Each of `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY` and their lowercase forms was set alone, then
all six together. Both commands and both spellings gave the same results.

| Address | Proxy variable | What the proxy received |
|---|---|---|
| `http://127.0.0.1:9/…` | none, `HTTPS_PROXY` | nothing of the sign-out |
| `http://127.0.0.1:9/…` | `HTTP_PROXY`, `ALL_PROXY`, all | the request with the access token, in plain text |
| `https://127.0.0.1:9/…` | none, `HTTP_PROXY` | nothing of the sign-out |
| `https://127.0.0.1:9/…` | `HTTPS_PROXY`, `ALL_PROXY`, all | `CONNECT 127.0.0.1:9`, then no readable token |

In every condition the sign-out succeeded, the local file was deleted and nothing reached the
provider. The proxy settings of macOS itself and a proxy that
presents a trusted certificate were not tried.

### Conversation database — isolated provider (2026-12-17)

The same Codex completed one turn per condition and left its databases,
`thread_history_1.sqlite` among them, in one place only: `CODEX_HOME` without either
setting, the directory of `CODEX_SQLITE_HOME` when that was set, and the directory of
`sqlite_home` in `config.toml` when that was set, with or without the variable.

### Two apps on one Mac (2026-12-17)

Observed with the ChatGPT app 26.1212.32238 on one macOS machine, by starting it by
hand the way `kae app open` does.

- With a copy in the ordinary shape (`auth_mode` `chatgpt`) and an empty refresh token,
  the Local Work executor connected at the first try. A copy in the
  `chatgptAuthTokens` shape failed six times in a row.
- `open -n -b com.openai.codex` with `--env` for `CODEX_HOME`,
  `CODEX_ELECTRON_USER_DATA_PATH` and `CODEX_REVOKE_TOKEN_URL_OVERRIDE`, and
  `--args --user-data-dir=…`, started the app on that place.
- Starting it twice on the same place left one window and one process. The PID in
  `user-data/SingletonLock` was the app's main process.
- The app wrote the settings left out of its copy (`notify`, `CODEX_HOME`,
  `NODE_REPL_TRUSTED_*`) with paths of its own home. The real `config.toml` did not
  change.
- Replacing the copy by rename while the app was open kept the executor connected.
- Apps of two accounts were open at the same time.
- While only such an app ran, `open -b com.openai.codex` created no process and showed
  its window. The Dock was not tried separately.
- Control of the Mac by dot asked for permission again in each place.
- `user-data` came to hold entries without write permission, which an ordinary
  recursive delete could not remove.

### Finished commands on the real app (2026-12-17)

`kae` built from `b59ce26d` ran on one macOS machine with the ChatGPT app 26.1212.32238,
which updated itself to 26.1212.42035 during the trial. The regular app used the login of
main and the app kae opened that of side.

- With the regular app closed, `kae app open codex side` started the app without a browser
  approval. A person confirmed that the two windows showed different accounts and that the
  app answered.
- The same command again reported `already_running` `true` and added no process.
- While only that app ran, `kae app open codex` started the regular app as a process of its
  own, both times.
- The real `auth.json` did not change. The one in the app home had an empty refresh token.
- The real `config.toml` did not change in the 25 seconds with only the app of side open. It
  changed 11 and 8 seconds after the two starts of the regular app, which writes it itself. No
  path of the app home was in it.
- That made the next `kae app open codex side` copy the settings again once. The two copies
  differed only in `BROWSER_USE_CODEX_APP_VERSION` and `NODE_REPL_TRUSTED_SERVICES`, both
  with the app version in them. Other tools added and removed the `trust_level` of projects in
  the real file meanwhile. Later builds do not copy for these.
- With an update waiting that the app of side had downloaded, quitting that app with Cmd-Q made
  its updater send a quit to the regular app 0.13 seconds later. The regular app quit without
  asking, the update was installed, and neither app reopened.
- Without an update waiting, Cmd-Q quit only the app of side, and `kae app list` then showed it
  as not running.
- After the update, the app of side and then the regular app beside it opened as before.

Not yet observed: whether quitting the regular app while an update is waiting quits an app that kae
opened too; whether the app writes a bundled marketplace again; whether dot's
permission stays with a place; the renewal replacing the copy of an open app, with the watch and
after a re-login; sign-out inside the app; `kae app rm`; the refusal in a terminal inside the app;
an update that restarts the app by itself; `kae app open codex` bringing the regular app to the
front while both are open; and `kae use` with such an app open.
[ROADMAP.md](ROADMAP.md) § ChatGPT apps of other codex accounts tracks them.

### Bringing one of two copies to the front — fixture app (2026-12-17)

On macOS 27.2.1, two processes of a small fixture app with one bundle id ran side by side, with
a terminal in front. `osascript`, started from a command line outside both, took the
`NSRunningApplication` of one process ID and activated it.

- In four tries, alternating between the two, the named process was the frontmost app
  94 to 109 ms later. Activating the terminal's own process brought it back.
- No permission dialog appeared. A bundle id that did not match, and a process ID that did not
  exist, activated nothing.
- `launchDate` was empty for the two processes, which had been started directly, so kae reads
  the start time from the kernel.

The ChatGPT app was not used. Not tried: a window minimized to the Dock, an app with every
window closed, another Space or a full-screen app.

## Login copies for a further Codex

The premises of [CLI.md](CLI.md) § A second Codex on one account. codex-cli 0.177.3 ran on macOS
with fictional logins against a local provider that stood in for OpenAI. A sandbox let it reach
that provider only, and neither the real home nor the Keychain. No re-executor in this
repository reaches these trials.

### Two shapes of a copy (2026-12-17)

Each condition ran five times per shape, with the same result every time. "Replaced" is a newer
copy put in place by rename.

| Condition | `chatgpt`, refresh token empty | `chatgptAuthTokens` |
|---|---|---|
| terminal, valid copy, replaced later | turns work; the new token is used from the next turn | the same |
| terminal, started in the last five minutes | 4 renewal requests and the sign-in screen; no turn, also after a replacement | no request; turns work, and the new token is used |
| terminal, open when the last five minutes begin | 1 renewal request; turns work | no request; turns work |
| terminal, started on an expired copy | 4 renewal requests and the sign-in screen | no request; Codex ends with an error (401) |
| terminal, started with a token the provider refuses | 1 renewal request; Codex ends with an error | no request; Codex ends with an error |
| terminal open, then the provider refuses the token | 1 renewal request; turns fail until a replacement | no request; each turn fails after 18 tries, until a replacement |
| `codex exec`, valid | exit 0 | exit 0 |
| `codex exec`, in the last five minutes | exit 0, 4 renewal requests | exit 0, no request |
| `codex exec`, expired | exit 1, 4 renewal requests | exit 1, no request |
| `codex exec`, token refused | exit 1, 1 renewal request | exit 1, no request |
| `/logout`, `codex logout` | the file is deleted and the access token sent for revocation | the file is deleted, nothing is sent |

Codex wrote to `auth.json` in none of them, apart from the sign-outs.

### One conversation from two homes (2026-12-17)

Two homes shared `sessions` by a link. With separate `thread-writer-locks`, a second Codex
resumed a conversation that the first had open, and both wrote to its file. With that directory
linked too, `codex exec resume` exited 1 with "already has an active writer", the terminal said
that the conversation is open elsewhere, and the first Codex went on. One trial per form.

### Links in the home of a copy (2026-12-17)

With links to files that do not exist yet for `config.toml`, `AGENTS.md`, `rules` and `prompts`,
`codex exec` completed its turn, and `codex features enable` created `config.toml` at the target
and kept the link. With `model_instructions_file = "./inst.md"` in a linked `config.toml`, Codex
looked for the file beside the link and exited 1. One trial each.

An approval saved for later commands, through the app-server of codex 0.177.3 and a fictional
provider, one trial per form:

| `rules` in the Codex home | What Codex did |
|---|---|
| missing | created `rules/default.rules` in its home; the next start did not ask |
| link to a missing directory | ran the command, warned `Failed to apply execpolicy amendment` and saved nothing; the next start asked again |
| link to an empty directory, or to one with `.kae-placeholder` | saved `default.rules` behind the link; the next start did not ask |

With `kae run` and no `rules` anywhere, the approval saved in the home of a copy was in
`.shared-run/rules`, and Codex on the shared-config login did not ask again. The real Codex home
got no `rules`.

### Finished commands (2026-12-17)

`kae run codex side -- codex exec …` ran three times at once. The first used the shared-config
login and the other two a copy; all three completed their turn and exited 0. The shared-config
login and the real `auth.json` did not change, and no renewal or revocation was sent. A resume of a
conversation that another launch had open was refused by Codex.

Not yet observed: a real login and provider, including whether the provider accepts
`chatgptAuthTokens` on every route Codex uses; the watch replacing the copy of a running Codex from a
real renewal; a terminal launch that cannot join the account's server; and Linux.

## codex resident processes — local acceptance (2026-10-06)

Observed on 2026-10-06 on one macOS machine with codex 0.160.1, the managed daemon
of the real codex home, a live ChatGPT login and the ChatGPT app installed, while
main was at `d3bbd47`; the kae build the operator ran is not part of the record.
This is the first part of the acceptance [ROADMAP.md](ROADMAP.md) § Current work
order tracks for codex resident processes; unlike the 0.160.0 observation in
[ADAPTERS.md](ADAPTERS.md) § Resident processes, it ran daemon commands. No
re-executor reaches it.

| Question | Observed | Not measured |
|---|---|---|
| What `daemon version` and `daemon restart` print | `codex app-server daemon version` printed one JSON object: `status` (`running`), `backend`, `managedCodexPath`, `managedCodexVersion`, `socketPath`, `cliVersion`, `appServerVersion`. `restart` printed the same shape with `status` `restarted` and a `pid`. | |
| Does `daemon version` start a daemon | Under a `CODEX_HOME` with no daemon it exited 1 with `failed to connect to <home>/app-server-control/app-server-control.sock`, and no daemon started. | |
| Does `daemon version` need the network | Under `sandbox-exec` with IP send and receive denied it printed the same output in 0.07 s. | Whether it attempts a connection that the sandbox refused. |
| What a daemon holds after a switch | A daemon started hours before kae switched `auth.json` answered `account/read` with `refreshToken: false`, some time after the switch, with `account` null, `workspaceRouting` null and `requiresOpenaiAuth` present. It held no account, not the previous one. The value of `requiresOpenaiAuth` in that answer was not recorded; the restarted daemon, under the default `model_provider`, answered `true`, and upstream derives it from the provider rather than the login. The live credential was a ChatGPT login with `tokens.account_id`; kae read the daemon as `unknown` and only warned. | Whether `account/read` itself contacts the network. |
| Restart and its stdio | `codex app-server daemon restart 2>&1 \| cat` finished in 0.45 s, so the daemon it starts closes the stdio it inherits. After it, `account/read` named `account` (`type`, `email`, `planType`) and `workspaceRouting` (`chatgptAccountId`, `backendOrigin`, `accountRoutingOverride`), and kae doctor's daemon warning was gone. | |
| Daemon and credential namespace | `workspaceRouting.chatgptAccountId` after the restart equalled the live `tokens.account_id`. | |
| Rollout and credential namespace | In 7 of the shared home's 60 newest rollouts, the first line's `session_meta.payload.creator_account_id` equalled the live `tokens.account_id`; the rest did not. | |
| `osascript` and Automation (TCC) | `osascript -e 'application id "com.openai.codex" is running'` returned `true` in 0.06 s without a permission dialog. | Whether `quit` needs the Automation permission, which the second part below answers for this machine; the app's y / n paths and its quit confirmation dialog, of which the third part below records the y path and the dialog. |
| Daemon and `PATH` versions | The daemon runs from its own copy of codex under `~/.codex/packages/app-server-daemon/`, apart from the `codex` on `PATH`; both were 0.160.1. `codex app-server daemon update` exists. | What a restart does when the two versions differ, which the fourth part below answers. |
| Which sessions use the daemon | An existing `codex resume` TUI process was not connected to the daemon's socket. | Whether a newly started TUI connects, which the second part below answers. |

Also not measured in this first part: whether a resident process still on the old
account writes a refreshed token back to `auth.json`, which the fifth part below
answers; the second part below records what a round trip of switches did to the
account left behind.

### Second part: switch round trips

Measured by the operator's agent on 2026-10-06 on the same machine with codex
0.160.1, switching with kae between two ChatGPT accounts, main and side, while main
was at `cba31a9`; the kae build the operator ran is not part of the record. Each row
is bounded to what was inspected; an inference is marked as one.

| Question | Observed | Not measured |
|---|---|---|
| What happens to the account a switch leaves | Over round trips between main and side, upstream invalidated the refresh token of the account a switch had left: the daemon's log showed `token_revoked` / `refresh_token_invalidated`, while kae's credential for that account still matched its account id and its access token had not expired. With the daemon, the ChatGPT app and a `codex resume` TUI running since 2026-09-30 and not connected to the daemon all resident, it happened twice in 3 round trips. With the daemon alone it did not happen in 4 round trips, nor with the daemon and the app quit and relaunched by `--yes` each time in 4. What invalidated it is not established: the fifth part below shows that a process on the old account neither refreshes nor writes while the disk holds another account (measured on the app-server; a TUI is inferred to behave alike); a refresh in flight across a switch is one mechanism that would supersede the snapshot, but it was not shown to be the one. Logging in again with `kae add --restore codex <account>` (or `kae add codex <account>` while it is live), which updates the snapshot, recovered the account. | What invalidated the token. |
| Does a newly started TUI use the daemon | A `codex` TUI started with this version was connected to the daemon: the peer of the socket the daemon had accepted was the TUI's socket. After a switch restarted the daemon, the TUI's `/status` showed the new account and it still answered. | |
| What `--no-restart` leaves running | After a switch with `--no-restart` the daemon still used the previous account 0, 20, 40 and 60 s later: it did not load the new `auth.json`. A TUI connected to it showed the previous account meanwhile. | |
| Does the ChatGPT app follow a switch without a relaunch | After one switch without a relaunch the app showed and used the account on disk; after the next it created a new task on the previous account (the new rollout's creator did not match the live credential). It does not follow a switch reliably. | |
| `quit` and Automation (TCC) | Quitting the app (`osascript` quit) and relaunching it (`open -b`) showed no Automation permission dialog: by the operator's recollection, and in 4 `--yes` runs without a terminal that each settled `relaunched`. | Whether a permission granted earlier was in effect. |
| Does the daemon contact the network | Right after it started, the daemon connected to chatgpt.com, to fetch the model list and refresh the token (its log showed a 401). | Whether `account/read` right after a restart connects, which the fourth part below answers. |
| Which client name the daemon's threads carry | After a restart, kae's probe was the first client to initialize (`clientInfo.name` `kae_probe`), and a thread a TUI then created through the daemon recorded `kae_probe` as its rollout's `originator` (one case). Inferred, not measured: the daemon gives later threads the name of the first client that initialized. | Whether the name is the first client's, which the fourth part below answers. |

### Third part: idle reads, running tasks and the quit dialog

Measured by the operator and the operator's agent on 2026-10-06 on the same machine
with codex 0.160.1 on macOS, while main was at `843a981`; the kae build the operator
ran is not part of the record. It answers what the first two parts left open about
`account/read` in a steady state, a task running across a restart and the app's
quit dialog. Each row is bounded to what was inspected; a source reading and an
inference are marked as such.

| Question | Observed | Not measured |
|---|---|---|
| Does `account/read` contact the network | While three `account/read` requests with `refreshToken: false` went to a daemon in its steady state, `lsof -i` on the daemon's IP sockets every 50 ms saw no connection. The same watch caught 26 TCP connections of the daemon during a `codex app-server daemon restart`, so it does see them. | `account/read` right after a restart, when the daemon's routing cache is presumably empty: its traffic cannot be told apart from the daemon's start-up traffic; the fourth part below answers it. |
| What a restart does to a task running in a connected client | A `codex` TUI started on a pseudo-terminal, connected through the daemon, ran a task containing `sleep 30`. A `codex app-server daemon restart` called meanwhile did not return until the task finished (about 22 s); the task completed and answered, and the new daemon started right after it finished (by the processes' start times). Read in upstream's source, not measured (rust-v0.160.1's `codex-rs/app-server-daemon`: README lines 70 to 74, `restart_with_settings` in `lib.rs`, `DEFAULT_SHUTDOWN_GRACE_SECONDS` in `settings.rs`, and `stop_with_grace` in `backend/pid.rs`; read 2026-10-06): the restart stops the old daemon with `stop_with_grace(shutdownGraceSeconds)`, which waits up to that grace (60 s by default, 0 to 300 s) for running tasks and then forces the daemon down, and the restart command itself then starts the new daemon. Inferred from that reading: a restart command killed between the stop and the start leaves no daemon running. | A task that runs past the grace; whether a restart command kae has stopped waiting for goes on to start the new daemon, which the fourth part below answers. |
| Does `codex exec` use the daemon | `codex exec` did not connect to the daemon: it was the peer of none of the sockets the daemon had accepted, and it ran on its own. | |
| What the ChatGPT app does with a quit while a task runs | With a task running in the app, answering `y` to `kae use` made the app show a quit confirmation dialog. After 20 s kae warned that the app had not quit in time and settled `quit_timeout`; the daemon had restarted. When the user then chose to quit in the dialog, the app quit and was not started again. | The `n` answer on a real app, which the fourth part below answers. |

### Fourth part: a restart past kae's limit, the app's n and an isolated daemon

Measured by the operator and the operator's agent on 2026-10-06 on macOS with codex
0.160.1, while main was at `52750d2`. The first three rows ran the `kae` at
`~/.local/bin/kae`, built from main at `52750d2`, on the same machine, switching
between main and side; the last three in an isolated codex home, described below. It
answers what the first three parts and [ROADMAP.md](ROADMAP.md) § Current work order
left open, except whether a resident process still on the old account writes a
refreshed token back. Each row is bounded to what was inspected; a source reading
and an inference are marked as such. Source readings are of rust-v0.160.1, with
paths relative to `codex-rs/`, read 2026-10-06.

**The isolated codex home.** Under `env -i`, `CODEX_HOME` and `HOME` pointed to a
temporary directory holding a made-up ChatGPT-shaped `auth.json` (an unsigned JWT
and a made-up account id, file store); `HTTP_PROXY`, `HTTPS_PROXY` and `ALL_PROXY`
pointed to a local recording proxy that logged each `CONNECT` and answered 403; and
`sandbox-exec` denied outbound traffic other than to localhost, and DNS. The daemon
inherited both: `CONNECT`s reached the proxy, and the sandbox logged denials under
the daemon's pid. Limits: a stand-in for `ps` was on `PATH`, and the daemon's
updater did not run because of the socket path's length.

| Question | Observed | Not measured |
|---|---|---|
| Does a restart kae stopped waiting for (`restart_pending`) go on to start the new daemon | A newly started `codex` TUI, connected through the daemon, was running a task containing `sleep 90` when `kae use codex main` ran. kae warned `restart_pending` at 30 s and returned (47 s in all, a prompt included). The restart command kept running after kae returned: 60 s after it started the old daemon was gone, 1 s later the new daemon started, and the command exited (pids recorded by `pgrep` every 0.5 s). `kae doctor` then gave no daemon warning: the new daemon held the live account. In an earlier run in the same TUI, with `sleep 45` and `kae use codex side`, kae also warned `restart_pending` at 30 s; the command stopped the old daemon, started the new one and exited 30 s after it started, as the task finished (the TUI showed "Worked for 52s" and answered). That coincided with kae's limit, so it does not show the command going on alone. | |
| What a restart does to a task that runs past the grace | In the `sleep 90` run above, the TUI's task ended with "Conversation interrupted" when the old daemon went down, 60 s after the restart started (upstream's default grace). The TUI then went on with the conversation; inferred, not measured, that it reconnected to the new daemon. The interrupted `sleep` left no state to inspect; running `sleep 90` again completed. | How the TUI reconnected. |
| What the ChatGPT app does with the `n` answer | With the app running during both runs above, the operator answered `n` to kae's prompt both times. kae gave its `declined` warning, that the app keeps the codex account it started with until it is quit and reopened, did nothing to the app, and the app stayed running. | |
| Does `account/read` contact the network right after a restart | In the isolated home, after a restart and once the daemon's start-up traffic had stopped, the outbound attempts per window were 0 with no client (the control), 1 after `initialize` alone and 2 after `initialize` and `account/read` with `refreshToken: false`, the same in each of 3 runs. While those attempts failed, `account/read` answered in about 6 ms with the JSON-RPC error `-32603` `workspace routing discovery failed`, not with a null `account`. With `chatgpt_base_url` pointed at the proxy the request was `GET /backend-api/wham/accounts/check`, and the daemon sent it itself right after it started, with no client connected. Read in upstream's source: `read_account` in `app-server/src/request_processors/account_processor/workspace_routing.rs` answers from a cache (lines 278 to 288), otherwise calls `BackendClient::get_accounts_check` (lines 295 to 301; `backend-client/src/client.rs` lines 398 to 408), caches only a success (lines 357 to 371) and turns a failure into `DiscoveryFailed` (lines 320 to 325); `connection_initialized` in `app-server/src/message_processor.rs` (declared at line 811, the call at lines 816 to 817) calls `notify_workspace_routing_to_connection` (lines 131 to 155 of the same `workspace_routing.rs`), so `initialize` alone runs the discovery. The daemon spawns a `read_account` of its own when it starts (`app-server/src/request_processors/account_processor.rs` lines 136 to 139), and discoveries for the same key share one request (`workspace_routing.rs` lines 259 to 277 and 374). The cache key includes the daemon's auth generation (lines 253 to 258, compared at line 286, and a discovery that recovered from a 401 takes the new generation at lines 309 to 313; the cache is cleared at line 377 when there is no ChatGPT account to route), so after the daemon's own auth changes the cache no longer answers. On a 401 the discovery runs the daemon's unauthorized recovery and retries (lines 303 to 319): it reloads its stored login (`auth.json` or the keyring item) only when that names the account the daemon holds, and otherwise stops without refreshing; a 401 after that reload refreshes the token (`login/src/auth/manager.rs` lines 1976 to 2017, with the account check in `reload_if_account_id_matches`). The cache is held only in the process's memory. So the daemon's own discovery at start-up fills the cache when it succeeds, and a later `account/read` then makes no connection, as the third part saw in a steady state; when that discovery has not succeeded — offline, for example — or the daemon's auth has changed since, even `initialize` makes the daemon connect, and a failing discovery makes `account/read` answer with the error. Read in kae's source: kae makes no connection itself, and `askResidentDaemon` in `internal/cmd/resident_probe.go` reads an error answer as `unknown`, on which kae does not restart. | Whether the start-up discovery succeeds on a real network. |
| Which client name the daemon's threads carry | In the isolated home, right after a restart, a client named `first_client` initialized and closed, then `second_client` sent `thread/start` and `turn/start`: the rollout's `session_meta.payload.originator` and the `threads` table of codex's state named `first_client`. With the order reversed they named `second_client`; with one client alone, `solo_client`. The `userAgent` that `initialize` answered to the second client also began with the first client's name. The rollout was written on `turn/start`, not on `thread/start` alone. Read in upstream's source: the originator is set once per process (`login/src/auth/default_client.rs` line 54 and lines 85 to 98); `app-server/src/request_processors/initialize_processor.rs` sets it from the first client's `clientInfo.name` (lines 130 to 132 and 165 to 180), except that the reserved names `codex_app_server_daemon` and `codex-backend` (line 19) leave it unchanged; threads take it in `core/src/thread_manager.rs` (lines 372 to 384). The first originating client also settles the legacy automatic login: unless it asks for explicit gateway OAuth, it allows automatic login, and a later client that asks for explicit login overrides that (`initialize_processor.rs` lines 153 to 164). | What allowing automatic login changes in practice. |
| What a restart does when the `codex` on `PATH` and the daemon's copy differ in version | Read in upstream's source: `restart_with_settings` in `app-server-daemon/src/lib.rs` (lines 459 to 506) calls `prepare_install::prepare` with `InstallMode::Missing`, which does nothing when a daemon is running or a `current` package exists (`prepare_install.rs` lines 104 to 117 and 136 to 138); the crate's README (lines 127 to 128) says "lifecycle commands use the selected daemon package, regardless of the invoking CLI version; they do not implicitly replace an existing package". With no managed copy it copies the invoking CLI's package rather than downloading one (`prepare_install.rs` lines 146 to 262). Replacing the package is the explicit `daemon update --from-cli`; fetching the newest is `daemon update` and the updater (`update_loop.rs` lines 63 to 66, `https://chatgpt.com/codex/install.sh`). Observed in the isolated home: the first `daemon start` copied the 0.160.1 CLI's package to `releases/0.160.1-…`, with no outbound attempt from the CLI. With `current` pointed at a wrapper that answered `--version` with 0.159.9 and ran the real 0.160.1 otherwise, `restart` printed `managedCodexVersion` 0.159.9 and `cliVersion` 0.160.1 and started the app-server through the wrapper; `current` and `releases` were unchanged, and the CLI made no outbound attempt. | A real other version; what the updater does. |

### Fifth part: an old-account process refreshing its token

Measured by the operator's agent on 2026-10-07 on macOS with the installed codex-cli
0.160.1, in isolated codex homes, while main was at `4a18a5c`; no real credential or
account took part, and kae did not run. It answers what the first four parts left
open: what a resident process still on the old account does about that account's
token. Each row is bounded to what was inspected; a source reading and an inference
are marked as such. Source readings are of rust-v0.160.1, with paths relative to
`codex-rs/`, read 2026-10-07; without a path, the file is
`login/src/auth/manager.rs`. No re-executor reaches it.

**The isolated codex homes.** Each case ran in a temporary directory of its own,
which `HOME`, `CODEX_HOME`, the XDG roots and `TMPDIR` all pointed to, under a minimal
allow-listed environment, with `cli_auth_credentials_store = "file"`: the login was
`auth.json` and nothing else (`login/src/auth/storage.rs` lines 517 to 518). Its
tokens were made up — unsigned JWTs and made-up refresh tokens for main, side and
alt, alt with main's account id and another email. `CODEX_REFRESH_TOKEN_URL_OVERRIDE`
(line 214, read at lines 1726 to 1729) and `chatgpt_base_url` pointed to a local mock
that recorded each refresh request and answered with a new access token and a new
refresh token, after a delay when a case asked for one. `HTTP_PROXY`, `HTTPS_PROXY`
and `ALL_PROXY` pointed to a local proxy that recorded each `CONNECT` and answered
403. A client drove `codex app-server --listen stdio://` over JSON-RPC (`initialize`,
`account/read`, then the case's steps) and replaced `auth.json` as kae does, by
renaming a temporary file over it. No model request was sent. `lsof` on the codex
process every 0.2 s saw no connection other than loopback in any case; the proxy
refused 4 or 5 `CONNECT chatgpt.com:443` at start-up in each case, before any TLS.
Each case recorded the sha256, inode and mtime of `auth.json`, the mock's requests
and codex's log.

| Question | Observed | Not measured |
|---|---|---|
| Does a process on main refresh and write back while the disk still holds main (the control) | `account/read` with `refreshToken: true` sent main's refresh token to the mock once, and `auth.json` then held the rotated tokens and a new `last_refresh`, written in place (same inode). With main's access token inside its 5-minute window, a request that needs the token (`account/rateLimits/read`) did the same. | |
| Does it refresh once the disk holds side | No. After the rename to side, `account/read` with `refreshToken: true`, and `account/rateLimits/read` inside the 5-minute window, sent no refresh request to the mock, and `auth.json` kept its sha256 and mtime. codex logged `Skipping auth reload due to account id mismatch` and, on the second path, `ERROR Failed to refresh token: Your access token could not be refreshed because you have since logged out or signed in to another account. Please sign in again.` The rate-limit request went out with main's old access token. `account/read` still answered success naming main (`workspaceRouting.chatgptAccountId` main's): the mismatch appears only in the log. Read in upstream's source: `refresh_token` (lines 2848 to 2882) first re-reads the stored login through `reload_if_account_id_matches` (lines 2487 to 2520), which compares the account id on disk (`tokens.account_id` for a ChatGPT login: `get_account_id`, lines 614 to 626, its fallback arm at line 624) with the one the process holds; on a mismatch it returns the mismatch error (line 211) without a network request or a write, and keeps the cached login. `auth()` logs that error and goes on with the old login (lines 2393 to 2406); `refresh_token_if_requested` in `app-server/src/request_processors/account_processor.rs` (lines 1026 to 1039) drops it from `account/read`'s answer. A refresh is due when the access token's `exp` is within 5 minutes (`should_refresh_proactively`, lines 3004 to 3026), or only when there is no `exp`, when `last_refresh` is over 8 days old; it is checked when a request needs the token, with no timer. So the process keeps main's access token until it expires, and then fails. | The 401 path, read only: its first step, `UnauthorizedRecovery::next` (lines 1976 to 2010), applies the same account check and stops on a mismatch; only after a match does it refresh with the token it holds (lines 2012 to 2017). |
| Does it adopt another login of the same account | Yes, silently. With alt's file (main's account id, alt's tokens and email) renamed in, `account/read` with `refreshToken: true` sent no refresh request to the mock and wrote nothing; codex logged `Skipping token refresh because auth changed after guarded reload`, and from then on answered alt's email and sent alt's access token. | |
| What a refresh in flight across a switch writes (the race) | With the mock answering 5 s late, side was renamed in 1 s after main's refresh request reached it. When the answer came, codex wrote main's rotated tokens into side's file in place (side's inode): `tokens.account_id` stayed side's, while the id_token (email you@example.com), the access token and the refresh token were main's. It then adopted that file: `account/read` named you@example.com with `workspaceRouting.chatgptAccountId` side's, and its next backend request carried main's new access token with side's account id. side's refresh token was no longer on disk, and main's new refresh token was only in that file. Read in upstream's source: the account check precedes the network round trip, and `persist_tokens` (lines 1599 to 1622) re-reads the stored login, replaces only the three tokens and `last_refresh`, and saves it, after which `reload()` (line 2481) adopts it without a check (`refresh_and_persist_chatgpt_token`, lines 3092 to 3108). The window is that round trip. | How often the window is met on a real network. |
| What switching back to the old account does | With main's original file renamed back in, byte for byte what the process held, `account/read` with `refreshToken: true` refreshed (one request with main's refresh token) and wrote the rotated tokens to `auth.json`. A copy of main's login taken before that refresh then holds the superseded refresh token. Read in upstream's source: without such a request the process refreshes when a refresh is next due, by the 5-minute rule above, since the account check then matches. | Switching back without a request, observed. |

What kae does with these, read in kae's source at `4a18a5c` and not run:

- **A refresh after a switch back is kept.** kae's global switch recaptures the
  account it switches away from: when the live `auth.json` differs from that
  account's snapshot, it rewrites the snapshot from it first
  (`recaptureActiveBeforeSwitch` in `internal/cmd/freshness.go`;
  [ARCHITECTURE.md](ARCHITECTURE.md) § Switch Transaction, step 5). So a rotation
  the old process wrote while main was live reaches main's snapshot on the next
  switch away, unless the refresh is still in flight then (the
  [CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Harvesting before a write or a delete
  harvest does not apply; it is per-directory and claude-only).
- **A mixed file is declined, not filed** — since the conflict verdict, not at
  `4a18a5c`. kae reads the file's conflict verdict
  ([ADAPTERS.md](ADAPTERS.md) § Resident processes) and never files a Conflict under an
  account ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § When a refusal destroys instead
  of preserving). That is tested with fixtures built like the race's file
  (`internal/cmd/credential_conflict_test.go`), not against codex. The switch to main
  still applies main's snapshot, whose refresh token the race superseded. kae's other
  two reads of the file still disagree: `Identity` in
  `internal/adapter/codex/codex.go`, which names the account `kae add codex` captures
  when no name is given, takes the id_token's email (main's), while
  `CredentialAccount` in `internal/adapter/codex/resident.go`, which the daemon probe
  and the account-change check compare, takes `tokens.account_id` (side's).

Inferred, not measured: that the real token server rotates the refresh token on
each refresh and rejects the superseded one — the mock did, and upstream's source
has an error for a reused refresh token (`refresh_token_reused`, line 1687, message at
line 207) and replaces the stored refresh token when an answer carries one
(lines 1616 to 1618); and that the ChatGPT desktop app's embedded codex and a TUI
refresh through this same `AuthManager` as the app-server measured here. Not
established: whether the ChatGPT app gives its codex externally managed tokens,
which upstream keeps in memory and never writes to `auth.json` (lines 1128 to 1146).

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

## v0.27.0 candidate

Assessed on 2026-12-20 (JST) at `0d059876`, the release summary commit above the
version bump `c94efc7c`, which sits on top of `9d8a82bc`. `mise run check`, `git
diff --check`, `mise run goreleaser-check`, `mise run release-evidence` (all 42
full mutation checks) and `mise run release-smoke` passed, and the Desktop
module's `go vet ./...` and `LC_ALL=C.UTF-8 TZ=UTC go test -count=1 ./...`
passed.

`mise run audit` passed: the vulnerability scan found none, and the fingerprint
test read Claude 2.1.353 and Copilot 1.0.129 with no drift. Codex fingerprints
are excluded by design, and agy, cursor and OpenCode are not fingerprinted
because switching is stopped or out of scope. `mise run naming-agreement`
matched all seven cases.

### Operator session acceptance

Observed 2026-12-20 on the operator's Mac (macOS 27.3), with the kae CLI and the
Desktop app both built from `9d8a82bc` (the candidate without the version bump, so
the CLI still reports `v0.26.0`), with the live accounts, read-only:

- `kae ls` and `kae doctor` exit `0`; for opencode and agy, `kae doctor` reports
  only the `unsupported` warning, with no `upstream_version` warning.
- The Desktop panel shows the same accounts and percentages as `kae ls`
  (claude 3, codex 2, copilot 1) and no cursor row.
- With the Desktop app collecting, `kae quota watch` alone exits `4` with
  `lock_busy`, as designed.
- Manual refresh and the scheduled tick: the record age went from six minutes
  to the latest reading, and `kae quota history --json` holds a managed SDK
  observation every ten minutes, with a gap only across a reboot.
- Closing and reopening the panel keeps the readings. An account's details show
  the weekly forecast matching `kae ls` (about 10h to the limit in both) and the
  history chart with its period and cumulative/pace toggles.

Not run in this pass: an account switch, a relogin, session adoption after a
switch, the previous-period comparison, the stopped-tool and `other_sessions`
refusals on live stores, and `install.sh --with-app` (no release publishes the
app ZIP yet). The `other_sessions` refusals are covered by Go tests only. The
opencode and agy refusals are also asserted by § Smoke Checks (built binary,
isolated env), which passed at `d09d5e14` on 2026-12-20.

### Desktop release publication offline proof

Run on 2026-12-20 (JST) at `123b66a6`, which adds the release workflow's
Desktop jobs ([DISTRIBUTION-VERIFY.md](DISTRIBUTION-VERIFY.md) § Desktop release
publication) above the candidate. Nothing was tagged, pushed or published.

| Check | Exit | Observation |
|---|---|---|
| `mise run check`, `mise run docs-check`, `git diff --check` | 0 | |
| Desktop module `go vet ./...`, `LC_ALL=C.UTF-8 TZ=UTC go test -count=1 ./...` and `go build ./...` | 0 | |
| `mise run goreleaser-check`, `mise run release-smoke` | 0 | |
| `bash scripts/desktop-rehearsal.sh` into a new directory, the `desktop` job's step | 0 | Signed CLI `74f0fab3…`; ZIP, declaration and launcher staged |
| `goreleaser release --clean --skip=publish,announce` with local release notes, in a clone of `123b66a6` with an unpushed local `v0.27.0` tag and `KAE_DESKTOP_RELEASE` naming the rehearsal's outputs | 0 | `checksums.txt` listed the three CLI archives, `kagikae-0.27.0.zip` and the launcher archive; the darwin/arm64 executable equalled the signed CLI, mode 0755 |
| `--desktop-pair` of that ZIP, extracted with `ditto`, against GoReleaser's darwin/arm64 archive | 0 | `desktop_cli_sha256` was the signed CLI |
| `goreleaser release --snapshot --clean --skip=publish` without `KAE_DESKTOP_RELEASE` | 0 | Only the three CLI archives |
| The build hook alone: a release without inputs, another version, an edited CLI, ZIP or launcher | 1 each | Refused; a snapshot without inputs and a Linux target were left as built |
| `PACKSLIP_BIN=… go test -count=1 -run '^TestSignerCLI' ./scripts/releaseverify` with Packslip 1.12.1 | 0 | A key-signed launcher statement passed the Desktop spec and failed the CLI spec |

The workflow files parsed as YAML; actionlint is not one of this repository's
checks and was not run. Not shown before a tag: the `desktop` job on the
`macos-latest` runner, the artifact hand-off to the release job, GoReleaser's
hook on Ubuntu, the attestation of the ZIP and the launcher archive, the
Action's OIDC signature as the Desktop project, the two `--packslip-desktop-*`
modes against a real release, and `release-verify` of the published Desktop
assets. CI's Signing test runs the launcher case with the pinned 1.11.5 signer;
it has not run on this branch yet.

### v0.27.0 publication

The tag is on `ff0e5242`, which follows the candidate with a test fix: `main`'s
CI had been red on Linux since `b788c354`, because the verified-copy task test
ran the macOS-only `/usr/bin/xattr`. That CI run passed every job, including
the Signing test. The release workflow for `v0.27.0` passed its check,
`desktop`, release and both signing jobs, which shows the items listed above
as not shown before a tag. `KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify
-- v0.27.0` returned `success` with zero minimum release age, using Packslip
1.12.1 and mise 2026.12.2, including the Desktop ZIP, the launcher archive, its
signature as the Desktop project and the pairing on Apple Silicon; it is not a
default-policy pass.

On 2026-12-20 (JST), `sh scripts/install.sh --version v0.27.0 --with-app`
installed the published release on Apple Silicon macOS, first into new
`--install-dir` and `--app-dir` directories and then over the v0.26.0 CLI and
app at the defaults, with the running app quit first. Both runs exited 0 and
matched the CLI archive and `kagikae-0.27.0.zip` against `checksums.txt`; the
placed app passed `codesign --verify --deep --strict` with no quarantine
attribute, and the CLI and the app's helper were the same bytes as
`desktop_cli_sha256`. The first run kept the real state directory, so its
installation receipt (keyed by the destination path, [DATA-MODEL.md](DATA-MODEL.md))
landed there; that receipt was removed. After the replacement no permission dialog appeared, and the menu-bar
icon opened the panel (operator).

With that v0.27.0 CLI on the live accounts the same day: `kae ls` and `kae
doctor` exited 0, and `kae doctor opencode` and `kae doctor agy` reported only
the `unsupported` warning with exit 0. `kae use opencode`, `kae use agy`, `kae
add opencode`, `kae relogin opencode` and `kae relogin agy` each exited 5 with
`unsupported`; `config.toml` and `state.json` were unchanged, while the
running app's collection kept writing its own records. The browser download path
was emulated, not run in a browser: the release's ZIP, given a Safari-style
`com.apple.quarantine` attribute, matched `checksums.txt`; `ditto` carried the
attribute to the app's files, `spctl` rejected the ad-hoc signed app as
expected, and after `xattr -dr com.apple.quarantine` no attribute remained and
`codesign --verify --deep --strict` passed; that copy was not launched.

A Codex round trip followed, with the operator's approval and the kae-opened
ChatGPT app quit first: `kae use codex side` and then `kae use codex main`
each exited 0, rewrote `~/.codex/auth.json` (back to the starting bytes after
the second), moved the active account in `kae ls` and restarted the managed
daemon (`daemon` `differs`/`restarted`). The `session` resident stayed
`absent`, which is correct: a `codex resume` client of the daemon was running,
and that kind counts only codex on a terminal outside the managed daemon. That
client stayed alive across both restarts. `kae sessions codex` then listed the
daemon's three idle threads as `pending`; after the operator sent one turn in
the `codex resume` pane and got a reply, that thread read `adopted` with
evidence at the turn, and the two unused threads stayed `pending`. `kae app
open codex` reopened the shared ChatGPT app. (The account names above are
placeholders for the operator's two Codex accounts.)

With the operator's approval, a Claude round trip from the active account to
another and back ran within one script, so the agent's own Claude Code session
made no request in between: both `kae use claude` runs exited 0 with
`session_adoption` `pending`, rewrote `~/.claude.json` `/oauthAccount` and
`~/.claude/settings.json` `/env/CLAUDE_SECURESTORAGE_CONFIG_DIR` to that
account's managed store, and moved the active account in `kae ls`; afterwards
`settings.json` was back to its starting bytes and `/oauthAccount` named the
starting account again. `kae relogin claude side --yes` (an inactive account,
shared-config scope) opened the account's dedicated Chrome profile with the
official sign-in tab; the first run was interrupted with SIGINT when the
operator asked for the sign-in again, and that interrupted run exited 1 with
`unsafe_refused` (`browser_verification_failed`); the second exited 0 with `status`
`applied` after the operator signed in, updating that account's
`shared_config_login_at` in `kae ls`.

The previous-period comparison needs no full week: `kae quota history` for the
active Claude account already held a previous period for both windows. Read
within fifteen minutes of the Desktop app's latest observation, the five-hour
window carried `if_previous_period_repeats` anchored at that observation. The
seven-day window carried none, as its contract requires: history for the
previous seven-day period starts on its fifth day, so it has no observations at
the current period's elapsed time (about 2.6 days). An empty
`quota_previous_periods` in `kae ls` is unrelated; that array fills missing
standard periods from saved observations.

## v0.26.0 candidate

Assessed on 2026-12-19 (JST) at `6ad2e51a`. The first assessment, at the
version bump `ed1ffbd2`, preceded four fixes that landed before the tag:
`9b17ce54` keeps Claude switching on Linux and other platforms, where no managed
login can be enrolled, on the copy of the saved login (the reference switch had
left those platforms unable to switch Claude); `3238dab4` keeps the Claude save
lock kae made open until it removes it, which Linux CI had caught on ext4;
`b4aabfdd` does the same for the path-mode install lock; `34e8e1cc` and
`b24f8bac` hold the revision budget in two in-process worker tests that could
fail under load. `6ad2e51a` rewrites the READMEs for a first reader.

At `6ad2e51a`, `mise run check`, `git diff --check`, `mise run
goreleaser-check`, `mise run release-evidence` and `mise run release-smoke`
passed; at `574c7c39` the Desktop module's `go vet ./...` and `LC_ALL=C.UTF-8
TZ=UTC go test -count=1 ./...` and § Smoke Checks on macOS passed, and CI was
green. § Smoke Checks in an Ubuntu 24.04 arm64 container at `574c7c39` ran 180
of 182 lines with exit 0, every Claude line included; the two `kae doctor
--json` lines exited 1 because doctor reports Cursor switching as unsupported on
Linux.

The operator reported using the reference switch on macOS several times without
a problem before the tag; no scripted run of § Real-Machine Acceptance was
recorded. Not run: the rest of § Real-Machine Acceptance and the Upstream
Behaviour Assumptions re-recording.

`mise run audit` is not green: the vulnerability scan is clean, while
fingerprints differ for agy (digest), Claude 2.1.347 (recorded 2.1.284), Copilot
1.0.126 (1.0.88), Cursor 2026.12.04-3564be9 (2026.09.08-6caf4ff) and OpenCode
2.5.1 (1.18.32); Codex fingerprints are excluded by design. `mise run
naming-agreement` refused the unreviewed Claude 2.1.347 bytes, so the naming
comparison did not run for this version. Operator decision (question → answer):
「上流のツールの版がずれている件。前回（v0.25.0）と同じく、記録したうえで公開してよいか。」→「良い」.

The release workflow for the `v0.26.0` tag (on `bacf9676`) passed its check,
release and signing jobs. `KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify --
v0.26.0` returned `success` with zero minimum release age, using Packslip 1.12.1
(its archive checked with `gh attestation verify --repo jdx/packslip`) and mise
2026.12.2; it is not a default-policy pass.

A pre-release scan of the tree and of `main`'s history found no credential:
gitleaks' findings are test fixtures, and home paths and email addresses are
placeholders.

## v0.25.0 candidate

Assessed on 2026-11-15 (JST) at `544b04d`. The release changes credential
mutation paths (global `kae relogin`, `kae add` refusals, `--restore` for the
active account), so a claude-only subset of § Real-Machine Acceptance ran. On
macOS with Claude Code 2.1.312, the operator was handed a binary built from
`544b04d` and a second account not used for work (`side`), per that section's
precondition, with these steps and expectations: (1) `kae use claude side` and
`kae add --no-login claude side`, where a refusal as worse than the stored copy
was also acceptable; (2) `kae relogin claude` with the same account selected in
the browser, exiting 0, then a fresh `claude -p "say hi" </dev/null` reply;
(3) `kae add --restore claude side` refused with exit 64, naming `kae relogin`,
before any login; (4) a `kae use claude main` / `kae use claude side` round
trip with a fresh-process reply after each switch; (5) the Credential and Limit
cells in `kae` and `kae doctor`. The operator answered 「期待通りだったのでプッシュとリリースしてよい」.
Whether step 1 captured or refused was not reported, and the build the operator
ran is recorded only as handed over; no transcript was kept. Not run: the rest
of § Real-Machine Acceptance, other tools' live checks and the Upstream Behaviour
Assumptions re-recording; authentication behaviour beyond these steps is carried
by earlier evidence.

`mise run check` (also under `LC_ALL=C.UTF-8`), `git diff --check`,
`mise run goreleaser-check`, `mise run release-evidence` (all 40 full-mutation
checks) and `mise run release-smoke` passed after the toolchain moved to Go
1.27.4, which cleared the eleven reachable standard-library vulnerabilities
govulncheck reported against Go 1.27.1; staticcheck v0.8.2 and golangci-lint
v2.14.0 replaced versions that cannot read Go 1.27.4 export data.

`mise run audit` is not green: the vulnerability scan is clean, while
fingerprints differ for agy (digest), Claude 2.1.312 (recorded 2.1.284), Copilot
1.0.112 (1.0.88), Cursor 2026.10.22-27dcf5f (2026.09.08-6caf4ff) and OpenCode
2.2.2 (1.18.32); Codex fingerprints are excluded by design. `mise run
naming-agreement` refused the unreviewed Claude 2.1.312 bytes, so the naming
comparison did not run for this version. Operator decision (question → answer):
「上流ツールの版が記録とずれている（claude 2.1.312（記録 2.1.284）、copilot、cursor、opencode、agy）。特に claude は、認証情報の保存先が kae の想定と一致するかの照合が「未レビューの版」で実行できない。どうするか？」→「記録して公開 (Recommended)」.

### v0.25.0 publication result

On 2026-11-15 (JST), main CI succeeded for source
`da619f57a7c4bcc3d32d72e911e1c03e44da2791` after one rerun of the linux/arm64
job, whose first attempt failed in `internal/wsrpc`
(`TestCallEachCollectsTheWantedResponses/last_first`, a broken pipe from the test
server; the package is unchanged by this release and 200 local runs passed). The
release workflow then succeeded for tag `v0.25.0`, including signing the
darwin/arm64 and linux amd64/arm64 archives with Packslip 1.6.0.

`KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify -- v0.25.0` returned
`status: success`, with Packslip 1.6.0 (its archive checked with
`gh attestation verify --repo jdx/packslip` first) and mise 2026.11.3.
Signature, source, archives and completion resources verified; a foreign signer
identity was refused. The native binary reported `kae v0.25.0`. The native mise
consumer passed under an isolated zero-age release policy, not the default age
policy. The installer used verified-asset fixtures, so its HTTP transport was not
exercised. No live login was part of this check.

## v0.24.1 candidate

Assessed on 2026-10-08 (JST) at `846ae64`; the application fix is `ceb612b`.
The installed fixed snapshot, approved explicitly by the operator, was checked
with a real `kae ls` after backing up and invalidating one old remote-usage cache
entry: `seven_day` showed 1% with 5d22h remaining, and the local countdown
remained. This accepts the read-only API response and its readers only; login,
account switching and refresh mutations were not re-verified. Between installed
`ceb612b` and candidate `846ae64`, the main source change is the version literal;
there are no credential-mutation changes.

`mise run check`, `git diff --check`, `mise run goreleaser-check`,
`mise run release-evidence` (all 40 full-mutation checks), and both saved
`mise run release-smoke` sections passed. Naming-agreement unit tests and the
compiled verifier with reviewed Claude 2.1.288 at its exact digest matched all
seven cases. The Packslip 1.6.0 signer test and standard consumer fixture passed.

`mise run audit` is not green: the vulnerability scan found zero reachable
vulnerabilities, while fingerprints differed for agy (digest), Claude 2.1.289
(recorded 2.1.284), Copilot 1.0.91 (1.0.88), Cursor 2026.10.01-e373342
(2026.09.08-6caf4ff) and OpenCode 1.18.34 (1.18.32). Codex fingerprints are
excluded by design. The operator explicitly approved publishing this patch
while recording these other-tool discrepancies.

### v0.24.1 publication result

On 2026-10-08 (JST), main CI and the release workflow succeeded for source
`a2388f5537680af7f480b67816db231e33c24f05` and tag `v0.24.1`, including signing
the darwin/arm64 and linux amd64/arm64 archives with Packslip 1.6.0.

`KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify -- v0.24.1` returned
`status: success`, with Packslip 1.6.0 and mise 2026.10.2. Signature, source,
archives and completion resources verified; foreign signer identities were
refused. The native binary and isolated installer reported `kae v0.24.1`.
The native mise consumer passed under an isolated zero-age release policy,
not the default age policy. The installer used verified-asset fixtures, so
its HTTP transport was not exercised. No live login was part of this check.

## v0.24.0 candidate

Assessed on 2026-10-07 (JST) at `7bed477`. Application commits since published
v0.23.0 include the codex resident-process work, accepted in § codex resident
processes — local acceptance (2026-10-06) and the parts that follow it, the Limit
reading's age under `--full`, the darwin/amd64 drop, the codex 0.160.1
re-verification and the claude 2.1.288 re-verification (`eda38d5`); the reported
version is `v0.24.0`. It is the first tag the release workflow signs with the
Packslip 1.6.0 Action; v0.23.0 was signed with 1.1.1.

`mise run check` passed in the default locale and under `LC_ALL=C.UTF-8
LANG=C.UTF-8`; the Japanese run, `KAE_LANG=ja LC_ALL=ja_JP.UTF-8 mise run
test-fresh`, `GOOS=linux go vet ./...` and `git diff --check` passed.
`mise run goreleaser-check`, `mise run release-evidence`, `mise run release-smoke`
and `mise run naming-agreement` passed. The last needed the new reviewed digest: the
installed Claude was 2.1.288, and a login-free temp-HOME `security` shim showed it
reads the same service names as kae writes (see [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions, claude).

Not run, by the operator's decision: the real-machine account-switching checks of
§ Real-Machine Acceptance, and the fingerprint-table re-recording; the codex
resident-process parts above were run separately. `mise run audit` fails: its
fingerprint test refuses the installed claude (2.1.288, recorded 2.1.284, two
literal counts moved: `CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_CUSTOM_OAUTH_URL`), agy
(digest differs from the recorded 1.2.12 build), copilot (launcher selected 1.0.91,
recorded 1.0.88), cursor (artifact not readable) and opencode (1.18.34, recorded
1.18.32); codex has no fingerprints by design. Its `vuln` half, run alone as
`mise run vuln`, found no vulnerabilities. Authentication behaviour other than
claude's naming, codex's resident processes and the codex 0.160.1 re-verification
is therefore carried by earlier evidence and not re-measured here.

### v0.24.0 publication result

On 2026-10-07 (JST), main CI succeeded at tag source
`4b62f9250abbe330c721800075e6ac8f8b7649c3`, and the release workflow succeeded for
tag `v0.24.0`, including the job that signed the published archives with the
Packslip 1.6.0 Action. The release holds darwin/arm64 and linux amd64/arm64
archives, `checksums.txt` and `packslip.sigstore.json`, and no darwin/amd64
archive.

`mise run release-verify -- v0.24.0` returned `status: success` with
`KAE_RELEASE_VERIFY_FRESH=1`, by the operator's explicit approval for this run, and
its `toolchain` field recorded Packslip 1.6.0 and mise 2026.10.2. Packslip 1.6.0 was
downloaded into a temporary directory, its GitHub attestation verified (`gh
attestation verify <archive> --repo jdx/packslip`), and it was placed first on
`PATH`; the machine's own mise ran the consumer. Signature checks stayed enabled.
This is an isolated zero-age exception, not a pass under the default age policy. The
first run returned `unavailable` because no `packslip` was on `PATH`. No live login
was part of this check.

The direct local installation used the published v0.24.0 archive and checksum
through `scripts/install.sh --version v0.24.0`, after `gh attestation verify` passed
for the darwin/arm64 archive. PATH resolved `~/.local/bin/kae`, which reported
`kae v0.24.0`. `config.toml` and `state.json` compared byte-identical before and
after. No credential migration was performed.

## v0.23.0 candidate

Assessed on 2026-10-05 (JST). Application commits since published v0.22.1 include
the localization work (stages 0 to 5, accepted by the operator), place navigation
and the claude 2.1.284 re-verification (`0a7f81c`); the reported version is
`v0.23.0`.

`mise run check` passed in the default locale and under `LC_ALL=C.UTF-8
LANG=C.UTF-8`; the Japanese run was `KAE_LANG=ja LC_ALL=ja_JP.UTF-8 mise run
test-fresh`, and `GOOS=linux go vet ./...` and `git diff --check` passed.
`mise run goreleaser-check`, `mise run release-evidence`, `mise run release-smoke`
and `mise run naming-agreement` passed. The last needed the new reviewed digest: the
installed Claude was 2.1.284, and a login-free temp-HOME `security` shim showed it
reads the same service names as kae writes (see [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions, claude).

Not run, by the operator's decision: the real-machine account-switching checks of
§ Real-Machine Acceptance and the fingerprint-table re-recording. `mise run audit`
fails: its fingerprint test refuses the installed claude (2.1.284, recorded
2.1.282, three literal counts moved: `CLAUDE_CONFIG_DIR`, `claudeAiOauth`,
`oauthAccount`), agy (digest differs from the recorded 1.2.10 build), copilot
(built-in package not materialized), cursor and opencode (artifact not readable).
Authentication behaviour other than claude's naming is therefore carried by the
v0.22.1 evidence and not re-measured here.

### v0.23.0 publication result

On 2026-10-05 (JST), main CI succeeded at tag source `ceda21f55b07cc94d709257b1d96fe6593df6e5c`,
and the release workflow succeeded for tag `v0.23.0`, including the job that signed
the published archives.

`go run ./scripts/releaseverify v0.23.0` returned `status: success` with
`KAE_RELEASE_VERIFY_FRESH=1`: archive contents, checksums, signer/source, Packslip
resources, native version `kae v0.23.0`, the verified-assets installer and the mise
consumer passed. Signature checks stayed enabled. This is not a pass under the
default age policy. The command used Packslip 1.1.1 and mise 2026.9.3, each fetched
into a temporary directory after its GitHub attestation verified; the verifier fixes
both versions, and the machine's own mise is 2026.10.2. The first runs failed on
GitHub's unauthenticated API rate limit at the consumer's release lookup, and the run
after the limit reset passed. No live login was part of this check.

Re-run on 2026-10-05 (JST) with the minimum tested mise, 2026.9.3, and Packslip 1.6.0 (each
fetched into a temporary directory after its GitHub attestation verified),
`go run ./scripts/releaseverify v0.23.0` returned `status: success` with
`KAE_RELEASE_VERIFY_FRESH=1`, and its `toolchain` field recorded Packslip 1.6.0 and mise
2026.9.3. The foreign-signer refusals and the native mise consumer passed. This
is again an explicit isolated zero-age exception, not a pass under the default
age policy.

The direct local installation used the published v0.23.0 archive and checksum
through `scripts/install.sh --version v0.23.0`, after `gh attestation verify` passed
for the darwin/arm64 archive. PATH resolved `~/.local/bin/kae`, which reported
`kae v0.23.0`. `config.toml` and `state.json` compared byte-identical before and
after. No credential migration was performed.

## v0.22.1 candidate

Assessed on 2026-09-29 (JST). Application commits since published v0.22.0 are
`50a11ff` and `a167ee4` (reset countdowns in the `Limit` cell, narrow-terminal
stacked tables, display-width alignment and table emphasis) and `c2d8f59`
(reported version `v0.22.1`). The change is human-text rendering only: JSON
reports, credential IO, adapters and upstream verification metadata are
unchanged, so the v0.22.0 upstream remeasure and credential-switching evidence
stand without a re-run. No live login was part of this assessment.

On `c2d8f59`: `mise run check` and `git diff --check` passed. `mise run audit`
passed: govulncheck reported no vulnerabilities, and the fingerprint read matched
the installed Claude 2.1.282, agy 1.2.10, OpenCode 1.18.32 and Copilot 1.0.88
builds and the installed Cursor bundle (the run named its path, not its build
string), with Codex excluded by design. `mise run naming-agreement` matched
every case. `mise run goreleaser-check`, `mise run release-evidence` and
`mise run release-smoke` passed. A GoReleaser snapshot was not built for this
patch.

The rendering was also run by hand in an isolated `scripts/smoke-env.sh` HOME
with the file secret backend and a fixture `usage-exact.json`, under a
pseudo-terminal: `kae ls` printed the stacked layout at 60 columns and the table
at 200 columns, with the documented emphasis colors.

### v0.22.1 publication result

On 2026-09-29 (JST), [main CI](https://github.com/webkaz-labs/kagikae/actions/runs/36462863879)
succeeded at tag source `474896bc84a213f6c7c68f5c561d931c211ffb9c`, and the
[release workflow](https://github.com/webkaz-labs/kagikae/actions/runs/36463150912)
succeeded for tag `v0.22.1`, including the job that signed the published
archives.

With `KAE_RELEASE_VERIFY_FRESH=1`, `go run ./scripts/releaseverify v0.22.1`
returned `status: success`: archive contents, checksums, signer/source, Packslip
resources, native version `kae v0.22.1`, the verified-assets installer and the
mise consumer passed. Signature checks stayed enabled. This result is not a pass
under the default age policy; the default policy was not tried for this tag. The
command used Packslip 1.1.1 and mise 2026.9.3, fetched into a temporary
directory and placed first on `PATH` after their GitHub attestations verified.
The first run failed because GitHub's unauthenticated API rate limit refused
the consumer's release lookup; the run after the limit reset passed. No live
login was part of this check.

The direct local installation used the published v0.22.1 archive and checksum
through `scripts/install.sh`, after `gh attestation verify` passed for the
darwin/arm64 archive. PATH resolved `~/.local/bin/kae`, which reported
`kae v0.22.1`. `config.toml` and `state.json` compared byte-identical before
and after. No credential migration was performed.

## v0.22.0 candidate

Assessed on 2026-09-29 (JST). Application commits since published v0.21.0 are
`d20d078` and `a7c02be` (a bound directory's store path), `8800ce8` (subscription
windows on `kae`, `kae ls` and `kae accounts`) and `cd2c4a0` (reported version
`v0.22.0`). The upstream remeasure is the commit that adds this section.

Listings read a local usage file, then the usage cache, then at most one usage
request. They do not refresh or rotate tokens. `kae ls --pins` does not show
windows. The new pin field is the store path already used for that binding.

Live switch, rollback and bind were not re-run. The 2026-09-06 Claude global
switch/rollback and bound-directory results, and the Copilot same-account
apply/rollback, remain the evidence for credential switching. That reuse is not
a new live login and not a statement that a current login is healthy. Optional
account-combination checks stay optional. Usage display and the pin store link
were checked by the commit gate, not by a live account.

Rows re-read on 2026-09-29, and only those rows: Claude 2.1.282 login-free shim
and bundle reads; Codex 0.157.1 declarations from tag `rust-v0.147.0` to
`rust-v0.157.1`; agy 1.2.10 binary read, not executed, and no official-archive
checksum was re-fetched; OpenCode 1.18.32 temp-root auth probes; Cursor bundle
`2026.09.08-6caf4ff` for the three-item write and the refresh helper; Copilot
1.0.88 directory rule, including a temp-HOME package extract. Login-gated rows
keep their earlier provenance. Claude's reviewed naming digest is the 2.1.282
file hash after a PATH shim reached both service families. No behaviour-site
hash checker was added.

On this tree, before the commit that adds this section: `mise run check` and
`git diff --check` passed. `mise run audit` passed: govulncheck reported no
vulnerabilities, and the fingerprint read matched Claude 2.1.282, agy 1.2.10,
OpenCode 1.18.32, Cursor `2026.09.08-6caf4ff` and Copilot package 1.0.88. Codex
stays excluded. `mise run naming-agreement` matched the reviewed 2.1.282 digest
for the default, config, trailing, unicode, secure, relative and invalid-user
cases. `mise run goreleaser-check`, `mise run release-evidence` and
`mise run release-smoke` (completion and per-account store) passed. A local
GoReleaser snapshot built darwin/linux × amd64/arm64 archives containing the
binary, README, LICENSE and generated completions; the archive name stayed
`0.21.0-SNAPSHOT` because tag `v0.22.0` does not exist yet, and the binary
reported `kae v0.22.0`.

### v0.22.0 publication result

On 2026-09-29 (JST), [main CI](https://github.com/webkaz-labs/kagikae/actions/runs/36454876914)
succeeded at tag source `23bda1b2a558d1cad76ef3a69a4dd8a9eee48df8`, and the
[release workflow](https://github.com/webkaz-labs/kagikae/actions/runs/36455065063)
succeeded for tag `v0.22.0`, including the job that signed the published
archives. That tag contains the remeasure commit `43b0789` and the CI zsh
install.

The published consumer refused installation under mise 2026.9.3's default
minimum age. The error dated the transparency-log record
`2026-09-28T17:03:36Z`, after its allowed cutoff
`2026-09-27T17:22:09.322994Z`. With `KAE_RELEASE_VERIFY_FRESH=1`,
`go run ./scripts/releaseverify v0.22.0` returned `status: success`: archive
contents, checksums, exact GitHub OIDC signer/source, Packslip resources,
native version `kae v0.22.0`, the verified-assets installer and the mise
consumer passed. Signature checks stayed enabled. This result is not a pass
under the default age policy. The command used Packslip 1.1.1 and mise 2026.9.3
placed first on `PATH`, because the operator mise was 2026.9.15 and `mise run`
would have selected that one. No live login was part of this check.

The direct local installation then used the published v0.22.0 archive and
checksum through `scripts/install.sh`. PATH resolved the regular file
`~/.local/bin/kae`, which reported `kae v0.22.0`. The removal receipt replaced
the v0.21.0 receipt and kept that previous receipt in installation history.
`config.toml` and `state.json` compared byte-identical before and after. No
credential migration was performed.

## Uninstall and Packslip assessment

Assessed on 2026-09-09 (JST) for candidate `c99ccc5`, including the implementation
commits `f71d4d6`, `e5c64a2`, `7fa65ac` and `342140f`. These checks used isolated
HOME/XDG roots or fake credential runners; no live login or operator uninstall
was part of acceptance. The credential-switching contract is unchanged by this
scope, so additional account-combination runs are not required for these delivery
changes.

| Surface | Evidence and boundary |
|---|---|
| Initialization and teardown | `mise run check` passed on `c99ccc5`. Command tests cover shared initialization locking, existing configuration preservation, bounded ownership, customized/unreadable content, partial reports and retained data. The tests exercise fake credential runners rather than live credentials. |
| Direct installation | [VALIDATION.md](VALIDATION.md) § Direct installation receipt smoke passed against `e5c64a2`: staged native install, reinstall, teardown, self-removal and retained configuration. Receipt tests in the full gate cover invalid metadata, image replacement, permissions and interrupted states. Native self-image validation ran on macOS arm64; other release targets were cross-compiled, not executed on this machine. |
| Legacy installer and locks | [VALIDATION.md](VALIDATION.md) § Installer compatibility smoke passed against `7fa65ac`, using the real shell installer with synthetic archives. Both shell/Go lock directions, receipt/history refusal, legacy downgrade and new-protocol failure without fallback passed. Transport is fixture-only. |
| Signed backend lifecycle | [VALIDATION.md](VALIDATION.md) § Packslip consumer smoke passed on `c99ccc5` with mise 2026.9.3 and Packslip 1.1.1 on macOS arm64. Temporary v0.21.0/v0.21.1 binaries and ephemeral key/unlogged trust exercise actual backend install, opt-in postinstall, no-op/repeated init, upgrade preview/apply, project selection, offline reuse, teardown, manager removal and reinstall. Configuration and dummy credential bytes remain unchanged. Wrong key/project/digest/platform and missing assets are refused. This is not a published-history upgrade test. |
| Completion registration | The same fixture runs real Bash 3.2 and Zsh shells across a project/version switch. Distinct fixture-only static candidates expose stale registration; logged executable versions prove dynamic profile queries use the selected binary. Automatic mise loading restores a prior custom registration on deactivation. Manual loading stays stale until repeated, as documented. Zsh captures `compadd` without driving an interactive TTY. Fish resources are retrieved and compared; fish runtime behavior is not verified. |
| Packaging and publication checks | `mise run goreleaser-check` and a GoReleaser snapshot passed on the `342140f` implementation scope; archive inspection found the binary, documentation and generated static completion resources. Verifier unit tests cover exact source/signer/metadata checks and bounded matching/conflicting/interrupted upload paths. Packslip 1.1.1's generated Linux selector is GNU/Linux; musl selection is outside this backend coverage. Published-tag and native consumer results are recorded below. |
| Existing release gates | `mise run audit`, `mise run release-evidence` and `mise run naming-agreement` passed on the `342140f` implementation scope. `mise run release-smoke` passed on `c99ccc5`, including the saved completion and per-account store fixtures. These results do not extend live account acceptance. |
| Conditional upstream lane | Installed fingerprints passed with the existing Codex exclusion. The reviewed Claude 2.1.261 naming comparison passed. The inspected installed-artifact location provided no reviewed old/new pair, so no new detector, artifact cache or verified-version/date change was accepted. [ROADMAP.md](ROADMAP.md) § Upstream-drift automation — what is left retains the reopening conditions. |

### v0.21.0 publication result

On 2026-09-09 (JST), [main CI](https://github.com/webkaz-labs/kagikae/actions/runs/34302652241)
and the [release workflow](https://github.com/webkaz-labs/kagikae/actions/runs/34302756917)
succeeded at tag source `0295772e451393ac66e781cc2d67316aa9ab3a86`, including the
separate job signing verified published archives. Linux tests ran in these jobs;
that is separate from the native macOS lifecycle runs above.

The published consumer refused installation under mise 2026.9.3's
default minimum age: the error dated the transparency-log record
`2026-09-09T02:22:10Z`, after its allowed cutoff
`2026-09-08T02:23:35.350584Z`. The operator then explicitly approved zero minimum
age in the isolated consumer HOME only. With `KAE_RELEASE_VERIFY_FRESH=1`,
`mise run release-verify -- v0.21.0` returned `status: success`: archive contents,
checksums, exact GitHub OIDC signer/source, Packslip resources, native version,
verified-assets installer and actual mise consumer passed. Signature checks stayed
enabled, with no fixture key, unlogged option or URL redirection. This result is
not a pass under the default age policy; the verifier reports the exception.
Fish and non-native lifecycle limits above remain unchanged.

The approved direct local installation then used the published v0.21.0 archive
and checksum through `scripts/install.sh`. PATH resolved the regular file
`~/.local/bin/kae`, which reported `kae v0.21.0`; an installation receipt was
recorded. Existing configuration and state files compared byte-identical before
and after the install. No live login or credential migration was performed.

### Go consumer verification

On 2026-09-09 (JST), maintainer revision `6c08b89` replaced the Packslip Python
consumers with Go. The full commit gate and the isolated Packslip fixture smoke
passed, including Bash/Zsh version transitions, retained data, expected backend
refusals and shared subprocess lifecycle tests. The default published consumer
still refused v0.21.0 under mise's minimum-release-age policy.

With the previously approved isolated `KAE_RELEASE_VERIFY_FRESH=1` exception,
`mise run release-verify -- v0.21.0` returned `status: success` using the Go
consumer: published archives, provenance, exact Packslip signer/source, native
version, installer and completion checks passed. This changes the maintainer
verification runtime, not the signed v0.21.0 assets or the operator's installation.
The native-platform and fish-runtime coverage limits above remain in force.

## Offline recovery and validation assessment

Assessed on 2026-09-09 (JST) for candidate `b0dd08c` against the v0.20.2
application baseline.
The candidate adds synthetic regression controls and corrects Cursor's unsupported
platform explanation; credential IO, attribution, preservation admission, deadline
classification and capability gates are unchanged. The affected diagnostic is
checked with a Linux-shaped fixture. The existing v0.19.1 preservation live result
and v0.20.0/v0.20.1 application results below remain the evidence for unchanged
mutation paths; this is not a new live-account acceptance or a claim about current
login health. No additional real login or live credential investigation was used.

| Candidate | Verdict and evidence |
|---|---|
| Unknown-format preservation and explicit recovery | Accepted command regressions and recovery documentation. `TestPreservationUnknownFormatInterruptedLoginAndRecovery` covers unfamiliar objects and missing/nonnumeric deadlines, interrupted retries, displaced-copy retention, unchanged snapshots and redaction. `TestReloginRefusesUnreadableAndMalformedCredentialBeforeFlow` separates malformed containing JSON from readable unknown members and unreadable files. Whole-document rescue is not built (operator decision, 2026-10-07); the refusal names the unreadable location and leaves it unchanged instead (see below). |
| Failure and retry safety | Accepted `TestReloginPreservationWriteFailureAndExplicitRetry`, covering backend write failure, visible pending metadata, refused automatic retry, explicit removal and retried flow with source intact. Existing capacity, protected-source, concurrent credential/mapping changes and interrupted-storage controls were included in the focused run. No automatic incomplete-record repair was added. |
| State-specific diagnostics | Accepted the observation/recovery table in CLI and the Cursor verification-boundary message. Existing `unsafe_refused`, `auth_unchanged`, metadata diagnostics and preservation states remain the contract; no new JSON tokens or validity claims were added. |
| Numeric zero versus unknown deadline | Accepted conservative characterization in `TestClaudeFreshnessDeadlineUncertaintyDoesNotRevokeTokens`: missing, null, nonnumeric, zero, negative and positive deadlines with populated tokens. Representation change deferred because preservation admission uses artifact bytes, not deadline ordering; a separate field currently has no accepted new consumer. Revocation/deletion changes need separate tool evidence. |
| Upstream behaviour-site detection | Deferred implementation. The installed Homebrew Claude directory and its download-cache filename search provided no old/new pair for this run; the installed 2.1.261 artifact matched the existing reviewed naming digest. A read-only scan found the `profileFetchedAt` anchor, but a single artifact cannot measure identifier-normalized detection against literal-count controls across upgrades. Reuse the existing fingerprint audit; obtain a reproducible pair before designing another checker. |
| Moved directories and aliases | Accepted temporary-fixture controls for refusal while the original directory is missing, recovery after the original path returns, and distinct pin IDs for symlink aliases. Existing symlink-retarget refusal controls were rerun. Migration deferred: neither restoring the old path in a fixture nor canonicalizing an ID establishes a complete reader set or migrates credential/session stores. |
| Codex per-directory keyring preparation | Accepted a teardown continuation in `TestKeychainCodexHomesCoexist`: removing the selected item leaves the other home's bytes intact. Existing canonical-path addressing and capability-refusal controls were rerun. The per-directory capability remains disabled pending the optional live capability check below. |
| Cursor Linux preparation | Accepted `TestCursorLinuxFixtureDoesNotEnableCredentialAccess`, with access/refresh/API-key and preserved Bedrock fields at the documented XDG path. Adapter artifacts remain unsupported and the fixture remains untouched. Linux enablement is deferred pending the actual file-store round trip; synthetic storage is not upstream compatibility evidence. |
| CI placement and delivery | Accepted reuse of the existing `go test ./...` step for the new regressions. No workflow steps or cache policy were added; additional CI admission still requires the Linux cost and distinct-control evidence in ROADMAP. |

**Raw rescue is not built.** A separate command that keeps the raw bytes of a unit
kae cannot read was considered and declined on 2026-10-07. kae never writes a unit
it cannot read, and the unreadable cases split four ways:

1. A malformed `~/.claude.json`. Claude Code copies a corrupted config aside as
   `<name>.corrupted.<timestamp>` and continues with defaults. This is a static
   read of the installed claude 2.1.288 binary (its `Config file corrupted:` and
   `Could not back up corrupted config` strings), not an executed check. kae
   already declares that file's identity artifact safe to lose
   (`oauthAccountSpec` in `internal/adapter/claude/claude.go`).
2. A non-JSON `.credentials.json` (claude's file driver on Linux and Windows). The
   same static read shows upstream's plaintext store returning no login when the
   file does not parse, so those bytes are not a working login upstream either.
3. A keychain item. kae writes only payloads that pass its keychain shape guard,
   and a malformed item is left unchanged.
4. Valid JSON without the declared pointer. That is upstream schema drift, handled
   through the [upstream-auth-drift](../.claude/skills/upstream-auth-drift/SKILL.md)
   skill, not a rescue.

`kae relogin` refuses such a unit before the login flow, names its location and
says kae left it unchanged ([CLI.md](CLI.md) § kae preservation Semantics). Reopen
the rescue only on a reported case where a unit kae could not read held a
recoverable login that the tool's own login then overwrote, or on an upstream
release that drops the corrupted-config copy.

The focused Go JSON report contained passing test events and no failed or skipped
test events for preservation/relogin, capability, addressing, deadline and alias
controls. The full `mise run check` passed after correcting an extra blank line
reported by the formatter. The fixture tests do not reproduce OS keychain failures,
real login interruption or upstream refresh validity; their failed writes and
interrupted flows are injected at existing seams.

The v0.20.3 preparation changes only the version literal and report expectation
relative to `b0dd08c` in application code. Its full commit gate passed, along with
the audit, GoReleaser configuration/snapshot build, login-free naming agreement,
release-evidence and saved completion/per-account-store smokes. The native snapshot
binary reported `kae v0.20.3`. Correctness and quality reviews passed in that order;
the quality fix tightened the test's login environment assertion to exact element
matching and passed targeted verification and correctness re-review. Both reviews
were performed by the same agent under the user's no-subagent instruction.

Release tag `v0.20.3` points to `d52573c`. Its
[main CI](https://github.com/webkaz-labs/kagikae/actions/runs/34249532520) and
[release workflow](https://github.com/webkaz-labs/kagikae/actions/runs/34249730538)
succeeded, including the Linux test step. On 2026-09-09 (JST), the formal
`mise run release-verify -- v0.20.3` run returned structured `status: success`
for the darwin/linux × amd64/arm64 archives, checksums and provenance. Its native
binary reported `kae v0.20.3`; installer verification used a verified-assets
fixture, not live HTTP transport. No local installation was performed; the
operator's installed binary still reported `kae v0.20.2`.

## Recovery guidance validation boundary

Assessed on 2026-09-09 (JST) for implementation candidate `a4daa3d` against
`dd8bc69`. The full `mise run check` gate and the built-binary block in
[VALIDATION.md](VALIDATION.md) § Automatic selection and diagnostic lists passed.
The focused command acceptance run reported passing tests with no skips, including
unreadable metadata. These results use isolated synthetic credentials.

Review of this candidate's application diff found advice changes, with credential
mutation and attribution predicates unchanged. No new live login or credential
mutation was performed for this work; this is not a new live-account acceptance
result or release certification. A future release still follows
[RELEASE.md](RELEASE.md) § Release procedure.

### v0.20.2 release assessment

Assessed on 2026-09-09 (JST) against implementation candidate `a4daa3d` and
its acceptance record at `deb1d97`. The release preparation changes only the
version literal and report expectation in application code. Recovery advice
changes are covered by the isolated acceptance above; credential mutation and
attribution behavior are not changed by this release. No additional live login
or credential write was performed, and no current login validity is claimed.

The release candidate passed the full commit gate, audit, GoReleaser configuration
check and snapshot, login-free naming agreement, release-evidence mutations,
saved completion/store smokes and the automatic-selection/diagnostic-list smoke.
The initial sandboxed gate could not exercise the intentional info/exclude write;
the full gate passed when rerun with that filesystem permission. Correctness and
quality reviews passed without subagents, following the user's prohibition.
Release tag `v0.20.2` points to candidate `0a95a08`. Main CI and the release
workflow succeeded. On 2026-09-09 (JST), `mise run release-verify -- v0.20.2`
returned `status: success` for the darwin/linux × amd64/arm64 archives, checksums
and provenance attestations. The native archive and isolated installer reported
`kae v0.20.2`; the installer used verified-asset fixtures, not live HTTP transport.
The local `mise run install` and completion refresh succeeded, and the installed
binary reported `kae v0.20.2`.

## Applicability for a maintainer-only release

A release that changes only maintainer tooling may reuse recorded live-account
acceptance for unchanged application behavior. Compare the candidate with the
accepted revision: relevant application sources, dependencies and build inputs
must be unchanged, apart from the reviewed version literal and its report test.
Confirm the reviewed upstream version and driver mechanism, and run the installed
behavior audit. Compare artifact digests when the earlier record contains them;
without an earlier digest, record version-level agreement rather than claiming
identical bytes. A contrary incident, relevant drift, changed assertion or unclear
impact requires the affected live check again, with the session protections below.

Record which original results are reused, their original revision/date, the
comparison and its limits. Reuse is not a new live run or assurance that a current
login is healthy. Re-run affected maintainer checks and isolated smokes; verify the
newly published artifacts and installer. Application changes still require the
affected live acceptance before release.

### v0.18.5 applicability result

Assessed on 2026-09-07 for candidate `a2ad1c0`. Comparison with accepted
candidate `64c4ec3` found only the version literal and its report test changed
in application sources, dependencies and GoReleaser inputs. The 2026-09-06
Claude global switch/rollback, Copilot same-account apply/rollback and Claude
bound-directory results below are reused under the applicability rule above.
This is not a new live run or a statement about current login health; optional
account combinations retain their recorded limits.

The installed behavior and vulnerability audit, GoReleaser configuration check,
and naming agreement passed. Claude remains 2.1.261 with the naming harness's
reviewed digest; Copilot remains 1.0.83, with version-level agreement because
its earlier record has no digest. No contrary authentication incident was
identified in this assessment. Full commit checks, release-evidence and both
saved release smokes passed. The store smoke exposed doubled separators from a
trailing-slash TMPDIR; the candidate normalizes the allocation prefix and the
same smoke passed afterward.

After publication on 2026-09-07 (JST), `mise run release-verify -- v0.18.5`
returned `status: success` for the darwin/linux × amd64/arm64 archives,
checksums and attestations. The macOS arm64 binary and isolated installer both
reported `kae v0.18.5`. The installer used verified-asset fixtures rather than
exercising its HTTP transport.

### v0.18.4 applicability result

Assessed on 2026-09-07 for candidate `fe5e3c1`. Comparing application sources,
dependencies and GoReleaser inputs with accepted candidate `64c4ec3` found only
the version literal and its report-test expectation changed. The 2026-09-06
Claude global switch/rollback, Copilot same-account apply/rollback and Claude
bound-directory isolation results below are reused for that unchanged behavior.
This is not a new live-account run or a current-login health check; the optional
two-account Copilot case remains unmeasured.

The installed behavior audit passed with Claude 2.1.261 and Copilot 1.0.83.
Claude's digest matched the reviewed binary used by the naming harness; the
earlier Copilot record has no digest, so its agreement is version-level only.
No contrary incident was identified in this release's assessment.
The updated `mise run naming-agreement` passed its controls and address cases
against the installed Claude binary. `mise run release-smoke` passed both saved
completion and credential-store blocks in isolated environments. Neither command
substitutes for the reused live-account results.

The new Go verifier passed against published v0.18.3, checking its archive
manifest, checksums, attestations, native version and isolated installer with
verified assets; that result is the verifier's pre-release baseline.
After publication on 2026-09-07 (JST), `mise run release-verify -- v0.18.4`
returned `status: success` for the darwin/linux × amd64/arm64 archives,
checksums and attestations. The native macOS arm64 binary and isolated installer
reported `kae v0.18.4`. The installer used verified-asset fixtures, so this did
not exercise its HTTP transport.

## Credential-expiry observation — does `refreshTokenExpiresAt` predict the login's death? (**open**)

**If claude has just asked for a login it did not ask for before: read that account's
`relogin_by` out of `kae ls --json` before you log back in** ([CLI.md](CLI.md)
§ Credential freshness in listings). Logging in first destroys the measurement. What to
record is below; everything between here and it is why this section exists.

Opened 2026-07-31, then briefly closed on a documentation citation and reopened the
same day. The reason it was reopened is the useful part.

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
vendor page states it. A documentation citation is also a weaker instrument than every
sibling measurement in this file, each of which is settled only by a dated run — and
[ADAPTERS.md](ADAPTERS.md) § Verified Upstream Versions is explicit that kae depends
on undocumented upstream *behaviour*, and that where docs and the binary disagree the
binary wins. Closing this
one on a citation would have set a precedent the rest of the file does not follow.

**This is an observation to record when it happens, not a run to schedule** (changed
2026-08-16; the scheduled form and why it was withdrawn are below). It blocks no
release. It keeps the date it was opened and stays open; what it no longer has is
anything to schedule.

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

**Why the scheduled form was withdrawn.** It asked for an aged specimen: capture
immediately after a `/login`, then leave that account untouched past `relogin_by` while
working in another. Nothing about it was wrong; it is that **the specimen is an account
nobody works in**, and an account in rotation is refreshed before its deadline arrives.
Whether a machine has one to spare is the operator's state and not this repository's:
on the machine this was withdrawn for, none was spare (2026-08-16), so every candidate
got refreshed first. A third account nobody works in would restore the scheduled form,
and that is the whole of what it costs; short of that, the opportunistic record above is
what is available.

This matters only to whoever restores it. **Which branch of it could cost a working
credential was never established** — an earlier note named the branch where the snapshot
still works, which is backwards on the rotation row in
[VALIDATION.md](VALIDATION.md) § Upstream Behaviour Assumptions, and the reasoning
pointing at the other branch is no better measured. Neither record above has such a
branch.

## Per-account credential store convergence — live premises

These procedures check the four live premises that
[ROADMAP.md](ROADMAP.md) § Per-account credential store convergence names
before launches converge on the managed login, and the settings reference
form behind the `kae use` and `kae run -s` decision. Each procedure records its
result under itself, with the kae revision, the Claude Code version and the
date. A fixture or test cited here does not replace a live result for the part
it leaves open.

**Shared preconditions.** macOS with the ordinary login Keychain, stock Claude
Code 2.1.339 or later, `jq`, and the candidate kae build installed. Use a
second or throwaway registered Claude account (`side` below) that already has
a managed login selected by `kae relogin claude side --scope shared-config`,
under the account precondition in § Real-Machine Acceptance (release only).
Stop every `kae run claude side` session first unless a step opens one.
Keep kae's own renewals and Claude launches out of the run, because a Claude
pass of the automatic job reads the official login status and the quota
reader starts Claude Code in the selected store; either can renew `G` first
and change `G` and `S` under a procedure. Quit the menu-bar app, which also
stops the watch it owns, and do not run `kae relogin --watch`,
`kae quota watch` or a `kae quota` read during the procedures. Record
`kae relogin --automatic status claude --json | jq -c '{status, reason, running}'`
and whether kae's configuration sets the top-level
`claude_ordinary_login_observation` to `true`. A `disabled` or
`unconfigured` status without a `reason` needs nothing more. An
`unsupported` status needs nothing more only with the reason
`unsupported_environment` or `renewal_route_unavailable`; any other reason
can leave a job loaded, so stop and ask the person. Otherwise run
`kae relogin --automatic disable claude` and read the status again until it
reports `disabled` with no `reason` and `running` false. After the last
procedure, and also when a stop condition ends the run early, restore a job
you disabled with `kae relogin --automatic enable claude`. That command also
turns on the ordinary-login check, which `disable` turned off; when
`claude_ordinary_login_observation` was not `true` before, ask the person
before enabling, because no command restores the managed-only setting. Use a
shell where `env | cut -d= -f1 | grep -E '^(ANTHROPIC_|CLAUDE_)'` prints nothing, and start
Claude through `env` as written so a shell alias of that name does not
apply. Derive the selected generation directory `G` and its Keychain service
`S` once; `XDG_DATA_HOME` must be unset or absolute:

```sh
unset G S
D="$(cd "${XDG_DATA_HOME:-$HOME/.local/share}/kagikae/isolation/global/claude/side/.shared-run/.native-login" >/dev/null && pwd -P)"
if [ -n "$D" ] && [ -s "$D/active" ]; then
  G="$D/$(tr -d '\n' < "$D/active")"
  S="Claude Code-credentials-$(printf %s "$G" | shasum -a 256 | cut -c1-8)"
  printf 'G=%s\nS=%s\n' "$G" "$S"
else
  echo "no managed login selected for side; stop"
fi
```

If the block prints `stop`, stop there: `G` and `S` stay unset, and an
interactive shell does not stop on its own. The commands below write `"${S:?}"`
and `"${G:?}"` so a line run with an unset value fails alone instead of
addressing another item.

`pwd -P` matches the canonical data directory kae uses for the selection. The
hash matches [ADAPTERS.md](ADAPTERS.md) § Credential storage resolution for an
ASCII path; a path with non-ASCII characters needs the NFC step that section
describes. The item's account attribute is `$USER`. Never run
`security dump-keychain -d` or put a token on a command line. Record user and
organization identifiers only as present, absent, equal or different, never
their values.

**Stop conditions for every procedure.** Stop and record the observation when
macOS shows a Keychain access dialog: choose **Deny**, never **Always Allow**,
because allowing changes the item's access list. Also stop when `claude` reports
that it is not logged in, when a kae command returns `relogin_needed` or
`managed_refresh_unconfirmed`, or when a step would need a Keychain setting
change. Recovery is the official
`kae relogin claude side --scope shared-config`; it can select a new
generation, so derive `G` and `S` again with the block above before any
further step.

**Premises already established without the live store.** These parts are
excluded from the live procedures:

| Part | Evidence |
|---|---|
| A credential directory and a separate configuration directory address the item named by the credential directory | `scripts/namingagreement/` and § Bound-directory credential store (macOS, no login needed), case "separate credential directory" |
| The silent reader refuses an unverified route, a replaced path and a scope outside the login Keychain | `internal/keychain/silent_darwin_test.go` |
| A managed launch checks the registered owner before and after the official status read | `checkClaudeNativeRunLogin` in `internal/cmd/claude_managed_launch.go`; `TestRunClaudeNativeSharedConfig` |
| Leases survive the launcher's exit and block covered binding writes | `TestRunClaudeKeepsLeasesAfterLauncherExit`, `TestRunClaudeIsolatedLeaseProtectsTheCredentialAndBinding` |
| Two 2.1.339 clients with separate configuration directories and one credential directory used one refresh lock in that directory, and a client waiting on a held lock used the newer pair instead of exchanging | § Claude same-store relogin with ordinary launches (file store and loopback provider) |
| A refresh-token exchange stores the provider's user and organization IDs, and stores none when the provider omits them | § Claude same-store relogin with ordinary launches (2026-12-10, loopback provider) |
| The stored attribution is parsed and requires both IDs and the inference scope | `TestParseOAuthCredentialAttribution` |

Adoption by an open client after another client's renewal in the production
Keychain is not among them; the binding procedure covers it.

### Silent read of the selected managed login item

Premise: kae can read the selected generation's production Keychain item
without a dialog, through its in-process reader or through
`/usr/bin/security`, which the 2026-12-11 approval in ROADMAP allows for the
owner check, attended and unattended. Earlier results on this page found the
item's attributes readable while kae's in-process password read with interaction disabled
stopped at `SecKeychainItemCopyContent` and reported
`managed_keychain_unverified`.

- **Reads:** the item at `S` and `$USER` in the login Keychain: its
  attributes, then its password through kae's reader and, separately, through
  `/usr/bin/security`.
- **Writes:** none. No lock files, Keychain settings or credentials change.
- **Steps:**
  1. `security find-generic-password -s "${S:?}" -a "$USER" ~/Library/Keychains/login.keychain-db >/dev/null; echo $?`
     reads only attributes.
  2. `kae relogin claude side --renew-managed --dry-run --json; echo $?`;
     record `error_code` and `reason`, or `status` on success, and the exit
     code.
  3. The route Claude Code uses, timed, in a shell with `set -o pipefail` so
     a failed read is not hidden by `jq`:
     `time security find-generic-password -s "${S:?}" -a "$USER" -w ~/Library/Keychains/login.keychain-db | jq -c '.claudeAiOauth | {expiresAt, user: (.accountUuid != null), org: (.organizationUuid != null)}'`
  4. The unattended case, from a one-shot LaunchAgent in the same login
     session, with the screen unlocked and awake. launchd supplies neither
     `S` nor a usable `PATH`, so write a script with both filled in and with
     the real `jq` executable rather than a mise shim. `launchctl submit`
     starts the job again whenever it exits, so the script removes its own job
     as its last command. The block submits nothing when no real `jq` is
     found:

     ```sh
     J="$(mise which jq 2>/dev/null || command -v jq)"
     case "$J" in */shims/*|'') echo "no real jq path; stop" ;; *)
     T="$(mktemp -d)"
     cat > "$T/probe.sh" <<EOF
     #!/bin/sh
     { /usr/bin/perl -e 'alarm 10; exec @ARGV' /usr/bin/security find-generic-password -s '$S' -a '$USER' -w "$HOME/Library/Keychains/login.keychain-db"; echo "rc=\$?" >&2; } 2>"$T/rc" | '$J' -c '.claudeAiOauth | {expiresAt, user: (.accountUuid != null), org: (.organizationUuid != null)}' > "$T/out"
     /bin/launchctl remove kae.convergence.probe
     EOF
     chmod 700 "$T/probe.sh"
     launchctl submit -l kae.convergence.probe -- "$T/probe.sh" ;;
     esac
     ```

     Wait fifteen seconds, longer than the alarm, record `$T/rc` (the `security` status; 142 is the
     ten-second alarm), `$T/out` and whether a dialog appeared on the desktop.
     `launchctl list kae.convergence.probe` must then fail; if it still finds
     the job, run `launchctl remove kae.convergence.probe` and record that the
     job did not remove itself. Then `rm -rf "${T:?}"`. Step 4 passes when `rc=0`,
     `$T/out` holds the object and no dialog appeared. A locked screen and a
     wake from sleep are outside this step; record them as untested, or repeat
     step 4 in that state and record it separately.
- **Pass:** step 1 exits 0 and no dialog appears, and either step 2 exits 10
  with `managed_namespace_unverified` (normal builds report it only after a
  verified read by kae's reader) or step 3 prints the object. Record which
  route passed, step 3's duration, and step 4's result under its own pass
  definition: the duration sets the
  owner check's time limit, and step 4 decides whether watches and scheduled
  checks can use the route or must report unverified.
- **Fail:** step 1 exits 44, or neither step 2 nor step 3 reads the item
  without a dialog. `unavailable` or `lock_busy` from step 2 is
  inconclusive; resolve the cause and repeat.
- **Approval:** a person runs every step in their own login session. Steps 3
  and 4 read the production secret; approve them separately from steps 1 and
  2.

On 2026-12-13, the person ran every step for `side` with the installed kae
`e61e5c86` (reporting v0.25.0) and stock Claude Code 2.1.339, the automatic
job disabled and the menu-bar app closed. Step 1 exited 0 and the person
reported no dialog. Step 2 exited 10 with `unsafe_refused` and
`managed_keychain_unverified`, as in the earlier results: kae's in-process
reader again did not verify a silent read. Step 3 printed the object with
both identifiers present in 0.019 s and exited 0. Step 4 from the one-shot
LaunchAgent recorded `rc=0` and the same object, and the job removed itself.
Asked after each step, the person reported no dialog for any of the four
steps. On that report the premise
passes through the `/usr/bin/security` route, attended and from the
LaunchAgent; a locked screen and a wake from sleep are untested.

On 2026-12-13, step 2 for `side` with kae `d1265d4f`, which reads the item
through `/usr/bin/security`, exited 10 with `managed_namespace_unverified`,
past `managed_keychain_unverified`, and the person reported no dialog.

### User and organization across a managed renewal

Premise: when Claude Code renews the selected login against the production
provider, the replacement keeps the same user and organization, and the
provider's profile for the new access token names the registered account.

- **Reads:** the item at `S` before and after renewal through
  `/usr/bin/security` as in the silent-read procedure's step 3, printing only
  `expiresAt` (epoch milliseconds) and the identifiers' presence and
  equality; the official profile endpoint once with the new access token.
- **Writes:** Claude Code replaces the item at `S` and may create and remove
  `.oauth_refresh.lock` in `G`. kae writes nothing.
- **Steps:**
  1. Watch `expiresAt` with the silent-read step 3 command. Do not use `side`
     anywhere else from now on, so no other client renews first.
  2. When fewer than five minutes remain, save the identifiers for comparison
     without printing them:
     `T="$(mktemp -d)"; security find-generic-password -s "${S:?}" -a "$USER" -w ~/Library/Keychains/login.keychain-db | jq -c '.claudeAiOauth | [.accountUuid, .organizationUuid]' > "$T/before"`.
     `jq -e 'all(. != null)' "$T/before"` must succeed.
  3. `env -u CLAUDE_SECURESTORAGE_CONFIG_DIR CLAUDE_CONFIG_DIR="${G:?}" claude auth status --json`
     once. In the 2.1.339 loopback fixture this command renewed at startup
     with 240 seconds left; the production threshold is part of what this
     step observes. When the access token has already expired and the item
     stays unchanged, the status read is not renewing it: use the request in
     the 2026-12-13 result below instead, which also sends one model request.
  4. Repeat the step 2 read into `$T/after`, check
     `jq -e 'all(. != null)' "$T/after"` and `cmp "$T/before" "$T/after"`, and
     check with the step 1 command that `expiresAt` advanced.
  5. Check that the item holds an access token; the printed status must be
     0, and stop otherwise:
     `security find-generic-password -s "${S:?}" -a "$USER" -w ~/Library/Keychains/login.keychain-db | jq -e '.claudeAiOauth.accessToken | type == "string"' >/dev/null; echo $?`.
     Query the profile without putting the token on the command line, keeping
     the response body in `$T` (`mktemp -d` creates it `0700`):
     `security find-generic-password -s "${S:?}" -a "$USER" -w ~/Library/Keychains/login.keychain-db | jq -r '"Authorization: Bearer " + .claudeAiOauth.accessToken' | curl -s -o "$T/profile.json" -w '%{http_code}\n' -H @- https://api.anthropic.com/api/oauth/profile`
     prints only the HTTP status. Then
     `jq -c '{account: .account.uuid, organization: .organization.uuid}' "$T/profile.json" > "$T/profile"`
     and `jq -e -s '.[0] == [.[1].account, .[1].organization]' "$T/after" "$T/profile"`.
     If either profile value is null, list only the response's key paths with
     `jq -c '[paths | map(tostring) | join(".")]' "$T/profile.json"` before
     concluding; never print the body.
  6. `kae run claude side -- claude -p "say hi" </dev/null` returns a reply.
     `rm -rf "${T:?}"`, also when a stop condition ends the procedure early: it
     holds the account's identifiers and profile.
- **Pass:** `expiresAt` advanced, both identifiers are present and `cmp` finds
  no difference, the profile's account and organization equal them, and step 6
  replies.
- **Fail:** either identifier is missing or changed, or the profile names
  another account or organization. An item unchanged after step 3 is
  inconclusive: the window was outside the production threshold, so repeat
  from step 2 with less time left, such as under four minutes, after
  `rm -rf "${T:?}"`.
- **Stop:** an `invalid_grant` renewal empties the token pair; stop and
  relogin. Repeat step 3 only after an unchanged item, never after a renewal.
- **Approval:** a person runs every step. Steps 1, 2, 4 and 5 read the
  production secret, step 3 spends the production refresh grant, and step 5 sends the
  access token to the provider.

On 2026-12-13, the person ran the procedure for `side` with the same build,
starting with an access token that had expired about 90 minutes earlier.
Step 3's `claude auth status --json` exited 0 and left `expiresAt` unchanged:
in that one run the status read did not renew an expired access token. The
loopback fixture's `auth status` renewed with 240 seconds left; it was not
tried there with an expired token. The run was repeated with step 3 replaced
by `env -u CLAUDE_SECURESTORAGE_CONFIG_DIR CLAUDE_CONFIG_DIR="${G:?}" claude -p "say hi"`,
which exited 0 and renewed the login: `expiresAt` advanced, both identifiers
stayed present and equal, the profile endpoint answered 200 and named the
same account and organization, and step 6 replied. The premise passes; the
status read did not trigger a renewal in this run.

### Binding on every reuse

Premise: a launch outside the shared-config launcher can read the selected
generation through `CLAUDE_SECURESTORAGE_CONFIG_DIR` with its own
configuration directory, and an open shared-config process adopts a
replacement written by that launch. This is the shape a converged Pin or
`use -i` launch takes.

- **Reads:** attributes of the item at `S` and of the per-account item before
  and after; replies from both clients.
- **Writes:** Claude Code may replace the item at `S`. A new private
  configuration directory `C` receives Claude's own configuration files. The
  per-account credential store under `credstore/claude/side/` must stay
  untouched.
- **Steps:**
  1. `C="$(mktemp -d)"`. The per-account store a `side` binding exports is
     `${XDG_DATA_HOME:-$HOME/.local/share}/kagikae/credstore/claude/side`, spelled
     as in the `CLAUDE_SECURESTORAGE_CONFIG_DIR` line of a `side` Pin fragment
     when one exists. Derive its service with the `shasum` line above, without
     `pwd -P`. Record the `mdat`
     attribute of both items from
     `security find-generic-password -s "<service>" -a "$USER" ~/Library/Keychains/login.keychain-db`.
  2. Terminal A: `kae run claude side` and complete one turn.
  3. Terminal B, after the derivation block and with `C` set to step 1's
     path: `env CLAUDE_CONFIG_DIR="$C" CLAUDE_SECURESTORAGE_CONFIG_DIR="${G:?}" claude -p "say hi" </dev/null`.
     An onboarding or trust prompt in `C` is not a failure; complete it and
     repeat.
  4. If the access expiry is inside Claude's renewal window, start step 3
     again inside that window so B renews; otherwise record that no renewal
     was observed.
  5. Terminal A completes its next turn.
  6. Record `mdat` again for both items, check that no `.credentials.json`
     appeared in `G` or `C`, and `rm -rf "${C:?}"`: its `.claude.json` holds
     account identifiers.
- **Pass:** B replies without a dialog, A's next turn completes, no plaintext
  credential appears, and the per-account item's `mdat` is unchanged. With a
  renewal in step 4, the item at `S` changed and A's next turn still
  completed.
- **Fail:** B reports not logged in, A asks for sign-in after B's renewal, a
  plaintext file appears, or the per-account item changed.
- **Approval:** a person runs steps 2–5 with the production item; step 4
  spends the refresh grant.

On 2026-12-13, with the person's approval, an agent ran steps 2–5 for `side`
with the installed kae `d1265d4f` and Claude Code 2.1.346. A's interactive
`kae run claude side` answered three turns without a sign-in prompt, and B's
`claude -p` answered before and after the expiry, both exiting 0. A renewed
the login about two minutes before the expiry, so B did not
write a replacement: B's second run read the login A had renewed, and A's
later turns completed. The item at `S` changed with that renewal, the
per-account item's `mdat` did not, no `.credentials.json` appeared, and no
dialog was reported. The pass criteria are met. A adopting a replacement
written by B was not exercised.

### Refresh lock for a launch without a kae lease

Premise: a launch from an activated Pin or `use -i` shell holds no kae
lease, so Claude's own `.oauth_refresh.lock` is the only coordination it
carries. That the launch holds no lease follows from its structure: kae takes
leases only in its own launcher processes, and this launch has none in its
ancestry. A renewal preview cannot show it either, because the preview takes
the lease shared and does not report `lock_busy` beside a shared holder.
This procedure therefore checks only where Claude's lock appears. Whether
kae's non-preview renewal or a selection change can race such a launch stays
open: normal builds stop the renewal at `managed_namespace_unverified`, and
the preview neither waits on nor reads Claude's lock.

- **Reads:** the entries of `G` and of the lock when it is a directory.
- **Writes:** Claude Code's refresh lock and item replacement only. A new
  private configuration directory `C` receives Claude's own configuration
  files. No relogin, selection change or renewal `--yes` runs.
- **Steps:**
  1. Before the window, in a terminal of its own, run the derivation block
     above first, since `G` exists only in the shell that ran it, then start
     a watcher. It keeps
     the first listing that shows the lock and runs until an `.owner` record
     appears, since the lock can last under a second and the record can
     appear after the lock, beside it or inside it. Stop it with Ctrl-C when
     no `.owner` record appears during a renewal, then record
     `printf '%s\n' "$first"`:

     ```sh
     first=
     if { command ls -la "${G:?}"; command ls -la "$G/.oauth_refresh.lock" 2>/dev/null || :; } | grep -q 'owner$'; then
       echo "an owner record already exists in G; stop"
     else
       until out=$(command ls -la "${G:?}"; command ls -la "$G/.oauth_refresh.lock" 2>/dev/null || :)
         [ -n "$first" ] || ! printf %s "$out" | grep -q oauth_refresh || first=$out
         printf %s "$out" | grep -q 'owner$'
       do sleep 0.05; done
       printf '%s\n' "$first" "$out"
     fi
     ```

     If it prints `stop`, another client holds or left the lock: stop and
     record the listing, because a sighting would not belong to B.

  2. Inside the window, start Terminal B, also after the derivation block:
     `C="$(mktemp -d)"`, a new one
     because the binding procedure removed its own, then the binding
     procedure's step 3 command with this `C`, interactive, started through
     `env` with no kae process in its ancestry. Claude renews at startup
     inside the window, so the watcher must already run.
  3. After B's renewal, quit B, check that no `.credentials.json` appeared in
     `G` or `C`, and `rm -rf "${C:?}"`.
- **Pass:** the watcher shows `.oauth_refresh.lock` and its `.owner` record
  in `G`.
- **Fail:** the lock appears in another directory or not at all during a
  renewal that B performed. A lock seen without an `.owner` record is
  inconclusive; record `$first` and repeat in a later window.
- **Approval:** a person runs every step. Step 2 needs a renewal window and
  B's renewal spends the refresh grant.

On 2026-12-14, with the person's approval, an agent ran the procedure with
the installed kae `d1265d4f` and Claude Code 2.1.346; no kae process was in
B's ancestry. B started an
interactive `claude` through `env` at 00:59:38 JST, just after the selected
login's expiry. At 00:59:42 the watcher's first listing with the lock showed
`.oauth_refresh.lock` (an empty directory) and `.oauth_refresh.lock.owner`
in `G`. The login's expiry moved forward about eight hours with both
identifiers present. No `.credentials.json` appeared in `G` or `C`, the
per-account item's `mdat` did not change, and no Keychain dialog or sign-in
prompt appeared. B quit during Claude's first-run screens. The premise passes.

### Managed login named in Claude's user settings

Premise for the `kae use` and `kae run -s` decision: an `env` entry for
`CLAUDE_SECURESTORAGE_CONFIG_DIR` in `~/.claude/settings.json` that names
`G` routes an ordinary `claude` to the managed login. The loopback trial in
§ Claude same-store relogin with ordinary launches (2026-12-10) showed that
such an entry moves a request to the named directory's login with fictional
credentials, and that `claude auth status` reports the cached identity rather
than the login that served a request. This procedure records the production
Keychain result and two effects on kae's routes. Before the user settings reference, the shared-config launcher linked
`settings.json` from the normal Claude home and refused this key in it, and a
`kae pin -s` directory linked the same file, so the entry would have applied
there over the binding's own variable. Kae-owned directories now hold a copy
without the entry while the real file has one
([ADAPTERS.md](ADAPTERS.md#user-settings-reference)); steps 4 and 6 check that
on the real machine. `kae run -i`
uses the isolated home's own `settings.json` unless `isolated_shared_items`
lists it, so the entry neither applies there nor is refused.

- **Additional precondition:** no Claude process runs while the entry is in
  place, from step 1 to step 5 and from step 6 to step 7 (`pgrep -x claude`
  prints nothing), because the restore puts `~/.claude.json` back from a copy
  and would discard another process's writes. `isolated_shared_items` does not
  list `settings.json`. The ordinary login (the default item
  `Claude Code-credentials`) belongs to a different account than `side`, so
  the two logins can be told apart. The access expiry of `G`'s login must
  enter Claude's renewal window during step 3, as in the managed renewal
  procedure. Step 6 binds a throwaway third registered account, `alt`
  below, that differs from `side` and from the ordinary login's account and
  that no work uses. Do not bind `main` or any account in use there: if the
  entry does not route the launch, Claude renews that account's per-account
  copy, and the rotation can sign out every other copy of that login,
  including the ordinary login. Without such an account, skip steps 6 and 7
  and record the bound-directory effect as untested.
- **Reads:** `~/.claude/settings.json` and `~/.claude.json`; attributes of the
  item at `S`, of the default item and of `alt`'s per-account item (derive
  its service as in the binding procedure's step 1); the bound directory's
  mise trust status and its two Claude variables; exit codes.
- **Writes:** `~/.claude/settings.json` gains one `env` key twice, each time
  restored byte for byte; `~/.claude.json` may change and is restored the
  same way. Claude Code may replace the item at `S`. Step 4's `kae run -i`
  may write `side`'s global isolated home and its per-account store
  `credstore/claude/side`, and harvests a newer login there back into
  `side`'s saved login. Step 6 creates a profile, a scratch directory and its
  binding (fragment, `isolation/<pin-id>/claude/shared/`, and `alt`'s
  credential in `credstore/claude/alt`), which step 7 removes as it
  describes.
- **Steps:**
  1. `T="$(mktemp -d)"`. If `~/.claude/settings.json` is a symlink, stop and
     ask the person: the edit would write through to its target. Running
     steps 2 and 3 with a scratch `CLAUDE_CONFIG_DIR` that holds a copy is the
     alternative to offer. Copy `~/.claude/settings.json` and
     `~/.claude.json` into `$T` with `cp -p`, recording any file that is
     absent; if `settings.json` is absent, use `echo '{}' > "$T/settings.json"`
     as the base. If it contains JSONC comments, stop: the `jq` edit below
     cannot preserve them. Record `mdat` of the three items; `alt`'s item
     at the service of
     `${XDG_DATA_HOME:-$HOME/.local/share}/kagikae/credstore/claude/alt` may
     be absent, and whether it exists decides step 7.
  2. Add the entry:
     `jq --arg g "${G:?}" '.env = ((.env // {}) + {CLAUDE_SECURESTORAGE_CONFIG_DIR: $g})' "$T/settings.json" > "$T/new" && cat "$T/new" > ~/.claude/settings.json`.
  3. Inside `G`'s renewal window, from a shell outside any bound directory:
     `env claude --no-session-persistence -p "say hi" </dev/null`. Record the
     reply, then `mdat` and `expiresAt` at `S` and `mdat` of the default
     item.
  4. Record the exit code and message of
     `kae run claude side -- claude --no-session-persistence -p "say hi" </dev/null`
     (shared-config) and of
     `kae run -i claude side -- claude --no-session-persistence -p "say hi" </dev/null`.
     `side`'s saved login can have expired; if `run -i` reports not logged
     in, record that as its result and do not sign in there. The shared stop
     condition on a not-logged-in client does not apply to this one command,
     because it does not read `G`; recovering `side`'s saved login is
     outside this procedure.
  5. Restore: `cat "$T/settings.json" > ~/.claude/settings.json` (or remove
     the file if it was absent) and `cat "$T/.claude.json" > ~/.claude.json`
     (or remove it if it was absent), then `cmp` each restored file against
     `$T`, or check with `[ ! -e <file> ]` that a file absent before is
     absent again, and
     `rm -rf "${T:?}"`: the copies can hold MCP server environments and API
     keys. The ordinary `claude` is back on its own login until step 6.
  6. In a later renewal window of `G`'s login, since step 3 used the first,
     repeat steps 1 and 2 right before this step, with a new `$T`. Then
     `kae profile set convergence-scratch claude alt`; in a new scratch
     directory outside any repository run `kae pin -s convergence-scratch`.
     kae does not trust the fragment it writes, so trust this procedure's own
     fragment explicitly there:
     `mise trust .config/mise/conf.d/kagikae.toml`. In a mise-activated shell
     there, before any launch, `mise trust --show` must report the
     directory's configuration trusted, and
     `printenv CLAUDE_CONFIG_DIR CLAUDE_SECURESTORAGE_CONFIG_DIR` must print
     a path ending in `isolation/<pin-id>/claude/shared` and one ending in
     `credstore/claude/alt`; record both and go to step 7 if either differs.
     Then run `claude --no-session-persistence -p "say hi" </dev/null`
     through `env` and record which of the items at `S`, `alt`'s
     per-account item and the default item changed.
  7. Restore and check as in step 5, and `rm -rf "${T:?}"`. In the scratch
     directory run `mise trust --untrust .config/mise/conf.d/kagikae.toml`
     first, while the fragment still exists, then `kae unpin --purge` when
     step 1 found no item for `alt`'s store, so step 6 created it, and plain
     `kae unpin` otherwise. On a keychain platform the store directory is
     empty and only its name addresses the item, so its existence decides
     nothing. Then `kae profile rm convergence-scratch` and move the scratch
     directory to the Trash. Report what remains: the configuration that
     `kae unpin` keeps under `isolation/<pin-id>/claude/shared/`, and
     `alt`'s login in `credstore/claude/alt` when that store existed
     before, when `--purge` kept it because other bindings still refer to it
     (kae prints how many), when it could not complete that count, or when the
     account lease was busy.
- **Pass:** the observations are recorded and every restore check passes. Routing to `G` is shown only when step 3 or step 6 advanced
  `expiresAt` at `S` and left the other item unchanged; without an observed
  renewal, record routing as unproven. A reply alone does not show routing.
  The expected step 4 results are a launch for shared-config that stays on
  `side`'s own credential directory through `--settings`, and a launch for
  `run -i`; record any difference.
- **Stop:** restore immediately when step 3 or step 6 reports not logged in
  or shows a dialog, and when step 6 changes the default item. Start no Claude
  process other than the steps' own while the entry is in place, and never
  leave the entry in place between renewal windows.
- **Approval:** a person runs every step. Steps 2 and 6 change a real HOME
  file that every ordinary Claude launch reads, step 6 creates a real binding
  for `alt`, steps 3 and 6 can spend the managed refresh grant, step 4 can
  spend `side`'s saved login grant, and step 6 can spend `alt`'s.

Not run. On 2026-12-14 the person decided the `kae use` and `kae run -s`
target without this procedure ([ROADMAP.md](ROADMAP.md) § Per-account
credential store convergence), so the production Keychain result and both
effects on kae's routes remain untested. Use the procedure when a report
from those routes calls the decision into question. Since `kae use` writes the
reference itself ([CLI.md](CLI.md) § kae use Semantics), its live check is a
person's `kae use claude <account>` after installation, followed by one ordinary
`claude` request: the selected generation's item advances and the default item
does not, and a bound directory still runs as its own account.

## Keychain preflight outside the login session (2026-12-11)

On one Mac with a kae build at `dd8f5232` (v0.25.0-2395-gdd8f5232, installed by `mise run install`),
the operator ran the [launch preflight](CLI.md#kae-run-semantics) from two terminals.
In a shell that mosh-server started directly, outside the terminal server,
`security show-keychain-info` returned exit 36 and `kae run claude main`
stopped without starting Claude. In a pane of a terminal server started from a
desktop terminal and reached over the same mosh connection, the check returned
exit 0 and the same command started Claude, although `launchctl managername`
reported `Background` there. The Keychain answer, not the session manager
name, decided the result. The statusline warning did not appear in that
Claude, because the operator's custom statusline script called
`kae statusline claude` only when rate limits were present and discarded its
output. Run by hand while the plaintext file existed, the command printed its
plaintext warning.

## Quota watch tick under a shared Claude lease (2026-12-14)

On one Mac, `kae run claude main` held `main`'s shared lease at 12:43 JST. A
periodic `kae quota watch` tick then updated the usage-cache entry for
`claude`/`main`: `response_at` advanced and `claude_capture_verified` was true.
The entry was not a replay of the earlier reading. Whether the saved-credential
request or the managed-store SDK read produced it was not determined. This
observation backs the
[2026-12-14 approval](ROADMAP.md#approval--live-claude-quota-under-a-shared-lease-2026-12-14)
and does not establish the hardening checks listed in
[ROADMAP.md](ROADMAP.md) § Managed Claude sessions left open.

## Claude conversation account binding (2026-12-14)

Claude Code 2.1.346 on macOS, observed with a build of `e50d544b`. Accounts are
`main` and `main2` (one organization) and `side` (another organization).

- At 15:38 JST a global switch from `main2` to `main` left an open
  conversation running. Its next send stopped at the account choice, and the
  pair, same organization, offered a fourth choice, "Continue, and don't ask
  again" for the move. This was an ordinary launch in the real home, at send
  time.
- Between 16:06 and 16:11 JST, `kae run claude main` (shared-config) created a
  conversation. Its transcript held three `session-owner` lines with the keys
  `accountUuid`, `organizationUuid`, `sessionId`, `type` and `via`.
  `kae run --resume <id> claude side` then stopped at startup, before any
  request, with `This session belongs to another account`. The "Started as"
  line named no account because `side`'s store had no record of `main`. The
  choices were exit, change login and copy the conversation to `side` and
  continue. The persistent approval was not offered in this shared-config
  resume at startup across organizations.
- At 16:05 the real home held one `approvedAccountMoves` entry; the `main`
  store and the `side` store held none. The real-home entry is for a pair
  across organizations that does not include the account then signed in; who
  wrote it and when was not observed. What separates the observation that
  offered no approval from this entry is not settled: the two differ in
  launch route, in when the stop happened and in the pair.

The open questions are owned by
[ROADMAP.md](ROADMAP.md) § Current work order. The first observation backs the
[2026-12-14 approval](ROADMAP.md#approval--claude-conversation-account-binding-2026-12-14)
for reading approvals. It establishes no writing by kae, no switch-time check and no
resume check.

Later the same day (Claude Code 2.1.346, build 480223d1), `kae approve claude`
wrote both directions between `main` and `main2`, which share one
organization; neither key was present before the write, and the rest of the
real-home `.claude.json` decoded the same before and after. A conversation opened under `main2` in a trial directory
answered one turn. After `kae use claude main` the same open conversation sent
its next turn without the account choice, and the statusline showed `main`'s
quota; `kae sessions claude` reported it processed under the new login. After
`kae use claude main2` it sent again without the choice. That move returned to the account
the conversation started as, so it does not show that the opposite approval took
effect. Its `session-owner` lines still named the starting account afterwards. A pair across
organizations was not tried.

On 2026-12-16 a global switch from `main` to `side`, across organizations and
without an approval of that move, left a running conversation stopped 12
seconds later with "This session belongs to another account, so nothing was
sent. Send a message to choose which account". Another conversation with the same
owner kept running without the choice; why is not known. A missing approval
therefore shows that a conversation may stop, not that it will.

## Codex direct sessions across a shared switch (2026-12-16)

After a shared Codex switch from `main` to `side` on macOS, the rollout of a
`codex --no-daemon` terminal that was already running, and of a subagent it
started later, kept reporting `main`'s rate limits. A `codex --no-daemon`
started after the switch reported `side`'s.

A `codex` started normally (codex-cli 0.177.3, `daemon_auto_start` on) went
through the managed daemon, 0.166.0 at first. Across `side` to `main` and back,
each next turn of the same conversation reported the plan and usage of the
account the switch had selected, and kae reported the daemon `restarted`.
`kae sessions codex` afterwards gave the adoption as `unknown` with
`probe_failed`; the cause is not established.

On the same machine a build of this count found six terminals staying and one
with its own login, a `kae run codex`, among seven codex processes with a
terminal. It ran the count alone, not a switch. One more terminal, connected to
a managed daemon 0.178.0, held neither a writer lock nor a rollout.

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
applied is live. This is not hypothetical caution. It is the lesson of the v0.8.0
gate, which broke the maintainer's real login by applying a snapshot captured days
earlier and needed `claude /login` to recover.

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
despite an intact token). A past acceptance pass that skipped the fresh-process
check missed exactly this class of bug.

Confirmed 2026-09-05 on the v0.18.0 candidate at `31e3594`, with Claude Code
2.1.260 and two freshly captured accounts. Both switch directions preserved every
byte outside the `oauthAccount` value, including the trailing-newline state. After
each switch a fresh prompt authenticated and the identity cache matched the official
profile endpoint; rollback returned to `side`. The run then applied `main` again,
where a fresh prompt and profile comparison passed.

Reconfirmed 2026-09-05 on the installed v0.18.1 candidate at `b5e5815`, with
Claude Code 2.1.260 and two freshly captured accounts. A stale `side` snapshot first
failed the required fresh-process check, so the account was logged in through the
official flow and immediately recaptured before the measured run. `side` → `main` →
`side`, rollback to `main`, and the final apply of `side` each authenticated in a
fresh prompt and matched the official profile endpoint. Every transition preserved
every byte outside the `oauthAccount` value; the final active account was `side`.

Reconfirmed 2026-09-06 (JST) on the v0.18.2 implementation candidate at
`67b6ff2`, tested from `3269b67` with the same executable code, with Claude Code
2.1.261 and two freshly captured accounts. `main` → `side` → `main` and an
explicit rollback to `side` each authenticated in a fresh process and matched the
identity cache against the official profile endpoint. Every kae mutation preserved
every byte outside `/oauthAccount`; the accounts had distinct identities.

Reconfirmed 2026-09-06 on the v0.18.3 executable candidate at `64c4ec3`,
with Claude Code 2.1.261 after the operator stopped the active `side` session.
`side` → `main` → `side` → `main`, then an explicit rollback to `side`, each
passed a fresh-process prompt and profile/cache identity comparison. The measured
global switches and rollback preserved every byte outside `/oauthAccount`.
Captures were updated after fresh authentication rather than rejecting a stored
access token before the CLI could refresh it.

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

Confirmed 2026-09-05 on the v0.18.0 candidate at `4d78206` with the one
available account: a same-account apply changed only `/lastLoggedInUser`, preserved
the leading comments and all values outside that pointer, and did not rewrite the
per-account keychain item. A fresh non-interactive prompt returned a reply. The
optional two-account switch remains unmeasured.

Reconfirmed 2026-09-05 on the installed v0.18.0 candidate at `9360bed`, after the
JSON/JSONC pointer rewrite at `31e3594`. A freshly captured same-account apply
changed only the representation of `/lastLoggedInUser`; every byte outside that
pointer and the leading comments remained unchanged. The keychain item's attributes
were unchanged, a fresh non-interactive prompt returned the requested reply, and
rollback preserved the comments and restored the same pointer value. The optional
two-account switch remains unmeasured.

Reconfirmed 2026-09-05 on the installed v0.18.1 candidate at `b5e5815`, with the
one available Copilot account. Capture, apply, fresh non-interactive prompt and
rollback passed; the leading JSONC comments and every value outside
`/lastLoggedInUser` survived, and the per-account keychain item was not rewritten.
The optional two-account switch remains unmeasured.

Reconfirmed 2026-09-06 (JST) on the v0.18.2 implementation candidate at
`67b6ff2`, tested from `3269b67` with the same executable code, with Copilot
1.0.83 and one account captured immediately before the run. Same-account apply and
explicit rollback preserved every byte outside `/lastLoggedInUser`, including the
leading JSONC comments, and the addressed keychain item's attributes were unchanged.
A fresh non-interactive prompt returned the requested reply with no tools enabled.
The optional two-account switch remains unmeasured.

Reconfirmed 2026-09-06 on the v0.18.3 executable candidate at `64c4ec3`,
with Copilot 1.0.83 and one freshly captured account. Same-account apply, a fresh
prompt with no tools enabled, and explicit rollback passed. Bytes outside
`/lastLoggedInUser`, leading JSONC comments and keychain item attributes were
unchanged. The optional two-account Copilot switch remains unmeasured.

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

Confirmed 2026-09-06 on the v0.18.3 candidate at `64c4ec3` with
`mise run naming-agreement`: the production writer and Claude 2.1.261 read
addresses matched for the default, explicit config, trailing slash, decomposed
Unicode, separate credential directory, relative directory and invalid-USER cases.
The task's refusal/mismatch controls passed first; no plaintext credential fallback
was observed. This is the harness's adapter/artifact observation, not a fresh
real-account authentication or a generated-fragment wiring result.

Confirmed 2026-09-04 on the v0.18.0 candidate at `495141f`, with Claude Code
2.1.246: the production-equivalent two-variable path matched the independently
derived service and left no plaintext credential file. The run used a temp file
backend and a `security` shim; it did not test a real account, payload round-trip or
keychain ACL. The same run against a pre-fix build writes no keychain item at all and
reads only the unsuffixed shared one, which is the original defect.

This is a naming-agreement check. That the payload itself round-trips is the
separate verbatim/ACL assumption in [VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions, and it needs the real keychain and a real
account — so the release run includes the two-account pin: re-bind in a pinned
directory, then launch claude there and confirm it reports the account kae bound.

Confirmed 2026-09-05 on the v0.18.0 candidate at `4d78206` with two real accounts.
A scratch directory was bound to `side`, then rebound to `main`; a fresh Claude
process authenticated as the bound account after each operation, and neither
isolated store contained a plaintext `.credentials.json`. `kae unpin --purge`
removed the binding and isolated credential, while the global `main` login remained
authenticated.

Reconfirmed 2026-09-05 on the installed v0.18.1 candidate at `b5e5815`. The
login-free security shim produced the same independently derived service name for
kae and Claude. In a separate real-keychain scratch directory, `side` was bound and
then rebound to `main`; each fresh Claude process authenticated and its cache matched
the official profile endpoint, neither store contained plaintext credentials, and
`kae unpin --purge` removed the isolated credential. The global `side` login remained
authenticated and active afterwards.

The login-free naming procedure passed 2026-09-05 on the v0.18.2 candidate at
`67b6ff2`, with Claude Code 2.1.260. In a temporary HOME with a file secret backend
and simulated `security` commands, kae's write and a fresh Claude process's read
matched the independently computed credential-directory service name. Both
generated Claude variables were supplied, and neither directory contained a
plaintext credential file before or after Claude ran. The shim handled the
interactive stdin form of `security` as well as its ordinary argument form;
refusing that write in an earlier fixture caused Claude to fall back to plaintext.
Claude exited 1 with the synthetic credential. This result establishes naming
agreement only; the real-account run below supplies the authentication evidence.

Reconfirmed 2026-09-06 (JST) on the v0.18.2 implementation candidate at
`67b6ff2`, tested from `3269b67` with the same executable code, with Claude Code
2.1.261. A separate scratch inventory captured both live accounts through
`kae add --no-login`. Binding `side` and rebinding `main` each authenticated in a
fresh process using both generated Claude environment variables; the cache matched
the official profile endpoint and neither store contained plaintext credentials.
Purging the `main` binding removed its keychain item. The earlier `side` item
remained, so it was rebound and purged separately; its subsequent lookup returned
exit 44. The resulting account captures were returned through normal CLI operations,
with global `side` active and authenticated.

Reconfirmed 2026-09-06 on the v0.18.3 executable candidate at `64c4ec3`,
with Claude Code 2.1.261 and a temporary file-backend inventory. An isolated
`side` binding and its rebind to `main` each authenticated in a fresh process using
both generated environment variables; profile/cache identities matched and no
plaintext credential file was observed in either bound store. Purge removed the
`main` keychain item. Cleanup recreated a profile binding for the retained `side`
item and purged it too; both removed-item lookups returned exit 44. The latest
accounts were captured back through normal CLI operations, global `side` was
authenticated, and the temporary file-backend inventory was removed. A cleanup
attempt to use the one-tool rebind form after purge was refused because the
fragment was already gone; the profile form recreated the binding as required.

## Optional account-combination checks

These checks are optional for v0.18.0 and for future releases. They are retained as
repeatable coverage for an operator who has the required accounts; an incomplete or
unrun checklist does not block a release. Each check's result paragraph owns what
has and has not been measured.

For the v0.18.1 candidate at `b5e5815`, the Copilot two-account switch, Codex
two-account keyring round-trip, Cursor two-account/API-key directions, and Codex
per-directory keyring check were not run. Their existing partial results below remain
the available evidence. The last check is optional only as release evidence: Codex
per-directory keyring support remains fail-closed and is not enabled.

One boundary is not relaxed: the codex per-directory check is optional for a
release, but it remains the mandatory evidence for enabling that capability. Codex
stays in `bindableNotYetDeclared`, so kae warns and writes nothing to a bound
directory's keychain store, until the check passes.

**Copilot two-account pointer selection** (all platforms, two live accounts).
Repeat the Copilot procedure above for both accounts and verify a fresh prompt after
each switch. Only `/lastLoggedInUser` may change; the per-account keychain items and
all other config values remain untouched.

**Codex keyring two-account round-trip** (macOS, real `Codex Auth` keychain).
Set `cli_auth_credentials_store = "keyring"` in `~/.codex/config.toml`, then:

- [ ] `kae add codex` (no name) on a live keyring login captures under the
      detected account (the `id_token` email / `account_id`), and `account.toml`
      holds no payload — nor a keychain account, which it deliberately no longer
      records (v0.16.0; [DATA-MODEL.md](DATA-MODEL.md)). The derived item account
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
      the login mode). This is the
      regression that shipped through v0.12.0 (a switch deleted the service's item
      by service name alone). The login-free half is covered by
      `TestKeychainCodexHomesCoexist`; this checks the real keychain.
- [ ] The payload read works without a keychain prompt. **Open**: codex writes its
      item through the Rust `keyring` crate (Security.framework directly, not
      `/usr/bin/security`), so whether `security -w` is in the item's ACL
      trusted-application list is unverified — if it prompts, the keyring driver
      needs the prompt documented or an ACL fix.
- [ ] No token value ever appeared in `kae` output, `--json`, or `account.toml`.

Partially measured 2026-09-05 on the v0.18.0 candidate at `4d78206`, using one
account and an isolated temporary `CODEX_HOME` because the normal config is
host-managed. The isolated home used the keyring store, captured without payload in
`account.toml`, authenticated in a fresh `codex login status`, and held no plaintext
`auth.json`. The normal home remained authenticated before and after the isolated
home logged out, and that logout removed only the isolated keychain item. This does
not settle the two-account switch, item-attribute stability across accounts, or the
per-directory gate below.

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

Partially measured 2026-09-05 with the one available no-API-key account. On
`4d78206`, a normal apply restored the access and refresh items, kept the API-key
item absent, advanced the refresh item's modification time, and left
`cursor-agent status` authenticated. At `807ea5b`, an incomplete-snapshot preflight
refused with exit 10 before mutation; the snapshot, state, backup count, credential
digests, and keychain modification times all remained unchanged. The account stayed
authenticated after the fixture was restored. A second account and the API-key
removal direction remain unmeasured.

**codex per-directory keyring bind** (macOS, two codex homes; this is the
capability-enablement check that must pass **before** codex is dropped from
`bindableNotYetDeclared` in
`TestKeychainDirBindableMatchesTheItemIdentity`). Everything else is in place: the
account derivation is measured ([VALIDATION.md](VALIDATION.md)
§ Upstream Behaviour Assumptions), the flag now
measures item identity, and the teardown ships. What has never run is the whole
round-trip, and the failure it would hide is kae writing an item under an account
codex does not look up from that directory:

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

### v0.19.0 preservation result

Run on 2026-09-07 (JST) against candidate `1a9b4d6`, using Claude Code
2.1.261 and the macOS Keychain backend. The operator confirmed both Claude
account sessions were stopped. The current `side` credential was recaptured
immediately before creating a temporary isolated binding.

The candidate saved a ready record before starting the installed Claude login
process. Login was deliberately aborted at its initial setup screen: the child
was terminated after Ctrl-C left it running, and kae returned `11`
(`auth_unchanged`). A repeated run reused the same record ID and again returned
`11`. The preserved credential subtree matched the pre-login digest; the whole
preserved payload matched the addressed live keychain item after the abort.
Both restore dry-run and same-copy restore succeeded, and the restored whole
payload matched the preserved digest. No fresh login or token rotation was tested.

List JSON reported one ready record with `identity: unknown`. Deletion dry-run
succeeded; non-interactive deletion without acknowledgment returned `10` and
retained the record. After confirming that the restored live copy matched, explicit
`--yes` deletion removed only the test record and the list became empty.
Secret bytes were neither printed nor added to the repository.

The full commit gate, release-evidence, both saved release smokes, installed
behavior/vulnerability audit, GoReleaser configuration check and naming agreement
passed for this candidate. History pruning, quota, persistence failures and Codex
store resolution retain their isolated synthetic coverage; no live Codex account
was available for this run. These results do not establish current token validity.

After publication on 2026-09-07 (JST), `mise run release-verify -- v0.19.0`
returned `status: success` for the darwin/linux × amd64/arm64 archives,
checksums and attestations. The macOS arm64 binary and isolated installer both
reported `kae v0.19.0`. The installer used verified-asset fixtures; this result
does not exercise its HTTP transport.

### v0.19.1 candidate preservation result

Run on 2026-09-07 (JST) against candidate `e158087`, using Claude Code 2.1.261
and the macOS Keychain backend. Both Claude sessions were confirmed stopped. The
`side` credential was recaptured with `--no-login` immediately before creating a
temporary isolated pin.

The candidate's `relogin` flow preserved the same record across two attempts before
the initial setup. The upstream process was deliberately terminated on both attempts;
kae returned exit `11` (`auth_unchanged`) and the terminated process returned `143`.
The pre-login and preserved raw SHA-256 digests matched, and the preserved and restored
digests matched after restore. Restore dry-run and real restore returned `0`; removal
dry-run returned `0`. Non-interactive removal with stdin closed and without `--yes`
returned `10` and retained the record; explicit `--yes` returned `0` and the list
became empty. `unpin` returned `0`.

This is bounded same-copy preservation evidence. It does not establish a new login or
refresh-token result; Codex was not run live. Secret bytes, private paths and private
identifiers were not recorded.

The final CI/documentation tree passed the full commit gate and both saved release
smokes. Release-evidence, the installed-tool/vulnerability audit, GoReleaser
configuration check and naming agreement passed for the same implementation.
The authentication source remains unchanged from the live candidate above.

After publication on 2026-09-07 (JST), `mise run release-verify -- v0.19.1`
returned `status: success` for the darwin/linux × amd64/arm64 archives,
checksums and attestations. The macOS arm64 binary and isolated installer both
reported `kae v0.19.1`. The installer used verified-asset fixtures, so this
result does not exercise its HTTP transport.

### v0.19.2 profile and metadata assessment

Assessed on 2026-09-07 (JST) for candidate `a91e519` against v0.19.1.
The application changes affect profile configuration decisions and metadata listing;
this is not a maintainer-only release. Review confirmed that the preservation
list returns before backend selection, while restore/removal retain their backend
selection and ID-validation order. Relogin, preservation saving, credential IO,
adapters and dependencies are unchanged in this comparison.

The affected surfaces were checked with isolated fixtures instead of repeating
the unchanged live login/restore sequence recorded for v0.19.1 above. Profile
controls cover concurrent mappings, default protection, refusal, force and dry-run.
The metadata-list control simulates incompatible backend selection, with empty,
incomplete and malformed inventories; it does not simulate a locked macOS keychain.
These results do not establish the health of a current upstream login.

The full commit gate, audit, naming agreement, GoReleaser configuration check,
release-evidence and both saved release smokes passed. The onboarding smoke passed
the registration → profile mapping → first switch sequence with synthetic auth
and a preconfigured file backend; it does not claim a fresh official login or
exercise the default OS backend.

After publication on 2026-09-07 (JST), `mise run release-verify -- v0.19.2`
returned `status: success` for the darwin/linux × amd64/arm64 archives,
checksums and attestations. The macOS arm64 binary and isolated installer both
reported `kae v0.19.2`. The installer used verified-asset fixtures, so this
result does not exercise its HTTP transport.

### v0.20.0 automatic selection and diagnostic-list assessment

Assessed on 2026-09-07–08 (JST) for candidate `5cec709`. Application changes affect
profile target selection, manual global-isolation teardown and metadata-only
listing. They do not change adapter credential addressing or preservation
restore/removal validation. This is an application release; affected live
acceptance is recorded below under the session protections above.

Fixture checks on the candidate's application sources passed: retained isolated
selection without a backup, mixed-profile shared-only backup, restoration after
a mixed apply's state-recording failure, explicit shared teardown even when the
active account matches, lock-busy and missing-store/fragment refusals, quiet and
preview output, parser exclusions, owned-hook migration and separate local/global
binding fragments. The directory fixture observes environment values and fragment
contents; it does not constitute a real interactive mise shell session.

Diagnostic controls passed for readable rows with broken metadata, unreadable
metadata, an unenumerable directory, unexpected symlinks, empty inventories and
invalid TOML. Backend-incompatible fixtures still listed metadata. Diagnostics
kept raw parse errors and private entry names out of JSON and text; mutation controls kept
invalid-config refusal and prevented automatic rollback past a broken backup.
Pending/deleting preservation metadata remains visible and explicitly removable.

The full commit gate, audit, naming agreement, GoReleaser configuration and snapshot
build, release-evidence, and both saved release smokes passed. The additional
[VALIDATION.md](VALIDATION.md) § Automatic selection and diagnostic lists block
passed against the built candidate with synthetic credentials and a file backend.
One parallel run overlapped the smoke selftest's deliberate checkout mutation and
was discarded by the leak guard; its subsequent standalone run passed. These
results do not establish the health of a current upstream login. Live acceptance
and published-asset verification are recorded below.


Live acceptance on 2026-09-08 (JST) used candidate `a9f6619` and Claude Code
2.1.261 after the operator confirmed related sessions were stopped. The current
`side` login authenticated in a fresh process and was immediately recaptured.
`use -i claude side` selected its isolated home; `use --auto -P main` reported
`changed: false`, retained `side` and returned no shared results. Quiet mode
succeeded. The same command inside `mise exec` preserved the global fragment bytes
and backup inventory. A fresh Claude process under mise authenticated successfully.

Explicit `use -s -P side` removed the global fragment and its mise environment
entries even though the active account already matched. A controlled repeat
confirmed byte identity outside `oauthAccount` and equal identity values inside
it; whole-file bytes differed because that permitted member was reformatted.
Fresh-process authentication passed after returning to shared mode. The final
selection is the original shared `side`. Live backup and preservation lists both
reported complete inventories without issues or warnings. Corruption controls
remain fixture-only; no live metadata was deliberately damaged. The hook's
rendering/migration remains covered by fixtures, while this live run exercised
its command under mise rather than an interactive directory-enter event.


After publication on 2026-09-08 (JST), `mise run release-verify -- v0.20.0`
returned `status: success` for the darwin/linux × amd64/arm64 archives,
checksums and attestations. The release workflow passed for tagged revision
`b8376f1`. The macOS arm64 binary and isolated installer both reported
`kae v0.20.0`. The installer used verified-asset fixtures, so this result does
not exercise its HTTP transport.


### v0.20.1 global mise integration assessment

Assessed on 2026-09-08 (JST) for candidate `25a8026`. The changes cover global
mise file ownership, pre-preparation validation, completion migration and shared
teardown. Credential storage/attribution and command selection contracts are
unchanged; this application change received affected live acceptance below.

The full commit gate passed after review fixes and their controls. Audit,
naming agreement, GoReleaser configuration/snapshot, release-evidence and the
saved completion, per-account-store and automatic-selection smokes passed.
Fixtures cover registration ordering, combined-file auto no-op, shared teardown,
account lifecycle refusals and subsequent rename, source symlink/mode retention,
foreign content, marker text inside a string, custom mise directory, state-lock
contention, destination-write failure/source restoration, interrupted migration
resumption, incomplete-journal refusal and previous isolated-header compatibility.

The live global config was symlink-backed and already had a generated zsh
registration. Completion refresh moved that exact block to `conf.d/kagikae.toml`,
retaining every source byte outside the block, its symlink and target permissions.
Repeating refresh left the fragment unchanged. A fresh zsh loaded `_kae` and its
command registration through mise. This machine's `experimental` setting was
false: that hook check enabled `MISE_EXPERIMENTAL=1` for its process only. Normal
shells still need the documented hook prerequisites; no global setting was enabled.

With related sessions confirmed stopped, Claude Code 2.1.261 authenticated in a
fresh process under shared `side`, which was immediately recaptured. `use -i`
retained completion alongside isolated settings. `use --auto -P main` preserved
`side`; completion refresh and auto both retained the combined file byte-for-byte.
A fresh process under mise authenticated. Explicit `use -s -P side` removed only
the isolated settings; completion remained, and fresh-process shared authentication
passed. The final account selection is the original shared `side`.

After publication on 2026-09-08 (JST), `mise run release-verify -- v0.20.1`
returned `status: success` for the darwin/linux × amd64/arm64 archives, checksums
and attestations. The tag points to `3130aae`; its release workflow passed.
The native archive and isolated installer reported `kae v0.20.1`. The installer
used verified-asset fixtures, so its HTTP transport was not exercised.
`mise run install` then installed the candidate locally; `kae version` reported
`kae v0.20.1` and the migrated completion-only fragment remained intact.
