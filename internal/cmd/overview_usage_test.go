package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaLocalBaselineBeforeBlockedProvider(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":10,"resetsAt":1800000000},"sevenDay":{"usedPercent":20,"resetsAt":1800003600}}`)
	observed := app.Now().Add(-time.Hour)
	if err := os.Chtimes(path, observed, observed); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits++
		close(entered)
		select {
		case <-release:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader(quotaTokenCanary))}, nil
	})}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = write
	t.Cleanup(func() { os.Stdout = old; read.Close(); write.Close() })
	if err := read.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ticks := make(chan time.Time)
	close(ticks)
	done := make(chan int, 1)
	go func() {
		done <- runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	}()
	decoder := json.NewDecoder(read)
	var baseline quotaSnapshot
	if err := decoder.Decode(&baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.Phase != constants.QuotaPhaseBaseline || len(baseline.Accounts) != 1 || baseline.Accounts[0].State != constants.QuotaPending || baseline.Accounts[0].Usage == nil || baseline.Accounts[0].Usage.Source != constants.UsageSourceLocal || baseline.Accounts[0].Usage.ObservedAt != observed.Format(time.RFC3339) || len(baseline.Accounts[0].Forecasts) != 0 {
		t.Fatalf("baseline=%+v", baseline)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("provider did not start after baseline")
	}
	if _, err := os.Stat(app.quotaHistoryFile()); !os.IsNotExist(err) {
		t.Fatalf("baseline wrote history: %v", err)
	}
	close(release)
	var complete quotaSnapshot
	if err := decoder.Decode(&complete); err != nil {
		t.Fatal(err)
	}
	if complete.Phase != constants.QuotaPhaseComplete || complete.Accounts[0].State != constants.QuotaRequestFailed || complete.Accounts[0].Usage == nil || *complete.Accounts[0].Usage.Observation != *baseline.Accounts[0].Usage.Observation || complete.Accounts[0].Usage.ObservedAt != baseline.Accounts[0].Usage.ObservedAt || len(complete.Accounts[0].Forecasts) != 0 {
		t.Fatalf("complete=%+v", complete)
	}
	if code := <-done; code != 0 || hits != 1 {
		t.Fatalf("code=%d hits=%d", code, hits)
	}
	history, err := readQuotaHistory(app.quotaHistoryFile(), app.Now())
	if err != nil || len(history.Samples) != 0 {
		t.Fatalf("local fallback entered history: %+v %v", history, err)
	}
	for _, report := range []quotaSnapshot{baseline, complete} {
		b, _ := json.Marshal(report)
		for _, canary := range []string{quotaTokenCanary, quotaIdentityCanary, app.Env.Home, "source_path", "secret_ref", "Authorization"} {
			if strings.Contains(string(b), canary) {
				t.Fatalf("stream leaked %q", canary)
			}
		}
	}
}

