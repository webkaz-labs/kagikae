package overview

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

type accountInventoryRead struct {
	cancel                  context.CancelFunc
	attemptedAt, observedAt time.Time
	status                  string
	revalidate              bool
	watchAuthIncomplete     bool
	watchConflict           bool
	conflictingWatch        *accountResult
	watchChangedDuringRead  bool
}

func (read *accountInventoryRead) cancelRead() {
	if read.cancel != nil {
		read.cancel()
		read.cancel = nil
	}
}

func (read *accountInventoryRead) reset() {
	read.cancelRead()
	*read = accountInventoryRead{}
}

func (read *accountInventoryRead) clearReading() {
	attemptedAt := read.attemptedAt
	read.reset()
	read.attemptedAt = attemptedAt
}

func (a *App) requestAccountInventory() {
	a.accountInventory.revalidate = a.cliIntent
	a.readAccountInventory(false)
}

func (a *App) readVisibleAccountInventory(c *ui.Context) {
	if a.accountInventory.revalidate && !c.WindowHidden() {
		if delay := a.accountInventoryDelay(a.Now()); delay > 0 {
			c.After(delay)
			return
		}
		a.readAccountInventory(false)
	}
}

func (a *App) accountInventoryDelay(now time.Time) time.Duration {
	read := &a.accountInventory
	delay := max(managementReadDelay(read.attemptedAt, now), managementReadDelay(read.observedAt, now))
	if !read.watchConflict && !a.accountPartial && !read.watchAuthIncomplete && !a.localQuotaOnly() {
		delay = max(delay, managementReadDelay(a.accountObservedAt, now))
	}
	return delay
}

func (a *App) readAccountInventory(force bool) {
	read := &a.accountInventory
	if read.cancel != nil {
		read.revalidate = false
		return
	}
	if !a.cliIntent || !a.canReadManagement() || a.loading && !a.watchRefreshPending ||
		a.collectionState == "starting" && a.watchAccountReadback {
		return
	}
	now := a.Now()
	if !force && a.accountInventoryDelay(now) > 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	read.revalidate = false
	read.watchChangedDuringRead = false
	read.cancel = cancel
	read.attemptedAt = now
	reader, publish, generation, clock := a.Reader, a.Publish, a.collectionGeneration, a.Now
	go func() {
		result, err := reader.cachedAccounts(ctx)
		observedAt := clock()
		publish(func() {
			if ctx.Err() != nil {
				return
			}
			read.cancelRead()
			if a.closed || !a.cliIntent || a.Reader != reader || generation != a.collectionGeneration || a.mutationRunning() || a.collectionBusy {
				return
			}
			if err != nil {
				a.withdrawClaudeLoginObservations(a.Accounts)
				read.status = "unavailable"
				return
			}
			if result.partial && a.live {
				a.withdrawClaudeLoginObservations(a.Accounts)
				read.status = "partial"
				return
			}
			// A watch report's completion time cannot order its inventory read against this one.
			sharedTrial := a.sharedCodexTrial()
			if read.watchChangedDuringRead && a.watchInventoryDiffers(result.accounts, result.isolatedSelections, a.Accounts, a.isolatedSelections, sharedTrial) {
				a.noteConflictingWatch(a.Accounts, a.isolatedSelections, sharedTrial)
				a.requestWatchInventoryConfirmation()
				return
			}
			a.applyAccountInventory(result, observedAt)
		})
	}()
}

func (a *App) noteConflictingWatch(rows []Account, isolated map[string]string, sharedTrial string) {
	read := &a.accountInventory
	if prior := read.conflictingWatch; prior != nil &&
		!a.watchInventoryDiffers(prior.accounts, prior.isolatedSelections, rows, isolated, sharedTrial) &&
		!a.watchInventoryDiffers(rows, isolated, prior.accounts, prior.isolatedSelections, sharedTrial) {
		return
	}
	// An inventory read already in flight cannot confirm this change.
	read.cancelRead()
	metadata := make([]Account, 0, len(rows))
	for _, row := range rows {
		metadata = append(metadata, Account{
			Tool: row.Tool, Name: row.Name, Active: row.Active, GlobalMode: row.GlobalMode, IsolatedAccount: row.IsolatedAccount,
			Credential: row.Credential, ReloginBy: row.ReloginBy, SharedConfigLoginAt: row.SharedConfigLoginAt, ReloginWarningStore: row.ReloginWarningStore,
			QuotaGeneration: row.QuotaGeneration, cliSelection: row.cliSelection,
		})
	}
	read.conflictingWatch = &accountResult{accounts: metadata, isolatedSelections: maps.Clone(isolated)}
}

