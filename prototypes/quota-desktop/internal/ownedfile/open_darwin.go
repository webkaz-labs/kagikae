// Package ownedfile opens local session sources using Darwin's strict path checks.
package ownedfile

import (
	"os"
	"syscall"
)

// O_NOFOLLOW_ANY from Darwin's sys/fcntl.h rejects symlinks in every path component.
const nofollowAny = 0x20000000

// Stamp identifies an owned file or directory and records its size and change times.
type Stamp struct {
	device            int32
	inode             uint64
	Size              int64
	modified, changed syscall.Timespec
}

// SameFile compares file identity independently of size and change times.
func (s Stamp) SameFile(other Stamp) bool {
	return s.device == other.device && s.inode == other.inode
}

// StampOf returns a stamp only for the current user. Open also checks the file type.
func StampOf(info os.FileInfo) (Stamp, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return Stamp{}, false
	}
	return Stamp{stat.Dev, stat.Ino, stat.Size, stat.Mtimespec, stat.Ctimespec}, true
}

// Open opens an owned regular file or directory for read-only inspection.
func Open(path string, directory bool) (*os.File, Stamp, bool) {
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_CLOEXEC | nofollowAny
	if directory {
		flags |= syscall.O_DIRECTORY
	}
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return nil, Stamp{}, false
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, Stamp{}, false
	}
	stamp, valid := StampOf(info)
	if !valid || directory && !info.IsDir() || !directory && !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, Stamp{}, false
	}
	return file, stamp, true
}
