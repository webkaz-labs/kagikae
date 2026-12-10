package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaAccountList struct {
	SchemaVersion int                `json:"schema_version"`
	Tool          string             `json:"tool"`
	EvaluatedAt   time.Time          `json:"evaluated_at"`
	Accounts      []quotaAccountView `json:"accounts"`
}

type quotaAccountView struct {
	StatuslineFallback *statuslineFallback         `json:"statusline_fallback,omitempty"`
	Conflicts          []usagelimit.WindowConflict `json:"window_conflicts,omitempty"`
	Account            string                      `json:"account"`
	Status             string                      `json:"status"`
	Credential         string                      `json:"credential"`
	ReloginBy          string                      `json:"relogin_by,omitempty"`
	// ReloginWarningStore names the store whose credential decides blocked.
	ReloginWarningStore    string                  `json:"relogin_warning_store,omitempty"`
	SharedLoginObservation *claudeLoginObservation `json:"shared_config_login_observation,omitempty"`
	Source                 string                  `json:"source"`
	Delivery               string                  `json:"delivery,omitempty"`
	ObservedAt             time.Time               `json:"observed_at,omitzero"`
	AppServerReceivedAt    time.Time               `json:"app_server_received_at,omitzero"`
	RecordedAt             time.Time               `json:"recorded_at,omitzero"`
	FileUpdatedAt          time.Time               `json:"file_updated_at,omitzero"`
	Windows                []quotaAccountWindow    `json:"windows"`

	QuotaGeneration       string                `json:"quota_generation,omitempty"`
	QuotaPreviousPeriods  []quotaPreviousPeriod `json:"quota_previous_periods,omitzero"`
	fiveHourReported      bool
	credentialDeadline    time.Time
	ordinaryUsageDeniedAt time.Time
}

type quotaAccountWindow struct {
	ID               string    `json:"id"`
	Minutes          int       `json:"minutes,omitempty"`
	UsedPercent      float64   `json:"used_percent"`
	RemainingPercent float64   `json:"remaining_percent"`
	ResetsAt         time.Time `json:"resets_at,omitzero"`
}

type quotaAccountPick struct {
	SchemaVersion       int                    `json:"schema_version"`
	Tool                string                 `json:"tool"`
	EvaluatedAt         time.Time              `json:"evaluated_at"`
	Status              string                 `json:"status"`
	Selected            *quotaAccountView      `json:"selected"`
	MinRemainingPercent *float64               `json:"min_remaining_percent,omitempty"`
	RecheckAt           time.Time              `json:"recheck_at,omitzero"`
	RecheckTiming       string                 `json:"recheck_timing,omitempty"`
	Explanations        []quotaPickExplanation `json:"explanations,omitzero"`
}

type quotaPickExplanation struct {
	quotaAccountView
	quotaPickFinding
}

type quotaPickFinding struct {
	Reason               string    `json:"reason"`
	MinRemainingPercent  float64   `json:"min_remaining_percent,omitempty"`
	RequiredWindows      []string  `json:"required_windows,omitempty"`
	LimitingWindow       string    `json:"limiting_window,omitempty"`
	RecheckAt            time.Time `json:"recheck_at,omitzero"`
	PermissionObservedAt time.Time `json:"permission_observed_at,omitzero"`
	validUntil           time.Time
}

var quotaPickWindows = [...]struct {
	id      string
	minutes int
}{{constants.UsageWindowFiveHour, 300}, {constants.UsageWindowSevenDay, 10080}}

func runQuotaAccountView(ctx context.Context, app *App, opts commonOpts, tool string, pick, explain bool) int {
	if tool == constants.ToolCodex {
		app.loadQuotaHandoff()
	}
	report, err := app.listQuotaAccounts(ctx, tool, pick)
	if err != nil {
		return finish(opts, err)
	}
	if pick {
		return encodeJSON(report.pick(explain))
	}
	return encodeJSON(report)
}

