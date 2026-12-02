package overview

import "github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"

type persistentKae struct {
	binary        string
	check         func(string) error
	statuslineEnv []string
	unavailable   bool
	runner        runner.QuotaHandoff
}

// ConfigurePersistentKae binds the installed app's persistent integrations to
// the stable CLI. A missing verified path still selects the installed mode.
func (a *App) ConfigurePersistentKae(binary string, check func(string) error, statuslineEnv []string) {
	p := &persistentKae{binary: binary, check: check, statuslineEnv: statuslineEnv, unavailable: binary == "" || check == nil}
	p.runner.SetExecutableGuard(check)
	a.persistentKae = p
}

func (a *App) persistentKaeUnavailable() bool {
	return a.persistentKae != nil && a.persistentKae.unavailable
}
