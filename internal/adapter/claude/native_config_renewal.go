package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type nativeRenewalTokens struct {
	Access    string   `json:"accessToken"`
	Refresh   string   `json:"refreshToken"`
	Expires   int64    `json:"expiresAt"`
	LoginEnds int64    `json:"refreshTokenExpiresAt"`
	Scopes    []string `json:"scopes"`
}

// NativeRenewalGrant represents a single observed generation of a native item.
// The token pair stays inside the adapter.
type NativeRenewalGrant struct {
	tokens nativeRenewalTokens
}

func ReadNativeRenewalGrant(raw []byte) (NativeRenewalGrant, bool) {
	var doc struct {
		OAuth nativeRenewalTokens `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return NativeRenewalGrant{}, false
	}
	t := doc.OAuth
	if !nativeRenewalToken(t.Access) || !nativeRenewalToken(t.Refresh) || t.Expires <= 0 || t.LoginEnds < 0 ||
		len(t.Scopes) > 32 || !slices.Contains(t.Scopes, "user:profile") {
		return NativeRenewalGrant{}, false
	}
	seen := make(map[string]bool, len(t.Scopes))
	for _, scope := range t.Scopes {
		if !strings.HasPrefix(scope, "user:") || len(scope) <= len("user:") || len(scope) > 80 ||
			strings.ContainsFunc(scope, func(r rune) bool {
				return (r < 'a' || r > 'z') && (r < '0' || r > '9') && !strings.ContainsRune(":_-", r)
			}) || seen[scope] {
			return NativeRenewalGrant{}, false
		}
		seen[scope] = true
	}
	return NativeRenewalGrant{tokens: t}, true
}

func nativeRenewalToken(value string) bool {
	return len(value) != 0 && len(value) <= 8192 && !strings.ContainsFunc(value, invalidBrowserLoginRune)
}

// IndependentOf accepts both the captured inner object and a whole store.
// A known empty token pair has no grant to share. Missing or malformed token
// fields cannot establish independence.
func (grant NativeRenewalGrant) IndependentOf(raw []byte, wrapped bool) bool {
	if wrapped {
		var doc struct {
			OAuth jsontext.Value `json:"claudeAiOauth"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			return false
		}
		raw = doc.OAuth
	}
	var tokens struct {
		Access  *string `json:"accessToken"`
		Refresh *string `json:"refreshToken"`
	}
	if json.Unmarshal(raw, &tokens) != nil || tokens.Access == nil || tokens.Refresh == nil {
		return false
	}
	access, refresh := *tokens.Access, *tokens.Refresh
	return (access == "" && refresh == "") ||
		(nativeRenewalToken(access) && nativeRenewalToken(refresh) &&
			grant.tokens.Access != access && grant.tokens.Refresh != refresh)
}

func (grant NativeRenewalGrant) Due(now time.Time, lead time.Duration) bool {
	return !time.UnixMilli(grant.tokens.Expires).After(now.Add(lead))
}

func (grant NativeRenewalGrant) LoginExpired(now time.Time) bool {
	return grant.tokens.LoginEnds != 0 && !time.UnixMilli(grant.tokens.LoginEnds).After(now)
}

func (grant NativeRenewalGrant) ReplacedBy(after NativeRenewalGrant) bool {
	return grant.tokens.Expires < after.tokens.Expires && grant.tokens.Access != after.tokens.Access &&
		grant.tokens.Refresh != after.tokens.Refresh && grant.tokens.LoginEnds <= after.tokens.LoginEnds &&
		slices.Equal(grant.tokens.Scopes, after.tokens.Scopes)
}

// AccessExpiresAt is the access token's expiry.
func (grant NativeRenewalGrant) AccessExpiresAt() time.Time {
	return time.UnixMilli(grant.tokens.Expires).UTC()
}

// LoginEndsAt is the stored sign-in deadline, or zero when the item has none.
func (grant NativeRenewalGrant) LoginEndsAt() time.Time {
	if grant.tokens.LoginEnds == 0 {
		return time.Time{}
	}
	return time.UnixMilli(grant.tokens.LoginEnds).UTC()
}

