package cmd

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// openTestTerminal opens a new terminal: the end an emulator holds and the one a
// program runs on.
func openTestTerminal(t *testing.T) (emulator, program *os.File) {
	t.Helper()
	emulator = openTestTerminalEnd(t, "/dev/ptmx")
	fd := int(emulator.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	return emulator, openTestTerminalEnd(t, fmt.Sprintf("/dev/pts/%d", number))
}
