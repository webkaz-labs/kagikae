package cmd

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

var hasInitializedCodexQuotaServer = runner.HasInitializedCodexAppServer

type codexQuotaRoute struct {
	account, socket, credential, selected string
	generation, mode                      string
	client                                *lock.Lock
	standaloneDir                         fs.FileInfo
}

func codexQuotaServerUnverified() *cmdError {
	return errf(constants.ExitUnsupported, "could not verify the Codex app-server for the selected credential store").
		withReason(constants.QuotaCodexServerUnverified)
}

func (app *App) managedCodexQuotaRoute(ctx context.Context, ad codex.Codex) (codexQuotaRoute, error) {
	return app.codexQuotaRouteForHome(ctx, ad, ad.UsageHome(app.Env), "")
}

func (app *App) codexQuotaRouteForHome(ctx context.Context, ad codex.Codex, selected, managedAccount string) (route codexQuotaRoute, err error) {
	exclusiveUnknown := errf(constants.ExitUnsupported, "could not establish exclusive access to the selected Codex credential store").
		withReason(constants.QuotaCodexExclusivityUnverified)
	serverUnknown := codexQuotaServerUnverified()
	if !filepath.IsAbs(selected) || !filepath.IsAbs(app.Env.Home) {
		return route, exclusiveUnknown
	}

	lexicalAccount := app.codexQuotaManagedAccount(app.Paths.DataDir, filepath.Clean(selected))
	home, err := filepath.EvalSymlinks(selected)
	if err != nil {
		return route, serverUnknown
	}
	homeInfo, err := os.Lstat(home)
	if err != nil || !homeInfo.IsDir() {
		return route, serverUnknown
	}
	root, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return route, serverUnknown
	}
	if root != "" {
		route.account = app.codexQuotaManagedAccount(root, home)
	}
	if lexicalAccount != "" && route.account != lexicalAccount || managedAccount != "" && route.account != managedAccount {
		return route, serverUnknown
	}
	if codexQuotaResidentWriter(ad, home) {
		return route, serverUnknown
	}
	if route.account == "" {
		// EvalSymlinks can preserve an alternate spelling of the same
		// directory on a case-insensitive volume. It cannot select a lease.
		label := filepath.Base(filepath.Dir(home))
		if config.ValidFileName(label) && strings.EqualFold(filepath.Base(home), ".shared-run") {
			managed, err := os.Stat(app.codexSharedRunHome(label))
			if err != nil && !errors.Is(err, fs.ErrNotExist) || managed != nil && os.SameFile(managed, homeInfo) {
				return route, serverUnknown
			}
		}
		route.selected = home
		route.standaloneDir = homeInfo
		return route, nil
	}

	setup, err := lock.Acquire(app.Paths.LocksDir(), "codex-tui-setup-"+route.account)
	if err != nil {
		return route, serverUnknown
	}
	defer setup.Release()

	lease, err := lock.Acquire(app.Paths.LocksDir(), "codex-shared-run-"+route.account)
	if err == nil {
		lease.Release()
		// A failed guard can leave a writer and its reference behind after the
		// lease is released. Never clean up or launch during a quota read.
		if _, err := os.Lstat(filepath.Join(home, codexTUIReference)); !errors.Is(err, fs.ErrNotExist) {
			return route, serverUnknown
		}
		return route, exclusiveUnknown
	}
	if !errors.Is(err, lock.ErrBusy) {
		return route, serverUnknown
	}
	client, err := lock.AcquireShared(app.Paths.LocksDir(), "codex-tui-clients-"+route.account)
	if err != nil {
		return route, serverUnknown
	}
	route.client = client
	defer func() {
		if err != nil {
			client.Release()
		}
	}()

	info, err := codexSharedEntry(home, true, false)
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		return route, serverUnknown
	}
	ref, err := readCodexTUIReference(ctx, home)
	if err != nil || (ref.mode != constants.RunConnectionShared && ref.mode != constants.RunConnectionTerminalLocal) ||
		validateCodexTUISocket(ref.socket) != nil {
		return route, serverUnknown
	}
	socket, mode := ref.socket, ref.mode
	dir, err := filepath.EvalSymlinks(filepath.Dir(socket))
	if err != nil {
		return route, serverUnknown
	}
	var process quotaSourceFile
	record, err := process.read(ctx, filepath.Join(dir, runner.CodexTUIProcessFile), true)
	if err != nil || len(record) > 11 {
		return route, serverUnknown
	}
	pid, err := strconv.Atoi(string(record))
	if err != nil || pid <= 1 {
		return route, serverUnknown
	}

	generation := runner.CodexAppServerGeneration(socket, pid)
	initialized, err := hasInitializedCodexQuotaServer(app.codexConnectionScope(route.account), generation, mode)
	if err != nil || generation == "" || !initialized {
		return route, serverUnknown
	}

	env := app.Env
	getenv := env.Getenv
	env.Getenv = func(name string) string {
		if name == isolationEnvVar(constants.ToolCodex) {
			return selected
		}
		return getenv(name)
	}
	spec, err := ad.LocalFileCredentialSpec(env, func(path string) ([]byte, error) {
		if _, err := os.Lstat(path); err != nil {
			return nil, err
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fs.ErrInvalid
		}
		var source quotaSourceFile
		content, err := source.read(ctx, resolved, false)
		if err != nil || !codexSharedSettingsAllowed(content) {
			return nil, fs.ErrInvalid
		}
		return content, nil
	})
	if err != nil || ctx.Err() != nil {
		return route, serverUnknown
	}
	route.socket = socket
	if filepath.Clean(filepath.Dir(spec.Target)) != filepath.Clean(selected) {
		return route, serverUnknown
	}
	route.credential = filepath.Join(home, filepath.Base(spec.Target))
	route.generation = generation
	route.mode = mode
	route.selected = selected
	return route, nil
}

