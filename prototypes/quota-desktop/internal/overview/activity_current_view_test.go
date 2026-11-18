package overview

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func currentStructureFixture(count int) *ActivityPreview {
	result := currentFixture()
	template := result.Batch.Events[0]
	result.Batch.Events = nil
	for index := 0; index < count; index++ {
		event := template
		event.ID = fmt.Sprintf("record-%x", index)
		event.Label = "other"
		event.Kind = activity.ToolRequest
		if index%2 == 1 {
			event.Kind = activity.ToolResponse
			event.Label = "code_unclassified"
		}
		result.Batch.Events = append(result.Batch.Events, event)
	}
	projection, _ := currentActivityProjection(result)
	a := NewCurrentActivityPreview(true)
	a.current.started = true
	a.projections = []activity.Projection{projection}
	a.selectedSession = projection.Session.Ref
	return a
}

func TestCurrentStructureCollapsedRecordsStayUnspecified(t *testing.T) {
	a := currentStructureFixture(80)
	tt := ui.NewTester(a.View, 450, 500)
	for _, text := range []string{"PJ・テーマ未取得", "ログイン・作業結果は不明", "内容未特定の記録", "ツールの記録 80 件", "観測の欠落", "作業の区切り・目的は不明"} {
		if !tt.HasText(text) {
			t.Fatal("required unknown or coverage state missing", text)
		}
	}
	for _, text := range []string{"観測に欠落", "main-app", "入力検証の見直し", "入力エラー時の設定画面を改善", "AI 作業名", "呼出の記録", "応答の記録", "コマンド終了", "private"} {
		if tt.HasText(text) {
			t.Fatal("fiction or expanded detail escaped", text)
		}
	}
	context, _ := tt.Find("PJ・テーマ未取得")
	group, ok := tt.Find("内容未特定の記録")
	if !ok || context.Y >= group.Y || group.Y+group.H > 450 {
		t.Fatal("hierarchy outside compact window", context, group)
	}
	writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-collapsed-80", tt.Image())
	if err := tt.Click("観測の欠落"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("観測に欠落") {
		t.Fatal("coverage details unavailable")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused("観測の欠落") {
		t.Fatal("coverage back focus")
	}
}

func TestCurrentStructureDisclosureMetadataAndFocus(t *testing.T) {
	a := NewCurrentActivityPreview(true)
	projection, _ := currentActivityProjection(currentFixture())
	a.current.started = true
	a.projections = []activity.Projection{projection}
	a.selectedSession = projection.Session.Ref
	tt := ui.NewTester(a.View, 450, 700)
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, "現在のセッション / 記録を開く"); !ok || disclosure.Expanded {
		t.Fatal("collapsed records do not expose their disclosure state")
	}
	if err := tt.Click("現在のセッション / 記録を開く"); err != nil {
		t.Fatal(err)
	}
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, "現在のセッション / 記録を閉じる"); !ok || !disclosure.Expanded {
		t.Fatal("expanded records do not expose their disclosure state")
	}
	if !tt.HasText("呼出の記録") || !tt.HasText("応答の記録") || !tt.HasText("コード・未分類") {
		t.Fatal("approved record detail missing")
	}
	writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-expanded-safe-records", tt.Image())
	record := "コマンド / 呼出の記録"
	if err := tt.Click(record); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("ツールの分類: コマンド") || tt.HasText("private") {
		t.Fatal("restricted detail or focus missing")
	}
	writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-restricted-detail", tt.Image())
	tt.Key(0, ui.KeyEscape)
	if a.selected != nil || !tt.Focused(record) {
		t.Fatal("detail back focus")
	}
	if err := tt.Click("現在のセッション / 記録を閉じる"); err != nil {
		t.Fatal(err)
	}
	if a.expanded[projection.Session.Ref] || !tt.Focused("現在のセッション / 記録を開く") {
		t.Fatal("reclick collapse focus")
	}
	if err := tt.Click("現在のセッション / 記録を開く"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if a.expanded[projection.Session.Ref] || !tt.Focused("現在のセッション / 記録を開く") {
		t.Fatal("Escape collapse focus")
	}
}

func TestCurrentStructureEmptyUnavailableAndReadability(t *testing.T) {
	for _, tc := range []struct {
		name        string
		count       int
		unavailable bool
		width       int
		scale       float32
		contrast    bool
	}{{"empty", 0, false, 450, 1, false}, {"unavailable", 0, true, 450, 1, false}, {"narrow-highcontrast", 80, false, 360, 1.5, true}} {
		t.Run(tc.name, func(t *testing.T) {
			a := currentStructureFixture(tc.count)
			if tc.unavailable {
				result := currentFixture()
				result.Batch.Availability = activity.Unavailable
				projection, _ := currentActivityProjection(result)
				a.projections = []activity.Projection{projection}
			}
			tt := ui.NewTesterWith(a.View, tc.width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale, HighContrast: tc.contrast, ReduceMotion: true}})
			if !tt.HasText("PJ・テーマ未取得") {
				t.Fatal("unobtained context hidden")
			}
			if tc.unavailable && !tt.HasText("観測できません") {
				t.Fatal("unavailable relabelled empty")
			}
			if !tc.unavailable && tc.count == 0 && !tt.HasText("取得範囲にツールの記録なし") {
				t.Fatal("empty observation state missing")
			}
			if tc.count == 0 && tt.HasText("内容未特定の記録") {
				t.Fatal("invented record group")
			}
			if tc.count > 0 {
				r, ok := tt.Find("内容未特定の記録")
				if !ok || r.X < 0 || r.X+r.W > float32(tc.width) {
					t.Fatal("narrow title clipped", r)
				}
			}
			if strings.Contains(strings.Join(tt.Texts(), " "), "private") {
				t.Fatal("private metadata escaped")
			}
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-"+tc.name, tt.Image())
		})
	}
	a := NewCurrentActivityPreview(true)
	tt := ui.NewTester(a.View, 450, 500)
	if !tt.HasText("PJ・テーマ未取得") || tt.HasText("内容未特定の記録") {
		t.Fatal("pending state invented content")
	}
}

