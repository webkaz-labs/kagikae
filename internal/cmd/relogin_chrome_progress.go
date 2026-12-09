package cmd

import "context"

// Chrome approval stages on the shared operation progress reporter.
const (
	chromeApprovalPending  operationStage = 0x03
	chromeApprovalFinished operationStage = 0x04
)

// chromeApprovalWait spans one official login attempt. The successful visible
// Chrome open reports pending. Finish clears it at the end of the provider
// wait, with a fallback when the verifier exits without reporting that phase.
type chromeApprovalWait struct {
	ctx     context.Context
	pending bool
}

// opened wraps a handoff: it reports pending and then runs the existing
// human-readable handoff, if any.
func (w *chromeApprovalWait) opened(handoff func()) func() {
	return func() {
		if !w.pending {
			w.pending = true
			reportOperationStage(w.ctx, chromeApprovalPending)
		}
		if handoff != nil {
			handoff()
		}
	}
}

func (w *chromeApprovalWait) finish() {
	if w.pending {
		w.pending = false
		reportOperationStage(w.ctx, chromeApprovalFinished)
	}
}

type browserHandoffTextKey struct{}

// browserHandoffContext keeps the human handoff off JSON-mode stderr.
func browserHandoffContext(ctx context.Context, format string) context.Context {
	if format == formatJSON && browserHandoffText(ctx) {
		return context.WithValue(ctx, browserHandoffTextKey{}, true)
	}
	return ctx
}

func browserHandoffText(ctx context.Context) bool {
	off, _ := ctx.Value(browserHandoffTextKey{}).(bool)
	return !off
}
