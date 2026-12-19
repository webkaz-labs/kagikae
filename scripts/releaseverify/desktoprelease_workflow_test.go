package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Contract: the GoReleaser hook places the desktop job's signed CLI as the
// darwin/arm64 build only after the CLI, ZIP and launcher match the stage and
// launcher results for the release version, fails a release without those
// inputs, and leaves other targets and an input-less snapshot as built.
func TestReleaseDesktopCLIHook(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash required")
	}
	version := releaseDesktopTag[1:]
	zipName, launcherName := desktopZipName(releaseDesktopTag), desktopLauncherArchiveName(releaseDesktopTag)
	cli, zip, launcher := []byte("signed darwin kae"), []byte("app zip"), []byte("launcher archive")
	stage := result{Status: resultSuccess, Tag: releaseDesktopTag, Desktop: desktopStagedPrefix + " x", DesktopZipSHA256: map[string]string{zipName: sha256Hex(zip)}, DesktopCLISHA256: sha256Hex(cli)}
	launched := stage
	launched.Desktop = desktopLaunchedPrefix + " x"
	launched.DesktopLauncherSHA256 = map[string]string{launcherName: sha256Hex(launcher)}
	for _, tc := range []struct {
		name, os, snapshot, version string
		unset                       bool
		change                      func(dir string)
		want                        string // "" places the CLI; "kept" leaves the build
	}{
		{name: "release"},
		{name: "snapshot with inputs", snapshot: "true"},
		{name: "linux target", os: "linux", want: "kept"},
		{name: "snapshot without inputs", snapshot: "true", unset: true, want: "kept"},
		{name: "release without inputs", unset: true, want: "KAE_DESKTOP_RELEASE must name"},
		{name: "other version", version: "0.27.1", want: "kagikae-0.27.1.zip is missing"},
		{name: "edited CLI", change: func(dir string) { desktopWrite(t, filepath.Join(dir, "kae"), []byte("other"), 0o644) }, want: "kae is not the CLI the app bundles"},
		{name: "edited ZIP", change: func(dir string) { desktopWrite(t, filepath.Join(dir, zipName), []byte("other"), 0o644) }, want: zipName + " is not the staged ZIP"},
		{name: "edited launcher", change: func(dir string) { desktopWrite(t, filepath.Join(dir, launcherName), []byte("other"), 0o644) }, want: launcherName + " is not the staged launcher"},
		{name: "launcher result names another CLI", change: func(dir string) {
			other := launched
			other.DesktopCLISHA256 = strings.Repeat("c", 64)
			desktopWrite(t, filepath.Join(dir, "launcher.json"), marshalResult(t, other), 0o644)
		}, want: "name different CLIs"},
		{name: "failed stage result", change: func(dir string) {
			failed := stage
			failed.Status = "failed"
			desktopWrite(t, filepath.Join(dir, "stage.json"), marshalResult(t, failed), 0o644)
		}, want: "stage.json is not a successful result"},
		{name: "linked CLI", change: func(dir string) {
			if err := os.Remove(filepath.Join(dir, "kae")); err != nil {
				t.Fatal(err)
			}
			desktopWrite(t, filepath.Join(dir, "real-kae"), cli, 0o644)
			if err := os.Symlink("real-kae", filepath.Join(dir, "kae")); err != nil {
				t.Fatal(err)
			}
		}, want: "kae is missing or not a regular file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, data := range map[string][]byte{"kae": cli, zipName: zip, launcherName: launcher, "stage.json": marshalResult(t, stage), "launcher.json": marshalResult(t, launched)} {
				desktopWrite(t, filepath.Join(dir, name), data, 0o644) // an artifact download drops modes
			}
			if tc.change != nil {
				tc.change(dir)
			}
			target := filepath.Join(t.TempDir(), "kae")
			built := []byte("goreleaser build")
			desktopWrite(t, target, built, 0o755)
			goos, snapshot, v := tc.os, tc.snapshot, tc.version
			if goos == "" {
				goos = "darwin"
			}
			if snapshot == "" {
				snapshot = "false"
			}
			if v == "" {
				v = version
			}
			cmd := exec.Command("bash", "../../scripts/release-desktop-cli.sh", goos, "arm64", target, snapshot, v)
			cmd.Env = append(os.Environ(), "KAE_DESKTOP_RELEASE="+dir)
			if tc.unset {
				cmd.Env = append(os.Environ(), "KAE_DESKTOP_RELEASE=")
			}
			out, err := cmd.CombinedOutput()
			got, readErr := os.ReadFile(target)
			if readErr != nil {
				t.Fatal(readErr)
			}
			info, statErr := os.Stat(target)
			if statErr != nil {
				t.Fatal(statErr)
			}
			switch tc.want {
			case "":
				if err != nil || string(got) != string(cli) || info.Mode().Perm() != 0o755 {
					t.Fatalf("CLI not placed: %v %s; target %q mode %v", err, out, got, info.Mode())
				}
			case "kept":
				if err != nil || string(got) != string(built) {
					t.Fatalf("build not kept: %v %s; target %q", err, out, got)
				}
			default:
				if err == nil || !strings.Contains(string(out), tc.want) || string(got) != string(built) {
					t.Fatalf("got %v %s, want refusal %q with the build kept", err, out, tc.want)
				}
			}
		})
	}
}

