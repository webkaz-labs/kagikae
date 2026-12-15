package overview

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// renderPolishSizes writes the view at the widths and text sizes the screens
// are checked at, when KAE_POLISH_RENDER_DIR names a directory. prepare puts
// each fresh view in the state to draw.
func renderPolishSizes(t *testing.T, name string, view func(*ui.Context), prepare func(*ui.Tester)) {
	t.Helper()
	directory := os.Getenv("KAE_POLISH_RENDER_DIR")
	if directory == "" {
		return
	}
	for _, size := range []struct {
		width int
		scale float32
	}{{820, 1}, {450, 1}, {360, 1}, {450, 1.5}} {
		tester := ui.NewTesterWith(view, size.width, 900, ui.TesterOptions{Preferences: ui.Preferences{TextScale: size.scale}})
		if prepare != nil {
			prepare(tester)
		}
		tester.Frame()
		writeTestPNG(t, directory, name+"-"+strconv.Itoa(size.width)+"-"+strconv.FormatFloat(float64(size.scale), 'f', -1, 32), tester.Image())
	}
}

// polishLabels picks the English or the Japanese literal of a check.
func polishLabels(en, ja string, japanese bool) string {
	if japanese {
		return ja
	}
	return en
}

func TestGlobalSwitchPanelNamesItsTarget(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a, _ := managementNavigationFixture(t)
		a.Japanese = japanese
		a.Manage = func() {}
		a.ReturnOverview = func() {}
		a.Publish = func(func()) { t.Fatal("layout started a worker") }
		a.Collector = &Collector{}
		a.collectionEnabled = true
		a.collectionState = "collecting"
		a.accountObservedAt = testNow
		a.requestManagementFor(managementAccount, "codex/side", "detail-manage")
		view := ui.NewTester(a.ManagementView, 820, 650)
		title := polishLabels("Switch globally to codex / side", "codex / side を全体に切り替える", japanese)
		if _, ok := view.AccessByRole(ui.RoleGroup, title); !ok {
			t.Fatalf("japanese=%v: no switch panel named %q: %v", japanese, title, view.Texts())
		}
		if view.HasText(polishLabels("Switch account globally", "全体のアカウント切替", japanese)) {
			t.Fatal("the plain title stayed beside the named one")
		}
		renderPolishSizes(t, "switch-title-"+polishLabels("en", "ja", japanese), a.ManagementView, nil)
	}
}

