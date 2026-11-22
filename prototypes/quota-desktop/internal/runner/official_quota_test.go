//go:build darwin || linux

package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func init() {
	mode := os.Getenv("KAE_INERT_OFFICIAL_QUOTA_HELPER")
	if mode == "" {
		return
	}
	if !slices.Equal(os.Args[1:], []string{"quota", "codex", "--json"}) ||
		os.Getenv(quotaHandoffEnv) != "" || os.Getenv(legacyQuotaHandoffEnv) != "" {
		os.Exit(2)
	}
	switch mode {
	case "success":
		fmt.Fprint(os.Stdout, "fixture")
		fmt.Fprint(os.Stderr, "private diagnostic")
	case "failure":
		fmt.Fprint(os.Stdout, "private outcome")
		os.Exit(10)
	case "oversized":
		fmt.Fprint(os.Stdout, strings.Repeat("x", (1<<20)+1))
	case "interrupt", "stubborn":
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		fifo, err := os.OpenFile("ready", os.O_WRONLY, 0)
		if err != nil {
			os.Exit(3)
		}
		_, _ = fifo.WriteString("1")
		_ = fifo.Close()
		<-signals
		if mode == "stubborn" {
			<-signals
		}
	}
	os.Exit(0)
}

func officialQuotaRequest(t *testing.T, mode string) ReadRequest {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	t.Setenv("KAE_INERT_OFFICIAL_QUOTA_HELPER", mode)
	t.Setenv(quotaHandoffEnv, "/ignored")
	t.Setenv(legacyQuotaHandoffEnv, "/ignored")
	return ReadRequest{Binary: binary, Dir: dir, Args: []string{"quota", "codex", "--json"}}
}

func TestReadOfficialCodexQuotaBoundaries(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
		want error
	}{
		{"success", 0, nil}, {"failure", 10, ErrRead}, {"oversized", 0, ErrRead},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			request := officialQuotaRequest(t, tc.mode)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			got, err := ReadOfficialCodexQuota(ctx, request)
			if err != tc.want || got.ExitCode != tc.code {
				t.Fatalf("exit code=%d, error=%v", got.ExitCode, err)
			}
			if tc.want == nil && (!got.Warning || string(got.Stdout) != "fixture") {
				t.Fatal("successful response or diagnostic presence was lost")
			}
			if tc.want != nil && got.Stdout != nil {
				t.Fatal("failed payload escaped")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		change func(*ReadRequest)
	}{
		{"different command", func(r *ReadRequest) { r.Args = []string{"quota", "watch", "--json"} }},
		{"extra arguments", func(r *ReadRequest) { r.Args = append(r.Args, "--profile", "side") }},
		{"relative binary", func(r *ReadRequest) { r.Binary = "kae" }},
		{"noncanonical directory", func(r *ReadRequest) { r.Dir += "/." }},
		{"handoff", func(r *ReadRequest) { r.CaptureQuotaHandoff = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := officialQuotaRequest(t, "success")
			tc.change(&request)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if got, err := ReadOfficialCodexQuota(ctx, request); err != ErrRead || got.ExitCode != -1 || got.Stdout != nil {
				t.Fatal("invalid request was not refused before starting the child")
			}
		})
	}
}

func TestReadOfficialCodexQuotaCancellation(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"interrupt", 0}, {"stubborn", -1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			request := officialQuotaRequest(t, tc.mode)
			ready := filepath.Join(request.Dir, "ready")
			if err := syscall.Mkfifo(ready, 0o600); err != nil {
				t.Fatal(err)
			}
			fifo, err := os.OpenFile(ready, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer fifo.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			type outcome struct {
				ReadResult
				err error
			}
			done := make(chan outcome, 1)
			go func() {
				result, err := ReadOfficialCodexQuota(ctx, request)
				done <- outcome{result, err}
			}()
			started := make(chan error, 1)
			go func() {
				var message [1]byte
				_, err := io.ReadFull(fifo, message[:])
				started <- err
			}()
			select {
			case err = <-started:
			case <-time.After(5 * time.Second):
				_, _ = fifo.WriteString("0")
				<-started
				t.Error("CLI did not report interrupt handler readiness")
			}
			cancel()
			select {
			case got := <-done:
				if err != nil || got.err != ErrRead || got.ExitCode != tc.code || got.Stdout != nil {
					t.Fatalf("ready error=%v, exit code=%d, read error=%v", err, got.ExitCode, got.err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled CLI was not reaped")
			}
		})
	}
}
