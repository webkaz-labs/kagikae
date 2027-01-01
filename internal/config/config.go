// Package config parses and validates kagikae's TOML configuration.
package config

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// SupportedVersion is the highest config schema this build understands.
const SupportedVersion = 1

// DefaultBackupKeep is the default backup retention count.
const DefaultBackupKeep = 30

// DefaultPreservationMaxBytes bounds stored preservation payload bytes.
const DefaultPreservationMaxBytes int64 = 10 * 1024 * 1024

var nameRE = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

// ValidName reports whether s is a safe account/profile name.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// ValidFileName reports whether s is a safe bare file name: the same
// character set as ValidName (which already excludes path separators) minus
// the directory self-references the regexp would let through.
func ValidFileName(s string) bool { return ValidName(s) && s != "." && s != ".." }

// knobNameRE bounds a companion knob name (a config.toml key, secret-ref
// segment, env var, or git-config field). It mirrors companion.ValidKnobName;
// the check is duplicated here to keep config free of a companion import.
var knobNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// validKnobName reports whether name is a safe companion knob name.
func validKnobName(name string) bool { return knobNameRE.MatchString(name) }

// ValidPinPlugin reports whether an ID consists of a plugin and marketplace name.
func ValidPinPlugin(id string) bool {
	plugin, marketplace, found := strings.Cut(id, "@")
	return found && ValidFileName(plugin) && ValidFileName(marketplace)
}

// MaxPinPluginsRevision is the highest policy revision JSON clients can represent exactly.
const MaxPinPluginsRevision int64 = 1<<53 - 1

// PinPlugins returns the effective opt-in policy.
func (c *Config) PinPlugins() (constants.PinPluginMode, string) {
	if c.PinPluginsMode == "" || c.PinPluginsMode == constants.PinPluginsOff {
		return constants.PinPluginsOff, ""
	}
	return c.PinPluginsMode, c.PinPluginID
}

// Config is the parsed user policy.
type Config struct {
	PinPluginsMode                  constants.PinPluginMode `toml:"pin_plugins_mode,omitempty"`
	PinPluginsRevision              int64                   `toml:"pin_plugins_revision,omitempty"`
	PinPluginID                     string                  `toml:"pin_plugin,omitempty"`
	Version                         int                     `toml:"version"`
	AutomaticLoginMaintenance       *bool                   `toml:"automatic_login_maintenance"`
	ClaudeOrdinaryLoginObservation  bool                    `toml:"claude_ordinary_login_observation,omitempty"`
	ClaudeAutomaticLoginMaintenance *bool                   `toml:"claude_automatic_login_maintenance"`
	DefaultProfile                  string                  `toml:"default_profile"`
	Security                        Security                `toml:"security"`
	Tools                           map[string]Tool         `toml:"tools"`
	Profiles                        map[string]Profile      `toml:"profiles"`
	Browser                         *Browser                `toml:"browser,omitempty"`
}

// Security holds the secret backend and retention policy.
type Security struct {
	SecretBackend        string `toml:"secret_backend"`
	BackupKeep           int    `toml:"backup_keep"`
	PreservationMaxBytes int64  `toml:"preservation_max_bytes"`
}

// Tool holds per-tool settings. Pointers distinguish "unset" from "false".
type Tool struct {
	Enabled *bool `toml:"enabled"`
	// SharedDenylistExtra adds file names to the per-directory shared bind's
	// denylist (kae pin -s), on top of the hard-coded credential list.
	SharedDenylistExtra []string `toml:"shared_denylist_extra"`
	// IsolatedSharedItems opts file names into a per-directory isolated bind
	// (kae pin -i), which shares nothing from the real home by default.
	IsolatedSharedItems []string `toml:"isolated_shared_items"`
	// Driver, when set to constants.DriverValueFile, is the persisted, explicit
	// opt-in counterpart to the KAE_CLAUDE_DRIVER env var (claude only). It
	// forces the file-patch driver even on darwin. The env var takes
	// precedence; see App env plumbing and docs/ADAPTERS.md.
	Driver           string   `toml:"driver"`
	HeadlessResume   string   `toml:"headless_resume,omitempty"`
	HeadlessPairs    []string `toml:"headless_pairs,omitempty"`
	HeadlessThread   string   `toml:"headless_thread,omitempty"`
	TerminalLocal    string   `toml:"terminal_local"`
	TerminalLocalEnv []string `toml:"terminal_local_env"`
}

