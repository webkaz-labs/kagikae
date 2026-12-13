package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/integration"
)

func TestMiseSharedLoginRegistration(t *testing.T) {
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	path := app.miseSharedLoginPath()
	global := app.Paths.MiseGlobalFragmentFile()
	writeFile(t, global, "# existing integration\n")
	command := func(action string, want bool) {
		t.Helper()
		code, stdout := captureStdout(t, func() int {
			return cmdMise(t.Context(), []string{"shared-login", action, "--json"}, testNewApp)
		})
		mustExit(t, constants.ExitOK, code, stdout)
		var result struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(stdout), &result); err != nil {
			t.Fatal(err)
		}
		if result.Enabled == nil || *result.Enabled != want {
			t.Fatalf("%s: result = %s, want enabled = %t", action, stdout, want)
		}
	}
	command("status", false)
	command("enable", true)
	command("enable", true)
	command("disable", false)
	command("status", false)
	command("enable", true)
	var p uninstallPlan
	app.inspectMiseSharedLogin(&p)
	if len(p.operations) != 1 || p.operations[0].item.Action != constants.UninstallEdit {
		t.Fatalf("owned aliases were not scheduled for cleanup: %v", p.operations)
	}
	if err := app.applyUninstall(p.operations[0]); err != nil {
		t.Fatal(err)
	}
	command("status", false)
	if got := readFile(t, path); got != "" {
		t.Fatalf("alias cleanup left settings in config.local.toml: %q", got)
	}
	if got := readFile(t, global); got != "# existing integration\n" {
		t.Fatalf("alias registration changed the existing global integration: %s", got)
	}

	writeFile(t, path, miseSharedLoginStart+"\n# customized integration\n")
	for _, action := range []string{"enable", "disable"} {
		code, out := captureStdout(t, func() int {
			return cmdMise(t.Context(), []string{"shared-login", action, "--json"}, testNewApp)
		})
		mustExit(t, constants.ExitUnsafeRefused, code, out)
	}
	if got := readFile(t, path); got != miseSharedLoginStart+"\n# customized integration\n" {
		t.Fatalf("alias registration changed a customized file: %s", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(global, path); err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return cmdMise(t.Context(), []string{"shared-login", "enable", "--json"}, testNewApp)
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out)
}

