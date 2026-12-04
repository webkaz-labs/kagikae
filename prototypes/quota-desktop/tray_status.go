package main

import (
	"time"

	"github.com/egoist/mygo"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

type trayStatusIcon struct {
	waiting, quota, colored, dark, previous bool
	periods                                 [2]overview.MenuBarQuotaGauge
}

func (i trayStatusIcon) png() ([]byte, error) {
	if i.quota {
		return overview.MenuBarQuotaPNG(i.waiting, i.periods, i.colored, i.dark, i.previous)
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
	quotaRead   trayQuotaRead
	closed      bool
}

func (s *desktopTrayStatus) update() {
	if s == nil || s.closed {
		return
	}
	quota := s.app.MenuBarQuota()
	icon := trayStatusIcon{waiting: s.waiting, quota: quota.Enabled, periods: quota.Periods, previous: quota.Previous}
	if quota.Colored && !mygo.Theme.Preferences().HighContrast {
		icon.colored = true
		icon.dark = s.tray.Dark()
	}
	if icon != s.icon {
		if bitmap, err := icon.png(); err == nil && s.tray.SetIcon(bitmap, !icon.colored) == nil {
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
	next := quota.NextChange
	if readAt := s.quotaRead.schedule(quota, s.app.Now()); !readAt.IsZero() && (next.IsZero() || readAt.Before(next)) {
		next = readAt
	}
	s.updateDeadline(next)
}

type trayQuotaRead struct {
	account       string
	switchVersion uint64
	at            time.Time
	attempts      int
}

func (r *trayQuotaRead) schedule(quota overview.MenuBarQuotaStatus, now time.Time) time.Time {
	if !quota.Enabled {
		*r = trayQuotaRead{}
		return time.Time{}
	}
	if r.switchVersion != quota.SwitchVersion {
		*r = trayQuotaRead{switchVersion: quota.SwitchVersion}
	}
	if quota.Account == "" {
		r.at = time.Time{}
		return time.Time{}
	}
	if r.account != quota.Account || !quota.NeedsRead {
		*r = trayQuotaRead{account: quota.Account, switchVersion: quota.SwitchVersion}
	}
	if !quota.NeedsRead || r.attempts >= 2 {
		return time.Time{}
	}
	if r.at.IsZero() {
		delay := time.Second
		if r.attempts > 0 {
			delay = 30 * time.Second
		}
		r.at = now.Add(delay)
	}
	return r.at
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
			if !s.quotaRead.at.IsZero() && !s.quotaRead.at.After(s.app.Now()) {
				s.quotaRead.at = time.Time{}
				s.quotaRead.attempts++
				s.app.RefreshMenuBarQuota()
			}
			s.update()
		})
	})
}

func (s *desktopTrayStatus) close() {
	s.closed = true
	s.updateDeadline(time.Time{})
}
