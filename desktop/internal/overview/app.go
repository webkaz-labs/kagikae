package overview

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

type App struct {
	// home is the user's home folder, for showing the paths under it as ~/…;
	// empty when unknown.
	home                     string
	overviewAppearancePrefs  *OverviewAppearancePreferences
	overviewAppearanceNotice string
	overviewBackground       OverviewBackground
	menuBarQuotaPrefs        *MenuBarQuotaPreferences
	menuBarQuotaTarget       menuBarQuotaTarget
	menuBarQuotaDraft        menuBarQuotaMode
	menuBarQuotaNotice       string
	menuBarQuotaColored      bool
	menuBarQuotaRemaining    bool

	quotaHandoff        runner.QuotaHandoff
	persistentKae       *persistentKae
	accountList         ui.ListState
	chatGPT             chatGPTApps
	palette             overviewPalette
	paletteOpener       string
	paletteRepeatEnter  bool
	historyInvalid      bool
	cliIntent           bool
	overviewStarted     bool
	overviewHidden      bool
	overviewPending     bool
	reopenQuotaPending  bool
	watchRefreshPending bool
	// watchHoldRefresh remembers the inventory of the listing whose held rows
	// last asked the watch for a stdin refresh. Another listing with the same
	// inventory does not ask again; a scheduled snapshot and a new watch
	// generation forget it.
	watchHoldRefresh     holdRefresh
	watchAccountReadback bool
	watchMarksRefresh    bool
	trayQuotaPending     bool
	// trayReadFailed records a failed menu bar read, which shows no failure of
	// its own, until a read replaces the rows.
	trayReadFailed            bool
	detailQuotaPending        bool
	switchUsageAfter          time.Time
	quotaSwitchVersion        uint64
	switchFutureUsage         map[switchUsageObservation]struct{}
	foregroundAttempt         time.Time
	previousOverview          *PreviousOverviewSnapshot
	previousOpen              bool
	Collector                 *Collector
	collectionPrefs           CollectionPreferences
	confirmClearHistory       bool
	collectionEnabled         bool
	collectionGeneration      uint64
	collectionBusy            bool
	collectionState           string
	sharedClaudeUsage         *Reading
	sharedClaudeOpen          bool
	isolatedSelections        map[string]string
	claudePlaintext           []string
	claudeLoginMismatch       *claudeLoginMismatch
	claudePlaintextMovedFiles []claudePlaintextMovedFile
	collectionWarning         bool // preferences could not be saved
	watchWarning              bool // the watch warned; cleared when one reports
	collectionCancel          context.CancelFunc
	collectionDone            chan struct{}
	automaticRenewal          automaticRenewal
	claudeRenewal             automaticRenewal
	renewalPresented          bool
	renewalReadAt             time.Time
	appRelease, appRevision   string
	cliVersionReader          *Reader
	cliVersion                cliVersion

	// ChooseFolder opens the system's folder dialog at start and later calls
	// done once, with an empty path for a dismissed dialog.
	ChooseFolder  func(start string, done func(path string, err error))
	projectFolder projectFolderState

	Japanese                         bool
	Accounts                         []Account
	Now                              func() time.Time
	ThemeChanged                     func(int)
	OverviewBackgroundChanged        func()
	Dismiss                          func()
	Manage                           func()
	ReturnOverview                   func()
	OpenActivity                     func()
	CloseActivity                    func()
	MenuBarQuotaChanged              func()
	SessionWaitChanged               func(bool)
	ClaudeSessionSnapshotDismissed   func()
	ManagementAccount                string
	SessionTool                      string
	managementCLI                    bool
	fixture                          managementFixture
	Reader                           *Reader
	Switcher                         *Switcher
	switchRestartAccount             string
	managementSwitchMode             switchMode
	switchPlan, switchResult         *switchOutcome
	switchRunningTarget              switchTarget
	switchStage                      runner.OperationStage
	switchTurnWaitSince              time.Time
	switchStop                       *switchStopControl // nil outside a restarting Codex switch
	switchStopLate                   bool               // the last result applied after its wait was asked to stop
	switchPreviewing, switchApplying bool
	switchCancel                     context.CancelFunc
	switchGeneration                 uint64
	quickSwitchOpen                  bool
	switchConversationsGrew          bool
	quickSwitchAuto                  bool
	quickSwitchPrevious              switchTarget
	quickSwitchBackSpaceDown         bool
	quickSwitchTarget                *switchTarget
	quickSwitchSource                string
	quickSwitchReturnFocus           string
	quickSwitchDetails               bool
	quickSwitchReviewStale           bool
	quickSwitchReadStatus            string
	quickSwitchObservedSelection     switchTarget
	quickSwitchReadCancel            context.CancelFunc
	managementPlanDetails            bool
	quickSwitchScroll                ui.ScrollState
	accountPartial                   bool
	accountObservedAt                time.Time
	claudeLoginWithdrawnAt           time.Time
	accountInventory                 accountInventoryRead
	savedAuth                        *savedAuthCheck
	officialQuotaRun                 runner.ReadRun
	officialQuotaPresented           func() bool
	officialQuotaCheck               *officialQuotaCheck
	quotaPeriod                      *quotaPeriodFetch
	quotaPeriodView                  int
	quotaPeriodRange                 int
	// quotaPeriodPoint is the chosen observation per window of the period chart.
	quotaPeriodPoint          map[string]time.Time
	officialQuotaDone         chan struct{}
	Project                   string
	pinAccount                string
	pinPreview                *projectPinPreview
	pinOperation              *projectPinOperation
	pinResults                map[string]*projectPinOperation
	pinCreate                 *projectPinCreate
	management                *managementResult
	managementSettingsReading *managementResult
	managementSection         managementSection
	managementScopeHelpOpen   bool
	managementToolDetailsOpen bool
	managementFocusTarget     string
	pinApplyControl           ui.Handle
	pinReadFocusRing          bool
	managementOrigin          string
	managementReloginGuide    bool
	// managementAccountDetail shows the selected account's details in place of
	// the account table on a page without room for both side by side.
	managementAccountDetail bool
	// quickSwitchFromManagement marks a switch started from the account
	// table, whose review opens in Overview.
	quickSwitchFromManagement bool
	// managementOverviewDetail is the account whose Overview details open when
	// Management returns to Overview.
	managementOverviewDetail     string
	managementReloginOptionsOpen bool
	reloginGuideGeneration       uint64
	// claudeSelectionGeneration and codexSelectionGeneration advance when a
	// refresh changes the tool's recorded selection or its registration;
	// global reviews bind to them.
	claudeSelectionGeneration uint64
	codexSelectionGeneration  uint64
	managementBatchRelogin    *batchReloginDemo
	managementReloginHelpOpen bool
	reloginGuideReturnPending bool
	reloginGuideOrigin        reloginGuideOrigin
	reloginOverviewOpen       bool
	reloginOverviewAll        bool
	inlineReloginKey          string
	inlineReloginAnchor       ui.Rect
	browserRelogin            *browserRelogin
	chromeMapping             *chromeMapping
	browserApprovalOutcomes   map[string]*browserRelogin
	// claudeApprovedAt is when this app confirmed each Claude account's last
	// managed Apply; the "Approval needed" word and the key's warning color wait
	// for a later check.
	claudeApprovedAt             map[string]time.Time
	savedOrdinaryCodexApproval   *browserRelogin
	projectAccountReturn         *projectAccountReturn
	managementScroll             ui.ScrollState
	revealSessionKey             string
	sessionDetail                sessionIdentity
	sessionDetailOrigin          sessionIdentity
	sessionDetailScroll          ui.ScrollState
	sessionChildrenOpen          bool
	sessionIdentifiersOpen       bool
	callerActivityID             string
	callerActivityManagedHome    bool
	openCallerActivity           func(*ActivityPreview) (func(context.Context) currentactivity.Result, func())
	publishCallerActivity        func(func())
	sessionActivity              *ActivityPreview
	sessionActivityGeneration    uint64
	desktopLink                  desktopLinkSelection
	claudeParentBinding          *claudeParentBinding
	claudeParentPresented        func() bool
	claudeParentRead             *claudeParentRead
	claudeParentWorker           *claudeParentRead
	claudeChildWorker            *claudeChildRead
	claudeChildAttempted         bool
	claudeParentRowOpen          bool
	claudeTimeline               ActivityPreview
	claudeTimelineSelection      *claudeTimelineSelection
	claudeFixtureObservation     *claudeSessionObservation
	claudeSessionSnapshot        claudeSessionObservation
	claudeLive                   claudeSessionsReading
	claudeFixtureStep            claudeFixtureStep
	claudeSessionListDetailsOpen bool
	claudeSessionFilter          string
	managementLoading            bool
	managementCancel             context.CancelFunc
	managementGeneration         uint64
	managementRequestedScope     managementScope
	managementAutomaticRead      bool
	managementPresented          func() bool
	managementRevalidate         bool
	// profilesReading, profileEdit and profileOperation are the Profiles
	// page's list, open form and change (profiles.go).
	profilesReading  profilesReading
	profileEdit      *profileEditor
	profileOperation *profileOperation
	// companionsReading is the Companions page's reading (companions.go).
	companionsReading            companionsReading
	managementProjectEditing     bool
	sessions                     *sessionReport
	adoption                     claudeSessionsReading
	switchResultAt               time.Time
	herdrSessions                *herdrSessionReport
	sessionSource                string
	sessionSourceDetailsOpen     bool
	claudeSessionsNotesOpen      bool
	sessionControlsOpen          bool
	sessionFilter                string
	herdrExpectedSessionID       string
	herdrCallerPresent           bool
	sessionState                 string
	sessionLoading, sessionStale bool
	sessionCancel                context.CancelFunc
	sessionDone                  chan struct{}
	sessionGeneration            uint64
	sessionExpiry                *time.Timer
	sessionWaitShortcutFocus     bool
	closed                       bool
	detailOpen                   bool
	selectedAccountButton        ui.Handle
	focusTarget                  string
	revealAccountKey             string
	forecastOpen                 bool
	forecastDetail               forecastDetailRoute
	forecastRevealKey            string
	forecastReturnEvent          string
	forecastList                 ui.ListState
	listScroll                   ui.ScrollState
	Publish                      func(func())
	LiveSource                   Source
	DemoSource                   Source
	ShortcutStatus               ShortcutStatus
	ShortcutAssignedKeys         string
	ThemeIndex                   int
	accountSearchOpen            bool
	accountQuery                 string
	filter                       string
	selected                     string
	loading                      bool
	failed                       bool
	live                         bool
	cancel                       context.CancelFunc
	watchRefreshTimer            func(time.Duration) (<-chan time.Time, func()) // tests replace it
	watchTimer                   func(time.Duration) (<-chan time.Time, func()) // tests replace it
	watchRestart                 watchRestart
}

