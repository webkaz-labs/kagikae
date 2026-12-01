package codex

import (
	"crypto/sha256"
	"strings"
	"time"
)

// ManagedLoginRefreshSchedule returns the access token deadline and a fingerprint
// for in-memory retry suppression. It requires coherent access-token claims and
// a refresh token. A zero deadline means the payload is unsuitable for scheduling.
func (Codex) ManagedLoginRefreshSchedule(payload []byte) (time.Time, [sha256.Size]byte) {
	login, ok := parseQuotaLogin(payload)
	refresh, valid := readRefreshToken(payload)
	if !ok || !valid || refresh == "" || strings.ContainsFunc(refresh, invalidUsageHeaderRune) {
		return time.Time{}, [sha256.Size]byte{}
	}
	return time.Unix(login.expiry, 0).UTC(), sha256.Sum256([]byte(refresh))
}
