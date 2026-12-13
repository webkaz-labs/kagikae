package cmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestClaudeBrowserReachesReloginAndExec(t *testing.T) {
	app := testApp(t, map[string]string{constants.EnvKaeClaudeDriver: constants.DriverValueFile})
	app.Env.GOOS = "darwin"
	app.Config.Profiles = map[string]config.Profile{"main": {Accounts: map[string]string{"claude": "main"}}}
	app.Config.Browser = &config.Browser{
		Profiles: map[string]config.BrowserProfile{"main": {Directory: "Profile 2"}},
		Accounts: map[string]map[string]string{"claude": {"main": "main"}},
	}
	if err := os.MkdirAll(filepath.Join(app.Env.Home, reloginChromeDataRoot, "Profile 2"), 0o700); err != nil {
		t.Fatal(err)
	}
	chdirTemp(t)
	ctx := t.Context()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, mainToken, "main-uuid")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "main"), "")

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &seen))
	mustExit(t, constants.ExitOK, runRelogin(ctx, app, opts, "claude"), "")
	want := []string{"BROWSER=" + self, claudeChromeProfileEnv + "=Profile 2\n" + self}
	if !slices.Equal(seen, append([]string{"claude", "/login"}, want...)) {
		t.Fatalf("global relogin argv and environment = %q", seen)
	}

	saved := runner.ExecInteractive
	t.Cleanup(func() { runner.ExecInteractive = saved })
	var execEnv []string
	runner.ExecInteractive = func(_ context.Context, env []string, _ []*lock.Lock, name string, args ...string) error {
		if name != "claude" || len(args) != 0 {
			t.Fatalf("exec = %q %q", name, args)
		}
		execEnv = env
		return nil
	}
	opts.RunExec = true
	mustExit(t, constants.ExitOK, runRun(ctx, app, opts, runModeSharedConfig, "claude", "main", nil), "")
	for _, entry := range want {
		if !slices.Contains(execEnv, entry) {
			t.Errorf("shared-config --exec did not pass %q", entry)
		}
	}

	boundStoreForClaudeMain(t, app)
	seen = nil
	withInteractive(t, loginInto(t, "claude", refreshedToken, "main-uuid", app.Now().Add(9*time.Hour), &seen))
	mustExit(t, constants.ExitOK, runRelogin(ctx, app, commonOpts{Format: formatText}, "claude"), "")
	for _, entry := range want {
		if !slices.Contains(seen, entry) {
			t.Errorf("bound relogin did not pass %q", entry)
		}
	}
}

func TestClaudeLoginBrowserEnvFollowsAccount(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const previousOpener = "/opt/old/kae"
	inherited := map[string]string{"BROWSER": previousOpener, claudeChromeProfileEnv: "Default\n" + previousOpener}
	app := testApp(t, inherited)
	app.Env.GOOS = "darwin"
	app.Config.Browser = &config.Browser{
		Profiles: map[string]config.BrowserProfile{
			"main": {Directory: "Default"},
			"side": {Directory: "Profile 2"},
		},
		Accounts: map[string]map[string]string{"claude": {"main": "main", "side": "side"}},
	}
	if err := os.MkdirAll(filepath.Join(app.Env.Home, reloginChromeDataRoot, "Profile 2"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool, account, browser string
		want                   []string
	}{
		{"claude", "side", previousOpener, []string{"BROWSER=" + executable, claudeChromeProfileEnv + "=Profile 2\n" + executable}},
		{"claude", "alt", previousOpener, []string{claudeChromeProfileEnv, "BROWSER"}},
		{"claude", "alt", "browser-override", []string{claudeChromeProfileEnv}},
		{"codex", "side", executable, nil},
	} {
		inherited["BROWSER"] = tc.browser
		if got := app.claudeLoginBrowserEnv(tc.tool, tc.account); !slices.Equal(got, tc.want) {
			t.Errorf("%s/%s with %q: got %q, want %q", tc.tool, tc.account, tc.browser, got, tc.want)
		}
	}
}

func TestClaudeBrowserRequestUsesMappedProfileForLogin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Chrome profile selection is macOS-specific")
	}
	home := t.TempDir()
	data := filepath.Join(home, reloginChromeDataRoot)
	if err := os.MkdirAll(filepath.Join(data, "Profile 2"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv(claudeChromeProfileEnv, "Profile 2\n/opt/kae")

	const login = "https://claude.com/cai/oauth/authorize?state=fixture"
	const link = "https://example.com/cai/oauth/authorize"
	saved := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = saved })
	for _, tc := range []struct {
		url  string
		args []string
	}{
		{login, []string{
			"-n", "-a", "/Applications/Google Chrome.app", "--args",
			"--user-data-dir=" + data, "--profile-directory=Profile 2", login,
		}},
		{link, []string{link}},
	} {
		called := false
		runner.QueryBounded = func(_ context.Context, _ string, program string, args ...string) (string, int) {
			called = true
			if program != "/usr/bin/open" || !slices.Equal(args, tc.args) {
				t.Fatalf("opener received %q %q, want /usr/bin/open %q", program, args, tc.args)
			}
			return "", 0
		}
		if code := root([]string{tc.url}, testNewApp); code != 0 || !called {
			t.Fatalf("browser request returned %d, called = %t", code, called)
		}
	}
	runner.QueryBounded = func(context.Context, string, string, ...string) (string, int) {
		t.Fatal("invalid profile must not open any browser")
		return "", 1
	}
	t.Setenv(claudeChromeProfileEnv, "..\n/opt/kae")
	if code := root([]string{login}, testNewApp); code == 0 {
		t.Fatal("browser request accepted an invalid profile")
	}
}
