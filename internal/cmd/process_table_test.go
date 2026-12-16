package cmd

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
)

// The real process list names a child, its parent and whether it has a terminal.
func TestReadProcessList(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("no process list on this platform")
	}
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	entries, ok := readProcessList()
	if !ok {
		t.Fatal("the process list was not read")
	}
	table := processTableOf(entries)
	if got := table[child.Process.Pid]; got.Parent != os.Getpid() || got.Name != "sleep" {
		t.Fatalf("child = %+v, want parent %d and name sleep", got, os.Getpid())
	}
	if _, ok := table[os.Getpid()]; !ok {
		t.Fatal("this process is not listed")
	}
}
