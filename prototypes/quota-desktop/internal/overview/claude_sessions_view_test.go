package overview

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestClaudeSessionManagementNavigation(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("management navigation started CLI IO")
		return runner.ReadResult{}, errRead
	})
	a.Japanese = true
	a.setManagementTool("claude")
	a.setManagementSection(managementTool)
	tt := ui.NewTester(a.ManagementView, 360, 500)
	for _, label := range []string{"Claude セッション", "実際のセッションは取得できません。", "実際のログイン先・取得対象の範囲は不明です。"} {
		bounds, ok := tt.Find(label)
		if !ok || bounds.X < 0 || bounds.X+bounds.W > 361 || bounds.Y < 0 || bounds.Y+bounds.H > 500 {
			t.Fatalf("Claude metadata entry fell outside the initial viewport: %q %+v", label, bounds)
		}
	}
	if tt.HasText("架空データ") || tt.HasText("保存した作業記録を開く") || tt.HasText("取得元から返された一覧は空です。") || tt.HasText(a.text("sessionsRead")) {
		t.Fatal("unavailable Claude showed a synthetic observation or Codex controls", tt.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR"), "claude-unavailable-ja-light-360", tt.Image())

	for _, tab := range []string{"managementProject", "managementApp", "managementAccount"} {
		openManagementTab(t, tt, a, tab)
		if tt.HasText("Claude セッション") {
			t.Fatal("session source escaped the Tool tab", tab)
		}
	}
	openManagementTab(t, tt, a, "managementTool")
	if err := tt.Click("codex"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Claude セッション") || !tt.HasText(a.text("sessionsRead")) || !tt.HasText(a.text("sessionsSource:managed_server")) || !tt.HasText(a.text("sessionsSource:herdr")) {
		t.Fatal("switching the Tool tab replaced its existing Codex controls", tt.Texts())
	}
}

func TestClaudeFictionalTimelineRoute(t *testing.T) {
	a := New(true)
	a.setManagementTool("claude")
	a.setManagementSection(managementTool)
	tt := ui.NewTester(a.ManagementView, 560, 500)

	const entry = "保存した作業記録を開く"
	const back = "ツールに戻る"
	const savedTab = "保存作業"
	const stateTab = "プロセスの観測"
	const expand = "side-project / 入力検証 / 操作を開く"
	const editLabel = "編集: internal/input.go"
	const savedRow = "編集: internal/input.go / 応答あり"
	renderDir := os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR")
	writeTestPNG(t, renderDir, "claude-tool-with-timeline-ja", tt.Image())
	if button, ok := tt.AccessByRole(ui.RoleButton, entry); !ok || !strings.HasSuffix(button.Description, "\n"+a.text("claudeSessionsPreview")) {
		t.Fatal("the activity action lost its fictional-data description", button)
	}
	if err := tt.Click(a.text("claudeObservationDetails")); err != nil {
		t.Fatal(err)
	}
	labels := tt.Texts()
	if action, path := slices.Index(labels, entry), slices.Index(labels, demoClaudeSessionCWD); action < 0 || path <= action {
		t.Fatal("expanded identifiers interrupted the saved activity entry", labels)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Scroll(220, 350, 0, 48)
	tt.Frame()
	listScroll := a.managementScroll.Y
	if listScroll <= 0 {
		t.Fatal("Claude Tool list did not scroll")
	}
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	assertObservation := func() {
		t.Helper()
		at := demoClaudeSessionView().ObservedAt.Local()
		short := "観測時刻 " + at.Format("01/02 15:04")
		if node, ok := tt.AccessByRole(ui.RoleGroup, short); !ok || node.Description != "観測時刻 "+at.Format(time.RFC3339Nano) {
			t.Fatal("timeline lost exact observation time", node)
		}
		for _, label := range []string{"管理", "side-project", "待機中（プロセスの報告）", short} {
			if !tt.HasText(label) {
				t.Errorf("timeline lost the selected session context %q", label)
			}
		}
		if heading, ok := tt.AccessByRole(ui.RoleHeading, "side-project"); !ok || heading.Description != "/code/side-project" {
			t.Fatal("short location omitted its source path", heading)
		}
		if status, ok := tt.Access("待機中（プロセスの報告）"); !ok || !strings.Contains(status.Description, "claude agents --json") {
			t.Fatal("process status omitted its source", status)
		}
	}
	assertObservation()
	for _, label := range []string{"Claudeの保存作業記録・架空データ", "コマンド", "実行失敗 1 件・観測に欠落"} {
		if !tt.HasText(label) {
			t.Fatalf("missing saved work label %q", label)
		}
	}
	if !tt.Focused(back) || tt.HasText("現在のCodex") || tt.HasText("架空の例") || tt.HasText("AI 作業名") || slices.Contains(tt.Texts(), "待機中") || tt.HasText(editLabel) {
		t.Fatal("timeline opened with the wrong focus or source controls", tt.Texts())
	}
	if tab, ok := tt.AccessByRole(ui.RoleTab, savedTab); !ok || !tab.Selected {
		t.Fatalf("saved work is not the accessible selection: %+v", tab)
	}
	card := demoClaudeSessionView()
	savedRef := a.claudeTimeline.projections[0].Session.Ref
	if savedRef.ID != card.Rows[0].ID || card.Rows[0].CWD != "/code/side-project" ||
		!strings.Contains(claudeSavedExampleJSONL, `"file_path":"`+card.Rows[0].CWD+`/internal/input.go"`) {
		t.Fatalf("saved and process fixtures disagree on the session: %+v %+v", savedRef, card.Rows[0])
	}
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, expand); !ok || disclosure.Expanded {
		t.Fatalf("saved work did not start collapsed: %+v", disclosure)
	}
	writeTestPNG(t, renderDir, "claude-management-saved-compact-ja", tt.Image())
	if err := tt.Click(expand); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(editLabel) || !tt.HasText("ツールの実行失敗") {
		t.Fatal("expanding saved work did not show the recorded actions", tt.Texts())
	}
	writeTestPNG(t, renderDir, "claude-management-saved-expanded-ja", tt.Image())

	savedRowName := activityAccessibleName(t, tt, savedRow)
	if err := tt.Click(savedRowName); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("session_id: "+savedRef.ID) ||
		!tt.HasText("original_time: 2026-11-17T05:31:01Z") || !tt.HasText("observed_at: 2026-11-17T05:34:00Z") {
		t.Fatal("saved detail lost its identity, focus or time provenance", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(savedRowName) {
		t.Fatal("Escape did not restore saved action focus")
	}
	if err := tt.Click(stateTab); err != nil {
		t.Fatal(err)
	}
	assertObservation()
	for _, label := range []string{"タイムライン試作・架空データ", "実行中", "入力待ち", "待機中"} {
		if !tt.HasText(label) {
			t.Fatalf("missing fictional timeline label %q", label)
		}
	}
	if !tt.Focused(stateTab) || tt.HasText(editLabel) || tt.HasText("AI 作業名") {
		t.Fatal("process observations retained saved work controls or lost focus", tt.Texts())
	}
	if tab, ok := tt.AccessByRole(ui.RoleTab, stateTab); !ok || !tab.Selected {
		t.Fatalf("process observations are not the accessible selection: %+v", tab)
	}

	projection := a.claudeTimeline.projections[0]
	latest := latestProjectedActivityRow(projection)
	if projection.Session.Ref.ID != savedRef.ID || !latest.ObservedAt.Equal(card.ObservedAt) || latest.Label != "待機中" || card.Rows[0].Status != "idle" {
		t.Fatal("the timeline does not end at the latest observation shown in Tool")
	}
	writeTestPNG(t, renderDir, "claude-management-timeline-ja", tt.Image())

	row := activityAccessibleName(t, tt, "入力待ち / 状態の観測")
	if err := tt.Click(row); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("状態が変わった正確な時刻は不明です。") {
		t.Fatal("observation detail lost its focus or time provenance")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(row) {
		t.Fatal("Escape did not restore observation focus")
	}
	if err := tt.Click(stateTab); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyLeft)
	if !tt.Focused(savedTab) || !tt.HasText("コマンド") || tt.HasText(editLabel) || slices.Contains(tt.Texts(), "待機中") {
		t.Fatal("switching back did not restore compact saved work", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection != nil || !tt.Focused(entry) || a.managementScroll.Y != listScroll {
		t.Fatal("Escape did not restore the Claude Tool entry")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText("Claudeの保存作業記録・架空データ") || !tt.HasText("コマンド") || tt.HasText(editLabel) {
		t.Fatal("keyboard re-entry did not open compact saved work")
	}
	a.claudeTimeline.failed = true
	a.claudeTimeline.projections = nil
	tt.Frame()
	assertObservation()
	if !tt.HasText("この架空の例を表示できません") || tt.HasText("コマンド") {
		t.Fatal("unavailable activity did not replace saved work")
	}
	if err := tt.Click(back); err != nil {
		t.Fatal(err)
	}
	if a.claudeTimelineSelection != nil || !tt.Focused(entry) || a.managementScroll.Y != listScroll {
		t.Fatal("Back did not restore focus to the caller")
	}
	tt.Key(0, ui.KeyEnter)
	a.Reader = &Reader{}
	a.live = true
	tt.Frame()
	if a.claudeTimelineSelection != nil || tt.HasText(savedTab) || !tt.HasText(a.text("claudeSessionsUnavailable")) {
		t.Fatal("connected Claude still shows a fictional session")
	}
}

func TestClaudeSavedSubagentsKeepTheirOwnRecords(t *testing.T) {
	a := New(true)
	a.setManagementTool("claude")
	a.setManagementSection(managementTool)
	tt := ui.NewTesterWith(a.ManagementView, 360, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	if err := tt.Click("保存した作業記録を開く"); err != nil {
		t.Fatal(err)
	}
	const children = "サブエージェント（2件）"
	const nested = "サブエージェント（1件）"
	const research = "仕様調査 / 操作を開く"
	const leaf = "入力例の確認 / 操作を開く"
	dir := os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR")
	writeTestPNG(t, dir, "claude-subagents-collapsed-360-ja", tt.Image())
	const contextHelp = "観測の詳細"
	for i := 0; i < 20 && !tt.Focused(contextHelp); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(contextHelp) || tt.HasText("取得元の候補 · claude agents --json") {
		t.Fatal("keyboard could not reach the initially closed observation help")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText("/code/side-project") || !tt.HasText("取得元の候補 · claude agents --json") {
		t.Fatal("observation help lost the full location or source")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(contextHelp) || tt.HasText("/code/side-project") || a.claudeTimelineSelection == nil {
		t.Fatal("Escape did not close observation help in place")
	}
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, children); !ok || !disclosure.Focusable || disclosure.Expanded || disclosure.Bounds.Y+disclosure.Bounds.H > 620 || tt.HasText("仕様調査") {
		t.Fatal("child section is missing or expanded by default", disclosure)
	}
	if err := tt.Click(children); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("仕様調査") || !tt.HasText("境界値の確認") || !tt.HasText("終了未観測") || tt.HasText("入力例の確認") {
		t.Fatal("sibling status or nested disclosure changed before opening a child", tt.Texts())
	}
	viewport, ok := tt.Access("操作の記録")
	if !ok {
		t.Fatal("missing activity viewport")
	}
	tt.Scroll(viewport.Bounds.X+20, viewport.Bounds.Y+20, 0, 150)
	tt.Frame()
	writeTestPNG(t, dir, "claude-subagents-expanded-360-ja", tt.Image())
	if err := tt.Click(research); err != nil {
		t.Fatal(err)
	}
	report := activityAccessibleName(t, tt, "報告: 入力条件を確認 / エージェントの報告")
	if err := tt.Click(report); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("session_id: saved-research") || !tt.HasText("parent_id: "+demoClaudeSessionID) || !tt.HasText("記録の詳細・架空データ") {
		t.Fatal("child report lost its own record or parent")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(report) {
		t.Fatal("Back did not focus the exact child record")
	}
	if err := tt.Click(nested); err != nil {
		t.Fatal(err)
	}
	tt.Scroll(viewport.Bounds.X+20, viewport.Bounds.Y+20, 0, 147)
	tt.Frame()
	if err := tt.Click(leaf); err != nil {
		t.Fatal(err)
	}
	read := activityAccessibleName(t, tt, "読み込み: internal/examples.go / 応答あり")
	if err := tt.Click(read); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("side-project / 入力検証 > 仕様調査 > 入力例の確認") || !tt.HasText("parent_id: saved-research") || tt.HasText("終了未観測") {
		t.Fatal("nested record lost provenance or inherited a sibling's status", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(read) {
		t.Fatal("Back did not restore the nested record")
	}
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection == nil || !tt.Focused(leaf) || tt.HasText("internal/examples.go") ||
		!tt.HasText("仕様調査") || !tt.HasText("入力例の確認") {
		t.Fatal("Escape left the timeline or lost the parent chain instead of collapsing the nested actions", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText("internal/examples.go") {
		t.Fatal("keyboard could not reopen the same nested actions")
	}
	if err := tt.Click("プロセスの観測"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(children) || tt.HasText("入力例の確認") {
		t.Fatal("Claude process observations inherited the saved subagents")
	}
	writeTestPNG(t, dir, "claude-subagents-process-360-ja", tt.Image())
}

func TestClaudeFictionalTimelineDismissedOnManagementTransition(t *testing.T) {
	for _, test := range []struct {
		name       string
		transition func(*App)
	}{
		{"close", (*App).CloseManagement},
		{"switch feedback", (*App).ShowManagementOperation},
		{"tool change", func(a *App) { a.setManagementTool("codex") }},
		{"first CLI snapshot", func(a *App) { a.applyQuota(quotaSnapshot{}) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := New(false)
			a.setManagementTool("claude")
			a.setManagementSection(managementTool)
			tt := ui.NewTester(a.ManagementView, 560, 500)
			if err := tt.Click("Open saved activity"); err != nil {
				t.Fatal(err)
			}
			test.transition(a)
			tt.Frame()
			if a.claudeTimelineSelection != nil || len(a.claudeTimeline.projections) != 0 || !tt.HasText("Management") {
				t.Fatal("management transition retained the fictional preview")
			}
		})
	}
}

func TestClaudeSessionObservationViews(t *testing.T) {
	now := time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC)
	cwd := "/fixture/side-project/" + strings.Repeat("long-directory-name/", 3) + "work"
	waiting := claudeSessionDisplayRow{ID: "session-side", Kind: "interactive", Status: "waiting", WaitingFor: "input needed", CWD: cwd}
	busy := claudeSessionDisplayRow{ID: "session-main", JobID: "job-main", Kind: "background", Status: "busy", Lifecycle: "done"}
	const empty = "取得元から返された一覧は空です。"
	tests := []struct {
		name          string
		report        claudeSessionObservation
		want, exclude []string
	}{
		{
			name:    "available",
			report:  claudeSessionObservation{Preview: true, State: "available", ObservedAt: now, Rows: []claudeSessionDisplayRow{busy, waiting}},
			want:    []string{"架空データ", "セッション一覧を取得済み", "処理中（プロセスの報告）", "応答待ち（プロセスの報告）", "対話型", "バックグラウンド", "入力が必要", "ジョブ完了", "ジョブ ID  job-main", "セッション ID  session-main", cwd},
			exclude: []string{empty},
		},
		{
			name:    "empty",
			report:  claudeSessionObservation{Preview: true, State: "available", ObservedAt: now},
			want:    []string{"架空データ", empty},
			exclude: []string{"ジョブ ID  job-main", "実際のセッションは取得できません。"},
		},
		{
			name:    "partial",
			report:  claudeSessionObservation{Preview: true, State: "partial", Truncated: true, ObservedAt: now},
			want:    []string{"架空データ", "セッション一覧の一部", "表示件数の上限に達しました。"},
			exclude: []string{empty},
		},
		{
			name:    "unavailable",
			report:  claudeSessionObservation{Preview: true, State: "unavailable", Rows: []claudeSessionDisplayRow{busy}},
			want:    []string{"架空データ", "実際のセッションは取得できません。"},
			exclude: []string{empty, "処理中（プロセスの報告）", "ジョブ ID  job-main"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a := New(true)
			view := func(c *ui.Context) {
				c.SetTheme(nativeTheme(c.Theme(), c.Preferences()))
				theme := c.Theme()
				ui.Column(c).Fill().Lang("ja").Font("Hiragino Sans").TextColor(theme.Text).Background(theme.Background).Padding(theme.Space(4)).Children(func() {
					a.claudeSessionsView(c, test.report)
				})
			}
			for _, dark := range []bool{false, true} {
				theme := "light"
				if dark {
					theme = "dark"
				}
				tt := ui.NewTesterWith(view, 360, 500, ui.TesterOptions{Dark: dark})
				if test.report.State == "available" || test.report.State == "partial" {
					details := a.text("claudeObservationDetails")
					info, ok := tt.AccessByRole(ui.RoleDisclosure, details)
					if !ok || !info.Focusable || info.Expanded || tt.HasText(a.text("claudeSessionsSource")) || !tt.HasText(a.text("claudeSessionsAuth")) {
						t.Fatal("observation disclosure or login limits missing", info)
					}
					if test.name == "available" {
						heading, ok := tt.AccessByRole(ui.RoleHeading, "work")
						if !ok || heading.Description != cwd || !tt.HasText(a.text("sessionCWDUnknown")) || tt.HasText(cwd) || tt.HasText("ジョブ ID  job-main") {
							t.Fatal("compact locations lost their source path or exposed incidental details", heading)
						}
					}
					tt.Key(0, ui.KeyTab)
					if !tt.Focused(details) {
						t.Fatal("observation details are not reachable by keyboard")
					}
					tt.Key(0, ui.KeySpace)
					if !tt.HasText(a.text("observed") + "  " + now.Local().Format(time.RFC3339)) {
						t.Fatal("observation details omitted source time")
					}
				}
				for _, label := range append(test.want, "取得元の候補 · claude agents --json", "実際のログイン先・取得対象の範囲は不明です。") {
					bounds, ok := tt.Find(label)
					if !ok || bounds.X < 0 || bounds.X+bounds.W > 361 || bounds.Y < 0 || bounds.Y+bounds.H > 500 {
						t.Fatalf("%q clipped or missing: %+v", label, bounds)
					}
				}
				for _, label := range test.exclude {
					if tt.HasText(label) {
						t.Fatal("misleading state escaped", label, tt.Texts())
					}
				}
				writeTestPNG(t, os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR"), "claude-card-"+test.name+"-ja-"+theme+"-360", tt.Image())
				if a.claudeSessionListDetailsOpen {
					tt.Key(0, ui.KeyEscape)
					if a.claudeSessionListDetailsOpen || !tt.Focused(a.text("claudeObservationDetails")) {
						t.Fatal("closing observation details moved focus")
					}
				}
			}
		})
	}
}
