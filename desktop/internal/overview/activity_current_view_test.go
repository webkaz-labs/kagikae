package overview

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
)

func TestCurrentSourceChangeRequiresFreshDedicatedWindow(t *testing.T) {
	for _, tc := range []struct {
		name, recovery, focus string
		resident, japanese    bool
	}{
		{"resident", "Return to overview and reopen Current Codex records.", "Return to overview", true, false},
		{"resident Japanese", "概要に戻り、「現在の Codex の記録」を開き直してください。", "概要に戻る", true, true},
		{"standalone", "Close this window and reopen it from the same Codex session.", "About these records", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewCurrentActivityPreview(tc.japanese)
			t.Cleanup(a.Close)
			if tc.resident {
				a.ReturnOverview = a.Close
			}
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
			a.current.now = func() time.Time { return now }
			result := currentFixture()
			result.WorkingDirectory = "/code/side-project"
			reads, closes := 0, 0
			a.StartCurrent(func(context.Context) currentactivity.Result {
				reads++
				if reads == 1 {
					return result
				}
				return currentactivity.Result{Batch: activity.Batch{Availability: activity.Unavailable}, Reason: "source_changed"}
			}, func() { closes++ })
			receiveUpdate(t, updates)()
			tt := ui.NewTesterWith(a.View, 360, 450, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			if err := tt.Click(a.text("Open the last record", "最後の記録を開く")); err != nil {
				t.Fatal(err)
			}
			tt.Key(ui.Cmd, ui.KeyR)
			receiveUpdate(t, updates)()
			tt.Frame()
			if !tt.HasText(tc.recovery) || !tt.Focused(tc.focus) || tt.HasText("/code/side-project") {
				t.Fatal("source change did not present and focus recovery", tt.Texts())
			}
			if refresh, ok := tt.Access(a.text("Refresh", "再取得")); !ok || !refresh.Disabled {
				t.Fatal("same-window refresh was still offered", refresh)
			}
			now = now.Add(2 * time.Second)
			tt.Key(ui.Cmd, ui.KeyR)
			a.ActivateCurrent()
			if a.current.loading || a.current.reason != currentUnsafeBinding {
				t.Fatal("activation or shortcut started another read")
			}
			tt.Key(0, ui.KeyEnter)
			if tc.resident && (!a.closed || closes != 1) {
				t.Fatal("keyboard return did not close the previous lifetime")
			}
			if !tc.resident && !a.current.contextOpen {
				t.Fatal("keyboard did not open the information disclosure")
			}
			if reads != 2 {
				t.Fatal("expected only the initial and failed reads", reads)
			}
		})
	}
}

