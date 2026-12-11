package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	quotaSynopsis = "quota watch [--include-local-usage] [--codex-live-file|--codex-shared-file ACCOUNT] [--json] | watch --local-only [--json] | codex [--json] | claude [--json] | list --tool TOOL --json | pick --tool TOOL --json [--explain] | history [--json] | history --account TOOL/ACCOUNT --json | clear [--yes|--dry-run] [--json]"
	quotaBusy     = "quota collection is running; stop it and wait before clearing history"
)

type quotaHistoryRevocationError struct{ error }

func (e quotaHistoryRevocationError) Unwrap() error { return e.error }

func CmdQuota(ctx context.Context, args []string) int {
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--config", "-config", "--format", "-format", "--tool", "-tool", "--account", "-account":
			i++
		case "--codex-shared-file", "-codex-shared-file":
			if strings.HasPrefix(args[i+1], "-") {
				return usageError("--codex-shared-file requires a valid account name")
			}
			i++
		}
	}
	flags, positional := splitArgs(args, "--codex-shared-file", "--tool", "--account")
	clear := len(positional) == 1 && positional[0] == "clear"
	var mode quotaFlags
	var extraFlags *flag.FlagSet
	opts, ok := parseCommon("quota", flags, clear, func(fs *flag.FlagSet) {
		registerQuotaFlags(fs, &mode)
		extraFlags = fs
	})
	if !ok {
		return constants.ExitUsage
	}
	if len(positional) != 1 || !slices.Contains([]string{"watch", "codex", "claude", "list", "pick", "history", "clear"}, positional[0]) {
		return usageLine(quotaSynopsis)
	}
	var includeGiven, localGiven, refreshGiven, liveGiven, sharedGiven, fullInventoryGiven, toolGiven, explainGiven, accountGiven bool
	extraFlags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "account":
			accountGiven = true
		case "codex-live-file":
			liveGiven = true
		case "codex-shared-file":
			sharedGiven = true
		case "explain":
			explainGiven = true
		case "full-inventory":
			fullInventoryGiven = true
		case "include-local-usage":
			includeGiven = true
		case "local-only":
			localGiven = true
		case "refresh-stdin":
			refreshGiven = true
		case "tool":
			toolGiven = true
		}
	})
	if accountGiven {
		if positional[0] != "history" {
			return usageError("--account is only valid for quota history")
		}
		if !validQuotaHistoryTarget(mode.account) {
			return usageError("--account requires TOOL/ACCOUNT with tool claude or codex")
		}
		if opts.Format != formatJSON {
			return usageError("quota history --account requires --json")
		}
	}
	if includeGiven && positional[0] != "watch" {
		return usageError("--include-local-usage is only valid for quota watch")
	}
	if localGiven && positional[0] != "watch" {
		return usageError("--local-only is only valid for quota watch")
	}
	if includeGiven && localGiven {
		return usageError("--local-only cannot be combined with --include-local-usage")
	}
	if liveGiven && positional[0] != "watch" {
		return usageError("--codex-live-file is only valid for quota watch")
	}
	if liveGiven && localGiven {
		return usageError("--local-only cannot be combined with --codex-live-file")
	}
	if sharedGiven {
		if positional[0] != "watch" {
			return usageError("--codex-shared-file is only valid for quota watch")
		}
		if localGiven || liveGiven {
			return usageError("--codex-shared-file cannot be combined with --local-only or --codex-live-file")
		}
		if !config.ValidFileName(mode.codexSharedFile) {
			return usageError("--codex-shared-file requires a valid account name")
		}
	}
	if fullInventoryGiven && (!sharedGiven || !mode.includeLocalUsage) {
		return usageError("--full-inventory requires --codex-shared-file and --include-local-usage")
	}
	if refreshGiven && (positional[0] != "watch" || (!mode.localOnly && !mode.includeLocalUsage) || opts.Format != formatJSON) {
		return usageError("--refresh-stdin requires quota watch --json with --local-only or --include-local-usage")
	}
	if clear && !opts.Yes && !opts.DryRun {
		return usageLine(quotaSynopsis)
	}
	pick := positional[0] == "pick"
	if explainGiven && !pick {
		return usageError("--explain is only valid for quota pick")
	}
	view := positional[0] == "list" || pick
	if toolGiven && !view {
		return usageError("--tool is only valid for quota list and quota pick")
	}
	if view {
		if mode.tool != constants.ToolClaude && mode.tool != constants.ToolCodex {
			return usageError("quota list and quota pick require --tool claude or --tool codex")
		}
		if opts.Format != formatJSON {
			return usageError("quota list and quota pick require --json")
		}
	}
	app := newApp(opts.ConfigPath)
	if view {
		return runQuotaAccountView(ctx, app, opts, mode.tool, pick, mode.explain)
	}
	if positional[0] == "codex" || positional[0] == "claude" {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		if positional[0] == "claude" {
			return runOfficialClaudeQuota(ctx, app, opts)
		}
		return runOfficialCodexQuota(ctx, app, opts)
	}
	if positional[0] == "watch" {
		if opts.Format == formatJSON && (mode.localOnly || mode.includeLocalUsage) {
			app.loadQuotaHandoff()
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		var refresh *quotaRefreshInput
		if mode.refreshStdin {
			var stopRefresh func()
			var err error
			refresh, stopRefresh, err = startQuotaRefreshInput(os.Stdin)
			if err != nil {
				return finishWatch(opts, err)
			}
			defer stopRefresh()
		}
		if mode.localOnly {
			ticker := time.NewTicker(usageReadingTTL)
			defer ticker.Stop()
			return runLocalQuotaWatch(ctx, app, opts, ticker.C, refresh)
		}
		return runQuotaWatchWithUsage(ctx, app, opts, nil, mode, refresh)
	}
	if accountGiven {
		return runQuotaAccountHistory(app, opts, mode.account)
	}
	return runQuotaHistory(app, opts, clear)
}