// Profile bundles per-tool accounts under one name.
type Profile struct {
	Label    string            `toml:"label"`
	Accounts map[string]string `toml:"accounts"`
	// Companions binds auth-lockstep targets (git, gh, cloud CLIs) to this
	// profile: companion id -> knob data. Non-secret knobs (git email/name,
	// config-dir paths) hold their value here; secret knobs (tokens) hold an
	// empty marker and their value lives in the secret backend. Additive since
	// schema 1; old kae tolerates it as an unknown key. See internal/companion
	// and docs/DATA-MODEL.md.
	Companions map[string]CompanionData `toml:"companions"`
}

// CompanionData maps a companion's knob names to values. An empty value marks a
// secret knob whose value lives in the secret backend (kae companion add stores
// it there); a non-empty value is a plaintext knob (git identity field, config
// path) carried inline. Per-knob meaning is defined by the companion Spec.
type CompanionData map[string]string

// Default returns the built-in policy used when no config file exists.
func Default() *Config {
	return &Config{
		Version:  SupportedVersion,
		Security: Security{SecretBackend: secret.BackendAuto, BackupKeep: DefaultBackupKeep, PreservationMaxBytes: DefaultPreservationMaxBytes},
		Tools:    map[string]Tool{},
		Profiles: map[string]Profile{},
	}
}

// Load reads the config file. A missing file yields defaults without error.
// The returned warnings cover unknown keys and soft issues.
func Load(path string) (*Config, []l10n.Msg, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Default(), nil, nil
	}
	if err != nil {
		return nil, nil, l10n.Errorf("read config: %w", err)
	}
	return Decode(data)
}

// Decode validates a configuration before it is published.
func Decode(data []byte) (*Config, []l10n.Msg, error) {
	cfg := Default()
	meta, err := toml.Decode(string(data), cfg)
	if err != nil {
		return nil, nil, l10n.Errorf("parse config: %w", patch.RedactTOMLError(err))
	}
	if err := validateBrowserKeySpelling(meta); err != nil {
		return nil, nil, err
	}
	var warnings []l10n.Msg
	for _, key := range meta.Undecoded() {
		if len(key) > 0 && strings.EqualFold(key[0], "browser") {
			return nil, warnings, l10n.Errorf("unknown key in [browser]; check profiles, directory and accounts")
		}
		if len(key) > 0 {
			if repl, removed := renamedToolKeys[key[len(key)-1]]; removed {
				if repl != "" {
					return nil, warnings, l10n.Errorf(
						"config key %q was renamed to %q in v0.8.0 (pre-1.0 hard break; rename it)", key.String(), repl,
					)
				}
				return nil, warnings, l10n.Errorf(
					"config key %q was removed in v0.8.0; to bind directories instead, run: kae pin -s|-i", key.String(),
				)
			}
		}
		warnings = append(warnings, l10n.Msgf("unknown config key %q ignored", key.String()))
	}
	warnings = append(warnings, stripRemovedTools(cfg)...)
	if err := cfg.validate(); err != nil {
		return nil, warnings, err
	}
	return cfg, warnings, nil
}

