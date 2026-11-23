package overview

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func TestFictionalLunaComparisonUsesManualTopicAndDropsLateResult(t *testing.T) {
	const canary, label, oldLabel = "PRIVATE_FIXTURE_canary_path.go", "記録の確認", "古い応答"
	requests := make(chan []topic.Operation, 8)
	holds := make(chan chan struct{}, 1)
	releaseReply := func() {}
	cancelled := make(chan bool, 1)

	a := NewActivityPreview(true)
	// Report only operation kinds and generated ordinals beyond the local helper.
	for _, row := range a.projections[0].Rows {
		for i := range row.Events {
			row.Events[i].Label = canary
		}
	}
	updates := make(chan func(), 4)
	a.Publish = func(fn func()) { updates <- fn }
	defer func() {
		releaseReply()
		a.Close()
	}()
	a.ConfigureTopic(func(_ context.Context, input topic.Input) topic.Result {
		if len(input.Events) == 0 || input.Events[0].Label != canary {
			t.Error("local helper was not offered the fixture label")
		}
		return topic.Result{Availability: topic.AvailabilityAvailable, Topic: "端末内の作業名"}
	})
	a.expanded[a.selectedSession] = true
	view := ui.NewTester(a.View, 450, 600)
	view.UseScreenReader()
	click := func() {
		t.Helper()
		if err := view.Click("AI 作業名"); err != nil {
			t.Fatal(err)
		}
	}
	publish := func() {
		receiveUpdate(t, updates)()
		view.Frame()
	}
	checkIdle := func() {
		t.Helper()
		if a.topicBusy() || len(requests) != 0 {
			t.Fatal("rendering started a comparison request before the manual action")
		}
	}
	a.ConfigureFictionalLunaTopic(func(ctx context.Context, operations []topic.Operation) topic.Result {
		requests <- operations
		name := label
		select {
		case release := <-holds:
			<-release
			cancelled <- ctx.Err() == context.Canceled
			name = oldLabel
		default:
		}
		return topic.Result{Availability: topic.AvailabilityAvailable, Topic: name}
	})
	view.Frame()
	checkIdle()
	if node, ok := view.AccessByRole(ui.RoleToggleButton, "端末内"); !ok || !node.Checked {
		t.Fatal("connecting Luna did not keep the model choice on-device")
	}
	click()
	publish()
	if !view.HasText("AI 作業名: 端末内の作業名") || len(requests) != 0 {
		t.Fatal("the default local path called the Luna provider")
	}
	if err := view.Click("GPT-6 Luna"); err != nil {
		t.Fatal(err)
	}
	if node, ok := view.AccessByRole(ui.RoleToggleButton, "GPT-6 Luna"); !ok || !node.Checked {
		t.Fatal("Luna selection is missing from the accessibility tree")
	}
	if view.HasText("AI 作業名: 端末内の作業名") {
		t.Fatal("switching models retained the prior model's label")
	}
	checkIdle()
	click()
	publish()
	result, ok := view.AccessByRole(ui.RoleStatus, "AI 作業名: "+label)
	if !ok || result.Description != "Codex 経由で GPT-6 Luna が生成" || len(requests) != 1 {
		t.Fatal("the manual Luna result did not appear after exactly one request")
	}
	operations := <-requests
	if len(operations) == 0 || len(operations) > topic.RecentEvents {
		t.Fatal("unexpected operation count")
	}
	for i, operation := range operations {
		want := topic.Operation{ID: fmt.Sprintf("action-%d", i+1), Kind: operation.Kind}
		if operation != want ||
			!slices.Contains([]string{"read", "edit", "search", "command"}, operation.Kind) {
			t.Fatal("unexpected operation projection")
		}
	}

	a.setScenario("gap")
	a.expanded[a.selectedSession] = true
	view.Frame()
	for _, switchModel := range []bool{false, true} {
		checkIdle()
		release := make(chan struct{})
		releaseReply = sync.OnceFunc(func() { close(release) })
		holds <- release
		a.focusTarget = activityTopicKey
		view.Frame()
		view.KeyDown(ui.KeyEnter)
		view.KeyRepeat(0, ui.KeyEnter)
		view.KeyUp(ui.KeyEnter)
		select {
		case <-requests:
		case <-time.After(2 * time.Second):
			t.Fatal("Luna had no pending request")
		}
		const cancelLabel = "作業名の生成を中止"
		if !view.Focused(cancelLabel) {
			t.Fatal("pending Luna generation did not focus Cancel")
		}
		if pending, ok := view.AccessByRole(ui.RoleStatus, "AI 作業名を生成中"); !ok || pending.Description != "" {
			t.Fatal("pending status was attributed to a generated result")
		}
		view.Announcements()
		if switchModel {
			if err := view.Click("端末内"); err != nil {
				t.Fatal(err)
			}
		} else {
			view.KeyDown(ui.KeyEnter)
			view.KeyRepeat(0, ui.KeyEnter)
			view.KeyUp(ui.KeyEnter)
		}
		releaseReply()
		publish()
		if !<-cancelled || a.topicResult != nil || view.HasText("AI 作業名: "+oldLabel) || len(requests) != 0 {
			t.Fatalf("stopping generation published an old result or caused another request (switch=%t)", switchModel)
		}
		if !switchModel && (!view.Focused("AI 作業名") || !a.topicUseLuna) {
			t.Fatal("cancel did not preserve Luna and return focus to the generation action")
		}
		if spoken := view.Announcements(); len(spoken) != 0 {
			t.Fatalf("stopping generation announced unrelated status: %v", spoken)
		}
	}
	a.ConfigureFictionalLunaTopic(nil)
	view.Frame()
	if view.HasText("GPT-6 Luna") || a.lunaTopicRequest != nil {
		t.Fatal("disconnected provider was still offered")
	}
}