func TestLocalQuotaWatchUpdatesWithoutProviderOrPersistence(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	quotaTestAccount(t, app, constants.ToolClaude, "side", "side")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	writeUsage := func(path string, percent int, at time.Time) {
		t.Helper()
		writeFile(t, path, fmt.Sprintf(`{"fiveHour":{"usedPercent":%d,"resetsAt":1800000000},"sevenDay":{"resetsAt":1800003600}}`, percent))
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	first := app.Now().UTC().Add(-2 * time.Minute)
	writeUsage(local, 10, first)
	const oldCache = `{"schema_version":1,"entries":[{"tool":"claude","account":"side","origin":"remote","observed_at":"2026-01-01T00:00:00Z","windows":[{"id":"five_hour","used_percent":30,"minutes":300,"resets_at":"2027-01-01T00:00:00Z"}]}]}`
	const oldHistory = "invalid history that the local watcher must never read"
	writeFile(t, app.Paths.UsageCacheFile(), oldCache)
	writeFile(t, app.quotaHistoryFile(), oldHistory)
	providerCalls := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		providerCalls++
		return nil, fmt.Errorf("local watcher reached provider transport")
	})}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = write
	t.Cleanup(func() { os.Stdout = old; read.Close(); write.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := read.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ticks := make(chan time.Time, 1)
	stdin, requests, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer requests.Close()
	refresh, stopRefresh, err := startQuotaRefreshInput(stdin)
	if err != nil {
		t.Fatal(err)
	}
	defer stopRefresh()
	requestRefresh := func() {
		t.Helper()
		if _, err := requests.Write([]byte{'\n'}); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	var code int
	go func() {
		defer close(done)
		code = runLocalQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, ticks, refresh)
	}()
	defer func() {
		cancel()
		<-done
	}()
	decoder := json.NewDecoder(read)
	check := func(active, owner string, percent float64, at time.Time) {
		t.Helper()
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{quotaTokenCanary, quotaIdentityCanary, "source_path", "secret_ref", "Authorization", filepath.Base(local)} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatal("local watch exposed private data")
			}
		}
		var report quotaSnapshot
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err)
		}
		if report.Phase != constants.QuotaPhaseComplete || len(report.Accounts) != 2 {
			t.Fatalf("unexpected snapshot: %+v", report)
		}
		for _, row := range report.Accounts {
			if row.Active == nil || *row.Active != (row.Account == active) || row.Forecasts == nil || len(row.Forecasts) != 0 ||
				row.Credential != "" || row.RequestAuthentication != "" {
				t.Fatalf("unexpected account metadata: %+v", row)
			}
			switch row.Account {
			case owner:
				if row.State != constants.QuotaWatchUnavailable || row.Usage == nil || row.Usage.Observation == nil ||
					row.Usage.Observation.Delivery != constants.UsageDeliveryLocalFile || row.Usage.Observation.At != "" ||
					row.Usage.ObservedAt != at.Format(time.RFC3339) || len(row.Usage.Windows) != 1 || row.Usage.Windows[0].UsedPercent != percent {
					t.Fatalf("unexpected local account %s: %s", owner, raw)
				}
			case "main":
				if row.Usage == nil || len(row.Usage.Windows) != 1 || row.Usage.Windows[0].UsedPercent != 0 {
					t.Fatalf("the isolated main record was lost: %+v", row)
				}
			case "side":
				if row.State != constants.QuotaCacheReplay || row.Usage == nil || row.Usage.Observation == nil ||
					row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay || row.Usage.ObservedAt != "2026-01-01T00:00:00Z" {
					t.Fatalf("unexpected saved account: %+v", row)
				}
			default:
				if row.State != constants.QuotaWatchUnavailable || row.Usage != nil {
					t.Fatalf("unexpected usage for unobserved account: %+v", row)
				}
			}
		}
	}
	check("main", "main", 10, first)
	second := first.Add(time.Minute)
	writeUsage(local, 0, second)
	ticks <- second
	check("main", "main", 0, second)
	st.Active[constants.ToolClaude] = "side"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	third := second.Add(15 * time.Second)
	requestRefresh()
	check("side", "main", 0, second)
	fourth := third.Add(15 * time.Second)
	writeUsage(filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "side"), filepath.Base(local)), 55, fourth)
	requestRefresh()
	check("side", "side", 55, fourth)
	// Another process can cache the same file version under another account.
	conflictingCache := fmt.Sprintf(`{"schema_version":1,"entries":[{"tool":"claude","account":"main","origin":"local","source_path":%q,"mod_time_unix":%d,"observed_at":%q,"windows":[{"id":"five_hour","used_percent":55,"minutes":300,"resets_at":"2027-01-15T08:00:00Z"}]}]}`,
		local, fourth.UnixNano(), fourth.Format(time.RFC3339))
	writeFile(t, app.Paths.UsageCacheFile(), conflictingCache)
	ticks <- fourth.Add(15 * time.Second)
	check("side", "side", 55, fourth)
	if err := requests.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("closing stdin did not stop the owned watch")
	}
	if code != constants.ExitOK || providerCalls != 0 {
		t.Fatalf("code=%d provider calls=%d", code, providerCalls)
	}
	for file, want := range map[string]string{app.Paths.UsageCacheFile(): conflictingCache, app.quotaHistoryFile(): oldHistory} {
		if got, err := os.ReadFile(file); err != nil || string(got) != want {
			t.Fatalf("read-only watch changed %s: %q %v", file, got, err)
		}
	}
	if _, err := os.Stat(app.Paths.LocksDir()); !os.IsNotExist(err) {
		t.Fatalf("local watcher touched the lock directory: %v", err)
	}
	report, err := app.localQuotaSnapshot(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
	if strings.Count(out, "  claude/main: local usage reading\n") != 1 || strings.Count(out, "  claude/side: local usage reading\n") != 1 {
		t.Fatalf("snapshot did not show both local account records: %q", out)
	}
}

