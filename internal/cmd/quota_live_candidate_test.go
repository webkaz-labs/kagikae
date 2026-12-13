package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestRetainedLiveForecastOnlyRevalidatesCurrentEvidence(t *testing.T) {
	at := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	key := toolAccount{constants.ToolCodex, "main"}
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 35, ResetsAt: at.Add(2 * time.Hour)}
	long := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 45, ResetsAt: at.Add(24 * time.Hour)}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://chatgpt.com/backend-api/wham/usage", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer fixture")
	request.Header.Set("ChatGPT-Account-Id", "fixture")
	scope := quotaProbeScope(request, key.tool)
	forecast := func(w usagelimit.Window, seconds int64) usagelimit.Forecast {
		return usagelimit.Forecast{ID: w.ID, Minutes: w.Minutes, State: constants.ForecastNumeric, SecondsToLimit: &seconds, ResetsAt: w.ResetsAt}
	}
	for _, tc := range []struct {
		name              string
		now, revalidated  time.Time
		windows           []usagelimit.Window
		forecasts         []usagelimit.Forecast
		entry             usageEntry
		selectedFile      bool
		managedFile       bool
		wantReads         int
		wantFirstState    string
		wantForecastCount int
	}{
		{
			name: "clock earlier than previous verification", now: at.Add(time.Minute), revalidated: at.Add(2 * time.Minute),
			windows: []usagelimit.Window{short}, forecasts: []usagelimit.Forecast{forecast(short, 3600)},
		},
		{
			name: "rounded estimate lands at reset", now: at,
			windows: []usagelimit.Window{short}, forecasts: []usagelimit.Forecast{forecast(short, 7200)},
		},
		{
			name: "new cache receipt omits the only forecast window", now: at.Add(2 * time.Minute),
			windows: []usagelimit.Window{short, long}, forecasts: []usagelimit.Forecast{forecast(long, 3600)},
			entry: usageEntry{Origin: constants.UsageOriginRemote, ObservedAt: at.Add(time.Minute), Windows: []usagelimit.Window{short}},
		},
		{
			name: "one estimated crossing has passed", now: at.Add(2 * time.Minute),
			windows: []usagelimit.Window{short, long}, forecasts: []usagelimit.Forecast{forecast(short, 120), forecast(long, 3600)},
			wantReads: 1, wantFirstState: string(constants.ForecastStale), wantForecastCount: 2,
		},
		{
			name: "normal overview cache projection leaves the selected file unopened", now: at.Add(time.Minute),
			windows: []usagelimit.Window{short}, forecasts: []usagelimit.Forecast{forecast(short, 3600)},
			selectedFile: true,
		},
		{
			name: "normal overview cache projection leaves the dedicated file unopened", now: at.Add(time.Minute),
			windows: []usagelimit.Window{short}, forecasts: []usagelimit.Forecast{forecast(short, 3600)},
			managedFile: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := quotaSampledRow{
				live: true, scope: scope, snapshotAt: at, responseAt: at, revalidatedAt: tc.revalidated,
				usage: usageJSON{Windows: tc.windows}, forecasts: tc.forecasts,
			}
			reads := 0
			probe := quotaProbe{readLive: func(createLock bool) (*http.Request, func([]byte) bool, time.Time, bool) {
				if createLock {
					t.Fatal("refresh attempted to create the lock")
				}
				reads++
				return request, func([]byte) bool { return true }, tc.now, true
			}}
			collector := quotaCollector{
				series:            map[toolAccount]*quotaSeries{key: {live: true, scope: scope}},
				selectedCodexFile: tc.selectedFile,
			}
			if tc.managedFile {
				collector.readManagedCodexQuota = func(context.Context, *state.State, account.Account, bool) ([]byte, bool) {
					t.Fatal("refresh opened the dedicated Codex file")
					return nil, false
				}
			}
			row := quotaAccount{}
			kept := collector.retainProjectedQuota(key, probe, "", &prior, &row, usageView{}, tc.entry, tc.now)
			if kept != (tc.wantReads != 0) || reads != tc.wantReads || len(row.Forecasts) != tc.wantForecastCount {
				t.Fatalf("retained=%t reads=%d forecasts=%+v", kept, reads, row.Forecasts)
			}
			if kept && (row.Forecasts[0].State != constants.ForecastState(tc.wantFirstState) || row.Forecasts[0].SecondsToLimit != nil) {
				t.Fatalf("passed forecast still presents a numeric estimate: %+v", row.Forecasts[0])
			}
		})
	}
}

func TestQuotaLiveForecastWarmsUpAfterCacheOmitsWindow(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(fmt.Sprintf("refresh=%t", refresh), func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now().UTC()
			clock := start
			app.Now = func() time.Time { return clock }
			key := toolAccount{constants.ToolCodex, "main"}
			quotaTestAccount(t, app, key.tool, key.account, "")
			backend, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			saved, _ := quotaLiveLogin("owner", "owner", "workspace", start.Add(-time.Hour))
			live, _ := quotaLiveLogin("owner", "owner", "workspace", start.Add(2*time.Hour))
			if err := backend.Set(t.Context(), account.SecretRef(key.tool, key.account, "auth"), saved); err != nil {
				t.Fatal(err)
			}
			if _, err := app.mutateState(func(st *state.State) { st.Synced = map[string]string{key.tool: key.account} }); err != nil {
				t.Fatal(err)
			}
			collector := newQuotaCollector(app)
			collector.retained = map[toolAccount]quotaSampledRow{}
			collector.readLiveQuota = func(context.Context, *state.State, account.Account, bool) ([]byte, bool) { return live, true }
			reset := start.Add(5 * time.Hour)
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests++
				body := quotaResponse(key.tool, 20+clock.Sub(start).Minutes(), reset, false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			tick := func(minutes int, expected string) {
				t.Helper()
				clock = start.Add(time.Duration(minutes) * time.Minute)
				report, _, err := collector.tick(t.Context())
				if err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 1 || report.Accounts[0].Forecasts[0].State != constants.ForecastState(expected) {
					t.Fatalf("scheduled tick at minute %d: report=%+v err=%v", minutes, report, err)
				}
			}
			tick(0, string(constants.ForecastInsufficientHistory))
			tick(11, string(constants.ForecastInsufficientHistory))
			tick(22, string(constants.ForecastNumeric))
			path := app.Paths.UsageCacheFile()
			previous := readFile(t, path)
			if refresh {
				clock = start.Add(23 * time.Minute)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				report, samples, err := collector.collectUsage(t.Context(), true, true, nil)
				if err != nil || requests != 3 || len(samples) != 0 || len(report.Accounts) != 1 ||
					report.Accounts[0].SampledSnapshotAt != start.Add(22*time.Minute).Format(time.RFC3339Nano) ||
					len(report.Accounts[0].Forecasts) != 1 || report.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
					t.Fatalf("cache disappearance dropped revalidated evidence: report=%+v samples=%d requests=%d error=%v", report, len(samples), requests, err)
				}
			}
			saveUsageCache(path, usageCache{Entries: []usageEntry{{
				Tool: key.tool, Account: key.account, Origin: constants.UsageOriginRemote, ObservedAt: start.Add(30 * time.Minute),
				Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 35, ResetsAt: start.Add(24 * time.Hour)}},
			}}})
			if refresh {
				clock = start.Add(31 * time.Minute)
				report, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
				if err != nil || requests != 3 || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 0 {
					t.Fatalf("refresh reused an omitted forecast: report=%+v err=%v", report, err)
				}
				// A later reader can replace the shared cache again before the scheduled tick.
				writeFile(t, path, previous)
			}
			tick(41, string(constants.ForecastInsufficientHistory))
			if requests != 4 {
				t.Fatalf("expected four scheduled provider requests, got %d", requests)
			}
		})
	}
}

func quotaLiveLogin(user, bearerUser, workspace string, expiry time.Time) (data []byte, token string) {
	claims := func(name string) string {
		b := fmt.Appendf(nil, `{"exp":%d,"https://api.openai.com/auth":{"chatgpt_user_id":%q,"chatgpt_account_id":%q}}`, expiry.Unix(), name, workspace)
		return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(b) + ".fixture"
	}
	token = claims(bearerUser)
	return fmt.Appendf(nil, `{"auth_mode":"chatgpt","tokens":{"id_token":%q,"access_token":%q,"account_id":%q}}`, claims(user), token, workspace), token
}