func (a *App) requestWatchInventoryConfirmation() {
	if !a.accountInventory.watchConflict {
		a.revalidateSwitchPreview(nil)
	}
	a.accountInventory.watchConflict = true
	a.withdrawClaudeLoginObservations(a.Accounts)
	for i := range a.Accounts {
		a.Accounts[i].managedLogin = codexLoginObservation{}
		a.Accounts[i].launchAdvice = nil
	}
	a.requestAccountInventory()
}

func (a *App) applyAccountInventory(result accountResult, observedAt time.Time) {
	scope := a.managementScope()
	if result.partial {
		a.withdrawClaudeLoginObservations(result.accounts)
	} else {
		a.reconcileClaudeLoginObservations(result.accounts, true)
	}
	watchRunning := a.collectionState == "collecting" && a.Collector != nil
	if watchRunning {
		if !result.partial {
			a.retainManagedLogins(result.accounts, observedAt)
		}
		a.retainEquivalentWatchQuota(result.accounts, observedAt, false)
		if a.sharedClaudeUsage != nil && a.sharedClaudeUsage.fromWatch &&
			equivalentQuotaReading(a.sharedClaudeUsage, result.sharedClaudeUsage) {
			result.sharedClaudeUsage = a.sharedClaudeUsage
		}
	} else if a.collectionState == "starting" && a.Collector != nil && a.defaultProviderWatch(a.sharedCodexTrial()) {
		a.retainUnprobedWatchAuthentication(result.accounts, "", false, true)
	}
	for i := range result.accounts {
		if result.accounts[i].SavedAuthObservedAt.IsZero() {
			result.accounts[i].SavedAuthObservedAt = observedAt
		}
	}
	a.revalidateSwitchPreview(result.accounts)
	a.replaceOverviewRows(result.accounts)
	a.sharedClaudeUsage = result.sharedClaudeUsage
	a.isolatedSelections = result.isolatedSelections
	a.accountPartial = result.partial
	if !watchRunning || a.accountObservedAt.IsZero() {
		a.accountObservedAt = observedAt
	}
	a.accountInventory.observedAt = observedAt
	a.accountInventory.status = ""
	a.accountInventory.watchConflict = false
	a.accountInventory.conflictingWatch = nil
	a.accountInventory.revalidate = false
	if result.partial {
		a.accountInventory.status = "partial"
	}
	a.overviewPending = false
	a.failed = false
	a.live = true
	a.managementCLI = true
	a.reconcile()
	if scope != a.managementScope() {
		a.invalidateSessions()
	}
	a.notifyMenuBarQuotaChanged()
}

func (a *App) watchInventoryDiffers(previous []Account, previousIsolated map[string]string, watch []Account, watchIsolated map[string]string, sharedTrial string) bool {
	if len(previous) != len(watch) || (previousIsolated == nil) != (watchIsolated == nil) || !maps.Equal(previousIsolated, watchIsolated) {
		return true
	}
	localOnly := a.localQuotaOnly()
	byAccount := indexAccounts(previous)
	for _, row := range watch {
		old, exists := byAccount[row.key()]
		if !exists || old.Active != row.Active ||
			old.GlobalMode != row.GlobalMode || old.IsolatedAccount != row.IsolatedAccount ||
			old.cliSelection != nil && row.cliSelection != nil && *old.cliSelection != *row.cliSelection ||
			!old.QuotaGeneration.IsZero() && !row.QuotaGeneration.IsZero() && !sameAccountRegistration(old, row) ||
			!watchSkipsCredential(row, localOnly, sharedTrial) && (old.Credential != row.Credential || !old.ReloginBy.Equal(row.ReloginBy)) ||
			!old.SharedConfigLoginAt.Equal(row.SharedConfigLoginAt) {
			return true
		}
	}
	return false
}

