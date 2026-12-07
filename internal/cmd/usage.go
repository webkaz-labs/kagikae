package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// usageReadingTTL is how long a remembered reading, local or remote, may answer
// a listing before kae asks again, how long kae waits after a failed request
// before asking again, and how old a reading must be before its cell shows its
// age. A file this process reads in the same listing is not on this timer: it
// is the source. Ten minutes keeps a burst of `kae` and `kae ls` to one
// request, without leaving an account stuck on a number from the start of a
// work session.
const usageReadingTTL = 10 * time.Minute

// usageOld reports whether a reading taken at observed is ten minutes old.
func usageOld(observed, now time.Time) bool { return now.Sub(observed) >= usageReadingTTL }

// usageBodyLimit caps a usage response. The windows are a small JSON object;
// anything larger is not a reading we asked for.
const usageBodyLimit = 1 << 20

// usageView is one account's windows as a listing will show them.
type usageView struct {
	Source                string
	managedCodexReplay    bool
	cacheOrigin           string
	replacedLocalUsage    bool
	ObservedAt            time.Time
	Windows               []usagelimit.Window
	Delivery              string
	ResponseAt            time.Time
	RecordedAt            time.Time
	Conflicts             []usagelimit.WindowConflict
	statuslineFallback    *statuslineFallback
	statuslineOmitted     *statuslineFallback
	statuslineFileAt      time.Time
	statuslineWindowAt    map[string]time.Time
	statusline            bool
	previousVerified      bool
	statuslineReplay      *usageView
	statuslineLaterReset  bool
	hasElapsedCodexWindow bool
	displayWindows        []usagelimit.Window
}

func (v usageView) empty() bool { return len(v.Windows) == 0 }

func (v *usageView) retainElapsedCodexWindows(tool string, windows []usagelimit.Window, now time.Time) {
	if tool != constants.ToolCodex || len(windows) <= len(v.Windows) {
		return
	}
	keepPast := os.Getenv(constants.QuotaPastWindowsEnv) == "1"
	var elapsed []usagelimit.Window
	for _, window := range windows {
		if window.ResetsAt.IsZero() || window.ResetsAt.After(now) || !usagelimit.ValidPercent(window.UsedPercent) {
			continue
		}
		named := window.ID == constants.UsageWindowFiveHour || window.ID == constants.UsageWindowSevenDay
		if named && window.Minutes == 0 || window.Minutes > 0 && window.Minutes <= int((1<<63-1)/time.Minute) &&
			window.ID == usagelimit.IDForMinutes(window.Minutes) {
			v.hasElapsedCodexWindow = true
			if !keepPast {
				return
			}
			elapsed = append(elapsed, window)
		}
	}
	if len(elapsed) > 0 {
		v.displayWindows = append(slices.Clone(v.Windows), elapsed...)
	}
}

func cachedUsageView(entry usageEntry, fresh []usagelimit.Window, now time.Time) usageView {
	view := usageView{
		Source: constants.UsageSourceCache, ObservedAt: entry.ObservedAt,
		Windows: usagelimit.Normalize(fresh), Delivery: constants.UsageDeliveryCacheReplay, cacheOrigin: entry.Origin,
	}
	view.retainElapsedCodexWindows(entry.Tool, entry.Windows, now)
	return view
}

func (v usageView) report() *usageJSON {
	if v.statuslineReplay != nil {
		v = *v.statuslineReplay
	}
	windows := v.Windows
	if len(v.displayWindows) != 0 {
		windows = v.displayWindows
	}
	if len(windows) == 0 && len(v.Conflicts) == 0 && v.statuslineFallback == nil {
		return nil
	}
	observed := ""
	if !v.ObservedAt.IsZero() {
		layout := time.RFC3339
		if v.managedCodexReplay && os.Getenv(constants.QuotaPastWindowsEnv) == "1" {
			layout = time.RFC3339Nano
		}
		observed = v.ObservedAt.UTC().Format(layout)
	}
	var observation *usageObservation
	if v.Delivery != "" {
		observation = &usageObservation{Delivery: v.Delivery, TimeBasis: constants.UsageTimeBasisUnknown}
		if v.Delivery == constants.UsageDeliveryRemoteResponse && !v.ResponseAt.IsZero() {
			observation.TimeBasis = constants.UsageTimeBasisClientResponse
			observation.At = v.ResponseAt.UTC().Format(time.RFC3339Nano)
		}
		if v.Source == constants.UsageSourceLocal && v.Delivery == constants.UsageDeliveryLocalFile &&
			!v.RecordedAt.IsZero() && os.Getenv(constants.UsageRecordedAtEnv) == "1" {
			observation.RecordedAt = v.RecordedAt.UTC().Format(time.RFC3339Nano)
		}
	}
	normalized := usagelimit.Normalize(windows)
	if normalized == nil {
		normalized = []usagelimit.Window{}
	}
	return &usageJSON{
		StatuslineFallback: v.statuslineFallback,
		PreviousVerified:   v.previousVerified && os.Getenv(constants.ClaudePreviousVerifiedEnv) == "1",
		Conflicts:          unresolvedStatuslineConflicts(v.Conflicts, windows),
		Source:             v.Source, ObservedAt: observed,
		Windows:          normalized,
		Observation:      observation,
		recordedAt:       v.RecordedAt,
		observedAt:       v.ObservedAt,
		previousVerified: v.previousVerified,
	}
}

// usageObservation describes delivery, not provider freshness or forecast eligibility.
type usageObservation struct {
	Delivery   string `json:"delivery"`
	TimeBasis  string `json:"time_basis"`
	At         string `json:"at,omitempty"`
	RecordedAt string `json:"recorded_at,omitempty"`
}

// usageJSON is the additive `usage` object on account and status rows.
type usageJSON struct {
	StatuslineFallback *statuslineFallback         `json:"statusline_fallback,omitempty"`
	PreviousVerified   bool                        `json:"previous_verified,omitempty"`
	Conflicts          []usagelimit.WindowConflict `json:"window_conflicts,omitempty"`
	Source             string                      `json:"source"`
	ObservedAt         string                      `json:"observed_at,omitempty"`
	Windows            []usagelimit.Window         `json:"windows"`
	Observation        *usageObservation           `json:"observation,omitempty"`
	recordedAt         time.Time
	observedAt         time.Time
	previousVerified   bool
}

