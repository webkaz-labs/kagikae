// Package keychain accesses upstream tools' macOS Keychain items (such as
// Claude Code's credential item). Interactive operations use the security CLI
// through the runner seam. Exact unattended reads use Security.framework.
// kagikae's own secret storage lives in internal/secret.
package keychain

import (
	"context"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

var acctRE = regexp.MustCompile(`"acct"<blob>="((?:[^"\\]|\\.)*)"`)

// ErrInteractionNotAllowed matches a failed `security` call that exited 36
// (errSecInteractionNotAllowed, "User interaction is not allowed"): the process
// is outside the macOS login session, under ssh or mosh for example, so the login
// Keychain cannot be used from it (docs/ADAPTERS.md § Credential storage
// resolution). Test it with errors.Is; the error text is unchanged.
var ErrInteractionNotAllowed = l10n.Errorf("the login Keychain does not allow user interaction")

const exitInteractionNotAllowed = 36

// interactionError is a failed `security` call that exited 36: its localized
// message, wrapped together with ErrInteractionNotAllowed.
type interactionError struct{ msg *l10n.Error }

func (e *interactionError) Error() string { return e.msg.Error() }

// MessageFormat keeps the message localized: l10n.Render reads it.
func (e *interactionError) MessageFormat() (format string, args []any) { return e.msg.MessageFormat() }

func (e *interactionError) Unwrap() []error { return []error{e.msg, ErrInteractionNotAllowed} }

// commandFailed returns msg, wrapped with ErrInteractionNotAllowed only for exit 36.
func commandFailed(code int, msg *l10n.Error) error {
	if code == exitInteractionNotAllowed {
		return &interactionError{msg: msg}
	}
	return msg
}

// CheckInteraction asks once whether the default (login) Keychain can be used
// from this process without a dialog. `security show-keychain-info` reads the
// keychain's settings, never an item. nil means usable; an error wrapping
// ErrInteractionNotAllowed means exit 36; any other error means the check
// itself failed, which proves nothing about the Keychain.
func CheckInteraction(ctx context.Context) error {
	_, stderr, code := runner.Run(ctx, runner.Command(runner.WorkingDir(), "security", "show-keychain-info"))
	if code == 0 {
		return nil
	}
	return commandFailed(code, l10n.Errorf("security show-keychain-info failed (exit %d): %s", code, runner.Snippet(stderr)))
}

// NotFoundMarker is the stable substring the security CLI prints on stderr
// when a generic-password item does not exist. internal/secret reuses it.
const NotFoundMarker = "could not be found"

// itemKey composes the cache key for a (service, account) lookup. An empty
// account is the account-agnostic, service-only form used by the
// single-item-per-service drivers (claude, cursor, codex). A non-empty account
// scopes the lookup to one item of a shared service — agy's gemini/antigravity,
// where the gemini service is also used by the Gemini ecosystem — so it must
// not share a cache entry with a service-only read.
func itemKey(service, account string) string {
	if account == "" {
		return service
	}
	return service + "\x00" + account
}

// ReadItem returns the generic-password payload for service (service-only
// match: the first item of that service). The security CLI prints non-ASCII
// payloads as hex; both forms are handled.
func ReadItem(ctx context.Context, service string) (payload []byte, found bool, err error) {
	return readItem(ctx, service, "")
}

// ReadItemForAccount returns the payload of the service item whose account
// attribute is account, so a shared service (agy's gemini, also used by the
// Gemini ecosystem) is read only at the kae-owned account (antigravity) and a
// sibling item under a different account is never read or touched.
func ReadItemForAccount(ctx context.Context, service, account string) (payload []byte, found bool, err error) {
	return readItem(ctx, service, account)
}

func readItem(ctx context.Context, service, account string) (payload []byte, found bool, err error) {
	key := itemKey(service, account)
	if c := cacheFrom(ctx); c != nil {
		if e, ok := c.lookupItem(key); ok {
			return e.payload, e.found, nil
		}
	}
	args := []string{"find-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	args = append(args, "-w")
	stdout, stderr, code := runner.Run(ctx, runner.Command(runner.WorkingDir(), "security", args...))
	if code != 0 {
		if strings.Contains(stderr, NotFoundMarker) {
			if c := cacheFrom(ctx); c != nil {
				c.storeItem(key, itemEntry{found: false})
			}
			return nil, false, nil
		}
		return nil, false, commandFailed(code, l10n.Errorf("security find-generic-password %q failed (exit %d)", service, code))
	}
	payload = parseSecurityPassword(stdout)
	if c := cacheFrom(ctx); c != nil {
		c.storeItem(key, itemEntry{payload: payload, found: true})
	}
	return payload, true, nil
}

// parseSecurityPassword reads `find-generic-password -w` output. The command
// ends the password with a newline; every trailing newline is removed, as a
// JSON credential payload never ends with one. The hex form is decoded.
func parseSecurityPassword(stdout string) []byte {
	raw := strings.TrimRight(stdout, "\n")
	if decoded, ok := decodeHexPayload(raw); ok {
		return decoded
	}
	return []byte(raw)
}

// decodeHexPayload detects the security CLI's hex output form.
func decodeHexPayload(s string) ([]byte, bool) {
	if len(s) == 0 || len(s)%2 != 0 {
		return nil, false
	}
	for _, r := range s {
		isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
		if !isHex {
			return nil, false
		}
	}
	decoded, err := hex.DecodeString(s)
	if err != nil {
		return nil, false
	}
	// Heuristic: upstream credential payloads are JSON. A plain-text password
	// that merely looks hexadecimal would not start with '{'.
	if len(decoded) == 0 || decoded[0] != '{' {
		return nil, false
	}
	return decoded, true
}

// ItemExistsForAccount reports whether the service has an item under account,
// reading its attributes only — never the payload (`-w`) — so it can answer
// "is the item there" without touching a secret or prompting for access to one.
//
// It exists for a store whose location depends on that answer: codex's `auto`
// mode reads the keyring item when it exists and auth.json only when it does
// not, so kae has to ask the same question to resolve the same store.
//
// It goes through the read cache (WithReadCache) like readItem, keyed by itemKey:
// every artifact resolution of codex's `auto` store asks it, so a command that
// resolves the store twice — Detect, then `kae status`'s live freshness read —
// would otherwise pay the subprocess twice. A cached payload read of the same key
// answers it too. Writes invalidate it with the payload entries.
func ItemExistsForAccount(ctx context.Context, service, account string) (bool, error) {
	key := itemKey(service, account)
	c := cacheFrom(ctx)
	if c != nil {
		if e, ok := c.lookupItem(key); ok {
			return e.found, nil
		}
		if found, ok := c.lookupExists(key); ok {
			return found, nil
		}
	}
	found, err := itemExists(ctx, service, account)
	if err == nil && c != nil {
		c.storeExists(key, found)
	}
	return found, err
}

// ItemExists reports whether the service has any item, attributes only. It is the
// service-only half of ItemExistsForAccount, for a service that holds at most one
// legitimate item (the split mirrors ReadItem/DeleteItem): asking with an account a
// service does not scope by would answer "absent" for an item a service-only
// delete would still remove.
func ItemExists(ctx context.Context, service string) (bool, error) {
	return itemExists(ctx, service, "")
}

func itemExists(ctx context.Context, service, account string) (bool, error) {
	args := []string{"find-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	_, stderr, code := runner.Run(ctx, runner.Command(runner.WorkingDir(), "security", args...))
	if code == 0 {
		return true, nil
	}
	if strings.Contains(stderr, NotFoundMarker) {
		return false, nil
	}
	return false, commandFailed(code, l10n.Errorf("security find-generic-password %q (account %q) failed (exit %d)",
		service, account, code))
}

// ItemAccount returns the account attribute of the service's item.
func ItemAccount(ctx context.Context, service string) (string, bool, error) {
	if c := cacheFrom(ctx); c != nil {
		if e, ok := c.lookupAccount(service); ok {
			return e.account, e.found, nil
		}
	}
	stdout, stderr, code := runner.Run(ctx, runner.Command(runner.WorkingDir(), "security",
		"find-generic-password", "-s", service))
	if code != 0 {
		if strings.Contains(stderr, NotFoundMarker) {
			if c := cacheFrom(ctx); c != nil {
				c.storeAccount(service, acctEntry{found: false})
			}
			return "", false, nil
		}
		return "", false, commandFailed(code, l10n.Errorf("security find-generic-password %q failed (exit %d)", service, code))
	}
	account := ""
	if m := acctRE.FindStringSubmatch(stdout); m != nil {
		account = m[1]
	}
	if c := cacheFrom(ctx); c != nil {
		c.storeAccount(service, acctEntry{account: account, found: true})
	}
	return account, true, nil
}

// WriteItem creates or updates (-U) the generic password for service.
//
// Callers must pass the payload exactly as the owning tool wrote it: Claude
// Code stores compact JSON and refuses a re-serialized (pretty-printed or
// key-sorted) payload even when it is semantically identical, so kagikae
// preserves the captured bytes verbatim instead of round-tripping through a
// JSON encoder. The write must go through this `security` CLI path (not the
// Security.framework API directly): `/usr/bin/security` is in the item's ACL
// trusted-application list, so the owning tool can still read the item
// afterwards without a keychain prompt.
func WriteItem(ctx context.Context, service, account string, payload []byte) error {
	_, stderr, code := runner.Run(ctx, runner.Command(runner.WorkingDir(), "security",
		"add-generic-password", "-U", "-s", service, "-a", account, "-w", string(payload)))
	if code != 0 {
		return commandFailed(code, l10n.Errorf("security add-generic-password %q failed (exit %d): %s", service, code, runner.Snippet(stderr)))
	}
	if c := cacheFrom(ctx); c != nil {
		c.invalidate(service)
	}
	return nil
}

// DeleteItem removes the generic password for service (service-only match). A
// missing item is not an error (the live artifact is already absent).
func DeleteItem(ctx context.Context, service string) error {
	return deleteItem(ctx, service, "")
}

// DeleteItemForAccount removes the service item whose account attribute is
// account, leaving any sibling item of the same service under a different
// account untouched (agy's gemini/antigravity, where the gemini service is
// shared with the Gemini ecosystem).
func DeleteItemForAccount(ctx context.Context, service, account string) error {
	return deleteItem(ctx, service, account)
}

func deleteItem(ctx context.Context, service, account string) error {
	args := []string{"delete-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	_, stderr, code := runner.Run(ctx, runner.Command(runner.WorkingDir(), "security", args...))
	if code != 0 {
		if strings.Contains(stderr, NotFoundMarker) {
			if c := cacheFrom(ctx); c != nil {
				c.invalidate(service)
			}
			return nil
		}
		return commandFailed(code, l10n.Errorf("security delete-generic-password %q failed (exit %d): %s", service, code, runner.Snippet(stderr)))
	}
	if c := cacheFrom(ctx); c != nil {
		c.invalidate(service)
	}
	return nil
}
