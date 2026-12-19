// Package opencode implements the OpenCode adapter. OpenCode keeps its
// credentials in a database table that kae has not measured, so the adapter
// declares no artifact and refuses the tool as unsupported on every platform
// (exit 5, the shape of cursor off macOS). Identity still reads the live
// auth.json read-only, and Freshness reads accounts captured earlier.
// docs/ADAPTERS.md § OpenCode and docs/ROADMAP.md state the conditions for
// switching.
package opencode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/jwt"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

type Opencode struct{}

func init() { adapter.Register(Opencode{}) }

func (Opencode) ID() string { return constants.ToolOpencode }

func (Opencode) Binary() string { return "opencode" }

// VerifiedVersion is the last OpenCode release kae's behaviour assumptions were
// checked on before switching stopped (docs/VALIDATION.md "Upstream Behaviour
// Assumptions").
func (Opencode) VerifiedVersion() string { return "1.18.32" }

// VerifiedOn is when those assumptions were last checked (docs/VALIDATION.md).
func (Opencode) VerifiedOn() string { return "2026-09-29" }

// authJSONPath resolves the live auth.json Identity reads, honoring an absolute
// XDG_DATA_HOME.
func authJSONPath(env adapter.Env) string {
	return filepath.Join(paths.XDGDataHome(env.Getenv, env.Home, "opencode"), "auth.json")
}

// errSwitchingStopped is the one refusal every opencode surface returns.
func errSwitchingStopped() error {
	return l10n.Errorf("%w: opencode credential switching is stopped for now (OpenCode keeps its credentials in a database that kae has not verified)",
		adapter.ErrUnsupported)
}

// WholeToolUnsupported refuses opencode as a whole (adapter.WholeToolRefuser).
func (Opencode) WholeToolUnsupported(adapter.Env) error { return errSwitchingStopped() }

// Artifacts declares nothing: no store is declared for a location kae has not
// measured, so no operation can read or write opencode's credentials.
func (Opencode) Artifacts(context.Context, adapter.Env) ([]artifact.Spec, error) {
	return nil, errSwitchingStopped()
}

// Detect reports whether the binary is installed, with the refusal.
func (Opencode) Detect(_ context.Context, env adapter.Env) (adapter.Info, error) {
	info := adapter.Info{Tool: constants.ToolOpencode}
	if _, err := env.LookPath("opencode"); err == nil {
		info.BinaryPresent = true
	}
	return info, errSwitchingStopped()
}

// Identity reads the ChatGPT-subscription login from auth.json's /openai entry
// when a caller asks for an identity before reaching the refusal. It prefers the
// human-readable email in the access token's OpenAI profile claim and falls
// back to the opaque `accountId` (a UUID) only when the token carries no email.
// Only the openai entry is consulted — API-key providers belong to env mode.
func (o Opencode) Identity(_ context.Context, env adapter.Env) (string, error) {
	path := authJSONPath(env)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", l10n.Errorf("read %s: %w", path, err)
	}
	var doc struct {
		Openai struct {
			Access    string `json:"access"`
			AccountID string `json:"accountId"`
		} `json:"openai"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", l10n.Errorf("parse %s: %w", path, patch.RedactParseError(err))
	}
	if email := openaiProfileEmail(doc.Openai.Access); email != "" {
		return email, nil
	}
	if doc.Openai.AccountID != "" {
		return doc.Openai.AccountID, nil
	}
	return "", l10n.Errorf("no openai email claim or accountId in %s", path)
}

// openaiProfileEmail decodes the access token (a JWT) and returns the email in
// its `https://api.openai.com/profile` claim, or "". Best-effort for
// account-name defaulting; an unparseable token yields "" so the caller falls
// back to accountId. The signature is never verified (identity reads only
// already-trusted live state; the shared decoder is internal/jwt).
func openaiProfileEmail(token string) string {
	payload, ok := jwt.Payload(token)
	if !ok {
		return ""
	}
	var claims struct {
		Profile struct {
			Email string `json:"email"`
		} `json:"https://api.openai.com/profile"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return claims.Profile.Email
}

// Freshness reads the /openai sub-value {type, refresh, access, expires}.
func (Opencode) Freshness(payload []byte) freshness.Info {
	obj, ok := freshness.DecodeObject(payload)
	if !ok {
		return freshness.Info{}
	}
	return freshness.Info{
		Known:      true,
		ExpiresAt:  freshness.EpochToTime(freshness.NumberFrom(obj["expires"])),
		HasRefresh: freshness.NonEmptyString(obj["refresh"]),
	}
}

// Doctor warns rather than errors: the refusal is the tool's state, not a fault
// to fix, and it must not fail `kae doctor` for the default config
// (docs/CLI.md § Exit Codes).
func (Opencode) Doctor(context.Context, adapter.Env) []adapter.Check {
	return []adapter.Check{{
		Tool: constants.ToolOpencode, Code: constants.CheckUnsupported,
		Status: constants.StatusWarn, Message: l10n.Of(errSwitchingStopped()),
	}}
}
