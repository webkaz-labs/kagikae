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

type ManagedLoginGrantRelation uint8

const (
	ManagedLoginGrantUnverified ManagedLoginGrantRelation = iota
	ManagedLoginGrantIndependent
	ManagedLoginGrantShared
)

func (ad Codex) CompareManagedLoginGrants(current, source []byte) ManagedLoginGrantRelation {
	a, b := readManagedLoginRevision(current), readManagedLoginRevision(source)
	sameToken, comparable := ad.MatchRefreshTokens(current, source)
	if a.grant.Same(b.grant) || comparable && sameToken {
		return ManagedLoginGrantShared
	}
	var absent adapter.ResidentAccount
	if !a.refreshed.IsZero() && !b.refreshed.IsZero() && a.grant != absent && b.grant != absent && comparable {
		return ManagedLoginGrantIndependent
	}
	return ManagedLoginGrantUnverified
}

// ExpiredManagedLoginWithoutRefresh identifies a dated, coherent login that
// cannot renew because the refresh token is absent.
func (Codex) ExpiredManagedLoginWithoutRefresh(payload []byte, now time.Time) bool {
	login, known := parseQuotaLogin(payload)
	refresh, valid := readRefreshToken(payload)
	return known && valid && refresh == "" && login.expiredAt(now)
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
