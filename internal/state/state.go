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

// Version is the state version of state.json (docs/DATA-MODEL.md § State,
// state_version). Save derives it from the content; decoding refuses a version
// above MaxVersion, so every reader of the file refuses one by construction.
type Version int

const (
	// VersionManagedLogin marks a file holding managed-login records: binding
	// records or login places.
	VersionManagedLogin Version = 2
	// VersionUserSettingsRef marks a file whose binding records include the
	// reference kae wrote into the real Claude user settings, which a kae of
	// version 2 would take for a bound directory.
	VersionUserSettingsRef Version = 3
	// MaxVersion is the newest state version this kae reads.
	MaxVersion = VersionUserSettingsRef
)

// UnmarshalJSON refuses a state version this kae does not know.
func (v *Version) UnmarshalJSON(data []byte) error {
	var n int
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	if Version(n) > MaxVersion {
		return l10n.Errorf("state.json was written by a newer kae (state version %d); upgrade kae to use it", n)
	}
	*v = Version(n)
	return nil
}

// versionFor is the state version st's content needs; 0 is unmarked.
func versionFor(st *State) Version {
	if _, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]; ok {
		return VersionUserSettingsRef
	}
	if holdsManagedLoginRecords(st) {
		return VersionManagedLogin
	}
	return 0
}

// holdsManagedLoginRecords reports whether st holds a record an older kae
// would drop or misread.
func holdsManagedLoginRecords(st *State) bool {
	return len(st.ClaudeManagedBindings) > 0 || len(st.ClaudeLoginPlaces) > 0
}

// State is the persisted content of state.json.
type State struct {
	SchemaVersion int `json:"schema_version"`
	// StateVersion is the file's state version; Save derives it.
	StateVersion  Version           `json:"state_version,omitempty"`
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
	// ClaudeSignedOutChecks keeps, per Claude account, the automatic job's last
	// read of whether Claude Code emptied the selected login's Keychain item.
	ClaudeSignedOutChecks map[string]ClaudeSignedOutCheck `json:"claude_signed_out_checks,omitempty"`
	// ClaudePlaintextRestored maps the path of a plaintext Claude credential to
	// the time kae preservation restore put it back; a launch leaves a listed
	// path in place (docs/DATA-MODEL.md § State).
	ClaudePlaintextRestored map[string]time.Time `json:"claude_plaintext_restored,omitempty"`
	// ClaudePlaintextKept maps the path of a plaintext Claude credential a
	// launch left in place after the file passed its own conditions to that
	// decision, so launches repeat it while the file is unchanged
	// (docs/DATA-MODEL.md § State).
	ClaudePlaintextKept map[string]ClaudePlaintextKept `json:"claude_plaintext_kept,omitempty"`
	// SessionAdoption keeps one receipt per tool from the last applied shared
	// switch of Claude or Codex (docs/DATA-MODEL.md § State); the next switch
	// of the tool replaces it.
	SessionAdoption *SessionAdoption `json:"session_adoption,omitempty"`
	// ClaudeManagedBindings maps a binding key — constants.ClaudeManagedBindingGlobal
	// or a bound directory's pin id — to the managed Claude login its rendered
	// fragment names (docs/DATA-MODEL.md § State).
	ClaudeManagedBindings map[string]ClaudeManagedBinding `json:"claude_managed_bindings,omitempty"`
	// ClaudeLoginPlaces maps a Claude account renamed while its managed login
	// lived under its old name to that place (docs/DATA-MODEL.md § State).
	ClaudeLoginPlaces map[string]ClaudeLoginPlace `json:"claude_login_places,omitempty"`
	UpdatedAt         time.Time                   `json:"updated_at"`
}

// ClaudeManagedBinding records a binding whose fragment points Claude's
// credential variable at a generation of the account's managed login rather
// than at the account's credential store.
type ClaudeManagedBinding struct {
	Account string `json:"account"`
	// LoginDir is the exact generation path the fragment exports.
	LoginDir string `json:"login_dir"`
	// Dir is the bound directory; empty for the global binding.
	Dir string `json:"dir,omitempty"`
	// BoundAs is the account name the directory's fragment still names after
	// kae account rename moved Account; empty when the fragment names Account.
	BoundAs string `json:"bound_as,omitempty"`
	// Previous is, for the real-home record only, the value of the user
	// settings entry that the write of LoginDir replaced; kae still owns it.
	Previous string `json:"previous,omitempty"`
	// PreviousAbsent is, for the real-home record only, true when that write
	// replaced no entry: Previous then names no value kae wrote.
	PreviousAbsent bool `json:"previous_absent,omitempty"`
}

