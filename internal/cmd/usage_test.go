package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestUsageStaysWithTheAccountThatWroteTheFile(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captured := []account.Account{
		{Tool: constants.ToolClaude, Name: "main"},
		{Tool: constants.ToolClaude, Name: "side"},
	}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	body := func(five, week int) string {
		return `{"schemaVersion":2,"fiveHour":{"usedPercent":` + strconv.Itoa(five) + `,"resetsAt":1800000000},"sevenDay":{"usedPercent":` + strconv.Itoa(week) + `,"resetsAt":1800003600}}`
	}
	writeFile(t, path, body(16, 95))

	views := app.accountUsages(ctx, captured, st)
	main := views[toolAccount{constants.ToolClaude, "main"}]
	if main.Source != constants.UsageSourceLocal || usagelimit.Format(main.Windows) != "5h 16% · 7d 95%" {
		t.Fatalf("main = %+v (%s)", main, usagelimit.Format(main.Windows))
	}
	if _, ok := views[toolAccount{constants.ToolClaude, "side"}]; ok {
		t.Fatal("side must not take the shared home's file")
	}

	// Switching the active account does not rewrite the file, so the reading
	// stays with the account that owned it.
	st.Active[constants.ToolClaude] = "side"
	views = app.accountUsages(ctx, captured, st)
	if views[toolAccount{constants.ToolClaude, "main"}].Source != constants.UsageSourceLocal {
		t.Fatalf("unchanged file stays with main: %+v", views[toolAccount{constants.ToolClaude, "main"}])
	}
	if _, ok := views[toolAccount{constants.ToolClaude, "side"}]; ok {
		t.Fatal("side must not inherit main's unchanged file")
	}

	writeFile(t, path, body(3, 4))
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	views = app.accountUsages(ctx, captured, st)
	side := views[toolAccount{constants.ToolClaude, "side"}]
	if side.Source != constants.UsageSourceLocal || usagelimit.Format(side.Windows) != "5h 3% · 7d 4%" {
		t.Fatalf("rewritten file belongs to the active account: %+v (%s)", side, usagelimit.Format(side.Windows))
	}
	main = views[toolAccount{constants.ToolClaude, "main"}]
	if main.Source != constants.UsageSourceCache || usagelimit.Format(main.Windows) != "5h 16% · 7d 95%" {
		t.Fatalf("main keeps the previous reading: %+v (%s)", main, usagelimit.Format(main.Windows))
	}
}

// seedActiveClaudeMain captures claude/main and records it active, from a
// temporary working directory: bare ls resolves places from cwd, so a listing
// test must stay off the real checkout.
func seedActiveClaudeMain(t *testing.T) (*App, context.Context) {
	t.Helper()
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	seedClaude(t, app, mainToken, "main-uuid")
	if code, out := captureStdout(t, func() int {
		return runCapture(ctx, app, commonOpts{Format: formatText, NoColor: true}, "claude", "main")
	}); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	return app, ctx
}

func TestLsAndStatusShowLocalUsage(t *testing.T) {
	app, ctx := seedActiveClaudeMain(t)
	opts := commonOpts{Format: formatText, NoColor: true}
	writeFile(t, filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json"),
		`{"schemaVersion":2,"fiveHour":{"usedPercent":16,"resetsAt":1800000000},"sevenDay":{"usedPercent":95,"resetsAt":1800003600}}`)
	_, text := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	for _, want := range []string{"Subscription usage:", "5h", "7d", "16%", "95%"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ls missing %q:\n%s", want, text)
		}
	}
	code, out := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, `"source": "local"`) || !strings.Contains(out, `"id": "five_hour"`) {
		t.Fatalf("ls JSON missing usage: %s", out)
	}
	_, status := captureStdout(t, func() int { return runStatus(ctx, app, opts) })
	for _, report := range []string{text, status} {
		if !strings.Contains(report, "Subscription usage:") || !slices.ContainsFunc(strings.Split(report, "\n"), func(line string) bool {
			return strings.Contains(line, "16%") && strings.Contains(line, "95%")
		}) {
			t.Fatalf("expected one line with both windows:\n%s", report)
		}
	}
}

func TestListingRefreshesIncompleteOrStaleClaudeConfigUsage(t *testing.T) {
	chdirTemp(t)
	t.Setenv(constants.ClaudeSharedQuotaEnv, "")
	start := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	five, weekly := start.Add(4*time.Hour), start.Add(6*24*time.Hour)
	complete := fmt.Sprintf(`{"fiveHour":{"usedPercent":14,"resetsAt":%d},"sevenDay":{"usedPercent":41,"resetsAt":%d}}`, five.Unix(), weekly.Unix())
	const partial = `{"fiveHour":{"usedPercent":0}}`
	const localComplete = "5h 14% · 7d 41%"
	const remote = "5h 24% · 7d 42%"
	for _, tc := range []struct {
		name, input, want string
		age               time.Duration
		status, wantCalls int
		foreignCapture    bool
		partialResponse   bool
		elapsedResponse   bool
		wantSibling       bool
	}{
		{name: "fresh complete", input: complete, want: localComplete, age: time.Minute, status: http.StatusOK},
		{name: "stale complete", input: complete, want: remote, age: usageReadingTTL, status: http.StatusOK, wantCalls: 1},
		{name: "fresh partial undated", input: partial, want: remote, age: time.Minute, status: http.StatusOK, wantCalls: 1},
		{name: "current partial response", input: partial, want: "5h 24%", age: time.Minute, status: http.StatusOK, wantCalls: 1, partialResponse: true},
		{
			name: "first partial response keeps the local sibling", input: complete, want: "5h 24%", age: usageReadingTTL,
			status: http.StatusOK, wantCalls: 1, partialResponse: true, wantSibling: true,
		},
		{
			name: "first elapsed-only response suppresses the old weekly value", input: complete, want: "5h 14%", age: usageReadingTTL,
			status: http.StatusOK, wantCalls: 1, elapsedResponse: true,
		},
		{name: "failed refresh keeps local with cooldown", input: partial, want: "5h 0%", age: time.Minute, status: http.StatusServiceUnavailable, wantCalls: 1},
		{name: "foreign capture keeps local", input: partial, want: "5h 0%", age: time.Minute, status: http.StatusOK, foreignCapture: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			now := start
			app.Now = func() time.Time { return now }
			const tool, name = constants.ToolClaude, "side"
			ref := account.SecretRef(tool, name, credentialArtifactName(tool))
			if tc.foreignCapture {
				ref = account.SecretRef(tool, "alt", credentialArtifactName(tool))
			}
			saveQuotaWatchClaudeCapture(t, app, name, ref)
			saved := fmt.Appendf(nil, `{"accessToken":%q,"expiresAt":%d}`, quotaTokenCanary, start.Add(time.Hour).UnixMilli())
			if err := testBackend(t, app).Set(t.Context(), ref, saved); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
			writeFile(t, path, tc.input)
			observed := start.Add(time.Minute)
			if err := os.Chtimes(path, observed, observed); err != nil {
				t.Fatal(err)
			}
			now = observed.Add(tc.age)
			if tc.foreignCapture {
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
					Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: start, ObservedAt: now,
					Windows: []usagelimit.Window{
						{ID: constants.UsageWindowFiveHour, UsedPercent: 24, Minutes: 300, ResetsAt: five},
						{ID: constants.UsageWindowSevenDay, UsedPercent: 42, Minutes: 10080, ResetsAt: weekly},
					},
				}}})
			}
			calls := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				now = now.Add(time.Second)
				if req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
					t.Error("listing did not use the registered Claude capture")
				}
				body := fmt.Sprintf(`{"five_hour":{"utilization":24,"resets_at":%q},"seven_day":{"utilization":42,"resets_at":%q}}`,
					five.Format(time.RFC3339), weekly.Format(time.RFC3339))
				switch {
				case tc.partialResponse:
					body = quotaResponse(tool, 24, five, false)
				case tc.elapsedResponse:
					body = fmt.Sprintf(`{"seven_day":{"utilization":42,"resets_at":%q}}`, start.Add(5*time.Minute).Format(time.RFC3339))
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			check := func(wantAt time.Time) {
				t.Helper()
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), false, false)
				if err != nil || len(items) != 1 || items[0].Usage == nil {
					t.Fatalf("listing did not return account usage: rows=%d error=%v", len(items), err)
				}
				if got := usagelimit.Format(items[0].Usage.Windows); got != tc.want || calls != tc.wantCalls {
					t.Fatalf("listing: %d requests and %q, want %d requests and %q", calls, got, tc.wantCalls, tc.want)
				}
				if tc.wantSibling {
					fallback := items[0].Usage.StatuslineFallback
					if fallback == nil || fallback.ID != constants.UsageWindowSevenDay ||
						fallback.UsedPercent != 41 || !fallback.ObservedAt.Equal(observed) {
						t.Fatalf("partial response lost the account-owned weekly reading: %+v", fallback)
					}
				}
				if tc.elapsedResponse {
					periods := items[0].QuotaPreviousPeriods
					if len(periods) != 1 || periods[0].Window.ID != constants.UsageWindowSevenDay ||
						!periods[0].Window.ResetsAt.Equal(start.Add(5*time.Minute)) {
						t.Fatalf("elapsed response lost its weekly reset: %+v", periods)
					}
				}
				if got := items[0].Usage.readingAt(); !got.Equal(wantAt) {
					t.Fatalf("listing changed observation time to %s, want %s", got, wantAt)
				}
				if tc.want != remote && !tc.partialResponse {
					return
				}
				list, err := app.listQuotaAccounts(t.Context(), tool, false)
				if err != nil || len(list.Accounts) != 1 || !list.Accounts[0].ObservedAt.Equal(wantAt) ||
					!slices.EqualFunc(list.Accounts[0].Windows, items[0].Usage.Windows, func(a quotaAccountWindow, b usagelimit.Window) bool {
						return a.ID == b.ID && a.UsedPercent == b.UsedPercent && a.ResetsAt.Equal(b.ResetsAt)
					}) {
					t.Fatalf("quota list did not keep the listing's reading: %+v, %v", list, err)
				}
			}
			wantAt := observed
			if tc.want == remote || tc.partialResponse {
				wantAt = now.Add(time.Second)
			}
			check(wantAt)
			now = now.Add(time.Minute)
			check(wantAt)
			if tc.age >= usageReadingTTL && tc.want == remote {
				now = wantAt.Add(usageReadingTTL)
				tc.status = http.StatusServiceUnavailable
				tc.wantCalls++
				check(wantAt)
			}
		})
	}
}

