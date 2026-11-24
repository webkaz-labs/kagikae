package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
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

func configureClaudeSessionsAndParent(input io.Reader, app *overview.App) bool {
	const limit = claudeParentDescriptorLimit + claudemetadata.MaxInputBytes + 1024
	raw, err := io.ReadAll(io.LimitReader(input, limit+1))
	defer clear(raw)
	if err != nil || len(raw) > limit {
		return false
	}
	fields := pilotObjectFields(raw, "parent", "sessions")
	if fields == nil {
		return false
	}
	defer clear(fields["parent"])
	defer clear(fields["sessions"])
	report, ok := readClaudeSessionList(bytes.NewReader(fields["sessions"]))
	if !ok || !configureClaudeParentPilot(bytes.NewReader(fields["parent"]), app) {
		return false
	}
	app.ConfigureClaudeSessionSnapshot(report)
	return true
}

func readClaudeParentPilot(input io.Reader, install func(overview.ClaudeParentObservation, *claudeactivity.FileSelection) bool) bool {
	raw, err := io.ReadAll(io.LimitReader(input, claudeParentDescriptorLimit+1))
	defer clear(raw)
	if err != nil || len(raw) > claudeParentDescriptorLimit || !utf8.Valid(raw) || !jsoncheck.SurrogateEscapesValid(raw) {
		return false
	}
	outer := pilotObjectFields(raw, "observation", "binding")
	var projectLabel *string
	if outer == nil {
		outer = pilotObjectFields(raw, "observation", "binding", "project_label")
		if outer == nil || json.Unmarshal(outer["project_label"], &projectLabel) != nil || projectLabel == nil || *projectLabel == "" {
			return false
		}
	}
	fields := []string{"source", "status", "observed_at", "session_id", "launch_cwd"}
	bindingRaw := outer["binding"]
	hasBinding := !bytes.Equal(bytes.TrimSpace(bindingRaw), []byte("null"))
	if hasBinding {
		fields = append(fields, "config_root", "project_component")
	}
	var observation overview.ClaudeParentObservation
	if pilotObjectFields(outer["observation"], fields...) == nil || json.Unmarshal(outer["observation"], &observation) != nil {
		return false
	}
	if projectLabel != nil {
		observation.ProjectLabel = *projectLabel
	}
	statusline := observation.Source == overview.ClaudeParentSourceStatusline
	if !hasBinding {
		return !statusline && install(observation, nil)
	}
	if !statusline && pilotObjectFields(bindingRaw, "session_id", "launch_cwd", "config_root", "project_component") != nil {
		var binding claudeactivity.FileSelection
		return json.Unmarshal(bindingRaw, &binding) == nil && install(observation, &binding)
	}
	binding, valid := claudeStatuslineBinding(bindingRaw, observation.FileSelection)
	observation.BindingMismatch = valid && binding == nil
	return valid && install(observation, binding)
}

func claudeStatuslineBinding(raw []byte, launch claudeactivity.FileSelection) (*claudeactivity.FileSelection, bool) {
	fields := pilotObjectFields(raw, "session_id", "transcript_path", "workspace")
	if fields == nil || !launch.Valid() {
		return nil, false
	}
	workspace := pilotObjectFields(fields["workspace"], "project_dir")
	var session, transcript, project string
	if workspace == nil ||
		json.Unmarshal(fields["session_id"], &session) != nil || session == "" ||
		json.Unmarshal(fields["transcript_path"], &transcript) != nil || transcript == "" ||
		json.Unmarshal(workspace["project_dir"], &project) != nil || project == "" {
		return nil, false
	}
	if session != launch.SessionID || project != launch.LaunchCWD || transcript != launch.TranscriptPath() {
		return nil, true
	}
	return &launch, true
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
