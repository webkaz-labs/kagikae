package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaAccountList struct {
	SchemaVersion int                                 `json:"schema_version"`
	Tool          constants.QuotaTool                 `json:"tool"`
	EvaluatedAt   time.Time                           `json:"evaluated_at"`
	Accounts      reportschema.List[quotaAccountView] `json:"accounts"`
}

type quotaAccountView struct {
	StatuslineFallback *statuslineFallback          `json:"statusline_fallback,omitempty"`
	Conflicts          []usagelimit.WindowConflict  `json:"window_conflicts,omitempty"`
	Account            string                       `json:"account"`
	Status             constants.QuotaAccountStatus `json:"status"`
	Credential         constants.QuotaCredential    `json:"credential"`
	ReloginBy          string                       `json:"relogin_by,omitempty"`
	// ReloginWarningStore names the store whose credential decides blocked.
	ReloginWarningStore    constants.ReloginWarningStore         `json:"relogin_warning_store,omitempty"`
	SharedLoginObservation *claudeLoginObservation               `json:"shared_config_login_observation,omitempty"`
	Source                 constants.QuotaAccountSource          `json:"source"`
	Delivery               constants.UsageDelivery               `json:"delivery,omitempty"`
	ObservedAt             time.Time                             `json:"observed_at,omitzero"`
	AppServerReceivedAt    time.Time                             `json:"app_server_received_at,omitzero"`
	RecordedAt             time.Time                             `json:"recorded_at,omitzero"`
	FileUpdatedAt          time.Time                             `json:"file_updated_at,omitzero"`
	Windows                reportschema.List[quotaAccountWindow] `json:"windows"`

	QuotaGeneration      string                `json:"quota_generation,omitempty"`
	QuotaPreviousPeriods []quotaPreviousPeriod `json:"quota_previous_periods,omitzero"`
	// AccountChoice is set on the Claude rows of a pick
	// (addClaudeCandidateChoices).
	AccountChoice *claudeCandidateChoice `json:"account_choice,omitempty"`
	// Credits and StopKind come from the response that supplied Windows
	// (docs/CLI.md § kae quota Semantics).
	Credits               constants.QuotaCredits  `json:"credits"`
	StopKind              constants.QuotaStopKind `json:"stop_kind,omitempty"`
	codexRateLimit        codexRateLimitState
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

func makeQuotaAccountWindow(window usagelimit.Window) quotaAccountWindow {
	return quotaAccountWindow{
		ID: window.ID, Minutes: window.Minutes, UsedPercent: window.UsedPercent,
		RemainingPercent: 100 - window.UsedPercent, ResetsAt: window.ResetsAt.UTC(),
	}
}

type quotaAccountPick struct {
	SchemaVersion       int                          `json:"schema_version"`
	Tool                constants.QuotaTool          `json:"tool"`
	EvaluatedAt         time.Time                    `json:"evaluated_at"`
	Status              constants.QuotaPickStatus    `json:"status"`
	Selected            *quotaAccountView            `json:"selected"`
	MinRemainingPercent *float64                     `json:"min_remaining_percent,omitempty"`
	RecheckAt           time.Time                    `json:"recheck_at,omitzero"`
	RecheckTiming       constants.QuotaRecheckTiming `json:"recheck_timing,omitempty"`
	Explanations        []quotaPickExplanation       `json:"explanations,omitzero"`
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
	ctx = secret.EnsureReadCache(ctx)
	report, err := app.listQuotaAccounts(ctx, tool, pick)
	if err != nil {
		return finish(opts, err)
	}
	if pick {
		result := report.pick(explain)
		result.addClaudeCandidateChoices(ctx, app)
		return encodeJSON(result)
	}
	return encodeJSON(report)
}

func (app *App) listQuotaAccounts(ctx context.Context, tool string, forPick bool) (quotaAccountList, error) {
	report := quotaAccountList{
		SchemaVersion: constants.SchemaVersion, Tool: constants.Must[constants.QuotaTool](tool), Accounts: []quotaAccountView{},
	}
	captured, err := account.ListForTool(app.Paths.AccountsDir(), tool)
	if err != nil {
		return report, l10n.Errorf("cannot read quota accounts")
	}
	captured = slices.DeleteFunc(captured, func(acc account.Account) bool {
		return acc.Tool != tool || !config.ValidFileName(acc.Name)
	})
	st, stErr := app.loadState()
	ctx = secret.EnsureReadCache(ctx)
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
	var history map[quotaHistoryOwner][2]quotaPreviousPeriod
	var historyReadable bool
	if projectPrevious {
		stored, err := readQuotaHistory(app.quotaHistoryFile(), report.EvaluatedAt)
		historyReadable = err == nil
		if historyReadable {
			history = previousClaudePeriods(stored.Samples, report.EvaluatedAt)
		}
	}
	observationCtx, cancelObservation := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancelObservation()
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		view := views[key]
		if !forPick {
			view = view.forQuotaList(report.EvaluatedAt)
		}
		saved := credentials[key]
		var store constants.ReloginWarningStore
		var managed *claudeLoginObservation
		if stErr == nil && st != nil {
			store, managed = app.managedLoginCredential(ctx, observationCtx, acc, report.EvaluatedAt, st.Synced)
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
		Conflicts: conflicts, Account: acc.Name, Status: constants.QuotaStatusUnavailable, Source: constants.QuotaSourceUnknown,
		Credential: constants.Must[constants.QuotaCredential](string(credential.State)), ReloginBy: stampOrEmpty(credential.ReloginBy),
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
		row.Credential = constants.QuotaCredentialUnknown
	}
	for _, window := range usagelimit.Fresh(view.Windows, now) {
		row.Windows = append(row.Windows, makeQuotaAccountWindow(window))
	}
	if len(row.Windows) > 0 {
		row.codexRateLimit = view.codexRateLimit
		row.Delivery = view.Delivery
		row.AppServerReceivedAt = view.appServerReceiptForJSON()
		switch {
		case view.Delivery == constants.UsageDeliveryRemoteResponse:
			row.Source, row.ObservedAt = constants.QuotaSourceRemote, view.ResponseAt.UTC()
		case view.Delivery == constants.UsageDeliveryCacheReplay && view.cacheOrigin == constants.UsageOriginRemote:
			row.Source, row.ObservedAt = constants.QuotaSourceRemote, view.ObservedAt.UTC()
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
			row.Status = constants.QuotaStatusUnknown
		case view.claudeReplay == historicalClaudeReplay || at.Before(acc.CapturedAt) || usageOld(at, now):
			row.Status = constants.QuotaStale
		default:
			row.Status = constants.QuotaAvailable
		}
		if row.Status == constants.QuotaAvailable && checkRequiredWindows(acc.Tool, row.fiveHourReported, row.Windows, now).exhausted() {
			row.Status = constants.QuotaStatusExhausted
		}
	}
	row.Credits = row.codexRateLimit.credits()
	if credential.staleAt(now) {
		row.Credential = constants.QuotaCredentialStale
	}
	if decision.staleAt(now) {
		row.Status = constants.QuotaBlocked
	}
	if row.Status == constants.QuotaStatusExhausted {
		row.StopKind = row.codexRateLimit.stopKind()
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
		decision := row.pickDecision(string(report.Tool), report.EvaluatedAt)
		remaining := decision.MinRemainingPercent
		if explain {
			explained := row
			if decision.Reason == constants.QuotaPickOrdinaryUsageDenied {
				explained.StopKind = row.deniedStopKind()
			}
			pick.Explanations = append(pick.Explanations, quotaPickExplanation{
				quotaAccountView: explained, quotaPickFinding: decision,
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
			row.Reason = string(constants.QuotaPickSelected)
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
		return quotaPickFinding{Reason: row.Conflicts[0].Reason}
	}
	// Re-login remains the first action; a denial outranks reading quality.
	if !row.ordinaryUsageDeniedAt.IsZero() && row.Status != constants.QuotaBlocked {
		return quotaPickFinding{Reason: constants.QuotaPickOrdinaryUsageDenied, PermissionObservedAt: row.ordinaryUsageDeniedAt.UTC()}
	}
	if row.Status != constants.QuotaAvailable && row.Status != constants.QuotaStatusExhausted {
		return quotaPickFinding{Reason: string(row.Status)}
	}
	check := checkRequiredWindows(tool, row.fiveHourReported, row.Windows, now)
	decision := quotaPickFinding{RequiredWindows: check.ids}
	if check.problem != "" {
		decision.Reason, decision.LimitingWindow = check.problem, check.problemWindow
		return decision
	}
	required := check.windows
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

// deniedStopKind is the stop kind of a row whose ordinary usage is denied. It
// reads the windows' response only when that response also denied the usage.
func (row quotaAccountView) deniedStopKind() constants.QuotaStopKind {
	if row.codexRateLimit.receivedAt.IsZero() || !row.codexRateLimit.receivedAt.Equal(row.ordinaryUsageDeniedAt) {
		return constants.QuotaStopUnknown
	}
	return row.codexRateLimit.stopKind()
}

// requiredWindowCheck is a row's required windows as the pick and the
// exhausted status read them (docs/CLI.md § Account recommendation).
type requiredWindowCheck struct {
	ids []string
	// windows holds the required windows in ids order when problem is empty
	// or missing_reset.
	windows       []*quotaAccountWindow
	problem       string
	problemWindow string
}

// checkRequiredWindows requires five_hour and seven_day, or seven_day alone
// for a Codex reading without a five-hour window. It ignores a window whose
// reset is not after now, as the listing does.
func checkRequiredWindows(tool string, fiveHourReported bool, rows []quotaAccountWindow, now time.Time) requiredWindowCheck {
	windows := quotaPickWindows[:]
	if tool == constants.ToolCodex && !fiveHourReported {
		windows = windows[1:]
	}
	check := requiredWindowCheck{ids: make([]string, 0, len(windows))}
	for _, want := range windows {
		check.ids = append(check.ids, want.id)
	}
	required := make([]*quotaAccountWindow, len(windows))
	for i, want := range windows {
		for j, window := range rows {
			if window.ID != want.id || !window.ResetsAt.IsZero() && !window.ResetsAt.After(now) {
				continue
			}
			if required[i] != nil || window.Minutes != 0 && window.Minutes != want.minutes {
				check.problem, check.problemWindow = constants.QuotaPickInvalidRequiredWindow, want.id
				return check
			}
			required[i] = &rows[j]
		}
	}
	for i, window := range required {
		if window == nil {
			check.problem, check.problemWindow = constants.QuotaPickMissingRequiredWindow, windows[i].id
			return check
		}
	}
	check.windows = required
	for _, window := range required {
		if window.ResetsAt.IsZero() && !usagelimit.NotStarted(window.UsedPercent, window.ResetsAt) {
			check.problem, check.problemWindow = constants.QuotaPickMissingReset, window.ID
			break
		}
	}
	return check
}

// exhausted reports a complete set of required windows with one at zero
// remaining, whether or not its reset is known.
func (check requiredWindowCheck) exhausted() bool {
	return check.windows != nil && slices.ContainsFunc(check.windows, func(window *quotaAccountWindow) bool {
		return window.RemainingPercent == 0
	})
}
