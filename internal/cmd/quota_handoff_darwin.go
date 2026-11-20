package cmd

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func openQuotaHandoffPipe(fd int, writing bool) *os.File {
	if os.Getenv(quotaHandoffEnv) != "1" {
		return nil
	}
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFIFO {
		return nil
	}
	direction := unix.O_RDONLY
	if writing {
		direction = unix.O_WRONLY
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE != direction {
		return nil
	}
	unix.CloseOnExec(fd)
	if unix.SetNonblock(fd, true) != nil {
		_ = unix.Close(fd)
		return nil
	}
	f := os.NewFile(uintptr(fd), "quota handoff")
	if f != nil && !writing && f.SetReadDeadline(time.Now().Add(quotaHandoffWait)) != nil {
		_ = f.Close()
		return nil
	}
	return f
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
