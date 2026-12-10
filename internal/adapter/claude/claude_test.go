package claude

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

func TestClaudeFreshnessNestedAndFlat(t *testing.T) {
	exp := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	ms := exp.UnixMilli()
	nested := fmt.Appendf(nil, `{"claudeAiOauth":{"expiresAt":%d,"refreshToken":"r"}}`, ms)
	flat := fmt.Appendf(nil, `{"expiresAt":%d,"refreshToken":"r"}`, ms)
	for name, payload := range map[string][]byte{"nested": nested, "flat": flat} {
		info := Claude{}.Freshness(payload)
		if !info.Known || !info.HasRefresh || !info.ExpiresAt.Equal(exp) {
			t.Fatalf("%s: %+v (want exp %v, refresh true)", name, info, exp)
		}
	}
}

func TestClaudeFreshnessNoRefresh(t *testing.T) {
	info := Claude{}.Freshness([]byte(`{"claudeAiOauth":{"expiresAt":1000000000000}}`))
	if !info.Known || info.HasRefresh || info.ExpiresAt.IsZero() {
		t.Fatalf("Freshness = %+v (want Known, no refresh, dated)", info)
	}
}

// refreshTokenExpiresAt is persisted next to expiresAt, and a Claude Code refresh
// token now lives days rather than a month — so "a refresh token is present"
// stopped implying "recoverable" and the expiry has to be read.
func TestClaudeFreshnessReadsRefreshExpiry(t *testing.T) {
	exp := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	refreshExp := time.Date(2030, 1, 4, 3, 4, 5, 0, time.UTC)
	info := Claude{}.Freshness(fmt.Appendf(nil,
		`{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":%d,"refreshTokenExpiresAt":%d}}`,
		exp.UnixMilli(), refreshExp.UnixMilli()))
	if !info.Known || !info.HasRefresh || !info.RefreshExpiresAt.Equal(refreshExp) {
		t.Fatalf("Freshness = %+v (want refresh expiry %v)", info, refreshExp)
	}
	if info.Revoked {
		t.Fatalf("a populated credential must not be Revoked: %+v", info)
	}
}

// A refresh that fails with invalid_grant makes Claude Code overwrite the
// credential in place with blank tokens and expiresAt 0. Read literally that is
// "no expiry recorded" — the most harmless state kae has — so the adapter must
// translate the tombstone into Revoked.
func TestClaudeFreshnessTombstone(t *testing.T) {
	info := Claude{}.Freshness([]byte(`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0}}`))
	if !info.Known || !info.Revoked || info.HasRefresh || !info.ExpiresAt.IsZero() {
		t.Fatalf("Freshness = %+v (want Known, Revoked, no refresh, zero expiry)", info)
	}
}

// The identity artifact's keys are declared, so a live-vs-applied comparison can
// skip the fields claude renews on a profile refetch. They are exactly the keys
// /login rewrites and a token refresh does not.
func TestClaudeIdentityKeys(t *testing.T) {
	sp := oauthAccountSpec(adapter.Env{Home: "/home/u", Getenv: func(string) string { return "" }})
	if !sp.IdentityOnly {
		t.Fatal("oauth_account must stay identity-only")
	}
	want := map[string]bool{"accountUuid": true, "emailAddress": true, "organizationUuid": true}
	if len(sp.IdentityKeys) != len(want) {
		t.Fatalf("IdentityKeys = %v, want %v", sp.IdentityKeys, want)
	}
	for _, key := range sp.IdentityKeys {
		if !want[key] {
			t.Fatalf("unexpected identity key %q (volatile fields must not be compared)", key)
		}
	}
}

func TestClaudeFreshnessUnparseable(t *testing.T) {
	if info := (Claude{}).Freshness([]byte("not json")); info.Known {
		t.Fatalf("Freshness on garbage = %+v (want Known=false)", info)
	}
}