func TestQuotaSharedFileWatchStaysOnSelectedAccount(t *testing.T) {
	const tool, owner, workspace = constants.ToolCodex, "fixture-person", "fixture-workspace"
	app := testApp(t, nil)
	start := app.Now().UTC()
	now := start
	app.Now = func() time.Time { return now }
	quotaTestAccount(t, app, tool, "main", "")
	quotaTestAccount(t, app, tool, "side", "")
	backend, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	for name, expires := range map[string]time.Time{"main": start.Add(-time.Hour), "side": start.Add(time.Hour)} {
		saved, _ := quotaLiveLogin(owner, owner, workspace, expires)
		if err := backend.Set(t.Context(), account.SecretRef(tool, name, "auth"), saved); err != nil {
			t.Fatal(err)
		}
	}
	selectAccount := func(name string) {
		t.Helper()
		if _, err := app.mutateState(func(st *state.State) { st.Active[tool] = name }); err != nil {
			t.Fatal(err)
		}
	}
	selectAccount("main")
	collector := newQuotaCollector(app)
	collector.sharedCodexAccount = "main"
	collector.sharedFullInventory = true
	collector.retained = map[toolAccount]quotaSampledRow{}
	live, bearer := quotaLiveLogin(owner, owner, workspace, start.Add(time.Hour))
	var reads, requests int
	collector.readLiveQuota = func(_ context.Context, st *state.State, acc account.Account, _ bool) ([]byte, bool) {
		reads++
		if acc.Name != "main" || !quotaSharedSelected(st, acc.Name) {
			t.Fatal("resolving an unrelated or no longer selected account")
		}
		return live, true
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Header.Get("Authorization") != "Bearer "+bearer || req.Header.Get("ChatGPT-Account-Id") != workspace {
			t.Fatal("request did not use the matching live file login")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			quotaResponse(tool, float64(25+requests*5), start.Add(5*time.Hour), false),
		))}, nil
	})}
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for i, want := range []string{string(constants.ForecastInsufficientHistory), string(constants.ForecastInsufficientHistory), string(constants.ForecastNumeric)} {
		now = start.Add(time.Duration(i) * 10 * time.Minute)
		report, samples, err := collector.tickWithUsage(t.Context(), true, func(baseline quotaSnapshot) error {
			if len(baseline.Accounts) != 2 || baseline.Accounts[0].State != constants.QuotaPending ||
				baseline.Accounts[1].Account != "side" || baseline.Accounts[1].State == constants.QuotaPending {
				t.Fatal("baseline must show the inventory and mark only the requested account pending")
			}
			return nil
		})
		if err != nil || len(report.Accounts) != 2 || len(samples) != 1 {
			t.Fatalf("tick %d did not produce one scoped observation: %v", i, err)
		}
		history.Samples = append(history.Samples, samples...)
		row := report.Accounts[0]
		if row.Account != "main" || row.State != constants.QuotaSampled || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastState(want) {
			t.Fatalf("tick %d has unexpected account, sample or forecast state", i)
		}
		other := report.Accounts[1]
		if other.Account != "side" || other.Credential != "" || len(other.Forecasts) != 0 {
			t.Fatal("the other account must remain display-only")
		}
	}
	report, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
	if err != nil || len(report.Accounts) != 2 || len(report.Accounts[0].Forecasts) != 0 || len(report.Accounts[1].Forecasts) != 0 ||
		reads != 3 || requests != 3 || collector.series[toolAccount{tool, "main"}] == nil {
		t.Fatal("refresh must leave shared file verification to scheduled ticks")
	}
	now = now.Add(10 * time.Minute)
	_, samples, err := collector.collectUsage(t.Context(), true, true, nil)
	if err != nil || len(samples) != 0 || reads != 3 || requests != 3 {
		t.Fatalf("stdin gap lookup used the shared live credential: reads=%d requests=%d samples=%d error=%v", reads, requests, len(samples), err)
	}
	if err := commitQuotaHistory(app.quotaHistoryFile(), history); err != nil {
		t.Fatal(err)
	}
	before, err := loadQuotaHistory(app.quotaHistoryFile())
	if err != nil || len(before.Samples) != 3 {
		t.Fatalf("expected three persisted observations before rotation: %v", err)
	}
	revocations := 0
	collector.revokeHistorySeed = func(key toolAccount, generation string) error {
		revocations++
		if !history.revokeSeed(key, generation) {
			t.Fatal("rotating the shared login did not revoke the prior history seed")
		}
		return commitQuotaHistory(app.quotaHistoryFile(), history)
	}
	live, bearer = quotaLiveLogin(owner, owner, workspace, start.Add(2*time.Hour))
	rotated, samples, err := collector.tickWithUsage(t.Context(), true, nil)
	if err != nil || len(rotated.Accounts) != 2 || len(samples) != 1 || reads != 4 || requests != 4 || revocations != 1 {
		t.Fatalf("rotation result: accounts=%d samples=%d reads=%d requests=%d revocations=%d err=%v",
			len(rotated.Accounts), len(samples), reads, requests, revocations, err)
	}
	row := rotated.Accounts[0]
	if row.State != constants.QuotaCredentialChanged || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastInsufficientHistory {
		t.Fatal("the first rotated observation must start a new forecast")
	}
	history.Samples = append(history.Samples, samples...)
	if err := commitQuotaHistory(app.quotaHistoryFile(), history); err != nil {
		t.Fatal(err)
	}
	persisted, err := loadQuotaHistory(app.quotaHistoryFile())
	if err != nil || len(persisted.Samples) != 4 || persisted.Samples[3] != samples[0] || samples[0].AccountGeneration == "" {
		t.Fatalf("history must include the rotated observation: %v", err)
	}
	for i, want := range before.Samples {
		if want.AccountGeneration != samples[0].AccountGeneration {
			t.Fatalf("previous observation %d must belong to the same capture", i)
		}
		want.AccountGeneration = ""
		if persisted.Samples[i] != want {
			t.Fatalf("rotation must preserve previous observation %d with only its restart marker removed", i)
		}
	}
	reopened := newQuotaCollectorWithHistory(app, persisted.Samples)
	reopened.sharedCodexAccount = "main"
	reopened.sharedFullInventory = true
	reopened.readLiveQuota = collector.readLiveQuota
	for i, want := range []string{string(constants.ForecastInsufficientHistory), string(constants.ForecastInsufficientHistory), string(constants.ForecastNumeric)} {
		now = now.Add(10 * time.Minute)
		result, fresh, err := reopened.tickWithUsage(t.Context(), true, nil)
		if err != nil || len(result.Accounts) != 2 || len(fresh) != 1 || reads != 5+i || requests != 5+i {
			t.Fatalf("restarted tick %d: accounts=%d samples=%d reads=%d requests=%d err=%v", i, len(result.Accounts), len(fresh), reads, requests, err)
		}
		row := result.Accounts[0]
		if row.State != constants.QuotaSampled || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastState(want) {
			t.Fatalf("restarted tick %d: state=%q forecasts=%+v, want sampled with %q", i, row.State, row.Forecasts, want)
		}
	}
	collector = reopened
	collector.revokeHistorySeed = func(toolAccount, string) error {
		t.Error("a deselected shared account was not checked for a saved request scope")
		return nil
	}
	selectAccount("side")
	now = now.Add(10 * time.Minute)
	report, samples, err = collector.tickWithUsage(t.Context(), true, nil)
	if err != nil || len(report.Accounts) != 2 || report.Accounts[0].State != constants.QuotaWatchUnavailable ||
		report.Accounts[1].Active == nil || !*report.Accounts[1].Active || len(samples) != 0 || reads != 7 || requests != 7 {
		t.Fatal("full inventory must show the new selection without collecting for it")
	}
	collector.sharedFullInventory = false
	report, samples, err = collector.tick(t.Context())
	if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaWatchUnavailable ||
		len(samples) != 0 || reads != 7 || requests != 7 {
		t.Fatal("watch continued collecting after the shared selection changed")
	}
}

func TestQuotaSharedFileProjectionKeepsOtherCodexCreatorEvidence(t *testing.T) {
	app := testApp(t, nil)
	_, st := seedVetoCodex(t, app, vetoMainID, vetoSideID)
	st.Active[constants.ToolCodex] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	writeRollout(t, sharedCodexHome(app), vetoSideID)
	collector := newQuotaCollector(app)
	collector.sharedCodexAccount = "main"
	collector.sharedFullInventory = true
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected provider request")
		return nil, nil
	})}
	check := func(report quotaSnapshot, err error) {
		t.Helper()
		if err != nil || len(report.Accounts) != 2 || report.Accounts[0].Account != "main" || report.Accounts[0].Usage != nil || report.Accounts[1].Account != "side" {
			t.Fatal("projection must keep the inventory without attributing another account's rollout to main")
		}
	}
	check(app.projectQuotaSnapshot(t.Context(), nil, collector))
	report, _, err := collector.tickWithUsage(t.Context(), true, nil)
	check(report, err)
}

func TestQuotaWatchChecksCapturedExpiryPerAccount(t *testing.T) {
	const owner, workspace = "fixture-person", "fixture-workspace"
	for _, tc := range []struct {
		name           string
		liveFile       bool
		earlier        bool
		retry          bool
		invalidCapture bool
	}{
		{name: "baseline without live file"},
		{name: "baseline with live file", liveFile: true},
		{name: "expired capture has contradictory claims", liveFile: true, invalidCapture: true},
		{name: "earlier account with live file", liveFile: true, earlier: true},
		{name: "delayed backend retry with live file", liveFile: true, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuotaSourceFixture(t)
			app := f.app
			start := app.Now().UTC().Truncate(time.Second)
			clock := start
			app.Now = func() time.Time { return clock }
			quotaTestAccount(t, app, f.key.tool, f.key.account, "")
			if tc.earlier {
				quotaTestAccount(t, app, constants.ToolClaude, "main", "")
			}
			backend, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			saved, _ := quotaLiveLogin(owner, owner, workspace, start.Add(time.Second))
			if tc.invalidCapture {
				saved, _ = quotaLiveLogin(owner, "fixture-other", workspace, start.Add(-time.Second))
			}
			if err := backend.Set(t.Context(), account.SecretRef(f.key.tool, f.key.account, "auth"), saved); err != nil {
				t.Fatal(err)
			}
			if tc.retry {
				app.backendForTest = &quotaRetryBackend{Backend: backend, onRetry: func() { clock = start.Add(time.Second) }}
			}
			live, token := quotaLiveLogin(owner, owner, workspace, start.Add(time.Hour))
			writeFile(t, f.auth, string(live))
			watchLock, err := app.acquireNamedLock("quota-history", quotaBusy)
			if err != nil {
				t.Fatal(err)
			}
			defer watchLock.Release()
			collector := newQuotaCollector(app)
			if tc.liveFile {
				collector.readLiveQuota = app.readQuotaLiveCodexFile
			}
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if tc.earlier && req.URL.Host == "api.anthropic.com" {
					clock = start.Add(time.Second)
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 35, start.Add(time.Hour), false)))}, nil
				}
				requests++
				status := http.StatusOK
				if !tc.liveFile || req.Header.Get("Authorization") != "Bearer "+token || req.Header.Get("ChatGPT-Account-Id") != workspace {
					t.Error("expired captured credential reached the transport")
					status = http.StatusUnauthorized
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(quotaResponse(f.key.tool, 35, start.Add(time.Hour), false)))}, nil
			})}
			var baseline func(quotaSnapshot) error
			if !tc.earlier && !tc.retry {
				baseline = func(initial quotaSnapshot) error {
					want := constants.QuotaPending
					if tc.invalidCapture {
						want = constants.QuotaWatchUnavailable
					}
					if len(initial.Accounts) != 1 || initial.Accounts[0].State != want {
						t.Fatalf("unexpected baseline eligibility, want %s", want)
					}
					clock = start.Add(time.Second)
					return nil
				}
			}
			report, _, err := collector.tickWithUsage(t.Context(), true, baseline)
			wantState, wantRequests := constants.QuotaWatchUnavailable, 0
			if tc.liveFile && !tc.invalidCapture {
				wantState, wantRequests = constants.QuotaSampled, 1
			}
			index := 0
			if tc.earlier {
				index = 1
			}
			if err != nil || len(report.Accounts) != index+1 || report.Accounts[index].Tool != constants.ToolCodex ||
				report.Accounts[index].State != wantState || report.Accounts[index].RequestAuthentication != "" || requests != wantRequests {
				t.Fatalf("dispatch did not respect expiry boundary: accounts=%+v requests=%d err=%v", report.Accounts, requests, err)
			}
			if requests == 1 && !collector.scheduleFrom.Equal(clock) {
				t.Fatal("next tick cadence started before the actual usage request")
			}
			// A capture the file cannot replace formed no request.
			if row := report.Accounts[index]; tc.liveFile && tc.invalidCapture && row.UnavailableReason != constants.QuotaSavedCredentialUnusable {
				t.Fatalf("unusable capture reason = %q", row.UnavailableReason)
			}
		})
	}
}

type quotaRetryBackend struct {
	secret.Backend
	onRetry func()
	read    bool
}

func (b *quotaRetryBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if !b.read {
		b.read = true
		return nil, false, errors.New("fixture backend read failed")
	}
	b.onRetry()
	return b.Backend.Get(ctx, key)
}