func New(japanese bool) *App {
	a := &App{Japanese: japanese, Now: time.Now, sessionSource: sessionSourceManaged}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		a.home = home
	}
	a.Accounts = demo(a.Now())
	a.fixture = demoManagement(a.Now())
	a.selected = a.Accounts[0].key()
	a.DemoSource = func(context.Context) ([]Account, error) { return demo(a.Now()), nil }
	return a
}

// NewWithHerdrCaller captures launch context once; presence is not CLI validation.
func NewWithHerdrCaller(japanese bool, expectedSessionID string, callerPresent bool) *App {
	a := New(japanese)
	a.herdrExpectedSessionID = expectedSessionID
	a.herdrCallerPresent = callerPresent && expectedSessionID != ""
	return a
}

func (a *App) Close() {
	a.closed = true
	a.cancelWatchRestart()
	a.cancelQuotaPeriod()
	for _, renewal := range []*automaticRenewal{&a.automaticRenewal, &a.claudeRenewal} {
		if request := renewal.request; request != nil {
			request.cancel()
		}
	}
	for _, renewal := range []*automaticRenewal{&a.automaticRenewal, &a.claudeRenewal} {
		if request := renewal.request; request != nil {
			<-request.done
		}
	}
	a.closeCLIVersion()
	if action := a.browserRelogin; action != nil && action.cancel != nil {
		action.cancel()
		<-action.done
	}
	a.projectAccountReturn = nil
	a.DismissClaudeSessionSnapshot()
	a.CloseOverview()
	a.stopChatGPT()
	a.DismissClaudeParent()
	a.DismissProjectPinPreview()
	a.quotaHandoff.Close()
	a.CloseSessionActivity()
	if a.CloseActivity != nil {
		a.CloseActivity()
	}
	a.invalidateSwitchPreview()
	a.invalidateSessions()
	if a.sessionDone != nil {
		<-a.sessionDone
	}
	if a.collectionCancel != nil {
		a.collectionCancel()
	}
	if a.Collector != nil {
		a.Collector.Close()
		if a.collectionDone != nil {
			<-a.collectionDone
		}
	}
	if a.officialQuotaDone != nil {
		<-a.officialQuotaDone
	}
	a.CloseManagement()
	if parent := a.claudeParentWorker; parent != nil {
		<-parent.done
		a.claudeParentWorker = nil
	}
	if child := a.claudeChildWorker; child != nil {
		<-child.done
		a.claudeChildWorker = nil
	}
}

