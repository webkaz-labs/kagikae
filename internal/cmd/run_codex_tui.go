package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

const codexTUIReference = runner.CodexTUIReferenceFile

var (
	hasInitializedCodexServer = runner.HasInitializedCodexAppServer
	startCodexTerminal        = runner.StartCodexTerminal
)

func (app *App) runCodexTUI(ctx context.Context, opts commonOpts, target runTarget, lifecycle []*lock.Lock, launch codexTUILaunch, child []string) int {
	cwd, err := cwdAbs()
	if err != nil {
		return finish(opts, err)
	}
	var roots []string
	if launch.terminal {
		cwd, roots, err = launch.terminalPaths(cwd)
		if err != nil {
			return finish(opts, err)
		}
	}
	startup := ctx
	stopStartup := ctx.Err
	if launch.browserLogin != nil || launch.resumeID != "" {
		startup, stopStartup = codexStartupSignalContext(ctx)
	}
	defer stopStartup()
	if opts.Format != formatJSON && term.IsTerminal(int(os.Stderr.Fd())) {
		launch.startupNote = func(note message) { noteMessage(note) }
	}
	socket, env, client, err := app.connectCodexTUI(startup, target, launch)
	if startup.Err() != nil && (err == nil || errors.Is(err, startup.Err())) {
		client.Release()
		return finish(opts, codexStartupInterrupted(startup, constants.CodexStartupSetup))
	}
	if codexLoginInUse(err) && !launch.required {
		if stopStartup() != nil {
			return finish(opts, codexStartupInterrupted(startup, constants.CodexStartupSetup))
		}
		return app.runCodexOnCopy(ctx, opts, target, lifecycle, child, err)
	}
	if err != nil {
		return finish(opts, err)
	}
	defer client.Release()

	scope := app.codexConnectionScope(target.Account)
	if launch.terminal {
		home, err := filepath.EvalSymlinks(app.codexSharedRunHome(target.Account))
		strict := opts.switchRecord != ""
		if strict && (err != nil || !app.originalCodexRecord(startup, opts, target.Account, home)) {
			return finish(opts, switchHistoryError())
		}
		if err == nil && codexRunResumeAction(startup, opts, launch.binary, home, env) == constants.ResumeActionCopy {
			if strict {
				return finish(opts, switchHistoryError())
			}
			app.noteResumeInCopy()
			launch.fork = true
		}
		clientEnv, executorEnv := codexTUITerminalEnvs(ctx, env, launch.passEnv)
		argv, stop, err := launch.connectTerminal(startup, socket, cwd, roots, scope, executorEnv, strict)
		if err != nil {
			return finish(opts, codexStartupAttachError(startup, err))
		}
		if err := codexStartupBeforeClient(startup, stopStartup); err != nil {
			stop()
			return finish(opts, err)
		}
		code := launchSharedConfigChild(ctx, opts, constants.ToolCodex, clientEnv, append(lifecycle, client), argv)
		if confirmed := stop(); code == 0 && strict && !confirmed {
			return finish(opts, switchHistoryError())
		}
		return code
	}

	attachCtx, cancel := context.WithTimeout(startup, 20*time.Second)
	defer cancel()
	argv, generation, err := launch.attach(attachCtx, socket, cwd)
	if err != nil {
		return finish(opts, codexStartupAttachError(attachCtx, err))
	}
	cancel()
	if err := codexStartupBeforeClient(startup, stopStartup); err != nil {
		return finish(opts, err)
	}
	locks := append(lifecycle, client)
	return launchSharedConfigChild(runner.WithInitializedCodexSharedConnection(ctx, scope, generation, locks...),
		opts, constants.ToolCodex, env, locks, argv)
}

