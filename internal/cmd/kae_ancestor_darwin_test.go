package cmd

import (
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStartedUnderReadsTheProcessTable(t *testing.T) {
	self, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	name := unix.ByteSliceToString(self.Proc.P_comm[:])
	shell := exec.Command("/bin/sleep", "30")
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = shell.Process.Kill()
		_ = shell.Wait()
	}()
	if !startedUnder(shell.Process.Pid, name) {
		t.Errorf("the child of %q is not found under it", name)
	}
	if startedUnder(shell.Process.Pid, "no-such-ancestor") {
		t.Error("an absent ancestor was found")
	}
	if startedUnder(shell.Process.Pid, "sleep") {
		t.Error("the process counts as its own ancestor")
	}
}
