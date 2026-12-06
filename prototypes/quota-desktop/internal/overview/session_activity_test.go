package overview

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func herdrActivityApp(t *testing.T) (*App, chan func()) {
	t.Helper()
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("activity navigation requested a session report")
		return runner.ReadResult{}, errRead
	})
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	a.herdrCallerPresent, a.herdrExpectedSessionID = true, "main"
	a.setManagementSection(managementTool)
	a.setSessionSource(sessionSourceHerdr)
	a.herdrSessions = new(herdrSessionReport)
	if err := json.Unmarshal([]byte(herdrSessionsJSON), a.herdrSessions); err != nil {
		t.Fatal(err)
	}
	a.sessionState = a.herdrSessions.State
	t.Cleanup(a.CloseSessionActivity)
	return a, updates
}

func TestHerdrSessionActivityKeepsStatusWhenHistoryIsMissing(t *testing.T) {
	for _, tc := range []struct{ reason, notice string }{
		{"session_identity_mismatch", "Use Back to session, then reopen saved activity."},
		{"session_not_found", "Return to the session and reopen saved activity to try again."},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			checkHerdrUnavailableActivity(t, tc.reason, tc.notice)
		})
	}
}

func TestManagedFailureOpensOnlyCurrentCallerRecords(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(a.Close)
	a.Japanese = true
	a.setManagementSection(managementTool)
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	opens, closes := 0, 0
	open := func(preview *ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		opens++
		if preview.AcceptsCurrentWorkName() || a.sessionDetail != (sessionIdentity{}) {
			t.Fatal("the fallback acquired model descriptors or selected a server row")
		}
		return func(context.Context) currentactivity.Result { return currentFixture() }, func() { closes++ }
	}
	view := ui.NewTester(a.ManagementView, 560, 650)
	const back = "セッション一覧に戻る"
	label := a.text("activityAction")
	a.ConfigureCallerActivity("main", false, open, a.Publish)
	view.Frame()
	if view.HasText(label) {
		t.Fatal("current records appeared before the managed read")
	}
	if err := view.Click(a.text("sessionsRead")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if opens != 0 || !view.HasText(label) || !view.HasText(a.text("sessionFailed:managed_server")) {
		t.Fatal("failure either read records automatically or lost the explicit action", view.Texts())
	}
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if opens != 1 || !view.Focused(back) || view.HasText(a.text("sessionFailed:managed_server")) {
		t.Fatal("the current records route did not open with Back focused", view.Texts())
	}
	view.KeyDown(ui.KeyEnter)
	view.KeyRepeat(0, ui.KeyEnter)
	view.KeyUp(ui.KeyEnter)
	if closes != 1 || a.sessionActivity != nil || !view.Focused(label) || !view.HasText(a.text("sessionFailed:managed_server")) {
		t.Fatal("holding Back did not close once and restore the original action", view.Texts())
	}
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	late := receiveUpdate(t, updates)
	preview := a.sessionActivity
	a.setManagementSection(managementProject)
	late()
	if opens != 2 || closes != 2 || a.sessionActivity != nil || len(preview.projections) != 0 {
		t.Fatal("navigation failed to discard the source or accepted a late update")
	}
}

func managedActivityApp(t *testing.T) (*App, chan func()) {
	t.Helper()
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("activity navigation requested a session report")
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(a.Close)
	a.setManagementSection(managementTool)
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	tree, cwd := "shared-tree", "/fixture/side-project"
	truncated := false
	a.sessions = &sessionReport{Scope: "real_home_managed", State: "available", ObservedAt: a.Now(), Truncated: &truncated, Sessions: []sessionRow{
		{ThreadID: "main", SessionID: &tree, CWD: &cwd, Status: "active", ActiveFlags: []string{"waiting_on_approval"}},
		{ThreadID: "side", SessionID: &tree, CWD: &cwd, Status: "idle"},
	}}
	return a, updates
}

func TestManagedDetailOpensActivityOnlyForTheBoundThread(t *testing.T) {
	a, updates := managedActivityApp(t)
	a.sessions.Sessions[1].ParentThreadID = "main"
	opens, closes := 0, 0
	open := func(preview *ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		opens++
		if preview.AcceptsCurrentWorkName() {
			t.Fatal("managed observation expanded the model input scope")
		}
		return func(context.Context) currentactivity.Result { return currentFixture() }, func() { closes++ }
	}
	view := ui.NewTester(a.ManagementView, 450, 650)
	label := a.text("sessionActivityOpen")
	main, side := sessionIdentity{threadID: "main"}, sessionIdentity{threadID: "side"}
	for _, tc := range []struct {
		name        string
		id          sessionIdentity
		managedHome bool
		stale       bool
	}{
		{"same tree and cwd, different thread", side, true, false},
		{"same thread, different store", main, false, false},
		{"stale observation", main, true, true},
	} {
		a.sessionStale = tc.stale
		a.ConfigureCallerActivity("main", tc.managedHome, open, a.Publish)
		a.openSessionDetail(tc.id)
		view.Frame()
		if _, ok := view.AccessByRole(ui.RoleButton, label); ok || opens != 0 {
			t.Fatalf("%s offered a saved-record read", tc.name)
		}
	}
	a.sessionStale = false
	a.ConfigureCallerActivity("main", true, open, a.Publish)
	a.closeSessionDetail()
	view.Frame()
	listAction := a.text("sessionActivityOpenFromList")
	row, rowFound := view.AccessByRole(ui.RoleButton, "side-project / main")
	shortcut, shortcutFound := view.AccessByRole(ui.RoleButton, listAction)
	child, childFound := view.AccessByRole(ui.RoleButton, "side-project / side")
	if !rowFound || !shortcutFound || !childFound || shortcut.Bounds.X < row.Bounds.X+row.Bounds.W ||
		shortcut.Bounds.Y >= child.Bounds.Y || opens != 0 {
		t.Fatal("the activity shortcut was not alongside only the matching managed row", view.Texts())
	}
	listReport := a.sessions
	listReplacement := *listReport
	a.sessions = &listReplacement
	a.openManagedActivityFromList(main, listReport, a.sessionActivityGeneration)
	if opens != 0 || a.sessionDetail != (sessionIdentity{}) {
		t.Fatal("the list shortcut accepted a replaced observation")
	}
	view.Frame()
	for i := 0; i < 20 && !view.Focused(listAction); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(listAction) {
		t.Fatal("the list activity shortcut was not keyboard reachable")
	}
	view.KeyDown(ui.KeyEnter)
	view.KeyRepeat(0, ui.KeyEnter)
	view.KeyUp(ui.KeyEnter)
	if a.sessionActivity == nil || !view.Focused("Back to session") {
		t.Fatal("holding Enter while opening activity activated Back")
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if opens != 1 || a.sessionActivity == nil || !view.HasText(a.text("sessionsSource:"+sessionSourceManaged)) ||
		!view.HasText(a.text("sessionFlag:waiting_on_approval")) ||
		!view.HasText(a.sessionObservationLabel(a.sessions.ObservedAt, "01/02 15:04")) || !view.HasText("Show records") ||
		view.HasText("Theme not obtained") {
		t.Fatal("the matching detail did not show the caller's activity")
	}
	view.KeyDown(ui.KeySpace)
	view.KeyRepeat(0, ui.KeySpace)
	if closes != 0 || a.sessionActivity == nil {
		t.Fatal("holding Space activated Back before release")
	}
	view.KeyUp(ui.KeySpace)
	if closes != 1 || a.sessionActivity != nil || !view.Focused(label) {
		t.Fatal("Back did not dispose the caller activity and restore its opener")
	}
	if opens != 1 {
		t.Fatal("releasing Space on Back reopened the activity")
	}
	view.Frame()
	view.Key(0, ui.KeyEscape)
	if a.sessionDetail != (sessionIdentity{}) || !view.Focused("side-project / main") {
		t.Fatalf("Back did not return to the matching list row: detail=%v target=%q view=%v", a.sessionDetail, a.managementFocusTarget, view.Texts())
	}
	if err := view.Click("side-project / main"); err != nil {
		t.Fatal(err, view.Texts())
	}
	generation, previous := a.sessionActivityGeneration, a.sessions
	replacement := *previous
	a.sessions = &replacement
	a.openManagedSessionActivity(main, previous, generation)
	if opens != 1 {
		t.Fatal("an action rendered for a previous observation authorized a new read")
	}
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	late := receiveUpdate(t, updates)
	preview := a.sessionActivity
	a.Now = func() time.Time { return replacement.ObservedAt.Add(sessionWaitFreshness) }
	view.Frame()
	late()
	view.Frame()
	if closes != 2 || a.sessionActivity != nil || len(preview.projections) != 0 || !view.Focused(a.text("sessionDetailBack")) {
		t.Fatal("an expired managed observation kept or published the activity")
	}
}

func TestHerdrCallerListOpensSavedActivityDirectly(t *testing.T) {
	a, updates := herdrActivityApp(t)
	a.Japanese = true
	opens := 0
	a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		opens++
		return func(context.Context) currentactivity.Result { return currentFixture() }, func() {}
	}, a.Publish)
	tt := ui.NewTester(a.ManagementView, 360, 700)
	const session, action = "side-project / main", "保存された作業記録を開く"
	listAction := a.text("sessionActivityOpenFromList")
	row, rowFound := tt.AccessByRole(ui.RoleButton, session)
	shortcut, shortcutFound := tt.AccessByRole(ui.RoleButton, listAction)
	if !rowFound || !shortcutFound || shortcut.Bounds.X < row.Bounds.X+row.Bounds.W ||
		shortcut.Bounds.X+shortcut.Bounds.W > 360 || opens != 0 {
		t.Fatalf("expected two separate controls at list width with no activity read: row=%+v, shortcut=%+v", row, shortcut)
	}
	report := a.herdrSessions
	copy := *report
	a.herdrSessions = &copy
	a.openCallerActivityFromList(sessionIdentity{herdrRef: report.Sessions[0].SessionRef}, report, a.sessionActivityGeneration)
	if a.sessionActivity != nil || opens != 0 {
		t.Fatal("a replaced report opened saved activity")
	}
	tt.Frame()
	if err := tt.Click(listAction); err != nil {
		t.Fatal(err, tt.Texts())
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if opens != 1 || a.sessionActivity == nil || !tt.HasText("セッション詳細に戻る") {
		t.Fatal("the list action did not open the activity directly", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(action) || a.sessionActivity != nil {
		t.Fatal("the session detail did not retain the activity action", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(session) || opens != 1 {
		t.Fatal("return to the session list lost focus or reopened the activity", tt.Texts())
	}
}

func TestHerdrSavedRecordBackReturnsOneLevel(t *testing.T) {
	a, updates := herdrActivityApp(t)
	a.Japanese = true
	reads := 0
	a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		reads++
		return func(context.Context) currentactivity.Result { return currentFixture() }, func() {}
	}, a.Publish)
	tt := ui.NewTester(a.ManagementView, 560, 650)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	const row, open, recordLabel = "side-project / main", "保存された作業記録を開く", "コマンド / 呼出の記録"
	click(row)
	click(open)
	receiveUpdate(t, updates)()
	tt.Frame()
	click("記録を開く")
	record := activityAccessibleName(t, tt, recordLabel)
	for _, escape := range []bool{false, true} {
		click(record)
		if !tt.Focused("作業記録に戻る") || tt.HasText("セッション詳細に戻る") {
			t.Fatal("record detail did not show and focus the immediate return destination")
		}
		if escape {
			tt.KeyDown(ui.KeyEscape)
			tt.KeyRepeat(0, ui.KeyEscape)
			tt.KeyUp(ui.KeyEscape)
		} else {
			click("作業記録に戻る")
		}
		if !tt.Focused(record) || !tt.HasText("セッション詳細に戻る") {
			t.Fatal("back skipped the activity list or lost record focus")
		}
	}
	tt.Key(0, ui.KeyEscape) // Collapse the record list before leaving the timeline.
	tt.KeyDown(ui.KeyEscape)
	tt.KeyRepeat(0, ui.KeyEscape)
	tt.KeyUp(ui.KeyEscape)
	if !tt.Focused(open) {
		t.Fatal("back did not restore the open-activity action")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(row) || reads != 1 {
		t.Fatal("return lost the session row or repeated the saved read")
	}
}

func TestHerdrCurrentActivityOffersManualWorkNameAndDrainsOnHide(t *testing.T) {
	a, updates := herdrActivityApp(t)
	started := make(chan topic.Input, 2)
	replies := make(chan topic.Result)
	closed := false
	a.ConfigureCallerActivity("main", false, func(preview *ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		preview.ConfigureTopic(func(ctx context.Context, input topic.Input) topic.Result {
			started <- input
			select {
			case result := <-replies:
				return result
			case <-ctx.Done():
				return topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Late result"}
			}
		})
		return func(context.Context) currentactivity.Result {
			result := currentFixture()
			result.WorkingDirectory = "/code/side-project"
			result.TopicInput = topic.Input{SchemaVersion: topic.SchemaVersion, Events: []topic.Event{
				{ID: "action-1", Kind: "read", Label: "internal/overview/session_detail.go"},
			}}
			return result
		}, func() { closed = true }
	}, a.Publish)
	a.openSessionDetail(sessionIdentity{herdrRef: a.herdrSessions.Sessions[0].SessionRef})
	tt := ui.NewTester(a.ManagementView, 450, 800)
	const open, generate, label = "Open saved activity", "Generate AI task label", "AI task label: Session detail"
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	if tt.HasText(generate) {
		t.Fatal("session metadata exposed a model action outside saved activity")
	}
	click(open)
	receiveUpdate(t, updates)()
	tt.Frame()
	if len(started) != 0 {
		t.Fatal("opening saved activity started the model")
	}
	click(generate)
	select {
	case input := <-started:
		if len(input.Events) != 1 || input.Events[0] != (topic.Event{ID: "action-1", Kind: "read", Label: "internal/overview/session_detail.go"}) {
			t.Fatalf("embedded work name used unexpected descriptors: %+v", input)
		}
	case <-time.After(time.Second):
		t.Fatal("explicit generation did not start")
	}
	replies <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Session detail"}
	receiveUpdate(t, updates)()
	tt.Frame()
	if !tt.HasText(label) {
		t.Fatal("generated label missing from embedded activity")
	}
	click("Refresh")
	receiveUpdate(t, updates)()
	tt.Frame()
	if tt.HasText(label) || len(started) != 0 {
		t.Fatal("refresh retained old work name or automatically regenerated")
	}
	click(generate)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("second manual generation did not start")
	}
	preview := a.sessionActivity
	a.HideManagement()
	receiveUpdate(t, updates)()
	if !closed || a.sessionActivity != nil || preview.topicResult != nil || len(preview.current.topicInput.Events) != 0 {
		t.Fatal("hiding the view retained work-name state or left its source alive")
	}
}

func TestHerdrSessionActivityKeepsDistinctReportedLocations(t *testing.T) {
	for _, savedDirectory := range []string{"/code/side-project", "/code/another/side-project"} {
		t.Run(savedDirectory, func(t *testing.T) {
			a, updates := herdrActivityApp(t)
			savedAt := currentFixture().Batch.ObservedAt.Add(3*time.Minute + 4*time.Second)
			a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
				return func(context.Context) currentactivity.Result {
					result := currentFixture()
					result.WorkingDirectory = savedDirectory
					result.Batch.ObservedAt = savedAt
					return result
				}, func() {}
			}, a.Publish)
			a.openSessionDetail(sessionIdentity{herdrRef: a.herdrSessions.Sessions[0].SessionRef})
			a.openSessionActivity(a.sessionDetail, a.herdrSessions, a.sessionActivityGeneration)
			receiveUpdate(t, updates)()
			tt := ui.NewTester(a.ManagementView, 560, 650)
			at := a.herdrSessions.ObservedAt.Local()
			if node, ok := tt.AccessByRole(ui.RoleGroup, "Observed "+at.Format("01/02 15:04")); !ok || node.Description != "Observed "+at.Format("2006-01-02 15:04:05.999999999") {
				t.Fatal("embedded observation time lost its accessible timestamp", node)
			}
			savedAtLocal := savedAt.Local()
			if node, ok := tt.AccessByRole(ui.RoleGroup, "Saved records read "+savedAtLocal.Format("01/02 15:04")); !ok || node.Description != "Saved records read "+savedAtLocal.Format("2006-01-02 15:04:05.999999999") {
				t.Fatal("saved records lost their distinct collection timestamp", node)
			}
			const herdrLocation = "Herdr-reported directory: side-project"
			if shown := tt.HasText(herdrLocation); shown != (savedDirectory != "/code/side-project") {
				t.Fatal("location visibility did not reflect full-path equality")
			}
			if shown := tt.HasText("Saved record reports a different path"); shown != (savedDirectory != "/code/side-project") {
				t.Fatal("visible difference did not reflect full-path equality")
			}
			if !tt.HasText("Herdr-reported status: working") || !tt.HasText("side-project") {
				t.Fatal("compact header lost the observation or saved working location")
			}
		})
	}
}

func TestHerdrStatusAgesWhileTimelineRemainsOpen(t *testing.T) {
	a, updates := herdrActivityApp(t)
	opens, closes := 0, 0
	a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		opens++
		return func(context.Context) currentactivity.Result { return currentFixture() }, func() { closes++ }
	}, a.Publish)
	initial := a.herdrSessions.ObservedAt.Add(40 * time.Second)
	var tt *ui.Tester
	var start time.Time
	a.Now = func() time.Time {
		if tt == nil {
			return initial
		}
		return initial.Add(tt.Now().Sub(start))
	}
	tt = ui.NewTester(a.ManagementView, 560, 650)
	start = tt.Now()
	for _, label := range []string{"side-project / main", "Open saved activity"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	staleLabel := a.text("sessionsStale")
	tt.Advance(19 * time.Second)
	if opens != 1 || tt.HasText(staleLabel) {
		t.Fatal("Herdr observation expired before its deadline", tt.Texts())
	}
	tt.Advance(time.Second)
	if !tt.HasText(staleLabel) || !tt.HasText("Herdr-reported status: working") || a.sessionActivity == nil || closes != 0 {
		t.Fatal("Herdr observation did not age independently of the open saved activity", tt.Texts())
	}
	for _, label := range []string{"Open saved activity", "side-project / main"} {
		tt.Key(0, ui.KeyEscape)
		if !tt.HasText(staleLabel) || !tt.Focused(label) {
			t.Fatal("return lost the Herdr age or the originating control", label, tt.Texts())
		}
	}
	if opens != 1 || closes != 1 {
		t.Fatal("Herdr expiry or navigation reopened the saved activity source")
	}
}

