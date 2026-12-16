package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
)

// readCodexProcessFiles reads the links of /proc/<pid>/cwd and /proc/<pid>/fd.
func readCodexProcessFiles(ctx context.Context, pids []int) (map[int]codexOpenPaths, bool) {
	files := map[int]codexOpenPaths{}
	for _, pid := range pids {
		root := filepath.Join("/proc", strconv.Itoa(pid))
		descriptors, err := os.ReadDir(filepath.Join(root, "fd"))
		if err != nil {
			continue
		}
		var open codexOpenPaths
		open.cwd, _ = os.Readlink(filepath.Join(root, "cwd"))
		for _, fd := range descriptors {
			if ctx.Err() != nil {
				return nil, false
			}
			if path, err := os.Readlink(filepath.Join(root, "fd", fd.Name())); err == nil {
				open.paths = append(open.paths, path)
			}
		}
		files[pid] = open
	}
	return files, true
}
