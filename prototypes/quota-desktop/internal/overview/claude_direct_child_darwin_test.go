package overview

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
)

func TestClaudeDirectChildRejectsLatePublication(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		dismiss                     func(*App, func(string))
		parentVisible, resultQueued bool
		replaceParent, childVisible bool
	}{
		{"Back while reading", func(_ *App, click func(string)) { click("Back to parent saved activity") }, true, false, false, false},
		{"Back after result queued", func(_ *App, click func(string)) { click("Back to parent saved activity") }, true, true, false, false},
		{"Close", func(a *App, _ func(string)) { a.CloseManagement() }, false, false, false, false},
		{"Hide", func(a *App, _ func(string)) { a.HideManagement() }, false, false, false, false},
		{"application Hide or minimize", func(a *App, _ func(string)) { a.DismissClaudeParent() }, false, false, false, false},
		{name: "replace selected session after result queued", resultQueued: true, replaceParent: true},
		{name: "replace selected session with child visible", resultQueued: true, replaceParent: true, childVisible: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, at := newClaudeParentPilotTestApp(t)
			started := make(chan context.Context, 1)
			released := make(chan struct{})
			release := sync.OnceFunc(func() { close(released) })
			t.Cleanup(release)
			a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
				return claudeParentData{
					rows: []claudeParentRecord{{operation: activity.Command, at: at, result: "claudeParentError"}},
					children: &claudeChildLinks{
						times: []time.Time{at},
						read: func(ctx context.Context, _ int) claudeChildData {
							started <- ctx
							<-released
							// Return a result even after cancellation, as a read may complete at dismissal.
							return claudeChildData{rows: []claudeParentRecord{{operation: activity.Read, at: at.Add(time.Second), result: "claudeParentResponse"}}}
						},
					},
				}
			}
			published := make(chan func(), 2)
			a.Publish = func(fn func()) { published <- fn }
			deliver := func() func() {
				t.Helper()
				select {
				case fn := <-published:
					return fn
				case <-time.After(3 * time.Second):
					t.Fatal("worker did not reach publication")
					return nil
				}
			}
			view := ui.NewTester(a.ManagementView, 450, 650)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			click("Claude parent session")
			click("Open saved activity")
			deliver()()
			view.Frame()
			click("Subagents")
			click("Open saved activity for subagent 1")
			var ctx context.Context
			select {
			case ctx = <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("child read did not start")
			}
			root := a.claudeParentRead
			child := root.child
			if !view.HasText("Reading the selected saved record") {
				t.Fatal("asynchronous reading state is missing")
			}
			childGroup := "Read, Recorded " + expectedLocalTime(t, "2026-11-21T02:01:01Z") + ", Response recorded"
			var queued func()
			if tc.resultQueued {
				release()
				queued = deliver()
				if len(child.pending.rows) != 1 {
					t.Fatal("expected one record queued before dismissal")
				}
			}
			if tc.childVisible {
				queued()
				queued = nil
				view.Frame()
				if _, ok := view.AccessByRole(ui.RoleGroup, childGroup); !ok {
					t.Fatal("child row was not visible before the session changed")
				}
			}
			previousBinding := a.claudeParentBinding
			if tc.replaceParent {
				selection := claudeactivity.FileSelection{
					ConfigRoot: "/fixture/config", ProjectComponent: "other-project",
					SessionID: "20000000-0000-4000-8000-000000000002", LaunchCWD: "/fixture/other-project",
				}
				observation := ClaudeParentObservation{FileSelection: selection, Source: "herdr", Status: "idle", ObservedAt: at.Add(time.Minute)}
				if !a.setClaudeParentPilot(observation, &selection) {
					t.Fatal("could not select the replacement session")
				}
			} else {
				tc.dismiss(a, click)
			}
			waitSignal(t, ctx.Done(), "child read cancellation")
			if root.child != nil || len(child.pending.rows) != 0 || len(child.data.rows) != 0 {
				t.Fatal("dismissal retained a child result")
			}
			if !tc.childVisible && a.claudeChildWorker != child {
				t.Fatal("dismissal lost the draining slot")
			}
			if tc.parentVisible {
				view.Frame()
				if _, ok := view.AccessByRole(ui.RoleButton, "Open saved activity for subagent 1"); ok || !a.claudeChildAttempted {
					t.Fatal("a second child action was offered while the first was draining")
				}
				disclosure, ok := view.AccessByRole(ui.RoleDisclosure, "Subagents")
				if !ok || !disclosure.Focused {
					t.Fatal("Back during a read did not focus the enabled disclosure")
				}
			}
			if !tc.childVisible {
				if queued == nil {
					release()
					queued = deliver()
				}
				queued()
			}
			view.Frame()
			parentGroup := "Command, Recorded " + expectedLocalTime(t, "2026-11-21T02:01:00Z") + ", Tool error recorded"
			_, childVisible := view.AccessByRole(ui.RoleGroup, childGroup)
			_, parentVisible := view.AccessByRole(ui.RoleGroup, parentGroup)
			if childVisible || parentVisible != tc.parentVisible || a.claudeChildWorker != nil ||
				(a.claudeParentRead != nil) != tc.parentVisible || len(child.pending.rows) != 0 || len(child.data.rows) != 0 {
				t.Fatal("late child result was retained, worker did not release, or parent visibility was wrong")
			}
			if tc.replaceParent {
				if a.claudeParentBinding == previousBinding || a.claudeParentBinding.row.Status != "idle" ||
					!a.claudeChildAttempted || a.claudeParentRowOpen {
					t.Fatal("new session inherited state from the previous selection")
				}
				if !view.Focused("Claude parent session") {
					t.Fatal("focus did not return to the replacement session row", view.Texts())
				}
			}
			if tc.parentVisible {
				if _, ok := view.AccessByRole(ui.RoleButton, "Open saved activity for subagent 1"); ok {
					t.Fatal("the drained trial re-offered a consumed child action")
				}
				disclosure, ok := view.AccessByRole(ui.RoleDisclosure, "Subagents")
				if !ok || !disclosure.Focused {
					t.Fatal("drained child stole focus from the disclosure")
				}
			}
		})
	}
}

