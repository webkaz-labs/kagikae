package patch

import "golang.org/x/sys/unix"

func renameFileNew(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}

// RenameNewAt publishes a name in an open directory only if it does not exist.
func RenameNewAt(parent int, from, to string) error {
	return unix.RenameatxNp(parent, from, parent, to, unix.RENAME_EXCL)
}
