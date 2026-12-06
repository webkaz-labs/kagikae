package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestOwnedWatchRefreshPreservesSampledForecast(t *testing.T) {
	for _, tc := range []struct {
		name string
		read func(a *App)
	}{
		{"focus", (*App).ActivateOverview},
		{"outlook", (*App).toggleForecast},
		{"missing account detail", func(a *App) { a.openDetail("claude/side") }},
		{"CmdR", func(a *App) { ui.NewTester(a.View, 450, 500).Key(ui.Cmd, ui.KeyR) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			queue := make(chan func(), 8)
			a.Publish = func(fn func()) { queue <- fn }
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			snapshot.Accounts[0].Credential = "ok"
			inactive := false
			snapshot.Phase = "complete"
			snapshot.Accounts = append(snapshot.Accounts, quotaAccount{
				Tool: "claude", Name: "side", Active: &inactive, State: "unavailable", Forecasts: []Forecast{},
			})
			responseAt := snapshot.Accounts[0].Usage.Observation.At
			originalSnapshotAt := responseAt.Add(150 * time.Nanosecond)
			snapshot.ObservedAt = originalSnapshotAt
			displayTime := responseAt.Add(time.Minute)
			a.Now = func() time.Time { return displayTime }

			listing := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("refresh launched a separate listing")
				return runner.ReadResult{}, errRead
			}
			reader, err := NewReader("/tmp/kae", listing)
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			watch := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
			collector, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { return watch, nil }, listing)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.ConfigureCollection(collector, CollectionPreferences{filepath.Join(t.TempDir(), "prefs.json")}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(a.Close)
			deliver := func() {
				t.Helper()
				raw, err := json.Marshal(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				watch.lines <- raw
				receiveUpdate(t, queue)()
			}
			assertEstimate := func(when string) {
				t.Helper()
				row := a.Accounts[0]
				label := a.numericForecast(row, row.Usage.Windows[0], a.Now())
				events := a.limitEvents(a.Now())
				if label != "Limit ~59m" || len(events) != 1 || events[0].eta != 59*time.Minute {
					t.Errorf("%s: account estimate %q, outlook events %+v", when, label, events)
				}
			}

			a.StartOverview()
			deliver()
			assertEstimate("after accepted watch")
			tc.read(a)
			if !a.loading || watch.refreshes != 1 {
				t.Fatal("refresh did not use the same owned watch")
			}
			assertEstimate("while the next snapshot is pending")

			snapshot.ObservedAt = displayTime
			snapshot.Accounts[0].SampledSnapshotAt = originalSnapshotAt
			deliver()
			row := a.Accounts[0]
			if a.failed || a.loading || !a.live || !a.accountObservedAt.Equal(displayTime) ||
				!row.QuotaObservedAt.Equal(originalSnapshotAt) || !row.Usage.Observation.At.Equal(responseAt) {
				t.Fatalf("refresh did not preserve sample and advance inventory: inventory=%v row=%+v", a.accountObservedAt, row)
			}
			assertEstimate("after successful owned refresh")

			displayTime = responseAt.Add(15 * time.Minute)
			snapshot.ObservedAt = displayTime
			deliver()
			if a.numericForecast(a.Accounts[0], row.Usage.Windows[0], a.Now()) != "" || len(a.limitEvents(a.Now())) != 0 {
				t.Fatal("refresh replenished the original sample's eligibility")
			}
		})
	}
}

