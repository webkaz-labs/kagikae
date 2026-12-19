// Command releaseverify verifies published artifacts before executing the native
// binary. gh owns download/provenance; the installer receives verified bytes via
// a non-forwarding curl fixture, so its HTTP transport is not tested. Run alone:
// smoke-run checks checkout status and info/exclude for leaks.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/tools/devtools/commandrun"
	"github.com/webkaz-labs/kagikae/tools/devtools/distribution"
)

const repository = "webkaz-labs/kagikae"

// resultSuccess is the status of a successful result; the Desktop declaration
// reader requires it of a staging result.
const resultSuccess = "success"

var tagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

type (
	commandFunc func(string, []string, []string, string) (string, error)
	result      struct {
		Status        string   `json:"status"`
		Tag           string   `json:"tag,omitempty"`
		Archives      []string `json:"archives,omitempty"`
		NativeVersion string   `json:"native_version,omitempty"`
		Installer     string   `json:"installer,omitempty"`
		Packslip      string   `json:"packslip,omitempty"`
		Toolchain     *tools   `json:"toolchain,omitempty"`
		Consumer      string   `json:"consumer,omitempty"`
		Desktop       string   `json:"desktop,omitempty"`
		// ArchiveSHA256 is the checksum manifest of archives that passed verification.
		ArchiveSHA256 map[string]string `json:"archive_sha256,omitempty"`
		// DesktopZipSHA256 maps the staged Desktop ZIP name to the SHA-256 of the
		// bytes the pairing check accepted.
		DesktopZipSHA256 map[string]string `json:"desktop_zip_sha256,omitempty"`
		// DesktopCLISHA256 is the SHA-256 of the kae executable inside the verified
		// archive, the bytes the paired app bundles at Contents/Helpers/kae.
		DesktopCLISHA256 string `json:"desktop_cli_sha256,omitempty"`
		// DesktopDeclarationSHA256 maps the staged Desktop mise declaration name to
		// the SHA-256 of the bytes written.
		DesktopDeclarationSHA256 map[string]string `json:"desktop_declaration_sha256,omitempty"`
		// DesktopLauncherSHA256 maps the staged Desktop launcher archive name to
		// the SHA-256 of the bytes written.
		DesktopLauncherSHA256 map[string]string `json:"desktop_launcher_sha256,omitempty"`
		Reason                string            `json:"reason,omitempty"`
	}
)

// tools records the versions this run actually exercised. Verifier versions
// float within their accepted range, so the result is the compatibility record.
// A run that does not use mise leaves it out.
type tools struct {
	Packslip string `json:"packslip"`
	Mise     string `json:"mise,omitempty"`
}

// exitError is a completed process with a nonzero status, distinguishable from
// a launch failure so a refusal control cannot pass on a missing executable.
// stderr lets a control require the refusal reason; Error() omits it.
type exitError struct {
	name, stderr string
	code         int
}

func (e exitError) Error() string { return fmt.Sprintf("%s failed: exit status %d", e.name, e.code) }

func command(name string, args, env []string, cwd string) (string, error) {
	return commandContext(context.Background(), name, args, env, cwd)
}

func commandContext(parent context.Context, name string, args, env []string, cwd string) (string, error) {
	result, err := (commandrun.Command{Name: name, Args: args, Env: env, Dir: cwd, Timeout: 5 * time.Minute}).Run(parent)
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", filepath.Base(name), err)
	}
	if result.ExitCode != 0 {
		return "", exitError{name: filepath.Base(name), stderr: result.Stderr, code: result.ExitCode}
	}
	return result.Stdout, nil
}

// intelMacDropped is the first release without a darwin/amd64 (Intel macOS)
// archive; earlier tags keep the four archives they were published with. It
// assumes the release after v0.23.0 is v0.24.0; adjust it before tagging if not.
var intelMacDropped = [3]uint64{0, 24, 0}

// releaseFrom reports whether an explicit vX.Y.Z tag is at or after from.
func releaseFrom(tag string, from [3]uint64) bool {
	if !tagPattern.MatchString(tag) {
		return false
	}
	got, ok := distribution.Triple(tag[1:])
	return ok && slices.Compare(got[:], from[:]) >= 0
}

// externLicenseFrom is the first release whose archive carries the bundled
// extern tree's MIT license, internal/extern/LICENSE (the first after v0.25.0,
// whose binary links internal/extern/proc).
var externLicenseFrom = [3]uint64{0, 25, 1}

