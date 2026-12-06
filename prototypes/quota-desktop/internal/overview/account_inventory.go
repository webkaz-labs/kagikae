package overview

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

type accountInventoryRead struct {
	cancel                  context.CancelFunc
	attemptedAt, observedAt time.Time
	status                  string
	revalidate              bool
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
	if !a.accountPartial {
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
				read.status = "unavailable"
				return
			}
			if result.partial && a.live {
				read.status = "partial"
				return
			}
			a.applyAccountInventory(result, observedAt)
		})
	}()
}

func (a *App) applyAccountInventory(result accountResult, observedAt time.Time) {
	scope := a.managementScope()
	watchRunning := a.collectionState == "collecting" && a.Collector != nil
	if watchRunning {
		a.retainEquivalentWatchQuota(result.accounts, observedAt)
		if a.sharedClaudeUsage != nil && a.sharedClaudeUsage.fromWatch &&
			equivalentQuotaReading(a.sharedClaudeUsage, result.sharedClaudeUsage) {
			result.sharedClaudeUsage = a.sharedClaudeUsage
		}
	}
	a.revalidateSwitchPreview(result.accounts)
	a.replaceOverview(result.accounts)
	a.sharedClaudeUsage = result.sharedClaudeUsage
	a.isolatedSelections = result.isolatedSelections
	a.accountPartial = result.partial
	if !watchRunning || a.accountObservedAt.IsZero() {
		a.accountObservedAt = observedAt
	}
	a.accountInventory.observedAt = observedAt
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

func (a *App) retainEquivalentWatchQuota(rows []Account, now time.Time) {
	previous := make(map[string]Account, len(a.Accounts))
	for _, row := range a.Accounts {
		previous[row.key()] = row
	}
	for i := range rows {
		row := &rows[i]
		old := previous[row.key()]
		if old.QuotaObservedAt.IsZero() || now.Before(old.QuotaObservedAt) || readingTooOld(old.QuotaObservedAt, now) ||
			old.QuotaState == "credential_changed" || old.QuotaState == "clock_reversed" ||
			old.QuotaGeneration.IsZero() || !old.QuotaGeneration.Equal(row.QuotaGeneration.Time) ||
			!old.ReloginBy.Equal(row.ReloginBy) || !old.SharedConfigLoginAt.Equal(row.SharedConfigLoginAt) ||
			old.Active != row.Active {
			continue
		}
		before, wasKnown := recordedSwitchSelection(a.Accounts, row.Tool)
		after, known := recordedSwitchSelection(rows, row.Tool)
		if !wasKnown || !known || before != after {
			continue
		}
		if !equivalentQuotaReading(old.Usage, row.Usage) || old.Usage != nil &&
			(stale(old, now) || now.Before(old.Usage.ObservedAt) || readingTooOld(old.Usage.recordedAt(), now) || a.preSwitchUsage(old)) {
			continue
		}
		row.Usage = old.Usage
		row.Forecasts = old.Forecasts
		row.QuotaState = old.QuotaState
		row.RequestAuthentication = old.RequestAuthentication
		row.QuotaObservedAt = old.QuotaObservedAt
		row.LiveFileStatus = old.LiveFileStatus
		row.ManagedLogin = old.ManagedLogin
		row.quotaRefreshProjection = old.quotaRefreshProjection
	}
}

func equivalentQuotaReading(left, right *Reading) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Source == right.Source &&
		left.ObservedAt.Equal(right.ObservedAt) && left.recordedAt().Equal(right.recordedAt()) &&
		slices.EqualFunc(left.Windows, right.Windows, func(left, right Window) bool {
			return left.ID == right.ID && left.Minutes == right.Minutes && left.Used == right.Used && left.ResetsAt.Equal(right.ResetsAt)
		})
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
