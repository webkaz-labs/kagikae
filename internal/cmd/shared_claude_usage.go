package cmd

import (
	"context"
	"maps"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type claudeUsageReader interface {
	adapter.LocalUsage
	UsageRecordPath(string) string
}

type claudeUsageFileID struct{ device, inode uint64 }

func claudeUsageFile(info os.FileInfo) claudeUsageFileID {
	if info != nil && info.Mode().IsRegular() {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			return claudeUsageFileID{uint64(stat.Dev), stat.Ino}
		}
	}
	return claudeUsageFileID{}
}

func projectSeparateClaudeUsage(reader claudeUsageReader, homes []usageHome, display, saved *localUsageProjection) {
	type claim struct {
		account string
		reading usagelimit.Reading
	}
	readings := make([]usagelimit.Reading, len(homes))
	for i, home := range homes {
		if reading, ok := reader.LocalUsage(home.path); ok {
			readings[i] = reading
		}
	}
	claims := make(map[claudeUsageFileID]claim, len(homes))
	merge := func(id claudeUsageFileID, owner string, reading usagelimit.Reading) {
		if id.inode == 0 {
			return
		}
		previous, found := claims[id]
		if found && previous.account != owner {
			owner = ""
		}
		previous.account = owner
		if reading.Path != "" && newerClaudeUsage(reading, previous.reading) {
			previous.reading = reading
		}
		claims[id] = previous
	}
	for i, home := range homes {
		owner := ""
		if home.pathOwned {
			owner = home.account
		}
		reading := readings[i]
		opened := claudeUsageFile(reading.LocalFile)
		current, _ := os.Stat(reader.UsageRecordPath(home.path))
		currentID := claudeUsageFile(current)
		// An atomic statusline write between opens can leave aliases pointing
		// at a new inode. Metadata can veto ownership but cannot supply data.
		merge(currentID, owner, usagelimit.Reading{})
		if opened.inode == 0 || opened != currentID || current.Size() != reading.LocalFile.Size() || !current.ModTime().Equal(reading.ModTime) {
			reading = usagelimit.Reading{}
		}
		merge(opened, owner, reading)
	}
	for _, claim := range claims {
		if claim.reading.Path == "" {
			continue
		}
		if claim.account == "" {
			if !claim.reading.ModTime.After(display.separateSharedClaudeAt) && newerClaudeUsage(claim.reading, display.sharedClaude) {
				display.sharedClaude = claim.reading
			}
			continue
		}
		key := toolAccount{constants.ToolClaude, claim.account}
		if newerClaudeUsage(claim.reading, display.newest[key].Reading) {
			record := localUsageReading{Reading: claim.reading, owned: true}
			display.newest[key] = record
			if saved != nil {
				saved.newest[key] = record
			}
		}
	}
}

func newerClaudeUsage(reading, previous usagelimit.Reading) bool {
	return previous.Path == "" || reading.ModTime.After(previous.ModTime) ||
		reading.ModTime.Equal(previous.ModTime) && reading.Path < previous.Path
}

type statuslineLineageKey struct{}

func withHumanQuotaOutput(ctx context.Context, opts commonOpts) context.Context {
	if opts.Format == formatJSON {
		return ctx
	}
	return withStatuslineLineage(ctx, true)
}

func withStatuslineLineage(ctx context.Context, humanOutput bool) context.Context {
	return context.WithValue(ctx, statuslineLineageKey{}, humanOutput)
}

