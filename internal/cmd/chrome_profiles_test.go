package cmd

import (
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
		name, config string
	}{
		{"tables", "[browser.profiles.work]\ndirectory = \"Profile 2\"\n[browser.accounts.claude]\nside = \"work\"\n[browser.accounts.codex]\nmain = \"work\" # keep codex\n"},
		{"inline", "browser = {profiles = {work = {directory = \"Profile 2\"}}, accounts = {claude = {side = \"work\"}, codex = {main = \"work\"}}} # keep browser\n"},
		{"dotted", "browser.profiles.work.directory = \"Profile 2\"\nbrowser.accounts.claude.side = \"work\"\nbrowser.accounts.codex.main = \"work\" # keep codex\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := testAppAtHome(home, nil)
			app.Env.GOOS = "darwin"
			writeFile(t, app.ConfigPath, "# keep settings\n"+tc.config)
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
			if _, err := runChromeProfiles(t.Context(), app, append(request, "Profile 3", read.Revision)); exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("symlink accepted: %v", err)
			}
			saved, err := runChromeProfiles(t.Context(), app, append(request, "Default", read.Revision))
			if err != nil || saved.Selection != "Default" || app.reloginChromeProfile("claude", "side").Directory != "Default" {
				t.Fatalf("edited report = %+v, %v", saved, err)
			}
			if _, err := runChromeProfiles(t.Context(), app, append(request, chromeSelectionDedicated, read.Revision)); exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("stale write was accepted: %v", err)
			}
			cleared, err := runChromeProfiles(t.Context(), app, append(request, chromeSelectionDedicated, saved.Revision))
			if err != nil || cleared.Selection != chromeSelectionDedicated || app.configuredChromeAlias("claude", "side") != "" {
				t.Fatalf("cleared report = %+v, %v", cleared, err)
			}
			if codex := app.reloginChromeProfile("codex", "main"); codex == nil || codex.Directory != "Profile 2" ||
				!strings.Contains(readFile(t, app.ConfigPath), "# keep settings") {
				t.Fatal("the other account or comment changed")
			}
		})
	}
}
