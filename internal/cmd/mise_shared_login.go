package cmd

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/integration"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

const (
	miseSharedLoginSynopsis = "mise shared-login enable|disable|status"
	miseSharedLoginFragment = `# Managed by kae mise shared-login.
[shell_alias]
claude = "command kae run --current claude --"
codex = "command kae run --current codex --"
`
)

func (app *App) miseSharedLoginPath() string {
	return filepath.Join(filepath.Dir(app.Paths.MiseGlobalFragmentFile()), "kagikae-shared-login.toml")
}

// Serialize registration and executable removal against the directory that
// owns the fragment, including when callers use different runtime roots.
func (app *App) acquireMiseSharedLogin() (*lock.Lock, error) {
	dir := filepath.Dir(app.miseSharedLoginPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	file, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	held, err := lock.AcquireFile(file)
	if errors.Is(err, lock.ErrBusy) {
		return nil, errf(constants.ExitLockBusy, "another kae process is updating this integration; retry shortly")
	}
	return held, err
}

func (app *App) inspectMiseSharedLogin(p *uninstallPlan) {
	p.inspectFile(constants.UninstallShellAliases, app.miseSharedLoginPath(), "", func(content string) ([]byte, bool) {
		return nil, content == miseSharedLoginFragment
	})
}

func cmdMiseSharedLogin(args []string) int {
	flags, actions := splitArgs(args)
	opts, ok := parseCommon("mise shared-login", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(actions) != 1 {
		return finish(opts, errf(constants.ExitUsage, miseSharedLoginSynopsis))
	}
	action := actions[0]
	if action != "enable" && action != "disable" && action != "status" {
		return finish(opts, errf(constants.ExitUsage, miseSharedLoginSynopsis))
	}
	app := newApp(opts.ConfigPath)
	enabled, err := app.setMiseSharedLogin(action)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(struct {
			SchemaVersion int  `json:"schema_version"`
			Enabled       bool `json:"enabled"`
		}{SchemaVersion: constants.SchemaVersion, Enabled: enabled})
	}
	if enabled {
		reportf("The mise shared login registration is enabled.")
	} else {
		reportf("The mise shared login registration is disabled.")
	}
	return constants.ExitOK
}

func (app *App) setMiseSharedLogin(action string) (bool, error) {
	if action != "status" {
		lock, err := app.acquireMiseSharedLogin()
		if err != nil {
			return false, err
		}
		defer lock.Release()
	}
	path := app.miseSharedLoginPath()
	file, err := integration.Read(path)
	if err != nil {
		return false, err
	}
	if file.Exists && string(file.Content) != miseSharedLoginFragment {
		return false, errf(constants.ExitUnsafeRefused, "the mise shared login integration has been customized")
	}
	switch {
	case action == "status":
		return file.Exists, nil
	case action == "disable":
		return false, file.Apply(nil)
	case file.Exists:
		return true, nil
	}
	// Uninstall holds the registration lock through executable removal.
	executable, err := os.Executable()
	if err != nil {
		return false, err
	}
	info, err := os.Stat(executable)
	if err != nil || !info.Mode().IsRegular() {
		return false, errf(constants.ExitUnsafeRefused, "the kae executable is no longer available")
	}
	if err := patch.WriteFileAtomicNew(path, []byte(miseSharedLoginFragment), 0o644); err != nil {
		return false, err
	}
	return true, nil
}