func runQuotaWatch(ctx context.Context, app *App, opts commonOpts, ticks <-chan time.Time) int {
	return runQuotaWatchWithUsage(ctx, app, opts, ticks, quotaFlags{}, nil)
}

type quotaWatchDisplay struct {
	human, previous, history bool
}

func (app *App) quotaWatchDisplay(opts commonOpts, overview, previousPeriods bool) quotaWatchDisplay {
	human := opts.Format != formatJSON
	return quotaWatchDisplay{
		human:    human,
		previous: previousPeriods,
		history:  overview && !human && app.Env.Getenv(constants.QuotaOverviewHistoryEnv) == "1",
	}
}

func (d quotaWatchDisplay) apply(report *quotaSnapshot, samples []quotaHistorySample, historyReadable bool) {
	if !d.human {
		report.setAccountDecisions()
		report.addLiveRoughForecasts()
	}
	if d.previous {
		report.addPreviousClaudePeriods(samples, d.human, historyReadable)
	}
	if d.history && !report.clockReversed {
		report.addOverviewHistory(samples)
	}
}

func runQuotaWatchWithUsage(ctx context.Context, app *App, opts commonOpts, ticks <-chan time.Time, mode quotaFlags, refresh *quotaRefreshInput) int {
	ctx = withHumanQuotaOutput(ctx, opts)
	l, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		return finishWatch(opts, err)
	}
	defer l.Release()
	history, err := loadQuotaHistory(app.quotaHistoryFile())
	if err != nil {
		return finishWatch(opts, err)
	}
	// Future records are excluded from stats, but can disqualify a history seed.
	collector := newQuotaCollectorWithHistory(app, history.Samples)
	collector.reportForecastTrend = mode.includeLocalUsage && opts.Format == formatJSON && app.Env.Getenv(constants.QuotaForecastTrendEnv) == "1"
	normalOverview := mode.normalOverview()
	display := app.quotaWatchDisplay(opts, mode.includeLocalUsage, normalOverview)
	collector.replayManagedCodex = normalOverview
	collector.reportLaunchCandidates = normalOverview && opts.Format == formatJSON && app.Env.Getenv(constants.QuotaLaunchCandidatesEnv) == "1"
	selectedCodexFile := normalOverview && app.Env.Getenv(constants.QuotaSelectedCodexFileEnv) == "1"
	managedCodexFile := normalOverview && app.Env.Getenv(constants.QuotaManagedCodexFileEnv) == "1"
	collector.setQuotaCodexFileSources(selectedCodexFile, managedCodexFile)
	if mode.codexLiveFile {
		collector.readLiveQuota = app.readQuotaLiveCodexFile
	}
	if mode.codexSharedFile != "" {
		collector.sharedCodexAccount = mode.codexSharedFile
		collector.sharedFullInventory = mode.fullInventory
		collector.readLiveQuota = app.readQuotaSharedCodexFile
	}
	liveFileJSON := (mode.codexLiveFile || mode.codexSharedFile != "") && opts.Format == formatJSON
	collector.reportClaudeDeadline = normalOverview && opts.Format == formatJSON && app.requestsClaudeDeadline()
	reportClaudeDeadlineReason := app.Env.Getenv(constants.ClaudeLoginReasonEnv) == "1"
	if normalOverview && opts.Format == formatJSON && app.Env.Getenv(constants.QuotaManagedCodexServerEnv) == "1" {
		collector.managedCodexReadings = make(map[string]managedCodexQuotaReading)
	}
	collector.reportManagedLogin = mode.includeLocalUsage && opts.Format == formatJSON && app.Env.Getenv(constants.QuotaManagedLoginEnv) == "1"
	liveFileStatusRequested := app.Env.Getenv(constants.QuotaLiveFileStatusEnv) == "1"
	reportLiveFileStatus := liveFileJSON && liveFileStatusRequested
	reportOverviewFileFailure := (selectedCodexFile || managedCodexFile) && opts.Format == formatJSON && liveFileStatusRequested
	reportLiveFileUsed := (liveFileJSON || (selectedCodexFile || managedCodexFile) && opts.Format == formatJSON) &&
		app.Env.Getenv(constants.QuotaLiveFileUsedEnv) == "1"
	collector.revokeHistorySeed = func(key toolAccount, generation string) error {
		if history.revokeSeed(key, generation) {
			if err := commitQuotaHistory(app.quotaHistoryFile(), history); err != nil {
				return quotaHistoryRevocationError{err}
			}
		}
		return nil
	}
	var timer *time.Timer
	if ticks == nil {
		timer = time.NewTimer(usageReadingTTL)
		timer.Stop()
		defer timer.Stop()
		ticks = timer.C
	}
	collect := func(gapsOnly bool, publish func(quotaSnapshot) error) (quotaSnapshot, error) {
		acquisition := make(quotaAcquisition)
		defer acquisition.release()
		if publish != nil {
			writeBaseline := publish
			publish = func(baseline quotaSnapshot) error {
				display.apply(&baseline, history.Samples, true)
				return writeBaseline(baseline)
			}
		}
		var commitClaudeCache func()
		report, samples, err := collector.collectUsageWithAcquisition(ctx, mode.includeLocalUsage, gapsOnly, publish, acquisition, func(commit func()) {
			commitClaudeCache = commit
		})
		if err != nil || ctx.Err() != nil {
			return report, err
		}
		loginClockReversed := false
		if collector.reportManagedLogin && !gapsOnly && collector.managedCodexReadings == nil {
			_, loginClockReversed = collector.observeManagedCodex(ctx, &report, true)
		}
		historyAt := app.Now().UTC()
		if historyAt.Before(report.ObservedAt) {
			report.ObservedAt = historyAt
			loginClockReversed = true
		}
		if loginClockReversed {
			samples = collector.discardQuotaClockEvidence(&report, samples)
		} else if len(report.managedCodexReceipts) > 0 && ctx.Err() == nil {
			app.rememberManagedCodexReceipts(ctx, report.managedCodexReceipts, historyAt)
		}
		if !loginClockReversed && commitClaudeCache != nil && ctx.Err() == nil {
			commitClaudeCache()
		}
		acquisition.release()
		if reportLiveFileStatus || reportLiveFileUsed || reportOverviewFileFailure {
			for i := range report.Accounts {
				row := &report.Accounts[i]
				if reportLiveFileUsed && !row.liveFileSampledAt.IsZero() {
					row.LiveFileStatus = constants.QuotaLiveFileSampled
				} else if reportLiveFileStatus {
					row.LiveFileStatus = string(row.liveFileFailure)
				} else if reportOverviewFileFailure && row.State == constants.QuotaUnavailable && row.liveFileFailure == quotaLiveFileUnverified {
					row.LiveFileStatus = constants.QuotaLiveFileUnverified
				}
			}
		}
		history.Samples = append(history.Samples, samples...)
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if !gapsOnly || len(samples) > 0 {
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, historyAt); err != nil {
				return report, err
			}
		}
		if timer != nil && !gapsOnly {
			timer.Reset(time.Until(collector.scheduleFrom.Add(usageReadingTTL)))
		}
		display.apply(&report, history.Samples, true)
		if collector.reportClaudeDeadline && !gapsOnly {
			now := app.Now().UTC()
			timing := app.Env.Getenv(constants.ClaudeLoginObservationEnv) == "2"
			for i := range report.Accounts {
				row := &report.Accounts[i]
				row.SharedLoginObservation = row.SharedLoginObservation.forReport(now, timing)
				if !reportClaudeDeadlineReason && row.SharedLoginObservation != nil {
					row.SharedLoginObservation.Reason = ""
				}
			}
		}
		if collector.reportLaunchCandidates {
			collector.projectLaunchCandidates(&report, app.Now().UTC())
		}
		return report, nil
	}
	var project func() (quotaSnapshot, error)
	// scheduled is a copy of the last complete scheduled snapshot, taken
	// after collection and before later publications can rewrite its rows.
	var scheduled quotaSnapshot
	carryDiagnosis := carriesScheduledDiagnosis(mode, opts.Format)
	if refresh != nil {
		collector.owners = new(sharedUsageOwners)
		collector.retained = map[toolAccount]quotaSampledRow{}
		project = func() (quotaSnapshot, error) {
			if mode.includeLocalUsage && app.Env.Getenv(constants.QuotaRefreshGapsEnv) == "1" {
				report, err := collect(true, nil)
				if err == nil && carryDiagnosis {
					carryScheduledDiagnosis(scheduled, &report)
				}
				return report, err
			}
			report, err := app.projectQuotaSnapshot(ctx, collector.owners, collector)
			if err == nil && collector.managedCodexReadings != nil {
				collector.projectManagedCodexRefresh(&report)
			}
			if err == nil {
				// The account decisions that the carry compares are set here.
				display.apply(&report, history.Samples, true)
				if carryDiagnosis {
					carryScheduledDiagnosis(scheduled, &report)
				}
				if collector.reportLaunchCandidates {
					collector.projectLaunchCandidates(&report, app.Now().UTC())
				}
			}
			return report, err
		}
	}
	return runQuotaStream(ctx, opts, ticks, refresh, project, app.Env.Getenv(constants.QuotaRefreshProjectionEnv) == "1", func(publish func(quotaSnapshot) error) (quotaSnapshot, error) {
		report, err := collect(false, publish)
		if carryDiagnosis && err == nil && report.Phase == constants.QuotaPhaseComplete {
			// Publication can rewrite rows in place, so keep an own copy.
			scheduled = report
			scheduled.Accounts = slices.Clone(report.Accounts)
		}
		return report, err
	})
}

