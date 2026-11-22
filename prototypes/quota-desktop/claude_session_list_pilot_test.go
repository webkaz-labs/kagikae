package main

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
)

func TestClaudeSessionListPilotRejectsConflictingOptions(t *testing.T) {
	for _, extra := range []string{"--claude-parent-pilot", "--kae-binary=/fixture/kae", "--render=/fixture/snapshot.png", "extra"} {
		t.Run(extra, func(t *testing.T) {
			if code := runPrototype([]string{"--claude-sessions-pilot", extra}, strings.NewReader("[]"), nil); code != 2 {
				t.Fatalf("expected a usage error, got %d", code)
			}
		})
	}
}

func TestParseClaudeSessionListPilot(t *testing.T) {
	for _, input := range []string{"[]", `[{"kind":"interactive","sessionId":"fixture-session","pid":22,"startedAt":1800000000000,"cwd":"/code/side-project"}]`} {
		pilot := parseClaudeSessionListPilot(strings.NewReader(input), true)
		if pilot == nil {
			t.Fatalf("valid Claude list refused: %s", input)
		}
		pilot.Close()
	}
	for _, input := range []io.Reader{
		strings.NewReader(`{"rows":[]}`),
		strings.NewReader("[]" + strings.Repeat(" ", claudemetadata.MaxInputBytes)),
		iotest.ErrReader(iotest.ErrTimeout),
	} {
		if pilot := parseClaudeSessionListPilot(input, false); pilot != nil {
			pilot.Close()
			t.Fatal("invalid, oversized or unreadable Claude list opened")
		}
	}
}
