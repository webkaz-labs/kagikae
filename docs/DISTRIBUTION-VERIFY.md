# Distribution verification reuse

Use these maintainer commands from a trusted, revision-pinned kagikae checkout.
The product specification, installer and completion scripts are trusted code or
expectations supplied by the operator, never downloaded expectations from the
release being checked. Go runs the shared implementation; gh and Packslip are
required for published verification. Prerequisite tools must already be available. Installer checks install the tested
product only inside their temporary directory.

## Staged release verification

`go run ./tools/devtools/cmd/distributionverify -spec /absolute/spec.json -dir /absolute/assets -bundle /absolute/packslip.sigstore.json`

The spec is strict JSON with `schema_version: 1`, `repository`, `project`, `tag`,
`version`, `commit`, `workflow`, `identity`, `issuer`, `artifacts` and `resources`.
The workflow identity must exactly match that repository, workflow and tag, with
GitHub's OIDC issuer. Each artifact supplies `name`, `os`, `arch`, optional `libc`,
`binary` and the exact `members` array. Names are explicit; no archive naming
convention is inferred. `resources` lists exact completion maps with `kind`,
`shell` and `archive`. Use an empty array when none are expected. The optional
`manifest_extras` names the other assets the release's `checksums.txt` lists,
such as an app ZIP; the manifest must then list exactly the artifacts and
those, and the engine does not read the extras' bytes.

For example, a product's artifact can be:

```json
{"name":"side_1.2.3_darwin_arm64.tar.gz","os":"darwin","arch":"aarch64","binary":"bin/side","members":["bin/side","NOTICE"]}
```

The engine copies regular inputs into its private staging directory, checks the
exact tar.gz/checksum/member sets, verifies GitHub provenance against the source
commit/ref/workflow, verifies the Packslip signature before decoding it, and
compares its project, version, source, subjects, artifacts and completion resources.
It owns that order. `requires` metadata remains accepted as in the kagikae adapter;
it is not an execution sandbox. Other archive formats and resource kinds are not
supported by this verifier.

Add `-native ARCHIVE -expect EXPECTED_STDOUT -- version` to execute the verified
native payload. EXPECTED_STDOUT includes its trailing newline. Execution uses a
fresh HOME/XDG environment and bounded process group. This is configuration
isolation, not a network or macOS keychain sandbox; a process leaving its group
is outside the cleanup guarantee. The caller selects a runnable native artifact.

## Installer and synthetic fixtures

Add `-installer /absolute/install.sh -repository-env SIDE_REPO -installed-binary side -expect EXPECTED_STDOUT -- version`
to run a trusted installer and check its installed executable. The supported
installer contract is `--version TAG --install-dir DIRECTORY`, with the repository
passed in the explicitly named `*_REPO` variable. Downloads use the fixed curl
argv accepted by the shared fixture, which maps exact release URLs to an owned
loopback HTTP server with immutable response bytes. Unknown URLs or malformed argv remain a
failure even if the installer ignores the curl exit. Installer-specific receipts,
initialization and retained-data semantics stay in product adapters.

`-fixture-key /absolute/fixture.pub` explicitly selects synthetic fixture trust.
The signature is verified with that key and permits an unlogged signature; build
provenance is not verified in this mode and the report says so. It never relaxes
the production mode. A checksum alone does not authorize native/installer execution.
The fixture source metadata is an asserted fixture expectation, not build evidence.

`PACKSLIP_BIN=/absolute/verified/packslip go test -count=1 ./tools/devtools/cmd/distributionverify`
runs the real key-generation/signing and wrong-key control using a differently
named fixture product. Without that variable the signature acceptance test is
explicitly skipped. Ordinary shared tests still check order, archive faults,
installer rejection, HOME isolation and fixture request refusals; their command
seams are not evidence of a real cryptographic verification.

## Completion verification

`go run ./tools/devtools/cmd/completionverify /absolute/completion-spec.json`

The strict JSON spec contains `schema_version: 1`, `tool`, `function`, absolute
`bash` and `zsh` script paths, absolute `binary_dir`, and `cases`. Each case has
`words` (including the tool and current word), `required`, `forbidden`, and optional
`empty: true`. A positive case needs a required candidate; an empty case must not
also require a candidate. Candidate comparison preserves spaces and flag values.
For example: `{"words":["side","--flag=value"],"required":["with space"],"forbidden":["secret"]}`.

