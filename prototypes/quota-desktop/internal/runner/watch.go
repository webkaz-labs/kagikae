package runner

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const WatchLineLimit = 1 << 20

const (
	quotaLiveFileStatusEnv        = "KAE_QUOTA_LIVE_FILE_STATUS"
	quotaLiveFileUsedEnv          = "KAE_QUOTA_LIVE_FILE_USED"
	quotaProjectionEnv            = "KAE_QUOTA_REFRESH_PROJECTION"
	quotaRefreshGapsEnv           = "KAE_QUOTA_REFRESH_GAPS"
	quotaSelectedCodexEnv         = "KAE_QUOTA_SELECTED_CODEX_FILE"
	quotaManagedCodexEnv          = "KAE_QUOTA_MANAGED_CODEX_FILE"
	quotaManagedServerEnv         = "KAE_QUOTA_MANAGED_CODEX_SERVER"
	claudeLoginObservationEnv     = "KAE_CLAUDE_LOGIN_OBSERVATION"
	claudeLoginReasonEnv          = "KAE_CLAUDE_LOGIN_OBSERVATION_REASON"
	quotaManagedLoginEnv          = "KAE_QUOTA_MANAGED_LOGIN"
	quotaSavedCredentialReasonEnv = "KAE_QUOTA_SAVED_CREDENTIAL_REASON"
	quotaClaudeStoreReasonEnv     = "KAE_QUOTA_CLAUDE_STORE_REASON"
	quotaClaudeRevisionReasonEnv  = "KAE_QUOTA_CLAUDE_REVISION_REASON"
	quotaForecastTrendEnv         = "KAE_QUOTA_FORECAST_TREND"
	quotaRoughForecastEnv         = "KAE_QUOTA_ROUGH_FORECAST"
	quotaPreviousPeriodsEnv       = "KAE_QUOTA_PREVIOUS_PERIODS"
	quotaPreviousProjectionEnv    = "KAE_QUOTA_PREVIOUS_PROJECTION"
)

const quotaOverviewHistoryEnv = "KAE_QUOTA_OVERVIEW_HISTORY"

type WatchResult struct {
	Warning, Failed        bool
	UsageErrorBeforeOutput bool
}

// WatchProcess owns only the child it starts. RequestStop sends its signal
// before returning; Wait confirms exit without requiring a UI callback.
type WatchProcess interface {
	Lines() <-chan []byte
	RequestStop()
	Wait() WatchResult
}

// RefreshableWatch can send a refresh request to the owned quota child.
// A true result means a write is queued or already in flight. It is not an
// acknowledgment from the child. A false result means the writer is unavailable.
type RefreshableWatch interface {
	WatchProcess
	RequestRefresh() bool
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
	return (*QuotaHandoff)(nil).startWatch(binary, false, "quota", "watch", "--json")
}

// StartOverviewWatch requests the saved projection over the owned normal watch.
func (h *QuotaHandoff) StartOverviewWatch(binary string) (WatchProcess, error) {
	return h.startWatch(binary, true, "quota", "watch", "--include-local-usage", "--json", "--refresh-stdin")
}

func (h *QuotaHandoff) StartCodexLiveFileOverviewWatch(binary string) (WatchProcess, error) {
	return h.startWatch(binary, true, "quota", "watch", "--include-local-usage", "--json", "--refresh-stdin", "--codex-live-file")
}

func (h *QuotaHandoff) StartCodexSharedFileOverviewWatch(binary, account string) (WatchProcess, error) {
	return h.startWatch(binary, true, "quota", "watch", "--include-local-usage", "--json", "--refresh-stdin", "--full-inventory", "--codex-shared-file="+account)
}

// StartLegacyOverviewWatch uses the normal CLI protocol before stdin refresh.
func (h *QuotaHandoff) StartLegacyOverviewWatch(binary string) (WatchProcess, error) {
	return h.startWatch(binary, false, "quota", "watch", "--include-local-usage", "--json")
}

// StartLocalOverviewWatch opts into the local-only stdin protocol.
func (h *QuotaHandoff) StartLocalOverviewWatch(binary string) (WatchProcess, error) {
	return h.startWatch(binary, true, "quota", "watch", "--local-only", "--json", "--refresh-stdin")
}

