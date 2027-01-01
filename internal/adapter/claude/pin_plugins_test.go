package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

const testPinPlugin = "orch-hooks@dotfiles"

type pinPluginFixture struct {
	home, data, store, src, market string
}

func newPinPluginFixture(t *testing.T) pinPluginFixture {
	t.Helper()
	home := t.TempDir()
	data := filepath.Join(home, ".local", "share", "kagikae")
	f := pinPluginFixture{
		home: home, data: data, store: filepath.Join(data, "isolation", "dir", "claude", "tree"),
		src: filepath.Join(home, ".claude"), market: filepath.Join(home, ".local", "state", "market"),
	}
	checkout := filepath.Join(home, ".dotfiles")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.store, 0o700); err != nil {
		t.Fatal(err)
	}
	writePinPluginFixture(t, f.market, ".claude-plugin/marketplace.json", fmt.Sprintf(
		`{"name":"dotfiles","plugins":[{"name":"orch-hooks","source":{"source":"git-subdir","url":"file://%s","path":"tools/orch/claude-plugin","ref":"main"}}]}`, checkout))
	writePinPluginFixture(t, f.src, "settings.json", `{"enabledPlugins":{"orch-hooks@dotfiles":true,"unrelated@remote":true},"env":{"TOKEN":"never-copy-this"}}`)
	writePinPluginFixture(t, f.src, "plugins/known_marketplaces.json", fmt.Sprintf(
		`{"dotfiles":{"source":{"source":"directory","path":%q},"installLocation":%q,"lastUpdated":"2026-12-22T12:00:00Z","unrelated":"never-copy-this"}}`, f.market, f.market))
	f.version(t, "aaaa-hash")
	return f
}

func (f pinPluginFixture) version(t *testing.T, version string) {
	t.Helper()
	cache := filepath.Join(f.src, "plugins", "cache", "dotfiles", "orch-hooks", version)
	writePinPluginFixture(t, f.src, "plugins/installed_plugins.json", fmt.Sprintf(
		`{"version":2,"plugins":{"orch-hooks@dotfiles":[{"scope":"user","installPath":%q,"version":%q,"gitCommitSha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","installedAt":"2026-12-22T12:00:00Z","unrelated":"never-copy-this"}]}}`, cache, version))
	writePinPluginFixture(t, cache, ".claude-plugin/plugin.json", `{"name":"orch-hooks"}`)
	writePinPluginFixture(t, cache, "hooks/hooks.json", `{"hooks":{}}`)
	writePinPluginFixture(t, cache, ".in_use", "9")
	writePinPluginFixture(t, cache, "scripts/orch-hook.sh", "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(cache, "scripts", "orch-hook.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func writePinPluginFixture(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f pinPluginFixture) state(t *testing.T, apply bool, want constants.PinPluginState) {
	t.Helper()
	have, err := NewPinPluginSeed(f.home, testPinPlugin).Apply(f.data, f.store, apply)
	if have != want || (err != nil) != (want == constants.PinPluginUnsafe) {
		t.Fatalf("state=%s, error=%v, want %s", have, err, want)
	}
}

func TestPinPluginProcessMarkers(t *testing.T) {
	f := newPinPluginFixture(t)
	const cache = "plugins/cache/dotfiles/orch-hooks/aaaa-hash"
	src := filepath.Join(f.src, cache, ".in_use")
	if err := os.Rename(src, filepath.Join(f.home, "marker")); err != nil {
		t.Fatal(err)
	}
	writePinPluginFixture(t, src, "78208", "source")
	f.state(t, true, constants.PinPluginReady)
	dst := filepath.Join(f.store, cache, ".in_use")
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatalf("copied usage directory: %v", err)
	}
	writePinPluginFixture(t, dst, "28125", "target")
	f.state(t, true, constants.PinPluginReady)
	if data, err := os.ReadFile(filepath.Join(dst, "28125")); err != nil || string(data) != "target" {
		t.Fatalf("changed local marker: %q %v", data, err)
	}
	if err := os.Rename(src, filepath.Join(f.home, "markers")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(f.home, "marker"), src); err != nil {
		t.Fatal(err)
	}
	f.state(t, false, constants.PinPluginUnsafe)
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dst, src); err != nil {
		t.Fatal(err)
	}
	f.state(t, false, constants.PinPluginUnsafe)
}