func (app *App) addClaudeStatuslineUsage(ctx context.Context, views map[toolAccount]usageView, accounts []account.Account, now time.Time, cache, beforeLocal *usageCache, mode claudeUsageMode) {
	if mode == claudeUsageExcluded {
		return
	}
	reader := claudeadapter.Claude{}
	keepPast := mode == claudeUsageSeparate && os.Getenv(constants.QuotaPastWindowsEnv) == "1"
	humanOutput, lineageRequested := ctx.Value(statuslineLineageKey{}).(bool)
	showLineage := lineageRequested || os.Getenv(constants.ClaudeStatuslineLineageEnv) == "1"
	showHistory := humanOutput || os.Getenv(constants.ClaudeStatuslineHistoryEnv) == "1"
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude {
			continue
		}
		key := toolAccount{acc.Tool, acc.Name}
		previous := views[key]
		dir := app.Paths.AccountDir(acc.Tool, acc.Name)
		info, err := os.Lstat(reader.UsageRecordPath(dir))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Nlink != 1 || int(stat.Uid) != os.Geteuid() {
			continue
		}
		var providerAt time.Time
		cached, _ := cache.byAccount(key.tool, key.account)
		if previous.Source != constants.UsageSourceLocal && quotaRemoteCacheCurrent(cached, now) {
			providerAt = cached.ObservedAt
			if verifiedClaudeReceipt(cached, now) {
				providerAt = cached.ResponseAt
			}
		}
		digest := app.claudeSnapshotIdentityDigest(ctx, acc)
		if digest == "" {
			continue
		}
		reading, ok := reader.LocalStatuslineUsage(dir, digest, acc.CapturedAt, now)
		if !ok || !os.SameFile(info, reading.LocalFile) || reading.ModTime.After(now) {
			continue
		}
		for _, reset := range reading.ElapsedOmissions {
			previous.statuslineResets = append(previous.statuslineResets, quotaPreviousPeriod{Window: reset.Window, ObservedAt: reset.RecordedAt})
		}
		if omitted := reading.Omitted; omitted != nil {
			previous.statuslineResets = append(previous.statuslineResets, quotaPreviousPeriod{Window: omitted.Window, ObservedAt: omitted.RecordedAt})
		}
		if len(previous.statuslineResets) > 0 {
			views[key] = previous
		}
		provider, _ := beforeLocal.byAccount(key.tool, key.account)
		var omitted, omission *statuslineFallback
		var currentOmittedReceipt bool
		if prior := reading.Omitted; prior != nil {
			omission = &statuslineFallback{Window: prior.Window, ObservedAt: prior.RecordedAt, PriorCallback: true}
			currentOmittedReceipt = provider.CapturedAt.Equal(acc.CapturedAt) && quotaRemoteCacheCurrent(provider, now) &&
				verifiedClaudeReceipt(provider, now) && slices.ContainsFunc(provider.Windows, func(w usagelimit.Window) bool {
				return claudeProviderFillsOmission(w, *omission, provider.ResponseAt, now)
			})
			if showLineage {
				omitted = omission
			}
		}
		unfilledOmission := omission != nil && !currentOmittedReceipt
		if unfilledOmission {
			providerAt = time.Time{}
		}
		if !showHistory {
			for i := range reading.Conflicts {
				reading.Conflicts[i].LastCallback = nil
			}
		}
		conflicted := len(reading.Conflicts) != 0
		if previous.Delivery == constants.UsageDeliveryRemoteResponse && !conflicted {
			continue
		}
		localAt := reading.ModTime.UTC()
		if !reading.RecordedAt.IsZero() && reading.RecordedAt.Before(localAt) {
			localAt = reading.RecordedAt
		}
		if !conflicted && previous.Source == constants.UsageSourceLocal && !localAt.After(previous.ObservedAt) {
			continue
		}
		fresh := usagelimit.Fresh(reading.Windows, now)
		var rejected []string
		reference, refAt, refVerified := claudeProviderReference(provider, acc.CapturedAt, now)
		if !reference.empty() {
			var kept []usagelimit.Window
			var early []usagelimit.WindowConflict
			kept, early, rejected = claudeEarlyResets(fresh, reading.WindowRecordedAt, localAt, reference.Windows, refAt, now)
			reading.Windows = withoutWindowIDs(reading.Windows, droppedWindowIDs(fresh, kept))
			fresh = kept
			reading.Conflicts = append(reading.Conflicts, early...)
			conflicted = conflicted || len(early) != 0
		}
		if !currentOmittedReceipt && !unfilledOmission && !conflicted && len(fresh) == 0 && (!previous.empty() || !keepPast && omitted == nil) {
			continue
		}
		windowAt := reading.WindowRecordedAt
		fileAt := reading.ModTime.UTC()
		if acc.CapturedAt.IsZero() {
			windowAt = nil
		}
		if fileAt.Before(acc.CapturedAt) {
			fileAt = time.Time{}
		}
		local := usageView{
			Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
			ObservedAt: localAt, Windows: fresh, statusline: true, Conflicts: reading.Conflicts, statuslineFileAt: fileAt,
			statuslineFallback: omitted, statuslineOmitted: omitted,
			statuslineOmission: omission, statuslineWindowAt: windowAt, statuslineResets: previous.statuslineResets,
		}
		if keepPast {
			local.displayWindows = reading.Windows
		}
		if provider.CapturedAt.Equal(acc.CapturedAt) {
			local.claudeDisplay = currentClaudeStatuslineComparison(provider, local, now)
		}
		// A rejected statusline window leaves the provider reading in place,
		// with the record's other window beside it.
		if len(rejected) != 0 {
			views[key] = rejectedEarlyResetView(reference, local, rejected, refVerified, refAt, now)
			continue
		}

		if reading.Omitted == nil && !conflicted && !acc.CapturedAt.IsZero() &&
			quotaRemoteCacheCurrent(provider, now) && provider.CapturedAt.Equal(acc.CapturedAt) &&
			len(provider.Windows) == 1 && !windowAt[provider.Windows[0].ID].After(provider.ObservedAt) {
			if fallback := local.fallbackFor(provider.Windows); fallback != nil && !fallback.ObservedAt.Before(acc.CapturedAt) {
				cache.upsert(provider)
				view := cachedUsageView(provider, provider.Windows, now)
				view.statuslineFallback = fallback
				view.claudeDisplay = local.claudeDisplay
				view.statuslineResets = previous.statuslineResets
				views[key] = view
				continue
			}
		}
		laterReset := false
		if !conflicted && !providerAt.IsZero() {
			if len(cached.Windows) == 1 && cached.CapturedAt.Equal(acc.CapturedAt) {
				providerWindow := cached.Windows[0]
				laterReset = slices.ContainsFunc(fresh, func(w usagelimit.Window) bool {
					at := reading.WindowRecordedAt[w.ID]
					return w.ID == providerWindow.ID && w.ResetsAt.After(providerWindow.ResetsAt) &&
						at.After(providerAt) && !at.After(reading.ModTime) && !at.Before(acc.CapturedAt)
				})
			}
			if !currentOmittedReceipt && !laterReset && (!localAt.After(providerAt) || localAt.Before(acc.CapturedAt) || !slices.ContainsFunc(fresh, func(w usagelimit.Window) bool {
				return w.ID == constants.UsageWindowFiveHour
			})) {
				if previous.Source == "" && omitted != nil {
					views[key] = cachedUsageView(cached, cached.Windows, now).withStatusline(usageView{statuslineOmitted: omitted})
				} else if local.claudeDisplay != nil {
					previous.claudeDisplay = local.claudeDisplay
					views[key] = previous
				}
				continue
			}
		}
		if len(fresh) == 0 && omitted != nil && (!keepPast || len(reading.Windows) == 0) {
			local.ObservedAt = omitted.ObservedAt
		}
		local.statuslineLaterReset = laterReset
		if previous.Delivery == constants.UsageDeliveryRemoteResponse {
			local = previous.withStatusline(local)
		}
		views[key] = local
	}
}

