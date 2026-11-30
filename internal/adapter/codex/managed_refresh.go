package codex

import (
	json "encoding/json/v2"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

type managedLoginRevision struct {
	grant     adapter.ResidentAccount
	refreshed time.Time
}

func readManagedLoginRevision(payload []byte) managedLoginRevision {
	var document struct {
		Refreshed time.Time `json:"last_refresh"`
		Tokens    struct {
			Grant string           `json:"login_owner_id"`
			Other quotaJSONMembers `json:",embed"`
		} `json:"tokens"`
		Other quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(payload, &document) != nil ||
		document.Other.hasAlias("last_refresh", "tokens") ||
		document.Tokens.Other.hasAlias("login_owner_id", "loginOwnerId") {
		return managedLoginRevision{}
	}
	grant, _ := adapter.NewResidentAccount(document.Tokens.Grant)
	return managedLoginRevision{grant, document.Refreshed}
}

// SeparateManagedLoginGrant rejects copied grants even after their refresh
// token values have diverged.
func (ad Codex) SeparateManagedLoginGrant(current, source []byte) bool {
	a, b := readManagedLoginRevision(current), readManagedLoginRevision(source)
	sameToken, comparable := ad.MatchRefreshTokens(current, source)
	var absent adapter.ResidentAccount
	return !a.refreshed.IsZero() && !b.refreshed.IsZero() &&
		a.grant != absent && b.grant != absent && !a.grant.Same(b.grant) && comparable && !sameToken
}

// ManagedLoginRefreshed requires persisted evidence in addition to the RPC
// result, which can describe cached auth even when the refresh failed.
func (ad Codex) ManagedLoginRefreshed(before, after []byte, expected OfficialQuotaPrincipal, now time.Time) bool {
	prior, current := readManagedLoginRevision(before), readManagedLoginRevision(after)
	return !prior.refreshed.IsZero() && current.refreshed.After(prior.refreshed) &&
		prior.grant.Same(current.grant) && ad.BrowserCredentialMatches(after, expected, now)
}

func managedActiveGrant(result []byte) adapter.ResidentAccount {
	var document struct {
		Active string           `json:"activeSessionId"`
		Other  quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(result, &document) != nil || document.Other.hasAlias("activeSessionId", "active_session_id") {
		return adapter.ResidentAccount{}
	}
	grant, _ := adapter.NewResidentAccount(document.Active)
	return grant
}
