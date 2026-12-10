//go:build darwin

package claude

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// TestMain lets this test binary act as the processes of a managed-store
// read: the leased-stdio guard, the detached worker and a fake Claude Code
// client installed under the name "claude".
func TestMain(m *testing.M) {
	if code, handled := runner.ExecLockGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	if filepath.Base(os.Args[0]) == "claude" {
		os.Exit(fakeClaudeClient(os.Args[1:]))
	}
	if os.Getenv(storeWorkerProcessEnv) == "1" {
		if os.Getenv(storeWorkerShortEnv) == "1" {
			storeRefreshSettle, storeRefreshPoll, storeQuotaReplyLimit, storeQuotaExitLimit = 100*time.Millisecond, 10*time.Millisecond, 5*time.Second, 200*time.Millisecond
		}
		exitOnTeardown(os.Getenv(storeWorkerTeardownEnv))
		os.Exit(ServeStoreQuotaWorker(os.Stdin, os.Stdout))
	}
	if root := os.Getenv(storeCallerProcessEnv); root != "" {
		os.Exit(storeCallerProcess(root))
	}
	os.Exit(m.Run())
}
