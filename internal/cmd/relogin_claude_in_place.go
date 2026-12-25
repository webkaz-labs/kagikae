package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
)

const (
	claudeInPlaceWriteLimit = 6 * time.Second
	// claudeInPlaceLimit bounds the write, the wait for its second to end and the
	// reads after it, which run to their end when the caller's context ends. Within it
	// kae reads the item again every claudeInPlacePoll, for claudeInPlacePolls waits.
	claudeInPlaceLimit = 20 * time.Second
	claudeInPlacePoll  = 2 * time.Second
	claudeInPlacePolls = 5
	// claudeMovingLoginPrefix and the name of a staged generation name the empty file
	// beside the selector that marks a login moving into the selected item. While it
	// exists no process uses that generation (docs/CREDENTIAL-RULES.md § Moving an
	// approved login into a signed-out one).
	claudeMovingLoginPrefix = "moving-"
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

// claudeItemEmptied reads that item and reports whether Claude Code emptied it, and at
// which revision.
func (app *App) claudeItemEmptied(ctx context.Context, home, service, user string) (bool, keychain.LoginItemRevision, error) {
	raw, revision, err := app.readClaudeManagedItem(ctx, home, service, user)
	defer clear(raw)
	return err == nil && claude.NativeRenewalGrantCleared(raw), revision, err
}

// readSignedOutClaudeLogin returns name's selected managed login when its item is
// signed out and its directory names the registered account, and nil otherwise,
// also when kae cannot tell. The caller holds the account's relogin lease.
func (app *App) readSignedOutClaudeLogin(ctx context.Context, name string) *signedOutClaudeLogin {
	login := app.selectedClaudeLoginItem(ctx, name)
	if login == nil {
		return nil
	}
	emptied, revision, err := app.claudeItemEmptied(ctx, login.generation.path, login.service, login.user)
	if err != nil || !emptied {
		return nil
	}
	login.revision = revision
	return login
}

// selectedClaudeLoginItem is name's selected managed login at the current revision of
// its item, without reading what the item holds, and nil when its directory does not
// name the registered account or kae cannot tell.
func (app *App) selectedClaudeLoginItem(ctx context.Context, name string) *signedOutClaudeLogin {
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
	revision, err := selectedClaudeBrowserRevision(ctx, app, generation.path)
	if err != nil || revision.Modified.IsZero() {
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

// current reports whether a scheduled relogin may still replace login: the job is
// allowed, login is still the selection of owner, and nothing signed it in. An item
// written again while still signed out moves login.revision.
func (login *signedOutClaudeLogin) current(ctx context.Context, app *App, schedule *claudeBrowserSchedule, owner string) bool {
	if ctx.Err() != nil || !schedule.allowed(ctx) || app.checkClaudeConfiguredData(schedule.configuredData) != nil ||
		!login.selected(app) || app.claudeDeadlineOwner(ctx, schedule.capture, login.generation.path) != owner {
		return false
	}
	revision, err := selectedClaudeBrowserRevision(ctx, app, login.generation.path)
	if err != nil || revision == login.revision {
		return err == nil
	}
	emptied, revision, err := app.claudeItemEmptied(ctx, login.generation.path, login.service, login.user)
	if err != nil || !emptied {
		return false
	}
	login.revision = revision
	return true
}

// usable reports whether raw is an unexpired login of the registered account.
func (login *signedOutClaudeLogin) usable(app *App, raw []byte) bool {
	grant, valid := claude.ReadNativeRenewalGrant(raw)
	return valid && !grant.LoginExpired(app.Now()) &&
		claude.NativeConfigCredentialOwner(login.generation.path, login.workspace, raw) == adapter.OwnerSame
}

// renewFrom moves the approved login of the staged directory into the signed-out item
// and then discards that directory. inPlace says that the login lives in the item. When
// it does not and err is nil, the staged login can go into a new generation. repaired
// says that a scheduled relogin ended because the item holds a login again.
func (login *signedOutClaudeLogin) renewFrom(ctx context.Context, app *App, staged string, authorize func(context.Context) bool, scheduled bool, discard func() error) (inPlace, repaired bool, err error) {
	switch login.replaceWith(ctx, app, staged, authorize) {
	case claudeInPlaceReplaced:
		// At once: the login now lives in the selected store.
		if discard() != nil {
			warnClaudeMovedLoginStays(login.account, staged)
		}
		return true, false, nil
	case claudeInPlaceUnconfirmed:
		return false, false, errf(constants.ExitAuthMissing, "kae wrote the new login of claude/%s but could not confirm it, and removed its temporary copy; run again: %s", login.account, claudeReloginCommand(login.account)).
			withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	case claudeInPlaceRepaired:
		if scheduled {
			return false, true, claudeBrowserNotDue{}
		}
	}
	// Before the new generation can be selected: a mark that stayed would name a store
	// in use as one to remove.
	if app.unmarkMovingClaudeLogin(login.account, staged) != nil {
		return false, false, errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
			withReason(constants.ReloginReasonUnavailable)
	}
	return false, false, nil
}

// replaceWith moves the approved login of the staged directory into the signed-out
// item and moves login.revision to what it wrote. authorize, when not nil, runs before
// each write; a client that empties the item over the first one gets a second.
func (login *signedOutClaudeLogin) replaceWith(ctx context.Context, app *App, staged string, authorize func(context.Context) bool) claudeInPlaceResult {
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
	// The checks a new selection makes before it is published. They include that
	// PATH names the system's security, which the writer below starts by name.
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
	if app.markMovingClaudeLogin(ctx, login.account, staged) != nil {
		return claudeInPlaceNotWritten
	}
	for range 2 {
		if !app.awaitClaudeUpstreamRefresh(ctx, home) || authorize != nil && !authorize(ctx) || !login.selected(app) {
			return claudeInPlaceNotWritten
		}
		// Nothing runs between this read and the write. An item that is still signed out
		// loses nothing, whether or not a client wrote it again since the approval.
		raw, revision, err := app.readClaudeManagedItem(ctx, home, login.service, login.user)
		switch {
		case err != nil:
			return claudeInPlaceNotWritten
		case login.usable(app, raw):
			return claudeInPlaceRepaired
		case !claude.NativeRenewalGrantCleared(raw):
			return claudeInPlaceNotWritten
		}
		login.revision = revision
		updated, err := claude.ReplaceNativeLogin(raw, approved)
		if err != nil || ctx.Err() != nil {
			return claudeInPlaceNotWritten
		}
		result, emptied := login.write(ctx, app, updated)
		clear(updated)
		if !emptied {
			return result
		}
	}
	return claudeInPlaceNotWritten
}

// write stores updated and reads the item back once its modification second has
// ended, again while the read fails. emptied reports that the write went through and
// the item is signed out all the same, so a client wrote the old login back over it.
func (login *signedOutClaudeLogin) write(ctx context.Context, app *App, updated []byte) (result claudeInPlaceResult, emptied bool) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), claudeInPlaceLimit)
	defer stop()
	home, before, started := login.generation.path, login.revision, app.Now()
	writing, written := context.WithTimeout(ctx, claudeInPlaceWriteLimit)
	failed := app.Env.Keychain().WriteItem(writing, login.service, login.user, updated) != nil
	// A command stopped at its limit can still have handed its item over.
	late := failed && writing.Err() != nil
	written()
	for polls := 0; ; polls++ {
		_, _ = observeSettledClaudeRevision(ctx, app, home, func(ctx context.Context, _ adapter.Env, home string) (keychain.LoginItemRevision, error) {
			return selectedClaudeBrowserRevision(ctx, app, home)
		})
		raw, revision, err := app.readClaudeManagedItem(ctx, home, login.service, login.user)
		last := polls == claudeInPlacePolls || ctx.Err() != nil
		switch {
		case err != nil:
			if current, err := selectedClaudeBrowserRevision(ctx, app, home); !late && err == nil && current == before && revisionSettledBefore(before, started) {
				return claudeInPlaceNotWritten, false
			}
			if last {
				return claudeInPlaceUnconfirmed, false
			}
		case login.usable(app, raw):
			clear(raw)
			login.revision = revision
			return claudeInPlaceReplaced, false
		case !claude.NativeRenewalGrantCleared(raw):
			clear(raw)
			return claudeInPlaceUnconfirmed, false
		case !late || last:
			login.revision = revision
			return claudeInPlaceNotWritten, !failed
		}
		app.sleep(ctx, claudeInPlacePoll)
	}
}