func TestLocalQuotaWatchKeepsCodexRecordOwnerAcrossUnrelatedAppend(t *testing.T) {
	for _, tc := range []struct {
		name, sideID, nextOwner string
	}{
		{"shared workspace", vetoMainID, "side"},
		{"different workspace", vetoSideID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			_, st := seedVetoCodex(t, app, vetoMainID, tc.sideID)
			selectAccount := func(name string) {
				t.Helper()
				st.Active[constants.ToolCodex] = name
				if err := state.Save(app.Paths.StateFile(), st); err != nil {
					t.Fatal(err)
				}
			}
			selectAccount("main")
			rollout := writeRollout(t, sharedCodexHome(app), vetoMainID)
			_, quotaLine, ok := strings.Cut(readFile(t, rollout), "\n")
			if !ok || !strings.HasSuffix(quotaLine, "\n") || strings.Count(quotaLine, "\n") != 1 {
				t.Fatal("expected one complete quota line after session metadata")
			}
			setMtime := func(at time.Time) {
				t.Helper()
				if err := os.Chtimes(rollout, at, at); err != nil {
					t.Fatal(err)
				}
			}
			appendLine := func(line string, at time.Time) {
				t.Helper()
				f, err := os.OpenFile(rollout, os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, writeErr := f.WriteString(line)
				closeErr := f.Close()
				if writeErr != nil || closeErr != nil {
					t.Fatalf("append rollout: write=%v close=%v", writeErr, closeErr)
				}
				setMtime(at)
			}
			first := app.Now().Add(-3 * time.Minute)
			setMtime(first)
			const history = "invalid history that the local watcher must never read"
			writeFile(t, app.quotaHistoryFile(), history)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("local watcher reached provider transport")
				return nil, fmt.Errorf("unexpected provider call")
			})}

			var owners sharedUsageOwners
			check := func(active, owner, cachedOwner string, at time.Time) quotaSnapshot {
				t.Helper()
				report, err := app.localQuotaSnapshot(t.Context(), &owners)
				if err != nil {
					t.Fatal(err)
				}
				if len(report.Accounts) != 2 {
					t.Fatalf("account rows = %d, want 2", len(report.Accounts))
				}
				for _, row := range report.Accounts {
					wantState := constants.QuotaWatchUnavailable
					if row.Account == cachedOwner {
						wantState = constants.QuotaCacheReplay
					}
					if row.Active == nil || *row.Active != (row.Account == active) || row.State != wantState || len(row.Forecasts) != 0 {
						t.Errorf("poll at %s: unexpected account metadata: %+v", at.Format(time.RFC3339), row)
					}
					if row.Account == cachedOwner {
						if row.Usage == nil || row.Usage.Source != constants.UsageSourceCache || row.Usage.ObservedAt != at.Format(time.RFC3339) {
							t.Errorf("poll at %s: unexpected cached usage for %s: %+v", at.Format(time.RFC3339), cachedOwner, row.Usage)
						}
						continue
					}
					if row.Account != owner {
						if row.Usage != nil {
							t.Errorf("poll at %s: unexpected usage for %s while display owner is %q: %+v", at.Format(time.RFC3339), row.Account, owner, row.Usage)
						}
						continue
					}
					if row.Usage == nil || row.Usage.Source != constants.UsageSourceLocal || row.Usage.ObservedAt != at.Format(time.RFC3339) ||
						usagelimit.Format(row.Usage.Windows) != "5h 42% · 7d 7%" {
						t.Errorf("poll at %s: unexpected local usage for %s: %+v", at.Format(time.RFC3339), owner, row.Usage)
					}
				}
				return report
			}
			check("main", "main", "", first)
			selectAccount("side")
			check("side", "main", "", first)
			cacheCopy := func(owner string, at time.Time) string {
				return fmt.Sprintf(`{"schema_version":1,"entries":[{"tool":"codex","account":%q,"origin":"local","source_path":%q,"mod_time_unix":%d,"observed_at":%q,"windows":[{"id":"five_hour","used_percent":42,"minutes":300,"resets_at":"2027-01-15T08:00:00Z"},{"id":"seven_day","used_percent":7,"minutes":10080,"resets_at":"2027-01-15T09:00:00Z"}]}]}`,
					owner, rollout, at.UnixNano(), at.Format(time.RFC3339))
			}

			second := first.Add(time.Minute)
			appendLine(`{"type":"response_item"}`+"\n", second)
			// A concurrent listing can cache the updated file version under side.
			cache := cacheCopy("side", second)
			writeFile(t, app.Paths.UsageCacheFile(), cache)
			check("side", "main", "", second)

			third := second.Add(time.Minute)
			fourth := third.Add(time.Minute)
			for _, at := range []time.Time{third, fourth} {
				appendLine(`{"type":"response_item"}`+"\n", at)
				check("side", "main", "", at)
			}
			if readFile(t, app.Paths.UsageCacheFile()) != cache {
				t.Fatal("local watcher changed the original cached entry")
			}

			// A different cached observation sharing the excluded path and mtime
			// must survive even if the rollout is no longer readable.
			changed := strings.Replace(cache, `"used_percent":42`, `"used_percent":65`, 1)
			writeFile(t, app.Paths.UsageCacheFile(), changed)
			hiddenFile := rollout + ".unavailable"
			if err := os.Rename(rollout, hiddenFile); err != nil {
				t.Fatal(err)
			}
			replay := check("side", "", "side", second)
			for _, row := range replay.Accounts {
				if row.Account == "side" && row.Usage != nil && usagelimit.Format(row.Usage.Windows) != "5h 65% · 7d 7%" {
					t.Errorf("updated cached windows = %+v", row.Usage.Windows)
				}
			}
			if err := os.Rename(hiddenFile, rollout); err != nil {
				t.Fatal(err)
			}

			// A new occurrence has different file position even when both its bytes and mtime match.
			cache = cacheCopy("main", fourth)
			writeFile(t, app.Paths.UsageCacheFile(), cache)
			appendLine(quotaLine, fourth)
			check("side", tc.nextOwner, "main", fourth)
			check("side", tc.nextOwner, "main", fourth)
			if readFile(t, app.Paths.UsageCacheFile()) != cache || readFile(t, app.quotaHistoryFile()) != history {
				t.Fatal("local watcher changed the usage cache or quota history")
			}
			if tc.nextOwner == "" {
				// A vetoed occurrence still shows that the file version can
				// identify more than one quota record.
				writeFile(t, app.Paths.UsageCacheFile(), cacheCopy("side", fourth))
				if err := os.Rename(rollout, hiddenFile); err != nil {
					t.Fatal(err)
				}
				check("side", "", "side", fourth)
			}
		})
	}
}

