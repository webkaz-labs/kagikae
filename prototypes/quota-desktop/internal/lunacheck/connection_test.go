package lunacheck

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestDedicatedConnectionRetainsCompletionBeforeAcknowledgement(t *testing.T) {
	const replies = initializeAck + threadAck + completedProbe + turnAck
	input := &captureStdin{}
	catalog := accountCatalog{accessToken: "fixture-only", transport: catalogRoundTrip(func(*http.Request) (*http.Response, error) {
		if input.Len() != 0 {
			t.Fatal("Codex exchange started before checking the account catalog")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"models":[{"slug":"gpt-6-luna","visibility":"list"}]}`))}, nil
	})}
	if err := checkDedicatedStdio(t.Context(), catalog, []string{"chatgpt.tokens.use.direct"}, input, io.NopCloser(strings.NewReader(replies))); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(input)
	var methods []string
	for {
		var request struct {
			Method string `json:"method"`
			Params struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			} `json:"params"`
		}
		if err := decoder.Decode(&request); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal("invalid scripted request", err)
		}
		methods = append(methods, request.Method)
		if request.Method == "turn/start" && (len(request.Params.Input) != 1 || request.Params.Input[0].Text != probe) {
			t.Fatal("turn did not use the fixed fictional prompt")
		}
	}
	if !slices.Equal(methods, []string{"initialize", "initialized", "thread/start", "turn/start"}) {
		t.Fatalf("unexpected Codex methods: %v", methods)
	}
}
