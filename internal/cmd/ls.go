package cmd

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// lsReport is the JSON contract of `kae ls`: the one view of captured accounts
// and defined profiles, today split across `kae accounts` and `kae status`.
// It reuses the existing accountItem / profileStatus row shapes (docs/CLI.md);
// read-only, no new state.
type lsReport struct {
	SchemaVersion     int                            `json:"schema_version"`
	Accounts          reportschema.List[accountItem] `json:"accounts"`
	SharedClaudeUsage *usageJSON                     `json:"shared_claude_usage,omitempty"`
	ordinaryClaudeLoginEstimate
	Profiles        reportschema.List[profileStatus]        `json:"profiles"`
	GlobalIsolated  reportschema.List[globalIsolatedStatus] `json:"global_isolated"`
	GlobalSelection reportschema.List[globalSelection]      `json:"global_selection"`
	// ClaudePlaintextFallback is set by `kae ls account --json` alone
	// (claudeKeychainOnlyFallbacks).
	ClaudePlaintextFallback *reportschema.List[string] `json:"claude_plaintext_fallback,omitempty"`
	// ClaudeLoginMismatch is set when the real home's Claude signs in as
	// another account than kae's current one (claudeCurrentLoginMismatch).
	ClaudeLoginMismatch *claudeLoginMismatch `json:"claude_login_mismatch,omitempty"`
}

func finishClaudeLoginObservations(items []accountItem, now time.Time, timing bool) {
	for i := range items {
		account := &items[i]
		account.SharedLoginObservation = account.SharedLoginObservation.forReport(now, timing)
	}
}

func finishAccountQuota(items []accountItem, now time.Time) {
	for i := range items {
		item := &items[i]
		item.Usage = item.Usage.withoutFutureQuotaEvidence(now).withCurrentStatuslineFallback(now).withFreshness(now)
		if item.capturedAt.After(now) {
			item.QuotaPreviousPeriods = nil
			continue
		}
		periods := item.QuotaPreviousPeriods
		futureEvidence := slices.ContainsFunc(periods, func(period quotaPreviousPeriod) bool {
			return period.ObservedAt.After(now)
		})
		item.QuotaPreviousPeriods = slices.DeleteFunc(periods, func(period quotaPreviousPeriod) bool {
			return !period.usableAt(now)
		})
		if futureEvidence && len(item.QuotaPreviousPeriods) == 0 {
			item.QuotaPreviousPeriods = nil
		}
	}
}

// boundDir is one directory `kae pin` has bound, as `kae ls --pins` reports it.
// Every field but Directory comes from that directory's mise fragment, which is
// the binding itself; the store under isolation/<pin-id> only says a binding once
// existed there.
type boundDir struct {
	Directory string            `json:"directory"`
	Profile   string            `json:"profile"`        // empty for an ad-hoc account set
	Mode      constants.PinMode `json:"mode,omitempty"` // shared | isolated | tree; absent when unrecognized
	// Accounts is every tool the directory binds, in either mode (fragmentInfo).
	Accounts reportschema.Map[string, string] `json:"accounts"`
	// Stores maps each bound tool to the config store this directory's binding
	// names for it, so a reader can reach it without deriving a pin-id from the
	// path. JSON only (docs/CLI.md § `kae ls --pins --json`) — the human table
	// keeps its columns, and a machine-specific path is not one a reader of it
	// asked for.
	Stores  map[string]string `json:"stores,omitempty"`
	Current bool              `json:"current"` // this is the current directory
	// Governing marks the binding that applies at the current directory: the
	// nearest ancestor bound directory, which Current (an exact match) misses from
	// a subdirectory.
	Governing bool `json:"governing"`
}

// pinsReport is the JSON contract of `kae ls --pins`: every directory bound
// right now, from anywhere. `kae status` answers for the current directory only,
// which is the wrong question with one worktree per agent.
type pinsReport struct {
	SchemaVersion    int                         `json:"schema_version"`
	BoundDirectories reportschema.List[boundDir] `json:"bound_directories"`
}

