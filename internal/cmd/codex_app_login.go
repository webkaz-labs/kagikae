package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// codexAppSource is the login an account's ChatGPT app gets, or a Codex on a
// login copy (run_codex_copy.go): the account's login that lasts longest,
// without its refresh token.
type codexAppSource struct {
	payload []byte
	login   codex.AppLogin
	saved   []byte // the saved login as it is, for codexLoginRenewal
}

// codexAppLoginSource picks the copy for name among the saved login, the login
// of the account's shared-config runs and the one in the user's own Codex home.
// The saved login says whose login it must be, so another account's login in
// either store is never used. The error for an expired login comes with saved.
func (app *App) codexAppLoginSource(ctx context.Context, name string) (codexAppSource, error) {
	ad := codex.Codex{}
	capture, err := app.readSharedCodexCapture(ctx, name)
	if err != nil {
		return codexAppSource{}, err
	}
	saved, ok := ad.ReadAppLogin(capture)
	if !ok {
		// Only a new capture replaces the saved login; a re-login of the
		// shared-config store does not.
		st, stateErr := app.loadState()
		route := app.loginRoute(constants.ToolCodex, stateErr == nil && st.Active[constants.ToolCodex] == name)
		return codexAppSource{}, errf(constants.ExitUnsupported,
			"kae has no saved ChatGPT login for codex/%s that it can copy: it needs one that Codex keeps in auth.json; %s", name, accountLoginRemedy(constants.ToolCodex, name, route))
	}
	newest, expires := capture, saved.Expires
	consider := func(payload []byte) {
		if login, ok := ad.ReadAppLogin(payload); ok && login.Principal.Same(saved.Principal) && login.Expires.After(expires) {
			newest, expires = payload, login.Expires
		}
	}
	var shared quotaSourceFile
	if data, err := filepath.EvalSymlinks(app.Paths.DataDir); err == nil {
		if payload, err := shared.read(ctx, filepath.Join(app.codexSharedHomeAt(data, name), codexSharedAuthFile), true); err == nil {
			consider(payload)
		}
	}
	if payload, current := app.readCodexSharedSourceLogin(ctx); payload != nil && current() {
		consider(payload)
	}
	if err := ctx.Err(); err != nil {
		return codexAppSource{}, err
	}
	if !app.Now().Before(expires) {
		return codexAppSource{saved: capture}, errf(constants.ExitAuthMissing,
			"The saved login for codex/%s has expired. To renew it, %s, then retry.", name, app.codexAppReloginStep(name, app.codexLoginRenewal(ctx, name, capture)))
	}
	payload, login, ok := ad.AppLoginCopy(newest)
	if !ok {
		return codexAppSource{}, errf(constants.ExitError, "kae could not make the login copy for codex/%s", name)
	}
	return codexAppSource{payload: payload, login: login, saved: capture}, nil
}

// codexAppReloginStep is how codex/name gets a new login that its app can use, as a
// clause. It names only commands that lead there in the state renewal. Whether the
// login watch can renew that login is codexApprovedLoginRenewable.
func (app *App) codexAppReloginStep(name string, renewal managedCodexRenewal) message {
	switch renewal {
	case managedCodexRenewalDirect, managedCodexRenewalApproval:
		return msgf("run kae relogin codex %s", name)
	case managedCodexRenewalNoStore:
		// Codex may refresh the copy it starts with, and then kae can no longer
		// tell that it came from the saved login. When the saved login has expired and
		// the ordinary one is newer, kae run stops with exit 3 and makes the store
		// without a login; the approval then fills it.
		return msgf("run kae run codex %s, quit Codex, %s", name, app.codexApprovalStep(name))
	case managedCodexRenewalUnverified:
		return app.codexApprovalStep(name)
	}
	// A login saved anew leaves the store out of it.
	st, err := app.loadState()
	argv, _ := accountLogin(constants.ToolCodex, name, app.loginRoute(constants.ToolCodex, err == nil && st.Active[constants.ToolCodex] == name))
	return msgf("run %s", strings.Join(argv, " "))
}

// codexApprovalStep is the re-login of an existing shared-config store that does
// not depend on the login in it. Without a Chrome profile for the account it is the
// device code, as for kae relogin codex.
func (app *App) codexApprovalStep(name string) message {
	if app.codexReloginLacksChrome(name) {
		return msgf("run kae relogin codex %s --device-code", name)
	}
	return msgf("run kae relogin codex %s --browser-login prepare, then kae relogin codex %s --browser-login apply", name, name)
}

// codexAppAuth is one reading of an app home's auth.json. expires is set for a
// copy only.
type codexAppAuth struct {
	kind    codexCopyHome
	file    quotaSourceFile
	state   constants.AppLogin
	login   codex.AppLogin
	expires time.Time
}

