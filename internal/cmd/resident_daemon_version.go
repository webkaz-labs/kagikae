package cmd

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// residentDaemonVersionEnabled turns on resident_drift's `daemon version` half
// (docs/CLI.md § `kae doctor --json`, resident_drift), on by default since the
// local acceptance observed that `codex app-server daemon version` starts no
// daemon when none runs and answers with IP traffic denied (codex 0.160.1, 2026-10-06).
// A var so a test can turn it off and prove the half then runs nothing.
var residentDaemonVersionEnabled = true

// daemonVersionProbe is one `daemon version` run planned for the probe round.
type daemonVersionProbe struct {
	tool   string
	holder adapter.ResidentHolder
	spec   adapter.DaemonSpec
}

// planDaemonVersion returns the `daemon version` run for ad, or ok=false when
// the half is disabled, ad has no managed daemon, or its binary is not on PATH
// (binary_present reports that). The spec is the real home's, like the socket
// half's: CODEX_HOME is set to it explicitly, never inherited from a bound
// directory.
func (app *App) planDaemonVersion(tool string, ad adapter.Adapter, realHome adapter.Env) (daemonVersionProbe, bool) {
	if !residentDaemonVersionEnabled {
		return daemonVersionProbe{}, false
	}
	h, ok := ad.(adapter.ResidentHolder)
	if !ok {
		return daemonVersionProbe{}, false
	}
	spec := h.ResidentDaemon(realHome)
	if len(spec.Status) == 0 {
		return daemonVersionProbe{}, false
	}
	if _, err := app.Env.LookPath(spec.Status[0]); err != nil {
		return daemonVersionProbe{}, false
	}
	return daemonVersionProbe{tool: tool, holder: h, spec: spec}, true
}

// daemonVersionProbes plans one `daemon version` probe per tool in tools for
// doctorProbeRound; a nil entry spawns nothing (planDaemonVersion).
func (app *App) daemonVersionProbes(tools []string) []roundProbe {
	probes := make([]roundProbe, len(tools))
	realHome := app.realHomeEnv()
	for i, tool := range tools {
		ad, err := adapter.ForTool(tool)
		if err != nil {
			continue
		}
		if p, ok := app.planDaemonVersion(tool, ad, realHome); ok {
			probes[i] = func(ctx context.Context) (adapter.Check, bool) { return p.run(ctx, app) }
		}
	}
	return probes
}

// run executes the status command under ctx (the round's deadline) through
// runner.QueryWithEnv, which waits for the command only and not for a daemon it
// may leave running, and returns the finding, if any.
func (p daemonVersionProbe) run(ctx context.Context, app *App) (adapter.Check, bool) {
	stdout, code, err := app.queryDaemonVersion(ctx, p.spec)
	if err != nil || code != 0 {
		return adapter.Check{}, false // a failing, killed or unstartable probe is skipped, like `--version`
	}
	running, socket, ok := p.holder.ParseDaemonStatus([]byte(stdout))
	if !ok || !running || !socketMoved(socket, p.spec.Socket) {
		return adapter.Check{}, false
	}
	return adapter.Check{
		Tool: p.tool, Code: constants.CheckResidentDrift, Status: constants.StatusWarn,
		Message: msgf("%s's managed daemon reports that it is running, but not at the socket kae looks for, "+
			"so %s has changed where it puts the socket and a switch can no longer find the daemon to restart it; "+
			"after each %s switch, run: %s",
			p.tool, p.tool, p.tool, app.residentRestartCommand(p.holder, p.spec)),
	}, true
}

// errDaemonCommandMissing is a status command that is not on PATH.
var errDaemonCommandMissing = errors.New("daemon status command not found")

// queryDaemonVersion runs the daemon's status command. err is a status command
// that is missing (errDaemonCommandMissing), was refused, could not start or
// whose output could not be read; it is no answer, like a failing exit.
func (app *App) queryDaemonVersion(ctx context.Context, spec adapter.DaemonSpec) (string, int, error) {
	if app.daemonStatusQuery != nil {
		out, code := app.daemonStatusQuery(ctx, spec.Env, spec.Status[0], spec.Status[1:]...)
		return out, code, nil
	}
	binary, err := app.Env.LookPath(spec.Status[0])
	if err != nil || !filepath.IsAbs(binary) {
		return "", constants.ExitUnsupported, errDaemonCommandMissing
	}
	return runner.QueryWithEnv(ctx, runner.Request{Name: binary, Args: spec.Status[1:], Dir: callerDir(), Env: runner.Environ(spec.Env...)})
}

// socketMoved reports whether a running daemon's reported socket is not the
// declared one, compared after resolving symlinks as the socket half resolves
// the declared one (resolveDeclaredSocket): the declared socket does not exist
// while the reported one does, or both exist and resolve to different paths. A
// reported path that does not resolve is no evidence either way, nor is an error
// other than a missing declared socket.
func socketMoved(reported, declared string) bool {
	got, err := filepath.EvalSymlinks(reported)
	if err != nil {
		return false
	}
	want, absent, err := resolveDeclaredSocket(declared)
	if err != nil {
		return false
	}
	return absent || got != want
}
