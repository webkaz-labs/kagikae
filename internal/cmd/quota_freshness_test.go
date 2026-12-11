package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// The human reading age uses the JSON deadlines' rule (docs/CLI.md
// § Subscription windows in listings).
func TestPreviousReadingFollowsFreshnessDeadlines(t *testing.T) {
	now := time.Date(2026, 6, 11, 2, 0, 0, 0, time.UTC)
	future := usagelimit.Window{ID: constants.UsageWindowSevenDay, ResetsAt: now.Add(48 * time.Hour)}
	unknown := usagelimit.Window{ID: constants.UsageWindowSevenDay}
	elapsed := usagelimit.Window{ID: constants.UsageWindowFiveHour, ResetsAt: now.Add(-time.Minute)}
	for _, tc := range []struct {
		name     string
		window   usagelimit.Window
		age      time.Duration
		short    bool
		previous bool
	}{
		{"future reset under an hour", future, 59 * time.Minute, false, false},
		{"future reset at an hour", future, time.Hour, false, true},
		{"future reset short class", future, 10 * time.Minute, true, true},
		{"unknown reset at ten minutes", unknown, 10 * time.Minute, false, true},
		{"unknown reset under ten minutes", unknown, 9 * time.Minute, false, false},
		{"elapsed reset at ten minutes", elapsed, 10 * time.Minute, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := previousReading(tc.window, now.Add(-tc.age), now, tc.short); got != tc.previous {
				t.Fatalf("previousReading = %v, want %v", got, tc.previous)
			}
		})
	}
	if !previousReading(future, time.Time{}, now, false) || !previousReading(future, now.Add(time.Minute), now, false) {
		t.Fatal("an unknown or future observation must be a previous reading")
	}
}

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
		{
			// KAE_QUOTA_FRESHNESS alone omits previous_verified.
			"verified previous without its field",
			usageJSON{Source: constants.UsageSourceCache, verifiedReplay: true, ObservedAt: observed.Format(time.RFC3339)},
			text(observed.Add(10 * time.Minute)), text(observed.Add(10 * time.Minute)),
		},
		{
			// KAE_QUOTA_FRESHNESS alone drops app_server_received_at.
			"app server receipt without its field",
			usageJSON{Source: constants.UsageSourceCache, managedCodexReplay: true, ObservedAt: observed.Format(time.RFC3339)},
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

// Every output that carries a reading publishes its deadlines: the listings'
// account and shared readings, the watch's shared reading and kae status.
func TestFreshnessDeadlinesOnEveryReadingOutput(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	t.Setenv(constants.QuotaFreshnessEnv, "1")
	app, ctx := seedActiveClaudeMain(t)
	now := app.Now().UTC().Truncate(time.Second)
	app.Now = func() time.Time { return now }
	reset := now.Add(time.Hour).Unix()
	accountAt, sharedAt := now.Add(-2*time.Minute), now.Add(-3*time.Minute)
	for _, record := range []struct {
		path string
		at   time.Time
	}{
		{filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json"), accountAt},
		{filepath.Join(app.Env.Home, ".claude", "usage-exact.json"), sharedAt},
	} {
		writeFile(t, record.path, fmt.Sprintf(`{"fiveHour":{"usedPercent":16,"resetsAt":%d}}`, reset))
		if err := os.Chtimes(record.path, record.at, record.at); err != nil {
			t.Fatal(err)
		}
	}
	type wire struct {
		Accounts          []struct{ Usage *usageJSON } `json:"accounts"`
		Tools             []struct{ Usage *usageJSON } `json:"tools"`
		SharedClaudeUsage *usageJSON                   `json:"shared_claude_usage"`
	}
	want := func(t *testing.T, output string, usage *usageJSON, basis time.Time) {
		t.Helper()
		fresh, display := basis.Add(usageReadingTTL).Format(time.RFC3339Nano), basis.Add(quotaDisplayFreshness).Format(time.RFC3339Nano)
		if usage == nil || usage.FreshUntil != fresh || usage.DisplayFreshUntil != display {
			t.Fatalf("%s lost its deadlines: %+v, want %s and %s", output, usage, fresh, display)
		}
	}
	opts := commonOpts{Format: formatJSON}
	for _, tc := range []struct {
		name    string
		run     func() int
		account bool
	}{
		{"ls", func() int { return runLs(ctx, app, opts) }, true},
		{"ls account", func() int { return runLsAccountWithUsage(ctx, app, opts, false) }, true},
		{"ls account cached", func() int { return runLsAccountWithUsage(ctx, app, opts, true) }, true},
		{"ls claude", func() int { return runLsTool(ctx, app, opts, lsRequest{verb: "ls", target: constants.ToolClaude}) }, true},
		{"local watch", func() int {
			ticks := make(chan time.Time)
			close(ticks)
			return runLocalQuotaWatch(ctx, app, opts, ticks, nil)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, raw := captureStdout(t, tc.run)
			mustExit(t, constants.ExitOK, code, raw)
			var got wire
			if err := json.NewDecoder(strings.NewReader(raw)).Decode(&got); err != nil {
				t.Fatalf("%v: %s", err, raw)
			}
			want(t, "shared_claude_usage", got.SharedClaudeUsage, sharedAt)
			if tc.account {
				if len(got.Accounts) != 1 {
					t.Fatalf("unexpected accounts: %s", raw)
				}
				want(t, "account usage", got.Accounts[0].Usage, accountAt)
			}
		})
	}
	code, raw := captureStdout(t, func() int { return runStatus(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, raw)
	var status wire
	if err := json.Unmarshal([]byte(raw), &status); err != nil || len(status.Tools) == 0 {
		t.Fatalf("status: %v, %s", err, raw)
	}
	for _, tool := range status.Tools {
		if tool.Usage != nil {
			want(t, "status usage", tool.Usage, accountAt)
			return
		}
	}
	t.Fatalf("status reported no usage: %s", raw)
}

// The terminal ages a verified previous Claude reading by the short class
// even when the JSON omits previous_verified, and a conflict's previous
// callback window keeps its reset for the display deadline.
func TestSubscriptionWindowAgesUseTheReadingDeadlineClass(t *testing.T) {
	now := time.Date(2026, 6, 11, 2, 0, 0, 0, time.UTC)
	window := func(id string, minutes int) usagelimit.Window {
		return usagelimit.Window{ID: id, Minutes: minutes, UsedPercent: 10, ResetsAt: now.Add(time.Hour)}
	}
	for _, tc := range []struct {
		name     string
		verified bool
		conflict bool
		// early: an unconfirmed early reset whose stale reading resets at
		// now+staleReset (PRODUCT.md § Early provider resets).
		early      bool
		staleReset time.Duration
		wantAge    string
		wantShown  bool
	}{
		{name: "early reset's stale reading", early: true, staleReset: time.Hour, wantAge: "3h", wantShown: true},
		{name: "early reset after the stale reading's reset", early: true, staleReset: -time.Minute, wantAge: "3h"},
		{name: "verified replay after the recheck deadline", verified: true, wantAge: "14m", wantShown: true},
		{name: "ordinary reading within the display deadline", wantAge: "14m"},
		{name: "conflict callback with a future reset", conflict: true, wantAge: "30m"},
		// The verified reading's short class does not reach a conflict callback.
		{name: "conflict callback beside a verified replay", verified: true, conflict: true, wantAge: "30m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage := &usageJSON{
				Source: constants.UsageSourceCache, ObservedAt: now.Add(-14 * time.Minute).Format(time.RFC3339),
				Windows: []usagelimit.Window{window(constants.UsageWindowFiveHour, 300)}, observedAt: now.Add(-14 * time.Minute),
				verifiedReplay: tc.verified,
			}
			var conflicts []usagelimit.WindowConflict
			switch {
			case tc.early:
				conflicts = []usagelimit.WindowConflict{{
					ID: constants.UsageWindowSevenDay, Reason: constants.QuotaEarlyResetUnconfirmed, ResetsAt: now.Add(48 * time.Hour),
					StaleReading: &usagelimit.StaleReading{
						CallbackReading: usagelimit.CallbackReading{UsedPercent: 32, ObservedAt: now.Add(-3 * time.Hour)}, ResetsAt: now.Add(tc.staleReset),
					},
					Unconfirmed: &usagelimit.CallbackReading{UsedPercent: 0, ObservedAt: now.Add(-20 * time.Minute)},
				}}
			case !tc.conflict:
				// A recent second window makes each window carry its own label.
				usage.Windows = append(usage.Windows, window(constants.UsageWindowSevenDay, 10080))
				usage.windowRecordedAt = map[string]time.Time{constants.UsageWindowSevenDay: now.Add(-2 * time.Minute)}
			default:
				conflicts = []usagelimit.WindowConflict{{
					ID: constants.UsageWindowSevenDay, ResetsAt: now.Add(48 * time.Hour),
					LastCallback: &usagelimit.CallbackReading{UsedPercent: 5, ObservedAt: now.Add(-30 * time.Minute)},
				}}
			}
			got := subscriptionWindowAges(constants.ToolClaude, usage, conflicts, false, nil, now, false)
			if shown := strings.Contains(got, tc.wantAge); shown != tc.wantShown {
				t.Fatalf("ages %q: %s shown = %v, want %v", got, tc.wantAge, shown, tc.wantShown)
			}
		})
	}
}
