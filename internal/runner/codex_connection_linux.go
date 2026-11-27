package runner

import (
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func readCodexProcessIdentity(pid int) (codexProcessIdentity, error) {
	file, err := os.Open(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return codexProcessIdentity{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return codexProcessIdentity{}, err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() {
		return codexProcessIdentity{}, fs.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return codexProcessIdentity{}, err
	}
	stat := string(data)
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return codexProcessIdentity{}, fs.ErrInvalid
	}
	fields := strings.Fields(stat[end+1:])
	// Field 22 is starttime, measured in clock ticks since boot.
	if len(fields) <= 19 || fields[0] == "Z" || fields[0] == "X" {
		return codexProcessIdentity{}, fs.ErrNotExist
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil {
		return codexProcessIdentity{}, err
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	return codexProcessIdentity{Birth: codexProcessBirth{Fraction: ticks}, Parent: parent}, err
}

func codexConnectionPeerPID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var peer *unix.Ucred
	var peerErr error
	if err := raw.Control(func(fd uintptr) {
		peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if peerErr != nil {
		return 0, peerErr
	}
	if int(peer.Uid) != os.Geteuid() {
		return 0, fs.ErrPermission
	}
	return int(peer.Pid), nil
}
