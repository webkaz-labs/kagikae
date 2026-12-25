package codex

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/internal/jwt"
)

// HasExpiredQuotaCapture checks only the supplied capture. It performs no IO.
func (Codex) HasExpiredQuotaCapture(saved []byte, now time.Time) bool {
	captured, ok := parseQuotaLogin(saved)
	return ok && captured.expiredAt(now)
}

// ProbeUsageWithLiveCredential builds a usage request for the same user and
// workspace as an expired capture. It calls read at most once, after verifying
// the capture has a dated, expired bearer and coherent token claims. The
// candidate must still be fresh after read returns. The returned check is
// bound to that candidate and rejects contradictory response identity.
// The caller must supply trusted inputs because JWT signatures are not verified.
func (Codex) ProbeUsageWithLiveCredential(saved []byte, now func() time.Time, read func() ([]byte, bool)) (*http.Request, func([]byte) bool) {
	captured, ok := parseQuotaLogin(saved)
	if !ok || now == nil || read == nil || !captured.expiredAt(now()) {
		return nil, nil
	}
	payload, ok := read()
	if !ok {
		return nil, nil
	}
	live, ok := parseQuotaLogin(payload)
	if !ok || live.expiredAt(now()) || live.owner != captured.owner {
		return nil, nil
	}
	req, ok := usageRequest(live.bearer, live.owner.AccountID)
	if !ok {
		return nil, nil
	}
	return req, live.owner.matchesQuotaResponse
}

func (owner chatGPTIdentity) matchesQuotaResponse(body []byte) bool {
	var response struct {
		AccountID jsontext.Value   `json:"account_id"`
		UserID    jsontext.Value   `json:"user_id"`
		Other     quotaJSONMembers `json:",embed"`
	}
	return json.Unmarshal(body, &response) == nil && !response.Other.hasAlias("account_id", "user_id", "accountId", "userId") &&
		optionalQuotaIDMatches(response.AccountID, owner.AccountID) &&
		optionalQuotaIDMatches(response.UserID, owner.ChatGPTUserID)
}

func optionalQuotaIDMatches(field jsontext.Value, expected string) bool {
	if len(field) == 0 || field.Kind() == 'n' {
		return true
	}
	var value string
	return json.Unmarshal(field, &value) == nil && value == expected
}

type quotaLogin struct {
	owner  chatGPTIdentity
	bearer string
	expiry int64
	// issued is the access token's issue time, or 0 when it is unreadable.
	issued int64
	// signedIn is when the user signed in for this login, or 0 when it is
	// unreadable. A refresh keeps it.
	signedIn int64
}

func (login quotaLogin) expiredAt(now time.Time) bool { return login.expiry <= now.Unix() }

func parseQuotaLogin(payload []byte) (quotaLogin, bool) {
	var doc struct {
		Mode   jsontext.Value `json:"auth_mode"`
		Tokens *struct {
			chatGPTTokens
			Other quotaJSONMembers `json:",embed"`
		} `json:"tokens"`
		Other quotaJSONMembers `json:",embed"`
	}
	if json.Unmarshal(payload, &doc) != nil || doc.Tokens == nil ||
		doc.Other.hasAlias("auth_mode", "tokens") ||
		doc.Tokens.Other.hasAlias("id_token", "access_token", "account_id") {
		return quotaLogin{}, false
	}
	if len(doc.Mode) != 0 {
		var mode string
		if json.Unmarshal(doc.Mode, &mode) != nil || mode != authModeChatGPT {
			return quotaLogin{}, false
		}
	}
	id, idOK := parseQuotaClaims(doc.Tokens.IDToken)
	bearer, bearerOK := parseQuotaClaims(doc.Tokens.AccessToken)
	if !idOK || !bearerOK || bearer.Expiry <= 0 ||
		id.Auth.chatGPTIdentity != bearer.Auth.chatGPTIdentity || doc.Tokens.AccountID != id.Auth.AccountID ||
		strings.ContainsFunc(doc.Tokens.AccessToken, invalidUsageHeaderRune) ||
		strings.ContainsFunc(doc.Tokens.AccountID, invalidUsageHeaderRune) {
		return quotaLogin{}, false
	}
	return quotaLogin{
		owner: id.Auth.chatGPTIdentity, bearer: doc.Tokens.AccessToken, expiry: bearer.Expiry,
		issued: bearer.seconds("iat", bearer.Issued), signedIn: id.seconds("auth_time", id.SignedIn),
	}, true
}

type quotaTokenClaims struct {
	Auth struct {
		chatGPTIdentity
		Other quotaJSONMembers `json:",embed"`
	} `json:"https://api.openai.com/auth"`
	Expiry int64 `json:"exp"`
	// Issued only tunes the renewal schedule and SignedIn only tells two logins
	// apart, so a malformed value is not an error.
	Issued   jsontext.Value   `json:"iat"`
	SignedIn jsontext.Value   `json:"auth_time"`
	Other    quotaJSONMembers `json:",embed"`
}

// seconds reads the time claim name from raw, or 0 when it is unreadable.
func (claims quotaTokenClaims) seconds(name string, raw jsontext.Value) int64 {
	var at int64
	if claims.Other.hasAlias(name) || json.Unmarshal(raw, &at) != nil {
		return 0
	}
	return at
}

func parseQuotaClaims(token string) (quotaTokenClaims, bool) {
	payload, ok := jwt.Payload(token)
	var claims quotaTokenClaims
	if !ok || json.Unmarshal(payload, &claims) != nil ||
		claims.Other.hasAlias("https://api.openai.com/auth", "exp") ||
		claims.Auth.Other.hasAlias("chatgpt_user_id", "chatgpt_account_id") ||
		strings.TrimSpace(claims.Auth.ChatGPTUserID) == "" || claims.Auth.AccountID == "" {
		return quotaTokenClaims{}, false
	}
	return claims, true
}

// JSON v2 rejects duplicate names and uses exact case. Also reject variants
// of inspected names, which a case-insensitive decoder could interpret as fields.
type quotaJSONMembers map[string]jsontext.Value

func (members quotaJSONMembers) hasAlias(names ...string) bool {
	for member := range members {
		for _, name := range names {
			if strings.EqualFold(member, name) {
				return true
			}
		}
	}
	return false
}

func invalidUsageHeaderRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}
