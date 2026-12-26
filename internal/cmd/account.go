package cmd

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// cmdAccount manages captured account lifecycle:
//
//	kae account rm <tool> <account> [--force] [--dry-run]
//	kae account rename <tool> <old> <new> [--dry-run]
//	kae account set-identity <tool> <account> <value> [--dry-run]
//
// (kae accounts, plural, lists them.)
func cmdAccount(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) == 0 {
		return usageLine("account rm|rename|set-identity ...")
	}
	switch args[0] {
	case "rm", "remove":
		return cmdAccountRm(ctx, args[1:], newApp)
	case "rename", "mv":
		return cmdAccountRename(ctx, args[1:], newApp)
	case "set-identity":
		return cmdAccountSetIdentity(ctx, args[1:], newApp)
	case "add", "new", "create":
		return noSubcommand("account", args[0], "rm, rename, set-identity", msgf("to register an account, run: kae add <tool> <account>"))
	case "list", "ls":
		return noSubcommand("account", args[0], "rm, rename, set-identity", listAccountsRemedy())
	default:
		return usageError("unknown account subcommand %q (rm, rename, set-identity)", args[0])
	}
}

type accountRmReport struct {
	SchemaVersion   int                       `json:"schema_version"`
	OK              bool                      `json:"ok"`
	DryRun          bool                      `json:"dry_run"`
	Tool            string                    `json:"tool"`
	Account         string                    `json:"account"`
	SecretsRemoved  int                       `json:"secrets_removed"`
	ProfilesUpdated reportschema.List[string] `json:"profiles_updated"`
	ActiveCleared   bool                      `json:"active_cleared"`
	// OrphanKeys names the secret items removed for an account that has no record.
	OrphanKeys []string `json:"orphan_keys,omitempty"`
	// orphanDir is the snapshot directory, for display, that was confirmed gone.
	orphanDir string
}

// setKeys records the secret items the removal deletes.
func (r *accountRmReport) setKeys(keys []string, orphan bool) {
	r.SecretsRemoved = len(keys)
	if orphan {
		r.OrphanKeys = keys
	}
}

func cmdAccountRm(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	force := false
	opts, ok := parseCommon("account rm", flags, true, func(fs *flag.FlagSet) {
		registerAccountRmFlags(fs, &force)
	})
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 2 {
		return usageLine("account rm <tool> <account> [--force]")
	}
	tool, accountName := positionals[0], positionals[1]
	report, err := buildAccountRm(ctx, newApp(opts.ConfigPath), opts, tool, accountName, force)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printAccountRm(report)
	return constants.ExitOK
}

