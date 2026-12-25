package codex

import (
	"encoding/base64"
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

// RefreshedAt is when the login in payload was last issued or refreshed, the zero time
// when payload does not carry it readably.
func (Codex) RefreshedAt(payload []byte) time.Time {
	return readManagedLoginRevision(payload).refreshed
}

type ManagedLoginGrantRelation uint8

const (
	ManagedLoginGrantUnverified ManagedLoginGrantRelation = iota
	ManagedLoginGrantIndependent
	ManagedLoginGrantShared
)

// CompareManagedLoginGrants says whether current, the login of a managed store, and
// source can be copies of one login, whose refresh would then invalidate the other
// copy (docs/ADAPTERS.md § Codex login maintenance). Codex marks each completed sign-in
// with login_owner_id, but a source from an older Codex has no mark, and an older Codex
// that rewrites a file drops it. Such a source is independent only when it names another
// user or another sign-in time.
func (ad Codex) CompareManagedLoginGrants(current, source []byte) ManagedLoginGrantRelation {
	a, b := readManagedLoginRevision(current), readManagedLoginRevision(source)
	sameToken, comparable := ad.MatchRefreshTokens(current, source)
	if a.grant.Same(b.grant) || comparable && sameToken {
		return ManagedLoginGrantShared
	}
	var absent adapter.ResidentAccount
	if !a.refreshed.IsZero() && !b.refreshed.IsZero() && a.grant != absent && comparable &&
		(b.grant != absent || separateSignIns(current, source)) {
		return ManagedLoginGrantIndependent
	}
	return ManagedLoginGrantUnverified
}

// signInTimeTolerance is the most, in seconds, by which the sign-in times of two copies
// of one login may differ, in case the provider rounds the time.
const signInTimeTolerance = 60

// separateSignIns reports whether two coherent ChatGPT logins come from different
// sign-ins: they name different users, or both carry the sign-in time and it differs
// by more than signInTimeTolerance.
func separateSignIns(a, b []byte) bool {
	left, leftOK := parseQuotaLogin(a)
	right, rightOK := parseQuotaLogin(b)
	if !leftOK || !rightOK {
		return false
	}
	apart := max(left.signedIn, right.signedIn) - min(left.signedIn, right.signedIn)
	return left.owner.ChatGPTUserID != right.owner.ChatGPTUserID ||
		left.signedIn > 0 && right.signedIn > 0 && apart > signInTimeTolerance
}

// NextManagedLogin stands in for the login that the next approval gives the owner of
// saved, which has a grant, a refresh token, a refresh time and a sign-in time of its own.
// The provider can give an approval the sign-in time of the browser session, so the login
// itself can still turn out to be one that cannot be told apart.
// CompareManagedLoginGrants says with it, before the approval, whether another login can
// be told apart from that one.
func NextManagedLogin(saved []byte) []byte {
	const next = "kae-next-login"
	login, _ := parseQuotaLogin(saved)
	claims, _ := json.Marshal(map[string]any{
		"exp": 1, "auth_time": 1,
		"https://api.openai.com/auth": map[string]string{
			"chatgpt_user_id": login.owner.ChatGPTUserID, "chatgpt_account_id": login.owner.AccountID,
		},
	})
	token := "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".e30"
	payload, _ := json.Marshal(map[string]any{
		"last_refresh": "2026-01-01T00:00:00Z",
		"tokens": map[string]string{
			"login_owner_id": next, "refresh_token": next,
			"id_token": token, "access_token": token, "account_id": login.owner.AccountID,
		},
	})
	return payload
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
