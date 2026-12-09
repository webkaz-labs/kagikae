package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/tools/devtools/distribution"
)

// desktopLauncherSpec states what a Packslip release/v1 signature of the
// Desktop launcher archive must hold. It keeps the CLI's release identity,
// issuer, source and URL base from releaseSpec and changes only the project,
// the single darwin/arm64 artifact whose one bin is the launcher, and the
// resources, of which it has none. releaseSpec itself is unchanged, so each
// spec refuses the other's statement.
func desktopLauncherSpec(tag, commit string) distribution.Spec {
	s := releaseSpec(tag, commit)
	s.Project = desktopLauncherProject
	s.Artifacts = []distribution.Artifact{{
		Name: desktopLauncherArchiveName(tag), OS: "darwin", Arch: "aarch64", Binary: desktopLauncherBin,
		Members: []string{desktopLauncherBin, desktopDeclarationName(tag)},
	}}
	s.Resources = nil
	return s
}

// desktopLauncherWire holds the only members a successful --desktop-launcher
// result carries.
type desktopLauncherWire struct {
	desktopDeclarationWire `json:",inline"`
	DesktopLauncherSHA256  map[string]string `json:"desktop_launcher_sha256"`
}

const (
	desktopLauncherVerifyUsage = "usage: releaseverify --desktop-launcher-verify /absolute/desktop-launcher-result.json /absolute/staging-directory-with-the-launcher COMMIT /absolute/packslip.desktop.sigstore.json"
	// desktopLauncherBundle is the bundle name the launcher's signature is
	// published under, beside the CLI's packslipAsset.
	desktopLauncherBundle = "packslip.desktop.sigstore.json"
	// desktopBundleMaxBytes bounds the bundle read; ValidateStatement refuses a
	// statement above 1 MiB.
	desktopBundleMaxBytes = 4 << 20
)

// desktopLauncherVerifyJob verifies a supplied Packslip signature over the
// staged launcher archive as the Desktop project. It downloads nothing and
// makes no GitHub request; signed source provenance stays with the release.
func desktopLauncherVerifyJob(ctx context.Context, args []string) (result, int) {
	if len(args) != 4 || !filepath.IsAbs(args[0]) || !filepath.IsAbs(args[1]) || !filepath.IsAbs(args[3]) {
		return result{Status: "failed", Reason: desktopLauncherVerifyUsage}, 1
	}
	run := func(name string, argv, env []string, cwd string) (string, error) {
		return commandContext(ctx, name, argv, env, cwd)
	}
	got, err := verifyDesktopLauncher(ctx, args[0], args[1], args[2], args[3], run)
	if err != nil {
		return result{Status: "failed", Tag: got.Tag, Reason: err.Error()}, 1
	}
	return got, 0
}

// verifyDesktopLauncher checks the staged archive against the launcher result,
// then gives Packslip private copies of the accepted bytes and of the bundle,
// so a staging entry replaced after the check is not what Packslip reads. It
// verifies the signature with the release's exact identity and issuer and the
// statement against desktopLauncherSpec, then requires the identity refusal
// the CLI verification requires.
func verifyDesktopLauncher(ctx context.Context, receipt, staging, commit, bundle string, run commandFunc) (got result, err error) {
	spec, archive, err := desktopLauncherSigningSpec(receipt, staging, commit)
	if err != nil {
		return result{}, err
	}
	got.Tag = spec.Tag
	signature, err := desktopReadBundle(bundle)
	if err != nil {
		return got, err
	}
	if err := ctx.Err(); err != nil {
		return got, err
	}
	work, err := os.MkdirTemp("", "kae-desktop-verify-")
	if err != nil {
		return got, err
	}
	defer func() {
		if e := removeWorkdir(work); e != nil {
			err = errors.Join(err, fmt.Errorf("temporary directory cleanup failed: %w", e))
		}
	}()
	toolchain, err := verifierTools(work, run)
	if err != nil {
		return got, err
	}
	name := spec.Artifacts[0].Name
	copied := filepath.Join(work, desktopLauncherBundle)
	if err := errors.Join(os.WriteFile(filepath.Join(work, name), archive, 0o600), os.WriteFile(copied, signature, 0o600)); err != nil {
		return got, err
	}
	if err := spec.VerifyPackslip(copied, work, work, distribution.Command(run)); err != nil {
		return got, err
	}
	if err := refuseForeignSigner(copied, spec, work, work, run); err != nil {
		return got, err
	}
	return result{
		Status: resultSuccess, Tag: spec.Tag, Toolchain: toolchain,
		DesktopLauncherSHA256: map[string]string{name: desktopSHA256(archive)},
		Packslip:              "signature by " + spec.Identity + " verified for project " + spec.Project + " over the staged launcher; foreign signer identity refused; source provenance not checked",
	}, nil
}

