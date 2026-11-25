package claudeactivity

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/ownedfile"
)

var ErrParentChanged = errors.New("parent record changed since delegation verification")

// DirectChildSelection authorizes at most one child read from a verified parent.
type DirectChildSelection struct {
	selection   FileSelection
	parentPath  string
	parentStamp ownedfile.Stamp
	parent      activity.SessionRef
	observedAt  time.Time
	launches    []directLaunch
	attempted   atomic.Bool
}

type directLaunch struct {
	actor, launch string
	at            time.Time
}

// ParentPilotProof describes the delegation check for this parent read.
type ParentPilotProof struct {
	Children    *DirectChildSelection
	SizeLimited bool
}

// ReadSelectedParentPilot projects the existing recent parent display. A
// complete proof within the approved parent limit may authorize one child.
// publishRecent receives the stamp-checked display before a long proof.
func ReadSelectedParentPilot(ctx context.Context, selection FileSelection, observedAt time.Time, publishRecent func(activity.Batch) bool) (activity.Batch, ParentPilotProof, error) {
	var children *DirectChildSelection
	request := parentProofRequest{ctx: ctx, limits: approvedParentProofLimits(), publishRecent: publishRecent}
	batch, err := readSelectedFile(ctx, selection, observedAt, parentRecent, &children, &request)
	return batch, ParentPilotProof{Children: children, SizeLimited: request.sizeLimited}, err
}

func directChildren(selection FileSelection, parentPath string, stamp ownedfile.Stamp, parent inspectedTranscript) *DirectChildSelection {
	if parent.calls == nil {
		return nil
	}
	launches := make([]directLaunch, 0, len(parent.calls.childClaims))
	for actor, claim := range parent.calls.childClaims {
		launch := parent.launchRequest(*claim)
		if launch == "" {
			continue
		}
		at := parent.calls.byID[claim.toolID].response.event.OccurredAt
		if at != nil {
			launches = append(launches, directLaunch{actor: actor, launch: launch, at: *at})
		}
	}
	if len(launches) == 0 {
		return nil
	}
	slices.SortFunc(launches, func(a, b directLaunch) int {
		if order := a.at.Compare(b.at); order != 0 {
			return order
		}
		return strings.Compare(a.launch, b.launch)
	})
	return &DirectChildSelection{
		selection: selection, parentPath: parentPath, parentStamp: stamp,
		parent: parent.batch.Session.Ref, observedAt: parent.batch.ObservedAt, launches: launches,
	}
}

// LaunchTimes exposes only the recorded times for the selectable direct launches.
func (s *DirectChildSelection) LaunchTimes() []time.Time {
	if s == nil {
		return nil
	}
	times := make([]time.Time, len(s.launches))
	for i, launch := range s.launches {
		times[i] = launch.at
	}
	return times
}

// Read checks that the selected parent has not changed, then opens the exact
// selected child. A failed or canceled attempt cannot authorize another child.
func (s *DirectChildSelection) Read(ctx context.Context, index int) (activity.Batch, error) {
	return s.read(ctx, index, ownedfile.Open)
}

func (s *DirectChildSelection) read(ctx context.Context, index int, open transcriptOpener) (activity.Batch, error) {
	var unavailable activity.Batch
	if s == nil || index < 0 || index >= len(s.launches) || !s.attempted.CompareAndSwap(false, true) {
		return unavailable, nil
	}
	if ctx.Err() != nil {
		return unavailable, nil
	}
	parent, parentStamp, ok := open(s.parentPath, false)
	if !ok {
		return unavailable, nil
	}
	defer parent.Close()
	if ctx.Err() != nil {
		return unavailable, nil
	}
	if parentStamp != s.parentStamp {
		return unavailable, ErrParentChanged
	}
	chosen := s.launches[index]
	childPath := filepath.Join(filepath.Dir(s.parentPath), s.selection.SessionID, "subagents", "agent-"+chosen.actor+".jsonl")
	child, before, ok := open(childPath, false)
	if !ok {
		return unavailable, nil
	}
	defer child.Close()
	if before.Size > MaxBytes || ctx.Err() != nil {
		return unavailable, nil
	}
	checkParent := func() (bool, error) {
		state := checkTranscriptStamp(parent, s.parentPath, parentStamp, open)
		if state == transcriptChanged {
			return false, ErrParentChanged
		}
		return state == transcriptMatch, nil
	}
	if matched, err := checkParent(); !matched || ctx.Err() != nil {
		return unavailable, err
	}
	data, err := io.ReadAll(io.LimitReader(child, MaxBytes+1))
	if err != nil || int64(len(data)) != before.Size || ctx.Err() != nil {
		return unavailable, nil
	}
	projected, err := projectSelected(ctx, string(data), transcriptSelection{
		sessionID: s.selection.SessionID, cwd: s.selection.LaunchCWD, childID: chosen.actor,
		lineBytes: verifiedTranscriptLineBytes(data),
	}, s.observedAt)
	if err != nil || ctx.Err() != nil || checkTranscriptStamp(child, childPath, before, open) != transcriptMatch {
		return unavailable, err
	}
	if matched, err := checkParent(); !matched || ctx.Err() != nil {
		return unavailable, err
	}
	return projected.linkedChild(s.parent, chosen.launch), nil
}
