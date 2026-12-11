package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// claudePlaintextLocator names the whole plaintext credential file in a
// preservation record's locator; the file, not its /claudeAiOauth member, is
// what a launch moves and a restore writes back.
const claudePlaintextLocator = "claude_credentials_file"

// claudePlaintextLockName is the lock a launch's move and a restore of the
// plaintext Claude credential at path share (docs/ARCHITECTURE.md § Locking).
func claudePlaintextLockName(path string) string {
	sum := sha256.Sum256([]byte(path))
	return "claude-plaintext-" + hex.EncodeToString(sum[:8])
}

// acquireClaudePlaintextLock takes that lock without waiting.
func (app *App) acquireClaudePlaintextLock(path string) (func(), error) {
	l, err := app.acquireNamedLock(claudePlaintextLockName(path),
		"another kae process is moving or restoring the plaintext Claude credential at %s; retry shortly", app.displayPath(path))
	if err != nil {
		return nil, err
	}
	return func() { l.Release() }, nil
}

// claudePlaintextOrigin is the preservation origin of the plaintext Claude
// credential at path: the real home's ~/.claude or a registered account's
// credential store, as long as the adapter resolves that store's fallback to
// path, kae keeps that store in the Keychain alone, and the path is not a
// symlink (docs/CLI.md § kae preservation Semantics).
func (app *App) claudePlaintextOrigin(path string) (preservation.Origin, artifact.Spec, error) {
	fail := func() (preservation.Origin, artifact.Spec, error) {
		// The restore reports its own refusal; this only says the mapping no longer holds.
		return preservation.Origin{}, artifact.Spec{}, errPreservationMappingChanged
	}
	if !filepath.IsAbs(path) {
		return fail()
	}
	dir := filepath.Dir(path)
	store, label := "", constants.PreservationRealHomeAccount
	if !isRealClaudeHome(app.Env.Home, dir) {
		name := filepath.Base(dir)
		if !config.ValidName(name) || app.Paths.CredStoreDir(constants.ToolClaude, name) != dir {
			return fail()
		}
		acc, found, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, name))
		if err != nil || !found || acc.Tool != constants.ToolClaude || acc.Name != name {
			return fail()
		}
		store, label = dir, name
	}
	resolved, _ := claude.PlaintextFallback(claudeCredentialStoreEnv(app.Env, store))
	if resolved != path || !claudeKeychainOnlyStore(app.Paths, app.Env.Home, path) {
		return fail()
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail()
	}
	spec := artifact.Spec{Name: claudePlaintextLocator, Kind: constants.KindFile, Target: path}
	return preservation.Origin{
		Directory: dir, Tool: constants.ToolClaude, BoundAccount: label,
		Mode: constants.PreservationModeClaudePlaintext, ConfigDir: dir, CredDir: dir,
		Locator: preservation.Locator{Name: spec.Name, Kind: spec.Kind, Target: spec.Target},
	}, spec, nil
}

// markClaudePlaintextRestored records that the user put the file at path back,
// so a launch leaves it in place until it finds the path absent.
func (app *App) markClaudePlaintextRestored(path string) error {
	_, err := app.mutateState(func(st *state.State) {
		if st.ClaudePlaintextRestored == nil {
			st.ClaudePlaintextRestored = map[string]time.Time{}
		}
		st.ClaudePlaintextRestored[path] = app.Now().UTC()
	})
	return err
}
