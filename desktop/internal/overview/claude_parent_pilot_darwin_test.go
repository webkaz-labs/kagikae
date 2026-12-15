package overview

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/claudeactivity"
)

func TestClaudeSavedActivityCollapsesRepeatedResponses(t *testing.T) {
	a, at := newClaudeParentPilotTestApp(t)
	response := func(offset time.Duration) activity.Event {
		when := at.Add(offset)
		return activity.Event{
			Kind: activity.Action, Operation: activity.Read, Phase: activity.Finished,
			ActorRef: "primary", TurnID: "fixture-turn", OccurredAt: &when,
		}
	}
	first, second, failed, separate, incomplete := response(0), response(time.Second), response(2*time.Second), response(3*time.Second), response(4*time.Second)
	failed.Result = &activity.Result{ToolError: true}
	incomplete.Phase = activity.Started
	afterGap := response(3500 * time.Millisecond)
	searchFirst, searchLast := response(5*time.Second), response(5500*time.Millisecond)
	searchFirst.Operation, searchLast.Operation = activity.Search, activity.Search
	rows := reduceClaudeSavedRecords(activity.Batch{
		Events: []activity.Event{first, second, failed, separate, {Kind: activity.Gap}, afterGap, incomplete, searchFirst, searchLast},
	})
	a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
		return claudeParentData{rows: rows}
	}
	published := make(chan func(), 1)
	a.Publish = func(fn func()) { published <- fn }
	view := ui.NewTester(a.ManagementView, 450, 650)
	if row, ok := view.AccessByRole(ui.RoleDisclosure, "Claude parent session"); !ok ||
		row.Description != "side-project" || !view.HasText("side-project") || view.HasText("/fixture/project") {
		t.Fatal("Claude parent row did not expose just the short project name")
	}
	for _, name := range []string{"Claude parent session", "Open saved activity"} {
		if err := view.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	receiveUpdate(t, published)()
	view.Frame()
	if !view.HasText("side-project") || view.HasText("/fixture/project") {
		t.Fatal("saved activity did not retain the short project name")
	}
	// The short form drops seconds, so responses a second apart share one clock.
	group := "Reads ×2 · " + claudeSavedClock(*first.OccurredAt, at)
	if end := claudeSavedClock(*second.OccurredAt, at); end != claudeSavedClock(*first.OccurredAt, at) {
		group += " – " + end
	}
	recordLabel := func(event activity.Event, result string) string {
		return "Read, Recorded " + event.OccurredAt.Local().Format("2006-01-02 15:04:05.999999999") + ", " + result
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, group); !ok {
		t.Fatal("consecutive recorded read responses were not grouped")
	}
	if _, ok := view.AccessByRole(ui.RoleGroup, recordLabel(first, "Response recorded")); ok {
		t.Fatal("collapsed group exposed its individual record")
	}
	for _, label := range []string{recordLabel(failed, "Tool error recorded"), recordLabel(separate, "Response recorded"), recordLabel(afterGap, "Response recorded"), recordLabel(incomplete, "No recorded outcome")} {
		if _, ok := view.AccessByRole(ui.RoleGroup, label); !ok {
			t.Fatalf("standalone record missing: %q", label)
		}
	}
	for i := 0; i < 12 && !view.Focused(group); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(group) {
		t.Fatal("response group is not keyboard reachable")
	}
	view.Key(0, ui.KeyEnter)
	for _, event := range []activity.Event{first, second} {
		if _, ok := view.AccessByRole(ui.RoleGroup, recordLabel(event, "Response recorded")); !ok {
			t.Fatal("expanded group lost a record or its exact time")
		}
	}
	searchGroup := "Searches ×2 · " + claudeSavedClock(*searchFirst.OccurredAt, at)
	view.Key(0, ui.KeyTab)
	if !view.Focused(searchGroup) {
		t.Fatal("keyboard could not proceed to the next group")
	}
	view.Key(0, ui.KeyEnter)
	firstDisclosure, firstFound := view.AccessByRole(ui.RoleDisclosure, group)
	searchDisclosure, secondFound := view.AccessByRole(ui.RoleDisclosure, searchGroup)
	if !firstFound || !secondFound || !firstDisclosure.Expanded || !searchDisclosure.Expanded || !view.Focused(searchGroup) {
		t.Fatal("opening a later group unexpectedly collapsed an earlier group or moved focus")
	}
	if !strings.Contains(searchDisclosure.Description, searchLast.OccurredAt.Local().Format("2006-01-02 15:04:05.999999999")) {
		t.Fatal("same-second summary lost the exact time of its last record")
	}
	view.Key(ui.Shift, ui.KeyTab)
	view.Key(0, ui.KeyEnter)
	if _, ok := view.AccessByRole(ui.RoleGroup, recordLabel(first, "Response recorded")); ok || !view.Focused(group) {
		t.Fatal("keyboard collapse did not preserve group focus")
	}
	a.managementFocusTarget = "claude-operation-filter:search"
	view.Frame()
	if !view.Focused("Search 2") {
		t.Fatal("operation filter is not keyboard focusable")
	}
	view.Key(0, ui.KeyEnter)
	if node, ok := view.AccessByRole(ui.RoleToggleButton, "Search 2"); !ok || !node.Checked {
		t.Fatal("selected operation is missing a checked accessibility state")
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, group); ok {
		t.Fatal("filter retained a group of another operation")
	}
	if _, ok := view.AccessByRole(ui.RoleGroup, recordLabel(failed, "Tool error recorded")); ok {
		t.Fatal("filter retained an error from another operation")
	}
	if node, ok := view.AccessByRole(ui.RoleDisclosure, searchGroup); !ok || !node.Expanded {
		t.Fatal("filter changed the matching group's original identity")
	}
	if err := view.Click("All 8"); err != nil {
		t.Fatal(err)
	}
	if _, ok := view.AccessByRole(ui.RoleGroup, recordLabel(failed, "Tool error recorded")); !ok {
		t.Fatal("clearing the filter lost a recorded error")
	}
}