func TestQuotaRetainedSampleTimestamp(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Phase = "complete"
	responseAt := snapshot.Accounts[0].Usage.Observation.At
	snapshot.ObservedAt = responseAt.Add(time.Minute)
	snapshot.Accounts[0].SampledSnapshotAt = responseAt.Add(150 * time.Nanosecond)
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decodeQuota(raw); err != nil || !got.Accounts[0].SampledSnapshotAt.Equal(snapshot.Accounts[0].SampledSnapshotAt) || got.validLocalOnly() {
		t.Fatalf("retained remote sample: %+v, %v", got, err)
	}

	for _, tc := range []struct{ name, from, to string }{
		{"explicit null", `"2026-11-17T00:00:00.00000015Z"`, "null"},
		{"zero", `"2026-11-17T00:00:00.00000015Z"`, `"0001-01-01T00:00:00Z"`},
		{"malformed", `"2026-11-17T00:00:00.00000015Z"`, `"just now"`},
		{"before response", `"2026-11-17T00:00:00.00000015Z"`, `"2026-11-16T23:59:59Z"`},
		{"after envelope", `"2026-11-17T00:00:00.00000015Z"`, `"2026-11-17T00:02:00Z"`},
		{"baseline", `"phase":"complete"`, `"phase":"baseline"`},
		{"phase omitted", `"phase":"complete",`, ""},
		{"replay state", `"state":"sampled"`, `"state":"cache_replay"`},
		{"replay delivery", `"delivery":"remote_response"`, `"delivery":"cache_replay"`},
		{"unknown basis", `"time_basis":"client_response"`, `"time_basis":"unknown"`},
		{"local source", `"source":"cache"`, `"source":"local"`},
		{"rejected", `"state":"sampled"`, `"state":"sampled","request_authentication":"rejected"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Replace(string(raw), tc.from, tc.to, 1)
			if input == string(raw) {
				t.Fatal("fixture replacement did not match")
			}
			if _, err := decodeQuota([]byte(input)); err == nil {
				t.Fatal("accepted invalid retained sample")
			}
		})
	}
}

func TestCollectorLegacyFallbackRequiresDefaultModeAndPreStreamUsageExit(t *testing.T) {
	for _, tc := range []struct {
		name, startup string
		option        string
		wantSnapshot  bool
		wantWarning   bool
	}{
		{"default usage exit", "printf 'usage rejection\\n' >&2; exit 64", "", true, false},
		{"older CLI rejects file trial", "printf 'unsupported option\\n' >&2; exit 64", " --codex-live-file", false, true},
		{"older CLI rejects shared inventory", "printf 'unsupported option\\n' >&2; exit 64", " --full-inventory --codex-shared-file=main", false, true},
		{"other exit", "printf 'current watch failed\\n' >&2; exit 1", "", false, true},
		{"usage exit with stdout", "printf 'partial'; exit 64", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "inert-watch")
			raw := quotaFixture(t)
			script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  'quota watch --include-local-usage --json --refresh-stdin%s') %s ;;
  'quota watch --include-local-usage --json') printf '%%s\n' '%s' ;;
  *) exit 3 ;;
esac
`, tc.option, tc.startup, raw)
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			read := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("collector started an unrelated command")
				return runner.ReadResult{}, errRead
			}
			handoff := (*runner.QuotaHandoff)(nil)
			collector, err := NewConnectedCollector(binary, handoff, read, tc.option == " --codex-live-file")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(collector.Close)
			if tc.option == " --full-inventory --codex-shared-file=main" {
				collector.selectCodexSharedFile("main")
			}
			events := make(chan CollectionEvent, 3)
			gen := collector.SetEnabled(true)
			collector.Start(gen, func(e CollectionEvent) { events <- e })
			timeout := time.After(5 * time.Second)
			receivedSnapshot := false
			for {
				select {
				case <-timeout:
					t.Fatal("collector did not finish")
				case event := <-events:
					if event.Snapshot != nil {
						receivedSnapshot = true
						if collector.refreshWatch(gen) != nil {
							t.Fatal("fallback advertised unsupported refresh capability")
						}
					}
					if event.Unavailable {
						if receivedSnapshot != tc.wantSnapshot || event.Warning != tc.wantWarning {
							t.Fatalf("snapshot=%v warning=%v", receivedSnapshot, event.Warning)
						}
						return
					}
				}
			}
		})
	}
}
