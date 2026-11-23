// Package activity projects one explicitly supplied session batch without IO or history.
package activity

import "time"

const MaxEvents = 500

type SessionRef struct {
	Source string
	Kind   string
	ID     string
}

type Session struct {
	Ref    SessionRef
	Tool   string
	Name   string
	Parent *SessionRef
}

type Availability string

const (
	Available   Availability = "available"
	Partial     Availability = "partial"
	Unavailable Availability = "unavailable"
)

type Batch struct {
	Session      Session
	Availability Availability
	ObservedAt   time.Time
	Events       []Event
}

type Kind string

const (
	Action         Kind = "action"
	AgentReport    Kind = "agent_report"
	InputRequest   Kind = "input_request"
	SessionState   Kind = "session_state"
	Gap            Kind = "gap"
	ToolRequest    Kind = "tool_request"
	ToolResponse   Kind = "tool_response"
	AgentLifecycle Kind = "agent_lifecycle"
)

type Operation string

const (
	Read    Operation = "read"
	Search  Operation = "search"
	Edit    Operation = "edit"
	Command Operation = "command"
)

type Phase string

const (
	Started  Phase = "started"
	Updated  Phase = "updated"
	Finished Phase = "finished"
)

type Result struct {
	ExitCode  *int
	ToolError bool
	// DelegationRequestID points to the projected request for a recorded launch.
	DelegationRequestID string
}

type Event struct {
	ID         string
	Kind       Kind
	ObservedAt time.Time
	OccurredAt *time.Time
	ActionID   string
	ActorRef   string
	TurnID     string
	Operation  Operation
	Phase      Phase
	Result     *Result
	Label      string
}

type Projection struct {
	// LatestEventID is the last unique source event, regardless of row position or clocks.
	LatestEventID string
	Session       Session
	Availability  Availability
	ObservedAt    time.Time
	Rows          []Row
}

// Row keeps source events for expansion. Count counts actions, never lifecycle polls.
// OccurredAt belongs to the latest source event and remains nil when it is unknown.
type Row struct {
	Kind       Kind
	Operation  Operation
	Phase      Phase
	Result     *Result
	Label      string
	ActorRef   string
	TurnID     string
	ActionID   string
	ObservedAt time.Time
	OccurredAt *time.Time
	Count      int
	Events     []Event
}
