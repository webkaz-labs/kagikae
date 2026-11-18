package overview

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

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
	a.topicLoading = false
	a.topicResult = nil
	a.topicFingerprint = ""
}

func (a *ActivityPreview) Close() {
	a.closed = true
	a.closeCurrent()
	a.invalidateTopic()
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
	if len(descriptors) > 12 {
		descriptors = descriptors[len(descriptors)-12:]
	}
	for index := range descriptors {
		descriptors[index].ID = fmt.Sprintf("action-%d", index+1)
	}
	return topic.Input{SchemaVersion: topic.SchemaVersion, Events: descriptors}
}

func (a *ActivityPreview) requestTopic() {
	if a.current != nil || a.closed || a.topicBusy() || a.topicRequest == nil || a.Publish == nil {
		return
	}
	var input topic.Input
	for _, projection := range a.projections {
		if projection.Session.Ref == a.selectedSession {
			input = activityTopicInput(projection)
			break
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
	generation, session := a.topicGeneration, a.selectedSession
	request, publish := a.topicRequest, a.Publish
	done := make(chan struct{})
	a.topicDone = done
	go func() {
		result := request(ctx, input)
		close(done)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.topicGeneration || session != a.selectedSession {
				return
			}
			a.topicLoading = false
			a.topicCancel = nil
			cancel()
			a.topicResult = &result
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
	if a.topicResult.Availability == topic.AvailabilityUnavailable {
		return a.text("AI task label unavailable", "AI 作業名を利用できません")
	}
	return a.text("Cannot generate an AI task label", "AI 作業名を生成できません")
}
