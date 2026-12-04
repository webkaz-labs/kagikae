package main

import (
	"time"

	"github.com/egoist/mygo"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

type trayStatusIcon struct {
	waiting, quota bool
	known          [2]bool
	filled         [2]int
}

func (i trayStatusIcon) png() ([]byte, error) {
	if i.quota {
		return overview.MenuBarQuotaPNG(i.waiting, i.known, i.filled)
	}
	return overview.MarkPNG(i.waiting)
}

type desktopTrayStatus struct {
	tray        *mygo.Tray
	app         *overview.App
	defaultTip  string
	waitingTip  string
	lastTooltip string
	icon        trayStatusIcon
	waiting     bool
	expiry      *time.Timer
	deadline    time.Time
	closed      bool
}

func (s *desktopTrayStatus) update() {
	if s == nil || s.closed {
		return
	}
	quota := s.app.MenuBarQuota()
	icon := trayStatusIcon{waiting: s.waiting, quota: quota.Enabled}
	for i, period := range quota.Periods {
		icon.known[i] = period.Known
		icon.filled[i] = period.Filled
	}
	if icon != s.icon {
		if bitmap, err := icon.png(); err == nil && s.tray.SetIcon(bitmap, true) == nil {
			s.icon = icon
		}
	}
	tip := s.defaultTip
	if quota.Description != "" {
		tip += "\n" + quota.Description
	}
	if s.waiting {
		tip += "\n" + s.waitingTip
	}
	if tip != s.lastTooltip {
		s.tray.SetToolTip(tip)
		s.lastTooltip = tip
	}
	s.updateDeadline(quota.NextChange)
}

func (s *desktopTrayStatus) updateDeadline(deadline time.Time) {
	if deadline.Equal(s.deadline) {
		return
	}
	if s.expiry != nil {
		s.expiry.Stop()
		s.expiry = nil
	}
	s.deadline = deadline
	if deadline.IsZero() {
		return
	}
	s.expiry = time.AfterFunc(time.Until(deadline), func() {
		mygo.RunOnMain(func() {
			if s.closed || !s.deadline.Equal(deadline) {
				return
			}
			s.expiry = nil
			s.deadline = time.Time{}
			s.update()
		})
	})
}

func (s *desktopTrayStatus) close() {
	s.closed = true
	s.updateDeadline(time.Time{})
}
