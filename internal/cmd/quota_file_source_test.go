package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

type quotaSourceFixture struct {
	app                   *App
	tick                  *state.State
	key                   toolAccount
	home, config, auth    string
	siblingAuth, fragment string
}

const quotaSourceAuthFixture = `{"tokens":{"access_token":"synthetic-local-bearer"}}`

func newQuotaSourceFixture(t *testing.T) quotaSourceFixture {
	t.Helper()
	ambient := t.TempDir()
	app := newQuotaSourceApp(t, map[string]string{"CODEX_HOME": ambient})
	key := toolAccount{constants.ToolCodex, "main"}
	tick := state.New()
	tick.Synced = map[string]string{key.tool: key.account}
	if err := state.Save(app.Paths.StateFile(), tick); err != nil {
		t.Fatal(err)
	}
	home := app.Paths.GlobalIsolatedHomeDir(key.tool, key.account)
	f := quotaSourceFixture{
		app: app, tick: tick, key: key, home: home,
		config: filepath.Join(home, "config.toml"), auth: filepath.Join(home, "auth.json"),
		siblingAuth: filepath.Join(app.Paths.GlobalIsolatedHomeDir(key.tool, "side"), "auth.json"),
		fragment:    app.Paths.MiseGlobalFragmentFile(),
	}
	writeFile(t, f.fragment, app.renderGlobalFragment(tick)+miseHookBlock("zsh"))
	writeFile(t, f.auth, quotaSourceAuthFixture)
	writeFile(t, f.siblingAuth, `{"tokens":{"access_token":"synthetic-sibling-bearer"}}`)
	writeFile(t, filepath.Join(ambient, "auth.json"), `{"tokens":{"access_token":"synthetic-ambient-bearer"}}`)
	writeFile(t, filepath.Join(ambient, "config.toml"), "cli_auth_credentials_store = \"auto\"\n")
	return f
}

func newQuotaSourceApp(t *testing.T, env map[string]string) *App {
	t.Helper()
	app := testApp(t, env)
	app.Env.GOOS = "darwin"
	canonicalHome, err := filepath.EvalSymlinks(app.Env.Home)
	if err != nil {
		t.Fatal(err)
	}
	app.Env.Home = canonicalHome
	app.Paths = paths.Resolve(app.Env.Getenv, canonicalHome)
	return app
}

