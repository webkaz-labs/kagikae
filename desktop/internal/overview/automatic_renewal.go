package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const automaticRenewalTimeout = 20 * time.Second

type automaticRenewalReport struct {
	status  string
	running bool
	reason  string
	// stopped: the CLI reported job_binding_stale, so the job is on but waits
	// for its executable and goes on once that is back; only a missing kae
	// needs a command. stoppedAt is when the job recorded it.
	stopped                   bool
	stoppedAt                 time.Time
	lastChecks                []automaticRenewalCheck
	pendingBrowserAccounts    []string
	ordinaryReloginAccount    string
	ordinaryReloginGeneration quotaRecordTime
	// ordinaryReloginCommand is the CLI's ordinary_relogin_command as one
	// command line (ordinaryClaudeReloginCommandLine), or "".
	ordinaryReloginCommand          string
	ordinaryStore                   ordinaryClaudeStoreEstimate
	ordinaryStoreObservationAllowed bool
}

// automaticRenewalCheck is one account's row of the job's check record
// (docs/CLI.md § Automatic login maintenance): names, tokens and times only.
type automaticRenewalCheck struct {
	Account        string    `json:"account"`
	CheckedAt      time.Time `json:"checked_at"`
	Result         string    `json:"result"`
	Reason         string    `json:"reason,omitempty"`
	LoginExpiresAt time.Time `json:"login_expires_at,omitzero"`
	// FailingSince is there only for a failure that has lasted.
	FailingSince time.Time `json:"failing_since,omitzero"`
}

const (
	automaticJobBindingStale        = "job_binding_stale"
	automaticCheckProfileNotReady   = "browser_profile_not_ready"
	automaticCheckLoginRejected     = "login_rejected"
	automaticCheckSignedOut         = "signed_out_unverified"
	automaticCheckReferenceStale    = "reference_stale"
	automaticCheckOwnership         = "ownership_unverified"
	automaticCheckStoreInUse        = "store_in_use"
	automaticCheckStoreUnverified   = "store_unverified"
	automaticCheckRetryRecord       = "retry_record_unusable"
	automaticCheckManagedMissing    = "managed_login_missing"
	automaticCheckIdentityMissing   = "identity_missing"
	automaticCheckClientMissing     = "client_missing"
	automaticCheckKeychainItem      = "keychain_item_unverified"
	automaticCheckTimedOut          = "check_timed_out"
	automaticCheckStatusFailed      = "status_failed"
	automaticCheckBrowserFailed     = "browser_login_failed"
	claudeRenewalBindingStaleStatus = "binding_stale"
)

// renewalBlockedReasons say why a running job could not check or renew a login.
var renewalBlockedReasons = []string{
	automaticCheckOwnership, automaticCheckStoreInUse, automaticCheckStoreUnverified, automaticCheckRetryRecord,
	automaticCheckIdentityMissing, automaticCheckClientMissing, automaticCheckKeychainItem,
	automaticCheckTimedOut, automaticCheckStatusFailed, automaticCheckBrowserFailed,
}

// automaticCheckReasons maps each check reason the app explains to its text.
// A reason missing here still decodes: its row shows without the reason, so a
// token a newer CLI adds does not hide the job's status.
var automaticCheckReasons = map[string]string{
	automaticCheckProfileNotReady: "automaticCheckProfileNotReady",
	automaticCheckLoginRejected:   "automaticCheckLoginRejected",
	automaticCheckSignedOut:       "automaticCheckSignedOut",
	automaticCheckReferenceStale:  "automaticCheckReferenceStale",
	automaticCheckOwnership:       "automaticCheckOwnership",
	automaticCheckStoreInUse:      "automaticCheckStoreInUse",
	automaticCheckStoreUnverified: "automaticCheckStoreUnverified",
	automaticCheckRetryRecord:     "automaticCheckRetryRecord",
	automaticCheckManagedMissing:  "automaticCheckManagedMissing",
	automaticCheckIdentityMissing: "automaticCheckIdentityMissing",
	automaticCheckClientMissing:   "automaticCheckClientMissing",
	automaticCheckKeychainItem:    "automaticCheckKeychainItem",
	automaticCheckTimedOut:        "automaticCheckTimedOut",
	automaticCheckStatusFailed:    "automaticCheckStatusFailed",
	automaticCheckBrowserFailed:   "automaticCheckBrowserFailed",
}

var automaticCheckResults = []string{
	"not_due", "refreshed", "refresh_unconfirmed", "renewal_due", "retry_later", "relogin_soon", "relogin_needed", "unavailable",
	"not_covered",
}

type ordinaryClaudeStoreEstimate struct {
	account    string
	generation quotaRecordTime
	deadline   time.Time
}

func (r automaticRenewalReport) claudeCleanupPending() bool {
	return r.status == "disabled" && (r.reason == "job_cleanup_failed" || r.reason == "job_binding_missing" ||
		r.reason == "job_unverified")
}

