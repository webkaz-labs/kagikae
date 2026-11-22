package lunacheck

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

type catalogRoundTrip func(*http.Request) (*http.Response, error)

func (f catalogRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestSavedRegistrationChecksOnlyItsOwnCurrentCatalog(t *testing.T) {
	first := storedRegistrationFixture()
	second := first
	second.clientID, second.subject, second.accessToken = "oaiapp_fixture-other", "subject-other", "access-other"
	second.accessExpiresAt = first.accessExpiresAt.Add(time.Hour)
	store := registrationStore{keychain: memoryRegistrationKeychain{records: make(map[string][]byte)}}
	firstSelection, err := store.save(first)
	if err != nil {
		t.Fatal(err)
	}
	secondSelection, err := store.save(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		selection    registrationSelection
		bearer       string
		body         string
		expires      bool
		expireDuring bool
		cancel       bool
		want         error
	}{
		{name: "selected grant", selection: firstSelection, bearer: "access-canary", body: `{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`},
		{name: "other account catalog", selection: secondSelection, bearer: "access-other", body: `{"models":[{"slug":"gpt-6-luna","visibility":"hidden"}]}`, want: ErrLunaUnlisted},
		{name: "malformed Luna row", selection: firstSelection, bearer: "access-canary", body: `{"models":[{"slug":"gpt-6-luna"}]}`, want: ErrUnverified},
		{name: "mismatched client and subject", selection: registrationSelection{clientID: first.clientID, subject: second.subject}, want: ErrUnverified},
		{name: "expired grant", selection: firstSelection, expires: true, want: ErrUnverified},
		{name: "grant expires in flight", selection: firstSelection, bearer: "access-canary", body: `{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`, expireDuring: true, want: ErrUnverified},
		{name: "selection canceled in flight", selection: firstSelection, bearer: "access-canary", body: `{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`, cancel: true, want: ErrUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := first.accessExpiresAt.Add(-time.Minute)
			if tc.expires {
				now = first.accessExpiresAt
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			transport := catalogRoundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				if tc.bearer == "" || req.Header.Get("Authorization") != "Bearer "+tc.bearer {
					t.Fatal("catalog used a credential other than the selected registration's grant")
				}
				if tc.cancel {
					cancel()
				}
				if tc.expireDuring {
					now = first.accessExpiresAt
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			saved := SavedRegistration{selection: tc.selection}
			if err := saved.checkCatalog(ctx, store, transport, func() time.Time { return now }); !errors.Is(err, tc.want) {
				t.Fatalf("catalog returned %v, want %v", err, tc.want)
			}
			if tc.bearer != "" && calls != 1 || tc.bearer == "" && calls != 0 {
				t.Fatalf("catalog made %d requests", calls)
			}
		})
	}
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
