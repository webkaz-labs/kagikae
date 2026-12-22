package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/integration"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// lockNameClaudeUserSettings serializes kae's writers of the real Claude user
// settings reference.
const lockNameClaudeUserSettings = "claude-user-settings"

// claudeUserSettingsRef is the credential directory entry of the real Claude
// user settings: its value and whether the entry exists. It is the form a backup
// records the entry in.
type claudeUserSettingsRef = backup.SettingsRef

func (app *App) claudeUserSettingsPath() string {
	return filepath.Join(app.realToolHome(constants.ToolClaude), claudeUserSettingsName)
}

// readClaudeUserSettingsRef reads the credential directory entry of the real
// Claude user settings. An absent file has no entry.
func (app *App) readClaudeUserSettingsRef() (claudeUserSettingsRef, error) {
	return readClaudeUserSettingsRefAt(app.claudeUserSettingsPath())
}

func readClaudeUserSettingsRefAt(path string) (claudeUserSettingsRef, error) {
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

// claudeRealHomeRefLine reports whether credential, the Claude credential
// variable of a process without an isolation variable (claudeGlobalCredential
// checks that), is the reference in
// the real user settings under home, or the value the real-home record says it
// replaced: the ordinary global Claude following kae's reference, not a bound
// shell. A running Claude keeps the replaced value until its next turn.
func claudeRealHomeRefLine(p paths.Paths, home, credential string) bool {
	if credential == "" || home == "" {
		return false
	}
	ref, err := readClaudeUserSettingsRefAt(filepath.Join(home, ".claude", claudeUserSettingsName))
	if err == nil && ref.Present && ref.Value == credential {
		return true
	}
	record, ok := claudeLoginStateForDisplay(p).ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]
	return ok && credential == record.Previous && claudeManagedLinePlace(p, credential) != ""
}

// claudeGlobalCredential gives the Claude credential directory variable of
// env, or "" when it is the one an ordinary Claude carries from kae's user
// settings reference (current or replaced) without an isolation variable: that
// Claude and a shell inside it are the global Claude, not a bound directory.
func claudeGlobalCredential(p paths.Paths, env adapter.Env) string {
	credential := env.Getenv(credentialEnvVar(constants.ToolClaude))
	if env.Getenv(isolationEnvVar(constants.ToolClaude)) == "" && claudeRealHomeRefLine(p, env.Home, credential) {
		return ""
	}
	return credential
}

// claudeChildRoutingOverride reports a Claude authentication override in the
// process environment for a check whose Claude child gets an environment kae
// builds whole: the managed-store quota read and the selected managed login's
// deadline and revision checks. The credential directory variable is no
// override there while claudeGlobalCredential reads it as none, that is with no
// isolation variable and the value of the real user settings reference or the
// one it replaced: a process an ordinary Claude started, such as the menu-bar
// app opened from a Claude terminal, carries it, and no child reads it.
// Managed renewal shares the routing check that calls this but still refuses
// such a process earlier, where it resolves the login item from its own
// environment.
func (app *App) claudeChildRoutingOverride() bool {
	env := app.Env
	if env.Getenv(claudeadapter.EnvSecureStorageDir) != "" && claudeGlobalCredential(app.Paths, env) == "" {
		// Absent, not empty: claudeNativeRoutingOverride checks IsSet.
		getenv, lookup := env.Getenv, env.LookupEnv
		env.Getenv = func(key string) string {
			if key == claudeadapter.EnvSecureStorageDir {
				return ""
			}
			return getenv(key)
		}
		if lookup != nil {
			env.LookupEnv = func(key string) (string, bool) {
				if key == claudeadapter.EnvSecureStorageDir {
					return "", false
				}
				return lookup(key)
			}
		}
	}
	return claudeNativeRoutingOverride(env) || len((claudeadapter.Claude{}).CredentialOverrideWarnings(env)) != 0
}

// claudeUserSettingsNamed reports whether the real user settings name a
// credential directory; a file kae cannot read counts as naming one.
func (app *App) claudeUserSettingsNamed() bool {
	ref, err := app.readClaudeUserSettingsRef()
	return err != nil || ref.Present
}

