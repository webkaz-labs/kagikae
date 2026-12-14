// Package account persists captured-account metadata (account.toml files).
// Metadata never contains secret values; payloads live in the secret backend
// under each artifact's SecretRef.
package account

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// Artifact records where one captured artifact came from and where its
// payload is stored. Present=false means the artifact did not exist live at
// capture time (applying the account removes it).
type Artifact struct {
	Kind    string `toml:"kind"`
	Target  string `toml:"target"`
	Pointer string `toml:"pointer,omitempty"`
	// No keychain account here, deliberately. Which item of a service a payload
	// lives in is the adapter's answer for the environment being *written*, and a
	// snapshot could only ever record the answer for the environment it was captured
	// in — restoring that over the spec's is how a snapshot taken under one
	// CODEX_HOME would write the item of another. So apply has to ignore such a
	// field, which left it recorded and read nowhere: a persisted value whose only
	// rule is "never read me" is a tripwire, and it was removed in v0.16.0. A
	// **backup** record is the opposite case and does carry the account
	// (backup.ArtifactRecord): it restores the item it captured, by identity.
	SecretRef string `toml:"secret_ref"`
	Present   bool   `toml:"present"`
}

// StoreHarvest identifies a harvested login by its access expiry and the
// captured_at the harvest wrote, never by anything derived from a credential
// value (docs/DATA-MODEL.md § Account Snapshot Metadata).
type StoreHarvest struct {
	ExpiresAt   time.Time `toml:"expires_at"`
	HarvestedAt time.Time `toml:"harvested_at"`
}

// Equal reports whether both marks name the same instants.
func (h StoreHarvest) Equal(other StoreHarvest) bool {
	return h.ExpiresAt.Equal(other.ExpiresAt) && h.HarvestedAt.Equal(other.HarvestedAt)
}

// Account is one captured account snapshot's metadata.
type Account struct {
	Version int    `toml:"version"`
	Tool    string `toml:"tool"`
	Name    string `toml:"account"`
	Driver  string `toml:"driver"`
	// Identity is the raw login identity detected at capture (an email or
	// account id), separate from the sanitized account Name. It disambiguates
	// accounts whose identities sanitize to the same name. PII but not a secret
	// (plaintext metadata, like Name; never a token). Empty for pre-v0.8.3
	// snapshots and for a tool with no readable identity (agy) or a detection
	// failure — best-effort, never required. Every tool now
	// exposes an identity (agy via google_accounts.json since v0.8.7), so a blank
	// value means a pre-identity snapshot or a detection failure, not "no source".
	Identity             string `toml:"identity,omitempty"`
	ClaudeIdentityDigest string `toml:"claude_identity_digest,omitempty"`
	// ClaudeStoreHarvest marks a later login a switch harvested from the
	// account's credential store and then refused to copy; while the snapshot
	// still matches it, a switch to the account keeps stopping
	// (docs/CREDENTIAL-RULES.md § Checking the switch target's account store).
	ClaudeStoreHarvest *StoreHarvest       `toml:"claude_store_harvest,omitempty"`
	CapturedAt         time.Time           `toml:"captured_at"`
	Artifacts          map[string]Artifact `toml:"artifacts"`
	// QuotaLineage lists earlier CapturedAt values of this registration, oldest
	// first, whose quota history continues into this capture. Only a capture
	// that proved the same user and organization records it; every other
	// capture starts a new series without it.
	QuotaLineage []time.Time `toml:"quota_lineage,omitempty"`
}

// SecretRef builds the secret-backend key for one account artifact. This is the
// only un-prefixed key namespace, which is how secret.AccountKey tells it apart
// from the backup, companion, and env-profile ones — so a tool name must never
// collide with a secret.NS* constant.
func SecretRef(tool, account, artifactName string) string {
	return tool + "/" + account + "/" + artifactName
}

func metaFile(dir string) string { return filepath.Join(dir, "account.toml") }

// Save writes account.toml under dir (created 0700).
func Save(dir string, acc Account) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return l10n.Errorf("create account dir: %w", err)
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(acc); err != nil {
		return l10n.Errorf("encode account metadata: %w", err)
	}
	return patch.WriteFileAtomic(metaFile(dir), buf.Bytes(), 0o600)
}

// Load reads one account snapshot's metadata; found=false when not captured.
func Load(dir string) (Account, bool, error) {
	var acc Account
	data, err := os.ReadFile(metaFile(dir))
	if os.IsNotExist(err) {
		return acc, false, nil
	}
	if err != nil {
		return acc, false, err
	}
	acc, err = DecodeMetadata(data)
	if err != nil {
		return acc, false, l10n.Errorf("parse %s: %w", metaFile(dir), err)
	}
	// dir is accounts/<tool>/<account>: a tool the directory does not name is
	// as unreadable as a file that does not parse (docs/DATA-MODEL.md
	// § Account Snapshot Metadata), so every reader can trust acc.Tool.
	if tool := filepath.Base(filepath.Dir(dir)); acc.Tool != tool {
		return Account{}, false, l10n.Errorf("parse %s: tool %q does not match its directory %q", metaFile(dir), acc.Tool, tool)
	}
	return acc, true, nil
}

// DecodeMetadata parses a captured account document without opening a file.
func DecodeMetadata(data []byte) (Account, error) {
	var acc Account
	_, err := toml.Decode(string(data), &acc)
	if err != nil {
		return acc, patch.RedactTOMLError(err)
	}
	return acc, nil
}

// List returns all captured accounts under accountsRoot, ordered by
// canonical tool order then account name.
func List(accountsRoot string) ([]Account, error) {
	accounts := []Account{}
	for _, tool := range constants.Tools {
		toolAccounts, err := ListForTool(accountsRoot, tool)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, toolAccounts...)
	}
	return accounts, nil
}

// ListForTool returns the captured accounts for one tool, ordered by account
// name. It reads only that tool's directory — the scoped path callers (e.g.
// completion) take to avoid walking every tool's snapshots.
func ListForTool(accountsRoot, tool string) ([]Account, error) {
	toolDir := filepath.Join(accountsRoot, tool)
	entries, err := os.ReadDir(toolDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	accounts := make([]Account, 0, len(names))
	for _, name := range names {
		acc, found, err := Load(filepath.Join(toolDir, name))
		if err != nil {
			return nil, err
		}
		if found {
			accounts = append(accounts, acc)
		}
	}
	return accounts, nil
}

// ArtifactNames returns the artifact names sorted for deterministic output.
func (a Account) ArtifactNames() []string {
	names := make([]string, 0, len(a.Artifacts))
	for name := range a.Artifacts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