func TestQuotaLocalFallbackKeepsCollectorEligibility(t *testing.T) {
	for _, tc := range []struct {
		name                string
		prime               string
		status, hits        int
		wantState, delivery string
	}{
		{"success", "", 200, 1, string(constants.QuotaSampled), string(constants.UsageDeliveryRemoteResponse)},
		{"failure", "", 500, 1, string(constants.QuotaRequestFailed), string(constants.UsageDeliveryLocalFile)},
		{"rejected", "stale", http.StatusUnauthorized, 1, string(constants.QuotaRequestFailed), string(constants.UsageDeliveryLocalFile)},
		{"stale-remote-failure", "stale", 500, 1, string(constants.QuotaRequestFailed), string(constants.UsageDeliveryLocalFile)},
		{"fresh-remote", "fresh", 200, 0, string(constants.QuotaCacheReplay), string(constants.UsageDeliveryCacheReplay)},
		{"future-remote", "future", 200, 1, string(constants.QuotaSampled), string(constants.UsageDeliveryRemoteResponse)},
		{"recent-failure", "backoff", 200, 0, string(constants.QuotaCooldown), string(constants.UsageDeliveryLocalFile)},
		{"unwritable-cache", "invalid", 200, 0, string(constants.QuotaWatchUnavailable), string(constants.UsageDeliveryLocalFile)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			quotaTestAccount(t, app, constants.ToolClaude, "main", "")
			if tc.prime == "fresh" {
				tool := constants.ToolClaude
				ref := account.SecretRef(tool, "main", credentialArtifactName(tool))
				saveQuotaWatchClaudeCapture(t, app, "main", ref)
				payload := fmt.Appendf(nil, `{"accessToken":%q,"expiresAt":%d}`, quotaTokenCanary, app.Now().Add(4*time.Hour).UnixMilli())
				if err := testBackend(t, app).Set(t.Context(), ref, payload); err != nil {
					t.Fatal(err)
				}
			}
			capturedAt := app.Now().UTC()
			start := capturedAt.Add(2 * time.Hour)
			clock := start
			app.Now = func() time.Time { return clock }
			st := state.New()
			st.Active[constants.ToolClaude] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
			writeFile(t, path, `{"fiveHour":{"usedPercent":10,"resetsAt":1800000000},"sevenDay":{"usedPercent":20,"resetsAt":1800003600}}`)
			mod := start.Add(-time.Hour)
			if err := os.Chtimes(path, mod, mod); err != nil {
				t.Fatal(err)
			}
			entry := usageEntry{Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote, ObservedAt: start, CapturedAt: capturedAt, Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 77, ResetsAt: start.Add(4 * time.Hour)}}}
			switch tc.prime {
			case "fresh":
				entry.ResponseAt, entry.SnapshotAt = start, start
				entry.ClaudeCaptureVerified = true
			case "stale":
				entry.ObservedAt = start.Add(-time.Hour)
			case "future":
				entry.ObservedAt = start.Add(time.Minute)
			case "backoff":
				entry.ObservedAt = start.Add(-time.Hour)
				entry.ProbedAt = &start
			}
			if tc.prime != "" {
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			}
			if tc.prime == "invalid" {
				writeFile(t, app.Paths.UsageCacheFile(), "invalid")
			}
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				hits++
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 65, start.Add(4*time.Hour), false)))}, nil
			})}
			collector := newQuotaCollector(app)
			baselines := 0
			report, samples, err := collector.tickWithUsage(t.Context(), true, func(snapshot quotaSnapshot) error {
				baselines++
				if snapshot.Phase != constants.QuotaPhaseBaseline || snapshot.Accounts[0].State != constants.QuotaPending || len(snapshot.Accounts[0].Forecasts) != 0 {
					t.Fatalf("invalid baseline: %+v", snapshot)
				}
				return nil
			})
			row := report.Accounts[0]
			if err != nil || hits != tc.hits || baselines != 1 || report.Phase != constants.QuotaPhaseComplete || row.State != constants.QuotaWatchState(tc.wantState) || row.Usage == nil || row.Usage.Observation.Delivery != constants.UsageDelivery(tc.delivery) {
				t.Fatalf("report=%+v samples=%v hits=%d err=%v", report, samples, hits, err)
			}
			if (row.RequestAuthentication == "rejected") != (tc.status == http.StatusUnauthorized) {
				t.Fatalf("request authentication = %q for status %d", row.RequestAuthentication, tc.status)
			}
			if constants.UsageDelivery(tc.delivery) == constants.UsageDeliveryRemoteResponse {
				if len(samples) != 1 || row.Usage.Windows[0].UsedPercent != 65 {
					t.Fatalf("response lost: %+v", row)
				}
			} else {
				wantPercent, wantAt := 10.0, mod
				if constants.UsageDelivery(tc.delivery) == constants.UsageDeliveryCacheReplay {
					wantPercent, wantAt = 77, entry.ObservedAt
				}
				if len(samples) != 0 || len(row.Forecasts) != 0 || row.Usage.Windows[0].UsedPercent != wantPercent || row.Usage.ObservedAt != wantAt.Format(time.RFC3339) {
					t.Fatalf("wrong fallback or replay evidence: %+v samples=%v", row, samples)
				}
			}
			cache, writable := loadUsageCache(app.Paths.UsageCacheFile())
			got, _ := cache.byAccount(constants.ToolClaude, "main")
			if tc.prime == "invalid" {
				if writable || readFile(t, app.Paths.UsageCacheFile()) != "invalid" {
					t.Fatal("invalid cache changed")
				}
			} else if tc.status == 200 && tc.hits == 1 {
				if got.Origin != constants.UsageOriginRemote || got.Windows[0].UsedPercent != 65 || got.SourcePath != "" || !got.CapturedAt.Equal(capturedAt) {
					t.Fatalf("stale resolver overwrite: %+v", got)
				}
			} else if tc.hits == 1 {
				if got.Origin != constants.UsageOriginLocal || got.SourcePath != path || got.ProbedAt == nil || got.Windows[0].UsedPercent != 10 {
					t.Fatalf("failure overwrote working local entry: %+v", got)
				}
			}
			clock = clock.Add(time.Minute)
			next, more, err := collector.tickWithUsage(t.Context(), true, func(quotaSnapshot) error { t.Fatal("baseline repeated"); return nil })
			if err != nil || hits != tc.hits || len(more) != 0 || len(next.Accounts[0].Forecasts) != 0 {
				t.Fatalf("extra request/sample within cooldown: hits=%d samples=%v %v", hits, more, err)
			}
		})
	}
}