func TestClaudeParentObservationAgesWhileSavedActivityIsOpen(t *testing.T) {
	a, at := newClaudeParentPilotTestApp(t)
	now := at.Add(59 * time.Second)
	a.Now = func() time.Time { return now }
	a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
		return claudeParentData{rows: []claudeParentRecord{{operation: activity.Edit, at: at, result: "claudeParentResponse"}}}
	}
	published := make(chan func(), 1)
	a.Publish = func(fn func()) { published <- fn }
	view := ui.NewTester(a.ManagementView, 450, 650)
	if view.HasText(a.text("sessionsStale")) {
		t.Fatal("recent observation already marked old")
	}
	for _, name := range []string{"Claude parent session", "Open saved activity"} {
		if err := view.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case fn := <-published:
		fn()
	case <-time.After(time.Second):
		t.Fatal("saved activity was not published")
	}
	view.Frame()
	record := "Edit, Recorded " + expectedLocalTime(t, "2026-11-21T02:01:00Z") + ", Response recorded"
	if _, ok := view.AccessByRole(ui.RoleGroup, record); !ok || view.HasText(a.text("sessionsStale")) {
		t.Fatal("recent observation or saved record missing before expiry")
	}
	now = at.Add(time.Minute)
	view.Advance(time.Second)
	if _, ok := view.AccessByRole(ui.RoleGroup, record); !ok || !view.HasText(a.text("sessionsStale")) {
		t.Fatal("expiry did not mark the observation while preserving saved activity")
	}
	if !view.Focused("Back to Claude sessions") {
		t.Fatal("saved activity lost the focused Back action")
	}
	view.KeyDown(ui.KeyEnter)
	view.KeyRepeat(0, ui.KeyEnter)
	view.KeyUp(ui.KeyEnter)
	if !view.Focused("Open saved activity") || !view.HasText(a.text("sessionsStale")) {
		t.Fatal("holding Back did not return once to the originating action and keep the older observation")
	}
}