// claudeLoginRoot opens the private directory of shared's managed login generations.
func (app *App) claudeLoginRoot(shared string) (*os.File, error) {
	dataRoot, relative, err := app.claudeNativeRootLocation(shared)
	if err != nil {
		return nil, err
	}
	return app.openClaudeNativeRoot(dataRoot, relative, false)
}

// markMovingClaudeLogin records durably that the generation staged is a copy to
// remove, before its login also exists in the selected item. The clients that signed
// it in have ended by now, and only a selection starts others.
func (app *App) markMovingClaudeLogin(ctx context.Context, account, staged string) error {
	root, err := app.claudeLoginRoot(app.Paths.ClaudeSharedRunDir(account))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := publishClaudePrivateFile(ctx, root, claudeMovingLoginPrefix+filepath.Base(staged), "", func() error { return nil }); err != nil {
		return err
	}
	return root.Sync()
}

func (app *App) unmarkMovingClaudeLogin(account, staged string) error {
	root, err := app.claudeLoginRoot(app.Paths.ClaudeSharedRunDir(account))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := unix.Unlinkat(int(root.Fd()), claudeMovingLoginPrefix+filepath.Base(staged), 0); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	return root.Sync()
}

// removeMovedClaudeLogins removes the staged copies that earlier relogins marked and
// then left, stopped or unable to remove them. The caller holds the account's exclusive
// relogin lease, so those relogins have ended.
func (app *App) removeMovedClaudeLogins(ctx context.Context, account string) {
	shared := app.Paths.ClaudeSharedRunDir(account)
	dataRoot, relative, err := app.claudeNativeRootLocation(shared)
	if err != nil {
		return
	}
	dir, err := app.claudeLoginRoot(shared)
	if err != nil {
		return
	}
	defer dir.Close()
	root, err := openPinnedRoot(dir, filepath.Join(dataRoot, relative))
	if err != nil {
		return
	}
	defer root.Close()
	marks, err := fs.Glob(root.FS(), claudeMovingLoginPrefix+claudeNativeStorePrefix+"*")
	if err != nil || len(marks) == 0 {
		return
	}
	selected, err := app.selectedClaudeNativeHome(shared)
	if err != nil {
		return
	}
	for _, mark := range marks {
		generation := strings.TrimPrefix(mark, claudeMovingLoginPrefix)
		if !validClaudeNativeStoreName(generation) || filepath.Base(selected) == generation {
			continue
		}
		staged := filepath.Join(dataRoot, relative, generation)
		if removeStagedClaudeItem(ctx, app, staged) != nil || root.RemoveAll(generation) != nil {
			warnClaudeMovedLoginStays(account, staged)
			continue
		}
		_ = app.unmarkMovingClaudeLogin(account, staged)
	}
}

// removeStagedClaudeItem deletes the Keychain item of the staged login in home. A
// variable so tests replace the Keychain.
var removeStagedClaudeItem = func(ctx context.Context, app *App, home string) error {
	login, err := app.ordinaryClaudeLoginUser(ordinaryLoginUID, user.LookupId)
	if err != nil {
		return err
	}
	return claude.RemoveNativeConfigLogin(ctx, app.Env, home, ordinaryLoginKeychainPath(login))
}

func warnClaudeMovedLoginStays(account, staged string) {
	warnf("kae could not remove the temporary copy of a new login of claude/%s; nothing uses it, and the next re-login of the account tries again. To remove it yourself, delete the Keychain item %q and the directory %s",
		account, claude.NativeConfigKeychainNamespace(staged), staged)
}

// republish writes the unchanged selection again: its time is the login time that
// listings show. Without it the login works and only that time is old.
func (login *signedOutClaudeLogin) republish(ctx context.Context, app *App) {
	root, err := app.claudeLoginRoot(login.loginHome)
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
