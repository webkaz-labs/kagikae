package codex

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/jwt"
)

// desktopAppBundleID is the ChatGPT desktop app, which embeds a codex server.
const desktopAppBundleID = "com.openai.codex"

// ResidentDaemon declares codex's managed daemon for env's codex home
// (docs/ADAPTERS.md § Resident processes). The home is canonicalized like the
// keyring store key, and CODEX_HOME is set to it explicitly rather than left to
// whatever the caller's environment carries. On macOS the socket is a symlink
// to a per-uid temporary directory; the caller follows it rather than kae
// re-deriving the target's name.
func (c Codex) ResidentDaemon(env adapter.Env) adapter.DaemonSpec {
	home := canonicalHome(env)
	return adapter.DaemonSpec{
		Socket:  filepath.Join(home, "app-server-control", "app-server-control.sock"),
		Restart: []string{c.Binary(), "app-server", "daemon", "restart"},
		Status:  []string{c.Binary(), "app-server", "daemon", "version"},
		Env:     []string{"CODEX_HOME=" + home},
	}
}

// CredentialAccount reads tokens.account_id, which auth.json and the keyring
// payload carry alike. An API-key-only login has none.
func (Codex) CredentialAccount(payload []byte) (adapter.ResidentAccount, bool) {
	var doc struct {
		Tokens *struct {
			AccountID string `json:"account_id"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil || doc.Tokens == nil {
		return adapter.ResidentAccount{}, false
	}
	return adapter.NewResidentAccount(doc.Tokens.AccountID)
}

// authModeChatGPT is the `auth_mode` of a ChatGPT login, the one mode whose
// tokens carry the claims CredentialConflict and CompareOwner read.
const authModeChatGPT = "chatgpt"

// chatGPTTokens is the `tokens` object of a ChatGPT login.
type chatGPTTokens struct {
	IDToken     string `json:"id_token"`
	AccessToken string `json:"access_token"`
	AccountID   string `json:"account_id"`
}

// chatGPTLogin reads payload's tokens when it is a ChatGPT login: an
// `auth_mode` of "chatgpt" or none at all, and a `tokens` object. ok is false
// for any other mode and for a payload that does not decode as one.
func chatGPTLogin(payload []byte) (chatGPTTokens, bool) {
	return loginTokens(payload, authModeChatGPT)
}

// loginTokens is chatGPTLogin for the auth_mode values modes.
func loginTokens(payload []byte, modes ...string) (chatGPTTokens, bool) {
	var doc struct {
		AuthMode *string        `json:"auth_mode"`
		Tokens   *chatGPTTokens `json:"tokens"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil || doc.Tokens == nil {
		return chatGPTTokens{}, false
	}
	if doc.AuthMode != nil && !slices.Contains(modes, *doc.AuthMode) {
		return chatGPTTokens{}, false
	}
	return *doc.Tokens, true
}

// CredentialConflict compares tokens.account_id, the id_token's
// chatgpt_account_id claim and the access token's (docs/ADAPTERS.md § Resident
// processes, Known limitation). It decides only for a ChatGPT login
// (chatGPTLogin). Nothing of the payload leaves it but the verdict.
func (Codex) CredentialConflict(payload []byte) adapter.ConflictVerdict {
	tokens, ok := chatGPTLogin(payload)
	if !ok {
		return adapter.ConflictUnknown
	}
	return tokens.conflict()
}

// conflict is CredentialConflict's comparison. An empty value and a JWT that
// does not decode count as absent; with fewer than two values present it cannot
// tell.
func (t chatGPTTokens) conflict() adapter.ConflictVerdict {
	present := []string{}
	for _, id := range []string{t.AccountID, workspaceOf(t.IDToken), workspaceOf(t.AccessToken)} {
		if id != "" {
			present = append(present, id)
		}
	}
	if len(present) < 2 {
		return adapter.ConflictUnknown
	}
	for _, id := range present[1:] {
		if id != present[0] {
			return adapter.ConflictDetected
		}
	}
	return adapter.ConflictConsistent
}

// workspaceOf reads chatgpt_account_id from the "https://api.openai.com/auth"
// claim object of a JWT, which upstream reads the workspace id from in the
// id_token and the access token alike (docs/VALIDATION.md § Upstream Behaviour
// Assumptions locates it). It is "" when the token does not decode or carries
// no such string claim.
func workspaceOf(token string) string {
	var doc struct {
		Auth struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if !jwtClaims(token, &doc) {
		return ""
	}
	return doc.Auth.AccountID
}

// jwtClaims decodes a JWT's claims into v: the one decoder of the claims the
// conflict verdict and the owner comparison read. It is false when the token
// does not decode or its claims do not fit v, so a claim of the wrong type
// voids every claim v reads.
func jwtClaims(token string, v any) bool {
	claims, ok := jwt.Payload(token)
	return ok && json.Unmarshal(claims, v) == nil
}

// ParseDaemonAccount reads workspaceRouting.chatgptAccountId from an
// account/read result. A daemon that holds no account is the one shape
// docs/ADAPTERS.md § Resident processes names (noAccount); every other shape
// without a string chatgptAccountId, an API-key login's included, is unreadable.
func (Codex) ParseDaemonAccount(result []byte) (adapter.DaemonAccount, bool) {
	var doc daemonAccount
	if err := json.Unmarshal(result, &doc); err != nil {
		return adapter.DaemonAccount{}, false
	}
	if string(doc.Account) == "null" {
		return adapter.DaemonAccount{}, noAccount(doc.WorkspaceRouting, doc.RequiresOpenaiAuth)
	}
	var routing *daemonRouting
	if nullOrAbsent(doc.WorkspaceRouting) || json.Unmarshal(doc.WorkspaceRouting, &routing) != nil {
		return adapter.DaemonAccount{}, false
	}
	account, ok := adapter.NewResidentAccount(routing.ChatGPTAccountID)
	return adapter.DaemonAccount{Account: account, Held: ok}, ok
}

// noAccount reports whether an answer whose account is null says the daemon
// holds no account: workspaceRouting null or absent and requiresOpenaiAuth the
// literal true. With requiresOpenaiAuth false upstream answers the same nulls
// for a model provider that needs no OpenAI login, whatever the credential, so a
// restart would not change it; that, and anything else, is unreadable.
func noAccount(routing, requiresOpenaiAuth json.RawMessage) bool {
	return nullOrAbsent(routing) && string(requiresOpenaiAuth) == "true"
}

// nullOrAbsent reports whether a raw member is absent or null: encoding/json
// leaves an absent member empty and keeps a null one as the literal.
func nullOrAbsent(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// daemonRunning is the `status` `codex app-server daemon version` reports for a
// running daemon (docs/ADAPTERS.md § Resident processes).
const daemonRunning = "running"

// ParseDaemonStatus reads the JSON object `codex app-server daemon version`
// prints first, its `status` and `socketPath` only; whatever follows the object
// (a log line a daemon it started writes to the same stdout) is not read. Both
// must be strings; the socket path matters, and must be absolute, only while the
// daemon is running.
func (Codex) ParseDaemonStatus(output []byte) (running bool, socket string, ok bool) {
	running, socket, _, _, ok = parseDaemonVersion(output)
	return running, socket, ok
}

// ManagedDaemonPIDFiles returns the stock daemon's state files for its
// legacy standalone package and daemon-owned package, respectively.
func ManagedDaemonPIDFiles(spec adapter.DaemonSpec) (legacy, current string) {
	dir := filepath.Join(filepath.Dir(filepath.Dir(spec.Socket)), "app-server-daemon")
	return filepath.Join(dir, "app-server.pid"), filepath.Join(dir, "daemon.pid")
}

// ManagedPIDDaemonStatus selects the same PID record as stock daemon version.
// The version output identifies the package and backend but omits the PID.
// unmanaged is whether it reports a running server that is not PID-managed:
// upstream then names no backend. Empty results without it are no answer.
func ManagedPIDDaemonStatus(output []byte, spec adapter.DaemonSpec) (socket, pidFile string, unmanaged bool) {
	running, socket, backend, managedPath, ok := parseDaemonVersion(output)
	if ok && running && backend != "pid" {
		return "", "", true
	}
	if !ok || !running || !filepath.IsAbs(managedPath) {
		return "", "", false
	}
	home := filepath.Dir(filepath.Dir(spec.Socket))
	legacyPackage := filepath.Join(home, "packages", "standalone")
	legacy, current := ManagedDaemonPIDFiles(spec)
	if strings.HasPrefix(filepath.Clean(managedPath), legacyPackage+string(filepath.Separator)) {
		return socket, legacy, false
	}
	return socket, current, false
}

// ReadManagedDaemonPID reads the PID in a bounded, same-user stock state file.
// The official version query validates the record's process identity.
func ReadManagedDaemonPID(path string) int {
	dir, err := unix.Open(filepath.Dir(path), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0
	}
	defer unix.Close(dir)
	uid := uint32(os.Geteuid())
	var parent unix.Stat_t
	if unix.Fstat(dir, &parent) != nil || parent.Uid != uid || parent.Mode&0o077 != 0 {
		return 0
	}
	// Stock Codex can publish a group-writable PID record under umask 0002.
	// Open it relative to the verified private directory.
	fd, err := unix.Openat(dir, filepath.Base(path), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Uid != uid || info.Nlink != 1 || info.Mode&0o002 != 0 {
		return 0
	}
	const limit = 16 << 10
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	var record struct {
		PID              int    `json:"pid"`
		ProcessStartTime string `json:"processStartTime"`
	}
	if err != nil || len(data) > limit || json.Unmarshal(data, &record) != nil ||
		record.PID <= 1 || record.ProcessStartTime == "" {
		return 0
	}
	return record.PID
}

func parseDaemonVersion(output []byte) (running bool, socket, backend, managedPath string, ok bool) {
	var doc struct {
		Status           *string         `json:"status"`
		SocketPath       *string         `json:"socketPath"`
		Backend          json.RawMessage `json:"backend"`
		ManagedCodexPath json.RawMessage `json:"managedCodexPath"`
	}
	if err := json.NewDecoder(bytes.NewReader(output)).Decode(&doc); err != nil || doc.Status == nil {
		return false, "", "", "", false
	}
	if *doc.Status != daemonRunning {
		return false, "", "", "", true
	}
	if doc.SocketPath == nil || !filepath.IsAbs(*doc.SocketPath) {
		return false, "", "", "", false
	}
	_ = json.Unmarshal(doc.Backend, &backend)
	_ = json.Unmarshal(doc.ManagedCodexPath, &managedPath)
	return true, *doc.SocketPath, backend, managedPath, true
}

// daemonRestarted is the `status` `codex app-server daemon restart` reports when
// it has restarted the daemon (docs/ADAPTERS.md § Resident processes).
const daemonRestarted = "restarted"

// ParseDaemonRestart reads the JSON object `codex app-server daemon restart`
// prints first when it succeeds, its `status` and `socketPath` only, like
// ParseDaemonStatus: the status must be the string `restarted` and the socket
// path an absolute string.
func (Codex) ParseDaemonRestart(output []byte) (socket string, ok bool) {
	var doc struct {
		Status     *string `json:"status"`
		SocketPath *string `json:"socketPath"`
	}
	if err := json.NewDecoder(bytes.NewReader(output)).Decode(&doc); err != nil {
		return "", false
	}
	if doc.Status == nil || *doc.Status != daemonRestarted || doc.SocketPath == nil || !filepath.IsAbs(*doc.SocketPath) {
		return "", false
	}
	return *doc.SocketPath, true
}

// DesktopApps is the ChatGPT app on macOS and nothing elsewhere.
func (Codex) DesktopApps() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []string{desktopAppBundleID}
}

var _ adapter.ResidentHolder = Codex{}
