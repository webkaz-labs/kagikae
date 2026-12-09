package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const declarationLauncher = "kagikae-desktop_0.25.0_darwin_arm64.tar.gz"

type launcherEntry struct {
	name string
	mode int64
	data []byte
}

// declaredStaging runs --desktop-declaration on the fixture stage result and
// returns the staging directory and the path of its saved JSON result.
func declaredStaging(t *testing.T, change func(map[string]any)) (string, string) {
	t.Helper()
	staging := desktopStaging(t)
	got, code := desktopDeclarationJob(context.Background(), []string{writeReceipt(t, receiptJSON(t, nil)), staging})
	if code != 0 {
		t.Fatalf("declaration refused: %+v", got)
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

func launcherEntries(t *testing.T, path string) []launcherEntry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(z)
	var entries []launcherEntry
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil || h.Typeflag != tar.TypeReg {
			t.Fatalf("entry %s: type %c, %v", h.Name, h.Typeflag, err)
		}
		entries = append(entries, launcherEntry{h.Name, h.Mode, body})
	}
}

// Contract: a declaration result and the declaration it names yield one
// archive holding the launcher, which pins that declaration's SHA-256, beside
// the declaration's exact bytes. The same inputs give the same archive.
func TestDesktopLauncherFromDeclarationResult(t *testing.T) {
	var archives [][]byte
	for range 2 {
		staging, receipt := declaredStaging(t, nil)
		got, code := desktopLauncherJob(context.Background(), []string{receipt, staging})
		if code != 0 || got.Status != "success" {
			t.Fatalf("refused: %+v", got)
		}
		declaration, err := os.ReadFile(filepath.Join(staging, declarationName))
		if err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(staging, declarationLauncher)
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		if got.DesktopLauncherSHA256[declarationLauncher] != desktopDigest(data) || got.DesktopDeclarationSHA256[declarationName] != desktopDigest(declaration) ||
			got.DesktopCLISHA256 != declarationCLISHA || !strings.Contains(got.Desktop, "github.com/webkaz-labs/kagikae/desktop") {
			t.Fatalf("result: %+v", got)
		}
		entries := launcherEntries(t, archive)
		if len(entries) != 2 || entries[0].name != "kagikae-desktop-install" || entries[0].mode != 0o755 ||
			entries[1].name != declarationName || entries[1].mode != 0o644 || !bytes.Equal(entries[1].data, declaration) {
			t.Fatalf("archive entries: %+v", entries)
		}
		if !strings.Contains(string(entries[0].data), "\""+desktopDigest(declaration)+"\"") {
			t.Fatalf("launcher does not pin the declaration digest:\n%s", entries[0].data)
		}
		if names := desktopStagingNames(t, staging); len(names) != 2 {
			t.Fatalf("staging holds %v", names)
		}
		archives = append(archives, data)
	}
	if !bytes.Equal(archives[0], archives[1]) {
		t.Fatal("the same inputs gave different archives")
	}
}