type automaticRenewalRequest struct {
	action string
	cancel context.CancelFunc
	done   chan struct{}
}

type automaticRenewal struct {
	write                  runner.SwitchRun
	report                 automaticRenewalReport
	request                *automaticRenewalRequest
	ordinaryDeadlineReadAt time.Time
	failed                 bool
	// resumeFailed: the last resume did not complete; report is the status the
	// CLI gave afterwards.
	resumeFailed bool
}

func (r *automaticRenewal) writing() bool {
	return r.request != nil && r.request.action != "status"
}

func (r *automaticRenewal) cancelStatusRead() {
	if r.request != nil && r.request.action == "status" {
		r.request.cancel()
		r.request = nil
	}
}

func (r *automaticRenewal) clearOrdinaryStore() {
	r.report.ordinaryReloginAccount = ""
	r.report.ordinaryReloginGeneration = quotaRecordTime{}
	r.report.ordinaryReloginCommand = ""
	r.report.ordinaryStore = ordinaryClaudeStoreEstimate{}
	r.ordinaryDeadlineReadAt = time.Time{}
}

func (r *automaticRenewal) reset() {
	if r.request != nil {
		r.request.cancel()
	}
	report := r.report
	*r = automaticRenewal{write: r.write}
	if report.claudeCleanupPending() {
		r.report = report
	}
}

func (a *App) ConfigureAutomaticRenewal(write runner.SwitchRun) {
	a.automaticRenewal.write = write
	a.claudeRenewal.write = write
}

func (a *App) automaticRenewalAvailable() bool {
	return !a.closed && a.cliIntent && a.Reader != nil && a.automaticRenewal.write != nil && !a.localQuotaOnly()
}

func (a *App) reloginApprovalPending(row Account) bool {
	if a.localQuotaOnly() || !a.canBrowserRelogin(row) {
		return false
	}
	renewal := &a.automaticRenewal
	if row.Tool == "claude" {
		renewal = &a.claudeRenewal
	}
	return !renewal.failed && slices.Contains(renewal.report.pendingBrowserAccounts, row.Name)
}

func (a *App) ordinaryClaudeReloginDue(row Account) bool {
	renewal := &a.claudeRenewal
	return !a.localQuotaOnly() && !renewal.failed && renewal.report.status == "active" &&
		row.Name == renewal.report.ordinaryReloginAccount && !row.QuotaGeneration.IsZero() &&
		row.QuotaGeneration.Equal(renewal.report.ordinaryReloginGeneration.Time) &&
		a.selectedClaudeGlobalAccount(row) && sameAccountRegistration(row, claudeRegistration(a.Accounts, row.Name))
}

func (a *App) retireReloginApproval(row Account) {
	renewal := &a.automaticRenewal
	if row.Tool == "claude" {
		renewal = &a.claudeRenewal
	}
	renewal.cancelStatusRead()
	renewal.report.pendingBrowserAccounts = slices.DeleteFunc(renewal.report.pendingBrowserAccounts, func(account string) bool {
		return account == row.Name
	})
}

func (a *App) readAutomaticRenewal() {
	if !a.automaticRenewalAvailable() || a.Publish == nil || a.mutationRunning() {
		return
	}
	if a.automaticRenewal.request == nil || a.claudeRenewal.request == nil {
		a.renewalReadAt = a.Now()
	}
	a.requestAutomaticRenewal("status")
	a.requestToolAutomaticRenewal(&a.claudeRenewal, "status")
}

func (a *App) refreshAutomaticRenewal() {
	if !a.renewalPresented {
		return
	}
	now := a.Now()
	elapsed := now.Sub(a.renewalReadAt)
	if a.renewalReadAt.IsZero() || elapsed < 0 || elapsed >= time.Minute {
		a.readAutomaticRenewal()
	}
}

func (a *App) requestAutomaticRenewal(action string) {
	a.requestToolAutomaticRenewal(&a.automaticRenewal, action)
}

