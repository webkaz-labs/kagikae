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
	StatuslineFallback  *statuslineFallback         `json:"statusline_fallback,omitempty"`
	Conflicts           []usagelimit.WindowConflict `json:"window_conflicts,omitempty"`
	Account             string                      `json:"account"`
	Status              string                      `json:"status"`
	Credential          string                      `json:"credential"`
	ReloginBy           string                      `json:"relogin_by,omitempty"`
	Source              string                      `json:"source"`
	Delivery            string                      `json:"delivery,omitempty"`
	ObservedAt          time.Time                   `json:"observed_at,omitzero"`
	AppServerReceivedAt time.Time                   `json:"app_server_received_at,omitzero"`
	RecordedAt          time.Time                   `json:"recorded_at,omitzero"`
	FileUpdatedAt       time.Time                   `json:"file_updated_at,omitzero"`
	Windows             []quotaAccountWindow        `json:"windows"`

	QuotaGeneration               string                `json:"quota_generation,omitempty"`
	QuotaPreviousPeriods          []quotaPreviousPeriod `json:"quota_previous_periods,omitzero"`
	QuotaPreviousPeriodsProjected bool                  `json:"quota_previous_periods_projected,omitempty"`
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
	Explanations        []quotaPickExplanation `json:"explanations,omitzero"`
}

type quotaPickExplanation struct {
	quotaAccountView
	Reason              string  `json:"reason"`
	MinRemainingPercent float64 `json:"min_remaining_percent,omitempty"`
}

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
	st, _ := app.loadState()
	ctx = secret.WithReadCache(ctx)
	cache, _ := app.loadDisplayUsageCache(ctx)
	var previousCache usageCache
	projectPrevious := !forPick && tool == constants.ToolClaude && app.Env.Getenv(constants.QuotaPreviousProjectionEnv) == "1"
	if projectPrevious {
		previousCache.Entries = slices.Clone(cache.Entries)
	}
	owners := &sharedUsageOwners{matchRecords: true}
	views, _ := app.projectQuotaLocalUsage(ctx, captured, st, app.Now().UTC(), &cache, owners, nil, configuredClaudeUsageMode(tool))
	credentials := app.capturedCredentialStates(ctx, captured)
	report.EvaluatedAt = app.Now().UTC()
	var history map[quotaHistoryOwner][2]quotaPreviousPeriod
	if projectPrevious {
		stored, err := readQuotaHistory(app.quotaHistoryFile(), report.EvaluatedAt)
		projectPrevious = err == nil
		if projectPrevious {
			history = previousClaudePeriods(stored.Samples, report.EvaluatedAt)
		}
	}
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		view := views[key]
		if !forPick {
			view = view.forQuotaList(report.EvaluatedAt)
		}
		row := newQuotaAccountView(acc, view, credentials[key], report.EvaluatedAt)
		if projectPrevious && !acc.CapturedAt.IsZero() && !acc.CapturedAt.After(report.EvaluatedAt) {
			generation := accountGeneration(acc.CapturedAt)
			periods := withClaudePreviousPeriods(history[quotaHistoryOwner{key, generation}], previousCache.previousClaudePeriods(acc, report.EvaluatedAt), report.EvaluatedAt)
			usage := &usageJSON{Conflicts: row.Conflicts, StatuslineFallback: row.StatuslineFallback}
			for _, window := range row.Windows {
				usage.Windows = append(usage.Windows, usagelimit.Window{ID: window.ID})
			}
			row.QuotaPreviousPeriods = missingPreviousClaudePeriods(periods, views[key].statuslineResets, usage, report.EvaluatedAt, false, true)
			row.QuotaGeneration, row.QuotaPreviousPeriodsProjected = generation, true
		}
		report.Accounts = append(report.Accounts, row)
	}
	return report, ctx.Err()
}

func newQuotaAccountView(acc account.Account, view usageView, credential credentialState, now time.Time) quotaAccountView {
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
		Windows: []quotaAccountWindow{},
	}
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
		at := row.ObservedAt
		if at.IsZero() {
			at = row.RecordedAt
		}
		switch {
		case at.IsZero() || at.After(now):
			row.Status = constants.QuotaUnknown
		case view.claudeReplay == historicalClaudeReplay || at.Before(acc.CapturedAt) || usageOld(at, now):
			row.Status = constants.QuotaStale
		default:
			row.Status = constants.QuotaAvailable
		}
	}
	if credential.State == constants.CredentialStale {
		row.Status = constants.QuotaBlocked
	}
	return row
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
	for i, row := range report.Accounts {
		remaining, reason := row.pickHeadroom()
		if explain {
			pick.Explanations = append(pick.Explanations, quotaPickExplanation{
				quotaAccountView: row, Reason: reason, MinRemainingPercent: remaining,
			})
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
	return pick
}

func (row quotaAccountView) pickHeadroom() (float64, string) {
	if len(row.Conflicts) != 0 {
		return 0, constants.QuotaStatuslineConflict
	}
	if row.Status != constants.QuotaAvailable {
		return 0, row.Status
	}
	var fiveHour, sevenDay *quotaAccountWindow
	for i, window := range row.Windows {
		switch window.ID {
		case constants.UsageWindowFiveHour:
			if fiveHour != nil || window.Minutes != 0 && window.Minutes != 300 {
				return 0, constants.QuotaPickInvalidRequiredWindow
			}
			fiveHour = &row.Windows[i]
		case constants.UsageWindowSevenDay:
			if sevenDay != nil || window.Minutes != 0 && window.Minutes != 10080 {
				return 0, constants.QuotaPickInvalidRequiredWindow
			}
			sevenDay = &row.Windows[i]
		}
	}
	if fiveHour == nil || sevenDay == nil {
		return 0, constants.QuotaPickMissingRequiredWindow
	}
	if fiveHour.ResetsAt.IsZero() || sevenDay.ResetsAt.IsZero() {
		return 0, constants.QuotaPickMissingReset
	}
	remaining := min(fiveHour.RemainingPercent, sevenDay.RemainingPercent)
	if remaining == 0 {
		return 0, constants.QuotaPickExhausted
	}
	return remaining, ""
}
