package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestReloginPreviewBoundAndGlobal(t *testing.T) {
	app := overlayTestApp(t)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	dir, _, credFile := boundStoreForClaudeMain(t, app)
	before := readFile(t, credFile)
	refuseReloginPreviewTestLaunch(t)

	checkReloginPreview(t, app, "claude", "", constants.ExitUsage, "", "", "ambiguous_scope")
	code, out, stderr := captureBoth(t, func() int {
		return runCurrentReloginPreview(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, "claude")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	var current reloginPreview
	if stderr != "" || json.Unmarshal([]byte(out), &current) != nil || current.Scope != "directory" || current.Account != "main" {
		t.Fatalf("expected the current Claude binding, got stdout %s and stderr %s", out, stderr)
	}
	code, out, stderr = captureBoth(t, func() int {
		return runCurrentReloginPreview(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, "codex")
	})
	mustExit(t, constants.ExitNotFound, code, out+stderr)
	if stderr != "" || !strings.Contains(out, `"reason": "scope_unavailable"`) ||
		!strings.Contains(out, "kae relogin <tool> <account> --dry-run") {
		t.Fatalf("expected read-only guidance for a tool absent from the binding, got stdout %s and stderr %s", out, stderr)
	}
	checkReloginPreview(t, app, "claude", "directory", constants.ExitOK, "directory", "unknown", "")
	held, err := app.acquirePinLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	checkReloginPreview(t, app, "claude", "directory", constants.ExitOK, "directory", "in_use", "kae_lock")
	checkReloginPreview(t, app, "claude", "global", constants.ExitOK, "global", "unknown", "")
	if got := readFile(t, credFile); got != before {
		t.Fatal("preview changed the bound credential")
	}

	const privatePath = "/private/preview-path-canary"
	fragment := filepath.Join(dir, fragmentRelPath)
	original := readFile(t, fragment)
	writeFile(t, fragment, original+"\nCLAUDE_CONFIG_DIR = \""+privatePath+"\"\n")
	out = checkReloginPreview(t, app, "claude", "", constants.ExitUnsafeRefused, "", "", "scope_unavailable")
	if strings.Contains(out, privatePath) || strings.Contains(out, mainToken) {
		t.Fatalf("preview exposed private data: %s", out)
	}
	checkReloginPreview(t, app, "claude", "global", constants.ExitOK, "global", "unknown", "")
}

func TestReloginPreviewInfersGlobalFromUnboundSharedDirectory(t *testing.T) {
	app := testApp(t, nil)
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "main"},
	})
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	checkReloginPreview(t, app, "codex", "", constants.ExitOK, "global", "unknown", "")

	// A dangling project link is an unsafe existing entry.
	if err := os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, ".config")); err != nil {
		t.Fatal(err)
	}
	checkReloginPreview(t, app, "codex", "", constants.ExitUnsafeRefused, "", "", "scope_unavailable")
}

func TestReloginPreviewRejectsLinkedOrOversizedBinding(t *testing.T) {
	for _, kind := range []string{"fragment link", "parent link", "oversized fragment"} {
		t.Run(kind, func(t *testing.T) {
			app := overlayTestApp(t)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			dir, _, _ := boundStoreForClaudeMain(t, app)
			fragment := filepath.Join(dir, fragmentRelPath)
			switch kind {
			case "fragment link", "parent link":
				entry := fragment
				if kind == "parent link" {
					entry = filepath.Dir(fragment)
				}
				moved := entry + ".moved"
				if err := os.Rename(entry, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, entry); err != nil {
					t.Fatal(err)
				}
			case "oversized fragment":
				writeFile(t, fragment, readFile(t, fragment)+"\n#"+strings.Repeat("x", quotaSourceFileLimit))
			}
			checkReloginPreview(t, app, "claude", "directory", constants.ExitUnsafeRefused, "", "", "scope_unavailable")
			checkReloginPreview(t, app, "claude", "global", constants.ExitOK, "global", "unknown", "")
		})
	}
}

