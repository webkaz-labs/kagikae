package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// An early weekly reset (PRODUCT.md § Early provider resets): the provider
// read the window at 32% before its scheduled reset, and the statusline later
// read it at 0% with a reset seven days after the early reset at 04:00.
var (
	earlyProviderAt     = time.Date(2026, 12, 20, 9, 10, 0, 0, time.UTC)
	earlyScheduledReset = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	earlyCallbackAt     = time.Date(2026, 12, 21, 4, 10, 0, 0, time.UTC)
	earlyNewReset       = time.Date(2026, 12, 28, 4, 0, 0, 0, time.UTC)
	earlyFiveHourReset  = time.Date(2026, 12, 21, 8, 30, 0, 0, time.UTC)
)

type earlyResetFixture struct {
	app *App
	acc account.Account
	now *time.Time
	// unverified saves provider readings without a verified receipt. The
	// statusline keeps a record whose reset differs from an open window of a
	// verified reading out of the account (CLI.md § Claude statusline input),
	// so a record beside an older provider reading comes from an unverified one.
	unverified *bool
}

func newEarlyResetFixture(t *testing.T) earlyResetFixture {
	t.Helper()
	chdirTemp(t)
	app := testApp(t, nil)
	now := earlyCallbackAt
	app.Now = func() time.Time { return now }
	const tool = constants.ToolClaude
	ref := account.SecretRef(tool, "side", credentialArtifactName(tool))
	saveQuotaWatchClaudeCapture(t, app, "side", ref)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(now, 30*24*time.Hour, quotaTokenCanary))); err != nil {
		t.Fatal(err)
	}
	dir := app.Paths.AccountDir(tool, "side")
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.CapturedAt = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	return earlyResetFixture{app: app, acc: acc, now: &now, unverified: new(bool)}
}

func (f earlyResetFixture) callback(t *testing.T, at time.Time, weekly int, weeklyReset time.Time) {
	t.Helper()
	f.callbackWith(t, at, 1, earlyFiveHourReset, weekly, weeklyReset)
}

func (f earlyResetFixture) callbackWith(t *testing.T, at time.Time, fiveHour int, fiveHourReset time.Time, weekly int, weeklyReset time.Time) {
	t.Helper()
	dir := f.app.Paths.AccountDir(constants.ToolClaude, "side")
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: f.acc.ClaudeIdentityDigest, Generation: f.acc.CapturedAt}
	}
	input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":%d,"resets_at":%d}}}`,
		fiveHour, fiveHourReset.Unix(), weekly, weeklyReset.Unix())
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
		t.Fatal(err)
	}
}

func (f earlyResetFixture) provider(at time.Time, weekly float64, weeklyReset time.Time) {
	f.providerWindows(at, usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: weekly, ResetsAt: weeklyReset})
}

func (f earlyResetFixture) providerWindows(at time.Time, windows ...usagelimit.Window) {
	saveUsageCache(f.app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote, CapturedAt: f.acc.CapturedAt,
		ObservedAt: at.Add(-time.Second), ResponseAt: at, SnapshotAt: at, ClaudeCaptureVerified: !*f.unverified,
		Windows: windows,
	}}})
}

