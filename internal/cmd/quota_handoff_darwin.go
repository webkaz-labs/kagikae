package cmd

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func connectQuotaHandoff(path string) *net.UnixConn {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil
	}
	dialer := net.Dialer{Timeout: quotaHandoffWait}
	connected, err := dialer.Dial("unix", path)
	if err != nil {
		return nil
	}
	conn := connected.(*net.UnixConn)
	parent := os.Getppid()
	pid, err := quotaHandoffPeerPID(conn)
	if err != nil || parent <= 1 || pid != parent {
		_ = conn.Close()
		return nil
	}
	return conn
}

func quotaHandoffPeerPID(conn *net.UnixConn) (int, error) {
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

func quotaRecordDigest(record *usagelimit.LocalRecord) string {
	if record == nil || record.File == nil {
		return ""
	}
	info, ok := record.File.Sys().(*syscall.Stat_t)
	if !ok || info.Ino == 0 {
		return ""
	}
	fields := binary.LittleEndian.AppendUint32(nil, uint32(info.Dev))
	fields = binary.LittleEndian.AppendUint64(fields, info.Ino)
	fields = binary.LittleEndian.AppendUint32(fields, info.Gen)
	fields = binary.LittleEndian.AppendUint64(fields, uint64(info.Birthtimespec.Sec))
	fields = binary.LittleEndian.AppendUint64(fields, uint64(info.Birthtimespec.Nsec))
	fields = binary.LittleEndian.AppendUint64(fields, uint64(record.Offset))
	digest := sha256.Sum256(append(fields, record.Digest[:]...))
	return hex.EncodeToString(digest[:])
}