func TestCLIQuotaChoosesCurrentCacheForStaleLocalRecord(t *testing.T) {
	for _, tc := range []struct {
		name       string
		localAge   time.Duration
		remoteAge  time.Duration
		wantCache  bool
		recapture  bool
		statusline bool
		resetLocal bool
	}{
		{"stale local", time.Hour, time.Minute, true, false, false, false},
		{"current local", 30 * time.Second, time.Minute, false, false, false, false},
		{"cache from an earlier capture", time.Hour, time.Minute, false, true, false, false},
		{"cache in the future", time.Hour, -time.Minute, false, false, false, false},
		{"newer account statusline", time.Hour, time.Minute, false, false, true, false},
		{"local reset after provider and statusline", 15 * time.Second, time.Minute, false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			const tool = constants.ToolClaude
			quotaTestAccount(t, app, tool, "main", "")
			if tc.wantCache {
				ref := account.SecretRef(tool, "main", credentialArtifactName(tool))
				saveQuotaWatchClaudeCapture(t, app, "main", ref)
			}
			capturedAt := app.Now().UTC()
			now := capturedAt.Add(2 * time.Minute)
			app.Now = func() time.Time { return now }
			st := state.New()
			st.Active[tool] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			local := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, "main"), "usage-exact.json")
			localAt := now.Add(-tc.localAge)
			resetAt := now.Add(72 * time.Hour)
			if tc.resetLocal {
				resetAt = localAt
			}
			writeFile(t, local, fmt.Sprintf(`{"sevenDay":{"usedPercent":20,"resetsAt":%d}}`, resetAt.Unix()))
			if err := os.Chtimes(local, localAt, localAt); err != nil {
				t.Fatal(err)
			}
			wantLocal, wantLocalAt := 20.0, localAt
			if tc.statusline {
				dir := app.Paths.AccountDir(tool, "main")
				acc, found, err := account.Load(dir)
				if err != nil || !found {
					t.Fatalf("load Claude fixture: %v", err)
				}
				acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-main", "you@example.com")))
				if err := account.Save(dir, acc); err != nil {
					t.Fatal(err)
				}
				wantLocal, wantLocalAt = 29, now.Add(-30*time.Second)
				if tc.resetLocal {
					wantLocalAt = now.Add(-time.Hour)
				}
				raw := fmt.Appendf(nil, `{"rate_limits":{"seven_day":{"used_percentage":29,"resets_at":%d}}}`, now.Add(72*time.Hour).Unix())
				if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput(raw), wantLocalAt, func() claudeadapter.StatuslineDestination {
					return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
				}); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), wantLocalAt, wantLocalAt); err != nil {
					t.Fatal(err)
				}
			}
			remoteAt := now.Add(-tc.remoteAge)
			const remoteFiveHour, remoteSevenDay = 31, 64
			entry := usageEntry{
				Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, ObservedAt: remoteAt, CapturedAt: capturedAt,
				Windows: []usagelimit.Window{
					{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: remoteFiveHour, ResetsAt: now.Add(time.Hour)},
					{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: remoteSevenDay, ResetsAt: now.Add(72 * time.Hour)},
				},
			}
			if tc.recapture {
				entry.CapturedAt = capturedAt.Add(-time.Minute)
			}
			if tc.wantCache {
				entry.ResponseAt, entry.SnapshotAt = remoteAt, remoteAt
				entry.ClaudeCaptureVerified = true
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
			before := readFile(t, app.Paths.UsageCacheFile())
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("existing evidence should not require a provider request")
				return nil, nil
			})}
			for _, cachedOnly := range []bool{true, false} {
				report, err := buildLsWithUsage(t.Context(), app, app.readState(), cachedOnly, false)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
					t.Fatalf("cached-only=%t: %+v %v", cachedOnly, report, err)
				}
				reading := report.Accounts[0].Usage
				if tc.wantCache {
					if reading.Observation.Delivery != constants.UsageDeliveryCacheReplay || reading.ObservedAt != remoteAt.Format(time.RFC3339) ||
						len(reading.Windows) != 2 || reading.Windows[0].UsedPercent != remoteFiveHour || reading.Windows[1].UsedPercent != remoteSevenDay {
						t.Fatalf("cached-only=%t: latest complete reading was lost: %+v", cachedOnly, reading)
					}
				} else if reading.Observation.Delivery != constants.UsageDeliveryLocalFile || reading.ObservedAt != wantLocalAt.Format(time.RFC3339) ||
					len(reading.Windows) != 1 || reading.Windows[0].UsedPercent != wantLocal {
					t.Fatalf("cached-only=%t: local reading was displaced: %+v", cachedOnly, reading)
				}
				if (cachedOnly || tc.wantCache) && readFile(t, app.Paths.UsageCacheFile()) != before {
					t.Fatalf("cached-only=%t: cache was overwritten", cachedOnly)
				}
			}
			if tc.recapture || remoteAt.After(now) {
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{entry}})
				if err := os.Remove(local); err != nil {
					t.Fatal(err)
				}
				report, err := buildLsWithUsage(t.Context(), app, app.readState(), true, false)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage != nil {
					t.Fatalf("unusable provider cache reappeared without the local file: %+v %v", report, err)
				}
			}
		})
	}
}