func (a *App) QuotaHandoff() *runner.QuotaHandoff { return &a.quotaHandoff }

func (a *App) CloseOverview() {
	a.closeInlineRelogin()
	a.clearOverviewTransientState()
	a.cancelQuickSwitchRead()
	a.accountInventory.cancelRead()
	a.cancelOverviewRead()
}

func (a *App) cancelOverviewRead() {
	if a.quickSwitchReadStatus == "quickSwitchReading" && a.quickSwitchReadCancel == nil {
		a.quickSwitchReadStatus = ""
	}
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.loading = false
	a.reopenQuotaPending = false
	a.watchRefreshPending = false
	a.trayQuotaPending = false
	a.detailQuotaPending = false
}

func (a *App) chooseFilter(tool string) {
	a.filter = tool
	if tool != "" && tool != "claude" {
		a.cancelOfficialQuotaCheck()
	}
	a.reconcile()
}

func (a *App) reconcile() {
	rows := a.visibleAccounts()
	for _, row := range rows {
		if row.key() == a.selected {
			return
		}
	}
	a.cancelAccountDetailChecks()
	a.detailOpen = false
	a.selected = ""
	if len(rows) > 0 {
		a.selected = rows[0].key()
	}
}

func (a *App) refresh(live bool) {
	a.refreshOverview(live, false)
}

