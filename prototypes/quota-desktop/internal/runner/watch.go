package runner

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"sync"
	"time"
)

const WatchLineLimit = 1 << 20

type WatchResult struct{ Warning, Failed bool }

// WatchProcess owns only the child it starts. RequestStop sends its signal
// before returning; Wait confirms exit without requiring a UI callback.
type WatchProcess interface {
	Lines() <-chan []byte
	RequestStop()
	Wait() WatchResult
}
type (
	WatchStart   func(string) (WatchProcess, error)
	watchProcess struct {
		cmd      *exec.Cmd
		lines    chan []byte
		done     chan struct{}
		stopping chan struct{}
		once     sync.Once
		result   WatchResult
	}
)

func StartWatch(binary string) (WatchProcess, error) {
	return startWatch(binary, "quota", "watch", "--json")
}

// StartOverviewWatch opts into the listing-owned local/cache baseline.
func StartOverviewWatch(binary string) (WatchProcess, error) {
	return startWatch(binary, "quota", "watch", "--include-local-usage", "--json")
}

func StartLocalOverviewWatch(binary string) (WatchProcess, error) {
	return startWatch(binary, "quota", "watch", "--local-only", "--json")
}

func startWatch(binary string, args ...string) (WatchProcess, error) {
	cmd := exec.CommandContext(context.Background(), binary, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	p := &watchProcess{cmd: cmd, lines: make(chan []byte, 1), done: make(chan struct{}), stopping: make(chan struct{})}
	var warning diagnosticPresence
	output := &watchOutput{process: p}
	cmd.Stdout = output
	cmd.Stderr = &warning
	if err := cmd.Start(); err != nil {
		return nil, ErrRead
	}
	go func() {
		err := cmd.Wait()
		p.result = WatchResult{Warning: bool(warning), Failed: err != nil || output.failed || len(output.pending) > 0}
		close(p.lines)
		close(p.done)
	}()
	return p, nil
}
func (p *watchProcess) Lines() <-chan []byte { return p.lines }
func (p *watchProcess) RequestStop() {
	p.once.Do(func() {
		close(p.stopping)
		// The signal targets this exec.Cmd's own process, never a discovered PID.
		if err := p.cmd.Process.Signal(os.Interrupt); err != nil && err != os.ErrProcessDone {
			_ = p.cmd.Process.Kill()
		}
		go func() {
			timer := time.NewTimer(3 * time.Second)
			defer timer.Stop()
			select {
			case <-p.done:
			case <-timer.C:
				_ = p.cmd.Process.Kill()
			}
		}()
	})
}
func (p *watchProcess) Wait() WatchResult { <-p.done; return p.result }

// watchOutput bounds the pending NDJSON line, including a producer that never
// supplies a newline. exec's pipe cleanup remains governed by WaitDelay.
type watchOutput struct {
	process *watchProcess
	pending []byte
	failed  bool
}

func (w *watchOutput) Write(data []byte) (int, error) {
	total := len(data)
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		size := len(data)
		if end >= 0 {
			size = end
		}
		if size > WatchLineLimit-len(w.pending) {
			w.failed = true
			w.process.RequestStop()
			return total, ErrRead
		}
		w.pending = append(w.pending, data[:size]...)
		if end < 0 {
			return total, nil
		}
		select {
		case w.process.lines <- w.pending:
		case <-w.process.stopping:
			return total, ErrRead
		}
		w.pending = nil
		data = data[end+1:]
	}
	return total, nil
}
