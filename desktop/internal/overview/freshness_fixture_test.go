package overview

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

// The CLI's freshness thresholds (docs/CLI.md § Quota freshness deadlines).
// Fixtures that stand in for CLI output use them to publish its deadlines.
const (
	readingFreshness      = 10 * time.Minute
	quotaDisplayFreshness = time.Hour
)

// withCLIDeadlines sets the deadlines the CLI would publish at outputAt for the
// reading and its statusline fallback, from the times they now carry. A zero
// outputAt skips the CLI's omission of times after its output.
func withCLIDeadlines(r *Reading, outputAt time.Time) *Reading {
	if r == nil {
		return nil
	}
	basis := r.ObservedAt
	short := r.Source == "app_server" || r.PreviousVerified
	if o := r.Observation; o != nil {
		if !o.RecordedAt.IsZero() {
			basis = o.RecordedAt.Time
		}
		short = short || !o.AppServerReceivedAt.IsZero()
	}
	r.freshnessDeadlines = cliDeadlines(basis, outputAt, short)
	if f := r.StatuslineFallback; f != nil {
		f.freshnessDeadlines = cliDeadlines(f.ObservedAt, outputAt, false)
	}
	return r
}

// cliDeadlines mirrors the CLI: none for an unknown basis or one after a
// non-zero output time.
func cliDeadlines(basis, outputAt time.Time, short bool) freshnessDeadlines {
	if basis.IsZero() || !outputAt.IsZero() && basis.After(outputAt) {
		return freshnessDeadlines{}
	}
	display := quotaDisplayFreshness
	if short {
		display = readingFreshness
	}
	return freshnessDeadlines{FreshUntil: basis.Add(readingFreshness), DisplayFreshUntil: basis.Add(display)}
}

// withAccountDeadlines publishes the CLI's deadlines on every row's reading.
func withAccountDeadlines(rows []Account, outputAt time.Time) []Account {
	for i := range rows {
		withCLIDeadlines(rows[i].Usage, outputAt)
	}
	return rows
}

// cliJSON adds to a fixture written as CLI output the deadlines the CLI
// publishes with KAE_QUOTA_FRESHNESS=1 on every usage, shared usage and
// statusline fallback, timed against the output's observed_at when it has one.
// Values off the path to a reading keep their bytes, duplicate keys included.
func cliJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	var top struct {
		ObservedAt string `json:"observed_at"`
	}
	_ = json.Unmarshal(raw, &top)
	out, err := stampCLIDeadlines(raw, jsonFixtureTime(top.ObservedAt))
	if err != nil {
		t.Fatalf("fixture is not JSON: %v", err)
	}
	return out
}

func stampCLIDeadlines(raw json.RawMessage, outputAt time.Time) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.Contains(trimmed, []byte(`"usage"`)) && !bytes.Contains(trimmed, []byte(`"shared_claude_usage"`)) {
		return raw, nil
	}
	switch {
	case bytes.HasPrefix(trimmed, []byte("[")):
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		for i := range items {
			stamped, err := stampCLIDeadlines(items[i], outputAt)
			if err != nil {
				return nil, err
			}
			items[i] = stamped
		}
		return json.Marshal(items)
	case bytes.HasPrefix(trimmed, []byte("{")):
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		for key, child := range fields {
			var err error
			if key == "usage" || key == "shared_claude_usage" {
				child, err = stampReadingJSON(child, outputAt)
			} else {
				child, err = stampCLIDeadlines(child, outputAt)
			}
			if err != nil {
				return nil, err
			}
			fields[key] = child
		}
		return json.Marshal(fields)
	}
	return raw, nil
}

func stampReadingJSON(raw json.RawMessage, outputAt time.Time) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return raw, nil // null, or a value the decoder under test rejects
	}
	var reading struct {
		Source           string `json:"source"`
		ObservedAt       string `json:"observed_at"`
		PreviousVerified bool   `json:"previous_verified"`
		Observation      *struct {
			RecordedAt          string `json:"recorded_at"`
			AppServerReceivedAt string `json:"app_server_received_at"`
		} `json:"observation"`
		Fallback *struct {
			ObservedAt string `json:"observed_at"`
		} `json:"statusline_fallback"`
	}
	_ = json.Unmarshal(raw, &reading)
	basis := jsonFixtureTime(reading.ObservedAt)
	short := reading.Source == "app_server" || reading.PreviousVerified
	if o := reading.Observation; o != nil {
		if recorded := jsonFixtureTime(o.RecordedAt); !recorded.IsZero() {
			basis = recorded
		}
		short = short || o.AppServerReceivedAt != ""
	}
	if err := setJSONDeadlines(fields, cliDeadlines(basis, outputAt, short)); err != nil {
		return nil, err
	}
	if f := reading.Fallback; f != nil {
		var fallback map[string]json.RawMessage
		if err := json.Unmarshal(fields["statusline_fallback"], &fallback); err != nil {
			return nil, err
		}
		if err := setJSONDeadlines(fallback, cliDeadlines(jsonFixtureTime(f.ObservedAt), outputAt, false)); err != nil {
			return nil, err
		}
		stamped, err := json.Marshal(fallback)
		if err != nil {
			return nil, err
		}
		fields["statusline_fallback"] = stamped
	}
	return json.Marshal(fields)
}

func setJSONDeadlines(fields map[string]json.RawMessage, d freshnessDeadlines) error {
	delete(fields, "fresh_until")
	delete(fields, "display_fresh_until")
	if d.FreshUntil.IsZero() {
		return nil
	}
	for key, at := range map[string]time.Time{"fresh_until": d.FreshUntil, "display_fresh_until": d.DisplayFreshUntil} {
		value, err := json.Marshal(at.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		fields[key] = value
	}
	return nil
}

func jsonFixtureTime(text string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, text)
	return at
}
