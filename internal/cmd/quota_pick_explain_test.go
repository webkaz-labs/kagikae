package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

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
	weekly := []string{constants.UsageWindowSevenDay}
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
		status  constants.QuotaPickStatus
		recheck time.Time
		timing  constants.QuotaRecheckTiming
		// evaluated is when the pick runs, after the listing at now.
		evaluated time.Time
		// golden names the Native fixture that must equal the watch's
		// launch_candidates for this scenario (see nativeLaunchGolden).
		golden string
	}{{
		name: "weekly only beside both windows",
		rows: []row{
			{"main", "", []window{seven(10, later)}, string(constants.QuotaPickSelected), weekly, constants.UsageWindowSevenDay, time.Time{}},
			{"side", "", []window{five(40, early), seven(20, later)}, constants.QuotaPickLowerHeadroom, both, constants.UsageWindowFiveHour, time.Time{}},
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
			{"alt", string(constants.CredentialStale), []window{five(10, early), seven(10, later)}, string(constants.QuotaBlocked), nil, "", time.Time{}},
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
		name: "blocked account and exhausted weekly-only account",
		rows: []row{
			{"alt", string(constants.CredentialStale), []window{five(100, late), seven(100, later)}, string(constants.QuotaBlocked), nil, "", time.Time{}},
			{"main", "", []window{seven(100, later)}, constants.QuotaPickExhausted, weekly, constants.UsageWindowSevenDay, later},
		},
		status:  constants.QuotaPickNoEligibleAccount,
		recheck: later,
		timing:  constants.QuotaPickRecheckKnown,
	}, {
		name: "exhausted window reset after the listing",
		rows: []row{
			{"main", "", []window{five(100, early), seven(30, later)}, constants.QuotaPickMissingRequiredWindow, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status:    constants.QuotaPickNoEligibleAccount,
		evaluated: early,
	}, {
		// The 2026-12-11 acceptance shape, seen on Claude; the rule is
		// tool-independent. A five-hour window at 0% without a reset has not
		// started and counts as fully remaining.
		name: "five-hour window not started",
		rows: []row{
			{"main", "", []window{five(0, time.Time{}), seven(99, later)}, constants.QuotaPickLowerHeadroom, both, constants.UsageWindowSevenDay, time.Time{}},
			{"side", "", []window{five(46, early), seven(25, later)}, constants.QuotaPickLowerHeadroom, both, constants.UsageWindowFiveHour, time.Time{}},
			{"zeta", "", []window{five(0, time.Time{}), seven(0, time.Time{})}, string(constants.QuotaPickSelected), both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickSelected,
	}, {
		name: "eligible account beside an exhausted one",
		rows: []row{
			{"main", "", []window{five(100, late), seven(30, later)}, constants.QuotaPickExhausted, both, constants.UsageWindowFiveHour, late},
			{"side", "", []window{five(10, early), seven(70, later)}, string(constants.QuotaPickSelected), both, constants.UsageWindowSevenDay, time.Time{}},
			{"zeta", "", []window{five(10, time.Time{}), seven(10, later)}, constants.QuotaPickMissingReset, both, constants.UsageWindowFiveHour, time.Time{}},
		},
		status: constants.QuotaPickSelected,
		golden: "launch_candidates_selected_beside_exhausted.json",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaAccountList{SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, EvaluatedAt: now}
			watch := quotaSnapshot{Phase: constants.QuotaPhaseComplete, ObservedAt: now}
			for _, r := range tc.rows {
				var windows []usagelimit.Window
				for _, w := range r.windows {
					minutes := w.minutes
					if minutes == 0 {
						minutes = map[string]int{constants.UsageWindowFiveHour: 300, constants.UsageWindowSevenDay: 10080}[w.id]
					}
					windows = append(windows, usagelimit.Window{ID: w.id, Minutes: minutes, UsedPercent: w.used, ResetsAt: w.reset})
				}
				acc := account.Account{Tool: constants.ToolCodex, Name: r.name, CapturedAt: now.Add(-time.Hour)}
				entry := usageEntry{Tool: acc.Tool, Origin: constants.UsageOriginRemote, ObservedAt: now.Add(-time.Minute), Windows: windows}
				view := cachedUsageView(entry, usagelimit.Fresh(entry.Windows, now), now)
				credential := credentialState{State: constants.CredentialState(r.credential)}
				report.Accounts = append(report.Accounts, newQuotaAccountView(acc, view, credential, now))
				watch.Accounts = append(watch.Accounts, quotaAccount{
					Tool: constants.ToolName(acc.Tool), Account: acc.Name, generation: accountGeneration(acc.CapturedAt),
					launchEvidence: &quotaLaunchEvidence{capturedAt: acc.CapturedAt, credential: credential, usage: view},
				})
			}
			if !tc.evaluated.IsZero() {
				report.EvaluatedAt = tc.evaluated
			}
			pick := report.pick(true)
			if pick.Status != tc.status || !pick.RecheckAt.Equal(tc.recheck) || pick.RecheckTiming != tc.timing {
				t.Fatalf("pick status=%s recheck=%v timing=%q", pick.Status, pick.RecheckAt, pick.RecheckTiming)
			}
			if tc.evaluated.IsZero() {
				watch.projectLaunchCandidates(now)
				got := watch.LaunchCandidates.Tools[0]
				if got.Status != pick.Status || got.RecheckAt != pick.RecheckAt || got.RecheckTiming != pick.RecheckTiming ||
					len(got.Accounts) != len(pick.Explanations) {
					t.Fatalf("watch advice diverged from the pick: %+v", got)
				}
				for i, candidate := range got.Accounts {
					cli := pick.Explanations[i]
					if candidate.Reason != cli.Reason || candidate.LimitingWindow != cli.LimitingWindow ||
						candidate.RecheckAt != cli.RecheckAt || !slices.Equal(candidate.RequiredWindows, cli.RequiredWindows) ||
						candidate.Eligible != (cli.MinRemainingPercent > 0) || candidate.Eligible && !candidate.ValidUntil.After(now) {
						t.Errorf("watch advice for %s diverged from the pick: %+v", candidate.Account, candidate)
					}
				}
				if tc.golden != "" {
					nativeLaunchGolden(t, tc.golden, watch.LaunchCandidates)
				}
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

func TestQuotaLaunchCandidatesWatch(t *testing.T) {
	env := map[string]string{}
	for _, tc := range []struct {
		name                   string
		mode                   quotaFlags
		optIn, localOnly, want bool
		refresh                bool
	}{
		{name: "normal overview", mode: quotaFlags{includeLocalUsage: true}, optIn: true, want: true, refresh: true},
		{name: "normal overview without opt-in", mode: quotaFlags{includeLocalUsage: true}},
		{name: "ordinary watch", optIn: true},
		{name: "local-only watch", optIn: true, localOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env[constants.QuotaLaunchCandidatesEnv] = ""
			if tc.optIn {
				env[constants.QuotaLaunchCandidatesEnv] = "1"
			}
			env[constants.QuotaRefreshProjectionEnv] = "1"
			app := testApp(t, env)
			capturedAt := app.Now().Add(547 * time.Nanosecond)
			now := capturedAt
			app.Now = func() time.Time { return now }
			const tool, name = constants.ToolClaude, "main"
			ref := account.SecretRef(tool, name, credentialArtifactName(tool))
			saveQuotaWatchClaudeCapture(t, app, name, ref)
			mem := secrettest.NewMem()
			mem.Values[ref] = []byte(endOfLifeClaudeCred(capturedAt, 3*24*time.Hour, quotaTokenCanary))
			counter := &countingBackend{Backend: mem, gets: map[string]int{}}
			app.backendForTest = counter
			probeAt := capturedAt.Add(time.Minute)
			now = probeAt
			readAt := probeAt.Add(2 * time.Second)
			fiveReset, weeklyReset := readAt.Add(4*time.Minute), readAt.Add(5*24*time.Hour)
			calls := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
					t.Fatal("unexpected quota request")
				}
				now = readAt
				body := fmt.Sprintf(`{"five_hour":{"utilization":20,"resets_at":%q},"seven_day":{"utilization":19,"resets_at":%q},"ignored":%q}`,
					fiveReset.Format(time.RFC3339Nano), weeklyReset.Format(time.RFC3339Nano), quotaIdentityCanary)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			ticks := make(chan time.Time)
			var refresh *quotaRefreshInput
			if tc.refresh {
				ready := make(chan struct{}, 1)
				ready <- struct{}{}
				close(ready)
				refresh = &quotaRefreshInput{ready: ready}
			} else {
				close(ticks)
			}
			code, raw := captureStdout(t, func() int {
				opts := commonOpts{Format: formatJSON}
				if tc.localOnly {
					return runLocalQuotaWatch(t.Context(), app, opts, ticks, nil)
				}
				return runQuotaWatchWithUsage(t.Context(), app, opts, ticks, tc.mode, refresh)
			})
			mustExit(t, constants.ExitOK, code, raw)
			for _, canary := range []string{quotaTokenCanary, quotaIdentityCanary, app.Env.Home, ref} {
				if strings.Contains(raw, canary) {
					t.Fatalf("snapshot leaked %q", canary)
				}
			}
			wantReads := 2
			if tc.refresh {
				wantReads++
			}
			if tc.mode.includeLocalUsage && (calls != 1 || counter.gets[ref] != wantReads) ||
				tc.localOnly && (calls != 0 || counter.gets[ref] != 0) {
				t.Fatalf("watch used %d provider requests and %d credential reads", calls, counter.gets[ref])
			}
			var projected int
			for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
				var report quotaSnapshot
				if err := json.Unmarshal([]byte(line), &report); err != nil || report.Event != constants.QuotaEventSnapshot {
					t.Fatalf("invalid watch snapshot: %s (%v)", line, err)
				}
				candidate := report.LaunchCandidates
				if candidate == nil {
					continue
				}
				projected++
				if report.Phase != constants.QuotaPhaseComplete || !candidate.EvaluatedAt.Equal(readAt) || len(candidate.Tools) != 1 {
					t.Fatalf("unexpected candidate snapshot: %s", line)
				}
				group := candidate.Tools[0]
				if group.Tool != tool || group.Status != constants.QuotaPickSelected || len(group.Accounts) != 1 {
					t.Fatalf("unexpected candidate group: %+v", group)
				}
				row := group.Accounts[0]
				wantObserved := readAt
				if report.RefreshProjection {
					wantObserved = probeAt
				}
				if row.Account != name || row.QuotaGeneration != accountGeneration(capturedAt) ||
					len(report.Accounts) != 1 || report.Accounts[0].QuotaGeneration != row.QuotaGeneration ||
					!row.Eligible || constants.QuotaPickStatus(row.Reason) != constants.QuotaPickSelected || row.LimitingWindow != constants.UsageWindowFiveHour ||
					row.Source != constants.UsageOriginRemote || !row.ObservedAt.Equal(wantObserved) ||
					!row.ValidUntil.Equal(fiveReset) || len(row.Windows) != 2 || row.MinRemainingPercent != 80 {
					t.Fatalf("candidate did not retain typed live evidence: %+v", row)
				}
			}
			var wantProjected int
			if tc.want {
				wantProjected++
				if tc.refresh {
					wantProjected++
				}
			}
			if projected != wantProjected {
				t.Fatalf("expected %d candidate projections, got %d: %s", wantProjected, projected, raw)
			}
		})
	}
}

func TestQuotaLaunchCandidatesUsesPrimaryEvidenceAtEvaluation(t *testing.T) {
	now := time.Date(2026, 12, 9, 1, 2, 3, 456, time.UTC)
	five := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 23, ResetsAt: now.Add(time.Second)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 34, ResetsAt: now.Add(24 * time.Hour)}
	for _, tc := range []struct {
		name                        string
		windows                     []usagelimit.Window
		now, capturedAt, observedAt time.Time
		reason                      string
		clockReversed, rejected     bool
	}{
		{
			name: "display-only five hour", windows: []usagelimit.Window{weekly}, now: now,
			capturedAt: now.Add(-time.Hour), observedAt: now, reason: constants.QuotaPickMissingRequiredWindow,
		},
		{
			name: "elapsed before publication", windows: []usagelimit.Window{five, weekly}, now: five.ResetsAt,
			capturedAt: now.Add(-time.Hour), observedAt: now, reason: constants.QuotaPickMissingRequiredWindow,
		},
		{
			name: "same label recaptured after observation", windows: []usagelimit.Window{five, weekly}, now: now,
			capturedAt: now.Add(-time.Second), observedAt: now.Add(-time.Minute), reason: string(constants.QuotaStale),
		},
		{
			name: "evidence reached freshness boundary", windows: []usagelimit.Window{five, weekly}, now: now,
			capturedAt: now.Add(-time.Hour), observedAt: now.Add(-usageReadingTTL), reason: string(constants.QuotaStale),
		},
		{
			name: "watch request authentication rejected", windows: []usagelimit.Window{five, weekly}, now: now,
			capturedAt: now.Add(-time.Hour), observedAt: now, reason: string(constants.QuotaBlocked), rejected: true,
		},
		{
			name: "capture appears after the snapshot", windows: []usagelimit.Window{five, weekly}, now: now.Add(500 * time.Millisecond),
			capturedAt: now.Add(time.Nanosecond), observedAt: now.Add(time.Nanosecond), reason: string(constants.QuotaStatusUnknown),
		},
		{
			name: "rollback after reading", windows: []usagelimit.Window{five, weekly}, now: now.Add(-time.Nanosecond),
			capturedAt: now.Add(-time.Hour), observedAt: now,
		},
		{
			name: "rollback within collection despite recovery", windows: []usagelimit.Window{five, weekly}, now: now,
			capturedAt: now.Add(-time.Hour), observedAt: now, clockReversed: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := usageView{
				Source: constants.UsageSourceCache, ObservedAt: tc.observedAt, Windows: tc.windows,
				Delivery: constants.UsageDeliveryCacheReplay, cacheOrigin: constants.UsageOriginRemote,
			}
			display := view
			display.Windows = []usagelimit.Window{five, weekly}
			view.claudeDisplay = &claudeQuotaDisplay{reading: display, replay: true}
			row := quotaAccount{
				Tool: constants.ToolClaude, Account: "main", generation: accountGeneration(tc.capturedAt), Usage: view.report(),
				launchEvidence: &quotaLaunchEvidence{capturedAt: tc.capturedAt, usage: view},
			}
			row.launchEvidence.rejectedRequest = tc.rejected
			report := quotaSnapshot{
				Phase: constants.QuotaPhaseComplete, ObservedAt: now, Accounts: []quotaAccount{row}, clockReversed: tc.clockReversed,
			}
			if tc.capturedAt.After(now) {
				capturedAt := now.Add(-time.Hour)
				display.ObservedAt = now
				report.Accounts = append(report.Accounts, quotaAccount{
					Tool: constants.ToolClaude, Account: "side", generation: accountGeneration(capturedAt),
					launchEvidence: &quotaLaunchEvidence{capturedAt: capturedAt, usage: display},
				})
			}
			report.projectLaunchCandidates(tc.now)
			if tc.reason == "" {
				if report.LaunchCandidates != nil {
					t.Fatalf("rollback supplied candidate evidence: %+v", report.LaunchCandidates)
				}
				return
			}
			if len(row.Usage.Windows) != 2 {
				t.Fatal("fixture did not expose separate display evidence")
			}
			got := report.LaunchCandidates.Tools[0].Accounts[0]
			wantGeneration := row.generation
			if tc.capturedAt.After(report.ObservedAt) {
				wantGeneration = ""
				peer := report.LaunchCandidates.Tools[0].Accounts[1]
				if !peer.Eligible || constants.QuotaPickStatus(peer.Reason) != constants.QuotaPickSelected {
					t.Fatalf("future registration suppressed healthy peer: %+v", peer)
				}
			}
			if report.LaunchCandidates.EvaluatedAt != tc.now || got.QuotaGeneration != wantGeneration ||
				report.Accounts[0].QuotaGeneration != wantGeneration ||
				got.Reason != tc.reason || got.Eligible || !got.ValidUntil.IsZero() {
				t.Fatalf("candidate used display, an old capture or the wrong clock: %+v", got)
			}
		})
	}
}

func TestQuotaLaunchCandidatesKeepsRejectionAcrossRefresh(t *testing.T) {
	for _, refreshGaps := range []bool{false, true} {
		name := "read-only refresh"
		if refreshGaps {
			name = "gap refresh during cooldown"
		}
		t.Run(name, func(t *testing.T) {
			env := map[string]string{
				constants.QuotaLaunchCandidatesEnv:  "1",
				constants.QuotaRefreshProjectionEnv: "1",
			}
			if refreshGaps {
				env[constants.QuotaRefreshGapsEnv] = "1"
			}
			app := testApp(t, env)
			const tool, accountName = constants.ToolCodex, "main"
			capturedAt := app.Now()
			quotaTestAccount(t, app, tool, accountName, "")
			now := capturedAt.Add(2 * time.Minute)
			app.Now = func() time.Time { return now }
			windows := []usagelimit.Window{
				{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 40, ResetsAt: now.Add(time.Hour)},
				{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 32, ResetsAt: now.Add(24 * time.Hour)},
			}
			app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{
				accountName: {CapturedAt: capturedAt, ReceivedAt: now.Add(-time.Minute), Windows: windows},
			}, now)
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.Method != http.MethodGet || !usageRequestAllowed(req) {
					t.Fatal("unexpected quota request")
				}
				return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			})}
			ready := make(chan struct{}, 1)
			ready <- struct{}{}
			close(ready)
			code, raw := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, make(chan time.Time),
					quotaFlags{includeLocalUsage: true}, &quotaRefreshInput{ready: ready})
			})
			mustExit(t, constants.ExitOK, code, raw)
			var requested []bool
			for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
				var snapshot quotaSnapshot
				if err := json.Unmarshal([]byte(line), &snapshot); err != nil {
					t.Fatal(err)
				}
				if snapshot.LaunchCandidates == nil {
					continue
				}
				requested = append(requested, snapshot.RefreshProjection)
				candidate := snapshot.LaunchCandidates.Tools[0].Accounts[0]
				row := snapshot.Accounts[0]
				if candidate.Eligible || constants.QuotaAccountStatus(candidate.Reason) != constants.QuotaBlocked || row.Usage == nil ||
					!sameUsageWindows(row.Usage.Windows, windows) ||
					(row.RequestAuthentication == constants.QuotaRequestAuthRejected) == snapshot.RefreshProjection {
					t.Fatalf("incorrect quota rejection or display: %s", line)
				}
			}
			if requests != 1 || !slices.Equal(requested, []bool{false, true}) {
				t.Fatalf("provider requests=%d, refresh order=%v", requests, requested)
			}
		})
	}
}

