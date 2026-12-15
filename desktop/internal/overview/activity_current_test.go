package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/desktop/internal/topic"
)

func currentFixture() currentactivity.Result {
	at := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	zero := 0
	return currentactivity.Result{Batch: activity.Batch{
		Session:      activity.Session{Ref: activity.SessionRef{Source: "private-source", Kind: "private-kind", ID: "private-session"}, Name: "private-name", Tool: "private-tool", Parent: &activity.SessionRef{ID: "private-parent"}},
		Availability: activity.Partial, ObservedAt: at,
		Events: []activity.Event{{ID: "record-0", Kind: activity.ToolRequest, Label: "command", ObservedAt: at, OccurredAt: &at, Operation: activity.Command, Phase: activity.Finished, Result: &activity.Result{ExitCode: &zero}, ActorRef: "private-actor", TurnID: "private-turn", ActionID: "private-action"}, {ID: "record-1", Kind: activity.ToolResponse, Label: "code_unclassified", ObservedAt: at}},
	}, Reason: "private-error"}
}

func TestCurrentProjectionAllowlistAndRecordSemantics(t *testing.T) {
	projection, reason := currentActivityProjection(currentFixture())
	encoded, _ := json.Marshal(projection)
	if strings.Contains(string(encoded), "private") || reason != "incomplete_coverage" || len(projection.Rows) != 3 {
		t.Fatalf("private metadata escaped: %s / %s", encoded, reason)
	}
	a := NewCurrentActivityPreview(true)
	a.projections, a.current.started = []activity.Projection{projection}, true
	a.selectedSession = projection.Session.Ref
	a.expanded[projection.Session.Ref] = true
	tt := ui.NewTester(a.View, 450, 700)
	localClock := currentFixture().Batch.ObservedAt.In(time.Local).Format("15:04")
	for _, text := range []string{"現在の Codex", "呼出の記録", "応答の記録", "コード・未分類", "記録 " + localClock, localClock + " に観測", "アプリを起動した Codex セッションの保存記録"} {
		if !tt.HasText(text) {
			t.Fatal("current record presentation missing", text)
		}
	}
	for _, text := range []string{"架空の例", "AI 作業名", "コマンド終了 0", "終了未観測"} {
		if tt.HasText(text) {
			t.Fatal("fictional or lifecycle interpretation escaped", text)
		}
	}
	a.selected = &activitySelection{CurrentKey: activityRowKey(projection.Session.Ref, projection.Rows[0])}
	tt = ui.NewTester(a.View, 450, 700)
	if !tt.HasText("コマンド / 呼出の記録") || !tt.HasText("記録時刻: "+mustQuotaTestTime(t, "2026-11-17T12:00:00Z").Local().Format("01/02 15:04")) || !tt.HasText("実行時刻は不明") || tt.HasText("session_id: current") {
		t.Fatal("restricted metadata view missing")
	}
	if got := activityTopicInput(projection); len(got.Events) != 0 {
		t.Fatal("neutral records reached model descriptors", got)
	}
}

func TestCurrentStructuredCommandOutcomeVisibleInTimelineAndDetails(t *testing.T) {
	fixture := currentFixture()
	at := fixture.Batch.ObservedAt
	code := 2
	fixture.Batch.Events = []activity.Event{
		{ID: "record-1", Kind: activity.ToolRequest, Label: "read", ObservedAt: at},
		{ID: "record-2", Kind: activity.Action, Operation: activity.Command, Phase: activity.Finished, Result: &activity.Result{ExitCode: &code, DelegationRequestID: "private-link", ToolError: true}, ActorRef: "private-actor", ObservedAt: at, OccurredAt: &at},
	}
	projection, reason := currentActivityProjection(fixture)
	if len(projection.Rows) != 3 || reason != "incomplete_coverage" {
		t.Fatalf("missing command record: %+v (%s)", projection, reason)
	}
	row := projection.Rows[1]
	if row.Result == nil || row.Result.ToolError || row.Result.DelegationRequestID != "" || row.ActorRef != "" {
		t.Fatalf("unprojected command metadata: %+v", row)
	}
	a := NewCurrentActivityPreview(true)
	a.projections, a.current.started = []activity.Projection{projection}, true
	a.selectedSession = projection.Session.Ref
	a.expanded[projection.Session.Ref] = true
	tt := ui.NewTester(a.View, 450, 700)
	if !tt.HasText("コマンド終了 2") {
		t.Fatal("missing command exit in timeline")
	}
	a.current.recordFilter = "read"
	if tt = ui.NewTester(a.View, 450, 700); !tt.HasText("コマンド終了 2") {
		t.Fatal("command failure hidden by the read filter")
	}
	a.selected = &activitySelection{CurrentKey: activityRowKey(projection.Session.Ref, row)}
	tt = ui.NewTester(a.View, 450, 700)
	if !tt.HasText("コマンド / コマンド終了 2") || tt.HasText("実際のログインとコマンドの結果: 不明") {
		t.Fatal("missing or contradictory command details")
	}
	if got := activityTopicInput(projection); len(got.Events) != 0 {
		t.Fatal("command outcome reached model descriptors", got)
	}
}

