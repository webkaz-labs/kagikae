package topic

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestFictionalCodexTopicUsesOnlyOperationKindsAndChecksEvidence(t *testing.T) {
	home := t.TempDir()
	codexHome := filepath.Join(home, "selected")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("OPENAI_API_KEY", "private-test-canary")
	t.Setenv("OPENAI_BASE_URL", "https://private.invalid")
	executor := CodexExecutor{Binary: "/opt/test/bin/codex"}
	input := []Operation{{ID: "action-1", Kind: "read"}, {ID: "action-2", Kind: "edit"}}
	var work string
	var callCount int
	for _, evidence := range []string{"action-1", "action-3"} {
		executor.Run = func(ctx context.Context, request runner.StdinRequest) (runner.ReadResult, error) {
			callCount++
			work = request.Dir
			children, err := os.ReadDir(work)
			if err != nil || len(children) != 0 || !filepath.IsAbs(work) {
				t.Fatalf("expected an empty absolute working directory: %v", err)
			}
			deadline, ok := ctx.Deadline()
			if remaining := time.Until(deadline); !ok || remaining <= 45*time.Second || remaining > 85*time.Second {
				t.Fatalf("deadline must cover the observed signed-in launch and cap total wait: %v", remaining)
			}
			schema := slices.Index(request.Args, "--output-schema")
			if request.Binary != executor.Binary || schema < 0 ||
				!slices.Contains(request.Args, "gpt-6-luna") || !slices.Contains(request.Args, "--ephemeral") ||
				!slices.Contains(request.Args, `approval_policy="never"`) ||
				!slices.Contains(request.Env, "CODEX_HOME="+codexHome) ||
				strings.Contains(strings.Join(request.Env, "\n"), "OPENAI_") ||
				!strings.HasSuffix(string(request.Input), "\naction-1 read\naction-2 edit\n") {
				t.Fatal("unexpected CLI request")
			}
			if _, err := os.Stat(request.Args[schema+1]); err != nil {
				t.Fatal(err)
			}
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"availability":"available","reason":"none","topic":"記録を整理","evidence_ids":["` + evidence + `"]}`)}, nil
		}
		result := executor.SummarizeFictional(t.Context(), input)
		if evidence == "action-1" && (result.Availability != AvailabilityAvailable || result.Topic != "記録を整理") ||
			evidence == "action-3" && result.Reason != ReasonInvalidOutput {
			t.Fatalf("evidence %q: %+v", evidence, result)
		}
		if _, err := os.Stat(work); !os.IsNotExist(err) {
			t.Fatalf("work directory retained: %v", err)
		}
	}
	if result := executor.SummarizeFictional(t.Context(), []Operation{{ID: "untested-origin", Kind: "read"}}); result.Reason != ReasonInvalidInput || callCount != 2 {
		t.Fatal("invalid ordinal reached the runner")
	}
}
