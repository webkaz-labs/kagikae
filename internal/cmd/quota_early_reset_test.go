package cmd

import (
	"fmt"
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

// The 2026-12-11 claude/side readings (PRODUCT.md § Early provider resets):
// the managed SDK read the weekly window at 32% before the scheduled reset,
// and the statusline later read it at 0% with a reset seven days after an
// early reset.
var (
	sideProviderAt     = time.Date(2026, 12, 10, 17, 5, 15, 0, time.UTC)
	sideScheduledReset = time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	sideCallbackAt     = time.Date(2026, 12, 11, 2, 45, 55, 0, time.UTC)
	sideEarlyReset     = time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	sideFiveHourReset  = time.Date(2026, 12, 11, 6, 30, 0, 0, time.UTC)
)

type earlyResetFixture struct {
	app *App
	acc account.Account
	now *time.Time
}

func newEarlyResetFixture(t *testing.T) earlyResetFixture {
	t.Helper()
	chdirTemp(t)
	app := testApp(t, nil)
	now := sideCallbackAt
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
	return earlyResetFixture{app: app, acc: acc, now: &now}
}

func (f earlyResetFixture) callback(t *testing.T, at time.Time, weekly int, weeklyReset time.Time) {
	t.Helper()
	dir := f.app.Paths.AccountDir(constants.ToolClaude, "side")
	destination := func() claudeadapter.StatuslineDestination {
		return claudeadapter.StatuslineDestination{Dir: dir, Owner: f.acc.ClaudeIdentityDigest, Generation: f.acc.CapturedAt}
	}
	input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":%d},"seven_day":{"used_percentage":%d,"resets_at":%d}}}`,
		sideFiveHourReset.Unix(), weekly, weeklyReset.Unix())
	if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), at, destination); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), at, at); err != nil {
		t.Fatal(err)
	}
}

