package overview

import (
	"fmt"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	switchPreviewKey         = "switch-preview"
	switchOperationStatusKey = "switch-operation-status"
)

func (a *App) switchView(c *ui.Context) {
	title := a.text("switchTitle")
	// A running or finished operation keeps its own target in its text, so the
	// title names the target only while the selection is the one to switch.
	if target, ok := a.switchTarget(); ok && !a.switchApplying && a.switchResult == nil {
		title = fmt.Sprintf(a.text("switchTitleTarget"), target.Tool+" / "+target.Account)
	}
	a.managementPanel(c, "mark", title, c.Theme().Accent, func() {
		a.managementSwitchControls(c)
	})
}

func (a *App) closeManagementPlanDetails() {
	a.managementPlanDetails = false
	a.managementFocusTarget = switchPreviewKey
}

// managementSwitchOffered reports whether the selected account's switch panel
// is about switching to it, also while switching is stopped. That panel then
// says why, since a long account table leaves a line below it out of sight.
func (a *App) managementSwitchOffered() bool {
	_, offered := a.switchTargetForAccount(a.managementSelectedAccount(), false)
	return offered && a.quickSwitchTarget == nil
}

func (a *App) managementSwitchControls(c *ui.Context) {
	t := c.Theme()
	if a.quickSwitchTarget != nil && !a.switchApplying {
		ui.Text(c, a.text("quickSwitchInOverview")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		a.switchOperationView(c)
		return
	}
	target, ok := a.switchTarget()
	if !ok && !a.switchApplying {
		reason := "switchUnavailable"
		if target.Tool == "claude" || target.Tool == "codex" {
			reason = "switchNameUnsupported"
		} else if target.Tool != "" {
			reason = "switchToolUnsupported"
		}
		ui.Text(c, a.text(reason)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	if ok && !a.switchApplying {
		a.switchModeView(c.Key("management-switch-mode"), target, a.collectionBusy || a.mutationRunning()).AlignSelf(ui.Start)
		a.switchPolicyNote(c, a.switchPolicyControls(c, "switch-restart", target, a.collectionBusy || a.mutationRunning()))
		if !a.switchPreviewing && (a.switchPlan == nil || a.switchPlan.Target != target || !a.switchPlan.Confirmed) {
			a.switchPreviewButton(c, switchPreviewKey)
			if a.accountInventory.watchConflict {
				a.switchInventoryReadAction(c)
				a.switchInventoryConfirmationStatus(c)
			}
		}
	}
	if a.managementSwitchOffered() && !a.accountInventory.watchConflict {
		// The confirmation status above says why during a conflict.
		a.switchStopLine(c)
	}
	if a.switchPreviewing {
		ui.Text(c.Key(switchPreviewKey), a.text("switchPreviewing")).Role(ui.RoleStatus).Focusable().
			FocusBind(&a.managementFocusTarget, switchPreviewKey)
	}
	if plan := a.switchPlan; plan != nil && ok && plan.Target == target {
		if !plan.Confirmed {
			ui.Column(c.Key("switch-preview-error")).FillWidth().Role(ui.RoleAlert).Children(func() {
				ui.Text(c, a.text("switchPreviewFailed")).TextColor(t.Warning)
				a.switchReasonView(c, plan)
			})
			a.switchNextStepView(c, "switch-plan-next-step", plan, true)
		} else {
			a.switchImpactView(c, target)
			if notices := a.switchConversationNotices(plan); len(notices) > 0 {
				ui.Column(c.Key("switch-conversations")).FillWidth().Role(ui.RoleStatus).Children(func() { a.noticeBand(c, notices) })
				a.switchConversationCommand(c, plan)
			}
			a.switchOlderListLine(c)
			ui.Text(c, a.text("quickSwitchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			a.switchResidentView(c, plan, false)
			a.sessionDisclosure(c, switchPreviewKey, a.text("quickSwitchDetails"), &a.managementPlanDetails)
			if a.managementPlanDetails {
				c.OnWindowShortcut(0, ui.KeyEscape, a.closeManagementPlanDetails)
				ui.Text(c, a.text("switchAdvisory")).FillWidth().FontSize(t.Rem(.8))
				a.switchPlanActions(c, plan)
				a.switchPreviewButton(c, "switch-preview-repeat")
			}
			context := a.joinParts(target.Tool+" / "+target.Account, a.switchScope(target), a.quickSwitchPolicy(target))
			ui.Text(c, context).FillWidth().Bold().FontSize(t.Rem(.8))
			confirm := "switchConfirm"
			if plan.stopsConversations() {
				confirm = "switchApplyAnyway"
			}
			apply := ui.PrimaryButton(c.Key("switch-apply"), a.text(confirm)).AlignSelf(ui.Start).Description(context).
				Disabled(a.mutationRunning() || a.collectionBusy || a.accountInventory.watchConflict)
			apply.OnClick(func() {
				focused := apply.Focused()
				a.applySwitch()
				if focused && a.switchApplying {
					a.managementFocusTarget = switchOperationStatusKey
				}
			})
		}
	}
	a.switchOperationView(c)
}

func (a *App) switchModeView(c *ui.Context, target switchTarget, disabled bool) ui.Element {
	modes := [...]switchMode{switchShared, switchIsolated}
	selected := 0
	if target.Mode == switchIsolated {
		selected = 1
	}
	labels := [...]string{a.text("switchModeShared"), a.text("switchModeIsolated")}
	parts := ui.SegmentedBase(c, &selected, len(modes))
	choiceTrack(c, parts.Track.Label(a.text("switchModeLabel"))).
		OnChange(func() { a.setSwitchMode(modes[selected]) }).Children(func() {
		for i, label := range labels {
			option := target
			option.Mode = modes[i]
			choice := parts.Segment(i).Label(label).Disabled(disabled || !option.eligible())
			choiceOption(c, choice, label, i == selected)
		}
	})
	return parts.Track
}

func (a *App) switchScope(target switchTarget) string {
	if target.Mode == switchIsolated {
		return a.text("switchIsolatedScope")
	}
	return a.text("quickSwitchScope")
}

// claudeSwitchReference reports a platform where the CLI switches Claude by its
// settings reference to a managed login, which a running Claude follows at its
// next turn. Elsewhere it copies the saved login. A test covers both.
var claudeSwitchReference = runtime.GOOS == "darwin"

func movesClaudeConversations(target switchTarget) bool {
	return claudeSwitchReference && target.Tool == "claude" && target.Mode == switchShared
}

// switchImpactTexts says what a switch to target does to the login ordinary
// tools use, and to new and open sessions.
func (a *App) switchImpactTexts(target switchTarget) (credential, session string) {
	switch {
	case target.Mode == switchIsolated:
		return a.text("switchIsolatedImpact"), a.text("switchIsolatedSessionImpact")
	case movesClaudeConversations(target):
		return a.text("switchClaudeCredentialImpact"), fmt.Sprintf(a.text("switchClaudeSessionImpact"), target.Account)
	default:
		return a.text("quickSwitchCredentialImpact"), a.text("quickSwitchSessionImpact")
	}
}

func (a *App) switchImpactView(c *ui.Context, target switchTarget) {
	t := c.Theme()
	credential, session := a.switchImpactTexts(target)
	ui.Text(c, credential).FillWidth().FontSize(t.Rem(.85))
	ui.Text(c, session).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}

func (a *App) switchPreviewButton(c *ui.Context, key string) {
	button := actionButton(c.Key(key), "activity", a.text("switchPreview"), true).AlignSelf(ui.Start).
		Disabled(a.collectionBusy || a.mutationRunning() || a.switchPreviewing || a.accountInventory.watchConflict).
		FocusBind(&a.managementFocusTarget, key)
	button.OnClick(func() {
		if button.Focused() {
			a.managementFocusTarget = switchPreviewKey
		}
		a.previewSwitch()
	})
}

// switchPolicyControls draws the restart choice and returns the key of the
// policy explanation to show with it ("" for none); switchPolicyText gives its
// words, so a screen can place the explanation elsewhere.
func (a *App) switchPolicyControls(c *ui.Context, key string, target switchTarget, disabled bool) string {
	if target.Mode == switchIsolated {
		return ""
	}
	t := c.Theme()
	policy := "switchLeave"
	if target.managedRestart() {
		restart := target.Restart
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			choice := ui.Checkbox(c.Key(key), &restart, "").Shrink(0).Disabled(disabled).
				Description(a.switchPolicyText(policyRestartClients)).OnChange(func() { a.setSwitchRestart(restart) })
			label := ui.Text(c, a.text("quickSwitchRestart")).Grow(1).MinWidth(0).FontSize(t.Rem(.85))
			choice.LabelledBy(label)
		})
		if restart {
			policy = policyRestartClients
		} else {
			return ""
		}
	} else if target.Tool == "claude" {
		policy = "switchRestartUnavailable"
	}
	return policy
}

// policyRestartClients names the explanation of an allowed restart. It has no
// entry of its own: switchPolicyText builds it from two sentences, one of which
// (switchRestartTurns) the review's band also uses.
const policyRestartClients = "policyRestartClients"

func (a *App) switchPolicyText(policy string) string {
	if policy != policyRestartClients {
		return a.text(policy)
	}
	return a.text("switchRestartTurns") + a.text("switchRestartSeparator") + a.text("switchRestartChatGPT")
}

func (a *App) switchPolicyNote(c *ui.Context, policy string) {
	if policy != "" {
		ui.Text(c, a.switchPolicyText(policy)).FillWidth().FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
	}
}

func (a *App) switchPlanActions(c *ui.Context, plan *switchOutcome) {
	if plan.Target.Mode == switchIsolated {
		ui.Text(c, a.text("switchIsolatedHome")+a.separator()+plan.Home).FillWidth().FontSize(c.Theme().Rem(.85))
		ui.Text(c, a.text("switchIsolatedFragment")+a.separator()+plan.Fragment).FillWidth().FontSize(c.Theme().Rem(.85))
		return
	}
	ui.Text(c, a.text("switchActions")).Bold()
	for _, action := range plan.Actions {
		label := a.text("switchAction:" + action.Kind)
		if label == "" {
			label = a.text("unavailable")
		}
		ui.Text(c, label+": "+action.Target+action.Pointer).FillWidth().FontSize(c.Theme().Rem(.85))
	}
}

func (a *App) switchOperationView(c *ui.Context) {
	a.switchOperation(c, false, &a.managementFocusTarget)
}

func (a *App) switchStageLabel(fallback string) string {
	if a.switchRunningTarget.Restart && a.switchRunningTarget.managedRestart() {
		if a.switchStop != nil && a.switchStop.stopping {
			return "switchStoppingWait"
		}
		switch a.switchStage {
		case runner.CodexTurnWaiting:
			return "switchWaitingTurns"
		case 0:
			return "switchCheckingTurns"
		}
	}
	return fallback
}

// switchReasonText is a stopped switch's reason, "" for a code without one. A
// refusal with a command of its own adds the next step, unless switchNextStepView
// shows it below (carded).
func (a *App) switchReasonText(outcome *switchOutcome, carded bool) string {
	reason := a.text("switchReason:" + outcome.ErrorCode)
	if isSwitchReloginRefusal(outcome.ErrorCode) && (!carded || a.switchReloginCommand(outcome) == "") {
		reason += fmt.Sprintf(a.text("switchManagedLoginCommand"), outcome.Target.Account)
	}
	if outcome.ErrorCode == switchIdentityUnrecorded && (!carded || outcome.Recapture.Command == "") {
		return a.sentences(reason, a.switchRecaptureHint(outcome.Recapture))
	}
	return reason
}

// switchRecaptureHint is the step that saves an account without an identity again.
func (a *App) switchRecaptureHint(recapture switchRecapture) string {
	switch {
	case recapture.Command == "":
		return a.text("switchRecaptureUnnamedHint")
	case recapture.SwitchFirst:
		return a.text("switchRecaptureSwitchFirstHint")
	}
	return a.text("switchRecaptureHint")
}

// switchFailureLabel is the status of a failed switch: its refusal, or that it
// failed when the CLI says what it left, or unknown.
func switchFailureLabel(result *switchOutcome, unknown string) string {
	if reason := switchRefusalLabel(result.ErrorCode); reason != "" {
		return reason
	}
	if result.LiveState != "" {
		return "switchFailed"
	}
	return unknown
}

// switchLiveText says what a failed shared switch left of the current login. An
// isolated switch does not report it.
func (a *App) switchLiveText(result *switchOutcome) string {
	switch {
	case result.Target.Mode != switchShared:
		return ""
	case result.LiveState == "":
		return a.text("switchLiveUnknown")
	}
	return a.text("switchLive:" + result.LiveState)
}

// switchStatusText is label's line. carded reports a view that draws
// switchNextStepView below it.
func (a *App) switchStatusText(c *ui.Context, label string, carded bool) string {
	// A failure label comes from the result itself (switchFailureLabel).
	if result := a.switchResult; result != nil && !a.switchApplying && !result.Confirmed && label == switchFailureLabel(result, "") {
		text := a.text(label)
		if label != "switchFailed" {
			text = a.switchReasonText(result, carded)
		}
		if live := a.switchLiveText(result); live != "" {
			text = a.sentences(text, live)
		}
		return text
	}
	if label != "switchWaitingTurns" || a.switchTurnWaitSince.IsZero() {
		return a.text(label)
	}
	const updateInterval = 5 * time.Second
	elapsed := max(0, a.Now().Sub(a.switchTurnWaitSince))
	if !c.WindowHidden() {
		c.After(updateInterval - elapsed%updateInterval)
	}
	if elapsed < updateInterval {
		return a.text(label)
	}
	return fmt.Sprintf(a.text("switchWaitingTurnsElapsed"), int(elapsed.Truncate(updateInterval)/time.Second))
}

func (a *App) switchOperation(c *ui.Context, hasReadAction bool, statusFocus *string) {
	t := c.Theme()
	status := func(label string) ui.Element {
		n := ui.Text(c.Key(switchOperationStatusKey), a.switchStatusText(c, label, true)).Role(ui.RoleStatus)
		if statusFocus != nil {
			n.Focusable().FocusBind(statusFocus, switchOperationStatusKey)
		}
		return n
	}
	if a.switchApplying {
		status(a.switchStageLabel("switchApplying")).Bold()
	}
	result := a.switchResult
	applied := !a.switchApplying && result != nil && result.Confirmed && result.Applied && result.Target.Mode == switchShared
	var operation *switchTarget
	if a.switchApplying {
		operation = &a.switchRunningTarget
	} else if a.switchResult != nil {
		operation = &a.switchResult.Target
	}
	if operation != nil {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			providerMark(c, operation.Tool, 20)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				heading := operation.Tool + " / " + operation.Account
				if !a.switchApplying {
					heading = a.joinParts(a.text("switchLast"), heading)
				}
				ui.Text(c, heading).FillWidth().Bold()
				// The requested policy is an intent. After an applied switch the
				// resident outcomes report its effect, so the status help keeps it.
				context := a.switchScope(*operation)
				if !applied {
					context = a.joinParts(context, a.quickSwitchPolicy(*operation))
				}
				ui.Text(c, context).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			})
		})
	}
	if a.canStopSwitchWait() {
		a.switchWaitActions(c, statusFocus)
	}
	if result != nil {
		if reason := switchRefusalLabel(result.ErrorCode); reason != "" {
			status(reason)
			if isCodexTurnRefusal(result.ErrorCode) {
				a.switchTurnRefusalView(c, result, statusFocus)
			} else if result.offersReview() {
				ui.Row(c).FillWidth().Children(func() { a.switchReviewAgainAction(c, result, statusFocus) })
			}
			a.switchNextStepView(c, switchReloginKey, result, statusFocus != nil)
			return
		}
		switch {
		case applied:
			// Lead with the applied credential. One help on the status carries the
			// CLI provenance and the requested policy; management already focuses
			// the status, and elsewhere it is the single added Tab stop.
			help := a.joinParts(a.text("quickSwitchApplied"), a.quickSwitchPolicy(result.Target))
			n := status("switchAppliedResult").Bold().Description(help).Tooltip(help)
			if statusFocus == nil {
				n.Focusable()
			}
			if !hasReadAction {
				// Without a read action, keep the next check visible.
				ui.Text(c, a.text("switchAppliedCheck")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		case result.Confirmed && result.Applied:
			status("switchIsolatedApplied")
		default:
			status(switchFailureLabel(result, "switchUnknown"))
		}
		if a.switchStopLate {
			ui.Text(c, a.text("switchWaitAlreadyEnded")).FillWidth().FontSize(t.Rem(.85))
		}
		if !result.Confirmed {
			a.switchReasonView(c, result)
			if result.offersReview() {
				ui.Row(c).FillWidth().Children(func() { a.switchReviewAgainAction(c, result, statusFocus) })
			}
			a.switchNextStepView(c, switchReloginKey, result, statusFocus != nil)
		}
		if result.Confirmed {
			a.switchResidentView(c, result, applied && hasReadAction)
		}
	}
}

// switchAdoptionNotices holds the line for each reported state: alone, and
// merged with the unobserved-session check. A state whose two lines differ asks
// to check each session's account, which that session row would repeat.
var switchAdoptionNotices = map[string][2]string{
	adoptionUnverified: {"switchSessionAdoptionUnverified", "switchSessionAdoptionCheck"},
	adoptionUnknown:    {"switchSessionAdoptionUnknown", "switchSessionAdoptionUnknownCheck"},
	adoptionPending:    {"switchSessionAdoptionPending", "switchSessionAdoptionPending"},
}

// residentRow is one resident process of a report, as the words to show.
type residentRow struct {
	kind, observed, outcome string
	unavailable             bool
}

func (a *App) switchResidentView(c *ui.Context, result *switchOutcome, compact bool) {
	if result.Target.Mode == switchIsolated {
		if result.Warning {
			ui.Text(c, a.text("switchWarnings")).FillWidth().TextColor(c.Theme().Warning).FontSize(c.Theme().Rem(.85))
		}
		return
	}
	heading := a.text("switchResidents")
	title := heading
	if compact {
		title = a.text("switchResidentsTitle")
	}
	label := sectionHeading(c, title).FillWidth()
	if compact {
		label.Description(heading).Tooltip(heading)
	}
	// An open-session warning with no observation repeats the adoption notice,
	// so both are stated on one line.
	merged := -1
	notices := switchAdoptionNotices[result.SessionAdoption]
	checkAccount := notices[0] != notices[1]
	if result.SessionAdoption != "" {
		notice := notices[0]
		if checkAccount {
			merged = slices.IndexFunc(result.Residents, func(r switchResident) bool {
				return r.Kind == "session" && r.Outcome == "warned" && r.Observed == "unknown" && r.Terminals == nil
			})
			if merged >= 0 {
				notice = notices[1]
			}
		}
		ui.Text(c, a.text(notice)).FillWidth().FontSize(c.Theme().Rem(.85))
		a.switchAdoptionView(c, result)
	} else if len(result.Residents) == 0 {
		ui.Text(c, a.text("switchNoResidents")).FillWidth().FontSize(c.Theme().Rem(.85))
	}
	var rows []residentRow
	for i, resident := range result.Residents {
		if i == merged {
			continue
		}
		row := residentRow{
			kind: a.text("residentKind:" + resident.Kind), outcome: a.text("residentOutcome:" + resident.Outcome),
			observed: a.text("residentObserved:" + resident.Observed),
		}
		if resident.Terminals != nil {
			rows = append(rows, a.codexTerminalsRow(resident.Terminals))
			continue
		}
		if row.kind == "" || row.outcome == "" || row.observed == "" {
			rows = append(rows, residentRow{unavailable: true})
			continue
		}
		// The adoption notice above already states that open sessions are unverified.
		if checkAccount && resident.Kind == "session" && resident.Observed == "unknown" {
			row.observed = ""
		} else if result.Applied && result.Target.Restart && resident.Kind == "daemon" {
			row.observed = a.joinParts(a.text("residentInitialDaemonCheck"), row.observed)
		}
		rows = append(rows, row)
	}
	if compact && len(rows) > 0 {
		a.switchResidentTable(c, result, rows)
	} else {
		for _, row := range rows {
			if row.unavailable {
				ui.Text(c, a.text("unavailable")).FillWidth().FontSize(c.Theme().Rem(.85))
				continue
			}
			ui.Text(c, row.kind+": "+row.outcome).FillWidth().FontSize(c.Theme().Rem(.85))
			if row.observed != "" {
				ui.Text(c, row.observed).FillWidth().FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
			}
		}
	}
	if slices.ContainsFunc(result.Residents, func(r switchResident) bool { return r.Terminals != nil && r.Terminals.Staying > 0 }) {
		ui.Text(c, a.text("codexTerminalsMove")).FillWidth().FontSize(c.Theme().Rem(.8))
	}
	if result.Warning {
		ui.Text(c, a.text("switchWarnings")).FillWidth().TextColor(c.Theme().Warning).FontSize(c.Theme().Rem(.85))
	}
}

// codexTerminalsRow is the session row with the CLI's counts: the terminals that
// keep their account, then those it could not judge and those with a login of
// their own.
func (a *App) codexTerminalsRow(n *switchTerminals) residentRow {
	row := residentRow{kind: a.text("codexTerminals"), observed: a.text("codexTerminalsNone"), outcome: a.text("codexTerminalsNothing")}
	var counts []string
	add := func(n int, key string) {
		if n > 0 {
			counts = append(counts, fmt.Sprintf(a.text(key), n))
		}
	}
	add(n.Staying, "codexTerminalsStaying")
	add(n.Unknown, "codexTerminalsUnknown")
	add(n.OwnLogin, "codexTerminalsOwnLogin")
	if len(counts) > 0 {
		row.observed = a.joinParts(counts...)
	}
	switch {
	case n.Staying > 0:
		row.outcome = a.text("codexTerminalsKeep")
	case n.Unknown > 0:
		row.outcome = a.text("residentOutcome:warned")
	}
	return row
}

// switchResidentTable lists the resident processes as a table of target,
// current state and plan (or result once applied) at standard text size, and
// as stacked cards at narrow widths or larger text.
func (a *App) switchResidentTable(c *ui.Context, result *switchOutcome, rows []residentRow) {
	t := c.Theme()
	current, plan := a.text("residentColumnCurrent"), a.text("residentColumnPlan")
	if result.Applied {
		// After Apply the current column is the state found before it.
		current, plan = a.text("residentColumnBefore"), a.text("residentColumnResult")
	}
	columns := []tableColumn{
		{a.text("residentColumnTarget"), 1.2},
		{current, 1.4},
		{plan, 1.2},
	}
	key := func(i int) string { return fmt.Sprint("resident-", i) }
	// An unavailable row names itself in its first cell and leaves the rest empty.
	value := func(row residentRow, column int) string {
		switch {
		case row.unavailable:
			return [...]string{a.text("unavailable"), "", ""}[column]
		default:
			return [...]string{row.kind, row.observed, row.outcome}[column]
		}
	}
	if tableFits(c) {
		readOnlyTable(c.Key("resident-table"), a.text("switchResidentsTitle"), columns, tableRows{
			count: len(rows),
			key:   key,
			cell: func(i, column int) {
				if text := value(rows[i], column); text != "" {
					ui.Text(c, text).FillWidth().FontSize(t.Rem(.8))
				}
			},
		})
		return
	}
	ui.Column(c.Key("resident-table")).FillWidth().Role(ui.RoleList).Label(a.text("switchResidentsTitle")).Gap(t.Space(1)).Children(func() {
		for i, row := range rows {
			ui.Column(c.Key(key(i))).FillWidth().MinWidth(0).Gap(t.Space(.5)).Padding(t.Space(1.5)).Background(t.Surface).Radius(t.Radius).Role(ui.RoleListItem).Children(func() {
				ui.Text(c, value(row, 0)).FillWidth().Bold().FontSize(t.Rem(.85))
				for column := 1; column < len(columns); column++ {
					if text := value(row, column); text != "" {
						ui.Text(c, columns[column].title+": "+text).FillWidth().FontSize(t.Rem(.8))
					}
				}
			})
		}
	})
}

// switchReasonView names a stopped switch's reason, above its switchNextStepView.
func (a *App) switchReasonView(c *ui.Context, outcome *switchOutcome) {
	reason := a.switchReasonText(outcome, true)
	if reason == "" {
		reason = a.text("switchReasonUnknown")
	} else {
		reason = a.text("switchReasonReport") + reason
	}
	ui.Text(c, reason).FillWidth().FontSize(c.Theme().Rem(.85))
}

// switchReloginKey is the re-login button of the one refusal Overview shows, and of
// Management's result.
const switchReloginKey = "switch-relogin"

// switchNextStepView draws what clears outcome's refusal, or the terminal preview
// that explains one. Management can show a refused plan above a refused result, so
// each has its own key, which its re-login button also takes for the focus.
func (a *App) switchNextStepView(c *ui.Context, key string, outcome *switchOutcome, management bool) {
	switch {
	case isSwitchReloginRefusal(outcome.ErrorCode):
		ui.Column(c.Key(key)).FillWidth().Children(func() { a.switchReloginView(c, key, outcome, management) })
	case outcome.ErrorCode == switchIdentityUnrecorded && outcome.Recapture.Command != "":
		ui.Column(c.Key(key)).FillWidth().Children(func() {
			a.commandCardView(c.Key("switch-recapture-card"), commandCard{
				hint: a.switchRecaptureHint(outcome.Recapture), command: outcome.Recapture.Command,
			})
		})
	case outcome.ErrorCode == "unsafe_refused" && outcome.Target.Mode == switchShared:
		// The report has no reason the app has words for; the CLI's message, which
		// the app does not show, names it. An isolated preview makes no such check.
		hint := a.text("switchCheckHint")
		if !outcome.Preview {
			hint = a.sentences(hint, a.text("switchCheckPassed"))
		}
		ui.Column(c.Key(key)).FillWidth().Children(func() {
			a.commandCardView(c.Key("switch-check-card"), commandCard{
				hint: hint, command: "kae use -s --dry-run " + outcome.Target.Tool + " " + outcome.Target.Account,
			})
		})
	}
}

// switchReloginView offers the re-login that clears a stopped switch
// (isSwitchReloginRefusal): the command to copy and the account's re-login in the
// app, which Management opens as its guide and Overview as the row's panel.
func (a *App) switchReloginView(c *ui.Context, focusKey string, outcome *switchOutcome, management bool) {
	key := outcome.Target.Tool + "/" + outcome.Target.Account
	available := slices.ContainsFunc(a.Accounts, func(row Account) bool { return row.key() == key && a.reloginGuideAvailable(row) })
	focus := &a.focusTarget
	if management {
		focus = &a.managementFocusTarget
	}
	a.commandCardView(c.Key("switch-relogin-card"), commandCard{
		hint: a.text("switchReloginHint"), command: a.switchReloginCommand(outcome),
		actions: func() {
			actionButton(c.Key(focusKey), "key", a.text("accountReloginOpen"), true).Disabled(!available).
				FocusBind(focus, focusKey).HandleInput(ignoreRepeatedActivation).OnClick(func() {
				if management {
					a.enterReloginGuide(key, reloginFromManagement)
					return
				}
				// The guide opens on a listed account, which a filter can hide.
				a.revealOverviewAccount(key)
				a.openReloginGuide(key, ui.Rect{})
			})
		},
	})
}

// switchReloginCommand is the re-login command the CLI gave for the stopped
// switch, or for the listed account, "" for neither.
func (a *App) switchReloginCommand(outcome *switchOutcome) string {
	if outcome.ReloginCommand != "" {
		return outcome.ReloginCommand
	}
	return claudeReloginCommand(accountRegistration(a.Accounts, outcome.Target.Tool, outcome.Target.Account))
}

// switchReloginShown reports an open Overview switch panel that offers the
// re-login of key.
func (a *App) switchReloginShown(key string) bool {
	shown := a.switchResult
	if a.quickSwitchTarget != nil {
		shown = a.switchPlan
	}
	return a.quickSwitchOpen && !a.switchApplying && shown != nil && isSwitchReloginRefusal(shown.ErrorCode) &&
		shown.Target.Tool+"/"+shown.Target.Account == key
}

// switchTurnRefusalView explains a Codex switch stopped at its turn check and
// offers its review again, or the switch without the restart at once.
func (a *App) switchTurnRefusalView(c *ui.Context, result *switchOutcome, statusFocus *string) {
	t := c.Theme()
	ui.Text(c, a.text("switchTurnCheckWhy")).FillWidth().FontSize(t.Rem(.85))
	if hint := codexTurnRefusalHints[result.ErrorCode]; hint != "" {
		ui.Text(c, a.text(hint)).FillWidth().FontSize(t.Rem(.85))
	}
	effect := a.text("switchNoRestartEffect")
	ui.Text(c, effect).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	_, canSwitchDirect := a.switchAgainTarget(false)
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		a.switchReviewAgainAction(c, result, statusFocus)
		a.switchRunAction(c, "switch-without-restart", "play", a.text("switchWithoutRestart"), effect, !canSwitchDirect, statusFocus, a.switchWithoutRestart)
	})
}

