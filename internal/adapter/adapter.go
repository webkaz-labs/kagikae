// Package adapter defines the per-tool boundary. Adapters declare which auth
// artifacts a tool has on the current platform and report health checks;
// all IO goes through internal/artifact and lower seams. The normative
// switched/preserved contract is docs/ADAPTERS.md.
package adapter

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// ErrUnsupported means the tool/platform combination has no auth driver;
// callers map it to exit code 5.
var ErrUnsupported = l10n.Errorf("unsupported")

// WholeToolRefuser is implemented by an adapter that refuses its tool as a
// whole on this platform or by policy, as opposed to a setting the user can
// change (a codex store, a claude driver override). WholeToolUnsupported does no
// IO and returns an error wrapping ErrUnsupported, or nil. A profile-wide
// operation drops such a tool with a warning and applies the rest; naming the
// tool still exits 5 (docs/CLI.md § Exit Codes). docs/ARCHITECTURE.md §
// Adapter Interface says why this is not inferred from Artifacts.
type WholeToolRefuser interface {
	WholeToolUnsupported(env Env) error
}

// WholeToolRefusal returns ad's whole-tool refusal, or nil when it has none.
func WholeToolRefusal(ad Adapter, env Env) error {
	if r, ok := ad.(WholeToolRefuser); ok {
		return r.WholeToolUnsupported(env)
	}
	return nil
}

// SwitchingStopped reports whether tool's adapter refuses it as a whole whatever
// the platform, so no kae command captures, restores or logs it in. The question
// is asked as darwin because cursor's refusal is a platform one (off macOS); the
// policy refusals (opencode, agy) hold there too. An unknown tool is not stopped.
func SwitchingStopped(tool string) bool {
	ad, err := ForTool(tool)
	return err == nil && WholeToolRefusal(ad, Env{GOOS: "darwin"}) != nil
}

// Env is the injected view of the live environment.
type Env struct {
	GOOS   string
	Home   string
	Getenv func(string) string
	// Username is the OS account name, which kae uses where $USER is absent or
	// empty (claude's keychain account; claude itself does not fall back to it).
	// Reading it from the environment view instead of os/user keeps adapters
	// injectable; empty is allowed and each adapter decides what to do with it.
	Username string
	// UserSupplied reports that kae was started with $USER absent or empty and
	// set it to Username for itself and its children (cmd's supplyUser). A tool
	// started from the same place without kae does not have that value.
	UserSupplied bool
	// LookupEnv reports a variable's value together with whether it is set at
	// all, for the rare case where an explicitly empty value means something
	// different from an absent one (claude's CLAUDE_SECURESTORAGE_CONFIG_DIR
	// set to "" disables its keychain namespacing, while unset does not).
	// Optional: use Env.IsSet, which degrades to Getenv when this is nil.
	LookupEnv func(string) (string, bool)
	LookPath  func(string) (string, error)
	// WorkDir is the command's working directory, resolved once at its entry,
	// for a program an adapter runs that reads it. "" is refused by the runner.
	WorkDir string
	// Proc runs the programs of the call sites that have moved onto proc.Runner
	// (today the secret backends, through cmd's secretBackend, and Keychain);
	// unmoved call sites still use runner.Default. Production sets
	// runner.ProcLocal; a nil Proc makes the call site refuse with a named error
	// (secret.ErrNoRunner, keychain.ErrNoRunner) and never falls back to a default
	// runner.
	Proc proc.Runner
}

// Keychain is the security CLI run through Env.Proc. A nil Proc gives a
// Keychain that refuses with keychain.ErrNoRunner.
func (e Env) Keychain() keychain.Keychain { return keychain.Keychain{Run: e.Proc} }

// IsSet reports whether key is present in the environment, including when its
// value is the empty string. Without an injected LookupEnv it degrades to a
// non-empty test, which cannot see an explicitly-emptied variable — so an
// adapter that refuses on IsSet stays correct in the common case and merely
// under-refuses in a test env that did not inject one.
//
// Subject to the same global-scope masking as Getenv (cmd.applyGlobalScope hides
// kae-managed isolation and credential values), and it has to be: kae sets a
// credential variable itself now, so "every variable reached through IsSet is
// user-set by definition" — the grounds on which this seam was left unmasked — is
// no longer true. A masked key reads as **absent** rather than empty, because empty
// is a meaningful value for at least one of them (claude refuses it).
func (e Env) IsSet(key string) bool {
	if e.LookupEnv != nil {
		_, ok := e.LookupEnv(key)
		return ok
	}
	return e.Getenv(key) != ""
}

// Info is the result of detecting a tool's live state.
type Info struct {
	Tool          string
	Driver        string
	BinaryPresent bool
	AuthPresent   bool
	Warnings      []l10n.Msg
}