func TestQuotaIsolatedLiveChecksPersistOnlyConclusiveSavedScopeFailure(t *testing.T) {
	for _, test := range []struct {
		name                   string
		read, rollback, revoke bool
	}{
		{name: "unusable capture", revoke: true},
		{name: "live read unavailable", read: true},
		{name: "clock rollback after probe start", rollback: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := testApp(t, nil)
			const tool = constants.ToolCodex
			quotaTestAccount(t, app, tool, "main", "")
			payload := []byte(`{"OPENAI_API_KEY":"fixture-key"}`)
			if test.read {
				payload, _ = quotaLiveLogin("fixture-user", "fixture-user", "fixture-workspace", app.Now().Add(-time.Hour))
			}
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(tool, "main", "auth"), payload); err != nil {
				t.Fatal(err)
			}
			if _, err := app.mutateState(func(st *state.State) { st.Synced = map[string]string{tool: "main"} }); err != nil {
				t.Fatal(err)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("unresolved credential reached the provider")
				return nil, nil
			})}
			var clockSteps []time.Duration
			if test.rollback {
				start := app.Now()
				clockSteps = []time.Duration{0, 0, 0, 30 * time.Second, 10 * time.Second, 10 * time.Second}
				app.Now = func() time.Time {
					if len(clockSteps) == 0 {
						t.Fatal("unexpected clock read")
					}
					value := start.Add(clockSteps[0])
					clockSteps = clockSteps[1:]
					return value
				}
			}
			collector := newQuotaCollector(app)
			var read, revoked bool
			collector.readLiveQuota = func(context.Context, *state.State, account.Account, bool) ([]byte, bool) {
				read = true
				return nil, false
			}
			collector.revokeHistorySeed = func(toolAccount, string) error {
				revoked = true
				return nil
			}
			report, _, err := collector.tick(t.Context())
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaWatchUnavailable || read != test.read || revoked != test.revoke || len(clockSteps) != 0 {
				t.Fatalf("isolated saved check: read=%v revoked=%v pending clock reads=%d report=%+v err=%v", read, revoked, len(clockSteps), report, err)
			}
		})
	}
}

func TestQuotaLiveCandidateUsesVerifiedIsolatedBearer(t *testing.T) {
	const outsideTrial = "account outside Codex isolated selection"
	const unverifiable = "Codex file login could not be verified"
	const fetched = "fetched with current Codex login"
	const tool = constants.ToolCodex
	const workspace = "fixture-workspace"
	const owner = "fixture-person"
	app := testApp(t, nil)
	start := app.Now().UTC()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, tool, "main", "")
	quotaTestAccount(t, app, tool, "side", "")
	backend, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	saved, savedToken := quotaLiveLogin(owner, owner, workspace, start.Add(-time.Hour))
	ref := account.SecretRef(tool, "main", "auth")
	if err := backend.Set(t.Context(), ref, saved); err != nil {
		t.Fatal(err)
	}
	altSaved, _ := quotaLiveLogin("fixture-other", "fixture-other", "fixture-other-workspace", start.Add(-time.Hour))
	if err := backend.Set(t.Context(), account.SecretRef(tool, "side", "auth"), altSaved); err != nil {
		t.Fatal(err)
	}
	if _, err := app.mutateState(func(st *state.State) { st.Synced = map[string]string{tool: "main"} }); err != nil {
		t.Fatal(err)
	}
	collector := newQuotaCollector(app)
	collector.retained = map[toolAccount]quotaSampledRow{}
	// The file-trial diagnosis of an unselected expired capture leaves its
	// restart history alone.
	sideRevocations := 0
	collector.revokeHistorySeed = func(key toolAccount, _ string) error {
		if key.account == "side" {
			sideRevocations++
		}
		return nil
	}
	live, liveToken := quotaLiveLogin(owner, owner, workspace, start.Add(time.Hour))
	firstLiveToken := liveToken
	reads, requests := 0, 0
	var refreshing bool
	var resolveDelay time.Duration
	collector.readLiveQuota = func(_ context.Context, _ *state.State, acc account.Account, createLock bool) ([]byte, bool) {
		if acc.Tool != tool || acc.Name != "main" {
			t.Fatal("resolver asked about an unrelated account")
		}
		if createLock == refreshing {
			t.Fatal("live credential read used the wrong state lock policy")
		}
		reads++
		clock = clock.Add(resolveDelay)
		return live, true
	}
	status := http.StatusOK
	reset := start.Add(5 * time.Hour)
	var capWithReadError bool
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+liveToken ||
			req.Header.Get("ChatGPT-Account-Id") != workspace {
			t.Fatal("provider received an unverified request")
		}
		body := quotaResponse(tool, float64(15+requests*5), reset, false)
		var reader io.Reader = strings.NewReader(body)
		if capWithReadError {
			body += strings.Repeat(" ", usageBodyLimit-len(body))
			reader = iotest.DataErrReader(io.MultiReader(strings.NewReader(body), failingReader{err: iotest.ErrTimeout}))
		}
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(reader),
		}, nil
	})}

	checkReasons := func(report quotaSnapshot, wantSelectionReason, wantVerificationReason, wantFetched bool) {
		t.Helper()
		_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
		if strings.Contains(out, "codex/side: quota unavailable; "+outsideTrial) != wantSelectionReason ||
			strings.Contains(out, "codex/main: quota unavailable; "+unverifiable) != wantVerificationReason ||
			strings.Contains(out, outsideTrial) != wantSelectionReason || strings.Contains(out, unverifiable) != wantVerificationReason ||
			strings.Contains(out, fetched) != wantFetched ||
			strings.Count(out, outsideTrial) > 1 || strings.Count(out, unverifiable) > 1 || strings.Count(out, fetched) > 1 {
			t.Fatalf("unexpected Codex file trial diagnostics: %q", out)
		}
	}
	check := func(report quotaSnapshot, wantMain, requestAuth string) {
		t.Helper()
		if len(report.Accounts) != 2 || report.Accounts[0].Account != "main" || report.Accounts[0].State != constants.QuotaWatchState(wantMain) ||
			report.Accounts[0].RequestAuthentication != constants.QuotaRequestAuthentication(requestAuth) || report.Accounts[1].State != constants.QuotaWatchUnavailable {
			t.Fatalf("expected fresh scope result=%s auth=%s and unrelated account unavailable, got %+v", wantMain, requestAuth, report.Accounts)
		}
	}
	first, samples, err := collector.tickWithUsage(t.Context(), true, func(baseline quotaSnapshot) error {
		if reads != 0 || requests != 0 || baseline.Phase != constants.QuotaPhaseBaseline {
			t.Fatalf("baseline ran acquisition: reads=%d requests=%d phase=%s", reads, requests, baseline.Phase)
		}
		check(baseline, string(constants.QuotaPending), "")
		if row := baseline.Accounts[0]; row.LiveFileStatus != "" || len(row.Forecasts) != 0 {
			t.Fatal("baseline asserted successful live acquisition")
		}
		checkReasons(baseline, false, false, false)
		return nil
	})
	if err != nil || reads != 1 || requests != 1 || len(samples) != 1 {
		t.Fatalf("first sample did not use live fallback exactly once: reads=%d requests=%d samples=%d err=%v", reads, requests, len(samples), err)
	}
	check(first, string(constants.QuotaSampled), "")
	checkReasons(first, true, false, true)
	// The trial applies only to an expired capture, so its row names that expiry
	// whether or not live_file_status is requested.
	for _, row := range first.Accounts {
		if row.Account == "side" && (row.State != constants.QuotaWatchUnavailable || row.UnavailableReason != constants.QuotaSavedAccessExpired) {
			t.Fatalf("file-trial row without its expiry reason: %+v", row)
		}
	}
	if sideRevocations != 0 {
		t.Fatalf("file-trial diagnosis revoked restart history %d times", sideRevocations)
	}
	clock = start.Add(time.Minute)
	projected, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
	if err != nil || reads != 1 || requests != 1 {
		t.Fatalf("stdin projection touched live credentials or provider: reads=%d requests=%d err=%v", reads, requests, err)
	}
	check(projected, string(constants.QuotaCacheReplay), "")
	checkReasons(projected, false, false, false)
	if row := projected.Accounts[0]; row.Usage == nil || row.Usage.Observation == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryCacheReplay ||
		row.Usage.ObservedAt != start.Format(time.RFC3339Nano) || row.SampledSnapshotAt != "" || len(row.Forecasts) != 0 {
		t.Fatalf("projection presented earlier usage as newly sampled: %+v", row)
	}
	replay, none, err := collector.tick(t.Context())
	if err != nil || reads != 1 || requests != 1 || len(none) != 0 {
		t.Fatalf("cache replay touched live credentials or added evidence: reads=%d requests=%d samples=%d err=%v", reads, requests, len(none), err)
	}
	check(replay, string(constants.QuotaCacheReplay), "")
	checkReasons(replay, true, false, false)
	if len(replay.Accounts[0].Forecasts) != 0 {
		t.Fatal("cache replay presented a live forecast")
	}
	clock = start.Add(11 * time.Minute)
	second, secondSamples, err := collector.tick(t.Context())
	if err != nil || reads != 2 || requests != 2 || len(secondSamples) != 1 {
		t.Fatalf("second sample did not continue verified scope: reads=%d requests=%d samples=%d err=%v", reads, requests, len(secondSamples), err)
	}
	check(second, string(constants.QuotaSampled), "")
	clock = start.Add(22 * time.Minute)
	third, thirdSamples, err := collector.tick(t.Context())
	if err != nil || reads != 3 || requests != 3 || len(thirdSamples) != 1 {
		t.Fatalf("third sample did not continue verified scope: reads=%d requests=%d samples=%d err=%v", reads, requests, len(thirdSamples), err)
	}
	check(third, string(constants.QuotaSampled), "")
	if len(third.Accounts[0].Forecasts) != 1 || third.Accounts[0].Forecasts[0].State != constants.ForecastNumeric ||
		third.Accounts[0].Forecasts[0].SecondsToLimit == nil || *third.Accounts[0].Forecasts[0].SecondsToLimit != 9240 {
		t.Fatalf("three matched responses failed to produce the expected forecast: %+v", third.Accounts[0].Forecasts)
	}
	history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: append(append(samples, secondSamples...), thirdSamples...)}
	if err := writeQuotaHistory(app.quotaHistoryFile(), &history, clock); err != nil {
		t.Fatal(err)
	}

	cacheBefore := readFile(t, app.Paths.UsageCacheFile())
	historyBefore := readFile(t, app.quotaHistoryFile())
	matchingLive := live
	rotatedLive, _ := quotaLiveLogin(owner, owner, workspace, start.Add(2*time.Hour))
	refreshing = true
	refreshReports := []quotaSnapshot{}
	for i, step := range []struct {
		name    string
		login   []byte
		read    bool
		retains bool
	}{
		{"first matching refresh", matchingLive, true, true},
		{"repeated matching refresh", matchingLive, true, true},
		{"bearer changed", rotatedLive, true, false},
		{"previous bearer cannot revive receipt", matchingLive, false, false},
	} {
		t.Run(step.name, func(t *testing.T) {
			clock = start.Add(time.Duration(23+i) * time.Minute)
			live = step.login
			wantReads := reads
			if step.read {
				wantReads++
			}
			report, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
			if err != nil || reads != wantReads || requests != 3 || len(report.Accounts) != 2 {
				t.Fatalf("refresh reads=%d want %d, requests=%d err=%v", reads, wantReads, requests, err)
			}
			if !report.ObservedAt.Equal(clock) || readFile(t, app.Paths.UsageCacheFile()) != cacheBefore ||
				readFile(t, app.quotaHistoryFile()) != historyBefore {
				t.Fatal("read-only refresh changed quota data or did not advance the report time")
			}
			row := report.Accounts[0]
			if !step.retains {
				if row.SampledSnapshotAt != "" || len(row.Forecasts) != 0 || row.State != constants.QuotaCacheReplay {
					t.Fatalf("refresh reused a mismatched receipt: %+v", row)
				}
			} else if row.State != constants.QuotaSampled || row.SampledSnapshotAt != third.ObservedAt.Format(time.RFC3339Nano) ||
				row.Usage == nil || row.Usage.Observation == nil || *row.Usage.Observation != *third.Accounts[0].Usage.Observation ||
				len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastNumeric ||
				row.Forecasts[0].SecondsToLimit == nil || *row.Forecasts[0].SecondsToLimit != 9240 {
				t.Fatalf("refresh lost or redated its forecast: %+v", row)
			}
			refreshReports = append(refreshReports, report)
		})
	}
	refreshing = false

	clock = start.Add(32 * time.Minute)
	live, _ = quotaLiveLogin(owner, "fixture-wrong-bearer", workspace, start.Add(2*time.Hour))
	mismatched, none, err := collector.tick(t.Context())
	if err != nil || reads != 7 || requests != 3 || len(none) != 0 {
		t.Fatalf("mismatched bearer regressed to request: reads=%d requests=%d samples=%d err=%v", reads, requests, len(none), err)
	}
	check(mismatched, string(constants.QuotaWatchUnavailable), "")
	checkReasons(mismatched, true, true, false)

	clock = start.Add(33 * time.Minute)
	reopened := newQuotaCollectorWithHistory(app, history.Samples)
	reopened.readLiveQuota = collector.readLiveQuota
	live, liveToken = quotaLiveLogin(owner, owner, workspace, start.Add(3*time.Hour))
	status = http.StatusOK
	afterRestart, _, err := reopened.tick(t.Context())
	if err != nil || reads != 8 || requests != 4 {
		t.Fatalf("expected fresh response across restart, reads=%d requests=%d err=%v", reads, requests, err)
	}
	check(afterRestart, string(constants.QuotaSampled), "")
	if f := afterRestart.Accounts[0].Forecasts; len(f) != 1 || f[0].State != constants.ForecastInsufficientHistory {
		t.Fatalf("restart unexpectedly bridged a live credential gap: %+v", f)
	}

	clock = start.Add(44 * time.Minute)
	status = http.StatusUnauthorized
	live, liveToken = quotaLiveLogin(owner, owner, workspace, start.Add(4*time.Hour))
	rejected, none, err := reopened.tick(t.Context())
	if err != nil || reads != 9 || requests != 5 || len(none) != 0 {
		t.Fatalf("rotation and auth rejection were not independent: reads=%d requests=%d samples=%d err=%v", reads, requests, len(none), err)
	}
	check(rejected, string(constants.QuotaCredentialChanged), string(constants.QuotaRequestAuthRejected))
	checkReasons(rejected, true, false, false)
	clock = start.Add(45 * time.Minute)
	cooldown, none, err := reopened.tick(t.Context())
	if err != nil || reads != 9 || requests != 5 || len(none) != 0 {
		t.Fatalf("cooldown touched live credentials or added evidence: reads=%d requests=%d samples=%d err=%v", reads, requests, len(none), err)
	}
	check(cooldown, string(constants.QuotaCooldown), "")
	checkReasons(cooldown, true, false, false)

	clock = start.Add(55 * time.Minute)
	live, liveToken = quotaLiveLogin(owner, owner, workspace, clock.Add(time.Minute))
	resolveDelay = 2 * time.Minute
	expired, none, err := reopened.tick(t.Context())
	if err != nil || reads != 10 || requests != 5 || len(none) != 0 {
		t.Fatalf("bearer expired during resolution reached the provider: reads=%d requests=%d samples=%d err=%v", reads, requests, len(none), err)
	}
	check(expired, string(constants.QuotaWatchUnavailable), "")
	checkReasons(expired, true, true, false)

	clock = start.Add(58 * time.Minute)
	live, liveToken = quotaLiveLogin(owner, owner, workspace, start.Add(5*time.Hour))
	resolveDelay, status = 0, http.StatusOK
	rotated, newSamples, err := reopened.tick(t.Context())
	if err != nil || reads != 11 || requests != 6 || len(newSamples) != 1 {
		t.Fatalf("rotated live bearer failed after eligible acquisition: reads=%d requests=%d samples=%d err=%v", reads, requests, len(newSamples), err)
	}
	check(rotated, string(constants.QuotaSampled), "")
	if f := rotated.Accounts[0].Forecasts; len(f) != 1 || f[0].State != constants.ForecastInsufficientHistory {
		t.Fatalf("new scope borrowed earlier forecast evidence: %+v", f)
	}
	for _, next := range []struct {
		minutes int
		state   string
	}{
		{68, string(constants.ForecastInsufficientHistory)},
		{78, string(constants.ForecastNumeric)},
		{88, string(constants.QuotaRequestFailed)},
		{89, string(constants.QuotaCooldown)},
		{98, string(constants.ForecastInsufficientHistory)},
		{108, string(constants.ForecastInsufficientHistory)},
		{118, string(constants.ForecastNumeric)},
	} {
		clock = start.Add(time.Duration(next.minutes) * time.Minute)
		capWithReadError = constants.QuotaWatchState(next.state) == constants.QuotaRequestFailed
		readsBefore, requestsBefore := reads, requests
		report, samples, err := reopened.tick(t.Context())
		if err != nil || len(report.Accounts) != 2 {
			t.Fatalf("minute %d: invalid snapshot: %v", next.minutes, err)
		}
		row := report.Accounts[0]
		switch constants.QuotaWatchState(next.state) {
		case constants.QuotaRequestFailed, constants.QuotaCooldown:
			if row.State != constants.QuotaWatchState(next.state) || len(samples) != 0 || len(row.Forecasts) != 0 {
				t.Fatalf("minute %d: expected %s without quota evidence", next.minutes, next.state)
			}
			if constants.QuotaWatchState(next.state) == constants.QuotaCooldown && (reads != readsBefore || requests != requestsBefore) {
				t.Fatal("response rejection did not preserve the acquisition cooldown")
			}
		default:
			if row.State != constants.QuotaSampled || len(samples) != 1 ||
				len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastState(next.state) {
				t.Fatalf("minute %d: expected forecast state %s, got %+v", next.minutes, next.state, row.Forecasts)
			}
		}
	}
	if current, found, err := backend.Get(t.Context(), ref); err != nil || !found || string(current) != string(saved) {
		t.Fatal("live fallback changed the snapshot")
	}
	checkRedaction := func(raw []byte) {
		t.Helper()
		for _, private := range []string{savedToken, firstLiveToken, liveToken, workspace, owner, "Authorization"} {
			if strings.Contains(string(raw), private) {
				t.Fatal("private quota request context escaped")
			}
		}
	}
	for _, datum := range []any{first, projected, replay, second, third, refreshReports, rejected, mismatched, cooldown, expired, rotated} {
		raw, err := json.Marshal(datum)
		if err != nil {
			t.Fatal(err)
		}
		checkRedaction(raw)
		if strings.Contains(string(raw), outsideTrial) || strings.Contains(string(raw), unverifiable) {
			t.Fatal("localized diagnostic escaped text output")
		}
	}
	for _, path := range []string{app.quotaHistoryFile(), app.Paths.UsageCacheFile()} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		checkRedaction(raw)
	}
}

