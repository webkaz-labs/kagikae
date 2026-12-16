package overview

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/claudemetadata"
	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestClaudeSessionListPilot(t *testing.T) {
	const jobID = "job-metadata-private"
	const name = "provider-name-private"
	raw := fmt.Sprintf(`[
		{"kind":"interactive","pid":53919,"startedAt":1,"sessionId":%q,"cwd":"/code/side-project/metadata","name":%q,"status":"waiting","waitingFor":"input needed"},
		{"kind":"background","id":%q,"state":"done","cwd":"/code/main-app"},
		{"kind":"interactive","pid":53920,"startedAt":1,"cwd":"/code/alt"}
	]`, demoClaudeSessionID, name, jobID)
	at := time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC)
	report, err := claudemetadata.Project([]byte(raw), at)
	if err != nil {
		t.Fatal(err)
	}
	pilot := NewClaudeSessionListPilot(true, report)
	report.Rows[0].CWD = "/code/changed"
	tt := ui.NewTesterWith(pilot.View, 360, 400, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	for _, label := range []string{
		"Claude セッションのスナップショット",
		"標準入力から取り込み",
		"設定ルートは未確認です。セッションのログイン先は不明です。",
		"取り込み時刻  " + at.Local().Format("01/02 15:04"),
	} {
		bounds, ok := tt.Find(label)
		if !ok || bounds.X < 0 || bounds.X+bounds.W > 361 || bounds.Y < 0 || bounds.Y+bounds.H > 400 {
			t.Errorf("snapshot context clipped or missing: %q %+v", label, bounds)
		}
	}
	for _, label := range []string{"対話型", "応答待ち（プロセスの報告）", "入力が必要", "バックグラウンド", "ジョブ完了", "プロセスの状態不明"} {
		if !tt.HasText(label) {
			t.Errorf("missing projected field %q", label)
		}
	}
	if title, ok := tt.AccessByRole(ui.RoleHeading, "Claude セッションのスナップショット"); !ok || title.Level != 1 {
		t.Errorf("snapshot title is missing its heading level: %+v", title)
	}
	if heading, ok := tt.AccessByRole(ui.RoleHeading, "metadata"); !ok || heading.Level != 2 || tt.HasText("/code/side-project/metadata") {
		t.Errorf("compact location missing or expanded: %+v", heading)
	}
	displayed := strings.Join(tt.Texts(), "\n")
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton || (node.Role == ui.RoleDisclosure && !strings.HasPrefix(node.Name, "作業ディレクトリ、")) {
			t.Errorf("supplied snapshot offered an unexpected action: %+v", node)
		}
		displayed += "\n" + node.Name + "\n" + node.Value + "\n" + node.Description
	}
	for _, forbidden := range []string{jobID, demoClaudeSessionID, name, "53919", "53920", "入力検証", "架空データ", "/code/changed", "保存した作業記録を開く"} {
		if strings.Contains(displayed, forbidden) {
			t.Errorf("supplied snapshot exposed %q", forbidden)
		}
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("起動済みセッション") {
		t.Fatal("keyboard cannot reach snapshot scrolling")
	}
	tt.Key(0, ui.KeyEnd)
	if node, ok := tt.AccessByRole(ui.RoleHeading, "alt"); !ok || node.Offscreen {
		t.Fatal("keyboard scrolling did not reach the final work location", node)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !tt.Focused("セッションを絞り込む") {
		t.Fatal("search shortcut did not focus the imported list's filter")
	}
	tt.Type("  SIDE-PROJECT  ")
	if !tt.HasText("metadata") || tt.HasText("main-app") || tt.HasText("alt") {
		t.Fatal("imported list did not filter by the full working directory", tt.Texts())
	}
	const label = "作業ディレクトリ、metadata"
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(label) {
		t.Fatal("filter did not lead to the location disclosure")
	}
	tt.Key(0, ui.KeyEnter)
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, label); !ok || !node.Expanded || !tt.HasText("/code/side-project/metadata") {
		t.Fatal("location disclosure did not reveal the selected path", node)
	}
	pilot.view.claudeSessionFilter = ""
	tt.Frame()
	if !tt.Focused(label) {
		t.Fatal("restoring the already focused row to its original position changed disclosure focus")
	}
	pilot.view.claudeSessionFilter = "main-app"
	tt.Frame()
	if tt.HasText("/code/main-app") || tt.Focused("作業ディレクトリ、main-app") {
		t.Fatal("disclosure state or focus moved to a different filtered row")
	}
	pilot.view.claudeSessionFilter = ""
	tt.Frame()
	if !tt.HasText("/code/side-project/metadata") {
		t.Fatal("filter lost the disclosed row")
	}
	pilot.Close()
	tt.Frame()
	if len(tt.Texts()) != 0 || pilot.report.Rows != nil || pilot.view.claudeSessionFilter != "" {
		t.Fatal("closed pilot retained or displayed snapshot data", tt.Texts())
	}
}

