package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/preservation"
)

// Codex records a conversation by its path in the home it ran on, and finds it by that
// path only, whichever home asks. So a home that shared the conversations and is to keep
// its own from now on moves to another path, and links to the shared ones stay at the old
// one (docs/ADAPTERS.md § Codex conversations).

// codexSplitRunDir is the home of the shared-config runs of an account that had shared
// the conversations and keeps its own now. codexSharedRunDir then has only the links.
const codexSplitRunDir = codexSharedRunDir + "-split"

// codexRunHomeLeaves is the names that the home of an account's shared-config runs has.
var codexRunHomeLeaves = []string{codexSharedRunDir, codexSplitRunDir}

// hasCodexConversationLink reports whether a Codex on home can have recorded a path that
// leads to the shared conversations.
func hasCodexConversationLink(root *os.Root) bool {
	return slices.ContainsFunc([]string{codex.HistoryItem, codex.ArchivedItem}, func(name string) bool {
		info, err := root.Lstat(name)
		return err == nil && info.Mode()&os.ModeSymlink != 0
	})
}

// moveHome gives the home another path. The caller holds the lease of the account.
func (f *codexStoreFence) moveHome(ctx context.Context, account, to string) error {
	if !f.current(ctx) {
		return codexLaunchFenceError(ctx)
	}
	from, err := filepath.Rel(f.data, f.home)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(f.data, to)
	if err != nil {
		return err
	}
	if err := errors.Join(f.homeRoot.Close(), f.dataRoot.Rename(from, relative)); err != nil {
		f.homeRoot = nil
		return err
	}
	f.home, f.homeRoot = to, nil
	return f.bindHome(ctx, account, openCodexDir)
}

