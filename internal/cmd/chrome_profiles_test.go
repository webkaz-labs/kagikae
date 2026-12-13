package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

func TestChromeProfileMappingChangesOnlySelectedAccount(t *testing.T) {
	for _, tc := range []struct {
		name, config     string
		readOnly, linked bool
	}{
		{"tables", "[browser.profiles.work]\ndirectory = \"Profile 2\"\n[browser.accounts.claude]\nside = \"work\"\n[browser.accounts.codex]\nmain = \"work\" # keep codex\n", false, false},
		{"inline", "browser = {profiles = {work = {directory = \"Profile 2\"}}, accounts = {claude = {side = \"work\"}, codex = {main = \"work\"}}} # keep browser\n", false, false},
		{"dotted", "browser.profiles.work.directory = \"Profile 2\"\nbrowser.accounts.claude.side = \"work\"\nbrowser.accounts.codex.main = \"work\" # keep codex\n", false, false},
		{"linked", "[browser.profiles.work]\ndirectory = \"Profile 2\"\n[browser.accounts.claude]\nside = \"work\"\n", true, true},
		{"TOML 1.1 inline trailing comma", "browser = {profiles = {work = {directory = \"Profile 2\"}}, accounts = {claude = {side = \"work\"}}, }\n", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(home, nil)
			app.Env.GOOS = "darwin"
			path := app.ConfigPath
			if tc.linked {
				path = filepath.Join(home, "linked.toml")
				if err := os.MkdirAll(filepath.Dir(app.ConfigPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(app.ConfigPath); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if err := os.Symlink(path, app.ConfigPath); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, path, "# keep settings\n"+tc.config)
			app.Config, _, err = config.Load(app.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := account.Save(app.Paths.AccountDir("claude", "side"), account.Account{Tool: "claude", Name: "side", Identity: "you@example.com"}); err != nil {
				t.Fatal(err)
			}
			for _, directory := range []string{"Default", "Profile 2"} {
				if err := os.MkdirAll(filepath.Join(home, reloginChromeDataRoot, directory), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(t.TempDir(), filepath.Join(home, reloginChromeDataRoot, "Profile 3")); err != nil {
				t.Fatal(err)
			}
			request := []string{"claude", "side"}
			read, err := runChromeProfiles(t.Context(), app, request)
			if err != nil || read.Selection != "Profile 2" || !slices.Equal(read.Directories, []string{"Default", "Profile 2"}) {
				t.Fatalf("initial report = %+v, %v", read, err)
			}
			validateValue(t, read, "chrome_profiles_report")
			if read.MappingReadOnly != tc.readOnly {
				t.Fatalf("wrong editability: %+v", read)
			}
			if tc.readOnly {
				if _, err := runChromeProfiles(t.Context(), app, append(request, constants.ReloginChromeDedicated, read.Revision)); exitOf(err) != constants.ExitUnsafeRefused {
					t.Fatalf("read-only mapping was edited: %v", err)
				}
				if got := readFile(t, path); got != "# keep settings\n"+tc.config {
					t.Fatal("a refused write changed the config")
				}
				return
			}
			other := *app
			other.Paths.RuntimeDir = t.TempDir()
			other.ConfigPath = filepath.Join(home, "other.toml")
			if err := os.Symlink(app.ConfigPath, other.ConfigPath); err != nil {
				t.Fatal(err)
			}
			held, err := other.acquireConfigLock()
			if err != nil {
				t.Fatal(err)
			}
			_, busy := runChromeProfiles(t.Context(), app, append(request, constants.ReloginChromeDedicated, read.Revision))
			held.Release()
			if exitOf(busy) != constants.ExitLockBusy {
				t.Fatalf("write ignored the config editor lock: %v", busy)
			}
			if _, err := runChromeProfiles(t.Context(), app, append(request, "Profile 3", read.Revision)); exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("symlink accepted: %v", err)
			}
			saved, err := runChromeProfiles(t.Context(), app, append(request, "Default", read.Revision))
			if err != nil || saved.Selection != "Default" || app.reloginChromeProfile("claude", "side").Directory != "Default" {
				t.Fatalf("edited report = %+v, %v", saved, err)
			}
			if _, err := runChromeProfiles(t.Context(), app, append(request, constants.ReloginChromeDedicated, read.Revision)); exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("stale write was accepted: %v", err)
			}
			cleared, err := runChromeProfiles(t.Context(), app, append(request, constants.ReloginChromeDedicated, saved.Revision))
			if err != nil || cleared.Selection != constants.ReloginChromeDedicated || app.configuredChromeAlias("claude", "side") != "" {
				t.Fatalf("cleared report = %+v, %v", cleared, err)
			}
			if codex := app.reloginChromeProfile("codex", "main"); codex == nil || codex.Directory != "Profile 2" ||
				!strings.Contains(readFile(t, app.ConfigPath), "# keep settings") {
				t.Fatal("the other account or comment changed")
			}
		})
	}
}

func TestChromeProfileMappingRedactsConfigErrors(t *testing.T) {
	app := testAppAtHome(t.TempDir(), nil)
	app.Env.GOOS = "darwin"
	app.ConfigErr = errors.New("private-config-canary")
	_, err := runChromeProfiles(t.Context(), app, []string{"claude", "side"})
	code, stdout, stderr := captureBoth(t, func() int {
		return finish(commonOpts{Format: formatJSON}, err)
	})
	if code != constants.ExitInvalidConfig || strings.Contains(stdout+stderr, "private-config-canary") {
		t.Fatalf("unredacted result %d: %s %s", code, stdout, stderr)
	}
}
