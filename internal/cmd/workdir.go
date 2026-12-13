package cmd

import (
	"errors"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// entryWorkDir is what Root resolved at the command's entry: the directory, or
// the error kae unpin proceeds with. It is package state: Root must not run
// concurrently.
var entryWorkDir struct {
	entered bool
	dir     string
	err     error
}

// resolveWorkDir is runner.ResolveWorkingDir; a test replaces it to reach a
// resolve failure the platform does not produce on demand.
var resolveWorkDir = runner.ResolveWorkingDir

// enterWorkDir resolves the command's working directory once, before the
// command reads or changes anything, and refuses the command when it cannot
// (docs/CLI.md § Working directory). The one exception is kae unpin, the
// escape hatch, which removes the fragment without the absolute path: it
// proceeds with the error unless the directory no longer exists. leave
// restores the state outside Root.
func enterWorkDir(args []string) (leave func(), code int, ok bool) {
	dir, err := resolveWorkDir()
	unpinEscape := len(args) > 0 && args[0] == "unpin" && !errors.Is(err, runner.ErrWorkingDirGone)
	if err != nil && !unpinEscape {
		opts := commonOpts{Format: formatText}
		if jsonModeArgs(args) {
			opts.Format = formatJSON
		}
		if !errors.Is(err, runner.ErrWorkingDirGone) {
			err = errResolveCwd(err)
		}
		return func() {}, finish(opts, err), false
	}
	entryWorkDir.entered, entryWorkDir.dir, entryWorkDir.err = true, dir, err
	return func() { entryWorkDir.entered, entryWorkDir.dir, entryWorkDir.err = false, "", nil }, 0, true
}

// cwdAbs is the command's working directory as an absolute logical path: what
// Root resolved at entry, never resolved again inside Root, or, outside Root
// (tests that change directory between calls), runner.ResolveWorkingDir's
// answer now. Every program kae runs in "the current directory" and every path
// kae derives from it use this value.
func cwdAbs() (string, error) {
	if entryWorkDir.entered {
		return entryWorkDir.dir, entryWorkDir.err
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