// ClaudeLoginPlace is where a renamed account's managed login lives: the
// shared-run home of the account name From, which named it when it was made.
// The login stays there because Claude names its Keychain item from the path.
type ClaudeLoginPlace struct {
	From string `json:"from"`
}

type ClaudeSharedSelection struct {
	Scope     string               `json:"scope"`
	At        time.Time            `json:"at"`
	BootID    string               `json:"boot_id,omitempty"`
	Temporary []ClaudeTemporaryRun `json:"temporary_runs,omitempty"`
}

// ClaudePlaintextKept is one launch's decision to leave a plaintext Claude
// credential in place, with the identity of the file it decided on.
type ClaudePlaintextKept struct {
	Device     uint64    `json:"device"`
	Inode      uint64    `json:"inode"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	// Outcome is a constants.ClaudePlaintextKept* token.
	Outcome string `json:"outcome"`
	// Accounts names the registered accounts whose newer login the file holds.
	Accounts  []string  `json:"accounts,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

// ClaudeSignedOutCheck is one read of the selected login's item. It holds no token.
type ClaudeSignedOutCheck struct {
	At time.Time `json:"at"`
	// Binding is that of ClaudeRenewalRejection: the answer holds for this
	// selected login and item revision.
	Binding   string `json:"binding"`
	SignedOut bool   `json:"signed_out,omitempty"`
	// Unread marks an item kae could not read.
	Unread bool `json:"unread,omitempty"`
}

// ClaudeRenewalRejection is what kae read before starting a renewal that the
// provider rejected. It holds no token.
type ClaudeRenewalRejection struct {
	At              time.Time `json:"at"`
	AccessExpiresAt time.Time `json:"access_expires_at"`
	LoginEndsAt     time.Time `json:"login_ends_at,omitzero"`
	IdentityDigest  string    `json:"identity_digest"`
	// Binding ties the rejection to the selected login and item revision it
	// was seen on (docs/DATA-MODEL.md § State); empty when kae could not
	// read them.
	Binding string `json:"binding,omitempty"`
	// FromStatus marks a rejection the automatic Claude pass recorded from a
	// signed-out official status, which its next check reads again and
	// withdraws on a signed-in status for the same item revision.
	FromStatus bool `json:"from_status,omitempty"`
}

type ClaudeTemporaryRun struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to,omitempty"`
}

// SessionAdoption holds the switch receipts session adoption reads
// (docs/CLI.md § Session adoption after a switch). No identifier, email or
// credential is stored: logins are one-way digests.
type SessionAdoption struct {
	Claude *ClaudeAdoptionReceipt `json:"claude,omitempty"`
	Codex  *CodexAdoptionReceipt  `json:"codex,omitempty"`
}

// ClaudeAdoptionReceipt lists the real-home shared sessions the statusline
// bridge saw in the 24 hours before the switch, at most 32, each with its
// window reset times before the switch.
type ClaudeAdoptionReceipt struct {
	SwitchedAt time.Time               `json:"switched_at"`
	Account    string                  `json:"account"`
	Sessions   []ClaudeAdoptionSession `json:"sessions"`
}

// ClaudeAdoptionSession is one session's value before the switch; a reset of 0
// is a window the session had no value for.
type ClaudeAdoptionSession struct {
	SessionID        string `json:"session_id"`
	FiveHourResetsAt int64  `json:"five_hour_resets_at,omitempty"`
	SevenDayResetsAt int64  `json:"seven_day_resets_at,omitempty"`
}

// CodexAdoptionReceipt is the switch's target login digest and the
// post-switch check's probe, absent when the run recorded none.
type CodexAdoptionReceipt struct {
	SwitchedAt  time.Time           `json:"switched_at"`
	Account     string              `json:"account"`
	TargetLogin string              `json:"target_login,omitempty"`
	Probe       *CodexAdoptionProbe `json:"probe,omitempty"`
}

// CodexAdoptionProbe is one account/read answered by the daemon process
// generation, or the generation a verified restart started with the target's
// login on disk.
type CodexAdoptionProbe struct {
	At         time.Time `json:"at"`
	Generation string    `json:"generation"`
	Login      string    `json:"login,omitempty"`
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

// Save writes state.json atomically (0600 under a 0700 dir), marking the
// state version its content needs.
func Save(path string, st *State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return l10n.Errorf("create state dir: %w", err)
	}
	marked := *st
	marked.StateVersion = versionFor(st)
	data, err := patch.EncodeJSON(&marked)
	if err != nil {
		return err
	}
	return patch.WriteFileAtomic(path, data, 0o600)
}
