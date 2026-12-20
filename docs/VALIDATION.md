# Validation

## Standard Suite

Choose the pre-commit checks using [AGENTS.md](../AGENTS.md) § Validation.
The full gate for implementation changes is:

```bash
mise run check     # see mise.toml [tasks.check] for what it depends on
git diff --check
```

`mise run check` is the authoritative gate. **Its steps are not enumerated here**:
`mise.toml`'s `[tasks.check]` `depends` list is the one copy, and three hand copies of
it had already drifted — this line omitted `smoke-selftest` for as long as it existed,
and `AGENTS.md` and `README.md` each carried a third version. Read the task.

CI is a **subset**, not a mirror, apart from the picker PTY suite (§ Picker PTY suite
says which part of it each runs) and the Packslip signing test, which the local gate
skips without `PACKSLIP_BIN` and CI runs on linux/amd64 (§ Packslip consumer smoke):
`.github/workflows/check.yml`'s own steps are the one copy of which of those steps
run there, and everything else is enforced on a developer's machine only.
`check.yml` runs on linux/amd64; `.github/workflows/platforms.yml` runs a smaller
subset (build, vet and `go test ./...`) on darwin/arm64 and linux/arm64
(§ Check retention and CI admission).
[ROADMAP.md](ROADMAP.md) routes to per-step admission decisions; the workflow steps
own their environment constraints.

The [Desktop app](../desktop/BUILD.md#development-and-preview-windows) is a separate
Go module. Root Go package tests, vet and build do not cover that module; the
darwin/arm64 platform job builds, vets and tests it (§ Check retention and CI
admission), and its documented checks run locally in addition when changing it. Headless UI tests and PNG renders
do not establish native window, keyboard or assistive-technology acceptance.

Slower release-time checks live in `mise run audit` (govulncheck and installed-tool
fingerprints), `mise run goreleaser-check` and `mise run release-evidence`.
`release-evidence` runs one bounded mutation for each current smoke-run guard and
proves that an empty
`snap()` makes all four tagged consumers in § Harvesting a credential fail. The commit
gate keeps the four historical smoke-run defect shapes live through
`smoke-selftest-mutations-fast`; the full table stays release-only because it runs the
selftest once per guard. Lint tools run via `go run <tool>@<pinned version>`; the first
run downloads them.

`mise run naming-agreement` is the login-free release naming check described in
[ACCEPTANCE.md](ACCEPTANCE.md) § Bound-directory credential store. Its Go
refusal/mismatch and writer-observer controls run in `go test ./...`; use
`go test ./scripts/namingagreement` for those controls alone. The explicit mise
task reruns these tests without cache before starting verification. Verification
also retains a shim preflight before each upstream invocation.
The actual upstream comparison stays outside the commit gate and CI because it
requires an explicitly reviewed macOS binary.

`mise run test` (and `test-fresh`, which adds `-count=1`) builds and runs
`scripts/testshard`. Use the same task from temporary clones and worktrees with the existing
shared Go cache. Discovery and the test runs pass `-trimpath` so identical
sources share build artifacts across checkout paths.
`internal/cmd` holds most of the suite's wall time and its tests swap process
globals, so the runner splits that package's tests across processes. The dealing,
the shard count (`KAE_TEST_SHARDS`, with its default and clamps) and the split
verification are described in the package comment of `scripts/testshard/main.go`,
which is the one copy of the mechanism. Isolation rests on every test using
`t.TempDir()`, on the `TestMain` guard described below and on no fixed path or port
outside a temp directory; a new test that binds one breaks the sharding. The runner
does not check which tests a shard skips with `t.Skip`, and a listed benchmark is
not run. CI keeps a plain
`go test ./...` (a runner with few cores gains little, and it stays a second opinion
on the split), so a test that passes only in isolation from its neighbours fails
there first.

The test, build, vet, formatter, static analysis and docs checks in `mise.toml`
put temporary Go work under the first nonempty value of `GOTMPDIR` and
`TMPDIR`, with `/tmp` as the default. The selected parent must exist.
The test task reads `GOTMPDIR` through `go env` and uses a stable subdirectory
per checkout and command. Concurrent runs fall back to private directories.
The stable path lets Go reuse results of tests that call `t.TempDir()`.
These tasks remove their own directory on exit or when interrupted by
`SIGTERM`, `SIGINT` or `SIGHUP`, retrying after restoring owner permissions
so an unwritable subtree cannot make the removal fail. The docs and harvest
selftests source `scripts/tmpwork.sh` for a `kae-<script>.XXXXXXXX` directory
under `GOTMPDIR` (else `TMPDIR`) with the same removal rules, and the docs
selftest holds one fixture copy at a time. `smoke-run-selftest.sh` and
`smoke-run-mutations.sh` keep their own named directory and EXIT trap; both
were measured to reclaim it on SIGTERM and SIGINT, and moving them to the helper
(copying it into their fixtures too) is possible but not done.

`tmpwork-selftest` (in `check` under macOS's bash 3.2, and in CI under Linux's
newer bash) holds the removal contract. The cases that fail on the code before
the fix are the unwritable-subtree ones for the helper and the wrapper, and the
SIGINT-behind-a-foreground-child one for the helper's INT trap. Under bash 3.2
the plain signal cases and the docs-selftest interruptions are guards: bash
already ran an EXIT trap on those signals, and the interruption cases fail if
the signal never reached the run. `SIGKILL`
leaves the directory behind; no script can handle it. A script killed alone under
`with-gotmpdir.sh` is reclaimed by the wrapper; otherwise the next
`tmpwork_init` on the same parent removes it. Each helper directory holds
`.tmpwork-owner` (owner pid and a start stamp: boot id and start ticks from
`/proc/<pid>/stat` on Linux, `ps` `lstart` on macOS). The sweep removes a `kae-*`
directory only when its record parses, its stamp is this host's kind and the pid has
no process with that stamp (on Linux: no `/proc/<pid>`, or one that parses to another stamp). It keeps symlinks, directories the caller does not own,
directories without a record, records of the other kind, and every directory when
the caller's own stamp cannot be read (macOS: one `ps` for all candidates, trusted
only if it has the caller's row). The proof holds on one host and one pid
namespace, so a parent shared with another container is not safe to sweep. The
sweep cases fail when the matching check is dropped, except the ownership check
(`-O`, which one user cannot exercise); the Linux stamp is exercised on any host through a fake `/proc`
(`TMPWORK_PROC`) and has not run on a real Linux kernel outside CI. The removal case
also fails without the chmod retry. `with-gotmpdir.sh` directories carry no record and
are not swept.

Go's build and module caches are shared as usual. The picker harness
owns its temporary directory and handles those signals separately. The Go
test sharder waits for its workers to stop before the wrapper removes the
directory.

Run `go mod tidy` before committing dependency changes.

The Codex connection-status tests use an isolated account and a local Unix
WebSocket fixture. They check active-to-idle snapshots, explicit JSON `null`
for unavailable turn states, verified load preservation after a failed read,
and controller reporting when the PID filter selects a different terminal.
The RPC fixture checks the bounded list and exact metadata-only read sequence
with `includeTurns: false`. These tests cover the local contract with fixture
responses. Installed App Server compatibility requires separate acceptance.

The `internal/cmd` package's `TestMain` is a process boundary as well as a test
entrypoint. It refuses a `TMPDIR` or `GOTMPDIR` inside a Git worktree before tests can append to that
repository's common exclude file, installs fail-loud defaults for every
runner seam and gives each test App an `Env.Proc` that refuses a call no test
answered, so an unstubbed credential command cannot fall through to the machine,
and points `HOME` at a process-wide temporary directory while unsetting every XDG
root, so each root derives from that `HOME` and a test that sets only some
variables cannot reach the operator's real state. A re-executed test binary that
carries its own fixture `HOME` keeps its environment unless any of those
variables points under the account's real home.
`TestTMPDIRGuardRejectsAWorktreeBeforeTestsRun` and
`TestRunnerGuardRefusesCredentialProgramsWithoutLeakingPayloads` keep the first
two properties, including redaction of credential-bearing diagnostics, and
`TestTestProcRefusesAnUnansweredCallWithoutLeakingPayloads` keeps it for `Env.Proc`.

### Report schema checks

`internal/cmd/report_schema_test.go` checks the JSON report schema against the
code; the decisions it holds are [CLI.md](CLI.md) § kae schema Semantics. It
checks that every struct object is closed and every map constrains its values,
with each `allOf` branch an open part or `required` keys alone; that each
report's Go type has the schema's keys, `required` exactly where the
encoder always writes the key, each leaf's JSON type (a time is a `date-time`
string), and `null` admitted wherever a nil value, or a pointer to a nil slice
or map, encodes as `null`; that every report `$defs` entry has a Go type; and
that the annotated `docs/CLI.md` examples validate, every ```` ```json ````
block in it carrying a schema marker or a `<!-- schema: none, ... -->` reason.
The closed check also refuses a node with more than one type, so a nullable
value is an `anyOf` with `null`. The type comparison walks the compiled schema
(`*jsonschema.Schema`) and reads the raw document only for the `$defs` names;
the token-field check below walks the raw document, where a field's path is
its place in the file.
Types carry the rest: a field whose schema has an enum must have a
`constants.Enum` type whose `Tokens` equal the enum, and an always-written list
or map uses `reportschema.List` or `Map`, which encode nil as `[]` or `{}`. The
compiler binds typed constants and values from `constants.Parse` or
`constants.Must`, which panics on a string outside the type; it does not catch
an untyped constant or a literal assigned to the field, nor an empty string,
which `Must` keeps as the unset value; `TestReportsValidateInEmptyState`
validates the reports a command builds with no accounts, bindings or history.
A report that needs a reading, a stream, a captured account, a binding or a
tool's process is validated by its command's own tests; `kae __install`'s
receipt, which needs a staged binary, is held by the type comparison alone.
`TestTokenFieldsAreBound` finds token fields by name (`tool`, `status`,
`*_reason` and the like) and by a short list of paths for those the names miss:
such a field typed as a plain string, or as a plain string or `null`, must be
bound or listed as unbound. A new token field whose name the rule misses
escapes it until it is added to the path list.
The `depguard` rule in
`.golangci.yml` refuses the validator
(`github.com/santhosh-tekuri/jsonschema/v6`) in non-test files; it sees direct
imports only.

A test of a covered command validates its output against the report's `$defs`
entry and compares values after a strict decode into the production type,
rather than checking key presence, `null` against `[]` or key counts by hand;
it still checks what the schema cannot say, such as an omitted empty array. The
type comparison sees keys no test emits; validation sees values only in outputs
a test produces. `TestPersistentKeySets` in `internal/cmd`,
`internal/adapter/claude` and `internal/runner` pins persistent files' keys
instead ([DATA-MODEL.md](DATA-MODEL.md)).

Upstream payloads kae reads have open, test-only schemas beside their adapter's
tests, which kae neither embeds nor prints: the Claude statusline input
(`internal/adapter/claude/testdata/statusline-input.schema.json`) and the Codex
App Server replies (`internal/adapter/codex/testdata/app-server.schema.json`).
Each names only the keys kae reads, with upstream's types and nullability, and
leaves every object open, because upstream adds keys.

Each adapter's `…SchemaMatchesDecodeTypes` test holds every `$defs` entry's keys
equal to those of the named decode types that read it and refuses a closed
object. Its `…FixturesMatchSchema` test validates a table of fake payloads and
fails for an entry no fixture validates (`internal/testutil/jsonkeys/schema.go`).
The Claude table holds the statusline contract cases. The Codex table holds the
managed refresh fake's replies, the running server's `initialize` and
`getAuthStatus` replies that `internal/cmd`'s resident browser fake shares
through `internal/adapter/codex/codextest`, and every reply the fake App Server
scripts print through their reply helpers, which add each reply they print to
the table. A failure-path reply and a notification kae skips are printed by name
without validation; a reply a script spells out as literal text is outside the
check. An open schema says nothing about the case or snake-case aliases and the
values the adapters refuse; their own tests keep those.

### Output language in tests

Assertions on human text assert the English rendering, which is normative
([CLI.md](CLI.md) § Localization). A developer's locale must not reach them. The maintainer's machine (observed 2026-10-03) runs with `LC_ALL=ja_JP.UTF-8` over `LANG=en_US.UTF-8`, which selects Japanese, and CI does not.

Each test entrypoint therefore pins English itself:

- **Go tests.** The `TestMain` of each package that renders human text pins English
  before any test runs (`l10ntest.PinEnglish` in `internal/testutil/l10ntest`, called
  by `internal/cmd` and `internal/picker`), so neither `KAE_LANG` nor the locale
  variables reach an English assertion.
- **Smoke blocks.** `scripts/smoke-run.sh` pins English by setting `KAE_LANG=en` for
  every block it runs, which outranks any locale. A block run by hand inherits the
  shell's locale, which is one more reason not to run them by hand.
- **Picker PTY suite.** The harness already starts its shell through `env -i` with
  `LC_ALL=C` (§ Picker PTY suite).

Japanese output has its own explicit layer rather than inheriting a locale:

- **Selecting Japanese.** Tests select Japanese explicitly, through a per-test override that the English pin restores (`l10ntest.UseJapanese`; process-wide, so such tests do not run in parallel) or a child process started with `KAE_LANG=ja`. They render representative cases of the localized output, and the secret-leak regression runs in both languages.
- **Sinks.** Messages are English format strings that the writing sinks (`usageError`, the warning, note and report writers) translate inside, and that the constructors of message values (below) carry as data, so a call site keeps its English literal. A sink passes its unchanged `format` and `args...` to a `fmt.*f` call, which keeps it a `go vet` printf wrapper; translating by reassigning or wrapping the format (`tr(format)`) would drop that check. The catalog test, not vet, covers the Japanese path.
- **Messages as values.** A message that travels as data before it is shown (an `errf` error, `adapter.Check.Message`, report and switch warnings, `unboundReason`, did-you-mean suffixes, errors built in `internal/cmd` or below) is a value holding its English format and arguments. An error value is built by `l10n.Errorf` (`errf` builds its `cmdError` on one), which keeps every `%w` cause reachable through its `Unwrap` (the other values carry none), so `errors.Is`, `errors.As` and exit codes do not depend on the language. A sentinel error is `var ErrX = l10n.Errorf("...")`: the constructor returns a pointer, so `errors.Is` matches the sentinel by identity, and a message that wraps it with `%w` renders it localized. A `Msg` cannot be a sentinel: it is not comparable, so `errors.Is` never matches it. A sentinel is always a value, shown or not; the never-shown allowlist covers only `fmt.Errorf` and `errors.New` calls. `Error()`, JSON and generated files render English from it, and only a human sink renders the localized text. Composition happens on the value, never on an already formatted string, and the catalog test counts the constructors of such values as sinks. Names or values enumerated inside a message are an `l10n.List` argument rather than a `strings.Join`: it joins them with `, ` in `Error()` and JSON and with the selected language's separator for a person ([L10N-JA.md](L10N-JA.md) § 句読点・括弧・空白). A constructor keeps `errf`'s vet check by passing its unchanged `format` and `args...` to a `fmt.*f` call when it builds the English text.
- **Catalog test.** One test (`internal/l10n/catalog_test.go`, over the Japanese catalog in `internal/l10n`) reads the source and fails when:
  - a sink's format argument is not a constant string expression (as `go/types` evaluates it, so `"a" + "b"` counts) present in the Japanese catalog (kept per area, not per source file);
  - the catalog holds a key no call uses;
  - a flag description registered with the `flag` package is not in the catalog, or holds a backquote in English or in its Japanese (the usage block would print the quoted word as the value's name);
  - a Japanese string's format verbs disagree with its English key (count and verbs; explicit indices are allowed);
  - a Japanese string contains an East Asian Ambiguous character (`displayWidth` in `internal/cmd/text.go` counts those as one column);
  - a `fmt` print call writes a literal holding prose, whether the literal is the whole argument or a constant operand of the concatenation the argument is built by (`"..." + strings.Join(...)`), unless the call is a machine sink on the permanent allowlist below.

  The test does not see a literal printed through anything but `fmt`'s print functions (`io.WriteString`, a Bubble Tea view), English composed with `fmt.Sprintf` and printed later, a constant English argument handed to a sink (it cannot tell prose from a token; the synopsis `usageLine` prints after the translated `usage:` is one), a literal inside the arguments of another call that a printed expression makes, or a file outside the build of the platform it runs on (a not-localized allowlist entry for such a file is skipped, not checked). A file that another shipped platform (darwin, linux) builds is still read for the keys it uses, by syntax alone (a string literal in a sink's format position), so a key passed only from a platform-specific file is not an orphan on the other platform.

Two permanent allowlists in `internal/l10n/allowlist_test.go` hold what is never localized: the machine sinks, and the `fmt.Errorf` and `errors.New` calls whose errors kae never shows a person (an error a command replaces with its own message without printing it, a programmer error that panics at start-up), each entry with its reason ([CLI.md](CLI.md) § Localization). An entry of either that matches nothing fails the test. Any other finding fails it: a new human message, flag description or printed literal goes into the catalog in the same change, and a new `fmt.Errorf` or `errors.New` in `internal/cmd` or below becomes a message value.

The Desktop module has its own check of the same rule: `TestDesktopJapaneseHasNoAmbiguousCharacters` (`desktop/internal/overview/japanese_chars_test.go`) reads the Desktop source by syntax and fails on an East Asian Ambiguous character in every string or rune literal outside an English position (the first argument of a two-argument `text` or `tr` call, the first element of a `messages` catalog pair). It classifies with the same `width.LookupRune`. Japanese text that code builds from non-literal parts is outside it.

### Check retention and CI admission

The 2026-09-07 check-retention comparison retained standalone vet, Staticcheck,
lint and build. The compared analyzers differed in versions and enabled checks;
overlap on one invalid-format fixture did not establish equivalence. A synthetic
main package without a main function passed Go tests and failed build, so tests
alone did not establish that the executable could link. Reconsider removal only
after comparing the selected versions and rules with failure controls for each
path's distinct coverage.

Keep product tests, verifier selftests and upstream observations distinct.
`docs-check` checks the current tree; its selftest checks the checker. A mutation
baseline on a fixture is not evidence that a checkout selftest is redundant.

Build, formatter and docs-selftest CI admission was for detection, not a claim of
faster gates. The 2026-09-07 build cost observation used a local macOS cache, not
an Ubuntu runner. The [Linux formatter and docs-selftest measurement](https://github.com/webkaz-labs/kagikae/actions/runs/34085892981)
used repeat execution within one job, not cache restoration between jobs. Formatter
controls covered unused imports and blank lines, not local import grouping.
Reconsider admission if CI cost no longer justifies detection; compare total gate
time under the same conditions before claiming a speed improvement. Further
admission and shared-cache work remain in [ROADMAP.md](ROADMAP.md).

The signing test's admission is also for detection. Its `Signing test` step fetches
the release signer's linux-x64 archive, checks the sha256 recorded in the step, verifies
its build provenance under the policy the pinned Packslip Action's installer applies
(repository, source ref, source and signer digest, signer workflow, no self-hosted
runner; three tries 10 s apart), runs `TestSignerCLIStatesSpecLibc` and
`TestSignerCLISignsDesktopLauncher` with it without `GH_TOKEN`, and fails unless each
test's log line reports a pass, so a renamed or skipped test fails the step.
`TestCheckWorkflowSignsWithReleaseSigner` fails when the step's version differs from `signerPackslip`, when its environment or keys differ
from the expected set, or when any non-comment line of its `run:` block differs from
the expected list; it does not check that the recorded digest and source commit are
the Action's, which a reviewer compares with `action/release.json` at the pin.
On 2026-10-05, in an Ubuntu 24.04 linux/amd64 container (emulated on an arm64 Mac),
the step's commands, run as written, detected a release-workflow mutation the always-on
suite passes: renaming the fish completion resource's archive member in `release.yml`
left `go test ./scripts/releaseverify` passing and failed the step with `packslip
completion resource mismatch`. A wrong recorded digest failed the step at `sha256sum`,
a wrong source commit failed all three provenance tries, and a renamed or skipping
`TestSignerCLIStatesSpecLibc` failed the pass check. In that container the step took
14.7 s and 17.3 s with a warm Go build cache and 81.8 s and 130.9 s with an empty one;
fetching and verifying the archive alone took 6.6 s. On CI the test's cross-platform
stub builds may run with a cold cache, because `actions/setup-go` saves its cache only
when the key misses. The first CI run of the step,
[run 37323992190](https://github.com/webkaz-labs/kagikae/actions/runs/37323992190)
(a push of `4dc7f68` on 2026-10-05, every job successful), took 10 s for the step
(14:22:47Z to 14:22:57Z) and 1m50s for the whole `check` job (14:21:10Z to
14:23:00Z), which restored `setup-go`'s Go cache (a hit). That run was a push
event, so verifying the attestation with a fork pull request's `github.token` is
not observed.

**arm64 platform jobs.** `platforms.yml`, called from `ci.yml` beside `check.yml`,
runs build, vet and `go test ./...` on `macos-latest` (darwin/arm64) and
`ubuntu-24.04-arm` (linux/arm64). On darwin/arm64 the same job then builds, vets and
tests the separate [Desktop module](../desktop/BUILD.md#development-and-preview-windows) with `-mod=readonly`
and runs the [Desktop release rehearsal](DISTRIBUTION-VERIFY.md#desktop-release-rehearsal),
after the root test and before the security shim check. `release.yml` gates the tag on `check.yml` alone,
so these jobs are not part of that workflow's gate; the release procedure requires
them green on the commit before it is tagged, because it requires `ci.yml` green
([RELEASE.md](RELEASE.md) § Release procedure). Intel macOS (darwin/amd64) is not a CI
platform.

- **Admitted for detection.** `check.yml` compiles and tests only linux/amd64, so it
  does not see a broken darwin-only file (a `_darwin.go` file or `//go:build darwin`
  code that no longer compiles or vets), a darwin-only test failure, or an
  arm64-only failure. The `Confirm platform` step fails when a runner label stops
  resolving to the platform its job is named for. The Desktop release rehearsal
  detects a release-shaped app build or staging chain that no longer composes
  on real bytes, which the synthetic `TestDesktop*` bundles do not build. It took
  28 s locally with warm caches (2026-12-10); its CI cost is not yet measured.
- **Excluded.** The formatter, picker PTY suite, Node, docs checks, module verify and
  every other local-gate step stay where they are. Linux installs zsh, which the
  completion and shell-function tests skip without; fish stays skipped on both, and
  bash is the runner's own (3.2 on macOS passes locally).
- **Cache.** Within this workflow only, build, vet and test run in that order in one
  job and share one `GOCACHE`, so vet and test reuse what build compiled.
  `actions/setup-go` (`src/cache-restore.ts`) builds its key as
  `setup-go-${platform}-${arch}-${linuxVersion}go-${versionSpec}-${fileHash}`: runner
  OS, architecture, the Linux image, the version spec read from `go.mod` (not the
  resolved toolchain) and the hash of the root `go.sum` and, on macOS, the
  Desktop `go.sum`, with no restore keys. The platforms
  therefore do not restore each other's cache, and its restored module cache serves
  module resolution. On one darwin/arm64 machine with 10 CPUs and a warm module cache
  (2026-10-05), build, vet and test took 8.3 s, 2.9 s and 27.7 s from an empty shared
  `GOCACHE`, against 7.7 s, 9.3 s and 36.2 s with an empty cache per step, and 0.3 s,
  0.4 s and 5.3 s warm. The main check job uses its default Go build cache
  for formatter, picker and docs builds as well. The docs checks run with an
  empty module-cache location and network module resolution disabled.