// cmdLs lists places and accounts (docs/CLI.md § kae ls Semantics): bare, every
// group; with a target, one group; with --current or --at, one place's path.
// Read-only.
func cmdLs(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args, "--at")
	var f lsFlags
	var extraFlags *flag.FlagSet
	opts, ok := parseCommon("ls", flags, false, func(fs *flag.FlagSet) {
		registerLsFlags(fs, &f)
		extraFlags = fs
	})
	if !ok {
		return constants.ExitUsage
	}
	extraFlags.Visit(func(flag *flag.Flag) {
		if flag.Name == "cached-only" {
			f.cachedOnlySet = true
		}
	})
	opts.Full = f.full
	req, code := parseLsRequest(f, positionals)
	if code != constants.ExitOK {
		return code
	}
	app := newApp(opts.ConfigPath)
	if f.cachedOnly && opts.Format == formatJSON {
		app.loadQuotaHandoff()
	}
	return runLsRequest(ctx, app, opts, req)
}

func runLsPins(app *App, opts commonOpts) int {
	report, err := buildLsPins(app, governingDir(app.governingBindingNow()))
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printPinsReport(app, report, colorEnabled(opts.NoColor))
	return constants.ExitOK
}

// buildLsPins reports what is bound *now*, which is a different question from
// what the breadcrumb index answers. That walk deliberately returns stores nothing points
// at any more — `kae unpin` keeps one so a re-pin restores its sessions, and a
// single-tool re-bind leaves the previously bound tools' stores behind — so a
// directory is listed only when it still has a fragment to read (AGENTS.md; the
// leftovers are pinChecks' business). A directory whose recorded path is gone is
// skipped for the same reason, and `kae doctor` reports that it may have been deleted
// or moved while leaving its store untouched.
//
// It reads no config, and so deliberately skips requireConfig: the bindings live
// in the data dir and the fragments live in the directories, so a malformed
// config.toml is not a reason to refuse the one command that says which accounts
// the directories are currently running.
//
// governing is the directory whose binding applies at the current directory (the
// nearest ancestor bound directory, "" for none); its row is marked governing.
func buildLsPins(app *App, governing string) (*pinsReport, error) {
	index := app.boundDirectoryIndex()
	if index.err != nil {
		return nil, index.err
	}
	// A failure to learn the cwd only costs the "current" marker, so it must not
	// fail the listing — which is most useful from outside every bound directory.
	cwd, _ := cwdAbs()
	dirs := []boundDir{}
	for _, pin := range index.directories {
		info, exists, ferr := pin.readFragment()
		// An unreadable fragment is not an unbound directory, and the two must not
		// collapse into the same silent skip — pinChecks splits them for the same
		// reason. A live, genuinely bound directory vanishing from the one command
		// that says which account it runs is worse than a noisy row, so say why on
		// stderr and keep going (a warning never changes the exit code).
		if ferr != nil {
			warnf("%s is bound but its fragment could not be read (%v), so it is not listed",
				pin.Dir, ferr)
			continue
		}
		if !exists {
			continue
		}
		dirs = append(dirs, boundDir{
			Directory: pin.Dir,
			Profile:   info.Profile,
			Mode:      reportedPinMode(info.Mode),
			Accounts:  info.Accounts,
			Stores:    app.bindingConfigStores(pin.PinID, info),
			Current:   cwd != "" && pin.Dir == cwd,
			Governing: governing != "" && samePath(pin.Dir, governing),
		})
	}
	// The breadcrumb index is ordered by pin-id (a path hash), which is meaningless to a
	// reader; sibling worktrees sort next to each other by path.
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Directory < dirs[j].Directory })
	return &pinsReport{SchemaVersion: constants.SchemaVersion, BoundDirectories: dirs}, nil
}