func TestMiseSharedLoginMigratesWithoutWritingAliasTablesToConfD(t *testing.T) {
	for _, local := range []string{
		"[env]\nPERSONAL_SETTING = 'kept'",
		"# hand-written aliases\r\n['shell_alias'] # custom\r\nll = 'ls -la'\r\n[env]\r\nPERSONAL_SETTING = 'kept'\r\n",
		"shell_alias.ll = 'ls -la'\n[env]\nPERSONAL_SETTING = 'kept'\n",
		"description = '''example\n[shell_alias]\n'''\n[shell_alias]\nll = 'ls -la'\n[env]\nPERSONAL_SETTING = 'kept'\n",
		"[settings]\ndisable_tools = [\"shell_alias\"]\n[shell_alias]\nll = 'ls -la'\n[env]\nPERSONAL_SETTING = 'kept'\n",
		"values = [\n  [\"shell_alias\"]\n]\n[shell_alias]\nll = 'ls -la'\n[env]\nPERSONAL_SETTING = 'kept'\n",
	} {
		miseDir := t.TempDir()
		app := testApp(t, map[string]string{"MISE_CONFIG_DIR": miseDir})
		global := filepath.Join(miseDir, "config.toml")
		machine := filepath.Join(miseDir, "config.local.toml")
		confD := filepath.Join(miseDir, "conf.d")
		legacy := filepath.Join(confD, "kagikae-shared-login.toml")
		const source = "[shell_alias]\nother = 'other command'\n"
		const old = `# Managed by kae mise shared-login.
[shell_alias]
claude = "command kae run --current claude --"
codex = "command kae run --current codex --"
`
		writeFile(t, global, source)
		writeFile(t, machine, local)
		writeFile(t, legacy, old)
		ignored := filepath.Join(confD, "IGNORED.TOML")
		const ignoredContent = "[shell_alias]\ncodex = 'unloaded alias'\n"
		writeFile(t, ignored, ignoredContent)
		fragments := []struct{ pattern, name, content string }{
			{"*.toml", "kagikae.toml", "[env]\nKAE_SETTING = 'kept'\n"},
			{"*/*.toml", filepath.Join("nested", "mise.toml"), "[hooks]\n"},
		}
		for _, fragment := range fragments {
			writeFile(t, filepath.Join(confD, fragment.name), fragment.content)
		}

		for range 2 {
			if enabled, err := app.setMiseSharedLogin("enable"); err != nil || !enabled {
				t.Fatalf("enable: enabled=%v err=%v", enabled, err)
			}
		}
		if _, err := os.Lstat(legacy); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy fragment remains: %v", err)
		}
		if got := readFile(t, global); got != source {
			t.Fatalf("source-owned config changed: %q", got)
		}
		if got := readFile(t, ignored); got != ignoredContent {
			t.Fatalf("unloaded file changed: %q", got)
		}
		for _, fragment := range fragments {
			matches, err := filepath.Glob(filepath.Join(confD, fragment.pattern))
			if err != nil || len(matches) != 1 || matches[0] != filepath.Join(confD, fragment.name) {
				t.Fatalf("conf.d %s: files=%v err=%v", fragment.pattern, matches, err)
			}
			if got := readFile(t, matches[0]); got != fragment.content {
				t.Errorf("conf.d fragment %s changed: %q", fragment.name, got)
			}
		}
		var document struct {
			Aliases map[string]string `toml:"shell_alias"`
			Env     map[string]string `toml:"env"`
		}
		if _, err := toml.Decode(readFile(t, machine), &document); err != nil {
			t.Fatal(err)
		}
		if document.Aliases["claude"] != "command kae run --current claude --" ||
			document.Aliases["codex"] != "command kae run --current codex --" ||
			document.Env["PERSONAL_SETTING"] != "kept" ||
			(strings.Contains(local, "ll =") && document.Aliases["ll"] != "ls -la") {
			t.Fatalf("machine-local aliases or existing setting incorrect: %+v", document)
		}
		var p uninstallPlan
		app.inspectMiseSharedLogin(&p)
		if len(p.operations) != 1 || p.operations[0].item.Action != constants.UninstallEdit ||
			!bytes.Equal(p.operations[0].remainder, []byte(local)) {
			t.Fatalf("uninstall would change the original config: %v", p.operations)
		}
		if enabled, err := app.setMiseSharedLogin("disable"); err != nil || enabled {
			t.Fatalf("disable: enabled=%v err=%v", enabled, err)
		}
		if got := readFile(t, machine); got != local {
			t.Fatalf("disable changed the original config: %q", got)
		}
	}
}

func TestMiseSharedLoginKeepsLegacyWhenReplacementWouldExceedReadLimit(t *testing.T) {
	app := testApp(t, nil)
	local := "#" + strings.Repeat("x", integration.MaxFileBytes-1)
	writeFile(t, app.miseSharedLoginPath(), local)
	writeFile(t, app.legacyMiseSharedLoginPath(), miseSharedLoginFragment)
	if _, err := app.setMiseSharedLogin("enable"); !errors.Is(err, integration.ErrUnsafe) {
		t.Fatalf("enable above the read limit: %v", err)
	}
	if readFile(t, app.miseSharedLoginPath()) != local || readFile(t, app.legacyMiseSharedLoginPath()) != miseSharedLoginFragment {
		t.Fatal("failed migration changed files")
	}
}

func TestMiseSharedLoginRefusesToReplaceExistingAlias(t *testing.T) {
	for _, name := range []string{
		"config.local.toml", "config.toml", "config.macos.toml", "config.personal_mac.toml",
		"mise.toml", "mise.personal_mac.local.toml", "conf.d/z-user.toml", "conf.d/folder/mise.toml",
		"MISE.TOML", "CONFIG.TOML", "conf.d/folder/MISE.TOML",
	} {
		t.Run(name, func(t *testing.T) {
			miseDir := t.TempDir()
			app := testApp(t, map[string]string{"MISE_CONFIG_DIR": miseDir})
			const custom = "[shell_alias]\ncodex = 'different command'\n"
			path := filepath.Join(miseDir, name)
			writeFile(t, path, custom)
			if lower := strings.ToLower(name); name != lower {
				if _, err := os.Lstat(filepath.Join(miseDir, lower)); errors.Is(err, os.ErrNotExist) {
					t.Skip("filesystem distinguishes uppercase config names")
				}
			}
			writeFile(t, app.legacyMiseSharedLoginPath(), miseSharedLoginFragment)
			if _, err := app.setMiseSharedLogin("enable"); exitOf(err) != constants.ExitUnsafeRefused {
				t.Fatalf("enable with an existing alias: %v", err)
			}
			if got := readFile(t, path); got != custom {
				t.Fatalf("existing alias changed: %q", got)
			}
			if got := readFile(t, app.legacyMiseSharedLoginPath()); got != miseSharedLoginFragment {
				t.Fatalf("legacy registration lost after failed migration: %q", got)
			}
		})
	}
}

