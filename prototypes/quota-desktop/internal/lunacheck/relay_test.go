package lunacheck

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestProbeRelayReconstructsAndAcceptsOnlyOneRequest(t *testing.T) {
	const base = "http://127.0.0.1:12345/v1"
	const grant = "fictional-upstream-grant"
	requests := make(chan string, 8)
	token, relay, err := probeRelayFixture(base, grant, catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		requests <- r.Method + " " + r.URL.String() + "\n" + r.Header.Get("Authorization") + "\n" +
			r.Header.Get("X-Untrusted") + "\n" + string(body)
		return relayFixtureResponse(http.StatusOK, "data: fixture\n\n"), nil
	}))
	if err != nil || token == "" || token == grant {
		t.Fatal("could not create an independent loopback credential", err)
	}
	send := func(path, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("CHILD_CONTEXT"))
		req.Header.Set("Authorization", auth)
		req.Header.Set("X-Untrusted", "CHILD_HEADER")
		out := httptest.NewRecorder()
		relay.ServeHTTP(out, req)
		return out
	}
	if out := send("/v1/responses", "Bearer "+grant); out.Code != http.StatusForbidden {
		t.Fatal("unrelated credential was accepted", out.Code)
	}
	if out := send("/v1/responses?unexpected", "Bearer "+token); out.Code != http.StatusForbidden {
		t.Fatal("unexpected request target was accepted", out.Code)
	}
	var wg sync.WaitGroup
	outcomes := make(chan int, 8)
	for range cap(outcomes) {
		wg.Go(func() {
			out := send("/v1/responses", "Bearer "+token)
			if out.Code == http.StatusOK && out.Body.String() != "data: fixture\n\n" {
				outcomes <- 0
				return
			}
			outcomes <- out.Code
		})
	}
	wg.Wait()
	close(outcomes)
	close(requests)
	accepted := 0
	for code := range outcomes {
		if code == http.StatusOK {
			accepted++
		}
		if code != http.StatusOK && code != http.StatusConflict {
			t.Fatal("unexpected relay outcome", code)
		}
	}
	if accepted != 1 || len(requests) != 1 {
		t.Fatalf("want one accepted request and one upstream request: accepted=%d upstream=%d", accepted, len(requests))
	}
	want := fmt.Sprintf("POST "+base+"/responses\nBearer "+grant+"\n\n"+`{"model":%q,"input":%q,"stream":true,"store":false,"tools":[]}`, model, probe)
	if got := <-requests; got != want {
		t.Fatal("upstream request contained unexpected fields or credentials")
	}
}

func TestProbeRelayWithholdsNonlocalAndOversizedRequests(t *testing.T) {
	const grant = "fictional-upstream-grant"
	transport := catalogRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("relay contacted the receiver")
		return nil, ErrUnverified
	})
	if _, _, err := probeRelayFixture("https://api.openai.com/v1", grant, transport); err == nil {
		t.Fatal("relay accepted an external endpoint")
	}
	token, relay, err := probeRelayFixture("http://127.0.0.1:12345/v1", grant, transport)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(strings.Repeat("x", relayFixtureLimit+1)))
	req.Header.Set("Authorization", "Bearer "+token)
	out := httptest.NewRecorder()
	relay.ServeHTTP(out, req)
	if out.Code != http.StatusBadRequest {
		t.Fatal("relay accepted an oversized child request", out.Code)
	}
}

func TestProbeRelayRejectsUnusableResponses(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		status         int
	}{
		{"unauthorized", "", http.StatusUnauthorized},
		{"redirect", "", http.StatusTemporaryRedirect},
		{"oversized", strings.Repeat("x", relayFixtureLimit+1), http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			token, relay, err := probeRelayFixture("http://127.0.0.1:12345/v1", "fictional-upstream-grant", catalogRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				resp := relayFixtureResponse(tc.status, tc.response)
				resp.Header.Set("Location", "http://127.0.0.1:45678/forbidden")
				return resp, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			call := func() int {
				req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				req.Header.Set("Authorization", "Bearer "+token)
				out := httptest.NewRecorder()
				relay.ServeHTTP(out, req)
				return out.Code
			}
			if got := call(); got != http.StatusBadGateway {
				t.Fatal("unsafe response was passed back", got)
			}
			if got := call(); got != http.StatusConflict || calls != 1 {
				t.Fatalf("upstream failure allowed a second attempt: code=%d calls=%d", got, calls)
			}
		})
	}
}

func relayFixtureResponse(status int, payload string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(payload)),
	}
}
