package activity

import (
	"errors"
	"reflect"
	"regexp"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidBatch = errors.New("activity batch is invalid")
	safeRef         = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
)

// Project consumes only this bounded batch. Selection requires the complete source identity.
func Project(selected SessionRef, batch Batch) (Projection, error) {
	if !validRef(selected) || selected != batch.Session.Ref || !validRef(batch.Session.Ref) ||
		batch.Session.Parent != nil && !validRef(*batch.Session.Parent) ||
		!safeRef.MatchString(batch.Session.Tool) || !safeText(batch.Session.Name, 96) ||
		batch.ObservedAt.IsZero() || len(batch.Events) > MaxEvents ||
		batch.Availability != Available && batch.Availability != Partial && batch.Availability != Unavailable ||
		batch.Availability == Unavailable && len(batch.Events) != 0 {
		return Projection{}, ErrInvalidBatch
	}
	projection := Projection{Session: batch.Session, Availability: batch.Availability, ObservedAt: batch.ObservedAt, Rows: []Row{}}
	if batch.Session.Parent != nil {
		parent := *batch.Session.Parent
		projection.Session.Parent = &parent
	}
	seen := make(map[string]Event, len(batch.Events))
	type actionKey struct{ actor, action string }
	paired := make(map[actionKey]int)
	delegated := make(map[string]bool)
	var rows []Row
	var epochs []int
	epoch, hasGap := 0, false
	for _, input := range batch.Events {
		if !validEvent(input) {
			return Projection{}, ErrInvalidBatch
		}
		if previous, ok := seen[input.ID]; ok {
			if !reflect.DeepEqual(previous, input) {
				return Projection{}, ErrInvalidBatch
			}
			continue
		}
		event := cloneEvent(input)
		seen[event.ID] = event
		previousID := projection.LatestEventID
		projection.LatestEventID = event.ID
		if event.Kind == Gap {
			hasGap = true
		}
		key := actionKey{event.ActorRef, event.ActionID}
		if event.Kind == Action && key.actor != "" && key.action != "" {
			if index, ok := paired[key]; ok {
				row := &rows[index]
				if row.Operation != event.Operation || row.TurnID != event.TurnID || row.Phase == Finished || event.Phase == Started {
					return Projection{}, ErrInvalidBatch
				}
				row.Events = append(row.Events, event)
				row.Phase, row.Result, row.Label = event.Phase, event.Result, event.Label
				row.ObservedAt, row.OccurredAt = event.ObservedAt, event.OccurredAt
				// A raw update is a boundary even when its row was inserted earlier.
				epoch++
				continue
			}
			paired[key] = len(rows)
		}
		row := Row{
			Kind: event.Kind, Operation: event.Operation, Phase: event.Phase, Result: event.Result,
			Label: event.Label, ActorRef: event.ActorRef, TurnID: event.TurnID, ActionID: event.ActionID,
			ObservedAt: event.ObservedAt, OccurredAt: event.OccurredAt, Count: 1, Events: []Event{event},
		}
		if event.Result != nil && event.Result.DelegationRequestID != "" {
			request, ok := seen[event.Result.DelegationRequestID]
			if !ok || request.Kind != ToolRequest || request.Label != event.Label || delegated[request.ID] {
				return Projection{}, ErrInvalidBatch
			}
			delegated[request.ID] = true
			if previousID == request.ID {
				row.Events = []Event{request, event}
				rows[len(rows)-1] = row
				epoch++
				continue
			}
		}
		if !groupable(row) {
			epoch++
		}
		rows = append(rows, row)
		epochs = append(epochs, epoch)
	}
	for index, row := range rows {
		if len(projection.Rows) > 0 {
			last := &projection.Rows[len(projection.Rows)-1]
			if index > 0 && epochs[index] == epochs[index-1] && groupable(*last) && groupable(row) && last.ActorRef == row.ActorRef && last.TurnID == row.TurnID {
				last.Count += row.Count
				last.Events = append(last.Events, row.Events...)
				// A group has no single action identity, label or result; member evidence stays in Events.
				last.ActionID, last.Label, last.Result = "", "", nil
				last.ObservedAt, last.OccurredAt = row.ObservedAt, row.OccurredAt
				continue
			}
		}
		projection.Rows = append(projection.Rows, row)
	}
	if batch.Availability == Partial && !hasGap {
		projection.Rows = append(projection.Rows, Row{Kind: Gap, Label: "partial_coverage", ObservedAt: batch.ObservedAt, Events: []Event{}})
	}
	return projection, nil
}

