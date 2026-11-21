package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func TestBundledTopicHelperTrustBoundary(t *testing.T) {
	const reply = `{"schema_version":1,"availability":"available","reason":"none","topic":"input","evidence_ids":["action-1"]}`
	const script = "#!/bin/sh\n[ -z \"${CODEX_SESSION_ID-}${TEST_TOPIC_SENTINEL-}\" ] || exit 30\n[ \"$PWD\" = / ] || exit 31\nprintf '%s\\n' '" + reply + "'\n"
	t.Setenv("CODEX_SESSION_ID", "main")
	t.Setenv("TEST_TOPIC_SENTINEL", "private")
	previousPin := bundledTopicHelperSHA256
	t.Cleanup(func() { bundledTopicHelperSHA256 = previousPin })
	bundledTopicHelperSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(script)))
	input := topic.Input{SchemaVersion: topic.SchemaVersion, Events: []topic.Event{{ID: "action-1", Kind: "read", Label: "README.md"}}}

	for _, tc := range []struct {
		name     string
		contents string
		mode     os.FileMode
		link     bool
	}{
		{name: "verified", contents: script, mode: 0o700},
		{name: "missing"},
		{name: "digest mismatch", contents: script + "# different bytes\n", mode: 0o700},
		{name: "symlink", contents: script, mode: 0o700, link: true},
		{name: "group writable", contents: script, mode: 0o720},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			helper := filepath.Join(root, "kagikae-topic-helper")
			if tc.contents != "" {
				if err := os.WriteFile(helper, []byte(tc.contents), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(helper, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			if tc.link {
				target := helper + "-link"
				if err := os.Symlink(helper, target); err != nil {
					t.Fatal(err)
				}
				helper = target
			}
			executor := topic.Executor{HelperPath: helper, Run: runVerifiedTopicHelper}
			result := executor.Summarize(t.Context(), input)
			if tc.name == "verified" {
				if result.Availability != topic.AvailabilityAvailable || result.Topic != "input" {
					t.Fatalf("verified helper did not produce a label: %+v", result)
				}
				return
			}
			if result.Availability != topic.AvailabilityUnavailable || result.Reason != topic.ReasonHelperUnavailable {
				t.Fatalf("untrusted helper did not report unavailable: %+v", result)
			}
		})
	}
}