func TestListingKeepsComplementaryClaudeQuotaWithoutSDK(t *testing.T) {
	chdirTemp(t)
	const tool, name = constants.ToolClaude, "side"
	start := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	five := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 24, ResetsAt: start.Add(4 * time.Hour)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 42, ResetsAt: start.Add(6 * 24 * time.Hour)}
	for _, tc := range []struct {
		name, local        string
		saved, localWindow usagelimit.Window
		localAfterReceipt  bool
		weeklyResetSeen    bool
	}{
		{"newer local five-hour window", "fiveHour", weekly, five, true, false},
		{"newer saved five-hour window", "sevenDay", five, weekly, false, false},
		{"saved response marked the week elapsed", "sevenDay", five, weekly, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = func() time.Time { return start }
			saveQuotaWatchClaudeCapture(t, app, name, account.SecretRef(tool, name, credentialArtifactName(tool)))
			receiptAt := start.Add(2 * time.Minute)
			localAt := start.Add(time.Minute)
			if tc.localAfterReceipt {
				localAt = start.Add(3 * time.Minute)
			}
			path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
			writeFile(t, path, fmt.Sprintf(`{%q:{"usedPercent":%v,"resetsAt":%d}}`, tc.local, tc.localWindow.UsedPercent, tc.localWindow.ResetsAt.Unix()))
			if err := os.Chtimes(path, localAt, localAt); err != nil {
				t.Fatal(err)
			}
			entry := usageEntry{
				Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: start,
				ObservedAt: receiptAt, ResponseAt: receiptAt, SnapshotAt: receiptAt, ClaudeCaptureVerified: true,
				Windows: []usagelimit.Window{tc.saved},
			}
			if tc.weeklyResetSeen {
				elapsed := weekly
				elapsed.ResetsAt = receiptAt
				entry.recordClaudePreviousPeriods(usageEntry{}, []usagelimit.Window{five, elapsed})
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			app.Now = func() time.Time { return start.Add(5 * time.Minute) }
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("existing attributed evidence should require no provider request")
				return nil, errors.New("unexpected provider request")
			})}
			for _, cachedOnly := range []bool{false, true} {
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), cachedOnly, false)
				if err != nil || len(items) != 1 || items[0].Usage == nil || usagelimit.Format(items[0].Usage.Windows) != "5h 24%" {
					t.Fatalf("cached-only=%v: rows=%+v err=%v", cachedOnly, items, err)
				}
				row := items[0]
				if tc.localAfterReceipt {
					want := []quotaPreviousPeriod{{Window: weekly, ObservedAt: receiptAt}}
					if !slices.Equal(row.QuotaPreviousPeriods, want) {
						t.Fatalf("cached-only=%v: saved weekly window was lost: %+v", cachedOnly, row.QuotaPreviousPeriods)
					}
				} else if f := row.Usage.StatuslineFallback; tc.weeklyResetSeen {
					if f != nil || len(row.QuotaPreviousPeriods) != 1 || !row.QuotaPreviousPeriods[0].Window.ResetsAt.Equal(receiptAt) {
						t.Fatalf("cached-only=%v: a verified reset should suppress the local weekly window: %+v", cachedOnly, row)
					}
				} else if f == nil || f.Window != weekly || !f.ObservedAt.Equal(localAt) {
					t.Fatalf("cached-only=%v: local weekly window was lost: %+v", cachedOnly, f)
				}
			}
		})
	}
}