// Non-positive and unrecognized deadlines must not alone authorize revocation.
func TestClaudeFreshnessDeadlineUncertaintyDoesNotRevokeTokens(t *testing.T) {
	for _, value := range []string{"", "null", `"unknown"`, "0", "-1", "1735689600000"} {
		t.Run("expiry="+value, func(t *testing.T) {
			field := ""
			if value != "" {
				field = `,"expiresAt":` + value
			}
			payload := []byte(`{"accessToken":"synthetic-access","refreshToken":"synthetic-refresh"` + field + `}`)
			info := (Claude{}).Freshness(payload)
			if info.Revoked {
				t.Fatal("deadline uncertainty revoked populated tokens")
			}
			if info.Known != (value != "") || info.ExpiresAt.IsZero() != (value != "1735689600000") {
				t.Fatalf("unexpected deadline observation: %+v", info)
			}
		})
	}
}

func TestOrdinaryLoginDeadlineRequiresMatchingSavedGrant(t *testing.T) {
	const fixture = `{"claudeAiOauth":{"accessToken":"temporary","refreshToken":"saved-grant","expiresAt":1830000000000,"refreshTokenExpiresAt":1831000000000}}`
	for _, tc := range []struct {
		capture string
		want    bool
	}{
		{`{"refreshToken":"saved-grant"}`, true},
		{`{"claudeAiOauth":{"refreshToken":"saved-grant"}}`, true},
		{`{"refreshToken":"another-grant"}`, false},
		{`{"refreshToken":false}`, false},
	} {
		deadline, err := ordinaryLoginDeadline([]byte(fixture), []byte(tc.capture))
		if tc.want {
			if err != nil || !deadline.Reported || !deadline.Latest.Equal(time.UnixMilli(1831000000000)) {
				t.Fatalf("matching grant did not report the stored date: %+v, %v", deadline, err)
			}
		} else if err == nil || deadline.Reported {
			t.Fatalf("unmatched grant reported a date: %+v, %v", deadline, err)
		}
	}
}

// Claude のアクセス更新は grant を入れ替え得るが、サインインの終わりは延ばさない。
// 保存 capture が古いままなら ordinary の期限は読めず、再 capture 後も延長されない。
func TestOrdinaryLoginDeadlineAfterAccessRefresh(t *testing.T) {
	const signInEnds = 1831000000000
	before := `{"claudeAiOauth":{"accessToken":"first","refreshToken":"first-grant","expiresAt":1830000000000,"refreshTokenExpiresAt":1831000000000}}`
	for _, tc := range []struct {
		name      string
		afterEnds int64
	}{
		{"sign-in end unchanged", signInEnds},
		{"sign-in end shorter", signInEnds - 86400000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"second","refreshToken":"second-grant","expiresAt":1830003600000,"refreshTokenExpiresAt":%d}}`, tc.afterEnds)
			first, err := ordinaryLoginDeadline([]byte(before), []byte(before))
			if err != nil || !first.Latest.Equal(time.UnixMilli(signInEnds)) {
				t.Fatalf("registered grant did not report its sign-in end: %+v, %v", first, err)
			}
			if !(Claude{}).Freshness([]byte(after)).ExpiresAt.After((Claude{}).Freshness([]byte(before)).ExpiresAt) {
				t.Fatal("fixture did not advance access expiry")
			}
			if stale, err := ordinaryLoginDeadline([]byte(after), []byte(before)); !errors.Is(err, ErrOrdinaryLoginUnmatched) || stale.Reported {
				t.Fatalf("rotated grant matched the stale capture: %+v, %v", stale, err)
			}
			recaptured, err := ordinaryLoginDeadline([]byte(after), []byte(after))
			if err != nil || !recaptured.Latest.Equal(time.UnixMilli(tc.afterEnds)) || recaptured.Latest.After(first.Latest) {
				t.Fatalf("recaptured grant reported %+v, %v; want %v, not later than %v", recaptured, err, time.UnixMilli(tc.afterEnds), first.Latest)
			}
		})
	}
}
