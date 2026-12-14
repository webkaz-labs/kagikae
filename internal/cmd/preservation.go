package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

var (
	errPreservationMappingChanged    = l10n.Errorf("preservation mapping changed")
	errPreservationCredentialChanged = l10n.Errorf("preservation credential changed")
)

type preservationObservation struct {
	origin preservation.Origin
	spec   artifact.Spec
	live   artifact.Value
	source *quotaSourceFile
}

func readPreservationObservation(ctx context.Context, kc keychain.Keychain, origin preservation.Origin, spec artifact.Spec) (preservationObservation, error) {
	return readPreservationObservationAt(ctx, kc, origin, spec, nil)
}

func readPreservationObservationAt(ctx context.Context, kc keychain.Keychain, origin preservation.Origin, spec artifact.Spec, root *os.Root) (preservationObservation, error) {
	if origin.Mode == constants.ReloginScopeSharedRun {
		var source quotaSourceFile
		var data []byte
		var err error
		if root == nil {
			data, err = source.read(ctx, spec.Target, true)
		} else {
			file, openErr := source.openInRoot(ctx, root, spec.Target, true, false)
			data, err = source.readOpened(ctx, file, openErr)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return preservationObservation{origin: origin, spec: spec, source: &source}, nil
		}
		return preservationObservation{
			origin: origin, spec: spec, source: &source,
			live: artifact.Value{Present: err == nil, Data: data},
		}, err
	}
	live, err := artifact.ReadLive(ctx, kc, spec)
	return preservationObservation{origin: origin, spec: spec, live: live}, err
}

// Recheck the resolved mapping and raw observation without inferring ownership or
// freshness. Callers keep this immediately before their irreversible operation.
func (app *App) recheckPreservationObservation(ctx context.Context, observed preservationObservation) error {
	current, _, err := app.resolvePreservationOrigin(ctx, observed.origin)
	if err != nil || current != observed.origin {
		return errPreservationMappingChanged
	}
	latest, err := readPreservationObservation(ctx, app.Env.Keychain(), current, observed.spec)
	if err != nil || latest.live.Present != observed.live.Present || !bytes.Equal(latest.live.Data, observed.live.Data) ||
		(observed.source != nil && !observed.source.current(ctx)) {
		return errPreservationCredentialChanged
	}
	return nil
}

func (app *App) writePreservationCredential(ctx context.Context, observed preservationObservation, payload []byte) error {
	if observed.origin.Mode == constants.ReloginScopeSharedRun {
		return writeManagedCodexCredential(ctx, observed.source, payload, func() error {
			return app.recheckPreservationObservation(ctx, observed)
		})
	}
	return artifact.ApplyLive(ctx, app.Env.Keychain(), observed.spec, artifact.Value{Present: true, Data: payload})
}

// cmdPreservation manages independently retained credential copies. Account
// labels describe bindings, never an attribution of the preserved payload.
func cmdPreservation(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) == 0 {
		return usageLine("preservation <list|restore|rm> [<id>]")
	}
	action := args[0]
	if action != "list" && action != "restore" && action != "rm" {
		return usageError("unknown preservation action %q", action)
	}
	flags, pos := splitArgs(args[1:])
	opts, ok := parseCommon("preservation "+action, flags, action != "list", nil)
	if !ok {
		return constants.ExitUsage
	}
	if (action == "list" && len(pos) != 0) || (action != "list" && len(pos) != 1) {
		return usageLine("preservation " + action + " [<id>]")
	}
	id := ""
	if len(pos) > 0 {
		id = pos[0]
	}
	return runPreservation(ctx, newApp(opts.ConfigPath), opts, action, id)
}

