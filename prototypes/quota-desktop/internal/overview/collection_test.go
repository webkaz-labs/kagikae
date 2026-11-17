package overview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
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
		strings.Replace(string(raw), `"used_percent":30,`, "", 1),
		strings.Replace(string(raw), `"used_percent":30`, `"used_percent":null`, 1), strings.Replace(string(raw), `"event":"snapshot"`, `"event":"snapshot","token":"CANARY"`, 1), strings.Replace(string(raw), `"used_percent":30`, `"used_percent":101`, 1), strings.Replace(string(raw), `"seconds_to_limit":3600`, `"seconds_to_limit":-1`, 1), strings.Replace(string(raw), `"selection_state":"known"`, `"selection_state":"unknown"`, 1), `{"schema_version":1,"ok":false,"error_code":"usage","message":"CANARY"}`, strings.Repeat("x", runner.WatchLineLimit+1),
	}
	for i, raw := range cases {
		if _, err := decodeQuota([]byte(raw)); err == nil || strings.Contains(err.Error(), "CANARY") {
			t.Fatalf("case %d: %v", i, err)
		}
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
	for _, raw := range []string{`{}`, `{"enabled":"false"}`, `{"enabled":true,"extra":"CANARY"}`, `{"enabled":true} {}`} {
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
