package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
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

func TestClaudeStatuslineReplacesPriorRecordOutsideDedupeScope(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1800000000}}}`
	const record = `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":1800000000}}`
	cases := []struct {
		name   string
		create func(path, other string) error
	}{
		{"symlink", func(path, other string) error { return os.Symlink(other, path) }},
		{"fifo", func(path, _ string) error { return unix.Mkfifo(path, 0o600) }},
		{"hardlink", func(path, other string) error { return os.Link(other, path) }},
		{"loose mode", func(path, _ string) error {
			if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
				return err
			}
			return os.Chmod(path, 0o644)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "usage-exact.json")
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, []byte(record), 0o600); err != nil {
				t.Fatal(err)
			}
			otherTime := time.Unix(1600000000, 0)
			if err := os.Chtimes(other, otherTime, otherTime); err != nil {
				t.Fatal(err)
			}
			if err := tc.create(path, other); err != nil {
				t.Fatal(err)
			}
			prior, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := captureClaudeStatusline([]byte(input), dir, time.Now()); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || os.SameFile(prior, info) {
				t.Fatalf("prior record was not replaced by a new private file: %v", info)
			}
			got, err := os.ReadFile(other)
			if err != nil || string(got) != record {
				t.Fatalf("outside file changed: %q, %v", got, err)
			}
			outside, err := os.Stat(other)
			if err != nil || !outside.ModTime().Equal(otherTime) {
				t.Fatalf("outside file mtime changed: %v", err)
			}
		})
	}
}

func TestClaudeStatuslineChecksTheWriteDestination(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":27}}}`
	const record = `{"schemaVersion":2,"fiveHour":{"usedPercent":27,"resetsAt":0}}`
	t.Run("normalize parent before checking", func(t *testing.T) {
		base := t.TempDir()
		dest := filepath.Join(base, "target")
		other := t.TempDir()
		for _, dir := range []string{dest, filepath.Join(other, "nested"), filepath.Join(other, "target")} {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(filepath.Join(other, "nested"), filepath.Join(base, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "target", "usage-exact.json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := captureClaudeStatusline([]byte(input), base+"/link/../target", time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "usage-exact.json"))
		if err != nil || string(got) != record {
			t.Fatalf("wrong destination: %q, %v", got, err)
		}
	})
	t.Run("final symlink with trailing slash", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "usage-exact.json")
		if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		prior, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := captureClaudeStatusline([]byte(input), alias+"/", time.Now()); err != nil {
			t.Fatal(err)
		}
		current, err := os.Stat(path)
		if err != nil || os.SameFile(prior, current) {
			t.Fatalf("statusline record was not replaced through the existing writer: %v", err)
		}
	})
}
