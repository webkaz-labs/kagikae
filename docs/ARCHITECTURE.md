# Architecture

Package layout, layering, and implementation boundaries for `kae`.
The repository follows the shared Go CLI standard, read from the user-level
`go-cli-tooling` skill rather than a copy carried here
([AGENTS.md](../AGENTS.md) says why).

## Package Layout

```text
kagikae/
  main.go                 # dispatch only
  internal/
    cmd/                  # command handlers, report builders, text/JSON output
    adapter/              # Adapter interface + tool adapters
      claude/
      codex/
        codextest/        # App Server replies that fakes in several packages send,
                          #   so the Codex schema test validates the text they send
      agy/
      opencode/
      cursor/
      copilot/
    companion/            # companion-auth lockstep registry (git/gh/cloud CLIs)
      git/ gh/ cloudflare/ kubectl/   # one declarative Spec per companion
      effective/          # kae companion show's reader of mise env, git config and gh's hosts.yml
    artifact/             # artifact primitives: json-pointer / file / keychain
    freshness/            # pure per-tool credential expiry / refresh-token parser
    usagelimit/           # subscription-window shape; adapters parse, cmd chooses
    sessionadoption/      # pure per-conversation adoption decisions; cmd reads evidence and renders
    jwt/                  # JWT claims-segment decode (freshness exp, codex identity)
    keychain/             # security-CLI access to upstream tools' keychain items
                          #   (incl. a per-command read cache, WithReadCache)
    config/               # TOML config parse/validate/defaults + comment-preserving editor
    constants/            # JSON contract vocabulary (status, codes, drivers; enum token types)
    reportschema/         # kae-1.json, the closed JSON Schema of the --json reports (embedded),
                          #   and List/Map, report fields that encode nil as []/{}
    paths/                # XDG resolution for config/data/state/locks
    secret/               # secret backend interface + keychain/libsecret/file
                          #   (incl. a per-command read cache, WithReadCache + Cached)
    patch/                # JSON Pointer get/set + atomic file writes + parse-error redaction
    lock/                 # per-tool advisory file locks
    installation/         # direct binary replacement, receipts, kernel image identity
    integration/          # content and inode rechecks for owned integration files
    backup/               # backup create/list/prune/restore
    preservation/         # original-store credential records, budget and retention
    envprofile/           # env-mode profiles (var names; values in secret backend)
    state/                # state.json load/save
    picker/               # inline filterable chooser (Bubble Tea v2); knows no place types
    textui/               # may kae prompt? (stdin terminal, /dev/tty, TERM, size) and the terminal handle
    l10n/                 # output language selection, Japanese catalog, message rendering
    runner/               # subprocess seam (template standard), and kae's policy over
                          #   extern's proc for the call sites moved onto proc.Runner
    extern/               # bundled copy of dotfiles' extern (proc and its internal packages,
                          #   LICENSE, MANIFEST.json); generated, see VALIDATION § Bundled
                          #   extern tree check
    wsrpc/                # minimal WebSocket-over-UDS JSON-RPC client (stdlib only):
                          #   fixed batches and bounded dependent calls; caller allowlists
    desktopapp/           # darwin desktop-app query/open/quit/relaunch by bundle id through runner
    testutil/runnertest/  # runner fakes: sequential Expect; legacy Fake and Answer until K7
                          #   (checks name, args, Dir, Env subset, stdin; see
                          #   internal/runner/conformance_test.go); Proc
                          #   gives them the proc.Runner face (proc_conformance_test.go);
                          #   SecurityFake and AnswerProc are proc.Runner doubles of the
                          #   security calls
    testutil/l10ntest/    # English pin for TestMain, explicit Japanese for one test
    testutil/wsrpctest/   # fake WebSocket peer on a real Unix socket (wsrpc and the probe)
    testutil/jsonkeys/    # key paths an encoder writes for a Go type (key-set goldens)
    testutil/golden/      # compare test output with a checked-in file; rewrite on request
  tools/devtools/         # common commands, shell entrypoints and libraries; same module
    cmd/                  # docrefs, docscan, distributionverify, completionverify
    commandrun/           # bounded subprocess ownership
    distribution/         # signed distribution and fixture checks
    completioncheck/      # actual shell candidate/lifecycle checks
    docrefs/ glossary/    # reference and explicit glossary parsers
    shell/ portable/      # common shell entrypoints and foreign-project tests
  scripts/
    devtoolspolicy/       # kagikae's real-document checks using common parsers
    releaseverify/        # published artifact verification; stdlib Go command
    packslipverify/        # isolated mise consumer and signed fixture lifecycles
    release-smoke/        # shell fixtures and fixed store assertions for release smoke
    namingagreement/      # login-free production writer/upstream read comparison
                          # Go script packages are outside the released binary
                          #   (.goreleaser.yaml builds `.` only), so the dispatch-only
                          #   rule above is about kae's main.go. Derive the set with
                          #   `grep -rln '^package main$' --include='*.go'` rather
                          #   than counting here
```

## Layering

```text
main -> cmd -> adapter -> artifact -> {patch, secret, runner}
              \-> {config, state, backup, preservation, lock, paths}
```

- `cmd` owns flag parsing, report construction, and output. Nothing below
  `cmd` prints.
