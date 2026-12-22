package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

var (
	ErrRead   = errors.New("CLI information could not be read")
	ErrSwitch = errors.New("CLI operation outcome could not be confirmed")
)

// QuotaPeriodOutputLimit bounds the public current/previous report for two windows.
const QuotaPeriodOutputLimit = 4 << 20

var quotaHistoryAccount = regexp.MustCompile(`^(claude|codex)/[a-zA-Z0-9._-]{1,64}$`)

const separateSharedClaudeEnv = "KAE_CLAUDE_SHARED_QUOTA=1"

const (
	claudeStatuslineLineageEnv = "KAE_CLAUDE_STATUSLINE_LINEAGE"
	claudeStatuslineHistoryEnv = "KAE_CLAUDE_STATUSLINE_HISTORY"
	claudePreviousVerifiedEnv  = "KAE_CLAUDE_PREVIOUS_VERIFIED"
)

const localUsageRecordedAtEnv = "KAE_LOCAL_USAGE_RECORDED_AT=1"

const (
	quotaPastWindowsEnv      = "KAE_QUOTA_PAST_WINDOWS=1"
	quotaAppServerReceiptEnv = "KAE_QUOTA_APP_SERVER_RECEIPT"
	quotaFreshnessEnv        = "KAE_QUOTA_FRESHNESS"
)

const reviewedChromeProfileEnv = "KAE_RELOGIN_REVIEWED_CHROME_PROFILE="

const sessionsParentThreadIDEnv = "KAE_SESSIONS_PARENT_THREAD_ID=1"

const (
	pendingBrowserAccountsEnv = "KAE_RELOGIN_PENDING_BROWSER_ACCOUNTS=1"
	ordinaryClaudeReloginEnv  = "KAE_CLAUDE_ORDINARY_RELOGIN_STATUS=3"
	ordinaryClaudeDeadlineEnv = "KAE_CLAUDE_ORDINARY_STORE_DEADLINE"
)

// Run accepts the account reader's fixed argv without a shell.
type Run func(context.Context, string, ...string) ([]byte, error)

// interruptGrace is how long an interrupted read may take to end before it is
// killed; tests lengthen it so a loaded machine does not decide the outcome.
var interruptGrace = 3 * time.Second

// ReadRun is the read-only subprocess seam; diagnostics are reduced to presence.
type (
	ReadRun     func(context.Context, ReadRequest) (ReadResult, error)
	ReadRequest struct {
		Binary, Dir             string
		Args                    []string
		CaptureQuotaHandoff     bool
		BrowserRelogin          bool
		ReviewedChromeProfile   string
		IncludeOrdinaryDeadline bool
		// InterruptOnCancel interrupts the CLI when ctx ends, and kills it only
		// after a grace, so it can end the programs it started (Unix only).
		InterruptOnCancel bool
		// Interrupt, when it closes, interrupts a switch's CLI (SwitchCommand,
		// Unix only). Unlike an ended context it never kills the CLI, so the CLI
		// decides whether the interrupt can still stop its operation.
		Interrupt        <-chan struct{}
		OnOperationStage func(OperationStage)
	}
)

type ReadResult struct {
	Stdout   []byte
	Warning  bool
	ExitCode int
	// Settled is non-nil only when the child outlived the call (see
	// StdinCommandRenewal). It closes once the child has exited and its private
	// files are gone; the caller removes any directory the child still uses then.
	Settled             <-chan struct{}
	confirmQuotaHandoff func()
}

// ConfirmQuotaHandoff is called only after validating a successful Apply.
func (r ReadResult) ConfirmQuotaHandoff() {
	if r.confirmQuotaHandoff != nil {
		r.confirmQuotaHandoff()
	}
}

type boundedOutput struct {
	buffer   bytes.Buffer
	exceeded bool
	limit    int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	limit := b.limit
	if limit == 0 {
		limit = 1 << 20
	}
	if len(p) > limit-b.buffer.Len() {
		p = p[:limit-b.buffer.Len()]
		b.exceeded = true
	}
	_, _ = b.buffer.Write(p)
	return n, nil
}

type diagnosticPresence bool