func TestListingReconcilesOwnedConfigQuotaWithVerifiedPeriods(t *testing.T) {
	chdirTemp(t)
	const tool, name = constants.ToolClaude, "side"
	start := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	receivedAt, now := start.Add(2*time.Minute), start.Add(5*time.Minute)
	five := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 24, ResetsAt: start.Add(4 * time.Hour)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 42, ResetsAt: start.Add(6 * 24 * time.Hour)}
	newerWeek := weekly
	newerWeek.UsedPercent = 49
	expiredFive := five
	expiredFive.ResetsAt = start.Add(time.Minute)
	expiredWeek := weekly
	expiredWeek.ResetsAt = start.Add(time.Minute)
	laterReset := weekly
	laterReset.ResetsAt = start.Add(3 * time.Minute)
	previousWeek := weekly
	previousWeek.ResetsAt = receivedAt.Add(-15 * time.Second)
	laterPeriod := weekly
	laterPeriod.UsedPercent, laterPeriod.ResetsAt = 50, weekly.ResetsAt.Add(time.Hour)
	lowerLaterPeriod := laterPeriod
	lowerLaterPeriod.UsedPercent = 3
	earlyShapedWeek := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, ResetsAt: start.Add(7*24*time.Hour + time.Minute)}
	// The 2026-12-16 observation: a provider reset 1.002663 s after the
	// record's whole-second reset of the same period.
	offsetLowerWeek := weekly
	offsetLowerWeek.UsedPercent, offsetLowerWeek.ResetsAt = 41, weekly.ResetsAt.Add(1002663*time.Microsecond)
	earlierLowerWeek := offsetLowerWeek
	earlierLowerWeek.ResetsAt = weekly.ResetsAt.Add(-1200 * time.Millisecond)

	for _, tc := range []struct {
		name        string
		localAt     time.Time
		local       []usagelimit.Window
		received    []usagelimit.Window
		wantCurrent []usagelimit.Window
		wantPeriod  *quotaPreviousPeriod
		wantSibling *usagelimit.Window
		priorWeekly *usagelimit.Window
		// wantEarly: the local weekly reading is an unconfirmed early reset;
		// wantCompared: it is a statusline_conflict from that comparison.
		wantEarly, wantCompared bool
	}{
		{
			name: "newer verified week replaces only the weekly slot of a complete local reading", localAt: start.Add(time.Minute),
			local: []usagelimit.Window{five, weekly}, received: []usagelimit.Window{newerWeek},
			wantCurrent: []usagelimit.Window{newerWeek}, wantSibling: &five,
		},
		{
			name: "newer explicit provider reset replaces complete local usage", localAt: start.Add(time.Minute),
			local: []usagelimit.Window{five, weekly}, received: []usagelimit.Window{five, expiredWeek},
			wantCurrent: []usagelimit.Window{five}, wantPeriod: &quotaPreviousPeriod{Window: expiredWeek, ObservedAt: receivedAt},
		},
		{
			name: "elapsed-only response clears only its window", localAt: start.Add(time.Minute),
			local: []usagelimit.Window{five, weekly}, received: []usagelimit.Window{expiredWeek},
			wantCurrent: []usagelimit.Window{five}, wantPeriod: &quotaPreviousPeriod{Window: expiredWeek, ObservedAt: receivedAt},
		},
		{
			name: "first elapsed five-hour file retains the verified weekly period", localAt: start.Add(3 * time.Minute),
			local: []usagelimit.Window{expiredFive}, received: []usagelimit.Window{weekly},
			wantPeriod: &quotaPreviousPeriod{Window: weekly, ObservedAt: receivedAt},
		},
		{
			name:    "local weekly reset supersedes a provider reading taken before that reset",
			localAt: start.Add(4 * time.Minute),
			local:   []usagelimit.Window{laterReset}, received: []usagelimit.Window{weekly},
		},
		{
			name: "first elapsed local record retains previously verified new weekly period", localAt: start.Add(3 * time.Minute),
			local: []usagelimit.Window{expiredWeek}, received: []usagelimit.Window{weekly},
			wantPeriod: &quotaPreviousPeriod{Window: weekly, ObservedAt: receivedAt},
		},
		{
			name: "provider omission does not turn an earlier observation into a reset", localAt: start.Add(time.Minute),
			local: []usagelimit.Window{five, weekly}, received: []usagelimit.Window{five},
			wantCurrent: []usagelimit.Window{five}, wantSibling: &weekly, priorWeekly: &laterReset,
		},
		{
			name: "partial response keeps a prior weekly reset after its deadline", localAt: start.Add(time.Minute),
			local: []usagelimit.Window{five}, received: []usagelimit.Window{five},
			wantCurrent: []usagelimit.Window{five}, priorWeekly: &previousWeek,
			wantPeriod: &quotaPreviousPeriod{Window: previousWeek, ObservedAt: receivedAt.Add(-30 * time.Second)},
		},
		{
			name: "later local reading keeps the verified elapsed reset of the same window", localAt: start.Add(4 * time.Minute),
			local: []usagelimit.Window{laterReset}, received: []usagelimit.Window{laterReset},
			wantPeriod: &quotaPreviousPeriod{Window: laterReset, ObservedAt: receivedAt},
		},
		{
			name: "cached provider reading keeps its reset when it reaches its deadline", localAt: start.Add(time.Minute),
			local: []usagelimit.Window{laterReset}, received: []usagelimit.Window{five, laterReset},
			wantCurrent: []usagelimit.Window{five},
			wantPeriod:  &quotaPreviousPeriod{Window: laterReset, ObservedAt: receivedAt},
		},
		{
			// PRODUCT.md § Early provider resets: a receipt made after the new
			// period began rejects it, and the newer five-hour value stays.
			name: "receipt after the new period began rejects a local early reset", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, {ID: constants.UsageWindowSevenDay, Minutes: 10080, ResetsAt: start.Add(7*24*time.Hour + time.Minute)}},
			received: []usagelimit.Window{weekly}, wantCurrent: []usagelimit.Window{weekly}, wantSibling: &five,
		},
		{
			// An older receipt with less usage than the newer local reading
			// leaves the window unknown (PRODUCT.md § Early provider resets).
			name: "older lower receipt of a later period leaves the newer higher reading unknown", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, weekly},
			received: []usagelimit.Window{lowerLaterPeriod}, wantCurrent: []usagelimit.Window{five}, wantCompared: true,
		},
		{
			name: "older lower receipt 1.0026 s after the local reset is the same period", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, weekly},
			received: []usagelimit.Window{offsetLowerWeek}, wantCurrent: []usagelimit.Window{five, weekly},
		},
		{
			name: "older lower receipt 1.2 s before the local reset is the same period", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, weekly},
			received: []usagelimit.Window{earlierLowerWeek}, wantCurrent: []usagelimit.Window{five, weekly},
		},
		{
			name: "receipt of a later period rejects a local reading of the ended one", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, weekly},
			received: []usagelimit.Window{laterPeriod}, wantCurrent: []usagelimit.Window{laterPeriod}, wantSibling: &five,
		},
		{
			// Once the receipt's reset has passed, a later local reset is an
			// ordinary rollover (PRODUCT.md § Early provider resets).
			name: "local early-shaped weekly reset after the receipt's reset passed", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, earlyShapedWeek},
			received: []usagelimit.Window{laterReset}, wantCurrent: []usagelimit.Window{five, earlyShapedWeek},
		},
		{
			// PRODUCT.md § Early provider resets.
			name: "newer local early weekly reset stays unconfirmed", localAt: start.Add(4 * time.Minute),
			local:    []usagelimit.Window{five, {ID: constants.UsageWindowSevenDay, Minutes: 10080, ResetsAt: start.Add(7*24*time.Hour + 3*time.Minute)}},
			received: []usagelimit.Window{weekly}, wantCurrent: []usagelimit.Window{five}, wantEarly: true,
		},
		{
			name: "pre-capture local weekly record cannot supplement a new capture", localAt: start.Add(-time.Minute),
			local: []usagelimit.Window{weekly}, received: []usagelimit.Window{five},
			wantCurrent: []usagelimit.Window{five},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = func() time.Time { return start }
			saveQuotaWatchClaudeCapture(t, app, name, account.SecretRef(tool, name, credentialArtifactName(tool)))

			windows := make(map[string]map[string]any, len(tc.local))
			windowNames := map[string]string{constants.UsageWindowFiveHour: "fiveHour", constants.UsageWindowSevenDay: "sevenDay"}
			for _, window := range tc.local {
				windows[windowNames[window.ID]] = map[string]any{"usedPercent": window.UsedPercent, "resetsAt": window.ResetsAt.Unix()}
			}
			raw, err := json.Marshal(windows)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
			writeFile(t, path, string(raw))
			if err := os.Chtimes(path, tc.localAt, tc.localAt); err != nil {
				t.Fatal(err)
			}

			entry := usageEntry{
				Tool: tool, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: start,
				ObservedAt: receivedAt, ResponseAt: receivedAt, SnapshotAt: receivedAt, ClaudeCaptureVerified: true,
				Windows: usagelimit.Fresh(tc.received, receivedAt),
			}
			var prior usageEntry
			if tc.priorWeekly != nil {
				prior = entry
				prior.ObservedAt = receivedAt.Add(-30 * time.Second)
				prior.ResponseAt, prior.SnapshotAt = prior.ObservedAt, prior.ObservedAt
				prior.Windows = []usagelimit.Window{*tc.priorWeekly}
			}
			entry.recordClaudePreviousPeriods(prior, tc.received)
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			app.Now = func() time.Time { return now }
			for _, cachedOnly := range []bool{true, false, true} {
				items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, tool, app.readState(), cachedOnly, false)
				if err != nil || len(items) != 1 {
					t.Fatalf("cached-only=%v: rows=%+v err=%v", cachedOnly, items, err)
				}
				row := items[0]
				if early := row.Usage != nil && slices.ContainsFunc(row.Usage.Conflicts, func(c usagelimit.WindowConflict) bool {
					return c.Reason == constants.QuotaEarlyResetUnconfirmed
				}); early != tc.wantEarly {
					t.Fatalf("cached-only=%v: early reset %v, want %v: %+v", cachedOnly, early, tc.wantEarly, row.Usage)
				}
				if compared := row.Usage != nil && slices.ContainsFunc(row.Usage.Conflicts, func(c usagelimit.WindowConflict) bool {
					return c.Reason == constants.QuotaStatuslineConflict && c.ID == constants.UsageWindowSevenDay
				}); compared != tc.wantCompared {
					t.Fatalf("cached-only=%v: compared conflict %v, want %v: %+v", cachedOnly, compared, tc.wantCompared, row.Usage)
				}
				var current []usagelimit.Window
				var sibling *statuslineFallback
				if row.Usage != nil {
					current, sibling = row.Usage.Windows, row.Usage.StatuslineFallback
				}
				if tc.wantSibling == nil && sibling != nil || tc.wantSibling != nil &&
					(sibling == nil || sibling.Window != *tc.wantSibling || !sibling.ObservedAt.Equal(tc.localAt)) {
					t.Fatalf("cached-only=%v: unexpected local fallback %+v, want %+v at %s", cachedOnly, sibling, tc.wantSibling, tc.localAt)
				}
				var wantPrevious []quotaPreviousPeriod
				if tc.wantPeriod != nil {
					wantPrevious = []quotaPreviousPeriod{*tc.wantPeriod}
				}
				if !slices.Equal(current, tc.wantCurrent) || !slices.Equal(row.QuotaPreviousPeriods, wantPrevious) {
					t.Fatalf("cached-only=%v: current=%+v previous=%+v; want current=%+v previous=%+v",
						cachedOnly, current, row.QuotaPreviousPeriods, tc.wantCurrent, wantPrevious)
				}
			}
		})
	}
}

