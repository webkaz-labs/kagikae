package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestClaudeLoginObservationInInventoryAndWatch(t *testing.T) {
	const selected = "2026-11-15T04:00:00Z"
	const registered = "2026-11-14T04:00:00Z"
	const observed = "2026-11-16T07:00:00Z"
	const receipt = `{"state":"dated","observed_at":"2026-11-16T07:00:00Z","latest_expires_at":"2027-04-10T11:00:00Z"}`
	row := func(observation, selection string) string {
		fields := fmt.Sprintf(`"tool":"claude","account":"side","active":false,"credential":"stale","relogin_warning_store":"managed_login","shared_config_login_at":%q,"quota_generation":%q`, selection, registered)
		if observation != "" {
			fields += `,"shared_config_login_observation":{"check_started_at":"2026-11-16T08:00:00Z","checked_at":"2026-11-16T08:01:00Z",` + observation[1:]
		}
		return fields
	}
	const unverified = "共有期限 未確認"
	latest := "共有期限 最長 " + time.Date(2027, 4, 10, 11, 0, 0, 0, time.UTC).Local().Format("01/02")
	for _, origin := range []string{"cached inventory", "scheduled watch", "manual refresh"} {
		t.Run(origin, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			a.Japanese, a.live = true, true
			a.Manage = func() {}
			queue := make(chan func(), 1)
			if origin == "manual refresh" {
				a.Publish = func(fn func()) { queue <- fn }
			}
			var inventoryJSON string
			a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if origin != "manual refresh" || !slices.Equal(req.Args, []string{"ls", "account", "--json"}) {
					t.Errorf("unexpected CLI read: %v", req.Args)
					return runner.ReadResult{}, errRead
				}
				return runner.ReadResult{Stdout: []byte(inventoryJSON)}, nil
			})
			a.collectionState = "stopped"
			for _, tc := range []struct{ receipt, want, detail string }{
				{receipt: receipt, want: latest},
				{receipt: `{"state":"date_not_reported","observed_at":"2026-11-16T07:00:00Z"}`, want: "共有期限の報告なし"},
				{receipt: `{"state":"unverified"}`, want: unverified, detail: "共有実行用認証の期限は未確認"},
				{receipt: `{"state":"unverified","reason":"shared_selection_unverified"}`, want: unverified, detail: "共有実行用認証の選択や設定を確認できませんでした。"},
				{receipt: `{"state":"unverified","reason":"observation_unusable"}`, want: unverified, detail: "保存済みの期限確認の記録を使えませんでした。"},
				{receipt: `{"state":"unverified","reason":"login_metadata_unavailable"}`, want: unverified, detail: "現在の共有実行用認証のメタデータを読み取れませんでした。"},
				{receipt: `{"state":"unverified","reason":"observation_binding_unverified"}`, want: unverified, detail: "保存済みの期限確認の記録が現在の共有実行用認証に対応するか確認できませんでした。"},
				{receipt: `{"state":"unverified","reason":"/private/unrecognized-value"}`, want: unverified, detail: "共有実行用認証の期限は未確認"},
				{receipt: `{"state":"not_observed"}`, want: unverified},
				{receipt: `{"state":"rejected"}`, want: "ログインが無効", detail: "ログインが無効"},
				{receipt: `{"state":"rejected","observed_at":"2026-11-16T07:00:00Z"}`, want: unverified},
				{receipt: `{"state":"dated","latest_expires_at":"2027-04-10T11:00:00Z"}`, want: unverified},
				{receipt: `{"state":"date_not_reported","observed_at":"2999-11-16T07:00:00Z"}`, want: unverified},
				{want: unverified},
			} {
				a.Accounts = nil
				fields := row(tc.receipt, selected)
				switch origin {
				case "manual refresh":
					inventoryJSON = fmt.Sprintf(`{"schema_version":1,"global_isolated":[],"accounts":[{%s}]}`, fields)
					a.refresh(true)
					receiveUpdate(t, queue)()
				case "cached inventory":
					raw := fmt.Sprintf(`{"schema_version":1,"global_isolated":[],"accounts":[{%s}]}`, fields)
					result, err := decodeAccountInventory([]byte(raw))
					if err != nil {
						t.Fatal(err)
					}
					a.applyAccountInventory(result, testNow)
				case "scheduled watch":
					raw := fmt.Sprintf(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[{%s,"state":"unavailable","forecasts":[]}]}`, fields)
					report, err := decodeQuota([]byte(raw))
					if err != nil {
						t.Fatal(err)
					}
					a.applyQuota(report)
				}
				if len(a.Accounts) != 1 {
					t.Fatalf("expected one account, got %d", len(a.Accounts))
				}
				got := a.Accounts[0]
				label, description, _ := a.quotaAuthLabel(got)
				if label != tc.want || a.reloginOverviewStatus(got, false) != tc.want ||
					!strings.Contains(description, a.text("authStale")) {
					t.Fatalf("row %q, detail %q; want %q", label, description, tc.want)
				}
				if !strings.Contains(description, tc.detail) || strings.Contains(description, "/private/unrecognized-value") {
					t.Fatalf("description %q, want localized detail %q", description, tc.detail)
				}
				if tc.receipt == receipt {
					at, _ := time.Parse(time.RFC3339, observed)
					if !strings.Contains(description, "Claude Code") || !strings.Contains(description, at.Local().Format(localDateTimeMinutes)) {
						t.Fatal("missing original observation source or time", description)
					}
					render := ui.NewTester(a.View, 360, 560)
					if err := render.Click(a.text("reloginAction")); err != nil {
						t.Fatal(err)
					}
					render.Frame()
					_, shown := render.AccessByRole(ui.RoleButton, a.text("reloginGuide")+testSeparator(a.Japanese)+"claude / side")
					if !shown || !render.HasText(tc.want) {
						t.Fatal("missing visible inactive account receipt", render.Texts())
					}
					writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "relogin-claude-deadline-ja", render.Image())
				}
			}
		})
	}
}

func TestClaudeLoginObservationRefreshBoundaries(t *testing.T) {
	for _, tc := range []struct {
		action string
		keep   bool
	}{
		{"projection", true},
		{"other active account", true},
		{"another registration", false},
		{"changed shared selection", false},
		{"credential change", false},
		{"scheduled unverified", false},
		{"conflicting watch", false},
		{"stop", false},
	} {
		t.Run(tc.action, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			a.collectionState = "collecting"
			a.Collector = &Collector{}
			at := testNow.Add(-time.Hour)
			receipt := &claudeLoginObservation{State: "dated", CheckStartedAt: at, CheckedAt: at, ObservedAt: at, LatestExpiresAt: at.Add(30 * 24 * time.Hour)}
			frame := quotaSnapshot{
				Phase: "complete", ObservedAt: testNow, SelectionState: "known", Isolated: &[]isolatedSelection{},
				Accounts: []quotaAccount{{Tool: "claude", Name: "side", Active: new(false), QuotaGeneration: quotaRecordTime{Time: at.Add(-time.Hour)}, SharedConfigLoginAt: at, SharedLoginObservation: receipt}},
			}
			a.applyQuota(frame)
			frame.RefreshProjection = true
			row := &frame.Accounts[0]
			row.SharedLoginObservation = nil
			switch tc.action {
			case "other active account":
				frame.Accounts = append(frame.Accounts, quotaAccount{Tool: "claude", Name: "main", Active: new(true)})
			case "another registration":
				row.QuotaGeneration = quotaRecordTime{Time: testNow}
			case "changed shared selection":
				row.SharedConfigLoginAt = testNow
			case "credential change":
				row.State = "credential_changed"
			case "scheduled unverified":
				frame.RefreshProjection = false
				row.SharedLoginObservation = &claudeLoginObservation{State: "unverified"}
			case "conflicting watch":
				a.accountInventory.observedAt = testNow
				row.SharedConfigLoginAt = testNow
			case "stop":
				a.suspendCollection("stopped")
			}
			if tc.action != "stop" {
				a.applyQuota(frame)
			}
			got := a.Accounts[0].SharedLoginObservation
			if (got != nil && *got == *receipt) != tc.keep {
				t.Fatalf("observation after %s: %+v", tc.action, got)
			}
		})
	}
}

func TestQueuedInventoryCannotReviveUnverifiedClaudeLogin(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	queue := make(chan func(), 1)
	a.Publish = func(fn func()) { queue <- fn }
	const raw = `{"schema_version":1,"global_isolated":[],"accounts":[{"tool":"claude","account":"side","active":true,"shared_config_login_at":"2026-11-15T04:00:00Z","quota_generation":"2026-11-14T04:00:00Z","shared_config_login_observation":{"check_started_at":"2026-11-16T08:00:00Z","checked_at":"2026-11-16T08:01:00Z","state":"dated","observed_at":"2026-11-16T07:00:00Z","latest_expires_at":"2027-04-10T11:00:00Z"}}]}`
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.Collector, a.collectionState = &Collector{}, "collecting"
	a.readAccountInventory(true)
	receiveUpdate(t, queue)()
	row := a.Accounts[0]
	a.readAccountInventory(true)
	late := receiveUpdate(t, queue)
	frame := quotaSnapshot{Phase: "complete", ObservedAt: testNow, SelectionState: "known", Isolated: &[]isolatedSelection{}, Accounts: []quotaAccount{{
		Tool: row.Tool, Name: row.Name, Active: new(true), QuotaGeneration: row.QuotaGeneration, SharedConfigLoginAt: row.SharedConfigLoginAt,
		SharedLoginObservation: &claudeLoginObservation{State: "unverified", CheckStartedAt: testNow, CheckedAt: testNow},
	}}}
	a.applyQuota(frame)
	late()
	if o := a.Accounts[0].SharedLoginObservation; o != nil && o.State == "dated" {
		t.Fatal("cached result published the withdrawn deadline")
	}
}