func codexStartupAttachError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return codexStartupInterrupted(ctx, constants.CodexStartupAttach)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return codexStartupFailed(constants.RunReasonCodexStartupTimeout, constants.CodexStartupAttach, nil, 0, runner.CodexTUIStartupDiagnosticUnknown)
	}
	failure := errf(exitOf(err), "%w Stage was %s.", err, codexStartupPhase(constants.CodexStartupAttach)).
		withReason(constants.RunReasonCodexStartupFailed)
	failure.codexStartup = &codexStartupFailure{Stage: constants.CodexStartupAttach}
	return failure
}

func codexStartupBeforeClient(ctx context.Context, stop func() error) error {
	if stop() != nil {
		return codexStartupInterrupted(ctx, constants.CodexStartupAttach)
	}
	return nil
}

func codexStartupSignalContext(parent context.Context) (context.Context, func() error) {
	ctx, cancel := context.WithCancelCause(parent)
	received := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(received, syscall.SIGINT, syscall.SIGTERM)
	stopSignals := sync.OnceFunc(func() { signal.Stop(received) })
	go func() {
		defer close(done)
		if sig, ok := <-received; ok {
			stopSignals()
			cancel(errf(128+int(sig.(syscall.Signal)), "relogin cancelled"))
		}
	}()
	return ctx, sync.OnceValue(func() error {
		stopSignals()
		close(received)
		<-done
		err := ctx.Err()
		cancel(nil)
		return err
	})
}

func (launch codexTUILaunch) terminalPaths(cwd string) (string, []string, error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", nil, err
	}
	roots := make([]string, 0, len(launch.addDirs))
	for _, dir := range launch.addDirs {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", nil, errf(constants.ExitUsage, "could not resolve a Codex additional writable directory").
				withReason(constants.RunReasonUnsupportedOption)
		}
		if !slices.Contains(roots, resolved) {
			roots = append(roots, resolved)
		}
	}
	return cwd, roots, nil
}

func (launch codexTUILaunch) connectTerminal(ctx context.Context, socket, cwd string, roots []string, scope runner.CodexConnectionScope, env []string, requireController bool) ([]string, func() bool, error) {
	config := runner.CodexTerminalConfig{
		Socket: socket, Directory: cwd, Model: launch.model, Effort: launch.effort,
		AutoReview: launch.autoReview, WritableRoots: roots,
		ResumeID: launch.resumeID, Fork: launch.fork, LockDir: scope.LockDir, ConnectionScope: scope,
		RequireController: requireController,
	}
	local, stop, err := startCodexTerminal(ctx, launch.binary, env, config)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		return nil, nil, errf(constants.ExitUnsupported, "could not start the terminal-local Codex connection")
	}
	argv := append([]string{launch.binary, "--remote", "unix://" + local}, launch.clientOpts...)
	return slices.Concat(argv, launch.threadCommand(), launch.prompt), stop, nil
}

// threadCommand is the subcommand of the client for the thread it opens, if any.
func (launch codexTUILaunch) threadCommand() []string {
	switch {
	case launch.resumeID == "":
		return nil
	case launch.fork:
		return []string{codexForkCommand, launch.resumeID}
	}
	return []string{codexResumeCommand, launch.resumeID}
}

func (app *App) connectCodexTUI(ctx context.Context, target runTarget, launch codexTUILaunch) (string, []string, *lock.Lock, error) {
	if err := checkCodexProjectSettings(ctx); err != nil {
		return "", nil, nil, err
	}
	setup := "codex-tui-setup-" + target.Account
	clients := "codex-tui-clients-" + target.Account
	setupCtx, cancel := context.WithTimeout(ctx, codexTUISetupWait)
	gate, err := waitCodexTUISetup(setupCtx, app.Paths.LocksDir(), setup, newCodexSetupProgress(launch.startupNote))
	cancel()
	if err != nil {
		return "", nil, nil, err
	}
	defer gate.Release()
	client, err := lock.AcquireShared(app.Paths.LocksDir(), clients)
	if err != nil {
		return "", nil, nil, err
	}
	socket, env, err := app.openCodexTUI(ctx, target, setup, clients, launch, gate)
	if err != nil {
		client.Release()
		return "", nil, nil, err
	}
	return socket, env, client, nil
}

