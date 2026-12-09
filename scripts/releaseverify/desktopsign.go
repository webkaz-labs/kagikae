package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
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

// desktopLauncherSigningSpec is the signing preflight: it accepts the JSON
// result of a successful --desktop-launcher run and the staging directory it
// wrote, requires the staged archive to be byte for byte the archive that
// --desktop-launcher composes from the result's values, and returns the spec
// that the archive's Packslip signature must satisfy for commit. Like the
// other Desktop readers it catches a wrong or edited input, not a forged one:
// trust comes from the signature verified against the returned spec.
func desktopLauncherSigningSpec(receipt, staging, commit string) (distribution.Spec, error) {
	var launched desktopLauncherWire
	err := readDesktopResult(receipt, &launched)
	if err == nil {
		err = desktopStageReceiptValid(launched.desktopStageWire, desktopLaunchedPrefix, "not a Desktop launcher result")
	}
	if err != nil {
		return distribution.Spec{}, fmt.Errorf("launcher result: %w", err)
	}
	tag := launched.Tag
	if !packslipRelease(tag) || !commitPattern.MatchString(commit) {
		return distribution.Spec{}, errors.New("expected a signed-distribution release tag and full source commit")
	}
	declName, archive := desktopDeclarationName(tag), desktopLauncherArchiveName(tag)
	declSum, launcherSum := launched.DesktopDeclarationSHA256[declName], launched.DesktopLauncherSHA256[archive]
	if !slices.Equal(slices.Collect(maps.Keys(launched.DesktopDeclarationSHA256)), []string{declName}) || !desktopHexDigest(declSum) {
		return distribution.Spec{}, fmt.Errorf("launcher result: expected only the %s SHA-256 as 64 lowercase hex characters", declName)
	}
	if !slices.Equal(slices.Collect(maps.Keys(launched.DesktopLauncherSHA256)), []string{archive}) || !desktopHexDigest(launcherSum) {
		return distribution.Spec{}, fmt.Errorf("launcher result: expected only the %s SHA-256 as 64 lowercase hex characters", archive)
	}
	declaration := desktopDeclaration(tag, launched.DesktopZipSHA256[desktopZipName(tag)], launched.DesktopCLISHA256)
	if desktopSHA256([]byte(declaration)) != declSum {
		return distribution.Spec{}, fmt.Errorf("launcher result: the %s SHA-256 is not that of the declaration its values compose", declName)
	}
	want, err := desktopLauncherArchive(tag, []byte(declaration), declSum)
	if err != nil {
		return distribution.Spec{}, err
	}
	root, err := desktopOpenStaging(staging)
	if err != nil {
		return distribution.Spec{}, err
	}
	defer root.Close()
	in, err := root.OpenFile(archive, desktopOpenFlags, 0)
	if err != nil {
		return distribution.Spec{}, fmt.Errorf("launcher archive: %w", err)
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return distribution.Spec{}, errors.New("launcher archive: not a regular file")
	}
	got, err := io.ReadAll(io.LimitReader(in, int64(len(want))+1))
	if err != nil {
		return distribution.Spec{}, fmt.Errorf("launcher archive: %w", err)
	}
	if desktopSHA256(got) != launcherSum || !bytes.Equal(got, want) {
		return distribution.Spec{}, fmt.Errorf("%s differs from the launcher archive the result describes", archive)
	}
	return desktopLauncherSpec(tag, commit), nil
}