// Check is one doctor finding.
type Check struct {
	Tool    string                `json:"tool"`
	Code    constants.CheckCode   `json:"code"`
	Status  constants.CheckStatus `json:"status"`
	Message l10n.Msg              `json:"message"`
	// ReloginCommand is the re-login that clears the finding, as an argument
	// vector (docs/CLI.md § Recovery guidance).
	ReloginCommand []string `json:"relogin_command,omitempty"`
}

// Adapter is implemented once per tool.
type Adapter interface {
	ID() string
	// Binary is the tool's CLI executable name. It usually equals ID(), but
	// not always (cursor's id is "cursor", its binary is "cursor-agent"); it
	// is the single source of truth for LookPath probes, the login command,
	// and the generated mise run tasks.
	Binary() string
	// Detect inspects the live environment: binary, driver, auth presence.
	Detect(ctx context.Context, env Env) (Info, error)
	// Artifacts returns the auth artifact specs for this platform, or
	// ErrUnsupported / artifact.ErrUnsafe-wrapped refusals.
	Artifacts(ctx context.Context, env Env) ([]artifact.Spec, error)
	// Doctor returns adapter-specific health checks.
	Doctor(ctx context.Context, env Env) []Check
	// VerifiedVersion is the upstream release kae's behaviour assumptions for
	// this tool were last verified against, so doctor can say when the installed
	// tool has moved past it (docs/VALIDATION.md § "Upstream Behaviour
	// Assumptions"). kae depends on undocumented upstream layout *and*
	// behaviour, and a behaviour-only change passes every structure guard, so the
	// version is the only signal available offline. It is a method of Adapter
	// rather than an optional interface because every tool owes one — unlike
	// Fresher/Identifier this is not capability-dependent.
	//
	// "" means "no usable signal": doctor skips the tool. Only a tool whose
	// version scheme the comparison cannot read may return it (cursor's date
	// versions), and the reason belongs in that adapter's doc comment.
	VerifiedVersion() string
	// VerifiedOn is the date (YYYY-MM-DD) those assumptions were last checked,
	// which is the half VerifiedVersion cannot supply: a user who never upgrades
	// the tool gets no version signal at all, and an assumption nobody has looked
	// at in months is stale whether or not the tool moved. Unlike the version it
	// is never empty — cursor has no usable version signal but still has a date,
	// which is exactly why the two are separate.
	VerifiedOn() string
}

// Identifier is implemented by adapters that can read the live login identity
// (an email address or account handle) so `kae add <tool>` with no account name
// can derive a default. The returned identity is raw — the caller sanitizes it
// into an account name. Every current tool adapter implements it; one without it
// would require an explicit account name (the cmd path is capability-based, not
// per-tool). A detection failure (logged out, unreadable) returns an error so
// the caller names the explicit form rather than silently falling back.
type Identifier interface {
	Identity(ctx context.Context, env Env) (string, error)
}

// OtherLoginsHolder is implemented by a tool whose credential payload can carry
// a second saved login beside the one it names (codex's other_sessions). A
// whole-file switch would move that login away or in, which kae does not model,
// so cmd refuses to switch from or to such a payload, to capture it, and to
// recapture it, all by this one predicate (docs/CLI.md § kae use Semantics). A
// payload the adapter cannot read holds none.
type OtherLoginsHolder interface {
	HoldsOtherLogins(payload []byte) bool
}

// Fresher is implemented by adapters whose switched credential carries a
// readable expiry / refresh-token (claude/codex/opencode/cursor). It turns a
// captured payload into a freshness.Info using the primitives in
// internal/freshness, so per-tool credential knowledge lives on the adapter
// (the registry), not in a central switch. cmd dispatches to it for the
// switch-time stale warning and doctor credential-health; a tool with no
// Fresher (the copilot pointer) is treated as not-datable (Known=false).
type Fresher interface {
	Freshness(payload []byte) freshness.Info
}

// UsageHome is implemented by adapters that can point at the directory that
// holds the tool's subscription-window record (written by the tool, or for
// claude by a user's statusline script). It is the live home for
// this environment (CLAUDE_CONFIG_DIR / CODEX_HOME, or the tool's default).
type UsageHome interface {
	UsageHome(env Env) string
}

// LocalUsage reads subscription windows the tool has already written under
// home. ok is false when that directory has nothing kae can parse. It does
// not use the network and does not read the credential.
type LocalUsage interface {
	LocalUsage(home string) (usagelimit.Reading, bool)
}

// UsageCreator is implemented by a tool whose local usage record names the
// account that created it (codex). If wantCreator requests it for a reading,
// LocalUsageWithCreator returns the creator from the same open record as the
// reading. A nil key means no creator was requested or available. Compare the
// opaque key with ResidentHolder.CredentialAccount's using Same. cmd uses it
// only to veto a shared home's reading (docs/CLI.md § Subscription windows in listings).
type UsageCreator interface {
	LocalUsageWithCreator(home string, wantCreator func(usagelimit.Reading) bool) (usagelimit.Reading, *ResidentAccount, bool)
}

