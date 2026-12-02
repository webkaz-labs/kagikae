package overview

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	browserSharedScope     = "shared-config"
	browserApplyPrepared   = "apply-prepared"
	browserApplyClaude     = "apply-claude"
	browserSetup           = "setup-browser"
	claudeSettingsConflict = "claude_settings_conflict"
)

type browserRelogin struct {
	key, mode, status, profile, preservation string
	cancel                                   context.CancelFunc
	done                                     chan struct{}
	stopping, dedicated, mapped              bool
	profileReviewed                          bool
	claudeApplySupported                     bool
	guide                                    uint64
	switcher                                 *Switcher
}

func (r *browserRelogin) applyMode() string {
	switch r.status {
	case "reloginBrowserReady", "reloginBrowserReadyInUse":
		return "apply"
	case "reloginBrowserPrepared", "reloginBrowserSavedBusy", "reloginBrowserApplyLimited":
		return browserApplyPrepared
	case "reloginBrowserClaudeReady":
		if r.claudeApplySupported && (r.dedicated || r.profile != "") {
			return browserApplyClaude
		}
	}
	return ""
}

func (a *App) browserReloginApplyMode(row Account) string {
	action := a.browserRelogin
	if action == nil || action.key != row.key() {
		return ""
	}
	if row.Tool == "claude" && (action.guide != a.reloginGuideGeneration || action.switcher != a.Switcher) {
		return ""
	}
	return action.applyMode()
}

func (a *App) discardBrowserReloginReview() {
	if action := a.browserRelogin; action != nil && action.mode == "preview" {
		if action.cancel != nil {
			action.cancel()
		}
		a.browserRelogin = nil
	}
}

func (a *App) canBrowserRelogin(row Account) bool {
	return runtime.GOOS == "darwin" && a.live && a.Switcher != nil && a.Publish != nil &&
		(switchTarget{Tool: row.Tool, Account: row.Name, Mode: switchIsolated}).eligible()
}

func (a *App) startBrowserRelogin(row Account, mode string) {
	if a.closed || !a.canBrowserRelogin(row) || a.mutationRunning() ||
		!a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+row.key() {
		return
	}
	action := a.browserRelogin
	guide := a.reloginGuideGeneration
	mapped := action != nil && action.key == row.key() && action.guide == guide && action.mapped
	args := []string{"relogin", row.Tool, row.Name, "--json"}
	switch mode {
	case "preview":
		args = append(args, "--scope", browserSharedScope, "--dry-run")
	case "apply", browserApplyPrepared:
		if row.Tool != "codex" || a.browserReloginApplyMode(row) != mode {
			return
		}
		args = append(args, "--scope", browserSharedScope)
		if mode == browserApplyPrepared {
			args = append(args, "--browser-login", "apply")
		}
	case browserApplyClaude:
		if row.Tool != "claude" || a.browserReloginApplyMode(row) != mode {
			return
		}
		args = append(args, "--scope", browserSharedScope)
	case "verify":
		args = append(args, "--verify-browser")
	case browserSetup:
		if mapped {
			return
		}
		args = append(args, "--setup-browser")
	default:
		return
	}
	timeout := 7 * time.Minute
	if mode == "preview" || mode == browserSetup {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	state := &browserRelogin{key: row.key(), mode: mode, cancel: cancel, done: make(chan struct{})}
	a.browserRelogin = state
	switcher, publish := a.Switcher, a.Publish
	go func() {
		raw, err := switcher.run(ctx, runner.ReadRequest{Binary: switcher.binary, Dir: filepath.Dir(switcher.binary), Args: args, BrowserRelogin: mode != "preview"})
		result := decodeBrowserRelogin(row, mode, raw, err)
		result.guide = guide
		result.switcher = switcher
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
			if mode == "apply" && result.status == "reloginBrowserPrepared" && ctx.Err() == nil &&
				a.Switcher == switcher && a.reloginGuideGeneration == guide {
				a.startBrowserRelogin(row, browserApplyPrepared)
			}
			if (mode == "apply" || mode == browserApplyPrepared) && result.applyMode() != browserApplyPrepared ||
				result.status == "reloginBrowserClaudeApplied" {
				a.readForeground(true)
			}
		})
	}()
}

