package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// A managed login lives in the shared-run home of the account name that made
// it, and Claude names its Keychain item from that path, so kae account rename
// leaves it there. state.ClaudeLoginPlaces records where the renamed account's
// login lives until the account's next login makes one under its own name
// (docs/ADAPTERS.md § Managed login source). One rule holds for every reader:
// a recorded place wins over the account's own name until that login drops
// it. These helpers are the only readers of the record.

// claudeLoginPlace is the account name whose shared-run home holds account's
// managed login: the name a rename left it under, or account itself.
func claudeLoginPlace(st *state.State, account string) string {
	if place, ok := st.ClaudeLoginPlaces[account]; ok {
		return place.From
	}
	return account
}

// claudeLoginOwner is the account whose managed login the shared-run home of
// place holds: the account a rename moved it to, or place itself. Capture and
// rename refuse a name another account's login lives under, so at most one
// account owns a place.
func claudeLoginOwner(st *state.State, place string) string {
	for account, moved := range st.ClaudeLoginPlaces {
		if moved.From == place {
			return account
		}
	}
	return place
}

// loadClaudeLoginState reads the records that resolve a managed login. A
// caller that decides or writes from them refuses when kae cannot read them.
func (app *App) loadClaudeLoginState() (*state.State, error) {
	st, err := app.loadState()
	if err != nil {
		return nil, errf(constants.ExitUnsafeRefused, "cannot read kae's state to resolve the managed Claude login: %v", err)
	}
	return st, nil
}

// claudeLoginStateForDisplay is the fallback for readers that only display an
// attribution (statusline, doctor): a state kae cannot read attributes every
// line to the name in its path, as before any rename.
func claudeLoginStateForDisplay(p paths.Paths) *state.State {
	st, err := state.Load(p.StateFile())
	if err != nil {
		return state.New()
	}
	return st
}

// claudeLoginHomeIn is the shared-run home under p that holds account's
// managed login, through the place st records. A caller that already holds st
// uses it; the App methods below read st themselves. A name another account's
// login lives under is refused: its home holds that account's login.
func claudeLoginHomeIn(p paths.Paths, st *state.State, account string) (string, error) {
	if err := claudeLoginPlaceTaken(st, constants.ToolClaude, account); err != nil {
		return "", err
	}
	return p.ClaudeSharedRunDir(claudeLoginPlace(st, account)), nil
}

// claudeLoginHome is claudeLoginHomeIn against the current state.
func (app *App) claudeLoginHome(account string) (string, error) {
	st, err := app.loadClaudeLoginState()
	if err != nil {
		return "", err
	}
	return claudeLoginHomeIn(app.Paths, st, account)
}

// selectedClaudeLoginHome is the home holding account's managed login and the
// generation its selector names there, "" when none is selected.
func (app *App) selectedClaudeLoginHome(account string) (loginHome, selected string, err error) {
	if loginHome, err = app.claudeLoginHome(account); err != nil {
		return "", "", err
	}
	selected, err = app.selectedClaudeNativeHome(loginHome)
	return loginHome, selected, err
}

// selectedClaudeLoginGeneration is selectedClaudeLoginHome with the selected
// generation's guarded root.
func (app *App) selectedClaudeLoginGeneration(account string) (loginHome string, generation guardedSourceRoot, err error) {
	if loginHome, err = app.claudeLoginHome(account); err != nil {
		return "", guardedSourceRoot{}, err
	}
	generation, err = app.selectedClaudeNativeGeneration(loginHome)
	return loginHome, generation, err
}

// claudeManagedLineOwner is the account whose managed login line names a
// generation of, or "" when line is no managed line.
func (app *App) claudeManagedLineOwner(line string) (string, error) {
	place := claudeManagedLinePlace(app.Paths, line)
	if place == "" {
		return "", nil
	}
	st, err := app.loadClaudeLoginState()
	if err != nil {
		return "", err
	}
	return claudeLoginOwner(st, place), nil
}

// claudeBoundManagedAccount is the account whose managed login the bound
// directory pinID uses, or "" when it uses none. The line's owner is the
// account the directory's record names when the record names that exact line,
// which keeps a binding a re-render left on an earlier place attributed, and
// otherwise the owner of the place in its path. The fragment must name that
// account or, after a rename, the name the record says it is still bound as.
func claudeBoundManagedAccount(p paths.Paths, st *state.State, pinID, fragmentAccount, line string) string {
	return claudeBoundManagedAccountAt(st, pinID, fragmentAccount, line, claudeManagedLinePlace(p, line))
}

