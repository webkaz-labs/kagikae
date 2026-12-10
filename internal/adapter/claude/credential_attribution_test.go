package claude

import (
	"slices"
	"testing"
)

// The official sign-in stores the provider user and organization beside a
// grant it learned them for, in the file's inner object and in the wrapped
// Keychain payload alike. A grant saved without them names no account.
func TestParseOAuthCredentialAttribution(t *testing.T) {
	const fields = `"accessToken":"at","refreshToken":"rt","expiresAt":1796889466733,` +
		`"scopes":["user:sessions:claude_code","user:inference","user:profile","user:inference"]`
	const ids = `,"accountUuid":"00000000-0000-4000-8000-00000000000b","organizationUuid":"00000000-0000-4000-8000-0000000000bb"`
	want := OAuthCredentialAttribution{
		User: "00000000-0000-4000-8000-00000000000b", Organization: "00000000-0000-4000-8000-0000000000bb",
		Scopes: []string{"user:inference", "user:profile", "user:sessions:claude_code"},
	}
	for _, tc := range []struct {
		name, payload string
		ok            bool
	}{
		{name: "inner", payload: "{" + fields + ids + "}", ok: true},
		{name: "wrapped", payload: `{"claudeAiOauth":{` + fields + ids + `}}`, ok: true},
		{name: "no identifiers", payload: `{"claudeAiOauth":{` + fields + `}}`},
		{name: "no organization", payload: `{"claudeAiOauth":{` + fields + `,"accountUuid":"00000000-0000-4000-8000-00000000000b"}}`},
		{name: "empty user", payload: `{"claudeAiOauth":{` + fields + `,"accountUuid":"","organizationUuid":"o"}}`},
		{name: "non-string user", payload: `{"claudeAiOauth":{` + fields + `,"accountUuid":7,"organizationUuid":"o"}}`},
		{name: "space in an identifier", payload: `{"claudeAiOauth":{` + fields + `,"accountUuid":"a b","organizationUuid":"o"}}`},
		{name: "no scopes", payload: `{"claudeAiOauth":{"accessToken":"at"` + ids + `}}`},
		{name: "no inference scope", payload: `{"claudeAiOauth":{"accessToken":"at","scopes":["user:profile"]` + ids + `}}`},
		{name: "wrapper not an object", payload: `{"claudeAiOauth":"x"}`},
		{name: "not JSON", payload: "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseOAuthCredentialAttribution([]byte(tc.payload))
			if ok != tc.ok || ok && (got.User != want.User || got.Organization != want.Organization || !slices.Equal(got.Scopes, want.Scopes)) {
				t.Fatalf("attribution = %+v, %v", got, ok)
			}
		})
	}
}