func TestClaudeDirectChildKeepsParentTimelinePositionAndFilter(t *testing.T) {
	a, at := newClaudeParentPilotTestApp(t)
	rows := make([]claudeParentRecord, 0, 25)
	for i := range 24 {
		rows = append(rows, claudeParentRecord{operation: activity.Read, at: at.Add(time.Duration(i) * time.Second), result: "claudeParentResponse"})
	}
	rows = append(rows, claudeParentRecord{operation: activity.Command, at: at.Add(time.Minute), result: "claudeParentError"})
	a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
		return claudeParentData{
			rows: rows,
			children: &claudeChildLinks{times: []time.Time{at}, read: func(context.Context, int) claudeChildData {
				return claudeChildData{rows: []claudeParentRecord{
					{operation: activity.Edit, at: at.Add(time.Second), result: "claudeParentResponse"},
					{operation: activity.Command, at: at.Add(2 * time.Second), result: "claudeParentError"},
				}}
			}},
		}
	}
	published := make(chan func(), 1)
	a.Publish = func(fn func()) { published <- fn }
	var window *ui.Context
	view := ui.NewTester(func(c *ui.Context) {
		window = c
		a.ManagementView(c)
	}, 450, 650)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
	}
	click("Claude parent session")
	click("Open saved activity")
	receiveUpdate(t, published)()
	view.Frame()
	click("Read 24")
	click("Subagents")
	parent := a.claudeParentRead
	viewport := parent.scroll.Bounds(window)
	view.Scroll(viewport.X+20, viewport.Y+20, 0, 160)
	view.Frame()
	position := parent.scroll.Y
	if position == 0 {
		t.Fatal("parent timeline did not scroll")
	}
	click("Open saved activity for subagent 1")
	receiveUpdate(t, published)()
	view.Frame()
	child := parent.child
	if child.scroll.Y != 0 || child.scroll.Bounds(window).H == 0 || parent.scroll.Bounds(window).H != 0 {
		t.Fatal("while a child is open, only its own timeline should have a viewport at the top of its records")
	}
	if filter, ok := view.AccessByRole(ui.RoleToggleButton, "All 2"); !ok || !filter.Checked {
		t.Fatal("the child timeline did not start with all of its own records")
	}
	click("Edit 1")
	view.KeyDown(ui.KeyEscape)
	view.KeyRepeat(0, ui.KeyEscape)
	view.KeyUp(ui.KeyEscape)
	filter, ok := view.AccessByRole(ui.RoleToggleButton, "Read 24")
	if !view.Focused("Subagents") || !ok || !filter.Checked || parent.scroll.Y != position || child.scroll.Bounds(window).H != 0 {
		t.Fatalf("returning to the parent: section focus %t, filter found %t and pressed %t, scroll %v (want %v), child viewport %v",
			view.Focused("Subagents"), ok, filter.Checked, parent.scroll.Y, position, child.scroll.Bounds(window))
	}
}
