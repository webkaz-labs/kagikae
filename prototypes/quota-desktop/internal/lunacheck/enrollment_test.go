package lunacheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestFinishRegistrationStoresOnlyVerifiedPlanGrant(t *testing.T) {
	const subject = "synthetic-subject-canary"
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	token, keys := signedIDFixture(t, "oaiapp_test-registration", "nonce-canary", subject, now.Add(time.Hour))
	for _, tc := range []struct {
		name, scopes string
		want         error
	}{
		{name: "verified plan grant", scopes: "openid " + scope},
		{name: "verified identity without plan grant", scopes: "openid", want: ErrRegistrationPlanGrant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof := exchangeFixtureCode(t)
			pending := pendingEnrollmentFixture(t, proof)
			keychain := memoryRegistrationKeychain{records: make(map[string][]byte)}
			store := registrationStore{keychain: keychain}
			payload, err := json.Marshal(map[string]any{
				"token_type": "Bearer", "access_token": "access-canary", "id_token": token,
				"expires_in": 3600, "scope": tc.scopes,
			})
			if err != nil {
				t.Fatal(err)
			}
			requests := 0
			transport := catalogRoundTrip(func(req *http.Request) (*http.Response, error) {
				requests++
				switch req.URL.String() {
				case "https://auth.openai.com/api/accounts/oauth/token":
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
				case registrationKeysURL:
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(keys)))}, nil
				default:
					t.Fatal("unexpected registration endpoint")
					return nil, nil
				}
			})
			clock := func() time.Time { return now }
			saved, err := pending.finish(transport, store, clock)
			if !errors.Is(err, tc.want) {
				t.Fatalf("finish returned %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if saved != (SavedRegistration{}) || len(keychain.records) != 0 {
					t.Fatal("ineligible grant was stored")
				}
			} else {
				loaded, loadErr := store.load(saved.selection)
				if loadErr != nil || loaded.subject != subject || loaded.clientID != proof.clientID || !loaded.planUsable(now) || len(keychain.records) != 1 {
					t.Fatal("the exact verified registration could not be reloaded")
				}
				if strings.Contains(fmt.Sprintf("%#v", saved), "canary") {
					t.Fatal("saved registration revealed its subject")
				}
			}
			if replay, replayErr := pending.finish(transport, store, clock); !errors.Is(replayErr, ErrRegistrationUnavailable) || replay != (SavedRegistration{}) || requests != 2 {
				t.Fatal("the authorization attempt was replayed")
			}
		})
	}
}

func TestCloseCancelsEnrollmentInFlight(t *testing.T) {
	pending := pendingEnrollmentFixture(t, exchangeFixtureCode(t))
	keychain := memoryRegistrationKeychain{records: make(map[string][]byte)}
	started := make(chan struct{})
	transport := catalogRoundTrip(func(req *http.Request) (*http.Response, error) {
		close(started)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	done := make(chan error, 1)
	go func() {
		_, err := pending.finish(transport, registrationStore{keychain: keychain}, time.Now)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("exchange never started")
	}
	pending.Close()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || len(keychain.records) != 0 {
			t.Fatal("closing an in-flight enrollment did not stop it before storage")
		}
	case <-time.After(time.Second):
		t.Fatal("closing the attempt did not cancel the exchange")
	}
}

func pendingEnrollmentFixture(t *testing.T, proof RegistrationCode) *PendingRegistration {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), registrationTimeout)
	stopped := make(chan struct{})
	close(stopped)
	p := &PendingRegistration{ctx: ctx, cancel: cancel, stopped: stopped, result: make(chan registrationResult, 1)}
	p.result <- registrationResult{proof: proof}
	t.Cleanup(p.Close)
	return p
}