func (app *App) codexQuotaManagedAccount(root, home string) string {
	label := filepath.Base(filepath.Dir(home))
	if !config.ValidFileName(label) {
		return ""
	}
	relative, err := filepath.Rel(app.Paths.DataDir, app.codexSharedRunHome(label))
	if err != nil || filepath.Join(root, relative) != home {
		return ""
	}
	return label
}

func codexQuotaResidentWriter(ad codex.Codex, home string) bool {
	// An upstream control path can indicate a writer without attesting its store.
	env := adapter.Env{Getenv: func(name string) string {
		if name == isolationEnvVar(constants.ToolCodex) {
			return home
		}
		return ""
	}}
	_, err := os.Lstat(ad.ResidentDaemon(env).Socket)
	return !errors.Is(err, fs.ErrNotExist)
}

func (route codexQuotaRoute) standaloneCurrent(ad codex.Codex) bool {
	home, err := filepath.EvalSymlinks(route.selected)
	if err != nil || home != route.selected {
		return false
	}
	info, err := os.Lstat(home)
	return err == nil && os.SameFile(info, route.standaloneDir) && !codexQuotaResidentWriter(ad, home)
}

func (route codexQuotaRoute) matches(ctx context.Context, ad codex.Codex, principal codex.OfficialQuotaPrincipal) bool {
	stored, ok := route.storedPrincipal(ctx, ad)
	return ok && stored.Same(principal)
}

func (route codexQuotaRoute) storedPrincipal(ctx context.Context, ad codex.Codex) (codex.OfficialQuotaPrincipal, bool) {
	home, err := filepath.EvalSymlinks(route.selected)
	if err != nil || home != filepath.Dir(route.credential) {
		return codex.OfficialQuotaPrincipal{}, false
	}
	if codexQuotaResidentWriter(ad, home) {
		return codex.OfficialQuotaPrincipal{}, false
	}
	var file quotaSourceFile
	payload, err := file.read(ctx, route.credential, true)
	if err != nil {
		return codex.OfficialQuotaPrincipal{}, false
	}
	return ad.CapturedQuotaPrincipal(payload)
}

func (app *App) codexQuotaDialer(generation string) wsrpc.Dialer {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := app.unixDialer()(ctx, network, address)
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
