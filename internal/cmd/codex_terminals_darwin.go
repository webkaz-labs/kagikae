package cmd

import (
	"context"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// readCodexProcessFiles asks lsof for the working directory and the open file
// paths of pids. lsof prints no argument and no environment.
func readCodexProcessFiles(ctx context.Context, pids []int) (map[int]codexOpenPaths, bool) {
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	out, exit := runner.QueryBounded(ctx, runner.SystemDir, "/usr/sbin/lsof", "-nP", "-w", "-a", "-p", strings.Join(list, ","), "-d", "^txt,^mem", "-F", "fn")
	if exit != 0 {
		return nil, false
	}
	return parseLsofFields(out), true
}