// archiveMembers is every member of a CLI archive of tag, in .goreleaser.yaml's
// order: the binary, LICENSE and README.md; the completions from the first
// signed-distribution release; the extern license from externLicenseFrom.
func archiveMembers(tag string) []string {
	members := []string{"kae", "LICENSE", "README.md"}
	if packslipRelease(tag) {
		for _, shell := range []string{"bash", "zsh", "fish"} {
			members = append(members, "completions/kae."+shell)
		}
	}
	if releaseFrom(tag, externLicenseFrom) {
		members = append(members, "internal/extern/LICENSE")
	}
	return members
}

func archiveName(tag, system, arch string) string {
	return fmt.Sprintf("kae_%s_%s_%s.tar.gz", tag[1:], system, arch)
}

func archivesFor(tag string) ([]string, error) {
	if !tagPattern.MatchString(tag) {
		return nil, errors.New("expected explicit vX.Y.Z tag")
	}
	var names []string
	for _, system := range []string{"darwin", "linux"} {
		for _, arch := range []string{"amd64", "arm64"} {
			if system == "darwin" && arch == "amd64" && releaseFrom(tag, intelMacDropped) {
				continue
			}
			names = append(names, archiveName(tag, system, arch))
		}
	}
	sort.Strings(names)
	return names, nil
}

func readArchive(path string, binary bool) ([]byte, error) {
	members := map[string]bool{}
	for _, member := range archiveMembers(archiveTag(path)) {
		members[member] = true
	}
	selected := ""
	if binary {
		selected = "kae"
	}
	return distribution.ReadArchive(path, members, selected)
}

// archiveTag is the tag an archive named kae_<version>_<os>_<arch> belongs to,
// "" for another name.
func archiveTag(path string) string {
	if parts := strings.Split(filepath.Base(path), "_"); len(parts) == 4 {
		return "v" + parts[1]
	}
	return ""
}

// verifyArchives verifies the CLI archives in dir against the checksum
// manifest, which must list exactly them and the manifestExtras of their tag.
func verifyArchives(dir string, names []string) (map[string]string, error) {
	archives, _, err := verifyManifest(dir, names)
	return archives, err
}

// verifyManifest is verifyArchives that also returns the manifest's digests of
// the manifestExtras.
func verifyManifest(dir string, names []string) (archives, extras map[string]string, err error) {
	artifacts := make([]distribution.Artifact, 0, len(names))
	tag := ""
	for _, name := range names {
		if tag == "" {
			tag = archiveTag(name)
		}
		if archiveTag(name) != tag {
			return nil, nil, errors.New("archives of more than one release")
		}
		artifacts = append(artifacts, distribution.Artifact{Name: name, Members: archiveMembers(archiveTag(name))})
	}
	return distribution.VerifiedManifest(dir, artifacts, manifestExtras(tag))
}

// desktopReleaseFrom is the first release that publishes the Desktop app ZIP
// and the launcher archive beside the CLI archives, in the same checksum
// manifest.
var desktopReleaseFrom = [3]uint64{0, 27, 0}

func desktopRelease(tag string) bool { return releaseFrom(tag, desktopReleaseFrom) }

// manifestExtras is what the checksum manifest of tag lists besides the CLI
// archives: from desktopReleaseFrom, the Desktop app ZIP and launcher archive.
func manifestExtras(tag string) []string {
	if !desktopRelease(tag) {
		return nil
	}
	return []string{desktopZipName(tag), desktopLauncherArchiveName(tag)}
}

// releaseDownloadBase is the fixed origin of the release assets of tag.
func releaseDownloadBase(tag string) string {
	return "https://github.com/" + repository + "/releases/download/" + tag + "/"
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

func installerSmoke(repo, dir, tag, native string, run commandFunc) error {
	base := releaseDownloadBase(tag)
	files := map[string]string{}
	for _, name := range []string{native, "checksums.txt"} {
		files[base+name] = filepath.Join(dir, name)
	}
	shim, err := distribution.CurlFixture(files)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte(shim), 0o700); err != nil {
		return err
	}
	doc := "## Published installer\n\n```bash\nPATH=" + shellQuote(dir) + ":\"$PATH\" KAE_REPO=" + repository + " sh scripts/install.sh --version " + tag + " --install-dir \"$HOME/bin\"\ntest \"$(\"$HOME/bin/kae\" version)\" = 'kae " + tag + "'\n```\n"
	docPath := filepath.Join(dir, "installer.md")
	return runSmokeDocument(repo, dir, docPath, "## Published installer", doc, run)
}