func (p *diagnosticPresence) Write(b []byte) (int, error) {
	if len(b) > 0 {
		*p = true
	}
	return len(b), nil
}

func ReadCommand(ctx context.Context, request ReadRequest) (ReadResult, error) {
	return (*QuotaHandoff)(nil).ReadCommand(ctx, request)
}

func (h *QuotaHandoff) ReadCommand(ctx context.Context, request ReadRequest) (ReadResult, error) {
	return h.readCommand(ctx, request, true)
}

func (h *QuotaHandoff) ReadWithoutQuotaHandoff(ctx context.Context, request ReadRequest) (ReadResult, error) {
	return h.readCommand(ctx, request, false)
}

func (h *QuotaHandoff) readCommand(ctx context.Context, request ReadRequest, useHandoff bool) (ReadResult, error) {
	if (request.Dir != "" && (!filepath.IsAbs(request.Dir) || filepath.Clean(request.Dir) != request.Dir)) ||
		!h.permitsExecutable(request.Binary) {
		return ReadResult{ExitCode: -1}, ErrRead
	}
	cmd := exec.CommandContext(ctx, request.Binary, request.Args...)
	cmd.Dir = request.Dir
	cmd.Env = slices.DeleteFunc(withoutQuotaHandoff(cmd.Environ()), func(value string) bool {
		name, _, _ := strings.Cut(value, "=")
		return strings.EqualFold(name, claudeLoginObservationEnv) || strings.EqualFold(name, claudeStatuslineLineageEnv) ||
			strings.EqualFold(name, claudePreviousVerifiedEnv) || strings.EqualFold(name, ordinaryClaudeDeadlineEnv) ||
			strings.EqualFold(name, claudeStatuslineHistoryEnv) || strings.EqualFold(name, quotaFreshnessEnv)
	})
	cachedAccountRead := slices.Equal(request.Args, []string{"ls", "account", "--cached-only", "--json"})
	if cachedAccountRead || slices.Equal(request.Args, []string{"ls", "account", "--json"}) {
		cmd.Env = append(cmd.Env, claudeLoginObservationEnv+"=2")
	}
	if len(request.Args) >= 2 && request.Args[0] == "ls" && request.Args[1] == "account" {
		cmd.Env = append(cmd.Env, localUsageRecordedAtEnv, separateSharedClaudeEnv, quotaPastWindowsEnv, quotaAppServerReceiptEnv+"=1", quotaFreshnessEnv+"=1",
			quotaOverviewHistoryEnv+"=1", claudeStatuslineLineageEnv+"=1", claudePreviousVerifiedEnv+"=1", claudeStatuslineHistoryEnv+"=1")
	}
	if slices.Equal(request.Args, []string{"sessions", "codex", "--json"}) {
		cmd.Env = append(cmd.Env, sessionsParentThreadIDEnv)
	}
	switch {
	case slices.Equal(request.Args, []string{"relogin", "--automatic", "status", "--json"}):
		cmd.Env = append(cmd.Env, pendingBrowserAccountsEnv)
	case slices.Equal(request.Args, []string{"relogin", "--automatic", "status", "claude", "--json"}):
		cmd.Env = append(cmd.Env, pendingBrowserAccountsEnv, ordinaryClaudeReloginEnv)
		if request.IncludeOrdinaryDeadline {
			cmd.Env = append(cmd.Env, ordinaryClaudeDeadlineEnv+"=2")
		} else {
			cmd.Env = append(cmd.Env, ordinaryClaudeDeadlineEnv+"=eligibility")
		}
	}
	// Bound pipe cleanup if a child leaves inherited output descriptors open.
	cmd.WaitDelay = 100 * time.Millisecond
	if request.InterruptOnCancel && runtime.GOOS != "windows" {
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = interruptGrace
	}
	var out boundedOutput
	args := request.Args
	if len(args) == 5 && slices.Equal(args[:3], []string{"quota", "history", "--account"}) && args[4] == "--json" &&
		quotaHistoryAccount.MatchString(args[3]) && !strings.HasSuffix(args[3], "/.") && !strings.HasSuffix(args[3], "/..") {
		out.limit = QuotaPeriodOutputLimit
	}
	var warning diagnosticPresence
	cmd.Stdout = &out
	cmd.Stderr = &warning
	if !useHandoff || !cachedAccountRead {
		h = nil
	}
	exchange, err := h.start(cmd, false)
	if err == nil {
		err = cmd.Wait()
	}
	exchange.finish()
	code := 0
	if err != nil {
		code = -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
	}
	result := ReadResult{Warning: bool(warning), ExitCode: code}
	if err != nil || out.exceeded {
		return result, ErrRead
	}
	result.Stdout = out.buffer.Bytes()
	return result, nil
}