func (c *Config) validate() error {
	if c.PinPluginsRevision < 0 || c.PinPluginsRevision > MaxPinPluginsRevision {
		return l10n.Errorf("pin_plugins_revision must be between 0 and %d", MaxPinPluginsRevision)
	}
	if c.PinPluginsMode != "" {
		if _, ok := constants.Parse[constants.PinPluginMode](string(c.PinPluginsMode)); !ok {
			return l10n.Errorf("pin_plugins_mode must be off, ask, or auto")
		}
	}
	mode, plugin := c.PinPlugins()
	if mode != constants.PinPluginsOff && !ValidPinPlugin(plugin) {
		return l10n.Errorf("pin_plugin must be a valid plugin@marketplace")
	}
	if c.Version > SupportedVersion {
		return l10n.Errorf("config version %d is newer than supported %d", c.Version, SupportedVersion)
	}
	if c.Security.PreservationMaxBytes < 1 {
		return l10n.Errorf("security.preservation_max_bytes must be >= 1")
	}
	if c.Security.BackupKeep < 1 {
		return l10n.Errorf("security.backup_keep must be >= 1")
	}
	for tool, settings := range c.Tools {
		if !constants.IsTool(tool) {
			return l10n.Errorf("unknown tool %q in [tools]", tool)
		}
		for _, item := range settings.SharedDenylistExtra {
			if !ValidFileName(item) {
				return l10n.Errorf("tools.%s.shared_denylist_extra item %q is not a bare file name", tool, item)
			}
			if _, refused := constants.PrivateBindKind(item); refused {
				return l10n.Errorf("tools.%s.shared_denylist_extra: %q is already on the hard-coded denylist", tool, item)
			}
		}
		for _, item := range settings.IsolatedSharedItems {
			if !ValidFileName(item) {
				return l10n.Errorf("tools.%s.isolated_shared_items item %q is not a bare file name", tool, item)
			}
			if kind, refused := constants.PrivateBindKind(item); refused {
				return l10n.Errorf(
					"tools.%s.isolated_shared_items must not share the %s %q; remove it — kae keeps that file "+
						"private to the directory so it can be a different account than the real home",
					tool, privateBindKindMessage(kind), item,
				)
			}
		}
		if !settings.validHeadless(tool) {
			return l10n.Errorf("invalid headless resume settings for tools.%s", tool)
		}
		if settings.Driver != "" {
			if tool != constants.ToolClaude {
				return l10n.Errorf("tools.%s.driver is only valid for claude", tool)
			}
			if settings.Driver != constants.DriverValueFile {
				return l10n.Errorf("tools.claude.driver %q is invalid (only %q is supported)", settings.Driver, constants.DriverValueFile)
			}
		}
		if settings.TerminalLocal != "" || len(settings.TerminalLocalEnv) != 0 {
			if tool != constants.ToolCodex {
				return l10n.Errorf("tools.%s terminal-local settings are only valid for codex", tool)
			}
			switch settings.TerminalLocal {
			case "", constants.CodexTerminalAuto, constants.CodexTerminalAlways, constants.CodexTerminalNever:
			default:
				return l10n.Errorf("tools.codex.terminal_local must be auto, always or never")
			}
			for _, name := range settings.TerminalLocalEnv {
				if !envprofile.ValidCodexTerminalEnvName(name) {
					return l10n.Errorf("tools.codex.terminal_local_env must contain permitted environment variable names")
				}
			}
		}
	}
	for name, profile := range c.Profiles {
		if !ValidName(name) {
			return l10n.Errorf("invalid profile name %q", name)
		}
		for tool, account := range profile.Accounts {
			if !constants.IsTool(tool) {
				return l10n.Errorf("profile %q maps unknown tool %q", name, tool)
			}
			if !ValidName(account) {
				return l10n.Errorf("profile %q maps tool %q to invalid account name %q", name, tool, account)
			}
		}
		for id, data := range profile.Companions {
			if !constants.IsCompanion(id) {
				return l10n.Errorf("profile %q maps unknown companion %q", name, id)
			}
			for knob, value := range data {
				if !validKnobName(knob) {
					return l10n.Errorf("profile %q companion %q has invalid knob name %q", name, id, knob)
				}
				if strings.ContainsAny(value, "\n\x00") {
					return l10n.Errorf("profile %q companion %q knob %q value has a newline or NUL", name, id, knob)
				}
			}
		}
	}
	if c.DefaultProfile != "" {
		if _, ok := c.Profiles[c.DefaultProfile]; !ok {
			return l10n.Errorf("default_profile %q is not defined under [profiles]", c.DefaultProfile)
		}
	}
	return c.Browser.validate()
}

// privateBindKindMessage carries a constants.PrivateBindKind as a message, so a
// Japanese line names the kind in Japanese; its English text is the kind itself.
// A kind not listed here is inserted verbatim.
func privateBindKindMessage(kind string) any {
	switch kind {
	case "auth credential":
		return l10n.Msgf("auth credential")
	case "identity cache":
		return l10n.Msgf("identity cache")
	}
	return kind
}

// renamedToolKeys maps per-tool config keys removed in v0.8.0 to their
// replacement (empty = removed outright). Old configs error at load naming the
// new key — a pre-1.0 hard break with no silent acceptance
// (docs/DATA-MODEL.md § Config Schema).
var renamedToolKeys = map[string]string{
	"bond_denylist_extra":  "shared_denylist_extra",
	"pin_shared_items":     "isolated_shared_items",
	"overlay_extra_shared": "", // overlay mode removed
	"overlay_mode_enabled": "", // overlay mode removed
	"home_mode_enabled":    "", // home mode removed
}