func TestClaudeEarlyResetAcrossQuotaViews(t *testing.T) {
	type weekly struct {
		used  float64
		reset time.Time
	}
	for _, tc := range []struct {
		name       string
		providerAt time.Time
		provider   weekly
		now        time.Time
		// want is the current weekly window; without it the weekly window is
		// the unconfirmed early reset.
		want *weekly
		// providerFiveHour, when set, adds a five-hour window to the provider
		// reading; callbackFiveHour is the callback's five-hour value.
		providerFiveHour *float64
		callbackFiveHour int
		// wantFiveHour is the current five-hour value.
		wantFiveHour *float64
		// wantSelected: the provider windows support a pick, whose least
		// remaining percentage is wantPickRemaining when set.
		wantSelected      bool
		wantPickRemaining *float64
		// callback replaces the callback's weekly reading (0% at the early
		// reset); wantConflict: the weekly usage is unknown because the record
		// is newer and higher than a provider reading it disagrees with.
		callback     *weekly
		wantConflict bool
		// otherCapture saves the provider reading under another capture, which
		// the record is never compared with.
		otherCapture bool
		// carry, when set, is whether a watch carries its sample of the
		// provider reading beside the newer record's values.
		carry *bool
	}{
		{
			name: "statusline early reset stays unconfirmed", providerAt: earlyProviderAt, provider: weekly{32, earlyScheduledReset},
			now: earlyCallbackAt.Add(4 * time.Minute),
		},
		{
			name: "newer provider reading of the scheduled reset rejects it", providerAt: earlyCallbackAt.Add(2 * time.Minute),
			provider: weekly{32, earlyScheduledReset}, now: earlyCallbackAt.Add(4 * time.Minute), want: &weekly{32, earlyScheduledReset},
		},
		{
			name: "provider observation after the new period started rejects it", providerAt: earlyNewReset.Add(-7*24*time.Hour + 5*time.Minute),
			provider: weekly{32, earlyScheduledReset}, now: earlyCallbackAt.Add(4 * time.Minute), want: &weekly{32, earlyScheduledReset},
		},
		{
			// The rejected weekly window keeps the provider reading, and the
			// callback's newer five-hour value stays beside it.
			name:       "rejected early reset keeps the provider window beside the callback's other window",
			providerAt: earlyNewReset.Add(-7*24*time.Hour + 5*time.Minute), provider: weekly{32, earlyScheduledReset},
			providerFiveHour: new(float64(10)), callbackFiveHour: 40, now: earlyCallbackAt.Add(4 * time.Minute),
			want: &weekly{32, earlyScheduledReset}, wantFiveHour: new(float64(40)), wantSelected: true, wantPickRemaining: new(float64(60)),
		},
		{
			// The pick uses the newer record's five-hour value, not the older,
			// lower provider value.
			name:       "rejected early reset picks with the newer record's other window",
			providerAt: earlyCallbackAt.Add(-5 * time.Minute), provider: weekly{32, earlyScheduledReset},
			providerFiveHour: new(float64(10)), callbackFiveHour: 90, now: earlyCallbackAt.Add(4 * time.Minute),
			want: &weekly{32, earlyScheduledReset}, wantFiveHour: new(float64(90)), wantSelected: true, wantPickRemaining: new(float64(10)),
			carry: new(false),
		},
		{
			// A newer record with the provider's own five-hour value keeps the
			// watch's sample.
			name:       "rejected early reset beside an equal newer record",
			providerAt: earlyCallbackAt.Add(-5 * time.Minute), provider: weekly{32, earlyScheduledReset},
			providerFiveHour: new(float64(10)), callbackFiveHour: 10, now: earlyCallbackAt.Add(4 * time.Minute),
			want: &weekly{32, earlyScheduledReset}, wantFiveHour: new(float64(10)), carry: new(true),
		},
		{
			// A provider five-hour reading newer than the callback stays.
			name:       "rejected early reset keeps a newer provider five-hour reading",
			providerAt: earlyCallbackAt.Add(2 * time.Minute), provider: weekly{32, earlyScheduledReset},
			providerFiveHour: new(float64(60)), callbackFiveHour: 40, now: earlyCallbackAt.Add(4 * time.Minute),
			want: &weekly{32, earlyScheduledReset}, wantFiveHour: new(float64(60)), wantSelected: true,
		},
		{
			name:       "rejected early reset keeps an old provider reading",
			providerAt: earlyNewReset.Add(-7*24*time.Hour + 5*time.Minute), provider: weekly{32, earlyScheduledReset},
			providerFiveHour: new(float64(10)), callbackFiveHour: 40, now: earlyCallbackAt.Add(20 * time.Minute),
			want: &weekly{32, earlyScheduledReset},
		},
		{
			// Showing less remaining quota is the safe direction (PRODUCT.md §
			// Early provider resets): an older, lower provider reading does
			// not override a newer, higher record.
			name: "newer higher record two seconds before the provider's reset", providerAt: earlyCallbackAt.Add(-time.Hour),
			provider: weekly{10, earlyScheduledReset.Add(2 * time.Second)}, callback: &weekly{40, earlyScheduledReset},
			now: earlyCallbackAt.Add(4 * time.Minute), wantConflict: true,
		},
		{
			name: "newer higher record two seconds after the provider's reset", providerAt: earlyCallbackAt.Add(-time.Hour),
			provider: weekly{10, earlyScheduledReset.Add(-2 * time.Second)}, callback: &weekly{40, earlyScheduledReset},
			now: earlyCallbackAt.Add(4 * time.Minute), wantConflict: true,
		},
		{
			name: "newer higher record one second after the provider's reset", providerAt: earlyCallbackAt.Add(-time.Hour),
			provider: weekly{10, earlyScheduledReset.Add(-time.Second)}, callback: &weekly{40, earlyScheduledReset},
			now: earlyCallbackAt.Add(4 * time.Minute), want: &weekly{40, earlyScheduledReset},
		},
		{
			// Guards the listing dropping readings of another capture before
			// any comparison; TestClaudeProviderReferenceKeepsToItsCapture
			// guards the reference itself.
			name: "provider reading of another capture is not compared", providerAt: earlyProviderAt, provider: weekly{32, earlyScheduledReset},
			otherCapture: true, now: earlyCallbackAt.Add(4 * time.Minute), want: &weekly{0, earlyNewReset},
		},
		{
			name: "newer higher record within the reset tolerance", providerAt: earlyCallbackAt.Add(-time.Hour),
			provider: weekly{10, earlyScheduledReset.Add(time.Second)}, callback: &weekly{40, earlyScheduledReset},
			now: earlyCallbackAt.Add(4 * time.Minute), want: &weekly{40, earlyScheduledReset},
		},
		{
			name: "provider confirms the early reset", providerAt: earlyCallbackAt.Add(2 * time.Minute), provider: weekly{0, earlyNewReset},
			now: earlyCallbackAt.Add(4 * time.Minute), want: &weekly{0, earlyNewReset},
		},
		{
			name: "scheduled reset elapsed", providerAt: earlyProviderAt, provider: weekly{32, earlyScheduledReset},
			now: earlyScheduledReset.Add(time.Second), want: &weekly{0, earlyNewReset},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEarlyResetFixture(t)
			*f.unverified = tc.providerAt.Before(earlyCallbackAt)
			weeklyWindow := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: tc.provider.used, ResetsAt: tc.provider.reset}
			if tc.providerFiveHour != nil {
				f.providerWindows(tc.providerAt, usagelimit.Window{
					ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: *tc.providerFiveHour, ResetsAt: earlyFiveHourReset,
				}, weeklyWindow)
			} else {
				f.providerWindows(tc.providerAt, weeklyWindow)
			}
			fiveHour := tc.callbackFiveHour
			if fiveHour == 0 {
				fiveHour = 1
			}
			if tc.otherCapture {
				cache, _ := loadUsageCache(f.app.Paths.UsageCacheFile())
				cache.Entries[0].CapturedAt = f.acc.CapturedAt.Add(-time.Hour)
				saveUsageCache(f.app.Paths.UsageCacheFile(), cache)
			}
			callback := weekly{0, earlyNewReset}
			if tc.callback != nil {
				callback = *tc.callback
			}
			f.callbackWith(t, earlyCallbackAt, fiveHour, earlyFiveHourReset, int(callback.used), callback.reset)
			*f.now = tc.now
			list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
			if err != nil || len(list.Accounts) != 1 {
				t.Fatalf("list=%+v err=%v", list, err)
			}
			row := list.Accounts[0]
			var current *quotaAccountWindow
			for i := range row.Windows {
				if row.Windows[i].ID == constants.UsageWindowSevenDay {
					current = &row.Windows[i]
				}
			}
			unconfirmed := tc.want == nil && !tc.wantConflict
			if tc.wantConflict {
				if current != nil || len(row.Conflicts) != 1 || row.Conflicts[0].ID != constants.UsageWindowSevenDay ||
					row.Conflicts[0].Reason != constants.QuotaStatuslineConflict {
					t.Fatalf("a lower provider reading overrode a newer higher record: %+v", row)
				}
				if pick := list.pick(true); pick.Selected != nil {
					t.Fatalf("pick=%+v", pick)
				}
				watch, err := f.app.localQuotaSnapshot(t.Context(), nil)
				if err != nil || len(watch.Accounts) != 1 || watch.Accounts[0].Usage == nil || len(watch.Accounts[0].Usage.Conflicts) != 1 ||
					len(watch.Accounts[0].Forecasts) != 0 || slices.ContainsFunc(watch.Accounts[0].Usage.Windows, func(w usagelimit.Window) bool {
					return w.ID == constants.UsageWindowSevenDay
				}) {
					t.Fatalf("watch=%+v err=%v", watch, err)
				}
			} else if want := tc.want; want != nil {
				if current == nil || current.UsedPercent != want.used || !current.ResetsAt.Equal(want.reset) || len(row.Conflicts) != 0 {
					t.Fatalf("weekly window: %+v", row)
				}
			} else {
				if current != nil || len(row.Conflicts) != 1 {
					t.Fatalf("unconfirmed early reset entered current quota: %+v", row)
				}
				c := row.Conflicts[0]
				if c.ID != constants.UsageWindowSevenDay || c.Reason != constants.QuotaEarlyResetUnconfirmed || !c.ResetsAt.Equal(earlyNewReset) ||
					c.StaleReading == nil || c.StaleReading.UsedPercent != 32 || !c.StaleReading.ResetsAt.Equal(earlyScheduledReset) ||
					!c.StaleReading.ObservedAt.Equal(earlyProviderAt.Add(-time.Second)) || c.Unconfirmed == nil || c.Unconfirmed.UsedPercent != 0 ||
					!c.Unconfirmed.ObservedAt.Equal(earlyCallbackAt) {
					t.Fatalf("conflict: %+v", c)
				}
				if pick := list.pick(true); pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaEarlyResetUnconfirmed {
					t.Fatalf("pick=%+v", pick)
				}
				watch, err := f.app.localQuotaSnapshot(t.Context(), nil)
				if err != nil || len(watch.Accounts) != 1 || watch.Accounts[0].Usage == nil || len(watch.Accounts[0].Usage.Conflicts) != 1 ||
					len(watch.Accounts[0].Forecasts) != 0 {
					t.Fatalf("watch=%+v err=%v", watch, err)
				}
				_, text := captureStdout(t, func() int {
					printQuotaSnapshot(watch)
					return 0
				})
				if !strings.Contains(text, "7d 32%") || !strings.Contains(text, "stale reading") ||
					!strings.Contains(text, "possibly reset to 0% (unconfirmed: no newer provider reading)") {
					t.Fatalf("watch text: %q", text)
				}
			}
			if tc.carry != nil {
				cache, _ := loadUsageCache(f.app.Paths.UsageCacheFile())
				entry, _ := cache.byAccount(constants.ToolClaude, "side")
				views, _ := f.app.projectQuotaLocalUsage(t.Context(), []account.Account{f.acc}, nil, tc.now, &cache, nil, nil, claudeUsageOwned)
				view := views[toolAccount{constants.ToolClaude, "side"}]
				prior := quotaSampledRow{
					responseAt: tc.providerAt, snapshotAt: tc.providerAt, usage: usageJSON{Windows: slices.Clone(entry.Windows)},
					forecasts: []usagelimit.Forecast{{ID: constants.UsageWindowFiveHour, Minutes: 300, ResetsAt: earlyFiveHourReset}},
				}
				usage := view.report()
				carried := quotaAccount{Usage: usage}
				kept := prior.project(&carried, view, entry, tc.now)
				if kept != *tc.carry || !kept && carried.Usage != usage {
					t.Fatalf("carried = %v, want %v: %+v", kept, *tc.carry, carried.Usage)
				}
				// The carried sample is the provider's reading, not the display.
				if kept && (len(carried.Forecasts) != 1 || !slices.ContainsFunc(carried.Usage.Windows, func(w usagelimit.Window) bool {
					return w.ID == constants.UsageWindowFiveHour && tc.providerFiveHour != nil && w.UsedPercent == *tc.providerFiveHour
				})) {
					t.Fatalf("carried sample: %+v forecasts %+v", carried.Usage.Windows, carried.Forecasts)
				}
			}
			if tc.wantFiveHour != nil && !slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool {
				return w.ID == constants.UsageWindowFiveHour && w.UsedPercent == *tc.wantFiveHour
			}) {
				t.Fatalf("five-hour window: %+v", row)
			}
			if tc.wantSelected {
				pickList, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, true)
				if err != nil {
					t.Fatal(err)
				}
				pick := pickList.pick(true)
				if pick.Selected == nil || tc.wantPickRemaining != nil && (pick.MinRemainingPercent == nil || *pick.MinRemainingPercent != *tc.wantPickRemaining) {
					t.Fatalf("pick: %+v %+v", pick.MinRemainingPercent, pick.Explanations)
				}
			}
			if unconfirmed && !slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool { return w.ID == constants.UsageWindowFiveHour && w.UsedPercent == 1 }) {
				t.Fatalf("five-hour window lost: %+v", row.Windows)
			}
		})
	}
}

