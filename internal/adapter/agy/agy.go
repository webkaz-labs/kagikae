// Package agy implements the Antigravity CLI adapter.
//
// On macOS, agy stores its credential in the login Keychain under service
// "gemini", account "antigravity" (discovery 2026-06-18; docs/ADAPTERS.md):
// the payload is a single opaque ~686-byte token, captured and applied
// verbatim. The gemini service is shared with the Gemini ecosystem, so kae
// matches by service AND account — only acct=antigravity is agy's — and never
// touches a sibling gemini item. On Linux/WSL headless setups the credential is
// a file under ~/.gemini/antigravity-cli/, so the adapter keeps the file-based
// driver there. agy has no kae-drivable login (GUI/browser OAuth, no
// login/auth/whoami subcommand), so `kae add agy` is --no-login only.
package agy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// KeychainService and KeychainAccount identify agy's macOS Keychain item. The
// account is a fixed literal that disambiguates the shared gemini service
// (discovery 2026-06-18); it is not a per-login opaque id like codex's.
const (
	KeychainService = "gemini"
	KeychainAccount = "antigravity"
)

// noKeychainItemMsg is the logged-out message shared by Detect's warning and
// Doctor's warn check so the two cannot drift.
const noKeychainItemMsg = "no gemini/antigravity keychain item; log in with the Antigravity app first"

// credentialFiles are the file-based credential names observed across agy
// versions (Linux/WSL). All are captured/applied so version changes round-trip.
var credentialFiles = []string{"credentials.enc", "credentials.json", "oauth_creds.json"}

// keyringBypassEnv are the variables agy's keyring-bypass detectors read. agy does
// not treat the keychain as unconditional on macOS — its auth package holds a
// keyring store *and* a file store behind one chooser, which can pick the file — so
// this list exists to warn where kae's keychain switch may not reach the tool.
// Binary-read through 1.2.12; the mechanism, what each build showed and what nothing has
// observed are docs/VALIDATION.md § Upstream Behaviour Assumptions.
//
// Why exactly this set: it is the whole of that chooser kae can see in the
// environment. The container detector reads files, the dbus one returns false on
// darwin without reading the variable its fingerprint row counts, and the WSL pair
// cannot fire on darwin but stays here because the detector set is one upstream
// decision.
//
// kae warns rather than modelling the file store: the fallback file's path is not
// derivable from the binary, so adding a guessed artifact would write where nothing
// reads — the failure this whole class of bug is made of. It is at least none of
// credentialFiles, which have fingerprint rows of their own for that reason.
var keyringBypassEnv = []string{"SSH_TTY", "SSH_CONNECTION", "SSH_CLIENT", "WSL_DISTRO_NAME", "WSL_INTEROP"}

// keyringBypassWarnings returns one warning per set bypass variable, shared by
// Detect and Doctor so the two cannot drift.
func keyringBypassWarnings(env adapter.Env) []l10n.Msg {
	warnings := []l10n.Msg{}
	for _, name := range keyringBypassEnv {
		if env.Getenv(name) != "" {
			warnings = append(warnings, l10n.Msgf("%s is set: agy may bypass the keychain here"+
				" and use a file credential kae does not model, so a switch may not reach the tool", name))
		}
	}
	return warnings
}

type Agy struct{}

func init() { adapter.Register(Agy{}) }

func (Agy) ID() string { return constants.ToolAgy }

func (Agy) Binary() string { return "agy" }

// VerifiedVersion is the Antigravity CLI release last checked by binary inspection.
// Login-gated observations retain their own versions in docs/VALIDATION.md.
func (Agy) VerifiedVersion() string { return "1.2.12" }

// VerifiedOn is when those assumptions were last checked (docs/VALIDATION.md).
func (Agy) VerifiedOn() string { return "2026-10-05" }

// keychainDriver reports whether this platform uses the macOS Keychain item
// (darwin) or the file-based snapshot (Linux/WSL headless).
func keychainDriver(env adapter.Env) bool { return env.GOOS == "darwin" }

func cliDir(env adapter.Env) string {
	return filepath.Join(env.Home, ".gemini", "antigravity-cli")
}

func artifactName(file string) string {
	return strings.ReplaceAll(file, ".", "_")
}

func (Agy) Artifacts(_ context.Context, env adapter.Env) ([]artifact.Spec, error) {
	if keychainDriver(env) {
		// One opaque ~686B token under gemini/antigravity. Pointer "" marks it
		// opaque (the guard is non-empty single-line, no JSON parse);
		// KeychainMatchAccount scopes every read/write/delete to the antigravity
		// account so the shared gemini service's sibling items are never touched.
		return []artifact.Spec{{
			Name:                 "credential",
			Kind:                 constants.KindKeychain,
			Target:               KeychainService,
			Pointer:              "",
			KeychainAccount:      KeychainAccount,
			KeychainMatchAccount: true,
		}}, nil
	}
	specs := make([]artifact.Spec, 0, len(credentialFiles))
	for _, file := range credentialFiles {
		specs = append(specs, artifact.Spec{
			Name:   artifactName(file),
			Kind:   constants.KindFile,
			Target: filepath.Join(cliDir(env), file),
		})
	}
	return specs, nil
}

