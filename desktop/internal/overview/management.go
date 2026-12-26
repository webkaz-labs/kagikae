package overview

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

type fixtureAuth struct {
	state string
	by    time.Time
}
type fixturePin struct {
	directory, mode, account, store string
	missing                         bool
}
type managementFixture struct {
	auth     map[string]fixtureAuth
	global   map[string]string
	pins     []fixturePin
	settings string
}

func demoManagement(now time.Time) managementFixture {
	return managementFixture{
		auth:   map[string]fixtureAuth{"claude/main": {state: "ok", by: now.Add(14 * 24 * time.Hour)}, "claude/side": {state: "expiring", by: now.Add(2 * 24 * time.Hour)}, "codex/side": {state: "stale", by: now.Add(-time.Hour)}},
		global: map[string]string{"claude": "main", "codex": "main"},
		pins: []fixturePin{
			{directory: "~/code/side-project", mode: "shared", account: "side", store: "~/.local/share/kagikae/isolation/demo-side/claude/shared"},
			{directory: "~/code/main-app", mode: "isolated", account: "main", store: "~/.local/share/kagikae/isolation/demo-main/claude/isolated/main/config", missing: true},
		}, settings: "~/.config/kagikae/config.toml",
	}
}

func (a *App) authBadge(row Account) string {
	if a.live {
		switch row.Credential {
		case "ok":
			return ""
		case "expiring":
			return a.text("authExpiring")
		case "stale":
			return a.text("authStale")
		default:
			return a.text("authUnknown")
		}
	}
	credential := a.fixture.auth[row.key()]
	switch credential.state {
	case "ok":
		return ""
	case "expiring":
		return fmt.Sprintf("%s %dd", a.text("authSoon"), max(0, int((credential.by.Sub(a.Now())+24*time.Hour-1)/(24*time.Hour))))
	case "stale":
		return a.text("authStale")
	default:
		return a.text("authUnknown")
	}
}

type managementSection int

const (
	managementProject managementSection = iota
	managementAccount
	managementSessions
	managementSettings
	managementProfiles
	managementCompanions
)

func (a *App) setManagementSection(section managementSection) {
	a.menuBarQuotaDraft = ""
	a.clearDesktopLinkDraft()
	if a.managementSection != section {
		a.ActivateManagement()
		// Project and Settings both show the tool places of the selected
		// directory, so a read for one stays useful for the other.
		projectPlacesTransition := a.managementSection == managementProject && section == managementSettings ||
			a.managementSection == managementSettings && section == managementProject
		scope := a.managementRequestedScope
		keepRead := projectPlacesTransition && scope == a.managementScope() && scope.Project != "" &&
			(scope.Tool == "claude" || scope.Tool == "codex")
		if a.managementAutomaticRead && !keepRead {
			a.cancelManagementRead()
		}
		a.managementProjectEditing = false
	}
	a.cancelOfficialQuotaCheck()
	a.DismissProjectPinPreview()
	if !a.profileBusy() || a.profileOperation.state == profileChecking {
		// A change being applied keeps its outcome for the page's return.
		a.profileEdit, a.profileOperation = nil, nil
	}
	if section == managementProfiles {
		a.profilesReading.stale = true
	}
	// The Companions page runs mise in every bound folder, so entering it reads
	// nothing; only its read action does. Leaving it drops a read in flight.
	if section != managementCompanions {
		a.cancelCompanionsRead()
	}
	a.confirmClearHistory = false
	a.managementReloginGuide = false
	a.managementBatchRelogin = nil
	a.discardBrowserReloginReview(false)
	a.projectAccountReturn = nil
	a.DismissClaudeParent()
	a.closeClaudeTimeline()
	a.closeSessionDetail()
	a.managementSection = section
	a.managementScroll = ui.ScrollState{}
	a.managementFocusTarget = ""
	if section == managementSettings {
		a.readAutomaticRenewal()
		a.readCLIVersion()
	}
}

type projectAccountReturn struct {
	directory, tool, account string
	previousAccount          string
	scroll                   ui.ScrollState
}

const projectAccountBackFocus = "project-account-back"

func projectAccountFocus(tool string) string { return "project-account:" + tool }

func (a *App) projectAccountInspection(directory, tool, account string) (visible, enabled bool) {
	if a.closed || !a.live || a.Reader == nil || a.managementSection != managementProject ||
		a.managementOrigin == switchBindingsKey || a.quickSwitchTarget != nil ||
		!absolutePath(directory) || a.Project != directory || a.management == nil ||
		(a.management.PinsState != "available" && a.management.PinsState != "partial") {
		return false, false
	}
	pin := a.management.exactBinding(directory)
	if pin == nil || account == "" || pin.Accounts[tool] != account ||
		!slices.ContainsFunc(a.Accounts, func(row Account) bool { return row.Tool == tool && row.Name == account }) {
		return false, false
	}
	return true, !a.mutationRunning() && !a.managementLoading && !a.collectionBusy
}

func (a *App) inspectProjectAccount(directory, tool, account string) {
	if _, enabled := a.projectAccountInspection(directory, tool, account); !enabled {
		return
	}
	origin := &projectAccountReturn{
		directory: directory, tool: tool, account: account,
		previousAccount: a.ManagementAccount, scroll: a.managementScroll,
	}
	a.SetManagementAccount(tool + "/" + account)
	a.setManagementSection(managementAccount)
	a.managementAccountDetail = true
	a.projectAccountReturn = origin
	a.managementFocusTarget = projectAccountBackFocus
}

func (a *App) returnToProjectAccountOrigin() {
	origin := a.projectAccountReturn
	if origin == nil || a.closed || a.managementSection != managementAccount {
		return
	}
	a.SetManagementAccount(origin.previousAccount)
	a.setManagementSection(managementProject)
	if _, enabled := a.projectAccountInspection(origin.directory, origin.tool, origin.account); enabled {
		a.managementScroll = origin.scroll
		a.managementFocusTarget = projectAccountFocus(origin.tool)
	} else {
		a.focusProjectRead()
	}
}

