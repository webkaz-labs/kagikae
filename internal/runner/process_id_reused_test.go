package runner

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestProcessIDReused(t *testing.T) {
	self, now := os.Getpid(), time.Now()
	yesterday := now.Add(-24 * time.Hour)
	for _, tc := range []struct {
		name string
		pid  int
		at   time.Time
		want bool
	}{
		{"this process, recorded after its start", self, now.Add(time.Minute), false},
		{"this process, recorded before its start", self, yesterday, runtime.GOOS == "darwin"},
		{"no process", 1 << 30, yesterday, false},
	} {
		if got := ProcessIDReused(tc.pid, tc.at); got != tc.want {
			t.Errorf("%s: reused = %v, want %v", tc.name, got, tc.want)
		}
	}
	if os.Geteuid() != 0 && ProcessIDReused(1, time.Unix(0, 0)) {
		t.Error("a process of another user, whose start kae does not read, counts as a later one")
	}
}
