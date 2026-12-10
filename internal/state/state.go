// Package state persists kagikae's belief about the active accounts.
// It records what kae last applied; live truth is re-verified by status.
package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// State is the persisted content of state.json.
type State struct {
	SchemaVersion int               `json:"schema_version"`
	ActiveProfile string            `json:"active_profile,omitempty"`
	Active        map[string]string `json:"active"`
	// Synced records, per tool, the account whose private home the global mise
	// fragment currently points the tool at (global isolated, kae use -i). It
	// is omitted when no tool is globally isolated; kae regenerates the
	// fragment from it. The real ~/.<tool> is never modified.
	Synced                map[string]string      `json:"synced,omitempty"`
	ClaudeSharedSelection *ClaudeSharedSelection `json:"claude_shared_selection,omitempty"`
	// ClaudeRenewalRejections keeps, per Claude account, the latest renewal
	// that the provider rejected.
	ClaudeRenewalRejections map[string]ClaudeRenewalRejection `json:"claude_renewal_rejections,omitempty"`
	UpdatedAt               time.Time                         `json:"updated_at"`
}

type ClaudeSharedSelection struct {
	Scope     string               `json:"scope"`
	At        time.Time            `json:"at"`
	BootID    string               `json:"boot_id,omitempty"`
	Temporary []ClaudeTemporaryRun `json:"temporary_runs,omitempty"`
}

// ClaudeRenewalRejection is what kae read before starting a renewal that the
// provider rejected. It holds no token.
type ClaudeRenewalRejection struct {
	At              time.Time `json:"at"`
	AccessExpiresAt time.Time `json:"access_expires_at"`
	LoginEndsAt     time.Time `json:"login_ends_at,omitzero"`
	IdentityDigest  string    `json:"identity_digest"`
}

type ClaudeTemporaryRun struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to,omitempty"`
}

// New returns an empty state.
func New() *State {
	return &State{SchemaVersion: constants.SchemaVersion, Active: map[string]string{}}
}

// Load reads state.json; a missing file yields an empty state.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return New(), nil
	}
	if err != nil {
		return nil, l10n.Errorf("read state: %w", err)
	}
	st := New()
	if err := json.Unmarshal(data, st); err != nil {
		return nil, l10n.Errorf("parse state: %w", err)
	}
	if st.Active == nil {
		st.Active = map[string]string{}
	}
	return st, nil
}

// Save writes state.json atomically (0600 under a 0700 dir).
func Save(path string, st *State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return l10n.Errorf("create state dir: %w", err)
	}
	data, err := patch.EncodeJSON(st)
	if err != nil {
		return err
	}
	return patch.WriteFileAtomic(path, data, 0o600)
}
