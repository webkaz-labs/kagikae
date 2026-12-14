package cmd

// The switch's check of the target account's own credential store
// (docs/CREDENTIAL-RULES.md § Checking the switch target's account store).

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// accountStoreCheck is what a switch to a claude account found in that account's own
// credential store, which its bound directories and isolated homes read and refresh in
// place. Readers counts them. Harvested says the switch filed the store's later login into
// the snapshot.
type accountStoreCheck struct {
	State     constants.AccountStoreState `json:"state"`
	Readers   int                         `json:"readers"`
	Harvested bool                        `json:"harvested"`
}

// checkTargetAccountStore compares plan's snapshot with the copy in its account's own
// credential store, and with harvest set files a later, attributed copy into the snapshot.
// nil means nothing to report: not claude, no reader, an empty store, a copy that belongs
// to another account, or one that is neither later than the snapshot nor its own login.
//
// The store is the account's however many directories read it, so it is read once, as
// the rename's harvest reads it; attributionSource stays zero because a switch acts for no
// directory.
func (app *App) checkTargetAccountStore(ctx context.Context, be secret.Backend, plan toolPlan, harvest bool) *accountStoreCheck {
	if !rotatesSingleUse(plan.Tool) {
		return nil
	}
	credDir := app.credStoreDir(plan.Tool, plan.Account)
	if credDir == "" {
		return nil
	}
	readers, complete := app.credStoreReaders(credDir, plan.Tool)
	switch {
	case !complete:
		return &accountStoreCheck{State: constants.AccountStoreUnknown}
	case len(readers) == 0:
		return nil
	}
	check := &accountStoreCheck{Readers: len(readers)}
	dirs := bindDirs{Config: readers[0].Config, Cred: credDir}
	specs, acc, snapshot, ok := app.storeHarvestInputs(ctx, be, plan.Tool, plan.Account, dirs)
	if !ok {
		// The switch validates the snapshot itself, so this is the store's specs.
		check.State = constants.AccountStoreUnknown
		return check
	}
	found := app.assessDirCredential(ctx, be, specs, plan.Tool, plan.Account, acc, dirs, snapshot,
		attributionSource{}, readLiveCredential)
	switch {
	case found.harvest:
		check.State = constants.AccountStoreNewer
		if harvest {
			check.Harvested = app.fileHarvest(ctx, be, plan.Tool, plan.Account, acc, credDir, found.live)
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
// a `run -s` writes the live store, and refuses when one holds a later login and force is
// unset: applying it would leave the live store and the account store holding one login,
// and the first of them to refresh signs the other out. A harvested plan's Meta is
// reloaded, so a forced apply reads the snapshot just written.
func (app *App) checkTargetAccountStores(ctx context.Context, be secret.Backend, plans []toolPlan,
	harvest, force bool, remedy func(toolPlan) message,
) ([]*accountStoreCheck, error) {
	checks := make([]*accountStoreCheck, len(plans))
	for i, plan := range plans {
		check := app.checkTargetAccountStore(ctx, be, plan, harvest)
		checks[i] = check
		if check == nil || check.State != constants.AccountStoreNewer {
			continue
		}
		if !force {
			return nil, accountStoreNewerError(plan, check, harvest, remedy(plan))
		}
		if check.Harvested {
			if acc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, plan.Account)); err == nil && found {
				plans[i].Meta = acc
			}
		}
	}
	return checks, nil
}

// accountStoreNewerError is the refusal of checkTargetAccountStores. It says where the
// later login went, and the caller's way on.
func accountStoreNewerError(plan toolPlan, check *accountStoreCheck, harvested bool, remedy message) error {
	saved := msgf("a real switch saves it there first")
	switch {
	case check.Harvested:
		saved = msgf("kae saved it there")
	case harvested:
		saved = msgf("kae could not save it there")
	}
	return errf(constants.ExitUnsafeRefused,
		"%d places that read the %s/%s credential store (bound directories and isolated homes) hold a later login than snapshot %s/%s; %s, and did not copy it to the global login, because two copies of one login sign each other out when either refreshes; %s",
		check.Readers, plan.Tool, plan.Account, plan.Tool, plan.Account, saved, remedy).
		withReason(constants.SwitchReasonAccountStoreNewer)
}

// warning is what a check that did not refuse says beside the switch; a later login
// reaches here only under --force.
func (check *accountStoreCheck) warning(plan toolPlan) message {
	if check == nil {
		return message{}
	}
	switch check.State {
	case constants.AccountStoreNewer:
		return msgf("--force copies the later login of %s/%s to the global login while %d places that read its credential store hold it too; whichever refreshes first signs the others out, so give the global login a sign-in of its own: kae relogin %s %s --scope global",
			plan.Tool, plan.Account, check.Readers, plan.Tool, plan.Account)
	case constants.AccountStoreSameLogin:
		return msgf("the %s/%s credential store that %d places read holds the same login as its snapshot, so the global login and those places will share one login; whichever refreshes first signs the others out",
			plan.Tool, plan.Account, check.Readers)
	case constants.AccountStoreUnattributed:
		return msgf("the %s/%s credential store holds a later login that kae cannot attribute to that account, so the switch applies the snapshot as before",
			plan.Tool, plan.Account)
	case constants.AccountStoreUnknown:
		return msgf("kae could not check the %s/%s credential store for a later login, so the switch applies the snapshot as before",
			plan.Tool, plan.Account)
	}
	return message{}
}

// useAccountStoreRemedy is the way on from a refused `kae use`: --force, then a global
// login of the account's own once the switch has made it active.
func useAccountStoreRemedy(plan toolPlan) message {
	return msgf("to switch anyway, run: kae use %s %s --force, then give the global login a sign-in of its own: kae relogin %s %s --scope global",
		plan.Tool, plan.Account, plan.Tool, plan.Account)
}

// runAccountStoreRemedy is the way on from a refused `kae run -s`: an isolated run reads
// the account's credential store itself, so it starts on the later login without a copy.
func runAccountStoreRemedy(plan toolPlan) message {
	return msgf("to start it on that login without a copy, run: kae run -i %s %s", plan.Tool, plan.Account)
}

// withAccountStore records each plan's check on its switch result and adds its warning.
func withAccountStore(results []switchResult, plans []toolPlan, checks []*accountStoreCheck) {
	for i, check := range checks {
		if check == nil {
			continue
		}
		results[i].AccountStore = check
		if w := check.warning(plans[i]); !w.Empty() {
			results[i].Warnings = append(results[i].Warnings, w)
		}
	}
}