- **Runner cost: cold and warm runs measured.** The first run of `platforms.yml`
  is [run 37323992190](https://github.com/webkaz-labs/kagikae/actions/runs/37323992190)
  (a push of `4dc7f68` on 2026-10-05). On both platforms `setup-go` found no cache
  and saved one, so this is the cold case. linux/arm64: queued 5 s, job 57 s,
  4 CPUs; Setup Go 6 s, Install zsh 9 s, Build 13 s, Vet 4 s, Test 18 s.
  darwin/arm64: queued 11 s, job 2m16s, 3 CPUs; Setup Go 27 s, Build 33 s, Vet 9 s,
  Test 49 s, and the security shim's install, probe and check steps succeeded in
  1 s or less each (the step timestamps have one-second resolution). The next run,
  [run 37334790337](https://github.com/webkaz-labs/kagikae/actions/runs/37334790337)
  (a push of `8d4d727`, the same `go.sum`), is the warm case: `setup-go` reported a
  cache hit on the primary key and restored it on both platforms. linux/arm64: queued
  5 s, job 42 s; Setup Go 11 s, Build 3 s, Vet under 1 s, Test 16 s. darwin/arm64:
  queued 10 s, job 1m24s; Setup Go 29 s, Build 5 s, Vet 3 s, Test 36 s. Against the
  cold run, Build and Vet nearly vanish (the shared `GOCACHE` is reused) and Test
  shortens to 16 s and 36 s. `check.yml`'s job took 1m50s cold and 1m39s warm; its Go
  cache was already restored in the first run.
- **Real-home risk on macOS.** Only `internal/cmd`'s `TestMain` installs fail-loud
  runner defaults, and there a test App's `Env.Proc` refuses every call a test has
  not given a double. In `internal/artifact` and the adapters the default
  `Keychain` or `Env.Proc` of a test (`testKeychain`, `testEnv`) is an `Expect` with no
  call, so a Keychain call the test did not name fails it, and a test that makes
  one installs its double on that `Keychain` or `Env` (an `internal/keychain` test
  builds its own; an `internal/secret` OS-store backend has no runner until a test
  gives it one). Some codex tests inject `GOOS: "darwin"`, and an unmoved
  `runner.Run` call such as `adapter/cursor`'s `cursor-agent status` still reaches
  `runner.Default` there: a missed stub finds no program on Linux but reaches the
  real one on macOS. `TestAppTerminalSeam` calls `testNewApp("")`, which resolves the
  home that `TestMain` isolated and reads its config file without writing. The macOS job therefore puts
  a recording `security` shim first on `PATH`, checks before the tests that it
  resolves, refuses and records, and fails after the tests if anything invoked it.
  The log path is written into the shim, so a subprocess started with an emptied
  environment that keeps `PATH` still records. A test that gives a subprocess its
  own `PATH` bypasses the shim. Inspected on 2026-10-05, four tests give one a `PATH`
  containing `/usr/bin` (`scripts/releaseverify/lifecycle_test.go`,
  `tools/devtools/cmd/distributionverify/main_test.go`,
  `tools/devtools/distribution/distribution_test.go` and
  `tools/devtools/commandrun/command_test.go`), and none of those subprocesses ran
  credential code then. On 2026-10-05 a local `go test ./...` with `HOME`,
  `TMPDIR` and the XDG and tool-home variables pointed at temporary directories and
  the same shim first on `PATH` passed with no `security` invocation; the temporary
  `HOME` received only Go's own telemetry files.

## Staged privacy check

Run `scripts/check-staged-privacy.sh` before committing. It rejects staged
Python cache files and added text lines containing a literal macOS user home
path. It reports the file without repeating the matched content. Use a
relative path, a shell home shortcut, or a placeholder in examples. The
`tools/devtools/privacy` package holds the same home-path rule in Go for
§ Bundled extern tree check; its test runs one case list through both.

To run it with `git commit`, install it as the repository's executable
`pre-commit` hook. With Git's default hook directory and no existing hook, run:

```bash
cp .githooks/pre-commit "$(git rev-parse --git-path hooks/pre-commit)"
```

The hook loads the checker from local `main`. Updating `main` updates the
check for all local worktrees. If you already use a pre-commit hook, add a
call to this check in that hook.

## Bundled extern tree check

`go run ./tools/devtools/cmd/externcheck internal/extern` checks the bundled
shared subprocess library ([ROADMAP.md](ROADMAP.md) § Shared subprocess library (extern))
against its `MANIFEST.json`, then scans it for material that must not be
distributed. It runs as the `extern-check` task in `mise run check` and as the
`Extern check` step in `check.yml`. It reads only the tree and the format that
dotfiles' `tools/extern/README.md` § Manifest defines; it never consults the
private source. Run it before committing each sync of the bundle. The command
lives in `tools/devtools` because the manifest format is not specific to kae:
the tree to check is its argument.

The manifest check fails when:

- `MANIFEST.json` is not UTF-8 JSON, is not one object, is followed by more data,
  or lacks `format`, `files` or `tree_sha256`;
- `format` is not `1`. It is read before any other key, so a later format fails
  as an unknown format rather than as an unknown key;
- a key, at the top level or in a `files` element, is not one format 1 defines,
  differs from one only in letter case, or appears twice;
- `module`, `import_prefix`, `source_commit` or `generator` is not a string, or
  `packages` is not an array of strings. Their values are not checked, but a
  wrong type means the generator is broken;
- a `files` path breaks the component rule (each `/`-separated component starts
  with an ASCII letter, digit, `_` or `-` and contains only those and `.`), or
  the paths are not in strictly ascending byte order, which also refuses a duplicate;
- a `sha256` or `tree_sha256` is not 64 lowercase hexadecimal digits;
- the tree root, the manifest or any entry below the root is anything but a regular
  file or a directory (a symlink, device, FIFO or socket). The tree is walked
  once; each file is opened with `O_NOFOLLOW` and `O_NONBLOCK` and checked as
  regular on the open descriptor, and the same bytes are hashed and scanned.
  `O_NOFOLLOW` covers only the last path component: a directory replaced by a
  symlink after the walk listed it is still followed when it is read;
- the tree's files other than the root `MANIFEST.json` differ from the `files`
  paths in either direction (a `MANIFEST.json` in a subdirectory is an ordinary
  file, and a file whose name breaks the component rule is unlisted);
- a file's SHA-256 differs from its entry;
- the SHA-256 of the `<sha256>  <path>` lines built from `files`, each ending in
  LF, differs from `tree_sha256`.

It does not compare JSON bytes, does not check the values of `module`,
`import_prefix`, `source_commit`, `packages` or `generator`, and records neither
file modes nor empty directories. The generator's own `--check` remains the
format's reference implementation. An error prints a path only when the path
meets the component rule, which limits it to ASCII letters, digits, `.`, `_` and
`-`, and no scan rule matches it; for any other name it gives the position in
the walk or, for a `files` entry, its index, with the kind of violation.

The scan reads every regular file in the tree, `MANIFEST.json` included, and
reports the file, line and kind of each finding without repeating the matched text.
It also matches each file's path; a finding in a path, or in the content of a
file whose path matches, names the file by its position in the walk, as it does a
file whose name breaks the component rule. A path is matched with the tree root as
`/`, so `home/<name>/` right under the root counts as a home path. It looks for:

- a private key block, or an AWS access key, GitHub, Slack, Anthropic or OpenAI
  token, or Google API key in its published shape, also when letters, digits or
  `_` precede it;
- a macOS home path, `/Users/<name>` other than `/Users/Shared`, by the rule
  § Staged privacy check applies (one Go rule in `tools/devtools/privacy`, whose
  test feeds the same cases to both, including names with non-ASCII bytes), and
  a Linux home path `/home/<name>` with the same name rule. The staged check
  omits `/home`, because the repository's own tests use `/home/<placeholder>`;
  the bundle carries no tests;
- an email address outside the reserved placeholder domains: `example.com`,
  `example.net`, `example.org` and their subdomains, and names under the `example`,
  `invalid`, `test` and `localhost` top-level domains.

A clean scan does not show the tree free of personal information: it does not
recognise names, token formats outside the list, or encoded text. The scan fails
closed: a false positive is deliberate, has no allowlist, and is fixed upstream
before a new sync.

The tree is required: an absent path fails, and so does a path that exists but
is not a directory. A verified run names the file count and the tree hash it
checked.

### Taking an upstream update

`internal/extern` is generated and never edited by hand; a fix belongs upstream.
When dotfiles announces a changed bundled file:

1. Generate the tree as dotfiles' `tools/extern/README.md` describes for kagikae
   (`compare-kagikae.sh --out`, then `bundle.sh --check`), from a clean checkout
   of the commit to take, into a new or empty absolute directory.
2. Replace the contents of `internal/extern` with the output and run
   `go run ./tools/devtools/cmd/externcheck internal/extern`.
3. Review the diff for what no scan decides: personal names, private
   repositories and paths. Fix findings upstream, not here. The reviewer confirms
   the tree is unedited by running
   `compare-kagikae.sh <source_commit> <absolute path>/MANIFEST.json` in a
   dotfiles checkout of `source_commit`, with jq installed: 0 is a match, 1 a
   mismatch and 2 means it could not compare.
4. Run `mise run check`, then commit the tree with `MANIFEST.json` in one commit,
   apart from any adapter move onto `proc.Runner`.

## Picker PTY suite

`mise run tui-e2e` drives the built `kae` through a pseudo-terminal, which no Go test
does: the picker draws on `/dev/tty`, so its keys, its erasing and the `kae cd`
function's use of its exit status are only observable from a terminal. Scenarios
are `test/tui/run.mjs`. The harness in `test/tui/harness.mjs` imports
`@microsoft/tui-test` at the version pinned in `test/tui/package.json` and
`test/tui/package-lock.json`. `mise.toml` pins Node.
The official Linux Node binary requires `libatomic` at runtime. On a minimal
Linux host, install the distribution's `libatomic` or `libatomic1` package
before running the validation gate or the PTY suite.
The tasks run `npm ci --ignore-scripts` when `test/tui/node_modules` is missing or
was installed from a different `package-lock.json` (a stamp copy of the lockfile
inside `node_modules` records which).

- **Isolation.** The harness builds `kae` once per run into a temp directory, with
  the same default Go caches as the other mise tasks. Temporary Go build work
  stays inside the harness directory. The harness starts `zsh -f` through `env -i` with a temp HOME, every XDG root, `TMPDIR`,
  `LC_ALL=C` and `TZ=UTC` set, and `PATH` holding only that directory plus
  `/usr/bin:/bin`, because tui-test merges the parent's environment into any
  environment option. The fixture's `git init` gets the same empty git
  configuration. No installed `kae` is on the child's `PATH` and the child reaches no
  real HOME or XDG root. The palette is pinned and no step sleeps: each waits for
  screen text.
- **What is asserted.** `test/tui/run.mjs` lists the scenarios. Each runs in a fresh
  shell holding a git repository with `.claude/` at its root and starts in a
  subdirectory. Exit statuses, the shell's `$PWD`, stdout and stderr contents and the
  terminal modes are printed by the shell and matched as `marker:status`.
  The harness throws when an expected string occurs in a line the scenario typed, so
  the terminal's echo of the command can never satisfy an expectation. The picker's
  rendering is asserted as text on the screen, plus one text-only snapshot,
  `test/tui/__snapshots__/picker-120x36.snap`. A missing snapshot fails; regenerate
  it with `KAE_TUI_UPDATE=1` and review the diff.
- **Running.** Every scenario runs and each is caught on its own. A step waits up to
  15 s (`KAE_TUI_TIMEOUT_MS` overrides it for a loaded machine) and a scenario 90 s.
  Up to four run at once, fewer when the machine has fewer CPUs (`KAE_TUI_JOBS`
  overrides, `1` runs them one by one); each has its own shell, HOME and temp
  directory, so they share only the built binary, and the report keeps declaration
  order; the run ends with one line per scenario and exits non-zero when any failed.
  `mise run tui-e2e-fast` runs the 80x24 scenarios tagged `fast` and is a
  dependency of `mise run check`. The `relogin` fixture uses synthetic
  bindings and cancels before starting a login. CI runs the full suite.
  Rerun the full suite locally after a picker change and before a release.
- **Limits.** Only text is asserted, so color and `NO_COLOR` are covered by Go tests
  and not here. Only zsh (a non-zsh `sh -c` for the terminal-modes check), one
  emulator and one platform per run: a picker drawing bug specific to another
  terminal, or to bash and fish, is outside it. CI (`check.yml`) runs it
  on `ubuntu-latest` after `actions/setup-node` at the version `mise.toml` pins; it
  passed on Ubuntu 24.04 in containers on linux/arm64 and linux/amd64.

## Packslip consumer smoke

Requires mise 2026.9.3 or later and a provenance-verified Packslip executable
on PATH or in `PACKSLIP_BIN`. Packslip stays exactly the release workflow's signer
version, because the fixture must produce the bundle production publishes; mise is
a lower bound, and the result's `mise` field records the version exercised. The
five refusal controls (key, project, digest, platform, missing asset) are what show
that a newer mise still verifies. On 2026-10-05, signing with Packslip 1.6.0, the
fixture passed with mise 2026.9.3 and with 2026.10.2. It signs an archive for the
host platform without the release manifest, so on Linux its artifact's `libc`
comes from Packslip's inference, not the release's `gnu`. The release's signing
inputs are checked instead by `PACKSLIP_BIN=/absolute/packslip go test -count=1
-run TestSignerCLIStatesSpecLibc ./scripts/releaseverify`, which signs static
Linux and CGO-free darwin stub archives the way the Action's create step does
with the workflow's artifacts, manifest, project, bin, resources and attest
inputs, using key signing in place of OIDC, and requires the verifier's spec to
accept the statement. The always-on `TestReleaseWorkflowMatchesVerifier` fails
when the workflow sets any other input, so an input the signing test does not
reproduce cannot be added silently. `TestSignerCLISignsDesktopLauncher` does
the same for the Desktop launcher step, whose inputs
`TestReleaseWorkflowSignsDesktopLauncher` pins. The signing test's control signs without
the manifest: from Packslip 1.4.0 the statement must then fail on `libc`. On
2026-10-05 the signing test passed with Packslip 1.6.0 (the control lost
`libc`) and with 1.1.1, the rollback signer, whose statement keeps `gnu` either
way. On 2026-10-05, in an Ubuntu 24.04 linux/arm64 container, the signing test
passed with both signers (1.6.0 without the manifest left `libc` unset on both
Linux artifacts, and with it both were `gnu`; 1.1.1 gave `gnu` either way), and
the fixture passed with mise 2026.9.3 and 2026.10.2 signing with Packslip 1.6.0.
On 2026-10-05, in an Ubuntu 24.04 linux/amd64 container, the signing test passed with
1.6.0 (the control lost `libc`); 1.1.1 and the fixture were not run there. CI runs the
signing test with the pinned release signer on linux/amd64 in its `Signing test`
step (§ Check retention and CI admission). With Packslip 1.11.5, the signing
test and the fixture passed on macOS arm64 using mise 2026.11.13. The signing
control still failed on the missing Linux `libc` field.
The fixture builds the application with `GOPROXY=off` inside the swapped smoke
HOME, so on a host whose module cache is not already visible there, run
`go mod download` and export `GOMODCACHE` before the smoke block; the first
Linux run failed on that until it did. The signing test
does not run the Action's shell wrapper or OIDC signing. The fixture runner
builds temporary application versions and uses ephemeral key/unlogged trust only inside
the smoke HOME. Its HTTP server does not forward requests. This checks the
actual mise backend; production publication also needs the post-publication
`release-verify` run in [RELEASE.md](RELEASE.md) § Release procedure, with the
GitHub OIDC signature.

```bash
go run ./scripts/packslipverify fixture
```

## Installer compatibility smoke

The real shell installer consumes synthetic archives through a non-forwarding curl
fixture. `scripts/installverify` checks legacy first install and downgrade, both
directions of the shell/Go installation lock, receipt/history refusal, a failing
receipt-capable binary without legacy fallback, and, under a faked `uname`, the
v0.24.0 install on linux/amd64 and darwin/arm64 beside its Intel macOS refusal and
an earlier tag's darwin/amd64 install. It does not test release transport.

```bash
go run ./scripts/installverify
```

## Direct installation receipt smoke

This fixture exercises the staged binary's direct-install operation. Its HOME/XDG
roots come from the smoke runner; it does not install into the operator's PATH.
On macOS, the GUI launchd registration remains visible across those roots. Run
the removal smoke in a test login with no registered Claude maintenance job,
or on Linux. A registered job without a fixture binding causes the expected
`job_binding_missing` refusal. On 2026-12-10 a test build substituting the launchd query covered both outcomes
on macOS: with no registration the binary was installed, removed and installed
again, and a simulated job without a binding gave `job_binding_missing` (exit
`10`) with the binary and its receipt unchanged.

```bash
go build -o "$HOME/kae-stage" .
mkdir -p "$HOME/.local/bin"
kae_install_destination="$(cd "$HOME/.local/bin" && pwd -P)/kae"
"$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_install_destination" --json > "$HOME/install-report.json"
test -x "$kae_install_destination"
test "$(jq -r '.status' "$HOME/install-report.json")" = active
test "$(jq -r '.source' "$HOME/install-report.json")" = local_build
"$kae_install_destination" version
"$kae_install_destination" init --json > "$HOME/init-report.json"
test "$(jq -r '.created' "$HOME/init-report.json")" = true
cp "$XDG_CONFIG_HOME/kagikae/config.toml" "$HOME/config-before"
"$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_install_destination" --json > "$HOME/reinstall-report.json"
"$kae_install_destination" init --json > "$HOME/reinit-report.json"
test "$(jq -r '.created' "$HOME/reinit-report.json")" = false
cmp "$HOME/config-before" "$XDG_CONFIG_HOME/kagikae/config.toml"
"$kae_install_destination" uninstall --dry-run --json > "$HOME/uninstall-preview.json"
test "$(jq -r '.items[-1].action' "$HOME/uninstall-preview.json")" = remove
test -x "$kae_install_destination"
"$kae_install_destination" uninstall --yes --json > "$HOME/uninstall-report.json"
test "$(jq -r '.ok' "$HOME/uninstall-report.json")" = true
test "$(jq -r '.binary' "$HOME/uninstall-report.json")" = removed
test ! -e "$kae_install_destination"
cmp "$HOME/config-before" "$XDG_CONFIG_HOME/kagikae/config.toml"
"$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_install_destination" --json > "$HOME/reinstall-after-removal.json"
test "$(jq -r '.status' "$HOME/reinstall-after-removal.json")" = active
test -d "$XDG_STATE_HOME/kagikae/installations/history"
"$kae_install_destination" uninstall --yes --json > "$HOME/second-removal.json"
test "$(jq -r '.ok' "$HOME/second-removal.json")" = true
```

## Stable placement smoke

This fixture checks `__install --expected-sha256` with the smoke runner's
HOME/XDG roots and no uninstall or scheduled-job discovery. An empty or
receipt-owned destination is replaced. A retry of the installed digest leaves
the executable, receipt and history unchanged. A different digest, an unowned file or a pending receipt that matches
only its new digest is refused with exit 10 and leaves the executable, receipt
and history unchanged. A pending
receipt for the bytes it was replacing resumes, and plain `__install` is the
explicit repair for a refused pending receipt. A separately built binary with a
different digest then upgrades the owned executable: the file and the active
receipt carry the new digest, history keeps the old active receipt, and a retry
keeps the same file and receipt. An owned file that lost its executable mode, or
gained a set-user-ID bit, is published again with the same digest. The first
placement runs under umask 0777, so the later runs also check that the receipt it
wrote stays usable.

```bash
go build -o "$HOME/kae-stage" .
mkdir -p "$HOME/stable-bin" "$HOME/unowned-bin"
kae_stable="$(cd "$HOME/stable-bin" && pwd -P)/kae"
kae_receipt="$XDG_STATE_HOME/kagikae/installations/$(printf '%s' "$kae_stable" | shasum -a 256 | cut -c1-64).json"
kae_sha="$(shasum -a 256 "$HOME/kae-stage" | cut -c1-64)"
kae_other_sha="$(printf '%064d' 0)"
install -d -m 700 "$XDG_STATE_HOME/kagikae/installations"
(umask 0777 && exec "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_sha" --json) > "$HOME/stable-empty.json"
test "$(jq -r '.status' "$HOME/stable-empty.json")" = active
cmp "$HOME/kae-stage" "$kae_stable"
cp "$kae_receipt" "$HOME/receipt-before"
"$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_sha" --json > "$HOME/stable-retry.json"
cmp "$HOME/receipt-before" "$kae_receipt"
test ! -e "$XDG_STATE_HOME/kagikae/installations/history"
if "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_other_sha" --json > "$HOME/stable-mismatch.json"; then exit 1; else test "$?" -eq 10; fi
cmp "$HOME/receipt-before" "$kae_receipt"
cmp "$HOME/kae-stage" "$kae_stable"
printf 'not a kae install\n' > "$HOME/unowned-bin/kae"
chmod 755 "$HOME/unowned-bin/kae"
kae_unowned="$(cd "$HOME/unowned-bin" && pwd -P)/kae"
if "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_unowned" --expected-sha256 "$kae_sha" --json > "$HOME/stable-unowned.json"; then exit 1; else test "$?" -eq 10; fi
if "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_unowned" --expected-sha256= --json; then exit 1; else test "$?" -eq 10; fi
if "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_unowned" --expected-sha256 "" --json; then exit 1; else test "$?" -eq 10; fi
if "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_unowned" -- --expected-sha256="$kae_sha"; then exit 1; else test "$?" -eq 64; fi
test "$(cat "$HOME/unowned-bin/kae")" = 'not a kae install'
test ! -e "$XDG_STATE_HOME/kagikae/installations/$(printf '%s' "$kae_unowned" | shasum -a 256 | cut -c1-64).json"
jq --arg new "$kae_other_sha" --arg old "$kae_sha" '.status = "installing" | .sha256 = $new | .replaced_sha256 = $old' "$HOME/receipt-before" > "$HOME/receipt-interrupted"
install -m 600 "$HOME/receipt-interrupted" "$kae_receipt"
"$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_sha" --json > "$HOME/stable-resume.json"
test "$(jq -r '.status' "$HOME/stable-resume.json")" = active
test "$(jq -r '.replaced_sha256 // "absent"' "$kae_receipt")" = absent
jq --arg new "$kae_sha" '.status = "installing" | .sha256 = $new | del(.replaced_sha256)' "$HOME/receipt-before" > "$HOME/receipt-unproven"
install -m 600 "$HOME/receipt-unproven" "$kae_receipt"
if "$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_sha" --json > "$HOME/stable-unproven.json"; then exit 1; else test "$?" -eq 10; fi
cmp "$HOME/receipt-unproven" "$kae_receipt"
"$HOME/kae-stage" __install --yes --source-kind local_build --destination "$kae_stable" --json > "$HOME/stable-repair.json"
test "$(jq -r '.status' "$HOME/stable-repair.json")" = active
go build -ldflags='-s -w' -o "$HOME/kae-next" .
kae_next_sha="$(shasum -a 256 "$HOME/kae-next" | cut -c1-64)"
test "$kae_next_sha" != "$kae_sha"
cmp "$HOME/kae-stage" "$kae_stable"
"$HOME/kae-next" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_next_sha" --json > "$HOME/stable-upgrade.json"
test "$(jq -r '.status' "$HOME/stable-upgrade.json")" = active
cmp "$HOME/kae-next" "$kae_stable"
test "$(jq -r '.sha256' "$kae_receipt")" = "$kae_next_sha"
jq -e --arg old "$kae_sha" 'select(.status == "active" and .sha256 == $old)' "$XDG_STATE_HOME/kagikae/installations/history/$(basename "$kae_receipt" .json)"/*.json
cp "$kae_receipt" "$HOME/receipt-upgraded"
ls -i "$kae_stable" > "$HOME/inode-upgraded"
"$HOME/kae-next" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_next_sha" --json > "$HOME/stable-upgrade-retry.json"
cmp "$HOME/receipt-upgraded" "$kae_receipt"
ls -i "$kae_stable" | cmp - "$HOME/inode-upgraded"
cmp "$HOME/kae-next" "$kae_stable"
chmod 644 "$kae_stable"
"$HOME/kae-next" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_next_sha" --json > "$HOME/stable-mode-repair.json"
test -x "$kae_stable"
cmp "$HOME/kae-next" "$kae_stable"
chmod 4755 "$kae_stable"
"$HOME/kae-next" __install --yes --source-kind local_build --destination "$kae_stable" --expected-sha256 "$kae_next_sha" --json > "$HOME/stable-setid-repair.json"
test ! -u "$kae_stable"
test -x "$kae_stable"
cmp "$HOME/kae-next" "$kae_stable"
```

## Smoke Checks (built binary, isolated env)

**Every code block in this file assumes `. scripts/smoke-env.sh` is already in
effect in the current shell.** They seed fixtures by writing to whatever `$HOME` and
`$XDG_*` path the surface under test reads — kae's own `config.toml` and `state.json`,
a tool's credential file, an identity file such as `~/.claude.json` or
`~/.gemini/google_accounts.json`, `~/.gitconfig` — so the list is as long as the
sections are, and the rule is per block, not per file: **anything a block writes, it
overwrites for real if the preamble is not live.** Re-running an old section means
sourcing the preamble first — and sourcing it again mid-section starts a *new* temp
HOME, discarding the accounts the earlier blocks of that section set up.

All smoke checks run against a temp HOME. On Linux this isolates every
credential path. **On macOS it does not isolate the keychain-backed tools
(claude, cursor)**: those adapters always select a keychain driver and the
`security` CLI ignores `$HOME`, so their capture/switch/login against a temp
HOME still read — and switch **writes** — the real login keychain item. The
block below is therefore safe on both platforms only because it sets **two**
things, and it sets them in its own first lines rather than leaving them to a
reader: `KAE_CLAUDE_DRIVER=file` (claude's live credential → the file-patch
driver, so the whole capture/switch round-trip closes on `.credentials.json`;
see [ADAPTERS.md](ADAPTERS.md) "File-driver override") **and** `[security]
secret_backend = "file"` (kae's own snapshot store → file backend, not the
`kagikae` keychain). Neither alone is enough: the driver override still leaves
`kae add` writing the captured payload to the `kagikae` keychain item, which
prompts a macOS authorization dialog. The `secret_backend` line has to be
written **before the first `kae add`**, which is why the block writes its own
`config.toml` instead of taking what `kae init` leaves.

opencode and agy switching are stopped on every platform ([ADAPTERS.md](ADAPTERS.md)
§ OpenCode, § Antigravity CLI), so the block asserts the refusal instead of a
switch: `kae doctor opencode` and `kae doctor agy` exit `0` with an `unsupported`
warning, `kae add` and `kae use` exit `5`, and the seeded `auth.json` and agy
credential file are unchanged (agy's refusal does no IO, so it never reaches the
keychain). It then disables both in its config for the same reason it disables
cursor off macOS.

cursor is darwin-only, so it cannot be live-switched safely in a smoke run at
all (Linux reports it unsupported, macOS would touch the real keychain) —
verify cursor on the real machine only. Off macOS the block asserts that report
instead — `kae doctor cursor` exits `1` with an `unsupported` error, as
[CLI.md](CLI.md) § Exit Codes has `doctor` do for any error-severity finding —
and then disables cursor in its config, so the later `kae doctor --json` lines
check the tools that platform supports rather than fail on that known gap.

A shared claude switch copies the saved login only where kae cannot enroll a
managed login, Linux included; on macOS it points the user settings at the
account's managed login ([CLI.md](CLI.md) § kae use Semantics), which only a
browser relogin enrolls and this block cannot. `unless_macos` therefore runs the
claude switches, the profile switches that include claude and the rollback of
that switch only off macOS, and on macOS the block asserts the refusal (exit
`10`, `managed_login_required`) instead. The macOS switch by reference stays
with the unit tests; its live check is open work in [ROADMAP.md](ROADMAP.md)
§ Per-account credential store convergence.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh          # HOME + every root paths.Resolve reads; the script says why
export KAE_CLAUDE_DRIVER=file   # claude's live credential -> file driver, never the keychain
unset COPILOT_HOME CLAUDE_CONFIG_DIR CODEX_HOME CLAUDE_SECURESTORAGE_CONFIG_DIR
                                # each of these outranks the temp HOME, so a smoke run with
                                # one still set patches the real config
unless_macos() { [ "$(uname)" = Darwin ] || "$@"; }
                                # runs a shared claude switch only where it copies the saved
                                #   login: on macOS it needs a managed login (below)

# kae's own snapshot store -> file backend. This must be written BEFORE the first
# `kae add`: the config `kae init` writes puts captured payloads in the `kagikae`
# keychain item, which prompts for authorization on macOS.
mkdir -p "$XDG_CONFIG_HOME/kagikae"
printf '# comment kept to prove the config writer preserves it\nversion = 1\n[security]\nsecret_backend = "file"\nbackup_keep = 30\n' \
  > "$XDG_CONFIG_HOME/kagikae/config.toml"

# Fixtures. Each is a file some adapter reads; the surfaces below capture from them.
mkdir -p "$HOME/.claude" "$HOME/.codex" "$HOME/.copilot" "$XDG_DATA_HOME/opencode" "$HOME/.gemini/antigravity-cli"
printf '{"claudeAiOauth":{"accessToken":"tok-A","refreshToken":"r-A","expiresAt":9999999999999}}' \
  > "$HOME/.claude/.credentials.json"
printf '{"oauthAccount":{"emailAddress":"you@example.com","accountUuid":"u-1"}}' \
  > "$HOME/.claude.json"
printf '{"tokens":{"access_token":"a-1","refresh_token":"r-1","account_id":"acct-1"}}' \
  > "$HOME/.codex/auth.json"
printf 'model = "gpt-5"\n' > "$HOME/.codex/config.toml"
printf '{"openai":{"type":"oauth","refresh":"r-main","access":"a-main"},"other":{"type":"api","key":"sk-other"}}' \
  > "$XDG_DATA_HOME/opencode/auth.json"
printf '// managed automatically\n{\n  "trustedFolders": ["/w"],\n  "lastLoggedInUser": {"host":"h","login":"a"},\n  "loggedInUsers": [{"host":"h","login":"a"}]\n}\n' \
  > "$HOME/.copilot/config.json"
printf 'opaque-agy-main' > "$HOME/.gemini/antigravity-cli/credentials.enc"

/tmp/kae init
{ /tmp/kae doctor opencode --json > "$TMPDIR/doctor-opencode.json"; test $? -eq 0 && grep -q '"code": "unsupported"' "$TMPDIR/doctor-opencode.json"; }
                                                # assert: 0, opencode `unsupported` as a warning on every platform
{ /tmp/kae add --no-login opencode main --json; test $? -eq 5; }
{ /tmp/kae use opencode main --json; test $? -eq 5; }
                                                # assert: both refuse as unsupported
grep -c '"r-main"' "$XDG_DATA_HOME/opencode/auth.json"  # assert: 1 — auth.json untouched
{ /tmp/kae doctor agy --json > "$TMPDIR/doctor-agy.json"; test $? -eq 0 && grep -q '"code": "unsupported"' "$TMPDIR/doctor-agy.json"; }
                                                # assert: 0, agy `unsupported` as a warning on every platform
{ /tmp/kae add --no-login agy main --json; test $? -eq 5; }
{ /tmp/kae use agy main --json; test $? -eq 5; }
                                                # assert: both refuse as unsupported
grep -c 'opaque-agy-main' "$HOME/.gemini/antigravity-cli/credentials.enc"
                                                # assert: 1 — the credential file untouched
printf '[tools.opencode]\nenabled = false\n[tools.agy]\nenabled = false\n' >> "$XDG_CONFIG_HOME/kagikae/config.toml"
                                                # opencode and agy switching are stopped; doctor
                                                #   below then checks the tools that still switch
[ "$(uname)" = Darwin ] || { /tmp/kae doctor cursor --json > "$TMPDIR/doctor-cursor.json"; test $? -eq 1 && grep -q '"code": "unsupported"' "$TMPDIR/doctor-cursor.json"; }
                                                # assert off macOS: 1, cursor `unsupported`
[ "$(uname)" = Darwin ] || printf '[tools.cursor]\nenabled = false\n' >> "$XDG_CONFIG_HOME/kagikae/config.toml"
                                                # off macOS: doctor below then checks only
                                                #   the tools this platform supports
/tmp/kae doctor --json
/tmp/kae status --json
/tmp/kae version --format json

# --- capture and switch, one tool at a time -------------------------------
/tmp/kae add --no-login claude main             # reports "driver: claude-file-patch"
/tmp/kae profile set main claude main           # README: register -> profile -> first switch
unless_macos /tmp/kae use main --json
unless_macos grep -q '"active_profile": "main"' "$XDG_STATE_HOME/kagikae/state.json" # assert: profile selected
unless_macos /tmp/kae use claude main --dry-run # both output forms of the preview
unless_macos /tmp/kae use claude main --dry-run --json   # json-pointer action, no keychain
unless_macos /tmp/kae use claude main --json
test ! -e "$HOME/.claude/settings.json" || ! grep -q CLAUDE_SECURESTORAGE_CONFIG_DIR "$HOME/.claude/settings.json"
                                                # assert: no switch wrote a settings reference
[ "$(uname)" != Darwin ] || { /tmp/kae use claude main --json; test $? -eq 10; }
                                                # assert on macOS: 10 (managed_login_required)
/tmp/kae backup list --json
unless_macos /tmp/kae rollback

/tmp/kae add --no-login codex main --json
/tmp/kae use codex main --json

/tmp/kae add --no-login copilot main --json
/tmp/kae use copilot main --json
head -1 "$HOME/.copilot/config.json" | grep '^//'       # assert: the leading JSONC comment
                                                        #   survives the pointer patch
grep -c '"/w"' "$HOME/.copilot/config.json"             # assert: 1 — trustedFolders survive

/tmp/kae doctor --json                          # copilot checks present

# --- run: the auth transaction, per-command env, the global isolated home ---
unless_macos /tmp/kae run -s claude main -- /usr/bin/true   # auth transaction + restore
echo sk-test | /tmp/kae env set claude ci ANTHROPIC_API_KEY
/tmp/kae env list --json
/tmp/kae run --env claude ci -- /usr/bin/env | grep -c '^ANTHROPIC_API_KEY='   # assert: 1
test "$(env | grep -c '^ANTHROPIC_API_KEY=')" -eq 0   # assert: the child saw it, this shell
                                                #   does not. Wrapped in `test` because a bare
                                                #   `grep -c` here inverts: it exits 1 when the
                                                #   count is the correct 0, and 0 on the leak
                                                #   this line exists to catch
/tmp/kae run -i claude main -- /usr/bin/true    # global isolated home, no live-store lock or mutation

# --- profiles, and what a bare `kae use` resolves --------------------------
/tmp/kae profile set side claude main
/tmp/kae profile set side codex main
unless_macos /tmp/kae use main --json           # profile form
/tmp/kae use --json; test $? -eq 64             # assert: 64 — a bare `kae use` resolves
                                                #   default_profile, which is not set yet
/tmp/kae profile default main
/tmp/kae use --json                             # now resolves; re-run: "changed": false
KAE_PROFILE=side /tmp/kae use --json            # env resolution
/tmp/kae use --auto --quiet                            # prints nothing on success
/tmp/kae profile default                        # prints the current default
/tmp/kae profile save snapshot                  # from the active accounts
/tmp/kae mise init --profile main               # preview, no write
/tmp/kae mise init --profile main --auto        # preview: [hooks.enter] kae use --auto --quiet

# --- pin: binds the CURRENT directory, so run it inside the temp HOME ------
# `kae pin` also writes a $GIT_COMMON_DIR/info/exclude entry, which is why this is a
# throwaway repository and never this checkout.
P="$HOME/code/side-project"; mkdir -p "$P"; cd "$P"; git init -q .
FRAG=.config/mise/conf.d/kagikae.toml
ISO="$XDG_DATA_HOME/kagikae/isolation"

/tmp/kae pin side                               # DEFAULT IS SHARED (-s), not isolated;
                                                #   docs/CLI.md § kae pin is normative
grep -c 'codex/shared' "$FRAG"                  # assert: 1 — CODEX_HOME points at
                                                #   isolation/<pin-id>/codex/shared/
grep -c 'CLAUDE_SECURESTORAGE_CONFIG_DIR' "$FRAG"   # assert: 1 — a bind exports the pair,
                                                #   config dir and per-account credential store
test -L "$ISO"/*/codex/shared/config.toml       # assert: config.toml symlinked from ~/.codex
test -f "$ISO"/*/codex/shared/auth.json         # assert: auth.json private-copied, not linked
/tmp/kae pin side                               # assert: idempotent (regenerated, no error)

/tmp/kae pin -i side                            # isolated: full isolation, no symlinks
grep -c 'codex/isolated/main/config' "$FRAG"    # assert: 1
test -f "$ISO"/*/codex/isolated/main/config/auth.json   # assert: credential private-copied.
                                                #   POSITIVE CONTROL for the line below: with
                                                #   no isolated store the `find` there expands
                                                #   to nothing and its `test -z` passes for a
                                                #   store that was never created
test -z "$(find "$ISO"/*/codex/isolated -type l)"   # assert: no symlinks in isolated mode.
                                                #   Scoped to the isolated store on purpose:
                                                #   `kae unpin` and a mode switch both leave
                                                #   the previous store in place, so a search
                                                #   of the whole tree finds the shared bind's
                                                #   config.toml link and fails for the wrong
                                                #   reason (measured while writing this block)

# `-s` switches back. Placed after the isolated bind on purpose: run while the
# directory is already shared it proves only that the flag parses, since a build
# that ignored `-s` would look identical.
/tmp/kae pin -s side
grep -c 'codex/shared' "$FRAG"                  # assert: 1 — the bind really moved back
/tmp/kae pin -i side                            # isolated again for the re-bind case below
grep -c 'codex/isolated/main/config' "$FRAG"    # assert: 1

# `kae pin <tool> <account>` re-binds ONE tool and takes an **account**, not a profile.
/tmp/kae add --no-login codex side --json       # so capture the account first
/tmp/kae pin codex side
grep -c 'codex/isolated/side/config' "$FRAG"    # assert: 1 — the codex entry moved
grep -c 'claude/isolated/main/config' "$FRAG"   # assert: 1 — and claude did NOT. Match the
                                                #   whole path, not the bare word `claude`:
                                                #   the fragment names the tool three times
                                                #   whatever it is bound to, so `grep -c claude`
                                                #   reads as a pass even when claude moves too
/tmp/kae unpin                                  # removes only the block

# The legacy overlay-mode block still warns (internal/cmd/pin.go), so it still needs a case.
printf '# Directory-scoped overlay mode (legacy)\n[env]\n' > .mise.toml
/tmp/kae pin side 2>&1 | grep -c 'legacy overlay-mode block'   # assert: 1 — migration hint
rm -f .mise.toml
/tmp/kae unpin
cd - >/dev/null

# --- account and profile lifecycle (comment-preserving config writer) ------
# Ordering matters: nothing here may remove an account a later line needs.
/tmp/kae account rm claude main; test $? -eq 10 # assert: 10 — active, and no --force
/tmp/kae use -i claude main
/tmp/kae account rm claude main --force; test $? -eq 10
                                                # assert: global isolation is never bypassed
unless_macos /tmp/kae use -s claude main        # explicit isolation teardown
/tmp/kae profile set dev codex side             # a profile that references the account
/tmp/kae account rename codex side side2 --json
grep -c side2 "$XDG_CONFIG_HOME/kagikae/config.toml"   # assert: >=1 — the profile ref moved
/tmp/kae profile default dev                    # sets default_profile
/tmp/kae profile rm dev; test $? -eq 10         # assert: 10 — it is the default, no --force
/tmp/kae profile rm dev --force                 # --force takes it, and the default with it
test "$(grep -c '^default_profile' "$XDG_CONFIG_HOME/kagikae/config.toml")" -eq 0
                                                # assert: default_profile is cleared when the
                                                #   profile it named is removed
/tmp/kae profile set dev codex side2            # re-create it for the other removal path
/tmp/kae profile unset dev codex                # unsetting the last mapping removes the profile
test "$(grep -c '^\[profiles\.dev' "$XDG_CONFIG_HOME/kagikae/config.toml")" -eq 0
                                                # assert: and the profile table went with it
/tmp/kae profile default main                   # a default again for the lines below
/tmp/kae account rm codex side2 --force --json  # drops the account and its profile refs
/tmp/kae account rm codex ghost; test $? -eq 7  # assert: 7 (not_found)
grep -c '# comment kept to prove' "$XDG_CONFIG_HOME/kagikae/config.toml"
                                                # assert: 1 — comments and unrelated keys
                                                #   survived every edit above
/tmp/kae switch x y; test $? -eq 64             # assert: 64 + a replacement pointer
EDITOR=true /tmp/kae edit                       # validate round-trip
/tmp/kae status --json                          # has "profiles"; "pinned" is null here, the
                                                #   directory above having been unpinned
```

**Every line must exit `0`**, including the `<cmd>; test $? -eq <n>` ones — those
carry the exit code the surface promises instead of printing it for a reader to
eyeball, so the line as a whole succeeds while the command in it does not. Every
line asserting a `grep -c` of **zero** is wrapped in `test` rather than left bare,
because a bare `grep -c` inverts there: it exits `1` on the correct answer and `0`
on the failure it is looking for. No count of such lines is given deliberately:
this paragraph has twice stated one that the next edit to the block falsified,
the second time inside the very commit that was correcting the first.

**Run it with `bash scripts/smoke-run.sh '## Smoke Checks'`, not by hand.** Every
hand-written harness for this file has leaked, and the leaks write to the machine
rather than failing. That script's header is normative for what it isolates and
what it cannot; do not restate the mechanism here, which is how the copy in
`AGENTS.md` came to name four of the eight cleared variables. Two consequences are
worth knowing before you read a green run, because they bound what it proves: the
macOS login keychain ignores `$HOME` and so is **not** isolated by anything, and
the leak detector sees the checkout only. `mise run check` runs
`scripts/smoke-run-selftest.sh`, so those guards are checked rather than asserted.

**What this block does not cover, said because a green run reads as if it did.**
`KAE_CLAUDE_DRIVER=file` is what makes it safe on macOS, and it keeps claude's
credential in a JSON-pointer file — so claude's **per-directory keychain
service-name derivation is never reached**, and no keychain **write** happens
anywhere in the block (measured with a `security` shim on `PATH`: zero
`add-generic-password` / `delete-generic-password` attempts). It does **not**
follow that the block avoids `internal/keychain`. `kae doctor --json` and
`kae status --json` probe cursor and codex through it (agy's refusal does no IO),
and the `security` CLI ignores `$HOME` — so the block still reads the operator's
*real* login keychain (the read count was measured before agy's refusal and is not
restated). cursor especially is only ever **read** here and
never switched, so a green run says nothing about switching it; that stays with
the unit tests over the darwin sim and the optional real-machine checks in
[ACCEPTANCE.md](ACCEPTANCE.md) § Optional account-combination checks.

Enter-hook firing (`mise init --auto --write`) needs a live mise:
`mise settings experimental=true` (hooks are experimental; the global config
this writes must itself be `mise trust`-ed), `mise trust` on the project
`.mise.toml`, and a shell with `mise activate`. In a temp-HOME smoke, point
`ZDOTDIR` at a temp dir whose `.zshrc` exports PATH and evals
`mise activate zsh`, then run `zsh -i -c 'cd <project> && true'` from a
neutral directory (the repo's own untrusted mise.toml otherwise aborts
hook-env) and assert `kae use --auto --quiet` fired and that re-entry adds no backup.

## Automatic selection and diagnostic lists

Run through `bash scripts/smoke-run.sh '## Automatic selection and diagnostic lists'`.
This exercises the built parser, retained selection, explicit teardown and mixed
metadata/config diagnostics with file-backed synthetic credentials.

Command-handler acceptance controls: `TestDiagnosticListRecoveryGuidance` checks
problem-specific stderr advice, JSON shape and secret-bearing entries for both
lists; `TestDiagnosticListsSeparateConfigFromCompleteness` retains readable rows
with an unavailable backend. `TestDoctorRecoveryGuidanceDelivery` checks global
stale/expiring advice in text and JSON; `TestDoctorReportsStaleBoundDirectoryCredential`
checks the bound target. `TestRecoveryWithoutLoginSupport` retains the unsupported
login refusal and checks manual-login prerequisites. The wrong/unknown-account
controls remain `TestReloginDoesNotFileAnotherAccountsLoginUnderThisAccount` and
`TestReloginDoesNotClaimAnAccountItNeverAttributed`; `TestQuietBareUseStillWarns`
checks warning delivery under quiet mode. These use temporary HOME/XDG fixtures
and the guarded subprocess seams described in § Standard Suite.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
export KAE_CLAUDE_DRIVER=file
unset CLAUDE_CONFIG_DIR CLAUDE_SECURESTORAGE_CONFIG_DIR CODEX_HOME KAE_PROFILE
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$HOME/.claude"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf '{"claudeAiOauth":{"accessToken":"main-token","refreshToken":"main-refresh","expiresAt":9999999999999}}' > "$HOME/.claude/.credentials.json"
printf '{"oauthAccount":{"emailAddress":"you@example.com","accountUuid":"main"}}' > "$HOME/.claude.json"
/tmp/kae add --no-login claude main
printf '{"claudeAiOauth":{"accessToken":"side-token","refreshToken":"side-refresh","expiresAt":9999999999999}}' > "$HOME/.claude/.credentials.json"
printf '{"oauthAccount":{"emailAddress":"you@example.com","accountUuid":"side"}}' > "$HOME/.claude.json"
/tmp/kae add --no-login claude side
/tmp/kae profile set main claude main
/tmp/kae profile default main
printf '2\n' | /tmp/kae completion zsh --install
cp "$XDG_CONFIG_HOME/mise/conf.d/kagikae.toml" "$HOME/completion-before"
/tmp/kae use -i claude side
/tmp/kae use --auto --json > "$HOME/auto.json"
go run ./scripts/release-smoke/storecheck auto-report "$HOME/auto.json"
/tmp/kae use --auto --quiet
/tmp/kae use -s -P main
cmp "$HOME/completion-before" "$XDG_CONFIG_HOME/mise/conf.d/kagikae.toml"
/tmp/kae backup list --json > "$HOME/list.json"
go run ./scripts/release-smoke/storecheck backup-report "$HOME/list.json"
printf '[broken' > "$XDG_CONFIG_HOME/kagikae/config.toml"
/tmp/kae backup list --json > "$HOME/config-warning.json"
go run ./scripts/release-smoke/storecheck config-warning-report "$HOME/config-warning.json"
printf 'invalid secret-sentinel' > "$XDG_STATE_HOME/kagikae/backups/secret-sentinel.json"
rc=0; /tmp/kae backup list --json > "$HOME/incomplete.json" || rc=$?; test "$rc" -eq 1
go run ./scripts/release-smoke/storecheck incomplete-report "$HOME/incomplete.json"
/tmp/kae preservation list --json > "$HOME/preservations.json"
go run ./scripts/release-smoke/storecheck preservation-report "$HOME/preservations.json"
rc=0; /tmp/kae backup list > "$HOME/list.txt" 2> "$HOME/list.err" || rc=$?; test "$rc" -eq 1
test -s "$HOME/list.txt"
grep -q 'check the selected config file' "$HOME/list.err"
grep -q 'docs/DATA-MODEL.md' "$HOME/list.err"
! grep -q 'secret-sentinel' "$HOME/list.txt" "$HOME/list.err"
mkdir -p "$XDG_STATE_HOME/kagikae/preservations"
printf 'invalid secret-sentinel' > "$XDG_STATE_HOME/kagikae/preservations/secret-sentinel.json"
rc=0; /tmp/kae preservation list > "$HOME/preservation.txt" 2> "$HOME/preservation.err" || rc=$?; test "$rc" -eq 1
grep -q 'docs/DATA-MODEL.md' "$HOME/preservation.err"
! grep -q 'secret-sentinel' "$HOME/preservation.txt" "$HOME/preservation.err"

```

## Lead time, inventory freshness and bound directories

All three are read-only reporting, so the whole block runs against a temp HOME with
the file driver and the file backend — no real `$HOME`, no real keychain. Deadlines
are computed from `date +%s` so the fixtures stay valid whenever this is re-run.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
mkdir -p "$HOME/.claude" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME"
export KAE_CLAUDE_DRIVER=file
/tmp/kae init
printf 'default_profile = "main"\n[security]\nsecret_backend = "file"\n[profiles.main]\naccounts = { claude = "main" }\n' \
  > "$XDG_CONFIG_HOME/kagikae/config.toml"
NOW=$(date +%s); SOON=$(( (NOW + 3*86400) * 1000 )); FAR=$(( (NOW + 60*86400) * 1000 ))
# expiresAt is the access token (rolls forward, routinely in the past in a snapshot);
# refreshTokenExpiresAt is the login's absolute expiry and is the deadline kae judges.
cred() { printf '{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1577836800000,"refreshTokenExpiresAt":%s}}' "$1" \
  > "$HOME/.claude/.credentials.json"; }

# --- A. the three bands, on account snapshots ---
cred "$SOON";            /tmp/kae add --no-login claude soon      # login expires in 3 days
cred "$FAR";             /tmp/kae add --no-login claude healthy   # 60 days out
cred 1609459200000;      /tmp/kae add --no-login claude dead      # expired in 2021
/tmp/kae doctor claude --json > "$HOME/A.json"; test $? -eq 0
                                                            # assert: exit 0 — a warn
                                                            #  never fails. Taken from
                                                            #  the call above rather than
                                                            #  a second run of it
grep -q '"code": "credential_expiring"' "$HOME/A.json"      # assert: "soon" is reported,
grep -qF 'snapshot \"soon\" needs an interactive re-login in' "$HOME/A.json"
grep -q 'kae add --restore claude soon' "$HOME/A.json"      #  named with its remedy
grep -qE 'needs an interactive re-login in [0-9]+ day' "$HOME/A.json"
                                                            #  and with its day count
grep -qF 'snapshot \"dead\" is stale' "$HOME/A.json"           # assert: credential_stale
test "$(grep -c healthy "$HOME/A.json")" -eq 0              # assert: NO credential_* check
                              #   for "healthy" — the notice must be silent for most of a
                              #   login's life, or it is wallpaper. The four greps above
                              #   are this line's positive control: an empty report would
                              #   satisfy a lone absence check

# --- B. the inventory column (ls / accounts / status) ---
cd "$HOME"                             # bare ls also lists places from cwd: not the checkout
/tmp/kae ls --no-color > "$HOME/B.txt"
grep -qE '^claude +dead .+saved login stale( {2,}.*)?$'     "$HOME/B.txt"   # assert: a Credential
grep -qE '^claude +healthy .+ ok( {2,}.*)?$'                "$HOME/B.txt"   #   column reading
grep -qE '^claude +soon .+[0-9]+ day\(s\) left( {2,}.*)?$'  "$HOME/B.txt"   #   these three
grep -qE '^Tool +Account +Active +Credential$' "$HOME/B.txt"   # assert: piped default has
                                                                     #   no Identity / Driver
/tmp/kae ls --full --no-color > "$HOME/B-full.txt"
grep -qE '^Tool +Account +Identity +Active +Driver +Credential$' "$HOME/B-full.txt"
/tmp/kae accounts --no-color > "$HOME/B-acc.txt"
grep -qE '^Tool +Account +Active +Credential +Captured$' "$HOME/B-acc.txt"
/tmp/kae accounts -f --no-color > "$HOME/B-acc-full.txt"   # assert: -f puts both back
grep -qE '^Tool +Account +Identity +Active +Driver +Credential +Captured$' "$HOME/B-acc-full.txt"
/tmp/kae ls --json > "$HOME/B.json"
grep -q '"schema_version": 1' "$HOME/B.json"                 # assert: schema_version still 1
test "$(grep -c '"credential"' "$HOME/B.json")" -eq 3        # assert: each row has additive
test "$(grep -c '"relogin_by"' "$HOME/B.json")" -eq 3        #   credential + relogin_by
grep -q '"relogin_by": "2021-01-01T00:00:00Z"' "$HOME/B.json"
test "$(grep -c '"relogin_by": "2020-01-01' "$HOME/B.json")" -eq 0
                              # assert: relogin_by is the *login* deadline
                              #   (refreshTokenExpiresAt), not expiresAt. "dead" is the
                              #   row that separates them: its refreshTokenExpiresAt is
                              #   2021-01-01 and its expiresAt 2020-01-01, so the pair
                              #   above pins the field from both sides. The absence half
                              #   cannot carry this alone — anchored on a date no fixture
                              #   uses it passes while testing nothing, measured here on
                              #   2026-08-09 by mutating it to 1999-01-01 and watching it
                              #   stay green

# --- C. a bound directory's own credential (the sweep) ---
cred "$FAR"; /tmp/kae add --no-login claude main
P="$HOME/project"; mkdir -p "$P"; P=$(cd "$P" && pwd -P); cd "$P"
/tmp/kae pin main
# The bound copy is the ACCOUNT's store, not a per-directory one: since the per-account
# credential store, every directory bound to claude/main reads credstore/claude/<account>/.
# This line used to `find` under isolation/<pinID>/, where a claude credential has not
# lived since that split — and `find` exits 0 when it matches nothing, so the variable
# went empty, the write below failed for an unrelated reason, and the case stopped
# testing its own subject without ever going red on the count.
CS="$XDG_DATA_HOME/kagikae/credstore/claude/main/.credentials.json"
test -f "$CS"                                        # assert: and that is where it is
/tmp/kae doctor --json > "$HOME/C1.json"
test "$(grep -c 'bound to' "$HOME/C1.json")" -eq 0   # assert: NO bound-credential check
                                                     #   while the copy is healthy
printf '{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1577836800000,"refreshTokenExpiresAt":1609459200000}}' > "$CS"
/tmp/kae doctor --json > "$HOME/C2.json"
grep -q "the claude credential bound to $P is stale" "$HOME/C2.json"
                              # assert: credential_stale, naming the bound directory
grep -q "cd $P && kae relogin claude" "$HOME/C2.json"
                              # assert: the remedy is a login *in that directory*. NOT
                              #   `kae pin` / `kae add`, which land where nothing reads
test "$(grep -c 'kae pin' "$HOME/C2.json")" -eq 0
grep -qF 'snapshot \"dead\" is stale' "$HOME/C2.json"   # assert: the healthy claude/main
test "$(grep -cF 'snapshot \"main\"' "$HOME/C2.json")" -eq 0
                              #   snapshot is not reported alongside it — the "dead"
                              #   line is the positive control for that absence
/tmp/kae unpin
/tmp/kae doctor --json > "$HOME/C3.json"
test "$(grep -c 'bound to' "$HOME/C3.json")" -eq 0   # assert: silent again — unpin keeps
                              #   the store on purpose, so nothing points at it and
                              #   "bound to" would lie

# --- D. kae pin still writes a real store path in both modes (modeStoreDir) ---
cd "$P" && /tmp/kae pin main
SD=$(sed -n 's/^CLAUDE_CONFIG_DIR *= *"\(.*\)"/\1/p' .config/mise/conf.d/kagikae.toml)
printf '%s' "$SD" | grep -q '/claude/shared$'   # assert: shared mode names its own dir
test -d "$SD"                                   # assert: and the directory exists
cd "$P" && /tmp/kae pin -i main
SD=$(sed -n 's/^CLAUDE_CONFIG_DIR *= *"\(.*\)"/\1/p' .config/mise/conf.d/kagikae.toml)
printf '%s' "$SD" | grep -q '/claude/isolated/main/config$'
test -d "$SD"
```

**PASSED 2026-07-31** on the pre-release binaries: A, B, C and D as asserted.
Re-run 2026-09-30 through `scripts/smoke-run.sh` after the accounts table gained
its trailing Limit column, which the B asserts now allow: every line exited 0.

Two things this block deliberately pins, because each is a failure that looks like
success:

- **`credential_expiring` must be silent for a healthy login and must fire for a
  closing one.** Both halves matter and each has been shipped wrong once: v0.15.0
  fired for every claude account (a threshold read against the wrong quantity) and
  v0.15.1 fired for none of them (over-corrected). The `healthy` and `soon` fixtures
  in §A are the pair that pins it. See the claude row in "Upstream Behaviour
  Assumptions" for what the deadline actually is.
- **The unpinned case must be silent.** `kae unpin` keeps the store, so the
  breadcrumb still names the directory — reporting its credential would name a
  directory that is not bound and a remedy that lands where nothing reads. The
  sweep therefore reads the mise **fragment**, not the store tree.

## kae open and the kae cd shell function

`kae cd` exists only as the shell function that `kae completion <shell>` prints, and
`kae open` must degrade without a file manager, so both are checked with the built
binary named `kae` first on `PATH` and the function defined the way an rc file
defines it. Nothing here launches Finder: the opener check runs with a `PATH` that
holds only `kae` and `git`. Read-only against kae's state, so no config is written.

```bash
. scripts/smoke-env.sh
KB=$(mktemp -d "$TMPDIR/kae-bin.XXXXXXXX"); go build -o "$KB/kae" . ; test -x "$KB/kae"
export KAE_CLAUDE_DRIVER=file
unset COPILOT_HOME CLAUDE_CONFIG_DIR CODEX_HOME CLAUDE_SECURESTORAGE_CONFIG_DIR
GB=$(mktemp -d "$TMPDIR/kae-git.XXXXXXXX"); ln -s "$(command -v git)" "$GB/git"
export PATH="$KB:$PATH"
test "$(command -v kae)" = "$KB/kae"
eval "$(kae completion bash)"
test "$(type -t kae)" = function
R="$HOME/my repo"; mkdir -p "$R/.claude" "$R/sub dir/deep"; R=$(cd "$R" && pwd -P); git -C "$R" init -q
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$XDG_DATA_HOME/kagikae"
cd "$R/sub dir/deep"; kae cd repo; rc=$?; test "$rc" -eq 0 && test "$PWD" = "$R"
cd "$R/sub dir/deep"; kae cd claude --project; rc=$?; test "$rc" -eq 0 && test "$PWD" = "$R/.claude"
cd "$R/sub dir/deep"; kae cd claude --project --root; rc=$?; test "$rc" -eq 0 && test "$PWD" = "$R"
cd "$R/sub dir/deep"; kae cd pin 2>"$HOME/pin.err"; rc=$?; test "$rc" -eq 7 && test "$PWD" = "$R/sub dir/deep" && test -s "$HOME/pin.err"
cd "$R/sub dir/deep"; kae cd </dev/null 2>"$HOME/none.err"; rc=$?; test "$rc" -eq 64 && test "$PWD" = "$R/sub dir/deep" && test -s "$HOME/none.err"
cd "$R/sub dir/deep"; kae cd kae </dev/null 2>"$HOME/many.err"; rc=$?; test "$rc" -eq 64 && test "$PWD" = "$R/sub dir/deep" && grep -q 'kae cd kae --at 1' "$HOME/many.err"
cd "$R/sub dir/deep"; kae cd repo --pick </dev/null 2>"$HOME/pick.err"; rc=$?; test "$rc" -eq 64 && test "$PWD" = "$R/sub dir/deep" && grep -q 'kae cd repo --pick needs a terminal' "$HOME/pick.err"
cd "$R/sub dir/deep"; command kae cd repo 2>"$HOME/nofn.err" >"$HOME/nofn.out"; rc=$?; test "$rc" -eq 64 && grep -qF 'cd "$(kae ls repo --current)"' "$HOME/nofn.err" && test ! -s "$HOME/nofn.out" && test "$PWD" = "$R/sub dir/deep"
cd "$R"; rmdir "$R/.claude"; mkdir -p "$HOME/.claude"; kae cd claude --project </dev/null 2>"$HOME/gone.err"; rc=$?; test "$rc" -eq 64 && test "$PWD" = "$R" && grep -q 'has no current place here' "$HOME/gone.err"
cd "$R/sub dir/deep"; PATH="$KB:$GB" kae open repo >"$HOME/open.out" 2>"$HOME/open.err"; rc=$?; test "$rc" -eq 0 && test "$(cat "$HOME/open.out")" = "$R" && test -s "$HOME/open.err"
cd "$R/sub dir/deep"; PATH="$KB:$GB" command -v open xdg-open >/dev/null; test $? -ne 0
kae completion bash >"$HOME/withfunc.bash"; test "$(grep -c '^function kae {' "$HOME/withfunc.bash")" -eq 1
kae completion bash --no-function >"$HOME/nofunc.bash"; rc=$?; test "$rc" -eq 0 && test -s "$HOME/nofunc.bash" && test "$(grep -c '^function kae {' "$HOME/nofunc.bash")" -eq 0
printf '%s\n' 'shopt -s expand_aliases' "alias kae='kae --no-color'" 'eval "$(command kae completion bash)" || exit 9' 'complete -p kae >/dev/null || exit 8' 'cd "$1" && \kae cd repo && test "$PWD" = "$2"' >"$HOME/alias.bash"
env -i HOME="$HOME" PATH="$KB:$GB:/bin" bash --noprofile --norc "$HOME/alias.bash" "$R/sub dir/deep" "$R"
env -i HOME="$HOME" PATH="$KB:$GB:/bin" bash --noprofile --norc -c 'eval "$(kae completion bash --no-function)"; test "$(type -t kae)" != function || exit 1; command kae cd repo >/dev/null 2>&1; rc=$?; test "$rc" -eq 64'
command -v zsh >/dev/null && env -i HOME="$HOME" PATH="$KB:$GB:/bin:/usr/bin" zsh -f -c "eval \"\$(kae completion zsh)\"; cd '$R/sub dir/deep'; kae cd repo && test \"\$PWD\" = '$R' && cd '$R/sub dir/deep' && kae cd pin 2>/dev/null; rc=\$?; test \$rc -eq 7 && test \"\$PWD\" = '$R/sub dir/deep'"
```

`kae cd pin` exits `7` here because nothing is bound in the fixture HOME, so the
pin group has no place to offer; with a bound directory elsewhere it would list it
and exit `64`, which is what the missing-`.claude` line checks for the claude group.

`scripts/smoke-run.sh` judges a line by its last command, so each line captures
the exit code as `rc` and chains every assertion after it with `&&`; a `test $? …`
in the middle of a line would be discarded.

The lines that expect a candidate list redirect stdin from `/dev/null`: with a terminal
on stdin `kae cd` opens the picker instead of listing, so the redirect keeps the block
deterministic from an interactive shell.

The fixture directory has a space on purpose: the function quotes the path it
receives, and an unquoted `builtin cd -- $path` would split it and fail (or move
somewhere else). The alias line is there because the function is defined with
`function kae {`: the `kae() {` form is alias-expanded, and a user's `alias kae=…`
then breaks the whole eval. The opener check builds its `PATH` from `kae` and a
`git` symlink so `open` and `xdg-open` are absent whatever the host, and never
runs either.

## companion-auth surfaces

Companion-auth lockstep (`kae companion`, delivered per-directory by `kae pin`).
Smoke against a temp HOME with the file backend; the `exec()` token path needs
`mise trust` (the same step any pin fragment needs).

This is the one block that runs `mise`, and `scripts/smoke-run.sh`'s header is
normative for why that is isolated at all — mise finds config by walking up from
the current directory rather than through `$HOME`, so the runner's ceiling is what
keeps the operator's own mise config out of this. Do not answer a trust error here
by widening `trusted_config_paths`; the header says what that costs.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
export KAE_CLAUDE_DRIVER=file
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$HOME/.claude"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf '{"claudeAiOauth":{"accessToken":"tok-main"}}' > "$HOME/.claude/.credentials.json"
/tmp/kae add --no-login claude main
/tmp/kae profile set main claude main
# Canonical, because kae resolves /private/var/... on macOS while `mktemp -d` returns
# /var/... — an uncanonical $proj makes the fragment's paths and these greps disagree.
proj=$(cd "$(mktemp -d)" && pwd -P)
# This overwrites $HOME/.gitconfig, so an un-isolated shell loses the operator's real one.
printf '[alias]\n\tlol = log --oneline\n[user]\n\temail = real@personal.test\n' > "$HOME/.gitconfig"

/tmp/kae companion add main git email=you@example.com name=You
/tmp/kae companion add main kubectl KUBECONFIG="$HOME/.kube/main"
printf 'ghp_smoke\n' | /tmp/kae companion add main gh GH_TOKEN
/tmp/kae companion list > "$HOME/comp.txt"
grep -qE '^main +gh +GH_TOKEN=\(secret\)$' "$HOME/comp.txt"   # assert: never the value
grep -q 'GH_TOKEN = ""' "$XDG_CONFIG_HOME/kagikae/config.toml"
                              # assert: the knob is recorded with an empty value where
                              #   the secret would be — the positive control for the
                              #   absence below, which an unwritten config would satisfy
test "$(grep -c ghp_smoke "$XDG_CONFIG_HOME/kagikae/config.toml")" -eq 0
                              # assert: config.toml holds no token plaintext
test "$(/tmp/kae __companion-token main gh GH_TOKEN)" = ghp_smoke   # assert: helper path

cd "$proj" && /tmp/kae pin main                    # writes the fragment
F=.config/mise/conf.d/kagikae.toml
grep -q 'redactions = \["GH_TOKEN"\]' "$F"         # assert: the fragment declares it
grep -qF 'GH_TOKEN = "{{ exec(' "$F"               # assert: resolved at eval, not stored
grep -q '^GIT_CONFIG_GLOBAL = "' "$F"              # assert: paths, not contents
grep -q '^KUBECONFIG = "' "$F"
test "$(grep -c ghp_smoke "$F")" -eq 0             # assert: no token plaintext either
mise trust "$F"

test "$(mise exec -- git config --get user.email)" = you@example.com
                              # assert: the binding overrides the real ~/.gitconfig
test "$(mise exec -- git config --get alias.lol)" = "log --oneline"
                              # assert: and preserves the rest of it
test "$(mise exec -- sh -c 'echo $GH_TOKEN')" = ghp_smoke
                              # assert: the exec() knob resolves at eval time
test "$(git config --get user.email)" = real@personal.test
                              # assert: unpinned, this shell is unchanged

/tmp/kae doctor --json > "$HOME/D.json"
test "$(grep -c companion_missing "$HOME/D.json")" -eq 0   # assert: secrets are stored
grep -q companion_drift "$HOME/D.json"
                              # assert: companion_drift IS present here — the pin is not
                              #   active in this shell, so git resolves real@personal.test
                              #   rather than the bound you@example.com
mise exec -- /tmp/kae doctor --json > "$HOME/E.json"
grep -q '"schema_version"' "$HOME/E.json"                  # positive control for the next
test "$(grep -c companion_drift "$HOME/E.json")" -eq 0     # assert: gone under the pin
```

`companion_token_drift` is opt-in and needs a network call, so the temp-HOME
smoke does not exercise it (the `ghp_smoke` token is invalid, so `kae companion
add` records no `expected_login` — a gentle skip; unit tests cover the probe with
a faked `gh`). To check it on a real machine: `printf '<real-token>\n' | kae
companion add main gh GH_TOKEN` (records `expected_login` from `gh api user`),
then in the pinned dir `mise exec -- kae doctor --yes` reports a match, and
`kae doctor --yes` outside the pin reports the inactive-pin warn.

## per-worktree surfaces — the exclude file and `kae ls --pins`

What a bind leaves in a repository, and what lists it: `kae pin` records its
ignore rules in the repository's shared exclude file instead of a tracked
`./.gitignore` — for the fragment and for the `./.config/<tool>` store links —
and `kae ls --pins` lists every bound directory. Nothing here writes a tracked
file. Temp HOME, file driver, file backend — no real `$HOME`, no real keychain. The repositories are
built **inside the temp HOME**, so nothing here can dirty a real checkout.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
export KAE_CLAUDE_DRIVER=file
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$HOME/.claude"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf '{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":99999999999999}}' \
  > "$HOME/.claude/.credentials.json"
/tmp/kae add --no-login --identity you@example.com claude main
/tmp/kae profile set main claude main

W="$HOME/work"; mkdir -p "$W/main"; cd "$W/main"
git init -q && git -c user.email=you@example.com -c user.name=t commit -q --allow-empty -m init
git worktree add -q "$W/wt1" -b side
mkdir -p "$W/main/nested"

# --- A. the main checkout: no tracked file touched, nothing dirty ---
cd "$W/main" && /tmp/kae pin main > "$HOME/A.out" 2>&1
grep -q 'ignored via ~/work/main/.git/info/exclude' "$HOME/A.out"
                                       # assert: the report names the exclude file
grep -q 'Linked .config/claude' "$HOME/A.out"
                                       # assert: and the store link it left
readlink "$W/main/.config/claude" | grep -q '/kagikae/isolation/'
test -d "$W/main/.config/claude"       # assert: the link resolves to a real store
test "$(grep -c '^# kagikae per-directory files' "$W/main/.git/info/exclude")" -eq 1
                                       # assert: ONE banner — the fragment and the link
                                       #   are recorded in a single call, so a pin asks
                                       #   git once and appends one block. Checked here,
                                       #   before C adds this repository's second pin
test -z "$(git status --porcelain)"    # assert: empty — the link is excluded too,
                                       #   which is the whole reason it is recorded
test -z "$(git -C "$W/wt1" status --porcelain)"
                                       # assert: empty — one entry already covers it
test ! -e "$W/main/.gitignore"         # assert: no tracked .gitignore was created

# --- B. the linked worktree binds independently and stays clean ---
# kae prints this one ABSOLUTE where A printed `~`: it resolves $GIT_COMMON_DIR, which
# git answers canonically (/private/var/... on macOS), and that no longer has $HOME as a
# prefix to abbreviate. Measured; assert what it prints, not what A printed.
MAINP=$(cd "$W/main" && pwd -P)
cd "$W/wt1" && /tmp/kae pin main > "$HOME/B.out" 2>&1
grep -q "ignored via $MAINP/.git/info/exclude" "$HOME/B.out"
                                       # assert: the file named is the MAIN checkout's
test -z "$(git -C "$W/main" status --porcelain)"   # assert: both empty
test -z "$(git status --porcelain)"

# --- C. a nested directory: the entry is anchored at the repository root ---
cd "$W/main/nested" && /tmp/kae pin main
grep -q '^/nested/\.config/mise/conf\.d/kagikae\.toml$' "$W/main/.git/info/exclude"
grep -q '^/nested/\.config/claude$' "$W/main/.git/info/exclude"
                                       # assert: the store link is anchored the same way
                                       # assert: anchored at the repository root, not at
                                       #   its own directory — without --show-prefix this
                                       #   would read `/.config/…` and ignore nothing
test -z "$(git -C "$W/main" status --porcelain)"   # assert: empty

# --- D. outside any repository: no rule, and no claim of one ---
mkdir -p "$HOME/norepo"; cd "$HOME/norepo" && /tmp/kae pin main > "$HOME/D.out" 2>&1
grep -q 'your mise.toml is left unchanged' "$HOME/D.out"   # assert: it still reports the write
test "$(grep -c 'ignored via' "$HOME/D.out")" -eq 0
                                       # assert: and claims no ignore rule. The line
                                       #   above is this one's positive control
test ! -e "$HOME/norepo/.gitignore"

# --- D2. --no-link: none left here, and the one kae made is retracted ---
cd "$W/main" && test -L .config/claude  # positive control: A left one here
/tmp/kae pin main --no-link > "$HOME/D2.out" 2>&1
test ! -e "$W/main/.config/claude"     # assert: --no-link retracts an earlier pin's
                                       #   link rather than only withholding a new one
grep -q 'Removed the store link .config/claude\.' "$HOME/D2.out"
                                       # assert: reported on one line, ending the
                                       #   sentence — a retraction of several links
                                       #   names them all in one `links` line
test -z "$(git status --porcelain)"    # assert: and leaves the tree clean
/tmp/kae pin main                      # restore it: E asserts on this directory
test -L "$W/main/.config/claude"

# --- E. kae ls --pins, from outside every bound directory ---
cd "$HOME" && /tmp/kae ls --pins > "$HOME/E1.txt"
test "$(grep -oE '^[0-9]+ +~[^ ]*' "$HOME/E1.txt" | sed -E 's/^[0-9]+ +//' | tr '\n' ' ')" = "~/norepo ~/work/main ~/work/main/nested ~/work/wt1 "
                                       # assert: four rows, sorted by directory — one
                                       #   assertion so a missing row cannot pass as a
                                       #   reordering
test "$(grep -c '\*' "$HOME/E1.txt")" -eq 0   # assert: Current blank for all of them
cd "$W/wt1" && /tmp/kae ls --pins > "$HOME/E2.txt"
grep -qE '^[0-9]+ +~/work/wt1 +\*' "$HOME/E2.txt"   # assert: `*` on work/wt1 ...
test "$(grep -c '\*' "$HOME/E2.txt")" -eq 1   # assert: ... and only there
/tmp/kae ls --pins --json > "$HOME/E3.json"
grep -q '"schema_version": 1' "$HOME/E3.json"
test "$(grep -c '"directory"' "$HOME/E3.json")" -eq 4   # assert: bound_directories[]
WTSTORE=$(readlink "$W/wt1/.config/claude")
test "$(grep -c '"stores"' "$HOME/E3.json")" -eq 4
                                       # assert: every row publishes its store map
test "$(grep -c "\"claude\": \"$WTSTORE\"" "$HOME/E3.json")" -eq 1
                                       # assert: and exactly one of them names the
                                       #   store THIS directory's link resolves to —
                                       #   read back off the disk, so the path is not
                                       #   derived from the same expression the JSON
                                       #   is. A count, so a store repeated across
                                       #   rows (one pin-id for all) fails here
