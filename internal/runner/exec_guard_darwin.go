package runner

import "golang.org/x/sys/unix"

func watchProcessExit(pid int) (func(), error) {
	fd, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	change := unix.Kevent_t{Fflags: unix.NOTE_EXIT}
	unix.SetKevent(&change, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	if _, err := unix.Kevent(fd, []unix.Kevent_t{change}, nil, nil); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return func() {
		defer unix.Close(fd)
		var event [1]unix.Kevent_t
		for {
			if _, err := unix.Kevent(fd, nil, event[:], nil); err != unix.EINTR {
				return
			}
		}
	}, nil
}
