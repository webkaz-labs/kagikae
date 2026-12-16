package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// The conditions of docs/CLI.md § kae run Semantics, **Moving the plaintext
// fallback**.
const (
	// claudePlaintextExpiryGrace is how long past its access token's expiry an
	// unrewritten file must be: a Claude process running on it renews it first.
	claudePlaintextExpiryGrace = 15 * time.Minute
	// claudePlaintextUndatedAge stands in for the expiry when kae reads no date:
	// longer than the access token's life, about 8 hours.
	claudePlaintextUndatedAge = 9 * time.Hour
	// claudePlaintextAside joins the file name and the record ID of the renamed
	// file a move deletes once its bytes match the record.
	claudePlaintextAside = ".kae-"
)

// The stages at which App.claudePlaintextMoveHook runs.
const (
	claudePlaintextBeforeLock  = "before-lock"
	claudePlaintextAfterCopy   = "after-copy"
	claudePlaintextAfterRename = "after-rename"
)

func (app *App) runClaudePlaintextMoveHook(stage, path string) {
	if app.claudePlaintextMoveHook != nil {
		app.claudePlaintextMoveHook(stage, path)
	}
}

type claudePlaintextOutcome int

const (
	// claudePlaintextLeft is a file a condition left in place; a later launch
	// looks again.
	claudePlaintextLeft claudePlaintextOutcome = iota
	claudePlaintextMoved
	claudePlaintextKeptNewer
	claudePlaintextChanged
	claudePlaintextRenewing
	claudePlaintextFailed
	claudePlaintextLeftoverKept
)

type claudePlaintextResult struct {
	path     string
	outcome  claudePlaintextOutcome
	id       string
	accounts []string
}

// claudePlaintextUnused reports a file no running Claude is renewing: its
// access token expired claudePlaintextExpiryGrace ago and it was not rewritten,
// or, without a date kae can order, it is older than claudePlaintextUndatedAge.
func claudePlaintextUnused(file freshness.Info, modified, now time.Time) bool {
	if orderable(file) {
		return !now.Before(file.ExpiresAt.Add(claudePlaintextExpiryGrace))
	}
	return now.Sub(modified) >= claudePlaintextUndatedAge
}

// prepareClaudeLaunch is requireClaudeKeychainAccess for a kae launch of
// Claude. When its own check found the Keychain usable, it then moves each
// plaintext Claude credential that is no longer in use into a preservation
// record (docs/CLI.md § kae run Semantics). The move only warns.
func (app *App) prepareClaudeLaunch(ctx context.Context) error {
	answer, err := app.checkClaudeKeychainAccess(ctx, constants.ToolClaude)
	if err != nil {
		return err
	}
	if answer == claudeKeychainUsable {
		app.reportClaudePlaintextMoves(app.moveClaudePlaintextFallbacks(ctx, func(context.Context) bool { return true }))
	}
	return nil
}

// moveClaudePlaintextFallbacks runs the move over every store kae keeps in
// the Keychain alone. Stores with no file cost an lstat each. keychainUsable
// answers, only once a file is due or a renamed leftover is present, whether
// this session can use the login Keychain; without it nothing is moved.
func (app *App) moveClaudePlaintextFallbacks(ctx context.Context, keychainUsable func(context.Context) bool) []claudePlaintextResult {
	if !claude.UsesKeychain(app.Env) || !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return nil
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		// Without the account list no newer login can be ruled out.
		return nil
	}
	accounts = slices.DeleteFunc(accounts, func(acc account.Account) bool { return acc.Tool != constants.ToolClaude })
	st, err := app.loadState()
	if err != nil {
		// Without state a restored file cannot be told apart.
		return nil
	}
	// State cleanup, neither a move nor a delete, so it needs no Keychain check.
	app.forgetAbsentClaudePlaintext(st)
	candidates := claudeKeychainOnlyPaths(app, accounts, accountToolName)
	leftovers := claudePlaintextLeftovers(candidates)
	var results []claudePlaintextResult
	// Before any lock, the cheap conditions: what is at the path, a recent
	// decision about that same file, and whether it is still in use. The checks
	// under the lock decide; these only spare it.
	var due []string
	for _, path := range candidates {
		identity, err := claude.LstatPlaintextFile(path)
		if err != nil || claudePlaintextRestored(st, path) {
			continue
		}
		if kept, ok := claudePlaintextKeptResult(st, path, identity, app.Now()); ok {
			results = append(results, kept)
			continue
		}
		if app.claudePlaintextInUse(path) {
			continue
		}
		due = append(due, path)
	}
	if len(due) == 0 && len(leftovers) == 0 || !keychainUsable(ctx) {
		return results
	}
	// Past the check, as a launch: renamed files are deleted only here.
	results = append(app.removeClaudePlaintextLeftovers(leftovers), results...)
	if len(due) == 0 {
		return results
	}
	be, err := app.secretBackend()
	if err != nil {
		for _, path := range due {
			results = append(results, claudePlaintextResult{path: path, outcome: claudePlaintextFailed})
		}
		return results
	}
	// The attribution reads each account's payloads once for every file.
	ctx = secret.WithReadAttemptCache(ctx)
	be = secret.Cached(be)
	for _, path := range due {
		results = append(results, app.moveClaudePlaintextFallback(ctx, be, accounts, path))
	}
	return results
}

