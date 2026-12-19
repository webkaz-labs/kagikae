package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// claudeStoreQuotaFixture is a canonical registration with a selected managed
// store whose saved Keychain copy is absent, so only the store route can read.
func claudeStoreQuotaFixture(t *testing.T, enabled bool) (*App, account.Account, string) {
	t.Helper()
	app, capture, home := selectedClaudeDeadlineFixture(t)
	app.Env.LookPath = func(string) (string, error) { return "/fixture/claude", nil }
	getenv := app.Env.Getenv
	app.Env.Getenv = func(key string) string {
		if key == constants.QuotaClaudeStoreEnv {
			if enabled {
				return ""
			}
			return "0"
		}
		return getenv(key)
	}
	primary := credentialArtifactName(constants.ToolClaude)
	capture.Version, capture.Driver = 1, constants.DriverClaudeFilePatch
	capture.Artifacts = map[string]account.Artifact{primary: {
		Kind: constants.KindJSONPointer, Pointer: "/claudeAiOauth", Present: true,
		SecretRef: account.SecretRef(constants.ToolClaude, capture.Name, primary),
	}}
	if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
		t.Fatal(err)
	}
	app.backendForTest = secrettest.NewMem()
	return app, capture, home
}

func stubClaudeStoreRevision(t *testing.T, probe func(call int) (keychain.LoginItemRevision, error)) *int {
	t.Helper()
	calls := 0
	previous := probeClaudeLoginRevision
	t.Cleanup(func() { probeClaudeLoginRevision = previous })
	probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
		calls++
		return probe(calls)
	}
	return &calls
}

func stubStoreClaudeQuota(t *testing.T, read func(work, store string) (claude.StoreQuota, error)) *int {
	t.Helper()
	calls := 0
	previous := readStoreClaudeQuota
	t.Cleanup(func() { readStoreClaudeQuota = previous })
	readStoreClaudeQuota = func(_ claude.Claude, _ context.Context, _ adapter.Env, binary, work, store string, leases claude.StoreQuotaLeases) (claude.StoreQuota, error) {
		if leases.Native == nil || leases.Reader == nil || !filepath.IsAbs(leases.Dir) || leases.Account == "" {
			t.Fatalf("store read did not hand over the account and reader leases: %+v", leases)
		}
		for _, prefix := range []string{claude.NativeLeasePrefix, claude.StoreQuotaLeasePrefix} {
			if _, err := os.Lstat(lock.Path(leases.Dir, prefix+leases.Account)); err != nil {
				t.Fatalf("lease %s is not in the handed-over directory: %v", prefix, err)
			}
		}
		calls++
		if binary != "/fixture/claude" {
			t.Fatalf("unexpected executable %q", binary)
		}
		return read(work, store)
	}
	return &calls
}

