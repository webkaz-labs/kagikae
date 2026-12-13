package cmd

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const sessionsSynopsis = "sessions codex [--source managed_server|herdr] [--json] | " + toolName + " sessions claude [--json]"

// sessionsEnvelope is the command-owned JSON envelope every session reading
// shares; each report adds its own `sessions` rows after it.
type sessionsEnvelope struct {
	SchemaVersion int              `json:"schema_version"`
	Tool          string           `json:"tool"`
	Source        string           `json:"source"`
	Scope         string           `json:"scope"`
	State         string           `json:"state"`
	ObservedAt    time.Time        `json:"observed_at"`
	ActualAuth    string           `json:"actual_auth"`
	Truncated     bool             `json:"truncated"`
	Adoption      *adoptionSummary `json:"adoption,omitempty"`
}

// sessionsReport is `kae sessions codex` over adapter metadata.
type sessionsReport struct {
	sessionsEnvelope
	Sessions reportschema.List[codexSessionRow] `json:"sessions"`
}

// codexSessionRow is an observed thread and, while a Codex switch receipt
// covers it, its adoption (docs/CLI.md § Session adoption after a switch).
type codexSessionRow struct {
	codex.Session
	Adoption *sessionadoption.Row `json:"adoption,omitempty"`
}

func buildSessionsReport(observation codex.SessionObservation) sessionsReport {
	rows := make([]codexSessionRow, 0, len(observation.Sessions))
	for _, session := range observation.Sessions {
		rows = append(rows, codexSessionRow{Session: session})
	}
	return sessionsReport{sessionsEnvelope: sessionsEnvelope{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, Source: constants.SessionSourceManaged,
		Scope: constants.SessionScopeRealHome, State: observation.State, ObservedAt: observation.ObservedAt,
		ActualAuth: constants.SessionUnknown, Truncated: observation.Truncated,
	}, Sessions: rows}
}

// cmdSessions explicitly observes sessions from the selected existing source.
// It does not share account, quota or health-check collection paths.
func cmdSessions(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positional := splitArgs(args, "source")
	var source string
	var parsed *flag.FlagSet
	opts, ok := parseCommon("sessions", flags, false, func(fs *flag.FlagSet) {
		parsed = fs
		registerSessionsFlags(fs, &source)
	})
	if !ok {
		return constants.ExitUsage
	}
	sourceSet := false
	parsed.Visit(func(f *flag.Flag) { sourceSet = sourceSet || f.Name == "source" })
	if len(positional) == 1 && positional[0] == constants.ToolClaude && !sourceSet {
		return runClaudeSessions(newApp(opts.ConfigPath), opts.Format == formatJSON)
	}
	if len(positional) != 1 || positional[0] != constants.ToolCodex || source != constants.SessionSourceManaged && source != constants.SessionSourceHerdr {
		return usageLine(sessionsSynopsis)
	}
	if source == constants.SessionSourceHerdr {
		return runHerdrSessions(ctx, newApp(opts.ConfigPath), opts.Format == formatJSON)
	}
	return runSessions(ctx, newApp(opts.ConfigPath), opts.Format == formatJSON)
}

func runSessions(ctx context.Context, app *App, jsonOutput bool) int {
	env := app.realHomeEnv()
	inner := env.Getenv
	env.Getenv = func(key string) string {
		if key == "CODEX_HOME" {
			return ""
		}
		return inner(key)
	}
	innerLookup := env.LookupEnv
	env.LookupEnv = func(key string) (string, bool) {
		if key == "CODEX_HOME" {
			return "", false
		}
		if innerLookup != nil {
			return innerLookup(key)
		}
		value := inner(key)
		return value, value != ""
	}
	spec := (codex.Codex{}).ResidentDaemon(env)
	observation := codex.EmptySessions(app.Now())
	receipt := app.applicableReceipts().Codex
	// Turns and the second probe only while the receipt has a first probe.
	adopting := receipt != nil && receipt.Probe != nil
	var observed string
	var after *state.CodexAdoptionProbe
	if socket, state := socketOf(spec, app.euid()); state == "" {
		includeParents := jsonOutput && app.Env.Getenv(constants.SessionsParentThreadIDEnv) == "1"
		if adopting {
			observation = codex.ObserveSessionsWithTurns(ctx, runner.CaptureCodexAppServerPeer(app.unixDialer(), &observed), socket, toolVersion, app.Now(), includeParents)
			after = app.codexAdoptionProbe(ctx, spec)
		} else {
			observation = codex.ObserveSessions(ctx, app.unixDialer(), socket, toolVersion, app.Now(), includeParents)
		}
	}
	report := buildSessionsReport(observation)
	if receipt != nil {
		var rows []*sessionadoption.Row
		if adopting {
			before := codexProbeOf(receipt.Probe)
			for i := range report.Sessions {
				row := &report.Sessions[i]
				row.Adoption = sessionadoption.CodexRow(receipt.SwitchedAt, sessionadoption.Login(receipt.TargetLogin),
					before, codexProbeOf(after), observed, row.TurnsRead, codexTurnsOf(row.Turns)).Row()
				rows = append(rows, row.Adoption)
			}
		}
		report.Adoption = summaryOf(receipt.Account, receipt.SwitchedAt, rows)
	}
	if jsonOutput {
		return encodeJSON(report)
	}
	printSessions(report)
	return constants.ExitOK
}

func printSessions(report sessionsReport) {
	reportf("codex sessions (real-home managed server), observed %s: %s; actual login: unknown", report.ObservedAt.Format(time.RFC3339Nano), sessionStateText(report.State))
	for _, row := range report.Sessions {
		fmt.Printf("  %s: %s", row.ThreadID, sessionStatusText(row.Status))
		if row.SessionID != "" {
			fmt.Printf("  %s", l10n.Sprintf("session ID: %s", row.SessionID))
		}
		for _, flag := range row.ActiveFlags {
			switch flag {
			case constants.SessionWaitingApproval:
				fmt.Printf("  %s", l10n.Sprintf("waiting for approval"))
			case constants.SessionWaitingInput:
				fmt.Printf("  %s", l10n.Sprintf("waiting for user input"))
			}
		}
		if row.CWD != "" {
			fmt.Printf("  %s", row.CWD)
		}
		if row.Adoption != nil {
			fmt.Printf("  %s", adoptionRowText(row.Adoption))
		}
		fmt.Println()
	}
	printAdoptionSummary(report.Adoption)
	if report.Truncated {
		reportf("session observation truncated")
	}
	if report.State == constants.SessionAvailable && len(report.Sessions) == 0 {
		reportf("no loaded sessions observed")
	}
}

func sessionStateText(state string) string {
	switch state {
	case constants.SessionAvailable:
		return l10n.Sprintf("available")
	case constants.SessionPartial:
		return l10n.Sprintf("partial observation")
	case constants.SessionUnsupported:
		return l10n.Sprintf("session observation unsupported")
	default:
		return l10n.Sprintf("session observation unavailable")
	}
}

func sessionStatusText(status string) string {
	switch status {
	case constants.SessionIdle:
		return l10n.Sprintf("idle")
	case constants.SessionBusy:
		return l10n.Sprintf("busy")
	case constants.SessionActive:
		return l10n.Sprintf("session active")
	case constants.SessionNotLoaded:
		return l10n.Sprintf("not loaded")
	case constants.SessionSystemError:
		return l10n.Sprintf("system error")
	default:
		return l10n.Sprintf("unknown")
	}
}