func buildAccountRm(ctx context.Context, app *App, opts commonOpts, tool, accountName string, force bool) (*accountRmReport, error) {
	tool, err := canonicalToolAccount(tool, accountName)
	if err != nil {
		return nil, err
	}
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	acc, found, err := account.Load(app.Paths.AccountDir(tool, accountName))
	if err != nil {
		return nil, err
	}
	// Without a record, only the leftover secret items of that name can be removed.
	orphan := !found
	keys := snapshotSecretKeys(acc)
	if orphan {
		be, err := app.secretBackend()
		if err != nil {
			return nil, errAccountNotRegistered(tool, accountName)
		}
		if keys, err = app.orphanSecretKeys(ctx, be, tool, accountName); err != nil {
			return nil, err
		}
	}
	if err := validateAccountSecretRefs(acc, tool, accountName); err != nil {
		return nil, err
	}

	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	active := st.Active[tool] == accountName
	profiles := app.profilesReferencing(tool, accountName)

	report := &accountRmReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Tool: tool, Account: accountName,
		ProfilesUpdated: profiles, ActiveCleared: active,
		orphanDir: app.displayPath(app.Paths.AccountDir(tool, accountName)),
	}
	report.setKeys(keys, orphan)
	if err := app.codexAppAccountPreflight(ctx, tool, accountName); err != nil {
		return nil, err
	}
	if opts.DryRun {
		if err := app.accountRmIsolationPreflight(st, tool, accountName); err != nil {
			return nil, err
		}
		if active && !force {
			return nil, accountRmActiveError(tool, accountName)
		}
		return report, nil
	}
	if app.beforeAccountMutationLocksForTest != nil {
		app.beforeAccountMutationLocksForTest()
	}

	lifecycleLocks, err := app.acquireIsolationLifecycleWriters([]string{tool})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(lifecycleLocks)

	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)
	cfgLock, err := app.acquireConfigLock()
	if err != nil {
		return nil, err
	}
	defer cfgLock.Release()

	if tool == constants.ToolCodex {
		appLock, err := app.acquireCodexAppLock(accountName)
		if err != nil {
			return nil, err
		}
		defer appLock.Release()
		if err := app.codexAppAccountPreflight(ctx, tool, accountName); err != nil {
			return nil, err
		}
	}

	// The reads above are only an optimistic dry-run/report snapshot. Capture,
	// config edits, and switches can all complete before these locks are held.
	// Nothing below may use those stale copies to authorize deletion.
	lockedAcc, found, err := account.Load(app.Paths.AccountDir(tool, accountName))
	if err != nil {
		return nil, err
	}
	switch {
	case orphan && found:
		return nil, errf(constants.ExitUnsafeRefused,
			"%s/%s was registered while kae was about to remove its leftover secret items, so nothing was removed; %s",
			tool, accountName, listAccountsRemedy())
	case !orphan && !found:
		return nil, errAccountNotRegistered(tool, accountName)
	}
	acc = lockedAcc
	if err := validateAccountSecretRefs(acc, tool, accountName); err != nil {
		return nil, err
	}

	lockedConfig, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return nil, l10n.Errorf("reload config before account removal: %w", err)
	}
	// A missing file legitimately means the already-loaded defaults. Direct App
	// tests also inject the file backend there without materializing config.toml.
	if _, statErr := os.Stat(app.ConfigPath); os.IsNotExist(statErr) {
		lockedConfig = app.Config
	} else if statErr != nil {
		return nil, l10n.Errorf("stat config before account removal: %w", statErr)
	}
	profiles = profilesReferencing(lockedConfig, tool, accountName)
	report.ProfilesUpdated = profiles
	matchConfig := lockedConfig

	// The lifecycle lock excludes use-i and every run-i child for this tool;
	// the tool lock excludes shared switches. Keep one state-lock lifetime from
	// the authoritative preflight through the config edit and state save. A busy
	// state writer is therefore discovered before the first mutation, never
	// after config.toml has already changed.
	var be secret.Backend
	if _, err := app.mutateStateChecked(func(st *state.State) error {
		if err := app.accountRmIsolationPreflight(st, tool, accountName); err != nil {
			return err
		}
		active = st.Active[tool] == accountName
		report.ActiveCleared = active
		if active && !force {
			return accountRmActiveError(tool, accountName)
		}
		// Resolve only after config and state have been re-read under their
		// locks; a refusal must not touch the secret backend.
		be, err = app.secretBackendForConfig(lockedConfig)
		if err != nil {
			return err
		}
		keys = snapshotSecretKeys(acc)
		if orphan {
			if keys, err = app.orphanSecretKeys(ctx, be, tool, accountName); err != nil {
				return err
			}
		}
		report.setKeys(keys, orphan)
		if len(profiles) > 0 {
			if err := app.editConfig(func(e *config.Editor) {
				for _, name := range profiles {
					e.RemoveProfileAccount(name, tool)
				}
			}); err != nil {
				return err
			}
			matchConfig = app.Config
			if app.afterAccountRmConfigEditForTest != nil {
				app.afterAccountRmConfigEditForTest()
			}
		}
		if tool == constants.ToolClaude {
			// The login place of a removed account names nobody any more.
			delete(st.ClaudeLoginPlaces, accountName)
			pruneClaudeLoginPlaces(st)
		}
		report.ActiveCleared = st.Active[tool] == accountName
		if !report.ActiveCleared {
			return nil
		}
		delete(st.Active, tool)
		st.ActiveProfile = matchConfig.MatchProfile(st.Active)
		return nil
	}); err != nil {
		return nil, err
	}

	// Logical removal above precedes physical cleanup (snapshot secrets, dir).
	// Secret refs go before the dir so a partial backend failure leaves the
	// metadata needed to retry; missing ref deletion is idempotent.
	if tool == constants.ToolCodex {
		if err := app.deletePreparedCodexLogin(ctx, be, accountName); err != nil {
			return nil, err
		}
		if err := app.removeCodexRunCopy(ctx, accountName); err != nil {
			return nil, l10n.Errorf("remove the login copy of codex/%s: %w", accountName, err)
		}
	}
	for _, key := range keys {
		if err := be.Delete(ctx, key); err != nil {
			return nil, l10n.Errorf("delete secret %s: %w", key, err)
		}
	}
	if !orphan {
		if err := os.RemoveAll(app.Paths.AccountDir(tool, accountName)); err != nil {
			return nil, l10n.Errorf("remove snapshot dir: %w", err)
		}
	}
	app.warnPinnedAccountGone(tool, accountName, "")
	return report, nil
}

// snapshotSecretKeys lists the secret items acc's record names.
func snapshotSecretKeys(acc account.Account) []string {
	keys := make([]string, 0, len(acc.Artifacts))
	for _, name := range acc.ArtifactNames() {
		keys = append(keys, acc.Artifacts[name].SecretRef)
	}
	return keys
}

