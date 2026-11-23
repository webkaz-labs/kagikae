package overview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

const (
	comparisonModel = "gpt-6-luna"
	comparisonProbe = "This is a fictional connection check. Reply with READY."
	comparisonURL   = "https://responses.invalid/v1/responses"
)

type comparisonRequest struct {
	Model  string   `json:"model"`
	Input  string   `json:"input"`
	Store  *bool    `json:"store"`
	Stream bool     `json:"stream"`
	Tools  []string `json:"tools"`
}

type comparisonTransport func(*http.Request) (*http.Response, error)

func (f comparisonTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// comparisonResponse is an offline transport candidate. It has no bearer or
// configurable destination and is compiled only into the comparison test.
func comparisonResponse(ctx context.Context, client *http.Client, input string) (string, error) {
	const responseLimit = 64 << 10
	store := false
	body, err := json.Marshal(comparisonRequest{Model: comparisonModel, Input: input, Store: &store, Stream: true, Tools: []string{}})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, comparisonURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	invalid := errors.New("missing completed fictional response")
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		return "", invalid
	}
	reader := &io.LimitedReader{R: response.Body, N: responseLimit + 1}
	scanner := bufio.NewScanner(reader)
	var answer string
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var event struct {
			Type     string
			Response struct {
				ID, Model, Status string
				Output            []struct {
					Type, Role string
					Content    []struct{ Type, Text string }
				}
			}
		}
		if json.Unmarshal([]byte(data), &event) != nil {
			return "", invalid
		}
		switch event.Type {
		case "error", "response.failed", "response.incomplete":
			return "", invalid
		case "response.completed":
			result := event.Response
			if answer != "" || result.ID == "" || result.Model != comparisonModel || result.Status != "completed" || len(result.Output) != 1 {
				return "", invalid
			}
			message := result.Output[0]
			if message.Type != "message" || message.Role != "assistant" || len(message.Content) != 1 ||
				message.Content[0].Type != "output_text" || message.Content[0].Text == "" {
				return "", invalid
			}
			answer = message.Content[0].Text
		}
	}
	if scanner.Err() != nil || reader.N == 0 || answer == "" || ctx.Err() != nil {
		return "", invalid
	}
	return answer, nil
}

func TestFictionalLunaComparisonUsesManualTopicAndDropsLateResult(t *testing.T) {
	const canary, label, oldLabel = "PRIVATE_FIXTURE_canary_path.go", "記録の確認", "古い応答"
	requests := make(chan string, 8)
	release := make(chan struct{})
	releaseReply := sync.OnceFunc(func() { close(release) })
	holdResponse := atomic.Bool{}
	decoded := make(chan topic.Result, 2)
	provider := comparisonTransport(func(req *http.Request) (*http.Response, error) {
		var body comparisonRequest
		decoder := json.NewDecoder(req.Body)
		decoder.DisallowUnknownFields()
		if req.URL.String() != comparisonURL || req.Method != http.MethodPost || req.Header.Get("Authorization") != "" ||
			decoder.Decode(&body) != nil || body.Model != comparisonModel || !body.Stream || body.Store == nil || *body.Store || body.Tools == nil || len(body.Tools) != 0 {
			return nil, errors.New("unexpected fictional Responses request")
		}
		requests <- body.Input
		answer := "READY"
		if body.Input != comparisonProbe {
			var operations []lunaTopicOperation
			items := json.NewDecoder(strings.NewReader(body.Input))
			items.DisallowUnknownFields()
			if items.Decode(&operations) != nil || len(operations) == 0 || len(operations) > topic.RecentEvents {
				return nil, errors.New("unexpected operation projection")
			}
			for i, operation := range operations {
				if operation.ID != fmt.Sprintf("action-%d", i+1) ||
					!slices.Contains([]string{"read", "edit", "search", "command"}, operation.Kind) {
					return nil, errors.New("unexpected summary operation")
				}
			}
			name := label
			if holdResponse.Load() {
				<-release
				name = oldLabel
			}
			answer = fmt.Sprintf(`{"schema_version":1,"availability":"available","reason":"none","topic":%q,"evidence_ids":["action-1"]}`, name)
		}
		frame := fmt.Sprintf(`data: {"type":"response.completed","response":{"id":"fixture","model":"gpt-6-luna","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}]}}`, answer)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(frame + "\n\n"))}, nil
	})
	client := &http.Client{Transport: provider, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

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
	checkDecoded := func(want string) {
		t.Helper()
		select {
		case result := <-decoded:
			if result.Availability != topic.AvailabilityAvailable || result.Topic != want {
				t.Fatal("fictional response did not decode to the expected available work name")
			}
		default:
			t.Fatal("fictional response was not decoded")
		}
	}
	probe, err := comparisonResponse(t.Context(), client, comparisonProbe)
	if err != nil || probe != "READY" || len(requests) != 1 || <-requests != comparisonProbe {
		t.Fatal("fictional probe did not complete")
	}

	a.configureFictionalLunaTopic(func(ctx context.Context, operations []lunaTopicOperation) topic.Result {
		validation := topic.Input{SchemaVersion: topic.SchemaVersion, Events: make([]topic.Event, len(operations))}
		for i, item := range operations {
			validation.Events[i] = topic.Event{ID: item.ID, Kind: item.Kind, Label: item.Kind}
		}
		raw, _ := json.Marshal(operations)
		// A late fictional response deliberately survives cancellation to test UI publication.
		result, err := comparisonResponse(context.WithoutCancel(ctx), client, string(raw))
		if err == nil {
			if out, err := topic.Decode([]byte(result), validation); err == nil {
				decoded <- out
				return out
			}
		}
		return topic.Result{Availability: topic.AvailabilityError, Reason: topic.ReasonGenerationFailed}
	})
	view.Frame()
	checkIdle()
	if node, ok := view.AccessByRole(ui.RoleToggleButton, "端末内"); !ok || !node.Checked {
		t.Fatal("connecting Luna did not keep the model choice on-device")
	}
	click()
	publish()
	if !view.HasText("AI 作業名: 端末内の作業名") || len(requests) != 0 {
		t.Fatal("the default local path contacted the comparison endpoint")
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
	if !view.HasText("AI 作業名: "+label) || len(requests) != 1 || strings.Contains(<-requests, canary) {
		t.Fatal("the manual remote label or operation-only projection failed")
	}
	checkDecoded(label)

	a.setScenario("gap")
	a.expanded[a.selectedSession] = true
	view.Frame()
	checkIdle()
	holdResponse.Store(true)
	click()
	select {
	case <-requests:
	case <-time.After(2 * time.Second):
		t.Fatal("old connection had no pending request")
	}
	if err := view.Click("端末内"); err != nil {
		t.Fatal(err)
	}
	releaseReply()
	publish()
	checkDecoded(oldLabel)
	if a.topicResult != nil || view.HasText("AI 作業名: "+oldLabel) || len(requests) != 0 {
		t.Fatal("switching models published an old result or caused another request")
	}
	a.configureFictionalLunaTopic(nil)
	view.Frame()
	if view.HasText("GPT-6 Luna") || a.lunaTopicRequest != nil {
		t.Fatal("disconnected provider was still offered")
	}
}
