// Package secret stores kagikae's captured credential payloads. The default
// backends are OS credential stores (macOS Keychain via the security CLI,
// Linux libsecret via secret-tool); a plaintext file backend exists as an
// explicit opt-in. Payloads are base64-encoded inside every backend so CLI
// round-trips stay binary-safe and printable.
package secret

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// Service is the credential-store service name for kagikae's own entries.
const Service = "kagikae"

// Backend names (config tokens).
const (
	BackendAuto      = "auto"
	BackendKeychain  = "keychain"
	BackendLibsecret = "libsecret"
	BackendFile      = "file"
)

// ErrUnavailable means no usable secret backend exists; the caller maps it
// to exit code 9 with guidance.
var ErrUnavailable = l10n.Errorf("secret store unavailable")

// Backend stores and retrieves secret payloads by key. Keys look like
// "claude/main/oauth_account" or "backup/<id>/claude/oauth_account".
type Backend interface {
	Name() string
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	Set(ctx context.Context, key string, value []byte) error
	Delete(ctx context.Context, key string) error
}

// Enumerator is implemented by backends that can list every stored kagikae key
// (account refs like "claude/main/claude_ai_oauth" and backup refs like
// "backup/<id>/claude/..."). doctor uses it for orphan detection, and
// kae account rm to find the items of an account without a record, in a DirStore only.
// The darwin keychain cannot enumerate by service through the security CLI, so
// keychainBackend does not implement it and orphan detection is skipped there
// (a documented gap; docs/SECURITY.md).
type Enumerator interface {
	Keys(ctx context.Context) ([]string, error)
}

// DirStore is implemented by backends that keep every item under one directory of
// their own. An OS store has none: it holds the items of every data directory its user
// runs kae with, so an item there without an account record here can still be in use.
type DirStore interface {
	StoreDir() string
}

// Reserved first segments of a stored key. Every namespace but the account one
// prefixes its keys with one of these, so an account key is recognized by the
// absence of a prefix. Namespace builders compose keys from these constants;
// AccountKey excludes them even when their keys also have three segments.
const (
	NSPreparedLogin = "prepared-login"
	NSPreservation  = "preservation"
	NSBackup        = "backup"
	NSCompanion     = "companion"
	NSEnv           = "env"
)

// AccountKey reports whether key belongs to the account namespace
// (<tool>/<account>/<artifact>, built by account.SecretRef) and returns its
// tool and account. Every other namespace returns ok=false: those keys have no
// snapshot dir behind them, and reading one as <tool>/<account> is what made
// doctor's orphan check warn forever on every companion binding and every
// env-profile variable.
//
// A namespace added later must be listed above and in the switch below.
// Preservation keys have three segments, just like account keys.
func AccountKey(key string) (tool, account string, ok bool) {
	parts := strings.Split(key, "/")
	if len(parts) != 3 {
		return "", "", false
	}
	switch parts[0] {
	case NSBackup, NSCompanion, NSEnv, NSPreservation, NSPreparedLogin:
		return "", "", false
	}
	if parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// Stores is how Resolve's backends reach their stores.
type Stores struct {
	// Dir is the file backend's directory.
	Dir string
	// LookPath is an exec.LookPath-compatible probe for secret-tool, injected
	// for tests.
	LookPath func(string) (string, error)
	// Run runs the OS stores' programs (security, secret-tool):
	// runner.ProcLocal in production. Resolve refuses an OS backend without one.
	Run proc.Runner
}

// Resolve picks the backend for the configured name.
func Resolve(configured, goos string, stores Stores) (Backend, error) {
	switch configured {
	case BackendKeychain:
		if goos != "darwin" {
			return nil, l10n.Errorf("%w: keychain backend requires macOS", ErrUnavailable)
		}
		return stores.keychain()
	case BackendLibsecret:
		if _, err := stores.LookPath("secret-tool"); err != nil {
			return nil, l10n.Errorf("%w: secret-tool not found in PATH (install libsecret tools)", ErrUnavailable)
		}
		return stores.libsecret()
	case BackendFile:
		return fileBackend{dir: stores.Dir}, nil
	case BackendAuto, "":
		if goos == "darwin" {
			return stores.keychain()
		}
		if _, err := stores.LookPath("secret-tool"); err == nil {
			return stores.libsecret()
		}
		return nil, l10n.Errorf("%w: no OS credential store found; install libsecret tools or opt in with security.secret_backend = \"file\"", ErrUnavailable)
	default:
		return nil, l10n.Errorf("unknown secret_backend %q", configured)
	}
}

// ErrNoRunner is Resolve's refusal of an OS backend whose Stores has no Run.
var ErrNoRunner = l10n.Errorf("the OS secret store has no program runner")

func (s Stores) keychain() (Backend, error) {
	if s.Run == nil {
		return nil, ErrNoRunner
	}
	return keychainBackend{run: s.Run}, nil
}

func (s Stores) libsecret() (Backend, error) {
	if s.Run == nil {
		return nil, ErrNoRunner
	}
	return libsecretBackend{run: s.Run}, nil
}

// ReadSnapshotSilently reads a saved payload using only a scoped Keychain
// lookup or the explicitly selected local file store.
func ReadSnapshotSilently(ctx context.Context, configured, dir, key string,
	readKeychain func(context.Context, string, string) ([]byte, bool, error),
	readPrivateFile func(context.Context, string) ([]byte, error),
) ([]byte, bool, error) {
	if err := validateKey(key); err != nil {
		return nil, false, err
	}
	var raw []byte
	switch configured {
	case BackendAuto, BackendKeychain, "":
		var found bool
		var err error
		raw, found, err = readKeychain(ctx, Service, key)
		if err != nil || !found {
			return nil, false, err
		}
		configured = BackendKeychain
	case BackendFile:
		var err error
		raw, err = readPrivateFile(ctx, (fileBackend{dir: dir}).path(key))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	default:
		return nil, false, ErrUnavailable
	}
	value, err := decodePayload(configured, key, string(raw))
	return value, err == nil, err
}

// encodePayload/decodePayload are the single place defining how payloads are
// wrapped for storage (base64, so every backend round-trips printable ASCII).
func encodePayload(value []byte) string {
	return base64.StdEncoding.EncodeToString(value)
}

func decodePayload(backendName, key, stored string) ([]byte, error) {
	value, err := base64.StdEncoding.DecodeString(strings.TrimSpace(stored))
	if err != nil {
		return nil, l10n.Errorf("%s entry %s is not kagikae-encoded: %w", backendName, key, err)
	}
	return value, nil
}

// validateKey rejects keys that could escape storage namespaces.
func validateKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") {
		return l10n.Errorf("invalid secret key %q", key)
	}
	for _, part := range strings.Split(key, "/") {
		if part == "" {
			return l10n.Errorf("invalid secret key %q", key)
		}
	}
	return nil
}
