package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestClaudeCheckOrderAcrossInventoryAndWatch(t *testing.T) {
	const account = `"tool":"claude","account":"side","active":false,"quota_generation":"2026-11-14T04:00:00Z","shared_config_login_at":"2026-11-15T04:00:00Z"`
	const inventory = `{"schema_version":1,"global_isolated":[],"accounts":[{` + account + `,"shared_config_login_observation":{"state":"unverified","check_started_at":"2026-11-16T08:30:00Z","checked_at":"2026-11-16T08:31:00Z"}}]}`
	for _, tc := range []struct {
		origin                 overviewReadOrigin
		name, start, end, want string
	}{
		{overviewReadForeground, "older", "08:00", "08:01", "unverified"},
		{overviewReadTray, "overlapping", "08:29", "08:35", "unverified"},
		{overviewReadTray, "later", "08:32", "08:34", "dated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			queue := make(chan func(), 1)
			a.Publish = func(fn func()) { queue <- fn }
			r, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(inventory)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(r)
			a.readOverview(true, tc.origin)
			receiveUpdate(t, queue)()
			if len(a.Accounts) != 1 || a.Accounts[0].SharedLoginObservation.State != "unverified" {
				t.Fatal("cached receipt withdrawal missing")
			}
			raw := fmt.Sprintf(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T07:40:00Z","global_isolated":[],"selection_state":"known","accounts":[{%s,"state":"unavailable","forecasts":[],"shared_config_login_observation":{"state":"dated","observed_at":"2026-11-16T07:00:00Z","latest_expires_at":"2027-04-10T11:00:00Z","check_started_at":"2026-11-16T%s:00Z","checked_at":"2026-11-16T%s:00Z"}}]}`, account, tc.start, tc.end)
			var report quotaSnapshot
			if err := json.Unmarshal([]byte(raw), &report); err != nil {
				t.Fatal(err)
			}
			a.applyQuota(report)
			row := a.Accounts[0]
			if got := row.SharedLoginObservation; got == nil || got.State != tc.want {
				t.Fatalf("watch after cached read = %+v, want %s", got, tc.want)
			}
			if tc.want == "dated" {
				a.Now = func() time.Time { return testNow.Add(-100 * time.Minute) }
				if a.sharedLoginCompact(row) != a.text("claudeSharedExpiryUnverified") {
					t.Fatal("clock rollback retained a future check at presentation")
				}
				report.RefreshProjection = true
				report.Accounts[0].SharedLoginObservation = nil
				a.applyQuota(report)
				if got := a.Accounts[0].SharedLoginObservation; got != nil && got.State == "dated" {
					t.Fatal("projection carried a future check")
				}
			}
		})
	}
}

func TestCachedClaudeWithdrawalRejectsDelayedWatch(t *testing.T) {
	const selected = "2026-11-15T04:00:00Z"
	const changed = "2026-11-16T04:00:00Z"
	const registered = "2026-11-14T04:00:00Z"
	for _, tc := range []struct {
		name                         string
		origin                       overviewReadOrigin
		selection                    string
		failed, partial, inventory   bool
		first, undated, reregistered bool
		omitsAccount, clockRollback  bool
	}{
		{name: "foreground changed selection", selection: changed, origin: overviewReadForeground},
		{name: "tray removed selection", origin: overviewReadTray},
		{name: "first cached read has no selection", first: true, origin: overviewReadForeground},
		{name: "tray verified different selection", selection: changed, undated: true, origin: overviewReadTray},
		{name: "foreground replaced registration", selection: selected, reregistered: true, origin: overviewReadForeground},
		{name: "inventory failed", selection: selected, failed: true, inventory: true},
		{name: "inventory partial", selection: selected, partial: true, inventory: true},
		{name: "foreground failed", selection: selected, failed: true, origin: overviewReadForeground},
		{name: "tray partial", selection: selected, partial: true, origin: overviewReadTray},
		{name: "tray partial omits account", selection: selected, partial: true, omitsAccount: true, origin: overviewReadTray},
		{name: "foreground partial omits account", selection: selected, partial: true, omitsAccount: true, origin: overviewReadForeground},
		{name: "tray failed during rollback", selection: selected, failed: true, clockRollback: true, origin: overviewReadTray},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			queue := make(chan func(), 4)
			a.Publish = func(fn func()) { queue <- fn }
			base := fmt.Sprintf(`"tool":"claude","account":"side","active":false,"quota_generation":%q`, registered)
			fields := base
			if tc.reregistered {
				fields = strings.Replace(fields, registered, "2026-11-15T03:00:00Z", 1)
			}
			if tc.undated {
				fields += `,"shared_config_login_observation":{"state":"date_not_reported","observed_at":"2026-11-16T08:10:00Z","check_started_at":"2026-11-16T08:30:00Z","checked_at":"2026-11-16T08:31:00Z"}`
			}
			if tc.selection != "" {
				fields += fmt.Sprintf(`,"shared_config_login_at":%q`, tc.selection)
			}
			raw := `{"schema_version":1,"global_isolated":[],"accounts":[{` + fields + `}]}`
			if tc.omitsAccount {
				raw = `{"schema_version":1,"global_isolated":[],"accounts":[]}`
			}
			r, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				if tc.failed {
					return runner.ReadResult{}, errRead
				}
				return runner.ReadResult{Stdout: []byte(raw), Warning: tc.partial}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(r)
			var report quotaSnapshot
			old := `{"phase":"complete","selection_state":"known","global_isolated":[],"observed_at":"2026-11-16T08:01:00Z","accounts":[{` + base + `,"shared_config_login_at":"` + selected + `","shared_config_login_observation":{"state":"dated","observed_at":"2026-11-16T07:00:00Z","latest_expires_at":"2027-04-10T11:00:00Z","check_started_at":"2026-11-16T08:00:00Z","checked_at":"2026-11-16T08:01:00Z"}}]}`
			if err := json.Unmarshal([]byte(old), &report); err != nil {
				t.Fatal(err)
			}
			if !tc.first {
				a.applyQuota(report)
			}
			if tc.clockRollback {
				a.Now = func() time.Time { return testNow.Add(-2 * time.Hour) }
			}
			if tc.inventory {
				a.readAccountInventory(true)
			} else {
				a.readOverview(true, tc.origin)
			}
			receiveUpdate(t, queue)()
			a.Now = func() time.Time { return testNow }
			a.applyQuota(report)
			row := a.Accounts[0]
			want, _ := time.Parse(time.RFC3339, tc.selection)
			wantState := "unverified"
			if tc.undated {
				wantState = "date_not_reported"
			}
			if !row.SharedConfigLoginAt.Equal(want) || row.SharedLoginObservation == nil || row.SharedLoginObservation.State != wantState {
				t.Fatalf("withdrawal lost after delayed watch: selection=%v observation=%+v", row.SharedConfigLoginAt, row.SharedLoginObservation)
			}
		})
	}
}

