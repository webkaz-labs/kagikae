package main

import (
	"flag"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/ja"
	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/desktop/internal/overview"
	"github.com/webkaz-labs/kagikae/desktop/internal/topic"
)

func main() {
	mygo.App.SetLanguages("en", "ja")
	language := os.Getenv("KAE_LANG")
	if language == "" {
		language = mygo.App.Locale()
	}
	os.Exit(run(language))
}

func run(language string) int {
	return runDesktop(language, os.Args[1:], os.Stdin, startClaudeParentPilot)
}

var bundledKaeSHA256 string

// releaseVersion is the version a release-shaped bundle was staged with
// (native/index/build.sh --release); a local build leaves it empty.
var releaseVersion string

// buildRevision is the source revision Go recorded for this build, if any.
func buildRevision() (revision string, modified bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	return revision, modified
}

func bundledToolPath(path, home string) string {
	dirs := slices.DeleteFunc(filepath.SplitList(path), func(dir string) bool {
		return !cleanCurrentPath(dir)
	})
	if cleanCurrentPath(home) && home != "/" && !strings.ContainsRune(home, filepath.ListSeparator) {
		for _, relative := range []string{".local/bin", ".local/share/mise/shims"} {
			dir := filepath.Join(home, relative)
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}

func usesBundledKae(pin string, flags *flag.FlagSet) bool {
	use := pin != ""
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "kae-binary", "render", "render-view", "activity-demo", "activity-current", "summary-helper",
			"claude-parent-pilot", "claude-sessions-pilot", "claude-parent-observation", "claude-sessions-observation",
			"codex-desktop-link-pilot":
			use = false
		}
	})
	return use
}

func showBundledKaeFailure(tr func(string, string) string) int {
	title := tr("The bundled kae could not be verified.", "同梱の kae を検証できませんでした。")
	detail := tr("Rebuild or replace the app with a complete copy, or launch with --kae-binary and an absolute path to a trusted kae.",
		"アプリをビルドし直すか、完全なコピーに置き換えてください。信頼できる kae の絶対パスを --kae-binary に指定して起動することもできます。")
	return showStartupFailure(title, detail, tr("en", "ja"))
}

func showStartupFailure(title, detail, language string) int {
	fmt.Fprintln(os.Stderr, title, detail)
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		mygo.App.WhenReady(func() {
			mygo.Dialog.Error(title, detail)
			mygo.App.Quit()
		})
		_ = runNativeApp(language)
	}
	return 1
}

