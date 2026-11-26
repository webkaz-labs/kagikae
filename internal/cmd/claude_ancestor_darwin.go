package cmd

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

func claudeAncestorStartedAt(ctx context.Context, parent int) claudeLaunchTime {
	for depth := 0; depth < 4 && parent > 1 && ctx.Err() == nil; depth++ {
		proc, err := unix.SysctlKinfoProc("kern.proc.pid", parent)
		if err != nil || int(proc.Proc.P_pid) != parent {
			break
		}
		if unix.ByteSliceToString(proc.Proc.P_comm[:]) == "claude" {
			start := time.Unix(proc.Proc.P_starttime.Unix())
			return claudeLaunchTime{earliest: start, latest: start.Add(time.Microsecond)}
		}
		parent = int(proc.Eproc.Ppid)
	}
	return claudeLaunchTime{}
}

func claudeSelectionClock(now time.Time) (time.Time, string) {
	return now.UTC(), ""
}
