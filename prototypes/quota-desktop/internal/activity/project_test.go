package activity

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

var fixtureTime = time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)

func TestNeutralToolRecordsCannotClaimActionSemantics(t *testing.T) {
	for _, kind := range []Kind{ToolRequest, ToolResponse} {
		t.Run(string(kind), func(t *testing.T) {
			event := Event{ID: "record", Kind: kind, Label: "command", ObservedAt: fixtureTime}
			p := projectFixture(t, fixtureBatch(event))
			if len(p.Rows) != 1 || p.Rows[0].Kind != kind || p.Rows[0].Phase != "" || p.Rows[0].Result != nil {
				t.Fatalf("neutral semantics changed: %#v", p)
			}
			failed := event
			failed.Result = &Result{ToolError: true}
			_, err := Project(fixtureBatch().Session.Ref, fixtureBatch(failed))
			if (err == nil) != (kind == ToolResponse) {
				t.Fatalf("unexpected tool error acceptance: %v", err)
			}
			launch := event
			launch.Label, launch.Result = "coordination", &Result{DelegationRequestID: "delegation"}
			request := Event{ID: "delegation", Kind: ToolRequest, Label: "coordination", ObservedAt: fixtureTime}
			_, err = Project(fixtureBatch().Session.Ref, fixtureBatch(request, launch))
			if (err == nil) != (kind == ToolResponse) {
				t.Fatalf("unexpected delegation launch acceptance: %v", err)
			}
			for _, change := range []func(*Event){
				func(e *Event) { e.Operation = Command }, func(e *Event) { e.Phase = Finished },
				func(e *Event) { zero := 0; e.Result = &Result{ExitCode: &zero} },
				func(e *Event) { e.ActorRef = "main" }, func(e *Event) { e.TurnID = "main" },
				func(e *Event) { e.ActionID = "main" }, func(e *Event) { e.Label = "raw tool name" },
				func(e *Event) { e.Result = &Result{DelegationRequestID: request.ID} },
				func(e *Event) {
					e.Label, e.Result = "coordination", &Result{DelegationRequestID: request.ID, ToolError: true}
				},
				func(e *Event) {
					zero := 0
					e.Label, e.Result = "coordination", &Result{DelegationRequestID: request.ID, ExitCode: &zero}
				},
			} {
				invalid := event
				change(&invalid)
				if _, err := Project(fixtureBatch().Session.Ref, fixtureBatch(invalid)); !errors.Is(err, ErrInvalidBatch) {
					t.Fatal("tool record accepted action or raw fields")
				}
			}
		})
	}
}

func TestDelegationLaunchCombinesOnlyItsAdjacentRequest(t *testing.T) {
	request := Event{ID: "delegation", Kind: ToolRequest, Label: "coordination", ObservedAt: fixtureTime}
	other := request
	other.ID = "unrelated-request"
	launch := Event{
		ID: "launch", Kind: ToolResponse, Label: "coordination", ObservedAt: fixtureTime.Add(time.Minute),
		Result: &Result{DelegationRequestID: request.ID},
	}
	combined := projectFixture(t, fixtureBatch(request, launch))
	if len(combined.Rows) != 1 || len(combined.Rows[0].Events) != 2 ||
		combined.Rows[0].Events[0].ID != request.ID || !combined.Rows[0].ObservedAt.Equal(launch.ObservedAt) ||
		combined.LatestEventID != launch.ID {
		t.Fatal("adjacent pair lost source evidence or launch time")
	}
	separate := projectFixture(t, fixtureBatch(request, other, launch))
	if len(separate.Rows) != 3 || len(separate.Rows[2].Events) != 1 || separate.Rows[1].Events[0].ID != other.ID {
		t.Fatal("an intervening request was absorbed into another launch")
	}
	for _, events := range [][]Event{{other, launch}, {launch, request}, {request, launch, {
		ID: "other-launch", Kind: launch.Kind, Label: launch.Label, ObservedAt: launch.ObservedAt, Result: launch.Result,
	}}} {
		batch := fixtureBatch(events...)
		if _, err := Project(batch.Session.Ref, batch); !errors.Is(err, ErrInvalidBatch) {
			t.Fatal("missing, late or already-used request was accepted")
		}
	}
}

func fixtureBatch(events ...Event) Batch {
	return Batch{Session: Session{Ref: SessionRef{Source: "fictional", Kind: "thread_id", ID: "main"}, Tool: "codex", Name: "main"}, Availability: Available, ObservedAt: fixtureTime, Events: events}
}

