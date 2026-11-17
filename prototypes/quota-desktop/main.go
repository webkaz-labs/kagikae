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
	binary := flags.String("kae-binary", "", tr("absolute kae path; enables resident quota collection, manual CLI reads and explicit switching", "kae の絶対パス。常駐中の使用率計測、手動取得と明示的な切替を有効化"))
	render := flags.String("render", "", tr("render synthetic data to a PNG and exit", "架空データの PNG 出力と終了"))
	dark := flags.Bool("dark", false, tr("dark appearance for an offline render", "画像出力のダーク表示"))
	width := flags.Int("width", panelWidth, tr("offline render width, 360–1600", "画像の幅（360〜1600）"))
	height := flags.Int("height", panelHeight, tr("offline render height, 300–1200", "画像の高さ（300〜1200）"))
	renderView := flags.String("render-view", "overview", tr("offline view: overview or management", "画像の画面: overview または management"))
	normal := flags.Bool("window", false, tr("open a normal preview window instead of the menu bar panel", "メニューバーのパネルの代わりに通常ウィンドウで開く"))
	if err := flags.Parse(os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			flags.SetOutput(os.Stdout)
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(os.Stderr, tr("invalid prototype arguments; run with --help", "引数が正しくありません。--help で確認してください"))
		return 2
	}
	if (*renderView != "overview" && *renderView != "management") || (*renderView != "overview" && *render == "") || flags.NArg() != 0 || *width < 360 || *width > 1600 || *height < 300 || *height > 1200 {
		fmt.Fprintln(os.Stderr, tr("invalid prototype arguments", "引数が正しくありません"))
		return 2
	}
	expectedSessionID := os.Getenv("CODEX_SESSION_ID")
	callerPresent := os.Getenv("HERDR_ENV") != "" && os.Getenv("HERDR_PANE_ID") != "" && os.Getenv("HERDR_SOCKET_PATH") != ""
	a := overview.NewWithHerdrCaller(japanese, expectedSessionID, callerPresent)
	if *render != "" {
		if *binary != "" {
			fmt.Fprintln(os.Stderr, tr("render accepts synthetic data only", "画像出力は架空データのみ対応します"))
			return 2
		}
		view := a.View
		if *renderView == "management" {
			view = a.ManagementView
		}
		tt := ui.NewTesterWith(view, *width, *height, ui.TesterOptions{Dark: *dark})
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
		reader, err := overview.NewReader(*binary, runner.ReadCommand)
		if err != nil {
			fmt.Fprintln(os.Stderr, tr("kae binary must be an absolute clean path", "kae には正規化された絶対パスを指定してください"))
			return 2
		}
		a.Reader = reader
		a.Switcher, _ = overview.NewSwitcher(*binary, runner.SwitchCommand)
		collector, err := overview.NewCollector(*binary, runner.StartWatch, runner.ReadCommand)
		if err != nil {
			return 2
		}
		prefs, err := overview.DefaultCollectionPreferences()
		if err == nil {
			_ = a.ConfigureCollection(collector, prefs)
		}
	}
	defer a.Close()
	mygo.App.WhenReady(func() { startDesktop(a, *normal, tr); a.StartCollection() })
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, tr("desktop prototype could not start", "デスクトップ試作を起動できませんでした"))
		return 1
	}
	return 0
}
