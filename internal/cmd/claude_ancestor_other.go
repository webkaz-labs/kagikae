//go:build !darwin && !linux

package cmd

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

func claudeAncestorStartedAt(ctx context.Context, parent int) claudeLaunchTime {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	for depth := 0; depth < 4 && parent > 1; depth++ {
		out, exit := runner.QueryBounded(ctx, "/usr/bin/env", "LC_ALL=C", "TZ=UTC0", "/bin/ps", "-p", strconv.Itoa(parent), "-o", "ppid=", "-o", "lstart=", "-o", "comm=")
		fields := strings.Fields(out)
		if exit != 0 || len(fields) < 7 {
			break
		}
		if filepath.Base(strings.Join(fields[6:], " ")) == "claude" {
			start, _ := time.Parse("Mon Jan 2 15:04:05 2006", strings.Join(fields[1:6], " "))
			if start.IsZero() {
				return claudeLaunchTime{}
			}
			return claudeLaunchTime{earliest: start, latest: start.Add(time.Second)}
		}
		parent, _ = strconv.Atoi(fields[0])
	}
	return claudeLaunchTime{}
}

func claudeSelectionClock(now time.Time) (time.Time, string) {
	return now.UTC(), ""
}