// googleAccountsPath is the shared Google-account record agy/Antigravity writes
// at login (~/.gemini/google_accounts.json); its "active" field is the
// logged-in Google account email.
func googleAccountsPath(env adapter.Env) string {
	return filepath.Join(env.Home, ".gemini", "google_accounts.json")
}

// Identity reads the active Google account email from
// ~/.gemini/google_accounts.json so `kae add agy` (no name) can default the
// account name and the snapshot records who is logged in. The agy keychain
// token is opaque, so this file is the only identity source on either platform.
// It reflects the Google account active at capture time — kae's keychain switch
// does not rewrite it — which is the same at-capture identity model as the other
// tools (docs/ADAPTERS.md).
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

// authFilePresent reports whether any file-based credential exists.
func authFilePresent(env adapter.Env) bool {
	for _, file := range credentialFiles {
		if _, err := os.Stat(filepath.Join(cliDir(env), file)); err == nil {
			return true
		}
	}
	return false
}

func (a Agy) Detect(ctx context.Context, env adapter.Env) (adapter.Info, error) {
	info := adapter.Info{Tool: constants.ToolAgy, Warnings: []l10n.Msg{}}
	if _, err := env.LookPath("agy"); err == nil {
		info.BinaryPresent = true
	}
	if keychainDriver(env) {
		info.Driver = constants.DriverAgyKeychain
		specs, err := a.Artifacts(ctx, env)
		if err != nil {
			return info, err
		}
		v, err := artifact.ReadLive(ctx, env.Keychain(), specs[0])
		if err != nil {
			return info, err
		}
		info.AuthPresent = v.Present
		if !v.Present {
			info.Warnings = append(info.Warnings, l10n.Msgf(noKeychainItemMsg))
		}
		info.Warnings = append(info.Warnings, keyringBypassWarnings(env)...)
		return info, nil
	}
	info.Driver = constants.DriverAgyFileSnapshot
	info.Warnings = append(info.Warnings, l10n.Msgf("agy adapter on this platform uses file-based credential storage only"))
	info.AuthPresent = authFilePresent(env)
	if !info.AuthPresent {
		if _, err := os.Stat(cliDir(env)); err == nil {
			info.Warnings = append(info.Warnings,
				l10n.Msgf("no credential file found; agy likely uses the OS keyring on this platform, which kae cannot switch yet"))
		}
	}
	return info, nil
}

func (a Agy) Doctor(ctx context.Context, env adapter.Env) []adapter.Check {
	tool := constants.ToolAgy
	checks := []adapter.Check{adapter.BinaryCheck(env, tool, "agy")}
	info, err := a.Detect(ctx, env)
	if keychainDriver(env) {
		switch {
		case err != nil:
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckAuthPresent,
				Status: constants.StatusError, Message: l10n.Of(err),
			})
		case info.AuthPresent:
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckAuthPresent,
				Status: constants.StatusOK, Message: l10n.Msgf("gemini/antigravity keychain item found"),
			})
		default:
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckAuthPresent,
				Status: constants.StatusWarn, Message: l10n.Msgf(noKeychainItemMsg),
			})
		}
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckDriver,
			Status: constants.StatusOK, Message: l10n.Msgf("driver: %s", constants.DriverAgyKeychain),
		})
		checks = append(checks, adapter.EnvConflictChecksFrom(tool, keyringBypassWarnings(env))...)
		return checks
	}
	switch {
	case info.AuthPresent:
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckAuthPresent,
			Status: constants.StatusOK, Message: l10n.Msgf("file-based credential found"),
		})
	default:
		message := l10n.Msgf("no file-based credential under ~/.gemini/antigravity-cli/ (agy has not been set up on this machine)")
		if _, err := os.Stat(cliDir(env)); err == nil {
			message = l10n.Msgf("no file-based credential under ~/.gemini/antigravity-cli/ (agy likely uses the OS keyring, which kae cannot switch on this platform)")
		}
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckAuthPresent,
			Status: constants.StatusWarn, Message: message,
		})
	}
	checks = append(checks, adapter.Check{
		Tool: tool, Code: constants.CheckDriver,
		Status:  constants.StatusWarn,
		Message: l10n.Msgf("driver: %s (file-based; keyring switching unsupported on this platform)", constants.DriverAgyFileSnapshot),
	})
	return checks
}
