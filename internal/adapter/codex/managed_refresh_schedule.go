package codex

import (
	"strings"
	"time"
)

// ManagedLoginRefreshDeadline returns the access token deadline for a coherent
// login with a refresh token, or zero if the login is unsuitable for scheduling.
func (Codex) ManagedLoginRefreshDeadline(payload []byte) time.Time {
	login, ok := parseQuotaLogin(payload)
	refresh, valid := readRefreshToken(payload)
	if !ok || !valid || refresh == "" || strings.ContainsFunc(refresh, invalidUsageHeaderRune) {
		return time.Time{}
	}
	return time.Unix(login.expiry, 0).UTC()
}