func TestCurrentSavedRecordDigest(t *testing.T) {
	for _, tc := range []struct {
		width       int
		missingTime bool
		previousDay bool
	}{{360, false, false}, {450, false, false}, {360, true, false}, {360, false, true}} {
		t.Run(fmt.Sprintf("width=%d/missing-time=%t/previous-day=%t", tc.width, tc.missingTime, tc.previousDay), func(t *testing.T) {
			result := currentFixture()
			result.WorkingDirectory = "/code/side-project"
			observed := time.Date(2026, 11, 17, 12, 0, 0, 0, time.Local).UTC()
			result.Batch.ObservedAt = observed
			older := observed.Add(-2 * time.Hour)
			latest := observed.Add(-time.Hour)
			if tc.previousDay {
				latest = observed.AddDate(0, 0, -1)
			}
			result.Batch.Events = []activity.Event{
				{ID: "record-1", Kind: activity.ToolRequest, Label: "read", ObservedAt: observed, OccurredAt: &older},
				{ID: "record-2", Kind: activity.ToolResponse, Label: "search", ObservedAt: observed, OccurredAt: &older},
				{ID: "coverage-3", Kind: activity.Gap, ObservedAt: observed},
				{ID: "record-4", Kind: activity.ToolRequest, Label: "edit", ObservedAt: observed, OccurredAt: &older},
				{ID: "record-5", Kind: activity.ToolRequest, Label: "coordination", ObservedAt: observed, OccurredAt: &older},
				{ID: "record-6", Kind: activity.AgentLifecycle, Label: "completed", ObservedAt: observed, OccurredAt: &older},
				{ID: "record-7", Kind: activity.ToolRequest, Label: "code_unclassified", ObservedAt: observed, OccurredAt: &older},
				{ID: "record-8", Kind: activity.ToolResponse, Label: "command", ObservedAt: observed, OccurredAt: &latest},
			}
			recordTime := "記録 " + latest.Local().Format("15:04")
			if tc.previousDay {
				recordTime = "記録 " + latest.Local().Format("01/02 15:04")
			}
			if tc.missingTime {
				result.Batch.Events[len(result.Batch.Events)-1].OccurredAt = nil
				recordTime = "記録時刻不明"
			}
			projection, _ := currentActivityProjection(result)
			a := NewCurrentActivityPreview(true)
			a.current.started = true
			a.current.workingDirectory = result.WorkingDirectory
			a.projections = []activity.Projection{projection}
			a.selectedSession = projection.Session.Ref
			tt := ui.NewTester(a.View, tc.width, 650)
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("current-digest-%d-missing-%t-old-%t", tc.width, tc.missingTime, tc.previousDay), tt.Image())
			heading, ok := tt.AccessByRole(ui.RoleHeading, "作業場所: side-project")
			context, contextOK := tt.AccessByRole(ui.RoleDisclosure, "この記録について")
			digest, digestOK := tt.Find("コマンド / 応答の記録")
			disclosure, disclosureOK := tt.Find("記録を開く")
			if !ok || !contextOK || !digestOK || !disclosureOK || heading.Bounds.X >= context.Bounds.X || heading.Bounds.Y >= digest.Y || digest.Y >= disclosure.Y {
				t.Fatal("working location, topic context, digest and disclosure are out of order", heading, context, digest, disclosure)
			}
			for _, visible := range []string{"最後の記録（取得範囲）", recordTime, "作業記録 7 件・不完全な観測", "読み込み・検索 2 件", "編集 1 件", "コマンド 1 件", "エージェント連携 2 件", "残りの記録 1 件", "分類を押すと記録を絞り込めます。", "観測の欠落", "読み取った範囲の外の記録は表示していないため、抜けている操作があるかもしれません。"} {
				r, ok := tt.Find(visible)
				if !ok || r.X < 0 || r.X+r.W > float32(tc.width) || r.Y+r.H > 650 {
					t.Fatalf("digest item %q is absent or clipped: %+v", visible, r)
				}
			}
			if !hasAccessDescription(tt, a.gapReason()+"記録の詳細を開く") {
				t.Fatal("the gap row's spoken description lost its reason")
			}
			if tt.HasText("記録 "+observed.Local().Format("15:04")) || tt.HasText("編集 / 呼出の記録") {
				t.Fatal("collection time labelled as record time or details left open")
			}
			const openLatest = "最後の記録を開く"
			latestButton, ok := tt.AccessByRole(ui.RoleButton, openLatest)
			if !ok || !latestButton.Focusable || !strings.Contains(latestButton.Description, recordTime) {
				t.Fatal("the latest record is not a direct, focusable route", latestButton)
			}
			if err := tt.Click(openLatest); err != nil {
				t.Fatal(err)
			}
			path, pathOK := tt.Find("作業ディレクトリ: /code/side-project")
			observedTime, observedOK := tt.Find("観測時刻: " + observed.Local().Format("01/02 15:04"))
			back, backOK := tt.AccessByRole(ui.RoleButton, "戻る")
			if !pathOK || !observedOK || !backOK || back.Bounds.W >= float32(tc.width)/3 || path.Y >= observedTime.Y || !tt.HasText("コマンド / 応答の記録") || !tt.Focused("戻る") {
				t.Fatal("latest detail lost its working location or record", tt.Texts())
			}
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("current-latest-detail-%d-missing-%t-old-%t", tc.width, tc.missingTime, tc.previousDay), tt.Image())
			if tc.missingTime {
				tt.Key(0, ui.KeyEscape)
			} else if err := tt.Click("戻る"); err != nil {
				t.Fatal(err)
			}
			if a.selected != nil || !tt.Focused(openLatest) || a.expanded[projection.Session.Ref] || tt.HasText("作業ディレクトリ: /code/side-project") {
				t.Fatal("return lost the latest-record control or exposed the full path in the list")
			}
			if err := tt.Click("エージェント連携 2 件"); err != nil {
				t.Fatal(err)
			}
			const notice = "サブエージェントの完了通知 / 活動通知の記録"
			if !tt.Focused("全件を表示") || !tt.HasText("連携 / 呼出の記録") || !tt.HasText(notice) || !tt.HasText("観測の欠落") || tt.HasText("編集 / 呼出の記録") {
				t.Fatal("coordination filter did not isolate its records and keep coverage visible")
			}
			if err := tt.Click(activityAccessibleName(t, a.Japanese, tt, notice)); err != nil {
				t.Fatal(err)
			}
			if _, ok := tt.AccessByRole(ui.RoleHeading, notice); !ok {
				t.Fatal("subagent notice did not open as lifecycle metadata")
			}
			tt.Key(0, ui.KeyEscape)
			returned := false
			if tc.width == 450 {
				a.returnToSession = func() { returned = true }
				tt.Frame()
				tt.Key(0, ui.KeyEscape)
			} else if err := tt.Click("記録を閉じる"); err != nil {
				t.Fatal(err)
			}
			if returned || a.current.recordFilter != "" || !tt.Focused("エージェント連携 2 件") {
				t.Fatal("closing the filtered list did not restore its category in the same session")
			}
			if err := tt.Click("記録を開く"); err != nil {
				t.Fatal(err)
			}
			var previous float32
			for _, detail := range []string{"読み込み / 呼出の記録", "検索 / 応答の記録", "観測の欠落", "編集 / 呼出の記録", "連携 / 呼出の記録", notice, "コード・未分類 / 呼出の記録", "コマンド / 応答の記録"} {
				r, ok := tt.Find(activityAccessibleName(t, a.Japanese, tt, detail))
				if !ok || r.Y <= previous {
					t.Fatalf("expanded record %q is absent or outside source order: %+v", detail, r)
				}
				previous = r.Y
			}
		})
	}
}

