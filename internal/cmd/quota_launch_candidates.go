package cmd

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaLaunchCandidates struct {
	EvaluatedAt time.Time                              `json:"evaluated_at"`
	Tools       reportschema.List[quotaLaunchToolPick] `json:"tools"`
}

type quotaLaunchToolPick struct {
	Tool          constants.QuotaTool                   `json:"tool"`
	Status        constants.QuotaPickStatus             `json:"status"`
	RecheckAt     time.Time                             `json:"recheck_at,omitzero"`
	RecheckTiming constants.QuotaRecheckTiming          `json:"recheck_timing,omitempty"`
	Accounts      reportschema.List[quotaLaunchAccount] `json:"accounts"`
}

type quotaLaunchAccount struct {
	Account         string                                `json:"account"`
	QuotaGeneration string                                `json:"quota_generation,omitempty"`
	Eligible        bool                                  `json:"eligible"`
	ValidUntil      time.Time                             `json:"valid_until,omitzero"`
	Source          constants.QuotaAccountSource          `json:"source"`
	ObservedAt      time.Time                             `json:"observed_at,omitzero"`
	Windows         reportschema.List[quotaAccountWindow] `json:"windows"`
	// AccountChoice is set on Claude rows with KAE_QUOTA_LAUNCH_CANDIDATES=2.
	AccountChoice *claudeCandidateChoice `json:"account_choice,omitempty"`
	quotaPickFinding
}

// A watch row can show a previous period, a secondary display view or a
// retained forecast. Keep the primary observation before any of those projections.
type quotaLaunchEvidence struct {
	capturedAt       time.Time
	credential       credentialState
	usage            usageView
	acceptedResponse bool
	rejectedRequest  bool
	// managedLogin is the selected managed login's observation, read for a
	// Claude row with a managed selection. It decides a managed_login row.
	managedLogin *claudeLoginObservation
	// ordinaryUsageDeniedAt is recomputed at each projection from the stored
	// receipt and any newer receipt of this tick.
	ordinaryUsageDeniedAt time.Time
}

// A temporary missing probe or a replaced forecast series is not recovery
// from a rejected request. Retain its scope separately for this watch.
type quotaLaunchRejection struct {
	generation string
	scope      quotaRequestScope
}

func (c *quotaCollector) recordLaunchRejection(key toolAccount, generation string, scope quotaRequestScope) {
	if !c.reportLaunchCandidates || generation == "" {
		return
	}
	if c.launchRejections == nil {
		c.launchRejections = make(map[toolAccount]quotaLaunchRejection)
	}
	c.launchRejections[key] = quotaLaunchRejection{generation: generation, scope: scope}
}

func (c *quotaCollector) observeLaunchRequestScope(key toolAccount, generation string, scope quotaRequestScope) {
	prior, rejected := c.launchRejections[key]
	if rejected && (prior.generation != generation || scope != (quotaRequestScope{}) && prior.scope != scope) {
		delete(c.launchRejections, key)
	}
}

// recordLaunchManagedLogin keeps the observation of the managed login that
// decides a managed_login row's launch candidate. It reuses an observation
// already read for the report and copies it, so later report projections of
// that observation do not change the decision. Otherwise a watch passes its
// checks, and reuse lets it take the previous tick's check.
func (app *App) recordLaunchManagedLogin(ctx context.Context, report *quotaSnapshot, row *quotaAccount, acc account.Account, checks *claudeLoginChecks, reuse bool) {
	isolated, known := report.isolatedSelections()
	if row.launchEvidence == nil || !known ||
		reloginWarningStore(string(row.Tool), row.Account, row.SharedConfigLoginAt, isolated) != constants.ReloginWarningStoreManaged {
		return
	}
	now := report.ObservedAt
	observation := row.SharedLoginObservation
	switch {
	case observation != nil:
	case checks != nil:
		observation = checks.observe(ctx, app, acc, now, reuse)
	default:
		observation = app.readClaudeLoginObservation(ctx, acc, now)
	}
	if observation != nil {
		copied := *observation
		row.launchEvidence.managedLogin = &copied
	}
}

