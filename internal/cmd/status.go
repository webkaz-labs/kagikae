package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type toolStatus struct {
	Tool    string  `json:"tool"`
	Enabled bool    `json:"enabled"`
	Account *string `json:"account"`
	// Identity is the active account's recorded login identity, additive and
	// omitempty so the JSON contract stays schema_version 1; blank for a
	// pre-identity snapshot or a tool/account with no readable identity.
	Identity    string                     `json:"identity,omitempty"`
	Driver      string                     `json:"driver"`
	AuthPresent bool                       `json:"auth_present"`
	Accounts    reportschema.List[string]  `json:"accounts"`
	Warnings    reportschema.List[message] `json:"warnings"`
	// Credential / ReloginBy describe the *active* account's snapshot freshness,
	// the same pair accountItem carries and with the same "absent is not fine"
	// rule. Additive and omitempty; both absent when no account is active.
	Credential constants.CredentialState `json:"credential,omitempty"`
	ReloginBy  string                    `json:"relogin_by,omitempty"`
	// LiveCredential / LiveReloginBy describe the live store (liveStoreCredentialState).
	// A conflicting Claude identity record excludes the live reading. Additive and
	// omitempty; absent when kae could not judge the live copy, and for a row that
	// is not about the real home (a bound directory, global isolated mode), where
	// the store may hold another account than the row names.
	LiveCredential constants.CredentialState `json:"live_credential,omitempty"`
	LiveReloginBy  string                    `json:"live_relogin_by,omitempty"`
	// Usage is the active account's subscription windows. Same object as
	// accountItem.Usage; absent when kae has no reading.
	Usage                *usageJSON `json:"usage,omitempty"`
	quotaPreviousPeriods []quotaPreviousPeriod
	// detectFailed is that the live login could not be read, so its absence is
	// not known.
	detectFailed bool
}

// toolAccount is a (tool, account) map key for the captured-identity lookup.
type toolAccount struct{ tool, account string }

// pinnedStatus is the directory binding a pinned .mise.toml exports.
type pinnedStatus struct {
	Profile string              `json:"profile"`
	Mode    constants.PlaceMode `json:"mode"`
}

// profileStatus is one defined profile with its mapping.
type profileStatus struct {
	Name     string                           `json:"name"`
	Label    string                           `json:"label,omitempty"`
	Accounts reportschema.Map[string, string] `json:"accounts"`
	Active   bool                             `json:"active"`
}

// globalIsolatedStatus is one tool whose global mise fragment points it at a
// private home (kae use -i / run -i share this store). Surfacing it keeps
// the shared isolated state from being invisible.
type globalIsolatedStatus struct {
	Tool    constants.ToolName `json:"tool"`
	Account string             `json:"account"`
	Home    string             `json:"home"`
}

type statusReport struct {
	SchemaVersion  int                                     `json:"schema_version"`
	OK             bool                                    `json:"ok"`
	Pinned         *pinnedStatus                           `json:"pinned"`
	ActiveProfile  *string                                 `json:"active_profile"`
	Mode           string                                  `json:"mode"`
	GlobalIsolated reportschema.List[globalIsolatedStatus] `json:"global_isolated"`
	Tools          reportschema.List[toolStatus]           `json:"tools"`
	Profiles       reportschema.List[profileStatus]        `json:"profiles"`
	// ClaudeLoginMismatch is as in kae ls account --json.
	ClaudeLoginMismatch *claudeLoginMismatch `json:"claude_login_mismatch,omitempty"`
}

func cmdStatus(ctx context.Context, args []string, offerRenewal bool, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseFullCommand("status", flags)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine("status [-f|--full] [--json]")
	}
	app := newApp(opts.ConfigPath)
	code := runStatus(ctx, app, opts)
	if offerRenewal && code == constants.ExitOK {
		app.offerAutomaticRelogin(ctx, opts)
	}
	return code
}

func runStatus(ctx context.Context, app *App, opts commonOpts) int {
	ctx = withHumanQuotaOutput(ctx, opts)
	report, err := buildStatus(ctx, app)
	if err != nil {
		return finish(opts, err)
	}
	now := app.Now()
	for i := range report.Tools {
		report.Tools[i].Usage = report.Tools[i].Usage.withoutFutureQuotaEvidence(now).withFreshness(now)
	}
	report.ClaudeLoginMismatch = app.claudeLoginMismatchReport()
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	var unused []string
	if !opts.Full {
		keep := map[string]bool{}
		for _, ts := range report.Tools {
			// ts.Account can be the account of the directory's binding.
			keep[ts.Tool] = ts.AuthPresent || ts.detectFailed || ts.Account != nil
		}
		unused = app.toolsNotInUse(keep)
	}
	printStatusReport(ctx, app, report, unused, opts)
	report.ClaudeLoginMismatch.warn()
	return constants.ExitOK
}