func (a *App) refreshOverview(live, cachedOnly bool) {
	if a.closed || a.mutationRunning() || a.collectionBusy {
		return
	}
	defer a.notifyMenuBarQuotaChanged()
	if !live {
		a.invalidateSwitchPreview()
		a.accountInventory.reset()
		a.automaticRenewal.reset()
		a.claudeRenewal.reset()
		a.renewalPresented = false
		a.CloseOverview()
		a.DismissClaudeSessionSnapshot()
		a.DismissClaudeParent()
		a.cliIntent = false
		a.isolatedSelections = nil
		a.switchRestartAccount = ""
		a.managementSwitchMode = switchShared
		a.historyInvalid = true
		a.overviewPending = false
		a.discardPrevious()
	} else {
		a.connectOverview()
		a.readAutomaticRenewal()
	}
	if !live && a.Collector != nil {
		a.suspendCollection("demo")
	}
	if !live && (a.live || a.managementCLI) {
		a.CloseOverview()
		a.CloseManagement()
		a.discardManagementReadings()
		a.sessions = nil
		a.herdrSessions = nil
		a.sessionFilter = ""
		a.sessionControlsOpen = false
		a.sessionState = ""
		a.managementCLI = false
	}
	if a.closed || a.loading || a.Publish == nil {
		return
	}
	if live && (a.watchOwnsRefresh() || !cachedOnly && a.Collector != nil && a.Reader != nil) {
		a.readForeground(true)
		return
	}
	source := a.DemoSource
	if live {
		source = a.LiveSource
	}
	if source == nil && !(live && a.Reader != nil) {
		return
	}
	a.accountInventory.cancelRead()
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	if a.quickSwitchReadCancel == nil {
		a.quickSwitchReadStatus = ""
	}
	a.loading = true
	a.failed = false
	reader, publish, clock := a.Reader, a.Publish, a.Now
	cachedOnly = cachedOnly || a.localQuotaOnly()
	generation := a.collectionGeneration
	go func() {
		var rows []Account
		var err error
		var sharedClaudeUsage *Reading
		var isolatedSelections map[string]string
		var claudePlaintext []string
		var claudeLoginMismatch *claudeLoginMismatch
		partial := false
		if live && reader != nil {
			read := reader.accounts
			if cachedOnly {
				read = reader.cachedAccounts
			}
			result, readErr := read(ctx)
			rows, err, partial = result.accounts, readErr, result.partial
			sharedClaudeUsage = result.sharedClaudeUsage
			isolatedSelections = result.isolatedSelections
			claudePlaintext = result.claudePlaintext
			claudeLoginMismatch = result.claudeLoginMismatch
		} else {
			rows, err = source(ctx)
		}
		completedAt := clock()
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.collectionGeneration {
				return
			}
			a.loading = false
			a.overviewPending = false
			a.failed = err != nil
			if live && err != nil {
				a.withdrawClaudeLoginObservations(a.Accounts)
			}
			if a.quickSwitchReadCancel == nil {
				a.completeQuickSwitchRead(rows, partial, err)
			}
			if err == nil {
				if live {
					a.revalidateSwitchPreview(rows)
				}
				restoreProjectFocus := live && a.projectPinPlanActionFocused()
				keepReloginGuide := live && a.managementReloginGuide && strings.HasPrefix(a.managementOrigin, reloginGuidePrefix)
				a.CloseManagement()
				a.managementReloginGuide = keepReloginGuide
				a.discardManagementReadings()
				a.accountPartial = partial
				a.accountObservedAt = completedAt
				if live && partial {
					a.withdrawClaudeLoginObservations(rows)
				} else if live {
					a.reconcileClaudeLoginObservations(rows, cachedOnly || reader != nil)
					a.retainManagedLogins(rows, completedAt)
				}
				a.replaceOverview(rows)
				a.sharedClaudeUsage = sharedClaudeUsage
				a.isolatedSelections = isolatedSelections
				a.overviewPending = false
				a.live = live
				a.managementCLI = live
				if restoreProjectFocus {
					a.focusProjectRead()
				}
				a.reconcile()
				a.setClaudePlaintext(claudePlaintext)
				a.setClaudeLoginMismatch(claudeLoginMismatch)
			}
			cancel()
		})
	}()
}

