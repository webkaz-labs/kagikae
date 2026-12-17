package overview

import (
	"context"
	"time"
)

// ConfigureOverview distinguishes an intentional demo from a connected app
// whose first reading has not arrived yet.
func (a *App) ConfigureOverview(reader *Reader) {
	if a.Reader != reader {
		a.cancelOverviewRead()
		a.clearLoginObservations()
		a.accountInventory.reset()
		if a.Reader != nil {
			a.cancelManagementRead()
			a.discardManagementReadings()
		}
		a.cancelAccountDetailChecks()
		a.DismissProjectPinPreview()
	}
	a.Reader = reader
	a.connectOverview()
}

func (a *App) connectOverview() {
	if a.cliIntent {
		return
	}
	a.cliIntent = true
	if !a.live {
		a.Accounts = nil
		a.selected = ""
		a.detailOpen = false
		a.overviewPending = true
	}
}

// StartOverview runs once at readiness, independently of panel visibility.
func (a *App) StartOverview() {
	if a.overviewStarted || !a.cliIntent || a.closed {
		return
	}
	a.overviewStarted = true
	if a.Collector != nil && a.collectionEnabled {
		a.StartCollection()
	} else {
		a.readForeground(true)
	}
}

// ActivateOverview revalidates stale or incomplete readings on focus.
func (a *App) ActivateOverview() {
	a.activateOverview(a.overviewHidden)
}

// OpenOverview checks for new readings when the panel becomes visible.
func (a *App) OpenOverview() {
	a.activateOverview(true)
}

// RestoreHiddenOverview handles app activation when the OS shows the window
// without sending its show or focus event.
func (a *App) RestoreHiddenOverview() {
	if a.overviewHidden {
		a.OpenOverview()
	}
}

func (a *App) activateOverview(opened bool) {
	a.overviewHidden = false
	if a.renewalPresented {
		a.readChatGPT()
		a.refreshAutomaticRenewal()
	} else {
		a.PresentOverview()
	}
	if a.reloginOverviewOpen {
		a.requestAccountInventory()
	} else if a.overviewStarted {
		if opened {
			a.readOverview(true, overviewReadReopen)
		} else {
			a.readForeground(false)
		}
	}
}

// PresentOverview checks renewal when a window is shown, even without focus.
func (a *App) PresentOverview() {
	a.readChatGPT()
	if a.renewalPresented || !a.automaticRenewalAvailable() || a.Publish == nil || a.mutationRunning() {
		return
	}
	a.renewalPresented = true
	a.claudeRenewal.cancelStatusRead()
	a.claudeRenewal.ordinaryDeadlineReadAt = time.Time{}
	a.readAutomaticRenewal()
}

// ReadInitialOverviewFallback gives a shown startup window saved readings while
// its watch has yet to publish a first result.
func (a *App) ReadInitialOverviewFallback() {
	if a.overviewStarted && a.overviewPending && a.collectionState == "starting" {
		a.readForeground(false)
	}
}

func (a *App) overviewNeedsRead(now time.Time) bool {
	if a.overviewPending || a.failed || !a.live || a.accountObservedAt.IsZero() || now.Before(a.accountObservedAt) || now.Sub(a.accountObservedAt) >= 10*time.Minute {
		return true
	}
	for _, row := range a.Accounts {
		if a.needsReadingRefresh(row, now) {
			return true
		}
		if row.Tool == "codex" && row.Active && row.Usage.hasLocalQuotaProvenance() &&
			a.watchOwnsRefresh() && !a.localQuotaOnly() && a.sharedCodexTrial() == "" {
			_, fileTrial := a.Collector.codexLiveFileChoice()
			if !fileTrial {
				return true
			}
		}
	}
	return a.sharedClaudeUsage != nil && a.needsReadingRefresh(Account{Tool: "claude", Usage: a.sharedClaudeUsage}, now)
}

func (a *App) needsReadingRefresh(row Account, now time.Time) bool {
	if row.Usage == nil || a.preSwitchUsage(row) || stale(row, now) {
		return true
	}
	if f := row.statuslinePeriod(); f != nil && (f.PriorCallback || !f.freshAt(now) ||
		f.Window.resetElapsed(now)) {
		return true
	}
	windows := currentWindows(row, now)
	return len(windows) == 0 || (row.Tool == "claude" && len(overviewMissingPeriods(row, windows, now)) != 0)
}

// RefreshMenuBarQuota reads the existing local or cached quota projection.
func (a *App) RefreshMenuBarQuota() {
	if !a.overviewStarted || a.closed || a.loading || a.mutationRunning() || a.collectionBusy ||
		a.switchPreviewing || a.switchPlan != nil {
		return
	}
	if a.watchOwnsRefresh() {
		if a.persistentKae != nil || a.watchMarksRefresh {
			a.Collector.requestRefresh(a.collectionGeneration)
		}
		return
	}
	a.readOverview(true, overviewReadTray)
}

