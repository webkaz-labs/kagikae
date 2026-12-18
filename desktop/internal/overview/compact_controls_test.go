package overview

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// TestManagementButtonsKeepTheirContentWidth opens each view whose button once
// stretched across the window and expects the button no wider than 24 rem and
// inside the window at 360, 820 and 1400 points.
func TestManagementButtonsKeepTheirContentWidth(t *testing.T) {
	failing := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	}
	management := func(a *App) func(*ui.Context) { return a.ManagementView }
	// column draws a part of a page alone, in a column as wide as the window.
	column := func(draw func(*App, *ui.Context)) func(*App) func(*ui.Context) {
		return func(a *App) func(*ui.Context) {
			return func(c *ui.Context) { ui.Column(c).FillWidth().Children(func() { draw(a, c) }) }
		}
	}
	reloginGuide := func(t *testing.T, row Account, options bool) *App {
		a := switchApp(t, failing)
		t.Cleanup(a.Close)
		a.Manage, a.Publish = func() {}, func(fn func()) { fn() }
		a.Accounts = []Account{row}
		a.setManagementSection(managementAccount)
		a.ManagementAccount = row.key()
		a.enterReloginGuide(row.key(), reloginFromOverview)
		a.managementReloginOptionsOpen = options
		return a
	}
	expiringClaude := Account{Tool: "claude", Name: "side", Active: true, GlobalMode: "shared", Credential: "expiring", ReloginCommand: claudeCommand("side")}
	callerDetail := func(t *testing.T) *App {
		a, _ := managedActivityApp(t)
		a.ConfigureCallerActivity("main", true, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
			return func(context.Context) currentactivity.Result { return currentFixture() }, func() {}
		}, a.Publish)
		a.openSessionDetail(sessionIdentity{threadID: "main"})
		return a
	}
	// managedFailure is the Codex list after the managed server could not be
	// read, launched from a Herdr pane with its caller's activity configured.
	managedFailure := func(t *testing.T) *App {
		a := sessionApp(t, failing)
		t.Cleanup(a.Close)
		a.Publish = func(fn func()) { fn() }
		a.herdrCallerPresent, a.herdrExpectedSessionID = true, "main"
		a.ConfigureCallerActivity("main", true, func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()) {
			return nil, nil
		}, a.Publish)
		a.setManagementSection(managementSessions)
		a.sessionState = "unavailable"
		return a
	}
	renewals := func(t *testing.T) *App {
		a := switchApp(t, failing)
		t.Cleanup(a.Close)
		a.Reader.run = failing
		a.Publish, a.Manage = func(func()) {}, func() {}
		a.cliIntent = true
		a.ConfigureAutomaticRenewal(a.Switcher.run)
		a.Accounts = []Account{{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"}, {Tool: "claude", Name: "side"}}
		return a
	}
	failedRenewals := func(t *testing.T) *App {
		a := renewals(t)
		a.automaticRenewal.report = automaticRenewalReport{status: "pending"}
		a.claudeRenewal.report = automaticRenewalReport{status: "pending"}
		a.automaticRenewal.failed, a.claudeRenewal.failed = true, true
		return a
	}
	retry := func(provider string) func(*App) string {
		return func(a *App) string {
			return fmt.Sprintf(a.text("automaticRenewalActionName"), provider, a.text("automaticRenewalRetry"))
		}
	}
	text := func(key string) func(*App) string { return func(a *App) string { return a.text(key) } }
	for _, tc := range []struct {
		name string
		// darwin marks a button only the macOS browser login offers.
		darwin bool
		open   func(t *testing.T) *App
		view   func(*App) func(*ui.Context)
		button func(*App) string
	}{
		{"claude saved record", false, func(t *testing.T) *App {
			a := New(true)
			t.Cleanup(a.Close)
			a.setSessionTool("claude")
			a.setManagementSection(managementSessions)
			return a
		}, management, func(*App) string { return "保存した作業記録を開く、side-project / 入力検証" }},
		{"codex saved records", false, func(t *testing.T) *App { return desktopLinkEntryApp(t, true) }, management, text("desktopLinkOpen")},
		{"session detail caller activity", false, callerDetail, management, text("sessionActivityOpen")},
		{"managed failure Herdr read", false, managedFailure, management, text("sessionsReadCaller")},
		{"managed failure caller activity", false, managedFailure, management, text("activityAction")},
		{"re-login Chrome profile", true, func(t *testing.T) *App { return reloginGuide(t, expiringClaude, true) }, management, text("chromeMapping")},
		{"re-login command copy", false, func(t *testing.T) *App { return reloginGuide(t, expiringClaude, true) }, management, text("reloginClaudeTerminalCopy")},
		{"re-login dedicated Chrome setup", true, func(t *testing.T) *App {
			a := reloginGuide(t, Account{Tool: "codex", Name: "side", GlobalMode: "shared"}, false)
			a.browserRelogin = &browserRelogin{
				key: "codex/side", mode: "preview", status: "reloginBrowserProfileMissing",
				dedicatedMissing: true, guide: a.reloginGuideGeneration, switcher: a.Switcher,
			}
			return a
		}, management, text("reloginBrowserSetup")},
		{"settings approve in Chrome", true, func(t *testing.T) *App {
			a := renewals(t)
			a.claudeRenewal.report = automaticRenewalReport{status: "active", lastChecks: []automaticRenewalCheck{
				{Account: "side", Result: "relogin_needed", CheckedAt: time.Now()},
			}}
			return a
		}, column(func(a *App, c *ui.Context) { a.renewalSettings(c, false) }), func(a *App) string {
			return a.approveInChromeLabel(accountRegistration(a.Accounts, "claude", "side"))
		}},
		{"overview Codex renewal retry", false, failedRenewals, column(func(a *App, c *ui.Context) { a.automaticRenewalConsent(c) }), retry("Codex")},
		{"overview Claude renewal retry", false, failedRenewals, column(func(a *App, c *ui.Context) { a.claudeRenewalOverview(c) }), retry("Claude")},
		{"overview sign-in cancel", true, func(t *testing.T) *App {
			j := newOrdinaryCodexJourney(t)
			j.reviewCodex(ordinaryCodexPreview())
			j.prepareCodex()
			return j.a
		}, func(a *App) func(*ui.Context) { return a.View }, text("reloginBrowserCancel")},
		{"overview saved approval discard", true, func(t *testing.T) *App {
			j := newOrdinaryCodexJourney(t)
			j.saveCodex()
			return j.a
		}, func(a *App) func(*ui.Context) { return a.View }, text("reloginOrdinaryCodexDiscard")},
	} {
		for _, width := range []int{360, 820, 1400} {
			t.Run(fmt.Sprint(tc.name, "-", width), func(t *testing.T) {
				if tc.darwin && runtime.GOOS != "darwin" {
					t.Skip("the CLI browser login requires macOS")
				}
				a := tc.open(t)
				view := tc.view(a)
				var cap float32
				tt := ui.NewTester(func(c *ui.Context) { cap = c.Theme().Rem(24); view(c) }, width, 1400)
				tt.SetLocale(map[bool]string{false: "en", true: "ja"}[a.Japanese])
				tt.Frame()
				label := tc.button(a)
				button, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("no %q button: %v", label, tt.Texts())
				}
				if button.Bounds.W > cap+.5 {
					t.Fatalf("%q is %v wide, cap %v", label, button.Bounds.W, cap)
				}
				assertWithinWidth(t, tt, width)
			})
		}
	}
}