func (u *usageJSON) readingAt() time.Time {
	if u.Observation != nil && u.Observation.At != "" {
		at, _ := time.Parse(time.RFC3339Nano, u.Observation.At)
		return at
	}
	if !u.recordedAt.IsZero() {
		return u.recordedAt
	}
	return u.observedAt
}

func (u *usageJSON) withoutFuturePreviousVerified(now time.Time) *usageJSON {
	if u == nil || !u.previousVerified {
		return u
	}
	if u.readingAt().After(now) {
		return nil
	}
	if f := u.StatuslineFallback; f != nil && f.ObservedAt.After(now) {
		usage := *u
		usage.StatuslineFallback = nil
		return &usage
	}
	return u
}

type usageHome struct {
	path      string
	account   string
	pathOwned bool
}

type usageCache struct {
	SchemaVersion int          `json:"schema_version"`
	Entries       []usageEntry `json:"entries"`
	managedCodex  map[string]managedCodexReceipt
}

type usageEntry struct {
	Tool        string              `json:"tool"`
	Account     string              `json:"account"`
	Origin      string              `json:"origin"`
	SourcePath  string              `json:"source_path,omitempty"`
	ModTimeUnix int64               `json:"mod_time_unix,omitempty"`
	ObservedAt  time.Time           `json:"observed_at"`
	CapturedAt  time.Time           `json:"captured_at,omitzero"`
	ResponseAt  time.Time           `json:"response_at,omitzero"`
	SnapshotAt  time.Time           `json:"snapshot_at,omitzero"`
	Windows     []usagelimit.Window `json:"windows"`
	// ProbedAt is when a usage request for this account last failed. It holds
	// the next request back for usageReadingTTL. A new reading replaces the
	// entry and clears it.
	ProbedAt *time.Time `json:"probed_at,omitempty"`
}

// accountReadings is what the inventory listings call: each account's
// credential state and subscription windows, under one secret read cache so the
// usage veto reuses the payloads the freshness column read.
func (app *App) accountReadings(ctx context.Context, captured []account.Account, st *state.State) (map[toolAccount]credentialState, map[toolAccount]usageView) {
	ctx = secret.WithReadCache(ctx)
	views, _ := app.accountUsagesProjected(ctx, captured, st, configuredClaudeUsageMode(""))
	return app.capturedCredentialStates(ctx, captured), views
}

// accountUsages resolves a compact subscription-window reading for every
// captured account that has one.
//
// Local first. usage-exact.json in Claude's config directory is written by an
// explicit statusline consumer, not by Claude Code; Codex appends rate_limits to
// the session rollout. A file that does not name an
// account — the shared home, which the next switch keeps until the tool
// rewrites it — stays attributed to the account that owned it at that mtime.
// A path that is the account's own home (global isolated, or an isolated pin)
// is attributed to that account directly. A shared home's reading whose record
// names another captured account as its creator is vetoed: not shown, not
// cached, and the account's remembered reading of that file is dropped
// (credentialKeys.vetoes).
//
// Cache second. A current provider reading from the same capture can replace
// a stale local observation. Without a current local file, the account keeps
// the last reading until every window in it has reset. A file rewritten with
// every window reset drops that memory; a network reading taken after the
// rewrite is kept. A remembered reading, whatever its origin, is asked again
// once it is usageReadingTTL old or any window in it has reset; a file this
// listing just read is current and is not. A failed request holds the next one
// back for usageReadingTTL (usageEntry.ProbedAt).
//
// Network last, and only for that gap. Failure leaves the still-valid
// remembered windows as they were. The token never reaches the report.
// usageClient nil skips the network, which is how tests stay offline.
func (app *App) accountUsages(ctx context.Context, captured []account.Account, st *state.State) map[toolAccount]usageView {
	views, _ := app.accountUsagesProjected(ctx, captured, st, claudeUsageLegacy)
	return views
}

