package cmd

import (
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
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
	selection := func(account string) *[]globalSelection {
		return &[]globalSelection{{Tool: constants.ToolClaude, Mode: "shared", Account: account}}
	}
	snapshot := func(at time.Time, row quotaAccount, account string) quotaSnapshot {
		return quotaSnapshot{
			Phase: constants.QuotaPhaseComplete, ObservedAt: at, SelectionState: constants.QuotaSelectionKnown,
			GlobalSelection: selection(account), Accounts: []quotaAccount{row},
		}
	}
	scheduledRow := func() quotaAccount {
		return quotaAccount{
			Tool: constants.ToolClaude, Account: "main", Active: &active, Credential: "fresh", ReloginBy: "2026-06-20T00:00:00Z",
			State: constants.QuotaUnavailable, UnavailableReason: constants.QuotaSavedCredentialUnreadable,
			QuotaGeneration: "2026-06-01T00:00:00Z", Usage: usage(),
		}
	}
	projectionRow := func() quotaAccount {
		row := scheduledRow()
		row.State, row.UnavailableReason = constants.QuotaCacheReplay, ""
		return row
	}
	for _, tc := range []struct {
		name    string
		after   time.Duration
		change  func(*quotaAccount)
		account string
		carried bool
	}{
		{name: "equivalent reading", after: 5 * time.Minute, carried: true},
		{name: "missing credential keeps the scheduled one", after: 5 * time.Minute, change: func(r *quotaAccount) { r.Credential, r.ReloginBy = "", "" }, carried: true},
		{name: "scheduled snapshot ten minutes old", after: 10 * time.Minute},
		{name: "other registration", after: time.Minute, change: func(r *quotaAccount) { r.QuotaGeneration = "2026-06-02T00:00:00Z" }},
		{name: "other credential", after: time.Minute, change: func(r *quotaAccount) { r.Credential = "expiring" }},
		{name: "other reading", after: time.Minute, change: func(r *quotaAccount) { r.Usage.Windows[0].UsedPercent = 31 }},
		{name: "other selection", after: time.Minute, account: "side"},
		{name: "own diagnosis", after: time.Minute, change: func(r *quotaAccount) { r.RequestAuthentication = "rejected" }},
		{name: "new sample", after: time.Minute, change: func(r *quotaAccount) { r.State = constants.QuotaSampled }},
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
			report := snapshot(scheduledAt.Add(tc.after), row, account)
			carryScheduledDiagnosis(snapshot(scheduledAt, scheduledRow(), "main"), &report)
			got := report.Accounts[0]
			if !tc.carried {
				if got.UnavailableReason != "" || got.SampledSnapshotAt != "" {
					t.Fatalf("diagnosis carried: %+v", got)
				}
				return
			}
			if got.UnavailableReason != constants.QuotaSavedCredentialUnreadable || got.State != constants.QuotaUnavailable ||
				got.SampledSnapshotAt != scheduledAt.Format(time.RFC3339Nano) || got.Credential != "fresh" {
				t.Fatalf("diagnosis not carried: %+v", got)
			}
		})
	}
}

func TestRefreshProjectionCarriesUnverifiedFileLogin(t *testing.T) {
	at := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	row := quotaAccount{
		Tool: constants.ToolCodex, Account: "main", QuotaGeneration: "g", State: constants.QuotaUnavailable,
		LiveFileStatus: constants.QuotaLiveFileUnverified,
	}
	scheduled := quotaSnapshot{
		Phase: constants.QuotaPhaseComplete, ObservedAt: at, SelectionState: constants.QuotaSelectionKnown,
		GlobalSelection: &[]globalSelection{{Tool: constants.ToolCodex, Mode: "isolated"}}, Accounts: []quotaAccount{row},
	}
	projected := row
	projected.State, projected.LiveFileStatus = "", ""
	report := scheduled
	report.ObservedAt = at.Add(time.Minute)
	report.Accounts = []quotaAccount{projected}
	carryScheduledDiagnosis(scheduled, &report)
	if got := report.Accounts[0]; got.LiveFileStatus != constants.QuotaLiveFileUnverified || got.State != constants.QuotaUnavailable {
		t.Fatalf("file-login diagnosis not carried: %+v", got)
	}
}
