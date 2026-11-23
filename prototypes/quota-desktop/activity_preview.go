package main

import (
	"fmt"
	"image/png"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func runActivityPreview(japanese bool, render string, dark bool, width, height int, helper, luna string, tr func(string, string) string) int {
	preview := overview.NewActivityPreview(japanese)
	defer preview.Close()
	if luna != "" {
		executor := topic.CodexExecutor{Binary: luna, English: !japanese}
		preview.ConfigureFictionalLunaTopic(executor.SummarizeFictional)
	}
	if helper != "" || render == "" {
		executor := activityTopicExecutor(helper, japanese)
		if executor.HelperPath != "" {
			preview.ConfigureTopic(executor.Summarize)
		}
	}
	if render != "" {
		tester := renderTester(preview.View, width, height, dark, tr("en", "ja"))
		file, err := os.Create(render)
		if err != nil {
			fmt.Fprintln(os.Stderr, tr("activity preview image could not be created", "タイムライン試作の画像を作成できませんでした"))
			return 1
		}
		err = png.Encode(file, tester.Image())
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			fmt.Fprintln(os.Stderr, tr("activity preview image could not be written", "タイムライン試作の画像を書き込めませんでした"))
			return 1
		}
		return 0
	}
	mygo.App.WhenReady(func() {
		window := mygo.NewWindow(mygo.WindowOptions{Title: tr("Activity preview · fictional data", "タイムライン試作・架空データ"), Width: width, Height: height, UseContentSize: true, MinWidth: 360, MinHeight: 400, Content: ui.View(preview.View)})
		preview.Publish = func(fn func()) {
			mygo.RunOnMain(func() {
				if window.IsDestroyed() {
					return
				}
				window.Update(func() {
					fn()
					window.Invalidate()
				})
			})
		}
		window.OnClosed(preview.Close)
	})
	if err := runNativeApp(tr("en", "ja")); err != nil {
		fmt.Fprintln(os.Stderr, tr("activity preview could not start", "タイムライン試作を起動できませんでした"))
		return 1
	}
	return 0
}