// Contract: GoReleaser publishes the two Desktop files the hook checked, in
// both the checksum manifest and the release, and runs the hook with the
// arguments it reads.
func TestGoReleaserPublishesDesktopFiles(t *testing.T) {
	data, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config := string(data)
	const hook = "- cmd: bash scripts/release-desktop-cli.sh {{ .Os }} {{ .Arch }} {{ .Path }} {{ .IsSnapshot }} {{ .Version }}\n"
	if strings.Count(config, hook) != 1 {
		t.Fatalf("the build hook line %q is not in .goreleaser.yaml once", hook)
	}
	for _, name := range []string{desktopZipName("v{{ .Version }}"), desktopLauncherArchiveName("v{{ .Version }}")} {
		glob := `- glob: '{{ if isEnvSet "KAE_DESKTOP_RELEASE" }}{{ .Env.KAE_DESKTOP_RELEASE }}/` + name + "{{ end }}'\n"
		if got := strings.Count(config, glob); got != 2 {
			t.Fatalf("%s is an extra file %d times, want checksum and release", name, got)
		}
	}
}

// Contract: the release workflow signs the launcher archive that
// --packslip-desktop-prepare accepted, as the Desktop project with the CLI's
// Action pin, and --packslip-desktop-publish checks what it signed.
func TestReleaseWorkflowSignsDesktopLauncher(t *testing.T) {
	steps, runs := readReleaseSteps(t)
	cli := projectStep(t, steps, "github.com/"+repository)
	step := projectStep(t, steps, desktopLauncherProject)
	const staging, receipt = "$RUNNER_TEMP/desktop-published", "$RUNNER_TEMP/desktop-release/launcher.json"
	prepare := `go run ./scripts/releaseverify --packslip-desktop-prepare "$RELEASE_TAG" "$RELEASE_COMMIT" "` + staging + `" "` + receipt + `"`
	publish := `go run ./scripts/releaseverify --packslip-desktop-publish "$RELEASE_TAG" "$RELEASE_COMMIT" "` + staging + `" "` + receipt + `" "$BUNDLE"`
	lineOf := func(want string) int {
		i := slices.IndexFunc(runs, func(run workflowRun) bool { return run.text == want })
		if i < 0 {
			t.Fatalf("release workflow does not run %s", want)
		}
		return runs[i].line
	}
	if p, q := lineOf(prepare), lineOf(publish); p >= step.line || step.line >= q {
		t.Fatalf("step order: prepare line %d, Packslip line %d, publish line %d", p+1, step.line+1, q+1)
	}
	keys := make([]string, 0, len(step.with))
	for k := range step.with {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"artifacts", "attest", "bin", "out", "project", "upload"}; !slices.Equal(keys, want) {
		t.Fatalf("Desktop Packslip inputs %v, want exactly %v", keys, want)
	}
	if step.with["attest"] != "link" || step.with["upload"] != "false" || step.with["bin"] != desktopLauncherBin {
		t.Fatalf("Desktop Packslip step: %v", step.with)
	}
	if step.uses != cli.uses || step.comment != cli.comment {
		t.Fatalf("Desktop signer %s # %s differs from the CLI signer %s # %s", step.uses, step.comment, cli.uses, cli.comment)
	}
	glob, ok := strings.CutPrefix(step.with["artifacts"], runnerTemp+"/desktop-published/")
	if !ok || strings.ContainsAny(glob, "/ ") {
		t.Fatalf("artifacts input %q is not one glob in the staging directory", step.with["artifacts"])
	}
	for _, name := range append(manifestExtras(releaseDesktopTag), "checksums.txt") {
		matched, err := filepath.Match(glob, name)
		if err != nil || matched != (name == desktopLauncherArchiveName(releaseDesktopTag)) {
			t.Fatalf("artifacts glob %q on %s: matched=%v err=%v", glob, name, matched, err)
		}
	}
}

