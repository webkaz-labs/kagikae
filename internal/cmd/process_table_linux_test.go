package cmd

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// Root owns the /proc directory of a process that may not be dumped; its status
// still names the user. Run as root, the owner is the user either way.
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