/tmp/kae unpin && /tmp/kae ls --pins > "$HOME/E4.txt"
test ! -e "$W/wt1/.config/claude"      # assert: the link goes with the binding ...
test -d "$WTSTORE"                     # assert: ... and the store it named stays,
                                       #   which is what a re-pin restores from
test "$(grep -c 'work/wt1' "$HOME/E4.txt")" -eq 0
test "$(grep -cE '^[0-9]+ +~/' "$HOME/E4.txt")" -eq 3
                                       # assert: work/wt1 is GONE — unpin keeps the store
                                       #   on purpose, and a store is not a binding. The
                                       #   count of 3 is the absence check's control

# --- F. an unrecordable rule warns; it must not fail the bind ---
# Deliberately last: this case leaves a binding whose fragment is NOT ignored, so
# it dirties $W/main and adds a row — put it earlier and it silently changes E's
# row count, which is how the first draft of this block came to claim assertions
# that no longer held.
# The *file* has to be unwritable, not its directory: `chmod a-w .git` only stops
# entries being created in .git, and info/exclude already exists by now — measured
# 2026-08-04, that pin succeeded and recorded its rule as usual, so that draft
# proved nothing.
chmod a-w "$W/main/.git/info/exclude"
mkdir -p "$W/main/locked" && cd "$W/main/locked"
/tmp/kae pin main > "$HOME/F.out" 2> "$HOME/F.err"; test $? -eq 0
                                       # assert: exit 0 — a warning never fails the bind
grep -q 'could not tell git to ignore' "$HOME/F.err"
grep -q 'the binding is in place' "$HOME/F.err"
                                       # assert: and the warning says so. Reachable in
                                       #   practice because the exclude file is *outside*
                                       #   the bound directory: a worktree can be
                                       #   writable while the main checkout's .git is not
test "$(grep -c 'ignored via' "$HOME/F.out")" -eq 0
                                       # assert: NO `ignored via` in the report; the two
                                       #   greps above are its positive control
git -C "$W/main" status --porcelain > "$HOME/F.status"
grep -q '^?? locked/$' "$HOME/F.status"
                                       # assert: the fragment really is unignored, which
                                       #   is what the warning told the user