// claudePlaintextInUse reports a file a launch leaves without taking its lock:
// one it cannot read as a bounded regular file, or one still in use.
func (app *App) claudePlaintextInUse(path string) bool {
	read, err := claude.ReadPlaintextFile(path)
	if err != nil {
		return true
	}
	defer read.Clear()
	return !claudePlaintextUnused(freshnessOf(constants.ToolClaude, read.Data), read.Identity.Modified, app.Now())
}

// moveClaudePlaintextFallback moves the file at path when every condition
// holds. Under the move's lock it copies the whole file, reads the copy back,
// renames the file aside, compares the renamed bytes and only then deletes it.
func (app *App) moveClaudePlaintextFallback(ctx context.Context, be secret.Backend, accounts []account.Account, path string) claudePlaintextResult {
	result := claudePlaintextResult{path: path}
	app.runClaudePlaintextMoveHook(claudePlaintextBeforeLock, path)
	release, err := app.acquireClaudePlaintextLock(path)
	if err != nil {
		return result
	}
	defer release()
	// State read under the lock: a restore marks the path under it before it
	// writes, so a mark read earlier may already be stale.
	st, err := app.loadState()
	if err != nil || claudePlaintextRestored(st, path) {
		return result
	}
	dir := filepath.Dir(path)
	if claude.UpstreamRefreshHeld(dir, time.Now()) {
		return result
	}
	read, err := claude.ReadPlaintextFile(path)
	if err != nil {
		return result
	}
	defer read.Clear()
	file := freshnessOf(constants.ToolClaude, read.Data)
	// The file's own conditions first: a file in use costs no security process.
	if !claudePlaintextUnused(file, read.Identity.Modified, app.Now()) {
		return result
	}
	// From here a file left in place is remembered by the identity read, so
	// launches do not repeat the lookups below while it stays that file.
	keep := func(outcome claudePlaintextOutcome) claudePlaintextResult {
		result.outcome = outcome
		app.recordClaudePlaintextKept(result, read.Identity)
		return result
	}
	origin, _, err := app.claudePlaintextOrigin(path)
	if err != nil {
		return keep(claudePlaintextFailed)
	}
	if !claudeKeychainItemPresent(ctx, claudeCredentialStoreEnv(app.Env, claudePlaintextStore(origin))) {
		return keep(claudePlaintextLeft)
	}
	if attribution, ok := claude.ParseOAuthCredentialAttribution(read.Data); ok {
		names, complete := claudeAccountsOwning(ctx, be, accounts, attribution)
		if !complete {
			return keep(claudePlaintextLeft)
		}
		for _, name := range names {
			if supersedes(file, app.snapshotCredentialFreshness(ctx, be, constants.ToolClaude, name)) {
				result.accounts = append(result.accounts, name)
			}
		}
		if len(result.accounts) > 0 {
			return keep(claudePlaintextKeptNewer)
		}
	}
	records := app.preservationStore(be)
	saved, err := records.Save(ctx, origin, read.Data, "")
	if err != nil {
		return keep(claudePlaintextFailed)
	}
	result.outcome = claudePlaintextFailed
	result.id = saved.Record.ID
	app.runClaudePlaintextMoveHook(claudePlaintextAfterCopy, path)
	if !read.Unchanged(path) {
		result.outcome = claudePlaintextChanged
		return result
	}
	if claude.UpstreamRefreshHeld(dir, time.Now()) {
		result.outcome = claudePlaintextRenewing
		return result
	}
	aside := path + claudePlaintextAside + result.id
	if err := os.Rename(path, aside); err != nil {
		return result
	}
	app.runClaudePlaintextMoveHook(claudePlaintextAfterRename, path)
	moved, err := claude.ReadPlaintextFile(aside)
	defer moved.Clear()
	if err == nil && read.Same(moved) {
		if os.Remove(aside) != nil {
			result.outcome = claudePlaintextLeftoverKept
			result.path = aside
			return result
		}
		_ = patch.SyncDir(dir)
		app.dropClaudePlaintextKept(path)
		result.outcome = claudePlaintextMoved
		return result
	}
	// Something replaced the file between the check and the rename: keep what
	// was renamed, and put it back unless the path has been written again.
	result.outcome = claudePlaintextChanged
	preserved := false
	if err == nil {
		_, saveErr := records.Save(ctx, origin, moved.Data, "")
		preserved = saveErr == nil
	}
	restoreClaudePlaintextAside(aside, path, preserved)
	return result
}

