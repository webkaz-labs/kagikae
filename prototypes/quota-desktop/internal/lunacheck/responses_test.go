package lunacheck

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
)

const completedResponsesFrame = `event: response.completed
data: {"type":"response.completed","response":{"id":"fixture_response","object":"response","model":"gpt-6-luna","status":"completed","error":null,"incomplete_details":null,"output":[{"type":"reasoning","summary":[]},{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"READY"}]}]}}

`

func TestSavedRegistrationChecksDirectResponses(t *testing.T) {
	for _, tc := range []struct {
		name               string
		scopes, visibility string
		code               int
		expireOnCatalog    bool
		cancelBeforeProbe  bool
		cancelOnProbe      bool
		wantRequests       int
		want               error
	}{
		{name: "selected grant", scopes: scope, visibility: "list", code: http.StatusOK, wantRequests: 2},
		{name: "scope not granted", scopes: "openid", want: ErrUnverified},
		{name: "model unlisted", scopes: scope, visibility: "hidden", wantRequests: 1, want: ErrLunaUnlisted},
		{name: "grant expires before probe", scopes: scope, visibility: "list", expireOnCatalog: true, wantRequests: 1, want: ErrUnverified},
		{name: "selection canceled before probe", scopes: scope, visibility: "list", cancelBeforeProbe: true, wantRequests: 1, want: ErrUnverified},
		{name: "redirect", scopes: scope, visibility: "list", code: http.StatusTemporaryRedirect, wantRequests: 2, want: ErrUnverified},
		{name: "authorization denied", scopes: scope, visibility: "list", code: http.StatusUnauthorized, wantRequests: 2, want: ErrUnverified},
		{name: "provider unavailable", scopes: scope, visibility: "list", code: http.StatusServiceUnavailable, wantRequests: 2, want: ErrUnverified},
		{name: "selection canceled during probe", scopes: scope, visibility: "list", code: http.StatusOK, cancelOnProbe: true, wantRequests: 2, want: ErrUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registration := storedRegistrationFixture()
			registration.grantedScopes = tc.scopes
			now := registration.accessExpiresAt.Add(-time.Minute)
			store := registrationStore{keychain: memoryRegistrationKeychain{records: make(map[string][]byte)}}
			selection, err := store.save(registration)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			clock := func() time.Time {
				return now
			}
			calls := 0
			transport := catalogRoundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Header.Get("Authorization") != "Bearer access-canary" {
					t.Fatal("request used a bearer other than the selected registration's grant")
				}
				if _, ok := req.Context().Deadline(); !ok {
					t.Fatal("request missing a deadline")
				}
				switch calls {
				case 1:
					if req.Method != http.MethodGet || req.URL.String() != "https://api.openai.com/v1/models" {
						t.Fatal("expected the account catalog before inference")
					}
					if tc.expireOnCatalog {
						now = registration.accessExpiresAt
					}
					if tc.cancelBeforeProbe {
						cancel()
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"models":[{"slug":"gpt-6-luna","visibility":"` + tc.visibility + `"}]}`)),
					}, nil
				case 2:
					assertDirectProbeRequest(t, req)
					if tc.cancelOnProbe {
						cancel()
					}
					return &http.Response{
						StatusCode: tc.code,
						Header: http.Header{
							"Content-Type": {"text/event-stream; charset=utf-8"},
							"Location":     {"https://example.invalid/redirect"},
						},
						Body: io.NopCloser(strings.NewReader(completedResponsesFrame)),
					}, nil
				default:
					t.Fatal("unexpected request after the Responses probe")
					return nil, ErrUnverified
				}
			})
			saved := newSavedRegistration(selection)
			if err := saved.checkDirectResponses(ctx, store, transport, clock); !errors.Is(err, tc.want) {
				t.Fatalf("probe returned %v, want %v", err, tc.want)
			}
			if calls != tc.wantRequests {
				t.Fatalf("probe made %d requests, want %d", calls, tc.wantRequests)
			}
		})
	}
}

func TestDisconnectDrainsCheckAndRejectsLateSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := registrationStore{keychain: memoryRegistrationKeychain{records: make(map[string][]byte)}}
		registration := storedRegistrationFixture()
		selection, err := store.save(registration)
		if err != nil {
			t.Fatal(err)
		}
		saved := newSavedRegistration(selection)
		copyOfSaved := saved
		clock := func() time.Time { return registration.accessExpiresAt.Add(-time.Minute) }
		probing, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
		transport := catalogRoundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`))}, nil
			}
			close(probing)
			<-req.Context().Done()
			close(canceled)
			<-release
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(completedResponsesFrame))}, nil
		})
		noRequests := catalogRoundTrip(func(*http.Request) (*http.Response, error) {
			t.Error("duplicate or disconnected check sent a request")
			return nil, ErrUnverified
		})
		checked := make(chan error, 1)
		go func() { checked <- saved.checkDirectResponses(t.Context(), store, transport, clock) }()
		<-probing
		if err := copyOfSaved.checkCatalog(t.Context(), store, noRequests, clock); !errors.Is(err, ErrUnverified) {
			t.Error("a second check started before the first completed")
		}
		disconnected := make(chan error, 1)
		go func() { disconnected <- copyOfSaved.disconnect(store) }()
		<-canceled
		synctest.Wait()
		if _, err := store.load(selection); err != nil || len(disconnected) != 0 {
			t.Error("disconnect removed the item before the check drained")
		}
		close(release)
		if err := <-checked; !errors.Is(err, ErrUnverified) {
			t.Fatal("late completion verified a disconnected registration", err)
		}
		if err := <-disconnected; err != nil {
			t.Fatal(err)
		}
		if _, err := store.load(selection); !errors.Is(err, errRegistrationStorage) {
			t.Fatal("disconnect left the registration in storage")
		}
		if err := saved.checkCatalog(t.Context(), store, noRequests, clock); !errors.Is(err, ErrUnverified) {
			t.Fatal("a copied handle verified a disconnected registration")
		}
	})
}