Both real shells are required. Bash currently expects the exact registration
`complete -F FUNCTION TOOL`; registration options require another adapter. Zsh
checks registration separately and captures only `compadd -- CANDIDATES`; other
option forms fail explicitly, even if the completion function ignores that failure.
This observes candidates without driving a terminal editor. Fish runtime behavior
is not verified. Scripts can execute programs from `binary_dir` inside the fresh HOME;
they must be trusted.

The shared same-shell mise lifecycle additionally checks static resource version,
dynamic target version, manual reload and restored registration. Product adapters
supply tool, command, prefix, candidate and version expectations; the current
version-log contract is `TOOL vVERSION`. It is used by kagikae's Packslip smoke.

## Desktop app pairing

`go run ./scripts/releaseverify --desktop-pair vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/kagikae.app`

This kagikae adapter is a consistency check between a staged macOS app and the
CLI archive it bundles. It does not authenticate the archive. Take
`ARCHIVE_SHA256` from the `archive_sha256` object of a successful
`go run ./scripts/releaseverify vX.Y.Z`. The archive check returns the exact
digests it verified in the private directory. The run reports them only
after provenance and all remaining checks succeed. Run on
macOS from the repository root.

The command copies the archive and the app once into a new owner-only
directory. The app must be a trusted build tree that nothing changes during
the check; the copy keeps reads bounded and inside the app but does not
sandbox a producer that rewrites the tree concurrently. The app is read
through `os.Root`, its pinned root must be the same file as the path's
`Lstat`, and directories are listed 64 entries at a time. Every entry is
counted before it is opened. Entry opens below the root use nonblocking
flags, and each opened entry must be the one listed. Listed links and
entries other than regular files and directories are
refused, and every file and directory must belong to the current user,
without group/other write or set-id bits. Helpers must also be
owner-executable, non-empty and within `bundlehelper`'s size bounds: 128 MiB
for `kae`, 16 MiB for the others. File copies keep the source permissions.
Copied directories grant the owner access for copying and cleanup. The copy stops
past 20,000 entries or 1 GiB, and only those copies are read afterwards.
`os.Root` can resolve links within the tree, and opening the root assumes
that it remains a directory. A concurrent rename can make the snapshot mix
entries from inside the app. The bundle check then judges that snapshot.
The archive is hashed while it is copied, and the copy
must match `ARCHIVE_SHA256` before the shared archive reader extracts `kae`
from the exact member set. That reader has no cap on decompressed size. The
archive is pinned to the authenticated release artifact, so that bound is the
trusted release producer's; adding a cap would change the shared reader's API. Those bytes and the app copy then go to
`desktop/native/index/verify-bundle.sh --public X.Y.Z`, which requires:

- only the `codex-index-reader` and `kae` helpers, plus the optional
  `kagikae-topic-helper`
- an arm64 Mach-O slice in the main executable and in every helper
- each helper a regular file meeting the owner, mode and size rules above,
  checked before codesign
- each helper passing `codesign --verify --strict`, and the bundle passing
  `codesign --verify --deep --strict`
- the main executable to contain each helper's SHA-256 as a byte literal
- the bundled `kae` to equal the archive bytes
- `CFBundleShortVersionString` to be the release version
- none of the checkout keys `KagikaeLocalInstall`, `KagikaeXDGConfigHome`,
  `KagikaeXDGDataHome`, `KagikaeXDGStateHome`, `KagikaeXDGRuntimeDir` or
  `KagikaeMiseConfigDir`

The literal check shows only that the digest bytes are present, not which
variable holds them. The app's startup check of its bundled `kae`
(`bundlehelper.VerifyKae` against `bundledKaeSHA256`) proves the binding and
belongs to a separate runtime acceptance with the signing identity, notarization,
the app's provenance and build-machine strings in binaries. Ad-hoc signatures are
accepted. The default `desktop/native/index/build.sh` checks the checkout
bundle. `build.sh --release X.Y.Z` stages an ad-hoc signed app on Apple Silicon
and checks it with `--public X.Y.Z` against the given CLI bytes.
JSON `status` follows the release verifier above. A success `desktop` field
begins with `consistency only:` and restates this scope. A success also reports
`desktop_cli_sha256`, the SHA-256 of the `kae` executable taken from the
archive, which is the bundled CLI. It is distinct from `archive_sha256`, the
digest of the whole archive.

`go test ./scripts/releaseverify -run TestDesktop` builds synthetic signed
bundles with the Apple SDK. It checks the paired case and these refusals:

- a missing, different or unexpected helper, or a missing digest literal
- an Intel-only main executable or CLI in the Apple Silicon bundle
- a symlinked helper, helper directory or app, and a FIFO, including one opened
  directly and a listed directory replaced by a FIFO
- an exhausted entry or byte budget, with no copy past it, across several
  directory batches
- a group-writable, set-id, non-executable or oversized helper at the copy
  and in the bundle script alone, and a group-writable directory at the copy
- local install keys and another version
- a helper changed after signing
- an archive that differs from the digest, an archive and manifest replaced
  together after the digest was captured, another platform's archive and a
  malformed digest

It skips when `xcrun --sdk macosx --show-sdk-path` names no SDK directory;
with an SDK, fixture build failures fail the test.

### Desktop ZIP staging

`go run ./scripts/releaseverify --desktop-stage vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/kagikae.app /absolute/existing-staging-directory`

This packages the signed app for publication and keeps the pairing check as
the gate, so the release ZIP needs no second procedure. The archive and the
app stay trusted inputs under the copy rules above, and the app must be named
`kagikae.app`. The staging directory must already exist on a local filesystem
with hard links. It is opened as an `os.Root` and must be the listed
directory, owned by the current user without group/other write. Trailing `/`
and `/.` elements are removed first, keeping `/`, so `link/` and `link/.`
name `link` itself and a symlink is refused in each spelling. Other elements,
`..` included, resolve as the system resolves them. Those bits do not cover ACLs: the maintainer must keep the directory
private.

The command first snapshots the app under the pairing trust and budget rules.
`/usr/bin/ditto -c -k --norsrc --noextattr --noacl --noqtn --keepParent`
archives that snapshot within the 1 GiB budget. By default ditto would carry
resource forks, extended attributes, ACLs and quarantine data; these flags and
the snapshot drop them, so the ZIP holds only regular files and directories.
A file inside the bundle, such as `Contents/CodeResources` where a stapled
ticket is stored, is carried like any other file; the check does not attest a
ticket. `ditto -x -k` with the same flags extracts the ZIP into a private
temporary directory, which must hold only `kagikae.app`. That extracted tree,
not the original app, goes through the pairing check above, so signatures are
verified after the round trip.