func (a *App) requestToolAutomaticRenewal(r *automaticRenewal, action string) {
	claude := r == &a.claudeRenewal
	if !a.automaticRenewalAvailable() || a.Publish == nil || r.request != nil || a.mutationRunning() {
		return
	}
	switch action {
	case "status":
	case "accept", "decline", claudeRenewalFirstEnable:
		if action == claudeRenewalFirstEnable && !claude || r.failed || r.report.status != "pending" || a.collectionBusy {
			return
		}
	case "enable":
		canEnable := r.report.status == "disabled" && !r.report.claudeCleanupPending() ||
			claude && r.report.status == "job_not_registered" ||
			r.report.status == "enabled" && !r.report.running
		if r.failed || a.collectionBusy || !canEnable {
			return
		}
	case claudeRenewalResume:
		if !claude || r.failed || a.collectionBusy || r.report.status != claudeRenewalBindingStaleStatus {
			return
		}
	case "disable":
		canDisable := r.report.status == "enabled" || claude && (r.report.status == "active" ||
			r.report.status == "job_not_registered" || r.report.status == claudeRenewalBindingStaleStatus ||
			r.report.claudeCleanupPending())
		if r.failed || !canDisable || a.collectionBusy {
			return
		}
	default:
		return
	}
	persistent := a.persistentKae
	if action != "status" && a.persistentKaeUnavailable() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), automaticRenewalBudget(action))
	request := &automaticRenewalRequest{action: action, cancel: cancel, done: make(chan struct{})}
	r.request = request
	if r.writing() {
		a.notifyMenuBarQuotaChanged()
	}
	readAt := a.Now()
	includeOrdinaryDeadline := false
	if claude && action == "status" {
		elapsed := readAt.Sub(r.ordinaryDeadlineReadAt)
		includeOrdinaryDeadline = r.ordinaryDeadlineReadAt.IsZero() || elapsed < 0 || elapsed >= time.Minute
	}
	reader, write, publish := a.Reader, r.write, a.Publish
	usePersistent := persistent != nil && (action != "status" || claude && !persistent.unavailable)
	go func() {
		invoke := func(ctx context.Context, step string) (runner.ReadResult, error) {
			args := []string{"relogin", "--automatic", step}
			if claude {
				args = append(args, "claude")
			}
			requestArgs := runner.ReadRequest{
				Binary: reader.binary, Dir: reader.dir, Args: append(args, "--json"),
				IncludeOrdinaryDeadline: includeOrdinaryDeadline,
			}
			run := write
			if step == "status" {
				run = runner.SwitchRun(reader.run)
			}
			if usePersistent {
				requestArgs.Binary = persistent.binary
				requestArgs.Dir = filepath.Dir(persistent.binary)
				run = persistent.runner.SwitchCommand
				if step == "status" {
					run = runner.SwitchRun(persistent.runner.ReadCommand)
				}
			}
			return run(ctx, requestArgs)
		}
		outcome := runRenewalSteps(ctx, action, claude, invoke)
		result, err := outcome.result, outcome.err
		// A resume that stopped or failed leaves the job in a state only the CLI
		// knows, so the screen adopts a fresh status read and notes the failure.
		resumeFailed := outcome.failed
		stableChanged := usePersistent && err != nil && persistent.check(persistent.binary) != nil
		report, ok := decodeToolAutomaticRenewal(result.Stdout, claude)
		switch {
		case ctx.Err() != nil:
			ok = false
		case action == "status" && result.ExitCode == 64:
			report, ok = automaticRenewalReport{status: "unsupported"}, true
		case ok && report.claudeCleanupPending():
			ok = err == nil && ((action == "status" || action == claudeRenewalFirstEnable || resumeFailed) && result.ExitCode == 0 ||
				action == "disable" && result.ExitCode > 0)
		default:
			ok = ok && err == nil && result.ExitCode == 0
		}
		cancel()
		close(request.done)
		publish(func() {
			if a.closed || r.request != request {
				return
			}
			r.request = nil
			r.resumeFailed = resumeFailed && ok
			if stableChanged {
				persistent.unavailable = true
			}
			if !ok {
				r.clearOrdinaryStore()
			}
			// Update the cleanup reason while waiting for disable to confirm removal.
			if !r.report.claudeCleanupPending() || ok && (report.claudeCleanupPending() || action == "disable" && report.status == "disabled") {
				r.failed = !ok && (!stableChanged || action == "status")
				if ok {
					if action != "status" {
						// Only a status read carries the check record.
						report.pendingBrowserAccounts, report.lastChecks = r.report.pendingBrowserAccounts, r.report.lastChecks
						report.ordinaryStore = ordinaryClaudeStoreEstimate{}
						r.ordinaryDeadlineReadAt = time.Time{}
					} else if includeOrdinaryDeadline && report.status == "active" {
						r.ordinaryDeadlineReadAt = readAt
					} else if report.ordinaryStoreObservationAllowed {
						report.ordinaryStore = r.report.ordinaryStore
					} else {
						report.ordinaryStore = ordinaryClaudeStoreEstimate{}
						r.ordinaryDeadlineReadAt = time.Time{}
					}
					r.report = report
				}
			} else if action == "status" {
				r.failed = !ok
				r.report.pendingBrowserAccounts = report.pendingBrowserAccounts
				if !ok {
					r.report.pendingBrowserAccounts = nil
				}
			}
			a.notifyMenuBarQuotaChanged()
			if claude {
				a.restoreClaudeRenewalFocus(r)
			} else if (stableChanged || ok && report.status != "pending") && (a.focusTarget == "renewal-accept" || a.focusTarget == "renewal-decline" || a.focusTarget == "renewal-retry") {
				a.focusTarget = "settings"
			}
		})
	}()
}