func assertDirectProbeRequest(t *testing.T, req *http.Request) {
	t.Helper()
	if req.Method != http.MethodPost || req.URL.String() != "https://api.openai.com/v1/responses" ||
		req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Accept") != "text/event-stream" ||
		req.GetBody != nil {
		t.Fatal("unexpected Responses probe request")
	}
	t.Cleanup(func() { _ = req.Body.Close() })
	var body map[string]any
	decoder := json.NewDecoder(req.Body)
	want := map[string]any{
		"model": "gpt-6-luna", "input": "This is a fictional connection check. Reply with READY.",
		"store": false, "stream": true, "tools": []any{},
	}
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !reflect.DeepEqual(body, want) {
		t.Fatal("Responses body did not match the fixed fictional probe")
	}
}

func TestDirectProbeCompletion(t *testing.T) {
	comment := ":" + strings.Repeat("x", 1021) + "\n\n"
	for _, tc := range []struct {
		name, stream string
		want         bool
	}{
		{name: "completed SSE", stream: "data: {\"type\":\"response.created\"}\n\n" + completedResponsesFrame, want: true},
		{name: "terminal marker after completion", stream: completedResponsesFrame + "data: [DONE]\n\n", want: true},
		{name: "terminal marker without completion", stream: "data: [DONE]\n\n"},
		{name: "failure after terminal marker", stream: completedResponsesFrame + "data: [DONE]\n\ndata: {\"type\":\"response.failed\"}\n\n"},
		{name: "duplicate terminal marker", stream: completedResponsesFrame + "data: [DONE]\n\ndata: [DONE]\n\n"},
		{name: "oversized trailing data after terminal marker", stream: strings.Repeat(comment, maxTurnStreamBytes/len(comment)-1) + completedResponsesFrame + "data: [DONE]\n\n" + comment},
		{name: "multiline CRLF", stream: strings.ReplaceAll(strings.Replace(completedResponsesFrame, `,"response":`, ",\ndata: \"response\":", 1), "\n", "\r\n"), want: true},
		{name: "delta only", stream: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"READY\"}\n\n"},
		{name: "truncated frame", stream: strings.TrimSuffix(completedResponsesFrame, "\n")},
		{name: "incorrect model", stream: strings.Replace(completedResponsesFrame, "gpt-6-luna", "gpt-6", 1)},
		{name: "incorrect marker", stream: strings.Replace(completedResponsesFrame, "READY", "NOT READY", 1)},
		{name: "incomplete", stream: "data: {\"type\":\"response.incomplete\"}\n\n" + completedResponsesFrame},
		{name: "failure", stream: "data: {\"type\":\"response.failed\"}\n\n" + completedResponsesFrame},
		{name: "event mismatch", stream: strings.Replace(completedResponsesFrame, "event: response.completed", "event: error", 1)},
		{name: "duplicate completion", stream: completedResponsesFrame + completedResponsesFrame},
		{name: "ambiguous completed model", stream: strings.Replace(completedResponsesFrame, `"model":"gpt-6-luna"`, `"model":"gpt-6","model":"gpt-6-luna"`, 1)},
		{name: "oversized frame", stream: strings.Repeat(":"+strings.Repeat("x", 1022)+"\n", maxTurnFrameBytes/1024) + "\n" + completedResponsesFrame},
		{name: "oversized stream", stream: strings.Repeat(comment, maxTurnStreamBytes/len(comment)) + completedResponsesFrame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := completedDirectProbe(strings.NewReader(tc.stream)); got != tc.want {
				t.Fatalf("probe completion = %t, want %t", got, tc.want)
			}
			if got := completedDirectProbe(iotest.HalfReader(strings.NewReader(tc.stream))); got != tc.want {
				t.Fatalf("probe completion with split reads = %t, want %t", got, tc.want)
			}
		})
	}
}
