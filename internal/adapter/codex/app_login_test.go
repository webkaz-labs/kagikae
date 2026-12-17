package codex

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

const appLoginFixtureAuth = `"https://api.openai.com/auth":{"chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}`

func appLoginFixture(expires time.Time) string {
	identity := makeJWT("{" + appLoginFixtureAuth + "}")
	access := makeJWT(fmt.Sprintf(`{"exp":%d,%s}`, expires.Unix(), appLoginFixtureAuth))
	return fmt.Sprintf("{\n  \"auth_mode\": \"chatgpt\",\n  \"OPENAI_API_KEY\": null,\n  \"tokens\": {\n    \"id_token\": %q,\n    \"access_token\": %q,\n    \"refresh_token\": \"refresh-canary\",\n    \"account_id\": \"ws-main\",\n    \"login_owner_id\": \"grant\",\n    \"unknown\": 1\n  },\n  \"last_refresh\": \"2026-12-17T10:00:00+09:00\",\n  \"unknown\": {\"kept\": true}\n}\n", identity, access)
}

func TestAppLoginCopyEmptiesOnlyTheRefreshToken(t *testing.T) {
	expires := time.Unix(2_000_000_000, 0).UTC()
	login := appLoginFixture(expires)
	copied, got, ok := (Codex{}).AppLoginCopy([]byte(login))
	if !ok || got.Renewable || !got.Expires.Equal(expires) {
		t.Fatalf("copy = %+v, %t", got, ok)
	}
	if want := strings.Replace(login, "refresh-canary", "", 1); string(copied) != want {
		t.Fatalf("copy changed more than the refresh token:\n%s", copied)
	}
	source, ok := (Codex{}).ReadAppLogin([]byte(login))
	if !ok || !source.Renewable || !source.Principal.Same(got.Principal) {
		t.Fatalf("source = %+v, %t", source, ok)
	}
	again, _, ok := (Codex{}).AppLoginCopy(copied)
	if !ok || !bytes.Equal(again, copied) {
		t.Fatal("copying a copy changed it")
	}
}

func TestReadAppLoginRefusesWhatItCannotDescribe(t *testing.T) {
	login := appLoginFixture(time.Unix(2_000_000_000, 0))
	for _, tc := range []struct{ name, old, replacement string }{
		{"API key", `"OPENAI_API_KEY": null`, `"OPENAI_API_KEY": "key-canary"`},
		{"API key under another spelling", `"OPENAI_API_KEY": null`, `"openai_api_key": "key-canary"`},
		{"other sessions", `"unknown": {`, `"other_sessions": [{"id": "session"}], "more": {`},
		{"external tokens mode", `"auth_mode": "chatgpt"`, `"auth_mode": "chatgptAuthTokens"`},
		{"another workspace", `"account_id": "ws-main"`, `"account_id": "ws-side"`},
		{"no last refresh", `"last_refresh": "2026-12-17T10:00:00+09:00"`, `"refreshed": true`},
		{"refresh token of another type", `"refresh_token": "refresh-canary"`, `"refresh_token": 1`},
		{"refresh token twice", `"unknown": 1`, `"Refresh_Token": "refresh-canary"`},
		{"no tokens", `"tokens"`, `"former"`},
		{"not JSON", `{`, `[`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(login, tc.old, tc.replacement, 1)
			if changed == login {
				t.Fatal("the case changes nothing")
			}
			if _, ok := (Codex{}).ReadAppLogin([]byte(changed)); ok {
				t.Error("login was accepted")
			}
			if copied, _, ok := (Codex{}).AppLoginCopy([]byte(changed)); ok || copied != nil {
				t.Error("login was copied")
			}
		})
	}
	noExpiry := strings.Replace(login, makeJWT(fmt.Sprintf(`{"exp":%d,%s}`, 2_000_000_000, appLoginFixtureAuth)), makeJWT("{"+appLoginFixtureAuth+"}"), 1)
	if _, ok := (Codex{}).ReadAppLogin([]byte(noExpiry)); ok || noExpiry == login {
		t.Error("a login without a readable expiry was accepted")
	}
}

func TestRunLoginCopyChangesOnlyTheMode(t *testing.T) {
	login := []byte(appLoginFixture(time.Unix(2_000_000_000, 0)))
	appCopy, want, _ := (Codex{}).AppLoginCopy(login)
	copied, ok := (Codex{}).RunLoginCopy(appCopy)
	if !ok || string(copied) != strings.Replace(string(appCopy), `"auth_mode": "chatgpt"`, `"auth_mode": "chatgptAuthTokens"`, 1) {
		t.Fatalf("copy = %t\n%s", ok, copied)
	}
	if got, ok := (Codex{}).ReadRunLogin(copied); !ok || got != want {
		t.Fatalf("read back = %+v, %t", got, ok)
	}
	if _, ok := (Codex{}).RunLoginCopy(login); ok {
		t.Error("a login with its refresh token was copied")
	}
	for name, payload := range map[string][]byte{"an app's copy": appCopy, "a login": login, "not JSON": []byte("[")} {
		if _, ok := (Codex{}).ReadRunLogin(payload); ok {
			t.Errorf("%s was read as a copy for a run", name)
		}
	}
	if _, ok := (Codex{}).ReadAppLogin(copied); ok {
		t.Error("a copy for a run was read as a login")
	}
}
