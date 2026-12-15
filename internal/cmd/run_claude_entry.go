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
	"path/filepath"
	"slices"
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

// claudeRunMarkEnv is every variable of a run's mark but the depth, which a
// chain keeps counting whether or not a mark applies.
var claudeRunMarkEnv = []string{
	constants.EnvKaeClaudeRunLogin, constants.EnvKaeClaudeRunExecutable, constants.EnvKaeClaudeRunPID,
}

// claudeRunEntryOwner is the uid the entry directory must belong to; a test
// replaces it.
var claudeRunEntryOwner = os.Geteuid

// execClaude replaces the process with claude; a test replaces it.
var execClaude = syscall.Exec

// claudeRunMark is what a claude kae run -s left in its child's environment for
// the entry, and the PATH the entry looks for claude on. run is the run's
// process: its pid and, where kae can read it, its start time.
type claudeRunMark struct {
	login, executable, run, depth, path string
}

func readClaudeRunMark(getenv func(string) string) claudeRunMark {
	return claudeRunMark{
		login:      getenv(constants.EnvKaeClaudeRunLogin),
		executable: getenv(constants.EnvKaeClaudeRunExecutable),
		run:        getenv(constants.EnvKaeClaudeRunPID),
		depth:      getenv(claudeRunEntryDepthEnv),
		path:       getenv("PATH"),
	}
}

// claudeRunProcess is the run field of a mark for the process pid.
func claudeRunProcess(pid int) string {
	if birth, err := runner.ProcessBirth(pid); err == nil {
		return strconv.Itoa(pid) + "@" + birth
	}
	return strconv.Itoa(pid)
}

