package overview

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestManagedSessionDetailUsesThreadAndRestoresRow(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("opening a session detail issued a read")
		return runner.ReadResult{}, errRead
	})
	sharedTree := "shared-tree"
	cwd := "/fixture/side-project"
	a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: new(bool)}
	for n := range 10 {
		a.sessions.Sessions = append(a.sessions.Sessions, sessionRow{ThreadID: fmt.Sprintf("thread-%d", n), Status: "idle"})
	}
	a.sessions.Sessions = append(
		a.sessions.Sessions,
		sessionRow{ThreadID: "thread-main", SessionID: &sharedTree, Status: "active", CWD: &cwd},
		sessionRow{ThreadID: "thread-side", SessionID: &sharedTree, Status: "not_loaded", CWD: &cwd},
	)
	a.sessionState = "available"
	a.setManagementSection(managementSessions)
	tt := ui.NewTester(a.ManagementView, 450, 500)
	tt.Scroll(220, 350, 0, 2400)
	tt.Frame()
	before := a.managementScroll.Y
	if before <= 0 {
		t.Fatal("fixture did not scroll to the rows")
	}
	for _, tc := range []struct {
		thread, other, status string
		escape                bool
	}{
		{thread: "thread-side", other: "thread-main", status: "Not loaded"},
		{thread: "thread-main", other: "thread-side", status: "Active", escape: true},
	} {
		label := "side-project / " + tc.thread
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		for _, label := range []string{"side-project", "Real-home managed server", tc.status, "Observed " + testNow.Local().Format("01/02 15:04"), "Saved activity unavailable", "Work theme unavailable"} {
			if !tt.HasText(label) {
				t.Error("missing detail evidence", label)
			}
		}
		if tt.HasText("Thread ID: "+tc.thread) || tt.HasText("Session-tree ID: shared-tree") || !tt.Focused("Back to sessions") {
			t.Fatal("opened the wrong thread or lost Back focus")
		}
		if err := tt.Click("Session identifiers"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("Thread ID: "+tc.thread) || tt.HasText("Thread ID: "+tc.other) || !tt.HasText("Session-tree ID: shared-tree") {
			t.Fatal("expanded identifiers do not match the selected thread")
		}
		if tc.escape {
			tt.Key(0, ui.KeyEscape)
		} else {
			a.managementFocusTarget = sessionDetailBackKey
			tt.Frame()
			tt.KeyDown(ui.KeyEnter)
			tt.KeyRepeat(0, ui.KeyEnter)
			tt.KeyUp(ui.KeyEnter)
		}
		tt.Frame()
		if tt.HasText("Back to sessions") || !tt.Focused(label) || math.Abs(float64(a.managementScroll.Y-before)) > 1 {
			t.Fatalf("return lost focus or list scroll for %s: before=%v after=%v focused=%v", tc.thread, before, a.managementScroll.Y, tt.Focused(label))
		}
	}
	if err := tt.Click("side-project / thread-side"); err != nil {
		t.Fatal(err)
	}
	a.setSessionSource(sessionSourceHerdr)
	tt.Frame()
	if tt.HasText("Back to sessions") || tt.HasText("Thread ID: thread-side") || !tt.Focused(a.text("managementSessions")) {
		t.Fatal("source change retained the selected managed thread or lost fallback focus")
	}
}