// codexTUISetupWait outlasts a previous server's stop, which holds the setup
// lock, with room for its cleanup.
const codexTUISetupWait = runner.CodexTUIStopGrace + 15*time.Second

func waitCodexTUISetup(ctx context.Context, lockDir, name string, progress *codexStartupProgress) (*lock.Lock, error) {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		gate, err := lock.Acquire(lockDir, name)
		if !errors.Is(err, lock.ErrBusy) {
			return gate, err
		}
		select {
		case <-ctx.Done():
			result := codexStartupInterrupted(ctx, constants.CodexStartupSetup)
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				result.exit = constants.ExitLockBusy
			}
			return nil, result
		case now := <-ticker.C:
			progress.tick(now)
		}
	}
}

func (app *App) openCodexTUI(ctx context.Context, target runTarget, setup, clients string, launch codexTUILaunch, gate *lock.Lock) (string, []string, error) {
	binary, terminal, passEnv := launch.binary, launch.terminal, launch.passEnv
	lease, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName(target.Account))
	if errors.Is(err, lock.ErrBusy) {
		home, readErr := filepath.EvalSymlinks(app.codexSharedRunHome(target.Account))
		if readErr == nil {
			socket, socketErr := readCodexTUIDir(home)
			if socketErr == nil && (validateCodexTUISocket(socket) == nil || codexTUIEngineRunning(socket)) {
				if err := checkCodexTUIConnection(home, socket, binary, terminal, passEnv); err != nil {
					return "", nil, err
				}
				gate.Release()
				progress := newCodexStartupProgress(launch.startupNote)
				if err := waitCodexTUIReady(ctx, socket, nil, progress); err != nil {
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
				if err := app.checkLinkedCodexSharedInstructions(home); err != nil {
					return "", nil, err
				}
				if err := app.checkCodexSharedAuth(ctx, target.Account, home, nil); err != nil {
					return "", nil, err
				}
				return socket, codexTUIEnv(home, target), nil
			}
		}
		connections, _ := runner.ObserveCodexConnections(app.codexConnectionScope(target.Account), 0)
		if slices.ContainsFunc(connections, func(c runner.CodexConnection) bool { return c.Route == constants.RunConnectionDirect }) {
			return "", nil, codexConnectionModeError(constants.RunConnectionDirect)
		}
		return "", nil, errCodexLoginInUse(target.Account)
	}
	if err != nil {
		return "", nil, err
	}
	defer lease.Close()
	fence, err := app.lockCodexStoreFence(ctx, target.Account)
	if err != nil {
		return "", nil, err
	}
	defer fence.lease.Close()
	defer fence.close()
	home, err := app.prepareCodexSharedRun(ctx, target.Account, launch, fence)
	if err != nil {
		return "", nil, err
	}
	if !fence.current(ctx) {
		return "", nil, codexLaunchFenceError(ctx)
	}
	env := codexTUIEnv(home, target)
	if terminal {
		if _, err := fence.homeRoot.Lstat(codexEnvironmentsFile); !errors.Is(err, fs.ErrNotExist) {
			return "", nil, codexEnvironmentsError()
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
	var key string
	if terminal {
		manifest := codexTUITerminalManifest(socket, binary, passEnv)
		key = codexTUIHash(manifest)
		if err := patch.WriteFileAtomicRoot(fence.homeRoot, codexTUIEnvReference, []byte(manifest), 0o600); err != nil {
			_ = os.Remove(dir)
			return "", nil, err
		}
	} else {
		key = codexTUIEnvKey(socket, binary)
	}
	value := socket + "\n" + key + "\n" + codexTUIRoute(terminal)
	if err := patch.WriteFileAtomicNewRoot(fence.homeRoot, codexTUIReference, []byte(value), 0o600); err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	refFile, err := fence.homeRoot.OpenFile(codexTUIReference, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	defer refFile.Close()
	cleanup := func() {
		defer os.Remove(dir)
		created, createdErr := refFile.Stat()
		buf := make([]byte, len(value)+1)
		n, readErr := refFile.ReadAt(buf, 0)
		current, currentErr := fence.homeRoot.Lstat(codexTUIReference)
		if createdErr == nil && currentErr == nil && os.SameFile(created, current) &&
			readErr == io.EOF && string(buf[:n]) == value {
			_ = fence.homeRoot.Remove(codexTUIReference)
		}
	}
	homeFile, err := fence.homeRoot.Open(".")
	if err != nil {
		cleanup()
		return "", nil, err
	}
	defer homeFile.Close()
	databases, err := app.codexRunSQLiteHome(ctx, home, home)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	serverArgs, err := codex.SQLiteHomeArgs(databases)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	queue := codexConnectionQueue{CodexHome: home, SQLiteHome: databases}
	var before string
	if terminal {
		before = queue.fingerprint()
	}
	serverEnv := codexTUIServerEnv(env, terminal, passEnv)
	leases := append(append([]*lock.Lock{lease}, lifecycle...), fence.lease)
	if !fence.current(ctx) {
		cleanup()
		return "", nil, codexLaunchFenceError(ctx)
	}
	progress := newCodexStartupProgress(launch.startupNote)
	guard, err := runner.StartCodexTUIGuard(ctx, serverEnv, leases, homeFile, refFile, binary, socket, app.Paths.LocksDir(), setup, clients, serverArgs...)
	if err != nil {
		cleanup()
		if ctx.Err() != nil {
			return "", nil, codexStartupInterrupted(ctx, constants.CodexStartupLaunch)
		}
		diagnostic := runner.CodexTUIStartupDiagnosticUnknown
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			diagnostic = runner.CodexTUIStartupDiagnosticExecutable
		}
		return "", nil, codexStartupFailed(constants.RunReasonCodexStartupFailed, constants.CodexStartupLaunch, nil, 0, diagnostic)
	}
	defer guard.FinishStartup()
	lease.Close()
	fence.lease.Close()
	if err := waitCodexTUIEngine(ctx, socket, guard.Startup, progress); err != nil {
		return "", nil, err
	}
	if before != "" {
		queue.record(fence.homeRoot, codexTUIEngineGeneration(ctx, socket), before)
	}
	gate.Release()
	if err := waitCodexTUIReady(ctx, socket, guard.Startup, progress); err != nil {
		return "", nil, err
	}
	return socket, env, nil
}

// A detached guard can still start after the initiating terminal cancels. Keep
// the setup lock until a compatible launch can identify the guarded engine.
func waitCodexTUIEngine(ctx context.Context, socket string, events <-chan runner.CodexTUIStartupEvent, progress *codexStartupProgress) error {
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for !codexTUIEngineRunning(socket) {
		select {
		case <-bounded.Done():
			if ctx.Err() != nil {
				return codexStartupInterrupted(ctx, constants.CodexStartupLaunch)
			}
			return codexStartupInterrupted(bounded, constants.CodexStartupLaunch)
		case event, ok := <-events:
			if err := progress.event(constants.CodexStartupLaunch, event, ok); err != nil {
				return err
			}
		case now := <-ticker.C:
			progress.tick(now)
		}
	}
	return nil
}

func waitCodexTUIReady(ctx context.Context, socket string, events <-chan runner.CodexTUIStartupEvent, progress *codexStartupProgress) error {
	ctx, cancel := context.WithTimeout(ctx, runner.CodexTUIStartupTimeout)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := validateCodexTUISocket(socket)
		if err == nil && codexTUIReady(ctx, socket) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return codexStartupFailed(constants.RunReasonCodexStartupFailed, constants.CodexStartupReady, nil, 0, runner.CodexTUIStartupDiagnosticUnknown)
		}
		if errors.Is(err, fs.ErrNotExist) && events == nil && validateCodexTUIDir(socket) != nil {
			return codexStartupFailed(constants.RunReasonCodexStartupFailed, constants.CodexStartupReady, nil, 0, runner.CodexTUIStartupDiagnosticUnknown)
		}
		select {
		case <-ctx.Done():
			return codexStartupInterrupted(ctx, constants.CodexStartupReady)
		case event, ok := <-events:
			if err := progress.event(constants.CodexStartupReady, event, ok); err != nil {
				return err
			}
		case now := <-ticker.C:
			progress.tick(now)
		}
	}
}

