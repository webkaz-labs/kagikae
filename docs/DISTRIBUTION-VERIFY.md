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
`shell` and `archive`. Use an empty array when none are expected.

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
begins with `consistency only:` and restates this scope.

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

`go run ./scripts/releaseverify --desktop-stage vX.Y.Z ARCHIVE_SHA256 /absolute/kae_X.Y.Z_darwin_arm64.tar.gz /absolute/kagikae.app /absolute/new-output-directory`

This packages the signed app for publication and keeps the pairing check as
the gate, so the release ZIP needs no second procedure. The app must be named
`kagikae.app`, and the output must not exist yet under a directory owned and
writable only by the current user. The command first snapshots the app under
the pairing trust and budget rules above. `/usr/bin/ditto -c -k --keepParent`
archives that snapshot without resource forks, extended attributes or ACLs,
within the 1 GiB budget. `ditto -x -k` then extracts it into the same private
directory, which must hold only `kagikae.app`. That extracted app goes through
the pairing check above, so signatures are verified after the round trip.
Only after the check succeeds does the command create the output directory
holding `kagikae-X.Y.Z.zip`; a refusal leaves the output path absent.
`ditto` extracts only the ZIP this run wrote; the command reads no ZIP from
elsewhere. The success result adds `desktop_zip_sha256`, keyed by the ZIP name,
and the `desktop` field begins with `staged ZIP extracted and paired;`.
Developer ID signing, notarization, the public entry and publication remain
separate steps. Stapling a notarization ticket changes the app, so stage the
stapled app again into another new directory.

`TestDesktopStageWritesOnlyPairedZip` checks the staged ZIP and its reported
digest, and refusals for an unpaired app, an existing output, a shared output
parent and another app name.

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
