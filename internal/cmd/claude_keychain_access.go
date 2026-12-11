package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// checkLoginKeychain is the one Keychain question a Claude launch and the
// statusline ask (docs/CLI.md § kae run Semantics). Tests replace it.
var checkLoginKeychain = keychain.CheckInteraction

const (
	claudeKeychainCheckTimeout = 2 * time.Second
	claudeKeychainCacheTTL     = time.Minute
	claudeKeychainCacheFile    = "claude-keychain-access.json"
)

// claudeKeychainAnswer is the answer of one Keychain check.
type claudeKeychainAnswer string

const (
	claudeKeychainUsable   claudeKeychainAnswer = "usable"
	claudeKeychainUnusable claudeKeychainAnswer = "unusable"
	claudeKeychainUnknown  claudeKeychainAnswer = "unknown"
)

// known reports an answer this version writes; anything else is rechecked.
func (a claudeKeychainAnswer) known() bool {
	return a == claudeKeychainUsable || a == claudeKeychainUnusable || a == claudeKeychainUnknown
}

// claudeKeychainAccess is the last answer for one macOS security session.
type claudeKeychainAccess struct {
	Session   string               `json:"session"`
	CheckedAt time.Time            `json:"checked_at"`
	State     claudeKeychainAnswer `json:"state"`
}

// probeClaudeKeychain asks checkLoginKeychain once, bounded.
func probeClaudeKeychain(ctx context.Context) (claudeKeychainAnswer, error) {
	bounded, cancel := context.WithTimeout(ctx, claudeKeychainCheckTimeout)
	defer cancel()
	switch err := checkLoginKeychain(bounded); {
	case err == nil:
		return claudeKeychainUsable, nil
	case errors.Is(err, keychain.ErrInteractionNotAllowed):
		return claudeKeychainUnusable, err
	default:
		return claudeKeychainUnknown, err
	}
}

// requireClaudeKeychainAccess refuses a Claude launch from a session that
// cannot use the login Keychain, where Claude would run on a plaintext fallback.
// A check that fails otherwise is reported and the launch proceeds.
func (app *App) requireClaudeKeychainAccess(ctx context.Context) error {
	if !claude.UsesKeychain(app.Env) {
		return nil
	}
	state, err := probeClaudeKeychain(ctx)
	storeClaudeKeychainAccess(app.Paths, app.Env, state, app.Now())
	switch state {
	case claudeKeychainUnusable:
		return errf(constants.ExitUnsafeRefused,
			"this terminal cannot use the login Keychain (a session started from ssh or mosh, for example),"+
				" so Claude would run on a plaintext fallback instead of the selected account;"+
				" start Claude from a terminal in the macOS login session").withReason(constants.RunReasonKeychainUnavailable)
	case claudeKeychainUnknown:
		warnf("kae could not check the login Keychain (%s); starting Claude anyway", l10n.Render(err))
	}
	return nil
}

func claudeKeychainCachePath(p paths.Paths) string {
	return filepath.Join(p.StateDir, claudeKeychainCacheFile)
}

// storeClaudeKeychainAccess keeps the answer for the statusline. A failure
// to save is silent: it only costs the statusline one more check.
func storeClaudeKeychainAccess(p paths.Paths, env adapter.Env, state claudeKeychainAnswer, now time.Time) {
	data, err := json.Marshal(claudeKeychainAccess{Session: env.Getenv("SECURITYSESSIONID"), CheckedAt: now.UTC(), State: state})
	if err != nil || os.MkdirAll(p.StateDir, 0o700) != nil {
		return
	}
	_ = patch.WriteFileAtomic(claudeKeychainCachePath(p), data, 0o600)
}

// claudeKeychainState answers from the cache when it is this session's and
// younger than claudeKeychainCacheTTL, else checks once and saves the answer.
func claudeKeychainState(ctx context.Context, p paths.Paths, env adapter.Env, now time.Time) claudeKeychainAnswer {
	if data, err := os.ReadFile(claudeKeychainCachePath(p)); err == nil {
		var cached claudeKeychainAccess
		if json.Unmarshal(data, &cached) == nil && cached.State.known() && cached.Session == env.Getenv("SECURITYSESSIONID") &&
			!now.Before(cached.CheckedAt) && now.Sub(cached.CheckedAt) < claudeKeychainCacheTTL {
			return cached.State
		}
	}
	state, _ := probeClaudeKeychain(ctx)
	storeClaudeKeychainAccess(p, env, state, now)
	return state
}

// withStatuslineWarning appends warning to the statusline summary.
func withStatuslineWarning(summary, warning string) string {
	switch {
	case warning == "":
		return summary
	case summary == "":
		return warning
	default:
		return summary + usagelimit.Separator + warning
	}
}

// claudeStatuslineWarning is the short warning a Claude statusline appends on
// macOS under the Keychain driver: a plaintext fallback for this launch, or a
// session without Keychain access. "" when neither applies.
func claudeStatuslineWarning(ctx context.Context, p paths.Paths, env adapter.Env, now time.Time) string {
	if !claude.UsesKeychain(env) {
		return ""
	}
	if claudeStatuslinePlaintextFallback(p, env, "") {
		return l10n.Sprintf("plaintext Claude login found; run kae doctor")
	}
	if claudeKeychainState(ctx, p, env, now) == claudeKeychainUnusable {
		return l10n.Sprintf("no Keychain access in this session; run kae doctor")
	}
	return ""
}
