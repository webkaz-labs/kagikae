package cmd

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// readProcessList reads /proc/<pid>/stat of the current user's processes, and
// the Uid of /proc/<pid>/status where the directory's owner does not tell it.
func readProcessList() ([]processEntry, bool) {
	dirs, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	var entries []processEntry
	for _, dir := range dirs {
		pid, err := strconv.Atoi(dir.Name())
		if err != nil {
			continue
		}
		path := filepath.Join("/proc", dir.Name())
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(owner.Uid) != os.Geteuid() && (owner.Uid != 0 || !statusIsOwn(path)) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(path, "stat"))
		if err != nil {
			continue
		}
		// state, parent, process group, session, terminal.
		name, fields, ok := splitProcStat(string(data))
		if !ok || len(fields) < 5 || fields[0] == "Z" || fields[0] == "X" {
			continue
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		if len(entries) == processLimit {
			return nil, false
		}
		entries = append(entries, processEntry{PID: pid, Parent: parent, Name: name, Terminal: fields[4] != "0"})
	}
	return entries, true
}

// statusIsOwn reports whether the process at path runs as the current user. Root
// owns the /proc directory of a process that may not be dumped, whoever runs it;
// its open files stay unreadable, so a codex like that counts as unknown.
func statusIsOwn(path string) bool {
	data, err := os.ReadFile(filepath.Join(path, "status"))
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		// Uid: real, effective, saved, filesystem.
		if ids, ok := strings.CutPrefix(line, "Uid:"); ok {
			fields := strings.Fields(ids)
			return len(fields) >= 2 && fields[1] == strconv.Itoa(os.Geteuid())
		}
	}
	return false
}

// splitProcStat is a stat line's process name and the fields after it.
func splitProcStat(stat string) (name string, fields []string, ok bool) {
	open, close := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || close <= open {
		return "", nil, false
	}
	return stat[open+1 : close], strings.Fields(stat[close+1:]), true
}
