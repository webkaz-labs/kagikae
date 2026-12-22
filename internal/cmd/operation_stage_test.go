package cmd

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOperationStageDescriptor(t *testing.T) {
	if flag.Arg(0) == "progress-child" {
		ctx, closePipe := operationStageContext(t.Context())
		defer closePipe()
		flags, err := unix.FcntlInt(3, unix.F_GETFD, 0)
		if err != nil || (ctx.Value(operationStageKey{}) != nil) != (flags&unix.FD_CLOEXEC != 0) {
			t.Fatalf("descriptor inheritance flags %v: %v", flags, err)
		}
		reportOperationStage(ctx, codexTurnWaiting)
		return
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, shape := range []string{"pipe", "read-only", "regular", "wrong-descriptor"} {
		t.Run(shape, func(t *testing.T) {
			dir := t.TempDir()
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			defer write.Close()
			pass, descriptor := write, "3"
			switch shape {
			case "read-only":
				pass = read
			case "regular":
				pass, err = os.Create(filepath.Join(dir, "file"))
				if err != nil {
					t.Fatal(err)
				}
				defer pass.Close()
			case "wrong-descriptor":
				descriptor = "4"
			}
			child := exec.CommandContext(t.Context(), binary, "-test.run=^TestOperationStageDescriptor$", "--", "progress-child")
			child.Dir = dir
			child.Env = []string{"HOME=" + dir, "KAE_OPERATION_PROGRESS_FD=" + descriptor}
			child.ExtraFiles = []*os.File{pass}
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			_ = write.Close()
			got, err := io.ReadAll(read)
			if err != nil {
				t.Fatal(err)
			}
			if shape == "regular" {
				got, err = os.ReadFile(pass.Name())
				if err != nil {
					t.Fatal(err)
				}
			}
			var want []byte
			if shape == "pipe" {
				want = []byte{1}
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("stage bytes %x, want %x", got, want)
			}
		})
	}
}

// A test that reports stages in process is not Native: it keeps its own
// interrupt, so Ctrl-C still ends the test binary.
func TestNativeInterruptHoldNeedsTheProgressPipe(t *testing.T) {
	ctx := context.WithValue(t.Context(), operationStageKey{}, func(operationStage) {})
	holdNativeInterrupt(ctx)
	if nativeInterruptHeld.Load() {
		t.Fatal("a stage reporter without Native's pipe held the interrupt")
	}
}

// Native interrupts a switch to end its Codex turn wait. The wait takes the
// signal; one after the wait leaves a command with a progress pipe running, while
// a command without one still ends on it.
func TestNativeInterruptHeldAfterTheTurnWait(t *testing.T) {
	if flag.Arg(0) == "interrupt-child" {
		ctx, closePipe := operationStageContext(context.Background())
		defer closePipe()
		holdNativeInterrupt(ctx)
		wait, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		<-wait.Done()
		stop()
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		time.Sleep(200 * time.Millisecond)
		os.Stdout.WriteString("survived")
		return
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, native := range []bool{true, false} {
		dir := t.TempDir()
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.CommandContext(t.Context(), binary, "-test.run=^TestNativeInterruptHeldAfterTheTurnWait$", "--", "interrupt-child")
		child.Dir = dir
		child.Env = []string{"HOME=" + dir}
		if native {
			child.Env = append(child.Env, "KAE_OPERATION_PROGRESS_FD=3")
		}
		child.ExtraFiles = []*os.File{write}
		out, err := child.Output()
		_ = read.Close()
		_ = write.Close()
		var exit *exec.ExitError
		interrupted := errors.As(err, &exit) && exit.Sys().(syscall.WaitStatus).Signal() == syscall.SIGINT
		if native && (err != nil || !bytes.Contains(out, []byte("survived"))) || !native && !interrupted {
			t.Fatalf("native=%v: output %q, error %v", native, out, err)
		}
	}
}