// claudeProviderReference is the saved provider reading of the account's
// current capture, at any age. It returns the reading's still-open windows,
// its receipt time and whether the receipt is verified. A listing's own
// response needs no reference: the listing shows it in place of the record.
func claudeProviderReference(saved usageEntry, capturedAt, now time.Time) (usageView, time.Time, bool) {
	if capturedAt.IsZero() || saved.Origin != constants.UsageOriginRemote || !saved.CapturedAt.Equal(capturedAt) {
		return usageView{}, time.Time{}, false
	}
	at := saved.claudeProviderReceiptAt(now)
	verified := !at.IsZero()
	if !verified {
		at = saved.ObservedAt
	}
	return cachedUsageView(saved, usagelimit.Fresh(saved.Windows, now), now), at, verified
}

// claudeEarlyResets compares each still-open statusline window with the
// latest provider reading of the same capture (PRODUCT.md § Early provider
// resets). A later reset whose window would have started before the
// provider's still-open reset is an early reset: it stays unconfirmed when the
// local record is newer than the provider reading and the provider reading
// predates the new period, and the provider reading rejects it otherwise. A
// later reset whose period has not started, and an earlier reset whose period
// the provider's reset interrupted, are rejected. Once the provider's reset has
// passed, every later reset is an ordinary rollover. A rejection that would
// show an older provider reading with less usage than a newer record leaves
// the window in conflict instead. kept excludes the unconfirmed, conflicting
// and rejected windows; rejected names the rejected window IDs.
func claudeEarlyResets(local []usagelimit.Window, recordedAt map[string]time.Time, localAt time.Time,
	provider []usagelimit.Window, providerAt, now time.Time,
) (kept []usagelimit.Window, conflicts []usagelimit.WindowConflict, rejected []string) {
	if len(provider) == 0 || providerAt.IsZero() {
		return local, nil, nil
	}
	for _, w := range local {
		i := slices.IndexFunc(provider, func(p usagelimit.Window) bool { return p.ID == w.ID })
		if i < 0 || w.ResetsAt.IsZero() || w.Length() <= 0 || provider[i].Length() != w.Length() || !provider[i].ResetsAt.After(now) {
			kept = append(kept, w)
			continue
		}
		scheduled := provider[i]
		at := recordedAt[w.ID]
		if at.IsZero() {
			at = localAt
		}
		// A provider reading rejects a record only toward more usage: an older,
		// lower provider reading leaves a newer, higher record's window unknown.
		reject := func() {
			if at.After(providerAt) && w.UsedPercent > scheduled.UsedPercent {
				conflicts = append(conflicts, usagelimit.WindowConflict{ID: w.ID, Reason: constants.QuotaStatuslineConflict, ResetsAt: w.ResetsAt, Compared: true})
				return
			}
			rejected = append(rejected, w.ID)
		}
		switch {
		case w.InterruptedBy(scheduled.ResetsAt, usagelimit.ResetTolerance):
			reject() // a period the provider's reset already ended
			continue
		case !w.ResetsLaterThan(scheduled.ResetsAt, usagelimit.ResetTolerance):
			kept = append(kept, w)
			continue
		case !scheduled.InterruptedBy(w.ResetsAt, usagelimit.ResetTolerance):
			reject() // the next period has not started yet
			continue
		}
		if !at.After(providerAt) || !providerAt.Before(w.ResetsAt.Add(-w.Length()-usagelimit.ResetTolerance)) {
			reject() // the provider reading rejects the early reset
			continue
		}
		conflicts = append(conflicts, usagelimit.WindowConflict{
			ID: w.ID, Reason: constants.QuotaEarlyResetUnconfirmed, ResetsAt: w.ResetsAt,
			StaleReading: &usagelimit.StaleReading{
				CallbackReading: usagelimit.CallbackReading{UsedPercent: scheduled.UsedPercent, ObservedAt: providerAt.UTC()}, ResetsAt: scheduled.ResetsAt,
			},
			Unconfirmed: &usagelimit.CallbackReading{UsedPercent: w.UsedPercent, ObservedAt: at.UTC()},
		})
	}
	return kept, conflicts, rejected
}

