package overview

import (
	"context"
	"slices"
	"strings"
	"time"
)

// ConfigureCollection is called only for an explicitly configured CLI binary.
// Tests inject a temporary preferences path; demo construction never reads it.
func (a *App) ConfigureCollection(c *Collector, prefs CollectionPreferences) error {
	a.connectOverview()
	if a.Collector != c {
		a.clearLoginObservations()
		a.cancelAccountDetailChecks()
	}
	a.Collector = c
	a.collectionPrefs = prefs
	enabled, err := prefs.Load()
	a.collectionEnabled = enabled
	a.collectionState = "stopped"
	if err != nil {
		a.collectionState = "prefsFailed"
	}
	return err
}

func (a *App) localQuotaOnly() bool { return a.Collector != nil && a.Collector.localOnly }

func (a *App) sharedCodexTrial() string {
	if a.Collector == nil {
		return ""
	}
	_, account := a.Collector.codexSharedFileChoice()
	return account
}

func (a *App) StartCollection() {
	a.startCollection(false)
}

func (a *App) startCollection(afterAccountMutation bool) {
	if a.closed || a.Collector == nil || !a.collectionEnabled || a.collectionBusy || a.mutationRunning() || a.Publish == nil {
		return
	}
	a.connectOverview()
	a.clearOverviewTransientState()
	a.cancelQuickSwitchRead()
	if afterAccountMutation {
		a.accountInventory.reset()
	} else {
		a.accountInventory.cancelRead()
	}
	a.cancelOverviewRead()
	a.collectionGeneration = a.Collector.SetEnabled(true)
	a.watchAccountReadback = afterAccountMutation
	a.watchMarksRefresh = false
	generation := a.collectionGeneration
	a.cancelWatchRestart()
	a.collectionState = "starting"
	a.notifyMenuBarQuotaChanged()
	a.runWatch(generation)
}

// runWatch starts a watch for generation and applies its events.
func (a *App) runWatch(generation uint64) {
	collector, publish := a.Collector, a.Publish
	go collector.Start(generation, func(event CollectionEvent) {
		publish(func() {
			if a.closed || !a.collectionEnabled || event.Generation != a.collectionGeneration {
				return
			}
			if a.mutationRunning() {
				// The reading waits for the operation's own restart or read;
				// a stop is kept, as no later event repeats it.
				if event.Unavailable {
					a.watchAccountReadback = false
					a.collectionState = "unavailable"
					a.clearLoginObservations()
					a.noteWatchStop(event.Stop)
				}
				return
			}
			if event.Snapshot != nil {
				if event.Snapshot.Phase != "baseline" {
					a.watchAccountReadback = false
				}
				a.applyQuota(*event.Snapshot)
				a.collectionState = "collecting"
				if event.Snapshot.Phase == "baseline" {
					a.collectionState = "starting"
				} else {
					a.noteWatchReport()
				}
			}
			if event.Unavailable {
				readAfterMutation := a.watchAccountReadback
				a.watchAccountReadback = false
				a.overviewPending = false
				a.collectionState = "unavailable"
				a.clearLoginObservations()
				a.noteWatchStop(event.Stop)
				if !a.live {
					a.failed = true
					a.readForeground(true)
				} else if readAfterMutation {
					a.readOverview(true, overviewReadTray)
				} else if a.watchRefreshPending {
					a.failWatchRefresh()
				}
			}
			if event.Warning {
				a.collectionWarning = true
			}
		})
	})
}

