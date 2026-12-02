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
	"github.com/webkaz-labs/kagikae/internal/paths"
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

func TestReloginFromCodexSharedRun(t *testing.T) {
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	refuseReloginPreviewTestLaunch(t)
	t.Setenv("PATH", t.TempDir())
	canonicalData := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(app.Paths.DataDir)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(canonicalData, filepath.Dir(app.Paths.DataDir)); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, app, applyFixtureConfig)
	saveReloginPreviewFixture(t, app, "codex", &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{"codex": "main"},
	})
	if err := account.Save(app.Paths.AccountDir("codex", "side"), account.Account{Tool: "codex", Name: "side"}); err != nil {
		t.Fatal(err)
	}
	side := app.codexSharedRunHome("side")
	main := app.codexSharedRunHome("main")
	for _, home := range []string{side, main} {
		writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
		writeFile(t, filepath.Join(home, codexSharedAuthFile), "fictional-private-credential-canary")
	}
	side, err := filepath.EvalSymlinks(side)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "private-home-alias")
	if err := os.Symlink(side, alias); err != nil {
		t.Fatal(err)
	}
	rootAlias := filepath.Join(t.TempDir(), "managed-root-alias")
	if err := os.Symlink(filepath.Dir(filepath.Dir(side)), rootAlias); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rootAlias, "alt"), 0o700); err != nil {
		t.Fatal(err)
	}
	missingLeaf := filepath.Join(rootAlias, "alt", codexSharedRunDir)
	removedLeaf := filepath.Join(filepath.Dir(filepath.Dir(side)), "alt", codexSharedRunDir)
	missingCaseFoldedLeaf := filepath.Join(filepath.Dir(filepath.Dir(side)), "alt", ".SHARED-RUN")
	if err := os.Mkdir(removedLeaf, 0o700); err != nil {
		t.Fatal(err)
	}
	danglingAlias, danglingCaseAlias := filepath.Join(t.TempDir(), "removed-home"), filepath.Join(t.TempDir(), "removed-case-home")
	for _, link := range []struct{ path, target string }{
		{danglingAlias, removedLeaf}, {danglingCaseAlias, missingCaseFoldedLeaf},
	} {
		if err := os.Symlink(link.target, link.path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(removedLeaf); err != nil {
		t.Fatal(err)
	}
	missingAccount := filepath.Join(rootAlias, "beta", codexSharedRunDir)
	accountAlias := filepath.Join(t.TempDir(), "account-alias")
	if err := os.Symlink(filepath.Dir(side), accountAlias); err != nil {
		t.Fatal(err)
	}
	aliasWithParent := accountAlias + "/../side/" + codexSharedRunDir
	bound, unbound := t.TempDir(), t.TempDir()
	boundHome := app.Paths.SharedDir(paths.PinID(bound), "codex")
	if err := os.MkdirAll(boundHome, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bound, fragmentRelPath), renderDirFragment("main", modeShared,
		[]isolationEntry{{Tool: "codex", Account: "main", EnvVar: "CODEX_HOME", Dir: boundHome}}, nil, nil))
	held, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("side"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()

	for _, tc := range []struct {
		name             string
		label, home, dir string
		args             []string
		exit             int
		account, scope   string
		reason           string
	}{
		{"bare preview before binding", "codex/side", side, bound, []string{"--dry-run", "--json"}, 0, "side", "shared-config", ""},
		{"tool preview before global", "codex/side", side, unbound, []string{"codex", "--dry-run", "--json"}, 0, "side", "shared-config", ""},
		{"bare login respects lease", "codex/side", side, bound, nil, constants.ExitLockBusy, "", "", ""},
		{"tool login respects lease", "codex/side", side, unbound, []string{"codex", "--json"}, constants.ExitLockBusy, "", "", ""},
		{"conflicting account preview", "codex/main", side, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"conflicting account login", "codex/main", side, unbound, []string{"codex", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"path-like label", "codex/../side", side, bound, []string{"codex", "--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"wrong tool label", "claude/side", side, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"missing tool prefix", "side", side, unbound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"missing label", "", side, unbound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"noncanonical spelling", "codex/side", side + "/", bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"symlink to store", "codex/side", alias, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"symlink followed by parent traversal", "codex/side", aliasWithParent, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"root alias with missing leaf", "codex/alt", missingLeaf, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"missing case-folded leaf preview", "codex/alt", missingCaseFoldedLeaf, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"missing case-folded leaf apply", "codex/alt", missingCaseFoldedLeaf, unbound, []string{"codex", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"root alias with missing account", "codex/beta", missingAccount, unbound, []string{"codex", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"dangling alias to removed managed leaf", "codex/alt", danglingAlias, bound, []string{"--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"dangling alias to removed case variant", "codex/alt", danglingCaseAlias, unbound, []string{"codex", "--dry-run", "--json"}, constants.ExitUnsafeRefused, "", "", "scope_unavailable"},
		{"exact missing store", "codex/alt", removedLeaf, bound, []string{"codex", "--dry-run", "--json"}, constants.ExitNotFound, "", "", "scope_unavailable"},
		{"isolated run home", "codex/side", filepath.Dir(side), unbound, []string{"--dry-run", "--json"}, 0, "main", "global", ""},
		{"unrelated custom home", "codex/side", t.TempDir(), bound, []string{"--dry-run", "--json"}, 0, "main", "directory", ""},
		{"missing home", "codex/side", "", unbound, []string{"--dry-run", "--json"}, 0, "main", "global", ""},
		{"explicit global", "codex/alt", danglingAlias, bound, []string{"codex", "main", "--dry-run", "--scope", "global", "--json"}, 0, "main", "global", ""},
		{"explicit directory", "codex/alt", danglingAlias, bound, []string{"codex", "main", "--dry-run", "--scope", "directory", "--json"}, 0, "main", "directory", ""},
		{"explicit shared-config", "codex/side", app.codexSharedRunHome("side"), bound, []string{"codex", "main", "--dry-run", "--scope", "shared-config", "--json"}, 0, "main", "shared-config", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(tc.dir)
			t.Setenv(constants.EnvKaeAccount, tc.label)
			t.Setenv("CODEX_HOME", tc.home)
			code, out, stderr := captureBoth(t, func() int {
				return CmdRelogin(t.Context(), tc.args)
			})
			mustExit(t, tc.exit, code, out+stderr)
			var report reloginPreview
			if tc.exit == constants.ExitOK && (stderr != "" || json.Unmarshal([]byte(out), &report) != nil ||
				report.Tool != "codex" || report.Account != tc.account || report.Scope != tc.scope) {
				t.Fatalf("expected codex/%s in %s, got stdout %s and stderr %s", tc.account, tc.scope, out, stderr)
			}
			if tc.scope == "shared-config" && tc.account == "side" && (report.Occupancy != "in_use" || report.Evidence != "kae_lock") {
				t.Fatalf("expected shared-config lease evidence, got %s", out)
			}
			if tc.reason != "" && !strings.Contains(out, `"reason": "`+tc.reason+`"`) {
				t.Fatalf("expected reason %q, got %s", tc.reason, out)
			}
			if strings.Contains(out+stderr, side) || strings.Contains(out+stderr, alias) ||
				strings.Contains(out+stderr, "fictional-private-credential-canary") {
				t.Fatalf("relogin exposed private data: %s %s", out, stderr)
			}
		})
	}
	if err := os.Remove(filepath.Join(side, codexSharedSeededFile)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(bound)
	t.Setenv(constants.EnvKaeAccount, "codex/side")
	t.Setenv("CODEX_HOME", side)
	code, out, stderr := captureBoth(t, func() int {
		return CmdRelogin(t.Context(), []string{"codex", "--dry-run", "--json"})
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if !strings.Contains(out, `"reason": "scope_unavailable"`) {
		t.Fatalf("expected validation failure for the shared-config store, got %s", out)
	}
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

func TestReviewedChromeTargetChangeRefusesNamedCodexRelogin(t *testing.T) {
	const browser = `
[browser.profiles.work]
directory = "Profile 2"
[browser.accounts.codex]
main = "work"
`
	replaceDir := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Rename(path, path+".previous"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range []string{"mapping", "registered identity", "store directory", "profile directory", "dedicated Default directory"} {
		t.Run(change, func(t *testing.T) {
			if (change == "profile directory" || change == "dedicated Default directory") && runtime.GOOS != "darwin" {
				t.Skip("Chrome directory observation is macOS only")
			}
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(home, nil)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, applyFixtureConfig+browser)
			accountDir := app.Paths.AccountDir(constants.ToolCodex, "main")
			capture := account.Account{Version: 1, Tool: constants.ToolCodex, Name: "main", Identity: "you@example.com", CapturedAt: app.Now()}
			if err := account.Save(accountDir, capture); err != nil {
				t.Fatal(err)
			}
			store := app.codexSharedRunHome("main")
			profile := filepath.Join(app.Env.Home, reloginChromeDataRoot, "Profile 2")
			if change == "dedicated Default directory" {
				app.Env.GOOS = "darwin"
				writeConfigFile(t, app, applyFixtureConfig)
				if !app.provisionDedicatedChromeSelection(t.Context(), constants.ToolCodex, "main") {
					t.Fatal("could not provision the trial's dedicated Chrome")
				}
				dedicated := app.reloginChromeProfile(constants.ToolCodex, "main")
				profile = filepath.Join(dedicatedChromeRoot(app.Paths, dedicated.dedicatedID), "Default")
			}
			for _, dir := range []string{store, profile} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			current := newApp(app.ConfigPath)
			preview := current.reloginPreview(t.Context(), constants.ToolCodex, "main", reloginTarget{scope: constants.ReloginScopeSharedRun})
			if len(preview.ChromeReviewID) != 64 {
				t.Fatal("shared-config preview did not return a Chrome review identifier")
			}
			t.Setenv(reviewedChromeProfileEnv, preview.ChromeReviewID)
			if err := newApp(app.ConfigPath).checkReviewedChromeProfile(t.Context(), constants.ToolCodex, "main"); err != nil {
				t.Fatalf("unchanged target rejected: %v", err)
			}
			switch change {
			case "mapping":
				writeFile(t, app.ConfigPath, applyFixtureConfig+strings.Replace(browser, "Profile 2", "Profile 3", 1))
			case "registered identity":
				capture.CapturedAt = capture.CapturedAt.Add(time.Second)
				if err := account.Save(accountDir, capture); err != nil {
					t.Fatal(err)
				}
			case "store directory":
				replaceDir(t, store)
			case "profile directory", "dedicated Default directory":
				replaceDir(t, profile)
			}
			code, out, stderr := captureBoth(t, func() int {
				return CmdRelogin(t.Context(), []string{"codex", "main", "--scope", "shared-config", "--json"})
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if !strings.Contains(out, `"reason": "browser_profile_changed"`) || strings.Contains(out+stderr, preview.ChromeReviewID) {
				t.Fatalf("expected a fresh review without leaking the identifier: %s%s", out, stderr)
			}
		})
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