chmod u+w "$W/main/.git/info/exclude"
```

**PASSED 2026-09-15** on a `/tmp/kae` built from the working tree, through
`scripts/smoke-run.sh` on this section: A–F including the store-link cases and E's
`stores` assertions, every line exited 0 and the checkout was unchanged. Before
the store links it passed 2026-08-08 on the release tree, 31/31 (`/tmp/kae` =
v0.17.0), and 2026-08-04 on the pre-release binary. Run it through that harness
rather than by hand: it checks each line **at its own point in the block** rather
than from the end state, and two earlier hand runs of this block completed without
erroring while assertions inside it were false (a row count changed by a case
inserted above it, and a `chmod` that did not make anything unwritable). "The
block ran" is not evidence; "this assertion held here" is.

The one that looks like success when it is wrong is **C**. `info/exclude` is
anchored at the repository root while a `.gitignore` entry is anchored at its own
directory, so carrying the old entry string over would write a rule that matches
nothing — and `kae pin` would still report success, with the fragment sitting in
`git status` for the user to find.

## Tree mode in nested directories (`kae pin -t`, R4)

A tree binding is meant for every directory below the bound one, and that reach is
mise's rather than kae's: mise loads the bound directory's
`.config/mise/conf.d/kagikae.toml` from each directory beneath it. This block checks it
on a **kae-rendered** tree fragment — the acceptance check R4 in
[ROADMAP.md](ROADMAP.md) § Place navigation and the tree mode names — through
`mise env` and `mise hook-env`, in the bound directory, 1 and 3 levels below it, and in
its parent. Temp HOME, file driver, file backend; the bound directory is inside the
temp HOME, and `scripts/smoke-run.sh`'s header states why the mise calls here cannot
reach the operator's own mise config.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
export KAE_CLAUDE_DRIVER=file
unset CLAUDE_CONFIG_DIR CODEX_HOME CLAUDE_SECURESTORAGE_CONFIG_DIR KAE_PROFILE
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$HOME/.claude"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf '{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":99999999999999}}' \
  > "$HOME/.claude/.credentials.json"
/tmp/kae add --no-login --identity you@example.com claude main
/tmp/kae profile set main claude main
# Canonical, so the paths kae writes and the ones compared below are one spelling.
B=$(mkdir -p "$HOME/work/main-app/one" "$HOME/work/main-app/a/b/c" && cd "$HOME/work/main-app" && pwd -P)
V='^export (KAE_PROFILE|CLAUDE_CONFIG_DIR|CLAUDE_SECURESTORAGE_CONFIG_DIR)='

cd "$B" && /tmp/kae pin -t main > "$HOME/T.out" 2>&1
grep -q 'Bound this directory: profile main (tree)' "$HOME/T.out"
F="$B/.config/mise/conf.d/kagikae.toml"
grep -q '^# kae:mode=tree$' "$F"      # assert: the fragment is a tree binding
grep -qE '^CLAUDE_CONFIG_DIR = ".*/isolation/[0-9a-f]{16}/claude/tree"$' "$F"
                                       # assert: pointing claude at the tree store
grep -qE '^CLAUDE_SECURESTORAGE_CONFIG_DIR = ".*/credstore/claude/main"$' "$F"
                                       # assert: and at the account's credential store
test "$(readlink "$B/.config/claude")" = "$(sed -n 's/^CLAUDE_CONFIG_DIR = "\(.*\)"$/\1/p' "$F")"
                                       # assert: the store link names the same store
mise trust "$F"

cd "$B" && mise env -s bash | grep -E "$V" | sort > "$HOME/env0"
test "$(wc -l < "$HOME/env0")" -eq 3   # assert: all three in the bound directory
cd "$B/one" && mise env -s bash | grep -E "$V" | sort > "$HOME/env1"
cmp "$HOME/env0" "$HOME/env1"          # assert: the same three, 1 level below
cd "$B/a/b/c" && mise env -s bash | grep -E "$V" | sort > "$HOME/env3"
cmp "$HOME/env0" "$HOME/env3"          # assert: and 3 levels below
cd "$B/.." && test "$(mise env -s bash | grep -cE "$V")" -eq 0
                                       # assert: none in the parent; env0's count is
                                       #   this absence check's positive control

cd "$B" && mise hook-env -s bash | grep -E "$V" | sort > "$HOME/hook0"
cmp "$HOME/env0" "$HOME/hook0"         # assert: hook-env exports what env does
cd "$B/one" && mise hook-env -s bash | grep -E "$V" | sort > "$HOME/hook1"
cmp "$HOME/env0" "$HOME/hook1"
cd "$B/a/b/c" && mise hook-env -s bash | grep -E "$V" | sort > "$HOME/hook3"
cmp "$HOME/env0" "$HOME/hook3"
cd "$B/.." && test "$(mise hook-env -s bash | grep -cE "$V")" -eq 0
```

**PASSED 2026-09-30** on a `/tmp/kae` built from the working tree, through
`scripts/smoke-run.sh` on this section with mise 2026.9.17: every line exited 0 and
the checkout was unchanged. The kae-rendered tree fragment gave `KAE_PROFILE`,
`CLAUDE_CONFIG_DIR` and `CLAUDE_SECURESTORAGE_CONFIG_DIR` identically through `mise env`
and `mise hook-env` in the bound directory and 1 and 3 levels below it, and none of
them in its parent — the scratch-fragment result R4 stood on until then. It is
overturned if a later mise leaves any of the three out of a directory below the bound
one. It does not run a directory below that has a binding of its own; kae's side of
that case, the governing binding of [CLI.md](CLI.md) § kae ls Semantics, is
`TestNestedBindingsGovernPerTool` (`place_test.go`).

Unit-covered, in `internal/cmd/tree_test.go` unless noted: the fragment, store and
links a tree bind writes and codex left on the real home
(`TestPinTreeWritesTheFragmentAndTheStore`); the account switch keeping the config
line, `projects/` and `history.jsonl` while `/oauthAccount` and the credential entry
move (`TestRebindInATreeDirectoryKeepsTheStore`); one credential for two tree
directories of one account (`TestTwoTreeDirectoriesOfOneAccountShareOneCredential`);
attribution never crossing modes (`TestTreeStoreAttributionNeverCrossesModes`); the
mode reported by `kae ls --pins`, the session row, `kae status` and the global-scope
warning from a subdirectory (`TestTreeModeShowsWhereverTheModeIsReported`); unpin,
re-pin and `--purge` reference counting
(`TestUnpinKeepsTheTreeStoreAndPurgeCountsTreeFragments`); the mode-change note
(`TestModeChangesNoteTheStoreTheyLeave`); uninstall ownership
(`TestUninstallRecognisesATreeFragmentAndKeepsTheStore`); the codex refusal and flag
conflicts (`TestTreeRefusesCodexAndConflictingFlags`, `TestTreeFlagIsPinsAlone`); and
the table row itself (`TestBindModeConstantsAgreeAcrossPackages`,
`TestModeLabelStalePolarityPerMode`, in `dircred_label_test.go`).

## Harvesting a credential before it is overwritten

**Run this section with `bash scripts/smoke-run.sh '## Harvesting a credential'`,
like every other section**, and a correct run exits `0` with every line exiting 0.
`mise run harvest-smoke-selftest` makes this block's `snap()` return nothing and requires
the four explicitly tagged positive consumers in A3, B3, B2 and E to fail; this keeps
their adjacent negative `grep -c` assertions from passing on an empty reader.

When investigating a failure, set `SMOKE_KEEP_TRANSCRIPT=1` for the run and
inspect the reported file. This section has the worst history of
green runs that proved nothing — fixtures written to a directory kae had stopped
reading, a `grep` defeated by base64, token names that prefixed one another — and a
per-line verdict tells you *which* line, not whether the fixture reached the code it
was aimed at.

Every path that overwrites a bound directory's credential store reads it first and
copies a newer copy into the account snapshot, because claude's refresh token
rotates single-use (§ Upstream Behaviour Assumptions) — so the older copy is not
merely older, it is rejected. Temp HOME, **file** driver, file backend: no real
`$HOME`, no real keychain, and no login, since every credential here is a fixture
whose `expiresAt` is the only thing that orders two copies.

**The credential is not in the config dir any more, and a fixture written there
tests nothing.** Every credential fixture below goes to
`CLAUDE_SECURESTORAGE_CONFIG_DIR` (`cstore`), every identity fixture to
`CLAUDE_CONFIG_DIR` (`store`) — [ADAPTERS.md](ADAPTERS.md) § Per-account credential store
is normative for which holds what. This block sent **both** to the config dir
until 2026-08-08, and the failure was not a red run: A, D and E stopped exercising the
harvest at all, while C ("no `harvested` line") and every `grep -c … = 0` line went
green *because* nothing had happened — the block reported the release's headline
mechanism as covered while measuring a directory kae no longer reads a credential from.
This file's own § Upstream Behaviour Assumptions had the rule right the whole time, so
one file contradicted itself.

**Whose login a copy is, is answered by the directories that read the store, not by the
one being bound** ([ADAPTERS.md](ADAPTERS.md) § Per-directory credential store), and that
is what A2 and A3 separate: the same first bind of a second directory harvests when a
sibling reader agrees and keeps when nothing reads the store at all. B1 and B2 are the
same split on the other side — all readers naming another account is positive evidence and
overwrites, readers that disagree is missing evidence and keeps.

