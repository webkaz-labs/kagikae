package overview

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"sync"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

type pendingTopic struct {
	sync.Mutex
	result *topic.Result
}

func (a *ActivityPreview) ConfigureTopic(request func(context.Context, topic.Input) topic.Result) {
	a.invalidateTopic()
	a.topicRequest = request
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
	return a.closed || a.topicBusy() || a.topicRequest == nil || a.Publish == nil ||
		a.current != nil && (a.current.loading || len(a.current.topicInput.Events) == 0 ||
			a.current.canRefresh != nil && !a.current.canRefresh())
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
	if a.current != nil && !slices.ContainsFunc(input.Events, func(event topic.Event) bool {
		return event.Label != event.Kind
	}) {
		a.topicResult = &topic.Result{Availability: topic.AvailabilityUnavailable, Reason: topic.ReasonSubjectUnknown}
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
	generation, session := a.topicGeneration, a.selectedSession
	request, publish := a.topicRequest, a.Publish
	done := make(chan struct{})
	a.topicDone = done
	pending := new(pendingTopic)
	a.topicPending = pending
	go func() {
		result := request(ctx, input)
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
		return a.text("The records do not identify the work subject", "記録から作業の対象を特定できません")
	}
	if a.topicResult.Availability == topic.AvailabilityUnavailable {
		return a.text("AI task label unavailable", "AI 作業名を利用できません")
	}
	return a.text("Cannot generate an AI task label", "AI 作業名を生成できません")
}
