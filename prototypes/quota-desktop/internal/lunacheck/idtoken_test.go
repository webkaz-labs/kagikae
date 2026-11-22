package lunacheck

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"
)

const fixtureIDHeader = `{"alg":"RS256","kid":"fixture-key"}`

func signedIDFixture(t *testing.T, clientID, nonce, subject string, exp time.Time) (raw string, jwks []byte) {
	t.Helper()
	key, jwks, _ := idSigningFixture(t)
	claims := idClaimsFixture(clientID, nonce, subject, exp.Unix())
	return signIDFixture(t, key, fixtureIDHeader, claims), jwks
}

func idSigningFixture(t *testing.T) (*rsa.PrivateKey, []byte, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	jwk := fmt.Sprintf(`{"kid":"fixture-key","kty":"RSA","use":"sig","alg":"RS256","n":%q,"e":%q}`,
		encode(key.N.Bytes()), encode(big.NewInt(int64(key.E)).Bytes()))
	return key, []byte(`{"keys":[` + jwk + `]}`), jwk
}

func idClaimsFixture(clientID, nonce, subject string, exp int64) string {
	claims, _ := json.Marshal(map[string]any{
		"iss": "https://auth.openai.com", "aud": clientID, "nonce": nonce, "sub": subject, "exp": exp, "iat": exp - 60,
	})
	return string(claims)
}

func signIDFixture(t *testing.T, key *rsa.PrivateKey, header, claims string) string {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	message := encode([]byte(header)) + "." + encode([]byte(claims))
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return message + "." + encode(signature)
}

func TestVerifyIDToken(t *testing.T) {
	now := time.Unix(1700000000, 0)
	const clientID, nonce, subject = "oaiapp_fixture", "fixture-nonce", "fixture-subject"
	claims := idClaimsFixture(clientID, nonce, subject, now.Unix()+60)
	key, jwks, jwk := idSigningFixture(t)
	cases := []struct {
		name   string
		header string
		claims string
		keys   []byte
		valid  bool
	}{
		{"string audience", fixtureIDHeader, claims, jwks, true},
		{"array audience", fixtureIDHeader, strings.Replace(claims, `"oaiapp_fixture"`, `["oaiapp_fixture"]`, 1), jwks, true},
		{"other audience", fixtureIDHeader, idClaimsFixture("oaiapp_other", nonce, subject, now.Unix()+60), jwks, false},
		{"additional audience", fixtureIDHeader, strings.Replace(claims, `"oaiapp_fixture"`, `["oaiapp_fixture","oaiapp_other"]`, 1), jwks, false},
		{"wrong issuer", fixtureIDHeader, strings.Replace(claims, "https://auth.openai.com", "https://example.com", 1), jwks, false},
		{"wrong nonce", fixtureIDHeader, idClaimsFixture(clientID, "other-nonce", subject, now.Unix()+60), jwks, false},
		{"missing expiration", fixtureIDHeader, strings.Replace(claims, `"exp":1700000060,`, "", 1), jwks, false},
		{"expired at current time", fixtureIDHeader, idClaimsFixture(clientID, nonce, subject, now.Unix()), jwks, false},
		{"missing issued-at", fixtureIDHeader, strings.Replace(claims, `"iat":1700000000,`, "", 1), jwks, false},
		{"malformed issued-at", fixtureIDHeader, strings.Replace(claims, `"iat":1700000000`, `"iat":"1700000000"`, 1), jwks, false},
		{"wrong authorized party", fixtureIDHeader, `{"azp":"oaiapp_other",` + claims[1:], jwks, false},
		{"future not-before", fixtureIDHeader, `{"nbf":1700000030,` + claims[1:], jwks, false},
		{"empty subject", fixtureIDHeader, idClaimsFixture(clientID, nonce, "", now.Unix()+60), jwks, false},
		{"unsafe subject", fixtureIDHeader, idClaimsFixture(clientID, nonce, "other\nsubject", now.Unix()+60), jwks, false},
		{"duplicate nonce", fixtureIDHeader, `{"nonce":"other",` + claims[1:], jwks, false},
		{"wrong algorithm", `{"alg":"HS256","kid":"fixture-key"}`, claims, jwks, false},
		{"unsupported critical header", `{"alg":"RS256","kid":"fixture-key","crit":["b64"],"b64":false}`, claims, jwks, false},
		{"unknown key ID with embedded key", `{"alg":"RS256","kid":"unknown","jwk":` + jwk + `}`, claims, jwks, false},
		{"duplicate key ID header", `{"alg":"RS256","kid":"unknown","kid":"fixture-key"}`, claims, jwks, false},
		{"duplicate key ID in issuer set", fixtureIDHeader, claims, []byte(`{"keys":[` + jwk + "," + jwk + `]}`), false},
		{"encryption key", fixtureIDHeader, claims, []byte(strings.Replace(string(jwks), `"sig"`, `"enc"`, 1)), false},
		{"invalid exponent", fixtureIDHeader, claims, []byte(strings.Replace(string(jwks), `"e":"AQAB"`, `"e":"AQ"`, 1)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := signIDFixture(t, key, tc.header, tc.claims)
			identity, err := verifyIDToken(raw, tc.keys, clientID, nonce, now)
			if tc.valid {
				if err != nil || identity.subject != subject {
					t.Fatal("expected verified subject", err)
				}
				return
			}
			if err != errIdentityUnverified || identity != (verifiedIdentity{}) {
				t.Fatal("expected only redacted verification failure")
			}
		})
	}

	t.Run("changed signed payload", func(t *testing.T) {
		raw := signIDFixture(t, key, fixtureIDHeader, claims)
		parts := strings.Split(raw, ".")
		parts[1] = base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(claims, subject, "different-subject", 1)))
		identity, err := verifyIDToken(strings.Join(parts, "."), jwks, clientID, nonce, now)
		if err != errIdentityUnverified || identity != (verifiedIdentity{}) {
			t.Fatal("expected only redacted verification failure")
		}
	})
}
