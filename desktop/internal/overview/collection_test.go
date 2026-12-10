package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func quotaFixture(t *testing.T) []byte {
	t.Helper()
	v := quotaSnapshot{Schema: 1, Event: "snapshot", ObservedAt: time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC), Accounts: []quotaAccount{}, SelectionState: "known", Isolated: &[]isolatedSelection{}}
	yes := true
	seconds := int64(3600)
	v.Accounts = append(v.Accounts, quotaAccount{Tool: "claude", Name: "main", Active: &yes, State: "sampled", Usage: &Reading{Source: "cache", ObservedAt: v.ObservedAt, Observation: &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: v.ObservedAt}, Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 30, ResetsAt: v.ObservedAt.Add(2 * time.Hour)}}}, Forecasts: []Forecast{{ID: "five_hour", Minutes: 300, State: "numeric", Basis: "client_response", SecondsToLimit: &seconds, ResetsAt: v.ObservedAt.Add(2 * time.Hour)}}})
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestQuotaContractAndSafeFailures(t *testing.T) {
	raw := quotaFixture(t)
	if _, err := decodeQuota(raw); err != nil {
		t.Fatal(err)
	}
	cases := []string{
		`{"phase":"baseline","refresh_projection":true,` + string(raw[1:]),
		`{"phase":"complete","refresh_projection":false,` + string(raw[1:]),
		`{"phase":"complete","refresh_projection":true,"refresh_projection":null,` + string(raw[1:]),
		strings.Replace(string(raw), `"used_percent":30,`, "", 1),
		strings.Replace(string(raw), `"used_percent":30`, `"used_percent":null`, 1), strings.Replace(string(raw), `"event":"snapshot"`, `"event":"snapshot","token":"CANARY"`, 1), strings.Replace(string(raw), `"used_percent":30`, `"used_percent":101`, 1), strings.Replace(string(raw), `"seconds_to_limit":3600`, `"seconds_to_limit":-1`, 1), strings.Replace(string(raw), `"selection_state":"known"`, `"selection_state":"unknown"`, 1), `{"schema_version":1,"ok":false,"error_code":"usage","message":"CANARY"}`, strings.Repeat("x", runner.WatchLineLimit+1),
	}
	for i, raw := range cases {
		if _, err := decodeQuota([]byte(raw)); err == nil || strings.Contains(err.Error(), "CANARY") {
			t.Fatalf("case %d: %v", i, err)
		}
	}
}

func TestSharedClaudeQuotaInWatchAndSavedInventory(t *testing.T) {
	const shared = `{"source":"local","observed_at":"2026-11-17T00:00:00Z",
		"observation":{"delivery":"local_file","time_basis":"unknown"},
		"windows":[{"id":"five_hour","minutes":300,"used_percent":100,"resets_at":"2026-11-17T02:00:00Z"}]}`
	for _, tc := range []struct {
		name    string
		reading string
		valid   bool
	}{
		{"valid", shared, true},
		{"account conflict", strings.Replace(shared, `"windows":`, `"window_conflicts":[{"id":"seven_day","reason":"statusline_conflict","resets_at":"2026-11-17T02:00:00Z"}],"windows":`, 1), false},
		{"missing percentage", strings.Replace(shared, `"used_percent":100,`, "", 1), false},
		{"wrong duration", strings.Replace(shared, `"minutes":300`, `"minutes":301`, 1), false},
		{"provider response", strings.Replace(shared, "local_file", "remote_response", 1), false},
		{"account field", strings.Replace(shared, `"source":"local"`, `"source":"local","account":"main"`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := []byte(`{"schema_version":1,"accounts":[],"shared_claude_usage":` + tc.reading + `}`)
			inventory, err := decodeAccountInventory(saved)
			if err != nil || (inventory.sharedClaudeUsage != nil) != tc.valid {
				t.Fatalf("saved inventory: %v, shared=%+v", err, inventory.sharedClaudeUsage)
			}
			watch := []byte(`{"schema_version":1,"phase":"complete","event":"snapshot","observed_at":"2026-11-17T00:00:01Z","selection_state":"unknown","accounts":[],"shared_claude_usage":` + tc.reading + `}`)
			snapshot, err := decodeQuota(watch)
			if (err == nil) != tc.valid || (snapshot.SharedClaudeUsage != nil) != tc.valid {
				t.Fatalf("watch: %v, shared=%+v", err, snapshot.SharedClaudeUsage)
			}
		})
	}
	account := fmt.Sprintf(quotaRecordAccount, "claude", "unavailable", "local", "2026-11-17T00:00:00Z", `{"delivery":"local_file","time_basis":"unknown"}`)
	rolledBack := strings.Replace(string(quotaRecordSnapshot(account)), `"accounts":`, `"shared_claude_usage":`+shared+`,"accounts":`, 1)
	rolledBack = strings.Replace(rolledBack, "2026-11-17T00:00:01Z", "2026-11-16T23:59:59Z", 1)
	snapshot, err := decodeQuota([]byte(rolledBack))
	if err != nil || snapshot.SharedClaudeUsage != nil || len(snapshot.Accounts) != 1 || snapshot.Accounts[0].Usage == nil {
		t.Fatalf("future shared reading prevented an account update: %+v, %v", snapshot, err)
	}
}