func TestCurrentRecordGroupsKeepSourceOrderAndDetail(t *testing.T) {
	fixture := currentFixture()
	at := fixture.Batch.ObservedAt
	recorded := at.Add(-5 * time.Minute)
	earlier := at.Add(-15 * time.Minute)
	fixture.Batch.Events = []activity.Event{
		{ID: "record-1", Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &earlier},
		{ID: "record-2", Kind: activity.ToolResponse, Label: "search", ObservedAt: at, OccurredAt: &at},
		{ID: "coverage-3", Kind: activity.Gap, ObservedAt: at},
		{ID: "record-4", Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &at},
		{ID: "record-5", Kind: activity.ToolRequest, Label: "edit", ObservedAt: at, OccurredAt: &at},
		{ID: "record-6", Kind: activity.ToolResponse, Label: "edit", ObservedAt: at, OccurredAt: &at},
		{ID: "record-7", Kind: activity.ToolRequest, Label: "command", ObservedAt: at, OccurredAt: &recorded},
		{ID: "record-8", Kind: activity.ToolResponse, Label: "command", ObservedAt: at},
	}
	for _, width := range []int{360, 450} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			projection, _ := currentActivityProjection(fixture)
			a := NewCurrentActivityPreview(true)
			a.Japanese = true
			a.current.started = true
			a.projections = []activity.Projection{projection}
			a.selectedSession = projection.Session.Ref
			tt := ui.NewTester(a.View, width, 710)
			if err := tt.Click("記録を開く"); err != nil {
				t.Fatal(err)
			}
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("current-record-groups-%d", width), tt.Image())
			latest := float32(-1)
			for _, item := range []struct {
				role  ui.Role
				label string
			}{
				{ui.RoleHeading, "読み込み・検索の記録 2 件"},
				{ui.RoleHeading, "編集の記録 2 件"},
				{ui.RoleHeading, "コマンドの記録 2 件"},
			} {
				node, ok := tt.AccessByRole(item.role, item.label)
				if !ok || node.Bounds.Y <= latest || node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > float32(width) {
					t.Fatalf("record missing or out of source order: %q %+v", item.label, node.Bounds)
				}
				latest = node.Bounds.Y
			}
			readBase := a.rowLabel(activity.Row{Kind: activity.ToolRequest, Label: "read"}) + " / " + a.resultLabel(activity.Row{Kind: activity.ToolRequest})
			readNames := map[string]bool{}
			for _, node := range tt.AccessAll() {
				if node.Role == ui.RoleButton && strings.HasPrefix(node.Name, readBase+testSeparator(a.Japanese)) {
					readNames[node.Name] = true
				}
			}
			firstRead := activity.Row{Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &earlier}
			secondRead := activity.Row{Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &at}
			nameFor := func(row activity.Row) string {
				return a.rowLabel(row) + " / " + a.resultLabel(row) + testSeparator(a.Japanese) + a.timeLabel(row)
			}
			if len(readNames) != 2 || !readNames[nameFor(firstRead)] || !readNames[nameFor(secondRead)] {
				t.Fatalf("same action rows are not distinguished by their recorded times: %+v", readNames)
			}
			commandRequest := activity.Row{Kind: activity.ToolRequest, Label: "command", ObservedAt: at, OccurredAt: &recorded}
			commandRequestName := nameFor(commandRequest)
			if err := tt.Click(commandRequestName); err != nil {
				t.Fatal(err)
			}
			header, ok := tt.AccessByRole(ui.RoleHeading, "コマンド / 呼出の記録")
			recordTime, timed := tt.Find("記録時刻: " + recorded.Local().Format("01/02 15:04"))
			collectionTime, seen := tt.Find("観測時刻: " + at.Local().Format("01/02 15:04"))
			if !ok || !timed || !seen || header.Bounds.Y >= recordTime.Y || recordTime.Y >= collectionTime.Y || header.Bounds.X+header.Bounds.W > float32(width) {
				t.Fatal("timed request heading or original time missing", header, recordTime)
			}
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("detail-request-%d", width), tt.Image())
			tt.Key(0, ui.KeyEscape)
			if !tt.Focused(commandRequestName) {
				t.Fatal("leaving a timed request did not focus the originating record")
			}
			commandResponse := activity.Row{Kind: activity.ToolResponse, Label: "command", ObservedAt: at}
			commandResponseName := nameFor(commandResponse)
			if err := tt.Click(commandResponseName); err != nil {
				t.Fatal(err)
			}
			header, ok = tt.AccessByRole(ui.RoleHeading, "コマンド / 応答の記録")
			missing, unknown := tt.Find("記録時刻不明")
			observed, seen := tt.Find("観測時刻: " + at.Local().Format("01/02 15:04"))
			if !ok || !unknown || !seen || header.Bounds.Y >= missing.Y || missing.Y >= observed.Y || observed.X+observed.W > float32(width) || tt.HasText("記録時刻: "+at.Local().Format("01/02 15:04")) || tt.HasText("記録時刻: "+recorded.Local().Format("01/02 15:04")) {
				t.Fatal("untimed response confused record time and observation time", header, missing, observed)
			}
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("detail-response-missing-time-%d", width), tt.Image())
			recordKey := a.selected.CurrentKey
			fullProjection := projection
			projection.Rows = append(projection.Rows[:6:6], projection.Rows[7:]...)
			a.projections[0] = projection
			tt.Frame()
			if a.selected == nil || a.selected.CurrentKey != recordKey || !tt.HasText("コマンド / 応答の記録") {
				t.Fatal("a change in adjacent records hid the selected record")
			}
			tt.Key(0, ui.KeyEscape)
			if !tt.Focused(commandResponseName) || tt.HasText("コマンドの記録 2 件") {
				t.Fatal("leaving a changed group did not restore focus to the same record")
			}
			for _, refresh := range []struct {
				projection activity.Projection
				grouped    bool
			}{{fullProjection, true}, {projection, false}} {
				a.projections[0] = refresh.projection
				tt.Frame()
				if !tt.Focused(commandResponseName) || tt.HasText("コマンドの記録 2 件") != refresh.grouped {
					t.Errorf("the same list row lost focus after grouping changed to %t", refresh.grouped)
				}
			}
		})
	}
}

