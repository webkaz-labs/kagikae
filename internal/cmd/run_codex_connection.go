package cmd

import (
	"context"
	"errors"
	"io/fs"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type codexConnectionReport struct {
	SchemaVersion int                                   `json:"schema_version"`
	Account       string                                `json:"account"`
	Connections   reportschema.List[codexConnectionRow] `json:"connections"`
	Thread        *codexConnectionThread                `json:"thread,omitempty"`
}

type codexConnectionRow struct {
	PID        int                   `json:"pid"`
	Account    string                `json:"account"`
	Route      string                `json:"route"`
	Thread     *string               `json:"thread"`
	Controller bool                  `json:"controller"`
	Queue      *codexConnectionQueue `json:"queue,omitempty"`
}

type codexConnectionThread struct {
	ID            string  `json:"id"`
	Loaded        *bool   `json:"loaded"`
	ControllerPID *int    `json:"controller_pid"`
	TurnState     *string `json:"turn_state"`
	generation    string
	controllers   int
}

var observeCodexConnections = runner.ObserveCodexConnections

func (app *App) codexConnectionScope(name string) runner.CodexConnectionScope {
	return runner.CodexConnectionScope{LockDir: app.Paths.LocksDir(), Account: name, Home: app.codexSharedRunHome(name)}
}

// codexRunCopyScope is where a Codex on a login copy of name is recorded. It does
// not use the login that codexConnectionScope is about.
func (app *App) codexRunCopyScope(name string) runner.CodexConnectionScope {
	return runner.CodexConnectionScope{LockDir: app.Paths.LocksDir(), Account: name, Home: app.codexRunCopyHome(name)}
}

func (app *App) runCodexConnectionStatus(ctx context.Context, opts commonOpts, name string, pid int, threadID string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	acc, exists, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, name))
	if err != nil {
		return finish(opts, l10n.Errorf("could not read the selected Codex account"))
	}
	if !exists || acc.Name != name || acc.Tool != constants.ToolCodex {
		return finish(opts, errAccountNotRegistered(constants.ToolCodex, name))
	}

	report := codexConnectionReport{
		SchemaVersion: constants.SchemaVersion, Account: name, Connections: []codexConnectionRow{},
	}
	scope := app.codexConnectionScope(name)
	if threadID != "" {
		report.Thread = app.observeCodexConnectionThread(ctx, scope, threadID)
	}
	queryPID := pid
	if report.Thread != nil {
		queryPID = 0
	}
	var queueGeneration string
	for _, source := range []runner.CodexConnectionScope{scope, app.codexRunCopyScope(name)} {
		connections, err := observeCodexConnections(source, queryPID)
		if err != nil {
			return finish(opts, l10n.Errorf("could not read the running Codex connections"))
		}
		generation := report.addConnections(connections, pid)
		if source == scope {
			queueGeneration = generation
		}
	}
	if opts.Format == formatJSON {
		if queueGeneration != "" && report.Thread.controllers == 1 && len(report.Connections) == 1 {
			report.Connections[0].Queue = readCodexQueue(ctx, scope.Home, queueGeneration)
		}
		return encodeJSON(report)
	}
	printCodexConnectionStatus(report)
	return constants.ExitOK
}

func (report *codexConnectionReport) addConnections(connections []runner.CodexConnection, pid int) string {
	var queueGeneration string
	for _, connection := range connections {
		if report.Thread != nil {
			if connection.ThreadID != report.Thread.ID {
				continue
			}
			if connection.Controller {
				report.Thread.controllers++
				report.Thread.ControllerPID = new(connection.PID)
				if pid == connection.PID && connection.Route == constants.RunConnectionTerminalLocal &&
					connection.QueueReady && connection.QueueGeneration == report.Thread.generation {
					queueGeneration = connection.QueueGeneration
				}
			}
		}
		if pid != 0 && connection.PID != pid {
			continue
		}
		row := codexConnectionRow{PID: connection.PID, Account: report.Account, Route: connection.Route, Controller: connection.Controller}
		if connection.ThreadID != "" {
			row.Thread = new(connection.ThreadID)
		}
		report.Connections = append(report.Connections, row)
	}
	return queueGeneration
}

func (app *App) observeCodexConnectionThread(ctx context.Context, scope runner.CodexConnectionScope, id string) *codexConnectionThread {
	thread := &codexConnectionThread{ID: id}
	ref, err := readCodexTUIReference(ctx, scope.Home)
	if errors.Is(err, fs.ErrNotExist) {
		thread.Loaded = new(false)
		return thread
	}
	if err != nil || (ref.mode != constants.RunConnectionShared && ref.mode != constants.RunConnectionTerminalLocal) ||
		validateCodexTUISocket(ref.socket) != nil {
		return thread
	}
	home, err := codexSharedEntry(scope.Home, true, false)
	if err != nil || home.Mode().Perm()&0o077 != 0 {
		return thread
	}
	generation := codexTUIEngineGeneration(ctx, ref.socket)
	if generation == "" {
		return thread
	}
	initialized, err := hasInitializedCodexServer(scope, generation, ref.mode)
	if err != nil || !initialized {
		return thread
	}
	load, turnState := runner.ObserveCodexThread(ctx, ref.socket, id, app.codexAppServerDialer(generation))
	switch load {
	case runner.CodexThreadLoaded:
		thread.Loaded = new(true)
	case runner.CodexThreadUnloaded:
		thread.Loaded = new(false)
	}
	if turnState != "" {
		thread.TurnState = new(turnState)
		if load == runner.CodexThreadLoaded && ref.mode == constants.RunConnectionTerminalLocal {
			thread.generation = generation
		}
	}
	return thread
}

func printCodexConnectionStatus(report codexConnectionReport) {
	if len(report.Connections) == 0 {
		reportf("no matching Codex connections for %s", report.Account)
	}
	for _, row := range report.Connections {
		if row.Thread == nil {
			reportf("Codex %s: PID %d, %s", row.Account, row.PID, row.Route)
			continue
		}
		reportf("Codex %s: PID %d, %s, thread %s", row.Account, row.PID, row.Route, *row.Thread)
	}
	if report.Thread != nil {
		state := l10n.Sprintf("unknown")
		if report.Thread.Loaded != nil {
			state = l10n.Sprintf("not loaded")
			if *report.Thread.Loaded {
				state = l10n.Sprintf("loaded")
			}
		}
		reportf("Codex thread %s: %s", report.Thread.ID, state)
		if report.Thread.ControllerPID != nil {
			reportf("controlling terminal process: PID %d", *report.Thread.ControllerPID)
		}
	}
}