func (a *App) requestManagement(section managementSection) {
	origin := "manage"
	if section == managementAccount {
		origin = "accounts-open"
	}
	a.requestManagementFor(section, a.selected, origin)
}

func (a *App) requestManagementFor(section managementSection, account, origin string) {
	if !a.managementEnabled() {
		return
	}
	a.ensureSessionTool()
	// Management and Overview share the selected account: an entry opens the
	// account it names, or the one selected in Overview.
	// A running operation keeps its account: the entry only opens the page.
	if !a.mutationRunning() && (section == managementAccount || account != "" && account != a.ManagementAccount) {
		a.SetManagementAccount(account)
	}
	a.setManagementSection(section)
	a.managementOrigin = origin
	switch origin {
	case "accounts-open":
		// The table is how the page chooses: focus rests on the row of the
		// shared selection, or on the section without one.
		a.managementAccountDetail = false
		a.managementFocusTarget = "managementAccount"
		if a.ManagementAccount != "" {
			a.managementFocusTarget = accountsSelectKey(a.ManagementAccount)
		}
	case "detail-manage":
		// The entry names its account, so a narrow window opens its details.
		a.managementAccountDetail = true
		a.managementFocusTarget = managementAccountHeadingKey(a.ManagementAccount)
	case "manage":
		if a.managementIsCLI() && a.Reader != nil {
			a.managementFocusTarget = "project"
		}
	}
	// The panel shows the switch result once it opens.
	a.readClaudeAdoption()
	if a.Manage != nil {
		a.Manage()
	}
}

const switchBindingsKey = "quick-switch-bindings"

const reloginGuidePrefix = "auth-guide:"

type reloginGuideOrigin int

const (
	reloginFromOverview reloginGuideOrigin = iota
	reloginFromOverviewSummary
	reloginFromManagement
)

func (a *App) reloginGuideAvailable(row Account) bool {
	return !a.closed && !a.switchApplying && a.live && a.Reader != nil && a.Manage != nil &&
		(row.Tool == "claude" || row.Tool == "codex")
}

func (a *App) reloginRowWarns(row Account) bool {
	credential := savedCredentialForReloginWarning(row)
	return a.reloginApprovalPending(row) || a.ordinaryClaudeReloginDue(row) || a.sharedLoginRejected(row) || credential == "expiring" || a.canBrowserRelogin(row) &&
		(credential == "stale" || row.RequestAuthentication == quotaRequestAuthRejected)
}

func (a *App) openReloginGuide(key string, anchor ui.Rect) {
	for _, row := range a.visibleAccounts() {
		if row.key() == key && a.reloginGuideAvailable(row) {
			if a.canBrowserRelogin(row) || a.canCopyInlineClaudeRelogin(row) {
				a.openInlineRelogin(row, anchor)
				return
			}
			a.showReloginGuide(key, reloginFromOverview)
			return
		}
	}
}

func (a *App) showReloginGuide(key string, origin reloginGuideOrigin) {
	a.setManagementSection(managementAccount)
	a.enterReloginGuide(key, origin)
	a.Manage()
}

func (a *App) enterReloginGuide(key string, origin reloginGuideOrigin) {
	a.reloginGuideGeneration++
	a.managementOrigin = reloginGuidePrefix + key
	a.managementReloginGuide = true
	a.reloginGuideOrigin = origin
	a.managementReloginOptionsOpen = false
	a.managementReloginHelpOpen = false
	a.managementFocusTarget = "management-overview"
}

func (a *App) requestSwitchBindings() {
	if a.switchApplying || a.switchResult == nil || a.Manage == nil || a.Reader == nil || !a.managementIsCLI() {
		return
	}
	a.setManagementSection(managementProject)
	a.managementOrigin = switchBindingsKey
	a.managementFocusTarget = "project"
	if !absolutePath(a.Project) {
		switch {
		case a.management != nil && len(a.management.Pins) > 0:
			a.managementFocusTarget = bindingChooseFocus(a.management.Pins[0].Directory)
		case a.management == nil && !a.managementLoading && !a.collectionBusy:
			a.managementFocusTarget = projectReadFocus
		}
	}
	a.Manage()
}

func (a *App) requestSettings() {
	if a.Manage != nil {
		a.ensureSessionTool()
		a.adoptOverviewAccount()
		a.setManagementSection(managementSettings)
		a.managementOrigin = "settings"
		a.managementFocusTarget = fmt.Sprintf("settings-theme:%d", a.ThemeIndex)
		a.Manage()
	}
}

func (a *App) requestSessions() {
	if a.Manage == nil || !a.managementEnabled() {
		return
	}
	a.ensureSessionTool()
	a.adoptOverviewAccount()
	// The Overview's Claude or Codex filter leads; otherwise the page keeps its
	// own tool choice (sessionTool).
	tool := a.sessionTool()
	if a.filter == "codex" || a.filter == "claude" {
		tool = a.filter
	}
	a.setSessionTool(tool)
	a.setManagementSection(managementSessions)
	a.managementOrigin = "sessions-open"
	a.managementFocusTarget = "management-tool:" + tool
	if tool == "claude" && a.connectedClaudeParent() {
		a.claudeParentRowOpen = true
		a.managementFocusTarget = claudeParentRowKey
		if a.canOpenClaudeParent(a.claudeParentBinding) {
			a.managementFocusTarget = claudeParentOpenKey
		}
	}
	a.Manage()
}

// Management and Overview share the selected account, in two moves and with
// no state kept between them:
//   - an entry from Overview opens the account selected there
//     (adoptOverviewAccount, or the account an entry names);
//   - a row chosen in the account table becomes the Overview selection at once
//     (selectManagementAccount through revealOverviewAccount).
// While an operation runs neither move happens, so its progress keeps the
// account it belongs to. The switch-result route to Project and the re-login
// guides keep the account they open with.