func TestCurrentRecordAccessibleNamesIncludeEventTimeEnglish(t *testing.T) {
	fixture := currentFixture()
	at := fixture.Batch.ObservedAt
	earlier := at.Add(-15 * time.Minute)
	fixture.Batch.Events = []activity.Event{
		{ID: "record-1", Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &earlier},
		{ID: "record-2", Kind: activity.ToolResponse, Label: "search", ObservedAt: at, OccurredAt: &at},
		{ID: "record-3", Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &at},
	}
	projection, _ := currentActivityProjection(fixture)
	a := NewCurrentActivityPreview(false)
	a.Japanese = false
	a.current.started = true
	a.projections = []activity.Projection{projection}
	a.selectedSession = projection.Session.Ref
	tt := ui.NewTester(a.View, 450, 500)
	if err := tt.Click(a.text("Show records", "記録を開く")); err != nil {
		t.Fatal(err)
	}

	first := activity.Row{Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &earlier}
	second := activity.Row{Kind: activity.ToolRequest, Label: "read", ObservedAt: at, OccurredAt: &at}
	nameFor := func(row activity.Row) string {
		return a.rowLabel(row) + " / " + a.resultLabel(row) + testSeparator(a.Japanese) + a.timeLabel(row)
	}
	for _, name := range []string{nameFor(first), nameFor(second)} {
		if node, ok := tt.AccessByRole(ui.RoleButton, name); !ok || node.Name != name {
			t.Fatalf("English accessible name omits or mislabels event time %q: %+v", name, node)
		}
	}
	if nameFor(first) == nameFor(second) {
		t.Fatal("different event times produced the same accessible name")
	}
	if err := tt.Click(nameFor(second)); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(nameFor(second)) {
		t.Fatal("Escape did not restore focus to the time-specific record")
	}
}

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

