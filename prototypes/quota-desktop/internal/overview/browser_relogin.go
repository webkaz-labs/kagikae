package overview

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const browserSharedScope = "shared-config"

type browserRelogin struct {
	key, mode, status, profile, preservation string
	cancel                                   context.CancelFunc
	done                                     chan struct{}
	stopping                                 bool
}

func (r *browserRelogin) applyLabel() string {
	switch r.status {
	case "reloginBrowserReady", "reloginBrowserReadyInUse":
		return "reloginBrowserStart"
	case "reloginBrowserPrepared":
		return "reloginBrowserContinue"
	default:
		return ""
	}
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
	args := []string{"relogin", row.Tool, row.Name, "--json"}
	switch mode {
	case "preview":
		args = append(args, "--scope", browserSharedScope, "--dry-run")
	case "apply":
		action := a.browserRelogin
		if row.Tool != "codex" || action == nil || action.key != row.key() || action.applyLabel() == "" {
			return
		}
		args = append(args, "--scope", browserSharedScope)
	case "verify":
		args = append(args, "--verify-browser")
	default:
		return
	}
	timeout := 7 * time.Minute
	if mode == "preview" {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	state := &browserRelogin{key: row.key(), mode: mode, cancel: cancel, done: make(chan struct{})}
	a.browserRelogin = state
	switcher, publish := a.Switcher, a.Publish
	go func() {
		raw, err := switcher.run(ctx, runner.ReadRequest{Binary: switcher.binary, Dir: filepath.Dir(switcher.binary), Args: args, BrowserRelogin: mode != "preview"})
		result := decodeBrowserRelogin(row, mode, raw, err)
		if ctx.Err() != nil && result.status == "reloginBrowserFailed" {
			result.status = "reloginBrowserStopped"
		}
		cancel()
		close(state.done)
		publish(func() {
			if !a.closed && a.browserRelogin == state {
				a.browserRelogin = &result
				if mode == "apply" && result.status != "reloginBrowserPrepared" {
					a.readForeground(true)
				}
			}
		})
	}()
}

func decodeBrowserRelogin(row Account, mode string, raw runner.ReadResult, err error) browserRelogin {
	result := browserRelogin{key: row.key(), mode: mode, status: "reloginBrowserFailed"}
	if mode == "preview" {
		result.status = "reloginBrowserPreviewFailed"
	}
	if err != nil || len(raw.Stdout) > 16<<10 {
		return result
	}
	var reply struct {
		Version int    `json:"schema_version"`
		Tool    string `json:"tool"`
		Account string `json:"account"`
		Scope   string `json:"scope"`
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Code    string `json:"error_code"`
		Busy    string `json:"occupancy"`
		Profile *struct {
			Name   string `json:"alias"`
			Status string `json:"directory_status"`
		} `json:"chrome_profile"`
		Preservation string `json:"preservation_id"`
	}
	if json.Unmarshal(raw.Stdout, &reply) != nil || reply.Version != 1 {
		return result
	}
	if raw.ExitCode != 0 {
		switch {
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
		if reply.Profile != nil && reply.Profile.Status == "directory_present" &&
			len(reply.Profile.Name) <= 64 && safeName.MatchString(reply.Profile.Name) {
			result.profile = reply.Profile.Name
		}
		switch {
		case row.Tool == "claude" && reply.Busy == "in_use":
			result.status = "reloginBrowserClaudeInUse"
		case row.Tool == "claude":
			result.status = "reloginBrowserClaudeReady"
		case result.profile == "":
			result.status = "reloginBrowserProfileMissing"
		case reply.Busy == "in_use":
			result.status = "reloginBrowserReadyInUse"
		default:
			result.status = "reloginBrowserReady"
		}
	case "apply":
		switch reply.Status {
		case "prepared":
			result.status = "reloginBrowserPrepared"
		case "", "applied":
			if reply.Preservation == "" || (len(reply.Preservation) == 32 && strings.Trim(reply.Preservation, "0123456789abcdef") == "") {
				result.status, result.preservation = "reloginBrowserApplied", reply.Preservation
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
	} else if action.mode == "apply" {
		key = "reloginBrowserUpdating"
	}
	ui.Text(c, a.text(key)).Role(ui.RoleStatus)
	actionButton(c, "close", a.text("reloginBrowserCancel"), true).Disabled(action.stopping).OnClick(func() {
		action.stopping = true
		action.cancel()
	})
}

func (a *App) browserReloginView(c *ui.Context, row Account) {
	t := c.Theme()
	action := a.browserRelogin
	applyLabel := ""
	if action != nil && action.key == row.key() {
		if action.cancel != nil {
			if action.mode == "preview" {
				ui.Text(c, a.text("reloginBrowserChecking")).Role(ui.RoleStatus)
			}
			return
		}
		ui.Text(c, a.text(action.status)).FillWidth().TextColor(t.TextMuted).Role(ui.RoleStatus)
		applyLabel = action.applyLabel()
		switch action.status {
		case "reloginBrowserReady", "reloginBrowserReadyInUse", "reloginBrowserClaudeReady", "reloginBrowserClaudeInUse":
			if action.profile != "" {
				ui.Text(c, fmt.Sprintf(a.text("reloginBrowserProfileReviewed"), action.profile)).FillWidth()
			} else {
				ui.Text(c, a.text("reloginBrowserProfileMissing")).FillWidth().TextColor(t.TextMuted)
			}
		}
		switch action.status {
		case "reloginBrowserReady", "reloginBrowserReadyInUse":
			ui.Text(c, a.text("reloginBrowserBeforeApply")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		case "reloginBrowserPrepared":
			ui.Text(c, a.text("reloginBrowserAfterPrepare")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if action.preservation != "" {
			ui.Text(c, "kae preservation restore "+action.preservation).FillWidth().FontSize(t.Rem(.8))
		}
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		if row.Tool == "codex" {
			label, mode := "reloginBrowserReview", "preview"
			if applyLabel != "" {
				label, mode = applyLabel, "apply"
			}
			actionButton(c, "key", a.text(label), true).Disabled(a.mutationRunning()).OnClick(func() { a.startBrowserRelogin(row, mode) })
		}
		actionButton(c, "check", a.text("reloginBrowserVerify"), true).Disabled(a.mutationRunning()).OnClick(func() { a.startBrowserRelogin(row, "verify") })
		if row.Tool == "claude" {
			actionButton(c, "info", a.text("reloginBrowserReview"), true).Disabled(a.mutationRunning()).OnClick(func() { a.startBrowserRelogin(row, "preview") })
		}
	})
}
