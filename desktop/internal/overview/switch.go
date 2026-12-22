package overview

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// Switcher delegates global account changes to the CLI's explicit use modes.
type Switcher struct {
	binary string
	run    runner.SwitchRun
}

type switchMode string

// The CLI's refusals of a Claude switch before any write that the account's re-login
// clears: it has no managed login, or the one it has signs in as another account or
// as none kae could read. Each is shown as a stopped switch in every run.
const (
	switchManagedLoginRequired = "managed_login_required"
	switchOwnershipMismatch    = "ownership_mismatch"
	switchOwnershipUnverified  = "ownership_unverified"
)

func isSwitchReloginRefusal(code string) bool {
	return code == switchManagedLoginRequired || code == switchOwnershipMismatch || code == switchOwnershipUnverified
}

// switchIdentityUnrecorded is the app's code for a report without the account's
// relogin_command that is ownership_unverified or carries a recapture: the saved
// account records no identity, and a re-login would stop at the same check
// (docs/CLI.md § kae use Semantics).
const switchIdentityUnrecorded = "identity_unrecorded"

// switchLoginUnverified is the CLI's refusal of a Claude switch before any write
// because it could not read the account's saved identity now. Another try can pass.
const switchLoginUnverified = "login_unverified"

const (
	switchShared   switchMode = ""
	switchIsolated switchMode = "isolated"
)

type switchTarget struct {
	Tool, Account string
	Mode          switchMode
	Restart       bool
	KeepDesktop   bool
}
type switchAction struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Pointer string `json:"pointer"`
}
type switchResident struct {
	Kind     string `json:"kind"`
	Observed string `json:"observed"`
	Outcome  string `json:"outcome"`
	// Terminals is the session item's counts when the CLI observed them.
	Terminals *switchTerminals `json:"terminals"`
}

// switchTerminals counts the open Codex terminals a shared switch does not move.
type switchTerminals struct {
	Staying  int `json:"staying"`
	OwnLogin int `json:"own_login"`
	Unknown  int `json:"unknown"`
}

// valid accepts no counts, and counts on the session item only.
func (n *switchTerminals) valid(kind string) bool {
	return n == nil || kind == "session" && n.Staying >= 0 && n.OwnLogin >= 0 && n.Unknown >= 0
}

type switchOutcome struct {
	Target                               switchTarget
	Preview, Confirmed, Applied, Warning bool
	Actions                              []switchAction
	Residents                            []switchResident
	SessionAdoption                      string // "", unverified, pending or unknown (applied shared switch)
	AccountChoice                        *switchAccountChoice
	ErrorCode                            string
	LiveState                            string // what a failed shared switch left: unchanged, restored, or "" when the CLI cannot tell
	ReloginCommand                       string // the CLI's command for isSwitchReloginRefusal, "" when it names none
	Recapture                            switchRecapture
	Fragment, Home                       string
}

// switchRecapture is the CLI's recapture for switchIdentityUnrecorded: the login that
// saves the account again, after a switch to another account with SwitchFirst.
// Command is "" when the CLI names none the app knows, as one before recapture.
// ThenRelogin: the account has no managed login either, so its re-login follows.
type switchRecapture struct {
	Command     string
	SwitchFirst bool
	ThenRelogin bool
}

func NewSwitcher(binary string, run runner.SwitchRun) (*Switcher, error) {
	if !absolutePath(binary) || run == nil {
		return nil, runner.ErrSwitch
	}
	return &Switcher{binary: binary, run: run}, nil
}

// The CLI separates hyphen-leading tokens as flags, not account positionals.
func (target switchTarget) eligible() bool {
	return (target.Mode == switchShared || target.Mode == switchIsolated) &&
		(target.Mode != switchIsolated || (target.Account != "." && target.Account != "..")) &&
		(target.Tool == "claude" || target.Tool == "codex") && len(target.Account) <= 64 && safeName.MatchString(target.Account) && !strings.HasPrefix(target.Account, "-")
}

func (target switchTarget) managedRestart() bool {
	return target.Mode == switchShared && target.Tool == "codex"
}

func (s *Switcher) execute(ctx context.Context, target switchTarget, preview bool) switchOutcome {
	step := switchApplyStep
	if preview {
		step = switchPreviewStep
	}
	return s.executeWithStages(ctx, target, step, nil, nil)
}

