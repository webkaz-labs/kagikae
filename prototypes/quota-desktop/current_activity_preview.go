package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/apphide"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

var currentCallerID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

// resolveCurrentCaller consumes supplied context only; it never discovers a caller.
func resolveCurrentCaller(lookup func(string) (string, bool), home func() (string, error)) currentactivity.Config {
	session, _ := lookup("CODEX_SESSION_ID")
	thread, _ := lookup("CODEX_THREAD_ID")
	if session == "" || thread == "" || session != thread {
		return currentactivity.Config{}
	}
	if !currentCallerID.MatchString(session) {
		return currentactivity.Config{}
	}
	store, explicit := lookup("CODEX_HOME")
	if !explicit {
		root, present := lookup("HOME")
		if !present {
			var err error
			root, err = home()
			if err != nil {
				return currentactivity.Config{}
			}
		}
		if !cleanCurrentPath(root) {
			return currentactivity.Config{}
		}
		store = filepath.Join(root, ".codex")
	}
	if !cleanCurrentPath(store) {
		return currentactivity.Config{}
	}
	return currentactivity.Config{SessionID: session, Store: store}
}

func cleanCurrentPath(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 {
		return false
	}
	for _, r := range path {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}

func newCurrentCallerSource(config currentactivity.Config) *currentactivity.Source {
	if currentactivity.BundledIndexEnabled() {
		home, _ := os.UserHomeDir()
		return currentactivity.NewBundledIndex(config, home)
	}
	return currentactivity.New(config)
}

type currentLunaPilot struct {
	caller   currentactivity.Config
	executor topic.GuardedLunaExecutor
}

func runCurrentActivityPreview(japanese bool, width, height int, projectRoot string, tr func(string, string) string, luna *currentLunaPilot) int {
	var lifetime *currentActivityWindow
	defer func() {
		if lifetime != nil {
			lifetime.close()
		}
	}()
	mygo.App.WhenReady(func() {
		lifetime = newCurrentActivityWindow(japanese, width, height, projectRoot, tr, nil, luna)
	})
	if err := runNativeApp(tr("en", "ja")); err != nil {
		fmt.Fprintln(os.Stderr, tr("current activity preview could not start", "現在の操作の記録を起動できませんでした"))
		return 1
	}
	return 0
}

// currentActivityWindow owns one controller lifetime; hidden windows never retain records.
type currentActivityWindow struct {
	window      *mygo.Window
	preview     *overview.ActivityPreview
	closeSource func()
	offAppHide  func()
	followTimer *time.Timer
	closed      bool
}

const currentActivityFollowInterval = 15 * time.Second

func (w *currentActivityWindow) close() { w.dispose(nil) }

func (w *currentActivityWindow) stopFollowing() {
	if w.followTimer != nil {
		w.followTimer.Stop()
		w.followTimer = nil
	}
}

func (w *currentActivityWindow) canFollow() bool {
	return !w.closed && !w.window.IsDestroyed() && w.window.IsFocused() &&
		w.window.IsVisible() && !w.window.IsMinimized()
}

func (w *currentActivityWindow) follow() {
	if w.followTimer != nil || !w.canFollow() {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(currentActivityFollowInterval, func() {
		mygo.RunOnMain(func() {
			if w.followTimer != timer {
				return
			}
			w.followTimer = nil
			if !w.canFollow() {
				return
			}
			if w.preview.FollowCurrent() {
				w.window.Invalidate()
			}
			w.follow()
		})
	})
	w.followTimer = timer
}

func (s *desktopShell) configureCallerActivity(a *overview.App, config currentactivity.Config, projectRoot string) {
	if runtime.GOOS != "darwin" || config.SessionID == "" {
		return
	}
	// A native application Hide bypasses the management window's OnHide.
	invalidateManagement := func() {
		if s.management != nil && !s.management.IsDestroyed() {
			s.management.Invalidate()
		}
	}
	off, err := apphide.Observe(a.CloseSessionActivity)
	if err != nil {
		return
	}
	mygo.App.OnQuit(off)
	home, err := os.UserHomeDir()
	managedHome := err == nil && cleanCurrentPath(home) && config.Store == filepath.Join(home, ".codex")
	a.ConfigureCallerActivity(config.SessionID, managedHome, func(preview *overview.ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		source := newCurrentCallerSource(config)
		configureCurrentActivityTopic(preview, source, projectRoot, a.Japanese)
		return source.Read, func() {
			source.Close()
			invalidateManagement()
		}
	}, s.publish)
}

func configureCurrentActivityTopic(preview *overview.ActivityPreview, source *currentactivity.Source, projectRoot string, japanese bool) {
	if !preview.AcceptsCurrentWorkName() {
		return
	}
	executor := activityTopicExecutor("", japanese)
	if executor.HelperPath != "" {
		source.EnableTopicProjection(projectRoot)
		preview.ConfigureTopic(executor.Summarize)
	}
}

func (s *desktopShell) configureDesktopLinkActivity(a *overview.App) {
	// Native application Hide bypasses the management window's OnHide.
	off, err := apphide.Observe(a.CloseDesktopLinkActivity)
	if err != nil {
		return
	}
	mygo.App.OnQuit(off)
	a.ConfigureDesktopLinkActivity(func(thread currentactivity.DesktopThread) (func(context.Context) currentactivity.Result, func()) {
		home, _ := os.UserHomeDir()
		source := currentactivity.NewDesktopLinkSource(thread, home)
		return source.Read, source.Close
	}, s.publish)
}

func (w *currentActivityWindow) dispose(beforeDestroy func()) {
	if w == nil || w.closed {
		return
	}
	w.closed = true
	w.stopFollowing()
	if w.offAppHide != nil {
		w.offAppHide()
		w.offAppHide = nil
	}
	w.preview.Close()
	if w.closeSource != nil {
		w.closeSource()
	}
	if beforeDestroy != nil {
		beforeDestroy()
	}
	if !w.window.IsDestroyed() {
		w.window.Destroy()
	}
}

func newCurrentActivityWindow(japanese bool, width, height int, projectRoot string, tr func(string, string) string, back func(), luna *currentLunaPilot) *currentActivityWindow {
	preview := overview.NewCurrentActivityPreview(japanese)
	w := &currentActivityWindow{preview: preview}
	w.window = mygo.NewWindow(mygo.WindowOptions{Title: tr("Current Codex · operation records", "現在のCodex・操作の記録"), Width: width, Height: height, UseContentSize: true, MinWidth: 360, MinHeight: 400, Content: ui.View(preview.View)})
	preview.Publish = func(fn func()) {
		mygo.RunOnMain(func() {
			if w.closed || w.window.IsDestroyed() {
				return
			}
			w.window.Update(func() { fn(); w.window.Invalidate() })
		})
	}
	if back != nil {
		preview.ReturnOverview = func() { w.dispose(back) }
	}
	w.window.OnFocus(func() {
		w.window.Update(func() {
			if w.canFollow() && preview.ActivateCurrent() {
				w.window.Invalidate()
			}
			w.follow()
		})
	})
	w.window.OnBlur(w.stopFollowing)
	w.window.OnHide(w.close)
	w.window.OnMinimize(w.close)
	w.window.OnClosed(w.close)
	if runtime.GOOS == "darwin" {
		// Native application Hide bypasses MyGo Window.OnHide.
		var err error
		w.offAppHide, err = apphide.Observe(w.close)
		if err != nil {
			w.close()
			return w
		}
	}
	// Caller capture and source IO follow native window setup.
	var config currentactivity.Config
	if luna == nil {
		config = resolveCurrentCaller(os.LookupEnv, os.UserHomeDir)
	} else {
		config = luna.caller
	}
	source := newCurrentCallerSource(config)
	if luna != nil {
		source.EnableLunaProjection()
		preview.ConfigureCurrentLunaTopic(luna.executor.Summarize)
	}
	configureCurrentActivityTopic(preview, source, projectRoot, japanese)
	// The owner also closes a source whose queued StartCurrent never runs.
	w.closeSource = sync.OnceFunc(source.Close)
	if w.closed {
		w.closeSource()
		return w
	}
	w.window.Update(func() { preview.StartCurrent(source.Read, w.closeSource); w.window.Invalidate() })
	w.follow()
	return w
}