func runLocalQuotaWatch(ctx context.Context, app *App, opts commonOpts, ticks <-chan time.Time, refresh *quotaRefreshInput) int {
	ctx = withHumanQuotaOutput(ctx, opts)
	var owners sharedUsageOwners
	display := app.quotaWatchDisplay(opts, true, true)
	project := func() (quotaSnapshot, error) {
		report, err := app.localQuotaSnapshot(ctx, &owners)
		if err != nil {
			return report, err
		}
		history, historyErr := readQuotaHistory(app.quotaHistoryFile(), report.ObservedAt)
		display.apply(&report, history.Samples, historyErr == nil)
		return report, nil
	}
	return runQuotaStream(ctx, opts, ticks, refresh, project, app.Env.Getenv(constants.QuotaRefreshProjectionEnv) == "1", func(func(quotaSnapshot) error) (quotaSnapshot, error) {
		return project()
	})
}

func runQuotaStream(ctx context.Context, opts commonOpts, ticks <-chan time.Time, refresh *quotaRefreshInput, project func() (quotaSnapshot, error), markProjection bool, tick func(func(quotaSnapshot) error) (quotaSnapshot, error)) int {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	omitCodexReceipt := opts.Format == formatJSON && os.Getenv(constants.QuotaAppServerReceiptEnv) != "1"
	omitClaudeReceipt := opts.Format == formatJSON && os.Getenv(constants.QuotaClaudeProviderReceiptEnv) != "1"
	publish := func(report quotaSnapshot) error {
		report.projectManagedCodexFallback()
		for i := range report.Accounts {
			row := &report.Accounts[i]
			row.Usage = row.Usage.withoutFutureRolloutTime(report.ObservedAt).withoutFutureClaudeReplay(report.ObservedAt).withCurrentStatuslineFallback(report.ObservedAt)
			if usage := row.Usage; usage != nil && usage.Observation != nil {
				dropCodex := omitCodexReceipt && usage.Observation.AppServerReceivedAt != ""
				dropClaude := omitClaudeReceipt && usage.Observation.ClaudeProviderReceivedAt != ""
				if dropCodex || dropClaude {
					copyUsage, observation := *usage, *usage.Observation
					if dropCodex {
						observation.AppServerReceivedAt = ""
					}
					if dropClaude {
						observation.ClaudeProviderReceivedAt = ""
					}
					copyUsage.Observation = &observation
					row.Usage = &copyUsage
				}
			}
			// The deadlines date from the printed times; their class follows
			// the evidence (docs/CLI.md § Quota freshness deadlines).
			row.Usage = row.Usage.withFreshness(report.ObservedAt)
		}
		report.SharedClaudeUsage = report.SharedClaudeUsage.withFreshness(report.ObservedAt)
		if opts.Format == formatJSON {
			return encoder.Encode(report)
		}
		printQuotaSnapshot(report)
		return nil
	}
	var requests <-chan struct{}
	if refresh != nil {
		requests = refresh.ready
	}
	requested := false
	for {
		var report quotaSnapshot
		var err error
		if requested {
			report, err = project()
			report.RefreshProjection = markProjection
		} else {
			report, err = tick(publish)
		}
		var revocationError quotaHistoryRevocationError
		if errors.As(err, &revocationError) {
			return finishWatch(opts, revocationError.Unwrap())
		}
		if ctx.Err() != nil {
			return constants.ExitOK
		}
		if err != nil {
			return finishWatch(opts, err)
		}
		if err := publish(report); err != nil {
			return constants.ExitError
		}
		select {
		case <-ctx.Done():
			return constants.ExitOK
		case _, open := <-requests:
			if !open {
				if refresh.err != nil {
					return finishWatch(opts, refresh.err)
				}
				return constants.ExitOK
			}
			requested = true
		case _, open := <-ticks:
			if !open {
				return constants.ExitOK
			}
			requested = false
		}
	}
}