func (app *App) listQuotaAccounts(ctx context.Context, tool string, forPick bool) (quotaAccountList, error) {
	report := quotaAccountList{
		SchemaVersion: constants.SchemaVersion, Tool: tool, Accounts: []quotaAccountView{},
	}
	captured, err := account.ListForTool(app.Paths.AccountsDir(), tool)
	if err != nil {
		return report, l10n.Errorf("cannot read quota accounts")
	}
	captured = slices.DeleteFunc(captured, func(acc account.Account) bool {
		return acc.Tool != tool || !config.ValidFileName(acc.Name)
	})
	st, stErr := app.loadState()
	ctx = secret.WithReadCache(ctx)
	cache, _ := app.loadDisplayUsageCache(ctx)
	var previousCache usageCache
	projectPrevious := !forPick && tool == constants.ToolClaude && len(captured) != 0
	if projectPrevious {
		previousCache.Entries = slices.Clone(cache.Entries)
	}
	owners := &sharedUsageOwners{matchRecords: true}
	views, _ := app.projectQuotaLocalUsage(ctx, captured, st, app.Now().UTC(), &cache, owners, nil, configuredClaudeUsageMode(tool))
	credentials := app.capturedCredentialStates(ctx, captured)
	report.EvaluatedAt = app.Now().UTC()
	observationCtx, cancelObservation := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancelObservation()
	var history map[quotaHistoryOwner][2]quotaPreviousPeriod
	var historyReadable bool
	if projectPrevious {
		stored, err := readQuotaHistory(app.quotaHistoryFile(), report.EvaluatedAt)
		historyReadable = err == nil
		if historyReadable {
			history = previousClaudePeriods(stored.Samples, report.EvaluatedAt)
		}
	}
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		view := views[key]
		if !forPick {
			view = view.forQuotaList(report.EvaluatedAt)
		}
		saved := credentials[key]
		var store string
		var managed *claudeLoginObservation
		if stErr == nil && st != nil {
			store = reloginWarningStore(acc.Tool, acc.Name, app.claudeSharedLoginAt(ctx, acc, report.EvaluatedAt), st.Synced)
			if store == constants.ReloginWarningStoreManaged {
				managed = app.readClaudeLoginObservation(observationCtx, acc, report.EvaluatedAt).forReport(report.EvaluatedAt, false)
			}
		}
		row := newDecidedQuotaAccountView(acc, view, saved, quotaDecisionCredential(saved, store, managed, report.EvaluatedAt), report.EvaluatedAt)
		row.ReloginWarningStore, row.SharedLoginObservation = store, managed
		if acc.Tool == constants.ToolCodex {
			row.ordinaryUsageDeniedAt = cache.managedCodex[acc.Name].ordinaryUsageDeniedAt(acc.CapturedAt, report.EvaluatedAt)
		}
		if projectPrevious && !acc.CapturedAt.IsZero() && !acc.CapturedAt.After(report.EvaluatedAt) {
			generation := accountGeneration(acc.CapturedAt)
			periods := withClaudePreviousPeriods(history[quotaHistoryOwner{key, generation}], previousCache.previousClaudePeriods(acc, report.EvaluatedAt), report.EvaluatedAt)
			usage := row.displayedUsage(view)
			row.QuotaPreviousPeriods = missingPreviousClaudePeriods(periods, views[key].statuslineResets, usage, report.EvaluatedAt, false, historyReadable)
			if row.QuotaPreviousPeriods != nil {
				row.QuotaGeneration = generation
			}
		}
		report.Accounts = append(report.Accounts, row)
	}
	return report, ctx.Err()
}

func newQuotaAccountView(acc account.Account, view usageView, credential credentialState, now time.Time) quotaAccountView {
	return newDecidedQuotaAccountView(acc, view, credential, credential, now)
}

