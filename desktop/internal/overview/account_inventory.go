package overview

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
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
	refreshWatch := false
	var holdFor holdRefresh
	if watchRunning {
		if !result.partial {
			a.retainManagedLogins(result.accounts, observedAt)
		}
		// The watch is the only quota reconciler while it collects.
		if a.watchOwnsRefresh() {
			// Held rows ask the watch for one refresh, outside another read,
			// per listed inventory: the same inventory again (a persistent
			// conflict, or a row without a generation that is never
			// compatible) does not ask until a scheduled snapshot forgets it,
			// while a changed inventory asks once more.
			heldTools := a.applyWatchOwnedQuota(result.accounts)
			if len(heldTools) > 0 {
				holdFor = holdRefresh{a.collectionGeneration, inventorySignature(result.accounts, result.isolatedSelections)}
				refreshWatch = !a.loading && holdFor != a.watchHoldRefresh
			}
			// The shared Claude reading belongs to the Claude rows; a held
			// Claude row shows the listing's reading with it.
			if a.sharedClaudeUsage != nil && a.sharedClaudeUsage.fromWatch && !heldTools["claude"] {
				result.sharedClaudeUsage = a.sharedClaudeUsage
			}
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
	a.setClaudePlaintext(result.claudePlaintext)
	a.setClaudeLoginMismatch(result.claudeLoginMismatch)
	if refreshWatch && a.requestWatchRefresh() {
		a.watchHoldRefresh = holdFor
	}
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
	matchingSelection := unchangedWatchSelections(a.Accounts, rows)
	for i := range current {
		old := &current[i]
		// The confirming listing decides the rows again, so a conflicting
		// report drops the holds instead of keeping them across it.
		old.awaitingWatch = false
		old.managedLogin = codexLoginObservation{}
		old.UnavailableReason = ""
		if defaultWatch && old.LiveFileStatus == quotaLiveFileUnverified {
			old.LiveFileStatus = ""
		}
		row := byAccount[old.key()]
		if !watchQuotaCompatible(*old, row, matchingSelection) {
			continue
		}
		old.SharedLoginObservation = row.SharedLoginObservation
		old.takeWatchQuota(row)
		old.managedLogin = row.managedLogin
	}
	return current
}

// unchangedWatchSelections reports per tool whether the selection is the same
// before and after: the same recorded selection, or an undecided or empty one
// with every row of the tool keeping its active state.
func unchangedWatchSelections(before, after []Account) map[string]bool {
	unchanged := matchingRecordedSelections(before, after)
	for tool, matching := range unchanged {
		if !matching {
			unchanged[tool] = (undecidedSelection(before, tool) && undecidedSelection(after, tool) ||
				knownUnselectedTool(before, tool) && knownUnselectedTool(after, tool)) &&
				sameToolActivity(before, after, tool)
		}
	}
	return unchanged
}

// undecidedSelection reports that no row of the tool records a known global
// selection: the CLI reported an unknown selection or none.
func undecidedSelection(rows []Account, tool string) bool {
	found := false
	for _, row := range rows {
		if row.Tool != tool {
			continue
		}
		if row.cliSelection != nil && row.cliSelection.known {
			return false
		}
		found = true
	}
	return found
}

func sameToolActivity(before, after []Account, tool string) bool {
	active := func(rows []Account) map[string]bool {
		byName := map[string]bool{}
		for _, row := range rows {
			if row.Tool == tool {
				byName[row.Name] = row.Active
			}
		}
		return byName
	}
	return maps.Equal(active(before), active(after))
}

// watchQuotaCompatible reports whether the watch row's quota still belongs to
// the inventory row: the same registration, selection, active state, saved
// credential, re-login deadline and shared-config login.
func watchQuotaCompatible(inventory, watch Account, unchangedSelection map[string]bool) bool {
	return unchangedSelection[inventory.Tool] && inventory.Active == watch.Active && sameAccountRegistration(inventory, watch) &&
		inventory.Credential == watch.Credential && inventory.ReloginBy.Equal(watch.ReloginBy) &&
		inventory.SharedConfigLoginAt.Equal(watch.SharedConfigLoginAt) && watch.QuotaState != "credential_changed"
}

// takeWatchQuota copies the quota fields the watch owns while it collects.
func (row *Account) takeWatchQuota(watch Account) {
	row.Usage, row.Forecasts, row.QuotaHistory = watch.Usage, watch.Forecasts, watch.QuotaHistory
	row.QuotaPreviousPeriods = watch.QuotaPreviousPeriods
	row.QuotaState, row.RequestAuthentication = watch.QuotaState, watch.RequestAuthentication
	row.UnavailableReason = watch.UnavailableReason
	row.QuotaObservedAt, row.LiveFileStatus = watch.QuotaObservedAt, watch.LiveFileStatus
	row.quotaRefreshProjection = watch.quotaRefreshProjection
	row.awaitingWatch = false
}

// applyWatchOwnedQuota applies a listing that arrives while the watch owns
// quota. The listing supplies the inventory and saved authentication; a
// compatible row keeps the displayed watch quota, and any other row holds the
// listing's reading until the next watch snapshot. It returns the tools with a
// held row.
func (a *App) applyWatchOwnedQuota(rows []Account) map[string]bool {
	watch := indexAccounts(a.Accounts)
	unchangedSelection := unchangedWatchSelections(a.Accounts, rows)
	heldTools := map[string]bool{}
	for i := range rows {
		row := &rows[i]
		old, known := watch[row.key()]
		if known && !old.awaitingWatch && watchQuotaCompatible(*row, old, unchangedSelection) {
			row.takeWatchQuota(old)
			row.launchAdvice = old.launchAdvice
			continue
		}
		row.awaitingWatch = true
		heldTools[row.Tool] = true
	}
	return heldTools
}

func knownUnselectedTool(rows []Account, tool string) bool {
	mode, shared, _ := recordedGlobalSelection(rows, tool)
	return mode == "shared" && shared == "" && !slices.ContainsFunc(rows, func(row Account) bool {
		return row.Tool == tool && row.Active
	})
}

// holdRefresh is the watch generation and listed inventory whose held rows
// asked the watch for a refresh.
type holdRefresh struct {
	generation uint64
	signature  string
}

// inventorySignature identifies a listed inventory by the fields that decide
// whether a row keeps the watch quota.
func inventorySignature(rows []Account, isolated map[string]string) string {
	lines := make([]string, 0, len(rows)+len(isolated))
	for _, row := range rows {
		selection := "-"
		if s := row.cliSelection; s != nil {
			selection = fmt.Sprintf("%v/%v", s.known, s.target)
		}
		lines = append(lines, fmt.Sprintf("%s|%s|%s|%v|%s|%s|%s", row.key(), row.QuotaGeneration.UTC().Format(time.RFC3339Nano),
			selection, row.Active, row.Credential, row.ReloginBy.UTC().Format(time.RFC3339Nano), row.SharedConfigLoginAt.UTC().Format(time.RFC3339Nano)))
	}
	for tool, account := range isolated {
		lines = append(lines, "isolated|"+tool+"|"+account)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// awaitingWatchQuota reports a row held until the watch reports it again. A
// watch that no longer collects leaves the listing's quota as reported.
func (a *App) awaitingWatchQuota(row Account) bool {
	return row.awaitingWatch && a.watchOwnsRefresh()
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
		help = a.joinParts(help, description)
	}
	ui.Icon(c, actionIcons[icon]).Size(size, size).Shrink(0).TextColor(color).
		Role(ui.RoleStatus).Label(label).Description(description).Tooltip(help)
}