func TestClaudeDeadlineRollbackAtRecoveredPublication(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	at := testNow.Add(-time.Hour)
	row := quotaAccount{Tool: "claude", Name: "side", QuotaGeneration: quotaRecordTime{Time: at.Add(-time.Hour)}, SharedConfigLoginAt: at, Active: new(false)}
	report := quotaSnapshot{Phase: "complete", ObservedAt: testNow, SelectionState: "known", Isolated: &[]isolatedSelection{}, Accounts: []quotaAccount{row}}
	dated := &claudeLoginObservation{State: "dated", CheckStartedAt: at, CheckedAt: at, ObservedAt: at, LatestExpiresAt: at.Add(30 * 24 * time.Hour)}
	for _, tc := range []struct {
		name       string
		withdrawal claudeLoginObservation
		detail     string
		quotaState string
	}{
		{name: "legacy rollback without an interval", withdrawal: claudeLoginObservation{State: "unverified"}, detail: "Shared login expiry unverified"},
		{name: "reported rollback without an interval", withdrawal: claudeLoginObservation{State: "unverified", Reason: "clock_reversed"}, detail: "The system clock moved backward during verification."},
		{name: "reported rollback with quota withdrawal", withdrawal: claudeLoginObservation{State: "unverified", Reason: "clock_reversed"}, detail: "The system clock moved backward during verification.", quotaState: "clock_reversed"},
		{name: "inverted interval", withdrawal: claudeLoginObservation{State: "dated", CheckStartedAt: at, CheckedAt: at.Add(-time.Minute), ObservedAt: at, LatestExpiresAt: dated.LatestExpiresAt}, detail: "Shared login expiry unverified"},
		{name: "future interval", withdrawal: claudeLoginObservation{State: "dated", CheckStartedAt: at, CheckedAt: testNow.Add(time.Hour), ObservedAt: at, LatestExpiresAt: dated.LatestExpiresAt}, detail: "Shared login expiry unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.Accounts = nil
			a.claudeLoginWithdrawnAt = at.Add(-time.Minute)
			report.Accounts[0].SharedLoginObservation = dated
			a.applyQuota(report)
			report.Accounts[0].SharedLoginObservation = &tc.withdrawal
			report.Accounts[0].State = tc.quotaState
			a.applyQuota(report)
			report.Accounts[0].SharedLoginObservation = dated
			report.Accounts[0].State = ""
			a.applyQuota(report)
			got := a.Accounts[0].SharedLoginObservation
			if got == nil || got.State != "unverified" || !got.CheckedAt.Equal(testNow) {
				t.Fatalf("delayed date survived withdrawal at recovered publication: %+v", got)
			}
			if description := a.claudeDeadlineDescription(got); !strings.Contains(description, tc.detail) {
				t.Fatalf("description = %q, want %q", description, tc.detail)
			}
			later := *dated
			later.CheckStartedAt, later.CheckedAt = testNow.Add(time.Minute), testNow.Add(time.Minute)
			a.Now = func() time.Time { return later.CheckedAt }
			report.Accounts[0].SharedLoginObservation = &later
			a.applyQuota(report)
			if got := a.Accounts[0].SharedLoginObservation; got == nil || got.State != "dated" {
				t.Fatalf("fresh check after withdrawal: %+v", got)
			}
			a.Now = func() time.Time { return testNow }
		})
	}
}
