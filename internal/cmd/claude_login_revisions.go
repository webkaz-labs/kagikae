package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// claudeLoginRevisionsFile records which Claude login item changed when
// (docs/DATA-MODEL.md § Claude login revisions). It holds no credential value.
const (
	claudeLoginRevisionsFile     = "claude-login-revisions.json"
	lockNameClaudeLoginRevisions = "claude-login-revisions"
	claudeLoginRevisionsPerPlace = 8
	claudeLoginRevisionsVersion  = 1
)

type claudeLoginRevision struct {
	Place      string    `json:"place"`
	Service    string    `json:"service"`
	Modified   time.Time `json:"modified"`
	ObservedAt time.Time `json:"observed_at"`
	Observer   string    `json:"observer"`
}

type claudeLoginRevisions struct {
	SchemaVersion int                   `json:"schema_version"`
	Revisions     []claudeLoginRevision `json:"revisions"`
}

// claudeManagedRevisionPlace is the place of a generation of account's
// managed login.
func claudeManagedRevisionPlace(account, generation string) string {
	return "managed:" + account + "/" + filepath.Base(generation)
}

// claudeServiceDigest is the digest kae records for a Keychain service name.
func claudeServiceDigest(service string) string {
	sum := sha256.Sum256([]byte(service))
	return hex.EncodeToString(sum[:])
}

// claudeSignOutConfirmed reports whether revision, the item revision of
// generation home of account that an official status just reported signed
// out, is newer than the latest revision kae recorded for that generation
// when it read a signed-in deadline. A use entry is skipped: kae use records
// the revision without reading the status, so it may be the signed-out one.
// Claude Code rewrites the item when it signs a login out; a status that
// could not read the item leaves the revision kae last saw. No entry, or a
// file kae cannot read, confirms nothing. It reads without the lock: writers
// replace the file atomically.
func (app *App) claudeSignOutConfirmed(account, home string, revision keychain.LoginItemRevision) bool {
	if revision.Modified.IsZero() || app.Paths.DataDir == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(app.Paths.DataDir, claudeLoginRevisionsFile))
	var ledger claudeLoginRevisions
	if err != nil || json.Unmarshal(data, &ledger) != nil || ledger.SchemaVersion != claudeLoginRevisionsVersion {
		return false
	}
	place := claudeManagedRevisionPlace(account, home)
	service := claudeServiceDigest(claudeadapter.NativeConfigKeychainNamespace(home))
	for i := len(ledger.Revisions) - 1; i >= 0; i-- {
		if r := ledger.Revisions[i]; r.Place == place && r.Observer != constants.ClaudeRevisionObserverUse {
			return r.Service == service && !r.Modified.IsZero() && r.Modified.Before(revision.Modified.UTC())
		}
	}
	return false
}

// noteClaudeManagedRevision records revision as the managed login generation
// home of account, as observer saw it. It adds an entry only when the place's
// modification time or service differs from its latest entry (for an observer
// other than kae use, its latest entry other than kae use's), and keeps the
// latest claudeLoginRevisionsPerPlace entries of each place. It is a record
// only: a busy lock, an unreadable file or a failed write skips the entry
// silently. Only routes that write call it.
func (app *App) noteClaudeManagedRevision(account, home, observer string, revision keychain.LoginItemRevision) {
	if revision.Modified.IsZero() || app.Paths.DataDir == "" {
		return
	}
	place := claudeManagedRevisionPlace(account, home)
	service := claudeadapter.NativeConfigKeychainNamespace(home)
	held, err := app.acquireNamedLock(lockNameClaudeLoginRevisions, "another kae process is recording a Claude login revision")
	if err != nil {
		return
	}
	defer held.Close()
	path := filepath.Join(app.Paths.DataDir, claudeLoginRevisionsFile)
	var ledger claudeLoginRevisions
	if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &ledger) != nil || ledger.SchemaVersion != claudeLoginRevisionsVersion {
		ledger = claudeLoginRevisions{}
	}
	entry := claudeLoginRevision{
		Place: place, Service: claudeServiceDigest(service), Modified: revision.Modified.UTC(),
		ObservedAt: app.Now().UTC(), Observer: observer,
	}
	// An observation other than kae use is compared with the latest entry
	// other than kae use: claudeSignOutConfirmed skips use entries, so a
	// revision first recorded by kae use must still get its signed-in entry.
	for i := len(ledger.Revisions) - 1; i >= 0; i-- {
		r := ledger.Revisions[i]
		skipUse := observer != constants.ClaudeRevisionObserverUse && r.Observer == constants.ClaudeRevisionObserverUse
		if r.Place != place || skipUse {
			continue
		}
		if r.Service == entry.Service && r.Modified.Equal(entry.Modified) {
			return
		}
		break
	}
	ledger.SchemaVersion = claudeLoginRevisionsVersion
	ledger.Revisions = append(ledger.Revisions, entry)
	kept := 0
	for i := len(ledger.Revisions) - 1; i >= 0; i-- {
		if ledger.Revisions[i].Place != place {
			continue
		}
		kept++
		if kept > claudeLoginRevisionsPerPlace {
			ledger.Revisions = slices.Delete(ledger.Revisions, i, i+1)
		}
	}
	data, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(app.Paths.DataDir, 0o700); err != nil {
		return
	}
	_ = patch.WriteFileAtomic(path, append(data, '\n'), 0o600)
}