func TestQuotaWatchCodexLiveFileOptIn(t *testing.T) {
	const owner = "fixture-person"
	const workspace = "fixture-workspace"
	for _, tc := range []struct {
		name           string
		flag           bool
		report         bool
		reportUsed     bool
		setup          func(*testing.T, quotaSourceFixture)
		responseFields string
		truncated      bool
		expiredWindow  bool
		savedUsable    bool
		sideAPIKey     bool
		lateRollback   bool
		want           constants.QuotaWatchState
		wantStatus     string
	}{
		{name: "default has no live request", report: true, reportUsed: true, want: constants.QuotaWatchUnavailable},
		{name: "explicit opt-in uses selected file", flag: true, want: constants.QuotaSampled},
		{name: "legacy status has no success value", flag: true, report: true, want: constants.QuotaSampled},
		{name: "API key has no isolated file hint", flag: true, report: true, sideAPIKey: true, want: constants.QuotaSampled},
		{name: "saved token supplies its own response", flag: true, reportUsed: true, savedUsable: true, want: constants.QuotaSampled},
		{name: "expired response window does not supply a reading", flag: true, reportUsed: true, expiredWindow: true, want: constants.QuotaRequestFailed},
		{name: "late clock rollback withholds source evidence", flag: true, reportUsed: true, lateRollback: true, want: constants.QuotaSampled},
		{
			name: "response names the expected owner", flag: true, reportUsed: true, wantStatus: "file_login_sampled",
			responseFields: `"account_id":"` + workspace + `","user_id":"` + owner + `",`, want: constants.QuotaSampled,
		},
		{
			name: "response leaves optional owner unknown", flag: true,
			responseFields: `"account_id":null,"user_id":null,`, want: constants.QuotaSampled,
		},
		{
			name: "response names another user in the same workspace", flag: true, reportUsed: true,
			responseFields: `"account_id":"` + workspace + `","user_id":"fixture-response-other-user",`, want: constants.QuotaRequestFailed,
		},
		{
			name: "response names another workspace without a user", flag: true,
			responseFields: `"account_id":"fixture-response-other-workspace",`, want: constants.QuotaRequestFailed,
		},
		{
			name: "response has malformed owner", flag: true,
			responseFields: `"user_id":52,`, want: constants.QuotaRequestFailed,
		},
		{
			name: "response has ambiguous owner alias", flag: true,
			responseFields: `"USER_ID":"` + owner + `",`, want: constants.QuotaRequestFailed,
		},
		{
			name: "response has camel-case owner alias", flag: true,
			responseFields: `"userId":"` + owner + `",`, want: constants.QuotaRequestFailed,
		},
		{
			name: "response repeats owner", flag: true,
			responseFields: `"user_id":"fixture-response-other-user","user_id":"` + owner + `",`, want: constants.QuotaRequestFailed,
		},
		{name: "response reaches read cap with a valid prefix", flag: true, truncated: true, want: constants.QuotaRequestFailed},
		{name: "selection moved to shared", flag: true, report: true, setup: func(t *testing.T, f quotaSourceFixture) {
			f.tick.Active[f.key.tool] = f.key.account
			delete(f.tick.Synced, f.key.tool)
			if err := state.Save(f.app.Paths.StateFile(), f.tick); err != nil {
				t.Fatal(err)
			}
		}, want: constants.QuotaWatchUnavailable, wantStatus: string(constants.QuotaLiveFileNotSelected)},
		{name: "selected keyring setting is refused", flag: true, report: true, setup: func(t *testing.T, f quotaSourceFixture) {
			writeFile(t, f.config, "cli_auth_credentials_store = \"keyring\"\n")
		}, want: constants.QuotaWatchUnavailable, wantStatus: string(constants.QuotaLiveFileUnverified)},
		{name: "redirected saved credential reference is refused", flag: true, setup: func(t *testing.T, f quotaSourceFixture) {
			dir := f.app.Paths.AccountDir(f.key.tool, f.key.account)
			acc, found, err := account.Load(dir)
			if err != nil || !found {
				t.Fatalf("load fixture account: found=%t err=%v", found, err)
			}
			auth := acc.Artifacts["auth"]
			auth.SecretRef = account.SecretRef(f.key.tool, "side", "auth")
			acc.Artifacts["auth"] = auth
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
		}, want: constants.QuotaWatchUnavailable},
		{name: "mismatched live login is refused", flag: true, setup: func(t *testing.T, f quotaSourceFixture) {
			wrong, _ := quotaLiveLogin("fixture-other", "fixture-other", workspace, f.app.Now().Add(time.Hour))
			writeFile(t, f.auth, string(wrong))
		}, want: constants.QuotaWatchUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQuotaSourceFixture(t)
			app := f.app
			getenv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == constants.QuotaLiveFileStatusEnv && tc.report || key == constants.QuotaLiveFileUsedEnv && tc.reportUsed {
					return "1"
				}
				if key == constants.QuotaLiveFileStatusEnv || key == constants.QuotaLiveFileUsedEnv {
					return ""
				}
				return getenv(key)
			}
			stateLockPath := lock.Path(app.Paths.LocksDir(), lockNameState)
			start := app.Now().UTC()
			saved, savedToken := quotaLiveLogin(owner, owner, workspace, start.Add(-time.Hour))
			live, liveToken := quotaLiveLogin(owner, owner, workspace, start.Add(time.Hour))
			writeFile(t, f.auth, string(live))
			backend, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"main", "side"} {
				quotaTestAccount(t, app, f.key.tool, name, "")
				payload := saved
				if name == "main" && tc.savedUsable {
					payload, savedToken = quotaLiveLogin(owner, owner, workspace, start.Add(3*time.Hour))
				}
				if name == "side" && tc.sideAPIKey {
					payload = []byte(`{"auth_mode":"apikey","OPENAI_API_KEY":"fixture-api-key"}`)
				}
				if err := backend.Set(t.Context(), account.SecretRef(f.key.tool, name, "auth"), payload); err != nil {
					t.Fatal(err)
				}
			}
			if tc.setup != nil {
				tc.setup(t, f)
			}
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				wantToken := liveToken
				if tc.savedUsable {
					wantToken = savedToken
				} else {
					if info, err := os.Lstat(stateLockPath); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() != 0 {
						t.Error("opt-in read after a runtime reset did not leave an empty private state lock")
					}
					writer, err := app.acquireNamedLock(lockNameState, busyRecordingState)
					if err != nil {
						t.Error("watch held the state lock across the provider request")
					} else {
						writer.Release()
					}
				}
				if !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+wantToken ||
					req.Header.Get("ChatGPT-Account-Id") != workspace {
					t.Error("wrong credential or target reached the probe")
				}
				reset := start.Add(2 * time.Hour)
				if tc.expiredWindow {
					reset = start.Add(-time.Minute)
				}
				if tc.lateRollback {
					completed := false
					app.Now = func() time.Time {
						if !completed {
							completed = true
							return start
						}
						return start.Add(-time.Second)
					}
				}
				body := quotaResponse(f.key.tool, 35, reset, false)
				body = "{" + tc.responseFields + strings.TrimPrefix(body, "{")
				if tc.truncated {
					body += strings.Repeat(" ", usageBodyLimit-len(body)) + `{"user_id":"fixture-response-other-user"}`
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			})}
			before := map[string]string{}
			for _, path := range []string{app.Paths.StateFile(), f.fragment, f.auth, f.siblingAuth} {
				before[path] = readFile(t, path)
			}
			ticks := make(chan time.Time)
			close(ticks)
			code, raw := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{codexLiveFile: tc.flag}, nil)
			})
			var report quotaSnapshot
			if code != constants.ExitOK || json.Unmarshal([]byte(raw), &report) != nil ||
				len(report.Accounts) != 2 || report.Accounts[0].Account != "main" ||
				report.Accounts[0].State != tc.want || report.Accounts[1].Account != "side" ||
				report.Accounts[1].State != constants.QuotaWatchUnavailable {
				t.Fatalf("watch did not report the expected scoped result: exit=%d accounts=%+v", code, report.Accounts)
			}
			wantSide := ""
			if tc.flag && tc.report && !tc.sideAPIKey {
				wantSide = string(constants.QuotaLiveFileNotSelected)
			}
			if report.Accounts[0].LiveFileStatus != constants.QuotaLiveFileStatus(tc.wantStatus) || report.Accounts[1].LiveFileStatus != constants.QuotaLiveFileStatus(wantSide) ||
				(wantSide == "" && tc.wantStatus == "" && strings.Contains(raw, `"live_file_status"`)) {
				t.Fatalf("unexpected negotiated status in quota snapshot: main=%q side=%q", report.Accounts[0].LiveFileStatus, report.Accounts[1].LiveFileStatus)
			}
			wantRequests := 0
			if tc.want == constants.QuotaSampled || tc.want == constants.QuotaRequestFailed {
				wantRequests = 1
			}
			if requests != wantRequests {
				t.Fatalf("requests=%d want=%d", requests, wantRequests)
			}
			if tc.want == constants.QuotaRequestFailed {
				row := report.Accounts[0]
				history, err := readQuotaHistory(app.quotaHistoryFile(), app.Now())
				if row.Usage != nil || len(row.Forecasts) != 0 || row.RequestAuthentication != "" || err != nil || len(history.Samples) != 0 {
					t.Fatal("inconsistent response became usage, history, or an authentication rejection")
				}
			}
			entries, err := os.ReadDir(app.Paths.LocksDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				switch entry.Name() {
				case "quota-history.lock", "codex.lock":
				case "state.lock":
					if !tc.flag {
						t.Error("default watch created a state lock")
					}
				default:
					t.Errorf("unexpected lock created: %s", entry.Name())
				}
			}
			for path, contents := range before {
				if readFile(t, path) != contents {
					t.Fatal("watch changed credential source or selection")
				}
			}
			for _, token := range []string{savedToken, liveToken, owner, workspace, "fixture-response-other-"} {
				if strings.Contains(raw, token) {
					t.Fatal("private credential data escaped output")
				}
			}
		})
	}
}