// newDecidedQuotaAccountView reports the saved credential and decides blocked
// and the candidate deadline from decision, the deciding store's credential.
func newDecidedQuotaAccountView(acc account.Account, view usageView, credential, decision credentialState, now time.Time) quotaAccountView {
	for view.managedCodexReplay && view.ObservedAt.After(now) {
		if view.appServerFallback == nil {
			view = usageView{}
			break
		}
		view = *view.appServerFallback
	}
	if view.claudeReplay != noClaudeReplay && view.ObservedAt.After(now) {
		view.Windows = nil
	}
	conflicts, _ := quotaConflictsThrough(unresolvedStatuslineConflicts(view.Conflicts, usagelimit.Fresh(view.Windows, now)), now)
	row := quotaAccountView{
		Conflicts: conflicts, Account: acc.Name, Status: constants.QuotaUnavailable, Source: constants.QuotaUnknown,
		Credential: credential.State, ReloginBy: stampOrEmpty(credential.ReloginBy),
		Windows: []quotaAccountWindow{}, credentialDeadline: decision.ReloginBy,
	}
	row.fiveHourReported = view.elapsedCodexFiveHour || slices.ContainsFunc(view.Windows, func(window usagelimit.Window) bool {
		return window.ID == constants.UsageWindowFiveHour
	})
	if f := view.statuslineFallback; f != nil && (f.ResetsAt.IsZero() || f.ResetsAt.After(now)) &&
		(view.claudeReplay == noClaudeReplay || !f.ObservedAt.After(now)) {
		row.StatuslineFallback = f
	}
	if row.Credential == "" {
		row.Credential = constants.QuotaUnknown
	}
	for _, window := range usagelimit.Fresh(view.Windows, now) {
		row.Windows = append(row.Windows, quotaAccountWindow{
			ID: window.ID, Minutes: window.Minutes, UsedPercent: window.UsedPercent,
			RemainingPercent: 100 - window.UsedPercent, ResetsAt: window.ResetsAt.UTC(),
		})
	}
	if len(row.Windows) > 0 {
		row.Delivery = view.Delivery
		row.AppServerReceivedAt = view.appServerReceiptForJSON()
		switch {
		case view.Delivery == constants.UsageDeliveryRemoteResponse:
			row.Source, row.ObservedAt = constants.UsageOriginRemote, view.ResponseAt.UTC()
		case view.Delivery == constants.UsageDeliveryCacheReplay && view.cacheOrigin == constants.UsageOriginRemote:
			row.Source, row.ObservedAt = constants.UsageOriginRemote, view.ObservedAt.UTC()
		case view.Delivery == constants.UsageDeliveryLocalFile:
			row.FileUpdatedAt = view.ObservedAt.UTC()
			switch {
			case view.statusline:
				row.Source, row.RecordedAt = constants.QuotaSourceClaudeStatusline, view.ObservedAt.UTC()
				if !view.statuslineFileAt.IsZero() {
					row.FileUpdatedAt = view.statuslineFileAt.UTC()
				}
			case acc.Tool == constants.ToolCodex:
				row.Source, row.RecordedAt = constants.QuotaSourceCodexRollout, view.RecordedAt.UTC()
			}
		case view.Delivery == constants.UsageDeliveryCacheReplay && view.cacheOrigin == constants.UsageOriginLocal:
			row.FileUpdatedAt = view.ObservedAt.UTC()
		}
		at := row.evidenceAt()
		switch {
		case at.IsZero() || at.After(now):
			row.Status = constants.QuotaUnknown
		case view.claudeReplay == historicalClaudeReplay || at.Before(acc.CapturedAt) || usageOld(at, now):
			row.Status = constants.QuotaStale
		default:
			row.Status = constants.QuotaAvailable
		}
	}
	if credential.State == constants.CredentialStale || !credential.ReloginBy.IsZero() && !credential.ReloginBy.After(now) {
		row.Credential = constants.CredentialStale
	}
	if decision.State == constants.CredentialStale || !decision.ReloginBy.IsZero() && !decision.ReloginBy.After(now) {
		row.Status = constants.QuotaBlocked
	}
	return row
}

// displayedUsage is the row's current evidence as a usage report: the row's
// windows, conflicts and fallback with the delivery of the view that supplied them.
func (row quotaAccountView) displayedUsage(view usageView) *usageJSON {
	view.claudeDisplay = nil
	usage := &usageJSON{Conflicts: row.Conflicts, StatuslineFallback: row.StatuslineFallback}
	if report := view.report(); report != nil && len(row.Windows) != 0 {
		usage.Observation, usage.windowRecordedAt = report.Observation, report.windowRecordedAt
	}
	for _, w := range row.Windows {
		usage.Windows = append(usage.Windows, usagelimit.Window{ID: w.ID, Minutes: w.Minutes, UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt})
	}
	return usage
}

func (row quotaAccountView) evidenceAt() time.Time {
	if !row.ObservedAt.IsZero() {
		return row.ObservedAt
	}
	return row.RecordedAt
}

