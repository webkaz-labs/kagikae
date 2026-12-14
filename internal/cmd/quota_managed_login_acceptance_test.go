package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
)

// fixtureLoginRevision is a settled login item revision for an observation at now.
func fixtureLoginRevision(now time.Time) keychain.LoginItemRevision {
	return keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute).Truncate(time.Second)}
}

// seedManagedLoginDeadline selects the fixture's managed login before now,
// stubs the login item revision as revision and publishes a verified deadline
// observation bound to it.
func seedManagedLoginDeadline(t *testing.T, app *App, capture account.Account, home string, revision keychain.LoginItemRevision, now, deadline time.Time) {
	t.Helper()
	selector := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(capture.Name)), claudeNativeSelectorName)
	selectedAt := now.Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(selector, selectedAt, selectedAt); err != nil {
		t.Fatal(err)
	}
	stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) { return revision, nil })
	saveManagedLoginDeadline(t, app, capture, home, revision, now.Add(-time.Second), deadline)
}

// saveManagedLoginDeadline publishes a deadline observation made at
// observedAt for the selected managed login, bound to revision.
func saveManagedLoginDeadline(t *testing.T, app *App, capture account.Account, home string, revision keychain.LoginItemRevision, observedAt, deadline time.Time) {
	t.Helper()
	ctx := t.Context()
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner := pinned.claudeDeadlineOwner(ctx, capture, home)
	if owner == "" {
		t.Fatal("fixture has no verified managed login")
	}
	pinned.saveClaudeLoginDeadline(ctx, capture, home, revision, claude.LoginDeadline{Reported: true, Latest: deadline},
		observedAt, owner, constants.ClaudeRevisionObserverRelogin, func(context.Context) bool { return true })
}

// saveExpiringClaudeCapture gives the fixture's capture a saved login whose
// deadline is expiresAt, captured at capturedAt.
func saveExpiringClaudeCapture(t *testing.T, app *App, capture *account.Account, capturedAt, expiresAt time.Time) {
	t.Helper()
	ref := account.SecretRef(capture.Tool, capture.Name, credentialArtifactName(capture.Tool))
	capture.Version, capture.Driver, capture.CapturedAt = 1, constants.DriverClaudeFilePatch, capturedAt
	capture.Artifacts = map[string]account.Artifact{
		credentialArtifactName(capture.Tool): {Kind: constants.KindJSONPointer, Pointer: "/claudeAiOauth", Present: true, SecretRef: ref},
	}
	if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), *capture); err != nil {
		t.Fatal(err)
	}
	mem := secrettest.NewMem()
	mem.Values[ref] = []byte(endOfLifeClaudeCred(capturedAt, expiresAt.Sub(capturedAt), quotaTokenCanary))
	app.backendForTest = mem
}

// The real-machine acceptance of 2026-12-11 through quota pick --explain: the
// saved login captured 2026-12-06 expired on 2026-12-09, and the selected
// managed login is valid until 2027-01-04. The clock advances on every read, as
// a real one does while the deadline check runs.
func TestQuotaPickAcceptanceManagedLoginBesideExpiredSavedLogin(t *testing.T) {
	evaluatedAt := time.Date(2026, 12, 10, 15, 8, 13, 0, time.UTC)
	capturedAt := time.Date(2026, 12, 6, 16, 34, 56, 0, time.UTC)
	savedEnd := time.Date(2026, 12, 9, 11, 10, 50, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		managed time.Time
		blocked bool
	}{
		{"saved expired, managed valid", time.Date(2027, 1, 4, 5, 8, 42, 152_000_000, time.UTC), false},
		{"saved expired, managed expired", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			clock := evaluatedAt
			app.Now = func() time.Time {
				clock = clock.Add(time.Microsecond)
				return clock
			}
			saveExpiringClaudeCapture(t, app, &capture, capturedAt, savedEnd)
			seedManagedLoginDeadline(t, app, capture, home, fixtureLoginRevision(evaluatedAt), evaluatedAt, tc.managed)

			code, raw := captureStdout(t, func() int {
				return runQuotaAccountView(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, true, true)
			})
			mustExit(t, constants.ExitOK, code, raw)
			var report struct {
				Explanations []struct {
					Account     string `json:"account"`
					Status      string `json:"status"`
					Credential  string `json:"credential"`
					ReloginBy   string `json:"relogin_by"`
					Store       string `json:"relogin_warning_store"`
					Observation *struct {
						State           string    `json:"state"`
						LatestExpiresAt time.Time `json:"latest_expires_at"`
						CheckedAt       time.Time `json:"checked_at"`
					} `json:"shared_config_login_observation"`
				} `json:"explanations"`
			}
			if err := json.Unmarshal([]byte(raw), &report); err != nil || len(report.Explanations) != 1 {
				t.Fatalf("pick report = %s (%v)", raw, err)
			}
			row := report.Explanations[0]
			if got := constants.QuotaAccountStatus(row.Status) == constants.QuotaBlocked; got != tc.blocked {
				t.Fatalf("status = %s, blocked want %v: %s", row.Status, tc.blocked, raw)
			}
			if constants.CredentialState(row.Credential) != constants.CredentialStale || row.ReloginBy != "2026-12-09T11:10:50Z" {
				t.Fatalf("saved login = %s %s, want stale 2026-12-09T11:10:50Z: %s", row.Credential, row.ReloginBy, raw)
			}
			if constants.ReloginWarningStore(row.Store) != constants.ReloginWarningStoreManaged || row.Observation == nil ||
				constants.ClaudeLoginState(row.Observation.State) != constants.ClaudeLoginDated || !row.Observation.LatestExpiresAt.Equal(tc.managed) ||
				!row.Observation.CheckedAt.IsZero() {
				t.Fatalf("pick did not report the managed login that decides it: %s", raw)
			}
		})
	}
}

// Read-only commands evaluate the managed login's deadline without recording
// its item revision: only a route that publishes a deadline observation writes
// claude-login-revisions.json or takes its lock (DATA-MODEL § Claude login
// revisions).
func TestReadOnlyCommandsLeaveTheLoginRevisionRecordAlone(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 8, 13, 0, time.UTC)
	app, capture, home := selectedClaudeDeadlineFixture(t)
	app.Now = func() time.Time { return now }
	seedManagedLoginDeadline(t, app, capture, home, fixtureLoginRevision(now), now, now.Add(30*24*time.Hour))
	ledger := filepath.Join(app.Paths.DataDir, claudeLoginRevisionsFile)
	lockFile := lock.Path(app.Paths.LocksDir(), lockNameClaudeLoginRevisions)
	for _, path := range []string{ledger, lockFile} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("publishing the deadline did not record the revision at %s: %v", path, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		run  func() int
	}{
		{"quota pick", func() int {
			return runQuotaAccountView(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, true, true)
		}},
		{"ls", func() int { return runLs(t.Context(), app, commonOpts{Format: formatJSON}) }},
		// doctor and the relogin warning read the same dated check.
		{"deadline check", func() int {
			if app.readClaudeLoginObservation(t.Context(), capture, now) == nil {
				t.Fatal("the fixture's deadline check observed nothing")
			}
			return constants.ExitOK
		}},
	} {
		code, raw := captureStdout(t, tc.run)
		mustExit(t, constants.ExitOK, code, raw)
		for _, path := range []string{ledger, lockFile} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%s wrote %s: %v", tc.name, path, err)
			}
		}
	}
}
