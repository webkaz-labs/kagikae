package overview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

type restartTimer struct {
	delay   time.Duration
	fire    chan time.Time
	stopped bool
}

type restartFixture struct {
	t       *testing.T
	a       *App
	queue   chan func()
	watches []*fakeWatch
	started chan struct{}
	timers  []*restartTimer
	now     time.Time
	// failStart makes the next starts fail.
	failStart bool
}

func newRestartFixture(t *testing.T) *restartFixture {
	t.Helper()
	f := &restartFixture{t: t, a: testApp(), queue: make(chan func(), 8), started: make(chan struct{}, 16), now: testNow}
	f.a.Now = func() time.Time { return f.now }
	f.a.Publish = func(fn func()) { f.queue <- fn }
	f.a.watchTimer = func(d time.Duration) (<-chan time.Time, func()) {
		timer := &restartTimer{delay: d, fire: make(chan time.Time, 1)}
		f.timers = append(f.timers, timer)
		return timer.fire, func() { timer.stopped = true }
	}
	collector, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
		if f.failStart {
			f.started <- struct{}{}
			return nil, errRead
		}
		p := newFakeWatch()
		f.watches = append(f.watches, p)
		f.started <- struct{}{}
		return p, nil
	}, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.a.ConfigureCollection(collector, CollectionPreferences{filepath.Join(t.TempDir(), "prefs.json")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.a.Close)
	f.a.live = true
	f.a.StartCollection()
	waitSignal(t, f.started, "no watch signal")
	return f
}

func (f *restartFixture) watch() *fakeWatch { return f.watches[len(f.watches)-1] }
func (f *restartFixture) apply()            { receiveUpdate(f.t, f.queue)() }

func (f *restartFixture) report() {
	f.t.Helper()
	f.send("complete")
}

// send delivers a snapshot of phase from the current watch.
func (f *restartFixture) send(phase string) {
	f.t.Helper()
	snapshot, err := decodeQuota(quotaFixture(f.t))
	if err != nil {
		f.t.Fatal(err)
	}
	snapshot.Phase = phase
	if phase == "baseline" {
		for i := range snapshot.Accounts {
			snapshot.Accounts[i].State, snapshot.Accounts[i].Forecasts = "pending", []Forecast{}
		}
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		f.t.Fatal(err)
	}
	f.watch().lines <- raw
	f.apply()
}

// die ends the current watch without the app asking.
func (f *restartFixture) die(exitCode int) {
	f.watch().result = runner.WatchResult{Failed: exitCode != 0, ExitCode: exitCode}
	f.watch().RequestStop()
	f.apply()
}

// fire lets the latest restart timer expire and waits for the next watch.
func (f *restartFixture) fire() {
	f.t.Helper()
	f.timers[len(f.timers)-1].fire <- f.now
	f.apply()
	waitSignal(f.t, f.started, "no watch signal")
}

func (f *restartFixture) delays() []time.Duration {
	var delays []time.Duration
	for _, timer := range f.timers {
		delays = append(delays, timer.delay)
	}
	return delays
}

func TestStoppedWatchRestartsWithGrowingDelaysUntilStable(t *testing.T) {
	f := newRestartFixture(t)
	for i := range 5 {
		if got := f.a.watchAttention() != ""; got {
			t.Fatalf("menu bar line before restart %d failed", i)
		}
		f.die(1)
		if i == 3 {
			break
		}
		f.fire()
	}
	want := []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}
	if got := f.delays(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if f.a.watchAttention() == "" || !slices.Contains(f.a.MenuBarNotices(), f.a.watchAttention()) {
		t.Fatal("three failed restarts gave no menu bar line")
	}
	f.fire()
	f.die(1)
	if got := f.timers[len(f.timers)-1].delay; got != 10*time.Minute {
		t.Fatal("cap:", got)
	}
	f.fire()
	// A short healthy run keeps the delays; a stable one starts them again.
	f.report()
	if f.a.watchStoppedText() != "" || f.a.watchAttention() != "" {
		t.Fatal("a reporting watch still says it is stopped")
	}
	f.now = f.now.Add(watchStableAfter - time.Second)
	f.die(1)
	if got := f.timers[len(f.timers)-1].delay; got != 10*time.Minute {
		t.Fatal("short run:", got)
	}
	f.fire()
	f.report()
	f.now = f.now.Add(watchStableAfter)
	f.die(1)
	if got := f.timers[len(f.timers)-1].delay; got != 5*time.Second {
		t.Fatal("stable run:", got)
	}
	// Turning collection on again starts the delays again.
	f.fire()
	f.die(1)
	f.a.SetCollectionEnabled(false)
	f.apply()
	f.a.SetCollectionEnabled(true)
	waitSignal(t, f.started, "no watch signal")
	f.apply()
	f.die(1)
	if got := f.timers[len(f.timers)-1].delay; got != 5*time.Second {
		t.Fatal("enabled again:", got)
	}
}