func (h *QuotaHandoff) startWatch(binary string, withRefresh bool, args ...string) (WatchProcess, error) {
	if !h.permitsExecutable(binary) {
		return nil, ErrRead
	}
	cmd := exec.CommandContext(context.Background(), binary, args...)
	env := slices.DeleteFunc(withoutQuotaHandoff(cmd.Environ()), func(value string) bool {
		name, _, _ := strings.Cut(value, "=")
		return strings.EqualFold(name, quotaLiveFileStatusEnv) || strings.EqualFold(name, quotaLiveFileUsedEnv) ||
			strings.EqualFold(name, quotaProjectionEnv) || strings.EqualFold(name, quotaRefreshGapsEnv) || strings.EqualFold(name, quotaSelectedCodexEnv) ||
			strings.EqualFold(name, quotaForecastTrendEnv) || strings.EqualFold(name, quotaRoughForecastEnv) ||
			strings.EqualFold(name, quotaOverviewHistoryEnv) || strings.EqualFold(name, quotaPreviousPeriodsEnv) ||
			strings.EqualFold(name, quotaPreviousProjectionEnv) ||
			strings.EqualFold(name, quotaSavedCredentialReasonEnv) || strings.EqualFold(name, quotaClaudeStoreReasonEnv) || strings.EqualFold(name, quotaClaudeRevisionReasonEnv) ||
			strings.EqualFold(name, claudeLoginObservationEnv) || strings.EqualFold(name, claudeLoginReasonEnv) ||
			strings.EqualFold(name, claudeStatuslineLineageEnv) || strings.EqualFold(name, claudeStatuslineHistoryEnv) || strings.EqualFold(name, claudePreviousVerifiedEnv) || strings.EqualFold(name, quotaManagedServerEnv) ||
			strings.EqualFold(name, quotaManagedLoginEnv) || strings.EqualFold(name, quotaManagedCodexEnv) || strings.EqualFold(name, quotaAppServerReceiptEnv) ||
			strings.EqualFold(name, reloginWarningStoreEnv)
	})
	cmd.Env = append(env, localUsageRecordedAtEnv, reloginWarningStoreEnv+"=1")
	if slices.Contains(args, "--local-only") || slices.Contains(args, "--include-local-usage") {
		cmd.Env = append(cmd.Env, separateSharedClaudeEnv, quotaPastWindowsEnv, quotaAppServerReceiptEnv+"=1",
			quotaOverviewHistoryEnv+"=1", quotaRoughForecastEnv+"=1", quotaPreviousPeriodsEnv+"=1", quotaPreviousProjectionEnv+"=1",
			claudeStatuslineLineageEnv+"=1", claudePreviousVerifiedEnv+"=1", claudeStatuslineHistoryEnv+"=1")
	}
	if slices.Contains(args, "--include-local-usage") {
		cmd.Env = append(cmd.Env, quotaForecastTrendEnv+"=1", quotaManagedLoginEnv+"=1")
	}
	shared := slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "--codex-shared-file=") })
	if !shared && !slices.Contains(args, "--local-only") {
		cmd.Env = append(cmd.Env, quotaSavedCredentialReasonEnv+"=1", quotaClaudeStoreReasonEnv+"=1", quotaClaudeRevisionReasonEnv+"=1")
	}
	if !shared && !slices.Contains(args, "--codex-live-file") && slices.Contains(args, "--include-local-usage") {
		cmd.Env = append(cmd.Env, claudeLoginObservationEnv+"=2", claudeLoginReasonEnv+"=1")
	}
	if shared || slices.Contains(args, "--codex-live-file") {
		cmd.Env = append(cmd.Env, quotaLiveFileStatusEnv+"=1", quotaLiveFileUsedEnv+"=1")
	} else if withRefresh && slices.Contains(args, "--include-local-usage") {
		cmd.Env = append(cmd.Env, quotaSelectedCodexEnv+"=1", quotaManagedCodexEnv+"=1", quotaManagedServerEnv+"=1", quotaLiveFileStatusEnv+"=1", quotaLiveFileUsedEnv+"=1")
	}
	if withRefresh {
		cmd.Env = append(cmd.Env, quotaProjectionEnv+"=1")
		if slices.Contains(args, "--include-local-usage") {
			cmd.Env = append(cmd.Env, quotaRefreshGapsEnv+"=1")
		}
	}
	cmd.WaitDelay = 100 * time.Millisecond
	p := &watchProcess{cmd: cmd, lines: make(chan []byte, 1), done: make(chan struct{}), stopping: make(chan struct{})}
	var warning diagnosticPresence
	output := &watchOutput{process: p}
	cmd.Stdout = output
	cmd.Stderr = &warning
	var stdin io.WriteCloser
	if withRefresh {
		var err error
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return nil, ErrRead
		}
	}
	exchange, err := h.start(cmd, false)
	if err != nil {
		return nil, ErrRead
	}
	var watch WatchProcess = p
	var refreshDone <-chan struct{}
	if withRefresh {
		refresh := &refreshableWatch{watchProcess: p, requests: make(chan struct{}, 1), finished: make(chan struct{})}
		watch, refreshDone = refresh, refresh.finished
		go func() {
			if err := refresh.writeRequests(stdin); err != nil {
				p.RequestStop()
			}
		}()
	}
	go func() {
		err := cmd.Wait()
		exchange.finish()
		if refreshDone != nil {
			p.once.Do(func() { close(p.stopping) })
			<-refreshDone
		}
		p.result = WatchResult{
			Warning: bool(warning), Failed: err != nil || output.failed || len(output.pending) > 0,
			UsageErrorBeforeOutput: !output.wrote && cmd.ProcessState.ExitCode() == 64,
		}
		close(p.lines)
		close(p.done)
	}()
	return watch, nil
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

type refreshableWatch struct {
	*watchProcess
	requests chan struct{}
	finished chan struct{}
	pending  atomic.Bool
}

func (p *refreshableWatch) RequestRefresh() bool {
	select {
	case <-p.stopping:
		return false
	case <-p.finished:
		return false
	default:
	}
	if !p.pending.Swap(true) {
		// The writer clears pending after consuming the token and writing.
		p.requests <- struct{}{}
	}
	return true
}

func (p *refreshableWatch) writeRequests(stdin io.WriteCloser) error {
	defer close(p.finished)
	defer stdin.Close()
	for {
		select {
		case <-p.stopping:
			return nil
		case <-p.requests:
			if _, err := stdin.Write([]byte{'\n'}); err != nil {
				return err
			}
			p.pending.Store(false)
		}
	}
}

// watchOutput bounds the pending NDJSON line, including a producer that never
// supplies a newline. exec's pipe cleanup remains governed by WaitDelay.
type watchOutput struct {
	process *watchProcess
	pending []byte
	failed  bool
	wrote   bool
}

func (w *watchOutput) Write(data []byte) (int, error) {
	total := len(data)
	w.wrote = w.wrote || total > 0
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
