package overview

import "time"

const (
	claudeLoginClockReversed = "clock_reversed"
	// claudeLoginRejectedState: the provider rejected the selected shared
	// login, and the CLI saw that it has not changed since.
	claudeLoginRejectedState = "rejected"
)

type claudeLoginObservation struct {
	withdrawn       bool
	CheckStartedAt  time.Time `json:"check_started_at"`
	CheckedAt       time.Time `json:"checked_at"`
	State           string    `json:"state"`
	Reason          string    `json:"reason,omitempty"`
	ObservedAt      time.Time `json:"observed_at,omitempty"`
	LatestExpiresAt time.Time `json:"latest_expires_at,omitempty"`
}

func (o *claudeLoginObservation) reportedClockRollback() bool {
	return o != nil && o.State == "unverified" && o.Reason == claudeLoginClockReversed &&
		o.CheckStartedAt.IsZero() && o.CheckedAt.IsZero() && o.ObservedAt.IsZero() && o.LatestExpiresAt.IsZero()
}

func (o *claudeLoginObservation) checked(tool string, selection, now time.Time) *claudeLoginObservation {
	if o == nil || tool != "claude" {
		return nil
	}
	if o.reportedClockRollback() {
		return o
	}
	if o.CheckStartedAt.IsZero() || o.CheckedAt.Before(o.CheckStartedAt) || o.CheckedAt.After(now) {
		return &claudeLoginObservation{State: "unverified"}
	}
	switch o.State {
	case "dated", "date_not_reported":
		if !selection.IsZero() && !selection.After(o.CheckedAt) && !o.ObservedAt.IsZero() && !o.ObservedAt.After(o.CheckedAt) && (o.State == "dated") == !o.LatestExpiresAt.IsZero() {
			return o
		}
	case "not_observed", "unverified", claudeLoginRejectedState:
		if o.ObservedAt.IsZero() && o.LatestExpiresAt.IsZero() {
			return o
		}
	}
	return &claudeLoginObservation{State: "unverified"}
}

func unverifiedClaudeLogin(start, end time.Time) *claudeLoginObservation {
	return &claudeLoginObservation{State: "unverified", CheckStartedAt: start, CheckedAt: end, withdrawn: true}
}

func (row Account) hasClaudeLoginBinding() bool {
	return row.Tool == "claude" && (!row.QuotaGeneration.IsZero() || !row.SharedConfigLoginAt.IsZero() || row.SharedLoginObservation != nil)
}

func (a *App) withdrawClaudeLoginObservations(rows []Account) {
	cutoff := a.claudeLoginWithdrawnAt
	for _, at := range []time.Time{a.Now(), a.accountObservedAt} {
		if at.After(cutoff) {
			cutoff = at
		}
	}
	for _, row := range a.Accounts {
		if prior := row.SharedLoginObservation; prior != nil && prior.CheckedAt.After(cutoff) {
			cutoff = prior.CheckedAt
		}
	}
	a.claudeLoginWithdrawnAt = cutoff
	for i := range rows {
		row := &rows[i]
		if row.hasClaudeLoginBinding() {
			row.SharedLoginObservation = unverifiedClaudeLogin(cutoff, cutoff)
		}
	}
}

// Scheduled and cached reads can overlap across processes. A conflicting
// status can establish a date only when its check began after the prior check.
func mergeClaudeLoginChecks(old, next *claudeLoginObservation, now time.Time) *claudeLoginObservation {
	if next.reportedClockRollback() {
		return &claudeLoginObservation{State: "unverified", Reason: next.Reason, CheckStartedAt: now, CheckedAt: now}
	}
	if next == nil || next.CheckedAt.IsZero() || old != nil && old.CheckedAt.IsZero() {
		return unverifiedClaudeLogin(now, now)
	}
	if old == nil {
		return next
	}
	if old.CheckedAt.Before(next.CheckStartedAt) {
		return next
	}
	if next.CheckedAt.Before(old.CheckStartedAt) {
		return old
	}
	if old.State == next.State && old.ObservedAt.Equal(next.ObservedAt) && old.LatestExpiresAt.Equal(next.LatestExpiresAt) {
		if old.CheckedAt.After(next.CheckedAt) {
			return old
		}
		return next
	}
	start, end := old.CheckStartedAt, old.CheckedAt
	if next.CheckStartedAt.Before(start) {
		start = next.CheckStartedAt
	}
	if next.CheckedAt.After(end) {
		end = next.CheckedAt
	}
	return unverifiedClaudeLogin(start, end)
}

