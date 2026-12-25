package overview

import (
	"strings"
	"testing"
	"time"
)

func TestSavedCredentialWarningFollowsCLIStore(t *testing.T) {
	selected := testNow.Add(-24 * time.Hour)
	for _, tc := range []struct {
		name     string
		store    string
		selected time.Time
		mode     string
		isolated string
		want     string
	}{
		{"CLI managed login", reloginWarningManagedLogin, selected, "shared", "", ""},
		{"managed warning without a timestamp", reloginWarningManagedLogin, time.Time{}, "shared", "", ""},
		{"CLI managed login beside another isolated account", reloginWarningManagedLogin, selected, "isolated", "side", ""},
		{"CLI saved credential with unknown selection", reloginWarningSavedCredential, selected, "unknown", "", "stale"},
		{"CLI saved credential for the isolated home", reloginWarningSavedCredential, selected, "isolated", "main", "stale"},
		{"missing decision with managed login", "", selected, "shared", "", ""},
		{"missing decision with unknown selection", "", selected, "unknown", "", ""},
		{"missing decision for isolated home", "", selected, "isolated", "main", ""},
		{"missing decision without managed login", "", time.Time{}, "shared", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := Account{
				Tool: "claude", Name: "main", Credential: "stale", ReloginWarningStore: tc.store,
				SharedConfigLoginAt: tc.selected, GlobalMode: tc.mode, IsolatedAccount: tc.isolated,
			}
			if got := savedCredentialForReloginWarning(row); got != tc.want {
				t.Fatalf("saved credential warning = %q, want %q", got, tc.want)
			}
		})
	}
}

// The real-machine acceptance of 2026-12-11: a managed login valid until
// 2027-01-04 beside a saved login that expired on 2026-12-09. The note says the
// switch and run -s use the managed login, so the account stays usable.
func TestStaleSavedLoginBesideManagedLoginSaysTheSwitchUsesTheManagedLogin(t *testing.T) {
	note := messages["savedAuthRoutesNote"]
	for i, words := range [][2]string{{"managed login", "cannot use"}, {"管理ログイン", "使えません"}} {
		if !strings.Contains(note[i], words[0]) || strings.Contains(note[i], words[1]) {
			t.Fatalf("note = %q; want the managed login named and no unusable claim", note[i])
		}
	}
	managed := &claudeLoginObservation{State: "dated", ObservedAt: testNow.Add(-time.Minute), LatestExpiresAt: time.Date(2027, 1, 4, 5, 8, 42, 0, time.UTC)}
	savedDeadline := time.Date(2026, 12, 9, 11, 10, 50, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		store      string
		credential string
		deadline   time.Time // zero: savedDeadline
		login      *claudeLoginObservation
		want       bool
	}{
		{"managed login with expired saved login", reloginWarningManagedLogin, "stale", time.Time{}, managed, true},
		{"rejected managed login with expired saved login", reloginWarningManagedLogin, "stale", time.Time{}, &claudeLoginObservation{State: claudeLoginRejectedState, CheckStartedAt: testNow, CheckedAt: testNow}, false},
		{"managed login with valid saved login", reloginWarningManagedLogin, "ok", time.Time{}, managed, false},
		{"saved login decides the warning", reloginWarningSavedCredential, "stale", time.Time{}, managed, false},
		// The listing classified the saved login before its deadline passed
		// while the panel stayed open.
		{"expiring saved login past its deadline", reloginWarningManagedLogin, "expiring", testNow.Add(-time.Minute), managed, true},
		{"expiring saved login at its deadline", reloginWarningManagedLogin, "expiring", testNow, managed, true},
		{"expiring saved login before its deadline", reloginWarningManagedLogin, "expiring", testNow.Add(time.Minute), managed, false},
		{"expiring saved login decides the warning", reloginWarningSavedCredential, "expiring", testNow.Add(-time.Minute), managed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			deadline := savedDeadline
			if !tc.deadline.IsZero() {
				deadline = tc.deadline
			}
			row := Account{
				Tool: "claude", Name: "main", Credential: tc.credential, ReloginBy: deadline, ReloginWarningStore: tc.store,
				SharedConfigLoginAt: testNow.Add(-24 * time.Hour), SharedLoginObservation: tc.login,
			}
			description := a.credentialDescription(row)
			if got := strings.Contains(description, a.text("savedAuthRoutesNote")); got != tc.want {
				t.Fatalf("switch note = %v, want %v: %s", got, tc.want, description)
			}
			if tc.want && !strings.Contains(description, a.reloginDeadlineLabel(row)) {
				t.Fatalf("saved deadline missing from details: %s", description)
			}
		})
	}
}