// A callback for the scheduled reset after the record moved to the early
// reset is a conflict; a newer provider reading of that still-open period
// releases it (PRODUCT.md § Early provider resets).
func TestClaudeStatuslineRewindAfterEarlyReset(t *testing.T) {
	f := newEarlyResetFixture(t)
	// The record moves to the early reset before a verified reading arrives;
	// that older verified reading must not release the later rewind.
	f.callback(t, earlyCallbackAt, 0, earlyNewReset)
	f.provider(earlyCallbackAt.Add(30*time.Second), 32, earlyScheduledReset)
	f.callback(t, earlyCallbackAt.Add(time.Minute), 32, earlyScheduledReset)
	*f.now = earlyCallbackAt.Add(2 * time.Minute)
	list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	row := list.Accounts[0]
	if len(row.Conflicts) != 1 || row.Conflicts[0].Reason != constants.QuotaStatuslineConflict || !row.Conflicts[0].ResetsAt.Equal(earlyNewReset) ||
		slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool { return w.ID == constants.UsageWindowSevenDay }) {
		t.Fatalf("rewind restored the scheduled period: %+v", row)
	}
	f.provider(earlyCallbackAt.Add(3*time.Minute), 33, earlyScheduledReset)
	*f.now = earlyCallbackAt.Add(4 * time.Minute)
	list, err = f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	row = list.Accounts[0]
	if len(row.Conflicts) != 0 || !slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool {
		return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 33 && w.ResetsAt.Equal(earlyScheduledReset)
	}) {
		t.Fatalf("a provider reading of the open period did not release the conflict: %+v", row)
	}
}