type preservationItem struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"created_at"`
	Tool         string `json:"tool"`
	Directory    string `json:"directory"`
	BoundAccount string `json:"bound_account"`
	State        string `json:"state"`
	Identity     string `json:"identity"`
	SizeBytes    int64  `json:"size_bytes"`
}

type preservationReport struct {
	SchemaVersion  int    `json:"schema_version"`
	OK             bool   `json:"ok"`
	DryRun         bool   `json:"dry_run"`
	PreservationID string `json:"preservation_id,omitempty"`
}

type preservationListReport struct {
	listDiagnostics
	SchemaVersion int                                 `json:"schema_version"`
	Preservations reportschema.List[preservationItem] `json:"preservations"`
}

func (app *App) preservationStore(be secret.Backend) preservation.Store {
	return preservation.Store{Dir: app.Paths.PreservationsDir(), LockDir: app.Paths.LocksDir(), Backend: be, LimitBytes: app.Config.Security.PreservationMaxBytes}
}

// errPreservationIDNotFound is the error for a preservation ID that names no record.
func errPreservationIDNotFound() *cmdError {
	return errf(constants.ExitNotFound, "preservation ID not found")
}

// preservationError deliberately does not print backend errors, which may carry
// credential material. Only classified, payload-independent diagnoses escape.
func preservationError(err error) error {
	var commandError *cmdError
	if errors.As(err, &commandError) {
		return commandError
	}
	switch {
	case errors.Is(err, preservation.ErrNotFound):
		return errPreservationIDNotFound()
	case errors.Is(err, preservation.ErrInvalidID):
		return errf(constants.ExitUsage, "invalid preservation ID")
	case errors.Is(err, lock.ErrBusy):
		return errf(constants.ExitLockBusy, "another kae process is running a preservation operation; retry shortly")
	case errors.Is(err, preservation.ErrQuota):
		return errf(constants.ExitUnsafeRefused, "preservation capacity is full; list preserved copies and explicitly remove an unwanted ID before retrying")
	case errors.Is(err, preservation.ErrProtected):
		return errf(constants.ExitUnsafeRefused, "preserving the current credential would remove the selected restore ID; explicitly remove an unwanted other ID before retrying")
	case errors.Is(err, preservation.ErrIncomplete):
		return errf(constants.ExitUnsafeRefused, "preservation inventory is incomplete; inspect the listed records before retrying")
	default:
		return errf(constants.ExitSecretStore, "preservation storage operation failed")
	}
}

func runPreservation(ctx context.Context, app *App, opts commonOpts, action, id string) int {
	if action == "list" {
		records, issues := preservation.Inspect(app.Paths.PreservationsDir())
		listing := preservationListReport{listDiagnostics: newListDiagnostics(app), SchemaVersion: constants.SchemaVersion, Preservations: []preservationItem{}}
		for _, issue := range issues {
			listing.add(issue.Entry, issue.Code)
		}
		for _, r := range records {
			listing.Preservations = append(listing.Preservations, preservationItem{ID: r.ID, CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339Nano), Tool: r.Origin.Tool, Directory: r.Origin.Directory, BoundAccount: r.Origin.BoundAccount, State: r.State, Identity: constants.PreservationIdentityUnknown, SizeBytes: r.Size})
		}
		if opts.Format == formatJSON {
			if code := encodeJSON(listing); code != constants.ExitOK {
				return code
			}
			return listing.exitCode()
		}
		listing.print()
		rows := [][]string{}
		for _, r := range listing.Preservations {
			rows = append(rows, []string{r.ID, r.Tool, app.displayPath(r.Directory), r.BoundAccount, r.State, fmt.Sprint(r.SizeBytes)})
		}
		header := []string{
			"ID", l10n.Sprintf("Tool"), l10n.Sprintf("Directory"),
			l10n.Sprintf("Binding account (owner unknown)"), l10n.Sprintf("State"), l10n.Sprintf("Bytes"),
		}
		printTable(header, rows, colorEnabled(opts.NoColor))
		return listing.exitCode()
	}
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	store := app.preservationStore(nil)
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	store.Backend = be
	if !preservation.ValidID(id) {
		return finish(opts, preservationError(preservation.ErrInvalidID))
	}
	report := preservationReport{SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun, PreservationID: id}
	if action == "rm" {
		// List rather than Load: incomplete records must also be removable explicitly.
		records, err := store.List(ctx)
		if err != nil {
			return finish(opts, preservationError(err))
		}
		var selected *preservation.Record
		for i := range records {
			if records[i].ID == id {
				selected = &records[i]
				break
			}
		}
		if selected == nil {
			return finish(opts, errPreservationIDNotFound())
		}
		if !opts.DryRun {
			if !opts.Yes && (opts.Format == formatJSON || !stdinIsTTY() || !confirmPreservationRemoval(id)) {
				return finish(opts, errf(constants.ExitUnsafeRefused, "this may be the only surviving credential copy; deletion requires explicit confirmation (use --yes with this ID to acknowledge)"))
			}
			if opts.Yes {
				warnf("this may be the only surviving credential copy; deleting the explicitly selected ID")
			}
			if selected.Origin.Mode == constants.ReloginScopeSharedRun {
				release, err := app.acquirePreservationOriginLease(selected.Origin)
				if err != nil {
					return finish(opts, err)
				}
				defer release()
			}
			if err := store.Remove(ctx, id); err != nil {
				return finish(opts, preservationError(err))
			}
		}
	} else {
		record, _, err := store.Load(ctx, id)
		if err != nil {
			return finish(opts, preservationError(err))
		}
		if err := app.refuseClaudeManagedRestore(record.Origin); err != nil {
			return finish(opts, err)
		}
		release, err := app.acquirePreservationOriginLease(record.Origin)
		if err != nil {
			return finish(opts, err)
		}
		defer release()
		claudeLease, err := app.acquireBoundClaudeCredentialLease(ctx, record.Origin)
		if err != nil {
			return finish(opts, err)
		}
		defer claudeLease.Release()
		if record.Origin.Mode == constants.ReloginScopeSharedRun {
			locks, err := app.acquireLocks([]string{constants.ToolCodex})
			if err != nil {
				return finish(opts, err)
			}
			defer releaseLocks(locks)
		}
		err = store.WithRestore(ctx, id, func(session *preservation.RestoreSession) error {
			current, sp, err := app.resolvePreservationOrigin(ctx, record.Origin)
			if err == nil {
				if refused := app.refuseClaudeManagedRestore(current); refused != nil {
					return refused
				}
			}
			if err != nil || current != record.Origin || session.Record.Origin != record.Origin {
				return errf(constants.ExitUnsafeRefused, "the original binding or credential location changed or cannot be confirmed; no credential was restored")
			}
			observed, err := readPreservationObservation(ctx, app.Env.Keychain(), current, sp)
			if err != nil {
				return errf(constants.ExitUnsafeRefused, "cannot read the destination credential; no credential was restored")
			}
			if current.Mode == constants.ReloginScopeSharedRun && !app.sharedCodexRestoreMatches(ctx, current.BoundAccount, session.Payload) {
				return errf(constants.ExitUnsafeRefused, "the preserved login does not match the registered Codex user and workspace; no credential was restored")
			}
			if opts.DryRun {
				if observed.live.Present {
					return session.CheckCurrent(observed.live.Data)
				}
				return nil
			}
			if observed.live.Present {
				if _, err := session.SaveCurrent(observed.live.Data); err != nil {
					return err
				}
			}
			// The mark goes on before the write and comes off when the write fails.
			// The path's lock, held since acquirePreservationOriginLease, keeps a
			// launch from reading the mark in between.
			undoMark := func() error { return nil }
			if current.Mode == constants.PreservationModeClaudePlaintext {
				undo, err := app.markClaudePlaintextRestored(current.Locator.Target)
				if err != nil {
					if exitOf(err) == constants.ExitLockBusy {
						return err
					}
					return errf(constants.ExitError, "kae could not record that the plaintext Claude credential is being put back; no credential was restored")
				}
				undoMark = undo
			}
			// Recheck immediately before the write. A bound upstream process can
			// refresh without holding a kae lock.
			err = app.recheckPreservationObservation(ctx, observed)
			if err == nil {
				err = app.writePreservationCredential(ctx, observed, session.Payload)
			}
			if err != nil {
				if undoMark() != nil {
					warnf("kae could not take back its record that the plaintext Claude credential at %s was put back; launches leave that file in place until it is gone", app.displayPath(current.Locator.Target))
				}
				return preservationRestoreWriteError(err)
			}
			return nil
		})
		if err != nil {
			return finish(opts, preservationError(err))
		}
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	// One format per action and outcome: the action is a subcommand token, and a
	// sentence built around it as an argument could not be translated.
	switch {
	case opts.DryRun && action == "rm":
		reportf("Would rm preservation %s", id)
	case opts.DryRun:
		reportf("Would restore preservation %s", id)
	case action == "rm":
		reportf("Completed preservation rm for %s", id)
	default:
		reportf("Completed preservation restore for %s", id)
	}
	return constants.ExitOK
}

// refuseClaudeManagedRestore refuses a restore into a bound directory whose
// Claude credential line names a generation of a managed login: kae never
// overwrites a generation, and it says how to renew that login or to point the
// directory back at the account's credential store (docs/CLI.md § kae
// preservation).
func (app *App) refuseClaudeManagedRestore(origin preservation.Origin) error {
	if origin.Tool != constants.ToolClaude || origin.Directory == "" {
		return nil
	}
	account, err := app.claudeManagedLineOwner(origin.CredDir)
	if err != nil {
		return err
	}
	if account == "" {
		return nil
	}
	return errf(constants.ExitUnsafeRefused, "%s uses the managed Claude login of claude/%s, which kae preservation restore never overwrites; no credential was restored. To renew that login, run: cd %s && kae relogin claude; to point the directory back at the account's credential store, run kae unpin there and bind it again with kae pin <profile>",
		origin.Directory, account, origin.Directory)
}

func preservationRestoreWriteError(err error) error {
	switch {
	case exitOf(err) == constants.ExitLockBusy:
		return err
	case errors.Is(err, errPreservationMappingChanged):
		return errf(constants.ExitUnsafeRefused, "the binding changed during restoration; no credential was restored")
	case errors.Is(err, errPreservationCredentialChanged):
		return errf(constants.ExitUnsafeRefused, "the destination credential changed during restoration; no credential was restored")
	default:
		return errf(constants.ExitSecretStore, "credential restoration failed; preserved copies remain available")
	}
}

func confirmPreservationRemoval(id string) bool {
	promptf("Preserved copy %s may be the only surviving credential copy. Permanently delete it? Type its ID to confirm: ", id)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return err == nil && strings.TrimSpace(line) == id
}

func (app *App) acquireBoundClaudeCredentialLease(ctx context.Context, origin preservation.Origin) (*lock.Lock, error) {
	if origin.Tool != constants.ToolClaude || !config.ValidFileName(origin.BoundAccount) ||
		origin.CredDir != app.credStoreDir(origin.Tool, origin.BoundAccount) {
		return nil, nil
	}
	return app.acquireClaudeStorePreparation(ctx, runTarget{Tool: origin.Tool, Account: origin.BoundAccount})
}

// preservationOrigin confirms the relevant literal env mapping, rather than
// trusting metadata comments alone. Dynamic mise expressions are not evidence of
// a fixed store and cannot authorize a restore.
func (app *App) preservationOrigin(ctx context.Context, dir, tool string) (preservation.Origin, artifact.Spec, error) {
	fail := func() (preservation.Origin, artifact.Spec, error) {
		return preservation.Origin{}, artifact.Spec{}, errf(constants.ExitUnsafeRefused, "cannot confirm the original bound credential mapping")
	}
	if tool != constants.ToolClaude && tool != constants.ToolCodex {
		return fail()
	}
	data, err := os.ReadFile(filepath.Join(dir, fragmentRelPath))
	if err != nil {
		return fail()
	}
	fragment := parseDirFragment(string(data))
	configDir, bound := app.boundStoreDir(paths.PinID(dir), tool, fragment)
	if !bound || fragment.Accounts[tool] == "" || !dirExists(configDir) {
		return fail()
	}
	var document struct {
		Env map[string]any `toml:"env"`
	}
	if _, err := toml.Decode(string(data), &document); err != nil {
		return fail()
	}
	envPath := func(key string) (string, bool) {
		value, present := document.Env[key]
		if !present {
			return "", true
		}
		s, ok := value.(string)
		return s, ok && s != "" && !strings.Contains(s, "{{") && filepath.IsAbs(s)
	}
	actualConfig, ok := envPath(isolationEnvVar(tool))
	if !ok || actualConfig != configDir {
		return fail()
	}
	actualCred := ""
	if key := credentialEnvVar(tool); key != "" {
		actualCred, ok = envPath(key)
		if !ok || actualCred != fragment.CredDirs[tool] {
			return fail()
		}
	}
	dirs := bindDirs{Config: configDir, Cred: actualCred}
	specs, err := app.dirSpecs(ctx, tool, dirs)
	if err != nil {
		return fail()
	}
	sp, ok := specByName(specs, credentialArtifactName(tool))
	if !ok {
		return fail()
	}
	if sp.Kind == constants.KindFile || sp.Kind == constants.KindJSONPointer {
		resolved, err := preservationFileTarget(sp.Target)
		if err != nil {
			return fail()
		}
		sp.Target = resolved
	}
	origin := preservation.Origin{Directory: dir, Tool: tool, BoundAccount: fragment.Accounts[tool], Mode: fragment.Mode, ConfigDir: configDir, CredDir: actualCred, Locator: preservation.Locator{Name: sp.Name, Kind: sp.Kind, Target: sp.Target, Pointer: sp.Pointer, KeychainAccount: sp.KeychainAccount, KeychainMatchAccount: sp.KeychainMatchAccount, JSONC: sp.JSONC}}
	return origin, sp, nil
}

// An absent file still has a verifiable parent. A dangling symlink does not:
// treating it as an absent ordinary file would authorize its unknown target.
func preservationFileTarget(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
		return "", err
	}
	parent, parentErr := filepath.EvalSymlinks(filepath.Dir(path))
	if parentErr != nil {
		return "", parentErr
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}