// claudeUserSettingsReferenced reports whether the real user settings point
// ordinary Claude past the global login item: an entry with a non-empty value.
// A file kae cannot read counts as one.
func (app *App) claudeUserSettingsReferenced() bool {
	ref, err := app.readClaudeUserSettingsRef()
	return err != nil || ref.Present && ref.Value != ""
}

// claudeUserSettingsEmptyAt reports whether the user settings file at path
// holds the empty credential directory value a restore writes, which selects
// the global login: a re-login of the active account leaves it as it is, so
// its remedy adds kae use claude (loginRoute.moveOrdinary). An absent entry,
// another value and a file kae cannot read report false.
func claudeUserSettingsEmptyAt(path string) bool {
	ref, err := readClaudeUserSettingsRefAt(path)
	return err == nil && ref.Present && ref.Value == ""
}

// claudeReferenceStale reports whether the real user settings reference, or
// kae's real-home binding record, names a generation of account's managed
// login other than the selected one: a re-render after a selection change
// could not move it, so ordinary terminals still read the earlier login
// (docs/CLI.md § Automatic login maintenance). It reads the state, the
// selector and the settings file only, and changes nothing; anything it cannot
// read is no finding.
func (app *App) claudeReferenceStale(account string) bool {
	_, selected, err := app.selectedClaudeLoginHome(account)
	if err != nil || selected == "" {
		return false
	}
	if st, err := app.loadState(); err == nil && st != nil {
		record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]
		if ok && record.Account == account && record.LoginDir != "" && !sameClaudeGeneration(app.Paths, record.LoginDir, selected) {
			return true
		}
	}
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || !ref.Present || ref.Value == "" {
		return false
	}
	owner, err := app.claudeManagedLineOwner(ref.Value)
	return err == nil && owner == account && !sameClaudeGeneration(app.Paths, ref.Value, selected)
}

// ordinaryClaudeReadsManagedLogin reports whether the real user settings name
// one of kae's managed logins, which the ordinary terminal then reads instead
// of the global login. Settings kae cannot read count as no.
func (app *App) ordinaryClaudeReadsManagedLogin() bool {
	ref, err := app.readClaudeUserSettingsRef()
	return err == nil && ref.Present && claudeManagedLinePlace(app.Paths, ref.Value) != ""
}

// claudeUserSettingsReferenceAccount is the account whose managed login the real
// user settings name while kae's real-home record names it too, so ordinary
// terminals use it and its managed login moves with the account's selection. It
// is "" when rows, read through key as (tool, account), list no claude account,
// which leaves the Claude home unread; when the entry is absent, empty, no
// managed login or unreadable; and when the record is missing or names another
// account, as after an older kae rewrote state.json.
func claudeUserSettingsReferenceAccount[T any](app *App, st *state.State, rows []T, key func(T) (string, string)) string {
	if !slices.ContainsFunc(rows, func(row T) bool { tool, _ := key(row); return tool == constants.ToolClaude }) {
		return ""
	}
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil {
		return ""
	}
	account := claudeManagedLineAccountIn(app.Paths, st, ref.Value)
	if record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]; account == "" || !ok || record.Account != account {
		return ""
	}
	return account
}

// userSettingsReferenceRow reports whether a listed row is the referenced claude
// account (claudeUserSettingsReferenceAccount).
func userSettingsReferenceRow(tool constants.ToolName, account, referenced string) bool {
	return tool == constants.ToolClaude && referenced != "" && account == referenced
}

// claudeKaeReferenceFile is the real user settings file while its credential
// directory entry holds a value kae wrote, "" otherwise: the entry the
// authentication override checks of kae's own launches leave out
// (checkClaudeAuthSettingsFiles). A file or state kae cannot read counts as
// holding none, so the entry stays an override.
func (app *App) claudeKaeReferenceFile() string {
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || !ref.Present {
		return ""
	}
	st, err := app.loadState()
	if err != nil || !claudeUserSettingsRefOwned(app.Paths, st, ref) {
		return ""
	}
	return app.claudeUserSettingsPath()
}