func TestPinPluginLocalSnapshot(t *testing.T) {
	f := newPinPluginFixture(t)
	writePinPluginFixture(t, f.store, "settings.json", "{/*keep-comment*/ \"theme\": \"dark\",}\n")
	f.state(t, false, constants.PinPluginMissing)
	if _, err := os.Lstat(filepath.Join(f.store, "plugins")); !os.IsNotExist(err) {
		t.Fatalf("audit created registry: %v", err)
	}
	f.state(t, true, constants.PinPluginReady)
	f.state(t, true, constants.PinPluginReady)
	settings, err := os.ReadFile(filepath.Join(f.store, "settings.json"))
	if err != nil || !strings.Contains(string(settings), "keep-comment") || !strings.Contains(string(settings), `"theme": "dark"`) ||
		strings.Contains(string(settings), "never-copy-this") || strings.Contains(string(settings), "unrelated@remote") {
		t.Fatalf("private settings: %q, %v", settings, err)
	}
	installed, err := os.ReadFile(filepath.Join(f.store, "plugins", "installed_plugins.json"))
	if err != nil || strings.Contains(string(installed), "never-copy-this") {
		t.Fatalf("private registry: %q, %v", installed, err)
	}
	var records struct {
		Plugins map[string][]pluginInstallRecord `json:"plugins"`
	}
	if err := json.Unmarshal(installed, &records); err != nil {
		t.Fatal(err)
	}
	versionRoot := filepath.Join(f.store, "plugins", "cache", "dotfiles", "orch-hooks", "aaaa-hash")
	selected := records.Plugins[testPinPlugin]
	if len(selected) != 1 || selected[0].InstallPath != versionRoot || selected[0].GitCommitSHA != strings.Repeat("a", 40) {
		t.Fatalf("install record %v", selected)
	}
	info, err := os.Stat(filepath.Join(versionRoot, "scripts", "orch-hook.sh"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("private executable: %v, %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(versionRoot, ".in_use")); !os.IsNotExist(err) {
		t.Fatalf("runtime marker copied: %v", err)
	}
	var extensions struct {
		Plugins map[string][]map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(installed, &extensions); err != nil {
		t.Fatal(err)
	}
	const unknown = `{"notes":["keep"],"priority":9007199254740993}`
	extensions.Plugins[testPinPlugin][0]["futureMetadata"] = json.RawMessage(unknown)
	extended, err := json.Marshal(extensions.Plugins[testPinPlugin])
	if err != nil {
		t.Fatal(err)
	}
	writePinPluginFixture(t, f.store, "plugins/installed_plugins.json", fmt.Sprintf(
		`{"version":2,"plugins":{%q:%s,"other@market":[{"unknown":"untouched"}]}}`, testPinPlugin, extended))
	f.version(t, "bbbb-hash")
	f.state(t, false, constants.PinPluginStale)
	f.state(t, true, constants.PinPluginReady)
	got, err := os.ReadFile(filepath.Join(f.store, "plugins", "installed_plugins.json"))
	if err != nil || !strings.Contains(string(got), unknown) ||
		!strings.Contains(string(got), `"other@market":[{"unknown":"untouched"}]`) ||
		!strings.Contains(string(got), "bbbb-hash") {
		t.Fatalf("upgrade lost private metadata or version: %q, %v", got, err)
	}
	f.state(t, false, constants.PinPluginReady)
}

func TestPinPluginRefusesMixedOrUnsafeInputs(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*testing.T, pinPluginFixture)
		state   constants.PinPluginState
	}{
		{"user disabled", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.src, "settings.json", `{"enabledPlugins":{"orch-hooks@dotfiles":false}}`)
		}, constants.PinPluginDisabled},
		{"pin disabled", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.store, "settings.json", `{"enabledPlugins":{"orch-hooks@dotfiles":false}}`)
		}, constants.PinPluginDisabled},
		{"hooks disabled", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.store, "settings.json", `{"disableAllHooks":true}`)
		}, constants.PinPluginDisabled},
		{"other marketplace enabled", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.store, "settings.json", `{"enabledPlugins":{"orch-hooks@remote":true}}`)
		}, constants.PinPluginUnsafe},
		{"pin marketplace source conflict", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.store, "settings.json", `{"extraKnownMarketplaces":{"dotfiles":{"source":{"source":"github","repo":"example/repo"}}}}`)
		}, constants.PinPluginUnsafe},
		{"shared settings", func(t *testing.T, f pinPluginFixture) {
			if err := os.Symlink(filepath.Join(f.src, "settings.json"), filepath.Join(f.store, "settings.json")); err != nil {
				t.Fatal(err)
			}
		}, constants.PinPluginUnsafe},
		{"shared plugin dir", func(t *testing.T, f pinPluginFixture) {
			if err := os.Symlink(filepath.Join(f.src, "plugins"), filepath.Join(f.store, "plugins")); err != nil {
				t.Fatal(err)
			}
		}, constants.PinPluginUnsafe},
		{"relative marketplace package", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.market, ".claude-plugin/marketplace.json",
				`{"name":"dotfiles","plugins":[{"name":"orch-hooks","source":"./orch-hooks"}]}`)
			writePinPluginFixture(t, f.market, "orch-hooks/.claude-plugin/plugin.json", `{"name":"orch-hooks"}`)
		}, constants.PinPluginUnsafe},
		{"unexpected cache payload", func(t *testing.T, f pinPluginFixture) {
			writePinPluginFixture(t, f.src, "plugins/cache/dotfiles/orch-hooks/aaaa-hash/.credentials.json", "never-copy-this")
		}, constants.PinPluginUnsafe},
		{"tampered cache symlink", func(t *testing.T, f pinPluginFixture) {
			path := filepath.Join(f.src, "plugins/cache/dotfiles/orch-hooks/aaaa-hash/scripts/extra.sh")
			if err := os.Symlink(filepath.Join(f.src, "settings.json"), path); err != nil {
				t.Fatal(err)
			}
		}, constants.PinPluginUnsafe},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPinPluginFixture(t)
			tt.prepare(t, f)
			f.state(t, true, tt.state)
			if _, err := os.Lstat(filepath.Join(f.store, "plugins", "cache", "dotfiles")); err == nil && tt.name != "shared plugin dir" {
				t.Fatal("refused application populated the pin cache")
			}
		})
	}
}