func buildStatus(ctx context.Context, app *App) (*statusReport, error) {
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	captured, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil, err
	}
	capturedByTool := map[string][]string{}
	metadata := make(map[toolAccount]account.Account, len(captured))
	for _, acc := range captured {
		capturedByTool[acc.Tool] = append(capturedByTool[acc.Tool], acc.Name)
		metadata[toolAccount{acc.Tool, acc.Name}] = acc
	}
	report := &statusReport{
		SchemaVersion:  constants.SchemaVersion,
		OK:             true,
		Pinned:         app.pinnedStatus(),
		Mode:           constants.ModeAuth,
		GlobalIsolated: globalIsolatedStatuses(app, st.Synced),
		Tools:          []toolStatus{},
		Profiles:       []profileStatus{},
	}
	// Inside a bound directory the real per-tool account is the one the
	// kae-owned fragment bound (it may diverge from the global state and from
	// the KAE_PROFILE label after a single-tool re-bind); the fragment is the
	// source of truth. Tools it does not bind keep their global account.
	var pinnedAccounts map[string]string
	if report.Pinned != nil {
		if info, ok, ferr := readDirFragment(); ferr == nil && ok {
			pinnedAccounts = info.Accounts
		}
	}
	// The owner comparison below reads the active snapshot that the readings read.
	ctx = secret.EnsureReadCache(ctx)
	readings := make(map[toolAccount]accountItem, len(captured))
	human, _ := ctx.Value(statuslineLineageKey{}).(bool)
	for _, item := range app.accountReadings(ctx, captured, st, human) {
		readings[toolAccount{string(item.Tool), item.Account}] = item
	}
	activeProfile := app.activeProfileName(st)
	if activeProfile != "" {
		report.ActiveProfile = &activeProfile
	}
	report.Profiles = app.profileStatuses(activeProfile)
	tools := app.enabledTools()
	// status is the most-run command; on macOS each tool's Detect is a live
	// `security` probe, so a sequential loop pays the sum. Run them concurrently
	// and assemble below in canonical (tools) order, so the output is unchanged.
	//
	// The keychain read cache spans Detect and the live freshness read below, which
	// resolves the same store (codex's `auto` probe included) and reads the item
	// Detect just read; status writes nothing, so they agree.
	liveCtx := keychain.WithReadCache(ctx)
	detections, err := detectTools(liveCtx, app.Env, tools)
	if err != nil {
		return nil, err
	}
	now := app.Now()
	for i, tool := range tools {
		ts := toolStatus{Tool: tool, Enabled: true, Warnings: []message{}, Accounts: []string{}}
		if names, ok := capturedByTool[tool]; ok {
			sort.Strings(names)
			ts.Accounts = names
		}
		if active, ok := st.Active[tool]; ok {
			activeCopy := active
			ts.Account = &activeCopy
		}
		if bound, ok := pinnedAccounts[tool]; ok {
			boundCopy := bound
			ts.Account = &boundCopy
		}
		var selected account.Account
		if ts.Account != nil {
			selected = metadata[toolAccount{tool, *ts.Account}]
			ts.Identity = selected.Identity
			reading := readings[toolAccount{tool, *ts.Account}]
			ts.Credential, ts.ReloginBy = reading.Credential, reading.ReloginBy
			ts.Usage = reading.Usage.withoutFutureClaudeReplay(now)
			ts.quotaPreviousPeriods = reading.QuotaPreviousPeriods
		}
		if det := detections[i]; det.err != nil {
			ts.Warnings = append(ts.Warnings, l10n.Of(det.err))
			// A tool kae refuses here has no login it could use.
			ts.detectFailed = !errors.Is(det.err, adapter.ErrUnsupported)
		} else {
			ts.Driver = det.info.Driver
			ts.AuthPresent = det.info.AuthPresent
			ts.Warnings = append(ts.Warnings, det.info.Warnings...)
			if ts.Account != nil && app.statusRowIsRealHome(tool, pinnedAccounts, st) {
				live, _ := liveStoreCredentialState(liveCtx, tool, app.Env, now, selected.ClaudeIdentityDigest)
				ts.LiveCredential, ts.LiveReloginBy = live.State, stampOrEmpty(live.ReloginBy)
				if app.selectedLoginOfAnotherOwner(liveCtx, *ts.Account, selected) {
					ts.Warnings = append(ts.Warnings, otherOwnerMessage(tool, selected.Name))
				}
			}
		}
		report.Tools = append(report.Tools, ts)
	}
	return report, nil
}

// statusRowIsRealHome reports whether tool's status row names the account whose
// live store this shell reads: the global active account in the real home. A row
// bound by this directory's fragment, a tool this shell points at one of kae's own
// homes, and a tool in global isolated mode are not — the store there may hold
// another account than the row names — so the live freshness is left unjudged.
func (app *App) statusRowIsRealHome(tool string, pinnedAccounts map[string]string, st *state.State) bool {
	if _, bound := pinnedAccounts[tool]; bound {
		return false
	}
	if _, isolated := st.Synced[tool]; isolated {
		return false
	}
	return !app.toolIsolated(tool)
}