func (a *App) openDetail(key string) {
	if a.detailOpen && a.selected == key {
		a.back()
		return
	}
	a.cancelAccountDetailChecks()
	a.selected = key
	a.detailOpen = true
	a.focusTarget = accountDrawerHeadingKey
	if a.overviewStarted {
		now := a.Now()
		for _, row := range a.Accounts {
			if row.key() == key && a.needsReadingRefresh(row, now) {
				a.readOverview(false, overviewReadDetail)
				break
			}
		}
	}
}

func (a *App) back() {
	a.cancelAccountDetailChecks()
	a.detailOpen = false
	a.focusTarget = "account:" + a.selected
	a.revealAccountKey = a.selected
}

func (a *App) CloseManagement() {
	a.switchRestartAccount = ""
	a.managementProjectEditing = false
	a.closeManagement(false)
}

func (a *App) HideManagement() {
	a.menuBarQuotaDraft = ""
	a.projectAccountReturn = nil
	a.CloseManagementWindow()
}

func (a *App) CloseManagementWindow() {
	a.switchRestartAccount = ""
	a.managementProjectEditing = false
	a.closeManagement(true)
}

func (a *App) closeManagement(keepSessionObservation bool) {
	a.DismissProjectPinPreview()
	a.confirmClearHistory = false
	a.claudeSessionFilter = ""
	a.managementReloginGuide = false
	a.managementBatchRelogin = nil
	a.discardBrowserReloginReview(false)
	a.managementSwitchMode = switchShared
	a.DismissClaudeParent()
	a.closeClaudeTimeline()
	if a.quickSwitchTarget == nil {
		a.invalidateSwitchPreview()
	}
	if keepSessionObservation {
		a.HideSessionPresentation()
	} else {
		a.clearDesktopLinkDraft()
		a.invalidateSessions()
	}
	a.cancelManagementRead()
	a.cancelCompanionsRead()
}

