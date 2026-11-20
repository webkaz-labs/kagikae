package runner

import (
	"net"
	"syscall"
)

func quotaSocketPeerPID(conn *net.UnixConn) int {
	const (
		solLocal     = 0
		localPeerPID = 2
	)
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1
	}
	var pid int
	if raw.Control(func(fd uintptr) {
		pid, err = syscall.GetsockoptInt(int(fd), solLocal, localPeerPID)
	}) != nil || err != nil {
		return -1
	}
	return pid
}