// orphanSecretKeys lists the account keys be stores for tool/name, an account that has
// no record. It answers "not registered" when there are none, or when be cannot list
// them or keeps them outside the data directory, and refuses while the account's
// directory is not confirmed gone.
func (app *App) orphanSecretKeys(ctx context.Context, be secret.Backend, tool, name string) ([]string, error) {
	enum, ok := be.(secret.Enumerator)
	if !ok || !app.storeInDataDir(be) {
		return nil, errAccountNotRegistered(tool, name)
	}
	keys, err := enum.Keys(ctx)
	if err != nil {
		return nil, errf(constants.ExitSecretStore,
			"account %s/%s is not registered, and kae could not list the secret store to look for its leftover items, so nothing was removed: %w",
			tool, name, err)
	}
	keys = slices.DeleteFunc(slices.Clone(keys), func(key string) bool {
		keyTool, keyName, ok := secret.AccountKey(key)
		return !ok || keyTool != tool || keyName != name
	})
	if len(keys) == 0 {
		return nil, errAccountNotRegistered(tool, name)
	}
	if kept := app.accountDirKept(tool, name); kept != nil {
		return nil, kept
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}

// storeInDataDir reports whether be keeps its items inside this data directory. Only
// then do the account records here speak for every item in it.
func (app *App) storeInDataDir(be secret.Backend) bool {
	store, ok := be.(secret.DirStore)
	if !ok {
		return false
	}
	rel, err := filepath.Rel(app.Paths.DataDir, store.StoreDir())
	return err == nil && filepath.IsLocal(rel)
}

// accountDirKept is the refusal to treat the secret items of tool/name as leftovers
// while its snapshot directory is there or cannot be told gone, and nil once it is
// confirmed gone: accounts/ can be read, and the tool's directory is missing or can be
// read without the account's in it.
func (app *App) accountDirKept(tool, name string) *cmdError {
	dir := app.Paths.AccountDir(tool, name)
	unclear := func(path string, err error) *cmdError {
		var cause *fs.PathError
		if errors.As(err, &cause) {
			err = cause.Err
		}
		return errf(constants.ExitUnsafeRefused,
			"kae keeps the secret items of %s/%s: it cannot tell whether the snapshot directory is gone, because %s cannot be checked: %w; correct that path, then run: kae doctor",
			tool, name, app.displayPath(path), err)
	}
	if _, err := os.ReadDir(app.Paths.AccountsDir()); err != nil {
		return unclear(app.Paths.AccountsDir(), err)
	}
	toolDir := filepath.Dir(dir)
	if _, err := os.Lstat(toolDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if _, err := os.ReadDir(toolDir); err != nil {
		return unclear(toolDir, err)
	}
	switch _, err := os.Lstat(dir); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return unclear(dir, err)
	}
	return errf(constants.ExitUnsafeRefused,
		"kae keeps the secret items of %s/%s: its snapshot directory %s is still there without an account.toml; restore that file to keep the account, or to remove the items, delete that directory, then run: kae account rm %s %s",
		tool, name, app.displayPath(dir), tool, name)
}

func accountRmActiveError(tool, accountName string) error {
	return errf(constants.ExitUnsafeRefused,
		"%s/%s is the active account; switch away first or rerun with --force", tool, accountName)
}

// validateAccountSecretRefs refuses metadata that could redirect an account
// lifecycle operation into another account's secret namespace. The command's
// tool/account arguments and the artifact map key are the authority; SecretRef
// is derived metadata and is never trusted as a backend address.
func validateAccountSecretRefs(acc account.Account, tool, accountName string) error {
	for _, artifactName := range acc.ArtifactNames() {
		got := acc.Artifacts[artifactName].SecretRef
		want := account.SecretRef(tool, accountName, artifactName)
		if got != want {
			return errf(constants.ExitUnsafeRefused,
				"account %s/%s has inconsistent secret_ref metadata", tool, accountName)
		}
	}
	return nil
}

// errAccountExists is the refusal for a rename onto a name that is taken.
func errAccountExists(tool, accountName string) *cmdError {
	return errf(constants.ExitUnsafeRefused, "account %s/%s already exists", tool, accountName)
}

// errAccountRecord is the refusal for tool/name when its record does not load
// (cause) or loads under another name. Without a record of that exact name the
// account is not registered; otherwise the file is there to correct.
func (app *App) errAccountRecord(tool, name string, cause error) *cmdError {
	record := filepath.Join(app.Paths.AccountDir(tool, name), "account.toml")
	if _, err := os.Lstat(record); errors.Is(err, fs.ErrNotExist) || !app.accountDirListed(tool, name) {
		return errAccountNotRegistered(tool, name)
	}
	// The reason alone: account.Load and a failed read put the path before it.
	var read *fs.PathError
	var parse *l10n.Error
	switch {
	case cause == nil:
		cause = l10n.Errorf("the file does not name this account")
	case errors.As(cause, &read):
		cause = read.Err
	case errors.As(cause, &parse) && len(parse.Unwrap()) == 1:
		cause = parse.Unwrap()[0]
	}
	return errf(constants.ExitUnsafeRefused, "cannot verify the registered account %s/%s: %s: %w; correct that file, then run the command again",
		tool, name, app.displayPath(record), cause)
}

// errAccountNotRegistered is the not-found error for a name kae has no account
// under. It names the command that lists the registered names and never a
// candidate: account names are not suggested (docs/CLI.md § Did-you-mean hints).
func errAccountNotRegistered(tool, accountName string) *cmdError {
	return errf(constants.ExitNotFound, "account %s/%s is not registered; %s", tool, accountName, listAccountsRemedy())
}

// listAccountsRemedy names the command that shows every registered account.
func listAccountsRemedy() message { return msgf("to list accounts, run: kae accounts") }

func (app *App) accountRmIsolationPreflight(st *state.State, tool, accountName string) error {
	consistent, fragmentErr := app.globalFragmentConsistent(st)
	switch {
	case fragmentErr != nil:
		return errf(constants.ExitUnsafeRefused, refuseRmFragmentUnreadable,
			fragmentErr, tool, accountName, tool, accountName)
	case !consistent:
		return errf(constants.ExitUnsafeRefused, refuseRmFragmentMismatch,
			tool, accountName, tool, accountName)
	case st.Synced[tool] == accountName:
		return errf(constants.ExitUnsafeRefused, refuseRmGloballyIsolated,
			tool, accountName, tool, accountName, tool, accountName)
	case tool == constants.ToolClaude && app.claudeRealHomeRefNames(st, accountName):
		return errf(constants.ExitUnsafeRefused, refuseRmUserSettingsRef, tool, accountName, tool, accountName)
	}
	return nil
}

// claudeRealHomeRefNames reports whether the real-home record, or a readable
// reference in the real user settings to a managed generation, names account;
// a file kae cannot read does not stop the removal (docs/ADAPTERS.md § User
// settings reference).
func (app *App) claudeRealHomeRefNames(st *state.State, account string) bool {
	if record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]; ok && record.Account == account {
		return true
	}
	ref, err := app.readClaudeUserSettingsRef()
	return err == nil && claudeManagedLineAccountIn(app.Paths, st, ref.Value) == account
}

