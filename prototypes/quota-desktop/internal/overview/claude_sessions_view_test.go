package overview

import (
	"context"
	"os"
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
	if tt.HasText("架空データ") || tt.HasText("Claudeの架空タイムラインを開く") || tt.HasText("取得元から返された一覧は空です。") || tt.HasText(a.text("sessionsRead")) {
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

	const entry = "Claudeの架空タイムラインを開く"
	const back = "ツールに戻る"
	renderDir := os.Getenv("KAE_CLAUDE_TRIAL_RENDER_DIR")
	writeTestPNG(t, renderDir, "claude-tool-with-timeline-ja", tt.Image())
	if err := tt.Click(entry); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"タイムライン試作・架空データ", "実行中", "入力待ち", "待機中"} {
		if !tt.HasText(label) {
			t.Fatalf("missing fictional timeline label %q", label)
		}
	}
	if !tt.Focused(back) || tt.HasText("現在のCodex") || tt.HasText("架空の例") || tt.HasText("AI 作業名") {
		t.Fatal("timeline opened with the wrong focus or source controls", tt.Texts())
	}

	card := demoClaudeSessionView()
	projection := a.claudeTimeline.projections[0]
	latest := latestProjectedActivityRow(projection)
	if projection.Session.Ref.ID != card.Rows[0].ID || !latest.ObservedAt.Equal(card.ObservedAt) || latest.Label != "待機中" || card.Rows[0].Status != "idle" {
		t.Fatal("the timeline does not end at the latest observation shown in Tool")
	}
	writeTestPNG(t, renderDir, "claude-management-timeline-ja", tt.Image())

	const row = "入力待ち / 状態の観測"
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
	tt.Key(0, ui.KeyEscape)
	if a.claudeTimelineOpen || !tt.Focused(entry) {
		t.Fatal("Escape did not restore the Claude Tool entry")
	}
	tt.Key(0, ui.KeyEnter)
	if err := tt.Click(back); err != nil {
		t.Fatal(err)
	}
	if a.claudeTimelineOpen || !tt.Focused(entry) {
		t.Fatal("Back did not restore focus to the caller")
	}
}

func TestClaudeFictionalTimelineDismissedOnManagementTransition(t *testing.T) {
	for _, test := range []struct {
		name       string
		transition func(*App)
	}{
		{"close", (*App).CloseManagement},
		{"switch feedback", (*App).ShowManagementOperation},
		{"first CLI snapshot", func(a *App) { a.applyQuota(quotaSnapshot{}) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := New(false)
			a.setManagementTool("claude")
			a.setManagementSection(managementTool)
			tt := ui.NewTester(a.ManagementView, 560, 500)
			if err := tt.Click("Open fictional Claude timeline"); err != nil {
				t.Fatal(err)
			}
			test.transition(a)
			tt.Frame()
			if a.claudeTimelineOpen || len(a.claudeTimeline.projections) != 0 || !tt.HasText("Management") {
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
			}
		})
	}
}