func checkHerdrUnavailableActivity(t *testing.T, reason, notice string) {
	t.Helper()
	a, updates := herdrActivityApp(t)
	opens, closes, standaloneCloses := 0, 0, 0
	a.CloseActivity = func() { standaloneCloses++ }
	a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		opens++
		if standaloneCloses != opens {
			t.Error("inline source opened before standalone activity disposed")
		}
		return func(context.Context) currentactivity.Result {
			return currentactivity.Result{Batch: activity.Batch{Availability: activity.Unavailable}, Reason: reason}
		}, func() { closes++ }
	}, a.Publish)
	a.Publish = func(fn func()) {
		t.Error("inline activity used the overview publisher")
		updates <- fn
	}
	tt := ui.NewTester(a.ManagementView, 560, 650)
	const row = "side-project / main"
	if err := tt.Click(row); err != nil {
		t.Fatal(err)
	}
	if opens != 0 || standaloneCloses != 0 || !tt.HasText("Open saved activity") {
		t.Fatal("opening row issued activity IO or omitted its action")
	}
	if err := tt.Click("Open saved activity"); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	for _, label := range []string{"Saved activity", notice, "Herdr-reported status: working", "Herdr-reported directory: side-project", "Observed " + a.herdrSessions.ObservedAt.Local().Format("01/02 15:04")} {
		if !tt.HasText(label) {
			t.Error("missing inline evidence", label)
		}
	}
	if opens != 1 || tt.HasText("Fictional examples") || tt.HasText("Process observations") {
		t.Fatal("unexpected fixture UI or duplicate source opened")
	}
	if !tt.Focused("Back to session") {
		t.Fatal("unavailable saved history did not focus the return action")
	}
	tt.Key(ui.Cmd, ui.KeyR)
	if preview := a.sessionActivity; !preview.currentRefreshDisabled() || preview.current.loading {
		t.Fatal("unavailable saved history retried the closed binding")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if closes != 1 || tt.HasText(notice) || !tt.Focused("Open saved activity") {
		t.Fatal("Escape lost launch focus or failed to dispose inline activity")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.Focused(row) || tt.HasText("Open saved activity") {
		t.Fatal("Escape did not return to the originating row")
	}
}

func TestHerdrSessionActivityRequiresExactCurrentCallerReport(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*App)
	}{
		{"missing launch context", func(a *App) { a.herdrCallerPresent = false }},
		{"different launch identity", func(a *App) { a.herdrExpectedSessionID = "side" }},
		{"same location and different session", func(a *App) { a.herdrSessions.Sessions[0].SessionRef.Value = "side" }},
		{"same identifier and different ref kind", func(a *App) { a.herdrSessions.Sessions[0].SessionRef.Kind = "session_tree_id" }},
		{"same identifier and different report source", func(a *App) { a.herdrSessions.Source = sessionSourceManaged }},
		{"same identifier and different report scope", func(a *App) { a.herdrSessions.Scope = "real_home_managed" }},
		{"inactive observation", func(a *App) { a.sessionStale = true }},
		{"unavailable report", func(a *App) { a.herdrSessions.State = "unavailable" }},
		{"two managed threads with matching tree", func(a *App) {
			tree := "main"
			a.sessionSource = sessionSourceManaged
			a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Sessions: []sessionRow{
				{ThreadID: "thread-main", SessionID: &tree}, {ThreadID: "thread-side", SessionID: &tree},
			}}
			for _, row := range a.sessions.Sessions {
				a.openSessionDetail(sessionIdentity{threadID: row.ThreadID})
				a.openSessionActivity(a.sessionDetail, a.herdrSessions, a.sessionActivityGeneration)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := herdrActivityApp(t)
			a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
				t.Fatal("ineligible row opened saved activity")
				return nil, nil
			}, a.Publish)
			tc.change(a)
			if a.sessionSource == sessionSourceHerdr {
				a.openSessionDetail(sessionIdentity{herdrRef: a.herdrSessions.Sessions[0].SessionRef})
				a.openSessionActivity(a.sessionDetail, a.herdrSessions, a.sessionActivityGeneration)
			}
			tt := ui.NewTester(a.ManagementView, 560, 650)
			if tt.HasText("Open saved activity") || !tt.HasText("Saved activity unavailable") {
				t.Fatal("ineligible row offered saved activity")
			}
		})
	}
}

