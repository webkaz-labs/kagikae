package codex

import (
	"cmp"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// loginOwner is what one ChatGPT login says about whose it is; "" is a value
// the payload does not carry readably. It never leaves this package.
type loginOwner struct {
	workspace string
	user      string
	email     string
}

// CompareOwner compares the owner of two codex logins (docs/ADAPTERS.md
// § Recapture attribution): the workspace, then the user, and the email only
// when a user id is unreadable on either side. It decides only when both are
// ChatGPT logins that each name one account throughout (CredentialConflict is
// not Detected); a value counts only when both sides carry it. A different
// workspace is a different account even for the same user.
func (Codex) CompareOwner(recorded, live []byte) adapter.OwnerVerdict {
	a, ok := ownerOf(recorded)
	if !ok {
		return adapter.OwnerUnknown
	}
	b, ok := ownerOf(live)
	if !ok {
		return adapter.OwnerUnknown
	}
	if a.workspace != "" && b.workspace != "" && a.workspace != b.workspace {
		return adapter.OwnerDifferent
	}
	if a.user != "" && b.user != "" {
		if a.user != b.user {
			return adapter.OwnerDifferent
		}
		return adapter.OwnerSame
	}
	// Email only stands in for a missing user id, and only as evidence against:
	// an address can be changed, so equal ones prove nothing. Case is ignored so
	// that a recased address is not mistaken for another account.
	if a.email != "" && b.email != "" && !strings.EqualFold(a.email, b.email) {
		return adapter.OwnerDifferent
	}
	return adapter.OwnerUnknown
}

// NamesWorkspace reports whether payload is one owner's ChatGPT login that names its
// workspace. CompareOwner answers Same for equal users whatever the workspaces are when
// either side names none.
func (Codex) NamesWorkspace(payload []byte) bool {
	owner, ok := ownerOf(payload)
	return ok && owner.workspace != ""
}

// MatchRefreshTokens compares nonempty refresh tokens from verified login files.
func (Codex) MatchRefreshTokens(left, right []byte) (same, comparable bool) {
	a, _ := readRefreshToken(left)
	b, _ := readRefreshToken(right)
	return a == b && a != "", a != "" && b != ""
}

// LosesRefreshToken reports whether next is a ChatGPT login without a refresh
// token and saved one that has it: a login copy (AppLoginCopy, RunLoginCopy) in
// place of the login it was made from, which no renewal could undo.
func (Codex) LosesRefreshToken(saved, next []byte) bool {
	if _, chatGPT := ownerOf(next); !chatGPT && !externalLogin(next) {
		return false
	}
	incoming, known := readRefreshToken(next)
	kept, _ := readRefreshToken(saved)
	return known && incoming == "" && kept != ""
}

func readRefreshToken(payload []byte) (string, bool) {
	var doc struct {
		Tokens struct {
			Refresh jsontext.Value   `json:"refresh_token"`
			Other   quotaJSONMembers `json:",embed"`
		} `json:"tokens"`
	}
	if json.Unmarshal(payload, &doc) != nil || doc.Tokens.Other.hasAlias("refresh_token") {
		return "", false
	}
	if len(doc.Tokens.Refresh) == 0 {
		return "", true
	}
	var token string
	if doc.Tokens.Refresh.Kind() != '"' || json.Unmarshal(doc.Tokens.Refresh, &token) != nil {
		return "", false
	}
	return token, true
}

// ownerOf reads a ChatGPT login's owner. ok is false for a payload that is not
// one (chatGPTLogin) and for one that mixes two accounts, which has no single
// owner to compare; the conflict verdict handles that one.
func ownerOf(payload []byte) (loginOwner, bool) {
	tokens, ok := chatGPTLogin(payload)
	if !ok {
		return loginOwner{}, false
	}
	return tokens.owner()
}

// owner is whose the tokens are. ok is false for those of two accounts.
func (t chatGPTTokens) owner() (loginOwner, bool) {
	if t.conflict() == adapter.ConflictDetected {
		return loginOwner{}, false
	}
	owner := idTokenOwner(t.IDToken)
	owner.workspace = cmp.Or(t.AccountID, owner.workspace)
	return owner, true
}

type chatGPTIdentity struct {
	AccountID     string `json:"chatgpt_account_id"`
	ChatGPTUserID string `json:"chatgpt_user_id"`
}

// idTokenOwner reads the id_token's claims: the workspace and user from the
// "https://api.openai.com/auth" object (chatgpt_user_id, else user_id), and the
// top-level email, else the "https://api.openai.com/profile" one. A token that
// does not decode, or claims of the wrong type, carry nothing.
func idTokenOwner(token string) loginOwner {
	var doc struct {
		Email string `json:"email"`
		Auth  struct {
			chatGPTIdentity
			UserID string `json:"user_id"`
		} `json:"https://api.openai.com/auth"`
		Profile struct {
			Email string `json:"email"`
		} `json:"https://api.openai.com/profile"`
	}
	if !jwtClaims(token, &doc) {
		return loginOwner{}
	}
	return loginOwner{
		workspace: doc.Auth.AccountID,
		user:      cmp.Or(doc.Auth.ChatGPTUserID, doc.Auth.UserID),
		email:     cmp.Or(doc.Email, doc.Profile.Email),
	}
}

var _ adapter.OwnerComparer = Codex{}
