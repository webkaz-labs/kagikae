package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func TestKaeRuntimeSeparatesAppAndPersistentCommands(t *testing.T) {
	const fixture = `#!/bin/sh
case "$*" in
  'relogin --automatic status --json')
    printf '%s\n' '{"schema_version":1,"status":"pending","running":false}' ;;
  'relogin --automatic status claude --json')
    printf '%s\n' '{"schema_version":1,"status":"unconfigured","running":false}' ;;
  'relogin --automatic accept --json')
    printf '%s\n' '{"schema_version":1,"status":"enabled","running":true}' ;;
  'relogin --automatic enable-first-use claude --json')
    printf '%s\n' '{"schema_version":1,"status":"active","running":false}' ;;
  *) exit 64 ;;
esac
printf '%s\n' "$0|$*|$XDG_CONFIG_HOME|$XDG_DATA_HOME|$XDG_STATE_HOME" >> "$KAE_RUNTIME_TEST_LOG"
`
	const guidance = "This feature requires a matching kae at ~/.local/bin/kae."
	const copyLabel = "Copy statusline settings"
	const enableCodex = "Enable automatic renewal"
	const enableClaude = "Enable for Claude"
	for _, mode := range []string{"paired", "linked-bin", "linked-app", "absent", "other-generation", "stale", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			log := filepath.Join(home, "calls")
			t.Setenv("KAE_RUNTIME_TEST_LOG", log)
			t.Setenv("XDG_CONFIG_HOME", home+"/inherited config")
			t.Setenv("XDG_DATA_HOME", home+"/inherited data")
			t.Setenv("XDG_STATE_HOME", home+"/inherited state")
			pin := fmt.Sprintf("%x", sha256.Sum256([]byte(fixture)))
			appBinary := filepath.Join(home, "Fixture.app", "Contents", "Helpers", "kae")
			stableBinary := filepath.Join(home, ".local", "bin", "kae")
			if mode == "explicit" {
				appBinary = filepath.Join(home, "development", "kae")
			}
			writeFixture := func(path, body string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeFixture(appBinary, fixture)
			switch mode {
			case "paired", "stale":
				writeFixture(stableBinary, fixture)
			case "linked-bin", "linked-app":
				stableBinary = appBinary
				if mode == "linked-bin" {
					stableBinary = filepath.Join(home, "executables", "kae")
					writeFixture(stableBinary, fixture)
				}
				if err := os.MkdirAll(filepath.Join(home, ".local"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(stableBinary), filepath.Join(home, ".local", "bin")); err != nil {
					t.Fatal(err)
				}
			case "other-generation":
				writeFixture(stableBinary, fixture+"# a different generation\n")
			}
			var appGuard func(string) error
			var env []string
			a := overview.NewWithHerdrCaller(false, "", false)
			t.Cleanup(a.Close)
			if mode != "explicit" {
				appGuard, err = pinnedKaeGuard(appBinary, pin)
				if err != nil {
					t.Fatal(err)
				}
				plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>KagikaeXDGConfigHome</key><string>%s/it's config</string>
<key>KagikaeXDGDataHome</key><string>%s/data</string>
<key>KagikaeXDGStateHome</key><string>%s/state</string>
</dict></plist>`, home, home, home)
				if mode == "absent" {
					plist = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict/></plist>`
				}
				if err := os.WriteFile(filepath.Join(home, "Fixture.app", "Contents", "Info.plist"), []byte(plist), 0o600); err != nil {
					t.Fatal(err)
				}
				env, err = bundledKaeRoots(appBinary)
				if err != nil {
					t.Fatal(err)
				}
				if err := applyBundledKaeRoots(env); err != nil {
					t.Fatal(err)
				}
				path, check := stableKae(home, pin)
				a.ConfigurePersistentKae(path, check, env)
			}
			if err := configureKaeOverview(a, appBinary, appGuard, false); err != nil {
				t.Fatal(err)
			}
			effectiveRoots := home + "/it's config|" + home + "/data|" + home + "/state"
			switch mode {
			case "absent":
				effectiveRoots = "||"
			case "explicit":
				effectiveRoots = home + "/inherited config|" + home + "/inherited data|" + home + "/inherited state"
			}
			queue := make(chan func(), 16)
			a.Publish = func(fn func()) { queue <- fn }
			a.Manage = func() {}
			publish := func() {
				t.Helper()
				select {
				case fn := <-queue:
					fn()
				case <-time.After(5 * time.Second):
					t.Fatal("missing renewal result")
				}
			}
			a.PresentOverview()
			publish()
			publish()
			panel := ui.NewTester(a.View, 450, 500)
			if mode == "stale" {
				writeFixture(stableBinary, fixture+"# replaced while the app was open\n")
			}
			claudeStatusBinary := appBinary
			if mode == "paired" || mode == "linked-bin" || mode == "stale" {
				claudeStatusBinary = stableBinary
			}
			wantCalls := []string{
				appBinary + "|relogin --automatic status --json|" + effectiveRoots,
				claudeStatusBinary + "|relogin --automatic status claude --json|" + effectiveRoots,
			}
			persistent := mode == "paired" || mode == "linked-bin" || mode == "explicit"
			writeBinary := stableBinary
			if mode == "explicit" {
				writeBinary = appBinary
			}
			if persistent || mode == "stale" {
				if err := panel.Click(enableCodex); err != nil {
					t.Fatal(err)
				}
				publish()
				panel.Frame()
			}
			if persistent {
				if err := panel.Click(enableClaude); err != nil {
					t.Fatal(err)
				}
				publish()
				wantCalls = append(
					wantCalls,
					writeBinary+"|relogin --automatic accept --json|"+effectiveRoots,
					writeBinary+"|relogin --automatic enable-first-use claude --json|"+effectiveRoots,
				)
			}
			// Keep the completed reports visible when Settings would normally refresh them.
			a.Publish = nil
			if err := panel.Click("Settings"); err != nil {
				t.Fatal(err)
			}
			settings := ui.NewTester(a.ManagementView, 820, 650)
			if err := settings.Click("Claude quota via statusline"); err != nil {
				t.Fatal(err)
			}
			settings.Advance(time.Second)
			if persistent {
				if !settings.HasText("On · Background watcher running") || !settings.HasText("Scheduled") {
					t.Fatalf("did not consume the v1 renewal replies: %v", settings.Texts())
				}
				if err := settings.Click(copyLabel); err != nil {
					t.Fatal(err)
				}
				var snippet struct {
					StatusLine struct{ Type, Command string }
				}
				if err := json.Unmarshal([]byte(settings.Clipboard()), &snippet); err != nil {
					t.Fatal(err)
				}
				want := "'" + writeBinary + "' statusline claude"
				if mode != "explicit" {
					want = "XDG_CONFIG_HOME='" + home + "/it'\"'\"'s config' XDG_DATA_HOME='" + home + "/data' XDG_STATE_HOME='" + home + "/state' XDG_RUNTIME_DIR='' MISE_CONFIG_DIR='' " + want
				}
				if snippet.StatusLine.Type != "command" || snippet.StatusLine.Command != want {
					t.Fatalf("unexpected statusline snippet: %s", settings.Clipboard())
				}
			} else {
				if settings.HasText(copyLabel) || !strings.Contains(strings.Join(settings.Texts(), "\n"), guidance) {
					t.Fatalf("missing stable CLI setup guidance: %v", settings.Texts())
				}
			}
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(raw)), "\n")
			slices.Sort(got)
			slices.Sort(wantCalls)
			if !slices.Equal(got, wantCalls) {
				t.Fatalf("CLI dispatch = %q, want %q", got, wantCalls)
			}
		})
	}
}
