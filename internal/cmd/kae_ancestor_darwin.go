package cmd

import "golang.org/x/sys/unix"

// kaeAncestorLimit bounds the walk up one process's parents.
const kaeAncestorLimit = 16

// startedUnderKae reports whether a kae process is an ancestor of pid: a
// Claude that kae run started and still waits for. A launch that replaced kae
// (kae run --exec) has no such ancestor.
func startedUnderKae(pid int) bool { return startedUnder(pid, toolName) }

// startedUnder reads one kern.proc.pid sysctl per ancestor and starts no
// process.
func startedUnder(pid int, name string) bool {
	for depth := 0; depth <= kaeAncestorLimit && pid > 1; depth++ {
		proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if err != nil || int(proc.Proc.P_pid) != pid {
			return false
		}
		if depth > 0 && unix.ByteSliceToString(proc.Proc.P_comm[:]) == name {
			return true
		}
		pid = int(proc.Eproc.Ppid)
	}
	return false
}
