package cmd

import (
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestRefreshProjectionCarriesScheduledDiagnosis(t *testing.T) {
	scheduledAt := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	active := true
	usage := func() *usageJSON {
		return &usageJSON{
			Source: constants.UsageSourceCache, ObservedAt: scheduledAt.Add(-time.Minute).Format(time.RFC3339),
			Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, UsedPercent: 30, ResetsAt: scheduledAt.Add(3 * time.Hour), Minutes: 300}},
		}
	}
	selection := func(account string) *reportschema.List[globalSelection] {
		if constants.GlobalSelectionMode(account) == constants.GlobalSelectionUnknown {
			return &reportschema.List[globalSelection]{{Tool: constants.ToolClaude, Mode: constants.GlobalSelectionUnknown}}
		}
		return &reportschema.List[globalSelection]{{Tool: constants.ToolClaude, Mode: "shared", Account: account}}
	}
	snapshot := func(at time.Time, row quotaAccount, account string, rows ...quotaAccount) quotaSnapshot {
		return quotaSnapshot{
			Phase: constants.QuotaPhaseComplete, ObservedAt: at, SelectionState: constants.QuotaSelectionKnown,
			GlobalSelection: selection(account), Accounts: append([]quotaAccount{row}, rows...),
		}
	}
	// other is a second Claude row whose active state is given.
	other := func(active bool) quotaAccount {
		return quotaAccount{Tool: constants.ToolClaude, Account: "side", Active: &active, QuotaGeneration: "2026-06-01T00:00:00Z"}
	}
	scheduledRow := func() quotaAccount {
		return quotaAccount{
			Tool: constants.ToolClaude, Account: "main", Active: &active, Credential: "fresh", ReloginBy: "2026-06-20T00:00:00Z",
			State: constants.QuotaWatchUnavailable, UnavailableReason: constants.QuotaSavedCredentialUnreadable,
			QuotaGeneration: "2026-06-01T00:00:00Z", Usage: usage(),
		}
	}
	projectionRow := func() quotaAccount {
		row := scheduledRow()
		row.State, row.UnavailableReason = constants.QuotaCacheReplay, ""
		return row
	}
	for _, tc := range []struct {
		name   string
		after  time.Duration
		change func(*quotaAccount)
		// changeOld edits the scheduled row.
		changeOld func(*quotaAccount)
		account   string
		// side gives a second row's active state in the scheduled snapshot
		// and the projection.
		side    *[2]bool
		carried bool
	}{
		{name: "equivalent reading", after: 5 * time.Minute, carried: true},
		{name: "missing credential keeps the scheduled one", after: 5 * time.Minute, change: func(r *quotaAccount) { r.Credential, r.ReloginBy = "", "" }, carried: true},
		{name: "scheduled snapshot ten minutes old", after: 10 * time.Minute},
		{name: "other registration", after: time.Minute, change: func(r *quotaAccount) { r.QuotaGeneration = "2026-06-02T00:00:00Z" }},
		{name: "other credential", after: time.Minute, change: func(r *quotaAccount) { r.Credential = "expiring" }},
		{name: "other relogin deadline", after: time.Minute, change: func(r *quotaAccount) { r.ReloginBy = "2026-06-21T00:00:00Z" }},
		{name: "other shared config login", after: time.Minute, change: func(r *quotaAccount) { r.SharedConfigLoginAt = scheduledAt.Add(-time.Hour) }},
		{name: "clock reversed in the scheduled row", after: time.Minute, changeOld: func(r *quotaAccount) { r.State = constants.QuotaWatchClockReversed }},
		{name: "other App Server receipt", after: time.Minute, change: func(r *quotaAccount) {
			r.Usage.Observation = &usageObservation{AppServerReceivedAt: scheduledAt.Format(time.RFC3339Nano)}
		}},
		{name: "other statusline fallback", after: time.Minute, change: func(r *quotaAccount) {
			r.Usage.StatuslineFallback = &statuslineFallback{Window: usagelimit.Window{ID: constants.UsageWindowSevenDay}, ObservedAt: scheduledAt}
		}},
		{name: "other reading", after: time.Minute, change: func(r *quotaAccount) { r.Usage.Windows[0].UsedPercent = 31 }},
		{name: "other selection", after: time.Minute, account: "side"},
		{name: "own diagnosis", after: time.Minute, change: func(r *quotaAccount) { r.RequestAuthentication = "rejected" }},
		{name: "new sample", after: time.Minute, change: func(r *quotaAccount) { r.State = constants.QuotaSampled }},
		{name: "projection before the diagnosis", after: -time.Minute},
		{name: "unselected row with an unchanged unknown selection", after: time.Minute, account: string(constants.GlobalSelectionUnknown), side: &[2]bool{false, false}, carried: true},
		{name: "unknown selection with another active row", after: time.Minute, account: string(constants.GlobalSelectionUnknown), side: &[2]bool{false, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := projectionRow()
			if tc.change != nil {
				tc.change(&row)
			}
			account := tc.account
			if account == "" {
				account = "main"
			}
			old := scheduledRow()
			if tc.changeOld != nil {
				tc.changeOld(&old)
			}
			var oldRows, newRows []quotaAccount
			if tc.side != nil {
				inactive := false
				old.Active, row.Active = &inactive, &inactive
				oldRows, newRows = []quotaAccount{other(tc.side[0])}, []quotaAccount{other(tc.side[1])}
			}
			oldAccount := "main"
			if constants.GlobalSelectionMode(account) == constants.GlobalSelectionUnknown {
				oldAccount = account
			}
			report := snapshot(scheduledAt.Add(tc.after), row, account, newRows...)
			carryScheduledDiagnosis(snapshot(scheduledAt, old, oldAccount, oldRows...), &report)
			got := report.Accounts[0]
			if !tc.carried {
				if got.UnavailableReason != "" || got.SampledSnapshotAt != "" {
					t.Fatalf("diagnosis carried: %+v", got)
				}
				return
			}
			if got.UnavailableReason != constants.QuotaSavedCredentialUnreadable || got.State != constants.QuotaWatchUnavailable ||
				got.SampledSnapshotAt != scheduledAt.Format(time.RFC3339Nano) || got.Credential != "fresh" {
				t.Fatalf("diagnosis not carried: %+v", got)
			}
		})
	}
}