func (a *App) applyQuota(snapshot quotaSnapshot) {
	scope := a.managementScope()
	if snapshot.RefreshProjection {
		a.watchMarksRefresh = true
	} else {
		a.watchHoldRefresh = holdRefresh{}
	}
	a.cancelOverviewRead()
	var isolated map[string]string
	if snapshot.SelectionState == "known" {
		isolated = indexIsolatedSelections(*snapshot.Isolated)
	}
	selections, _ := snapshot.selections()
	sharedTrial := a.sharedCodexTrial()
	var advice map[[2]string]*launchAdvice
	if a.defaultProviderWatch(sharedTrial) {
		advice = snapshot.launchAdvice(a.Now())
	}
	rows := make([]Account, 0, len(snapshot.Accounts))
	for _, source := range snapshot.Accounts {
		if hiddenTools[source.Tool] {
			continue
		}
		isSharedTarget := source.Tool == "codex" && source.Name == sharedTrial
		row := Account{
			Tool: source.Tool, Name: source.Name, launchAdvice: advice[[2]string{source.Tool, source.Name}],
			Credential: source.Credential, ReloginBy: source.ReloginBy,
			SharedConfigLoginAt:    source.SharedConfigLoginAt,
			ReloginWarningStore:    source.ReloginWarningStore,
			ReloginCommand:         source.ReloginCommand,
			UserSettingsReference:  source.UserSettingsReference,
			SharedLoginObservation: source.SharedLoginObservation,
			Usage:                  source.Usage, Forecasts: source.Forecasts, QuotaHistory: source.QuotaHistory,
			QuotaGeneration:      source.QuotaGeneration,
			QuotaPreviousPeriods: source.QuotaPreviousPeriods,
			QuotaState:           source.State, RequestAuthentication: source.RequestAuthentication, QuotaObservedAt: snapshot.ObservedAt,
			UnavailableReason:      source.UnavailableReason,
			LiveFileStatus:         source.LiveFileStatus,
			quotaRefreshProjection: snapshot.RefreshProjection && isSharedTarget,
		}
		if source.Usage != nil {
			// The reading keeps its watch provenance when a listing retains it.
			reading := *source.Usage
			reading.fromWatch = true
			row.Usage = &reading
		}
		if snapshot.Phase == "complete" && !snapshot.RefreshProjection && source.ManagedLogin != "" {
			row.managedLogin = codexLoginObservation{source.ManagedLogin, snapshot.ObservedAt}
		}
		if !source.SampledSnapshotAt.IsZero() {
			row.QuotaObservedAt = source.SampledSnapshotAt
		}
		if row.Credential != "" {
			// The CLI carry fills an unreadable saved login's credential from
			// the scheduled snapshot, so that credential keeps the snapshot's
			// time. Other rows read their credential from the current inventory.
			row.SavedAuthObservedAt = snapshot.ObservedAt
			if snapshot.RefreshProjection && source.UnavailableReason == quotaSavedCredentialUnreadable && !source.SampledSnapshotAt.IsZero() {
				row.SavedAuthObservedAt = source.SampledSnapshotAt
			}
		}
		if sharedTrial != "" && row.QuotaState == "unavailable" && !isSharedTarget {
			row.QuotaState = ""
		}
		if snapshot.SelectionState == "known" {
			row.Active = source.Active != nil && *source.Active
		}
		row.setGlobalSelection(isolated)
		row.setCLISelection(selections)
		rows = append(rows, row)
	}
	baseline := snapshot.Phase == "baseline" && a.defaultProviderWatch(sharedTrial)
	var incompleteAuth bool
	if baseline {
		incompleteAuth = a.retainUnprobedWatchAuthentication(rows, sharedTrial, true, false)
		a.reconcileClaudeLoginObservations(rows, false)
	} else {
		a.reconcileClaudeLoginObservations(rows, a.watchChecksClaudeDeadline(snapshot, sharedTrial))
		incompleteAuth = a.retainUnprobedWatchAuthentication(rows, sharedTrial, false, false)
	}
	if snapshot.RefreshProjection {
		a.retainManagedLogins(rows, a.Now())
	}
	read := &a.accountInventory
	protectInventory := !read.observedAt.IsZero() || read.watchConflict
	differentInventory := (protectInventory || read.cancel != nil) && a.watchInventoryDiffers(a.Accounts, a.isolatedSelections, rows, isolated, sharedTrial)
	conflict := differentInventory && protectInventory
	confirmInventory := conflict || read.watchConflict
	if confirmInventory {
		a.noteConflictingWatch(rows, isolated, sharedTrial)
		// The retained rows hide the conflict, so a global review binds to it here.
		a.noteGlobalSelection(rows)
	}
	var shared *Reading
	if snapshot.SharedClaudeUsage != nil {
		reading := *snapshot.SharedClaudeUsage
		reading.fromWatch = true
		shared = &reading
	}
	if conflict {
		rows = a.updateCompatibleWatchQuota(rows, a.defaultProviderWatch(sharedTrial))
		isolated, shared = a.isolatedSelections, a.sharedClaudeUsage
	} else {
		read.watchChangedDuringRead = read.watchChangedDuringRead || differentInventory && read.cancel != nil
		a.accountPartial = false
		if !incompleteAuth && !read.watchConflict && read.cancel == nil {
			read.revalidate = false
			read.status = ""
		}
	}
	a.revalidateSwitchPreview(rows)
	a.replaceOverviewRows(rows)
	if !conflict {
		a.accountObservedAt = snapshot.ObservedAt
	}
	a.isolatedSelections, a.sharedClaudeUsage = isolated, shared
	a.overviewPending = false
	a.live = true
	a.managementCLI = true
	a.failed = false
	read.watchAuthIncomplete = incompleteAuth
	a.reconcile()
	// The paths describe files now, not the inventory, so a conflicting
	// inventory does not hold them back.
	a.setClaudePlaintext(claudePlaintextPaths(snapshot.ClaudePlaintext))
	a.addClaudePlaintextMoved(claudePlaintextMoved(snapshot.ClaudePlaintextMoves))
	if confirmInventory {
		a.requestWatchInventoryConfirmation()
	}
	if snapshot.Phase == "complete" && !snapshot.RefreshProjection {
		a.refreshAutomaticRenewal()
	}
	if scope != a.managementScope() {
		a.invalidateSessions()
	}
}

