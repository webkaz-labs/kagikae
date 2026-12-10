package claude

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeRenewalComparisonTokens(t *testing.T) {
	grant, ok := ReadNativeRenewalGrant([]byte(`{"claudeAiOauth":{"accessToken":"selected-a","refreshToken":"selected-r","expiresAt":100,"scopes":["user:profile"]}}`))
	if !ok {
		t.Fatal("invalid fixture grant")
	}
	for _, tc := range []struct {
		name            string
		access, refresh any
		independent     bool
	}{
		{name: "distinct", access: "other-a", refresh: "other-r", independent: true},
		{name: "known empty pair", access: "", refresh: "", independent: true},
		{name: "shared refresh", access: "other-a", refresh: "selected-r"},
		{name: "empty access only", access: "", refresh: "other-r"},
		{name: "empty refresh only", access: "other-a", refresh: ""},
		{name: "NUL", access: "other\x00a", refresh: "other-r"},
		{name: "whitespace", access: "other-a", refresh: "other\nr"},
		{name: "oversized", access: strings.Repeat("a", 8193), refresh: "other-r"},
		{name: "null", access: nil, refresh: "other-r"},
		{name: "wrong type", access: "other-a", refresh: 123},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"accessToken": tc.access, "refreshToken": tc.refresh})
			if err != nil {
				t.Fatal(err)
			}
			if grant.IndependentOf(raw, false) != tc.independent ||
				grant.IndependentOf(append(append([]byte(`{"claudeAiOauth":`), raw...), '}'), true) != tc.independent {
				t.Fatal("unexpected independence result")
			}
		})
	}
}

// Only the shape Claude Code writes after the provider rejects the grant
// counts as signed out; a partial or malformed item is a different change.
func TestNativeRenewalGrantCleared(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		cleared bool
	}{
		{raw: `{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0,"scopes":["user:profile"]}}`, cleared: true},
		{raw: `{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":1}}`},
		{raw: `{"claudeAiOauth":{"accessToken":"a","refreshToken":"","expiresAt":0}}`},
		{raw: `{"claudeAiOauth":{"accessToken":"","refreshToken":"r","expiresAt":0}}`},
		{raw: `{"claudeAiOauth":{"accessToken":"","refreshToken":""}}`},
		{raw: `{"claudeAiOauth":null}`},
		{raw: `{}`},
		{raw: `not json`},
	} {
		if got := NativeRenewalGrantCleared([]byte(tc.raw)); got != tc.cleared {
			t.Errorf("%s: cleared = %v, want %v", tc.raw, got, tc.cleared)
		}
	}
}