// A remembered reading (the usage cache in the shape the listing writes it,
// observed_at with nanoseconds) older than ten minutes shows its age with or
// without --full, and --json is byte-identical with and without it.
func TestListingsShowTheRememberedReadingAge(t *testing.T) {
	withLocalTimezone(t, time.UTC)
	app, ctx := seedActiveClaudeMain(t)
	// app.Now() is 2026-06-11T01:23:45Z. The report truncates observed_at to
	// seconds, so the reading is 22h13m30s old; the five-hour window has
	// already reset and the seven-day one resets in 4d8h36m.
	writeFile(t, app.Paths.UsageCacheFile(), `{
  "schema_version": 1,
  "entries": [
    {
      "tool": "claude",
      "account": "main",
      "origin": "remote",
      "observed_at": "2026-06-10T03:10:15.123456789Z",
      "windows": [
        {"id": "five_hour", "used_percent": 90, "resets_at": "2026-06-10T05:00:00Z", "minutes": 300},
        {"id": "seven_day", "used_percent": 23, "resets_at": "2026-06-15T10:00:00Z", "minutes": 10080}
      ]
    }
  ]
}
`)
	text := func(full bool) commonOpts { return commonOpts{Format: formatText, NoColor: true, Full: full} }
	listings := map[string]func(commonOpts) int{
		"ls":       func(o commonOpts) int { return runLs(ctx, app, o) },
		"accounts": func(o commonOpts) int { return runAccounts(ctx, app, o) },
		"status":   func(o commonOpts) int { return runStatus(ctx, app, o) },
	}
	for name, run := range listings {
		prefix := "claude main"
		if name != "status" {
			prefix += " *"
		}
		for _, full := range []bool{false, true} {
			expected := prefix + " - 23% (4d8h) 22h13m ago"
			if full {
				expected = prefix + " - 23% (4d8h, 2026-06-15 Mon 10:00 +00:00) 22h13m ago"
			}
			code, out := captureStdout(t, func() int { return run(text(full)) })
			mustExit(t, constants.ExitOK, code, out)
			if !strings.Contains(strings.Join(strings.Fields(out), " "), expected) ||
				strings.Count(out, " ago") != 1 || strings.Contains(out, "90%") || strings.Contains(out, "\x1b[") {
				t.Fatalf("%s --full=%t, expected %q:\n%s", name, full, expected, out)
			}
		}
	}

	for name, run := range listings {
		code, plainJSON := captureStdout(t, func() int { return run(commonOpts{Format: formatJSON}) })
		mustExit(t, constants.ExitOK, code, plainJSON)
		code, fullJSON := captureStdout(t, func() int { return run(commonOpts{Format: formatJSON, Full: true}) })
		mustExit(t, constants.ExitOK, code, fullJSON)
		if plainJSON != fullJSON {
			t.Fatalf("%s --json changed under --full:\n%s\n---\n%s", name, plainJSON, fullJSON)
		}
		if !strings.Contains(plainJSON, `"observed_at": "2026-06-10T03:10:15Z"`) || strings.Contains(plainJSON, "ago") {
			t.Fatalf("%s --json:\n%s", name, plainJSON)
		}
	}

	l10ntest.UseJapanese(t)
	code, out := captureStdout(t, func() int { return runLs(ctx, app, text(true)) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(strings.Join(strings.Fields(out), " "), "claude main * - 23% (4d8h, 2026-06-15 月 10:00 +00:00) 22h13m 前") {
		t.Fatalf("ja ls --full:\n%s", out)
	}
}

func TestCodexLocalUsageAgeUsesRecordTimeWithoutChangingLegacyJSON(t *testing.T) {
	app := testApp(t, nil)
	_, st := seedVetoCodex(t, app, "", "")
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	now := app.Now()
	recorded := now.Add(-32*time.Minute - 123*time.Nanosecond)
	fileUpdated := now.Add(-time.Minute)
	rollout := filepath.Join(sharedCodexHome(app), "sessions", "rollout-time.jsonl")
	line := `{"timestamp":"` + recorded.UTC().Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":1800000000}}}}`
	writeFile(t, rollout, line+"\n"+`{"type":"event_msg","payload":{"type":"warning"}}`+"\n")
	if err := os.Chtimes(rollout, fileUpdated, fileUpdated); err != nil {
		t.Fatal(err)
	}
	run := func(format string) string {
		t.Helper()
		code, out := captureStdout(t, func() int {
			return runLs(context.Background(), app, commonOpts{Format: format, NoColor: true})
		})
		mustExit(t, constants.ExitOK, code, out)
		return out
	}
	t.Setenv(constants.UsageRecordedAtEnv, "")
	if text := run(formatText); !strings.Contains(text, "32m ago") {
		t.Fatalf("listing did not use the quota record's age: %s", text)
	}
	legacy := run(formatJSON)
	if strings.Contains(legacy, "recorded_at") || !strings.Contains(legacy, fileUpdated.UTC().Format(time.RFC3339)) {
		t.Fatalf("default JSON did not preserve the file timestamp: %s", legacy)
	}
	t.Setenv(constants.UsageRecordedAtEnv, "1")
	enriched := run(formatJSON)
	if !strings.Contains(enriched, `"recorded_at": "`+recorded.UTC().Format(time.RFC3339Nano)+`"`) ||
		!strings.Contains(enriched, fileUpdated.UTC().Format(time.RFC3339)) || strings.Contains(enriched, `"time_basis": "client_response"`) {
		t.Fatalf("opt-in JSON did not separate the two time sources: %s", enriched)
	}
	if err := os.Remove(rollout); err != nil {
		t.Fatal(err)
	}
	if text := run(formatText); !strings.Contains(text, "32m ago") {
		t.Fatalf("cache replay did not use the quota record's age: %s", text)
	}
	replayed := run(formatJSON)
	if !strings.Contains(replayed, `"recorded_at": "`+recorded.UTC().Format(time.RFC3339Nano)+`"`) ||
		!strings.Contains(replayed, fileUpdated.UTC().Format(time.RFC3339)) ||
		!strings.Contains(replayed, `"delivery": "cache_replay"`) || !strings.Contains(replayed, `"time_basis": "unknown"`) ||
		strings.Contains(replayed, `"at":`) || strings.Contains(replayed, `"app_server_received_at"`) {
		t.Fatalf("opt-in replay did not preserve the two time sources: %s", replayed)
	}
	t.Setenv(constants.UsageRecordedAtEnv, "")
	if legacyReplay := run(formatJSON); strings.Contains(legacyReplay, "recorded_at") ||
		!strings.Contains(legacyReplay, fileUpdated.UTC().Format(time.RFC3339)) {
		t.Fatalf("default replay JSON did not preserve the file timestamp: %s", legacyReplay)
	}
	t.Setenv(constants.UsageRecordedAtEnv, "1")
	future := now.Add(time.Minute)
	futureFile := future.Add(time.Minute)
	writeFile(t, rollout, strings.Replace(line, recorded.UTC().Format(time.RFC3339Nano), future.UTC().Format(time.RFC3339Nano), 1)+"\n")
	if err := os.Chtimes(rollout, futureFile, futureFile); err != nil {
		t.Fatal(err)
	}
	if report := run(formatJSON); strings.Contains(report, "recorded_at") ||
		!strings.Contains(report, futureFile.UTC().Format(time.RFC3339)) || !strings.Contains(report, `"used_percent": 42`) {
		t.Fatalf("future recording time changed available quota or JSON metadata: %s", report)
	}
	if cache := readFile(t, app.Paths.UsageCacheFile()); strings.Contains(cache, "recorded_at") {
		t.Fatalf("future recording time was persisted: %s", cache)
	}
}

func TestCodexUsageReplayOmitsUnusableRecordingTime(t *testing.T) {
	t.Setenv(constants.UsageRecordedAtEnv, "1")
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	recent, future := now.Add(-time.Minute), now.Add(time.Minute)
	for _, tc := range []struct {
		name, tool, origin, timestamp string
		modifiedAt                    time.Time
	}{
		{"malformed", constants.ToolCodex, constants.UsageOriginLocal, "missing time", recent},
		{"after file update", constants.ToolCodex, constants.UsageOriginLocal, now.Format(time.RFC3339Nano), recent},
		{"after projection time", constants.ToolCodex, constants.UsageOriginLocal, future.Format(time.RFC3339Nano), future},
		{"remote", constants.ToolCodex, constants.UsageOriginRemote, recent.Format(time.RFC3339Nano), recent},
		{"other tool", constants.ToolClaude, constants.UsageOriginLocal, recent.Format(time.RFC3339Nano), recent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			windows := []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 42, ResetsAt: future}}
			entry := usageEntry{
				Tool: tc.tool, Origin: tc.origin, SourcePath: "rollout.jsonl",
				ObservedAt: now, ModTimeUnix: tc.modifiedAt.UnixNano(), RecordedAt: rolloutTimestamp(tc.timestamp), Windows: windows,
			}
			report := cachedUsageView(entry, windows, now).report()
			if report == nil || len(report.Windows) != 1 || report.Windows[0].UsedPercent != 42 ||
				report.ObservedAt != now.Format(time.RFC3339) || report.Observation == nil || report.Observation.RecordedAt != "" {
				t.Fatalf("invalid optional time changed replay evidence: %+v", report)
			}
		})
	}
}