// statusCredentialCell reports a confirmed stale live login even when the
// snapshot is also stale. Other live warnings follow doctor's severity rule.
// worst is the state the cell shows, for the caller's coloring.
func statusCredentialCell(ts toolStatus, now time.Time) (cell string, worst constants.CredentialState) {
	if ts.LiveCredential == constants.CredentialStale {
		return l10n.Sprintf("%s (live login)", l10n.Sprintf("re-login now")), ts.LiveCredential
	}
	if liveCredentialWorse(ts.LiveCredential, ts.Credential) {
		return l10n.Sprintf("%s (live login)", credentialCell(ts.LiveCredential, ts.LiveReloginBy, now)), ts.LiveCredential
	}
	return credentialCell(ts.Credential, ts.ReloginBy, now), ts.Credential
}

// detection is one tool's concurrent Detect result.
type detection struct {
	info adapter.Info
	err  error
}

// detectTools runs each tool's Detect concurrently and returns the results in
// the same order as tools (so callers assemble in canonical order). A per-tool
// Detect failure is captured in its detection (non-fatal, surfaced as a tool
// warning, as the sequential version did); only an unknown adapter id aborts.
// Each goroutine writes its own index, so the results slice needs no lock; the
// shared adapter.Env is read-only (its Getenv/LookPath and the runner seam are
// safe for concurrent use).
func detectTools(ctx context.Context, env adapter.Env, tools []string) ([]detection, error) {
	results := make([]detection, len(tools))
	var wg sync.WaitGroup
	for i, tool := range tools {
		ad, err := adapter.ForTool(tool)
		if err != nil {
			return nil, err
		}
		wg.Add(1)
		go func(i int, ad adapter.Adapter) {
			defer wg.Done()
			info, derr := ad.Detect(ctx, env)
			results[i] = detection{info: info, err: derr}
		}(i, ad)
	}
	wg.Wait()
	return results, nil
}

// activeProfileName resolves the active profile: the recorded name wins (set by
// a profile-wide apply), else the per-tool mapping match so older state files
// still resolve. "" when none applies. Shared by status and ls.
func (app *App) activeProfileName(st *state.State) string {
	if st.ActiveProfile != "" {
		return st.ActiveProfile
	}
	return app.Config.MatchProfile(st.Active)
}

// profileStatuses builds the profile listing rows (ascending, stable order),
// marking activeProfile. Shared by `kae status` and `kae ls`.
func (app *App) profileStatuses(activeProfile string) []profileStatus {
	profiles := []profileStatus{}
	for _, name := range app.Config.ProfileNames() {
		profile := app.Config.Profiles[name]
		accounts := profile.Accounts
		if accounts == nil {
			// A [profiles.X] section without accounts parses to a nil map;
			// keep the JSON contract at {} rather than null.
			accounts = map[string]string{}
		}
		profiles = append(profiles, profileStatus{
			Name: name, Label: profile.Label, Accounts: accounts,
			Active: name == activeProfile,
		})
	}
	return profiles
}

// accountItems builds the captured-account listing rows shared by
// `kae accounts` and `kae ls`, marking the active account per tool. states carries
// each account's snapshot freshness; an account absent from it (or a nil map, when
// the secret backend was unavailable) reports no credential state at all rather
// than a healthy-looking one.
func accountItems(st *state.State, captured []account.Account, states map[toolAccount]credentialState, usages map[toolAccount]usageView) []accountItem {
	items := []accountItem{}
	for _, acc := range captured {
		cred := states[toolAccount{acc.Tool, acc.Name}]
		items = append(items, accountItem{
			Tool:       constants.Must[constants.ToolName](acc.Tool),
			Account:    acc.Name,
			Identity:   acc.Identity,
			Driver:     acc.Driver,
			Active:     st.Active[acc.Tool] == acc.Name,
			CapturedAt: acc.CapturedAt.UTC().Format(time.RFC3339),
			capturedAt: acc.CapturedAt, quotaLineage: quotaChainGenerations(acc),
			Credential: cred.State,
			ReloginBy:  stampOrEmpty(cred.ReloginBy),
			Usage:      usages[toolAccount{acc.Tool, acc.Name}].report(),
		})
	}
	return items
}

// stampOrEmpty renders a credential deadline for the JSON contract, or "" when kae
// has none — which omitempty then drops, so a consumer never sees a zero time
// masquerading as a real deadline.
func stampOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return utcStamp(t)
}

// credentialCell renders the saved login state or the lead time for an expiring
// login. A state kae could not judge uses the optional cell placeholder "-".
//
// It reads the report's own fields, not the state map, so the table and `--json`
// cannot describe the same account differently. An unparseable deadline degrades
// to the bare state word instead of inventing a duration.
func credentialCell(state constants.CredentialState, reloginBy string, now time.Time) string {
	switch state {
	case constants.CredentialStale:
		return l10n.Sprintf("saved login stale")
	case constants.CredentialExpiring:
		if by, err := time.Parse(time.RFC3339, reloginBy); err == nil {
			return leadTimeLeft(by.Sub(now))
		}
		return string(constants.CredentialExpiring)
	case constants.CredentialOK:
		return string(constants.CredentialOK)
	default:
		return "-"
	}
}