// droppedWindowIDs names the windows of all that kept lacks.
func droppedWindowIDs(all, kept []usagelimit.Window) []string {
	var ids []string
	for _, w := range all {
		if !slices.ContainsFunc(kept, func(k usagelimit.Window) bool { return k.ID == w.ID }) {
			ids = append(ids, w.ID)
		}
	}
	return ids
}

// withoutWindowIDs is windows without those named by ids.
func withoutWindowIDs(windows []usagelimit.Window, ids []string) []usagelimit.Window {
	return slices.DeleteFunc(slices.Clone(windows), func(w usagelimit.Window) bool { return slices.Contains(ids, w.ID) })
}

// rejectedEarlyResetView keeps every open provider window as the primary
// reading when a statusline window was rejected, except a window the record
// disputes and the provider reading does not settle; the record's other
// windows stay beside it as before. A provider window whose record is newer
// than providerAt takes the record's value and record time, for picks as well
// as the display (PRODUCT.md § Early provider resets).
func rejectedEarlyResetView(provider, local usageView, rejected []string, verified bool, providerAt, now time.Time) usageView {
	disputed := func(id string) bool {
		return slices.ContainsFunc(local.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == id })
	}
	view := provider
	view.Windows = slices.DeleteFunc(slices.Clone(provider.Windows), func(w usagelimit.Window) bool {
		return !slices.Contains(rejected, w.ID) && disputed(w.ID) && !claudeProviderWindowApplies(w, local, verified, providerAt, now)
	})
	view = view.withStatusline(local)
	view.claudeDisplay, view.statuslineRejected = nil, true
	view.statuslineWindowAt = maps.Clone(view.statuslineWindowAt)
	for _, w := range local.Windows {
		at := local.statuslineWindowAt[w.ID]
		if at.IsZero() {
			at = local.ObservedAt
		}
		i := slices.IndexFunc(view.Windows, func(p usagelimit.Window) bool { return p.ID == w.ID })
		if i < 0 && view.statuslineFallback == nil && !slices.Contains(rejected, w.ID) {
			view.statuslineFallback = &statuslineFallback{Window: w, ObservedAt: at, currentOnly: true}
		}
		if i < 0 || slices.Contains(rejected, w.ID) || !at.After(providerAt) {
			continue
		}
		if view.statuslineWindowAt == nil {
			view.statuslineWindowAt = map[string]time.Time{}
		}
		view.Windows[i], view.statuslineWindowAt[w.ID] = w, at
	}
	return view
}

