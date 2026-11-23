package topic

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

type Operation struct {
	ID, Kind string
}

type CodexExecutor struct {
	Binary  string
	Run     runner.StdinRun
	English bool
}

const codexTopicSchema = `{
  "type": "object",
  "properties": {
    "schema_version": {"type": "integer", "enum": [1]},
    "availability": {"type": "string", "enum": ["available", "error"]},
    "reason": {"type": "string", "enum": ["none", "generation_failed"]},
    "topic": {"type": "string"},
    "evidence_ids": {"type": "array", "items": {"type": "string"}}
  },
  "required": ["schema_version", "availability", "reason", "topic", "evidence_ids"],
  "additionalProperties": false
}`

// SummarizeFictional runs the signed-in Codex CLI for explicitly requested
// fictional operations. Codex owns the login and the upstream request.
func (e CodexExecutor) SummarizeFictional(ctx context.Context, operations []Operation) Result {
	if len(operations) > RecentEvents {
		return failure(AvailabilityError, ReasonInvalidInput)
	}
	input := Input{SchemaVersion: SchemaVersion, Events: make([]Event, len(operations))}
	for index, operation := range operations {
		if operation.ID != fmt.Sprintf("action-%d", index+1) {
			return failure(AvailabilityError, ReasonInvalidInput)
		}
		input.Events[index] = Event{ID: operation.ID, Kind: operation.Kind, Label: operation.Kind}
	}
	if _, err := Encode(input); err != nil {
		return failure(AvailabilityError, ReasonInvalidInput)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return cancelledResult(ctx.Err())
	}
	home, err := os.UserHomeDir()
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	if err != nil || !filepath.IsAbs(home) || !filepath.IsAbs(codexHome) || e.Binary == "" {
		return failure(AvailabilityUnavailable, ReasonHelperUnavailable)
	}
	root, err := os.MkdirTemp("", "kagikae-luna-")
	if err != nil {
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	defer os.RemoveAll(root)
	work := filepath.Join(root, "work")
	schema := filepath.Join(root, "summary.json")
	if os.Mkdir(work, 0o700) != nil || os.WriteFile(schema, []byte(codexTopicSchema), 0o600) != nil {
		return failure(AvailabilityError, ReasonHelperFailed)
	}
	var prompt strings.Builder
	language := "Japanese"
	if e.English {
		language = "English"
	}
	fmt.Fprintf(&prompt, "Give a short %s work label for these fictional operations. Use only this ordered list. Do not use tools or infer completion. Keep the label under 40 characters and cite one to three listed action IDs in evidence_ids. Do not include action IDs in the label. Return availability available with reason none, or error with reason generation_failed and an empty topic and evidence list.\n", language)
	for _, event := range input.Events {
		fmt.Fprintf(&prompt, "%s %s\n", event.ID, event.Kind)
	}
	request := runner.StdinRequest{
		Binary: e.Binary,
		Dir:    work,
		Env: []string{
			"HOME=" + home, "CODEX_HOME=" + codexHome, "TMPDIR=" + root,
			"CODEX_SQLITE_HOME=" + root, "PATH=/usr/bin:/bin",
		},
		Input: []byte(prompt.String()),
		Args: []string{
			"exec", "-m", "gpt-6-luna", "--skip-git-repo-check", "--ephemeral",
			"--ignore-user-config", "--ignore-rules", "--sandbox", "read-only", "--output-schema", schema,
			"-c", `approval_policy="never"`, "-c", `cli_auth_credentials_store="file"`,
			"-c", `model_reasoning_effort="low"`,
			"-c", "features.shell_tool=false", "-c", "features.unified_exec=false",
			"-c", "features.hooks=false", "-c", "features.plugins=false", "-c", "features.apps=false",
			"-c", "agents.enabled=false", "-c", `web_search="disabled"`, "-",
		},
	}
	run := e.Run
	if run == nil {
		run = runner.StdinCommand
	}
	out, err := run(ctx, request)
	return decodeProcessResult(ctx, input, out, err)
}
