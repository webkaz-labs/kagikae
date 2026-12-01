package runner

import (
	"errors"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

func prepareLeasedStdioWriter(_ *exec.Cmd) error {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return err
	}
	if err := waitLeasedStdioLeader(os.Getpid()); !errors.Is(err, unix.ECHILD) {
		return unix.ENOTSUP
	}
	var status unix.WaitStatus
	if _, err := unix.Wait4(-1, &status, unix.WALL, nil); !errors.Is(err, unix.ECHILD) {
		return unix.ENOTSUP
	}
	return nil
}

func waitLeasedStdioWriter(writer *exec.Cmd) error {
	pid := writer.Process.Pid
	leaderErr := waitLeasedStdioLeader(pid)
	var signalErr error
	if leaderErr == nil {
		// The unreaped leader reserves its process group ID through this signal.
		signalErr = unix.Kill(-pid, unix.SIGKILL)
		if errors.Is(signalErr, unix.ESRCH) {
			signalErr = nil
		}
	} else {
		_ = writer.Process.Kill()
	}
	writerErr := writer.Wait()
	for {
		var status unix.WaitStatus
		_, err := unix.Wait4(-1, &status, unix.WALL, nil)
		if errors.Is(err, unix.ECHILD) {
			return errors.Join(leaderErr, signalErr, writerErr)
		}
		if err != nil && !errors.Is(err, unix.EINTR) {
			// Unexpected wait failures cannot establish that the writer stopped.
			time.Sleep(time.Second)
		}
	}
}

func waitLeasedStdioLeader(pid int) error {
	var status unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &status, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
