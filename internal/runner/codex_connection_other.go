//go:build !darwin && !linux

package runner

import (
	"errors"
	"net"
)

func readCodexProcessIdentity(int) (codexProcessIdentity, error) {
	return codexProcessIdentity{}, errors.ErrUnsupported
}

func codexConnectionPeerPID(*net.UnixConn) (int, error) {
	return 0, errors.ErrUnsupported
}