// switchStep is what one CLI run does: the preview, the switch, or the switch
// with --force after a review that showed the conversations it may stop.
type switchStep int

const (
	switchPreviewStep switchStep = iota
	switchApplyStep
	switchForcedStep
)

// executeWithStages runs one step, reporting the CLI's stages to onStage. A
// close of interrupt interrupts the CLI, which ends only its turn wait.
func (s *Switcher) executeWithStages(ctx context.Context, target switchTarget, step switchStep, onStage func(runner.OperationStage), interrupt <-chan struct{}) switchOutcome {
	preview := step == switchPreviewStep
	if !target.eligible() {
		return switchOutcome{Target: target, Preview: preview}
	}
	if target.Mode == switchIsolated {
		return s.executeIsolated(ctx, target, preview)
	}
	target.Restart = target.Restart && target.managedRestart()
	result := switchOutcome{Target: target, Preview: preview}
	args := []string{"use", "-s", "--json"}
	if preview {
		args = append(args, "--dry-run")
	}
	switch {
	case !target.Restart:
		args = append(args, "--no-restart")
	case !target.KeepDesktop:
		args = append(args, "--yes")
	}
	if step == switchForcedStep && target.Tool == "claude" {
		args = append(args, "--force")
	}
	args = append(args, target.Tool, target.Account)
	raw, err := s.run(ctx, runner.ReadRequest{
		Binary:              s.binary,
		Dir:                 filepath.Dir(s.binary),
		Args:                args,
		CaptureQuotaHandoff: !preview && target.Tool == "codex",
		OnOperationStage:    onStage,
		Interrupt:           interrupt,
	})
	result.Warning = raw.Warning
	if err != nil || ctx.Err() != nil || len(raw.Stdout) > 1<<20 {
		return result
	}
	var report struct {
		Schema  int             `json:"schema_version"`
		OK      *bool           `json:"ok"`
		DryRun  *bool           `json:"dry_run"`
		Profile json.RawMessage `json:"profile"`
		switchRefusal
		Results []struct {
			Tool            string               `json:"tool"`
			Account         string               `json:"account"`
			Driver          string               `json:"driver"`
			Applied         *bool                `json:"applied"`
			SessionAdoption string               `json:"session_adoption"`
			Actions         []switchAction       `json:"actions"`
			Warnings        []string             `json:"warnings"`
			Residents       []switchResident     `json:"residents"`
			AccountChoice   *switchAccountChoice `json:"account_choice"`
		} `json:"results"`
	}
	if json.Unmarshal(raw.Stdout, &report) != nil || report.Schema != 1 || report.OK == nil {
		return result
	}
	if raw.ExitCode != 0 {
		if !*report.OK {
			result.refuse(raw.ExitCode, report.switchRefusal)
		}
		return result
	}
	if !*report.OK || report.DryRun == nil || *report.DryRun != preview || !bytes.Equal(bytes.TrimSpace(report.Profile), []byte("null")) || len(report.Results) != 1 {
		return result
	}
	row := report.Results[0]
	if row.Tool != target.Tool || row.Account != target.Account || row.Applied == nil || *row.Applied == preview || row.Actions == nil || row.Warnings == nil || row.Residents == nil || !row.AccountChoice.valid() || !slices.Contains(map[string][]string{"claude": {"claude-file-patch", "claude-keychain-patch"}, "codex": {"codex-auth-json", "codex-keyring"}}[target.Tool], row.Driver) {
		return result
	}
	for _, action := range row.Actions {
		if !slices.Contains([]string{"json-pointer", "file", "keychain"}, action.Kind) || !safeSwitchText(action.Target) || (action.Pointer != "" && (!strings.HasPrefix(action.Pointer, "/") || !safeSwitchText(action.Pointer))) {
			return result
		}
	}
	for _, resident := range row.Residents {
		if !slices.Contains([]string{"daemon", "desktop_app", "session"}, resident.Kind) || !slices.Contains([]string{"absent", "matches", "differs", "unknown", "present", "running"}, resident.Observed) || !slices.Contains([]string{"none", "planned", "restarted", "restart_unverified", "restart_failed", "restart_pending", "opted_out", "warned", "declined", "relaunched", "relaunch_failed", "quit_timeout", "quit_denied", "quit_failed"}, resident.Outcome) || !resident.Terminals.valid(resident.Kind) {
			return result
		}
	}
	result.Confirmed = true
	result.Applied = *row.Applied
	result.SessionAdoption = reportedSessionAdoption(result.Applied, row.SessionAdoption)
	result.Warning = result.Warning || len(row.Warnings) > 0
	result.Actions = row.Actions
	result.Residents = row.Residents
	result.AccountChoice = row.AccountChoice
	raw.ConfirmQuotaHandoff()
	return result
}

