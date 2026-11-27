package runner

import (
	"io/fs"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func readCodexProcessIdentity(pid int) (codexProcessIdentity, error) {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return codexProcessIdentity{}, err
	}
	const zombie = 5 // XNU SZOMB
	start := proc.Proc.P_starttime
	if int(proc.Eproc.Ucred.Uid) != os.Geteuid() {
		return codexProcessIdentity{}, fs.ErrInvalid
	}
	if int(proc.Proc.P_pid) != pid || proc.Proc.P_stat == zombie || start.Sec <= 0 {
		return codexProcessIdentity{}, fs.ErrNotExist
	}
	return codexProcessIdentity{
		Birth: codexProcessBirth{Seconds: uint64(start.Sec), Fraction: uint64(start.Usec)}, Parent: int(proc.Eproc.Ppid),
	}, nil
}

func codexConnectionPeerPID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var peerErr error
	if err := raw.Control(func(fd uintptr) {
		pid, peerErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return 0, err
	}
	return pid, peerErr
}
