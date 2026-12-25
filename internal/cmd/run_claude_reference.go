package cmd

// On macOS a claude target of kae run -s runs its child alone on the account's
// selected managed login and changes no global login (docs/CLI.md § kae run
// Semantics). Elsewhere it copies the snapshot in as every other tool does.

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// adoptRunClaudeReference resolves the claude plan's selected managed login under
// the account's native lease and checks that the login signs in as the account,
// then narrows the plan to its identity artifacts, which the run backs up. With
// private, the child runs in the login's directory, so it takes the leases of a
// shared-config launch and prepares that directory as the launch does
// (docs/ADAPTERS.md § Claude shared-config launch; the caller holds the claude
// isolation lifecycle reader); otherwise it holds the native lease shared. It
// returns the login directory, "" without a claude plan, and the release of what
// it holds. Where kae cannot enroll a managed login it adopts nothing and the
// claude plan copies its snapshot.
func (app *App) adoptRunClaudeReference(ctx context.Context, opts commonOpts, plans []toolPlan, private bool) (string, func(), error) {
	if !app.claudeManagedLoginPlatform() {
		return "", func() {}, nil
	}
	adopt := app.adoptRunClaudeLogin
	if private {
		adopt = func(ctx context.Context, account string) (string, func(), error) {
			return app.prepareRunClaudeHome(ctx, opts, account)
		}
	}
	for i, plan := range plans {
		if plan.Tool != constants.ToolClaude {
			continue
		}
		dir, release, err := adopt(ctx, plan.Account)
		if err != nil {
			return "", nil, err
		}
		plans[i].Reference = dir
		plans[i] = referenceApplyPlan(plans[i])
		return dir, release, nil
	}
	return "", func() {}, nil
}

// adoptRunClaudeLogin holds account's native lease shared and resolves its
// selected managed login, checked as a switch checks it; the release ends the lease.
func (app *App) adoptRunClaudeLogin(ctx context.Context, account string) (string, func(), error) {
	entry, release, err := app.useClaudeManagedLogin(ctx, account, false)
	if err != nil {
		return "", nil, err
	}
	unconfirmed, err := app.confirmClaudeLoginOwner(ctx, account, entry.dir)
	err = app.claudeLaunchLoginError(account, entry.dir, err)
	if err != nil {
		release()
		return "", nil, err
	}
	if !unconfirmed.Empty() {
		warnMessage(unconfirmed)
	}
	return entry.dir, release, nil
}

// prepareRunClaudeHome takes the leases of a shared-config launch of account,
// checks that its selected managed login signs in as the account and prepares
// the login's directory for the child; the release ends the leases.
func (app *App) prepareRunClaudeHome(ctx context.Context, opts commonOpts, account string) (string, func(), error) {
	launch, err := app.acquireClaudeLaunchLeases(ctx, account, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, app.claudeManagedLoginRequiredHere(ctx, account)
	}
	if err != nil {
		return "", nil, err
	}
	native := launch.native
	sharedHome, home, err := native.selectedClaudeLoginHome(account)
	if err == nil && home == "" {
		err = app.claudeManagedLoginRequiredHere(ctx, account)
	}
	if err == nil {
		err = native.checkClaudeAdoptionIdentity(ctx, account, home, claudeIdentityWithBackend)
	}
	if err == nil {
		err = native.prepareClaudeNativeHome(ctx, opts, account, sharedHome, home, launch.leases, launch.prepare, launch.parallel)
	}
	var unconfirmed message
	if err == nil {
		unconfirmed, err = native.confirmClaudeLoginOwner(ctx, account, home)
		err = native.claudeLaunchLoginError(account, home, err)
	}
	if err != nil {
		launch.release()
		return "", nil, err
	}
	if !unconfirmed.Empty() {
		warnMessage(unconfirmed)
	}
	return home, launch.release, nil
}

// sameLiveValues reports whether two reads of the same specs found the same values.
func sameLiveValues(a, b []artifact.Value) bool {
	return slices.EqualFunc(a, b, func(x, y artifact.Value) bool {
		return x.Present == y.Present && bytes.Equal(x.Data, y.Data)
	})
}