// bindingConfigStores resolves the config store one binding names for each tool
// it binds, for the listing's JSON. The store is named after a hash of the
// directory's absolute path, so a reader that has not reimplemented that hash
// cannot get there from a row; the paths are already kae's to publish
// (`kae status --json` carries the globally isolated homes the same way).
//
// It stays the fragment's reading, like every other field of the row: a path
// here is what the binding points at, not a directory this walk observed —
// nothing in buildLsPins stats a store. `boundDirStores` is the walk for a
// caller that needs the store to be there, and it requires exactly that.
//
// Over the fragment's own account map rather than constants.Tools, so a tool an
// older kae bound and this one has retired keeps the store its row already
// names. A mode kae does not recognize leaves the tool out instead of naming a
// guessed path, which is boundStoreDir's contract.
func (app *App) bindingConfigStores(pinID string, info fragmentInfo) map[string]string {
	stores := make(map[string]string, len(info.Accounts))
	for tool := range info.Accounts {
		if dir, bound := app.boundStoreDir(pinID, tool, info); bound {
			stores[tool] = dir
		}
	}
	return stores
}

func printPinsReport(app *App, report *pinsReport, color bool) {
	if len(report.BoundDirectories) == 0 {
		reportf("Bound directories: (none); run: kae pin <profile>")
		return
	}
	reportf("Bound directories:")
	rows := [][]string{}
	for i, dir := range report.BoundDirectories {
		current := activeMark(dir.Current, color)
		profile := dir.Profile
		if profile == "" {
			profile = "(ad-hoc)"
		}
		rows = append(rows, []string{
			strconv.Itoa(i + 1), app.displayPath(dir.Directory), current, profile, orDash(string(dir.Mode)),
			toolAccountList(dir.Accounts),
		})
	}
	printTable([]string{"#", l10n.Sprintf("Directory"), l10n.Sprintf("Current"), l10n.Sprintf("Profile"), l10n.Sprintf("Mode"), l10n.Sprintf("Accounts")}, rows, color)
}

// buildLsWith is buildLs over a state.json read the caller shares with the
// place groups.
func buildLsWith(ctx context.Context, app *App, loaded loadedState) (*lsReport, error) {
	return buildLsWithUsage(ctx, app, loaded, false, true)
}

func buildLsWithUsage(ctx context.Context, app *App, loaded loadedState, cachedOnly, reportDeadline bool) (*lsReport, error) {
	items, st, shared, err := buildAccountItemsWithUsage(ctx, app, "", loaded, cachedOnly, reportDeadline)
	if err != nil {
		return nil, err
	}
	return &lsReport{
		SchemaVersion:     constants.SchemaVersion,
		Accounts:          items,
		SharedClaudeUsage: shared.withFreshness(app.Now()),
		Profiles:          app.profileStatuses(app.activeProfileName(st)),
	}, nil
}

// buildAccountItems is the account rows of the account group, or of one tool's
// group when tool is set. It needs config, which is what makes a config error
// reach these rows and not the places beside them.
func buildAccountItems(ctx context.Context, app *App, tool string) ([]accountItem, *state.State, error) {
	return buildAccountItemsWith(ctx, app, tool, app.readState())
}

// loadedState is one read of state.json, shared by the groups of one `kae ls`
// so the file is read once; err is the read's error, surfaced by each consumer
// that needs the state.
type loadedState struct {
	st  *state.State
	err error
}

func (app *App) readState() loadedState {
	st, err := app.loadState()
	return loadedState{st: st, err: err}
}

// buildAccountItemsWith is buildAccountItems over a shared state read. The
// config error still comes first, as it did when this read state itself.
func buildAccountItemsWith(ctx context.Context, app *App, tool string, loaded loadedState) ([]accountItem, *state.State, error) {
	items, st, _, err := buildAccountItemsWithUsage(ctx, app, tool, loaded, false, false)
	return items, st, err
}

