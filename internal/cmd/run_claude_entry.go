package cmd

// kae's claude entry: a claude target of kae run -s puts it first on the child's
// PATH, so a claude that a child of another command (a shell, codex, a wrapper)
// starts by name runs on the account's managed login too (docs/CLI.md § kae run
// Semantics). The entry is a script that calls the hidden claudeRunEntryCommand.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	// claudeRunEntryCommand is the hidden command the entry script runs. Its
	// first argument is the entry directory, the rest are claude's.
	claudeRunEntryCommand = "__claude-run-entry"
	// claudeRunEntryDepthEnv counts the entries a chain of processes went through.
	// A claude on PATH that starts claude by name again, with or without exec,
	// reaches the entry once more each time; the count ends that loop.
	claudeRunEntryDepthEnv = "KAE_CLAUDE_RUN_ENTRY_DEPTH"
	claudeRunEntryMaxDepth = 16
)

// claudeRunMarkEnv is every variable of a run's mark.
var claudeRunMarkEnv = []string{
	constants.EnvKaeClaudeRunLogin, constants.EnvKaeClaudeRunExecutable,
	constants.EnvKaeClaudeRunPID, claudeRunEntryDepthEnv,
}

// claudeRunEntryOwner is the uid the entry directory must belong to; a test
// replaces it.
var claudeRunEntryOwner = os.Geteuid

// execClaude replaces the process with claude; a test replaces it.
var execClaude = syscall.Exec

// claudeRunMark is what a claude kae run -s left in its child's environment for
// the entry, and the PATH the entry looks for claude on.
type claudeRunMark struct {
	login, executable, pid, depth, path string
}

func readClaudeRunMark(getenv func(string) string) claudeRunMark {
	return claudeRunMark{
		login:      getenv(constants.EnvKaeClaudeRunLogin),
		executable: getenv(constants.EnvKaeClaudeRunExecutable),
		pid:        getenv(constants.EnvKaeClaudeRunPID),
		depth:      getenv(claudeRunEntryDepthEnv),
		path:       getenv("PATH"),
	}
}

// active reports whether the mark applies: it names a login and the run that
// left it is still running. A descendant that outlives the run, such as a
// terminal multiplexer's server, starts claude as if there were no run.
func (m claudeRunMark) active() bool {
	pid, err := strconv.Atoi(m.pid)
	if m.login == "" || err != nil || pid <= 1 {
		return false
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// inheritedClaudeRun is the mark kae found in its own environment, which
// leaveClaudeRunEntry then removed.
var inheritedClaudeRun claudeRunMark

// leaveClaudeRunEntry takes kae itself out of a run's entry: it removes the mark
// from kae's environment and the entry directory from its PATH, so a claude kae
// finds or starts on its own (a launch, a relogin, a check) is the real one and
// none of kae's children inherits the outer run's login. It returns the mark.
func leaveClaudeRunEntry(entryDir string) claudeRunMark {
	mark := readClaudeRunMark(os.Getenv)
	for _, key := range claudeRunMarkEnv {
		_ = os.Unsetenv(key)
	}
	if path, changed := pathWithout(mark.path, entryDir); changed {
		_ = os.Setenv("PATH", path)
	}
	return mark
}

// claudeRunEntryDirOf is the entry directory of the data directory getenv
// resolves, as kae's App resolves it.
func claudeRunEntryDirOf(getenv func(string) string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = getenv("HOME")
	}
	return paths.Resolve(getenv, home).ClaudeRunEntryDir()
}

// pathWithout returns pathList without the entries that name dir.
func pathWithout(pathList, dir string) (string, bool) {
	entry, err := os.Stat(dir)
	if err != nil {
		return pathList, false
	}
	var kept []string
	changed := false
	for _, element := range filepath.SplitList(pathList) {
		if info, err := os.Stat(element); element != "" && err == nil && os.SameFile(info, entry) {
			changed = true
			continue
		}
		kept = append(kept, element)
	}
	if !changed {
		return pathList, false
	}
	return strings.Join(kept, string(os.PathListSeparator)), true
}

// claudeRunEntryScript is the entry script for the kae executable at kae and the
// entry directory dir.
func claudeRunEntryScript(kae, dir string) []byte {
	return []byte("#!/bin/sh\n" +
		"# Written by kae run -s (docs/CLI.md § kae run Semantics); kae rewrites it.\n" +
		"exec " + shellSingleQuote(kae) + " " + claudeRunEntryCommand + " " + shellSingleQuote(dir) + " \"$@\"\n")
}

// claudeRunEntryKae is the kae path the entry script calls: the kae on PATH when
// it is this executable under a steadier name (a link that survives an upgrade),
// otherwise this executable.
func claudeRunEntryKae() (string, error) {
	self, err := os.Executable()
	if err != nil || !filepath.IsAbs(self) {
		return "", errf(constants.ExitUnsupported, "could not find the kae executable for its claude entry")
	}
	if onPath, err := exec.LookPath("kae"); err == nil && filepath.IsAbs(onPath) && onPath != self {
		a, errA := os.Stat(onPath)
		b, errB := os.Stat(self)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return onPath, nil
		}
	}
	return self, nil
}