// desktopReadBundle reads the supplied bundle without following a link.
func desktopReadBundle(path string) ([]byte, error) {
	in, err := os.OpenFile(path, desktopOpenFlags, 0)
	if err != nil {
		return nil, fmt.Errorf("signature bundle: %w", err)
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("signature bundle: not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(in, desktopBundleMaxBytes+1))
	if err == nil && len(data) > desktopBundleMaxBytes {
		err = errors.New("too large")
	}
	if err != nil {
		return nil, fmt.Errorf("signature bundle: %w", err)
	}
	return data, nil
}

// desktopLauncherSigningSpec accepts the JSON result of a successful
// --desktop-launcher run and the staging directory it wrote, requires the
// staged archive to be byte for byte the archive that --desktop-launcher
// composes from the result's values, and returns the spec that the archive's
// Packslip signature must satisfy for commit with the accepted bytes. Like
// the other Desktop readers it catches a wrong or edited input, not a forged
// one: trust comes from the signature verified against the returned spec.
func desktopLauncherSigningSpec(receipt, staging, commit string) (distribution.Spec, []byte, error) {
	var launched desktopLauncherWire
	err := readDesktopResult(receipt, &launched)
	if err == nil {
		err = desktopStageReceiptValid(launched.desktopStageWire, desktopLaunchedPrefix, "not a Desktop launcher result")
	}
	if err != nil {
		return distribution.Spec{}, nil, fmt.Errorf("launcher result: %w", err)
	}
	tag := launched.Tag
	if !packslipRelease(tag) || !commitPattern.MatchString(commit) {
		return distribution.Spec{}, nil, errors.New("expected a signed-distribution release tag and full source commit")
	}
	declName, archive := desktopDeclarationName(tag), desktopLauncherArchiveName(tag)
	declSum, launcherSum := launched.DesktopDeclarationSHA256[declName], launched.DesktopLauncherSHA256[archive]
	if !slices.Equal(slices.Collect(maps.Keys(launched.DesktopDeclarationSHA256)), []string{declName}) || !desktopHexDigest(declSum) {
		return distribution.Spec{}, nil, fmt.Errorf("launcher result: expected only the %s SHA-256 as 64 lowercase hex characters", declName)
	}
	if !slices.Equal(slices.Collect(maps.Keys(launched.DesktopLauncherSHA256)), []string{archive}) || !desktopHexDigest(launcherSum) {
		return distribution.Spec{}, nil, fmt.Errorf("launcher result: expected only the %s SHA-256 as 64 lowercase hex characters", archive)
	}
	declaration := desktopDeclaration(tag, launched.DesktopZipSHA256[desktopZipName(tag)], launched.DesktopCLISHA256)
	if desktopSHA256([]byte(declaration)) != declSum {
		return distribution.Spec{}, nil, fmt.Errorf("launcher result: the %s SHA-256 is not that of the declaration its values compose", declName)
	}
	want, err := desktopLauncherArchive(tag, []byte(declaration), declSum)
	if err != nil {
		return distribution.Spec{}, nil, err
	}
	root, err := desktopOpenStaging(staging)
	if err != nil {
		return distribution.Spec{}, nil, err
	}
	defer root.Close()
	in, err := root.OpenFile(archive, desktopOpenFlags, 0)
	if err != nil {
		return distribution.Spec{}, nil, fmt.Errorf("launcher archive: %w", err)
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return distribution.Spec{}, nil, errors.New("launcher archive: not a regular file")
	}
	got, err := io.ReadAll(io.LimitReader(in, int64(len(want))+1))
	if err != nil {
		return distribution.Spec{}, nil, fmt.Errorf("launcher archive: %w", err)
	}
	if desktopSHA256(got) != launcherSum || !bytes.Equal(got, want) {
		return distribution.Spec{}, nil, fmt.Errorf("%s differs from the launcher archive the result describes", archive)
	}
	return desktopLauncherSpec(tag, commit), got, nil
}