func TestListingUsesSelectedCodexFileWhenCaptureExpires(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		name := "verified response"
		if mismatch {
			name = "conflicting response retains original reading"
		}
		t.Run(name, func(t *testing.T) {
			const tool = constants.ToolCodex
			app := newQuotaSourceApp(t, nil)
			quotaTestAccount(t, app, tool, "main", "")
			captured := app.Now()
			now := captured.Add(time.Hour)
			app.Now = func() time.Time { return now }
			reset := now.Add(time.Hour)
			prior := now.Add(-20 * time.Minute)
			if _, err := app.mutateState(func(st *state.State) { st.Active[tool] = "main" }); err != nil {
				t.Fatal(err)
			}
			const user, workspace = "fixture-user", "fixture-workspace"
			saved, _ := quotaLiveLogin(user, user, workspace, now.Add(-time.Hour))
			live, bearer := quotaLiveLogin(user, user, workspace, now.Add(time.Hour))
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(tool, "main", "auth"), saved); err != nil {
				t.Fatal(err)
			}
			auth := filepath.Join(app.Env.Home, ".codex", "auth.json")
			writeFile(t, auth, string(live))
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
				Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: captured, ObservedAt: prior,
				Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 18, ResetsAt: reset}},
			}}})
			gets := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				gets++
				if req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer "+bearer || req.Header.Get("ChatGPT-Account-Id") != workspace {
					t.Error("usage GET did not use the verified file credential")
				}
				body := quotaResponse(tool, 36, reset, false)
				if mismatch {
					body = `{"account_id":"wrong-fixture-workspace",` + body[1:]
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			check := func(req lsRequest, percent float64, observed time.Time, wantGET int) {
				t.Helper()
				code, raw := captureStdout(t, func() int {
					return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, req)
				})
				var report bareLsReport
				if code != constants.ExitOK || json.Unmarshal([]byte(raw), &report) != nil || len(report.Accounts) != 1 {
					t.Fatalf("invalid listing, exit=%d", code)
				}
				usage := report.Accounts[0].Usage
				if gets != wantGET || usage == nil || len(usage.Windows) != 1 || usage.Windows[0].UsedPercent != percent || usage.ObservedAt != observed.Format(time.RFC3339Nano) {
					t.Fatalf("usage = %+v, GET count = %d, want data %g%% at %s and %d GETs", usage, gets, percent, observed, wantGET)
				}
				if strings.Contains(raw, bearer) || strings.Contains(raw, workspace) {
					t.Fatal("usage output contains private request material")
				}
			}
			check(lsRequest{target: constants.PlaceGroupAccount, cachedOnly: true}, 18, prior, 0)
			wantPercent, wantAt := 36.0, now
			if mismatch {
				wantPercent, wantAt = 18, prior
			}
			check(lsRequest{}, wantPercent, wantAt, 1)
			check(lsRequest{}, wantPercent, wantAt, 1)
			if readFile(t, auth) != string(live) {
				t.Fatal("listing changed the live credential")
			}
			if _, err := os.Stat(app.quotaHistoryFile()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("listing left a history file: %v", err)
			}
		})
	}
}