func TestWatchStopReasonsAndRestart(t *testing.T) {
	report := func(code string) string {
		return `{"schema_version":1,"ok":false,"error_code":"` + code + `","message":"x"}`
	}
	for _, tc := range []struct {
		name, line string
		exit       int
		want       watchStopReason
		restarts   bool
	}{
		{"error exit", "", 1, watchStopExit, true},
		{"clean exit", "", 0, watchStopExit, true},
		{"signal", "", -1, watchStopExit, true},
		{"lock busy", report("lock_busy"), -1, watchStopBusy, true},
		{"lock busy exit", "", 4, watchStopBusy, true},
		{"invalid config exit", "", 2, watchStopConfig, false},
		{"unreadable line", `{"new_field":1}`, -1, watchStopOutput, true},
		{"general error", report("error"), 1, watchStopExit, true},
		{"old kae usage", "", 64, watchStopUsage, false},
		{"invalid config", report("invalid_config"), -1, watchStopConfig, false},
		{"unsupported", "", 5, watchStopUnsupported, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestartFixture(t)
			if tc.line != "" {
				f.watch().result = runner.WatchResult{Failed: true, ExitCode: tc.exit}
				f.watch().lines <- []byte(tc.line)
				f.apply()
			} else {
				f.die(tc.exit)
			}
			if f.a.watchRestart.reason != tc.want || (len(f.timers) == 1) != tc.restarts {
				t.Fatal(f.a.watchRestart.reason, f.delays())
			}
			for _, japanese := range []bool{false, true} {
				f.a.Japanese = japanese
				if text := f.a.watchStoppedText(); !strings.Contains(text, f.a.text("watchStop_"+string(tc.want))) {
					t.Fatal(text)
				}
			}
		})
	}
}

func TestRestartNowStartsOneWatchAndKeepsTheReading(t *testing.T) {
	f := newRestartFixture(t)
	f.report()
	view := ui.NewTester(f.a.View, 450, 620)
	if view.HasText(f.a.text("watchRestartNow")) {
		t.Fatal("a healthy watch adds a restart action")
	}
	f.die(1)
	rows := len(f.a.Accounts)
	view = ui.NewTester(f.a.View, 450, 620)
	if rows == 0 || f.a.Accounts[0].Usage == nil || f.a.currentQuotaResponse(f.a.Accounts[0], f.now) {
		t.Fatal("the stopped watch's reading was dropped or stayed current")
	}
	f.a.palette.Open = true
	f.a.restartWatch()
	f.a.restartWatch()
	waitSignal(t, f.started, "no watch signal")
	if !f.timers[0].stopped || len(f.watches) != 2 || !f.a.palette.Open || f.a.collectionState != "starting" {
		t.Fatal(f.timers[0].stopped, len(f.watches), f.a.palette.Open, f.a.collectionState)
	}
	if text := f.a.watchStoppedText(); text != "" {
		t.Fatal("a starting watch is called stopped:", text)
	}
	// The canceled timer's late firing starts nothing.
	f.timers[0].fire <- f.now
	f.report()
	if len(f.watches) != 2 || len(f.a.Accounts) != rows || f.a.collectionState != "collecting" {
		t.Fatal(len(f.watches), f.a.collectionState)
	}
}

func TestAppStoppedWatchDoesNotRestart(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(*App)
		// publishes is how many updates the stop queues.
		publishes int
	}{
		{"close", (*App).Close, 1},
		{"off", func(a *App) { a.SetCollectionEnabled(false) }, 2},
		{"switch", func(a *App) { a.suspendCollection("switchPaused") }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A pending restart and owed reads are canceled.
			f := newRestartFixture(t)
			f.a.switchApplying = true
			f.die(1)
			f.a.switchApplying = false
			tc.stop(f.a)
			if len(f.timers) != 2 || !f.timers[0].stopped || !f.timers[1].stopped || f.a.watchStoppedText() != "" {
				t.Fatal("restart or reads still pending", f.delays())
			}
			// The exit of a watch the app stopped schedules none.
			f = newRestartFixture(t)
			watch := f.watch()
			tc.stop(f.a)
			waitSignal(t, watch.stopped, "watch not stopped")
			for range tc.publishes {
				f.apply()
			}
			if len(f.timers) != 0 || len(f.watches) != 1 {
				t.Fatal(len(f.timers), len(f.watches))
			}
		})
	}
}