func TestMiseSharedLoginPreservesExistingEmptyFile(t *testing.T) {
	app := testApp(t, nil)
	path := app.miseSharedLoginPath()
	writeFile(t, path, "")
	for _, cleanup := range []string{"disable", "uninstall"} {
		if _, err := app.setMiseSharedLogin("enable"); err != nil {
			t.Fatal(err)
		}
		if cleanup == "disable" {
			if _, err := app.setMiseSharedLogin(cleanup); err != nil {
				t.Fatal(err)
			}
		} else {
			var p uninstallPlan
			app.inspectMiseSharedLogin(&p)
			if len(p.operations) != 1 || p.operations[0].item.Action != constants.UninstallEdit {
				t.Fatalf("uninstall would not retain the empty config: %v", p.operations)
			}
			if err := app.applyUninstall(p.operations[0]); err != nil {
				t.Fatal(err)
			}
		}
		if got := readFile(t, path); got != "" {
			t.Fatalf("%s changed the original empty config: %q", cleanup, got)
		}
	}
}

func TestMiseSharedLoginKeepsLegacyWhenSourceDirectoryCannotBeListed(t *testing.T) {
	miseDir := t.TempDir()
	app := testApp(t, map[string]string{"MISE_CONFIG_DIR": miseDir})
	legacy := filepath.Join(miseDir, "conf.d", "kagikae-shared-login.toml")
	writeFile(t, legacy, miseSharedLoginFragment)
	writeFile(t, filepath.Join(miseDir, "config.toml"), "[shell_alias]\ncodex = 'different command'\n")
	if err := os.Chmod(miseDir, 0o300); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(miseDir, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(miseDir); !errors.Is(err, os.ErrPermission) {
		t.Skip("file permissions do not prevent reading the directory")
	}
	if enabled, err := app.setMiseSharedLogin("enable"); enabled || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("enable with unreadable source directory: enabled=%t err=%v", enabled, err)
	}
	if _, err := os.Lstat(filepath.Join(miseDir, "config.local.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("enable replaced the unreadable source's alias: %v", err)
	}
	if got := readFile(t, legacy); got != miseSharedLoginFragment {
		t.Fatalf("enable changed the legacy fragment: %q", got)
	}
}

func TestMiseSharedLoginRetryKeepsLegacyAfterSourceAliasChange(t *testing.T) {
	miseDir := t.TempDir()
	app := testApp(t, map[string]string{"MISE_CONFIG_DIR": miseDir})
	if _, err := app.setMiseSharedLogin("enable"); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(miseDir, "conf.d", "kagikae-shared-login.toml")
	writeFile(t, legacy, miseSharedLoginFragment)
	writeFile(t, filepath.Join(miseDir, "config.toml"), "[shell_alias]\nclaude = 'different command'\n")
	if enabled, err := app.setMiseSharedLogin("enable"); enabled || exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("retry with changed source alias: enabled=%t err=%v", enabled, err)
	}
	if got := readFile(t, legacy); got != miseSharedLoginFragment {
		t.Fatalf("retry removed or changed the legacy file: %q", got)
	}
}

func TestMiseSharedLoginCannotRegisterDuringExecutableRemoval(t *testing.T) {
	app := testApp(t, nil)
	destination := filepath.Join(app.Env.Home, "kae")
	other := *app
	other.Paths.RuntimeDir = t.TempDir()
	stop := errors.New("stop after final discovery")
	_, err := app.removeUninstallExecutable(installation.Receipt{Destination: destination}, func() error {
		if _, err := other.setMiseSharedLogin("enable"); exitOf(err) != constants.ExitLockBusy {
			t.Fatalf("registration during uninstall = %v, want lock_busy", err)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("final discovery did not run: %v", err)
	}
}