func TestOverviewQuotaWatchUsesSelectedSharedCodexFileWithOtherCaptures(t *testing.T) {
	const tool = constants.ToolCodex
	env := map[string]string{
		constants.QuotaSelectedCodexFileEnv: "1",
		constants.QuotaLiveFileUsedEnv:      "1",
	}
	app := newQuotaSourceApp(t, env)
	env["CODEX_HOME"] = app.codexSharedRunHome("main")
	now := app.Now().UTC()
	quotaTestAccount(t, app, tool, "main", "-main")
	quotaTestAccount(t, app, tool, "side", "-side")
	if _, err := app.mutateState(func(st *state.State) { st.Active[tool] = "main" }); err != nil {
		t.Fatal(err)
	}
	saved, _ := quotaLiveLogin("fixture-user", "fixture-user", "fixture-workspace", now.Add(-time.Hour))
	live, bearer := quotaLiveLogin("fixture-user", "fixture-user", "fixture-workspace", now.Add(time.Hour))
	backend, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.Set(t.Context(), account.SecretRef(tool, "main", "auth"), saved); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(app.Env.Home, ".codex", "auth.json")
	writeFile(t, auth, string(live))
	var routes []string
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		target := req.Header.Get("ChatGPT-Account-Id")
		routes = append(routes, target)
		if target == "fixture-workspace" && req.Header.Get("Authorization") != "Bearer "+bearer {
			t.Error("selected quota request did not use the matching live file")
		}
		body := quotaResponse(tool, 36, now.Add(time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	ticks := make(chan time.Time)
	close(ticks)
	code, raw := captureStdout(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	})
	stream := json.NewDecoder(strings.NewReader(raw))
	var baseline, report quotaSnapshot
	if code != constants.ExitOK || stream.Decode(&baseline) != nil || stream.Decode(&report) != nil || len(report.Accounts) != 2 {
		t.Fatalf("invalid overview watch output, exit=%d", code)
	}
	if !slices.Equal(routes, []string{"fixture-workspace", quotaIdentityCanary + "-side"}) ||
		report.Accounts[0].State != constants.QuotaSampled || report.Accounts[0].LiveFileStatus != constants.QuotaLiveFileSampled ||
		report.Accounts[1].State != constants.QuotaSampled || report.Accounts[1].LiveFileStatus != "" {
		t.Fatalf("normal watch did not sample the selected and unselected accounts: %+v", report.Accounts)
	}
	if readFile(t, auth) != string(live) || strings.Contains(raw, bearer) {
		t.Fatal("overview watch changed the live credential or exposed it in output")
	}
}

func TestOverviewQuotaWatchRefreshesVerifiedCodexFilesBeforeNextTick(t *testing.T) {
	const tool = constants.ToolCodex
	app := newQuotaSourceApp(t, map[string]string{
		constants.QuotaRefreshGapsEnv:       "1",
		constants.QuotaRefreshProjectionEnv: "1",
		constants.QuotaSelectedCodexFileEnv: "1",
		constants.QuotaManagedCodexFileEnv:  "1",
		constants.QuotaLiveFileStatusEnv:    "1",
		constants.QuotaLiveFileUsedEnv:      "1",
	})
	start := app.Now().UTC()
	now := start.Add(-time.Hour)
	app.Now = func() time.Time { return now }
	if _, err := app.mutateState(func(st *state.State) { st.Active[tool] = "main" }); err != nil {
		t.Fatal(err)
	}
	ordinary := filepath.Join(app.Env.Home, ".codex")
	dedicated := app.codexSharedRunHome("side")
	writeFile(t, filepath.Join(dedicated, codexSharedSourceFile), ordinary)
	writeFile(t, filepath.Join(dedicated, codexSharedSeededFile), "")
	homes := map[string]string{"main": ordinary, "side": dedicated}
	var entries []usageEntry
	bearers := map[string]string{}
	var sideLogin []byte
	for _, name := range []string{"main", "side"} {
		quotaTestAccount(t, app, tool, name, "")
		workspace := "fixture-" + name
		saved, _ := quotaLiveLogin("owner", "owner", workspace, start.Add(-time.Hour))
		live, bearer := quotaLiveLogin("owner", "owner", workspace, start.Add(time.Hour))
		bearers[workspace] = "Bearer " + bearer
		if name == "side" {
			sideLogin = live
			live, _ = quotaLiveLogin("other-user", "other-user", workspace, start.Add(time.Hour))
		}
		if err := testBackend(t, app).Set(t.Context(), account.SecretRef(tool, name, "auth"), saved); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(homes[name], codexSharedAuthFile), string(live))
		entries = append(entries, usageEntry{
			Tool: tool, Account: name, Origin: constants.UsageOriginRemote,
			CapturedAt: now, ObservedAt: start.Add(-9 * time.Minute),
			Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 35, ResetsAt: start.Add(time.Hour)}},
		})
	}
	now = start
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: entries})
	var routes []string
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		workspace := req.Header.Get("ChatGPT-Account-Id")
		routes = append(routes, workspace)
		if want := bearers[workspace]; want == "" || req.Header.Get("Authorization") != want {
			t.Error("request did not use the verified account file")
		}
		body := quotaResponse(tool, 68, start.Add(time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	output, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { output.Close(); writer.Close() })
	stdout := os.Stdout
	os.Stdout = writer
	t.Cleanup(func() { os.Stdout = stdout })
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan struct{})
	ticks := make(chan time.Time)
	done := make(chan int, 1)
	go func() {
		done <- runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, ticks,
			quotaFlags{includeLocalUsage: true}, &quotaRefreshInput{ready: ready})
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	stream := json.NewDecoder(output)
	decode := func() quotaSnapshot {
		t.Helper()
		if err := output.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var snapshot quotaSnapshot
		if err := stream.Decode(&snapshot); err != nil || len(snapshot.Accounts) != 2 {
			t.Fatalf("invalid overview snapshot: %+v, error=%v", snapshot, err)
		}
		return snapshot
	}
	baseline, first := decode(), decode()
	if baseline.Phase != constants.QuotaPhaseBaseline || first.Accounts[0].State != constants.QuotaCacheReplay ||
		first.Accounts[1].State != constants.QuotaCacheReplay {
		t.Fatalf("startup did not display the previous readings: %+v", first.Accounts)
	}
	refreshedAt := start.Add(2 * time.Minute)
	now = refreshedAt
	checkSample := func(row quotaAccount) {
		t.Helper()
		if row.State != constants.QuotaSampled || row.LiveFileStatus != constants.QuotaLiveFileSampled ||
			row.Usage == nil || len(row.Usage.Windows) != 1 || row.Usage.Windows[0].UsedPercent != 68 ||
			row.Usage.ObservedAt != refreshedAt.Format(time.RFC3339) {
			t.Errorf("%s did not refresh with its own live login: %+v", row.Account, row)
		}
	}
	ready <- struct{}{}
	refreshed := decode()
	checkSample(refreshed.Accounts[0])
	refused := refreshed.Accounts[1]
	if !refreshed.RefreshProjection || refused.State != constants.QuotaWatchUnavailable ||
		refused.LiveFileStatus != constants.QuotaLiveFileUnverified || refused.Usage == nil ||
		len(refused.Usage.Windows) != 1 || refused.Usage.Windows[0].UsedPercent != 35 ||
		refused.Usage.ObservedAt != start.Add(-9*time.Minute).Format(time.RFC3339) {
		t.Fatalf("foreground refresh lost the previous reading or mismatch diagnostic: %+v", refused)
	}
	writeFile(t, filepath.Join(dedicated, codexSharedAuthFile), string(sideLogin))
	ready <- struct{}{}
	checkSample(decode().Accounts[1])
	ready <- struct{}{}
	for _, row := range decode().Accounts {
		if row.Usage == nil || row.Usage.ObservedAt != refreshedAt.Format(time.RFC3339) {
			t.Errorf("%s immediate repeat lost its observation time: %+v", row.Account, row)
		}
	}
	ticks <- refreshedAt
	if scheduled := decode(); scheduled.Phase != constants.QuotaPhaseComplete ||
		scheduled.Accounts[0].State != constants.QuotaCacheReplay ||
		scheduled.Accounts[1].State != constants.QuotaCacheReplay {
		t.Fatalf("scheduled poll did not share the foreground cooldown: %+v", scheduled.Accounts)
	}
	close(ready)
	if code := <-done; code != constants.ExitOK {
		t.Fatalf("overview watch exited %d", code)
	}
	if !slices.Equal(routes, []string{"fixture-main", "fixture-side"}) {
		t.Fatalf("expected one request per account through the foreground refresh: %v", routes)
	}
}

