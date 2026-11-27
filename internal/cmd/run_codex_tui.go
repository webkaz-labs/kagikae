package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	codexTUIReference   = ".kae-app-server"
	codexExecutorURLEnv = "CODEX_EXEC_SERVER_URL"
)

func (app *App) runCodexTUI(ctx context.Context, opts commonOpts, target runTarget, lifecycle []*lock.Lock, launch codexTUILaunch) int {
	cwd, err := os.Getwd()
	if err != nil {
		return finish(opts, err)
	}
	socket, env, client, err := app.connectCodexTUI(ctx, target, launch.binary, launch.terminal, launch.passEnv)
	if err != nil {
		return finish(opts, err)
	}
	defer client.Release()

	scope := app.codexConnectionScope(target.Account)
	if launch.terminal {
		clientEnv, executorEnv := codexTUITerminalEnvs(env, launch.passEnv)
		argv, stop, err := launch.connectTerminal(ctx, socket, cwd, scope, executorEnv)
		if err != nil {
			return finish(opts, err)
		}
		defer stop()
		return launchSharedConfigChild(ctx, opts, clientEnv, append(lifecycle, client), argv)
	}

	attachCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	argv, err := launch.attach(attachCtx, socket, cwd)
	cancel()
	if err != nil {
		return finish(opts, err)
	}
	locks := append(lifecycle, client)
	return launchSharedConfigChild(runner.WithCodexConnection(ctx, scope, constants.RunConnectionShared, "", locks...),
		opts, env, locks, argv)
}

func (launch codexTUILaunch) connectTerminal(ctx context.Context, socket, cwd string, scope runner.CodexConnectionScope, env []string) ([]string, func(), error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, nil, err
	}
	roots := make([]string, 0, len(launch.addDirs))
	for _, dir := range launch.addDirs {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, nil, errf(constants.ExitUsage, "could not resolve a Codex additional writable directory").
				withReason(constants.RunReasonUnsupportedOption)
		}
		if !slices.Contains(roots, resolved) {
			roots = append(roots, resolved)
		}
	}
	config := runner.CodexTerminalConfig{
		Socket: socket, Directory: cwd, Model: launch.model, Effort: launch.effort,
		AutoReview: launch.autoReview, WritableRoots: roots,
		ResumeID: launch.resumeID, LockDir: scope.LockDir, ConnectionScope: scope,
	}
	local, stop, err := runner.StartCodexTerminal(ctx, launch.binary, env, config)
	if err != nil {
		return nil, nil, errf(constants.ExitUnsupported, "could not start the terminal-local Codex connection")
	}
	argv := append([]string{launch.binary, "--remote", "unix://" + local}, launch.clientOpts...)
	if launch.resumeID != "" {
		argv = append(argv, "resume", launch.resumeID)
	}
	return append(argv, launch.prompt...), stop, nil
}

func (app *App) connectCodexTUI(ctx context.Context, target runTarget, binary string, terminal bool, passEnv []string) (string, []string, *lock.Lock, error) {
	if err := checkCodexProjectSettings(ctx); err != nil {
		return "", nil, nil, err
	}
	setup := "codex-tui-setup-" + target.Account
	clients := "codex-tui-clients-" + target.Account
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	gate, err := waitCodexTUISetup(ctx, app.Paths.LocksDir(), setup)
	if err != nil {
		return "", nil, nil, err
	}
	defer gate.Release()
	client, err := lock.AcquireShared(app.Paths.LocksDir(), clients)
	if err != nil {
		return "", nil, nil, err
	}
	socket, env, err := app.openCodexTUI(ctx, target, binary, setup, clients, terminal, passEnv)
	if err != nil {
		client.Release()
		return "", nil, nil, err
	}
	return socket, env, client, nil
}

func waitCodexTUISetup(ctx context.Context, lockDir, name string) (*lock.Lock, error) {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		gate, err := lock.Acquire(lockDir, name)
		if !errors.Is(err, lock.ErrBusy) {
			return gate, err
		}
		select {
		case <-ctx.Done():
			return nil, errf(constants.ExitLockBusy, "the Codex shared app-server is still starting or stopping; retry shortly")
		case <-ticker.C:
		}
	}
}