func TestPinPluginRefusesInterruptedCacheWithUnknownFile(t *testing.T) {
	f := newPinPluginFixture(t)
	cache := "plugins/cache/dotfiles/orch-hooks/aaaa-hash"
	writePinPluginFixture(t, f.store, cache+"/.claude-plugin/plugin.json", `{"name":"orch-hooks"}`)
	const marker = ".kae-secret-INTERRUPTED"
	const payload = "unpublished bytes"
	writePinPluginFixture(t, f.store, cache+"/hooks/"+marker, payload)
	f.state(t, false, constants.PinPluginUnsafe)
	f.state(t, true, constants.PinPluginUnsafe)
	cacheDir := filepath.Join(f.store, cache)
	if got, err := os.ReadFile(filepath.Join(cacheDir, "hooks", marker)); err != nil || string(got) != payload {
		t.Fatalf("temp artifact changed: %q, %v", got, err)
	}
	for _, path := range []string{filepath.Join(cacheDir, "hooks", "hooks.json"), filepath.Join(f.store, "plugins", pluginInstalled)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("refusal published %s: %v", path, err)
		}
	}
}

func TestPinPluginDoesNotOverwriteChangedMetadata(t *testing.T) {
	f := newPinPluginFixture(t)
	writePinPluginFixture(t, f.store, "settings.json", "{}\n")
	root, err := os.OpenRoot(f.store)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	settings, err := readPluginFile(root, pluginSettings, pluginMetadataLimit)
	if err != nil {
		t.Fatal(err)
	}
	writePinPluginFixture(t, f.store, "settings.json", "{\"theme\":\"dark\"}\n")
	if err := publishPluginEdit(root, pinPluginEdit{original: settings, data: []byte("{\"theme\":\"light\"}\n")}); err == nil {
		t.Fatal("concurrent settings change overwritten")
	}
	have, err := root.ReadFile(pluginSettings)
	if err != nil || !strings.Contains(string(have), "dark") {
		t.Fatalf("changed settings %q, %v", have, err)
	}
}