func runSmokeDocument(repo, dir, docPath, heading, doc string, run commandFunc) error {
	if err := os.WriteFile(docPath, []byte(doc), 0o600); err != nil {
		return err
	}
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "SMOKE_DOC=") && !strings.HasPrefix(entry, "SMOKE_WHOLE_FILE=") && !strings.HasPrefix(entry, "TMPDIR=") {
			env = append(env, entry)
		}
	}
	env = append(env, "SMOKE_DOC="+docPath, "SMOKE_WHOLE_FILE=0", "TMPDIR="+dir)
	_, err := run("bash", []string{"scripts/smoke-run.sh", heading}, env, repo)
	return err
}

func verify(tag, repo, dir, system, arch string, run commandFunc) (result, error) {
	names, err := archivesFor(tag)
	if err != nil {
		return result{}, err
	}
	native := archiveName(tag, system, arch)
	if !slices.Contains(names, native) {
		return result{}, errors.New("native platform unavailable")
	}
	var toolchain *tools
	if packslipRelease(tag) {
		if toolchain, err = verifierTools(repo, run); err != nil {
			return result{}, err
		}
	}
	if _, err := run("gh", []string{"release", "download", tag, "--repo", repository, "--dir", dir, "--pattern", "checksums.txt", "--pattern", "kae_*.tar.gz"}, nil, repo); err != nil {
		return result{}, err
	}
	digests, extras, err := verifyManifest(dir, names)
	if err != nil {
		return result{}, err
	}
	packslip := ""
	var desktop publishedDesktop
	if packslipRelease(tag) {
		commit, err := run("git", []string{"rev-parse", tag + "^{commit}"}, nil, repo)
		commit = strings.TrimSpace(commit)
		if err != nil || !commitPattern.MatchString(commit) {
			return result{}, errors.New("fetch the explicit release tag before verification")
		}
		if err := verifySource(tag, commit, dir, names, repo, run); err != nil {
			return result{}, err
		}
		if _, err := run("gh", []string{"release", "download", tag, "--repo", repository, "--dir", dir, "--pattern", packslipAsset}, nil, repo); err != nil {
			return result{}, err
		}
		if err := verifyPackslip(filepath.Join(dir, packslipAsset), tag, commit, dir, repo, run); err != nil {
			return result{}, err
		}
		if err := refuseForeignSigner(filepath.Join(dir, packslipAsset), releaseSpec(tag, commit), dir, repo, run); err != nil {
			return result{}, err
		}
		packslip = "signature, source, archives and completion resources verified; foreign signer identity refused"
		if desktopRelease(tag) {
			// Commands still stop on an interrupt through run; the pairing
			// check's own context checks are not tied to it here.
			if desktop, err = verifyPublishedDesktop(context.Background(), tag, commit, dir, digests, extras, system, arch, repo, run); err != nil {
				return result{}, fmt.Errorf("desktop assets: %w", err)
			}
		}
	} else {
		for _, name := range names {
			if _, err := run("gh", []string{"attestation", "verify", filepath.Join(dir, name), "--repo", repository}, nil, repo); err != nil {
				return result{}, err
			}
		}
	}
	payload, err := readArchive(filepath.Join(dir, native), true)
	if err != nil {
		return result{}, err
	}
	binary := filepath.Join(dir, "kae")
	if err := os.WriteFile(binary, payload, 0o700); err != nil {
		return result{}, err
	}
	// Reuse the canonical root derivation with no inherited auth/tool variables.
	// The outer temporary directory owns the preamble's nested HOME as well.
	version, err := run("/bin/sh", []string{"-eu", "-c", `. scripts/smoke-env.sh; "$1" version`, "sh", binary},
		[]string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}, repo)
	if err != nil {
		return result{}, err
	}
	if strings.TrimSpace(version) != "kae "+tag {
		return result{}, errors.New("native version mismatch")
	}
	if err := installerSmoke(repo, dir, tag, native, run); err != nil {
		return result{}, err
	}
	consumer := ""
	if packslipRelease(tag) {
		heading := "## Published Packslip consumer"
		doc := heading + "\n\n```bash\ngo run ./scripts/packslipverify published " + tag + "\n```\n"
		if err := runSmokeDocument(repo, dir, filepath.Join(dir, "consumer.md"), heading, doc, run); err != nil {
			return result{}, fmt.Errorf("published mise consumer: %w", err)
		}
		consumer = "native mise backend and completion verified"
		if os.Getenv("KAE_RELEASE_VERIFY_FRESH") == "1" {
			consumer += "; isolated zero-age release policy"
		}
	}
	return result{
		Status: "success", Tag: tag, Archives: names, ArchiveSHA256: digests, NativeVersion: strings.TrimSpace(version), Installer: "verified-assets fixture", Packslip: packslip, Toolchain: toolchain, Consumer: consumer,
		Desktop: desktop.summary, DesktopZipSHA256: desktop.zip, DesktopLauncherSHA256: desktop.launcher, DesktopCLISHA256: desktop.cli,
	}, nil
}

