package lunacheck

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

const directResponsesURL = "https://api.openai.com/v1/responses"

// CheckDirectResponses runs the fixed fictional probe for transport comparison.
// The caller discards queued results when the selected registration changes.
func (r SavedRegistration) CheckDirectResponses(ctx context.Context) error {
	return r.checkDirectResponses(ctx, registrationStore{}, nil, time.Now)
}

func (r SavedRegistration) checkDirectResponses(parent context.Context, store registrationStore, transport http.RoundTripper, clock func() time.Time) (result error) {
	ctx, finish := r.startCheck(parent)
	if finish == nil {
		return ErrUnverified
	}
	defer func() { result = finish(result) }()
	registration, err := store.load(r.selection)
	if err != nil {
		return ErrUnverified
	}
	if err := registration.checkLunaCatalog(ctx, transport, clock); err != nil {
		return err
	}

	body, err := json.Marshal(struct {
		Model  string    `json:"model"`
		Input  string    `json:"input"`
		Store  bool      `json:"store"`
		Stream bool      `json:"stream"`
		Tools  [0]string `json:"tools"`
	}{Model: model, Input: probe, Store: false, Stream: true})
	if err != nil {
		return ErrUnverified
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, directResponsesURL, bytes.NewReader(body))
	if err != nil {
		return ErrUnverified
	}
	req.GetBody = nil // Do not offer the HTTP transport a replayable request body.
	req.Header.Set("Authorization", "Bearer "+registration.accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if !registration.planUsable(clock()) || ctx.Err() != nil {
		return ErrUnverified
	}
	response, err := noRedirectClient(transport).Do(req)
	if err != nil {
		return ErrUnverified
	}
	defer response.Body.Close()
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || response.StatusCode != http.StatusOK || mediaType != "text/event-stream" || ctx.Err() != nil ||
		!completedDirectProbe(response.Body) || ctx.Err() != nil || !registration.planUsable(clock()) {
		return ErrUnverified
	}
	return nil
}

func completedDirectProbe(stream io.Reader) bool {
	limited := &io.LimitedReader{R: stream, N: maxTurnStreamBytes + 1}
	reader := bufio.NewReaderSize(limited, maxTurnFrameBytes)
	var data bytes.Buffer
	var eventName string
	frameBytes := 0
	completed, terminal := false, false
	for {
		line, err := reader.ReadSlice('\n')
		if err == io.EOF {
			return len(line) == 0 && frameBytes == 0 && limited.N > 0 && completed
		}
		frameBytes += len(line)
		if err != nil || frameBytes > maxTurnFrameBytes {
			return false
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		if len(line) != 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "event":
				eventName = string(value)
			case "data":
				data.Write(value)
				data.WriteByte('\n')
			}
			continue
		}
		if data.Len() > 0 {
			switch {
			case !terminal && completed && eventName == "" && bytes.Equal(data.Bytes(), []byte("[DONE]\n")):
				terminal = true
			case completed:
				return false
			default:
				var event directResponseEvent
				if json.Unmarshal(data.Bytes(), &event) != nil || event.Type == "" ||
					(eventName != "" && eventName != event.Type) {
					return false
				}
				switch event.Type {
				case "error", "response.failed", "response.incomplete":
					return false
				case "response.completed":
					if !event.validProbe() {
						return false
					}
					completed = true
				}
			}
		}
		data.Reset()
		eventName = ""
		frameBytes = 0
	}
}

type directResponseEvent struct {
	Type     string `json:"type"`
	Response struct {
		ID                string          `json:"id"`
		Model             string          `json:"model"`
		Status            string          `json:"status"`
		Error             *jsontext.Value `json:"error"`
		IncompleteDetails *jsontext.Value `json:"incomplete_details"`
		Output            []struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Status  string `json:"status"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	} `json:"response"`
}

func (e directResponseEvent) validProbe() bool {
	result := e.Response
	if result.ID == "" || result.Model != model || result.Status != "completed" ||
		result.Error != nil || result.IncompleteDetails != nil {
		return false
	}
	seen := false
	for _, item := range result.Output {
		if item.Type == "reasoning" {
			continue
		}
		if seen || item.Type != "message" || item.Role != "assistant" || item.Status != "completed" ||
			len(item.Content) != 1 || item.Content[0].Type != "output_text" ||
			strings.TrimSpace(item.Content[0].Text) != "READY" {
			return false
		}
		seen = true
	}
	return seen
}
