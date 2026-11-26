package runner

import "golang.org/x/sys/unix"

func watchProcessExit(pid int) (func(), error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, err
	}
	return func() {
		defer unix.Close(fd)
		event := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		for {
			if _, err := unix.Poll(event, -1); err != unix.EINTR {
				return
			}
		}
	}, nil
}