func TestQuotaFileSourceReadsOnlySelectedDefaultSharedFile(t *testing.T) {
	for _, tc := range []struct {
		name          string
		env           map[string]string
		config        string
		active        string
		synced        map[string]string
		recorded      string
		launchAccount string
		fragment      bool
		want          bool
	}{
		{name: "default path without mise config", active: "main", want: true},
		{name: "consistent completion fragment", active: "main", fragment: true, want: true},
		{name: "consistent separate isolation", active: "main", synced: map[string]string{constants.ToolClaude: "side"}, fragment: true, want: true},
		{name: "missing fragment disagrees with separate isolation", active: "main", synced: map[string]string{constants.ToolClaude: "side"}},
		{name: "inactive capture", active: "side"},
		{name: "active account changed after tick", active: "main", recorded: `{"schema_version":1,"active":{"codex":"side"}}`},
		{name: "noncanonical isolation field", active: "main", recorded: `{"schema_version":1,"active":{"codex":"main"},"Synced":{"codex":"main"}}`},
		{name: "isolated selection", active: "main", synced: map[string]string{constants.ToolCodex: "main"}, fragment: true},
		{name: "inherited custom home", active: "main", env: map[string]string{"CODEX_HOME": "custom"}},
		{name: "normal overview launched from another account", active: "main", launchAccount: "side"},
		{name: "inherited empty home", active: "main", env: map[string]string{"CODEX_HOME": ""}},
		{name: "inherited API credential", active: "main", env: map[string]string{"OPENAI_API_KEY": "fixture"}},
		{name: "inherited API origin", active: "main", env: map[string]string{"OPENAI_BASE_URL": "https://example.invalid"}},
		{name: "custom configured provider", active: "main", config: "model_provider = 'fixture'"},
		{name: "custom configured origin", active: "main", config: "chatgpt_base_url = 'https://example.invalid'"},
		{name: "profile provider override", active: "main", config: "[profiles.fixture]\nmodel_provider = 'fixture'"},
		{name: "automatic store", active: "main", config: "cli_auth_credentials_store = 'auto'"},
		{name: "explicit file store", active: "main", config: "cli_auth_credentials_store = 'file'", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := tc.env
			if tc.launchAccount != "" {
				env = make(map[string]string)
			}
			app := newQuotaSourceApp(t, env)
			read := app.readQuotaSharedCodexFile
			if tc.launchAccount != "" {
				env["CODEX_HOME"] = app.codexSharedRunHome(tc.launchAccount)
				read = app.readQuotaSelectedCodexFile
			}
			key := toolAccount{constants.ToolCodex, "main"}
			tick := state.New()
			tick.Active[key.tool], tick.Synced = tc.active, tc.synced
			if err := state.Save(app.Paths.StateFile(), tick); err != nil {
				t.Fatal(err)
			}
			if tc.recorded != "" {
				writeFile(t, app.Paths.StateFile(), tc.recorded)
			}
			if tc.fragment {
				content := miseHookBlock("zsh")
				if len(tc.synced) != 0 {
					content = app.renderGlobalFragment(&state.State{Synced: tc.synced}) + content
				}
				writeFile(t, app.Paths.MiseGlobalFragmentFile(), content)
			}
			home := filepath.Join(app.Env.Home, ".codex")
			writeFile(t, filepath.Join(home, "auth.json"), quotaSourceAuthFixture)
			if tc.config != "" {
				writeFile(t, filepath.Join(home, "config.toml"), tc.config)
			}
			quotaTestAccount(t, app, key.tool, key.account, "")
			captured, found, err := account.Load(app.Paths.AccountDir(key.tool, key.account))
			if err != nil || !found {
				t.Fatalf("load fixture capture: found=%t err=%v", found, err)
			}
			watch, err := app.acquireNamedLock("quota-history", quotaBusy)
			if err != nil {
				t.Fatal(err)
			}
			defer watch.Release()
			data, ok := read(t.Context(), tick, captured, true)
			if ok != tc.want || tc.want && string(data) != quotaSourceAuthFixture || !tc.want && len(data) != 0 {
				t.Fatalf("shared file admitted=%t, bytes=%d, want admitted=%t", ok, len(data), tc.want)
			}
		})
	}
}

func TestQuotaFileSourceResolvesSelectedOwnedFile(t *testing.T) {
	for _, storeConfig := range []string{"", "model = \"fixture\"\n", "cli_auth_credentials_store = \"file\"\n"} {
		t.Run(storeConfig, func(t *testing.T) {
			f := newQuotaSourceFixture(t)
			if storeConfig != "" {
				writeFile(t, f.config, storeConfig)
			}
			paths := []string{f.app.Paths.StateFile(), f.fragment, f.auth, f.siblingAuth}
			if storeConfig != "" {
				paths = append(paths, f.config)
			}
			before := make(map[string]string, len(paths))
			for _, path := range paths {
				before[path] = readFile(t, path)
			}
			fake := &runnertest.Fake{}
			runner.With(fake, func() {
				source, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated)
				if err != nil {
					t.Fatal(err)
				}
				payload, err := source.read(t.Context())
				if err != nil || string(payload) != quotaSourceAuthFixture {
					t.Fatalf("read selected credential = %t, %v", string(payload) == quotaSourceAuthFixture, err)
				}
			})
			if fake.Name != "" {
				t.Fatal("credential resolution ran a subprocess")
			}
			for _, path := range paths {
				if readFile(t, path) != before[path] {
					t.Fatal("credential resolution changed a fixture")
				}
			}
			if storeConfig == "" {
				if _, err := os.Lstat(f.config); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("absent config was materialized or became unreadable")
				}
			}
			if _, err := os.Lstat(f.app.Paths.LocksDir()); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("resolution materialized a lock directory")
			}
		})
	}
}