// The account rm and rename refusals while global isolated mode is involved. Each
// meaning has its own constant format, built from shared constant clauses, so the
// words are never assembled from arguments.
const (
	stopIsolatedHomes = "stop every process using isolated homes, then run: kae use -s %s %s (regenerates it from state), then run: "
	stopThatHome      = "stop every process using that isolated home (including `kae run -i` children and terminals activated by `kae use -i`), then run: kae use -s %s %s, "
	forceNoBypass     = "; --force does not bypass this isolation guard"

	refuseRmFragmentUnreadable = "the global isolated fragment cannot be read: %v, so account paths cannot be removed safely; " +
		stopIsolatedHomes + "kae account rm %s %s" + forceNoBypass
	refuseRmFragmentMismatch = "the global isolated fragment does not match state.synced, so account paths cannot be removed safely; " +
		stopIsolatedHomes + "kae account rm %s %s" + forceNoBypass
	refuseRmGloballyIsolated = "account %s/%s is selected by global isolated mode; " + stopThatHome +
		"then switch away or intentionally use --force, then run: kae account rm %s %s" + forceNoBypass

	refuseRmUserSettingsRef = "the Claude user settings point ordinary claude at the managed login of %s/%s; switch the global login to another account, or remove that env entry, first, then run: kae account rm %s %s; --force does not bypass this guard"

	refuseRenameFragmentUnreadable = "the global isolated fragment cannot be read: %v, so account paths cannot be changed safely; " +
		stopIsolatedHomes + "kae account rename %s %s %s"
	refuseRenameFragmentMismatch = "the global isolated fragment does not match state.synced, so account paths cannot be changed safely; " +
		stopIsolatedHomes + "kae account rename %s %s %s"
	refuseRenameGloballyIsolated = "account %s/%s is selected by global isolated mode; " + stopThatHome +
		"then run: kae account rename %s %s %s"
)

func printAccountRm(r *accountRmReport) {
	if r.DryRun {
		reportf("Would remove %s/%s (%d secret item(s))", r.Tool, r.Account, r.SecretsRemoved)
	} else {
		reportf("Removed %s/%s (%d secret item(s))", r.Tool, r.Account, r.SecretsRemoved)
	}
	if len(r.OrphanKeys) > 0 {
		reportf("  not a registered account (no record at %s); leftover secret item(s): %s", r.orphanDir, l10n.List(r.OrphanKeys))
	}
	if len(r.ProfilesUpdated) > 0 {
		reportf("  dropped the %s reference from profile(s): %s", r.Tool, l10n.List(r.ProfilesUpdated))
	}
	if r.ActiveCleared {
		reportf("  cleared the active %s account in state", r.Tool)
	}
}

