package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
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

func runCurrentActivityPreview(japanese bool, width, height int, tr func(string, string) string) int {
	preview := overview.NewCurrentActivityPreview(japanese)
	defer preview.Close()
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{Title: tr("Current Codex · operation records", "現在のCodex・操作の記録"), Width: width, Height: height, UseContentSize: true, MinWidth: 360, MinHeight: 400, Content: ui.View(preview.View)})
		preview.Publish = func(fn func()) {
			mygo.RunOnMain(func() {
				if window.IsDestroyed() {
					return
				}
				window.Update(func() { fn(); window.Invalidate() })
			})
		}
		window.OnFocus(func() { window.Update(func() { preview.ActivateCurrent(); window.Invalidate() }) })
		window.OnClosed(preview.Close)
		// The visible native window precedes caller capture and automatic source IO.
		config := resolveCurrentCaller(os.LookupEnv, os.UserHomeDir)
		source := currentactivity.New(config)
		window.Update(func() { preview.StartCurrent(source.Read, source.Close); window.Invalidate() })
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, tr("current activity preview could not start", "現在の操作の記録を起動できませんでした"))
		return 1
	}
	return 0
}