func TestClaudeStoreQuotaBindsTheReadingToTheRegistration(t *testing.T) {
	windows := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 21, ResetsAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)},
		{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 48, ResetsAt: time.Date(2099, 1, 3, 0, 0, 0, 0, time.UTC)},
	}
	other := claude.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
	for _, tc := range []struct {
		name                string
		optOut              bool
		identity            string
		readErr             error
		revisionErr         error
		sameSecond, changed bool
		reselect, leaseBusy bool
		sharedLease         bool
		// heldNative holds the managed lease of the account named this
		// prefix followed by the registration's name.
		heldNative             string
		readerBusy             bool
		wantRead, wantRevision int
		want                   bool
	}{
		{name: "matching profile and stable item", wantRead: 1, wantRevision: 2, want: true},
		{name: "equal meters from another login", identity: other, wantRead: 1, wantRevision: 1},
		{name: "store item missing or unusable", revisionErr: errors.New("item not found"), wantRevision: 1},
		{name: "client could not read the item", readErr: errors.New("quota unavailable"), wantRead: 1, wantRevision: 2},
		{name: "SDK error overlaps renewal", readErr: errors.New("quota unavailable"), changed: true, wantRead: 1, wantRevision: 2},
		{name: "version check still owns its directory", readErr: runner.ErrOwnedGroupStillRunning, wantRead: 1, wantRevision: 1},
		{name: "stopped waiting for the SDK worker", readErr: runner.ErrDetachedTaskWaitEnded, wantRead: 1, wantRevision: 1},
		{name: "item replaced while the client ran", changed: true, wantRead: 1, wantRevision: 2},
		{name: "item written in the starting second", sameSecond: true, wantRevision: 1},
		{name: "selection replaced while the client ran", reselect: true, wantRead: 1, wantRevision: 2},
		{name: "selection and item revision both changed", reselect: true, changed: true, wantRead: 1, wantRevision: 2},
		{name: "re-login holds the account lease", leaseBusy: true},
		{name: "a running managed client shares the account lease", leaseBusy: true, sharedLease: true, wantRead: 1, wantRevision: 2, want: true},
		{name: "route not enabled", optOut: true},
		{name: "an account named like the reader prefix", heldNative: claude.StoreQuotaLeasePrefix, wantRead: 1, wantRevision: 2, want: true},
		{name: "an account named store-quota-<name>", heldNative: "store-quota-", wantRead: 1, wantRevision: 2, want: true},
		{name: "an earlier worker still reads the store", readerBusy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := claudeStoreQuotaFixture(t, !tc.optOut)
			now := app.Now()
			app.Now = func() time.Time { return now }
			revision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}
			revisions := stubClaudeStoreRevision(t, func(call int) (keychain.LoginItemRevision, error) {
				if tc.revisionErr != nil {
					return keychain.LoginItemRevision{}, tc.revisionErr
				}
				current := revision
				if tc.sameSecond {
					current.Modified = now.Truncate(time.Second)
				}
				if tc.changed && call > 1 {
					current.Modified = now.Truncate(time.Second)
				}
				return current, nil
			})
			var preflightDir string
			reads := stubStoreClaudeQuota(t, func(work, store string) (claude.StoreQuota, error) {
				preflightDir = work
				t.Cleanup(func() { _ = os.RemoveAll(work) })
				if store != home || !filepath.IsAbs(work) {
					t.Fatalf("read used store %q from %q", store, work)
				}
				if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
					t.Fatalf("store read did not start from an empty private directory: %v %v", entries, err)
				}
				if tc.reselect {
					writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+claudeOAuthAccount("fixture-side", "you@example.com")+`}`)
				}
				identity := capture.ClaudeIdentityDigest
				if tc.identity != "" {
					identity = tc.identity
				}
				if tc.readErr != nil {
					identity = ""
				}
				return claude.StoreQuota{Windows: windows, IdentityDigest: identity, Started: true}, tc.readErr
			})
			if tc.leaseBusy {
				pinned, err := app.withCanonicalClaudeData(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				held, err := pinned.acquireClaudeNativeLease(t.Context(), capture.Name, tc.sharedLease, false)
				if err != nil || held == nil {
					t.Fatalf("could not hold the lease: %v", err)
				}
				t.Cleanup(held.Release)
			}
			if tc.heldNative != "" || tc.readerBusy {
				pinned, err := app.withCanonicalClaudeData(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				kind, name := claude.NativeLeasePrefix, tc.heldNative+capture.Name
				if tc.readerBusy {
					kind, name = claude.StoreQuotaLeasePrefix, capture.Name
				}
				held, err := pinned.acquireClaudeDataLease(t.Context(), kind, name, false, false)
				if err != nil || held == nil {
					t.Fatalf("could not hold the lease: %v", err)
				}
				t.Cleanup(held.Release)
			}
			probe := app.claudeStoreQuotaProbe(t.Context(), capture)
			if tc.optOut {
				if probe != nil {
					t.Fatal("disabled store route ran")
				}
				return
			}
			if probe == nil || probe.scope.endpoint != claudeStoreQuotaScope || probe.scope.authorization == "" {
				t.Fatalf("eligible registration has no store probe: %+v", probe)
			}
			reading, ok, started, failure := probe.read(t.Context())
			wantFailure := claudeStoreQuotaNoDiagnostic
			// Contract: a read that ends before its client starts names why.
			switch {
			case tc.revisionErr != nil, tc.sameSecond:
				wantFailure = claudeStoreQuotaKeychainUnverified
			case tc.leaseBusy && !tc.sharedLease:
				wantFailure = claudeStoreQuotaLoginBusy
			case tc.readerBusy:
				wantFailure = claudeStoreQuotaReadBusy
			}
			if tc.changed && !tc.reselect {
				wantFailure = claudeStoreQuotaCredentialChanged
			}
			if errors.Is(tc.readErr, runner.ErrDetachedTaskWaitEnded) {
				wantFailure = claudeStoreQuotaWorkerWaitEnded
			}
			if failure != wantFailure {
				t.Fatalf("store failure = %d, want %d", failure, wantFailure)
			}
			if *reads != tc.wantRead || *revisions != tc.wantRevision {
				t.Fatalf("client reads = %d, revision probes = %d", *reads, *revisions)
			}
			if ok != tc.want || started != (tc.wantRead > 0) || tc.want && len(reading.Windows) != 2 || !tc.want && reading.Windows != nil {
				t.Fatalf("reading = %+v, ok = %v, client started = %v", reading, ok, started)
			}
			if preflightDir != "" {
				_, err := os.Stat(preflightDir)
				if tc.readErr == runner.ErrOwnedGroupStillRunning && err != nil ||
					tc.readErr != runner.ErrOwnedGroupStillRunning && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("preflight directory after %v: %v", tc.readErr, err)
				}
			}
			// The lease is released after every outcome.
			if !tc.leaseBusy {
				dataDir, err := filepath.EvalSymlinks(app.Paths.DataDir)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(lock.Path(dataDir, "claude-native-"+capture.Name)); tc.wantRevision > 0 && err != nil {
					t.Fatalf("store read did not take the account lease: %v", err)
				}
				if lock.ExistingBusy(dataDir, "claude-native-"+capture.Name) {
					t.Fatal("store read kept the account lease")
				}
			}
		})
	}
}

func listClaudeStoreAccount(t *testing.T, app *App, name string) *usageJSON {
	t.Helper()
	code, stdout, stderr := captureBoth(t, func() int {
		return runLsRequest(t.Context(), app, commonOpts{Format: formatJSON}, lsRequest{})
	})
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	var report bareLsReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil || len(report.Accounts) != 1 ||
		report.Accounts[0].Tool != constants.ToolClaude || report.Accounts[0].Account != name {
		t.Fatalf("invalid listing: %s %v", stdout, err)
	}
	return report.Accounts[0].Usage
}

