package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// A kae run whose account's shared-config login is in use runs Codex on a copy of
// that login instead (docs/CLI.md § A second Codex on one account). Whatever
// holds the login stays the only one that can renew it.

const (
	// codexRunCopyTool keeps these homes below AppsDir, so isCodexAppHome and the
	// refusals built on it cover a shell started from one.
	codexRunCopyTool = "codex-run"
	// codexWriterLocks is where Codex holds a lock per conversation it writes.
	codexWriterLocks = "thread-writer-locks"
	// codexRunCopyWait bounds the wait for another kae command that is preparing
	// the same home.
	codexRunCopyWait = 15 * time.Second
)

func codexRunCopySetupLock(account string) string   { return "codex-run-setup-" + account }
func codexRunCopyClientsLock(account string) string { return "codex-run-clients-" + account }

func (app *App) codexRunCopyHome(account string) string {
	return filepath.Join(app.Paths.AppHomeRoot(codexRunCopyTool), account)
}

func (app *App) codexRunCopyKind() codexCopyHome {
	return codexCopyHome{
		read: codex.Codex{}.ReadRunLogin,
		own: func(name string) *cmdError {
			return errf(constants.ExitUnsafeRefused,
				"the Codex home for a second codex/%s has its own login, which kae left unchanged. To sign out there, run: CODEX_HOME=%s codex logout", name, shellSingleQuote(app.codexRunCopyHome(name)))
		},
		changed: func(name string) *cmdError {
			return errf(constants.ExitLockBusy, "the login copy of codex/%s changed while kae was replacing it, so kae left it unchanged", name)
		},
	}
}

// codexRunCopySource is the login of account in the shape a Codex on a terminal
// gets.
func (app *App) codexRunCopySource(ctx context.Context, account string) (codexAppSource, error) {
	source, err := app.codexAppLoginSource(ctx, account)
	if err != nil {
		return codexAppSource{}, err
	}
	payload, ok := codex.Codex{}.RunLoginCopy(source.payload)
	if !ok {
		return codexAppSource{}, errf(constants.ExitError, "kae could not make the login copy for codex/%s", account)
	}
	source.payload = payload
	return source, nil
}

// codexRunsOnCopy reports whether child can run on a login copy. Signing in or out
// is about the login itself, and a program other than codex could do either.
func codexRunsOnCopy(child []string) bool {
	if filepath.Base(child[0]) != constants.ToolCodex {
		return false
	}
	args, _ := splitAtDashDash(child[1:])
	return !slices.Contains(args, "login") && !slices.Contains(args, "logout")
}

// runCodexOnCopy starts child on a copy of target's login. busy is the refusal the
// launch gets when there can be no copy. The caller holds the lifecycle locks,
// which keep the account from being renamed or removed.
func (app *App) runCodexOnCopy(ctx context.Context, opts commonOpts, target runTarget, lifecycle []*lock.Lock, child []string, busy error) int {
	if !codexRunsOnCopy(child) {
		return finish(opts, busy)
	}
	// The login watch replaces the copy only while someone holds this.
	client, err := lock.AcquireShared(app.Paths.LocksDir(), codexRunCopyClientsLock(target.Account))
	if err != nil {
		return finish(opts, err)
	}
	defer client.Release()
	home, source, expires, err := app.prepareCodexRunCopy(ctx, target.Account)
	if err != nil {
		if ctx.Err() == nil {
			warnf("kae could not start this Codex on a copy of the login of codex/%s: %v", target.Account, err)
		}
		return finish(opts, busy)
	}
	notef("codex/%s is already in use, so this Codex runs on a copy of its login, which works until %s.", target.Account, localMinute(expires))
	if ending, ok := app.codexRunCopyEnding(ctx, target.Account, source.saved, expires); ok {
		noteMessage(ending)
	}
	env := []string{
		isolationEnvVar(constants.ToolCodex) + "=" + home, runAccountEnv([]runTarget{target}),
		"CODEX_REVOKE_TOKEN_URL_OVERRIDE=" + codexAppNoRevokeURL,
	}
	locks := append(slices.Clone(lifecycle), client)
	ctx = runner.WithCodexConnection(runner.WithRunLocks(ctx, locks...), app.codexConnectionScope(target.Account), constants.RunConnectionDirect, "", locks...)
	return launchSharedConfigChild(ctx, opts, constants.ToolCodex, env, locks, codexChildWithoutDaemon(child))
}