func TestCurrentRetentionCountsCoverageAndDropsUnknownKinds(t *testing.T) {
	result := currentFixture()
	template := result.Batch.Events[0]
	result.Batch.Events = nil
	for index := 0; index < 700; index++ {
		event := template
		event.ID = fmt.Sprintf("record-%x", index)
		result.Batch.Events = append(result.Batch.Events, event)
	}
	projection, _ := currentActivityProjection(result)
	if len(projection.Rows) != 500 || projection.Rows[499].Kind != activity.Gap {
		t.Fatal("coverage not included in memory bound", len(projection.Rows))
	}
	result.Batch.Events = []activity.Event{{ID: "message", Kind: activity.AgentReport, Label: "private-conversation", ObservedAt: template.ObservedAt}}
	projection, reason := currentActivityProjection(result)
	if projection.Availability != activity.Unavailable || len(projection.Rows) != 0 || reason != "invalid_projection" {
		t.Fatal("unsupported payload accepted")
	}
	result.Batch.Availability, result.Reason = activity.Unavailable, "private-error"
	_, reason = currentActivityProjection(result)
	if reason != "source_unavailable" {
		t.Fatal("unprojected reason retained", reason)
	}
}

func TestCurrentReadCoalescingRetentionRefreshAndClose(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	if len(a.projections) != 0 || a.current.started || a.scenario != "" {
		t.Fatal("constructor read fictional data")
	}
	callbacks := make(chan func(), 2)
	a.Publish = func(fn func()) { callbacks <- fn }
	reads, sourceClosed := 0, false
	fixture := currentFixture()
	fixture.WorkingDirectory = "/code/side-project"
	a.StartCurrent(func(context.Context) currentactivity.Result { reads++; return fixture }, func() { sourceClosed = true })
	<-a.current.done
	a.ActivateCurrent()
	a.RefreshCurrent()
	if reads != 1 || len(a.projections) != 0 || a.current.workingDirectory != "" {
		t.Fatal("queued publication did not coalesce")
	}
	callback := <-callbacks
	callback()
	if len(a.projections) != 1 || a.current.loading || a.current.workingDirectory != fixture.WorkingDirectory {
		t.Fatal("initial result not published")
	}
	a.selected = &activitySelection{CurrentKey: activityRowKey(a.projections[0].Session.Ref, a.projections[0].Rows[0])}
	a.RefreshCurrent()
	if a.selected == nil || len(a.projections) != 1 || !a.current.loading || a.current.workingDirectory != fixture.WorkingDirectory || a.currentStatus() != ("Previous records"+a.separator()+"refreshing…") {
		t.Fatal("refresh lost previous records or freshness label")
	}
	<-a.current.done
	late := <-callbacks
	a.Close()
	if !sourceClosed || len(a.projections) != 0 || a.selected != nil || a.current.mailbox != nil || a.current.mailboxWorkingDirectory != "" || a.current.workingDirectory != "" {
		t.Fatal("close retained data or source")
	}
	late()
	if len(a.projections) != 0 || a.current.workingDirectory != "" {
		t.Fatal("late callback revived records")
	}
}

func TestCurrentFollowRespectsWorkNameAndManualRefresh(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	defer a.Close()
	now := time.Now()
	a.current.now = func() time.Time { return now }
	callbacks := make(chan func(), 1)
	a.Publish = func(fn func()) { callbacks <- fn }
	a.StartCurrent(func(context.Context) currentactivity.Result { return currentFixture() }, nil)
	<-a.current.done
	(<-callbacks)()
	now = now.Add(time.Minute)

	a.topicLoading = true
	a.FollowCurrent()
	if a.ActivateCurrent() || !a.topicLoading || a.current.loading {
		t.Fatal("automatic read interrupted generation")
	}
	a.topicLoading = false
	label := &topic.Result{Availability: topic.AvailabilityAvailable, Topic: "Example"}
	a.topicResult = label
	a.FollowCurrent()
	if a.ActivateCurrent() || a.topicResult != label || a.current.loading {
		t.Fatal("automatic read cleared a published work name")
	}
	a.RefreshCurrent()
	if a.topicResult != nil || !a.current.loading {
		t.Fatal("manual refresh did not clear the work name and read")
	}
	<-a.current.done
	(<-callbacks)()

	now = now.Add(time.Minute)
	a.FollowCurrent()
	if !a.current.loading || len(a.projections) != 1 {
		t.Fatal("scheduled refresh did not retain prior records while reading")
	}
	<-a.current.done
	(<-callbacks)()
}

