package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestCapturePreparesDedicatedChromeWithoutOpeningIt(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, map[string]string{constants.EnvKaeClaudeDriver: constants.DriverValueFile})
	app.Env.GOOS = "darwin"
	seedClaude(t, app, mainToken, "main-uuid")
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		t.Fatal("capture-only add started a login")
		return 0, nil
	})
	query := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = query })
	runner.QueryBounded = func(_ context.Context, _ string, binary string, _ ...string) (string, int) {
		t.Fatalf("capture-only add started %s", binary)
		return "", 0
	}
	capture := func(dryRun bool) {
		t.Helper()
		code, out, stderr := captureBoth(t, func() int {
			return runCapture(t.Context(), app, commonOpts{Format: formatJSON, DryRun: dryRun}, constants.ToolClaude, "main")
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
	}
	capture(true)
	if app.reloginChromeProfile(constants.ToolClaude, "main") != nil {
		t.Fatal("dry run provisioned a dedicated profile")
	}
	capture(false)
	profile := app.reloginChromeProfile(constants.ToolClaude, "main")
	if profile == nil || !profile.Dedicated || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		t.Fatal("capture did not prepare a dedicated Chrome profile")
	}
	capture(false)
	if got := app.reloginChromeProfile(constants.ToolClaude, "main"); got == nil || got.dedicatedID != profile.dedicatedID {
		t.Fatal("repeating capture changed the selected profile")
	}
}

