package cmd

import (
	"os"

	"golang.org/x/sys/unix"
)

// readProcessList reads the current user's processes with one kern.proc.uid
// sysctl.
func readProcessList() ([]processEntry, bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Geteuid())
	if err != nil || len(procs) > processLimit {
		return nil, false
	}
	const (
		zombie     = 5  // XNU SZOMB
		noTerminal = -1 // NODEV
	)
	entries := make([]processEntry, 0, len(procs))
	for i := range procs {
		p := &procs[i]
		if p.Proc.P_stat == zombie {
			continue
		}
		entries = append(entries, processEntry{
			PID: int(p.Proc.P_pid), Parent: int(p.Eproc.Ppid),
			Name: unix.ByteSliceToString(p.Proc.P_comm[:]), Terminal: p.Eproc.Tdev != noTerminal,
		})
	}
	return entries, true
}