// automaticRenewalBudget bounds a whole request; each CLI call also has its own
// automaticRenewalTimeout.
func automaticRenewalBudget(action string) time.Duration {
	if action == claudeRenewalResume {
		return automaticRenewalTimeout * 3 // disable, enable and the status read after a failure
	}
	return automaticRenewalTimeout
}

type renewalOutcome struct {
	result runner.ReadResult
	err    error
	// failed: a resume stopped before its last step or its last step failed;
	// result is then the status read that follows, not a step.
	failed bool
}

// runRenewalSteps runs the CLI calls of action, each under its own timeout.
// A resume of a stopped Claude job is the documented pair, disable then enable
// (docs/CLI.md § Automatic login maintenance): enable alone refuses a job bound
// to another kae installation. It stops after a disable that does not leave the
// job disabled and, on any failure, reads the status once.
func runRenewalSteps(ctx context.Context, action string, claude bool, invoke func(context.Context, string) (runner.ReadResult, error)) renewalOutcome {
	step := func(name string) (runner.ReadResult, error) {
		stepCtx, cancel := context.WithTimeout(ctx, automaticRenewalTimeout)
		defer cancel()
		return invoke(stepCtx, name)
	}
	if action != claudeRenewalResume {
		result, err := step(action)
		return renewalOutcome{result: result, err: err}
	}
	failed := func(result runner.ReadResult, err error, wantDisabled bool) bool {
		report, ok := decodeToolAutomaticRenewal(result.Stdout, claude)
		return err != nil || result.ExitCode != 0 || !ok || ctx.Err() != nil ||
			wantDisabled && (report.status != "disabled" || report.claudeCleanupPending())
	}
	result, err := step("disable")
	if !failed(result, err, true) {
		result, err = step("enable")
		if !failed(result, err, false) {
			return renewalOutcome{result: result, err: err}
		}
	}
	if ctx.Err() != nil {
		return renewalOutcome{result: result, err: err, failed: true}
	}
	result, err = step("status")
	return renewalOutcome{result: result, err: err, failed: true}
}

// claudeAutomaticRenewalWire is the Claude status report: the shared fields
// and the ordinary sign-in reminder's.
type claudeAutomaticRenewalWire struct {
	automaticRenewalWire
	OrdinaryReloginAccount          string         `json:"ordinary_relogin_account"`
	OrdinaryReloginCommand          []string       `json:"ordinary_relogin_command"`
	OrdinaryReloginGeneration       jsontext.Value `json:"ordinary_relogin_generation"`
	OrdinaryStoreDeadline           time.Time      `json:"ordinary_store_deadline"`
	OrdinaryStoreAccount            jsontext.Value `json:"ordinary_store_account"`
	OrdinaryStoreGeneration         jsontext.Value `json:"ordinary_store_generation"`
	OrdinaryStoreObservationAllowed bool           `json:"ordinary_store_observation_allowed"`
}

type automaticRenewalWire struct {
	Schema                 int                     `json:"schema_version"`
	Status                 string                  `json:"status"`
	Running                *bool                   `json:"running"`
	PendingBrowserAccounts []string                `json:"pending_browser_accounts,omitempty"`
	Reason                 string                  `json:"reason"`
	LastChecks             []automaticRenewalCheck `json:"last_checks"`
	JobStoppedReason       string                  `json:"job_stopped_reason"`
	JobStoppedAt           time.Time               `json:"job_stopped_at"`
}

func decodeAutomaticRenewal(raw []byte) (automaticRenewalReport, bool) {
	return decodeToolAutomaticRenewal(raw, false)
}

