package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	codexProcEntryLimit = 32768
	codexProcArgvLimit  = 256 << 10
)

func probeCodexProcSocketUnused(ctx context.Context, proc, socket, home string, uid int) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	root, err := os.Open(proc)
	if err != nil {
		return false
	}
	defer root.Close()
	fd := int(root.Fd())
	var homeInfo unix.Stat_t
	if ctx.Err() != nil || unix.Stat(home, &homeInfo) != nil || !codexProcVisible(fd) {
		return false
	}
	for remaining := codexProcEntryLimit; remaining > 0 && ctx.Err() == nil; {
		entries, err := root.ReadDir(min(128, remaining))
		for _, entry := range entries {
			if ctx.Err() != nil {
				return false
			}
			if _, err := strconv.ParseUint(entry.Name(), 10, 32); err != nil {
				continue
			}
			if !codexProcPIDUnused(fd, entry.Name(), socket, homeInfo, uid) {
				var current unix.Stat_t
				if !errors.Is(unix.Fstatat(fd, entry.Name(), &current, unix.AT_SYMLINK_NOFOLLOW), fs.ErrNotExist) {
					return false
				}
			}
		}
		if err != nil || len(entries) == 0 {
			return errors.Is(err, io.EOF) && ctx.Err() == nil
		}
		remaining -= len(entries)
	}
	return false
}

// A hidden PID never appears in ReadDir, so unreadable mounts cannot prove absence.
func codexProcVisible(fd int) bool {
	mounts, err := readCodexProcFile(fd, "self/mounts", 1<<20)
	if err != nil {
		return false
	}
	found := false
	for line := range bytes.Lines(mounts) {
		fields := strings.Fields(string(line))
		if len(fields) != 6 {
			return false
		}
		if fields[1] != "/proc" {
			continue
		}
		if fields[2] != "proc" || found {
			return false
		}
		found = true
		for option := range strings.SplitSeq(fields[3], ",") {
			if value, ok := strings.CutPrefix(option, "hidepid="); ok && value != "0" && value != "off" {
				return false
			}
		}
	}
	return found
}

func codexProcPIDUnused(rootFD int, pid, socket string, home unix.Stat_t, uid int) bool {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(rootFD, pid, flags, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	status, err := readCodexProcFile(fd, "status", 64<<10)
	if err != nil {
		return false
	}
	// Nondumpable processes can have root-owned proc entries even when their
	// effective UID matches ours. Read the UID from status before argv or cwd.
	var owner, state, threads string
	for line := range bytes.Lines(status) {
		switch key, value, _ := strings.Cut(string(line), ":"); key {
		case "Uid":
			ids := strings.Fields(value)
			if len(ids) != 4 {
				return false
			}
			owner = ids[1]
		case "State":
			state = strings.TrimSpace(value)
		case "Threads":
			threads = strings.TrimSpace(value)
		}
	}
	euid, err := strconv.Atoi(owner)
	if err != nil || euid < 0 {
		return false
	}
	if euid != uid || (threads == "1" && (strings.HasPrefix(state, "Z ") || strings.HasPrefix(state, "X "))) {
		return true
	}
	var cwd unix.Stat_t
	if unix.Fstatat(fd, "cwd", &cwd, 0) != nil || (cwd.Dev == home.Dev && cwd.Ino == home.Ino) {
		return false
	}
	argv, err := readCodexProcFile(fd, "cmdline", codexProcArgvLimit)
	if err != nil || len(argv) == 0 || argv[len(argv)-1] != 0 {
		return false
	}
	endpoint := "unix://" + socket
	for arg := range bytes.SplitSeq(argv, []byte{0}) {
		if string(arg) == socket || string(arg) == endpoint {
			return false
		}
	}
	return true
}

func readCodexProcFile(dir int, name string, limit int64) ([]byte, error) {
	const flags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Openat(dir, name, flags, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, fs.ErrInvalid
	}
	return data, err
}
