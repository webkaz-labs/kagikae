package cmd

// kae's claude entry: a claude target of kae run -s puts it first on the child's
// PATH, so a claude that a child of another command (a shell, codex, a wrapper)
// starts by name runs on the account's managed login too (docs/CLI.md § kae run
// Semantics). The entry is a script that calls the hidden claudeRunEntryCommand.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	// claudeRunEntryCommand is the hidden command the entry script runs. Its
	// first argument is the entry directory, the rest are claude's.
	claudeRunEntryCommand = "__claude-run-entry"
	// claudeRunEntryStartedEnv holds the pid the entry last started claude in. An
	// entry that finds its own pid there was reached again by an exec chain from
	// the claude it started, which would otherwise loop.
	claudeRunEntryStartedEnv = "KAE_CLAUDE_RUN_ENTRY_PID"
)

// claudeRunEntryScript is the entry script for the kae executable at kae and the
// entry directory dir.
func claudeRunEntryScript(kae, dir string) []byte {
	return []byte("#!/bin/sh\n" +
		"# Written by kae run -s (docs/CLI.md § kae run Semantics); kae rewrites it.\n" +
		"exec " + shellSingleQuote(kae) + " " + claudeRunEntryCommand + " " + shellSingleQuote(dir) + " \"$@\"\n")
}

// ensureClaudeRunEntry makes the entry directory and its claude script, and
// returns the directory. It tightens a wider mode of a directory the user owns,
// refuses a directory it cannot trust, and rewrites a script whose bytes differ.
func (app *App) ensureClaudeRunEntry() (string, error) {
	dir := app.Paths.ClaudeRunEntryDir()
	refusal := errf(constants.ExitUnsafeRefused, "cannot verify kae's claude entry directory %s; remove it, then run the command again", dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", l10n.Errorf("create %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", refusal
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(stat.Uid) != os.Geteuid() {
		return "", refusal
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", refusal
		}
	}
	kae, err := os.Executable()
	if err != nil || !filepath.IsAbs(kae) {
		return "", errf(constants.ExitUnsupported, "could not find the kae executable for its claude entry")
	}
	script := claudeRunEntryScript(kae, dir)
	path := filepath.Join(dir, toolBinary(constants.ToolClaude))
	if current, err := os.Lstat(path); err == nil && current.Mode().IsRegular() && current.Mode().Perm() == 0o700 {
		if data, err := os.ReadFile(path); err == nil && bytes.Equal(data, script) {
			return dir, nil
		}
	}
	if err := patch.WriteFileAtomic(path, script, 0o700); err != nil {
		return "", l10n.Errorf("write %s: %w", path, err)
	}
	return dir, nil
}

// claudeRunEntryEnv is what a claude kae run -s adds to its child's environment
// so that a claude a descendant starts by name runs on loginDir: the entry
// directory first on PATH, the login and the real claude. It is nil when no
// claude is on PATH, since there is nothing for the entry to start.
func (app *App) claudeRunEntryEnv(ctx context.Context, loginDir string) ([]string, error) {
	pathList := app.Env.Getenv("PATH")
	dir := app.Paths.ClaudeRunEntryDir()
	real := lookClaudeOutside(pathList, dir)
	if real == "" {
		return nil, nil
	}
	if filepath.Base(filepath.Dir(real)) == "shims" {
		if mise, err := app.Env.LookPath("mise"); err == nil && filepath.IsAbs(mise) {
			if resolved, err := resolveClaudeMiseShim(ctx, real, mise); err == nil {
				real = resolved
			}
		}
	}
	dir, err := app.ensureClaudeRunEntry()
	if err != nil {
		return nil, err
	}
	if !claudeRunEntryTarget(real, dir) {
		return nil, nil
	}
	next := dir
	if pathList != "" {
		next += string(os.PathListSeparator) + pathList
	}
	return []string{
		"PATH=" + next,
		constants.EnvKaeClaudeRunLogin + "=" + loginDir,
		constants.EnvKaeClaudeRunExecutable + "=" + real,
	}, nil
}

// lookClaudeOutside returns the first executable claude on pathList outside the
// entry directory, "" without one.
func lookClaudeOutside(pathList, entryDir string) string {
	entry, entryErr := os.Stat(entryDir)
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if info, err := os.Stat(dir); err == nil && entryErr == nil && os.SameFile(info, entry) {
			continue
		}
		candidate := filepath.Join(dir, toolBinary(constants.ToolClaude))
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

// claudeRunEntryTarget reports whether real is an executable claude the entry in
// entryDir may start: absolute, executable and not in the entry directory.
func claudeRunEntryTarget(real, entryDir string) bool {
	if !filepath.IsAbs(real) {
		return false
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	parent, err := os.Stat(filepath.Dir(real))
	if err != nil {
		return false
	}
	if entry, err := os.Stat(entryDir); err == nil && os.SameFile(parent, entry) {
		return false
	}
	if own, err := os.Stat(filepath.Join(entryDir, toolBinary(constants.ToolClaude))); err == nil && os.SameFile(info, own) {
		return false
	}
	return true
}

// cmdClaudeRunEntry is the hidden command the entry script runs.
func cmdClaudeRunEntry(args []string) int {
	if len(args) == 0 || !filepath.IsAbs(args[0]) {
		return finish(commonOpts{Format: formatText}, errf(constants.ExitUsage, "%s is kae's own entry; it is not run by hand", claudeRunEntryCommand))
	}
	return finish(commonOpts{Format: formatText}, startClaudeThroughEntry(args[0], args[1:], os.Getenv))
}

// startClaudeThroughEntry starts the real claude in place of the entry in
// entryDir. Under the mark of a claude kae run -s it adds the run's managed login
// to the arguments' --settings and starts the executable that run resolved;
// without it, the first other claude on PATH with the arguments unchanged. It
// returns only when it cannot start claude.
func startClaudeThroughEntry(entryDir string, args []string, getenv func(string) string) error {
	if getenv(claudeRunEntryStartedEnv) == strconv.Itoa(os.Getpid()) {
		return errf(constants.ExitUnsafeRefused,
			"the claude kae's entry started runs claude again through the entry, which would never end; start the real claude by its path")
	}
	real := ""
	if login := getenv(constants.EnvKaeClaudeRunLogin); login != "" {
		child, err := withClaudeCredentialSettings(append([]string{toolBinary(constants.ToolClaude)}, args...), login, true)
		if err != nil {
			return err
		}
		args = child[1:]
		if candidate := getenv(constants.EnvKaeClaudeRunExecutable); claudeRunEntryTarget(candidate, entryDir) {
			real = candidate
		}
	}
	if real == "" {
		real = lookClaudeOutside(getenv("PATH"), entryDir)
	}
	if real == "" || !claudeRunEntryTarget(real, entryDir) {
		return errf(constants.ExitUnsupported, "could not find the Claude executable")
	}
	env := runner.Environ(claudeRunEntryStartedEnv + "=" + strconv.Itoa(os.Getpid()))
	err := execClaude(real, append([]string{real}, args...), env)
	return l10n.Errorf("run %s: %w", real, err)
}

// execClaude replaces the process with claude; a test replaces it.
var execClaude = syscall.Exec