func (a *App) watchChecksClaudeDeadline(snapshot quotaSnapshot, sharedTrial string) bool {
	return snapshot.Phase == "complete" && !snapshot.RefreshProjection && a.defaultProviderWatch(sharedTrial)
}

func (a *App) defaultProviderWatch(sharedTrial string) bool {
	if a.localQuotaOnly() || sharedTrial != "" {
		return false
	}
	if a.Collector != nil {
		_, liveTrial := a.Collector.codexLiveFileChoice()
		return !liveTrial
	}
	return true
}

func (a *App) retainManagedLogins(rows []Account, now time.Time) {
	mode, shared, isolated := recordedGlobalSelection(a.Accounts, "codex")
	nextMode, nextShared, nextIsolated := recordedGlobalSelection(rows, "codex")
	_, known := recordedSwitchSelection(a.Accounts, "codex")
	_, nextKnown := recordedSwitchSelection(rows, "codex")
	if !known || !nextKnown || mode != nextMode || shared != nextShared || isolated != nextIsolated {
		return
	}
	previous := indexAccounts(a.Accounts)
	for i, row := range rows {
		if row.Tool != "codex" || row.QuotaState == "credential_changed" || row.QuotaState == "clock_reversed" {
			continue
		}
		old := previous[row.key()]
		if old.managedLogin.stateAt(now) != "" && sameAccountRegistration(old, row) &&
			old.Credential == row.Credential && old.ReloginBy.Equal(row.ReloginBy) {
			rows[i].managedLogin = old.managedLogin
		}
	}
}

func (a *App) revalidateSwitchPreview(rows []Account) {
	if a.switchPreviewing || a.switchPlan != nil {
		if target, ok := a.switchTarget(); ok {
			before, wasKnown := recordedSwitchSelection(a.Accounts, target.Tool)
			after, known := recordedSwitchSelection(rows, target.Tool)
			if wasKnown && known && before == after && slices.ContainsFunc(rows, func(row Account) bool {
				return row.Tool == target.Tool && row.Name == target.Account && row.QuotaState != "credential_changed"
			}) {
				return
			}
		}
	}
	if a.quickSwitchAuto {
		a.quickSwitchAuto = false
		a.openQuickSwitchReview()
	}
	retry := a.quickSwitchTarget != nil && (a.quickSwitchReviewStale ||
		a.switchPreviewing || (a.switchPlan != nil && a.switchPlan.Confirmed))
	a.invalidateSwitchPreview()
	a.quickSwitchReviewStale = retry
}