On success the command writes the ZIP into a new
`.kae-desktop-stage-<random>` subdirectory of the staging directory, syncs
and closes it, and links it to `kagikae-X.Y.Z.zip` without replacing an
existing entry. It reports success only when that name is the file it wrote.
The success result adds `desktop_zip_sha256`, keyed by the ZIP name, keeps
`desktop_cli_sha256` from the pairing check, and the `desktop` field begins
with `staged ZIP extracted and paired;`. A refusal
before the link publishes nothing new. An existing `kagikae-X.Y.Z.zip`, from an earlier or a
concurrent run, is kept, and the run refuses. Each run removes only its own
file and subdirectory. An interrupt or SIGTERM is checked before any input is
read and again after the ZIP is written, right before the link; a run it stops
publishes nothing and removes its own files. Once the link has committed, the
closed, complete ZIP stays published. If the check after the link that the
name is the file this run wrote fails, the run refuses and the entry stays;
inspect it before use. A run killed outright, as by SIGKILL, can leave its
`.kae-desktop-stage-*` subdirectory and its private `kae-desktop-stage-*` and
`kae-desktop-pair-*` work directories under the temporary directory, never a
partial `kagikae-X.Y.Z.zip`.
`ditto` extracts only the ZIP this run wrote; the command reads no ZIP from
elsewhere. The public entry and publication remain separate steps. The app has
no Developer ID or notarization ([ROADMAP](ROADMAP.md#desktop-delivery-order)).

`TestDesktopStage*` checks a genuine `ditto` round trip that publishes
`kagikae-0.25.0.zip` with its reported digest. It checks refusals for an
unpaired app, the `Contents/Helpers` directory removed or an extra entry added
after extraction, a name taken after extraction, which is kept, and an
interrupt after the pairing check, which publishes nothing.
`TestDesktopPublishConcurrentRunsPublishOnce` sends two distinct fixture
payloads to the final placement step and checks that only the winner's
bytes appear at the release path.
`TestDesktopOpenStagingResolvesDotDotThroughSymlink` opens the directory the
system resolves for `..` after a symlinked ancestor. Refusals before any command
cover another app name, a missing, symlinked (also with a trailing `/` or
`/.`) or shared staging directory, an existing name, an interrupt and usage
errors.

### Desktop mise declaration

`go run ./scripts/releaseverify --desktop-declaration /absolute/desktop-stage-result.json /absolute/existing-staging-directory`

The first path is the JSON that a successful `--desktop-stage` printed, saved
unchanged. Its content is a trusted input: the maintainer's own record of that
run, which this command checks for shape but does not authenticate. Only these
members are accepted: `status` `success`, `tag` `vX.Y.Z`, a `desktop` field beginning with
`staged ZIP extracted and paired;`, the one `kae_X.Y.Z_darwin_arm64.tar.gz`
archive in `archives` and `archive_sha256`, the `kagikae-X.Y.Z.zip` of the
same version in `desktop_zip_sha256`, and `desktop_cli_sha256`. Each digest
must be 64 lowercase hex characters, and the three must differ. The file is
decoded with `encoding/json/v2`, which matches member names exactly. Any other
member is refused, including a member of another `releaseverify` result that
is empty or `null`. A duplicate member name at any level, data after the JSON
object and a file over 64 KiB are refused too.

From those values alone the command writes `kagikae-desktop-X.Y.Z.toml` into
the staging directory, under the staging-directory and no-replace link rules
of [Desktop ZIP staging](#desktop-zip-staging). The same result gives the same
bytes. The file declares:

- `[env]` `MISE_BREW_CASK_OPT_APPDIR = "{{env.HOME}}/Applications"`
- `"macos-app:kagikae"` with version `X.Y.Z`, the URL
  `https://github.com/webkaz-labs/kagikae/releases/download/vX.Y.Z/kagikae-X.Y.Z.zip`,
  the ZIP's SHA-256 and the artifact `kagikae.app`
- an `install` task that runs, with `dir = "{{cwd}}"`, in the directory mise
  was started from rather than in the global configuration's root, the home
  directory. It runs `mise bootstrap packages apply macos-app:kagikae`, then
  `/usr/bin/xattr -dr com.apple.quarantine` on the installed
  `$MISE_BREW_CASK_OPT_APPDIR/kagikae.app`, so the result does not depend on
  mise stripping the attribute (a missing app stops the task). The attribute is
  not part of the signed content; the task changes nothing else in the bundle.
  It creates `$HOME/.local/bin` as `scripts/install.sh` does. It copies
  `$MISE_BREW_CASK_OPT_APPDIR/kagikae.app/Contents/Helpers/kae` under
  `umask 077` into a new `mktemp -d` directory, which an exit trap set before
  the directory exists removes. It compares the copy's
  SHA-256 with `desktop_cli_sha256` and stops on a mismatch or a failed copy,
  running neither file. Otherwise it runs only the copy, as `__install --yes
  --source-kind release --expected-version vX.Y.Z --expected-sha256
  <desktop_cli_sha256> --destination "$HOME/.local/bin/kae"`. Another install
  that replaces the app after the check therefore cannot change what runs, and
  `__install` checks its own version and bytes again before it places them.

The success result adds `desktop_declaration_sha256`, keyed by the file name.

The file is a staging output, not distributed trust. Running its task runs its
commands, so do not let mise read it until its bytes match a SHA-256 obtained
through an independently authenticated channel. The
[Desktop launcher](#desktop-launcher) pins that SHA-256 in an archive to be
signed and runs mise with the fixed-file combination it describes: in a trial
with mise 2026.12.2 (2026-12-10), the only combination that read that file alone
beside unrelated global, system, home and project configurations.

`TestDesktopDeclarationFromStageResult` compares the whole file for a fixed
result. `TestDesktopDeclarationRefusesForeignResult` refuses malformed JSON,
data after the object, an unknown field, a failed or pairing-only result, a
missing or pre-release tag, an archive of another
version or platform, a ZIP of another version, a missing or uppercase digest,
equal digests, a `--desktop-declaration` result, a file over 64 KiB, a duplicate
member at the top or inside a digest map, a member name in another case, and
an empty or `null` member of another mode, leaving the staging directory empty. `TestDesktopDeclarationEarlyRefusals` covers
usage errors, a result path that is a symlink, a FIFO or a directory, and an
occupied name, which is kept. `TestDesktopStagePublishesOnlyPairedZip` passes its
printed result to the command. `TestDesktopDeclarationTaskRemovesQuarantine` runs the task with a real
`xattr` and a stub `mise` over an app that carries the attribute on its root
and on a nested file, and expects both cleared and the helper bytes unchanged.
`TestDesktopDeclarationTaskRunsOnlyTheVerifiedCopy`
parses the generated TOML and runs its task script with `/bin/sh`, a stub for
`mise` and logging CLI fixtures. When the installed helper is replaced right
after the check, only the private copy runs, with the expected arguments. A
helper with another digest and a missing helper run nothing. Each run leaves
`TMPDIR` empty. With that combination, mise 2026.12.2 (2026-12-10) listed only a
generated file, kept its task script unchanged and set
`MISE_BREW_CASK_OPT_APPDIR` below the temporary home.

### Desktop launcher

`go run ./scripts/releaseverify --desktop-launcher /absolute/desktop-declaration-result.json /absolute/staging-directory-with-the-declaration`

The first path is the JSON that a successful `--desktop-declaration` printed,
saved unchanged and read as strictly as the stage result above. It must hold
the same members plus `desktop_declaration_sha256` with only
`kagikae-desktop-X.Y.Z.toml`, and its `desktop` field must begin with
`declaration composed from the stage result;`. The staging directory is the
one that holds that file, under the same directory rules. The declaration is
opened without following a link, must be a regular file, and must have the
result's SHA-256 and exactly the bytes `--desktop-declaration` composes from
the result's values.

The command then writes `kagikae-desktop_X.Y.Z_darwin_arm64.tar.gz` into the
staging directory under the no-replace link rules. The archive holds two
regular files at its root, with fixed times and owners, so the same inputs
give the same bytes: `kagikae-desktop-install` (0755) and the declaration's
bytes (0644). The success result adds `desktop_launcher_sha256`, keyed by
the archive name.

`kagikae-desktop-install` is a `/bin/sh` script holding the declaration's
SHA-256. It follows links to its own file, at most 16, because mise's
Packslip backend runs a command through a link in `.mise-bins`. It copies the
adjacent declaration under `umask 077` into a new `mktemp -d` directory below
`TMPDIR`, which an exit trap removes, and compares the copy's SHA-256 with the
pinned value. It names that directory by its physical path, so a relative
`TMPDIR` and the `/var` link of macOS's default resolve once. A mismatch or a
failed copy exits 1 before any mise command runs. Otherwise it runs `mise run install` from `PATH` in that directory.
Only that process gets the fixed-file combination: the copy as
`MISE_GLOBAL_CONFIG_FILE`, a nonexistent `no-system-config.toml` in the
directory as `MISE_SYSTEM_CONFIG_FILE` and the directory as
`MISE_CEILING_PATHS`. It also gets the directory as `TMPDIR`, because a
relative caller `TMPDIR` would name another place after the change of
directory, and the task's own `mktemp` then runs there. HOME, the XDG roots
and the rest of the environment stay the caller's. The task's
`dir = "{{cwd}}"` keeps the package step in that directory. The launcher's exit status is mise's. It does not launch the
app.

The archive is meant for the separate Packslip project
`github.com/webkaz-labs/kagikae/desktop` in the same GitHub release, with the
bundle `packslip.desktop.sigstore.json` and the bin `kagikae-desktop-install`
([monorepo convention](https://packslip.dev/release/v1/)). The CLI keeps
`github.com/webkaz-labs/kagikae` and `packslip.sigstore.json`. The intended
entry is
`mise x packslip:github.com/webkaz-labs/kagikae/desktop@X.Y.Z -- kagikae-desktop-install`.
Before unpacking, mise checks the signature against the repository, then the
signed project and version, and the archive's digest and size
([mise backend](https://packslip.dev/docs/mise/)). The signed archive then
authenticates the launcher, the launcher pins the declaration, and the
declaration pins the ZIP and the CLI. From v0.27.0 the release workflow
publishes and signs this archive ([Desktop release publication](#desktop-release-publication)).

`TestDesktopLauncherFromDeclarationResult` checks the two entries, their
modes, the pinned digest and identical bytes from two runs.
`TestDesktopLauncherRefusesForeignInput` refuses a stage result, an unknown
member, a missing, other-version or uppercase declaration digest, a digest of
other bytes, a ZIP digest changed after composing, an edited, missing or
linked declaration, an occupied archive name, which is kept, and usage
errors. `TestDesktopLauncherRunsMiseOnlyOnTheVerifiedCopy` runs the extracted
launcher directly, by a relative path and through an absolute and a relative
link with a stub `mise`. The stub sees one `mise run install` from the private directory, an
owner-only copy with the declaration's bytes, the three settings, that
directory as `TMPDIR` and the caller's HOME and `XDG_CONFIG_HOME`. A changed
byte or a missing declaration runs no mise, mise's exit 10 is the launcher's, and each run leaves `TMPDIR`
empty, a relative one included. On 2026-12-10, an unsigned launcher run through a
`.mise-bins` link with mise 2026.12.2, beside unrelated configurations in each
location mise reads and a `MISE_ENV` variant, placed the app and a byte-identical
CLI with a release receipt and read none of them. A `miserc.toml` is read before
configuration even then: one with an `[env]` table made the inner mise fail to
parse it.

#### Desktop launcher signature

`go run ./scripts/releaseverify --desktop-launcher-verify /absolute/desktop-launcher-result.json /absolute/staging-directory-with-the-launcher COMMIT /absolute/packslip.desktop.sigstore.json`

This verifies a supplied launcher signature locally, with no GitHub request
or download. It requires the staged archive to equal byte for byte the archive
composed from the launcher result's values. It reads the bundle without
following a link and requires packslip >=1.1.1,<2 as the CLI verification
does; it does not run mise. Packslip then gets private copies of the accepted
archive and the bundle, so a staging entry replaced after the check is not
what it reads. `packslip verify` must accept the release workflow identity for
the tag and the GitHub issuer over that archive. The signed statement must
name the Desktop project, the version, tag and commit, one darwin/arm64
artifact with its digest and size, the single bin `kagikae-desktop-install`,
and no resources. A prefix of the identity must then be refused. The success
result records the launcher SHA-256 and the Packslip version. It does not check the
archive's source attestation, which needs the published release.

`TestDesktopLauncherSigningSpecRefusesForeignInput` refuses a declaration
result, a changed launcher or declaration digest, an edited or missing archive,
an edited archive whose new digest the result names, and a short commit.
`TestDesktopLauncherStatementIsStrict` refuses the CLI project, another
version or tag, digest, size, bin or `libc`, and a completion resource, and
the CLI specification refuses the Desktop statement.
`TestVerifyDesktopLauncher` runs the verification with a stub runner and
checks the arguments and the private copies. It also checks that a missing
packslip, a linked bundle, a refused signature, a statement of the CLI project
or an accepted foreign identity fails. These statements are built by the
test. `TestSignerCLISignsDesktopLauncher`
([Desktop release publication](#desktop-release-publication)) has a real
Packslip CLI sign a launcher archive with a key; a signature by the release
workflow's identity exists only after a tag.

### Desktop app through install.sh

`sh scripts/install.sh --with-app [--app-dir DIR]` (`KAE_APP_DIR`, default
`$HOME/Applications`, ignored without `--with-app`; `--app-dir` without it is
refused) installs
the app for a Mac without mise, beside the CLI the script already installs. It
accepts only macOS on Apple Silicon and, after that check, needs `ditto`,
`xattr` and `codesign`. Before the CLI is placed, it looks up the
`kagikae-X.Y.Z.zip` entry in the release's `checksums.txt`, the manifest the
CLI archive is checked against; a release whose manifest lacks the entry fails
there with "checksum entry not found", before the ZIP is downloaded. It then downloads
the ZIP with the same curl argv and checks its SHA-256. It
extracts with `ditto -x -k --norsrc --noextattr --noacl --noqtn` into a new
directory inside the app directory, requires exactly one `kagikae.app` that is
a real directory, removes `com.apple.quarantine` with `xattr -dr` and requires
`codesign --verify --deep --strict` to pass. After the CLI is installed, a
rename places the bundle at `kagikae.app`; an existing real directory of that
name is set aside first and restored if the rename fails, and a symbolic link
there is refused. A TERM, INT or HUP between the two renames restores the
earlier app. The bundle is not modified after the signature check. Restart a
running app after an update. The script reads no declaration and does not use
mise.

A ZIP downloaded in a browser carries the attribute. Check it against the
release's `checksums.txt` first, move `kagikae.app` to `~/Applications`, then
run `xattr -dr com.apple.quarantine ~/Applications/kagikae.app`; System
Settings, Privacy & Security, Open Anyway is the alternative after a blocked
first launch. Open Anyway is unavailable under a policy that restricts which
apps may open, and the paths here do not remove such a policy. Intel Macs are
out of scope.

`TestInstallScriptWithApp` runs the script on Apple Silicon macOS with a stub
`curl` that serves one release path for one exact argv, and a `ditto` wrapper
that adds the attribute after extraction, over a really ad-hoc signed fixture
app. It checks that the placed app has no attribute and still verifies, that an
existing app is replaced and that nothing is left behind.
`TestInstallScriptWithAppRefusals` covers a ZIP whose digest differs, a
release without the ZIP (no asset, no manifest entry), a ZIP holding another
name, an unsigned app, a symbolic link at the destination, `--app-dir` without
`--with-app` (exit 2) and a Linux or an Intel macOS `uname` (exit 1); the CLI
is not installed in any of them.
`TestInstallScriptWithAppSignalRestoresPrevious` ends the script between the
two renames and expects the earlier app back; the CLI, placed before them,
stays installed. One refusal row uses a Linux `uname` with a PATH that holds no
`ditto`, `xattr` or `codesign`; it expects the OS refusal, not a missing-tool
one, which shows the OS check runs before the tool check.

### Desktop release rehearsal

`mise run desktop-rehearsal -- /absolute/new-output-directory`

`scripts/desktop-rehearsal.sh` runs the chain above on one production-shape
build from the checkout, on Apple Silicon macOS. It builds the CLI with the
`.goreleaser.yaml` flags and gives it an ad-hoc signature once
(`codesign --sign -`: no identity, no Developer ID, not accepted by
Gatekeeper as a download). It packs those bytes into
`kae_X.Y.Z_darwin_arm64.tar.gz` with the other members `releaseverify
--archive-members vX.Y.Z` lists for that version (LICENSE, README, the
completions from that binary, and from v0.25.1 the bundled extern tree's
`internal/extern/LICENSE`); the binary
must report exactly `kae vX.Y.Z`. `desktop/native/index/build.sh --release
X.Y.Z` builds the MyGo app around the same file. `--desktop-stage`,
`--desktop-declaration` and `--desktop-launcher` then run in order, and the
CLI digest in the stage result must be the signed build's. A refused mode
leaves its JSON in the directory, prints the mode, status and reason on
stderr and exits with the verifier's status.

The new directory, mode 0700, holds every output, the results' JSON and the
run's `TMPDIR`. The work runs once under `scripts/with-gotmpdir.sh` with a
caller's `GOTMPDIR` ignored, so Go's temporary work is a private directory
inside the run, while the Go build and module caches stay shared. On interruption
the wrapper forwards `SIGTERM` to the managed process group and waits for its
child. The built CLI runs only under an empty HOME and XDG roots there,
`XDG_RUNTIME_DIR` included. It makes no tag or
upload, uses no credential, installs nothing, does not notarize and does not
sign the launcher. The darwin/arm64 platform job runs it under the security
shim, and the release workflow's `desktop` job runs it to build what a release
publishes ([Desktop release publication](#desktop-release-publication)).

A pass shows that the release-shaped build composes with the staging commands
on real bytes; the synthetic bundles of `TestDesktop*` cover their refusals.
The archive's times differ between runs, so its digest is not reproducible.
GoReleaser packs the published archive itself, so that digest differs too; in
a release, GoReleaser's build hook packs the rehearsal's signed CLI into it.

### Desktop release publication

From v0.27.0 a tag's release publishes the Desktop app beside the CLI. The
release workflow's `desktop` job runs after the shared check on an Apple
Silicon `macos-latest` runner. It runs the
[Desktop release rehearsal](#desktop-release-rehearsal) unchanged: one ad-hoc
signed CLI (no Developer ID, no notarization), the app around those bytes, then
`--desktop-stage`, whose ditto round trip and pairing check gate the ZIP,
`--desktop-declaration` and `--desktop-launcher`. It uploads the signed CLI,
`kagikae-X.Y.Z.zip`, `kagikae-desktop_X.Y.Z_darwin_arm64.tar.gz` and the
stage, declaration and launcher results as the workflow artifact
`desktop-release`.

The `release` job needs that job and names the artifact's directory to
GoReleaser as `KAE_DESKTOP_RELEASE`. GoReleaser's post-build hook
`scripts/release-desktop-cli.sh` acts on the darwin/arm64 build only. It
requires the stage and launcher results to be successful results for the tag's
version that name the same CLI and ZIP, and the CLI, ZIP and launcher files to
be regular files with the digests the results record. It then puts that CLI,
mode 0755, in place of GoReleaser's own darwin/arm64 build, so the published
`kae_X.Y.Z_darwin_arm64.tar.gz` holds the executable the app bundles.
`checksum.extra_files` and `release.extra_files` add the ZIP and the
launcher archive: the one `checksums.txt` the job attests lists the CLI
archives, `kagikae-X.Y.Z.zip` and the launcher archive, so the attestation
covers all of them and `install.sh --with-app` finds the ZIP's entry. A release
without `KAE_DESKTOP_RELEASE` fails in the hook before any archive is made; a
`--snapshot` run without it keeps GoReleaser's build and adds no Desktop file.

The `packslip-desktop` job, beside the CLI's `packslip` job, signs the
published launcher archive as the separate project of
[Desktop launcher](#desktop-launcher):

- `go run ./scripts/releaseverify --packslip-desktop-prepare TAG COMMIT DIR LAUNCHER_RESULT`
  downloads `checksums.txt` and the launcher archive into an empty DIR. It
  accepts them only when the archive is byte for byte the one the launcher
  result composes, the manifest lists exactly the CLI archives, the ZIP and
  that archive, the manifest's ZIP digest is the one the declaration pins, and
  `gh attestation verify` accepts the archive for the tag, commit and workflow.
- The Packslip Action, at the CLI step's pin, signs that archive as the
  project `github.com/webkaz-labs/kagikae/desktop` with the bin
  `kagikae-desktop-install`, no resources and `attest: link`, and writes
  `packslip.desktop.sigstore.json` without uploading it.
- `--packslip-desktop-publish TAG COMMIT DIR LAUNCHER_RESULT BUNDLE` repeats
  those checks, requires the bundle to be named
  `packslip.desktop.sigstore.json` and to verify over the accepted archive
  with the release's exact identity and the Desktop statement, then uploads it
  under the CLI bundle's no-replace and retry rules
  ([RELEASE.md](RELEASE.md#release-procedure) step 4).

For v0.27.0 and later, `mise run release-verify -- vX.Y.Z` also downloads the
ZIP, the launcher archive and its bundle into a private subdirectory. It
requires the ZIP and the launcher archive to match the checksum manifest and to
carry the release's source provenance, the launcher archive to equal the one
composed from the manifest's ZIP digest and the published darwin/arm64 CLI, and
the bundle to verify as the Desktop project while a prefix of the identity is
refused. On Apple Silicon macOS it extracts the ZIP with `ditto` and runs the
[pairing check](#desktop-app-pairing) against the published darwin/arm64
archive; elsewhere its `desktop` field says that the pairing did not run. A
success adds `desktop`, `desktop_zip_sha256`, `desktop_launcher_sha256` and
`desktop_cli_sha256`. It does not run the launcher, install the app or check
mise's name discovery for the `/desktop` project.

`TestManifestExtrasEra`, `TestVerifyManifestDesktopEntries`,
`TestPrepareDesktopPackslip`, `TestPublishDesktopPackslip` and
`TestVerifyPublishedDesktop` cover these modes with stub runners, refusals
included. `TestReleaseDesktopCLIHook` runs the hook over fixture files: it
places the CLI for a release and a snapshot with inputs, leaves other targets
and an input-less snapshot as built, and refuses a release without inputs,
another version, an edited CLI, ZIP or launcher, results that disagree, a
failed result and a linked file, keeping the build.
`TestGoReleaserPublishesDesktopFiles` and
`TestReleaseWorkflowSignsDesktopLauncher` tie the GoReleaser configuration
and the workflow steps to these names and order.
`TestSignerCLISignsDesktopLauncher` signs a composed launcher archive with a
real Packslip CLI from `PACKSLIP_BIN`, using the workflow step's inputs and a
key in place of OIDC, and requires the Desktop spec to accept the statement and
the CLI spec to refuse it; CI's Signing test runs it with the release signer.

## Ownership

`releaseverify` supplies kagikae's historical archive policy, release identity and
Desktop app pairing;
`packslipverify` supplies product lifecycle/setup; `installverify` supplies lock and
receipt checks. They use `tools/devtools/distribution`, `completioncheck` and
`commandrun`. Product branches and loops do not become a lifecycle DSL. Fixture
HTTP routes are fixed and non-forwarding; unexpected paths and authorization
headers fail the final verdict. Declared missing-asset routes are explicit negative
controls. Query strings on a known route do not select different fixture content; query
matching and release-list pagination are not checked.

See [DOCUMENTATION.md](DOCUMENTATION.md) for the other portable maintenance checks.