func TestClaudeStoreQuotaFeedsWatchAndListingWithOneRule(t *testing.T) {
	reset5h, reset7d := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2099, 1, 3, 0, 0, 0, 0, time.UTC)
	reading := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 21, ResetsAt: reset5h},
		{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 48, ResetsAt: reset7d},
	}
	percents := func(u *usageJSON) []float64 {
		if u == nil {
			return nil
		}
		var out []float64
		for _, w := range u.Windows {
			out = append(out, w.UsedPercent)
		}
		return out
	}
	for _, tc := range []struct {
		name               string
		watchFirst         bool
		backendUnavailable bool
	}{
		{name: "watch reads first", watchFirst: true},
		{name: "listing reads first"},
		{name: "watch reads first with unavailable snapshot backend", watchFirst: true, backendUnavailable: true},
		{name: "listing reads first with unavailable snapshot backend", backendUnavailable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, _ := claudeStoreQuotaFixture(t, true)
			if tc.backendUnavailable {
				app.backendForTest = nil
				app.Config.Security.SecretBackend = secret.BackendLibsecret
				lookPath := app.Env.LookPath
				app.Env.LookPath = func(name string) (string, error) {
					if name == "secret-tool" {
						return "", os.ErrNotExist
					}
					return lookPath(name)
				}
				if _, err := app.secretBackend(); !errors.Is(err, secret.ErrUnavailable) {
					t.Fatalf("fixture backend should be unavailable, got %v", err)
				}
			}
			now := app.Now()
			app.Now = func() time.Time { return now }
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("store route sent a direct provider request")
				return nil, errors.New("unexpected request")
			})}
			revision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}
			stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) {
				return revision, nil
			})
			identity, readErr, started := capture.ClaudeIdentityDigest, error(nil), true
			rotateOnRead, waitEnded := false, false
			var cancelWatch context.CancelFunc
			reads := stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
				if waitEnded {
					// The adapter's result when the detached worker started and
					// the read's deadline ended the wait for its receipt.
					if cancelWatch != nil {
						cancelWatch()
					}
					return claude.StoreQuota{Started: true}, runner.ErrDetachedTaskWaitEnded
				}
				if rotateOnRead {
					revision.Modified = now.Truncate(time.Second)
					rotateOnRead = false
				}
				return claude.StoreQuota{Windows: reading, IdentityDigest: identity, Started: started}, readErr
			})
			collector := newQuotaCollector(app)
			firstAt := now.UTC()
			if tc.watchFirst {
				report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaSampled || len(samples) != 2 {
					t.Fatalf("watch did not sample the bound reading: %+v samples=%d err=%v", report.Accounts, len(samples), err)
				}
			}
			listed := listClaudeStoreAccount(t, app, capture.Name)
			if *reads != 1 || !slices.Equal(percents(listed), []float64{21, 48}) || listed.ObservedAt != firstAt.Format(time.RFC3339) {
				t.Fatalf("listing reads=%d usage=%+v", *reads, listed)
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			entry, found := cache.byAccount(constants.ToolClaude, capture.Name)
			if !found || !verifiedClaudeReceipt(entry, app.Now()) || !entry.ObservedAt.Equal(firstAt) || len(entry.Windows) != 2 {
				t.Fatalf("bound reading is not a verified receipt for the registration: %+v", entry)
			}
			if tc.watchFirst {
				refreshed, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
				if err != nil || len(refreshed.Accounts) != 1 {
					t.Fatalf("read-only refresh: rows=%d err=%v", len(refreshed.Accounts), err)
				}
				row := refreshed.Accounts[0]
				if *reads != 1 || row.SampledSnapshotAt != firstAt.Format(time.RFC3339) ||
					len(row.Forecasts) != 2 || !slices.Equal(percents(row.Usage), []float64{21, 48}) {
					t.Fatalf("read-only refresh lost the sampled reading or forecast: reads=%d row=%+v", *reads, row)
				}
			}

			// A later wrong login or failed read keeps the verified reading and its time.
			wantReads, releaseLease := 1, func() {}
			for i, failure := range []struct {
				setup         func()
				state, reason string
				gapsOnly      bool
				// leaseBusy holds the account lease for the row: no client
				// starts, and every view keeps the first reading.
				leaseBusy bool
			}{
				{func() {
					identity, readErr, started = "", errors.New("client did not start"), false
					now = now.Add(usageReadingTTL + time.Minute)
					key := toolAccount{capture.Tool, capture.Name}
					if series := collector.series[key]; series != nil {
						series.scope = quotaRequestScope{endpoint: "https://example.com/old-source", authorization: "fixture"}
					}
				}, string(constants.QuotaWatchUnavailable), constants.QuotaClaudeStoreNotStarted, false, false},
				{func() {
					identity = claude.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
					readErr, started = nil, true
				}, string(constants.QuotaRequestFailed), "", false, false},
				{func() {
					identity, readErr, started = capture.ClaudeIdentityDigest, claude.ErrStoreQuotaCredentialFallback, false
					now = now.Add(usageReadingTTL + time.Minute)
				}, string(constants.QuotaRequestFailed), constants.QuotaClaudeCredentialFallback, false, false},
				{func() {
					started = true
					now = now.Add(usageReadingTTL + time.Minute)
				}, string(constants.QuotaRequestFailed), "", true, false},
				{func() {
					readErr, rotateOnRead = nil, true
					now = now.Add(usageReadingTTL + time.Minute)
				}, string(constants.QuotaRequestFailed), constants.QuotaClaudeRevisionChanged, false, false},
				// Contract: a started worker whose wait ended reports its typed
				// reason on a scheduled tick.
				{func() {
					waitEnded = true
					now = now.Add(usageReadingTTL + time.Minute)
				}, string(constants.QuotaRequestFailed), constants.QuotaClaudeWorkerWaitEnded, false, false},
				// Contract: a re-login holding the account lease starts no client.
				{func() {
					pinned, err := app.withCanonicalClaudeData(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					held, err := pinned.acquireClaudeNativeLease(t.Context(), capture.Name, false, false)
					if err != nil || held == nil {
						t.Fatalf("could not hold the lease: %v", err)
					}
					releaseLease = held.Release
					now = now.Add(usageReadingTTL + time.Minute)
				}, string(constants.QuotaWatchUnavailable), constants.QuotaClaudeStoreLoginBusy, false, true},
				{func() {
					now = now.Add(usageReadingTTL + time.Minute)
				}, string(constants.QuotaRequestFailed), "", true, false},
			} {
				failure.setup()
				report, samples, err := collector.collectUsage(t.Context(), true, failure.gapsOnly, nil)
				if !failure.leaseBusy {
					wantReads++
				}
				if err != nil || len(report.Accounts) != 1 || *reads != wantReads {
					t.Fatalf("failed tick %d: reads=%d, want %d, err=%v", i, *reads, wantReads, err)
				}
				row := report.Accounts[0]
				if row.State != constants.QuotaWatchState(failure.state) || row.UnavailableReason != failure.reason || len(samples) != 0 || len(row.Forecasts) != 0 ||
					!slices.Equal(percents(row.Usage), []float64{21, 48}) || row.Usage.ObservedAt != firstAt.Format(time.RFC3339) {
					t.Fatalf("failed tick %d replaced or re-timed the previous reading: %+v samples=%d", i, row, len(samples))
				}
				cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				entry, _ := cache.byAccount(constants.ToolClaude, capture.Name)
				if !entry.ObservedAt.Equal(firstAt) || len(entry.Windows) != 2 || entry.Windows[0].UsedPercent != 21 {
					t.Fatalf("failed tick %d changed the saved reading: %+v", i, entry)
				}
				if failure.leaseBusy {
					// The listing and the quota list show the same reading.
					listed := listClaudeStoreAccount(t, app, capture.Name)
					if !slices.Equal(percents(listed), []float64{21, 48}) || listed.ObservedAt != firstAt.Format(time.RFC3339) {
						t.Fatalf("listing after a failed acquisition: %+v", listed)
					}
					list, err := app.listQuotaAccounts(t.Context(), capture.Tool, false)
					if err != nil || len(list.Accounts) != 1 || !list.Accounts[0].ObservedAt.Equal(firstAt) ||
						len(list.Accounts[0].Windows) != 2 || list.Accounts[0].Windows[0].UsedPercent != 21 || list.Accounts[0].Windows[1].UsedPercent != 48 {
						t.Fatalf("quota list after a failed acquisition: %+v err=%v", list.Accounts, err)
					}
					if *reads != wantReads {
						t.Fatalf("a view started the client: reads=%d, want %d", *reads, wantReads)
					}
					releaseLease()
				}
			}
			// Contract: a canceled watch emits no row, even with a started worker.
			now = now.Add(usageReadingTTL + time.Minute)
			watch, cancel := context.WithCancel(t.Context())
			cancelWatch = cancel
			canceled, _, err := collector.collectUsage(watch, true, false, nil)
			if !errors.Is(err, context.Canceled) || slices.ContainsFunc(canceled.Accounts, func(row quotaAccount) bool {
				return row.UnavailableReason != "" || row.State == constants.QuotaRequestFailed
			}) {
				t.Fatalf("canceled watch reported the ended wait: rows=%+v err=%v", canceled.Accounts, err)
			}
			waitEnded, cancelWatch = false, nil
			now = now.Add(usageReadingTTL + time.Minute)
			report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaSampled ||
				len(samples) != 2 || report.Accounts[0].Usage == nil ||
				report.Accounts[0].Usage.ObservedAt != now.UTC().Format(time.RFC3339) {
				t.Fatalf("next tick did not sample from the renewed login: %+v samples=%d err=%v", report.Accounts, len(samples), err)
			}
		})
	}
}