func TestStopDuringAnOperationIsNotLost(t *testing.T) {
	f := newRestartFixture(t)
	f.a.live, f.a.overviewPending = false, true // before the first reading
	f.a.switchApplying = true
	f.die(1)
	// The restart and the owed reads wait.
	if f.a.collectionState != "unavailable" || len(f.timers) != 2 || !f.a.overviewPending {
		t.Fatal(f.a.collectionState, f.a.overviewPending, f.delays())
	}
	f.timers[0].fire <- f.now
	f.apply()
	if len(f.watches) != 1 || len(f.timers) != 3 || f.timers[2].delay != watchBusyDelay {
		t.Fatal("restarted during an operation", f.delays())
	}
	f.a.switchApplying = false
	f.fire()
	if len(f.watches) != 2 {
		t.Fatal(len(f.watches))
	}
	// Its report replaces the reads still owed.
	f.report()
	if !f.timers[1].stopped || f.a.watchRestart.cancelReads != nil {
		t.Fatal("owed reads outlive the report")
	}
}

func TestStopDuringAnOperationKeepsTheOwedRead(t *testing.T) {
	f := newRestartFixture(t)
	f.a.watchAccountReadback = true
	f.a.switchApplying = true
	f.die(64)
	// A long operation is checked again soon, not after the restart delays.
	f.timers[0].fire <- f.now
	f.apply()
	if !f.a.watchAccountReadback || len(f.timers) != 2 || f.timers[1].delay != watchBusyDelay {
		t.Fatal(f.a.watchAccountReadback, f.delays())
	}
	f.a.switchApplying = false
	f.timers[1].fire <- f.now
	f.apply()
	if f.a.watchAccountReadback {
		t.Fatal("the read after the account change was not made")
	}
}

func TestReportDuringAnOperationClearsTheStop(t *testing.T) {
	f := newRestartFixture(t)
	for range watchAttentionStops {
		f.die(1)
		f.fire()
	}
	// A baseline is not yet a report, during an operation or not.
	f.send("baseline")
	f.a.switchApplying = true
	f.send("baseline")
	if f.a.watchRestart.reason == "" || !f.a.watchRestart.healthySince.IsZero() {
		t.Fatal("a baseline counted as a report")
	}
	f.report()
	f.a.switchApplying = false
	if f.a.watchRestart.reason != "" || f.a.watchAttention() != "" {
		t.Fatal("still says stopped:", f.a.watchRestart.reason)
	}
}

func TestWatchWarningLeavesWithARecovery(t *testing.T) {
	f := newRestartFixture(t)
	f.watch().result = runner.WatchResult{Failed: true, ExitCode: 4}
	f.watch().lines <- []byte(`{"schema_version":1,"ok":false,"error_code":"lock_busy","message":"x"}`)
	f.apply()
	warning := f.a.text("collectionWarning")
	if !strings.Contains(f.a.collectionStatus(), warning) {
		t.Fatal("no warning:", f.a.collectionStatus())
	}
	f.a.collectionWarning = true // preferences that could not be saved
	f.fire()
	f.report()
	if f.a.watchWarning || !strings.Contains(f.a.collectionStatus(), warning) {
		t.Fatal(f.a.watchWarning, f.a.collectionStatus())
	}
	f.a.collectionWarning = false
	if strings.Contains(f.a.collectionStatus(), warning) {
		t.Fatal("warning kept after recovery:", f.a.collectionStatus())
	}
}

func TestFailedRestartStartCountsAsAStop(t *testing.T) {
	f := newRestartFixture(t)
	f.die(1)
	f.failStart = true
	f.fire()
	f.apply()
	if f.a.watchRestart.reason != watchStopStart || len(f.timers) != 2 || f.timers[1].delay != 30*time.Second {
		t.Fatal(f.a.watchRestart.reason, f.delays())
	}
}

// A timer that fired before "Restart now" leaves its update queued.
func TestQueuedTimerAfterRestartNowStartsNothing(t *testing.T) {
	f := newRestartFixture(t)
	f.die(1)
	f.timers[0].fire <- f.now
	queued := receiveUpdate(t, f.queue)
	f.a.restartWatch()
	waitSignal(t, f.started, "no watch signal")
	f.die(1)
	queued()
	if len(f.watches) != 2 || len(f.timers) != 2 || f.a.watchRestart.cancel == nil {
		t.Fatal(len(f.watches), f.delays())
	}
}

// TestStoppedWatchRenders draws the overview with a stopped watch. With
// KAE_WATCH_RENDER_DIR naming an absolute directory it writes the images there
// for visual review.
func TestStoppedWatchRenders(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			f := newRestartFixture(t)
			f.a.Japanese = japanese
			f.a.Accounts = demo(testNow)
			for i := range f.a.Accounts {
				f.a.Accounts[i].QuotaState = "sampled" // rows the stopped watch supplied
			}
			f.die(1)
			tt := ui.NewTesterWith(f.a.View, 450, 620, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
			name := "watch-stopped-en"
			if japanese {
				name = "watch-stopped-ja"
				tt.SetLocale("ja")
			}
			if dark {
				name += "-dark"
			}
			if !tt.HasText(f.a.watchStoppedText()) {
				t.Fatal(tt.Texts())
			}
			writeTestPNG(t, os.Getenv("KAE_WATCH_RENDER_DIR"), name, tt.Image())
		}
	}
}
