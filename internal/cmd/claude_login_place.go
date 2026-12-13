package cmd

import (
	"os"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// A managed login lives in the shared-run home of the account name that made
// it, and Claude names its Keychain item from that path, so kae account rename
// leaves it there. state.ClaudeLoginPlaces records the move for the renamed
// account until it makes a login of its own (docs/ADAPTERS.md § Managed login
// source). These helpers are the only readers of that record.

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

// loadClaudeLoginState reads the records the attribution of a managed line
// needs. A state kae cannot read attributes every line to the name in its
// path, as before any rename.
func (app *App) loadClaudeLoginState() *state.State {
	st, err := app.loadState()
	if err != nil {
		return state.New()
	}
	return st
}

// claudeManagedLineOwner is the account whose managed login line names a
// generation of, or "" when line is no managed line.
func (app *App) claudeManagedLineOwner(line string) string {
	place := claudeManagedLinePlace(app.Paths, line)
	if place == "" {
		return ""
	}
	return claudeLoginOwner(app.loadClaudeLoginState(), place)
}

// claudeBoundManagedAccount is the account whose managed login the bound
// directory pinID uses, or "" when it uses none: its Claude line names a
// generation that account owns, and its fragment names that account or, after
// a rename, the name the directory's record says it is still bound as.
func claudeBoundManagedAccount(p paths.Paths, st *state.State, pinID, fragmentAccount, line string) string {
	place := claudeManagedLinePlace(p, line)
	if place == "" || fragmentAccount == "" {
		return ""
	}
	owner := claudeLoginOwner(st, place)
	if fragmentAccount == owner {
		return owner
	}
	if record, ok := st.ClaudeManagedBindings[pinID]; ok && record.Account == owner && record.BoundAs == fragmentAccount {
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
	if len(st.ClaudeLoginPlaces) == 0 {
		st.ClaudeLoginPlaces = nil
	}
}

// claudeLoginPlaceHolds reports whether the shared-run home of place holds a
// managed login root, which a rename must keep reachable.
func (app *App) claudeLoginPlaceHolds(place string) bool {
	_, err := os.Lstat(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(place)))
	return err == nil
}

// releaseClaudeLoginPlace drops account's login place once no binding record
// of account names a generation there: its bindings have moved to the login
// it made under its own name.
func (app *App) releaseClaudeLoginPlace(account string) error {
	_, err := app.mutateState(func(st *state.State) {
		place, ok := st.ClaudeLoginPlaces[account]
		if !ok {
			return
		}
		for _, record := range st.ClaudeManagedBindings {
			if record.Account == account && claudeManagedLinePlace(app.Paths, record.LoginDir) == place.From {
				return
			}
		}
		delete(st.ClaudeLoginPlaces, account)
		if len(st.ClaudeLoginPlaces) == 0 {
			st.ClaudeLoginPlaces = nil
		}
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
