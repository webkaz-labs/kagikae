package lunacheck

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type memoryRegistrationKeychain struct {
	records map[string][]byte
}

func (m memoryRegistrationKeychain) add(account string, payload []byte) error {
	if _, exists := m.records[account]; exists {
		return errRegistrationStorage
	}
	m.records[account] = slices.Clone(payload)
	return nil
}

func (m memoryRegistrationKeychain) load(account string) ([]byte, error) {
	payload, ok := m.records[account]
	if !ok {
		return nil, errRegistrationStorage
	}
	return slices.Clone(payload), nil
}

func (m memoryRegistrationKeychain) remove(account string) error {
	delete(m.records, account)
	return nil
}

func storedRegistrationFixture() verifiedRegistration {
	return verifiedRegistration{
		clientID: "oaiapp_synthetic-canary", subject: "subject-canary", accessToken: "access-canary",
		idToken: "id-canary", refreshToken: "refresh-canary", grantedScopes: "openid " + scope,
		accessExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func TestRegistrationStoreBindsExactClientAndSubjectWithoutReplacement(t *testing.T) {
	keychain := memoryRegistrationKeychain{records: make(map[string][]byte)}
	store := registrationStore{keychain: keychain}
	registration := storedRegistrationFixture()
	selection, err := store.save(registration)
	if err != nil {
		t.Fatal(err)
	}
	account, err := selection.account()
	if err != nil || len(account) != 64 || strings.Contains(account, "canary") || len(keychain.records) != 1 {
		t.Fatal("storage address is not an opaque key for one item")
	}
	for _, candidate := range []registrationSelection{
		{clientID: "oaiapp_other", subject: registration.subject},
		{clientID: registration.clientID, subject: "other-subject"},
	} {
		other, err := candidate.account()
		if err != nil || other == account {
			t.Fatal("different registration selected the same item")
		}
		if _, err := store.load(candidate); !errors.Is(err, errRegistrationStorage) {
			t.Fatal("missing registration was loaded")
		}
		// Reject even if the protected backend supplies a record at the wrong address.
		keychain.records[other] = keychain.records[account]
		if _, err := store.load(candidate); !errors.Is(err, errRegistrationStorage) {
			t.Fatal("misplaced registration was loaded")
		}
	}
	replacement := registration
	replacement.accessToken = "replacement-canary"
	if _, err := store.save(replacement); !errors.Is(err, errRegistrationStorage) {
		t.Fatal("first registration silently replaced an existing item")
	}
	loaded, err := store.load(selection)
	if err != nil || loaded != registration || !loaded.planUsable(loaded.accessExpiresAt.Add(-time.Second)) ||
		loaded.planUsable(loaded.accessExpiresAt) || strings.Contains(fmt.Sprintf("%v %+v %#v", loaded, loaded, loaded), "canary") {
		t.Fatal("stored identity, plan lifetime or redaction changed", err)
	}
}

func TestRegistrationStoreRejectsInvalidRecords(t *testing.T) {
	keychain := memoryRegistrationKeychain{records: make(map[string][]byte)}
	store := registrationStore{keychain: keychain}
	selection, err := store.save(storedRegistrationFixture())
	if err != nil {
		t.Fatal(err)
	}
	account, err := selection.account()
	if err != nil {
		t.Fatal(err)
	}
	original := keychain.records[account]
	for _, payload := range [][]byte{
		bytes.Replace(original, []byte(`"version":1`), []byte(`"version":2`), 1),
		bytes.Replace(original, []byte(`"access-canary"`), []byte(`"invalid token"`), 1),
		append([]byte(`{"scope":"other",`), original[1:]...),
		append([]byte(`{"unknown":"value",`), original[1:]...),
		make([]byte, maxRegistrationRecordBytes+1),
	} {
		keychain.records[account] = payload
		if loaded, err := store.load(selection); !errors.Is(err, errRegistrationStorage) || loaded != (verifiedRegistration{}) {
			t.Fatal("invalid protected record yielded a registration")
		}
	}
}

func TestRegistrationStoreRemovesOnlyTheSelectedRegistration(t *testing.T) {
	keychain := memoryRegistrationKeychain{records: make(map[string][]byte)}
	store := registrationStore{keychain: keychain}
	first := storedRegistrationFixture()
	selection, err := store.save(first)
	if err != nil {
		t.Fatal(err)
	}
	other := first
	other.subject = "other-subject"
	otherSelection, err := store.save(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.remove(registrationSelection{}); !errors.Is(err, errRegistrationStorage) || len(keychain.records) != 2 {
		t.Fatal("invalid selection removed a registration")
	}
	for range 2 {
		if err := store.remove(selection); err != nil {
			t.Fatal(err)
		}
		if _, err := store.load(selection); !errors.Is(err, errRegistrationStorage) {
			t.Fatal("removed registration can still be loaded")
		}
		if retained, err := store.load(otherSelection); err != nil || retained != other {
			t.Fatal("removal changed the other registration", err)
		}
	}
}

type retryRemovalKeychain struct {
	memoryRegistrationKeychain
	attempts int
}

func (m *retryRemovalKeychain) remove(account string) error {
	m.attempts++
	if m.attempts == 1 {
		return errRegistrationStorage
	}
	return m.memoryRegistrationKeychain.remove(account)
}

func TestDisconnectKeepsChecksDisabledWhileRemovalCanBeRetried(t *testing.T) {
	keychain := &retryRemovalKeychain{memoryRegistrationKeychain: memoryRegistrationKeychain{records: make(map[string][]byte)}}
	store := registrationStore{keychain: keychain}
	selection, err := store.save(storedRegistrationFixture())
	if err != nil {
		t.Fatal(err)
	}
	saved := newSavedRegistration(selection)
	if err := saved.disconnect(store); !errors.Is(err, errRegistrationStorage) {
		t.Fatal("the failed removal was not reported", err)
	}
	if _, finish := saved.startCheck(t.Context()); finish != nil {
		t.Fatal("failed removal re-enabled checks")
	}
	if err := saved.disconnect(store); err != nil {
		t.Fatal("could not retry removal", err)
	}
	if err := saved.disconnect(store); err != nil || keychain.attempts != 2 {
		t.Fatal("repeated disconnect after removal should be inert", err)
	}
}
