package overview

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func drainCollection(t *testing.T, queue <-chan func(), until func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for !until() {
		select {
		case fn := <-queue:
			fn()
		case <-deadline.C:
			t.Fatal("collection callback did not finish")
		}
	}
}

func TestCollectionAppLifecyclePreferencesAndSourceGuard(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 32)
	a.Publish = func(fn func()) { queue <- fn }
	processes := make(chan *fakeWatch, 4)
	c, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { p := newFakeWatch(); processes <- p; return p, nil }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	prefs := CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}
	if err := a.ConfigureCollection(c, prefs); err != nil {
		t.Fatal(err)
	}
	a.StartCollection()
	p := <-processes
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a.Now = func() time.Time { return snapshot.ObservedAt }
	p.lines <- quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`)
	drainCollection(t, queue, func() bool { return a.live })
	if len(a.Accounts) != 1 || a.Accounts[0].Credential != "expiring" || a.collectionState != "collecting" {
		t.Fatal("watch lost saved authentication or source")
	}
	p.lines <- quotaAuthFixture(t, `,"credential":"stale"`)
	paused := receiveUpdate(t, queue)
	a.switchApplying = true
	paused()
	a.switchApplying = false
	if a.Accounts[0].Credential != "expiring" {
		t.Fatal("late authentication applied while switch was paused")
	}
	a.CloseOverview()
	a.CloseManagement()
	select {
	case <-p.stopped:
		t.Fatal("view close stopped collection")
	default:
	}
	// Queue a valid old-source event, then choose demo before applying it.
	p.lines <- quotaAuthFixture(t, `,"credential":"stale"`)
	var late func()
	select {
	case late = <-queue:
	case <-time.After(3 * time.Second):
		t.Fatal("no late event")
	}
	a.refresh(false)
	late()
	drainCollection(t, queue, func() bool { return !a.loading })
	if a.live || len(a.Accounts) != 5 {
		t.Fatal("late watch snapshot revived live source")
	}
	a.SetCollectionEnabled(false)
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	if enabled, err := prefs.Load(); enabled || err != nil {
		t.Fatal("stop choice not saved")
	}
	a.SetCollectionEnabled(true)
	p2 := <-processes
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	p2.lines <- quotaFixture(t)
	drainCollection(t, queue, func() bool { return a.collectionState == "collecting" })
	if a.Accounts[0].Credential != "" || !a.Accounts[0].ReloginBy.IsZero() {
		t.Fatal("old stream retained earlier authentication")
	}
	p2.lines <- quotaAuthFixture(t, `,"credential":"stale"`)
	late = receiveUpdate(t, queue)
	a.SetCollectionEnabled(false)
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	a.SetCollectionEnabled(true)
	p3 := <-processes
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	p3.lines <- quotaAuthFixture(t, `,"credential":"ok","relogin_by":"2026-12-01T00:00:00Z"`)
	drainCollection(t, queue, func() bool { return a.collectionState == "collecting" })
	late()
	if a.Accounts[0].Credential != "ok" || a.Accounts[0].ReloginBy.Format(time.RFC3339) != "2026-12-01T00:00:00Z" {
		t.Fatal("old generation replaced fresh saved authentication")
	}
	a.ClearCollection()
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	if a.collectionState != "cleared" || len(a.Accounts[0].Forecasts) != 0 {
		t.Fatal("clear result not reflected")
	}
	if raw, err := os.ReadFile(prefs.Path); err != nil || string(raw) != "{\"enabled\":false}\n" {
		t.Fatal("saved authentication entered collection preferences", err)
	}
	a.Close()
	select {
	case <-p3.stopped:
	default:
		t.Fatal("quit returned before signal")
	}
	a2 := testApp()
	if err := a2.ConfigureCollection(c, prefs); err != nil || a2.collectionEnabled {
		t.Fatal("restart did not preserve stop")
	}
}

func TestCollectionClearFailureAndUnsupportedKeepManual(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	c, _ := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { return nil, errors.New("CANARY") }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":false,"message":"CANARY"}`)}, nil
	})
	if err := a.ConfigureCollection(c, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
		t.Fatal(err)
	}
	a.StartCollection()
	drainCollection(t, queue, func() bool { return a.collectionState == "unavailable" })
	if !strings.Contains(a.collectionStatus(), "unavailable") || strings.Contains(a.collectionStatus(), "CANARY") {
		t.Fatal(a.collectionStatus())
	}
	a.LiveSource = func(context.Context) ([]Account, error) { return []Account{{Tool: "claude", Name: "main"}}, nil }
	a.refresh(true)
	drainCollection(t, queue, func() bool { return !a.loading })
	if !a.live {
		t.Fatal("manual compatibility lost")
	}
	a.ClearCollection()
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	if a.collectionState != "clearFailed" || strings.Contains(a.collectionStatus(), "CANARY") {
		t.Fatal("false clear success")
	}
	a.Close()
}