func TestOverviewQuotaWatchUsesInactiveManagedCodexFile(t *testing.T) {
	const tool = constants.ToolCodex
	for _, tc := range []struct {
		name, mode, change string
		wantManaged        bool
	}{
		{name: "matching dedicated file", wantManaged: true},
		{name: "default private file configuration", change: "no-config", wantManaged: true},
		{name: "no global selection yet", change: "no-state", wantManaged: true},
		{name: "different user", change: "user"},
		{name: "different workspace", change: "workspace"},
		{name: "global login alone", change: "missing"},
		{name: "dedicated login belongs to selected account", change: "active"},
		{name: "dedicated login belongs to a global isolated alias", change: "synced-alias"},
		{name: "non-file Codex configuration", change: "keyring"},
		{name: "unrecorded configuration link", change: "config-link"},
		{name: "redirected credential", change: "auth-link"},
		{name: "unverified store", change: "no-marker"},
		{name: "missing source record", change: "no-source"},
		{name: "insecure directory", change: "public"},
		{name: "fresh cache defers the dedicated read", change: "cache"},
		{name: "conflicting provider response identity", change: "response"},
		{name: "without opt-in", mode: "default"},
		{name: "explicit isolated watch", mode: "isolated"},
		{name: "explicit shared watch", mode: "shared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				constants.QuotaSelectedCodexFileEnv: "1",
				constants.QuotaLiveFileStatusEnv:    "1",
				constants.QuotaLiveFileUsedEnv:      "1",
			}
			if tc.mode != "default" {
				env[constants.QuotaManagedCodexFileEnv] = "1"
			}
			if tc.change == "user" {
				env[constants.QuotaManagedCodexServerEnv] = "1"
			}
			app := newQuotaSourceApp(t, env)
			now := app.Now()
			quotaTestAccount(t, app, tool, "side", "")
			if tc.change != "no-state" {
				recorded := state.New()
				recorded.Active[tool] = "main"
				switch tc.change {
				case "active":
					recorded.Active[tool] = "side"
				case "synced-alias":
					recorded.Synced = map[string]string{tool: "SIDE"}
					writeFile(t, app.Paths.MiseGlobalFragmentFile(), app.renderGlobalFragment(recorded))
				}
				if err := state.Save(app.Paths.StateFile(), recorded); err != nil {
					t.Fatal(err)
				}
			}

			const owner, workspace = "fixture-person", "fixture-workspace"
			saved, savedBearer := quotaLiveLogin(owner, owner, workspace, now.Add(-time.Hour))
			valid, _ := quotaLiveLogin(owner, owner, workspace, now.Add(time.Hour))
			backend, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			ref := account.SecretRef(tool, "side", "auth")
			if err := backend.Set(t.Context(), ref, saved); err != nil {
				t.Fatal(err)
			}
			global := filepath.Join(app.Env.Home, ".codex")
			home := app.codexSharedRunHome("side")
			globalConfig := filepath.Join(global, codexSharedConfigFile)
			auth := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, globalConfig, "cli_auth_credentials_store = 'file'")
			if tc.change != "no-source" {
				writeFile(t, filepath.Join(home, codexSharedSourceFile), global)
			}
			if tc.change != "no-marker" {
				writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			}
			if tc.change == "keyring" {
				writeFile(t, globalConfig, "cli_auth_credentials_store = 'keyring'")
			}
			linkTo := globalConfig
			if tc.change == "config-link" {
				linkTo = filepath.Join(t.TempDir(), codexSharedConfigFile)
				writeFile(t, linkTo, "cli_auth_credentials_store = 'file'")
			}
			if tc.change != "no-config" {
				if err := os.Symlink(linkTo, filepath.Join(home, codexSharedConfigFile)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.change == "public" {
				if err := os.Chmod(home, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			globalAuth := filepath.Join(global, codexSharedAuthFile)
			writeFile(t, globalAuth, string(valid))
			user, space := owner, workspace
			switch tc.change {
			case "user":
				user = "other-fixture-person"
			case "workspace":
				space = "other-fixture-workspace"
			case "active":
				// An active row with no available selected file must remain unavailable.
				writeFile(t, globalAuth, "{}")
			}
			live, liveBearer := quotaLiveLogin(user, user, space, now.Add(2*time.Hour))
			switch tc.change {
			case "auth-link":
				if err := os.Symlink(globalAuth, auth); err != nil {
					t.Fatal(err)
				}
			case "missing":
			default:
				writeFile(t, auth, string(live))
			}
			if tc.change == "cache" {
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
					Tool: tool, Account: "side", Origin: constants.UsageOriginRemote, ObservedAt: now,
					Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 35, ResetsAt: now.Add(time.Hour)}},
				}}})
			}
			if tc.change == "user" {
				registered, found, err := account.Load(app.Paths.AccountDir(tool, "side"))
				if err != nil || !found {
					t.Fatalf("load account for receipt: found=%t, err=%v", found, err)
				}
				app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"side": {
					CapturedAt: registered.CapturedAt, ReceivedAt: now,
					Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 64, ResetsAt: now.Add(time.Hour)}},
				}}, now)
			}
			var requested []string
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requested = append(requested, req.Header.Get("Authorization"))
				body := quotaResponse(tool, 36, now.Add(time.Hour), false)
				if tc.change == "response" {
					body = `{"account_id":"wrong-fixture-workspace",` + body[1:]
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}

			ticks := make(chan time.Time)
			close(ticks)
			mode := quotaFlags{includeLocalUsage: true}
			switch tc.mode {
			case "isolated":
				mode.codexLiveFile = true
			case "shared":
				mode.codexSharedFile = "side"
			}
			code, raw := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, mode, nil)
			})
			stream := json.NewDecoder(strings.NewReader(raw))
			var baseline, report quotaSnapshot
			if code != constants.ExitOK || stream.Decode(&baseline) != nil || stream.Decode(&report) != nil || len(report.Accounts) != 1 {
				t.Fatalf("invalid overview watch output, exit=%d", code)
			}
			row := report.Accounts[0]
			if tc.change == "user" && (row.LiveFileStatus != constants.QuotaLiveFileUnverified || row.State != constants.QuotaWatchUnavailable || baseline.Accounts[0].LiveFileStatus != "" ||
				row.Usage == nil || row.Usage.ObservedAt != now.UTC().Format(time.RFC3339) ||
				len(row.Usage.Windows) != 1 || row.Usage.Windows[0].UsedPercent != 64) {
				t.Fatalf("normal watch lost the retained receipt or the reason for refusing a different user: %+v", row)
			}
			if tc.wantManaged {
				if !slices.Equal(requested, []string{"Bearer " + liveBearer}) || row.State != constants.QuotaSampled ||
					row.LiveFileStatus != constants.QuotaLiveFileSampled || row.Usage == nil {
					t.Fatalf("managed file did not produce an account reading: requests=%d state=%s", len(requested), row.State)
				}
				if readFile(t, auth) != string(live) {
					t.Fatal("the dedicated credential changed during the watch")
				}
			} else if tc.change == "response" {
				if len(requested) != 1 || row.State != constants.QuotaRequestFailed || row.Usage != nil {
					t.Fatalf("conflicting response supplied quota evidence: requests=%d state=%s", len(requested), row.State)
				}
			} else if len(requested) != 0 || row.State == constants.QuotaSampled {
				t.Fatalf("unverified managed file produced a reading: requests=%d state=%s", len(requested), row.State)
			}
			if tc.change == "cache" {
				if _, err := os.Lstat(lock.Path(app.Paths.LocksDir(), lockNameState)); !os.IsNotExist(err) || row.State != constants.QuotaCacheReplay {
					t.Fatalf("cache replay entered the dedicated file route: state=%s lock stat=%v", row.State, err)
				}
			}
			for _, path := range []string{app.Paths.UsageCacheFile(), app.quotaHistoryFile()} {
				payload, err := os.ReadFile(path)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if strings.Contains(string(payload), savedBearer) || strings.Contains(string(payload), liveBearer) ||
					strings.Contains(string(payload), workspace) {
					t.Fatal("quota storage included credential evidence")
				}
			}
			if strings.Contains(raw, savedBearer) || strings.Contains(raw, liveBearer) || strings.Contains(raw, workspace) {
				t.Fatal("quota output included credential evidence")
			}
		})
	}
}

func TestQuotaWatchAdoptsAtomicCodexLoginReplacement(t *testing.T) {
	chdirTemp(t)
	synctest.Test(t, func(t *testing.T) {
		const owner, workspace = "fixture-person", "fixture-workspace"
		f := newQuotaSourceFixture(t)
		app := f.app
		app.Now = time.Now
		getenv := app.Env.Getenv
		app.Env.Getenv = func(key string) string {
			if key == constants.QuotaLiveFileUsedEnv {
				return "1"
			}
			return getenv(key)
		}
		start := app.Now().UTC()
		reset := start.Add(5 * time.Hour)
		quotaTestAccount(t, app, f.key.tool, f.key.account, "")
		backend, err := app.secretBackend()
		if err != nil {
			t.Fatal(err)
		}
		ref := account.SecretRef(f.key.tool, f.key.account, "auth")
		saved, savedBearer := quotaLiveLogin(owner, owner, workspace, start.Add(-time.Hour))
		first, firstBearer := quotaLiveLogin(owner, owner, workspace, start.Add(2*time.Hour))
		replacement, replacementBearer := quotaLiveLogin(owner, owner, workspace, start.Add(3*time.Hour))
		if err := backend.Set(t.Context(), ref, saved); err != nil {
			t.Fatal(err)
		}
		writeFile(t, f.auth, string(first))
		replacementPath := f.auth + ".replacement"
		writeFile(t, replacementPath, string(replacement))
		selector := readFile(t, f.fragment)
		selectionState := readFile(t, app.Paths.StateFile())
		replaced := make(chan error, 1)
		timer := time.AfterFunc(2*usageReadingTTL+time.Second, func() { replaced <- os.Rename(replacementPath, f.auth) })
		defer timer.Stop()

		steps := []struct {
			bearer   string
			used     float64
			changed  bool
			rollback bool
			eta      int64
		}{
			{bearer: firstBearer, used: 20},
			{bearer: firstBearer, used: 25},
			{bearer: firstBearer, used: 30, eta: 8400},
			{bearer: replacementBearer, used: 45, changed: true},
			{bearer: replacementBearer, used: 55},
			{bearer: replacementBearer, used: 65, eta: 2100},
			{bearer: replacementBearer, used: 70, rollback: true},
			{bearer: replacementBearer, used: 75},
			{bearer: replacementBearer, used: 80},
			{bearer: replacementBearer, used: 85, eta: 1800},
		}
		requests := 0
		app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if requests >= len(steps) || !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+steps[requests].bearer ||
				req.Header.Get("ChatGPT-Account-Id") != workspace {
				t.Error("unexpected quota request across credential replacement")
				return nil, errors.New("unexpected quota request")
			}
			step := steps[requests]
			body := quotaResponse(f.key.tool, step.used, reset, false)
			if step.rollback {
				responseRead := false
				app.Now = func() time.Time {
					if !responseRead {
						responseRead = true
						return time.Now()
					}
					app.Now = time.Now
					return time.Now().Add(-time.Second)
				}
			}
			requests++
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(len(steps)-1)*usageReadingTTL+time.Second)
		defer cancel()
		code, out := captureStdout(t, func() int {
			return runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, nil, quotaFlags{codexLiveFile: true}, nil)
		})
		if code != constants.ExitOK || requests != len(steps) {
			t.Fatalf("quota watch exit=%d requests=%d, want %d requests", code, requests, len(steps))
		}
		if err := <-replaced; err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(strings.NewReader(out))
		for i, step := range steps {
			var report quotaSnapshot
			if err := decoder.Decode(&report); err != nil {
				t.Fatal(err)
			}
			wantState := constants.QuotaSampled
			if step.changed {
				wantState = constants.QuotaCredentialChanged
			}
			if len(report.Accounts) != 1 {
				t.Fatalf("snapshot %d did not report exactly one account", i+1)
			}
			row := report.Accounts[0]
			if step.rollback {
				if row.Account != f.key.account || row.State != constants.QuotaSampled || row.Usage == nil || len(row.Usage.Windows) != 1 ||
					row.Usage.Windows[0].UsedPercent != step.used || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastClockReversed ||
					row.Forecasts[0].Basis != constants.UsageTimeBasisUnknown || row.Forecasts[0].SecondsToLimit != nil || row.LiveFileStatus != "" {
					t.Fatalf("snapshot %d published a forecast or source through clock rollback: %+v", i+1, row)
				}
				continue
			}
			if row.Account != f.key.account || row.State != wantState || len(row.Forecasts) != 1 ||
				row.LiveFileStatus != "file_login_sampled" {
				t.Fatalf("snapshot %d: state=%s, forecasts=%d, live_file_status=%q", i+1, row.State, len(row.Forecasts), row.LiveFileStatus)
			}
			forecast := row.Forecasts[0]
			if step.eta == 0 {
				if forecast.State != constants.ForecastInsufficientHistory || forecast.SecondsToLimit != nil {
					t.Fatalf("snapshot %d: forecast exceeded the current generation's evidence", i+1)
				}
			} else if forecast.State != constants.ForecastNumeric || forecast.SecondsToLimit == nil || *forecast.SecondsToLimit != step.eta {
				t.Fatalf("snapshot %d: forecast %+v, want numeric estimate of %ds", i+1, forecast, step.eta)
			}
		}
		if err := decoder.Decode(new(quotaSnapshot)); err != io.EOF {
			t.Fatal("unexpected extra watch output")
		}
		captured, found, err := backend.Get(t.Context(), ref)
		if err != nil || !found || string(captured) != string(saved) || readFile(t, f.auth) != string(replacement) ||
			readFile(t, f.fragment) != selector || readFile(t, app.Paths.StateFile()) != selectionState {
			t.Fatal("quota watch modified the capture, live credential or selection")
		}
		history := readFile(t, app.quotaHistoryFile())
		persisted, err := loadQuotaHistory(app.quotaHistoryFile())
		if err != nil || len(persisted.Samples) != len(steps)-1 {
			t.Fatalf("clock rollback did not exclude exactly one response from history: samples=%d err=%v", len(persisted.Samples), err)
		}
		for _, sample := range persisted.Samples {
			if sample.Window.UsedPercent == 70 {
				t.Fatal("history retained the response dated after the rollback")
			}
		}
		cache := readFile(t, app.Paths.UsageCacheFile())
		for _, artifact := range []string{out, history, cache} {
			for _, private := range []string{owner, workspace, quotaIdentityCanary, savedBearer, firstBearer, replacementBearer} {
				if strings.Contains(artifact, private) {
					t.Fatal("quota watch leaked credential data")
				}
			}
		}
		if strings.Contains(history, "file_login_sampled") || strings.Contains(cache, "file_login_sampled") {
			t.Fatal("quota watch persisted live file source evidence")
		}
	})
}