// ensureClaudeRunEntry makes the entry directory and its claude script. It
// sets any other mode of a directory the user owns to 0700, refuses a
// directory it cannot trust (a link, another kind of file, another owner) and
// rewrites a script whose bytes or mode differ.
func (app *App) ensureClaudeRunEntry() error {
	dir := app.Paths.ClaudeRunEntryDir()
	refusal := errf(constants.ExitUnsafeRefused, "cannot verify kae's claude entry directory %s; remove it, then run the command again", dir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(app.Paths.DataDir, 0o700); err != nil {
			return l10n.Errorf("create %s: %w", app.Paths.DataDir, err)
		}
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return l10n.Errorf("create %s: %w", dir, err)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return refusal
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(stat.Uid) != claudeRunEntryOwner() {
		return refusal
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return refusal
		}
	}
	kae, err := claudeRunEntryKae()
	if err != nil {
		return err
	}
	script := claudeRunEntryScript(kae, dir)
	path := filepath.Join(dir, toolBinary(constants.ToolClaude))
	if current, err := os.Lstat(path); err == nil && current.Mode().IsRegular() && current.Mode().Perm() == 0o700 {
		if data, err := os.ReadFile(path); err == nil && bytes.Equal(data, script) {
			return nil
		}
	}
	if err := patch.WriteFileAtomic(path, script, 0o700); err != nil {
		return l10n.Errorf("write %s: %w", path, err)
	}
	return nil
}

// claudeRunEntry is a prepared entry: its directory, the real claude it starts
// and the PATH the child gets it in front of. The zero value adds nothing.
type claudeRunEntry struct {
	dir, real, path string
}

// prepareClaudeRunEntry resolves the real claude on PATH past the entry
// directory (through a mise shim) and makes the entry, before the run takes its
// locks. Without a claude on PATH there is nothing for the entry to start, so it
// prepares none; nor when mise cannot resolve its shim, which it warns about.
func (app *App) prepareClaudeRunEntry(ctx context.Context) (claudeRunEntry, error) {
	path := app.Env.Getenv("PATH")
	dir := app.Paths.ClaudeRunEntryDir()
	found := lookClaudeOutside(path, dir)
	if found == "" {
		return claudeRunEntry{}, nil
	}
	real, err := app.resolveClaudeMiseBinary(ctx, found)
	if err != nil {
		warnf("could not resolve the mise shim %s; a claude the child starts by name runs on the global login", found)
		return claudeRunEntry{}, nil
	}
	if err := app.ensureClaudeRunEntry(); err != nil {
		return claudeRunEntry{}, err
	}
	if !claudeRunEntryTarget(real, dir) {
		return claudeRunEntry{}, nil
	}
	return claudeRunEntry{dir: dir, real: real, path: path}, nil
}

// env is what the run adds to its child's environment: the entry first on PATH
// and the mark naming loginDir and the run's process pid.
func (e claudeRunEntry) env(loginDir string, pid int) []string {
	if e.dir == "" {
		return nil
	}
	path := e.dir
	if e.path != "" {
		path += string(os.PathListSeparator) + e.path
	}
	return []string{
		"PATH=" + path,
		constants.EnvKaeClaudeRunLogin + "=" + loginDir,
		constants.EnvKaeClaudeRunExecutable + "=" + e.real,
		constants.EnvKaeClaudeRunPID + "=" + strconv.Itoa(pid),
	}
}

