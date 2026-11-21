package overview

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func TestClaudeDirectChildRejectsLatePublication(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		dismiss                     func(*App, func(string))
		parentVisible, resultQueued bool
	}{
		{"Back while reading", func(_ *App, click func(string)) { click("Back to parent saved activity") }, true, false},
		{"Back after result queued", func(_ *App, click func(string)) { click("Back to parent saved activity") }, true, true},
		{"Close", func(a *App, _ func(string)) { a.CloseManagement() }, false, false},
		{"Hide", func(a *App, _ func(string)) { a.HideManagement() }, false, false},
		{"application Hide or minimize", func(a *App, _ func(string)) { a.DismissClaudeParent() }, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, at := newClaudeParentPilotTestApp(t)
			started := make(chan context.Context, 1)
			released := make(chan struct{})
			release := sync.OnceFunc(func() { close(released) })
			t.Cleanup(release)
			a.claudeParentBinding.read = func(context.Context, bool) claudeParentData {
				return claudeParentData{
					rows: []claudeParentRecord{{operation: activity.Command, at: at, result: "claudeParentError"}},
					children: &claudeChildLinks{
						times: []time.Time{at},
						read: func(ctx context.Context, _ int) []claudeParentRecord {
							started <- ctx
							<-released
							// Return a result even after cancellation, as a read may complete at dismissal.
							return []claudeParentRecord{{operation: activity.Read, at: at.Add(time.Second), result: "claudeParentResponse"}}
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
			var queued func()
			if tc.resultQueued {
				release()
				queued = deliver()
				if len(child.pending) != 1 {
					t.Fatal("expected one record queued before dismissal")
				}
			}
			tc.dismiss(a, click)
			waitSignal(t, ctx.Done(), "child read cancellation")
			if root.child != nil || len(child.pending) != 0 || len(child.rows) != 0 || a.claudeChildWorker != child {
				t.Fatal("dismissal did not clear the child while preserving its draining slot")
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
			if queued == nil {
				release()
				queued = deliver()
			}
			queued()
			view.Frame()
			const childGroup = "Read, Recorded 2026-11-21T02:01:01Z, Response recorded"
			const parentGroup = "Command, Recorded 2026-11-21T02:01:00Z, Tool error recorded"
			_, childVisible := view.AccessByRole(ui.RoleGroup, childGroup)
			_, parentVisible := view.AccessByRole(ui.RoleGroup, parentGroup)
			if childVisible || parentVisible != tc.parentVisible || a.claudeChildWorker != nil ||
				(a.claudeParentRead != nil) != tc.parentVisible || len(child.pending) != 0 || len(child.rows) != 0 {
				t.Fatal("late child result was retained, worker did not release, or parent visibility was wrong")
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
