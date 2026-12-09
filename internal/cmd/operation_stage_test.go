package cmd

import (
	"bytes"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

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