// linkCodexConversationPaths makes dir, below root, lead to the conversations of shared.
func linkCodexConversationPaths(root *os.Root, dir, shared string) error {
	if err := createCodexItemDir(root, dir); err != nil {
		return err
	}
	for _, name := range []string{codex.HistoryItem, codex.ArchivedItem} {
		if err := root.Symlink(filepath.Join(shared, name), filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// placeCodexRunHome gives the home of an account's shared-config runs the path that goes
// with codexConversationsApart. It returns the App with which to prepare the home: while
// a Codex runs on a copy of the login, whose home leads here, everything stays as it is.
// joining is held while a home that kept its conversations is about to share them:
// joinCodexRunHome ends that.
func (app *App) placeCodexRunHome(ctx context.Context, account string, fence *codexStoreFence, shared string) (placed *App, joining *lock.Lock, notes []message, err error) {
	fail := func(err error) (*App, *lock.Lock, []message, error) { return nil, nil, nil, err }
	accountDir := filepath.Dir(fence.home)
	split := filepath.Base(fence.home) == codexSplitRunDir
	links, err := filepath.Rel(fence.data, filepath.Join(accountDir, codexSharedRunDir))
	if err != nil {
		return fail(err)
	}
	if split {
		// An earlier launch can have stopped before it made them.
		if err := linkCodexConversationPaths(fence.dataRoot, links, shared); err != nil {
			return fail(err)
		}
		if notes, err = app.preserveCodexLoginAt(ctx, account, fence, links); err != nil {
			notes = []message{msgf("%s has a login of codex/%s too, from an earlier kae, and kae could not move it to a preservation record: %v", app.displayPath(filepath.Join(accountDir, codexSharedRunDir, codexSharedAuthFile)), account, err)}
			if !app.codexConversationsApart() {
				notes = append(notes, msgf("The conversations of codex/%s stay apart until that login is gone from there.", account))
				return app.withCodexConversations(true), nil, notes, nil
			}
		}
	}
	apart := app.codexConversationsApart()
	if apart && (split || !hasCodexConversationLink(fence.homeRoot)) || !apart && !split {
		return app, nil, notes, nil
	}
	clients, err := lock.Acquire(app.Paths.LocksDir(), codexRunCopyClientsLock(account))
	if errors.Is(err, lock.ErrBusy) {
		note := msgf("The conversations of codex/%s stay shared for now, because a Codex runs on a copy of its login. Quit every Codex of this account, then start one again to keep them apart.", account)
		if split {
			note = msgf("The conversations of codex/%s stay apart for now, because a Codex runs on a copy of its login. Quit every Codex of this account, then start one again to share them.", account)
		}
		return app.withCodexConversations(split), nil, append(notes, note), nil
	}
	if err != nil {
		return fail(err)
	}
	if split {
		if err := app.noteCodexSplitDatabase(ctx, fence.homeRoot, fence.home); err != nil {
			clients.Release()
			if exitOf(err) != constants.ExitLockBusy {
				return fail(err)
			}
			note := msgf("The conversations in %s stay apart from those in %s for now: %v", app.displayPath(fence.home), app.displayPath(shared), err)
			return app.withCodexConversations(true), nil, append(notes, note), nil
		}
	}
	// The copies get another home as well, see codexRunCopyHome.
	if err := app.removeCodexRunCopy(ctx, account); err != nil {
		clients.Release()
		return fail(err)
	}
	if split {
		return app, clients, notes, nil
	}
	defer clients.Release()
	if err := setAsideCodexDatabases(fence.homeRoot); err != nil {
		return fail(err)
	}
	if err := fence.moveHome(ctx, account, filepath.Join(accountDir, codexSplitRunDir)); err != nil {
		return fail(err)
	}
	return app, nil, nil, linkCodexConversationPaths(fence.dataRoot, links, shared)
}

// preserveCodexLoginAt moves a login that is in dir, the first path of a home that
// placeCodexRunHome moved, to a preservation record: a kae from before the move writes one
// there. The account keeps the login it uses now, and the record can replace it. A second
// copy of that login only goes. The caller holds the lease of the account, which a Codex
// that can renew the login needs, also under that kae.
func (app *App) preserveCodexLoginAt(ctx context.Context, account string, fence *codexStoreFence, dir string) ([]message, error) {
	root, err := fence.dataRoot.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	path := filepath.Join(fence.data, dir, codexSharedAuthFile)
	var file, own quotaSourceFile
	opened, err := file.openInRoot(ctx, root, path, true, false)
	login, err := file.readOpened(ctx, opened, err)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, quotaSourceBindingChanged):
		return nil, errPreservationCredentialChanged
	case file.onlyModeUnsafe():
		return nil, errf(constants.ExitUnsafeRefused, "it is not a file that only you can read and change. Run: chmod 600 %s; or remove it when you do not need that login. Then start Codex again", shellSingleQuote(path))
	default:
		return nil, errf(constants.ExitUnsafeRefused, "kae cannot read it as a file with a login. Check it, or remove it when you do not need that login. Then start Codex again")
	}
	opened, err = own.openInRoot(ctx, fence.homeRoot, filepath.Join(fence.home, codexSharedAuthFile), true, false)
	used, ownErr := own.readOpened(ctx, opened, err)
	if ownErr == nil && bytes.Equal(used, login) {
		if !file.current(ctx) {
			return nil, errPreservationCredentialChanged
		}
		if err := root.Remove(codexSharedAuthFile); err != nil {
			return nil, err
		}
		return []message{msgf("%s was a second copy of the login that codex/%s uses, from an earlier kae. kae removed that copy.", app.displayPath(path), account)}, nil
	}
	origin, _, err := app.codexSharedStoreOrigin(ctx, account)
	if err != nil {
		return nil, err
	}
	be, err := app.secretBackend()
	if err != nil {
		return nil, err
	}
	saved, err := app.preservationStore(be).Save(ctx, origin, login, "")
	if err != nil {
		return nil, preservationError(err)
	}
	if !file.current(ctx) {
		return nil, errPreservationCredentialChanged
	}
	if err := root.Remove(codexSharedAuthFile); err != nil {
		return nil, err
	}
	if errors.Is(ownErr, fs.ErrNotExist) {
		return []message{msgf("%s had a login of codex/%s, from an earlier kae. kae moved it to preservation %s. The home that kae uses for this account now has no login. To use the moved one there, run: kae preservation restore %s", app.displayPath(path), account, saved.Record.ID, saved.Record.ID)}, nil
	}
	return []message{msgf("%s had another login of codex/%s, from an earlier kae. kae moved it to preservation %s and goes on with the login it used until now. To use the other one instead, run: kae preservation restore %s", app.displayPath(path), account, saved.Record.ID, saved.Record.ID)}, nil
}

// joinCodexRunHome gives a home that shares the conversations again its first path back,
// before a Codex runs on it.
func (app *App) joinCodexRunHome(ctx context.Context, account string, fence *codexStoreFence, shared string) error {
	if !codexConversationsLinked(fence.home, shared) {
		return nil
	}
	home := filepath.Join(filepath.Dir(fence.home), codexSharedRunDir)
	links, err := filepath.Rel(fence.data, home)
	if err != nil {
		return err
	}
	for _, name := range []string{codex.HistoryItem, codex.ArchivedItem} {
		if info, err := fence.dataRoot.Lstat(filepath.Join(links, name)); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if err := fence.dataRoot.Remove(filepath.Join(links, name)); err != nil {
				return err
			}
		}
	}
	if err := fence.dataRoot.Remove(links); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Something else is in it, which kae keeps.
		if err := fence.dataRoot.Rename(links, links+"-left-"+rand.Text()[:8]); err != nil {
			return err
		}
	}
	return fence.moveHome(ctx, account, home)
}

