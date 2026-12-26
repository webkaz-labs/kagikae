package cmd

// The switch's check of the target account's own credential store
// (docs/CREDENTIAL-RULES.md § Checking the switch target's account store).

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// accountStoreCheck is what a switch to a claude account found in that account's own
// credential store, which its bound directories and isolated homes read and refresh in
// place. Readers counts them. Harvested says this switch filed the store's later login
// into the snapshot.
type accountStoreCheck struct {
	State     constants.AccountStoreState `json:"state"`
	Readers   int                         `json:"readers"`
	Harvested bool                        `json:"harvested"`
}

// checkTargetAccountStore compares plan's snapshot with the copy in its account's own
// credential store, and with harvest set files a later, attributed copy into the snapshot.
// nil means nothing to report: not claude, a platform without managed logins, no
// reader, an empty store, a copy that belongs to another account, or one that is
// neither later than the snapshot nor its own login.
//
// The store is the account's however many directories read it, so it is read once, as
// the rename's harvest reads it; attributionSource stays zero because a switch acts for no
// directory.
func (app *App) checkTargetAccountStore(ctx context.Context, be secret.Backend, plan toolPlan, harvest bool) *accountStoreCheck {
	if !rotatesSingleUse(plan.Tool) {
		return nil
	}
	// Where kae cannot enroll a managed login a claude switch and run -s copy the
	// snapshot into the global login, so filing the store's login into it would leave
	// two live copies of one login.
	if plan.Tool == constants.ToolClaude && !app.claudeManagedLoginPlatform() {
		return nil
	}
	dirs, readers, complete := app.accountStoreDirs(plan.Tool, plan.Account)
	switch {
	case dirs.Cred == "":
		return nil
	case !complete:
		return &accountStoreCheck{State: constants.AccountStoreUnknown}
	case readers == 0:
		return nil
	}
	credDir := dirs.Cred
	check := &accountStoreCheck{Readers: readers}
	specs, acc, snapshot, ok := app.storeHarvestInputs(ctx, be, plan.Tool, plan.Account, dirs)
	if !ok {
		// The switch validates the snapshot itself, so this is the store's specs.
		check.State = constants.AccountStoreUnknown
		return check
	}
	found := app.assessDirCredential(ctx, be, specs, plan.Tool, plan.Account, acc, dirs, snapshot,
		attributionSource{}, readLiveCredential)
	switch {
	case found.harvest && (claude.Claude{}).CompareOwner(snapshot, found.live) == adapter.OwnerDifferent:
		// The readers' identity cache can be a label kae wrote at a bind; the credential's
		// own owner, where both copies record one, must agree as well.
		check.State = constants.AccountStoreUnattributed
	case found.harvest:
		check.State = constants.AccountStoreNewer
		if !harvest {
			return check
		}
		saved, result, _ := app.fileHarvest(ctx, be, plan.Tool, plan.Account, acc, credDir, found.live)
		check.Harvested = result == snapshotSaved
		if result == snapshotAlreadyLater {
			// Another kae saved a login at least as late meanwhile.
			if !claude.SameRefreshToken(found.live, saved) {
				return nil
			}
			check.State = constants.AccountStoreSameLogin
		}
	case found.refused.Conflicting || found.refused.ForeignToReaders:
		// Another account's login: copying this account's snapshot leaves it alone.
		return nil
	case found.refused.Ordered:
		check.State = constants.AccountStoreUnattributed
	case !found.refused.Why.Empty():
		check.State = constants.AccountStoreUnknown
	case found.live != nil && claude.SameRefreshToken(found.live, snapshot):
		check.State = constants.AccountStoreSameLogin
	default:
		return nil
	}
	return check
}

// checkTargetAccountStores runs checkTargetAccountStore for each plan before a switch or
// a `run -s` acts. Nothing stops on what it finds: no claude route copies the snapshot to
// the global login (docs/CREDENTIAL-RULES.md § Checking the switch target's account store).
func (app *App) checkTargetAccountStores(ctx context.Context, be secret.Backend, plans []toolPlan, harvest bool) []*accountStoreCheck {
	checks := make([]*accountStoreCheck, len(plans))
	for i, plan := range plans {
		checks[i] = app.checkTargetAccountStore(ctx, be, plan, harvest)
	}
	return checks
}

// accountStoreDirs is the account's own credential store and the config dir of one of
// its readers, which dirSpecs resolves the artifacts against, with the number of readers
// and whether kae could enumerate all of them. An empty Cred is a tool with no store.
func (app *App) accountStoreDirs(tool, accountName string) (dirs bindDirs, readers int, complete bool) {
	credDir := app.credStoreDir(tool, accountName)
	if credDir == "" {
		return bindDirs{}, 0, true
	}
	found, complete := app.credStoreReaders(credDir, tool)
	dirs.Cred = credDir
	if len(found) > 0 {
		dirs.Config = found[0].Config
	}
	return dirs, len(found), complete
}

// withAccountStore records each plan's check on its switch result.
func withAccountStore(results []switchResult, checks []*accountStoreCheck) {
	for i, check := range checks {
		if check != nil {
			results[i].AccountStore = check
		}
	}
}