func codexTUIEnv(home string, target runTarget) []string {
	return append(codexOwnLoginEnv(home), runAccountEnv([]runTarget{target}))
}

// codexOwnLoginEnv points a Codex at home, where its login is its own. A shell
// started from a login copy (kae app, or kae run while the account is in use) also
// has the address that keeps a sign-out from reaching OpenAI, and with it this Codex
// would sign out without ending its login.
func codexOwnLoginEnv(home string) []string {
	env := []string{isolationEnvVar(constants.ToolCodex) + "=" + home}
	if inheritsNoRevokeURL() {
		env = append(env, codexRevokeURLEnv)
	}
	return env
}

func inheritsNoRevokeURL() bool { return os.Getenv(codexRevokeURLEnv) == codexAppNoRevokeURL }

// codexTUITerminalEnvs is the environment of a terminal-local Codex client and
// of its executor, which runs the session's commands in this terminal and so
// gets the claude entry of a run kae is inside (keepClaudeRun).
func codexTUITerminalEnvs(ctx context.Context, env, passEnv []string) (client, executor []string) {
	client = append(slices.Clone(env), passEnv...)
	executor = keepClaudeRun(ctx, slices.Clone(client), false)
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
		managed := key == "CODEX_HOME" || key == constants.EnvKaeAccount
		if (terminal && !managed && !envprofile.CodexTerminalServerEnv(key)) || codexTUIServerUnset(key, terminal, passEnv) {
			serverEnv = append(serverEnv, key)
		}
	}
	if terminal {
		// Codex includes registered executors in its default selection, even
		// after those executors exit. Relay turns select an executor explicitly.
		serverEnv = append(serverEnv, constants.CodexExecutorURLEnv+"=none")
	}
	return serverEnv
}