func TestCurrentCloseCancelsAndDrainsWithoutPublication(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	entered, exited := make(chan struct{}), make(chan struct{})
	queued := make(chan func(), 1)
	a.Publish = func(fn func()) { queued <- fn }
	a.StartCurrent(func(ctx context.Context) currentactivity.Result {
		close(entered)
		<-ctx.Done()
		close(exited)
		result := currentFixture()
		result.WorkingDirectory = "/code/side-project"
		return result
	}, func() {
		select {
		case <-exited:
		default:
			t.Error("source closed before read drained")
		}
	})
	<-entered
	a.Close()
	<-exited
	callback := <-queued
	callback()
	if !a.closed || a.current.mailbox != nil || len(a.projections) != 0 || a.current.mailboxWorkingDirectory != "" || a.current.workingDirectory != "" {
		t.Fatal("cancelled read revived records")
	}
}

func TestCurrentPendingEmptyUnavailableAndFocusThrottle(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	if got := a.currentStatus(); got != "Waiting for the current caller context" {
		t.Fatal(got)
	}
	a.current.started, a.current.loading = true, true
	if got := a.currentStatus(); got != "Reading saved records…" {
		t.Fatal(got)
	}
	a.current.loading = false
	result := currentFixture()
	result.Batch.Events = nil
	projection, _ := currentActivityProjection(result)
	if got := a.summary(projection); got != ("No tool records in the bounded read" + a.separator() + "incomplete evidence") {
		t.Fatal(got)
	}
	a.projections = []activity.Projection{{Availability: activity.Unavailable}}
	for _, tc := range []struct{ reason, want string }{{"context_unavailable", "Current caller identity or store is unavailable"}, {"platform_unavailable", "This source is unavailable"}, {"unsafe_binding", "Source binding is unsafe or changed"}, {"source_unavailable", "Saved records unavailable"}} {
		a.current.reason = tc.reason
		if !strings.HasPrefix(a.currentStatus(), tc.want) {
			t.Fatal(tc, a.currentStatus())
		}
	}
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	a.current.now, a.current.attempted = func() time.Time { return now }, now
	a.current.read = func(context.Context) currentactivity.Result {
		t.Error("focus throttling started duplicate IO")
		return currentFixture()
	}
	a.Publish = func(func()) { t.Error("focus throttling queued duplicate publication") }
	a.ActivateCurrent()
}

func TestCurrentTimeLabelsUseOneClock(t *testing.T) {
	utc := time.Date(2026, 11, 17, 14, 14, 0, 0, time.UTC)
	localOffset := utc.In(time.FixedZone("JST", 9*60*60))
	for _, japanese := range []bool{false, true} {
		a := NewCurrentActivityPreview(japanese)
		for _, recorded := range []bool{false, true} {
			left := activity.Row{ObservedAt: utc}
			right := activity.Row{ObservedAt: localOffset}
			if recorded {
				left.OccurredAt, right.OccurredAt = &utc, &localOffset
			}
			if a.timeLabel(left) != a.timeLabel(right) {
				t.Fatalf("same instant used different display clocks: %q / %q", a.timeLabel(left), a.timeLabel(right))
			}
		}
	}
}

func TestSavedActivityTimeLabelShowsDateAcrossLocalMidnight(t *testing.T) {
	observed := time.Date(2026, 11, 17, 0, 5, 0, 0, time.Local)
	for _, tc := range []struct {
		name     string
		recorded time.Time
		want     string
	}{
		{"observation day", observed.Add(-time.Minute), "00:04"},
		{"previous day", observed.Add(-10 * time.Minute), "11/16 23:55"},
		{"previous year", time.Date(2025, 12, 31, 23, 55, 0, 0, time.Local), "2025-12-31 23:55"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recordedUTC := tc.recorded.UTC()
			row := activity.Row{OccurredAt: &recordedUTC, ObservedAt: observed.UTC()}
			codex := NewCurrentActivityPreview(true)
			claude := &ActivityPreview{scenario: "claude-saved"}
			if got := codex.timeLabel(row); got != "記録 "+tc.want {
				t.Errorf("Codex record time = %q", got)
			}
			if got := claude.timeLabel(row); got != "Recorded "+tc.want {
				t.Errorf("Claude record time = %q", got)
			}
		})
	}
}

