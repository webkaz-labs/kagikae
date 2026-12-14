package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// refetchBody is what the fake usage endpoint answers: windows that differ
// from every cached reading below, so a test can tell which one it was shown.
const refetchBody = `{"five_hour":{"utilization":10,"resets_at":"2026-07-01T00:00:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-07-08T00:00:00Z"}}`

type usageCompletionReader struct {
	io.Reader
	complete func()
}

func (r usageCompletionReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		r.complete()
	}
	return n, err
}

// A remembered reading that is ten minutes old, or that has any window reset,
// is asked again when the stored token is still valid; otherwise it is shown
// as it was, with its original observation time.
func TestUsageRefetchesAStaleRememberedReading(t *testing.T) {
	const validToken = `{"accessToken":"sk-ant-oat01-REFETCH-CANARY","expiresAt":1800000000000}`
	const expiredToken = `{"accessToken":"sk-ant-oat01-REFETCH-CANARY","expiresAt":1000000000000}`
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	later := func(d time.Duration) time.Time { return now.Add(d) }
	win := func(five, seven time.Time) []usagelimit.Window {
		return []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: 90, ResetsAt: five, Minutes: 300},
			{ID: constants.UsageWindowSevenDay, UsedPercent: 23, ResetsAt: seven, Minutes: 10080},
		}
	}
	open := win(later(2*time.Hour), later(48*time.Hour))
	fiveReset := win(later(-time.Minute), later(48*time.Hour))
	const cachedText, probedText = "5h 90% · 7d 23%", "5h 10% · 7d 20%"
	tests := []struct {
		name     string
		origin   string
		observed time.Time
		windows  []usagelimit.Window
		token    string
		status   int
		noClient bool
		wantHits int
		want     string
		wantAt   time.Time
	}{
		{"stale local reading is asked again", constants.UsageOriginLocal, later(-30 * time.Minute), open, validToken, 200, false, 1, probedText, now},
		{"stale remote reading is asked again", constants.UsageOriginRemote, later(-30 * time.Minute), open, validToken, 200, false, 1, probedText, now},
		{"failed request keeps the cached windows", constants.UsageOriginLocal, later(-30 * time.Minute), open, validToken, 500, false, 1, cachedText, later(-30 * time.Minute)},
		{"expired token sends nothing", constants.UsageOriginLocal, later(-30 * time.Minute), open, expiredToken, 200, false, 0, cachedText, later(-30 * time.Minute)},
		{"no client sends nothing", constants.UsageOriginLocal, later(-30 * time.Minute), open, validToken, 200, true, 0, cachedText, later(-30 * time.Minute)},
		{"one reset window asks again while the other is valid", constants.UsageOriginLocal, later(-time.Minute), fiveReset, validToken, 200, false, 1, probedText, now},
		{"one reset window, request fails: the valid window stays", constants.UsageOriginLocal, later(-time.Minute), fiveReset, validToken, 500, false, 1, "7d 23%", later(-time.Minute)},
		{"a young reading is not asked again", constants.UsageOriginLocal, later(-9 * time.Minute), open, validToken, 200, false, 0, cachedText, later(-9 * time.Minute)},
		{"a young remote reading is not asked again", constants.UsageOriginRemote, later(-9 * time.Minute), open, validToken, 200, false, 0, cachedText, later(-9 * time.Minute)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			clock := now
			completed := now.Add(2*time.Second + 123*time.Nanosecond).In(time.FixedZone("fixture", 9*60*60))
			app.Now = func() time.Time { return clock }
			ctx := context.Background()
			seedClaudeOAuth(t, app, tc.token)
			if code, out := captureStdout(t, func() int {
				return runCapture(ctx, app, commonOpts{Format: formatText, NoColor: true}, "claude", "main")
			}); code != constants.ExitOK {
				t.Fatalf("capture: %s", out)
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
				Tool: constants.ToolClaude, Account: "main", Origin: tc.origin,
				ObservedAt: tc.observed, Windows: tc.windows,
			}}})
			hits := 0
			if !tc.noClient {
				app.usageClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					hits++
					return &http.Response{
						StatusCode: tc.status, Header: make(http.Header),
						Body: io.NopCloser(usageCompletionReader{Reader: strings.NewReader(refetchBody), complete: func() { clock = completed }}),
					}, nil
				})}
			}
			captured, err := account.List(app.Paths.AccountsDir())
			if err != nil {
				t.Fatal(err)
			}
			views := app.accountUsages(ctx, captured, state.New())
			view := views[toolAccount{constants.ToolClaude, "main"}]
			if hits != tc.wantHits {
				t.Fatalf("hits = %d, want %d", hits, tc.wantHits)
			}
			if got := usagelimit.Format(view.Windows); got != tc.want {
				t.Fatalf("windows = %q, want %q", got, tc.want)
			}
			if !view.ObservedAt.Equal(tc.wantAt) {
				t.Fatalf("observed at %s, want %s", view.ObservedAt, tc.wantAt)
			}
			wantObservation := usageObservation{Delivery: constants.UsageDeliveryCacheReplay, TimeBasis: constants.UsageTimeBasisUnknown}
			if tc.wantHits == 1 && tc.status == http.StatusOK {
				const receiptAt = "2026-06-11T01:23:47.000000123Z"
				wantObservation = usageObservation{
					Delivery: constants.UsageDeliveryRemoteResponse, TimeBasis: constants.UsageTimeBasisClientResponse,
					At: receiptAt, ClaudeProviderReceivedAt: receiptAt,
				}
			}
			if got := view.report().Observation; got == nil || *got != wantObservation {
				t.Fatalf("observation = %+v, want %+v", got, wantObservation)
			}
		})
	}
}

