package cmd

import (
	"errors"
	"slices"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// entryWorkDir is the working directory Root resolved at the command's entry,
// "" outside a Root call.
var entryWorkDir string

// enterWorkDir resolves the command's working directory once, before the
// command reads or changes anything, and refuses the command when it cannot
// (docs/CLI.md § Working directory). leave restores the state outside Root.
func enterWorkDir(args []string) (leave func(), code int, ok bool) {
	dir, err := runner.ResolveWorkingDir()
	if err != nil {
		opts := commonOpts{Format: formatText}
		if slices.Contains(args, "--json") {
			opts.Format = formatJSON
		}
		if !errors.Is(err, runner.ErrWorkingDirGone) {
			err = errResolveCwd(err)
		}
		return func() {}, finish(opts, err), false
	}
	entryWorkDir = dir
	return func() { entryWorkDir = "" }, 0, true
}

// cwdAbs is the command's working directory as an absolute logical path: the
// one Root resolved at entry, or, outside Root (tests that change directory
// between calls), runner.ResolveWorkingDir's answer now. Every program kae runs
// in "the current directory" and every path kae derives from it use this value.
func cwdAbs() (string, error) {
	if entryWorkDir != "" {
		return entryWorkDir, nil
	}
	return runner.ResolveWorkingDir()
}

// callerDir is cwdAbs for a runner Dir: "" when it cannot be resolved, which
// the runner refuses rather than running the program elsewhere.
func callerDir() string {
	dir, _ := cwdAbs()
	return dir
}

// physicalWd is the process's working directory by the kernel's own answer
// (syscall.Getwd), never a spelling: cwdAbs trusts $PWD and keeps a symlink or
// a case the filesystem does not have, which would name a session directory
// claude never writes. It is the one reader of the physical directory.
var physicalWd = syscall.Getwd
