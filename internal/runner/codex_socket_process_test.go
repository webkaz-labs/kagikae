package runner

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
)

func TestProbeCodexSocketUnused(t *testing.T) {
	for _, test := range []struct {
		name            string
		pgrep, lsof     int
		warning, unused bool
	}{
		{"socket argument matched", 0, 1, false, false},
		{"working directory matched", 1, 0, false, false},
		{"neither matched", 1, 1, false, true},
		{"process list unavailable", 3, 1, false, false},
		{"working directory inspection incomplete", 1, 1, true, false},
		{"launch failed", -1, 1, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			const socket = "/tmp/kae-codex-tui-123/app.sock"
			const home = "/fixture/shared-home"
			calls := 0
			got := probeCodexSocketUnused(t.Context(), socket, home, func(cmd *exec.Cmd) error {
				calls++
				want := []string{"/usr/bin/pgrep", "-u", strconv.Itoa(os.Geteuid()), "-f", "--", `/tmp/kae-codex-tui-123/app\.sock`}
				status := test.pgrep
				if calls == 2 {
					want = []string{"/usr/sbin/lsof", "-nP", "-a", "-d", "cwd", "-F", "p", "--", home}
					status = test.lsof
					if test.warning {
						_, _ = io.WriteString(cmd.Stderr, "process inspection incomplete")
					}
				}
				if !slices.Equal(cmd.Args, want) || cmd.Stdout != nil || cmd.Stderr == nil {
					t.Fatalf("unexpected process query: %v", cmd.Args)
				}
				if status < 0 {
					return errors.New("could not start pgrep")
				}
				return exec.Command("/bin/sh", "-c", "exit "+strconv.Itoa(status)).Run()
			})
			if got != test.unused {
				t.Fatalf("unused = %t, want %t", got, test.unused)
			}
		})
	}
}
