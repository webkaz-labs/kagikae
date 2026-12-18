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

// renderAtSizes writes the view at the widths and text sizes the screens
// are checked at, when KAE_POLISH_RENDER_DIR names a directory. prepare puts
// each fresh view in the state to draw.
func renderAtSizes(t *testing.T, name string, view func(*ui.Context), prepare func(*ui.Tester)) {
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

// langText picks the English or the Japanese literal of a check.
func langText(en, ja string, japanese bool) string {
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
		title := langText("Switch globally to codex / side", "codex / side を全体に切り替える", japanese)
		if _, ok := view.AccessByRole(ui.RoleGroup, title); !ok {
			t.Fatalf("japanese=%v: no switch panel named %q: %v", japanese, title, view.Texts())
		}
		if view.HasText(langText("Switch account globally", "全体のアカウント切替", japanese)) {
			t.Fatal("the plain title stayed beside the named one")
		}
		renderAtSizes(t, "switch-title-"+langText("en", "ja", japanese), a.ManagementView, nil)
		// While an operation runs, and once it has a result, the title does not
		// follow the selection.
		plain := langText("Switch account globally", "全体のアカウント切替", japanese)
		for _, state := range []struct {
			name     string
			applying bool
			result   *switchOutcome
		}{{"applying", true, nil}, {"result", false, &switchOutcome{}}} {
			a.switchApplying, a.switchResult = state.applying, state.result
			view.Frame()
			if _, named := view.AccessByRole(ui.RoleGroup, title); named || !view.HasText(plain) {
				t.Fatalf("japanese=%v %s: the title must be the plain one: %v", japanese, state.name, view.Texts())
			}
		}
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
		// A press on the row beside its check box checks it, once.
		box, ok := view.AccessByRole(ui.RoleCheckBox, "codex / side")
		if !ok || box.Checked {
			t.Fatalf("%d: codex / side check box %+v", tc.width, box)
		}
		view.ClickAt(box.Bounds.X+box.Bounds.W+40, box.Bounds.Y+box.Bounds.H/2)
		view.Frame()
		if box, _ = view.AccessByRole(ui.RoleCheckBox, "codex / side"); !box.Checked {
			t.Fatalf("%d: a press on the row left codex / side unchecked", tc.width)
		}
	}
	renderAtSizes(t, "batch-selection-en", a0.ManagementView, func(view *ui.Tester) {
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
	renderAtSizes(t, "batch-selection-ja", a.ManagementView, func(view *ui.Tester) {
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
		a.Publish = func(func()) {}
		a.ManagementAccount = "claude/main"
		a.setSessionTool("claude")
		a.setManagementSection(managementSessions)
		view := ui.NewTester(a.ManagementView, 820, 700)
		heading := langText("Existing sessions", "起動済みセッション", japanese)
		hint := langText("Reads the sessions Claude Code lists as running in the real home. The actual login is unknown.",
			"実ホームで Claude Code が起動中として記録しているセッションを取得します。実際のログイン先は不明です。", japanese)
		notes := langText("About this read", "取得の前提", japanese)
		body := langText("No statusline is needed. The coverage of the source is unknown.", "statusline の設定は不要です。取得対象の範囲は不明です。", japanese)
		reason := langText("An operation is running. Read after it finishes.", "別の操作を実行中です。終わってから取得してください。", japanese)
		read := a.text("claudeSessionsRead")
		for _, want := range []string{heading, hint, notes} {
			if !view.HasText(want) {
				t.Fatalf("japanese=%v: Claude session list omitted %q: %v", japanese, want, view.Texts())
			}
		}
		if button, ok := view.AccessByRole(ui.RoleButton, read); !ok || button.Disabled || view.HasText(reason) {
			t.Fatal("an idle app must offer the read without a reason", button)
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
		// An operation that is running blocks the read, and the reason stays
		// after a failed read.
		a.switchApplying = true
		for _, failed := range []bool{false, true} {
			a.claudeLive.failed = failed
			view.Frame()
			button, ok := view.AccessByRole(ui.RoleButton, read)
			if !ok || !button.Disabled || !strings.Contains(button.Description, reason) || !view.HasText(reason) {
				t.Fatalf("japanese=%v failed=%v: the blocked read does not say why: %+v %v", japanese, failed, button, view.Texts())
			}
			if failed != view.HasText(a.text("claudeSessionsReadFailed")) {
				t.Fatal("the failure text does not follow the failure")
			}
		}
		a.claudeLive.failed = false
		renderAtSizes(t, "claude-sessions-running-"+langText("en", "ja", japanese), a.ManagementView, nil)
	}
}

func TestCodexSessionListLineAndReadReason(t *testing.T) {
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
		a.setSessionTool("codex")
		a.setManagementSection(managementSessions)
		view := ui.NewTester(a.ManagementView, 820, 900)
		state := langText("Sessions observed", "観測済み", japanese)
		stateBounds, ok := view.Find(state)
		var timeBounds ui.Rect
		timeOK := false
		for _, node := range view.AccessAll() {
			if strings.HasPrefix(node.Name, langText("Observed ", "観測時刻 ", japanese)) {
				timeBounds, timeOK = node.Bounds, true
			}
		}
		if !ok || !timeOK || stateBounds.Y != timeBounds.Y && (stateBounds.Y+stateBounds.H < timeBounds.Y || timeBounds.Y+timeBounds.H < stateBounds.Y) {
			t.Fatalf("japanese=%v: state and observation time are not on one line: %+v %+v", japanese, stateBounds, timeBounds)
		}
		unknown := langText("Working directory unknown", "作業ディレクトリ不明", japanese)
		var names []string
		for _, node := range view.AccessAll() {
			if node.Role == ui.RoleButton && slices.Contains([]string{"side-project / thread-idle", "side-project / thread-main", unknown + " / thread-alt"}, node.Name) {
				names = append(names, node.Name)
				if node.Name == "side-project / thread-main" && strings.Contains(node.Description, "thread-main") {
					t.Fatalf("the thread ID is repeated in the description: %q", node.Description)
				}
			}
		}
		want := []string{"side-project / thread-main", "side-project / thread-idle", unknown + " / thread-alt"}
		if !slices.Equal(names, want) {
			t.Fatalf("japanese=%v: rows %v, want the waiting row first then the rest in order: %v", japanese, names, want)
		}
		for _, want := range []string{
			langText("How to read this list", "この一覧の読み方", japanese),
			langText("Not filtered", "絞り込みなし", japanese),
			langText("Login unknown", "ログイン先は不明", japanese),
		} {
			if !view.HasText(want) {
				t.Fatalf("japanese=%v: list omitted %q: %v", japanese, want, view.Texts())
			}
		}
		connection := langText("Scope and connection", "取得範囲と接続", japanese)
		if !view.HasText(connection) || view.HasText(a.text("sessionsConnection")) {
			t.Fatal("the connection supplement is not folded under its name")
		}
		actions := langText("Source: Real-home managed server (change or refresh)", "取得元: 実ホームの管理サーバー（選択と再取得）", japanese)
		if !view.HasText(actions) {
			t.Fatalf("japanese=%v: the actions disclosure lost its source name: %v", japanese, view.Texts())
		}
		renderAtSizes(t, "codex-sessions-"+langText("en", "ja", japanese), a.ManagementView, nil)

		// A running operation, and a collection that is refreshing, each block
		// the read and say so; the connection notice stays in the description.
		if err := view.Click(actions); err != nil {
			t.Fatal(err)
		}
		reason := langText("An operation is running. Read after it finishes.", "別の操作を実行中です。終わってから取得してください。", japanese)
		notice := langText("Codex initialization may use the network or reload or refresh authentication.", "初期化時に通信や認証の再読み込み・リフレッシュが発生する場合があります。", japanese)
		reread := a.text("sessionsRead")
		for _, state := range []struct {
			name                 string
			applying, collecting bool
		}{{"operation", true, false}, {"collection", false, true}} {
			a.switchApplying, a.collectionBusy = state.applying, state.collecting
			view.Frame()
			button, ok := view.AccessByRole(ui.RoleButton, reread)
			if !ok || !button.Disabled || !strings.Contains(button.Description, reason) || !strings.Contains(button.Description, notice) || !view.HasText(reason) {
				t.Fatalf("japanese=%v %s: the blocked read does not say why: %+v", japanese, state.name, button)
			}
		}
		renderAtSizes(t, "codex-sessions-running-"+langText("en", "ja", japanese), a.ManagementView, nil)
	}
}

// sharesLine reports whether two parts overlap vertically.
func sharesLine(a, b ui.Rect) bool { return a.Y < b.Y+b.H && b.Y < a.Y+a.H }

func TestTableCardTitlesSitBesideTheirValuesWhenThereIsRoom(t *testing.T) {
	for _, tc := range []struct {
		width  int
		scale  float32
		beside bool
	}{{450, 1, true}, {360, 1, false}, {450, 1.5, false}} {
		a := accountsTableApp(t)
		a.Japanese = true
		a.ManagementAccount = "codex/side" // keeps the global word out of the inspector
		view := ui.NewTesterWith(a.ManagementView, tc.width, 2600, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
		title, hasTitle := view.Find("全体での選択")
		value, hasValue := view.Find("全体で有効")
		if !hasTitle || !hasValue {
			t.Fatalf("%d@%g: the global card lacks its title or value: %v", tc.width, tc.scale, view.Texts())
		}
		if beside := sharesLine(title, value) && title.X+title.W <= value.X; beside != tc.beside {
			t.Fatalf("%d@%g: title beside value = %v, want %v: %+v %+v", tc.width, tc.scale, beside, tc.beside, title, value)
		}
		if !tc.beside && title.Y+title.H > value.Y {
			t.Fatalf("%d@%g: the title is not above its value: %+v %+v", tc.width, tc.scale, title, value)
		}
	}
}

func TestAccountsTableRowsCenterWordsAndActions(t *testing.T) {
	a := accountsTableApp(t)
	// Beside the details, a row leads with its account and keeps its actions
	// at the end of that line.
	split := ui.NewTester(a.ManagementView, 820, 2200)
	account, hasAccount := split.AccessByRole(ui.RoleButton, "claude side")
	key, hasKey := split.AccessByRole(ui.RoleButton, a.text("accountReloginOpen")+" · claude side")
	if !hasAccount || !hasKey || !sharesLine(account.Bounds, key.Bounds) || key.Bounds.X < account.Bounds.X+account.Bounds.W {
		t.Fatal("the row beside the details does not lead with its account and actions", account.Bounds, key.Bounds)
	}
	view := ui.NewTester(a.ManagementView, 700, 2200)
	word, hasWord := view.Find(a.text("rowReloginNeeded"))
	action, hasAction := view.AccessByRole(ui.RoleButton, a.text("accountReloginOpen")+" · claude side")
	if !hasWord || !hasAction {
		t.Fatal("the claude / side row lacks its word or re-login action", view.Texts())
	}
	if delta := (word.Y + word.H/2) - (action.Bounds.Y + action.Bounds.H/2); delta < -1.5 || delta > 1.5 {
		t.Fatalf("the word and the action are not on one middle line: %+v %+v", word, action.Bounds)
	}
}

func TestToolDirectoriesHeadingLineHoldsRefreshAndLocationsOmitEmptyLines(t *testing.T) {
	for _, width := range []int{450, 820} {
		a, _ := managementNavigationFixture(t)
		a.Publish = func(func()) {}
		a.management.Places[1].Source = "fragment"
		a.setManagementSection(managementSettings)
		a.managementToolDetailsOpen = true
		view := ui.NewTester(a.ManagementView, width, 1200)
		heading, hasHeading := view.AccessByRole(ui.RoleHeading, a.text("directories"))
		// Settings also refreshes kae's location; take the refresh on this
		// heading's line.
		var refresh ui.AccessInfo
		hasRefresh := false
		for _, node := range view.AccessAll() {
			if node.Role == ui.RoleButton && node.Name == a.text("refreshManagement") && sharesLine(heading.Bounds, node.Bounds) {
				refresh, hasRefresh = node, true
			}
		}
		if !hasHeading || !hasRefresh || refresh.Bounds.X < heading.Bounds.X+heading.Bounds.W {
			t.Fatalf("%d: the refresh action is not at the end of the heading line: %+v %+v", width, heading.Bounds, refresh.Bounds)
		}
		if slices.Contains(view.Texts(), "") || !view.HasText("fragment") {
			t.Fatalf("%d: a location drew an empty line or lost its reported source: %q", width, view.Texts())
		}
	}
}

func TestProjectSaysItIsReadingBeforeTheFirstResult(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a, _ := managementNavigationFixture(t)
		a.Japanese = japanese
		a.Publish = func(func()) {}
		a.management = nil
		view := ui.NewTester(a.ManagementView, 820, 650)
		reading := langText("Reading management information...", "管理情報を取得中です。", japanese)
		// The line is drawn beside the read control's one-point status of the
		// same words, and is hidden from assistive technology.
		drawn := 0
		for _, text := range view.Texts() {
			if text == reading {
				drawn++
			}
		}
		if !a.managementLoading || drawn != 2 || view.HasText(a.text("notRead")) {
			t.Fatalf("japanese=%v: the first read shows no visible reading line: %v", japanese, view.Texts())
		}
		named := 0
		for _, node := range view.AccessAll() {
			if node.Name == reading {
				named++
			}
		}
		if named != 1 {
			t.Fatalf("japanese=%v: the read is announced %d times, want once", japanese, named)
		}
		if status, ok := view.AccessByRole(ui.RoleStatus, reading); !ok || status.Bounds.H > 1 {
			t.Fatal("the read control's status no longer reports the read", status)
		}
	}
}

func TestInspectorStatesCarryWordsAndDetailsDoNotRepeatTheName(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := accountsTableApp(t)
		a.Japanese = japanese
		a.ManagementAccount = "codex/side"
		view := ui.NewTester(a.ManagementView, 820, 2200)
		login := langText("Login: Sign in again", "ログイン: 再ログインが必要", japanese)
		saved := langText("Saved credential: No expiry warning", "保存済み認証: 期限の警告なし", japanese)
		for _, word := range []string{login, saved} {
			if _, ok := view.Find(word); !ok {
				t.Fatalf("japanese=%v: a state of the inspector has no word %q: %v", japanese, word, view.Texts())
			}
		}
		if _, ok := view.AccessByRole(ui.RoleImage, saved); !ok {
			t.Fatal("the saved-credential state lost its full statement")
		}
		names := func() (n int) {
			for _, text := range view.Texts() {
				if text == "side" {
					n++
				}
			}
			return n
		}
		statements := func() (n int) {
			for _, text := range view.Texts() {
				if text == saved {
					n++
				}
			}
			return n
		}
		before, stated := names(), statements()
		if err := view.Click(a.text("accountCheckDetailsChrome")); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if statements() != stated {
			t.Fatalf("japanese=%v: the open details repeat the saved-credential statement: %v", japanese, view.Texts())
		}
		if _, ok := view.AccessByRole(ui.RoleGroup, "codex side"); !ok || names() != before {
			t.Fatalf("japanese=%v: the open details repeat the name or do not carry it for assistive technology: %v", japanese, view.Texts())
		}
	}
}

func TestBindingsRowLeadsWithItsPathAndShortensTheAction(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a, _ := managementNavigationFixture(t)
		a.Japanese = japanese
		view := ui.NewTester(a.ManagementView, 820, 900)
		pin := a.management.Pins[2]
		path, hasPath := view.Find(pin.Directory)
		store, hasStore := view.Find(pin.Stores["codex"])
		table, hasTable := view.AccessByRole(ui.RoleTable, langText("Project bindings (20)", "作業先の固定（20 件）", japanese))
		// The path is above the store and runs past where the store column
		// starts, which a column of its own could not.
		if !hasPath || !hasStore || !hasTable || store.Y < path.Y+path.H || path.X+path.W <= store.X {
			t.Fatalf("japanese=%v: the path does not lead its row on a line of its own: %+v %+v %+v", japanese, path, store, table.Bounds)
		}
		name := langText("Choose this project · ", "この作業先を選択、", japanese) + pin.Directory
		short := langText("Select", "選択", japanese)
		button, ok := view.AccessByRole(ui.RoleButton, name)
		if !ok || !slices.Contains(view.Texts(), short) || slices.Contains(view.Texts(), langText("Choose this project", "この作業先を選択", japanese)) {
			t.Fatalf("japanese=%v: the action is not the short word under its full name: %+v", japanese, button)
		}
		// With no binding the panel keeps its heading and says so in the size
		// of the state line above it.
		a.management.Pins, a.management.PinsState = nil, "available"
		view.Frame()
		heading := langText("Project bindings (0)", "作業先の固定（0 件）", japanese)
		empty, hasEmpty := view.Find(a.text("noEntries"))
		state, hasState := view.Find(a.text("available"))
		if _, ok := view.AccessByRole(ui.RoleGroup, heading); !ok || !hasEmpty || !hasState || empty.H-state.H > .5 || state.H-empty.H > .5 {
			t.Fatalf("japanese=%v: the empty inventory is not a panel with a state-sized line: %+v %+v", japanese, empty, state)
		}
	}
}

func TestReloginGuideLeadsWithTheTableWord(t *testing.T) {
	saved := func(a *App, row Account) string { return a.text("authSnapshot") + ": " + a.credentialSummary(row) }
	for _, tc := range []struct {
		key     string
		empty   bool // the row has no saved credential
		support []func(a *App, row Account) string
		absent  func(a *App, row Account) string
	}{
		// Codex keeps both statements, each naming its subject, even when the
		// saved-credential verdict reads like the leading word.
		{key: "codex/main", support: []func(*App, Account) string{func(a *App, row Account) string { return a.loginStatusText(row, shortForm) }, saved}},
		{key: "claude/beta", support: []func(*App, Account) string{saved}},
		// A verdict that is the leading word is not said twice.
		{key: "claude/side", absent: saved},
		// A missing verdict is one sentence, not a subject and the sentence.
		{
			key: "claude/delta", empty: true, support: []func(*App, Account) string{func(a *App, _ Account) string { return a.text("reloginVerdictMissing") }},
			absent: func(a *App, _ Account) string { return a.text("authSnapshot") + ": " + a.text("reloginVerdictMissing") },
		},
	} {
		a := accountsTableApp(t)
		tool, name, _ := strings.Cut(tc.key, "/")
		if tc.empty {
			for i := range a.Accounts {
				if a.Accounts[i].key() == tc.key {
					a.Accounts[i].Credential = ""
				}
			}
		}
		row := accountRegistration(a.Accounts, tool, name)
		word, _ := a.accountAuthWord(row)
		a.enterReloginGuide(tc.key, reloginFromManagement)
		view := ui.NewTester(a.ManagementView, 820, 900)
		lead, hasLead := view.Find(word)
		if !hasLead {
			t.Fatalf("%s: the guide does not lead with %q: %v", tc.key, word, view.Texts())
		}
		for _, text := range tc.support {
			if support, ok := view.Find(text(a, row)); !ok || support.Y < lead.Y+lead.H {
				t.Fatalf("%s: %q does not follow the leading word: %v", tc.key, text(a, row), view.Texts())
			}
		}
		if tc.absent != nil && slices.Contains(view.Texts(), tc.absent(a, row)) {
			t.Fatalf("%s: the guide repeats %q: %v", tc.key, tc.absent(a, row), view.Texts())
		}
	}
}

func TestSessionsAndSettingsGroupsArePanels(t *testing.T) {
	for _, tool := range []string{"claude", "codex"} {
		a, _ := managementNavigationFixture(t)
		a.Publish = func(func()) {}
		a.setSessionTool(tool)
		a.setManagementSection(managementSessions)
		view := ui.NewTester(a.ManagementView, 820, 1200)
		titles := []string{a.text("sessionsTitle")}
		if view.HasText(a.text("directories")) {
			t.Fatal("the session page kept the tool directories that Settings shows", view.Texts())
		}
		panels := func(when string) {
			for _, title := range titles {
				_, group := view.AccessByRole(ui.RoleGroup, title)
				_, heading := view.AccessByRole(ui.RoleHeading, title)
				if !group || !heading {
					t.Fatalf("%s %s: %q is not a panel with its heading: %v", tool, when, title, view.Texts())
				}
			}
		}
		panels("before a read")
		if tool == "claude" {
			// After a read the list frames itself and keeps the same name.
			a.claudeLive.report = &claudeSessionsReport{RegistryState: "available", ObservedAt: testNow}
			view.Frame()
			panels("after a read")
			group, _ := view.AccessByRole(ui.RoleGroup, a.text("sessionsTitle"))
			read, ok := view.AccessByRole(ui.RoleButton, a.text("claudeSessionsRead"))
			if inside := read.Bounds.Y >= group.Bounds.Y && read.Bounds.Y+read.Bounds.H <= group.Bounds.Y+group.Bounds.H; !ok || !inside {
				t.Fatalf("the read action left its panel after a read: %+v %+v", read.Bounds, group.Bounds)
			}
		}
		a.setManagementSection(managementSettings)
		view.Frame()
		titles = []string{a.text("directories")}
		panels("in Settings")
	}
	// The demo heads its directories the same way.
	a := testApp()
	a.setManagementSection(managementSettings)
	view := ui.NewTester(a.ManagementView, 820, 1200)
	if _, ok := view.AccessByRole(ui.RoleGroup, a.text("directories")); !ok || !view.HasText(a.text("definitionUnconnected")) {
		t.Fatal("the demo's tool directories are not a panel that shows its content", view.Texts())
	}
}