// A statusline reading of a period that starts only at the provider's
// still-open reset is discarded rather than replacing the provider reading.
func TestClaudeStatuslineReadingOfAnUnstartedPeriodIsDiscarded(t *testing.T) {
	f := newEarlyResetFixture(t)
	*f.unverified = true
	f.provider(earlyProviderAt, 32, earlyScheduledReset)
	f.callback(t, earlyCallbackAt, 0, earlyScheduledReset.Add(7*24*time.Hour))
	*f.now = earlyCallbackAt.Add(time.Minute)
	list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	row := list.Accounts[0]
	if len(row.Conflicts) != 0 || slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool { return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 0 }) {
		t.Fatalf("an unstarted period replaced the provider reading: %+v", row)
	}
}

// A watch's own provider response settles an unconfirmed early reset: one
// that reports the early reset confirms it, and a newer one that still reports
// the scheduled reset rejects it.
func TestClaudeProviderResponseSettlesAnUnconfirmedEarlyReset(t *testing.T) {
	now := earlyCallbackAt.Add(10 * time.Minute)
	conflict := usagelimit.WindowConflict{
		ID: constants.UsageWindowSevenDay, Reason: constants.QuotaEarlyResetUnconfirmed, ResetsAt: earlyNewReset,
		StaleReading: &usagelimit.StaleReading{CallbackReading: usagelimit.CallbackReading{UsedPercent: 32, ObservedAt: earlyProviderAt}, ResetsAt: earlyScheduledReset},
		Unconfirmed:  &usagelimit.CallbackReading{UsedPercent: 0, ObservedAt: earlyCallbackAt},
	}
	local := usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile, ObservedAt: earlyCallbackAt, statusline: true,
		Windows:   []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 1, ResetsAt: earlyFiveHourReset}},
		Conflicts: []usagelimit.WindowConflict{conflict},
	}
	for _, tc := range []struct {
		name       string
		responseAt time.Time
		reset      time.Time
		used       float64
		settled    bool
	}{
		{"confirming response", now, earlyNewReset, 0, true},
		{"newer response of the scheduled reset", now, earlyScheduledReset, 33, true},
		{"older response of the scheduled reset", earlyCallbackAt.Add(-time.Minute), earlyScheduledReset, 32, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := usageView{
				Source: constants.UsageSourceCache, Delivery: constants.UsageDeliveryRemoteResponse, ObservedAt: tc.responseAt, ResponseAt: tc.responseAt,
				Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: tc.used, ResetsAt: tc.reset}},
			}
			usage := provider.withClaudeStatusline(local, false, tc.responseAt, now).report()
			if usage == nil {
				t.Fatal("no usage")
			}
			weekly := slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool {
				return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == tc.used && w.ResetsAt.Equal(tc.reset)
			})
			if tc.settled != (weekly && len(usage.Conflicts) == 0) || !tc.settled && (weekly || len(usage.Conflicts) != 1) {
				t.Fatalf("usage = %+v", usage)
			}
		})
	}
}

