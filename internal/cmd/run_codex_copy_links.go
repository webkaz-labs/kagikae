package cmd

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

const (
	// codexWriterLocks is where Codex holds a lock per conversation it writes.
	codexWriterLocks = "thread-writer-locks"
	// codexSkillsItem is a directory Codex fills in its home at every start.
	codexSkillsItem  = "skills"
	codexPluginsItem = "plugins"
	// codexRunCopyNewLink is a link on its way to the name of an item.
	codexRunCopyNewLink = ".kae-link"
)

// codexAccountItems are what else decides how a Codex runs. A shared-config launch
// does not link them, so an account has only its own. The account's homes share the
// saved conversations, and Codex keeps two processes off one conversation only
// where they share the writer locks too.
var codexAccountItems = []codexSharedItem{
	{codexEnvironmentsFile, false},
	{"hooks.json", false},
	{".env", false},
	{"agents", true},
	{codexPluginsItem, true},
	{codexWriterLocks, true},
}

// linkCodexRunCopy makes home, the home of a Codex on a login copy, read every item
// where a Codex launched on login, the account's shared-config home, reads it. It
// refuses when the two could differ, so a copy never runs with other settings.
// The caller holds the setup lock. login is in use meanwhile, by a Codex or by a
// launch that is still preparing it.
func (app *App) linkCodexRunCopy(ctx context.Context, root *os.Root, home string, loginRoot *os.Root, login string, sharedRoot *os.Root, shared string) error {
	targets, err := app.codexRunCopyTargets(ctx, loginRoot, login, sharedRoot, shared)
	if err != nil {
		return err
	}
	if err := root.Remove(codexRunCopyNewLink); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, name := range codexRunCopyItems() {
		if err := linkCodexRunCopyItem(root, home, name, targets[name]); err != nil {
			return err
		}
	}
	if err := refuseOtherCodexLinks(root, home, func(name string) bool { return targets[name] != "" }); err != nil {
		return err
	}
	if app.beforeCodexRunCopyCheckForTest != nil {
		app.beforeCodexRunCopyCheckForTest()
	}
	again, err := app.codexRunCopyTargets(ctx, loginRoot, login, sharedRoot, shared)
	if err != nil {
		return err
	}
	if !maps.Equal(targets, again) {
		return errf(constants.ExitLockBusy, "the settings in %s changed while kae was reading them", login)
	}
	return nil
}

// codexRunCopyItems is every name that kae keeps as a link in the home of a login
// copy.
func codexRunCopyItems() []string {
	var names []string
	for _, item := range slices.Concat(codexSharedItems, codexAccountItems) {
		names = append(names, item.name)
	}
	return names
}

// codexRunCopyTargets is where each of codexRunCopyItems leads. An item that no
// launch of the account has yet leads to its place in login, where Codex would
// create it.
func (app *App) codexRunCopyTargets(ctx context.Context, loginRoot *os.Root, login string, sharedRoot *os.Root, shared string) (map[string]string, error) {
	// As a launch on login does, so that a link it would refuse is not passed on.
	if err := refuseOtherCodexLinks(loginRoot, login, func(name string) bool {
		return slices.ContainsFunc(codexSharedItems, func(item codexSharedItem) bool { return item.name == name })
	}); err != nil {
		return nil, err
	}
	targets := map[string]string{}
	deniedItems := app.bondDenylistItems(constants.ToolCodex)
	for _, item := range codexSharedItems {
		denied := slices.Contains(deniedItems, item.name)
		target, dest, err := app.resolveCodexItem(ctx, loginRoot, login, sharedRoot, shared, item, denied)
		if err != nil {
			return nil, err
		}
		if target == sharedTargetShared {
			targets[item.name] = filepath.Join(shared, item.name)
			continue
		}
		targets[item.name] = filepath.Join(login, item.name)
		if target != sharedTargetNone {
			continue
		}
		if denied && dest == sharedDestLink {
			return nil, errf(constants.ExitUnsafeRefused, "%s still leads to the shared one, which shared_denylist_extra now keeps apart. Quit every Codex of this account, then start one again", targets[item.name])
		}
		// Codex cannot create a directory behind a link. These two are the ones it
		// would create in login; any other would hide a shared one added later.
		if item.dir && (denied || item.name == codexSkillsItem) {
			if err := createCodexItemDir(loginRoot, item.name); err != nil {
				return nil, err
			}
		}
	}
	for _, item := range codexAccountItems {
		if item.dir {
			if err := createCodexItemDir(loginRoot, item.name); err != nil {
				return nil, err
			}
		}
		path := filepath.Join(login, item.name)
		_, err := codexSharedEntryAt(loginRoot, path, item.dir, false)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		targets[item.name] = path
	}
	return targets, nil
}

func createCodexItemDir(root *os.Root, name string) error {
	if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// linkCodexRunCopyItem points name in home at target, or leaves no link for an
// empty target. A Codex that runs on home sees the old or the new link, never none
// in between. Only a link is replaced.
func linkCodexRunCopyItem(root *os.Root, home, name, target string) error {
	info, err := root.Lstat(name)
	dest, err := sharedDestState(info, err)
	if err != nil {
		return err
	}
	switch dest {
	case sharedDestMissing:
		if target == "" {
			return nil
		}
	case sharedDestLocal:
		return errf(constants.ExitUnsafeRefused, "%s is not the link that kae makes there, so kae left it unchanged. Move it away, then retry", filepath.Join(home, name))
	case sharedDestLink:
		if target == "" {
			return root.Remove(name)
		}
		link, err := root.Readlink(name)
		if err != nil || link == target {
			return err
		}
	}
	if err := root.Symlink(target, codexRunCopyNewLink); err != nil {
		return err
	}
	return root.Rename(codexRunCopyNewLink, name)
}
