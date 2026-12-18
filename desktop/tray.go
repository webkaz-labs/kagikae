package main

import (
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/apphide"
	"github.com/webkaz-labs/kagikae/desktop/internal/overview"
)

const (
	panelWidth  = 450
	panelHeight = 620
)

type desktopShell struct {
	tray               *mygo.Tray
	trayStatus         *desktopTrayStatus
	window             *mygo.Window
	material           mygo.Vibrancy
	quitting           bool
	management         *mygo.Window
	managementMaterial mygo.Vibrancy
	activity           *currentActivityWindow
}

func startDesktop(a *overview.App, normal bool, activityProject string, tr func(string, string) string) *desktopShell {
	s := &desktopShell{}
	a.Publish = s.publish
	if a.Reader != nil {
		a.ClaudeSessionSnapshotDismissed = func() {
			if s.management != nil && !s.management.IsDestroyed() {
				s.management.Invalidate()
			}
		}
		enableOfficial := true
		if runtime.GOOS == "darwin" {
			off, err := apphide.Observe(func() {
				a.HideOverview()
				a.DismissClaudeSessionSnapshot()
			})
			enableOfficial = err == nil
			if enableOfficial {
				mygo.App.OnQuit(off)
				mygo.App.OnDidBecomeActive(func() {
					if s.overviewPresented() {
						a.RestoreHiddenOverview()
					}
				})
			} else {
				a.DismissClaudeSessionSnapshot()
			}
		}
		if enableOfficial {
			a.ConfigureOfficialQuota(a.QuotaHandoff().ReadOfficialQuota, s.overviewPresented)
		}
		if runtime.GOOS == "darwin" {
			a.ConfigureChatGPT(s.overviewPresented)
		}
	}
	a.SessionWaitChanged = func(waiting bool) {
		if s.trayStatus != nil {
			s.trayStatus.waiting = waiting
			s.trayStatus.update()
		}
		if s.window != nil && !s.window.IsDestroyed() && s.window.IsVisible() {
			s.window.Invalidate()
		}
	}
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
	a.ChooseFolder = func(start string, done func(string, error)) {
		chooseFolder(s.management, a.ProjectFolderMessage(), start, done)
	}
	a.ThemeChanged = func(index int) {
		mygo.Theme.SetSource([]mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}[index])
	}
	openWindow := func() {
		initialShow := s.window == nil
		if s.window != nil {
			a.HideOverview()
		}
		window := mygo.NewWindow(mygo.WindowOptions{Title: tr("kagikae · Subscription overview", "kagikae: サブスクリプション概要"), Width: panelWidth, Height: panelHeight, UseContentSize: true, MinWidth: 360, MinHeight: 420, Content: ui.View(a.View)})
		s.window = window
		a.Publish = s.publish
		window.OnClosed(a.CloseOverview)
		window.OnHide(a.HideOverview)
		window.OnMinimize(a.HideOverview)
		window.OnShow(func() {
			if initialShow {
				initialShow = false
				a.PresentOverview()
				return
			}
			a.OpenOverview()
		})
		window.OnRestore(a.OpenOverview)
		window.OnFocus(func() {
			if window.IsVisible() {
				a.ActivateOverview()
			}
		})
		window.OnBlur(a.BlurOverview)
	}
	showOverview := func() {
		if s.tray != nil {
			s.show(a)
		} else if s.window == nil || s.window.IsDestroyed() {
			openWindow()
		} else {
			s.window.Show()
		}
		s.window.Focus()
		s.window.Invalidate()
	}
	a.ReturnOverview = func() {
		if s.management != nil && !s.management.IsDestroyed() {
			s.management.Hide()
		}
		a.RestoreManagementFocus()
		showOverview()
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
		s.activity = newCurrentActivityWindow(a.Japanese, 760, 650, activityProject, tr, func() {
			a.RestoreActivityFocus()
			showOverview()
		}, nil)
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
		if runtime.GOOS == "darwin" {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		}
		openWindow()
		return s
	}
	s.trayStatus = &desktopTrayStatus{
		tray:        s.tray,
		app:         a,
		defaultTip:  tooltip,
		lastTooltip: tooltip,
		waitingTip:  tr("Codex approval or input wait observed", "Codex の承認待ちまたは入力待ちを観測"),
	}
	if runtime.GOOS == "darwin" {
		a.ConfigureOverviewAppearance(overview.DefaultOverviewAppearancePreferences())
		a.OverviewBackgroundChanged = func() { s.refreshAppearance(a) }
		mygo.App.OnQuit(mygo.Theme.OnUpdated(a.OverviewBackgroundChanged))
		a.ConfigureMenuBarQuota(overview.DefaultMenuBarQuotaPreferences())
		a.MenuBarQuotaChanged = s.trayStatus.update
		mygo.App.OnQuit(s.tray.OnAppearanceChange(s.trayStatus.update))
		mygo.App.OnQuit(mygo.Theme.OnUpdated(s.trayStatus.update))
	}
	s.trayStatus.update()
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnQuit(func() {
		s.trayStatus.close()
		s.tray.Destroy()
	})
	menu := func() *mygo.Menu {
		return trayMenu(a.MenuBarNotices(), tr("Open overview", "概要を開く"), tr("Quit kagikae", "kagikae を終了"),
			func() { s.show(a) })
	}
	if runtime.GOOS == "linux" {
		s.tray.SetMenu(menu())
		s.trayStatus.noticesChanged = func([]string) { s.tray.SetMenu(menu()) }
	} else {
		s.tray.OnRightClick(func() { menu().Popup(nil) })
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

func (s *desktopShell) overviewPresented() bool {
	return !s.quitting && windowPresented(s.window)
}

func windowPresented(window *mygo.Window) bool {
	return window != nil && !window.IsDestroyed() && window.IsVisible() && !window.IsMinimized() && !mygo.App.IsHidden()
}

func desktopMaterial(background overview.OverviewBackground) mygo.Vibrancy {
	if runtime.GOOS != "darwin" || background == overview.OverviewStandard {
		return mygo.VibrancyNone
	}
	prefs := mygo.Theme.Preferences()
	if prefs.ReduceTransparency || prefs.HighContrast {
		return mygo.VibrancyNone
	}
	switch background {
	case overview.OverviewTranslucent, overview.OverviewWhiteText:
		return mygo.VibrancyGlass
	case overview.OverviewGlass:
		return mygo.VibrancyGlassClear
	}
	return mygo.VibrancyNone
}

func refreshWindowMaterial(window *mygo.Window, current *mygo.Vibrancy, material mygo.Vibrancy) {
	if window == nil || window.IsDestroyed() {
		return
	}
	previous := *current
	if previous != material {
		*current = material
		window.SetVibrancy(material)
		if previous == mygo.VibrancyGlassClear || material == mygo.VibrancyGlassClear {
			window.SetActiveAppearance(material == mygo.VibrancyGlassClear)
		}
	}
	window.Invalidate()
}

func (s *desktopShell) refreshAppearance(a *overview.App) {
	if s.quitting {
		return
	}
	material := desktopMaterial(a.OverviewBackground())
	refreshWindowMaterial(s.window, &s.material, material)
	refreshWindowMaterial(s.management, &s.managementMaterial, material)
}

func (s *desktopShell) show(a *overview.App) {
	if s.window == nil || s.window.IsDestroyed() {
		material := desktopMaterial(a.OverviewBackground())
		s.window = mygo.NewFlyout(mygo.FlyoutOptions{Tray: s.tray, Placement: mygo.PlacementBottom, Width: panelWidth, Height: panelHeight, Focusable: true, Hidden: true, Shadow: true, CornerRadius: 10, Content: ui.View(a.View), Vibrancy: material})
		s.material = material
		if material == mygo.VibrancyGlassClear {
			s.window.SetActiveAppearance(true)
		}
		a.Publish = s.publish
		s.window.OnFocus(a.ActivateOverview)
		s.window.OnBlur(a.BlurOverview)
		s.window.OnHide(a.HideOverview)
		s.window.OnMinimize(a.HideOverview)
		s.window.OnShow(a.OpenOverview)
		s.window.OnRestore(a.OpenOverview)
		s.window.OnClose(func(e *mygo.CloseEvent) {
			if !s.quitting {
				e.PreventDefault()
				s.window.Hide()
			}
		})
	} else if !s.window.IsVisible() {
		// MyGo places a tray flyout from the tray's latest click bounds; fixed-size Show does not re-place it.
		s.window.SetAnchor(mygo.Rectangle{})
	}
	s.window.Show()
	s.trayStatus.update()
}

func (s *desktopShell) scheduleInitialOverviewFallback(a *overview.App) {
	window := s.window
	if window == nil {
		return
	}
	time.AfterFunc(2*time.Second, func() {
		mygo.RunOnMain(func() {
			if !s.quitting && s.window == window && !window.IsDestroyed() && window.IsVisible() && !window.IsMinimized() {
				a.ReadInitialOverviewFallback()
			}
		})
	})
}

func (s *desktopShell) showManagement(a *overview.App, tr func(string, string) string) {
	if s.management == nil || s.management.IsDestroyed() {
		s.managementMaterial = desktopMaterial(a.OverviewBackground())
		s.management = newManagementWindow(a, tr, false, s.managementMaterial)
	}
	a.ActivateManagement()
	s.management.Invalidate()
	s.management.Show()
	s.management.Focus()
}

// folderStartTimeout bounds the wait for a start folder that does not answer.
const folderStartTimeout = time.Second

// chooseFolder opens the folder dialog on parent; Dialog.Open blocks until it
// is dismissed.
func chooseFolder(parent *mygo.Window, message, start string, done func(string, error)) {
	go func() {
		start := folderDialogStart(start, folderStartTimeout, os.Stat)
		if parent.IsDestroyed() || !parent.IsVisible() {
			// Without its window the dialog would hold the whole app.
			done("", nil)
			return
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Message: message, DefaultPath: start, Directory: true})
		path := ""
		if len(paths) > 0 {
			path = paths[0]
		}
		done(path, err)
	}()
}