func (app *App) accountUsagesProjected(ctx context.Context, captured []account.Account, st *state.State, claudeMode claudeUsageMode) (map[toolAccount]usageView, *usageJSON) {
	now := app.Now()
	cache, writable := app.loadDisplayUsageCache(ctx)
	var legacyClaude []usageEntry
	if claudeMode.separatesClaude() {
		for _, entry := range cache.Entries {
			if entry.Tool == constants.ToolClaude && entry.Origin == constants.UsageOriginLocal {
				legacyClaude = append(legacyClaude, entry)
			}
		}
	}
	views, shared := app.projectLocalReadings(ctx, captured, st, now, &cache, nil, nil, claudeMode, nil)
	var probe []account.Account
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		if view := views[key]; view.managedCodexReplay {
			entry, _ := cache.byAccount(acc.Tool, acc.Name)
			if !view.replacedLocalUsage && (usageOld(view.ObservedAt, now) || view.hasElapsedCodexWindow) && app.usageClient != nil &&
				(entry.ProbedAt == nil || usageOld(*entry.ProbedAt, now)) {
				probe = append(probe, acc)
			}
			continue
		}
		if !views[key].empty() || len(views[key].Conflicts) != 0 {
			continue
		}
		entry, found := cache.byAccount(acc.Tool, acc.Name)
		fresh := []usagelimit.Window(nil)
		if found {
			fresh = usagelimit.Fresh(entry.Windows, now)
		}
		cached := cachedUsageView(entry, fresh, now)
		backedOff := found && entry.ProbedAt != nil && !usageOld(*entry.ProbedAt, now)
		current := found && len(fresh) == len(entry.Windows) && !usageOld(entry.ObservedAt, now)
		switch {
		case len(fresh) > 0 && (current || backedOff):
			views[key] = cached.withStatusline(views[key])
		case app.usageClient != nil && !backedOff && (claudeMode != claudeUsageSeparate || acc.Tool != constants.ToolClaude):
			probe = append(probe, acc)
		case len(fresh) > 0:
			views[key] = cached.withStatusline(views[key])
		}
	}
	if len(probe) > 0 {
		probed, failed := app.probeUsages(ctx, probe, now)
		for key := range failed {
			// Nothing came back: hold the next request back, on the entry the
			// listing shows or, with none, on an entry that shows nothing.
			entry, found := cache.byAccount(key.tool, key.account)
			if !found {
				entry = usageEntry{
					Tool: key.tool, Account: key.account, Origin: constants.UsageOriginRemote,
					Windows: []usagelimit.Window{},
				}
			}
			probedAt := now.UTC()
			entry.ProbedAt = &probedAt
			cache.upsert(entry)
		}
		for _, acc := range probe {
			key := toolAccount{acc.Tool, acc.Name}
			if view, ok := probed[key]; ok {
				views[key] = view.withStatusline(views[key])
				cache.upsert(usageEntry{
					Tool: key.tool, Account: key.account, Origin: constants.UsageOriginRemote,
					ObservedAt: view.ObservedAt, CapturedAt: acc.CapturedAt, Windows: view.Windows,
				})
				continue
			}
			if view, ok := views[key]; ok && view.statuslineFallback == nil {
				continue
			}
			entry, found := cache.byAccount(acc.Tool, acc.Name)
			if !found {
				continue
			}
			fresh := usagelimit.Fresh(entry.Windows, now)
			if len(fresh) == 0 {
				continue
			}
			views[key] = cachedUsageView(entry, fresh, now).withStatusline(views[key])
		}
	}
	if writable {
		for _, entry := range legacyClaude {
			if _, ok := cache.byAccount(entry.Tool, entry.Account); !ok {
				cache.upsert(entry)
			}
		}
		saveUsageCache(app.Paths.UsageCacheFile(), cache)
	}
	return views, shared
}

// cachedAccountUsages resolves the listing projection in memory only. The
// caller owns the loaded cache; this path neither probes nor persists it.
func (app *App) cachedAccountUsages(ctx context.Context, captured []account.Account, st *state.State, now time.Time, cache *usageCache, owners *sharedUsageOwners) map[toolAccount]usageView {
	beforeLocal := usageCache{Entries: slices.Clone(cache.Entries)}
	views := app.localAccountUsages(ctx, captured, st, now, cache, owners)
	replayCachedUsage(views, captured, now, cache)
	app.addClaudeStatuslineUsage(ctx, views, captured, now, cache, &beforeLocal, claudeUsageLegacy)
	return views
}

func replayCachedUsage(views map[toolAccount]usageView, captured []account.Account, now time.Time, cache *usageCache) map[toolAccount]usageView {
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		if !views[key].empty() || len(views[key].Conflicts) != 0 {
			continue
		}
		if entry, ok := cache.byAccount(acc.Tool, acc.Name); ok {
			if fresh := usagelimit.Fresh(entry.Windows, now); len(fresh) > 0 {
				views[key] = cachedUsageView(entry, fresh, now).withStatusline(views[key])
			}
		}
	}
	return views
}

type sharedUsageHome struct{ tool, path string }

type sharedUsageOwner struct {
	file, account      string
	modTime            time.Time
	record             *usagelimit.LocalRecord
	windows            []usagelimit.Window
	excluded           map[sharedUsageCopy][]usagelimit.Window
	handoffStart       time.Time
	ambiguousVersion   bool
	ignoreCacheVersion bool
}

type sharedUsageCopy struct {
	file, account string
	modTime       int64
}

func (owner sharedUsageOwner) sameVersion(reading usagelimit.Reading) bool {
	return owner.file == reading.Path && owner.modTime.Equal(reading.ModTime)
}

func (owner sharedUsageOwner) retains(reading usagelimit.Reading) bool {
	if owner.account == "" || owner.file != reading.Path {
		return false
	}
	if owner.record != nil && reading.Record != nil {
		return owner.record.Same(reading.Record)
	}
	return owner.sameVersion(reading)
}

func (owner sharedUsageOwner) versionCollision(reading usagelimit.Reading) bool {
	return owner.sameVersion(reading) && owner.record != nil && reading.Record != nil && !owner.record.Same(reading.Record)
}

// excludeCachedCopies keeps an exclusion only while that exact entry is
// present in the cache. A newer poll may reload the same on-disk copy.
func (owner sharedUsageOwner) excludeCachedCopies(cache *usageCache, tool string, reading usagelimit.Reading) map[sharedUsageCopy][]usagelimit.Window {
	var remaining map[sharedUsageCopy][]usagelimit.Window
	ambiguousCurrent := owner.sameVersion(reading) && owner.ambiguousVersion
	retained := owner.retains(reading)
	priorTime, currentTime := owner.modTime.UnixNano(), reading.ModTime.UnixNano()
	cache.Entries = slices.DeleteFunc(cache.Entries, func(entry usageEntry) bool {
		if entry.Tool != tool || entry.Origin != constants.UsageOriginLocal {
			return false
		}
		copy := sharedUsageCopy{file: entry.SourcePath, account: entry.Account, modTime: entry.ModTimeUnix}
		oldWindows, knownCopy := owner.excluded[copy]
		excluded := knownCopy && sameUsageWindows(oldWindows, entry.Windows)
		if entry.Account != owner.account && entry.SourcePath == owner.file && sameUsageWindows(owner.windows, entry.Windows) {
			// The disk cache has no record identity. While the exact handed-off
			// line still matches, copies between the observed versions are
			// ambiguous. Hide them from this projection and keep them on disk.
			inHandoff := !owner.handoffStart.IsZero() &&
				entry.ModTimeUnix >= owner.handoffStart.UnixNano() && entry.ModTimeUnix <= currentTime
			excluded = excluded || (!owner.ambiguousVersion && entry.ModTimeUnix == priorTime) ||
				(retained && !ambiguousCurrent && (entry.ModTimeUnix == currentTime || inHandoff))
		}
		if excluded {
			if remaining == nil {
				remaining = make(map[sharedUsageCopy][]usagelimit.Window)
			}
			remaining[copy] = entry.Windows
		}
		return excluded
	})
	return remaining
}

