package codex

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"time"

	"github.com/webkaz-labs/kagikae/internal/patch"
)

// AppLogin is what a ChatGPT app home's auth.json, or a login it can be made
// from, says: whose it is, until when its access token lasts, and whether it
// carries a refresh token.
type AppLogin struct {
	Principal OfficialQuotaPrincipal
	Expires   time.Time
	Renewable bool
}

// ReadAppLogin reads a ChatGPT login whose shape kae can copy for the app. It
// refuses an API key, other sessions, contradictory identities, an unreadable
// expiry and a missing last_refresh: those are logins kae cannot describe, and
// a file the app itself changed into one of them is not kae's copy.
func (ad Codex) ReadAppLogin(payload []byte) (AppLogin, bool) {
	var document struct {
		APIKey        jsontext.Value   `json:"OPENAI_API_KEY"`
		OtherSessions jsontext.Value   `json:"other_sessions"`
		Other         quotaJSONMembers `json:",embed"`
	}
	login, coherent := parseQuotaLogin(payload)
	principal, identified := ad.CapturedQuotaPrincipal(payload)
	refresh, known := readRefreshToken(payload)
	if !coherent || !identified || !known || readManagedLoginRevision(payload).refreshed.IsZero() ||
		json.Unmarshal(payload, &document) != nil ||
		document.Other.hasAlias("OPENAI_API_KEY", "other_sessions", "otherSessions") ||
		!emptyJSONMember(document.APIKey) || !emptyJSONMember(document.OtherSessions) {
		return AppLogin{}, false
	}
	return AppLogin{
		Principal: principal, Expires: time.Unix(login.expiry, 0).UTC(),
		Renewable: refresh != "",
	}, true
}

func emptyJSONMember(value jsontext.Value) bool {
	switch string(value) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

// AppLoginCopy is login with its refresh token emptied and every other byte
// kept, so the app signs in with the same access token but cannot rotate the
// saved login's grant.
func (ad Codex) AppLoginCopy(login []byte) ([]byte, AppLogin, bool) {
	before, ok := ad.ReadAppLogin(login)
	if !ok {
		return nil, AppLogin{}, false
	}
	copied, err := patch.SetPointer(login, "/tokens/refresh_token", []byte(`""`))
	if err != nil {
		return nil, AppLogin{}, false
	}
	after, ok := ad.ReadAppLogin(copied)
	before.Renewable = false
	if !ok || after != before {
		return nil, AppLogin{}, false
	}
	return copied, after, true
}
