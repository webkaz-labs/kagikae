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
	"testing/synctest"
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
			reply := enrollmentReplyFixture(t, token, keys, tc.scopes)
			requests := 0
			transport := catalogRoundTrip(func(req *http.Request) (*http.Response, error) {
				requests++
				return reply.RoundTrip(req)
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

func TestCloseWaitsForCommittedEnrollment(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	token, keys := signedIDFixture(t, "oaiapp_test-registration", "nonce-canary", "synthetic-subject-canary", now.Add(time.Hour))
	synctest.Test(t, func(t *testing.T) {
		pending := pendingEnrollmentFixture(t, exchangeFixtureCode(t))
		keychain := blockedRegistrationKeychain{
			memoryRegistrationKeychain: memoryRegistrationKeychain{records: make(map[string][]byte)},
			started:                    make(chan struct{}), release: make(chan struct{}),
		}
		finished := make(chan error, 1)
		go func() {
			_, err := pending.finish(enrollmentReplyFixture(t, token, keys, scope), registrationStore{keychain: keychain}, func() time.Time { return now })
			finished <- err
		}()
		<-keychain.started
		closed := make(chan struct{})
		go func() {
			pending.Close()
			close(closed)
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close returned while the committed write was still in progress")
		default:
		}
		close(keychain.release)
		<-closed
		if err := <-finished; err != nil || len(keychain.records) != 1 {
			t.Fatal("cancellation after the commit point discarded a successful write")
		}
	})
}

type blockedRegistrationKeychain struct {
	memoryRegistrationKeychain
	started, release chan struct{}
}

func (b blockedRegistrationKeychain) add(account string, payload []byte) error {
	close(b.started)
	<-b.release
	return b.memoryRegistrationKeychain.add(account, payload)
}

func enrollmentReplyFixture(t *testing.T, token string, keys []byte, scopes string) catalogRoundTrip {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"token_type": "Bearer", "access_token": "access-canary", "id_token": token,
		"expires_in": 3600, "scope": scopes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case "https://auth.openai.com/api/accounts/oauth/token":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
		case registrationKeysURL:
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(keys)))}, nil
		default:
			return nil, errors.New("unexpected registration endpoint")
		}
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
