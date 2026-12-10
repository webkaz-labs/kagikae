package cmd

import (
	"context"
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
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// The first row is the real-machine acceptance of 2026-12-11: the saved login
// expired on 2026-12-09 while the selected managed login is valid until
// 2027-01-04, so only a switch with kae use cannot use the account.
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
	}{
		{"saved expired, managed valid", savedStale, constants.ReloginWarningStoreManaged, managedValid, false, time.Time{}},
		{"saved expired, isolated home reads the saved login", savedStale, constants.ReloginWarningStoreSaved, managedValid, true, time.Time{}},
		{"saved expired, selection unreadable", savedStale, "", managedValid, true, time.Time{}},
		{"managed login past its deadline", savedOK, constants.ReloginWarningStoreManaged, dated(now.Add(-time.Hour)), true, time.Time{}},
		{"managed deadline caps the candidate", savedStale, constants.ReloginWarningStoreManaged, dated(soon), false, soon},
		{"managed deadline not observed", savedStale, constants.ReloginWarningStoreManaged, &claudeLoginObservation{State: constants.ClaudeLoginNotObserved}, false, time.Time{}},
		{"managed deadline not reported", savedStale, constants.ReloginWarningStoreManaged, &claudeLoginObservation{State: constants.ClaudeLoginDateNotReported, ObservedAt: now.Add(-time.Minute)}, false, time.Time{}},
		{"managed observation missing", savedStale, constants.ReloginWarningStoreManaged, nil, false, time.Time{}},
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
			row := newDecidedQuotaAccountView(acc, view, tc.saved, quotaDecisionCredential(tc.saved, tc.store, tc.managed, now), now)
			if row.Credential != tc.saved.State || row.ReloginBy != stampOrEmpty(tc.saved.ReloginBy) {
				t.Fatalf("credential = %s %s, want the saved login %+v", row.Credential, row.ReloginBy, tc.saved)
			}
			if got := row.Status == constants.QuotaBlocked; got != tc.blocked {
				t.Fatalf("status = %s, blocked want %v", row.Status, tc.blocked)
			}
			pick := quotaAccountList{Tool: constants.ToolClaude, EvaluatedAt: now, Accounts: []quotaAccountView{row}}.pick(true)
			if got := pick.Explanations[0]; tc.blocked != (got.Reason == constants.QuotaBlocked) ||
				!tc.blocked && (got.Reason != constants.QuotaPickSelected || !got.validUntil.Equal(wantValidUntil)) {
				t.Fatalf("pick reason = %s valid until %v, want blocked %v until %v", got.Reason, got.validUntil, tc.blocked, wantValidUntil)
			}

			// watch launch candidates
			watch := quotaSnapshot{Phase: constants.QuotaPhaseComplete, ObservedAt: now, Accounts: []quotaAccount{{
				Tool: constants.ToolClaude, Account: "main", generation: accountGeneration(capturedAt), ReloginWarningStore: tc.store,
				launchEvidence: &quotaLaunchEvidence{capturedAt: capturedAt, credential: tc.saved, usage: view, managedLogin: tc.managed},
			}}}
			watch.projectLaunchCandidates(now)
			got := watch.LaunchCandidates.Tools[0].Accounts[0]
			if got.Eligible == tc.blocked || tc.blocked && got.Reason != constants.QuotaBlocked ||
				!tc.blocked && !got.ValidUntil.Equal(wantValidUntil) {
				t.Fatalf("launch candidate = %+v, want blocked %v until %v", got, tc.blocked, wantValidUntil)
			}
		})
	}
}