func (app *App) openCodexTUI(ctx context.Context, target runTarget, binary, setup, clients string, terminal bool, passEnv []string) (string, []string, error) {
	lease, err := lock.Acquire(app.Paths.LocksDir(), "codex-shared-run-"+target.Account)
	if errors.Is(err, lock.ErrBusy) {
		home, readErr := filepath.EvalSymlinks(app.codexSharedRunHome(target.Account))
		if readErr == nil {
			socket, socketErr := readCodexTUISocket(home)
			if socketErr == nil && codexTUIReady(ctx, socket) {
				if err := checkCodexTUIConnection(home, socket, binary, terminal, passEnv); err != nil {
					return "", nil, err
				}
				settings, resolveErr := filepath.EvalSymlinks(filepath.Join(home, codexSharedConfigFile))
				if resolveErr == nil {
					if err := checkCodexSharedSettings(ctx, settings); err != nil {
						return "", nil, err
					}
				} else if !errors.Is(resolveErr, fs.ErrNotExist) {
					return "", nil, resolveErr
				}
				if err := app.checkCodexSharedAuth(ctx, target.Account, home, false); err != nil {
					return "", nil, err
				}
				return socket, codexTUIEnv(home, target), nil
			}
		}
		connections, _ := runner.ObserveCodexConnections(app.codexConnectionScope(target.Account), 0)
		if slices.ContainsFunc(connections, func(c runner.CodexConnection) bool { return c.Route == constants.RunConnectionDirect }) {
			return "", nil, codexConnectionModeError(constants.RunConnectionDirect)
		}
		return "", nil, errf(constants.ExitLockBusy, "another Codex shared-config run is using %s; retry after it exits", target.Account)
	}
	if err != nil {
		return "", nil, err
	}
	defer lease.Close()

	if err := ensureCodexTUIStopped(app.codexSharedRunHome(target.Account)); err != nil {
		return "", nil, err
	}
	home, err := app.prepareCodexSharedRun(ctx, target.Account)
	if err != nil {
		return "", nil, err
	}
	env := codexTUIEnv(home, target)
	if terminal {
		if _, err := os.Lstat(filepath.Join(home, "environments.toml")); !errors.Is(err, fs.ErrNotExist) {
			return "", nil, errf(constants.ExitUnsupported, "terminal-local Codex cannot use a private environments.toml override").
				withReason(constants.RunReasonUnsupportedOption)
		}
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return "", nil, err
	}
	defer func() {
		for _, held := range lifecycle {
			held.Close()
		}
	}()

	dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
	if err != nil {
		return "", nil, err
	}
	socket := filepath.Join(dir, "app.sock")
	ref := filepath.Join(home, codexTUIReference)
	if err := os.Remove(ref); err != nil && !errors.Is(err, fs.ErrNotExist) {
		_ = os.Remove(dir)
		return "", nil, err
	}
	value := socket + "\n" + codexTUIEnvKey(socket, binary, terminal, passEnv) + "\n" + codexTUIRoute(terminal)
	if err := os.WriteFile(ref, []byte(value), 0o600); err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	serverEnv := codexTUIServerEnv(env, terminal, passEnv)
	done, err := runner.StartCodexTUIGuard(ctx, serverEnv, append([]*lock.Lock{lease}, lifecycle...), binary, socket, app.Paths.LocksDir(), setup, clients)
	if err != nil {
		_ = os.Remove(ref)
		_ = os.Remove(dir)
		return "", nil, err
	}
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if codexTUIReady(ctx, socket) {
			return socket, env, nil
		}
		select {
		case <-ctx.Done():
			return "", nil, errf(constants.ExitUnsupported, "the Codex shared app-server did not become ready")
		case <-done:
			return "", nil, errf(constants.ExitUnsupported, "the Codex shared app-server could not start")
		case <-ticker.C:
		}
	}
}

func codexTUIEnv(home string, target runTarget) []string {
	return []string{isolationEnvVar(constants.ToolCodex) + "=" + home, runAccountEnv([]runTarget{target})}
}

func codexTUITerminalEnvs(env, passEnv []string) (client, executor []string) {
	client = append(slices.Clone(env), passEnv...)
	executor = slices.Clone(client)
	for _, key := range passEnv {
		if value, found := os.LookupEnv(key); found {
			executor = append(executor, key+"="+value)
		}
	}
	return client, executor
}

func codexTUIServerEnv(env []string, terminal bool, passEnv []string) []string {
	serverEnv := slices.Clone(env)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if codexTUIServerUnset(key, terminal, passEnv) {
			serverEnv = append(serverEnv, key)
		}
	}
	if terminal {
		// Codex includes registered executors in its default selection, even
		// after those executors exit. Relay turns select an executor explicitly.
		serverEnv = append(serverEnv, codexExecutorURLEnv+"=none")
	}
	return serverEnv
}

func codexTUIServerUnset(key string, terminal bool, passEnv []string) bool {
	return key == "CODEX_THREAD_ID" || codexTerminalEnv(key, terminal) || (terminal && slices.Contains(passEnv, key))
}