func (c *quotaCollector) projectLaunchCandidates(report *quotaSnapshot, now time.Time) {
	if report.clockReversed || now.Before(report.ObservedAt) {
		return
	}
	for i := range report.Accounts {
		row := &report.Accounts[i]
		evidence := row.launchEvidence
		if evidence == nil {
			continue
		}
		key := toolAccount{string(row.Tool), row.Account}
		evidence.ordinaryUsageDeniedAt = time.Time{}
		if row.Tool == constants.ToolCodex {
			receipt := report.managedCodexStored[row.Account]
			if current, observed := report.managedCodexReceipts[row.Account]; observed {
				receipt = receipt.merge(current, now)
			}
			evidence.ordinaryUsageDeniedAt = receipt.ordinaryUsageDeniedAt(evidence.capturedAt, now)
		}
		prior, rejected := c.launchRejections[key]
		if !rejected {
			continue
		}
		newManagedResponse := row.Tool == constants.ToolCodex && report.managedCodexReceipts[row.Account].valid(evidence.capturedAt, now)
		if prior.generation != row.generation || evidence.acceptedResponse || newManagedResponse {
			delete(c.launchRejections, key)
		} else {
			evidence.rejectedRequest = true
		}
	}
	report.projectLaunchCandidates(now)
}

func (report *quotaSnapshot) projectLaunchCandidates(now time.Time) {
	if report.Phase != constants.QuotaPhaseComplete || report.clockReversed || now.Before(report.ObservedAt) {
		return
	}
	launch := &quotaLaunchCandidates{EvaluatedAt: now, Tools: []quotaLaunchToolPick{}}
	for _, tool := range [...]string{constants.ToolClaude, constants.ToolCodex} {
		list := quotaAccountList{Tool: constants.Must[constants.QuotaTool](tool), EvaluatedAt: now}
		for i := range report.Accounts {
			row := &report.Accounts[i]
			if string(row.Tool) != tool || row.launchEvidence == nil || !config.ValidFileName(row.Account) {
				continue
			}
			row.QuotaGeneration = ""
			if capturedAt := row.launchEvidence.capturedAt; !capturedAt.IsZero() && !capturedAt.After(report.ObservedAt) {
				row.QuotaGeneration = row.generation
			}
			list.Accounts = append(list.Accounts, report.launchAccountView(row, now))
		}
		if len(list.Accounts) == 0 {
			continue
		}
		pick := list.pick(true)
		toolPick := quotaLaunchToolPick{
			Tool: constants.Must[constants.QuotaTool](tool), Status: pick.Status, RecheckAt: pick.RecheckAt, RecheckTiming: pick.RecheckTiming,
			Accounts: make([]quotaLaunchAccount, 0, len(pick.Explanations)),
		}
		for _, row := range pick.Explanations {
			candidate := quotaLaunchAccount{
				Account: row.Account, QuotaGeneration: row.QuotaGeneration, Eligible: row.MinRemainingPercent > 0,
				Source: row.Source, ObservedAt: row.evidenceAt(), Windows: row.Windows, quotaPickFinding: row.quotaPickFinding,
			}
			if candidate.Eligible {
				candidate.ValidUntil = row.validUntil
			}
			toolPick.Accounts = append(toolPick.Accounts, candidate)
		}
		launch.Tools = append(launch.Tools, toolPick)
	}
	report.LaunchCandidates = launch
}

func (report *quotaSnapshot) launchAccountView(row *quotaAccount, now time.Time) quotaAccountView {
	evidence := row.launchEvidence
	acc := account.Account{Tool: string(row.Tool), Name: row.Account, CapturedAt: evidence.capturedAt}
	if row.QuotaGeneration == "" || row.State == constants.QuotaWatchClockReversed {
		view := newQuotaAccountView(acc, usageView{}, credentialState{}, now)
		view.QuotaGeneration, view.Status = row.QuotaGeneration, constants.QuotaStatusUnknown
		return view
	}
	credential := quotaDecisionCredential(evidence.credential, row.ReloginWarningStore, evidence.managedLogin, now)
	if evidence.rejectedRequest {
		credential.State = constants.CredentialStale
	}
	view := newQuotaAccountView(acc, evidence.usage, credential, now)
	if row.Tool == constants.ToolCodex {
		// A generation-checked App Server receipt is primary for picks even
		// when the watch uses it only as a display fallback for forecasting.
		receipt := report.managedFallback[toolAccount{string(row.Tool), row.Account}]
		if current := report.managedCodexReceipts[row.Account]; current.ReceivedAt.After(receipt.ReceivedAt) {
			receipt = current
		}
		if receipt.ReceivedAt.After(view.evidenceAt()) && receipt.valid(acc.CapturedAt, now) {
			if windows := usagelimit.Fresh(receipt.Windows, now); len(windows) > 0 {
				view = newQuotaAccountView(acc, receipt.replay(windows, now), credential, now)
			}
		}
	}
	view.QuotaGeneration = row.QuotaGeneration
	view.ordinaryUsageDeniedAt = evidence.ordinaryUsageDeniedAt
	return view
}