// codexRunCopyEnding is what the user does about the end of a copy, when
// something is left to do.
func (app *App) codexRunCopyEnding(ctx context.Context, name string, saved []byte, expires time.Time) (message, bool) {
	switch end := app.codexLoginCopyEnd(ctx, name, saved, expires); end.state {
	case codexCopyRenewed, codexCopyRenewedSoon:
		if !app.hasRunningCodexReference(name) {
			return msgf("While the other Codex runs, only that one can renew the login. kae extends the copy after it does."), true
		}
		if end.state == codexCopyRenewedSoon {
			return msgf("Login maintenance extends the copy before it ends, if it can renew the login."), true
		}
	case codexCopyNotMaintained:
		return msgf("kae does not extend the copy, because login maintenance is off. To turn it on: kae relogin --automatic enable"), true
	case codexCopyNeedsOneRelogin:
		return msgf("Login maintenance cannot renew the login of codex/%s as it is now. To continue after that, quit every Codex of this account, %s, then start this one again.", name, end.step), true
	case codexCopyNeedsRelogin:
		return msgf("kae cannot renew the logins of codex/%s automatically. Each time one expires, quit every Codex of this account, %s, then start this one again.", name, end.step), true
	}
	return message{}, false
}

// prepareCodexRunCopy makes the home of account's copies ready and returns it with
// the end of the copy in it. Every launch of the account on a copy shares it.
func (app *App) prepareCodexRunCopy(ctx context.Context, account string) (string, codexAppSource, time.Time, error) {
	fail := func(err error) (string, codexAppSource, time.Time, error) {
		return "", codexAppSource{}, time.Time{}, err
	}
	waiting, cancel := context.WithTimeout(ctx, codexRunCopyWait)
	setup, err := waitCodexTUISetup(waiting, app.Paths.LocksDir(), codexRunCopySetupLock(account), newCodexSetupProgress(nil))
	cancel()
	if err != nil {
		return fail(err)
	}
	defer setup.Release()
	if err := checkCodexProjectSettings(ctx); err != nil {
		return fail(err)
	}
	source, err := app.codexRunCopySource(ctx, account)
	if err != nil {
		return fail(err)
	}
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return fail(err)
	}
	anchor, err := openCodexRoot(data)
	if err != nil {
		return fail(err)
	}
	defer anchor.Close()
	open := func(path string, mode codexDirMode) (*os.Root, error) {
		relative, err := filepath.Rel(data, path)
		if err != nil {
			return nil, err
		}
		root, info, err := openCodexRootDir(anchor, data, relative, mode)
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			root.Close()
			return nil, errf(constants.ExitUnsafeRefused, "unsafe Codex shared-config path: %s", path)
		}
		return root, err
	}
	home := app.codexSharedPathAt(data, app.codexRunCopyHome(account))
	root, err := open(home, createCodexDir)
	if err != nil {
		return fail(err)
	}
	defer root.Close()
	login := app.codexSharedHomeAt(data, account)
	loginRoot, err := open(login, openCodexDir)
	if err != nil {
		return fail(err)
	}
	defer loginRoot.Close()
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return fail(err)
	}
	if !codexSharedSourceSeparate(shared, home, data) {
		return fail(codexSharedSymlinkRefused(home))
	}
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		return fail(err)
	}
	defer sharedRoot.Close()
	if err := app.linkCodexSharedItems(ctx, root, home, sharedRoot, shared, codexWriterLocks); err != nil {
		return fail(err)
	}
	if err := linkCodexWriterLocks(root, home, loginRoot, login); err != nil {
		return fail(err)
	}
	kind := app.codexRunCopyKind()
	if _, err := app.writeCodexLoginCopy(ctx, kind, account, home, source, true); err != nil {
		return fail(err)
	}
	auth := kind.readAuth(ctx, root, home, &source.login.Principal, app.Now())
	if auth.state != constants.AppLoginCopy {
		return fail(kind.changed(account))
	}
	return home, source, auth.expires, nil
}