func buildAccountItemsWithUsage(ctx context.Context, app *App, tool string, loaded loadedState, cachedOnly, reportDeadline bool) ([]accountItem, *state.State, *usageJSON, error) {
	if err := app.requireConfig(); err != nil {
		return nil, nil, nil, err
	}
	st, err := loaded.st, loaded.err
	if err != nil {
		return nil, nil, nil, err
	}
	var captured []account.Account
	if tool == "" {
		captured, err = account.List(app.Paths.AccountsDir())
	} else {
		captured, err = account.ListForTool(app.Paths.AccountsDir(), tool)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	var states map[toolAccount]credentialState
	var usages map[toolAccount]usageView
	var shared *usageJSON
	var previousCache usageCache
	claudeMode := configuredClaudeUsageMode(tool)
	if cachedOnly {
		ctx = secret.EnsureReadCache(ctx)
		states = app.capturedCredentialStates(ctx, captured)
		cache, _ := app.loadDisplayUsageCache(ctx)
		var owners *sharedUsageOwners
		if len(app.quotaHandoff) > 0 {
			owners = &sharedUsageOwners{matchRecords: true}
		}
		usages, shared = app.projectQuotaLocalUsage(ctx, captured, st, app.Now(), &cache, owners, nil, claudeMode)
		previousCache = cache
	} else {
		ctx = secret.EnsureReadCache(ctx)
		usages, shared, previousCache = app.accountUsagesProjected(ctx, captured, st, claudeMode)
		states = app.capturedCredentialStates(ctx, captured)
	}
	items := accountItems(st, captured, states, usages)
	now := app.Now()
	observationCtx, cancelObservation := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancelObservation()
	for i := range items {
		items[i].Usage = items[i].Usage.withoutFutureClaudeReplay(now).withCurrentStatuslineFallback(now)
		items[i].SharedConfigLoginAt = app.claudeSharedLoginAt(ctx, captured[i], now)
		if reportDeadline {
			items[i].SharedLoginObservation = app.readClaudeLoginObservation(observationCtx, captured[i], now)
		}
	}
	includeHistory := app.Env.Getenv(constants.QuotaOverviewHistoryEnv) == "1"
	app.projectAccountQuotaHistory(ctx, items, captured, usages, previousCache, now, accountQuotaHistoryOptions{generation: includeHistory, trend: includeHistory && cachedOnly, listingPace: true})
	return items, st, shared, nil
}

var observeLsOrdinaryClaudeDeadline = (*App).observeLsOrdinaryClaudeDeadline

func (app *App) lsOrdinaryClaudeDeadline(ctx context.Context, opts commonOpts, items []accountItem) ordinaryClaudeLoginEstimate {
	mode := app.Env.Getenv(constants.ClaudeOrdinaryStoreDeadlineEnv)
	if opts.Format == formatJSON && mode != "1" && mode != constants.ClaudeOrdinaryStoreDeadlineWithAccount ||
		!slices.ContainsFunc(items, func(row accountItem) bool { return row.Tool == constants.ToolClaude && row.Active }) {
		return ordinaryClaudeLoginEstimate{}
	}
	estimate := observeLsOrdinaryClaudeDeadline(app, ctx)
	if !slices.ContainsFunc(items, estimate.matches) {
		return estimate.withoutAccount()
	}
	return estimate.forOutput(opts, mode)
}

func (app *App) observeLsOrdinaryClaudeDeadline(ctx context.Context) ordinaryClaudeLoginEstimate {
	if !app.automaticReloginEnvironment(constants.ToolClaude) ||
		!app.claudeOrdinaryObservationConsented() {
		return ordinaryClaudeLoginEstimate{}
	}
	ctx, cancel := context.WithTimeout(ctx, automaticAgentTimeout)
	defer cancel()
	agent := newAutomaticClaudeAgent(app.Env.Home)
	status := app.claudeAutomaticStatus(ctx, agent, app.Config.ClaudeAutomaticLoginMaintenance, scheduledClaudeAutomaticPass)
	if status.Status != constants.ReloginAutomaticActive {
		return ordinaryClaudeLoginEstimate{}
	}
	return app.ordinaryClaudeStoreDeadline(ctx, status.binding, status.toolPath)
}

func printLsReport(ctx context.Context, app *App, report *lsReport, opts commonOpts) {
	printAccountItems(ctx, app, report.Accounts, "kae add <tool>", report.ordinaryClaudeLoginEstimate, opts)
	printSharedClaudeUsage(report.SharedClaudeUsage, app.Now())
	fmt.Println()
	printProfileList(report.Profiles)
}

// printProfileList is the Profiles block of the ls and status reports.
func printProfileList(profiles []profileStatus) {
	if len(profiles) == 0 {
		reportf("Profiles: (none defined); run: kae edit")
		return
	}
	reportf("Profiles:")
	for _, profile := range profiles {
		marker := ""
		if profile.Active {
			marker = "  " + l10n.Sprintf("(active)")
		}
		fmt.Printf("  %-14s %s%s\n", profile.Name, toolAccountList(profile.Accounts), marker)
	}
}

// printAccountItems is the Accounts table, shared by the account group and a tool
// group; addHint is the command the empty case suggests.
func printAccountItems(ctx context.Context, app *App, items []accountItem, addHint string, ordinary ordinaryClaudeLoginEstimate, opts commonOpts) {
	if len(items) == 0 {
		reportf("Accounts: (none); run: %s", addHint)
		return
	}
	reportf("Accounts:")
	if opts.Full || !slices.ContainsFunc(items, ordinary.matches) {
		printOrdinaryClaudeStoreDeadline(ordinary.OrdinaryStoreDeadline)
	}
	now := app.Now()
	color := colorEnabled(opts.NoColor)
	cols := []column{colTool, colAccount, colIdentity, colGlobalSelection, colDriver}
	if opts.Full {
		cols = append(cols, colSavedCredential)
	} else {
		cols = append(cols, colLoginEstimate)
	}
	showManagedDeadline := opts.Full && slices.ContainsFunc(items, func(item accountItem) bool { return item.SharedLoginObservation != nil })
	if showManagedDeadline {
		cols = append(cols, colManagedLoginEstimate)
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		saved := credentialCell(item.Credential, item.ReloginBy, now)
		managed := managedLoginEstimateCell(item.SharedLoginObservation, now)
		login := saved
		if !opts.Full {
			switch {
			case ordinary.matches(item):
				login = l10n.Sprintf("%s (ordinary launch)", loginEstimateDate(ordinary.OrdinaryStoreDeadline, now))
			case managed != "":
				login = l10n.Sprintf("%s (managed launch)", managed)
			case item.Tool == constants.ToolClaude:
				login = l10n.Sprintf("Login deadline unverified")
			case item.Credential == constants.CredentialOK || item.Credential == constants.CredentialExpiring:
				login = l10n.Sprintf("Saved copy: %s", saved)
			}
		}
		row := []string{string(item.Tool), item.Account, item.Identity, activeMark(item.Active, color), item.Driver, login}
		if showManagedDeadline {
			row = append(row, managed)
		}
		rows = append(rows, row)
	}
	printAccountTable(cols, rows, opts.Full, color)
	for _, item := range items {
		if item.Tool != constants.ToolClaude || item.SharedLoginObservation == nil {
			continue
		}
		switch item.SharedLoginObservation.State {
		case constants.ClaudeLoginRejected:
			reportMessage(claudeLoginRejectedMessage(item.Account))
		case constants.ClaudeLoginUnverified:
			// The cell shows the managed estimate unless the ordinary one
			// replaced it.
			if opts.Full || !ordinary.matches(item) {
				if note, ok := managedLoginUnverifiedNote(item.Account, item.SharedLoginObservation.Reason); ok {
					reportMessage(note)
				}
			}
		}
	}
	printClaudeManagedLoginNote(app.claudeAccountsWithoutManagedLogin(ctx, claudeAccountsOf(items)))
	// The estimate uses the local identity record. A named account hint
	// requires matching the grant.
	if slices.ContainsFunc(items, ordinary.matches) && !ordinary.OrdinaryStoreDeadline.After(now.Add(reloginLeadTime)) {
		reportf("Ordinary Claude sign-in due. In the same shell, run claude auth login")
	}
	if slices.ContainsFunc(items, func(item accountItem) bool { return item.Tool == constants.ToolClaude }) {
		app.claudeLoginMismatchReport().warn()
	}
	printClaudeCandidateChoices(items)
	printSubscriptionUsage(items, now, color, opts.Full)
}

// claudeAccountsOf names the Claude accounts among items, in order.
func claudeAccountsOf(items []accountItem) []string {
	var names []string
	for _, item := range items {
		if item.Tool == constants.ToolClaude {
			names = append(names, item.Account)
		}
	}
	return names
}

func (estimate ordinaryClaudeLoginEstimate) matches(row accountItem) bool {
	return row.Tool == constants.ToolClaude && row.Active && estimate.OrdinaryStoreAccount != "" &&
		row.Account == estimate.OrdinaryStoreAccount && !estimate.OrdinaryStoreDeadline.IsZero() &&
		!estimate.OrdinaryStoreGeneration.IsZero() && row.capturedAt.Equal(estimate.OrdinaryStoreGeneration)
}

func loginEstimateDate(deadline, now time.Time) string {
	if !deadline.After(now) {
		return l10n.Sprintf("Past estimate")
	}
	return deadline.Local().Format(localLoginDeadlineLayout)
}

// managedLoginUnverifiedNote says why the managed login deadline of
// claude/account could not be verified and what clears it (docs/CLI.md
// § Claude shared-config relogin). ok is false for no or an unknown reason.
func managedLoginUnverifiedNote(account string, reason constants.ClaudeLoginReason) (note message, ok bool) {
	nextCheck := msgf("The next check records it: kae run claude %s, or the next pass of automatic login maintenance when it is on", account)
	switch reason {
	case constants.ClaudeLoginReasonBindingUnverified:
		return msgf("claude/%s: the saved deadline check does not match the current managed login, which changed after it (for example a sign-in or a token refresh). %s", account, nextCheck), true
	case constants.ClaudeLoginReasonObservationUnusable:
		return msgf("claude/%s: the saved deadline check could not be used. %s", account, nextCheck), true
	case constants.ClaudeLoginReasonMetadataUnavailable:
		return msgf("claude/%s: the Keychain metadata of the managed login could not be read to check its saved deadline. Run kae ls again", account), true
	case constants.ClaudeLoginReasonSelectionUnverified:
		return msgf("claude/%s: the selected managed login or its settings could not be verified, so no deadline is shown", account), true
	case constants.ClaudeLoginReasonClockReversed:
		return msgf("claude/%s: the system clock moved backward during the check. Run kae ls again once the clock is correct", account), true
	}
	return message{}, false
}

func managedLoginEstimateCell(observation *claudeLoginObservation, now time.Time) string {
	if observation == nil {
		return ""
	}
	switch observation.State {
	case constants.ClaudeLoginDated:
		return loginEstimateDate(observation.LatestExpiresAt, now)
	case constants.ClaudeLoginDateNotReported:
		return l10n.Sprintf("No date reported")
	case constants.ClaudeLoginNotObserved:
		return l10n.Sprintf("No check recorded")
	case constants.ClaudeLoginUnverified:
		return l10n.Sprintf("Could not verify")
	case constants.ClaudeLoginRejected:
		return l10n.Sprintf("No longer valid")
	default:
		return ""
	}
}
