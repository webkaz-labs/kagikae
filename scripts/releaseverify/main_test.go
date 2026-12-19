package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const testTag = "v0.20.3"

func fixture(t *testing.T, dir, defect string) []string {
	return fixtureForTag(t, dir, testTag, defect)
}

func fixtureForTag(t *testing.T, dir, tag, defect string) []string {
	t.Helper()
	return fixtureArchives(t, dir, tag, defect, nil)
}

// fixtureArchives writes the release archive set; a non-nil kae replaces the
// darwin/arm64 binary payload.
func fixtureArchives(t *testing.T, dir, tag, defect string, kae []byte) []string {
	t.Helper()
	names, _ := archivesFor(tag)
	var manifest strings.Builder
	for _, name := range names {
		path := filepath.Join(dir, name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		w := tar.NewWriter(z)
		members := []string{"kae", "LICENSE", "README.md"}
		if packslipRelease(tag) {
			members = append(members, "completions/kae.bash", "completions/kae.zsh", "completions/kae.fish")
		}
		if releaseFrom(tag, externLicenseFrom) {
			members = append(members, "internal/extern/LICENSE")
		}
		switch defect {
		case "extra":
			members = append(members, "extra")
		case "duplicate":
			members[2] = "kae"
		case "traversal":
			members[2] = "../README.md"
		case "missing-member":
			members = members[:2]
		}
		for _, member := range members {
			data := []byte("synthetic, never execute")
			if member == "kae" && kae != nil && name == archiveName(tag, "darwin", "arm64") {
				data = kae
			}
			h := &tar.Header{Name: member, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}
			if member == "kae" {
				switch defect {
				case "symlink":
					h.Typeflag = tar.TypeSymlink
					h.Size = 0
					h.Linkname = "LICENSE"
				case "hardlink":
					h.Typeflag = tar.TypeLink
					h.Size = 0
					h.Linkname = "LICENSE"
				case "directory":
					h.Typeflag = tar.TypeDir
					h.Size = 0
				}
			}
			if err := w.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			if h.Typeflag == tar.TypeReg {
				if _, err := w.Write(data); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		bytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&manifest, "%x  %s\n", sha256.Sum256(bytes), name)
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(manifest.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return names
}

func TestArchiveControls(t *testing.T) {
	for _, defect := range []string{"", "extra", "duplicate", "traversal", "missing-member", "symlink", "hardlink", "directory", "corrupt", "manifest-duplicate", "missing"} {
		t.Run(defect, func(t *testing.T) {
			dir := t.TempDir()
			names := fixture(t, dir, defect)
			switch defect {
			case "corrupt":
				if err := os.WriteFile(filepath.Join(dir, names[0]), []byte("bad"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
					t.Fatal(err)
				}
			case "manifest-duplicate":
				p := filepath.Join(dir, "checksums.txt")
				b, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, append(b, b...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := verifyArchives(dir, names)
			if (err != nil) != (defect != "") {
				t.Fatalf("defect=%s err=%v", defect, err)
			}
		})
	}
}

func TestVerificationStageOrder(t *testing.T) {
	t.Setenv("SMOKE_WHOLE_FILE", "1")
	t.Setenv("TMPDIR", t.TempDir())
	for _, failure := range []string{"", "attestation", "version", "installer"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			fixture(t, dir, "")
			attestations := 0
			names, _ := archivesFor(testTag)
			attested := map[string]string{}
			for _, name := range names {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				attested[name] = fmt.Sprintf("%x", sha256.Sum256(data))
			}
			downloaded := false
			executed := false
			installer := false
			run := func(name string, args, env []string, cwd string) (string, error) {
				if name == "gh" {
					if cwd != dir || env != nil {
						t.Fatal("gh execution context changed")
					}
					if args[0] == "attestation" {
						if !downloaded || attestations >= len(names) {
							t.Fatal("attestation without download or duplicate verification")
						}
						want := []string{"attestation", "verify", filepath.Join(dir, names[attestations]), "--repo", repository}
						if !reflect.DeepEqual(args, want) {
							t.Fatalf("attestation argv = %q; want %q", args, want)
						}
						attestations++
						if failure == "attestation" {
							return "", errors.New("proof failed")
						}
					} else {
						want := []string{"release", "download", testTag, "--repo", repository, "--dir", dir, "--pattern", "checksums.txt", "--pattern", "kae_*.tar.gz"}
						if downloaded || !reflect.DeepEqual(args, want) {
							t.Fatalf("download argv = %q; want %q", args, want)
						}
						downloaded = true
					}
					return "", nil
				}
				if name == "/bin/sh" {
					wantArgs := []string{"-eu", "-c", `. scripts/smoke-env.sh; "$1" version`, "sh", filepath.Join(dir, "kae")}
					wantEnv := []string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}
					if !reflect.DeepEqual(args, wantArgs) || !reflect.DeepEqual(env, wantEnv) || cwd != dir {
						t.Fatalf("native version must use canonical isolation: args=%q env=%q cwd=%q", args, env, cwd)
					}
					executed = true
					// The executed payload can rewrite staging; the receipt must not follow.
					fixtureArchives(t, dir, testTag, "", []byte("replaced after attestation"))
					if attestations != 4 {
						t.Fatal("binary executed before all attestations")
					}
					if failure == "version" {
						return "wrong", nil
					}
					return "kae " + testTag, nil
				}
				if name == "bash" {
					wholeModes := 0
					tempRoots := 0
					for _, entry := range env {
						if strings.HasPrefix(entry, "TMPDIR=") {
							tempRoots++
							if entry != "TMPDIR="+dir {
								t.Fatal("installer temp allocation escapes owned parent")
							}
						}
						if strings.HasPrefix(entry, "SMOKE_WHOLE_FILE=") {
							wholeModes++
							if entry != "SMOKE_WHOLE_FILE=0" {
								t.Fatal("installer inherited whole-file mode")
							}
						}
					}
					if tempRoots != 1 {
						t.Fatal("installer must own its temp root")
					}
					if wholeModes != 1 {
						t.Fatal("installer must force per-line verdicts")
					}
					installer = true
					if failure == "installer" {
						return "", errors.New("installer failed")
					}
					return "", nil
				}
				t.Fatalf("unexpected command %s", name)
				return "", nil
			}
			got, err := verify(testTag, dir, dir, "darwin", "arm64", run)
			if (err != nil) != (failure != "") {
				t.Fatalf("got %+v err %v", got, err)
			}
			if failure == "" && got.Status != "success" {
				t.Fatal(got)
			}
			want := attested
			if failure != "" {
				want = nil
			}
			if !reflect.DeepEqual(got.ArchiveSHA256, want) {
				t.Fatalf("archive digest receipt %v; want %v", got.ArchiveSHA256, want)
			}
			if failure == "attestation" {
				if executed || installer {
					t.Fatal("executed after failed attestation")
				}
				if _, err := os.Stat(filepath.Join(dir, "kae")); !os.IsNotExist(err) {
					t.Fatal("binary materialized before attestation")
				}
			}
			if failure == "version" && installer {
				t.Fatal("installer executed after version mismatch")
			}
		})
	}
}

func TestPreconditions(t *testing.T) {
	for _, tag := range []string{"latest", "v1.2", "v1.2.3/other", "v1.2.3;echo"} {
		if _, err := archivesFor(tag); err == nil {
			t.Fatalf("accepted %q", tag)
		}
	}
	called := false
	_, err := verify(testTag, t.TempDir(), t.TempDir(), "windows", "amd64", func(string, []string, []string, string) (string, error) { called = true; return "", nil })
	if err == nil || called {
		t.Fatal("unsupported platform did not stop before download")
	}
}

// TestArchiveEras pins each era's shipped set: tags before intelMacDropped keep
// the darwin/amd64 archive they were published with, later tags have none, and
// the signed spec and native-platform gate follow the same set.
func TestArchiveEras(t *testing.T) {
	set := func(version string, systems ...string) []string {
		names := []string{}
		for _, system := range systems {
			names = append(names, "kae_"+version+"_"+system+".tar.gz")
		}
		return names
	}
	for tag, want := range map[string][]string{
		"v0.20.3":  set("0.20.3", "darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"),
		"v0.21.0":  set("0.21.0", "darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"),
		"v0.23.0":  set("0.23.0", "darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"),
		"v0.23.12": set("0.23.12", "darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"),
		"v0.24.0":  set("0.24.0", "darwin_arm64", "linux_amd64", "linux_arm64"),
		"v1.0.0":   set("1.0.0", "darwin_arm64", "linux_amd64", "linux_arm64"),
	} {
		got, err := archivesFor(tag)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("archivesFor(%s) = %q, %v; want %q", tag, got, err, want)
		}
		if packslipRelease(tag) {
			spec := []string{}
			for _, a := range releaseSpec(tag, signedCommit).Artifacts {
				spec = append(spec, a.Name)
			}
			if !reflect.DeepEqual(spec, want) {
				t.Fatalf("releaseSpec(%s) artifacts = %q; want %q", tag, spec, want)
			}
		}
		called := false
		_, err = verify(tag, t.TempDir(), t.TempDir(), "darwin", "amd64", func(string, []string, []string, string) (string, error) {
			called = true
			return "", errors.New("stop after the platform gate")
		})
		if shipped := len(want) == 4; called != shipped || err == nil {
			t.Fatalf("%s on darwin/amd64: reached commands = %v, want %v (err %v)", tag, called, shipped, err)
		}
	}
}

func TestCurlFixtureRejectsUnknownURL(t *testing.T) {
	dir := t.TempDir()
	native := "archive.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, native), []byte("verified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installerSmoke(dir, dir, testTag, native, func(string, []string, []string, string) (string, error) { return "", nil }); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "download")
	args := []string{"--fail", "--location", "--silent", "--show-error", "--output", output, "https://github.com/" + repository + "/releases/download/" + testTag + "/" + native}
	if _, err := command(filepath.Join(dir, "curl"), args, nil, dir); err != nil {
		t.Fatal(err)
	}
	args[6] = "https://example.com/unknown"
	if _, err := command(filepath.Join(dir, "curl"), args, nil, dir); err == nil {
		t.Fatal("unknown URL accepted")
	}
	b, err := os.ReadFile(output)
	if err != nil || string(b) != "verified" {
		t.Fatalf("download changed: %q %v", b, err)
	}
}

// Each release's archive holds the members it was published with: the
// completions from v0.21.0 and the extern license after v0.25.0.
func TestArchiveMembersFollowTheRelease(t *testing.T) {
	base := []string{"kae", "LICENSE", "README.md"}
	completions := []string{"completions/kae.bash", "completions/kae.zsh", "completions/kae.fish"}
	for tag, want := range map[string][]string{
		"v0.20.3": base,
		"v0.25.0": append(slices.Clone(base), completions...),
		"v0.25.1": append(append(slices.Clone(base), completions...), "internal/extern/LICENSE"),
		"v1.0.0":  append(append(slices.Clone(base), completions...), "internal/extern/LICENSE"),
	} {
		if got := archiveMembers(tag); !slices.Equal(got, want) {
			t.Errorf("archiveMembers(%s) = %q, want %q", tag, got, want)
		}
	}
}

// --archive-members prints archiveMembers one per line, and refuses anything
// but one explicit tag.
func TestPrintArchiveMembers(t *testing.T) {
	var out, errOut strings.Builder
	if code := printArchiveMembers(&out, &errOut, []string{"v0.25.1"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if want := strings.Join(archiveMembers("v0.25.1"), "\n") + "\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
	for _, args := range [][]string{nil, {"0.25.1"}, {"v0.25.1", "extra"}} {
		if code := printArchiveMembers(io.Discard, io.Discard, args); code != 64 {
			t.Errorf("args %q: exit %d, want 64", args, code)
		}
	}
}