func (f earlyResetFixture) provider(at time.Time, weekly float64, weeklyReset time.Time) {
	saveUsageCache(f.app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote, CapturedAt: f.acc.CapturedAt,
		ObservedAt: at.Add(-time.Second), ResponseAt: at, SnapshotAt: at, ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: weekly, ResetsAt: weeklyReset}},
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
		// either the unconfirmed early reset or dropped.
		want        *weekly
		unconfirmed bool
	}{
		{
			name: "statusline early reset stays unconfirmed", providerAt: sideProviderAt, provider: weekly{32, sideScheduledReset},
			now: sideCallbackAt.Add(4 * time.Minute), unconfirmed: true,
		},
		{
			name: "newer provider reading of the scheduled reset rejects it", providerAt: sideCallbackAt.Add(2 * time.Minute),
			provider: weekly{32, sideScheduledReset}, now: sideCallbackAt.Add(4 * time.Minute), want: &weekly{32, sideScheduledReset},
		},
		{
			name: "provider observation after the new period started rejects it", providerAt: sideEarlyReset.Add(-7*24*time.Hour + 30*time.Minute),
			provider: weekly{32, sideScheduledReset}, now: sideCallbackAt.Add(4 * time.Minute),
		},
		{
			name: "provider confirms the early reset", providerAt: sideCallbackAt.Add(2 * time.Minute), provider: weekly{0, sideEarlyReset},
			now: sideCallbackAt.Add(4 * time.Minute), want: &weekly{0, sideEarlyReset},
		},
		{
			name: "scheduled reset elapsed", providerAt: sideProviderAt, provider: weekly{32, sideScheduledReset},
			now: sideScheduledReset.Add(time.Second), want: &weekly{0, sideEarlyReset},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEarlyResetFixture(t)
			f.provider(tc.providerAt, tc.provider.used, tc.provider.reset)
			f.callback(t, sideCallbackAt, 0, sideEarlyReset)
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
			unconfirmed := tc.unconfirmed
			switch {
			case tc.want != nil:
				if current == nil || current.UsedPercent != tc.want.used || !current.ResetsAt.Equal(tc.want.reset) || len(row.Conflicts) != 0 {
					t.Fatalf("weekly window: %+v", row)
				}
			case unconfirmed:
				if current != nil || len(row.Conflicts) != 1 {
					t.Fatalf("unconfirmed early reset entered current quota: %+v", row)
				}
				c := row.Conflicts[0]
				if c.ID != constants.UsageWindowSevenDay || c.Reason != constants.QuotaEarlyResetUnconfirmed || !c.ResetsAt.Equal(sideEarlyReset) ||
					c.StaleReading == nil || c.StaleReading.UsedPercent != 32 || !c.StaleReading.ResetsAt.Equal(sideScheduledReset) ||
					!c.StaleReading.ObservedAt.Equal(sideProviderAt) || c.Unconfirmed == nil || c.Unconfirmed.UsedPercent != 0 ||
					!c.Unconfirmed.ObservedAt.Equal(sideCallbackAt) {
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
			default:
				// The provider reading is too old to be current, so nothing
				// shows the weekly window.
				if current != nil || len(row.Conflicts) != 0 {
					t.Fatalf("a contradicted early reset was shown: %+v", row)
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
	f.provider(sideProviderAt, 32, sideScheduledReset)
	f.callback(t, sideCallbackAt, 0, sideEarlyReset)
	f.callback(t, sideCallbackAt.Add(time.Minute), 32, sideScheduledReset)
	*f.now = sideCallbackAt.Add(2 * time.Minute)
	list, err := f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	row := list.Accounts[0]
	if len(row.Conflicts) != 1 || row.Conflicts[0].Reason != constants.QuotaStatuslineConflict || !row.Conflicts[0].ResetsAt.Equal(sideEarlyReset) ||
		slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool { return w.ID == constants.UsageWindowSevenDay }) {
		t.Fatalf("rewind restored the scheduled period: %+v", row)
	}
	f.provider(sideCallbackAt.Add(3*time.Minute), 33, sideScheduledReset)
	*f.now = sideCallbackAt.Add(4 * time.Minute)
	list, err = f.app.listQuotaAccounts(t.Context(), constants.ToolClaude, false)
	if err != nil || len(list.Accounts) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	row = list.Accounts[0]
	if len(row.Conflicts) != 0 || !slices.ContainsFunc(row.Windows, func(w quotaAccountWindow) bool {
		return w.ID == constants.UsageWindowSevenDay && w.UsedPercent == 33 && w.ResetsAt.Equal(sideScheduledReset)
	}) {
		t.Fatalf("a provider reading of the open period did not release the conflict: %+v", row)
	}
}

// A statusline reading of a period that starts only at the provider's
// still-open reset is discarded rather than replacing the provider reading.
func TestClaudeStatuslineReadingOfAnUnstartedPeriodIsDiscarded(t *testing.T) {
	f := newEarlyResetFixture(t)
	f.provider(sideProviderAt, 32, sideScheduledReset)
	f.callback(t, sideCallbackAt, 0, sideScheduledReset.Add(7*24*time.Hour))
	*f.now = sideCallbackAt.Add(time.Minute)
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
	now := sideCallbackAt.Add(10 * time.Minute)
	conflict := usagelimit.WindowConflict{
		ID: constants.UsageWindowSevenDay, Reason: constants.QuotaEarlyResetUnconfirmed, ResetsAt: sideEarlyReset,
		StaleReading: &usagelimit.StaleReading{UsedPercent: 32, ResetsAt: sideScheduledReset, ObservedAt: sideProviderAt},
		Unconfirmed:  &usagelimit.CallbackReading{UsedPercent: 0, ObservedAt: sideCallbackAt},
	}
	local := usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile, ObservedAt: sideCallbackAt, statusline: true,
		Windows:   []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 1, ResetsAt: sideFiveHourReset}},
		Conflicts: []usagelimit.WindowConflict{conflict},
	}
	for _, tc := range []struct {
		name       string
		responseAt time.Time
		reset      time.Time
		used       float64
		settled    bool
	}{
		{"confirming response", now, sideEarlyReset, 0, true},
		{"newer response of the scheduled reset", now, sideScheduledReset, 33, true},
		{"older response of the scheduled reset", sideCallbackAt.Add(-time.Minute), sideScheduledReset, 32, false},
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
	now := sideCallbackAt.Add(time.Minute)
	local := []usagelimit.Window{{ID: "window_1", UsedPercent: 0, ResetsAt: sideEarlyReset}}
	provider := []usagelimit.Window{{ID: "window_1", UsedPercent: 32, ResetsAt: sideScheduledReset}}
	kept, conflicts, rejected := claudeEarlyResets(local, nil, sideCallbackAt, provider, sideProviderAt, now)
	if len(kept) != 1 || len(conflicts) != 0 || rejected {
		t.Fatalf("kept=%+v conflicts=%+v rejected=%v", kept, conflicts, rejected)
	}
}