func TestClaudeParentPilotRejectsLatePublication(t *testing.T) {
	for _, end := range []struct {
		name   string
		finish func(*App)
	}{
		{"hide", func(a *App) { a.HideManagement() }},
		{"close", func(a *App) { a.CloseManagement() }},
		{"minimize or app-hide", func(a *App) { a.DismissClaudeParent() }},
		{"switch tool", func(a *App) { a.setManagementTool("codex") }},
		{"switch section", func(a *App) { a.setManagementSection(managementProject) }},
		{"disabled lifecycle", func(a *App) { a.DisableClaudeParentSavedActivity() }},
	} {
		t.Run(end.name, func(t *testing.T) {
			a, at := newClaudeParentPilotTestApp(t)
			a.claudeParentBinding.read = func(context.Context, bool, func([]claudeParentRecord) bool) claudeParentData {
				return claudeParentData{rows: []claudeParentRecord{{operation: activity.Edit, at: at, result: "claudeParentResponse"}}}
			}
			published := make(chan func(), 1)
			a.Publish = func(fn func()) { published <- fn }
			view := ui.NewTester(a.ManagementView, 820, 650)
			for _, name := range []string{"Claude parent session", "Open saved activity"} {
				if err := view.Click(name); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case fn := <-published:
				owner := a.claudeParentRead
				end.finish(a)
				fn()
				view.Frame()
				if a.claudeParentRead != nil || len(owner.rows) != 0 || len(owner.pending.rows) != 0 || strings.Contains(fmt.Sprint(view.AccessAll()), "Edit, Recorded "+at.Local().Format("2006-01-02 15:04:05.999999999")) {
					t.Fatal("dismissed activity was published")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("worker did not reach publication")
			}
		})
	}
}

func TestClaudeParentRowsPrecedeLongProof(t *testing.T) {
	for _, tc := range []struct {
		name string
		hide bool
	}{
		{name: "links follow visible rows"},
		{name: "hide discards delayed links", hide: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, at := newClaudeParentPilotTestApp(t)
			release := make(chan struct{})
			finish := sync.OnceFunc(func() { close(release) })
			t.Cleanup(finish)
			published := make(chan func(), 2)
			a.Publish = func(fn func()) { published <- fn }
			a.claudeParentBinding.read = func(_ context.Context, _ bool, publishRecent func([]claudeParentRecord) bool) claudeParentData {
				rows := []claudeParentRecord{{operation: activity.Edit, at: at, result: "claudeParentResponse"}}
				publishRecent(rows)
				<-release
				return claudeParentData{rows: rows, children: &claudeChildLinks{times: []time.Time{at}}}
			}
			view := ui.NewTester(a.ManagementView, 450, 650)
			click := func(name string) {
				t.Helper()
				if err := view.Click(name); err != nil {
					t.Fatal(err)
				}
			}
			deliver := func() {
				t.Helper()
				select {
				case fn := <-published:
					fn()
					view.Frame()
				case <-time.After(3 * time.Second):
					t.Fatal("stage did not publish")
				}
			}
			record := "Edit, Recorded " + expectedLocalTime(t, "2026-11-21T02:01:00Z") + ", Response recorded"
			click("Claude parent session")
			click("Open saved activity")
			deliver()
			owner := a.claudeParentRead
			if _, ok := view.AccessByRole(ui.RoleGroup, record); !ok {
				t.Fatal("parent row was unavailable while proof was held")
			}
			if _, ok := view.AccessByRole(ui.RoleDisclosure, "Subagents"); ok {
				t.Fatal("subagent disclosure appeared before proof")
			}
			if tc.hide {
				a.HideManagement()
			}
			finish()
			deliver()
			_, rowVisible := view.AccessByRole(ui.RoleGroup, record)
			_, linksVisible := view.AccessByRole(ui.RoleDisclosure, "Subagents")
			if tc.hide {
				if a.claudeParentRead != nil || owner.rows != nil || owner.pendingRecent != nil ||
					owner.children != nil || owner.pending.children != nil || rowVisible || linksVisible {
					t.Fatal("dismissed view retained parent rows or delayed links")
				}
			} else if !rowVisible || !linksVisible {
				t.Fatal("proof completion did not show links alongside the parent record")
			}
		})
	}
}

func TestClaudeParentPilotReopenWaitsForReader(t *testing.T) {
	a, at := newClaudeParentPilotTestApp(t)
	started := make(chan struct{}, 2)
	canceled := make(chan struct{}, 2)
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	a.claudeParentBinding.read = func(ctx context.Context, _ bool, _ func([]claudeParentRecord) bool) claudeParentData {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			canceled <- struct{}{}
			<-held
		case <-held:
		}
		return claudeParentData{rows: []claudeParentRecord{{operation: activity.Edit, at: at, result: "claudeParentResponse"}}}
	}
	published := make(chan func(), 2)
	a.Publish = func(fn func()) { published <- fn }
	view := ui.NewTester(a.ManagementView, 820, 650)
	const open = "Open saved activity"
	if err := view.Click("Claude parent session"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click(open); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, started, "first selected read")
	a.HideManagement()
	waitSignal(t, canceled, "canceled parent proof")
	view.Frame()
	if row, ok := view.AccessByRole(ui.RoleDisclosure, "Claude parent session"); !ok || !row.Focused {
		t.Fatal("hide during read lost session-row focus")
	}
	button, ok := view.AccessByRole(ui.RoleButton, open)
	if !ok || !button.Disabled {
		t.Fatal("reopen enabled while first read was held")
	}
	a.openClaudeParent(a.claudeParentBinding)
	if a.claudeParentRead != nil {
		t.Fatal("second read started while first was held")
	}
	release()
	select {
	case deliver := <-published:
		deliver()
	case <-time.After(3 * time.Second):
		t.Fatal("dismissed reader did not release its slot")
	}
	view.Frame()
	button, ok = view.AccessByRole(ui.RoleButton, open)
	if !ok || button.Disabled || strings.Contains(fmt.Sprint(view.AccessAll()), "Edit, Recorded "+at.Local().Format("2006-01-02 15:04:05.999999999")) {
		t.Fatal("drained reader did not re-enable Open, or published stale activity")
	}
	if row, ok := view.AccessByRole(ui.RoleDisclosure, "Claude parent session"); !ok || !row.Focused {
		t.Fatal("drain stole focus")
	}
	if err := view.Click(open); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, started, "new explicit read")
	select {
	case deliver := <-published:
		deliver()
	case <-time.After(3 * time.Second):
		t.Fatal("reopened reader did not publish")
	}
	view.Frame()
	if !strings.Contains(fmt.Sprint(view.AccessAll()), "Edit, Recorded "+at.Local().Format("2006-01-02 15:04:05.999999999")) {
		t.Fatal("reopened activity missing")
	}
}