func (a *App) SetCollectionEnabled(enabled bool) {
	if a.closed || a.Collector == nil || a.collectionBusy || a.mutationRunning() || a.Publish == nil {
		return
	}
	a.collectionEnabled = enabled
	a.collectionWarning = false
	if enabled {
		a.watchRestart.stops = 0
		a.StartCollection()
	} else {
		a.suspendCollection("stopping")
	}
	a.collectionBusy = true
	generation := a.collectionGeneration
	collector, prefs, publish := a.Collector, a.collectionPrefs, a.Publish
	done := make(chan struct{})
	a.collectionDone = done
	go func() {
		if !enabled {
			collector.WaitStopped()
		}
		err := prefs.Save(enabled)
		close(done)
		publish(func() {
			if a.closed || generation != a.collectionGeneration {
				return
			}
			a.collectionBusy = false
			if !enabled {
				a.collectionState = "stopped"
			}
			if err != nil {
				a.collectionWarning = true
			}
		})
	}()
}

func (a *App) clearLoginObservations() {
	for i := range a.Accounts {
		a.Accounts[i].managedLogin = codexLoginObservation{}
		a.Accounts[i].SharedLoginObservation = nil
		a.Accounts[i].launchAdvice = nil
	}
}

func (a *App) suspendCollection(state string) {
	defer a.notifyMenuBarQuotaChanged()
	if a.Collector == nil {
		return
	}
	a.CloseOverview()
	a.cancelWatchRestart()
	a.overviewPending = false
	a.collectionGeneration = a.Collector.SetEnabled(false)
	a.collectionState = state
	a.clearLoginObservations()
}

func (a *App) ClearCollection() {
	if a.closed || a.Collector == nil || a.localQuotaOnly() || a.collectionBusy || a.mutationRunning() || a.Publish == nil {
		return
	}
	a.CloseOverview()
	a.discardPrevious()
	for i := range a.Accounts {
		a.Accounts[i].rememberedPeriods = nil
	}
	a.historyInvalid = true
	a.collectionEnabled = false
	a.suspendCollection("clearing")
	a.collectionBusy = true
	a.collectionWarning = false
	generation := a.collectionGeneration
	collector, prefs, publish := a.Collector, a.collectionPrefs, a.Publish
	ctx, cancel := context.WithCancel(context.Background())
	a.collectionCancel = cancel
	done := make(chan struct{})
	a.collectionDone = done
	go func() {
		err := collector.Clear(ctx)
		saveErr := prefs.Save(false)
		close(done)
		cancel()
		publish(func() {
			if a.closed || generation != a.collectionGeneration {
				return
			}
			a.collectionBusy = false
			a.collectionCancel = nil
			a.collectionState = "cleared"
			if err != nil {
				a.collectionState = "clearFailed"
			}
			if saveErr != nil {
				a.collectionWarning = true
			}
			if err == nil {
				for i := range a.Accounts {
					a.Accounts[i].Forecasts = nil
					a.Accounts[i].QuotaHistory = nil
				}
			}
		})
	}()
}

func (a *App) quotaStopped() bool {
	return a.Collector != nil && a.collectionState != "collecting" && a.live
}

const forecastFreshness = 15 * time.Minute

func (a *App) currentQuotaResponse(row Account, now time.Time) bool {
	if !a.live || a.replacingOverview() || a.failed || a.collectionState != "collecting" ||
		(row.QuotaState != "sampled" && row.QuotaState != "credential_changed") ||
		row.RequestAuthentication != "" || row.Usage == nil || row.Usage.Observation == nil || a.preSwitchUsage(row) {
		return false
	}
	o := row.Usage.Observation
	if o.Delivery != "remote_response" || o.TimeBasis != "client_response" || o.At.IsZero() || now.Before(o.At) || now.Sub(o.At) >= forecastFreshness || row.QuotaObservedAt.IsZero() || o.At.After(row.QuotaObservedAt) || now.Before(row.QuotaObservedAt) || now.Sub(row.QuotaObservedAt) >= forecastFreshness {
		return false
	}
	return true
}