func watchSkipsCredential(row Account, localOnly bool, sharedTrial string) bool {
	return localOnly || sharedTrial != "" && (row.Tool != "codex" || row.Name != sharedTrial)
}

func (a *App) retainUnprobedWatchAuthentication(rows []Account, sharedTrial string, baseline, startupInventory bool) bool {
	localOnly := a.localQuotaOnly()
	var previous map[string]Account
	var matchingSelection map[string]bool
	incomplete := localOnly
	for i := range rows {
		row := &rows[i]
		incomplete = incomplete || row.Credential == "" && (row.Tool == "claude" || row.Tool == "codex")
		claudeUnavailable := row.Tool == "claude" && row.QuotaState != "clock_reversed" && row.QuotaState != "credential_changed" &&
			(baseline || startupInventory || row.UnavailableReason == quotaSavedCredentialUnreadable)
		if !claudeUnavailable && (row.Credential != "" || !watchSkipsCredential(*row, localOnly, sharedTrial)) {
			continue
		}
		if previous == nil {
			previous = indexAccounts(a.Accounts)
		}
		old := previous[row.key()]
		if !sameAccountRegistration(old, *row) {
			continue
		}
		if claudeUnavailable {
			if matchingSelection == nil {
				matchingSelection = matchingRecordedSelections(a.Accounts, rows)
			}
			unchangedSelection := matchingSelection[row.Tool] ||
				knownUnselectedTool(a.Accounts, row.Tool) && knownUnselectedTool(rows, row.Tool)
			if !unchangedSelection || old.Active != row.Active {
				continue
			}
			if baseline && row.SharedConfigLoginAt.IsZero() {
				// The unchanged selection above also decided the store with this login.
				row.SharedConfigLoginAt, row.ReloginWarningStore = old.SharedConfigLoginAt, old.ReloginWarningStore
			}
			if !old.SharedConfigLoginAt.Equal(row.SharedConfigLoginAt) {
				continue
			}
		}
		if row.Credential == "" && old.Credential != "" {
			row.Credential, row.ReloginBy = old.Credential, old.ReloginBy
			row.SavedAuthObservedAt = retainedManagementTime(old.SavedAuthObservedAt, a.accountObservedAt)
		}
	}
	return incomplete
}

func indexAccounts(rows []Account) map[string]Account {
	byAccount := make(map[string]Account, len(rows))
	for _, row := range rows {
		byAccount[row.key()] = row
	}
	return byAccount
}

func sameAccountRegistration(left, right Account) bool {
	return !left.QuotaGeneration.IsZero() && left.QuotaGeneration.Equal(right.QuotaGeneration.Time)
}

func matchingRecordedSelections(before, after []Account) map[string]bool {
	matching := make(map[string]bool)
	for _, row := range before {
		if _, checked := matching[row.Tool]; checked {
			continue
		}
		left, leftKnown := recordedSwitchSelection(before, row.Tool)
		right, rightKnown := recordedSwitchSelection(after, row.Tool)
		matching[row.Tool] = leftKnown && rightKnown && left == right
	}
	return matching
}

func (a *App) updateCompatibleWatchQuota(rows []Account, defaultWatch bool) []Account {
	current := slices.Clone(a.Accounts)
	byAccount := indexAccounts(rows)
	matchingSelection := matchingRecordedSelections(a.Accounts, rows)
	for i := range current {
		old := &current[i]
		old.managedLogin = codexLoginObservation{}
		old.UnavailableReason = ""
		if defaultWatch && old.LiveFileStatus == quotaLiveFileUnverified {
			old.LiveFileStatus = ""
		}
		row := byAccount[old.key()]
		if !matchingSelection[old.Tool] || !sameAccountRegistration(*old, row) ||
			old.Credential != row.Credential || !old.ReloginBy.Equal(row.ReloginBy) ||
			!old.SharedConfigLoginAt.Equal(row.SharedConfigLoginAt) || row.QuotaState == "credential_changed" {
			continue
		}
		old.SharedLoginObservation = row.SharedLoginObservation
		old.Usage, old.Forecasts, old.QuotaHistory = row.Usage, row.Forecasts, row.QuotaHistory
		old.QuotaPreviousPeriods = row.QuotaPreviousPeriods
		old.QuotaState, old.RequestAuthentication = row.QuotaState, row.RequestAuthentication
		old.UnavailableReason = row.UnavailableReason
		old.QuotaObservedAt, old.LiveFileStatus = row.QuotaObservedAt, row.LiveFileStatus
		old.managedLogin, old.quotaRefreshProjection = row.managedLogin, row.quotaRefreshProjection
	}
	return current
}

