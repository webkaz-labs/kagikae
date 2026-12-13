package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// The first row is the real-machine acceptance of 2026-12-11: the saved login
// expired on 2026-12-09 while the selected managed login is valid until
// 2027-01-04.
func TestQuotaManagedLoginDecidesCandidates(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 8, 13, 0, time.UTC)
	savedStale := credentialState{State: constants.CredentialStale, ReloginBy: time.Date(2026, 12, 9, 11, 10, 50, 0, time.UTC)}
	savedOK := credentialState{State: constants.CredentialOK, ReloginBy: time.Date(2027, 1, 6, 6, 57, 20, 0, time.UTC)}
	dated := func(at time.Time) *claudeLoginObservation {
		return &claudeLoginObservation{State: constants.ClaudeLoginDated, ObservedAt: now.Add(-time.Minute), LatestExpiresAt: at}
	}
	managedValid := dated(time.Date(2027, 1, 4, 5, 8, 42, 152_000_000, time.UTC))
	soon := now.Add(time.Minute)
	for _, tc := range []struct {
		name       string
		saved      credentialState
		store      string
		managed    *claudeLoginObservation
		blocked    bool
		validUntil time.Time // zero: the observation freshness boundary
		credential string    // zero: the saved state
	}{
		{"saved expired, managed valid", savedStale, string(constants.ReloginWarningStoreManaged), managedValid, false, time.Time{}, ""},
		{"saved expired, isolated home reads the saved login", savedStale, string(constants.ReloginWarningStoreSaved), managedValid, true, time.Time{}, ""},
		{"saved expired, selection unreadable", savedStale, "", managedValid, true, time.Time{}, ""},
		{"managed login past its deadline", savedOK, string(constants.ReloginWarningStoreManaged), dated(now.Add(-time.Hour)), true, time.Time{}, ""},
		{"managed deadline caps the candidate", savedStale, string(constants.ReloginWarningStoreManaged), dated(soon), false, soon, ""},
		{"managed deadline not observed", savedStale, string(constants.ReloginWarningStoreManaged), &claudeLoginObservation{State: constants.ClaudeLoginNotObserved}, false, time.Time{}, ""},
		{"managed deadline not reported", savedStale, string(constants.ReloginWarningStoreManaged), &claudeLoginObservation{State: constants.ClaudeLoginDateNotReported, ObservedAt: now.Add(-time.Minute)}, false, time.Time{}, ""},
		{"managed observation missing", savedStale, string(constants.ReloginWarningStoreManaged), nil, false, time.Time{}, ""},
		{"saved deadline passed after classification", credentialState{State: constants.CredentialExpiring, ReloginBy: now.Add(-time.Minute)}, string(constants.ReloginWarningStoreManaged), managedValid, false, time.Time{}, string(constants.CredentialStale)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capturedAt := now.Add(-time.Hour)
			acc := account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: capturedAt}
			reset := now.Add(3 * time.Hour)
			view := usageView{
				Source: constants.UsageSourceCache, ObservedAt: now.Add(-time.Minute), Delivery: constants.UsageDeliveryCacheReplay,
				cacheOrigin: constants.UsageOriginRemote, Windows: []usagelimit.Window{
					{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 0, ResetsAt: reset},
					{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 0, ResetsAt: reset.Add(24 * time.Hour)},
				},
			}
			wantValidUntil := tc.validUntil
			if wantValidUntil.IsZero() {
				wantValidUntil = view.ObservedAt.Add(usageReadingTTL)
			}

			// quota list and pick
			row := newDecidedQuotaAccountView(acc, view, tc.saved, quotaDecisionCredential(tc.saved, constants.ReloginWarningStore(tc.store), tc.managed, now), now)
			wantCredential := tc.saved.State
			if tc.credential != "" {
				wantCredential = constants.CredentialState(tc.credential)
			}
			if row.Credential != constants.QuotaCredential(wantCredential) || row.ReloginBy != stampOrEmpty(tc.saved.ReloginBy) {
				t.Fatalf("credential = %s %s, want the saved login %+v", row.Credential, row.ReloginBy, tc.saved)
			}
			if got := row.Status == constants.QuotaBlocked; got != tc.blocked {
				t.Fatalf("status = %s, blocked want %v", row.Status, tc.blocked)
			}
			pick := quotaAccountList{Tool: constants.ToolClaude, EvaluatedAt: now, Accounts: []quotaAccountView{row}}.pick(true)
			if got := pick.Explanations[0]; tc.blocked != (constants.QuotaAccountStatus(got.Reason) == constants.QuotaBlocked) ||
				!tc.blocked && (constants.QuotaPickStatus(got.Reason) != constants.QuotaPickSelected || !got.validUntil.Equal(wantValidUntil)) {
				t.Fatalf("pick reason = %s valid until %v, want blocked %v until %v", got.Reason, got.validUntil, tc.blocked, wantValidUntil)
			}

			// watch launch candidates
			watch := quotaSnapshot{Phase: constants.QuotaPhaseComplete, ObservedAt: now, Accounts: []quotaAccount{{
				Tool: constants.ToolClaude, Account: "main", generation: accountGeneration(capturedAt), ReloginWarningStore: constants.ReloginWarningStore(tc.store),
				launchEvidence: &quotaLaunchEvidence{capturedAt: capturedAt, credential: tc.saved, usage: view, managedLogin: tc.managed},
			}}}
			watch.projectLaunchCandidates(now)
			got := watch.LaunchCandidates.Tools[0].Accounts[0]
			if got.Eligible == tc.blocked || tc.blocked && constants.QuotaAccountStatus(got.Reason) != constants.QuotaBlocked ||
				!tc.blocked && !got.ValidUntil.Equal(wantValidUntil) {
				t.Fatalf("launch candidate = %+v, want blocked %v until %v", got, tc.blocked, wantValidUntil)
			}
		})
	}
}