func TestClaudeStoreQuotaKeepsTrendAcrossRenewal(t *testing.T) {
	app, capture, _ := claudeStoreQuotaFixture(t, true)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("store route sent a direct provider request")
		return nil, os.ErrInvalid
	})}
	now := app.Now()
	firstAt := now
	app.Now = func() time.Time { return now }
	revision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}
	stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) { return revision, nil })
	window := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 21, ResetsAt: now.Add(time.Hour)}
	rotate := false
	stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
		if rotate {
			revision.Modified = now.Truncate(time.Second)
		}
		return claude.StoreQuota{Windows: []usagelimit.Window{window}, Started: true, IdentityDigest: capture.ClaudeIdentityDigest}, nil
	})
	collector := newQuotaCollector(app)
	collector.reportForecastTrend = true
	var forecasts []usagelimit.Forecast
	for _, tc := range []struct {
		state       string
		wantSamples int
	}{
		{string(constants.QuotaSampled), 1},
		{string(constants.QuotaRequestFailed), 0},
		{string(constants.QuotaSampled), 1},
	} {
		rotate = constants.QuotaWatchState(tc.state) == constants.QuotaRequestFailed
		report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
		if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaWatchState(tc.state) || len(samples) != tc.wantSamples {
			t.Fatalf("expected %s with %d samples: rows=%+v samples=%d err=%v", tc.state, tc.wantSamples, report.Accounts, len(samples), err)
		}
		forecasts = report.Accounts[0].Forecasts
		window.UsedPercent += 5
		now = now.Add(usageReadingTTL)
	}
	want := []usagelimit.ForecastPoint{
		{ObservedAt: firstAt.UTC(), UsedPercent: 21},
		{ObservedAt: firstAt.Add(2 * usageReadingTTL).UTC(), UsedPercent: 31},
	}
	if len(forecasts) != 1 || !slices.Equal(forecasts[0].Trend, want) {
		t.Fatalf("published trend after renewal = %+v, want points %+v", forecasts, want)
	}
}