// restoreClaudePlaintextAside links the renamed file back to path when path is
// still free and then removes the renamed name. When path was written again it
// removes the renamed name only if a record holds those bytes; otherwise the
// renamed file stays for a later launch to report.
func restoreClaudePlaintextAside(aside, path string, preserved bool) {
	if err := os.Link(aside, path); err != nil && (!errors.Is(err, fs.ErrExist) || !preserved) {
		return
	}
	_ = os.Remove(aside)
	_ = patch.SyncDir(filepath.Dir(path))
}

// claudePlaintextReported holds the outcomes a launch warns about and a watch
// reports, with the JSON token (docs/CLI.md § Watch plaintext moves) and the
// warning. A file a condition left in place has none. Each warning names a
// path, a record ID or account names, never a token, id or email.
var claudePlaintextReported = map[claudePlaintextOutcome]struct {
	token constants.ClaudePlaintextMoveOutcome
	warn  func(path string, r claudePlaintextResult)
}{
	claudePlaintextMoved: {constants.ClaudePlaintextMoveMoved, func(path string, r claudePlaintextResult) {
		warnf("moved the plaintext Claude credential at %s into preservation %s; Claude with Keychain access does not read it; to put it back, run: kae preservation restore %s", path, r.id, r.id)
	}},
	claudePlaintextKeptNewer: {constants.ClaudePlaintextMoveKeptNewer, func(path string, r claudePlaintextResult) {
		warnf("the plaintext Claude credential at %s holds a login of %s newer than kae's snapshot; kae keeps the file until it can import that login; see docs/CLI.md Recovery guidance", path, l10n.List(r.accounts))
	}},
	claudePlaintextChanged: {constants.ClaudePlaintextMoveChanged, func(path string, r claudePlaintextResult) {
		warnf("the plaintext Claude credential at %s changed while kae was moving it, so kae left it in place; preservation %s keeps the copy kae read", path, r.id)
	}},
	claudePlaintextRenewing: {constants.ClaudePlaintextMoveRenewing, func(path string, r claudePlaintextResult) {
		warnf("Claude started renewing the plaintext credential at %s while kae was moving it, so kae left it in place; preservation %s keeps the copy kae read", path, r.id)
	}},
	claudePlaintextFailed: {constants.ClaudePlaintextMoveFailed, func(path string, _ claudePlaintextResult) {
		warnf("kae could not move the plaintext Claude credential at %s, so it is left in place", path)
	}},
	claudePlaintextLeftoverKept: {constants.ClaudePlaintextMoveLeftoverKept, func(path string, _ claudePlaintextResult) {
		warnf("a plaintext Claude credential kae was moving is still at %s; compare it with kae preservation list before removing it", path)
	}},
}

// reportClaudePlaintextMoves warns once per moved file and on every launch
// that keeps a newer login.
func (app *App) reportClaudePlaintextMoves(results []claudePlaintextResult) {
	for _, r := range results {
		if reported, ok := claudePlaintextReported[r.outcome]; ok {
			reported.warn(app.displayPath(r.path), r)
		}
	}
}