func runQuotaHistory(app *App, opts commonOpts, clear bool) int {
	if clear {
		if !opts.DryRun {
			l, err := app.acquireNamedLock("quota-history", quotaBusy)
			if err != nil {
				return finish(opts, err)
			}
			defer l.Release()
		}
		if info, err := os.Lstat(filepath.Dir(app.quotaHistoryFile())); err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			return finish(opts, l10n.Errorf("cannot clear quota history"))
		}
		if !opts.DryRun {
			if err := os.Remove(app.quotaHistoryFile()); err != nil && !os.IsNotExist(err) {
				return finish(opts, l10n.Errorf("cannot clear quota history"))
			}
		}
		if opts.Format == formatJSON {
			return encodeJSON(struct {
				SchemaVersion int  `json:"schema_version"`
				OK            bool `json:"ok"`
				DryRun        bool `json:"dry_run,omitempty"`
			}{constants.SchemaVersion, true, opts.DryRun})
		}
		if opts.DryRun {
			reportf("Would clear quota history")
		} else {
			reportf("quota history cleared")
		}
		return constants.ExitOK
	}
	h, err := readQuotaHistory(app.quotaHistoryFile(), app.Now().UTC())
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(h)
	}
	reportf("quota history: %d samples", len(h.Samples))
	unmarked := 0
	for _, sample := range h.Samples {
		if !sample.canSeed() && !sample.canSeedCodexAppServer() {
			unmarked++
		}
	}
	if unmarked > 0 {
		reportf("samples excluded from restart forecasts: %d", unmarked)
	}
	return constants.ExitOK
}