func TestQuotaListReportsManagedLoginDecision(t *testing.T) {
	for _, tc := range []struct {
		name    string
		offset  time.Duration
		blocked bool
	}{
		{"managed login valid", 25 * 24 * time.Hour, false},
		{"managed login expired", -time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app, capture, home := selectedClaudeDeadlineFixture(t)
			now := app.Now().UTC()
			// The selection time must precede the listing for a managed selection.
			selector := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(capture.Name)), claudeNativeSelectorName)
			selectedAt := now.Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(selector, selectedAt, selectedAt); err != nil {
				t.Fatal(err)
			}
			pinned, err := app.withCanonicalClaudeData(ctx)
			if err != nil {
				t.Fatal(err)
			}
			owner := pinned.claudeDeadlineOwner(ctx, capture, home)
			if owner == "" {
				t.Fatal("fixture has no verified managed login")
			}
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute).Truncate(time.Second)}
			previous := probeClaudeLoginRevision
			t.Cleanup(func() { probeClaudeLoginRevision = previous })
			probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
				return revision, nil
			}
			observedAt := now.Add(-time.Second)
			deadline := now.Add(tc.offset)
			pinned.saveClaudeLoginDeadline(ctx, capture, home, revision, claude.LoginDeadline{Reported: true, Latest: deadline}, observedAt, owner,
				func(context.Context) bool { return true })

			report, err := app.listQuotaAccounts(ctx, constants.ToolClaude, true)
			if err != nil || len(report.Accounts) != 1 {
				t.Fatalf("report = %+v, err = %v", report, err)
			}
			row := report.Accounts[0]
			if row.ReloginWarningStore != constants.ReloginWarningStoreManaged || row.SharedLoginObservation == nil ||
				row.SharedLoginObservation.State != constants.ClaudeLoginDated || !row.SharedLoginObservation.LatestExpiresAt.Equal(deadline) ||
				!row.SharedLoginObservation.CheckedAt.IsZero() {
				t.Fatalf("row did not name the managed login that decides it: %+v %+v", row, row.SharedLoginObservation)
			}
			if got := row.Status == constants.QuotaBlocked; got != tc.blocked {
				t.Fatalf("status = %s, blocked want %v", row.Status, tc.blocked)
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
			selector := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(capture.Name)), claudeNativeSelectorName)
			selectedAt := now.Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(selector, selectedAt, selectedAt); err != nil {
				t.Fatal(err)
			}
			ref := account.SecretRef(capture.Tool, capture.Name, credentialArtifactName(capture.Tool))
			capture.Version, capture.Driver = 1, constants.DriverClaudeFilePatch
			capture.Artifacts = map[string]account.Artifact{
				credentialArtifactName(capture.Tool): {Kind: constants.KindJSONPointer, Pointer: "/claudeAiOauth", Present: true, SecretRef: ref},
			}
			if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
				t.Fatal(err)
			}
			mem := secrettest.NewMem()
			mem.Values[ref] = []byte(endOfLifeClaudeCred(now, 30*24*time.Hour, quotaTokenCanary))
			app.backendForTest = mem

			pinned, err := app.withCanonicalClaudeData(ctx)
			if err != nil {
				t.Fatal(err)
			}
			owner := pinned.claudeDeadlineOwner(ctx, capture, home)
			if owner == "" {
				t.Fatal("fixture has no verified managed login")
			}
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute).Truncate(time.Second)}
			previous := probeClaudeLoginRevision
			t.Cleanup(func() { probeClaudeLoginRevision = previous })
			probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
				return revision, nil
			}
			pinned.saveClaudeLoginDeadline(ctx, capture, home, revision, claude.LoginDeadline{Reported: true, Latest: now.Add(tc.offset)},
				now.Add(-time.Second), owner, func(context.Context) bool { return true })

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
				if got.Eligible != tc.eligible || !tc.eligible && got.Reason != constants.QuotaBlocked {
					t.Fatalf("launch candidate = %+v, want eligible %v: %s", got, tc.eligible, line)
				}
			}
			if projected != 2 {
				t.Fatalf("want the scheduled tick and the refresh to carry candidates, got %d: %s", projected, raw)
			}
		})
	}
}
