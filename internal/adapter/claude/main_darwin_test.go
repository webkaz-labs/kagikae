package claude

import (
	"os"
	"path/filepath"
	"time"
)

// testProcess runs this test binary as the detached worker, the outlived
// caller or a fake Claude Code client installed under the name "claude".
func testProcess() (int, bool) {
	if filepath.Base(os.Args[0]) == "claude" {
		return fakeClaudeClient(os.Args[1:]), true
	}
	if os.Getenv(storeWorkerProcessEnv) == "1" {
		if os.Getenv(storeWorkerShortEnv) == "1" {
			storeRefreshSettle, storeRefreshPoll, storeQuotaReplyLimit, storeQuotaExitLimit = 100*time.Millisecond, 10*time.Millisecond, 5*time.Second, 200*time.Millisecond
		}
		exitOnTeardown(os.Getenv(storeWorkerTeardownEnv))
		return ServeStoreQuotaWorker(os.Stdin, os.Stdout), true
	}
	if root := os.Getenv(storeCallerProcessEnv); root != "" {
		return storeCallerProcess(root), true
	}
	return 0, false
}
