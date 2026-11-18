package main

import (
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

const (
	panelWidth  = 450
	panelHeight = 500
)

type desktopShell struct {
	tray       *mygo.Tray
	window     *mygo.Window
	quitting   bool
	management *mygo.Window
	activity   *currentActivityWindow
}

func startDesktop(a *overview.App, normal bool, tr func(string, string) string) *desktopShell {
	s := &desktopShell{}
	a.Publish = s.publish
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if !a.CanQuit() && !e.SessionEnding {
			e.PreventDefault()
			a.ShowManagementOperation()
			s.showManagement(a, tr)
			return
		}
		s.quitting = true
		a.Close()
	})
	mygo.App.OnQuitCanceled(func() { s.quitting = false })
	a.Manage = func() { s.showManagement(a, tr) }
	a.ThemeChanged = func(index int) {
		mygo.Theme.SetSource([]mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}[index])
	}
	openWindow := func() {
		s.window = mygo.NewWindow(mygo.WindowOptions{Title: tr("kagikae · Subscription overview", "kagikae: サブスクリプション概要"), Width: panelWidth, Height: panelHeight, UseContentSize: true, MinWidth: 360, MinHeight: 420, Content: ui.View(a.View)})
		a.Publish = s.publish
		s.window.OnClosed(a.CloseOverview)
		s.window.OnFocus(a.ActivateOverview)
	}
	a.CloseActivity = func() {
		if s.activity != nil {
			s.activity.close()
		}
	}
	a.OpenActivity = func() {
		if !a.ActivityEnabled() {
			return
		}
		if s.activity != nil && !s.activity.closed && !s.activity.window.IsDestroyed() && s.activity.window.IsVisible() {
			s.activity.window.Focus()
			return
		}
		if s.activity != nil {
			s.activity.close()
			if !s.activity.window.IsDestroyed() {
				s.activity.window.Destroy()
			}
		}
		s.activity = newCurrentActivityWindow(a.Japanese, 760, 650, tr, func() {
			a.RestoreActivityFocus()
			if s.tray == nil {
				if s.window == nil || s.window.IsDestroyed() {
					openWindow()
				} else {
					s.window.Show()
				}
			} else {
				s.show(a)
			}
			s.window.Focus()
			s.window.Invalidate()
		})
	}
	if normal {
		openWindow()
		return s
	}
	icon, err := overview.MarkPNG(false)
	tooltip := tr("kagikae account usage", "kagikae アカウントの使用率")
	if err == nil {
		s.tray, err = mygo.NewTray(mygo.TrayOptions{ID: "dev.kagikae.quota-prototype", Icon: icon, IconIsTemplate: true, ToolTip: tooltip})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, tr("Tray unavailable; opening a preview window", "トレイを利用できないため通常のウィンドウを開きます"))
		openWindow()
		return s
	}
	if waitingIcon, err := overview.MarkPNG(true); err == nil {
		waitingTooltip := tr("Codex approval or input wait observed", "Codex の承認待ちまたは入力待ちを観測")
		a.SessionWaitChanged = s.trayWaitIndicator(icon, waitingIcon, tooltip, waitingTooltip)
	}
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnQuit(func() { s.tray.Destroy() })
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: tr("Open overview", "概要を開く"), Click: func(*mygo.MenuItem, *mygo.Window) { s.show(a) }},
		mygo.Separator(),
		{Label: tr("Quit kagikae prototype", "kagikae 試作を終了"), Role: mygo.RoleQuit},
	})
	if runtime.GOOS == "linux" {
		s.tray.SetMenu(menu)
	} else {
		s.tray.OnRightClick(func() { menu.Popup(nil) })
	}
	s.tray.OnClick(func() {
		if s.window != nil && s.window.IsVisible() {
			s.window.Hide()
		} else {
			s.show(a)
		}
	})
	a.Dismiss = func() {
		if s.window != nil {
			s.window.Hide()
		}
	}

	return s
}

func (s *desktopShell) show(a *overview.App) {
	if s.window == nil || s.window.IsDestroyed() {
		s.window = mygo.NewFlyout(mygo.FlyoutOptions{Tray: s.tray, Placement: mygo.PlacementBottom, Width: panelWidth, Height: panelHeight, Focusable: true, Hidden: true, Shadow: true, CornerRadius: 10, Content: ui.View(a.View)})
		a.Publish = s.publish
		s.window.OnFocus(a.ActivateOverview)
		s.window.OnClose(func(e *mygo.CloseEvent) {
			if !s.quitting {
				e.PreventDefault()
				s.window.Hide()
			}
		})
	}
	s.window.Show()
	a.ActivateOverview()
}

func (s *desktopShell) trayWaitIndicator(icon, waitingIcon []byte, tooltip, waitingTooltip string) func(time.Duration) {
	var expiry *time.Timer
	badged := false
	show := func(waiting bool) {
		if waiting == badged {
			return
		}
		image, tip := icon, tooltip
		if waiting {
			image, tip = waitingIcon, waitingTooltip
		}
		if s.tray.SetIcon(image, true) == nil {
			badged = waiting
			s.tray.SetToolTip(tip)
		}
	}
	return func(remaining time.Duration) {
		if expiry != nil {
			expiry.Stop()
			expiry = nil
		}
		show(remaining > 0)
		if remaining > 0 {
			var timer *time.Timer
			timer = time.AfterFunc(remaining, func() {
				mygo.RunOnMain(func() {
					if expiry == timer {
						expiry = nil
						show(false)
					}
				})
			})
			expiry = timer
		}
	}
}

func (s *desktopShell) showManagement(a *overview.App, tr func(string, string) string) {
	if s.management == nil || s.management.IsDestroyed() {
		s.management = mygo.NewWindow(mygo.WindowOptions{Title: tr("kagikae · Management", "kagikae: 管理"), Width: 820, Height: 650, UseContentSize: true, MinWidth: 560, MinHeight: 500, Content: ui.View(a.ManagementView)})

		s.management.OnHide(a.CloseManagement)
		s.management.OnClosed(a.CloseManagement)
	}
	s.management.Invalidate()
	s.management.Show()
	s.management.Focus()
}

func (s *desktopShell) publish(fn func()) {
	mygo.RunOnMain(func() {
		target := s.window
		if (target == nil || target.IsDestroyed() || !target.IsVisible()) && s.management != nil && !s.management.IsDestroyed() {
			target = s.management
		}
		if target == nil || target.IsDestroyed() {
			// Operation results belong to App even while every view is closed.
			fn()
			return
		}
		target.Update(func() {
			fn()
			if s.window != nil && !s.window.IsDestroyed() && s.window.IsVisible() {
				s.window.Invalidate()
			}
			if s.management != nil && !s.management.IsDestroyed() && s.management.IsVisible() {
				s.management.Invalidate()
			}
		})
	})
}
