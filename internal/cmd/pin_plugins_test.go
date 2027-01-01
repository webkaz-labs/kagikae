package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

func seedPinPluginSource(t *testing.T, app *App) {
	t.Helper()
	src := filepath.Join(app.Env.Home, ".claude")
	market := filepath.Join(app.Env.Home, "market")
	checkout := filepath.Join(app.Env.Home, "checkout")
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "settings.json"), `{"enabledPlugins":{"orch-hooks@dotfiles":true}}`)
	writeFile(t, filepath.Join(market, ".claude-plugin", "marketplace.json"), fmt.Sprintf(`{"name":"dotfiles","plugins":[{"name":"orch-hooks","source":{"source":"git-subdir","url":"file://%s","path":"tools/orch/claude-plugin","ref":"main"}}]}`, checkout))
	writeFile(t, filepath.Join(src, "plugins", "known_marketplaces.json"), fmt.Sprintf(`{"dotfiles":{"source":{"source":"directory","path":%q},"installLocation":%q}}`, market, market))
	cache := filepath.Join(src, "plugins", "cache", "dotfiles", "orch-hooks", "aaaa-hash")
	writeFile(t, filepath.Join(src, "plugins", "installed_plugins.json"), fmt.Sprintf(`{"version":2,"plugins":{"orch-hooks@dotfiles":[{"scope":"user","version":"aaaa-hash","installPath":%q,"gitCommitSha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}}`, cache))
	writeFile(t, filepath.Join(cache, ".claude-plugin", "plugin.json"), `{"name":"orch-hooks"}`)
	writeFile(t, filepath.Join(cache, "hooks", "hooks.json"), `{"hooks":{}}`)
}

func TestPinPluginsPolicyAndAudit(t *testing.T) {
	app := overlayTestApp(t)
	writeFile(t, app.ConfigPath, "# keep this comment\nversion = 1\n[security]\nsecret_backend = \"file\"\n[profiles.main.accounts]\nclaude = \"main\"\n")
	captureClaude(t, app, "main", mainToken)
	chdirTemp(t)
	newApp := func(string) *App { return app }
	code, out := captureStdout(t, func() int { return cmdPinPlugins([]string{"set", "ask", "--", "orch-hooks@dotfiles"}, newApp) })
	mustExit(t, constants.ExitOK, code, out)
	mode, plugin := app.Config.PinPlugins()
	if mode != constants.PinPluginsAsk || plugin != "orch-hooks@dotfiles" {
		t.Fatalf("saved policy=%s %q", mode, plugin)
	}
	seedPinPluginSource(t, app)
	code, out, stderr := captureBoth(t, func() int { return runPin(t.Context(), app, commonOpts{Format: formatText}, "main", modeTree, true) })
	if !strings.Contains(stderr, "kae pin-plugins apply") {
		t.Fatalf("missing manual installation guidance: %q", stderr)
	}
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int { return cmdPinPlugins([]string{"status", "--json"}, newApp) })
	mustExit(t, constants.ExitOK, code, out)
	var report pinPluginsReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	if report.Mode != constants.PinPluginsAsk || report.Plugin != "orch-hooks@dotfiles" || len(report.Pins) != 1 ||
		report.Pins[0].Directory != dir || report.Pins[0].State != constants.PinPluginMissing {
		t.Fatalf("unexpected report %s", out)
	}
	tree := app.Paths.TreeDir(paths.PinID(dir), constants.ToolClaude)
	if _, err := os.Stat(filepath.Join(tree, "plugins")); !os.IsNotExist(err) {
		t.Fatalf("ask mode changed the pin's plugin registry: %v", err)
	}
	for _, step := range []struct {
		args []string
		want constants.PinPluginState
	}{
		{[]string{"apply", "--dry-run"}, constants.PinPluginMissing},
		{[]string{"apply"}, constants.PinPluginReady},
	} {
		code, out, stderr = captureBoth(t, func() int { return cmdPinPlugins(step.args, newApp) })
		mustExit(t, constants.ExitOK, code, out+stderr)
		if pins := app.pinPluginsStatus().Pins; len(pins) != 1 || pins[0].State != step.want {
			t.Fatalf("after %v got %+v, want %s", step.args, pins, step.want)
		}
	}
	code, out = captureStdout(t, func() int { return cmdPinPlugins([]string{"set", "off", "--dry-run"}, newApp) })
	mustExit(t, constants.ExitOK, code, out)
	if mode, _ := app.Config.PinPlugins(); mode != constants.PinPluginsAsk {
		t.Fatalf("dry-run changed policy to %s", mode)
	}
	code, out = captureStdout(t, func() int { return cmdPinPlugins([]string{"set", "off"}, newApp) })
	mustExit(t, constants.ExitOK, code, out)
	if mode, plugin := app.Config.PinPlugins(); mode != constants.PinPluginsOff || plugin != "" {
		t.Fatalf("off policy=%s %q", mode, plugin)
	}
}

