//go:build !darwin

package runner

// CaptureClaudeRefreshSelf is available only where the renewal lock format
// was observed.
// Running is false where the renewal lock format was not observed.
func (ClaudeRefreshSelf) Running() bool { return false }

func (ClaudeRefreshSelf) Exited() bool { return false }

func CaptureClaudeRefreshSelf(int) (ClaudeRefreshSelf, bool) {
	return ClaudeRefreshSelf{}, false
}

func ClaudeRefreshGroupMayBeRunning(int) bool { return false }

func ClassifyClaudeRefreshLock(string, ClaudeRefreshSelf) (ClaudeRefreshLockOwner, string) {
	return ClaudeRefreshLockUnknown, "unsupported platform"
}