// The owned local window carries its own record time for display only.
type statuslineFallback struct {
	usagelimit.Window `json:"window"`
	ObservedAt        time.Time `json:"observed_at"`
	PriorCallback     bool      `json:"prior_callback,omitempty"`
	FreshUntil        string    `json:"fresh_until,omitempty"`
	DisplayFreshUntil string    `json:"display_fresh_until,omitempty"`
	currentOnly       bool
}

func (u *usageJSON) withCurrentStatuslineFallback(now time.Time) *usageJSON {
	if u == nil || u.StatuslineFallback == nil {
		return u
	}
	fallback := u.StatuslineFallback
	if !fallback.PriorCallback && !fallback.currentOnly {
		return u
	}
	if !fallback.ObservedAt.After(now) && (fallback.ResetsAt.After(now) || !fallback.PriorCallback && fallback.ResetsAt.IsZero()) {
		return u
	}
	if len(u.Windows) == 0 && !slices.ContainsFunc(u.Conflicts, func(c usagelimit.WindowConflict) bool {
		return c.ResetsAt.After(now)
	}) {
		return nil
	}
	result := *u
	result.StatuslineFallback = nil
	return &result
}

func (provider usageView) withStatusline(local usageView) usageView {
	// Callers keep a provider window beside an unconfirmed early reset or a
	// compared conflict only when it settles it: a newer provider reading or
	// one of the same reset (claudeProviderWindowApplies), so such a window
	// replaces the conflict whatever its reset.
	provider.Conflicts = slices.DeleteFunc(slices.Clone(local.Conflicts), func(c usagelimit.WindowConflict) bool {
		return (c.Compared || c.Reason == constants.QuotaEarlyResetUnconfirmed) &&
			slices.ContainsFunc(provider.Windows, func(w usagelimit.Window) bool { return w.ID == c.ID })
	})
	provider.statuslineFallback = local.fallbackFor(provider.Windows)
	provider.statuslineOmitted = local.statuslineOmitted
	provider.statuslineResets = local.statuslineResets
	if provider.Delivery == constants.UsageDeliveryCacheReplay && !local.claudeDisplay.isReplay() {
		provider.claudeDisplay = local.claudeDisplay
	}
	return provider
}

func (v usageView) withoutClaudeProviderReplay() usageView {
	v.claudeDisplay = nil
	if v.cacheOrigin != constants.UsageOriginRemote {
		return v
	}
	if v.statuslineFallback == nil && len(v.Conflicts) == 0 {
		return usageView{statuslineResets: v.statuslineResets}
	}
	at := v.statuslineFileAt
	if v.statuslineFallback != nil {
		at = v.statuslineFallback.ObservedAt
	}
	return usageView{
		Source: constants.UsageSourceLocal, Delivery: constants.UsageDeliveryLocalFile,
		ObservedAt: at, Conflicts: v.Conflicts, statuslineFallback: v.statuslineFallback, statuslineResets: v.statuslineResets,
	}
}

func verifiedClaudeReceipt(entry usageEntry, now time.Time) bool {
	return entry.Tool == constants.ToolClaude && entry.Origin == constants.UsageOriginRemote && entry.ClaudeCaptureVerified &&
		!entry.CapturedAt.IsZero() && !entry.ObservedAt.Before(entry.CapturedAt) && !entry.ResponseAt.Before(entry.ObservedAt) &&
		!entry.SnapshotAt.Before(entry.ResponseAt) && !entry.SnapshotAt.After(now)
}

func (entry usageEntry) claudeProviderReceiptAt(now time.Time) time.Time {
	if !verifiedClaudeReceipt(entry, now) {
		return time.Time{}
	}
	return entry.ResponseAt.UTC()
}

func (entry *usageEntry) recordClaudeReceipt(responseAt, snapshotAt time.Time) {
	entry.ClaudeCaptureVerified = true
	entry.ResponseAt, entry.SnapshotAt = responseAt.UTC(), snapshotAt
	entry.discardUnverifiedClaudeReceipt()
}

func (entry *usageEntry) discardUnverifiedClaudeReceipt() {
	if entry.Tool == constants.ToolClaude && !verifiedClaudeReceipt(*entry, entry.SnapshotAt) {
		entry.ClaudeCaptureVerified = false
		entry.ResponseAt, entry.SnapshotAt = time.Time{}, time.Time{}
		if entry.Origin == constants.UsageOriginRemote {
			entry.ClaudePreviousPeriod = nil
			entry.ClaudePreviousPeriods = nil
		}
	}
}