// recordedNow is recorded with the path that the store of the account has now, when it
// is a store of the shared-config runs that placeCodexRunHome moved since.
func recordedNow(recorded, current preservation.Origin) preservation.Origin {
	leaf := filepath.Base(recorded.ConfigDir)
	if recorded.Mode != constants.ReloginScopeSharedRun || current.Mode != recorded.Mode || !slices.Contains(codexRunHomeLeaves, leaf) ||
		filepath.Dir(recorded.ConfigDir) != filepath.Dir(current.ConfigDir) || recorded.Directory != recorded.ConfigDir ||
		recorded.Locator.Target != filepath.Join(recorded.ConfigDir, codexSharedAuthFile) {
		return recorded
	}
	recorded.Directory, recorded.ConfigDir, recorded.Locator.Target = current.Directory, current.ConfigDir, current.Locator.Target
	return recorded
}

// placeCodexAppHome moves the home of a closed app that shared the conversations, and is
// to keep its own when apart, to another path.
func placeCodexAppHome(home *codexAppHome, apart bool) error {
	parent, err := openCodexRoot(filepath.Dir(home.dir))
	if err != nil {
		return err
	}
	defer parent.Close()
	if moved, err := home.linkMovedPaths(parent); err != nil || moved || !apart {
		return err
	}
	root, err := openCodexRoot(home.home())
	if err != nil {
		return err
	}
	defer root.Close()
	if !hasCodexConversationLink(root) {
		return nil
	}
	if err := setAsideCodexDatabases(root); err != nil {
		return err
	}
	from, to := filepath.Base(home.dir), newCodexAppID()
	// Until the links are there, only the record says where they go.
	home.record.MovedFrom = from
	if err := home.save(); err != nil {
		return err
	}
	if err := parent.Rename(from, to); err != nil {
		return err
	}
	home.dir = filepath.Join(filepath.Dir(home.dir), to)
	_, err = home.linkMovedPaths(parent)
	return err
}

// linkMovedPaths leaves links at the path that the home had before a move, and reports
// whether there was one to do that for. parent has the app homes.
func (h *codexAppHome) linkMovedPaths(parent *os.Root) (moved bool, err error) {
	from, name := h.record.MovedFrom, filepath.Base(h.dir)
	if from == "" {
		return false, nil
	}
	// The record can name the home itself, when the rename did not come about.
	if moved = from != name && codexAppID.MatchString(from); moved {
		if err := keepCodexConversationPaths(parent, name, from); err != nil {
			return false, err
		}
	}
	h.record.MovedFrom = ""
	return moved, h.save()
}

func newCodexAppID() string {
	var random [8]byte
	rand.Read(random[:])
	return hex.EncodeToString(random[:])
}