// executableFile reports whether path is a regular file someone may execute.
func executableFile(path string) (os.FileInfo, bool) {
	info, err := os.Stat(path)
	return info, err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// lookClaudeOutside returns the first executable claude on pathList outside the
// entry directory, "" without one.
func lookClaudeOutside(pathList, entryDir string) string {
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, toolBinary(constants.ToolClaude))
		if claudeRunEntryTarget(candidate, entryDir) {
			return candidate
		}
	}
	return ""
}

// claudeRunEntryTarget reports whether real is an executable claude the entry in
// entryDir may start: absolute, executable and not the entry or in its directory.
func claudeRunEntryTarget(real, entryDir string) bool {
	info, ok := executableFile(real)
	if !filepath.IsAbs(real) || !ok {
		return false
	}
	if parent, err := os.Stat(filepath.Dir(real)); err != nil {
		return false
	} else if entry, err := os.Stat(entryDir); err == nil && os.SameFile(parent, entry) {
		return false
	}
	own, err := os.Stat(filepath.Join(entryDir, toolBinary(constants.ToolClaude)))
	return err != nil || !os.SameFile(info, own)
}

// cmdClaudeRunEntry is the hidden command the entry script runs.
func cmdClaudeRunEntry(args []string) int {
	opts := commonOpts{Format: formatText}
	if len(args) == 0 || !filepath.IsAbs(args[0]) {
		return finish(opts, errf(constants.ExitUsage, "%s is kae's own entry; it is not run by hand", claudeRunEntryCommand))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.Getenv("HOME")
	}
	app := &App{Paths: paths.Resolve(os.Getenv, home)}
	return finish(opts, startClaudeThroughEntry(args[0], args[1:], readClaudeRunMark(os.Getenv), os.Getenv, app.isKaeManagedHomeOverride))
}

// startClaudeThroughEntry starts the real claude in place of the entry in
// entryDir. Under an active mark it merges the run's managed login into the
// arguments' --settings, points the credential variable at it, leaves
// CLAUDE_CONFIG_DIR out as a claude child of the run has it, and starts the
// executable the run resolved; otherwise it starts the first other claude on
// the mark's PATH with the arguments unchanged and without the mark. It returns
// only when it cannot start claude.
func startClaudeThroughEntry(entryDir string, args []string, mark claudeRunMark, getenv func(string) string, kaeHome func(string) bool) error {
	depth, _ := strconv.Atoi(mark.depth)
	if depth >= claudeRunEntryMaxDepth {
		return errf(constants.ExitUnsafeRefused,
			"kae's claude entry was reached %d times in one chain of processes: a claude on PATH starts claude by name again, which would never end; start the real claude by its path", depth)
	}
	env := []string{claudeRunEntryDepthEnv + "=" + strconv.Itoa(depth+1), "PATH=" + mark.path}
	real := ""
	if mark.active() {
		configKey := isolationEnvVar(constants.ToolClaude)
		if home := getenv(configKey); home != "" && kaeHome(home) {
			return errf(constants.ExitUnsafeRefused,
				"%s names kae's Claude home %s, which keeps its own login, so kae will not run it on the login of the kae run -s around it; leave that directory or unset %s, then start claude again",
				configKey, home, configKey)
		}
		merged, err := withClaudeLoginSettings(args, mark.login)
		if err != nil {
			return err
		}
		args = merged
		env = append(env, configKey, credentialEnvVar(constants.ToolClaude)+"="+mark.login,
			constants.EnvKaeClaudeRunLogin+"="+mark.login, constants.EnvKaeClaudeRunExecutable+"="+mark.executable,
			constants.EnvKaeClaudeRunPID+"="+mark.pid)
		if claudeRunEntryTarget(mark.executable, entryDir) {
			real = mark.executable
		}
	} else {
		env = append(env, constants.EnvKaeClaudeRunLogin, constants.EnvKaeClaudeRunExecutable, constants.EnvKaeClaudeRunPID)
	}
	if real == "" {
		real = lookClaudeOutside(mark.path, entryDir)
	}
	if real == "" {
		return errf(constants.ExitUnsupported, "could not find the Claude executable")
	}
	err := execClaude(real, append([]string{real}, args...), runner.Environ(env...))
	return l10n.Errorf("run %s: %w", real, err)
}
