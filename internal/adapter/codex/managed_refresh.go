package codex

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"strconv"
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

// NextManagedLogin compares the login that the next approval would give, which has
// a grant of its own, with a login that exists. It says before the approval whether
// the two can be told apart after it, so current is not read.
type NextManagedLogin struct{}

func (NextManagedLogin) CompareManagedLoginGrants(_, source []byte) ManagedLoginGrantRelation {
	login := readManagedLoginRevision(source)
	refresh, _ := readRefreshToken(source)
	var absent adapter.ResidentAccount
	if login.refreshed.IsZero() || login.grant == absent || refresh == "" {
		return ManagedLoginGrantUnverified
	}
	return ManagedLoginGrantIndependent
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

func readCachedManagedSession(call func(int, ...string) (jsontext.Value, error), requestID int, owner adapter.ResidentAccount, principal chatGPTIdentity, preamble ...string) (matched, signedOut bool, err error) {
	request := `{"id":` + strconv.Itoa(requestID) + `,"method":"accountSession/list","params":{"refreshWorkspaceMetadata":false}}`
	result, err := call(requestID, append(preamble, request)...)
	if err != nil {
		return false, false, err
	}
	var report accountSessions
	if json.Unmarshal(result, &report) != nil || report.Sessions == nil ||
		report.Other.hasAlias("activeSessionId", "active_session_id", "sessions") {
		return false, false, nil
	}
	if report.Active.Kind() == 'n' && len(report.Sessions) == 0 {
		return false, true, nil
	}
	var id string
	if json.Unmarshal(report.Active, &id) != nil || len(report.Sessions) != 1 {
		return false, false, nil
	}
	session := report.Sessions[0]
	grant, _ := adapter.NewResidentAccount(id)
	return owner.Same(grant) && session.ID == id && session.Active &&
		session.User == principal.ChatGPTUserID && session.Workspace == principal.AccountID &&
		!session.Other.hasAlias("sessionId", "session_id", "isActive", "is_active", "userId", "user_id",
			"selectedWorkspaceAccountId", "selected_workspace_account_id"), false, nil
}
