package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// lockNameClaudeUserSettings serializes kae's writers of the real Claude user
// settings reference.
const lockNameClaudeUserSettings = "claude-user-settings"

// claudeUserSettingsRef is the credential directory entry of the real Claude
// user settings: its value and whether the entry exists.
type claudeUserSettingsRef struct {
	Value   string
	Present bool
}

func (app *App) claudeUserSettingsPath() string {
	return filepath.Join(app.realToolHome(constants.ToolClaude), claudeUserSettingsName)
}

// readClaudeUserSettingsRef reads the credential directory entry of the real
// Claude user settings. An absent file has no entry.
func (app *App) readClaudeUserSettingsRef() (claudeUserSettingsRef, error) {
	path := app.claudeUserSettingsPath()
	data, err := readClaudeSettingsFile(path, quotaSourceFileLimit)
	if os.IsNotExist(err) {
		return claudeUserSettingsRef{}, nil
	}
	if err != nil {
		return claudeUserSettingsRef{}, errf(constants.ExitUnsafeRefused, "cannot read the Claude user settings %s", path)
	}
	return claudeUserSettingsRefOf(path, data)
}

func claudeUserSettingsRefOf(path string, data []byte) (claudeUserSettingsRef, error) {
	raw, present, err := patch.GetPointerJSONC(data, claudeUserSettingsCredentialPointer)
	var value string
	if err != nil || (present && json.Unmarshal(raw, &value) != nil) {
		return claudeUserSettingsRef{}, errf(constants.ExitUnsafeRefused, "cannot read %s in the Claude user settings %s",
			claudeadapter.EnvSecureStorageDir, path)
	}
	return claudeUserSettingsRef{Value: value, Present: present}, nil
}

// claudeUserSettingsNamed reports whether the real user settings name a
// credential directory; a file kae cannot read counts as naming one.
func (app *App) claudeUserSettingsNamed() bool {
	ref, err := app.readClaudeUserSettingsRef()
	return err != nil || ref.Present
}

// claudeUserSettingsRefOwned reports whether ref is a value kae wrote: absent,
// or the login directory of the real-home record or the one that record
// replaced. A crash between the record and the file leaves either in place.
func claudeUserSettingsRefOwned(st *state.State, ref claudeUserSettingsRef) bool {
	if !ref.Present {
		return true
	}
	record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]
	return ok && ref.Value != "" && (ref.Value == record.LoginDir || ref.Value == record.Previous)
}

// writeClaudeUserSettingsRef points the real Claude user settings at loginDir,
// a generation of account's managed login, and records it as the real-home
// binding (docs/ADAPTERS.md § User settings reference). It refuses a settings
// file that is a link, not a regular file or owned by another user, and an
// entry kae did not write. Before the write it turns every kae-owned
// configuration directory's link to the file into a copy without the entry,
// and refuses when one is left, so no bound directory or kae launch takes the
// reference over its own credential directory; after the write it renders
// those copies again. The record is written first, naming the value it
// replaces, so a crash between the two leaves a value kae still owns.
func (app *App) writeClaudeUserSettingsRef(account, loginDir string) error {
	held, err := app.acquireNamedLock(lockNameClaudeUserSettings, "another kae process is updating the Claude user settings; retry shortly")
	if err != nil {
		return err
	}
	defer held.Close()
	path := app.claudeUserSettingsPath()
	data, mode, err := readOwnedClaudeUserSettings(path)
	if err != nil {
		return err
	}
	current, err := claudeUserSettingsRefOf(path, data)
	if err != nil {
		return err
	}
	st, err := app.loadState()
	if err != nil {
		return err
	}
	if !claudeUserSettingsRefOwned(st, current) {
		return errf(constants.ExitUnsafeRefused,
			"the Claude user settings %s name %s with a value kae did not write; remove that env entry, then run the command again",
			path, claudeadapter.EnvSecureStorageDir)
	}
	next, err := setClaudeUserSettingsRef(path, data, loginDir)
	if err != nil {
		return err
	}
	if failed, err := app.renderClaudeSettingsCopiesFor(next); err != nil || len(failed) > 0 {
		return claudeSettingsCopiesFailed(failed, err)
	}
	if _, err := app.mutateState(func(st *state.State) {
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingRealHome, state.ClaudeManagedBinding{
			Account: account, LoginDir: loginDir, Previous: current.Value,
		})
	}); err != nil {
		return err
	}
	if err := patch.WriteFileAtomic(path, next, mode); err != nil {
		return l10n.Errorf("write %s: %w", path, err)
	}
	if failed, err := app.renderClaudeSettingsCopies(); err != nil || len(failed) > 0 {
		warnMessage(claudeSettingsCopiesFailed(failed, err))
	}
	return nil
}

// readOwnedClaudeUserSettings reads the real user settings for a write and
// returns the mode to keep. An absent file starts as an empty object.
func readOwnedClaudeUserSettings(path string) ([]byte, os.FileMode, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			return nil, 0, errf(constants.ExitUnsafeRefused, "the Claude home %s does not exist", filepath.Dir(path))
		}
		return []byte("{}\n"), 0o600, nil
	}
	if err != nil {
		return nil, 0, errf(constants.ExitUnsafeRefused, "cannot read the Claude user settings %s", path)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, errf(constants.ExitUnsafeRefused, "the Claude user settings %s is a link; kae does not write through it", path)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || int(stat.Uid) != os.Geteuid() {
		return nil, 0, errf(constants.ExitUnsafeRefused, "the Claude user settings %s is not a regular file of the current user", path)
	}
	data, err := readClaudeSettingsFile(path, quotaSourceFileLimit)
	if err != nil {
		return nil, 0, errf(constants.ExitUnsafeRefused, "cannot read the Claude user settings %s", path)
	}
	return data, info.Mode().Perm(), nil
}

// setClaudeUserSettingsRef returns data with the credential directory entry
// set to value, keeping comments and formatting.
func setClaudeUserSettingsRef(path string, data []byte, value string) ([]byte, error) {
	refusal := errf(constants.ExitUnsafeRefused, "cannot set %s in the Claude user settings %s", claudeadapter.EnvSecureStorageDir, path)
	env, found, err := patch.GetPointerJSONC(data, "/env")
	if err != nil {
		return nil, refusal
	}
	if !found {
		if data, err = patch.SetPointerJSONC(data, "/env", json.RawMessage("{}")); err != nil {
			return nil, refusal
		}
	} else {
		var object map[string]json.RawMessage
		if json.Unmarshal(env, &object) != nil || object == nil {
			return nil, refusal
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, refusal
	}
	next, err := patch.SetPointerJSONC(data, claudeUserSettingsCredentialPointer, encoded)
	if err != nil {
		return nil, refusal
	}
	return next, nil
}

func claudeSettingsCopiesFailed(failed []string, err error) error {
	if err != nil {
		return errf(constants.ExitUnsafeRefused, "cannot list the Claude configuration directories kae prepared: %v", err)
	}
	return errf(constants.ExitUnsafeRefused,
		"cannot replace the link to the Claude user settings in %s; run kae pin there, or kae run --relink-shared-config, then run the command again",
		l10n.List(failed))
}
