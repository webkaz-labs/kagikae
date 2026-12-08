package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestClaudeQuotaAcquisitionCoordinatesSeparateRuntimeDirectories(t *testing.T) {
	chdirTemp(t)
	for _, mode := range []string{"listing", "watch", "gap refresh"} {
		t.Run(mode, func(t *testing.T) {
			owner := testApp(t, nil)
			for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
				quotaTestAccount(t, owner, tool, "main", "")
			}
			quotaTestAccount(t, owner, constants.ToolClaude, "side", "-side")
			app := testAppAtHome(owner.Env.Home, map[string]string{"XDG_RUNTIME_DIR": t.TempDir()})
			if owner.Paths.StateDir != app.Paths.StateDir || owner.Paths.LocksDir() == app.Paths.LocksDir() {
				t.Fatal("fixture must share state but use distinct runtime directories")
			}
			captured := owner.Now()
			observed := captured.Add(time.Minute)
			now := observed.Add(2 * usageReadingTTL)
			app.Now = func() time.Time { return now }
			path := app.Paths.UsageCacheFile()
			windows := []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 20, ResetsAt: now.Add(time.Hour)}}
			saveUsageCache(path, usageCache{Entries: []usageEntry{
				{Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: captured, ObservedAt: observed, Windows: windows},
				{Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote, CapturedAt: captured.Add(-time.Hour), ObservedAt: observed, Windows: windows},
			}})
			held, err := lock.Acquire(owner.Paths.StateDir, "claude-quota")
			if err != nil {
				t.Fatal(err)
			}
			defer held.Release()
			var mu sync.Mutex
			var requests []string
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				mu.Lock()
				requests = append(requests, req.URL.Host)
				mu.Unlock()
				tool := constants.ToolCodex
				if req.URL.Host == "api.anthropic.com" {
					tool = constants.ToolClaude
				}
				body := quotaResponse(tool, 45, now.Add(time.Hour), false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			collect := func() *usageJSON {
				t.Helper()
				var complete quotaSnapshot
				switch mode {
				case "listing":
					code, output := captureStdout(t, func() int { return runLs(t.Context(), app, commonOpts{Format: formatJSON}) })
					if code != constants.ExitOK || json.Unmarshal([]byte(output), &complete) != nil {
						t.Fatalf("listing did not report usage: exit=%d output=%s", code, output)
					}
				case "watch":
					ticks := make(chan time.Time)
					close(ticks)
					code, output := captureStdout(t, func() int {
						return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
					})
					var baseline quotaSnapshot
					stream := json.NewDecoder(strings.NewReader(output))
					if code != constants.ExitOK || stream.Decode(&baseline) != nil || stream.Decode(&complete) != nil || complete.Phase != constants.QuotaPhaseComplete {
						t.Fatalf("watch did not report usage: exit=%d output=%s", code, output)
					}
				case "gap refresh":
					collector := newQuotaCollector(app)
					complete, _, err = collector.collectUsage(t.Context(), true, true, nil)
					if err != nil {
						t.Fatal(err)
					}
				}
				for _, row := range complete.Accounts {
					if row.Tool == constants.ToolClaude && row.Account == "main" {
						return row.Usage
					}
				}
				t.Fatal("Claude main absent from report")
				return nil
			}
			usage := collect()
			cache, readable := loadUsageCache(path)
			entry, _ := cache.byAccount(constants.ToolClaude, "main")
			obsolete, _ := cache.byAccount(constants.ToolClaude, "side")
			if !slices.Equal(requests, []string{"chatgpt.com"}) || !readable || !entry.ObservedAt.Equal(observed) || len(entry.Windows) != 1 || entry.Windows[0].UsedPercent != 20 ||
				!obsolete.CapturedAt.Equal(captured.Add(-time.Hour)) {
				t.Fatalf("contending caller changed Claude's cache or requested the wrong providers: hosts=%v entry=%+v", requests, entry)
			}
			if usage == nil || len(usage.Windows) != 1 || usage.Windows[0].UsedPercent != 20 {
				t.Fatalf("contending caller lost Claude's existing display: %+v", usage)
			}
			held.Release()
			requests = nil
			usage = collect()
			if !slices.Equal(requests, []string{"api.anthropic.com", "api.anthropic.com"}) || usage == nil || len(usage.Windows) != 1 || usage.Windows[0].UsedPercent != 45 {
				t.Fatalf("Claude did not resume after release: hosts=%v usage=%+v", requests, usage)
			}
		})
	}
}