// codexCopyHome is a kind of home that gets login copies: how kae reads the copy it
// wrote there, and its refusals.
type codexCopyHome struct {
	read    func(payload []byte) (codex.AppLogin, bool)
	own     func(name string) *cmdError
	changed func(name string) *cmdError
}

var codexAppCopyHome = codexCopyHome{
	read: codex.Codex{}.ReadAppLogin,
	own:  errCodexAppOwnLogin,
	changed: func(name string) *cmdError {
		return errf(constants.ExitLockBusy, "The login of ChatGPT for codex/%s changed while kae was replacing it, so kae left it unchanged. Retry.", name)
	},
}

// readCodexAppAuth is readAuth for an app home.
func readCodexAppAuth(ctx context.Context, root *os.Root, home string, owner *codex.OfficialQuotaPrincipal, now time.Time) codexAppAuth {
	return codexAppCopyHome.readAuth(ctx, root, home, owner, now)
}

// readAuth says whose login the home holds. Anything but a login of the shape kae
// writes there is the home's own, a file kae cannot read included, so nothing is
// written over it. owner, when known, must match too.
func (kind codexCopyHome) readAuth(ctx context.Context, root *os.Root, home string, owner *codex.OfficialQuotaPrincipal, now time.Time) codexAppAuth {
	auth := codexAppAuth{kind: kind}
	opened, err := auth.file.openInRoot(ctx, root, filepath.Join(home, codexSharedAuthFile), true, false)
	payload, err := auth.file.readOpened(ctx, opened, err)
	if errors.Is(err, fs.ErrNotExist) {
		auth.state = constants.AppLoginMissing
		return auth
	}
	login, ok := kind.read(payload)
	if err != nil || !ok || login.Renewable || owner != nil && !login.Principal.Same(*owner) {
		auth.state = constants.AppLoginOwn
		return auth
	}
	auth.login, auth.expires, auth.state = login, login.Expires, constants.AppLoginCopy
	if !now.Before(login.Expires) {
		auth.state = constants.AppLoginExpired
	}
	return auth
}

func errCodexAppOwnLogin(name string) *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"ChatGPT for codex/%s has its own login. kae left it unchanged. Quit that app, then run kae app rm codex %s to start over.", name, name)
}

// write is what kae does to the login auth read, given source: it replaces a
// copy that source outlasts, and refuses the app's own login. A home with no
// login is kept as it is when create is false: the app was signed out, and only
// kae app open signs it in again.
func (auth codexAppAuth) write(name string, source codexAppSource, create bool) (constants.AppLoginWrite, error) {
	switch {
	case auth.state == constants.AppLoginOwn:
		return "", auth.kind.own(name)
	case auth.state == constants.AppLoginMissing && create:
		return constants.AppLoginCreated, nil
	case auth.state != constants.AppLoginMissing && source.login.Expires.After(auth.expires):
		return constants.AppLoginReplaced, nil
	}
	return constants.AppLoginKept, nil
}

// writeCodexAppLogin is writeCodexLoginCopy for an app home.
func (app *App) writeCodexAppLogin(ctx context.Context, name, home string, source codexAppSource, create bool) (constants.AppLoginWrite, error) {
	done, _, err := app.writeCodexLoginCopy(ctx, codexAppCopyHome, name, home, source, create)
	return done, err
}

// writeCodexLoginCopy carries out codexAppAuth.write for one home. The caller
// holds the lock kae writes that home under; the write takes Codex's own two
// locks and replaces only the file read here. It returns the end of the copy that is
// there now, if any.
func (app *App) writeCodexLoginCopy(ctx context.Context, kind codexCopyHome, name, home string, source codexAppSource, create bool) (constants.AppLoginWrite, time.Time, error) {
	root, err := openCodexRoot(home)
	if err != nil {
		return "", time.Time{}, err
	}
	defer root.Close()
	auth := kind.readAuth(ctx, root, home, &source.login.Principal, app.Now())
	done, err := auth.write(name, source, create)
	if err != nil || done == constants.AppLoginKept {
		return done, auth.expires, err
	}
	err = writeManagedCodexCredentialAt(ctx, root, &auth.file, source.payload, func() error {
		if app.beforeCodexAppLoginCommitForTest != nil {
			app.beforeCodexAppLoginCommitForTest()
		}
		return ctx.Err()
	})
	switch {
	case err == nil:
		return done, source.login.Expires, nil
	case errors.Is(err, fs.ErrExist), errors.Is(err, errPreservationCredentialChanged), errors.Is(err, errPreservationMappingChanged):
		return "", time.Time{}, kind.changed(name)
	}
	return "", time.Time{}, err
}
