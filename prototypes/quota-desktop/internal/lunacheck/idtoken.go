package lunacheck

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
)

const (
	registrationIssuer = "https://" + registrationAuthorizationHost
	maxIDTokenBytes    = 64 << 10
	maxIssuerJWKSBytes = 128 << 10
	maxIssuerKeys      = 64
)

var errIdentityUnverified = errors.New("ChatGPT registration identity could not be verified")

type verifiedIdentity struct {
	subject string
}

func (verifiedIdentity) String() string     { return "[verified registration identity]" }
func (i verifiedIdentity) GoString() string { return i.String() }

// verifyIDToken accepts keys from the fixed issuer endpoint supplied by the
// caller. Signing keys advertised by the token itself have no authority here.
func verifyIDToken(raw string, jwks []byte, clientID, nonce string, now time.Time) (verifiedIdentity, error) {
	if len(raw) > maxIDTokenBytes || clientID == "" || nonce == "" {
		return verifiedIdentity{}, errIdentityUnverified
	}
	headerPart, rest, ok := strings.Cut(raw, ".")
	payloadPart, signaturePart, hasSignature := strings.Cut(rest, ".")
	if !ok || !hasSignature {
		return verifiedIdentity{}, errIdentityUnverified
	}
	headerJSON, err := decodeIDBase64(headerPart)
	if err != nil {
		return verifiedIdentity{}, errIdentityUnverified
	}
	var header struct {
		Algorithm string         `json:"alg"`
		KeyID     string         `json:"kid"`
		Critical  jsontext.Value `json:"crit"`
		Base64    jsontext.Value `json:"b64"`
	}
	if json.Unmarshal(headerJSON, &header) != nil || header.Algorithm != "RS256" ||
		!registrationValue(header.KeyID) || header.Critical != nil || header.Base64 != nil {
		return verifiedIdentity{}, errIdentityUnverified
	}
	key := issuerSigningKey(jwks, header.KeyID)
	signature, err := decodeIDBase64(signaturePart)
	if key == nil || err != nil {
		return verifiedIdentity{}, errIdentityUnverified
	}
	digest := sha256.Sum256([]byte(raw[:len(raw)-len(signaturePart)-1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return verifiedIdentity{}, errIdentityUnverified
	}
	payload, err := decodeIDBase64(payloadPart)
	if err != nil {
		return verifiedIdentity{}, errIdentityUnverified
	}
	var claims struct {
		Issuer    string         `json:"iss"`
		Audience  jsontext.Value `json:"aud"`
		Party     string         `json:"azp"`
		Nonce     string         `json:"nonce"`
		Expires   int64          `json:"exp"`
		Issued    int64          `json:"iat"`
		NotBefore *int64         `json:"nbf"`
		Subject   string         `json:"sub"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Issuer != registrationIssuer ||
		!idAudienceMatches(claims.Audience, clientID) || (claims.Party != "" && claims.Party != clientID) ||
		claims.Nonce != nonce || claims.Expires <= 0 || claims.Expires <= now.Unix() ||
		claims.Issued <= 0 || claims.Issued > claims.Expires ||
		(claims.NotBefore != nil && *claims.NotBefore > now.Unix()) ||
		!validRegistrationSubject(claims.Subject) {
		return verifiedIdentity{}, errIdentityUnverified
	}
	return verifiedIdentity{subject: claims.Subject}, nil
}

func validRegistrationSubject(subject string) bool {
	return len(subject) <= 255 && validOpaqueValue(subject)
}

func idAudienceMatches(raw jsontext.Value, clientID string) bool {
	var audience string
	if json.Unmarshal(raw, &audience) == nil {
		return audience == clientID
	}
	var audiences []string
	return json.Unmarshal(raw, &audiences) == nil && len(audiences) == 1 && audiences[0] == clientID
}

func issuerSigningKey(jwks []byte, keyID string) *rsa.PublicKey {
	if len(jwks) > maxIssuerJWKSBytes {
		return nil
	}
	var set struct {
		Keys []struct {
			ID         string   `json:"kid"`
			Type       string   `json:"kty"`
			Algorithm  string   `json:"alg"`
			Use        string   `json:"use"`
			Operations []string `json:"key_ops"`
			Modulus    string   `json:"n"`
			Exponent   string   `json:"e"`
		} `json:"keys"`
	}
	if json.Unmarshal(jwks, &set) != nil || len(set.Keys) > maxIssuerKeys {
		return nil
	}
	var key *rsa.PublicKey
	for _, candidate := range set.Keys {
		if candidate.ID != keyID {
			continue
		}
		if key != nil || candidate.Type != "RSA" ||
			(candidate.Algorithm != "" && candidate.Algorithm != "RS256") ||
			(candidate.Use != "" && candidate.Use != "sig") ||
			(candidate.Operations != nil && !slices.Contains(candidate.Operations, "verify")) {
			return nil
		}
		modulus, errN := decodeIDBase64(candidate.Modulus)
		exponent, errE := decodeIDBase64(candidate.Exponent)
		if errN != nil || len(modulus) < 256 || len(modulus) > 1024 || modulus[0] == 0 ||
			errE != nil || len(exponent) == 0 || len(exponent) > 4 || exponent[0] == 0 {
			return nil
		}
		n := new(big.Int).SetBytes(modulus)
		e := new(big.Int).SetBytes(exponent).Uint64()
		if n.BitLen() < 2048 || n.Bit(0) == 0 || e < 3 || e > 1<<31-1 || e%2 == 0 {
			return nil
		}
		key = &rsa.PublicKey{N: n, E: int(e)}
	}
	return key
}

func decodeIDBase64(encoded string) ([]byte, error) {
	if strings.ContainsAny(encoded, "\r\n") {
		return nil, errIdentityUnverified
	}
	return base64.RawURLEncoding.Strict().DecodeString(encoded)
}