func (a *App) overviewFrameDelay(now time.Time) time.Duration {
	delay := time.Minute
	if a.quickSwitchOpen {
		return delay
	}
	if reading := a.currentSharedClaudeQuota(now); reading != nil {
		for _, deadline := range [...]time.Time{reading.FreshUntil, reading.DisplayFreshUntil} {
			if untilStale := deadline.Sub(now); untilStale > 0 {
				delay = min(delay, untilStale)
			}
		}
		for _, w := range reading.Windows {
			if untilReset := w.ResetsAt.Sub(now); untilReset > 0 {
				delay = min(delay, untilReset)
			}
		}
	}
	for _, row := range a.Accounts {
		if advice := row.currentLaunchAdvice(now); advice != nil {
			for _, deadline := range [...]time.Time{advice.ValidUntil, advice.RecheckAt, advice.toolRecheck} {
				if !deadline.IsZero() {
					delay = min(delay, deadline.Sub(now))
				}
			}
		}
		if row.managedLogin.stateAt(now) != "" {
			delay = min(delay, row.managedLogin.observedAt.Add(managedLoginFreshness).Sub(now))
		}
		if row.LiveFileStatus == quotaLiveFileSampled {
			if at := a.quotaAuthenticationAt(row, now); !at.IsZero() {
				delay = min(delay, at.Add(responseFreshness).Sub(now))
			}
		}
		for _, period := range row.rememberedPeriods {
			if untilReset := period.ResetsAt.Sub(now); period.visibleAt(now) && untilReset > 0 {
				delay = min(delay, untilReset)
			}
			if untilExpiry := period.at.Add(rememberedQuotaRetention).Sub(now); period.selectedByCLI && untilExpiry > 0 {
				delay = min(delay, untilExpiry)
			}
		}
		if row.Usage == nil {
			continue
		}
		if fallback := row.openStatuslinePeriod(now); fallback != nil {
			for _, deadline := range [...]time.Time{
				fallback.Window.ResetsAt,
				fallback.FreshUntil,
				fallback.DisplayFreshUntil,
			} {
				if until := deadline.Sub(now); until > 0 {
					delay = min(delay, until)
				}
			}
		}
		for _, conflict := range row.Usage.WindowConflicts {
			if untilReset := conflict.nextChange(now).Sub(now); untilReset > 0 {
				delay = min(delay, untilReset)
			}
		}
		if untilDisplayStale := row.Usage.DisplayFreshUntil.Sub(now); untilDisplayStale > 0 {
			delay = min(delay, untilDisplayStale)
		}
		untilStale := row.Usage.FreshUntil.Sub(now)
		if untilStale > 0 && untilStale < delay && !a.readingStale(row, now) && len(currentWindows(row, now)) > 0 {
			delay = untilStale
		}
		for _, w := range row.Usage.Windows {
			if untilReset := w.ResetsAt.Sub(now); untilReset > 0 {
				delay = min(delay, untilReset)
			}
			expectedAt := a.forecastExpectedAt(row, w, now)
			if !expectedAt.IsZero() || len(a.currentQuotaTrend(row, w, now)) > 0 {
				delay = min(delay, forecastFreshness-now.Sub(row.Usage.Observation.At))
			}
			if expectedAt.After(now) {
				delay = min(delay, expectedAt.Sub(now))
			}
		}
	}
	return delay
}

// remainingForecast only ages the CLI's conditional ETA; it never derives pace
// from readings or turns an elapsed estimate into a current 100% observation.
func (a *App) remainingForecast(row Account, w Window, now time.Time) time.Duration {
	return max(0, a.forecastExpectedAt(row, w, now).Sub(now))
}

