package claude

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// registryPIDDomain is the pidDomain of a record whose PID this platform's
// process table answers for.
const registryPIDDomain = "darwin"

// processStart reads one process with the kern.proc.pid sysctl: no
// subprocess. A zombie, another user's process or a missing one is not live.
func processStart(pid int) (time.Time, bool) {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	const zombie = 5 // XNU SZOMB
	if err != nil || int(proc.Proc.P_pid) != pid || proc.Proc.P_stat == zombie ||
		int(proc.Eproc.Ucred.Uid) != os.Geteuid() || proc.Proc.P_starttime.Sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(proc.Proc.P_starttime.Unix()).UTC(), true
}
