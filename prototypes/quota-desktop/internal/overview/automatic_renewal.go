package overview

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const automaticRenewalTimeout = 20 * time.Second

type automaticRenewalReport struct {
	status                 string
	running                bool
	reason                 string
	pendingBrowserAccounts []string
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
	write   runner.SwitchRun
	report  automaticRenewalReport
	request *automaticRenewalRequest
	failed  bool
}

func (r *automaticRenewal) writing() bool {
	return r.request != nil && r.request.action != "status"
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
	case "disable":
		canDisable := r.report.status == "enabled" || claude && (r.report.status == "active" ||
			r.report.status == "job_not_registered" || r.report.claudeCleanupPending())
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
	ctx, cancel := context.WithTimeout(context.Background(), automaticRenewalTimeout)
	request := &automaticRenewalRequest{action: action, cancel: cancel, done: make(chan struct{})}
	r.request = request
	reader, write, publish := a.Reader, r.write, a.Publish
	usePersistent := persistent != nil && (action != "status" || claude && !persistent.unavailable)
	go func() {
		args := []string{"relogin", "--automatic", action}
		if claude {
			args = append(args, "claude")
		}
		requestArgs := runner.ReadRequest{Binary: reader.binary, Dir: reader.dir, Args: append(args, "--json")}
		run := write
		if action == "status" {
			run = runner.SwitchRun(reader.run)
		}
		if usePersistent {
			requestArgs.Binary = persistent.binary
			requestArgs.Dir = filepath.Dir(persistent.binary)
			run = persistent.runner.SwitchCommand
			if action == "status" {
				run = runner.SwitchRun(persistent.runner.ReadCommand)
			}
		}
		result, err := run(ctx, requestArgs)
		stableChanged := usePersistent && err != nil && persistent.check(persistent.binary) != nil
		report, ok := decodeToolAutomaticRenewal(result.Stdout, claude)
		switch {
		case ctx.Err() != nil:
			ok = false
		case action == "status" && result.ExitCode == 64:
			report, ok = automaticRenewalReport{status: "unsupported"}, true
		case ok && report.claudeCleanupPending():
			ok = err == nil && ((action == "status" || action == claudeRenewalFirstEnable) && result.ExitCode == 0 ||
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
			if stableChanged {
				persistent.unavailable = true
			}
			// Update the cleanup reason while waiting for disable to confirm removal.
			if !r.report.claudeCleanupPending() || ok && (report.claudeCleanupPending() || action == "disable" && report.status == "disabled") {
				r.failed = !ok && (!stableChanged || action == "status")
				if ok {
					if action != "status" {
						report.pendingBrowserAccounts = r.report.pendingBrowserAccounts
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
			if claude {
				a.restoreClaudeRenewalFocus(r)
			} else if (stableChanged || ok && report.status != "pending") && (a.focusTarget == "renewal-accept" || a.focusTarget == "renewal-decline" || a.focusTarget == "renewal-retry") {
				a.focusTarget = "settings"
			}
		})
	}()
}

type automaticRenewalWire struct {
	Schema                 int      `json:"schema_version"`
	Status                 string   `json:"status"`
	Running                *bool    `json:"running"`
	PendingBrowserAccounts []string `json:"pending_browser_accounts,omitempty"`
}

func decodeAutomaticRenewal(raw []byte) (automaticRenewalReport, bool) {
	return decodeToolAutomaticRenewal(raw, false)
}

func decodeToolAutomaticRenewal(raw []byte, claude bool) (automaticRenewalReport, bool) {
	if len(raw) > runner.WatchLineLimit {
		return automaticRenewalReport{}, false
	}
	var wire automaticRenewalWire
	var reason string
	if claude {
		var response struct {
			automaticRenewalWire
			Reason string `json:"reason"`
		}
		if json.Unmarshal(raw, &response, json.RejectUnknownMembers(true)) != nil {
			return automaticRenewalReport{}, false
		}
		wire, reason = response.automaticRenewalWire, response.Reason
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
	report, ok := decodeAutomaticRenewalStatus(wire, reason, claude)
	if ok {
		report.pendingBrowserAccounts = wire.PendingBrowserAccounts
	}
	return report, ok
}

func decodeAutomaticRenewalStatus(wire automaticRenewalWire, reason string, claude bool) (automaticRenewalReport, bool) {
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
				if reason == "job_not_registered" {
					return automaticRenewalReport{status: "job_not_registered"}, true
				}
				return automaticRenewalReport{status: "unsupported"}, true
			}
		}
		return automaticRenewalReport{}, false
	}
	switch wire.Status {
	case "pending", "enabled", "disabled", "unsupported":
		return automaticRenewalReport{status: wire.Status, running: *wire.Running}, true
	default:
		return automaticRenewalReport{}, false
	}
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
			a.renewalButton(c.Key("renewal-retry"), "refresh", "automaticRenewalRetry", "Codex").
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

func (a *App) codexRenewalSettings(c *ui.Context, busy bool) {
	t := c.Theme()
	r := &a.automaticRenewal
	if r.request == nil && !r.failed && (r.report.status == "" ||
		r.report.status == "pending" && a.persistentKaeUnavailable()) {
		return
	}
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		ui.Text(c, "Codex").Bold().Role(ui.RoleHeading).Level(3)
		switch {
		case r.writing():
			a.renewalSettingsStatus(c, "automaticRenewalSaving")
		case r.request != nil:
			a.renewalSettingsStatus(c, "automaticRenewalReading")
		case r.failed:
			a.renewalSettingsStatus(c, "automaticRenewalFailed").Role(ui.RoleAlert).TextColor(t.Warning)
			a.renewalButton(c.Key("settings-renewal-retry"), "refresh", "automaticRenewalRetry", "Codex").
				FocusBind(&a.managementFocusTarget, "settings-renewal-retry").Disabled(busy).HandleInput(ignoreRepeatedActivation).
				OnClick(func() { a.requestAutomaticRenewal("status") })
		default:
			switch r.report.status {
			case "pending":
				a.renewalSettingsStatus(c, "automaticRenewalPending")
			case "unsupported":
				a.renewalSettingsStatus(c, "automaticRenewalUnsupported")
			case "enabled", "disabled":
				action, label, state := "enable", "automaticRenewalEnable", "automaticRenewalOff"
				stopped := r.report.status == "enabled" && !r.report.running
				if r.report.status == "enabled" {
					action, label, state = "disable", "automaticRenewalDisable", "automaticRenewalOn"
					if stopped {
						state = "automaticRenewalNotRunning"
					}
				}
				status := a.renewalSettingsStatus(c, state)
				if stopped {
					status.Role(ui.RoleAlert).TextColor(t.Warning)
				}
				a.renewalButton(c.Key("settings-renewal-toggle"), "key", label, "Codex").
					FocusBind(&a.managementFocusTarget, "settings-renewal-toggle").Disabled(busy || a.persistentKaeUnavailable()).
					HandleInput(ignoreRepeatedActivation).
					Description(a.text("automaticRenewalScope")).OnClick(func() { a.requestAutomaticRenewal(action) })
				if stopped {
					a.renewalButton(c.Key("settings-renewal-start"), "refresh", "automaticRenewalStart", "Codex").
						FocusBind(&a.managementFocusTarget, "settings-renewal-start").Disabled(busy || a.persistentKaeUnavailable()).
						HandleInput(ignoreRepeatedActivation).
						Description(a.text("automaticRenewalScope")).OnClick(func() { a.requestAutomaticRenewal("enable") })
				}
			}
		}
	})
}

func (a *App) renewalSettingsStatus(c *ui.Context, key string) ui.Element {
	return ui.Text(c, a.text(key)).FontSize(c.Theme().Rem(.85)).Role(ui.RoleStatus)
}

func (a *App) renewalButton(c *ui.Context, icon, label, provider string) ui.Element {
	return actionButton(c, icon, a.text(label), true).Label(fmt.Sprintf(a.text("automaticRenewalActionName"), provider, a.text(label)))
}

func (a *App) automaticRenewalFeedback(c *ui.Context, key string) ui.Element {
	t := c.Theme()
	return ui.Text(c, a.text(key)).FillWidth().FontSize(t.Rem(.85)).Role(ui.RoleStatus)
}