func TestClaudeStoreQuotaRecoversRejectedSavedLogin(t *testing.T) {
	for _, name := range []string{"listing", "listing with elapsed SDK windows", "watch", "watch with elapsed SDK windows", "watch with both routes unavailable", "watch with SDK preflight failure"} {
		t.Run(name, func(t *testing.T) {
			app, capture, _ := claudeStoreQuotaFixture(t, true)
			now := app.Now()
			app.Now = func() time.Time { return now }
			ref := capture.Artifacts[credentialArtifactName(constants.ToolClaude)].SecretRef
			setSavedLogin := func() {
				t.Helper()
				if err := app.backendForTest.Set(t.Context(), ref, []byte(endOfLifeClaudeCred(now, time.Hour, quotaTokenCanary))); err != nil {
					t.Fatal(err)
				}
			}
			if name != "watch with SDK preflight failure" {
				setSavedLogin()
			}
			var rejected int
			reset := now.Add(time.Hour)
			elapsed := name == "listing with elapsed SDK windows" || name == "watch with elapsed SDK windows"
			savedWorks := false
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary {
					t.Fatal("the saved request must identify the registered fixture")
				}
				if savedWorks {
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 55, reset, false)))}, nil
				}
				rejected++
				return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			revision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}
			stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) { return revision, nil })
			window := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 21, ResetsAt: reset}
			if elapsed {
				now = now.Add(2 * usageReadingTTL)
				prior := usageEntry{
					Tool: constants.ToolClaude, Account: capture.Name, Origin: constants.UsageOriginRemote,
					ObservedAt: capture.CapturedAt, CapturedAt: capture.CapturedAt, Windows: []usagelimit.Window{window},
				}
				prior.recordClaudeReceipt(prior.ObservedAt, prior.ObservedAt)
				saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{prior}})
			}
			revoked := false
			reads := stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
				if !strings.HasPrefix(name, "listing") && rejected > 0 && !revoked {
					t.Fatal("a rejected saved response must invalidate the history seed before SDK recovery")
				}
				if name == "watch with both routes unavailable" {
					return claude.StoreQuota{Started: true}, claude.ErrStoreQuotaCredentialFallback
				}
				if name == "watch with SDK preflight failure" {
					return claude.StoreQuota{}, claude.ErrQuotaVersionUnsupported
				}
				reply := window
				if elapsed {
					reply.ResetsAt = now.Add(-time.Minute)
				}
				return claude.StoreQuota{Windows: []usagelimit.Window{reply}, IdentityDigest: capture.ClaudeIdentityDigest, Started: true}, nil
			})
			if strings.HasPrefix(name, "listing") {
				usage := listClaudeStoreAccount(t, app, capture.Name)
				if usage == nil || len(usage.Windows) != 1 || usage.Windows[0].UsedPercent != window.UsedPercent || rejected != 1 || *reads != 1 {
					t.Fatalf("listing did not show usable quota: usage=%+v, saved requests=%d, SDK reads=%d", usage, rejected, *reads)
				}
				if elapsed && usage.ObservedAt != capture.CapturedAt.Format(time.RFC3339) {
					t.Fatalf("the only usable reading must keep its observation time: %+v", usage)
				}
				return
			}
			collector := newQuotaCollector(app)
			collector.revokeHistorySeed = func(toolAccount, string) error {
				revoked = true
				return nil
			}
			collector.reportForecastTrend = true
			if name == "watch with SDK preflight failure" {
				report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
				if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaWatchUnavailable || len(samples) != 0 {
					t.Fatalf("unexpected result of SDK preflight: %+v samples=%+v err=%v", report.Accounts, samples, err)
				}
				now = now.Add(time.Second)
				setSavedLogin()
				savedWorks = true
				report, samples, err = collector.tickWithUsage(t.Context(), true, nil)
				if err != nil || len(report.Accounts) != 1 || len(samples) != 1 || samples[0].Window.UsedPercent != 55 || *reads != 1 {
					t.Fatalf("failed SDK preflight displaced the saved login: %+v samples=%+v reads=%d err=%v", report.Accounts, samples, *reads, err)
				}
				return
			}
			var saved []quotaHistorySample
			for wantReads := 1; wantReads <= 2; wantReads++ {
				report, samples, err := collector.tickWithUsage(t.Context(), true, nil)
				if err != nil || len(report.Accounts) != 1 {
					t.Fatalf("watch account read failed: rows=%+v err=%v", report.Accounts, err)
				}
				row := report.Accounts[0]
				if elapsed || name == "watch with both routes unavailable" {
					if row.State != constants.QuotaRequestFailed || row.RequestAuthentication != constants.QuotaRequestAuthRejected ||
						row.UnavailableReason != "" || len(samples) != 0 || rejected != 1 || *reads != 1 {
						t.Fatalf("failed recovery produced incompatible diagnostics: %+v", row)
					}
					if elapsed && (row.Usage == nil || row.Usage.ObservedAt != capture.CapturedAt.Format(time.RFC3339)) {
						t.Fatalf("the watch must keep the last usable reading: %+v", row)
					}
					return
				}
				wantTrend := 0
				if wantReads == 2 {
					wantTrend = 2
				}
				if row.State != constants.QuotaSampled || row.RequestAuthentication != "" || len(samples) != 1 ||
					len(row.Forecasts) != 1 || len(row.Forecasts[0].Trend) != wantTrend || rejected != 1 || *reads != wantReads {
					t.Fatalf("watch did not keep the recovered source: row=%+v, samples=%d, saved requests=%d, SDK reads=%d",
						row, len(samples), rejected, *reads)
				}
				if samples[0].ClaudeSource != constants.QuotaHistoryClaudeManaged {
					t.Fatalf("missing SDK provenance: %+v", samples[0])
				}
				projected, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
				if err != nil || len(projected.Accounts) != 1 || len(projected.Accounts[0].Forecasts) != 1 {
					t.Fatalf("an immediate refresh lost the SDK result: %+v err=%v", projected, err)
				}
				saved = append(saved, samples...)
				now = now.Add(usageReadingTTL)
				window.UsedPercent += 5
			}
			history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: saved}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
				t.Fatal(err)
			}
			persisted, err := readQuotaHistory(app.quotaHistoryFile(), now)
			if err != nil {
				t.Fatal(err)
			}
			key := toolAccount{constants.ToolClaude, capture.Name}
			generation := accountGeneration(capture.CapturedAt)
			persisted.revokeSeed(key, generation)
			trend := overviewQuotaHistory(persisted.Samples, now, nil)[quotaHistoryOwner{key, generation}]
			if len(trend) != 1 || len(trend[0].Trend) != 2 {
				t.Fatalf("revoking the saved source must keep the SDK history visible: %+v", trend)
			}
			savedWorks = true
			restarted := newQuotaCollectorWithHistory(app, persisted.Samples)
			restarted.reportForecastTrend = true
			report, points, err := restarted.tickWithUsage(t.Context(), true, nil)
			if err != nil || len(report.Accounts) != 1 || len(points) != 1 || points[0].Window.UsedPercent != 55 ||
				len(report.Accounts[0].Forecasts) != 1 || len(report.Accounts[0].Forecasts[0].Trend) != 0 || *reads != 2 {
				t.Fatalf("restarted watch mixed managed and saved readings: rows=%+v points=%+v reads=%d err=%v", report.Accounts, points, *reads, err)
			}
		})
	}
}

