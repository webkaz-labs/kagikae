package runner

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// ConfirmOwnedTCPPeer checks the receiving socket of this established connection.
func ConfirmOwnedTCPPeer(ctx context.Context, group int, conn net.Conn) bool {
	local, localTCP := conn.LocalAddr().(*net.TCPAddr)
	remote, remoteTCP := conn.RemoteAddr().(*net.TCPAddr)
	if group <= 1 || !localTCP || !remoteTCP || !local.IP.IsLoopback() || !remote.IP.IsLoopback() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	groupText := strconv.Itoa(group)
	peer := remote.String() + "->" + local.String()
	for range 4 {
		out, code := QueryBounded(ctx, WorkingDir(), "/usr/sbin/lsof", "-nP", "-a", "-g"+groupText,
			"-iTCP:"+strconv.Itoa(remote.Port), "-sTCP:ESTABLISHED", "-Fpgfn")
		if code == 0 {
			pid := matchingOwnedTCPProcess(out, groupText, peer)
			if pid > 1 {
				actual, err := unix.Getpgid(pid)
				return err == nil && actual == group && ctx.Err() == nil
			}
		}
		if ctx.Err() != nil {
			break
		}
		// The listener may not have accepted the TCP connection yet.
	}
	return false
}

func matchingOwnedTCPProcess(output, group, peer string) int {
	match, pid := 0, 0
	var sameGroup bool
	for line := range strings.SplitSeq(output, "\n") {
		if len(line) == 0 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
			sameGroup = false
		case 'g':
			sameGroup = line[1:] == group
		case 'n':
			if pid > 1 && sameGroup && line[1:] == peer {
				if match != 0 && match != pid {
					return 0
				}
				match = pid
			}
		}
	}
	return match
}
