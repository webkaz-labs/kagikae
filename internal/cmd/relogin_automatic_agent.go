package cmd

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	automaticReloginLabel       = "com.webkaz-labs.kagikae.login-maintenance"
	automaticClaudeLabel        = "com.webkaz-labs.kagikae.login-maintenance.claude"
	automaticLaunchctl          = "/bin/launchctl"
	automaticLaunchctlNoService = 113
	automaticAgentTimeout       = 3 * time.Second
	automaticAgentUnverified    = "<!-- kagikae: registration unverified -->\n"
	automaticAgentPlistMaxBytes = 4096
)

type automaticReloginAgent struct {
	home     string
	path     string
	domain   string
	label    string
	command  string
	lockName string
	interval time.Duration
}

type automaticAgentBinding struct {
	kae      string
	toolPath string
}

func newAutomaticReloginAgent(home string) automaticReloginAgent {
	return newReloginAgent(home, automaticReloginLabel, automaticReloginServiceCommand, reloginWatchLock, 0)
}

func newAutomaticClaudeAgent(home string) automaticReloginAgent {
	return newReloginAgent(home, automaticClaudeLabel, automaticClaudeServiceCommand, automaticClaudeWatchLock, reloginWatchInterval)
}

func newReloginAgent(home, label, command, lockName string, interval time.Duration) automaticReloginAgent {
	return automaticReloginAgent{
		home: home, path: filepath.Join(home, "Library", "LaunchAgents", label+".plist"),
		domain: fmt.Sprintf("gui/%d", os.Geteuid()),
		label:  label, command: command, lockName: lockName, interval: interval,
	}
}

func (a automaticReloginAgent) arguments(binding automaticAgentBinding) []string {
	return []string{binding.kae, a.command, binding.toolPath}
}

func (a automaticReloginAgent) plist(binding automaticAgentBinding) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key>`)
	writeString := func(value string) {
		b.WriteString("<string>")
		_ = xml.EscapeText(&b, []byte(value))
		b.WriteString("</string>")
	}
	writeString(a.label)
	b.WriteString("\n<key>ProgramArguments</key><array>")
	for _, arg := range a.arguments(binding) {
		writeString(arg)
	}
	b.WriteString("</array>\n<key>WorkingDirectory</key>")
	writeString(a.home)
	b.WriteString(`
<key>EnvironmentVariables</key><dict>
<key>HOME</key>`)
	writeString(a.home)
	b.WriteString(`
<key>PATH</key><string>` + automaticReloginSystemPath + `</string>
</dict>
`)
	if a.interval > 0 {
		b.WriteString("<key>StartInterval</key><integer>")
		b.WriteString(strconv.FormatInt(int64(a.interval/time.Second), 10))
		b.WriteString("</integer>\n")
	} else {
		b.WriteString(`<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>60</integer>
