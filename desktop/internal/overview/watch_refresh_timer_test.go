package overview

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// 20 秒の期限は注入した timer で駆動する。実時間には依存しない。
type watchDeadlineFixture struct {
	a       *App
	queue   chan func()
	fire    chan time.Time
	asked   chan time.Duration
	stopped chan struct{}
}

func newWatchDeadlineFixture(t *testing.T) *watchDeadlineFixture {
	t.Helper()
	f := &watchDeadlineFixture{
		a:       testApp(),
		queue:   make(chan func(), 4),
		fire:    make(chan time.Time, 1),
		asked:   make(chan time.Duration, 4),
		stopped: make(chan struct{}, 4),
	}
	f.a.Publish = func(fn func()) { f.queue <- fn }
	f.a.watchRefreshTimer = func(d time.Duration) (<-chan time.Time, func()) {
		f.asked <- d
		return f.fire, func() { f.stopped <- struct{}{} }
	}
	watch := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
	collector, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
		return watch, nil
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
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Phase = "complete"
	f.a.StartOverview()
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	watch.lines <- raw
	receiveUpdate(t, f.queue)()
	if !f.a.watchOwnsRefresh() {
		t.Fatal("fixture did not reach a refreshable watch")
	}
	return f
}

func TestWatchRefreshDeadlineFailsPendingRefresh(t *testing.T) {
	f := newWatchDeadlineFixture(t)
	if !f.a.requestWatchRefresh() {
		t.Fatal("refresh was refused")
	}
	if got := <-f.asked; got != watchRefreshDeadline {
		t.Fatal(got)
	}
	f.fire <- time.Time{}
	receiveUpdate(t, f.queue)()
	if f.a.loading || f.a.watchRefreshPending || !f.a.failed {
		t.Fatal("the deadline did not fail the pending refresh")
	}
	select {
	case <-f.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the deadline timer was not stopped after firing")
	}
}

func TestWatchRefreshWithoutPublisherArmsNoTimer(t *testing.T) {
	f := newWatchDeadlineFixture(t)
	f.a.Publish = nil
	f.fire <- time.Time{}
	if !f.a.requestWatchRefresh() {
		t.Fatal("refresh was refused")
	}
	select {
	case <-f.asked:
		t.Fatal("a timer was armed without a publisher")
	default:
	}
}