func decodeBrowserRelogin(row Account, mode string, raw runner.ReadResult, err error) browserRelogin {
	result := browserRelogin{key: row.key(), mode: mode, status: "reloginBrowserFailed"}
	switch mode {
	case "preview":
		result.status = "reloginBrowserPreviewFailed"
	case browserSetup:
		result.status = "reloginBrowserSetupFailed"
	}
	if err != nil || len(raw.Stdout) > 16<<10 {
		return result
	}
	var reply struct {
		Version        int    `json:"schema_version"`
		Tool           string `json:"tool"`
		Account        string `json:"account"`
		Scope          string `json:"scope"`
		Status         string `json:"status"`
		Reason         string `json:"reason"`
		Code           string `json:"error_code"`
		Busy           string `json:"occupancy"`
		ApplySupported bool   `json:"apply_supported"`
		Profile        *struct {
			Name      string `json:"alias"`
			Status    string `json:"directory_status"`
			Dedicated bool   `json:"dedicated"`
		} `json:"chrome_profile"`
		Preservation string `json:"preservation_id"`
	}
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
	validPreservation := len(reply.Preservation) == 32 && strings.Trim(reply.Preservation, "0123456789abcdef") == ""
	if raw.ExitCode != 0 {
		codexApply := mode == "apply" || mode == browserApplyPrepared
		mutating := codexApply || mode == browserApplyClaude
		if mutating && (reply.Status != "" ||
			reply.Tool != "" && reply.Tool != row.Tool ||
			reply.Account != "" && reply.Account != row.Name ||
			reply.Scope != "" && reply.Scope != browserSharedScope) {
			return result
		}
		reauthUnconfirmed := raw.ExitCode == 3 && reply.Code == "auth_missing" && reply.Reason == "managed_reauth_unconfirmed"
		writeUnconfirmed := raw.ExitCode == 9 && reply.Code == "secret_store" && reply.Preservation != ""
		switch {
		case codexApply && (reauthUnconfirmed || writeUnconfirmed):
			result.status = "reloginBrowserApplyUnknown"
			if validPreservation {
				result.preservation = reply.Preservation
			}
		case mode == browserApplyPrepared && reply.Reason == "prepared_login_unavailable":
			result.status = "reloginBrowserSavedMissing"
		case mode == browserApplyPrepared && raw.ExitCode == 4 && reply.Code == "lock_busy":
			result.status = "reloginBrowserSavedBusy"
		case mode == browserApplyPrepared && raw.ExitCode == 5 && reply.Code == "unsupported" && reply.Preservation == "":
			result.status = "reloginBrowserApplyLimited"
		case mode == browserApplyClaude && row.Tool == "claude" && raw.ExitCode == 10 &&
			reply.Code == "unsafe_refused" && reply.Reason == claudeSettingsConflict && reply.Preservation == "":
			result.status = "reloginBrowserClaudeSettingsConflict"
		case reply.Code == "lock_busy":
			result.status = "reloginBrowserBusy"
		case reply.Reason == "ownership_mismatch":
			result.status = "reloginBrowserWrongAccount"
		case reply.Reason == "ownership_unverified":
			result.status = "reloginBrowserOwnerUnknown"
		case reply.Reason == "browser_profile_unavailable":
			result.status = "reloginBrowserProfileMissing"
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
		(mode != "verify" && reply.Scope != browserSharedScope) {
		return result
	}
	switch mode {
	case "preview":
		if reply.Busy != "in_use" && reply.Busy != "unknown" {
			return result
		}
		result.claudeApplySupported = row.Tool == "claude" && reply.ApplySupported &&
			reply.Status == "" && reply.Code == "" && reply.Reason == "" && reply.Preservation == ""
		result.profileReviewed = true
		profilePresent := reply.Profile != nil && reply.Profile.Status == "directory_present"
		if reply.Profile != nil {
			result.dedicated = reply.Profile.Dedicated && profilePresent
			result.mapped = !reply.Profile.Dedicated
			if result.mapped && len(reply.Profile.Name) <= 64 && safeName.MatchString(reply.Profile.Name) {
				result.profile = reply.Profile.Name
			}
		}
		switch {
		case result.mapped && !profilePresent:
			result.status = "reloginBrowserMappedFolder"
		case row.Tool == "claude" && reply.Busy == "in_use":
			result.status = "reloginBrowserClaudeInUse"
		case row.Tool == "claude" && reply.Reason == claudeSettingsConflict && !reply.ApplySupported &&
			reply.Status == "" && reply.Code == "" && reply.Preservation == "":
			result.status = "reloginBrowserClaudeSettingsConflict"
		case row.Tool == "claude":
			result.status = "reloginBrowserClaudeReady"
		case !result.dedicated && result.profile == "":
			result.status = "reloginBrowserProfileMissing"
		case reply.Busy == "in_use":
			result.status = "reloginBrowserReadyInUse"
		default:
			result.status = "reloginBrowserReady"
		}
	case "apply", browserApplyPrepared:
		switch {
		case mode == "apply" && reply.Status == "prepared":
			result.status = "reloginBrowserPrepared"
		case reply.Status == "applied" || mode == "apply" && reply.Status == "":
			if reply.Preservation == "" || validPreservation {
				result.status, result.preservation = "reloginBrowserApplied", reply.Preservation
			}
		}
	case browserApplyClaude:
		if row.Tool == "claude" && reply.Status == "applied" &&
			reply.Code == "" && reply.Reason == "" && reply.Preservation == "" {
			result.status = "reloginBrowserClaudeApplied"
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

func (a *App) browserReloginHeader(c *ui.Context) {
	action := a.browserRelogin
	if action == nil || action.mode == "preview" {
		return
	}
	if action.cancel != nil {
		ui.Text(c, action.key).Bold()
		a.browserReloginPendingView(c, action)
	} else if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+action.key {
		ui.Text(c, action.key+" · "+a.text(action.status)).Role(ui.RoleStatus)
	}
}

func (a *App) browserReloginPendingView(c *ui.Context, action *browserRelogin) {
	key := "reloginBrowserWaiting"
	if action.stopping {
		key = "reloginBrowserStopping"
	} else if action.mode == browserSetup {
		key = "reloginBrowserOpeningSetup"
	} else if action.mode == "apply" || action.mode == browserApplyClaude {
		key = "reloginBrowserUpdating"
	} else if action.mode == browserApplyPrepared {
		key = "reloginBrowserApplyingSaved"
	}
	ui.Text(c, a.text(key)).Role(ui.RoleStatus)
	cancelKey := "reloginBrowserCancel"
	if action.mode == browserSetup {
		cancelKey = "reloginBrowserCancelSetup"
	}
	actionButton(c, "close", a.text(cancelKey), true).Disabled(action.stopping).OnClick(func() {
		action.stopping = true
		action.cancel()
	})
}

func (a *App) browserReloginView(c *ui.Context, row Account) {
	t := c.Theme()
	action := a.browserRelogin
	if action != nil && action.status == "reloginBrowserSetupMapped" && action.guide != a.reloginGuideGeneration {
		action = nil
	}
	applyMode := ""
	if action != nil && action.key == row.key() {
		if action.cancel != nil {
			if action.mode == "preview" {
				ui.Text(c, a.text("reloginBrowserChecking")).Role(ui.RoleStatus)
			}
			return
		}
		ui.Text(c, a.text(action.status)).FillWidth().TextColor(t.TextMuted).Role(ui.RoleStatus)
		applyMode = a.browserReloginApplyMode(row)
		switch action.status {
		case "reloginBrowserReady", "reloginBrowserReadyInUse", "reloginBrowserClaudeReady", "reloginBrowserClaudeInUse", "reloginBrowserMappedFolder":
			if action.dedicated {
				ui.Text(c, a.text("reloginBrowserDedicated")).FillWidth()
			} else if action.profile != "" {
				ui.Text(c, fmt.Sprintf(a.text("reloginBrowserProfileReviewed"), action.profile)).FillWidth()
			} else if !action.mapped {
				ui.Text(c, a.text("reloginBrowserProfileMissing")).FillWidth().TextColor(t.TextMuted)
			}
		}
		switch action.status {
		case "reloginBrowserReady", "reloginBrowserReadyInUse":
			ui.Text(c, a.text("reloginBrowserBeforeApply")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		case "reloginBrowserClaudeReady":
			if applyMode == browserApplyClaude {
				ui.Text(c, a.text("reloginBrowserClaudeBeforeApply")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		case "reloginBrowserClaudeInUse":
			if action.claudeApplySupported {
				ui.Text(c, a.text("reloginBrowserClaudeCloseSessions")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		}
		if action.preservation != "" {
			ui.Text(c, "kae preservation restore "+action.preservation).FillWidth().FontSize(t.Rem(.8))
		}
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		if row.Tool == "codex" {
			label, mode := "reloginBrowserReview", "preview"
			switch applyMode {
			case "apply":
				label, mode = "reloginBrowserStart", applyMode
			case browserApplyPrepared:
				label, mode = "reloginBrowserApplySaved", applyMode
			}
			actionButton(c, "key", a.text(label), true).Disabled(a.mutationRunning()).OnClick(func() { a.startBrowserRelogin(row, mode) })
		}
		actionButton(c, "check", a.text("reloginBrowserVerify"), true).Disabled(a.mutationRunning()).OnClick(func() { a.startBrowserRelogin(row, "verify") })
		if row.Tool == "claude" {
			icon, label, mode := "info", "reloginBrowserReview", "preview"
			if applyMode == browserApplyClaude {
				icon, label, mode = "key", "reloginBrowserStart", browserApplyClaude
			}
			actionButton(c, icon, a.text(label), true).Disabled(a.mutationRunning()).OnClick(func() { a.startBrowserRelogin(row, mode) })
		}
		if applyMode != browserApplyPrepared && (action == nil || action.key != row.key() || action.guide != a.reloginGuideGeneration || !action.mapped) {
			actionButton(c, "settings", a.text("reloginBrowserSetup"), true).Disabled(a.mutationRunning()).OnClick(func() {
				a.startBrowserRelogin(row, browserSetup)
			})
		}
	})
}
