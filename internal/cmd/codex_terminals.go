package cmd

import (
	"context"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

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
	if !ok {
		return codexTerminals{}, false
	}
	bound := app.boundDirectories(constants.ToolCodex)
	for _, pid := range pids {
		open, read := files[pid]
		own, holds, known := open.codexHome(home)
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

// Files codex keeps in its own home. A sessions path says nothing of the home:
// kae run links that directory to the real home's.
var (
	codexHomeLock   = regexp.MustCompile(`^(/.*)/(?:tmp/arg0[^/]*/codex-arg0[^/]*/\.lock|thread-writer-locks/[^/]+\.lock)$`)
	codexHomeSQLite = regexp.MustCompile(`^(/.*)/(?:state|logs|queue|goals|memories)_[0-9]+\.sqlite(?:-wal|-shm)?$`)
)

// codexHome reads which codex home the open files belong to: own is whether it is
// home, and holds whether the process has a conversation open itself. known is
// false when no file tells the home or they name several.
func (o codexOpenPaths) codexHome(home string) (own, holds, known bool) {
	homes := map[string]bool{}
	for _, form := range []*regexp.Regexp{codexHomeLock, codexHomeSQLite} {
		for _, path := range o.paths {
			if m := form.FindStringSubmatch(path); m != nil {
				homes[m[1]] = true
			}
		}
		// The databases can be configured elsewhere; the locks cannot.
		if len(homes) > 0 {
			break
		}
	}
	for _, path := range o.paths {
		if strings.HasPrefix(path, filepath.Join(home, "thread-writer-locks")+"/") ||
			strings.HasPrefix(path, filepath.Join(home, "sessions")+"/") && strings.HasSuffix(path, ".jsonl") {
			holds = true
		}
	}
	return homes[home], holds, len(homes) == 1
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

// notice prints what the counts say, before the write.
func (n codexTerminals) notice() {
	switch {
	case n.Staying == 1:
		warnf("codex: 1 open terminal outside the managed daemon keeps the account it started with; to move it to the live account, exit it once its turn ends and, in the same directory, run: codex --no-daemon resume <session-id>")
	case n.Staying > 1:
		warnf("codex: %d open terminals outside the managed daemon keep the account they started with; to move one to the live account, exit it once its turn ends and, in the same directory, run: codex --no-daemon resume <session-id>", n.Staying)
	}
	switch {
	case n.Unknown == 1:
		warnf("codex: could not tell whether 1 open terminal keeps the account it started with")
	case n.Unknown > 1:
		warnf("codex: could not tell whether %d open terminals keep the account they started with", n.Unknown)
	}
	switch {
	case n.OwnLogin == 1:
		notef("codex: 1 open terminal has a login of its own (kae run, a bound directory or an isolated home) and keeps it, as intended")
	case n.OwnLogin > 1:
		notef("codex: %d open terminals have a login of their own (kae run, a bound directory or an isolated home) and keep it, as intended", n.OwnLogin)
	}
}
