package lunacheck

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	registrationTokenURL = "https://" + registrationAuthorizationHost + "/api/accounts/oauth/token"
	maxTokenReplyBytes   = 64 << 10
)

var errRegistrationExchange = errors.New("ChatGPT authorization code exchange failed")

// registrationTokens is the unverified response. Identity and plan access
// must be validated before the credentials can be selected or persisted.
type registrationTokens struct {
	accessToken, idToken, refreshToken, scopes string
	expiresIn                                  int64
}

func (registrationTokens) String() string     { return "[unverified registration tokens]" }
func (r registrationTokens) GoString() string { return r.String() }

// exchangeRegistrationCode makes one attempt with the code and PKCE proof
// from the same completed callback. It never follows a redirect or exposes a
// response body or a transport error.
func exchangeRegistrationCode(ctx context.Context, code RegistrationCode, transport http.RoundTripper) (registrationTokens, error) {
	if ctx.Err() != nil || code.code == "" || code.clientID == "" || code.clientID == registrationBootstrapClientID ||
		code.redirectURI == "" || code.verifier == "" || code.nonce == "" || code.used == nil || !code.used.CompareAndSwap(false, true) {
		return registrationTokens{}, errRegistrationExchange
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {code.clientID},
		"code":          {code.code},
		"redirect_uri":  {code.redirectURI},
		"code_verifier": {code.verifier},
		"resource":      {registrationResource},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, registrationTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return registrationTokens{}, errRegistrationExchange
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	// The HTTP transport cannot reconstruct a submitted authorization code.
	request.GetBody = nil
	response, err := noRedirectClient(transport).Do(request)
	if err != nil {
		return registrationTokens{}, errRegistrationExchange
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return registrationTokens{}, errRegistrationExchange
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxTokenReplyBytes+1))
	if err != nil || len(body) > maxTokenReplyBytes || ctx.Err() != nil {
		return registrationTokens{}, errRegistrationExchange
	}
	var reply struct {
		AccessToken  string `json:"access_token"`
		IDToken      string `json:"id_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if json.Unmarshal(body, &reply) != nil || !strings.EqualFold(reply.TokenType, "Bearer") || reply.ExpiresIn <= 0 ||
		!validOpaqueValue(reply.AccessToken) || !validOpaqueValue(reply.IDToken) || reply.RefreshToken != "" && !validOpaqueValue(reply.RefreshToken) {
		return registrationTokens{}, errRegistrationExchange
	}
	return registrationTokens{
		accessToken: reply.AccessToken, idToken: reply.IDToken, refreshToken: reply.RefreshToken, scopes: reply.Scope, expiresIn: reply.ExpiresIn,
	}, nil
}