// quotaUnavailableReasonText is the human watch's short phrase for a reason.
// The caller shows saved_access_token_expired only while a window is missing
// or stale, and the snapshot heading already explains an unreadable usage cache.
func quotaUnavailableReasonText(reason string) string {
	switch reason {
	case constants.QuotaSavedCredentialUnreadable:
		return l10n.Sprintf("could not read saved quota credential")
	case constants.QuotaClaudeCredentialFallback:
		return l10n.Render(claude.ErrStoreQuotaCredentialFallback)
	case constants.QuotaClaudeRevisionChanged:
		return l10n.Sprintf("Claude login changed during the quota read")
	case constants.QuotaClaudeWorkerWaitEnded:
		return l10n.Sprintf("stopped waiting for the quota read; it may finish separately")
	case constants.QuotaSavedCredentialMissing:
		return l10n.Sprintf("no saved quota credential")
	case constants.QuotaSavedCredentialUnusable:
		return l10n.Sprintf("saved quota credential formed no request")
	case constants.QuotaCaptureUnverified:
		return l10n.Sprintf("could not confirm the saved login")
	case constants.QuotaSourceUnsupported:
		return l10n.Sprintf("no quota source for this tool")
	case constants.QuotaNoWindows:
		return l10n.Sprintf("provider returned no quota windows")
	case constants.QuotaClaudeStoreDisabled:
		return l10n.Sprintf("managed Claude login source is off")
	case constants.QuotaClaudeStoreLoginUnavailable:
		return l10n.Sprintf("no verified managed Claude login")
	case constants.QuotaClaudeStoreReadBusy:
		return l10n.Sprintf("an earlier quota read is still running")
	case constants.QuotaClaudeStoreLoginBusy:
		return l10n.Sprintf("re-login or restore in progress")
	case constants.QuotaClaudeStoreOwnerMismatch:
		return l10n.Sprintf("managed Claude login belongs to another account")
	case constants.QuotaClaudeStoreKeychainUnverified:
		return l10n.Sprintf("could not verify the login Keychain item")
	case constants.QuotaClaudeStoreClientUnavailable:
		return l10n.Sprintf("Claude Code unavailable or unsupported")
	case constants.QuotaClaudeStoreClientTimeout:
		return l10n.Sprintf("Claude Code did not answer in time")
	case constants.QuotaClaudeStoreDeferred:
		return l10n.Sprintf("deferred to the next tick")
	case constants.QuotaClaudeStoreNotStarted:
		return l10n.Sprintf("managed Claude quota read could not start")
	}
	return ""
}