func (a *App) cancelManagementRead() {
	a.managementGeneration++
	if a.managementCancel != nil {
		a.managementCancel()
		a.managementCancel = nil
	}
	a.managementLoading = false
	a.managementAutomaticRead = false
	a.managementRequestedScope = managementScope{}
}

func (a *App) managementScope() managementScope {
	project := ""
	if absolutePath(a.Project) {
		project = a.Project
	}
	return managementScope{Tool: a.sessionTool(), Project: project}
}

// sessionTool is the tool of the session list and of the tool places:
// Claude or Codex, chosen on those pages and independent of the selected
// account. An entry from Overview fills in an unset choice
// (ensureSessionTool); until then it is Claude.
func (a *App) sessionTool() string {
	if a.SessionTool == "claude" || a.SessionTool == "codex" {
		return a.SessionTool
	}
	return "claude"
}

// ensureSessionTool fills in an unset tool choice when Management opens,
// so the choice stays put while the filter or the connection changes.
func (a *App) ensureSessionTool() {
	if a.SessionTool != "claude" && a.SessionTool != "codex" {
		a.SessionTool = a.defaultSessionTool()
	}
}

// defaultSessionTool is the tool a session page opens on without a choice:
// the Overview's Claude or Codex filter, Claude when a Claude observation is
// supplied, Codex with a connected CLI, otherwise Claude.
func (a *App) defaultSessionTool() string {
	switch {
	case a.filter == "codex" || a.filter == "claude":
		return a.filter
	case a.connectedClaudeParent() || a.claudeSessionSnapshot.supplied:
		return "claude"
	case a.Reader != nil:
		return "codex"
	default:
		return "claude"
	}
}

// SetManagementAccount selects the account of the Account page. It closes
// what belongs to the previous account (its switch plan and mode, re-login
// review and guide) and leaves the session page, its tool and the Project
// page's work in place.
func (a *App) SetManagementAccount(key string) {
	if a.ManagementAccount == key {
		return
	}
	a.confirmClearHistory = false
	a.managementReloginGuide = false
	a.managementBatchRelogin = nil
	a.discardBrowserReloginReview(false)
	a.managementSwitchMode = switchShared
	if a.quickSwitchTarget == nil {
		a.invalidateSwitchPreview()
	}
	if strings.HasPrefix(key, "codex/") && key != a.switchRestartAccount {
		a.switchRestartAccount = ""
	}
	a.ManagementAccount = key
}

func (a *App) setProject(path string) {
	if a.Project != path {
		a.CloseManagement()
		a.Project = path
		a.pinAccount = ""
		a.projectFolder.notice, a.projectFolder.chosenAs = "", ""
		a.dropPinCreateFor(path)
	}
}

func (a *App) readManagement() {
	if !a.canReadManagement() || a.managementLoading {
		return
	}
	a.clearDesktopLinkDraft()
	a.CloseManagementWindow()
	a.managementCLI = true
	a.startManagementRead(a.managementScope(), false)
}

func (a *App) canReadManagement() bool {
	return !a.closed && !a.mutationRunning() && !a.collectionBusy && a.Reader != nil && a.Publish != nil
}

func (a *App) settingsManagementReading() *managementResult {
	if a.managementSettingsReading != nil {
		return a.managementSettingsReading
	}
	return a.management
}

func (a *App) discardManagementReadings() {
	a.management = nil
	a.managementSettingsReading = nil
}

const managementRevalidationInterval = 30 * time.Second

func managementReadDelay(observedAt, now time.Time) time.Duration {
	if observedAt.IsZero() || now.Before(observedAt) {
		return 0
	}
	return max(0, managementRevalidationInterval-now.Sub(observedAt))
}