// Only windows of a known, matching length can indicate an early reset.
func TestClaudeEarlyResetsKeepWindowsOfUnknownLength(t *testing.T) {
	now := earlyCallbackAt.Add(time.Minute)
	local := []usagelimit.Window{{ID: "window_1", UsedPercent: 0, ResetsAt: earlyNewReset}}
	provider := []usagelimit.Window{{ID: "window_1", UsedPercent: 32, ResetsAt: earlyScheduledReset}}
	kept, conflicts, rejected := claudeEarlyResets(local, nil, earlyCallbackAt, provider, earlyProviderAt, now)
	if len(kept) != 1 || len(conflicts) != 0 || len(rejected) != 0 {
		t.Fatalf("kept=%+v conflicts=%+v rejected=%v", kept, conflicts, rejected)
	}
}

// The 2026-12-11 readings: the statusline record attributed to claude/side
// was written by a session of claude/main, whose weekly window had just reset
// on schedule. The route misattributed it, and reset times cannot tell the
// accounts apart, so the early-reset rules must keep its weekly value out of
// side's current quota: unconfirmed beside side's stale provider reading, then
// rejected by side's next provider reading (PRODUCT.md § Early provider
// resets). Its five-hour window, whose period side had no open reading of, is
// an attribution problem that these rules cannot detect.
func TestClaudeMisattributedStatuslineIsNotAcceptedAsAnEarlyReset(t *testing.T) {
	var (
		sideProviderAt     = time.Date(2026, 12, 10, 17, 5, 15, 0, time.UTC)
		sideScheduledReset = time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
		mainCallbackAt     = time.Date(2026, 12, 11, 2, 45, 55, 0, time.UTC)
		mainWeeklyReset    = time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
		mainFiveHourReset  = time.Date(2026, 12, 11, 6, 30, 0, 0, time.UTC)
		sideNextAt         = time.Date(2026, 12, 11, 4, 22, 28, 0, time.UTC)
		sideFiveHourReset  = time.Date(2026, 12, 11, 6, 19, 59, 0, time.UTC)
		sideWeeklyReset    = time.Date(2026, 12, 14, 12, 59, 59, 0, time.UTC)
	)
	f := newEarlyResetFixture(t)
	// With a verified reading the statusline would not have kept the record;
	// an unverified one leaves only these rules to keep it out.
	*f.unverified = true
	f.provider(sideProviderAt, 32, sideScheduledReset)
	f.callbackWith(t, mainCallbackAt, 1, mainFiveHourReset, 0, mainWeeklyReset)
	list := func(at time.Time) quotaAccountView {
		t.Helper()
		*f.now = at
		list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
		if err != nil || len(list.Accounts) != 1 {
			t.Fatalf("list=%+v err=%v", list, err)
		}
		return list.Accounts[0]
	}
	row := list(mainCallbackAt.Add(4 * time.Minute))
	if slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool { return w.ID == constants.UsageWindowSevenDay }) ||
		len(row.Conflicts) != 1 || row.Conflicts[0].Reason != constants.QuotaEarlyResetUnconfirmed ||
		row.Conflicts[0].StaleReading == nil || row.Conflicts[0].StaleReading.UsedPercent != 32 {
		t.Fatalf("the misattributed early reset was not held unconfirmed: %+v", row)
	}
	*f.unverified = false
	f.providerWindows(sideNextAt,
		usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 0, ResetsAt: sideFiveHourReset},
		usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 33, ResetsAt: sideWeeklyReset})
	row = list(sideNextAt.Add(2 * time.Minute))
	if len(row.Conflicts) != 0 || len(row.Windows) != 2 ||
		row.Windows[0].ID != constants.UsageWindowFiveHour || row.Windows[0].UsedPercent != 0 || !row.Windows[0].ResetsAt.Equal(sideFiveHourReset) ||
		row.Windows[1].ID != constants.UsageWindowSevenDay || row.Windows[1].UsedPercent != 33 || !row.Windows[1].ResetsAt.Equal(sideWeeklyReset) {
		t.Fatalf("side's provider reading did not reject the misattributed record: %+v", row)
	}
}

