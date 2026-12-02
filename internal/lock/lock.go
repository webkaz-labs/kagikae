//go:build !windows

// Package lock provides non-blocking advisory file locks. A busy lock fails
// fast instead of queueing so a waiting mutation cannot interleave with the
// operation holding it.
package lock

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// ErrBusy is returned when another process holds the lock.
var ErrBusy = l10n.Errorf("lock busy")

// Lock is a held advisory lock.
type Lock struct {
	file *os.File
}

// GuardFile is the held file to pass to a lock guard as an inherited
// descriptor. The caller must keep the Lock until it replaces its process.
func (l *Lock) GuardFile() *os.File { return l.file }

// Close drops this descriptor without unlocking copies inherited by a child.
// When no copy remains, the kernel releases the lock.
func (l *Lock) Close() {
	if l != nil && l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

// Downgrade changes an exclusive lock to a shared lock. If a competing
// writer takes the lock during conversion, the caller must abort its work.
func (l *Lock) Downgrade() error {
	if err := syscall.Flock(int(l.file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrBusy
		}
		return l10n.Errorf("flock: %w", err)
	}
	return nil
}

// Acquire takes the lock named name under dir, creating dir if needed.
// It returns ErrBusy without blocking when the lock is already held.
func Acquire(dir, name string) (*Lock, error) {
	return acquire(dir, name, syscall.LOCK_EX)
}

// AcquireShared takes a shared lock named name under dir. Shared holders may
// run concurrently, but conflict with Acquire on the same name.
func AcquireShared(dir, name string) (*Lock, error) {
	return acquire(dir, name, syscall.LOCK_SH)
}

// Path gives the lock file used by the named advisory lock.
func Path(dir, name string) string { return filepath.Join(dir, name+".lock") }

// AcquireFile takes ownership of an already open lock file and tries a
// non-blocking exclusive lock. It closes the file on error.
func AcquireFile(file *os.File) (*Lock, error) {
	return acquireFile(file, syscall.LOCK_EX)
}

// AcquireSharedFile takes ownership of an already open lock file and tries a
// non-blocking shared lock. It closes the file on error.
func AcquireSharedFile(file *os.File) (*Lock, error) {
	return acquireFile(file, syscall.LOCK_SH)
}

// ExistingBusy reports contention observed on an existing private lock file.
func ExistingBusy(dir, name string) bool {
	return existingBusy(dir, name, unix.LOCK_EX)
}

// ExistingWriter reports contention with a shared reader on a private lock file.
func ExistingWriter(dir, name string) bool {
	return existingBusy(dir, name, unix.LOCK_SH)
}

func existingBusy(dir, name string, mode int) bool {
	fd, err := unix.Open(Path(dir, name), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&(unix.S_IFMT|0o777) != unix.S_IFREG|0o600 ||
		stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return false
	}
	return errors.Is(unix.Flock(fd, mode|unix.LOCK_NB), unix.EWOULDBLOCK)
}

func acquire(dir, name string, mode int) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, l10n.Errorf("create lock dir: %w", err)
	}
	path := Path(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, l10n.Errorf("open lock file: %w", err)
	}
	return acquireFile(f, mode)
}

func acquireFile(f *os.File, mode int) (*Lock, error) {
	if err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, l10n.Errorf("flock: %w", err)
	}
	return &Lock{file: f}, nil
}

// Release drops the lock. Safe to call once.
func (l *Lock) Release() {
	if l == nil || l.file == nil {
		return
	}
	syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	l.file.Close()
	l.file = nil
}
