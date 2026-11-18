package apphide

import (
	"context"
	"errors"
	"testing"
)

func TestHideSynchronouslyCancelsDrainsAndDetaches(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { <-ctx.Done(); close(done) }()
	var emit, off func()
	closed, detached := false, 0
	invocations := 0
	var err error
	off, err = observeWith(func(fn func()) (func(), error) {
		emit = fn
		return func() { detached++ }, nil
	}, func() {
		invocations++
		cancel()
		<-done
		closed = true
		off()
	})
	if err != nil {
		t.Fatal(err)
	}
	emit()
	if !closed || detached != 1 {
		t.Fatalf("closed=%v detached=%d", closed, detached)
	}
	off()
	emit()
	if detached != 1 || invocations != 1 {
		t.Fatalf("after repeated detach and emit: detached=%d invocations=%d", detached, invocations)
	}
}

func TestObserverFailureIsReturnedBeforeOwnerStarts(t *testing.T) {
	want := errors.New("synthetic unavailable")
	called := false
	off, err := observeWith(func(func()) (func(), error) { return nil, want }, func() { called = true })
	if !errors.Is(err, want) || off != nil || called {
		t.Fatalf("off nil=%v err=%v called=%v", off == nil, err, called)
	}
}
