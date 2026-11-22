package lunacheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompleteRegistrationBindsSignedAccountBeforePlanUse(t *testing.T) {
	const subject = "synthetic-subject-canary"
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	goodToken, goodKeys := signedIDFixture(t, "oaiapp_test-registration", "nonce-canary", subject, now.Add(time.Hour))
	otherToken, otherKeys := signedIDFixture(t, "oaiapp_test-registration", "wrong-nonce", subject, now.Add(time.Hour))
	for _, tc := range []struct {
		name, id, scopes string
		keys             []byte
		keyStatus        int
		verified, plan   bool
	}{
		{name: "matching identity and exact plan grant", id: goodToken, keys: goodKeys, scopes: "openid " + scope, keyStatus: http.StatusOK, verified: true, plan: true},
		{name: "matching identity without plan grant", id: goodToken, keys: goodKeys, scopes: "openid " + scope + ".other", keyStatus: http.StatusOK, verified: true},
		{name: "non-ASCII scope separator", id: goodToken, keys: goodKeys, scopes: "openid\u00a0" + scope, keyStatus: http.StatusOK, verified: true},
		{name: "malformed scope plus exact grant", id: goodToken, keys: goodKeys, scopes: "openid\tprofile " + scope, keyStatus: http.StatusOK, verified: true},
		{name: "other authorization nonce", id: otherToken, keys: otherKeys, scopes: scope, keyStatus: http.StatusOK},
		{name: "JWKS redirect", id: goodToken, keyStatus: http.StatusFound},
		{name: "oversized JWKS", id: goodToken, keys: make([]byte, maxIssuerJWKSBytes+1), keyStatus: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			transport := catalogRoundTrip(func(request *http.Request) (*http.Response, error) {
				calls = append(calls, request.Method+" "+request.URL.String())
				if request.Header.Get("Authorization") != "" {
					t.Fatal("credential sent to identity endpoint in Authorization")
				}
				var data []byte
				status := http.StatusOK
				switch request.URL.String() {
				case "https://auth.openai.com/api/accounts/oauth/token":
					var err error
					data, err = json.Marshal(map[string]any{
						"token_type": "Bearer", "access_token": "access-canary", "id_token": tc.id,
						"refresh_token": "refresh-canary", "expires_in": 3600, "scope": tc.scopes,
					})
					if err != nil {
						t.Fatal("failed to encode synthetic reply")
					}
				case "https://auth.openai.com/.well-known/jwks.json":
					if request.Body != nil {
						t.Fatal("JWKS request included a body")
					}
					status, data = tc.keyStatus, tc.keys
				default:
					t.Fatal("request left the fixed identity endpoints")
				}
				return &http.Response{
					StatusCode: status,
					Header:     http.Header{"Location": {"https://example.invalid/redirect-canary"}},
					Body:       io.NopCloser(strings.NewReader(string(data))),
				}, nil
			})
			registration, err := completeRegistration(t.Context(), exchangeFixtureCode(t), transport, func() time.Time { return now })
			if !slices.Equal(calls, []string{"POST https://auth.openai.com/api/accounts/oauth/token", "GET https://auth.openai.com/.well-known/jwks.json"}) {
				t.Fatalf("unexpected identity calls: %v", calls)
			}
			if !tc.verified {
				if !errors.Is(err, errIdentityUnverified) || registration != (verifiedRegistration{}) {
					t.Fatalf("invalid identity yielded a registration: %v", err)
				}
				return
			}
			if err != nil || registration.subject != subject || registration.clientID != "oaiapp_test-registration" ||
				registration.planUsable(now) != tc.plan || registration.planUsable(now.Add(time.Hour)) ||
				strings.Contains(fmt.Sprintf("%v %+v %#v", registration, registration, registration), "canary") {
				t.Fatalf("verified registration, plan permission or expiry was incorrect: %v", err)
			}
		})
	}
}