func fixtureEvent(id string, operation Operation) Event {
	return Event{ID: id, Kind: Action, ObservedAt: fixtureTime, ActionID: id, ActorRef: "main", TurnID: "turn-1", Operation: operation, Phase: Finished, Label: "input validation"}
}

func projectFixture(t *testing.T, batch Batch) Projection {
	t.Helper()
	projection, err := Project(batch.Session.Ref, batch)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	return projection
}

func TestGroupingPreservesDistinctEventsAndReplay(t *testing.T) {
	read, search, third := fixtureEvent("read-1", Read), fixtureEvent("search-1", Search), fixtureEvent("read-2", Read)
	batch := fixtureBatch(read, search, read, third)
	projection := projectFixture(t, batch)
	if len(projection.Rows) != 1 || projection.Rows[0].Count != 3 || !reflect.DeepEqual(projection.Rows[0].Events, []Event{read, search, third}) {
		t.Fatalf("distinct actions or replay count lost: %#v", projection.Rows)
	}
	if again := projectFixture(t, batch); !reflect.DeepEqual(projection, again) {
		t.Fatal("same bounded input produced a different projection")
	}
	conflict := read
	conflict.Label = "different"
	if _, err := Project(batch.Session.Ref, fixtureBatch(read, conflict)); !errors.Is(err, ErrInvalidBatch) {
		t.Fatalf("conflicting event ID accepted: %v", err)
	}
}

func TestGroupedResultsStayWithTheirSourceActions(t *testing.T) {
	zero := 0
	for _, test := range []struct {
		name    string
		results []*Result
	}{
		{"exit0 then unknown", []*Result{{ExitCode: &zero}, nil}},
		{"unknown then exit0", []*Result{nil, {ExitCode: &zero}}},
		{"both exit0", []*Result{{ExitCode: &zero}, {ExitCode: &zero}}},
		{"unknown among three", []*Result{{ExitCode: &zero}, nil, {ExitCode: &zero}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var events []Event
			for i, result := range test.results {
				event := fixtureEvent(fmt.Sprintf("read-%d", i), Read)
				event.Result = result
				event.ObservedAt = fixtureTime.Add(time.Duration(i) * time.Minute)
				events = append(events, event)
			}
			p := projectFixture(t, fixtureBatch(events...))
			if len(p.Rows) != 1 || p.Rows[0].Count != len(events) {
				t.Fatalf("read actions did not group: %#v", p.Rows)
			}
			row := p.Rows[0]
			latest := events[len(events)-1]
			if row.Result != nil {
				t.Fatalf("group attributed one action result to other actions: %#v", row.Result)
			}
			if !reflect.DeepEqual(row.Events, events) {
				t.Fatalf("source action evidence changed: %#v", row.Events)
			}
			if p.LatestEventID != latest.ID || !row.ObservedAt.Equal(latest.ObservedAt) {
				t.Fatalf("latest identity/time changed: %#v", p)
			}
		})
	}
}

func TestGroupingBoundaries(t *testing.T) {
	failure := fixtureEvent("failed-command", Command)
	code := 1
	failure.Result = &Result{ExitCode: &code}
	for _, test := range []struct {
		name   string
		middle Event
	}{
		{"failed command", failure},
		{"failed read", func() Event { e := failure; e.Operation = Read; return e }()},
		{"edit", fixtureEvent("edit", Edit)},
		{"input request", Event{ID: "input", Kind: InputRequest, ObservedAt: fixtureTime, Label: "approval requested"}},
		{"gap", Event{ID: "gap", Kind: Gap, ObservedAt: fixtureTime, Label: "partial_coverage"}},
		{"neutral request", Event{ID: "request", Kind: ToolRequest, ObservedAt: fixtureTime, Label: "read"}},
		{"neutral response", Event{ID: "response", Kind: ToolResponse, ObservedAt: fixtureTime, Label: "read"}},
		{"agent boundary", func() Event { e := fixtureEvent("side", Read); e.ActorRef = "side"; return e }()},
		{"turn boundary", func() Event { e := fixtureEvent("turn", Read); e.TurnID = "turn-2"; return e }()},
		{"unknown actor", func() Event { e := fixtureEvent("unknown", Read); e.ActorRef = ""; return e }()},
		{"unknown turn", func() Event { e := fixtureEvent("unknown", Read); e.TurnID = ""; return e }()},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := projectFixture(t, fixtureBatch(fixtureEvent("before", Read), test.middle, fixtureEvent("after", Read)))
			if len(p.Rows) != 3 || p.Rows[1].Events[0].ID != test.middle.ID {
				t.Fatalf("boundary hidden: %#v", p.Rows)
			}
		})
	}
}

