// Package paths resolves kagikae's XDG directory layout. kagikae is
// XDG-compliant on every platform, including macOS (see docs/DATA-MODEL.md).
package paths

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
)

// Paths holds the resolved kagikae base directories.
type Paths struct {
	MiseDir string // global mise config directory; empty uses the XDG sibling

	ConfigDir  string // $XDG_CONFIG_HOME/kagikae
	DataDir    string // $XDG_DATA_HOME/kagikae
	StateDir   string // $XDG_STATE_HOME/kagikae
	RuntimeDir string // $XDG_RUNTIME_DIR/kagikae, or StateDir fallback
}

// Resolve builds Paths from environment lookups and the home directory.
// XDG values must be absolute paths per the XDG spec; relative values are
// ignored and the default is used instead.
func Resolve(getenv func(string) string, home string) Paths {
	dir := func(envKey, def string) string {
		if v := getenv(envKey); v != "" && filepath.IsAbs(v) {
			return filepath.Join(v, "kagikae")
		}
		return filepath.Join(home, def, "kagikae")
	}
	p := Paths{
		ConfigDir: dir("XDG_CONFIG_HOME", ".config"),
		DataDir:   XDGDataHome(getenv, home, "kagikae"),
		StateDir:  dir("XDG_STATE_HOME", filepath.Join(".local", "state")),
	}
	if v := getenv("XDG_RUNTIME_DIR"); v != "" && filepath.IsAbs(v) {
		p.RuntimeDir = filepath.Join(v, "kagikae")
	} else {
		p.RuntimeDir = p.StateDir
	}
	p.MiseDir = getenv("MISE_CONFIG_DIR")
	return p
}

// XDGDataHome resolves $XDG_DATA_HOME/<app> with the same spec rule as
// Resolve: a relative value is ignored and the default is used instead.
// Adapters use it for tools that keep state under the XDG data home.
func XDGDataHome(getenv func(string) string, home, app string) string {
	if v := getenv("XDG_DATA_HOME"); v != "" && filepath.IsAbs(v) {
		return filepath.Join(v, app)
	}
	return filepath.Join(home, ".local", "share", app)
}

// XDGConfigHome resolves $XDG_CONFIG_HOME/<app> with the same spec rule as
// Resolve and XDGDataHome: a relative value is ignored and the default is used
// instead. An empty app returns the bare config home.
func XDGConfigHome(getenv func(string) string, home, app string) string {
	if v := getenv("XDG_CONFIG_HOME"); v != "" && filepath.IsAbs(v) {
		return filepath.Join(v, app)
	}
	return filepath.Join(home, ".config", app)
}

// ConfigFile returns the config.toml path.
func (p Paths) ConfigFile() string { return filepath.Join(p.ConfigDir, "config.toml") }

// AccountDir returns the metadata directory for one captured account.
func (p Paths) AccountDir(tool, account string) string {
	return filepath.Join(p.DataDir, "accounts", tool, account)
}

// AccountsDir returns the root of all account snapshots.
func (p Paths) AccountsDir() string { return filepath.Join(p.DataDir, "accounts") }

// SecretsDir returns the opt-in file-backend secret root.
func (p Paths) SecretsDir() string { return filepath.Join(p.DataDir, "secrets") }

// EnvProfileDir returns the metadata directory for one env profile.
func (p Paths) EnvProfileDir(tool, account string) string {
	return filepath.Join(p.DataDir, "env", tool, account)
}

// EnvProfilesDir returns the root of all env profiles.
func (p Paths) EnvProfilesDir() string { return filepath.Join(p.DataDir, "env") }

// CompanionDir returns the directory holding one profile's generated companion
// files (the git-config kind's rendered config). Token companions keep nothing
// here — their values live in the secret backend — and config-dir companions
// reference a user-supplied path, so only file-generating kinds populate it.
func (p Paths) CompanionDir(profile, companionID string) string {
	return filepath.Join(p.CompanionsRoot(), profile, companionID)
}

// CompanionsRoot returns the directory holding every profile's CompanionDir.
func (p Paths) CompanionsRoot() string { return filepath.Join(p.DataDir, "companion") }

// CompanionConfigFile returns the path of a companion's generated config file
// (git-config kind) under its CompanionDir.
func (p Paths) CompanionConfigFile(profile, companionID string) string {
	return filepath.Join(p.CompanionDir(profile, companionID), "config")
}

// StateFile returns the state.json path.
func (p Paths) StateFile() string { return filepath.Join(p.StateDir, "state.json") }

