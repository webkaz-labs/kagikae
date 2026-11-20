// Package runnertest contains subprocess fixtures shared by the native tests.
package runnertest

import (
	"io"
	"net"
	"os"
	"time"
)

const QuotaSocketEnv = "KAE_QUOTA_HANDOFF_SOCKET"

func ReadQuotaSocket() (*net.UnixConn, []byte, error) {
	path := os.Getenv(QuotaSocketEnv)
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(conn, 4097))
	return conn, data, err
}
