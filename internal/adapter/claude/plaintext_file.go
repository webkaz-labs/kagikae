package claude

import (
	"bytes"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// PlaintextFileLimit bounds a read of the plaintext credential file a kae
// launch moves; Claude's file is a few KiB.
const PlaintextFileLimit = 1 << 20

// FileIdentity names one version of a file: the same device and inode with the
// same size and modification time.
type FileIdentity struct {
	Device, Inode uint64
	Size          int64
	Modified      time.Time
}

// Equal reports the same version of the same file.
func (a FileIdentity) Equal(b FileIdentity) bool {
	return a.Device == b.Device && a.Inode == b.Inode && a.Size == b.Size && a.Modified.Equal(b.Modified)
}

func identityOf(info os.FileInfo) (FileIdentity, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return FileIdentity{}, false
	}
	return FileIdentity{Device: uint64(st.Dev), Inode: st.Ino, Size: info.Size(), Modified: info.ModTime()}, true //nolint:gosec,unconvert // Dev is int32 on darwin
}

// LstatPlaintextFile is the identity of the entry at path itself, a symlink
// included, from an lstat alone. A missing entry is fs.ErrNotExist.
func LstatPlaintextFile(path string) (FileIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return FileIdentity{}, err
	}
	identity, ok := identityOf(info)
	if !ok {
		return FileIdentity{}, fs.ErrInvalid
	}
	return identity, nil
}

// PlaintextFile is one bounded read of Claude's plaintext credential file
// that did not follow a symlink, with the identity of the file it read.
type PlaintextFile struct {
	Data     []byte
	Identity FileIdentity
}

// ReadPlaintextFile reads the regular file at path, at most
// PlaintextFileLimit bytes, without following a symlink.
func ReadPlaintextFile(path string) (PlaintextFile, error) {
	data, info, ok := readBoundedRegularFile(path, PlaintextFileLimit)
	if !ok {
		return PlaintextFile{}, fs.ErrInvalid
	}
	identity, ok := identityOf(info)
	if !ok {
		clear(data)
		return PlaintextFile{}, fs.ErrInvalid
	}
	return PlaintextFile{Data: data, Identity: identity}, nil
}

// Unchanged reports that the entry at path is still the file that was read.
func (f PlaintextFile) Unchanged(path string) bool {
	current, err := LstatPlaintextFile(path)
	return err == nil && current.Equal(f.Identity)
}

// Same reports that other was read from the same file and holds the same bytes.
func (f PlaintextFile) Same(other PlaintextFile) bool {
	return f.Identity.Device == other.Identity.Device && f.Identity.Inode == other.Identity.Inode && bytes.Equal(f.Data, other.Data)
}

// Clear zeroes the bytes read.
func (f PlaintextFile) Clear() { clear(f.Data) }
