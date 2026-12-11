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

// claudePlaintextLeftover is a renamed file an interrupted move left beside
// path, with the record ID its name carries.
type claudePlaintextLeftover struct {
	path, aside, id string
}

// claudePlaintextLeftovers lists the renamed files beside the candidate paths.
// It reads directories only.
func claudePlaintextLeftovers(candidates []string) []claudePlaintextLeftover {
	var leftovers []claudePlaintextLeftover
	for _, path := range candidates {
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			continue
		}
		prefix := filepath.Base(path) + claudePlaintextAside
		for _, entry := range entries {
			if id, found := strings.CutPrefix(entry.Name(), prefix); found {
				leftovers = append(leftovers, claudePlaintextLeftover{path: path, aside: filepath.Join(filepath.Dir(path), entry.Name()), id: id})
			}
		}
	}
	return leftovers
}

// removeClaudePlaintextLeftovers deletes each renamed file once its bytes match
// the ready record its name carries, and reports the others.
func (app *App) removeClaudePlaintextLeftovers(leftovers []claudePlaintextLeftover) []claudePlaintextResult {
	if len(leftovers) == 0 {
		return nil
	}
	records, _ := preservation.ListRecords(app.Paths.PreservationsDir())
	var results []claudePlaintextResult
	for _, l := range leftovers {
		if !app.removeClaudePlaintextLeftover(records, l.path, l.aside, l.id) {
			results = append(results, claudePlaintextResult{path: l.aside, outcome: claudePlaintextLeftoverKept})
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
