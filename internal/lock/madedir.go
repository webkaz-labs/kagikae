//go:build !windows

package lock

import "os"

// MadeDir is a directory the caller made and still holds open. Dev and inode
// identity (os.SameFile) is reliable only while the object is held: a freed
// inode number can be given to the next directory made, as ext4 does, so a
// replacement made after a removal would pass for the original. Holding the
// directory keeps its inode allocated until Close.
type MadeDir struct {
	path string
	file *os.File
	info os.FileInfo
}

// HoldMadeDir opens the directory the caller just made at path. On an error
// the caller decides whether to remove path.
func HoldMadeDir(path string) (*MadeDir, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &MadeDir{path: path, file: file, info: info}, nil
}

// StillAtPath reports whether path still names the directory held; the error
// is the one from looking at path.
func (d *MadeDir) StillAtPath() (bool, error) {
	current, err := os.Lstat(d.path)
	if err != nil {
		return false, err
	}
	return os.SameFile(d.info, current), nil
}

// Close releases the directory; its inode may then be reused.
func (d *MadeDir) Close() { _ = d.file.Close() }