func sameUsageWindows(left, right []usagelimit.Window) bool {
	return slices.EqualFunc(left, right, func(a, b usagelimit.Window) bool {
		return a.ID == b.ID && a.Minutes == b.Minutes && a.UsedPercent == b.UsedPercent && a.ResetsAt.Equal(b.ResetsAt)
	})
}

// sharedUsageOwners remembers the last attributed record per shared home
// for the lifetime of a watch that tracks local ownership.
type sharedUsageOwners struct {
	homes        map[sharedUsageHome]sharedUsageOwner
	matchRecords bool
}

// localAccountUsages applies the listing's ownership, veto and reset rules to
// the caller's working cache without provider requests or persistence.
func (app *App) localAccountUsages(ctx context.Context, captured []account.Account, st *state.State, now time.Time, cache *usageCache, owners *sharedUsageOwners) map[toolAccount]usageView {
	projection := newLocalUsageProjection(cache, owners)
	app.resolveLocalUsage(ctx, captured, st, &projection, nil)
	return projection.views(now)
}

func (app *App) projectLocalReadings(ctx context.Context, captured []account.Account, st *state.State, now time.Time, cache *usageCache, owners *sharedUsageOwners, saved *localUsageProjection, claudeMode claudeUsageMode, managedFallback map[toolAccount]managedCodexReceipt) (map[toolAccount]usageView, *usageJSON) {
	cache.discardObsoleteProviderReadings(captured, now)
	beforeLocal := usageCache{Entries: slices.Clone(cache.Entries)}
	display := newLocalUsageProjection(cache, owners)
	display.claudeMode = claudeMode
	if claudeMode.separatesClaude() {
		// Legacy local records may have been assigned solely by shared selection.
		cache.Entries = slices.DeleteFunc(cache.Entries, func(e usageEntry) bool {
			return e.Tool == constants.ToolClaude && e.Origin == constants.UsageOriginLocal
		})
		if claudeMode == claudeUsageSeparate {
			display.separateSharedClaudeAt = now
		}
	}
	app.resolveLocalUsage(ctx, captured, st, &display, saved)
	if saved != nil {
		saved.complete(now, nil)
	}
	reading := display.sharedClaude
	shared := usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
		ObservedAt: reading.ModTime, Windows: usagelimit.Fresh(reading.Windows, now),
	}
	views := display.views(now)
	app.addClaudeStatuslineUsage(ctx, views, captured, now, cache, &beforeLocal, claudeMode)
	useCodexRecordTime := (owners != nil && owners.matchRecords) || os.Getenv(constants.QuotaPastWindowsEnv) == "1"
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		entry, found := beforeLocal.byAccount(key.tool, key.account)
		if !found || acc.CapturedAt.IsZero() || !entry.CapturedAt.Equal(acc.CapturedAt) {
			continue
		}
		local, ok := views[key]
		if local.statuslineLaterReset {
			continue
		}
		if !quotaRemoteCacheCurrent(entry, now) {
			if prior, valid := previousClaudeConflictReading(entry, local, now); valid {
				views[key] = prior
			} else if replay, valid := newerCachedClaudeReading(entry, local, now); valid {
				// Forecast reconciliation and quota picks use the original local observation.
				local.statuslineReplay = &replay
				views[key] = local
			} else {
				continue
			}
			cache.upsert(entry)
			if saved != nil {
				saved.cache.upsert(entry)
			}
			continue
		}
		if len(local.Conflicts) != 0 {
			cache.upsert(entry)
			views[key] = cachedUsageView(entry, entry.Windows, now).withStatusline(local)
			continue
		}
		projected, hasFile := display.newest[key]
		olderCodexRecord := useCodexRecordTime && acc.Tool == constants.ToolCodex && hasFile &&
			!projected.RecordedAt.IsZero() && projected.RecordedAt.Before(entry.ObservedAt)
		// Keep a shared file's cache assignment in ordinary listings.
		if !olderCodexRecord && (!ok || !usageOld(local.ObservedAt, now) ||
			hasFile && (!projected.owned || projected.ModTime.After(entry.ObservedAt))) {
			continue
		}
		cache.upsert(entry)
		views[key] = cachedUsageView(entry, entry.Windows, now).withStatusline(local)
	}
	display.projectManagedCodexReceipts(views, captured, now, managedFallback)
	return views, shared.report()
}

type claudeUsageMode uint8

const (
	claudeUsageLegacy claudeUsageMode = iota
	claudeUsageOwned
	claudeUsageSeparate
	claudeUsageExcluded
)

func (m claudeUsageMode) separatesClaude() bool {
	return m == claudeUsageOwned || m == claudeUsageSeparate
}

type localUsageProjection struct {
	claudeMode             claudeUsageMode
	cache                  *usageCache
	owners                 *sharedUsageOwners
	nextOwners             map[sharedUsageHome]sharedUsageOwner
	newest                 map[toolAccount]localUsageReading
	separateSharedClaudeAt time.Time
	sharedClaude           usagelimit.Reading
}

type localUsageReading struct {
	usagelimit.Reading
	owned bool
}

func newLocalUsageProjection(cache *usageCache, owners *sharedUsageOwners) localUsageProjection {
	p := localUsageProjection{cache: cache, owners: owners, newest: map[toolAccount]localUsageReading{}}
	if owners != nil {
		p.nextOwners = make(map[sharedUsageHome]sharedUsageOwner, len(owners.homes))
	}
	return p
}

func (p *localUsageProjection) tracksRecord(home sharedUsageHome) bool {
	return p.owners != nil && p.owners.matchRecords && home.tool == constants.ToolCodex
}

func (p *localUsageProjection) previousOwner(home sharedUsageHome, pathOwned bool) sharedUsageOwner {
	if p.owners == nil || pathOwned {
		return sharedUsageOwner{}
	}
	previous := p.owners.homes[home]
	if previous.account != "" && !p.tracksRecord(home) {
		// A concurrent listing may have cached this version under the new selection.
		p.cache.forgetOtherOwners(toolAccount{home.tool, previous.account}, previous.file, previous.modTime)
	}
	return previous
}

