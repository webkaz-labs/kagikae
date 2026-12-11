package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	claudeKeychainCheckTimeout = time.Second
	claudeKeychainCacheTTL     = time.Minute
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
func (app *App) requireClaudeKeychainAccess(ctx context.Context, tool string) error {
	_, err := app.checkClaudeKeychainAccess(ctx, tool)
	return err
}

// checkClaudeKeychainAccess is requireClaudeKeychainAccess with the answer of
// the check it ran; "" when it ran none.
func (app *App) checkClaudeKeychainAccess(ctx context.Context, tool string) (claudeKeychainAnswer, error) {
	if tool != constants.ToolClaude || !claude.UsesKeychain(app.Env) {
		return "", nil
	}
	if cached, ok := cachedClaudeKeychainAccess(app.Paths, app.Env, app.Now()); ok && cached == claudeKeychainUnknown {
		// A check that just failed would most likely fail again, at the cost of
		// its whole timeout.
		warnf("kae could not check the login Keychain in the last minute; starting Claude anyway")
		return "", nil
	}
	state, err := probeAndStoreClaudeKeychain(ctx, app.Paths, app.Env, app.Now())
	switch state {
	case claudeKeychainUnusable:
		return state, errf(constants.ExitUnsafeRefused,
			"this terminal cannot use the login Keychain (a session started from ssh or mosh, for example),"+
				" so Claude would run on a plaintext fallback instead of the selected account;"+
				" start Claude again from a terminal in the macOS login session (inside a terminal server started from the desktop, for example);"+
				" from then on, start it through a kae mise shared-login alias, which checks the Keychain before every launch").withReason(constants.RunReasonKeychainUnavailable)
	case claudeKeychainUnknown:
		home := app.Env.Home + string(os.PathSeparator)
		warnf("kae could not check the login Keychain (%s); starting Claude anyway",
			strings.ReplaceAll(l10n.Render(err), home, "~"+string(os.PathSeparator)))
	}
	return state, nil
}

// claudeKeychainCachePath names one file per macOS security session, so
// parallel sessions never overwrite each other's answer.
func claudeKeychainCachePath(p paths.Paths, session string) string {
	sum := sha256.Sum256([]byte(session))
	return filepath.Join(p.StateDir, "claude-keychain-access-"+hex.EncodeToString(sum[:8])+".json")
}

// storeClaudeKeychainAccess keeps the answer for the statusline. A failure
// to save is silent: it only costs the statusline one more check.
func storeClaudeKeychainAccess(p paths.Paths, env adapter.Env, state claudeKeychainAnswer, now time.Time) {
	session := env.Getenv("SECURITYSESSIONID")
	data, err := json.Marshal(claudeKeychainAccess{Session: session, CheckedAt: now.UTC(), State: state})
	if err != nil || os.MkdirAll(p.StateDir, 0o700) != nil {
		return
	}
	_ = patch.WriteFileAtomic(claudeKeychainCachePath(p, session), data, 0o600)
	pruneClaudeKeychainAccess(p, now)
}

// pruneClaudeKeychainAccess removes the answers of other sessions that are past
// claudeKeychainCacheTTL or unreadable, so ended sessions leave no file behind.
func pruneClaudeKeychainAccess(p paths.Paths, now time.Time) {
	stale, _ := filepath.Glob(filepath.Join(p.StateDir, "claude-keychain-access-*.json"))
	for _, path := range stale {
		data, err := os.ReadFile(path)
		var cached claudeKeychainAccess
		if err == nil && json.Unmarshal(data, &cached) == nil && cached.State.known() &&
			!now.Before(cached.CheckedAt) && now.Sub(cached.CheckedAt) < claudeKeychainCacheTTL {
			continue
		}
		_ = os.Remove(path)
	}
}

// claudeKeychainState answers from the cache when it is this session's and
// younger than claudeKeychainCacheTTL, else checks once and saves the answer.
func claudeKeychainState(ctx context.Context, p paths.Paths, env adapter.Env, now time.Time) claudeKeychainAnswer {
	if cached, ok := cachedClaudeKeychainAccess(p, env, now); ok {
		return cached
	}
	state, _ := probeAndStoreClaudeKeychain(ctx, p, env, now)
	return state
}

// probeAndStoreClaudeKeychain checks once, without the cache, and saves the
// answer for the statusline.
func probeAndStoreClaudeKeychain(ctx context.Context, p paths.Paths, env adapter.Env, now time.Time) (claudeKeychainAnswer, error) {
	state, err := probeClaudeKeychain(ctx)
	storeClaudeKeychainAccess(p, env, state, now)
	return state, err
}

// cachedClaudeKeychainAccess is this session's saved answer while it is younger
// than claudeKeychainCacheTTL; an unknown value or another session's is ignored.
func cachedClaudeKeychainAccess(p paths.Paths, env adapter.Env, now time.Time) (claudeKeychainAnswer, bool) {
	session := env.Getenv("SECURITYSESSIONID")
	data, err := os.ReadFile(claudeKeychainCachePath(p, session))
	if err != nil {
		return "", false
	}
	var cached claudeKeychainAccess
	if json.Unmarshal(data, &cached) != nil || !cached.State.known() || cached.Session != session ||
		now.Before(cached.CheckedAt) || now.Sub(cached.CheckedAt) >= claudeKeychainCacheTTL {
		return "", false
	}
	return cached.State, true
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
	// The configuration can only move the credential to the file driver, so it
	// is read only when the environment alone selects the Keychain.
	if !claude.UsesKeychain(env) {
		return ""
	}
	if env = claudeStatuslineConfigEnv(p, env, ""); !claude.UsesKeychain(env) {
		return ""
	}
	if claudeKeychainOnlyFallback(p, env) {
		return l10n.Sprintf("plaintext Claude login found; run kae doctor")
	}
	if claudeKeychainState(ctx, p, env, now) == claudeKeychainUnusable {
		return l10n.Sprintf("no Keychain access in this session; run kae doctor")
	}
	return ""
}

// claudeKeychainItemPresent reports that the Keychain item Claude reads for env
// exists, from its attributes alone: never its secret.
func claudeKeychainItemPresent(ctx context.Context, env adapter.Env) bool {
	specs, err := claude.Claude{}.Artifacts(ctx, env)
	if err != nil || len(specs) == 0 || specs[0].Kind != constants.KindKeychain {
		return false
	}
	found, err := dirItemExists(ctx, specs[0])
	return err == nil && found
}
