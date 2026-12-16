package codex

import (
	"strings"
	"time"
)

const (
	// codexRenewalLead is how long before access expiry codex itself renews.
	codexRenewalLead = 5 * time.Minute
	// maxManagedRefreshLead and managedRefreshLifetimeShare bound how far ahead
	// of that kae renews: 30 minutes, or a quarter of the token's lifetime when
	// that is shorter. A quarter of a one-hour token is 15 minutes, the
	// maintenance watch's retry interval, and renews it every 45 minutes where
	// codex would every 55.
	maxManagedRefreshLead       = 30 * time.Minute
	managedRefreshLifetimeShare = 4
)

// ManagedLoginRefreshDeadline returns the access token deadline for a coherent
// login with a refresh token, or zero if the login is unsuitable for scheduling.
func (Codex) ManagedLoginRefreshDeadline(payload []byte) time.Time {
	login, ok := managedRefreshLogin(payload)
	if !ok {
		return time.Time{}
	}
	return time.Unix(login.expiry, 0).UTC()
}

// ManagedLoginRefreshStart returns when a scheduled renewal of the login is
// due, ahead of codex's own, or zero if the login is unsuitable for scheduling.
// A token without a usable issue time is due when codex itself would renew it.
func (Codex) ManagedLoginRefreshStart(payload []byte) time.Time {
	login, ok := managedRefreshLogin(payload)
	if !ok {
		return time.Time{}
	}
	lead := int64(codexRenewalLead / time.Second)
	if login.issued > 0 && login.issued < login.expiry {
		share := (login.expiry - login.issued) / managedRefreshLifetimeShare
		lead = max(lead, min(int64(maxManagedRefreshLead/time.Second), share))
	}
	return time.Unix(login.expiry-lead, 0).UTC()
}

func managedRefreshLogin(payload []byte) (quotaLogin, bool) {
	login, ok := parseQuotaLogin(payload)
	refresh, valid := readRefreshToken(payload)
	return login, ok && valid && refresh != "" && !strings.ContainsFunc(refresh, invalidUsageHeaderRune)
}