// TestSignerCLISignsDesktopLauncher signs a launcher archive composed for
// releaseDesktopTag with a real Packslip CLI the way the release workflow's
// Desktop step does (its inputs read from release.yml, key signing in place of
// OIDC) and checks the statement against desktopLauncherSpec.
func TestSignerCLISignsDesktopLauncher(t *testing.T) {
	packslip := os.Getenv("PACKSLIP_BIN")
	if packslip == "" {
		t.Skip("PACKSLIP_BIN required for real signing acceptance")
	}
	steps, _ := readReleaseSteps(t)
	step := projectStep(t, steps, desktopLauncherProject)
	staging, receipt := releaseLauncher(t)
	spec, archive, err := desktopLauncherSigningSpec(receipt, staging, signCommit)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	resolve := func(v string) string { return strings.ReplaceAll(v, runnerTemp, root) }
	dir := resolve(runnerTemp + "/desktop-published")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := spec.Artifacts[0].Name
	desktopWrite(t, filepath.Join(dir, name), archive, 0o644)
	key := filepath.Join(root, "fixture.key")
	if out, err := exec.Command(packslip, "keygen", "--out", key).CombinedOutput(); err != nil {
		t.Fatalf("keygen: %v %s", err, out)
	}
	tag := releaseDesktopTag
	base := "https://github.com/" + repository
	out := filepath.Join(root, "out")
	args := []string{
		"create", "--project", step.with["project"], "--version", tag[1:], "--out", out,
		"--url-base", base + "/releases/download/" + tag, "--notes-url", base + "/releases/tag/" + tag, "--source-repo", base, "--tag", tag, "--commit", signCommit,
	}
	for _, b := range strings.Fields(step.with["bin"]) {
		args = append(args, "--bin", b)
	}
	files, err := filepath.Glob(resolve(step.with["artifacts"]))
	if err != nil || len(files) != 1 {
		t.Fatalf("artifacts glob: %v %v", files, err)
	}
	args = append(args, "--provenance", name+"=https://api.github.com/repos/"+repository+"/attestations/sha256:"+sha256Hex(archive), "--key", key, "--no-log")
	if out, err := exec.Command(packslip, append(args, files...)...).CombinedOutput(); err != nil {
		t.Fatalf("create: %v %s", err, out)
	}
	// The Action names a monorepo tool's bundle after its subpath.
	raw, err := exec.Command(packslip, "show", "--raw", filepath.Join(out, desktopLauncherBundle)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.ValidateStatement(raw, dir); err != nil {
		t.Fatalf("Desktop launcher statement refused: %v", err)
	}
	if err := releaseSpec(tag, signCommit).ValidateStatement(raw, dir); err == nil {
		t.Fatal("the CLI spec accepted the Desktop statement")
	}
}
