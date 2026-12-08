//go:build darwin

package runner

import (
	json "encoding/json/v2"
	"errors"
	"io"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

const (
	claudeRefreshLockDir   = ".oauth_refresh.lock"
	claudeRefreshLockOwner = ".oauth_refresh.lock.owner"
	claudeRefreshOwnerMax  = 4096
	claudeRefreshZombie    = 5 // XNU SZOMB
)

// Running reports that the captured child is still running as itself. A
// zombie or a reused PID is not running.
func (s ClaudeRefreshSelf) Running() bool {
	child, exited, ok := readOwnedClaudeRefreshChild(s.PID)
	return ok && !exited && child == s
}

// Exited reports a confirmed exit while this process still owns the unreaped
// child. A failed or inconclusive observation does not confirm an exit.
func (s ClaudeRefreshSelf) Exited() bool {
	child, exited, ok := readOwnedClaudeRefreshChild(s.PID)
	return ok && exited && child == s
}

// CaptureClaudeRefreshSelf records the owned group leader, including a client
// that exited during startup and has not yet been reaped by the runner.
func CaptureClaudeRefreshSelf(pid int) (ClaudeRefreshSelf, bool) {
	child, _, ok := readOwnedClaudeRefreshChild(pid)
	return child, ok
}

// ClaudeRefreshGroupMayBeRunning is conservative when Darwin cannot list an
// owned process group. A zombie does not keep renewing or writing its store.
func ClaudeRefreshGroupMayBeRunning(group int) bool {
	if group <= 1 {
		return false
	}
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	if err != nil {
		return true
	}
	for _, proc := range processes {
		if proc.Proc.P_pid > 1 && proc.Proc.P_stat != claudeRefreshZombie {
			return true
		}
	}
	return false
}

// Until an owned child is reaped, its PID and group ID cannot be reused.
func readOwnedClaudeRefreshChild(pid int) (ClaudeRefreshSelf, bool, bool) {
	if pid <= 1 {
		return ClaudeRefreshSelf{}, false, false
	}
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(proc.Proc.P_pid) != pid || int(proc.Eproc.Pgid) != pid ||
		int(proc.Eproc.Ppid) != os.Getpid() || int(proc.Eproc.Ucred.Uid) != os.Geteuid() || proc.Proc.P_starttime.Sec <= 0 {
		return ClaudeRefreshSelf{}, false, false
	}
	start := proc.Proc.P_starttime
	birth := codexProcessBirth{Seconds: uint64(start.Sec), Fraction: uint64(start.Usec)}
	return ClaudeRefreshSelf{PID: pid, Birth: birth, Group: pid}, proc.Proc.P_stat == claudeRefreshZombie, true
}

type claudeRefreshOwnerRecord struct {
	PID                   *int     `json:"pid"`
	PIDDomain             *string  `json:"pidDomain"`
	PIDSpace              *string  `json:"pidSpace"`
	LockBirthtimeMs       *float64 `json:"lockBirthtimeMs"`
	LegacyLockBirthtimeMs *float64 `json:"legacyLockBirthtimeMs"`
	ParentPID             *int     `json:"parentPid"`
}

func birthMs(b codexProcessBirth) float64 { return float64(b.Seconds)*1000 + float64(b.Fraction)/1000 }

func sameDirInstance(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Btim == b.Btim
}

func sameOwnerFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// ClassifyClaudeRefreshLock reports who holds the refresh lock of store.
// store must be the exact CLAUDE_SECURESTORAGE_CONFIG_DIR the child uses.
func ClassifyClaudeRefreshLock(store string, self ClaudeRefreshSelf) (ClaudeRefreshLockOwner, string) {
	dir, err := unix.Open(store, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ClaudeRefreshLockUnknown, "store unreadable"
	}
	defer unix.Close(dir)
	var root, lock, owner unix.Stat_t
	if unix.Fstat(dir, &root) != nil || int(root.Uid) != os.Geteuid() || root.Mode&0o022 != 0 {
		return ClaudeRefreshLockUnknown, "store is not a private directory"
	}
	if err := unix.Fstatat(dir, claudeRefreshLockDir, &lock, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return ClaudeRefreshLockUnknown, "no lock"
		}
		return ClaudeRefreshLockUnknown, "lock unreadable"
	}
	if lock.Mode&unix.S_IFMT != unix.S_IFDIR || int(lock.Uid) != os.Geteuid() || lock.Mode&0o022 != 0 {
		return ClaudeRefreshLockUnknown, "lock is not a private directory"
	}
	fd, err := unix.Openat(dir, claudeRefreshLockOwner, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ClaudeRefreshLockUnknown, "owner record unavailable"
	}
	file := os.NewFile(uintptr(fd), claudeRefreshLockOwner)
	defer file.Close()
	if unix.Fstat(fd, &owner) != nil || owner.Mode&unix.S_IFMT != unix.S_IFREG || int(owner.Uid) != os.Geteuid() ||
		owner.Mode&0o022 != 0 || owner.Nlink != 1 || owner.Size <= 0 || owner.Size > claudeRefreshOwnerMax {
		return ClaudeRefreshLockUnknown, "owner record is not a private regular file"
	}
	raw, err := io.ReadAll(io.LimitReader(file, claudeRefreshOwnerMax+1))
	if err != nil || int64(len(raw)) != owner.Size {
		return ClaudeRefreshLockUnknown, "owner record changed while reading"
	}
	var record claudeRefreshOwnerRecord
	if json.Unmarshal(raw, &record, json.RejectUnknownMembers(true)) != nil ||
		record.PID == nil || record.PIDDomain == nil || record.PIDSpace == nil ||
		record.LockBirthtimeMs == nil || record.LegacyLockBirthtimeMs == nil || record.ParentPID == nil {
		return ClaudeRefreshLockUnknown, "owner record has an unrecognised shape"
	}
	host, err := os.Hostname()
	lockBirth := float64(lock.Btim.Sec)*1000 + float64(lock.Btim.Nsec)/1e6
	switch {
	case *record.PID <= 1 || *record.ParentPID < 0 || *record.PIDDomain != "darwin":
		return ClaudeRefreshLockUnknown, "owner record names no local process"
	case err != nil || *record.PIDSpace != host:
		return ClaudeRefreshLockUnknown, "owner record is from another host or the host is unknown"
	case math.Abs(*record.LockBirthtimeMs-lockBirth) >= 1:
		return ClaudeRefreshLockUnknown, "owner record does not describe this lock directory"
	}
	pid := *record.PID
	holder, holderErr := readCodexProcessIdentity(pid)
	group, groupErr := unix.Getpgid(pid)
	// The SDK child that exited before a member of its group finished a
	// renewal: while this process has not reaped it, that group is still the
	// child's. A member whose recorded parent was the child is then reparented
	// to launchd.
	leaderExited := self.Group > 1 && self.PID == self.Group && self.Exited()
	reparented := leaderExited && *record.ParentPID == self.PID && holder.Parent == 1
	if holderErr != nil || groupErr != nil || holder.Parent != *record.ParentPID && !reparented {
		return ClaudeRefreshLockUnknown, "holder or its process group could not be confirmed"
	}
	verdict, reason := ClaudeRefreshLockUnknown, ""
	if self.PID > 1 && pid == self.PID {
		if holder.Birth == self.Birth && group == self.Group {
			verdict, reason = ClaudeRefreshLockSelf, "held by the SDK child"
		} else {
			reason = "the SDK child PID no longer names the child"
		}
	} else if self.Group > 1 && group == self.Group {
		leader, leaderErr := readCodexProcessIdentity(self.PID)
		leaderGroup, leaderGroupErr := unix.Getpgid(self.PID)
		leaderLive := leaderErr == nil && leaderGroupErr == nil && leader.Birth == self.Birth && leaderGroup == self.Group
		if (leaderLive || leaderExited) && birthMs(holder.Birth) >= birthMs(self.Birth) {
			verdict, reason = ClaudeRefreshLockSelf, "held by a process in the SDK child's group"
		} else {
			reason = "the SDK child's group could not be confirmed"
		}
	} else if birthMs(holder.Birth)+1 >= lockBirth {
		reason = "holder start does not predate the lock at its reported precision"
	} else {
		verdict, reason = ClaudeRefreshLockOther, "held by another live process"
	}
	// The lock and its record must be the same instances after the process checks.
	var rootAfter, lockAfter, ownerAfter unix.Stat_t
	holderAfter, holderAfterErr := readCodexProcessIdentity(pid)
	groupAfter, groupAfterErr := unix.Getpgid(pid)
	if holderAfterErr != nil || groupAfterErr != nil || holderAfter != holder || groupAfter != group ||
		unix.Lstat(store, &rootAfter) != nil || !sameDirInstance(root, rootAfter) {
		return ClaudeRefreshLockUnknown, "store or holder replaced during the check"
	}
	if unix.Fstatat(dir, claudeRefreshLockDir, &lockAfter, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameDirInstance(lock, lockAfter) ||
		unix.Fstatat(dir, claudeRefreshLockOwner, &ownerAfter, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameOwnerFile(owner, ownerAfter) {
		return ClaudeRefreshLockUnknown, "lock replaced or released during the check"
	}
	return verdict, reason
}
