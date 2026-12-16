package cmd

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// A process that may not be dumped keeps its user on /proc/<pid>, so it stays in
// the list although root owns its open files. Run as root, both are the user's.
func TestReadProcessListKeepsAProcessThatMayNotBeDumped(t *testing.T) {
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		t.Skip("cannot change dumpable: ", err)
	}
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0) })
	entries, ok := readProcessList()
	if _, listed := processTableOf(entries)[os.Getpid()]; !ok || !listed {
		t.Fatalf("this process is not listed (read %t)", ok)
	}
}
