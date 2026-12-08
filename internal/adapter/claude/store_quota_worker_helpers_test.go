package claude

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func shortStoreRefreshWait(t *testing.T) {
	t.Helper()
	settle, poll, limit, exit := storeRefreshSettle, storeRefreshPoll, storeQuotaReplyLimit, storeQuotaExitLimit
	storeRefreshSettle, storeRefreshPoll, storeQuotaReplyLimit, storeQuotaExitLimit = 100*time.Millisecond, 10*time.Millisecond, 5*time.Second, 200*time.Millisecond
	t.Cleanup(func() {
		storeRefreshSettle, storeRefreshPoll, storeQuotaReplyLimit, storeQuotaExitLimit = settle, poll, limit, exit
	})
}

// inProcessStoreWorker runs the worker body in the test process and gives
// its SDK child to runClient instead of a real process group.
func inProcessStoreWorker(t *testing.T, runClient func(context.Context, string, string, []string, []string, func(io.WriteCloser, io.Reader) error) error) {
	t.Helper()
	worker, group := runStoreQuotaWorker, runner.RunOwnedStdioGroup
	t.Cleanup(func() { runStoreQuotaWorker, runner.RunOwnedStdioGroup = worker, group })
	runner.RunOwnedStdioGroup = runClient
	runStoreQuotaWorker = func(_ context.Context, _ string, _, _ []string, leases []*lock.Lock, request []byte) ([]byte, error) {
		if len(leases) == 0 {
			t.Fatal("the worker received no lease")
		}
		var out bytes.Buffer
		inherited := func(string, string) bool { return true }
		if code := serveStoreQuotaWorker(bytes.NewReader(request), &out, inherited); code != 0 {
			t.Fatalf("worker exit %d", code)
		}
		return out.Bytes(), nil
	}
}