// folderDialogStart is start when it answers as a folder within timeout, else
// empty. Dialog.Open reads its start folder on the main thread, where one on a
// lost network volume would stop every window.
func folderDialogStart(start string, timeout time.Duration, stat func(string) (os.FileInfo, error)) string {
	if start == "" {
		return ""
	}
	folder := make(chan bool, 1)
	go func() {
		info, err := stat(start)
		folder <- err == nil && info.IsDir()
	}()
	select {
	case ok := <-folder:
		if ok {
			return start
		}
	case <-time.After(timeout):
	}
	return ""
}

func managementWindowOptions(goos string, a *overview.App, tr func(string, string) string, hidden bool, material mygo.Vibrancy) mygo.WindowOptions {
	opts := mygo.WindowOptions{Title: tr("kagikae · Management", "kagikae: 管理"), Width: 820, Height: 650, UseContentSize: true, MinWidth: 560, MinHeight: 500, Hidden: hidden, Content: ui.View(a.ManagementView), Vibrancy: material}
	if goos == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		// Without a position the inset title bar is 66pt tall with the traffic
		// lights near its top (macOS 27.2.1), so the header row centred at 33pt
		// while the lights centred at 26pt. In mygo v0.11.1 giving a position
		// makes the band Bottom+19 = 52pt, so the row's centre (Height/2 = 26pt)
		// is the lights' centre. (19, 19) keeps the lights where they were.
		opts.TrafficLightPosition = &mygo.Point{X: 19, Y: 19}
	}
	return opts
}

