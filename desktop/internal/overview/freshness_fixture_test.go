package overview

import "time"

// The CLI's freshness thresholds (docs/CLI.md § Quota freshness deadlines).
// Fixtures that stand in for CLI output use them to publish its deadlines.
const (
	readingFreshness      = 10 * time.Minute
	quotaDisplayFreshness = time.Hour
)

// Decoded fixtures without deadlines stand in for a CLI that publishes them.
func init() {
	testFixtureDeadlines = func(r *Reading) {
		if r.FreshUntil.IsZero() && r.DisplayFreshUntil.IsZero() {
			withCLIDeadlines(r, time.Time{})
		}
	}
}

// withCLIDeadlines sets the deadlines the CLI would publish at outputAt for the
// reading and its statusline fallback, from the times they now carry. A zero
// outputAt skips the CLI's omission of times after its output.
func withCLIDeadlines(r *Reading, outputAt time.Time) *Reading {
	if r == nil {
		return nil
	}
	r.FreshUntil, r.DisplayFreshUntil = time.Time{}, time.Time{}
	basis := r.ObservedAt
	short := r.Source == "app_server" || r.PreviousVerified
	if o := r.Observation; o != nil {
		if !o.RecordedAt.IsZero() {
			basis = o.RecordedAt.Time
		}
		short = short || !o.AppServerReceivedAt.IsZero()
	}
	if !basis.IsZero() && (outputAt.IsZero() || !basis.After(outputAt)) {
		display := quotaDisplayFreshness
		if short {
			display = readingFreshness
		}
		r.FreshUntil, r.DisplayFreshUntil = basis.Add(readingFreshness), basis.Add(display)
	}
	if f := r.StatuslineFallback; f != nil {
		f.FreshUntil, f.DisplayFreshUntil = time.Time{}, time.Time{}
	}
	if f := r.StatuslineFallback; f != nil && !f.ObservedAt.IsZero() && (outputAt.IsZero() || !f.ObservedAt.After(outputAt)) {
		f.FreshUntil, f.DisplayFreshUntil = f.ObservedAt.Add(readingFreshness), f.ObservedAt.Add(quotaDisplayFreshness)
	}
	return r
}

// withAccountDeadlines publishes the CLI's deadlines on every row's reading.
func withAccountDeadlines(rows []Account, outputAt time.Time) []Account {
	for i := range rows {
		withCLIDeadlines(rows[i].Usage, outputAt)
	}
	return rows
}