func codexTUIServerUnset(key string, terminal bool, passEnv []string) bool {
	return key == "CODEX_THREAD_ID" || envprofile.CodexTerminalDefaultEnv(key, terminal) || (terminal && slices.Contains(passEnv, key))
}

func codexTUIEnvKey(socket, binary string) string {
	entries := os.Environ()
	slices.Sort(entries)
	h := sha256.New()
	_, _ = h.Write([]byte(socket + "\x00" + binary + "\x00"))
	for _, entry := range entries {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "PWD", "OLDPWD", "SHLVL", "_", "TERM", "TERM_PROGRAM", "COLORTERM",
			"CODEX_HOME", "CODEX_THREAD_ID", constants.EnvKaeAccount:
			continue
		case codexRevokeURLEnv:
			if inheritsNoRevokeURL() {
				continue
			}
		}
		if !codexTUIServerUnset(key, false, nil) {
			_, _ = h.Write([]byte(entry + "\x00"))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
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
	if terminal && err == nil {
		manifest := codexTUITerminalManifest(socket, binary, passEnv)
		if key == codexTUIHash(manifest) {
			return nil
		}
		if names := codexTUIChangedEnv(home, key, manifest); len(names) > 0 {
			return errf(constants.ExitLockBusy, "the Codex shared app-server uses a different launch environment (variables: %s)", strings.Join(names, ", ")).
				withReason(constants.RunReasonLaunchEnvironmentMismatch).forCodexInUse()
		}
	} else if err == nil && key == codexTUIEnvKey(socket, binary) {
		return nil
	}
	return errf(constants.ExitLockBusy, "the Codex shared app-server uses a different launch environment").
		withReason(constants.RunReasonLaunchEnvironmentMismatch).forCodexInUse()
}

type codexTUIReferenceRecord struct {
	socket, key, mode string
}

func readCodexTUIReference(ctx context.Context, home string) (codexTUIReferenceRecord, error) {
	raw, err := readCodexPrivateRecord(ctx, filepath.Join(home, codexTUIReference), int64(codexTUIReferenceLimit))
	if err != nil {
		return codexTUIReferenceRecord{}, err
	}
	return parseCodexTUIReference(raw), nil
}

const codexTUIReferenceLimit = 104 + 1 + 2*sha256.Size + 1 + len(constants.RunConnectionTerminalLocal)

func parseCodexTUIReference(raw string) codexTUIReferenceRecord {
	socket, details, _ := strings.Cut(raw, "\n")
	key, mode, _ := strings.Cut(details, "\n")
	return codexTUIReferenceRecord{socket: socket, key: key, mode: mode}
}

func readCodexPrivateRecord(ctx context.Context, path string, limit int64) (string, error) {
	var source quotaSourceFile
	return readCodexPrivateRecordTracked(ctx, &source, path, limit)
}

func readCodexPrivateRecordTracked(ctx context.Context, source *quotaSourceFile, path string, limit int64) (string, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	file, err := source.open(ctx, filepath.Join(parent, filepath.Base(path)), true, nil, false)
	if err != nil {
		return "", err
	}
	return readOpenedCodexPrivateRecord(ctx, source, file, limit)
}

func readOpenedCodexPrivateRecord(ctx context.Context, source *quotaSourceFile, file *os.File, limit int64) (string, error) {
	defer file.Close()
	if source.file.Size > limit {
		return "", fs.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) != source.file.Size || !source.current(ctx) || ctx.Err() != nil {
		return "", fs.ErrInvalid
	}
	return string(raw), nil
}

func readCodexTUIConnection(home string) (key, mode string, err error) {
	ref, err := readCodexTUIReference(context.Background(), home)
	return ref.key, ref.mode, err
}

func ensureCodexTUIStopped(ctx context.Context, fence *codexStoreFence) error {
	if !fence.current(ctx) {
		return errCodexStoreFenceChanged()
	}
	if fence.homeRoot == nil {
		return nil
	}
	var source quotaSourceFile
	raw, err := fence.readReference(ctx, &source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		socket := parseCodexTUIReference(raw).socket
		switch err := validateCodexTUIDir(socket); {
		case err == nil:
			if source.current(ctx) && fence.current(ctx) && fence.recoverCodexTUIDir(ctx, socket) &&
				fence.removeReferenceAfterRuntimeGone(ctx, socket, &source, fence.current) {
				return nil
			}
		case errors.Is(err, fs.ErrNotExist):
			if fence.retireOrphanedReference(ctx, raw, &source, fence.current) {
				return nil
			}
		}
	}
	return errf(constants.ExitLockBusy, "the previous Codex shared app-server is not confirmed stopped; quit Codex for that account, or if none is open and this remains, restart the computer")
}

// codexTUIPIDReuseMargin keeps a small clock step between the start of a writer and the
// write of its PID from making the writer look like a later process.
const codexTUIPIDReuseMargin = 10 * time.Second

// A dead guard can leave its credential writer running. Only retire its socket
// directory when the recorded writer is gone. Either no process has its PID and
// nothing listens on the socket, as the child of a wrapper that ended would. Or a
// process that started later has the PID and none uses the socket or the home. An
// unknown PID stays fenced. A refused signal says nothing: a sandbox refuses it for
// any process.
func (f *codexStoreFence) recoverCodexTUIDir(ctx context.Context, socket string) bool {
	dir := filepath.Dir(socket)
	pidPath := filepath.Join(dir, runner.CodexTUIProcessFile)
	pid, err := readCodexTUIEnginePID(socket)
	if err != nil {
		return false
	}
	// The guard writes the file right after the writer started.
	written, err := os.Lstat(pidPath)
	if err != nil {
		return false
	}
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if codexSocketMayAnswer(ctx, socket) {
			return false
		}
	} else if !runner.ProcessIDReused(pid, written.ModTime().Add(codexTUIPIDReuseMargin)) || !f.socketUnused(ctx, socket, f.home) {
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

// codexSocketMayAnswer reports whether a process may listen on socket. Only a refused
// connection or a missing socket shows that none does; a sandbox, a full queue or the
// end of ctx shows nothing.
func codexSocketMayAnswer(ctx context.Context, socket string) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, fs.ErrNotExist)
	}
	_ = conn.Close()
	return true
}

