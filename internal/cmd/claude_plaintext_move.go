package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// The conditions of docs/CLI.md § kae run Semantics, **Moving the plaintext
// fallback**.
const (
	// claudePlaintextMoveLimit bounds the read; Claude's file is a few KiB.
	claudePlaintextMoveLimit = 1 << 20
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

// claudePlaintextMoveHook lets a test act between the steps of a move; nil
// in production.
var claudePlaintextMoveHook func(stage, path string)

const (
	claudePlaintextAfterCopy   = "after-copy"
	claudePlaintextAfterRename = "after-rename"
)

func runClaudePlaintextMoveHook(stage, path string) {
	if claudePlaintextMoveHook != nil {
		claudePlaintextMoveHook(stage, path)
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
	claudePlaintextFailed
	claudePlaintextLeftoverKept
)

type claudePlaintextResult struct {
	path     string
	outcome  claudePlaintextOutcome
	id       string
	accounts []string
}

// claudePlaintextFile is one bounded read of a regular file that did not
// follow a symlink, with the identity of what was read.
type claudePlaintextFile struct {
	data []byte
	info os.FileInfo
}

func readClaudePlaintextFile(path string) (claudePlaintextFile, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return claudePlaintextFile{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return claudePlaintextFile{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > claudePlaintextMoveLimit {
		return claudePlaintextFile{}, fs.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, claudePlaintextMoveLimit+1))
	if err != nil || len(data) > claudePlaintextMoveLimit {
		clear(data)
		return claudePlaintextFile{}, fs.ErrInvalid
	}
	return claudePlaintextFile{data: data, info: info}, nil
}

// unchanged reports that the entry at path is still the file that was read.
func (f claudePlaintextFile) unchanged(path string) bool {
	current, err := os.Lstat(path)
	return err == nil && os.SameFile(f.info, current) && current.Size() == f.info.Size() &&
		current.ModTime().Equal(f.info.ModTime())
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
func (app *App) prepareClaudeLaunch(ctx context.Context, tool string) error {
	answer, err := app.checkClaudeKeychainAccess(ctx, tool)
	if err != nil {
		return err
	}
	if answer == claudeKeychainUsable {
		app.reportClaudePlaintextMoves(app.moveClaudePlaintextFallbacks(ctx))
	}
	return nil
}

// moveClaudePlaintextFallbacks runs the move over every store kae keeps in
// the Keychain alone. Stores with no file cost an lstat each.
func (app *App) moveClaudePlaintextFallbacks(ctx context.Context) []claudePlaintextResult {
	if !claude.UsesKeychain(app.Env) || !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return nil
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		// Without the account list no newer login can be ruled out.
		return nil
	}
	accounts = slices.DeleteFunc(accounts, func(acc account.Account) bool { return acc.Tool != constants.ToolClaude })
	restored, ok := app.claudePlaintextRestored()
	if !ok {
		return nil
	}
	candidates := claudeKeychainOnlyPaths(app, accounts, accountToolName, false)
	results := app.removeClaudePlaintextLeftovers(candidates)
	var present []string
	for _, path := range candidates {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) && !restored[path] {
			present = append(present, path)
		}
	}
	if len(present) == 0 {
		return results
	}
	be, err := app.secretBackend()
	if err != nil {
		for _, path := range present {
			results = append(results, claudePlaintextResult{path: path, outcome: claudePlaintextFailed})
		}
		return results
	}
	// The attribution reads each account's payloads once for every file.
	ctx = secret.WithReadAttemptCache(ctx)
	be = secret.Cached(be)
	for _, path := range present {
		results = append(results, app.moveClaudePlaintextFallback(ctx, be, accounts, path))
	}
	return results
}

// claudePlaintextRestored is the set of paths kae preservation restore put
// back. It first forgets each path a launch now finds absent. ok is false when
// state cannot be read, which leaves every file in place.
func (app *App) claudePlaintextRestored() (map[string]bool, bool) {
	st, err := app.loadState()
	if err != nil {
		return nil, false
	}
	absent := func(path string) bool {
		_, err := os.Lstat(path)
		return errors.Is(err, fs.ErrNotExist)
	}
	restored := map[string]bool{}
	gone := false
	for path := range st.ClaudePlaintextRestored {
		if absent(path) {
			gone = true
			continue
		}
		restored[path] = true
	}
	if gone {
		// A failed save only keeps a stale entry, whose path is absent anyway.
		_, _ = app.mutateState(func(st *state.State) {
			for path := range st.ClaudePlaintextRestored {
				if absent(path) {
					delete(st.ClaudePlaintextRestored, path)
				}
			}
		})
	}
	return restored, true
}

// moveClaudePlaintextFallback moves the file at path when every condition
// holds. Under the move's lock it copies the whole file, reads the copy back,
// renames the file aside, compares the renamed bytes and only then deletes it.
func (app *App) moveClaudePlaintextFallback(ctx context.Context, be secret.Backend, accounts []account.Account, path string) claudePlaintextResult {
	result := claudePlaintextResult{path: path}
	held, err := lock.Acquire(app.Paths.LocksDir(), claudePlaintextLockName(path))
	if err != nil {
		return result
	}
	defer held.Release()
	dir := filepath.Dir(path)
	store := dir
	if isRealClaudeHome(app.Env.Home, dir) {
		store = ""
	}
	if claude.UpstreamRefreshHeld(dir, time.Now()) {
		return result
	}
	read, err := readClaudePlaintextFile(path)
	if err != nil {
		return result
	}
	defer clear(read.data)
	file := freshnessOf(constants.ToolClaude, read.data)
	// The file's own conditions first: a file in use costs no security process.
	if !claudePlaintextUnused(file, read.info.ModTime(), app.Now()) ||
		!claudeKeychainItemPresent(ctx, claudeCredentialStoreEnv(app.Env, store)) {
		return result
	}
	if attribution, ok := claude.ParseOAuthCredentialAttribution(read.data); ok {
		names, complete := claudeAccountsOwning(ctx, be, accounts, attribution)
		if !complete {
			return result
		}
		for _, name := range names {
			if supersedes(file, app.snapshotCredentialFreshness(ctx, be, constants.ToolClaude, name)) {
				result.accounts = append(result.accounts, name)
			}
		}
		if len(result.accounts) > 0 {
			result.outcome = claudePlaintextKeptNewer
			return result
		}
	}
	result.outcome = claudePlaintextFailed
	origin, _, err := app.claudePlaintextOrigin(path)
	if err != nil {
		return result
	}
	records := app.preservationStore(be)
	saved, err := records.Save(ctx, origin, read.data, "")
	if err != nil {
		return result
	}
	result.id = saved.Record.ID
	runClaudePlaintextMoveHook(claudePlaintextAfterCopy, path)
	if !read.unchanged(path) || claude.UpstreamRefreshHeld(dir, time.Now()) {
		result.outcome = claudePlaintextChanged
		return result
	}
	aside := path + claudePlaintextAside + result.id
	if err := os.Rename(path, aside); err != nil {
		return result
	}
	runClaudePlaintextMoveHook(claudePlaintextAfterRename, path)
	moved, err := readClaudePlaintextFile(aside)
	defer clear(moved.data)
	if err == nil && os.SameFile(read.info, moved.info) && bytes.Equal(moved.data, read.data) {
		if os.Remove(aside) != nil {
			result.outcome = claudePlaintextLeftoverKept
			result.path = aside
			return result
		}
		_ = patch.SyncDir(dir)
		result.outcome = claudePlaintextMoved
		return result
	}
	// Something replaced the file between the check and the rename: keep what
	// was renamed, and put it back unless the path has been written again.
	result.outcome = claudePlaintextChanged
	preserved := false
	if err == nil {
		_, saveErr := records.Save(ctx, origin, moved.data, "")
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

// claudeKeychainItemPresent reports that the Keychain item Claude reads for env
// exists, from its attributes alone: never its secret.
func claudeKeychainItemPresent(ctx context.Context, env adapter.Env) bool {
	specs, err := claude.Claude{}.Artifacts(ctx, env)
	if err != nil || len(specs) == 0 || specs[0].Kind != constants.KindKeychain {
		return false
	}
	found, err := keychain.ItemExistsForAccount(ctx, specs[0].Target, specs[0].KeychainAccount)
	return err == nil && found
}

// removeClaudePlaintextLeftovers deletes each renamed file an interrupted move
// left beside a candidate path once its bytes match the ready record its name
// carries, and reports the others.
func (app *App) removeClaudePlaintextLeftovers(candidates []string) []claudePlaintextResult {
	var results []claudePlaintextResult
	var records []preservation.Record
	listed := false
	for _, path := range candidates {
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			continue
		}
		prefix := filepath.Base(path) + claudePlaintextAside
		for _, entry := range entries {
			id, found := strings.CutPrefix(entry.Name(), prefix)
			if !found {
				continue
			}
			if !listed {
				records, _ = preservation.ListRecords(app.Paths.PreservationsDir())
				listed = true
			}
			aside := filepath.Join(filepath.Dir(path), entry.Name())
			if app.removeClaudePlaintextLeftover(records, path, aside, id) {
				continue
			}
			results = append(results, claudePlaintextResult{path: aside, outcome: claudePlaintextLeftoverKept})
		}
	}
	return results
}

func (app *App) removeClaudePlaintextLeftover(records []preservation.Record, path, aside, id string) bool {
	held, err := lock.Acquire(app.Paths.LocksDir(), claudePlaintextLockName(path))
	if err != nil {
		// A move in progress owns it.
		return true
	}
	defer held.Release()
	if !preservation.ValidID(id) {
		return false
	}
	i := slices.IndexFunc(records, func(r preservation.Record) bool { return r.ID == id })
	if i < 0 || records[i].Origin.Mode != constants.PreservationModeClaudePlaintext ||
		records[i].Origin.Locator.Target != path || records[i].State != constants.PreservationStateReady {
		return false
	}
	read, err := readClaudePlaintextFile(aside)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(read.data)
	clear(read.data)
	if hex.EncodeToString(sum[:]) != records[i].Digest || os.Remove(aside) != nil {
		return false
	}
	_ = patch.SyncDir(filepath.Dir(aside))
	return true
}

// reportClaudePlaintextMoves warns once per moved file and on every launch
// that keeps a newer login. Each line names a path, a record ID or account
// names, never a token, id or email.
func (app *App) reportClaudePlaintextMoves(results []claudePlaintextResult) {
	for _, r := range results {
		path := app.displayPath(r.path)
		switch r.outcome {
		case claudePlaintextMoved:
			warnf("moved the plaintext Claude credential at %s into preservation %s; Claude with Keychain access does not read it; to put it back, run: kae preservation restore %s", path, r.id, r.id)
		case claudePlaintextKeptNewer:
			warnf("the plaintext Claude credential at %s holds a login of %s newer than kae's snapshot; kae keeps the file until it can import that login; see docs/CLI.md Recovery guidance", path, l10n.List(r.accounts))
		case claudePlaintextChanged:
			warnf("the plaintext Claude credential at %s changed while kae was moving it, so kae left it in place; preservation %s keeps the copy kae read", path, r.id)
		case claudePlaintextFailed:
			warnf("kae could not move the plaintext Claude credential at %s, so it is left in place", path)
		case claudePlaintextLeftoverKept:
			warnf("a plaintext Claude credential kae was moving is still at %s; compare it with kae preservation list before removing it", path)
		}
	}
}
