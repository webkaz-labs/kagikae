package overview

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

func TestClaudeDirectChildLinksAtNarrowWidth(t *testing.T) {
	for _, tc := range []struct {
		name                                                                            string
		japanese                                                                        bool
		disclosure, openParent, section, choices, first, second, last, parentRow, limit string
		childTitle, launch, launchSource, count, parentSource, consumed, changed        string
	}{
		{
			"English", false, "Claude parent session", "Open saved activity", "Subagents", "Subagent saved activity choices",
			"Open saved activity for subagent 1", "Open saved activity for subagent 2", "Open saved activity for subagent 16", "Command, Recorded " + expectedLocalTime(t, "2026-11-21T02:01:00Z") + ", Tool error recorded", "This trial allows one subagent read",
			"Subagent 16 · Saved activity", "Launch recorded · Outcome unknown", "Parent Claude saved activity", "Recorded direct launches · 16", "Herdr observation", "Subagent read used",
			"The parent record changed before the subagent could be verified.",
		},
		{
			"Japanese", true, "Claude 親セッション", "保存した作業記録を開く", "サブエージェント", "サブエージェントの保存記録一覧",
			"サブエージェント 1 の保存記録を表示", "サブエージェント 2 の保存記録を表示", "サブエージェント 16 の保存記録を表示", "コマンド, 記録 " + expectedLocalTime(t, "2026-11-21T02:01:00Z") + ", ツールエラーの記録あり", "この試行で取得できるサブエージェントは 1 件です",
			"サブエージェント 16 の保存記録", "起動の記録あり・結果不明", "Claude 親セッションの保存記録", "直属の起動記録 16 件", "Herdr の観測", "サブエージェント取得枠を使用済み",
			"親の記録が変わったため、サブエージェントを確認できませんでした。",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, at := newClaudeParentPilotTestApp(t)
			a.Japanese = tc.japanese
			times := make([]time.Time, 16)
			for i := range times {
				times[i] = at
			}
			selected := make(chan int, 1)
			a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
				return claudeParentData{
					rows: []claudeParentRecord{{operation: activity.Command, at: at, result: "claudeParentError"}},
					children: &claudeChildLinks{times: times, read: func(_ context.Context, index int) claudeChildData {
						selected <- index
						return claudeChildData{parentChanged: true}
					}},
				}
			}
			published := make(chan func(), 1)
			a.Publish = func(fn func()) { published <- fn }
			view := ui.NewTester(a.ManagementView, 360, 500)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err, view.Texts())
				}
			}
			click(tc.disclosure)
			click(tc.openParent)
			select {
			case deliver := <-published:
				deliver()
			case <-time.After(3 * time.Second):
				t.Fatal("parent projection did not publish")
			}
			view.Frame()
			if disclosure, ok := view.AccessByRole(ui.RoleDisclosure, tc.section); !ok || disclosure.Description != tc.count {
				t.Fatal("collapsed disclosure must announce the direct launch count")
			}
			click(tc.section)
			viewport, viewportOK := view.Access(tc.choices)
			first, firstOK := view.AccessByRole(ui.RoleButton, tc.first)
			second, secondOK := view.AccessByRole(ui.RoleButton, tc.second)
			last, lastOK := view.AccessByRole(ui.RoleButton, tc.last)
			parentRow, parentOK := view.AccessByRole(ui.RoleGroup, tc.parentRow)
			limit, limitOK := view.AccessByRole(ui.RoleStatus, tc.limit)
			visibleTime := tc.launch + testSeparator(a.Japanese) + at.Local().Format("01/02 15:04")
			exactTime := visibleTime + testSeparator(a.Japanese) + at.Local().Format("2006-01-02 15:04:05.999999999") + testSeparator(a.Japanese) + tc.launchSource
			if !viewportOK || !firstOK || !secondOK || !lastOK || !parentOK || parentRow.Offscreen ||
				!limitOK || limit.Offscreen || limit.Bounds.Y+limit.Bounds.H > first.Bounds.Y || !first.Focusable || !second.Focusable ||
				first.Offscreen || second.Offscreen || !last.Offscreen ||
				first.Description != exactTime || second.Description != exactTime || !view.HasText(visibleTime) ||
				viewport.Bounds.Y+viewport.Bounds.H > parentRow.Bounds.Y {
				t.Fatal("child choices were not distinct, timed or bounded above the parent rows", view.Texts())
			}
			view.Scroll(viewport.Bounds.X+20, viewport.Bounds.Y+20, 0, 1500)
			view.Frame()
			last, lastOK = view.AccessByRole(ui.RoleButton, tc.last)
			parentRow, parentOK = view.AccessByRole(ui.RoleGroup, tc.parentRow)
			if !lastOK || last.Offscreen || !parentOK || parentRow.Offscreen {
				t.Fatal("scrolling to the final child hid the parent record")
			}
			click(tc.last)
			view.Frame()
			if _, ok := view.AccessByRole(ui.RoleHeading, tc.childTitle); !ok ||
				!view.HasText(exactTime) {
				t.Fatal("selected child number and delegation time disappeared", view.Texts())
			}
			if view.HasText(tc.parentSource) {
				t.Fatal("the child view attributed the parent's live observation to the child", view.Texts())
			}
			select {
			case index := <-selected:
				if index != len(times)-1 {
					t.Fatal("equal timestamps selected a different child")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("child selection did not start")
			}
			select {
			case deliver := <-published:
				deliver()
			case <-time.After(3 * time.Second):
				t.Fatal("child selection did not publish")
			}
			view.Frame()
			if _, ok := view.AccessByRole(ui.RoleStatus, tc.changed); !ok {
				t.Fatal("the change in the parent record was not explained", view.Texts())
			}
			view.Key(0, ui.KeyEscape)
			if !view.Focused(tc.section) || view.HasText(tc.childTitle) || view.HasText(tc.changed) {
				t.Fatal("Escape did not restore the parent child section", view.Texts())
			}
			if disclosure, ok := view.AccessByRole(ui.RoleDisclosure, tc.section); !ok || disclosure.Description != tc.count {
				t.Fatal("returning from the child must preserve the recorded launch count")
			}
			if !view.HasText(tc.parentSource) || !view.HasText(tc.consumed) || view.HasText(tc.limit) {
				t.Fatal("the parent view did not distinguish the consumed read from child choices", view.Texts())
			}
		})
	}
}
