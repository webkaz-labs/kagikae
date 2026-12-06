package runner

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

type CodexTUIStartupEventKind uint8

const (
	CodexTUIStartupIndexing CodexTUIStartupEventKind = iota + 1
	CodexTUIStartupEngineExited
	CodexTUIStartupGuardFailed
)

type CodexTUIStartupDiagnostic uint8

const (
	CodexTUIStartupDiagnosticUnknown CodexTUIStartupDiagnostic = iota
	CodexTUIStartupDiagnosticConfig
	CodexTUIStartupDiagnosticStateDB
	CodexTUIStartupDiagnosticBackfillTimeout
	CodexTUIStartupDiagnosticExecutable
)

type CodexTUIStartupEvent struct {
	Kind       CodexTUIStartupEventKind
	ExitCode   int // -1 when the engine was terminated by Signal.
	Signal     syscall.Signal
	Diagnostic CodexTUIStartupDiagnostic
}

type CodexTUIGuardHandle struct {
	Startup <-chan CodexTUIStartupEvent
	Done    <-chan error
	status  *os.File
}

// FinishStartup stops observing startup after readiness or cancellation.
func (g *CodexTUIGuardHandle) FinishStartup() {
	_ = g.status.Close()
}

// The private pipe carries at most one indexing event followed by an exit.
func readCodexTUIStartupEvents(status *os.File, events chan<- CodexTUIStartupEvent) {
	defer close(events)
	defer status.Close()
	var indexed bool
	var frame [4]byte
	for {
		_, err := io.ReadFull(status, frame[:])
		if errors.Is(err, os.ErrClosed) {
			return
		}
		if err == nil {
			kind := CodexTUIStartupEventKind(frame[0])
			switch {
			case kind == CodexTUIStartupIndexing && !indexed && frame[1] == 0 && frame[2] == 0 && frame[3] == 0:
				indexed = true
				events <- CodexTUIStartupEvent{Kind: kind}
				continue
			case kind == CodexTUIStartupEngineExited && frame[2] < 127 &&
				(frame[2] == 0 || frame[1] == 0) && frame[3] <= byte(CodexTUIStartupDiagnosticBackfillTimeout):
				exit := CodexTUIStartupEvent{Kind: kind, ExitCode: int(frame[1]), Signal: syscall.Signal(frame[2]), Diagnostic: CodexTUIStartupDiagnostic(frame[3])}
				if exit.Signal != 0 {
					exit.ExitCode = -1
				}
				events <- exit
				return
			}
		}
		events <- CodexTUIStartupEvent{Kind: CodexTUIStartupGuardFailed}
		return
	}
}

// After listener publication, continue draining stderr so closing the startup
// observer cannot disrupt the running engine.
type codexTUIStartupStderr struct {
	mu         sync.Mutex
	statusFD   int
	stopped    bool
	indexed    bool
	diagnostic CodexTUIStartupDiagnostic
	line       [4096]byte
	used       int
	dropping   bool
}

func (w *codexTUIStartupStderr) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for rest := p; len(rest) != 0 && !w.stopped; {
		chunk, remaining, complete := bytes.Cut(rest, []byte("\n"))
		rest = remaining
		if !w.dropping && len(chunk) <= len(w.line)-w.used {
			w.used += copy(w.line[w.used:], chunk)
		} else {
			w.dropping = true
		}
		if complete {
			w.finishLine()
		}
	}
	return len(p), nil
}

func (w *codexTUIStartupStderr) finishLine() {
	if !w.dropping {
		line := bytes.TrimSuffix(w.line[:w.used], []byte("\r"))
		if !w.indexed && codexTUIBackfillRunning(line) {
			w.indexed = true
			_, _ = unix.Write(w.statusFD, []byte{byte(CodexTUIStartupIndexing), 0, 0, 0})
		}
		if diagnostic := codexTUIStartupFailure(line); diagnostic != CodexTUIStartupDiagnosticUnknown {
			w.diagnostic = diagnostic
		}
	}
	clear(w.line[:w.used])
	w.used, w.dropping = 0, false
}

func (w *codexTUIStartupStderr) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	clear(w.line[:w.used])
	w.used = 0
}

// The guard calls this after reaping the engine and finishing the stderr copy.
func (w *codexTUIStartupStderr) reportExit(process *os.ProcessState) {
	if process == nil {
		return
	}
	w.finishLine()
	status := process.Sys().(syscall.WaitStatus)
	frame := [4]byte{byte(CodexTUIStartupEngineExited), 0, 0, byte(w.diagnostic)}
	if status.Signaled() {
		frame[2] = byte(status.Signal())
	} else {
		frame[1] = byte(status.ExitStatus())
	}
	_, _ = unix.Write(w.statusFD, frame[:])
}

func codexTUIBackfillRunning(line []byte) bool {
	pathAndSuffix, found := bytes.CutPrefix(line, []byte("state db backfill is running at "))
	path, ended := bytes.CutSuffix(pathAndSuffix, []byte("; waiting up to 30s before retrying startup initialization"))
	return found && ended && len(path) != 0
}

func codexTUIStartupFailure(line []byte) CodexTUIStartupDiagnostic {
	message, found := bytes.CutPrefix(line, []byte("Error: "))
	if !found {
		return CodexTUIStartupDiagnosticUnknown
	}
	switch {
	case bytes.HasPrefix(message, []byte("failed to initialize sqlite state runtime under ")):
		if bytes.Contains(message, []byte("timed out waiting for state db backfill at ")) {
			return CodexTUIStartupDiagnosticBackfillTimeout
		}
		return CodexTUIStartupDiagnosticStateDB
	case bytes.HasPrefix(message, []byte("error parsing -c overrides: ")),
		bytes.HasPrefix(message, []byte("error loading default config after config error: ")),
		bytes.HasPrefix(message, []byte("error loading otel config: ")):
		return CodexTUIStartupDiagnosticConfig
	default:
		return CodexTUIStartupDiagnosticUnknown
	}
}
