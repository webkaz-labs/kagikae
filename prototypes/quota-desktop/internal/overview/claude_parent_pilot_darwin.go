package overview

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
)

const ClaudeParentSourceStatusline = "statusline"

// ClaudeParentObservation is one caller-supplied observation with a launch scope.
type ClaudeParentObservation struct {
	claudeactivity.FileSelection
	Source          string    `json:"source"`
	Status          string    `json:"status"`
	ObservedAt      time.Time `json:"observed_at"`
	BindingMismatch bool      `json:"-"`
	ProjectLabel    string    `json:"-"`
}

// NewClaudeParentPilot presents one supplied observation in the management Tool view.
func NewClaudeParentPilot(japanese bool, obs ClaudeParentObservation, selection *claudeactivity.FileSelection) *App {
	a := New(japanese)
	if !a.setClaudeParentPilot(obs, selection) {
		return nil
	}
	a.setManagementTool("claude")
	a.setManagementSection(managementTool)
	a.managementOrigin = "sessions-open"
	a.managementFocusTarget = claudeParentRowKey
	return a
}

// ConfigureClaudeParentPilot binds one supplied observation to the Claude Tool view.
func (a *App) ConfigureClaudeParentPilot(obs ClaudeParentObservation, selection *claudeactivity.FileSelection) bool {
	focus := a.managementFocusTarget
	ok := a.setClaudeParentPilot(obs, selection)
	a.managementFocusTarget = focus
	return ok
}

func (a *App) setClaudeParentPilot(obs ClaudeParentObservation, selection *claudeactivity.FileSelection) bool {
	a.DismissClaudeParent()
	a.claudeParentRowOpen = false
	a.claudeParentBinding = nil
	if a.closed || obs.ObservedAt.IsZero() || !obs.FileSelection.ValidLaunch() {
		return false
	}
	if label := obs.ProjectLabel; label != "" && (!utf8.ValidString(label) || utf8.RuneCountInString(label) > 80 ||
		strings.TrimSpace(label) != label || strings.ContainsAny(label, "/\\") ||
		strings.ContainsFunc(label, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		})) {
		return false
	}
	if selection != nil && (!obs.FileSelection.Valid() || !selection.Valid()) {
		return false
	}
	var sourceLabel string
	switch obs.Source {
	case "herdr":
		if obs.Status != "busy" && obs.Status != "waiting" && obs.Status != "idle" {
			return false
		}
		sourceLabel = "claudeParentSource"
	case ClaudeParentSourceStatusline:
		if obs.Status != "unknown" || !obs.FileSelection.Valid() || selection == nil && !obs.BindingMismatch {
			return false
		}
		sourceLabel = "claudeParentStatuslineSource"
	default:
		return false
	}
	binding := &claudeParentBinding{
		row:         claudeSessionDisplayRow{Status: obs.Status, source: sourceLabel, observedAt: obs.ObservedAt},
		projectName: obs.ProjectLabel,
	}
	a.claudeParentBinding = binding
	a.managementFocusTarget = claudeParentRowKey
	switch {
	case obs.BindingMismatch || selection != nil && *selection != obs.FileSelection:
		binding.unavailableReason = "claudeParentBindingMismatch"
	case selection == nil:
		binding.unavailableReason = "claudeParentBindingMissing"
	default:
		binding.read = func(ctx context.Context, allowChild bool, publishRecent func([]claudeParentRecord) bool) claudeParentData {
			return readClaudeParent(ctx, obs, allowChild, publishRecent)
		}
	}
	return true
}

