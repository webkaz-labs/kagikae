// Package agy implements the Antigravity CLI adapter. Switching is stopped: agy
// 1.5.x mirrors and heals its token between the keychain item and a fallback
// file, so a keychain-only switch can be reverted from a stale file, and kae has
// not measured that sync. The adapter declares no artifact and refuses the tool as
// unsupported on every platform (exit 5, the shape of opencode). Identity still
// reads ~/.gemini/google_accounts.json read-only, and Freshness reads accounts
// captured earlier. docs/ADAPTERS.md § Antigravity CLI and docs/ROADMAP.md state
// the conditions for switching.
package agy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

type Agy struct{}

func init() { adapter.Register(Agy{}) }

func (Agy) ID() string { return constants.ToolAgy }

func (Agy) Binary() string { return "agy" }

// VerifiedVersion is the last Antigravity CLI release kae's behaviour assumptions
// were checked on before switching stopped, by binary inspection. Login-gated
// observations retain their own versions in docs/VALIDATION.md.
func (Agy) VerifiedVersion() string { return "1.2.12" }

// VerifiedOn is when those assumptions were last checked (docs/VALIDATION.md).
func (Agy) VerifiedOn() string { return "2026-10-05" }

// errSwitchingStopped is the one refusal every agy surface returns.
func errSwitchingStopped() error {
	return l10n.Errorf("%w: agy credential switching is stopped for now (agy keeps its token in both the keychain and a fallback file and re-syncs them, which kae has not verified)",
		adapter.ErrUnsupported)
}

// WholeToolUnsupported refuses agy as a whole (adapter.WholeToolRefuser).
func (Agy) WholeToolUnsupported(adapter.Env) error { return errSwitchingStopped() }

// Artifacts declares nothing: no store is declared for a location kae has not
// measured, so no operation can read or write agy's credentials.
func (Agy) Artifacts(context.Context, adapter.Env) ([]artifact.Spec, error) {
	return nil, errSwitchingStopped()
}

// Detect reports whether the binary is installed, with the refusal.
func (Agy) Detect(_ context.Context, env adapter.Env) (adapter.Info, error) {
	info := adapter.Info{Tool: constants.ToolAgy}
	if _, err := env.LookPath("agy"); err == nil {
		info.BinaryPresent = true
	}
	return info, errSwitchingStopped()
}

// googleAccountsPath is the shared Google-account record agy/Antigravity writes
// at login (~/.gemini/google_accounts.json); its "active" field is the
// logged-in Google account email.
func googleAccountsPath(env adapter.Env) string {
	return filepath.Join(env.Home, ".gemini", "google_accounts.json")
}

// Identity reads the active Google account email from
// ~/.gemini/google_accounts.json when a caller asks for an identity before
// reaching the refusal. The agy token is opaque, so this file is the only
// identity source.
func (Agy) Identity(_ context.Context, env adapter.Env) (string, error) {
	path := googleAccountsPath(env)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", l10n.Errorf("read %s: %w", path, err)
	}
	var doc struct {
		Active string `json:"active"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", l10n.Errorf("parse %s: %w", path, patch.RedactParseError(err))
	}
	if doc.Active == "" {
		return "", l10n.Errorf("no active Google account in %s", path)
	}
	return doc.Active, nil
}

// Doctor warns rather than errors: the refusal is the tool's state, not a fault
// to fix, and it must not fail `kae doctor` for the default config
// (docs/CLI.md § Exit Codes).
func (Agy) Doctor(context.Context, adapter.Env) []adapter.Check {
	return []adapter.Check{{
		Tool: constants.ToolAgy, Code: constants.CheckUnsupported,
		Status: constants.StatusWarn, Message: l10n.Of(errSwitchingStopped()),
	}}
}
