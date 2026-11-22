// Package terminalreturn checks the local process binding for a terminal return.
// The caller must separately bind the exact conversation and verify the receiver.
package terminalreturn

import (
	"math"
	"os"
	"strings"
	"time"
)

// Snapshot is an observation of a same-user process in its controlling PTY's foreground group.
type Snapshot struct {
	pid    int
	start  time.Time
	device uint32
	group  uint32
}

type processInfo struct {
	uid, device, group, foregroundGroup uint32
	startSeconds, startMicroseconds     uint64
}

// Observe reads the kernel binding for the given local PID.
// Process observations are available on macOS with cgo. Other builds report the binding as unavailable.
func Observe(pid int) (Snapshot, bool) {
	if pid <= 0 || pid > math.MaxInt32 {
		return Snapshot{}, false
	}
	info, ok := readProcess(pid)
	if !ok {
		return Snapshot{}, false
	}
	return info.snapshot(pid, uint32(os.Getuid()))
}

func (p processInfo) snapshot(pid int, uid uint32) (Snapshot, bool) {
	if p.uid != uid || p.startSeconds == 0 || p.startSeconds > math.MaxInt64 ||
		p.startMicroseconds >= 1_000_000 || p.device == 0 || p.device == math.MaxUint32 ||
		p.group == 0 || p.group > math.MaxInt32 || p.group != p.foregroundGroup {
		return Snapshot{}, false
	}
	return Snapshot{
		pid: pid, start: time.Unix(int64(p.startSeconds), int64(p.startMicroseconds)*1_000).UTC(),
		device: p.device, group: p.group,
	}, true
}

// StartTime returns the kernel process start time for comparison with the session source.
func (s Snapshot) StartTime() time.Time { return s.start }

// Recheck verifies a fresh exact PTY path supplied by the receiver and re-reads the process binding.
func (s Snapshot) Recheck(tty string) bool {
	return s.recheck(tty, terminalDevice, Observe)
}

func (s Snapshot) recheck(tty string, deviceAt func(string) (uint32, bool), observe func(int) (Snapshot, bool)) bool {
	if s.pid == 0 || !ptyPath(tty) {
		return false
	}
	device, ok := deviceAt(tty)
	if !ok || device != s.device {
		return false
	}
	current, ok := observe(s.pid)
	return ok && current == s
}

func ptyPath(path string) bool {
	name, ok := strings.CutPrefix(path, "/dev/ttys")
	if !ok || len(name) != 3 {
		return false
	}
	for i := range len(name) {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}
