package codex

import (
	"context"
	"crypto/subtle"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

type managedBrowserApplyUnsupported struct{}

func (managedBrowserApplyUnsupported) Error() string {
	return "running Codex does not support verified browser reauthentication"
}

var ErrManagedCodexBrowserApplyUnsupported managedBrowserApplyUnsupported

// ManagedBrowserApplyVersionError refuses, before commit, a running release
// outside managedBrowserApplyReleases.
type ManagedBrowserApplyVersionError struct{ Version string }

func (e ManagedBrowserApplyVersionError) Error() string {
	return "running Codex " + e.Version + " is not verified for browser reauthentication"
}

// managedBrowserApplyReleases are the releases that passed
// TestUpstreamRunningCodexBrowserApply or an earlier trial of the same exchange
// (docs/ADAPTERS.md § Verified Upstream Versions).
var managedBrowserApplyReleases = []string{"0.172.0", "0.173.0", "0.180.0"}

var managedBrowserBuild = regexp.MustCompile(`^(?:kagikae-terminal|codex_cli_rs)/[0-9]+\.[0-9]+\.[0-9]+$`)

type managedBrowserApplyUnconfirmed struct{}

func (managedBrowserApplyUnconfirmed) Error() string {
	return "running Codex browser reauthentication was not confirmed"
}

// ManagedBrowserReplacement keeps the existing owner on a distinct, verified
// browser credential. The caller must bind both inputs to its private store.
func (ad Codex) ManagedBrowserReplacement(before, staged []byte, expected OfficialQuotaPrincipal, now time.Time) ([]byte, bool) {
	current, validCurrent := parseQuotaLogin(before)
	next, validNext := parseQuotaLogin(staged)
	principal, _ := ad.CapturedQuotaPrincipal(before)
	if !validCurrent || !validNext || !expected.Same(principal) || current.bearer == next.bearer ||
		!ad.BrowserCredentialMatches(staged, expected, now) ||
		ad.CompareManagedLoginGrants(before, staged) != ManagedLoginGrantIndependent {
		return nil, false
	}
	const ownerPath = "/tokens/login_owner_id"
	owner, found, err := patch.GetPointer(before, ownerPath)
	if err != nil || !found {
		return nil, false
	}
	replacement, err := patch.SetPointer(staged, ownerPath, owner)
	if err != nil || !ad.ManagedLoginRefreshed(before, replacement, expected, now) {
		return nil, false
	}
	return replacement, true
}

// ApplyRunningManagedCodexBrowserLogin uses a caller-verified private socket.
// The commit callback must compare the expected credential and use the native
// write lock. The credential-bearing response is compared here in memory only.
func ApplyRunningManagedCodexBrowserLogin(ctx context.Context, dial wsrpc.Dialer, socket string, before, replacement []byte, commit func() error) error {
	prior, priorOK := parseQuotaLogin(before)
	next, nextOK := parseQuotaLogin(replacement)
	owner := readManagedLoginRevision(before).grant
	if dial == nil || commit == nil || ctx.Err() != nil || !priorOK || !nextOK ||
		prior.bearer == next.bearer || prior.owner != next.owner || !owner.Same(readManagedLoginRevision(replacement).grant) {
		return managedBrowserApplyUnconfirmed{}
	}
	var refused error
	var commitErr error
	_, err := withManagedCodexWire(ctx, dial, socket, func(call func(int, ...string) (jsontext.Value, error)) error {
		result, err := call(1, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"codex-backend","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}`)
		if err != nil {
			return err
		}
		var hello initializeResult
		if json.Unmarshal(result, &hello) != nil || hello.Other.hasAlias("userAgent", "user_agent") {
			return managedBrowserApplyUnconfirmed{}
		}
		product, _, _ := strings.Cut(hello.UserAgent, " ")
		if !managedBrowserBuild.MatchString(product) {
			return managedBrowserApplyUnconfirmed{}
		}
		_, version, _ := strings.Cut(product, "/")
		if !slices.Contains(managedBrowserApplyReleases, version) {
			refused = ManagedBrowserApplyVersionError{Version: version}
			return refused
		}
		matched, signedOut, err := readCachedManagedSession(call, 2, owner, prior.owner, `{"method":"initialized"}`)
		if err == nil && signedOut {
			refused = ErrManagedCodexBrowserApplyUnsupported
			return refused
		}
		if err != nil || !matched || ctx.Err() != nil {
			return managedBrowserApplyUnconfirmed{}
		}
		commitErr = commit()
		if commitErr != nil {
			return commitErr
		}
		result, err = call(3, `{"id":3,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":false}}`)
		if err != nil {
			return managedBrowserApplyUnconfirmed{}
		}
		if !managedAuthStatusConfirms(result, next.bearer) {
			if !managedAuthStatusConfirms(result, prior.bearer) && !managedAuthStatusConfirms(result, "") {
				return managedBrowserApplyUnconfirmed{}
			}
			result, err = call(4, `{"id":4,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":true}}`)
			if err != nil || !managedAuthStatusConfirms(result, next.bearer) {
				return managedBrowserApplyUnconfirmed{}
			}
		}
		matched, _, err = readCachedManagedSession(call, 5, owner, prior.owner)
		if err != nil || !matched || ctx.Err() != nil {
			return managedBrowserApplyUnconfirmed{}
		}
		return nil
	})
	if commitErr != nil {
		return commitErr
	}
	if refused != nil && ctx.Err() == nil {
		return refused
	}
	if err != nil {
		return managedBrowserApplyUnconfirmed{}
	}
	return nil
}

func managedAuthStatusConfirms(result jsontext.Value, expectedBearer string) bool {
	var status authStatus
	if json.Unmarshal(result, &status) != nil || status.Mode != authModeChatGPT || !status.Required ||
		status.Other.hasAlias("authMethod", "auth_method", "authToken", "auth_token", "requiresOpenaiAuth", "requires_openai_auth") {
		return false
	}
	if expectedBearer == "" {
		return status.Token.Kind() == 'n'
	}
	var bearer string
	return status.Token.Kind() == '"' && json.Unmarshal(status.Token, &bearer) == nil &&
		subtle.ConstantTimeCompare([]byte(bearer), []byte(expectedBearer)) == 1
}