// adoptOverviewAccount opens Management on the account selected in Overview.
func (a *App) adoptOverviewAccount() {
	if a.selected != "" && a.selected != a.ManagementAccount && !a.mutationRunning() {
		a.SetManagementAccount(a.selected)
	}
}

func (a *App) RestoreManagementFocus() {
	a.focusTarget = a.managementOrigin
	if a.managementOrigin == "accounts-open" || a.managementOrigin == "manage" {
		a.focusTarget = paletteButtonKey
	}
	if a.focusTarget == sessionWaitSummaryKey && a.freshSessionWaitCount(a.Now()) == 0 {
		a.focusTarget = "sessions-open"
	}
	if threadID, fromWait := strings.CutPrefix(a.managementOrigin, sessionWaitRowPrefix); fromWait &&
		(!a.canOpenSessionWaitRow() || !a.sessionWaitRowVisible(threadID)) {
		a.focusTarget = "sessions-open"
	}
	key, fromGuide := strings.CutPrefix(a.managementOrigin, reloginGuidePrefix)
	a.reloginGuideReturnPending = fromGuide
	if a.focusTarget == "detail-manage" && !a.detailOpen {
		// A row chosen in Management closed the details that held the opening
		// control.
		a.focusTarget = "account:" + a.selected
	}
	if detail := a.managementOverviewDetail; detail != "" && !a.quickSwitchOpen {
		// Overview leaves its outlook and re-login list for the account's
		// details; an open switch review stays (the action waits for it).
		a.managementOverviewDetail = ""
		a.revealManagementReloginAccount(detail)
		if a.selected == detail {
			a.openDetail(detail)
		}
	}
	if fromGuide {
		if a.reloginGuideOrigin == reloginFromOverviewSummary {
			a.focusTarget = a.reloginSummaryReturnFocus(key)
		} else {
			if a.reloginGuideOrigin == reloginFromManagement {
				a.revealManagementReloginAccount(key)
			}
			a.focusTarget = a.reloginGuideFocus(key)
		}
	}
	a.managementOverviewDetail = ""
	a.reloginGuideOrigin = reloginFromOverview
	a.managementOrigin = ""
}

func (a *App) revealManagementReloginAccount(key string) {
	for _, row := range a.Accounts {
		if row.key() != key {
			continue
		}
		if a.quickSwitchOpen {
			a.backFromQuickSwitch()
		}
		if a.reloginOverviewOpen {
			a.closeReloginOverview()
		}
		if a.forecastDetail.event != "" {
			a.returnToForecast()
		}
		if a.forecastOpen {
			a.toggleForecast()
		}
		a.revealOverviewAccount(key)
		a.cancelAccountDetailChecks()
		a.selected, a.detailOpen = key, false
		a.revealAccountKey = key
		return
	}
}

// revealOverviewAccount selects key in Overview, clearing the search or
// changing the filter that hides it, and reports whether the selection
// changed. Management uses it to share its selected account.
func (a *App) revealOverviewAccount(key string) bool {
	if key == "" {
		return false
	}
	for _, row := range a.Accounts {
		if row.key() != key {
			continue
		}
		// A filter that hides the account opens All, so the tool filter (and
		// the official quota check it scopes) never follows the account.
		query := strings.ToLower(strings.TrimSpace(a.accountQuery))
		if !strings.Contains(strings.ToLower(row.Name), query) {
			a.accountQuery = ""
		}
		if a.filter != "" && a.filter != row.Tool {
			// All cancels no official quota check (chooseFilter cancels for
			// tools other than Claude only).
			a.chooseFilter("")
		}
		if a.selected == key {
			return false
		}
		a.cancelAccountDetailChecks()
		a.selected, a.detailOpen = key, false
		a.revealAccountKey = key
		return true
	}
	return false
}

func (a *App) reloginGuideFocus(key string) string {
	for _, row := range a.visibleAccounts() {
		if row.key() != key {
			continue
		}
		if a.reloginGuideAvailable(row) {
			return reloginGuidePrefix + key
		}
		return "account:" + key
	}
	return paletteButtonKey
}

// ShowManagementSettings puts Management on its Settings page, as an offline
// render of that page needs.
func (a *App) ShowManagementSettings() {
	a.setManagementSection(managementSettings)
}

func (a *App) ShowManagementOperation() {
	if a.automaticRenewal.writing() || a.claudeRenewal.writing() {
		a.setManagementSection(managementSettings)
		return
	}
	if operation := a.pinOperation; operation != nil && operation.running {
		a.setManagementSection(managementProject)
		a.setProject(operation.target.directory)
		return
	}
	if create := a.pinCreate; create != nil && create.applying {
		a.setManagementSection(managementProject)
		a.setProject(create.directory)
		return
	}
	a.setManagementSection(managementAccount)
	a.managementAccountDetail = true
}

func (a *App) managementFixtureTool() string {
	if tool := a.sessionTool(); tool != "" {
		return tool
	}
	return a.managementSelectedAccount().Tool
}

func (a *App) openClaudeTimeline(selection claudeTimelineSelection, loadFixture func(bool) claudeFixtureActivity) {
	if a.closed || a.managementIsCLI() || a.switchApplying || a.claudeTimelineSelection != nil ||
		a.managementSection != managementSessions || a.managementFixtureTool() != "claude" || selection.row.fixtureKey == "" {
		return
	}
	var fixture claudeFixtureActivity
	if loadFixture != nil {
		fixture = loadFixture(a.Japanese).forRow(selection.row)
	}
	a.claudeTimeline = ActivityPreview{Japanese: a.Japanese, claudeFixture: fixture, returnToTool: func() {
		a.DismissClaudeTimeline()
	}}
	a.claudeTimeline.setClaudeManagementScenario("claude-saved")
	a.claudeTimeline.focusTarget = "activity-tool"
	a.claudeTimelineSelection = &selection
}