func printQuotaSnapshot(report quotaSnapshot) {
	fmt.Println(report.ObservedAt.Format(time.RFC3339))
	if report.cacheUnreadable && report.Phase != constants.QuotaPhaseBaseline {
		fmt.Printf("  %s\n", l10n.Sprintf("scheduled quota requests paused because the usage cache could not be read"))
	}
	printSharedClaudeUsage(report.SharedClaudeUsage, report.ObservedAt)
	for _, row := range report.Accounts {
		state := quotaStateText(row.State)
		rejected := row.RequestAuthentication == constants.QuotaRequestAuthRejected
		requestFailed := row.State == constants.QuotaRequestFailed || rejected
		var retainedReading string
		if (row.State == constants.QuotaUnavailable || requestFailed) && row.Usage != nil && len(row.Usage.Windows) > 0 {
			switch row.Usage.Source {
			case constants.UsageSourceLocal:
				retainedReading = l10n.Sprintf("local usage reading")
			case constants.UsageSourceCache:
				retainedReading = quotaStateText(constants.QuotaCacheReplay)
			}
		}
		if row.State == constants.QuotaUnavailable && retainedReading != "" {
			state = retainedReading
		}
		// A file-trial diagnosis below already implies the expired saved capture.
		if row.UnavailableReason == constants.QuotaSavedAccessExpired && row.liveFileFailure == "" && quotaClaudeReadingIncomplete(row.Usage, report.ObservedAt) {
			state += "; " + l10n.Sprintf("saved access token expired")
		}
		if phrase := quotaUnavailableReasonText(row.UnavailableReason); phrase != "" {
			state += "; " + phrase
		}
		switch row.liveFileFailure {
		case quotaLiveFileNotSelected:
			state += "; " + l10n.Sprintf("account outside Codex isolated selection")
		case quotaLiveFileUnverified:
			state += "; " + l10n.Sprintf("Codex file login could not be verified")
		}
		if !row.liveFileSampledAt.IsZero() {
			state += "; " + l10n.Sprintf("fetched with current Codex login")
		}
		if rejected {
			rejection := l10n.Sprintf("authentication rejected during fetch (401)")
			if row.State == constants.QuotaRequestFailed {
				state = rejection
			} else {
				state += "; " + rejection
			}
		}
		if requestFailed && row.State != constants.QuotaUnavailable && retainedReading != "" {
			state += "; " + retainedReading
		}
		var auth string
		if row.Credential == constants.CredentialStale {
			auth = l10n.Sprintf("stale")
		} else {
			auth = credentialCell(row.Credential, row.ReloginBy, report.ObservedAt)
		}
		if auth != "-" {
			state += "; " + l10n.Sprintf("snapshot auth: %s", auth)
		}
		fmt.Printf("  %s/%s: %s\n", row.Tool, row.Account, state)
		forecasts := row.Forecasts
		shown, conflicts, previous := displayQuotaEvidence(row.Usage, row.QuotaPreviousPeriods, report.ObservedAt)
		if superseded := supersededWindowIDs(previous); len(superseded) != 0 {
			forecasts = slices.DeleteFunc(slices.Clone(forecasts), func(f usagelimit.Forecast) bool { return superseded[f.ID] })
		}
		var parts []usagelimit.Part
		var texts []string
		if shown != nil {
			parts, texts, forecasts = quotaUsageParts(shown.Windows, forecasts, report.ObservedAt)
			parts = append(parts, conflictParts(conflicts, report.ObservedAt, false)...)
			parts = append(parts, shown.statuslineParts(report.ObservedAt)...)
		}
		parts = append(parts, previousQuotaParts(previous, report.ObservedAt)...)
		// Current, conflicted, fallback and previous parts each name one window,
		// so the line keeps window order whichever source supplies a window.
		type usageText struct {
			part usagelimit.Part
			text string
		}
		lines := make([]usageText, len(parts))
		for i, part := range parts {
			text := part.Text()
			if i < len(texts) {
				text = texts[i]
			}
			lines[i] = usageText{part, text}
		}
		slices.SortStableFunc(lines, func(a, b usageText) int { return usagelimit.CompareParts(a.part, b.part) })
		ordered := make([]string, len(lines))
		for i, line := range lines {
			ordered[i] = line.text
		}
		usage := strings.Join(ordered, usagelimit.Separator)
		if usage != "" {
			if row.Usage != nil && row.Usage.managedCodexReplay {
				usage += usagelimit.Separator + l10n.Sprintf("Codex App Server receipt at %s", subscriptionResetAt(row.Usage.observedAt))
			}
			fmt.Printf("    %s\n", usage)
		}
		for _, f := range forecasts {
			text := quotaForecastText(f, report.ObservedAt)
			if f.State == constants.ForecastReached && f.ResetsAt.After(report.ObservedAt) {
				text = l10n.Sprintf("at the limit. Resets in %s (%s)", usagelimit.CompactDuration(f.ResetsAt.Sub(report.ObservedAt)), subscriptionResetAt(f.ResetsAt))
			}
			fmt.Printf("    %s: %s\n", quotaForecastLabel(f), text)
		}
	}
}