func TestClaudeStoreQuotaRotationSkipsNoOpRefresh(t *testing.T) {
	app, main, mainHome := claudeStoreQuotaFixture(t, true)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("store fixture contacted a provider directly")
		return nil, os.ErrInvalid
	})}
	now := app.Now()
	app.Now = func() time.Time { return now }
	side := main
	side.Name = "side"
	identity := claudeOAuthAccount("fixture-side", "you@example.com")
	side.ClaudeIdentityDigest = claude.OAuthIdentityDigest([]byte(identity))
	primary := credentialArtifactName(constants.ToolClaude)
	auth := main.Artifacts[primary]
	auth.SecretRef = account.SecretRef(constants.ToolClaude, side.Name, primary)
	side.Artifacts = map[string]account.Artifact{primary: auth}
	if err := account.Save(app.Paths.AccountDir(side.Tool, side.Name), side); err != nil {
		t.Fatal(err)
	}
	root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(side.Name))
	writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
	writeFile(t, filepath.Join(root, fixtureClaudeNativeStoreName, ".claude.json"), `{"oauthAccount":`+identity+`}`)
	sideHome, err := filepath.EvalSymlinks(filepath.Join(root, fixtureClaudeNativeStoreName))
	if err != nil {
		t.Fatal(err)
	}
	stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) {
		return keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour)}, nil
	})
	var order []string
	stubStoreClaudeQuota(t, func(_, home string) (claude.StoreQuota, error) {
		var acc account.Account
		switch home {
		case mainHome:
			acc = main
		case sideHome:
			acc = side
		default:
			t.Fatalf("unexpected fixture store %q", home)
		}
		order = append(order, acc.Name)
		return claude.StoreQuota{IdentityDigest: acc.ClaudeIdentityDigest, Started: true, Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 21, ResetsAt: now.Add(time.Hour)},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 48, ResetsAt: now.Add(7 * 24 * time.Hour)},
		}}, nil
	})
	collector := newQuotaCollector(app)
	if _, _, err := collector.tickWithUsage(t.Context(), true, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"main", "side"}) {
		t.Fatalf("initial order = %v", order)
	}
	if _, _, err := collector.collectUsage(t.Context(), true, true, nil); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 {
		t.Fatalf("gaps-only refresh should replay the fresh readings: %v", order)
	}
	now = now.Add(usageReadingTTL + time.Minute)
	if _, _, err := collector.tickWithUsage(t.Context(), true, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"main", "side", "side", "main"}) {
		t.Fatalf("gaps-only refresh changed the next store order: %v", order)
	}
}