func TestClaudeParentPilotAppCloseDrainsBeforePublication(t *testing.T) {
	a, _ := newClaudeParentPilotTestApp(t)
	started := make(chan struct{})
	canceled := make(chan struct{})
	releaseRead := make(chan struct{})
	releasePublish := make(chan struct{})
	finishRead := sync.OnceFunc(func() { close(releaseRead) })
	finishPublish := sync.OnceFunc(func() { close(releasePublish) })
	t.Cleanup(finishRead)
	t.Cleanup(finishPublish)
	a.claudeParentBinding.read = func(ctx context.Context, _ bool, _ func([]claudeParentRecord) bool) claudeParentData {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-releaseRead
		return claudeParentData{}
	}
	published := make(chan func(), 1)
	a.Publish = func(fn func()) {
		published <- fn
		<-releasePublish
	}
	a.claudeParentRowOpen = true
	a.openClaudeParent(a.claudeParentBinding)
	waitSignal(t, started, "selected parent read")
	closed := make(chan struct{})
	go func() {
		a.Close()
		close(closed)
	}()
	defer func() {
		finishRead()
		finishPublish()
		waitSignal(t, closed, "release the closing app")
	}()
	waitSignal(t, canceled, "canceled parent read")
	select {
	case <-closed:
		t.Fatal("app closed before its parent read exited")
	case <-time.After(50 * time.Millisecond):
	}
	finishRead()
	deliver := receiveUpdate(t, published)
	waitSignal(t, closed, "app close before the blocked publisher")
	finishPublish()
	deliver()
	if a.claudeParentRead != nil || a.claudeParentWorker != nil {
		t.Fatal("app close retained parent activity or its worker")
	}
}

func TestClaudeParentPilotAppCloseDoesNotWaitForRecentPublication(t *testing.T) {
	a, at := newClaudeParentPilotTestApp(t)
	published := make(chan func(), 2)
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	t.Cleanup(finish)
	a.Publish = func(fn func()) {
		published <- fn
		<-release
	}
	a.claudeParentBinding.read = func(ctx context.Context, _ bool, publishRecent func([]claudeParentRecord) bool) claudeParentData {
		publishRecent([]claudeParentRecord{{operation: activity.Edit, at: at}})
		<-ctx.Done()
		return claudeParentData{}
	}
	a.claudeParentRowOpen = true
	a.openClaudeParent(a.claudeParentBinding)
	early := receiveUpdate(t, published)
	closed := make(chan struct{})
	go func() {
		a.Close()
		close(closed)
	}()
	defer func() {
		finish()
		waitSignal(t, closed, "closing app after releasing the publisher")
	}()
	waitSignal(t, closed, "app close before the blocked recent publisher")
	early()
	if a.claudeParentRead != nil || a.claudeParentWorker != nil {
		t.Fatal("app close retained parent activity or its worker")
	}
}

func newClaudeParentPilotTestApp(t *testing.T) (*App, time.Time) {
	t.Helper()
	sel := claudeactivity.FileSelection{ConfigRoot: "/fixture/config", ProjectComponent: "fictional", SessionID: "20000000-0000-4000-8000-000000000001", LaunchCWD: "/fixture/project"}
	at := time.Date(2026, 11, 21, 2, 1, 0, 0, time.UTC)
	a := NewClaudeParentPilot(false, ClaudeParentObservation{FileSelection: sel, Source: "herdr", Status: "busy", ObservedAt: at, ProjectLabel: "side-project"}, &sel)
	t.Cleanup(a.Close)
	return a, at
}