func TestBatchReloginDemoSelectsFromTheAccountStateTable(t *testing.T) {
	a0 := testApp()
	a0.managementSection = managementAccount
	for _, tc := range []struct {
		width  int
		scale  float32
		header bool
	}{{820, 1, true}, {450, 1.5, false}, {360, 1, false}} {
		a := testApp()
		a.managementSection = managementAccount
		view := ui.NewTesterWith(a.ManagementView, tc.width, 900, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
		if err := view.Click("Try batch re-login"); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
		for _, want := range []string{"claude / main", "claude / side", "codex / side", "Deadline", "No expiry warning", "Expiring", "Re-login needed", "Select at least one account to review."} {
			if !view.HasText(want) {
				t.Fatalf("%d: batch selection omitted %q: %v", tc.width, want, view.Texts())
			}
		}
		if tc.header != view.HasText("Credential status") {
			t.Fatalf("%d: column title shown=%v, want %v", tc.width, !tc.header, tc.header)
		}
		if button, ok := view.AccessByRole(ui.RoleButton, "Review selected accounts"); !ok || !button.Disabled ||
			!strings.Contains(button.Description, "Select at least one account to review.") {
			t.Fatal("the disabled review button does not say why", button)
		}
		if err := view.Click("claude / side"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if view.HasText("Select at least one account to review.") {
			t.Fatal("the reason stayed after an account was selected")
		}
	}
	renderPolishSizes(t, "batch-selection-en", a0.ManagementView, func(view *ui.Tester) {
		if a0.managementBatchRelogin != nil {
			return // the app keeps the demo open and "claude / side" selected
		}
		if err := view.Click("Try batch re-login"); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
		if err := view.Click("claude / side"); err != nil {
			t.Fatal(err)
		}
	})
	a := New(true)
	a.managementSection = managementAccount
	view := ui.NewTester(a.ManagementView, 820, 900)
	if err := view.Click("一括再ログインを試す"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	for _, want := range []string{"認証の状態", "期限", "確認するアカウントを 1 件以上選んでください。"} {
		if !view.HasText(want) {
			t.Fatalf("Japanese batch selection omitted %q: %v", want, view.Texts())
		}
	}
	renderPolishSizes(t, "batch-selection-ja", a.ManagementView, func(view *ui.Tester) {
		if a.managementBatchRelogin != nil {
			return
		}
		if err := view.Click("一括再ログインを試す"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestClaudeSessionListReadsAsOneLineAndNamesWhyItCannotRead(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{}, errRead
		})
		a.Japanese = japanese
		a.ManagementAccount = "claude/main"
		a.setManagementTool("claude")
		a.setManagementSection(managementTool)
		view := ui.NewTester(a.ManagementView, 820, 700)
		heading := polishLabels("Existing sessions", "起動済みセッション", japanese)
		hint := polishLabels("Reads the sessions Claude Code lists as running in the real home. The actual login is unknown.",
			"実ホームで Claude Code が起動中として記録しているセッションを取得します。実際のログイン先は不明です。", japanese)
		notes := polishLabels("Read notes", "取得の前提", japanese)
		body := polishLabels("No statusline is needed. The coverage of the source is unknown.", "statusline の設定は不要です。取得対象の範囲は不明です。", japanese)
		reason := polishLabels("The CLI is not connected, so sessions cannot be read.", "CLI に接続していないため取得できません。", japanese)
		for _, want := range []string{heading, hint, notes, reason} {
			if !view.HasText(want) {
				t.Fatalf("japanese=%v: Claude session list omitted %q: %v", japanese, want, view.Texts())
			}
		}
		if view.HasText(body) {
			t.Fatal("the note is open before it is asked for")
		}
		if err := view.Click(notes); err != nil {
			t.Fatal(err)
		}
		if !view.HasText(body) {
			t.Fatal("the note did not open")
		}
		a.claudeSessionsNotesOpen = false
		renderPolishSizes(t, "claude-sessions-"+polishLabels("en", "ja", japanese), a.ManagementView, nil)
	}
}

func TestCodexSessionListLine(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{}, errRead
		})
		a.Japanese = japanese
		work := "/fixture/side-project"
		a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: new(bool), Sessions: []sessionRow{
			{ThreadID: "thread-idle", Status: "idle", ActiveFlags: []string{}, CWD: &work},
			{ThreadID: "thread-main", Status: "active", ActiveFlags: []string{"waiting_on_approval"}, CWD: &work},
			{ThreadID: "thread-alt", Status: "active", ActiveFlags: []string{}},
		}}
		a.setManagementTool("codex")
		a.setManagementSection(managementTool)
		view := ui.NewTester(a.ManagementView, 820, 900)
		state := polishLabels("Sessions observed", "観測済み", japanese)
		stateBounds, ok := view.Find(state)
		var timeBounds ui.Rect
		timeOK := false
		for _, node := range view.AccessAll() {
			if strings.HasPrefix(node.Name, polishLabels("Observed ", "観測時刻 ", japanese)) {
				timeBounds, timeOK = node.Bounds, true
			}
		}
		if !ok || !timeOK || stateBounds.Y != timeBounds.Y && (stateBounds.Y+stateBounds.H < timeBounds.Y || timeBounds.Y+timeBounds.H < stateBounds.Y) {
			t.Fatalf("japanese=%v: state and observation time are not on one line: %+v %+v", japanese, stateBounds, timeBounds)
		}
		var names []string
		for _, node := range view.AccessAll() {
			if node.Role == ui.RoleButton && slices.Contains([]string{"side-project / thread-idle", "side-project / thread-main", polishLabels("Working directory unknown", "作業ディレクトリ不明", japanese) + " / thread-alt"}, node.Name) {
				names = append(names, node.Name)
				if node.Name == "side-project / thread-main" && strings.Count(node.Description, "thread-main") != 0 {
					t.Fatalf("the thread ID is repeated in the description: %q", node.Description)
				}
			}
		}
		want := []string{"side-project / thread-main", "side-project / thread-idle", polishLabels("Working directory unknown", "作業ディレクトリ不明", japanese) + " / thread-alt"}
		if !slices.Equal(names, want) {
			t.Fatalf("japanese=%v: rows %v, want the waiting row first then the rest in order: %v", japanese, names, want)
		}
		for _, want := range []string{
			polishLabels("How to read this list", "この一覧の読み方", japanese),
			polishLabels("Not filtered", "絞り込みなし", japanese),
			polishLabels("Login unknown", "ログイン先は不明", japanese),
		} {
			if !view.HasText(want) {
				t.Fatalf("japanese=%v: list omitted %q: %v", japanese, want, view.Texts())
			}
		}
		connection := polishLabels("Scope and connection", "取得範囲と接続", japanese)
		if !view.HasText(connection) || view.HasText(a.text("sessionsConnection")) {
			t.Fatal("the connection supplement is not folded under its name")
		}
		renderPolishSizes(t, "codex-sessions-"+polishLabels("en", "ja", japanese), a.ManagementView, nil)
	}
}