type accountRenameReport struct {
	SchemaVersion   int                       `json:"schema_version"`
	OK              bool                      `json:"ok"`
	DryRun          bool                      `json:"dry_run"`
	Tool            string                    `json:"tool"`
	Old             string                    `json:"old"`
	New             string                    `json:"new"`
	SecretsMoved    int                       `json:"secrets_moved"`
	ProfilesUpdated reportschema.List[string] `json:"profiles_updated"`
	ActiveUpdated   bool                      `json:"active_updated"`
}

func cmdAccountRename(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("account rename", flags, true, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 3 {
		return usageLine("account rename <tool> <old> <new>")
	}
	tool, oldName, newName := positionals[0], positionals[1], positionals[2]
	report, err := buildAccountRename(ctx, newApp(opts.ConfigPath), opts, tool, oldName, newName)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printAccountRename(report)
	return constants.ExitOK
}

func buildAccountRename(ctx context.Context, app *App, opts commonOpts, tool, oldName, newName string) (*accountRenameReport, error) {
	tool, err := resolveToolArg(tool)
	if err != nil {
		return nil, err
	}
	if err := validateToolAccount(tool, oldName); err != nil {
		return nil, err
	}
	if err := validateToolAccount(tool, newName); err != nil {
		return nil, err
	}
	if oldName == newName {
		return nil, errf(constants.ExitUsage, "old and new account names are the same (%q)", oldName)
	}
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	acc, found, err := account.Load(app.Paths.AccountDir(tool, oldName))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errAccountNotRegistered(tool, oldName)
	}
	if err := validateAccountSecretRefs(acc, tool, oldName); err != nil {
		return nil, err
	}
	if _, exists, err := account.Load(app.Paths.AccountDir(tool, newName)); err != nil {
		return nil, err
	} else if exists {
		return nil, errAccountExists(tool, newName)
	}

	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	activeUpdate := st.Active[tool] == oldName
	profiles := app.profilesReferencing(tool, oldName)

	report := &accountRenameReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Tool: tool, Old: oldName, New: newName,
		SecretsMoved: len(acc.ArtifactNames()), ProfilesUpdated: profiles,
		ActiveUpdated: activeUpdate,
	}
	if err := app.codexAppAccountPreflight(ctx, tool, newName); err != nil {
		return nil, err
	}
	if opts.DryRun {
		consistent, fragmentErr := app.globalFragmentConsistent(st)
		if fragmentErr != nil || !consistent {
			return nil, accountRenameGlobalIsolationMismatchError(tool, oldName, newName, fragmentErr)
		}
		if st.Synced[tool] == oldName {
			return nil, accountRenameGloballyIsolatedError(tool, oldName, newName)
		}
		if err := renameLoginPlaceRefusal(st, tool, oldName, newName); err != nil {
			return nil, err
		}
		return report, nil
	}
	if app.beforeAccountMutationLocksForTest != nil {
		app.beforeAccountMutationLocksForTest()
	}

	// Isolation lifecycle is outermost: run-i holds its shared side for the child,
	// while use-i takes the same exclusive side before materializing or recording a
	// path. Taking it before tool/config/state keeps the global lock order acyclic.
	lifecycleLocks, err := app.acquireIsolationLifecycleWriters([]string{tool})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(lifecycleLocks)

	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)
	cfgLock, err := app.acquireConfigLock()
	if err != nil {
		return nil, err
	}
	defer cfgLock.Release()
	// The old and new names' native leases, tries held exclusively until the
	// state commit, exclude every launch, adoption, renewal and enrollment
	// that resolved either name's login and has not written back yet: each
	// holds its account's lease, shared or exclusively, until its record write.
	// Taken before any change, so a busy lease refuses a rename that changed
	// nothing.
	if tool == constants.ToolClaude {
		lease, err := app.claudeRenameLease(ctx, oldName, newName)
		if err != nil {
			return nil, err
		}
		defer lease()
	}

	var codexApps []codexAppHome
	if tool == constants.ToolCodex {
		for _, name := range slices.Sorted(slices.Values([]string{oldName, newName})) {
			appLock, err := app.acquireCodexAppLock(name)
			if err != nil {
				return nil, err
			}
			defer appLock.Release()
		}
		if err := app.codexAppAccountPreflight(ctx, tool, newName); err != nil {
			return nil, err
		}
		if codexApps, err = app.codexAppHomesOf(ctx, oldName); err != nil {
			return nil, err
		}
	}

	// The optimistic reads above make dry-run and the common error paths cheap,
	// but they cannot authorize a mutation: a capture or another rename may have
	// changed either name before these locks were acquired. Re-read both before
	// harvest or secret copying starts.
	lockedAcc, found, err := account.Load(app.Paths.AccountDir(tool, oldName))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errAccountNotRegistered(tool, oldName)
	}
	if _, exists, err := account.Load(app.Paths.AccountDir(tool, newName)); err != nil {
		return nil, err
	} else if exists {
		return nil, errAccountExists(tool, newName)
	}
	acc = lockedAcc
	if err := validateAccountSecretRefs(acc, tool, oldName); err != nil {
		return nil, err
	}

	// Profile references are mutable independently of this App's in-memory
	// config. Reload and recompute while config.lock is held so stage 2 edits
	// exactly the references present at commit time and preserves concurrent
	// additions/removals.
	lockedConfig, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return nil, l10n.Errorf("reload config before rename: %w", err)
	}
	profiles = profilesReferencing(lockedConfig, tool, oldName)
	report.ProfilesUpdated = profiles
	report.SecretsMoved = len(acc.ArtifactNames())
	matchConfig := lockedConfig

	// Re-read under the state lock while the tool lock excludes a shared teardown
	// and the exclusive lifecycle lock excludes `use -i` and every `run -i` child.
	// This is a precondition, not a state mutation: a refused rename writes nothing.
	if err := app.inspectState(func(st *state.State) error {
		consistent, fragmentErr := app.globalFragmentConsistent(st)
		if fragmentErr != nil || !consistent {
			return accountRenameGlobalIsolationMismatchError(tool, oldName, newName, fragmentErr)
		}
		if st.Synced[tool] == oldName {
			return accountRenameGloballyIsolatedError(tool, oldName, newName)
		}
		return renameLoginPlaceRefusal(st, tool, oldName, newName)
	}); err != nil {
		return nil, err
	}
	be, err := app.secretBackend()
	if err != nil {
		return nil, err
	}

	// The harvest below and stage 1 read the same ref — the pass compares the old snapshot's
	// payload, then stage 1 copies it — which is one extra `security` subprocess per rename
	// on the darwin keychain. Only the backend cache, not the keychain one `runRebind` also
	// wraps: nothing here reads a live store twice. Safe against the harvest's own write
	// because `secret.Cached` invalidates the key on Set and Delete.
	be = secret.Cached(be)

	// Stage 0: preserve what the bound directories are reading into the account being
	// renamed, while its snapshot and the fragments naming it are both still there. Stage 1
	// then carries the result forward like any other payload, so the three stages below are
	// unchanged. Its own doc says why it cannot move after any of them.
	//
	// `acc` is re-read because a harvest rewrites the account's capture time, and saving the
	// copy loaded before it would file the harvested payload under the older date — the same
	// re-read rule recordHarvestTime states for itself.
	app.harvestRenamedAccountCredentials(ctx, be, tool, oldName)
	reloaded, stillThere, err := account.Load(app.Paths.AccountDir(tool, oldName))
	if err != nil {
		return nil, err
	}
	if !stillThere {
		return nil, errAccountNotRegistered(tool, oldName)
	}
	acc = reloaded

	// A rename is a copy-then-destroy in three stages — build the new snapshot,
	// flip the logical pointers, destroy the old snapshot — so that every crash
	// window leaves the pointers on a snapshot that is complete. Do not collapse
	// it back into one pass. This used to flip `state.Active` *first* and only
	// then move the payloads, which left state naming a snapshot that did not
	// exist yet; and moving the flip below a single Get/Set/Delete pass would
	// trade that for a window nothing reports at all, since the old dir would
	// keep loading fine while the `SecretRef` its metadata declares was already
	// deleted from the backend. Stage 3's own comment,
	// below, is why refs go before the dir.

	// Stage 1: copy every payload to its new ref and complete the new snapshot
	// dir. Secret-backend keys cannot be renamed in place, hence a copy; the old
	// refs stay readable, so nothing is lost if this stage dies part-way.
	//
	// supersededRefs collects exactly the old refs whose payload reached the new
	// name, which is what stage 3 may delete — an artifact captured as absent, or
	// one whose payload the backend no longer holds, was never copied and must
	// not be deleted as though it had been.
	supersededRefs := make([]string, 0, len(acc.Artifacts))
	for _, name := range acc.ArtifactNames() {
		art := acc.Artifacts[name]
		newRef := account.SecretRef(tool, newName, name)
		if art.Present {
			payload, ok, err := be.Get(ctx, art.SecretRef)
			if err != nil {
				return nil, l10n.Errorf("read secret %s: %w", art.SecretRef, err)
			}
			if ok {
				if err := be.Set(ctx, newRef, payload); err != nil {
					return nil, l10n.Errorf("write secret %s: %w", newRef, err)
				}
				supersededRefs = append(supersededRefs, art.SecretRef)
			}
		}
		art.SecretRef = newRef
		acc.Artifacts[name] = art
	}
	acc.Name = newName
	if err := account.Save(app.Paths.AccountDir(tool, newName), acc); err != nil {
		return nil, err
	}

	// Stage 2: move the logical pointers (config references + state), now that
	// both names resolve to a complete snapshot and before either is destroyed.
	if len(profiles) > 0 {
		if err := app.editConfig(func(e *config.Editor) {
			for _, name := range profiles {
				e.SetProfileAccount(name, tool, newName)
			}
		}); err != nil {
			return nil, err
		}
		// editConfig reloads the post-rename config. That is the version whose
		// account mappings state.ActiveProfile must match.
		matchConfig = app.Config
	}
	// Re-decided under the state lock, for the reason `kae account rm` gives:
	// the pre-lock copy can be older than a concurrent switch, and renaming on
	// it would point the active binding at an account nobody selected.
	if _, err := app.mutateState(func(st *state.State) {
		if tool == constants.ToolClaude {
			renameClaudeLogin(st, oldName, newName, app.claudeLoginPlaceHolds(claudeLoginPlace(st, oldName)))
		}
		report.ActiveUpdated = st.Active[tool] == oldName
		if !report.ActiveUpdated {
			return
		}
		st.Active[tool] = newName
		if sel := st.ClaudeSharedSelection; tool == constants.ToolClaude && sel != nil {
			if suffix, found := strings.CutPrefix(sel.Scope, oldName+":"); found {
				sel.Scope = newName + ":" + suffix
			}
		}
		st.ActiveProfile = matchConfig.MatchProfile(st.Active)
	}); err != nil {
		return nil, err
	}

	// The app keeps its place, which names no account, so one that is open goes on.
	for _, home := range codexApps {
		home.record.Account = newName
		if err := home.save(); err != nil {
			return nil, err
		}
	}

	// Stage 3: destroy the old copy. Refs first, dir last — deliberately, and not
	// interchangeable. A crash between them leaves a snapshot dir declaring a ref
	// the backend no longer has, which `kae doctor` reports for any backend
	// (secret_missing looks up the refs one snapshot names). The reverse order
	// would leave backend keys with no snapshot dir, which secret_orphan reports
	// only on a backend kae can *enumerate* — never on the darwin keychain, where
	// the leftover would be silent.
	//
	// Stage 1 can leave that same silent shape (new refs, no dir behind them yet),
	// and the difference is that it heals itself: the pre-checks above find no dir
	// under newName, so re-running the identical command overwrites those copies and
	// finishes. Nothing re-runs stage 3 for you, which is why its window is the one
	// that has to land on a check that fires everywhere.
	if tool == constants.ToolCodex {
		if err := app.deletePreparedCodexLogin(ctx, be, oldName); err != nil {
			return nil, err
		}
		if err := app.removeCodexRunCopy(ctx, oldName); err != nil {
			return nil, l10n.Errorf("remove the login copy of codex/%s: %w", oldName, err)
		}
	}
	if err := app.removeRenamedSnapshot(ctx, be, oldName, acc, supersededRefs); err != nil {
		return nil, err
	}
	app.warnPinnedAccountGone(tool, oldName, newName)
	return report, nil
}

