package overview

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func quotaAuthFixture(t *testing.T, fields string) []byte {
	t.Helper()
	return []byte(strings.Replace(string(quotaFixture(t)), `"account":"main"`, `"account":"main"`+fields, 1))
}

func TestQuotaSavedCredentialContract(t *testing.T) {
	for _, tc := range []struct {
		name, fields, credential, deadline string
		invalid                            bool
	}{
		{name: "legacy"},
		{name: "ok", fields: `,"credential":"ok","relogin_by":"2026-12-01T00:00:00Z"`, credential: "ok", deadline: "2026-12-01T00:00:00Z"},
		{name: "expiring", fields: `,"credential":"expiring","relogin_by":"2026-11-18T09:00:00+09:00"`, credential: "expiring", deadline: "2026-11-18T09:00:00+09:00"},
		{name: "stale", fields: `,"credential":"stale","relogin_by":"2026-11-16T00:00:00Z"`, credential: "stale", deadline: "2026-11-16T00:00:00Z"},
		{name: "stale-without-deadline", fields: `,"credential":"stale"`, credential: "stale"},
		{name: "ok-without-deadline", fields: `,"credential":"ok"`, credential: "ok"},
		{name: "expiring-without-deadline", fields: `,"credential":"expiring"`, credential: "expiring"},
		{name: "unknown-state", fields: `,"credential":"CANARY"`, invalid: true},
		{name: "empty-state", fields: `,"credential":""`, invalid: true},
		{name: "null-state", fields: `,"credential":null`, invalid: true},
		{name: "non-string-state", fields: `,"credential":true`, invalid: true},
		{name: "malformed-deadline", fields: `,"credential":"expiring","relogin_by":"CANARY"`, invalid: true},
		{name: "zero-deadline", fields: `,"credential":"ok","relogin_by":"0001-01-01T00:00:00Z"`, invalid: true},
		{name: "null-deadline", fields: `,"credential":"ok","relogin_by":null`, invalid: true},
		{name: "orphan-deadline", fields: `,"relogin_by":"2026-11-18T00:00:00Z"`, invalid: true},
		{name: "unexpected-auth-payload", fields: `,"credential":"ok","access_token":"CANARY"`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaAuthFixture(t, tc.fields))
			if tc.invalid {
				if err != errRead || strings.Contains(err.Error(), "CANARY") {
					t.Fatalf("unsafe contract accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			if row.Credential != tc.credential {
				t.Fatalf("credential = %q, want %q", row.Credential, tc.credential)
			}
			if tc.deadline == "" {
				if !row.ReloginBy.IsZero() {
					t.Fatal("missing deadline invented", row.ReloginBy)
				}
			} else if row.ReloginBy.Format(time.RFC3339) != tc.deadline {
				t.Fatalf("deadline = %v, want %s", row.ReloginBy, tc.deadline)
			}
		})
	}
}

func TestQuotaSavedCredentialReplacesManualAndWatch(t *testing.T) {
	for _, state := range []string{"sampled", "unavailable", "request_failed", "cache_replay"} {
		t.Run(state, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`))
			if err != nil {
				t.Fatal(err)
			}
			snapshot.Accounts[0].State = state
			switch state {
			case "unavailable", "request_failed":
				snapshot.Accounts[0].Usage = nil
				snapshot.Accounts[0].Forecasts = []Forecast{}
			case "cache_replay":
				snapshot.Accounts[0].Usage.Observation.Delivery = "cache_replay"
			}
			a := testApp()
			a.live = true
			a.Accounts = []Account{{Tool: "claude", Name: "main", Credential: "ok", ReloginBy: snapshot.ObservedAt.Add(30 * 24 * time.Hour)}}
			a.accountObservedAt = snapshot.ObservedAt.Add(-time.Hour)
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			if row.Credential != "expiring" || row.ReloginBy.Format(time.RFC3339) != "2026-11-18T00:00:00Z" || !a.accountObservedAt.Equal(snapshot.ObservedAt) {
				t.Fatal("fresh saved credential lost or old manual reading retained", row)
			}
			legacy, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			legacy.ObservedAt = snapshot.ObservedAt.Add(10 * time.Minute)
			a.applyQuota(legacy)
			if a.Accounts[0].Credential != "" || !a.Accounts[0].ReloginBy.IsZero() || a.authBadge(a.Accounts[0]) != a.text("authUnknown") {
				t.Fatal("legacy watch inherited earlier authentication")
			}
		})
	}
}

func TestQuotaRetainedSavedCredentialKeepsObservation(t *testing.T) {
	for _, state := range []string{"collecting", "stopped", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			a.Collector = &Collector{}
			a.collectionState = state
			a.Now = func() time.Time { return snapshot.ObservedAt.Add(24 * time.Hour) }
			a.selected = a.Accounts[0].key()
			a.detailOpen = true
			view := ui.NewTesterWith(a.View, 450, 1000, ui.TesterOptions{})
			for _, text := range []string{a.text("authSnapshot") + ": " + a.text("authExpiring"), a.text("observed") + ": " + snapshot.ObservedAt.Format(time.RFC3339), a.text("reloginBy") + ": 2026-11-18T00:00:00Z"} {
				if !view.HasText(text) {
					t.Fatal("saved observation lost its scope/time", text)
				}
			}
			if view.HasText(a.text("authStale")) || !a.accountObservedAt.Equal(snapshot.ObservedAt) {
				t.Fatal("retained classification was silently re-observed")
			}
		})
	}
}
