package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/jsoncheck"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/overview"
)

const claudeParentDescriptorLimit = 16 << 10

func parseClaudeParentPilot(input io.Reader, japanese bool) *overview.App {
	raw, err := io.ReadAll(io.LimitReader(input, claudeParentDescriptorLimit+1))
	if err != nil || len(raw) > claudeParentDescriptorLimit || !utf8.Valid(raw) || !jsoncheck.SurrogateEscapesValid(raw) {
		return nil
	}
	outer := pilotObjectFields(raw, "observation", "binding")
	if outer == nil ||
		pilotObjectFields(outer["observation"], "source", "status", "observed_at", "session_id", "launch_cwd", "config_root", "project_component") == nil ||
		pilotObjectFields(outer["binding"], "session_id", "launch_cwd", "config_root", "project_component") == nil {
		return nil
	}
	var observation overview.ClaudeParentObservation
	var binding claudeactivity.FileSelection
	if json.Unmarshal(outer["observation"], &observation) != nil || json.Unmarshal(outer["binding"], &binding) != nil {
		return nil
	}
	return overview.NewClaudeParentPilot(japanese, observation, binding)
}

func pilotObjectFields(raw []byte, fields ...string) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil
	}
	values := make(map[string]json.RawMessage, len(fields))
	for d.More() {
		token, err := d.Token()
		field, ok := token.(string)
		if err != nil || !ok || !slices.Contains(fields, field) || values[field] != nil {
			return nil
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil
		}
		values[field] = value
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || len(values) != len(fields) {
		return nil
	}
	if _, err = d.Token(); err != io.EOF {
		return nil
	}
	return values
}
