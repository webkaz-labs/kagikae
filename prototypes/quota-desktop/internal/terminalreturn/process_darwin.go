//go:build darwin && cgo

package terminalreturn

/*
#include <libproc.h>
#include <sys/proc.h>
#include <sys/proc_info.h>
*/
import "C"

import (
	"syscall"
	"unsafe"
)

func readProcess(pid int) (processInfo, bool) {
	var info C.struct_proc_bsdinfo
	size := C.int(C.sizeof_struct_proc_bsdinfo)
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDTBSDINFO, 0, unsafe.Pointer(&info), size) != size ||
		info.pbi_pid != C.uint32_t(pid) || info.pbi_status == C.SZOMB ||
		info.pbi_flags&C.PROC_FLAG_CONTROLT == 0 {
		return processInfo{}, false
	}
	return processInfo{
		uid: uint32(info.pbi_uid), device: uint32(info.e_tdev),
		group: uint32(info.pbi_pgid), foregroundGroup: uint32(info.e_tpgid),
		startSeconds: uint64(info.pbi_start_tvsec), startMicroseconds: uint64(info.pbi_start_tvusec),
	}, true
}

func terminalDevice(path string) (uint32, bool) {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return 0, false
	}
	return uint32(st.Rdev), true
}