Three things this block cannot show, so they are not claimed. The sweep's half (a
`--purge` harvesting before it deletes) is unit-covered here rather than smoke-covered
— `TestUnpinPurgeRemovesAFileCredentialFromTheAccountStore`,
`TestUnpinPurgeHarvestsANewerCopyBeforeRemovingIt` and
`TestRePinMigrationRemovesThePreSplitFile` are the file-driver halves, and the
keychain gates above are the other. This block deliberately does not run it: it would
add a purge to a scenario whose subject is the ordering of two copies. Note what
changed and why the older wording here was worse than a gap — it said a file-backed
per-directory credential "is never deleted", which stopped being true when a
credential could move out of the store it sits in, so this section was excusing the
one configuration that could have caught it. The file
backend stores payloads **base64-encoded**, so a snapshot assertion has to decode
before matching: `grep` on the raw file finds nothing and reads as a *passing*
assertion. Each case below resets the account it uses (`reset_main`), because a harvest
makes the snapshot fresh — running D before E without that reset made E's harvest a
no-op and E "passed" while proving nothing. **A re-capture is not that reset**: the
credential store belongs to the account and survives it, so with a sibling reader in play
the next `kae pin` harvests the leftover copy straight back and the case's own fixture is
no longer newer than anything — measured 2026-08-08, with D and E both silently reduced to
proving nothing that way. Token names never prefix one another for the same reason:
`grep MAIN-NEW` matched a `MAIN-NEW2` and three cases passed on a copy they were not about.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
export KAE_CLAUDE_DRIVER=file
OLD=1767225600000; NEW=1798761600000; LATER=1814400000000   # expiresAt: 2026-01-01, 2027-01-01, 2027-07-01
cred() { printf '{"claudeAiOauth":{"accessToken":"%s","refreshToken":"rt-%s","expiresAt":%s,"refreshTokenExpiresAt":1830384000000}}' "$1" "$1" "$2"; }
ident() { printf '{"oauthAccount":{"accountUuid":"u-%s","emailAddress":"%s@example.com"}}' "$1" "$1"; }
snap() { base64 -d < "$XDG_DATA_HOME/kagikae/secrets/claude/$1/claude_ai_oauth.secret"; }
# Both anchored at ^, so neither variable's line can be read as the other's.
store()  { sed -n 's/^CLAUDE_CONFIG_DIR *= *"\(.*\)"/\1/p'                .config/mise/conf.d/kagikae.toml; }
cstore() { sed -n 's/^CLAUDE_SECURESTORAGE_CONFIG_DIR *= *"\(.*\)"/\1/p'   .config/mise/conf.d/kagikae.toml; }
# The same store by its absolute path, so a case can reach it without standing in a
# bound directory.
accstore() { printf '%s/kagikae/credstore/claude/%s/.credentials.json' "$XDG_DATA_HOME" "$1"; }
# Re-capturing the account is no longer enough to reset a case. The credential store
# belongs to the **account** and survives the re-capture, and with a sibling directory
# already reading it the next `kae pin` harvests that leftover copy straight back into
# the fresh snapshot — after which the case's own `$NEW` fixture is not newer than
# anything and its guard is never reached. Measured 2026-08-08: D and E had stopped
# testing their own subject exactly that way.
# One line, because scripts/smoke-run.sh evaluates one line at a time and a function
# body spread over several is the same trap as a here-document.
# forget_main first: `kae add` refuses MAIN-OLD over a harvested MAIN-NEW, a worse copy
# (docs/CLI.md § kae add Semantics).
forget_main() { rm -rf "$XDG_DATA_HOME/kagikae/accounts/claude/main"; }
reset_main() { cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"; forget_main; /tmp/kae add --no-login --identity you@example.com claude main; rm -f "$(accstore main)"; }

mkdir -p "$XDG_CONFIG_HOME/kagikae" "$HOME/.claude"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"
/tmp/kae add --no-login --identity you@example.com claude main
cred SIDE-OLD $OLD > "$HOME/.claude/.credentials.json"; ident side > "$HOME/.claude.json"
/tmp/kae add --no-login --identity other@example.com claude side
cred SOLO-OLD $OLD > "$HOME/.claude/.credentials.json"; ident solo > "$HOME/.claude.json"
/tmp/kae add --no-login --identity solo@example.com claude solo
/tmp/kae profile set main claude main
/tmp/kae profile set side claude side
/tmp/kae profile set solo claude solo

# --- A. the tool refreshed the copy inside the directory; a re-pin must keep it ---
P="$HOME/proj"; mkdir -p "$P"; cd "$P"
/tmp/kae pin main
# The identity cache the *tool* writes when it runs in a bound directory. Every case that
# expects a harvest seeds it, because attribution must read the tool's evidence and not
# kae's: kae no longer writes a label on the paths where it keeps a copy, precisely so a
# later bind cannot confirm against something kae planted (§ ADAPTERS.md). A block that
# leaned on kae's own label would be testing the shape that was removed.
#
# In THIS case the line is a no-op, and that was measured rather than assumed (2026-08-09,
# by deleting it and watching A stay green). The pin above already materializes the
# account's identity artifact into the config store, byte-identical to what `ident main`
# writes, because the snapshot captured the same payload from the real home. No
# contradiction with the paragraph above: kae labels neither the *credential* store nor a
# copy it declined to write — the config store's identity artifact is ordinary
# materialization. It is kept because every other case seeds explicitly and a reader
# should not have to know which ones are redundant. What actually discriminates the
# tool's evidence from kae's is A2, A3, B1, B2 and B3, whose own fixture mutations do
# kill.
ident main > "$(store)/.claude.json"
SP1="$(store)"                          # kept for B, which needs to reach both readers'
                                        # caches from outside their directories
cred MAIN-NEW $NEW > "$(cstore)/.credentials.json"
/tmp/kae pin main 2> "$HOME/A.err"
grep -q 'harvested the newer claude credential' "$HOME/A.err"
grep -q 'into snapshot claude/main' "$HOME/A.err"
snap main | grep MAIN-NEW              # assert: harvested, so `kae use claude main`
                                       #         applies it too
grep MAIN-NEW "$(cstore)/.credentials.json"  # assert: the re-pin did NOT write the
                                       #         older snapshot back over it

# --- A2. a SECOND directory bound to the same account must not spend its credential ---
# The case A cannot reach, because A re-pins a directory that already has an identity
# cache. A brand-new directory has none — the config dir is created moments earlier and a
# shared bind links no `.claude.json` — and that used to mean the bind wrote the older
# snapshot over the store. That is the account's ONE credential store, so the copy
# destroyed was the only one that could still refresh, for *every* directory bound to it.
# Fixed 2026-08-08; this case is what keeps it fixed.
#
# The evidence is not this directory's, though: it is the sibling P, which reads the same
# store and whose cache names main. So the copy is preserved **and** harvested — a strictly
# better outcome than keeping it, and the one that makes `kae use claude main` apply it
# too. A3 is the same bind with nobody reading the store.
cred MAIN-LATE $LATER > "$(cstore)/.credentials.json"   # the tool refreshed it again here
P2="$HOME/proj2"; mkdir -p "$P2"; cd "$P2"
/tmp/kae pin main 2> "$HOME/A2.err"; test $? -eq 0
grep -q 'harvested the newer claude credential' "$HOME/A2.err"
test "$(grep -c 'this write replaces it' "$HOME/A2.err")" -eq 0
grep MAIN-LATE "$(accstore main)"        # assert: the copy that can still refresh is
                                        #         intact. This is the whole case: before
                                        #         the fix it held the older snapshot and
                                        #         every offline check was green.
                                        #         MAIN-LATE, not MAIN-NEW2: `grep MAIN-NEW`
                                        #         elsewhere in this block matches a
                                        #         `MAIN-NEW2` by prefix, so three cases
                                        #         passed on a copy they were not about
snap main | grep MAIN-LATE               # assert: and the sibling's evidence let it be
                                        #         harvested, so the snapshot holds it too
SP2="$(store)"
grep u-main "$SP2/.claude.json"          # assert: the write succeeded, so the label follows
                                        #         it. The label is written **only** on a
                                        #         successful write: kae's own label is what
                                        #         the next bind's attribution reads, and
                                        #         planting one where kae kept a copy let a
                                        #         later `kae pin` confirm against it and
                                        #         harvest the copy the first bind refused
                                        #         (measured 2026-08-08). A3 asserts the
                                        #         absence on the path that keeps
cd "$P"                                  # back to A's directory for the cases below

# --- A3. the same first bind with NOBODY reading the store: kept, and nothing labelled ---
# claude/solo has no bound directory, so no reader can say whose the copy is. That is the
# refusal that must keep rather than overwrite, and it is the one A2 stopped exercising
# once a sibling existed.
mkdir -p "$(dirname "$(accstore solo)")" # the store is created by whatever wrote into it;
                                        # without this the fixture below lands nowhere and
                                        # every assertion in this case is vacuous
cred SOLO-NEW $NEW > "$(accstore solo)"  # left by a `kae use -i`, or by a binding since
                                        # unpinned: the store outlives the directory
S="$HOME/solo-proj"; mkdir -p "$S"; cd "$S"
/tmp/kae pin solo 2> "$HOME/A3.err"; test $? -eq 0
grep -q 'kept it rather than replacing it' "$HOME/A3.err"
grep -q 'no directory reads this credential yet' "$HOME/A3.err"
test "$(grep -c 'this write replaces it' "$HOME/A3.err")" -eq 0
grep SOLO-NEW "$(accstore solo)"         # assert: the only copy that can refresh survives
test "$(snap solo | grep -c SOLO-NEW)" -eq 0
                                        # assert: 0 — kept is not harvested. kae could not
                                        #         tell whose the copy is, so it neither
                                        #         destroys it nor files it under this account
snap solo | grep SOLO-OLD                # assert: positive control for the negative above;
                                        #         snap() itself read this account's snapshot
test -d "$(store)"                       # assert: positive control for the line below. An
                                        #         empty expansion makes it `test ! -e
                                        #         "/.claude.json"`, which passes for a
                                        #         `store()` that returned nothing at all
test ! -e "$(store)/.claude.json"        # assert: and NO label was written; see A2
cd "$P"

# --- B1. every reader says the copy is another account's: replaced, once, no remedy ---
reset_main                               # snapshot back to MAIN-OLD with an empty store,
                                        # so $NEW below really is newer (an equal
                                        # `expiresAt` is never harvested, and reusing a
                                        # deadline here made this case pass without
                                        # reaching the attribution guard at all —
                                        # measured twice, 2026-08-08)
ident other > "$SP1/.claude.json"; ident other > "$SP2/.claude.json"
cred FOREIGN $NEW > "$(accstore main)"
/tmp/kae pin main 2> "$HOME/B1.err"; test $? -eq 0
test "$(grep -c '^kae: ' "$HOME/B1.err")" -eq 1
grep -q 'belongs to an account other than claude/main' "$HOME/B1.err"
test "$(grep -c 'log in inside' "$HOME/B1.err")" -eq 0
#   the three lines above assert: exactly ONE stderr line — `belongs to an account other than claude/main`
#           — and it does not tell you to log in. One store, one refusal, one message:
#           the store being written is looked at by both the pin-level pass and the
#           write path, and the write path stays quiet where the pass has already
#           spoken. **No remedy on purpose**: the copy is demonstrably somebody else's,
#           this account's credential is being written correctly, and a login here
#           would mint a chain invalidating what kae harvested elsewhere. A
#           missing-evidence refusal (no reader at all, no cache in one, an unreadable
#           one, or one shared with the real home) *does* carry the remedy, with the
#           bound directory rather than the store in it. Exit code still 0
snap main | grep MAIN-OLD               # assert: the snapshot is the one reset_main wrote.
                                        #         This positive line is what makes the
                                        #         negative one below mean anything: a
                                        #         broken snap() (wrong secrets path, or
                                        #         BSD `base64 -D`) makes `grep -c` print
                                        #         0, which reads as a pass
test "$(snap main | grep -c FOREIGN)" -eq 0
                                        # assert: 0 — a token filed under the wrong
                                        #         account is undetectable afterwards
grep MAIN-OLD "$(accstore main)"        # assert: and positive evidence still overwrites —
                                        #         this account's credential is elsewhere,
                                        #         so the bind has to take effect
grep u-main "$SP1/.claude.json"          # assert: the bind still relabelled the dir

# --- B3. only a SIBLING disagrees: an unrelated bind may not spend the copy ---
# Same store, same unanimous readers as B1 — but the bind runs in a directory that reads
# nothing yet, so it has no reading of its own and is not the event that gets to decide
# whose the copy is. The first version of the reader model took a majority and destroyed
# the only copy of the sibling's login here (found by review, 2026-08-08).
reset_main
ident other > "$SP1/.claude.json"; ident other > "$SP2/.claude.json"
cred FOREIGN $NEW > "$(accstore main)"
Q="$HOME/newcomer"; mkdir -p "$Q"; cd "$Q"
/tmp/kae pin main 2> "$HOME/B3.err"; test $? -eq 0
grep -q 'kept it rather than replacing it' "$HOME/B3.err"
grep -q 'this directory does not read it yet' "$HOME/B3.err"
grep -q 'it will run that other account' "$HOME/B3.err"
test "$(grep -c 'this write replaces it' "$HOME/B3.err")" -eq 0
#   `it will run that other account` is only on this arm: it is the one keep where kae has
#   positive evidence about the copy and so can say what the directory does next; the
#   command still prints its success line
grep FOREIGN "$(accstore main)"         # assert: the sibling's live login survives. B1 is
                                        #         the same fixture with the bind run *in* a
                                        #         reader, and there it is replaced — the
                                        #         pair is the whole condition
snap main | grep MAIN-OLD               # assert: positive control for the negative below
test "$(snap main | grep -c FOREIGN)" -eq 0   # assert: 0 — kept is not harvested
cd "$P"

# --- B2. the readers DISAGREE: kept, and deliberately not reported as a conflict ---
# Somebody logged in as another account inside one bound directory. The copy is live and it
# is somebody's, and this bind is not the event that should decide whose — overwriting on a
# majority destroys a login that has no backup. Measured 2026-08-08: asking only the
# directory being bound is what let an ordinary re-pin file a foreign token under this
# account's name.
reset_main
ident main > "$SP1/.claude.json"        # P says main, P2 still says other
cred FOREIGN $NEW > "$(accstore main)"
/tmp/kae pin main 2> "$HOME/B2.err"
test "$(grep -c '^kae: ' "$HOME/B2.err")" -eq 1
grep -q 'disagree about whose login it is' "$HOME/B2.err"
grep -q 'so this bind leaves it in place' "$HOME/B2.err"
grep -q 'kae relogin claude' "$HOME/B2.err"
test "$(grep -c 'kept it rather than replacing it' "$HOME/B2.err")" -eq 0
#   A disagreement is missing evidence, so it carries the login remedy, unlike B1. The
#   pin-level pass is the speaker here (it knows the bound directory), so this is *not*
#   the chokepoint's `kept it rather than replacing it`, asserted absent above; that
#   wording appears in A3, where no pass had anything to say
grep FOREIGN "$(accstore main)"         # assert: the live copy survives. This is the half
                                        #         that inverts: a refusal here would be a
                                        #         deletion, not a conservative choice
snap main | grep MAIN-OLD               # assert: positive control for the negative below
test "$(snap main | grep -c FOREIGN)" -eq 0   # assert: 0 — kept is not harvested
ident main > "$SP2/.claude.json"        # put P2 back so the cases below start agreed

# --- C. a tombstone is not a login — and only the MEASURED tombstone is silent ---
reset_main
ident main > "$(store)/.claude.json"
# Two shapes, two arms, and this case tested only the second one while claiming the
# first until 2026-08-08. The measured tombstone (§ Upstream Behaviour Assumptions,
# the invalid_grant row) is blank tokens with **expiresAt: 0** and the login deadline
# retained; kae reads that as "nothing to lose" and replaces it without a word. Blank
# tokens with a *future* expiresAt are not that shape — kae cannot order them and will
# not call them dead, so it warns and says how to keep the login it might be. C used
# the future-dated form and asserted only the absence of a `harvested` line, which
# both arms satisfy.
# C1 — the measured tombstone: replaced in silence.
printf '{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0,"refreshTokenExpiresAt":1830384000000}}' \
  > "$(cstore)/.credentials.json"
/tmp/kae pin main > "$HOME/C1.out" 2> "$HOME/C1.err"
grep -q 'Bound this directory' "$HOME/C1.out"
                                        # assert: the command ran — the positive control
                                        #         for the two absences below
test "$(grep -c harvested "$HOME/C1.err")" -eq 0   # assert: NO `harvested` line —
                                        #         presence is not usability
test "$(grep -c '^kae: ' "$HOME/C1.err")" -eq 0
                                        # assert: and NO warning at all. This is the one
                                        #         arm that is silent, so it is what
                                        #         separates the two; without it C passes
                                        #         on either
snap main | grep MAIN-OLD               # assert: unchanged
grep MAIN-OLD "$(cstore)/.credentials.json"   # assert: and the snapshot really was written
                                        #         over it. C1's other three assertions are
                                        #         all negative, so a fixture that landed
                                        #         where kae does not read satisfies them —
                                        #         which is the defect this block was
                                        #         corrected for. This is the positive half
# C2 — blank tokens, future deadline: kae will not judge it, so it says so.
# $LATER, not $NEW: at an expiresAt equal to the snapshot's the timestamp comparison
# refuses the harvest on its own, so a healthy copy and a blank one behave identically
# and this case would pass whether or not the guard works (measured).
printf '{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":%s,"refreshTokenExpiresAt":1830384000000}}' $LATER \
  > "$(cstore)/.credentials.json"
/tmp/kae pin main 2> "$HOME/C2.err"
test "$(grep -c harvested "$HOME/C2.err")" -eq 0   # assert: NO `harvested` line
test "$(grep -c '^kae: ' "$HOME/C2.err")" -eq 1    # assert: exactly one warning
grep -q 'cannot read or date the copy already there' "$HOME/C2.err"
grep -q 'a payload kae cannot judge may still be a login' "$HOME/C2.err"
grep -q "cd $P && kae relogin claude" "$HOME/C2.err"
#   $P, not `pwd -P`: this warning echoes the directory kae was given, so the canonical
#   form does not match. `kae doctor` resolves the binding instead and does print the
#   canonical path — the two are not interchangeable (measured 2026-08-09).
#   The weak claim takes the weak consequence: kae replaces the copy but does not call
#   it dead
snap main | grep MAIN-OLD               # assert: unchanged
grep MAIN-OLD "$(cstore)/.credentials.json"   # assert: replaced, which is what separates
                                        #         this arm from the attribution refusal in
                                        #         A3 — that one is *kept*
                                        #         (docs/ROADMAP.md owns why they differ)

# --- D. the mode toggle rebuilds the bound stores; the newer copy must survive it ---
# reset_main, not a bare re-capture: the account's store survives a re-capture, and the
# first pin below would harvest the leftover copy back into the fresh snapshot, leaving
# this case's own $NEW fixture no newer than anything (measured 2026-08-08).
reset_main
T="$HOME/toggle"; mkdir -p "$T"; cd "$T"
/tmp/kae pin main                       # shared
ident main > "$(store)/.claude.json"    # the tool ran here (see A)
cred MAIN-NEW $NEW > "$(cstore)/.credentials.json"
/tmp/kae pin -i main 2> "$HOME/D.err"   # isolated: a different *config* store, rebuilt
                                        # from the snapshot
test "$(grep -c harvested "$HOME/D.err")" -eq 1   # assert: one `harvested` line
grep MAIN-NEW "$(cstore)/.credentials.json"  # assert: the copy that can refresh is still
                                        #         the one this directory is bound to.
                                        #         Without the harvest the materializer
                                        #         writes the snapshot's MAIN-OLD over it,
                                        #         with every offline check green
snap main | grep MAIN-NEW               # assert: and it reached the snapshot
# Measured 2026-08-08: post-split this harvests the SAME store as A
# (credstore/claude/main) — read the path in the stderr line if you doubt it. A mode
# toggle moves the config store, not the credential, so the case where the credential's
# location actually moves is E and only E. Kept as its own case anyway, because what it
# asserts is that rebuilding the bound store set does not lose the copy.

# --- E. shared re-bind to another account: the copy belongs to the OLD one ---
reset_main                              # see D for why a bare re-capture is not a reset
R="$HOME/rebind"; mkdir -p "$R"; cd "$R"
/tmp/kae pin main
ident main > "$(store)/.claude.json"    # the tool ran here (see A)
cred MAIN-NEW $NEW > "$(cstore)/.credentials.json"
/tmp/kae pin claude side 2> "$HOME/E.err"
test "$(grep -c '^kae: ' "$HOME/E.err")" -eq 1
grep -q 'harvested the newer claude credential' "$HOME/E.err"
grep -q 'into snapshot claude/main' "$HOME/E.err"
test "$(grep -c 'into snapshot claude/side' "$HOME/E.err")" -eq 0
#   main, not side, and it is the ONLY stderr line. This is the one case here where the credential's location
#           moves (credstore/claude/main → …/side), which is why the pass has to read the
#           store being left before the bind writes the new one. Nothing reports a foreign
#           copy: the store now being written is side's own. Measured 2026-08-08 — this
#           said "the write path then notes that the copy in the store is not side's",
#           which was true while both accounts' copies shared one per-directory store
snap main | grep MAIN-NEW               # assert: main's login survived the re-bind
snap side | grep SIDE-OLD               # assert: positive control for side's negative below
test "$(snap side | grep -c MAIN-NEW)" -eq 0   # assert: 0 — not filed under side
grep SIDE-OLD "$(cstore)/.credentials.json"  # assert: the account store now runs side

# --- F. doctor reports a store that names an account other than the binding ---
# Independent of A–E; it needs only a captured account with a recorded identity.
reset_main
G="$HOME/drift"; mkdir -p "$G"; cd "$G"
/tmp/kae pin main
ident main > "$(store)/.claude.json"    # the tool ran here (see A)
grep u-main "$(store)/.claude.json"     # assert: the cache doctor reads is where it expects
                                        #         it and names main.
                                        #         Positive first, and it is what makes the
                                        #         two `grep -c` lines below mean anything:
                                        #         with no cache there the check is silent
                                        #         for *missing evidence*, so a broken
                                        #         comparison would read as a pass
test "$(/tmp/kae doctor --json | grep -c identity_drift)" -eq 0
                                        # assert: 0 — a store that agrees with
                                        #         its binding says nothing
ident other > "$(store)/.claude.json"   # a login inside the directory as another account
/tmp/kae doctor --json > "$HOME/F.json"
test "$(grep -c identity_drift "$HOME/F.json")" -eq 1   # assert: one warn, naming this
grep -q "$G" "$HOME/F.json"             #         directory and claude/main, with the
grep -q 'claude/main' "$HOME/F.json"    #         relogin remedy
grep -q "cd $G && kae relogin claude" "$HOME/F.json"
test "$(grep -c 'u-other\|other@example.com' "$HOME/F.json")" -eq 0
                                        # assert: 0 — an identity is PII and never
                                        #         reaches the report. The greps above are
                                        #         its positive control
rm "$(store)/.claude.json"
test "$(/tmp/kae doctor --json | grep -c identity_drift)" -eq 0
                                        # assert: 0 — no cache in the store is
                                        #         missing evidence, not drift (the
                                        #         ordinary state until the tool runs
                                        #         there, and permanent for a directory
                                        #         bound before v0.16.0)

# --- the two restore paths. One child script for G and H, differing only in the uuid
#     it leaves behind, because that difference is the whole attribution question ---
# Written a line at a time, not from a here-document: `scripts/smoke-run.sh` evaluates
# one line at a time, so a here-doc has no body there and the lines below it are run as
# commands. That is what stopped the relogin block after 35 of 146 lines while it
# reported every line green (2026-08-09).
: > "$HOME/child.sh"
printf '%s\n' '#!/bin/sh' >> "$HOME/child.sh"
printf '%s\n' '# $1 access token, $2 expiresAt, $3 the account the identity cache names' >> "$HOME/child.sh"
printf '%s\n' "printf '{\"claudeAiOauth\":{\"accessToken\":\"%s\",\"refreshToken\":\"rt-%s\",\"expiresAt\":%s,\"refreshTokenExpiresAt\":1830384000000}}' \"\$1\" \"\$1\" \"\$2\" > \"$HOME/.claude/.credentials.json\"" >> "$HOME/child.sh"
printf '%s\n' "printf '{\"oauthAccount\":{\"accountUuid\":\"u-%s\",\"emailAddress\":\"%s@example.com\"}}' \"\$3\" \"\$3\" > \"$HOME/.claude.json\"" >> "$HOME/child.sh"
chmod +x "$HOME/child.sh"
cd "$HOME"

# --- G. run -s on the account that is ALREADY active keeps the child's refresh ---
cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"
forget_main; /tmp/kae add --no-login --identity you@example.com claude main
/tmp/kae run -s claude main -- "$HOME/child.sh" MAIN-NEW $NEW main 2> "$HOME/G.err"
grep -q 'was already the active account' "$HOME/G.err"
test "$(grep -c 'previous auth state restored' "$HOME/G.err")" -eq 0
#   nothing was restored, so it is not claimed; the line above is the positive control
grep MAIN-NEW "$HOME/.claude/.credentials.json"   # assert: the real home still runs the
                                        #         copy that can refresh. Before this it
                                        #         held MAIN-OLD — a logged-out session
                                        #         reported as a successful restore
snap main | grep MAIN-NEW                # assert: the post-child recapture has it too,
                                        #         so `kae use claude main` applies it

# --- H. the same run, except the child logged in as somebody else ---
cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"
forget_main; /tmp/kae add --no-login --identity you@example.com claude main
/tmp/kae run -s claude main -- "$HOME/child.sh" FOREIGN $LATER other 2> "$HOME/H.err"
grep -q 'previous auth state restored' "$HOME/H.err"
test "$(grep -c 'already the active account' "$HOME/H.err")" -eq 0
#   a later deadline is not evidence of whose login it is
grep MAIN-OLD "$HOME/.claude/.credentials.json"   # assert: restored. Keeping FOREIGN
                                        #         would leave the real home running one
                                        #         account while kae records another
grep -q 'probably logged in again outside kae' "$HOME/H.err"
grep -q 'kae add --no-login claude' "$HOME/H.err"
#   the recapture refused, and it says how to keep that login instead of discarding it
#   silently
test "$(snap main | grep -c FOREIGN)" -eq 0
                                        # assert: 0. run -s's own recapture now applies
                                        #         the same guards the switch-away one
                                        #         does, so the stranger's credential is
                                        #         not filed under the target's name. This
                                        #         line asserted `FOREIGN` **present**
                                        #         until 2026-08-07, when the defect it
                                        #         described was fixed; the shape it
                                        #         guarded against is now three unit tests
                                        #         (TestRunSharedRefusesToRecaptureA…) and
                                        #         one measured mutation each.
snap main | grep MAIN-OLD                # assert: the snapshot still holds its own copy —
                                        #         the positive half, without which a
                                        #         `grep -c` of 0 also passes for a snap()
                                        #         that reads the wrong path
/tmp/kae ls --json | grep you@example.com # assert: the recorded login identity survived.
                                        #         persistSnapshot builds it from
                                        #         plan.Identity, which the run paths never
                                        #         set, so every run -s used to blank it —
                                        #         a third defect on the same line that
                                        #         docs/ROADMAP.md did not name

# --- I. rollback says the credential it restores is already dead, and restores it ---
cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"
forget_main; /tmp/kae add --no-login --identity you@example.com claude main
/tmp/kae use claude main                 # a backup whose active_before is main
cred MAIN-NEW $NEW > "$HOME/.claude/.credentials.json"   # the tool refreshed in place,
                                        #         with no kae command running
/tmp/kae rollback 2> "$HOME/I.err"; test $? -eq 0
#   exit 0 — a warning never moves the exit code. Taken from `kae` itself: `echo $?`
#   after one of the `grep` assertions below reports *grep's* status and can never fail,
#   which is how this line was wrong when first written
grep -q 'older claude credential for claude/main than the one in the live store' "$HOME/I.err"
test "$(grep -c 'kae use claude main' "$HOME/I.err")" -eq 0
#   NOT `kae use claude main`: the snapshot holds the older copy. The live copy is the one
#   being overwritten, so the backup named below is the only place left holding it
IDT=$(sed -n 's/.*kae rollback --to \([0-9A-Za-z-]*\).*/\1/p' "$HOME/I.err")
test -n "$IDT"                          # assert: a `--to <id>` really was printed
/tmp/kae backup list | grep -q "$IDT"   # assert: and it names a backup that exists —
                                        #         the id must be the one this rollback
                                        #         just created, not the one it restored
grep MAIN-OLD "$HOME/.claude/.credentials.json"   # assert: the rollback still happened.
                                        #         Going back is what was asked for; the
                                        #         warning is what kae adds

# --- J. the switch-away recapture declines a live copy the snapshot supersedes ---
# This is what stops I's rolled-back copy from being laundered over a newer snapshot on
# the next switch. Both copies are usable here, so the usability refusal cannot see it.
cred MAIN-NEW $NEW > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"
/tmp/kae add --no-login --identity you@example.com claude main
cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"   # what a rollback leaves behind
/tmp/kae use claude side 2> "$HOME/J.err"
grep -q 'snapshot claude/main holds a later claude credential than the live store' "$HOME/J.err"
grep -q 'snapshot claude/main left unchanged' "$HOME/J.err"
snap main | grep MAIN-NEW                # assert: the only copy that can refresh survived
test "$(snap main | grep -c MAIN-OLD)" -eq 0
                                        # assert: 0 — paired with the positive line above
```

**Every line here exits 0 when the block passes**, so it runs through
`scripts/smoke-run.sh` like every other section and its exit status means something.
That is a change: this block used to leave `grep -c` printing `0` as the assertion and
told the reader to paste it rather than run it, which is the opposite of the rule
§ Smoke Checks states for the same construct — one file, two conventions, and only one
of them checkable. Those lines are wrapped in `test` now, the stderr assertions capture
stderr to a file instead of asking a reader to look, and the two multi-line constructs
(a here-document and `reset_main`) are single lines, because the per-line loop cannot run
either.

**A–J PASSED 2026-08-08 on the release tree** (darwin 24.6.0, file driver, file
backend, temp HOME, `/tmp/kae` = v0.17.0), each assertion checked at its own point rather
than from the end state. A–E and F were first run 2026-08-04 and G–J from 2026-08-05; that
record is superseded because the tree moved under it twice, and the re-run found a defect
in this block rather than in kae. D and E are the two cases a *chokepoint-only* harvest
got wrong, so they are the ones worth re-running after any change to `kae pin`'s ordering:
both depend on the pin-level pass running **before** the stores are materialized, and E
additionally on the replaced fragment being read before it is rewritten.
G–J were **discriminated against a control** when first written: the same G block run against a
binary with the skip forced off leaves `MAIN-OLD` live and prints "previous auth state
restored", so G is not a tautology. Note the 2026-08-06 measurement of **H does not carry
forward**: H asserted the *defect* that `run -s`'s recapture applied no guards, so fixing
that inverted the assertion, and the earlier 14/14 was measured against a binary the block
as written now refuses. The 2026-08-07 re-run is of the inverted block, and it added the
recorded-identity assertion the older one had no reason to make. Three defects in the block
itself were found by running it — an `echo $?` that reported *grep's* status and so could
never fail; case H going green over a snapshot the run poisons; and, on 2026-08-07, no
positive half beside `grep -c FOREIGN`, which a broken `snap()` would also satisfy. A fourth
came out of the 2026-08-08 re-run and was the worst of them, because it made the block
silently stop testing its own subject: every credential fixture was still going to the
config dir after the credential moved to the account store. Four defects in one block, all
four found by running it and none by reading it, is the argument § Smoke Checks makes for
re-running every block on the final tree.

**What G–J does not cover, stated because a green run reads as if it did.** The block
exports `KAE_CLAUDE_DRIVER=file`, so claude's credential is a JSON-pointer file and its
identity a pointer in `~/.claude.json` — **neither touches `internal/keychain`**. So it
exercises the per-command keychain read cache *not at all*: no read is cached, no
`invalidate` runs, and a stale-read bug would pass all fourteen assertions. The cache the
restore paths now open (`run -s` after its child, `kae rollback` for its mutation) is
covered by unit tests over the darwin sim — including a sibling-account invalidation test
— and, on a real machine, only by running `kae run -s` and `kae rollback` on darwin
against the real keychain, which this branch has not done.

G and H are the pair worth re-running after any change to `run -s`'s
post-child sequence, and J after any change to the switch-away recapture. One remedy is
**not** covered here and is therefore not claimed: the rollback warning's other branch,
where the newer copy is in the account snapshot and the remedy is `kae use <tool>
<account>`, needs the snapshot moved ahead of the backup by something these fixtures do
not do on the real binary; it is pinned by unit tests instead
(`TestRollbackWarnsWhenTheSnapshotHoldsALaterCopy`, and the two "prefers" tests that
pin which of the two candidates wins).

Five of these assertions were **corrected after first passing**, which is the argument
for reading a block adversarially rather than trusting a green run: B reused A's
`expiresAt` and so never reached the attribution guard; C did the same and so proved
nothing about the tombstone guard (a healthy copy behaves identically at an equal
deadline); and B's only snapshot check was a `grep -c` for absence, which prints `0`
— a pass — when `snap()` itself is broken. Each is now dated ahead of the snapshot, or
paired with a positive assertion. The two from 2026-08-05 are a different shape and
worth knowing separately: I's exit-code line read `$?` from the **preceding grep**
rather than from `kae`, so it reported the assertion above it and could not fail; and
H asserted only the live store, which let it pass over a *snapshot* the same command
had filed another account's credential into. A block asserts what it names, and the
thing it does not name is where the defect sits.

## Due-account relogin preview

Run the built CLI with a registered account and no readable deadline. The
isolated file backend keeps the check off the system secret store.
Record the active account to check the current-target preview through the same
built CLI. Then set the environment a Codex shared-config launch supplies for
a different account to check that its store takes precedence.

```bash
go build -o /tmp/kae .
. scripts/smoke-env.sh
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$XDG_DATA_HOME/kagikae/accounts/codex/main"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf 'version = 1\ntool = "codex"\naccount = "main"\n' > "$XDG_DATA_HOME/kagikae/accounts/codex/main/account.toml"
chmod 600 "$XDG_DATA_HOME/kagikae/accounts/codex/main/account.toml"
/tmp/kae relogin --due --dry-run --json | jq -e '.schema_version == 1 and .accounts == [{"tool":"codex","account":"main","snapshot_credential":"unknown","scope_state":"absent"}]'
/tmp/kae relogin --due --dry-run | rg 'codex/main'
mkdir -p "$XDG_STATE_HOME/kagikae"
printf '{"schema_version":1,"active":{"codex":"main"}}\n' > "$XDG_STATE_HOME/kagikae/state.json"
/tmp/kae relogin --dry-run --json | jq -e '.schema_version == 1 and .tool == "codex" and .account == "main" and .scope == "global" and .occupancy == "unknown"'
mkdir -p "$XDG_DATA_HOME/kagikae/accounts/codex/side" "$XDG_DATA_HOME/kagikae/isolation/global/codex/side/.shared-run"
printf 'version = 1\ntool = "codex"\naccount = "side"\n' > "$XDG_DATA_HOME/kagikae/accounts/codex/side/account.toml"
chmod 600 "$XDG_DATA_HOME/kagikae/accounts/codex/side/account.toml"
managed_home=$(cd "$XDG_DATA_HOME/kagikae/isolation/global/codex/side/.shared-run" && pwd -P)
touch "$managed_home/.kae-auth-seeded"
chmod 600 "$managed_home/.kae-auth-seeded"
printf 'cli_auth_credentials_store = "file"\n' > "$managed_home/config.toml"
KAE_ACCOUNT=codex/side CODEX_HOME="$managed_home" /tmp/kae relogin --dry-run --json | jq -e '.schema_version == 1 and .tool == "codex" and .account == "side" and .scope == "shared-config"'
```

## Conversation resume preview

Check the agent report with only registration metadata present.

```bash
go build -trimpath -o "$TMPDIR/kae" .
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$XDG_DATA_HOME/kagikae/accounts/codex/side"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf 'version = 1\ntool = "codex"\naccount = "side"\n[artifacts.auth]\nkind = "file"\npresent = true\nsecret_ref = "codex/side/auth"\n' > "$XDG_DATA_HOME/kagikae/accounts/codex/side/account.toml"
chmod 600 "$XDG_DATA_HOME/kagikae/accounts/codex/side/account.toml"
"$TMPDIR/kae" run --dry-run --json --terminal-local --resume 12345678-1234-1234-1234-123456789abc codex side | jq -e '.schema_version == 1 and .ok and .dry_run and .account == "side" and .route == "terminal-local"'
test ! -e "$XDG_DATA_HOME/kagikae/isolation"
```

## Claude shared-config relogin CLI fixture

On macOS, the built CLI previews a registered account before enrollment. A
second binary uses the same CLI entrypoint with a synthetic Claude executable
and local substitutes for Keychain and Chrome. The fixture applies the login
and runs the next launch with onboarding and workspace trust checks. The
child reports the exact selected directory after reading the fixture credential.
The commands run without terminal input, with the file driver kept through the
cleared environment so the launch does not probe the Keychain. The synthetic
executable reports the minimum supported release. Export the existing Go cache
paths before invoking the smoke runner so builds reuse them.

```bash
test "$(uname -s)" = Darwin
GOCACHE="${GOCACHE:?export go env GOCACHE before running this smoke check}" GOMODCACHE="${GOMODCACHE:?export go env GOMODCACHE before running this smoke check}" go build -o "$TMPDIR/kae" .
go build -o "$TMPDIR/kae-claude-fixture" ./internal/cmd/testdata/claude-managed-cli
cp internal/cmd/testdata/claude-managed-cli/claude "$TMPDIR/claude"
chmod 700 "$TMPDIR/claude"
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$XDG_DATA_HOME/kagikae/accounts/claude/main" "$HOME/Library/Application Support/Google/Chrome/Profile 2"
printf 'version = 1\n[security]\nsecret_backend = "file"\n[browser.profiles.work]\ndirectory = "Profile 2"\n[browser.accounts.claude]\nmain = "work"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
identity_digest="$(set -o pipefail; printf '%s' '{"accountUuid":"fixture-account","emailAddress":"you@example.com","organizationUuid":"fixture-org"}' | shasum -a 256 | cut -d ' ' -f 1)"
printf 'version = 1\ntool = "claude"\naccount = "main"\nidentity = "you@example.com"\ncaptured_at = 2026-06-11T01:23:45Z\nclaude_identity_digest = "%s"\n' "$identity_digest" > "$XDG_DATA_HOME/kagikae/accounts/claude/main/account.toml"
chmod 600 "$XDG_DATA_HOME/kagikae/accounts/claude/main/account.toml"
cd "$TMPDIR"
workspace="$(pwd -P)"
jq -n --arg workspace "$workspace" '{hasCompletedOnboarding:true,projects:{($workspace):{hasTrustDialogAccepted:true}}}' > "$HOME/.claude.json"
fixture_cli() { env -i HOME="$HOME" TMPDIR="$TMPDIR" PATH="$TMPDIR:/usr/bin:/bin" USER=main XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" KAE_CLAUDE_DRIVER=file "$@" </dev/null; }
fixture_cli "$TMPDIR/kae" relogin claude main --json --scope shared-config --dry-run >preview.json 2>preview.stderr
test ! -s preview.stderr
jq -e 'select((.chrome_review_id | test("^[0-9a-f]{64}$")) and (del(.chrome_review_id) == {schema_version:1,tool:"claude",account:"main",scope:"shared-config",occupancy:"unknown",apply_supported:true,chrome_profile:{alias:"work",directory:"Profile 2",directory_status:"directory_present"}}))' preview.json
reviewed_chrome="$(jq -er '.chrome_review_id' preview.json)"
test ! -e "$XDG_RUNTIME_DIR/kagikae"
test ! -e "$XDG_STATE_HOME/kagikae"
test ! -e "$XDG_DATA_HOME/kagikae/isolation"
test ! -e "$XDG_DATA_HOME/kagikae/secrets"
fixture_cli /usr/bin/env KAE_RELOGIN_REVIEWED_CHROME_PROFILE="$reviewed_chrome" "$TMPDIR/kae-claude-fixture" relogin claude main --json --scope shared-config >apply.json 2>apply.stderr
test ! -s apply.stderr
jq -e 'select(. == {schema_version:1,tool:"claude",account:"main",scope:"shared-config",status:"applied"})' apply.json
selector="$XDG_DATA_HOME/kagikae/isolation/global/claude/main/.shared-run/.native-login/active"
test -s "$selector"
generation="$(cat "$selector")"
test -s "${selector%/*}/$generation/.credentials.json"
store="$(cd "${selector%/*}/$generation" && pwd -P)"
jq -e --arg workspace "$workspace" '.hasCompletedOnboarding and (.projects[$workspace].hasTrustDialogAccepted == true)' "$store/.claude.json"
fixture_cli "$TMPDIR/kae-claude-fixture" run --no-prompt --json claude main -- claude fixture-launch >launch.stdout 2>launch.stderr
test ! -s launch.stderr
printf '%s\n' "$store" | diff -u - launch.stdout
```

## Prepared Codex browser login CLI

Exercise the CLI with an empty file secret backend. Discard is idempotent.
This check leaves Chrome and Codex closed. The Go fixtures cover verified
credentials, the busy lease and expiry at apply time. Export the existing Go
cache paths before invoking the smoke runner so the isolated HOME reuses them.

```bash
GOCACHE="${GOCACHE:?export go env GOCACHE before running this smoke check}" GOMODCACHE="${GOMODCACHE:?export go env GOMODCACHE before running this smoke check}" go build -o "$TMPDIR/kae" .
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$XDG_DATA_HOME/kagikae"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
"$TMPDIR/kae" relogin codex main --browser-login discard --json | jq -e 'if .schema_version == 1 and .account == "main" and .scope == "shared-config" and .status == "discarded" then true else error(tostring) end'
```

## `kae relogin` and `credential_superseded`

The other half of the same fact: when two copies of one account's credential exist
and one refreshes, the other cannot any more — so `kae doctor` names the directory
that lost, and `kae relogin` is the one command that fixes it. Same isolation as the
harvest block above (temp HOME, **file** driver, file backend, no real keychain and
no real login). It **repeats that block's preamble** rather than continuing from it:
the two sections seed the same fixtures, and this one has to be runnable on its own —
`scripts/smoke-run.sh` gives every section a fresh sandbox, so "continues from the block
above, in the same shell" meant this section could not be run by the tool built to run
it. Read verbatim it failed at the first `kae pin` with `profile "main" is not defined`
and then called `store`, a function nothing had defined.

The duplication is the point, not an oversight: what this block needs is the preamble
**only**, never the harvest cases. Run after them on 2026-08-08, K measured 0 findings
instead of 1 — their bindings of the same account made K's "newest copy" a tie, and the
store that won the walk order was one kae could not attribute, which silenced the whole
group. (A tied store that does *not* win changes nothing; it is already skipped
for not being superseded.) **That particular mechanism is gone**: attribution of the
account's own credential store now asks the directories reading it rather than the one
handle the walk reached first, so a sibling with an identity cache answers for the copy
([ADAPTERS.md](ADAPTERS.md) § Per-directory credential store is normative for what
attributes what, and `TestSupersededSurvivesOneSharedHandleLosingItsIdentityCache` is
the control). The rule
needs none of that to stand — `scripts/smoke-run.sh` gives every section a fresh
sandbox — and seeding here is what makes "preamble only" structural instead of an
instruction a reader has to obey.

**Two copies of one account's credential no longer arise from two ordinary bindings**,
which changes how this state has to be built. The per-account store that shipped in this
same release gives every directory bound to one account the *same* credential, so the
two-copies shape now needs two different credential *locations* — and today that means
one directory still in the pre-v0.17.0 shape, which is exactly what `credential_unsplit`
reports and a re-pin repairs. The check's other reachable shape is a bound store against
the **account snapshot** (`newestAt` reads `snapshot <tool>/<account>` and the remedy
becomes `kae pin <tool> <account>`, no login needed), which L exercises on the way out.
Both are live; the one the check was designed for is now a transitional state.

One thing this block does that no other does: it puts a **fake `claude` on `PATH`**.
That is the only way to prove the real binary exports the isolation variable, which
is `kae relogin`'s whole reason to exist — a fake that wrote to a path the script
chose would pass just as happily if kae exported nothing. The fake refuses (exit 8)
when `CLAUDE_CONFIG_DIR` is unset rather than writing somewhere, so a regression
fails loudly instead of quietly writing to the temp `$HOME`.

```bash
# The harvest block's preamble, repeated verbatim so this section stands alone. It must
# be the preamble and nothing else — see above for what running it after A–J does to K.
go build -o /tmp/kae .
. scripts/smoke-env.sh
export KAE_CLAUDE_DRIVER=file
OLD=1767225600000; NEW=1798761600000; LATER=1814400000000   # expiresAt: 2026-01-01, 2027-01-01, 2027-07-01
cred() { printf '{"claudeAiOauth":{"accessToken":"%s","refreshToken":"rt-%s","expiresAt":%s,"refreshTokenExpiresAt":1830384000000}}' "$1" "$1" "$2"; }
ident() { printf '{"oauthAccount":{"accountUuid":"u-%s","emailAddress":"%s@example.com"}}' "$1" "$1"; }
snap() { base64 -d < "$XDG_DATA_HOME/kagikae/secrets/claude/$1/claude_ai_oauth.secret"; }
store()  { sed -n 's/^CLAUDE_CONFIG_DIR *= *"\(.*\)"/\1/p'                .config/mise/conf.d/kagikae.toml; }
cstore() { sed -n 's/^CLAUDE_SECURESTORAGE_CONFIG_DIR *= *"\(.*\)"/\1/p'   .config/mise/conf.d/kagikae.toml; }
mkdir -p "$XDG_CONFIG_HOME/kagikae" "$HOME/.claude"
printf 'version = 1\n[security]\nsecret_backend = "file"\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
cred MAIN-OLD $OLD > "$HOME/.claude/.credentials.json"; ident main > "$HOME/.claude.json"
/tmp/kae add --no-login --identity you@example.com claude main
cred SIDE-OLD $OLD > "$HOME/.claude/.credentials.json"; ident side > "$HOME/.claude.json"
/tmp/kae add --no-login --identity other@example.com claude side
cred SOLO-OLD $OLD > "$HOME/.claude/.credentials.json"; ident solo > "$HOME/.claude.json"
/tmp/kae add --no-login --identity solo@example.com claude solo
/tmp/kae profile set main claude main
/tmp/kae profile set side claude side
/tmp/kae profile set solo claude solo

# --- K. doctor names the overtaken directory, and only that one ---
A=$(cd "$(mktemp -d)" && pwd -P); B=$(cd "$(mktemp -d)" && pwd -P)
cd "$A" && /tmp/kae pin main && SA=$(cstore)
cd "$B" && /tmp/kae pin main
# B in the pre-v0.17.0 shape, by hand: strip its credential entry, so B's credential
# resolves to its own config dir instead of the account store A shares. Two ordinary
# bindings of one account cannot hold two different copies any more (see above).
# Not `sed -i`: its in-place flag takes an argument on BSD and not on GNU, and this
# block is meant to be pasted on either.
BF="$B/.config/mise/conf.d/kagikae.toml"
grep -v '^CLAUDE_SECURESTORAGE_CONFIG_DIR' "$BF" > "$BF.tmp" && mv "$BF.tmp" "$BF"
SB=$(store)   # B's credential is its config dir again — that is the point of the edit
cred A-NEW $LATER > "$SA/.credentials.json"   # the tool refreshed A's account store
cred B-OLD $NEW   > "$SB/.credentials.json"   # B has been sitting since before that
# One capture, not three runs over state nothing changes in between: an unscoped
# `kae doctor` sweeps every tool plus the companion and bound-directory checks, ~1.5s
# a call on the machine this was measured on.
/tmp/kae doctor --json > "$HOME/K.json"
test "$(grep -c credential_superseded "$HOME/K.json")" -eq 1
                                        # assert: exactly one directory lost. A count
                                        #   alone would pass as a quiet 0, so the lines
                                        #   below name which one
grep -q "bound to $B is older than another copy of claude/main (the store bound to $A)" "$HOME/K.json"
                                        # assert: B lost, and A is named as where the
                                        #   newer copy is
grep -q "cd $B && kae relogin claude" "$HOME/K.json"  # assert: and the remedy is a login
test "$(grep -c credential_stale "$HOME/K.json")" -eq 0
                                        # assert: 0 — a superseded copy is NOT stale.
                                        #   Both deadlines here are years out; the whole
                                        #   point is that the field the stale check reads
                                        #   does not move on invalidation. The grep above
                                        #   is the positive control: it fails if doctor
                                        #   reported nothing at all

# --- L. relogin logs in *into the bound store* and captures it back ---
FAKEBIN=$(mktemp -d)
# Written a line at a time rather than from a here-document, and that is not a style
# choice. `scripts/smoke-run.sh` evaluates one line at a time, so `cat > f <<'EOF'` is a
# here-doc with no body: the lines below it are then run as commands, and the `exit 9` in
# this fake's own argv check killed the run after 35 of 146 lines. The runner said "every
# line exited 0" while exiting 9, so the whole of L and M silently never ran (2026-08-09;
# the runner now reports that state, and its guard 14 covers it). The alternative is
# SMOKE_WHOLE_FILE=1, which costs the per-line verdict this section wants.
: > "$FAKEBIN/claude"
printf '%s\n' '#!/bin/sh' >> "$FAKEBIN/claude"
printf '%s\n' '[ "$1" = "/login" ] || { echo "unexpected argv: $*" >&2; exit 9; }' >> "$FAKEBIN/claude"
printf '%s\n' '[ -n "$CLAUDE_CONFIG_DIR" ] || { echo "no CLAUDE_CONFIG_DIR" >&2; exit 8; }' >> "$FAKEBIN/claude"
printf '%s\n' 'printf %s "{\"claudeAiOauth\":{\"accessToken\":\"B-RELOGGED\",\"refreshToken\":\"rt-B-RELOGGED\",\"expiresAt\":1830384000000,\"refreshTokenExpiresAt\":1861920000000}}" > "$CLAUDE_CONFIG_DIR/.credentials.json"' >> "$FAKEBIN/claude"
printf '%s\n' 'printf %s "{\"oauthAccount\":{\"accountUuid\":\"u-main\",\"emailAddress\":\"main@example.com\"}}" > "$CLAUDE_CONFIG_DIR/.claude.json"' >> "$FAKEBIN/claude"
# The fake writes where a **pre-split** directory keeps its credential, which is what B
# is. In a post-split directory the credential is at CLAUDE_SECURESTORAGE_CONFIG_DIR, and
# a fake that wrote to CLAUDE_CONFIG_DIR there would leave the store unchanged — kae would
# correctly report `auth_unchanged` (11) and the whole case would read as a kae regression.
chmod +x "$FAKEBIN/claude"; PATH="$FAKEBIN:$PATH"; export PATH
cd "$B"
/tmp/kae relogin > "$HOME/L.out" 2> "$HOME/L.err"; test $? -eq 0   # assert: exit 0
# kae abbreviates the store with `~` in this message, so the assertion has to as well —
# grepping the absolute $SB matches nothing and takes the count line below down with it.
SBREL="~${SB#$HOME}"
grep -qF "CLAUDE_CONFIG_DIR=$SBREL" "$HOME/L.err"
                                        # assert: kae says it is running the flow against
                                        #   this directory's own store, and names it. The
                                        #   fake exits 8 when the variable is unset, so a
                                        #   green run is itself the proof kae exported it
test "$(grep -c CLAUDE_SECURESTORAGE_CONFIG_DIR "$HOME/L.err")" -eq 0
                                        # assert: and ONLY that variable, since B is
                                        #   pre-split; a post-split directory names the
                                        #   credential store beside it. The grep above is
                                        #   this line's positive control
test "$(grep -c 'harvested the newer claude credential' "$HOME/L.err")" -eq 2
                                        # assert: twice, once on each side of the flow
test "$(grep -n 'harvested the newer claude credential' "$HOME/L.err" | head -1 | cut -d: -f1)" \
  -lt "$(grep -n 'complete the claude login flow' "$HOME/L.err" | head -1 | cut -d: -f1)"
                                        # assert: and the FIRST one precedes the flow.
                                        #   The pre-flow pass is the one with something to
                                        #   lose: the write that replaces the copy is the
                                        #   tool's, so nothing after the flow can see what
                                        #   it destroyed (docs/CLI.md § kae relogin
                                        #   Semantics). One occurrence is a regression even
                                        #   though the capture-back assertions below still
                                        #   pass, which is why this counts and orders
test "$(cat "$HOME/L.out")" = "Captured the changed claude credential for claude/main from this directory's store"
                                        # assert: the strong wording, which kae prints only
                                        #   when it observed all three of: the store
                                        #   changed, what is there now is not a tombstone,
                                        #   and the harvest confirmed the account. Any
                                        #   other case prints `Ran the claude login flow in
                                        #   this directory`, so this is the assertion that
                                        #   all three gates passed
grep -q B-RELOGGED "$SB/.credentials.json"   # assert: the login landed in B's own store
snap main | grep -q B-RELOGGED               # assert: and reached the account snapshot
/tmp/kae doctor | grep "is older than" > "$HOME/L2.txt"
grep -q "bound to $A is older than another copy of claude/main (snapshot claude/main)" "$HOME/L2.txt"
                                        # assert: the finding has *moved* — it names A now,
                                        #   because B is the copy that refreshed last. Where
                                        #   the newer copy is reads `snapshot claude/main`,
                                        #   not B's store: the harvest made the two equal
                                        #   and equal deadlines keep the earlier candidate
grep -q "cd $A && kae pin claude main" "$HOME/L2.txt"
test "$(grep -c relogin "$HOME/L2.txt")" -eq 0
                                        # assert: a re-bind from the newer snapshot needs
                                        #   no browser, so this remedy is NOT a relogin.
                                        #   Scoped to the one line, and the two greps above
                                        #   are its positive control

# --- M. outside a binding it is the global re-login, with nothing exported ---
C=$(mktemp -d); cd "$C"
CLAUDE_CONFIG_DIR="$SB" /tmp/kae relogin > "$HOME/M0.out" 2> "$HOME/M0.err"; test $? -eq 64
                                        # assert: 64 — a shell that still exports a bound
                                        #   store (mise active below a bound directory) is
                                        #   refused before the flow: a global login there
                                        #   would land in that store
grep -q 'CLAUDE_CONFIG_DIR points into kae' "$HOME/M0.err"
/tmp/kae relogin > "$HOME/M.out" 2> "$HOME/M.err"; test $? -eq 11  # assert: 11 (auth_unchanged)
grep -q 'captured as claude/solo' "$HOME/M.err"
                                        # assert: the account is the active global one (the
                                        #   preamble captures solo last). The fake refuses
                                        #   with exit 8 because kae exported no
                                        #   CLAUDE_CONFIG_DIR, so nothing changed and kae
                                        #   refuses the capture
grep -q SOLO-OLD "$HOME/.claude/.credentials.json"
                                        # assert: the temp real home still holds what the
                                        #   preamble left there last. The literal is the
                                        #   account the preamble captures **last**, not a
                                        #   fixed name — it writes one payload per account
                                        #   and the final one stays. This has been wrong
                                        #   twice for that reason, each time by one account:
                                        #   `MAIN-OLD` while there were two, then `SIDE-OLD`
                                        #   once `solo` was added (measured 2026-08-08, by
                                        #   running it). A wrong literal matches nothing
                                        #   *and* silently unguards the count below, which
                                        #   is the pair's whole purpose — so re-derive it
                                        #   from the preamble whenever an account is added
test "$(grep -c B-RELOGGED "$HOME/.claude/.credentials.json")" -eq 0
                                        # assert: 0 — paired with the positive line above,
                                        #   because a count for absence prints 0 when the
                                        #   file is missing too. Together they assert the
                                        #   global flow left the real home as it was: the
                                        #   fake `claude` is still first on PATH and writes
                                        #   into whatever CLAUDE_CONFIG_DIR names, and kae
                                        #   exported none. The exit code alone does not
                                        #   say that
```

`grep -c` printing `0` is an assertion on two lines here, so paste the block as-is
rather than under `set -e`.

**M rewritten for the global form of `kae relogin` and the section re-run on
2026-11-15** through `bash scripts/smoke-run.sh` (darwin, file driver, file backend,
temp HOME, `/tmp/kae` built from that tree): every line exited 0.

**K–M PASSED 2026-08-08 on the release tree, 20/20** (darwin 24.6.0, file driver, file
backend, temp HOME, `/tmp/kae` = v0.17.0), run after the preamble alone, each assertion
checked at its own point. **Re-run the same day by an independent review, which found one
of those 20 asserting a literal that matched nothing**: M's positive control still named
`SIDE-OLD` after the preamble grew a third account, so the resting payload was
`SOLO-OLD` — the identical off-by-one-account this same block had already been corrected
for once, and it takes the `grep -c` beside it down with it. Corrected above, together
with L's harvest assertion, which the pre-flow pass in `kae relogin` turns from one line
into two. Both of those are why a passing record is not a substitute for re-running: the
first was a dead assertion inside a green run, and the second is output that moved
under a block nobody had edited. The 2026-08-06 record it replaces was measured before the
per-account credential store landed, which is what made K's two-copies construction
unbuildable as written; the block above now says how the state is reached and why. It had
also been **re-run verbatim after each review round's changes** — round 1 (the hedged
wording, the split remedy,
the store-must-exist refusal) round 2 (the three-gate success wording), round 3
(the emptied-store arm and the reworded warnings) and round 5 (the real-home
assertion below, which was prose until an execution-type review pointed out that
nothing checked it — and whose first written form asserted the wrong literal and so
matched nothing, caught by running it). A block whose expected output
moved and was not re-run is a block that documents the previous release. The `credential_stale = 0`
line in K is the one worth keeping in view: it is what distinguishes this check from
the one beside it, and if the two ever merge it is the assertion that says so.

**An open measurement this check's wording depends on.** `expiresAt` orders two
payloads; it does not say whether they are copies of **one** login or two independent
logins of the same account. Single-use rotation is measured for the first shape (one
credential, refreshed) and is what makes "only the newest can refresh" a fact there.
The second shape is *not* measured: does a fresh `claude /login` invalidate a chain
another directory is still holding? Until it is, `credential_superseded` states the
consequence conditionally ("if the two are copies of one login"), because this
release is what makes the second shape reachable — `kae relogin` in one worktree
mints a fresh chain there, after which the check reports the other worktree's
independent login as behind it. To measure: log in twice for one account into two
bound directories (two real `/login` runs, no bind in between), then use the tool in
the older one and see whether it refreshes. Requires real logins, so it belongs in
real-machine acceptance.

**What this block does not cover.** It never touches `internal/keychain` (the file
driver again), so `kae relogin` against a real per-directory keychain **item** is
unrun — the store read on both sides of the login and the harvest's write would each
be a `security` call there. It also drives a *fake* login: the real `claude /login` is
interactive and its exact post-login file writes are what the assertions above assume.
Both belong in real-machine acceptance rather than here.

## Shell completion for `kae env` and `kae backup`

Both subcommand groups gained a case in all three generated scripts, so this is a
**structural** script change: an already-registered completion file has to be
rewritten before the smoke means anything ([CLI.md](CLI.md) § Keeping completion
current owns how).

Unit-covered, in `internal/cmd`:

- `TestValuedFlagBackend` and `TestCompletionFlagValueRouting` — registrar-derived
  arity and generated shell functions with separated/attached values, boolean
  flags, aliases and subcommands. Bash controls also cover split `=`, quoted
  values, escaped-newline continuation and a UTF-8 byte cursor before a suffix.
  Shell availability follows the syntax test below.
- `TestCompletionPositionalRouting` — each branch's slots and array indices,
  asserted **inside that branch and in order** rather than anywhere in the script,
  per shell. Both are load-bearing: the constructs recur across branches, and one
  branch's two arms hold the same ones, so a whole-script or unordered check passes
  on a branch that was never written or whose arms were swapped.
- `TestEveryPositionalCommandCompletes` — every command in `completionCommands` is
  classified as taking a positional or not, and each one that does has a branch
  that emits candidates in bash, zsh, and fish.
- `TestSubcommandCompletionParity` — each group's sub-verb run, also branch-scoped.
- `TestCompletionScriptsAreSyntacticallyValid` — the generated scripts are parsed
  by the shell they target (`bash --noprofile --norc -n`, `zsh -f -n`, `fish
  --no-execute`; the rc files are skipped so a failure can only be the script).
  Nothing else reaches them: they are Go string constants, so the shellcheck task,
  which walks `scripts/*.sh`, never sees them. A shell that is not installed is
  skipped and said so in the test log; bash is required, or the check would pass
  having checked nothing. Each shell must first **reject** an unterminated `if`,
  because two ways of checking nothing while passing are reachable here — every
  shell accepts an empty file, which is what an unknown script name yields, and a
  flag that does not parse (`zsh --version`) accepts a broken one.
- `TestMiseHookBlockUsesCurrentShellSemantics` — each shell's global completion
  hook names that shell and uses mise's current-shell `script` form. This is the
  semantic distinction a TOML parse cannot prove: omitting `shell` makes mise spawn
  its default inline shell, where a defined completion function cannot reach the
  caller and zsh process substitution does not parse under `sh`.
- `TestCompletionRefreshMigratesExactLegacyMiseHook` and
  `TestCompletionRefreshLeavesNonLegacyMiseBlockUntouched` — refresh replaces the
  exact old kae-owned block while preserving surrounding TOML, but does not infer
  that a foreign or edited block is safe to rewrite.

### Completion real-machine smoke (required before release)

Run `bash scripts/smoke-run.sh '## Shell completion for'`. Bash and zsh are
required; fish remains best-effort. This exercises refreshed registrations and
the real mise current-shell hook, using fresh shell processes and the built
binary's completion backend. It does not simulate a physical TAB key.

```bash
cp scripts/release-smoke/mise-hook.zsh "$HOME/check-mise-hook"
mkdir -p "$HOME/bin" "$XDG_CONFIG_HOME/zsh/completions" "$XDG_DATA_HOME/bash-completion/completions" "$XDG_CONFIG_HOME/kagikae"
go build -o "$HOME/bin/kae" .
export PATH="$HOME/bin:$PATH"
printf '%s\n' '# stale registered completion' > "$XDG_CONFIG_HOME/zsh/completions/_kae"
printf '%s\n' '# stale registered completion' > "$XDG_DATA_HOME/bash-completion/completions/kae"
kae completion --refresh
mkdir -p "$XDG_DATA_HOME/kagikae/accounts/claude/main"
printf 'version = 1\ntool = "claude"\naccount = "main"\n' > "$XDG_DATA_HOME/kagikae/accounts/claude/main/account.toml"
cp scripts/release-smoke/completion.bash "$HOME/check-bash"
bash --noprofile --norc "$HOME/check-bash"
cp scripts/release-smoke/completion.zsh "$HOME/check-zsh"
zsh -f "$HOME/check-zsh"
cd "$HOME"
printf '2\n' | kae completion zsh --install
cp "$XDG_CONFIG_HOME/mise/conf.d/kagikae.toml" "$HOME/completion-before"
printf '[settings]\nexperimental = true\n' > "$XDG_CONFIG_HOME/mise/config.toml"
cat "$HOME/completion-before" >> "$XDG_CONFIG_HOME/mise/config.toml"
rm "$XDG_CONFIG_HOME/mise/conf.d/kagikae.toml"
kae completion --refresh
cmp "$HOME/completion-before" "$XDG_CONFIG_HOME/mise/conf.d/kagikae.toml"
if grep -q kagikae "$XDG_CONFIG_HOME/mise/config.toml"; then exit 1; else test "$?" -eq 1; fi
mise trust "$XDG_CONFIG_HOME/mise/conf.d/kagikae.toml"
export MISE_EXPERIMENTAL=1
zsh -f "$HOME/check-mise-hook" 2> "$HOME/hook-stderr"
test ! -s "$HOME/hook-stderr"
```

Reconfirmed 2026-09-05 on the installed v0.18.1 candidate at `b5e5815`, using
temporary completion registration and refresh paths. Bash and zsh offered every
required candidate above, the no-argument branch stayed empty, and the isolated
mise hook loaded the zsh function without the deprecated spawned-hook warning or a
`sh` process-substitution error.

Reconfirmed 2026-09-05 on the v0.18.2 candidate at `67b6ff2`, with temporary
registration and refresh paths under the smoke harness. Fresh bash and zsh
processes invoked the registered completion functions and returned the required
candidates; `env list` returned none. The generated current-shell mise hook loaded
`_kae` and registered it without stderr output. This checked the shell functions,
not a physical TAB-key interaction.

Reconfirmed 2026-09-06 on the v0.18.3 candidate at `64c4ec3`, using
registered completion files refreshed by that binary under the smoke harness.
Fresh bash/zsh processes returned tools and accounts after valued flags, while
`env list` stayed empty. The generated mise current-shell hook defined `_kae`
and registered it without stderr output. The run exercised completion functions,
not a physical TAB key; fish was unavailable and remains best-effort.

## Switching a per-account credential store

The credential moved out of the bound directory's store and into
`credstore/<tool>/<account>/`, which the binding names through a second env entry
([ADAPTERS.md](ADAPTERS.md) § Per-account credential store). The upstream fact it
rests on — that one shared store survives two simultaneous refreshes while two
copies do not — is measured in the table below, with its negative control; it is
the row this whole surface stands on, so re-verify it on a claude upgrade rather
than trusting this section.

Unit-covered, in `internal/cmd` (`credstore_test.go` and `credstore_binding_test.go` unless noted):

- `TestTwoDirectoriesOfOneAccountShareOneCredential` — the property itself, read
  from both fragments: one credential entry, two different config dirs.
- `TestUnpinPurgeKeepsACredentialASiblingStillBinds`,
  `…AGloballyIsolatedHomeUses`, and `TestUnpinPurgeRemovesACredentialNothingElseBinds`
  — the refcount in all three directions. The third is the one that keeps the guard
  from being "never delete", which every other assertion here would accept.
- `TestALeftoverStoreIsNotGivenAnotherAccountsCredentialDir` and
  `TestAPreSplitStoreKeepsItsOwnCredentialDir` — attribution of a store's credential
  location, which is where a mislabelled harvest would come from.
- `TestRebindMovesTheCredentialEntryInSharedMode` and
  `…AddsTheCredentialEntryToAPreSplitFragment` — the entry follows the **account**,
  including in shared mode, where the config entry deliberately does not move.
- `TestDoctorNamesADirectoryBoundBeforeTheCredentialSplit` — the migration prompt,
  with its own negative case (a directory bound by this kae reports nothing).
- `TestReloginExportsTheCredentialVariable` — the login flow gets both halves.
- `TestGlobalScopeHidesBothHalvesOfABinding` — including that a user-set value
  survives, since kae masks what it wrote and not the variable.
- `TestClaudeSecureStorageConfigDirSplitsTheStores` (`internal/adapter`) — with both
  variables set, the item is namespaced by the credential dir and **not** by the
  config dir, and the identity file stays with the config dir. The negative half is
  the point: a single-variable model passes every "the item is namespaced" check
  while writing the item claude does not read.

### Real-machine smoke for the per-account store (required before release)

Run `bash scripts/smoke-run.sh '## Switching a per-account credential store'`.
The block uses synthetic accounts, the file driver and file snapshot backend;
its upstream fixture accepts only `--version`. Credential-program interceptors
must remain unused. The sequence checks shared credential paths, migration and
repair, reference-counted purge with its account-wide message, and shared-mode
rebind through the built CLI. On a real keychain, the release run covers only the
two-account pin in [ACCEPTANCE.md](ACCEPTANCE.md) § Bound-directory credential store (macOS, no login needed).

```bash
test "$KAE_CLAUDE_DRIVER" = file
mkdir -p "$HOME/.claude" "$XDG_CONFIG_HOME/kagikae" "$HOME/shims" "$HOME/main-app" "$HOME/side-project"
go build -o "$HOME/kae" .
go build -o "$HOME/storecheck" ./scripts/release-smoke/storecheck
KAE_STORE_SMOKE_BIN="$HOME/kae"
printf 'default_profile = "main"\n[security]\nsecret_backend = "file"\n[profiles.main]\naccounts = { claude = "main" }\n[tools.claude]\nenabled = true\n[tools.codex]\nenabled = false\n[tools.agy]\nenabled = false\n[tools.opencode]\nenabled = false\n[tools.cursor]\nenabled = false\n[tools.copilot]\nenabled = false\n' > "$XDG_CONFIG_HOME/kagikae/config.toml"
printf '#!/bin/sh\nprintf "security intercepted\\n" >> "$HOME/credential-calls"\nprintf "could not be found\\n" >&2\nexit 44\n' > "$HOME/shims/security"
printf '#!/bin/sh\nprintf "secret-tool intercepted\\n" >> "$HOME/credential-calls"\nexit 1\n' > "$HOME/shims/secret-tool"
printf '#!/bin/sh\nif [ "$#" -eq 1 ] && [ "$1" = --version ]; then printf "2.1.261 (Claude Code)\\n"; else exit 77; fi\n' > "$HOME/shims/claude"
chmod 700 "$HOME/shims/security" "$HOME/shims/secret-tool" "$HOME/shims/claude"
export PATH="$HOME/shims:$PATH"
test "$(command -v security)" = "$HOME/shims/security"
test "$(command -v secret-tool)" = "$HOME/shims/secret-tool"
test "$(command -v claude)" = "$HOME/shims/claude"
DEADLINE=$((($(date +%s) + 86400) * 1000))
printf '{"claudeAiOauth":{"accessToken":"sk-ant-oat01-MAIN-SYNTHETIC-aaaa","refreshToken":"main-synthetic-refresh","expiresAt":%s,"subscriptionType":"max"}}\n' "$DEADLINE" > "$HOME/.claude/.credentials.json"
printf '{"oauthAccount":{"accountUuid":"main-uuid","emailAddress":"you@example.com","organizationUuid":"main-org"},"projects":{}}\n' > "$HOME/.claude.json"
"$KAE_STORE_SMOKE_BIN" add --no-login claude main
DEADLINE=$((($(date +%s) + 86400) * 1000))
printf '{"claudeAiOauth":{"accessToken":"sk-ant-oat01-SIDE-SYNTHETIC-bbbb","refreshToken":"side-synthetic-refresh","expiresAt":%s,"subscriptionType":"max"}}\n' "$DEADLINE" > "$HOME/.claude/.credentials.json"
printf '{"oauthAccount":{"accountUuid":"side-uuid","emailAddress":"you@example.com","organizationUuid":"side-org"},"projects":{}}\n' > "$HOME/.claude.json"
"$KAE_STORE_SMOKE_BIN" add --no-login claude side
FIRST=$(cd "$HOME/main-app" && pwd -P)
SECOND=$(cd "$HOME/side-project" && pwd -P)
FRAGMENT=.config/mise/conf.d/kagikae.toml
fragvar() { "$HOME/storecheck" fragment "$1" "$2"; }
cd "$FIRST"
"$KAE_STORE_SMOKE_BIN" pin main
FIRST_CONFIG=$(fragvar "$FIRST/$FRAGMENT" CLAUDE_CONFIG_DIR)
SHARED_CRED=$(fragvar "$FIRST/$FRAGMENT" CLAUDE_SECURESTORAGE_CONFIG_DIR)
cd "$SECOND"
"$KAE_STORE_SMOKE_BIN" pin main
SECOND_CONFIG=$(fragvar "$SECOND/$FRAGMENT" CLAUDE_CONFIG_DIR)
test "$FIRST_CONFIG" != "$SECOND_CONFIG"
test "$(fragvar "$SECOND/$FRAGMENT" CLAUDE_SECURESTORAGE_CONFIG_DIR)" = "$SHARED_CRED"
test "$SHARED_CRED" = "$XDG_DATA_HOME/kagikae/credstore/claude/main"
"$HOME/storecheck" credential "$SHARED_CRED" sk-ant-oat01-MAIN-SYNTHETIC-aaaa
"$KAE_STORE_SMOKE_BIN" doctor --json > "$HOME/store-normal.json"
"$HOME/storecheck" normal "$HOME/store-normal.json"
# Deliberately corrupt only the synthetic fragment to reproduce the old unsplit shape.
sed '/^CLAUDE_SECURESTORAGE_CONFIG_DIR = /d' "$FIRST/$FRAGMENT" > "$HOME/unsplit-fragment"
mv "$HOME/unsplit-fragment" "$FIRST/$FRAGMENT"
"$KAE_STORE_SMOKE_BIN" doctor --json > "$HOME/store-unsplit.json"
"$HOME/storecheck" unsplit "$HOME/store-unsplit.json" "$FIRST"
cd "$FIRST"
"$KAE_STORE_SMOKE_BIN" pin main
test "$(fragvar "$FIRST/$FRAGMENT" CLAUDE_SECURESTORAGE_CONFIG_DIR)" = "$SHARED_CRED"
"$KAE_STORE_SMOKE_BIN" doctor --json > "$HOME/store-repaired.json"
"$HOME/storecheck" normal "$HOME/store-repaired.json"
"$KAE_STORE_SMOKE_BIN" unpin --purge > "$HOME/purge-first.txt" 2>&1
grep -Fq '1 other binding(s) still use the claude credential for main, so it is left in place instead of deleted' "$HOME/purge-first.txt"
"$HOME/storecheck" credential "$SHARED_CRED" sk-ant-oat01-MAIN-SYNTHETIC-aaaa
cd "$SECOND"
"$KAE_STORE_SMOKE_BIN" unpin --purge > "$HOME/purge-last.txt" 2>&1
grep -Fq "Removed the claude credential this account's bindings shared; no binding still uses it ($SHARED_CRED)" "$HOME/purge-last.txt"
"$HOME/storecheck" removed "$SHARED_CRED"
"$KAE_STORE_SMOKE_BIN" pin main
BEFORE_REBIND=$(fragvar "$SECOND/$FRAGMENT" CLAUDE_CONFIG_DIR)
"$KAE_STORE_SMOKE_BIN" pin claude side
test "$(fragvar "$SECOND/$FRAGMENT" CLAUDE_CONFIG_DIR)" = "$BEFORE_REBIND"
SIDE_CRED=$(fragvar "$SECOND/$FRAGMENT" CLAUDE_SECURESTORAGE_CONFIG_DIR)
test "$SIDE_CRED" != "$SHARED_CRED"
test "$SIDE_CRED" = "$XDG_DATA_HOME/kagikae/credstore/claude/side"
"$HOME/storecheck" credential "$SIDE_CRED" sk-ant-oat01-SIDE-SYNTHETIC-bbbb
test ! -s "$HOME/credential-calls"
```

Reconfirmed 2026-09-05 on the v0.18.1 candidate at `b5e5815`, with the file driver,
file secret backend and all HOME/XDG/application roots isolated by the smoke harness.
Both directories shared one account credential store, the migration finding appeared
and cleared at the documented points, the reference-counted purge kept then removed
the credential, and the shared-mode rebind changed only the credential-store entry.

Reconfirmed 2026-09-05 on the v0.18.2 candidate at `67b6ff2`, with the file driver
and file secret backend under the smoke harness. Shared credential paths, distinct
config paths, migration warning/repair, reference-counted purge and shared-mode
rebind passed. The purge assertions inspect `/claudeAiOauth`: the file driver
removes that member and may leave the surrounding JSON file in place.

Reconfirmed 2026-09-06 on the v0.18.3 candidate at `64c4ec3`, with synthetic
accounts, the file driver and file secret backend under the smoke harness.
The shared credential/distinct config paths, migration finding and repair,
reference-counted purge and its account-wide wording, and shared-mode rebind all
passed. Credential-program interceptors recorded no calls. This verifies the
file-driver flow only.

## Upstream Behaviour Assumptions

kae drives undocumented upstream state, so it depends on two different kinds of
fact: the **layout** (where the credential lives, what shape it has) and the
**behaviour** (what the tool does with it at runtime). Every adapter guards the
layout — an unrecognized shape refuses with exit 10, and `kae doctor <tool>`
reports what was detected. **Nothing guards the behaviour.** An upstream release
that keeps the layout byte-identical and changes only what the tool *does* passes
every guard kae has.

That is not hypothetical. `/oauthAccount` was originally left alone because Claude
Code was measured self-healing it. The measurement was right but incomplete: the
self-heal is gated behind a 24h `profileFetchedAt` TTL that every token refresh
renews without rewriting `emailAddress`, so for a credential in daily use it never
fires. The layout never changed, no check fired, and switched sessions kept
displaying the previous account until a user noticed by hand. The assumption was
real and load-bearing, and it **was not written down as a verifiable item** —
which is the gap this table closes.

Note the shape of that mistake, because the rows below are worded to avoid
repeating it: the assumption was recorded as an absolute ("claude self-heals it")
when the fact was conditional ("claude self-heals it when its cache is over 24h
old"). Write the condition down, or the next session will diagnose the condition
firing as a new upstream change.

Two offline `doctor` checks watch the table between releases:

- `identity_drift` — a tool's identity-only artifact no longer matches what kae
  applied: for the active account, and (since v0.17.0) for a bound directory's own
  store against the account its fragment binds. Catches an assumption that has
  *already* broken.
- `upstream_version` — the installed tool is a newer major/minor than the
  `VerifiedVersion()` its adapter declares. Flags the release where one *could*
  have broken, before it costs a wrong-account session. Patch bumps stay silent
  except for Claude Code, which also warns past the release its renewal paths
  were trialed on (docs/ADAPTERS.md "Verified Upstream Versions"),
  and **cursor is exempt**: its date version would make every new build month look
  like a minor bump, so its adapter declares `""` and doctor never reports it
  (docs/ADAPTERS.md "Verified Upstream Versions"). Cursor's rows are therefore due
  on the release acceptance run, not on a doctor warning.

A warning from either means: work that tool's rows below, then update the
adapter's `VerifiedVersion()`, its `VerifiedOn()` and the version recorded here
**in the same commit**. Those are not the whole set —
[.claude/skills/upstream-auth-drift/SKILL.md](../.claude/skills/upstream-auth-drift/SKILL.md)
§ Re-record is normative for it, and is where this chain ends rather than at the
adapter comment that sent you here.

**For a tool whose source is public, the cheapest form of that work is a
tag-to-tag diff of the files the rows name**, which is offline, needs no
real-machine gate, and produces a stronger answer than re-reading one version:
identical files prove the assumption held rather than merely that it still looks
right. codex is the only such tool today. Run it as
`gh api -H "Accept: application/vnd.github.raw"
"repos/openai/codex/contents/<path>?ref=rust-v<version>"` for each tag, then `diff`,
with `<path>` copied whole from this table — **this table is the one copy of where
codex keeps what kae reads**, so a file that moves upstream is corrected here and
cited from elsewhere rather than re-listed:

| What | `<path>` |
|---|---|
| the keyring item's store key and codex's own scoped delete | `codex-rs/login/src/auth/storage.rs` |
| `CODEX_HOME` canonicalization | `codex-rs/utils/home-dir/src/lib.rs` |
| the store-mode resolution | `codex-rs/core/src/config/auth_keyring.rs` |
| `AuthCredentialsStoreMode` | `codex-rs/config/src/types.rs` |
| `cli_auth_credentials_store` | `codex-rs/config/src/config_toml.rs` |
| the `secret_auth_storage` `FeatureSpec` | `codex-rs/features/src/lib.rs` — **not** `codex-rs/features/src/feature_configs.rs` |
| the `"https://api.openai.com/auth".chatgpt_account_id` claim in the id_token and the access token, which kae's codex conflict verdict compares against `tokens.account_id`; and the id_token's `"https://api.openai.com/auth".chatgpt_user_id` / `user_id` and top-level `email` / `"https://api.openai.com/profile".email`, which kae's codex owner comparison reads (`IdClaims`, `AuthClaims`, `parse_chatgpt_jwt_claims`) | `codex-rs/login/src/token_data.rs` |

The paths are whole on purpose. This paragraph carried them without their
`codex-rs/` prefix until 2026-08-16, which 404s at **every** tag — the same failure a
moved file gives, so it cannot be told from one — and that drift is the argument for
the table: the assumption rows below had the prefix all along, and nothing compared
the two copies. **A 404 on a path copied whole is therefore upstream having moved it**:
find the declaration by name in the repository and correct the table in that commit.
What each run showed is on the assumption rows themselves, which is where a reader
needs it, and each says which half of itself the reading covers.
**Compare the declaration, not the file, when the file also changed** — at 0.147.0
`features/src/lib.rs` gained unrelated features while the `SecretAuthStorage` spec did
not move a byte — and **check the hit count is non-zero on both sides**, since a
grep-versus-grep comparison of two empty results reports "identical". That last one is
not hypothetical: grepping `feature_configs.rs` for `secret_auth_storage` returns zero
at both tags, which is why the table above names the file rather than the crate. Verifying an assumption always means launching a **fresh** tool process
— a still-running session and a byte-compared payload both prove nothing.

### claude (verified on 2.1.353)

**The heading is not evidence that every row under it was re-run on that version, and
here it is not true of most of them.** The paragraphs below record what the latest
pass re-measured and what it did not, and say which *half* of a row a partial
remeasurement covered. A row's own text gives its earlier provenance, which is
**not** uniform: some rows name a measurement and a build, and several — the rows a
real login gates, plus the mixed-state one — name only a procedure, so for those
nothing here records when they were last true. Being login-free does not make a row
re-measured (the host-managed provider row is login-free and was not re-read on
2.1.353). Grep the claude rows for a date; the ones with none are the procedure-only
set.

Re-measured 2026-12-19 on 2.1.353: a temp-HOME `security` shim reached both service
families for the default store, the config-dir hash, a trailing slash, an empty
secure-storage directory, a separate secure-storage directory, a decomposed
non-ASCII directory, a relative value from two working directories, and the
invalid-USER fallback to `claude-code-user`; every suffix matched a hash computed
outside kae, and the decomposed value matched only its composed form's hash.
`mise run naming-agreement` matched the same cases against the production writer.
The relative value also wrote
`.claude.json` under `relative/` in each working directory, so the identity path
resolves against the cwd at runtime. `CLAUDE_CODE_CUSTOM_OAUTH_URL` set to an
unapproved endpoint threw before any keychain call.
`SELF_HOSTED_RUNNER_HOST_CONFIG_DIR` gave the negative result described below.

**Offset reads no longer apply** on bytecode builds (2.1.346, 2.1.347, 2.1.353; see the
"JS shipped as Bun bytecode" paragraph of the upstream-auth-drift skill's
[references/measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md)).
This pass therefore could not re-read the suffix function, the service assembly, the
NFC rule in code, the account-attribute character class, the 24h `profileFetchedAt`
comparison or the host-managed file checks; the NFC rule, the account-attribute
fallback and the relative-value behaviour above come from runtime evidence.

Not re-established on 2.1.353, with the latest pass that did:

- The suffix function, service assembly, identity-path code, account-attribute
  character class and `profileFetchedAt` TTL comparison were last read 2026-10-07 on
  2.1.288.
- The raw `CLAUDE_CONFIG_DIR` resolver code (the relative-value row's file half) was
  last re-read 2026-09-06 on 2.1.261. Its runtime half is the 2.1.353 run above.
- The host-managed credential-file checks keep the row's 2.1.260 reading,
  re-established 2026-09-06 on 2.1.261 together with the file's environment
  injection; 2026-09-29 on 2.1.282 partly re-read them (size, mode, uid, pid and
  process start).
- The rows a login, refresh, real account or switch gates keep the provenance
  written on them. None was re-run in the 2.1.261, 2.1.282, 2.1.284, 2.1.288 or
  2.1.353 passes. The release run of
  [ACCEPTANCE.md](ACCEPTANCE.md) § Real-Machine Acceptance (release only) re-runs the
  real-machine switch, rollback and bind.
- Bundle-pair comparison: literal counts only; bytecode cannot be diffed as text.

Recorded from the 2026-09-04 pass on 2.1.260, because it is a **negative** result and
nothing else would keep it: `SELF_HOSTED_RUNNER_HOST_CONFIG_DIR` does **not** move the
credential, though it does outrank `CLAUDE_CONFIG_DIR` somewhere. Both halves are
derivations rather than claims. The precedence is one offset-read window on 2.1.260,
in a function whose neighbours are runner file-walking rather than credentials:
`let r = process.env.SELF_HOSTED_RUNNER_HOST_CONFIG_DIR || process.env.CLAUDE_CONFIG_DIR
|| join(homedir(), ".claude")` — so **one** site was seen and no claim is made about
any other. The negative is the shim, run both ways: set alongside `CLAUDE_CONFIG_DIR`
the service still carried the `CLAUDE_CONFIG_DIR` hash, and set alone the service was
the unsuffixed name, which is what the credential path would look like with the
variable unset. The shim was re-run both ways 2026-09-06 on 2.1.261 and 2026-12-19 on
2.1.353 with the same result. kae therefore needs no entry for it; what would change that is a build
reading it in the resolver the row below names, and that is the same shim run to
re-check.

| Assumption | How to verify |
|---|---|
| The credential alone authenticates: applying `/claudeAiOauth` (keychain payload or `.credentials.json`) is the whole login | `kae use claude <acct>`, then `claude -p "say AUTH-OK" </dev/null` in a **new** process returns a reply, not "Not logged in" |
| `/oauthAccount`'s self-heal is **TTL-gated**: claude refetches the profile and rewrites `emailAddress` only when the cached object is incomplete or its `profileFetchedAt` is over **24h** old, and a token refresh renews that timestamp without rewriting `emailAddress` / `accountUuid` | `kae use claude <other>` with a snapshot captured **within** 24h, launch claude, diff `~/.claude.json`: `oauthAccount.emailAddress` is the value kae wrote and does **not** revert. Then age it (`profileFetchedAt` older than 24h) and launch claude again: it now refetches and rewrites `emailAddress` + `profileFetchedAt` on its own. If the TTL ever stops applying, kae's identity switch becomes redundant (not harmful) — record that here rather than dropping the artifact silently |
| `claude /login` rewrites `accountUuid` / `emailAddress` / `organizationUuid` unconditionally (no TTL), and a token **refresh** rewrites none of them | Log in to another account with `claude /login`, diff `~/.claude.json`: those three keys change. Let a session run long enough to refresh the token and diff again: `profileFetchedAt` and the plan fields change, those three do not. kae's `IdentityKeys` (the keyed identity comparison) is exactly this set — if a refresh starts rewriting them, `identity_drift` will warn on correct switches again |
| `refreshTokenExpiresAt` is the **login's absolute expiry**, not a rolling window: `expiresAt` (the access token, ~8h) moves forward on every refresh, this one is set when `/login` runs and stays put. Claude Code warns `Your login expires in N days · run /login to renew` **three days** ahead of it (v2.1.203+; five days before v2.1.217) | Two independent confirmations, no login needed for either. **Upstream documents the warning and its threshold** ([Renew an expiring login](https://code.claude.com/docs/en/authentication)), and it states the warning is informational and that authentication keeps working "until the login actually expires". **The operator confirms (2026-07-31) that the warning appears only near the end, not at every startup**, and that their own re-login cadence is roughly a month — both of which are impossible if the field were a short rolling window. ⚠️ **A 2026-07-31 measurement recorded here as "≈2 days on 2.1.220, from a fresh login's credential" is retracted**: a two-day login would force a re-login every two days, which contradicts both the observed cadence and upstream's own warning behaviour. It was most likely read from a credential that was already old, since `relogin_by − captured_at` measures the time *left* at capture, not the lifetime. Re-measure only from a credential captured immediately after a completed `/login`, and record the login date alongside it. **Re-measured 2026-08-04 on 2.1.220 exactly that way** — a credential read straight after a completed `/login` carried `refreshTokenExpiresAt` **27 days** out (login 2026-08-04, deadline 2026-08-31) — which matches the observed monthly cadence and leaves `credential_expiring`'s seven-day lead time comfortable. The retracted two-day figure is dead; use 27 days as the measured lifetime and re-measure the same way if it ever matters again. kae depends on this in two places: the "recoverable without a re-login" predicate needs the field to exist at all (if it disappears kae falls back to presence alone and under-warns), and `credential_expiring`'s seven-day lead time needs the lifetime to be comfortably longer than seven days — a month satisfies that, two days would not |
| **`Revoked` cannot tell an emptied token from a missing one**, and kae's reading of "this payload carries no usable token" is `accessToken` and `refreshToken` both being absent-or-empty. The measured tombstone (row below) has them **present and empty**, so the two agree today — but a payload that simply does not carry those key *names*, which is what an upstream field rename looks like, reads as revoked while being a working login | Decide it in one read: a renamed-token payload still has a plausible future `expiresAt` and a token value under some other key, a tombstone has neither. kae deliberately keeps the wider reading rather than requiring the keys to exist, because the failure directions are not symmetric: over-reading revoked makes the harvest and both restore paths *decline* to touch the copy (safe), while under-reading it would let a logged-out payload be adopted as a live login. What the wider reading may **not** do is license a claim about the tool — hence the rollback warning says "carries no usable token", never "cannot log in" (docs/CLI.md § `kae rollback --json`). Flagged by review 2026-08-05; the same shape as the `expiresAt`-unit row above |
| A refresh that fails with `invalid_grant` makes claude **tombstone** the credential in place: `accessToken: ""`, `refreshToken: ""`, `expiresAt: 0` — while **`refreshTokenExpiresAt` is retained**. So the tombstone is what kae can see, and it appears only *after* the tool has tried and failed: before that attempt an already-invalidated credential carries an untouched deadline and reads as healthy | Run-confirmed 2026-08-04 on 2.1.220 by the rotation procedure in the row below, whose store C held a genuinely rejected refresh token: afterwards its payload had an empty refresh token (the sha256 of the empty string is the giveaway) and `expiresAt: 0`, with `refreshTokenExpiresAt` unchanged. kae reads the blanked form as invalid, not as "no expiry recorded"; if upstream instead deletes the item, the logged-out guards cover it. The retained deadline is the load-bearing half — it is why `credential_stale` cannot report an invalidated copy until something has already failed |
| A refresh **rotates** the refresh token, and the superseded one is **single-use**: the server rejects it. `expiresAt` moves forward on every refresh, so it orders two copies by which refreshed last; `refreshTokenExpiresAt` does not move (row above) and therefore cannot. **The consequence is the load-bearing part: two stores holding copies of one account's credential invalidate each other.** The first to refresh keeps working; the other runs on its still-valid access token for up to its ~8h remaining life and then fails mid-session with `Failed to authenticate: OAuth session expired and could not be refreshed`. Until that attempt the doomed copy is **indistinguishable from a healthy one offline** — its deadline is untouched and the tombstone (row above) is only written afterwards | Measured 2026-08-04 on 2.1.220 **without touching any real account**: `claude /login` into a throwaway `CLAUDE_CONFIG_DIR` (call it A), then two *file* copies of A's credential with `expiresAt` moved into the past, then `claude -p "…" --model haiku` against each with `CLAUDE_CONFIG_DIR` pointed at it. A store with no keychain item yet reads the file, so seeding needs **no keychain write** — which is what keeps this procedure safe to re-run. B refreshed and its refresh token changed value; C, still holding A's original token, was rejected with that message. Compare **sha256 prefixes only**, never token values. Delete both per-directory items afterwards (`security delete-generic-password -a "$USER" -s "Claude Code-credentials-<sha8>"`) or they linger where nothing can enumerate them. Do this with a throwaway login, never an account in use: a server doing reuse detection could revoke the whole chain. Every kae mechanism that keeps a credential **copy** rests on this row — the per-directory materializers, the global isolated home, backups, and `kae use` applying a capture-time snapshot |
| **One shared credential store survives two simultaneous refreshes, including from two *different* config dirs.** Two processes whose `CLAUDE_CONFIG_DIR` differ but whose `CLAUDE_SECURESTORAGE_CONFIG_DIR` is the same both authenticate, and the shared item rotates once — the losing process does **not** tombstone it. Same for two processes in one identical config dir. This is the premise any "one credential copy per account" design rests on, and it is the *opposite* of the copies case in the row above, so the two must never be conflated | Measured 2026-08-04 on 2.1.220, throwaway login, four consecutive rounds. Seed the shared store, move its `expiresAt` into the past, and start both `claude -p … --model haiku` probes from one thread pool; read the shared payload's refresh-token sha256 prefix before and after. **Run the negative control in the same session or the result is worthless**: give each process its own store holding a *copy* of the same credential and it comes back 1/2, the loser reporting `OAuth session expired and could not be refreshed` and tombstoning its own store. Shared → 2/2 and no tombstone, copies → 1/2 and a tombstone, is the discrimination that makes this row mean something. ⚠️ Two confounds bit this measurement: seeding a store as a **file** makes the first refresh promote it to a keychain item and delete the file, so the *other* process reports `Not logged in · Please run /login` for a reason that has nothing to do with rotation — always re-run once the credential is keychain-resident, and read the message, since "not logged in" (nothing found) and "session expired" (found and refused) are different findings. Nothing here observes that the two refreshes truly overlapped, so this shows a shared store *can* take concurrent use, not that contention was exercised in every round |
| `expiresAt` is an **absolute** epoch (milliseconds since 1970), not a duration. This is the unit every ordering of two copies rests on: `supersedes` compares the two values and nothing else, so a change to relative seconds under the same field name — the `expires_in` / `expires_at` confusion common in OAuth payloads — would leave every copy carrying a small positive number that still parses, still passes `orderable`, and orders **arbitrarily**. kae's only defense against a meaningless deadline is the zero value (`EpochToTime` maps `n <= 0` to the zero time and `orderable` rejects that), which catches a value that is absent or non-numeric and cannot catch one that is merely in the wrong unit | Read one live payload: `expiresAt` is ~13 digits and decodes to a timestamp a few hours ahead (`python3 -c 'import sys,datetime;print(datetime.datetime.fromtimestamp(int(sys.argv[1])/1000))' <value>`), while `refreshTokenExpiresAt` decodes weeks ahead. A 10-digit value would be seconds and a 4-digit one a duration; either means every `supersedes` comparison in kae is meaningless and the harvest and both restore paths must be re-derived, not patched. Flagged by review 2026-08-05 as the next instance of the defect that shipped in this release — the assumption was load-bearing and unwritten |
| The keychain payload must round-trip **verbatim**; a re-serialized payload makes Claude Code reject the credential | Capture → apply → fresh-process auth check on macOS with the real keychain driver. A byte-compare of the stored payload does not cover it: an equivalent-but-re-encoded payload is exactly this failure |
| `~/.claude.json` is mixed state whose other keys must survive a pointer patch | `git`-diff `~/.claude.json` across a switch: only `/oauthAccount` changes; `projects`, `mcpServers`, onboarding and cache keys stay byte-identical |
| **Where the credential resolves to** is a rule, not a constant. The keychain service is `Claude Code` + the build's OAuth suffix + `-credentials` + a per-config-dir suffix. That last suffix is empty only while `CLAUDE_CONFIG_DIR` is unset or empty; otherwise it is `-<first 8 hex of sha256(value)>` over the env string **NFC-normalized** — no `resolve`, no cleaning, so a trailing `/` hashes to a different item, and a decomposed non-ASCII component hashes as its composed form. Reads try keychain first and fall back to `<configDir>/.credentials.json`; a write goes to keychain and **deletes that file** when the item was previously absent. `CLAUDE_SECURESTORAGE_CONFIG_DIR`, when set, replaces `CLAUDE_CONFIG_DIR` as both the hash input and the file's directory — and set to the *empty string* it drops the suffix entirely, collapsing every config dir onto one shared item. **Both of those halves are run-confirmed** (2026-08-04, 2.1.220, shim below): with the two variables set to different directories the logged service carries `sha8` of the **securestorage** one, and with it empty the service is the unsuffixed name. Consequently the credential's location is separable from the config dir's — sessions and the identity file follow `CLAUDE_CONFIG_DIR` while the credential follows this variable, which is the mechanism a per-account credential with per-directory sessions would use. Also visible in the same log: claude probes a **second service family**, `Claude Code[-<sha8>]` without `-credentials`, tracking the same suffix rule. No item of that family exists on the measured machine, so nothing is known to write it — but kae models only the `-credentials` one, and "every service one login writes" is the enumeration this table exists to keep honest | Shim `security` rather than logging in. Put an executable ahead of `/usr/bin` on `PATH` that appends `"$*"` to a log and exits 44 (item-not-found), then run `env -i HOME=<temp> PATH=<shim>:/usr/bin:/bin USER="$USER" CLAUDE_CONFIG_DIR=<dir> claude -p hi </dev/null`. The logged `-s <service>` is the name claude actually resolves; check the suffix against `python3 -c 'import hashlib,sys,unicodedata;print(hashlib.sha256(unicodedata.normalize("NFC",sys.argv[1]).encode()).hexdigest()[:8])' <dir>` — the NFC step is not optional, and a `<dir>` with a decomposed non-ASCII component is the case that needs it. Re-run with a trailing slash, with `CLAUDE_SECURESTORAGE_CONFIG_DIR=`, and with it set to another dir to cover all four branches. **No login and no real-keychain access**, so this row is re-verifiable in seconds on any macOS machine — prefer it to the old seed-and-wait-for-refresh procedure. The delete-on-write half is the exception: it is read from the composed store's `update()` in the bundle (`if the keychain read returned absent, delete the plaintext file`) and reproducing it at runtime needs a live refresh token, so treat that half as **source-confirmed, not run-confirmed**. kae reproduces the rule in `claude.keychainService`, so every mechanism that sets `CLAUDE_CONFIG_DIR` writes into the item that config dir resolves to. Recording *storage resolution* as a verifiable rule is the lesson: kae had verified "the credential is at X" and never "how the tool decides where X is", and modelling the name as a constant is exactly what let a bound directory run the previous account with every offline guard green **Re-measured 2026-09-04 on 2.1.260 and unchanged**, all four branches, each against a hash computed outside kae: a bare config dir, a different `CLAUDE_SECURESTORAGE_CONFIG_DIR`, that variable set empty, and a trailing slash. A decomposed non-ASCII value normalized to the independently computed composed-form hash. The second service family is still probed too. The delete-on-write half retains its older source-only provenance; this pass did not exercise a live refresh. |
| The **OAuth suffix** renames *both* stores, not just the keychain one: the service is `Claude Code<suffix>-credentials[-<sha8>]` **and** the identity file is `.claude<suffix>.json` in the same config dir. The suffix is `-custom-oauth` whenever `CLAUDE_CODE_CUSTOM_OAUTH_URL` is **non-empty** (an empty value is falsy and changes nothing; an *unapproved* endpoint makes claude throw rather than fall back), otherwise it comes from the build channel — `""` production, `-local-oauth`, `-staging-oauth` — which a released binary hard-codes to production, so the environment can only ever produce `""` or `-custom-oauth` | Source-read from the installed bundle, 2026-07-30 on 2.1.220, no login and no keychain access. The bundle is one Mach-O with the JS inline, so read it by offset: `B=$(realpath "$(command -v claude)")`, `grep -oab -- '-custom-oauth' "$B" \| cut -d: -f1`, then `dd if="$B" bs=1 skip=<offset-400> count=1400 2>/dev/null \| LC_ALL=C tr -c '\11\12\15\40-\176' '.'`. A `grep -oa` with a wide context pattern **times out** on 266 MB and `strings` is useless (one giant string) — offsets then `dd` is the technique. Three sites must agree: the suffix function (`if (process.env.CLAUDE_CODE_CUSTOM_OAUTH_URL) return "-custom-oauth"`, else `switch` on a channel function that `return"prod"`), the service assembly (`` return `Claude Code${…OAUTH_FILE_SUFFIX}${"-credentials"}${o}` ``, at the `"-credentials"` literal), and the identity path (`` let e=`.claude${…}.json` ``, plus a loop over all four suffixes). Cross-check with the shim run above and `CLAUDE_CODE_CUSTOM_OAUTH_URL` set. kae **refuses** claude (exit `5`) on a non-empty value rather than computing the suffix, because the build-channel half is not visible from the environment at all — a recorded gap (docs/ROADMAP.md), and modelling one of the three sources would stay silently wrong for the other two **Re-read 2026-09-04 on 2.1.260 and unchanged**: the suffix function, service assembly and identity path still agree, and the channel function still returns production. |
| A **host-managed provider** is a third credential source: with `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST` truthy, claude reads the JSON file `CLAUDE_CODE_HOST_CREDS_FILE` names — rejecting it unless it is absolute, ≤64 KiB, owned by the caller, not group/other-readable, and carries a live `pid`/`procStart` and an unexpired `expiresAt` — and injects its `env` entries, with the token landing in the variable `CLAUDE_CODE_HOST_AUTH_ENV_VAR` names (default `ANTHROPIC_AUTH_TOKEN`). `ANTHROPIC_UNIX_SOCKET` marks the same host-managed mode | Same offset-read technique at the `CLAUDE_CODE_HOST_CREDS_FILE` literal (2.1.220): one function validates and parses the file, another gates on the truthy `…MANAGED_BY_HOST` and writes `process.env`. kae cannot name the destination variable when the host renames it, so it warns on the four mechanism variables instead (docs/ADAPTERS.md "Environment conflicts"). A warning, not an unsupported refusal — this moves what authenticates, not where kae writes **Re-read 2026-09-04 on 2.1.260 and unchanged**: the truthiness-helper gate was traced to the host-creds read, whose absolute-path, 64 KiB, owner/mode, live `pid`/`procStart` and expiry checks remain together. The same path filters and injects the file's `env`, and still derives the token variable from `CLAUDE_CODE_HOST_AUTH_ENV_VAR` with `ANTHROPIC_AUTH_TOKEN` as its default. The shared host-mode predicate still includes `ANTHROPIC_UNIX_SOCKET`; all four mechanism literals remain non-zero. |
| A **relative** `CLAUDE_CONFIG_DIR` is used verbatim: claude resolves it against its own working directory, so kae (invoked from anywhere in the project) reads and writes different *files* — but **not** a different keychain item, because the service name hashes the variable's raw value rather than a resolved path | Read the resolver out of the bundle: `grep -oab -- 'env.CLAUDE_CONFIG_DIR' "$B"` then a `dd` window at each offset (technique in the row above). At 2.1.220 it is `AIl(){return process.env.CLAUDE_CONFIG_DIR}` and `fn = Vr(() => (AIl() ?? join(homedir(), ".claude")).normalize("NFC"), AIl)` — NFC and no path resolution — with the identity path `join(process.env.CLAUDE_CONFIG_DIR \|\| homedir(), ".claude<suffix>.json")`. Corroborating literal in the same bundle: a subprocess's value must match the parent's "same path, same separators". kae warns (`env_conflict`) and keeps honoring the value **Re-read and re-measured 2026-09-04 on 2.1.260 and unchanged**: the credential and identity paths still join the raw relative base without resolving it, while shim runs from two working directories produced the same service suffix from the independently hashed raw value. |
| The keychain item's **account attribute** is a two-step rule: choose a non-empty `$USER`, otherwise the OS username; then accept that chosen value only when it matches `^[a-zA-Z0-9._-]+$`, falling back to the literal `claude-code-user` when it does not. An invalid non-empty `$USER` does **not** fall through to the OS username | The shim log's `-a <account>` names it. It is load-bearing because claude's reads are account-scoped (`find-generic-password -a <account> -s <service>`): an item kae writes under a different account attribute is invisible to claude even when the service name matches exactly **Re-measured 2026-09-04 on 2.1.260 and unchanged**, from the shim log and the character-class test beside it in the bundle, including a valid `$USER` and the invalid-non-empty fallback. |
| **The session directory name is a rule kae re-implements**, not a lookup: the rule is [CLI.md](CLI.md) § kae ls Semantics (`claude.SessionDirName`), and the `kae ls claude` session row rests on it. Measured 2026-09-30 on 2.1.284 on macOS (no mismatch over every case not using `CLAUDE_CODE_PROJECT_DIR_NAME`): `claude -p` under `env -i`, a scratch `HOME` and `CLAUDE_CONFIG_DIR`, a bogus API key and a local listener answering 401 wrote the transcript and `memory/` at session start, and a `SessionStart` hook's `transcript_path` named the directory; a subdirectory and a linked worktree each had their own, `memory/` only under the root's name (an empty `.git` directory counted as a root); an invalid variable value, one set only in a settings `env` block, or one without `CLAUDE_CONFIG_DIR` was ignored. The name itself was matched again the same day with `claude project purge --dry-run <path>`, which found the state under the derived name for a 250-character path, a path with CJK, an astral character and punctuation past 200 characters, a 190-character accented path and a decomposed (NFD) `café`. Re-run 2026-12-19 on 2.1.353: the dry-run lookup matched a plain path, a 310-character path (last component 240), CJK, an astral character with punctuation past 200 characters, an accented path and an NFD `café`, and a path with no state printed `No Claude Code project data found` (exit 1). **Not measured or known limits**: a seven-character hash suffix; the write side on versions other than 2.1.284, and the lookup on versions other than 2.1.284 and 2.1.353; Linux, where the filesystem is case-sensitive and the directory comes from `getcwd`; `/cd` or `EnterWorktree` relocating a transcript; the write side of an NFD or overridden path (`purge` is a lookup, so it does not show where a write lands). claude's lookup also tolerates a name over 200 characters whose hash suffix differs when the transcript's recorded cwd matches, while kae matches the name exactly, so such a directory shows as `(missing)`. | Scratch `CLAUDE_CONFIG_DIR` and `HOME` (never the real ones): put a directory named `ProjectDirName(<path>)` holding an empty `{}` `.jsonl` under `projects/`, then `claude project purge --dry-run <path>` must say it would delete that directory (and `No Claude Code project state found` for a directory named otherwise; 2.1.353 prints `No Claude Code project data found`; `claude purge` is the new name and the old one is accepted) — `purge` deletes, so run it only with the dry-run flag and a scratch config. Run it for a plain path, one over 200 characters, CJK, an astral character and NFD. The write side of NFD and of the override is `claude -p` in the same scratch environment (bogus key, local 401 listener), listing `projects/` afterwards. The two literals the rule lives in are the `Upstream Literal Fingerprints` rows `CLAUDE_CODE_PROJECT_DIR_NAME` and `replace(/[^a-zA-Z0-9]/g,"-")`; re-run this row when a count moves and, since on a bytecode build the second counts 0 and the first only shows the name exists (§ Upstream Literal Fingerprints), on every claude re-verification. |
| Claude Code 2.1.346 and later records a conversation's owner and an approved account move in the shapes [ADAPTERS.md](ADAPTERS.md) § Verified Upstream Versions records. kae reads both and refuses to trust any other shape | The reader's contract tests in `internal/adapter/claude` (`TestReadAccountMoveApprovals`, `TestReadSessionOwner`) pin the observed shape against fixtures. Re-check the live shape by choosing "Continue, and don't ask again" in a disposable `HOME` and comparing key names only |
| A token **renewal** keeps the `accountUuid` and `organizationUuid` claude stores beside the grant in `claudeAiOauth`. That is the premise of claude's owner comparison ([ADAPTERS.md](ADAPTERS.md) § Claude Code), which would decline an ordinary renewal of the same account if a renewal changed either id, and would stop comparing if a renewal dropped them | Compare the two ids in `claudeAiOauth` before and after one renewal, printing only their presence and equality. Observed on 2026-12-13 with stock 2.1.339 against the production provider, in one run for one account after a renewal from an access token expired about 90 minutes earlier: both ids present and unchanged, and the profile endpoint named the same account and organization. A re-check spends a production refresh grant, so it needs a person's approval; in one observed run, reading the status did not renew an expired access token |

### Other tools

| Tool | Assumption | How to verify | Verified on |
|---|---|---|---|
| codex | `auth.json` holds only auth state, so the whole file may be swapped | switch, then a fresh process names the applied account — `account/read` on a new `codex app-server --listen stdio://` returns its email (`codex login status` prints only the auth mode, `Logged in using ChatGPT`, `cli/src/login.rs:476` at `rust-v0.160.1`); `config.toml` and history are untouched | 0.146.0 (source re-read 2026-08-04; no switch is recorded for it). Read 2026-10-07 on 0.160.1 without a switch: `AuthDotJson` (`login/src/auth/storage.rs:41`) holds only auth fields, byte-identical from `rust-v0.157.1`; `codex login status` exited 0. Read 2026-12-19 on 0.179.0, again without a switch, and **no longer byte-identical**: `storage.rs` now reads and writes an `AuthDocument` (`login/src/auth/storage/saved_sessions.rs`) that is `AuthDotJson` plus, for a ChatGPT login only, an optional `session` and an `other_sessions` list holding a second saved login, and `TokenData` gained optional `oauth_provenance` and `login_owner_id`. The second login exists only behind the `chatgpt_account_switching` feature (`features/src/lib.rs:1347`, the `id:` line, `Stage::UnderDevelopment`, `default_enabled: false`), so by default the file still holds one login and a whole-file swap still holds; **with that feature on, a whole-file swap would carry or drop the other saved login, which kae's whole-file switch does not model and nothing here measured**. File writes are now an atomic temp-file rename (`storage_file.rs`: a symlinked `auth.json` is written through to its target, a hard-linked one is refused) under `auth.lock` and `auth.json.lock`, both names kae already recognises. A local file-mode `codex login --with-api-key` on 0.179.0 in a temp `CODEX_HOME` wrote only `auth_mode` and `OPENAI_API_KEY`, `codex login status` exited 0, and `codex logout` removed `auth.json` (`auth.lock` and `auth.json.lock` stayed). This row's cell stays 0.146.0: its method is a switch round trip, not run |
| codex | the `Codex Auth` keyring item is identified by service **and account**, where the account is a **rule**: `cli\|` + the first 16 hex chars of `sha256(canonical CODEX_HOME)` (symlink-resolved, absolute — codex canonicalizes the path before hashing, and refuses to start when it does not resolve). One service therefore holds **one item per codex home**, all legitimate, and codex's own delete is service+account scoped | Read `codex-rs/login/src/auth/storage.rs` (`compute_store_key`, `DirectKeyringAuthStorage::delete`) at the tag matching `codex --version` — codex is public, so this is a file read, not a measurement. Beware: `compute_store_key` exists in **two** modules and symbol-grepping the stripped binary finds the MCP-OAuth one first. To confirm against a live item without a real login: `printf 'sk-not-a-real-key' \| CODEX_HOME=<temp> codex login --with-api-key` (a purely local write, no network), then `security find-generic-password -s "Codex Auth" -a "cli\|$(printf '%s' "$(python3 -c 'import os,sys;print(os.path.realpath(sys.argv[1]))' <temp>)" \| shasum -a 256 \| cut -c1-16)"` — attributes only, never `-w`. Clean up with `CODEX_HOME=<temp> codex logout` (its own scoped delete), not `security delete-generic-password`. Modelling the account as an opaque per-login id made a kae switch delete another `CODEX_HOME`'s login. **Also confirmed for a path reached through a symlink** (2026-07-30), which is the case that matters for a bond dir: with `CODEX_HOME` set to `<tmp>/link/shared/<pinID>/codex` where `link -> real`, codex created the item under the account of the **resolved** path and the raw-path account was absent — so kae's `EvalSymlinks` step is required, not defensive | 0.179.0 (source 2026-12-19; live item 2026-07-30 on 0.145.0). Source, at tag `rust-v0.179.0` for every `path:line` below: `login/src/auth/storage.rs` was reworked after `rust-v0.160.1` (saved logins, atomic file replacement, a commit lock, and `delete` became `delete_for_logout`), but the keyring contract did not move: the `compute_store_key` function (:428) is byte-identical to its `rust-v0.160.1` text, `KEYRING_SERVICE` is still `Codex Auth` (:425), and the keyring delete is still `keyring_store.delete(KEYRING_SERVICE, &key)` for that one key (:551). Before that, it was unchanged from `rust-v0.146.0` to `rust-v0.160.1` except for an optional `bedrock_access_keys` field in `AuthDotJson`. The live-item half was not re-run since the 0.145.0 observation its own dates name; this pass skipped it because verifying an item needs an attributes read of the real login keychain |
| codex | a **relative** `CODEX_HOME` is canonicalized against **codex's own** working directory before use, and that canonical path is what the keyring account hashes — so it moves the `auth.json` store *and* the `Codex Auth` item, unlike claude's variable which moves only files. codex refuses to start when the relative path does not exist in its working directory | Login-free, temp dirs only: `T=$(mktemp -d); mkdir -p "$T/relcfg"; printf 'this is not = valid toml [[[\\n' > "$T/relcfg/config.toml"`, then `cd "$T" && CODEX_HOME=relcfg codex login status` reports the parse error against `/private/var/.../relcfg/config.toml` (resolved against codex's cwd, symlink-resolved), while the same command from a sibling directory with no `relcfg` fails with `CODEX_HOME points to "relcfg", but that path does not exist`. kae warns (`env_conflict`) | 0.179.0 (source and behavioural 2026-12-19). Source, at tag `rust-v0.179.0` for every `path:line` below: `utils/home-dir/src/lib.rs` is byte-identical from `rust-v0.146.0` to `rust-v0.179.0` (the not-exist error at :29, `canonicalize` at :43). The behavioural half was re-run 2026-12-19 on 0.179.0 with the commands above, using fixed temp directories instead of `mktemp`, and matched: the parse error named the canonical `.../relcfg/config.toml` (``key with no value, expected `=` ``), and the sibling directory reported the not-exist error, with a new `WARNING: proceeding, even though we could not create PATH aliases:` line before it; both exited 1 |
| codex | `cli_auth_credentials_store` is the enum `file` (**the default for an absent key**) \| `keyring` \| `auto` \| `ephemeral`, and `auto` reads the keyring **first**, falling back to `auth.json` only when the item is absent or unreadable. A successful keyring write **deletes** the `auth.json` fallback. `[features] secret_auth_storage` (default: on only on Windows) swaps the keyring backend for an encrypted secrets file, so the credential is not in the item at all | Same file plus `codex-rs/config/src/types.rs` (`AuthCredentialsStoreMode`, `#[default] File`) and `AutoAuthStorage::load`. The delete-the-file half is also live-confirmed: after `codex login --with-api-key` under a keyring store, `CODEX_HOME/auth.json` is gone. Treating everything that is not `keyring` as the file store is what would let kae write `auth.json` while codex reads the item — the failure shape that shipped for claude's per-directory keychain item | 0.179.0 (source 2026-12-19; live 2026-07-30 on 0.145.0). Source, at tag `rust-v0.179.0` for every `path:line` below, none of `login/src/auth/storage.rs`, `core/src/config/auth_keyring.rs` and `config/src/config_requirements.rs` is byte-identical to `rust-v0.160.1` any more, so each claim was re-read rather than inferred. `AuthCredentialsStoreMode` (`config/src/types.rs:154`) still has the four variants, `#[default] File` and `Auto`'s own comment included ("Use keyring when available; otherwise, fall back to a file in CODEX_HOME"). `cli_auth_credentials_store` (`config/src/config_toml.rs:304`) is still `Option<AuthCredentialsStoreMode>`. `secret_auth_storage` (`features/src/lib.rs:1353`) is still Stable with `default_enabled: cfg!(windows)`. `auth_keyring.rs` still starts from `cli_auth_credentials_store.unwrap_or_default()` and then lets `requirements.cli_auth_credentials_store` replace it (:77); only its `chatgpt_base_url` handling changed, and that requirements source was not measured, so kae grows no warning for it. `AutoAuthStorage::load` now reaches `load_active` (`storage.rs:830`), which still tries the keyring first and falls back to the file on an absent item or a keyring error, and a successful keyring write (`DirectKeyringAuthStorage::write`) still deletes the `auth.json` fallback. The live delete-`auth.json` half was not re-run since 2026-07-30 on 0.145.0 |
| codex | a ChatGPT login writes `tokens.account_id` from the id_token's `"https://api.openai.com/auth".chatgpt_account_id` claim, and the access token carries the same claim for the selected workspace; a token refresh never rewrites `account_id` and replaces the id_token only when the response carries one. So in a login codex wrote, the three values are equal, and a disagreement is a file a refresh wrote into another account's login — the premise of the conflict verdict ([ADAPTERS.md](ADAPTERS.md) § Resident processes), which would flag ordinary logins if a login stopped writing `account_id` from the claim | Read `codex-rs/login/src/token_data.rs` (`AuthClaims`, `parse_chatgpt_account_user_id`), `codex-rs/login/src/server.rs` (the login's `account_id` assignment) and `codex-rs/login/src/auth/manager.rs` (`persist_tokens`) at the tag matching `codex --version`. Without a real login nothing live confirms it; with one, compare the three values as booleans only, never printing them | 0.160.1 (source 2026-10-07: the claim rename at `token_data.rs:77`, `chatgpt_account_id` at :96, `parse_chatgpt_account_user_id` at :152-172, the login assignment at `server.rs:849-853`, `persist_tokens` at `auth/manager.rs:1599-1622`). Observed 2026-10-07 on the operator's codex login, booleans only: `auth_mode` and `account_id` present, both tokens carry the claim and both equal `account_id`. Source re-read 2026-12-19 at `rust-v0.179.0` without a login, so the cell stays: `AuthClaims.chatgpt_account_id` (`token_data.rs:128`) and the login's `account_id` assignment from that claim (`server.rs:975-979`) are unchanged in meaning, and `persist_rotation` (`auth/manager.rs`, called by `persist_tokens` at :1839) replaces the id_token only when the response carries one and never assigns `account_id`; what changed is that a login now also records `oauth_provenance` and `login_owner_id` |
| codex | the id_token names its user as `"https://api.openai.com/auth".chatgpt_user_id`, with `user_id` in the same object as its fallback, and its email as the top-level `email`, with `"https://api.openai.com/profile".email` as the fallback — upstream reads them as `chatgpt_user_id.or(user_id)` and `email.or(profile.email)`; and a token refresh does not change the user id. That is the premise of the owner comparison ([ADAPTERS.md](ADAPTERS.md) § Recapture attribution), which would decline ordinary refreshes if a refresh moved the user id, and would stop comparing users if upstream renamed the claims | Read `codex-rs/login/src/token_data.rs` (`IdClaims`, `ProfileClaims`, `AuthClaims`, `parse_chatgpt_jwt_claims`) at the tag matching `codex --version`. With a real login, record whether each claim is present in the id_token and the access token, then after a refresh whether the user id is equal to the one before it — booleans only, never printing a value | 0.160.1 (source 2026-10-07: `IdClaims` at `token_data.rs:72-79`, `ProfileClaims` at :82-85, `AuthClaims` at :88-99, `parse_chatgpt_jwt_claims` at :174-197 with the email fallback at :176-178 and the user fallback at :185). Observed 2026-10-07 on the operator's codex login, booleans only: both tokens carry `chatgpt_user_id` and `user_id`, equal; the id_token carries a top-level `email`, the access token only the profile one. The user id across a refresh is not yet observed. Source re-read 2026-12-19 at `rust-v0.179.0` without a login, so the cell stays: `IdClaims` (`token_data.rs:104`), `ProfileClaims` (:114), `AuthClaims` (:120) and `parse_chatgpt_jwt_claims` (:207, email fallback :209-211, user fallback :218) read the same claims, and `parse_chatgpt_account_user_id` is now `pub` |
| codex | **Open (Linux/WSL).** Under `auto`, kae resolves `auth.json` off macOS on the assumption that a keyring codex could use is not holding the credential. codex's keyring crate does reach the Linux Secret Service, so a desktop with one running is the codex-shaped repeat of the macOS pin defect: kae would switch a file codex no longer reads | Needs a Linux box with a running Secret Service: set `cli_auth_credentials_store = "auto"`, log in, and see which store codex wrote (`secret-tool search`-equivalent attributes, plus whether `auth.json` was deleted). If it uses the keyring, kae must refuse `auto` there too, the way it already refuses keyring-only. Until then treat the Linux `auto` path as unverified rather than confirmed | not verified |
| agy | **pre-stop (switching is stopped, [ADAPTERS.md](ADAPTERS.md) § Antigravity CLI):** of the shared `gemini` keychain service, only account `antigravity` is agy's; siblings belong to the Gemini ecosystem and must never be read or written | switch, confirm a fresh agy session reports the applied account and a sibling `gemini` item is unchanged | 1.0.10 |
| agy | **pre-stop:** the live account is resolved server-side from the opaque token and never persisted, so identity can only come from `~/.gemini/google_accounts.json` `.active` (or `--identity`) | after an Antigravity login, `kae add agy` auto-names from `.active`; no other on-disk source appears | 1.0.10 |
| agy | **pre-stop: the macOS keychain is conditional, not the platform's answer.** agy's auth package pairs a keyring store with a file store: `shouldBypassKeyring` sits next to an ssh / wsl / container / **dbus** detector, keyring operations carry a timeout, a failure falls back to the file ("Keyring SaveToken timed out after %v, falling back to file storage", plus load, remove, project-and-region and user-tier variants), and a timeout is now **persisted**: "a keyring timeout was recorded within the last %v", written under a `keyring-marker-` name, so a bypass can outlive the run that caused it. That last one is newer than 1.0.10 and no more precise than that — `keyring-marker-`, `DefaultKeyringMarkerPath` and `keyringRecentlyUnavailable` each count 0 in 1.0.10 and 1 in 1.1.12, 1.1.13, 1.1.22 and 1.1.23, and no build between 1.0.10 and 1.1.12 was read, so which release introduced it is unknown rather than 1.1.12. So a remote-shell session on a Mac uses the file store, and kae's keychain switch does not reach it. agy **shells out to `/usr/bin/security`** (a Go keyring library, `go-keyring-base64:` / `go-keyring-encoded:` payload prefixes) | Read the binary, no login. **Resolve `command -v agy` in the environment being audited.** On 2026-09-04 the interactive shell selected retained 1.1.22 while `mise exec` and `mise run audit` selected current 1.1.23; a lookup outside the task would have measured the stale build without complaint. Count literals by § Re-measuring below, and get the type names by extracting printable runs (`re.finditer(rb'[\x20-\x7e]{6,}')`; `strings` truncates but works too). **Anchor a version diff on neither the package nor the type name** — both moved between 1.0.10 and 1.1.12, and [measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md) owns why and what to do instead. What that move was, as evidence for this row: `shouldBypassKeyring`, the detectors and a keyring/file/chooser trio left `jetski/cli/backend/auth/auth` for `jetski/language_server/code_assist_client/codeassistclient`, where they are `KeyringTokenStorage` / `fileTokenStorage` / `compositeTokenStorage` (the chooser, with `isUseFileStatic`, `memoizeKeyringTimeout`, `recordKeyringError`) and `keyring_detector_{ssh,wsl,container,dbus}.go` — and it was **not** wholesale, since `cliTokenStorage` went 13 → **0** while `cliFileTokenStorage` went 5 → **11** and stayed where it was. The detector inputs are the literals `SSH_TTY`, `SSH_CONNECTION`, `SSH_CLIENT`, `WSL_DISTRO_NAME`, `WSL_INTEROP`, `/.dockerenv`, `/proc/1/cgroup`. **The `security` PATH shim does not reach agy**, which this table claimed it did, so do not try to measure this row with one. The derivation and its evidence live once, in [measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md) § Does a `PATH` shim reach this tool? — including why the empty log a shim run does produce settles nothing, and that as of 2026-08-17 no positive discriminator like codex's had been found for agy. Live corroboration without a login: `~/.gemini/antigravity-cli/log/*.log` records `ChainedAuth: authenticated via keyring (effective: keyring)` per run — an `effective:` other than `keyring` on macOS is this row breaking. **That corroboration is stale as of 2026-08-17 and reading it as current is the trap here**: the newest such line on the measuring machine is dated 2026-06-22 and the `gemini`/`antigravity` item's `mdat` is the same day, both from 1.0.10, so nothing has observed a post-1.0.10 build choosing a store. **Still unmeasured: the fallback file's path**, though it is at least none of the `credentialFiles` names: read through 2026-09-04 on 1.0.10, 1.1.12, 1.1.13, 1.1.22 and 1.1.23, `credentials.enc` and `oauth_creds.json` occur **0** times in each (recorded as rows below) and `credentials.json` never stands alone in any measured build, its only hits being inside `application_default_credentials.json` and `client_credentials.json` — which is why that one is deliberately not a row. That is why kae warns instead of declaring an artifact. ⚠️ **Probing agy upgrades it, so copy the binary out before running it** — the trap and what it cost are in [measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md). Re-read on 2026-09-06: the installed bytes matched the executable in the official 1.1.24 release archive. Compared with retained 1.1.23, the recorded fingerprint counts, extracted auth-storage symbol set, absolute `/usr/bin/security` reference, detector-file anchors and persisted-timeout anchors matched. Neither binary was executed; this does not re-establish live store selection or the fallback file path. Re-read 2026-09-29 on 1.2.10, again without executing the binary: the recorded fingerprint counts match, including `go-keyring-base64:` at 1. `go-keyring-encoded:` is absent. `/usr/bin/security`, the marker names and the detector-file anchors remain. The install path names 1.2.10; this pass did not re-fetch an official archive checksum. Re-read 2026-10-05 on 1.2.12, again without executing it: the recorded counts match except `DBUS_SESSION_BUS_ADDRESS` (0 → 1), whose reference is a daemon diagnostic rather than a detector (§ Upstream Literal Fingerprints). `go-keyring-base64:`, `/usr/bin/security`, the marker names and the ssh / wsl / container / dbus detectors remain, and the darwin dbus detector returns false. The install path names 1.2.12, and the bytes carry `1.2.12` alongside a changelog headed `1.2.11`; no official archive checksum was fetched | 1.2.12 (binary read, 2026-10-05; live logs retain their 1.0.10 provenance) |
| agy | **recorded facts behind the switching stop (2026-12-19), read from 1.5.32 without executing it:** the auth package mirrors and heals one token between the keychain item and a fallback file. `composite_token_storage` carries `mirrorMetadataToFileToken`, `mirrorUpdateToFileToken`, `healKeyringTokenFromFile` and `healSplitKeyringToken`, so a keychain-only write can be reverted from a stale file. The changelog says: 1.5.25 a keyring refresh no longer deletes the fallback file; 1.5.16 over SSH on macOS the keychain is used when unlocked (so the ssh detector's effect above is no longer the whole story); 1.4.6 and 1.5.4 oversized credentials fall back to a file; 1.5.27 the remote-control daemon falls back to a file. The fallback path is probably `~/.gemini/jetski-standalone-oauth-token` (`DefaultTokenFilePath`), which is none of the `credentialFiles` names the Linux driver captured | Read the installed binary and its embedded changelog, no login and no execution (copy it out first, [measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md)): list the auth-storage symbols (`composite_token_storage` and the four above) and the changelog lines for 1.4.6, 1.5.4, 1.5.16, 1.5.25 and 1.5.27. **Not measured:** which store wins after a keychain-only write, whether the heal reverts it, and the fallback file's exact path and format — each needs a real login and a keychain approval, and they are the condition for switching again ([ROADMAP.md](ROADMAP.md) § Tier-2 tools). The inspection output was not kept in the repository; re-reading is a binary read | 1.5.32 (binary and changelog read, 2026-12-19; the adapter's Verified on cells stay 1.2.12 / 2026-10-05) |
| opencode | `/openai` is the subscription login, and sibling provider keys are independent credentials that must survive a switch | switch with an extra provider key present in `auth.json`; the sibling key is byte-identical afterwards | 1.17.4 |
| opencode | **`auth.json` is still the live store through 1.18.x** (2.5.1 moved credentials into the database and has not been measured, so kae's switching is stopped — [ADAPTERS.md](ADAPTERS.md) § OpenCode), with two other stores present but not authoritative: `account.json` (`{version, accounts, active}`) is **derived** from auth.json on every run by 1.17.3 and unreferenced from 1.17.4 on (the filename is in 1.16.2–1.17.0 as well, but a bare `auth list` there does not produce the file), and the `credential` table in `opencode.db` is populated from auth.json **exactly once** behind a `data_migration` marker (`credential.auth-json`, 1.17.4 only) and not maintained afterwards | Login-free, temp XDG root, no real `$HOME`: plant a dummy `{"openai":{"type":"oauth",…}}` at `$XDG_DATA_HOME/opencode/auth.json`, run `opencode auth list`, then **rewrite auth.json with a different provider key** and run it again — the second run must report the new key (the file wins). Cross-check the other two stores: `sqlite3 opencode.db "select name from data_migration; select connector_id,label,active from credential;"` (never the `value` column) and `account.json`'s `active`. Measured 2026-07-31: `auth list` reflects a rewritten auth.json on 1.16.2, 1.17.3, 1.17.4 and 1.18.5 (so the file, not a cache, is what is read); on 1.17.4 — the one version that imports — `auth logout <provider>` then empties auth.json and leaves the imported DB row untouched, which is what makes auth.json the store and the row dormant. 1.18.5 creates neither the marker nor a row. **The failure mode to watch for is a version where the DB row wins**: kae's patch would then be a silent no-op, and on 1.17.4 the row is frozen at whichever account auth.json held on the first run. **Re-run on 1.18.16 (2026-08-16) and the store has not moved**: the second `auth list` reported the rewritten provider key and named `auth.json` as the source, while the `credential` table was **empty** and `data_migration` held **no** marker — so the import is still one-shot and still confined to 1.17.4, and the failure mode above has not arrived. Re-run on 1.18.26 (2026-09-06): rewriting `auth.json` changed the next `auth list` result; `account.json` was absent, and `credential` and `data_migration` tables each contained zero rows. Re-run on 1.18.32 (2026-09-29): rewriting `auth.json` changed the listed provider; `account.json` was absent; `data_migration` and `credential` queries printed nothing | 1.18.32 (behaviour, 2026-09-29; earlier measurements retained in this row) |
| opencode | **pre-2.5 behaviour, no longer in effect while switching is stopped ([ADAPTERS.md](ADAPTERS.md) § OpenCode):** two environment inputs put kae and opencode on different credentials, and kae **warned** on both rather than following them: `OPENCODE_AUTH_CONTENT` supplies an entire auth.json body inline and is read before the file, and `XDG_DATA_HOME` is used **verbatim with no absolute-path check**, so a relative value resolves against opencode's working directory while kae ignores it per the XDG spec | `Auth.all()` starts `if(process.env.OPENCODE_AUTH_CONTENT) try{return JSON.parse(…)}` and the data home is `process.env.XDG_DATA_HOME \|\| join(homedir(),".local","share")` — both readable in the installed binary (plain minified JS inside the Mach-O: `python3 -c "import re;d=open('<binary>','rb').read();[print(repr(d[m.start()-260:m.end()+260])) for m in re.finditer(rb'XDG_DATA_HOME',d)]"`, and note two bundled plugins repeat the same resolver). Behavioural confirmation, no login: from a temp cwd containing `reldata/opencode/auth.json`, `env XDG_DATA_HOME=reldata opencode auth list` reports the credential and prints the path as `reldata/opencode/auth.json`. opencode sets `OPENCODE_AUTH_CONTENT` itself when spawning a workspace child, so an inherited value is a real case, not a hypothetical. Re-read the [installed-tag Auth source](https://github.com/anomalyco/opencode/blob/v1.18.26/packages/opencode/src/auth/index.ts) and bundled resolver and re-ran override and relative-path probes on 1.18.26 (2026-09-06); both selected the expected dummy provider. Re-ran on 1.18.32 (2026-09-29): `OPENCODE_AUTH_CONTENT` supplied the inline provider, and relative `XDG_DATA_HOME=reldata` found the planted provider from the parent directory and none from inside `reldata` | 1.18.32 (source + behaviour, 2026-09-29) |
| cursor | the credential is **three** opaque items under account `cursor-user` — `cursor-access-token` (a raw JWT), `cursor-refresh-token`, `cursor-api-key` — written and cleared as one unit, round-tripped verbatim. The service names come from a build-time domain constant (`cursor`), not from the environment, so kae may model them as constants | switch, then `cursor-agent status` in a fresh process reports the applied account **and** `authenticated` (not `partially-authenticated`, which is what a missing refresh item gives). The unit-ness is a source fact: read `setAuthentication` / `clearAuthentication` in the installed bundle — `dirname(realpath(command -v cursor-agent))/index.js` is unminified-enough JS, so `grep -oa` on the credential-store class settles it without a login. Attribute-only `security find-generic-password -s cursor-refresh-token` (never `-w`) shows which items exist. Re-read 2026-09-29 on `2026.09.08-6caf4ff`: `setAuthentication` and `clearAuthentication` still assign the access token, refresh token and api key together. The fingerprint counts for those names are unchanged | 2026.09.08-6caf4ff (bundle source read, 2026-09-29) |
| cursor | **cursor-agent never redeems the stored refresh token.** Its only path to a new access token exchanges an **api key** (`cursor-api-key`, else `CURSOR_API_KEY`) at `/auth/exchange_user_api_key`, and that write persists all three items. With no api key an expiring token is returned as-is and the request fails — so an expired snapshot needs an interactive login and `Freshness` is right to say so, but for this reason and not "there is no refresh token" | Same file: the refresh helper takes `{currentToken, ephemeralToken, isTokenExpiringSoon, refreshToken}` and its `refreshToken` closure returns null without an api key. Beware the red herring: the bundle's `grant_type=refresh_token` code is the **MCP client's** OAuth (in `cursor-agent-svc.js`), not cursor's own login — the same two-modules trap codex has. If a release starts redeeming it, cursor becomes refreshable and the stale warning has to learn about it. Re-read 2026-09-29 on `2026.09.08-6caf4ff`: the `refreshToken` closure still returns null unless `getApiKey` or `CURSOR_API_KEY` supplies a key | 2026.09.08-6caf4ff (bundle source read, 2026-09-29) |
| cursor | `cursor-agent status` prints `✓ Logged in as <email>` on one line with exit 0 (what `Identity` parses) | run it while logged in; the marker, the single line, and the exit code all hold | 2026.06.16 |
| copilot | per-account tokens coexist in the keychain, so repointing `/lastLoggedInUser` is the entire switch | after a switch, a fresh `copilot -p "say AUTH-OK" --no-color --allow-all-tools` acts as the other account (the cross-account direction is optional — [ACCEPTANCE.md](ACCEPTANCE.md) § Optional account-combination checks) | 1.0.61 |
| copilot | `config.json` is JSONC; its comments, trailing commas, and formatting must survive the patch | diff after a switch **and** after `kae rollback`: the leading `//` comments and `trustedFolders` survive both | 1.0.61 |
| copilot | **the config directory is a rule**: `--config-dir` (deprecated, hidden) → `COPILOT_HOME` → `~/.copilot`, where `COPILOT_HOME` is the directory *itself* and is used verbatim (no normalization, no absolute-path check). Setting it also skips copilot's one-way migrations into `homedir()/.copilot` — `$XDG_STATE_HOME/.copilot` and `$XDG_CONFIG_HOME/.copilot`, each with its own file list, and each targeting the home directory rather than `COPILOT_HOME`. The auth write goes to `config.json` — **read at 1.0.61 and not re-established since**, because the anchor for it was `writeKey("lastLoggedInUser", …)` in `app.js` and that key name remains absent from 1.0.83's `app.js` (below) — while the bare `config` file in the same directory is a fallback of the settings-migration loader only, behaviour-confirmed again on 1.0.83. What 1.0.83 re-verified about auth is the directory rule, not the file it writes. A **relative** value is resolved against the process's own cwd by both sides, so kae warns rather than pretending to know copilot's | The **installed CLI is not the binary on `PATH`**: that one is a launcher which loads an `app.js` out of the first `pkg` directory it finds, so a version manager can pin an older launcher while `copilot --version` reports the newer package — verify against the version `copilot --version` prints. **Where that `pkg` is has moved**, and reading the old path is how a stale bundle gets measured: at 1.0.79 the launcher builds its search list as `$COPILOT_PKG_CACHE_HOME/pkg`, `$COPILOT_CACHE_HOME/pkg`, `li()/pkg`, `Lr()/copilot/pkg`, `$COPILOT_HOME/pkg`, then `homedir()/.copilot/pkg` **last** — where `li()` is, read from the launcher, `join(homedir(),"Library","Caches","copilot")` on darwin, `(LOCALAPPDATA ?? homedir()/.cache)/copilot` on win32 and `Lr()/copilot` otherwise, and `Lr()` is `XDG_CACHE_HOME ?? homedir()/.cache`. Measured 2026-08-17 on one darwin machine, 1.0.79's package was at `~/Library/Caches/copilot/pkg/darwin-x64/1.0.79/` — a directory of 241 files rather than one `app.js` — while `~/.copilot/pkg/universal/` held only 1.0.36, 1.0.37 and 1.0.61. That is where the artifact table's path resolved until it was repointed on 2026-08-17, and why it answered with an old package; it is an observation of where this build landed, not a rule about where a build must land. Two traps in reading that list, and in stopping the launcher from replacing the package while you read it, are in [measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md) § Reading a bundle rather than here. **The auth key names are no longer in `app.js`**: `lastLoggedInUser` counts 4 in 1.0.61's `app.js` and **0** in 1.0.79's, `loggedInUsers` 4 and **0**, while over the package directory they are 3 and 4, every hit in `prebuilds/darwin-x64/runtime.node` among serde strings (`internally tagged enum AuthInfo`). So a `lastLoggedInUser` grep of `app.js` now finds nothing and reads as the key being gone; count it over the directory instead (§ Re-measuring's directory form). Two things that is **not** evidence of: that the native module is what *writes* the key, which was not traced, and that the keys moved *because* the package did — 1.0.61 has a `prebuilds` directory too. On 1.0.83, `grep -o 'COPILOT_HOME[^,;)]\{0,110\}' app.js` showed `t?.configDir ?? process.env.COPILOT_HOME ?? join(homedir(),".copilot")`, also reached through a native `resolveCopilotHome(configDir, COPILOT_HOME, homedir())`. That JavaScript expression is absent from 1.0.88; the call there is `b.resolveCopilotHome`. kae still follows the same precedence — plus the loader's file list (`config.json`, then `config`) and copilot's own help text ("override the directory where configuration and state files are stored"). The migration in the left column is `preAction` running `process.env.COPILOT_HOME \|\| _On()`, where `_On()` calls one migrator per variable, each moving its own file list into `homedir()/.copilot`, leaving a symlink behind and skipping any name already present at the destination. Behavioural confirmation, **on a temp `HOME` and cheaper than the recipe this row used to carry**, which prescribed symlinking `$T/pkg` and passed the real home. Point the *first* search entry at the real package cache and leave everything else temporary: put an `mcp-config` naming a probe server in `$T/cfg`, then `env -i HOME=$T/home PATH=/usr/bin:/bin COPILOT_PKG_CACHE_HOME=~/Library/Caches/copilot COPILOT_AUTO_UPDATE=false COPILOT_HOME=$T/cfg <absolute copilot> mcp list --json` lists it, with nothing written under either home (checked). **`env -i` drops `PATH`, so pass one and spell the binary out** — the claude row above does the same, and this recipe was first recorded without them and did not run. For the relative half, run it from two directories: with `COPILOT_HOME=relhome` the probe is found from the parent of `relhome` and **not** from inside it. **Re-measured 2026-09-05 on 1.0.83** from the darwin-arm64 package: the same two-cwd probe, plus unset, empty, absolute and `--config-dir`-precedence cases, left the resolver and relative-path behaviour unchanged. The settings loader preferred `config.json` over bare `config` and fell back to the latter when the former was absent. The directory-wide `lastLoggedInUser` count remains 1, still in the native auth metadata; that count establishes the anchor remains, not which code writes it. Re-measured 2026-09-29 on 1.0.88: the launcher is now a Mach-O and still extracts its package. With auto-update disabled, a temp HOME materialized package 1.0.88. An absolute `COPILOT_HOME` and a relative value used from its parent both listed a planted mcp config; the same relative value from inside that directory listed none. The resolver in `app.js` is native `b.resolveCopilotHome`. Directory-wide `COPILOT_HOME` is 55, of which `changelog.json` is still 5, and `lastLoggedInUser` remains 1 in `runtime.node`. The auth write to `config.json` stays the 1.0.61 reading. Re-measured 2026-12-19 on 1.0.129, with 1.0.126 and 1.0.127 on disk for a count diff (1.0.126: 156 `COPILOT_HOME`, 3 `lastLoggedInUser`, 60 `COPILOT_GITHUB_TOKEN`; 1.0.127: 156, 3, 54). The launcher is still a Mach-O that extracts its package and its search list is unchanged (six roots, `homedir()/.copilot/pkg` last). Its selection still skips a directory equal to its embedded version and takes a newer installed one. For a newer installed package it needs a readable `index.js`, then `app.js` and `cli-main.js` when the package is a `cli-main.js` one, and it skips an incomplete candidate; only the built-in package must also hold `.extraction-complete`, `restart-supervisor.js`, and `runtime.node` and `cli-native.node` under `prebuilds/darwin-arm64/`. The audit stays fail-closed and does not reimplement that skip. The code moved out of `app.js` (about 66 KB, with `resolveCopilotHome` once) into `cli-main.js`, where the resolver is `I.resolveCopilotHome(configDir, process.env.COPILOT_HOME, home)`. The same temp-HOME probe on that package (auto-update disabled, `mcp list --json`) listed a planted mcp config for an absolute `COPILOT_HOME`, for a relative one from its parent, and for `--config-dir` set beside a different `COPILOT_HOME`, and none for a relative one from inside the directory; unset and empty both used `$HOME/.copilot`. Directory-wide counts are 154 for `COPILOT_HOME`, 3 for `lastLoggedInUser` and 54 for `COPILOT_GITHUB_TOKEN`, larger than before partly because the package now also carries `cli-native.node`, `cli-main.js` and the SDK. The auth write is still not traced. `lastLoggedInUser` is in `runtime.node` (2) and in the package's `schemas/api.schema.json` (1), where `GlobalStateLoadResult` lists it beside `trustedFolders` and `firstLaunchAt` and says stored credentials are deliberately absent from that shape, so the pointer is a documented field of that state and the token is not part of it. That schema's `LoggedInUser` has `host` and `login` and also optional `kind` and `derivedFrom`, which no row here has measured through a switch. **Not re-measured, because each needs a login:** whether the token is still the keychain item the account-switch row names (the native module is the Rust `keyring-core` over `apple-native-keyring-store`, which calls Security.framework directly, so a `PATH` shim cannot reach it), and where the token goes when copilot stores it in plain text, which its login help text says happens when the `storeTokenPlaintext` setting is true or when the credential store is unusable and the user agrees (`authTokens` and `copilotTokens` sit beside `lastLoggedInUser` among the global-state keys in `runtime.node`; their writes were not traced). kae detects the setting and those two keys without a login and warns ([ADAPTERS.md](ADAPTERS.md) § Plain-text token store); that detection reads files, it does not measure where a login puts the token). | 1.0.129 (source + behaviour, 2026-12-19) |

The procedures in [ACCEPTANCE.md](ACCEPTANCE.md) are the live-account
re-verification path for these rows. § Real-Machine Acceptance owns the release run;
§ Optional account-combination checks owns the cross-account evidence and its release
classification.

### git behaviour kae depends on

`kae pin` keeps its fragment out of `git status` by writing the repository's
shared exclude file, which rests on two facts about git that no layout check
would notice changing:

| Assumption | Measured |
|---|---|
| A linked worktree's own `$GIT_DIR/info/exclude` (`<main>/.git/worktrees/<name>/info/exclude`) is **not consulted**, while `$GIT_COMMON_DIR/info/exclude` is honoured by the main checkout **and** by every linked worktree — so one entry covers the whole repository | 2026-08-04, git 2.55.0 on darwin 24.6.0 |
| `git rev-parse --git-common-dir` is **relative to the current directory** in an ordinary checkout (`.git`, `../.git`) and absolute in a linked worktree; an entry in `info/exclude` is anchored at the **repository root**, so it needs `--show-prefix` in front of it (unlike a `.gitignore` entry, which is anchored at its own directory) | 2026-08-04, same |
| An entry is a **wildmatch pattern**, not a path: a directory component containing `[`, `]`, `*`, `?` or `\` must be backslash-escaped or the rule matches nothing. Measured: `/[wip]-feature/.config/mise/conf.d/kagikae.toml` left the fragment untracked; `/\[wip\]-feature/…` ignored it, and the same held for a `*` component | 2026-08-04, same |
| `git rev-parse --git-common-dir --show-prefix` emits **exactly two newline-terminated lines** — so three elements after splitting on `\n`, the last empty — in every shape measured: bare repository (`.` + empty prefix, exit 0), checkout root, subdirectory, linked worktree, worktree subdirectory, and even a cwd inside `.git` or `.git/info`. kae requires that exact shape rather than "at least two lines", because rev-parse quotes nothing and a newline is legal in a path component: a longer answer means the two values cannot be told apart, and following it would write an exclude file outside the repository | 2026-08-04, same |

Unlike the AI-tool rows above, these are **guarded by a test rather than by a
release run**: `TestEnsureGitExcludedLeavesEveryWorktreeClean` (`internal/cmd`)
builds a real repository with a linked worktree, records one entry from the main
checkout, and fails if either checkout is dirty afterwards — so `mise run check`
re-measures them in the full gate. It then records a second entry from a **nested
subdirectory** and asserts that one reads `/nested/…`, which is what re-measures
the anchoring row specifically: at the repository root the prefix is empty, so a
root-only check cannot tell whether `--show-prefix` is being used at all. It skips
when `git` is not installed, which is the one way it can go quiet. To reproduce by
hand:

```bash
T=$(mktemp -d) && git init -q "$T/main" &&
  git -C "$T/main" -c user.email=you@example.com -c user.name=t commit -q --allow-empty -m init &&
  git -C "$T/main" worktree add -q "$T/wt1" -b side
mkdir -p "$T/wt1/.config/mise/conf.d" && : > "$T/wt1/.config/mise/conf.d/kagikae.toml"
# The worktree's own exclude file does nothing:
mkdir -p "$T/main/.git/worktrees/wt1/info"
echo '/.config/mise/conf.d/kagikae.toml' > "$T/main/.git/worktrees/wt1/info/exclude"
git -C "$T/wt1" status --porcelain          # still shows ?? .config/
# The common one covers it:
rm "$T/main/.git/worktrees/wt1/info/exclude"
echo '/.config/mise/conf.d/kagikae.toml' >> "$T/main/.git/info/exclude"
git -C "$T/wt1" status --porcelain          # empty
```

## Upstream Literal Fingerprints (`mise run audit`)

The table above is verified by a human on a release run. This one is verified by a
machine on every audit: for each literal the *upstream tool* owns and kae depends
on, how many times it occurs in that tool's installed artifact. A count that moves
means the tool's own code around kae's assumption changed — the earliest signal
available offline, and the only one that fires on a release where the layout is
byte-identical.

**Why a count and not just presence.** Measured across the three claude builds on
one machine (2026-07-31): every count below was **identical** on 2.1.218, 2.1.219
and 2.1.220, while the bundle itself grew from 264,548,368 to 266,397,712 bytes.
The minified identifiers around these literals churned between those builds and the
counts did not. **That is a result about adjacent releases and does not generalize**:
re-measured 2026-09-04 on 2.1.246, several of claude's counts below had moved from
their previously recorded values while the rest held. Which ones moved is
`git log -p` on the table below rather than a figure
written here; a first draft wrote the number and got it wrong by counting a row of
the artifact table with the counts. Presence alone would miss a literal that
survives in one place and disappears from another.

**On claude's bytecode builds a count is close to presence.** On those builds a count
moves when a string containing the literal is added or removed, not when a use is,
and `replace(/[^a-zA-Z0-9]/g,"-")` counts 0; the three `[^a-zA-Z0-9]` hits on
2.1.346–2.1.353 sit inside longer patterns (the upstream-auth-drift skill's
[references/measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md),
"JS shipped as Bun bytecode"). No behaviour change was found behind the 2.1.284 →
2.1.353 drop in these counts. Behaviour runs in § Upstream Behaviour Assumptions carry
re-verification.

**The counts are measured, never derived from kae's own constants.** Two of kae's
most important literals do not exist in the bundle at all, because upstream
*composes* them:

- `claude.KeychainService` is `"Claude Code-credentials"`, and that string occurs
  **0** times — re-confirmed on 2.1.260, 2026-09-04, and on 2.1.353, 2026-12-19. Upstream
  builds it as `"Claude Code"` + the OAuth suffix + `"-credentials"`, so only the
  parts are countable: `Claude Code` on its own is noise, while `-credentials` is
  usable and has its own row in the count table below, which is the one copy of it.
- cursor's four service names (`cursor-access-token`, `cursor-refresh-token`,
  `cursor-api-key`, `cursor-user`) each occur **0** times, because cursor-agent
  composes them from a build-time domain constant. The suffixes are what to count.

Generating this table from kae's Go constants would therefore make its two most
load-bearing rows permanently red. Measure the artifact, then write the number down.

**Zero is a legitimate expected value.** `google_accounts.json` occurs **0** times
in every agy build read — 1.0.10, and the one the table now records — even though kae
reads that file for agy's identity — it is a
leftover from the Gemini-CLI era that current Antigravity does not name. Recorded
as 0, the row says "kae depends on this *not* being upstream's business", and a
change to nonzero is news worth acting on. agy's `DBUS_*`, `credentials.enc` and
`oauth_creds.json` rows are the same shape, and each is what a doc sentence used to
assert in three places at once: the first pair guards why `keyringBypassEnv` gains no
dbus entry, the second is why macOS declares no file artifact.
`DBUS_SESSION_BUS_ADDRESS` is that news worked through: 0 on 1.2.10, 1 on 1.2.12.
Read on 2026-10-05 without executing 1.2.12, its one code reference is a daemon
diagnostic. In the darwin build the keyring dbus detector's `Detect` returns false
without reading anything, so the row records 1 and `keyringBypassEnv` still gains no
dbus entry.

**`credentials.json`, the remaining `credentialFiles` name, deliberately has no row**,
and why is the rule above working rather than an omission. Its literal count is
**2** on every build read, and both hits are inside
`application_default_credentials.json` and `client_credentials.json` — Google
auth-library noise, not agy naming the file. A row would then fail in both
directions: the noise moves when that library does, and a real occurrence appearing
as one noise hit disappears leaves the count at 2 while the fact the row guards
flips. That is the same ground `antigravity` (175) was rejected on. The standalone
absence is recorded where a reader can act on it, in § Upstream Behaviour
Assumptions.

**Noise beats nothing only in one direction: a noisy row is worse than no row.**
Rejected for that reason, with what they measured: `gemini` (4507 in the agy
binary — the whole Gemini ecosystem's package paths), `Claude Code` (1070),
`antigravity` (175 — mostly Go package paths, so any added file moves it), and the
short generic JSON keys (`email`, `active`, `login`, `tokens`, `accountId`) and
bare enum words (`file`, `keyring`, `auto`, `ephemeral`). Prefer a literal that is
hyphenated, compound, URL-shaped, or an env-var name.

**codex is deliberately absent from the table.** It has no fingerprintable
artifact here: the release binary is stripped Rust, `compute_store_key` exists in
**two** modules so a symbol grep finds the MCP-OAuth one first
([measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md)),
and on the machine this was measured on codex is not installed as an inspectable
binary at all. Its instrument is the public source at tag
`rust-v<VerifiedVersion()>` — read `codex-rs/login/src/auth/storage.rs`, which is
what every codex row in the table above already does.

### How it runs, and what it refuses to do silently

`TestUpstreamLiteralFingerprints` has two halves:

- The **table parse** runs in the full `mise run check` gate, with no tool
  installed: it fails on a malformed row, a count that is not a number, a tool
  outside `constants.Tools`, and on a tool that is neither in the table nor in the
  test's named exclusion list. A new adapter therefore cannot be added without
  either fingerprints or a recorded reason.
- The **counting** runs only under `mise run audit` (`KAE_FINGERPRINT=1`), which is
  where reading a 266 MB binary belongs. It reads the artifact of the version this
  table records, once per checked tool, and logs the path it read. The selected command,
  version identity and any required package siblings are established before the
  count begins.

A tool whose selected command or measured artifact cannot be established is a
**failure naming what could not be proved**, never a skip: a fingerprint run that
passes because it found nothing to read would report "the assumptions hold" on no
evidence at all — the failure shape this repo has already shipped twice (a
conformance guard that never examined codex, a doctor check that returned silently).
A tool kae has stopped or put out of scope is a different case: it is a policy skip,
logged as `not checked` with its reason (see **Tools kae does not switch are not
counted** below), never an unprovable one.
The version comes from the table, so an upgraded tool lands here, and the remedy is
what an upgrade calls for anyway: re-measure and update both tables. Choosing an
artifact by sorting version-looking directory names was tried and is worse — on one
machine it read copilot 1.0.36 while 1.0.61 was the installed CLI, and mise's
`opencode/1` alias beat `opencode/1.17.4`, each reporting a pile of moved counts for a
tool that never changed.

### Re-measuring

```bash
# -F: a literal, not a regex. -a: treat the binary as text.
# `wc -l`, not `grep -c`: -c counts matching *lines* even with -o.
grep -Foa -- '<literal>' <artifact> | wc -l
grep -Froa -- '<literal>' <artifact-dir> | wc -l   # cursor: many webpack chunks

# Every literal in one pass — one read of a 266 MB bundle instead of nine:
grep -Foa -f literals.txt <artifact> | sort | uniq -c
```

**`-F` is not optional, and leaving it off is how the first version of this table
shipped a wrong number.** Without it, `auth.json` is a pattern whose `.` matches any
byte: it counted 12 in opencode 1.17.4, of which 3 were `auth-json`, against 9
occurrences of the literal in that same build. Both figures are that build's; the
count table below is the one copy of the current one. The check compares literals, so a
regex-inflated count reads as upstream drift on a tool that never moved.

| Tool | Artifact | Measured on |
|---|---|---|
| claude | `realpath(command -v claude)` (one Mach-O; JS as Bun bytecode on 2.1.346, 2.1.347 and 2.1.353) | `2.1.353` |
| cursor | `dirname(realpath(command -v cursor-agent))` (**not checked: out of scope for now**; webpack chunks; `node` and `index.js` must be present). When that real path has no version component, the version on the unresolved `command -v` path counts only if `metadata.json` beside the payload contains `/<version>/` | `2026.09.08-6caf4ff` |
| copilot | `<normally selected local package>/` from the launcher's documented cache roots and version ordering | `1.0.129` |
| opencode | `realpath(command -v opencode)` (**not checked while switching is stopped**; Bun single-file executable) | `1.18.32` |
| agy | `realpath(command -v agy)` (**not checked while switching is stopped**; Go binary; SHA-256 `6f4785c17acc4b8b539e055e926ddc65cc83279581d24357a3b6e051a2337ae3`) | `1.2.12` |

**Tools kae does not switch are not counted.** The counting half skips a tool whose
adapter refuses it as a whole (`adapter.SwitchingStopped`: opencode
and agy while their switching is stopped, [PRODUCT.md](PRODUCT.md) § Tool Tiers) and
cursor, which is out of scope there while its adapter still works on macOS, so it is
named in the test's `fingerprintOutOfScope`. The log says `not checked` and why. Their
rows stay as the last measurement at the versions in the `Measured on` cells below
(on 2026-12-19 the builds installed on this machine had moved past them), and the
table parse still reads them. To re-enable one: re-measure its rows first, then drop
its `fingerprintOutOfScope` entry or lift its refusal. claude and copilot are never
skipped.

The audit machine-checks the recorded version against the command selected by
`PATH`, then derives the artifact through `fingerprintArtifacts` in the test. This
table documents that derivation; the audit logs the resolved path it read, so a
disagreement shows up the first time it runs rather than staying hidden.

These are installed-command observations, not upstream installation contracts. Before
counting, the audit resolves the command selected in its own environment and fails
unless the recorded version, artifact identity, package selection, and required
payload files are all established. It neither executes agy or copilot nor extracts a
missing package; an unmodelled override or ambiguous selection is a failure, not a
guess or skip. The per-tool derivations, source predicates, retained-build traps, and
re-measurement procedure live in
[measuring.md](../.claude/skills/upstream-auth-drift/references/measuring.md) § Reading
a bundle.

**Two of copilot's rows count `changelog.json` as well as code**, which is release
notes and moves when upstream writes about a variable: of `COPILOT_HOME`'s 154, 17
are there, and one of `COPILOT_GITHUB_TOKEN`'s 54. That is the noise this section
rejects rows for, and they are kept anyway because narrowing the artifact to one file
is what hid the move in the first place — those literals are spread over multiple
package files. Read a change in those two as "look", not as "the auth code moved".
`lastLoggedInUser`, the key kae actually patches, is confined to the native module and
the package's `schemas/api.schema.json` and carries none of it.

A row does not have to be a string kae's code compares. `partially-authenticated`
appears nowhere in kae's source at all, and `exchange_user_api_key` only inside a
comment (`internal/adapter/cursor/cursor.go`, explaining why cursor cannot refresh).
Both anchor cursor assumptions in the table above — a switch that leaves a mixed pair,
and the only path that mints a new access token — and each is what would move if that
assumption changed. Do not delete a row for not matching a Go literal.

| Tool | Literal | Count |
|---|---|---|
| claude | `-credentials` | 27 |
| claude | `claude-code-user` | 1 |
| claude | `CLAUDE_CONFIG_DIR` | 36 |
| claude | `CLAUDE_SECURESTORAGE_CONFIG_DIR` | 2 |
| claude | `CLAUDE_CODE_CUSTOM_OAUTH_URL` | 5 |
| claude | `claudeAiOauth` | 1 |
| claude | `oauthAccount` | 3 |
| claude | `refreshTokenExpiresAt` | 1 |
| claude | `profileFetchedAt` | 1 |
| claude | `CLAUDE_CODE_PROJECT_DIR_NAME` | 2 |
| claude | `replace(/[^a-zA-Z0-9]/g,"-")` | 0 |
| cursor | `-access-token` | 16 |
| cursor | `-refresh-token` | 3 |
| cursor | `-api-key` | 54 |
| cursor | `exchange_user_api_key` | 6 |
| cursor | `partially-authenticated` | 4 |
| cursor | `Logged in as` | 16 |
| copilot | `COPILOT_HOME` | 154 |
| copilot | `lastLoggedInUser` | 3 |
| copilot | `COPILOT_GITHUB_TOKEN` | 54 |
| opencode | `OPENCODE_AUTH_CONTENT` | 3 |
| opencode | `XDG_DATA_HOME` | 9 |
| opencode | `auth.json` | 8 |
| agy | `go-keyring-base64:` | 1 |
| agy | `shouldBypassKeyring` | 4 |
| agy | `falling back to file` | 10 |
| agy | `WSL_DISTRO_NAME` | 5 |
| agy | `WSL_INTEROP` | 1 |
| agy | `SSH_CONNECTION` | 1 |
| agy | `google_accounts.json` | 0 |
| agy | `SSH_TTY` | 1 |
| agy | `SSH_CLIENT` | 1 |
| agy | `DBUS_SESSION_BUS_ADDRESS` | 1 |
| agy | `DBUS_SYSTEM_BUS_ADDRESS` | 0 |
| agy | `credentials.enc` | 0 |
| agy | `oauth_creds.json` | 0 |

What each row is evidence *for* lives in the assumptions table above — these are
counts, not explanations. When a count moves, work that tool's rows there.

## Secret Leak Regression

`go test ./internal/cmd/ -run TestSecretsNeverInOutputOrMetadata` asserts that
captured fixture secret values never appear in text output, JSON output, error
messages, or metadata files written by capture/switch/rollback.

Companion token leakage is covered by `TestCompanionFragmentLinesNeverLeakSecret`
(the token reaches the fragment and export fallback only as an `exec()`/`$()`
lookup, never as a literal) and `TestCompanionListHidesSecretValues` (the value
never appears in `kae companion list` text/JSON).