func TestReloginWarningStoreDecoding(t *testing.T) {
	const login = `"shared_config_login_at":"2026-11-15T04:00:00Z"`
	for _, tc := range []struct {
		name, tool, fields, want string
		valid                    bool
	}{
		{"managed login", "claude", login + `,"relogin_warning_store":"managed_login"`, reloginWarningManagedLogin, true},
		{"managed login without timestamp", "claude", `"relogin_warning_store":"managed_login"`, "", true},
		{"saved credential", "codex", `"relogin_warning_store":"saved_credential"`, reloginWarningSavedCredential, true},
		{"omitted store", "claude", login, "", true},
		{"managed login for another tool", "codex", `"relogin_warning_store":"managed_login"`, "", false},
		{"unknown store", "claude", login + `,"relogin_warning_store":"ordinary"`, "", false},
		// The CLI judged the store with a login the client discards.
		{"future managed login", "claude", `"shared_config_login_at":"2099-01-01T00:00:00Z","relogin_warning_store":"managed_login"`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := `{"schema_version":1,"global_isolated":[],"accounts":[{"tool":"` + tc.tool + `","account":"main","active":true,"credential":"stale",` + tc.fields + `}]}`
			rows, err := decode([]byte(listing))
			if (err == nil) != tc.valid || tc.valid && rows[0].ReloginWarningStore != tc.want {
				t.Fatalf("listing store = %+v, %v; want %q valid=%t", rows, err, tc.want, tc.valid)
			}
			for _, phase := range []string{"complete", "baseline"} {
				state := `"sampled","forecasts":[]`
				if phase == "baseline" {
					state = `"pending","forecasts":[]`
				}
				frame := `{"schema_version":1,"event":"snapshot","phase":"` + phase + `","observed_at":"2026-11-17T00:00:00Z","selection_state":"known","global_isolated":[],"accounts":[{"tool":"` + tc.tool + `","account":"main","active":true,"state":` + state + `,` + tc.fields + `}]}`
				snapshot, err := decodeQuota([]byte(frame))
				// A baseline precedes the CLI's managed-login lookup.
				valid := tc.valid && (phase == "complete" || tc.want == "" && tc.name == "omitted store")
				if (err == nil) != valid || valid && snapshot.Accounts[0].ReloginWarningStore != tc.want {
					t.Fatalf("%s store = %+v, %v; want %q valid=%t", phase, snapshot.Accounts, err, tc.want, valid)
				}
			}
		})
	}
}