// claudeBoundManagedAccountAt is claudeBoundManagedAccount for the binding
// recorded under key, with line's place already parsed by the caller.
func claudeBoundManagedAccountAt(st *state.State, key, fragmentAccount, line, place string) string {
	if place == "" || fragmentAccount == "" {
		return ""
	}
	record, recorded := st.ClaudeManagedBindings[key]
	owner := claudeLoginOwner(st, place)
	if recorded && record.LoginDir == line {
		owner = record.Account
	}
	if fragmentAccount == owner || recorded && record.Account == owner && record.BoundAs == fragmentAccount {
		return owner
	}
	return ""
}

// renameClaudeLogin carries oldName's managed-login records to newName: every
// binding record, and the place of its login when one exists there. A record
// of a bound directory keeps the name its fragment names in BoundAs, because a
// rename does not rewrite fragments.
func renameClaudeLogin(st *state.State, oldName, newName string, loginExists bool) {
	for key, record := range st.ClaudeManagedBindings {
		if record.Account != oldName {
			continue
		}
		record.Account = newName
		if record.Dir != "" && record.BoundAs == "" {
			record.BoundAs = oldName
		}
		if record.BoundAs == newName {
			record.BoundAs = ""
		}
		st.ClaudeManagedBindings[key] = record
	}
	from := claudeLoginPlace(st, oldName)
	delete(st.ClaudeLoginPlaces, oldName)
	if loginExists && from != newName {
		if st.ClaudeLoginPlaces == nil {
			st.ClaudeLoginPlaces = map[string]state.ClaudeLoginPlace{}
		}
		st.ClaudeLoginPlaces[newName] = state.ClaudeLoginPlace{From: from}
	}
	pruneClaudeLoginPlaces(st)
}

// claudeRenameLease takes the native leases of oldName and newName
// exclusively, as tries, for a rename's state commit: a holder of either has
// resolved a login the rename moves the record of. A data directory that does
// not exist yet holds no managed login to exclude.
func (app *App) claudeRenameLease(ctx context.Context, oldName, newName string) (func(), error) {
	canonical, err := app.withCanonicalClaudeData(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	oldLease, err := canonical.acquireClaudeNativeLease(ctx, oldName, false, false)
	if err != nil {
		return nil, err
	}
	newLease, err := canonical.acquireClaudeNativeLease(ctx, newName, false, false)
	if err != nil {
		oldLease.Release()
		return nil, err
	}
	return func() {
		newLease.Release()
		oldLease.Release()
	}, nil
}

// claudeLoginPlaceHolds reports whether the shared-run home of place holds a
// managed login root, which a rename must keep reachable.
func (app *App) claudeLoginPlaceHolds(place string) bool {
	_, err := os.Lstat(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(place)))
	return err == nil
}

// pruneClaudeLoginPlaces keeps st.ClaudeLoginPlaces nil when it is empty, so
// the state version follows the records it holds.
func pruneClaudeLoginPlaces(st *state.State) {
	if len(st.ClaudeLoginPlaces) == 0 {
		st.ClaudeLoginPlaces = nil
	}
}

// dropClaudeLoginPlace forgets account's recorded place once its login has
// published a generation under its own name: from then on that login is the
// account's, and a binding still on the earlier place stays attributed through
// its record.
func (app *App) dropClaudeLoginPlace(account string) error {
	_, err := app.mutateState(func(st *state.State) {
		delete(st.ClaudeLoginPlaces, account)
		pruneClaudeLoginPlaces(st)
	})
	return err
}

// claudeLoginPlaceTaken refuses giving a Claude account the name another
// account's managed login lives under, which would make two accounts share
// one login. It names the remedy that frees the name.
func claudeLoginPlaceTaken(st *state.State, tool, name string) error {
	if tool != constants.ToolClaude {
		return nil
	}
	owner := claudeLoginOwner(st, name)
	if owner == name {
		return nil
	}
	return errf(constants.ExitUnsafeRefused, "the managed Claude login of claude/%s still lives under the name %s; to free the name, run: %s",
		owner, name, claudeManagedEnrollCommand(owner))
}