func TestReloginPreviewClaudeSharedStoreUsesBoundAliasLock(t *testing.T) {
	app := overlayTestApp(t)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	dir, _, _ := boundStoreForClaudeMain(t, app)
	home := app.Paths.ClaudeSharedRunDir("main")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(home, "unrelated-link")); err != nil {
		t.Fatal(err)
	}
	checkReloginPreview(t, app, "claude", "shared-config", constants.ExitOK, "shared-config", "unknown", "")
	held, err := app.acquirePinLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	checkReloginPreview(t, app, "claude", "shared-config", constants.ExitOK, "shared-config", "in_use", "kae_lock")
	held.Release()
	runLease, err := lock.AcquireShared(app.Paths.LocksDir(), claudeSharedRunLockName("main"))
	if err != nil {
		t.Fatal(err)
	}
	defer runLease.Release()
	checkReloginPreview(t, app, "claude", "shared-config", constants.ExitOK, "shared-config", "in_use", "kae_lock")
}

func TestReloginPreviewCodexUsesOnlySharedConfigLease(t *testing.T) {
	app := testApp(t, nil)
	chdirTemp(t)
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "main"},
	})
	home := app.codexSharedRunHome("main")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
	const canary = "fictional-private-credential-canary"
	writeFile(t, filepath.Join(home, codexSharedAuthFile), canary)
	checkReloginPreview(t, app, "codex", "", constants.ExitUsage, "", "", "ambiguous_scope")
	out := checkReloginPreview(t, app, "codex", "shared-config", constants.ExitOK, "shared-config", "unknown", "")
	if strings.Contains(out, canary) || strings.Contains(out, home) {
		t.Fatalf("preview exposed private data: %s", out)
	}
	if _, err := os.Stat(app.Paths.LocksDir()); !os.IsNotExist(err) {
		t.Fatalf("preview with no existing lock should create no lock directory: %v", err)
	}

	held, err := lock.AcquireShared(app.Paths.LocksDir(), "codex-shared-run-main")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	checkReloginPreview(t, app, "codex", "shared-config", constants.ExitOK, "shared-config", "in_use", "kae_lock")
	checkReloginPreview(t, app, "codex", "global", constants.ExitOK, "global", "unknown", "")
	checkReloginPreview(t, app, "codex", "directory", constants.ExitNotFound, "", "", "scope_unavailable")
	if err := os.Symlink(codexSharedAuthFile, filepath.Join(home, codexSharedConfigFile)); err != nil {
		t.Fatal(err)
	}
	out = checkReloginPreview(t, app, "codex", "shared-config", constants.ExitUnsafeRefused, "", "", "scope_unavailable")
	if strings.Contains(out, home) || strings.Contains(out, canary) {
		t.Fatalf("preview exposed private data: %s", out)
	}
}

func TestReloginPreviewIsolatedNeedsMatchingFragment(t *testing.T) {
	app := testApp(t, nil)
	chdirTemp(t)
	st := &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "side"}, Synced: map[string]string{"codex": "main"},
	}
	saveReloginPreviewFixture(t, app, "codex", st)
	home := app.Paths.GlobalIsolatedHomeDir("codex", "main")
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		t.Fatal(err)
	}
	checkReloginPreview(t, app, "codex", "", constants.ExitUnsafeRefused, "", "", "scope_unavailable")
	if err := app.regenGlobalFragment(st.Synced); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), home); err != nil {
		t.Fatal(err)
	}
	checkReloginPreview(t, app, "codex", "", constants.ExitUnsafeRefused, "", "", "scope_unavailable")
	if err := os.Remove(home); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	checkReloginPreview(t, app, "codex", "", constants.ExitOK, "isolated", "unknown", "")
	held, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLocks(held)
	checkReloginPreview(t, app, "codex", "isolated", constants.ExitOK, "isolated", "unknown", "", true)
}

