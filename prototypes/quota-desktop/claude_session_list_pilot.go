package main

import (
	"io"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/apphide"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

func parseClaudeSessionListPilot(input io.Reader, japanese bool) *overview.ClaudeSessionListPilot {
	report, ok := readClaudeSessionList(input)
	if !ok {
		return nil
	}
	return overview.NewClaudeSessionListPilot(japanese, report)
}

func readClaudeSessionList(input io.Reader) (claudemetadata.Report, bool) {
	raw, err := io.ReadAll(io.LimitReader(input, claudemetadata.MaxInputBytes+1))
	defer clear(raw)
	if err != nil {
		return claudemetadata.Report{}, false
	}
	report, err := claudemetadata.Project(raw, time.Now())
	return report, err == nil
}

func startClaudeSessionListPilot(pilot *overview.ClaudeSessionListPilot, tr func(string, string) string) error {
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	var startupErr error
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{
			Title: tr("kagikae · Claude sessions", "kagikae: Claude セッション"),
			Width: 450, Height: 520, MinWidth: 360, MinHeight: 360,
			Hidden: true, UseContentSize: true, Content: ui.View(pilot.View),
		})
		off, err := apphide.Observe(window.Destroy)
		if err != nil {
			startupErr = err
			window.Destroy()
			mygo.App.Quit()
			return
		}
		window.OnHide(window.Destroy)
		window.OnMinimize(window.Destroy)
		window.OnClosed(func() {
			off()
			pilot.Close()
			mygo.App.Quit()
		})
		window.OnReadyToShow(window.ShowInactive)
	})
	if err := runNativeApp(tr("en", "ja")); err != nil {
		return err
	}
	return startupErr
}
