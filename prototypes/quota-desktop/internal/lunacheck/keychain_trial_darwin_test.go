//go:build darwin && cgo && luna_keychain_trial

package lunacheck

import (
	"errors"
	"os"
	"testing"
)

func TestLunaProtectedStoreTrial(t *testing.T) {
	if os.Getenv("KAGIKAE_LUNA_KEYCHAIN_TRIAL") != "1" {
		t.Skip("set KAGIKAE_LUNA_KEYCHAIN_TRIAL=1 to allow the fictional registration trial")
	}
	if !(nativeRegistrationKeychain{}).hasSigningIdentity() {
		t.Fatal("Luna protected store trial requires the app's signing identity")
	}

	registration := storedRegistrationFixture()
	registration.clientID = "oaiapp_keychain-trial-" + registrationRandom()
	registration.subject = "keychain-trial-" + registrationRandom()
	want := registrationSelection{clientID: registration.clientID, subject: registration.subject}
	account, err := want.account()
	const checkOnly, deleteFirst = false, true
	if err != nil || !registrationTrialItemAbsent(account, checkOnly) {
		t.Fatal("could not establish a vacant address for the fictional registration")
	}

	store := registrationStore{}
	selection, err := store.save(registration)
	if err != nil {
		t.Fatal("could not create the fictional registration")
	}
	t.Cleanup(func() {
		if !registrationTrialItemAbsent(account, deleteFirst) {
			t.Error("could not remove the fictional registration and confirm its absence")
		}
	})
	if selection != want {
		t.Fatal("save selected a different registration")
	}
	if loaded, err := store.load(selection); err != nil || loaded != registration {
		t.Fatal("the exact fictional registration did not reload")
	}
	for _, wrong := range []registrationSelection{
		{clientID: registration.clientID + "-other", subject: registration.subject},
		{clientID: registration.clientID, subject: registration.subject + "-other"},
	} {
		wrongAccount, err := wrong.account()
		if err != nil || wrongAccount == account || !registrationTrialItemAbsent(wrongAccount, checkOnly) {
			t.Fatal("could not establish absence for a different selection")
		}
		if loaded, err := store.load(wrong); !errors.Is(err, errRegistrationStorage) || loaded != (verifiedRegistration{}) {
			t.Fatal("a different selection did not return an unavailable registration")
		}
	}

	replacement := registration
	replacement.accessToken = "replacement-canary"
	if _, err := store.save(replacement); !errors.Is(err, errRegistrationStorage) {
		t.Error("duplicate create was not refused")
	}
	if loaded, err := store.load(selection); err != nil || loaded != registration {
		t.Error("the original fictional registration did not survive duplicate create")
	}
}