func (a *App) advanceClaudeFixtureObservation() {
	if a.claudeFixtureStep >= claudeFixtureCleared || a.claudeTimelineSelection == nil {
		return
	}
	a.claudeFixtureStep++
	a.replaceClaudeFixtureObservation(demoClaudeSessionViewAt(a.claudeFixtureStep, demoClaudeLaunch))
}

func (a *App) replaceClaudeFixtureObservation(report claudeSessionObservation) {
	if !report.Preview || report.supplied {
		return
	}
	a.claudeFixtureObservation = &report
	selection := a.claudeTimelineSelection
	if selection == nil {
		return
	}

	focus := "management-tool:claude"
	var replacement *claudeSessionDisplayRow
	if report.State == "available" || report.State == "partial" {
		focus = "claude-session-list-details"
		process := selection.row.fixtureProcess
		var match *claudeSessionDisplayRow
		for i := range report.Rows {
			row := &report.Rows[i]
			if _, verified := row.fixtureIdentity(); !verified || process.pid == 0 ||
				row.fixtureProcess != process || row.fixtureScope != process.scope || row.fixtureKey == "" {
				continue
			}
			if match != nil {
				match = nil
				break
			}
			match = row
		}
		if match != nil {
			oldID, verified := selection.row.fixtureIdentity()
			if newID, _ := match.fixtureIdentity(); verified && oldID == newID {
				selection.row = *match
				var fixture claudeFixtureActivity
				if report.fixtureActivity != nil {
					fixture = report.fixtureActivity(a.Japanese).forRow(*match)
				}
				a.claudeTimeline.replaceClaudeFixtureActivity(fixture)
				return
			}
			replacement = match
		}
	}
	a.closeClaudeTimeline()
	a.managementFocusTarget = focus
	if replacement != nil {
		a.revealClaudeSession(*replacement)
	}
}

func (a *ActivityPreview) replaceClaudeFixtureActivity(fixture claudeFixtureActivity) {
	previous := a.claudeFixture
	a.claudeFixture = fixture
	if a.scenario == "claude-saved" {
		if !reflect.DeepEqual(previous.saved, fixture.saved) {
			a.setClaudeManagementScenario(a.scenario)
			a.focusTarget = "activity-tool"
		}
		return
	}
	if reflect.DeepEqual(previous.process, fixture.process) {
		return
	}
	a.projections = nil
	a.failed = false
	if len(fixture.process) != 0 {
		batch := fixture.process[0]
		projection, err := activity.Project(batch.Session.Ref, batch)
		a.failed = err != nil
		if err == nil {
			a.projections = []activity.Projection{projection}
		}
	}
	if selected := a.selected; selected != nil && !slices.ContainsFunc(a.projections, func(p activity.Projection) bool {
		return p.Session.Ref == selected.Session.Ref && slices.ContainsFunc(p.Rows, func(row activity.Row) bool {
			return reflect.DeepEqual(row, selected.Row)
		})
	}) {
		a.selected = nil
		a.focusTarget = "activity-tool"
	}
}

func (a *ActivityPreview) setClaudeManagementScenario(scenario string) {
	if scenario == "claude-saved" {
		a.setScenarioBatches(scenario, a.claudeFixture.saved)
		delete(a.expanded, a.selectedSession)
	} else {
		a.setScenarioBatches(scenario, a.claudeFixture.process)
	}
}

func (a *App) closeClaudeTimeline() {
	if a.claudeTimelineSelection != nil {
		a.claudeTimeline.Close()
		a.claudeTimeline = ActivityPreview{}
		a.claudeTimelineSelection = nil
	}
}

func (a *App) DismissClaudeTimeline() bool {
	if a.claudeTimelineSelection == nil {
		return false
	}
	a.revealClaudeSession(a.claudeTimelineSelection.row)
	a.closeClaudeTimeline()
	return true
}

func (a *App) managementSessionsEntry() bool {
	return a.managementOrigin == "sessions-open" || a.managementOrigin == sessionWaitSummaryKey || strings.HasPrefix(a.managementOrigin, sessionWaitRowPrefix)
}

func (a *App) managementHeading(rail bool) string {
	switch a.managementSection {
	case managementAccount:
		if a.managementReloginGuide {
			return a.text("reloginGuide")
		}
	case managementSettings:
		if a.managementOrigin == "settings" {
			return a.text("managementSettings")
		}
	case managementSessions:
		// The page's panel is headed Existing sessions, so the page itself
		// is named Sessions rather than repeating it.
		if a.managementSessionsEntry() || rail {
			return a.text("sessionsAction")
		}
	case managementProject:
		if a.managementOrigin == switchBindingsKey {
			return a.text("managementBindingsHeading")
		}
	}
	if rail {
		for _, section := range managementSections {
			if section.id == a.managementSection {
				return a.text(section.label)
			}
		}
	}
	return a.text("management")
}

func (a *App) ConfigureManagementPresentation(presented func() bool) {
	a.managementPresented = presented
}

// ActivateManagement revalidates the visible tab on its next frame.
func (a *App) ActivateManagement() {
	a.managementRevalidate = true
}

func (a *App) HideManagementRead() {
	if a.managementLoading {
		a.cancelManagementRead()
	}
}

func (a *App) managementReadVisible(c *ui.Context) bool {
	return !c.WindowHidden() && a.managementWindowPresented()
}

func (a *App) managementWindowPresented() bool {
	return a.managementPresented == nil || a.managementPresented()
}