func (a *App) retainEquivalentWatchQuota(rows []Account, now time.Time, onlyAcquisitionFailure bool) {
	defaultWatch := a.defaultProviderWatch(a.sharedCodexTrial())
	if onlyAcquisitionFailure && !defaultWatch {
		return
	}
	previous := indexAccounts(a.Accounts)
	matchingSelection := matchingRecordedSelections(a.Accounts, rows)
	for i := range rows {
		row := &rows[i]
		old := previous[row.key()]
		if old.QuotaObservedAt.IsZero() || now.Before(old.QuotaObservedAt) || readingTooOld(old.QuotaObservedAt, now) ||
			old.QuotaState == "credential_changed" || old.QuotaState == "clock_reversed" ||
			!sameAccountRegistration(old, *row) ||
			!old.SharedConfigLoginAt.Equal(row.SharedConfigLoginAt) ||
			old.Active != row.Active {
			continue
		}
		// A newer watch measurement reaches only the final copy below; the
		// diagnosis retention applies to an equivalent reading alone.
		equivalent := equivalentQuotaReading(old.Usage, row.Usage)
		newer := !equivalent && !onlyAcquisitionFailure && supersedesInventoryReading(old, *row)
		if !equivalent && !newer {
			continue
		}
		if equivalent && defaultWatch && (old.LiveFileStatus == quotaLiveFileUnverified || old.UnavailableReason == quotaSavedCredentialUnreadable) {
			if row.LiveFileStatus == "" && row.UnavailableReason == "" && row.RequestAuthentication == "" &&
				(row.QuotaObservedAt.IsZero() || !row.QuotaObservedAt.Before(old.QuotaObservedAt)) &&
				(row.QuotaState == "" || row.QuotaState == "unavailable" || row.QuotaState == "cache_replay") &&
				(matchingSelection[row.Tool] || knownUnselectedTool(a.Accounts, row.Tool) && knownUnselectedTool(rows, row.Tool)) {
				if old.UnavailableReason == quotaSavedCredentialUnreadable && row.Credential == "" && row.ReloginBy.IsZero() && old.Credential != "" {
					row.Credential, row.ReloginBy = old.Credential, old.ReloginBy
					row.SavedAuthObservedAt = old.SavedAuthObservedAt
				}
				if old.Credential == row.Credential && old.ReloginBy.Equal(row.ReloginBy) {
					row.LiveFileStatus, row.UnavailableReason = old.LiveFileStatus, old.UnavailableReason
					row.QuotaState, row.QuotaObservedAt = old.QuotaState, old.QuotaObservedAt
				}
			}
			continue
		}
		if onlyAcquisitionFailure || !old.ReloginBy.Equal(row.ReloginBy) || !matchingSelection[row.Tool] || old.Usage != nil &&
			(stale(old, now) || now.Before(old.Usage.ObservedAt) || readingTooOld(old.Usage.recordedAt(), now) || a.preSwitchUsage(old)) {
			continue
		}
		row.Usage = old.Usage
		row.Forecasts = old.Forecasts
		row.QuotaState = old.QuotaState
		row.RequestAuthentication = old.RequestAuthentication
		row.UnavailableReason = old.UnavailableReason
		row.QuotaObservedAt = old.QuotaObservedAt
		row.LiveFileStatus = old.LiveFileStatus
		row.quotaRefreshProjection = old.quotaRefreshProjection
		if newer {
			// Keep the history and previous periods that belong to the retained reading.
			row.QuotaHistory, row.QuotaPreviousPeriods = old.QuotaHistory, old.QuotaPreviousPeriods
		}
	}
}