func (a *App) reconcileClaudeLoginObservations(rows []Account, checked bool) {
	previous := indexAccounts(a.Accounts)
	now := a.Now()
	for i := range rows {
		row := &rows[i]
		next := row.SharedLoginObservation.checked(row.Tool, row.SharedConfigLoginAt, now)
		row.SharedLoginObservation = nil
		if row.Tool != "claude" {
			continue
		}
		if next != nil && !next.CheckStartedAt.IsZero() && !next.CheckStartedAt.After(a.claudeLoginWithdrawnAt) {
			next = unverifiedClaudeLogin(a.claudeLoginWithdrawnAt, a.claudeLoginWithdrawnAt)
		}
		if row.QuotaState == "credential_changed" || row.QuotaState == claudeLoginClockReversed {
			if row.QuotaState != claudeLoginClockReversed || !next.reportedClockRollback() {
				next = nil
			}
			row.SharedLoginObservation = mergeClaudeLoginChecks(nil, next, now)
			continue
		}
		old := previous[row.key()]
		prior := old.SharedLoginObservation.checked(row.Tool, old.SharedConfigLoginAt, now)
		sameRegistration := sameAccountRegistration(*row, old)
		if prior != nil && (!sameRegistration || !row.SharedConfigLoginAt.Equal(old.SharedConfigLoginAt)) {
			if !checked {
				row.SharedLoginObservation = unverifiedClaudeLogin(now, now)
				continue
			}
			if sameRegistration && next != nil && !next.CheckedAt.IsZero() && next.CheckedAt.Before(prior.CheckStartedAt) {
				row.SharedConfigLoginAt, row.SharedLoginObservation = old.SharedConfigLoginAt, prior
				row.ReloginWarningStore = ""
				if row.GlobalMode == old.GlobalMode && row.IsolatedAccount == old.IsolatedAccount {
					row.ReloginWarningStore = old.ReloginWarningStore
				}
				continue
			}
			// Only the previous interval can be carried to a different binding.
			prior = unverifiedClaudeLogin(prior.CheckStartedAt, prior.CheckedAt)
		}
		if checked && (prior != nil || next != nil || row.hasClaudeLoginBinding()) {
			row.SharedLoginObservation = mergeClaudeLoginChecks(prior, next, now)
		} else {
			row.SharedLoginObservation = prior
		}
	}
}

// sharedLoginRejected reports whether the login that decides the row's warning
// is a shared login the provider rejected.
func (a *App) sharedLoginRejected(row Account) bool {
	if !usesClaudeSharedLoginForWarning(row) {
		return false
	}
	o := row.SharedLoginObservation.checked(row.Tool, row.SharedConfigLoginAt, a.Now())
	return o != nil && o.State == claudeLoginRejectedState
}

func (a *App) sharedLoginCompact(row Account) string {
	if o := row.SharedLoginObservation.checked(row.Tool, row.SharedConfigLoginAt, a.Now()); o != nil {
		switch o.State {
		case "dated":
			return a.text("claudeSharedDeadlineCompact") + " " + deadlineDay(o.LatestExpiresAt)
		case "date_not_reported":
			return a.text("claudeDeadlineNotReported")
		case claudeLoginRejectedState:
			return a.text("renewalAttention:login_rejected")
		}
	}
	return a.text("claudeSharedExpiryUnverified")
}

func (a *App) claudeDeadlineDescription(o *claudeLoginObservation) string {
	return a.claudeDeadlineText(o, exactForm)
}

func (a *App) claudeDeadlineText(o *claudeLoginObservation, form timeForm) string {
	return a.claudeDeadlineWords(o, form, false)
}

// claudeDeadlineWords is claudeDeadlineText, or, when bare, the value of the
// shared login expiry row without the words its label says.
func (a *App) claudeDeadlineWords(o *claudeLoginObservation, form timeForm, bare bool) string {
	word := func(full, short string) string {
		if bare {
			return a.text(short)
		}
		return a.text(full)
	}
	if o == nil {
		return word("claudeSharedLoginDeadlineUnknown", "factClaudeDeadlineUnknown")
	}
	var status string
	switch o.State {
	case "dated":
		status = a.joinParts(word("claudeSharedDeadline", "factClaudeLatestExpiry"), minuteTime(o.LatestExpiresAt, form))
	case "date_not_reported":
		status = word("claudeDeadlineNotReported", "factClaudeDeadlineNotReported")
	case claudeLoginRejectedState:
		return a.text("renewalAttention:login_rejected")
	case "not_observed":
		return word("claudeDeadlineNotObserved", "factClaudeDeadlineNotObserved")
	case "unverified":
		status = word("claudeDeadlineUnverified", "factClaudeDeadlineUnverified")
		if reason := a.text("claudeDeadlineReason:" + o.Reason); reason != "" {
			status = a.joinParts(status, reason)
		}
		return status
	default:
		return word("claudeDeadlineUnverified", "factClaudeDeadlineUnverified")
	}
	return a.joinParts(status, a.text("claudeDeadlineObserved"), minuteTime(o.ObservedAt, form))
}
