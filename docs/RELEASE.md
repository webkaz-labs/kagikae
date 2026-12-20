# Release Process

## Current release — kae v0.28.0

Minor release. Reader-visible JSON change: `kae quota list --json` and the
one-account report now report a fresh row whose required window has zero
remaining as `exhausted` rather than `available`, so a reader that took
`available` to mean fresh evidence must read `observed_at` instead. Those
reports and `kae quota pick --explain` add `credits` and, on a stopped row,
`stop_kind`, derived for Codex from the App Server's rate-limit response and
`unknown` otherwise. `kae schema` adds the new enum values and definitions and
now states that enum values may be added without a schema version change
(CHANGELOG; [CLI.md](CLI.md) § kae quota Semantics and § kae schema Semantics).
State needs no migration: a saved App Server receipt without the new members
reads as `unknown`. Candidate assessment:
[ACCEPTANCE.md](ACCEPTANCE.md) § v0.28.0 candidate.

## Release procedure

Releases are cut by pushing a `vX.Y.Z` tag; GitHub Actions
([.github/workflows/release.yml](../.github/workflows/release.yml)) runs
[GoReleaser](https://goreleaser.com) ([.goreleaser.yaml](../.goreleaser.yaml))
to build, archive, checksum, and publish. Do **not** create the GitHub release
by hand — the tag does it.

The tagged release distributes the CLI and, from v0.27.0, the ad-hoc signed
Desktop app for Apple Silicon. On macOS, `mise run install` from a checkout
builds the Desktop app with a matching CLI. The
[Desktop delivery order](ROADMAP.md#desktop-delivery-order) tracks the
acceptance that remains before the README documents the public app install.

1. Bump `toolVersion` in `internal/cmd/cmd.go` to the new `vX.Y.Z` (the binary's
   reported version is hardcoded, not injected; it must match the tag), the
   `TestBuildVersionReport` expectation and the `toolVersion` needle in
   `scripts/packslipverify/fixtures.go`. While `.goreleaser.yaml` excludes
   darwin/amd64 unconditionally, that tag is v0.24.0 or later, including a patch
   tag released after a failed signer change (below); otherwise first move
   `intelMacDropped` in `scripts/releaseverify` and the `scripts/install.sh`
   boundary to it.
2. Follow [VALIDATION.md](VALIDATION.md) § Standard Suite: run its commit gate and
   **every slower release-time check it names**, including `release-evidence`, before
   the tag. Update the docs (ROADMAP/VALIDATION and any behavior docs). Work the
   release checks in
   [ACCEPTANCE.md](ACCEPTANCE.md) before the tag, and remove the previous
   candidate record there — nothing in it runs from
   `mise run check`, and that file is where a result is recorded. Follow its
   § Optional account-combination checks for the release classification of checks
   that require additional account combinations.
3. Merge to `main` and push; CI (`ci.yml`) must be green on that commit, both the
   `check.yml` job and the arm64 `platforms.yml` jobs. The release workflow re-runs
   only `check.yml`, so this step is where the platform jobs gate a release.
4. Tag and push: `git tag -a vX.Y.Z -m "kae vX.Y.Z — <summary>"` then
   `git push origin vX.Y.Z`. The release workflow gates on the same `check.yml`
   CI runs — a **subset** of `mise run check`, and that workflow's own steps are
   the copy of it to read — then a `desktop` job on an Apple Silicon runner
   builds the ad-hoc signed app around a signed darwin/arm64 CLI, and
   GoReleaser builds darwin/arm64 and linux × amd64/arm64
   (`kae_<version>_<os>_<arch>.tar.gz` + `checksums.txt`), with that signed
   CLI as the darwin/arm64 executable and the app ZIP and launcher archive as
   extra release files listed in `checksums.txt`
   ([DISTRIBUTION-VERIFY.md](DISTRIBUTION-VERIFY.md) § Desktop release
   publication). It creates the release with a grouped changelog, and the job
   attests every file the release checksum manifest names. A separate
   `packslip` job then downloads the published CLI archives for the exact tag
   and source commit, verifies their provenance and signs their release/v1
   metadata with the Packslip 1.11.5 Action; the `packslip-desktop` job signs
   the launcher archive the same way, with the same Action pin, as
   `packslip.desktop.sigstore.json`. The workflow
   owns the full Action commit pin, and that Action checks the CLI archive it
   downloads against the digest map in the pinned commit, so the pin also fixes
   the signing CLI. The signer stays an exact pin, the same in both signing
   steps, and changes only in its own commit and release, together with the
   fixture's signing CLI
   (`signerPackslip` in `scripts/packslipverify`) and the version, digest and
   source commit in `check.yml`'s `Signing test` step. Linux archives are signed as
   `gnu`: Packslip 1.4.0 and later omit `libc` for a static Linux build, which
   would let musl hosts select it, while [CLI.md](CLI.md#installation-and-updates)
   § Installation and updates keeps musl outside the Packslip selection. `--packslip-prepare` therefore writes the Action's
   manifest from the verifier's spec, and `--packslip-publish` refuses a
   statement whose `libc` differs. The workflow runs only on a tag and has no
   dry run, so a new signer first runs on the next release. Before that, run the
   fixture smoke and `PACKSLIP_BIN=/absolute/packslip go test -count=1 -run
   '^TestSignerCLI' ./scripts/releaseverify` with the new signer's CLI: it signs
   static archives and a Desktop launcher archive with the Action inputs read
   from the workflow and checks each statement against the verifier's spec. CI
   also runs those tests
   on linux/amd64 with the current signer, fetched by digest and verified with
   `gh attestation verify` under the pinned Action's provenance policy, so a pull request that bumps the signer runs it with
   the new CLI there. Results are recorded
   in [VALIDATION.md](VALIDATION.md) § Packslip consumer smoke. Completion
   assets are generated by the existing CLI generator and included in each
   archive. When a change touches `.goreleaser.yaml`'s archive members, change
   `archiveMembers` in `scripts/releaseverify` in the same commit. When it
   touches the build flags or `scripts/release-completions.sh`, or adds a member
   that is neither a checkout file nor a completion, change
   `scripts/desktop-rehearsal.sh` in the same commit too: the
   [Desktop release rehearsal](DISTRIBUTION-VERIFY.md#desktop-release-rehearsal)
   builds the darwin/arm64 CLI a release publishes.
5. Run `KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify -- vX.Y.Z` from the
   repository root (the zero-age consumer is the standard post-publication
   check; see below), alone while no other task edits the checkout. It downloads
   through `gh`, verifies the manifest, archive contents and provenance
   attestations, then checks the native version and installer in isolated
   environments. For v0.21.0 onward, it also requires the local tag, a Packslip
   verifier `>=1.1.1,<2`, mise 2026.9.3 or later and Go, checking both versions
   before downloading; validates the exact GitHub OIDC signer, source commit,
   archive metadata and static resources, and requires `packslip verify` to
   refuse the same bundle under a workflow identity that is a strict prefix of
   the release's; then installs the published version through the real native
   mise consumer with production trust settings, after requiring that consumer,
   in separate HOME/XDG roots, to refuse the same version under an identity that
   is a strict prefix of the release's and under one that extends it. Each
   refusal must be the identity mismatch naming the configured identity, not
   merely a nonzero exit. Verifier versions are lower bounds, not exact pins:
   the JSON `toolchain` field records the Packslip and mise versions the run
   exercised, and those refusal controls are the evidence that a newer release
   still checks the signer. Upstream's 1.2.0 through 1.6.0 release notes state
   that 1.x keeps the release/v1 format, so the verifier need not match the
   signer. Verify a downloaded Packslip with `gh attestation verify <archive>
   --repo jdx/packslip` first. The pinned signer's build provenance names
   `refs/heads/release-plz` rather than the tag, so do not
   require `--source-ref refs/tags/vX.Y.Z` for it. The installer receives only
   the verified assets through a non-forwarding curl fixture; its HTTP transport
   is not tested by this command. JSON `status` is `success`, `failed`, or
   `unavailable`. Success exits zero; the other statuses exit nonzero through
   `go run`, so use the JSON status to distinguish them. A missing prerequisite
   is not a passing check. From v0.27.0 it also verifies the Desktop app ZIP,
   the launcher archive and its signature, and on Apple Silicon macOS pairs the
   ZIP with the darwin/arm64 archive
   ([DISTRIBUTION-VERIFY.md](DISTRIBUTION-VERIFY.md) § Desktop release
   publication).

Without `KAE_RELEASE_VERIFY_FRESH=1`, the consumer retains mise's default
release-age policy; either way it requests an exact version. mise 2026.9.10 and
later install an exact `packslip:` pin during the release-age wait (its release
notes). Observed 2026-10-05 with mise 2026.10.2: the exact pin installed v0.23.0
about 16 hours after publication under the default policy, while `latest`
skipped 0.23.0 ("verified release time is after the allowed cutoff") and `mise
ls-remote` hid it. On such a mise, a default-policy pass for a fresh tag
therefore does not show that users of a fuzzy or `latest` request can install it
yet. An older mise may refuse a fresh tag even when its signature verifies; the
identity control then fails closed because the refusal is not an identity
mismatch. The operator's post-publication check is the publisher verifying their
own release, so it runs `KAE_RELEASE_VERIFY_FRESH=1 mise run release-verify --
vX.Y.Z` as the standard step instead of waiting for the cutoff. This sets the
temporary consumer configuration's minimum age to zero; it changes neither the
operator's configuration nor the signature requirements. Record in the
acceptance result that the check ran with zero minimum age; it is not a
default-policy pass.

If archives exist but the Packslip job fails, the release is incomplete. Retry
only the failed signing job against the same published bytes, then rerun the
consumer verification. The same holds for the `packslip-desktop` job; its retry
reads the `desktop-release` workflow artifact, so retry it while that artifact
is retained. `scripts/releaseverify` accepts an existing bundle only
after verifying it against those bytes and refuses conflicting metadata; its
upload retries are bounded and do not use `--clobber`. A rerun uses the tag's
own workflow, so when a signer change is what fails, revert that commit's
Action pin and `signerPackslip` and release the next patch tag instead; the
failed tag stays incomplete. Do not rerun GoReleaser, replace archives under a
signed manifest, or fall back to an unsigned backend to repair this failure.

The verifier owns its command process groups and installer temporary parent.
Waiting for a shell to exit does not by itself stop its descendants; the lifecycle
controls in `scripts/releaseverify/lifecycle_test.go` cover that boundary. Detached
process groups and cleanup after SIGKILL of the verifier itself are outside the
cleanup guarantee. Do not broaden cleanup to unrelated processes or directories.

GoReleaser auto-generates the changelog from commits; edit the release body
afterward for curated highlights when useful. Record changes to public JSON,
exit codes and launch flags in [CHANGELOG.md](../CHANGELOG.md).
Windows is not built
([ROADMAP.md](ROADMAP.md): `internal/lock` is Unix-only).

**This file carries the current release pointer, next target and procedure, not the history.** What shipped
is the tag, the GitHub release it created, and `git log`. A per-release entry lived here for
every version through v0.17.0, and the file was cumulative, so
`git show v0.17.0:docs/RELEASE.md` is the whole set. Read an entry as of its own
tag: its forward pointers were not maintained forward, so an item it defers to
[ROADMAP.md](ROADMAP.md) may have shipped since — that file and `git log` are
where to check.
