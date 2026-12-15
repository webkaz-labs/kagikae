//go:build darwin

package cmd

import (
	"time"

	"golang.org/x/sys/unix"
)

// platformAwakeSince is the later of the boot and the last wake time, read
// with sysctl: no child process.
func platformAwakeSince() time.Time {
	var latest time.Time
	for _, name := range []string{"kern.boottime", "kern.waketime"} {
		tv, err := unix.SysctlTimeval(name)
		if err != nil || tv == nil {
			continue
		}
		if at := time.Unix(tv.Unix()); tv.Sec > 0 && at.After(latest) {
			latest = at
		}
	}
	return latest
}