// switchRefusal is what a failed switch report says of its reason, in either mode.
type switchRefusal struct {
	ErrorCode string   `json:"error_code"`
	Reason    string   `json:"reason"`
	LiveState string   `json:"live_state"`
	Relogin   []string `json:"relogin_command"`
	Recapture struct {
		Command     []string `json:"command"`
		SwitchFirst bool     `json:"switch_first"`
	} `json:"recapture"`
}

// recapture is the report's recapture for account when its command is exactly one
// the CLI names there (docs/CLI.md § Output Rules).
func (report switchRefusal) recapture(account string) switchRecapture {
	command := report.Recapture.Command
	for _, known := range [][]string{
		{"kae", "add", "claude", account},
		{"kae", "add", "--restore", "claude", account},
		{"kae", "relogin", "claude"},
	} {
		if slices.Equal(command, known) {
			return switchRecapture{Command: strings.Join(command, " "), SwitchFirst: report.Recapture.SwitchFirst}
		}
	}
	return switchRecapture{}
}

// refuse records a failed report's reason. A typed refusal is shown as a stopped
// switch: the codex turn wait only for a run that may restart, and the claude
// reasons always.
func (result *switchOutcome) refuse(exit int, report switchRefusal) {
	result.ErrorCode = switchErrorCode(report.ErrorCode)
	if !result.Preview && result.Target.Mode == switchShared && slices.Contains([]string{"unchanged", "restored"}, report.LiveState) {
		result.LiveState = report.LiveState
	}
	if exit != 10 || result.ErrorCode != "unsafe_refused" {
		return
	}
	relogin := result.Target.Tool == "claude" && isSwitchReloginRefusal(report.Reason)
	if relogin || result.Target.Tool == "claude" && report.Reason == switchLoginUnverified || report.Reason == switchClaudeAccountChoice || isCodexTurnRefusal(report.Reason) && result.Target.Restart && !result.Preview {
		result.ErrorCode = report.Reason
	}
	if relogin {
		result.ReloginCommand = claudeReloginCommandLine(result.Target.Account, report.Relogin)
		if result.ReloginCommand == "" && (report.Reason == switchOwnershipUnverified || len(report.Recapture.Command) > 0) {
			result.ErrorCode = switchIdentityUnrecorded
			result.Recapture = report.recapture(result.Target.Account)
			result.Recapture.ThenRelogin = report.Reason == switchManagedLoginRequired
		}
	}
}

// reportedSessionAdoption keeps the three values a switch report can carry. A
// value this version does not know is shown as not verified, never as adopted.
func reportedSessionAdoption(applied bool, value string) string {
	switch {
	case !applied || value == "":
		return ""
	case value == adoptionPending || value == adoptionUnknown:
		return value
	}
	return adoptionUnverified
}

// switchTurnWaitCanceled is the CLI's reason for a switch whose Codex turn wait
// was interrupted.
const switchTurnWaitCanceled = "codex_turn_wait_canceled"

// codexTurnRefusalHints maps each CLI reason for stopping a restarting Codex
// switch at its turn check, before any write, to the next step the result adds
// to it ("" for none).
var codexTurnRefusalHints = map[string]string{
	"codex_turn_wait_timeout":       "switchTurnRetryLater",
	"codex_turn_started":            "switchTurnRetryLater",
	"codex_turn_status_unavailable": "switchTurnRetryUnverified",
	switchTurnWaitCanceled:          "",
}

func isCodexTurnRefusal(code string) bool {
	_, ok := codexTurnRefusalHints[code]
	return ok
}

