package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func TestActivityTopicHelperOverrideUsesUILanguage(t *testing.T) {
	const reply = `{"schema_version":1,"availability":"available","reason":"none","topic":"input review","evidence_ids":["action-1"]}`
	input := topic.Input{SchemaVersion: topic.SchemaVersion, Events: []topic.Event{{ID: "action-1", Kind: "read", Label: "README.md"}}}
	helper := filepath.Join(t.TempDir(), "kagikae-topic-helper")
	for _, tc := range []struct {
		name     string
		japanese bool
		args     []string
	}{
		{name: "English", args: []string{"--english"}},
		{name: "Japanese", japanese: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := activityTopicExecutor(helper, tc.japanese)
			executor.Run = func(_ context.Context, request runner.StdinRequest) (runner.ReadResult, error) {
				if request.Binary != helper || !slices.Equal(request.Args, tc.args) {
					t.Fatalf("helper command = %q %v, want %q %v", request.Binary, request.Args, helper, tc.args)
				}
				return runner.ReadResult{Stdout: []byte(reply)}, nil
			}
			if result := executor.Summarize(t.Context(), input); result.Availability != topic.AvailabilityAvailable {
				t.Fatalf("helper result = %+v", result)
			}
		})
	}
}