// UsageProber builds a read of the subscription windows from a captured
// credential payload, for an account whose tool home has no local record.
// ProbeUsage returns ok=false when the payload has no unexpired access token.
// The caller enforces the destination host; an adapter must not put the token
// anywhere but the Authorization header.
type UsageProber interface {
	ProbeUsage(payload []byte, now time.Time) (*http.Request, bool)
	ParseUsageBody(body []byte, now time.Time) (usagelimit.Reading, bool)
}

var registry = map[string]Adapter{}

// Register installs an adapter; called from tool packages' init via Install.
func Register(a Adapter) { registry[a.ID()] = a }

// ForTool returns the adapter for a tool id.
func ForTool(id string) (Adapter, error) {
	a, ok := registry[id]
	if !ok {
		return nil, l10n.Errorf("no adapter for tool %q", id)
	}
	return a, nil
}

// BinaryCheck is a shared doctor helper for upstream CLI presence.
func BinaryCheck(env Env, tool, binary string) Check {
	if _, err := env.LookPath(binary); err != nil {
		return Check{
			Tool: tool, Code: constants.CheckBinaryPresent, Status: constants.StatusWarn,
			Message: l10n.Msgf("%s not found in PATH", binary),
		}
	}
	return Check{
		Tool: tool, Code: constants.CheckBinaryPresent, Status: constants.StatusOK,
		Message: l10n.Msgf("%s found in PATH", binary),
	}
}

// FileModeCheck warns when a live credential file is group/world readable.
// ok=false means no finding: a missing file, or windows, where POSIX
// permission bits are meaningless.
func FileModeCheck(env Env, tool, path string) (Check, bool) {
	if env.GOOS == "windows" {
		return Check{}, false
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0o077 == 0 {
		return Check{}, false
	}
	return Check{
		Tool: tool, Code: constants.CheckFileMode, Status: constants.StatusWarn,
		Message: l10n.Msgf("%s is group/world readable; expected 0600", path),
	}, true
}

// DisplayPath shows path with home abbreviated to ~, the form every human
// report uses for a path under the home directory.
func DisplayPath(home, path string) string {
	if home != "" && path == home {
		return "~"
	}
	if home != "" && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}

// EnvConflictWarning is the message for one environment variable that overrides
// the subscription login kae switches. Detect reports it in Info.Warnings and
// Doctor in a Check, so the wording lives here instead of once per surface.
func EnvConflictWarning(name string) l10n.Msg {
	return l10n.Msgf("%s is set and overrides the switched login", name)
}

// EnvConflictWarnings returns one EnvConflictWarning per set variable, for an
// adapter's Detect.
func EnvConflictWarnings(env Env, vars []string) []l10n.Msg {
	warnings := []l10n.Msg{}
	for _, name := range vars {
		if env.Getenv(name) != "" {
			warnings = append(warnings, EnvConflictWarning(name))
		}
	}
	return warnings
}

// IsRelativeEnv reports whether a path variable is set to a relative value —
// the case where kae and the tool resolve one variable against two different
// working directories and therefore two different files. Every tool measured so
// far uses such a variable verbatim, without the absolute-path check the XDG spec
// asks for, so the divergence is real and the adapter's job is to warn about it
// (docs/ADAPTERS.md; the per-variable wording stays with the adapter because the
// consequence differs per tool).
func IsRelativeEnv(env Env, name string) bool {
	value := env.Getenv(name)
	return value != "" && !filepath.IsAbs(value)
}

// RelativeEnvWarning is the Detect/Doctor payload for a path variable set to a
// relative value: the caller's message, or nothing. Four adapters need it and
// the *messages* must stay per-tool — the divergence differs (copilot and
// opencode read a different file, claude keeps the same keychain item, codex
// moves its keyring account too) — but the predicate and the one-or-none shape
// are the same everywhere, and both of a tool's surfaces must read the same one
// or they drift.
func RelativeEnvWarning(env Env, name string, message l10n.Msg) []l10n.Msg {
	if IsRelativeEnv(env, name) {
		return []l10n.Msg{message}
	}
	return nil
}

// EnvConflictChecksFrom wraps already-built warnings as env_conflict checks, so
// the Doctor half of an environment warning is assembled in one place. Adapters
// whose warning is not a per-variable "overrides the login" message (a relative
// path variable, a store the tool may bypass) reach it directly with their own
// text; EnvConflictChecks is the same thing for a plain variable list.
func EnvConflictChecksFrom(tool string, warnings []l10n.Msg) []Check {
	checks := make([]Check, 0, len(warnings))
	for _, warning := range warnings {
		checks = append(checks, Check{
			Tool: tool, Code: constants.CheckEnvConflict,
			Status: constants.StatusWarn, Message: warning,
		})
	}
	return checks
}

// EnvConflictChecks warns for each set environment variable that overrides
// the subscription login kae switches.
func EnvConflictChecks(env Env, tool string, vars []string) []Check {
	return EnvConflictChecksFrom(tool, EnvConflictWarnings(env, vars))
}