func (a *App) ManagementView(c *ui.Context) {
	if !a.managementReadVisible(c) {
		a.HideManagementRead()
	} else if a.managementSection == managementAccount && !a.managementReloginGuide {
		if a.managementRevalidate {
			a.managementRevalidate = false
			a.requestAccountInventory()
		}
		a.readVisibleAccountInventory(c)
	}
	if a.managementSection == managementSessions && a.sessionSource == sessionSourceHerdr && !a.sessionStale && !c.WindowHidden() {
		if remaining := a.herdrSessions.statusFreshnessRemaining(a.Now()); remaining > 0 {
			c.After(remaining)
		}
	}
	if a.claudeTimelineSelection != nil && a.managementIsCLI() {
		a.closeClaudeTimeline()
		a.managementFocusTarget = "managementSessions"
	}
	selectedSession, showSession := a.selectedSession()
	if !showSession && (a.sessionActivity == nil || !a.sessionActivity.backToList) {
		a.closeSessionDetail()
	}
	if preview := a.sessionActivity; preview != nil && !preview.current.canRefresh() {
		a.CloseSessionActivity()
	}
	if a.managementAutomaticRead && (showSession || a.sessionActivity != nil || a.claudeParentRead != nil || a.claudeTimelineSelection != nil) {
		a.cancelManagementRead()
	}
	if showSession && a.sessionActivity == nil {
		c.OnShortcut(0, ui.KeyEscape, func() {
			if !c.ShortcutRepeated() {
				a.returnFromSessionDetail()
			}
		})
	}
	if a.managementSection == managementProject && a.pinPreview != nil {
		c.OnShortcut(0, ui.KeyEscape, a.closeProjectPinPreview)
	}
	if a.managementSection == managementProfiles && (a.profileOperation != nil || a.profileEdit != nil) {
		c.OnShortcut(0, ui.KeyEscape, func() {
			if c.ShortcutRepeated() {
				return
			}
			if a.profileOperation != nil {
				a.dismissProfileOperation()
			} else {
				a.closeProfileEditor()
			}
		})
	}
	if !showSession && a.sessionActivity == nil && a.claudeParentRead == nil && a.claudeTimelineSelection == nil {
		c.OnShortcut(ui.Cmd, ui.KeyR, func() {
			if !c.ShortcutRepeated() && a.managementReadVisible(c) {
				a.refreshManagementTab(c)
			}
		})
	}
	background := a.effectiveOverviewBackground(c)
	t := overviewTheme(c, background)
	if background == OverviewWhiteText || background == OverviewGlass {
		t.Surface = t.Surface.Mix(t.SurfaceHover, .65)
		t.Background = t.Background.Mix(t.Surface, .65)
		t.TextMuted = t.TextMuted.Mix(t.Text, .20)
		t.Warning = t.Warning.Mix(t.Text, .62)
	} else if background == OverviewTranslucent && !t.Dark {
		t.TextMuted = t.TextMuted.Mix(t.Text, .18)
		t.Warning = t.Warning.Mix(t.Text, .25)
	}
	c.SetTheme(t)
	lang, font := "en", ""
	if a.Japanese {
		lang = "ja"
		font = "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP"
	}
	demo := !a.managementIsCLI() && !a.standaloneClaudeParent() && a.managementBatchRelogin == nil &&
		(a.sessionActivity == nil || !a.sessionActivity.fromDesktopLink)
	notice := ""
	if demo {
		if a.switchApplying || a.switchResult != nil {
			notice = "managementOperation"
		} else if a.desktopLink.open != nil && a.managementSection == managementSessions && a.managementFixtureTool() == "codex" {
			notice = "managementDemoAccounts"
		}
	}
	root := ui.Column(c).Fill().Lang(lang).Font(font).TextColor(t.Text)
	railWidth := managementRailWidth(c)
	rail := railWidth > 0
	if rail {
		root.Grid().ColumnTracks(ui.Fixed(railWidth), ui.Fr(1)).RowTracks(ui.FitContent(), ui.Fr(1))
	}
	overviewPanelBackground(c, root, background)
	switch background {
	case OverviewStandard:
		root.Background(t.Surface)
	case OverviewTranslucent:
		root.Background(t.Surface.Mix(t.Background, .35).Alpha(.84))
	case OverviewWhiteText:
		root.Background(t.SurfaceHover.Mix(t.Background, .35).Alpha(.87))
	case OverviewGlass:
		root.Background(t.SurfaceHover.Alpha(.46))
	}
	root.Children(func() {
		if background == OverviewGlass {
			overviewGlassBezel(c)
		}
		header := ui.Column(c.Key("management-header")).FillWidth()
		if rail {
			header.ColumnStart(1).ColumnSpan(2).RowStart(1)
		}
		header.Children(func() {
			bar := c.TitleBar()
			row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).
				Padding(t.Space(1), bar.Right+t.Space(3), t.Space(1), bar.Left+t.Space(3))
			if bar != (ui.TitleBar{}) {
				row.MinHeight(max(bar.Height, bar.Bottom)).DragWindow()
			}
			row.Children(func() {
				if a.projectAccountReturn != nil {
					back := managementIconAction(c.Key(projectAccountBackFocus), "back", a.text("projectAccountBack")).
						FocusBind(&a.managementFocusTarget, projectAccountBackFocus).HandleInput(ignoreRepeatedActivation).OnClick(a.returnToProjectAccountOrigin)
					back.OnShortcut(0, ui.KeyEscape, func() {
						if c.ShortcutRepeated() {
							return
						}
						if a.managementPlanDetails {
							a.closeManagementPlanDetails()
						} else {
							a.returnToProjectAccountOrigin()
						}
					})
				} else if a.ReturnOverview != nil {
					back := managementIconAction(c.Key("management-overview"), "back", a.text("managementOverview")).
						FocusBind(&a.managementFocusTarget, "management-overview").OnClick(a.ReturnOverview)
					if a.managementPlanDetails {
						back.OnShortcut(0, ui.KeyEscape, a.closeManagementPlanDetails)
					}
				}
				ui.Row(c).Grow(1).MinWidth(0).Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					ui.Text(c, a.managementHeading(rail)).Bold().FontSize(t.Rem(1.15)).Role(ui.RoleHeading).Level(1)
					if a.managementIsCLI() && a.managementSection != managementSettings {
						ui.Text(c, a.text("liveCompact")).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Tooltip(a.text("managementCLI"))
					} else if demo && notice == "" {
						ui.Text(c, a.text("managementDemo")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					}
				})
				if a.managementSection == managementAccount && a.managementIsCLI() {
					a.accountInventoryStatus(c)
				}
			})
			if notice != "" {
				ui.Text(c, a.text(notice)).
					FillWidth().Padding(0, t.Space(3), t.Space(1)).TextColor(t.Warning).FontSize(t.Rem(.85))
			}
			if a.Collector != nil && a.managementCollectionPinned() {
				role, color := ui.RoleStatus, t.TextMuted
				if a.collectionWarned() || a.collectionState == "clearFailed" || a.collectionState == "prefsFailed" || a.collectionState == "unavailable" {
					role, color = ui.RoleAlert, t.Warning
				}
				ui.Text(c, a.collectionStatus()).
					FillWidth().Padding(0, t.Space(3), t.Space(1)).FontSize(t.Rem(.8)).TextColor(color).Role(role)
			}
		})
		activeTab, tabLabel := a.managementTabs(c.Key("management-tabs"), rail)
		panel := ui.Column(c.Key("management-panel")).Grow(1).FillWidth().Role(ui.RoleTabPanel).Label(tabLabel)
		fill := t.Background
		if t.Dark && !c.Preferences().HighContrast {
			fill = fill.Mix(t.Surface, .4)
		}
		if background != OverviewStandard {
			fill = fill.Alpha(.12)
		}
		panel.Background(fill)
		if rail {
			panel.ColumnStart(2).RowStart(2).MinWidth(0).MinHeight(0)
		}
		activeTab.Controls(panel)
		panel.Children(func() {
			if a.managementSection != managementAccount || a.managementReloginGuide {
				// A review started from the account table waits in Overview.
				ui.Box(c).FillWidth().Padding(0, t.Space(3), t.Space(1)).Children(func() { a.managementQuickSwitchNotice(c) })
			}
			if (a.managementSection != managementAccount || a.managementReloginGuide) && (a.switchApplying || a.switchResult != nil) {
				label := "switchLast"
				if a.switchApplying {
					label = "switchApplying"
				}
				ui.Row(c).FillWidth().Padding(0, t.Space(3), t.Space(1)).Children(func() {
					ui.Button(c.Key("management-operation"), a.text(label)).OnClick(func() { a.setManagementSection(managementAccount) })
				})
			}
			_, edge := overviewRaisedSurface(c, background)
			ui.Divider(c).Background(edge)
			if run := a.claudeParentRead; run != nil {
				a.claudeParentSavedView(c, run)
				return
			}
			if selection := a.claudeTimelineSelection; selection != nil {
				a.claudeTimelineView(c, selection)
				return
			}
			if preview := a.sessionActivity; preview != nil && preview.backToList {
				ui.Box(c).FillWidth().Grow(1).Children(func() { preview.contentView(c, ui.Transparent) })
				return
			}
			if showSession {
				if a.sessionActivity != nil {
					a.sessionActivityView(c, selectedSession, a.sessionActivity)
				} else {
					a.sessionDetailView(c, selectedSession)
				}
				return
			}
			ui.Scroll(c.Key("management-content")).TrackScroll(&a.managementScroll).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(t.Space(2), t.Space(3), t.Space(3)).Gap(t.Space(2)).Children(func() {
					if a.standaloneClaudeParent() && a.managementSection != managementSessions {
						ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted).Role(ui.RoleStatus)
						return
					}
					a.browserReloginHeader(c)
					switch a.managementSection {
					case managementAccount:
						a.managementAccountView(c)
					case managementSessions:
						a.managementSessionsView(c)
					case managementProject:
						a.managementProjectView(c)
					case managementSettings:
						a.managementSettingsView(c)
					case managementProfiles:
						a.managementProfilesView(c)
					case managementCompanions:
						a.managementCompanionsView(c)
					}
				})
			})
		})
	})
	if a.projectAccountReturn != nil && !a.managementPlanDetails {
		c.OnShortcut(0, ui.KeyEscape, a.returnToProjectAccountOrigin)
	} else if a.managementAccountDetailReplaces(c) && !a.managementPlanDetails {
		// Details that replaced the table lead back to it first.
		c.OnShortcut(0, ui.KeyEscape, func() {
			if !c.ShortcutRepeated() {
				a.closeManagementAccountDetail()
			}
		})
	}
	// Embedded activity views own their own return route, even when focus is
	// on a management header outside their shortcut scope.
	if a.claudeParentRead == nil && a.claudeTimelineSelection == nil && a.sessionActivity == nil &&
		(a.ReturnOverview != nil || a.managementBatchRelogin != nil) {
		c.OnShortcut(0, ui.KeyEscape, func() {
			if c.ShortcutRepeated() {
				return
			}
			if a.managementBatchRelogin != nil {
				a.closeBatchReloginDemo()
			} else if a.ReturnOverview != nil {
				a.ReturnOverview()
			}
		})
	}
}

