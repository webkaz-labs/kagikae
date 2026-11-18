// Package claudeactivity projects one explicitly selected Claude saved-event stream.
package claudeactivity

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const (
	MaxBytes     = 2 << 20
	MaxLineBytes = 64 << 10
	MaxLines     = 2000
)

var (
	errSelection = errors.New("invalid Claude saved-event selection")
	errRead      = errors.New("unable to read Claude saved events")
	sessionUUID  = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	toolID       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// Project consumes at most MaxBytes from the supplied stream. Only complete
// newline-terminated records count. The optional cwd is a caller-supplied
// lexical base for explicit absolute tool targets. The projection never opens paths.
func Project(input io.Reader, sessionID, cwd string, observedAt time.Time) (activity.Batch, error) {
	if input == nil || !sessionUUID.MatchString(sessionID) || observedAt.IsZero() {
		return activity.Batch{}, errSelection
	}
	batch := activity.Batch{
		Session: activity.Session{
			Ref:  activity.SessionRef{Source: "claude_saved", Kind: "session", ID: strings.ToLower(sessionID)},
			Tool: "claude",
			Name: "Claude Code saved activity",
		},
		Availability: activity.Unavailable,
		ObservedAt:   observedAt.UTC(),
		Events:       []activity.Event{},
	}
	reader := bufio.NewReaderSize(io.LimitReader(input, MaxBytes), MaxLineBytes+1)
	calls := callIndex{byID: make(map[string]*toolCall), turns: make(map[turnKey]string)}
	inLongLine := false
	for line := 1; line <= MaxLines && len(calls.order) < activity.MaxEvents-1; {
		raw, err := reader.ReadSlice('\n')
		if err == io.EOF {
			break
		}
		if err == bufio.ErrBufferFull {
			inLongLine = true
			continue
		}
		if err != nil {
			return activity.Batch{}, errRead
		}
		if !inLongLine && calls.consume(raw, batch.Session.Ref.ID, cwd, line, batch.ObservedAt) {
			batch.Availability = activity.Partial
		}
		inLongLine = false
		line++
	}
	if batch.Availability == activity.Partial {
		batch.Events = calls.events()
	}
	return batch, nil
}

type callIndex struct {
	byID  map[string]*toolCall
	order []*observation
	turns map[turnKey]string
}

type turnKey struct {
	id        string
	isRequest bool
}

func (c *callIndex) turnID(requestID, messageID string) string {
	var key turnKey
	switch {
	case toolID.MatchString(requestID):
		key = turnKey{id: requestID, isRequest: true}
	case toolID.MatchString(messageID):
		key = turnKey{id: messageID}
	default:
		return ""
	}
	if id := c.turns[key]; id != "" {
		return id
	}
	id := fmt.Sprintf("claude-turn-%d", len(c.turns)+1)
	c.turns[key] = id
	return id
}

type toolCall struct {
	use      *observation
	response *observation
}

type observation struct {
	fingerprint [sha256.Size]byte
	block       int
	position    int
	conflict    bool
	event       activity.Event
	call        *toolCall
	result      resultKind
}

func (c *callIndex) add(id string, isUse bool, obs observation) {
	call := c.byID[id]
	if call == nil {
		call = &toolCall{}
		c.byID[id] = call
	}
	entry := &call.response
	if isUse {
		entry = &call.use
	}
	if previous := *entry; previous != nil {
		// A replay of the same record and block is harmless. A different
		// occurrence with the same tool ID leaves the pairing ambiguous.
		previous.conflict = previous.conflict || previous.fingerprint != obs.fingerprint || previous.block != obs.block
		return
	}
	obs.call, obs.position = call, len(c.order)
	*entry = &obs
	c.order = append(c.order, &obs)
}

func (c *callIndex) events() []activity.Event {
	events := make([]activity.Event, 0, len(c.order)+1)
	for _, obs := range c.order {
		call := obs.call
		event := obs.event
		if obs == call.use {
			events = append(events, event)
			continue
		}
		if obs.conflict || call.use == nil || call.use.conflict || call.use.position >= obs.position {
			continue
		}
		start := call.use.event
		switch start.Kind {
		case activity.InputRequest:
			event.Kind, event.Label = activity.ToolResponse, "other"
		case activity.ToolRequest:
			event.Kind, event.Label = activity.ToolResponse, start.Label
		case activity.Action:
			event.Kind, event.Operation, event.Phase = activity.Action, start.Operation, activity.Finished
			event.ActionID, event.ActorRef, event.TurnID, event.Label = start.ActionID, start.ActorRef, start.TurnID, start.Label
			switch obs.result {
			case resultBackground, resultUncertain:
				event.Phase = activity.Updated
			case resultRecorded:
				if call.use.result == resultUncertain {
					event.Phase = activity.Updated
				}
			}
		}
		if obs.result == resultError {
			event.Result = &activity.Result{ToolError: true}
		}
		events = append(events, event)
	}
	return events
}

func eventRef(line, block int) string {
	return fmt.Sprintf("claude-%d-%d", line, block)
}
