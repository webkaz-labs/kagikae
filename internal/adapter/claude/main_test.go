package claude

import (
	"os"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// TestMain lets this test binary act as the leased-stdio guard on every
// platform: runClaudeToCompletion re-executes the binary as the guard, and a
// binary that ran its tests instead would re-run the suite in every child.
// On darwin it also acts as the other processes of a managed-store read
// (testProcess).
func TestMain(m *testing.M) {
	if code, handled := runner.ExecLockGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	if dir := os.Getenv(browserLoginCallerEnv); dir != "" {
		os.Exit(browserLoginCaller(dir))
	}
	if code, handled := testProcess(); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}