// removeRenamedSnapshot deletes the snapshot of oldName, whose payloads at refs a rename
// copied to renamed. A bind can save a later login under the old name until this holds that
// name's snapshot lock, so such a login goes to the new name first; a save that waits for
// the lock then finds no account and keeps its copy.
func (app *App) removeRenamedSnapshot(ctx context.Context, be secret.Backend, oldName string, renamed account.Account, refs []string) error {
	tool := renamed.Tool
	if ref := account.SecretRef(tool, oldName, credentialArtifactName(tool)); rotatesSingleUse(tool) && slices.Contains(refs, ref) {
		kept := func(err error) error {
			active := app.activeAccounts()[tool] == renamed.Name
			return errf(exitOf(err), "%s/%s is now %s/%s, but its old snapshot was left in place and may hold the only later login, because kae could not check it: %v; make sure first that %s/%s still works: if it does not, %s; then, to remove the old snapshot, run: kae account rm %s %s",
				tool, oldName, tool, renamed.Name, err, tool, renamed.Name,
				accountLoginRemedy(tool, renamed.Name, app.loginRoute(tool, active)), tool, oldName)
		}
		held, err := app.acquireSnapshotLock(ctx, tool, oldName)
		if err != nil {
			return kept(err)
		}
		defer held.Release()
		// Names that differ only in case share one lock.
		if !strings.EqualFold(oldName, renamed.Name) {
			other, err := app.acquireSnapshotLock(ctx, tool, renamed.Name)
			if err != nil {
				return kept(err)
			}
			defer other.Release()
		}
		secret.Forget(ctx, ref)
		saved, found, err := be.Get(ctx, ref)
		if err != nil {
			return kept(err)
		}
		if found {
			if _, _, err := app.saveLaterLoginLocked(ctx, be, tool, renamed.Name, renamed, saved); err != nil {
				return kept(err)
			}
		}
	}
	for _, ref := range refs {
		if err := be.Delete(ctx, ref); err != nil {
			return l10n.Errorf("delete old secret %s: %w", ref, err)
		}
	}
	if err := os.RemoveAll(app.Paths.AccountDir(tool, oldName)); err != nil {
		return l10n.Errorf("remove old snapshot dir: %w", err)
	}
	return nil
}