func newManagementWindow(a *overview.App, tr func(string, string) string, hidden bool, material mygo.Vibrancy) *mygo.Window {
	window := mygo.NewWindow(managementWindowOptions(runtime.GOOS, a, tr, hidden, material))
	if material == mygo.VibrancyGlassClear {
		window.SetActiveAppearance(true)
	}
	a.ConfigureClaudeParentPresentation(func() bool { return windowPresented(window) })
	a.ConfigureManagementPresentation(func() bool { return windowPresented(window) })
	activate := func() {
		a.ActivateManagement()
		window.Invalidate()
	}
	window.OnShow(activate)
	window.OnFocus(activate)
	window.OnRestore(activate)
	window.OnHide(func() {
		a.DismissClaudeSessionSnapshot()
		a.HideManagement()
	})
	window.OnClosed(func() {
		a.DismissClaudeSessionSnapshot()
		a.CloseManagementWindow()
		a.AbandonProjectFolder()
	})
	dismissManagementPreview := func() {
		a.HideManagementRead()
		a.HideSessionPresentation()
		a.DismissClaudeTimeline()
		a.DismissProjectPinPreview()
		a.DismissClaudeParent()
		a.DismissClaudeSessionSnapshot()
		window.Invalidate()
	}
	window.OnMinimize(dismissManagementPreview)
	// Application Hide bypasses the management window's OnHide on macOS.
	off, err := apphide.Observe(dismissManagementPreview)
	if err == nil {
		window.OnClosed(off)
	} else {
		a.DisableClaudeParentSavedActivity()
	}
	return window
}

func startClaudeParentPilot(a *overview.App, tr func(string, string) string) error {
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.WhenReady(func() {
		s := &desktopShell{}
		a.Publish = s.publish
		s.management = newManagementWindow(a, tr, true, mygo.VibrancyNone)
		s.management.OnClosed(mygo.App.Quit)
		s.management.OnReadyToShow(s.management.ShowInactive)
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.Close() })
	})
	return runNativeApp(tr("en", "ja"))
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
			s.trayStatus.update()
			return
		}
		target.Update(func() {
			fn()
			s.trayStatus.update()
			if s.window != nil && !s.window.IsDestroyed() && s.window.IsVisible() {
				s.window.Invalidate()
			}
			if s.management != nil && !s.management.IsDestroyed() && s.management.IsVisible() {
				s.management.Invalidate()
			}
		})
	})
}
