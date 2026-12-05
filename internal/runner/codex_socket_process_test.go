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
		record          string
		warning, unused bool
	}{
		{name: "socket argument matched", pgrep: 0, lsof: 1, record: "123\n"},
		{name: "working directory matched", pgrep: 1, lsof: 0, record: "p123\n"},
		{name: "neither matched", pgrep: 1, lsof: 1, unused: true},
		{name: "open descriptor without a working directory match", pgrep: 1, lsof: 0, unused: true},
		{name: "working directory record accompanying a failure", pgrep: 1, lsof: 1, record: "p123\n"},
		{name: "unexpected successful empty process list", pgrep: 0, lsof: 1},
		{name: "process list unavailable", pgrep: 3, lsof: 1},
		{name: "working directory inspection incomplete", pgrep: 1, lsof: 0, warning: true},
		{name: "launch failed", pgrep: -1, lsof: 1},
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
				if !slices.Equal(cmd.Args, want) || cmd.Stdout == nil || cmd.Stderr == nil {
					t.Fatalf("unexpected process query: %v", cmd.Args)
				}
				if (calls == 1 && status == 0) || calls == 2 {
					_, _ = io.WriteString(cmd.Stdout, test.record)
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
