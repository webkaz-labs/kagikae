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
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

const (
	claudeDeadlineFile         = "login-deadline.json"
	claudeDeadlineReceiptLimit = 1024
)

type claudeLoginObservation struct {
	CheckStartedAt  time.Time                   `json:"check_started_at,omitzero"`
	CheckedAt       time.Time                   `json:"checked_at,omitzero"`
	State           constants.ClaudeLoginState  `json:"state"`
	Reason          constants.ClaudeLoginReason `json:"reason,omitempty"`
	ObservedAt      time.Time                   `json:"observed_at,omitzero"`
	LatestExpiresAt time.Time                   `json:"latest_expires_at,omitzero"`
}

func unverifiedClaudeLoginObservation(reason constants.ClaudeLoginReason) *claudeLoginObservation {
	return &claudeLoginObservation{State: constants.ClaudeLoginUnverified, Reason: reason}
}

func (app *App) requestsClaudeDeadline() bool {
	value := app.Env.Getenv(constants.ClaudeLoginObservationEnv)
	return value == "1" || value == "2"
}

// forReport returns a copy for one report, so an observation a run keeps for
// later checks (claudeObservationCache) keeps its timing.
func (o *claudeLoginObservation) forReport(now time.Time, timing bool) *claudeLoginObservation {
	if o == nil {
		return nil
	}
	if o.CheckedAt.After(now) {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonClockReversed)
	}
	report := *o
	if !timing {
		report.CheckStartedAt, report.CheckedAt = time.Time{}, time.Time{}
	}
	return &report
}

type claudeDeadlineReceipt struct {
	Version    int            `json:"schema_version"`
	Binding    string         `json:"binding"`
	ObservedAt time.Time      `json:"observed_at"`
	End        jsontext.Value `json:"login_expires_at"`
}