type overviewReadOrigin uint8

const (
	overviewReadForeground overviewReadOrigin = iota
	overviewReadDetail
	overviewReadTray
	overviewReadReopen
)

func (a *App) readForeground(force bool) { a.readOverview(force, overviewReadForeground) }

func (a *App) readOverview(force bool, origin overviewReadOrigin) {
	tray := origin == overviewReadTray
	reopen := origin == overviewReadReopen
	keepPreview := tray || reopen && !a.quickSwitchAuto
	if a.closed || !a.cliIntent || a.Publish == nil || a.loading || a.mutationRunning() || a.collectionBusy {
		return
	}
	if a.collectionState == "starting" && a.watchAccountReadback {
		return
	}
	now := a.Now()
	if !force && (!a.overviewNeedsRead(now) || !a.foregroundAttempt.IsZero() && now.Sub(a.foregroundAttempt) < 30*time.Second) {
		return
	}
	if !tray && a.watchOwnsRefresh() {
		a.foregroundAttempt = now
		if !keepPreview {
			a.invalidateSwitchPreview()
		}
		a.requestWatchRefresh()
		a.notifyMenuBarQuotaChanged()
		return
	}
	if a.Reader == nil || a.accountInventory.cancel != nil {
		return
	}
	a.foregroundAttempt = now
	if !keepPreview {
		a.invalidateSwitchPreview()
	}
	a.cancelOverviewRead()
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.loading = true
	a.reopenQuotaPending = reopen && a.live
	a.trayQuotaPending = tray
	a.detailQuotaPending = origin == overviewReadDetail
	a.notifyMenuBarQuotaChanged()
	reader, publish, generation, clock := a.Reader, a.Publish, a.collectionGeneration, a.Now
	go func() {
		result, err := reader.cachedAccounts(ctx)
		completedAt := clock()
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.collectionGeneration || !a.cliIntent {
				return
			}
			a.cancelOverviewRead()
			if err != nil {
				a.withdrawClaudeLoginObservations(a.Accounts)
			}
			if tray && err != nil {
				return
			}
			a.overviewPending = false
			a.failed = err != nil
			if err == nil {
				scope := a.managementScope()
				if tray || reopen {
					a.revalidateSwitchPreview(result.accounts)
				}
				if result.partial {
					a.withdrawClaudeLoginObservations(result.accounts)
				} else {
					a.reconcileClaudeLoginObservations(result.accounts, true)
					a.retainManagedLogins(result.accounts, completedAt)
				}
				a.replaceOverview(result.accounts)
				a.sharedClaudeUsage = result.sharedClaudeUsage
				a.isolatedSelections = result.isolatedSelections
				a.accountPartial = result.partial
				a.accountObservedAt = completedAt
				a.live = true
				a.managementCLI = true
				a.reconcile()
				a.setClaudePlaintext(result.claudePlaintext)
				a.setClaudeLoginMismatch(result.claudeLoginMismatch)
				if origin == overviewReadForeground || reopen {
					a.refreshAutomaticRenewal()
				}
				if scope != a.managementScope() {
					a.invalidateSessions()
				}
			}
		})
	}()
}

func (a *App) watchOwnsRefresh() bool {
	return a.Collector != nil && a.collectionState == "collecting" &&
		(a.localQuotaOnly() || a.Collector.refreshWatch(a.collectionGeneration) != nil)
}

func (a *App) requestWatchRefresh() bool {
	if !a.Collector.requestRefresh(a.collectionGeneration) {
		a.failed = true
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.loading = true
	a.watchRefreshPending = true
	a.failed = false
	publish := a.Publish
	if publish == nil {
		// Without a publisher the deadline cannot reach the UI thread;
		// production always sets Publish before a read is possible.
		return true
	}
	wait := a.watchRefreshTimer
	if wait == nil {
		wait = realWatchRefreshTimer
	}
	fired, stop := wait(watchRefreshDeadline)
	go func() {
		defer stop()
		select {
		case <-ctx.Done():
		case <-fired:
			publish(func() {
				if ctx.Err() == nil {
					a.failWatchRefresh()
				}
			})
		}
	}()
	return true
}

const watchRefreshDeadline = 20 * time.Second

func realWatchRefreshTimer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (a *App) replacingOverview() bool {
	return a.loading && !a.reopenQuotaPending && !a.watchRefreshPending && !a.trayQuotaPending && !a.detailQuotaPending
}

func (a *App) failWatchRefresh() {
	a.cancelOverviewRead()
	a.failed = true
}