func TestQuotaProjectionAndConditionalEstimate(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	row := a.Accounts[0]
	w := row.Usage.Windows[0]
	now := snapshot.ObservedAt
	if got := a.numericForecast(row, w, now); got != "Limit ~1h" {
		t.Fatal(got)
	}
	for _, change := range []string{"expired", "future", "future-observation", "reversed-observation", "old-observation", "clock-reversed", "reached", "stopped", "basis", "cache", "reset", "elapsed"} {
		t.Run(change, func(t *testing.T) {
			copy := row
			copy.Forecasts = append([]Forecast(nil), row.Forecasts...)
			usage := *row.Usage
			observation := *usage.Observation
			usage.Observation = &observation
			copy.Usage = &usage
			window := w
			at := now
			a.collectionState = "collecting"
			switch change {
			case "expired":
				at = now.Add(15 * time.Minute)
			case "future":
				at = now.Add(-time.Second)
			case "future-observation":
				observation.At = now.Add(time.Second)
			case "reversed-observation":
				copy.QuotaObservedAt = now.Add(-time.Second)
			case "old-observation":
				observation.At = now.Add(-15 * time.Minute)
			case "clock-reversed":
				copy.Forecasts[0].State = "clock_reversed"
				copy.Forecasts[0].SecondsToLimit = nil
			case "reached":
				window.Used = 100
			case "stopped":
				a.collectionState = "stopped"
			case "basis":
				observation.TimeBasis = "unknown"
			case "cache":
				observation.Delivery = "cache_replay"
			case "reset":
				window.ResetsAt = window.ResetsAt.Add(time.Minute)
			case "elapsed":
				short := int64(30)
				copy.Forecasts[0].SecondsToLimit = &short
				at = now.Add(time.Minute)
			}
			if got := a.numericForecast(copy, window, at); got != "" {
				t.Fatal("invented estimate", got)
			}
		})
	}
	// Shared recorded main and independently selected side must remain distinct.
	snapshot.Isolated = &[]isolatedSelection{{Tool: "claude", Account: "side", Home: "/tmp/isolated"}}
	a.applyQuota(snapshot)
	if a.Accounts[0].GlobalMode != "isolated" || a.activeLabel(a.Accounts[0]) != a.text("sharedRecorded") {
		t.Fatal("isolated conflated with shared")
	}
	snapshot.SelectionState = "unknown"
	snapshot.Isolated = nil
	snapshot.Accounts[0].Active = nil
	a.applyQuota(snapshot)
	if globalMarked(a.Accounts[0]) || a.Accounts[0].GlobalMode != "unknown" {
		t.Fatal("unknown selection inferred active")
	}
}

func TestQuotaEstimateAgesFromResponse(t *testing.T) {
	for _, tc := range []struct {
		name          string
		used          float64
		seconds       int64
		snapshotDelay time.Duration
		displayDelay  time.Duration
		want          string
	}{
		// CLI observations at t0-20m: 59%, t0-10m: 79%, t0: 99%, with
		// reset at t0+2h, produce a 30-second estimate at the t0 response.
		{"elapsed-before-snapshot", 99, 30, time.Minute, time.Minute, ""},
		{"positive-after-delayed-snapshot", 30, 3600, 2 * time.Minute, 3 * time.Minute, "Limit ~57m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			t0 := snapshot.ObservedAt
			snapshot.ObservedAt = t0.Add(tc.snapshotDelay)
			snapshot.Accounts[0].Usage.Windows[0].Used = tc.used
			snapshot.Accounts[0].Forecasts[0].SecondsToLimit = &tc.seconds
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			row := a.Accounts[0]
			if got := a.numericForecast(row, row.Usage.Windows[0], t0.Add(tc.displayDelay)); got != tc.want {
				t.Fatalf("estimate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestForecastSyntheticViews(t *testing.T) {
	snapshot, err := decodeQuota(quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`))
	if err != nil {
		t.Fatal(err)
	}
	for _, ja := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, width := range []int{450, 360} {
				name := fmt.Sprintf("ja-%t-dark-%t-width-%d", ja, dark, width)
				t.Run(name, func(t *testing.T) {
					a := testApp()
					a.Japanese = ja
					a.Now = func() time.Time { return snapshot.ObservedAt }
					a.applyQuota(snapshot)
					a.collectionState = "collecting"
					a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "side", Credential: "stale", Usage: &Reading{Source: "cache", ObservedAt: snapshot.ObservedAt, Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: snapshot.ObservedAt.Add(time.Hour)}}}}, Account{Tool: "cursor", Name: "main"})
					tt := ui.NewTesterWith(a.View, width, 500, ui.TesterOptions{Dark: dark})
					if !tt.HasText("5h · "+a.text("limitEstimate")+" ~1h") || !tt.HasText(a.text("resetHeading")) {
						t.Fatal("forecast/reset heading missing")
					}
					if tt.HasText(a.text("forecast_insufficient_history")) {
						t.Fatal("dedicated forecast row appeared in list")
					}
					for _, key := range []string{"authExpiring", "authStale", "authUnknown"} {
						if !tt.HasText(a.text(key)) {
							t.Fatal("saved authentication badge missing", key)
						}
					}
					if dir := os.Getenv("KAE_FORECAST_SYNTHETIC_RENDERS"); dir != "" {
						if !absolutePath(dir) {
							t.Fatal("render path must be absolute")
						}
						if err := os.MkdirAll(dir, 0o700); err != nil {
							t.Fatal(err)
						}
						f, err := os.Create(filepath.Join(dir, name+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(f, tt.Image())
						closeErr := f.Close()
						if err != nil || closeErr != nil {
							t.Fatal(err, closeErr)
						}
					}
				})
			}
		}
	}
}

// The SDK's RunOnMain waits for the main-thread callback. Quit itself runs on
// that thread, so completion of worker I/O must precede publishing its result.
func TestCollectionQuitDoesNotWaitForMainThreadPublisher(t *testing.T) {
	for _, mode := range []string{"start-error", "stop-preferences", "clear"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp()
			entered := make(chan struct{}, 4)
			release := make(chan struct{})
			a.Publish = func(func()) { entered <- struct{}{}; <-release }
			c, _ := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { return nil, errRead }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
			})
			if err := a.ConfigureCollection(c, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "start-error":
				a.StartCollection()
			case "stop-preferences":
				a.SetCollectionEnabled(false)
			case "clear":
				a.ClearCollection()
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("worker did not publish")
			}
			done := make(chan struct{})
			go func() { a.Close(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("quit waited for main-thread callback")
			}
			close(release)
		})
	}
}
