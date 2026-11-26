package main

import (
	"os"

	"github.com/webkaz-labs/kagikae/internal/cmd"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func main() {
	if status, ok := runner.ExecLockGuard(os.Args[1:]); ok {
		os.Exit(status)
	}
	if status, ok := runner.CodexTUIGuard(os.Args[1:]); ok {
		os.Exit(status)
	}
	if status, ok := runner.CodexTerminalGuard(os.Args[1:]); ok {
		os.Exit(status)
	}
	os.Exit(cmd.Root(os.Args[1:]))
}