func TestQuotaFileSourceRefusesUnprovenInputs(t *testing.T) {
	tests := []struct {
		name   string
		change func(*testing.T, *quotaSourceFixture)
		err    error
	}{
		{"inactive sibling", func(_ *testing.T, f *quotaSourceFixture) { f.key.account = "side" }, quotaSourceNotSelected},
		{"no selection", func(_ *testing.T, f *quotaSourceFixture) { f.tick = nil }, quotaSourceNotSelected},
		{"shared active without isolation", func(_ *testing.T, f *quotaSourceFixture) {
			delete(f.tick.Synced, f.key.tool)
			f.tick.Active[f.key.tool] = f.key.account
		}, quotaSourceNotSelected},
		{"parent account component", func(_ *testing.T, f *quotaSourceFixture) {
			f.key.account = ".."
			f.tick.Synced[f.key.tool] = ".."
		}, quotaSourceNotSelected},
		{"state switched after tick", func(t *testing.T, f *quotaSourceFixture) {
			next := state.New()
			next.Synced = map[string]string{f.key.tool: "side"}
			if err := state.Save(f.app.Paths.StateFile(), next); err != nil {
				t.Fatal(err)
			}
			writeFile(t, f.fragment, f.app.renderGlobalFragment(next))
		}, quotaSourceBindingChanged},
		{"duplicate state fields", func(t *testing.T, f *quotaSourceFixture) {
			writeFile(t, f.app.Paths.StateFile(), `{"schema_version":1,"synced":{"codex":"side"},"synced":{"codex":"main"}}`)
		}, quotaSourceUnsafe},
		{"newer state version", func(t *testing.T, f *quotaSourceFixture) {
			writeFile(t, f.app.Paths.StateFile(), `{"schema_version":1,"state_version":4,"synced":{"codex":"main"}}`)
		}, quotaSourceUnsafe},
		{"drifted fragment", func(t *testing.T, f *quotaSourceFixture) {
			writeFile(t, f.fragment, f.app.renderGlobalFragment(&state.State{Synced: map[string]string{f.key.tool: "side"}}))
		}, quotaSourceBindingChanged},
		{"unowned fragment", func(t *testing.T, f *quotaSourceFixture) {
			writeFile(t, f.fragment, "[env]\nCODEX_HOME = \""+f.home+"\"\n")
		}, quotaSourceBindingChanged},
		{"escaped home", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Remove(f.auth); err != nil {
				t.Fatal(err)
			}
			linkQuotaSourceFixture(t, f.home, filepath.Dir(f.siblingAuth), false)
		}, quotaSourceUnsafe},
		{"escaped config", func(t *testing.T, f *quotaSourceFixture) {
			target := filepath.Join(t.TempDir(), "config.toml")
			writeFile(t, target, "cli_auth_credentials_store = \"file\"\n")
			linkQuotaSourceFixture(t, f.config, target, false)
		}, quotaSourceUnsafe},
		{"dangling config link", func(t *testing.T, f *quotaSourceFixture) {
			linkQuotaSourceFixture(t, f.config, filepath.Join(t.TempDir(), "missing"), false)
		}, quotaSourceUnsafe},
		{"escaped fragment", func(t *testing.T, f *quotaSourceFixture) {
			target := filepath.Join(t.TempDir(), "kagikae.toml")
			writeFile(t, target, readFile(t, f.fragment))
			linkQuotaSourceFixture(t, f.fragment, target, false)
		}, quotaSourceUnsafe},
		{"escaped auth", func(t *testing.T, f *quotaSourceFixture) {
			linkQuotaSourceFixture(t, f.auth, f.siblingAuth, false)
		}, quotaSourceUnsafe},
		{"auth with a hard link", func(t *testing.T, f *quotaSourceFixture) {
			linkQuotaSourceFixture(t, f.auth, f.siblingAuth, true)
		}, quotaSourceUnsafe},
		{"absent auth with ambient credential present", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Remove(f.auth); err != nil {
				t.Fatal(err)
			}
		}, quotaSourceMissing},
		{"FIFO auth", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Remove(f.auth); err != nil {
				t.Fatal(err)
			}
			if err := unix.Mkfifo(f.auth, 0o600); err != nil {
				t.Fatal(err)
			}
		}, quotaSourceUnsafe},
		{"widened auth mode", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Chmod(f.auth, 0o644); err != nil {
				t.Fatal(err)
			}
		}, quotaSourceUnsafe},
		{"oversize auth", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Truncate(f.auth, quotaSourceFileLimit+1); err != nil {
				t.Fatal(err)
			}
		}, quotaSourceTooLarge},
		{"oversize config", func(t *testing.T, f *quotaSourceFixture) {
			writeFile(t, f.config, strings.Repeat("#", quotaSourceFileLimit+1))
		}, quotaSourceTooLarge},
		{"oversize fragment", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Truncate(f.fragment, quotaSourceFileLimit+1); err != nil {
				t.Fatal(err)
			}
		}, quotaSourceTooLarge},
		{"oversize state", func(t *testing.T, f *quotaSourceFixture) {
			if err := os.Truncate(f.app.Paths.StateFile(), quotaSourceFileLimit+1); err != nil {
				t.Fatal(err)
			}
		}, quotaSourceTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newQuotaSourceFixture(t)
			tt.change(t, &f)
			source, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated)
			if err == nil {
				var data []byte
				data, err = source.read(t.Context())
				if len(data) != 0 {
					t.Fatal("read returned credential for unproven source")
				}
			}
			if !errors.Is(err, tt.err) {
				t.Fatalf("source error = %v, want %v", err, tt.err)
			}
		})
	}
}