func decodeToolAutomaticRenewal(raw []byte, claude bool) (automaticRenewalReport, bool) {
	if len(raw) > runner.WatchLineLimit {
		return automaticRenewalReport{}, false
	}
	var wire automaticRenewalWire
	var ordinaryAccount, ordinaryCommand string
	var ordinaryGeneration quotaRecordTime
	var ordinaryStore ordinaryClaudeStoreEstimate
	var ordinaryObservationAllowed bool
	if claude {
		var response claudeAutomaticRenewalWire
		if json.Unmarshal(raw, &response, json.RejectUnknownMembers(true)) != nil {
			return automaticRenewalReport{}, false
		}
		wire = response.automaticRenewalWire
		ordinaryAccount, ordinaryStore.deadline = response.OrdinaryReloginAccount, response.OrdinaryStoreDeadline
		ordinaryCommand = ordinaryClaudeReloginCommandLine(ordinaryAccount, response.OrdinaryReloginCommand)
		if response.OrdinaryReloginGeneration != nil &&
			(ordinaryAccount == "" || json.Unmarshal(response.OrdinaryReloginGeneration, &ordinaryGeneration) != nil ||
				ordinaryGeneration.IsZero()) {
			return automaticRenewalReport{}, false
		}
		if response.OrdinaryStoreAccount != nil &&
			(json.Unmarshal(response.OrdinaryStoreAccount, &ordinaryStore.account) != nil || ordinaryStore.deadline.IsZero() ||
				!(switchTarget{Tool: "claude", Account: ordinaryStore.account, Mode: switchIsolated}).eligible()) {
			return automaticRenewalReport{}, false
		}
		if response.OrdinaryStoreGeneration == nil {
			ordinaryStore.account = ""
		} else if ordinaryStore.account == "" || json.Unmarshal(response.OrdinaryStoreGeneration, &ordinaryStore.generation) != nil ||
			ordinaryStore.generation.IsZero() {
			return automaticRenewalReport{}, false
		}
		ordinaryObservationAllowed = response.OrdinaryStoreObservationAllowed
	} else if json.Unmarshal(raw, &wire, json.RejectUnknownMembers(true)) != nil {
		return automaticRenewalReport{}, false
	}
	if wire.Schema != 1 || wire.Running == nil {
		return automaticRenewalReport{}, false
	}
	tool := "codex"
	if claude {
		tool = "claude"
	}
	for _, name := range wire.PendingBrowserAccounts {
		if !(switchTarget{Tool: tool, Account: name, Mode: switchIsolated}).eligible() {
			return automaticRenewalReport{}, false
		}
	}
	if !validAutomaticChecks(tool, wire.LastChecks) || (wire.JobStoppedReason == "") != wire.JobStoppedAt.IsZero() ||
		wire.JobStoppedReason != "" && wire.JobStoppedReason != automaticJobBindingStale {
		return automaticRenewalReport{}, false
	}
	if ordinaryAccount != "" && (wire.Status != "active" ||
		!(switchTarget{Tool: "claude", Account: ordinaryAccount, Mode: switchIsolated}).eligible()) {
		return automaticRenewalReport{}, false
	}
	if (!ordinaryStore.deadline.IsZero() || ordinaryObservationAllowed) && wire.Status != "active" {
		return automaticRenewalReport{}, false
	}
	report, ok := decodeAutomaticRenewalStatus(wire, claude)
	if ok {
		report.pendingBrowserAccounts = wire.PendingBrowserAccounts
		report.lastChecks = wire.LastChecks
		if report.stopped {
			report.stoppedAt = wire.JobStoppedAt
		}
		if !*wire.Running && report.status != "active" {
			// Why the job did not check or renew a login is no news once it stopped. The
			// Claude job is active and not running between two passes.
			for i, check := range report.lastChecks {
				if slices.Contains(renewalBlockedReasons, check.Reason) {
					report.lastChecks[i].Reason, report.lastChecks[i].FailingSince = "", time.Time{}
				}
			}
		}
		report.ordinaryReloginAccount = ordinaryAccount
		report.ordinaryReloginGeneration = ordinaryGeneration
		report.ordinaryReloginCommand = ordinaryCommand
		report.ordinaryStore = ordinaryStore
		report.ordinaryStoreObservationAllowed = ordinaryObservationAllowed
	}
	return report, ok
}

func decodeAutomaticRenewalStatus(wire automaticRenewalWire, claude bool) (automaticRenewalReport, bool) {
	reason := wire.Reason
	if claude {
		switch wire.Status {
		case "unconfigured":
			if !*wire.Running {
				switch reason {
				case "":
					return automaticRenewalReport{status: "pending"}, true
				case "config_missing":
					return automaticRenewalReport{status: "config_missing"}, true
				}
			}
		case "active":
			if reason == "" {
				return automaticRenewalReport{status: "active", running: *wire.Running}, true
			}
		case "disabled":
			report := automaticRenewalReport{status: "disabled", reason: reason}
			if !*wire.Running && (reason == "" || report.claudeCleanupPending()) {
				return report, true
			}
		case "unsupported":
			if !*wire.Running {
				switch reason {
				case "job_not_registered":
					return automaticRenewalReport{status: "job_not_registered"}, true
				case automaticJobBindingStale:
					return automaticRenewalReport{status: claudeRenewalBindingStaleStatus, reason: reason, stopped: true}, true
				}
				return automaticRenewalReport{status: "unsupported"}, true
			}
		}
		return automaticRenewalReport{}, false
	}
	switch {
	case reason == automaticJobBindingStale && wire.Status == "enabled" && !*wire.Running:
		return automaticRenewalReport{status: wire.Status, reason: reason, stopped: true}, true
	case reason != "":
		return automaticRenewalReport{}, false
	}
	switch wire.Status {
	case "pending", "enabled", "disabled", "unsupported":
		return automaticRenewalReport{status: wire.Status, running: *wire.Running}, true
	default:
		return automaticRenewalReport{}, false
	}
}