func (a *App) readVisibleManagement(c *ui.Context, retry bool) {
	if !a.managementReadVisible(c) || !a.canReadManagement() || !a.managementIsCLI() || (a.loading && !a.cliIntent) {
		return
	}
	scope := a.managementScope()
	var previous *managementResult
	switch a.managementSection {
	case managementSettings:
		// Settings shows kae's locations, and the tool places of the selected
		// directory when there is one to resolve them in.
		if scope.Project == "" || (scope.Tool != "claude" && scope.Tool != "codex") || a.currentProjectPinOperation() != nil {
			scope = managementScope{}
			previous = a.settingsManagementReading()
		} else if a.management != nil && a.management.Scope == scope {
			previous = a.management
		}
	case managementProject:
		if a.managementProjectEditing || a.currentProjectPinOperation() != nil {
			return
		}
		if a.management != nil {
			lastScope := a.management.Scope
			if scope.Project == "" || lastScope.Tool == scope.Tool && lastScope.Project == scope.Project {
				previous = a.management
			}
		}
		if previous == nil && scope.Project == "" {
			previous = a.managementSettingsReading
		}
	default:
		return
	}
	if a.managementLoading {
		if !a.managementAutomaticRead || a.managementRequestedScope == scope {
			return
		}
		a.cancelManagementRead()
	}
	if !retry && previous != nil {
		if !a.managementRevalidate {
			return
		}
		if delay := managementReadDelay(previous.ObservedAt, a.Now()); delay > 0 {
			c.After(delay)
			return
		}
	}
	a.managementRevalidate = false
	a.startManagementRead(scope, true)
}

func (a *App) startManagementRead(scope managementScope, automatic bool) {
	ctx, cancel := context.WithCancel(context.Background())
	a.managementCancel = cancel
	a.managementLoading = true
	a.managementAutomaticRead = automatic
	a.managementRequestedScope = scope
	generation := a.managementGeneration
	reader, publish := a.Reader, a.Publish
	go func() {
		result := reader.management(ctx, scope)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.managementGeneration {
				return
			}
			a.cancelManagementRead()
			if !a.managementIsCLI() || automatic && !a.managementWindowPresented() {
				return
			}
			appReading := automatic && a.managementSection == managementSettings && scope == (managementScope{})
			if !appReading && scope != a.managementScope() {
				return
			}
			result.ObservedAt = a.Now()
			if result.Scope.Project != scope.Project {
				a.adoptRecordedProject(scope.Project, result.Scope.Project)
			}
			if !automatic {
				a.recordPinReadback(&result)
			}
			pinsChanged := a.management == nil || result.PinsState != a.management.PinsState || !reflect.DeepEqual(result.Pins, a.management.Pins)
			if !appReading {
				if pinsChanged {
					a.invalidatePinCreatePlan()
				}
				a.recordPinCreateReadback(&result)
			}
			if a.managementSection == managementProject && a.pinPreview != nil && pinsChanged {
				focusRead := a.projectPinPlanActionFocused()
				a.DismissProjectPinPreview()
				if focusRead {
					a.focusProjectRead()
				}
			}
			result.retainUnavailable(a.settingsManagementReading(), a.management)
			if appReading {
				a.managementSettingsReading = &result
			} else {
				a.management = &result
				a.managementSettingsReading = nil
			}
		})
	}()
}

func (a *App) managementIsCLI() bool { return a.cliIntent || a.live || a.managementCLI }

// setSessionTool chooses the tool of the session list and the tool
// places. It closes that tool's session work and leaves the account's switch
// in place.
func (a *App) setSessionTool(tool string) {
	if (tool != "claude" && tool != "codex") || a.sessionTool() == tool {
		return
	}
	a.claudeSessionFilter = ""
	a.DismissClaudeParent()
	a.closeClaudeTimeline()
	a.clearDesktopLinkDraft()
	a.invalidateSessions()
	a.cancelManagementRead()
	a.SessionTool = tool
}

func (a *App) ActivityEnabled() bool {
	return a.OpenActivity != nil && !a.closed && !a.mutationRunning() && !a.collectionBusy
}

func (a *App) requestActivity() {
	if a.ActivityEnabled() {
		a.cancelOfficialQuotaCheck()
		a.CloseSessionActivity()
		a.OpenActivity()
	}
}
func (a *App) RestoreActivityFocus() { a.focusTarget = paletteButtonKey }
