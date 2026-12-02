package patch

import "golang.org/x/sys/unix"

func renameFileNew(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

// RenameNewAt publishes a name in an open directory only if it does not exist.
func RenameNewAt(parent int, from, to string) error {
	return unix.Renameat2(parent, from, parent, to, unix.RENAME_NOREPLACE)
}
