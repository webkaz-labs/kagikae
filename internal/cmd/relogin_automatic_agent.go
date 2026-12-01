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
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	automaticReloginLabel       = "com.webkaz-labs.kagikae.login-maintenance"
	automaticLaunchctl          = "/bin/launchctl"
	automaticLaunchctlNoService = 113
	automaticAgentTimeout       = 3 * time.Second
)

type automaticReloginAgent struct {
	home   string
	path   string
	domain string
}

type automaticAgentBinding struct {
	kae   string
	codex string
}

func (binding automaticAgentBinding) valid() bool {
	return binding.kae != "" && binding.codex != "" &&
		resolveAutomaticExecutable(binding.kae, false) == binding.kae &&
		resolveAutomaticExecutable(binding.codex, true) == binding.codex
}

func newAutomaticReloginAgent(home string) automaticReloginAgent {
	return automaticReloginAgent{
		home: home, path: filepath.Join(home, "Library", "LaunchAgents", automaticReloginLabel+".plist"),
		domain: fmt.Sprintf("gui/%d", os.Geteuid()),
	}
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
	writeString(automaticReloginLabel)
	b.WriteString("\n<key>ProgramArguments</key><array>")
	for _, arg := range []string{binding.kae, automaticReloginServiceCommand, binding.codex} {
		writeString(arg)
	}
	b.WriteString("</array>\n<key>WorkingDirectory</key>")
	writeString(a.home)
	b.WriteString(`
<key>EnvironmentVariables</key><dict>
<key>HOME</key>`)
	writeString(a.home)
	b.WriteString(`
<key>PATH</key><string>/usr/bin:/bin:/usr/sbin:/sbin</string>
</dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>60</integer>
</dict></plist>
`)
	return b.Bytes()
}

func (a automaticReloginAgent) read() (automaticAgentBinding, error) {
	var binding automaticAgentBinding
	dir := filepath.Dir(a.path)
	if !trustedAutomaticDirectory(dir, false) {
		if _, err := os.Lstat(a.path); errors.Is(err, os.ErrNotExist) {
			return binding, os.ErrNotExist
		}
		return binding, errUnsafeAutomaticAgent()
	}
	info, err := os.Lstat(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return binding, os.ErrNotExist
	}
	if err != nil || info.Mode() != 0o600 || info.Size() > 4096 {
		return binding, errUnsafeAutomaticAgent()
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return binding, errUnsafeAutomaticAgent()
	}
	data, err := os.ReadFile(a.path)
	if err != nil {
		return binding, errUnsafeAutomaticAgent()
	}
	return a.parse(data)
}

func (a automaticReloginAgent) parse(data []byte) (automaticAgentBinding, error) {
	var document struct {
		Args []string `xml:"dict>array>string"`
	}
	if xml.Unmarshal(data, &document) != nil || len(document.Args) != 3 {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	binding := automaticAgentBinding{kae: document.Args[0], codex: document.Args[2]}
	if !automaticReloginPath(binding.kae) || !automaticReloginPath(binding.codex) || !bytes.Equal(data, a.plist(binding)) {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	return binding, nil
}

func errUnsafeAutomaticAgent() error {
	return errf(constants.ExitUnsafeRefused, "Could not verify the automatic login maintenance job.")
}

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
	codex, _ := app.Env.LookPath(constants.ToolCodex)
	for _, candidate := range []string{codex, filepath.Join(app.Env.Home, ".local", "bin", "codex"), "/opt/homebrew/bin/codex", "/usr/local/bin/codex"} {
		codex = resolveAutomaticExecutable(candidate, true)
		if codex != "" {
			break
		}
	}
	if codex == "" {
		return automaticAgentBinding{}, errf(constants.ExitUnsupported, "Automatic login maintenance requires an installed Codex executable in a trusted location.")
	}
	binding := automaticAgentBinding{kae: kae, codex: codex}
	if replacing && old == binding {
		return old, nil
	}
	dir := filepath.Dir(a.path)
	if !trustedAutomaticDirectory(filepath.Dir(dir), false) {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	if !trustedAutomaticDirectory(dir, false) {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	if replacing {
		held, err := app.acquireNamedLock(reloginWatchLock, reloginWatchBusy)
		if exitOf(err) == constants.ExitLockBusy {
			return automaticAgentBinding{}, errf(constants.ExitLockBusy, "Automatic login maintenance is using a different installation. Disable it, then enable it again after it stops.")
		}
		if err != nil {
			return automaticAgentBinding{}, err
		}
		defer held.Release()
		if err := a.unload(ctx, old); err != nil {
			return automaticAgentBinding{}, err
		}
		if err := patch.WriteFileAtomic(a.path, a.plist(binding), 0o600); err != nil {
			return automaticAgentBinding{}, errUnsafeAutomaticAgent()
		}
	} else if err := patch.WriteFileAtomicNew(a.path, a.plist(binding), 0o600); err != nil {
		return automaticAgentBinding{}, errUnsafeAutomaticAgent()
	}
	return binding, nil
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
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	out, stderr, code := runner.Run(ctx, automaticLaunchctl, "print", a.domain+"/"+automaticReloginLabel)
	if ctx.Err() == nil && code == automaticLaunchctlNoService && strings.Contains(stderr, "Could not find service") {
		return false, os.ErrNotExist
	}
	if ctx.Err() != nil || code != 0 {
		return false, errUnsafeAutomaticAgent()
	}
	var owned, program, readingArgs bool
	var args []string
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case line == "\tpath = "+a.path:
			owned = true
		case line == "\tprogram = "+binding.kae:
			program = true
		case line == "\tstate = running":
			running = true
		case line == "\targuments = {":
			readingArgs = true
		case readingArgs && line == "\t}":
			readingArgs = false
		case readingArgs:
			args = append(args, strings.TrimPrefix(line, "\t\t"))
		}
	}
	if !owned || !program || !slices.Equal(args, []string{binding.kae, automaticReloginServiceCommand, binding.codex}) {
		return false, errUnsafeAutomaticAgent()
	}
	return running, nil
}

func (a automaticReloginAgent) start(ctx context.Context, binding automaticAgentBinding) error {
	running, err := a.loaded(ctx, binding)
	if running {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	switch {
	case errors.Is(err, os.ErrNotExist):
		if _, _, code := runner.Run(ctx, automaticLaunchctl, "bootstrap", a.domain, a.path); code == 0 {
			return nil
		}
	case err != nil:
		return err
	default:
		if _, _, code := runner.Run(ctx, automaticLaunchctl, "kickstart", a.domain+"/"+automaticReloginLabel); code == 0 {
			return nil
		}
	}
	return errf(constants.ExitError, "Could not start automatic login maintenance in the macOS user session.")
}

func (a automaticReloginAgent) unload(ctx context.Context, binding automaticAgentBinding) error {
	if _, err := a.loaded(ctx, binding); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	if _, _, code := runner.Run(ctx, automaticLaunchctl, "bootout", a.domain+"/"+automaticReloginLabel); code != 0 {
		return errUnsafeAutomaticAgent()
	}
	return nil
}

func (a automaticReloginAgent) retire(ctx context.Context, app *App) error {
	binding, err := a.read()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	held, err := app.acquireNamedLock(reloginWatchLock, reloginWatchBusy)
	if exitOf(err) == constants.ExitLockBusy {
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