func TestMalformedOptionalRolloutTimeKeepsCachedWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-cache.json")
	writeFile(t, path, `{"schema_version":1,"entries":[{"tool":"codex","account":"main","origin":"local",
		"source_path":"rollout.jsonl","mod_time_unix":1781141025000000000,
		"observed_at":"2026-06-11T01:23:45Z","recorded_at":{"bad":true},
		"windows":[{"id":"five_hour","used_percent":13,"minutes":300,"resets_at":"2026-06-11T02:23:45Z"}]}]}`)
	cache, ok := loadUsageCache(path)
	if !ok || len(cache.Entries) != 1 || len(cache.Entries[0].Windows) != 1 ||
		cache.Entries[0].Windows[0].UsedPercent != 13 || cache.Entries[0].RecordedAt != "" {
		t.Fatalf("invalid recording time changed cached windows: readable=%t, entries=%+v", ok, cache.Entries)
	}
}

func TestQuotaRollbackOmitsFutureRolloutTime(t *testing.T) {
	t.Setenv(constants.UsageRecordedAtEnv, "1")
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	entry := usageEntry{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginLocal,
		SourcePath: "rollout.jsonl", ModTimeUnix: now.UnixNano(), ObservedAt: now,
		RecordedAt: rolloutTimestamp(now.Format(time.RFC3339Nano)),
		Windows:    []usagelimit.Window{{ID: constants.UsageWindowFiveHour, UsedPercent: 13, ResetsAt: now.Add(time.Hour)}},
	}
	cached := cachedUsageView(entry, entry.Windows, now).report()
	direct := usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
		ObservedAt: now, RecordedAt: now, Windows: entry.Windows,
	}.report()
	rolledBack := now.Add(-time.Second)
	for _, tc := range []struct {
		name  string
		usage *usageJSON
		state string
	}{
		{"cached", cached, string(constants.QuotaCacheReplay)},
		{"direct", direct, string(constants.QuotaAvailable)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []accountItem{{Usage: tc.usage}}
			finishAccountQuota(rows, rolledBack)
			checkRolloutAfterRollback(t, rows[0].Usage, tc.usage)

			row := quotaAccount{Tool: constants.ToolCodex, State: constants.QuotaWatchState(tc.state), Usage: tc.usage}
			rolledBackRow := row
			rolledBackRow.discardFutureQuotaReplay(rolledBack)
			checkRolloutAfterRollback(t, rolledBackRow.Usage, tc.usage)
			if rolledBackRow.State != constants.QuotaWatchState(tc.state) {
				t.Fatalf("rollback changed usage state: %s", rolledBackRow.State)
			}

			ticks := make(chan time.Time)
			close(ticks)
			code, out := captureStdout(t, func() int {
				return runQuotaStream(t.Context(), commonOpts{Format: formatJSON}, ticks, nil, nil, false,
					func(func(quotaSnapshot) error) (quotaSnapshot, error) {
						return quotaSnapshot{ObservedAt: rolledBack, Accounts: []quotaAccount{row}}, nil
					})
			})
			var snapshot quotaSnapshot
			if err := json.Unmarshal([]byte(out), &snapshot); code != constants.ExitOK || err != nil || len(snapshot.Accounts) != 1 {
				t.Fatalf("watch = exit %d, parse %v, output %s", code, err, out)
			}
			checkRolloutAfterRollback(t, snapshot.Accounts[0].Usage, tc.usage)
			if tc.usage.Observation.RecordedAt == "" {
				t.Fatal("rollback changed the original projection")
			}
		})
	}
}