func TestRefreshProjectionCarriesUnverifiedFileLogin(t *testing.T) {
	at := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	row := quotaAccount{
		Tool: constants.ToolCodex, Account: "main", QuotaGeneration: "g", State: constants.QuotaWatchUnavailable,
		LiveFileStatus: constants.QuotaLiveFileUnverified,
	}
	scheduled := quotaSnapshot{
		Phase: constants.QuotaPhaseComplete, ObservedAt: at, SelectionState: constants.QuotaSelectionKnown,
		GlobalSelection: &reportschema.List[globalSelection]{{Tool: constants.ToolCodex, Mode: "isolated"}}, Accounts: []quotaAccount{row},
	}
	projected := row
	projected.State, projected.LiveFileStatus = "", ""
	report := scheduled
	report.ObservedAt = at.Add(time.Minute)
	report.Accounts = []quotaAccount{projected}
	carryScheduledDiagnosis(scheduled, &report)
	if got := report.Accounts[0]; got.LiveFileStatus != constants.QuotaLiveFileUnverified || got.State != constants.QuotaWatchUnavailable {
		t.Fatalf("file-login diagnosis not carried: %+v", got)
	}
}

func TestScheduledDiagnosisCarriedOnlyByTheJSONNormalOverview(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mode   quotaFlags
		format string
		want   bool
	}{
		{name: "JSON normal overview", mode: quotaFlags{includeLocalUsage: true}, format: formatJSON, want: true},
		{name: "human overview", mode: quotaFlags{includeLocalUsage: true}, format: formatText},
		{name: "shared-file trial", mode: quotaFlags{includeLocalUsage: true, codexSharedFile: "main"}, format: formatJSON},
		{name: "live-file trial", mode: quotaFlags{includeLocalUsage: true, codexLiveFile: true}, format: formatJSON},
		{name: "provider-only watch", format: formatJSON},
	} {
		if got := carriesScheduledDiagnosis(tc.mode, tc.format); got != tc.want {
			t.Errorf("%s: carries = %v, want %v", tc.name, got, tc.want)
		}
	}
}