func TestHerdrSessionActivityDoesNotPublishAfterTeardown(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(*App)
	}{
		{"app hide or minimize", (*App).HideSessionPresentation},
		{"window hide", (*App).HideManagement},
		{"window close", (*App).CloseManagementWindow},
		{"source change", func(a *App) { a.setSessionSource(sessionSourceManaged) }},
		{"other activity", func(a *App) { a.requestActivity() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, updates := herdrActivityApp(t)
			sourceClosed := false
			a.OpenActivity = func() {
				if !sourceClosed {
					t.Error("standalone preview opened before disposing of inline source")
				}
			}
			a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
				return func(context.Context) currentactivity.Result { return currentFixture() }, func() { sourceClosed = true }
			}, a.Publish)
			a.openSessionDetail(sessionIdentity{herdrRef: a.herdrSessions.Sessions[0].SessionRef})
			generation := a.sessionActivityGeneration
			a.openSessionActivity(a.sessionDetail, a.herdrSessions, generation)
			preview := a.sessionActivity
			if preview == nil {
				t.Fatal("matching activity failed to open")
			}
			late := receiveUpdate(t, updates)
			tc.end(a)
			late()
			a.openSessionActivity(a.sessionDetail, a.herdrSessions, generation)
			if !sourceClosed || a.sessionActivity != nil || len(preview.projections) != 0 || preview.current.mailbox != nil {
				t.Fatal("teardown retained source or allowed superseded publication or action")
			}
		})
	}
}

func TestHerdrSessionActivityChecksSelectionAfterStandaloneDisposal(t *testing.T) {
	a, _ := herdrActivityApp(t)
	a.ConfigureCallerActivity("main", false, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
		t.Fatal("stale selection opened a source")
		return nil, nil
	}, a.Publish)
	a.CloseActivity = a.HideManagement
	a.openSessionDetail(sessionIdentity{herdrRef: a.herdrSessions.Sessions[0].SessionRef})
	a.openSessionActivity(a.sessionDetail, a.herdrSessions, a.sessionActivityGeneration)
	if a.sessionActivity != nil || a.sessionDetail != (sessionIdentity{}) {
		t.Fatal("hidden management view reopened")
	}
}