func checkRolloutAfterRollback(t *testing.T, replayed, original *usageJSON) {
	t.Helper()
	if replayed == nil || replayed.ObservedAt != original.ObservedAt || replayed.Observation == nil ||
		replayed.Observation.RecordedAt != "" || !replayed.recordedAt.IsZero() || !sameUsageWindows(replayed.Windows, original.Windows) {
		t.Fatalf("rollback changed available windows or exposed a future event time: %+v", replayed)
	}
}

func TestUsageIsolatedHomeBelongsToThatAccount(t *testing.T) {
	app := testApp(t, nil)
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "side"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":7,"resetsAt":1800000000}}`)
	views := app.accountUsages(context.Background(), []account.Account{
		{Tool: constants.ToolClaude, Name: "main"},
		{Tool: constants.ToolClaude, Name: "side"},
	}, st)
	side := views[toolAccount{constants.ToolClaude, "side"}]
	if side.Source != constants.UsageSourceLocal || usagelimit.Format(side.Windows) != "5h 7%" {
		t.Fatalf("side = %+v (%s)", side, usagelimit.Format(side.Windows))
	}
	if _, ok := views[toolAccount{constants.ToolClaude, "main"}]; ok {
		t.Fatal("main must not receive side's isolated home")
	}
}

func TestUsageProbeDoesNotLeakTheTokenAndUsesTheCache(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText, NoColor: true}
	const canary = "sk-ant-oat01-USAGE-CANARY-zzzz"
	seedClaudeOAuth(t, app, `{"accessToken":"`+canary+`","refreshToken":"refresh-LEAK-CANARY","expiresAt":1800000000000}`)
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	var hits int
	app.usageClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits++
		if r.URL.Host != "api.anthropic.com" {
			t.Errorf("host = %s", r.URL.Host)
		}
		if !strings.Contains(r.Header.Get("Authorization"), canary) {
			t.Error("probe did not present the access token")
		}
		body := `{"five_hour":{"utilization":10,"resets_at":"2026-07-01T00:00:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-07-08T00:00:00Z"}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
	code, out := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
	listed := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(listed, "claude main * 10% (19d22h) 20% (26d22h)") {
		t.Fatalf("ls missing the probed windows:\n%s", out)
	}
	if strings.Contains(out, canary) || strings.Contains(out, "refresh-LEAK-CANARY") {
		t.Fatalf("listing leaked a token:\n%s", out)
	}
	cache, err := os.ReadFile(app.Paths.UsageCacheFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cache), canary) || strings.Contains(string(cache), "refresh-LEAK") {
		t.Fatalf("cache leaked a token: %s", cache)
	}
	code, out = captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 {
		t.Fatalf("a fresh cache must not probe again, hits = %d", hits)
	}
}

func TestCommitUsageCacheMergesIndependentChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-cache.json")
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	entry := func(name string, observed time.Time) usageEntry {
		return usageEntry{Tool: constants.ToolClaude, Account: name, ObservedAt: observed}
	}
	later := now.Add(time.Minute)
	base := []usageEntry{entry("main", now), entry("side", now), entry("alt", now)}
	newMain := entry("main", later)
	newAlt := entry("alt", later)
	newBeta := entry("beta", later)
	saveUsageCache(path, usageCache{Entries: []usageEntry{newMain, entry("side", now), entry("alt", now), newBeta}})

	// The projection removes main and side, and updates alt from the older cache.
	commitUsageCache(path, base, []usageEntry{newAlt})
	cache, readable := loadUsageCache(path)
	if !readable || len(cache.Entries) != 3 {
		t.Fatalf("written cache: %+v, readable=%t", cache, readable)
	}
	for _, want := range []usageEntry{newMain, newAlt, newBeta} {
		entry, found := cache.byAccount(want.Tool, want.Account)
		if !found || !entry.ObservedAt.Equal(want.ObservedAt) {
			t.Errorf("%s entry = %+v, want %s", want.Account, entry, want.ObservedAt)
		}
	}
}

func TestCommitUsageCacheKeepsConcurrentSharedFileOwner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage-cache.json")
	main := usageEntry{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginLocal,
		SourcePath: filepath.Join(dir, "rollout.jsonl"), ModTimeUnix: 1,
	}
	side := main
	side.Account = "side"
	alt := main
	alt.Account, alt.ModTimeUnix = "alt", 2

	commitUsageCache(path, nil, []usageEntry{main})
	commitUsageCache(path, nil, []usageEntry{side, alt})
	cache, readable := loadUsageCache(path)
	if !readable || len(cache.Entries) != 2 || cache.Entries[0].Account != "alt" || cache.Entries[1].Account != "main" {
		t.Fatalf("merged ownership: %+v, readable=%t", cache, readable)
	}

	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	newMain := main
	newMain.Windows = []usagelimit.Window{{ID: constants.UsageWindowFiveHour, UsedPercent: 45, ResetsAt: now.Add(time.Hour)}}
	commitUsageCache(path, cache.Entries, []usageEntry{newMain, alt})
	commitUsageCache(path, cache.Entries, []usageEntry{side, alt})
	cache, readable = loadUsageCache(path)
	if !readable || len(cache.Entries) != 2 || cache.Entries[0].Account != "alt" || cache.Entries[1].Account != "main" ||
		!sameUsageWindows(cache.Entries[1].Windows, newMain.Windows) {
		t.Fatalf("ownership after conflicting transfer: %+v, readable=%t", cache, readable)
	}

	backedOff := newMain
	backedOff.ProbedAt = &now
	commitUsageCache(path, cache.Entries, []usageEntry{backedOff, alt})
	commitUsageCache(path, cache.Entries, []usageEntry{side, alt})
	cache, readable = loadUsageCache(path)
	if !readable || len(cache.Entries) != 2 || cache.Entries[0].Account != "alt" || cache.Entries[1].Account != "side" {
		t.Fatalf("updated ownership: %+v, readable=%t", cache, readable)
	}
}

func TestCommitUsageCacheMergesInvalidationWithConcurrentBackoff(t *testing.T) {
	now := time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)
	later := now.Add(time.Minute)
	base := usageEntry{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginLocal,
		ObservedAt: now.Add(-time.Hour), SourcePath: "rollout.jsonl", ModTimeUnix: 1,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, UsedPercent: 45, ResetsAt: now.Add(time.Hour)}},
	}
	current := base
	current.ProbedAt = &later
	olderBackoff := base
	olderBackoff.ProbedAt = &now
	invalidated := usageEntry{Tool: base.Tool, Account: base.Account, Origin: constants.UsageOriginRemote, ProbedAt: &now}
	newSource := current
	newSource.ModTimeUnix++
	for _, tc := range []struct {
		name      string
		current   usageEntry
		projected []usageEntry
		want      *usageEntry
	}{
		{name: "veto removes the same source", current: current},
		{name: "veto and failed request clear windows and keep the later backoff", current: current, projected: []usageEntry{invalidated}, want: &invalidated},
		{name: "older failure keeps the later backoff", current: current, projected: []usageEntry{olderBackoff}, want: &current},
		{name: "veto from an older version leaves changed evidence in place", current: newSource, want: &newSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "usage-cache.json")
			saveUsageCache(path, usageCache{Entries: []usageEntry{tc.current}})
			commitUsageCache(path, []usageEntry{base}, tc.projected)
			cache, readable := loadUsageCache(path)
			entry, found := cache.byAccount(base.Tool, base.Account)
			if !readable || found != (tc.want != nil) {
				t.Fatalf("written cache: %+v, readable=%t", cache, readable)
			}
			if tc.want != nil && (entry.SourcePath != tc.want.SourcePath || entry.ModTimeUnix != tc.want.ModTimeUnix ||
				!sameUsageWindows(entry.Windows, tc.want.Windows) || entry.ProbedAt == nil || !entry.ProbedAt.Equal(later)) {
				t.Fatalf("written entry: %+v", entry)
			}
		})
	}
}

func TestCommitUsageCacheSkipsContestedWrite(t *testing.T) {
	dir := t.TempDir()
	file := "usage-cache.json"
	path := filepath.Join(dir, file)
	held, err := lock.Acquire(dir, file)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	commitUsageCache(path, nil, []usageEntry{{Tool: constants.ToolCodex, Account: "main"}})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("contested write stat error = %v, want not exist", err)
	}
}

func TestUsageObservationLocalAndCacheStayUnknown(t *testing.T) {
	app, ctx := seedActiveClaudeMain(t)
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1800000000},"timestamp":"PRIVATE-TIMESTAMP-CANARY","identity":"PRIVATE-IDENTITY-CANARY"}`)
	for _, tc := range []struct {
		name, delivery string
		age            time.Duration
		remove         bool
	}{
		{"local", string(constants.UsageDeliveryLocalFile), 5 * time.Minute, false},
		{"mtime-only", string(constants.UsageDeliveryLocalFile), time.Minute, false},
		{"cache", string(constants.UsageDeliveryCacheReplay), time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := app.Now().Add(-tc.age)
			if tc.remove {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				entry, ok := cache.byAccount(constants.ToolClaude, "main")
				if !ok {
					t.Fatal("fixture did not save the prior reading")
				}
				entry.Origin = constants.UsageOriginRemote
				cache.upsert(entry)
				saveUsageCache(app.Paths.UsageCacheFile(), cache)
			} else if err := os.Chtimes(path, observed, observed); err != nil {
				t.Fatal(err)
			}
			code, out, stderr := captureBoth(t, func() int { return runLsAccount(ctx, app, commonOpts{Format: formatJSON}) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			var report lsReport
			if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
				t.Fatalf("reading missing: %v: %s", err, out)
			}
			usage := report.Accounts[0].Usage
			want := usageObservation{Delivery: constants.UsageDelivery(tc.delivery), TimeBasis: constants.UsageTimeBasisUnknown}
			if usage.Observation == nil || *usage.Observation != want || usage.ObservedAt != observed.UTC().Format(time.RFC3339) || usagelimit.Format(usage.Windows) != "5h 16%" {
				t.Fatalf("usage = %+v, observation = %+v, want %+v at %s", usage, usage.Observation, want, observed)
			}
			for _, private := range []string{path, "PRIVATE-TIMESTAMP-CANARY", "PRIVATE-IDENTITY-CANARY", `"source_path"`, `"at"`} {
				if strings.Contains(out+stderr, private) {
					t.Fatalf("unknown observation exposed %q: %s / %s", private, out, stderr)
				}
			}
			cache := readFile(t, app.Paths.UsageCacheFile())
			if strings.Contains(cache, "observation") || strings.Contains(cache, "response_at") || strings.Contains(cache, "time_basis") {
				t.Fatalf("observation metadata must not be persisted: %s", cache)
			}
		})
	}
}