// globalIsolatedStatuses resolves state.synced into per-tool private homes in
// canonical tool order (the [] contract is preserved by the caller's struct).
func globalIsolatedStatuses(app *App, synced map[string]string) []globalIsolatedStatus {
	out := []globalIsolatedStatus{}
	for _, tool := range constants.Tools {
		account, ok := synced[tool]
		if !ok {
			continue
		}
		out = append(out, globalIsolatedStatus{
			Tool: constants.Must[constants.ToolName](tool), Account: account,
			Home: app.Paths.GlobalIsolatedHomeDir(tool, account),
		})
	}
	return out
}

func printStatusReport(ctx context.Context, app *App, report *statusReport, unused []string, opts commonOpts) {
	color := colorEnabled(opts.NoColor)
	if report.Pinned != nil {
		reportf("This directory: profile %s (bound, %s)", report.Pinned.Profile, report.Pinned.Mode)
		fmt.Println()
	}
	if len(report.GlobalIsolated) > 0 {
		reportf("Global isolated homes (kae use -i / run -i share these):")
		for _, gi := range report.GlobalIsolated {
			fmt.Printf("  %s -> %s\n    %s\n", gi.Tool, gi.Account, gi.Home)
		}
		fmt.Println()
	}
	if report.ActiveProfile != nil {
		reportf("Global active profile: %s", *report.ActiveProfile)
	} else {
		reportf("Global active profile: (none)")
	}
	fmt.Println()
	now := app.Now()
	rows := [][]string{}
	usageItems := []accountItem{}
	registered := slices.ContainsFunc(report.Tools, func(ts toolStatus) bool { return len(ts.Accounts) > 0 })
	tools := slices.DeleteFunc(slices.Clone(report.Tools), func(ts toolStatus) bool { return slices.Contains(unused, ts.Tool) })
	for _, ts := range tools {
		accountName := "-"
		if ts.Account != nil {
			accountName = *ts.Account
		}
		auth := paint(constants.StatusWarn, l10n.Sprintf("absent"), color)
		if ts.AuthPresent {
			auth = paint(constants.StatusOK, l10n.Sprintf("present"), color)
		}
		notes := ""
		if len(ts.Warnings) > 0 {
			notes = paint(constants.StatusWarn, l10n.Sprintf("%d warning(s)", len(ts.Warnings)), color)
		}
		// Auth is about the live store ("is anything logged in here"); Credential is
		// about the snapshot kae would apply, which is a different question and the
		// one that goes stale unnoticed — unless the live copy is the worse of the
		// two (statusCredentialCell).
		cred, worst := statusCredentialCell(ts, now)
		if worst == constants.CredentialStale || worst == constants.CredentialExpiring {
			cred = paint(constants.StatusWarn, cred, color)
		}
		rows = append(rows, []string{ts.Tool, accountName, orDash(ts.Identity), ts.Driver, auth, cred, notes})
		if ts.Account != nil {
			usageItems = append(usageItems, accountItem{
				Tool: constants.Must[constants.ToolName](ts.Tool), Account: accountName, Usage: ts.Usage, QuotaPreviousPeriods: ts.quotaPreviousPeriods,
			})
		}
	}
	if len(rows) > 0 {
		printAccountTable([]column{colTool, colAccount, colIdentity, colDriver, colAuth, colCredential, colNotes}, rows, opts.Full, color)
	}
	printSubscriptionUsage(usageItems, now, color, opts.Full)
	warned := false
	for _, ts := range tools {
		for _, warning := range ts.Warnings {
			fmt.Printf("\n%s: %s", ts.Tool, paint(constants.StatusWarn, l10n.Render(warning), color))
			warned = true
		}
	}
	if warned {
		fmt.Println()
	}
	var needLogin, rejected []string
	for _, ts := range report.Tools {
		if ts.Tool == constants.ToolClaude {
			needLogin = app.claudeAccountsWithoutManagedLogin(ctx, ts.Accounts)
			rejected = app.rejectedClaudeLogins(ctx)
		}
	}
	if len(needLogin) > 0 || len(rejected) > 0 || len(unused) > 0 && len(rows) > 0 {
		fmt.Println()
	}
	for _, name := range rejected {
		reportMessage(claudeLoginRejectedMessage(name))
	}
	printClaudeManagedLoginNote(needLogin)
	if len(unused) > 0 {
		reportf("Tools not in use: %s; to show them, run: kae status --full", l10n.List(unused))
	}
	fmt.Println()
	if registered || len(report.Profiles) > 0 {
		printProfileList(report.Profiles)
	}
	if !registered {
		if app.requireConfigFile() != nil {
			reportf("No account is registered yet; to start, run: kae init, then: kae add <tool>")
		} else {
			reportf("No enabled tool has an account yet; to register one, run: kae add <tool>")
		}
	}
}