func TestCurrentWorkingLocationIsSeparateFromRecordsAndModel(t *testing.T) {
	for _, tc := range []struct {
		name, directory, want string
		availability          activity.Availability
		invalidEvent          bool
	}{
		{"valid", "/code/side-project", "/code/side-project", activity.Partial, false},
		{"missing", "", "", activity.Partial, false},
		{"relative", "code/side-project", "", activity.Partial, false},
		{"unclean", "/code/../side-project", "", activity.Partial, false},
		{"control", "/code/side\nproject", "", activity.Partial, false},
		{"invalid Unicode", "/code/" + string([]byte{0xff}), "", activity.Partial, false},
		{"too long", "/" + strings.Repeat("a", 4096), "", activity.Partial, false},
		{"unavailable", "/code/side-project", "", activity.Unavailable, false},
		{"unknown availability", "/code/side-project", "", "unexpected", false},
		{"invalid event", "/code/side-project", "", activity.Partial, true},
	} {
		for _, japanese := range []bool{false, true} {
			language := "en"
			if japanese {
				language = "ja"
			}
			t.Run(tc.name+"/"+language, func(t *testing.T) {
				a := NewCurrentActivityPreview(japanese)
				callbacks := make(chan func(), 1)
				a.Publish = func(fn func()) { callbacks <- fn }
				result := currentFixture()
				result.WorkingDirectory, result.Batch.Availability = tc.directory, tc.availability
				if tc.invalidEvent {
					result.Batch.Events[0].Kind = activity.AgentReport
				}
				a.StartCurrent(func(context.Context) currentactivity.Result { return result }, nil)
				defer a.Close()
				<-a.current.done
				(<-callbacks)()
				if a.current.workingDirectory != tc.want {
					t.Fatalf("unapproved location retained: %q", a.current.workingDirectory)
				}
				projection := a.projections[0]
				encoded, _ := json.Marshal(projection)
				input, _ := json.Marshal(activityTopicInput(projection))
				if tc.directory != "" && (strings.Contains(string(encoded), tc.directory) || strings.Contains(string(input), tc.directory)) {
					t.Fatal("directory reached generic records or model descriptors")
				}
				tt := ui.NewTester(a.View, 450, 700)
				if tc.directory != "" && strings.Contains(strings.Join(tt.Texts(), " "), tc.directory) {
					t.Fatal("full directory appeared outside restricted detail")
				}
				if tc.want != "" {
					label := a.text("Working location: side-project", "作業場所: side-project")
					if _, ok := tt.AccessByRole(ui.RoleHeading, label); !ok || !tt.HasText("side-project") {
						t.Fatal("short location missing", tt.Texts())
					}
					a.selected = &activitySelection{CurrentKey: activityRowKey(projection.Session.Ref, projection.Rows[0])}
					tt = ui.NewTester(a.View, 450, 700)
					if !tt.HasText(a.text("Working directory: ", "作業ディレクトリ: ") + tc.want) {
						t.Fatal("restricted directory detail missing")
					}
				}
			})
		}
	}
}

func TestCurrentSelectionResolvesFreshFieldsAndRejectsExpiredKeys(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	result := currentFixture()
	projection, _ := currentActivityProjection(result)
	a.projections = []activity.Projection{projection}
	key := activityRowKey(projection.Session.Ref, projection.Rows[0])
	click := a.currentRowClick(key, key)
	click()
	tt := ui.NewTester(a.View, 450, 700)
	result.Batch.Events[0].Label = "edit"
	projection, _ = currentActivityProjection(result)
	a.projections = []activity.Projection{projection}
	tt.Frame()
	if !tt.HasText("Edit / Request record") {
		t.Fatal("open detail did not update before another click", tt.Texts())
	}
	click()
	tt.Frame()
	if !tt.HasText("Edit / Request record") || tt.HasText("Command / Request record") {
		t.Fatal("stable key retained old fields instead of current projection", tt.Texts())
	}
	a.projections = nil
	a.selected = nil
	click()
	if a.selected != nil {
		t.Fatal("expired key revived a record")
	}
}
