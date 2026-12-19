package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// releaseDesktopTag is the first tag whose release publishes the Desktop assets.
const releaseDesktopTag = "v0.27.0"

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func marshalResult(t *testing.T, r result) []byte {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// releaseLauncher runs --desktop-declaration and --desktop-launcher on the
// fixture stage result moved to releaseDesktopTag, as the release workflow's
// desktop job does, and returns the staging directory and the launcher result.
func releaseLauncher(t *testing.T) (string, string) {
	t.Helper()
	staging := desktopStaging(t)
	stage := strings.ReplaceAll(string(receiptJSON(t, nil)), "0.25.0", releaseDesktopTag[1:])
	declared, code := desktopDeclarationJob(context.Background(), []string{writeReceipt(t, []byte(stage)), staging})
	if code != 0 {
		t.Fatalf("declaration refused: %+v", declared)
	}
	launched, code := desktopLauncherJob(context.Background(), []string{writeReceipt(t, marshalResult(t, declared)), staging})
	if code != 0 {
		t.Fatalf("launcher refused: %+v", launched)
	}
	return staging, writeReceipt(t, marshalResult(t, launched))
}

// writeManifest writes checksums.txt into dir from name/digest pairs.
func writeManifest(t *testing.T, dir string, entries map[string]string) {
	t.Helper()
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		fmt.Fprintf(&b, "%s  %s\n", entries[name], name)
	}
	desktopWrite(t, filepath.Join(dir, "checksums.txt"), []byte(b.String()), 0o600)
}

// releaseManifest is the checksum manifest a release from desktopReleaseFrom
// publishes: the CLI archives, the app ZIP and the launcher archive.
func releaseManifest(tag, launcherSum string) map[string]string {
	entries := map[string]string{desktopZipName(tag): declarationZipSHA, desktopLauncherArchiveName(tag): launcherSum}
	names, _ := archivesFor(tag)
	for _, name := range names {
		entries[name] = strings.Repeat("e", 64)
	}
	return entries
}

// Contract: from v0.27.0 the checksum manifest lists the app ZIP and launcher
// archive besides the CLI archives; earlier tags list only the archives.
func TestManifestExtrasEra(t *testing.T) {
	for tag, want := range map[string][]string{
		"v0.26.0": nil,
		"v0.27.0": {"kagikae-0.27.0.zip", "kagikae-desktop_0.27.0_darwin_arm64.tar.gz"},
		"v0.28.1": {"kagikae-0.28.1.zip", "kagikae-desktop_0.28.1_darwin_arm64.tar.gz"},
	} {
		if got := manifestExtras(tag); !slices.Equal(got, want) {
			t.Fatalf("manifestExtras(%s) = %q, want %q", tag, got, want)
		}
		if got := releaseSpec(tag, signCommit).ManifestExtras; !slices.Equal(got, want) {
			t.Fatalf("releaseSpec(%s).ManifestExtras = %q, want %q", tag, got, want)
		}
	}
	spec := desktopLauncherSpec(releaseDesktopTag, signCommit)
	cli, _ := archivesFor(releaseDesktopTag)
	if want := append(cli, "kagikae-0.27.0.zip"); !slices.Equal(spec.ManifestExtras, want) {
		t.Fatalf("Desktop spec extras %q, want %q", spec.ManifestExtras, want)
	}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Contract: a v0.27.0 manifest verifies only with both Desktop entries and no
// other one, and its archive digests stay the CLI archives alone.
func TestVerifyManifestDesktopEntries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]string)
		want   string
	}{
		{name: "both entries"},
		{name: "no ZIP", change: func(m map[string]string) { delete(m, desktopZipName(releaseDesktopTag)) }, want: "unexpected checksum manifest set"},
		{name: "no launcher", change: func(m map[string]string) { delete(m, desktopLauncherArchiveName(releaseDesktopTag)) }, want: "unexpected checksum manifest set"},
		{name: "another entry", change: func(m map[string]string) { m["notes.txt"] = strings.Repeat("f", 64) }, want: "unexpected checksum manifest set"},
		{name: "renamed ZIP", change: func(m map[string]string) {
			m["kagikae-0.27.1.zip"] = m[desktopZipName(releaseDesktopTag)]
			delete(m, desktopZipName(releaseDesktopTag))
		}, want: "missing checksum entry: kagikae-0.27.0.zip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			names := fixtureForTag(t, dir, releaseDesktopTag, "")
			data, err := os.ReadFile(filepath.Join(dir, "checksums.txt"))
			if err != nil {
				t.Fatal(err)
			}
			entries := map[string]string{desktopZipName(releaseDesktopTag): declarationZipSHA, desktopLauncherArchiveName(releaseDesktopTag): strings.Repeat("d", 64)}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				sum, name, _ := strings.Cut(line, "  ")
				entries[name] = sum
			}
			want := map[string]string{}
			for _, name := range names {
				want[name] = entries[name]
			}
			if tc.change != nil {
				tc.change(entries)
			}
			writeManifest(t, dir, entries)
			archives, extras, err := verifyManifest(dir, names)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(archives, want) || extras[desktopZipName(releaseDesktopTag)] != declarationZipSHA || len(extras) != 2 {
				t.Fatalf("archives %v extras %v", archives, extras)
			}
		})
	}
}

