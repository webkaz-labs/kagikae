// Package claudeactivity projects one explicitly selected Claude saved-event stream.
package claudeactivity

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	result, err := project(context.Background(), input, transcriptSelection{sessionID: sessionID, cwd: cwd}, observedAt)
	return result.batch, err
}

// ProjectSelected projects a complete supplied transcript only when its parent
// records establish the selected session UUID and the independently supplied
// launch directory. A conflicting identity or incomplete input leaves the
// selected history unavailable.
func ProjectSelected(input, sessionID, launchCWD string, observedAt time.Time) (activity.Batch, error) {
	result, err := projectSelected(context.Background(), input, transcriptSelection{sessionID: sessionID, cwd: launchCWD}, observedAt)
	return result.batch, err
}

type transcriptSelection struct {
	sessionID, cwd, childID string
	lineBytes               int
	requireBinding          bool
	collectChildClaims      bool
	childClaims             map[string]*directChildClaim
}

type inspectedTranscript struct {
	batch activity.Batch
	calls *callIndex
}

func projectSelected(ctx context.Context, input string, selection transcriptSelection, observedAt time.Time) (inspectedTranscript, error) {
	if selection.sessionID != strings.ToLower(selection.sessionID) || !validTranscriptDirectory(selection.cwd) {
		return inspectedTranscript{}, errSelection
	}
	if len(input) > MaxBytes || !strings.HasSuffix(input, "\n") || strings.Count(input, "\n") > MaxLines {
		input = ""
	}
	selection.requireBinding = true
	return project(ctx, strings.NewReader(input), selection, observedAt)
}

func validTranscriptDirectory(path string) bool {
	return len(path) <= 4096 && utf8.ValidString(path) && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		strings.IndexFunc(path, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		}) < 0
}

// IsSessionUUID reports whether id has the full Claude session UUID form.
func IsSessionUUID(id string) bool {
	return sessionUUID.MatchString(id)
}

func project(ctx context.Context, input io.Reader, selection transcriptSelection, observedAt time.Time) (inspectedTranscript, error) {
	if input == nil || !IsSessionUUID(selection.sessionID) || observedAt.IsZero() {
		return inspectedTranscript{}, errSelection
	}
	batch := activity.Batch{
		Session: activity.Session{
			Ref:  activity.SessionRef{Source: "claude_saved", Kind: "session", ID: strings.ToLower(selection.sessionID)},
			Tool: "claude",
			Name: "Claude Code saved activity",
		},
		Availability: activity.Unavailable,
		ObservedAt:   observedAt.UTC(),
		Events:       []activity.Event{},
	}
	unavailable := inspectedTranscript{batch: batch}
	lineBytes := max(MaxLineBytes, selection.lineBytes)
	reader := bufio.NewReaderSize(io.LimitReader(input, MaxBytes), lineBytes+1)
	calls := callIndex{byID: make(map[string]*toolCall), turns: make(map[turnKey]string), childClaims: selection.childClaims, collectChildClaims: selection.collectChildClaims}
	inLongLine := false
	verified, projected := false, false
	for line := 1; line <= MaxLines; {
		if err := ctx.Err(); err != nil {
			return unavailable, err
		}
		raw, err := reader.ReadSlice('\n')
		if err == io.EOF {
			break
		}
		if err == bufio.ErrBufferFull {
			if selection.requireBinding {
				return unavailable, nil
			}
			inLongLine = true
			continue
		}
		if err != nil {
			return inspectedTranscript{}, errRead
		}
		if !inLongLine {
			if selection.lineBytes > MaxLineBytes && !validProofRecord(raw) {
				return unavailable, nil
			}
			record, err := decodeRecord(raw)
			if err != nil && selection.requireBinding {
				return unavailable, nil
			}
			if err == nil {
				eligible, bound, conflict := selection.classify(record)
				if conflict {
					return unavailable, nil
				}
				verified = verified || bound
				if eligible && calls.consume(record, raw, selection.cwd, fmt.Sprintf("claude-%d", line), batch.ObservedAt, bound) {
					projected = true
				}
			}
		}
		inLongLine = false
		line++
	}
	if projected && (!selection.requireBinding || verified) {
		batch.Availability = activity.Partial
		batch.Events = calls.events()
		return inspectedTranscript{batch: batch, calls: &calls}, nil
	}
	return unavailable, nil
}

func validProofRecord(raw []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(raw, " \t\r\n"), []byte{'{'}) && jsontext.Value(raw).IsValid()
}

type callIndex struct {
	byID               map[string]*toolCall
	order              []*observation
	turns              map[turnKey]string
	shadows            map[string]struct{}
	childClaims        map[string]*directChildClaim
	collectChildClaims bool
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
	toolID      string
	result      resultKind
	bound       bool
}

func (c *callIndex) add(id string, isUse bool, obs observation) {
	call := c.byID[id]
	if call == nil {
		if len(c.order) >= activity.MaxEvents-1 {
			return
		}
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
	// Validate replays of retained observations even when the display is full.
	if len(c.order) >= activity.MaxEvents-1 {
		return
	}
	obs.call, obs.toolID, obs.position = call, id, len(c.order)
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
		if _, shadowed := c.shadows[obs.toolID]; shadowed || !obs.matchesRequest() {
			continue
		}
		start := call.use.event
		switch start.Kind {
		case activity.InputRequest:
			event.Kind, event.Label = activity.ToolResponse, "other"
		case activity.ToolRequest:
			event.Kind, event.Label = activity.ToolResponse, start.Label
			if c.recordedDelegation(obs) {
				event.Result = &activity.Result{DelegationRequestID: start.ID}
			}
		case activity.Action:
			event.Kind, event.Operation, event.Phase = activity.Action, start.Operation, activity.Finished
			event.ActionID, event.ActorRef, event.TurnID, event.Label = start.ActionID, start.ActorRef, start.TurnID, start.Label
			switch obs.result {
			case resultBackground, resultDelegationLaunched, resultUncertain:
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

func (obs *observation) matchesRequest() bool {
	start := obs.call.use
	return obs == obs.call.response && !obs.conflict && start != nil && !start.conflict && start.position < obs.position
}

func (c *callIndex) recordedDelegation(obs *observation) bool {
	_, shadowed := c.shadows[obs.toolID]
	return !shadowed && obs.result == resultDelegationLaunched && obs.call.use.event.Label == "coordination" &&
		obs.call.use.event.Kind == activity.ToolRequest
}