func TestReloginPreviewCommandParsing(t *testing.T) {
	refuseReloginPreviewTestLaunch(t)
	app := testApp(t, nil)
	chdirTemp(t)
	t.Setenv("HOME", app.Env.Home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(app.Paths.ConfigDir))
	t.Setenv("XDG_DATA_HOME", filepath.Dir(app.Paths.DataDir))
	t.Setenv("XDG_STATE_HOME", filepath.Dir(app.Paths.StateDir))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(app.Paths.RuntimeDir))
	writeConfigFile(t, app, applyFixtureConfig)
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "main"},
	})
	namedWithoutStore := constants.ExitNotFound
	if runtime.GOOS != "darwin" {
		namedWithoutStore = constants.ExitUnsupported
	}
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"codex", "main", "--dry-run", "--scope", "global", "--json"}, constants.ExitOK},
		{[]string{"codex", "main"}, namedWithoutStore},
		{[]string{"--dry-run", "--json"}, constants.ExitOK},
		{[]string{"codex", "--dry-run", "--json"}, constants.ExitOK},
		{[]string{"codex", "main", "--dry-run", "--scope="}, constants.ExitUsage},
		{[]string{"codex", "--scope="}, constants.ExitUsage},
		{[]string{"codex", "..", "--dry-run"}, constants.ExitUsage},
	} {
		code, out, stderr := captureBoth(t, func() int { return CmdRelogin(t.Context(), tc.args) })
		mustExit(t, tc.exit, code, out+stderr)
		if tc.exit == constants.ExitOK && (!strings.Contains(out, `"scope": "global"`) || strings.Contains(out, "chrome_profile")) {
			t.Fatalf("wrong preview from unconfigured CLI: %s", out)
		}
	}
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "main", "cursor": "side"},
	})
	code, out, stderr := captureBoth(t, func() int { return CmdRelogin(t.Context(), []string{"--dry-run", "--json"}) })
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !strings.Contains(out, `"tool": "codex"`) {
		t.Fatalf("an active Cursor account must not affect preview selection: %s", out)
	}
	code, out, stderr = captureBoth(t, func() int { return CmdRelogin(t.Context(), []string{"claude", "--dry-run", "--json"}) })
	mustExit(t, constants.ExitNotFound, code, out+stderr)
	if stderr != "" || !strings.Contains(out, `"reason": "scope_unavailable"`) || strings.Contains(out, "kae add") {
		t.Fatalf("expected read-only guidance for an absent global tool, got stdout %s and stderr %s", out, stderr)
	}
	code, out, stderr = captureBoth(t, func() int {
		return CmdRelogin(t.Context(), []string{"codex", "main", "extra", "--dry-run", "--json"})
	})
	mustExit(t, constants.ExitUsage, code, out+stderr)
	if stderr != "" || !strings.Contains(out, `"schema_version": 1`) {
		t.Fatalf("expected a structured error for extra preview arguments, got stdout %s and stderr %s", out, stderr)
	}
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "main", "claude": "side"},
	})
	for _, preview := range []bool{true, false} {
		args := []string{"--json"}
		if preview {
			args = append(args, "--dry-run")
		}
		code, out, stderr := captureBoth(t, func() int { return CmdRelogin(t.Context(), args) })
		mustExit(t, constants.ExitUsage, code, out+stderr)
		var failure struct {
			SchemaVersion int    `json:"schema_version"`
			Reason        string `json:"reason"`
			Message       string `json:"message"`
		}
		if stderr != "" || json.Unmarshal([]byte(out), &failure) != nil ||
			failure.SchemaVersion != 1 || failure.Reason != "relogin_tool_required" ||
			strings.Contains(failure.Message, "kae relogin <tool> --dry-run") != preview {
			t.Fatalf("expected the same structured ambiguity in preview and apply, got stdout %s and stderr %s", out, stderr)
		}
	}
	const browserConfig = `
[browser.profiles.work]
directory = "Profile 2"

[browser.accounts.codex]
main = "work"
`
	const canary = "/private/chrome-profile-canary"
	args := []string{"codex", "main", "--dry-run", "--scope", "global", "--json"}

	root := filepath.Join(app.Env.Home, "Library", "Application Support", "Google", "Chrome")
	if err := os.MkdirAll(filepath.Join(root, "Profile 2"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "Profile 2", "Preferences"), canary)
	writeConfigFile(t, app, applyFixtureConfig+browserConfig)
	code, out, stderr = captureBoth(t, func() int { return CmdRelogin(t.Context(), args) })
	mustExit(t, constants.ExitOK, code, out+stderr)
	var preview reloginPreview
	wantStatus := "unsupported"
	if runtime.GOOS == "darwin" {
		wantStatus = "directory_present"
	}
	want := reloginChromeProfile{Alias: "work", Directory: "Profile 2", DirectoryStatus: wantStatus}
	if stderr != "" || json.Unmarshal([]byte(out), &preview) != nil || preview.ChromeProfile == nil || *preview.ChromeProfile != want ||
		strings.Contains(out+stderr, canary) || strings.Contains(out+stderr, app.Env.Home) {
		t.Fatalf("expected Chrome preview %+v without file paths or content, got stdout %s and stderr %s", want, out, stderr)
	}
	if got := readFile(t, filepath.Join(root, "Profile 2", "Preferences")); got != canary {
		t.Fatal("preview changed Chrome profile data")
	}

	writeFile(t, app.ConfigPath, applyFixtureConfig+strings.Replace(browserConfig, "Profile 2", canary, 1))
	code, out, stderr = captureBoth(t, func() int { return CmdRelogin(t.Context(), args) })
	mustExit(t, constants.ExitInvalidConfig, code, out+stderr)
	if strings.Contains(out+stderr, canary) {
		t.Fatalf("invalid config echoed a private selector: %s%s", out, stderr)
	}
}