// validAutomaticChecks accepts one row per account whose name could be a
// switch target, with a known result token. The reason is optional and is
// not checked here (automaticCheckReasons).
func validAutomaticChecks(tool string, checks []automaticRenewalCheck) bool {
	seen := make(map[string]bool, len(checks))
	for _, check := range checks {
		if seen[check.Account] || !(switchTarget{Tool: tool, Account: check.Account, Mode: switchIsolated}).eligible() ||
			check.CheckedAt.IsZero() || !slices.Contains(automaticCheckResults, check.Result) {
			return false
		}
		seen[check.Account] = true
	}
	return true
}

func (a *App) automaticRenewalConsent(c *ui.Context) {
	r := &a.automaticRenewal
	if !a.automaticRenewalAvailable() || r.report.status != "pending" || a.persistentKaeUnavailable() {
		return
	}
	t := c.Theme()
	ui.Column(c.Key("renewal-consent")).FillWidth().Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).
		Background(t.Surface).Children(func() {
		if a.claudeRenewal.report.status == "pending" {
			ui.Text(c, a.text("codexRenewal")).Bold()
		} else {
			ui.Text(c, a.text("automaticRenewal")).Bold()
			ui.Text(c, a.text("automaticRenewalScope")).FillWidth().FontSize(t.Rem(.85))
		}
		if r.failed {
			a.automaticRenewalFeedback(c, "automaticRenewalFailed")
			a.renewalButton(c.Key("renewal-retry"), "refresh", "automaticRenewalRetry", "Codex").AlignSelf(ui.Start).
				FocusBind(&a.focusTarget, "renewal-retry").Disabled(r.request != nil || a.mutationRunning()).
				OnClick(func() { a.requestAutomaticRenewal("status") })
			return
		}
		busy := r.request != nil || a.mutationRunning() || a.collectionBusy
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
			a.renewalButton(c.Key("renewal-accept"), "key", "automaticRenewalEnable", "Codex").
				FocusBind(&a.focusTarget, "renewal-accept").Disabled(busy).
				Description(a.text("automaticRenewalScope")).Tooltip(a.text("automaticRenewalScope")).OnClick(func() { a.requestAutomaticRenewal("accept") })
			a.renewalButton(c.Key("renewal-decline"), "close", "automaticRenewalDecline", "Codex").
				FocusBind(&a.focusTarget, "renewal-decline").Disabled(busy).OnClick(func() { a.requestAutomaticRenewal("decline") })
		})
		if r.writing() {
			a.automaticRenewalFeedback(c, "automaticRenewalSaving")
		}
	})
}

// codexRenewalSettings draws the Codex renewal row and reports whether it
// drew one.
func (a *App) codexRenewalSettings(c *ui.Context, busy bool) bool {
	r := &a.automaticRenewal
	if r.request == nil && !r.failed && (r.report.status == "" ||
		r.report.status == "pending" && a.persistentKaeUnavailable()) {
		return false
	}
	state := "automaticRenewalOff"
	stopped := r.report.status == "enabled" && !r.report.running
	switch {
	case r.writing():
		state = "automaticRenewalSaving"
	case r.request != nil:
		state = "automaticRenewalReading"
	case r.failed:
		state = "automaticRenewalFailed"
	case r.report.status == "pending":
		state = "automaticRenewalPending"
	case r.report.status == "unsupported":
		state = "automaticRenewalUnsupported"
	case stopped:
		state = "automaticRenewalNotRunning"
	case r.report.status == "enabled":
		state = "automaticRenewalOn"
	}
	renewalProviderRow(c.Key("settings-renewal-codex-row"), "Codex", func() {
		a.renewalStatusIn(c, false, state)
	}, func() {
		switch {
		case r.failed:
			a.renewalSettingsRetry(c, "settings-renewal-retry", "Codex").Disabled(busy || r.request != nil).
				OnClick(func() { a.requestAutomaticRenewal("status") })
		case r.request != nil:
			return
		case r.report.status == "enabled", r.report.status == "disabled":
			action, icon, label := "enable", "key", "automaticRenewalEnable"
			if r.report.status == "enabled" {
				action, icon, label = "disable", "close", "automaticRenewalDisable"
			}
			blocked := busy || a.persistentKaeUnavailable()
			toggle := a.renewalButton(c.Key("settings-renewal-toggle"), icon, label, "Codex").
				FocusBind(&a.managementFocusTarget, "settings-renewal-toggle").Disabled(blocked).
				HandleInput(ignoreRepeatedActivation).OnClick(func() { a.requestAutomaticRenewal(action) })
			if action == "enable" {
				toggle.Description(a.text("automaticRenewalScope")).Tooltip(a.text("automaticRenewalScope"))
			}
			if stopped {
				a.renewalButton(c.Key("settings-renewal-start"), "refresh", "automaticRenewalStart", "Codex").
					FocusBind(&a.managementFocusTarget, "settings-renewal-start").Disabled(blocked).
					HandleInput(ignoreRepeatedActivation).
					Description(a.text("automaticRenewalScope")).Tooltip(a.text("automaticRenewalScope")).
					OnClick(func() { a.requestAutomaticRenewal("enable") })
			}
		}
	})
	a.renewalDetails(c, r, "codex")
	return true
}