func (p *localUsageProjection) assign(ctx context.Context, keys *credentialKeys, ad adapter.Adapter, sharedHome sharedUsageHome, home usageHome, previous sharedUsageOwner, reading usagelimit.Reading, creator *adapter.ResidentAccount, readable bool) {
	matchRecords := p.tracksRecord(sharedHome)
	if previous.account != "" {
		if matchRecords {
			previous.ambiguousVersion = previous.ambiguousVersion || previous.versionCollision(reading)
			previous.excluded = previous.excludeCachedCopies(p.cache, sharedHome.tool, reading)
		}
		p.nextOwners[sharedHome] = previous
	}
	if !readable {
		return
	}
	accountName := home.accountForReading(reading, previous, p.cache)
	if accountName == "" {
		return
	}
	key := toolAccount{sharedHome.tool, accountName}
	if keys.vetoes(ctx, ad, key, creator) {
		p.cache.forget(key, reading)
		return
	}
	if p.owners != nil && !home.pathOwned {
		next := sharedUsageOwner{file: reading.Path, account: accountName, modTime: reading.ModTime}
		if matchRecords {
			next.record, next.excluded = reading.Record, previous.excluded
			next.windows = usagelimit.Normalize(reading.Windows)
			next.ambiguousVersion = previous.sameVersion(reading) && previous.ambiguousVersion
			if previous.retains(reading) {
				next.handoffStart = previous.handoffStart
			}
		}
		p.nextOwners[sharedHome] = next
	}
	if prev, exists := p.newest[key]; !exists || reading.ModTime.After(prev.ModTime) {
		p.newest[key] = localUsageReading{Reading: reading, owned: home.pathOwned}
	}
}

// resolveLocalUsage gives both projections the same bounded file observation.
func (app *App) resolveLocalUsage(ctx context.Context, captured []account.Account, st *state.State, display, saved *localUsageProjection) {
	if display.claudeMode == claudeUsageExcluded {
		captured = slices.DeleteFunc(slices.Clone(captured), func(acc account.Account) bool {
			return acc.Tool == constants.ToolClaude
		})
	}
	includeSharedClaude := display.claudeMode == claudeUsageSeparate ||
		(display.claudeMode == claudeUsageOwned && slices.ContainsFunc(captured, func(acc account.Account) bool {
			return acc.Tool == constants.ToolClaude
		}))
	homes := app.usageHomes(captured, st, includeSharedClaude)
	keys := &credentialKeys{app: app, captured: captured}
	for tool, candidates := range homes {
		if tool == constants.ToolClaude && display.claudeMode == claudeUsageExcluded {
			continue
		}
		ad, reader, ok := localUsageReader(tool)
		if !ok {
			continue
		}
		if tool == constants.ToolClaude && display.claudeMode.separatesClaude() {
			if statusline, ok := reader.(claudeUsageReader); ok {
				projectSeparateClaudeUsage(statusline, candidates, display, saved)
			}
			continue
		}
		for _, home := range candidates {
			sharedHome := sharedUsageHome{tool, home.path}
			previous := display.previousOwner(sharedHome, home.pathOwned)
			var receipt quotaHandoffReceipt
			if previous.account == "" && !home.pathOwned && display.tracksRecord(sharedHome) && len(app.quotaHandoff) > 0 {
				receipt = app.quotaHandoff[quotaPathDigest(home.path)]
				if !receipt.valid(app.Now(), captured) {
					receipt = quotaHandoffReceipt{}
				}
			}
			var savedPrevious sharedUsageOwner
			if saved != nil {
				savedPrevious = saved.previousOwner(sharedHome, home.pathOwned)
			}
			reading, creator, ok := readLocalUsage(reader, home.path, func(reading usagelimit.Reading) bool {
				displayPrevious := previous
				if receipt.Account != "" {
					displayPrevious = receipt.previousOwner(reading)
				}
				return !home.pathOwned && (home.accountForReading(reading, displayPrevious, display.cache) != "" ||
					(saved != nil && home.accountForReading(reading, savedPrevious, saved.cache) != ""))
			})
			displayAllowed := true
			if ok && receipt.Account != "" {
				previous = receipt.previousOwner(reading)
				if previous.account != "" {
					key := toolAccount{tool, previous.account}
					if keys.vetoes(ctx, ad, key, creator) {
						display.cache.forget(key, reading)
						displayAllowed = false
					}
				}
			}
			if displayAllowed {
				display.assign(ctx, keys, ad, sharedHome, home, previous, reading, creator, ok)
			}
			if saved != nil {
				saved.assign(ctx, keys, ad, sharedHome, home, savedPrevious, reading, creator, ok)
			}
		}
	}
}

func (p *localUsageProjection) views(now time.Time) map[toolAccount]usageView {
	local := make(map[toolAccount]usageView, len(p.newest))
	p.complete(now, local)
	return local
}

func (p *localUsageProjection) complete(now time.Time, local map[toolAccount]usageView) {
	if p.owners != nil {
		p.owners.homes = p.nextOwners
	}
	cache := p.cache
	for key, record := range p.newest {
		reading := record.Reading
		fresh := usagelimit.Fresh(reading.Windows, now)
		if len(fresh) == 0 {
			// The tool rewrote the file and every window in it has reset.
			// Forget the previous percents. A network reading taken after
			// that rewrite is newer, so it stays until it too resets.
			if prev, found := cache.byAccount(key.tool, key.account); found &&
				prev.Origin == constants.UsageOriginRemote &&
				!reading.ModTime.After(prev.ObservedAt) &&
				len(usagelimit.Fresh(prev.Windows, now)) > 0 {
				continue
			}
		}
		if local != nil {
			recordedAt := reading.RecordedAt
			if recordedAt.After(now) {
				recordedAt = time.Time{}
			}
			view := usageView{
				Source: constants.UsageSourceLocal, ObservedAt: reading.ModTime.UTC(),
				Windows:    usagelimit.Normalize(fresh),
				Delivery:   constants.UsageDeliveryLocalFile,
				RecordedAt: recordedAt,
			}
			view.retainElapsedCodexWindows(key.tool, reading.Windows, now)
			if !view.empty() || len(view.displayWindows) > 0 {
				local[key] = view
			}
		}
		entry := localUsageEntry(key, reading)
		if prev, found := cache.byAccount(key.tool, key.account); found &&
			prev.SourcePath == entry.SourcePath && prev.ModTimeUnix == entry.ModTimeUnix {
			// The same file again is not a new reading: keep the backoff.
			entry.ProbedAt = prev.ProbedAt
		}
		cache.upsert(entry)
	}
}