func TestCurrentStructureCollapsedRecordsKeepCoverage(t *testing.T) {
	a := currentStructureFixture(80)
	tt := ui.NewTester(a.View, 450, 500)
	for _, text := range []string{"作業場所不明", "ツールの記録 80 件", "コード・未分類 / 応答の記録", "観測の欠落"} {
		if !tt.HasText(text) {
			t.Fatal("required unknown or coverage state missing", text)
		}
	}
	for _, text := range []string{"PJ・テーマ未取得", "ログイン・作業結果は不明", "作業の区切り・目的は不明", "観測に欠落", "main-app", "入力検証の見直し", "入力エラー時の設定画面を改善", "AI 作業名", "呼出の記録", "コマンド終了", "private"} {
		if tt.HasText(text) {
			t.Fatal("fiction or expanded detail escaped", text)
		}
	}
	context, helpOK := tt.AccessByRole(ui.RoleDisclosure, "この記録について")
	group, ok := tt.Find("作業場所不明")
	if !ok || !helpOK || group.X >= context.Bounds.X || context.Bounds.Y+context.Bounds.H > 450 {
		t.Fatal("hierarchy outside compact window", context, group)
	}
	writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-collapsed-80", tt.Image())
	if err := tt.Click("この記録について"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("観測の欠落"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("観測に欠落") || a.current.contextOpen {
		t.Fatal("coverage details unavailable")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused("観測の欠落") {
		t.Fatal("coverage back focus")
	}
	if err := tt.Click("観測の欠落"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("この記録について"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if a.selected == nil || a.current.contextOpen || !tt.Focused("この記録について") {
		t.Fatal("Escape left the detail while its help was open")
	}
}

func TestCurrentStructureDisclosureMetadataAndFocus(t *testing.T) {
	a := NewCurrentActivityPreview(true)
	projection, _ := currentActivityProjection(currentFixture())
	a.current.started = true
	a.projections = []activity.Projection{projection}
	a.selectedSession = projection.Session.Ref
	tt := ui.NewTester(a.View, 450, 700)
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, "記録を開く"); !ok || disclosure.Expanded {
		t.Fatal("collapsed records do not expose their disclosure state")
	}
	if err := tt.Click("記録を開く"); err != nil {
		t.Fatal(err)
	}
	if disclosure, ok := tt.AccessByRole(ui.RoleDisclosure, "記録を閉じる"); !ok || !disclosure.Expanded {
		t.Fatal("expanded records do not expose their disclosure state")
	}
	if !tt.HasText("呼出の記録") || !tt.HasText("応答の記録") || !tt.HasText("コード・未分類") {
		t.Fatal("approved record detail missing")
	}
	writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-expanded-safe-records", tt.Image())
	record := activityAccessibleName(t, a.Japanese, tt, "コマンド / 呼出の記録")
	if err := tt.Click(record); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("戻る") || !tt.HasText("コマンド / 呼出の記録") || tt.HasText("private") {
		t.Fatal("restricted detail or focus missing")
	}
	writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), "current-restricted-detail", tt.Image())
	tt.Key(0, ui.KeyEscape)
	if a.selected != nil || !tt.Focused(record) {
		t.Fatal("detail back focus")
	}
	if err := tt.Click("記録を閉じる"); err != nil {
		t.Fatal(err)
	}
	if a.expanded[projection.Session.Ref] || !tt.Focused("記録を開く") {
		t.Fatal("reclick collapse focus")
	}
	if err := tt.Click("記録を開く"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if a.expanded[projection.Session.Ref] || !tt.Focused("記録を開く") {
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
			if _, ok := tt.AccessByRole(ui.RoleDisclosure, "この記録について"); !ok || tt.HasText("PJ・テーマ未取得") {
				t.Fatal("unobtained context hidden")
			}
			if tc.unavailable && !tt.HasText("観測できません") {
				t.Fatal("unavailable relabelled empty")
			}
			if !tc.unavailable && tc.count == 0 && !tt.HasText("取得範囲にツールの記録なし") {
				t.Fatal("empty observation state missing")
			}
			if tc.count == 0 && tt.HasText("作業場所不明") {
				t.Fatal("invented record group")
			}
			if tc.count > 0 {
				r, ok := tt.Find("作業場所不明")
				if _, ok := tt.AccessByRole(ui.RoleHeading, "作業場所不明"); !ok {
					t.Fatal("location uncertainty lost its accessible heading")
				}
				topicBounds, topicVisible := tt.Find("テーマ未取得")
				if !ok || r.X < 0 || r.X+r.W > float32(tc.width) || !topicVisible || topicBounds.X < r.X+r.W || topicBounds.X+topicBounds.W > float32(tc.width) {
					t.Fatal("location or theme uncertainty clipped or overlapped", r, topicBounds)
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
	if !tt.HasText("現在の呼出元の確認待ち") || tt.HasText("PJ・テーマ未取得") || tt.HasText("作業場所不明") {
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
				locationLabel := a.text("Working location: side-project", "作業場所: side-project")
				if _, ok := tt.AccessByRole(ui.RoleHeading, locationLabel); !ok || !tt.HasText("side-project") || tt.HasText(a.text("Working location unknown", "作業場所不明")) {
					t.Fatal("reported location is not the available context heading")
				}
				for _, label := range []string{
					a.summary(a.projections[0]),
					a.text("Theme not obtained", "テーマ未取得"),
					a.text("Observation gap", "観測の欠落"),
					a.text(("Saved records from the app's launching Codex session" + testSeparator(a.Japanese) + "Selected account link unverified"), "アプリを起動した Codex セッションの保存記録・選択アカウントとの対応は未確認"),
				} {
					if !tt.HasText(label) {
						t.Fatal("unknown context or approved evidence missing", label)
					}
				}
				if strings.Contains(strings.Join(tt.Texts(), " "), "/code/") {
					t.Fatal("full path escaped restricted detail")
				}
				for _, node := range tt.AccessAll() {
					if strings.Contains(node.Name+node.Value+node.Description, "/code/") {
						t.Fatal("full path escaped through accessibility metadata")
					}
				}
				if len(activityTopicInput(a.projections[0]).Events) != 0 {
					t.Fatal("neutral records reached model descriptors")
				}
				writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("current-location-ja%t-records%d", japanese, count), tt.Image())
				help := a.text("About these records", "この記録について")
				if err := tt.Click(help); err != nil {
					t.Fatal(err)
				}
				for _, label := range []string{
					a.text("Project and theme not obtained", "PJ・テーマ未取得"),
					a.text("Work boundaries and purpose unknown", "作業の区切り・目的は不明"),
					a.text("Login and work outcomes unknown", "ログイン・作業結果は不明"),
				} {
					if !tt.HasText(label) {
						t.Fatal("context explanation missing", label)
					}
				}
				tt.Key(0, ui.KeyEscape)
				if !tt.Focused(help) || a.current.contextOpen || returned {
					t.Fatal("Escape did not close context help in place")
				}
				if count > 0 {
					open := a.text("Show records", "記録を開く")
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

func TestCurrentDigestCategoryOpensFilteredRecords(t *testing.T) {
	result := currentFixture()
	result.Batch.Events = nil
	add := func(kind activity.Kind, label string) {
		prefix := "record-"
		if kind == activity.Gap {
			prefix = "coverage-"
		}
		result.Batch.Events = append(result.Batch.Events, activity.Event{
			ID: fmt.Sprintf("%s%x", prefix, len(result.Batch.Events)+1), Kind: kind, Label: label, ObservedAt: result.Batch.ObservedAt,
		})
	}
	for range 15 {
		add(activity.ToolRequest, "read")
	}
	add(activity.ToolResponse, "edit")
	add(activity.Gap, "partial_coverage")
	for range 15 {
		add(activity.ToolRequest, "search")
	}
	add(activity.ToolResponse, "command")
	projection, _ := currentActivityProjection(result)
	// Model a projection with a recorded failure; the current-reader allowlist
	// still does not import results from saved log payloads.
	projection.Rows[len(projection.Rows)-2].Result = &activity.Result{ToolError: true}
	for _, width := range []int{360, 450} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a := NewCurrentActivityPreview(true)
			a.current.started = true
			a.projections = []activity.Projection{projection}
			ref := projection.Session.Ref
			a.selectedSession = ref
			tt := ui.NewTester(a.View, width, 650)
			if err := tt.Click("編集 1 件"); err != nil {
				t.Fatal(err)
			}
			if !tt.Focused("全件を表示") || tt.HasText("読み込み / 呼出の記録") || tt.HasText("検索 / 呼出の記録") {
				t.Fatal("category navigation failed", a.focusTarget)
			}
			for _, label := range []string{"編集 / 応答の記録", "コマンド / ツールの実行失敗", "観測の欠落"} {
				if _, ok := tt.AccessByRole(ui.RoleButton, activityAccessibleName(t, a.Japanese, tt, label)); !ok {
					t.Fatal("missing", label)
				}
			}
			writeTestPNG(t, os.Getenv("KAE_CURRENT_STRUCTURE_RENDER_DIR"), fmt.Sprintf("current-filtered-edit-%d", width), tt.Image())
			editResponse := activityAccessibleName(t, a.Japanese, tt, "編集 / 応答の記録")
			if err := tt.Click(editResponse); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEscape)
			if !tt.Focused(editResponse) || a.current.recordFilter != "edit" {
				t.Fatal("back lost exact row or filter")
			}
			if err := tt.Click("全件を表示"); err != nil {
				t.Fatal(err)
			}
			if !tt.Focused("記録を閉じる") || !tt.HasText("読み込み・検索の記録 15 件") {
				t.Fatal("all records not restored")
			}
			if err := tt.Click("記録を閉じる"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("読み込み・検索 30 件"); err != nil {
				t.Fatal(err)
			}
			var groups, gaps int
			for _, node := range tt.AccessAll() {
				if node.Role == ui.RoleHeading && node.Name == "読み込み・検索の記録 15 件" {
					groups++
				}
				if node.Role == ui.RoleButton && strings.HasPrefix(node.Name, "観測の欠落、") {
					if groups != gaps+1 {
						t.Fatal("gap lost its source position", groups, gaps)
					}
					gaps++
				}
			}
			if groups != 2 || gaps != 2 || tt.HasText("編集 / 応答の記録") {
				t.Fatal("filtered groups crossed observation boundary", groups, gaps)
			}
			a.Close()
			if a.current.recordFilter != "" {
				t.Fatal("closed current session retained filter")
			}
		})
	}
}

func TestCurrentFilterReconcilesAfterRefresh(t *testing.T) {
	result := currentFixture()
	event := func(id string, kind activity.Kind, category string) activity.Event {
		return activity.Event{ID: id, Kind: kind, Label: category, ObservedAt: result.Batch.ObservedAt}
	}
	edit := event("record-1", activity.ToolRequest, "edit")
	response := event("record-2", activity.ToolResponse, "edit")
	command := event("record-3", activity.ToolRequest, "command")
	result.Batch.Events = []activity.Event{edit, response, command}
	a := NewCurrentActivityPreview(true)
	t.Cleanup(a.Close)
	queue := make(chan func(), 1)
	a.Publish = func(fn func()) { queue <- fn }
	a.StartCurrent(func(context.Context) currentactivity.Result { return result }, nil)
	(<-queue)()
	tt := ui.NewTester(a.View, 360, 500)
	if err := tt.Click("編集 2 件"); err != nil {
		t.Fatal(err)
	}
	editResponse := activityAccessibleName(t, a.Japanese, tt, "編集 / 応答の記録")
	if err := tt.Click(editResponse); err != nil {
		t.Fatal(err)
	}
	key := a.selected.CurrentKey
	refresh := func(events ...activity.Event) {
		result.Batch.Events = events
		a.RefreshCurrent()
		(<-queue)()
		tt.Frame()
	}
	response.Label = "other"
	refresh(response, command, event("record-4", activity.ToolRequest, "edit"))
	if a.selected == nil || a.selected.CurrentKey != key || a.current.recordFilter != "" {
		t.Fatal("reclassification lost the exact detail or hid its return row")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(activityAccessibleName(t, a.Japanese, tt, "その他 / 応答の記録")) {
		t.Fatal("Back did not focus the reclassified response", a.focusTarget)
	}
	if err := tt.Click("記録を閉じる"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("編集 1 件"); err != nil {
		t.Fatal(err)
	}
	refresh(response, command)
	if a.current.recordFilter != "" || !tt.Focused("記録を閉じる") {
		t.Fatal("empty category retained a hidden filter or focus", a.focusTarget)
	}
	if err := tt.Click("記録を閉じる"); err != nil {
		t.Fatal(err)
	}
	original := response
	original.Label = "edit"
	refresh(edit, original, command)
	if err := tt.Click("編集 2 件"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(activityAccessibleName(t, a.Japanese, tt, "編集 / 応答の記録")) || a.selected != nil {
		t.Fatal("list response did not receive keyboard focus", a.focusTarget)
	}
	result.Batch.Events = []activity.Event{response, command, event("record-4", activity.ToolRequest, "edit")}
	tt.Key(ui.Cmd, ui.KeyR)
	(<-queue)()
	tt.Frame()
	if a.current.recordFilter != "" || !tt.Focused(activityAccessibleName(t, a.Japanese, tt, "その他 / 応答の記録")) {
		t.Fatal("refresh hid the focused reclassified response", a.focusTarget)
	}
	if err := tt.Click("記録を閉じる"); err != nil {
		t.Fatal(err)
	}
	a.focusTarget = currentFilterPrefix + "edit"
	tt.Frame()
	if !tt.Focused("編集 1 件") {
		t.Fatal("could not focus the category before refresh")
	}
	refresh(response, command)
	if !tt.Focused("記録を開く") {
		t.Fatal("refresh lost focus after its category disappeared", a.focusTarget)
	}
	returned := false
	a.returnToSession = func() { returned = true }
	if err := tt.Click("記録を開く"); err != nil {
		t.Fatal(err)
	}
	refresh()
	if tt.HasText("記録を閉じる") {
		t.Fatal("gap-only refresh still renders the record list")
	}
	tt.Key(0, ui.KeyEscape)
	if !returned {
		t.Fatal("a hidden record list swallowed Escape")
	}
}
