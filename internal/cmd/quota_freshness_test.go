package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestUsageFreshnessDeadlines(t *testing.T) {
	now := time.Date(2026, 6, 11, 2, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	text := func(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
	observed := at(-30 * time.Minute)
	recorded := at(-40*time.Minute + 123*time.Nanosecond)
	for _, tc := range []struct {
		name           string
		usage          usageJSON
		fresh, display string
	}{
		{
			"observed time",
			usageJSON{Source: constants.UsageSourceCache, ObservedAt: observed.Format(time.RFC3339)},
			text(observed.Add(10 * time.Minute)), text(observed.Add(time.Hour)),
		},
		{
			"recorded time first",
			usageJSON{
				Source: constants.UsageSourceLocal, ObservedAt: observed.Format(time.RFC3339),
				Observation: &usageObservation{RecordedAt: text(recorded)},
			},
			text(recorded.Add(10 * time.Minute)), text(recorded.Add(time.Hour)),
		},
		{
			"app server",
			usageJSON{Source: constants.UsageSourceAppServer, ObservedAt: observed.Format(time.RFC3339)},
			text(observed.Add(10 * time.Minute)), text(observed.Add(10 * time.Minute)),
		},
		{
			"previous verified",
			usageJSON{Source: constants.UsageSourceCache, PreviousVerified: true, ObservedAt: observed.Format(time.RFC3339)},
			text(observed.Add(10 * time.Minute)), text(observed.Add(10 * time.Minute)),
		},
		{
			"app server receipt",
			usageJSON{
				Source: constants.UsageSourceCache, ObservedAt: observed.Format(time.RFC3339),
				Observation: &usageObservation{AppServerReceivedAt: text(observed)},
			},
			text(observed.Add(10 * time.Minute)), text(observed.Add(10 * time.Minute)),
		},
		{"unknown time", usageJSON{Source: constants.UsageSourceLocal}, "", ""},
		{"malformed time", usageJSON{Source: constants.UsageSourceLocal, ObservedAt: "yesterday"}, "", ""},
		{"future time", usageJSON{Source: constants.UsageSourceCache, ObservedAt: at(time.Minute).Format(time.RFC3339)}, "", ""},
		{
			"output time",
			usageJSON{Source: constants.UsageSourceCache, ObservedAt: now.Format(time.RFC3339)},
			text(now.Add(10 * time.Minute)), text(now.Add(time.Hour)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(constants.QuotaFreshnessEnv, "1")
			got := tc.usage.withFreshness(now)
			if got.FreshUntil != tc.fresh || got.DisplayFreshUntil != tc.display {
				t.Fatalf("deadlines %q %q, want %q %q", got.FreshUntil, got.DisplayFreshUntil, tc.fresh, tc.display)
			}
		})
	}

	t.Run("statusline fallback", func(t *testing.T) {
		t.Setenv(constants.QuotaFreshnessEnv, "1")
		fallbackAt := at(-5 * time.Minute)
		fallback := &statuslineFallback{Window: usagelimit.Window{ID: "five_hour"}, ObservedAt: fallbackAt}
		usage := usageJSON{Source: constants.UsageSourceAppServer, ObservedAt: observed.Format(time.RFC3339), StatuslineFallback: fallback}
		got := usage.withFreshness(now)
		f := got.StatuslineFallback
		if f.FreshUntil != text(fallbackAt.Add(10*time.Minute)) || f.DisplayFreshUntil != text(fallbackAt.Add(time.Hour)) {
			t.Fatalf("fallback deadlines %q %q", f.FreshUntil, f.DisplayFreshUntil)
		}
		if fallback.FreshUntil != "" {
			t.Fatal("the deadlines changed the shared fallback")
		}
		late := usageJSON{Source: constants.UsageSourceCache, StatuslineFallback: &statuslineFallback{ObservedAt: at(time.Second)}}
		if f := late.withFreshness(now).StatuslineFallback; f.FreshUntil != "" || f.DisplayFreshUntil != "" {
			t.Fatalf("a future fallback has deadlines: %+v", f)
		}
	})

	t.Run("not requested", func(t *testing.T) {
		t.Setenv(constants.QuotaFreshnessEnv, "")
		usage := &usageJSON{
			Source: constants.UsageSourceCache, ObservedAt: observed.Format(time.RFC3339), Windows: []usagelimit.Window{},
			StatuslineFallback: &statuslineFallback{ObservedAt: observed},
		}
		before, _ := json.Marshal(usage)
		after, _ := json.Marshal(usage.withFreshness(now))
		if string(before) != string(after) || strings.Contains(string(after), "fresh_until") {
			t.Fatalf("output changed without the opt-in: %s", after)
		}
	})
}

// The listing's new deadlines carry only times: no path, home or file content.
func TestListingFreshnessDeadlinesRedaction(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	t.Setenv(constants.QuotaFreshnessEnv, "1")
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":10,"resetsAt":1800000000},"sevenDay":{"usedPercent":20,"resetsAt":1800003600},"note":"`+quotaTokenCanary+`"}`)
	observed := app.Now().Add(-time.Hour)
	if err := os.Chtimes(path, observed, observed); err != nil {
		t.Fatal(err)
	}
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, constants.ToolClaude, app.readState(), true, false)
	if err != nil {
		t.Fatal(err)
	}
	finishAccountQuota(items, app.Now())
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	if len(items) != 1 || items[0].Usage == nil {
		t.Fatalf("listing without a reading: %s", out)
	}
	usage := items[0].Usage
	basis := parseJSONTime(usage.ObservedAt)
	if basis.IsZero() || usage.FreshUntil != basis.Add(usageReadingTTL).UTC().Format(time.RFC3339Nano) ||
		usage.DisplayFreshUntil != basis.Add(quotaDisplayFreshness).UTC().Format(time.RFC3339Nano) {
		t.Fatalf("listing deadlines: %s", out)
	}
	for _, canary := range []string{quotaTokenCanary, app.Env.Home, path, "usage-exact", "source_path"} {
		if strings.Contains(out, canary) {
			t.Fatalf("listing leaked %q: %s", canary, out)
		}
	}
}