func TestClaudeStoreQuotaReachesOrdinaryListings(t *testing.T) {
	weekly := time.Date(2099, 1, 3, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		windows    []usagelimit.Window
		weeklyText string
	}{
		// The stock client reports an idle five-hour window as 0% with a null reset.
		{"idle five-hour window without a reset", []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 0},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 97, ResetsAt: weekly},
		}, "97%"},
		{"both windows at zero", []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 0},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 0, ResetsAt: weekly},
		}, "0%"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, _ := claudeStoreQuotaFixture(t, true)
			st := state.New()
			st.Active[capture.Tool] = capture.Name
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			disabled := false
			for _, tool := range constants.Tools {
				if tool != constants.ToolClaude {
					app.Config.Tools[tool] = config.Tool{Enabled: &disabled}
				}
			}
			getenv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == constants.EnvKaeClaudeDriver {
					return constants.DriverValueFile
				}
				return getenv(key)
			}
			now := app.Now()
			app.Now = func() time.Time { return now }
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("store route sent a direct provider request")
				return nil, errors.New("unexpected request")
			})}
			stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) {
				return keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}, nil
			})
			reads := stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
				return claude.StoreQuota{Windows: tc.windows, IdentityDigest: capture.ClaudeIdentityDigest, Started: true}, nil
			})
			firstAt := now.UTC().Format(time.RFC3339)
			check := func(label string, wantReads int, wantDelivery string) {
				t.Helper()
				listed := listClaudeStoreAccount(t, app, capture.Name)
				if *reads != wantReads || listed == nil || listed.ObservedAt != firstAt || len(listed.Windows) != 2 ||
					listed.Observation == nil || listed.Observation.Delivery != constants.UsageDelivery(wantDelivery) {
					t.Fatalf("%s: reads=%d usage=%+v", label, *reads, listed)
				}
				for i, w := range listed.Windows {
					want := tc.windows[i]
					if w.ID != want.ID || w.UsedPercent != want.UsedPercent || !w.ResetsAt.Equal(want.ResetsAt) {
						t.Fatalf("%s: window %d = %+v, want %+v", label, i, w, want)
					}
				}
				for _, entry := range []struct {
					name string
					run  func() int
				}{
					{"kae", func() int { return runStatus(t.Context(), app, commonOpts{}) }},
					{"kae ls", func() int { return runLsRequest(t.Context(), app, commonOpts{}, lsRequest{}) }},
					{"kae ls account", func() int { return runLsAccount(t.Context(), app, commonOpts{}) }},
				} {
					code, stdout, stderr := captureBoth(t, entry.run)
					mustExit(t, constants.ExitOK, code, stdout+stderr)
					row := ""
					for _, line := range strings.Split(stdout, "\n") {
						if strings.HasPrefix(line, "claude  "+capture.Name+" ") && strings.Contains(line, "%") {
							row = line
						}
					}
					var periods []string
					fields := strings.Fields(row)
					for i, field := range fields {
						if strings.HasSuffix(field, "%") {
							if i+1 < len(fields) && strings.HasPrefix(fields[i+1], "(") {
								field += " (reset)"
							}
							periods = append(periods, field)
						}
					}
					want := []string{"0%", tc.weeklyText + " (reset)"}
					if !slices.Equal(periods, want) {
						t.Fatalf("%s, %s: text row %q should show periods %v in\n%s", label, entry.name, row, want, stdout)
					}
				}
			}
			check("default listing", 1, string(constants.UsageDeliveryRemoteResponse))
			// Disabling the store route replays the verified receipt
			// for this capture with its original time and starts no client.
			defaultEnv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == constants.QuotaClaudeStoreEnv {
					return "0"
				}
				return defaultEnv(key)
			}
			now = now.Add(2 * time.Minute)
			check("ordinary listing", 1, string(constants.UsageDeliveryCacheReplay))
			now = now.Add(usageReadingTTL)
			check("ordinary listing after the reading ages", 1, string(constants.UsageDeliveryCacheReplay))
		})
	}
}

// overrideTestEnv sets vars in both of app's environment seams, Getenv and
// LookupEnv, over what the fixture holds.
func overrideTestEnv(app *App, vars map[string]string) {
	getenv, lookup := app.Env.Getenv, app.Env.LookupEnv
	app.Env.Getenv = func(key string) string {
		if value, ok := vars[key]; ok {
			return value
		}
		return getenv(key)
	}
	app.Env.LookupEnv = func(key string) (string, bool) {
		if value, ok := vars[key]; ok {
			return value, true
		}
		return lookup(key)
	}
}

// claudeUserSettingsReferenceFixture writes loginDir into the real user
// settings as kae's reference, with a real-home record naming it and previous.
func claudeUserSettingsReferenceFixture(t *testing.T, app *App, account, loginDir, previous string) {
	t.Helper()
	if _, err := app.mutateState(func(st *state.State) {
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingRealHome, state.ClaudeManagedBinding{Account: account, LoginDir: loginDir, Previous: previous})
	}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, app.claudeUserSettingsPath(), `{"env":{"`+claude.EnvSecureStorageDir+`":"`+loginDir+`"}}`)
}