func readClaudeParent(ctx context.Context, obs ClaudeParentObservation, allowChild bool, publishRecent func([]claudeParentRecord) bool) claudeParentData {
	selection, at := obs.FileSelection, obs.ObservedAt
	var batch activity.Batch
	var proof claudeactivity.ParentPilotProof
	var err error
	var rows []claudeParentRecord
	switch {
	case obs.Source == ClaudeParentSourceStatusline:
		batch, err = claudeactivity.ReadSelectedStandaloneFile(ctx, selection, at)
	case allowChild && obs.Source == "herdr":
		batch, proof, err = claudeactivity.ReadSelectedParentPilot(ctx, selection, at, func(recent activity.Batch) bool {
			if !validClaudeParentBatch(recent, selection.SessionID) {
				return false
			}
			rows = reduceClaudeSavedRecords(recent)
			return publishRecent(rows)
		})
	default:
		batch, err = claudeactivity.ReadSelectedFileWithRecent(ctx, selection, at)
	}
	if err != nil || !validClaudeParentBatch(batch, selection.SessionID) {
		return claudeParentData{}
	}
	if rows == nil {
		rows = reduceClaudeSavedRecords(batch)
	}
	result := claudeParentData{rows: rows, childProofLimited: proof.SizeLimited}
	if links := proof.Children; links != nil {
		result.children = &claudeChildLinks{times: links.LaunchTimes(), read: func(ctx context.Context, index int) claudeChildData {
			child, err := links.Read(ctx, index)
			if err != nil || child.Availability != activity.Partial || child.Session.Parent == nil ||
				child.Session.Parent.Source != "claude_saved" || child.Session.Parent.ID != selection.SessionID {
				return claudeChildData{parentChanged: errors.Is(err, claudeactivity.ErrParentChanged)}
			}
			return claudeChildData{rows: reduceClaudeSavedRecords(child)}
		}}
	}
	return result
}

func validClaudeParentBatch(batch activity.Batch, sessionID string) bool {
	return batch.Session.Parent == nil && batch.Session.Tool == "claude" &&
		batch.Session.Ref == (activity.SessionRef{Source: "claude_saved", Kind: "session", ID: sessionID}) &&
		(batch.Availability == activity.Partial || batch.Availability == activity.Available) &&
		len(batch.Events) <= activity.MaxEvents
}

func reduceClaudeSavedRecords(batch activity.Batch) []claudeParentRecord {
	rows := make([]claudeParentRecord, 0, len(batch.Events))
	for i, event := range batch.Events {
		if event.OccurredAt == nil || event.OccurredAt.IsZero() {
			continue
		}
		if event.Kind != activity.Action && event.Label == "coordination" {
			row := claudeParentRecord{operation: claudeSavedDelegation, at: event.OccurredAt.UTC()}
			switch {
			case event.Kind == activity.ToolRequest:
				row.result = "claudeParentDelegationRequest"
			case event.Kind == activity.ToolResponse && event.Result != nil && event.Result.DelegationRequestID != "":
				row.result = "claudeParentDelegationLaunch"
				if i > 0 {
					request := batch.Events[i-1]
					if request.ID == event.Result.DelegationRequestID && request.Kind == activity.ToolRequest &&
						request.Label == event.Label && request.OccurredAt != nil && !request.OccurredAt.IsZero() {
						row.requestAt = request.OccurredAt.UTC()
						rows[len(rows)-1] = row
						continue
					}
				}
			default:
				continue
			}
			rows = append(rows, row)
			continue
		}
		if event.Kind != activity.Action {
			continue
		}
		switch event.Operation {
		case activity.Read, activity.Search, activity.Edit, activity.Command:
		default:
			continue
		}
		result := "claudeParentNoResult"
		switch {
		case event.Result != nil && event.Result.ToolError:
			result = "claudeParentError"
		case event.Phase == activity.Finished:
			result = "claudeParentResponse"
		}
		continues := false
		if i > 0 && result == "claudeParentResponse" && event.TurnID != "" &&
			(event.Operation == activity.Read || event.Operation == activity.Search) {
			previous := batch.Events[i-1]
			continues = previous.Kind == activity.Action && previous.Phase == activity.Finished &&
				previous.Operation == event.Operation && previous.ActorRef == event.ActorRef && previous.TurnID == event.TurnID &&
				(previous.Result == nil || !previous.Result.ToolError) &&
				previous.OccurredAt != nil && !previous.OccurredAt.IsZero() && !event.OccurredAt.Before(*previous.OccurredAt)
		}
		rows = append(rows, claudeParentRecord{operation: event.Operation, at: event.OccurredAt.UTC(), result: result, continues: continues})
	}
	return rows
}
