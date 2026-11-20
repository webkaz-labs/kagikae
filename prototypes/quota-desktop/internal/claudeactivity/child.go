package claudeactivity

import (
	"encoding/json/jsontext"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

func (s transcriptSelection) classify(r savedRecord) (eligible, bound, conflict bool) {
	if s.requireBinding && r.conflictsWith(s.sessionID, s.cwd) {
		return false, false, true
	}
	if s.childID == "" {
		eligible = r.isParentMessage() && strings.EqualFold(savedString(r.SessionID), s.sessionID) &&
			(len(r.SessionIDCopy) == 0 || strings.EqualFold(savedString(r.SessionIDCopy), s.sessionID))
		return eligible, s.requireBinding && r.verifies(s.sessionID, s.cwd), false
	}
	if len(r.AgentID) != 0 && savedString(r.AgentID) != s.childID {
		return false, false, true
	}
	if r.Type != "assistant" && r.Type != "user" {
		return false, false, false
	}
	// Only sidechain conversation records contribute child events. API trace
	// records can contain a second copy of the same tool result.
	bound = savedString(r.AgentID) == s.childID && savedString(r.SessionID) == s.sessionID &&
		savedString(r.CWD) == s.cwd && r.IsSidechain.Kind() == jsontext.KindTrue && r.Message.Role == r.Type
	return bound, bound, !bound
}

// ProjectDirectChild projects a pair of complete, caller-supplied fixture
// transcripts. It requires a unique parent-side launch for the selected child.
// A missing launch yields an empty batch. An established launch with
// unavailable child records yields an unavailable batch linked to the parent.
func ProjectDirectChild(parentInput, childInput, sessionID, launchCWD, childID string, observedAt time.Time) (activity.Batch, error) {
	if !toolID.MatchString(childID) {
		return activity.Batch{}, errSelection
	}
	selection := transcriptSelection{sessionID: sessionID, cwd: launchCWD}
	parent, err := projectSelected(parentInput, selection, observedAt)
	if err != nil || parent.calls == nil || len(parent.calls.order) == activity.MaxEvents-1 {
		return activity.Batch{}, err
	}
	var launch string
	for _, obs := range parent.calls.order {
		if obs.delegatedAgent != childID || !obs.matchesRequest() || !parent.calls.recordedDelegation(obs) {
			continue
		}
		if launch != "" || !obs.bound || !obs.call.use.bound {
			return activity.Batch{}, nil
		}
		launch = obs.call.use.event.ID
	}
	if launch == "" {
		return activity.Batch{}, nil
	}

	selection.childID = childID
	child, err := projectSelected(childInput, selection, observedAt)
	if err != nil {
		return activity.Batch{}, err
	}
	parentRef := parent.batch.Session.Ref
	child.batch.Session = activity.Session{
		Ref:    activity.SessionRef{Source: parentRef.Source, Kind: "agent", ID: parentRef.ID + "-" + launch},
		Tool:   "claude",
		Parent: &parentRef,
	}
	return child.batch, nil
}
