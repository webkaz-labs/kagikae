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
	var stat unix.Stat_t
	for _, err := range []error{
		unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0), unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0), unix.Fstat(fd, &stat),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return emulator, openTestTerminalEnd(t, fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(stat.Rdev))))
}
