package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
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
			return CmdMise(t.Context(), []string{"shared-login", action, "--json"})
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
	if len(p.operations) != 1 || p.operations[0].item.Action != constants.UninstallRemove {
		t.Fatalf("owned aliases were not scheduled for removal: %v", p.operations)
	}
	if err := app.applyUninstall(p.operations[0]); err != nil {
		t.Fatal(err)
	}
	command("status", false)
	if got := readFile(t, global); got != "# existing integration\n" {
		t.Fatalf("alias registration changed the existing global integration: %s", got)
	}

	writeFile(t, path, "# customized integration\n")
	for _, action := range []string{"enable", "disable"} {
		code, out := captureStdout(t, func() int {
			return CmdMise(t.Context(), []string{"shared-login", action, "--json"})
		})
		mustExit(t, constants.ExitUnsafeRefused, code, out)
	}
	if got := readFile(t, path); got != "# customized integration\n" {
		t.Fatalf("alias registration changed a customized file: %s", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(global, path); err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return CmdMise(t.Context(), []string{"shared-login", "enable", "--json"})
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out)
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
