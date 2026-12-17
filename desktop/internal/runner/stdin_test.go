package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStdinHelperProcess(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "topic-stdin" {
		return
	}
	switch os.Args[len(os.Args)-1] {
	case "echo":
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(2)
		}
		_, _ = os.Stdout.Write(input)
		fmt.Fprint(os.Stderr, "token=private diagnostic")
	case "discard":
		_, _ = io.Copy(io.Discard, os.Stdin)
		fmt.Fprint(os.Stdout, "safe output")
	case "large":
		fmt.Fprint(os.Stdout, strings.Repeat("x", MaxStdinOutput+1))
	case "failed":
		fmt.Fprint(os.Stdout, "private outcome")
		fmt.Fprint(os.Stderr, "token=private diagnostic")
		os.Exit(7)
	case "renew", "needmarker":
		// Stands in for a login renewal: the saved marker is the renewed login.
		marker := os.Getenv("KAE_TEST_MARKER")
		if os.Args[len(os.Args)-1] == "needmarker" {
			if _, err := os.Stat(marker); err != nil {
				os.Exit(3)
			}
			fmt.Fprint(os.Stdout, "after the renewal")
			break
		}
		time.Sleep(600 * time.Millisecond)
		if os.WriteFile(marker, []byte("saved"), 0o600) != nil {
			os.Exit(4)
		}
	case "wait":
		<-time.NewTimer(time.Hour).C
	default:
		os.Exit(65)
	}
	os.Exit(0)
}

func stdinFixture(t *testing.T, mode string) StdinRequest {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	return StdinRequest{Binary: exe, Args: []string{"-test.run=^TestStdinHelperProcess$", "--", "topic-stdin", mode}, Input: []byte("safe descriptor")}
}

func TestStdinCommandBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wantErr error
		code    int
		warning bool
	}{
		{"echo", nil, 0, true}, {"large", ErrStdinOutputLimit, 0, false}, {"failed", ErrStdin, 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := stdinFixture(t, tc.name)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := StdinCommand(ctx, request)
			if err != tc.wantErr || got.ExitCode != tc.code || got.Warning != tc.warning {
				t.Fatalf("result=%+v error=%v", got, err)
			}
			if err != nil && got.Stdout != nil {
				t.Fatal("failure output retained")
			}
			if err == nil && !bytes.Equal(got.Stdout, request.Input) {
				t.Fatalf("stdin not preserved: %q", got.Stdout)
			}
		})
	}
	// Race-instrumented fixture children also need time for normal runtime exit.
	t.Run("maximum_output", func(t *testing.T) {
		request := stdinFixture(t, "echo")
		request.Input = bytes.Repeat([]byte("x"), MaxStdinOutput)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		got, err := StdinCommand(ctx, request)
		if err != nil || len(got.Stdout) != MaxStdinOutput {
			t.Fatal("exact output bound rejected")
		}
	})
}

func TestStdinCommandLifetime(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			request := stdinFixture(t, "wait")
			deadline := time.Second
			if mode == "timeout" {
				deadline = 50 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			if mode == "cancel" {
				time.AfterFunc(50*time.Millisecond, cancel)
			}
			start := time.Now()
			got, err := StdinCommand(ctx, request)
			if err != ErrStdin || ctx.Err() == nil || got.ExitCode != -1 || got.Stdout != nil {
				t.Fatalf("unconfirmed child cleanup: %+v %v", got, err)
			}
			if time.Since(start) > time.Second {
				t.Fatal("owned child cleanup exceeded bound")
			}
		})
	}
}

func TestStdinCommandRejectsUnsafeInvocation(t *testing.T) {
	request := stdinFixture(t, "echo")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	oversized := request
	oversized.Input = make([]byte, MaxStdinInput+1)
	relative := request
	relative.Binary = "relative-helper"
	for _, unsafe := range []StdinRequest{oversized, relative} {
		if got, err := StdinCommand(ctx, unsafe); err != ErrStdin || got.ExitCode != -1 || got.Stdout != nil {
			t.Fatal("unsafe invocation accepted")
		}
	}
	maxInput := stdinFixture(t, "discard")
	maxInput.Input = make([]byte, MaxStdinInput)
	if got, err := StdinCommand(ctx, maxInput); err != nil || string(got.Stdout) != "safe output" {
		t.Fatal("exact input bound rejected")
	}
	if _, err := StdinCommand(context.Background(), request); err != ErrStdin {
		t.Fatal("missing deadline accepted")
	}
	missing := request
	missing.Binary = t.TempDir() + "/missing"
	if _, err := StdinCommand(ctx, missing); err != ErrStdinUnavailable {
		t.Fatalf("missing helper: %v", err)
	}
}
