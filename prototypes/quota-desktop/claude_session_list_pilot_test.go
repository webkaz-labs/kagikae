package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
)

func TestClaudeSessionListPilotRejectsConflictingOptions(t *testing.T) {
	for _, extra := range []string{"--claude-parent-pilot", "--kae-binary=/fixture/kae", "--render=/fixture/snapshot.png", "extra"} {
		t.Run(extra, func(t *testing.T) {
			if code := runPrototype("en", []string{"--claude-sessions-pilot", extra}, strings.NewReader("[]"), nil); code != 2 {
				t.Fatalf("expected a usage error, got %d", code)
			}
		})
	}
	for _, args := range [][]string{
		{"--claude-sessions-pilot=false"},
		{"--claude-sessions-pilot", "--claude-sessions-pilot=false"},
	} {
		render := "--render=" + filepath.Join(t.TempDir(), "fixture.png")
		if code := runPrototype("en", append(args, render), strings.NewReader("[]"), nil); code != 2 {
			t.Fatalf("supplied list option reached the ordinary renderer: exit %d", code)
		}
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

func TestConnectedClaudeSessionListRejectsInvalidInput(t *testing.T) {
	for _, args := range [][]string{
		{"--claude-sessions-observation"},
		{"--claude-sessions-observation", "--kae-binary=/fixture/kae", "--claude-parent-observation", "--activity-demo"},
		{"--claude-sessions-observation", "--kae-binary=/fixture/kae", "--render=/fixture/overview.png"},
	} {
		input := strings.NewReader(`{"rows":[]}`)
		length := input.Len()
		if code := runPrototype("en", args, input, nil); code != 2 || input.Len() != length {
			t.Fatalf("%v did not reject conflicting options before reading stdin: exit %d", args, code)
		}
	}
	args := []string{"--claude-sessions-observation", "--kae-binary=/fixture/kae"}
	if code := runPrototype("en", args, strings.NewReader(`{"rows":[]}`), nil); code != 2 {
		t.Fatalf("invalid stdin accepted: exit %d", code)
	}
	args = append(args, "--claude-parent-observation")
	if code := runPrototype("en", args, strings.NewReader(`[]`), nil); code != 2 {
		t.Fatalf("list-only stdin accepted with both flags: exit %d", code)
	}
}