// claudeUserSettingsRefOwned reports whether ref is a value kae wrote: absent,
// the login directory of the real-home record or the one that record replaced
// (a crash between the record and the file leaves either in place), or a
// generation of a managed login, which only kae renders and which stays kae's
// when an older kae rewrote state.json without the record.
func claudeUserSettingsRefOwned(p paths.Paths, st *state.State, ref claudeUserSettingsRef) bool {
	if !ref.Present {
		return true
	}
	if ref.Value != "" && claudeManagedLinePlace(p, ref.Value) != "" {
		return true
	}
	// An empty value is kae's only as the record names it: a restore wrote it. A
	// write that replaced no entry records an empty Previous that names nothing.
	record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]
	return ok && (ref.Value == record.LoginDir || !record.PreviousAbsent && ref.Value == record.Previous)
}

// claudeUserSettingsAttempts bounds how often a reference write starts over
// because the settings file changed between its read and its replace.
const claudeUserSettingsAttempts = 3

// writeClaudeUserSettingsRef points the real Claude user settings at loginDir,
// a generation of account's managed login, and records it as the real-home
// binding (docs/ADAPTERS.md § User settings reference). It refuses an empty
// loginDir, a settings file that is a link, not a regular file, owned by
// another user or hard-linked elsewhere, and an entry kae did not write.
// Before the write it turns every kae-owned configuration directory's link to
// the file into a copy without the entry, and refuses when one is left, so no
// bound directory or kae launch takes the reference over its own credential
// directory; after the write it renders those copies again. The record is
// written first, naming the value it replaces, so a crash between the two
// leaves a value kae still owns. A file that changed after it was read, such
// as a setting Claude wrote meanwhile, starts the write over.
func (app *App) writeClaudeUserSettingsRef(account, loginDir string) error {
	if loginDir == "" {
		return errf(constants.ExitUnsafeRefused, "kae has no managed Claude login of claude/%s to name in the user settings", account)
	}
	return app.writeClaudeUserSettingsValue(account, loginDir)
}

// writeClaudeUserSettingsValue is writeClaudeUserSettingsRef for any value: a
// restore writes the empty value, which selects the ordinary login, with no
// account.
func (app *App) writeClaudeUserSettingsValue(account, loginDir string) error {
	held, err := app.acquireNamedLock(lockNameClaudeUserSettings, "another kae process is updating the Claude user settings; retry shortly")
	if err != nil {
		return err
	}
	defer held.Close()
	for attempt := 1; ; attempt++ {
		err := app.writeClaudeUserSettingsRefOnce(account, loginDir)
		if !errors.Is(err, integration.ErrChanged) {
			return err
		}
		if attempt == claudeUserSettingsAttempts {
			return errf(constants.ExitLockBusy, "the Claude user settings %s kept changing while kae wrote them; retry shortly", app.claudeUserSettingsPath())
		}
	}
}

// claudeUserSettingsWrite is a checked write of the reference: the file as read,
// the entry it holds and the document that names the new value.
type claudeUserSettingsWrite struct {
	file    integration.File
	current claudeUserSettingsRef
	next    []byte
}

// planClaudeUserSettingsWrite reads the real user settings and checks that kae may
// set the reference to loginDir: the file is kae's to write and its entry holds a
// value kae wrote. It writes nothing.
func (app *App) planClaudeUserSettingsWrite(loginDir string) (claudeUserSettingsWrite, error) {
	path := app.claudeUserSettingsPath()
	file, err := readOwnedClaudeUserSettings(path)
	if err != nil {
		return claudeUserSettingsWrite{}, err
	}
	data := file.Content
	if !file.Exists {
		data = []byte("{}\n")
	}
	current, err := claudeUserSettingsRefOf(path, data)
	if err != nil {
		return claudeUserSettingsWrite{}, err
	}
	st, err := app.loadState()
	if err != nil {
		return claudeUserSettingsWrite{}, err
	}
	if !claudeUserSettingsRefOwned(app.Paths, st, current) {
		return claudeUserSettingsWrite{}, errf(constants.ExitUnsafeRefused,
			"the Claude user settings %s name %s with a value kae did not write; remove that env entry, then run the command again",
			path, claudeadapter.EnvSecureStorageDir)
	}
	next, err := setClaudeUserSettingsRef(path, data, loginDir)
	if err != nil {
		return claudeUserSettingsWrite{}, err
	}
	return claudeUserSettingsWrite{file: file, current: current, next: next}, nil
}