func TestManagedSessionDetailDisplaysStaleStatusUntilRowDisappears(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("opening a session detail issued a read")
		return runner.ReadResult{}, errRead
	})
	a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: new(bool), Sessions: []sessionRow{{ThreadID: "thread-main", Status: "active", ActiveFlags: []string{"waiting_on_approval"}}}}
	a.sessionState = "available"
	a.setManagementSection(managementSessions)
	tt := ui.NewTester(a.ManagementView, 450, 1400)
	node, ok := tt.AccessByRole(ui.RoleButton, "Working directory unknown / thread-main")
	if !ok || !strings.HasPrefix(node.Description, "Waiting for approval · Active") {
		t.Fatalf("session row did not announce its fresh wait first: %+v", node)
	}
	if err := tt.Click("Working directory unknown / thread-main"); err != nil {
		t.Fatal(err)
	}
	wait, hasWait := tt.Find("Waiting for approval")
	active, hasActive := tt.Find("Active")
	if !hasWait || !hasActive || wait.Y >= active.Y {
		t.Fatal("fresh session detail lost the observed wait")
	}
	a.Now = func() time.Time { return testNow.Add(time.Minute) }
	tt.Frame()
	if !tt.HasText("Active") || !tt.HasText(a.text("sessionsStale")) || tt.HasText("Waiting for approval") {
		t.Fatal("stale status was lost or displayed as a current wait")
	}
	a.sessions = &sessionReport{ObservedAt: a.Now(), State: "available", Truncated: new(bool)}
	tt.Frame()
	if tt.HasText("Back to sessions") || tt.HasText("Thread ID: thread-main") || !tt.Focused(a.text("managementSessions")) {
		t.Fatal("missing row retained selected detail or lost fallback focus")
	}
}

func TestManagedSessionDetailReturnsToVisibleRowAfterWaitExpires(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("return requested a new session report")
		return runner.ReadResult{}, errRead
	})
	a.setManagementSection(managementSessions)
	a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: new(bool)}
	for n := range 20 {
		a.sessions.Sessions = append(a.sessions.Sessions, sessionRow{ThreadID: fmt.Sprintf("thread-%d", n), Status: "idle"})
	}
	const id = "thread-side"
	a.sessions.Sessions = append(a.sessions.Sessions, sessionRow{ThreadID: id, Status: "active", ActiveFlags: []string{"waiting_on_approval"}})

	tt := ui.NewTester(a.ManagementView, 450, 500)
	label := a.text("sessionCWDUnknown") + " / " + id
	wait := a.text("sessionFlag:waiting_on_approval")
	before, found := tt.AccessByRole(ui.RoleButton, label)
	if !found || before.Offscreen || !strings.Contains(before.Description, wait) {
		t.Fatalf("fresh waiting row is missing or out of view: %+v", before)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if a.sessionDetail.threadID != id {
		t.Fatal("fixture did not open the exact thread detail")
	}
	scroll := a.managementScroll.Y
	a.Now = func() time.Time { return testNow.Add(sessionWaitFreshness) }
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	after, found := tt.AccessByRole(ui.RoleButton, label)
	if !found || !after.Focused || after.Offscreen || !strings.Contains(after.Description, a.text("sessionsStale")) || strings.Contains(after.Description, wait) || a.managementScroll.Y != scroll {
		t.Fatalf("return lost visible focus, scroll, or stale status: %+v", after)
	}
}

func TestSessionDetailReturnsToPartiallyVisibleRowWithoutScrolling(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.setManagementSection(managementSessions)
	a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: new(bool)}
	for n := range 12 {
		a.sessions.Sessions = append(a.sessions.Sessions, sessionRow{ThreadID: fmt.Sprintf("thread-%d", n), Status: "idle"})
	}
	tt := ui.NewTester(a.ManagementView, 450, 500)
	const label = "Working directory unknown / thread-5"
	row, found := tt.Find(label)
	if !found {
		t.Fatal("fixture row is missing")
	}
	tt.Scroll(220, 350, 0, row.Y-488)
	tt.Frame()
	row, found = tt.Find(label)
	fullRow, fullRowFound := tt.Find("Working directory unknown / thread-4")
	if !found || !fullRowFound || row.Y+row.H < 499 || row.H >= fullRow.H {
		t.Fatalf("fixture row is not partially visible: %+v", row)
	}
	before := a.managementScroll.Y
	tt.ClickAt(220, row.Y+row.H/2)
	if !tt.HasText("Back to sessions") || a.sessionDetail.threadID != "thread-5" {
		t.Fatal("fixture did not open the partially visible row")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.managementScroll.Y != before || !tt.Focused(label) {
		t.Fatalf("return moved the list: scroll was %v, now %v", before, a.managementScroll.Y)
	}
}