// Contract: prepare accepts the published launcher only as the archive the
// desktop job's result composes, listed in a manifest of exactly the release's
// assets whose ZIP digest the declaration pins, and with the release's build
// provenance, which it checks last.
func TestPrepareDesktopPackslip(t *testing.T) {
	launcher, zip := desktopLauncherArchiveName(releaseDesktopTag), desktopZipName(releaseDesktopTag)
	for _, tc := range []struct {
		name     string
		tag      string
		manifest func(map[string]string)
		edit     bool
		attest   error
		want     string
	}{
		{name: "accepted"},
		{name: "ZIP digest", manifest: func(m map[string]string) { m[zip] = strings.Repeat("d", 64) }, want: "not the one the launcher's declaration pins"},
		{name: "unlisted ZIP", manifest: func(m map[string]string) { delete(m, zip) }, want: "unexpected checksum manifest set"},
		{name: "another entry", manifest: func(m map[string]string) { m["notes.txt"] = strings.Repeat("f", 64) }, want: "unexpected checksum manifest set"},
		{name: "launcher digest", manifest: func(m map[string]string) { m[launcher] = strings.Repeat("d", 64) }, want: "checksum mismatch"},
		{name: "edited launcher", edit: true, want: "differs from the launcher archive"},
		{name: "provenance", attest: errors.New("no provenance"), want: "no provenance"},
		{name: "other tag", tag: "v0.27.1", want: "the launcher result is for v0.27.0, not v0.27.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staging, receipt := releaseLauncher(t)
			archive, err := os.ReadFile(filepath.Join(staging, launcher))
			if err != nil {
				t.Fatal(err)
			}
			if tc.edit {
				archive[len(archive)-1] ^= 1
			}
			tag := tc.tag
			if tag == "" {
				tag = releaseDesktopTag
			}
			dir := filepath.Join(t.TempDir(), "desktop-published")
			attested := 0
			run := func(name string, args, env []string, cwd string) (string, error) {
				if name != "gh" || env != nil || cwd != "repo" {
					t.Fatalf("unexpected command %s %v", name, args)
				}
				if args[0] == "attestation" {
					want := []string{"attestation", "verify", filepath.Join(dir, launcher), "--repo", repository, "--source-digest", signCommit, "--source-ref", "refs/tags/" + releaseDesktopTag, "--signer-workflow", repository + "/.github/workflows/release.yml"}
					if !reflect.DeepEqual(args, want) {
						t.Fatalf("source pin changed: %v", args)
					}
					attested++
					return "", tc.attest
				}
				want := []string{"release", "download", tag, "--repo", repository, "--dir", dir, "--pattern", "checksums.txt", "--pattern", desktopLauncherArchiveName(tag)}
				if !reflect.DeepEqual(args, want) {
					t.Fatalf("download argv %v, want %v", args, want)
				}
				desktopWrite(t, filepath.Join(dir, launcher), archive, 0o644)
				entries := releaseManifest(releaseDesktopTag, sha256Hex(archive))
				if tc.manifest != nil {
					tc.manifest(entries)
				}
				writeManifest(t, dir, entries)
				return "", nil
			}
			err = prepareDesktopPackslip(tag, signCommit, dir, receipt, "repo", run)
			if tc.want == "" {
				if err != nil || attested != 1 {
					t.Fatalf("accepted launcher refused: %v (attestations %d)", err, attested)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if tc.attest == nil && attested != 0 {
				t.Fatal("provenance checked before the launcher and manifest were accepted")
			}
		})
	}
}

// Contract: prepare needs an empty staging directory.
func TestPrepareDesktopPackslipNeedsEmptyDirectory(t *testing.T) {
	_, receipt := releaseLauncher(t)
	dir := t.TempDir()
	desktopWrite(t, filepath.Join(dir, "left"), []byte("x"), 0o600)
	err := prepareDesktopPackslip(releaseDesktopTag, signCommit, dir, receipt, "repo", func(name string, args, env []string, cwd string) (string, error) {
		t.Fatalf("ran %s %v", name, args)
		return "", nil
	})
	if err == nil || !strings.Contains(err.Error(), "must be empty") {
		t.Fatalf("got %v", err)
	}
}

// Contract: publish verifies the Action's bundle over the accepted launcher
// with the release's exact identity, uploads only packslip.desktop.sigstore.json
// and never replaces one; a published bundle that verifies is success.
func TestPublishDesktopPackslip(t *testing.T) {
	launcher := desktopLauncherArchiveName(releaseDesktopTag)
	for _, scenario := range []string{"fresh", "matching", "conflict", "wrong name"} {
		t.Run(scenario, func(t *testing.T) {
			staging, receipt := releaseLauncher(t)
			archive, err := os.ReadFile(filepath.Join(staging, launcher))
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "desktop-published")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			desktopWrite(t, filepath.Join(dir, launcher), archive, 0o644)
			writeManifest(t, dir, releaseManifest(releaseDesktopTag, sha256Hex(archive)))
			spec := desktopLauncherSpec(releaseDesktopTag, signCommit)
			raw, err := json.Marshal(releaseStatement(t, spec, dir))
			if err != nil {
				t.Fatal(err)
			}
			bundle := filepath.Join(t.TempDir(), desktopLauncherBundle)
			if scenario == "wrong name" {
				bundle = filepath.Join(t.TempDir(), packslipAsset)
			}
			desktopWrite(t, bundle, []byte("{}"), 0o600)
			exists := scenario == "matching" || scenario == "conflict"
			uploads := 0
			run := func(name string, args, env []string, cwd string) (string, error) {
				switch {
				case name == "packslip" && args[0] == "verify":
					want := []string{"verify", args[1], "--identity", packslipIdentity(releaseDesktopTag), "--issuer", "https://token.actions.githubusercontent.com", "--artifact", filepath.Join(dir, launcher)}
					if !reflect.DeepEqual(args, want) {
						t.Fatalf("signature pin changed: %v", args)
					}
					return "", nil
				case name == "packslip" && args[0] == "show":
					if scenario == "conflict" && args[2] != bundle {
						return strings.Replace(string(raw), `"version":"0.27.0"`, `"version":"0.26.0"`, 1), nil
					}
					return string(raw), nil
				case name == "gh" && args[0] == "attestation":
					return "", nil
				case name == "gh" && args[1] == "view":
					if exists {
						return `{"assets":[{"name":"packslip.sigstore.json"},{"name":"packslip.desktop.sigstore.json"}]}`, nil
					}
					return `{"assets":[{"name":"packslip.sigstore.json"}]}`, nil
				case name == "gh" && args[1] == "download":
					if !exists || args[len(args)-1] != desktopLauncherBundle {
						t.Fatalf("wrong existing asset selected: %v", args)
					}
					return "", nil
				case name == "gh" && args[1] == "upload":
					if want := []string{"release", "upload", releaseDesktopTag, bundle, "--repo", repository}; !reflect.DeepEqual(args, want) {
						t.Fatalf("unsafe upload: %v", args)
					}
					uploads++
					exists = true
					return "", nil
				}
				t.Fatalf("unexpected command %s %v", name, args)
				return "", nil
			}
			err = publishDesktopPackslip(releaseDesktopTag, signCommit, dir, receipt, bundle, "repo", run)
			switch scenario {
			case "fresh":
				if err != nil || uploads != 1 {
					t.Fatalf("fresh publish: %v, uploads %d", err, uploads)
				}
			case "matching":
				if err != nil || uploads != 0 {
					t.Fatalf("matching bundle: %v, uploads %d", err, uploads)
				}
			case "conflict":
				if err == nil || !strings.Contains(err.Error(), "existing packslip.desktop.sigstore.json conflicts") || uploads != 0 {
					t.Fatalf("conflict: %v, uploads %d", err, uploads)
				}
			case "wrong name":
				if err == nil || !strings.Contains(err.Error(), "must be named packslip.desktop.sigstore.json") || uploads != 0 {
					t.Fatalf("wrong name: %v, uploads %d", err, uploads)
				}
			}
		})
	}
}

