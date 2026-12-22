package runner

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A cancelled read of kae companion show interrupts kae rather than killing
// it, so kae can end the mise and git runs it started.
func TestCompanionShowCancellationInterrupts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("kae is interrupted on Unix only")
	}
	grace := interruptGrace
	interruptGrace = time.Minute
	t.Cleanup(func() { interruptGrace = grace })
	dir := t.TempDir()
	cli := filepath.Join(dir, "kae")
	// The ready mark follows the trap and, like the wait, is a builtin: a trapped
	// signal ends the wait at once, and a foreground child may swallow it.
	script := "#!/bin/sh\ntrap 'touch \"" + dir + "/interrupted\"; exit 130' INT\n: >\"" + dir + "/ready\"\nwhile :; do sleep 0.05 & wait $!; done\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ReadCommand(ctx, ReadRequest{Binary: cli, Dir: dir, Args: []string{"companion", "show", "--json"}, InterruptOnCancel: true})
	}()
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the CLI fixture did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done
	if _, err := os.Stat(filepath.Join(dir, "interrupted")); err != nil {
		t.Fatal("kae companion show was killed without an interrupt")
	}
}