func TestListingKeepsConcurrentWatchReceipt(t *testing.T) {
	for _, tc := range []struct {
		name         string
		failureFirst bool
		priorReading bool
	}{
		{name: "receipt first", priorReading: true},
		{name: "backoff first", failureFirst: true, priorReading: true},
		{name: "backoff first without a prior reading", failureFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			ctx := t.Context()
			now := app.Now()
			app.Now = func() time.Time { return now.Add(-2 * time.Hour) }
			seedClaudeOAuth(t, app, endOfLifeClaudeCred(now, 3*24*time.Hour, mainToken))
			if code, out := captureStdout(t, func() int {
				return runCapture(ctx, app, commonOpts{Format: formatText, NoColor: true}, constants.ToolClaude, "main")
			}); code != constants.ExitOK {
				t.Fatalf("capture: %s", out)
			}
			capturedAt := app.Now()
			app.Now = func() time.Time { return now }
			cachePath := app.Paths.UsageCacheFile()
			if tc.priorReading {
				saveUsageCache(cachePath, usageCache{Entries: []usageEntry{{
					Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
					CapturedAt: capturedAt, ObservedAt: now.Add(-time.Hour), Windows: []usagelimit.Window{{
						ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 70, ResetsAt: now.Add(time.Hour),
					}},
				}}})
			}
			watchAt := now.Add(time.Second)
			receipt := usageEntry{
				Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
				CapturedAt: capturedAt, ObservedAt: watchAt, ResponseAt: watchAt, SnapshotAt: watchAt,
				Windows: []usagelimit.Window{
					{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)},
					{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 20, ResetsAt: time.Date(2026, 7, 8, 0, 0, 0, 0, time.UTC)},
				},
				providerResponse: true,
			}
			var listingErr error
			list := func() { _, _, listingErr = buildAccountItems(ctx, app, constants.ToolClaude) }
			// A legacy watch can have a response in flight without the Claude acquisition lock.
			publishLegacyReceipt := func() {
				base, readable := loadUsageCache(cachePath)
				if !readable {
					t.Error("legacy watch could not read the cache before its request")
					return
				}
				if tc.failureFirst {
					list()
					cache, _ := loadUsageCache(cachePath)
					entry, _ := cache.byAccount(constants.ToolClaude, "main")
					if entry.ProbedAt == nil || !entry.ProbedAt.Equal(now) {
						t.Error("listing did not publish its backoff before the legacy receipt")
					}
				}
				commitUsageCache(cachePath, base.Entries, []usageEntry{receipt})
			}
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests++
				if !tc.failureFirst {
					publishLegacyReceipt()
				}
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
			})}
			if tc.failureFirst {
				publishLegacyReceipt()
			} else {
				list()
			}
			if listingErr != nil || requests != 1 {
				t.Fatalf("listing requests=%d, error=%v", requests, listingErr)
			}
			cache, readable := loadUsageCache(cachePath)
			entry, found := cache.byAccount(constants.ToolClaude, "main")
			if !readable || !found || !entry.ObservedAt.Equal(watchAt) || !entry.ResponseAt.IsZero() || !entry.SnapshotAt.IsZero() || entry.ClaudeCaptureVerified || entry.ProbedAt != nil {
				t.Fatalf("cache did not retain the legacy response as ordinary display: %+v", entry)
			}
			reader := testAppAtHome(app.Env.Home, nil)
			reader.Now = func() time.Time { return watchAt.Add(time.Minute) }
			rows, _, err := buildAccountItems(ctx, reader, constants.ToolClaude)
			if err != nil || len(rows) != 1 || rows[0].Usage == nil {
				t.Fatalf("next listing: %+v, %v", rows, err)
			}
			if got := usagelimit.Format(rows[0].Usage.Windows); got != "5h 10% · 7d 20%" {
				t.Fatalf("next listing windows = %q", got)
			}
		})
	}
}

