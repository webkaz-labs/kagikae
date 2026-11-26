package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

func claudeAncestorStartedAt(ctx context.Context, parent int) claudeLaunchTime {
	for depth := 0; depth < 4 && parent > 1 && ctx.Err() == nil; depth++ {
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(parent), "stat"))
		if err != nil {
			break
		}
		name, next, ticks, ok := parseClaudeProcStat(string(data))
		if !ok {
			break
		}
		if name == "claude" {
			return linuxProcessStart(ctx, ticks)
		}
		parent = next
	}
	return claudeLaunchTime{}
}

func parseClaudeProcStat(stat string) (name string, parent int, ticks int64, ok bool) {
	open, close := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || close <= open {
		return "", 0, 0, false
	}
	fields := strings.Fields(stat[close+1:])
	if len(fields) <= 19 {
		return "", 0, 0, false
	}
	parent, parentErr := strconv.Atoi(fields[1])
	ticks, tickErr := strconv.ParseInt(fields[19], 10, 64)
	return stat[open+1 : close], parent, ticks, parentErr == nil && tickErr == nil && ticks > 0
}

func linuxProcessStart(ctx context.Context, ticks int64) claudeLaunchTime {
	child, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	output, exit := runner.QueryBounded(child, "/usr/bin/getconf", "CLK_TCK")
	hz, err := strconv.ParseInt(strings.TrimSpace(output), 10, 64)
	if exit != 0 || err != nil || hz <= 0 || hz > int64(time.Second) {
		return claudeLaunchTime{}
	}
	var sinceBoot unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &sinceBoot); err != nil || ticks/hz > sinceBoot.Sec {
		return claudeLaunchTime{}
	}
	start := time.Duration(ticks/hz)*time.Second + time.Duration(ticks%hz)*time.Second/time.Duration(hz)
	first := time.Unix(0, int64(start)).UTC()
	return claudeLaunchTime{earliest: first, latest: first.Add(time.Second / time.Duration(hz))}
}

func claudeSelectionClock(_ time.Time) (time.Time, string) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return time.Time{}, ""
	}
	var elapsed unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &elapsed); err != nil {
		return time.Time{}, ""
	}
	return time.Unix(0, elapsed.Nano()).UTC(), strings.TrimSpace(string(data))
}