// renameLoginPlaceRefusal refuses giving oldName a name another Claude
// account's managed login lives under; renaming back to the name its own login
// lives under is allowed.
func renameLoginPlaceRefusal(st *state.State, tool, oldName, newName string) error {
	if claudeLoginOwner(st, newName) == oldName {
		return nil
	}
	return claudeLoginPlaceTakenFor(st, tool, newName)
}

func accountRenameGlobalIsolationMismatchError(tool, oldName, newName string, cause error) error {
	if cause != nil {
		return errf(constants.ExitUnsafeRefused, refuseRenameFragmentUnreadable,
			cause, tool, oldName, tool, oldName, newName)
	}
	return errf(constants.ExitUnsafeRefused, refuseRenameFragmentMismatch,
		tool, oldName, tool, oldName, newName)
}

func accountRenameGloballyIsolatedError(tool, oldName, newName string) error {
	return errf(constants.ExitUnsafeRefused, refuseRenameGloballyIsolated,
		tool, oldName, tool, oldName, tool, oldName, newName)
}

func printAccountRename(r *accountRenameReport) {
	if r.DryRun {
		reportf("Would rename %s/%s to %s/%s (%d secret item(s))", r.Tool, r.Old, r.Tool, r.New, r.SecretsMoved)
	} else {
		reportf("Renamed %s/%s to %s/%s (%d secret item(s))", r.Tool, r.Old, r.Tool, r.New, r.SecretsMoved)
	}
	if len(r.ProfilesUpdated) > 0 {
		reportf("  rewrote the %s reference in profile(s): %s", r.Tool, l10n.List(r.ProfilesUpdated))
	}
	if r.ActiveUpdated {
		reportf("  updated the active %s account in state", r.Tool)
	}
}