// localUsageEntry is the cache's memory of a local file's reading for key.
func localUsageEntry(key toolAccount, reading usagelimit.Reading) usageEntry {
	return usageEntry{
		Tool: key.tool, Account: key.account, Origin: constants.UsageOriginLocal,
		SourcePath: reading.Path, ModTimeUnix: reading.ModTime.UnixNano(),
		ObservedAt: reading.ModTime.UTC(), Windows: usagelimit.Normalize(reading.Windows),
	}
}

// recordSharedUsage runs before `kae use` switches tools: each shared usage
// home's current file is remembered under the account that is active now, so a
// listing that first comes after the switch does not attribute it to the new
// account. It is the cache write a listing would have made, under the same
// codex veto, and never overwrites a reading observed after the file. Best
// effort and lock-free like every usage cache write: any failure is ignored.
func (app *App) recordSharedUsage(ctx context.Context, st *state.State, targets map[string]string) {
	if st == nil {
		return
	}
	all, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return
	}
	var captured []account.Account
	for _, acc := range all {
		if _, switching := targets[acc.Tool]; switching {
			captured = append(captured, acc)
		}
	}
	cache, writable := loadUsageCache(app.Paths.UsageCacheFile())
	if !writable && app.nextQuotaHandoff == nil {
		return
	}
	cache.discardObsoleteProviderReadings(captured, app.Now())
	keys := &credentialKeys{app: app, captured: captured}
	changed := false
	for tool, candidates := range app.usageHomes(captured, st, false) {
		outgoing := st.Active[tool]
		handoff := tool == constants.ToolCodex && app.nextQuotaHandoff != nil
		sameTarget := outgoing == targets[tool]
		if outgoing == "" || (sameTarget && !handoff) {
			continue
		}
		ad, reader, ok := localUsageReader(tool)
		if !ok {
			continue
		}
		for _, home := range candidates {
			if home.pathOwned || home.account != outgoing {
				continue
			}
			needsReading := func(reading usagelimit.Reading) bool {
				_, seen := cache.bySource(reading.Path, reading.ModTime)
				return !seen
			}
			reading, creator, ok := readLocalUsage(reader, home.path, func(reading usagelimit.Reading) bool {
				return handoff || needsReading(reading)
			})
			if !ok {
				continue
			}
			if handoff {
				app.rememberQuotaHandoff(ctx, captured, keys, ad, home, reading, creator, &cache)
			}
			if sameTarget || !writable || !needsReading(reading) {
				continue
			}
			key := toolAccount{tool, outgoing}
			if keys.vetoes(ctx, ad, key, creator) {
				continue
			}
			if prev, found := cache.byAccount(tool, outgoing); found && prev.ObservedAt.After(reading.ModTime) {
				continue
			}
			cache.upsert(localUsageEntry(key, reading))
			changed = true
		}
	}
	if changed {
		saveUsageCache(app.Paths.UsageCacheFile(), cache)
	}
}

// localUsageReader is tool's adapter and its local usage reader, when it has one.
func localUsageReader(tool string) (adapter.Adapter, adapter.LocalUsage, bool) {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return nil, nil, false
	}
	reader, ok := ad.(adapter.LocalUsage)
	return ad, reader, ok
}

func readLocalUsage(reader adapter.LocalUsage, home string, wantCreator func(usagelimit.Reading) bool) (usagelimit.Reading, *adapter.ResidentAccount, bool) {
	if withCreator, ok := reader.(adapter.UsageCreator); ok {
		return withCreator.LocalUsageWithCreator(home, wantCreator)
	}
	reading, ok := reader.LocalUsage(home)
	return reading, nil, ok
}

func (home usageHome) accountForReading(reading usagelimit.Reading, previous sharedUsageOwner, cache *usageCache) string {
	if home.pathOwned {
		return home.account
	}
	if previous.retains(reading) {
		return previous.account
	}
	if previous.ignoreCacheVersion || previous.versionCollision(reading) {
		return home.account
	}
	if entry, found := cache.bySource(reading.Path, reading.ModTime); found {
		return entry.Account
	}
	return home.account
}

