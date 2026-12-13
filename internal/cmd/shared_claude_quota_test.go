package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestClaudeIsolatedStatuslineReplayStaysDisplayOnly(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	chdirTemp(t)
	app := testApp(t, nil)
	start := app.Now().UTC().Truncate(time.Second)
	clock := start
	app.Now = func() time.Time { return clock }
	const tool = constants.ToolClaude
	quotaTestAccount(t, app, tool, "main", "")
	quotaTestAccount(t, app, tool, "side", "-side")
	st := state.New()
	st.Synced = map[string]string{tool: "main"}
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	home := app.Paths.GlobalIsolatedHomeDir(tool, "main")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", app.Env.Home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	identity := claudeOAuthAccount("fixture-main", "you@example.com")
	writeFile(t, filepath.Join(home, ".claude.json"), fmt.Sprintf(`{"oauthAccount":%s}`, identity))
	mainDir := app.Paths.AccountDir(tool, "main")
	acc, found, err := account.Load(mainDir)
	if err != nil || !found {
		t.Fatalf("load fixture account: %v", err)
	}
	acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(identity))
	if err := account.Save(mainDir, acc); err != nil {
		t.Fatal(err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("local quota projection attempted a provider request")
		return nil, nil
	})}
	firstCredentialBase := app.Paths.CredStoreDir(tool, "main")
	secondCredentialBase := t.TempDir()
	reset := start.Add(5 * time.Hour)
	var owners sharedUsageOwners
	for i, step := range []struct {
		base, session  string
		percent, saved int
	}{
		{firstCredentialBase, "fixture-first-session", 25, 25},
		{secondCredentialBase, "fixture-other-session", 80, 25},
		{firstCredentialBase, "fixture-first-session", 25, 25},
	} {
		clock = start.Add(time.Duration(i) * usageReadingTTL)
		t.Setenv(claudeadapter.EnvSecureStorageDir, step.base)
		input := fmt.Sprintf(`{"session_id":%q,"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d}}}`, step.session, step.percent, reset.Unix())
		code, display := captureStdout(t, func() int {
			exit := constants.ExitError
			withStdin(t, input, func() { exit = cmdStatusline(t.Context(), []string{tool}, testNewApp) })
			return exit
		})
		if code != constants.ExitOK || !strings.Contains(display, fmt.Sprintf("%d%%", step.percent)) {
			t.Fatalf("statusline did not accept fixture step %d", i)
		}
		path := filepath.Join(app.Paths.AccountDir(tool, "main"), "usage-exact.json")
		if i == 0 {
			if err := os.Chtimes(path, clock, clock); err != nil {
				t.Fatal(err)
			}
		}
		snapshot, err := app.localQuotaSnapshot(t.Context(), &owners)
		if err != nil || len(snapshot.Accounts) != 2 || snapshot.SharedClaudeUsage != nil {
			t.Fatalf("unexpected local snapshot at step %d: %v", i, err)
		}
		main, side := snapshot.Accounts[0], snapshot.Accounts[1]
		if main.Account != "main" || main.State != constants.QuotaWatchUnavailable || main.Usage == nil ||
			main.Usage.Source != constants.UsageSourceLocal || main.Usage.Observation == nil ||
			main.Usage.Observation.Delivery != constants.UsageDeliveryLocalFile ||
			main.Usage.Observation.TimeBasis != constants.UsageTimeBasisUnknown || main.Usage.Observation.At != "" ||
			len(main.Usage.Windows) != 1 || main.Usage.Windows[0].UsedPercent != float64(step.saved) || len(main.Forecasts) != 0 ||
			side.Account != "side" || side.Usage != nil || len(side.Forecasts) != 0 {
			t.Fatalf("step %d promoted or reassigned a local statusline reading", i)
		}
		record := readFile(t, path)
		if strings.Contains(record, step.session) || strings.Contains(record, step.base) {
			t.Fatal("statusline retained its session or credential source")
		}
	}
	clock = reset
	snapshot, err := app.localQuotaSnapshot(t.Context(), &owners)
	if err != nil || snapshot.Accounts[0].Usage != nil {
		t.Fatalf("the ordinary projection should omit elapsed windows: %v", err)
	}
	t.Setenv(constants.QuotaPastWindowsEnv, "1")
	snapshot, err = app.localQuotaSnapshot(t.Context(), &owners)
	if err != nil || snapshot.Accounts[0].Usage == nil || len(snapshot.Accounts[0].Usage.Windows) != 1 ||
		!snapshot.Accounts[0].Usage.Windows[0].ResetsAt.Equal(reset) || len(snapshot.Accounts[0].Forecasts) != 0 ||
		snapshot.Accounts[1].Usage != nil {
		t.Fatalf("the desktop projection should retain only the owned elapsed window, without forecasting it: %v", err)
	}
	for _, path := range []string{app.quotaHistoryFile(), app.Paths.UsageCacheFile()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("local projection wrote history or cache: %v", err)
		}
	}
}

