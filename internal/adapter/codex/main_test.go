package codex

import (
	"os"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// The test binary is also the guard of a server that runs to completion.
func TestMain(m *testing.M) {
	if code, handled := runner.ExecLockGuard(os.Args[1:]); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}
