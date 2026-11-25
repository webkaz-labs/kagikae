package overview

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func TestCurrentLunaSummaryRequiresSelectionAndGeneration(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	defer a.Close()
	updates := make(chan func(), 8)
	a.Publish = func(fn func()) { updates <- fn }
	apply := func() { receiveUpdate(t, updates)() }
	requests := make(chan []topic.Operation, 4)
	replies := make(chan topic.Result, 1)
	a.ConfigureCurrentLunaTopic(func(ctx context.Context, operations []topic.Operation) topic.Result {
		requests <- operations
		select {
		case reply := <-replies:
			return reply
		case <-ctx.Done():
			return topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Late summary"}
		}
	})
	fixture := currentactivity.Result{
		Batch: activity.Batch{Availability: activity.Partial, ObservedAt: testNow, Events: []activity.Event{
			{ID: "record-a", Kind: activity.ToolResponse, Label: "edit", ObservedAt: testNow},
		}},
		WorkingDirectory: "/code/side-project",
		LunaOperations:   []topic.Operation{{ID: "action-1", Kind: "read"}, {ID: "action-2", Kind: "search"}},
		TopicInput: topic.Input{SchemaVersion: topic.SchemaVersion, Events: []topic.Event{
			{ID: "source-record-id", Kind: "read", Label: "internal/overview/session_detail.go"},
			{ID: "another-record-id", Kind: "search", Label: "search"},
		}},
	}
	a.StartCurrent(func(context.Context) currentactivity.Result { return fixture }, nil)
	apply()
	view := ui.NewTester(a.View, 450, 600)
	checkIdle := func() {
		t.Helper()
		if a.topicBusy() || len(requests) != 0 {
			t.Fatal("Luna ran without an eligible generation action")
		}
	}
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	const (
		luna       = "GPT-6 Luna"
		action     = "Generate AI operation summary"
		cancel     = "Cancel operation summary generation"
		disclosure = "Send recent operation types and generated ordinals to GPT-6 Luna in the cloud via Codex."
	)
	view.Frame()
	if selected, ok := view.AccessByRole(ui.RoleToggleButton, "On-device"); !ok || !selected.Checked ||
		!view.HasText("AI task label helper unavailable in this app") || view.HasText(disclosure) || view.HasText(action) || len(a.current.topicInput.Events) != 0 {
		t.Fatal("configuring Luna alone displaced the Apple default or retained local path labels")
	}
	if remote, ok := view.AccessByRole(ui.RoleToggleButton, luna); !ok || remote.Checked || remote.Description != disclosure {
		t.Fatal("Luna choice lacks its payload disclosure")
	}
	a.requestTopic()
	checkIdle()
	click(luna)
	checkIdle()
	if generate, ok := view.AccessByRole(ui.RoleButton, action); !ok || generate.Disabled || generate.Description != disclosure || !view.HasText(disclosure) {
		t.Fatalf("Luna generation lacks its payload disclosure: found=%t node=%+v model=%t operations=%v texts=%v",
			ok, generate, a.topicUseLuna, a.current.lunaOperations, view.Texts())
	}
	want := []topic.Operation{{ID: "action-1", Kind: "read"}, {ID: "action-2", Kind: "search"}}
	generate := func() {
		t.Helper()
		a.focusTarget = activityTopicKey
		view.Frame()
		view.Key(0, ui.KeyEnter)
		select {
		case got := <-requests:
			if !slices.Equal(got, want) {
				t.Fatalf("Luna received %v, want %v", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("explicit Luna generation did not run")
		}
		if !view.Focused(cancel) {
			t.Fatal("generating did not focus Cancel")
		}
	}
	generate()
	view.Key(0, ui.KeyEnter)
	apply()
	view.Frame()
	if !view.Focused(action) || a.topicResult != nil {
		t.Fatal("cancelling lost the selected Luna action or published a late result")
	}
	generate()
	click("Open the last record")
	if view.HasText(action) || view.HasText(luna) || !view.HasText(cancel) {
		t.Fatal("record detail should expose the pending cancel action only")
	}
	replies <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Read and search"}
	apply()
	view.Frame()
	if summary, ok := view.AccessByRole(ui.RoleStatus, "AI operation summary: Read and search"); !ok ||
		summary.Description != "Generated with GPT-6 Luna via Codex" {
		t.Fatal("record detail lacked the attributed operation summary")
	}
	click("Back")
	a.requestTopic()
	checkIdle()
	click("On-device")
	if a.topicResult != nil || view.HasText("AI operation summary: Read and search") {
		t.Fatal("switching to Apple retained the previous Luna operation summary")
	}
	click(luna)
	generate()
	click("On-device")
	apply()
	view.Frame()
	if a.topicUseLuna || a.topicResult != nil {
		t.Fatal("switching models while pending published a late Luna summary")
	}
	checkIdle()
}

func TestCurrentLunaOnlyConfiguresStandaloneCurrentRecords(t *testing.T) {
	overview := NewCurrentActivityPreview(false)
	overview.ReturnOverview = func() {}
	session := NewCurrentActivityPreview(false)
	session.returnToSession = func() {}
	disabled := NewCurrentActivityPreview(false)
	disabled.noWorkName = true
	for _, preview := range []*ActivityPreview{NewActivityPreview(false), overview, session, disabled} {
		preview.ConfigureCurrentLunaTopic(func(context.Context, []topic.Operation) topic.Result { return topic.Result{} })
		if preview.lunaTopicRequest != nil || ui.NewTester(preview.View, 450, 600).HasText("GPT-6 Luna") {
			t.Fatal("Luna was enabled outside standalone current records")
		}
		preview.Close()
	}
}

func TestCurrentTopicGenerationIsManualAndBoundToPublishedRead(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	defer a.Close()
	published := make(chan func(), 10)
	a.Publish = func(fn func()) { published <- fn }
	apply := func() {
		t.Helper()
		select {
		case fn := <-published:
			fn()
		case <-time.After(time.Second):
			t.Fatal("callback did not arrive")
		}
	}
	calls := make(chan topic.Input, 10)
	replies := make(chan topic.Result, 1)
	a.ConfigureTopic(func(ctx context.Context, input topic.Input) topic.Result {
		calls <- input
		select {
		case result := <-replies:
			return result
		case <-ctx.Done():
			return topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Cancelled topic"}
		}
	})
	assertNoCalls := func() {
		t.Helper()
		select {
		case <-calls:
			t.Fatal("helper ran without an eligible generation action")
		default:
		}
	}
	expectInput := func(label string) {
		t.Helper()
		select {
		case input := <-calls:
			data, err := topic.Encode(input)
			want := `{"schema_version":1,"events":[{"id":"action-1","kind":"read","label":"` + label + `"}]}`
			if err != nil || string(data) != want {
				t.Fatalf("helper input differs from approved fields: %q %v", data, err)
			}
		case <-time.After(time.Second):
			t.Fatal("explicit action did not request a topic")
		}
	}
	readInputs := make(chan string, 1)
	read := func(ctx context.Context) currentactivity.Result {
		select {
		case label := <-readInputs:
			return currentactivity.Result{
				Batch: activity.Batch{Availability: activity.Partial, ObservedAt: testNow, Events: []activity.Event{
					{ID: "record-1", Kind: activity.ToolRequest, Label: "read", ObservedAt: testNow},
					{ID: "record-2", Kind: activity.ToolResponse, Label: "read", ObservedAt: testNow},
				}},
				WorkingDirectory: "/code/side-project",
				TopicInput: topic.Input{SchemaVersion: topic.SchemaVersion, Events: []topic.Event{
					{ID: "action-1", Kind: "read", Label: label},
				}},
			}
		case <-ctx.Done():
			return currentactivity.Result{}
		}
	}
	tt := ui.NewTester(a.View, 360, 500)
	a.StartCurrent(read, nil)
	a.requestTopic()
	assertNoCalls()
	readInputs <- "internal/overview/session_detail.go"
	apply()
	assertNoCalls()
	tt.Frame()
	heading, hasHeading := tt.AccessByRole(ui.RoleHeading, "Working location: side-project")
	action, hasAction := tt.AccessByRole(ui.RoleButton, "Generate AI task label")
	if !hasHeading || !hasAction || action.Bounds.Y < heading.Bounds.Y+heading.Bounds.H {
		t.Fatal("generation action should follow the working location")
	}
	for i := 0; i < 20 && !tt.Focused("Generate AI task label"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused("Generate AI task label") {
		t.Fatal("generation action is not reachable by keyboard")
	}
	tt.Key(0, ui.KeyEnter)
	expectInput("internal/overview/session_detail.go")
	if !tt.Focused("Cancel task label generation") || !tt.HasText("Generating an AI task label") {
		t.Fatal("the pending operation lost keyboard focus or its status")
	}
	a.requestTopic()
	assertNoCalls()
	tt.KeyRepeat(0, ui.KeyEnter)
	if !tt.Focused("Cancel task label generation") || !tt.HasText("Generating an AI task label") {
		t.Fatal("holding the generation key canceled the request")
	}
	tt.Key(0, ui.KeyEnter)
	apply()
	tt.Frame()
	if !tt.Focused("Generate AI task label") || tt.HasText("Cancelled topic") || tt.HasText("Generating an AI task label") || !tt.HasText("Last record in this read") {
		t.Fatal("cancel did not restore the action or discard the late result")
	}
	tt.Key(0, ui.KeyEnter)
	expectInput("internal/overview/session_detail.go")
	if !tt.Focused("Cancel task label generation") {
		t.Fatal("retry did not expose the cancel action")
	}
	cancelControl, found := tt.AccessByRole(ui.RoleButton, "Cancel task label generation")
	if !found {
		t.Fatal("pending generation has no accessible cancel control")
	}
	x := cancelControl.Bounds.X + cancelControl.Bounds.W/2
	y := cancelControl.Bounds.Y + cancelControl.Bounds.H/2
	tt.Press(x, y)
	replies <- topic.Result{Availability: topic.AvailabilityUnavailable, Reason: topic.ReasonModelUnavailable}
	apply()
	tt.Frame()
	tt.Release(x, y)
	if a.topicLoading {
		t.Fatal("releasing Cancel after completion started another generation")
	}
	assertNoCalls()
	if !tt.HasText("On-device model unavailable") || !tt.Focused("Generate AI task label") {
		t.Fatalf("unavailability lost its reason or keyboard retry: model focus %q, texts %v", a.focusTarget, tt.Texts())
	}
	openPendingRecord := func() {
		t.Helper()
		tt.Frame()
		if err := tt.Click("Open the last record"); err != nil {
			t.Fatal(err)
		}
		if !tt.Focused("Back") || tt.HasText("Generate AI task label") {
			t.Fatal("opening a record should focus Back and leave generation on the session view")
		}
		if _, found := tt.AccessByRole(ui.RoleStatus, "Generating an AI task label"); !found {
			t.Fatal("the record detail lost the generation status")
		}
		for i := 0; i < 10 && !tt.Focused("Cancel task label generation"); i++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused("Cancel task label generation") {
			t.Fatal("the record detail cancel action is not reachable by keyboard")
		}
	}
	backToLatestRecord := func() {
		t.Helper()
		if err := tt.Click("Back"); err != nil {
			t.Fatal(err)
		}
		if !tt.Focused("Open the last record") {
			t.Fatal("leaving the record lost the originating control")
		}
	}
	a.requestTopic()
	expectInput("internal/overview/session_detail.go")
	openPendingRecord()
	tt.Key(0, ui.KeySpace)
	apply()
	tt.Frame()
	tt.KeyRepeat(0, ui.KeySpace)
	if !tt.Focused("About these records") || a.current.contextOpen || tt.HasText("Cancelled topic") || tt.HasText("Generating an AI task label") {
		t.Fatal("cancel in the record detail should focus record help without opening it or showing a late result")
	}
	backToLatestRecord()
	a.requestTopic()
	expectInput("internal/overview/session_detail.go")
	openPendingRecord()
	replies <- topic.Result{Availability: topic.AvailabilityUnavailable, Reason: topic.ReasonUnsupportedLocale}
	apply()
	tt.Frame()
	const languageUnavailable = "Language unsupported by the on-device model"
	if _, found := tt.AccessByRole(ui.RoleStatus, languageUnavailable); !found ||
		!tt.Focused("About these records") || tt.HasText("Generate AI task label") || tt.HasText("Generating an AI task label") {
		t.Fatal("the record detail lost the model's availability reason or interrupted reading")
	}
	backToLatestRecord()
	a.requestTopic()
	expectInput("internal/overview/session_detail.go")
	openPendingRecord()
	replies <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "All work completed"}
	apply()
	tt.Frame()
	const generated = "AI task label: All work completed"
	if !tt.Focused("About these records") || !tt.HasText(generated) || tt.HasText("Generate AI task label") {
		t.Fatal("completion in the record detail should focus record help and show the generated label")
	}
	backToLatestRecord()
	location, hasLocation := tt.AccessByRole(ui.RoleHeading, "Working location: side-project")
	label, hasLabel := tt.AccessByRole(ui.RoleStatus, generated)
	if !hasLocation || !hasLabel || label.Description != "Generated on this Mac" ||
		label.Bounds.Y < location.Bounds.Y+location.Bounds.H || a.projections[0].Availability != activity.Partial {
		t.Fatal("model output swallowed or altered observed state")
	}
	const resume = "Resume updates"
	button, canResume := tt.AccessByRole(ui.RoleButton, resume)
	if !canResume || button.Disabled || button.Description != "Resume automatic updates and clear the AI task label." {
		t.Fatalf("the current timeline should explain resuming and clearing the AI label: found=%t, button=%+v, texts=%v", canResume, button, tt.Texts())
	}
	if err := tt.Click(resume); err != nil {
		t.Fatal(err)
	}
	a.requestTopic()
	assertNoCalls()
	if a.topicResult != nil || len(a.current.topicInput.Events) != 0 || len(a.projections[0].Rows) != 3 {
		t.Fatal("refresh did not clear topic data while preserving previous records")
	}
	readInputs <- "./read"
	apply()
	tt.Frame()
	if !tt.Focused("Refresh") || tt.HasText(resume) {
		t.Fatal("resuming should restore the ordinary refresh action without losing focus")
	}
	a.requestTopic()
	expectInput("./read")
	oldTopic := a.topicPending
	a.RefreshCurrent()
	apply() // cancellation callback must not publish
	if a.topicResult != nil || a.topicLoading || len(a.current.topicInput.Events) != 0 {
		t.Fatal("refresh let a cancelled result or old descriptors through")
	}
	readInputs <- "docs/DESIGN.md"
	apply()
	a.requestTopic()
	expectInput("docs/DESIGN.md")
	replies <- topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Queued topic"}
	select {
	case <-a.topicDone:
	case <-time.After(time.Second):
		t.Fatal("topic process did not finish")
	}
	queuedTopic := a.topicPending
	a.Close()
	apply() // no GUI servicing was needed to dispose the view
	for _, pending := range []*pendingTopic{oldTopic, queuedTopic} {
		pending.Lock()
		retained := pending.result != nil
		pending.Unlock()
		if retained {
			t.Fatal("a deferred callback retained a dismissed topic result")
		}
	}
	if len(a.current.topicInput.Events)+len(a.current.mailboxTopicInput.Events) != 0 || a.topicResult != nil || len(a.projections) != 0 {
		t.Fatal("dismissed view retained topic or record data")
	}
}

func TestUnconfiguredCurrentTopicDoesNotRetainDescriptors(t *testing.T) {
	a := NewCurrentActivityPreview(true)
	defer a.Close()
	fn := make(chan func(), 1)
	a.Publish = func(update func()) { fn <- update }
	a.StartCurrent(func(context.Context) currentactivity.Result {
		return currentactivity.Result{
			Batch:      activity.Batch{Availability: activity.Partial, ObservedAt: testNow},
			TopicInput: topic.Input{Events: []topic.Event{{Label: "private path"}}},
		}
	}, nil)
	select {
	case publish := <-fn:
		publish()
	case <-time.After(time.Second):
		t.Fatal("record projection did not publish")
	}
	if len(a.current.topicInput.Events) != 0 {
		t.Fatal("the unconfigured route retained topic data")
	}
	tt := ui.NewTester(a.View, 360, 500)
	if tt.HasText("AI 作業名を生成") {
		t.Fatal("unconfigured route exposed topic action")
	}
	if err := tt.Click("この記録について"); err != nil || !tt.HasText("このアプリでは AI 作業名の生成ヘルパーを利用できません") {
		t.Fatal("record information should explain why the action is unavailable", err)
	}
}

func TestCurrentTopicShowsReasonWhenRecordsHaveNoEligibleRequests(t *testing.T) {
	a := NewCurrentActivityPreview(true)
	defer a.Close()
	published := make(chan func(), 1)
	a.Publish = func(fn func()) { published <- fn }
	calls := make(chan struct{}, 1)
	a.ConfigureTopic(func(context.Context, topic.Input) topic.Result {
		calls <- struct{}{}
		return topic.Result{}
	})
	reads := make(chan currentactivity.Result, 1)
	pathless := currentactivity.Result{
		Batch: activity.Batch{Availability: activity.Partial, ObservedAt: testNow, Events: []activity.Event{
			{ID: "record-1", Kind: activity.ToolRequest, Label: "read", ObservedAt: testNow},
		}},
		TopicInput: topic.Input{SchemaVersion: topic.SchemaVersion, Events: []topic.Event{
			{ID: "action-1", Kind: "read", Label: "read"},
		}},
	}
	withSubject := pathless
	withSubject.TopicInput.Events = []topic.Event{{ID: "action-1", Kind: "read", Label: "internal/overview/session_detail.go"}}
	reads <- withSubject
	a.StartCurrent(func(ctx context.Context) currentactivity.Result {
		select {
		case result := <-reads:
			return result
		case <-ctx.Done():
			return currentactivity.Result{}
		}
	}, nil)
	apply := func() {
		t.Helper()
		select {
		case publish := <-published:
			publish()
		case <-time.After(time.Second):
			t.Fatal("record projection did not publish")
		}
	}
	apply()
	tt := ui.NewTester(a.View, 360, 500)
	for i := 0; i < 3 && !tt.Focused("AI 作業名を生成"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused("AI 作業名を生成") {
		t.Fatal("the generation action is not reachable by keyboard")
	}
	reads <- pathless
	tt.Key(ui.Cmd, ui.KeyR)
	apply()
	tt.Frame()
	if !tt.HasText("記録から作業の対象を特定できません") || tt.HasText("AI 作業名を生成") || a.topicLoading {
		t.Fatal("operation kinds alone should explain why there is no work title without offering generation")
	}
	if !tt.Focused("この記録について") || a.focusTarget != currentContextHelpKey {
		t.Fatalf("focus should move to record help when the generation action disappears: target=%q", a.focusTarget)
	}
	help, found := tt.AccessByRole(ui.RoleDisclosure, "この記録について")
	if !found || !strings.HasSuffix(help.Description, "記録から作業の対象を特定できません") {
		t.Fatalf("focused help did not explain why generation was removed: found=%v description=%q", found, help.Description)
	}
	a.requestTopic()
	if a.topicLoading {
		t.Fatal("generation started without an identified subject")
	}
	select {
	case <-calls:
		t.Fatal("model received operation kinds without a subject")
	default:
	}
	reads <- currentactivity.Result{Batch: activity.Batch{Availability: activity.Partial, ObservedAt: testNow, Events: []activity.Event{
		{ID: "record-2", Kind: activity.ToolRequest, Label: "code_unclassified", ObservedAt: testNow},
	}}}
	tt.Key(ui.Cmd, ui.KeyR)
	apply()
	tt.Frame()
	if !tt.HasText("記録から作業の対象を特定できません") || tt.HasText("作業名の対象となる操作記録なし") || tt.HasText("AI 作業名を生成") {
		t.Fatal("unclassified requests should show unknown subject, not an empty timeline")
	}
	for _, record := range []activity.Event{
		{ID: "coverage-1", Kind: activity.Gap, Label: "incomplete_coverage", ObservedAt: testNow},
		{ID: "record-1", Kind: activity.AgentLifecycle, Label: "started", ObservedAt: testNow},
	} {
		reads <- currentactivity.Result{Batch: activity.Batch{Availability: activity.Partial, ObservedAt: testNow, Events: []activity.Event{record}}}
		tt.Key(ui.Cmd, ui.KeyR)
		apply()
		tt.Frame()
		if !tt.HasText("作業名の対象となる操作記録なし") || tt.HasText("記録から作業の対象を特定できません") || tt.HasText("AI 作業名を生成") {
			t.Fatalf("%s alone should not count as a tool record", record.Kind)
		}
		help, found := tt.AccessByRole(ui.RoleDisclosure, "この記録について")
		if !found || !strings.HasSuffix(help.Description, "作業名の対象となる操作記録なし") {
			t.Fatalf("record help did not explain why %s cannot supply a task label", record.Kind)
		}
	}
}