// removeWorkdir restores owner access to directories a killed smoke may have
// made read-only. WalkDir does not follow symlinks outside this owned root.
func removeWorkdir(root string) error {
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.Chmod(path, 0o700)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(root)
}

func mainResult(ctx context.Context) (got result, code int) {
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "--packslip-desktop-") {
		return desktopPackslipJob(ctx, os.Args[1:])
	}
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "--packslip-") {
		return packslipJob(ctx, os.Args[1:])
	}
	if len(os.Args) > 1 && os.Args[1] == "--desktop-pair" {
		return desktopPair(ctx, os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "--desktop-stage" {
		return desktopStage(ctx, os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "--desktop-declaration" {
		return desktopDeclarationJob(ctx, os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "--desktop-launcher" {
		return desktopLauncherJob(ctx, os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "--desktop-launcher-verify" {
		return desktopLauncherVerifyJob(ctx, os.Args[2:])
	}
	if len(os.Args) != 2 {
		return result{Status: "failed", Reason: "usage: releaseverify vX.Y.Z (from repository root)"}, 1
	}
	tag := os.Args[1]
	names, err := archivesFor(tag)
	if err != nil {
		return result{Status: "failed", Reason: err.Error()}, 1
	}
	if !slices.Contains(names, archiveName(tag, runtime.GOOS, runtime.GOARCH)) {
		return result{Status: "unavailable", Reason: "native platform unavailable"}, 2
	}
	requiredTools := []string{"gh", "bash", "git"}
	if packslipRelease(tag) {
		requiredTools = append(requiredTools, "packslip", "mise", "go")
	}
	for _, tool := range requiredTools {
		if _, err := exec.LookPath(tool); err != nil {
			return result{Status: "unavailable", Reason: "required tool unavailable: " + tool}, 2
		}
	}
	repo, err := os.Getwd()
	if err != nil {
		return result{Status: "failed", Reason: err.Error()}, 1
	}
	for _, path := range []string{"scripts/install.sh", "scripts/smoke-run.sh"} {
		if _, err := os.Stat(filepath.Join(repo, path)); err != nil {
			return result{Status: "unavailable", Reason: "run from repository root"}, 2
		}
	}
	dir, err := os.MkdirTemp("", "kae-release-verify-")
	if err != nil {
		return result{Status: "failed", Reason: err.Error()}, 1
	}
	defer func() {
		if err := removeWorkdir(dir); err != nil {
			got = result{Status: "failed", Tag: tag, Reason: "temporary directory cleanup failed: " + err.Error()}
			code = 1
		}
	}()
	run := func(name string, args, env []string, cwd string) (string, error) {
		return commandContext(ctx, name, args, env, cwd)
	}
	got, err = verify(tag, repo, dir, runtime.GOOS, runtime.GOARCH, run)
	if err != nil {
		return result{Status: "failed", Tag: tag, Reason: err.Error()}, 1
	}
	return got, 0
}

// printArchiveMembers is the --archive-members mode: archiveMembers(tag), one
// per line, so a script that packs a rehearsal archive packs exactly what this
// command verifies. It is plain text, not a JSON result.
func printArchiveMembers(stdout, stderr io.Writer, args []string) int {
	if len(args) != 1 || !tagPattern.MatchString(args[0]) {
		fmt.Fprintln(stderr, "usage: releaseverify --archive-members vX.Y.Z")
		return 64
	}
	for _, member := range archiveMembers(args[0]) {
		fmt.Fprintln(stdout, member)
	}
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--archive-members" {
		os.Exit(printArchiveMembers(os.Stdout, os.Stderr, os.Args[2:]))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	got, code := mainResult(ctx)
	stop()
	if err := json.NewEncoder(os.Stdout).Encode(got); err != nil {
		os.Exit(1)
	}
	os.Exit(code)
}
