package cmd

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// codexTerminals counts the codex processes on a terminal that a switch of the
// real home does not move (docs/CLI.md § kae use Semantics, step 6): counts
// only, no PID, path or thread.
type codexTerminals struct {
	// Staying hold a conversation of the real home themselves, not through the
	// managed daemon, and keep the account they started with.
	Staying int `json:"staying"`
	// OwnLogin run on another codex home or in a bound directory.
	OwnLogin int `json:"own_login"`
	// Unknown are those whose codex home kae could not tell.
	Unknown int `json:"unknown"`
}

const (
	// codexTerminalLimit bounds the processes whose open files are read.
	codexTerminalLimit = 64
	// codexFilesLimit bounds that read; past it the switch falls back to the
	// fixed warning.
	codexFilesLimit = 2 * time.Second
)

// codexOpenPaths are the paths one process has open and its working directory.
type codexOpenPaths struct {
	cwd   string
	paths []string
}

// codexProcessFilesFunc reads the open paths of pids; a PID it could not read is
// missing from the result.
type codexProcessFilesFunc func(ctx context.Context, pids []int) (map[int]codexOpenPaths, bool)

// parseLsofFields reads lsof -F fn output: a p line starts a process, an f line
// a descriptor and an n line its name.
func parseLsofFields(out string) map[int]codexOpenPaths {
	files := map[int]codexOpenPaths{}
	pid, descriptor := 0, ""
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			continue
		}
		switch value := line[1:]; line[0] {
		case 'p':
			pid, _ = strconv.Atoi(value)
			files[pid] = codexOpenPaths{}
		case 'f':
			descriptor = value
		case 'n':
			open := files[pid]
			if descriptor == "cwd" {
				open.cwd = value
			} else {
				open.paths = append(open.paths, value)
			}
			files[pid] = open
		}
	}
	return files
}

// observeCodexTerminals counts the terminals for the codex home home, a physical
// path. ok is false when the process list or the open files could not be read.
func (app *App) observeCodexTerminals(ctx context.Context, home string) (counts codexTerminals, ok bool) {
	processes, ok := app.processes()
	if !ok {
		return codexTerminals{}, false
	}
	var pids []int
	for pid, p := range processes {
		// A codex below another codex is its helper, not a terminal of its own.
		if p.Name == constants.ToolCodex && p.Terminal && processes[p.Parent].Name != constants.ToolCodex {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		return codexTerminals{}, true
	}
	if len(pids) > codexTerminalLimit {
		return codexTerminals{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, codexFilesLimit)
	defer cancel()
	files, ok := app.codexProcessFiles(ctx, pids)
	if !ok || len(files) < len(pids) {
		// A terminal that exited since the list is no terminal to count, and one
		// such PID fails lsof's whole answer. List again and read once more.
		now, listed := app.processes()
		if !listed {
			return codexTerminals{}, false
		}
		pids = slices.DeleteFunc(pids, func(pid int) bool { return now[pid].Name != constants.ToolCodex })
		if !ok && len(pids) > 0 {
			if files, ok = app.codexProcessFiles(ctx, pids); !ok {
				return codexTerminals{}, false
			}
		}
	}
	bound := app.boundDirectories(constants.ToolCodex)
	for _, pid := range pids {
		open, read := files[pid]
		own, holds, known := codex.HomeOfOpenFiles(open.paths, home)
		switch {
		case read && withinAny(open.cwd, bound), known && !own:
			counts.OwnLogin++
		case !known:
			counts.Unknown++
		case holds:
			counts.Staying++
		}
		// The rest has the real home and no conversation of its own: it goes
		// through the managed daemon, or has not started one.
	}
	return counts, true
}

// entry is the session item of the report.
func (n codexTerminals) entry() residentEntry {
	entry := residentEntry{
		Kind: constants.ResidentKindSession, Observed: constants.ResidentObservedAbsent,
		Outcome: constants.ResidentOutcomeNone, Terminals: &n,
	}
	switch {
	case n.Staying > 0:
		entry.Observed, entry.Outcome = constants.ResidentObservedPresent, constants.ResidentOutcomeWarned
	case n.Unknown > 0:
		entry.Observed, entry.Outcome = constants.ResidentObservedUnknown, constants.ResidentOutcomeWarned
	}
	return entry
}

// notice has slot say what the counts say, before the write.
func (n codexTerminals) notice(slot *residentSlot) {
	switch {
	case n.Staying == 1:
		slot.say(warnLine(msgf("codex: 1 open terminal outside the managed daemon keeps the account it started with; to move it to the live account, exit it once its turn ends and, in the same directory, run: codex --no-daemon resume <session-id>")))
	case n.Staying > 1:
		slot.say(warnLine(msgf("codex: %d open terminals outside the managed daemon keep the account they started with; to move one to the live account, exit it once its turn ends and, in the same directory, run: codex --no-daemon resume <session-id>", n.Staying)))
	}
	switch {
	case n.Unknown == 1:
		slot.say(warnLine(msgf("codex: could not tell whether 1 open terminal keeps the account it started with")))
	case n.Unknown > 1:
		slot.say(warnLine(msgf("codex: could not tell whether %d open terminals keep the account they started with", n.Unknown)))
	}
	switch {
	case n.OwnLogin == 1:
		slot.say(noteLine(msgf("codex: 1 open terminal has a login of its own (kae run, a bound directory or an isolated home) and keeps it, as intended")))
	case n.OwnLogin > 1:
		slot.say(noteLine(msgf("codex: %d open terminals have a login of their own (kae run, a bound directory or an isolated home) and keep it, as intended", n.OwnLogin)))
	}
}
