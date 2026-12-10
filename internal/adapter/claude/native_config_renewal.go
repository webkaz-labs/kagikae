package claude

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/lock"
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

func (grant NativeRenewalGrant) ReservationID() string {
	sum := sha256.Sum256([]byte(grant.tokens.Refresh))
	return hex.EncodeToString(sum[:])
}

// NativeConfigRenewal runs stock Claude against the already-selected namespace.
// The reserve callback must durably reserve the observed grant before returning.
// The caller must close its copies of the leases without explicitly unlocking.
func NativeConfigRenewal(ctx context.Context, binary string, env adapter.Env, home string, grant NativeRenewalGrant,
	leases []*lock.Lock, reserve func() error, verify func(context.Context, bool) bool, authorize func(context.Context) bool,
) (reserved bool, err error) {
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
	work, err := os.MkdirTemp("", "kae-claude-renewal-")
	if err != nil {
		return false, errBrowserLogin
	}
	defer os.RemoveAll(work)
	session := env
	session.Getenv = func(key string) string {
		if key == "USER" {
			return keychainAccount(env)
		}
		return env.Getenv(key)
	}
	child := appendClaudeSessionEnv(claudeBrowserChildEnv(work, env.Home, home, ""), session)
	if err := checkNativeRenewalVersion(ctx, binary, work, child); err != nil {
		return false, err
	}
	stillSelected := func() bool {
		currentBinary, err := os.Stat(binary)
		return err == nil && os.SameFile(binaryInfo, currentBinary) && sameClaudeNativeConfig(pinned, home) && ctx.Err() == nil
	}
	if !stillSelected() || !verify(ctx, false) || !stillSelected() {
		return false, errBrowserLogin
	}
	if authorize != nil && (!authorize(ctx) || ctx.Err() != nil) {
		return false, errBrowserLogin
	}
	if err := reserve(); err != nil {
		return false, err
	}
	if !stillSelected() || !verify(ctx, false) || !stillSelected() {
		return true, errBrowserLogin
	}
	if authorize != nil && (!authorize(ctx) || ctx.Err() != nil) {
		return true, errBrowserLogin
	}
	exchange := append(slices.Clone(child), EnvOAuthRefreshToken+"="+grant.tokens.Refresh,
		EnvOAuthScopes+"="+strings.Join(grant.tokens.Scopes, " "))
	exchangeCtx, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	// Once the provider may have rotated the grant, stopping the writer could
	// lose the replacement: it runs to completion up to the age after which
	// Claude Code abandons a renewal lock, even if kae stops waiting.
	if err := runner.RunLeasedStdioToCompletion(exchangeCtx, binary, work, exchange, []string{"auth", "login", "--claudeai"}, leases, upstreamRefreshStale, func(in io.WriteCloser, out io.Reader) error {
		if err := in.Close(); err != nil {
			return errBrowserLogin
		}
		const maxOutput = 64 << 10
		n, err := io.Copy(io.Discard, io.LimitReader(out, maxOutput+1))
		if err != nil || n > maxOutput {
			return errBrowserLogin
		}
		return nil
	}); err != nil || !stillSelected() || !verify(ctx, true) {
		return true, errBrowserLogin
	}
	if err := checkNativeConfigLogin(ctx, binary, work, home, child); err != nil || !stillSelected() || !verify(ctx, true) {
		return true, errBrowserLogin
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
