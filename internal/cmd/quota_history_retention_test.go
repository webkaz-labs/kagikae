package cmd

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaHistoryKeepsPreviousWeeklyObservationsOutOfOrdinaryHistory(t *testing.T) {
	now := time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	generation := accountGeneration(now.Add(-20 * day))
	weekly := func(ago, resetAgo time.Duration, marker string) quotaHistorySample {
		return quotaHistorySample{
			Tool: constants.ToolCodex, Account: "main", AccountGeneration: marker,
			Sample: usagelimit.Sample{
				At: now.Add(-ago),
				Window: usagelimit.Window{
					ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 20, ResetsAt: now.Add(-resetAgo),
				},
			},
		}
	}
	recent := weekly(2*day, -day, generation)
	previous := weekly(10*day, 5*day, generation)
	unknown := weekly(10*day, 5*day, "")
	unknownReset := weekly(10*day, 5*day, generation)
	unknownReset.Window.ResetsAt = time.Time{}
	elapsed := weekly(14*day, 7*day, generation)
	future := weekly(-time.Hour, -day, generation)
	short := weekly(10*day, 10*day-time.Hour, generation)
	short.Window.ID, short.Window.Minutes = constants.UsageWindowFiveHour, 300

	path := filepath.Join(t.TempDir(), "quota", "history.json")
	h := quotaHistory{
		SchemaVersion: constants.SchemaVersion,
		Samples:       []quotaHistorySample{elapsed, short, unknown, unknownReset, previous, recent, future},
	}
	if err := writeQuotaHistory(path, &h, now); err != nil {
		t.Fatal(err)
	}
	stored, err := loadQuotaHistory(path)
	if err != nil || !slices.Equal(stored.Samples, []quotaHistorySample{previous, recent}) {
		t.Fatalf("comparison storage: %+v, err=%v", stored.Samples, err)
	}
	ordinary, err := readQuotaHistory(path, now)
	if err != nil || !slices.Equal(ordinary.Samples, []quotaHistorySample{recent}) {
		t.Fatalf("ordinary history: %+v, err=%v", ordinary.Samples, err)
	}
	t.Run("previous comparison alone does not seed the collector", func(t *testing.T) {
		for _, source := range []constants.QuotaHistoryCodexSource{"", constants.QuotaHistoryCodexAppServer} {
			older, current, reversed := previous, recent, future
			older.Account, reversed.Account = "side", "alt"
			older.CodexSource, current.CodexSource, reversed.CodexSource = source, source, source
			collector := newQuotaCollectorWithHistory(&App{Now: func() time.Time { return now }}, []quotaHistorySample{older, current, reversed})
			seed := collector.canSeed
			if source != "" {
				seed = collector.appServerSeed
			}
			if seed[toolAccount{constants.ToolCodex, "side"}] ||
				!seed[toolAccount{constants.ToolCodex, "main"}] ||
				!seed[toolAccount{constants.ToolCodex, "alt"}] {
				t.Fatalf("unexpected restored-history eligibility for source %q: %v", source, seed)
			}
		}
	})
	t.Run("comparison cannot crowd out current observations", func(t *testing.T) {
		point, err := json.Marshal(previous)
		if err != nil {
			t.Fatal(err)
		}
		h.Samples = append(slices.Repeat([]quotaHistorySample{previous}, 1+quotaHistoryByteLimit/len(point)), recent)
		if err := writeQuotaHistory(path, &h, now); err != nil {
			t.Fatal(err)
		}
		stored, err := loadQuotaHistory(path)
		if err != nil || !slices.Equal(stored.Samples, []quotaHistorySample{recent}) {
			t.Fatalf("optional comparison crowded out ordinary history: count=%d, err=%v", len(stored.Samples), err)
		}
	})
}