// A queued check older than the shown one restores the shown login, so the
// store judged with that login comes back with it.
func TestOlderClaudeLoginResponseKeepsItsWarningStore(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	registration := quotaRecordTime{testNow.Add(-48 * time.Hour)}
	old := Account{
		Tool: "claude", Name: "main", Credential: "stale", QuotaGeneration: registration,
		SharedConfigLoginAt: testNow.Add(-24 * time.Hour), ReloginWarningStore: reloginWarningManagedLogin,
		SharedLoginObservation: &claudeLoginObservation{
			CheckStartedAt: testNow.Add(-10 * time.Minute), CheckedAt: testNow.Add(-9 * time.Minute), State: "dated",
			ObservedAt: testNow.Add(-20 * time.Minute), LatestExpiresAt: testNow.Add(30 * 24 * time.Hour),
		},
	}
	next := Account{
		Tool: "claude", Name: "main", Credential: "stale", QuotaGeneration: registration,
		ReloginWarningStore: reloginWarningSavedCredential,
		SharedLoginObservation: &claudeLoginObservation{
			CheckStartedAt: testNow.Add(-30 * time.Minute), CheckedAt: testNow.Add(-29 * time.Minute), State: "not_observed",
		},
	}
	for _, tc := range []struct {
		name, oldMode, oldIsolated, oldStore, newMode, newIsolated, want string
	}{
		{"same shared selection", "shared", "", reloginWarningManagedLogin, "shared", "", ""},
		{"shared to isolated", "shared", "", reloginWarningManagedLogin, "isolated", "main", ""},
		{"isolated to shared", "isolated", "main", reloginWarningSavedCredential, "shared", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := old
			prior.GlobalMode, prior.IsolatedAccount, prior.ReloginWarningStore = tc.oldMode, tc.oldIsolated, tc.oldStore
			a.Accounts = []Account{prior}
			row := next
			row.GlobalMode, row.IsolatedAccount = tc.newMode, tc.newIsolated
			incoming := []Account{row}
			a.reconcileClaudeLoginObservations(incoming, true)
			got := incoming[0]
			if !got.SharedConfigLoginAt.Equal(a.Accounts[0].SharedConfigLoginAt) || savedCredentialForReloginWarning(got) != tc.want {
				t.Fatalf("older response chose the wrong warning scope: %+v", got)
			}
		})
	}
}

func TestWatchRowCarriesItsWarningStore(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	registration := quotaRecordTime{testNow.Add(-48 * time.Hour)}
	a.Accounts = []Account{{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", Credential: "stale", QuotaGeneration: registration}}
	a.applyQuota(quotaSnapshot{Phase: "complete", ObservedAt: testNow, SelectionState: "known", Isolated: &[]isolatedSelection{}, Accounts: []quotaAccount{{
		Tool: "claude", Name: "main", Active: new(true), State: "sampled", Forecasts: []Forecast{}, Credential: "stale", QuotaGeneration: registration,
		ReloginWarningStore: reloginWarningSavedCredential,
	}}})
	if got := a.Accounts[0]; got.ReloginWarningStore != reloginWarningSavedCredential || savedCredentialForReloginWarning(got) != "stale" {
		t.Fatalf("watch row lost its warning store: %+v", got)
	}
}

// A baseline omits the store with the login; both come back together while the
// recorded selection is unchanged.
func TestBaselineRetainsWarningStoreWithItsLogin(t *testing.T) {
	registration := quotaRecordTime{testNow.Add(-48 * time.Hour)}
	selected := testNow.Add(-24 * time.Hour)
	for _, tc := range []struct {
		name, isolated string
		wantLogin      time.Time
		wantStore      string
	}{
		{"same isolated selection", "side", selected, reloginWarningManagedLogin},
		{"changed isolated selection", "main", time.Time{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			side := Account{Tool: "claude", Name: "side", GlobalMode: "isolated", IsolatedAccount: "side", QuotaGeneration: registration}
			a.Accounts = []Account{{
				Tool: "claude", Name: "main", Active: true, GlobalMode: "isolated", IsolatedAccount: "side", Credential: "stale",
				QuotaGeneration: registration, SharedConfigLoginAt: selected, ReloginWarningStore: reloginWarningManagedLogin,
			}, side}
			side.IsolatedAccount = tc.isolated
			rows := []Account{{Tool: "claude", Name: "main", Active: true, GlobalMode: "isolated", IsolatedAccount: tc.isolated, QuotaGeneration: registration}, side}
			setFixtureSwitchSelection(a.Accounts, "claude", "side", switchIsolated)
			setFixtureSwitchSelection(rows, "claude", tc.isolated, switchIsolated)
			a.retainUnprobedWatchAuthentication(rows, "", true, false)
			if !rows[0].SharedConfigLoginAt.Equal(tc.wantLogin) || rows[0].ReloginWarningStore != tc.wantStore {
				t.Fatalf("baseline row = %+v, want login %v store %q", rows[0], tc.wantLogin, tc.wantStore)
			}
		})
	}
}