func TestCurrentReportedLocationHeadsRecordsAndEmptyReadings(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, count := range []int{0, 80} {
			t.Run(fmt.Sprintf("japanese=%t/records=%d", japanese, count), func(t *testing.T) {
				a := currentStructureFixture(count)
				a.Japanese = japanese
				a.current.workingDirectory = "/code/side-project"
				returned := false
				a.ReturnOverview = func() { returned = true }
				tt := ui.NewTester(a.View, 450, 500)
				if !tt.HasText(a.text("Working location: side-project", "作業場所: side-project")) || tt.HasText(a.text("Records with unspecified content", "内容未特定の記録")) {
					t.Fatal("reported location is not the available context heading")
				}
				for _, label := range []string{
					a.text("Project and theme not obtained", "PJ・テーマ未取得"),
					a.summary(a.projections[0]),
					a.text("Observation gap", "観測の欠落"),
					a.text("Saved records from the app's launching Codex session · Selected account link unverified", "アプリを起動した Codex セッションの保存記録・選択アカウントとの対応は未確認"),
				} {
					if !tt.HasText(label) {
						t.Fatal("unknown context or approved evidence missing", label)
					}
				}
				if strings.Contains(strings.Join(tt.Texts(), " "), "/code/") {
					t.Fatal("full path escaped restricted detail")
				}
				locationLabel := a.text("Working location: side-project", "作業場所: side-project")
				for _, node := range tt.AccessAll() {
					if strings.Contains(node.Name+node.Value+node.Description, "/code/") {
						t.Fatal("full path escaped through accessibility metadata")
					}
				}
				if len(activityTopicInput(a.projections[0]).Events) != 0 {
					t.Fatal("neutral records reached model descriptors")
				}
				if count > 0 {
					if !tt.HasText(a.text("Work boundaries and purpose unknown", "作業の区切り・目的は不明")) {
						t.Fatal("unknown work semantics missing")
					}
					open := a.text("Current session / Show records", "現在のセッション / 記録を開く")
					node, ok := tt.Access(open)
					if !ok || node.Role != ui.RoleDisclosure || !node.Focusable || !strings.Contains(node.Description, locationLabel) {
						t.Fatal("location missing from disclosure accessibility metadata", node)
					}
					if err := tt.Click(open); err != nil {
						t.Fatal(err)
					}
					tt.Key(0, ui.KeyEscape)
					if !tt.Focused(open) {
						t.Fatal("disclosure return focus missing")
					}
				}
				if count == 0 {
					if _, ok := tt.Access(locationLabel); !ok {
						t.Fatal("empty reading location is not accessible")
					}
				}
				if err := tt.Click(a.text("Return to overview", "概要に戻る")); err != nil {
					t.Fatal(err)
				}
				if !returned {
					t.Fatal("overview Back action missing")
				}
			})
		}
	}
}
