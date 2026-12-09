package adapter

import "context"

type browserLoginWaitFinishedKey struct{}

// WithBrowserLoginWaitFinished observes the end of the official login wait
// before identity and credential verification.
func WithBrowserLoginWaitFinished(ctx context.Context, finished func()) context.Context {
	return context.WithValue(ctx, browserLoginWaitFinishedKey{}, finished)
}

// NotifyBrowserLoginWaitFinished reports a phase transition without claiming
// that login succeeded or that a credential was saved.
func NotifyBrowserLoginWaitFinished(ctx context.Context) {
	if finished, ok := ctx.Value(browserLoginWaitFinishedKey{}).(func()); ok {
		finished()
	}
}
