//go:build !linux

package runner

import (
	"errors"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

func prepareLeasedStdioWriter(writer *exec.Cmd) error {
	writer.Cancel = func() error {
		if err := unix.Kill(-writer.Process.Pid, unix.SIGKILL); !errors.Is(err, unix.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	return nil
}

func waitLeasedStdioWriter(writer *exec.Cmd) error {
	err := writer.Wait()
	for !ownedStdioGroupStopped(writer.Process.Pid) {
		time.Sleep(time.Second)
	}
	return err
}
