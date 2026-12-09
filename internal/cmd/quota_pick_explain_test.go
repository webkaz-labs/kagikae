package cmd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// A weekly-only Codex reading stays ineligible: no provider response
// establishes that the five-hour window does not apply.
func TestQuotaPickExplainsWindowsAndRecheck(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	early, late, later := now.Add(time.Hour), now.Add(3*time.Hour), now.Add(48*time.Hour)
	type window struct {
		id    string
		used  float64
		reset time.Time
		// minutes overrides the window's standard duration when nonzero.
		minutes int
	}
	five := func(used float64, reset time.Time) window {
		return window{constants.UsageWindowFiveHour, used, reset, 0}
	}
	seven := func(used float64, reset time.Time) window {
		return window{constants.UsageWindowSevenDay, used, reset, 0}
	}
	both := []string{constants.UsageWindowFiveHour, constants.UsageWindowSevenDay}
	type row struct {
		name       string
		credential string
		windows    []window
		reason     string
		required   []string
		limiting   string
		recheck    time.Time
	}
	for _, tc := range []struct {
		name    string
		rows    []row
		status  string
		recheck time.Time
		timing  string
		// evaluated is when the pick runs, after the listing at now.
		evaluated time.Time
	}{{
		name: "weekly only beside both windows",
		rows: []row{
			{"main", "", []window{seven(10, later)}, constants.QuotaPickMissingRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
			{"side", "", []window{five(40, early), seven(20, later)}, constants.QuotaPickSelected, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickSelected,
	}, {
		name: "malformed first window",
		rows: []row{
			{"main", "", []window{{constants.UsageWindowFiveHour, 10, early, 60}, seven(10, later)}, constants.QuotaPickInvalidRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
			{"side", "", []window{five(10, early), five(20, early), seven(10, later)}, constants.QuotaPickInvalidRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickNoEligibleAccount,
	}, {
		name: "elapsed five-hour window",
		rows: []row{
			{"main", "", []window{five(10, now), seven(10, later)}, constants.QuotaPickMissingRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickNoEligibleAccount,
	}, {
		name: "exhausted with different reset times",
		rows: []row{
			{"alt", "", []window{five(100, late), seven(100, later)}, constants.QuotaPickExhausted, both, constants.UsageWindowFiveHour, later},
			{"main", "", []window{five(100, late), seven(30, later)}, constants.QuotaPickExhausted, both, constants.UsageWindowFiveHour, late},
			{"side", "", []window{five(20, early), seven(100, later.Add(time.Hour))}, constants.QuotaPickExhausted, both, constants.UsageWindowSevenDay, later.Add(time.Hour)},
		},
		status:  constants.QuotaPickNoEligibleAccount,
		recheck: late,
		timing:  constants.QuotaPickRecheckKnown,
	}, {
		name: "unknown deadline and re-login",
		rows: []row{
			{"alt", constants.CredentialStale, []window{five(10, early), seven(10, later)}, constants.QuotaBlocked, nil, "", time.Time{}},
			{"main", "", []window{five(100, late), seven(30, later)}, constants.QuotaPickExhausted, both, constants.UsageWindowFiveHour, late},
			{"side", "", []window{five(100, time.Time{}), seven(30, later)}, constants.QuotaPickMissingReset, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status:  constants.QuotaPickNoEligibleAccount,
		recheck: late,
		timing:  constants.QuotaPickRecheckIncomplete,
	}, {
		name: "unknown deadline only",
		rows: []row{
			{"main", "", []window{five(100, time.Time{}), seven(30, later)}, constants.QuotaPickMissingReset, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickNoEligibleAccount,
		timing: constants.QuotaPickRecheckIncomplete,
	}, {
		name: "only blockers without a clock",
		rows: []row{
			{"alt", constants.CredentialStale, []window{five(100, late), seven(100, later)}, constants.QuotaBlocked, nil, "", time.Time{}},
			{"main", "", []window{seven(100, later)}, constants.QuotaPickMissingRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickNoEligibleAccount,
	}, {
		name: "exhausted window reset after the listing",
		rows: []row{
			{"main", "", []window{five(100, early), seven(30, later)}, constants.QuotaPickMissingRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status:    constants.QuotaPickNoEligibleAccount,
		evaluated: early,
	}, {
		name: "eligible account beside an exhausted one",
		rows: []row{
			{"main", "", []window{five(100, late), seven(30, later)}, constants.QuotaPickExhausted, both, constants.UsageWindowFiveHour, late},
			{"side", "", []window{five(10, early), seven(70, later)}, constants.QuotaPickSelected, both, constants.UsageWindowSevenDay, time.Time{}},
			{"zeta", "", []window{five(10, time.Time{}), seven(10, later)}, constants.QuotaPickMissingReset, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickSelected,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaAccountList{SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, EvaluatedAt: now}
			for _, r := range tc.rows {
				var windows []usagelimit.Window
				for _, w := range r.windows {
					minutes := w.minutes
					if minutes == 0 {
						minutes = map[string]int{constants.UsageWindowFiveHour: 300, constants.UsageWindowSevenDay: 10080}[w.id]
					}
					windows = append(windows, usagelimit.Window{ID: w.id, Minutes: minutes, UsedPercent: w.used, ResetsAt: w.reset})
				}
				view := usageView{ObservedAt: now.Add(-time.Minute), Windows: windows, Delivery: constants.UsageDeliveryCacheReplay, cacheOrigin: constants.UsageOriginRemote}
				acc := account.Account{Tool: constants.ToolCodex, Name: r.name, CapturedAt: now.Add(-time.Hour)}
				report.Accounts = append(report.Accounts, newQuotaAccountView(acc, view, credentialState{State: r.credential}, now))
			}
			if !tc.evaluated.IsZero() {
				report.EvaluatedAt = tc.evaluated
			}
			pick := report.pick(true)
			if pick.Status != tc.status || !pick.RecheckAt.Equal(tc.recheck) || pick.RecheckTiming != tc.timing {
				t.Fatalf("pick status=%s recheck=%v timing=%q", pick.Status, pick.RecheckAt, pick.RecheckTiming)
			}
			if !pick.RecheckAt.IsZero() && !pick.RecheckAt.After(report.EvaluatedAt) {
				t.Fatalf("recheck %v is not after the evaluation", pick.RecheckAt)
			}
			for i, r := range tc.rows {
				got := pick.Explanations[i]
				if got.Account != r.name || got.Reason != r.reason || !slices.Equal(got.RequiredWindows, r.required) ||
					got.LimitingWindow != r.limiting || !got.RecheckAt.Equal(r.recheck) {
					t.Errorf("%s: reason=%s required=%v limiting=%s recheck=%v", r.name, got.Reason, got.RequiredWindows, got.LimitingWindow, got.RecheckAt)
				}
			}
			for _, explain := range []bool{false, true} {
				out, err := json.Marshal(report.pick(explain))
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(string(out), `"recheck_at"`); got != (!tc.recheck.IsZero() || explain && slices.ContainsFunc(tc.rows, func(r row) bool { return !r.recheck.IsZero() })) {
					t.Errorf("explain=%v: recheck_at present=%v in %s", explain, got, out)
				}
				if got := strings.Contains(string(out), `"recheck_timing"`); got != (tc.timing != "") {
					t.Errorf("explain=%v: recheck_timing present=%v in %s", explain, got, out)
				}
				if strings.Contains(string(out), `"applicable_windows"`) {
					t.Errorf("explain=%v: report claims applicable windows: %s", explain, out)
				}
			}
		})
	}
}