func (a *App) forecastExpectedAt(row Account, w Window, now time.Time) time.Time {
	if w.Used >= 100 || row.QuotaState != "sampled" || !a.currentQuotaResponse(row, now) {
		return time.Time{}
	}
	f := windowForecast(row, w)
	if f.State != "numeric" || f.Basis != "client_response" || f.SecondsToLimit == nil || *f.SecondsToLimit <= 0 ||
		!f.ResetsAt.Equal(w.ResetsAt) || !f.ResetsAt.After(now) {
		return time.Time{}
	}
	expectedAt := row.Usage.Observation.At.Add(time.Duration(*f.SecondsToLimit) * time.Second)
	if !expectedAt.Before(f.ResetsAt) {
		return time.Time{}
	}
	return expectedAt
}

// roughForecastExpectedAt is the CLI's rough limit time for an uneven pace,
// under the same response and reset checks as forecastExpectedAt.
func (a *App) roughForecastExpectedAt(row Account, w Window, now time.Time) time.Time {
	if w.Used >= 100 || row.QuotaState != "sampled" || !a.currentQuotaResponse(row, now) {
		return time.Time{}
	}
	f := windowForecast(row, w)
	rough := f.Rough
	if f.State != "unstable" || f.Basis != "client_response" || !f.ResetsAt.Equal(w.ResetsAt) || !f.ResetsAt.After(now) ||
		rough.LimitAt.IsZero() || rough.ResetAt.After(f.ResetsAt) || !rough.LimitAt.Before(rough.ResetAt) ||
		!rough.LimitAt.After(row.Usage.Observation.At) {
		return time.Time{}
	}
	return rough.LimitAt
}

func (a *App) forecastElapsed(row Account, w Window, now time.Time) bool {
	expectedAt := a.forecastExpectedAt(row, w, now)
	return !expectedAt.IsZero() && !expectedAt.After(now)
}

func windowForecast(row Account, w Window) Forecast {
	key := windowKey(w.ID, w.Minutes)
	for _, f := range row.Forecasts {
		if windowKey(f.ID, f.Minutes) == key {
			return f
		}
	}
	return Forecast{}
}

func (a *App) currentForecastState(row Account, w Window, now time.Time, old bool) string {
	if old || w.Used >= 100 || a.localQuotaOnly() || !a.currentQuotaResponse(row, now) {
		return ""
	}
	f := windowForecast(row, w)
	if f.Basis != "client_response" || !f.ResetsAt.Equal(w.ResetsAt) {
		return ""
	}
	if w.ResetsAt.IsZero() {
		// A window at 0% without a reset has not started; the CLI gives it the
		// ordinary warmup or flat outlook instead of missing_reset.
		// Used == 0 guards against a CLI of another version labelling a used window.
		if f.State == "missing_reset" || w.Used == 0 && (f.State == "insufficient_history" || f.State == "flat") {
			return f.State
		}
		return ""
	}
	if !w.ResetsAt.After(now) {
		return ""
	}
	switch f.State {
	case "insufficient_history", "flat", "unstable", "reset_continuity_unknown", "reset_first":
		return f.State
	}
	return ""
}

func (a *App) compactForecastLabel(state string) string {
	switch state {
	case "insufficient_history":
		return a.text("forecastWarmupCompact")
	case "flat":
		return a.text("forecastFlatCompact")
	case "unstable":
		return a.text("forecastUnstableCompact")
	case "reset_continuity_unknown":
		return a.text("forecastResetContinuityCompact")
	case "reset_first":
		return a.text("forecastResetFirstCompact")
	}
	return ""
}

func (a *App) numericForecast(row Account, w Window, now time.Time) string {
	return a.forecastEstimateLabel(a.remainingForecast(row, w, now))
}

func (a *App) forecastEstimateLabel(remaining time.Duration) string {
	if remaining > 0 {
		return a.text("limitEstimate") + " " + forecastETALabel(remaining)
	}
	return ""
}