// The watch reads the managed login that decides a managed_login row, on the
// scheduled tick and on a stdin refresh, so the Native candidate mark follows it.
func TestQuotaWatchLaunchCandidateFollowsManagedLogin(t *testing.T) {
	for _, tc := range []struct {
		name     string
		offset   time.Duration
		eligible bool
	}{
		{"managed login expired beside a valid saved login", -time.Hour, false},
		{"managed login valid", 25 * 24 * time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app, capture, home := selectedClaudeDeadlineFixture(t)
			getenv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == constants.QuotaLaunchCandidatesEnv || key == constants.QuotaRefreshProjectionEnv {
					return "1"
				}
				return getenv(key)
			}
			now := app.Now().UTC()
			app.Now = func() time.Time { return now }
			saveExpiringClaudeCapture(t, app, &capture, now, now.Add(30*24*time.Hour))
			seedManagedLoginDeadline(t, app, capture, home, fixtureLoginRevision(now), now, now.Add(tc.offset))

			readAt := now.Add(2 * time.Second)
			fiveReset, weeklyReset := readAt.Add(4*time.Hour), readAt.Add(5*24*time.Hour)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				now = readAt
				body := fmt.Sprintf(`{"five_hour":{"utilization":20,"resets_at":%q},"seven_day":{"utilization":19,"resets_at":%q}}`,
					fiveReset.Format(time.RFC3339Nano), weeklyReset.Format(time.RFC3339Nano))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			ready := make(chan struct{}, 1)
			ready <- struct{}{}
			close(ready)
			code, raw := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, make(chan time.Time), quotaFlags{includeLocalUsage: true}, &quotaRefreshInput{ready: ready})
			})
			mustExit(t, constants.ExitOK, code, raw)
			var projected int
			for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
				var report quotaSnapshot
				if err := json.Unmarshal([]byte(line), &report); err != nil {
					t.Fatalf("invalid watch snapshot: %s (%v)", line, err)
				}
				if report.LaunchCandidates == nil {
					continue
				}
				projected++
				if len(report.Accounts) != 1 || report.Accounts[0].Credential != constants.CredentialOK ||
					report.Accounts[0].ReloginWarningStore != constants.ReloginWarningStoreManaged {
					t.Fatalf("snapshot row did not keep the saved login beside the managed store: %s", line)
				}
				got := report.LaunchCandidates.Tools[0].Accounts[0]
				if got.Eligible != tc.eligible || !tc.eligible && constants.QuotaAccountStatus(got.Reason) != constants.QuotaBlocked {
					t.Fatalf("launch candidate = %+v, want eligible %v: %s", got, tc.eligible, line)
				}
			}
			if projected != 2 {
				t.Fatalf("want the scheduled tick and the refresh to carry candidates, got %d: %s", projected, raw)
			}
		})
	}
}