`)
	}
	b.WriteString("</dict></plist>\n")
	return b.Bytes()
}

func (a automaticReloginAgent) read() (automaticAgentBinding, error) {
	binding, verified, err := a.readBinding()
	if err == nil && !verified {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	return binding, err
}

func (a automaticReloginAgent) readBinding() (automaticAgentBinding, bool, error) {
	var binding automaticAgentBinding
	dir := filepath.Dir(a.path)
	if !trustedAutomaticDirectory(dir, false) {
		if _, err := os.Lstat(a.path); errors.Is(err, os.ErrNotExist) {
			return binding, false, os.ErrNotExist
		}
		return binding, false, errUnsafeAutomaticAgent()
	}
	info, err := os.Lstat(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return binding, false, os.ErrNotExist
	}
	if err != nil || info.Mode() != 0o600 || info.Size() > automaticAgentPlistMaxBytes {
		return binding, false, errUnsafeAutomaticAgent()
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return binding, false, errUnsafeAutomaticAgent()
	}
	data, err := os.ReadFile(a.path)
	if err != nil || len(data) > automaticAgentPlistMaxBytes {
		return binding, false, errUnsafeAutomaticAgent()
	}
	staged := a.interval > 0 && bytes.HasSuffix(data, []byte(automaticAgentUnverified))
	if staged {
		data = bytes.TrimSuffix(data, []byte(automaticAgentUnverified))
	}
	binding, err = a.parse(data)
	return binding, !staged && err == nil, err
}

func (a automaticReloginAgent) parse(data []byte) (automaticAgentBinding, error) {
	var document struct {
		Args []string `xml:"dict>array>string"`
	}
	if xml.Unmarshal(data, &document) != nil || len(document.Args) != 3 {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	binding := automaticAgentBinding{kae: document.Args[0], toolPath: document.Args[2]}
	if !automaticReloginPath(binding.kae) || !automaticReloginPath(binding.toolPath) || !bytes.Equal(data, a.plist(binding)) {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	return binding, nil
}

func errUnsafeAutomaticAgent() error {
	return errf(constants.ExitUnsafeRefused, "Could not verify the automatic login maintenance job.")
}

var errAutomaticJobBindingMissing = errUnsafeAutomaticAgent()

func (a automaticReloginAgent) prepare(ctx context.Context, app *App) (automaticAgentBinding, error) {
	old, err := a.read()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return old, err
	}
	replacing := err == nil
	executable, err := os.Executable()
	kae := resolveAutomaticExecutable(executable, false)
	if err != nil || kae == "" {
		return automaticAgentBinding{}, errf(constants.ExitUnsupported, "Automatic login maintenance requires an installed kae executable in a trusted location.")
	}
	codex := app.automaticToolExecutable(ctx, constants.ToolCodex)
	if codex == "" {
		return automaticAgentBinding{}, errf(constants.ExitUnsupported, "Automatic login maintenance requires an installed Codex executable in a trusted location.")
	}
	binding := automaticAgentBinding{kae: kae, toolPath: codex}
	return binding, a.replaceBinding(ctx, app, binding, old, replacing)
}

// automaticToolSystemDirs are the stable system install directories that
// enable and the worker search after PATH and ~/.local/bin.
var automaticToolSystemDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

func (app *App) automaticToolExecutable(ctx context.Context, tool string) string {
	return automaticToolIn(ctx, app.Env.LookPath, app.Env.Home, callerDir(), tool)
}

// automaticToolIn returns the first trusted executable for tool on PATH, in
// ~/.local/bin or in automaticToolSystemDirs, else the one behind a mise shim:
// the shim on PATH, or the one in mise's default shim directory, resolved from
// dir with mise which by a trusted mise from the same places. A shim or mise
// itself never counts.
func automaticToolIn(ctx context.Context, lookPath func(string) (string, error), home, dir, tool string) string {
	for _, candidate := range automaticToolCandidates(lookPath, home, tool) {
		if resolved := resolveAutomaticToolExecutable(candidate); resolved != "" {
			return resolved
		}
	}
	shim, err := lookPath(tool)
	if err != nil || !filepath.IsAbs(shim) || filepath.Base(filepath.Dir(shim)) != "shims" {
		shim = filepath.Join(home, ".local", "share", "mise", "shims", tool)
	}
	if _, err := os.Stat(shim); err != nil {
		return ""
	}
	for _, candidate := range automaticToolCandidates(lookPath, home, "mise") {
		mise := resolveAutomaticExecutable(candidate, true)
		if mise == "" {
			continue
		}
		direct, err := resolveMiseShim(ctx, dir, shim, mise, tool)
		if err != nil {
			return ""
		}
		// A mise that is not the shim's dispatcher returns the shim itself.
		if resolved := resolveAutomaticToolExecutable(direct); resolved != "" {
			return resolved
		}
	}
	return ""
}

// automaticToolCandidates are the places enable and the worker look for name,
// in order: PATH, ~/.local/bin and automaticToolSystemDirs. Each still goes
// through the trust check.
func automaticToolCandidates(lookPath func(string) (string, error), home, name string) []string {
	path, _ := lookPath(name)
	candidates := []string{path, filepath.Join(home, ".local", "bin", name)}
	for _, dir := range automaticToolSystemDirs {
		candidates = append(candidates, filepath.Join(dir, name))
	}
	return candidates
}

// automaticToolNow returns the executable a job registered with binding
// uses now, seen from the caller. It searches again where enable searches, with
// the same trust check, and falls back to the registered path while that still
// passes. It returns "" when kae itself is no longer trusted or no executable
// passes. A job goes on once its tool is back; only a missing kae needs enable.
func automaticToolNow(ctx context.Context, lookPath func(string) (string, error), home, tool string, binding automaticAgentBinding) string {
	return automaticToolNowFrom(ctx, lookPath, home, callerDir(), tool, binding)
}

// automaticJobToolNow is automaticToolNow seen from the job, whose PATH is the
// system path and whose directory is home. A caller with another PATH can find
// a tool that the job misses.
func automaticJobToolNow(ctx context.Context, home, tool string, binding automaticAgentBinding) string {
	return automaticToolNowFrom(ctx, automaticJobLookPath, home, home, tool, binding)
}

// automaticJobTool is automaticJobToolNow, and whether the job misses its tool: it
// finds none now, or recorded that it found none and has not cleared that. The
// record says nothing about a job that launchd does not have.
func (app *App) automaticJobTool(ctx context.Context, tool string, binding automaticAgentBinding) (found string, missed bool) {
	found = automaticJobToolNow(ctx, app.Env.Home, tool, binding)
	return found, found == "" || app.readAutomaticChecks(ctx, tool).JobStoppedReason != ""
}

func automaticToolNowFrom(ctx context.Context, lookPath func(string) (string, error), home, dir, tool string, binding automaticAgentBinding) string {
	if !automaticKaeCurrent(binding) {
		return ""
	}
	if found := automaticToolIn(ctx, lookPath, home, dir, tool); found != "" {
		return found
	}
	if binding.toolPath != "" && resolveAutomaticToolExecutable(binding.toolPath) == binding.toolPath {
		return binding.toolPath
	}
	return ""
}

func automaticJobLookPath(name string) (string, error) {
	for _, dir := range filepath.SplitList(automaticReloginSystemPath) {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, nil
		}
	}
	return "", os.ErrNotExist
}

// automaticToolElsewhere returns the executable the caller finds for a job that
// misses its tool. Registered instead of binding's, it lets the job go on. ""
// means that there is none or that binding already names it.
func (app *App) automaticToolElsewhere(ctx context.Context, tool string, binding automaticAgentBinding) string {
	found := automaticToolNow(ctx, app.Env.LookPath, app.Env.Home, tool, binding)
	if found == binding.toolPath {
		return ""
	}
	return found
}

// automaticKaeCurrent reports whether the registered kae still passes the trust
// check.
func automaticKaeCurrent(binding automaticAgentBinding) bool {
	return binding.kae != "" && resolveAutomaticExecutable(binding.kae, false) == binding.kae
}

// automaticToolCurrent reports whether path, an executable automaticToolNow
// returned, still passes the trust check.
func automaticToolCurrent(path string) bool {
	return path != "" && resolveAutomaticExecutable(path, true) == path
}

func resolveAutomaticToolExecutable(candidate string) string {
	resolved := resolveAutomaticExecutable(candidate, true)
	if filepath.Base(filepath.Dir(candidate)) == "shims" ||
		filepath.Base(filepath.Dir(resolved)) == "shims" || filepath.Base(resolved) == "mise" {
		return ""
	}
	return resolved
}

// replaceBinding makes binding the registered one, over old when replacing. It
// unloads the job of old under the job's own lock, which a pass holds and a
// waiting worker does not. A scheduled job's plist stays unverified until
// confirm.
func (a automaticReloginAgent) replaceBinding(ctx context.Context, app *App, binding, old automaticAgentBinding, replacing bool) error {
	if replacing && old == binding {
		return nil
	}
	if replacing {
		held, err := app.acquireNamedLock(a.lockName, reloginWatchBusy)
		if exitOf(err) == constants.ExitLockBusy {
			return errf(constants.ExitLockBusy, "Automatic login maintenance is using a different installation. Disable it, then enable it again after it stops.")
		}
		if err != nil {
			return err
		}
		defer held.Release()
	}
	return a.swapBinding(ctx, binding, old, replacing)
}

// swapBinding is replaceBinding for a caller that holds the job's lock.
func (a automaticReloginAgent) swapBinding(ctx context.Context, binding, old automaticAgentBinding, replacing bool) error {
	if err := a.ensurePlistDirectory(); err != nil {
		return err
	}
	if replacing && old != binding {
		if err := a.unload(ctx, old); err != nil {
			return err
		}
	}
	return a.writePlist(binding, replacing, a.interval > 0)
}

// confirm registers the job of binding, unless launchd has it already, and
// marks its plist verified once launchd shows it.
func (a automaticReloginAgent) confirm(ctx context.Context, binding automaticAgentBinding, registered bool) (running bool, reason constants.ReloginAutomaticReason, err error) {
	if !registered {
		if err := startAutomaticAgent(ctx, "bootstrap", a.domain, a.path); err != nil {
			return false, constants.ReloginAutomaticJobStartFailed, err
		}
	}
	running, reason = claudeAutomaticRegistration(ctx, a, binding)
	if reason != "" {
		return running, reason, errf(constants.ExitError, "Could not verify the automatic login maintenance job.")
	}
	if err := a.writePlist(binding, true, false); err != nil {
		return false, constants.ReloginAutomaticJobUnverified, err
	}
	return running, "", nil
}

func (a automaticReloginAgent) writePlist(binding automaticAgentBinding, replacing, stage bool) error {
	data := a.plist(binding)
	if stage {
		data = append(data, automaticAgentUnverified...)
	}
	if a.interval > 0 && len(data) > automaticAgentPlistMaxBytes {
		return errUnsafeAutomaticAgent()
	}
	if stage {
		if err := a.ensurePlistDirectory(); err != nil {
			return err
		}
	}
	write := patch.WriteFileAtomicNew
	if replacing {
		write = patch.WriteFileAtomic
	}
	if err := write(a.path, data, 0o600); err != nil {
		return errUnsafeAutomaticAgent()
	}
	return nil
}

func (a automaticReloginAgent) ensurePlistDirectory() error {
	dir := filepath.Dir(a.path)
	if !trustedAutomaticDirectory(filepath.Dir(dir), false) {
		return errUnsafeAutomaticAgent()
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return errUnsafeAutomaticAgent()
	}
	if !trustedAutomaticDirectory(dir, false) {
		return errUnsafeAutomaticAgent()
	}
	return nil
}

func resolveAutomaticExecutable(path string, allowHomebrew bool) string {
	if !automaticReloginPath(path) || !trustedAutomaticDirectory(filepath.Dir(path), allowHomebrew) {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !trustedAutomaticDirectory(filepath.Dir(resolved), allowHomebrew) || !codexManagedExecutable(resolved) {
		return ""
	}
	return resolved
}

func trustedAutomaticDirectory(dir string, allowHomebrew bool) bool {
	if !automaticReloginPath(dir) {
		return false
	}
	for {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&0o002 != 0 {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
			return false
		}
		if info.Mode()&0o020 != 0 && (!allowHomebrew || !automaticReloginHomebrewAdminDirectory(dir, stat.Gid)) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
}

func automaticReloginHomebrewAdminDirectory(dir string, gid uint32) bool {
	const macOSAdminGroup = 80
	return gid == macOSAdminGroup &&
		(dir == "/opt/homebrew" || strings.HasPrefix(dir, "/opt/homebrew/") ||
			dir == "/usr/local" || strings.HasPrefix(dir, "/usr/local/"))
}

func (a automaticReloginAgent) loaded(ctx context.Context, binding automaticAgentBinding) (running bool, err error) {
	return a.inspectRegistration(ctx, binding, a.interval)
}

func (a automaticReloginAgent) inspectRegistration(ctx context.Context, binding automaticAgentBinding, interval time.Duration) (running bool, err error) {
	out, err := a.registration(ctx)
	if err != nil {
		return false, err
	}
	return a.checkRegistration(out, binding, interval)
}

// checkRegistration verifies that out, a registration read, is the job of
// binding, and reports whether it runs.
func (a automaticReloginAgent) checkRegistration(out string, binding automaticAgentBinding, interval time.Duration) (running bool, err error) {
	var owned, program, readingArgs bool
	schedule := interval == 0
	intervalLine := fmt.Sprintf("\trun interval = %d seconds", interval/time.Second)
	var args []string
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case line == "\tpath = "+a.path:
			owned = true
		case line == "\tprogram = "+binding.kae:
			program = true
		case line == "\tstate = running":
			running = true
		case line == intervalLine:
			schedule = true
		case line == "\targuments = {":
			readingArgs = true
		case readingArgs && line == "\t}":
			readingArgs = false
		case readingArgs:
			args = append(args, strings.TrimPrefix(line, "\t\t"))
		}
	}
	if !owned || !program || !schedule || !slices.Equal(args, a.arguments(binding)) {
		return false, errUnsafeAutomaticAgent()
	}
	return running, nil
}

func (a automaticReloginAgent) registration(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	out, stderr, code := runner.Run(ctx, runner.Command(runner.SystemDir, automaticLaunchctl, "print", a.domain+"/"+a.label))
	if ctx.Err() == nil && code == automaticLaunchctlNoService && strings.Contains(stderr, "Could not find service") {
		return "", os.ErrNotExist
	}
	if ctx.Err() != nil || code != 0 {
		return "", errUnsafeAutomaticAgent()
	}
	return out, nil
}

func (a automaticReloginAgent) requireAbsentRegistration(ctx context.Context) error {
	_, err := a.registration(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errAutomaticJobBindingMissing
}

func (a automaticReloginAgent) start(ctx context.Context, binding automaticAgentBinding) error {
	running, err := a.loaded(ctx, binding)
	if running {
		return nil
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return startAutomaticAgent(ctx, "bootstrap", a.domain, a.path)
	case err != nil:
		return err
	}
	return startAutomaticAgent(ctx, "kickstart", a.domain+"/"+a.label)
}

func startAutomaticAgent(ctx context.Context, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	if _, _, code := runner.Run(ctx, runner.Command(runner.SystemDir, automaticLaunchctl, args...)); code == 0 {
		return nil
	}
	return errf(constants.ExitError, "Could not start automatic login maintenance in the macOS user session.")
}

func (a automaticReloginAgent) unload(ctx context.Context, binding automaticAgentBinding) error {
	if _, err := a.inspectRegistration(ctx, binding, 0); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	if _, _, code := runner.Run(ctx, runner.Command(runner.SystemDir, automaticLaunchctl, "bootout", a.domain+"/"+a.label)); code != 0 {
		return errUnsafeAutomaticAgent()
	}
	return nil
}

func (a automaticReloginAgent) retire(ctx context.Context, app *App) error {
	binding, _, err := a.readBinding()
	if errors.Is(err, os.ErrNotExist) {
		if a.interval > 0 {
			return a.requireAbsentRegistration(ctx)
		}
		return nil
	}
	if err != nil {
		return err
	}
	held, err := app.acquireNamedLock(a.lockName, reloginWatchBusy)
	if exitOf(err) == constants.ExitLockBusy && a.interval == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	defer held.Release()
	if err := a.unload(ctx, binding); err != nil {
		return err
	}
	if err := os.Remove(a.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errUnsafeAutomaticAgent()
	}
	return nil
}