func TestQuotaFileSourceRefusesNonFileStoreWithoutSubprocess(t *testing.T) {
	for _, tc := range []struct{ name, config string }{
		{"darwin auto", "cli_auth_credentials_store = \"auto\""},
		{"linux auto", "cli_auth_credentials_store = \"auto\""},
		{"keyring", "cli_auth_credentials_store = \"keyring\""},
		{"ephemeral", "cli_auth_credentials_store = \"ephemeral\""},
		{"empty", "cli_auth_credentials_store = \"\""},
		{"unknown", "cli_auth_credentials_store = \"unknown\""},
		{"wrong type", "cli_auth_credentials_store = 7"},
		{"mixed storage configuration", "cli_auth_credentials_store = \"file\"\n[features]\nsecret_auth_storage = true"},
		{"case shadow", "cli_auth_credentials_store = \"file\"\nCLI_AUTH_CREDENTIALS_STORE = \"keyring\""},
		{"duplicate store", "cli_auth_credentials_store = \"file\"\ncli_auth_credentials_store = \"keyring\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuotaSourceFixture(t)
			if tc.name == "linux auto" {
				f.app.Env.GOOS = "linux"
			}
			writeFile(t, f.config, tc.config+"\n")
			fake := &runnertest.Fake{}
			runner.With(fake, func() {
				if _, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated); !errors.Is(err, quotaSourceUnsupportedStore) {
					t.Fatalf("resolve error = %v, want %v", err, quotaSourceUnsupportedStore)
				}
			})
			if fake.Name != "" {
				t.Fatal("store resolution invoked a subprocess")
			}
		})
	}
}

func TestQuotaFileSourceRechecksValidatedBinding(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*testing.T, quotaSourceFixture)
	}{
		{"state", func(t *testing.T, f quotaSourceFixture) {
			next := state.New()
			next.Synced = map[string]string{f.key.tool: "side"}
			if err := state.Save(f.app.Paths.StateFile(), next); err != nil {
				t.Fatal(err)
			}
		}},
		{"fragment", func(t *testing.T, f quotaSourceFixture) {
			writeFile(t, f.fragment, f.app.renderGlobalFragment(&state.State{Synced: map[string]string{f.key.tool: "side"}}))
		}},
		{"config was missing", func(t *testing.T, f quotaSourceFixture) {
			writeFile(t, f.config, "cli_auth_credentials_store = \"keyring\"\n")
		}},
		{"config mode changed", func(t *testing.T, f quotaSourceFixture) {
			writeFile(t, f.config, "cli_auth_credentials_store = \"keyring\"\n")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newQuotaSourceFixture(t)
			if tt.name == "config mode changed" {
				writeFile(t, f.config, "cli_auth_credentials_store = \"file\"\n")
			}
			source, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated)
			if err != nil {
				t.Fatal(err)
			}
			tt.change(t, f)
			data, err := source.read(t.Context())
			if len(data) != 0 || !errors.Is(err, quotaSourceBindingChanged) {
				t.Fatalf("drifted source returned data=%t, err=%v", len(data) > 0, err)
			}
		})
	}
	f := newQuotaSourceFixture(t)
	source, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if data, err := source.read(ctx); len(data) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled source returned data=%t, err=%v", len(data) > 0, err)
	}
}