func (report quotaAccountList) pick(explain bool) quotaAccountPick {
	pick := quotaAccountPick{
		SchemaVersion: report.SchemaVersion, Tool: report.Tool, EvaluatedAt: report.EvaluatedAt,
		Status: constants.QuotaPickNoEligibleAccount,
	}
	if explain {
		pick.Explanations = make([]quotaPickExplanation, 0, len(report.Accounts))
	}
	selected := -1
	var exhausted, unknownReset bool
	for i, row := range report.Accounts {
		decision := row.pickDecision(report.Tool, report.EvaluatedAt)
		remaining := decision.MinRemainingPercent
		if explain {
			pick.Explanations = append(pick.Explanations, quotaPickExplanation{
				quotaAccountView: row, quotaPickFinding: decision,
			})
		}
		switch decision.Reason {
		case constants.QuotaPickExhausted:
			exhausted = true
			if pick.RecheckAt.IsZero() || decision.RecheckAt.Before(pick.RecheckAt) {
				pick.RecheckAt = decision.RecheckAt
			}
		case constants.QuotaPickMissingReset:
			unknownReset = true
		}
		if remaining == 0 {
			continue
		}
		if pick.Selected == nil || remaining > *pick.MinRemainingPercent ||
			remaining == *pick.MinRemainingPercent && row.Account < pick.Selected.Account {
			selected = i
			pick.Selected = &report.Accounts[i]
			pick.MinRemainingPercent = &remaining
			pick.Status = constants.QuotaPickSelected
		}
	}
	for i := range pick.Explanations {
		row := &pick.Explanations[i]
		if row.MinRemainingPercent == 0 {
			continue
		}
		switch {
		case i == selected:
			row.Reason = constants.QuotaPickSelected
		case row.MinRemainingPercent == *pick.MinRemainingPercent:
			row.Reason = constants.QuotaPickAccountNameTiebreak
		default:
			row.Reason = constants.QuotaPickLowerHeadroom
		}
	}
	switch {
	case pick.Selected != nil:
		pick.RecheckAt = time.Time{}
	case unknownReset:
		pick.RecheckTiming = constants.QuotaPickRecheckIncomplete
	case exhausted:
		pick.RecheckTiming = constants.QuotaPickRecheckKnown
	}
	return pick
}

// pickDecision ignores a window whose reset is not after now, as the listing
// does, so a recheck time is always in the future.
func (row quotaAccountView) pickDecision(tool string, now time.Time) quotaPickFinding {
	if len(row.Conflicts) != 0 {
		return quotaPickFinding{Reason: constants.QuotaStatuslineConflict}
	}
	// Re-login remains the first action; a denial outranks reading quality.
	if !row.ordinaryUsageDeniedAt.IsZero() && row.Status != constants.QuotaBlocked {
		return quotaPickFinding{Reason: constants.QuotaPickOrdinaryUsageDenied, PermissionObservedAt: row.ordinaryUsageDeniedAt.UTC()}
	}
	if row.Status != constants.QuotaAvailable {
		return quotaPickFinding{Reason: row.Status}
	}
	windows := quotaPickWindows[:]
	if tool == constants.ToolCodex && !row.fiveHourReported {
		windows = windows[1:]
	}
	decision := quotaPickFinding{RequiredWindows: make([]string, 0, len(windows))}
	for _, want := range windows {
		decision.RequiredWindows = append(decision.RequiredWindows, want.id)
	}
	var requiredWindows [len(quotaPickWindows)]*quotaAccountWindow
	required := requiredWindows[:len(windows)]
	for i, want := range windows {
		for j, window := range row.Windows {
			if window.ID != want.id || !window.ResetsAt.IsZero() && !window.ResetsAt.After(now) {
				continue
			}
			if required[i] != nil || window.Minutes != 0 && window.Minutes != want.minutes {
				decision.Reason, decision.LimitingWindow = constants.QuotaPickInvalidRequiredWindow, want.id
				return decision
			}
			required[i] = &row.Windows[j]
		}
	}
	for i, window := range required {
		if window == nil {
			decision.Reason, decision.LimitingWindow = constants.QuotaPickMissingRequiredWindow, windows[i].id
			return decision
		}
	}
	for _, window := range required {
		if window.ResetsAt.IsZero() && !usagelimit.NotStarted(window.UsedPercent, window.ResetsAt) {
			decision.Reason, decision.LimitingWindow = constants.QuotaPickMissingReset, window.ID
			return decision
		}
	}
	decision.MinRemainingPercent = 100
	decision.validUntil = row.evidenceAt().Add(usageReadingTTL)
	if deadline := row.credentialDeadline; !deadline.IsZero() && deadline.Before(decision.validUntil) {
		decision.validUntil = deadline
	}
	for _, window := range required {
		if !window.ResetsAt.IsZero() && window.ResetsAt.Before(decision.validUntil) {
			decision.validUntil = window.ResetsAt
		}
		if window.RemainingPercent < decision.MinRemainingPercent || decision.LimitingWindow == "" {
			decision.MinRemainingPercent, decision.LimitingWindow = window.RemainingPercent, window.ID
		}
		if window.RemainingPercent == 0 && window.ResetsAt.After(decision.RecheckAt) {
			decision.RecheckAt = window.ResetsAt
		}
	}
	if decision.MinRemainingPercent == 0 {
		decision.Reason = constants.QuotaPickExhausted
	}
	return decision
}
