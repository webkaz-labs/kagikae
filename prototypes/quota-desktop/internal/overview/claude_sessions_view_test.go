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
	if tt.HasText("架空データ") || tt.HasText("取得元から返された一覧は空です。") || tt.HasText(a.text("sessionsRead")) {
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
			want:    []string{"架空データ", "取得元から返された一覧は一部のみです。", "取得元で件数を制限しています。他にもセッションが存在する場合があります。"},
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