func (a *App) activeLabel(row Account) string {
	if row.GlobalMode == "isolated" {
		if row.Name == row.IsolatedAccount {
			return a.text("isolatedGlobal")
		}
		return a.text("sharedRecorded")
	}
	if row.GlobalMode == "unknown" {
		return a.text("sharedRecorded")
	}
	return a.text("activeCompact")
}

func (a *App) awaitingSharedForecast(row Account) bool {
	if a.Collector == nil || a.collectionState != "collecting" || a.failed || row.Tool != "codex" ||
		!row.Active || row.GlobalMode != "shared" || row.RequestAuthentication != "" || row.LiveFileStatus != "" ||
		len(row.Forecasts) != 0 || (row.QuotaState != "cache_replay" &&
		!(row.QuotaState == "unavailable" && row.quotaRefreshProjection)) {
		return false
	}
	_, selected := a.Collector.codexSharedFileChoice()
	return selected != "" && row.Name == selected && selected == a.activeSharedCodexAccount()
}

func (a *App) forecastUnavailableReason(row Account, w Window, now time.Time) string {
	reason, _ := a.forecastUnavailable(row, w, now)
	return reason
}

// forecastUnavailable gives the reason no estimate is shown and, when that
// reason comes from a failed, refreshing, waiting or inactive reading, its
// short word for the detail. Other reasons, including a stale, replayed or
// unavailable reading, give no word and may fold, as the quota row keeps them
// out of the warning color.
func (a *App) forecastUnavailable(row Account, w Window, now time.Time) (reason, attention string) {
	// reasonFor gives the reason text and, for a non-empty wordKey, its short word.
	reasonFor := func(key, wordKey string) (string, string) {
		if wordKey == "" {
			return a.text(key), ""
		}
		return a.text(key), a.text(wordKey)
	}
	if row.RequestAuthentication == quotaRequestAuthRejected {
		return reasonFor("quotaRowAuthRejected", "forecastAttentionReadFailed")
	}
	if a.awaitingSharedForecast(row) {
		return reasonFor("forecastAwaitingShared", "forecastAttentionWaiting")
	}
	if label := a.providerQuotaStateLabel(row); label != "" {
		if row.QuotaState == "cooldown" {
			return label, a.text("forecastAttentionWaiting")
		}
		return label, ""
	}
	switch row.QuotaState {
	case "request_failed":
		return reasonFor("forecast_read_failed", "forecastAttentionReadFailed")
	case "pending":
		if a.failed {
			return reasonFor("forecast_read_failed", "forecastAttentionReadFailed")
		}
		if a.collectionState == "starting" || a.collectionState == "collecting" {
			return reasonFor("forecast_refreshing", "forecastAttentionRefreshing")
		}
		return reasonFor("forecast_not_collecting", "forecastAttentionNotCollecting")
	}
	if f := windowForecast(row, w); f.State != "" {
		if !f.ResetsAt.IsZero() && !f.ResetsAt.Equal(w.ResetsAt) {
			return reasonFor("forecast_reset_continuity_unknown", "")
		}
		if f.State != "numeric" {
			return reasonFor("forecast_"+f.State, "")
		}
		switch {
		case a.forecastElapsed(row, w, now):
			return reasonFor("forecastEstimateElapsed", "forecastAttentionWaiting")
		case !a.live || a.collectionState != "collecting":
			return reasonFor("forecast_not_collecting", "forecastAttentionNotCollecting")
		case a.replacingOverview():
			return reasonFor("forecast_refreshing", "forecastAttentionRefreshing")
		case a.failed:
			return reasonFor("forecast_read_failed", "forecastAttentionReadFailed")
		}
		return reasonFor("forecast_stale", "")
	}
	if row.Usage != nil && row.Usage.Source == "app_server" {
		return reasonFor("forecastAppServerUnavailable", "")
	}
	return reasonFor("forecast_insufficient_history", "")
}

func forecastETALabel(remaining time.Duration) string {
	return "~" + compactDuration(remaining)
}

func compactDuration(remaining time.Duration) string {
	return strings.Replace(duration(remaining), "h0m", "h", 1)
}