// renewalProviderRow is a provider's line in the renewal group: its name with
// its state after it, and its actions in the settings action column.
func renewalProviderRow(c *ui.Context, provider string, status, controls func()) {
	t := c.Theme()
	settingsLine(c, func() {
		ui.Row(c.Key("details")).FillWidth().MinWidth(0).Wrap().AlignItems(ui.Center).GapX(t.Space(1.5)).GapY(t.Space(.5)).
			Children(func() {
				ui.Text(c, provider).Bold().Shrink(0).Role(ui.RoleHeading).Level(3)
				status()
			})
	}, controls)
}

func (a *App) renewalSettingsStatus(c *ui.Context, key string) {
	a.renewalStatusIn(c, true, key)
}

// renewalStatusIn is renewalSettingsStatus that fills the width or sits after
// the provider's name.
func (a *App) renewalStatusIn(c *ui.Context, fill bool, key string) {
	t := c.Theme()
	full := a.text(key)
	label, icon, color, role := full, "info", t.TextMuted, ui.RoleStatus
	switch key {
	case "automaticRenewalOn":
		label, icon, color = a.text("settingsRenewalWatcherRunning"), "check", t.Success
	case "claudeRenewalScheduled":
		label, icon, color = a.text("settingsRenewalScheduled"), "clock", t.Success
	case "automaticRenewalOff", "claudeRenewalOff":
		icon = "close"
	case "automaticRenewalPending":
		label = a.text("settingsRenewalReview")
	case "automaticRenewalUnsupported":
		label = a.text("claudeRenewalUnavailable")
	case "automaticRenewalReading", "automaticRenewalSaving":
		icon = "clock"
	case "automaticRenewalNotRunning":
		label, icon, color, role = a.text("settingsRenewalWatcherStopped"), "warning", t.Warning, ui.RoleAlert
	case "claudeRenewalNotRegistered":
		label, icon, color, role = a.text("settingsRenewalJobMissing"), "warning", t.Warning, ui.RoleAlert
	case "automaticRenewalFailed":
		label, icon, color, role = a.text("settingsRenewalCheckFailed"), "warning", t.Warning, ui.RoleAlert
		if c.Preferences().HighContrast {
			color = t.Text
		}
	case "claudeRenewalStopped":
		label, icon, color, role = a.text("settingsRenewalJobStopped"), "warning", t.Warning, ui.RoleAlert
	case "claudeRenewalSetupRequired", "claudeRenewalCleanupPending", "claudeRenewalBindingMissing":
		icon, color, role = "warning", t.Warning, ui.RoleAlert
	}
	settingsStatusRow(c, fill, full, label, icon, color, role)
}