// The original shared-home record and identical statusline callbacks retain
// the outgoing assignment. Changed windows follow the shared-home rule.
func TestSwitchKeepsTheSharedHomeReadingWithTheOutgoingAccount(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	now := time.Now().UTC()
	app.Now = func() time.Time { return now.Add(time.Minute) }
	ctx := context.Background()
	opts := commonOpts{Format: formatText, NoColor: true}
	seedClaude(t, app, mainToken, "main-uuid")
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture main: %s", out)
	}
	seedClaude(t, app, sideToken, "side-uuid")
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "side") }); code != constants.ExitOK {
		t.Fatalf("capture side: %s", out)
	}
	enrollClaudeManagedLogin(t, app, "side", "side")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(app.Env.Home, ".claude")
	path := filepath.Join(configDir, "usage-exact.json")
	deliver := func(used int, session string) {
		t.Helper()
		input := fmt.Appendf(nil, `{"session_id":%q,"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d},"seven_day":{"used_percentage":95,"resets_at":%d}}}`,
			session, used, now.Add(time.Hour).Unix(), now.Add(48*time.Hour).Unix())
		if _, err := captureClaudeStatusline(input, configDir, now); err != nil {
			t.Fatal(err)
		}
	}
	deliver(16, "initial-session")
	previous := now.Add(-time.Minute).Truncate(time.Second)
	if err := os.Chtimes(path, previous, previous); err != nil {
		t.Fatal(err)
	}
	beforeSwitch, found, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
	if err != nil || !found {
		t.Fatalf("load main: found=%t, err=%v", found, err)
	}
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
		CapturedAt: beforeSwitch.CapturedAt.Add(-time.Hour), ObservedAt: now,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, UsedPercent: 80, ResetsAt: now.Add(time.Hour)}},
	}}})

	if code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, "claude", "side") }); code != constants.ExitOK {
		t.Fatalf("switch: %s", out)
	}
	st, err = state.Load(app.Paths.StateFile())
	if err != nil || st.Active[constants.ToolClaude] != "side" {
		t.Fatalf("state = %+v, err = %v", st, err)
	}
	captured, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		t.Fatal(err)
	}
	main := toolAccount{constants.ToolClaude, "main"}
	side := toolAccount{constants.ToolClaude, "side"}

	deliver(16, "timer-followup")
	views := app.accountUsages(ctx, captured, st)
	if _, ok := views[side]; ok {
		t.Fatalf("side received the repeated pre-switch reading: %+v", views)
	}
	original := views[main]
	if got := usagelimit.Format(original.Windows); got != "5h 16% · 7d 95%" || !original.ObservedAt.Equal(previous) {
		t.Fatalf("main original reading = %q at %s", got, original.ObservedAt)
	}
	observation := original.report().Observation
	if observation == nil || observation.TimeBasis != constants.UsageTimeBasisUnknown || observation.At != "" {
		t.Fatalf("unexpected observation freshness: %+v", observation)
	}

	deliver(42, "changed-windows")
	views = app.accountUsages(ctx, captured, st)
	if got := usagelimit.Format(views[side].Windows); got != "5h 42% · 7d 95%" {
		t.Fatalf("side changed reading = %q", got)
	}
	if got := usagelimit.Format(views[main].Windows); got != "5h 16% · 7d 95%" {
		t.Fatalf("main cached reading = %q", got)
	}
}