func readCodexTUIEnginePID(socket string) (int, error) {
	pidPath := filepath.Join(filepath.Dir(socket), runner.CodexTUIProcessFile)
	info, err := codexSharedEntry(pidPath, false, true)
	if err != nil {
		return 0, err
	}
	if info.Size() > 11 {
		return 0, fs.ErrInvalid
	}
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil || pid <= 1 {
		return 0, fs.ErrInvalid
	}
	return pid, nil
}

func codexTUIEngineGeneration(ctx context.Context, socket string) string {
	record, err := readCodexPrivateRecord(ctx, filepath.Join(filepath.Dir(socket), runner.CodexTUIProcessFile), 11)
	if err != nil {
		return ""
	}
	pid, err := strconv.Atoi(record)
	if err != nil || pid <= 1 {
		return ""
	}
	return runner.CodexAppServerGeneration(socket, pid)
}

func (app *App) codexAppServerDialer(generation string) wsrpc.Dialer {
	dial := app.unixDialer()
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if generation == "" {
			return nil, fs.ErrPermission
		}
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		if runner.CodexAppServerPeerGeneration(address, conn) != generation {
			_ = conn.Close()
			return nil, fs.ErrPermission
		}
		return conn, nil
	}
}

func codexTUIEngineRunning(socket string) bool {
	pid, err := readCodexTUIEnginePID(socket)
	return err == nil && syscall.Kill(pid, 0) == nil
}

