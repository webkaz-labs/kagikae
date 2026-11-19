package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCaptureClaudeStatuslineWritesNormalizedRecordPrivately(t *testing.T) {
	configDir := t.TempDir()
	input := []byte(`{"session_id":"SESSION-CANARY","transcript_path":"PATH-CANARY","rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}},"model":{"id":"MODEL-CANARY"}}`)
	summary, err := captureClaudeStatusline(input, configDir, time.Unix(1799990000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if summary != "5h 27% (2h46m)" {
		t.Fatalf("summary = %q", summary)
	}
	path := filepath.Join(configDir, "usage-exact.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":1800000000}}` {
		t.Fatalf("record = %s", data)
	}
	for _, canary := range []string{"SESSION-CANARY", "PATH-CANARY", "MODEL-CANARY"} {
		if strings.Contains(string(data), canary) {
			t.Fatalf("record contains %s: %s", canary, data)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestCaptureClaudeStatuslineDoesNotEraseGoodRecord(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "usage-exact.json")
	previous := []byte(`{"schemaVersion":2,"fiveHour":{"usedPercent":17,"resetsAt":1800000000}}`)
	if err := os.WriteFile(path, previous, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`{`, `{}`, `{"rate_limits":null}`,
		`{"rate_limits":{"five_hour":{"used_percentage":101,"resets_at":1800000000}}}`,
	} {
		if _, err := captureClaudeStatusline([]byte(input), configDir, time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(previous) {
			t.Fatalf("input %s changed record to %s (err %v)", input, got, err)
		}
	}
}