// UsageCacheFile is the per-account subscription-window cache. It holds
// percents and reset times, never a credential. Listings read a tool's own
// local record first and use this file only for an account that record does
// not currently describe.
func (p Paths) UsageCacheFile() string { return filepath.Join(p.StateDir, "usage-cache.json") }

// CodexLoginChangeFile records when kae last changed the login of the user's own
// Codex home. It holds a time, never a credential.
func (p Paths) CodexLoginChangeFile() string {
	return filepath.Join(p.StateDir, "codex-login-change.json")
}

// ManagedCodexUsageFile holds the watch's latest account-scoped quota receipts.
func (p Paths) ManagedCodexUsageFile() string {
	return filepath.Join(p.StateDir, "managed-codex-usage.json")
}

// InstallationsDir contains direct-install receipts and retained removal records.
func (p Paths) InstallationsDir() string { return filepath.Join(p.StateDir, "installations") }

// BackupsDir returns the backup metadata directory.
func (p Paths) BackupsDir() string { return filepath.Join(p.StateDir, "backups") }

// PreservationsDir returns the original-store credential preservation metadata directory.
func (p Paths) PreservationsDir() string { return filepath.Join(p.StateDir, "preservations") }

// LocksDir returns the per-tool lock directory.
func (p Paths) LocksDir() string { return filepath.Join(p.RuntimeDir, "locks") }

// PinID returns the stable short identifier for a bound directory: the first
// 16 hex characters of the SHA-256 hash of the directory's absolute path.
// The 8-byte prefix keeps store paths short while providing adequate
// collision resistance for the number of directories any user would bind.
// absDir must be an absolute path; callers are responsible for resolving it
// with filepath.Abs before calling.
func PinID(absDir string) string {
	sum := sha256.Sum256([]byte(absDir))
	return fmt.Sprintf("%x", sum[:8])
}

// ClaudeRunEntryDirName is the name of ClaudeRunEntryDir under the data
// directory, which a PATH without that directory cannot contain.
const ClaudeRunEntryDirName = "run-entry"

// ClaudeRunEntryDir returns the directory a claude kae run -s puts first on its
// child's PATH: kae's claude entry (docs/CLI.md § kae run Semantics).
func (p Paths) ClaudeRunEntryDir() string { return filepath.Join(p.DataDir, ClaudeRunEntryDirName) }

// IsolationDir returns the root of all per-directory isolation stores
// (the shared and isolated per-directory mechanisms).
func (p Paths) IsolationDir() string { return filepath.Join(p.DataDir, "isolation") }

// AppsDir returns the root of the homes that run on a login copy: those of the
// desktop apps (AppHomeRoot) and of a further Codex (CodexRunHomeRoot). Like
// credstore it is outside IsolationDir: what reads that tree takes a home there for
// one kae selects, whose login may be saved, and a copy must never be.
func (p Paths) AppsDir() string { return filepath.Join(p.DataDir, "apps") }

// AppHomeRoot returns the directory that holds one tool's app homes, which kae app
// makes, one per account.
func (p Paths) AppHomeRoot(tool string) string { return filepath.Join(p.AppsDir(), tool) }

// CodexRunHomeRoot returns the directory that holds, per account, the Codex home of
// kae run while the account's login is in use.
func (p Paths) CodexRunHomeRoot() string { return filepath.Join(p.AppsDir(), "codex-run") }

// CodexSplitRunHomeRoot is CodexRunHomeRoot for the accounts whose conversations are
// kept apart after they were shared.
func (p Paths) CodexSplitRunHomeRoot() string { return filepath.Join(p.AppsDir(), "codex-run-split") }

// CodexIndexHome returns the Codex home without a login on which kae has Codex enter
// conversations into the shared database.
func (p Paths) CodexIndexHome() string { return filepath.Join(p.AppsDir(), "codex-index") }

// Per-directory store segments under isolation/<pinID>/<tool>/. Exported so
// callers that classify a directory by its path (cmd.kaeManagedHomeKind) stay
// in lockstep with SharedDir / IsolatedConfigDir / TreeDir.
const (
	SharedSegment   = "shared"   // per-directory shared (kae pin --shared)
	IsolatedSegment = "isolated" // per-directory isolated (kae pin --isolated)
	TreeSegment     = "tree"     // per-directory tree (kae pin --tree)
	GlobalSegment   = "global"   // global isolated homes (kae use --isolated)
)

