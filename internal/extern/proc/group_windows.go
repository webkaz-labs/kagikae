//go:build windows

package proc

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// createNewProcessGroup keeps a console's Ctrl-C from reaching the child.
const createNewProcessGroup = 0x00000200

func groupSupported(g Group) bool { return g == GroupNone || g == GroupTerm }

type group struct{}

// startGroup gives GroupTerm a new process group; Windows has no signal for a
// group, so a stop reaches the child alone.
func startGroup(cmd *exec.Cmd, req Request) (*group, error) {
	if req.Group == GroupTerm {
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
		cmd.Cancel = func() error { return cmd.Process.Kill() }
	}
	return &group{}, nil
}

func (*group) end(bool, time.Time) {}

func (*group) endDone() {}

// A child TerminateProcess ended reports an exit code, not a signal.
func signalOf(*os.ProcessState) (bool, int) { return false, 0 }
