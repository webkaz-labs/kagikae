package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	browserSharedScope = "shared-config"
	browserGlobalScope = "global"
	// ordinaryApplyAwaitingTerminal is the CLI's refusal of a reviewed global
	// Apply that routes the update to a terminal.
	ordinaryApplyAwaitingTerminal = "ordinary_login_awaiting_safe_application"
	browserApplyPrepared          = "apply-prepared"
	browserApplyClaude            = "apply-claude"
	// browserPrepareOrdinary saves an approval for the ordinary Codex login
	// without applying it; browserDiscardOrdinary removes that approval by ID.
	browserPrepareOrdinary = "prepare-ordinary"
	browserDiscardOrdinary = "discard-ordinary"
	browserSetup           = "setup-browser"
	claudeSettingsConflict = "claude_settings_conflict"
	// ordinaryUsesManagedLogin is the CLI's refusal of a global Claude review or
	// Apply while the user settings name a managed login, which ordinary
	// terminals read instead of the global one.
	ordinaryUsesManagedLogin = "ordinary_uses_managed_login"
	browserPrimaryFocus      = "relogin-browser-primary"
	browserCancelFocus       = "relogin-browser-cancel"
)

// backupIDPattern is the form of a kae backup ID (internal/backup NewID): a UTC
// second, with a two-digit or longer suffix for a later backup in that second.
var backupIDPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z(-[0-9]{2,})?$`)

type browserRelogin struct {
	key, mode, status, profile, preservation string
	// scope is the reviewed --scope. Apply reuses it; an empty value is shared-config.
	scope                               string
	occupancy, chromeReview, preparedID string
	cancel                              context.CancelFunc
	done                                chan struct{}
	stopping, dedicated, mapped         bool
	profileReviewed, approvalPending    bool
	dedicatedMissing, prepareOnRelogin  bool
	claudeApplySupported                bool
	// uncarried is what the reviewed preview said the re-login does not carry; the
	// Apply that follows keeps it, since the user acts on it afterwards.
	uncarried []uncarriedSetting
	// oneStep marks a review started by Approve in Chrome; its Apply follows
	// when the result offers Continue in Chrome. oneStepStopped marks the
	// review that did not.
	oneStep, oneStepStopped bool
	stage                   runner.OperationStage
	// runningServer records the CLI's confirmation that the running Codex
	// server loaded the applied login. Later requests remain unverified.
	runningServer bool
	// codexVersion is the version of the running Codex that kae does not apply a
	// saved approval to, for reloginBrowserSavedVersion.
	codexVersion string
	// loginDeadline and loginExpiresAt hold a global Claude apply's official
	// deadline readback. Only "extended" confirms renewal.
	loginDeadline  string
	loginExpiresAt time.Time
	// approvalExpiresAt is the saved ordinary Codex approval's deadline. A
	// repeated prepare keeps the original one, so the panel shows this time
	// rather than a lifetime counted from the latest result.
	approvalExpiresAt time.Time
	// settingsReferenceWritten records the CLI's report that a Claude Apply
	// pointed the real user settings at the new login, so ordinary terminals use
	// it; backupID is that switch's backup, kept only in kae's backup ID form.
	settingsReferenceWritten bool
	backupID                 string
	// reloginCommand is the error's relogin_command of an
	// ordinaryUsesManagedLogin refusal as one command line, when it is exactly
	// the named re-login of the row's account (claudeReloginCommandLine).
	reloginCommand string
	// registration and selection bind a global review to the account
	// registration and the tool's global selection it reviewed.
	registration time.Time
	selection    uint64
	inline       bool
	guide        uint64
	switcher     *Switcher
}

// claudeSessionsBlock reports whether a Claude review asks to close the sessions
// that use its store. A shared-config login the CLI can apply runs beside them.
func (r *browserRelogin) claudeSessionsBlock() bool {
	return r.tool() == "claude" && r.occupancy == "in_use" &&
		(!r.claudeApplySupported || r.scope == browserGlobalScope)
}

func (r *browserRelogin) applyMode() string {
	if r.mode == "preview" && r.chromeReview == "" {
		return ""
	}
	switch r.status {
	case "reloginBrowserReady", "reloginBrowserReadyInUse":
		return r.codexUpdateMode()
	case "reloginBrowserProfileMissing":
		if r.prepareOnRelogin && strings.HasPrefix(r.key, "codex/") {
			return r.codexUpdateMode()
		}
		if r.prepareOnRelogin && r.claudeApplySupported {
			return browserApplyClaude
		}
	case "reloginBrowserPrepared", "reloginBrowserSavedBusy", "reloginBrowserSavedVersion", "reloginBrowserApplyLimited",
		"reloginBrowserSavedInterrupted", "reloginBrowserSavedReadFailed":
		if r.preparedID != "" {
			return browserApplyPrepared
		}
	case "reloginOrdinaryCodexPrepared", "reloginOrdinaryCodexDiscardUnknown", "reloginOrdinaryCodexDiscardBusy":
		if r.preparedID != "" && r.scope == browserGlobalScope {
			return browserDiscardOrdinary
		}
	case "reloginBrowserClaudeReady":
		if r.claudeApplySupported && (r.dedicated || r.profile != "") {
			return browserApplyClaude
		}
	}
	return ""
}

// codexUpdateMode is the next action of a ready Codex review: the global
// review can only save an approval for the ordinary login.
func (r *browserRelogin) codexUpdateMode() string {
	if r.scope == browserGlobalScope {
		return browserPrepareOrdinary
	}
	return "apply"
}

func (a *App) browserReloginFor(key, scope string) *browserRelogin {
	if action := a.browserRelogin; action != nil && action.key == key && action.reviewedScope() == scope {
		if scope != browserGlobalScope || action.tool() != "codex" || action.cancel != nil || a.globalReviewBound(action) {
			return action
		}
	}
	if scope == browserGlobalScope {
		return a.ordinaryCodexApproval(key)
	}
	return a.browserApprovalOutcomes[key]
}

// ordinaryCodexApproval returns the saved ordinary Codex approval while it
// still describes the reviewed registration and global selection.
func (a *App) ordinaryCodexApproval(key string) *browserRelogin {
	if saved := a.savedOrdinaryCodexApproval; saved != nil && saved.key == key && a.globalReviewBound(saved) {
		return saved
	}
	return nil
}

func (a *App) browserReloginApplyMode(row Account, inline bool) string {
	action := a.browserReloginFor(row.key(), a.browserReloginScope(row, inline))
	if action == nil {
		return ""
	}
	if (row.Tool == "claude" || action.mode == "preview") && !a.browserReloginReviewCurrent(action, inline) ||
		action.reviewedScope() == browserGlobalScope && !a.globalReviewBound(action) {
		return ""
	}
	return action.applyMode()
}

func (a *App) browserReloginReviewCurrent(action *browserRelogin, inline bool) bool {
	return action.inline == inline && action.guide == a.reloginGuideGeneration && action.switcher == a.Switcher &&
		(action.reviewedScope() != browserGlobalScope || a.globalReviewBound(action))
}

// globalReviewBound reports whether a global review still describes the
// current registration and an unchanged global selection of its tool.
func (a *App) globalReviewBound(action *browserRelogin) bool {
	tool, name, _ := strings.Cut(action.key, "/")
	generation, ok := a.globalSelectionGeneration(tool)
	current := accountRegistration(a.Accounts, tool, name)
	return ok && action.selection == generation && !a.accountInventory.watchConflict && !action.registration.IsZero() &&
		action.registration.Equal(current.QuotaGeneration.Time)
}

func (a *App) globalSelectionGeneration(tool string) (uint64, bool) {
	switch tool {
	case "claude":
		return a.claudeSelectionGeneration, true
	case "codex":
		return a.codexSelectionGeneration, true
	}
	return 0, false
}

// noteGlobalSelection advances a tool's selection generation when a refresh
// changes its recorded selection or the selected registration.
func (a *App) noteGlobalSelection(rows []Account) {
	for tool, generation := range map[string]*uint64{"claude": &a.claudeSelectionGeneration, "codex": &a.codexSelectionGeneration} {
		beforeMode, before, _ := recordedGlobalSelection(a.Accounts, tool)
		afterMode, after, _ := recordedGlobalSelection(rows, tool)
		if beforeMode != afterMode || before != after ||
			!accountRegistration(a.Accounts, tool, before).QuotaGeneration.Equal(accountRegistration(rows, tool, after).QuotaGeneration.Time) {
			*generation++
		}
	}
}

func (r *browserRelogin) tool() string {
	tool, _, _ := strings.Cut(r.key, "/")
	return tool
}

func (r *browserRelogin) reviewedScope() string {
	if r.scope == browserGlobalScope {
		return browserGlobalScope
	}
	return browserSharedScope
}

// browserReloginScope selects the store a guide reviews. The Overview panel of
// the recorded active global Claude or Codex account asks the CLI to review its
// ordinary login; the preview decides what it can do. A Claude account whose
// managed login the user settings name stays on shared-config, whose update
// ordinary terminals also use. A pending or saved shared-config approval takes
// precedence, and Management stays on shared-config. A running operation keeps
// its own scope.
func (a *App) browserReloginScope(row Account, inline bool) string {
	if !inline || row.Tool != "claude" && row.Tool != "codex" {
		return browserSharedScope
	}
	action := a.browserRelogin
	if action != nil && action.key != row.key() {
		action = nil
	}
	if action != nil && action.cancel != nil {
		// A running operation keeps its Cancel control on its own scope.
		return action.reviewedScope()
	}
	if !a.selectedGlobalAccount(row) || a.reloginApprovalPending(row) || a.browserApprovalOutcomes[row.key()] != nil {
		return browserSharedScope
	}
	// Only this panel's current review or result keeps its scope; a finished
	// Management result does not choose the Overview default.
	if action != nil && a.browserReloginReviewCurrent(action, true) {
		return action.reviewedScope()
	}
	if row.Tool == "claude" && row.UserSettingsReference {
		return browserSharedScope
	}
	return browserGlobalScope
}

// claudeSharedConfigNotice is the note a Claude shared-config update carries: it
// renews the managed launches' login, which ordinary terminals also use while the
// user settings name it; otherwise they read the global login, which the copied
// command in the panel a stopped one-step review leaves open, or a --scope global
// re-login, fixes. A result that reports the settings pointed at it carries the
// moved note.
func claudeSharedConfigNotice(row Account, scope string) string {
	switch {
	case row.Tool != "claude" || scope != browserSharedScope:
		return ""
	case row.UserSettingsReference:
		return "reloginClaudeSharedConfigOrdinaryFollows"
	}
	return "reloginClaudeSharedConfigOrdinaryUnchanged"
}

// reloginScopeText names the reviewed store for outcomes shared by both scopes.
func (a *App) reloginScopeText(tool, scope, key string) string {
	if scope == browserGlobalScope {
		texts := globalReloginText
		if tool == "codex" {
			texts = ordinaryCodexText
		}
		if global, ok := texts[key]; ok {
			return a.text(global)
		}
	}
	return a.text(key)
}

// ordinaryCodexText describes the ordinary Codex login, whose approval is
// saved without being applied.
var ordinaryCodexText = map[string]string{
	"reloginBrowserReady":         "reloginOrdinaryCodexReady",
	"reloginBrowserReadyInUse":    "reloginOrdinaryCodexReady",
	"reloginBrowserBeforeApply":   "reloginOrdinaryCodexBeforeSave",
	"reloginBrowserStopped":       "reloginOrdinaryCodexStopped",
	"reloginBrowserStoreMissing":  "reloginGlobalStoreMissing",
	"reloginBrowserPreviewFailed": "reloginGlobalPreviewFailed",
}

var globalReloginText = map[string]string{
	"reloginInlineScope":                "authSnapshot",
	"reloginBrowserClaudeReady":         "reloginClaudeTerminal",
	"reloginBrowserClaudeInUse":         "reloginGlobalClaudeInUse",
	"reloginBrowserClaudeBeforeApply":   "reloginGlobalClaudeBeforeApply",
	"reloginBrowserClaudePreviewOnly":   "reloginGlobalClaudeTerminalOnly",
	"reloginBrowserClaudeCloseSessions": "reloginGlobalClaudeCloseSessions",
	"reloginBrowserClaudeApplied":       "reloginGlobalClaudeApplied",
	"reloginBrowserUpdating":            "reloginGlobalClaudeUpdating",
	"reloginBrowserStoreMissing":        "reloginGlobalStoreMissing",
	"reloginBrowserPreviewFailed":       "reloginGlobalPreviewFailed",
}

// globalClaudeDeadline records the CLI's deadline readback. Only a matching
// "extended" reports renewal; any other or unknown value keeps the saved
// result, and the date stays an estimate.
func globalClaudeDeadline(result *browserRelogin, reply browserReloginReply) {
	result.loginDeadline = "unknown"
	switch reply.LoginDeadline {
	case "extended", "not_extended":
		// The CLI returns the date only with a verified comparison; without a
		// valid one the comparison is not evidence.
		if at, err := time.Parse(time.RFC3339, reply.LoginExpiresAt); err == nil && !at.IsZero() {
			result.loginDeadline, result.loginExpiresAt = reply.LoginDeadline, at
		}
	case "unverified":
		result.loginDeadline = "unverified"
	}
	if result.loginDeadline == "extended" {
		result.status = "reloginGlobalClaudeRenewed"
	}
}

// globalClaudeDeadlineDetail explains the deadline readback for the status
// tooltip, so the short result stays the same width.
func (a *App) globalClaudeDeadlineDetail(action *browserRelogin) string {
	if action.loginDeadline == "" {
		return ""
	}
	detail := a.text("reloginGlobalDeadline:" + action.loginDeadline)
	if !action.loginExpiresAt.IsZero() {
		detail += " " + a.ordinaryClaudeDeadlineLabel(action.loginExpiresAt)
	}
	return detail
}

func (a *App) discardBrowserReloginReview(inline bool) {
	if action := a.browserRelogin; action != nil && action.mode == "preview" && action.inline == inline {
		if action.cancel != nil {
			action.cancel()
		}
		a.browserRelogin = nil
		a.notifyMenuBarQuotaChanged()
	}
}

func (a *App) canBrowserRelogin(row Account) bool {
	return runtime.GOOS == "darwin" && a.live && a.Switcher != nil && a.Publish != nil &&
		(switchTarget{Tool: row.Tool, Account: row.Name, Mode: switchIsolated}).eligible()
}

func (a *App) startBrowserRelogin(row Account, mode string) {
	a.runBrowserRelogin(row, mode, browserSharedScope, false, false)
}

func (a *App) browserReloginPresented(key string, inline bool) bool {
	if inline {
		row, ok := a.inlineReloginAccount()
		return ok && row.key() == key
	}
	return a.managementReloginGuide && a.managementOrigin == reloginGuidePrefix+key
}

func (a *App) browserReloginFocus(inline bool) *string {
	if inline {
		return &a.focusTarget
	}
	return &a.managementFocusTarget
}

func (a *App) runBrowserRelogin(row Account, mode, scope string, automatic, inline bool) {
	a.runBrowserReloginStep(row, mode, scope, automatic, inline, false)
}

// runBrowserReloginStep is runBrowserRelogin with the one-step approval's
// choice: its review reads the shared-config login even for the globally
// selected account, and the Apply follows it when the review offers one.
func (a *App) runBrowserReloginStep(row Account, mode, scope string, automatic, inline, oneStep bool) {
	key := row.key()
	oneStep = oneStep && mode == "preview"
	wantScope := a.browserReloginScope(row, inline)
	if oneStep {
		wantScope = browserSharedScope
	}
	saved := a.browserApprovalOutcomes[key]
	if a.closed || !a.canBrowserRelogin(row) || a.collectionBusy || a.mutationRunning() ||
		!a.browserReloginPresented(key, inline) || scope != wantScope ||
		scope == browserGlobalScope && !slices.Contains([]string{"preview", browserApplyClaude, browserPrepareOrdinary, browserDiscardOrdinary}, mode) ||
		(saved != nil && (mode != browserApplyPrepared || saved.applyMode() != mode)) {
		return
	}
	action := a.browserReloginFor(key, scope)
	guide := a.reloginGuideGeneration
	mapped := action != nil && action.inline == inline && action.guide == guide && action.mapped
	args := []string{"relogin", row.Tool, row.Name, "--json"}
	var chromeReview, preparedID string
	var approvalExpiresAt time.Time
	switch mode {
	case "preview":
		args = append(args, "--scope", scope, "--dry-run")
	case "apply", browserApplyPrepared:
		if row.Tool != "codex" || a.browserReloginApplyMode(row, inline) != mode {
			return
		}
		args = append(args, "--scope", browserSharedScope)
		if mode == browserApplyPrepared {
			preparedID = action.preparedID
			args = append(args, "--browser-login", "apply:"+preparedID)
		} else {
			chromeReview = action.chromeReview
		}
	case browserApplyClaude:
		if row.Tool != "claude" || a.browserReloginApplyMode(row, inline) != mode {
			return
		}
		args = append(args, "--scope", scope)
		chromeReview = action.chromeReview
	case browserPrepareOrdinary, browserDiscardOrdinary:
		if row.Tool != "codex" || scope != browserGlobalScope || a.browserReloginApplyMode(row, inline) != mode {
			return
		}
		args = append(args, "--scope", browserGlobalScope)
		if mode == browserPrepareOrdinary {
			args = append(args, "--browser-login", "prepare")
			chromeReview = action.chromeReview
		} else {
			preparedID = action.preparedID
			approvalExpiresAt = action.approvalExpiresAt
			args = append(args, "--browser-login", "discard:"+preparedID)
		}
	case "verify":
		if inline {
			return
		}
		args = append(args, "--verify-browser")
	case browserSetup:
		if inline || mapped {
			return
		}
		args = append(args, "--setup-browser")
	default:
		return
	}
	if mode == "apply" || mode == browserApplyPrepared || mode == browserApplyClaude {
		a.accountInventory.cancelRead()
		a.cancelOverviewRead()
		a.cancelAccountDetailChecks()
	}
	timeout := 7 * time.Minute
	if mode == "preview" || mode == browserSetup || mode == browserDiscardOrdinary {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	switcher, publish := a.Switcher, a.Publish
	state := &browserRelogin{key: key, mode: mode, scope: scope, inline: inline, guide: guide, switcher: switcher, oneStep: oneStep, cancel: cancel, done: make(chan struct{})}
	if scope == browserGlobalScope {
		if mode == "preview" {
			state.registration = accountRegistration(a.Accounts, row.Tool, row.Name).QuotaGeneration.Time
			state.selection, _ = a.globalSelectionGeneration(row.Tool)
		} else {
			state.registration, state.selection = action.registration, action.selection
		}
	}
	if mode == browserApplyClaude {
		state.uncarried = action.uncarried
	}
	registration, selection := state.registration, state.selection
	a.browserRelogin = state
	a.notifyMenuBarQuotaChanged()
	focus := a.browserReloginFocus(inline)
	if mode != "preview" && !automatic {
		*focus = browserCancelFocus
	}
	go func() {
		request := runner.ReadRequest{
			Binary: switcher.binary, Dir: filepath.Dir(switcher.binary), Args: args,
			BrowserRelogin: mode != "preview", ReviewedChromeProfile: chromeReview,
		}
		switch mode {
		case "apply", browserApplyClaude, browserPrepareOrdinary, "verify":
			request.OnOperationStage = func(stage runner.OperationStage) {
				if !browserReloginAcceptsStage(mode, scope, stage) {
					return
				}
				// Close joins the login on the UI thread. The worker must be
				// able to finish while the UI publication is waiting for it.
				go publish(func() {
					if !a.closed && a.browserRelogin == state && !state.stopping && stage > state.stage {
						state.stage = stage
					}
				})
			}
		}
		raw, err := switcher.run(ctx, request)
		result := decodeBrowserRelogin(row, mode, scope, raw, err)
		result.registration, result.selection = registration, selection
		if result.status == "reloginBrowserClaudeApplied" {
			result.uncarried = state.uncarried
		}
		if mode == browserApplyPrepared {
			result.preparedID = preparedID
		}
		if mode == browserDiscardOrdinary && result.preparedID == "" && result.keepsOrdinaryApproval() {
			result.preparedID = preparedID
			result.approvalExpiresAt = approvalExpiresAt
		}
		result.guide = guide
		result.switcher = switcher
		result.inline = inline
		if !result.profileReviewed {
			result.mapped = result.mapped || mapped
		}
		if ctx.Err() != nil && result.status == "reloginBrowserFailed" {
			result.status = "reloginBrowserStopped"
		}
		close(state.done)
		publish(func() {
			defer cancel()
			if a.closed || a.browserRelogin != state {
				return
			}
			a.browserRelogin = &result
			if result.applyMode() == browserApplyPrepared || result.status == "reloginBrowserApplyUnknown" {
				if a.browserApprovalOutcomes == nil {
					a.browserApprovalOutcomes = make(map[string]*browserRelogin)
				}
				a.browserApprovalOutcomes[key] = &result
			} else if mode == browserApplyPrepared {
				delete(a.browserApprovalOutcomes, key)
			}
			switch {
			case result.applyMode() == browserDiscardOrdinary:
				a.savedOrdinaryCodexApproval = &result
			case mode == browserDiscardOrdinary:
				a.savedOrdinaryCodexApproval = nil
			}
			if mode == "apply" && result.status == "reloginBrowserPrepared" && ctx.Err() == nil &&
				a.Switcher == switcher && a.reloginGuideGeneration == guide {
				a.runBrowserRelogin(row, browserApplyPrepared, scope, true, inline)
				if a.browserRelogin != &result {
					return
				}
			}
			if state.oneStep {
				if ctx.Err() == nil && a.continueOneStep(row, &result) {
					return
				}
				result.oneStepStopped = true
			}
			if a.browserReloginPresented(key, inline) && (inline || a.reloginGuideGeneration == guide) && *focus == browserCancelFocus {
				*focus = browserPrimaryFocus
				if inline && result.status == "reloginBrowserApplyUnknown" {
					*focus = inlineReloginAdvancedFocus
				}
			}
			switch {
			case result.status == "reloginBrowserApplied", result.status == "reloginBrowserClaudeApplied",
				result.status == "reloginBrowserClaudeRenewed", result.status == "reloginGlobalClaudeRenewed":
				a.reconcileBrowserLogin(row, scope)
			case (mode == "apply" || mode == browserApplyPrepared) && result.applyMode() != browserApplyPrepared:
				a.readForeground(true)
				a.readAutomaticRenewal()
			}
		})
	}()
}

// reconcileBrowserLogin refreshes the evidence of the store an Apply changed.
// A global update leaves the shared-config handoff and observation alone.
func (a *App) reconcileBrowserLogin(row Account, scope string) {
	a.cancelOverviewRead()
	a.chatGPTLoginRenewed(row)
	if row.Tool == "claude" && scope == browserSharedScope {
		a.noteClaudeApproved(row)
	}
	if scope == browserGlobalScope {
		a.invalidateOrdinaryClaudeStore()
	} else {
		a.retireReloginApproval(row)
	}
	if scope == browserSharedScope && (row.Tool == "codex" || row.Tool == "claude") {
		for i := range a.Accounts {
			if a.Accounts[i].Tool == row.Tool && a.Accounts[i].Name == row.Name {
				a.Accounts[i].SharedLoginObservation = nil
				a.Accounts[i].managedLogin = codexLoginObservation{}
				break
			}
		}
	}
	// A queued report can still describe the previous login after Apply.
	if a.collectionState == "starting" || a.collectionState == "collecting" {
		a.startCollection(true)
	} else {
		a.readForeground(true)
	}
	a.readAutomaticRenewal()
}

type browserReloginReply struct {
	Version        int    `json:"schema_version"`
	Tool           string `json:"tool"`
	Account        string `json:"account"`
	Scope          string `json:"scope"`
	Status         string `json:"status"`
	Reason         string `json:"reason"`
	Code           string `json:"error_code"`
	Busy           string `json:"occupancy"`
	ApplySupported bool   `json:"apply_supported"`
	ChromeReviewID string `json:"chrome_review_id"`
	PreparedID     string `json:"prepared_id"`
	Method         string `json:"method"`
	Profile        *struct {
		Name             string `json:"alias"`
		Status           string `json:"directory_status"`
		Dedicated        bool   `json:"dedicated"`
		PrepareOnRelogin bool   `json:"prepare_on_relogin"`
		ApprovalPending  bool   `json:"approval_pending"`
	} `json:"chrome_profile"`
	Preservation   string         `json:"preservation_id"`
	LoginDeadline  string         `json:"login_deadline"`
	LoginExpiresAt string         `json:"login_expires_at"`
	ExpiresAt      string         `json:"expires_at"`
	ReloginCommand []string       `json:"relogin_command"`
	OK             jsontext.Value `json:"ok"`
	// SettingsReferenceWritten and BackupID are a Claude Apply's report that it
	// pointed the real user settings at the new login, and that switch's backup.
	SettingsReferenceWritten bool   `json:"user_settings_reference_written"`
	BackupID                 string `json:"backup_id"`
	// Uncarried is a Claude preview's settings the re-login would not carry.
	Uncarried []uncarriedSetting `json:"uncarried_settings"`
	// LoginReplacedInPlace is a Claude Apply's report that the login went into the
	// signed-out store already selected, so open conversations continue.
	LoginReplacedInPlace bool `json:"login_replaced_in_place"`
	// UnverifiedCodexVersion is the running version that a Codex apply was refused for.
	UnverifiedCodexVersion string `json:"unverified_codex_version"`
}

// decodeBrowserRelogin accepts only a report for the requested scope.
// The Codex update routes accept only shared-config.
func decodeBrowserRelogin(row Account, mode, scope string, raw runner.ReadResult, err error) browserRelogin {
	result := browserRelogin{key: row.key(), mode: mode, scope: scope, status: "reloginBrowserFailed"}
	switch mode {
	case "preview":
		result.status = "reloginBrowserPreviewFailed"
	case "apply", browserApplyPrepared:
		result.status = "reloginBrowserApplyUnknown"
	case browserPrepareOrdinary:
		result.status = "reloginOrdinaryCodexPrepareUnconfirmed"
	case browserDiscardOrdinary:
		result.status = "reloginOrdinaryCodexDiscardUnknown"
	case browserSetup:
		result.status = "reloginBrowserSetupFailed"
	}
	if err != nil || len(raw.Stdout) > 16<<10 {
		return result
	}
	var reply browserReloginReply
	if json.Unmarshal(raw.Stdout, &reply) != nil || reply.Version != 1 {
		return result
	}
	if mode == browserSetup {
		switch {
		case raw.ExitCode == 0 && !raw.Warning && reply.Tool == row.Tool && reply.Account == row.Name &&
			reply.Status == "browser_setup_opened" && reply.Scope == "" && reply.Code == "" &&
			reply.Reason == "" && reply.Preservation == "":
			result.status = "reloginBrowserSetupOpened"
		case raw.ExitCode == 10 && reply.Code == "unsafe_refused" && reply.Status == "" &&
			(reply.Tool == "" || reply.Tool == row.Tool) && (reply.Account == "" || reply.Account == row.Name) &&
			reply.Scope == "" && reply.Preservation == "":
			switch reply.Reason {
			case "browser_profile_configured":
				result.status, result.mapped = "reloginBrowserSetupMapped", true
			case "browser_profile_unavailable":
				result.status = "reloginBrowserSetupCheck"
			}
		}
		return result
	}
	if mode == "apply" || mode == browserApplyPrepared {
		if scope != browserSharedScope {
			return result
		}
		return codexBrowserApplyOutcome(row, result, raw.ExitCode, reply)
	}
	if mode == browserPrepareOrdinary || mode == browserDiscardOrdinary {
		if scope != browserGlobalScope {
			return result
		}
		return ordinaryCodexApprovalOutcome(row, result, raw.ExitCode, reply)
	}
	if raw.ExitCode != 0 {
		if mode == browserApplyClaude && (reply.Status != "" ||
			reply.Tool != "" && reply.Tool != row.Tool ||
			reply.Account != "" && reply.Account != row.Name ||
			reply.Scope != "" && reply.Scope != scope) {
			return result
		}
		switch {
		case mode == browserApplyClaude && row.Tool == "claude" && raw.ExitCode == 10 &&
			reply.Code == "unsafe_refused" && reply.Reason == claudeSettingsConflict && reply.Preservation == "":
			result.status = "reloginBrowserClaudeSettingsConflict"
		case mode == browserApplyClaude && scope == browserGlobalScope && row.Tool == "claude" && raw.ExitCode == 10 &&
			reply.Code == "unsafe_refused" && reply.Reason == ordinaryApplyAwaitingTerminal && reply.Preservation == "":
			result.status = "reloginGlobalClaudeTerminalOnly"
		case (mode == "preview" || mode == browserApplyClaude) && scope == browserGlobalScope && row.Tool == "claude" &&
			raw.ExitCode == 10 && reply.Code == "unsafe_refused" && reply.Reason == ordinaryUsesManagedLogin && reply.Preservation == "":
			result.status = "reloginGlobalClaudeOrdinaryUsesManaged"
			result.reloginCommand = claudeReloginCommandLine(row.Name, reply.ReloginCommand)
		case reply.Code == "lock_busy":
			result.status = "reloginBrowserBusy"
		case reply.Reason == "ownership_mismatch":
			result.status = "reloginBrowserWrongAccount"
		case reply.Reason == "ownership_unverified":
			result.status = "reloginBrowserOwnerUnknown"
		case reply.Reason == "browser_profile_changed":
			result.status = "reloginBrowserProfileChanged"
		case reply.Reason == "browser_profile_unavailable":
			result.status = "reloginBrowserProfileUnknown"
		case reply.Reason == "scope_unavailable":
			result.status = "reloginBrowserStoreMissing"
		case reply.Reason == "browser_cleanup_failed":
			result.status = "reloginBrowserCleanupFailed"
		case reply.Reason == "browser_version_unsupported":
			result.status = "reloginBrowserUnsupported"
		}
		return result
	}
	if raw.Warning && mode == "preview" || reply.Tool != row.Tool || reply.Account != row.Name ||
		(mode != "verify" && reply.Scope != scope) {
		return result
	}
	switch mode {
	case "preview":
		if reply.Busy != "in_use" && reply.Busy != "unknown" {
			return result
		}
		result.occupancy = reply.Busy
		cleanPreview := reply.Status == "" && reply.Code == "" && reply.Reason == "" && reply.Preservation == ""
		if cleanPreview && reply.ChromeReviewID != "" {
			if reply.Profile == nil || len(reply.ChromeReviewID) != 64 ||
				strings.Trim(reply.ChromeReviewID, "0123456789abcdef") != "" {
				return result
			}
			result.chromeReview = reply.ChromeReviewID
		}
		result.profileReviewed = cleanPreview
		profilePresent := reply.Profile != nil && reply.Profile.Status == "directory_present"
		// Global Apply supports only a present profile; first enrollment is shared-config.
		result.claudeApplySupported = row.Tool == "claude" && reply.ApplySupported && cleanPreview &&
			(scope != browserGlobalScope || profilePresent)
		if result.claudeApplySupported {
			result.uncarried = reply.Uncarried
		}
		if reply.Profile != nil {
			result.profileReviewed = true
			result.dedicated = reply.Profile.Dedicated && profilePresent
			result.approvalPending = cleanPreview && result.dedicated && result.chromeReview != "" && reply.Profile.ApprovalPending
			result.dedicatedMissing = cleanPreview && reply.Profile.Dedicated && reply.Profile.Status == "directory_missing"
			// Global Claude Apply supports only a present profile; the ordinary
			// Codex approval can enroll the dedicated profile.
			result.prepareOnRelogin = result.dedicatedMissing && reply.Profile.PrepareOnRelogin &&
				(scope != browserGlobalScope || row.Tool == "codex")
			result.mapped = !reply.Profile.Dedicated
			if result.mapped && len(reply.Profile.Name) <= 64 && safeName.MatchString(reply.Profile.Name) {
				result.profile = reply.Profile.Name
			}
		}
		switch {
		case result.mapped && !profilePresent:
			result.status = "reloginBrowserMappedFolder"
		case row.Tool == "claude" && reply.Reason == claudeSettingsConflict && !reply.ApplySupported &&
			reply.Status == "" && reply.Code == "" && reply.Preservation == "":
			result.status = "reloginBrowserClaudeSettingsConflict"
		case result.claudeSessionsBlock():
			result.status = "reloginBrowserClaudeInUse"
		case cleanPreview && (profilePresent || result.prepareOnRelogin) && result.chromeReview == "":
			result.status = "reloginBrowserReviewUnavailable"
		case result.dedicatedMissing:
			result.status = "reloginBrowserProfileMissing"
		case row.Tool == "claude":
			result.status = "reloginBrowserClaudeReady"
		case !result.dedicated && result.profile == "":
			result.status = "reloginBrowserProfileUnknown"
		case reply.Busy == "in_use":
			result.status = "reloginBrowserReadyInUse"
		default:
			result.status = "reloginBrowserReady"
		}
	case browserApplyClaude:
		if row.Tool == "claude" && reply.Status == "applied" &&
			reply.Code == "" && reply.Reason == "" && reply.Preservation == "" {
			result.status = "reloginBrowserClaudeApplied"
			if scope == browserGlobalScope {
				globalClaudeDeadline(&result, reply)
			} else if reply.SettingsReferenceWritten {
				result.settingsReferenceWritten = true
				if backupIDPattern.MatchString(reply.BackupID) {
					result.backupID = reply.BackupID
				}
			}
			if scope == browserSharedScope && reply.LoginReplacedInPlace {
				result.status = "reloginBrowserClaudeRenewed"
			}
		}
	case "verify":
		if reply.Status == "verified" && row.Tool == "claude" {
			result.status = "reloginBrowserClaudeVerified"
		} else if reply.Status == "verified" {
			result.status = "reloginBrowserVerified"
		} else if reply.Status == "email_matched" && row.Tool == "claude" {
			result.status = "reloginBrowserEmail"
		}
	}
	return result
}

// keepsOrdinaryApproval reports a discard that may have left the saved
// approval, so its ID stays available for an explicit retry.
func (r *browserRelogin) keepsOrdinaryApproval() bool {
	return r.status == "reloginOrdinaryCodexDiscardUnknown" || r.status == "reloginOrdinaryCodexDiscardBusy"
}

// ordinaryCodexApprovalOutcome accepts only a report for the ordinary Codex
// login. An unusable prepare result may have saved an approval without an ID,
// and a discard that did not confirm removal keeps the approval's ID.
func ordinaryCodexApprovalOutcome(row Account, result browserRelogin, exit int, reply browserReloginReply) browserRelogin {
	if row.Tool != "codex" {
		return result
	}
	wantOK := jsontext.KindFalse
	if exit == 0 {
		wantOK = jsontext.KindTrue
	}
	if reply.OK != nil && reply.OK.Kind() != wantOK {
		return result
	}
	prepare := result.mode == browserPrepareOrdinary
	if exit == 0 {
		if reply.Tool != row.Tool || reply.Account != row.Name || reply.Scope != browserGlobalScope ||
			reply.Code != "" || reply.Reason != "" || reply.Preservation != "" {
			return result
		}
		switch {
		case prepare && reply.Status == "prepared" && len(reply.PreparedID) == 32 &&
			strings.Trim(reply.PreparedID, "0123456789abcdef") == "":
			// A CLI without the deadline leaves the generic lifetime note; a
			// deadline that cannot be read makes the receipt unusable.
			if reply.ExpiresAt != "" {
				at, err := time.Parse(time.RFC3339, reply.ExpiresAt)
				if err != nil || at.IsZero() {
					return result
				}
				result.approvalExpiresAt = at
			}
			result.status, result.preparedID = "reloginOrdinaryCodexPrepared", reply.PreparedID
		case !prepare && reply.Status == "discarded" && reply.PreparedID == "":
			result.status = "reloginOrdinaryCodexDiscarded"
		}
		return result
	}
	// CLI error envelopes can omit the target. Supplied target fields must match.
	if reply.Status != "" || reply.Tool != "" && reply.Tool != row.Tool || reply.Account != "" && reply.Account != row.Name ||
		reply.Scope != "" && reply.Scope != browserGlobalScope || reply.Preservation != "" || reply.PreparedID != "" {
		return result
	}
	switch {
	case exit == 4 && reply.Code == "lock_busy":
		result.status = "reloginOrdinaryCodexBusy"
		if !prepare {
			result.status = "reloginOrdinaryCodexDiscardBusy"
		}
	case !prepare && reply.Reason == "prepared_login_unavailable" && exit == 7 && reply.Code == "not_found":
		result.status = "reloginOrdinaryCodexDiscardMissing"
	case !prepare && reply.Reason == "prepared_login_changed" && exit == 10 && reply.Code == "unsafe_refused":
		result.status = "reloginOrdinaryCodexDiscardChanged"
	case !prepare:
		// Any other discard failure may have left the approval.
	case exit == 130 && reply.Code == "cancelled":
		// The CLI reports a write it attempted as unconfirmed instead.
		result.status = "reloginBrowserStopped"
	case exit == 10 && reply.Code == "unsafe_refused":
		switch reply.Reason {
		case "ownership_mismatch":
			result.status = "reloginBrowserWrongAccount"
		case "ownership_unverified":
			result.status = "reloginBrowserOwnerUnknown"
		case "browser_profile_unavailable":
			result.status = "reloginBrowserProfileUnknown"
		case "browser_profile_changed", "prepared_login_unavailable":
			result.status = "reloginBrowserProfileChanged"
		case "browser_verification_failed":
			result.status = "reloginBrowserFailed"
		case "browser_cleanup_failed":
			result.status = "reloginBrowserCleanupFailed"
		}
	}
	return result
}

func codexBrowserApplyOutcome(row Account, result browserRelogin, exit int, reply browserReloginReply) browserRelogin {
	if row.Tool != "codex" {
		return result
	}
	wantOK := jsontext.KindFalse
	if exit == 0 {
		wantOK = jsontext.KindTrue
	}
	if reply.OK != nil && reply.OK.Kind() != wantOK {
		return result
	}
	savedOnly := result.mode == browserApplyPrepared
	validReceipt := len(reply.Preservation) == 32 && strings.Trim(reply.Preservation, "0123456789abcdef") == ""
	if exit == 0 {
		if reply.Tool != row.Tool || reply.Account != row.Name || reply.Scope != browserSharedScope ||
			reply.Code != "" || reply.Reason != "" || reply.Preservation != "" && !validReceipt {
			return result
		}
		switch {
		case !savedOnly && reply.Status == "prepared" && reply.Preservation == "" &&
			len(reply.PreparedID) == 32 && strings.Trim(reply.PreparedID, "0123456789abcdef") == "":
			result.status, result.preparedID = "reloginBrowserPrepared", reply.PreparedID
		case reply.PreparedID == "" && (reply.Status == "applied" || !savedOnly && reply.Status == ""):
			result.status, result.preservation = "reloginBrowserApplied", reply.Preservation
			result.runningServer = reply.Status == "applied" && reply.Method == "app_server_reauth"
		}
		return result
	}
	// CLI error envelopes can omit the target. Supplied target fields must match.
	if reply.Status != "" || reply.Tool != "" && reply.Tool != row.Tool ||
		reply.Account != "" && reply.Account != row.Name || reply.Scope != "" && reply.Scope != browserSharedScope ||
		reply.Preservation != "" && !validReceipt {
		return result
	}
	switch {
	case exit == 130 && reply.Code == "cancelled" && reply.Reason == "prepared_login_retryable":
		// Preservation may already have completed before cancellation.
		result.status = "reloginBrowserSavedMissing"
		if savedOnly {
			result.status = "reloginBrowserSavedInterrupted"
		}
	case exit == 9 && reply.Code == "secret_store" && reply.Reason == "prepared_login_retryable" && reply.Preservation == "":
		result.status = "reloginBrowserSavedMissing"
		if savedOnly {
			result.status = "reloginBrowserSavedReadFailed"
		}
	case reply.Reason == "prepared_login_unavailable" &&
		(exit == 7 && reply.Code == "not_found" && reply.Preservation == "" || exit == 10 && reply.Code == "unsafe_refused"):
		result.status = "reloginBrowserSavedMissing"
	case exit == 4 && reply.Code == "lock_busy" && (reply.Reason == "" || reply.Reason == "scope_unavailable"):
		result.status = "reloginBrowserUpdateBusy"
		if savedOnly {
			result.status = "reloginBrowserSavedBusy"
			if codexVersionPattern.MatchString(reply.UnverifiedCodexVersion) {
				result.status, result.codexVersion = "reloginBrowserSavedVersion", reply.UnverifiedCodexVersion
			}
		}
	case exit == 5 && reply.Code == "unsupported" && reply.Reason == "" && reply.Preservation == "":
		result.status = "reloginBrowserFailed"
		if savedOnly {
			result.status = "reloginBrowserApplyLimited"
		}
	case exit == 9 && reply.Code == "secret_store",
		exit == 3 && reply.Code == "auth_missing" && (reply.Reason == "managed_reauth_unconfirmed" || reply.Reason == "managed_refresh_unconfirmed"):
		result.preservation = reply.Preservation
	case exit == 10 && reply.Code == "unsafe_refused" && reply.Reason == "scope_unavailable":
		if savedOnly {
			// A running server can report a target change after consuming approval.
			result.preservation = reply.Preservation
		} else {
			result.status = "reloginBrowserStoreMissing"
		}
	case !savedOnly && exit == 7 && reply.Code == "not_found" && reply.Reason == "scope_unavailable" && reply.Preservation == "":
		result.status = "reloginBrowserStoreMissing"
	case exit == 10 && reply.Code == "unsafe_refused" && reply.Reason == "browser_profile_changed":
		result.status, result.preservation = "reloginBrowserProfileChanged", reply.Preservation
	case !savedOnly && exit == 10 && reply.Code == "unsafe_refused" && reply.Preservation == "":
		switch reply.Reason {
		case "ownership_mismatch":
			result.status = "reloginBrowserWrongAccount"
		case "ownership_unverified":
			result.status = "reloginBrowserOwnerUnknown"
		case "browser_profile_unavailable":
			result.status = "reloginBrowserProfileUnknown"
		case "browser_verification_failed":
			result.status = "reloginBrowserFailed"
		case "browser_cleanup_failed":
			result.status = "reloginBrowserCleanupFailed"
		}
	}
	return result
}

// browserReloginAcceptsStage keeps each route to its own progress bytes: the
// global Claude update cannot observe Chrome, and the managed routes have no
// ordinary login.
func browserReloginAcceptsStage(mode, scope string, stage runner.OperationStage) bool {
	switch {
	case mode == browserApplyClaude && scope == browserGlobalScope:
		return stage == runner.OperationClaudeLoginRunning || stage == runner.OperationClaudeLoginReturned
	case mode == "apply" || mode == browserApplyClaude || mode == browserPrepareOrdinary || mode == "verify":
		return stage == runner.OperationChromeApprovalPending || stage == runner.OperationChromeApprovalFinished
	}
	return false
}

func (a *App) browserReloginHeader(c *ui.Context) {
	action := a.browserRelogin
	if action == nil || action.mode == "preview" || a.browserReloginFor(action.key, action.reviewedScope()) != action {
		return
	}
	if action.cancel != nil {
		ui.Text(c, action.key).Bold()
		a.browserReloginPendingView(c, action, &a.managementFocusTarget)
	} else if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+action.key {
		ui.Text(c, action.key+a.separator()+a.browserReloginOutcomeText(action, action.reviewedScope())).Role(ui.RoleStatus)
	}
}

func (a *App) browserReloginPendingView(c *ui.Context, action *browserRelogin, focus *string) {
	key := "reloginBrowserCheckingTemporary"
	if action.stopping {
		key = "reloginBrowserStopping"
	} else if action.stage == runner.OperationChromeApprovalPending {
		key = "reloginBrowserWaiting"
	} else if action.stage == runner.OperationClaudeLoginRunning {
		key = "reloginGlobalClaudeSigningIn"
	} else if action.stage == runner.OperationClaudeLoginReturned {
		key = "reloginGlobalClaudeCheckingLogin"
	} else if action.mode == browserSetup {
		key = "reloginBrowserOpeningSetup"
	} else if action.mode == browserPrepareOrdinary {
		key = "reloginOrdinaryCodexSaving"
	} else if action.mode == browserDiscardOrdinary {
		key = "reloginOrdinaryCodexDiscarding"
	} else if action.mode == "apply" || action.mode == browserApplyClaude {
		key = "reloginBrowserUpdating"
	} else if action.mode == browserApplyPrepared {
		key = "reloginBrowserApplyingSaved"
	}
	ui.Text(c, a.reloginScopeText(action.tool(), action.reviewedScope(), key)).Role(ui.RoleStatus)
	a.uncarriedSettingsView(c, action)
	cancelKey := "reloginBrowserCancel"
	if action.mode == browserSetup {
		cancelKey = "reloginBrowserCancelSetup"
	}
	actionButton(c.Key(browserCancelFocus), "close", a.text(cancelKey), true).AlignSelf(ui.Start).
		FocusBind(focus, browserCancelFocus).HandleInput(ignoreRepeatedActivation).
		Disabled(action.stopping).OnClick(func() {
		if a.browserRelogin != action || action.stopping {
			return
		}
		action.stopping = true
		action.cancel()
	})
}

// ordinaryCodexReloginCommand logs the active global Codex account in again,
// outside a bound directory (docs/CLI.md § kae relogin). It takes no account:
// naming one selects the managed shared-config login instead.
const ordinaryCodexReloginCommand = "kae relogin codex"

const ordinaryCodexCopyFocus = "copy-ordinary-codex-relogin"

// claudeReloginCheckCommand is the read-only preview of row's re-login in scope,
// whose text output names each settings conflict and its fix.
func claudeReloginCheckCommand(row Account, scope string) string {
	return "kae relogin claude " + row.Name + " --scope " + scope + " --dry-run"
}

func ordinaryCodexDiscardCommand(row Account) string {
	return "kae relogin codex " + row.Name + " --scope global --browser-login discard"
}

// ordinaryCodexApprovalView shows a saved ordinary Codex approval, which this
// version cannot apply, so its only action is an explicit discard of this
// approval's ID; focus stays on the status so a key press cannot discard it.
func (a *App) ordinaryCodexApprovalView(c *ui.Context, row Account, action *browserRelogin, focus *string) {
	t := c.Theme()
	ui.Text(c.Key(browserPrimaryFocus), a.text(action.status)).FillWidth().Role(ui.RoleStatus).Focusable().
		FocusBind(focus, browserPrimaryFocus)
	if action.status != "reloginOrdinaryCodexPrepared" {
		ui.Text(c, a.text("reloginOrdinaryCodexPrepared")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	timedTextBy(c, func(form timeForm) string {
		if action.approvalExpiresAt.IsZero() {
			return a.text("reloginOrdinaryCodexPendingNote")
		}
		return fmt.Sprintf(a.text("reloginOrdinaryCodexPendingUntil"), minuteTime(action.approvalExpiresAt, form))
	}).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	actionButton(c.Key("relogin-ordinary-discard"), "close", a.text("reloginOrdinaryCodexDiscard"), true).AlignSelf(ui.Start).
		HandleInput(ignoreRepeatedActivation).Disabled(a.collectionBusy || a.mutationRunning()).
		OnClick(func() { a.runBrowserRelogin(row, browserDiscardOrdinary, browserGlobalScope, false, true) })
}

// browserReloginOutcomeText is a finished action's status, with the Codex version
// in the one that is about it.
func (a *App) browserReloginOutcomeText(action *browserRelogin, scope string) string {
	text := a.reloginScopeText(action.tool(), scope, action.status)
	if action.status == "reloginBrowserSavedVersion" {
		return fmt.Sprintf(text, action.codexVersion)
	}
	return text
}

// browserReloginStatus shows a finished action's outcome; the deadline
// readback stays in its tooltip.
func (a *App) browserReloginStatus(c *ui.Context, action *browserRelogin, scope string) {
	status := ui.Text(c, a.browserReloginOutcomeText(action, scope)).FillWidth().TextColor(c.Theme().TextMuted).Role(ui.RoleStatus)
	if detail := a.globalClaudeDeadlineDetail(action); detail != "" {
		status.Description(detail).Tooltip(detail)
	}
}

func (a *App) browserReloginView(c *ui.Context, row Account, inline bool) {
	t := c.Theme()
	focus := a.browserReloginFocus(inline)
	scope := a.browserReloginScope(row, inline)
	if notice := claudeSharedConfigNotice(row, scope); notice != "" {
		var backup string
		if done := a.browserReloginFor(row.key(), scope); done != nil && done.settingsReferenceWritten &&
			(done.status == "reloginBrowserClaudeApplied" || done.status == "reloginBrowserClaudeRenewed") {
			notice = "reloginClaudeSharedConfigOrdinaryMoved"
			if done.backupID != "" {
				backup = fmt.Sprintf(a.text("reloginClaudeSettingsBackup"), done.backupID)
			}
		}
		text := ui.Text(c, a.text(notice)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		if backup != "" {
			text.Description(backup).Tooltip(backup)
		}
	}
	if previous := a.browserRelogin; previous != nil && previous.key == row.key() && previous.reviewedScope() != scope &&
		inline && previous.mode != "preview" && previous.cancel == nil && previous.inline && previous.guide == a.reloginGuideGeneration &&
		a.browserReloginFor(row.key(), previous.reviewedScope()) == previous {
		// A managed handoff that arrived during a global update takes the next
		// action; the panel still reports the update's own outcome.
		a.browserReloginStatus(c, previous, previous.reviewedScope())
	}
	action := a.browserReloginFor(row.key(), scope)
	if action != nil && (action.mode == "preview" || action.status == "reloginBrowserSetupMapped") &&
		!a.browserReloginReviewCurrent(action, inline) {
		action = nil
	}
	applyMode := a.browserReloginApplyMode(row, inline)
	ordinaryCodex := row.Tool == "codex" && scope == browserGlobalScope
	if ordinaryCodex && (action == nil || action.cancel == nil || action.mode == "preview") {
		a.commandCardView(c.Key("ordinary-codex-terminal"), commandCard{
			heading: a.text("reloginOrdinaryCodexTerminal"), hint: a.text("reloginOrdinaryCodexTerminalHint"),
			command: ordinaryCodexReloginCommand, primary: true, focus: focus, focusKey: ordinaryCodexCopyFocus,
		})
		if applyMode == "" {
			// Before any approval: the reviewed and saved states say it themselves.
			ui.Text(c, a.text("reloginOrdinaryCodexSaveOnly")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	}
	label, mode := "reloginBrowserReview", "preview"
	needsSetup := false
	if action != nil {
		if action.cancel != nil {
			if action.mode == "preview" {
				ui.Text(c.Key(browserPrimaryFocus), a.text("reloginBrowserChecking")).Role(ui.RoleStatus).Focusable().
					FocusBind(focus, browserPrimaryFocus)
			} else if inline {
				a.browserReloginPendingView(c, action, focus)
			}
			return
		}
		if applyMode == browserDiscardOrdinary {
			a.ordinaryCodexApprovalView(c, row, action, focus)
			return
		}
		a.browserReloginStatus(c, action, scope)
		if action.oneStepStopped {
			key := "reloginOneStepStopped"
			if applyMode == browserApplyClaude {
				key = "reloginOneStepStoppedContinue"
			}
			ui.Text(c, a.text(key)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if action.mode == "preview" {
			label = "reloginBrowserReviewAgain"
			needsSetup = action.dedicatedMissing && applyMode == ""
			if !action.dedicated && !action.dedicatedMissing && action.profile == "" &&
				action.status != "reloginBrowserProfileUnknown" && action.status != "reloginBrowserMappedFolder" {
				ui.Text(c, a.text("reloginBrowserProfileUnknown")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		} else if action.status == "reloginBrowserStopped" || action.status == "reloginBrowserSavedMissing" || action.status == "reloginBrowserProfileChanged" ||
			action.status == "reloginOrdinaryCodexPrepareUnconfirmed" || action.status == "reloginOrdinaryCodexDiscardChanged" {
			label = "reloginBrowserReviewAgain"
		}
		switch action.status {
		case "reloginBrowserReady", "reloginBrowserReadyInUse", "reloginBrowserClaudeReady", "reloginBrowserClaudeInUse", "reloginBrowserMappedFolder":
			if action.dedicated {
				ui.Text(c, a.text("reloginBrowserDedicated")).FillWidth()
			} else if action.profile != "" {
				ui.Text(c, fmt.Sprintf(a.text("reloginBrowserProfileReviewed"), action.profile)).FillWidth()
			}
		}
		switch action.status {
		case "reloginBrowserReady", "reloginBrowserReadyInUse":
			ui.Text(c, a.reloginScopeText(row.Tool, scope, "reloginBrowserBeforeApply")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		case "reloginOrdinaryCodexPrepareUnconfirmed":
			// Only the user can tell whether a saved approval without an ID is theirs.
			ui.Text(c, ordinaryCodexDiscardCommand(row)).FillWidth().FontSize(t.Rem(.8)).Selectable()
		case "reloginBrowserClaudeSettingsConflict":
			a.commandCardView(c.Key("relogin-settings-conflict"), commandCard{
				hint: a.text("reloginClaudeSettingsConflictHint"), command: claudeReloginCheckCommand(row, scope),
			})
		case "reloginBrowserClaudeReady":
			if applyMode == browserApplyClaude {
				ui.Text(c, a.reloginScopeText(row.Tool, scope, "reloginBrowserClaudeBeforeApply")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			} else if scope == browserGlobalScope || action.dedicated || action.profile != "" {
				ui.Text(c, a.reloginScopeText(row.Tool, scope, "reloginBrowserClaudePreviewOnly")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		}
		if applyMode == browserApplyClaude || action.status == "reloginBrowserClaudeApplied" {
			a.uncarriedSettingsView(c, action)
		}
		if action.status == "reloginBrowserApplied" && action.runningServer {
			ui.Text(c, a.text("reloginBrowserRunningServer")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if action.status != "reloginBrowserClaudeSettingsConflict" && action.claudeSessionsBlock() {
			ui.Text(c, a.reloginScopeText(row.Tool, scope, "reloginBrowserClaudeCloseSessions")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if action.preservation != "" {
			ui.Text(c, "kae preservation restore "+action.preservation).FillWidth().FontSize(t.Rem(.8))
		}
		if action.status == "reloginBrowserApplyUnknown" {
			return
		}
	}
	switch applyMode {
	case "apply":
		label, mode = "reloginBrowserStart", applyMode
		if action != nil && action.approvalPending {
			label = "reloginBrowserContinueChrome"
		}
	case browserApplyClaude:
		label, mode = "reloginBrowserContinueChrome", applyMode
	case browserApplyPrepared:
		label, mode = "reloginBrowserApplySaved", applyMode
	case browserPrepareOrdinary:
		label, mode = "reloginOrdinaryCodexSave", applyMode
	}
	busy := a.collectionBusy || a.mutationRunning()
	var button ui.Element
	if ordinaryCodex {
		// The terminal command above is what renews this login now.
		button = actionButton(c.Key(browserPrimaryFocus), "key", a.text(label), true)
	} else {
		button = ui.PrimaryButton(c.Key(browserPrimaryFocus), a.text(label))
	}
	button.AlignSelf(ui.Start).
		FocusBind(focus, browserPrimaryFocus).
		HandleInput(ignoreRepeatedActivation).Disabled(busy).
		OnClick(func() { a.runBrowserRelogin(row, mode, scope, false, inline) })
	if inline {
		return
	}
	setupAvailable := applyMode != browserApplyPrepared && (action == nil || action.guide != a.reloginGuideGeneration || !action.mapped)
	setup := func() {
		actionButton(c.Key("relogin-browser-setup"), "settings", a.text("reloginBrowserSetup"), true).AlignSelf(ui.Start).
			Disabled(busy).OnClick(func() { a.startBrowserRelogin(row, browserSetup) })
	}
	if setupAvailable && needsSetup {
		setup()
	}
	verifyAvailable := applyMode != browserApplyPrepared && (action == nil || !action.dedicatedMissing)
	copyGlobal := a.canCopyClaudeRelogin(row) && !a.ordinaryClaudeReloginDue(row)
	if !verifyAvailable && !setupAvailable && !copyGlobal {
		return
	}
	a.sessionDisclosure(c, "management-relogin-options", a.text("reloginBrowserOptions"), &a.managementReloginOptionsOpen)
	if !a.managementReloginOptionsOpen {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		if verifyAvailable {
			actionButton(c, "check", a.text("reloginBrowserVerify"), true).
				Description(a.text("reloginBrowserVerifyHint")).Disabled(busy).
				OnClick(func() { a.startBrowserRelogin(row, "verify") })
		}
		if setupAvailable && !needsSetup {
			setup()
		}
	})
	a.chromeMappingView(c, row)
	if copyGlobal {
		a.claudeTerminalReloginView(c, row, false)
	}
}
