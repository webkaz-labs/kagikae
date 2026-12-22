package overview

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func managedLoginRefusalApp(t *testing.T, reason, relogin string) *App {
	t.Helper()
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"` + reason + `"` + relogin + "}")}, nil
	})
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"},
		{Tool: "claude", Name: "side", GlobalMode: "shared"},
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared"},
	}
	a.ManagementAccount = "claude/side"
	a.Publish = func(fn func()) { fn() }
	a.Manage = func() {}
	return a
}

// 中止した切替の結果を残したまま計画し直して、また中止されても、管理画面は両方を出す。
func TestManagementShowsARefusedPlanAboveARefusedResult(t *testing.T) {
	a := managedLoginRefusalApp(t, "managed_login_required", `,"relogin_command":["kae","relogin","claude","side"]`)
	target := switchTarget{Tool: "claude", Account: "side"}
	a.setManagementSection(managementAccount)
	plan, result := a.Switcher.execute(t.Context(), target, true), a.Switcher.execute(t.Context(), target, false)
	a.switchPlan, a.switchResult = &plan, &result
	view := ui.NewTester(func(c *ui.Context) { a.managementSwitchControls(c) }, 600, 900)
	if shown := strings.Count(strings.Join(view.Texts(), "\n"), "kae relogin claude side"); shown != 2 {
		t.Fatal("the plan and the result do not each offer the re-login", shown, view.Texts())
	}
}

// 保存済みアカウントに識別情報が無くて止まった切替は、再ログインを出さず、一覧の行のコマンドでも
// 補わない。保存し直すコマンドは CLI が示すものだけを出し、示さなければ kae の更新を案内する。
func TestSwitchWithoutASavedIdentityOffersNoRelogin(t *testing.T) {
	const restore = `,"recapture":{"command":["kae","add","--restore","claude","side"]}`
	for _, tc := range []struct {
		name, report  string
		mode          switchMode
		command, hint string
		noLogin       bool // 管理ログインも無い（managed_login_required）
	}{
		{"inactive", restore, switchShared, "kae add --restore claude side", "switchRecaptureHint", false},
		{"isolated", restore, switchIsolated, "kae add --restore claude side", "switchRecaptureHint", false},
		{"no managed login", restore, switchShared, "kae add --restore claude side", "switchRecaptureHint", true},
		{"isolated without a managed login", restore, switchIsolated, "kae add --restore claude side", "switchRecaptureHint", true},
		{"no managed login, unknown capture", `,"recapture":{"command":["kae","add","claude","main"]}`, switchShared, "", "switchRecaptureUnnamedHint", true},
		{"inactive under the reference", `,"recapture":{"command":["kae","add","claude","side"]}`, switchShared, "kae add claude side", "switchRecaptureHint", false},
		{"active under the reference", `,"recapture":{"command":["kae","add","claude","side"],"switch_first":true}`, switchShared, "kae add claude side", "switchRecaptureSwitchFirstHint", false},
		{"active", `,"recapture":{"command":["kae","relogin","claude"]}`, switchShared, "kae relogin claude", "switchRecaptureHint", false},
		{"earlier CLI", "", switchShared, "", "switchRecaptureUnnamedHint", false},
		{"another account's re-login", `,"relogin_command":["kae","relogin","claude","main"]`, switchShared, "", "switchRecaptureUnnamedHint", false},
		{"another account's capture", `,"recapture":{"command":["kae","add","claude","main"],"switch_first":true}`, switchShared, "", "switchRecaptureUnnamedHint", false},
	} {
		for _, stage := range []string{"preview", "result"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				reason := switchOwnershipUnverified
				if tc.noLogin {
					reason = switchManagedLoginRequired
				}
				a := managedLoginRefusalApp(t, reason, tc.report)
				a.Accounts[1].ReloginCommand = []string{"kae", "relogin", "claude", "side"}
				target := switchTarget{Tool: "claude", Account: "side", Mode: tc.mode}
				a.managementSwitchMode = tc.mode
				outcome := a.Switcher.execute(t.Context(), target, stage == "preview")
				check := func(screen func(*ui.Context)) *ui.Tester {
					t.Helper()
					view := ui.NewTester(screen, 600, 900)
					texts := strings.Join(view.Texts(), "\n")
					if !strings.Contains(texts, a.text("switchReason:"+switchIdentityUnrecorded)) || strings.Count(texts, a.text(tc.hint)) != 1 ||
						strings.Contains(texts, a.text("switchRecaptureThenReloginHint")) != (tc.noLogin && tc.command != "") ||
						strings.Contains(texts, "kae relogin claude side") || view.HasText(a.text("accountReloginOpen")) || view.HasText(a.text("switchUnknown")) {
						t.Fatal("the stopped switch does not name the capture alone", texts)
					}
					return view
				}
				copies := func(view *ui.Tester) {
					t.Helper()
					if _, offered := view.Access(a.text("reloginCommandCopy")); offered != (tc.command != "") {
						t.Fatal("the copy action does not follow the CLI's command", view.Texts())
					}
					if tc.command == "" {
						return
					}
					if err := view.Click(a.text("reloginCommandCopy")); err != nil || !view.HasText(tc.command) || view.Clipboard() != tc.command {
						t.Fatal("the capture was not copied", err, view.Clipboard())
					}
				}
				if stage == "preview" {
					a.switchPlan = &outcome
				} else {
					a.switchResult = &outcome
					check(a.quickSwitchStatus)
				}
				a.setManagementSection(managementAccount)
				copies(check(a.managementSwitchControls))
				if stage == "preview" {
					a.quickSwitchTarget = &target
				}
				a.quickSwitchOpen = true
				copies(check(a.View))
			})
		}
	}
}

// 管理ログインが無いか別のアカウントのもので止まった切替は、計画でも結果でも、CLI が示すコマンドの
// コピーと、そのアカウントの再ログインを開くボタンを出す。
func TestManagedLoginRefusalOffersTheRelogin(t *testing.T) {
	const command = "kae relogin claude side"
	const named = `,"relogin_command":["kae","relogin","claude","side"]`
	for _, tc := range []struct {
		name, reason, relogin string
		mode                  switchMode
		copies                bool
	}{
		{"command", "managed_login_required", named, switchShared, true},
		{"no command", "managed_login_required", "", switchShared, false},
		{"another account's command", "managed_login_required", `,"relogin_command":["kae","relogin","claude","main"]`, switchShared, false},
		{"another account's login", "ownership_mismatch", named, switchShared, true},
		{"unconfirmed login", "ownership_unverified", named, switchShared, true},
		{"isolated without a login", "managed_login_required", named, switchIsolated, true},
	} {
		target := switchTarget{Tool: "claude", Account: "side", Mode: tc.mode}
		for _, stage := range []string{"preview", "result"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				set := func(a *App) {
					outcome := a.Switcher.execute(t.Context(), target, stage == "preview")
					if stage == "preview" {
						a.quickSwitchTarget, a.switchPlan = &target, &outcome
					} else {
						a.switchResult = &outcome
					}
				}
				check := func(a *App, view *ui.Tester) {
					t.Helper()
					if !strings.Contains(strings.Join(view.Texts(), "\n"), a.text("switchReason:"+tc.reason)) || view.HasText(a.text("switchUnknown")) {
						t.Fatal("the stopped switch does not name its reason", view.Texts())
					}
					named := 0
					for _, text := range view.Texts() {
						named += strings.Count(text, command)
					}
					if named != 1 {
						t.Fatal("the command is not named exactly once", named, view.Texts())
					}
					if _, ok := view.Access(a.text("reloginCommandCopy")); ok != tc.copies {
						t.Fatal("the copy action does not follow the CLI's command", view.Texts())
					}
					if tc.copies {
						if err := view.Click(a.text("reloginCommandCopy")); err != nil || view.Clipboard() != command || !view.HasText(a.text("commandCopied")) {
							t.Fatal("the command was not copied", err, view.Clipboard())
						}
					}
				}

				a := managedLoginRefusalApp(t, tc.reason, tc.relogin)
				set(a)
				a.quickSwitchOpen = true
				a.chooseFilter("codex") // the refused account is hidden behind the review
				view := ui.NewTester(a.View, 450, 640)
				check(a, view)
				if err := view.Click(a.text("accountReloginOpen")); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
				side := a.Accounts[1]
				if a.canBrowserRelogin(side) {
					if a.inlineReloginKey != side.key() || !view.HasText(a.text("reloginBrowserReview")) {
						t.Fatal("the account's re-login did not open", view.Texts())
					}
					view.Key(0, ui.KeyEscape)
					view.Frame()
					if a.inlineReloginKey != "" || !a.quickSwitchOpen || !view.Focused(a.text("accountReloginOpen")) {
						t.Fatal("closing the re-login did not return to the stopped switch", view.Texts())
					}
				} else if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+side.key() {
					t.Fatal("the account's re-login guide did not open")
				}

				a = managedLoginRefusalApp(t, tc.reason, tc.relogin)
				set(a)
				a.quickSwitchTarget = nil
				a.managementSwitchMode = tc.mode
				a.setManagementSection(managementAccount)
				if stage == "preview" {
					outcome := a.Switcher.execute(t.Context(), target, true)
					a.switchPlan = &outcome
				}
				controls := ui.NewTester(func(c *ui.Context) { a.managementSwitchControls(c) }, 600, 700)
				check(a, controls)
				if err := controls.Click(a.text("accountReloginOpen")); err != nil {
					t.Fatal(err, controls.Texts())
				}
				if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+side.key() {
					t.Fatal("Management did not open the account's re-login")
				}
			})
		}
	}
}