func linkQuotaSourceFixture(t *testing.T, path, target string, hard bool) {
	t.Helper()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	link := os.Symlink
	if hard {
		link = os.Link
	}
	if err := link(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestQuotaFileSourceReadCoordinatesWithStateLock(t *testing.T) {
	f := newQuotaSourceFixture(t)
	app := f.app
	quotaTestAccount(t, app, f.key.tool, f.key.account, "")
	captured, found, err := account.Load(app.Paths.AccountDir(f.key.tool, f.key.account))
	if err != nil || !found {
		t.Fatalf("load fixture capture: found=%t err=%v", found, err)
	}
	lockPath := lock.Path(app.Paths.LocksDir(), lockNameState)
	if data, ok := app.readQuotaLiveCodexFile(t.Context(), f.tick, captured, true); ok || len(data) != 0 {
		t.Error("live read proceeded without an existing state lock")
	}
	if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("live read created a lock without an existing locks directory")
	}
	watch, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Release()
	if data, ok := app.readQuotaLiveCodexFile(t.Context(), f.tick, captured, false); ok || len(data) != 0 {
		t.Error("refresh read proceeded without an existing state lock")
	}
	if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refresh created a state lock")
	}
	if data, ok := app.readQuotaLiveCodexFile(t.Context(), f.tick, captured, true); !ok || string(data) != quotaSourceAuthFixture {
		t.Error("live read could not open a state lock after a runtime reset")
	}
	if info, err := os.Lstat(lockPath); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() != 0 {
		t.Error("live read did not create an empty private state lock")
	}
	// Use the same exclusive coordination as a real state/fragment switch.
	held, err := app.acquireNamedLock(lockNameState, busyRecordingState)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if data, ok := app.readQuotaLiveCodexFile(t.Context(), f.tick, captured, true); ok || len(data) != 0 {
		t.Error("live read proceeded while the state writer held the lock")
	}
	held.Release()
	writeFile(t, lockPath, "lock-file-canary")
	data, ok := app.readQuotaLiveCodexFile(t.Context(), f.tick, captured, false)
	if !ok || string(data) != quotaSourceAuthFixture {
		t.Fatal("eligible live read could not use the idle existing state lock")
	}
	if readFile(t, lockPath) != "lock-file-canary" {
		t.Fatal("live read changed the state lock contents")
	}
	renamed := lockPath + "-original"
	if err := os.Rename(lockPath, renamed); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(renamed, lockPath); err != nil {
		t.Fatal(err)
	}
	if data, ok := app.readQuotaLiveCodexFile(t.Context(), f.tick, captured, true); ok || len(data) != 0 {
		t.Error("live read followed a redirected state lock")
	}
}

func TestQuotaFileSourceBindsCredentialOpenToConfigParent(t *testing.T) {
	f := newQuotaSourceFixture(t)
	writeFile(t, f.config, "cli_auth_credentials_store = \"file\"\n")
	source, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the directory after authorizing its file-store configuration.
	// The same pathname now identifies another directory and another backend.
	if err := os.Rename(f.home, f.home+"-previous"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.config, "cli_auth_credentials_store = \"keyring\"\n")
	writeFile(t, f.auth, "unapproved-file")
	var credential quotaSourceFile
	data, err := credential.readInParent(t.Context(), source.credentialPath, true, &source.configFile.dir)
	if len(data) != 0 || !errors.Is(err, quotaSourceBindingChanged) {
		t.Fatalf("opened a different parent after config validation: bytes=%d err=%v", len(data), err)
	}
}