func TestQuotaProjectionKeepsNewerCodexProviderReadingAfterRolloutAppend(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	const tool = constants.ToolCodex
	quotaTestAccount(t, app, tool, "main", "")
	quotaTestAccount(t, app, tool, "side", "side")
	capturedAt := app.Now()
	now := capturedAt.Add(15 * time.Minute)
	app.Now = func() time.Time { return now }
	st := state.New()
	st.Active[tool] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	reset := now.Add(time.Hour)
	remoteAt := now.Add(-time.Minute)
	var entries []usageEntry
	for _, fixture := range []struct {
		name, home, suffix string
		used               float64
	}{
		{"main", sharedCodexHome(app), "", 31},
		{"side", app.Paths.GlobalIsolatedHomeDir(tool, "side"), "side", 64},
	} {
		rollout := filepath.Join(fixture.home, "sessions", "rollout-time.jsonl")
		recordedAt := capturedAt.Add(time.Minute)
		writeFile(t, rollout, fmt.Sprintf(`{"type":"session_meta","payload":{"creator_account_id":%q}}`+"\n"+
			`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":%d}}}}`+"\n"+
			`{"type":"response_item"}`+"\n", quotaIdentityCanary+fixture.suffix, recordedAt.Format(time.RFC3339Nano), reset.Unix()))
		appendedAt := now.Add(-time.Second)
		if err := os.Chtimes(rollout, appendedAt, appendedAt); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, usageEntry{
			Tool: tool, Account: fixture.name, Origin: constants.UsageOriginRemote, CapturedAt: capturedAt, ObservedAt: remoteAt,
			Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: fixture.used, ResetsAt: reset}},
		})
	}
	cache := app.Paths.UsageCacheFile()
	saveUsageCache(cache, usageCache{Entries: entries})
	before := readFile(t, cache)
	check := func(t *testing.T, name string, usage *usageJSON, want float64) {
		t.Helper()
		if usage == nil || usage.Source != constants.UsageSourceCache || usage.Observation == nil ||
			usage.Observation.Delivery != constants.UsageDeliveryCacheReplay || usage.ObservedAt != remoteAt.Format(time.RFC3339) ||
			len(usage.Windows) != 1 || usage.Windows[0].UsedPercent != want || !usage.Windows[0].ResetsAt.Equal(reset) {
			t.Errorf("%s lost its current provider reading: %+v", name, usage)
		}
	}
	t.Run("record-tracking watch", func(t *testing.T) {
		t.Setenv(constants.QuotaPastWindowsEnv, "")
		report, err := app.localQuotaSnapshot(t.Context(), new(sharedUsageOwners))
		if err != nil || len(report.Accounts) != 2 {
			t.Fatalf("quota watch: %+v %v", report, err)
		}
		for i, row := range report.Accounts {
			if row.Account != entries[i].Account || row.Active == nil || *row.Active != (row.Account == "main") {
				t.Fatalf("unexpected account selection: %+v", row)
			}
			check(t, row.Account, row.Usage, entries[i].Windows[0].UsedPercent)
		}
	})
	t.Run("desktop account listing", func(t *testing.T) {
		t.Setenv(constants.QuotaPastWindowsEnv, "1")
		report, err := buildLsWithUsage(t.Context(), app, app.readState(), true, false)
		if err != nil || len(report.Accounts) != 2 {
			t.Fatalf("desktop account listing: %+v %v", report, err)
		}
		for i, row := range report.Accounts {
			check(t, row.Account, row.Usage, entries[i].Windows[0].UsedPercent)
		}
	})
	if readFile(t, cache) != before {
		t.Fatal("read-only projections overwrote the provider cache")
	}
}

func TestLsCachedOnlyThroughRoot(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "cache", true: "local"}[local], func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			quotaTestAccount(t, app, constants.ToolClaude, "main", "")
			writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
			isolateProcessEnv(t, app)
			st := state.New()
			st.Active[constants.ToolClaude] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			// No reset means this test is independent of the process clock used by Root.
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote, ObservedAt: app.Now().Add(-time.Hour), Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 37}}}}})
			if local {
				writeFile(t, filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json"), `{"fiveHour":{"usedPercent":16}}`)
			}
			before := readFile(t, app.Paths.UsageCacheFile())
			info, err := os.Stat(app.Paths.UsageCacheFile())
			if err != nil {
				t.Fatal(err)
			}
			oldTransport := http.DefaultTransport
			http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("cached-only requested provider")
				return nil, nil
			})
			t.Cleanup(func() { http.DefaultTransport = oldTransport })
			code, out := captureStdout(t, func() int { return root([]string{"ls", "account", "--cached-only", "--json"}, testNewApp) })
			var report lsReport
			if code != constants.ExitOK || json.Unmarshal([]byte(out), &report) != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
				t.Fatalf("code=%d %s", code, out)
			}
			want := constants.UsageDeliveryCacheReplay
			if local {
				want = constants.UsageDeliveryLocalFile
			}
			if report.Accounts[0].Usage.Observation.Delivery != want {
				t.Fatalf("wrong provenance: %s", out)
			}
			after, err := os.Stat(app.Paths.UsageCacheFile())
			if err != nil || before != readFile(t, app.Paths.UsageCacheFile()) || !after.ModTime().Equal(info.ModTime()) {
				t.Fatalf("cached-only wrote cache: %v", err)
			}
			if _, err := os.Stat(app.quotaHistoryFile()); !os.IsNotExist(err) {
				t.Fatalf("cached-only wrote history: %v", err)
			}
			for _, canary := range []string{quotaTokenCanary, "source_path", "secret_ref", "Authorization"} {
				if strings.Contains(out, canary) {
					t.Fatalf("listing leaked %q", canary)
				}
			}
		})
	}
}

