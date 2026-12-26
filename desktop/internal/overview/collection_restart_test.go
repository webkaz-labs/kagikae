package overview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
}

func newRestartFixture(t *testing.T) *restartFixture {
	t.Helper()
	f := &restartFixture{t: t, a: testApp(), queue: make(chan func(), 8), started: make(chan struct{}, 16), now: testNow}
	f.a.Now = func() time.Time { return f.now }
	f.a.Publish = func(fn func()) { f.queue <- fn }
	f.a.watchRestartTimer = func(d time.Duration) (<-chan time.Time, func()) {
		timer := &restartTimer{delay: d, fire: make(chan time.Time, 1)}
		f.timers = append(f.timers, timer)
		return timer.fire, func() { timer.stopped = true }
	}
	collector, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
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
	awaitSignal(t, f.started)
	return f
}

func awaitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatal("no signal")
	}
}

func (f *restartFixture) watch() *fakeWatch { return f.watches[len(f.watches)-1] }
func (f *restartFixture) apply()            { receiveUpdate(f.t, f.queue)() }

func (f *restartFixture) report() {
	f.t.Helper()
	snapshot, err := decodeQuota(quotaFixture(f.t))
	if err != nil {
		f.t.Fatal(err)
	}
	snapshot.Phase = "complete"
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
	awaitSignal(f.t, f.started)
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
				view := ui.NewTester(f.a.View, 450, 620)
				if text := f.a.watchStoppedText(); text == "" || !view.HasText(text) || !view.HasText(f.a.text("watchRestartNow")) {
					t.Fatal(text, view.Texts())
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
	awaitSignal(t, f.started)
	if !f.timers[0].stopped || len(f.watches) != 2 || !f.a.palette.Open || f.a.collectionState != "starting" {
		t.Fatal(f.timers[0].stopped, len(f.watches), f.a.palette.Open, f.a.collectionState)
	}
	// The canceled timer's late firing starts nothing.
	f.timers[0].fire <- f.now
	f.report()
	if len(f.watches) != 2 || len(f.a.Accounts) != rows || f.a.collectionState != "collecting" {
		t.Fatal(len(f.watches), f.a.collectionState)
	}
}

func TestAppStoppedWatchDoesNotRestart(t *testing.T) {
	for name, stop := range map[string]func(*App){
		"close":  func(a *App) { a.Close() },
		"off":    func(a *App) { a.SetCollectionEnabled(false) },
		"switch": func(a *App) { a.suspendCollection("switchPaused") },
	} {
		t.Run(name, func(t *testing.T) {
			// A pending restart is canceled.
			f := newRestartFixture(t)
			f.die(1)
			stop(f.a)
			if !f.timers[0].stopped || f.a.watchRestart.cancel != nil || f.a.watchStoppedText() != "" {
				t.Fatal("restart still pending")
			}
			// The exit of a watch the app stopped schedules none.
			f = newRestartFixture(t)
			watch := f.watch()
			stop(f.a)
			awaitSignal(t, watch.stopped)
			if name != "close" {
				f.apply()
			}
			if name == "off" {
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
	f.a.switchApplying = true
	f.die(1)
	if f.a.collectionState != "unavailable" || len(f.timers) != 1 {
		t.Fatal(f.a.collectionState, f.delays())
	}
	f.timers[0].fire <- f.now
	f.apply()
	if len(f.watches) != 1 || len(f.timers) != 2 || f.timers[1].delay != 5*time.Second {
		t.Fatal("restarted during an operation", f.delays())
	}
	f.a.switchApplying = false
	f.fire()
	if len(f.watches) != 2 {
		t.Fatal(len(f.watches))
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
