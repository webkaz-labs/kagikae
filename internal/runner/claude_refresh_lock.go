package runner

// ClassifyClaudeRefreshLock reports who holds Claude Code's OAuth renewal lock
// in a credential store directory. The lock directory name, its ".owner"
// sibling and the record's fields were observed on stock Claude Code 2.1.339;
// they are not a public contract. Anything that does not match that
// observation is unknown, never another holder or the caller's own child.

type ClaudeRefreshLockOwner int

const (
	// ClaudeRefreshLockUnknown includes an absent lock: absence does not prove
	// that a renewal finished or that one will not start.
	ClaudeRefreshLockUnknown ClaudeRefreshLockOwner = iota
	ClaudeRefreshLockSelf
	ClaudeRefreshLockOther
)

// ClaudeRefreshSelf is the SDK child's verified identity and its own process group.
type ClaudeRefreshSelf struct {
	PID   int
	Birth codexProcessBirth
	Group int
}