func (app *App) writeClaudeUserSettingsRefOnce(account, loginDir string) error {
	write, err := app.planClaudeUserSettingsWrite(loginDir)
	if err != nil {
		return err
	}
	file, current, next := write.file, write.current, write.next
	if failed, err := app.renderClaudeSettingsCopiesFor(next); err != nil || len(failed) > 0 {
		return claudeSettingsCopiesFailed(failed, err)
	}
	if _, err := app.mutateState(func(st *state.State) {
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingRealHome, state.ClaudeManagedBinding{
			Account: account, LoginDir: loginDir, Previous: current.Value, PreviousAbsent: !current.Present,
		})
	}); err != nil {
		return err
	}
	if err := replaceClaudeUserSettings(file, next); err != nil {
		return err
	}
	if failed, err := app.renderClaudeSettingsCopies(); err != nil || len(failed) > 0 {
		warnMessage(claudeSettingsCopiesFailed(failed, err))
	}
	return nil
}

// replaceClaudeUserSettings writes next over the settings file read as file,
// after reading it again: integration.ErrChanged when it changed meanwhile.
// An existing file keeps its mode; a new one is private.
func replaceClaudeUserSettings(file integration.File, next []byte) error {
	if file.Exists {
		err := file.Apply(next)
		if err != nil && !errors.Is(err, integration.ErrChanged) {
			return l10n.Errorf("write %s: %w", file.Path, err)
		}
		return err
	}
	if _, err := os.Lstat(file.Path); !os.IsNotExist(err) {
		return integration.ErrChanged
	}
	if err := patch.WriteFileAtomic(file.Path, next, 0o600); err != nil {
		return l10n.Errorf("write %s: %w", file.Path, err)
	}
	return nil
}

// readOwnedClaudeUserSettings reads the real user settings for a write. An
// absent file is returned as not existing.
func readOwnedClaudeUserSettings(path string) (integration.File, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			return integration.File{}, errf(constants.ExitUnsafeRefused, "the Claude home %s does not exist", filepath.Dir(path))
		}
		return integration.File{Path: path}, nil
	}
	if err != nil {
		return integration.File{}, errf(constants.ExitUnsafeRefused, "cannot read the Claude user settings %s", path)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return integration.File{}, errf(constants.ExitUnsafeRefused, "cannot read the Claude user settings %s", path)
		}
		return integration.File{}, errf(constants.ExitUnsafeRefused,
			"the Claude user settings %s is a link to %s, and kae does not write through a link; replace the link with a copy of that file, then run the command again", path, target)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 {
		return integration.File{}, errf(constants.ExitUnsafeRefused, "the Claude user settings %s is not a regular file of the current user with one link", path)
	}
	file, err := integration.Read(path)
	if err != nil || !file.Exists {
		return integration.File{}, errf(constants.ExitUnsafeRefused, "cannot read the Claude user settings %s", path)
	}
	return file, nil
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

// realHomeRefChecks reports the reference kae wrote into the real user
// settings as managed_binding when it names a generation other than the
// selected one of its account, or an account without a selected managed login
// (docs/ADAPTERS.md § User settings reference). A value that is not a managed
// generation is the user's and reports nothing.
func (app *App) realHomeRefChecks(ctx context.Context) []adapter.Check {
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || !ref.Present {
		return nil
	}
	place := claudeManagedLinePlace(app.Paths, ref.Value)
	if place == "" {
		return nil
	}
	recorded := claudeLoginStateForDisplay(app.Paths)
	account := claudeLoginOwner(recorded, place)
	selected, err := app.selectedManagedLogin(ctx, recorded, account)
	var msg message
	switch {
	case err != nil:
		// A selection kae cannot read says nothing about the reference.
		return nil
	case selected == "":
		msg = msgf("the Claude user settings use the managed Claude login of claude/%s, but kae finds no selected managed login; run: %s",
			account, claudeReloginCommand(account))
	case !sameClaudeGeneration(app.Paths, selected, ref.Value):
		msg = msgf("the Claude user settings do not name the selected managed Claude login of claude/%s as kae renders it; to point them at it, run: %s",
			account, claudeManagedUseCommand(account))
	default:
		return nil
	}
	return []adapter.Check{{Tool: constants.ToolClaude, Code: constants.CheckManagedBinding, Status: constants.StatusWarn, Message: msg}}
}