func runDesktop(language string, args []string, stdin io.Reader, startParentPilot func(*overview.App, func(string, string) string) error) int {
	japanese := strings.HasPrefix(strings.ToLower(language), "ja")
	tr := func(en, ja string) string {
		if japanese {
			return ja
		}
		return en
	}
	invalidArguments := tr("invalid arguments; run with --help", "引数が正しくありません。--help で確認してください")
	startupFailure := tr("kagikae Desktop could not start", "kagikae Desktop を起動できませんでした")
	flags := flag.NewFlagSet("quota-desktop", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	binary := flags.String("kae-binary", "", tr("absolute kae path; enables resident quota collection, manual CLI reads and explicit switching", "kae の絶対パス。常駐中の使用率計測、手動取得と明示的な切替を有効化"))
	localQuota := flags.Bool("quota-local-only", false, tr("read quota records without provider requests; requires kae-binary", "プロバイダーに問い合わせずに利用枠を表示。kae-binary が必要"))
	codexLiveFile := flags.Bool("quota-codex-live-file", false, tr("try scheduled quota requests with a matching selected isolated Codex file login after saved token expiry; requires kae-binary", "保存済みトークンの期限切れ時に、選択中の独立 Codex ファイル認証が一致すれば定期取得に使用。kae-binary が必要"))
	render := flags.String("render", "", tr("render synthetic data to a PNG and exit", "架空データの PNG 出力と終了"))
	dark := flags.Bool("dark", false, tr("dark appearance for an offline render", "画像出力のダーク表示"))
	width := flags.Int("width", panelWidth, tr("activity demo/offline render width, 360–1600", "タイムライン試作・画像の幅（360〜1600）"))
	height := flags.Int("height", panelHeight, tr("activity demo/offline render height, 300–1200", "タイムライン試作・画像の高さ（300〜1200）"))
	renderView := flags.String("render-view", "overview", tr("offline view: overview, management or settings", "画像の画面: overview、management または settings"))
	summaryHelper := flags.String("summary-helper", "", tr("absolute Apple topic helper path; activity demo only", "Apple 作業名ヘルパーの絶対パス（タイムライン試作のみ）"))
	lunaCodex := flags.String("luna-codex", "", tr("absolute Codex path with an existing file-backed ChatGPT login; fictional activity demo only", "ファイル型の ChatGPT ログインがある Codex の絶対パス（架空のタイムライン試作のみ）"))
	activityCurrent := flags.Bool("activity-current", false, tr("open current Codex saved tool records in a separate window", "現在の Codex の保存されたツールの記録を別ウィンドウで表示"))
	desktopLinkPilot := flags.Bool("codex-desktop-link-pilot", false, tr("compatibility option; require indexed interactive Codex Sessions", "互換オプション。同梱の索引ヘルパーと対話型の Codex セッション画面を要求"))
	activityProject := flags.String("activity-current-project", "", tr("absolute project root for current Codex AI task labels", "現在の Codex の AI 作業名に使うプロジェクトの絶対パス"))
	activityLunaCodex := flags.String("activity-current-luna-codex", "", tr("pinned guarded Codex executable for optional Luna summaries in the current-records window", "現在の記録で Luna を選択できるようにする、検証済みの Codex 実行ファイル"))
	activityLunaCatalog := flags.String("activity-current-luna-catalog", "", tr("pinned Luna model catalog for the guarded Codex executable", "検証済みの Codex で使う Luna モデルカタログ"))
	activityDemo := flags.Bool("activity-demo", false, tr("open a separate fictional activity preview", "架空のタイムラインを別ウィンドウで表示"))
	normal := flags.Bool("window", false, tr("open a normal preview window instead of the menu bar panel", "メニューバーのパネルの代わりに通常ウィンドウで開く"))
	shortcut := flags.String("shortcut", "", tr("global shortcut for the menu bar panel, e.g. CmdOrCtrl+Shift+Space", "メニューバーパネルを開くグローバルショートカット（例 CmdOrCtrl+Shift+Space）"))
	parentPilot := flags.Bool("claude-parent-pilot", false, tr("macOS only; open one supplied Claude session in Management (JSON descriptor on stdin)", "macOS 専用。渡された Claude セッション 1 件を管理画面で表示（標準入力の JSON）"))
	parentObservation := flags.Bool("claude-parent-observation", false, tr("macOS only; show one supplied Claude session in the connected Sessions tab (JSON descriptor on stdin)", "macOS 専用。接続済みのセッション画面に渡された Claude セッション 1 件を表示（標準入力の JSON）"))
	sessionListPilot := flags.Bool("claude-sessions-pilot", false, tr("macOS only; show a snapshot supplied as claude agents --json on stdin", "macOS 専用。標準入力で渡した claude agents --json の一覧を表示"))
	sessionListObservation := flags.Bool("claude-sessions-observation", false, tr("macOS only; show claude agents --json from stdin in Sessions; requires --kae-binary", "macOS 専用。標準入力の claude agents --json をセッション画面に表示。--kae-binary が必要"))
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			flags.SetOutput(os.Stdout)
			flags.PrintDefaults()
			return 0
		}
		fmt.Fprintln(os.Stderr, invalidArguments)
		return 2
	}
	summaryHelperSet, renderViewSet, binarySet, renderSet, activityDemoSet, activityProjectSet := false, false, false, false, false, false
	var localQuotaSet, codexLiveFileSet, sessionListPilotSet, lunaCodexSet, activityLunaSet bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "quota-local-only":
			localQuotaSet = true
		case "quota-codex-live-file":
			codexLiveFileSet = true
		case "render":
			renderSet = true
		case "activity-demo":
			activityDemoSet = true
		case "activity-current-project":
			activityProjectSet = true
		case "summary-helper":
			summaryHelperSet = true
		case "luna-codex":
			lunaCodexSet = true
		case "activity-current-luna-codex", "activity-current-luna-catalog":
			activityLunaSet = true
		case "render-view":
			renderViewSet = true
		case "kae-binary":
			binarySet = true
		case "claude-sessions-pilot":
			sessionListPilotSet = true
		}
	})
	if lunaCodexSet && (!*activityDemo || *activityCurrent || renderSet || !cleanCurrentPath(*lunaCodex)) {
		fmt.Fprintln(os.Stderr, tr("luna-codex requires an absolute path and an interactive activity demo", "luna-codex には絶対パスとタイムライン試作ウィンドウが必要です"))
		return 2
	}
	if activityLunaSet && (!*activityCurrent || runtime.GOOS != "darwin" || !cleanCurrentPath(*activityLunaCodex) ||
		!cleanCurrentPath(*activityLunaCatalog)) {
		fmt.Fprintln(os.Stderr, tr("guarded Luna requires macOS, activity-current, and absolute executable and catalog paths", "Luna の試用には macOS、activity-current、実行ファイルとカタログの絶対パスが必要です"))
		return 2
	}
	desktopLinksAvailable := runtime.GOOS == "darwin" && currentactivity.BundledIndexEnabled()
	if *desktopLinkPilot && (!desktopLinksAvailable ||
		*activityCurrent || activityDemoSet || *parentPilot || sessionListPilotSet || renderSet) {
		fmt.Fprintln(os.Stderr, tr("The Codex desktop link pilot requires macOS, a bundled index helper, and interactive Management.", "Codex デスクトップのリンク試用には、macOS、同梱のインデックスヘルパー、管理画面が必要です。"))
		return 2
	}
	if sessionListPilotSet {
		if !*sessionListPilot || runtime.GOOS != "darwin" || flags.NFlag() != 1 || flags.NArg() != 0 || !pilotInputAvailable(stdin) {
			fmt.Fprintln(os.Stderr, invalidArguments)
			return 2
		}
		pilot := parseClaudeSessionListPilot(stdin, japanese)
		if pilot == nil {
			fmt.Fprintln(os.Stderr, tr("invalid Claude session list on stdin", "標準入力の Claude セッション一覧が正しくありません"))
			return 2
		}
		defer pilot.Close()
		if err := startClaudeSessionListPilot(pilot, tr); err != nil {
			fmt.Fprintln(os.Stderr, startupFailure)
			return 1
		}
		return 0
	}
	if *parentPilot {
		if flags.NFlag() != 1 || flags.NArg() != 0 || !pilotInputAvailable(stdin) {
			fmt.Fprintln(os.Stderr, invalidArguments)
			return 2
		}
		a := parseClaudeParentPilot(stdin, japanese)
		if a == nil {
			fmt.Fprintln(os.Stderr, invalidArguments)
			return 2
		}
		defer a.Close()
		if err := startParentPilot(a, tr); err != nil {
			fmt.Fprintln(os.Stderr, startupFailure)
			return 1
		}
		return 0
	}
	if !slices.Contains([]string{"overview", "management", "settings"}, *renderView) || (*renderView != "overview" && *render == "") || flags.NArg() != 0 || *width < 360 || *width > 1600 || *height < 300 || *height > 1200 {
		fmt.Fprintln(os.Stderr, invalidArguments)
		return 2
	}
	if (*parentObservation || *sessionListObservation) && (runtime.GOOS != "darwin" || *binary == "" || *activityCurrent || activityDemoSet || summaryHelperSet || renderSet || renderViewSet || !pilotInputAvailable(stdin)) {
		if *parentObservation {
			fmt.Fprintln(os.Stderr, tr("claude-parent-observation requires a CLI-connected macOS overview and a descriptor on stdin", "claude-parent-observation には macOS の CLI 接続済み利用枠画面と標準入力の記述子が必要です"))
		} else {
			fmt.Fprintln(os.Stderr, tr("claude-sessions-observation requires a CLI-connected macOS overview and a session list on stdin", "claude-sessions-observation には macOS の CLI 接続済み利用枠画面と標準入力のセッション一覧が必要です"))
		}
		return 2
	}
	if localQuotaSet && codexLiveFileSet {
		fmt.Fprintln(os.Stderr, tr("quota-codex-live-file cannot be combined with quota-local-only", "quota-codex-live-file と quota-local-only は併用できません"))
		return 2
	}
	var checkKae func(string) error
	bundled := usesBundledKae(bundledKaeSHA256, flags)
	var bundledRoots []string
	if bundled {
		path, check, err := resolveBundledKae(bundledKaeSHA256)
		if err != nil {
			return showBundledKaeFailure(tr)
		}
		*binary, checkKae = path, check
		bundledRoots, err = bundledKaeRoots(path)
		if err != nil || applyBundledKaeRoots(bundledRoots) != nil {
			return showStartupFailure(
				tr("The app's XDG paths are invalid.", "アプリの XDG パスが正しくありません。"),
				tr("Reinstall the app with mise run install.", "mise run install でアプリを入れ直してください。"),
				tr("en", "ja"),
			)
		}
		home, _ := os.UserHomeDir()
		if err := os.Setenv("PATH", bundledToolPath(os.Getenv("PATH"), home)); err != nil {
			fmt.Fprintln(os.Stderr, tr("Could not configure the search path for installed tools.", "インストール済みツールを探すパスを設定できませんでした。"))
			return 1
		}
	}
	if *localQuota && *binary == "" {
		fmt.Fprintln(os.Stderr, tr("quota-local-only requires kae-binary", "quota-local-only には kae-binary が必要です"))
		return 2
	}
	if *codexLiveFile {
		if *binary == "" {
			fmt.Fprintln(os.Stderr, tr("quota-codex-live-file requires kae-binary", "quota-codex-live-file には kae-binary が必要です"))
			return 2
		}
		if *activityCurrent || activityDemoSet || renderSet || renderViewSet {
			fmt.Fprintln(os.Stderr, tr("quota-codex-live-file requires a CLI-connected overview", "quota-codex-live-file には CLI 接続の利用枠画面が必要です"))
			return 2
		}
	}
	if *activityCurrent && (activityDemoSet || binarySet || renderSet || renderViewSet || summaryHelperSet) {
		fmt.Fprintln(os.Stderr, tr("activity-current cannot use activity-demo, kae-binary, render, render-view or summary-helper", "activity-current と activity-demo・kae-binary・render・render-view・summary-helper は併用できません"))
		return 2
	}
	if activityProjectSet && (activityDemoSet || renderSet || renderViewSet || summaryHelperSet ||
		*activityProject == "/" || strings.ContainsRune(*activityProject, '\\') || !cleanCurrentPath(*activityProject)) {
		fmt.Fprintln(os.Stderr, tr("activity-current-project requires an absolute clean project path and a current-Codex window; run with --help", "activity-current-project には正規化されたプロジェクトの絶対パスと現在の Codex の画面が必要です。--help で確認してください"))
		return 2
	}
	if *activityCurrent {
		var luna *currentLunaPilot
		if activityLunaSet {
			config := resolveCurrentCaller(os.LookupEnv, os.UserHomeDir)
			if config.SessionID == "" {
				fmt.Fprintln(os.Stderr, tr("guarded Luna requires a verified current Codex caller", "Luna の試用には現在の Codex セッションを確認できる起動環境が必要です"))
				return 2
			}
			executor, err := topic.NewGuardedLunaExecutor(*activityLunaCodex, filepath.Join(config.Store, "auth.json"), *activityLunaCatalog, !japanese)
			if err != nil {
				fmt.Fprintln(os.Stderr, tr("this build cannot load the guarded Luna executable", "このビルドでは検証済みの Luna 実行ファイルを使用できません"))
				return 2
			}
			luna = &currentLunaPilot{caller: config, executor: executor}
		}
		return runCurrentActivityPreview(japanese, *width, *height, *activityProject, tr, luna)
	}
	if summaryHelperSet && (*summaryHelper == "" || !*activityDemo || !filepath.IsAbs(*summaryHelper) || filepath.Clean(*summaryHelper) != *summaryHelper || strings.IndexFunc(*summaryHelper, unicode.IsControl) >= 0) {
		fmt.Fprintln(os.Stderr, tr("summary-helper requires an absolute clean path and activity-demo; run with --help", "summary-helper には正規化された絶対パスと activity-demo が必要です。--help で確認してください"))
		return 2
	}
	if *activityDemo {

		if binarySet || renderViewSet {
			fmt.Fprintln(os.Stderr, tr("activity demo cannot use a CLI binary or render-view; run with --help", "タイムライン試作と CLI 接続・render-view は併用できません。--help で確認してください"))
			return 2
		}
		return runActivityPreview(japanese, *render, *dark, *width, *height, *summaryHelper, *lunaCodex, tr)
	}
	expectedSessionID := os.Getenv("CODEX_SESSION_ID")
	callerPresent := os.Getenv("HERDR_ENV") != "" && os.Getenv("HERDR_PANE_ID") != "" && os.Getenv("HERDR_SOCKET_PATH") != ""
	a := overview.NewWithHerdrCaller(japanese, expectedSessionID, callerPresent)
	revision, modified := buildRevision()
	a.ConfigureAppVersion(releaseVersion, revision, modified)
	if *render != "" {
		if *binary != "" {
			fmt.Fprintln(os.Stderr, tr("render accepts synthetic data only", "画像出力は架空データのみ対応します"))
			return 2
		}
		tt := renderTester(offlineRenderView(a, *renderView), *width, *height, *dark, tr("en", "ja"))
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
	var callerActivity currentactivity.Config
	if *binary != "" {
		if err := configureKaeOverview(a, *binary, checkKae, *localQuota); err != nil {
			fmt.Fprintln(os.Stderr, tr("kae binary must be an absolute clean path", "kae には正規化された絶対パスを指定してください"))
			return 2
		}
		if bundled {
			home, _ := os.UserHomeDir()
			path, check := stableKae(home, bundledKaeSHA256)
			a.ConfigurePersistentKae(path, check, bundledRoots)
		}
		handoff := a.QuotaHandoff()
		switch {
		case *parentObservation && *sessionListObservation:
			if !configureClaudeSessionsAndParent(stdin, a) {
				fmt.Fprintln(os.Stderr, tr("expected a Claude observation object with parent and sessions on stdin", "標準入力に parent と sessions を含む Claude 観測情報のオブジェクトが必要です"))
				return 2
			}
		case *parentObservation:
			if !configureClaudeParentPilot(stdin, a) {
				fmt.Fprintln(os.Stderr, tr("invalid Claude observation on stdin", "標準入力の Claude 観測情報が正しくありません"))
				return 2
			}
		case *sessionListObservation:
			report, ok := readClaudeSessionList(stdin)
			if !ok {
				fmt.Fprintln(os.Stderr, tr("invalid Claude session list on stdin", "標準入力の Claude セッション一覧が正しくありません"))
				return 2
			}
			a.ConfigureClaudeSessionSnapshot(report)
		}
		var collector *overview.Collector
		var err error
		if *localQuota {
			collector, err = overview.NewLocalCollector(*binary, handoff.StartLocalOverviewWatch, handoff.ReadWithoutQuotaHandoff)
		} else {
			collector, err = overview.NewConnectedCollector(*binary, handoff, handoff.ReadWithoutQuotaHandoff, *codexLiveFile)
		}
		if err != nil {
			return 2
		}
		prefs, _ := overview.DefaultCollectionPreferences()
		_ = a.ConfigureCollection(collector, prefs)
		callerActivity = resolveCurrentCaller(os.LookupEnv, os.UserHomeDir)
	}
	defer a.Close()
	if runtime.GOOS == "darwin" && !*normal {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	mygo.App.WhenReady(func() {
		s := startDesktop(a, *normal, *activityProject, tr)
		s.configureCallerActivity(a, callerActivity, *activityProject)
		if desktopLinksAvailable {
			s.configureDesktopLinkActivity(a)
		}
		s.registerShortcut(a, *shortcut, tr)
		a.StartOverview()
		if ready := os.Getenv("KAE_DESKTOP_INSTALL_READY"); bundled && s.tray != nil && ready != "" {
			if err := signalMenuBarReady(ready); err != nil {
				fmt.Fprintln(os.Stderr, tr("Could not confirm menu bar startup.", "メニューバーの起動を確認できませんでした。"))
			}
		}
		if *binary != "" {
			s.scheduleInitialOverviewFallback(a)
		}
	})
	if err := runNativeApp(tr("en", "ja")); err != nil {
		fmt.Fprintln(os.Stderr, startupFailure)
		return 1
	}
	return 0
}

func pilotInputAvailable(input io.Reader) bool {
	if file, ok := input.(*os.File); ok {
		info, err := file.Stat()
		return err == nil && info.Mode()&os.ModeCharDevice == 0
	}
	return input != nil
}

// offlineRenderView is the view an offline render of name draws.
func offlineRenderView(a *overview.App, name string) func(*ui.Context) {
	switch name {
	case "management":
		return a.ManagementView
	case "settings":
		a.ShowManagementSettings()
		return a.ManagementView
	}
	return a.View
}

func renderTester(view func(*ui.Context), width, height int, dark bool, language string) *ui.Tester {
	tester := ui.NewTesterWith(view, width, height, ui.TesterOptions{Dark: dark})
	tester.SetLocale(language)
	return tester
}

func runNativeApp(language string) error {
	if os.Getenv("KAE_LANG") != "" {
		// MYGO_LOCALE selects this launch's override before the ready callbacks run.
		if err := os.Setenv("MYGO_LOCALE", language); err != nil {
			return err
		}
	}
	return mygo.App.Run()
}
