package cmd

import (
	"context"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
)

const (
	claudeDeadlineFile         = "login-deadline.json"
	claudeDeadlineReceiptLimit = 1024
)

type claudeLoginObservation struct {
	CheckStartedAt  time.Time `json:"check_started_at,omitzero"`
	CheckedAt       time.Time `json:"checked_at,omitzero"`
	State           string    `json:"state"`
	ObservedAt      time.Time `json:"observed_at,omitzero"`
	LatestExpiresAt time.Time `json:"latest_expires_at,omitzero"`
}

func (app *App) requestsClaudeDeadline() bool {
	value := app.Env.Getenv(constants.ClaudeLoginObservationEnv)
	return value == "1" || value == "2"
}

func (o *claudeLoginObservation) forReport(now time.Time, timing bool) *claudeLoginObservation {
	if o == nil {
		return nil
	}
	if o.CheckedAt.After(now) {
		o = &claudeLoginObservation{State: constants.ClaudeLoginUnverified}
	}
	if !timing {
		o.CheckStartedAt, o.CheckedAt = time.Time{}, time.Time{}
	}
	return o
}

type claudeDeadlineReceipt struct {
	Version    int            `json:"schema_version"`
	Binding    string         `json:"binding"`
	ObservedAt time.Time      `json:"observed_at"`
	End        jsontext.Value `json:"login_expires_at"`
}

// The review target includes the registered capture and selected store inode.
// Also bind the publication of the selector so reselecting a retained generation
// does not make an earlier observation current.
func (app *App) claudeDeadlineOwner(ctx context.Context, capture account.Account, home string) string {
	selection := app.matchingClaudeLoginSelection(ctx, capture)
	if home == "" || selection.generation.path != home || !app.claudeRenewalRouting(ctx, home) {
		return ""
	}
	target, rootID := app.reloginReviewTargetParts(ctx, constants.ToolClaude, capture.Name)
	if target == "" || rootID != selection.reviewID {
		return ""
	}
	return reloginReviewDigest(target, rootID, strconv.FormatUint(selection.selectorInode, 10), selection.selectedAt.Format(time.RFC3339Nano))
}

func claudeDeadlineBinding(owner string, revision keychain.LoginItemRevision, at time.Time, end jsontext.Value) string {
	return reloginReviewDigest("claude-login-deadline-v1", owner, hex.EncodeToString(revision.Identity[:]), revision.Modified.UTC().Format(time.RFC3339Nano), at.UTC().Format(time.RFC3339Nano), string(end))
}