// supersedesInventoryReading reports whether a watch reading was measured after
// a listing that arrived later, so the listing must not roll the display back.
// Both readings need the same source and known measurement times and resets; a
// later reset, an empty result, a conflict or a changed authentication scope
// keeps the listing. Only watch rows carry a quota state.
func supersedesInventoryReading(watch, listing Account) bool {
	w, l := watch.Usage, listing.Usage
	if watch.QuotaState == "" || w == nil || l == nil || len(l.Windows) == 0 || w.Source != l.Source ||
		watch.Credential != listing.Credential || watch.RequestAuthentication != listing.RequestAuthentication ||
		len(l.WindowConflicts) != 0 || l.StatuslineFallback != nil {
		return false
	}
	// A local file time can advance without a new measurement.
	if w.Source == "local" && (w.recordedAt().IsZero() || l.recordedAt().IsZero()) {
		return false
	}
	watchAt, listingAt := w.displayObservationTime(), l.displayObservationTime()
	if watchAt.IsZero() || listingAt.IsZero() || !watchAt.After(listingAt) {
		return false
	}
	return !slices.ContainsFunc(l.Windows, func(lw Window) bool {
		key := windowKey(lw.ID, lw.Minutes)
		i := slices.IndexFunc(w.Windows, func(ww Window) bool { return windowKey(ww.ID, ww.Minutes) == key })
		// A provider can report the same deadline up to one second apart.
		return i < 0 || lw.ResetsAt.IsZero() || w.Windows[i].ResetsAt.IsZero() ||
			lw.ResetsAt.After(w.Windows[i].ResetsAt.Add(time.Second))
	})
}

func knownUnselectedTool(rows []Account, tool string) bool {
	mode, shared, _ := recordedGlobalSelection(rows, tool)
	return mode == "shared" && shared == "" && !slices.ContainsFunc(rows, func(row Account) bool {
		return row.Tool == tool && row.Active
	})
}

func equivalentQuotaReading(left, right *Reading) bool {
	if left == nil || right == nil {
		return left == right
	}
	lf, rf := left.StatuslineFallback, right.StatuslineFallback
	if (lf == nil) != (rf == nil) || lf != nil && (lf.Window != rf.Window || !lf.ObservedAt.Equal(rf.ObservedAt) ||
		lf.PriorCallback != rf.PriorCallback) {
		return false
	}
	return left.Source == right.Source &&
		left.ObservedAt.Equal(right.ObservedAt) && left.recordedAt().Equal(right.recordedAt()) &&
		slices.EqualFunc(left.WindowConflicts, right.WindowConflicts, func(left, right windowConflict) bool {
			return left.ID == right.ID && left.ResetsAt.Equal(right.ResetsAt) &&
				equivalentStatuslineCallback(left.LastCallback, right.LastCallback)
		}) &&
		slices.EqualFunc(left.Windows, right.Windows, func(left, right Window) bool {
			return left.ID == right.ID && left.Minutes == right.Minutes && left.Used == right.Used && left.ResetsAt.Equal(right.ResetsAt)
		})
}

func equivalentStatuslineCallback(left, right *callbackReading) bool {
	if left == nil || right == nil {
		return left == right
	}
	if left.UsedPercent == nil || right.UsedPercent == nil {
		return left.UsedPercent == right.UsedPercent
	}
	return *left.UsedPercent == *right.UsedPercent && left.ObservedAt.Equal(right.ObservedAt)
}

func (a *App) accountInventoryStatus(c *ui.Context) {
	read := &a.accountInventory
	t := c.Theme()
	size := t.Rem(1)
	icon, label, description := "", "", ""
	color := t.TextMuted
	switch {
	case read.cancel != nil:
		icon, label = "refresh", a.text("readingManagement")
	case read.status != "":
		icon, label, color = "warning", a.text(read.status), t.Warning
		if at := retainedManagementTime(read.observedAt, a.accountObservedAt); !at.IsZero() {
			description = a.text("observed") + " " + at.Local().Format(localDateTimeSeconds)
		}
	}
	if icon == "" {
		ui.Box(c).Size(size, size).Shrink(0).AccessHidden(true)
		return
	}
	help := label
	if description != "" {
		help += " · " + description
	}
	ui.Icon(c, actionIcons[icon]).Size(size, size).Shrink(0).TextColor(color).
		Role(ui.RoleStatus).Label(label).Description(description).Tooltip(help)
}