func (a *App) refreshManagementTab(c *ui.Context) {
	if !a.managementIsCLI() {
		return
	}
	switch a.managementSection {
	case managementAccount:
		a.readAccountInventory(true)
	case managementProject:
		if !a.managementProjectEditing {
			a.readManagement()
		}
	case managementSettings:
		a.readVisibleManagement(c, true)
	case managementProfiles:
		a.readProfiles()
	case managementCompanions:
		a.readCompanions()
	}
}

func (a *App) managementCollectionPinned() bool {
	// Keep progress and failures visible while the App tab's settings scroll.
	return a.managementSection != managementSettings || a.collectionWarned() || a.collectionBusy ||
		(a.collectionState != "stopped" && a.collectionState != "demo")
}

func (a *App) managementSelectedAccount() Account {
	key := a.ManagementAccount
	if key == "" && !a.managementIsCLI() {
		key = a.selected
	}
	for _, row := range a.Accounts {
		if row.key() == key {
			return row
		}
	}
	return Account{}
}

// fixtureBindings shows the demo bindings in the Project table. A binding
// whose store is absent keeps the path it would use below the state word.
func (a *App) fixtureBindings(c *ui.Context) {
	rows := make([]bindingRow, 0, len(a.fixture.pins))
	for _, pin := range a.fixture.pins {
		state := storeListed
		if pin.missing {
			state = storeMissing
		}
		rows = append(rows, bindingRow{
			state:     state,
			directory: pin.directory, accounts: []string{"claude / " + pin.account},
			mode: a.text("bindingMode:" + pin.mode), stores: []bindingStore{{path: pin.store}},
		})
	}
	a.bindingsTable(c, a.text("projectBindings"), rows, a.text("pathFixture"), "")
}

