package cmd

import (
	"runtime"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// A Claude callback's environment carries the platform: without it the Keychain
// driver never applies and a plaintext fallback goes unnoticed.
func TestClaudeProcessEnvCarriesThePlatform(t *testing.T) {
	env := claudeProcessEnv("/home/you", runnertest.DefaultProc())
	if env.GOOS != runtime.GOOS || env.Home != "/home/you" || env.Getenv == nil || env.LookupEnv == nil {
		t.Fatalf("claudeProcessEnv = GOOS %q, Home %q, Getenv set %v, LookupEnv set %v",
			env.GOOS, env.Home, env.Getenv != nil, env.LookupEnv != nil)
	}
}