func switchRefusalLabel(code string) string {
	if isCodexTurnRefusal(code) || isSwitchReloginRefusal(code) || code == switchIdentityUnrecorded || code == switchLoginUnverified || code == switchClaudeAccountChoice {
		return "switchReason:" + code
	}
	return ""
}

func switchErrorCode(code string) string {
	if slices.Contains([]string{"error", "invalid_config", "auth_missing", "lock_busy", "unsupported", "cli_missing", "not_found", "permission", "secret_store", "unsafe_refused", "auth_unchanged", "usage", "cancelled"}, code) {
		return code
	}
	return ""
}

func safeSwitchText(s string) bool {
	return s != "" && len(s) <= 4096 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (a *App) switchTarget() (switchTarget, bool) {
	if target := a.quickSwitchTarget; target != nil {
		current, ok := a.switchAccountTarget(target.Tool+"/"+target.Account, target.Restart)
		current.Mode = target.Mode
		current.Restart = current.Restart && current.managedRestart()
		current.KeepDesktop = target.KeepDesktop && current.Restart
		return current, ok && current.eligible()
	}
	// The account page has no tool choice of its own: the Sessions and
	// Settings tool choices leave the selected account's switch in place.
	key := a.ManagementAccount
	for _, row := range a.Accounts {
		if row.key() == key {
			target, ok := a.switchAccountTarget(key, key == a.switchRestartAccount)
			target.Mode = a.managementSwitchMode
			target.Restart = target.Restart && target.managedRestart()
			return target, ok && target.eligible()
		}
	}
	return switchTarget{}, false
}

// switchListUsable reports whether the shown accounts can be switched to: a
// CLI list, also while it is read again or after that read failed, because the
// CLI resolves and checks the target itself. A move to the demo source is
// about to replace the list.
func (a *App) switchListUsable() bool {
	return a.live && (a.cliIntent || !a.loading)
}

func (a *App) switchAccountTarget(key string, restart bool) (switchTarget, bool) {
	if !a.switchListUsable() {
		return switchTarget{}, false
	}
	for _, row := range a.Accounts {
		if row.key() == key {
			return a.switchTargetForAccount(row, restart)
		}
	}
	return switchTarget{}, false
}

func (a *App) switchTargetForAccount(row Account, restart bool) (switchTarget, bool) {
	if !a.live || a.Switcher == nil {
		return switchTarget{}, false
	}
	target := switchTarget{Tool: row.Tool, Account: row.Name, Restart: restart}
	target.Restart = target.Restart && target.managedRestart()
	return target, target.eligible()
}

func (a *App) invalidateSwitchPreview() {
	a.quickSwitchFromManagement = false
	if a.quickSwitchAuto {
		a.quickSwitchTarget = nil
		a.quickSwitchAuto = false
	}
	a.managementPlanDetails = false
	a.quickSwitchDetails = false
	a.quickSwitchReviewStale = false
	a.switchGeneration++
	if a.switchCancel != nil {
		a.switchCancel()
		a.switchCancel = nil
	}
	a.switchPreviewing = false
	a.switchPlan = nil
	a.switchConversationsGrew = false
}

func (a *App) setSwitchMode(mode switchMode) {
	target, ok := a.switchTarget()
	if !ok || a.closed || a.collectionBusy || a.mutationRunning() || target.Mode == mode {
		return
	}
	target.Mode = mode
	if !target.eligible() {
		return
	}
	a.invalidateSwitchPreview()
	if a.quickSwitchTarget != nil {
		a.quickSwitchTarget.Mode = mode
		a.quickSwitchTarget.Restart = false
	} else {
		a.managementSwitchMode = mode
		a.switchRestartAccount = ""
	}
}

func (a *App) setSwitchRestart(restart bool) {
	target, ok := a.switchTarget()
	if ok && target.managedRestart() && !a.mutationRunning() && target.Restart != restart {
		a.invalidateSwitchPreview()
		if a.quickSwitchTarget != nil {
			a.quickSwitchTarget.Restart = restart
		} else if restart {
			a.switchRestartAccount = a.ManagementAccount
		} else {
			a.switchRestartAccount = ""
		}
	}
}

func (a *App) previewSwitch() { a.startSwitchPreview(false) }

func (a *App) startSwitchPreview(auto bool) { a.startSwitchPreviewAfter(auto, nil) }

// startSwitchPreviewAfter previews the switch. shown, when not nil, is the
// confirmed plan whose Apply was pressed: an unchanged count applies at once.
func (a *App) startSwitchPreviewAfter(auto bool, shown *switchOutcome) {
	target, ok := a.switchTarget()
	if !ok || a.closed || a.collectionBusy || a.mutationRunning() || a.accountInventory.watchConflict || a.switchPreviewing || a.Publish == nil {
		return
	}
	a.invalidateSwitchPreview()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.switchCancel = cancel
	a.switchPreviewing = true
	a.quickSwitchAuto = auto
	if shown != nil {
		// Apply disappears while the count is read; its focus waits on the status.
		if a.quickSwitchTarget != nil {
			a.focusTarget = quickSwitchPreviewKey
		} else {
			a.managementFocusTarget = switchPreviewKey
		}
	}
	generation, switcher, publish := a.switchGeneration, a.Switcher, a.Publish
	go func() {
		result := switcher.execute(ctx, target, true)
		publish(func() {
			if a.closed || generation != a.switchGeneration {
				return
			}
			current, ok := a.switchTarget()
			if !ok || current != target {
				a.invalidateSwitchPreview()
				return
			}
			if ctx.Err() != nil {
				result = switchOutcome{Target: target, Preview: true}
			}
			a.switchPreviewing = false
			a.switchCancel = nil
			cancel()
			a.switchPlan = &result
			if shown != nil && result.Confirmed {
				if a.switchConversationsGrew = result.AccountChoice.grewSince(shown.AccountChoice); !a.switchConversationsGrew {
					if a.quickSwitchTarget == nil {
						a.managementFocusTarget = switchOperationStatusKey
					}
					a.applySwitchPlan(false)
				}
				return
			}
			if auto {
				a.finishQuickSwitchPreview(target, result)
			} else {
				a.reviewChatGPTQuit(target, result)
			}
		})
	}()
}

func (a *App) applySwitch() { a.applyReviewedSwitch() }

// canStartSwitch reports whether nothing holds back a switch run.
func (a *App) canStartSwitch() bool {
	return !a.closed && !a.collectionBusy && !a.mutationRunning() && !a.accountInventory.watchConflict && a.Publish != nil
}

func (a *App) applySwitchPlan(inline bool) {
	target, ok := a.switchTarget()
	if !ok || !a.canStartSwitch() || a.switchPlan == nil || !a.switchPlan.Confirmed || a.switchPlan.Target != target {
		return
	}
	if inline {
		a.quickSwitchPrevious, _ = recordedSwitchSelection(a.Accounts, target.Tool)
	}
	step := switchApplyStep
	if a.switchPlan.stopsConversations() {
		step = switchForcedStep
	}
	a.runSwitch(target, step, inline)
}

// switchStopControl reaches a running switch from the actions of its Codex turn
// wait: interrupt asks the CLI to end the wait, and now asks the run to apply
// again without the restart once the CLI reports that the wait ended.
type switchStopControl struct {
	interrupt, now func()
	stopping       bool
}

// runSwitch runs one switch step. The CLI decides; this records the operation
// and suspends the readings it would make stale.
func (a *App) runSwitch(target switchTarget, step switchStep, inline bool) {
	a.discardPrevious()
	a.historyInvalid = true
	a.foregroundAttempt = time.Time{}
	a.advanceSwitchUsageCutoff()
	a.rememberFutureSwitchUsage()
	a.switchApplying = true
	if a.CloseActivity != nil {
		a.CloseActivity()
	}
	a.switchRunningTarget = target
	a.switchStage = 0
	a.switchTurnWaitSince = time.Time{}
	a.switchResult = nil
	a.adoption.reset()
	a.invalidateSwitchPreview()
	if a.quickSwitchTarget != nil && !inline {
		a.focusTarget = quickSwitchBackKey
	}
	a.quickSwitchTarget = nil
	a.CloseOverview()
	a.DismissClaudeSessionSnapshot()
	a.CloseManagement()
	a.discardManagementReadings()
	collectionState := a.collectionState
	a.suspendCollection("switchPaused")
	// Neither a plan nor a terminal CLI result proves current selection/auth.
	if target.Tool == "claude" {
		a.invalidateOrdinaryClaudeStore()
	}
	a.isolatedSelections = nil
	for i := range a.Accounts {
		row := &a.Accounts[i]
		row.Active = false
		row.GlobalMode = "unknown"
		row.IsolatedAccount = ""
		row.cliSelection = nil
		row.Credential = ""
		row.managedLogin = codexLoginObservation{}
		row.SharedLoginObservation = nil
		row.ReloginWarningStore = ""
		row.UserSettingsReference = false
		row.ReloginBy = time.Time{}
		row.Forecasts = nil
	}
	switcher, collector, publish, sessionDone := a.Switcher, a.Collector, a.Publish, a.sessionDone
	var onStage func(runner.OperationStage)
	var interrupt, now chan struct{}
	a.switchStop = nil
	a.switchStopLate = false
	version := a.quotaSwitchVersion
	if target.managedRestart() && target.Restart {
		onStage = func(stage runner.OperationStage) {
			if stage != runner.CodexTurnWaiting && stage != runner.CodexTurnChecked {
				return
			}
			publish(func() {
				// The CLI waits only before its check; a wait after it is not offered.
				if !a.closed && a.switchApplying && a.quotaSwitchVersion == version &&
					(stage != runner.CodexTurnWaiting || a.switchStage != runner.CodexTurnChecked) {
					if stage == runner.CodexTurnWaiting && stage != a.switchStage {
						a.switchTurnWaitSince = a.Now()
					}
					a.switchStage = stage
				}
			})
		}
		interrupt, now = make(chan struct{}), make(chan struct{})
		a.switchStop = &switchStopControl{
			interrupt: sync.OnceFunc(func() { close(interrupt) }),
			now:       sync.OnceFunc(func() { close(now) }),
		}
	}
	go func() {
		if sessionDone != nil {
			<-sessionDone
		}
		if collector != nil {
			collector.WaitStopped()
		}
		result := switcher.executeWithStages(context.Background(), target, step, onStage, interrupt)
		if result.ErrorCode == switchTurnWaitCanceled && isClosed(now) {
			// The wait ended before any write; apply the same account without the
			// restart, which has no turn to wait for.
			direct := target
			direct.Restart, direct.KeepDesktop = false, false
			publish(func() {
				if !a.closed && a.switchApplying && a.quotaSwitchVersion == version {
					a.switchRunningTarget = direct
					a.switchStage = 0
					a.switchTurnWaitSince = time.Time{}
					a.switchStop = nil
				}
			})
			target = direct
			result = switcher.executeWithStages(context.Background(), target, switchApplyStep, nil, nil)
		}
		publish(func() {
			if a.closed {
				return
			}
			a.switchApplying = false
			// A stop pressed as the CLI left its wait cannot stop the switch.
			a.switchStopLate = a.switchStop != nil && a.switchStop.stopping && result.Confirmed && result.Applied
			a.switchStop = nil
			a.switchTurnWaitSince = time.Time{}
			a.quotaSwitchVersion++
			a.quickSwitchPrevious = switchTarget{}
			a.advanceSwitchUsageCutoff()
			a.switchRunningTarget = switchTarget{}
			a.switchResult = &result
			a.switchResultAt = a.Now()
			a.chatGPTSwitched(target)
			// A result that arrives while its detail is already shown is read once.
			if a.quickSwitchOpen && a.quickSwitchTarget == nil {
				a.readClaudeAdoption()
			}
			if a.collectionEnabled && a.collectionState != "demo" {
				a.startCollection(true)
			} else {
				if a.collectionState == "switchPaused" {
					a.collectionState = collectionState
				}
				if inline {
					a.readForeground(true)
				} else {
					a.readOverview(true, overviewReadTray)
				}
			}
			if inline && a.focusTarget == "quick-switch:"+target.Tool+"/"+target.Account {
				a.focusTarget = "account:" + target.Tool + "/" + target.Account
			}
		})
	}()
}

func (a *App) advanceSwitchUsageCutoff() {
	// Readings carry wall times. A clock rollback must not move the cutoff back.
	if at := a.Now().Round(0); at.After(a.switchUsageAfter) {
		a.switchUsageAfter = at
	}
	for reading := range a.switchFutureUsage {
		if !reading.at.After(a.switchUsageAfter) {
			delete(a.switchFutureUsage, reading)
		}
	}
}

func (a *App) rememberFutureSwitchUsage() {
	remember := func(row Account) {
		if row.Usage == nil {
			return
		}
		// A cached-only reader can omit a precise recording or response time.
		key := switchUsageKey(row)
		fallback := switchUsageObservation{row.key(), row.Usage.ObservedAt.UTC(), switchUsageFallback}
		if key.basis == switchUsageFallback {
			fallback.basis = switchUsageUnverifiedFile
		}
		for _, key := range [...]switchUsageObservation{key, fallback} {
			if key.at.After(a.switchUsageAfter) {
				if a.switchFutureUsage == nil {
					a.switchFutureUsage = make(map[switchUsageObservation]struct{})
				}
				a.switchFutureUsage[key] = struct{}{}
			}
		}
	}
	for _, row := range a.Accounts {
		remember(row)
	}
	remember(Account{Tool: "claude", Usage: a.sharedClaudeUsage})
}

// CanQuit protects application-owned mutation work; hiding/closing views is safe.
func (a *App) CanQuit() bool { return !a.mutationRunning() }

// isClosed reports whether ch is closed; a nil channel never is.
func isClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// canStopSwitchWait reports whether the running switch waits for Codex turns
// and can still be asked to stop waiting.
func (a *App) canStopSwitchWait() bool {
	return a.switchApplying && a.switchStop != nil && !a.switchStop.stopping && a.switchStage == runner.CodexTurnWaiting
}

// stopSwitchWait asks the CLI to end its turn wait. With switchNow the run then
// applies the same account without the restart; without it the switch stops.
func (a *App) stopSwitchWait(switchNow bool) {
	if !a.canStopSwitchWait() {
		return
	}
	if switchNow {
		a.switchStop.now()
	}
	a.switchStop.stopping = true
	a.switchStop.interrupt()
}

// offersReview reports a failed switch that can pass once another kae operation or
// a conversation has ended, or the saved identity can be read again. A busy lock can also follow a write, so it needs the
// CLI's word on what the switch left. A turn refusal, which older CLIs give without
// that word, always comes before any write.
func (result *switchOutcome) offersReview() bool {
	switch {
	case result == nil || result.Confirmed || result.Target.Mode != switchShared:
		return false
	case isCodexTurnRefusal(result.ErrorCode):
		return true
	}
	return result.LiveState != "" && slices.Contains([]string{"lock_busy", switchClaudeAccountChoice, switchLoginUnverified}, result.ErrorCode)
}

// switchAgainTarget is the failed switch's target while a switch can start: the
// same account and mode, with or without the managed restart.
func (a *App) switchAgainTarget(restart bool) (switchTarget, bool) {
	result := a.switchResult
	if !result.offersReview() || a.quickSwitchTarget != nil || !a.canStartSwitch() {
		return switchTarget{}, false
	}
	target, ok := a.switchAccountTarget(result.Target.Tool+"/"+result.Target.Account, restart)
	target.Mode = result.Target.Mode
	target.KeepDesktop = result.Target.KeepDesktop && target.Restart
	return target, ok && target.eligible()
}

// reviewSwitchAgain opens the failed switch's review in Overview, which management
// brings forward, with a new preview. The open review ends the offer, so a second
// press starts nothing.
func (a *App) reviewSwitchAgain(management bool) {
	result := a.switchResult
	if result == nil {
		return
	}
	if target, ok := a.switchAgainTarget(result.Target.Restart); ok && a.startSwitchReview(target) && management {
		a.showQuickSwitchReviewInOverview()
	}
}

// switchWithoutRestart applies a switch refused at its Codex turn check without the
// restart, which has no turn to check.
func (a *App) switchWithoutRestart() {
	if a.switchResult == nil || !isCodexTurnRefusal(a.switchResult.ErrorCode) {
		return
	}
	if target, ok := a.switchAgainTarget(false); ok {
		a.runSwitch(target, switchApplyStep, false)
	}
}
