package claudeactivity

import (
	"context"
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

type directChildClaim struct {
	toolID    string
	ambiguous bool
}

func (c *directChildClaim) add(toolID string) {
	if toolID == "" {
		c.ambiguous = true
		return
	}
	if c.toolID == "" {
		c.toolID = toolID
	}
	c.ambiguous = c.ambiguous || c.toolID != toolID
}

func (c *callIndex) childClaim(actor string) *directChildClaim {
	claim := c.childClaims[actor]
	if claim == nil && c.collectChildClaims && toolID.MatchString(actor) {
		if c.childClaims == nil {
			c.childClaims = make(map[string]*directChildClaim)
		}
		claim = new(directChildClaim)
		c.childClaims[actor] = claim
	}
	return claim
}

func (c directChildClaim) present() bool { return c.toolID != "" || c.ambiguous }

// ProjectDirectChild projects a pair of complete, caller-supplied fixture
// transcripts. It requires a unique parent-side launch for the selected child.
// A missing launch yields an empty batch. An established launch with
// unavailable child records yields an unavailable batch linked to the parent.
func ProjectDirectChild(parentInput, childInput, sessionID, launchCWD, childID string, observedAt time.Time) (activity.Batch, error) {
	if !toolID.MatchString(childID) {
		return activity.Batch{}, errSelection
	}
	var claim directChildClaim
	selection := transcriptSelection{
		sessionID: sessionID, cwd: launchCWD,
		childClaims: map[string]*directChildClaim{childID: &claim},
	}
	parent, err := projectSelected(context.Background(), parentInput, selection, observedAt)
	launch := parent.launchRequest(claim)
	if err != nil || launch == "" {
		return activity.Batch{}, err
	}
	selection.childID, selection.childClaims = childID, nil
	child, err := projectSelected(context.Background(), childInput, selection, observedAt)
	if err != nil {
		return activity.Batch{}, err
	}
	return child.linkedChild(parent.batch.Session.Ref, launch), nil
}

func (parent inspectedTranscript) launchRequest(claim directChildClaim) string {
	if parent.calls == nil || claim.ambiguous {
		return ""
	}
	call := parent.calls.byID[claim.toolID]
	if call == nil || call.response == nil || !call.response.matchesRequest() ||
		!parent.calls.recordedDelegation(call.response) || !call.response.bound || !call.use.bound {
		return ""
	}
	return call.use.event.ID
}

func (child inspectedTranscript) linkedChild(parentRef activity.SessionRef, launch string) activity.Batch {
	batch := child.batch
	batch.Session = activity.Session{
		Ref:    activity.SessionRef{Source: parentRef.Source, Kind: "agent", ID: parentRef.ID + "-" + launch},
		Tool:   "claude",
		Parent: &parentRef,
	}
	return batch
}

// ChildFixture supplies one selected actor and its complete transcript.
type ChildFixture struct {
	AgentID    string
	Transcript string
}

// ProjectNestedChild projects a selected branch, checking the root and supplied
// sibling transcripts for competing claims. A disputed grandchild link leaves
// the independently verified direct child available.
func ProjectNestedChild(rootInput string, direct, nested ChildFixture, sessionID, launchCWD string, observedAt time.Time, siblings ...ChildFixture) (activity.Batch, activity.Batch, error) {
	if !toolID.MatchString(direct.AgentID) || !toolID.MatchString(nested.AgentID) || direct.AgentID == nested.AgentID ||
		len(siblings) >= activity.MaxEvents {
		return activity.Batch{}, activity.Batch{}, errSelection
	}
	var toDirect, toGrandchild, competingRoot directChildClaim
	selection := transcriptSelection{
		sessionID: sessionID, cwd: launchCWD,
		childClaims: map[string]*directChildClaim{direct.AgentID: &toDirect, nested.AgentID: &competingRoot},
	}
	rootClaims := selection.childClaims
	for _, sibling := range siblings {
		if sibling.AgentID == nested.AgentID {
			// The root claim for this actor already participates in the check.
			continue
		}
		if !toolID.MatchString(sibling.AgentID) || rootClaims[sibling.AgentID] != nil {
			return activity.Batch{}, activity.Batch{}, errSelection
		}
		rootClaims[sibling.AgentID] = new(directChildClaim)
	}
	root, err := projectSelected(context.Background(), rootInput, selection, observedAt)
	launch := root.launchRequest(toDirect)
	if err != nil || launch == "" {
		return activity.Batch{}, activity.Batch{}, err
	}
	selection.childID = direct.AgentID
	selection.childClaims = map[string]*directChildClaim{nested.AgentID: &toGrandchild}
	middle, err := projectSelected(context.Background(), direct.Transcript, selection, observedAt)
	if err != nil {
		return activity.Batch{}, activity.Batch{}, err
	}
	directBatch := middle.linkedChild(root.batch.Session.Ref, launch)
	launch = middle.launchRequest(toGrandchild)
	if launch == "" || competingRoot.present() {
		return directBatch, activity.Batch{}, nil
	}
	for _, sibling := range siblings {
		rootClaim := *rootClaims[sibling.AgentID]
		if !rootClaim.present() {
			continue
		}
		if root.launchRequest(rootClaim) == "" {
			return directBatch, activity.Batch{}, nil
		}
		var competingSibling directChildClaim
		selection.childID = sibling.AgentID
		selection.childClaims = map[string]*directChildClaim{nested.AgentID: &competingSibling}
		other, err := projectSelected(context.Background(), sibling.Transcript, selection, observedAt)
		if err != nil {
			return directBatch, activity.Batch{}, err
		}
		if other.calls == nil || competingSibling.present() {
			return directBatch, activity.Batch{}, nil
		}
	}
	selection.childID, selection.childClaims = nested.AgentID, nil
	leaf, err := projectSelected(context.Background(), nested.Transcript, selection, observedAt)
	if err != nil {
		return directBatch, activity.Batch{}, err
	}
	return directBatch, leaf.linkedChild(directBatch.Session.Ref, launch), nil
}
