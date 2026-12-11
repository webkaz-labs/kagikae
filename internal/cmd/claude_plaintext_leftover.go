package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/preservation"
)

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
	release, err := app.acquireClaudePlaintextLock(path)
	if err != nil {
		// A move in progress owns it.
		return true
	}
	defer release()
	if !preservation.ValidID(id) {
		return false
	}
	i := slices.IndexFunc(records, func(r preservation.Record) bool { return r.ID == id })
	if i < 0 || records[i].Origin.Mode != constants.PreservationModeClaudePlaintext ||
		records[i].Origin.Locator.Target != path || records[i].State != constants.PreservationStateReady {
		return false
	}
	read, err := claude.ReadPlaintextFile(aside)
	if err != nil {
		return false
	}
	matches := preservation.Digest(read.Data) == records[i].Digest
	read.Clear()
	if !matches || os.Remove(aside) != nil {
		return false
	}
	_ = patch.SyncDir(filepath.Dir(aside))
	return true
}
