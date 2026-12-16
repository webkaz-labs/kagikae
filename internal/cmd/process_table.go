package cmd

// processEntry is one process of the current user, from the process list
// alone: no argument and no environment (docs/SECURITY.md § Process list).
type processEntry struct {
	PID, Parent int
	Name        string
	// Terminal is whether it has a controlling terminal.
	Terminal bool
}

// processLimit bounds one reading of the process list; a longer list is not
// read in part.
const processLimit = 16384

// processTable is one reading of the process list by PID.
type processTable map[int]processEntry

func processTableOf(entries []processEntry) processTable {
	table := make(processTable, len(entries))
	for _, e := range entries {
		table[e.PID] = e
	}
	return table
}

// runsOnKaeLogin reports whether the list shows that kae run started pid with a
// login of its own: kae is its parent and keeps the launch's guard, another
// child named kae without a terminal, beside it. Such a guard holds the locks
// of a shared-config or isolated launch; kae run --current without a recorded
// account has none, and a process further down, a claude inside kae run codex
// for example, has another parent. Anything else is not shown.
func (t processTable) runsOnKaeLogin(pid int) bool {
	parent, ok := t[t[pid].Parent]
	if !ok || parent.Name != toolName {
		return false
	}
	for _, e := range t {
		if e.Parent == parent.PID && e.PID != pid && e.Name == toolName && !e.Terminal {
			return true
		}
	}
	return false
}

// processes is the process list, through App.processList in tests.
func (app *App) processes() (processTable, bool) {
	read := app.processList
	if read == nil {
		read = readProcessList
	}
	entries, ok := read()
	return processTableOf(entries), ok
}