func (a *App) managementEnabled() bool { return !a.live || a.Reader != nil }

func (a *App) credentialSummary(row Account) string {
	if a.live && row.Credential == "ok" {
		return a.text("authOK")
	}
	if a.live && row.Tool == "codex" && row.Credential == "" {
		return a.text("authDeadlineUnavailable")
	}
	return a.authBadge(row)
}

func (a *App) reloginDeadlineLabel(row Account) string {
	return a.reloginDeadlineText(row, exactForm)
}

// reloginDeadlineText writes the saved login deadline in the chosen form: the
// exact one, or the short one for body text that keeps the exact time in its
// tooltip.
func (a *App) reloginDeadlineText(row Account, form timeForm) string {
	if deadline := a.reloginDeadlineValue(row, form); deadline != "" {
		return a.text("savedAuthDeadline") + ": " + deadline
	}
	return ""
}

// reloginDeadlineValue is the saved login deadline alone, or empty when a
// connected app has none to show.
func (a *App) reloginDeadlineValue(row Account, form timeForm) string {
	if !a.live || row.Credential == "" || row.ReloginBy.IsZero() {
		return ""
	}
	return secondsTime(row.ReloginBy, form)
}

// savedCredentialState is the saved credential's state and deadline: the
// listing's for a connected app, and the fixture's in the demo. It is the
// credential itself, whichever store the row's warnings use.
func (a *App) savedCredentialState(row Account) (state string, deadline time.Time) {
	if !a.live {
		fixture := a.fixture.auth[row.key()]
		return fixture.state, fixture.by
	}
	return row.Credential, row.ReloginBy
}

// savedCredentialExpired reports whether the row's saved credential has expired
// at now (the demo reads the fixture's state); the managed-login routes note uses it.
func (a *App) savedCredentialExpired(row Account, now time.Time) bool {
	state, deadline := a.savedCredentialState(row)
	return savedStateExpired(state, deadline, now)
}

// savedAuthWarningState is the saved credential's state for a row whose
// warnings come from it, and no state for any other row.
func (a *App) savedAuthWarningState(row Account) (state string, deadline time.Time) {
	state, deadline = a.savedCredentialState(row)
	if a.live && savedCredentialForReloginWarning(row) == "" {
		state = ""
	}
	return state, deadline
}

// savedAuthWarningExpired reports whether the saved credential the row's
// warnings use has expired at now; the detail band uses it.
func (a *App) savedAuthWarningExpired(row Account, now time.Time) bool {
	state, deadline := a.savedAuthWarningState(row)
	return savedStateExpired(state, deadline, now)
}

// savedStateExpired reports a stale saved credential, or an expiring one whose
// deadline is behind now.
func savedStateExpired(state string, deadline, now time.Time) bool {
	return state == "stale" || state == "expiring" && !deadline.IsZero() && !deadline.After(now)
}

func (a *App) savedExpiryText(row Account, form timeForm) string {
	if deadline := a.reloginDeadlineText(row, form); deadline != "" {
		return deadline
	}
	return a.noSavedExpiry(row, "savedAuthNoEstimate")
}

// savedExpiryValue is savedExpiryText as the value of the expiry row: the
// deadline alone, or None.
func (a *App) savedExpiryValue(row Account, form timeForm) string {
	if deadline := a.reloginDeadlineValue(row, form); deadline != "" {
		return deadline
	}
	return a.noSavedExpiry(row, "factNone")
}

// noSavedExpiry says, with the word none names, that the row has no saved
// expiry estimate, and why for Codex; a connected Codex row without a saved
// credential says nothing.
func (a *App) noSavedExpiry(row Account, none string) string {
	if row.Tool != "codex" {
		return a.text(none)
	}
	if a.live && row.Credential == "" {
		return ""
	}
	return a.joinParts(a.text(none), a.text("codexSavedAuthNoEstimate"))
}

func (a *App) credentialCheckedLabel(row Account) string {
	return a.credentialCheckedText(row, exactForm)
}

func (a *App) credentialCheckedText(row Account, form timeForm) string {
	if checked := a.credentialCheckedValue(row, form); checked != "" {
		return a.text("authCheckedAt") + ": " + checked
	}
	return ""
}

// credentialCheckedValue is when the saved credential was checked, alone, or
// empty when a connected app has no check to show.
func (a *App) credentialCheckedValue(row Account, form timeForm) string {
	at := retainedManagementTime(row.SavedAuthObservedAt, a.accountObservedAt)
	if !a.live || row.Credential == "" || at.IsZero() {
		return ""
	}
	return secondsTime(at, form)
}

func (a *App) codexLoginLabel(row Account) string {
	switch row.managedLogin.stateAt(a.Now()) {
	case codexLoginSignedIn:
		return a.text("codexLoginSignedIn")
	case codexLoginRequired:
		return a.text("codexLoginRequired")
	default:
		return a.text("codexLoginUnverified")
	}
}