func quotaClaudeReadingIncomplete(usage *usageJSON, now time.Time) bool {
	if usage == nil {
		return true
	}
	at := usage.readingAt()
	return at.IsZero() || at.After(now) || usageOld(at, now) || !quotaHasClaudeWindows(usagelimit.Fresh(usage.Windows, now))
}

func printSharedClaudeUsage(reading *usageJSON, now time.Time) {
	if reading != nil {
		usage, _ := quotaUsageText(reading.Windows, nil, now)
		fmt.Printf("  %s\n    %s\n", l10n.Sprintf("Claude shared record (account unverified)"), usage)
	}
}

func quotaUsageText(windows []usagelimit.Window, forecasts []usagelimit.Forecast, now time.Time) (string, []usagelimit.Forecast) {
	_, texts, remaining := quotaUsageParts(windows, forecasts, now)
	return strings.Join(texts, usagelimit.Separator), remaining
}

// quotaUsageParts returns the display parts of windows, each part's text with
// its matched forecast, and the forecasts no part matched.
func quotaUsageParts(windows []usagelimit.Window, forecasts []usagelimit.Forecast, now time.Time) ([]usagelimit.Part, []string, []usagelimit.Forecast) {
	parts := usagelimit.Parts(windows, now)
	texts := make([]string, len(parts))
	remaining := slices.Clone(forecasts)
	for i, part := range parts {
		texts[i] = part.Text()
		if part.Level == usagelimit.LevelFull && part.Reset != "" {
			texts[i] = fmt.Sprintf("%s %s (%s, %s)", part.Label, part.Percent, part.Reset, subscriptionResetAt(part.ResetsAt))
		}
		index := slices.IndexFunc(remaining, func(f usagelimit.Forecast) bool {
			if part.ID != f.ID || part.Minutes != f.Minutes || !part.ResetsAt.Equal(f.ResetsAt) {
				return false
			}
			switch f.State {
			case constants.ForecastNumeric:
				return part.Level != usagelimit.LevelFull && part.Reset != "" && f.SecondsToLimit != nil && *f.SecondsToLimit > 0
			case constants.ForecastReached:
				return part.Level == usagelimit.LevelFull && part.Reset != ""
			case "":
				return false
			default:
				return true
			}
		})
		if index < 0 {
			continue
		}
		f := remaining[index]
		if f.State != constants.ForecastReached {
			texts[i] += " [" + quotaForecastText(f, now) + "]"
		}
		remaining = slices.Delete(remaining, index, index+1)
	}
	return parts, texts, remaining
}