func TestSeparateClaudeQuotaKeepsAliasesUnassigned(t *testing.T) {
	for _, tc := range []struct {
		name        string
		dirAlias    bool
		link        func(string, string) error
		activated   bool
		otherOwner  bool
		wantAccount bool
	}{
		{name: "directory symlink to shared home", dirAlias: true, link: os.Symlink},
		{name: "file symlink to shared record", link: os.Symlink},
		{name: "hard link to shared record", link: os.Link},
		{name: "activated isolated home links to default shared record", activated: true, link: os.Symlink},
		{name: "conflicting account-owned homes", link: os.Link, otherOwner: true},
		{name: "independent records with identical bytes", wantAccount: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
			chdirTemp(t)
			env := map[string]string{}
			app := testApp(t, env)
			const tool, leaf = constants.ToolClaude, "usage-exact.json"
			quotaTestAccount(t, app, tool, "side", "-side")
			shared := filepath.Join(app.Env.Home, ".claude")
			source := shared
			accountCount := 1
			if tc.otherOwner {
				quotaTestAccount(t, app, tool, "main", "")
				source = app.Paths.GlobalIsolatedHomeDir(tool, "main")
				accountCount++
			}
			owned := app.Paths.GlobalIsolatedHomeDir(tool, "side")
			if tc.activated {
				env["CLAUDE_CONFIG_DIR"] = owned
			}
			now := app.Now()
			record := fmt.Sprintf(`{"fiveHour":{"usedPercent":42,"resetsAt":%d}}`, now.Add(time.Hour).Unix())
			sourceRecord := filepath.Join(source, leaf)
			writeFile(t, sourceRecord, record)
			if err := os.Chtimes(sourceRecord, now, now); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(owned, leaf)
			if tc.link != nil {
				if tc.dirAlias {
					sourceRecord, destination = source, owned
				}
				if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := tc.link(sourceRecord, destination); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, destination, record)
				if err := os.Chtimes(destination, now, now); err != nil {
					t.Fatal(err)
				}
			}
			got, err := app.localQuotaSnapshot(t.Context(), &sharedUsageOwners{})
			if err != nil {
				t.Fatal(err)
			}
			tick, samples, err := newQuotaCollector(app).tickWithUsage(t.Context(), true, nil)
			if err != nil || len(samples) != 0 {
				t.Fatalf("local file produced a scheduled sample: %d, %v", len(samples), err)
			}
			for _, report := range []quotaSnapshot{got, tick} {
				if len(report.Accounts) != accountCount {
					t.Fatalf("unexpected account inventory: %+v", report.Accounts)
				}
				if report.SharedClaudeUsage == nil || len(report.SharedClaudeUsage.Windows) != 1 || report.SharedClaudeUsage.Windows[0].UsedPercent != 42 {
					t.Fatalf("shared or ambiguous record was not shown separately: %+v", report.SharedClaudeUsage)
				}
				for _, row := range report.Accounts {
					if (row.Usage != nil) != tc.wantAccount || len(row.Forecasts) != 0 {
						t.Fatalf("wrong account attribution or forecast for %s: usage=%v forecasts=%+v", row.Account, row.Usage != nil, row.Forecasts)
					}
				}
			}
			cache, readable := loadUsageCache(app.Paths.UsageCacheFile())
			if !readable {
				t.Fatal("saved usage cache is unreadable")
			}
			for _, entry := range cache.Entries {
				if !tc.wantAccount && entry.Tool == tool && entry.Origin == constants.UsageOriginLocal {
					t.Fatal("saved cache attributed a shared or ambiguous statusline record")
				}
			}
		})
	}
}

