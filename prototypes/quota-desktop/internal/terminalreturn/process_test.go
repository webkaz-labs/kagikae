package terminalreturn

import (
	"math"
	"testing"
	"time"
)

func TestProcessSnapshot(t *testing.T) {
	valid := processInfo{
		uid: 501, device: 0x10000000, group: 42, foregroundGroup: 42,
		startSeconds: 1234, startMicroseconds: 5678,
	}
	snapshot, ok := valid.snapshot(123, 501)
	if !ok || !snapshot.StartTime().Equal(time.Unix(1234, 5_678_000)) {
		t.Fatalf("snapshot = %+v, accepted = %t", snapshot, ok)
	}
	for _, tt := range []struct {
		name   string
		change func(*processInfo)
	}{
		{"wrong owner", func(p *processInfo) { p.uid++ }},
		{"missing start", func(p *processInfo) { p.startSeconds = 0 }},
		{"invalid microseconds", func(p *processInfo) { p.startMicroseconds = 1_000_000 }},
		{"no controlling device", func(p *processInfo) { p.device = math.MaxUint32 }},
		{"no foreground group", func(p *processInfo) { p.group, p.foregroundGroup = 0, 0 }},
		{"background process", func(p *processInfo) { p.foregroundGroup++ }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := valid
			tt.change(&info)
			if _, ok := info.snapshot(123, 501); ok {
				t.Fatal("accepted invalid process binding")
			}
		})
	}
}

func TestRecheck(t *testing.T) {
	const pid = 123
	const tty = "/dev/ttys002"
	const device = 0x10000002
	original := Snapshot{pid: pid, start: time.Unix(1234, 5_678_000).UTC(), device: device, group: 42}
	for _, tt := range []struct {
		name    string
		path    string
		device  uint32
		found   bool
		process Snapshot
		read    bool
		want    bool
	}{
		{"same binding", tty, device, true, original, true, true},
		{"wrong device", tty, device + 1, true, original, true, false},
		{"unavailable tty", tty, 0, false, original, true, false},
		{"exited process", tty, device, true, Snapshot{}, false, false},
		{"reused PID", tty, device, true, Snapshot{pid: pid, start: original.start.Add(time.Microsecond), device: device, group: 42}, true, false},
		{"changed process group", tty, device, true, Snapshot{pid: pid, start: original.start, device: device, group: 43}, true, false},
		{"changed controlling device", tty, device, true, Snapshot{pid: pid, start: original.start, device: device + 1, group: 42}, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := original.recheck(tt.path, func(path string) (uint32, bool) {
				if path != tty {
					t.Fatalf("checked tty %q, want %q", path, tty)
				}
				return tt.device, tt.found
			}, func(knownPID int) (Snapshot, bool) {
				if knownPID != pid {
					t.Fatalf("checked PID %d, want %d", knownPID, pid)
				}
				return tt.process, tt.read
			})
			if got != tt.want {
				t.Fatalf("recheck = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestInvalidTargetDeclinesBeforeLookup(t *testing.T) {
	snapshot := Snapshot{pid: 123}
	for _, path := range []string{
		"", "ttys000", "/dev/tty", "/dev/ttys0", "/dev/ttys", "/dev/ttys000x",
		"/dev/ttys000/extra", "/dev/./ttys000", "/dev/ttys../ttys000",
		"/dev/ttys000\x00", "/dev/ttys0000", "/private/dev/ttys000",
	} {
		if snapshot.recheck(path, nil, nil) {
			t.Errorf("accepted target %q", path)
		}
	}
	if (Snapshot{}).Recheck("/dev/ttys000") {
		t.Fatal("accepted empty snapshot")
	}
	for _, pid := range []int{-1, 0} {
		if _, ok := Observe(pid); ok {
			t.Errorf("accepted PID %d", pid)
		}
	}
}
