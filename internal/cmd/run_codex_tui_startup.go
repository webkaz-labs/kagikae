package cmd

import (
	"context"
	"errors"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type codexStartupFailure struct {
	Stage      string `json:"stage"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Signal     int    `json:"signal,omitempty"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

type codexStartupProgress struct {
	note      func(message)
	started   time.Time
	next      time.Duration
	indexSeen bool
	setup     bool
}

// newCodexSetupProgress reports a wait for the setup lock, which another
// launch or a previous server that is still stopping holds.
func newCodexSetupProgress(note func(message)) *codexStartupProgress {
	return &codexStartupProgress{note: note, started: time.Now(), next: 5 * time.Second, setup: true}
}

func newCodexStartupProgress(note func(message)) *codexStartupProgress {
	progress := &codexStartupProgress{note: note, started: time.Now(), next: 5 * time.Second}
	if note != nil {
		note(msgf("Starting Codex and waiting for its app-server."))
	}
	return progress
}

func (p *codexStartupProgress) tick(now time.Time) {
	if p.note == nil {
		return
	}
	elapsed := now.Sub(p.started)
	if elapsed >= p.next {
		seconds := int(elapsed / time.Second)
		if p.setup {
			p.note(msgf("Waiting for another Codex launch or the previous app-server to finish (%d seconds elapsed).", seconds))
		} else {
			p.note(msgf("Waiting for the Codex app-server (%d seconds elapsed).", seconds))
		}
		p.next = elapsed + 10*time.Second
	}
}

func (p *codexStartupProgress) event(stage string, event runner.CodexTUIStartupEvent, ok bool) error {
	if !ok || event.Kind == runner.CodexTUIStartupGuardFailed {
		return codexStartupFailed(constants.RunReasonCodexStartupFailed, stage, nil, 0, event.Diagnostic)
	}
	switch event.Kind {
	case runner.CodexTUIStartupIndexing:
		if p.note != nil && !p.indexSeen {
			p.note(msgf("Codex is indexing conversation history."))
			p.indexSeen = true
		}
	case runner.CodexTUIStartupEngineExited:
		var code *int
		if event.Signal == 0 {
			code = &event.ExitCode
		}
		reason := constants.RunReasonCodexStartupExited
		if event.Diagnostic == runner.CodexTUIStartupDiagnosticBackfillTimeout {
			reason = constants.RunReasonCodexStartupTimeout
		}
		return codexStartupFailed(reason, stage, code, event.Signal, event.Diagnostic)
	}
	return nil
}

func codexStartupInterrupted(ctx context.Context, stage string) *cmdError {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		result := codexStartupFailed(constants.RunReasonCodexStartupCanceled, stage, nil, 0, runner.CodexTUIStartupDiagnosticUnknown)
		var interrupted *cmdError
		if errors.As(context.Cause(ctx), &interrupted) {
			result.exit = interrupted.exit
		}
		return result
	}
	return codexStartupFailed(constants.RunReasonCodexStartupTimeout, stage, nil, 0, runner.CodexTUIStartupDiagnosticUnknown)
}

func codexStartupPhase(stage string) message {
	switch stage {
	case constants.CodexStartupSetup:
		return msgf("preparing the account and shared app-server")
	case constants.CodexStartupLaunch:
		return msgf("starting the app-server process")
	case constants.CodexStartupAttach:
		return msgf("connecting the terminal to the app-server")
	default:
		return msgf("waiting for the app-server to accept connections")
	}
}

func codexStartupFailed(reason, stage string, code *int, signal syscall.Signal, diagnostic runner.CodexTUIStartupDiagnostic) *cmdError {
	phase := codexStartupPhase(stage)
	exit := constants.ExitUnsupported
	detail := msgf("The Codex app-server startup failed.")
	switch {
	case reason == constants.RunReasonCodexStartupCanceled:
		exit = constants.ExitCancelled
		detail = msgf("Codex startup was canceled.")
	case code != nil:
		detail = msgf("The Codex app-server exited with code %d.", *code)
	case signal != 0:
		detail = msgf("The Codex app-server was terminated by signal %d.", int(signal))
	case reason == constants.RunReasonCodexStartupTimeout:
		detail = msgf("Codex startup timed out.")
	}
	result := errf(exit, "%s Stage was %s.", detail, phase).withReason(reason)
	diagnosticCode, description := codexStartupDiagnostic(diagnostic)
	if diagnosticCode != "" {
		result = errf(exit, "%s Stage was %s. %s", detail, phase, description).withReason(reason)
	}
	result.codexStartup = &codexStartupFailure{Stage: stage, ExitCode: code, Signal: int(signal), Diagnostic: diagnosticCode}
	return result
}

func codexStartupDiagnostic(diagnostic runner.CodexTUIStartupDiagnostic) (string, message) {
	switch diagnostic {
	case runner.CodexTUIStartupDiagnosticConfig:
		return constants.CodexStartupDiagnosticConfig, msgf("Codex could not load its configuration.")
	case runner.CodexTUIStartupDiagnosticStateDB:
		return constants.CodexStartupDiagnosticStateDB, msgf("Codex could not initialize its local session database.")
	case runner.CodexTUIStartupDiagnosticBackfillTimeout:
		return constants.CodexStartupDiagnosticBackfillTimeout, msgf("Codex timed out waiting for the conversation index.")
	case runner.CodexTUIStartupDiagnosticExecutable:
		return constants.CodexStartupDiagnosticExecutable, msgf("The Codex executable could not be found.")
	default:
		return "", message{}
	}
}