func validRef(ref SessionRef) bool {
	return safeRef.MatchString(ref.Source) && safeRef.MatchString(ref.Kind) && safeRef.MatchString(ref.ID)
}

func safeText(text string, limit int) bool {
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return false
		}
	}
	return true
}

func validEvent(event Event) bool {
	if !safeRef.MatchString(event.ID) || event.ObservedAt.IsZero() || event.OccurredAt != nil && event.OccurredAt.IsZero() ||
		event.ActionID != "" && !safeRef.MatchString(event.ActionID) || event.ActorRef != "" && !safeRef.MatchString(event.ActorRef) ||
		event.TurnID != "" && !safeRef.MatchString(event.TurnID) || !safeText(event.Label, 256) {
		return false
	}
	if event.Kind != Action {
		if event.Kind == ToolRequest || event.Kind == ToolResponse {
			validResult := event.Result == nil || event.Kind == ToolResponse && event.Result.ExitCode == nil &&
				(event.Result.ToolError && event.Result.DelegationRequestID == "" ||
					!event.Result.ToolError && event.Label == "coordination" && safeRef.MatchString(event.Result.DelegationRequestID))
			return event.Operation == "" && event.Phase == "" && validResult && event.ActionID == "" &&
				event.ActorRef == "" && event.TurnID == "" && validToolCategory(event.Label)
		}
		if event.Kind == SessionState {
			return event.Operation == "" && event.Phase == "" && event.Result == nil && event.ActionID == "" &&
				event.OccurredAt == nil && event.Label != ""
		}
		if event.Kind == AgentLifecycle {
			return event.Operation == "" && event.Phase == "" && event.Result == nil &&
				event.ActionID == "" && event.ActorRef == "" && event.TurnID == "" && ValidAgentLifecycle(event.Label)
		}
		return (event.Kind == AgentReport || event.Kind == InputRequest || event.Kind == Gap) &&
			event.Operation == "" && event.Phase == "" && event.Result == nil && event.ActionID == ""
	}
	if event.Operation != Read && event.Operation != Search && event.Operation != Edit && event.Operation != Command ||
		event.Phase != Started && event.Phase != Updated && event.Phase != Finished {
		return false
	}
	return event.Result == nil || event.Result.DelegationRequestID == "" &&
		event.Phase == Finished && (event.Result.ExitCode != nil || event.Result.ToolError)
}

// ValidAgentLifecycle reports whether a label is a supported lifecycle notice.
func ValidAgentLifecycle(label string) bool {
	switch label {
	case "started", "interacted", "interrupted", "completed":
		return true
	}
	return false
}

func validToolCategory(label string) bool {
	switch label {
	case "code_unclassified", "read", "search", "edit", "command", "coordination", "other":
		return true
	}
	return false
}

func groupable(row Row) bool {
	return row.Count == len(row.Events) && row.Kind == Action && (row.Operation == Read || row.Operation == Search) && row.ActorRef != "" && row.TurnID != "" &&
		row.Phase == Finished && (row.Result == nil || !row.Result.ToolError && (row.Result.ExitCode == nil || *row.Result.ExitCode == 0))
}

func cloneEvent(event Event) Event {
	if event.OccurredAt != nil {
		at := *event.OccurredAt
		event.OccurredAt = &at
	}
	if event.Result != nil {
		result := *event.Result
		if result.ExitCode != nil {
			code := *result.ExitCode
			result.ExitCode = &code
		}
		event.Result = &result
	}
	return event
}
