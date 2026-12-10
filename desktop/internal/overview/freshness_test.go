package overview

import (
	"fmt"
	"testing"
	"time"
)

// Native takes reading freshness from the CLI alone: a decoded reading without
// deadlines is due, in the watch and in a listing.
func TestDecodedReadingWithoutDeadlinesIsStale(t *testing.T) {
	account := fmt.Sprintf(quotaRecordAccount, "claude", "unavailable", "local", "2026-11-17T00:00:00Z", `{"delivery":"local_file","time_basis":"unknown"}`)
	now := mustQuotaTestTime(t, "2026-11-17T00:00:01Z")
	for _, tc := range []struct {
		name  string
		wrap  func([]byte) []byte
		stale bool
	}{
		{"without deadlines", func(raw []byte) []byte { return raw }, true},
		{"with deadlines", func(raw []byte) []byte { return cliJSON(t, raw) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			watch, err := decodeQuota(tc.wrap(quotaRecordSnapshot(account)))
			if err != nil {
				t.Fatal(err)
			}
			listing, err := decode(tc.wrap([]byte(`{"schema_version":1,"accounts":[` + account + `]}`)))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(watch)
			for _, row := range []Account{a.Accounts[0], listing[0]} {
				if stale(row, now) != tc.stale || row.Usage.freshAt(now) == tc.stale {
					t.Fatalf("stale=%t, want %t: %+v", stale(row, now), tc.stale, row.Usage)
				}
			}
		})
	}
}

// A clock that went back behind the emitted observation time makes the reading
// and its statusline fallback stale, whatever their deadlines say.
func TestClockReversalMakesReadingStale(t *testing.T) {
	observed := testNow
	reading := withCLIDeadlines(&Reading{
		Source: "local", ObservedAt: observed, Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
		Windows:            []Window{{ID: "five_hour", Minutes: 300, Used: 40, ResetsAt: observed.Add(time.Hour)}},
		StatuslineFallback: &statuslineFallback{ObservedAt: observed, Window: Window{ID: "seven_day", Minutes: 10080, Used: 20, ResetsAt: observed.Add(24 * time.Hour)}},
	}, observed)
	row := Account{Tool: "claude", Name: "main", Usage: reading}
	a := testApp()
	for _, tc := range []struct {
		name  string
		now   time.Time
		stale bool
	}{
		{"at the observation", observed, false},
		{"clock went back", observed.Add(-time.Second), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := reading.StatuslineFallback
			if a.readingStale(row, tc.now) != tc.stale || a.displayWindowStale(row, reading.Windows[0], tc.now) != tc.stale ||
				a.needsReadingRefresh(row, tc.now) != tc.stale || f.freshAt(tc.now) == tc.stale || f.displayFreshAt(tc.now) == tc.stale {
				t.Fatalf("clock reversal: want stale=%t", tc.stale)
			}
		})
	}
}