// active reports whether the mark applies: it names a login and the run that
// left it is still running, the same process when its start time was recorded,
// not a later one with its pid. A descendant that outlives the run, such as a
// terminal multiplexer's server, starts claude as if there were no run.
func (m claudeRunMark) active() bool {
	text, birth, timed := strings.Cut(m.run, "@")
	pid, err := strconv.Atoi(text)
	if m.login == "" || err != nil || pid <= 1 {
		return false
	}
	if timed {
		now, err := runner.ProcessBirth(pid)
		return err == nil && now == birth
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// empty reports whether the environment held no part of a mark and no entry
// directory on PATH.
func (m claudeRunMark) empty() bool {
	return m.login == "" && m.executable == "" && m.run == "" && m.depth == "" &&
		!strings.Contains(m.path, paths.ClaudeRunEntryDirName)
}

// environ is the mark as environment entries, with PATH.
func (m claudeRunMark) environ() []string {
	return []string{
		"PATH=" + m.path,
		constants.EnvKaeClaudeRunLogin + "=" + m.login,
		constants.EnvKaeClaudeRunExecutable + "=" + m.executable,
		constants.EnvKaeClaudeRunPID + "=" + m.run,
	}
}

// clearedClaudeRunMark is the environment entries that remove a mark.
func clearedClaudeRunMark() []string {
	return slices.Clone(claudeRunMarkEnv)
}

type claudeRunMarkKey struct{}

// withInheritedClaudeRun carries the mark kae found in its own environment, which
// leaveClaudeRunEntry removed from it.
func withInheritedClaudeRun(ctx context.Context, mark claudeRunMark) context.Context {
	return context.WithValue(ctx, claudeRunMarkKey{}, mark)
}

func inheritedClaudeRun(ctx context.Context) claudeRunMark {
	mark, _ := ctx.Value(claudeRunMarkKey{}).(claudeRunMark)
	return mark
}

// keepClaudeRun returns the environment entries of a child kae starts. When the
// launch does not point claude at a login of its own and kae runs inside the
// child of a claude kae run -s that is still running, that run's mark and PATH
// with the entry go first, so a claude the child starts by name still reaches
// the run's login; the launch's own entries come after and win.
func keepClaudeRun(ctx context.Context, env []string, pointsClaude bool) []string {
	mark := inheritedClaudeRun(ctx)
	if pointsClaude || !mark.active() {
		return env
	}
	return append(mark.environ(), env...)
}

// leaveClaudeRunEntry takes kae itself out of a run's entry: it removes the mark
// from kae's environment and the entry directory (entryDir resolves it) from
// its PATH, so a claude kae finds or starts on its own (a launch, a relogin, a
// check) is the real one and none of kae's children inherits the outer run's
// login unless keepClaudeRun hands it back. It returns the mark.
func leaveClaudeRunEntry(entryDir func() string) claudeRunMark {
	mark := readClaudeRunMark(os.Getenv)
	if mark.empty() {
		return mark
	}
	for _, key := range append(slices.Clone(claudeRunMarkEnv), claudeRunEntryDepthEnv) {
		_ = os.Unsetenv(key)
	}
	if path, changed := pathWithout(mark.path, entryDir()); changed {
		_ = os.Setenv("PATH", path)
	}
	return mark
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

// claudeRunEntryScript is the entry script for the entry directory dir that
// starts the first of kaes that exists, the last one regardless.
func claudeRunEntryScript(kaes []string, dir string) []byte {
	script := "#!/bin/sh\n" +
		"# Written by kae run -s (docs/CLI.md § kae run Semantics); kae rewrites it.\n"
	call := func(kae string) string {
		return "exec " + shellSingleQuote(kae) + " " + claudeRunEntryCommand + " " + shellSingleQuote(dir) + " \"$@\""
	}
	for _, kae := range kaes[:len(kaes)-1] {
		script += "if [ -x " + shellSingleQuote(kae) + " ]; then " + call(kae) + "; fi\n"
	}
	return []byte(script + call(kaes[len(kaes)-1]) + "\n")
}

// claudeRunEntryKae is the kae paths the entry script tries, in order: the kae
// on PATH when it is a link to this executable, a name that outlives an
// upgrade; this executable and then the kae on PATH when that is a mise shim
// mise resolves to this executable, since the shim resolves per directory and
// may reach another kae where the child starts claude; otherwise this
// executable.
func (app *App) claudeRunEntryKae(ctx context.Context) ([]string, error) {
	self, err := os.Executable()
	if err != nil || !filepath.IsAbs(self) {
		return nil, errf(constants.ExitUnsupported, "could not find the kae executable for its claude entry")
	}
	onPath, err := app.Env.LookPath("kae")
	if err != nil || !filepath.IsAbs(onPath) || onPath == self {
		return []string{self}, nil
	}
	runs, err := app.resolveMiseBinary(ctx, onPath, "kae")
	if err != nil {
		return []string{self}, nil
	}
	a, errA := os.Stat(runs)
	b, errB := os.Stat(self)
	switch {
	case errA != nil || errB != nil || !os.SameFile(a, b):
		return []string{self}, nil
	case runs != onPath:
		return []string{self, onPath}, nil
	}
	return []string{onPath}, nil
}

// ensureClaudeRunEntry makes the entry directory and its claude script. It
// sets any other mode of a directory the user owns to 0700, refuses a
// directory it cannot trust (a link, another kind of file, another owner) and
// rewrites a script whose bytes or mode differ.
func (app *App) ensureClaudeRunEntry(ctx context.Context) error {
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
	kaes, err := app.claudeRunEntryKae(ctx)
	if err != nil {
		return err
	}
	script := claudeRunEntryScript(kaes, dir)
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
		warnf("could not resolve the mise shim %s; a claude the child starts by name does not pass through kae's entry", found)
		return claudeRunEntry{}, nil
	}
	if err := app.ensureClaudeRunEntry(ctx); err != nil {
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
	mark := claudeRunMark{login: loginDir, executable: e.real, run: claudeRunProcess(pid), path: path}
	return mark.environ()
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
	app := &App{Paths: osPaths()}
	mark := readClaudeRunMark(os.Getenv)
	return finish(opts, startClaudeThroughEntry(args[0], args[1:], mark, os.Getenv, app.isKaeManagedHomeOverride))
}

// startClaudeThroughEntry starts the real claude in place of the entry in
// entryDir. Under an active mark it merges the run's managed login into the
// arguments' --settings, points the credential variable at it, gives an unset or
// empty CLAUDE_CONFIG_DIR the login's directory and starts the executable the run
// resolved; a CLAUDE_CONFIG_DIR naming another kae-owned home (kaeHome) stops it,
// since that home keeps its own login, and the login's directory or the user's
// own stays as it is. Otherwise it starts the first other claude on the mark's
// PATH with the arguments unchanged, without the mark and without a credential
// variable or CLAUDE_CONFIG_DIR that still names the mark's login. It returns only
// when it cannot start claude.
func startClaudeThroughEntry(entryDir string, args []string, mark claudeRunMark,
	getenv func(string) string, kaeHome func(string) bool,
) error {
	depth, _ := strconv.Atoi(mark.depth)
	if depth >= claudeRunEntryMaxDepth {
		return errf(constants.ExitUnsafeRefused,
			"kae's claude entry was reached %d times in one chain of processes: a claude on PATH starts claude by name again, which would never end; start the real claude by its path", depth)
	}
	active := mark.active()
	configKey := isolationEnvVar(constants.ToolClaude)
	env := clearedClaudeRunMark()
	if active {
		env = mark.environ()
	} else if mark.login != "" {
		// The run that set the login has ended: its login and directory go with its
		// mark, and a value of the user's own stays.
		for _, key := range []string{credentialEnvVar(constants.ToolClaude), configKey} {
			if getenv(key) == mark.login {
				env = append(env, key)
			}
		}
	}
	env = append(env, claudeRunEntryDepthEnv+"="+strconv.Itoa(depth+1))
	real := ""
	if active {
		switch home := getenv(configKey); {
		case home == "":
			// The run's child had the login's directory (docs/CLI.md § kae run
			// Semantics), so ~/.claude.json keeps no record of this claude.
			env = append(env, configKey+"="+mark.login)
		case home != mark.login && kaeHome(home):
			return errf(constants.ExitUnsafeRefused,
				"%s names kae's Claude home %s, which keeps its own login, so kae will not run it on the login of the kae run -s around it; leave that directory or unset %s, then start claude again",
				configKey, home, configKey)
		}
		merged, err := withClaudeLoginSettings(args, mark.login)
		if err != nil {
			return err
		}
		args = merged
		env = append(env, credentialEnvVar(constants.ToolClaude)+"="+mark.login)
		if claudeRunEntryTarget(mark.executable, entryDir) {
			real = mark.executable
		}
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
