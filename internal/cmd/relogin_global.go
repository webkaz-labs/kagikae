package cmd

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// runGlobalRelogin is `kae relogin [<tool>]` outside a bound directory: it logs
// the tool's active global account in again and keeps the new login live
// (docs/CLI.md § kae relogin Semantics). It is `kae add <tool> <active>` without
// --restore — the same lock, backup, comparison, capture and attribution guard —
// with the account taken from the state rather than typed, so the one command a
// user has to remember for "my login expired" is `kae relogin <tool>` wherever they
// are. `kae add --restore` cannot do it: the previous login it puts back is this
// account's own older copy.
//
// The login flow refuses a shell carrying kae's isolation with this form's own
// remedy (errKaeIsolatedShell).
func runGlobalRelogin(ctx context.Context, app *App, opts commonOpts, absDir, explicitTool, expectedAccount string) int {
	st, err := app.loadState()
	if err != nil {
		return finish(opts, err)
	}
	tool, err := globalReloginTool(st.Active, explicitTool, app.reloginPicker(ctx, opts, st.Active))
	if err != nil {
		return finish(opts, err)
	}
	// Before any lock, backup or login, and before the ordinary sign-in
	// reminder's continuation, which would otherwise name the refused form
	// (docs/CLI.md § Recovery guidance). loginFlow checks again before its
	// locks.
	if tool == constants.ToolClaude {
		if err := app.refuseUnreadClaudeGlobalLogin(cmp.Or(expectedAccount, st.Active[tool])); err != nil {
			return finish(opts, err)
		}
	}
	pinLock, err := app.acquirePinLock(absDir)
	if err != nil {
		return finish(opts, err)
	}
	defer pinLock.Release()
	active := st.Active[tool]
	var ordinaryGeneration time.Time
	if expectedAccount == "" && tool == constants.ToolClaude && app.claudeOrdinaryObservationConsented() {
		if pending, generation, current := app.ordinaryClaudeReloginHandoff(ctx); pending != "" {
			if pending != active {
				return finish(opts, errClaudeReloginHandoffUnverified())
			}
			if !current || generation.IsZero() {
				return finish(opts, errClaudeReloginHandoffStale(active, opts.ConfigPath != ""))
			}
			expectedAccount, ordinaryGeneration = pending, generation
		}
	}
	var bound bool
	if expectedAccount == "" {
		_, bound, err = readFragmentAt(absDir)
	} else {
		_, bound, err = readReloginBinding(ctx, absDir)
		if err != nil {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot confirm the original bound credential mapping"))
		}
	}
	if err != nil {
		return finish(opts, err)
	}
	if bound {
		return finish(opts, errf(constants.ExitUnsafeRefused, "the binding changed before login; the login flow was not started"))
	}
	if expectedAccount != "" {
		if active != expectedAccount {
			return finish(opts, errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s",
				constants.ReloginScopeGlobal, tool, expectedAccount))
		}
		if app.globalStoreOverrideSet(tool) {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot confirm the global Claude store with a storage override set"))
		}
	}
	if _, found, err := account.Load(app.Paths.AccountDir(tool, active)); err != nil {
		return finish(opts, err)
	} else if !found {
		return finish(opts, errf(constants.ExitNotFound,
			"the active %s account %s/%s has no snapshot, so there is no account to log in again; to register it with the official login flow, run: kae add %s %s",
			tool, tool, active, tool, active))
	}
	if expectedAccount != "" && tool == constants.ToolClaude {
		ctx = withOrdinaryClaudeReview(ctx)
	}
	app.applyGlobalScope()
	return runLoginRequest(ctx, app, opts, loginRequest{
		tool: tool, explicitName: active, activeOnly: true, namedGlobalClaude: expectedAccount != "",
		ordinaryGeneration: ordinaryGeneration, ordinaryDir: absDir,
	})
}

