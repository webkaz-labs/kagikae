package main

import (
	"flag"
	"fmt"
	"image/png"
	"io"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func main() { os.Exit(run()) }
func run() int {
	japanese := strings.HasPrefix(strings.ToLower(os.Getenv("KAE_LANG")), "ja")
	tr := func(en, ja string) string {
		if japanese {
			return ja
		}
		return en
	}
	flags := flag.NewFlagSet("quota-desktop", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	binary := flags.String("kae-binary", "", tr("absolute kae path; enables a manual CLI read", "kae の絶対パス。手動取得ボタンの有効化"))
	render := flags.String("render", "", tr("render synthetic data to a PNG and exit", "架空データの PNG 出力と終了"))
	dark := flags.Bool("dark", false, tr("dark appearance for an offline render", "画像出力のダーク表示"))
	width := flags.Int("width", 1100, tr("offline render width, 480–1600", "画像の幅（480〜1600）"))
	if err := flags.Parse(os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			flags.SetOutput(os.Stdout)
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(os.Stderr, tr("invalid prototype arguments; run with --help", "引数が正しくありません。--help で確認してください"))
		return 2
	}
	if flags.NArg() != 0 || *width < 480 || *width > 1600 {
		fmt.Fprintln(os.Stderr, tr("invalid prototype arguments", "引数が正しくありません"))
		return 2
	}
	a := overview.New(japanese)
	if *render != "" {
		if *binary != "" {
			fmt.Fprintln(os.Stderr, tr("render accepts synthetic data only", "画像出力は架空データのみ対応します"))
			return 2
		}
		tt := ui.NewTesterWith(a.View, *width, 850, ui.TesterOptions{Dark: *dark})
		f, err := os.Create(*render)
		if err != nil {
			fmt.Fprintln(os.Stderr, tr("image could not be created", "画像ファイルを作成できませんでした"))
			return 1
		}
		err = png.Encode(f, tt.Image())
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			fmt.Fprintln(os.Stderr, tr("image could not be written", "画像を書き込めませんでした"))
			return 1
		}
		return 0
	}
	if *binary != "" {
		source, err := overview.Live(*binary, runner.Command)
		if err != nil {
			fmt.Fprintln(os.Stderr, tr("kae binary must be an absolute clean path", "kae には正規化された絶対パスを指定してください"))
			return 2
		}
		a.LiveSource = source
	}
	mygo.App.WhenReady(func() {
		a.ThemeChanged = func(index int) {
			sources := []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}
			mygo.Theme.SetSource(sources[index])
		}
		win := mygo.NewWindow(mygo.WindowOptions{Title: tr("kagikae · Subscription overview", "kagikae: サブスクリプション概要"), Width: 1100, Height: 850, MinWidth: 560, MinHeight: 600, Content: ui.View(a.View)})
		a.Publish = win.Update
		win.OnClosed(a.Close)
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, tr("desktop prototype could not start", "デスクトップ試作を起動できませんでした"))
		return 1
	}
	return 0
}
