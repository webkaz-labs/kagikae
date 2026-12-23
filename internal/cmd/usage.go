package cmd

import (
	"context"
	"encoding/json"
	"io"
	"iter"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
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

// quotaDisplayFreshness is how long a window with a future recorded reset stays
// current for a reading other than a Codex App Server or verified previous
// reading (docs/CLI.md § Quota freshness deadlines).
const quotaDisplayFreshness = time.Hour

// usageOld reports whether a reading taken at observed is ten minutes old.
func usageOld(observed, now time.Time) bool { return now.Sub(observed) >= usageReadingTTL }

// usageBodyLimit caps a usage response. The windows are a small JSON object;
// anything larger is not a reading we asked for.
const usageBodyLimit = 1 << 20

// usageView is one account's windows as a listing will show them.
type usageView struct {
	Source                constants.UsageSource
	managedCodexReplay    bool
	appServerFallback     *usageView
	cacheOrigin           string
	ObservedAt            time.Time
	Windows               []usagelimit.Window
	Delivery              constants.UsageDelivery
	ResponseAt            time.Time
	claudeProviderAt      time.Time
	savedClaudeResponse   bool
	claudeResponseWindows []usagelimit.Window
	RecordedAt            time.Time
	Conflicts             []usagelimit.WindowConflict
	statuslineFallback    *statuslineFallback
	statuslineOmitted     *statuslineFallback
	statuslineFileAt      time.Time
	statuslineWindowAt    map[string]time.Time
	statusline            bool
	statuslineOmission    *statuslineFallback
	statuslineResets      []quotaPreviousPeriod
	claudeReplay          claudeReceiptReplay
	claudeDisplay         *claudeQuotaDisplay
	statuslineLaterReset  bool
	// statuslineRejected marks a provider reading kept in place of a rejected
	// statusline window; an old one still asks for a new provider reading.
	statuslineRejected    bool
	hasElapsedCodexWindow bool
	elapsedCodexFiveHour  bool
	displayWindows        []usagelimit.Window
	// codexRateLimit is set by the App Server receipt that supplied Windows.
	codexRateLimit codexRateLimitState
}

func (v usageView) empty() bool { return len(v.Windows) == 0 }

func (v usageView) untimedCodexRollout() bool {
	return v.RecordedAt.IsZero() && (v.Delivery == constants.UsageDeliveryLocalFile || v.cacheOrigin == constants.UsageOriginLocal)
}

func (v *usageView) retainElapsedCodexWindows(tool string, windows []usagelimit.Window, now time.Time) {
	if tool != constants.ToolCodex || len(windows) <= len(v.Windows) {
		return
	}
	v.elapsedCodexFiveHour = hasElapsedFiveHour(windows, now)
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

func hasElapsedFiveHour(windows []usagelimit.Window, now time.Time) bool {
	return slices.ContainsFunc(windows, func(window usagelimit.Window) bool {
		return window.ID == constants.UsageWindowFiveHour && (window.Minutes == 0 || window.Minutes == 300) &&
			usagelimit.ValidPercent(window.UsedPercent) && window.ResetElapsed(now)
	})
}

// reportsFiveHour reports a reading with a five-hour window, current or
// elapsed, which makes that window required (checkRequiredWindows).
func (v usageView) reportsFiveHour() bool {
	return v.elapsedCodexFiveHour || slices.ContainsFunc(v.Windows, func(window usagelimit.Window) bool {
		return window.ID == constants.UsageWindowFiveHour
	})
}

func cachedUsageView(entry usageEntry, fresh []usagelimit.Window, now time.Time) usageView {
	view := usageView{
		Source: constants.UsageSourceCache, ObservedAt: entry.ObservedAt,
		Windows: usagelimit.Normalize(fresh), Delivery: constants.UsageDeliveryCacheReplay, cacheOrigin: entry.Origin,
		RecordedAt: entry.codexRolloutRecordedAt(now), claudeProviderAt: entry.claudeProviderReceiptAt(now),
	}
	view.retainElapsedCodexWindows(entry.Tool, entry.Windows, now)
	view.elapsedCodexFiveHour = view.elapsedCodexFiveHour || entry.Tool == constants.ToolCodex && entry.CodexFiveHourElapsed
	return view
}

func (v usageView) report() *usageJSON {
	if display := v.claudeDisplay; display != nil {
		v = display.reading
	}
	windows := v.Windows
	if len(v.displayWindows) != 0 {
		windows = v.displayWindows
	}
	if len(windows) == 0 && len(v.Conflicts) == 0 && v.statuslineFallback == nil {
		return nil
	}
	conflicts := unresolvedStatuslineConflicts(v.Conflicts, windows)
	resolvedDispute := len(conflicts) < len(v.Conflicts)
	includePreviousVerified := os.Getenv(constants.ClaudePreviousVerifiedEnv) == "1"
	if includePreviousVerified && resolvedDispute && v.Delivery == constants.UsageDeliveryCacheReplay && !v.ResponseAt.IsZero() &&
		!slices.ContainsFunc(windows, func(w usagelimit.Window) bool { return !w.ResetsAt.After(v.ResponseAt) }) {
		v.ObservedAt = v.ResponseAt
		v.claudeReplay = currentClaudeReplay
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
		if received := v.appServerReceiptForJSON(); !received.IsZero() {
			observation.AppServerReceivedAt = received.Format(time.RFC3339Nano)
		}
		if v.Delivery == constants.UsageDeliveryCacheReplay && !v.claudeProviderAt.IsZero() && len(windows) != 0 {
			observation.ClaudeProviderReceivedAt = v.claudeProviderAt.Format(time.RFC3339Nano)
		}
		if v.Delivery == constants.UsageDeliveryRemoteResponse && !v.ResponseAt.IsZero() {
			observation.TimeBasis = constants.UsageTimeBasisClientResponse
			observation.At = v.ResponseAt.UTC().Format(time.RFC3339Nano)
			if v.savedClaudeResponse && len(windows) != 0 {
				observation.ClaudeProviderReceivedAt = observation.At
			}
		}
		localFile := v.Source == constants.UsageSourceLocal && v.Delivery == constants.UsageDeliveryLocalFile
		localReplay := v.Delivery == constants.UsageDeliveryCacheReplay && v.cacheOrigin == constants.UsageOriginLocal
		if (localFile || localReplay) && !v.RecordedAt.IsZero() && os.Getenv(constants.UsageRecordedAtEnv) == "1" {
			observation.RecordedAt = v.RecordedAt.UTC().Format(time.RFC3339Nano)
		}
	}
	normalized := usagelimit.Normalize(windows)
	if normalized == nil {
		normalized = []usagelimit.Window{}
	}
	verifiedReplay := v.claudeReplay == historicalClaudeReplay || v.claudeReplay == currentClaudeReplay && resolvedDispute
	report := &usageJSON{
		StatuslineFallback: v.statuslineFallback,
		PreviousVerified:   verifiedReplay && includePreviousVerified,
		Conflicts:          conflicts,
		Source:             v.Source, ObservedAt: observed,
		Windows:            normalized,
		Observation:        observation,
		cacheOrigin:        v.cacheOrigin,
		recordedAt:         v.RecordedAt,
		observedAt:         v.ObservedAt,
		windowRecordedAt:   v.statuslineWindowAt,
		claudeReplay:       v.claudeReplay,
		verifiedReplay:     verifiedReplay,
		managedCodexReplay: v.managedCodexReplay,
	}
	if v.appServerFallback != nil {
		report.appServerFallback = v.appServerFallback.report()
	}
	return report
}

func (v usageView) appServerReceiptForJSON() time.Time {
	if v.managedCodexReplay {
		return v.ObservedAt.UTC()
	}
	return time.Time{}
}

// usageObservation describes delivery, not provider freshness or forecast eligibility.
type usageObservation struct {
	Delivery                 constants.UsageDelivery  `json:"delivery"`
	TimeBasis                constants.UsageTimeBasis `json:"time_basis"`
	At                       string                   `json:"at,omitempty"`
	RecordedAt               string                   `json:"recorded_at,omitempty"`
	AppServerReceivedAt      string                   `json:"app_server_received_at,omitempty"`
	ClaudeProviderReceivedAt string                   `json:"claude_provider_received_at,omitempty"`
}

// usageJSON is the additive `usage` object on account and status rows.
type usageJSON struct {
	StatuslineFallback *statuslineFallback                  `json:"statusline_fallback,omitempty"`
	PreviousVerified   bool                                 `json:"previous_verified,omitempty"`
	Conflicts          []usagelimit.WindowConflict          `json:"window_conflicts,omitempty"`
	Source             constants.UsageSource                `json:"source"`
	ObservedAt         string                               `json:"observed_at,omitempty"`
	Windows            reportschema.List[usagelimit.Window] `json:"windows"`
	Observation        *usageObservation                    `json:"observation,omitempty"`
	FreshUntil         string                               `json:"fresh_until,omitempty"`
	DisplayFreshUntil  string                               `json:"display_fresh_until,omitempty"`
	cacheOrigin        string
	recordedAt         time.Time
	observedAt         time.Time
	windowRecordedAt   map[string]time.Time
	claudeReplay       claudeReceiptReplay
	// verifiedReplay is the verified previous reading that PreviousVerified
	// reports only to consumers who opt in.
	verifiedReplay     bool
	managedCodexReplay bool
	appServerFallback  *usageJSON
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

func (u *usageJSON) withoutFutureQuotaEvidence(now time.Time) *usageJSON {
	for u != nil && (u.managedCodexReplay || u.Source == constants.UsageSourceAppServer) && u.readingAt().After(now) {
		u = u.appServerFallback
	}
	return u.withoutFutureRolloutTime(now).withoutFutureClaudeReplay(now)
}

func (u *usageJSON) withoutFutureRolloutTime(now time.Time) *usageJSON {
	if u == nil || !u.recordedAt.After(now) {
		return u
	}
	usage := *u
	usage.recordedAt = time.Time{}
	if u.Observation != nil && u.Observation.RecordedAt != "" {
		observation := *u.Observation
		observation.RecordedAt = ""
		usage.Observation = &observation
	}
	return &usage
}

type claudeReceiptReplay uint8

const (
	noClaudeReplay claudeReceiptReplay = iota
	currentClaudeReplay
	historicalClaudeReplay
)

func (u *usageJSON) withoutFutureClaudeReplay(now time.Time) *usageJSON {
	if u == nil {
		return nil
	}
	if u.claudeReplay != noClaudeReplay {
		if u.readingAt().After(now) {
			return nil
		}
		if f := u.StatuslineFallback; f != nil && f.ObservedAt.After(now) {
			usage := *u
			usage.StatuslineFallback = nil
			u = &usage
		}
	}
	if conflicts, changed := quotaConflictsThrough(u.Conflicts, now); changed {
		usage := *u
		usage.Conflicts = conflicts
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

type rolloutTimestamp string

func (at *rolloutTimestamp) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil {
		value = ""
	}
	*at = rolloutTimestamp(value)
	return nil
}

type usageEntry struct {
	Tool                  string                  `json:"tool"`
	Account               string                  `json:"account"`
	Origin                string                  `json:"origin"`
	SourcePath            string                  `json:"source_path,omitempty"`
	ModTimeUnix           int64                   `json:"mod_time_unix,omitempty"`
	ObservedAt            time.Time               `json:"observed_at"`
	RecordedAt            rolloutTimestamp        `json:"recorded_at,omitempty"`
	CapturedAt            time.Time               `json:"captured_at,omitzero"`
	ResponseAt            time.Time               `json:"response_at,omitzero"`
	SnapshotAt            time.Time               `json:"snapshot_at,omitzero"`
	Windows               []usagelimit.Window     `json:"windows"`
	CodexFiveHourElapsed  bool                    `json:"codex_five_hour_elapsed,omitempty"`
	ClaudeCaptureVerified bool                    `json:"claude_capture_verified,omitempty"`
	ClaudePreviousPeriod  *claudePreviousReceipt  `json:"claude_previous_period,omitempty"`
	ClaudePreviousPeriods []claudePreviousReceipt `json:"claude_previous_periods,omitempty"`
	ClaudeHistoryCutoff   *claudeHistoryCutoff    `json:"claude_history_cutoff,omitempty"`
	// ProbedAt is when a usage request for this account last failed. It holds
	// the next request back for usageReadingTTL. A new reading replaces the
	// entry and clears it.
	ProbedAt        *time.Time `json:"probed_at,omitempty"`
	ProbeCapturedAt time.Time  `json:"probe_captured_at,omitzero"`
	// providerResponse is set by the writer that received this response.
	providerResponse bool
}

func (entry usageEntry) providerReceiptTimesOrdered(now time.Time) bool {
	return !entry.CapturedAt.IsZero() && !entry.ObservedAt.Before(entry.CapturedAt) &&
		!entry.ResponseAt.Before(entry.ObservedAt) && !entry.SnapshotAt.Before(entry.ResponseAt) &&
		!entry.SnapshotAt.After(now)
}

// accountReadings is what the inventory listings call: each account's
// credential state and subscription windows, under one secret read cache so the
// usage veto reuses the payloads the freshness column read.
func (app *App) accountReadings(ctx context.Context, captured []account.Account, st *state.State, includePrevious bool) []accountItem {
	ctx = secret.EnsureReadCache(ctx)
	views, _, previous := app.accountUsagesProjected(ctx, captured, st, configuredClaudeUsageMode(""))
	items := accountItems(st, captured, app.capturedCredentialStates(ctx, captured), views)
	if includePrevious {
		app.projectAccountQuotaHistory(ctx, items, captured, views, previous, app.Now(), accountQuotaHistoryOptions{})
	}
	return items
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
	views, _, _ := app.accountUsagesProjected(ctx, captured, st, claudeUsageLegacy)
	return views
}

func (app *App) accountUsagesProjected(ctx context.Context, captured []account.Account, st *state.State, claudeMode claudeUsageMode) (map[toolAccount]usageView, *usageJSON, usageCache) {
	acquisition := make(quotaAcquisition)
	defer acquisition.release()
	if app.usageClient != nil {
		acquisition.take(ctx, app, captured)
	}
	now := app.Now()
	cache, writable := app.loadDisplayUsageCache(ctx)
	base := slices.Clone(cache.Entries)
	admissionCache := usageCache{Entries: base}
	beforeLocal := usageCache{Entries: slices.Clone(base)}
	beforeLocal.discardObsoleteProviderReadings(captured, now)
	var legacyClaude []usageEntry
	if claudeMode.separatesClaude() {
		for _, entry := range cache.Entries {
			if entry.Tool == constants.ToolClaude && entry.Origin == constants.UsageOriginLocal {
				legacyClaude = append(legacyClaude, entry)
			}
		}
	}
	views, shared := app.projectLocalReadings(ctx, captured, st, now, &cache, nil, nil, claudeMode, nil)
	projectedHistory := usageCache{Entries: slices.Clone(cache.Entries)}
	var probe, codexProbe []account.Account
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		if acc.Tool == constants.ToolCodex {
			entry, _ := cache.byAccount(key.tool, key.account)
			view := listingCodexFallback(views[key], entry, now)
			if !view.empty() {
				views[key] = view
			}
			prior, _ := beforeLocal.byAccount(key.tool, key.account)
			if prior.codexBackedOff(acc.CapturedAt, now) && !view.RecordedAt.After(*prior.ProbedAt) {
				entry.Tool, entry.Account = key.tool, key.account
				entry.ProbedAt, entry.ProbeCapturedAt = prior.ProbedAt, prior.ProbeCapturedAt
				cache.upsert(entry)
			}
			if writable && acquisition[acc.Tool] != nil && !acc.CapturedAt.IsZero() && !acc.CapturedAt.After(now) &&
				!entry.codexBackedOff(acc.CapturedAt, now) && listingCodexQuotaDue(view, now) {
				codexProbe = append(codexProbe, acc)
			}
			continue
		}
		prior, _ := beforeLocal.byAccount(key.tool, key.account)
		admissionEntry, _ := admissionCache.byAccount(key.tool, key.account)
		if admissionEntry.claudeAcquisitionFrontier(acc.CapturedAt).After(now) {
			cache.upsert(admissionEntry)
			continue
		}
		local := views[key]
		if acc.Tool == constants.ToolClaude && claudeMode == claudeUsageOwned && writable && app.usageClient != nil &&
			!acquisition.blocked(acc.Tool) && (local.statusline || local.statuslineRejected || local.Delivery == constants.UsageDeliveryLocalFile && canonicalClaudeQuotaCapture(acc)) &&
			!acc.CapturedAt.IsZero() && !acc.CapturedAt.After(now) &&
			(listingClaudeWindowGap(local, now) || usageOld(local.ObservedAt, now)) {
			switch {
			case prior.ProbedAt != nil && !prior.ProbedAt.Before(acc.CapturedAt) && !prior.ProbedAt.After(now) && !usageOld(*prior.ProbedAt, now):
				cache.markFailedProbe(key, acc.CapturedAt, *prior.ProbedAt)
			case prior.CapturedAt.Equal(acc.CapturedAt) && prior.Origin == constants.UsageOriginRemote &&
				(verifiedClaudeReceipt(prior, now) && quotaRemoteCacheCurrent(prior, now) || (local.statusline || local.statuslineRejected) &&
					(!usageOld(prior.ObservedAt, now) || !prior.ResponseAt.After(now) && !usageOld(prior.ResponseAt, now))):
				cache.upsert(prior)
			default:
				probe = append(probe, acc)
			}
			continue
		}
		if !local.empty() || local.statuslineOmission != nil || len(local.Conflicts) != 0 || local.claudeDisplay.isReplay() {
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
		case app.usageClient != nil && !acquisition.blocked(acc.Tool) && !backedOff && (claudeMode != claudeUsageSeparate || acc.Tool != constants.ToolClaude):
			probe = append(probe, acc)
		case len(fresh) > 0:
			views[key] = cached.withStatusline(views[key])
		}
	}
	codexNotBefore := now
	var receipts map[string]managedCodexReceipt
	if len(codexProbe) > 0 {
		codexProbe, codexNotBefore, receipts = app.tryListingCodexServers(ctx, codexProbe, now, &cache)
		probe = append(probe, codexProbe...)
	}
	if len(probe) > 0 {
		probed, failed := app.probeUsages(ctx, probe, st, now, codexNotBefore)
		snapshotAt := app.Now().UTC()
		for _, acc := range probe {
			key := toolAccount{acc.Tool, acc.Name}
			if attemptedAt, ok := failed[key]; ok && !attemptedAt.After(snapshotAt) {
				cache.markFailedProbe(key, acc.CapturedAt, attemptedAt)
			}
			prior, _ := beforeLocal.byAccount(key.tool, key.account)
			admissionEntry, _ := admissionCache.byAccount(key.tool, key.account)
			if view, ok := probed[key]; ok && (!view.savedClaudeResponse ||
				!snapshotAt.Before(view.ResponseAt) && !admissionEntry.claudeAcquisitionFrontier(acc.CapturedAt).After(view.ResponseAt)) {
				entry := usageEntry{
					Tool: key.tool, Account: key.account, Origin: constants.UsageOriginRemote,
					ObservedAt: view.ObservedAt, CapturedAt: acc.CapturedAt, Windows: view.Windows,
					CodexFiveHourElapsed: view.elapsedCodexFiveHour,
					providerResponse:     true,
				}
				if view.savedClaudeResponse {
					entry.recordClaudeReceipt(view.ResponseAt, snapshotAt)
					entry.recordClaudePreviousPeriods(prior, view.claudeResponseWindows)
				}
				if acc.Tool == constants.ToolClaude {
					if view.empty() {
						entry.ProbedAt = &entry.ObservedAt
					}
					local := views[key]
					verified := verifiedClaudeReceipt(entry, snapshotAt)
					switch {
					case verified && !local.statusline && local.Delivery == constants.UsageDeliveryLocalFile:
						views[key], _ = entry.projectClaudeConfigReceipt(acc, local, view, local.ObservedAt, snapshotAt)
					case view.empty():
						views[key] = local.withoutClaudeProviderReplay()
					default:
						views[key] = view.withClaudeStatusline(local, verified, view.ResponseAt, snapshotAt)
					}
					projectedHistory.upsert(entry)
				} else {
					views[key] = view.withStatusline(views[key])
				}
				cache.upsert(entry)
				continue
			}
			if view, ok := views[key]; ok && (view.statusline || view.statuslineFallback == nil) {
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
	app.finishListingCodexReceipts(ctx, receipts, &cache, views)
	if writable {
		for _, entry := range legacyClaude {
			if current, ok := cache.byAccount(entry.Tool, entry.Account); !ok || current.Origin == "" {
				if current.ProbedAt != nil {
					entry.ProbedAt, entry.ProbeCapturedAt = current.ProbedAt, current.ProbeCapturedAt
				}
				cache.upsert(entry)
			}
		}
		cache.commit(app.Paths.UsageCacheFile(), base, acquisition)
	}
	return views, shared, projectedHistory
}

func listingClaudeWindowGap(view usageView, now time.Time) bool {
	if len(view.Conflicts) > 0 {
		return true
	}
	if display := view.claudeDisplay; display.isReplay() && view.statuslineOmitted == nil {
		windows := display.reading.Windows
		if fallback := display.reading.statuslineFallback; fallback != nil && !fallback.PriorCallback &&
			(fallback.ResetsAt.IsZero() || fallback.ResetsAt.After(now)) {
			windows = append(slices.Clone(windows), fallback.Window)
		}
		return !quotaHasClaudeWindows(windows)
	}
	return !quotaHasClaudeWindows(view.Windows)
}

func (c *usageCache) markFailedProbe(key toolAccount, capturedAt, at time.Time) {
	entry, found := c.byAccount(key.tool, key.account)
	if !found {
		entry = usageEntry{Tool: key.tool, Account: key.account, Origin: constants.UsageOriginRemote, Windows: []usagelimit.Window{}}
	}
	entry.ProbedAt = &at
	if key.tool == constants.ToolCodex {
		entry.ProbeCapturedAt = capturedAt
	}
	c.upsert(entry)
}

func (entry usageEntry) codexBackedOff(capturedAt, now time.Time) bool {
	return entry.ProbedAt != nil && !usageOld(*entry.ProbedAt, now) && !entry.ProbedAt.After(now) &&
		(entry.ProbeCapturedAt.IsZero() || entry.ProbeCapturedAt.Equal(capturedAt) && !entry.ProbedAt.Before(capturedAt))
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
		view := views[key]
		if !view.empty() || len(view.Conflicts) != 0 || view.claudeDisplay.isReplay() {
			continue
		}
		if entry, ok := cache.byAccount(acc.Tool, acc.Name); ok {
			if fresh := usagelimit.Fresh(entry.Windows, now); len(fresh) > 0 {
				cached := cachedUsageView(entry, fresh, now)
				if acc.Tool == constants.ToolClaude {
					views[key] = cached.withClaudeStatusline(view, verifiedClaudeReceipt(entry, now), entry.ResponseAt, now)
				} else {
					views[key] = cached.withStatusline(view)
				}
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
		for i, entry := range cache.Entries {
			if entry.Tool == constants.ToolClaude && entry.Origin == constants.UsageOriginLocal &&
				(entry.ClaudePreviousPeriod != nil || len(entry.ClaudePreviousPeriods) > 0 || entry.ClaudeHistoryCutoff != nil) {
				cache.Entries[i] = usageEntry{
					Tool: entry.Tool, Account: entry.Account, ClaudePreviousPeriod: entry.ClaudePreviousPeriod,
					ClaudePreviousPeriods: entry.ClaudePreviousPeriods,
					ClaudeHistoryCutoff:   entry.ClaudeHistoryCutoff,
					ProbedAt:              entry.ProbedAt, ProbeCapturedAt: entry.ProbeCapturedAt,
				}
			}
		}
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
	for _, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		entry, found := beforeLocal.byAccount(key.tool, key.account)
		if !found || acc.CapturedAt.IsZero() || !entry.CapturedAt.Equal(acc.CapturedAt) {
			continue
		}
		local, ok := views[key]
		// A rejected early reset's view already compared the record with the
		// provider reading.
		if local.statuslineLaterReset || local.statuslineRejected {
			continue
		}
		projected, hasFile := display.newest[key]
		recordedAt := projected.RecordedAt
		preferCodexProvider := acc.Tool == constants.ToolCodex && entry.Origin == constants.UsageOriginRemote && hasFile &&
			(recordedAt.IsZero() || recordedAt.After(now) || recordedAt.Before(entry.ObservedAt))
		claudeConfigReading := acc.Tool == constants.ToolClaude && hasFile && projected.owned &&
			(!ok || local.Delivery == constants.UsageDeliveryLocalFile) && !local.statusline
		if claudeConfigReading {
			if canonicalClaudeQuotaCapture(acc) && verifiedClaudeReceipt(entry, now) {
				provider := cachedUsageView(entry, usagelimit.Fresh(entry.Windows, now), now)
				view, keepProvider := entry.projectClaudeConfigReceipt(acc, local, provider, projected.ModTime, now)
				views[key] = view
				if keepProvider {
					cache.upsert(entry)
					if saved != nil {
						saved.cache.upsert(entry)
					}
				} else {
					cache.keepClaudeProviderSiblings(acc, entry, now)
					if saved != nil {
						saved.cache.keepClaudeProviderSiblings(acc, entry, now)
					}
				}
			}
			continue
		}
		if preferCodexProvider {
			if fresh := usagelimit.Fresh(entry.Windows, now); len(fresh) > 0 {
				cache.upsert(entry)
				if saved != nil {
					saved.cache.upsert(entry)
				}
				views[key] = cachedUsageView(entry, fresh, now)
				continue
			}
		}
		if local.claudeDisplay == nil {
			if replay, valid := reconcileClaudeProviderReading(entry, local, now); valid {
				local.claudeDisplay = &claudeQuotaDisplay{reading: replay, replay: true}
				views[key] = local
				cache.upsert(entry)
				if saved != nil {
					saved.cache.upsert(entry)
				}
				continue
			}
		}
		if !quotaRemoteCacheCurrent(entry, now) {
			continue
		}
		if acc.Tool == constants.ToolClaude && (local.statuslineOmission != nil || len(local.Conflicts) != 0) {
			cache.upsert(entry)
			views[key] = cachedUsageView(entry, entry.Windows, now).withClaudeStatusline(local, verifiedClaudeReceipt(entry, now), entry.ResponseAt, now)
			continue
		}
		// Keep a shared file's cache assignment in ordinary listings.
		if !ok || !usageOld(local.ObservedAt, now) ||
			hasFile && (!projected.owned || projected.ModTime.After(entry.ObservedAt)) {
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
		entry := localUsageEntry(key, reading, now)
		if prev, found := cache.byAccount(key.tool, key.account); found {
			if prev.SourcePath == entry.SourcePath && prev.ModTimeUnix == entry.ModTimeUnix {
				// The same file again is not a new reading: keep the backoff.
				entry.ProbedAt, entry.ProbeCapturedAt = prev.ProbedAt, prev.ProbeCapturedAt
			}
		}
		cache.upsert(entry)
	}
}

// localUsageEntry is the cache's memory of a local file's reading for key.
func localUsageEntry(key toolAccount, reading usagelimit.Reading, now time.Time) usageEntry {
	entry := usageEntry{
		Tool: key.tool, Account: key.account, Origin: constants.UsageOriginLocal,
		SourcePath: reading.Path, ModTimeUnix: reading.ModTime.UnixNano(),
		ObservedAt: reading.ModTime.UTC(), Windows: usagelimit.Normalize(reading.Windows),
	}
	if key.tool == constants.ToolCodex && usableRolloutRecordedAt(reading.RecordedAt, reading.ModTime, now) {
		entry.RecordedAt = rolloutTimestamp(reading.RecordedAt.UTC().Format(time.RFC3339Nano))
	}
	return entry
}

func usableRolloutRecordedAt(at, modifiedAt, now time.Time) bool {
	return !at.IsZero() && !at.After(modifiedAt) && !at.After(now)
}

func (entry usageEntry) codexRolloutRecordedAt(now time.Time) time.Time {
	if entry.Tool != constants.ToolCodex || entry.Origin != constants.UsageOriginLocal ||
		entry.SourcePath == "" || entry.ModTimeUnix == 0 || entry.RecordedAt == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, string(entry.RecordedAt))
	if err != nil || !usableRolloutRecordedAt(at, time.Unix(0, entry.ModTimeUnix), now) {
		return time.Time{}
	}
	return at.UTC()
}

func (cache *usageCache) sharedSwitchEntry(key toolAccount, reading usagelimit.Reading, capturedAt, now time.Time) (usageEntry, bool) {
	entry := localUsageEntry(key, reading, now)
	recordedAt := entry.codexRolloutRecordedAt(now)
	if owner, found := cache.bySource(reading.Path, reading.ModTime); found {
		if owner.Tool != key.tool || owner.Account != key.account || owner.Origin != constants.UsageOriginLocal ||
			recordedAt.IsZero() || !owner.codexRolloutRecordedAt(now).IsZero() ||
			!sameUsageWindows(usagelimit.Normalize(owner.Windows), entry.Windows) {
			return usageEntry{}, false
		}
		owner.RecordedAt = entry.RecordedAt
		return owner, true
	}
	prior, found := cache.byAccount(key.tool, key.account)
	if !found {
		return entry, true
	}
	if prior.ObservedAt.After(reading.ModTime) {
		return usageEntry{}, false
	}
	if key.tool == constants.ToolCodex {
		if prior.Origin == constants.UsageOriginRemote && !capturedAt.IsZero() && prior.CapturedAt.Equal(capturedAt) &&
			(recordedAt.IsZero() || recordedAt.Before(prior.ObservedAt)) && len(usagelimit.Fresh(prior.Windows, now)) > 0 {
			prior.SourcePath, prior.ModTimeUnix = entry.SourcePath, entry.ModTimeUnix
			return prior, true
		}
		if prior.codexBackedOff(capturedAt, now) {
			sameReading := prior.Origin == constants.UsageOriginLocal && entry.SourcePath == prior.SourcePath &&
				(recordedAt.IsZero() || recordedAt.Equal(prior.codexRolloutRecordedAt(now))) &&
				sameUsageWindows(usagelimit.Normalize(prior.Windows), entry.Windows)
			if sameReading || !recordedAt.IsZero() && !recordedAt.After(*prior.ProbedAt) {
				entry.ProbedAt, entry.ProbeCapturedAt = prior.ProbedAt, prior.ProbeCapturedAt
			}
		}
	}
	return entry, true
}

// recordSharedUsage runs before `kae use` switches tools: each shared usage
// home's current file is remembered under the account that is active now, so a
// listing that first comes after the switch does not attribute it to the new
// account. It is the cache write a listing would have made, under the same
// codex veto, and never overwrites a reading observed after the file. Best
// effort: any failure is ignored.
func (app *App) recordSharedUsage(ctx context.Context, st *state.State, targets map[string]string) {
	if st == nil {
		return
	}
	all, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return
	}
	var captured []account.Account
	captures := make(map[string]time.Time)
	for _, acc := range all {
		if _, switching := targets[acc.Tool]; switching {
			captured = append(captured, acc)
			if st.Active[acc.Tool] == acc.Name {
				captures[acc.Tool] = acc.CapturedAt
			}
		}
	}
	cache, writable := loadUsageCache(app.Paths.UsageCacheFile())
	if !writable && app.nextQuotaHandoff == nil {
		return
	}
	base := slices.Clone(cache.Entries)
	now := app.Now()
	cache.discardObsoleteProviderReadings(captured, now)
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
			key := toolAccount{tool, outgoing}
			capturedAt := captures[tool]
			reading, creator, ok := readLocalUsage(reader, home.path, func(reading usagelimit.Reading) bool {
				if handoff {
					return true
				}
				_, shouldRecord := cache.sharedSwitchEntry(key, reading, capturedAt, now)
				return shouldRecord
			})
			if !ok {
				continue
			}
			if handoff {
				app.rememberQuotaHandoff(ctx, captured, keys, ad, home, reading, creator, &cache)
			}
			if sameTarget || !writable {
				continue
			}
			entry, shouldRecord := cache.sharedSwitchEntry(key, reading, capturedAt, now)
			if !shouldRecord || keys.vetoes(ctx, ad, key, creator) {
				continue
			}
			cache.upsert(entry)
			changed = true
		}
	}
	if changed {
		commitUsageCache(app.Paths.UsageCacheFile(), base, cache.Entries)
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
	for name, data := range k.app.capturedPayloads(ctx, k.captured, tool) {
		if _, known := keys[name]; known {
			continue
		}
		if key, ok := holder.CredentialAccount(data); ok {
			keys[name] = key
		}
	}
	return keys
}

// capturedPayloads yields the saved payloads of tool's accounts, each with the name of
// its account, and none that kae cannot read.
func (app *App) capturedPayloads(ctx context.Context, captured []account.Account, tool string) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		be, err := app.secretBackend()
		if err != nil {
			return
		}
		be = secret.Cached(be)
		for _, acc := range captured {
			if acc.Tool != tool {
				continue
			}
			for _, name := range acc.ArtifactNames() {
				art := acc.Artifacts[name]
				if !art.Present {
					continue
				}
				if data, found, err := be.Get(ctx, art.SecretRef); err == nil && found && !yield(acc.Name, data) {
					return
				}
			}
		}
	}
}

// probeUsages asks for each account's windows and returns the readings, and
// the accounts whose request was sent and gave no reading. An account whose
// token is not eligible is in neither: it cost no request.
func (app *App) probeUsages(ctx context.Context, captured []account.Account, st *state.State, now, codexNotBefore time.Time) (map[toolAccount]usageView, map[toolAccount]time.Time) {
	be, err := app.secretBackend()
	if err == nil {
		be = secret.Cached(be)
	}
	codex := quotaCollector{app: app}
	codex.setQuotaCodexFileSources(true, true)
	type result struct {
		key         toolAccount
		view        usageView
		attemptedAt time.Time
	}
	results := make([]result, len(captured))
	var wg sync.WaitGroup
	for i, acc := range captured {
		if be == nil && (!app.claudeStoreQuotaEnabled() || !claudeStoreQuotaCandidate(acc)) {
			continue
		}
		wg.Add(1)
		go func(i int, acc account.Account) {
			defer wg.Done()
			outcome := result{key: toolAccount{acc.Tool, acc.Name}}
			if acc.Tool == constants.ToolCodex {
				outcome.view, outcome.attemptedAt = codex.probeListingCodexGET(ctx, be, acc, st, codexNotBefore)
			} else {
				view, _, attempted := app.probeAccountUsage(ctx, be, acc, now)
				outcome.view = view
				if attempted {
					outcome.attemptedAt = now.UTC()
				}
			}
			results[i] = outcome
		}(i, acc)
	}
	wg.Wait()
	views := map[toolAccount]usageView{}
	failed := map[toolAccount]time.Time{}
	for _, r := range results {
		if !r.view.empty() || r.view.savedClaudeResponse {
			views[r.key] = r.view
		} else if !r.attemptedAt.IsZero() {
			failed[r.key] = r.attemptedAt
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
	primary := credentialArtifactName(acc.Tool)
	savedClaude := acc.Tool == constants.ToolClaude && canonicalClaudeQuotaCapture(acc)
	if savedClaude {
		if acc.CapturedAt.After(now) {
			return usageView{}, false, false
		}
		held, _ := app.lockQuotaCapture(ctx, acc)
		if held == nil {
			return usageView{}, false, false
		}
		defer held.Release()
	}
	var savedRejected bool
	for _, name := range acc.ArtifactNames() {
		if be == nil {
			break
		}
		art := acc.Artifacts[name]
		if !art.Present || savedClaude && name != primary {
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
		reading, got, status, _ := app.doUsageProbe(ctx, prober, req, now, nil)
		receivedAt := app.Now().UTC()
		if receivedAt.Before(now) {
			return usageView{}, false, false
		}
		if !got {
			savedRejected = savedClaude && status == http.StatusUnauthorized
			continue
		}
		fresh := usagelimit.Fresh(reading.Windows, receivedAt)
		if len(fresh) == 0 && !savedClaude {
			continue
		}
		return usageView{
			Source: constants.UsageSourceCache, ObservedAt: now.UTC(),
			Windows:  usagelimit.Normalize(fresh),
			Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: receivedAt,
			savedClaudeResponse: savedClaude && name == primary, claudeResponseWindows: reading.Windows,
		}, true, true
	}
	if !savedClaude || attempted && !savedRejected {
		return usageView{}, false, attempted
	}
	if store := app.claudeStoreQuotaProbe(ctx, acc); store != nil {
		readContext, cancel := context.WithTimeout(ctx, claudeStoreQuotaBudget)
		defer cancel()
		reading, got, started, _ := store.read(readContext)
		receivedAt := app.Now().UTC()
		windows := usagelimit.Normalize(usagelimit.Fresh(reading.Windows, receivedAt))
		if !got || receivedAt.Before(now) || savedRejected && len(windows) == 0 {
			return usageView{}, false, attempted || started
		}
		return usageView{
			Source: constants.UsageSourceCache, ObservedAt: now.UTC(),
			Windows:  windows,
			Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: receivedAt,
			savedClaudeResponse: true, claudeResponseWindows: reading.Windows,
		}, true, true
	}
	return usageView{}, false, attempted
}

func canonicalClaudeQuotaCapture(acc account.Account) bool {
	primary := credentialArtifactName(constants.ToolClaude)
	auth := acc.Artifacts[primary]
	return !acc.CapturedAt.IsZero() && auth.Present && auth.SecretRef == account.SecretRef(constants.ToolClaude, acc.Name, primary)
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
	for i := range cache.Entries {
		cache.Entries[i].discardUnverifiedClaudeReceipt()
	}
	return cache, true
}

type usageEntryChange struct {
	before, after *usageEntry
}

// allows reports whether the current entry still carries the evidence the
// projection acted on. A concurrent backoff does not invalidate a new response
// or a decision to discard the original evidence.
func (change usageEntryChange) allows(current *usageEntry) bool {
	if reflect.DeepEqual(change.before, current) {
		return true
	}
	if current.ProbedAt == nil {
		return false
	}
	if change.before == nil {
		return current.hasNoReading() && change.newProviderReading()
	}
	reading := *current
	reading.ProbedAt = change.before.ProbedAt
	reading.ProbeCapturedAt = change.before.ProbeCapturedAt
	if !reflect.DeepEqual(change.before, &reading) {
		return false
	}
	return change.after == nil || change.newProviderReading() ||
		change.after.ProbedAt != nil && change.after.hasNoReading() && !change.before.hasNoReading()
}

func (change usageEntryChange) newProviderReading() bool {
	after := change.after
	if after == nil || !after.providerResponse || after.Origin != constants.UsageOriginRemote ||
		after.CapturedAt.IsZero() || after.ObservedAt.Before(after.CapturedAt) {
		return false
	}
	if len(after.Windows) == 0 {
		if after.ProbedAt == nil || !after.ProbedAt.Equal(after.ObservedAt) || !verifiedClaudeReceipt(*after, after.SnapshotAt) {
			return false
		}
	} else if after.ProbedAt != nil {
		return false
	}
	before := change.before
	return before == nil || after.ObservedAt.After(before.ObservedAt) &&
		(before.CapturedAt.IsZero() || after.CapturedAt.Equal(before.CapturedAt))
}

func (entry usageEntry) hasNoReading() bool {
	return (entry.Origin == "" || entry.Origin == constants.UsageOriginRemote) &&
		entry.SourcePath == "" && entry.ModTimeUnix == 0 && len(entry.Windows) == 0 && entry.ObservedAt.IsZero() &&
		entry.CapturedAt.IsZero() && entry.ResponseAt.IsZero() && entry.SnapshotAt.IsZero() &&
		entry.ClaudePreviousPeriod == nil && len(entry.ClaudePreviousPeriods) == 0 && entry.ClaudeHistoryCutoff == nil
}

type usageSourceVersion struct {
	path    string
	modTime int64
}

func (c *usageCache) commit(path string, base []usageEntry, acquisition quotaAcquisition) {
	entries := c.Entries
	for _, held := range acquisition {
		if held == nil {
			blocked := func(entry usageEntry) bool { return acquisition.blocked(entry.Tool) }
			base = slices.DeleteFunc(slices.Clone(base), blocked)
			entries = slices.DeleteFunc(slices.Clone(entries), blocked)
			break
		}
	}
	commitUsageCache(path, base, entries)
}

func (entry *usageEntry) localSourceVersion() usageSourceVersion {
	if entry == nil {
		return usageSourceVersion{}
	}
	remoteCodex := entry.Tool == constants.ToolCodex && entry.Origin == constants.UsageOriginRemote &&
		!entry.CapturedAt.IsZero() && !entry.ObservedAt.Before(entry.CapturedAt)
	if entry.Origin != constants.UsageOriginLocal && !remoteCodex {
		return usageSourceVersion{}
	}
	return usageSourceVersion{path: entry.SourcePath, modTime: entry.ModTimeUnix}
}

// commitUsageCache merges changes against the evidence the projection read.
// The lock follows the cache path so processes sharing state coordinate even
// with different runtime dirs.
func commitUsageCache(path string, base, projected []usageEntry) {
	before := make(map[toolAccount]*usageEntry, len(base))
	changes := make(map[toolAccount]usageEntryChange, len(base))
	for i, entry := range base {
		key := toolAccount{entry.Tool, entry.Account}
		before[key] = &base[i]
		changes[key] = usageEntryChange{before: &base[i]}
	}
	for i, entry := range projected {
		key := toolAccount{entry.Tool, entry.Account}
		change := changes[key]
		if reflect.DeepEqual(change.before, &projected[i]) {
			delete(changes, key)
			continue
		}
		change.after = &projected[i]
		changes[key] = change
	}
	if len(changes) == 0 {
		return
	}
	held, err := lock.Acquire(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return
	}
	defer held.Release()
	current, readable := loadUsageCache(path)
	if !readable {
		return
	}
	// A concurrent owner may be new or prevent a planned transfer. Preserve
	// its claim to the shared file version when merging a different account.
	concurrentLocalSources := make(map[usageSourceVersion]bool)
	for i, entry := range current.Entries {
		key := toolAccount{entry.Tool, entry.Account}
		if version := entry.localSourceVersion(); version.path != "" && !reflect.DeepEqual(before[key], &current.Entries[i]) {
			change, changed := changes[key]
			if !changed || version == change.after.localSourceVersion() || !change.allows(&current.Entries[i]) {
				concurrentLocalSources[version] = true
			}
		}
	}
	for key, change := range changes {
		if version := change.after.localSourceVersion(); concurrentLocalSources[version] && version != change.before.localSourceVersion() {
			delete(changes, key)
		}
	}
	entries := current.Entries[:0]
	for i, entry := range current.Entries {
		key := toolAccount{entry.Tool, entry.Account}
		change, changed := changes[key]
		delete(changes, key)
		if !changed || !change.allows(&current.Entries[i]) {
			entries = append(entries, entry)
		} else if change.after != nil {
			after := *change.after
			if after.ProbedAt != nil && after.hasNoReading() && entry.ProbedAt != nil && entry.ProbedAt.After(*after.ProbedAt) &&
				!reflect.DeepEqual(change.before, &entry) {
				after.ProbedAt, after.ProbeCapturedAt = entry.ProbedAt, entry.ProbeCapturedAt
			}
			entries = append(entries, after)
		}
	}
	for _, change := range changes {
		if change.before == nil {
			entries = append(entries, *change.after)
		}
	}
	current.Entries = entries
	saveUsageCache(path, current)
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
	for i, entry := range c.Entries {
		capturedAt, known := captures[toolAccount{entry.Tool, entry.Account}]
		if known && entry.Tool == constants.ToolCodex && entry.obsoleteProviderCapture(capturedAt, now) {
			if version := entry.localSourceVersion(); version.path != "" {
				c.Entries[i] = usageEntry{
					Tool: entry.Tool, Account: entry.Account, Origin: constants.UsageOriginLocal,
					SourcePath: version.path, ModTimeUnix: version.modTime, ObservedAt: time.Unix(0, version.modTime).UTC(),
				}
				continue
			}
		}
		if cutoff := entry.ClaudeHistoryCutoff; cutoff != nil {
			if known && !cutoff.CapturedAt.Equal(capturedAt) ||
				entry.claudeHistoryCutoff(cutoff.CapturedAt).IsZero() || now.Sub(cutoff.ObservedAt) >= quotaHistoryRetention {
				c.Entries[i].ClaudeHistoryCutoff = nil
			} else if entry.Origin == constants.UsageOriginRemote && len(entry.Windows) > 0 && entry.ObservedAt.After(now) {
				c.Entries[i] = usageEntry{
					Tool: entry.Tool, Account: entry.Account,
					ClaudePreviousPeriod: entry.ClaudePreviousPeriod, ClaudePreviousPeriods: entry.ClaudePreviousPeriods,
					ClaudeHistoryCutoff: cutoff,
				}
			}
		}
		discard := func(p *claudePreviousReceipt) bool {
			if known && !p.CapturedAt.Equal(capturedAt) {
				return true
			}
			validationAt := now
			if entry.SnapshotAt.After(validationAt) {
				validationAt = entry.SnapshotAt
			}
			if p.ObservedAt.After(validationAt) {
				validationAt = p.ObservedAt
			}
			return !entry.validClaudePreviousReceipt(p, validationAt)
		}
		if p := entry.ClaudePreviousPeriod; p != nil && discard(p) {
			c.Entries[i].ClaudePreviousPeriod = nil
		}
		if slices.ContainsFunc(entry.ClaudePreviousPeriods, func(p claudePreviousReceipt) bool { return discard(&p) }) {
			c.Entries[i].ClaudePreviousPeriods = slices.DeleteFunc(slices.Clone(entry.ClaudePreviousPeriods), func(p claudePreviousReceipt) bool {
				return discard(&p)
			})
		}
	}
	c.Entries = slices.DeleteFunc(c.Entries, func(entry usageEntry) bool {
		capturedAt, known := captures[toolAccount{entry.Tool, entry.Account}]
		if len(entry.Windows) == 0 && verifiedClaudeReceipt(entry, entry.SnapshotAt) && entry.CapturedAt.Equal(capturedAt) {
			return false
		}
		return known && entry.obsoleteProviderCapture(capturedAt, now)
	})
}

func (entry usageEntry) obsoleteProviderCapture(capturedAt, now time.Time) bool {
	return entry.Origin == constants.UsageOriginRemote && !entry.CapturedAt.IsZero() &&
		(!entry.CapturedAt.Equal(capturedAt) || entry.ObservedAt.Before(capturedAt) || entry.ObservedAt.After(now))
}

func (c *usageCache) bySource(path string, mod time.Time) (usageEntry, bool) {
	if path == "" {
		return usageEntry{}, false
	}
	version := usageSourceVersion{path: path, modTime: mod.UnixNano()}
	for _, entry := range c.Entries {
		if entry.localSourceVersion() == version {
			return entry, true
		}
	}
	return usageEntry{}, false
}

// forget drops key's entry when it remembers reading's file at any mtime: the
// file's creator does not change, so no reading of it belongs to the account.
func (c *usageCache) forget(key toolAccount, reading usagelimit.Reading) {
	for i, entry := range c.Entries {
		if entry.Tool == key.tool && entry.Account == key.account && entry.localSourceVersion().path == reading.Path {
			if entry.Origin == constants.UsageOriginRemote {
				c.Entries[i].SourcePath, c.Entries[i].ModTimeUnix = "", 0
			} else {
				c.Entries = slices.Delete(c.Entries, i, i+1)
			}
			break
		}
	}
}

func (c *usageCache) forgetOtherOwners(key toolAccount, path string, modTime time.Time) {
	version := usageSourceVersion{path: path, modTime: modTime.UnixNano()}
	remaining := c.Entries[:0]
	for _, entry := range c.Entries {
		if entry.Tool == key.tool && entry.Account != key.account && entry.localSourceVersion() == version {
			if entry.Origin == constants.UsageOriginLocal {
				continue
			}
			entry.SourcePath, entry.ModTimeUnix = "", 0
		}
		remaining = append(remaining, entry)
	}
	clear(c.Entries[len(remaining):])
	c.Entries = remaining
}

func (c *usageCache) upsert(entry usageEntry) {
	for i, prior := range c.Entries {
		if prior.Tool != entry.Tool || prior.Account != entry.Account {
			continue
		}
		if entry.Tool == constants.ToolClaude && entry.Origin == constants.UsageOriginLocal {
			entry.ClaudePreviousPeriod = prior.ClaudePreviousPeriod
			entry.ClaudePreviousPeriods = prior.ClaudePreviousPeriods
			entry.ClaudeHistoryCutoff = prior.ClaudeHistoryCutoff
		}
		if entry.Tool == constants.ToolCodex && entry.Origin == constants.UsageOriginRemote && entry.providerResponse &&
			entry.SourcePath == "" && !entry.CapturedAt.IsZero() && !entry.ObservedAt.Before(entry.CapturedAt) &&
			(prior.Origin == constants.UsageOriginLocal || prior.CapturedAt.Equal(entry.CapturedAt)) {
			version := prior.localSourceVersion()
			entry.SourcePath, entry.ModTimeUnix = version.path, version.modTime
		}
		c.Entries[i] = entry
		return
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
