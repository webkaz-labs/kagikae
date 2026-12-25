package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
)

const (
	claudeInPlaceWriteLimit = 6 * time.Second
	// claudeInPlaceLimit bounds the write, the wait for its second to end and the
	// reads after it, which run to their end when the caller's context ends.
	claudeInPlaceLimit = 20 * time.Second
)

// signedOutClaudeLogin is the selected managed login whose Keychain item Claude Code
// emptied, as read at revision. An approved login may replace it in place
// (docs/CREDENTIAL-RULES.md § Moving an approved login into a signed-out one).
type signedOutClaudeLogin struct {
	account, loginHome string
	generation         guardedSourceRoot
	service, user      string
	workspace          string
	revision           keychain.LoginItemRevision
}

type claudeInPlaceResult uint8

const (
	// claudeInPlaceNotWritten: the item holds no login of this relogin, which can go
	// into a new generation.
	claudeInPlaceNotWritten claudeInPlaceResult = iota
	claudeInPlaceReplaced
	// claudeInPlaceRepaired: the item holds a login again that kae did not write.
	claudeInPlaceRepaired
	// claudeInPlaceUnconfirmed: kae wrote and cannot tell what the item holds.
	claudeInPlaceUnconfirmed
)

// claudeManagedItem is the Keychain service and account of the managed login in home,
// ok only where Claude Code keeps it in the login Keychain.
func (app *App) claudeManagedItem(ctx context.Context, home string) (service, user string, ok bool) {
	specs, err := (claude.Claude{}).Artifacts(ctx, app.Env)
	spec, found := specByName(specs, credentialArtifactName(constants.ToolClaude))
	if err != nil || !found || spec.Kind != constants.KindKeychain || spec.Target != claude.KeychainService || spec.KeychainAccount == "" {
		return "", "", false
	}
	return claude.NativeConfigKeychainNamespace(home), spec.KeychainAccount, true
}

// readClaudeManagedItem reads the item of the managed login in home through the
// time-limited reader. A file beside the item, a missing item, a dialog, a timeout and
// a change during the read are errors.
func (app *App) readClaudeManagedItem(ctx context.Context, home, service, user string) ([]byte, keychain.LoginItemRevision, error) {
	var none keychain.LoginItemRevision
	if app.Env.GOOS != "darwin" || app.claudeRenewal == nil || app.claudeRenewal.managedLogin == nil {
		return nil, none, os.ErrInvalid
	}
	if _, err := os.Lstat(filepath.Join(home, ".credentials.json")); !errors.Is(err, fs.ErrNotExist) {
		return nil, none, os.ErrInvalid
	}
	before, err := selectedClaudeBrowserRevision(ctx, app, home)
	if err != nil {
		return nil, none, err
	}
	raw, found, err := app.claudeRenewal.managedLogin(ctx, service, user)
	if err != nil || !found {
		return nil, none, os.ErrInvalid
	}
	after, err := selectedClaudeBrowserRevision(ctx, app, home)
	if err != nil || after != before || after.Modified.IsZero() {
		return nil, none, os.ErrInvalid
	}
	return raw, after, nil
}

// readSignedOutClaudeLogin returns name's selected managed login when its item is
// signed out and its directory names the registered account, and nil otherwise,
// also when kae cannot tell. The caller holds the account's relogin lease.
func (app *App) readSignedOutClaudeLogin(ctx context.Context, name string) *signedOutClaudeLogin {
	loginHome, generation, err := app.selectedClaudeLoginGeneration(name)
	if err != nil || generation.path == "" {
		return nil
	}
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil {
		return nil
	}
	workspace := app.claudeSnapshotIdentityDigest(ctx, capture)
	if workspace == "" || claude.NativeConfigWorkspaceDigest(generation.path) != workspace {
		return nil
	}
	service, user, ok := app.claudeManagedItem(ctx, generation.path)
	if !ok {
		return nil
	}
	raw, revision, err := app.readClaudeManagedItem(ctx, generation.path, service, user)
	if err != nil || !claude.NativeRenewalGrantCleared(raw) {
		return nil
	}
	return &signedOutClaudeLogin{
		account: name, loginHome: loginHome, generation: generation,
		service: service, user: user, workspace: workspace, revision: revision,
	}
}

// selected reports whether login's generation is still the account's selected one.
func (login *signedOutClaudeLogin) selected(app *App) bool {
	loginHome, generation, err := app.selectedClaudeLoginGeneration(login.account)
	return err == nil && loginHome == login.loginHome && generation.path == login.generation.path &&
		login.generation.matches(generation.dir)
}

// repaired reports whether the item holds a login again, as after /login in an open
// conversation. It reads the item only when its revision moved.
func (login *signedOutClaudeLogin) repaired(ctx context.Context, app *App) bool {
	revision, err := selectedClaudeBrowserRevision(ctx, app, login.generation.path)
	if err != nil || revision == login.revision {
		return false
	}
	raw, _, err := app.readClaudeManagedItem(ctx, login.generation.path, login.service, login.user)
	return err == nil && login.usable(app, raw)
}