const quotaRecordAccount = `{"tool":%q,"account":"main","state":%q,"forecasts":[],
	"usage":{"source":%q,"observed_at":%q,"observation":%s,
	"windows":[{"id":"five_hour","minutes":300,"used_percent":100,"resets_at":"2026-11-17T02:00:00Z"}]}}`

func quotaRecordSnapshot(account string) []byte {
	return []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-17T00:00:01Z","selection_state":"unknown","accounts":[` + account + `]}`)
}

func TestOptionalQuotaRecordTime(t *testing.T) {
	const recordTime = "2026-11-17T00:00:00.123456789Z"
	const recorded = `,"recorded_at":"` + recordTime + `"`
	for _, tc := range []struct {
		name, tool, source, state, observation string
		localOnly, valid                       bool
	}{
		{"same second with nanoseconds", "codex", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown"` + recorded, true, true},
		{"old CLI", "codex", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown"`, true, false},
		{"malformed", "codex", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown","recorded_at":{"CANARY":true}`, true, false},
		{"non-UTC", "codex", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown","recorded_at":"2026-11-17T09:00:00+09:00"`, true, false},
		{"after file update", "codex", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown","recorded_at":"2026-11-17T00:00:01Z"`, true, false},
		{"future", "codex", "cache", "cache_replay", `"delivery":"cache_replay","time_basis":"unknown","recorded_at":"2999-11-17T00:00:00Z"`, true, false},
		{"Claude", "claude", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown"` + recorded, true, false},
		{"cached rollout with nanoseconds", "codex", "cache", "cache_replay", `"delivery":"cache_replay","time_basis":"unknown"` + recorded, true, true},
		{"Claude cache", "claude", "cache", "cache_replay", `"delivery":"cache_replay","time_basis":"unknown"` + recorded, true, false},
		{"cache with local delivery", "codex", "cache", "cache_replay", `"delivery":"local_file","time_basis":"unknown"` + recorded, false, false},
		{"cache with client time basis", "codex", "cache", "cache_replay", `"delivery":"cache_replay","time_basis":"client_response"` + recorded, false, false},
		{"cache after file update", "codex", "cache", "cache_replay", `"delivery":"cache_replay","time_basis":"unknown","recorded_at":"2026-11-17T00:00:01Z"`, true, false},
		{"remote response", "codex", "cache", "sampled", `"delivery":"remote_response","time_basis":"client_response","at":"2026-11-17T00:00:00Z"` + recorded, false, false},
		{"local with response time", "codex", "local", "unavailable", `"delivery":"local_file","time_basis":"unknown","at":"2026-11-17T00:00:00Z"` + recorded, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mtime := "2026-11-17T00:00:00Z"
			if tc.name == "future" {
				mtime = "2999-11-17T00:00:00Z"
			}
			account := fmt.Sprintf(quotaRecordAccount, tc.tool, tc.state, tc.source, mtime, "{"+tc.observation+"}")
			s, err := decodeQuota(quotaRecordSnapshot(account))
			if err != nil || s.validLocalOnly() != tc.localOnly {
				t.Fatalf("snapshot profile changed: %v, local-only %v", err, s.validLocalOnly())
			}
			rows, err := decode([]byte(`{"schema_version":1,"accounts":[` + account + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			for _, usage := range []*Reading{s.Accounts[0].Usage, rows[0].Usage} {
				at := a.quotaEvidenceTime(usage, time.RFC3339Nano)
				want := time.Time{}
				if tc.valid {
					want = mustQuotaTestTime(t, recordTime)
				}
				if strings.HasPrefix(at, "Recorded at ") != tc.valid || !usage.recordedAt().Equal(want) {
					t.Errorf("reading time = %q", at)
				}
				if !usage.ObservedAt.Equal(mustQuotaTestTime(t, mtime)) || len(usage.Windows) != 1 || usage.Windows[0].Used != 100 {
					t.Errorf("lost original reading: %+v", usage)
				}
			}
		})
	}
}

func mustQuotaTestTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestAppServerReceiptEvidence(t *testing.T) {
	const recv = `2026-11-17T00:00:00.123456789Z`
	for _, tc := range []struct {
		name, tool, receivedAt string
		valid                  bool
	}{
		{"Codex receipt", "codex", recv, true},
		{"foreign tool", "claude", recv, false},
		{"after snapshot", "codex", "2026-11-17T00:00:02Z", false},
		{"mismatched time", "codex", "2026-11-16T23:59:59Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const recorded = "2026-11-16T23:40:00Z"
			observation := fmt.Sprintf(`{"delivery":"cache_replay","time_basis":"unknown","app_server_received_at":%q,"recorded_at":%q}`, tc.receivedAt, recorded)
			account := fmt.Sprintf(quotaRecordAccount, tc.tool, "cache_replay", "cache", "2026-11-17T00:00:00Z", observation)
			snapshot, err := decodeQuota(quotaRecordSnapshot(account))
			if err != nil || !snapshot.validLocalOnly() {
				t.Fatalf("display-only replay: %v", err)
			}
			rows, err := decode([]byte(`{"schema_version":1,"accounts":[` + account + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			for _, reading := range []*Reading{snapshot.Accounts[0].Usage, rows[0].Usage} {
				label := a.quotaEvidenceTime(reading, time.RFC3339Nano)
				want := reading.ObservedAt
				if !tc.valid && tc.tool == "codex" {
					want = mustQuotaTestTime(t, recorded)
				}
				if strings.HasPrefix(label, a.text("quotaAppServerReceived")) != tc.valid ||
					reading.Observation.hasResponseBy(snapshot.ObservedAt) || len(reading.Windows) != 1 ||
					(reading.displayFreshness() == readingFreshness) != tc.valid || !reading.displayObservationTime().Equal(want) {
					t.Fatalf("receipt changed reading or new response evidence: %q, %+v", label, reading)
				}
			}
		})
	}
}

func TestClaudeProviderReceiptEvidence(t *testing.T) {
	const received = "2026-11-17T00:00:00.123456789Z"
	for _, tc := range []struct {
		name, tool, source, delivery, responseAt, receivedAt string
		valid                                                bool
	}{
		{"verified provider replay", "claude", "cache", "cache_replay", "", received, true},
		{"verified live response", "claude", "cache", "remote_response", received, received, true},
		{"live without a verified receipt", "claude", "cache", "remote_response", received, "", false},
		{"receipt contradicts live response", "claude", "cache", "remote_response", received, "2026-11-17T00:00:00.234Z", false},
		{"local file", "claude", "local", "local_file", "", received, false},
		{"foreign tool", "codex", "cache", "cache_replay", "", received, false},
		{"future receipt", "claude", "cache", "cache_replay", "", "2999-11-17T00:00:03Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			basis, response := "unknown", ""
			if tc.responseAt != "" {
				basis = "client_response"
				response = fmt.Sprintf(`,"at":%q`, tc.responseAt)
			}
			observation := fmt.Sprintf(`{"delivery":%q,"time_basis":%q,"claude_provider_received_at":%q%s}`, tc.delivery, basis, tc.receivedAt, response)
			account := fmt.Sprintf(quotaRecordAccount, tc.tool, "cache_replay", tc.source, "2026-11-17T00:00:00Z", observation)
			snapshot, err := decodeQuota(quotaRecordSnapshot(account))
			if err != nil {
				t.Fatal(err)
			}
			rows, err := decode([]byte(`{"schema_version":1,"accounts":[` + account + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range []*Reading{snapshot.Accounts[0].Usage, rows[0].Usage} {
				at := row.Observation.claudeProviderAt()
				if (!at.IsZero()) != tc.valid || row.Observation.hasResponseBy(snapshot.ObservedAt) != (tc.responseAt != "") || len(row.Windows) != 1 {
					t.Fatalf("wrong provider evidence: %+v", row)
				}
			}
		})
	}
}

func TestCollectionPreferences(t *testing.T) {
	p := CollectionPreferences{filepath.Join(t.TempDir(), "prefs", "collection.json")}
	if enabled, err := p.Load(); !enabled || err != nil {
		t.Fatalf("missing: %v %v", enabled, err)
	}
	for _, enabled := range []bool{false, true, false} {
		if err := p.Save(enabled); err != nil {
			t.Fatal(err)
		}
		got, err := p.Load()
		if err != nil || got != enabled {
			t.Fatalf("saved: %v %v", got, err)
		}
	}
	for path, mode := range map[string]os.FileMode{p.Path: 0o600, filepath.Dir(p.Path): 0o700} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("permissions: %v %v", info, err)
		}
	}
	if err := os.WriteFile(p.Path, []byte(`{"Enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if enabled, err := p.Load(); !enabled || err != nil {
		t.Fatalf("case-insensitive preference compatibility: %v %v", enabled, err)
	}
	for _, raw := range []string{
		`{}`, `{"enabled":"false"}`, `{"enabled":true,"extra":"CANARY"}`, `{"enabled":true} {}`,
		`{"en-abled":true}`,
		`{"enabled":false,"enabled":true}`, `{"enabled":false,"Enabled":true}`,
	} {
		if err := os.WriteFile(p.Path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if enabled, err := p.Load(); enabled || err == nil {
			t.Fatalf("invalid preferences enabled: %s", raw)
		}
	}
}

type fakeWatch struct {
	lines   chan []byte
	stopped chan struct{}
	once    sync.Once
	result  runner.WatchResult
}

func newFakeWatch() *fakeWatch {
	return &fakeWatch{lines: make(chan []byte, 8), stopped: make(chan struct{})}
}
func (p *fakeWatch) Lines() <-chan []byte     { return p.lines }
func (p *fakeWatch) RequestStop()             { p.once.Do(func() { close(p.stopped); close(p.lines) }) }
func (p *fakeWatch) Wait() runner.WatchResult { <-p.stopped; return p.result }
func TestCollectorSingleChildStopBeforeClearAndLateGeneration(t *testing.T) {
	p := newFakeWatch()
	started := 0
	var argv []string
	c, err := NewCollector("/tmp/kae", func(binary string) (runner.WatchProcess, error) {
		if binary != "/tmp/kae" {
			t.Error(binary)
		}
		started++
		return p, nil
	}, func(_ context.Context, r runner.ReadRequest) (runner.ReadResult, error) {
		select {
		case <-p.stopped:
		default:
			t.Error("clear before exit")
		}
		argv = r.Args
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan CollectionEvent, 4)
	generation := c.SetEnabled(true)
	c.Start(generation, func(e CollectionEvent) { events <- e })
	p.lines <- quotaFixture(t)
	e := <-events
	if e.Snapshot == nil || e.Generation != generation {
		t.Fatalf("event: %#v", e)
	}
	next := c.SetEnabled(false)
	if next == generation {
		t.Fatal("generation unchanged")
	}
	if err := c.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(argv, []string{"quota", "clear", "--yes", "--json"}) {
		t.Fatal(argv)
	}
	c.Start(generation, func(CollectionEvent) { t.Error("stale start") })
	c.Close()
	c.Start(c.SetEnabled(true), func(CollectionEvent) { t.Error("closed start") })
	if started != 1 {
		t.Fatalf("starts %d", started)
	}
}

// A forecast for a verified App Server response uses the same decoder and
// window checks as other sources, so one invalid forecast still fails closed.
func TestQuotaSnapshotAcceptsAppServerForecasts(t *testing.T) {
	now := time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC)
	reset := now.Add(5 * 24 * time.Hour)
	trend := fmt.Sprintf(`[{"observed_at":%q,"used_percent":40},{"observed_at":%q,"used_percent":42}]`, now.Add(-10*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	weekly := fmt.Sprintf(`{"id":"seven_day","minutes":10080,"state":"insufficient_history","basis":"client_response","resets_at":%q,"trend":%s}`, reset.Format(time.RFC3339), trend)
	for _, tc := range []struct {
		name, forecasts string
		valid           bool
	}{
		{"admitted response", "[" + weekly + "]", true},
		{"no forecast yet", "[]", true},
		{"forecast for an absent window", `[{"id":"five_hour","minutes":300,"state":"insufficient_history","basis":"client_response"}]`, false},
		{"duplicate forecast", "[" + weekly + "," + weekly + "]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"main"}],"accounts":[{"tool":"codex","account":"main","active":true,"state":"sampled","forecasts":%s,"usage":{"source":"app_server","observed_at":%q,"observation":{"delivery":"remote_response","time_basis":"client_response","at":%q},"windows":[{"id":"seven_day","minutes":10080,"used_percent":42,"resets_at":%q}]}}]}`,
				now.Format(time.RFC3339Nano), tc.forecasts, now.Format(time.RFC3339), now.Format(time.RFC3339Nano), reset.Format(time.RFC3339))
			snapshot, err := decodeQuota([]byte(raw))
			if !tc.valid {
				if err == nil {
					t.Fatal("an invalid App Server forecast was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			f := windowForecast(row, row.Usage.Windows[0])
			if tc.forecasts == "[]" {
				if f.State != "" {
					t.Fatalf("forecast appeared without one: %+v", f)
				}
				return
			}
			if f.State != "insufficient_history" || !f.ResetsAt.Equal(reset) || len(f.Trend) != 2 || row.Usage.Source != "app_server" {
				t.Fatalf("App Server forecast lost its state, reset or trend: %+v", f)
			}
		})
	}
}
