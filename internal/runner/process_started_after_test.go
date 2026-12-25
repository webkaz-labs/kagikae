package runner

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestProcessStartedAfter(t *testing.T) {
	self, now := os.Getpid(), time.Now()
	if ProcessStartedAfter(self, now.Add(time.Minute)) {
		t.Error("this process counts as started in the future")
	}
	if got, want := ProcessStartedAfter(self, now.Add(-24*time.Hour)), runtime.GOOS == "darwin"; got != want {
		t.Errorf("started after yesterday = %v, want %v", got, want)
	}
	// No process has this ID, so nothing started.
	if ProcessStartedAfter(1<<30, now.Add(-24*time.Hour)) {
		t.Error("an unused process ID counts as started")
	}
	if os.Geteuid() != 0 && !ProcessStartedAfter(1, now) {
		t.Error("the process of another user counts as this user's")
	}
}