// publishedDesktopFixture writes a release from releaseDesktopTag into dir:
// the CLI archives with cli as the darwin/arm64 kae, and returns the manifest
// digests of the archives and of the Desktop assets the stub download writes.
func publishedDesktopFixture(t *testing.T, dir string, cli []byte) (archives map[string]string, zip, launcher []byte) {
	t.Helper()
	names := fixtureArchives(t, dir, releaseDesktopTag, "", cli)
	archives = map[string]string{}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		archives[name] = sha256Hex(data)
	}
	zip = []byte("synthetic app ZIP, never extracted off macOS")
	declaration := []byte(desktopDeclaration(releaseDesktopTag, sha256Hex(zip), sha256Hex(cli)))
	launcher, err := desktopLauncherArchive(releaseDesktopTag, declaration, sha256Hex(declaration))
	if err != nil {
		t.Fatal(err)
	}
	return archives, zip, launcher
}

// Contract: release-verify accepts the Desktop assets only when the ZIP and
// launcher match the manifest and carry source provenance, the launcher is the
// one composed from the published ZIP and darwin/arm64 CLI, and its signature
// verifies as the Desktop project while a prefix identity is refused. Off
// Apple Silicon macOS it says that the ZIP pairing did not run.
func TestVerifyPublishedDesktop(t *testing.T) {
	zipName, launcherName := desktopZipName(releaseDesktopTag), desktopLauncherArchiveName(releaseDesktopTag)
	release := packslipIdentity(releaseDesktopTag)
	foreign := release[:len(release)-1]
	for _, tc := range []struct {
		name               string
		zip, launcher, cli bool // replace that published file or the CLI the launcher pins
		attest             string
		foreignAccepted    bool
		want               string
	}{
		{name: "accepted"},
		{name: "ZIP bytes", zip: true, want: "checksum mismatch: " + zipName},
		{name: "launcher bytes", launcher: true, want: "checksum mismatch: " + launcherName},
		{name: "launcher pins another CLI", cli: true, want: "is not the launcher composed from the published ZIP"},
		{name: "ZIP provenance", attest: zipName, want: "no provenance"},
		{name: "launcher provenance", attest: launcherName, want: "no provenance"},
		{name: "foreign signer accepted", foreignAccepted: true, want: "accepted a foreign signer identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cli := []byte("synthetic signed darwin kae")
			archives, zip, launcher := publishedDesktopFixture(t, dir, cli)
			if tc.cli {
				_, _, launcher = publishedDesktopFixture(t, t.TempDir(), []byte("another kae"))
			}
			extras := map[string]string{zipName: sha256Hex(zip), launcherName: sha256Hex(launcher)}
			if tc.zip {
				zip = append(zip, 'x')
			}
			if tc.launcher {
				launcher = append(launcher, 'x')
			}
			sub := filepath.Join(dir, "desktop")
			spec := desktopLauncherSpec(releaseDesktopTag, signCommit)
			attested := []string{}
			run := func(name string, args, env []string, cwd string) (string, error) {
				switch {
				case name == "gh" && args[1] == "download":
					want := []string{"release", "download", releaseDesktopTag, "--repo", repository, "--dir", sub, "--pattern", zipName, "--pattern", launcherName, "--pattern", desktopLauncherBundle}
					if !reflect.DeepEqual(args, want) {
						t.Fatalf("download argv %v", args)
					}
					desktopWrite(t, filepath.Join(sub, zipName), zip, 0o644)
					desktopWrite(t, filepath.Join(sub, launcherName), launcher, 0o644)
					desktopWrite(t, filepath.Join(sub, desktopLauncherBundle), []byte("{}"), 0o644)
					return "", nil
				case name == "gh" && args[0] == "attestation":
					attested = append(attested, filepath.Base(args[2]))
					if !slices.Contains(args, signCommit) || !slices.Contains(args, "refs/tags/"+releaseDesktopTag) {
						t.Fatalf("source pin changed: %v", args)
					}
					if filepath.Base(args[2]) == tc.attest {
						return "", errors.New("no provenance")
					}
					return "", nil
				case name == "packslip" && args[0] == "verify":
					if args[3] == foreign && !tc.foreignAccepted {
						return "", foreignRefusal(foreign)
					}
					return "", nil
				case name == "packslip" && args[0] == "show":
					raw, err := json.Marshal(releaseStatement(t, spec, sub))
					if err != nil {
						t.Fatal(err)
					}
					return string(raw), nil
				}
				t.Fatalf("unexpected command %s %v", name, args)
				return "", nil
			}
			got, err := verifyPublishedDesktop(context.Background(), releaseDesktopTag, signCommit, dir, archives, extras, "linux", "amd64", "repo", run)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(attested, []string{zipName, launcherName}) {
				t.Fatalf("attested %v", attested)
			}
			if got.cli != sha256Hex(cli) || got.zip[zipName] != extras[zipName] || got.launcher[launcherName] != extras[launcherName] ||
				!strings.HasSuffix(got.summary, "ZIP pairing not run: it needs Apple Silicon macOS") {
				t.Fatalf("result %+v", got)
			}
		})
	}
}

// Contract: the GoReleaser hook places the desktop job's signed CLI as the
// darwin/arm64 build only after the CLI, ZIP and launcher match the stage and
// launcher results for the release version, fails a release without those
// inputs, and leaves other targets and an input-less snapshot as built.
// Contract: GoReleaser publishes the two Desktop files the hook checked, in
// both the checksum manifest and the release, and runs the hook with the
// arguments it reads.
// Contract: the release workflow signs the launcher archive that
// --packslip-desktop-prepare accepted, as the Desktop project with the CLI's
// Action pin, and --packslip-desktop-publish checks what it signed.
// TestSignerCLISignsDesktopLauncher signs a launcher archive composed for
// releaseDesktopTag with a real Packslip CLI the way the release workflow's
// Desktop step does (its inputs read from release.yml, key signing in place of
// OIDC) and checks the statement against desktopLauncherSpec.