type accountItem struct {
	Tool    constants.ToolName `json:"tool"`
	Account string             `json:"account"`
	// Identity is the raw login identity detected at capture, additive and
	// omitempty so the JSON contract stays schema_version 1; blank for
	// pre-v0.8.3 snapshots and tools with no readable identity.
	Identity      string `json:"identity,omitempty"`
	Driver        string `json:"driver"`
	Active        bool   `json:"active"`
	capturedAt    time.Time
	quotaLineage  quotaGenerations
	forecasts     listingForecasts
	showQuotaPace bool
	CapturedAt    string `json:"captured_at"`
	// Credential is the snapshot's freshness state (constants.Credential*) and
	// ReloginBy the deadline it was judged against. Additive and omitempty, so
	// schema_version stays 1; both absent when kae could not judge the snapshot —
	// an opaque payload, one recording no usable deadline, or an unreadable secret
	// store. Absent is never "fine".
	Credential             constants.CredentialState     `json:"credential,omitempty"`
	ReloginBy              string                        `json:"relogin_by,omitempty"`
	SharedLoginObservation *claudeLoginObservation       `json:"shared_config_login_observation,omitempty"`
	SharedConfigLoginAt    time.Time                     `json:"shared_config_login_at,omitzero"`
	ReloginWarningStore    constants.ReloginWarningStore `json:"relogin_warning_store,omitempty"`
	ReloginCommand         []string                      `json:"relogin_command,omitempty"`
	// UserSettingsReference marks the claude account whose managed login the
	// real Claude user settings name (claudeUserSettingsReferenceAccount).
	UserSettingsReference bool `json:"user_settings_reference,omitempty"`
	// AccountChoice is set on the Claude rows of kae ls
	// (addClaudeCandidateChoices).
	AccountChoice *claudeCandidateChoice `json:"account_choice,omitempty"`
	// Usage is this account's subscription windows. Additive and omitempty.
	// Absent means kae has no reading, never that the account is under its
	// limit. source is local when this process read the tool's own file, and
	// cache when the number is a prior reading.
	Usage                *usageJSON            `json:"usage,omitempty"`
	QuotaHistory         []usagelimit.Forecast `json:"quota_history,omitempty"`
	QuotaGeneration      string                `json:"quota_generation,omitempty"`
	QuotaPreviousPeriods []quotaPreviousPeriod `json:"quota_previous_periods,omitzero"`
}

type accountsReport struct {
	SchemaVersion int                            `json:"schema_version"`
	Accounts      reportschema.List[accountItem] `json:"accounts"`
}

func cmdAccounts(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseFullCommand("accounts", flags)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine("accounts [-f|--full] [--json]")
	}
	app := newApp(opts.ConfigPath)
	return runAccounts(ctx, app, opts)
}

func runAccounts(ctx context.Context, app *App, opts commonOpts) int {
	ctx = withHumanQuotaOutput(ctx, opts)
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	st, err := app.loadState()
	if err != nil {
		return finish(opts, err)
	}
	captured, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return finish(opts, err)
	}
	report := accountsReport{
		SchemaVersion: constants.SchemaVersion,
		Accounts:      app.accountReadings(ctx, captured, st, true),
	}
	now := app.Now()
	finishAccountQuota(report.Accounts, now)
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	if len(report.Accounts) == 0 {
		reportf("no captured accounts; run: kae add <tool> <account>")
		return constants.ExitOK
	}
	color := colorEnabled(opts.NoColor)
	rows := [][]string{}
	for _, item := range report.Accounts {
		active := activeMark(item.Active, color)
		rows = append(rows, []string{
			string(item.Tool), item.Account, orDash(item.Identity), active, item.Driver,
			credentialCell(item.Credential, item.ReloginBy, now),
			item.CapturedAt,
		})
	}
	printAccountTable([]column{colTool, colAccount, colIdentity, colActive, colDriver, colCredential, colCaptured}, rows, opts.Full, color)
	printSubscriptionUsage(report.Accounts, now, color, opts.Full)
	return constants.ExitOK
}