func Command(ctx context.Context, binary string, args ...string) ([]byte, error) {
	result, err := ReadCommand(ctx, ReadRequest{Binary: binary, Args: args})
	return result.Stdout, err
}

// SwitchRun preserves the CLI's error envelope. Its caller owns operation lifetime.
type SwitchRun func(context.Context, ReadRequest) (ReadResult, error)

// SwitchCommand has no read deadline. Applying callers pass an application-owned,
// uncancelled context; closing a view must never kill an in-progress transaction.
func SwitchCommand(ctx context.Context, request ReadRequest) (ReadResult, error) {
	return (*QuotaHandoff)(nil).SwitchCommand(ctx, request)
}

func (h *QuotaHandoff) SwitchCommand(ctx context.Context, request ReadRequest) (ReadResult, error) {
	if !filepath.IsAbs(request.Binary) || filepath.Clean(request.Binary) != request.Binary ||
		!filepath.IsAbs(request.Dir) || filepath.Clean(request.Dir) != request.Dir || !h.permitsExecutable(request.Binary) {
		return ReadResult{ExitCode: -1}, ErrSwitch
	}
	cmd := exec.CommandContext(ctx, request.Binary, request.Args...)
	cmd.Dir = request.Dir
	cmd.Env = withoutQuotaHandoff(cmd.Environ())
	cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
		return strings.HasPrefix(entry, reviewedChromeProfileEnv) || strings.HasPrefix(entry, operationProgressEnv)
	})
	if request.BrowserRelogin && request.ReviewedChromeProfile != "" {
		cmd.Env = append(cmd.Env, reviewedChromeProfileEnv+request.ReviewedChromeProfile)
	}
	cmd.WaitDelay = 100 * time.Millisecond
	if request.BrowserRelogin {
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 15 * time.Second
	}
	var out boundedOutput
	var warning diagnosticPresence
	cmd.Stdout, cmd.Stderr = &out, &warning
	if !request.CaptureQuotaHandoff {
		h = nil
	}
	finishStages := attachOperationStages(cmd, request.OnOperationStage)
	exchange, err := h.start(cmd, true)
	if err == nil {
		stopInterrupt := forwardInterrupt(cmd.Process, request.Interrupt)
		err = cmd.Wait()
		stopInterrupt()
	}
	finishStages()
	receipt := exchange.finish()
	result := ReadResult{Stdout: out.buffer.Bytes(), Warning: bool(warning), ExitCode: 0}
	if err != nil {
		result.ExitCode = -1
		if cmd.ProcessState != nil {
			result.ExitCode = cmd.ProcessState.ExitCode()
		}
	}
	var exit *exec.ExitError
	reloginCompleted := request.BrowserRelogin && ctx.Err() != nil && errors.Is(err, ctx.Err()) &&
		cmd.ProcessState != nil && cmd.ProcessState.Success()
	if out.exceeded || (err != nil && !errors.As(err, &exit) && !reloginCompleted) || (ctx.Err() != nil && !request.BrowserRelogin) {
		result.Stdout = nil
		return result, ErrSwitch
	}
	if h != nil && result.ExitCode == 0 {
		result.confirmQuotaHandoff = func() { h.replace(receipt) }
	}
	return result, nil
}

// forwardInterrupt sends process os.Interrupt when interrupt closes, until the
// returned stop runs after Wait. A signal that races the exit finds the process
// already reaped and is dropped.
func forwardInterrupt(process *os.Process, interrupt <-chan struct{}) func() {
	if interrupt == nil || runtime.GOOS == "windows" {
		return func() {}
	}
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-interrupt:
			_ = process.Signal(os.Interrupt)
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}
