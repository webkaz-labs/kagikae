package cmd

// A claude target of kae run -s runs its child alone on the account's selected
// managed login and changes no global login (docs/CLI.md § kae run Semantics).

import (
	"bytes"
	"context"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// adoptRunClaudeReference takes the shared native lease of the claude plan's
// account, resolves its selected managed login under it and checks that the login
// signs in as the account, then narrows the plan to its identity artifacts: the
// only part of the global state the run backs up and may write back. It returns
// the login directory, "" without a claude plan, and the release of the lease.
func (app *App) adoptRunClaudeReference(ctx context.Context, plans []toolPlan) (string, func(), error) {
	for i, plan := range plans {
		if plan.Tool != constants.ToolClaude {
			continue
		}
		entry, release, err := app.claudeManagedAdoption(ctx, plan.Account)
		if err != nil {
			return "", nil, err
		}
		plans[i].Reference = entry.dir
		plans[i] = referenceApplyPlan(plans[i])
		return entry.dir, release, nil
	}
	return "", func() {}, nil
}

// sameLiveValues reports whether two reads of the same specs found the same values.
func sameLiveValues(a, b []artifact.Value) bool {
	return slices.EqualFunc(a, b, func(x, y artifact.Value) bool {
		return x.Present == y.Present && bytes.Equal(x.Data, y.Data)
	})
}