func sameClaudeStatuslinePeriod(provider, local usagelimit.Window, now time.Time) bool {
	return provider.Minutes == local.Minutes && local.ResetsAt.After(now) &&
		matchesStatuslineReset(provider, local.ID, local.ResetsAt)
}

func matchesStatuslineReset(provider usagelimit.Window, id string, reset time.Time) bool {
	return provider.ID == id && !reset.IsZero() && !provider.ResetsAt.IsZero() && reset.Sub(provider.ResetsAt).Abs() <= usagelimit.ResetTolerance
}

func claudeProviderFillsOmission(provider usagelimit.Window, omitted statuslineFallback, responseAt, now time.Time) bool {
	return sameClaudeStatuslinePeriod(provider, omitted.Window, now) && responseAt.After(omitted.ObservedAt)
}

func claudeProviderWindowApplies(provider usagelimit.Window, local usageView, verified bool, responseAt, now time.Time) bool {
	for _, conflict := range local.Conflicts {
		if provider.ID != conflict.ID {
			continue
		}
		if !provider.ResetsAt.After(now) || !conflict.ResetsAt.After(now) {
			return false
		}
		if conflict.Compared {
			return matchesStatuslineReset(provider, conflict.ID, conflict.ResetsAt) ||
				responseAt.After(local.ObservedAt) && responseAt.After(local.statuslineFileAt)
		}
		if conflict.Reason == constants.QuotaEarlyResetUnconfirmed {
			// A newer provider reading confirms or rejects the early reset.
			return matchesStatuslineReset(provider, conflict.ID, conflict.ResetsAt) ||
				conflict.Unconfirmed != nil && responseAt.After(conflict.Unconfirmed.ObservedAt)
		}
		// A provider reading of the earlier, still-open period releases a
		// rewind conflict only when it is newer than the conflicting record.
		newer := responseAt.After(local.ObservedAt) && responseAt.After(local.statuslineFileAt)
		return verified && (matchesStatuslineReset(provider, conflict.ID, conflict.ResetsAt) || newer && provider.InterruptedBy(conflict.ResetsAt, usagelimit.ResetTolerance))
	}
	if omitted := local.statuslineOmission; omitted != nil && provider.ID == omitted.ID {
		return verified && provider.ResetsAt.After(now) && claudeProviderFillsOmission(provider, *omitted, responseAt, now)
	}
	if recordedAt := local.statuslineWindowAt[provider.ID]; !recordedAt.IsZero() {
		return !recordedAt.After(responseAt)
	}
	return true
}

func (provider usageView) withClaudeStatusline(local usageView, verified bool, responseAt, now time.Time) usageView {
	if len(local.Conflicts) == 0 && local.statuslineOmission == nil {
		return provider.withStatusline(local)
	}
	provider.Windows = slices.DeleteFunc(slices.Clone(provider.Windows), func(window usagelimit.Window) bool {
		return !claudeProviderWindowApplies(window, local, verified, responseAt, now)
	})
	if len(provider.Windows) == 0 {
		return local
	}
	if !verified || provider.Delivery != constants.UsageDeliveryCacheReplay {
		return provider.withStatusline(local)
	}
	if len(local.Conflicts) != 0 {
		provider.ResponseAt = responseAt
	}
	result := provider.withStatusline(local)
	displayWindows := slices.DeleteFunc(slices.Clone(provider.Windows), func(window usagelimit.Window) bool {
		return !local.statuslineWindowAt[window.ID].IsZero() &&
			slices.ContainsFunc(local.Windows, func(callback usagelimit.Window) bool {
				return callback.ID == window.ID && callback.ResetsAt.After(now) && !sameClaudeStatuslinePeriod(window, callback, now)
			})
	})
	if len(displayWindows) != len(provider.Windows) {
		comparison := local
		if len(displayWindows) != 0 {
			provider.Windows = displayWindows
			comparison = provider.withStatusline(local)
		}
		result.claudeDisplay = &claudeQuotaDisplay{reading: comparison}
	}
	return result
}

func newerMatchingClaudeWindow(provider usagelimit.Window, local []usagelimit.Window, recordedAt map[string]time.Time, receiptAt, now time.Time) bool {
	at := recordedAt[provider.ID]
	return !at.IsZero() && receiptAt.After(at) && provider.ResetsAt.After(now) &&
		slices.ContainsFunc(local, func(w usagelimit.Window) bool { return sameClaudeStatuslinePeriod(provider, w, now) })
}

