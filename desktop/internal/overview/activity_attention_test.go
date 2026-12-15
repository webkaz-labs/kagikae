package overview

import (
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

func attentionRef(id string) activity.SessionRef {
	return activity.SessionRef{Source: "s", Kind: "k", ID: id}
}

func attentionProjection(id string, parent *activity.SessionRef, rows ...activity.Row) activity.Projection {
	return activity.Projection{Session: activity.Session{Ref: attentionRef(id), Parent: parent}, Rows: rows}
}

// projectedCommand projects one finished command with the given exit code.
func projectedCommand(t *testing.T, id, name string, parent *activity.SessionRef, exit int) activity.Projection {
	t.Helper()
	at := time.Date(2026, 11, 17, 14, 30, 0, 0, time.Local)
	event := activity.Event{
		ID: id + "-cmd", Kind: activity.Action, Operation: activity.Command, Phase: activity.Finished,
		ActionID: id + "-cmd", ActorRef: id, TurnID: "turn", Label: "go test ./...", ObservedAt: at, OccurredAt: &at,
		Result: &activity.Result{ExitCode: &exit},
	}
	projection, err := activity.Project(attentionRef(id), activity.Batch{
		Session:      activity.Session{Ref: attentionRef(id), Tool: "codex", Name: name, Parent: parent},
		Availability: activity.Available, ObservedAt: at, Events: []activity.Event{event},
	})
	if err != nil {
		t.Fatal(err)
	}
	return projection
}

func TestSortAttentionFirstKeepsSourceOrderOnBothSides(t *testing.T) {
	failedExit := 2
	request := activity.Row{Kind: activity.InputRequest}
	failed := activity.Row{Kind: activity.Action, Result: &activity.Result{ExitCode: &failedExit}}
	root, quietB := attentionRef("root"), attentionRef("quiet-b")
	groups, valid := groupActivitySessions([]activity.Projection{
		attentionProjection("quiet-a", nil), attentionProjection("failed", nil, failed), attentionProjection("quiet-b", nil),
		attentionProjection("asks", nil, request), attentionProjection("root", nil),
		attentionProjection("c-quiet", &root), attentionProjection("c-failed", &root, failed),
		attentionProjection("deep", &quietB, request),
	})
	if !valid {
		t.Fatal("grouping failed")
	}
	sortAttentionFirst(groups)
	var got []string
	for _, group := range groups {
		got = append(got, group.projection.Session.Ref.ID)
	}
	// quiet-b and root hold a request or a failure only in a descendant.
	if want := []string{"failed", "quiet-b", "asks", "root", "quiet-a"}; !slices.Equal(got, want) {
		t.Fatalf("root order %v, want %v", got, want)
	}
	if target, open, ok := firstAttention(groups, nil); !ok || target.ID != "failed" || len(open) != 0 {
		t.Fatalf("first attention %v %v %v", target, open, ok)
	}
	rootIndex := slices.IndexFunc(groups, func(g activitySessionGroup) bool { return g.projection.Session.Ref == root })
	if first := groups[rootIndex].children[0].projection.Session.Ref.ID; first != "c-failed" {
		t.Fatalf("subagents were not ordered: first is %q", first)
	}
	if !groups[rootIndex].failed || groups[rootIndex].input {
		t.Fatal("a group must carry the kinds of its descendants")
	}
	if target, open, ok := firstAttention(groups[1:2], nil); !ok || target.ID != "deep" || len(open) != 1 || open[0].ID != "quiet-b" {
		t.Fatalf("a request under a quiet parent must open the parent: %v %v %v", target, open, ok)
	}
}

func TestActivityAttentionBandAndTimeNote(t *testing.T) {
	for _, tc := range []struct {
		japanese                bool
		band, parent, oldFooter string
	}{
		{false, "Input requests 1 · Failed actions 1", "Parent session / Input validation / Show actions", "Observed times are labelled. Reports do not verify results."},
		{true, "入力要求 1 件・実行失敗 1 件", "親セッション / 入力検証、操作を開く", "取得時刻には「観測」を表示。報告と結果は区別します。"},
	} {
		a := NewActivityPreview(tc.japanese)
		for _, size := range [][2]int{{450, 560}, {360, 560}} {
			tt := ui.NewTester(a.View, size[0], size[1])
			writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "attention-"+a.text("en", "ja")+"-"+strconv.Itoa(size[0]), tt.Image())
			band, ok := tt.AccessByRole(ui.RoleButton, tc.band)
			if !ok {
				t.Fatalf("attention band %q is missing", tc.band)
			}
			if band.Bounds.X < 0 || band.Bounds.X+band.Bounds.W > float32(size[0]) {
				t.Fatalf("attention band %q is clipped: %+v", tc.band, band.Bounds)
			}
			if tt.HasText(tc.oldFooter) {
				t.Fatal("the time note is still a footer")
			}
		}
		tt := ui.NewTester(a.View, 450, 560)
		if !hasAccessDescription(tt, a.timeNote()) {
			t.Fatal("the list lost the time note")
		}
		// The tooltip of a time shows the note.
		// fixture の親の記録時刻（2026-11-17T05:33:00Z）を、実行環境の現地時刻で表示する。
		parentClock := time.Date(2026, 11, 17, 5, 33, 0, 0, time.UTC).Local().Format("15:04")
		clock, ok := tt.Find(a.text("Recorded ", "記録 ") + parentClock)
		if !ok {
			t.Fatal("the parent's time is not drawn")
		}
		tt.Move(clock.X+clock.W/2, clock.Y+clock.H/2)
		tt.Advance(2 * time.Second)
		if !tt.HasText(a.timeNote()) {
			t.Fatal("hovering a time did not show the note")
		}
		tt.Move(0, 0)
		// Select another session first, so that the click is what moves it.
		research := a.projections[1].Session.Ref
		a.selectedSession = research
		if err := tt.Click(tc.band); err != nil {
			t.Fatal(err)
		}
		if !tt.Focused(tc.parent) {
			t.Fatal("the band did not move focus to the first session with a failure")
		}
		if a.selectedSession != a.projections[0].Session.Ref {
			t.Fatal("the band did not select the first session with a failure")
		}
	}
}