func TestOverviewUsageFlagsRejectBeforeIO(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "invalid config: "+quotaTokenCanary)
	for _, args := range [][]string{
		{"ls", "--cached-only"},
		{"ls", "claude", "--cached-only"},
		{"ls", "pin", "--cached-only=false"},
		{"ls", "account", "--cached-only", "--places-only"},
		{"ls", "account", "--cached-only", "--current"},
		{"ls", "account", "--cached-only", "--at", "1"},
		{"ls", "account", "--cached-only", "--pins"},
		{"ls", "account", "--cached-only", "--home"},
		{"ls", "account", "--cached-only", "-i"},
		{"ls", "account", "--cached-only", "--root"},
		{"accounts", "--cached-only"},
		{"quota", "history", "--include-local-usage"},
		{"quota", "history", "--include-local-usage=false"},
		{"quota", "clear", "--yes", "--include-local-usage"},
		{"quota", "history", "--local-only=false"},
		{"quota", "clear", "--yes", "--local-only"},
		{"quota", "watch", "--include-local-usage", "--local-only"},
		{"quota", "history", "--refresh-stdin=false"},
		{"quota", "history", "--codex-live-file=false"},
		{"quota", "clear", "--yes", "--codex-live-file"},
		{"quota", "watch", "--local-only", "--codex-live-file"},
		{"quota", "history", "--codex-shared-file", "main"},
		{"quota", "watch", "--codex-shared-file"},
		{"quota", "watch", "--codex-shared-file", "--json"},
		{"quota", "watch", "-codex-shared-file", "--local-only"},
		{"quota", "watch", "--codex-shared-file="},
		{"quota", "watch", "--codex-shared-file", ".."},
		{"quota", "watch", "--codex-shared-file", "side/" + quotaTokenCanary},
		{"quota", "watch", "--local-only", "--codex-shared-file", "main"},
		{"quota", "watch", "--codex-live-file=false", "--codex-shared-file", "main"},
		{"quota", "watch", "--full-inventory", "--include-local-usage"},
		{"quota", "watch", "--full-inventory", "--codex-shared-file=main"},
		{"quota", "watch", "--local-only", "--refresh-stdin"},
		{"quota", "watch", "--json", "--refresh-stdin"},
	} {
		code, stdout, stderr := captureBoth(t, func() int { return root(args, testNewApp) })
		if code != constants.ExitUsage || strings.Contains(stdout, quotaTokenCanary) || strings.Contains(stderr, quotaTokenCanary) {
			t.Fatalf("args=%v code=%d stdout=%s stderr=%s", args, code, stdout, stderr)
		}
	}
	for _, path := range []string{app.Paths.LocksDir(), app.Paths.UsageCacheFile(), app.quotaHistoryFile()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("invalid flag IO: %s %v", path, err)
		}
	}
}

func TestQuotaWatchAcceptsSharedFileAccount(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	watchLock, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watchLock.Release)
	for _, args := range [][]string{
		{"quota", "watch", "--codex-shared-file", "main", "--json"},
		{"quota", "--codex-shared-file=main", "watch", "--include-local-usage", "--json"},
		{"quota", "watch", "--codex-shared-file=main", "--include-local-usage", "--full-inventory", "--json"},
	} {
		code, out := captureStdout(t, func() int { return root(args, testNewApp) })
		if code != constants.ExitLockBusy || !strings.Contains(out, quotaWatchBusy) {
			t.Fatalf("args=%v code=%d out=%s", args, code, out)
		}
	}
}

func TestOverviewUsageFlagCompletionAndPendingText(t *testing.T) {
	for _, spec := range [][2]string{{"ls", "--cached-only"}, {"quota", "--include-local-usage"}, {"quota", "--local-only"}, {"quota", "--refresh-stdin"}, {"quota", "--codex-live-file"}, {"quota", "--full-inventory"}} {
		cmd, flag := spec[0], spec[1]
		if !slices.Contains(flagCompletions(cmd), flag) || slices.Contains(valuedFlagCompletions(cmd), flag) {
			t.Fatalf("wrong boolean flag spec: %s %s", cmd, flag)
		}
	}
	const sharedFile = "--codex-shared-file"
	if !slices.Contains(flagCompletions("quota"), sharedFile) || !slices.Contains(valuedFlagCompletions("quota"), sharedFile) {
		t.Fatalf("wrong valued flag spec: quota %s", sharedFile)
	}
	if got := quotaStateText(constants.QuotaPending); got != "waiting for provider response" {
		t.Fatal(got)
	}
	l10ntest.UseJapanese(t)
	if got := quotaStateText(constants.QuotaPending); got != "プロバイダーの応答待ち" {
		t.Fatal(got)
	}
}

// The cached projection must use the same veto as a normal listing, in memory.
func TestCachedUsageReusesCodexVeto(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	captured, st := seedVetoCodex(t, app, vetoMainID, vetoSideID)
	path := writeRollout(t, sharedCodexHome(app), vetoMainID)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	cache := usageCache{Entries: []usageEntry{localUsageEntry(toolAccount{constants.ToolCodex, "side"}, usagelimit.Reading{
		Path: path, ModTime: info.ModTime(), Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 42}},
	}, app.Now())}}
	views := app.cachedAccountUsages(t.Context(), captured, st, app.Now(), &cache, nil)
	if len(views) != 0 || len(cache.Entries) != 0 {
		t.Fatalf("veto reattributed reading: %+v %+v", views, cache)
	}
	// A path-owned home is already attributable and is not vetoed by creator.
	writeRollout(t, app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "side"), vetoMainID)
	views = app.cachedAccountUsages(t.Context(), captured, st, app.Now(), &cache, nil)
	if view := views[toolAccount{constants.ToolCodex, "side"}]; view.Source != constants.UsageSourceLocal || len(view.Windows) != 2 {
		t.Fatalf("isolated ownership lost: %+v", views)
	}
	views = app.cachedAccountUsages(t.Context(), captured, st, time.Unix(1800003601, 0), &cache, nil)
	if len(views) != 0 {
		t.Fatalf("reset windows survived the cached projection: %+v", views)
	}
}