// PinDir returns the root of one bound directory's per-directory stores,
// isolation/<pinID>: the parent of every tool's shared/ and isolated/ store.
// Callers walk it to find the stores a directory has actually materialized,
// which is how a superseded store is found without an index of bound
// directories (cmd.dirCredentialStores).
func (p Paths) PinDir(pinID string) string {
	return filepath.Join(p.IsolationDir(), pinID)
}

// PinRecordFile returns isolation/<pinID>/dir, the breadcrumb holding the
// absolute path <pinID> hashes. It is what lets any command enumerate the bound
// directories: the mise fragment that selects a store lives *in* the bound
// directory, so without this nothing outside could name one.
func (p Paths) PinRecordFile(pinID string) string {
	return filepath.Join(p.PinDir(pinID), "dir")
}

// toolIsolDir returns the per-tool isolation root isolation/<pinID>/<tool>
// shared by SharedDir and IsolatedConfigDir.
func (p Paths) toolIsolDir(pinID, tool string) string {
	return filepath.Join(p.PinDir(pinID), tool)
}

// SharedDir returns the config directory for the per-directory shared
// mechanism (account-agnostic). The env-var isolation pointer
// (CLAUDE_CONFIG_DIR etc.) is set to this path on directory entry.
func (p Paths) SharedDir(pinID, tool string) string {
	return filepath.Join(p.toolIsolDir(pinID, tool), SharedSegment)
}

// IsolatedConfigDir returns the config directory (CLAUDE_CONFIG_DIR /
// CODEX_HOME) for one account in the per-directory isolated mechanism. It is
// composed at setup time from opt-in symlinks plus the private credential.
func (p Paths) IsolatedConfigDir(pinID, tool, account string) string {
	return filepath.Join(p.toolIsolDir(pinID, tool), IsolatedSegment, account, "config")
}

// TreeDir returns the config directory for the per-directory tree mechanism: one
// account-agnostic store per pinID×tool that the bound directory's whole tree reads,
// kept across account switches.
func (p Paths) TreeDir(pinID, tool string) string {
	return filepath.Join(p.toolIsolDir(pinID, tool), TreeSegment)
}

// GlobalIsolationDir returns the root of all global-isolated tool homes
// (kae use --isolated): isolation/global. It lives under IsolationDir so the
// kae-managed classifier (cmd.kaeManagedHomeKind) covers both the per-directory
// <pin-id> stores and the global homes from one root.
func (p Paths) GlobalIsolationDir() string {
	return filepath.Join(p.IsolationDir(), GlobalSegment)
}

// GlobalIsolatedHomeDir returns the full per-account private home for one tool
// in global-isolated mode: the directory the kae-owned global mise fragment
// points CLAUDE_CONFIG_DIR / CODEX_HOME at.
func (p Paths) GlobalIsolatedHomeDir(tool, account string) string {
	return filepath.Join(p.GlobalIsolationDir(), tool, account)
}

func (p Paths) ClaudeSharedRunDir(account string) string {
	return filepath.Join(p.GlobalIsolatedHomeDir("claude", account), ".shared-run")
}

// CredStoreDir returns the per-account credential store directory,
// credstore/<tool>/<account>. It is what a bound directory points a tool's
// *credential* variable at (claude's CLAUDE_SECURESTORAGE_CONFIG_DIR), so every
// directory bound to one account shares a single copy of that credential while
// its sessions, settings and identity stay in its own per-directory store.
//
// Deliberately outside IsolationDir, and it is not a tool home. Everything under
// isolation/ is a config dir some tool runs against, which is what
// cmd.kaeManagedHomeKind classifies into shared/isolated/sync; this directory
// holds one credential and is never a CLAUDE_CONFIG_DIR. Putting it there would
// have that classifier treat it as a tool home (or misclassify it, when the
// account name happens to be a mode segment).
func (p Paths) CredStoreDir(tool, account string) string {
	return filepath.Join(p.DataDir, "credstore", tool, account)
}

// CredStoreRoot returns the root of the per-account credential stores, for the
// sweeps that walk them.
func (p Paths) CredStoreRoot() string { return filepath.Join(p.DataDir, "credstore") }

// MiseGlobalFragmentFile returns the shared global completion/isolation fragment
// under MISE_CONFIG_DIR, falling back to the XDG mise directory.
func (p Paths) MiseGlobalFragmentFile() string {
	dir := p.MiseDir
	if dir == "" {
		dir = filepath.Join(filepath.Dir(p.ConfigDir), "mise")
	}
	return filepath.Join(dir, "conf.d", "kagikae.toml")
}
