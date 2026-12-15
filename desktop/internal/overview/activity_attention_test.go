package overview

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

func attentionProjection(id string, parent *activity.SessionRef, rows ...activity.Row) activity.Projection {
	return activity.Projection{
		Session: activity.Session{Ref: activity.SessionRef{Source: "s", Kind: "k", ID: id}, Parent: parent},
		Rows:    rows,
	}
}

func TestSortAttentionFirstKeepsSourceOrderOnBothSides(t *testing.T) {
	failedExit := 2
	request := activity.Row{Kind: activity.InputRequest}
	failed := activity.Row{Kind: activity.Action, Result: &activity.Result{ExitCode: &failedExit}}
	root := attentionProjection("root", nil)
	child := func(id string, rows ...activity.Row) activity.Projection {
		return attentionProjection(id, &root.Session.Ref, rows...)
	}
	grandchild := attentionProjection("deep", &activity.SessionRef{Source: "s", Kind: "k", ID: "quiet-b"}, request)
	groups, valid := groupActivitySessions([]activity.Projection{
		attentionProjection("quiet-a", nil), attentionProjection("failed", nil, failed), attentionProjection("quiet-b", nil),
		attentionProjection("asks", nil, request), root, child("c-quiet"), child("c-failed", failed), grandchild,
	})
	if !valid {
		t.Fatal("grouping failed")
	}
	sortAttentionFirst(groups)
	var got []string
	for _, group := range groups {
		got = append(got, group.projection.Session.Ref.ID)
	}
	// quiet-b holds a request only in a descendant, so it counts as needing attention.
	if want := []string{"failed", "quiet-b", "asks", "root", "quiet-a"}; !slices.Equal(got, want) {
		t.Fatalf("root order %v, want %v", got, want)
	}
	if target, open, ok := firstAttention(groups, nil); !ok || target.ID != "failed" || len(open) != 0 {
		t.Fatalf("first attention %v %v %v", target, open, ok)
	}
	for _, group := range groups {
		if group.projection.Session.Ref.ID == "root" {
			if first := group.children[0].projection.Session.Ref.ID; first != "c-failed" {
				t.Fatalf("subagents were not ordered: first is %q", first)
			}
		}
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
		{true, "入力要求 1 件・実行失敗 1 件", "親セッション / 入力検証 / 操作を開く", "取得時刻には「観測」を表示。報告と結果は区別します。"},
	} {
		a := NewActivityPreview(tc.japanese)
		for _, size := range [][2]int{{450, 560}, {360, 560}} {
			tt := ui.NewTester(a.View, size[0], size[1])
			writeTestPNG(t, os.Getenv("KAE_ACTIVITY_RENDER_DIR"), "attention-"+a.text("en", "ja")+"-"+string(rune('0'+size[0]/100)), tt.Image())
			band, ok := tt.AccessByRole(ui.RoleButton, tc.band)
			if !ok || band.Bounds.X < 0 || band.Bounds.X+band.Bounds.W > float32(size[0]) {
				t.Fatalf("attention band %q is missing or clipped: %+v", tc.band, band)
			}
			if tt.HasText(tc.oldFooter) {
				t.Fatal("the time note is still a footer")
			}
		}
		tt := ui.NewTester(a.View, 450, 560)
		noted := false
		for _, node := range tt.AccessAll() {
			noted = noted || node.Description == a.timeNote()
		}
		if !noted {
			t.Fatal("the list lost the time note")
		}
		if err := tt.Click(tc.band); err != nil {
			t.Fatal(err)
		}
		if !tt.Focused(tc.parent) || a.selectedSession != a.projections[0].Session.Ref {
			t.Fatal("the band did not move to the first session with a failure")
		}
	}
}

func TestActivityAttentionBandIsAbsentWithoutAttention(t *testing.T) {
	a := NewActivityPreview(true)
	a.setScenario("review")
	tt := ui.NewTester(a.View, 450, 560)
	if slices.ContainsFunc(tt.AccessAll(), func(node ui.AccessInfo) bool { return node.Description == "最初の該当セッションへ移動" }) || !tt.HasText("1 セッション") {
		t.Fatal("the session count line is missing or a band appeared without a request or failure")
	}
}
