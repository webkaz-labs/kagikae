package overview

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

const (
	activityTopicKey       = "activity-topic"
	activityTopicCancelKey = "activity-topic-cancel"
)

type pendingTopic struct {
	sync.Mutex
	result *topic.Result
}

func (a *ActivityPreview) ConfigureTopic(request func(context.Context, topic.Input) topic.Result) {
	a.invalidateTopic()
	a.topicRequest = request
}

// ConfigureFictionalLunaTopic sets the comparison provider for a fictional
// activity preview and resets the selected model.
func (a *ActivityPreview) ConfigureFictionalLunaTopic(request func(context.Context, []topic.Operation) topic.Result) {
	if a.current != nil || a.closed {
		return
	}
	a.invalidateTopic()
	a.lunaTopicRequest, a.topicUseLuna = request, false
}

func (a *ActivityPreview) topicModelChoices(c *ui.Context) {
	if a.lunaTopicRequest == nil {
		return
	}
	ui.Row(c).Gap(4).Role(ui.RoleGroup).Label(a.text("Task label model", "作業名の生成モデル")).Children(func() {
		for _, luna := range []bool{false, true} {
			key, label := "topic-model-local", a.text("On-device", "端末内")
			if luna {
				key, label = "topic-model-luna", "GPT-6 Luna"
			}
			button := ui.Button(c.Key(key), label).FontSize(c.Theme().Rem(.75)).
				Role(ui.RoleToggleButton).Checked(luna == a.topicUseLuna).FocusBind(&a.focusTarget, key).
				OnClick(func() {
					if a.lunaTopicRequest != nil && luna != a.topicUseLuna {
						a.invalidateTopic()
						a.topicUseLuna = luna
					}
				})
			if luna == a.topicUseLuna {
				button.Bold().Background(c.Theme().SurfaceHover)
			}
		}
	})
}

func (a *ActivityPreview) invalidateTopic() {
	a.topicGeneration++
	if a.topicCancel != nil {
		a.topicCancel()
		a.topicCancel = nil
	}
	if pending := a.topicPending; pending != nil {
		pending.Lock()
		pending.result = nil
		pending.Unlock()
		a.topicPending = nil
	}
	a.topicLoading = false
	a.topicResult = nil
	a.topicFingerprint = ""
}

func (a *ActivityPreview) Close() {
	a.closed = true
	a.invalidateTopic()
	a.closeCurrent()
	if a.topicDone != nil {
		<-a.topicDone
	}
}

func (a *ActivityPreview) selectActivitySession(ref activity.SessionRef) {
	if a.selectedSession == ref {
		return
	}
	a.invalidateTopic()
	a.selectedSession = ref
}

func (a *ActivityPreview) topicBusy() bool {
	if a.topicDone != nil {
		select {
		case <-a.topicDone:
		default:
			return true
		}
	}
	return a.topicLoading
}

// topicInput projects only operation descriptors. Results, timestamps, reports
// and all session/actor identifiers stay in the activity presentation.
func activityTopicInput(projection activity.Projection) topic.Input {
	type key struct{ actor, action string }
	indices := map[key]int{}
	descriptors := []topic.Event{}
	for _, row := range projection.Rows {
		if row.Kind != activity.Action {
			continue
		}
		for _, event := range row.Events {
			if event.Kind != activity.Action || event.ActionID == "" || event.ActorRef == "" {
				continue
			}
			k := key{event.ActorRef, event.ActionID}
			if event.Label == "" {
				continue
			}
			label := []rune(event.Label)
			if len(label) > topic.MaxLabelRunes {
				label = label[:topic.MaxLabelRunes]
			}
			descriptor := topic.Event{Kind: string(event.Operation), Label: string(label)}
			if index, ok := indices[k]; ok {
				descriptors[index] = descriptor
				continue
			}
			indices[k] = len(descriptors)
			descriptors = append(descriptors, descriptor)
		}
	}
	if len(descriptors) > topic.RecentEvents {
		descriptors = descriptors[len(descriptors)-topic.RecentEvents:]
	}
	for index := range descriptors {
		descriptors[index].ID = fmt.Sprintf("action-%d", index+1)
	}
	return topic.Input{SchemaVersion: topic.SchemaVersion, Events: descriptors}
}

func (a *ActivityPreview) topicDisabled() bool {
	missingBackend := !a.topicUseLuna && a.topicRequest == nil || a.topicUseLuna && a.lunaTopicRequest == nil
	return a.closed || a.topicBusy() || missingBackend || a.Publish == nil ||
		a.current != nil && (a.selected != nil || a.current.loading || !a.currentTopicHasSubject() ||
			a.current.canRefresh != nil && !a.current.canRefresh())
}

func (a *ActivityPreview) restoreTopicFocus() {
	if a.focusTarget != activityTopicCancelKey {
		return
	}
	a.focusTarget = activityTopicKey
	if a.current != nil && a.selected != nil {
		a.focusTarget = currentContextHelpKey
	}
}

