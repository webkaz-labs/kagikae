package lunacheck

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func exchangeFixtureCode(t *testing.T) RegistrationCode {
	t.Helper()
	callback := registrationCallback{
		host: "127.0.0.1:43210", state: "state-canary", active: func() bool { return true }, result: make(chan registrationResult, 1),
		proof: RegistrationCode{redirectURI: "http://127.0.0.1:43210/auth/callback", verifier: "verifier-canary", nonce: "nonce-canary"},
	}
	request := httptest.NewRequest(http.MethodGet, "/auth/callback?state=state-canary&code=code%2Bcanary&client_id=oaiapp_test-registration", nil)
	request.Host = callback.host
	replyWriter := httptest.NewRecorder()
	callback.ServeHTTP(replyWriter, request)
	if replyWriter.Code != http.StatusOK {
		t.Fatal("synthetic callback was not accepted")
	}
	return (<-callback.result).proof
}

func TestRegistrationExchangeUsesIssuedClientAndSingleRequest(t *testing.T) {
	const reply = `{"token_type":"Bearer","access_token":"access-canary","refresh_token":"refresh-canary","id_token":"identity-canary","expires_in":3600,"scope":"openid chatgpt.tokens.use.direct"}`
	for _, tc := range []struct {
		name, body string
		status     int
		ok         bool
	}{
		{name: "unverified token reply", body: reply, status: http.StatusOK, ok: true},
		{name: "redirect", status: http.StatusTemporaryRedirect},
		{name: "invalid grant", body: reply, status: http.StatusBadRequest},
		{name: "missing identity", body: strings.Replace(reply, `"identity-canary"`, `""`, 1), status: http.StatusOK},
		{name: "duplicate scope", body: `{"scope":"openid",` + reply[1:], status: http.StatusOK},
		{name: "oversized", body: reply + strings.Repeat(" ", maxTokenReplyBytes), status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := exchangeFixtureCode(t)
			calls := 0
			transport := catalogRoundTrip(func(request *http.Request) (*http.Response, error) {
				calls++
				want := url.Values{
					"grant_type": {"authorization_code"}, "client_id": {"oaiapp_test-registration"},
					"code": {"code+canary"}, "redirect_uri": {"http://127.0.0.1:43210/auth/callback"},
					"code_verifier": {"verifier-canary"}, "resource": {"https://api.openai.com/v1"},
				}
				if request.URL.String() != "https://auth.openai.com/api/accounts/oauth/token" || request.Method != http.MethodPost ||
					request.GetBody != nil || request.Header.Get("Authorization") != "" || request.ParseForm() != nil || !reflect.DeepEqual(request.PostForm, want) {
					t.Fatal("exchange request differed from the exact issued-client form")
				}
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{"Location": {"https://example.invalid/redirect-canary"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})
			tokens, err := exchangeRegistrationCode(t.Context(), code, transport)
			if calls != 1 || tc.ok && err != nil || !tc.ok && (!errors.Is(err, errRegistrationExchange) || tokens != (registrationTokens{})) {
				t.Fatalf("exchange made %d calls and returned %v", calls, err)
			}
			if tc.ok && (tokens.idToken != "identity-canary" || tokens.accessToken != "access-canary" ||
				strings.Contains(fmt.Sprintf("%v %+v %#v", tokens, tokens, tokens), "canary")) {
				t.Fatal("tokens were decoded incorrectly or appeared in diagnostics")
			}
		})
	}
}

func TestRegistrationExchangeConsumesCopiesEvenOnFailure(t *testing.T) {
	code := exchangeFixtureCode(t)
	var calls atomic.Int32
	transport := catalogRoundTrip(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("fictional transport failure")
	})
	var attempts sync.WaitGroup
	for range 2 {
		attempts.Go(func() { _, _ = exchangeRegistrationCode(t.Context(), code, transport) })
	}
	attempts.Wait()
	_, _ = exchangeRegistrationCode(t.Context(), code, transport)
	if calls.Load() != 1 {
		t.Fatalf("a copied code produced %d token requests", calls.Load())
	}
}
