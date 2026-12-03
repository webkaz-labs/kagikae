package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeCodexProcSocketUnused(t *testing.T) {
	const socket = "/tmp/kae-codex-tui-fixture/app.sock"
	const status = "State:\tS (sleeping)\nUid:\t1000\t1000\t1000\t1000\nThreads:\t1\n"
	const otherUser = "Uid:\t1000\t1001\t1000\t1001\n"
	const zombie = "State:\tZ (zombie)\nUid:\t1000\t1000\t1000\t1000\nThreads:\t1\n"
	for _, tc := range []struct {
		name, status, argv                string
		homeCwd, noCwd, hidden, cancelled bool
		unused                            bool
	}{
		{name: "unrelated process", status: status, argv: "fixture\x00" + socket + ".backup\x00", unused: true},
		{name: "guard socket", status: status, argv: "kae\x00__codex-tui-guard\x00" + socket + "\x00"},
		{name: "engine socket", status: status, argv: "codex\x00app-server\x00--listen\x00unix://" + socket + "\x00"},
		{name: "home as cwd", status: status, argv: "fixture\x00", homeCwd: true},
		{name: "other effective user", status: otherUser, noCwd: true, unused: true},
		{name: "single-thread zombie", status: zombie, noCwd: true, unused: true},
		{name: "zombie with surviving threads", status: strings.Replace(zombie, "Threads:\t1", "Threads:\t2", 1), noCwd: true},
		{name: "status unavailable", argv: "fixture\x00"},
		{name: "argv unavailable", status: status},
		{name: "cwd unavailable", status: status, argv: "fixture\x00", noCwd: true},
		{name: "unterminated argv", status: status, argv: "fixture"},
		{name: "oversized argv", status: status, argv: strings.Repeat("x", codexProcArgvLimit) + "\x00"},
		{name: "hidden processes", status: status, argv: "fixture\x00", hidden: true},
		{name: "cancelled", status: status, argv: "fixture\x00", cancelled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proc, home := t.TempDir(), t.TempDir()
			pid := filepath.Join(proc, "123")
			if err := os.Mkdir(pid, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(proc, "self"), 0o700); err != nil {
				t.Fatal(err)
			}
			opts := "rw"
			if tc.hidden {
				opts += ",hidepid=2"
			}
			for name, body := range map[string]string{
				"self/mounts": "proc /proc proc " + opts + " 0 0\n",
				"123/status":  tc.status, "123/cmdline": tc.argv,
			} {
				if body != "" {
					if err := os.WriteFile(filepath.Join(proc, name), []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !tc.noCwd {
				cwd := home
				if !tc.homeCwd {
					cwd = t.TempDir()
				}
				if err := os.Symlink(cwd, filepath.Join(pid, "cwd")); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelled {
				cancel()
			}
			if got := probeCodexProcSocketUnused(ctx, proc, socket, home, 1000); got != tc.unused {
				t.Fatalf("unused = %t, want %t", got, tc.unused)
			}
		})
	}
}