type accountSetIdentityReport struct {
	SchemaVersion int    `json:"schema_version"`
	OK            bool   `json:"ok"`
	DryRun        bool   `json:"dry_run"`
	Tool          string `json:"tool"`
	Account       string `json:"account"`
	Identity      string `json:"identity"`
}

// cmdAccountSetIdentity records or updates an account's login identity without
// re-capturing its credential. It exists because some tools cannot expose a
// per-account identity to kae (agy on current Antigravity resolves the account
// from an opaque keychain token server-side and never writes it to disk), so
// auto-detection records nothing; this lets the user set it explicitly.
func cmdAccountSetIdentity(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("account set-identity", flags, true, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 3 {
		return usageLine("account set-identity <tool> <account> <value>")
	}
	report, err := buildAccountSetIdentity(newApp(opts.ConfigPath), opts, positionals[0], positionals[1], positionals[2])
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printAccountSetIdentity(report)
	return constants.ExitOK
}

func buildAccountSetIdentity(app *App, opts commonOpts, tool, accountName, value string) (*accountSetIdentityReport, error) {
	tool, err := canonicalToolAccount(tool, accountName)
	if err != nil {
		return nil, err
	}
	identity := sanitizeIdentity(value)
	if identity == "" {
		return nil, errf(constants.ExitUsage, "the identity value has no usable characters")
	}
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	dir := app.Paths.AccountDir(tool, accountName)
	report := &accountSetIdentityReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Tool: tool, Account: accountName, Identity: identity,
	}
	if opts.DryRun {
		// Verify existence before claiming success, but skip locking and writing.
		if _, found, err := account.Load(dir); err != nil {
			return nil, err
		} else if !found {
			return nil, errAccountNotRegistered(tool, accountName)
		}
		return report, nil
	}
	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)
	cfgLock, err := app.acquireConfigLock()
	if err != nil {
		return nil, err
	}
	defer cfgLock.Release()
	// Load under the locks so a concurrent capture or profile edit is coordinated.
	acc, found, err := account.Load(dir)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errAccountNotRegistered(tool, accountName)
	}
	acc.Identity = identity
	if err := account.Save(dir, acc); err != nil {
		return nil, err
	}
	return report, nil
}

func printAccountSetIdentity(r *accountSetIdentityReport) {
	if r.DryRun {
		reportf("Would set the %s/%s identity to %s", r.Tool, r.Account, r.Identity)
		return
	}
	reportf("Set the %s/%s identity to %s", r.Tool, r.Account, r.Identity)
}

// profilesReferencing returns the config profiles whose accounts map points at
// account for tool, in sorted order.
func (app *App) profilesReferencing(tool, accountName string) []string {
	return profilesReferencing(app.Config, tool, accountName)
}

func profilesReferencing(cfg *config.Config, tool, accountName string) []string {
	names := []string{}
	for name, profile := range cfg.Profiles {
		if profile.Accounts[tool] == accountName {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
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
