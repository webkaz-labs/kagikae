package main

import (
	"time"

	"github.com/egoist/mygo"

	"github.com/webkaz-labs/kagikae/desktop/internal/overview"
)

type trayStatusIcon struct {
	waiting, quota, colored, dark bool
	bars                          overview.MenuBarQuotaBars
}

func (i trayStatusIcon) png() ([]byte, error) {
	if i.quota {
		return overview.MenuBarQuotaPNG(i.waiting, i.bars, i.colored, i.dark)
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
	icon := trayStatusIcon{waiting: s.waiting, quota: quota.Enabled, bars: quota.MenuBarQuotaBars}
	if quota.Colored && !mygo.Theme.Preferences().HighContrast {
		icon.colored = true
		icon.dark = s.tray.Dark()
	}
	if icon != s.icon {
		if bitmap, err := icon.png(); err == nil && s.tray.SetIcon(bitmap, !icon.colored) == nil {
			s.icon = icon
		}
	}
	waiting := ""
	if s.waiting {
		waiting = s.waitingTip
	}
	tip := trayTooltip(s.defaultTip, s.app.ClaudePlaintextNotice(), quota.Description, waiting)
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

// trayTooltip is the app line followed by each non-empty status line: the
// plaintext Claude login warning, the quota description and the wait notice.
func trayTooltip(app string, lines ...string) string {
	tip := app
	for _, line := range lines {
		if line != "" {
			tip += "\n" + line
		}
	}
	return tip
}

type trayQuotaRead struct {
	target        string
	switchVersion uint64
	at            time.Time
	attempts      int
}

func (r *trayQuotaRead) schedule(quota overview.MenuBarQuotaStatus, now time.Time) time.Time {
	if !quota.Enabled {
		*r = trayQuotaRead{}
		return time.Time{}
	}
	target := quota.Account
	if target == "" {
		target = quota.FallbackTarget
	}
	if r.switchVersion != quota.SwitchVersion || r.target != target || !quota.NeedsRead {
		*r = trayQuotaRead{target: target, switchVersion: quota.SwitchVersion}
	}
	if target == "" || !quota.NeedsRead || r.attempts >= 2 && !quota.RecoverLocal {
		r.at = time.Time{}
		return time.Time{}
	}
	if r.at.IsZero() {
		delay := time.Second
		switch r.attempts {
		case 0:
		case 1:
			delay = 30 * time.Second
		default:
			delay = 2 * time.Minute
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
				s.quotaRead.attempts = min(s.quotaRead.attempts+1, 2)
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