func decodeClaudeDeadlineReceipt(raw []byte) (receipt claudeDeadlineReceipt, end *time.Time, ok bool) {
	if json.Unmarshal(raw, &receipt, json.RejectUnknownMembers(true)) != nil ||
		receipt.Version != constants.SchemaVersion || !validDedicatedChromeHex(receipt.Binding, 32) ||
		receipt.ObservedAt.IsZero() || len(receipt.End) == 0 ||
		json.Unmarshal(receipt.End, &end) != nil || end != nil && end.IsZero() {
		return claudeDeadlineReceipt{}, nil, false
	}
	return receipt, end, true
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

// Keychain rounds modification times to whole seconds. A write in the second
// of at could otherwise be invisible on both sides of an observation.
func revisionSettledBefore(revision keychain.LoginItemRevision, at time.Time) bool {
	return revision.Modified.Before(at.Truncate(time.Second))
}

// boundTo reports whether the receipt was published for owner while revision
// was the settled item revision.
func (receipt claudeDeadlineReceipt) boundTo(owner string, revision keychain.LoginItemRevision) bool {
	return revisionSettledBefore(revision, receipt.ObservedAt) &&
		receipt.Binding == claudeDeadlineBinding(owner, revision, receipt.ObservedAt, receipt.End)
}

// The caller has verified the revision before auth status. Authorization
// revalidates it immediately before publishing the optional observation. A
// published observation also records the generation's item revision for
// observer (docs/DATA-MODEL.md § Claude login revisions); only routes that
// write call this, so read-only commands never write that record.
func (app *App) saveClaudeLoginDeadline(ctx context.Context, capture account.Account, home string, revision keychain.LoginItemRevision,
	result claude.LoginDeadline, observedAt time.Time, owner, observer string, authorized func(context.Context) bool,
) {
	if app.saveClaudeDeadlineReceipt(ctx, filepath.Dir(home), claudeDeadlineFile, revision, result, observedAt, owner,
		func(ctx context.Context) bool {
			return authorized(ctx) && app.claudeDeadlineOwner(ctx, capture, home) == owner
		}) {
		app.noteClaudeManagedRevision(capture.Name, home, observer, revision)
	}
}

// saveClaudeDeadlineReceipt publishes the observation and reports whether it did.
func (app *App) saveClaudeDeadlineReceipt(ctx context.Context, parent, name string, revision keychain.LoginItemRevision,
	result claude.LoginDeadline, observedAt time.Time, owner string, authorized func(context.Context) bool,
) bool {
	if ctx.Err() != nil || !result.Reported || owner == "" || observedAt.IsZero() || revision.Modified.IsZero() ||
		!revisionSettledBefore(revision, observedAt) {
		return false
	}
	end := jsontext.Value("null")
	if !result.Latest.IsZero() {
		encoded, err := json.Marshal(result.Latest.UTC())
		if err != nil {
			return false
		}
		end = encoded
	}
	raw, err := json.Marshal(claudeDeadlineReceipt{Version: constants.SchemaVersion, Binding: claudeDeadlineBinding(owner, revision, observedAt, end), ObservedAt: observedAt.UTC(), End: end})
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(app.Paths.DataDir, parent)
	if err != nil || !filepath.IsLocal(relative) {
		return false
	}
	root, err := app.openClaudeNativeRoot(app.Paths.DataDir, relative, false)
	if err != nil {
		return false
	}
	defer root.Close()
	var parentInfo unix.Stat_t
	if !statPrivateClaudeNativeDir(root, &parentInfo) {
		return false
	}
	writer := quotaSourceFile{root: app.claudeNativeData}
	file, err := writer.open(ctx, lock.Path(parent, strings.TrimSuffix(name, ".json")), true, &parentInfo, true)
	if err != nil {
		return false
	}
	held, err := lock.AcquireFile(file)
	if err != nil {
		return false
	}
	defer held.Release()
	if !writer.current(ctx) {
		return false
	}
	leaf := quotaSourceFile{root: app.claudeNativeData, maxBytes: claudeDeadlineReceiptLimit}
	existing, err := leaf.readInParent(ctx, filepath.Join(parent, name), true, &parentInfo)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	previous, _, valid := decodeClaudeDeadlineReceipt(existing)
	keepPrevious := valid && !previous.ObservedAt.Before(observedAt) && previous.boundTo(owner, revision)
	safeTime := func() bool {
		now := app.Now().UTC()
		return !now.Before(observedAt) && (!keepPrevious || previous.ObservedAt.After(now))
	}
	if !safeTime() {
		return false
	}
	verify := func() error {
		if !authorized(ctx) || !writer.current(ctx) || !leaf.current(ctx) || !safeTime() {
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
	if publishClaudePrivateFile(ctx, root, name, string(raw), verify) != nil {
		return false
	}
	_ = root.Sync()
	return true
}

func (app *App) readClaudeLoginObservation(ctx context.Context, capture account.Account, now time.Time) *claudeLoginObservation {
	cache := app.claudeObservations
	if cache == nil {
		result, _ := app.checkClaudeLoginObservation(ctx, capture, now, nil)
		return result
	}
	key := toolAccount{capture.Tool, capture.Name}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cached, ok := cache.byAccount[key]; ok {
		return cached
	}
	result, _ := app.checkClaudeLoginObservation(ctx, capture, now, nil)
	cache.byAccount[key] = result
	return result
}

// selectedClaudeLoginRejected reports whether capture's managed login still is the one kae
// recorded as rejected, as kae ls shows it. Without a record it looks up nothing.
func (app *App) selectedClaudeLoginRejected(ctx context.Context, capture account.Account) bool {
	if app.claudeRejectionBinding(capture.Name) == "" {
		return false
	}
	observation := app.readClaudeLoginObservation(ctx, capture, app.Now())
	return observation != nil && observation.State == constants.ClaudeLoginRejected
}

// claudeObservationCache is one run's managed-login observations per account.
type claudeObservationCache struct {
	mu        sync.Mutex
	byAccount map[toolAccount]*claudeLoginObservation
}

func newClaudeObservationCache() *claudeObservationCache {
	return &claudeObservationCache{byAccount: map[toolAccount]*claudeLoginObservation{}}
}

// claudeLoginCheck is a verified observation with the stored receipt and the
// owner it was verified against. A later check reuses the observation while
// both are unchanged.
type claudeLoginCheck struct {
	owner       string
	receipt     string
	observation claudeLoginObservation
}

// claudeLoginChecks keeps the managed-login checks a watch verified since its
// last scheduled tick, per account. A gaps-only tick or a refresh passes reuse
// to take that check while its receipt and binding are unchanged; a scheduled
// tick starts empty and reads the login metadata again.
type claudeLoginChecks struct {
	byAccount map[toolAccount]claudeLoginCheck
}

// observe checks acc's managed login and keeps the check when it is verified.
func (checks *claudeLoginChecks) observe(ctx context.Context, app *App, acc account.Account, now time.Time, reuse bool) *claudeLoginObservation {
	key := toolAccount{acc.Tool, acc.Name}
	var prior *claudeLoginCheck
	if previous, ok := checks.byAccount[key]; ok && reuse {
		prior = &previous
	}
	observation, check := app.checkClaudeLoginObservation(ctx, acc, now, prior)
	if check == nil {
		delete(checks.byAccount, key)
		return observation
	}
	if checks.byAccount == nil {
		checks.byAccount = make(map[toolAccount]claudeLoginCheck)
	}
	checks.byAccount[key] = *check
	return observation
}

// checkClaudeLoginObservation reads the selected managed login's observation.
// With prior, it skips the login metadata lookup and returns prior's
// observation when the stored receipt and its owner are those prior verified.
// A Keychain revision that changed without a new receipt then keeps the older
// dated deadline, which is no later than the one a new observation would
// record. check is set only for a verified observation.
func (app *App) checkClaudeLoginObservation(ctx context.Context, capture account.Account, now time.Time, prior *claudeLoginCheck) (result *claudeLoginObservation, check *claudeLoginCheck) {
	if capture.Tool != constants.ToolClaude || app.Env.GOOS != "darwin" {
		return nil, nil
	}
	startedAt := app.Now().UTC()
	defer func() {
		if result == nil {
			return
		}
		checkedAt := app.Now().UTC()
		if startedAt.Before(now) || checkedAt.Before(startedAt) || result.ObservedAt.After(checkedAt) {
			result, check = unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonClockReversed), nil
			return
		}
		result.CheckStartedAt, result.CheckedAt = startedAt, checkedAt
	}()
	if !config.ValidFileName(capture.Name) || ctx.Err() != nil {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonSelectionUnverified), nil
	}
	configured := app.Paths.DataDir
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonSelectionUnverified), nil
	}
	shared, err := pinned.claudeLoginHome(capture.Name)
	if err != nil {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonSelectionUnverified), nil
	}
	selection, err := pinned.claudeNativeSelection(shared)
	if err != nil {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonSelectionUnverified), nil
	}
	home := selection.generation.path
	if home == "" {
		return nil, nil
	}
	// A recorded rejection is checked against the owner and Keychain revision
	// the receipt check below reads too, so each is read once.
	var owner string
	var probed *keychain.LoginItemRevision
	if binding := app.claudeRejectionBinding(capture.Name); binding != "" {
		owner = pinned.claudeDeadlineOwner(ctx, capture, home)
		if owner != "" && pinned.checkClaudeConfiguredData(configured) == nil && ctx.Err() == nil {
			if revision, err := probeClaudeLoginRevision(pinned, ctx, configured, capture.Name, owner); err == nil && !revision.Modified.IsZero() {
				if claudeLoginRejectedBinding(owner, revision) == binding {
					return &claudeLoginObservation{State: constants.ClaudeLoginRejected}, nil
				}
				probed = &revision
			}
		}
	}
	file := quotaSourceFile{root: pinned.claudeNativeData, maxBytes: claudeDeadlineReceiptLimit}
	raw, err := file.read(ctx, filepath.Join(filepath.Dir(home), claudeDeadlineFile), true)
	if errors.Is(err, os.ErrNotExist) {
		return &claudeLoginObservation{State: constants.ClaudeLoginNotObserved}, nil
	}
	receipt, end, valid := decodeClaudeDeadlineReceipt(raw)
	if err != nil || !valid || receipt.ObservedAt.After(now) {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonObservationUnusable), nil
	}
	if owner == "" {
		owner = pinned.claudeDeadlineOwner(ctx, capture, home)
	}
	if owner == "" || pinned.checkClaudeConfiguredData(configured) != nil || ctx.Err() != nil {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonSelectionUnverified), nil
	}
	if prior != nil && prior.owner == owner && prior.receipt == string(raw) && file.current(ctx) {
		observation := prior.observation
		return &observation, prior
	}
	var revision keychain.LoginItemRevision
	if probed != nil {
		revision = *probed
	} else {
		revision, err = probeClaudeLoginRevision(pinned, ctx, configured, capture.Name, owner)
	}
	if err != nil || revision.Modified.IsZero() {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonMetadataUnavailable), nil
	}
	if !receipt.boundTo(owner, revision) || !file.current(ctx) ||
		pinned.claudeDeadlineOwner(ctx, capture, home) != owner || pinned.checkClaudeConfiguredData(configured) != nil || ctx.Err() != nil {
		return unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonBindingUnverified), nil
	}
	result = &claudeLoginObservation{State: constants.ClaudeLoginDateNotReported, ObservedAt: receipt.ObservedAt}
	if end != nil {
		result.State, result.LatestExpiresAt = constants.ClaudeLoginDated, end.UTC()
	}
	return result, &claudeLoginCheck{owner: owner, receipt: string(raw), observation: *result}
}
