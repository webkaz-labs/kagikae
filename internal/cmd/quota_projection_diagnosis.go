package cmd

import (
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// carryScheduledDiagnosis lets a stdin refresh projection keep the quota
// diagnosis of the last complete scheduled snapshot (docs/CLI.md § kae quota
// Semantics). A request-free projection cannot repeat the saved-credential read
// or the file-login verification that produced the diagnosis, so a row whose
// reading, registration, selection and saved login are unchanged keeps the
// scheduled row's reason, state and snapshot time while that snapshot is
// under ten minutes old. The watch is the only reconciler of these
// snapshots; consumers do not compare them.
func carryScheduledDiagnosis(scheduled quotaSnapshot, report *quotaSnapshot) {
	if scheduled.Phase != constants.QuotaPhaseComplete || scheduled.SelectionState != constants.QuotaSelectionKnown ||
		report.SelectionState != constants.QuotaSelectionKnown {
		return
	}
	now := report.ObservedAt
	for i := range report.Accounts {
		row := &report.Accounts[i]
		j := slices.IndexFunc(scheduled.Accounts, func(old quotaAccount) bool {
			return old.Tool == row.Tool && old.Account == row.Account
		})
		if j < 0 {
			continue
		}
		old := scheduled.Accounts[j]
		at := quotaRowSnapshotAt(old, scheduled)
		if at.IsZero() || now.Before(at) || now.Sub(at) >= usageReadingTTL ||
			old.State == constants.QuotaCredentialChanged || old.State == constants.ForecastClockReversed ||
			old.QuotaGeneration == "" || old.QuotaGeneration != row.QuotaGeneration ||
			!old.SharedConfigLoginAt.Equal(row.SharedConfigLoginAt) || !sameActive(old.Active, row.Active) ||
			old.LiveFileStatus != constants.QuotaLiveFileUnverified && old.UnavailableReason != constants.QuotaSavedCredentialUnreadable ||
			row.LiveFileStatus != "" || row.UnavailableReason != "" || row.RequestAuthentication != "" ||
			quotaRowSnapshotAt(*row, *report).Before(at) ||
			row.State != "" && row.State != constants.QuotaUnavailable && row.State != constants.QuotaCacheReplay ||
			!sameToolSelection(scheduled, *report, row.Tool) || !equivalentUsageReading(old.Usage, row.Usage) {
			continue
		}
		if old.UnavailableReason == constants.QuotaSavedCredentialUnreadable && row.Credential == "" && row.ReloginBy == "" && old.Credential != "" {
			row.Credential, row.ReloginBy = old.Credential, old.ReloginBy
		}
		if old.Credential != row.Credential || old.ReloginBy != row.ReloginBy {
			continue
		}
		row.LiveFileStatus, row.UnavailableReason, row.State = old.LiveFileStatus, old.UnavailableReason, old.State
		row.SampledSnapshotAt = at.UTC().Format(time.RFC3339Nano)
	}
}

// carriesScheduledDiagnosis reports whether a watch carries the diagnosis.
// Only the JSON normal overview does: human output prints the projection as
// read, and the Codex file trials verify their own login.
func carriesScheduledDiagnosis(mode quotaFlags, format string) bool {
	return mode.includeLocalUsage && !mode.codexLiveFile && mode.codexSharedFile == "" && format == formatJSON
}

// quotaRowSnapshotAt is the complete scheduled snapshot that supplied a row.
func quotaRowSnapshotAt(row quotaAccount, snapshot quotaSnapshot) time.Time {
	if at := parseJSONTime(row.SampledSnapshotAt); !at.IsZero() {
		return at
	}
	return snapshot.ObservedAt
}

func sameActive(left, right *bool) bool {
	return (left == nil) == (right == nil) && (left == nil || *left == *right)
}

// sameToolSelection reports that both snapshots record the same global
// selection for the tool. An unknown selection also needs every row of the
// tool to keep its active state.
func sameToolSelection(left, right quotaSnapshot, tool string) bool {
	find := func(snapshot quotaSnapshot) (globalSelection, bool) {
		if snapshot.GlobalSelection == nil {
			return globalSelection{}, false
		}
		i := slices.IndexFunc(*snapshot.GlobalSelection, func(s globalSelection) bool { return s.Tool == tool })
		if i < 0 {
			return globalSelection{}, false
		}
		return (*snapshot.GlobalSelection)[i], true
	}
	l, lok := find(left)
	r, rok := find(right)
	if !lok || !rok || l != r {
		return false
	}
	return l.Mode != constants.GlobalSelectionUnknown || sameToolActivity(left.Accounts, right.Accounts, tool)
}

func sameToolActivity(left, right []quotaAccount, tool string) bool {
	rows := func(accounts []quotaAccount) map[string]*bool {
		active := map[string]*bool{}
		for _, row := range accounts {
			if row.Tool == tool {
				active[row.Account] = row.Active
			}
		}
		return active
	}
	l, r := rows(left), rows(right)
	if len(l) != len(r) {
		return false
	}
	for account, active := range l {
		other, ok := r[account]
		if !ok || !sameActive(active, other) {
			return false
		}
	}
	return true
}

// equivalentUsageReading reports that two rows carry the same measurement: the
// same source, times, receipts, windows, conflicts and statusline fallback.
func equivalentUsageReading(left, right *usageJSON) bool {
	if left == nil || right == nil {
		return left == right
	}
	var lo, ro usageObservation
	if left.Observation != nil {
		lo = *left.Observation
	}
	if right.Observation != nil {
		ro = *right.Observation
	}
	return left.Source == right.Source && left.ObservedAt == right.ObservedAt && left.PreviousVerified == right.PreviousVerified &&
		lo.RecordedAt == ro.RecordedAt && lo.AppServerReceivedAt == ro.AppServerReceivedAt &&
		lo.ClaudeProviderReceivedAt == ro.ClaudeProviderReceivedAt &&
		equivalentFallback(left.StatuslineFallback, right.StatuslineFallback) &&
		slices.EqualFunc(left.Windows, right.Windows, func(l, r usagelimit.Window) bool {
			return l.ID == r.ID && l.Minutes == r.Minutes && l.UsedPercent == r.UsedPercent && l.ResetsAt.Equal(r.ResetsAt)
		}) &&
		slices.EqualFunc(left.Conflicts, right.Conflicts, func(l, r usagelimit.WindowConflict) bool {
			return l.ID == r.ID && l.ResetsAt.Equal(r.ResetsAt) && (l.LastCallback == nil) == (r.LastCallback == nil) &&
				(l.LastCallback == nil || *l.LastCallback == *r.LastCallback)
		})
}

func equivalentFallback(left, right *statuslineFallback) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.ID == right.ID && left.Minutes == right.Minutes && left.UsedPercent == right.UsedPercent &&
		left.ResetsAt.Equal(right.ResetsAt) && left.ObservedAt.Equal(right.ObservedAt) && left.PriorCallback == right.PriorCallback
}