// orDash renders an empty optional cell as "-" so a blank reads as "not set"
// rather than missing/broken (matches the absent-account placeholder). Text
// tables only; the --json contract keeps the field omitempty.
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func printSubscriptionUsage(items []accountItem, now time.Time, color, full bool) {
	if len(items) == 0 {
		return
	}
	fmt.Println()
	reportf("Subscription usage: used %% (time to reset)")
	header := []string{columnHeader(colTool), columnHeader(colAccount), "5h", "7d"}
	const (
		fiveHourColumn = 2
		weeklyColumn   = 3
	)
	baseColumns := len(header)
	rows := make([][]string, 0, len(items))
	forecastRows := make([][]string, len(items))
	legend := map[string]bool{}
	var primary [][2]usagelimit.Part
	if full {
		primary = make([][2]usagelimit.Part, len(items))
	}
	var hasFiveHour, hasWeekly bool
	otherColumns, hasAge := 0, false
	for i, item := range items {
		name := item.Account
		if item.Active {
			name += " " + activeMark(true, color)
		}
		row := []string{string(item.Tool), name, "-", "-"}
		usage := item.Usage.withCurrentStatuslineFallback(now)
		shown, conflicts, previousPeriods := displayQuotaEvidence(usage, item.QuotaPreviousPeriods, now)
		usage = shown
		previous := previousQuotaParts(previousPeriods, now)
		if len(previous) == 0 && (usage == nil || len(usage.Windows) == 0 && len(usage.Conflicts) == 0 && usage.StatuslineFallback == nil) {
			hasAge = true
			rows = append(rows, append(row, dim(l10n.Sprintf("no reading"), color)))
			continue
		}
		parts := previous
		var statusline []usagelimit.Part
		var currentCount, statuslineStart int
		if usage != nil {
			statusline = usage.statuslineParts(now)
			current := usagelimit.Parts(usage.Windows, now)
			currentCount = len(current)
			current = append(current, conflictParts(conflicts, now, true)...)
			statuslineStart = len(current)
			current = append(current, statusline...)
			parts = append(current, previous...)
		}
		age := subscriptionWindowAges(string(item.Tool), usage, conflicts, len(statusline) > 0, previousPeriods, now, full)
		if age != "" {
			hasAge = true
			age = dim(age, color)
		}
		var forecasts [2]string
		for index, part := range parts {
			var pace listingPace
			if index < currentCount {
				pace = item.forecasts.pace(part, now)
				if pace.mark == "" && item.showQuotaPace && !slices.ContainsFunc(usage.Conflicts, func(c usagelimit.WindowConflict) bool {
					return c.ID == part.ID && c.ResetsAt.After(now)
				}) {
					at := usage.windowRecordedAt[part.ID]
					switch {
					case item.Tool == constants.ToolCodex:
						at = usage.codexQuotaEvidenceAt()
					case at.IsZero():
						at = usage.readingAt()
					}
					previous := usage.Observation != nil && usage.Observation.Delivery == constants.UsageDeliveryCacheReplay
					pace = listingAveragePace(part, at, now, previous)
				}
			} else if item.showQuotaPace && index >= statuslineStart && index < statuslineStart+len(statusline) && !usage.StatuslineFallback.PriorCallback {
				pace = listingAveragePace(part, usage.StatuslineFallback.ObservedAt, now, false)
			}
			mark := pace.cell(legend, color)
			cell := subscriptionWindowCell(part, color, full)
			var period int
			switch {
			case part.Label == "5h" && row[fiveHourColumn] == "-":
				period = 0
				hasFiveHour = true
			case part.Label == "7d" && row[weeklyColumn] == "-":
				period = 1
				hasWeekly = true
			default:
				if mark != "" {
					cell += " " + mark
				}
				row = append(row, part.Label+" "+cell)
				continue
			}
			row[fiveHourColumn+period] = cell
			if full {
				primary[i][period] = part
			}
			forecasts[period] = mark
		}
		if forecasts[0] != "" || forecasts[1] != "" {
			forecastRows[i] = []string{string(item.Tool), name, forecasts[0], forecasts[1]}
		}
		otherColumns = max(otherColumns, len(row)-baseColumns)
		rows = append(rows, append(row, age))
	}
	if otherColumns > 0 {
		header = append(header, l10n.Sprintf("Other windows"))
		for range otherColumns - 1 {
			header = append(header, "")
		}
	}
	if hasAge {
		header = append(header, l10n.Sprintf("Reading age"))
	}
	firstPrimaryPart := 0
	if hasFiveHour != hasWeekly && !slices.ContainsFunc(items, func(item accountItem) bool { return item.Tool != constants.ToolCodex }) {
		omitted := weeklyColumn
		if hasWeekly {
			omitted = fiveHourColumn
			firstPrimaryPart = 1
		}
		header = slices.Delete(header, omitted, omitted+1)
		for i, row := range rows {
			rows[i] = slices.Delete(row, omitted, omitted+1)
		}
		for i, row := range forecastRows {
			if row != nil {
				forecastRows[i] = slices.Delete(row, omitted, omitted+1)
			}
		}
		baseColumns--
	}
	primaryLabels := header[fiveHourColumn:baseColumns]
	for i, row := range rows {
		last := len(row) - 1
		aligned := make([]string, len(header))
		copy(aligned, row[:last])
		if hasAge {
			aligned[len(aligned)-1] = row[last]
		}
		rows[i] = aligned
	}
	if len(legend) > 0 {
		markedRows := slices.Clone(rows)
		for i, forecast := range forecastRows {
			if forecast == nil {
				continue
			}
			markedRows[i] = slices.Clone(rows[i])
			for col := fiveHourColumn; col < baseColumns; col++ {
				if mark := forecast[col]; mark != "" {
					markedRows[i][col] += " " + mark
				}
			}
		}
		if printFittingTable(header, markedRows, color, terminalColumns()) {
			printListingPaceLegend(legend, color)
			return
		}
	}
	printTableLayout(header, rows, color, func(limit int) {
		labelWidth := 0
		for _, label := range header[baseColumns:] {
			labelWidth = max(labelWidth, displayWidth(label))
		}
		resetLabels := make([]string, len(primaryLabels))
		resetLabelWidth := labelWidth
		if full {
			for i, label := range primaryLabels {
				resetLabels[i] = l10n.Sprintf("%s reset", label)
				resetLabelWidth = max(resetLabelWidth, displayWidth(resetLabels[i]))
			}
		}
		for index, row := range rows {
			windows := subscriptionPrimaryWindows(primaryLabels, row[fiveHourColumn:baseColumns], color)
			windowsWidth := displayWidth(windows)
			dateDetails := full && windowsWidth+2 > limit
			if limit-labelWidth-4 < 2 || dateDetails && limit-resetLabelWidth-4 < 2 {
				printStacked(header, [][]string{row}, color, limit, true)
				continue
			}
			var parts []usagelimit.Part
			if dateDetails {
				parts = primary[index][firstPrimaryPart : firstPrimaryPart+len(primaryLabels)]
				compact := make([]string, len(parts))
				for i, part := range parts {
					compact[i] = "-"
					if part.Label != "" {
						compact[i] = subscriptionWindowCell(part, color, false)
					}
				}
				windows = subscriptionPrimaryWindows(primaryLabels, compact, color)
				windowsWidth = displayWidth(windows)
			}
			if windowsWidth+2 > limit {
				printStacked(header, [][]string{row}, color, limit, true)
				continue
			}
			title := bold(row[0]+"  "+row[1], color)
			if displayWidth(title)+2+windowsWidth <= limit {
				fmt.Println(title + "  " + windows)
			} else {
				fmt.Println(title)
				fmt.Println("  " + windows)
			}
			detailLabelWidth := labelWidth
			if dateDetails {
				detailLabelWidth = resetLabelWidth
				for i, part := range parts {
					if part.Label != "" {
						printStackedCell(resetLabels[i], dim(subscriptionResetAt(part.ResetsAt), color), color, detailLabelWidth, limit)
					}
				}
			}
			for i := baseColumns; i < len(row); i++ {
				if row[i] != "" {
					printStackedCell(header[i], row[i], color, detailLabelWidth, limit)
				}
			}
		}
	})
	if len(legend) > 0 {
		forecastRows = slices.DeleteFunc(forecastRows, func(row []string) bool { return row == nil })
		if len(forecastRows) > 0 {
			fmt.Println()
			reportf("Quota forecast:")
			forecastHeader := header[:baseColumns]
			printTableLayout(forecastHeader, forecastRows, color, func(limit int) {
				printStacked(forecastHeader, forecastRows, color, limit, false)
			})
		}
		printListingPaceLegend(legend, color)
	}
}

