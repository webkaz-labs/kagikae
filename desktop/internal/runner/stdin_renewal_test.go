//go:build darwin || linux

package runner

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func renewalFixture(t *testing.T, mode string) (StdinRequest, string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "login")
	t.Setenv("KAE_TEST_MARKER", marker)
	return stdinFixture(t, mode), marker
}

func settledWithin(t *testing.T, settled <-chan struct{}, limit time.Duration) {
	t.Helper()
	if settled == nil {
		t.Fatal("a child that outlived the call must report when it settles")
	}
	select {
	case <-settled:
	case <-time.After(limit):
		t.Fatal("child did not settle")
	}
}

func TestStdinCommandRenewalBoundaries(t *testing.T) {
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
			got, err := StdinCommandRenewal(ctx, request)
			if err != tc.wantErr || got.ExitCode != tc.code || got.Warning != tc.warning || got.Settled != nil {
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
	request := stdinFixture(t, "echo")
	request.Binary = filepath.Join(t.TempDir(), "missing")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := StdinCommandRenewal(ctx, request); err != ErrStdinUnavailable {
		t.Fatalf("missing helper: %v", err)
	}
	if _, err := StdinCommandRenewal(context.Background(), stdinFixture(t, "echo")); err != ErrStdin {
		t.Fatal("missing deadline accepted")
	}
	entries, _ := os.ReadDir(os.TempDir())
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "kagikae-stdin-") {
			t.Fatalf("private files left behind: %s", entry.Name())
		}
	}
}

// A cancel or timeout must return at once and still let the child save its
// login: the marker exists only if nothing ended the child before it finished.
func TestStdinCommandRenewalLetsTheChildFinishAfterCancel(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			request, marker := renewalFixture(t, "renew")
			deadline := 5 * time.Second
			if mode == "timeout" {
				deadline = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			if mode == "cancel" {
				time.AfterFunc(100*time.Millisecond, cancel)
			}
			start := time.Now()
			got, err := StdinCommandRenewal(ctx, request)
			if err != ErrStdin || ctx.Err() == nil || got.ExitCode != -1 || got.Stdout != nil {
				t.Fatalf("cancel not reported: %+v %v", got, err)
			}
			if time.Since(start) > 400*time.Millisecond {
				t.Fatal("cancel did not take effect at once")
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("fixture finished before the cancel; the test proves nothing")
			}
			settledWithin(t, got.Settled, 5*time.Second)
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("child was ended before it saved the login")
			}
		})
	}
}

func TestStdinCommandRenewalKillsAfterTheLimit(t *testing.T) {
	previous := renewalGrace
	renewalGrace = 300 * time.Millisecond
	t.Cleanup(func() { renewalGrace = previous })
	request := stdinFixture(t, "wait")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	got, err := StdinCommandRenewal(ctx, request)
	if err != ErrStdin {
		t.Fatalf("error=%v", err)
	}
	start := time.Now()
	settledWithin(t, got.Settled, 3*time.Second)
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("child ended %v after the deadline, before the limit", elapsed)
	}
}

func TestStdinCommandRenewalRunsOneChildAtATime(t *testing.T) {
	first, marker := renewalFixture(t, "renew")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	lingering, _ := StdinCommandRenewal(ctx, first)
	if lingering.Settled == nil {
		t.Fatal("first child did not outlive its call")
	}
	// The second child fails unless the first has saved its login.
	second := stdinFixture(t, "needmarker")
	later, laterCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer laterCancel()
	got, err := StdinCommandRenewal(later, second)
	if err != nil || string(got.Stdout) != "after the renewal" {
		t.Fatalf("second child ran beside the first: %+v %v", got, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("first child did not save")
	}
	// A request whose own deadline ends while it waits starts nothing.
	renewing, _ := renewalFixture(t, "renew")
	held, heldCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer heldCancel()
	lingering, _ = StdinCommandRenewal(held, renewing)
	short, shortCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer shortCancel()
	if got, err := StdinCommandRenewal(short, stdinFixture(t, "echo")); err != ErrStdin || got.ExitCode != -1 || got.Settled != nil {
		t.Fatalf("waiting request: %+v %v", got, err)
	}
	settledWithin(t, lingering.Settled, 5*time.Second)
}
