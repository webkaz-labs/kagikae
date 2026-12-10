package cmd

import (
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// quotaDisplayFreshness is how long a window with a future recorded reset stays
// current for a reading other than a Codex App Server or verified previous
// reading (docs/CLI.md § Quota freshness deadlines).
const quotaDisplayFreshness = time.Hour

// withFreshness adds the freshness deadlines to the emitted reading when the
// consumer opts in. It reads the fields as they will be printed, so the
// deadlines describe exactly the times a consumer receives.
func (u *usageJSON) withFreshness(now time.Time) *usageJSON {
	if u == nil || os.Getenv(constants.QuotaFreshnessEnv) != "1" {
		return u
	}
	usage := *u
	basis := parseJSONTime(usage.ObservedAt)
	short := usage.Source == constants.UsageSourceAppServer || usage.PreviousVerified
	if o := usage.Observation; o != nil {
		if recorded := parseJSONTime(o.RecordedAt); !recorded.IsZero() {
			basis = recorded
		}
		short = short || o.AppServerReceivedAt != ""
	}
	usage.FreshUntil, usage.DisplayFreshUntil = freshnessDeadlines(basis, now, short)
	if f := usage.StatuslineFallback; f != nil {
		fallback := *f
		fallback.FreshUntil, fallback.DisplayFreshUntil = freshnessDeadlines(f.ObservedAt, now, false)
		usage.StatuslineFallback = &fallback
	}
	return &usage
}

// freshnessDeadlines returns the recheck and display deadlines for a reading
// whose freshness time is basis. An unknown or future basis has neither.
func freshnessDeadlines(basis, now time.Time, short bool) (fresh, display string) {
	if basis.IsZero() || basis.After(now) {
		return "", ""
	}
	displayFor := quotaDisplayFreshness
	if short {
		displayFor = usageReadingTTL
	}
	return basis.Add(usageReadingTTL).UTC().Format(time.RFC3339Nano), basis.Add(displayFor).UTC().Format(time.RFC3339Nano)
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