func TestChromeDirectoryStatusDoesNotFollowLinks(t *testing.T) {
	const selector = "Profile 2"
	makeDir := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		root func(t *testing.T, chrome string)
		want string
	}{
		{name: "missing root", root: func(_ *testing.T, _ string) {}, want: "directory_missing"},
		{name: "missing selector", root: func(t *testing.T, chrome string) {
			makeDir(t, filepath.Join(chrome, "Default"))
		}, want: "directory_missing"},
		{name: "linked profile", root: func(t *testing.T, chrome string) {
			makeDir(t, chrome)
			if err := os.Symlink(t.TempDir(), filepath.Join(chrome, selector)); err != nil {
				t.Fatal(err)
			}
		}, want: "unverified"},
		{name: "linked parent", root: func(t *testing.T, chrome string) {
			makeDir(t, filepath.Dir(chrome))
			target := t.TempDir()
			makeDir(t, filepath.Join(target, selector))
			if err := os.Symlink(target, chrome); err != nil {
				t.Fatal(err)
			}
		}, want: "unverified"},
		{name: "regular file", root: func(t *testing.T, chrome string) {
			writeFile(t, filepath.Join(chrome, selector), "unrelated")
		}, want: "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			tc.root(t, filepath.Join(home, "Library", "Application Support", "Google", "Chrome"))
			if got := chromeDirectoryStatus(home, selector); got != tc.want {
				t.Fatalf("profile directory status = %q, want %q", got, tc.want)
			}
		})
	}
}

func refuseReloginPreviewTestLaunch(t *testing.T) {
	t.Helper()
	withInteractive(t, func(_ context.Context, _ []string, _ string, _ ...string) (int, error) {
		t.Fatal("preview initiated provider login")
		return 0, nil
	})
}

func checkReloginPreview(t *testing.T, app *App, tool, requested string, exit int, scope, occupancy, evidence string, isolationBusy ...bool) string {
	t.Helper()
	code, stdout, stderr := captureBoth(t, func() int {
		return runReloginPreview(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, tool, "main", requested)
	})
	mustExit(t, exit, code, stdout+stderr)
	if exit != constants.ExitOK {
		var report struct {
			Reason string `json:"reason"`
		}
		if stderr != "" || json.Unmarshal([]byte(stdout), &report) != nil || report.Reason != evidence {
			t.Fatalf("expected JSON error reason %s, got stdout %s and stderr %s", evidence, stdout, stderr)
		}
		return stdout
	}
	var report reloginPreview
	want := reloginPreview{
		SchemaVersion: 1, Tool: tool, Account: "main", Scope: scope, Occupancy: occupancy, Evidence: evidence,
		IsolationBusy: len(isolationBusy) > 0 && isolationBusy[0],
	}
	if stderr != "" || json.Unmarshal([]byte(stdout), &report) != nil || report != want {
		t.Fatalf("expected %+v, got stdout %s and stderr %s", want, stdout, stderr)
	}
	return stdout
}

func saveReloginPreviewFixture(t *testing.T, app *App, tool string, st *state.State) {
	t.Helper()
	if err := account.Save(app.Paths.AccountDir(tool, "main"), account.Account{Tool: tool, Name: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
}
