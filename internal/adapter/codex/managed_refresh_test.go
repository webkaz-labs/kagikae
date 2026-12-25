package codex

import (
	"fmt"
	"testing"
)

func TestCompareManagedLoginGrantsWithoutOwnerID(t *testing.T) {
	const signedIn, other = `"auth_time":1800000000,`, `"auth_time":1700000000,`
	login := func(user, claims, owner, refresh string) []byte {
		token := makeJWT(fmt.Sprintf(`{%s"exp":1900000000,"https://api.openai.com/auth":{"chatgpt_user_id":%q,"chatgpt_account_id":"fixture-workspace"}}`, claims, user))
		return fmt.Appendf(nil, `{"auth_mode":"chatgpt","last_refresh":"2026-12-01T00:00:00Z","tokens":{%s"id_token":%q,"access_token":%q,"refresh_token":%q,"account_id":"fixture-workspace"}}`,
			owner, token, token, refresh)
	}
	const mark = `"login_owner_id":"managed",`
	managed := login("fixture-user", signedIn, mark, "managed-refresh")
	for _, tc := range []struct {
		name            string
		current, source []byte
		want            ManagedLoginGrantRelation
	}{
		{"another sign-in", managed, login("fixture-user", other, "", "source-refresh"), ManagedLoginGrantIndependent},
		{"the same sign-in, rotated apart", managed, login("fixture-user", signedIn, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"a sign-in time one minute apart", managed, login("fixture-user", `"auth_time":1800000060,`, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"a sign-in time one minute earlier", managed, login("fixture-user", `"auth_time":1799999940,`, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"a sign-in time over a minute apart", managed, login("fixture-user", `"auth_time":1800000061,`, "", "source-refresh"), ManagedLoginGrantIndependent},
		{"another sign-in with the same refresh token", managed, login("fixture-user", other, "", "managed-refresh"), ManagedLoginGrantShared},
		{"another user", managed, login("other-user", "", "", "source-refresh"), ManagedLoginGrantIndependent},
		{"source without a sign-in time", managed, login("fixture-user", "", "", "source-refresh"), ManagedLoginGrantUnverified},
		{"source with an unreadable sign-in time", managed, login("fixture-user", `"auth_time":"1700000000",`, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"source with an aliased sign-in time", managed, login("fixture-user", `"Auth_Time":1,"auth_time":1700000000,`, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"managed login without a sign-in time", login("fixture-user", "", mark, "managed-refresh"), login("fixture-user", other, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"managed login without the mark", login("fixture-user", signedIn, "", "managed-refresh"), login("fixture-user", other, "", "source-refresh"), ManagedLoginGrantUnverified},
		{"source without a refresh token", managed, login("fixture-user", other, "", ""), ManagedLoginGrantUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Codex{}).CompareManagedLoginGrants(tc.current, tc.source); got != tc.want {
				t.Fatalf("relation = %v, want %v", got, tc.want)
			}
		})
	}
}