// Contract: a result of another mode or with a wrong declaration digest, and
// a declaration that is missing, a link or not the one the result describes,
// publish nothing; an occupied archive name is kept.
func TestDesktopLauncherRefusesForeignInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		// alter changes the staging directory after the declaration run.
		alter func(t *testing.T, staging string)
		want  string
	}{
		{name: "stage result", change: func(r map[string]any) {
			delete(r, "desktop_declaration_sha256")
			r["desktop"] = "staged ZIP extracted and paired; consistency only"
		}, want: "not a Desktop declaration result"},
		{name: "unknown member", change: func(r map[string]any) { r["desktop_launcher_sha256"] = map[string]string{} }, want: `unknown object member name "desktop_launcher_sha256"`},
		{name: "no declaration digest", change: func(r map[string]any) { delete(r, "desktop_declaration_sha256") }, want: "expected only the " + declarationName},
		{name: "declaration of another version", change: func(r map[string]any) {
			r["desktop_declaration_sha256"] = map[string]string{"kagikae-desktop-0.24.0.toml": declarationCLISHA}
		}, want: "expected only the " + declarationName},
		{name: "uppercase declaration digest", change: func(r map[string]any) {
			r["desktop_declaration_sha256"] = map[string]string{declarationName: strings.Repeat("D", 64)}
		}, want: "64 lowercase hex"},
		{name: "declaration digest of other bytes", change: func(r map[string]any) {
			r["desktop_declaration_sha256"] = map[string]string{declarationName: strings.Repeat("d", 64)}
		}, want: "differs from the declaration the result describes"},
		{name: "ZIP digest changed after composing", change: func(r map[string]any) {
			r["desktop_zip_sha256"] = map[string]string{desktopStagedZip: strings.Repeat("e", 64)}
		}, want: "differs from the declaration the result describes"},
		{name: "declaration edited", alter: func(t *testing.T, staging string) {
			path := filepath.Join(staging, declarationName)
			data, _ := os.ReadFile(path)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			desktopWrite(t, path, bytes.Replace(data, []byte("set -eu"), []byte("set -u"), 1), 0o644)
		}, want: "differs from the declaration the result describes"},
		{name: "declaration missing", alter: func(t *testing.T, staging string) {
			if err := os.Remove(filepath.Join(staging, declarationName)); err != nil {
				t.Fatal(err)
			}
		}, want: "declaration:"},
		{name: "declaration is a link", alter: func(t *testing.T, staging string) {
			path := filepath.Join(staging, declarationName)
			moved := filepath.Join(t.TempDir(), declarationName)
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, path); err != nil {
				t.Fatal(err)
			}
		}, want: "declaration:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staging, receipt := declaredStaging(t, tc.change)
			if tc.alter != nil {
				tc.alter(t, staging)
			}
			got, code := desktopLauncherJob(context.Background(), []string{receipt, staging})
			if code != 1 || got.Status != "failed" || !strings.Contains(got.Reason, tc.want) {
				t.Fatalf("want refusal containing %q, got %d %+v", tc.want, code, got)
			}
			if _, err := os.Lstat(filepath.Join(staging, declarationLauncher)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refusal published the archive: %v", err)
			}
			for _, name := range desktopStagingNames(t, staging) {
				if name != declarationName {
					t.Fatalf("refusal left %s", name)
				}
			}
		})
	}
	for _, args := range [][]string{nil, {"/a"}, {"result.json", "/staging"}, {"/result.json", "staging"}} {
		if got, code := desktopLauncherJob(context.Background(), args); code != 1 || got.Reason != desktopLauncherUsage {
			t.Fatalf("%v: %d %+v", args, code, got)
		}
	}
	staging, receipt := declaredStaging(t, nil)
	desktopWrite(t, filepath.Join(staging, declarationLauncher), []byte("earlier"), 0o600)
	got, code := desktopLauncherJob(context.Background(), []string{receipt, staging})
	if code != 1 || !strings.Contains(got.Reason, "already holds "+declarationLauncher) {
		t.Fatalf("occupied name: %d %+v", code, got)
	}
	if data, err := os.ReadFile(filepath.Join(staging, declarationLauncher)); err != nil || string(data) != "earlier" {
		t.Fatalf("occupied name changed: %q, %v", data, err)
	}
}

// launcherStub stands in for mise: it records its arguments, working
// directory and configuration selection, copies the global configuration it
// was given while it runs, and exits with STUB_EXIT.
const launcherStub = `#!/bin/sh
{
  echo "args $*"
  echo "cwd $(pwd -P)"
  echo "global $MISE_GLOBAL_CONFIG_FILE"
  echo "system $MISE_SYSTEM_CONFIG_FILE"
  echo "ceiling $MISE_CEILING_PATHS"
  echo "tmpdir $TMPDIR"
  echo "home $HOME"
  echo "xdg $XDG_CONFIG_HOME"
  ls -ld "$(dirname "$MISE_GLOBAL_CONFIG_FILE")" "$MISE_GLOBAL_CONFIG_FILE" | cut -c1-10
  ls -A "$(dirname "$MISE_GLOBAL_CONFIG_FILE")"
  if [ -e "$MISE_SYSTEM_CONFIG_FILE" ]; then echo "system config exists"; fi
} >> "$STUB_LOG"
/bin/cp "$MISE_GLOBAL_CONFIG_FILE" "$STUB_LOG.toml"
exit "$STUB_EXIT"
`

