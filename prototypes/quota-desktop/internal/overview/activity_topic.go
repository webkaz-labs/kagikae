package overview

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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

// ConfigureCurrentLunaTopic sets the optional operation-summary provider for a standalone current records window.
func (a *ActivityPreview) ConfigureCurrentLunaTopic(request func(context.Context, []topic.Operation) topic.Result) {
	if !a.allowsCurrentLunaTopic() || a.closed {
		return
	}
	a.invalidateTopic()
	a.lunaTopicRequest, a.topicUseLuna = request, false
	a.restoreTopicFocus()
	if request == nil && (a.focusTarget == "topic-model-local" || a.focusTarget == "topic-model-luna") {
		a.focusTarget = currentContextHelpKey
	}
}

func (a *ActivityPreview) allowsCurrentLunaTopic() bool {
	return a.AcceptsCurrentWorkName() && a.returnToSession == nil && a.ReturnOverview == nil
}

func (a *ActivityPreview) currentLunaDisclosure() string {
	return a.text("Send recent operation types and generated ordinals to GPT-6 Luna in the cloud via Codex.",
		"最近の操作の種類と生成した連番を Codex 経由でクラウドの GPT-6 Luna に送信します。")
}

func (a *ActivityPreview) lunaTopicSource() string {
	return a.text("Generated with GPT-6 Luna via Codex", "Codex 経由で GPT-6 Luna が生成")
}

func (a *ActivityPreview) topicModelChoices(c *ui.Context) {
	if a.lunaTopicRequest == nil || a.current != nil && !a.allowsCurrentLunaTopic() {
		return
	}
	modelLabel := a.text("Task label model", "作業名の生成モデル")
	if a.current != nil {
		modelLabel = a.text("Summary model", "要約の生成モデル")
	}
	ui.Row(c).Gap(4).Role(ui.RoleGroup).Label(modelLabel).Children(func() {
		for _, luna := range []bool{false, true} {
			key, label := "topic-model-local", a.text("On-device", "端末内")
			if luna {
				key, label = "topic-model-luna", "GPT-6 Luna"
			}
			button := ui.Button(c.Key(key), label).FontSize(c.Theme().Rem(.75)).
				Role(ui.RoleToggleButton).Checked(luna == a.topicUseLuna).FocusBind(&a.focusTarget, key).
				OnClick(func() {
					if !a.closed && a.lunaTopicRequest != nil && luna != a.topicUseLuna &&
						(a.current == nil || a.allowsCurrentLunaTopic() && a.selected == nil) {
						a.invalidateTopic()
						a.topicUseLuna = luna
						a.restoreTopicFocus()
					}
				})
			if luna && a.current != nil {
				disclosure := a.currentLunaDisclosure()
				button.Description(disclosure).Tooltip(disclosure)
			}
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
	if a.closed || a.topicBusy() || missingBackend || a.Publish == nil {
		return true
	}
	if a.current == nil {
		return false
	}
	return a.selected != nil || a.current.loading || a.noWorkName ||
		a.current.canRefresh != nil && !a.current.canRefresh() || !a.currentTopicEligible()
}

func (a *ActivityPreview) currentTopicEligible() bool {
	if a.topicUseLuna {
		return a.allowsCurrentLunaTopic() && len(a.current.lunaOperations) > 0
	}
	return a.currentTopicHasSubject()
}

func (a *ActivityPreview) restoreTopicFocus() {
	if a.focusTarget != activityTopicCancelKey {
		return
	}
	a.focusTarget = activityTopicKey
	if a.current != nil && (a.selected != nil || !a.currentTopicEligible() ||
		!a.topicUseLuna && a.topicRequest == nil) {
		a.focusTarget = currentContextHelpKey
	}
}

func (a *ActivityPreview) topicGenerateAction(c *ui.Context, icon, label, description string) {
	tooltip := description
	if a.current != nil && !a.topicUseLuna {
		tooltip = label
	}
	button := actionButtonBase(c.Key(activityTopicKey), icon, label, true).
		FocusBind(&a.focusTarget, activityTopicKey).Description(description).Tooltip(tooltip)
	if a.topicDisabled() {
		button.AccessDisabled(true).TabStop(false).Opacity(.5)
		return
	}
	button.HandleInput(ignoreRepeatedActivation).OnClick(a.requestTopic)
}

func (a *ActivityPreview) topicCancelAction(c *ui.Context) {
	if !a.topicLoading {
		return
	}
	label := a.text("Cancel task label generation", "作業名の生成を中止")
	if a.current != nil && a.topicUseLuna {
		label = a.text("Cancel operation summary generation", "操作の要約を中止")
	}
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
	var operations []topic.Operation
	switch {
	case a.current != nil && a.topicUseLuna:
		operations = slices.Clone(a.current.lunaOperations)
	case a.current != nil:
		input = a.current.topicInput
	default:
		for _, projection := range a.projections {
			if projection.Session.Ref == a.selectedSession {
				input = activityTopicInput(projection)
				break
			}
		}
	}
	var data []byte
	var err error
	switch {
	case a.current != nil && a.topicUseLuna:
		data, err = json.Marshal(operations)
	default:
		data, err = topic.Encode(input)
	}
	if err != nil {
		a.topicResult = &topic.Result{Availability: topic.AvailabilityError, Reason: topic.ReasonInvalidInput}
		a.topicSession = a.selectedSession
		return
	}
	if a.topicUseLuna && a.current == nil {
		operations = make([]topic.Operation, len(input.Events))
		for i, event := range input.Events {
			operations[i] = topic.Operation{ID: event.ID, Kind: event.Kind}
		}
		input = topic.Input{}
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
		input, operations, result = topic.Input{}, nil, topic.Result{}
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
	if a.current != nil && a.topicUseLuna {
		return a.currentLunaStatus()
	}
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

func (a *ActivityPreview) currentLunaStatus() string {
	if a.topicLoading {
		return a.text("Generating an AI operation summary", "AI で操作を要約中")
	}
	if a.topicResult == nil {
		return ""
	}
	if a.topicResult.Availability == topic.AvailabilityAvailable {
		return a.text("AI operation summary: ", "AI による操作の要約: ") + a.topicResult.Topic
	}
	if a.topicResult.Reason == topic.ReasonTimeout {
		return a.text("Luna didn’t respond in time", "Luna から時間内に応答がありませんでした")
	}
	if a.topicResult.Availability == topic.AvailabilityUnavailable {
		return a.text("GPT-6 Luna unavailable", "GPT-6 Luna を利用できません")
	}
	return a.text("Cannot generate an AI operation summary", "AI で操作を要約できません")
}

func (a *ActivityPreview) currentHelperUnavailable() string {
	return a.text("AI task label helper unavailable in this app", "このアプリでは AI 作業名の生成ヘルパーを利用できません")
}

func (a *ActivityPreview) topicSubjectUnknown() string {
	return a.text("The records do not identify the work subject", "記録から作業の対象を特定できません")
}