func TestQuotaWatchRestartsForecastAfterUnverifiedLiveLogin(t *testing.T) {
	chdirTemp(t)
	const owner, workspace = "fixture-person", "fixture-workspace"
	f := newQuotaSourceFixture(t)
	app := f.app
	start := app.Now().UTC()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, f.key.tool, f.key.account, "")
	backend, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := quotaLiveLogin(owner, owner, workspace, start.Add(-time.Hour))
	if err := backend.Set(t.Context(), account.SecretRef(f.key.tool, f.key.account, "auth"), saved); err != nil {
		t.Fatal(err)
	}
	verified, bearer := quotaLiveLogin(owner, owner, workspace, start.Add(2*time.Hour))
	unverified, _ := quotaLiveLogin("fixture-other", "fixture-other", workspace, start.Add(2*time.Hour))
	writeFile(t, f.auth, string(verified))
	if err := os.MkdirAll(app.Paths.LocksDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	requests := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if !usageRequestAllowed(req) || req.Header.Get("Authorization") != "Bearer "+bearer ||
			req.Header.Get("ChatGPT-Account-Id") != workspace {
			t.Fatal("provider received an unverified request")
		}
		body := quotaResponse(f.key.tool, float64(15+requests*5), start.Add(5*time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	collector.readLiveQuota = app.readQuotaLiveCodexFile
	for i, step := range []struct {
		login []byte
		eta   int64
	}{
		{},
		{},
		{eta: 8400},
		{login: unverified},
		{login: verified},
		{},
		{eta: 6600},
	} {
		clock = start.Add(time.Duration(i) * usageReadingTTL)
		if step.login != nil {
			next := f.auth + ".replacement"
			writeFile(t, next, string(step.login))
			if err := os.Rename(next, f.auth); err != nil {
				t.Fatal(err)
			}
		}
		before := requests
		report, samples, err := collector.tick(t.Context())
		if err != nil || len(report.Accounts) != 1 {
			t.Fatalf("tick %d: expected one account, err=%v", i, err)
		}
		row := report.Accounts[0]
		if i == 3 {
			if requests != before || len(samples) != 0 || row.State != constants.QuotaWatchUnavailable ||
				row.liveFileFailure != quotaLiveFileUnverified || len(row.Forecasts) != 0 {
				t.Fatalf("mismatched login did not stop acquisition: state=%s requests=%d samples=%d", row.State, requests-before, len(samples))
			}
			continue
		}
		if requests != before+1 || len(samples) != 1 || row.State != constants.QuotaSampled || len(row.Forecasts) != 1 {
			t.Fatalf("tick %d: state=%s requests=%d samples=%d forecasts=%d", i, row.State, requests-before, len(samples), len(row.Forecasts))
		}
		forecast := row.Forecasts[0]
		// The successful responses on either side of the failed tick are only
		// twenty minutes apart. The missing verification must break continuity.
		if step.eta == 0 {
			if forecast.State != constants.ForecastInsufficientHistory || forecast.SecondsToLimit != nil {
				t.Fatalf("tick %d reused evidence from before login verification: %+v", i, forecast)
			}
		} else if forecast.State != constants.ForecastNumeric || forecast.SecondsToLimit == nil || *forecast.SecondsToLimit != step.eta {
			t.Fatalf("tick %d: forecast %+v, want %d seconds", i, forecast, step.eta)
		}
	}
}

func TestQuotaWatchIsolatedSwitchKeepsForecastHistorySeparate(t *testing.T) {
	chdirTemp(t)
	synctest.Test(t, func(t *testing.T) {
		const tool = constants.ToolCodex
		const workspace = "fixture-workspace"
		const watchDeadlineMargin = time.Second
		f := newQuotaSourceFixture(t)
		app := f.app
		app.Now = time.Now
		start := app.Now().UTC()
		reset := start.Add(5 * time.Hour)
		be, err := app.secretBackend()
		if err != nil {
			t.Fatal(err)
		}
		type login struct {
			name, user, path    string
			capture, live       []byte
			savedBearer, bearer string
		}
		main := login{name: "main", user: "fixture-main-user", path: f.auth}
		side := login{name: "side", user: "fixture-side-user", path: f.siblingAuth}
		for _, accountLogin := range []*login{&main, &side} {
			quotaTestAccount(t, app, tool, accountLogin.name, "")
			accountLogin.capture, accountLogin.savedBearer = quotaLiveLogin(accountLogin.user, accountLogin.user, workspace, start.Add(-time.Hour))
			accountLogin.live, accountLogin.bearer = quotaLiveLogin(accountLogin.user, accountLogin.user, workspace, start.Add(2*time.Hour))
			if err := be.Set(t.Context(), account.SecretRef(tool, accountLogin.name, "auth"), accountLogin.capture); err != nil {
				t.Fatal(err)
			}
		}
		writeFile(t, main.path, string(main.live))
		// Let the switch handler materialize the incoming account's private store.
		if err := os.Remove(side.path); err != nil {
			t.Fatal(err)
		}

		checkPrivate := func(output string) {
			t.Helper()
			for _, private := range []string{workspace, quotaIdentityCanary, main.user, side.user, main.savedBearer, side.savedBearer, main.bearer, side.bearer} {
				if strings.Contains(output, private) {
					t.Fatal("private request data escaped")
				}
			}
		}
		watch := func(selected, sibling login, percentages []float64, eta int64) {
			t.Helper()
			requests := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if requests >= len(percentages) || !usageRequestAllowed(req) ||
					req.Header.Get("Authorization") != "Bearer "+selected.bearer ||
					req.Header.Get("ChatGPT-Account-Id") != workspace {
					t.Error("unexpected selected-account quota request")
					return nil, fmt.Errorf("unexpected selected-account quota request")
				}
				body := quotaResponse(tool, percentages[requests], reset, false)
				requests++
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			duration := time.Duration(len(percentages)-1)*usageReadingTTL + watchDeadlineMargin
			ctx, cancel := context.WithTimeout(t.Context(), duration)
			defer cancel()
			code, out := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, nil, quotaFlags{codexLiveFile: true}, nil)
			})
			if code != constants.ExitOK || requests != len(percentages) {
				t.Fatalf("watch for %s: exit=%d requests=%d want=%d", selected.name, code, requests, len(percentages))
			}
			checkPrivate(out)
			decoder := json.NewDecoder(strings.NewReader(out))
			selectedIndex := 0
			if selected.name == "side" {
				selectedIndex = 1
			}
			for i := range percentages {
				var snapshot quotaSnapshot
				if err := decoder.Decode(&snapshot); err != nil {
					t.Fatal(err)
				}
				if len(snapshot.Accounts) != 2 || snapshot.GlobalIsolated == nil ||
					len(*snapshot.GlobalIsolated) != 1 || (*snapshot.GlobalIsolated)[0].Account != selected.name {
					t.Fatal("watch did not report the selected isolated account")
				}
				other := snapshot.Accounts[1-selectedIndex]
				if other.Account != sibling.name || other.State != constants.QuotaWatchUnavailable || other.Usage != nil || len(other.Forecasts) != 0 {
					t.Fatalf("unselected %s inherited a current reading or forecast", sibling.name)
				}
				row := snapshot.Accounts[selectedIndex]
				if row.Account != selected.name || row.State != constants.QuotaSampled || len(row.Forecasts) != 1 {
					t.Fatalf("watch did not sample %s: account=%s state=%s", selected.name, row.Account, row.State)
				}
				fc := row.Forecasts[0]
				if i == len(percentages)-1 && eta != 0 {
					if fc.State != constants.ForecastNumeric || fc.SecondsToLimit == nil || *fc.SecondsToLimit != eta {
						t.Fatalf("forecast for %s did not use its own samples: %+v", selected.name, fc)
					}
				} else if fc.State != constants.ForecastInsufficientHistory || fc.SecondsToLimit != nil {
					t.Fatalf("watch for %s (%d expected responses) seeded on response %d: %+v", selected.name, len(percentages), i+1, fc)
				}
			}
			if err := decoder.Decode(new(quotaSnapshot)); err != io.EOF {
				t.Fatalf("unexpected additional watch output: %v", err)
			}
		}
		watch(main, side, []float64{20, 25, 30}, 8400) // 70% remaining at 10 percentage points per 20 minutes.
		code, out := captureStdout(t, func() int {
			return runUseIsolated(t.Context(), app, commonOpts{Format: formatJSON}, tool, side.name)
		})
		mustExit(t, constants.ExitOK, code, out)
		if readFile(t, side.path) != string(side.capture) {
			t.Fatal("isolated switch did not materialize the selected credential")
		}
		writeFile(t, side.path, string(side.live))
		// Start each replacement watch one collection interval after the previous sample.
		time.Sleep(usageReadingTTL - watchDeadlineMargin)
		watch(side, main, []float64{40, 50, 60}, 2400) // 40% remaining at 20 percentage points per 20 minutes.
		time.Sleep(usageReadingTTL - watchDeadlineMargin)
		watch(side, main, []float64{70}, 0)

		history, err := loadQuotaHistory(app.quotaHistoryFile())
		if err != nil {
			t.Fatal(err)
		}
		accounts := []string{"main", "main", "main", "side", "side", "side", "side"}
		if len(history.Samples) != len(accounts) {
			t.Fatalf("persisted sample count=%d want=%d", len(history.Samples), len(accounts))
		}
		for i, sample := range history.Samples {
			if sample.Tool != tool || sample.Account != accounts[i] {
				t.Fatalf("sample %d has the wrong owner: %s/%s", i, sample.Tool, sample.Account)
			}
		}
		for _, accountLogin := range []login{main, side} {
			got, found, err := be.Get(t.Context(), account.SecretRef(tool, accountLogin.name, "auth"))
			if err != nil || !found || string(got) != string(accountLogin.capture) || readFile(t, accountLogin.path) != string(accountLogin.live) {
				t.Fatalf("quota collection modified credential inputs for %s", accountLogin.name)
			}
		}
		checkPrivate(readFile(t, app.quotaHistoryFile()))
		checkPrivate(readFile(t, app.Paths.UsageCacheFile()))
	})
}
