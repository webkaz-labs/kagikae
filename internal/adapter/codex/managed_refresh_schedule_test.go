package codex

import (
	"fmt"
	"testing"
	"time"
)

func TestManagedLoginRefreshStart(t *testing.T) {
	t.Parallel()
	expiry := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	const auth = `"https://api.openai.com/auth":{"chatgpt_user_id":"fixture-user","chatgpt_account_id":"fixture-workspace"}`
	issued := func(lifetime time.Duration) string {
		return fmt.Sprintf(`"iat":%d,`, expiry.Add(-lifetime).Unix())
	}
	for _, tc := range []struct {
		name, issued string
		lead         time.Duration
	}{
		{"ten days", issued(240 * time.Hour), 30 * time.Minute},
		{"two hours", issued(2 * time.Hour), 30 * time.Minute},
		{"one hour", issued(time.Hour), 15 * time.Minute},
		{"shorter than codex's own lead allows", issued(10 * time.Minute), 5 * time.Minute},
		{"no issue time", "", 5 * time.Minute},
		{"issued after expiry", issued(-time.Hour), 5 * time.Minute},
		{"malformed issue time", `"iat":"yesterday",`, 5 * time.Minute},
		{"ambiguous issue time", issued(240*time.Hour) + `"IAT":1,`, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			token := makeJWT(fmt.Sprintf(`{%s"exp":%d,%s}`, tc.issued, expiry.Unix(), auth))
			login := fmt.Appendf(nil, `{"auth_mode":"chatgpt","tokens":{"id_token":%q,"access_token":%q,"refresh_token":"fixture-refresh","account_id":"fixture-workspace"}}`, token, token)
			if got := (Codex{}).ManagedLoginRefreshStart(login); !got.Equal(expiry.Add(-tc.lead)) {
				t.Fatalf("due %s before expiry, want %s", expiry.Sub(got), tc.lead)
			}
		})
	}
	token := makeJWT(fmt.Sprintf(`{"exp":%d,%s}`, expiry.Unix(), auth))
	login := fmt.Appendf(nil, `{"auth_mode":"chatgpt","tokens":{"id_token":%q,"access_token":%q,"account_id":"fixture-workspace"}}`, token, token)
	if got := (Codex{}).ManagedLoginRefreshStart(login); !got.IsZero() {
		t.Fatalf("a login without a refresh token is due at %s", got)
	}
}