// linkCodexWriterLocks gives the copy home the writer locks of the account's other
// runs. They share the saved conversations but not the home, and Codex keeps two
// processes off one conversation only where they share these locks.
func linkCodexWriterLocks(root *os.Root, home string, loginRoot *os.Root, login string) error {
	target := filepath.Join(login, codexWriterLocks)
	if err := loginRoot.Mkdir(codexWriterLocks, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if _, err := codexSharedEntryAt(loginRoot, target, true, false); err != nil {
		return err
	}
	err := root.Symlink(target, codexWriterLocks)
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if link, err := root.Readlink(codexWriterLocks); err != nil || link != target {
		return errf(constants.ExitUnsafeRefused, "unsafe Codex shared-config path: %s", filepath.Join(home, codexWriterLocks))
	}
	return nil
}

// codexRunCopiesInUse is the accounts with a Codex that runs on a login copy now.
func (app *App) codexRunCopiesInUse() ([]string, error) {
	entries, err := os.ReadDir(app.Paths.AppHomeRoot(codexRunCopyTool))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if name := entry.Name(); config.ValidFileName(name) && lock.ExistingBusy(app.Paths.LocksDir(), codexRunCopyClientsLock(name)) {
			names = append(names, name)
		}
	}
	return names, nil
}

// replaceCodexRunCopies is replaceCodexAppLogins for the login copies that a
// Codex on a terminal uses now.
func (app *App) replaceCodexRunCopies(ctx context.Context, consented func() bool) {
	names, err := app.codexRunCopiesInUse()
	if err != nil {
		app.warnCodexAppOnce(codexRunCopyTool, msgf("kae could not check the login copies of running Codex: %v", err))
		return
	}
	for _, name := range names {
		if ctx.Err() != nil || consented != nil && !consented() {
			return
		}
		if err := app.replaceCodexRunCopy(ctx, name); err != nil && ctx.Err() == nil {
			app.warnCodexAppOnce(codexRunCopyTool+"/"+name, msgf("kae did not extend the login copy that a running codex/%s uses: %v", name, err))
		}
	}
}

func (app *App) replaceCodexRunCopy(ctx context.Context, name string) error {
	setup, err := lock.Acquire(app.Paths.LocksDir(), codexRunCopySetupLock(name))
	if errors.Is(err, lock.ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer setup.Release()
	source, err := app.codexRunCopySource(ctx, name)
	if err != nil {
		return err
	}
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return err
	}
	_, err = app.writeCodexLoginCopy(ctx, app.codexRunCopyKind(), name, app.codexSharedPathAt(data, app.codexRunCopyHome(name)), source, false)
	if exitOf(err) == constants.ExitLockBusy {
		return nil
	}
	return err
}

// removeCodexRunCopy deletes the login copy of an account whose name goes away, so
// that the name's next account does not meet it. The rest of the home stays, as
// the account's other homes do, and so does a login that is not kae's copy. The
// caller holds the lifecycle lock, so no Codex runs on the copy.
func (app *App) removeCodexRunCopy(ctx context.Context, name string) error {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return err
	}
	home := app.codexSharedPathAt(data, app.codexRunCopyHome(name))
	root, err := openCodexRoot(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	switch app.codexRunCopyKind().readAuth(ctx, root, home, nil, app.Now()).state {
	case constants.AppLoginCopy, constants.AppLoginExpired:
		return root.Remove(codexSharedAuthFile)
	}
	return nil
}