func TestSeparateClaudeQuotaRechecksAliasesAfterAtomicReplacement(t *testing.T) {
	shared, isolated := t.TempDir(), t.TempDir()
	reader := claudeUsageReplacingReader{shared: shared}
	const file = "usage-exact.json"
	path := filepath.Join(shared, file)
	next := path + ".next"
	writeFile(t, path, `{"fiveHour":{"usedPercent":42}}`)
	writeFile(t, next, `{"fiveHour":{"usedPercent":75}}`)
	if err := os.Symlink(path, filepath.Join(isolated, file)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// The retired file sorts newer. Its disappearance must veto those bytes.
	for offset, file := range []string{path, next} {
		stamp := now.Add(-time.Duration(offset+1) * time.Minute)
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	reader.replace = func() {
		if err := os.Rename(next, path); err != nil {
			t.Fatal(err)
		}
	}
	display := newLocalUsageProjection(&usageCache{}, nil)
	saved := newLocalUsageProjection(&usageCache{}, nil)
	display.separateSharedClaudeAt = now
	projectSeparateClaudeUsage(reader, []usageHome{{path: shared}, {path: isolated, account: "side", pathOwned: true}}, &display, &saved)
	if len(display.newest) != 0 || len(saved.newest) != 0 || len(display.sharedClaude.Windows) != 1 || display.sharedClaude.Windows[0].UsedPercent != 75 {
		t.Fatalf("replacement through the shared alias was not projected only as shared: %+v", display.sharedClaude.Windows)
	}
}

type claudeUsageReplacingReader struct {
	claudeadapter.Claude
	shared  string
	replace func()
}

func (r claudeUsageReplacingReader) LocalUsage(home string) (usagelimit.Reading, bool) {
	reading, ok := r.Claude.LocalUsage(home)
	if home == r.shared {
		r.replace()
	}
	return reading, ok
}

func TestSharedClaudeQuotaKeepsProviderForecast(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	chdirTemp(t)
	app := testApp(t, nil)
	start := app.Now().UTC()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(app.Env.Home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	reset := start.Add(5 * time.Hour).Truncate(time.Second)
	updateShared := func(percent int, mtime time.Time) {
		t.Helper()
		raw := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d}}}`, percent, reset.Unix())
		if _, err := captureClaudeStatusline(raw, dir, clock); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	assertShared := func(s quotaSnapshot, want float64) {
		t.Helper()
		got := s.SharedClaudeUsage
		if got == nil || got.Observation.Delivery != constants.UsageDeliveryLocalFile ||
			got.Observation.TimeBasis != constants.UsageTimeBasisUnknown ||
			len(got.Windows) != 1 || got.Windows[0].UsedPercent != want {
			t.Fatalf("phase %s: shared reading=%+v, want %v", s.Phase, got, want)
		}
	}
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits++
		if req.Method != http.MethodGet || !usageRequestAllowed(req) {
			t.Fatal("unexpected provider request")
		}
		body := quotaResponse(constants.ToolClaude, 10*float64(hits), reset, false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	collector.owners = new(sharedUsageOwners)
	collector.retained = map[toolAccount]quotaSampledRow{}
	for i := 0; i < 3; i++ {
		clock = start.Add(time.Duration(i) * 10 * time.Minute)
		updateShared(90+i, clock)
		report, samples, err := collector.tickWithUsage(t.Context(), true, func(s quotaSnapshot) error {
			assertShared(s, 90)
			if s.Phase != constants.QuotaPhaseBaseline || len(s.Accounts) != 1 || s.Accounts[0].Usage != nil || len(s.Accounts[0].Forecasts) != 0 {
				t.Fatal("baseline attributed the shared usage", s.Accounts)
			}
			return nil
		})
		if err != nil || len(samples) != 1 || hits != i+1 || samples[0].Window.UsedPercent != float64(10*(i+1)) {
			t.Fatalf("tick %d: hits=%d samples=%+v err=%v", i, hits, samples, err)
		}
		assertShared(report, float64(90+i))
		row := report.Accounts[0]
		if row.State != constants.QuotaSampled || row.Usage.Windows[0].UsedPercent != samples[0].Window.UsedPercent {
			t.Fatalf("account sample changed: %+v", row)
		}
	}
	clock = clock.Add(time.Minute)
	updateShared(100, clock)
	refresh, err := app.projectQuotaSnapshot(t.Context(), collector.owners, collector)
	if err != nil || hits != 3 {
		t.Fatalf("manual refresh triggered acquisition: hits=%d err=%v", hits, err)
	}
	assertShared(refresh, 100)
	row := refresh.Accounts[0]
	if row.Usage == nil || row.Usage.Windows[0].UsedPercent != 30 || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastNumeric {
		t.Fatalf("owned forecast lost on refresh: %+v", row)
	}
	// A future shared record must not poison a snapshot or its account forecast.
	updateShared(95, clock.Add(time.Hour))
	refresh, err = app.projectQuotaSnapshot(t.Context(), collector.owners, collector)
	if err != nil || refresh.SharedClaudeUsage != nil || len(refresh.Accounts[0].Forecasts) != 1 || hits != 3 {
		t.Fatalf("future shared record affected account view: %+v %v", refresh, err)
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	entry, ok := cache.byAccount(constants.ToolClaude, "main")
	if !ok || entry.Origin != constants.UsageOriginRemote || entry.Windows[0].UsedPercent != 30 {
		t.Fatalf("unbound record entered account cache: %+v", entry)
	}
}

func TestSharedClaudeQuotaListingPreservesLegacyCache(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	chdirTemp(t)
	app := testApp(t, nil)
	now := app.Now().UTC()
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	reset := now.Add(3 * time.Hour).Truncate(time.Second)
	writeFile(t, path, fmt.Sprintf(`{"fiveHour":{"usedPercent":97,"resetsAt":%d}}`, reset.Unix()))
	if err := os.Chtimes(path, now.Add(-time.Minute), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	cache := usageCache{}
	cache.upsert(localUsageEntry(toolAccount{constants.ToolClaude, "main"}, usagelimit.Reading{
		Path: path, ModTime: now.Add(-2 * time.Minute),
		Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 61, ResetsAt: reset}},
	}, now))
	cachePath := app.Paths.UsageCacheFile()
	saveUsageCache(cachePath, cache)
	before, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("ls trial unexpectedly called the provider for Claude")
		return nil, nil
	})}
	for _, cached := range []bool{true, false} {
		code, raw := captureStdout(t, func() int {
			return runLsAccountWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, cached)
		})
		mustExit(t, constants.ExitOK, code, raw)
		var report lsReport
		if json.Unmarshal([]byte(raw), &report) != nil || len(report.Accounts) != 1 ||
			report.Accounts[0].Usage != nil || report.SharedClaudeUsage == nil ||
			len(report.SharedClaudeUsage.Windows) != 1 || report.SharedClaudeUsage.Windows[0].UsedPercent != 97 {
			t.Fatalf("cached=%t: unexpected CLI projection: %s", cached, raw)
		}
		if strings.Contains(raw, path) || strings.Contains(raw, quotaTokenCanary) {
			t.Fatal("shared report included private source details")
		}
		code, out := captureStdout(t, func() int {
			return runLsAccountWithUsage(t.Context(), app, commonOpts{}, cached)
		})
		mustExit(t, constants.ExitOK, code, out)
		if !strings.Contains(out, "Claude shared record (account unverified)") || !strings.Contains(out, "97%") || strings.Contains(out, "61%") {
			t.Fatalf("cached=%t: incorrect human shared quota: %s", cached, out)
		}
	}
	after, err := os.ReadFile(cachePath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing cache unexpectedly changed")
	}
}

func TestSharedClaudeQuotaWithoutClaudeCapture(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	chdirTemp(t)
	app := testApp(t, nil)
	now := app.Now()
	dir := filepath.Join(app.Env.Home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	updateShared := func(percent int) {
		t.Helper()
		raw := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d}}}`, percent, now.Add(time.Hour).Unix())
		if _, err := captureClaudeStatusline(raw, dir, now); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), now, now); err != nil {
			t.Fatal(err)
		}
	}
	assertShared := func(got *usageJSON, want float64) {
		t.Helper()
		if got == nil || got.Observation.Delivery != constants.UsageDeliveryLocalFile ||
			got.Observation.TimeBasis != constants.UsageTimeBasisUnknown ||
			len(got.Windows) != 1 || got.Windows[0].UsedPercent != want {
			t.Fatalf("shared reading = %+v, want %v%%", got, want)
		}
	}

	var owners sharedUsageOwners
	updateShared(25)
	first, err := app.localQuotaSnapshot(t.Context(), &owners)
	if err != nil || len(first.Accounts) != 0 {
		t.Fatalf("initial projection: %+v, %v", first, err)
	}
	assertShared(first.SharedClaudeUsage, 25)

	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	updateShared(55)
	refresh, err := app.localQuotaSnapshot(t.Context(), &owners)
	if err != nil || len(refresh.Accounts) != 1 ||
		refresh.Accounts[0].Tool != constants.ToolCodex || refresh.Accounts[0].Usage != nil {
		t.Fatalf("refresh projection: %+v, %v", refresh, err)
	}
	assertShared(refresh.SharedClaudeUsage, 55)

	for _, cachedOnly := range []bool{false, true} {
		_, _, shared, err := buildAccountItemsWithUsage(t.Context(), app, constants.ToolClaude, app.readState(), cachedOnly, false)
		if err != nil {
			t.Fatal(err)
		}
		assertShared(shared, 55)
	}

	getenv := app.Env.Getenv
	app.Env.Getenv = func(name string) string {
		if name == "CLAUDE_CONFIG_DIR" {
			t.Fatal("Codex listing consulted the Claude config directory")
		}
		return getenv(name)
	}
	_, _, shared, err := buildAccountItemsWithUsage(t.Context(), app, constants.ToolCodex, app.readState(), false, false)
	if err != nil || shared != nil {
		t.Fatalf("Codex listing included unrelated shared usage: %+v, %v", shared, err)
	}

	t.Setenv(constants.ClaudeSharedQuotaEnv, "")
	defaultProjection, err := app.localQuotaSnapshot(t.Context(), &owners)
	if err != nil || defaultProjection.SharedClaudeUsage != nil {
		t.Fatalf("default projection included shared usage: %+v, %v", defaultProjection, err)
	}
}