// A gaps-only tick and a refresh reuse the previous tick's check of the
// managed login while its stored observation and binding stay the same, and
// read it again once either changes. The scheduled tick reads it again.
func TestQuotaWatchReusesManagedLoginCheck(t *testing.T) {
	ctx := t.Context()
	app, capture, home := selectedClaudeDeadlineFixture(t)
	now := app.Now().UTC()
	app.Now = func() time.Time { return now }
	saveExpiringClaudeCapture(t, app, &capture, now, now.Add(30*24*time.Hour))
	first := now.Add(20 * 24 * time.Hour)
	revision := fixtureLoginRevision(now)
	seedManagedLoginDeadline(t, app, capture, home, revision, now, first)
	current := revision
	probes := stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) { return current, nil })
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		reset := now.Add(4 * time.Hour).Format(time.RFC3339Nano)
		body := fmt.Sprintf(`{"five_hour":{"utilization":20,"resets_at":%q},"seven_day":{"utilization":19,"resets_at":%q}}`, reset, reset)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	collector.reportLaunchCandidates = true
	collector.owners = new(sharedUsageOwners)
	collector.retained = map[toolAccount]quotaSampledRow{}
	tick := func(gapsOnly bool) quotaSnapshot {
		t.Helper()
		acquisition := make(quotaAcquisition)
		defer acquisition.release()
		report, _, err := collector.collectUsageWithAcquisition(ctx, true, gapsOnly, nil, acquisition, nil)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	refresh := func() quotaSnapshot {
		t.Helper()
		report, err := app.projectQuotaSnapshot(ctx, collector.owners, collector)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	check := func(step string, report quotaSnapshot, wantProbes int, wantState string, wantEnd time.Time) {
		t.Helper()
		if *probes != wantProbes {
			t.Fatalf("%s: login metadata read %d times, want %d", step, *probes, wantProbes)
		}
		if len(report.Accounts) != 1 || report.Accounts[0].launchEvidence == nil {
			t.Fatalf("%s: no launch evidence: %+v", step, report.Accounts)
		}
		got := report.Accounts[0].launchEvidence.managedLogin
		if got == nil || got.State != constants.ClaudeLoginState(wantState) || !got.LatestExpiresAt.Equal(wantEnd) {
			t.Fatalf("%s: managed login = %+v, want %s %v", step, got, wantState, wantEnd)
		}
	}
	check("scheduled tick", tick(false), 1, string(constants.ClaudeLoginDated), first)
	check("gaps-only tick", tick(true), 1, string(constants.ClaudeLoginDated), first)
	check("refresh", refresh(), 1, string(constants.ClaudeLoginDated), first)
	check("next scheduled tick", tick(false), 2, string(constants.ClaudeLoginDated), first)

	// A revision changed without a new observation keeps the earlier dated
	// deadline until the next scheduled tick verifies the revision.
	current.Modified = revision.Modified.Add(30 * time.Second)
	check("gaps-only tick after an unobserved revision", tick(true), 2, string(constants.ClaudeLoginDated), first)
	report := tick(false)
	if got := report.Accounts[0].launchEvidence.managedLogin; *probes != 3 || got == nil || got.State != constants.ClaudeLoginUnverified {
		t.Fatalf("scheduled tick after an unobserved revision read %d times: %+v, want an unverified observation", *probes, got)
	}
	// The failed check leaves nothing for a gaps-only tick to reuse.
	report = tick(true)
	if got := report.Accounts[0].launchEvidence.managedLogin; *probes != 4 || got == nil || got.State != constants.ClaudeLoginUnverified {
		t.Fatalf("gaps-only tick after a failed check read %d times: %+v, want an unverified observation", *probes, got)
	}
	current = revision
	check("scheduled tick after the revision returned", tick(false), 5, string(constants.ClaudeLoginDated), first)

	// A newer observation of the same login replaces the stored one.
	second := first.Add(24 * time.Hour)
	now = now.Add(time.Minute)
	saveManagedLoginDeadline(t, app, capture, home, revision, now.Add(-time.Second), second)
	check("gaps-only tick after a new observation", tick(true), 6, string(constants.ClaudeLoginDated), second)
	check("refresh after the gaps-only read", refresh(), 6, string(constants.ClaudeLoginDated), second)

	// A receipt that can no longer be read drops the kept check, so the
	// restored bytes are verified again rather than reused.
	receiptPath := filepath.Join(filepath.Dir(home), claudeDeadlineFile)
	receiptBytes, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(receiptPath, []byte("invalid receipt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := refresh().Accounts[0].launchEvidence.managedLogin; *probes != 6 || got == nil || got.State != constants.ClaudeLoginUnverified {
		t.Fatalf("refresh with an unreadable receipt read %d times: %+v, want an unverified observation", *probes, got)
	}
	if err := os.WriteFile(receiptPath, receiptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	check("refresh after the receipt was restored", refresh(), 7, string(constants.ClaudeLoginDated), second)

	// Another tool's account of the same name keeps no check and leaves this
	// one in place.
	other := capture
	other.Tool = constants.ToolCodex
	if got := collector.claudeLogins.observe(ctx, app, other, now, false); got != nil {
		t.Fatalf("a Codex account got a Claude login observation: %+v", got)
	}
	if got := collector.claudeLogins.observe(ctx, app, capture, now, true); *probes != 7 || got == nil || !got.LatestExpiresAt.Equal(second) {
		t.Fatalf("check after a same-name Codex account read %d times: %+v", *probes, got)
	}

	// A scheduled tick that does not check the managed login leaves no earlier
	// check for the next gaps-only tick.
	setIsolated := func(name string) {
		t.Helper()
		if _, err := app.mutateState(func(st *state.State) {
			st.Synced = map[string]string{}
			if name != "" {
				st.Synced[constants.ToolClaude] = name
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	setIsolated(capture.Name)
	if report := tick(false); *probes != 7 || report.Accounts[0].launchEvidence.managedLogin != nil {
		t.Fatalf("scheduled tick for the isolated home read %d times: %+v", *probes, report.Accounts[0].launchEvidence.managedLogin)
	}
	setIsolated("")
	check("gaps-only tick after an unchecked scheduled tick", tick(true), 8, string(constants.ClaudeLoginDated), second)

	// Reselecting the store changes the binding, so the stored observation no
	// longer matches it.
	selector := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(capture.Name)), claudeNativeSelectorName)
	reselectedAt := now.Add(-2 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(selector, reselectedAt, reselectedAt); err != nil {
		t.Fatal(err)
	}
	report = refresh()
	if got := report.Accounts[0].launchEvidence.managedLogin; *probes != 9 || got == nil || got.State != constants.ClaudeLoginUnverified {
		t.Fatalf("refresh after reselection read %d times: %+v, want an unverified observation", *probes, got)
	}
}
