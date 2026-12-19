package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/tools/devtools/distribution"
)

// The Desktop assets of a release from desktopReleaseFrom: the release
// workflow's desktop job builds the app ZIP and the launcher archive, the
// release job publishes both with the CLI archives in one attested checksum
// manifest, and the Desktop signing job signs the launcher archive as the
// separate Packslip project. docs/DISTRIBUTION-VERIFY.md § Desktop release
// publication is the contract.

const desktopPackslipUsage = "usage: --packslip-desktop-prepare TAG COMMIT DIR LAUNCHER_RESULT | --packslip-desktop-publish TAG COMMIT DIR LAUNCHER_RESULT BUNDLE"

// desktopPackslipJob is the Desktop signing job's two modes. Prepare downloads
// the published launcher archive and the checksum manifest into an empty DIR
// and accepts them only as the launcher the desktop job's result describes;
// publish repeats that check, verifies the Action's bundle over those bytes
// and uploads it without replacing an asset.
func desktopPackslipJob(ctx context.Context, args []string) (result, int) {
	prepare := args[0] == "--packslip-desktop-prepare"
	if (prepare && len(args) != 5) || (!prepare && (args[0] != "--packslip-desktop-publish" || len(args) != 6)) {
		return result{Status: "failed", Reason: desktopPackslipUsage}, 1
	}
	tag, commit, dir, receipt := args[1], args[2], args[3], args[4]
	if !desktopRelease(tag) || !commitPattern.MatchString(commit) || !filepath.IsAbs(dir) || !filepath.IsAbs(receipt) || (!prepare && !filepath.IsAbs(args[5])) {
		return result{Status: "failed", Reason: "invalid tag, commit or absolute path; the Desktop assets are published from v0.27.0"}, 1
	}
	repo, err := os.Getwd()
	if err != nil {
		return result{Status: "failed", Reason: err.Error()}, 1
	}
	run := func(name string, argv, env []string, cwd string) (string, error) {
		return commandContext(ctx, name, argv, env, cwd)
	}
	if prepare {
		err = prepareDesktopPackslip(tag, commit, dir, receipt, repo, run)
	} else {
		err = publishDesktopPackslip(tag, commit, dir, receipt, args[5], repo, run)
	}
	if err != nil {
		return result{Status: "failed", Tag: tag, Reason: err.Error()}, 1
	}
	return result{Status: resultSuccess, Tag: tag, Packslip: args[0]}, 0
}

// prepareDesktopPackslip downloads the launcher archive and the checksum
// manifest of tag into dir, which must be empty, and accepts them with
// publishedDesktopLauncher. The signing Action then reads the archive there.
func prepareDesktopPackslip(tag, commit, dir, receipt, repo string, run commandFunc) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		return errors.New("published launcher staging directory must be empty")
	}
	if _, err := run("gh", []string{"release", "download", tag, "--repo", repository, "--dir", dir, "--pattern", "checksums.txt", "--pattern", desktopLauncherArchiveName(tag)}, nil, repo); err != nil {
		return err
	}
	_, err := publishedDesktopLauncher(tag, commit, dir, receipt, repo, run)
	return err
}

// publishDesktopPackslip checks dir again as prepare did, verifies bundle, the
// Action's packslip.desktop.sigstore.json, over the accepted launcher with the
// release's exact identity, and publishes it with publishBundle.
func publishDesktopPackslip(tag, commit, dir, receipt, bundle, repo string, run commandFunc) error {
	if filepath.Base(bundle) != desktopLauncherBundle {
		return fmt.Errorf("the bundle to publish must be named %s", desktopLauncherBundle)
	}
	spec, err := publishedDesktopLauncher(tag, commit, dir, receipt, repo, run)
	if err != nil {
		return err
	}
	verifyBundle := func(path string) error { return spec.VerifyPackslip(path, dir, repo, distribution.Command(run)) }
	if err := verifyBundle(bundle); err != nil {
		return err
	}
	return publishBundle(desktopLauncherBundle, bundle, tag, dir, repo, run, verifyBundle)
}

// publishedDesktopLauncher accepts the launcher archive in dir only when it is
// byte for byte the archive the launcher result describes for tag, the
// checksum manifest beside it lists exactly the CLI archives, the app ZIP and
// that archive, the manifest's ZIP digest is the one the launcher's
// declaration pins, and the archive carries this release's build provenance.
// It returns the spec the archive's Packslip signature must satisfy.
func publishedDesktopLauncher(tag, commit, dir, receipt, repo string, run commandFunc) (distribution.Spec, error) {
	spec, _, err := desktopLauncherSigningSpec(receipt, dir, commit)
	if err != nil {
		return distribution.Spec{}, err
	}
	if spec.Tag != tag {
		return distribution.Spec{}, fmt.Errorf("the launcher result is for %s, not %s", spec.Tag, tag)
	}
	var launched desktopLauncherWire
	if err := readDesktopResult(receipt, &launched); err != nil {
		return distribution.Spec{}, fmt.Errorf("launcher result: %w", err)
	}
	_, extras, err := distribution.VerifiedManifest(dir, spec.Artifacts, spec.ManifestExtras)
	if err != nil {
		return distribution.Spec{}, err
	}
	zip := desktopZipName(tag)
	if extras[zip] != launched.DesktopZipSHA256[zip] {
		return distribution.Spec{}, fmt.Errorf("the checksum manifest's %s digest is not the one the launcher's declaration pins", zip)
	}
	if err := spec.VerifySource(dir, repo, distribution.Command(run)); err != nil {
		return distribution.Spec{}, err
	}
	return spec, nil
}

