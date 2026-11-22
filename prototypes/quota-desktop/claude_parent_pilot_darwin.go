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
	var app *overview.App
	readClaudeParentPilot(input, func(observation overview.ClaudeParentObservation, binding *claudeactivity.FileSelection) bool {
		app = overview.NewClaudeParentPilot(japanese, observation, binding)
		return app != nil
	})
	return app
}

func configureClaudeParentPilot(input io.Reader, app *overview.App) bool {
	return readClaudeParentPilot(input, app.ConfigureClaudeParentPilot)
}

func readClaudeParentPilot(input io.Reader, install func(overview.ClaudeParentObservation, *claudeactivity.FileSelection) bool) bool {
	raw, err := io.ReadAll(io.LimitReader(input, claudeParentDescriptorLimit+1))
	defer clear(raw)
	if err != nil || len(raw) > claudeParentDescriptorLimit || !utf8.Valid(raw) || !jsoncheck.SurrogateEscapesValid(raw) {
		return false
	}
	outer := pilotObjectFields(raw, "observation", "binding")
	if outer == nil {
		return false
	}
	fields := []string{"source", "status", "observed_at", "session_id", "launch_cwd"}
	var binding *claudeactivity.FileSelection
	if !bytes.Equal(bytes.TrimSpace(outer["binding"]), []byte("null")) {
		fields = append(fields, "config_root", "project_component")
		if pilotObjectFields(outer["binding"], "session_id", "launch_cwd", "config_root", "project_component") == nil ||
			json.Unmarshal(outer["binding"], &binding) != nil {
			return false
		}
	}
	var observation overview.ClaudeParentObservation
	if pilotObjectFields(outer["observation"], fields...) == nil || json.Unmarshal(outer["observation"], &observation) != nil {
		return false
	}
	return install(observation, binding)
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
