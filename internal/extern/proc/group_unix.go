//go:build !windows

package proc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// groupPoll is how often end looks whether a stopped GroupTerm group emptied.
const groupPoll = 10 * time.Millisecond

func groupSupported(g Group) bool {
	return g == GroupNone || g == GroupTerm || g == GroupAnchor
}

// group is the process group a run set up, ended by end.
type group struct {
	kind    Group
	cmd     *exec.Cmd
	anchor  *exec.Cmd
	release *os.File
	pgid    int
}

// startGroup prepares cmd for req.Group, starting the anchor for GroupAnchor.
func startGroup(cmd *exec.Cmd, req Request) (*group, error) {
	g := &group{kind: req.Group, cmd: cmd}
	switch req.Group {
	case GroupTerm:
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if ended(cmd.Process.Pid) {
				return os.ErrProcessDone
			}
			return gone(syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM))
		}
	case GroupAnchor:
		read, write, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		// The shell waits on the pipe as the group's leader. Unreaped, its id
		// stays this group's until end kills the group and closes the pipe.
		anchor := exec.Command("/bin/sh", "-c", "read ignored") //nolint:noctx // end stops it, not a context
		anchor.Dir, anchor.Env, anchor.Stdin = cmd.Dir, []string{}, read
		anchor.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := anchor.Start(); err != nil {
			read.Close()
			write.Close()
			return nil, err
		}
		read.Close()
		g.anchor, g.release, g.pgid = anchor, write, anchor.Process.Pid
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: g.pgid}
		cmd.Cancel = func() error {
			if ended(cmd.Process.Pid) {
				return os.ErrProcessDone
			}
			return gone(syscall.Kill(-g.pgid, syscall.SIGKILL))
		}
	}
	return g, nil
}

// end removes what is left of the group: for GroupTerm only after a stop (and
// endDone's), once what the stop's SIGTERM left has had until deadline to end,
// for GroupAnchor always, and then reaps the anchor.
func (g *group) end(stopped bool, deadline time.Time) {
	switch g.kind {
	case GroupTerm:
		if stopped {
			g.killTerm(deadline)
		}
	case GroupAnchor:
		_ = syscall.Kill(-g.pgid, syscall.SIGKILL)
		g.release.Close()
		_ = g.anchor.Wait()
	}
}

// endDone removes what is left of a GroupTerm group when the run's ctx ended
// though no stop reached the child, as Run returns; GroupAnchor's end already
// removed its group.
func (g *group) endDone() {
	if g.kind == GroupTerm {
		g.killTerm(time.Now())
	}
}

// killTerm waits until deadline for the GroupTerm group, whose id is the
// child's pid, to empty, and kills what is left of it then. The child is reaped
// by now: while something it started is left, the id stays this group's, and
// each kill follows a look that found the group.
func (g *group) killTerm(deadline time.Time) {
	if g.cmd.Process == nil {
		return
	}
	pgid := g.cmd.Process.Pid
	for !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
		left := time.Until(deadline)
		if left <= 0 {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			return
		}
		time.Sleep(min(groupPoll, left))
	}
}

// gone reads a group that has no process left as the child already done, as
// os/exec's own cancel does, so a stop that came after the child's end is no
// error of the run.
func gone(err error) error {
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// ended says the child is gone (reaped): a stop then would reach only what it
// left in its group, which a child that ended by itself leaves running unless
// ctx ends before Run returns (endDone), and GroupAnchor's end removes. A child that has exited but is not reaped yet
// still reads as there, so a stop in that short window counts as reaching it.
func ended(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

func signalOf(state *os.ProcessState) (bool, int) {
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return true, int(ws.Signal())
	}
	return false, 0
}
