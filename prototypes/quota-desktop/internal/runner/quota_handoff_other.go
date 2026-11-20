//go:build !darwin

package runner

import "net"

func quotaSocketPeerPID(*net.UnixConn) int { return -1 }