// usageHomes lists the directories that can hold a tool's own window record,
// and which account a newly written file there belongs to.
//
// The live home belongs to the active account, unless this process's
// environment points it at the current directory's pin store — then it
// belongs to the bound account, and an isolated pin owns it outright. Other
// homes are that account's global isolated home and every bound directory's
// config store. A shared store does not own the file: the account bound there
// is only the guess for a file kae has not seen before.
func (app *App) usageHomes(captured []account.Account, st *state.State, includeSharedClaude bool) map[string][]usageHome {
	byTool := map[string]map[string]usageHome{}
	add := func(tool string, home usageHome) {
		if home.path == "" {
			return
		}
		home.path = filepath.Clean(home.path)
		homes := byTool[tool]
		if homes == nil {
			homes = map[string]usageHome{}
			byTool[tool] = homes
		}
		if prev, ok := homes[home.path]; ok && (prev.pathOwned || !home.pathOwned) {
			return
		}
		homes[home.path] = home
	}
	active := map[string]string{}
	if st != nil {
		active = st.Active
	}
	var pinMode, pinID string
	var pinAccounts map[string]string
	if cwd, err := cwdAbs(); err == nil {
		if info, ok, ferr := readDirFragment(); ferr == nil && ok {
			pinMode, pinID, pinAccounts = info.Mode, paths.PinID(cwd), info.Accounts
		}
	}
	tools := map[string][]account.Account{}
	for _, acc := range captured {
		tools[acc.Tool] = append(tools[acc.Tool], acc)
	}
	if includeSharedClaude && len(tools[constants.ToolClaude]) == 0 {
		tools[constants.ToolClaude] = nil
	}
	for tool := range tools {
		ad, err := adapter.ForTool(tool)
		if err != nil {
			continue
		}
		homeOf, ok := ad.(adapter.UsageHome)
		if !ok {
			continue
		}
		live := homeOf.UsageHome(app.Env)
		owner := active[tool]
		pathOwned := false
		if acc, bound := pinAccounts[tool]; bound && pinID != "" {
			if dir, ok := app.modeStoreDir(pinMode, pinID, tool, acc); ok && filepath.Clean(dir) == filepath.Clean(live) {
				owner = acc
				pathOwned = modeStoreIsPerAccount(pinMode)
			}
		}
		if tool != constants.ToolClaude || claudeSharedRunAccount(app.Paths, live) == "" {
			add(tool, usageHome{path: live, account: owner, pathOwned: pathOwned})
		}
		if tool == constants.ToolClaude && includeSharedClaude {
			add(tool, usageHome{path: app.realToolHome(tool)})
		}
		for _, acc := range tools[tool] {
			add(tool, usageHome{
				path:      app.Paths.GlobalIsolatedHomeDir(tool, acc.Name),
				account:   acc.Name,
				pathOwned: true,
			})
		}
	}
	index := app.boundDirectoryIndex()
	if index.err == nil {
		for _, pin := range index.directories {
			info, exists, ferr := pin.readFragment()
			if ferr != nil || !exists {
				continue
			}
			for tool, acc := range info.Accounts {
				dir, bound := app.boundStoreDir(pin.PinID, tool, info)
				if !bound {
					continue
				}
				add(tool, usageHome{path: dir, account: acc, pathOwned: modeStoreIsPerAccount(info.Mode)})
			}
		}
	}
	out := map[string][]usageHome{}
	for tool, homes := range byTool {
		for _, home := range homes {
			out[tool] = append(out[tool], home)
		}
	}
	return out
}

// credentialKeys holds, per tool, the account key each captured credential
// names, read once per listing and only when a veto needs it. Through
// secret.Cached under the listing's read cache (accountReadings), a payload
// the freshness column already read is not read again.
type credentialKeys struct {
	app      *App
	captured []account.Account
	byTool   map[string]map[string]adapter.ResidentAccount
}

// vetoes reports whether a shared home's reading, about to be attributed to
// owner, was written under another captured account: the record's creator is
// not owner's account but is another captured account's of the same tool. Any
// key it cannot read leaves the reading attributed (docs/CLI.md § Subscription
// windows in listings, Codex veto).
func (k *credentialKeys) vetoes(ctx context.Context, ad adapter.Adapter, owner toolAccount, creator *adapter.ResidentAccount) bool {
	if creator == nil {
		return false
	}
	holder, ok := ad.(adapter.ResidentHolder)
	if !ok {
		return false
	}
	keys := k.forTool(ctx, holder, owner.tool)
	ownerKey, ok := keys[owner.account]
	if !ok || ownerKey.Same(*creator) {
		return false
	}
	for name, key := range keys {
		if name != owner.account && key.Same(*creator) {
			return true
		}
	}
	return false
}

// forTool reads the keys of tool's captured accounts on its first call. An
// account whose credential names no key, or cannot be read, is absent.
func (k *credentialKeys) forTool(ctx context.Context, holder adapter.ResidentHolder, tool string) map[string]adapter.ResidentAccount {
	if keys, ok := k.byTool[tool]; ok {
		return keys
	}
	keys := map[string]adapter.ResidentAccount{}
	if k.byTool == nil {
		k.byTool = map[string]map[string]adapter.ResidentAccount{}
	}
	k.byTool[tool] = keys
	be, err := k.app.secretBackend()
	if err != nil {
		return keys
	}
	be = secret.Cached(be)
	for _, acc := range k.captured {
		if acc.Tool != tool {
			continue
		}
		for _, name := range acc.ArtifactNames() {
			art := acc.Artifacts[name]
			if !art.Present {
				continue
			}
			data, found, err := be.Get(ctx, art.SecretRef)
			if err != nil || !found {
				continue
			}
			if key, ok := holder.CredentialAccount(data); ok {
				keys[acc.Name] = key
				break
			}
		}
	}
	return keys
}

// probeUsages asks for each account's windows and returns the readings, and
// the accounts whose request was sent and gave no reading. An account whose
// token is not eligible is in neither: it cost no request.
func (app *App) probeUsages(ctx context.Context, captured []account.Account, now time.Time) (map[toolAccount]usageView, map[toolAccount]bool) {
	be, err := app.secretBackend()
	if err != nil {
		return nil, nil
	}
	be = secret.Cached(be)
	type result struct {
		key       toolAccount
		view      usageView
		ok        bool
		attempted bool
	}
	results := make([]result, len(captured))
	var wg sync.WaitGroup
	for i, acc := range captured {
		wg.Add(1)
		go func(i int, acc account.Account) {
			defer wg.Done()
			view, ok, attempted := app.probeAccountUsage(ctx, be, acc, now)
			results[i] = result{key: toolAccount{acc.Tool, acc.Name}, view: view, ok: ok, attempted: attempted}
		}(i, acc)
	}
	wg.Wait()
	views := map[toolAccount]usageView{}
	failed := map[toolAccount]bool{}
	for _, r := range results {
		if r.ok {
			views[r.key] = r.view
		} else if r.attempted {
			failed[r.key] = true
		}
	}
	return views, failed
}

