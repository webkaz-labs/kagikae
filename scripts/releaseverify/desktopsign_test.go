package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/tools/devtools/distribution"
)

const signCommit = "cccccccccccccccccccccccccccccccccccccccc"

// launchedStaging runs --desktop-launcher on the fixture declaration and
// returns the staging directory and the saved launcher result, after change.
func launchedStaging(t *testing.T, change func(map[string]any)) (string, string) {
	t.Helper()
	staging, receipt := declaredStaging(t, nil)
	got, code := desktopLauncherJob(context.Background(), []string{receipt, staging})
	if code != 0 {
		t.Fatalf("launcher refused: %+v", got)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		var r map[string]any
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		change(r)
		if data, err = json.Marshal(r); err != nil {
			t.Fatal(err)
		}
	}
	return staging, writeReceipt(t, data)
}

// releaseStatement renders the in-toto statement a Packslip release/v1
// signature carries for spec, with the archives read from dir.
func releaseStatement(t *testing.T, spec distribution.Spec, dir string) map[string]any {
	t.Helper()
	base := "https://github.com/" + spec.Repository
	var subjects, artifacts []any
	for _, a := range spec.Artifacts {
		data, err := os.ReadFile(filepath.Join(dir, a.Name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		subjects = append(subjects, map[string]any{"name": a.Name, "digest": map[string]any{"sha256": digest}})
		artifact := map[string]any{
			"name": a.Name, "os": a.OS, "arch": a.Arch, "size": len(data), "format": "tar.gz", "bin": []any{a.Binary},
			"url":        base + "/releases/download/" + spec.Tag + "/" + a.Name,
			"provenance": []any{"https://api.github.com/repos/" + spec.Repository + "/attestations/sha256:" + digest},
		}
		if a.Libc != "" {
			artifact["libc"] = a.Libc
		}
		artifacts = append(artifacts, artifact)
	}
	resources := []any{}
	for _, r := range spec.Resources {
		resources = append(resources, r)
	}
	return map[string]any{
		"_type": "https://in-toto.io/Statement/v1", "predicateType": "https://packslip.dev/release/v1", "subject": subjects,
		"predicate": map[string]any{
			"project": spec.Project, "version": spec.Version, "artifacts": artifacts, "resources": resources,
			"source": map[string]any{"repo": base, "commit": spec.Commit, "tag": spec.Tag},
		},
	}
}

// Contract: the preflight turns a launcher result and its staged archive into
// the spec of the separate Desktop Packslip project, and the CLI spec is
// unchanged.
func TestDesktopLauncherSigningSpecFromLauncherResult(t *testing.T) {
	staging, receipt := launchedStaging(t, nil)
	spec, err := desktopLauncherSigningSpec(receipt, staging, signCommit)
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	cli := releaseSpec("v0.25.0", signCommit)
	if spec.Project != "github.com/webkaz-labs/kagikae/desktop" || spec.Version != "0.25.0" || spec.Identity != cli.Identity || spec.Issuer != cli.Issuer ||
		len(spec.Artifacts) != 1 || len(spec.Resources) != 0 {
		t.Fatalf("spec: %+v", spec)
	}
	a := spec.Artifacts[0]
	if a.Name != declarationLauncher || a.OS != "darwin" || a.Arch != "aarch64" || a.Libc != "" || a.Binary != "kagikae-desktop-install" ||
		strings.Join(a.Members, ",") != "kagikae-desktop-install,"+declarationName {
		t.Fatalf("artifact: %+v", a)
	}
	// The verified archive reader accepts exactly the staged members.
	if _, err := distribution.ReadArchive(filepath.Join(staging, a.Name), a.MemberSet(), a.Binary); err != nil {
		t.Fatal(err)
	}
	if cli.Project != "github.com/"+repository || len(cli.Resources) != 3 || len(cli.Artifacts) < 2 {
		t.Fatalf("CLI spec changed: %+v", cli)
	}
}

// Contract: the preflight refuses another mode's result, a changed launcher
// digest or declaration digest, an edited or missing archive and a short
// commit.
func TestDesktopLauncherSigningSpecRefusesForeignInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		// alter changes the staging directory and may rewrite the result.
		alter  func(t *testing.T, staging, receipt string)
		commit string
		want   string
	}{
		{name: "declaration result", change: func(r map[string]any) {
			delete(r, "desktop_launcher_sha256")
			r["desktop"] = desktopDeclaredPrefix + " x"
		}, want: "not a Desktop launcher result"},
		{name: "launcher digest", change: func(r map[string]any) {
			r["desktop_launcher_sha256"] = map[string]any{declarationLauncher: strings.Repeat("a", 64)}
		}, want: "differs from the launcher archive"},
		{name: "other archive name", change: func(r map[string]any) {
			r["desktop_launcher_sha256"] = map[string]any{"kagikae-desktop_0.25.1_darwin_arm64.tar.gz": strings.Repeat("a", 64)}
		}, want: "expected only the " + declarationLauncher},
		{name: "declaration digest", change: func(r map[string]any) {
			r["desktop_declaration_sha256"] = map[string]any{declarationName: strings.Repeat("b", 64)}
		}, want: "not that of the declaration"},
		{name: "edited archive", alter: func(t *testing.T, staging, _ string) {
			path := filepath.Join(staging, declarationLauncher)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)-1] ^= 1
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}, want: "differs from the launcher archive"},
		{name: "edited archive and digest", alter: func(t *testing.T, staging, receipt string) {
			path := filepath.Join(staging, declarationLauncher)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)-1] ^= 1
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(receipt)
			if err != nil {
				t.Fatal(err)
			}
			var r map[string]any
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(data)
			r["desktop_launcher_sha256"] = map[string]any{declarationLauncher: hex.EncodeToString(sum[:])}
			if raw, err = json.Marshal(r); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(receipt, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "differs from the launcher archive"},
		{name: "missing archive", alter: func(t *testing.T, staging, _ string) {
			if err := os.Remove(filepath.Join(staging, declarationLauncher)); err != nil {
				t.Fatal(err)
			}
		}, want: "launcher archive:"},
		{name: "short commit", commit: "cccc", want: "full source commit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staging, receipt := launchedStaging(t, tc.change)
			if tc.alter != nil {
				tc.alter(t, staging, receipt)
			}
			commit := tc.commit
			if commit == "" {
				commit = signCommit
			}
			_, err := desktopLauncherSigningSpec(receipt, staging, commit)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// Contract: the Desktop spec accepts only a statement naming its project,
// version, archive digest, size, bin and no resources, and the CLI spec
// refuses the Desktop statement.
func TestDesktopLauncherStatementIsStrict(t *testing.T) {
	staging, receipt := launchedStaging(t, nil)
	spec, err := desktopLauncherSigningSpec(receipt, staging, signCommit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(statement map[string]any) error {
		raw, err := json.Marshal(statement)
		if err != nil {
			t.Fatal(err)
		}
		return spec.ValidateStatement(raw, staging)
	}
	if err := check(releaseStatement(t, spec, staging)); err != nil {
		t.Fatalf("matching statement refused: %v", err)
	}
	artifact := func(s map[string]any) map[string]any {
		return s["predicate"].(map[string]any)["artifacts"].([]any)[0].(map[string]any)
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   string
	}{
		{"CLI project", func(s map[string]any) { s["predicate"].(map[string]any)["project"] = "github.com/" + repository }, "project/version/source"},
		{"version", func(s map[string]any) { s["predicate"].(map[string]any)["version"] = "0.25.1" }, "project/version/source"},
		{"tag", func(s map[string]any) {
			s["predicate"].(map[string]any)["source"].(map[string]any)["tag"] = "v0.25.1"
		}, "project/version/source"},
		{"digest", func(s map[string]any) {
			s["subject"].([]any)[0].(map[string]any)["digest"] = map[string]any{"sha256": strings.Repeat("d", 64)}
		}, "subject digest"},
		{"CLI bin", func(s map[string]any) { artifact(s)["bin"] = []any{"kae"} }, "mismatch: bin"},
		{"second bin", func(s map[string]any) { artifact(s)["bin"] = []any{"kagikae-desktop-install", "kae"} }, "mismatch: bin"},
		{"size", func(s map[string]any) { artifact(s)["size"] = 1 }, "mismatch: size"},
		{"libc", func(s map[string]any) { artifact(s)["libc"] = "gnu" }, "unexpected packslip artifact field: libc"},
		{"completion resource", func(s map[string]any) {
			s["predicate"].(map[string]any)["resources"] = []any{map[string]any{"kind": "completion", "shell": "zsh", "archive": "completions/kae.zsh"}}
		}, "resource set mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			statement := releaseStatement(t, spec, staging)
			tc.change(statement)
			if err := check(statement); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	// The CLI spec refuses the Desktop statement at its project.
	raw, err := json.Marshal(releaseStatement(t, spec, staging))
	if err != nil {
		t.Fatal(err)
	}
	if err := releaseSpec(spec.Tag, spec.Commit).ValidateStatement(raw, staging); err == nil || !strings.Contains(err.Error(), "project/version/source") {
		t.Fatalf("the CLI spec on the Desktop statement: %v", err)
	}
}

// Contract: verifying the Desktop signature asks Packslip for the release's
// exact identity and issuer over the staged launcher archive only.
func TestDesktopLauncherVerifyArgv(t *testing.T) {
	staging, receipt := launchedStaging(t, nil)
	spec, err := desktopLauncherSigningSpec(receipt, staging, signCommit)
	if err != nil {
		t.Fatal(err)
	}
	statement, err := json.Marshal(releaseStatement(t, spec, staging))
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(staging, "packslip.desktop.sigstore.json")
	var calls []string
	err = spec.VerifyPackslip(bundle, staging, staging, func(name string, args, _ []string, _ string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(args) > 0 && args[0] == "show" {
			return string(statement), nil
		}
		return "", nil
	})
	want := []string{
		"packslip verify " + bundle + " --identity https://github.com/" + repository + "/.github/workflows/release.yml@refs/tags/v0.25.0" +
			" --issuer https://token.actions.githubusercontent.com --artifact " + filepath.Join(staging, declarationLauncher),
		"packslip show --raw " + bundle,
	}
	if err != nil || strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("err %v, calls:\n%s", err, strings.Join(calls, "\n"))
	}
}