// claudeQuotaDisplay holds the single presentation chosen by reconciliation.
// Keep the primary reading on usageView for acquisition, picks and forecasting.
type claudeQuotaDisplay struct {
	reading usageView
	replay  bool
}

func (display *claudeQuotaDisplay) isReplay() bool {
	return display != nil && display.replay
}

func (v usageView) forQuotaList(now time.Time) usageView {
	display := v.claudeDisplay
	if display == nil || display.reading.ObservedAt.After(now) {
		return v
	}
	if !display.replay || !v.statusline {
		return display.reading
	}
	windows := usagelimit.Fresh(display.reading.Windows, now)
	fillsOmission := v.statuslineOmitted != nil && slices.ContainsFunc(windows, func(w usagelimit.Window) bool {
		return w.ID == v.statuslineOmitted.ID
	})
	if fillsOmission || len(unresolvedStatuslineConflicts(v.Conflicts, windows)) < len(v.Conflicts) {
		return display.reading
	}
	return v
}

// Compare current verified receipts for rendering without changing which
// observation supplies quota picks, acquisition or forecasts.
func currentClaudeStatuslineComparison(entry usageEntry, local usageView, now time.Time) *claudeQuotaDisplay {
	if len(local.Conflicts) != 0 || local.statuslineOmission != nil || !verifiedClaudeReceipt(entry, now) || usageOld(entry.ResponseAt, now) {
		return nil
	}
	if replay, ok := reconcileClaudeProviderReading(entry, local, now); ok {
		if entry.ResponseAt.After(local.ObservedAt) && entry.ResponseAt.After(local.statuslineFileAt) {
			for _, window := range usagelimit.Fresh(entry.Windows, now) {
				if window.ResetsAt.IsZero() &&
					!slices.ContainsFunc(local.Windows, func(w usagelimit.Window) bool { return w.ID == window.ID }) &&
					(replay.statuslineFallback == nil || replay.statuslineFallback.ID != window.ID || supersedesElapsedFallback(entry, *replay.statuslineFallback, now)) {
					replay.Windows = append(replay.Windows, window)
					if replay.statuslineFallback != nil && replay.statuslineFallback.ID == window.ID {
						replay.statuslineFallback = nil
					}
				}
			}
			replay.Windows = usagelimit.Normalize(replay.Windows)
		}
		return &claudeQuotaDisplay{reading: replay}
	}
	if slices.ContainsFunc(local.Windows, func(callback usagelimit.Window) bool {
		return !local.statuslineWindowAt[callback.ID].IsZero() &&
			slices.ContainsFunc(entry.Windows, func(w usagelimit.Window) bool { return w.ID == callback.ID })
	}) {
		return &claudeQuotaDisplay{reading: local}
	}
	return nil
}

// supersedesElapsedFallback reports whether a verified receipt newer than an
// omitted window's last callback replaces that callback's elapsed period: the
// receipt describes the period after it.
func supersedesElapsedFallback(entry usageEntry, fallback statuslineFallback, now time.Time) bool {
	return fallback.ResetElapsed(now) && entry.ResponseAt.After(fallback.ObservedAt)
}

