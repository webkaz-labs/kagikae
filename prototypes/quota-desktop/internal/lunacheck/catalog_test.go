package lunacheck

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type catalogRoundTrip func(*http.Request) (*http.Response, error)

func (f catalogRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestAccountCatalogUsesPlanEndpointAndNeverFollowsRedirects(t *testing.T) {
	const reply = `{"models":[{"slug":"gpt-6-luna","visibility":"list","display_name":"Luna"}]}`
	const token = "test-only-plan-bearer"
	for _, tc := range []struct {
		name string
		body string
		code int
		ok   bool
	}{
		{name: "account model list", body: reply, code: http.StatusOK, ok: true},
		{name: "redirect", code: http.StatusTemporaryRedirect},
		{name: "not entitled", body: reply, code: http.StatusForbidden},
		{name: "unscoped schema", body: `{"data":[]}`, code: http.StatusOK},
		{name: "oversized", body: reply + strings.Repeat(" ", maxAccountCatalogBytes), code: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			catalog := accountCatalog{accessToken: token, transport: catalogRoundTrip(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.URL.String() != "https://api.openai.com/v1/models" || request.Method != http.MethodGet || request.Header.Get("Authorization") != "Bearer "+token {
					t.Fatal("unexpected account catalog request")
				}
				return &http.Response{
					StatusCode: tc.code,
					Header:     http.Header{"Location": {"https://example.invalid/redirect-canary"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}, nil
			})}
			models, err := catalog.models(t.Context())
			if calls != 1 || tc.ok && err != nil || !tc.ok && (!errors.Is(err, ErrUnverified) || models != nil) {
				t.Fatalf("catalog made %d calls and returned %v, %v", calls, models, err)
			}
			if tc.ok && !slices.Equal(models, []Model{{Slug: "gpt-6-luna", Visibility: "list"}}) {
				t.Fatalf("catalog returned %v", models)
			}
		})
	}
}