func readCodexTUIDir(home string) (string, error) {
	ref, err := readCodexTUIReference(context.Background(), home)
	if err != nil {
		return "", err
	}
	if err := validateCodexTUIDir(ref.socket); err != nil {
		return "", err
	}
	return ref.socket, nil
}

func validateCodexTUIDir(socket string) error {
	dir := filepath.Dir(socket)
	if filepath.Dir(dir) != "/tmp" || !strings.HasPrefix(filepath.Base(dir), "kae-codex-tui-") || filepath.Base(socket) != "app.sock" {
		return fs.ErrInvalid
	}
	dirInfo, err := codexSharedEntry(dir, true, false)
	if err != nil {
		return err
	}
	if dirInfo.Mode().Perm() != 0o700 {
		return fs.ErrPermission
	}
	return nil
}

func readCodexTUISocket(home string) (string, error) {
	ref, err := readCodexTUIReference(context.Background(), home)
	if err != nil {
		return "", err
	}
	if err := validateCodexTUISocket(ref.socket); err != nil {
		return "", err
	}
	return ref.socket, nil
}

func validateCodexTUISocket(socket string) error {
	if err := validateCodexTUIDir(socket); err != nil {
		return err
	}
	// Codex publishes a symlink to the protected, short Unix socket path.
	peer, err := filepath.EvalSymlinks(socket)
	if err != nil {
		return err
	}
	peerDir, err := codexSharedEntry(filepath.Dir(peer), true, false)
	if err != nil {
		return err
	}
	socketInfo, err := os.Lstat(peer)
	if err != nil {
		return err
	}
	owner, ok := socketInfo.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() || socketInfo.Mode()&os.ModeSocket == 0 || peerDir.Mode().Perm() != 0o700 {
		return fs.ErrPermission
	}
	return nil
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
