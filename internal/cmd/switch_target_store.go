package cmd

// The switch's check of the target account's own credential store
// (docs/CREDENTIAL-RULES.md § Checking the switch target's account store).

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// accountStoreCheck is what a switch to a claude account found in that account's own
// credential store, which its bound directories and isolated homes read and refresh in
// place. Readers counts them. Harvested says the snapshot holds the store's later login
// that a switch filed there: this one, or an earlier one that stopped on it.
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
		if harvest {
			check.Harvested = app.fileHarvest(ctx, be, plan.Tool, plan.Account, acc, credDir, found.live)
			if check.Harvested {
				app.markStoreHarvest(plan, (claude.Claude{}).Freshness(found.live).ExpiresAt)
			}
		}
	case found.live != nil && claude.SameRefreshToken(found.live, snapshot) && storeHarvestMatches(acc, snapshot):
		// An earlier switch harvested this login and stopped; the snapshot and the
		// store still hold it.
		check.State = constants.AccountStoreNewer
		check.Harvested = true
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
	mode accountStoreMode, remedy func(toolPlan) message,
) ([]*accountStoreCheck, error) {
	checks := make([]*accountStoreCheck, len(plans))
	for i, plan := range plans {
		check := app.checkTargetAccountStore(ctx, be, plan, mode.harvest)
		checks[i] = check
		// A reference plan copies no login, so a later one in the store stops nothing.
		if check == nil || check.State != constants.AccountStoreNewer || plan.Reference != "" {
			continue
		}
		if !mode.force {
			return nil, accountStoreNewerError(plan, check, mode.harvest, remedy(plan))
		}
		if check.Harvested {
			if acc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, plan.Account)); err == nil && found {
				plans[i].Meta = acc
			}
		}
	}
	return checks, nil
}

// accountStoreMode is how checkTargetAccountStores runs: harvest files a later login
// into the snapshot (a real switch; a dry run reads only), and force applies it anyway.
type accountStoreMode struct {
	harvest, force bool
}

// storeHarvestMatches reports whether acc's snapshot is still the login an earlier
// switch harvested and stopped on: the same access expiry and the capture time that
// harvest wrote. Any later capture moves captured_at, so the mark no longer applies.
func storeHarvestMatches(acc account.Account, snapshot []byte) bool {
	mark := acc.ClaudeStoreHarvest
	if mark == nil || mark.ExpiresAt.IsZero() || !acc.CapturedAt.Equal(mark.HarvestedAt) {
		return false
	}
	return (claude.Claude{}).Freshness(snapshot).ExpiresAt.Equal(mark.ExpiresAt)
}

// markStoreHarvest marks plan's snapshot as the harvested-and-stopped login with the
// harvested login's access expiry, or clears the mark when expiresAt is zero. The
// harvest has just written captured_at, which the mark records. A mark kae cannot write
// is a warning: the stop then holds for this run only.
func (app *App) markStoreHarvest(plan toolPlan, expiresAt time.Time) {
	dir := app.Paths.AccountDir(plan.Tool, plan.Account)
	acc, found, err := account.Load(dir)
	if err == nil && found {
		var mark *account.StoreHarvest
		if !expiresAt.IsZero() {
			mark = &account.StoreHarvest{ExpiresAt: expiresAt.UTC(), HarvestedAt: acc.CapturedAt}
		}
		if (mark == nil) != (acc.ClaudeStoreHarvest == nil) || mark != nil && !mark.Equal(*acc.ClaudeStoreHarvest) {
			acc.ClaudeStoreHarvest = mark
			err = account.Save(dir, acc)
		}
	}
	switch {
	case err == nil:
	case expiresAt.IsZero():
		warnf("kae could not clear the harvest mark of %s/%s: %v", plan.Tool, plan.Account, err)
	default:
		warnf("kae could not record the harvested login of %s/%s: %v", plan.Tool, plan.Account, err)
	}
}

// clearForcedStoreHarvests ends the stop each forced plan skipped, once the switch has
// saved its state: a switch that fails before then restores the backup and keeps it.
func (app *App) clearForcedStoreHarvests(plans []toolPlan, checks []*accountStoreCheck) {
	for i, check := range checks {
		if check != nil && check.State == constants.AccountStoreNewer && plans[i].Reference == "" {
			app.markStoreHarvest(plans[i], time.Time{})
		}
	}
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

// accountStoreNewerError is the refusal of checkTargetAccountStores. It says where the
// later login went, and the caller's way on. attempted says the switch tried to save it.
func accountStoreNewerError(plan toolPlan, check *accountStoreCheck, attempted bool, remedy message) error {
	saved := msgf("a real switch saves it there first")
	switch {
	case check.Harvested:
		saved = msgf("kae saved it there")
	case attempted:
		saved = msgf("kae could not save it there")
	}
	return errf(constants.ExitUnsafeRefused,
		"the %s/%s credential store holds a later login than snapshot %s/%s (places reading it: %d); %s, and did not copy it to the global login, because two copies of one login sign each other out when either refreshes; %s",
		plan.Tool, plan.Account, plan.Tool, plan.Account, check.Readers, saved, remedy).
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
		return msgf("--force skipped the account store check: it copies the later login of %s/%s to the global login while the places reading its credential store hold it too (%d); whichever refreshes first signs the others out, so give the global login a sign-in of its own: kae relogin %s %s --scope global",
			plan.Tool, plan.Account, check.Readers, plan.Tool, plan.Account)
	case constants.AccountStoreSameLogin:
		return msgf("the %s/%s credential store holds the same login as its snapshot (places reading it: %d), so the global login and those places will share one login; whichever refreshes first signs the others out",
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
		// Each warning describes a copy, which a reference plan does not make.
		if plans[i].Reference != "" {
			continue
		}
		if w := check.warning(plans[i]); !w.Empty() {
			results[i].Warnings = append(results[i].Warnings, w)
		}
	}
}