func (app *App) checkOrdinaryClaudeReloginHandoff(ctx context.Context, name string, generation time.Time, explicitConfig bool) error {
	if generation.IsZero() {
		return nil
	}
	if app.claudeOrdinaryObservationConsented() {
		if current, registeredAt := app.ordinaryClaudeReloginDue(ctx); current == name && registeredAt.Equal(generation) &&
			app.claudeOrdinaryObservationConsented() {
			return nil
		}
	}
	return errClaudeReloginHandoffStale(name, explicitConfig)
}

// errClaudeReloginHandoffStale は、案内がまだ当てはまるか確かめられないときに
// Chrome を開かずに止め、同じ登録を明示して続ける既存の名前付き経路を示す。
// 確かめられない理由は不一致に限らない（読み取り失敗・同意の撤回なども含む）。
// --config を指定した呼び出しには、既定の設定を指すコマンドを出さず同じ指定を求める。
func errClaudeReloginHandoffStale(name string, explicitConfig bool) *cmdError {
	if !config.ValidFileName(name) || strings.HasPrefix(name, "-") {
		return errClaudeReloginHandoffUnverified()
	}
	if explicitConfig {
		return errf(constants.ExitUnsafeRefused,
			"Could not verify that the ordinary Claude re-login reminder still applies, so the login was not started. To sign in again as claude/%s, run kae relogin claude %s --scope global with the same --config option",
			name, name).withReason(constants.ReloginReasonUnavailable)
	}
	return errf(constants.ExitUnsafeRefused,
		"Could not verify that the ordinary Claude re-login reminder still applies, so the login was not started. To sign in again as claude/%s, run: kae relogin claude %s --scope global",
		name, name).withReason(constants.ReloginReasonUnavailable)
}

func errClaudeReloginHandoffUnverified() *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"Could not verify the ordinary Claude login for re-login. Run: kae relogin --automatic status claude").
		withReason(constants.ReloginReasonUnavailable)
}

func (app *App) checkNamedGlobalClaudeStore() error {
	dir, err := preservationFileTarget(app.realToolHome(constants.ToolClaude))
	if err != nil {
		return errNamedClaudeAuthPaths()
	}
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil || pathWithin(dir, dataRoot) {
		return errNamedClaudeAuthPaths()
	}
	if info, err := os.Stat(dir); (err == nil && !info.IsDir()) || (err != nil && !os.IsNotExist(err)) {
		return errNamedClaudeAuthPaths()
	}
	if !ordinaryClaudeAuthFiles(filepath.Join(app.Env.Home, claudeRunConfigName), dir) {
		return errNamedClaudeAuthPaths()
	}
	return nil
}

// globalReloginTool picks the tool whose active account to log in: the one named,
// or the single tool that has an active account and a login command. The
// interactive picker can resolve multiple candidates.
func globalReloginTool(active map[string]string, explicitTool string, choose reloginPicker) (string, error) {
	if explicitTool != "" {
		if loginCommand(explicitTool) == nil {
			return "", errf(constants.ExitUnsupported,
				"kae has no login command for %s, so it cannot log it in again (see docs/ADAPTERS.md)", explicitTool)
		}
		if active[explicitTool] == "" {
			return "", errf(constants.ExitNotFound,
				"no %s account is active globally, so there is no account to log in again; to register one, run: kae add %s <account>",
				explicitTool, explicitTool)
		}
		return explicitTool, nil
	}
	candidates := []string{}
	for _, tool := range constants.Tools {
		if active[tool] != "" && loginCommand(tool) != nil {
			candidates = append(candidates, tool)
		}
	}
	switch len(candidates) {
	case 0:
		return "", errf(constants.ExitNotFound,
			"no tool kae can log in has an active global account; to register one, run: kae add <tool> <account>")
	case 1:
		return candidates[0], nil
	default:
		if choose != nil {
			if tool, handled, err := choose(candidates); handled {
				return tool, err
			}
		}
		return "", errf(constants.ExitUsage,
			"%s each have an active global account; name the one to log in again; run: kae relogin <tool>",
			l10n.List(candidates)).withReason(constants.ReloginReasonToolRequired)
	}
}
