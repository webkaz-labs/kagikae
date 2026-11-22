package lunacheck

import (
	"context"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

const registrationKeysURL = "https://" + registrationAuthorizationHost + "/.well-known/jwks.json"

// verifiedRegistration binds a signed subject to an issued client ID. No
// account selection or persistence occurs while completing the registration.
type verifiedRegistration struct {
	clientID, subject                                 string
	accessToken, idToken, refreshToken, grantedScopes string
	accessExpiresAt                                   time.Time
}

func (verifiedRegistration) String() string     { return "Luna verified registration (redacted)" }
func (r verifiedRegistration) GoString() string { return r.String() }

func (r verifiedRegistration) planUsable(now time.Time) bool {
	grants := strings.Split(r.grantedScopes, " ")
	return r.clientID != "" && r.subject != "" && r.accessToken != "" && now.Before(r.accessExpiresAt) &&
		slices.Contains(grants, scope) && !slices.ContainsFunc(grants, func(grant string) bool {
		return !validOpaqueValue(grant) || strings.ContainsAny(grant, "\"\\")
	})
}

func completeRegistration(ctx context.Context, code RegistrationCode, transport http.RoundTripper, clock func() time.Time) (verifiedRegistration, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tokens, err := exchangeRegistrationCode(ctx, code, transport)
	if err != nil {
		return verifiedRegistration{}, err
	}
	if tokens.expiresIn > int64(math.MaxInt64/time.Second) {
		return verifiedRegistration{}, errIdentityUnverified
	}
	receivedAt := clock()
	keys, err := registrationKeys(ctx, transport)
	if err != nil {
		return verifiedRegistration{}, err
	}
	identity, err := verifyIDToken(tokens.idToken, keys, code.clientID, code.nonce, clock())
	if err != nil || ctx.Err() != nil {
		return verifiedRegistration{}, errIdentityUnverified
	}
	return verifiedRegistration{
		clientID: code.clientID, subject: identity.subject, accessToken: tokens.accessToken,
		idToken: tokens.idToken, refreshToken: tokens.refreshToken, grantedScopes: tokens.scopes,
		accessExpiresAt: receivedAt.Add(time.Duration(tokens.expiresIn) * time.Second),
	}, nil
}

func registrationKeys(ctx context.Context, transport http.RoundTripper) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, registrationKeysURL, nil)
	if err != nil {
		return nil, errIdentityUnverified
	}
	request.Header.Set("Accept", "application/json")
	response, err := noRedirectClient(transport).Do(request)
	if err != nil {
		return nil, errIdentityUnverified
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errIdentityUnverified
	}
	keys, err := io.ReadAll(io.LimitReader(response.Body, maxIssuerJWKSBytes+1))
	if err != nil || len(keys) > maxIssuerJWKSBytes || ctx.Err() != nil {
		return nil, errIdentityUnverified
	}
	return keys, nil
}