func reconcileClaudeProviderReading(entry usageEntry, local usageView, now time.Time) (usageView, bool) {
	if !local.statusline || !verifiedClaudeReceipt(entry, now) {
		return usageView{}, false
	}
	historical := usageOld(entry.ResponseAt, now)
	ordinaryComparison := len(local.Conflicts) == 0 && local.statuslineOmitted == nil
	hasElapsedSibling := len(local.Conflicts) != 0 && slices.ContainsFunc(entry.Windows, func(w usagelimit.Window) bool {
		return w.ResetElapsed(now)
	})
	if !historical && !ordinaryComparison && local.statuslineOmitted == nil && !hasElapsedSibling {
		return usageView{}, false
	}
	fillsDispute := func(provider usagelimit.Window) bool {
		return slices.ContainsFunc(local.Conflicts, func(conflict usagelimit.WindowConflict) bool {
			return conflict.ID == provider.ID
		})
	}
	windows := slices.DeleteFunc(usagelimit.Fresh(entry.Windows, now), func(provider usagelimit.Window) bool {
		if provider.ResetsAt.IsZero() || !claudeProviderWindowApplies(provider, local, true, entry.ResponseAt, now) {
			return true
		}
		if fillsDispute(provider) {
			return false
		}
		if !historical && local.statuslineOmitted == nil && !ordinaryComparison {
			return true
		}
		if newerMatchingClaudeWindow(provider, local.Windows, local.statuslineWindowAt, entry.ResponseAt, now) {
			return false
		}
		omitted := local.statuslineOmitted
		return omitted == nil || !claudeProviderFillsOmission(provider, *omitted, entry.ResponseAt, now)
	})
	if len(windows) == 0 || !historical && !slices.ContainsFunc(windows, func(w usagelimit.Window) bool {
		return hasElapsedSibling && fillsDispute(w) || local.statuslineOmitted != nil && w.ID == local.statuslineOmitted.ID ||
			ordinaryComparison && newerMatchingClaudeWindow(w, local.Windows, local.statuslineWindowAt, entry.ResponseAt, now)
	}) {
		return usageView{}, false
	}
	entry.ObservedAt = entry.ResponseAt
	view := cachedUsageView(entry, windows, now).withStatusline(local)
	view.claudeReplay = currentClaudeReplay
	if historical {
		view.claudeReplay = historicalClaudeReplay
	}
	localWindows := local.Windows
	if len(local.displayWindows) != 0 {
		localWindows = local.displayWindows
	}
	for _, sibling := range localWindows {
		if slices.ContainsFunc(windows, func(w usagelimit.Window) bool { return w.ID == sibling.ID }) {
			continue
		}
		at := local.statuslineWindowAt[sibling.ID]
		if at.IsZero() && sibling.ResetsAt.IsZero() && !local.statuslineFileAt.IsZero() &&
			!local.statuslineFileAt.Before(entry.CapturedAt) && !local.statuslineFileAt.After(now) {
			at = local.statuslineFileAt.UTC()
		}
		if at.IsZero() {
			if !local.empty() {
				return usageView{}, false
			}
			continue
		}
		view.statuslineFallback = &statuslineFallback{Window: sibling, ObservedAt: at}
	}
	return view, true
}

func (local usageView) fallbackFor(provided []usagelimit.Window) *statuslineFallback {
	if local.statusline && len(local.Windows) == 1 && len(local.Conflicts) == 1 &&
		len(provided) == 1 && matchesStatuslineReset(provided[0], local.Conflicts[0].ID, local.Conflicts[0].ResetsAt) {
		return &statuslineFallback{Window: local.Windows[0], ObservedAt: local.ObservedAt}
	}
	if local.statusline && local.statuslineWindowAt != nil && len(local.Conflicts) == 0 && len(provided) == 1 &&
		(provided[0].ID == constants.UsageWindowFiveHour || provided[0].ID == constants.UsageWindowSevenDay) {
		for _, window := range local.Windows {
			if window.ID == provided[0].ID {
				continue
			}
			at := local.statuslineWindowAt[window.ID]
			if window.ResetsAt.IsZero() {
				at = local.statuslineFileAt
			}
			if !at.IsZero() {
				return &statuslineFallback{Window: window, ObservedAt: at, currentOnly: true}
			}
		}
	}
	fallback := local.statuslineOmitted
	if fallback == nil {
		fallback = local.statuslineFallback
	}
	if fallback == nil || slices.ContainsFunc(provided, func(w usagelimit.Window) bool { return w.ID == fallback.ID }) ||
		slices.ContainsFunc(local.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == fallback.ID }) {
		return nil
	}
	return fallback
}

func quotaConflictsThrough(conflicts []usagelimit.WindowConflict, now time.Time) ([]usagelimit.WindowConflict, bool) {
	var projected []usagelimit.WindowConflict
	for i, conflict := range conflicts {
		if conflict.LastCallback == nil || conflict.PreviousAt(now) != nil {
			continue
		}
		if projected == nil {
			projected = slices.Clone(conflicts)
		}
		projected[i].LastCallback = nil
	}
	if projected == nil {
		return conflicts, false
	}
	return projected, true
}

// unresolvedStatuslineConflicts drops the conflicts a provided window
// settles: one with the conflict's reset, or a provider reading of the
// earlier, still-open period a statusline rewind came from (PRODUCT.md § Early
// provider resets).
func unresolvedStatuslineConflicts(conflicts []usagelimit.WindowConflict, provided []usagelimit.Window) []usagelimit.WindowConflict {
	return slices.DeleteFunc(slices.Clone(conflicts), func(conflict usagelimit.WindowConflict) bool {
		return slices.ContainsFunc(provided, func(w usagelimit.Window) bool {
			return matchesStatuslineReset(w, conflict.ID, conflict.ResetsAt) ||
				w.ID == conflict.ID && w.InterruptedBy(conflict.ResetsAt, usagelimit.ResetTolerance)
		})
	})
}