func TestUsageObservationDistinguishesSameValueResponsesAndReplay(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	const token = "sk-ant-oat01-OBSERVATION-CANARY"
	const firstResponseAt = "2026-06-11T01:23:47.000000123Z"
	const secondResponseAt = "2026-06-11T01:33:47.000000123Z"
	seedClaudeOAuth(t, app, `{"accessToken":"`+token+`","refreshToken":"PRIVATE-REFRESH-CANARY","expiresAt":1800000000000}`)
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, commonOpts{Format: formatText}, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		completed := clock.Add(2*time.Second + 123*time.Nanosecond)
		body := strings.TrimSuffix(refetchBody, "}") + `,"source_path":"PRIVATE-PATH-CANARY","identity":"PRIVATE-IDENTITY-CANARY","token":"` + token + `"}`
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(usageCompletionReader{Reader: strings.NewReader(body), complete: func() { clock = completed }}),
		}, nil
	})}
	for _, tc := range []struct {
		name, delivery, at, receiptAt string
		requestAt                     time.Time
		wantHits                      int
	}{
		{"first response", string(constants.UsageDeliveryRemoteResponse), firstResponseAt, firstResponseAt, start, 1},
		{"replay", string(constants.UsageDeliveryCacheReplay), "", firstResponseAt, start, 1},
		{"same value second response", string(constants.UsageDeliveryRemoteResponse), secondResponseAt, secondResponseAt, start.Add(usageReadingTTL), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.wantHits == 2 {
				clock = tc.requestAt
			}
			code, out, stderr := captureBoth(t, func() int { return runLsAccount(ctx, app, commonOpts{Format: formatJSON}) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			var report lsReport
			if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
				t.Fatalf("reading missing: %v: %s", err, out)
			}
			usage := report.Accounts[0].Usage
			basis := constants.UsageTimeBasisUnknown
			if tc.at != "" {
				basis = constants.UsageTimeBasisClientResponse
			}
			want := usageObservation{Delivery: constants.UsageDelivery(tc.delivery), TimeBasis: basis, At: tc.at, ClaudeProviderReceivedAt: tc.receiptAt}
			if usage.Observation == nil || *usage.Observation != want || hits != tc.wantHits || usage.ObservedAt != tc.requestAt.UTC().Format(time.RFC3339) || usage.Source != constants.UsageSourceCache || usagelimit.Format(usage.Windows) != "5h 10% · 7d 20%" {
				t.Fatalf("usage = %+v, observation = %+v, want %+v, hits=%d want %d", usage, usage.Observation, want, hits, tc.wantHits)
			}
			cache := readFile(t, app.Paths.UsageCacheFile())
			for _, private := range []string{token, "PRIVATE-REFRESH-CANARY", "PRIVATE-PATH-CANARY", "PRIVATE-IDENTITY-CANARY"} {
				if strings.Contains(out+stderr+cache, private) {
					t.Fatalf("observation exposed %q in the listing or cache", private)
				}
			}
			if strings.Contains(cache, `"observation"`) || strings.Contains(cache, `"time_basis"`) {
				t.Fatalf("the listing's observation object was persisted: %s", cache)
			}
			var saved usageCache
			if err := json.Unmarshal([]byte(cache), &saved); err != nil || len(saved.Entries) != 1 {
				t.Fatalf("saved usage: %v: %s", err, cache)
			}
			entry := saved.Entries[0]
			if !entry.ClaudeCaptureVerified || entry.ResponseAt.Format(time.RFC3339Nano) != tc.receiptAt || entry.SnapshotAt.Format(time.RFC3339Nano) != tc.receiptAt {
				t.Fatalf("saved verified=%t, response time=%s, snapshot time=%s, want verified at %s", entry.ClaudeCaptureVerified, entry.ResponseAt, entry.SnapshotAt, tc.receiptAt)
			}
		})
	}
}