func TestReloginBrowserSetup(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, nil)
	configureBrowserVerificationFixture(t, app)
	saveCapture := func(tool, identity string) string {
		t.Helper()
		dir := app.Paths.AccountDir(tool, "main")
		if err := account.Save(dir, account.Account{Tool: tool, Name: "main", Identity: identity}); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dir := saveCapture(constants.ToolCodex, "you@example.com")
	saveCapture(constants.ToolClaude, "you@example.com")
	originalQuery := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = originalQuery })
	var launches [][]string
	launchCode := constants.ExitOK
	var foregroundRoots []string
	var foregroundAllowed []bool
	revokeAfterOpen := false
	authorizationRevoked := false
	lastFocusLaunch := 0
	stubChromeForeground(t, func(ctx context.Context, root, _ string, allowed func(context.Context) bool) bool {
		if launchCode != constants.ExitOK || len(launches) <= lastFocusLaunch ||
			!slices.Contains(launches[len(launches)-1], "--user-data-dir="+root) {
			t.Fatal("foreground request did not follow a successful open for its profile")
		}
		lastFocusLaunch = len(launches)
		foregroundRoots = append(foregroundRoots, root)
		foregroundAllowed = append(foregroundAllowed, allowed == nil || allowed(ctx))
		return false
	})
	runner.QueryBounded = func(_ context.Context, _ string, name string, args ...string) (string, int) {
		if name != "/usr/bin/open" {
			t.Fatalf("unexpected command %s", name)
		}
		launches = append(launches, args)
		authorizationRevoked = revokeAfterOpen
		return "", launchCode
	}
	runSetup := func(tool string, preview bool, wantStatus string) {
		t.Helper()
		code, out, stderr := captureBoth(t, func() int {
			return runReloginBrowserSetup(t.Context(), app, commonOpts{Format: formatJSON, DryRun: preview}, tool, "main")
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		var report map[string]any
		if err := json.Unmarshal([]byte(out), &report); err != nil || len(report) != 4 ||
			report["schema_version"] != float64(constants.SchemaVersion) || report["tool"] != tool ||
			report["account"] != "main" || report["status"] != wantStatus || stderr != "" {
			t.Fatalf("unexpected setup output: %s%s", out, stderr)
		}
	}
	assertLaunch := func(index int, root, site, provider string) {
		t.Helper()
		want := []string{
			"-n", "-a", "/Applications/Google Chrome.app", "--args",
			"--user-data-dir=" + root, "--profile-directory=Default", "--no-first-run", "--no-default-browser-check",
			"--new-window", "--window-position=60,72",
		}
		if index >= len(launches) || len(launches[index]) != len(want)+3 || !slices.Equal(launches[index][:len(want)], want) ||
			!strings.HasPrefix(launches[index][len(want)], "--window-name=kagikae · "+provider+" / main · ") ||
			launches[index][len(want)+1] != site {
			t.Fatalf("browser launch %d did not open the right profile and official page", index)
		}
		encoded, ok := strings.CutPrefix(launches[index][len(want)+2], "data:text/html;charset=utf-8;base64,")
		tab, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || err != nil || !strings.Contains(string(tab), "<title>"+provider+" / main</title>") ||
			strings.Contains(string(tab), site) || strings.Contains(string(tab), "you@example.com") {
			t.Fatal("browser account tab did not identify the selected account locally")
		}
	}
	if profile := app.reloginChromeProfile(constants.ToolCodex, "main"); profile == nil || profile.Dedicated || profile.Directory != "Profile 2" {
		t.Fatal("the preexisting default Chrome mapping was not used")
	}
	code, out, stderr := captureBoth(t, func() int {
		return runReloginBrowserSetup(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	var refusal struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(out), &refusal); err != nil || refusal.Reason != "browser_profile_configured" ||
		len(launches) != 0 {
		t.Fatalf("expected a mapping refusal without launching Chrome: %s%s", out, stderr)
	}
	delete(app.Config.Browser.Accounts[constants.ToolCodex], "main")
	preview := app.reloginPreview(t.Context(), constants.ToolCodex, "main", reloginTarget{scope: constants.ReloginScopeGlobal})
	if profile := preview.ChromeProfile; profile == nil || !profile.Dedicated || profile.DirectoryStatus != constants.ReloginChromeDirectoryMissing {
		t.Fatalf("expected a missing dedicated Chrome profile, got %+v", profile)
	}
	if app.reloginChromeProfile(constants.ToolCodex, "main") != nil || len(launches) != 0 {
		t.Fatal("preview provisioned or opened a browser profile")
	}
	runSetup(constants.ToolCodex, true, constants.ReloginStatusBrowserSetupPlanned)
	if _, err := os.Lstat(filepath.Join(dir, dedicatedChromeMarker)); !os.IsNotExist(err) || len(launches) != 0 || len(foregroundRoots) != 0 {
		t.Fatal("preview wrote a marker or started Chrome")
	}
	runSetup(constants.ToolCodex, false, constants.ReloginStatusBrowserSetupOpened)
	profile := app.reloginChromeProfile(constants.ToolCodex, "main")
	if profile == nil || !profile.Dedicated || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		t.Fatal("setup did not select the dedicated Chrome profile")
	}
	root := dedicatedChromeRoot(app.Paths, profile.dedicatedID)
	assertLaunch(0, root, "https://chatgpt.com/", "Codex")
	if !slices.Equal(foregroundRoots, []string{root}) {
		t.Fatal("manual setup did not request foreground for the dedicated profile")
	}
	app.Config.Browser.Accounts[constants.ToolCodex]["main"] = "work"
	if configured := app.reloginChromeProfile(constants.ToolCodex, "main"); configured == nil || configured.Dedicated {
		t.Fatal("a configured profile must take precedence over automatic enrollment")
	}
	delete(app.Config.Browser.Accounts[constants.ToolCodex], "main")
	runSetup(constants.ToolCodex, false, constants.ReloginStatusBrowserSetupOpened)
	assertLaunch(1, root, "https://chatgpt.com/", "Codex")
	const approval = "https://auth.openai.com/authorize?state=fixture-url"
	handedOff := false
	if err := app.openReloginChrome(t.Context(), profile, approval, true, nil, func() { handedOff = true }); err != nil {
		t.Fatal(err)
	}
	assertLaunch(2, root, approval, "Codex")
	if !handedOff || !slices.Equal(foregroundRoots, []string{root, root, root}) {
		t.Fatal("visible OAuth did not request foreground and complete handoff")
	}

	runSetup(constants.ToolClaude, false, constants.ReloginStatusBrowserSetupOpened)
	claude := app.reloginChromeProfile(constants.ToolClaude, "main")
	if claude == nil || !claude.Dedicated || claude.dedicatedID == profile.dedicatedID {
		t.Fatal("same-name accounts did not get separate browser profiles")
	}
	claudeRoot := dedicatedChromeRoot(app.Paths, claude.dedicatedID)
	assertLaunch(3, claudeRoot, "https://claude.ai/", "Claude")
	t.Setenv("XDG_DATA_HOME", filepath.Dir(app.Paths.DataDir))
	t.Setenv("HOME", home)
	for _, entry := range app.claudeLoginBrowserEnv(constants.ToolClaude, "main") {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	const claudeApproval = "https://claude.ai/oauth/authorize?state=fixture-url"
	metadata := os.Getenv(claudeChromeProfileEnv)
	directory, _, _ := strings.Cut(metadata, "\n")
	configPath, matched := strings.CutPrefix(os.Getenv(claudeChromeFocusEnv), metadata+"\n")
	if !matched || configPath != app.ConfigPath {
		t.Fatal("the delegated login did not inherit its config path")
	}
	if err := openClaudeLoginProfile(t.Context(), home, directory, claudeApproval, configPath); err != nil {
		t.Fatal(err)
	}
	assertLaunch(4, claudeRoot, claudeApproval, "Claude")
	if !slices.Equal(foregroundRoots, []string{root, root, root, claudeRoot, claudeRoot}) {
		t.Fatal("the dedicated Chrome browser delegate did not request foreground")
	}

	defaultProfile := filepath.Join(root, "Default")
	if err := os.Symlink(claudeRoot, defaultProfile); err != nil {
		t.Fatal(err)
	}
	if app.openReloginChrome(t.Context(), profile, approval, true, nil, nil) == nil || len(launches) != 5 {
		t.Fatal("a linked Default directory was opened")
	}
	if err := os.Remove(defaultProfile); err != nil {
		t.Fatal(err)
	}

	saveCapture(constants.ToolCodex, "other@example.com")
	replacement := app.reloginChromeProfile(constants.ToolCodex, "main")
	if replacement == nil || !replacement.Dedicated || replacement.DirectoryStatus != constants.ReloginChromeUnverified ||
		app.openReloginChrome(t.Context(), profile, approval, true, nil, nil) == nil || len(launches) != 5 {
		t.Fatal("replacement capture inherited the old Chrome profile")
	}
	runSetup(constants.ToolCodex, false, constants.ReloginStatusBrowserSetupOpened)
	replacement = app.reloginChromeProfile(constants.ToolCodex, "main")
	if newRoot := dedicatedChromeRoot(app.Paths, replacement.dedicatedID); newRoot == root {
		t.Fatal("setup reused a different account's browser data")
	} else {
		assertLaunch(5, newRoot, "https://chatgpt.com/", "Codex")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("setup removed old browser data", err)
	}
	replacementRoot := dedicatedChromeRoot(app.Paths, replacement.dedicatedID)
	wantForeground := []string{root, root, root, claudeRoot, claudeRoot, replacementRoot}
	if !slices.Equal(foregroundRoots, wantForeground) {
		t.Fatal("setup did not focus the replacement capture's new profile")
	}
	if err := openChromeProfile(t.Context(), home, "Profile 2", approval); err != nil {
		t.Fatal(err)
	}
	launchCode = 1
	handedOff = false
	if err := app.openReloginChrome(t.Context(), replacement, approval, true, nil, func() { handedOff = true }); err == nil ||
		handedOff || len(launches) != 8 || !slices.Equal(foregroundRoots, wantForeground) {
		t.Fatal("regular profile or failed OAuth open requested dedicated foreground")
	}
	launchCode = constants.ExitOK
	revokeAfterOpen = true
	ctx := adapter.WithBrowserLoginAuthorization(t.Context(), func(context.Context) error {
		if authorizationRevoked {
			return os.ErrPermission
		}
		return nil
	})
	if err := app.openReloginChrome(ctx, replacement, approval, true, nil, func() { handedOff = true }); err != nil ||
		!handedOff || len(launches) != 9 || !slices.Equal(foregroundRoots, append(wantForeground, replacementRoot)) ||
		!slices.Equal(foregroundAllowed, []bool{true, true, true, true, true, true, false}) {
		t.Fatal("post-open authorization change did not suppress activation while keeping browser handoff")
	}
	if err := os.MkdirAll(filepath.Dir(app.ConfigPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app.ConfigPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.editConfig(func(ed *config.Editor) {
		ed.SetChromeMapping(constants.ToolClaude, "main", "work", "Profile 2")
	}); err != nil {
		t.Fatal(err)
	}
	if err := openClaudeLoginProfile(t.Context(), home, directory, claudeApproval, configPath); err != nil {
		t.Fatal(err)
	}
	if len(foregroundAllowed) != 8 || foregroundAllowed[7] {
		t.Fatal("a running Claude delegate retained focus permission for the old mapping")
	}
}

func TestReloginBrowserSetupRejectsUnsafeMarker(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, nil)
	configureBrowserVerificationFixture(t, app)
	dir := app.Paths.AccountDir(constants.ToolClaude, "main")
	if err := account.Save(dir, account.Account{Tool: constants.ToolClaude, Name: "main", Identity: "you@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing"), filepath.Join(dir, dedicatedChromeMarker)); err != nil {
		t.Fatal(err)
	}
	originalQuery := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = originalQuery })
	runner.QueryBounded = func(context.Context, string, string, ...string) (string, int) {
		t.Fatal("refused setup invoked the browser launcher")
		return "", constants.ExitOK
	}
	preview := app.reloginPreview(t.Context(), constants.ToolClaude, "main", reloginTarget{scope: constants.ReloginScopeGlobal})
	if profile := preview.ChromeProfile; profile == nil || profile.DirectoryStatus != constants.ReloginChromeUnverified {
		t.Fatalf("an unsafe marker must remain unverified, got %+v", profile)
	}
	code, out, stderr := captureBoth(t, func() int {
		return runReloginBrowserSetup(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if !strings.Contains(out, constants.ReloginReasonBrowserProfileUnavailable) || strings.Contains(out+stderr, home) {
		t.Fatalf("unexpected failure output: %s%s", out, stderr)
	}
}

func TestCodexBrowserStagingEnrollsOnlyWhenRequested(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, nil)
	configureBrowserVerificationFixture(t, app)
	app.Config.Browser = nil
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	writeFile(t, filepath.Join(app.codexSharedRunHome("main"), codexSharedSeededFile), "")
	dir := app.Paths.AccountDir(constants.ToolCodex, "main")
	capture, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	capture.Identity = "you@example.com"
	if err := account.Save(dir, capture); err != nil {
		t.Fatal(err)
	}
	originalQuery := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = originalQuery })
	const approval = "https://auth.openai.com/authorize?state=fixture"
	opened := false
	runner.QueryBounded = func(_ context.Context, _ string, name string, args ...string) (string, int) {
		profile := app.reloginChromeProfile(constants.ToolCodex, "main")
		if name != "/usr/bin/open" || profile == nil || !profile.Dedicated || len(args) < 2 || args[len(args)-2] != approval ||
			!strings.HasPrefix(args[len(args)-1], "data:text/html;charset=utf-8;base64,") ||
			!slices.Contains(args, "--user-data-dir="+dedicatedChromeRoot(app.Paths, profile.dedicatedID)) {
			t.Fatal("the official approval did not open in the selected dedicated profile")
		}
		opened = true
		return "", constants.ExitOK
	}
	login := func(ctx context.Context, _, _ string, _ []string, open func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
		if err := open(ctx, approval); err != nil {
			t.Fatal(err)
		}
		return codex.OfficialQuotaPrincipal{}, os.ErrInvalid
	}
	if _, err := app.codexBrowserStager(login, false)(t.Context(), "main"); err == nil || opened ||
		app.reloginChromeProfile(constants.ToolCodex, "main") != nil {
		t.Fatal("non-enrolling browser entry initiated setup")
	}
	_, _ = app.codexBrowserStager(login, true)(t.Context(), "main")
	if !opened {
		t.Fatal("explicit interactive browser entry did not enroll this account")
	}
}