func TestQuotaLaunchCandidatesRejectionRecovery(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	const tool, name = constants.ToolCodex, "main"
	key := toolAccount{tool, name}
	capturedAt := now.Add(-time.Hour)
	gen := accountGeneration(capturedAt)
	scope := quotaRequestScope{authorization: quotaTokenCanary, accountHeader: quotaIdentityCanary}
	changedScope := scope
	changedScope.authorization += "-changed"
	windows := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 40, ResetsAt: now.Add(time.Hour)},
		{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 32, ResetsAt: now.Add(24 * time.Hour)},
	}
	for _, tc := range []struct {
		name             string
		probeScope       quotaRequestScope
		recaptured       bool
		acceptedResponse bool
		managedResponse  bool
		wantEligible     bool
	}{
		{name: "same request scope", probeScope: scope},
		{name: "request scope unavailable"},
		{name: "verified scope changed", probeScope: changedScope, wantEligible: true},
		{name: "new capture", recaptured: true, wantEligible: true},
		{name: "accepted usage response", acceptedResponse: true, wantEligible: true},
		{name: "accepted verified App Server response", managedResponse: true, wantEligible: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			collector := &quotaCollector{reportLaunchCandidates: true}
			collector.recordLaunchRejection(key, gen, scope)
			collector.observeLaunchRequestScope(key, gen, tc.probeScope)
			at := capturedAt
			if tc.recaptured {
				at = at.Add(time.Minute)
			}
			report := quotaSnapshot{
				Phase: constants.QuotaPhaseComplete, ObservedAt: now,
				Accounts: []quotaAccount{{
					Tool: tool, Account: name, generation: accountGeneration(at),
					launchEvidence: &quotaLaunchEvidence{capturedAt: at, acceptedResponse: tc.acceptedResponse},
				}},
				managedFallback: map[toolAccount]managedCodexReceipt{
					key: {CapturedAt: at, ReceivedAt: now.Add(-time.Minute), Windows: windows},
				},
			}
			if tc.managedResponse {
				report.managedCodexReceipts = map[string]managedCodexReceipt{
					name: {CapturedAt: at, ReceivedAt: now, Windows: windows},
				}
			}
			collector.projectLaunchCandidates(&report, now)
			row := report.LaunchCandidates.Tools[0].Accounts[0]
			_, rejected := collector.launchRejections[key]
			if row.Eligible != tc.wantEligible || rejected == tc.wantEligible ||
				(!row.Eligible && constants.QuotaAccountStatus(row.Reason) != constants.QuotaBlocked) {
				t.Errorf("candidate eligible=%v, reason=%q, retained rejection=%v", row.Eligible, row.Reason, rejected)
			}
		})
	}
}

// nativeLaunchGolden holds the watch's launch_candidates for one scenario to a
// fixture the Native overview's own test decodes and renders
// (desktop/internal/overview/launch_candidates_golden_test.go), so the reasons
// and recheck times the CLI explains are the ones Native shows. A producer
// change fails here; regenerate the fixture by pasting got, then run the
// desktop test, which must still accept it.
func nativeLaunchGolden(t *testing.T, name string, candidates *quotaLaunchCandidates) {
	t.Helper()
	got, err := json.MarshalIndent(candidates, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "desktop", "internal", "overview", "testdata", name)
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Native fixture %s: %v\ngot:\n%s", path, err, got)
	}
	if strings.TrimSpace(string(want)) != string(got) {
		t.Fatalf("watch launch_candidates differ from the Native fixture %s\ngot:\n%s", path, got)
	}
}