func TestSharedClaudeQuotaCodexListingLeavesClaudePinCacheAlone(t *testing.T) {
	t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
	app := overlayTestApp(t)
	dir := pinHere(t, app, modeShared)
	chdirTemp(t)
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	store := fragmentEnvValue(t, dir, "CLAUDE_CONFIG_DIR")
	reset := app.Now().Add(time.Hour).Unix()
	writeFile(t, filepath.Join(store, "usage-exact.json"), fmt.Sprintf(`{"fiveHour":{"usedPercent":55,"resetsAt":%d}}`, reset))

	cachePath := app.Paths.UsageCacheFile()
	for _, cachedOnly := range []bool{true, false} {
		items, _, shared, err := buildAccountItemsWithUsage(t.Context(), app, constants.ToolCodex, app.readState(), cachedOnly, false)
		if err != nil || shared != nil || len(items) != 1 {
			t.Fatalf("cachedOnly=%t: scoped listing: items=%+v shared=%+v err=%v", cachedOnly, items, shared, err)
		}
		if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
			t.Fatalf("cachedOnly=%t: listing changed the usage cache: %v", cachedOnly, err)
		}
	}

	t.Setenv(constants.ClaudeSharedQuotaEnv, "")
	if _, _, _, err := buildAccountItemsWithUsage(t.Context(), app, constants.ToolCodex, app.readState(), false, false); err != nil {
		t.Fatal(err)
	}
	cache, _ := loadUsageCache(cachePath)
	if reading, ok := cache.byAccount(constants.ToolClaude, "main"); ok {
		t.Fatalf("Codex listing assigned an unrelated shared Claude record: %+v", reading)
	}
}
