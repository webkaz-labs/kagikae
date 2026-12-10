package codex

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// loginDigestDomain separates the login digest from other digests of the same
// identifiers.
const loginDigestDomain = "kagikae codex login v1\x00"

// loginDigest is the one canonical digest of a Codex login: the workspace and
// user identifiers the adapter already compares, each kept only as the SHA-256
// ResidentAccount holds. It is "" when either is missing.
func loginDigest(workspace, user adapter.ResidentAccount) string {
	b, ok := workspace.AppendDigest([]byte(loginDigestDomain))
	if !ok {
		return ""
	}
	b, ok = user.AppendDigest(b)
	if !ok {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// CredentialLoginDigest is the login digest of a saved Codex credential: its
// tokens.account_id (CredentialAccount) and the coherent user and workspace
// claims (CapturedQuotaPrincipal), which must name the same workspace. ok is
// false for any credential that does not give both.
func (c Codex) CredentialLoginDigest(payload []byte) (string, bool) {
	account, ok := c.CredentialAccount(payload)
	if !ok {
		return "", false
	}
	principal, ok := c.CapturedQuotaPrincipal(payload)
	if !ok || !principal.Workspace.Same(account) {
		return "", false
	}
	digest := loginDigest(principal.Workspace, principal.User)
	return digest, digest != ""
}

// DaemonLoginDigest is the login digest of a daemon's account/read result:
// workspaceRouting.chatgptAccountId (ParseDaemonAccount) and the userId and
// workspace of ParseOfficialQuotaPrincipal, which must agree. answered is
// false for a result ParseDaemonAccount cannot read; a daemon that holds no
// account, or whose user cannot be read, answers with digest "". The same login
// gives the same digest here and in CredentialLoginDigest.
func (c Codex) DaemonLoginDigest(result []byte) (digest string, answered bool) {
	held, ok := c.ParseDaemonAccount(result)
	if !ok {
		return "", false
	}
	if !held.Held {
		return "", true
	}
	principal, ok := c.ParseOfficialQuotaPrincipal(result)
	if !ok || !principal.Workspace.Same(held.Account) {
		return "", true
	}
	return loginDigest(principal.Workspace, principal.User), true
}