func TestQuotaWatchAdmitsUsingCacheAfterBaseline(t *testing.T) {
	for _, tool := range []string{constants.ToolCodex, constants.ToolClaude} {
		t.Run(tool, func(t *testing.T) {
			app := testApp(t, nil)
			quotaTestAccount(t, app, tool, "main", "")
			now := app.Now()
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("watch sent GET after a concurrent acquisition during baseline")
				return nil, os.ErrPermission
			})}
			collector := newQuotaCollector(app)
			baseline := false
			report, samples, err := collector.tickWithUsage(t.Context(), true, func(snapshot quotaSnapshot) error {
				baseline = snapshot.Phase == constants.QuotaPhaseBaseline
				other := app.acquireQuotaProvider(t.Context(), tool)
				if other == nil {
					return errors.New("baseline held the acquisition lease")
				}
				defer other.Release()
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
					Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: now, ObservedAt: now,
					Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 57, ResetsAt: now.Add(time.Hour)}},
				}}})
				return nil
			})
			if err != nil || !baseline || len(samples) != 0 || len(report.Accounts) != 1 ||
				report.Accounts[0].Usage == nil || len(report.Accounts[0].Usage.Windows) != 1 || report.Accounts[0].Usage.Windows[0].UsedPercent != 57 {
				t.Fatalf("baseline/cache admission = %+v, samples = %d, error = %v", report, len(samples), err)
			}
		})
	}
}

func TestScopedCodexQuotaWatchPreservesClaudeCache(t *testing.T) {
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "side", "")
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	now := app.Now().UTC()
	app.Now = func() time.Time { return now }
	if _, err := app.mutateState(func(st *state.State) { st.Active[constants.ToolCodex] = "main" }); err != nil {
		t.Fatal(err)
	}
	backend, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := quotaLiveLogin("fixture-user", "fixture-user", "fixture-workspace", now.Add(-time.Hour))
	if err := backend.Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), saved); err != nil {
		t.Fatal(err)
	}
	path := app.Paths.UsageCacheFile()
	prior := usageEntry{
		Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote,
		CapturedAt: now.Add(-time.Hour), ObservedAt: now.Add(-time.Minute),
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 20, ResetsAt: now.Add(time.Hour)}},
	}
	saveUsageCache(path, usageCache{Entries: []usageEntry{prior}})
	held, err := lock.Acquire(app.Paths.StateDir, "claude-quota")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "chatgpt.com" {
			t.Fatalf("unexpected provider: %s", req.URL.Host)
		}
		body := quotaResponse(constants.ToolCodex, 45, now.Add(time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	collector.sharedCodexAccount = "main"
	live, _ := quotaLiveLogin("fixture-user", "fixture-user", "fixture-workspace", now.Add(time.Hour))
	collector.readLiveQuota = func(_ context.Context, _ *state.State, _ account.Account, _ bool) ([]byte, bool) { return live, true }
	report, samples, err := collector.tick(t.Context())
	if err != nil || len(samples) != 1 || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaSampled {
		t.Fatalf("scoped watch failed: %+v, samples=%d, err=%v", report, len(samples), err)
	}
	cache, readable := loadUsageCache(path)
	claude, found := cache.byAccount(prior.Tool, prior.Account)
	if !readable || !found || !claude.CapturedAt.Equal(prior.CapturedAt) || !sameUsageWindows(claude.Windows, prior.Windows) {
		t.Fatalf("Codex watch modified the Claude cache: %+v", claude)
	}
}