// After a provider reading confirms the early reset, a later callback for the
// scheduled reset, whose period the early reset ended, cannot become current.
func TestClaudeConfirmedEarlyResetRejectsALateScheduledCallback(t *testing.T) {
	f := newEarlyResetFixture(t)
	*f.unverified = true
	f.provider(earlyCallbackAt.Add(2*time.Minute), 50, earlyNewReset)
	f.callback(t, earlyCallbackAt.Add(3*time.Minute), 33, earlyScheduledReset)
	*f.now = earlyCallbackAt.Add(4 * time.Minute)
	list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	row := list.Accounts[0]
	if len(row.Conflicts) != 0 || !slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool {
		return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 50 && w.ResetsAt.Equal(earlyNewReset)
	}) || slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool { return w.UsedPercent == 33 }) {
		t.Fatalf("a callback of the ended period became current: %+v", row)
	}
}

// A rejected early reset keeps the provider window while the record's other
// window is in conflict; only a provider reading newer than the record releases
// that conflict.
func TestClaudeRejectedEarlyResetBesideAConflict(t *testing.T) {
	for _, tc := range []struct {
		name       string
		providerAt time.Time
		now        time.Time
		unverified bool
		released   bool
	}{
		{"aged provider reading", earlyNewReset.Add(-7*24*time.Hour + 5*time.Minute), earlyCallbackAt.Add(20 * time.Minute), true, false},
		{"current provider reading older than the record", earlyCallbackAt.Add(-time.Minute), earlyCallbackAt.Add(4 * time.Minute), true, false},
		{"provider reading newer than the record", earlyCallbackAt.Add(time.Minute), earlyCallbackAt.Add(4 * time.Minute), false, true},
		{"unverified provider reading newer than the record", earlyCallbackAt.Add(time.Minute), earlyCallbackAt.Add(4 * time.Minute), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEarlyResetFixture(t)
			*f.unverified = tc.unverified
			f.providerWindows(tc.providerAt,
				usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: earlyFiveHourReset},
				usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 32, ResetsAt: earlyScheduledReset})
			f.callbackWith(t, earlyCallbackAt.Add(-2*time.Minute), 30, earlyFiveHourReset.Add(time.Hour), 0, earlyNewReset)
			f.callbackWith(t, earlyCallbackAt, 40, earlyFiveHourReset, 0, earlyNewReset)
			*f.now = tc.now
			list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
			if err != nil || len(list.Accounts) != 1 {
				t.Fatalf("list=%+v err=%v", list, err)
			}
			row := list.Accounts[0]
			if !slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool {
				return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 32 && w.ResetsAt.Equal(earlyScheduledReset)
			}) {
				t.Fatalf("the rejected window lost its provider reading: %+v", row)
			}
			conflicted := slices.ContainsFunc(row.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == constants.UsageWindowFiveHour })
			if conflicted == tc.released {
				t.Fatalf("five-hour conflict present=%v, want released=%v: %+v", conflicted, tc.released, row)
			}
			if pick := list.pick(true); !tc.released && (pick.Selected != nil || pick.Explanations[0].Reason != constants.QuotaStatuslineConflict) {
				t.Fatalf("an unreleased conflict allowed a pick: %+v", pick.Explanations)
			}
		})
	}
}