func TestActivityClaudeStateKeepsItsOwnTimeNote(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := NewActivityPreview(japanese)
		a.setScenario("claude-state")
		tt := ui.NewTester(a.View, 450, 560)
		note := a.text("Each time shows when the state was observed.", "時刻はそれぞれの状態を観測した時刻です。")
		if tt.HasText(note) {
			t.Fatal("the Claude state note is still a footer")
		}
		if !hasAccessDescription(tt, note) {
			t.Fatal("the Claude state note is missing from the list description")
		}
	}
}

func TestActivityAttentionOrdersTheListAndTheBandOpensTheParent(t *testing.T) {
	holder := attentionRef("holder")
	for _, japanese := range []bool{false, true} {
		a := NewActivityPreview(japanese)
		a.projections = []activity.Projection{
			projectedCommand(t, "quiet", "Quiet", nil, 0),
			projectedCommand(t, "holder", "Holder", nil, 0),
			projectedCommand(t, "broken", "Broken", &holder, 1),
		}
		a.selectedSession = a.projections[0].Session.Ref
		tt := ui.NewTester(a.View, 450, 640)
		quietAt, quietOK := tt.Find("Quiet")
		holderAt, holderOK := tt.Find("Holder")
		if !quietOK || !holderOK || holderAt.Y >= quietAt.Y {
			t.Fatal("the parent holding a failed child is not drawn before the quiet one", holderAt, quietAt)
		}
		brokenOpen := "Broken" + testItemSlash(a.Japanese) + a.text("Show actions", "操作を開く")
		if _, ok := tt.AccessByRole(ui.RoleDisclosure, brokenOpen); ok {
			t.Fatal("the failed child should start behind its closed section")
		}
		section, ok := tt.AccessByRole(ui.RoleDisclosure, a.text("Subagents (1)", "サブエージェント（1 件）"))
		if !ok {
			t.Fatal("the closed subagent section is missing")
		}
		if want := "Broken" + a.text(" · ", "・") + a.text("Failed action", "実行失敗"); section.Description != want {
			t.Fatalf("the closed section describes %q, want %q", section.Description, want)
		}
		band := a.text("Failed actions 1", "実行失敗 1 件")
		if err := tt.Click(band); err != nil {
			t.Fatal(err)
		}
		if !a.subagentsOpen[holder] || !tt.Focused(brokenOpen) {
			t.Fatal("the band did not open the parent's section and focus the failed child")
		}
	}
}

func TestActivityAttentionBandReachesTheManagementTab(t *testing.T) {
	a := NewActivityPreview(false)
	a.setScenario("claude-saved")
	a.returnToTool = func() {}
	tt := ui.NewTester(a.View, 450, 560)
	if !hasAccessDescription(tt, "Go to the first session with a request or failure") {
		t.Fatal("the saved-work tab orders its sessions but states no reason")
	}
}

func TestActivityDetailsKeepTheCounts(t *testing.T) {
	a := NewActivityPreview(true)
	row := a.projections[0].Rows[0]
	a.selected = &activitySelection{Session: a.projections[0].Session, Row: row}
	tt := ui.NewTester(a.View, 450, 560)
	if !tt.HasText("3 セッション、入力要求 1 件・実行失敗 1 件") {
		t.Fatal("opening a record dropped the counts")
	}
}

func TestActivityClaudeSavedDetailsKeepTheCounts(t *testing.T) {
	for _, management := range []bool{false, true} {
		a := NewActivityPreview(false)
		a.setScenario("claude-saved")
		if management {
			a.returnToTool = func() {}
		}
		input, failed := a.attentionCounts()
		if input+failed == 0 {
			t.Fatal("the saved-work example holds no request or failure")
		}
		a.selected = &activitySelection{Session: a.projections[0].Session, Row: a.projections[0].Rows[0]}
		tt := ui.NewTester(a.View, 450, 560)
		if !tt.HasText(a.attentionText()) && !tt.HasText("Saved tool calls and responses / "+a.attentionText()) {
			t.Fatalf("opening a saved record dropped the counts (management=%t)", management)
		}
	}
}

func TestActivityAttentionBandIsAbsentWithoutAttention(t *testing.T) {
	a := NewActivityPreview(true)
	a.setScenario("review")
	tt := ui.NewTester(a.View, 450, 560)
	if hasAccessDescription(tt, "最初の該当セッションへ移動") {
		t.Fatal("a band appeared without a request or failure")
	}
	if !tt.HasText("1 セッション") {
		t.Fatal("the session count line is missing")
	}
}
