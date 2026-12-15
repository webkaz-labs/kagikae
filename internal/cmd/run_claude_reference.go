package cmd

// A claude target of kae run -s runs its child alone on the account's selected
// managed login and changes no global login (docs/CLI.md § kae run Semantics).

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
// (docs/ADAPTERS.md § Claude shared-config launch); otherwise it holds the native
// lease shared. It returns the login directory, "" without a claude plan, and the
// release of what it holds.
func (app *App) adoptRunClaudeReference(ctx context.Context, opts commonOpts, plans []toolPlan, private bool) (string, func(), error) {
	for i, plan := range plans {
		if plan.Tool != constants.ToolClaude {
			continue
		}
		var dir string
		var release func()
		var err error
		if private {
			dir, release, err = app.prepareRunClaudeHome(ctx, opts, plan.Account)
		} else {
			var entry envDir
			entry, release, err = app.claudeManagedAdoption(ctx, plan.Account)
			dir = entry.dir
		}
		if err != nil {
			return "", nil, err
		}
		plans[i].Reference = dir
		plans[i] = referenceApplyPlan(plans[i])
		return dir, release, nil
	}
	return "", func() {}, nil
}

// prepareRunClaudeHome takes the leases of a shared-config launch of account,
// checks that its selected managed login signs in as the account and prepares
// the login's directory for the child; the release ends the leases.
func (app *App) prepareRunClaudeHome(ctx context.Context, opts commonOpts, account string) (string, func(), error) {
	launch, err := app.acquireClaudeLaunchLeases(ctx, account, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, claudeManagedLoginRequired(account)
	}
	if err != nil {
		return "", nil, err
	}
	native := launch.native
	sharedHome, home, err := native.selectedClaudeLoginHome(account)
	if err == nil && home == "" {
		err = claudeManagedLoginRequired(account)
	}
	if err == nil {
		err = native.checkClaudeAdoptionIdentity(ctx, account, home, claudeIdentityWithBackend)
	}
	if err == nil {
		err = native.prepareClaudeNativeHome(ctx, opts, account, sharedHome, home, launch.leases, launch.prepare, launch.parallel)
	}
	if err != nil {
		launch.release()
		return "", nil, err
	}
	return home, launch.release, nil
}

// sameLiveValues reports whether two reads of the same specs found the same values.
func sameLiveValues(a, b []artifact.Value) bool {
	return slices.EqualFunc(a, b, func(x, y artifact.Value) bool {
		return x.Present == y.Present && bytes.Equal(x.Data, y.Data)
	})
}