func TestClaudeSnapshotKeepsSameUUIDAndLocationObservationsSeparate(t *testing.T) {
	// A Claude process in each of two configuration roots may report the
	// same session UUID and working directory.
	raw := fmt.Sprintf(`[
		{"kind":"interactive","pid":420,"startedAt":1,"sessionId":%q,"cwd":"/code/side-project","status":"busy"},
		{"kind":"interactive","pid":421,"startedAt":2,"sessionId":%q,"cwd":"/code/side-project","status":"waiting","waitingFor":"input needed"},
		{"kind":"interactive","pid":422,"startedAt":3,"cwd":"/code/alt/side-project","status":"idle"},
		{"kind":"interactive","pid":423,"startedAt":4,"cwd":"/code/1 · side-project","status":"idle"}
	]`, demoClaudeSessionID, demoClaudeSessionID)
	report, err := claudemetadata.Project([]byte(raw), demoClaudeObservedAt(0))
	if err != nil {
		t.Fatal(err)
	}
	pilot := NewClaudeSessionListPilot(false, report)
	t.Cleanup(pilot.Close)
	tt := ui.NewTester(pilot.View, 450, 520)
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton || strings.Contains(node.Name, demoClaudeSessionID) {
			t.Fatalf("unverified observation exposed a binding or identifier: %+v", node)
		}
	}
	for _, title := range []string{"1 · side-project", "2 · side-project", "3 · side-project", "4 · side-project"} {
		if _, ok := tt.AccessByRole(ui.RoleHeading, title); !ok {
			t.Fatalf("missing distinct heading %q", title)
		}
		if _, ok := tt.AccessByRole(ui.RoleDisclosure, "Working directory · "+title); !ok {
			t.Fatalf("missing distinct disclosure for %q", title)
		}
	}
	if !tt.HasText("Busy (process report)") ||
		!tt.HasText("Waiting (process report)") || !tt.HasText("Input needed") {
		t.Fatal("same UUID and CWD collapsed independent observations", tt.Texts())
	}
	if err := tt.Click("Working directory · 1 · side-project"); err != nil || !tt.HasText("/code/1 · side-project") || tt.HasText("/code/side-project") {
		t.Fatalf("numbered location conflicted with a literal location: %v", err)
	}
	pilot.view.claudeSessionFilter = "alt"
	tt.Frame()
	if tt.HasText("1 · side-project") || tt.HasText("2 · side-project") || tt.HasText("3 · side-project") || !tt.HasText("4 · side-project") {
		t.Fatal("filter changed the visible observation's number", tt.Texts())
	}
	if err := tt.Click("Working directory · 4 · side-project"); err != nil || !tt.HasText("/code/alt/side-project") {
		t.Fatalf("distinct location disclosure selected the wrong row: %v", err)
	}
}

func TestConnectedClaudeSnapshotHasNoLiveReadOrSavedActivity(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("the supplied view issued a CLI read")
		return runner.ReadResult{}, errRead
	})
	a.ConfigureOverview(a.Reader)
	a.ManagementAccount, a.ManagementTool = "", ""
	a.Manage = func() {}
	a.ConfigureClaudeSessionSnapshot(claudemetadata.Report{
		State: "available", ObservedAt: testNow,
		Rows: []claudemetadata.Row{
			{Kind: "interactive", ProcessStatus: "busy", CWD: "/code/side-project", SessionID: "private-session-id"},
		},
	})
	a.requestSessions()
	if a.managementTool() != "claude" {
		t.Fatal("the supplied list did not become the default Sessions tab")
	}
	tt := ui.NewTester(a.ManagementView, 650, 650)
	title := a.text("claudeSessionSnapshotTitle")
	if heading, ok := tt.AccessByRole(ui.RoleHeading, title); !ok || heading.Level != 2 ||
		!tt.HasText("side-project") || !tt.HasText(a.text("claudeSessionSnapshotScope")) {
		t.Fatal("missing the supplied Claude metadata and its source label", heading, tt.Texts())
	}
	if strings.Contains(fmt.Sprint(tt.AccessAll()), "private-session-id") || tt.HasText(a.text("claudeTimeline")) {
		t.Fatal("the supplied snapshot exposed identity or offered a transcript read")
	}
	a.CloseManagement() // A background account/management update also uses this reset.
	tt.Frame()
	if !tt.HasText("side-project") {
		t.Fatal("an internal management reset discarded the pending snapshot")
	}
	if err := tt.Click(a.text("sessionCWD") + " · side-project"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("/code/side-project") {
		t.Fatal("connected snapshot did not disclose the location")
	}
	a.claudeSessionFilter = "private query"
	dismissed := false
	a.ClaudeSessionSnapshotDismissed = func() { dismissed = true }
	a.DismissClaudeSessionSnapshot()
	if !dismissed || a.claudeSessionFilter != "" || a.claudeSessionSnapshot.Rows != nil {
		t.Fatal("dismissal retained the list or query")
	}
	tt.Frame()
	if tt.HasText("side-project") || tt.HasText(title) || !tt.HasText(a.text("claudeSessionsReadHint")) {
		t.Fatal("dismissed snapshot stayed visible", tt.Texts())
	}
}

func TestConnectedClaudeSnapshotClearsOnObservedAccountSwitch(t *testing.T) {
	a := New(false)
	a.ConfigureOverview(&Reader{})
	a.ConfigureClaudeSessionSnapshot(claudemetadata.Report{State: "available", ObservedAt: testNow})
	before := []Account{
		{Tool: "claude", Name: "main", GlobalMode: "shared", Active: true},
		{Tool: "claude", Name: "side", GlobalMode: "shared"},
	}
	a.replaceOverview(before)
	a.live = true
	a.replaceOverview(slices.Clone(before))
	if !a.claudeSessionSnapshot.supplied {
		t.Fatal("routine overview refresh cleared the snapshot")
	}
	after := slices.Clone(before)
	after[0].Active, after[1].Active = false, true
	a.replaceOverview(after)
	if a.claudeSessionSnapshot.supplied {
		t.Fatal("the observed external account switch retained the snapshot")
	}
}

func TestClaudeSessionListPilotCoverage(t *testing.T) {
	const empty = "The source returned an empty list."
	const partial = "Partial session list"
	const limited = "The display limit was reached."
	for _, tc := range []struct {
		name       string
		raw        string
		want, omit []string
	}{
		{"empty", "[]", []string{empty}, []string{partial, limited}},
		{"partial", "[" + strings.Join(claudeSessionListJobs(), ",") + "]", []string{partial, limited}, []string{empty}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := claudemetadata.Project([]byte(tc.raw), time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC))
			if err != nil {
				t.Fatal(err)
			}
			pilot := NewClaudeSessionListPilot(false, report)
			t.Cleanup(pilot.Close)
			tt := ui.NewTester(pilot.View, 360, 400)
			for _, label := range tc.want {
				if !tt.HasText(label) {
					t.Errorf("missing state %q", label)
				}
			}
			for _, label := range tc.omit {
				if tt.HasText(label) {
					t.Errorf("unexpected state %q", label)
				}
			}
		})
	}
}

func claudeSessionListJobs() []string {
	jobs := make([]string, claudemetadata.MaxRows+1)
	for i := range jobs {
		jobs[i] = fmt.Sprintf(`{"kind":"background","id":"job-%d"}`, i)
	}
	return jobs
}