// Both fields above refuse the same set, and that set is
// constants.PrivateBindItems — one literal, shared with the shared bind that
// actually keeps those files private. It used to be two maps here plus a third
// literal in internal/cmd, kept aligned by hand: v0.16.0 added `.claude.json` to
// two of the three and missed the isolated bind, which reopened the gap in the
// mode that promises the most isolation. The two fields refuse it for their own
// reasons — one because the file is *already* denied, the other because sharing it
// back would undo the bind — and neither reason survives the set drifting.

// SharedDenylistExtra returns the user-configured extra items to exclude from
// the per-directory shared bind's symlink sharing (validated at load time).
func (c *Config) SharedDenylistExtra(tool string) []string {
	if t, ok := c.Tools[tool]; ok {
		return t.SharedDenylistExtra
	}
	return nil
}

// IsolatedSharedItems returns the user-configured items to symlink from the
// real home into a per-directory isolated bind (opt-in; validated at load time).
func (c *Config) IsolatedSharedItems(tool string) []string {
	if t, ok := c.Tools[tool]; ok {
		return t.IsolatedSharedItems
	}
	return nil
}

// ToolEnabled reports whether a tool participates in switch all / status.
func (c *Config) ToolEnabled(tool string) bool {
	t, ok := c.Tools[tool]
	if !ok || t.Enabled == nil {
		return true
	}
	return *t.Enabled
}

// stripRemovedTools drops config references to tools kae no longer
// supports with a warning instead of a hard validation error, so configs
// written before a removal keep working (docs/DATA-MODEL.md § Config Schema).
func stripRemovedTools(c *Config) []l10n.Msg {
	var warnings []l10n.Msg
	for tool, successor := range constants.RemovedTools {
		if _, ok := c.Tools[tool]; ok {
			delete(c.Tools, tool)
			warnings = append(warnings,
				l10n.Msgf("[tools.%s] ignored: %s was removed; use %s instead", tool, tool, successor))
		}
		for name, profile := range c.Profiles {
			if _, ok := profile.Accounts[tool]; ok {
				delete(profile.Accounts, tool)
				warnings = append(warnings,
					l10n.Msgf("profiles.%s.accounts.%s ignored: %s was removed; use %s instead", name, tool, tool, successor))
			}
		}
	}
	return warnings
}

// ProfileNames returns profile names sorted ascending.
func (c *Config) ProfileNames() []string {
	names := make([]string, 0, len(c.Profiles))
	for name := range c.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// MatchProfile returns the profile name whose mapping equals active (for the
// tools the profile maps), or "" when none matches exactly.
func (c *Config) MatchProfile(active map[string]string) string {
	for _, name := range c.ProfileNames() {
		profile := c.Profiles[name]
		if len(profile.Accounts) == 0 {
			continue
		}
		all := true
		for tool, account := range profile.Accounts {
			if active[tool] != account {
				all = false
				break
			}
		}
		if all {
			return name
		}
	}
	return ""
}

// InitialContent is the config.toml written by kae init.
func InitialContent(defaultProfile string) string {
	var b strings.Builder
	b.WriteString("version = 1\n")
	if defaultProfile != "" {
		fmt.Fprintf(&b, "default_profile = %q\n", defaultProfile)
	}
	b.WriteString(`
[security]
# auto | keychain | libsecret | file (file stores plaintext; explicit opt-in)
secret_backend = "auto"
backup_keep = 30
# Logical credential payload bytes; backend overhead is additional.
preservation_max_bytes = 10485760

[tools.claude]
enabled = true

[tools.codex]
enabled = true

[tools.agy]
enabled = true

[tools.opencode]
enabled = true

[tools.cursor]
enabled = true

[tools.copilot]
enabled = true

# Profiles bundle per-tool accounts:
#
# [profiles.main]
# label = "Main"
# [profiles.main.accounts]
# claude = "main"
# codex = "main"
#
# [profiles.side]
# label = "Side"
# [profiles.side.accounts]
# claude = "side"
# codex = "side"
`)
	return b.String()
}