// renewalDetails states in one short line what a provider's job does or, when
// it stopped, when and why with how to resume it, then lists its last check of
// each account as a table (desktop/DESIGN.md). Each short line keeps the full
// statement as its tooltip and accessibility description. Lines name accounts only; the
// report carries no email.
func (a *App) renewalDetails(c *ui.Context, r *automaticRenewal, tool string) {
	report := r.report
	if r.request != nil || r.failed || !(report.status == "enabled" || report.status == "active" ||
		report.status == "job_not_registered" || report.stopped) {
		return
	}
	t := c.Theme()
	switch {
	case report.stopped:
		if report.stoppedAt.IsZero() {
			ui.Text(c, a.text("automaticRenewalStopped:"+tool)).FillWidth().FontSize(t.Rem(.8))
		} else {
			full := a.text("automaticRenewalStopped:"+tool) + " " +
				fmt.Sprintf(a.text("automaticRenewalStoppedAt"), minuteTime(report.stoppedAt, exactForm))
			brief := fmt.Sprintf(a.text("automaticRenewalStoppedBrief"), minuteTime(report.stoppedAt, shortForm))
			settingsBrief(c, brief, full).TextColor(t.Text)
		}
		ui.Text(c, a.text("automaticRenewalResume:"+tool)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	case report.status != "job_not_registered":
		settingsBrief(c, a.text("settingsRenewalJob:"+tool), a.text("automaticRenewalJob:"+tool))
	}
	a.renewalChecks(c, tool, report.lastChecks)
	for _, row := range a.Accounts {
		if row.Tool == tool && a.claudeOneStepOffered(row) {
			a.approveInChromeButton(c, row)
		}
	}
}

// renewalChecks is the last check of each account as a table: the account,
// the check time, its result and, when any check has one, the login deadline,
// with a check's note under its row. A result that needs a person takes the
// warning color. Each row reads as the whole check line (automaticCheckText).
func (a *App) renewalChecks(c *ui.Context, tool string, checks []automaticRenewalCheck) {
	if len(checks) == 0 {
		return
	}
	t := c.Theme()
	deadlines := slices.ContainsFunc(checks, func(check automaticRenewalCheck) bool { return !check.LoginExpiresAt.IsZero() })
	tracks := []ui.Track{ui.FitContent(), ui.FitContent(), ui.FitContent()}
	headers := []string{a.text("renewalCheckAccount"), a.text("renewalCheckTime"), a.text("renewalCheckResult")}
	if deadlines {
		tracks = append(tracks, ui.FitContent())
		headers = append(headers, a.text("renewalCheckDeadline"))
	}
	// An empty last track takes the rest, so the columns stay together.
	tracks = append(tracks, ui.Fr(1))
	headers = append(headers, "")
	cell := func(text string) ui.Element {
		return ui.Text(c, text).MinWidth(0).FontSize(t.Rem(.8)).AccessHidden(true)
	}
	ui.Grid(c.Key("renewal-checks-" + tool)).FillWidth().MinWidth(0).ColumnTracks(tracks...).AlignItems(ui.Start).
		GapX(t.Space(1.5)).GapY(t.Space(.25)).MarginTop(t.Space(.5)).Children(func() {
		for _, heading := range headers {
			cell(heading).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		}
		for _, check := range checks {
			ui.Text(c, check.Account).MinWidth(0).FontSize(t.Rem(.8)).Bold().
				Label(a.automaticCheckText(tool, check, exactForm))
			timedTextBy(c, func(form timeForm) string { return minuteTime(check.CheckedAt, form) }).
				MinWidth(0).FontSize(t.Rem(.8)).TextColor(t.TextMuted).AccessHidden(true)
			result := cell(a.text("automaticCheck:" + check.Result))
			if _, attention := renewalAttentionKey(check); attention || !check.FailingSince.IsZero() {
				result.TextColor(t.Warning)
			}
			if deadlines {
				if check.LoginExpiresAt.IsZero() {
					cell("")
				} else {
					timedTextBy(c, func(form timeForm) string { return minuteTime(check.LoginExpiresAt, form) }).
						MinWidth(0).FontSize(t.Rem(.8)).AccessHidden(true)
				}
			}
			cell("")
			if note := a.automaticCheckNote(tool, check); note != "" {
				cell(note).ColumnSpan(len(tracks)).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			}
		}
	})
}

// automaticCheckText is the last-check line with its times, to the minute, in
// the chosen form.
func (a *App) automaticCheckText(tool string, check automaticRenewalCheck, form timeForm) string {
	checked, result := minuteTime(check.CheckedAt, form), a.text("automaticCheck:"+check.Result)
	text := fmt.Sprintf(a.text("automaticRenewalLastCheck"), tool, check.Account, checked, result)
	if !check.LoginExpiresAt.IsZero() {
		text = fmt.Sprintf(a.text("automaticRenewalLastCheckDeadline"), tool, check.Account, checked, result,
			minuteTime(check.LoginExpiresAt, form))
	}
	if note := a.automaticCheckNote(tool, check); note != "" {
		text += " " + note
	}
	return text
}

// automaticCheckNote is the note of a check reason the app knows, or "".
func (a *App) automaticCheckNote(tool string, check automaticRenewalCheck) string {
	key, ok := automaticCheckReasons[check.Reason]
	switch {
	case !ok:
		return ""
	case check.Reason == automaticCheckStoreUnverified:
		return fmt.Sprintf(a.text(key), tool, check.Account)
	case check.Reason == automaticCheckReferenceStale, check.Reason == automaticCheckManagedMissing,
		check.Reason == automaticCheckKeychainItem, check.Reason == automaticCheckTimedOut,
		check.Reason == automaticCheckStatusFailed, check.Reason == automaticCheckBrowserFailed:
		return fmt.Sprintf(a.text(key), check.Account)
	default:
		return a.text(key)
	}
}

func (a *App) renewalSettingsRetry(c *ui.Context, key, provider string) ui.Element {
	label := fmt.Sprintf(a.text("automaticRenewalActionName"), provider, a.text("automaticRenewalRetry"))
	return managementIconAction(c.Key(key), "refresh", label).
		FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation)
}

func (a *App) renewalButton(c *ui.Context, icon, label, provider string) ui.Element {
	return actionButton(c, icon, a.text(label), true).Label(fmt.Sprintf(a.text("automaticRenewalActionName"), provider, a.text(label)))
}

func (a *App) automaticRenewalFeedback(c *ui.Context, key string) ui.Element {
	t := c.Theme()
	return ui.Text(c, a.text(key)).FillWidth().FontSize(t.Rem(.85)).Role(ui.RoleStatus)
}