func TestClaudeSessionManagementNavigation(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("management navigation started CLI IO")
		return runner.ReadResult{}, errRead
	})
	a.Japanese = true
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	tt := ui.NewTester(a.ManagementView, 360, 500)
	for _, label := range []string{"起動済みセッション", "実ホームで Claude Code が起動中として記録しているセッションを取得します。実際のログイン先は不明です。", "取得の前提"} {
		bounds, ok := tt.Find(label)
		if !ok || bounds.X < 0 || bounds.X+bounds.W > 361 || bounds.Y < 0 || bounds.Y+bounds.H > 500 {
			t.Fatalf("Claude metadata entry fell outside the initial viewport: %q %+v", label, bounds)
		}
	}
	if tt.HasText("架空データ") || tt.HasText("保存した作業記録を開く") || tt.HasText("取得元から返された一覧は空です。") || tt.HasText(a.text("sessionsRead")) {
		t.Fatal("unavailable Claude showed a synthetic observation or Codex controls", tt.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR"), "claude-unavailable-ja-light-360", tt.Image())

	for _, tab := range []string{"managementProject", "managementSettings", "managementAccount"} {
		openManagementTab(t, tt, a, tab)
		if tt.HasText("Claude セッション") {
			t.Fatal("session source escaped the Tool tab", tab)
		}
	}
	openManagementTab(t, tt, a, "managementSessions")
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
	a.setManagementSection(managementSessions)
	tt := ui.NewTester(a.ManagementView, 560, 500)

	const entryText = "保存した作業記録を開く"
	const entry = entryText + "、side-project / 入力検証"
	const back = "起動済みセッションに戻る"
	const savedTab = "保存作業"
	const stateTab = "プロセスの観測"
	const expand = "side-project / 入力検証、操作を開く"
	const editLabel = "編集: internal/input.go"
	const savedRow = "編集: internal/input.go、応答あり"
	renderDir := os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR")
	writeTestPNG(t, renderDir, "claude-tool-with-timeline-ja", tt.Image())
	if button, ok := tt.AccessByRole(ui.RoleButton, entry); !ok || !strings.HasSuffix(button.Description, "\n"+a.text("claudeSessionsPreview")) {
		t.Fatal("the activity action lost its fictional-data description", button)
	}
	if err := tt.Click(a.text("claudeObservationDetails")); err != nil {
		t.Fatal(err)
	}
	labels := tt.Texts()
	if action, path := slices.Index(labels, entryText), slices.Index(labels, demoClaudeSessionCWD); action < 0 || path <= action {
		t.Fatal("expanded identifiers interrupted the saved activity entry", labels)
	}
	tt.Key(0, ui.KeyEscape)
	tt.SetSize(560, 320)
	tt.Scroll(220, 250, 0, 48)
	tt.Frame()
	listScroll := a.managementScroll.Y
	if listScroll <= 0 {
		t.Fatal("Claude Tool list did not scroll")
	}
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	// The session page is short enough to scroll only in a low window.
	tt.SetSize(560, 460)
	assertObservation := func() {
		t.Helper()
		at := demoClaudeSessionView().ObservedAt.Local()
		short := "観測時刻 " + at.Format("01/02 15:04")
		if node, ok := tt.AccessByRole(ui.RoleGroup, short); !ok || node.Description != "観測時刻 "+at.Format("2006-01-02 15:04:05.999999999") {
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
	for _, label := range []string{"Claude の保存作業記録・架空データ", "コマンド", "実行失敗 1 件・観測に欠落"} {
		if !tt.HasText(label) {
			t.Fatalf("missing saved work label %q", label)
		}
	}
	if !tt.Focused(back) || tt.HasText("現在の Codex") || tt.HasText("架空の例") || tt.HasText("AI 作業名") || slices.Contains(tt.Texts(), "待機中") || tt.HasText(editLabel) {
		t.Fatal("timeline opened with the wrong focus or source controls", tt.Texts())
	}
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, a.text("claudeObservationDetails")); !ok || disclosure.Expanded ||
		!strings.Contains(disclosure.Description, a.text("claudeObservationConflict")) || tt.HasText(a.text("claudeWaitingPermission")) {
		t.Fatal("the collapsed header did not disclose the conflicting report", disclosure)
	}
	if err := tt.Click(a.text("claudeObservationDetails")); err != nil {
		t.Fatal(err)
	}
	if status, ok := tt.Access(a.text("claudeStatusWaiting")); !ok || status.Description != a.text("claudeHerdrFixtureSource") || !tt.HasText(a.text("claudeWaitingPermission")) {
		t.Fatal("the alternate status lost its source", status)
	}
	at := demoClaudeSessionView().ObservedAt.Add(-time.Minute).Local()
	if node, ok := tt.AccessByRole(ui.RoleGroup, "観測時刻 "+at.Format("01/02 15:04")); !ok ||
		node.Description != "観測時刻 "+at.Format("2006-01-02 15:04:05.999999999") ||
		!tt.HasText(a.text("sessionsStale")) || !tt.HasText(a.text("claudeStatusIdle")) {
		t.Fatal("the alternate source lost its own time or freshness", tt.Texts())
	}
	writeTestPNG(t, renderDir, "claude-management-source-conflict-ja", tt.Image())
	tt.Key(0, ui.KeyEscape)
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

	savedRowName := activityAccessibleName(t, a.Japanese, tt, savedRow)
	viewport, ok := tt.Access("操作の記録")
	if !ok {
		t.Fatal("missing activity viewport")
	}
	tt.Scroll(viewport.Bounds.X+20, viewport.Bounds.Y+20, 0, 104)
	tt.Frame()
	if err := tt.Click(savedRowName); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("session_id: "+savedRef.ID) ||
		!tt.HasText("original_time: "+time.Date(2026, 11, 17, 5, 31, 1, 0, time.UTC).Local().Format("2006-01-02 15:04:05")) ||
		!tt.HasText("observed_at: "+time.Date(2026, 11, 17, 5, 34, 0, 0, time.UTC).Local().Format("2006-01-02 15:04:05")) {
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

	row := activityAccessibleName(t, a.Japanese, tt, "入力待ち、状態の観測")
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
	tt.SetSize(560, 320)
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection != nil || !tt.Focused(entry) || a.managementScroll.Y != listScroll {
		t.Fatal("Escape did not restore the Claude Tool entry")
	}
	tt.Key(0, ui.KeyEnter)
	tt.SetSize(560, 460)
	if !tt.HasText("Claude の保存作業記録・架空データ") || !tt.HasText("コマンド") || tt.HasText(editLabel) {
		t.Fatal("keyboard re-entry did not open compact saved work")
	}
	a.claudeTimeline.failed = true
	a.claudeTimeline.projections = nil
	tt.Frame()
	assertObservation()
	if !tt.HasText("この架空の例を表示できません") || tt.HasText("コマンド") {
		t.Fatal("unavailable activity did not replace saved work")
	}
	tt.SetSize(560, 320)
	if err := tt.Click(back); err != nil {
		t.Fatal(err)
	}
	if a.claudeTimelineSelection != nil || !tt.Focused(entry) || a.managementScroll.Y != listScroll {
		t.Fatal("Back did not restore focus to the caller")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("入力検証")
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(entry) || a.claudeSessionFilter != "入力検証" {
		t.Fatal("return from work records lost the filter or the selected row")
	}
	tt.Key(0, ui.KeyEnter)
	a.Reader = &Reader{}
	a.live = true
	tt.Frame()
	if a.claudeTimelineSelection != nil || tt.HasText(savedTab) || !tt.HasText(a.text("claudeSessionsReadHint")) {
		t.Fatal("connected Claude still shows a fictional session")
	}
}

func TestClaudeFixtureActivityBindsFullSessionInVerifiedScope(t *testing.T) {
	const otherUUID = "29bd6470-1727-43e1-b58b-a0c1a1c563a1"
	tests := []struct {
		name, kind, id string
		scope          claudeFixtureScope
		want           bool
	}{
		{"Claude UUID in the same verified scope joins once", "interactive", demoClaudeSessionID, demoClaudeScope, true},
		{"short job ID", "background", "job-side", demoClaudeScope, false},
		{"short session ID", "interactive", "19bd6470", demoClaudeScope, false},
		{"full identifier on a background job", "background", demoClaudeSessionID, demoClaudeScope, false},
		{"unknown scope", "interactive", demoClaudeSessionID, 0, false},
		{"different verified scope", "interactive", demoClaudeSessionID, demoClaudeScope + 1, false},
		{"different UUID", "interactive", otherUUID, demoClaudeScope, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := demoClaudeFixtureActivity(false)
			row := claudeSessionDisplayRow{
				Kind: test.kind, ID: test.id, fixtureScope: test.scope, fixtureProcess: demoClaudeLaunch, CWD: demoClaudeSessionCWD,
			}
			if test.want {
				row.CWD = "/code/main-app"
			}
			bound := fixture.forRow(row)
			if !test.want {
				if len(bound.saved) != 0 || len(bound.process) != 0 {
					t.Fatalf("unmatched row received fixture activity: %+v", row)
				}
				return
			}
			savedRoots := 0
			for _, batch := range bound.saved {
				if batch.Session.Parent == nil {
					savedRoots++
					if batch.Session.Ref.ID != row.ID || batch.Session.Ref.Source != "claude_saved" {
						t.Fatalf("saved root changed its identity or source: %+v", batch.Session)
					}
				}
			}
			if savedRoots != 1 || len(bound.process) != 1 || bound.process[0].Session.Ref.ID != row.ID {
				t.Fatal("expected one saved root and one process timeline for the selected UUID")
			}
		})
	}
	fixture := demoClaudeFixtureActivity(false)
	fixture.saved, fixture.process = fixture.process, fixture.saved
	row := claudeSessionDisplayRow{Kind: "interactive", ID: demoClaudeSessionID, fixtureScope: demoClaudeScope, fixtureProcess: demoClaudeLaunch}
	if bound := fixture.forRow(row); len(bound.saved) != 0 || len(bound.process) != 0 {
		t.Fatal("swapped sources populated the saved work or process observations tab")
	}
}

func TestClaudeFixtureSessionStatusCorrelation(t *testing.T) {
	const differentUUID = "29bd6470-1727-43e1-b58b-a0c1a1c563a1"
	at := demoClaudeObservedAt(2)
	primary := claudeSessionDisplayRow{
		ID: demoClaudeSessionID, Kind: "interactive", Status: "idle", CWD: demoClaudeSessionCWD,
		fixtureScope: demoClaudeScope, fixtureKey: "cli", source: "claudeSessionsSource", observedAt: at,
	}
	alternate := claudeSessionDisplayRow{
		ID: demoClaudeSessionID, Kind: "interactive", Status: "busy", CWD: "/code/main-app",
		fixtureScope: demoClaudeScope, fixtureKey: "herdr", source: "claudeHerdrFixtureSource", observedAt: at.Add(-time.Minute), stale: true,
	}
	for _, test := range []struct {
		name   string
		change func(*claudeSessionDisplayRow)
	}{
		{"short job ID", func(row *claudeSessionDisplayRow) { row.Kind, row.ID, row.JobID = "background", "", "job-side" }},
		{"uncertain scope", func(row *claudeSessionDisplayRow) { row.fixtureScope = 0 }},
		{"different scope", func(row *claudeSessionDisplayRow) { row.fixtureScope++ }},
		{"conflicting identities", func(row *claudeSessionDisplayRow) { row.ID = differentUUID }},
	} {
		t.Run(test.name, func(t *testing.T) {
			other := alternate
			other.CWD = primary.CWD
			test.change(&other)
			rows := correlateClaudeFixtureRows([]claudeSessionDisplayRow{primary, other})
			if len(rows) != 2 || rows[0].Status != "idle" || rows[1].Status != "busy" || rows[0].fixtureKey == rows[1].fixtureKey {
				t.Fatalf("unmatched observations did not remain separate: %+v", rows)
			}
		})
	}
	rows := correlateClaudeFixtureRows([]claudeSessionDisplayRow{primary, alternate})
	wantAlternate := claudeStatusObservation{status: "busy", source: "claudeHerdrFixtureSource", observedAt: at.Add(-time.Minute), stale: true}
	if len(rows) != 1 || rows[0].Status != "idle" || rows[0].source != "claudeSessionsSource" || !rows[0].observedAt.Equal(at) ||
		!slices.Equal(rows[0].otherObservations, []claudeStatusObservation{wantAlternate}) {
		t.Fatalf("matching observations lost status provenance: %+v", rows)
	}
	refreshed := correlateClaudeFixtureRows([]claudeSessionDisplayRow{alternate})
	if len(refreshed) != 1 || refreshed[0].fixtureKey != rows[0].fixtureKey ||
		refreshed[0].Status != "busy" || len(refreshed[0].otherObservations) != 0 || !refreshed[0].stale {
		t.Fatalf("loss of one source changed the other observation or its row key: %+v", refreshed)
	}
	unknown := primary
	unknown.Status = "unknown"
	if rows := correlateClaudeFixtureRows([]claudeSessionDisplayRow{unknown, alternate}); len(rows) != 1 || rows[0].hasStatusConflict() {
		t.Fatal("an unknown state was treated as a contradictory report", rows)
	}
}

func TestClaudeFixtureTimelineRetainsHerdrWhenCLIUnavailable(t *testing.T) {
	a := New(false)
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	a.claudeSessionListDetailsOpen = true
	at := demoClaudeObservedAt(2).Add(-time.Minute)
	report := claudeFixtureSessionView(claudeFixtureRegistry{Report: claudemetadata.Report{State: "unavailable"}}, []claudeSessionDisplayRow{{
		ID: demoClaudeSessionID, Kind: "interactive", Status: "waiting", WaitingFor: "permission prompt", CWD: demoClaudeSessionCWD,
		fixtureScope: demoClaudeScope, source: "claudeHerdrFixtureSource", observedAt: at, stale: true,
	}})
	view := ui.NewTester(func(c *ui.Context) {
		if a.claudeTimelineSelection == nil {
			a.claudeSessionsView(c, report)
		} else {
			a.ManagementView(c)
		}
	}, 560, 620)
	if !view.HasText(a.text("claudeSessionCLIUnavailable")) || !view.HasText(a.text("claudeHerdrFixtureSource")) ||
		!view.HasText(a.text("sessionsStale")) || view.HasText(a.text("claudeSessionsSource")) {
		t.Fatal("CLI unavailability hid or relabelled the remaining observation", view.Texts())
	}
	if err := view.Click("Open saved activity · side-project / Input validation"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText(a.text("claudeStatusWaiting")) || !view.HasText(a.text("claudeWaitingPermission")) || !view.HasText(a.text("sessionsStale")) {
		t.Fatal("opening the standalone Herdr row dropped its evidence", view.Texts())
	}
}

func TestClaudeMissingOrMismatchedHistoryKeepsSelectedRow(t *testing.T) {
	tests := []struct {
		name   string
		change func(*claudeFixtureActivity)
	}{
		{"missing saved history", func(fixture *claudeFixtureActivity) { fixture.saved = nil }},
		{"mismatched saved history", func(fixture *claudeFixtureActivity) {
			fixture.saved[0].Session.Ref.ID = "29bd6470-1727-43e1-b58b-a0c1a1c563a1"
		}},
		{"saved history for another tool", func(fixture *claudeFixtureActivity) { fixture.saved[0].Session.Tool = "codex" }},
		{"unavailable saved history", func(fixture *claudeFixtureActivity) { fixture.saved[0].Availability = activity.Unavailable }},
		{"unrelated later root", func(fixture *claudeFixtureActivity) {
			unrelated := fixture.saved[0]
			unrelated.Session.Ref.ID = "29bd6470-1727-43e1-b58b-a0c1a1c563a1"
			fixture.saved = append(fixture.saved, unrelated)
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a := New(false)
			a.setManagementTool("claude")
			a.setManagementSection(managementSessions)
			report := demoClaudeSessionView()
			wanted := report.Rows[0]
			report.fixtureActivity = func(japanese bool) claudeFixtureActivity {
				fixture := demoClaudeFixtureActivity(japanese)
				test.change(&fixture)
				return fixture
			}
			view := func(c *ui.Context) {
				if a.claudeTimelineSelection != nil {
					a.ManagementView(c)
					return
				}
				a.claudeSessionsView(c, report)
			}
			tt := ui.NewTester(view, 650, 720)
			const entry = "Open saved activity · side-project / Input validation"
			if err := tt.Click(entry); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText("Saved activity unavailable") || !tt.HasText(a.text("claudeStatusIdle")) ||
				!tt.HasText("side-project") || len(a.claudeTimeline.projections) != 0 {
				t.Fatal("missing history hid the selected session or showed unrelated activity", tt.Texts())
			}
			if err := tt.Click("Process observations"); err != nil {
				t.Fatal(err)
			}
			if len(a.claudeTimeline.projections) != 1 || a.claudeTimeline.projections[0].Session.Ref.ID != wanted.ID ||
				!tt.HasText(a.text("claudeStatusIdle")) {
				t.Fatal("missing saved work changed the separate process observations", tt.Texts())
			}
			other := wanted
			other.ID, other.fixtureKey = "29bd6470-1727-43e1-b58b-a0c1a1c563a1", "other-fixture-observation"
			report.Rows = append([]claudeSessionDisplayRow{other}, report.Rows...)
			tt.Key(0, ui.KeyEscape)
			if a.claudeTimelineSelection != nil || !tt.Focused(entry) || a.managementFocusTarget != wanted.fixtureKey {
				t.Fatal("return did not restore the opening row after a list reorder")
			}
			if _, ok := tt.AccessByRole(ui.RoleHeading, "side-project / Input validation"); !ok {
				t.Fatal("the verified session's work name was missing from the list")
			}
			if _, ok := tt.AccessByRole(ui.RoleHeading, "side-project"); !ok {
				t.Fatal("the unrelated session in the same workspace inherited the work name")
			}
			tt.Key(0, ui.KeyEnter)
			if a.claudeTimelineSelection == nil || a.claudeTimelineSelection.row.ID != wanted.ID {
				t.Fatal("keyboard re-entry selected a different row")
			}
		})
	}
}

func TestClaudeSavedSubagentsKeepTheirOwnRecords(t *testing.T) {
	a := New(true)
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	tt := ui.NewTesterWith(a.ManagementView, 360, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	if err := tt.Click("保存した作業記録を開く、side-project / 入力検証"); err != nil {
		t.Fatal(err)
	}
	const children = "サブエージェント（2 件）"
	const nested = "仕様調査 / サブエージェント（1 件）"
	const research = "仕様調査、操作を開く"
	const leaf = "入力例の確認、操作を開く"
	assertSavedDetail := func(trail, path string) {
		t.Helper()
		if a.claudeTimeline.selected == nil || !tt.HasText(trail) || !tt.HasText("読み込み: "+path) ||
			!tt.HasText("応答あり") || !tt.HasText("Claude の保存履歴") || !tt.HasText("記録の詳細・架空データ") {
			t.Fatal("child detail lost its own record or saved-history provenance", tt.Texts())
		}
		for _, forbidden := range []string{"parent_id:", "session_id:", claudeSavedResearchID, claudeSavedResearchGrandchildID} {
			if tt.HasText(forbidden) {
				t.Fatalf("child detail exposed internal identity %q", forbidden)
			}
		}
	}
	dir := os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR")
	writeTestPNG(t, dir, "claude-subagents-collapsed-360-ja", tt.Image())
	const contextHelp = "観測の詳細"
	for i := 0; i < 20 && !tt.Focused(contextHelp); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(contextHelp) || tt.HasText("取得元の候補、claude agents --json") {
		t.Fatal("keyboard could not reach the initially closed observation help")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText("/code/side-project") || !tt.HasText("取得元の候補、claude agents --json") {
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
	const requirements = "internal/requirements.go"
	readRequirements := activityAccessibleName(t, a.Japanese, tt, "読み込み: "+requirements+"、応答あり")
	if err := tt.Click(readRequirements); err != nil {
		t.Fatal(err)
	}
	assertSavedDetail("side-project / 入力検証 > 仕様調査", requirements)
	direct := a.claudeTimeline.selected.Session
	if direct.Parent == nil || *direct.Parent != a.claudeTimeline.projections[0].Session.Ref {
		t.Fatal("direct record lost its projected spawner", direct)
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(readRequirements) {
		t.Fatal("Back did not focus the exact child record")
	}
	for i := 0; i < 5 && !tt.Focused(nested); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(nested) {
		t.Fatal("keyboard could not reach the requirements child's subagent disclosure")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Scroll(viewport.Bounds.X+20, viewport.Bounds.Y+20, 0, 147)
	tt.Frame()
	if err := tt.Click(leaf); err != nil {
		t.Fatal(err)
	}
	const examples = "internal/examples.go"
	read := activityAccessibleName(t, a.Japanese, tt, "読み込み: "+examples+"、応答あり")
	if err := tt.Click(read); err != nil {
		t.Fatal(err)
	}
	assertSavedDetail("side-project / 入力検証 > 仕様調査 > 入力例の確認", examples)
	if parent := a.claudeTimeline.selected.Session.Parent; parent == nil || *parent != direct.Ref ||
		tt.HasText("終了未観測") || tt.HasText("読み込み: "+requirements) {
		t.Fatal("nested record lost its projected spawner or inherited other activity", tt.Texts())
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

func TestClaudeSavedCompetingGrandchildClaimHidesOnlyDisputedBranch(t *testing.T) {
	branches := claudeSavedBranches()
	transcript := branches[0].direct.Transcript
	records := strings.SplitN(transcript, "\n", 3)
	if len(records) < 3 || !strings.Contains(records[0], "toolu_research_delegate") || !strings.Contains(records[1], claudeSavedResearchGrandchildID) {
		t.Fatal("requirements fixture is missing its grandchild launch")
	}
	competing := strings.NewReplacer(
		"toolu_research_delegate", "toolu_research_competing_delegate",
		claudeSavedResearchGrandchildID, claudeSavedGrandchildID,
		"T14:29:08", "T14:32:06",
		"T14:29:09", "T14:32:07",
	)
	branches[0].direct.Transcript += competing.Replace(records[0] + "\n" + records[1] + "\n")
	a := New(true)
	defer a.Close()
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	report := demoClaudeSessionView()
	report.fixtureActivity = func(japanese bool) claudeFixtureActivity {
		fixture := demoClaudeFixtureActivity(japanese)
		fixture.saved = projectClaudeSavedBranches(claudeSavedExample(japanese), japanese, branches)
		return fixture
	}
	view := func(c *ui.Context) {
		if a.claudeTimelineSelection != nil {
			a.ManagementView(c)
			return
		}
		a.claudeSessionsView(c, report)
	}
	tt := ui.NewTester(view, 360, 620)
	for _, control := range []string{"保存した作業記録を開く、side-project / 入力検証", "サブエージェント（2 件）"} {
		if err := tt.Click(control); err != nil {
			t.Fatal(err)
		}
	}
	for _, child := range []struct{ name, read string }{
		{"仕様調査", "読み込み: internal/requirements.go、応答あり"},
		{"境界値の確認", "読み込み: internal/input_test.go、終了未観測"},
	} {
		open := child.name + "、操作を開く"
		if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, open); !ok || !disclosure.Focusable || disclosure.Expanded {
			t.Fatalf("verified direct child %q lost its action disclosure: %+v", child.name, disclosure)
		}
		if err := tt.Click(open); err != nil {
			t.Fatal(err)
		}
		activityAccessibleName(t, a.Japanese, tt, child.read)
		if err := tt.Click(child.name + "、操作を閉じる"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleDisclosure, "境界値の確認 / サブエージェント（1 件）"); ok {
		t.Fatal("disputed grandchild is still disclosed under the boundary child")
	}
	if len(a.claudeTimeline.projections) != 4 || tt.HasText("回帰ケースの確認") {
		t.Fatal("the saved timeline must keep just the undisputed grandchild", tt.Texts())
	}
	for _, control := range []string{"仕様調査 / サブエージェント（1 件）", "入力例の確認、操作を開く"} {
		if err := tt.Click(control); err != nil {
			t.Fatal(err)
		}
	}
	activityAccessibleName(t, a.Japanese, tt, "読み込み: internal/examples.go、応答あり")
}

func TestClaudeFictionalTimelineReconcilesReplacement(t *testing.T) {
	for _, scenario := range []string{"Saved work", "Process observations"} {
		t.Run(scenario, func(t *testing.T) {
			a := New(false)
			a.setManagementTool("claude")
			a.setManagementSection(managementSessions)
			tt := ui.NewTester(a.ManagementView, 560, 560)
			for _, label := range []string{"Open saved activity · side-project / Input validation", scenario} {
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			advance := a.text("claudeAdvanceObservation")
			if err := tt.Click(advance); err != nil {
				t.Fatal(err)
			}
			tab, found := tt.AccessByRole(ui.RoleTab, scenario)
			if !found || !tab.Selected || !tt.HasText(a.text("claudeStatusWaiting")) || !tt.HasText("Input needed") ||
				a.claudeTimelineSelection == nil || a.claudeTimelineSelection.row.ID != demoClaudeSessionID {
				t.Fatal("same-conversation refresh lost selection or kept an old status", tt.Texts())
			}
			if scenario == "Process observations" {
				latest := latestProjectedActivityRow(a.claudeTimeline.projections[0])
				at := demoClaudeObservedAt(len(demoClaudeProcessStates))
				if latest.Label != "Waiting for input" || !latest.ObservedAt.Equal(at) {
					t.Fatal("process timeline did not end with the replacement observation", latest)
				}
			}
			// /clear changes the conversation, while the PID, launch time, and
			// working directory remain constant and the old pane report still exists.
			previous := a.claudeTimelineSelection.row
			if err := tt.Click(advance); err != nil {
				t.Fatal(err)
			}
			replacement := a.claudeFixtureObservation.Rows[0]
			if replacement.fixtureProcess != previous.fixtureProcess || replacement.CWD != previous.CWD ||
				replacement.ID != demoClaudeClearedID || !slices.ContainsFunc(a.claudeFixtureObservation.Rows, func(row claudeSessionDisplayRow) bool {
				return row.ID == previous.ID && row.stale
			}) {
				t.Fatal("fixture did not represent a new conversation in the same process")
			}
			if a.claudeTimelineSelection != nil || len(a.claudeTimeline.projections) != 0 ||
				tt.HasText("Process observations") || !tt.HasText(a.text("claudeStatusBusy")) ||
				!tt.Focused(a.text("claudeTimeline")) {
				t.Fatal("changed UUID kept old activity or failed to focus the replacement row", tt.Texts())
			}
			staleStatus, found := tt.Access(a.text("claudeStatusWaiting"))
			if !found || staleStatus.Description != a.text("claudeHerdrFixtureSource") || !tt.HasText(a.text("sessionsStale")) {
				t.Fatal("the old pane's waiting report was not marked stale in the collapsed list", tt.Texts())
			}
			if err := tt.Click(a.text("claudeTimeline")); err != nil {
				t.Fatal(err)
			}
			if a.claudeTimelineSelection == nil || a.claudeTimelineSelection.row.ID != demoClaudeClearedID ||
				len(a.claudeTimeline.projections) != 0 {
				t.Fatal("the replacement conversation inherited old activity")
			}
		})
	}
}

func TestClaudeFictionalTimelineReplacementWithoutMatchingProcess(t *testing.T) {
	const entry = "Open saved activity · side-project / Input validation"
	a := New(false)
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	tt := ui.NewTester(a.ManagementView, 560, 560)
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	previous := a.claudeTimelineSelection.row
	process := demoClaudeLaunch
	process.pid++
	report := demoClaudeSessionViewAt(claudeFixtureInitial, process)
	replacement := report.Rows[0]
	if replacement.fixtureProcess != process || replacement.ID != previous.ID || replacement.CWD != previous.CWD {
		t.Fatal("synthetic input PID change was not preserved alongside the same conversation metadata")
	}
	a.replaceClaudeFixtureObservation(report)
	tt.Frame()
	if a.claudeTimelineSelection != nil || len(a.claudeTimeline.projections) != 0 ||
		!tt.Focused(a.text("claudeObservationDetails")) {
		t.Fatal("matching UUID from a different process retained stale activity or lost list focus", tt.Texts())
	}
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("side-project / Input validation") || len(a.claudeTimeline.projections) == 0 ||
		a.claudeTimeline.projections[0].Session.Ref.ID != previous.ID {
		t.Fatal("reopening the same conversation lost its saved work", tt.Texts())
	}
	if err := tt.Click("Process observations"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Process observations unavailable") || len(a.claudeTimeline.projections) != 0 {
		t.Fatal("reopening under a different PID attached the original launch's trace", tt.Texts())
	}
}

func TestClaudeFictionalTimelineDiscardsUnboundSavedReplacement(t *testing.T) {
	for _, test := range []struct {
		name    string
		fixture func(bool) claudeFixtureActivity
	}{
		{"missing", nil},
		{"different UUID", func(japanese bool) claudeFixtureActivity {
			fixture := demoClaudeFixtureActivity(japanese)
			fixture.saved[0].Session.Ref.ID = demoClaudeClearedID
			return fixture
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := New(false)
			a.setManagementTool("claude")
			a.setManagementSection(managementSessions)
			tt := ui.NewTester(a.ManagementView, 560, 640)
			for _, label := range []string{("Open saved activity" + testSeparator(a.Japanese) + "side-project / Input validation"), "side-project / Input validation / Show actions"} {
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			action := activityAccessibleName(t, a.Japanese, tt, "Edit: internal/input.go / Response recorded")
			if err := tt.Click(action); err != nil {
				t.Fatal(err)
			}

			report := demoClaudeSessionViewAt(claudeFixtureStatusChanged, demoClaudeLaunch)
			a.replaceClaudeFixtureObservation(report)
			tt.Frame()
			if a.claudeTimeline.selected == nil || !tt.HasText("Edit: internal/input.go") {
				t.Fatal("same saved evidence did not retain the selected record", tt.Texts())
			}

			report.fixtureActivity = test.fixture
			a.replaceClaudeFixtureObservation(report)
			tt.Frame()
			saved, found := tt.AccessByRole(ui.RoleTab, "Saved work")
			if a.claudeTimelineSelection == nil || a.claudeTimeline.selected != nil || !found || !saved.Selected ||
				!tt.HasText(a.text("claudeStatusWaiting")) || !tt.HasText("Saved activity unavailable") ||
				tt.HasText("Edit: internal/input.go") {
				t.Fatal("same-session refresh retained unbound saved activity or lost the selected tab", tt.Texts())
			}
		})
	}
}

func TestClaudeFictionalTimelineDismissedOnManagementTransition(t *testing.T) {
	const entry = "Open saved activity · side-project / Input validation"
	for _, test := range []struct {
		name       string
		transition func(*App)
		focus      string
	}{
		{"close", (*App).CloseManagement, ""},
		{"application hide", func(a *App) { a.DismissClaudeTimeline() }, entry},
		{"switch feedback", (*App).ShowManagementOperation, ""},
		{"tool change", func(a *App) { a.setManagementTool("codex") }, ""},
		{"first CLI snapshot", func(a *App) { a.applyQuota(quotaSnapshot{}) }, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := New(false)
			a.setManagementTool("claude")
			a.setManagementSection(managementSessions)
			tt := ui.NewTester(a.ManagementView, 560, 500)
			if err := tt.Click(entry); err != nil {
				t.Fatal(err)
			}
			if test.focus != "" {
				// Exercise restoring the row without a saved management focus request.
				a.managementFocusTarget = ""
			}
			test.transition(a)
			tt.Frame()
			if a.claudeTimelineSelection != nil || len(a.claudeTimeline.projections) != 0 || !tt.HasText("Management") {
				t.Fatal("management transition retained the fictional preview")
			}
			if test.focus != "" && !tt.Focused(test.focus) {
				t.Fatalf("management transition did not focus %q", test.focus)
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
			for _, dark := range []bool{false, true} {
				a := New(true)
				view := func(c *ui.Context) {
					c.SetTheme(nativeTheme(c.Theme(), c.Preferences()))
					theme := c.Theme()
					ui.Column(c).Fill().Lang("ja").Font("Hiragino Sans").TextColor(theme.Text).Background(theme.Background).Padding(theme.Space(4)).Children(func() {
						a.claudeSessionsView(c, test.report)
					})
				}
				theme := "light"
				if dark {
					theme = "dark"
				}
				tt := ui.NewTesterWith(view, 360, 500, ui.TesterOptions{Dark: dark})
				if test.report.State == "available" || test.report.State == "partial" {
					details := a.text("claudeObservationDetails")
					info, ok := tt.AccessByRole(ui.RoleDisclosure, details)
					if !ok || !info.Focusable || info.Expanded || tt.HasText(a.text("claudeSessionsSource")) ||
						tt.HasText(a.text("claudeSessionsAuth")) || tt.HasText(a.text("claudeSessionsObserved")) {
						t.Fatal("observation details leaked into the compact list or lost their control", info)
					}
					if test.report.State == "partial" && !tt.HasText(a.text("claudeSessionsPartial")) ||
						test.report.Truncated && !tt.HasText(a.text("claudeSessionsTruncated")) ||
						len(test.report.Rows) == 0 && !test.report.Truncated && !tt.HasText(a.text("claudeSessionsEmpty")) {
						t.Fatal("compact list omitted an exceptional state", tt.Texts())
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
					if !tt.HasText(a.text("observed")+"  "+now.Local().Format("01/02 15:04")) || !tt.HasText(a.text("claudeSessionsAuth")) {
						t.Fatal("observation details omitted source time or login limits")
					}
				}
				for _, label := range append(test.want, "取得元の候補、claude agents --json", "実際のログイン先・取得対象の範囲は不明です。") {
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

func TestClaudeSavedEscapeUsesFocusedChild(t *testing.T) {
	a := New(true)
	a.ReturnOverview = func() { t.Error("Escape left management from an embedded activity") }
	a.setManagementTool("claude")
	a.setManagementSection(managementSessions)
	tt := ui.NewTesterWith(a.ManagementView, 820, 1200, ui.TesterOptions{})
	const children = "サブエージェント（2 件）"
	const researchOpen = "仕様調査、操作を開く"
	const researchClose = "仕様調査、操作を閉じる"
	const boundaryOpen = "境界値の確認、操作を開く"
	const boundaryClose = "境界値の確認、操作を閉じる"
	const entry = "保存した作業記録を開く、side-project / 入力検証"
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	a.managementFocusTarget = "management-overview"
	tt.Frame()
	if !tt.Focused(a.text("managementOverview")) {
		t.Fatal("fixture did not move focus outside the embedded activity")
	}
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection == nil {
		t.Fatal("Escape on the management header dismissed the embedded activity")
	}
	for _, label := range []string{children, researchOpen, boundaryOpen} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	researchRow := activityAccessibleName(t, a.Japanese, tt, "読み込み: internal/requirements.go、応答あり")
	for i := 0; i < 32 && !tt.Focused(researchRow); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(researchRow) {
		t.Fatal("keyboard did not reach the research record")
	}
	if research, ok := tt.AccessByRole(ui.RoleDisclosure, researchClose); !ok || !research.Expanded {
		t.Fatal("research actions must start expanded")
	}
	if boundary, ok := tt.AccessByRole(ui.RoleDisclosure, boundaryClose); !ok || !boundary.Expanded {
		t.Fatal("boundary actions must start expanded")
	}
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection == nil {
		t.Fatal("Escape left Claude saved activity")
	}
	research, researchFound := tt.AccessByRole(ui.RoleDisclosure, researchOpen)
	boundary, boundaryFound := tt.AccessByRole(ui.RoleDisclosure, boundaryClose)
	if !researchFound || research.Expanded || !tt.Focused(researchOpen) || !boundaryFound || !boundary.Expanded {
		t.Fatalf("Escape should close and focus research while keeping boundary expanded; research collapsed=%t, research focused=%t, boundary expanded=%t, boundary focused=%t",
			researchFound && !research.Expanded, tt.Focused(researchOpen), boundaryFound && boundary.Expanded, tt.Focused(boundaryOpen))
	}
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection == nil || !tt.Focused(boundaryOpen) {
		t.Fatal("with focus on collapsed actions, Escape did not collapse and focus the selected boundary actions")
	}
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineSelection != nil || !tt.Focused(entry) {
		t.Fatal("Escape did not restore the Tool entry after the child actions closed")
	}
}