func (a *ActivityPreview) topicGenerateAction(c *ui.Context, icon, label, description string) ui.Element {
	button := actionButton(c.Key(activityTopicKey), icon, label, true).
		FocusBind(&a.focusTarget, activityTopicKey).Description(description)
	if a.topicDisabled() {
		return button.AccessDisabled(true).TabStop(false).Opacity(.5)
	}
	return button.HandleInput(ignoreRepeatedActivation).OnClick(a.requestTopic)
}

func (a *ActivityPreview) topicCancelAction(c *ui.Context) {
	if !a.topicLoading {
		return
	}
	label := a.text("Cancel task label generation", "作業名の生成を中止")
	actionButton(c.Key(activityTopicCancelKey), "close", label, false).Tooltip(label).
		FocusBind(&a.focusTarget, activityTopicCancelKey).HandleInput(ignoreRepeatedActivation).OnClick(func() {
		if a.topicLoading {
			a.invalidateTopic()
			a.restoreTopicFocus()
		}
	})
}

func (a *ActivityPreview) currentTopicHasSubject() bool {
	return slices.ContainsFunc(a.current.topicInput.Events, func(event topic.Event) bool {
		return event.Label != event.Kind
	})
}

func (a *ActivityPreview) requestTopic() {
	if a.topicDisabled() {
		return
	}
	var input topic.Input
	if a.current != nil {
		input = a.current.topicInput
	} else {
		for _, projection := range a.projections {
			if projection.Session.Ref == a.selectedSession {
				input = activityTopicInput(projection)
				break
			}
		}
	}
	data, err := topic.Encode(input)
	if err != nil {
		a.topicResult = &topic.Result{Availability: topic.AvailabilityError, Reason: topic.ReasonInvalidInput}
		a.topicSession = a.selectedSession
		return
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(data))
	if a.topicResult != nil && a.topicResult.Availability == topic.AvailabilityAvailable && a.topicSession == a.selectedSession && a.topicFingerprint == fingerprint {
		return
	}
	a.invalidateTopic()
	a.topicFingerprint = fingerprint
	a.topicSession = a.selectedSession
	ctx, cancel := context.WithCancel(context.Background())
	a.topicCancel = cancel
	a.topicLoading = true
	if a.focusTarget == activityTopicKey {
		a.focusTarget = activityTopicCancelKey
	}
	generation, session := a.topicGeneration, a.selectedSession
	request, luna, useLuna, publish := a.topicRequest, a.lunaTopicRequest, a.topicUseLuna, a.Publish
	done := make(chan struct{})
	a.topicDone = done
	pending := new(pendingTopic)
	a.topicPending = pending
	go func() {
		var result topic.Result
		if useLuna {
			operations := make([]topic.Operation, len(input.Events))
			for i, event := range input.Events {
				operations[i] = topic.Operation{ID: event.ID, Kind: event.Kind}
			}
			result = luna(ctx, operations)
		} else {
			result = request(ctx, input)
		}
		pending.Lock()
		if ctx.Err() == nil {
			pending.result = new(topic.Result)
			*pending.result = result
		}
		pending.Unlock()
		input, result = topic.Input{}, topic.Result{}
		close(done)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.topicGeneration || session != a.selectedSession {
				return
			}
			pending.Lock()
			a.topicResult, pending.result = pending.result, nil
			pending.Unlock()
			a.topicPending = nil
			a.topicLoading = false
			a.topicCancel = nil
			a.restoreTopicFocus()
			cancel()
		})
	}()
}

func (a *ActivityPreview) topicStatus() string {
	if a.topicLoading {
		return a.text("Generating an AI task label", "AI 作業名を生成中")
	}
	if a.topicResult == nil {
		return ""
	}
	if a.topicResult.Availability == topic.AvailabilityAvailable {
		return a.text("AI task label: ", "AI 作業名: ") + a.topicResult.Topic
	}
	if a.topicResult.Reason == topic.ReasonSubjectUnknown {
		return a.topicSubjectUnknown()
	}
	if a.topicUseLuna && a.topicResult.Reason == topic.ReasonTimeout {
		return a.text("Luna didn’t respond in time", "Luna から時間内に応答がありませんでした")
	}
	if a.topicResult.Availability == topic.AvailabilityUnavailable {
		if a.current != nil {
			switch a.topicResult.Reason {
			case topic.ReasonModelUnavailable:
				return a.text("On-device model unavailable", "端末内のモデルを利用できません")
			case topic.ReasonHelperUnavailable:
				return a.currentHelperUnavailable()
			case topic.ReasonUnsupportedOS:
				return a.text("This OS does not support AI task labels", "この OS は AI 作業名の生成に未対応です")
			case topic.ReasonUnsupportedLocale:
				return a.text("Language unsupported by the on-device model", "端末内のモデルはこの言語に未対応です")
			}
		}
		return a.text("AI task label unavailable", "AI 作業名を利用できません")
	}
	return a.text("Cannot generate an AI task label", "AI 作業名を生成できません")
}

func (a *ActivityPreview) currentHelperUnavailable() string {
	return a.text("AI task label helper unavailable in this app", "このアプリでは AI 作業名の生成ヘルパーを利用できません")
}

func (a *ActivityPreview) topicSubjectUnknown() string {
	return a.text("The records do not identify the work subject", "記録から作業の対象を特定できません")
}
