package runner

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGuardedKaeDispatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kae")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' fixture\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := &QuotaHandoff{}
	h.SetExecutableGuard(func(string) error { return errors.New("fixture rejected") })
	defer h.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name string
		run  ReadRun
		args []string
		err  error
	}{
		{"reader", h.ReadCommand, []string{"ls", "account", "--cached-only", "--json"}, ErrRead},
		{"standalone read", h.ReadWithoutQuotaHandoff, []string{"ls", "account", "--cached-only", "--json"}, ErrRead},
		{"mutation", h.SwitchCommand, []string{"relogin", "--automatic", "enable", "--json"}, ErrSwitch},
		{"official quota", h.ReadOfficialQuota, []string{"quota", "codex", "--json"}, ErrRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := tc.run(ctx, ReadRequest{Binary: path, Dir: dir, Args: tc.args})
			if !errors.Is(err, tc.err) || result.ExitCode != -1 || len(result.Stdout) != 0 {
				t.Fatalf("guarded dispatch: %+v, %v", result, err)
			}
		})
	}
	p, err := h.StartOverviewWatch(path)
	if p != nil {
		p.RequestStop()
		p.Wait()
	}
	if p != nil || !errors.Is(err, ErrRead) {
		t.Fatalf("guarded watch: %v, %v", p, err)
	}
}

func TestOptInWatchReceivesPrivateInputAndRetainsStdinRefresh(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		start func(*QuotaHandoff, string) (WatchProcess, error)
	}{
		{"local", (*QuotaHandoff).StartLocalOverviewWatch},
		{"codex live file", (*QuotaHandoff).StartCodexLiveFileOverviewWatch},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("KAE_INERT_QUOTA_SOCKET_HELPER", tc.mode)
			handoff := &QuotaHandoff{}
			handoff.replace(bytes.Repeat([]byte{'a'}, 4096))
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			p, err := tc.start(handoff, binary)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.RequestStop)
			refresh, ok := p.(RefreshableWatch)
			if !ok {
				t.Fatal("watch lacks stdin refresh")
			}
			expectInertWatchLine(t, p, `{"synthetic":true}`)
			if !refresh.RequestRefresh() {
				t.Fatal("watch rejected stdin refresh")
			}
			expectInertWatchLine(t, p, `{"refreshed":true}`)
			if result := waitInertRefreshWatch(t, p); result.Failed || result.Warning {
				t.Fatalf("refresh stream: %#v", result)
			}
		})
	}
}

func TestQuotaHandoffClosesBeforeChildConnects(t *testing.T) {
	t.Setenv("KAE_INERT_QUOTA_SOCKET_HELPER", "closed before connect")
	handoff := &QuotaHandoff{}
	handoff.replace([]byte("inert-receipt"))
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary)
	cmd.Env = cmd.Environ()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	x, err := handoff.start(cmd, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	path := strings.TrimSuffix(line, "\n")
	if err != nil || !filepath.IsAbs(path) || x == nil {
		t.Fatalf("child did not receive an absolute socket path: %v", err)
	}
	dir := filepath.Dir(path)
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory is unavailable or accessible to others: %v", err)
	}
	handoff.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("socket directory remains after Close: %v", err)
	}
	if _, err := io.WriteString(stdin, "release\n"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("late child connected to the closed app: %v", err)
	}
	x.finish()
}

func TestQuotaReceiptReaderBoundsOversizeAndMissingEOF(t *testing.T) {
	for _, tc := range []struct {
		name      string
		size      int
		writerEOF bool
		want      int
	}{
		{"at limit", 4096, true, 4096},
		{"oversize", 4097, true, 0},
		{"open after child exit", 6, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handoff := &QuotaHandoff{}
			t.Cleanup(handoff.Close)
			x := handoff.openExchange()
			if x == nil {
				t.Fatal("socket setup failed")
			}
			go func() { x.done <- handoff.exchange(x, os.Getpid(), true) }()
			conn, err := net.DialUnix("unix", nil, x.listener.Addr().(*net.UnixAddr))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, conn); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Write(bytes.Repeat([]byte("x"), tc.size)); err != nil {
				t.Fatal(err)
			}
			if tc.writerEOF {
				_ = conn.CloseWrite()
			}
			got := make(chan []byte, 1)
			go func() { got <- x.finish() }()
			select {
			case receipt := <-got:
				if len(receipt) != tc.want {
					t.Fatalf("receipt size = %d, want %d", len(receipt), tc.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("private output prevented completion after child exit")
			}
		})
	}
}
