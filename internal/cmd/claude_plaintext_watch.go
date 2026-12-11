package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudePlaintextMove is one claude_plaintext_moves entry of a quota watch
// snapshot (docs/CLI.md § Watch plaintext moves). It names a path, a record ID
// and account names, never anything read from the file.
type claudePlaintextMove struct {
	Path           string   `json:"path"`
	Outcome        string   `json:"outcome"`
	PreservationID string   `json:"preservation_id,omitempty"`
	Accounts       []string `json:"accounts,omitempty"`
}

// claudePlaintextMoveOutcomes holds the outcomes a launch warns about; a file
// a condition left in place has none.
var claudePlaintextMoveOutcomes = map[claudePlaintextOutcome]string{
	claudePlaintextMoved:        constants.ClaudePlaintextMoveMoved,
	claudePlaintextKeptNewer:    constants.ClaudePlaintextMoveKeptNewer,
	claudePlaintextChanged:      constants.ClaudePlaintextMoveChanged,
	claudePlaintextRenewing:     constants.ClaudePlaintextMoveRenewing,
	claudePlaintextFailed:       constants.ClaudePlaintextMoveFailed,
	claudePlaintextLeftoverKept: constants.ClaudePlaintextMoveLeftoverKept,
}

// watchClaudePlaintextMoves is the move a launch makes, run by a quota watch
// tick with its own Keychain check, as the entries the snapshot reports.
func (app *App) watchClaudePlaintextMoves(ctx context.Context) []claudePlaintextMove {
	var moves []claudePlaintextMove
	for _, r := range app.moveClaudePlaintextFallbacks(ctx, app.claudeKeychainUsableNow) {
		if outcome, ok := claudePlaintextMoveOutcomes[r.outcome]; ok {
			moves = append(moves, claudePlaintextMove{Path: r.path, Outcome: outcome, PreservationID: r.id, Accounts: r.accounts})
		}
	}
	return moves
}

// claudeKeychainUsableNow runs the launch's Keychain check without its cache
// and keeps the answer for the statusline: a cached answer never leads to a move.
func (app *App) claudeKeychainUsableNow(ctx context.Context) bool {
	answer, _ := probeClaudeKeychain(ctx)
	storeClaudeKeychainAccess(app.Paths, app.Env, answer, app.Now())
	return answer == claudeKeychainUsable
}