func (a *App) loginStatusDescription(row Account) string {
	return a.loginStatusText(row, exactForm)
}

func (a *App) loginStatusText(row Account, form timeForm) string {
	status := a.text("authSessionState")
	if !a.live {
		return status
	}
	if row.Tool == "codex" {
		status = a.joinParts(a.text("codexManagedLogin"), a.codexLoginLabel(row))
	}
	if evidence := a.quotaAuthenticationEvidence(row, form); evidence != "" {
		status = a.joinParts(status, evidence)
	}
	return status
}

// loginStatusFact is loginStatusText as a row of the Reading and
// authentication table: the running session, or Codex's App Server login.
func (a *App) loginStatusFact(row Account, form timeForm) (label, value string) {
	label, value = a.text("factSession"), a.text("factSessionUnknown")
	if row.Tool == "codex" {
		label, value = a.text("factAppServerLogin"), a.codexLoginLabel(row)
	}
	if evidence := a.quotaAuthenticationEvidence(row, form); evidence != "" {
		value = a.joinParts(value, evidence)
	}
	return label, value
}

// quotaAuthenticationEvidence names the quota request that accepted the
// login, with its time, or is empty.
func (a *App) quotaAuthenticationEvidence(row Account, form timeForm) string {
	at := a.quotaAuthenticationAt(row, a.Now())
	if at.IsZero() {
		return ""
	}
	evidence := a.text("quotaRequestAuthAccepted")
	if row.LiveFileStatus == quotaLiveFileSampled {
		evidence = a.text("quotaLiveFileSampled")
	}
	return a.joinParts(evidence, secondsTime(at, form))
}

func (a *App) quotaAuthenticationAt(row Account, now time.Time) time.Time {
	if !a.live || (row.QuotaState != "sampled" && row.QuotaState != "credential_changed") ||
		row.RequestAuthentication != "" || row.Usage == nil || row.Usage.Source != "cache" ||
		len(row.Usage.Windows) == 0 || row.QuotaObservedAt.After(now) || a.preSwitchUsage(row) {
		return time.Time{}
	}
	at := row.quotaResponseAt(now)
	if row.LiveFileStatus == quotaLiveFileSampled &&
		(a.collectionState != "collecting" || a.quotaReadingHeld(row) || responseTooOld(at, now) ||
			a.accountPartial || a.accountInventory.watchConflict || a.accountInventory.status != "") {
		return time.Time{}
	}
	return at
}

func (a *App) hasFileQuotaAuthentication(row Account, now time.Time) bool {
	return row.LiveFileStatus == quotaLiveFileSampled && !a.quotaAuthenticationAt(row, now).IsZero()
}

func (a *App) sharedLoginDescription(row Account) string {
	return a.sharedLoginText(row, exactForm)
}

// sharedLoginText describes the shared login's selection and deadline in the
// chosen form.
func (a *App) sharedLoginText(row Account, form timeForm) string {
	updated, deadline := a.sharedLoginParts(row, form, false)
	if updated == "" {
		return deadline
	}
	return a.joinParts(a.joinParts(a.text("claudeSharedLoginUpdated"), updated), deadline)
}

// sharedLoginFacts is sharedLoginText as the values of the shared login
// rows: when the shared login was updated and its expiry.
func (a *App) sharedLoginFacts(row Account, form timeForm) (updated, deadline string) {
	return a.sharedLoginParts(row, form, true)
}

// sharedLoginParts is the shared login's update time, empty when none was
// selected, and its expiry, with the words a label would say unless bare.
// Both are empty for a row without a shared login to describe.
func (a *App) sharedLoginParts(row Account, form timeForm, bare bool) (updated, deadline string) {
	selected := row.SharedConfigLoginAt
	if selected.IsZero() && (row.SharedLoginObservation == nil || row.SharedLoginObservation.withdrawn) {
		return "", ""
	}
	deadline = a.claudeDeadlineWords(row.SharedLoginObservation.checked(row.Tool, row.SharedConfigLoginAt, a.Now()), form, bare)
	if !selected.IsZero() {
		updated = minuteTime(selected, form)
	}
	return updated, deadline
}

func (a *App) credentialDescription(row Account) string {
	return a.credentialText(row, exactForm)
}

// credentialText is the row's credential description in the chosen form.
func (a *App) credentialText(row Account, form timeForm) string {
	var fields []string
	if deadline := a.ordinaryClaudeDeadlineText(a.ordinaryClaudeRowDeadline(row), form); deadline != "" {
		fields = append(fields, deadline)
	}
	if shared := a.sharedLoginText(row, form); shared != "" {
		fields = append(fields, shared)
	}
	fields = append(fields, a.text("authSnapshot")+": "+a.credentialSummary(row))
	if a.reloginApprovalPending(row) {
		fields = append(fields, a.text("reloginBrowserPending"))
	}
	if a.ordinaryClaudeReloginDue(row) {
		fields = append(fields, a.text("reloginOrdinaryClaudeDue"))
	}
	if expiry := a.savedExpiryText(row, form); expiry != "" {
		fields = append(fields, expiry)
	}
	// The note says the shared login still works, which a rejected one does not.
	if a.live && usesClaudeSharedLoginForWarning(row) && a.savedCredentialExpired(row, a.Now()) && !a.sharedLoginRejected(row) {
		fields = append(fields, a.text("savedAuthRoutesNote"))
	}
	if checked := a.credentialCheckedText(row, form); checked != "" {
		fields = append(fields, checked)
	}
	login := a.loginStatusText(row, form)
	if a.live && row.Tool == "codex" {
		fields = slices.Insert(fields, 0, login)
	} else {
		fields = append(fields, login)
	}
	return a.joinParts(fields...)
}
