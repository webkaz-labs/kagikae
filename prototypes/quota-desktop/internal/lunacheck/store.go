package lunacheck

import (
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"time"
)

const (
	registrationKeychainService = "dev.kagikae.quota-prototype.luna.registration"
	maxRegistrationRecordBytes  = maxTokenReplyBytes + (8 << 10)
)

var errRegistrationStorage = errors.New("Luna registration storage unavailable")

// registrationSelection identifies the issued client and previously verified
// subject. Its Keychain account is opaque and includes both values.
type registrationSelection struct {
	clientID, subject string
}

func (s registrationSelection) account() (string, error) {
	if !validIssuedClientID(s.clientID) || !validRegistrationSubject(s.subject) {
		return "", errRegistrationStorage
	}
	digest := sha256.Sum256([]byte(s.clientID + "\x00" + s.subject))
	return hex.EncodeToString(digest[:]), nil
}

type registrationKeychain interface {
	// Add creates a new item and must reject an existing account. It copies
	// the payload before returning. Load returns a caller-owned buffer.
	add(account string, payload []byte) error
	load(account string) ([]byte, error)
	remove(account string) error
}

type registrationStore struct {
	keychain registrationKeychain
}

func (s registrationStore) backend() registrationKeychain {
	if s.keychain != nil {
		return s.keychain
	}
	return nativeRegistrationKeychain{}
}

type registrationRecord struct {
	Version       int       `json:"version"`
	ClientID      string    `json:"client_id"`
	Subject       string    `json:"subject"`
	AccessToken   string    `json:"access_token"`
	IDToken       string    `json:"id_token"`
	RefreshToken  string    `json:"refresh_token,omitempty"`
	GrantedScopes string    `json:"scope"`
	AccessExpires time.Time `json:"access_expires_at"`
}

func (registrationRecord) String() string     { return "Luna registration record (redacted)" }
func (r registrationRecord) GoString() string { return r.String() }

func (r registrationRecord) valid() bool {
	return r.Version == 1 && validOpaqueValue(r.AccessToken) && validOpaqueValue(r.IDToken) &&
		(r.RefreshToken == "" || validOpaqueValue(r.RefreshToken)) && r.AccessExpires.After(time.Unix(0, 0))
}

func (s registrationStore) save(reg verifiedRegistration) (registrationSelection, error) {
	selection := registrationSelection{clientID: reg.clientID, subject: reg.subject}
	account, err := selection.account()
	if err != nil {
		return registrationSelection{}, errRegistrationStorage
	}
	record := registrationRecord{
		Version: 1, ClientID: reg.clientID, Subject: reg.subject, AccessToken: reg.accessToken,
		IDToken: reg.idToken, RefreshToken: reg.refreshToken, GrantedScopes: reg.grantedScopes,
		AccessExpires: reg.accessExpiresAt.UTC(),
	}
	if !record.valid() {
		return registrationSelection{}, errRegistrationStorage
	}
	payload, err := json.Marshal(record)
	defer clear(payload)
	if err != nil || len(payload) > maxRegistrationRecordBytes || s.backend().add(account, payload) != nil {
		return registrationSelection{}, errRegistrationStorage
	}
	return selection, nil
}

func (s registrationStore) load(selection registrationSelection) (verifiedRegistration, error) {
	account, err := selection.account()
	if err != nil {
		return verifiedRegistration{}, errRegistrationStorage
	}
	payload, err := s.backend().load(account)
	defer clear(payload)
	if err != nil || len(payload) > maxRegistrationRecordBytes {
		return verifiedRegistration{}, errRegistrationStorage
	}
	var record registrationRecord
	if json.Unmarshal(payload, &record, json.RejectUnknownMembers(true)) != nil || !record.valid() ||
		record.ClientID != selection.clientID || record.Subject != selection.subject {
		return verifiedRegistration{}, errRegistrationStorage
	}
	return verifiedRegistration{
		clientID: record.ClientID, subject: record.Subject, accessToken: record.AccessToken,
		idToken: record.IDToken, refreshToken: record.RefreshToken, grantedScopes: record.GrantedScopes,
		accessExpiresAt: record.AccessExpires,
	}, nil
}

func (s registrationStore) remove(selection registrationSelection) error {
	account, err := selection.account()
	if err != nil || s.backend().remove(account) != nil {
		return errRegistrationStorage
	}
	return nil
}