// The scheduler has already verified the revision on both sides of auth status.
// Recording optional display evidence must not change a browser maintenance result.
func (app *App) saveClaudeLoginDeadline(ctx context.Context, capture account.Account, home string, revision keychain.LoginItemRevision,
	result claude.LoginDeadline, observedAt time.Time, owner string, authorized func(context.Context) bool,
) {
	if !result.Reported || owner == "" || observedAt.IsZero() || revision.Modified.IsZero() ||
		!revision.Modified.Before(observedAt.Truncate(time.Second)) {
		return
	}
	end := jsontext.Value("null")
	if !result.Latest.IsZero() {
		encoded, err := json.Marshal(result.Latest.UTC())
		if err != nil {
			return
		}
		end = encoded
	}
	raw, err := json.Marshal(claudeDeadlineReceipt{Version: constants.SchemaVersion, Binding: claudeDeadlineBinding(owner, revision, observedAt, end), ObservedAt: observedAt.UTC(), End: end})
	if err != nil {
		return
	}
	parent := filepath.Dir(home)
	relative, err := filepath.Rel(app.Paths.DataDir, parent)
	if err != nil || !filepath.IsLocal(relative) {
		return
	}
	root, err := app.openClaudeNativeRoot(app.Paths.DataDir, relative, false)
	if err != nil {
		return
	}
	defer root.Close()
	if !privateClaudeNativeDir(root) {
		return
	}
	leaf := quotaSourceFile{root: app.claudeNativeData, maxBytes: claudeDeadlineReceiptLimit}
	existing, err := leaf.open(ctx, filepath.Join(parent, claudeDeadlineFile), true, nil, false)
	if existing != nil {
		existing.Close()
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
	verify := func() error {
		if !authorized(ctx) || app.claudeDeadlineOwner(ctx, capture, home) != owner || !leaf.current(ctx) {
			return os.ErrInvalid
		}
		reopened, err := app.openClaudeNativeRoot(app.Paths.DataDir, relative, false)
		if err != nil {
			return err
		}
		defer reopened.Close()
		if !samePrivateClaudeNativeDir(root, reopened) {
			return os.ErrInvalid
		}
		return nil
	}
	if publishClaudePrivateFile(ctx, root, claudeDeadlineFile, string(raw), verify) == nil {
		_ = root.Sync()
	}
}

func (app *App) readClaudeLoginObservation(ctx context.Context, capture account.Account, now time.Time) (result *claudeLoginObservation) {
	if capture.Tool != constants.ToolClaude || app.Env.GOOS != "darwin" {
		return nil
	}
	startedAt := app.Now().UTC()
	defer func() {
		if result == nil {
			return
		}
		checkedAt := app.Now().UTC()
		if startedAt.Before(now) || checkedAt.Before(startedAt) || result.ObservedAt.After(checkedAt) {
			result = &claudeLoginObservation{State: constants.ClaudeLoginUnverified}
			return
		}
		result.CheckStartedAt, result.CheckedAt = startedAt, checkedAt
	}()
	unknown := &claudeLoginObservation{State: constants.ClaudeLoginUnverified}
	if !config.ValidFileName(capture.Name) || ctx.Err() != nil {
		return unknown
	}
	configured := app.Paths.DataDir
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return unknown
	}
	selection, err := pinned.claudeNativeSelection(pinned.Paths.ClaudeSharedRunDir(capture.Name))
	if err != nil {
		return unknown
	}
	home := selection.generation.path
	if home == "" {
		return nil
	}
	file := quotaSourceFile{root: pinned.claudeNativeData, maxBytes: claudeDeadlineReceiptLimit}
	raw, err := file.read(ctx, filepath.Join(filepath.Dir(home), claudeDeadlineFile), true)
	if errors.Is(err, os.ErrNotExist) {
		return &claudeLoginObservation{State: constants.ClaudeLoginNotObserved}
	}
	var receipt claudeDeadlineReceipt
	if err != nil || json.Unmarshal(raw, &receipt, json.RejectUnknownMembers(true)) != nil ||
		receipt.Version != constants.SchemaVersion || !validDedicatedChromeHex(receipt.Binding, 32) ||
		receipt.ObservedAt.IsZero() || receipt.ObservedAt.After(now) || len(receipt.End) == 0 {
		return unknown
	}
	var end *time.Time
	if json.Unmarshal(receipt.End, &end) != nil || end != nil && end.IsZero() {
		return unknown
	}
	owner := pinned.claudeDeadlineOwner(ctx, capture, home)
	if owner == "" || pinned.checkClaudeConfiguredData(configured) != nil || ctx.Err() != nil {
		return unknown
	}
	revision, err := selectedClaudeBrowserRevision(ctx, pinned, home)
	if err != nil || revision.Modified.IsZero() || !revision.Modified.Before(receipt.ObservedAt.Truncate(time.Second)) ||
		receipt.Binding != claudeDeadlineBinding(owner, revision, receipt.ObservedAt, receipt.End) || !file.current(ctx) ||
		pinned.claudeDeadlineOwner(ctx, capture, home) != owner || pinned.checkClaudeConfiguredData(configured) != nil || ctx.Err() != nil {
		return unknown
	}
	result = &claudeLoginObservation{State: constants.ClaudeLoginDateNotReported, ObservedAt: receipt.ObservedAt}
	if end != nil {
		result.State, result.LatestExpiresAt = constants.ClaudeLoginDated, end.UTC()
	}
	return result
}
