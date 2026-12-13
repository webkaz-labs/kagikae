package cmd

import (
	"context"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudePlaintextMove is one claude_plaintext_moves entry of a quota watch
// snapshot (docs/CLI.md § Watch plaintext moves). It names a path, a record ID
// and account names, never anything read from the file.
type claudePlaintextMove struct {
	Path           string                               `json:"path"`
	Outcome        constants.ClaudePlaintextMoveOutcome `json:"outcome"`
	PreservationID string                               `json:"preservation_id,omitempty"`
	Accounts       []string                             `json:"accounts,omitempty"`
}

// watchClaudePlaintextMoves is the move a launch makes, run by a quota watch
// tick with its own Keychain check, as the entries the snapshot reports.
func (app *App) watchClaudePlaintextMoves(ctx context.Context) []claudePlaintextMove {
	var moves []claudePlaintextMove
	for _, r := range app.moveClaudePlaintextFallbacks(ctx, app.claudeKeychainUsableNow) {
		if reported, ok := claudePlaintextReported[r.outcome]; ok {
			moves = append(moves, claudePlaintextMove{Path: r.path, Outcome: reported.token, PreservationID: r.id, Accounts: r.accounts})
		}
	}
	return moves
}

// claudeKeychainUsableNow runs the launch's Keychain check without its cache
// and keeps the answer for the statusline: a cached answer never leads to a move.
func (app *App) claudeKeychainUsableNow(ctx context.Context) bool {
	answer, _ := probeAndStoreClaudeKeychain(ctx, app.Paths, app.Env, app.Now())
	return answer == claudeKeychainUsable
}

// recordClaudePlaintextMoves sets the entries on a collected snapshot and
// leaves each moved file out of its claude_plaintext_fallback.
func (s *quotaSnapshot) recordClaudePlaintextMoves(moves []claudePlaintextMove) {
	s.ClaudePlaintextMoves = moves
	if s.ClaudePlaintextFallback == nil {
		return
	}
	remaining := slices.DeleteFunc(slices.Clone(*s.ClaudePlaintextFallback), func(path string) bool {
		return slices.ContainsFunc(moves, func(m claudePlaintextMove) bool {
			return m.Outcome == constants.ClaudePlaintextMoveMoved && m.Path == path
		})
	})
	s.ClaudePlaintextFallback = &remaining
}
