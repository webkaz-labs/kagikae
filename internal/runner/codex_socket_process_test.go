package runner

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
)

func TestProbeCodexSocketUnused(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		unused bool
	}{
		{"match", 0, false},
		{"no match", 1, true},
		{"process list unavailable", 3, false},
		{"launch failed", -1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			const socket = "/tmp/kae-codex-tui-123/app.sock"
			got := probeCodexSocketUnused(t.Context(), socket, func(cmd *exec.Cmd) error {
				want := []string{"/usr/bin/pgrep", "-u", strconv.Itoa(os.Geteuid()), "-f", "--", `/tmp/kae-codex-tui-123/app\.sock`}
				if !slices.Equal(cmd.Args, want) || cmd.Stdout != nil || cmd.Stderr != nil {
					t.Fatalf("unexpected process query: %v", cmd.Args)
				}
				if test.status < 0 {
					return errors.New("could not start pgrep")
				}
				return exec.Command("/bin/sh", "-c", "exit "+strconv.Itoa(test.status)).Run()
			})
			if got != test.unused {
				t.Fatalf("unused = %t, want %t", got, test.unused)
			}
		})
	}
}