func TestCommandLifecycleAndPollBarrier(t *testing.T) {
	start := fixtureEvent("start", Command)
	start.ActionID, start.Phase = "command-1", Started
	events := []Event{start, fixtureEvent("read-1", Read)}
	for i := 0; i < 10; i++ {
		poll := start
		poll.ID, poll.Phase = fmt.Sprintf("poll-%d", i), Updated
		events = append(events, poll)
	}
	events = append(events, fixtureEvent("read-2", Search))
	p := projectFixture(t, fixtureBatch(events...))
	if len(p.Rows) != 3 || p.Rows[0].Count != 1 || len(p.Rows[0].Events) != 11 || p.Rows[0].Phase != Updated || p.Rows[0].Result != nil {
		t.Fatalf("poll became command/result or grouping crossed raw update: %#v", p.Rows)
	}
	finish := start
	code := 0
	finish.ID, finish.Phase, finish.Result = "finish", Finished, &Result{ExitCode: &code}
	p = projectFixture(t, fixtureBatch(append(events, finish)...))
	if len(p.Rows) != 3 || p.Rows[0].Count != 1 || p.Rows[0].Phase != Finished || p.Rows[0].Result == nil || *p.Rows[0].Result.ExitCode != 0 {
		t.Fatalf("terminal command evidence lost: %#v", p.Rows)
	}
	for _, row := range p.Rows {
		if row.Kind != Action {
			t.Fatalf("command invented a task result: %#v", row)
		}
	}
	poll := start
	poll.ID, poll.Phase, poll.Result = "false-terminal", Updated, &Result{ExitCode: &code}
	if _, err := Project(fixtureBatch().Session.Ref, fixtureBatch(start, poll)); !errors.Is(err, ErrInvalidBatch) {
		t.Fatalf("poll helper exit became terminal evidence: %v", err)
	}
}

func TestPairingRequiresSuppliedActorAndExactSession(t *testing.T) {
	start := fixtureEvent("start", Command)
	start.Phase, start.ActionID = Started, "shared"
	finish := start
	finish.ID, finish.Phase, finish.ActorRef = "finish", Finished, "side"
	unknown := start
	unknown.ID, unknown.ActorRef = "unknown", ""
	unlinked := start
	unlinked.ID, unlinked.ActionID = "unlinked", ""
	batch := fixtureBatch(start, finish, unknown, unlinked)
	if p := projectFixture(t, batch); len(p.Rows) != 4 {
		t.Fatalf("unproven identities paired: %#v", p.Rows)
	}
	for _, selected := range []SessionRef{
		{Source: "other", Kind: "thread_id", ID: "main"},
		{Source: "fictional", Kind: "session_tree_id", ID: "main"},
		{Source: "fictional", Kind: "thread_id", ID: "side"},
	} {
		if _, err := Project(selected, batch); !errors.Is(err, ErrInvalidBatch) {
			t.Fatalf("mismatched exact session accepted: %#v, %v", selected, err)
		}
	}
}

func TestAvailabilityIsIndependentOfSilenceAndReports(t *testing.T) {
	empty := projectFixture(t, fixtureBatch())
	if empty.Availability != Available || empty.Rows == nil || len(empty.Rows) != 0 {
		t.Fatalf("empty available lost: %#v", empty)
	}
	batch := fixtureBatch()
	batch.Availability = Unavailable
	if p := projectFixture(t, batch); p.Availability != Unavailable || len(p.Rows) != 0 {
		t.Fatalf("unavailable lost: %#v", p)
	}
	batch.Availability = Partial
	if p := projectFixture(t, batch); p.Availability != Partial || len(p.Rows) != 1 || p.Rows[0].Kind != Gap {
		t.Fatalf("partial silence hidden: %#v", p)
	}
	batch.Events = []Event{{ID: "gap", Kind: Gap, ObservedAt: fixtureTime, Label: "partial_coverage"}}
	if p := projectFixture(t, batch); len(p.Rows) != 1 {
		t.Fatalf("explicit gap duplicated: %#v", p)
	}
	batch = fixtureBatch(Event{ID: "done", Kind: AgentReport, ObservedAt: fixtureTime, Label: "done"})
	if p := projectFixture(t, batch); len(p.Rows) != 1 || p.Rows[0].Kind != AgentReport || p.Rows[0].Phase != "" || p.Rows[0].Result != nil {
		t.Fatalf("agent report became execution state: %#v", p)
	}
}