// NativeRenewalGrantCleared reports a store whose access and refresh tokens
// Claude Code emptied and whose access expiry it set to zero, as it does when
// the provider rejects the grant (confined 2.1.339 trial).
func NativeRenewalGrantCleared(raw []byte) bool {
	var doc struct {
		OAuth *struct {
			Access  *string `json:"accessToken"`
			Refresh *string `json:"refreshToken"`
			Expires *int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.OAuth == nil {
		return false
	}
	t := doc.OAuth
	return t.Access != nil && t.Refresh != nil && t.Expires != nil && *t.Access == "" && *t.Refresh == "" && *t.Expires == 0
}

// ReplaceNativeLogin returns item with its claudeAiOauth member taken from approved.
// Every other byte of item stays.
func ReplaceNativeLogin(item, approved []byte) ([]byte, error) {
	var doc struct {
		OAuth jsontext.Value `json:"claudeAiOauth"`
	}
	if json.Unmarshal(approved, &doc) != nil || doc.OAuth.Kind() != '{' {
		return nil, errBrowserLogin
	}
	updated, err := patch.SetPointer(item, "/claudeAiOauth", []byte(doc.OAuth))
	if err != nil {
		return nil, errBrowserLogin
	}
	return updated, nil
}

// ErrNativeConfigRenewalUnfinished means kae stopped waiting while Claude Code
// was still running. Its guard lets it finish.
var ErrNativeConfigRenewalUnfinished = l10n.Errorf("Claude Code is still renewing the managed login")

// ErrNativeConfigRenewalUnverified means Claude Code ran but its status did not
// name the selected configuration directory.
var ErrNativeConfigRenewalUnverified = l10n.Errorf("could not verify the configuration directory Claude Code renewed")

// NativeConfigRenewal starts stock Claude Code's `auth status --json` for the
// already-selected configuration directory home. Within about five minutes of
// access expiry the client renews the login itself, under its own renewal
// lock, and saves the replacement before it exits. Kae passes it no grant.
// The client also writes its account cache to home's .claude.json, so its
// status must name home.
//
// started reports that the client was started; from then on the store can
// change. A client still running keeps its work directory, which a later
// attempt removes once stale. A nil error means the client's output ended, so
// it has exited and the caller can read the store. leases are shared copies
// the guard holds while the client runs; the caller must close its copies
// without explicitly unlocking.
func NativeConfigRenewal(ctx context.Context, binary string, env adapter.Env, home string,
	leases []*lock.Lock, verify, authorize func(context.Context) bool,
) (started bool, err error) {
	if env.GOOS != "darwin" || !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) || ctx.Err() != nil {
		return false, errBrowserLogin
	}
	pinned, err := openPrivateClaudeNativeConfig(home)
	if err != nil {
		return false, err
	}
	defer pinned.Close()
	binaryInfo, err := os.Stat(binary)
	if err != nil || !binaryInfo.Mode().IsRegular() || binaryInfo.Mode().Perm()&0o111 == 0 {
		return false, errBrowserLogin
	}
	work, err := runner.NewKeptWork(os.TempDir(), nativeRenewalWorkPrefix)
	if err != nil {
		return false, errBrowserLogin
	}
	keepWork := false
	defer func() {
		if !keepWork {
			os.RemoveAll(work)
		}
	}()
	child := appendClaudeSessionEnv(claudeBrowserChildEnv(work, env.Home, home, ""), env)
	if err := checkNativeRenewalVersion(ctx, binary, work, child); err != nil {
		return false, err
	}
	stillSelected := func() bool {
		currentBinary, err := os.Stat(binary)
		return err == nil && os.SameFile(binaryInfo, currentBinary) && sameClaudeNativeConfig(pinned, home) && ctx.Err() == nil
	}
	if !stillSelected() || !verify(ctx) || !stillSelected() {
		return false, errBrowserLogin
	}
	if authorize != nil && (!authorize(ctx) || ctx.Err() != nil) {
		return false, errBrowserLogin
	}
	status, finished, err := claudeAuthStatusDrained(ctx, binary, work, child, leases)
	if errors.Is(err, runner.ErrLeasedStdioNotStarted) {
		return false, errBrowserLogin
	}
	keepWork = claudeClientRunning(finished, err)
	switch {
	case errors.Is(err, runner.ErrOwnedGroupStillRunning):
		return true, ErrNativeConfigRenewalUnfinished
	case err != nil:
		return true, ErrNativeConfigRenewalUnverified
	}
	if _, err := parseOfficialQuotaLogin(status, home, false); err != nil {
		return true, ErrNativeConfigRenewalUnverified
	}
	// The attempt's time usually ends while the client runs, so this precedes
	// the context-sensitive selection check.
	if keepWork {
		return true, ErrNativeConfigRenewalUnfinished
	}
	if !stillSelected() {
		return true, ErrNativeConfigRenewalUnverified
	}
	return true, nil
}

func checkNativeRenewalVersion(ctx context.Context, binary, work string, child []string) error {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	return runner.RunOwnedStdioGroup(ctx, binary, work, child, []string{"--version"}, func(in io.WriteCloser, out io.Reader) error {
		if err := in.Close(); err != nil {
			return errBrowserLogin
		}
		version, err := io.ReadAll(io.LimitReader(out, 128))
		release, isClaude := claudeVersionRelease(string(version))
		if err != nil || !isClaude || !supportsClaudeRelease(release) {
			return errBrowserLogin
		}
		return nil
	})
}