func (app *App) probeAccountUsage(ctx context.Context, be secret.Backend, acc account.Account, now time.Time) (view usageView, ok, attempted bool) {
	ad, err := adapter.ForTool(acc.Tool)
	if err != nil {
		return usageView{}, false, false
	}
	prober, isProber := ad.(adapter.UsageProber)
	if !isProber {
		return usageView{}, false, false
	}
	for _, name := range acc.ArtifactNames() {
		art := acc.Artifacts[name]
		if !art.Present {
			continue
		}
		data, found, err := be.Get(ctx, art.SecretRef)
		if err != nil || !found {
			continue
		}
		req, eligible := prober.ProbeUsage(data, now)
		if !eligible {
			continue
		}
		attempted = true
		reading, got, _, _ := app.doUsageProbe(ctx, prober, req, now, nil)
		if !got {
			continue
		}
		fresh := usagelimit.Fresh(reading.Windows, now)
		if len(fresh) == 0 {
			continue
		}
		return usageView{
			Source: constants.UsageSourceCache, ObservedAt: now.UTC(),
			Windows:  usagelimit.Normalize(fresh),
			Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: app.Now(),
		}, true, true
	}
	return usageView{}, false, attempted
}

func (app *App) doUsageProbe(ctx context.Context, prober adapter.UsageProber, req *http.Request, now time.Time, checkResponse func([]byte) bool) (reading usagelimit.Reading, ok bool, status int, rejected bool) {
	if app.usageClient == nil || !usageRequestAllowed(req) {
		return usagelimit.Reading{}, false, 0, false
	}
	resp, err := app.usageClient.Do(req.WithContext(ctx))
	if err != nil {
		return usagelimit.Reading{}, false, 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return usagelimit.Reading{}, false, resp.StatusCode, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, usageBodyLimit))
	// A reader may return the bytes that reach the cap and an error together.
	if checkResponse != nil && (len(body) == usageBodyLimit || err == nil && !checkResponse(body)) {
		return usagelimit.Reading{}, false, resp.StatusCode, true
	}
	if err != nil {
		return usagelimit.Reading{}, false, 0, false
	}
	reading, ok = prober.ParseUsageBody(body, now)
	return reading, ok, resp.StatusCode, false
}

func usageRequestAllowed(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodGet || req.URL.Scheme != "https" {
		return false
	}
	switch req.URL.Hostname() {
	case "api.anthropic.com", "chatgpt.com":
		return true
	default:
		return false
	}
}

func newUsageClient() *http.Client {
	return &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func loadUsageCache(path string) (usageCache, bool) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{}}, true
	}
	if err != nil {
		return usageCache{}, false
	}
	var cache usageCache
	if json.Unmarshal(data, &cache) != nil || cache.SchemaVersion != constants.SchemaVersion {
		return usageCache{}, false
	}
	if cache.Entries == nil {
		cache.Entries = []usageEntry{}
	}
	return cache, true
}

func saveUsageCache(path string, cache usageCache) {
	cache.SchemaVersion = constants.SchemaVersion
	cache.normalize()
	if len(cache.Entries) == 0 {
		// Nothing to remember: create no file, but empty one a veto emptied.
		if _, err := os.Stat(path); err != nil {
			return
		}
	}
	next, err := patch.EncodeJSON(cache)
	if err != nil {
		return
	}
	if prev, err := os.ReadFile(path); err == nil && string(prev) == string(next) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = patch.WriteFileAtomic(path, next, 0o600)
}

func (c *usageCache) byAccount(tool, account string) (usageEntry, bool) {
	for _, entry := range c.Entries {
		if entry.Tool == tool && entry.Account == account {
			return entry, true
		}
	}
	return usageEntry{}, false
}

func (c *usageCache) discardObsoleteProviderReadings(accounts []account.Account, now time.Time) {
	captures := make(map[toolAccount]time.Time, len(accounts))
	for _, acc := range accounts {
		captures[toolAccount{acc.Tool, acc.Name}] = acc.CapturedAt
	}
	c.Entries = slices.DeleteFunc(c.Entries, func(entry usageEntry) bool {
		capturedAt, known := captures[toolAccount{entry.Tool, entry.Account}]
		return known && entry.Origin == constants.UsageOriginRemote && !entry.CapturedAt.IsZero() &&
			(!entry.CapturedAt.Equal(capturedAt) || entry.ObservedAt.Before(capturedAt) || entry.ObservedAt.After(now))
	})
}

func (c *usageCache) bySource(path string, mod time.Time) (usageEntry, bool) {
	if path == "" {
		return usageEntry{}, false
	}
	modNano := mod.UnixNano()
	for _, entry := range c.Entries {
		if entry.SourcePath == path && entry.ModTimeUnix == modNano {
			return entry, true
		}
	}
	return usageEntry{}, false
}

// forget drops key's entry when it remembers reading's file at any mtime: the
// file's creator does not change, so no reading of it belongs to the account.
func (c *usageCache) forget(key toolAccount, reading usagelimit.Reading) {
	for i, entry := range c.Entries {
		if entry.Tool == key.tool && entry.Account == key.account && entry.SourcePath == reading.Path {
			c.Entries = append(c.Entries[:i], c.Entries[i+1:]...)
			return
		}
	}
}

func (c *usageCache) forgetOtherOwners(key toolAccount, path string, modTime time.Time) {
	modNano := modTime.UnixNano()
	c.Entries = slices.DeleteFunc(c.Entries, func(entry usageEntry) bool {
		return entry.Tool == key.tool && entry.Account != key.account &&
			entry.SourcePath == path && entry.ModTimeUnix == modNano
	})
}

func (c *usageCache) upsert(entry usageEntry) {
	for i := range c.Entries {
		if c.Entries[i].Tool == entry.Tool && c.Entries[i].Account == entry.Account {
			c.Entries[i] = entry
			return
		}
	}
	c.Entries = append(c.Entries, entry)
}

func (c *usageCache) normalize() {
	sort.Slice(c.Entries, func(i, j int) bool {
		if c.Entries[i].Tool != c.Entries[j].Tool {
			return c.Entries[i].Tool < c.Entries[j].Tool
		}
		return c.Entries[i].Account < c.Entries[j].Account
	})
}
