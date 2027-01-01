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
	code, out = captureStdout(t, func() int { return runPin(t.Context(), app, commonOpts{Format: formatText}, "main", modeTree, true) })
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
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{"claude": "main"}}
	app.Config.PinPluginsMode = constants.PinPluginsAuto
	app.Config.PinPluginID = "orch-hooks@dotfiles"
	captureClaude(t, app, "main", mainToken)
	captureClaude(t, app, "side", sideToken)
	chdirTemp(t)
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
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
}