// Without a saved provider reading the record is current (ROADMAP's intended
// limit); a listing's own provider response then takes its place, even when
// the record disputes the other window.
func TestClaudeListingResponseReplacesARecordWithoutAReference(t *testing.T) {
	f := newEarlyResetFixture(t)
	f.callbackWith(t, earlyCallbackAt.Add(-2*time.Minute), 30, earlyFiveHourReset.Add(time.Hour), 0, earlyNewReset)
	f.callbackWith(t, earlyCallbackAt, 40, earlyFiveHourReset, 0, earlyNewReset)
	*f.now = earlyCallbackAt.Add(4 * time.Minute)
	f.app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"five_hour":{"utilization":45,"resets_at":%q},"seven_day":{"utilization":32,"resets_at":%q}}`,
			earlyFiveHourReset.Format(time.RFC3339), earlyScheduledReset.Format(time.RFC3339))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), f.app, constants.ToolClaude, f.app.readState(), false, false)
	if err != nil || len(items) != 1 || items[0].Usage == nil {
		t.Fatalf("listing: %+v %v", items, err)
	}
	usage := items[0].Usage
	if slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool { return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 0 }) ||
		!slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool {
			return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 32 && w.ResetsAt.Equal(earlyScheduledReset)
		}) {
		t.Fatalf("the listing's own response did not reject the early reset: %+v", usage)
	}
}

// A listing's own provider reading, newer than the record, settles a conflict
// the record left: a compared conflict and an unconfirmed early reset alike,
// whatever reset the new reading reports.
func TestClaudeListingResponseSettlesAConflict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider usagelimit.Window
		callback weeklyReading
		response weeklyReading
	}{
		{
			name:     "compared conflict",
			provider: usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 10, ResetsAt: earlyScheduledReset.Add(2 * time.Second)},
			callback: weeklyReading{40, earlyScheduledReset}, response: weeklyReading{12, earlyScheduledReset.Add(2 * time.Second)},
		},
		{
			name:     "unconfirmed early reset with a later new reset",
			provider: usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 32, ResetsAt: earlyScheduledReset},
			callback: weeklyReading{0, earlyNewReset}, response: weeklyReading{5, earlyNewReset.Add(time.Hour)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEarlyResetFixture(t)
			*f.unverified = true
			f.providerWindows(earlyCallbackAt.Add(-time.Hour), tc.provider)
			f.callbackWith(t, earlyCallbackAt, 1, earlyFiveHourReset, int(tc.callback.used), tc.callback.reset)
			*f.now = earlyCallbackAt.Add(4 * time.Minute)
			f.app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				body := fmt.Sprintf(`{"five_hour":{"utilization":3,"resets_at":%q},"seven_day":{"utilization":%g,"resets_at":%q}}`,
					earlyFiveHourReset.Format(time.RFC3339), tc.response.used, tc.response.reset.Format(time.RFC3339))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			items, _, _, err := buildAccountItemsWithUsage(t.Context(), f.app, constants.ToolClaude, f.app.readState(), false, false)
			if err != nil || len(items) != 1 || items[0].Usage == nil {
				t.Fatalf("listing: %+v %v", items, err)
			}
			usage := items[0].Usage
			if len(usage.Conflicts) != 0 || !slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool {
				return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == tc.response.used && w.ResetsAt.Equal(tc.response.reset)
			}) {
				t.Fatalf("the newer provider reading did not settle the conflict: %+v", usage)
			}
		})
	}
}

type weeklyReading struct {
	used  float64
	reset time.Time
}

// The reference is the saved provider reading of the record's own capture;
// listings already drop readings of another capture, and the reference does
// not depend on that.
func TestClaudeProviderReferenceKeepsToItsCapture(t *testing.T) {
	captured := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	saved := usageEntry{
		Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote, CapturedAt: captured,
		ObservedAt: earlyProviderAt, Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 32, ResetsAt: earlyScheduledReset}},
	}
	for _, tc := range []struct {
		name     string
		captured time.Time
		want     bool
	}{
		{"same capture", captured, true},
		{"another capture", captured.Add(time.Hour), false},
	} {
		view, _, _ := claudeProviderReference(saved, tc.captured, earlyCallbackAt)
		if got := !view.empty(); got != tc.want {
			t.Errorf("%s: reference = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A watch's sample ends its carry only for a record newer than the sample;
// an older record beside a rejected early reset leaves the newer sample in
// place (PRODUCT.md § Early provider resets).
func TestClaudeRejectedEarlyResetCarryFollowsRecordTime(t *testing.T) {
	providerAt := earlyCallbackAt.Add(-5 * time.Minute)
	recordAt := earlyCallbackAt
	now := recordAt.Add(3 * time.Minute)
	providerWindows := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: earlyFiveHourReset},
		{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 32, ResetsAt: earlyScheduledReset},
	}
	entry := usageEntry{Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote, ObservedAt: providerAt, Windows: providerWindows}
	local := usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile, ObservedAt: recordAt, statusline: true,
		Windows:            []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 90, ResetsAt: earlyFiveHourReset}},
		statuslineWindowAt: map[string]time.Time{constants.UsageWindowFiveHour: recordAt},
	}
	view := rejectedEarlyResetView(cachedUsageView(entry, providerWindows, now), local, []string{constants.UsageWindowSevenDay}, false, providerAt, now)
	for _, tc := range []struct {
		name     string
		sampleAt time.Time
		want     bool
	}{
		{"sample newer than the record", recordAt.Add(time.Minute), true},
		{"sample older than the record", recordAt.Add(-time.Minute), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sample := slices.Clone(providerWindows)
			sample[0].UsedPercent = 95
			prior := quotaSampledRow{
				snapshotAt: tc.sampleAt, responseAt: tc.sampleAt, usage: usageJSON{Windows: sample},
				forecasts: []usagelimit.Forecast{{ID: constants.UsageWindowFiveHour, Minutes: 300, ResetsAt: earlyFiveHourReset}},
			}
			row := quotaAccount{Tool: constants.ToolClaude}
			kept := prior.project(&row, view, entry, now)
			if kept != tc.want || kept && (len(row.Forecasts) != 1 || !slices.ContainsFunc(row.Usage.Windows, func(w usagelimit.Window) bool {
				return w.ID == constants.UsageWindowFiveHour && w.UsedPercent == 95
			})) {
				t.Fatalf("carried = %v, want %v: %+v", kept, tc.want, row.Usage)
			}
		})
	}
}