// A process an ordinary Claude started inherits the credential directory value
// of the real user settings, the one kae wrote or, until that Claude's next
// turn, the one it replaced. Without CLAUDE_CONFIG_DIR that value is no
// override for a check whose Claude child gets an environment kae builds;
// anything else stays one.
func TestClaudeChildRoutingOverrideLeavesTheInheritedReference(t *testing.T) {
	const other = "/fixture/other-config"
	for _, tc := range []struct {
		name string
		vars func(current, replaced string) map[string]string
		want bool
	}{
		{name: "no credential directory", vars: func(string, string) map[string]string { return nil }},
		{name: "the current reference", vars: func(current, _ string) map[string]string {
			return map[string]string{claude.EnvSecureStorageDir: current}
		}},
		{name: "the value the reference replaced", vars: func(_, replaced string) map[string]string {
			return map[string]string{claude.EnvSecureStorageDir: replaced}
		}},
		{name: "the reference under an isolation variable", want: true, vars: func(current, _ string) map[string]string {
			return map[string]string{claude.EnvSecureStorageDir: current, isolationEnvVar(constants.ToolClaude): other}
		}},
		{name: "a value the settings do not name", want: true, vars: func(string, string) map[string]string {
			return map[string]string{claude.EnvSecureStorageDir: other}
		}},
		{name: "an empty value", want: true, vars: func(string, string) map[string]string {
			return map[string]string{claude.EnvSecureStorageDir: ""}
		}},
		{name: "the reference beside another override", want: true, vars: func(current, _ string) map[string]string {
			return map[string]string{claude.EnvSecureStorageDir: current, "ANTHROPIC_BASE_URL": "https://example.com"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			replaced := filepath.Join(filepath.Dir(home), fixtureOldClaudeNativeStoreName)
			claudeUserSettingsReferenceFixture(t, app, capture.Name, home, replaced)
			overrideTestEnv(app, tc.vars(home, replaced))
			if got := app.claudeChildRoutingOverride(); got != tc.want {
				t.Fatalf("override = %v, want %v", got, tc.want)
			}
		})
	}
}

// A process an ordinary Claude started, such as the menu-bar app opened from a
// Claude terminal, inherits the credential directory entry kae wrote into the
// real user settings. The store read and the login revision worker give their
// Claude child an environment kae builds whole, so that value overrides nothing
// there; any other value still does.
func TestClaudeStoreQuotaReadsBesideTheInheritedUserSettingsReference(t *testing.T) {
	windows := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 21, ResetsAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, tc := range []struct {
		name  string
		value func(home string) string
		want  bool
	}{
		{name: "the user settings reference", value: func(home string) string { return home }, want: true},
		{name: "a directory the settings do not name", value: func(home string) string { return filepath.Join(filepath.Dir(home), fixtureOldClaudeNativeStoreName) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := claudeStoreQuotaFixture(t, true)
			now := app.Now()
			app.Now = func() time.Time { return now }
			claudeUserSettingsReferenceFixture(t, app, capture.Name, home, "")
			overrideTestEnv(app, map[string]string{claude.EnvSecureStorageDir: tc.value(home)})
			// The real login revision worker runs, so its own check of the
			// environment is part of the route.
			revision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}
			originalLookup, originalRun := selectedClaudeBrowserRevision, runner.RunOwnedProtocolPipeGroup
			t.Cleanup(func() {
				selectedClaudeBrowserRevision = originalLookup
				runner.RunOwnedProtocolPipeGroup = originalRun
			})
			selectedClaudeBrowserRevision = func(context.Context, *App, string) (keychain.LoginItemRevision, error) { return revision, nil }
			// The exchange runs in process with real file reads here, so the
			// production 200ms worker budget can expire on a loaded host.
			originalBudget := claudeDeadlineRevisionBudget
			claudeDeadlineRevisionBudget = time.Minute
			t.Cleanup(func() { claudeDeadlineRevisionBudget = originalBudget })
			workers := 0
			runner.RunOwnedProtocolPipeGroup = func(ctx context.Context, _, _ string, env, _ []string, talk func(io.WriteCloser, io.Reader) error) error {
				workers++
				if slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, claude.EnvSecureStorageDir+"=") }) {
					t.Fatal("the revision worker inherited the credential directory variable")
				}
				var response bytes.Buffer
				request := &claudeDeadlineRequestPipe{}
				request.finish = func() error {
					if exchangeClaudeDeadlineRevision(ctx, request, &response, func(string) *App { return app }) != constants.ExitOK {
						return os.ErrInvalid
					}
					return nil
				}
				return talk(request, &response)
			}
			reads := stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
				return claude.StoreQuota{Windows: windows, IdentityDigest: capture.ClaudeIdentityDigest, Started: true}, nil
			})

			probe, reason := app.claudeStoreQuotaProbeWithReason(t.Context(), capture)
			if !tc.want {
				if probe != nil || reason != constants.QuotaClaudeStoreLoginUnavailable {
					t.Fatalf("probe = %v, reason = %q; want none with %s", probe != nil, reason, constants.QuotaClaudeStoreLoginUnavailable)
				}
				return
			}
			if probe == nil {
				t.Fatalf("no store probe beside the inherited reference (reason %q)", reason)
			}
			reading, ok, started, failure := probe.read(t.Context())
			if !ok || !started || failure != claudeStoreQuotaNoDiagnostic || len(reading.Windows) != 1 || *reads != 1 || workers != 2 {
				t.Fatalf("read = %v started %v failure %d windows %d reads %d workers %d", ok, started, failure, len(reading.Windows), *reads, workers)
			}
		})
	}
}
