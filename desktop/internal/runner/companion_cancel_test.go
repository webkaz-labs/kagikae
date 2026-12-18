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
	dir := t.TempDir()
	cli := filepath.Join(dir, "kae")
	script := "#!/bin/sh\ntrap 'touch \"" + dir + "/interrupted\"; exit 130' INT\ntouch \"" + dir + "/ready\"\nwhile :; do sleep 0.05; done\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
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