// publishedDesktop is what verifyPublishedDesktop accepted.
type publishedDesktop struct {
	summary       string
	zip, launcher map[string]string
	cli           string
}

// verifyPublishedDesktop checks the Desktop assets of a published release from
// desktopReleaseFrom after the CLI archives in dir passed verification against
// the checksum manifest, whose digests of the Desktop assets are extras. It
// downloads the app ZIP, the launcher archive and its bundle into a new
// subdirectory, and requires each file to match the manifest and to carry this
// release's build provenance, the launcher archive to be exactly the one
// composed from the manifest's ZIP digest and the darwin/arm64 archive's kae,
// and its Packslip signature to verify as the Desktop project with the
// release's identity while a prefix of that identity is refused. On Apple
// Silicon macOS it also extracts the ZIP and runs the pairing check against the
// darwin/arm64 archive; elsewhere it reports that the pairing did not run.
func verifyPublishedDesktop(ctx context.Context, tag, commit, dir string, archives, extras map[string]string, system, arch, repo string, run commandFunc) (publishedDesktop, error) {
	zip, launcher := desktopZipName(tag), desktopLauncherArchiveName(tag)
	sub := filepath.Join(dir, "desktop")
	if err := os.Mkdir(sub, 0o700); err != nil {
		return publishedDesktop{}, err
	}
	if _, err := run("gh", []string{"release", "download", tag, "--repo", repository, "--dir", sub, "--pattern", zip, "--pattern", launcher, "--pattern", desktopLauncherBundle}, nil, repo); err != nil {
		return publishedDesktop{}, err
	}
	for _, name := range []string{zip, launcher} {
		sum, err := desktopFileSHA256(filepath.Join(sub, name))
		if err != nil {
			return publishedDesktop{}, err
		}
		if sum != extras[name] {
			return publishedDesktop{}, fmt.Errorf("checksum mismatch: %s", name)
		}
	}
	spec := desktopLauncherSpec(tag, commit)
	if err := spec.VerifyFileSource(filepath.Join(sub, zip), repo, distribution.Command(run)); err != nil {
		return publishedDesktop{}, err
	}
	if err := spec.VerifySource(sub, repo, distribution.Command(run)); err != nil {
		return publishedDesktop{}, err
	}
	native := archiveName(tag, "darwin", "arm64")
	payload, err := readArchive(filepath.Join(dir, native), true)
	if err != nil {
		return publishedDesktop{}, err
	}
	cli := desktopSHA256(payload)
	declaration := []byte(desktopDeclaration(tag, extras[zip], cli))
	want, err := desktopLauncherArchive(tag, declaration, desktopSHA256(declaration))
	if err != nil {
		return publishedDesktop{}, err
	}
	got, err := os.ReadFile(filepath.Join(sub, launcher))
	if err != nil {
		return publishedDesktop{}, err
	}
	if desktopSHA256(got) != desktopSHA256(want) {
		return publishedDesktop{}, fmt.Errorf("%s is not the launcher composed from the published ZIP and the darwin/arm64 CLI", launcher)
	}
	bundle := filepath.Join(sub, desktopLauncherBundle)
	if err := spec.VerifyPackslip(bundle, sub, repo, distribution.Command(run)); err != nil {
		return publishedDesktop{}, err
	}
	if err := refuseForeignSigner(bundle, spec, sub, repo, run); err != nil {
		return publishedDesktop{}, err
	}
	summary := "ZIP and launcher in the checksum manifest with source provenance; launcher composed from the ZIP and the darwin/arm64 CLI; " +
		"launcher signed as " + spec.Project + "; foreign signer identity refused; "
	if system != "darwin" || arch != "arm64" {
		summary += "ZIP pairing not run: it needs Apple Silicon macOS"
	} else {
		work, err := os.MkdirTemp(sub, "pair-")
		if err != nil {
			return publishedDesktop{}, err
		}
		app, err := desktopExtract(work, filepath.Join(sub, zip), run)
		if err != nil {
			return publishedDesktop{}, err
		}
		paired, err := verifyDesktopPair(ctx, tag, archives[native], filepath.Join(dir, native), app, repo, run)
		if err != nil {
			return publishedDesktop{}, fmt.Errorf("published ZIP: %w", err)
		}
		if paired.DesktopCLISHA256 != cli {
			return publishedDesktop{}, errors.New("published ZIP: the paired CLI is not the darwin/arm64 archive's")
		}
		summary += "ZIP extracted and paired with the darwin/arm64 archive"
	}
	return publishedDesktop{summary: summary, zip: map[string]string{zip: extras[zip]}, launcher: map[string]string{launcher: extras[launcher]}, cli: cli}, nil
}

// desktopFileSHA256 hashes a downloaded regular file without following a link.
func desktopFileSHA256(path string) (string, error) {
	in, err := os.OpenFile(path, desktopOpenFlags, 0)
	if err != nil {
		return "", err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	h := sha256.New()
	if _, err := io.Copy(h, in); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
