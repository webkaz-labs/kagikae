package cmd

import (
	"errors"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// entryWorkDir is the working directory Root resolved at the command's entry,
// "" outside a Root call. It is package state: Root must not run concurrently.
var entryWorkDir string

// resolveWorkDir is runner.ResolveWorkingDir; a test replaces it to reach a
// resolve failure the platform does not produce on demand.
var resolveWorkDir = runner.ResolveWorkingDir

// enterWorkDir resolves the command's working directory once, before the
// command reads or changes anything, and refuses the command when the
// directory no longer exists (docs/CLI.md § Working directory). Another
// failure to resolve it is left to the command, as cwdAbs's error: kae unpin
// still removes the fragment without the absolute path. leave restores the
// state outside Root.
func enterWorkDir(args []string) (leave func(), code int, ok bool) {
	dir, err := resolveWorkDir()
	if errors.Is(err, runner.ErrWorkingDirGone) {
		opts := commonOpts{Format: formatText}
		if jsonModeArgs(args) {
			opts.Format = formatJSON
		}
		return func() {}, finish(opts, err), false
	}
	if err != nil {
		return func() {}, 0, true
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
	return resolveWorkDir()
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