func TestPinPluginsRejectsStalePolicySave(t *testing.T) {
	app := testApp(t, nil)
	writeConfigFile(t, app, "# keep this comment\nversion = 1\n")
	stale := testAppAtHome(app.Env.Home, nil)
	const plugin = "orch-hooks@dotfiles"
	run := func(instance *App, args ...string) (int, string, string) {
		t.Helper()
		return captureBoth(t, func() int { return cmdPinPlugins(args, func(string) *App { return instance }) })
	}
	code, out, stderr := run(app, "set", "ask", "--expected", "0:off:", "--", plugin)
	mustExit(t, constants.ExitOK, code, out+stderr)
	before := readFile(t, app.ConfigPath)
	chdirTemp(t)
	code, out, stderr = run(stale, "apply")
	mustExit(t, constants.ExitConfigConflict, code, out+stderr)
	for _, expected := range []string{"1:off:", "1:ask:other@dotfiles"} {
		code, out, stderr = run(stale, "set", "auto", "--expected", expected, "--", plugin)
		mustExit(t, constants.ExitConfigConflict, code, out+stderr)
	}
	code, out, stderr = run(stale, "set", "auto", "--expected", "0", "--", plugin)
	mustExit(t, constants.ExitConfigConflict, code, out+stderr)
	if out != "" || stderr != "kae: Claude pin plugin policy changed; run kae pin-plugins status and try again\n" {
		t.Fatalf("unexpected conflict response: stdout=%q stderr=%q", out, stderr)
	}
	if data := readFile(t, app.ConfigPath); data != before {
		t.Fatal("stale save changed the persisted policy")
	}

	for _, tt := range []struct {
		args     []string
		want     constants.PinPluginMode
		revision int64
	}{
		{[]string{"set", "auto", "--expected", "1", "--dry-run", "--", plugin}, constants.PinPluginsAsk, 1},
		{[]string{"set", "off"}, constants.PinPluginsOff, 2},
		{[]string{"set", "off", "--expected=2"}, constants.PinPluginsOff, 3},
	} {
		code, out, stderr = run(app, tt.args...)
		mustExit(t, constants.ExitOK, code, out+stderr)
		code, out, stderr = run(app, "status", "--json")
		mustExit(t, constants.ExitOK, code, out+stderr)
		var report pinPluginsReport
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		if report.Revision != tt.revision || report.Mode != tt.want {
			t.Fatalf("after %q got %s", tt.args, out)
		}
	}
	for _, expected := range []string{"-1", "9007199254740992", "", "3:off:bad@bad", "3:ask:", "3::"} {
		code, out, stderr = run(app, "set", "off", "--expected="+expected)
		mustExit(t, constants.ExitUsage, code, out+stderr)
	}
	writeConfigFile(t, app, fmt.Sprintf("version = 1\npin_plugins_revision = %d\n", config.MaxPinPluginsRevision))
	code, out, stderr = run(app, "set", "off", "--expected", "9007199254740991")
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if value := readFile(t, app.ConfigPath); !strings.Contains(value, "9007199254740991") {
		t.Fatalf("revision limit changed the policy: %q", value)
	}
}

