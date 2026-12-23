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
	// codexRunCopyWait bounds the wait for another kae command that is preparing
	// the same home or the account's first shared-config run.
	codexRunCopyWait = 15 * time.Second
	// codexRunCopyClientWait bounds the retries while a login watch, which holds
	// the clients lock for an instant to see whether it is free, is in the way.
	codexRunCopyClientWait = 2 * time.Second
)

func codexRunCopySetupLock(account string) string   { return "codex-run-setup-" + account }
func codexRunCopyClientsLock(account string) string { return "codex-run-clients-" + account }

// codexRunCopyHome is the home of the account's login copies. It moves with the home of
// the login (placeCodexRunHome), for the same reason.
func (app *App) codexRunCopyHome(account string) string {
	root := app.Paths.CodexRunHomeRoot()
	if filepath.Base(app.codexSharedRunHome(account)) == codexSplitRunDir {
		root = app.Paths.CodexSplitRunHomeRoot()
	}
	return filepath.Join(root, account)
}

// resolvedCodexRunCopyHome is codexRunCopyHome below the data directory that a link
// leads to, with that directory.
func (app *App) resolvedCodexRunCopyHome(account string) (data, home string, err error) {
	if data, err = filepath.EvalSymlinks(app.Paths.DataDir); err != nil {
		return "", "", err
	}
	return data, app.codexSharedPathAt(data, app.codexRunCopyHome(account)), nil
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
	if err != nil && source.saved != nil {
		// A re-login needs the login to itself.
		return codexAppSource{}, errf(constants.ExitAuthMissing,
			"the saved login for codex/%s has expired. Quit every Codex of this account, %s, then start this one again", account, app.codexAppReloginStep(account, app.codexLoginRenewal(ctx, account, source.saved)))
	}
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
	var client *lock.Lock
	waiting, cancel := context.WithTimeout(ctx, codexRunCopyClientWait)
	defer cancel()
	err := retryWhile(waiting, lock.ErrBusy, func() (err error) {
		client, err = lock.AcquireShared(app.Paths.LocksDir(), codexRunCopyClientsLock(target.Account))
		return err
	})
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
	databases, err := app.codexRunCopySQLiteHome(ctx, target.Account, home)
	if err != nil {
		return finish(opts, err)
	}
	child, env, err := codexChildOnDatabases(codexChildWithoutDaemon(child), []string{
		isolationEnvVar(constants.ToolCodex) + "=" + home, runAccountEnv([]runTarget{target}),
		codexRevokeURLEnv + "=" + codexAppNoRevokeURL,
	}, databases)
	if err != nil {
		return finish(opts, err)
	}
	if codexRunResumeAction(ctx, opts, child[0], home, env) == constants.ResumeActionCopy {
		app.noteResumeInCopy()
		child = codexForkOf(child)
	}
	locks := append(slices.Clone(lifecycle), client)
	ctx = runner.WithCodexConnection(runner.WithRunLocks(ctx, locks...), app.codexRunCopyScope(target.Account), constants.RunConnectionDirect, "", locks...)
	return launchSharedConfigChild(ctx, opts, constants.ToolCodex, env, locks, child)
}

// codexRunCopySQLiteHome is where a Codex on home, the home of the account's copies,
// keeps its databases: where a Codex launched on the login does.
func (app *App) codexRunCopySQLiteHome(ctx context.Context, account, home string) (string, error) {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return "", err
	}
	return app.codexRunSQLiteHome(ctx, home, app.codexSharedHomeAt(data, account))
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
	defer cancel()
	setup, err := waitCodexTUISetup(waiting, app.Paths.LocksDir(), codexRunCopySetupLock(account), newCodexSetupProgress(nil))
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
	data, home, err := app.resolvedCodexRunCopyHome(account)
	if err != nil {
		return fail(err)
	}
	anchor, err := openCodexRoot(data)
	if err != nil {
		return fail(err)
	}
	defer anchor.Close()
	open := func(path string, mode codexDirMode) (*os.Root, error) {
		root, _, err := openCodexPrivateDir(anchor, data, path, mode)
		return root, err
	}
	root, err := open(home, createCodexDir)
	if err != nil {
		return fail(err)
	}
	defer root.Close()
	login := app.codexSharedHomeAt(data, account)
	// The launch that has the login creates this directory after it took the lock.
	var loginRoot *os.Root
	err = retryWhile(waiting, fs.ErrNotExist, func() (err error) {
		loginRoot, err = open(login, openCodexDir)
		return err
	})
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
	// The copy goes with the Codex that has the login, which keeps the conversations it
	// started with when the setting changes.
	if codexConversationsLinked(login, shared) {
		app = app.withCodexConversations(false)
	}
	if err := app.linkCodexRunCopy(ctx, root, home, loginRoot, login, sharedRoot, shared); err != nil {
		return fail(err)
	}
	_, expires, err := app.writeCodexLoginCopy(ctx, app.codexRunCopyKind(), account, home, source, true)
	if err != nil {
		return fail(err)
	}
	return home, source, expires, nil
}

// retryWhile calls try until it returns something else than transient or ctx ends,
// and returns the last result.
func retryWhile(ctx context.Context, transient error, try func() error) error {
	for {
		err := try()
		if !errors.Is(err, transient) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// codexRunCopiesInUse is the accounts with a Codex that runs on a login copy now.
func (app *App) codexRunCopiesInUse() ([]string, error) {
	var names []string
	for _, root := range []string{app.Paths.CodexRunHomeRoot(), app.Paths.CodexSplitRunHomeRoot()} {
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, entry := range entries {
			if name := entry.Name(); config.ValidFileName(name) && lock.ExistingBusy(app.Paths.LocksDir(), codexRunCopyClientsLock(name)) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// replaceCodexRunCopies is replaceCodexAppLogins for the login copies that a
// Codex on a terminal uses now.
func (app *App) replaceCodexRunCopies(ctx context.Context, consented func() bool) {
	names, err := app.codexRunCopiesInUse()
	if err != nil {
		app.warnCodexAppOnce(app.Paths.CodexRunHomeRoot(), msgf("kae could not check the login copies of running Codex: %v", err))
		return
	}
	for _, name := range names {
		if ctx.Err() != nil || consented != nil && !consented() {
			return
		}
		if err := app.replaceCodexRunCopy(ctx, name); err != nil && ctx.Err() == nil {
			app.warnCodexAppOnce(app.codexRunCopyHome(name), msgf("kae did not extend the login copy that a running codex/%s uses: %v", name, err))
		}
	}
}

func (app *App) replaceCodexRunCopy(ctx context.Context, name string) error {
	setup, err := lock.Acquire(app.Paths.LocksDir(), codexRunCopySetupLock(name))
	if err != nil {
		return exceptBusy(err)
	}
	defer setup.Release()
	source, err := app.codexRunCopySource(ctx, name)
	if err != nil {
		return err
	}
	_, home, err := app.resolvedCodexRunCopyHome(name)
	if err != nil {
		return err
	}
	_, _, err = app.writeCodexLoginCopy(ctx, app.codexRunCopyKind(), name, home, source, false)
	return exceptBusy(err)
}

// removeCodexRunCopy deletes the login copy of an account whose name goes away, so
// that the name's next account does not meet it. The rest of the home stays, as
// the account's other homes do, and so does a login that is not kae's copy. The
// caller holds the lifecycle lock, so no Codex runs on the copy.
func (app *App) removeCodexRunCopy(ctx context.Context, name string) error {
	_, home, err := app.resolvedCodexRunCopyHome(name)
	if err != nil {
		return err
	}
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
