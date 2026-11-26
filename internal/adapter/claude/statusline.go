package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// CaptureStatuslineUsage stores the normalized windows, preserving an identical
// private record so a repeated callback cannot make that record appear newer.
func CaptureStatuslineUsage(input []byte, destination func() (dir, owner string)) ([]usagelimit.Window, error) {
	snapshot, windows, ok := usageFromStatusline(input)
	if !ok {
		return nil, nil
	}
	configDir, owner := destination()
	if configDir == "" {
		return windows, nil
	}
	snapshot.Owner = owner
	record, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(configDir, usageExactFile)
	if !samePrivateStatuslineRecord(path, record) {
		if err := patch.WriteFileAtomic(path, record, patch.CredentialFileMode); err != nil {
			return nil, err
		}
	}
	return windows, nil
}

// This no-op is valid only while the open file is still the current private
// regular record. Other callbacks may atomically replace it at any time.
func samePrivateStatuslineRecord(path string, next []byte) bool {
	dir := filepath.Dir(path)
	dirFD, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(dirFD)
	var parent, listed unix.Stat_t
	if unix.Fstat(dirFD, &parent) != nil || int(parent.Uid) != os.Geteuid() || parent.Mode&0o022 != 0 ||
		unix.Fstatat(dirFD, usageExactFile, &listed, unix.AT_SYMLINK_NOFOLLOW) != nil || !privateStatuslineFile(listed, len(next)) {
		return false
	}
	fd, err := unix.Openat(dirFD, usageExactFile, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || !privateStatuslineFile(opened, len(next)) ||
		listed.Dev != opened.Dev || listed.Ino != opened.Ino {
		return false
	}
	prev, err := io.ReadAll(io.LimitReader(f, int64(len(next))+1))
	if err != nil || !bytes.Equal(prev, next) {
		return false
	}
	var latest, currentDir unix.Stat_t
	return unix.Lstat(dir, &currentDir) == nil && currentDir.Dev == parent.Dev && currentDir.Ino == parent.Ino &&
		int(currentDir.Uid) == os.Geteuid() && currentDir.Mode&0o022 == 0 &&
		unix.Fstatat(dirFD, usageExactFile, &latest, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		privateStatuslineFile(latest, len(next)) && latest.Dev == opened.Dev && latest.Ino == opened.Ino &&
		latest.Mtim == opened.Mtim && latest.Ctim == opened.Ctim
}

func privateStatuslineFile(stat unix.Stat_t, size int) bool {
	return stat.Mode&(unix.S_IFMT|0o7777) == unix.S_IFREG|0o600 &&
		int(stat.Uid) == os.Geteuid() && stat.Nlink == 1 && stat.Size == int64(size)
}