func TestPinPluginsStatusRefusesUnverifiedFragments(t *testing.T) {
	const claimed = "# kae: mode = tree\n# kae: account.claude = main\n"
	for _, tt := range []struct {
		name   string
		create func(t *testing.T, name string)
	}{
		{"symlink", func(t *testing.T, name string) {
			target := filepath.Join(t.TempDir(), "other.toml")
			writeFile(t, target, claimed)
			if err := os.Symlink(target, name); err != nil {
				t.Fatal(err)
			}
		}},
		{"oversize", func(t *testing.T, name string) {
			writeFile(t, name, claimed+strings.Repeat("#", 1<<20))
		}},
		{"fifo", func(t *testing.T, name string) {
			if err := unix.Mkfifo(name, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := testApp(t, nil)
			dir := t.TempDir()
			if err := app.recordPinnedDir(paths.PinID(dir), dir); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, fragmentRelPath)
			if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
				t.Fatal(err)
			}
			tt.create(t, name)
			report := app.pinPluginsStatus()
			if !report.Incomplete || len(report.Pins) != 0 || report.Mode != constants.PinPluginsOff {
				t.Fatalf("audit accepted an unverified fragment: %+v", report)
			}
		})
	}
}

func TestPinPluginsAutoFollowsPrivateStores(t *testing.T) {
	app := testApp(t, nil)
	writeConfigFile(t, app, `version = 1
pin_plugins_mode = "auto"
pin_plugin = "orch-hooks@dotfiles"
[profiles.main.accounts]
claude = "main"
`)
	captureClaude(t, app, "main", mainToken)
	captureClaude(t, app, "side", sideToken)
	chdirTemp(t)
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	seedPinPluginSource(t, app)
	newApp := func(string) *App { return app }

	assertState := func(want constants.PinPluginState) {
		t.Helper()
		report := app.pinPluginsStatus()
		if len(report.Pins) != 1 || report.Pins[0].State != want {
			t.Fatalf("pin reports %+v, want state %s", report.Pins, want)
		}
	}
	code, out := captureStdout(t, func() int {
		return cmdPin(t.Context(), []string{"-i", "main", "--dry-run", "--json"}, newApp)
	})
	mustExit(t, constants.ExitOK, code, out)
	if _, err := os.Lstat(app.Paths.PinDir(paths.PinID(dir))); !os.IsNotExist(err) {
		t.Fatalf("dry-run made a pin: %v", err)
	}

	opts := commonOpts{Format: formatText}
	for range 2 {
		code, out, stderr := captureBoth(t, func() int {
			return runPin(t.Context(), app, opts, "main", modeIsolated, true)
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		assertState(constants.PinPluginReady)
	}
	mainStore, _ := app.modeStoreDir(modeIsolated, paths.PinID(dir), constants.ToolClaude, "main")
	before := readFile(t, filepath.Join(mainStore, "plugins", "installed_plugins.json"))
	code, out, stderr := captureBoth(t, func() int {
		return runRebind(t.Context(), app, opts, "claude", "side", true)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	assertState(constants.PinPluginReady)
	sideStore, _ := app.modeStoreDir(modeIsolated, paths.PinID(dir), constants.ToolClaude, "side")
	if got := readFile(t, filepath.Join(sideStore, "plugins", "installed_plugins.json")); !strings.Contains(got, sideStore) {
		t.Fatalf("new store registry points elsewhere: %s", got)
	}
	if got := readFile(t, filepath.Join(mainStore, "plugins", "installed_plugins.json")); got != before {
		t.Fatal("switch overwrote the old account's plugin registry")
	}

	// Simulate an ordinary pin that loaded auto before a different process disabled it.
	writer := testAppAtHome(app.Env.Home, nil)
	code, out, stderr = captureBoth(t, func() int {
		return cmdPinPlugins([]string{"set", "off", "--expected", "0"}, func(string) *App { return writer })
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	chdirTemp(t)
	freshDir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	code, out, stderr = captureBoth(t, func() int {
		return runPin(t.Context(), app, opts, "main", modeIsolated, true)
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if !strings.Contains(stderr, "Claude pin plugin policy changed") {
		t.Fatalf("stale auto consent was not detected: %q", stderr)
	}
	freshStore, _ := app.modeStoreDir(modeIsolated, paths.PinID(freshDir), constants.ToolClaude, "main")
	if _, err := os.Stat(filepath.Join(freshStore, "plugins")); !os.IsNotExist(err) {
		t.Fatalf("stale auto policy modified the pin plugin registry: %v", err)
	}
}