- Adapters never import `cmd`. They expose typed results; `cmd` renders them.
- Claude quota reconciliation puts one display candidate on the account's
  `usageView`. Listings and the watch read that candidate. `quota list`
  checks whether a replay can replace the current reading in its report.
  Picks read the primary usage, and the watch retains a forecast only
  against its original observations. See [Claude statusline input](CLI.md#claude-statusline-input).
- `artifact` is the single place that knows how to capture/apply the three
  artifact kinds. Adapters declare *which* artifacts exist for a tool and
  platform; they do not duplicate IO logic.
- The maintainer-only `scripts/releaseverify` and `scripts/packslipverify` commands
  share `tools/devtools/commandrun` for bounded child processes with explicit
  input, environments and working directories. Release verification retains its
  replaceable command seam; these packages are outside the released binary.
  Application subprocesses continue to use `internal/runner` as below.
  On darwin/linux the verifier owns each command's process group, stops remaining
  members before returning, and handles interruption through cancellation so its
  owned temporary parent can be reclaimed. This does not cover a process that
  leaves the group or the verifier receiving SIGKILL. Installer-smoke temporary
  files are placed beneath that parent; the smoke runner's header owns allocation
  and isolation details.
- All subprocess calls (`security`, `secret-tool`, binary detection, the
  `kae open` opener) go through `internal/runner`. Production code never calls
  `exec.Command` directly, except the bundled `internal/extern/proc`. The call
  sites moved onto `proc.Runner` are handed one: the `secret` backends by their
  constructor (`secret.Resolve`, given `Env.Proc` by `cmd`) and `keychain` by the
  `keychain.Keychain{Run}` that `Env.Keychain()` builds from `Env.Proc` (`artifact`'s
  live read and apply take it as a parameter; a nil runner refuses with
  `keychain.ErrNoRunner`). Each builds its request
  with `runner.ProcCommand` and read the `proc.Result` itself, with
  `runner.ProcFailure` naming why a run left no exit to read (its comment lists
  each reading). Production's runner is `runner.ProcLocal`, `proc.Local` under
  the directory and environment rules below; `TestProcRunnerConformance` holds
  `runnertest.Proc`, the test doubles' `proc.Runner` face, to it
  ([ROADMAP.md](ROADMAP.md) § Shared subprocess library (extern) tracks the
  moves). A program
  kae starts and does not read — the opener
  (`open` / `xdg-open`) — goes through `runner.Launch`: stdin and stdout to the
  null device, stderr to kae's, and a wait for the opener process only; a runner
  without `Launch` (a test double) answers through `Run`.
- Every call through a runner seam (`runner.Run`, `Launch`, `RunInteractive`,
  `RunWithEnv`, `LaunchWithEnv`, `QueryWithEnv`, `QueryBounded` and the owned
  and leased stdio entry points) names an absolute working directory, and none
  inherits kae's: a `runner.Request` (or the `dir` argument of the seams still
  positional, docs/ROADMAP.md § Shared subprocess library (extern)) whose `Dir` is
  empty or relative is refused before anything starts, and so is a `proc.Request`
  through `runner.ProcLocal` whose `Dir` is `proc.DirInherit`. A request's `Env`
  is the child's whole environment (`runner.Environ`, which stays kae's policy over
  `proc.FilterEnv`: kae's environment with entries replaced or removed), and the
  child also gets `PWD=Dir`. A command resolves its working directory once, at
  `cmd.Root`'s entry (`runner.ResolveWorkingDir`, the one place that chooses the logical spelling;
  `physicalWd` reads the kernel's when a path must match what a tool wrote), and
  refuses to start when it cannot resolve the directory (`kae unpin` excepted;
  [CLI § Working directory](CLI.md#working-directory)). Programs that read the
  directory — git, mise and the tools a mise shim selects by it, including
  `kae run` children and login flows — get that directory; system tools whose
  directory has no meaning get `runner.SystemDir` (`/`; its comment keeps the
  list); `kae open` runs the opener in the place it opens. The starts outside the
  seams inherit kae's directory: the exec and run-lock guard
  (`runner.ExecInteractive`, which replaces kae itself) and the Codex terminal and
  TUI guards, which run kae again. `TestEveryRunnerCallNamesItsDir` fails on a seam
  call that leaves the directory out or writes it as a literal.
- **Resident-process seams.** The daemon probe dials a Unix socket, which is not a
  subprocess: it goes through `App.dialUnix` (default `net.Dialer.DialContext`) into
  `internal/wsrpc`, and tests serve a fake daemon on a real Unix socket so the
  framing is exercised. Manual Codex session observation reuses the checked-socket
  dial seam with a separate allowlist. The Codex adapter projects typed metadata;
  `cmd` constructs the CLI envelope. `wsrpc.Sequential` owns one connection for
  dependent calls and bounds cumulative received frames; existing fixed-batch
  credential probing remains on `CallEach`. The daemon restart goes through `runner.LaunchWithEnv`
  ([SECURITY.md](SECURITY.md) § Subprocesses says why its stdout is not a pipe),
  which reads stdout from an unlinked temporary file, starts the program in a
  session of its own and, when its context ends first, stops waiting and leaves it
  running rather than killing it (`runner.ErrStillRunning`), and
  doctor's `daemon version` through `runner.QueryWithEnv`, which reads stdout from a
  file rather than a pipe for the same reason; the app's `osascript` goes through
  `runner.Run` and its relaunch through `runner.Launch`.
  Explicit Herdr current-pane observation uses `runner.QueryBounded`: capped
  transient stdout, null stdin/stderr, a caller deadline and bounded pipe cleanup.
  It neither changes the file-backed daemon query nor the restart lifetime seam.
  Waits use `App.Now` and an injected sleeper. [SECURITY.md](SECURITY.md)
  § Resident processes owns the limits on all of them.
- **Completion backend seam** (`cmd/complete.go`): the hidden
  `kae __complete <kind>` reads the live router/config/captured state and prints
  one candidate per line. It is the single source for both completion surfaces —
  kae's own generated shell scripts (`cmd/completion.go`) and the `kae mise init`
  task `complete "<arg>" run="kae __complete …"` directives (`cmd/miseinit.go`) —
  so candidate lists never drift from the real surface. The `flags <command>`
  kind lists a command's flags from the same per-command registrars the parser
  uses (`cmd/flagspec.go`, also called by `parseCommon`); `valued-flags` derives
  which ones consume a value from those same registrations. The shell scripts
  exclude the flag and its value before routing by positional index. Read-only,
  no locks; its line-oriented output is an internal contract, not the JSON contract.
- **Did-you-mean hints** (`cmd/suggest.go`): the unknown-command, unknown-tool,
  and unknown-profile usage errors append a single hand-rolled Levenshtein
  nearest-match suggestion drawn from the same candidate lists the completion
  backend exposes, so suggestions never drift. Suggestion-only — exit codes and
  the JSON contract are unchanged; the noise threshold (best distance `<= 2` and
  `<= len(input)/3 + 1`, ties suppressed) keeps wildly different tokens silent.

## Adapter Interface

```go
type Adapter interface {
    ID() string
    // Detect inspects the live environment: binary, auth presence, driver.
    Detect(ctx context.Context, env Env) (Info, error)
    // Artifacts returns the auth artifact set for this platform/live env.
    Artifacts(ctx context.Context, env Env) ([]artifact.Spec, error)
    // Doctor returns adapter-specific checks beyond Detect.
    Doctor(ctx context.Context, env Env) []Check
}
```

An adapter that refuses its tool as a whole, on a platform or by policy (cursor off
macOS, opencode and agy while their switching is stopped), also implements
`WholeToolRefuser` (`WholeToolUnsupported(env) error`, no IO). Profile-wide
resolvers and rollback ask it to drop the tool with a warning
([CLI.md](CLI.md) § Exit Codes); it is not inferred from an `Artifacts` error,
because that can start a program and also fails for a setting the user can fix
(a codex store, a claude driver), which must keep failing the profile.

`Artifacts` returns the credential **first**, and `Detect` reads `specs[0]` as
that credential — the only positional dependency. Nothing else infers the
credential from order: the per-directory materializer (`writeDirCredential`)
resolves it by name through `credentialArtifactName`, and the identity step beside
it (`writeDirIdentity`) filters on `IdentityOnly`, so an adapter that grows a spec
must not assume anything follows position. A spec may set `IdentityOnly` to mark an artifact that records *who*
is logged in without being part of what authenticates (claude's
`/oauthAccount`). Everything that follows from it is a consequence of not being a
credential: its live presence alone is not a login, a change to it is not an auth
change, its live copy is not authoritative for a recapture, and losing it is safe
— so a snapshot or backup that lacks it (or whose payload is gone) applies it as
absent instead of failing, and the tool rebuilds it. Never set it on a
credential. Whether losing it is survivable is policy, so it lives on the spec
and is never persisted into a snapshot or backup record.

Such a spec also declares `IdentityKeys`: the payload keys that actually name the
account. An identity payload carries volatile bookkeeping the tool rewrites on its
own schedule (claude renews `/oauthAccount.profileFetchedAt` on every profile
refetch), so "is the live identity still the one kae applied?" is answered on
those keys alone — `identityDiffers` in `internal/cmd`. Known readers, **not a closed
set**: `doctor identity_drift` (both frames — the active account's live state, and a
bound directory's own store), both recaptures (`kae use`'s switch-away and
`kae run -s`'s post-child), `kae use`'s target recapture, and the per-directory
harvest's attribution guard. Comparing whole payloads
would make a correct switch look like drift a day later. Credentials keep the strict
byte comparison (`snapshotArtifactDiffers`): one differing bit there is a
different credential.

`Env` carries the resolved home directory, OS, environment lookups, and the
live base paths (honoring `CLAUDE_CONFIG_DIR` / `CODEX_HOME` when already
set, and `CLAUDE_SECURESTORAGE_CONFIG_DIR` for the credential alone).

That last one is why every per-directory resolution takes a **pair** of
directories rather than one (`cmd.bindDirs`: the config dir and the credential
store). `cmd.dirSpecs` overrides both variables when it asks an adapter where a
bound directory's artifacts are — the credential variable **always**, with the
config dir itself when a tool cannot separate the two, because leaving it alone
would let a value inherited from the surrounding bound shell answer for a store it
has nothing to do with. The two halves are a struct and not two string arguments
on purpose: they are swappable at a call site, and getting them backwards is
silent — kae would write the credential under one name while the tool read the
other, with every offline check green.

Capture, apply, verify, backup, and rollback are generic operations in
`internal/account` semantics implemented by `cmd` + `artifact` over the
artifact specs, so every adapter gets locking, backups, dry-run, and
redaction identically.

Adapters may implement optional capability interfaces, type-asserted by `cmd`
(the same pattern as `secret.Enumerator`):

- `Identifier` (`Identity(ctx, env) (string, error)`) reads the live login
  identity so `kae add <tool>` can default the account name and record it in the
  snapshot. A tool without a readable identity (agy) does not implement it, and
  `cmd` falls back to requiring an explicit name.
- `Fresher` (`Freshness(payload) freshness.Info`) reads a credential's expiry and
  refresh-token presence. `cmd.freshnessOf` dispatches to it; a tool with no
  datable credential (copilot pointer, agy blob) omits it and is treated as
  not-datable. `internal/freshness` holds only the shared parsing primitives —
  no per-tool knowledge — so it stays a leaf package (no `adapter` import).

  Six consumers, one deadline, one classifier. `cmd.reloginDeadline` turns an
  `Info` into the instant the credential stops being able to open a session without
  an interactive login; `cmd.credentialStateAt` is the only thing that decides which
  band it is in (`ok` / `expiring` / `stale`). The switch-time warnings,
  `doctor credential_stale`, `doctor credential_expiring`, the
  `kae ls`/`accounts`/`status` freshness column, the active account's live login
  (`kae status` and doctor) and the bound-directory sweep all
  route through it, so none of them can disagree with another about the same
  credential; do not reimplement the band boundary in a caller. `needsRelogin` is the second predicate on the same deadline, for
  the recapture-downgrade guard that needs only the past/not-past half.
  A zero `RefreshExpiresAt` alongside a refresh token means *unknown* and yields no
  deadline at all — so no state, never `ok`; never treat it as "never expires".

  `doctor`'s `credential_superseded` is deliberately **not** a sixth consumer of this
  classifier, and nobody should fold it in. It asks a different question of a
  different field: `expiresAt` *between copies* (`orderable` / `supersedes`), not the
  relogin deadline. That is the whole reason it can see an invalidation the five
  above cannot — `refreshTokenExpiresAt` is exactly what an invalidation does not
  move.
- `ResidentHolder` declares a tool whose resident processes keep the account they
  started with (codex). It connects to nothing, starts nothing and writes nothing;
  its only filesystem access is `ResidentDaemon` resolving `CODEX_HOME`'s symlinks,
  the same canonicalization the keyring store key already does in the adapter.
  `ResidentDaemon(env)` returns the daemon's socket path and its restart and
  status argv and environment, `CredentialAccount(payload)`
  reads an opaque account key from a credential payload (file or keyring alike),
  `CredentialConflict(payload)` answers whether that payload carries one account's
  tokens under another's account record (Consistent, Conflict or Unknown, no id),
  which both recaptures and `kae add`'s capture read through `cmd`'s
  `credentialConflicted` and doctor's `credential_account_conflict` asks directly,
  `ParseDaemonAccount(result)` reads one from the daemon's `account/read` answer,
  telling a daemon that holds no account apart from an answer it cannot read,
  `ParseDaemonStatus(output)` reads whether the status command reports the daemon
  running and at which socket path, `ParseDaemonRestart(output)` reads whether the
  restart command reports a restart and at which socket path, and
  `DesktopApps()` lists the bundle ids of desktop apps that embed the tool (non-empty
  on darwin only). The key is compared and never printed. `cmd` owns the probe, the
  restart and the app handling; [ADAPTERS.md](ADAPTERS.md) § Resident processes owns
  what the codex adapter declares.
- `OtherLoginsHolder` (`HoldsOtherLogins(payload) bool`) declares a tool whose
  credential payload can carry a second saved login beside the one it names (codex's
  `other_sessions`). `cmd` asks it at the storage boundaries, not per command:
  applying a snapshot to the live login (`snapshotValues` for the saved payload,
  `preflightOtherLogins` for the live one it replaces), writing a bound or isolated
  store (`refuseStoreOtherLogins` in `materializeLockedDirCredential`), removing one
  (`removeDirCredential`), the shared-config copy (`checkCodexSharedAuth`), storing a
  snapshot (`persistSnapshot`, which is the capture refusal itself; the recapture
  checks only decline earlier with their own messages) and harvesting into one
  (`fileHarvest`). The payload's contents are never printed.

  `TestEveryCredentialWriteSiteIsClassified` type-checks `internal/cmd` and counts, per
  function, the calls of these seams: `Set` on any `secret.Backend`, `Save` on a
  `preservation.Store`, `patch.WriteFileAtomicRoot` and `WriteFileAtomicNewRoot`,
  `applyLive`, `persistSnapshot`, `writeManagedCodexCredential(At)` and
  `bootstrapCodexSharedAuth`. Each is classified: checked (refuses), restore-excluded
  (puts back a recorded backup or preserved copy), preserved-before-overwrite (a
  relogin or app login copy, which keeps the old document first or replaces only a copy
  kae made), or other (another tool, an identity-only artifact, a file with no login).
  A call outside that list is not found by the test; a new seam belongs in it.
- `OwnerComparer` declares a tool whose credential payload names its own owner
  (claude, codex), so a recapture can be attributed from the credential itself,
  without or beside an identity-only artifact. It is separate
  from `ResidentHolder` because attribution has nothing to do with resident processes.
  `CompareOwner(recorded, live)` answers whether two payloads belong to the same account
  (Same, Different or Unknown, no value); both recaptures read it through `cmd`'s
  `liveOwnerDiffers`. [ADAPTERS.md](ADAPTERS.md) § Recapture attribution owns what
  codex compares and what declines, and § Claude Code what claude compares.

`VerifiedVersion() string` and `VerifiedOn() string` are **not** among them: they
are methods of `Adapter` itself, because kae relies on undocumented *behaviour* of
every tool and a behaviour-only upstream change passes every structure guard, so
every adapter owes both and the compiler is the right place to say so (a new tool
cannot be added without them). `VerifiedVersion()` declares the upstream release
the adapter's behaviour assumptions were last verified against, so `doctor
upstream_version` can warn when the installed tool is a newer major/minor; `""`
means "no usable signal, skip me", only for a version scheme the comparison cannot
read (cursor's date versions), and `TestVerifiedVersionFormat` guards that value.
`VerifiedOn()` is the date those assumptions were last checked, never empty, and it
is `TestVerifiedVersionsMatchTheDocs` that parses it. The assumptions themselves are
listed in [VALIDATION.md](VALIDATION.md) "Upstream Behaviour Assumptions".

See [ADAPTERS.md](ADAPTERS.md).

Adapters return structured refusals (`unsafe_refused`, `unsupported`,
`auth_missing`) instead of writing when the live layout is unrecognized; the
normative allowlists live in [ADAPTERS.md](ADAPTERS.md).

## Switch Mechanisms

One cell of the scope × environment matrix ([PRODUCT.md](PRODUCT.md) § Switching
Surface is the user-facing statement of it) maps to one mechanism: global shared =
in-place credential patch, and for claude the user settings reference to the account's
managed login; global isolated = `CLAUDE_CONFIG_DIR` / `CODEX_HOME` via
a kae-owned global mise fragment; per-dir shared =
symlink-everything-but-credential; per-dir isolated = private config dir with
opt-in shares; per-dir tree = one account-agnostic private config dir with opt-in
shares. All per-dir bindings use kae-owned mise fragments — kae never edits
the user's `mise.toml`. Each clause here is a summary: [ADAPTERS.md](ADAPTERS.md) has
the per-tool switched/preserved contract, [SCOPE-MODEL.md](SCOPE-MODEL.md) §5 the
rationale for the shared mechanism (including what per-dir shared does *not* symlink),
[CONTEXT.md](CONTEXT.md) the vocabulary, and [ROADMAP.md](ROADMAP.md) the ordering.

## Switch Transaction

```text
1. resolve tool/account (or profile -> per-tool accounts)
   kae use, when the live claude account changes: refuse while open conversations
   may stop at Claude's account choice (checkClaudeAccountChoice), before any lock
2. acquire per-tool locks (all requested tools; lock_busy at once, or after the
   bounded wait of § Locking), then read the accounts, the references and state
   again under them
3. detect live state; build artifact specs per tool
   for a manual shared switch that may restart Codex, recheck its daemon and
   turns after transaction validation and immediately before backup
4. create one backup covering all tools about to change
5. recapture: if the currently-active account's live credential diverges from
   its snapshot, rewrite the snapshot first (so a later switch back applies a
   live token); best-effort, never aborts the switch. A refusal (an unattributable,
   unorderable or mixed login) leaves the snapshot and names step 4's backup, which
   holds the declined copy. A claude switch by reference recaptures only while the
   user settings select the global item, and its refusal names no backup: it does
   not overwrite the live store
6. apply artifacts per tool (atomic writes / keychain updates)
7. on any failure: restore the backup for already-applied tools, report
8. update state.json (under the state lock, re-reading the file); prune old
   backups
   from step 6 until state.json is recorded or the backup is restored, SIGINT,
   SIGTERM and SIGHUP do not end kae
9. release locks
10. reconcile resident processes (no lock): restart a managed daemon that holds
    an account other than the one now live and read the restart's report, then
    handle a running desktop app
```

Before building switch plans or creating credential read caches, a manual shared
switch that targets Codex and can restart its daemon waits for observed active
turns to finish ([CLI.md](CLI.md) § kae use Semantics). This includes profiles
that target Codex. The wait holds no switch lock and can refuse the operation
before it writes. The transaction carries forward the observed socket identity
or absence for the bounded recheck in step 3.
A tool that implements `ResidentHolder`
is then probed once without a lock before step 2, so the advance notice reaches
stderr before anything is written. When step 2 waited for a lock, the probe runs once
more under the locks and its plan replaces the first: the process that held the lock can
have changed the live account or restarted the daemon. A notice already given is not
repeated. The keychain cache opens after that probe, so that the backup reads the login
that is live then. Only a run
that may restart the daemon connects to it; `--dry-run`, `--no-restart` and the
hook shape only check that its socket exists ([CLI.md](CLI.md) § kae use
Semantics). `--dry-run` gives the same notice and adds the `planned` outcomes to
its plan; it writes nothing and runs no step 10. Step 10 runs once for the whole
transaction, only for tools that implement the capability, and not at all when
step 7 rolled any tool back. It is outside the locks for the reason
[SECURITY.md](SECURITY.md) § Resident processes gives; [CLI.md](CLI.md)
§ kae use Semantics owns its outcomes. `kae add` (login flow) and `kae rollback`
run the same reconcile after their own locks are released.

The whole switch wraps `ctx` in `keychain.WithReadCache`, so the `security`
reads steps 4–6 make of one tool's keychain service collapse to a single
invocation (the recapture in step 5 adds no extra read or auth prompt); writes
in step 6 invalidate the cache. The cache key is service+account, matching the
specs: every keychain artifact kae ships is identified by both, so a service
holding more than one legitimate item — codex's per-`CODEX_HOME` `Codex Auth` —
is never conflated. The cache opens before the locks, and until they are held
another kae process can replace what it holds, so every switch starts this cache and
the secret-store cache anew under the locks and loads the target accounts, the
managed login references and `state.json` again. A running daemon can
refresh its login at any time, so a switch that makes the final Codex turn check
starts the keychain cache once more after it: the backup and the recapture read the
login the daemon holds then.

`--dry-run` runs steps 1–3 and the resident socket check, and prints the plan from the
artifact specs; it also
annotates a stale switch target (snapshot past `expiresAt` with no refresh
token) with a warning, the same `internal/freshness` predicate `doctor` uses.

Between steps 3 and 4, a claude switch on macOS checks the target account's own credential
store ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § Checking the switch target's
account store): a later login there is harvested into the target's snapshot.
`--dry-run` runs the same check without the harvest. `kae run -s` runs it between
taking its locks and its backup. Neither stops on a later login. Elsewhere neither
checks the store, since both copy the snapshot.

On macOS a claude plan applies by reference ([CLI.md](CLI.md) § kae use Semantics);
elsewhere it copies its snapshot as any other plan does. After
step 2 it takes the target account's relogin and native leases shared, in that order, and
resolves and checks the
selected managed login generation, so a selection change cannot re-render the real-home
reference between the check and the write; a refusal comes before step 4. The switch,
not the shared resolution, then checks who owns the credential, so the restores that
use the same resolution are never stopped by it. Its
artifacts in steps 4 and 6 are the identity artifacts alone, and the backup also
records the user settings reference. Step 6 writes the identity, then the reference
through the writer of [ADAPTERS.md](ADAPTERS.md#user-settings-reference), which takes
its own lock and the state lock. Step 7 and `kae rollback` restore the recorded
reference through the same writer, under the relogin and native leases, both shared, of the
account whose generation it names ([CLI.md](CLI.md) § kae use Semantics). The leases are
released with the tool locks.

`kae use <profile>` / `kae use <tool> <account>` (explicit positional) enters
this transaction directly. Bare `kae use` (no positional, the folded `apply`)
prepends a lock-free belief check — state.json against the resolved profile
mapping — and enters the transaction only on divergence; the matching case
returns before step 2 (no locks, no backup).

## Run Transaction (`run -s`, the real-home mode)

`kae run -s` extends the switch transaction around a child process. On macOS a claude
target applies nothing: without the user's own `CLAUDE_CONFIG_DIR` it takes the claude
isolation lifecycle reader before the tool locks and, after them, the account's run
lock and native lease as `kae run claude <account>` does (with that value, only the
native lease, shared), checks the selected managed login as a switch does,
prepares that login's directory as the shared-config launch does and points the
child alone at it (`CLAUDE_CONFIG_DIR`, `--settings` and the child's environment,
with kae's claude entry, made before the locks, first on the child's `PATH` for a
`claude` a descendant starts), backs up only the identity artifacts and recaptures
nothing. Only under the user's own `CLAUDE_CONFIG_DIR`, which the child keeps, does
it write the identity back after the child, when it changed, warning then
([CLI.md](CLI.md) § kae run Semantics). The steps below are those of every other tool,
and of claude elsewhere. Their restore leaves a codex or claude login the child refreshed
for the already active account live ([CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § A restore is
not unconditional).
`kae run claude <account>` defaults to the process-scoped launch described in
[ADAPTERS.md](ADAPTERS.md) § Claude shared-config launch.

```text
lock (held for the entire child run) -> backup (reason "run") -> apply
-> child runs with inherited stdio -> re-resolve each tool's specs
-> recapture refreshed credentials into the account snapshots
-> restore the backup -> prune -> unlock
```

From the backup to the end of the restore `runner.SignalHold` (which a switch and a
rollback use around their writes) keeps SIGINT, SIGTERM,
SIGHUP and a write to a closed output from ending kae, when the run has something to
put back. `runner.RunInteractive` passes on to the child what the terminal did not
send it, or does not start it. The programs kae itself runs in that time (`security`)
get process groups of their own, so a Ctrl-C does not end the one that writes the
login back. What the user sees is in [CLI.md](CLI.md) § kae run Semantics.

The re-resolution step is not bookkeeping: a child can move the credential to the
tool's *other* store (codex under `cli_auth_credentials_store = "auto"` creates its
keychain item and deletes `auth.json` on its first save), and every read or write
made through the specs resolved before the child then lands on a store the tool no
longer reads. The restore that follows reconciles the backup's record with today's
declaration rather than trusting either alone: a payload follows the tool into the
store it now reads, a move between non-interchangeable payload shapes is refused,
and a record with no payload is never redirected — that could only delete a
credential kae has no copy of ([DATA-MODEL.md](DATA-MODEL.md) "backup metadata").
`kae add` (the login flow) runs the same child-then-re-resolve sequence, under the same
`runner.SignalHold` from the login to the record of the captured account or the end of the
restore ([CLI.md](CLI.md) § kae add Semantics).

state.json is untouched: the temporary switch is invisible to the bare `kae`
status summary. `run -i` (the per-account global isolated home, shared with
`kae use -i`) never mutates live state and takes no live-store tool lock; it
holds a shared isolation-lifecycle lock so account rename cannot retire its
path during the child. `run --env` (env-profile vars) takes no lock. Both only
build child environment entries (`internal/cmd/run.go`). Interactive children run through the
`runner.RunInteractive` seam.

## Atomicity And Guards

- JSON pointer patches read the full document, modify only the allowlisted
  pointer, and write via temp-file + `rename` in the same directory. Writes
  always enforce `0600` on credential files, even when the previous file had
  looser permissions.
- Every failure path of an atomic write removes its temp file. A killed process
  (SIGKILL, unhandled SIGTERM) skips temp cleanup, so `internal/patch` sweeps
  after each successful atomic write, in the written file's directory, regular
  files whose mtime is over one hour old and whose name is `.<leaf>.tmp-*`
  (the written leaf's path-form temps; both forms) or, for a held-directory
  write, any `.kae-secret-*`. The age guard keeps a slow live writer's file;
  errors are ignored. A stale temp is removed only when kae next atomically
  writes a matching file in that directory. Path-form temps of leaves never written again
  (per-id backup and preservation JSON, per-session
  `claude-keychain-access-<hash>.json`) remain; there is no doctor or
  one-shot sweep.
- Keychain items are captured and restored **verbatim**: the item's bytes
  are stored as-is and written back unchanged through `security -U`; the
  pointer is only a structure guard. Never re-serialize the payload: Claude Code
  rejects a pretty-printed or key-sorted payload even when it is semantically
  identical, reporting "not logged in" ([ADAPTERS.md](ADAPTERS.md) § Credential
  storage resolution). The write must go through the `security` CLI (not the Security.framework
  API directly): `/usr/bin/security` is in the item's ACL trusted-app list,
  so the owning tool can still read the item without a keychain prompt.
- Structure guards refuse (exit 10) rather than "best effort" write.
- `cmd` writes a live credential artifact only through `App.applyLive`, and runs a child
  that writes it only through `App.runLoginWriter`. Both record when the login of the user's
  own Codex home changed ([DATA-MODEL.md](DATA-MODEL.md) § Codex login change), and tests
  scan the package for a call that goes around them.

## Credential preservation

`internal/preservation` owns record persistence, exact-copy deduplication, logical
payload accounting and history retention. `cmd` owns adapter resolution and verifies
the original binding before relogin or explicit restore. Payloads use `secret.Backend`;
restoration uses the current matching artifact spec, never global backup restoration.
[CLI.md](CLI.md) § kae preservation Semantics owns admission and refusal behavior.

## Locking

Private Claude plugin installation takes the pin lock, then the config
lock after releasing any credential leases. It rereads the selection before
writing. Both automatic and explicit installation require the original mode, plugin and
revision to still match. Policy saves take only the config lock and check
the expected revision there when supplied.

Completion file installation, refresh and uninstall share `completion.lock`.
Project task generation and removal share the directory's pin lock. Global
uninstall takes isolation lifecycle → tool → state locks and uses the existing
state/fragment transition with a removal regenerator. It does not acquire a tool
lock from inside a pin lock.

Direct installation and final executable removal share an atomic-mkdir lock,
`.<binary-name>.kae-install-lock` beside the destination. This protocol is also
used by the legacy POSIX-shell installer, which cannot assume a `flock` command
on macOS. A killed writer leaves the directory for explicit inspection and
recovery; retry does not steal it based on a PID. Keep this lock protocol in sync
with `scripts/install.sh`. The
[VALIDATION.md](VALIDATION.md) § Installer compatibility smoke runs the real shell
installer while Go holds the lock and probes Go acquisition while the shell holds it.

The `preservation` lock serializes inventory, payload admission, retention and
explicit deletion. Bound operations take their pin lock before this lock.
Bound Claude relogin and restore for an account-keyed credential store take
the exclusive Claude account lease between the pin and preservation locks. Codex
`shared-config` operations take the isolation lifecycle reader and the account's
exclusive shared-run credential lease first. Restore holds the preservation lock
through selected-record load, current-copy preservation and the live write.
The command rechecks the relevant mapping and destination before mutation. See
[SECURITY.md](SECURITY.md) § Concurrency for the upstream writer boundaries.

The move of a plaintext Claude credential, at a launch or a quota watch tick,
try-locks a lock named
from that path and skips the file while the lock is busy. Under it the move reads
state, then takes the preservation lock to save the copy, then the state lock to
record a file it left in place; it never holds two of those at once. Restore of
such a record takes the same path lock, then the exclusive Claude account lease
of an account store, then the preservation lock, and inside it the state lock to
record the restore. Reading, setting and clearing that record, and forgetting
the path of an absent file, all happen under the path lock, so a move never
decides on a record a restore is about to change.

Claude account-store purge takes the pin lock, the isolation lifecycle writer,
then the exclusive account lease before reading or removing the credential.

Advisory `flock`-based locks per tool under the runtime dir. Lock acquisition
is non-blocking; a busy lock fails with `lock_busy` (exit 4) instead of
queueing.

Three commands that a person types retry for a bounded time instead: shared
`kae use` without `--auto`, `kae rollback` and `kae run -s` (`App.waitForLocks`).
They try the tool locks, and `run -s` the lifecycle reader before them, in the same
order for five seconds in all, and each state lock for two. What they read before the
locks may be stale by then, so they read it again under them (§ Switch Transaction).
A bare rollback whose newest backup changed during the wait stops, because the
undo target is no longer the one the user saw. What a switch and a rollback read again
includes the managed daemon's account, and while they wait for it under the tool locks
([SECURITY.md](SECURITY.md) § Resident processes) another kae command can end in
`lock_busy`. `run -s` waits only before its
backup, where an interrupt still ends it. A switch and a rollback also wait for the
state lock when they record the result, for those two seconds at most: they have
written the logins by then, so an interrupt does not end that wait. The hook
(`kae use --auto`) and the status line do not wait.

Some other paths retry one lock of their own for a bounded time. `kae resume codex` tries
the lock of the Codex index home for five seconds. A Claude launch that can run beside
another one of the account tries the account's shared-run lease for five seconds; a bind, a
re-login and a launch that needs the lease alone fail at once.
Placing the copy of the user settings retries its lock for a shorter time (`retryWhile`). A Codex
on a login copy tries its clients lock for two seconds and its setup lock for 15
(`runCodexOnCopy`). A save of a Claude login tries the snapshot lock of its account for two
seconds (`acquireSnapshotLock`). Every wait has a limit and keeps the
lock order, so two of them cannot deadlock. The holder of the state lock never
waits for `claude-user-settings`, whose writers take the state lock inside it.

A switch and a `run -s` take the state lock once before their backup, so a state lock
that stays busy stops them before anything is written.

The resolved configuration file has an adjacent lock,
`config.toml.lock` by default. CLI and app processes that share the config use
the same lock even when their runtime directories differ. Account removal,
rename, identity edits and Chrome profile changes take the tool lock first,
then the config lock.
Profile edits decide profile existence, last-mapping removal and default protection
from the current config read under that lock. Dry-run reads current config without
creating a lock or writing it. The adjacent usage cache lock covers only the
read and merge at commit. Quota requests run outside it. See [DATA-MODEL.md](DATA-MODEL.md)
§ State.

The automatic worker holds the `relogin-watch` renewal lease for its
lifetime. The foreground watch holds `relogin-watch-report` for its lifetime
and takes the renewal lease per pass. For Codex, the renewal lease is outside
the prepared-login lock, credential routing and Codex tool lock. The
prepared-login lock lives in the canonical data directory so callers sharing
the same pending approval serialize even with different runtime directories.
The retry record lock lives next to the record in the state directory and is taken
inside the Codex tool lock. It serializes updates across runtime directories
through durable publication. Eligibility and foreground reporting may read
the atomic record without the retry lock.
The automatic jobs' check records share `relogin-automatic-checks` next to
them in the state directory. A worker takes it after a pass has released its
other locks, or before any lock when it records a stale binding; status reads
the atomic record without it.

A per-tool reader/writer lock named `isolation-<tool>` guards account-keyed
global-isolation paths. `run -i` takes the shared side before materializing the
home and holds it for the child lifetime, so multiple isolated children may run
together. `use -i` takes the exclusive side for materialize → `state.synced` →
fragment generation, and account removal and rename take it before the tool and
config locks. Thus neither account mutation can retire an old path while a child
can still refresh it, and `use -i` cannot recreate the old-name binding between
their preflight and commit. `--force` on removal changes only its active-account
guard and never skips this lock. The global acquisition order is isolation
lifecycle → tool → config → state; commands that do not need an outer lock skip
it without reversing the order.

The app home of a codex account (`kae app`) has a lock of its own, `codex-app-<account>`.
`kae app open` and `kae app rm` hold it for the whole command, the start of the app
included, and take no tool lock, so they do not wait for a Codex renewal. The login
watch takes it inside the renewal lease and skips the app when it is busy. Account removal and
rename take it after the tool and config locks, and rename takes both names' locks in
name order. Codex's own login locks come inside it. `kae app open codex` without an
account holds `codex-app`, so two of them cannot both start a shared app. `kae use` and the other
commands that quit and relaunch the shared app only look at the per-account locks: a held one
counts as a running app, because an app writes its own lock some time after it was started.
They neither wait for such a lock nor keep it.

`codex-index` is held from before kae notes conversations until they have moved to the shared Codex
history, so that no other kae finds a note without its file, and while Codex enters them. It is
taken last, inside the app's or the launch's lock. A launch that moves the account's shared-config
home (`placeCodexRunHome`) holds the exclusive side of `codex-run-clients-<account>` meanwhile.
While another kae holds it, a home keeps its conversations until its next launch. A Codex can add
one to the shared home meanwhile, so a file gets its name there only where none has it.

A Codex on a login copy ([CLI.md](CLI.md) § A second Codex on one account) holds the shared
side of the lifecycle lock and of `codex-run-clients-<account>` until it exits, and takes
neither the tool lock nor the account's shared-config lease. The launcher holds
`codex-run-setup-<account>` inside them while it prepares the home. It creates the directories
that the account's shared-config home lacks without that lease, and removes or replaces nothing
of the Codex that holds it. The login watch replaces the copy only while the clients lock is
held, and takes the setup lock inside the renewal lease, skipping the account when it is busy.

Claude `run -i`, `--shared-config` and a claude `run -s` in the managed login's
directory take the same per-account credential lease after the lifecycle reader.
Preparation requires the exclusive side.
A launcher can hold the shared side after read-only validation under that lock.
The detached process-exit guard retains the lifecycle and credential locks until
the child exits. If the host cannot watch process exit, ordinary launches retain
the locks while the launcher waits. See [ADAPTERS.md](ADAPTERS.md) § Global isolated home
(`kae use -i` / `kae run -i`) for the isolated reuse conditions.

Claude shared-config adds a per-account flock at
`<canonical data directory>/claude-native-<account>.lock`. Its location is
independent of runtime and state roots and stays fixed across generation
changes. Each operation resolves the configured data directory before
taking the lease and checks the opened directory identity when acquiring
the lease and selecting or creating a generation.
Shared-config launches take it after the existing runtime lease
and carry both into the launch guard. Preparation requires both exclusive
sides. Parallel launches revalidate the selection after any downgrade.
`kae run -i --managed-login` takes the native lease after the lifecycle reader
and runtime lease, shared unless the macOS explicit file driver keeps launches
exclusive, and carries all three into the launch guard. Its preparation writes
only the isolated home and needs only the exclusive runtime lease.
A relogin of the managed login takes the runtime account lease, an exclusive
`claude-relogin-<account>.lock` in the same directory, and the native lease in
that order, and holds them from before the browser approval until it has
re-rendered the bindings. A person's relogin holds the runtime and native leases
shared, so it runs beside open conversations: it writes a new generation,
and theirs keeps its login, or it writes the signed-out item that no conversation can
use. The scheduled browser renewal, which nobody watches, holds both exclusively; when
they are busy and the selected login is signed out, it shares them as a person's relogin does. The relogin lease keeps two relogins apart across runtime
roots, and keeps the writers of references away. Renewal
takes the lifecycle reader, Claude tool lock, and the shared runtime account
and native leases in that order. The detached exchange guard inherits
all four descriptors. Preview opens existing lock files without creating them.
A managed-store quota read takes the shared native lease and an
exclusive `claude-store-quota-<account>.lock` in the same directory, through the
same canonical-directory checks. The fixed prefixes keep the three kinds apart for
every account name. Its detached worker accepts the request through a pipe and
checks the required lock modes on the inherited descriptors before starting
the client. It marks them close-on-exec, keeps its copies until it exits, and
runs the client in a private directory it creates and removes itself.

Inside a shared-config or managed launch's account leases, kae may take two
more locks, both without waiting on the account: a try of the global
`claude-user-settings` lock to render a lagging copy of the user settings (busy
leaves the copy) or, retried for up to one second, to place a missing one, and
Claude Code's own `.claude.json.lock` directory beside the private configuration,
retried for up to one second, to add inherited settings and notice
acknowledgements ([ADAPTERS.md](ADAPTERS.md#claude-shared-config-launch)). The
user settings writers take `claude-user-settings` without an account lease, so
the order cannot cross.

Bindings that use the [managed login source](ADAPTERS.md#managed-login-source)
move under the relogin lease. A relogin re-renders them after publication,
still holding that lease exclusively. It then tries
each bound directory's pin lock and takes the state lock inside it. The global
binding goes through the synced state seam. Whoever writes a reference to the
selected generation (adoption, a re-pin, the user settings reference and its
restore) takes the relogin lease shared, then the native lease shared, and holds
both from resolving the generation until the reference and its record are written;
the native lease alone would let a relogin move the selection in between and
leave the reference on the generation it replaced. A `kae run -s` child only uses
the generation, so it takes the native lease alone and keeps no relogin waiting.
Adopting the source takes the pin
lock, held by the caller, then those two leases, then the state lock.
The two orders cross at the pin lock and the relogin lease. Every acquisition
there is a try: a busy lease refuses the adoption with `lock_busy`, and
a busy pin lock leaves that binding on its earlier generation. Neither side
waits, so the crossing cannot deadlock. A kae older than the relogin lease does not
take it: its `pin` or `use` in the seconds a relogin publishes can leave a
reference on the earlier generation, which `kae doctor` reports and the next
relogin, pin or use corrects.

A launch that joins the leases shared can meet a relogin too. Each launch
reads the selection once more after its other checks and stops with `lock_busy` when it
moved, so it neither starts on the replaced login nor reports that login's state.

What `kae pin` of a Claude account locks depends on what it writes. Inside the pin lock it takes,
in this order and before the state lock:

- for a bind that writes the account's credential store, the account's shared-run lease
  exclusively. The bind decides again under it whether the account has a managed login, because a
  re-login holds that lease shared while it selects one;
- for a bind to the managed login that harvests a store of the directory into that account, the
  shared-run lease shared, which keeps out a re-login into the store: it writes the login before the
  identity cache that says whose it is. Under the explicit macOS file driver every bind to the
  managed login takes it exclusively instead;
- for a bind that writes the account's credential store, `credential-claude-<account>` of that
  account;
- for a bind to the managed login, the shared relogin and native leases.

`credential-claude-<account>` is held while kae prepares that store for a bind or a launch:
`kae use -i` and `kae run -i` hold it from the move of the isolated home's own copy to the write of
the store, and a shared-config launch for the write. Not every writer takes it: a re-login into the
store, the restore of a preserved login and the delete of an unused store do not. The saves that a
bind makes from the copies it leaves take the snapshot lock described below instead, whichever
account they belong to.
Every lock in the list is a single try, and a busy one refuses with `lock_busy` before the bind writes
anything, so a bind crosses enrollment the same way. `kae use
-i` that keeps the
global binding on the managed login takes the shared relogin and native leases after
the lifecycle locks and writes the record through the synced seam. Unnamed `kae
relogin` in a directory on the managed login takes no pin lock: it runs the
named enrollment, with its leases in its order. `kae account rename` of a
Claude account takes the old and new names' native leases exclusively, as
tries, after the tool and config locks and holds them until the state commit,
so every holder that resolved either name's login has written its record
first; a busy lease refuses the rename with `lock_busy` before any change.
Shared-config and managed isolated launches, adoption by `kae pin` and `kae
use -i`, enrollment and managed renewal resolve a renamed account's login
place under that account's native lease; renewal resolves it again under the
lease before it uses the login. Display and observation readers (statusline,
doctor, `kae ls`, quota) take no lease and read the place the state records
at that moment.

Automatic use holds lifecycle readers for its profile targets while inspecting
state/fragment consistency under the state lock and applying the shared subset.
It uses the existing switch transaction for that subset; retained tools never
enter the credential plans or backup. The lock order remains lifecycle → tool →
state. An ordinary shared no-op and dry-run perform no lock writes.

A fourth, `pin-<pin-id>`, serializes the commands that bind one directory
(`kae pin`, `kae pin <tool> <account>`, `kae unpin`): they write the credential,
the companion files and the fragment as separate steps, so two at once in the
same directory could interleave into a fragment pointing at a store the other
re-keyed. It is per directory, so binding two directories at once is unaffected.
A bound `kae relogin` holds the pin lock across login so a rebind cannot
replace the chosen store. This flow omits the tool lock so the human wait
does not block tool-wide switching. The global flow takes the pin lock
after target selection, checks that the directory is still unbound, then
holds it while running `kae add`'s active-account login flow. That path
orders pin → tool → state. The named global Claude form also holds the shared
isolation-lifecycle lock before the tool lock, keeping the isolated selection
stable through login. The named directory form holds the shared lifecycle lock
while it rechecks registration and runs the login. No tool-lock holder acquires
a pin lock.
Ordinary binding writes rely on harvest rather than preservation records; what
makes that safe is the **harvest**: the copy in the store can be newer than the
snapshot (the tool refreshes it in place), so before overwriting or deleting one kae
copies a newer usable copy into the account snapshot — which is what keeps
"re-running `kae pin <tool> <account>` reproduces it" true under claude's token
rotation (docs/CLI.md § kae pin).

**Every save of a Claude login into its account's snapshot happens under
`snapshot-claude-<account>`**, whatever other locks the command holds: a harvest under a
per-directory lock, and a capture, a switch's recapture or the end of `kae run -s` under the
tool lock, all reach the same two files.
[CREDENTIAL-RULES.md](CREDENTIAL-RULES.md) § One writer per snapshot owns what a save does under
it and when a copy may go.

The lock is the innermost of all, the state lock included: its holder takes no other lock. Only
`kae account rename` holds two, those of its old and new names, and the tool lock keeps two
renames apart. The account name in it is folded, so names that differ only in case share one lock.
It is held for a few reads and writes, and a save waits two seconds for it at most;
`kae use -i` and `kae run -i`, which can hold the state lock meanwhile, wait two seconds for all
their saves together (`withOneSnapshotWait`). A save that gets no lock keeps its copy, and what the
command does then depends on what it was about to do:

| The save comes before | With the lock still busy |
|---|---|
| the writes of a bind that leaves the copy's store | the bind is refused with `lock_busy`, the binding unchanged |
| the write of the store that holds the copy | the copy itself is written back |
| `kae unpin --purge` of a directory with a copy of its own | the unpin is refused with `lock_busy`, the binding unchanged |
| any other delete (the cleanup after a bind, the move of an isolated home's own copy) | the copy stays, with a warning |
| the restore at the end of `kae run -s` | the login goes into a backup, which the run names |
| the restore of `kae add --restore` | the same, and the command ends with `lock_busy` |
| a switch | the switch warns, names its backup, which holds what it overwrites, and goes on |
| nothing (`kae add`, `kae capture`) | the command stops with `lock_busy`, the login still live |
| the removal of the old name's snapshot by a rename | the rename is done, the old snapshot stays, and the error says what to check before removing it |

Other tools' snapshots have no such lock, because kae does not order their copies.

A snapshot that has gone away is left gone. The save stores the payload and then re-reads
`account.toml` before it stamps `captured_at`, and does not write back the copy it loaded earlier.
Two commands change that file without the snapshot lock: writing the earlier copy back would revert
what `kae account set-identity` recorded, and, as `account.Save` starts with `MkdirAll`, would
**resurrect** an `account.toml` whose payloads `kae account rm` is deleting. Such metadata names
secrets that are not there, the half-state `active_orphan` and `secret_missing` report.

**One file `kae pin` writes falls outside every per-directory lock**, and is meant
to: the ignore rule for the fragment goes in the repository's shared exclude file
(`$GIT_COMMON_DIR/info/exclude` — [CLI.md](CLI.md) § kae pin), which *every
worktree of one repository writes*, while their locks are keyed per directory. It
is therefore an append rather than a locked read-modify-write; the reasoning and
the guarantee are on `ensureGitExcluded`. A lock would be the wrong shape anyway —
it would serialize two independent bindings for a rule that is allowed to fail
outright.

A third lock (name `state`) guards `state.json`, and it is what makes that file
safe to share: the per-tool locks deliberately let `kae use claude <a>` and
`kae use codex <b>` run at the same time, so each could hold a copy of the whole
document loaded before the other saved, and writing that copy back would revert the
other tool's field with nothing reporting it. Every state write therefore goes
through an `App` state seam: normally `mutateState`, with the synced-and-fragment
variant described below. Each takes this lock, **re-reads the file**, applies
the mutation and saves — the re-read is what makes the update lost-free, the
lock is what makes the re-read atomic. Two consequences for callers: the state
lock comes last (isolation lifecycle → tool → config → state), with only the Claude snapshot
lock inside it, and the
ordinary seam holds it only for the read plus the write. The longer-lived exceptions
are the generated-fragment transaction below and account removal's config/state
transaction described here. In every variant,
**a decision about the state must be made
inside the mutation, not from a copy read earlier** — `kae account rm` re-checks
under the lock whether the account it removes is active or globally isolated and
whether the generated fragment matches state, because a switch can have completed
in between. Removal keeps that one state-lock lifetime across its config edit and
state save, so state contention is reported before either file changes rather than
after config alone has been updated. The outer order remains config → state.
`TestStateWritesGoThroughTheSeam` keeps the
seam from being bypassed from the rest of `internal/cmd`, which is as far as it
globs: `state.Save` stays exported, so nothing else stops a direct write that
compiles, passes review and fails only under concurrency. `kae rollback` does not
cover a mistake here — it restores credentials, not this file.

`state.synced` and the generated global fragment are one logical record, so their
update keeps the state lock through both the atomic state save and fragment
regeneration. They cannot be one filesystem transaction, but this prevents a
concurrent operation from saving newer state and then having an older operation
overwrite the fragment after releasing the lock. `use -i` acquires that state lock
before materializing any home or refreshing any snapshot. If fragment regeneration
returns an error after the state save, kae restores the pre-mutation state while the
lock is still held; each individual write is atomic. A process crash between the two
writes remains a filesystem boundary no rollback handler can run across, so this is
not a claim of cross-file atomicity. Account rename therefore verifies the isolated
portion against `renderGlobalFragment(state.synced)` under the state lock, allowing
recognized completion, and refuses an unreadable or mismatched fragment.
The documented `use -s` remedy checks the same invariant and regenerates the fragment
from current state under that lock even when its target has no `synced` entry, closing
the crash state before rename is retried.

## Account lifecycle boundaries

Keep account removal and rename orchestration separate: they differ in lock lifetime
(removal holds the state lock across preflight and updates; rename releases it before
copying and reacquires it), config-absence handling and cleanup retry (compared
2026-09-07). Reconsider common orchestration only when it can reduce the ordering
knowledge in callers while preserving the competing-update and partial-failure
controls.

## Caching

Commands are short-lived. Credential read caches opt in through the context:

- `keychain.WithReadCache(ctx)` coalesces repeated
  `security find-generic-password` reads of the same **upstream** tool service.
  The switch path uses it (§ Switch Transaction); `WriteItem`/`DeleteItem`
  invalidate the cached service. The attribute-only presence probe (`ItemExistsForAccount`, which
  resolves codex's `auto` store) is cached under the same key and invalidation.
  `kae status` and `kae doctor` use it so the active account's live freshness read
  reuses what `Detect` (and in doctor `credential_account_conflict`) already read.
- `secret.WithReadCache(ctx)` + `secret.Cached(be)` coalesce reads of **kae's
  own** secret store. The switch path uses it so each target snapshot payload is
  read once under the locks — the switch-time stale warning and `applySnapshot`
  share it instead of reading twice; what was read before the locks is not reused; `Set`/`Delete` invalidate the key. `kae rollback` uses it
  from its lock-free resident probe through the restore: a backup's payload does
  not change, so the probe's read stays valid under the locks. `kae status`, `kae ls`
  and `kae accounts` share snapshot reads between usage and freshness; `kae status`
  also compares the live login's owner with the same read. The
  canonical Claude listing request reads the saved credential under the tool
  lock before freshness reuses the command cache. A Codex listing GET reads its
  capture under the tool lock in a fresh read context. The `Cached` wrapper omits `Enumerator`, so `doctor`
  orphan detection uses the raw backend.

Bound-directory consumers use an operation-local `boundDirectoryIndex`. It retains
breadcrumb completeness and observes each directory's existence and fragment
lazily, retaining absence and read errors as well as successful reads. Stat and
fragment reads are separate so a reference count can skip a non-directory while
a listing can report its fragment error. Each consumer keeps its own refusal,
skip and reporting policy; global-home and `state.Synced` observations remain
with the consumers that need them.

Create a new index after a binding mutation. It is not an atomic filesystem
snapshot or an `App` cache, and is not shared across a command's separate passes.
`TestBoundDirectoryIndexObservesDirectoryLazily` and
`TestBoundDirectoryIndexRetainsFragmentEvidence` exercise retained evidence and
fresh observations after mutation; `TestBoundDirectoryConsumerPolicies` and
`TestBoundDirectoryGlobalReaderAndReferenceSources` keep the consumer distinctions
visible through the same seam.

Do not memoize the index command-wide: in a single-bound-directory fixture
(2026-09-06) the duplicate reads did not justify longer observation lifetimes and
invalidation across mutations. Reconsider only with a workload that shows material
benefit and keeps fresh observations after writes.

Neither credential cache is ever open **across** a child run (`run -s`, `kae add`'s login
flow), where the child can rotate the live credential behind kae's back and a cached
value would be stale. `run -s` opens the keychain cache once the child has **exited**
and while it still holds the per-tool locks, so its re-resolution, recapture, restore
decision and attribution read one credential and one identity once rather than four
times. `kae rollback` runs no child while either cache is open (its daemon restart and
the ChatGPT app's quit and relaunch follow in `runRollback`, outside both); it opens the keychain
cache only once it holds its locks, so the backup does not reuse what its lock-free
resident probe read. The distinction is the child, not the command.

`status` runs each enabled tool's `Detect` concurrently (one goroutine per
tool, reassembled in canonical `constants.Tools` order, output unchanged), so
the most-run command does not pay the sum of the per-tool live probes; a
per-tool `Detect` failure stays a tool warning, not a fatal error.

`internal/freshness` is a pure parser (no IO, no cache; § Adapter Interface). The "live value vs
stored snapshot" comparison underneath the switch-away recapture
(`valuesDiverge`) and the post-login change check (`loginChangedAuth`) is one
shared helper (`snapshotArtifactDiffers`); each caller keeps its own stored
source and backend-read error policy.

## Known Traps

- Dev and inode identity (`os.SameFile`) is reliable only while the object is
  held open: ext4 gives a freed inode number to the next directory made. Hold
  the handle until removal (`lock.HoldMadeDir`).
- JSON pointer patching validates the whole semantic document before applying a
  local patch that preserves the bytes outside the targeted member. Plain JSON
  is decoded strictly; JSONC is parsed once, then a standardized AST clone is
  decoded with the same strict semantics while the original AST retains comments
  and trailing commas. The byte-preservation tests for plain JSON and JSONC
  protect field order, spacing, comments, trailing commas, and the original
  trailing-newline state; duplicate-member tests keep reads and patches from
  choosing different values.
- Claude applies the `env` of `settings.json` in its configuration directory
  over the process environment. A kae-owned configuration directory that links
  the real `settings.json` while it names `CLAUDE_SECURESTORAGE_CONFIG_DIR`
  runs on that directory, not on the one its fragment or launcher exports. Link
  the file only through `linkBindItem`, which renders a copy without the entry
  ([ADAPTERS.md](ADAPTERS.md#user-settings-reference)).
- `~/.claude.json` can be large and is rewritten by Claude Code itself; always
  re-read immediately before patching inside the lock, never reuse a value
  read earlier in the process. A tree store's `.claude.json` is the same case,
  written by every claude in the bound tree, and its lock is the pin lock. A
  shared-config home's `.claude.json` is written by the account's running
  Claude while a launch under the shared lease adds inherited settings and notice
  acknowledgements, so that write takes Claude Code's own save lock, the `.claude.json.lock`
  directory, and re-reads under it
  ([ADAPTERS.md](ADAPTERS.md#claude-shared-config-launch)).
- macOS `security add-generic-password -U` updates in place but requires the
  same service/account pair. The account is derived from the environment being
  written wherever the spec carries one, rather than read back from the live item;
  `TestKeychainSpecsAreAccountScoped` enforces this for every shipped spec. A rollback
  of a backup whose record predates the account field is the one path that still
  reads the live item, and `internal/artifact/artifact.go` says why.
  [ADAPTERS.md](ADAPTERS.md) § Keyring item contract states the rule in full.
- A path kae writes **inside the user's working tree** (the store links) is
  classified with `os.Lstat` plus `os.Readlink`, never `os.Stat`: a kae link whose
  store was deleted is broken, and `Stat` reports it as absent, so kae would try to
  create a link over a name that already exists and leave the stale one behind.
  Only a symlink whose target is inside the isolation root (`isKaeManagedHome`)
  is kae's to re-aim or remove; everything else there is the user's and is left
  alone with a warning.
- `secret-tool` returns exit code 1 both for "not found" and some errors;
  treat stderr content as the discriminator.
- Codex `auto` credential store resolves to keyring only when the keyring is
  usable; presence of `auth.json` is the practical signal that file mode is
  in effect.
- `config.toml` is read with BurntSushi/toml (`config.Load`) but **edited**
  with `config.Editor` (github.com/creachadair/tomledit), because BurntSushi
  drops every comment on re-encode. Programmatic config mutations
  (`account rm`/`rename`, `kae profile`) must go through `App.editConfig` /
  the Editor, never a decode-then-encode round-trip, or user comments are
  silently lost. After writing, `editConfig` reloads `app.Config` so the
  in-memory view matches disk.

## Shared global mise file

`mise_global.go` owns recognition, file replacement and completion migration;
`global_fragment.go` supplies the isolated settings derived from state. Both
writers hold the existing state lock. Recognition separates the generated hook
from the isolated portion, so lifecycle validation does not treat completion as
state drift. `mutateSyncedAndFragment` validates ownership before preparation.
The migration's interruption and retry contract is in
[CLI.md](CLI.md) § Global mise integration ownership.