// switchReviewAgainAction opens the review of a failed switch that can pass now.
func (a *App) switchReviewAgainAction(c *ui.Context, result *switchOutcome, statusFocus *string) {
	_, ready := a.switchAgainTarget(result.Target.Restart)
	a.switchRunAction(c, "switch-review-again", "refresh", a.text("switchReviewAgain"), "", !ready, statusFocus, func() { a.reviewSwitchAgain(statusFocus != nil) })
}

// switchWaitActions offers, while the CLI waits for Codex turns, to switch now
// without the restart or to stop the switch.
func (a *App) switchWaitActions(c *ui.Context, statusFocus *string) {
	t := c.Theme()
	effect := a.text("switchNoRestartEffect")
	ui.Text(c, effect).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		a.switchRunAction(c, "switch-now-without-restart", "play", a.text("switchNowWithoutRestart"), effect, false, statusFocus, func() { a.stopSwitchWait(true) })
		a.switchRunAction(c, "switch-stop-wait", "close", a.text("switchStopWait"), "", false, statusFocus, func() { a.stopSwitchWait(false) })
	})
}

// switchRunAction is a button that starts or steers a switch run. It disappears
// when pressed, so its focus moves to the operation status, or in Overview,
// where the status takes no focus, to the back button.
func (a *App) switchRunAction(c *ui.Context, key, icon, label, description string, disabled bool, statusFocus *string, run func()) {
	button := actionButton(c.Key(key), icon, label, true).Disabled(disabled)
	if description != "" {
		button.Description(description)
	}
	button.OnClick(func() {
		focused := button.Focused()
		run()
		if !focused {
			return
		}
		if statusFocus != nil {
			*statusFocus = switchOperationStatusKey
		} else {
			a.focusTarget = quickSwitchBackKey
		}
	})
}
