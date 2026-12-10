package cmd

import (
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// withFreshness adds the freshness deadlines to the emitted reading when the
// consumer opts in. The basis time is the printed one, so the deadlines date
// from the times a consumer receives; the deadline class follows the evidence
// (docs/CLI.md § Quota freshness deadlines).
func (u *usageJSON) withFreshness(now time.Time) *usageJSON {
	if u == nil || os.Getenv(constants.QuotaFreshnessEnv) != "1" {
		return u
	}
	usage := *u
	basis := parseJSONTime(usage.ObservedAt)
	if o := usage.Observation; o != nil {
		if recorded := parseJSONTime(o.RecordedAt); !recorded.IsZero() {
			basis = recorded
		}
	}
	usage.FreshUntil, usage.DisplayFreshUntil = freshnessDeadlineText(basis, now, usage.shortFreshness())
	if f := usage.StatuslineFallback; f != nil {
		fallback := *f
		fallback.FreshUntil, fallback.DisplayFreshUntil = freshnessDeadlineText(f.ObservedAt, now, false)
		usage.StatuslineFallback = &fallback
	}
	return &usage
}

// shortFreshness reports whether the reading's display deadline equals its
// recheck deadline: an App Server reading, a verified previous reading or a
// replayed App Server receipt. It reads the evidence, not the fields that other
// opt-ins remove from the output, so the JSON deadlines and the terminal age
// take the same class for any combination of opt-ins.
func (u *usageJSON) shortFreshness() bool {
	return u.Source == constants.UsageSourceAppServer || u.verifiedReplay || u.managedCodexReplay ||
		u.PreviousVerified || u.Observation != nil && u.Observation.AppServerReceivedAt != ""
}

// freshnessDeadlines returns the recheck and display deadlines for a reading
// whose freshness time is basis. An unknown or future basis has neither.
func freshnessDeadlines(basis, now time.Time, short bool) (fresh, display time.Time) {
	if basis.IsZero() || basis.After(now) {
		return time.Time{}, time.Time{}
	}
	displayFor := quotaDisplayFreshness
	if short {
		displayFor = usageReadingTTL
	}
	return basis.Add(usageReadingTTL), basis.Add(displayFor)
}

func freshnessDeadlineText(basis, now time.Time, short bool) (fresh, display string) {
	freshAt, displayAt := freshnessDeadlines(basis, now, short)
	if freshAt.IsZero() {
		return "", ""
	}
	return freshAt.UTC().Format(time.RFC3339Nano), displayAt.UTC().Format(time.RFC3339Nano)
}

// previousReading reports whether a window observed at basis is shown as a
// previous reading at now under the freshness deadlines: a window with a
// future reset from its display deadline, any other from its recheck deadline.
// An unknown or future basis is previous.
func previousReading(window usagelimit.Window, basis, now time.Time, short bool) bool {
	fresh, display := freshnessDeadlines(basis, now, short)
	if fresh.IsZero() {
		return true
	}
	if window.ResetsAt.After(now) {
		return !now.Before(display)
	}
	return !now.Before(fresh)
}

func parseJSONTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return at
}