// subscriptionWindowAges labels each window with the age of its own evidence:
// a statusline window's record time, the Codex quota evidence time or the
// reading time. The JSON deadlines (withFreshness) intentionally date the
// reading by the times printed for the consumer instead, so a per-window
// record time can make a label differ from fresh_until; both apply the same
// deadline rule (previousReading).
func subscriptionWindowAges(tool string, usage *usageJSON, conflicts []usagelimit.WindowConflict, showFallback bool,
	previous []quotaPreviousPeriod, now time.Time, full bool,
) string {
	var windows []usagelimit.Window
	observations := map[string]time.Time{}
	// Only the reading's own windows take its deadline class; fallback,
	// conflict and previous-period windows have the default one.
	var short bool
	var observed time.Time
	if usage != nil {
		if tool == constants.ToolCodex {
			observed = usage.codexQuotaEvidenceAt()
		} else {
			observed = usage.readingAt()
			if observed.IsZero() || observed.After(now) {
				observed = parseJSONTime(usage.ObservedAt)
			}
		}
		if observed.After(now) {
			observed = time.Time{}
		}
		windows = slices.Clone(usage.Windows)
		short = usage.shortFreshness()
		for _, window := range windows {
			at := usage.windowRecordedAt[window.ID]
			if at.IsZero() || at.After(now) {
				at = observed
			}
			observations[window.ID] = at
		}
		for _, conflict := range conflicts {
			if prev := conflict.PreviousAt(now); prev != nil {
				window := usagelimit.Window{ID: conflict.ID, ResetsAt: conflict.ResetsAt}
				windows = append(windows, window)
				observations[window.ID] = prev.ObservedAt
			} else if stale, _, ok := conflict.EarlyResetReadings(now); ok {
				windows = append(windows, usagelimit.Window{ID: conflict.ID, ResetsAt: stale.ResetsAt})
				observations[conflict.ID] = conflict.StaleReading.ObservedAt
			}
		}
		if showFallback {
			fallback := usage.StatuslineFallback
			windows = append(windows, fallback.Window)
			observations[fallback.ID] = fallback.ObservedAt
		}
	}
	for _, period := range previous {
		if !period.usableAt(now) {
			continue
		}
		if _, exists := observations[period.Window.ID]; !exists {
			windows = append(windows, period.Window)
			observations[period.Window.ID] = period.ObservedAt
		}
	}
	if len(windows) == 0 {
		return l10n.Sprintf("no reading")
	}
	first := observations[windows[0].ID]
	if !slices.ContainsFunc(windows[1:], func(window usagelimit.Window) bool {
		return !first.Equal(observations[window.ID])
	}) {
		return subscriptionReadingAge(first, now)
	}
	var ages []string
	for _, window := range usagelimit.Normalize(windows) {
		at := observations[window.ID]
		ownWindow := usage != nil && slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool { return w.ID == window.ID })
		if full || previousReading(window, at, now, short && ownWindow) {
			ages = append(ages, window.Label()+" ("+subscriptionReadingAge(at, now)+")")
		}
	}
	if len(ages) == 0 {
		return l10n.Sprintf("recent readings")
	}
	return strings.Join(ages, usagelimit.Separator)
}

