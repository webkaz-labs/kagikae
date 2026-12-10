package claude

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Claude Code serializes OAuth renewal with these entries inside the credential
// directory: the lock directory and the owner record its holder writes. They are
// observations of 2.1.339 and static readings of 2.1.332 and 2.1.337, not a
// public contract. Kae only observes them; it never takes or removes them.
const (
	storeRefreshLock      = ".oauth_refresh.lock"
	storeRefreshLockOwner = storeRefreshLock + ".owner"
	// upstreamRefreshStale is the age after which the client itself treats a
	// lock as abandoned; a holder touches the lock directory every few seconds.
	upstreamRefreshStale = time.Minute
)

// UpstreamRefreshLock names the lock directory UpstreamRefreshHeld observes.
// Tests in other packages use it to stage that lock in their fixtures.
const UpstreamRefreshLock = storeRefreshLock

var refreshLockEntries = [...]string{storeRefreshLock, storeRefreshLockOwner}

// refreshLockPresent reports whether held accepts a present renewal entry in
// dir. held receives the entry's Lstat result; absent entries are skipped.
func refreshLockPresent(dir string, held func(os.FileInfo, error) bool) bool {
	for _, name := range refreshLockEntries {
		info, err := os.Lstat(filepath.Join(dir, name))
		if !errors.Is(err, fs.ErrNotExist) && held(info, err) {
			return true
		}
	}
	return false
}

// UpstreamRefreshHeld reports that a client may be renewing the login in the
// credential directory dir: the lock or its owner record is present and was
// touched within upstreamRefreshStale of now. An unreadable entry counts as
// held. now must be the wall clock, since it is compared with file times.
func UpstreamRefreshHeld(dir string, now time.Time) bool {
	return refreshLockPresent(dir, func(info os.FileInfo, err error) bool {
		return err != nil || now.Sub(info.ModTime()) < upstreamRefreshStale
	})
}

// storeRefreshPending reports a renewal lock, or the owner record the client
// left behind when its input closed during a renewal, of any age. An
// unreadable entry counts as pending.
func storeRefreshPending(store string) bool {
	return refreshLockPresent(store, func(os.FileInfo, error) bool { return true })
}

// storeLockSnapshot identifies the lock entries present before the client
// started, so a leftover from an earlier process is not mistaken for this
// client's renewal.
type storeLockSnapshot map[string]os.FileInfo

func snapshotStoreLock(store string) storeLockSnapshot {
	snapshot := storeLockSnapshot{}
	for _, name := range refreshLockEntries {
		if info, err := os.Lstat(filepath.Join(store, name)); err == nil {
			snapshot[name] = info
		}
	}
	return snapshot
}

// unchanged reports that every present lock entry is the one seen before the
// client started, and that at least one is present.
func (s storeLockSnapshot) unchanged(store string) bool {
	present := false
	for _, name := range refreshLockEntries {
		info, err := os.Lstat(filepath.Join(store, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		before, ok := s[name]
		if err != nil || !ok || !os.SameFile(before, info) || !before.ModTime().Equal(info.ModTime()) {
			return false
		}
		present = true
	}
	return present
}