func TestQuotaLocalFallbackCacheWriteFailureDoesNotRetry(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1800000000}}`)
	now := app.Now()
	app.Now = func() time.Time { return now }
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		// The load succeeded, but publishing its update will fail: the target
		// has become a directory while the provider request was in flight.
		if err := os.MkdirAll(app.Paths.UsageCacheFile(), 0o700); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("failure"))}, nil
	})}
	collector := newQuotaCollector(app)
	first, samples, err := collector.tickWithUsage(t.Context(), true, nil)
	if err != nil || hits != 1 || len(samples) != 0 || first.Accounts[0].Usage == nil || first.Accounts[0].Usage.Source != constants.UsageSourceLocal {
		t.Fatalf("first=%+v hits=%d err=%v", first, hits, err)
	}
	if err := os.Remove(app.Paths.UsageCacheFile()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	second, samples, err := collector.tickWithUsage(t.Context(), true, nil)
	if err != nil || hits != 1 || len(samples) != 0 || second.Accounts[0].State != constants.QuotaCooldown || second.Accounts[0].Usage == nil || second.Accounts[0].Usage.Windows[0].UsedPercent != 16 || len(second.Accounts[0].Forecasts) != 0 {
		t.Fatalf("second=%+v hits=%d err=%v", second, hits, err)
	}
}

func TestQuotaDefaultDoesNotOpenLocalUsage(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	// A forbidden local read would block until this fixture writer closes.
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	holder := os.NewFile(uintptr(fd), path)
	defer holder.Close()
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(refetchBody))}, nil
	})}
	done := make(chan error, 1)
	go func() { _, _, err := newQuotaCollector(app).tick(t.Context()); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		holder.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("collector did not drain")
		}
		t.Fatal("ordinary watch opened the local usage file")
	}
}

func TestQuotaNewerAllResetLocalProjectionIsAuthoritative(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	hits, status := 0, http.StatusOK
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, float64(hits*10), start.Add(5*time.Hour), false)))}, nil
	})}
	collector := newQuotaCollector(app)
	for i := 0; i < 3; i++ {
		clock = start.Add(time.Duration(i) * 10 * time.Minute)
		report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
		if err != nil || len(samples) != 1 {
			t.Fatalf("prime %d: samples=%v err=%v", i, samples, err)
		}
		if i == 2 && report.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
			t.Fatalf("fixture has no numeric forecast: %+v", report)
		}
	}
	clock = start.Add(21 * time.Minute)
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	mod := clock.Add(-time.Second)
	writeFile(t, path, fmt.Sprintf(`{"fiveHour":{"usedPercent":95,"resetsAt":%d}}`, mod.Unix()))
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	cached, err := buildLsWithUsage(t.Context(), app, app.readState(), true, false)
	if err != nil || len(cached.Accounts) != 1 || cached.Accounts[0].Usage != nil {
		t.Fatalf("cached-only did not drop reset reading: %+v %v", cached, err)
	}
	for _, step := range []struct {
		name             string
		minute, wantHits int
		restart          bool
		wantState        string
	}{
		{"newer reset", 21, 3, false, string(constants.QuotaCacheReplay)},
		{"next tick", 22, 3, false, string(constants.QuotaCacheReplay)},
		{"restart with reset file", 23, 3, true, string(constants.QuotaCacheReplay)},
		{"scheduled failed probe", 30, 4, false, string(constants.QuotaRequestFailed)},
		{"failed probe restart", 31, 4, true, string(constants.QuotaCooldown)},
	} {
		t.Run(step.name, func(t *testing.T) {
			clock = start.Add(time.Duration(step.minute) * time.Minute)
			if step.restart {
				collector = newQuotaCollector(app)
			}
			if step.minute >= 30 {
				status = http.StatusServiceUnavailable
			}
			report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
			row := report.Accounts[0]
			if err != nil || hits != step.wantHits || len(samples) != 0 || row.State != constants.QuotaWatchState(step.wantState) || row.Usage != nil || len(row.Forecasts) != 0 {
				t.Fatalf("reset projection resurrected: hits=%d samples=%v row=%+v err=%v", hits, samples, row, err)
			}
			cache, writable := loadUsageCache(app.Paths.UsageCacheFile())
			entry, found := cache.byAccount(constants.ToolClaude, "main")
			if !writable || !found {
				t.Fatalf("missing cache entry: %+v", entry)
			}
			if step.minute < 30 {
				if entry.Origin != constants.UsageOriginRemote || !entry.ObservedAt.Equal(start.Add(20*time.Minute)) || len(entry.Windows) != 1 || entry.Windows[0].UsedPercent != 30 || entry.ProbedAt != nil {
					t.Fatalf("successful GET eligibility became a failure or lost its anchor: %+v", entry)
				}
			} else if entry.Origin != constants.UsageOriginLocal || entry.SourcePath != path || len(usagelimit.Fresh(entry.Windows, clock)) != 0 || entry.ProbedAt == nil || !entry.ProbedAt.Equal(start.Add(30*time.Minute)) {
				t.Fatalf("actual failure lost current local reset/backoff: %+v", entry)
			}
			cached, err := buildLsWithUsage(t.Context(), app, app.readState(), true, false)
			if err != nil || cached.Accounts[0].Usage != nil {
				t.Fatalf("cached-only resurrected old reading after watch save: %+v %v", cached, err)
			}
		})
	}
}