func subscriptionReadingAge(observed, now time.Time) string {
	if observed.IsZero() || observed.After(now) {
		return l10n.Sprintf("time unknown")
	}
	return l10n.Sprintf("%s ago", usagelimit.CompactDuration(now.Sub(observed)))
}

func subscriptionPrimaryWindows(labels, cells []string, color bool) string {
	windows := make([]string, len(labels))
	for i, label := range labels {
		windows[i] = dim(label, color) + " " + dimUnknown(cells[i], color)
	}
	return strings.Join(windows, usagelimit.Separator)
}

func (u *usageJSON) statuslineParts(now time.Time) []usagelimit.Part {
	f := u.StatuslineFallback
	if f == nil || f.PriorCallback && !f.ResetsAt.After(now) {
		return nil
	}
	return usagelimit.Parts([]usagelimit.Window{f.Window}, now)
}

func previousQuotaParts(periods []quotaPreviousPeriod, now time.Time) []usagelimit.Part {
	var parts []usagelimit.Part
	for _, period := range periods {
		if !period.usableAt(now) {
			continue
		}
		window := period.Window
		if !window.ResetsAt.After(now) {
			parts = append(parts, usagelimit.Part{
				ID: window.ID, Minutes: window.Minutes, Label: window.Label(), Percent: "-", Reset: l10n.Sprintf("quota window reset"),
				ResetsAt: window.ResetsAt,
			})
			continue
		}
		for _, part := range usagelimit.Parts([]usagelimit.Window{window}, now) {
			part.Percent += " · " + l10n.Sprintf("previous reading")
			part.Level = usagelimit.LevelOK
			parts = append(parts, part)
		}
	}
	return parts
}

func conflictParts(conflicts []usagelimit.WindowConflict, now time.Time, showPrevious bool) []usagelimit.Part {
	var parts []usagelimit.Part
	for _, conflict := range conflicts {
		if !conflict.ResetsAt.After(now) {
			continue
		}
		window := usagelimit.Window{ID: conflict.ID, ResetsAt: conflict.ResetsAt}
		if part, ok := earlyResetPart(conflict, now); ok {
			parts = append(parts, part)
			continue
		}
		part := usagelimit.Part{
			ID: conflict.ID, Label: window.Label(), Percent: "-",
			ResetsAt: conflict.ResetsAt, Reset: usagelimit.CompactDuration(conflict.ResetsAt.Sub(now)),
		}
		if previous := conflict.PreviousAt(now); showPrevious && previous != nil {
			window.UsedPercent = previous.UsedPercent
			reading := usagelimit.Parts([]usagelimit.Window{window}, now)
			if len(reading) > 0 {
				part.Percent = reading[0].Percent + " · " + l10n.Sprintf("previous reading")
			}
		}
		parts = append(parts, part)
	}
	return parts
}

// earlyResetPart shows an unconfirmed early reset in the window's place: the
// stale provider reading with its own reset, then the unconfirmed value and
// why it is unconfirmed (PRODUCT.md § Early provider resets).
func earlyResetPart(conflict usagelimit.WindowConflict, now time.Time) (usagelimit.Part, bool) {
	stale, unconfirmed, ok := conflict.EarlyResetReadings(now)
	if !ok {
		return usagelimit.Part{}, false
	}
	parts := usagelimit.Parts([]usagelimit.Window{stale, unconfirmed}, now)
	if len(parts) != 2 {
		return usagelimit.Part{}, false
	}
	part := parts[0]
	part.Percent += " · " + l10n.Sprintf("stale reading") + " · " + l10n.Sprintf("possibly reset to %s (unconfirmed: no newer provider reading)", parts[1].Percent)
	return part, true
}

func subscriptionWindowCell(part usagelimit.Part, color, full bool) string {
	status := constants.StatusOK
	switch part.Level {
	case usagelimit.LevelFull:
		status = constants.StatusError
	case usagelimit.LevelHigh:
		status = constants.StatusWarn
	}
	cell := dimUnknown(part.Percent, color)
	if part.Percent != "-" {
		cell = paint(status, part.Percent, color)
	}
	reset := part.Reset
	if full {
		at := subscriptionResetAt(part.ResetsAt)
		if reset != "" {
			reset += ", " + at
		} else {
			reset = at
		}
	}
	if reset != "" {
		cell += " " + dim("("+reset+")", color)
	}
	return cell
}

// subscriptionResetAt presents the deadline in the user's local calendar.
func subscriptionResetAt(reset time.Time) string {
	if reset.IsZero() {
		return "-"
	}
	local := reset.In(time.Local)
	weekdays := [...]string{
		l10n.Sprintf("Sun"), l10n.Sprintf("Mon"), l10n.Sprintf("Tue"),
		l10n.Sprintf("Wed"), l10n.Sprintf("Thu"), l10n.Sprintf("Fri"), l10n.Sprintf("Sat"),
	}
	return local.Format("2006-01-02") + " " + weekdays[local.Weekday()] + " " + local.Format("15:04 -07:00")
}

// activeMark is the "*" of an Active or Current column.
func activeMark(active, color bool) string {
	if !active {
		return ""
	}
	return paint(constants.StatusOK, "*", color)
}