// Contract: run directly or through links, the launcher lets mise read only a
// private copy of the adjacent declaration whose bytes match the pinned
// SHA-256, from that copy's directory with it as the global configuration, a
// nonexistent system configuration and that directory as the ceiling. A
// changed or missing declaration runs no mise. mise's exit status is the
// launcher's, and every run removes its private directory.
func TestDesktopLauncherRunsMiseOnlyOnTheVerifiedCopy(t *testing.T) {
	staging, receipt := declaredStaging(t, nil)
	if got, code := desktopLauncherJob(context.Background(), []string{receipt, staging}); code != 0 {
		t.Fatalf("refused: %+v", got)
	}
	entries := launcherEntries(t, filepath.Join(staging, declarationLauncher))
	declaration := entries[1].data
	for _, tc := range []struct {
		name string
		// edit changes the extracted declaration.
		edit     func(t *testing.T, path string)
		link     string
		stubExit string
		wantExit int
		wantOut  string
		// tmpdir replaces the absolute TMPDIR, relative to the working directory.
		tmpdir string
	}{
		{name: "direct invocation", stubExit: "0"},
		{name: "through an absolute link elsewhere", link: "absolute", stubExit: "0"},
		{name: "through a relative link", link: "relative", stubExit: "0"},
		{name: "by a relative path", link: "path", stubExit: "0"},
		{name: "mise refusal passes through", stubExit: "10", wantExit: 10},
		{name: "declaration with one changed byte", stubExit: "0", wantExit: 1, wantOut: "differs from the pinned SHA-256; mise did not read it", edit: func(t *testing.T, path string) {
			desktopWrite(t, path, bytes.Replace(declaration, []byte("0.25.0"), []byte("0.25.1"), 1), 0o644)
		}},
		{name: "relative TMPDIR", tmpdir: "tmp", stubExit: "0"},
		{name: "declaration missing", stubExit: "0", wantExit: 1, wantOut: "No such file", edit: func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			install, tmp, stub := filepath.Join(root, "install"), filepath.Join(root, "tmp"), filepath.Join(root, "stub")
			for _, dir := range []string{install, tmp, stub} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, e := range entries {
				desktopWrite(t, filepath.Join(install, e.name), e.data, os.FileMode(e.mode))
			}
			if tc.edit != nil {
				tc.edit(t, filepath.Join(install, declarationName))
			}
			desktopWrite(t, filepath.Join(stub, "mise"), []byte(launcherStub), 0o755)
			launcher := filepath.Join(install, "kagikae-desktop-install")
			switch tc.link {
			case "absolute":
				bins := filepath.Join(root, ".mise-bins")
				if err := os.Mkdir(bins, 0o700); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(bins, "kagikae-desktop-install")
				if err := os.Symlink(launcher, link); err != nil {
					t.Fatal(err)
				}
				launcher = link
			case "path":
				launcher = "./install/kagikae-desktop-install"
			case "relative":
				link := filepath.Join(root, "kagikae-desktop-install")
				if err := os.Symlink("install/kagikae-desktop-install", link); err != nil {
					t.Fatal(err)
				}
				launcher = link
			}
			log := filepath.Join(root, "mise.log")
			home, xdg := filepath.Join(root, "home"), filepath.Join(root, "xdg")
			cmd := exec.Command(launcher)
			cmd.Dir = root
			tmpdir := tmp
			if tc.tmpdir != "" {
				tmpdir = tc.tmpdir
			}
			cmd.Env = []string{
				"PATH=" + stub + ":/usr/bin:/bin", "HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "TMPDIR=" + tmpdir,
				"MISE_GLOBAL_CONFIG_FILE=" + filepath.Join(home, ".config/mise/config.toml"), "MISE_SYSTEM_CONFIG_FILE=" + filepath.Join(root, "system.toml"),
				"STUB_LOG=" + log, "STUB_EXIT=" + tc.stubExit,
			}
			out, err := cmd.CombinedOutput()
			exit := 0
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
				exit = exitErr.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			calls, _ := os.ReadFile(log)
			t.Logf("exit %d, output %q, mise %q", exit, out, calls)
			if left, _ := os.ReadDir(tmp); len(left) != 0 {
				t.Fatalf("private directory left: %v", left)
			}
			if exit != tc.wantExit {
				t.Fatalf("exit %d, want %d", exit, tc.wantExit)
			}
			if tc.edit != nil {
				if len(calls) != 0 || !strings.Contains(string(out), tc.wantOut) {
					t.Fatalf("want refusal before mise, got %q and %q", calls, out)
				}
				return
			}
			lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
			if len(lines) != 11 || lines[0] != "args run install" {
				t.Fatalf("want one mise run install, got %q", lines)
			}
			work := strings.TrimPrefix(lines[1], "cwd ")
			config := filepath.Join(work, declarationName)
			want := []string{
				"cwd " + work, "global " + config, "system " + filepath.Join(work, "no-system-config.toml"), "ceiling " + work, "tmpdir " + work,
				"home " + home, "xdg " + xdg, "drwx------", "-rw-------", declarationName,
			}
			physicalTmp, err := filepath.EvalSymlinks(tmp)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(work, filepath.Join(physicalTmp, "kagikae-desktop.")) || strings.Join(lines[1:], "\n") != strings.Join(want, "\n") {
				t.Fatalf("mise saw %q, want %q", lines[1:], want)
			}
			if read, _ := os.ReadFile(log + ".toml"); !bytes.Equal(read, declaration) {
				t.Fatal("mise read other bytes than the verified declaration")
			}
		})
	}
}
