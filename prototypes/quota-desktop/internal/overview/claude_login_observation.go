package overview

import "time"

type claudeLoginObservation struct {
	State           string    `json:"state"`
	ObservedAt      time.Time `json:"observed_at,omitempty"`
	LatestExpiresAt time.Time `json:"latest_expires_at,omitempty"`
}

func (o *claudeLoginObservation) checked(tool string, selection, now time.Time) *claudeLoginObservation {
	if o == nil || tool != "claude" {
		return nil
	}
	switch o.State {
	case "dated", "date_not_reported":
		if !selection.IsZero() && !selection.After(now) && !o.ObservedAt.IsZero() && !o.ObservedAt.After(now) && (o.State == "dated") == !o.LatestExpiresAt.IsZero() {
			return o
		}
	case "not_observed", "unverified":
		if o.ObservedAt.IsZero() && o.LatestExpiresAt.IsZero() {
			return o
		}
	}
	return &claudeLoginObservation{State: "unverified"}
}

func (a *App) clearClaudeLoginObservations() {
	for i := range a.Accounts {
		a.Accounts[i].SharedLoginObservation = nil
	}
}

func (a *App) retainClaudeLoginObservations(rows []Account) {
	previous := indexAccounts(a.Accounts)
	for i := range rows {
		row := &rows[i]
		old := previous[row.key()]
		row.SharedLoginObservation = nil
		if row.Tool == "claude" && !row.SharedConfigLoginAt.IsZero() && row.SharedConfigLoginAt.Equal(old.SharedConfigLoginAt) &&
			sameAccountRegistration(*row, old) && row.QuotaState != "credential_changed" && row.QuotaState != "clock_reversed" {
			row.SharedLoginObservation = old.SharedLoginObservation
		}
	}
}

func (a *App) sharedLoginCompact(row Account) string {
	if o := row.SharedLoginObservation; o != nil {
		switch o.State {
		case "dated":
			return a.text("claudeSharedDeadlineCompact") + " " + o.LatestExpiresAt.Local().Format("01/02")
		case "date_not_reported":
			return a.text("claudeDeadlineNotReported")
		}
	}
	return a.sharedLoginUpdatedLabel(row.SharedConfigLoginAt)
}

func (a *App) claudeDeadlineDescription(o *claudeLoginObservation) string {
	if o == nil {
		return a.text("claudeSharedLoginDeadlineUnknown")
	}
	var status string
	switch o.State {
	case "dated":
		status = a.text("claudeSharedDeadline") + " · " + o.LatestExpiresAt.Local().Format(localDateTimeMinutes)
	case "date_not_reported":
		status = a.text("claudeDeadlineNotReported")
	case "not_observed":
		return a.text("claudeDeadlineNotObserved")
	default:
		return a.text("claudeDeadlineUnverified")
	}
	return status + " · " + a.text("claudeDeadlineObserved") + " · " + o.ObservedAt.Local().Format(localDateTimeMinutes)
}