func codexTUIEnvKey(socket, binary string, terminal bool, passEnv []string) string {
	entries := os.Environ()
	slices.Sort(entries)
	h := sha256.New()
	_, _ = h.Write([]byte(socket + "\x00" + binary + "\x00"))
	if terminal {
		_, _ = h.Write([]byte("terminal-local-v2\x00"))
	}
	for _, entry := range entries {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "PWD", "OLDPWD", "SHLVL", "_", "TERM", "TERM_PROGRAM", "COLORTERM",
			"CODEX_HOME", "CODEX_THREAD_ID", constants.EnvKaeAccount:
			continue
		}
		if !codexTUIServerUnset(key, terminal, passEnv) {
			_, _ = h.Write([]byte(entry + "\x00"))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func codexTerminalEnv(key string, terminal bool) bool {
	switch key {
	case "HERDR_BIN_PATH", "HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH",
		"HERDR_TAB_ID", "HERDR_WORKSPACE_ID", "HERDR_SESSION",
		"ORCA_ENVIRONMENT", "ORCA_TERMINAL_HANDLE", codexExecutorURLEnv:
		return terminal
	default:
		return strings.HasPrefix(key, "HC_") || strings.HasPrefix(key, "_HC_")
	}
}

func codexTUIRoute(terminal bool) string {
	if terminal {
		return constants.RunConnectionTerminalLocal
	}
	return constants.RunConnectionShared
}

func checkCodexTUIConnection(home, socket, binary string, terminal bool, passEnv []string) error {
	key, mode, err := readCodexTUIConnection(home)
	if err == nil && (mode == constants.RunConnectionTerminalLocal || mode == constants.RunConnectionShared) &&
		mode != codexTUIRoute(terminal) {
		return codexConnectionModeError(mode)
	}
	if err != nil || key != codexTUIEnvKey(socket, binary, terminal, passEnv) {
		return errf(constants.ExitLockBusy, "the Codex shared app-server uses a different launch environment").
			withReason(constants.RunReasonLaunchEnvironmentMismatch)
	}
	return nil
}

func readCodexTUIConnection(home string) (key, mode string, err error) {
	ref, err := os.ReadFile(filepath.Join(home, codexTUIReference))
	_, details, _ := strings.Cut(string(ref), "\n")
	key, mode, _ = strings.Cut(details, "\n")
	return key, mode, err
}

func ensureCodexTUIStopped(home string) error {
	socket, err := readCodexTUIDir(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && recoverCodexTUIDir(socket) {
		return nil
	}
	return errf(constants.ExitLockBusy, "the previous Codex shared app-server has not finished cleanup")
}

// A dead guard can leave its credential writer running. Only retire its socket
// directory when the recorded writer is gone. An unknown PID stays fenced.
func recoverCodexTUIDir(socket string) bool {
	dir := filepath.Dir(socket)
	pidPath := filepath.Join(dir, runner.CodexTUIProcessFile)
	info, err := codexSharedEntry(pidPath, false, true)
	if err != nil || info.Size() > 11 {
		return false
	}
	raw, err := os.ReadFile(pidPath)
	pid, parseErr := strconv.Atoi(string(raw))
	if err != nil || parseErr != nil || pid <= 1 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil || slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		return entry.Name() != runner.CodexTUIProcessFile && entry.Name() != filepath.Base(socket)
	}) {
		return false
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return os.Remove(pidPath) == nil && os.Remove(dir) == nil
}

func readCodexTUIDir(home string) (string, error) {
	ref := filepath.Join(home, codexTUIReference)
	info, err := codexSharedEntry(ref, false, true)
	if err != nil {
		return "", err
	}
	if info.Size() > int64(104+1+2*sha256.Size+1+len(constants.RunConnectionTerminalLocal)) {
		return "", fs.ErrInvalid
	}
	raw, err := os.ReadFile(ref)
	if err != nil {
		return "", err
	}
	socket, _, _ := strings.Cut(string(raw), "\n")
	dir := filepath.Dir(socket)
	if filepath.Dir(dir) != "/tmp" || !strings.HasPrefix(filepath.Base(dir), "kae-codex-tui-") || filepath.Base(socket) != "app.sock" {
		return "", fs.ErrInvalid
	}
	dirInfo, err := codexSharedEntry(dir, true, false)
	if err != nil {
		return "", err
	}
	if dirInfo.Mode().Perm() != 0o700 {
		return "", fs.ErrPermission
	}
	return socket, nil
}

func readCodexTUISocket(home string) (string, error) {
	socket, err := readCodexTUIDir(home)
	if err != nil {
		return "", err
	}
	// Codex publishes a symlink to the protected, short Unix socket path.
	peer, err := filepath.EvalSymlinks(socket)
	if err != nil {
		return "", err
	}
	peerDir, err := codexSharedEntry(filepath.Dir(peer), true, false)
	if err != nil {
		return "", err
	}
	socketInfo, err := os.Lstat(peer)
	if err != nil {
		return "", err
	}
	owner, ok := socketInfo.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() || socketInfo.Mode()&os.ModeSocket == 0 || peerDir.Mode().Perm() != 0o700 {
		return "", fs.ErrPermission
	}
	return socket, nil
}

func codexTUIReady(ctx context.Context, socket string) bool {
	dialer := net.Dialer{Timeout: 200 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