// usable reports whether raw is an unexpired login of the registered account.
func (login *signedOutClaudeLogin) usable(app *App, raw []byte) bool {
	grant, valid := claude.ReadNativeRenewalGrant(raw)
	return valid && !grant.LoginExpired(app.Now()) &&
		claude.NativeConfigCredentialOwner(login.generation.path, login.workspace, raw) == adapter.OwnerSame
}

// replaceWith moves the approved login of the staged directory into the signed-out
// item and moves login.revision to what it wrote. authorize, when not nil, runs right
// before each write; again says that it is the second one, after a client emptied the
// item over the first.
func (login *signedOutClaudeLogin) replaceWith(ctx context.Context, app *App, staged string, authorize func(ctx context.Context, again bool) bool) claudeInPlaceResult {
	home := login.generation.path
	service, user, ok := app.claudeManagedItem(ctx, staged)
	if !ok {
		return claudeInPlaceNotWritten
	}
	approved, _, err := app.readClaudeManagedItem(ctx, staged, service, user)
	defer clear(approved)
	if err != nil || !login.usable(app, approved) ||
		claude.NativeConfigCredentialOwner(staged, login.workspace, approved) != adapter.OwnerSame {
		return claudeInPlaceNotWritten
	}
	// The writer resolves security on PATH; these are the checks of a new selection.
	if app.checkClaudeNativeLaunchEnvironment() != nil {
		return claudeInPlaceNotWritten
	}
	if _, err := app.claudeNativeRunBinary(ctx, toolBinary(constants.ToolClaude)); err != nil {
		return claudeInPlaceNotWritten
	}
	if authorize != nil {
		configLease, err := app.acquireConfigLock()
		if err != nil {
			return claudeInPlaceNotWritten
		}
		defer configLease.Release()
	}
	for _, again := range []bool{false, true} {
		if !app.awaitClaudeUpstreamRefresh(ctx, home) || authorize != nil && !authorize(ctx, again) || !login.selected(app) {
			return claudeInPlaceNotWritten
		}
		raw, revision, err := app.readClaudeManagedItem(ctx, home, login.service, login.user)
		switch {
		case err != nil:
			return claudeInPlaceNotWritten
		case login.usable(app, raw):
			return claudeInPlaceRepaired
		case !claude.NativeRenewalGrantCleared(raw) || revision != login.revision:
			return claudeInPlaceNotWritten
		}
		updated, err := claude.ReplaceNativeLogin(raw, approved)
		if err != nil || ctx.Err() != nil {
			return claudeInPlaceNotWritten
		}
		result, emptied := login.write(ctx, app, updated)
		if !emptied {
			return result
		}
	}
	return claudeInPlaceNotWritten
}

// write stores updated and reads the item back once its modification second has
// ended. emptied reports that the item is signed out at another revision than before,
// so a client wrote the old login back over it.
func (login *signedOutClaudeLogin) write(ctx context.Context, app *App, updated []byte) (result claudeInPlaceResult, emptied bool) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), claudeInPlaceLimit)
	defer stop()
	home := login.generation.path
	writing, written := context.WithTimeout(ctx, claudeInPlaceWriteLimit)
	// The read below decides, whatever the command reported.
	_ = app.Env.Keychain().WriteItem(writing, login.service, login.user, updated)
	written()
	_, _ = observeSettledClaudeRevision(ctx, app, home, func(ctx context.Context, _ adapter.Env, home string) (keychain.LoginItemRevision, error) {
		return selectedClaudeBrowserRevision(ctx, app, home)
	})
	raw, revision, err := app.readClaudeManagedItem(ctx, home, login.service, login.user)
	switch {
	case err != nil:
		if current, err := selectedClaudeBrowserRevision(ctx, app, home); err == nil && current == login.revision {
			return claudeInPlaceNotWritten, false
		}
		return claudeInPlaceUnconfirmed, false
	case claude.NativeRenewalGrantCleared(raw):
		emptied = revision != login.revision
		login.revision = revision
		return claudeInPlaceNotWritten, emptied
	case !login.usable(app, raw):
		return claudeInPlaceUnconfirmed, false
	}
	login.revision = revision
	return claudeInPlaceReplaced, false
}

// republish writes the unchanged selection again: its time is the login time that
// listings show. Without it the login works and only that time is old.
func (login *signedOutClaudeLogin) republish(ctx context.Context, app *App) {
	dataRoot, relative, err := app.claudeNativeRootLocation(login.loginHome)
	if err != nil {
		return
	}
	root, err := app.openClaudeNativeRoot(dataRoot, relative, false)
	if err != nil {
		return
	}
	defer root.Close()
	_ = publishClaudePrivateFile(ctx, root, claudeNativeSelectorName, filepath.Base(login.generation.path)+"\n", func() error {
		if !login.selected(app) {
			return os.ErrInvalid
		}
		return nil
	})
}