func quotaForecastText(f usagelimit.Forecast, now time.Time) string {
	if f.State != constants.ForecastNumeric || f.SecondsToLimit == nil {
		return quotaStateText(f.State)
	}
	if remaining := f.RemainingAt(now); remaining > 0 {
		return l10n.Sprintf("at this pace, about %s until the limit", usagelimit.CompactDuration(remaining))
	}
	return l10n.Sprintf("forecast expired. Awaiting next reading")
}

func quotaForecastLabel(f usagelimit.Forecast) string {
	return usagelimit.Window{ID: f.ID, Minutes: f.Minutes}.Label()
}

func quotaStateText(state string) string {
	switch state {
	case constants.QuotaPending:
		return l10n.Sprintf("waiting for provider response")
	case constants.QuotaSampled:
		return l10n.Sprintf("response received")
	case constants.QuotaCooldown:
		return l10n.Sprintf("waiting for next request")
	case constants.QuotaCacheReplay:
		return l10n.Sprintf("saved reading; no new observation")
	case constants.QuotaCredentialChanged:
		return l10n.Sprintf("credentials changed")
	case constants.QuotaRequestFailed:
		return l10n.Sprintf("request failed")
	case constants.ForecastNumeric:
		return l10n.Sprintf("conditional pace estimate")
	case constants.ForecastReached:
		return l10n.Sprintf("at the limit")
	case constants.ForecastInsufficientHistory:
		return l10n.Sprintf("not enough observations")
	case constants.ForecastFlat:
		return l10n.Sprintf("usage is flat")
	case constants.ForecastStale:
		return l10n.Sprintf("stale observation")
	case constants.ForecastMissingReset:
		return l10n.Sprintf("reset time unknown")
	case constants.ForecastResetContinuityUnknown:
		return l10n.Sprintf("reset continuity unknown")
	case constants.ForecastResetFirst:
		return l10n.Sprintf("at this pace, reset comes first")
	case constants.ForecastUnstable:
		return l10n.Sprintf("no steady usage pace in recent readings")
	case constants.ForecastClockReversed:
		return l10n.Sprintf("clock moved backwards")
	default:
		return l10n.Sprintf("quota unavailable")
	}
}