func TestUsageProbeRefusesAForeignHost(t *testing.T) {
	app := testApp(t, nil)
	const canary = "sk-ant-oat01-USAGE-CANARY-zzzz"
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("a foreign host must not be contacted")
		return nil, nil
	})}
	req, err := http.NewRequest(http.MethodGet, "https://evil.example/usage", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+canary)
	if _, ok, status, _ := app.doUsageProbe(context.Background(), claude.Claude{}, req, app.Now(), nil); ok || status != 0 {
		t.Fatal("foreign host was accepted")
	}
}

func TestUsageProbeKeepsHTTPStatusWhenErrorBodyCannotBeRead(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			app := testApp(t, nil)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: status,
					Body:       io.NopCloser(failingReader{err: errors.New("body read failed")}),
					Header:     make(http.Header),
				}, nil
			})}
			req, err := http.NewRequest(http.MethodGet, "https://api.anthropic.com/api/oauth/usage", nil)
			if err != nil {
				t.Fatal(err)
			}
			_, ok, gotStatus, _ := app.doUsageProbe(context.Background(), claude.Claude{}, req, app.Now(), nil)
			if ok {
				t.Fatal("unreadable response body was accepted")
			}
			if status == http.StatusUnauthorized && gotStatus != http.StatusUnauthorized {
				t.Fatalf("HTTP 401 status lost after body read failure: got %d", gotStatus)
			}
			if status != http.StatusUnauthorized && gotStatus == http.StatusUnauthorized {
				t.Fatalf("doUsageProbe() = ok %v, status %d; response status %d", ok, gotStatus, status)
			}
		})
	}
}

func TestCodexUsageProbeAnchorsRelativeResetToAppClock(t *testing.T) {
	app := testApp(t, nil)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := `{"rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000,"reset_after_seconds":120}}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/wham/usage", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := app.Now()
	reading, ok, _, _ := app.doUsageProbe(context.Background(), codex.Codex{}, req, now, nil)
	if !ok || len(reading.Windows) != 1 {
		t.Fatalf("reading = %+v, ok = %v", reading, ok)
	}
	if got, want := reading.Windows[0].ResetsAt, now.Add(2*time.Minute); !got.Equal(want) {
		t.Fatalf("ResetsAt = %s, want app clock + 2m (%s)", got, want)
	}
}

func TestUsageResetFileDropsTheRememberedPercent(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captured := []account.Account{{Tool: constants.ToolClaude, Name: "main"}}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1800000000}}`)
	views := app.accountUsages(ctx, captured, st)
	if usagelimit.Format(views[toolAccount{constants.ToolClaude, "main"}].Windows) != "5h 16%" {
		t.Fatalf("before reset: %+v", views)
	}

	// The tool rewrote the file after the window closed. The old percent
	// must not stay on the account.
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1700000000}}`)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	views = app.accountUsages(ctx, captured, st)
	if _, ok := views[toolAccount{constants.ToolClaude, "main"}]; ok {
		t.Fatalf("a reset window must not keep the old percent: %+v", views)
	}
}

func TestUsageResetFileProbesOnceThenUsesTheCache(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText, NoColor: true}
	const canary = "sk-ant-oat01-USAGE-CANARY-zzzz"
	seedClaudeOAuth(t, app, `{"accessToken":"`+canary+`","refreshToken":"refresh-LEAK-CANARY","expiresAt":1800000000000}`)
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":90,"resetsAt":1700000000}}`)
	// The file is older than the clock listings use, so a reading fetched
	// after it was written stays newer than the file.
	written := app.Now().Add(-time.Hour)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	var hits int
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		body := `{"five_hour":{"utilization":4,"resets_at":"2026-07-01T00:00:00Z"}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
	code, out := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 || !strings.Contains(strings.Join(strings.Fields(out), " "), "claude main * 4% (19d22h) -") {
		t.Fatalf("hits = %d, ls:\n%s", hits, out)
	}
	if strings.Contains(out, canary) {
		t.Fatalf("listing leaked a token:\n%s", out)
	}
	code, out = captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 {
		t.Fatalf("a reset file must not probe on every listing, hits = %d", hits)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCodexDesktopListingRetainsElapsedWindow(t *testing.T) {
	app := testApp(t, nil)
	_, st := seedVetoCodex(t, app, "", "")
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	now := app.Now()
	reset := now.Add(-time.Minute)
	observed := now.Add(-3 * time.Minute)
	rollout := filepath.Join(sharedCodexHome(app), "sessions", "rollout-reset.jsonl")
	writeFile(t, rollout, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":28,"window_minutes":10080,"resets_at":%d}}}}`+"\n", observed.UTC().Format(time.RFC3339), reset.Unix(), now.Add(time.Hour).Unix()))
	if err := os.Chtimes(rollout, observed, observed); err != nil {
		t.Fatal(err)
	}
	read := func(enabled string) *usageJSON {
		t.Helper()
		t.Setenv(constants.QuotaPastWindowsEnv, enabled)
		code, out := captureStdout(t, func() int {
			return runLsAccountWithUsage(context.Background(), app, commonOpts{Format: formatJSON}, true)
		})
		mustExit(t, constants.ExitOK, code, out)
		var report lsReport
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		for _, row := range report.Accounts {
			if row.Tool == constants.ToolCodex && row.Account == "side" && row.Usage != nil {
				return row.Usage
			}
		}
		t.Fatal("attributed Codex usage missing")
		return nil
	}
	if windows := read("").Windows; len(windows) != 1 || windows[0].ID != constants.UsageWindowSevenDay {
		t.Fatalf("ordinary ls included an elapsed window: %+v", windows)
	}
	local := read("1")
	if windows := local.Windows; len(windows) != 2 || windows[0].ID != constants.UsageWindowFiveHour || !windows[0].ResetsAt.Equal(reset) {
		t.Fatalf("desktop ls lost the observed five-hour reset: %+v", windows)
	}
	if err := os.Remove(rollout); err != nil {
		t.Fatal(err)
	}
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolCodex, Account: "side", Origin: constants.UsageOriginLocal,
		ObservedAt: observed, Windows: append(local.Windows, usagelimit.Window{ID: "window_25", Minutes: 25, UsedPercent: -1, ResetsAt: reset}),
	}}})
	if replay := read("1"); replay.Source != constants.UsageSourceCache || !slices.Equal(replay.Windows, local.Windows) {
		t.Fatalf("cache replay lost valid reset evidence or admitted an invalid window: %+v", replay)
	}
}