func TestSourceOrderAndOriginalTimeRemainDistinct(t *testing.T) {
	old := fixtureTime.Add(-24 * time.Hour)
	first, second, third := fixtureEvent("first", Edit), fixtureEvent("second", Command), fixtureEvent("third", Edit)
	first.OccurredAt = &old
	second.ObservedAt = fixtureTime.Add(-time.Hour)
	batch := fixtureBatch(first, second, third)
	p := projectFixture(t, batch)
	if len(p.Rows) != 3 || p.Rows[0].Events[0].ID != "first" || p.Rows[1].Events[0].ID != "second" || p.Rows[2].Events[0].ID != "third" || !p.Rows[0].OccurredAt.Equal(old) || p.Rows[1].OccurredAt != nil || !p.Rows[1].ObservedAt.Equal(second.ObservedAt) {
		t.Fatalf("source order/timing changed: %#v", p)
	}
	old = fixtureTime
	if !p.Rows[0].OccurredAt.Equal(fixtureTime.Add(-24 * time.Hour)) {
		t.Fatal("projection aliases input timestamp")
	}
}

func TestRejectsBoundedMalformedInputWithoutRawDiagnostics(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Batch)
	}{
		{"over bound", func(b *Batch) { b.Events = make([]Event, MaxEvents+1) }},
		{"missing observation", func(b *Batch) { b.ObservedAt = time.Time{} }},
		{"unavailable events", func(b *Batch) { b.Availability = Unavailable }},
		{"invalid kind", func(b *Batch) { b.Events[0].Kind = "task_done" }},
		{"invalid operation", func(b *Batch) { b.Events[0].Operation = "test_pass" }},
		{"control label", func(b *Batch) { b.Events[0].Label = "private\ninput" }},
		{"invalid identity", func(b *Batch) { b.Events[0].ID = "../private" }},
		{"empty result", func(b *Batch) { b.Events[0].Result = &Result{} }},
		{"report with execution", func(b *Batch) { b.Events[0].Kind = AgentReport }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			batch := fixtureBatch(fixtureEvent("event", Read))
			test.change(&batch)
			p, err := Project(batch.Session.Ref, batch)
			if err != ErrInvalidBatch || err.Error() != "activity batch is invalid" || len(p.Rows) != 0 {
				t.Fatalf("malformed batch not safely rejected: %#v %v", p, err)
			}
		})
	}
	batch := fixtureBatch()
	for i := 0; i < MaxEvents; i++ {
		batch.Events = append(batch.Events, fixtureEvent(fmt.Sprintf("event-%d", i), Edit))
	}
	if p := projectFixture(t, batch); len(p.Rows) != MaxEvents {
		t.Fatalf("at-bound input lost: %d", len(p.Rows))
	}
}

func TestProjectionTextRejectsInvisibleFormatAndSeparators(t *testing.T) {
	for _, text := range []string{"input\u202evalidation", "input\u200dvalidation", "input\u2028validation", "input\u2029validation"} {
		for _, field := range []string{"label", "session name"} {
			t.Run(fmt.Sprintf("%s/%U", field, []rune(text)[5]), func(t *testing.T) {
				batch := fixtureBatch(fixtureEvent("read", Read))
				if field == "label" {
					batch.Events[0].Label = text
				} else {
					batch.Session.Name = text
				}
				if _, err := Project(batch.Session.Ref, batch); err != ErrInvalidBatch {
					t.Fatalf("invisible text accepted: %v", err)
				}
			})
		}
	}
	batch := fixtureBatch(fixtureEvent("read", Read))
	batch.Session.Name, batch.Events[0].Label = "main の作業", "入力検証の境界条件"
	p := projectFixture(t, batch)
	if p.Session.Name != batch.Session.Name || p.Rows[0].Label != batch.Events[0].Label {
		t.Fatalf("ordinary Japanese changed: %#v", p)
	}
}

func TestLatestUniqueEventIgnoresRowPositionClockAndReplay(t *testing.T) {
	start := fixtureEvent("start", Command)
	start.ActionID, start.Phase = "command-1", Started
	read := fixtureEvent("read", Read)
	finish := start
	finish.ID, finish.Phase = "finish", Finished
	finish.ObservedAt = fixtureTime.Add(-time.Hour)
	batch := fixtureBatch(start, read, finish, read, start)
	p := projectFixture(t, batch)
	if p.LatestEventID != "finish" || len(p.Rows) != 2 || p.Rows[0].Events[1].ID != "finish" || p.Rows[1].Events[0].ID != "read" {
		t.Fatalf("latest event confused with row order, observation clock or replay: %#v", p)
	}
	for _, availability := range []Availability{Available, Partial, Unavailable} {
		batch := fixtureBatch()
		batch.Availability = availability
		if p := projectFixture(t, batch); p.LatestEventID != "" {
			t.Fatalf("empty batch invented latest event: %#v", p)
		}
	}
}
