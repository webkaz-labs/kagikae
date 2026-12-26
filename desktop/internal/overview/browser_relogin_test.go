package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestBrowserReloginUsesReviewedAccountAndScope(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		tool, action, status, occupancy, previewStatus          string
		setupReason, setupStatus, previewReason                 string
		previewExit                                             int
		prepare, dedicated, missing, mappedMissing, cancelApply bool
		omitProfile, unverifiedProfile                          bool
		refusal                                                 runner.ReadResult
	}{
		{tool: "codex", action: "apply", dedicated: true, occupancy: "unknown", previewStatus: "reloginBrowserReady"},
		{tool: "codex", action: "auto-apply", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true},
		{
			tool: "codex", action: "busy", status: "reloginBrowserSavedBusy", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true,
			refusal: runner.ReadResult{ExitCode: 4, Stdout: []byte(`{"schema_version":1,"error_code":"lock_busy"}`)},
		},
		{
			tool: "codex", action: "unverified version", status: "reloginBrowserSavedVersion", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true,
			refusal: runner.ReadResult{ExitCode: 4, Stdout: []byte(`{"schema_version":1,"error_code":"lock_busy","unverified_codex_version":"0.171.0"}`)},
		},
		{
			tool: "codex", action: "unsupported", status: "reloginBrowserApplyLimited", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true,
			refusal: runner.ReadResult{ExitCode: 5, Stdout: []byte(`{"schema_version":1,"error_code":"unsupported"}`)},
		},
		{
			tool: "codex", action: "expired", status: "reloginBrowserSavedMissing", occupancy: "unknown", previewStatus: "reloginBrowserReady", prepare: true,
			refusal: runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"error_code":"unsafe_refused","reason":"prepared_login_unavailable"}`)},
		},
		{
			tool: "codex", action: "cancel before write", status: "reloginBrowserSavedInterrupted", occupancy: "unknown", prepare: true, cancelApply: true,
			refusal: runner.ReadResult{ExitCode: 130, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"cancelled","reason":"prepared_login_retryable"}`)},
		},
		{
			tool: "codex", action: "read failure", status: "reloginBrowserSavedReadFailed", occupancy: "unknown", prepare: true,
			refusal: runner.ReadResult{ExitCode: 9, Stdout: []byte(`{"schema_version":1,"error_code":"secret_store","reason":"prepared_login_retryable"}`)},
		},
		{
			tool: "codex", action: "cancel with uncertain write", status: "reloginBrowserApplyUnknown", occupancy: "unknown", prepare: true, cancelApply: true,
			refusal: runner.ReadResult{ExitCode: 3, Stdout: []byte(`{"schema_version":1,"error_code":"auth_missing","reason":"managed_reauth_unconfirmed","preservation_id":"0123456789abcdef0123456789abcdef"}`)},
		},
		{
			tool: "codex", action: "update interrupted before write", status: "reloginBrowserSavedMissing", occupancy: "unknown", cancelApply: true,
			refusal: runner.ReadResult{ExitCode: 130, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"cancelled","reason":"prepared_login_retryable","preservation_id":"0123456789abcdef0123456789abcdef"}`)},
		},
		{
			tool: "codex", action: "update could not read approval", status: "reloginBrowserSavedMissing", occupancy: "unknown",
			refusal: runner.ReadResult{ExitCode: 9, Stdout: []byte(`{"schema_version":1,"error_code":"secret_store","reason":"prepared_login_retryable"}`)},
		},
		{
			tool: "codex", action: "update write unconfirmed", status: "reloginBrowserApplyUnknown", occupancy: "unknown",
			refusal: runner.ReadResult{ExitCode: 9, Stdout: []byte(`{"schema_version":1,"error_code":"secret_store","preservation_id":"0123456789abcdef0123456789abcdef"}`)},
		},
		{
			tool: "codex", action: "update cancelled without a result", status: "reloginBrowserApplyUnknown", occupancy: "unknown", cancelApply: true,
			refusal: runner.ReadResult{ExitCode: -1},
		},
		{
			tool: "codex", action: "apply-only cancelled without a result", status: "reloginBrowserApplyUnknown", occupancy: "unknown", prepare: true, cancelApply: true,
			refusal: runner.ReadResult{ExitCode: -1},
		},
		{tool: "codex", action: "cancel after confirmed write", occupancy: "unknown", prepare: true, cancelApply: true},
		{tool: "codex", action: "first-time setup", missing: true, occupancy: "unknown", previewStatus: "reloginBrowserProfileMissing", status: "reloginBrowserVerified"},
		{tool: "claude", action: "destination missing", previewExit: 7, previewStatus: "reloginBrowserStoreMissing", status: "reloginBrowserEmail"},
		{tool: "codex", action: "destination missing", previewExit: 7, previewStatus: "reloginBrowserStoreMissing", status: "reloginBrowserVerified"},
		{tool: "claude", action: "profile omitted", omitProfile: true, occupancy: "unknown", status: "reloginBrowserEmail"},
		{tool: "codex", action: "profile unverified", unverifiedProfile: true, occupancy: "unknown", status: "reloginBrowserVerified"},
		{tool: "codex", action: "profile unavailable refusal", previewExit: 10, previewReason: "browser_profile_unavailable", status: "reloginBrowserVerified"},
		{tool: "codex", action: "verify", status: "reloginBrowserVerified", occupancy: "unknown", previewStatus: "reloginBrowserReady"},
		{tool: "codex", action: "mapping removed", status: "reloginBrowserVerified", occupancy: "unknown", previewStatus: "reloginBrowserReady"},
		{tool: "claude", action: "verify", dedicated: true, status: "reloginBrowserEmail", occupancy: "in_use", previewStatus: "reloginBrowserClaudeInUse"},
		{tool: "claude", action: "busy", status: "reloginBrowserEmail", occupancy: "in_use", previewStatus: "reloginBrowserClaudeInUse"},
		{tool: "claude", action: "absent", status: "reloginBrowserEmail", previewStatus: "reloginBrowserStoreMissing", previewExit: 7},
		{tool: "claude", action: "unverified", status: "reloginBrowserEmail", previewStatus: "reloginBrowserStoreMissing", previewExit: 10},
		{
			tool: "codex", action: "mapped-directory-missing", occupancy: "unknown", mappedMissing: true,
			previewStatus: "reloginBrowserMappedFolder", status: "reloginBrowserVerified",
			setupReason: "browser_profile_configured", setupStatus: "reloginBrowserSetupMapped",
		},
		{
			tool: "claude", action: "in use with a missing mapped directory", occupancy: "in_use", mappedMissing: true,
			previewStatus: "reloginBrowserMappedFolder", status: "reloginBrowserEmail",
		},
		{
			tool: "claude", action: "mapped-review-unavailable", previewExit: 7,
			previewStatus: "reloginBrowserStoreMissing", status: "reloginBrowserEmail",
			setupReason: "browser_profile_configured", setupStatus: "reloginBrowserSetupMapped",
		},
		{
			tool: "claude", action: "legacy-setup-refusal", occupancy: "unknown", previewStatus: "reloginBrowserClaudeReady",
			status: "reloginBrowserEmail", setupReason: "browser_profile_unavailable", setupStatus: "reloginBrowserSetupCheck",
		},
	} {
		t.Run(tc.tool+"/"+tc.action, func(t *testing.T) {
			published := make(chan func(), 4)
			calls := make(chan runner.ReadRequest, 3)
			refusal := tc.refusal
			previews := 0
			cancelApply := tc.cancelApply
			a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				calls <- req
				if slices.Contains(req.Args, "--setup-browser") {
					if tc.setupReason != "" {
						return runner.ReadResult{ExitCode: 10, Stdout: fmt.Appendf(nil, `{"schema_version":1,"error_code":"unsafe_refused","reason":%q}`, tc.setupReason)}, nil
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":%q,"account":"side","status":"browser_setup_opened"}`, tc.tool)}, nil
				}
				if slices.Contains(req.Args, "--dry-run") {
					if slices.Contains(req.Args, "main") {
						return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"main","scope":"shared-config","occupancy":"unknown"}`)}, nil
					}
					previews++
					if tc.action == "mapping removed" {
						switch previews {
						case 2:
							return runner.ReadResult{ExitCode: 7, Stdout: []byte(`{"schema_version":1,"error_code":"not_found","reason":"scope_unavailable"}`)}, nil
						case 3:
							return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","occupancy":"unknown"}`)}, nil
						}
					}
					if tc.previewExit != 0 {
						code := "not_found"
						if tc.previewExit == 10 {
							code = "unsafe_refused"
						}
						reason := tc.previewReason
						if reason == "" {
							reason = "scope_unavailable"
						}
						return runner.ReadResult{ExitCode: tc.previewExit, Stdout: fmt.Appendf(nil, `{"schema_version":1,"error_code":%q,"reason":%q}`, code, reason)}, nil
					}
					profile := `{"alias":"work","directory_status":"directory_present"}`
					if tc.dedicated {
						profile = `{"alias":"","directory":"Default","directory_status":"directory_present","dedicated":true}`
					} else if tc.mappedMissing {
						profile = `{"alias":"work","directory":"Profile 2","directory_status":"directory_missing"}`
					} else if tc.missing {
						profile = `{"alias":"","directory":"Default","directory_status":"directory_missing","dedicated":true,"prepare_on_relogin":true}`
					} else if tc.unverifiedProfile {
						profile = `{"alias":"","directory":"Default","directory_status":"unverified","dedicated":true}`
					}
					profileField := `,"chrome_profile":` + profile
					profileField += `,"chrome_review_id":"` + fixtureChromeReview + `"`
					if tc.omitProfile {
						profileField = ""
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":%q,"account":"side","scope":"shared-config","occupancy":%q%s}`, tc.tool, tc.occupancy, profileField)}, nil
				}
				if slices.Contains(req.Args, "--verify-browser") {
					if tc.tool == "claude" {
						return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"claude","account":"side","status":"email_matched"}`)}, nil
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":"codex","account":%q,"status":"verified"}`, req.Args[2])}, nil
				}
				applyOnly := slices.Contains(req.Args, "--browser-login")
				if tc.prepare && !applyOnly {
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared","prepared_id":"0123456789abcdef0123456789abcdef"}`)}, nil
				}
				if cancelApply {
					<-ctx.Done()
					cancelApply = false
				}
				if refusal.ExitCode != 0 {
					result := refusal
					refusal = runner.ReadResult{}
					return result, nil
				}
				if applyOnly {
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"applied","preservation_id":"0123456789abcdef0123456789abcdef"}`)}, nil
				}
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","preservation_id":"0123456789abcdef0123456789abcdef"}`)}, nil
			})
			a.Publish = func(f func()) { published <- f }
			a.ReturnOverview = func() {}
			a.cliIntent = false
			a.managementSection = managementAccount
			a.ManagementAccount = tc.tool + "/side"
			a.SessionTool = tc.tool
			a.managementAccountDetail = true
			view := ui.NewTester(a.ManagementView, 450, 700)
			click := func(key string) {
				t.Helper()
				if err := view.Click(a.text(key)); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
			}
			finish := func(args []string, graceful bool) {
				t.Helper()
				select {
				case req := <-calls:
					wantReview := ""
					if graceful && slices.Contains(args, "--scope") && !slices.Contains(args, "--browser-login") {
						wantReview = fixtureChromeReview
					}
					if !slices.Equal(req.Args, args) || req.BrowserRelogin != graceful ||
						req.ReviewedChromeProfile != wantReview {
						t.Fatalf("unexpected browser CLI request: %+v", req)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("missing CLI request")
				}
				select {
				case complete := <-published:
					complete()
					view.Frame()
				case <-time.After(2 * time.Second):
					t.Fatal("missing browser result")
				}
			}
			click("reloginBrowserOpenGuide")
			if len(calls) != 0 {
				t.Fatal("opening the guide started a subprocess")
			}
			confirm := "reloginBrowserStart"
			if tc.tool == "claude" {
				confirm = "reloginBrowserContinueChrome"
			}
			if view.HasText(a.text("reloginBrowserVerify")) || view.HasText(a.text(confirm)) ||
				view.HasText(a.text("reloginBrowserSetup")) ||
				!view.HasText(a.text("reloginBrowserReview")) {
				t.Fatal("initial guide must lead with re-login and keep alternative actions collapsed", view.Texts())
			}
			openOptions := func() {
				t.Helper()
				options, ok := view.AccessByRole(ui.RoleDisclosure, a.text("reloginBrowserOptions"))
				if !ok {
					t.Fatal("missing other sign-in options disclosure", view.Texts())
				}
				if !options.Expanded {
					click("reloginBrowserOptions")
				}
			}
			if tc.dedicated {
				openOptions()
				click("reloginBrowserSetup")
				if !view.HasText(a.text("reloginBrowserOpeningSetup")) ||
					view.HasText(a.text("reloginBrowserWaiting")) {
					t.Fatal("setup should report that Chrome is opening", view.Texts())
				}
				finish([]string{"relogin", tc.tool, "side", "--json", "--setup-browser"}, true)
				if !view.HasText(a.text("reloginBrowserSetupOpened")) ||
					view.HasText(a.text("reloginBrowserApplied")) ||
					view.HasText(a.text("reloginBrowserVerified")) || view.HasText(a.text("reloginBrowserClaudeVerified")) ||
					!view.HasText(a.text("reloginBrowserVerify")) || !view.HasText(a.text("reloginBrowserReview")) ||
					a.mutationRunning() {
					t.Fatal("setup should prompt for Chrome sign-in and keep the existing guide actions", view.Texts())
				}
			}
			if tc.setupReason != "" {
				openOptions()
				click("reloginBrowserSetup")
				finish([]string{"relogin", tc.tool, "side", "--json", "--setup-browser"}, true)
				if !view.HasText(a.text(tc.setupStatus)) || view.HasText(a.text("reloginBrowserSetupOpened")) {
					t.Fatal("setup did not explain the profile refusal", view.Texts())
				}
			}
			click("reloginBrowserReview")
			if !view.Focused(a.text("reloginBrowserChecking")) {
				t.Fatal("the pending preview lost keyboard focus")
			}
			if view.HasText(a.text("reloginBrowserReview")) {
				t.Fatal("the pending preview still shows the initial action")
			}
			finish([]string{"relogin", tc.tool, "side", "--json", "--scope", "shared-config", "--dry-run"}, false)
			if len(calls) != 0 {
				t.Fatal("the preview automatically started a browser operation")
			}
			mapped := tc.previewExit == 0 && !tc.dedicated && !tc.missing && !tc.omitProfile && !tc.unverifiedProfile
			if view.HasText(a.text("reloginBrowserReview")) {
				t.Fatal("the completed preview still shows the initial action")
			}
			if view.HasText("Chrome profile at review: work") != mapped ||
				view.HasText(a.text("reloginBrowserDedicated")) != tc.dedicated ||
				tc.previewStatus != "" && !view.HasText(a.text(tc.previewStatus)) {
				t.Fatal("the guide omitted the reviewed profile")
			}
			if tc.omitProfile || tc.unverifiedProfile || tc.previewReason != "" || tc.action == "destination missing" {
				if view.HasText(a.text("reloginBrowserSetup")) || view.HasText(a.text(confirm)) ||
					!strings.Contains(strings.Join(view.Texts(), "\n"), "kae edit") {
					t.Fatal("uncertain profile evidence promoted setup or omitted mapping guidance", view.Texts())
				}
				openOptions()
				if !view.HasText(a.text("reloginBrowserSetup")) {
					t.Fatal("uncertain profile evidence lost the advanced setup path", view.Texts())
				}
			}
			if tc.missing {
				if view.HasText(a.text("reloginBrowserSetup")) || !view.HasText(a.text("reloginBrowserStart")) {
					t.Fatal("first sign-in should use the normal action without a separate setup", view.Texts())
				}
				click("reloginBrowserStart")
				finish([]string{"relogin", tc.tool, "side", "--json", "--scope", "shared-config"}, true)
			}
			if tc.tool == "claude" && view.HasText(a.text(confirm)) {
				t.Fatal("Claude preview exposed a saved-login update or omitted its scope", view.Texts())
			}
			if tc.tool == "claude" && tc.occupancy == "in_use" {
				a.startBrowserRelogin(Account{Tool: tc.tool, Name: "side"}, browserApplyClaude)
				if a.mutationRunning() || !view.HasText(a.text("reloginBrowserClaudeCloseSessions")) ||
					!view.HasText(a.text("reloginBrowserReviewAgain")) {
					t.Fatal("busy Claude preview must block Apply and allow re-review", view.Texts())
				}
			}
			if tc.mappedMissing && (view.HasText(a.text("reloginBrowserStart")) || !view.HasText("Chrome profile at review: work")) {
				t.Fatal("the unavailable mapping should identify the reviewed profile without enabling an update", view.Texts())
			}
			if mapped {
				openOptions()
				if view.HasText(a.text("reloginBrowserSetup")) {
					t.Fatal("the guide offered dedicated setup for an explicitly mapped account", view.Texts())
				}
			}
			if tc.action == "mapped-review-unavailable" {
				openOptions()
				if view.HasText(a.text("reloginBrowserSetup")) {
					t.Fatal("a failed review forgot that Chrome is mapped", view.Texts())
				}
				a.setManagementSection(managementAccount)
				a.enterReloginGuide(tc.tool+"/side", reloginFromManagement)
				view.Frame()
				openOptions()
				if !view.HasText(a.text("reloginBrowserSetup")) || view.HasText(a.text("reloginBrowserSetupMapped")) {
					t.Fatal("reopening the guide kept stale Chrome mapping evidence", view.Texts())
				}
			}
			if tc.previewStatus == "reloginBrowserReady" && !view.HasText("Codex shared-config login. Current use unknown.") {
				t.Fatal("the review did not disclose unknown occupancy", view.Texts())
			}
			if tc.action == "mapping removed" {
				args := []string{"relogin", "codex", "side", "--json", "--scope", "shared-config", "--dry-run"}
				// A Codex review with a verified profile has a confirmation as its
				// primary action. Request the same read again without approving.
				a.startBrowserRelogin(Account{Tool: "codex", Name: "side"}, "preview")
				finish(args, false)
				if view.HasText(a.text("reloginBrowserSetup")) || !view.HasText(a.text("reloginBrowserStoreMissing")) {
					t.Fatal("failed lookup displaced the earlier mapping", view.Texts())
				}
				click("reloginBrowserReviewAgain")
				finish(args, false)
				if !view.HasText(a.text("reloginBrowserSetup")) || !view.HasText(a.text("reloginBrowserProfileUnknown")) ||
					view.HasText(a.text("reloginBrowserStart")) {
					t.Fatal("successful omitted profile did not replace stale mapping evidence", view.Texts())
				}
			}
			if tc.action == "apply" || tc.prepare || tc.refusal.ExitCode != 0 {
				args := []string{"relogin", "codex", "side", "--json", "--scope", "shared-config"}
				const receipt = "0123456789abcdef0123456789abcdef"
				const restore = "kae preservation restore " + receipt
				click("reloginBrowserStart")
				focus := "reloginBrowserCancel"
				if tc.action == "auto-apply" {
					focus = "managementOverview"
					for range 8 {
						if view.Focused(a.text(focus)) {
							break
						}
						view.Key(0, ui.KeyTab)
					}
					if !view.Focused(a.text(focus)) {
						t.Fatal("expected Tab from Cancel to move to Back")
					}
				}
				if tc.cancelApply && !tc.prepare {
					click("reloginBrowserCancel")
				}
				finish(args, true)
				preparedArgs := append(args, "--browser-login", "apply:0123456789abcdef0123456789abcdef")
				if tc.prepare {
					if !view.HasText(a.text("reloginBrowserApplyingSaved")) || !view.HasText(a.text("reloginBrowserCancel")) {
						t.Fatal("apply-only progress and cancellation were not visible", view.Texts())
					}
					if !view.Focused(a.text(focus)) {
						t.Fatal("automatic apply did not preserve keyboard focus", view.Texts())
					}
					if tc.cancelApply {
						click("reloginBrowserCancel")
					}
					finish(preparedArgs, true)
				}
				if tc.refusal.ExitCode != 0 {
					if !a.CanQuit() || !view.HasText(a.text(tc.status)) || view.HasText(a.text("reloginBrowserApplied")) ||
						view.HasText(a.text("reloginBrowserSetup")) {
						t.Fatal("the refusal did not stop with the saved approval available", view.Texts())
					}
					if version := fmt.Sprintf(a.text("reloginBrowserCodexVersion"), "0.171.0"); view.HasText(version) != (tc.status == "reloginBrowserSavedVersion") {
						t.Fatal("the running Codex version is not shown exactly when it is the reason", view.Texts())
					}
					if tc.status == "reloginBrowserSavedMissing" {
						if !view.HasText(a.text("reloginBrowserReviewAgain")) || view.HasText(a.text("reloginBrowserApplySaved")) {
							t.Fatal("expired approval did not leave a fresh read-only review available", view.Texts())
						}
						click("reloginBrowserReviewAgain")
						finish(append(args, "--dry-run"), false)
						return
					}
					if tc.status == "reloginBrowserSavedReadFailed" {
						a.HideManagement()
						view.Frame()
						click("reloginBrowserOpenGuide")
						if !view.HasText(a.text("reloginBrowserApplySaved")) || !view.HasText(a.text(tc.status)) {
							t.Fatal("reopening the guide lost the approval after a temporary read failure", view.Texts())
						}
					}
					if _, ok := view.AccessByRole(ui.RoleDisclosure, a.text("reloginBrowserOptions")); ok {
						openOptions()
					}
					saved := a.browserRelogin
					a.startBrowserRelogin(Account{Tool: tc.tool, Name: "side"}, "verify")
					if view.HasText(a.text("reloginBrowserVerify")) || a.browserRelogin != saved || a.mutationRunning() {
						t.Fatal("temporary verification could replace the pending saved approval", view.Texts())
					}
					if tc.action == "busy" || tc.cancelApply {
						a.setManagementSection(managementAccount)
						a.enterReloginGuide("codex/main", reloginFromManagement)
						view.Frame()
						click("reloginBrowserReview")
						finish([]string{"relogin", "codex", "main", "--json", "--scope", "shared-config", "--dry-run"}, false)
						openOptions()
						click("reloginBrowserVerify")
						finish([]string{"relogin", "codex", "main", "--json", "--verify-browser"}, true)
						a.setManagementSection(managementAccount)
						a.enterReloginGuide("codex/side", reloginFromManagement)
						view.Frame()
						if !view.HasText(a.text(tc.status)) {
							t.Fatal("reviewing and verifying another account lost the saved approval", view.Texts())
						}
					}
					if tc.status == "reloginBrowserApplyUnknown" {
						_, review := view.AccessByRole(ui.RoleButton, a.text("reloginBrowserReview"))
						wantRestore := strings.Contains(string(tc.refusal.Stdout), receipt)
						if view.HasText(restore) != wantRestore || view.HasText(a.text("reloginBrowserApplySaved")) ||
							review || view.HasText(a.text("reloginBrowserOptions")) || view.HasText(a.text("reloginCLIHelp")) {
							t.Fatal("uncertain write did not retain recovery guidance or block further sign-in", view.Texts())
						}
						a.startBrowserRelogin(Account{Tool: tc.tool, Name: "side"}, browserApplyPrepared)
						if a.mutationRunning() {
							t.Fatal("uncertain write could replay the approval")
						}
						return
					}
					click("reloginBrowserApplySaved")
					finish(preparedArgs, true)
				}
				if !view.HasText(a.text("reloginBrowserApplied")) || !view.HasText(restore) || view.HasText(a.text("reloginBrowserApplySaved")) {
					t.Fatal("the guide omitted the updated store or recovery", view.Texts())
				}
			} else {
				openOptions()
				if tc.action == "legacy-setup-refusal" && !view.HasText(a.text("reloginBrowserClaudePreviewOnly")) {
					t.Fatal("an older CLI preview did not explain the limited action", view.Texts())
				}
				click("reloginBrowserVerify")
				finish([]string{"relogin", tc.tool, "side", "--json", "--verify-browser"}, true)
				if !view.HasText(a.text(tc.status)) || view.HasText(a.text("reloginBrowserApplied")) {
					t.Fatal("temporary verification was not kept distinct from Apply")
				}
			}
		})
	}
}

const fixtureChromeReview = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const claudeApplyTarget = `"schema_version":1,"tool":"claude","account":"side","scope":"shared-config"`

func TestClaudeBrowserReloginRequiresExplicitCapabilityAndReceipt(t *testing.T) {
	row := Account{Tool: "claude", Name: "side"}
	review := `,"chrome_review_id":"` + fixtureChromeReview + `"`
	preview := claudeApplyTarget + `,"occupancy":"unknown","chrome_profile":{"alias":"work","directory_status":"directory_present"}`
	for _, tc := range []struct {
		name, body string
		mode       string
		exit       int
		warning    bool
		want       bool
		status     string
	}{
		{name: "compatible preview", body: preview + review + `,"apply_supported":true`, mode: "preview", want: true},
		{name: "legacy preview", body: preview, mode: "preview"},
		{name: "missing review identifier", body: preview + `,"apply_supported":true`, mode: "preview", status: "reloginBrowserReviewUnavailable"},
		{name: "first-time dedicated profile", body: claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_missing","prepare_on_relogin":true}` + review, mode: "preview", want: true},
		{name: "busy first-time dedicated profile", body: claudeApplyTarget + `,"occupancy":"in_use","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_missing","prepare_on_relogin":true}` + review, mode: "preview", want: true},
		{name: "open conversations beside a supported login", body: strings.Replace(preview, "unknown", "in_use", 1) + review + `,"apply_supported":true`, mode: "preview", want: true, status: "reloginBrowserClaudeReady"},
		{name: "in use without support", body: strings.Replace(preview, "unknown", "in_use", 1) + review, mode: "preview", status: "reloginBrowserClaudeInUse"},
		{name: "settings conflict beside open conversations", body: strings.Replace(preview, "unknown", "in_use", 1) + `,"reason":"claude_settings_conflict"`, mode: "preview", status: "reloginBrowserClaudeSettingsConflict"},
		{name: "missing explicit profile", body: claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"alias":"work","directory_status":"directory_missing"}`, mode: "preview"},
		{name: "false capability", body: preview + `,"apply_supported":false`, mode: "preview"},
		{name: "wrong capability type", body: preview + `,"apply_supported":"true"`, mode: "preview"},
		{name: "unknown profile", body: claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true`, mode: "preview"},
		{name: "ambiguous result", body: preview + `,"apply_supported":true,"reason":"scope_unavailable"`, mode: "preview"},
		{name: "preview settings conflict", body: preview + `,"reason":"claude_settings_conflict"`, mode: "preview", status: "reloginBrowserClaudeSettingsConflict"},
		{name: "settings changed after preview", body: `"schema_version":1,"error_code":"unsafe_refused","reason":"claude_settings_conflict"`, mode: browserApplyClaude, exit: 10, status: "reloginBrowserClaudeSettingsConflict"},
		{name: "failed preview", body: preview + `,"apply_supported":true`, mode: "preview", exit: 7},
		{name: "preview with warning", body: preview + `,"apply_supported":true`, mode: "preview", warning: true},
		{name: "applied", body: claudeApplyTarget + `,"status":"applied"`, mode: browserApplyClaude, want: true},
		{name: "legacy apply", body: claudeApplyTarget, mode: browserApplyClaude},
		{name: "verified only", body: claudeApplyTarget + `,"status":"verified"`, mode: browserApplyClaude},
		{name: "prepared only", body: claudeApplyTarget + `,"status":"prepared"`, mode: browserApplyClaude},
		{name: "contradictory receipt", body: claudeApplyTarget + `,"status":"applied","error_code":"unsafe_refused"`, mode: browserApplyClaude},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := runner.ReadResult{Stdout: []byte("{" + tc.body + "}"), ExitCode: tc.exit, Warning: tc.warning}
			got := decodeBrowserRelogin(row, tc.mode, browserSharedScope, raw, nil)
			if confirmed := got.applyMode() == browserApplyClaude || got.status == "reloginBrowserClaudeApplied"; confirmed != tc.want {
				t.Fatalf("unexpected Claude result: %+v", got)
			}
			if tc.status != "" && got.status != tc.status {
				t.Fatalf("status = %q, want %q", got.status, tc.status)
			}
		})
	}
	for _, mutation := range [][2]string{
		{`"schema_version":1`, `"schema_version":2`},
		{`"tool":"claude"`, `"tool":"codex"`},
		{`"account":"side"`, `"account":"main"`},
		{`"scope":"shared-config"`, `"scope":"global"`},
	} {
		t.Run(mutation[0], func(t *testing.T) {
			for _, tc := range []struct{ mode, body string }{
				{"preview", preview + `,"apply_supported":true`},
				{browserApplyClaude, claudeApplyTarget + `,"status":"applied"`},
			} {
				raw := runner.ReadResult{Stdout: []byte("{" + strings.Replace(tc.body, mutation[0], mutation[1], 1) + "}")}
				got := decodeBrowserRelogin(row, tc.mode, browserSharedScope, raw, nil)
				if got.applyMode() != "" || got.status == "reloginBrowserClaudeApplied" {
					t.Fatalf("%s accepted an unrelated result: %+v", tc.mode, got)
				}
			}
		})
	}
}

func TestCompletedBrowserReloginRejectsQueuedReadings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	const loginRequired = `{"schema_version":1,"status":"enabled","running":true,"pending_browser_accounts":["main","side"]}`
	const updatedRenewal = `{"schema_version":1,"status":"enabled","running":true,"pending_browser_accounts":["alt"]}`
	watchReport := func(login string) []byte {
		return fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","selection_state":"known","global_isolated":[],"accounts":[{"tool":"codex","account":"main","active":true,"state":"unavailable","forecasts":[],"managed_login":%q}]}`, login)
	}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"main","scope":"shared-config","status":"applied"}`)}, nil
	})
	t.Cleanup(a.Close)
	a.Japanese = true
	updates := make(chan func(), 16)
	a.Publish = func(update func()) { updates <- update }
	renewalReads := 0
	var cachedReads atomic.Int32
	reader, _ := NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if req.Args[0] == "ls" {
			cachedReads.Add(1)
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[{"tool":"codex","account":"main","active":true,"credential":"stale"}],"global_isolated":[]}`)}, nil
		}
		if slices.Contains(req.Args, "claude") {
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"status":"active","running":true}`)}, nil
		}
		renewalReads++
		raw := updatedRenewal
		if renewalReads == 1 {
			raw = loginRequired
		}
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	a.ConfigureOverview(reader)
	a.ConfigureAutomaticRenewal(runner.SwitchRun(reader.run))
	old, next := &refreshableFakeWatch{fakeWatch: newFakeWatch()}, newFakeWatch()
	started := make(chan runner.WatchProcess, 2)
	processes := []runner.WatchProcess{old, next}
	collector, _ := NewCollector(a.Switcher.binary, func(string) (runner.WatchProcess, error) {
		process := processes[0]
		processes = processes[1:]
		started <- process
		return process, nil
	}, reader.run)
	prefs := CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}
	if err := prefs.Save(true); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureCollection(collector, prefs); err != nil {
		t.Fatal(err)
	}
	a.StartCollection()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("initial managed login watch did not start")
	}
	old.lines <- watchReport(codexLoginRequired)
	receiveUpdate(t, updates)()
	row := a.Accounts[0]
	a.automaticRenewal.report.pendingBrowserAccounts = []string{"main", "side"}
	a.requestAutomaticRenewal("status")
	oldRenewal := receiveUpdate(t, updates)
	a.readForeground(true)
	old.lines <- watchReport(codexLoginRequired)
	oldWatch := receiveUpdate(t, updates)
	a.readAccountInventory(true)
	oldInventory := receiveUpdate(t, updates)
	a.Manage = func() { t.Fatal("inline relogin opened Management") }
	view := ui.NewTester(a.View, 450, 500)
	keyLabel := a.text("reloginGuide") + testSeparator(a.Japanese) + "codex / main"
	if err := view.Click(keyLabel); err != nil {
		t.Fatal(err)
	}
	a.browserRelogin = &browserRelogin{key: row.key(), status: "reloginBrowserReady", inline: true}
	view.Frame()
	if err := view.Click(a.text("reloginBrowserStart")); err != nil {
		t.Fatal(err)
	}
	a.HideOverview()
	receiveUpdate(t, updates)()
	oldRenewal()
	oldWatch()
	oldInventory()
	if a.reloginApprovalPending(row) || !slices.Contains(a.automaticRenewal.report.pendingBrowserAccounts, "side") ||
		a.Accounts[0].managedLogin.stateAt(a.Now()) != "" || a.Accounts[0].Credential != "" || a.watchRefreshPending {
		t.Fatalf("old login evidence returned after Apply: %+v, %+v", a.Accounts[0], a.automaticRenewal.report)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("managed login watch did not restart")
	}
	a.overviewStarted = true
	a.foregroundAttempt = time.Time{}
	a.ActivateOverview()
	if a.loading {
		t.Fatal("reopening Overview started a second read during the replacement watch")
	}
	next.lines <- watchReport(codexLoginSignedIn)
	drainCollection(t, updates, func() bool {
		return a.Accounts[0].managedLogin.stateAt(a.Now()) == codexLoginSignedIn &&
			slices.Equal(a.automaticRenewal.report.pendingBrowserAccounts, []string{"alt"})
	})
	if count := cachedReads.Load(); count != 1 {
		t.Fatalf("watch replacement cached reads = %d, want only the queued pre-Apply read", count)
	}
	view.Frame()
	if !view.HasText(a.text("reloginBrowserApplied")) {
		t.Fatal("reopening Overview lost the outcome during the watch restart", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	if !view.Focused(keyLabel) {
		t.Fatal("Escape did not return focus to the account key", view.Texts())
	}
	if description := accountDisclosure(t, a.Japanese, view, "codex / main").Description; !strings.Contains(description, "ログイン済み") ||
		strings.Contains(description, "承認待ち") || strings.Contains(description, "再ログインが必要") {
		t.Fatal("overview did not show the new observation", description)
	}
}

func TestClaudeBrowserApplyFromOverviewSummary(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		name   string
		cancel bool
		want   string
		key    ui.Key
	}{
		{"initial enrollment with Enter", false, "reloginBrowserClaudeApplied", ui.KeyEnter},
		{"cancel after review with Space", true, "reloginBrowserStopped", ui.KeySpace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan func(), 1)
			requests := make(chan runner.ReadRequest, 2)
			a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				if slices.Contains(req.Args, "--dry-run") {
					return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `"}`)}, nil
				}
				if tc.cancel {
					<-ctx.Done()
					return runner.ReadResult{}, ctx.Err()
				}
				return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + `,"status":"applied"}`)}, nil
			})
			t.Cleanup(a.Close)
			a.Publish = func(update func()) { updates <- update }
			a.Accounts = []Account{{Tool: "codex", Name: "main"}, {Tool: "claude", Name: "side"}}
			a.chooseFilter("codex")
			a.Manage = func() {}
			a.ReturnOverview = func() {
				a.HideManagement()
				a.RestoreManagementFocus()
			}
			click := func(view *ui.Tester, label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
			}
			expectRequest := func(preview bool) {
				t.Helper()
				args := []string{"relogin", "claude", "side", "--json", "--scope", "shared-config"}
				if preview {
					args = append(args, "--dry-run")
				}
				select {
				case req := <-requests:
					if !slices.Equal(req.Args, args) || req.BrowserRelogin == preview {
						t.Fatalf("unexpected request: %+v", req)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("missing Claude CLI request")
				}
			}
			overview := ui.NewTester(a.View, 360, 600)
			accountLabel := a.text("reloginGuide") + " · claude / side"
			click(overview, a.text("reloginAction"))
			click(overview, accountLabel)
			guide := ui.NewTester(a.ManagementView, 360, 700)
			click(guide, a.text("reloginBrowserReview"))
			expectRequest(true)
			receiveUpdate(t, updates)()
			guide.Frame()
			if guide.HasText(a.text("reloginBrowserVerify")) || !guide.HasText(a.text("reloginBrowserClaudeBeforeApply")) ||
				!guide.Focused(a.text("reloginBrowserContinueChrome")) {
				t.Fatal("the reviewed guide did not keep keyboard focus on the explicit browser decision", guide.Texts())
			}
			click(guide, a.text("managementOverview"))
			overview.Frame()
			if !overview.Focused(accountLabel) || a.filter != "codex" {
				t.Fatal("Back lost account focus or the prior filter")
			}
			click(overview, accountLabel)
			guide.Frame()
			if guide.HasText(a.text("reloginBrowserContinueChrome")) {
				t.Fatal("a reopened guide reused the prior preview")
			}
			for range 8 {
				if guide.Focused(a.text("reloginBrowserReview")) {
					break
				}
				guide.Key(0, ui.KeyTab)
			}
			if !guide.Focused(a.text("reloginBrowserReview")) {
				t.Fatal("could not focus review with the keyboard", guide.Texts())
			}
			guide.KeyDown(tc.key)
			if tc.key == ui.KeySpace {
				guide.KeyRepeat(0, tc.key)
				if len(requests) != 0 || a.mutationRunning() {
					t.Fatal("holding Space opened or applied a login before release")
				}
				guide.KeyUp(tc.key)
			}
			expectRequest(true)
			receiveUpdate(t, updates)()
			guide.Frame()
			if tc.key != ui.KeySpace {
				guide.KeyRepeat(0, tc.key)
				guide.KeyUp(tc.key)
			}
			if len(requests) != 0 || a.mutationRunning() || !guide.Focused(a.text("reloginBrowserContinueChrome")) {
				t.Fatal("a held key crossed the explicit browser decision", guide.Texts())
			}
			guide.Key(0, tc.key)
			expectRequest(false)
			if a.CanQuit() || !guide.HasText(a.text("reloginBrowserUpdating")) {
				t.Fatal("the pending Apply was not kept active", guide.Texts())
			}
			if tc.cancel {
				if !guide.Focused(a.text("reloginBrowserCancel")) {
					t.Fatal("browser approval did not focus Cancel", guide.Texts())
				}
				guide.Key(0, ui.KeyEnter)
			}
			receiveUpdate(t, updates)()
			guide.Frame()
			if !a.CanQuit() || !guide.HasText(a.text(tc.want)) || guide.HasText(a.text("reloginBrowserVerify")) ||
				guide.HasText(a.text("reloginBrowserContinueChrome")) || guide.HasText(a.text("reloginBrowserApplied")) ||
				guide.HasText(a.text("reloginBrowserClaudeApplied")) == tc.cancel {
				t.Fatal("unexpected final Claude Apply state", guide.Texts())
			}
			if tc.cancel {
				if !guide.Focused(a.text("reloginBrowserReviewAgain")) {
					t.Fatal("cancel did not restore focus to the read-only retry", guide.Texts())
				}
				click(guide, a.text("reloginBrowserReviewAgain"))
				expectRequest(true)
				receiveUpdate(t, updates)()
				guide.Frame()
				if !guide.HasText(a.text("reloginBrowserContinueChrome")) || a.mutationRunning() {
					t.Fatal("cancel did not return to an explicit browser decision", guide.Texts())
				}
			}
			click(guide, a.text("managementOverview"))
			overview.Frame()
			if !overview.Focused(accountLabel) || a.filter != "codex" {
				t.Fatal("returning after Apply lost account focus or the prior filter")
			}
		})
	}
}

func TestOverviewAccountKeyBrowserRelogin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tool := range []string{"claude", "codex"} {
		t.Run(tool, func(t *testing.T) {
			const approvalID = "0123456789abcdef0123456789abcdef"
			updates := make(chan func(), 4)
			requests := make(chan runner.ReadRequest, 4)
			target := fmt.Sprintf(`"schema_version":1,"tool":%q,"account":"side","scope":"shared-config"`, tool)
			attempts := 0
			browserRelease := make(chan struct{}, 2)
			a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				if req.OnOperationStage != nil && attempts == 0 {
					req.OnOperationStage(runner.OperationChromeApprovalPending)
				}
				switch {
				case slices.Contains(req.Args, "--dry-run"):
					return runner.ReadResult{Stdout: []byte(`{` + target +
						`,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` +
						fixtureChromeReview + `"}`)}, nil
				case tool == "codex" && !slices.Contains(req.Args, "--browser-login"):
					for step := range 2 {
						select {
						case <-ctx.Done():
							return runner.ReadResult{}, ctx.Err()
						case <-browserRelease:
						}
						if step == 0 && req.OnOperationStage != nil {
							req.OnOperationStage(runner.OperationChromeApprovalFinished)
						}
					}
					return runner.ReadResult{Stdout: []byte(`{` + target + `,"status":"prepared","prepared_id":"` + approvalID + `"}`)}, nil
				}
				attempts++
				if attempts == 1 {
					if tool == "claude" {
						<-ctx.Done()
						return runner.ReadResult{}, ctx.Err()
					}
					return runner.ReadResult{ExitCode: 4, Stdout: []byte(`{"schema_version":1,"error_code":"lock_busy"}`)}, nil
				}
				return runner.ReadResult{Stdout: []byte(`{` + target + `,"status":"applied"}`)}, nil
			})
			t.Cleanup(a.Close)
			a.Manage = func() { t.Error("standard re-login opened Management") }
			a.Publish = func(update func()) { updates <- update }
			a.Accounts = []Account{{Tool: tool, Name: "main"}, {Tool: tool, Name: "side", Credential: "stale"}}
			reader, err := NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"accounts":[{"tool":%q,"account":"main"},{"tool":%q,"account":"side","credential":"ok"}]}`, tool, tool)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.chooseFilter(tool)
			view := ui.NewTester(a.View, 360, 500)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err, view.Texts())
				}
				view.Frame()
			}
			expect := func(browser bool, reviewID string, args ...string) {
				t.Helper()
				select {
				case req := <-requests:
					if !slices.Equal(req.Args, args) || req.BrowserRelogin != browser || req.ReviewedChromeProfile != reviewID {
						t.Fatalf("unexpected request: %+v", req)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("missing request", args)
				}
			}
			publish := func() {
				t.Helper()
				receiveUpdate(t, updates)()
				view.Frame()
			}
			args := []string{"relogin", tool, "side", "--json", "--scope", "shared-config"}
			review := a.text("reloginBrowserReview")
			apply := a.text("reloginBrowserContinueChrome")
			if tool == "codex" {
				apply = a.text("reloginBrowserStart")
			}
			keyLabel := overviewKeyLabel(a, tool, "side")
			if tool == "claude" {
				// The Claude key is the one-step approval; this journey reviews from the panel.
				openOverviewPanel(t, a, view, "claude/side")
			} else {
				click(keyLabel)
			}
			if !view.HasText(a.text("reloginAction")+" · "+tool+" / side") || !view.Focused(review) ||
				view.HasText(apply) || len(requests) != 0 || a.selected != tool+"/main" {
				t.Fatal("account key did not open the exact target with read-only review focused", view.Texts())
			}
			view.KeyDown(ui.KeyEnter)
			expect(false, "", append(args, "--dry-run")...)
			publish()
			view.KeyRepeat(0, ui.KeyEnter)
			view.KeyUp(ui.KeyEnter)
			if !view.Focused(apply) || len(requests) != 0 {
				t.Fatal("review did not stop at the separate approval action", view.Texts())
			}
			view.Key(0, ui.KeyEnter)
			expect(true, fixtureChromeReview, args...)
			if !view.Focused(a.text("reloginBrowserCancel")) || !view.HasText(a.text("reloginBrowserUpdating")) ||
				view.HasText(a.text("reloginBrowserWaiting")) || a.CanQuit() {
				t.Fatal("update advertised Chrome approval before the CLI opened it", view.Texts())
			}
			publish()
			if !view.HasText(a.text("reloginBrowserWaiting")) || !view.Focused(a.text("reloginBrowserCancel")) {
				t.Fatal("confirmed Chrome handoff did not update progress and keep Cancel focused", view.Texts())
			}
			if tool == "claude" {
				view.Key(0, ui.KeyEnter)
				publish()
				retry := a.text("reloginBrowserReviewAgain")
				if !view.HasText(a.text("reloginBrowserStopped")) || !view.Focused(retry) {
					t.Fatal("cancel did not return focus to a fresh review", view.Texts())
				}
				view.Key(0, ui.KeyEnter)
				expect(false, "", append(args, "--dry-run")...)
				publish()
				view.Key(0, ui.KeyEnter)
				expect(true, fixtureChromeReview, args...)
			} else {
				browserRelease <- struct{}{}
				publish()
				if !view.HasText(a.text("reloginBrowserUpdating")) || view.HasText(a.text("reloginBrowserWaiting")) {
					t.Fatal("Chrome guidance remained after approval finished", view.Texts())
				}
				browserRelease <- struct{}{}
				publish()
				preparedArgs := append(args, "--browser-login", "apply:"+approvalID)
				expect(true, "", preparedArgs...)
				publish()
				if !view.HasText(a.text("reloginBrowserSavedBusy")) || !view.Focused(a.text("reloginBrowserApplySaved")) {
					t.Fatal("busy apply did not retain the saved approval and retry focus", view.Texts())
				}
				view.Key(0, ui.KeyEnter)
				expect(true, "", preparedArgs...)
			}
			publish()
			expect(false, "", "ls", "account", "--cached-only", "--json")
			publish()
			status := "reloginBrowserApplied"
			if tool == "claude" {
				status = "reloginBrowserClaudeApplied"
			}
			if !view.HasText(a.text(status)) || !view.HasText(a.text("authOK")) || !a.CanQuit() ||
				view.HasText(a.text("reloginBrowserVerify")) || view.HasText(a.text("reloginBrowserSetup")) {
				t.Fatal("panel did not retain the applied outcome and updated account status", view.Texts())
			}
			view.Key(0, ui.KeyEscape)
			view.Frame()
			if !view.Focused(keyLabel) || a.filter != tool || a.selected != tool+"/main" {
				t.Fatal("Escape did not restore the account key and Overview state")
			}
		})
	}
}

func TestBrowserReloginDecodesBusyPreviewWithoutProfile(t *testing.T) {
	row := Account{Tool: "codex", Name: "side"}
	raw := runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","occupancy":"in_use","chrome_profile":{"alias":"work","directory_status":"directory_missing"}}`)}
	if got := decodeBrowserRelogin(row, "preview", browserSharedScope, raw, nil); got.status != "reloginBrowserMappedFolder" || got.profile != "work" || got.applyMode() != "" {
		t.Fatalf("accepted a busy preview without a verified Chrome profile: %+v", got)
	}
}

func TestBrowserReloginDecodesApplyStatus(t *testing.T) {
	const receipt = "0123456789abcdef0123456789abcdef"
	row := Account{Tool: "codex", Name: "side"}
	for _, tc := range []struct {
		name, fields, status, preservation string
	}{
		{"official refresh", `,"method":"app_server_refresh"`, "reloginBrowserApplied", ""},
		{"prepared with omitted ok", `,"status":"prepared","prepared_id":"` + receipt + `"`, "reloginBrowserPrepared", ""},
		{"prepared missing ID", `,"status":"prepared"`, "reloginBrowserApplyUnknown", ""},
		{"prepared malformed ID", `,"status":"prepared","prepared_id":"invalid"`, "reloginBrowserApplyUnknown", ""},
		{"prepared with false ok", `,"status":"prepared","ok":false`, "reloginBrowserApplyUnknown", ""},
		{"prepared rejects unexpected receipt", `,"status":"prepared","preservation_id":"` + receipt + `"`, "reloginBrowserApplyUnknown", ""},
		{"applied preserves receipt", `,"status":"applied","preservation_id":"` + receipt + `"`, "reloginBrowserApplied", receipt},
		{"unknown fails safely", `,"status":"discarded","preservation_id":"` + receipt + `"`, "reloginBrowserApplyUnknown", ""},
		{"applied rejects malformed receipt", `,"status":"applied","preservation_id":"malformed"`, "reloginBrowserApplyUnknown", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config"` + tc.fields + `}`)}
			if got := decodeBrowserRelogin(row, "apply", browserSharedScope, raw, nil); got.status != tc.status || got.preservation != tc.preservation {
				t.Fatalf("unexpected apply result: %+v", got)
			}
		})
	}
}

func TestBrowserReloginPreparedApplyRequiresConfirmedOutcome(t *testing.T) {
	const target = `"tool":"codex","account":"side","scope":"shared-config"`
	const receipt = "0123456789abcdef0123456789abcdef"
	row := Account{Tool: "codex", Name: "side"}
	for _, tc := range []struct {
		name, fields, status, preservation string
		exit                               int
	}{
		{"legacy refresh without apply acknowledgement", target, "reloginBrowserApplyUnknown", "", 0},
		{"not applied", target + `,"status":"prepared"`, "reloginBrowserApplyUnknown", "", 0},
		{"applied with true ok", target + `,"status":"applied","ok":true`, "reloginBrowserApplied", "", 0},
		{"different account", target + `,"account":"main","status":"applied"`, "reloginBrowserApplyUnknown", "", 0},
		{"review changed after preserving", `"error_code":"unsafe_refused","reason":"browser_profile_changed","preservation_id":"` + receipt + `"`, "reloginBrowserProfileChanged", receipt, 10},
		{"unavailable", `"error_code":"not_found","reason":"prepared_login_unavailable"`, "reloginBrowserSavedMissing", "", 7},
		{"contradictory lock error", `"error_code":"lock_busy"`, "reloginBrowserApplyUnknown", "", 3},
		{"unsupported with possible write", `"error_code":"unsupported","preservation_id":"` + receipt + `"`, "reloginBrowserApplyUnknown", "", 5},
		{"unclassified secret store failure without receipt", `"error_code":"secret_store"`, "reloginBrowserApplyUnknown", "", 9},
		{"process interrupted without receipt", "", "reloginBrowserApplyUnknown", "", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := runner.ReadResult{ExitCode: tc.exit}
			if tc.fields != "" {
				raw.Stdout = []byte(`{"schema_version":1,` + tc.fields + `}`)
			}
			got := decodeBrowserRelogin(row, browserApplyPrepared, browserSharedScope, raw, nil)
			if got.status != tc.status || got.preservation != tc.preservation || got.applyMode() != "" {
				t.Fatalf("unexpected prepared apply result: %+v", got)
			}
		})
	}
}

// The CLI names the running release only where it kept the approval, so a
// malformed or misplaced value is not shown.
func TestBrowserReloginReadsTheUnverifiedCodexVersion(t *testing.T) {
	row := Account{Tool: "codex", Name: "side"}
	const busy = `"error_code":"lock_busy"`
	const saved = `"tool":"codex","account":"side","scope":"shared-config","status":"prepared","prepared_id":"0123456789abcdef0123456789abcdef"`
	for _, tc := range []struct {
		name, mode, fields string
		exit               int
		status, version    string
	}{
		{"named version", browserApplyPrepared, busy + `,"unverified_codex_version":"0.171.0"`, 4, "reloginBrowserSavedVersion", "0.171.0"},
		{"malformed version", browserApplyPrepared, busy + `,"unverified_codex_version":"private diagnostic"`, 4, "reloginBrowserSavedBusy", ""},
		{"no version", browserApplyPrepared, busy, 4, "reloginBrowserSavedBusy", ""},
		{"approval saved by the update", "apply", saved + `,"unverified_codex_version":"0.171.0"`, 0, "reloginBrowserPrepared", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := runner.ReadResult{ExitCode: tc.exit, Stdout: []byte(`{"schema_version":1,` + tc.fields + `}`)}
			got := decodeBrowserRelogin(row, tc.mode, browserSharedScope, raw, nil)
			if got.status != tc.status || got.codexVersion != tc.version {
				t.Fatalf("status = %q, version = %q", got.status, got.codexVersion)
			}
		})
	}
}

func TestBrowserReloginDoesNotContinueAfterCancellationOrTargetChange(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		name   string
		change func(*App)
	}{
		{"cancel after approval", func(a *App) { a.browserRelogin.cancel() }},
		{"another guide", func(a *App) { a.managementOrigin = reloginGuidePrefix + "codex/main" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			published := make(chan func(), 1)
			a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if slices.Contains(req.Args, "--browser-login") {
					t.Error("prepared apply ran after cancellation or leaving the reviewed target")
				}
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared","prepared_id":"0123456789abcdef0123456789abcdef"}`)}, nil
			})
			a.Publish = func(f func()) { published <- f }
			row := Account{Tool: "codex", Name: "side"}
			a.managementReloginGuide = true
			a.managementOrigin = reloginGuidePrefix + row.key()
			a.browserRelogin = &browserRelogin{key: row.key(), status: "reloginBrowserReady"}
			a.startBrowserRelogin(row, "apply")
			select {
			case complete := <-published:
				tc.change(a)
				complete()
			case <-time.After(2 * time.Second):
				t.Fatal("missing browser result")
			}
			if !a.CanQuit() || a.browserRelogin.key != row.key() || a.browserRelogin.applyMode() != browserApplyPrepared {
				t.Fatal("expected a saved approval for the original account with no running operation")
			}
		})
	}
}

func TestBrowserReloginReopenedGuideRequiresExplicitApply(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	published := make(chan func(), 2)
	started, approved := make(chan struct{}), make(chan struct{})
	a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if slices.Contains(req.Args, "--browser-login") {
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"applied"}`)}, nil
		}
		close(started)
		select {
		case <-approved:
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared","prepared_id":"0123456789abcdef0123456789abcdef"}`)}, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	})
	defer a.Close()
	a.Publish = func(f func()) { published <- f }
	a.managementSection = managementAccount
	a.SessionTool = "codex"
	a.managementAccountDetail = true
	view := ui.NewTester(a.ManagementView, 450, 700)
	open := func() {
		t.Helper()
		if err := view.Click(a.text("reloginBrowserOpenGuide")); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	open()
	row := Account{Tool: "codex", Name: "side"}
	a.browserRelogin = &browserRelogin{key: row.key(), status: "reloginBrowserReady"}
	a.startBrowserRelogin(row, "apply")
	waitSignal(t, started, "initial browser request")
	a.HideManagement()
	view.Frame()
	open()
	close(approved)
	finish := func() {
		t.Helper()
		select {
		case complete := <-published:
			complete()
			view.Frame()
		case <-time.After(2 * time.Second):
			t.Fatal("missing browser result")
		}
	}
	finish()
	if !a.CanQuit() || !view.HasText(a.text("reloginBrowserPrepared")) {
		t.Fatal("reopening the guide automatically applied the approval", view.Texts())
	}
	if err := view.Click(a.text("reloginBrowserApplySaved")); err != nil {
		t.Fatal(err, view.Texts())
	}
	finish()
	if !view.HasText(a.text("reloginBrowserApplied")) {
		t.Fatal("reopened guide could not apply the saved approval", view.Texts())
	}
}

func TestBrowserReloginShowsRecoveryForUnconfirmedMutation(t *testing.T) {
	const applied = `"tool":"codex","account":"side","scope":"shared-config","status":"applied"`
	const receipt = "0123456789abcdef0123456789abcdef"
	row := Account{Tool: "codex", Name: "side"}
	for _, mode := range []string{"apply", browserApplyPrepared} {
		for _, tc := range []struct {
			name, fields, want string
			exit               int
		}{
			{"applied with false ok", applied + `,"ok":false`, "", 0},
			{"applied with null ok", applied + `,"ok":null`, "", 0},
			{"applied with string ok", applied + `,"ok":"true"`, "", 0},
			{"server did not acknowledge", `"error_code":"auth_missing","reason":"managed_reauth_unconfirmed","preservation_id":"` + receipt + `"`, receipt, 3},
			{"refresh did not verify", `"error_code":"auth_missing","reason":"managed_refresh_unconfirmed"`, "", 3},
			{"store write failed", `"error_code":"secret_store","preservation_id":"` + receipt + `"`, receipt, 9},
			{"store failure without a receipt", `"error_code":"secret_store"`, "", 9},
			{"cancellation without pre-write evidence", `"error_code":"cancelled"`, "", 130},
			{"retryable cancellation with true ok", `"error_code":"cancelled","reason":"prepared_login_retryable","ok":true`, "", 130},
			{"retryable cancellation with numeric ok", `"error_code":"cancelled","reason":"prepared_login_retryable","ok":0`, "", 130},
			{"retryable reason with a mismatched exit", `"error_code":"cancelled","reason":"prepared_login_retryable"`, "", 9},
			{"malformed receipt", `"error_code":"secret_store","preservation_id":"private diagnostic"`, "", 9},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				raw := runner.ReadResult{ExitCode: tc.exit, Stdout: []byte(`{"schema_version":1,` + tc.fields + `}`)}
				got := decodeBrowserRelogin(row, mode, browserSharedScope, raw, nil)
				if got.status != "reloginBrowserApplyUnknown" || got.preservation != tc.want || got.applyMode() != "" {
					t.Fatalf("unexpected unconfirmed apply result: %+v", got)
				}
			})
		}
	}
}

func TestBrowserReloginDoesNotAcceptDifferentTarget(t *testing.T) {
	row := Account{Tool: "codex", Name: "side"}
	for _, target := range []struct{ account, scope string }{{"main", "shared-config"}, {"side", "global"}} {
		raw := runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":"codex","account":%q,"scope":%q,"status":"prepared"}`, target.account, target.scope)}
		if got := decodeBrowserRelogin(row, "apply", browserSharedScope, raw, nil); got.status != "reloginBrowserApplyUnknown" {
			t.Fatalf("accepted a different target %+v: %+v", target, got)
		}
	}
}

func TestBrowserReloginDistinguishesUnknownOwnership(t *testing.T) {
	row := Account{Tool: "claude", Name: "side"}
	raw := runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"reason":"ownership_unverified","message":"private diagnostic"}`)}
	got := decodeBrowserRelogin(row, "verify", browserSharedScope, raw, nil)
	if got.status != "reloginBrowserOwnerUnknown" || got.key != row.key() || got.profile != "" || got.preservation != "" {
		t.Fatalf("unexpected unverified ownership result: %+v", got)
	}
}

// Contract: each sign-in route accepts only its own progress bytes, before
// any UI publication. Managed routes keep their Chrome stages; the reviewed
// global Claude update takes only the ordinary login phases.
func TestBrowserReloginStageRoutes(t *testing.T) {
	chrome := []runner.OperationStage{runner.OperationChromeApprovalPending, runner.OperationChromeApprovalFinished}
	ordinary := []runner.OperationStage{runner.OperationClaudeLoginRunning, runner.OperationClaudeLoginReturned}
	for _, route := range []struct {
		mode, scope string
		want        []runner.OperationStage
	}{
		{"apply", browserSharedScope, chrome},
		{"verify", browserSharedScope, chrome},
		{browserApplyClaude, browserSharedScope, chrome},
		{browserApplyClaude, browserGlobalScope, ordinary},
		{"preview", browserGlobalScope, nil},
		{"preview", browserSharedScope, nil},
		{browserApplyPrepared, browserSharedScope, nil},
		{browserSetup, browserSharedScope, nil},
	} {
		for stage := runner.OperationStage(0); stage <= 8; stage++ {
			if got := browserReloginAcceptsStage(route.mode, route.scope, stage); got != slices.Contains(route.want, stage) {
				t.Errorf("%s/%s accepts stage %d = %v", route.mode, route.scope, stage, got)
			}
		}
	}
}

// Contract: the sign-in dispatch applies the route filter before publishing.
// The bubble lets the test wait until every publication was queued.
func TestBrowserReloginDispatchFiltersStages(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	synctest.Test(t, func(t *testing.T) {
		updates := make(chan func(), 4)
		a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
			for _, stage := range []runner.OperationStage{runner.OperationClaudeLoginRunning, runner.OperationChromeApprovalPending, runner.OperationClaudeLoginReturned} {
				req.OnOperationStage(stage)
			}
			<-ctx.Done()
			return runner.ReadResult{}, ctx.Err()
		})
		t.Cleanup(a.Close)
		a.Publish = func(update func()) { updates <- update }
		a.managementSection = managementAccount
		a.SessionTool = "claude"
		a.ManagementAccount = "claude/side"
		a.managementReloginGuide = true
		a.managementOrigin = reloginGuidePrefix + "claude/side"
		a.startBrowserRelogin(Account{Tool: "claude", Name: "side"}, "verify")
		synctest.Wait()
		if len(updates) != 1 {
			t.Fatalf("published %d stages, want only the managed Chrome stage", len(updates))
		}
		(<-updates)()
		if state := a.browserRelogin; state == nil || state.stage != runner.OperationChromeApprovalPending {
			t.Fatalf("managed stage = %+v", state)
		}
	})
}

// MyGo publishes synchronously on its main thread. A quit on that thread
// must still be able to join the CLI even when its approval update is queued.
func TestBrowserReloginQuitDoesNotWaitForChromeProgressPublisher(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		req.OnOperationStage(runner.OperationChromeApprovalPending)
		<-ctx.Done()
		return runner.ReadResult{}, ctx.Err()
	})
	a.Publish = func(func()) {
		entered <- struct{}{}
		<-release
	}
	a.managementSection = managementAccount
	a.SessionTool = "claude"
	a.ManagementAccount = "claude/side"
	a.managementReloginGuide = true
	a.managementOrigin = reloginGuidePrefix + "claude/side"
	a.startBrowserRelogin(Account{Tool: "claude", Name: "side"}, "verify")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("Chrome progress did not reach the publisher")
	}
	done := make(chan struct{})
	go func() {
		a.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("closing waited for Chrome progress publication")
	}
}

func TestBrowserReloginCancelSurvivesLeavingGuide(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	published := make(chan func(), 1)
	a := switchApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		<-ctx.Done()
		return runner.ReadResult{}, ctx.Err()
	})
	a.Publish = func(f func()) { published <- f }
	a.managementSection = managementAccount
	a.SessionTool = "claude"
	a.ManagementAccount = "claude/side"
	a.managementReloginGuide = true
	a.managementOrigin = reloginGuidePrefix + "claude/side"
	a.startBrowserRelogin(Account{Tool: "claude", Name: "side"}, "verify")
	if a.CanQuit() {
		t.Fatal("application can quit before re-login finishes")
	}
	a.HideManagement()
	a.ShowManagementOperation()
	view := ui.NewTester(a.ManagementView, 450, 700)
	if err := view.Click(a.text("reloginBrowserCancel")); err != nil {
		t.Fatal(err, view.Texts())
	}
	select {
	case complete := <-published:
		complete()
		view.Frame()
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not reach the CLI")
	}
	if !a.CanQuit() || !view.HasText(a.text("reloginBrowserStopped")) {
		t.Fatal("result was lost after leaving the guide", view.Texts())
	}
}

func TestBrowserSetupRejectsUnconfirmedLaunch(t *testing.T) {
	row := Account{Tool: "codex", Name: "side"}
	for _, tc := range []struct {
		name string
		raw  runner.ReadResult
	}{
		{
			name: "wrong account",
			raw:  runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"main","status":"browser_setup_opened"}`)},
		},
		{
			name: "verified login instead of setup",
			raw:  runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","status":"verified"}`)},
		},
		{
			name: "command failed",
			raw:  runner.ReadResult{ExitCode: 5, Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","status":"browser_setup_opened"}`)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodeBrowserRelogin(row, browserSetup, browserSharedScope, tc.raw, nil); got.status != "reloginBrowserSetupFailed" {
				t.Fatalf("setup status = %q", got.status)
			}
		})
	}
}

const globalClaudeTarget = `"schema_version":1,"tool":"claude","account":"main","scope":"global"`

// globalClaudePreview is a reviewed global preview. capability is the raw
// apply_supported member, or empty to omit it as a dormant CLI does.
func globalClaudePreview(capability string) string {
	support := ""
	if capability != "" {
		support = `,"apply_supported":` + capability
	}
	return `{` + globalClaudeTarget + `,"occupancy":"unknown"` + support +
		`,"chrome_profile":{"alias":"work","directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `"}`
}

func globalClaudeApplied(fields string) string {
	return `{` + globalClaudeTarget + `,"status":"applied"` + fields + "}"
}

// globalClaudeApp records the selected global shared Claude account without an
// ordinary reminder: the CLI preview, not the reminder, opens the update.
func globalClaudeApp(t *testing.T, run func(context.Context, runner.ReadRequest) (runner.ReadResult, error)) *App {
	t.Helper()
	a := switchApp(t, run)
	t.Cleanup(a.Close)
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", QuotaGeneration: quotaRecordTime{Time: testNow.Add(-time.Hour)}, ReloginCommand: claudeCommand("main")},
		{Tool: "claude", Name: "side", GlobalMode: "shared", ReloginCommand: claudeCommand("side")},
	}
	return a
}

// globalClaudeJourney drives the Overview panel through a fake CLI. Each
// non-preview request waits for a reply on applies.
type globalClaudeJourney struct {
	t        *testing.T
	a        *App
	view     *ui.Tester
	updates  chan func()
	requests chan runner.ReadRequest
	applies  chan runner.ReadResult
	previews chan string
	// cancelled is the CLI's report after Cancel interrupts a non-preview
	// request; without it the fake returns the context error.
	cancelled *runner.ReadResult
}

func newGlobalClaudeJourney(t *testing.T) *globalClaudeJourney {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	j := &globalClaudeJourney{
		t: t, updates: make(chan func(), 8), requests: make(chan runner.ReadRequest, 8),
		applies: make(chan runner.ReadResult, 1), previews: make(chan string, 4),
	}
	j.a = globalClaudeApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		j.requests <- req
		if slices.Contains(req.Args, "--dry-run") {
			select {
			case <-ctx.Done():
				return runner.ReadResult{}, ctx.Err()
			case preview := <-j.previews:
				return runner.ReadResult{Stdout: []byte(preview)}, nil
			}
		}
		select {
		case <-ctx.Done():
			if j.cancelled != nil {
				return *j.cancelled, nil
			}
			return runner.ReadResult{}, ctx.Err()
		case result := <-j.applies:
			return result, nil
		}
	})
	j.a.Manage = func() { t.Error("ordinary re-login opened Management") }
	j.a.Publish = func(update func()) { j.updates <- update }
	reader, err := NewReader(j.a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		j.requests <- req
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[]}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	j.a.ConfigureOverview(reader)
	j.view = ui.NewTester(j.a.View, 360, 600)
	return j
}

func (j *globalClaudeJourney) expect(browser bool, reviewID string, args ...string) runner.ReadRequest {
	j.t.Helper()
	select {
	case req := <-j.requests:
		if !slices.Equal(req.Args, args) || req.BrowserRelogin != browser || req.ReviewedChromeProfile != reviewID {
			j.t.Fatalf("unexpected request: %+v", req)
		}
		return req
	case <-time.After(3 * time.Second):
		j.t.Fatal("missing request", args)
	}
	return runner.ReadRequest{}
}

func (j *globalClaudeJourney) publish() {
	j.t.Helper()
	receiveUpdate(j.t, j.updates)()
	j.view.Frame()
}

var globalClaudeArgs = []string{"relogin", "claude", "main", "--json", "--scope", "global"}

func (j *globalClaudeJourney) open() {
	j.t.Helper()
	openOverviewPanel(j.t, j.a, j.view, "claude/main")
}

// review opens the panel and completes a global preview with preview.
func (j *globalClaudeJourney) review(preview string) {
	j.t.Helper()
	j.open()
	if !j.view.Focused(j.a.text("reloginBrowserReview")) || len(j.requests) != 0 {
		j.t.Fatal("opening the panel started work or skipped the explicit review", j.view.Texts())
	}
	j.previews <- preview
	j.view.Key(0, ui.KeyEnter)
	j.expect(false, "", append(globalClaudeArgs, "--dry-run")...)
	j.publish()
}

// apply starts the reviewed global Apply from the focused Chrome action and
// returns its request.
func (j *globalClaudeJourney) apply() runner.ReadRequest {
	j.t.Helper()
	if !j.view.Focused(j.a.text("reloginBrowserContinueChrome")) {
		j.t.Fatal("the review did not stop at the explicit Chrome decision", j.view.Texts())
	}
	j.view.Key(0, ui.KeyEnter)
	req := j.expect(true, fixtureChromeReview, globalClaudeArgs...)
	if !j.view.Focused(j.a.text("reloginBrowserCancel")) || !j.view.HasText(j.a.text("reloginGlobalClaudeUpdating")) ||
		j.view.HasText(j.a.text("reloginBrowserWaiting")) || j.a.CanQuit() {
		j.t.Fatal("the global update did not keep its progress and Cancel without a Chrome wait", j.view.Texts())
	}
	return req
}

// stage delivers one CLI progress byte and its UI publication.
func (j *globalClaudeJourney) stage(req runner.ReadRequest, stage runner.OperationStage) {
	j.t.Helper()
	req.OnOperationStage(stage)
	j.publish()
}

// Contract: the global Claude update shows the CLI's ordinary login phases in
// order, ignores a regressing phase and stale delivery after Cancel or its
// result, and claims no Chrome window or approval. The route filter has its
// own test.
func TestOrdinaryClaudeReloginPhasesInOverview(t *testing.T) {
	running, checking := "reloginGlobalClaudeSigningIn", "reloginGlobalClaudeCheckingLogin"
	shows := func(j *globalClaudeJourney, want string) {
		t.Helper()
		for _, key := range []string{"reloginGlobalClaudeUpdating", running, checking, "reloginBrowserWaiting", "reloginBrowserStopping"} {
			if j.view.HasText(j.a.text(key)) != (key == want) {
				t.Fatalf("want only %s: %v", want, j.view.Texts())
			}
		}
		if want != "" && (!j.view.Focused(j.a.text("reloginBrowserCancel")) || j.a.CanQuit()) {
			t.Fatal("a phase moved focus from Cancel or released the operation", j.view.Texts())
		}
	}
	t.Run("phases until the result", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.review(globalClaudePreview("true"))
		req := j.apply()
		shows(j, "reloginGlobalClaudeUpdating")
		j.stage(req, runner.OperationClaudeLoginRunning)
		shows(j, running)
		writeTestPNG(t, os.Getenv("KAE_RELOGIN_RENDER_DIR"), "kagikae-ordinary-relogin-signing-in", j.view.Image())
		j.stage(req, runner.OperationClaudeLoginReturned)
		shows(j, checking)
		j.stage(req, runner.OperationClaudeLoginRunning)
		shows(j, checking)
		j.applies <- runner.ReadResult{Stdout: []byte(globalClaudeApplied(""))}
		j.publish()
		j.expect(false, "", "ls", "account", "--cached-only", "--json")
		shows(j, "")
		result := j.a.browserRelogin
		if !j.view.HasText(j.a.text("reloginGlobalClaudeApplied")) || result == nil || result.cancel != nil || !j.a.CanQuit() {
			t.Fatal("the result did not replace the phase", j.view.Texts())
		}
		// The delayed phase and the refreshed inventory publish in either order.
		req.OnOperationStage(runner.OperationClaudeLoginReturned)
		j.publish()
		j.publish()
		if j.a.browserRelogin != result || result.stage != 0 || !j.a.CanQuit() {
			t.Fatalf("a delayed phase changed the final result: %+v", j.a.browserRelogin)
		}
	})
	t.Run("cancel ends the phase", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.review(globalClaudePreview("true"))
		req := j.apply()
		j.stage(req, runner.OperationClaudeLoginRunning)
		j.view.Key(0, ui.KeyEnter)
		j.view.Frame()
		shows(j, "reloginBrowserStopping")
		req.OnOperationStage(runner.OperationClaudeLoginReturned)
		j.publish()
		j.publish()
		shows(j, "")
		if !j.view.HasText(j.a.text("reloginBrowserStopped")) || !j.a.CanQuit() {
			t.Fatal("a cancelled update lost its interrupted outcome", j.view.Texts())
		}
	})
}

func TestOrdinaryClaudeBrowserReloginInOverview(t *testing.T) {
	j := newGlobalClaudeJourney(t)
	a, view := j.a, j.view
	expires := testNow.Add(30 * 24 * time.Hour)
	j.review(globalClaudePreview("true"))
	if !view.HasText(a.text("reloginGlobalClaudeBeforeApply")) || view.HasText(a.text("reloginBrowserClaudeBeforeApply")) {
		t.Fatal("the global review did not explain the global update", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	j.open()
	if view.HasText(a.text("reloginBrowserContinueChrome")) {
		t.Fatal("a reopened panel reused the previous global review", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	j.review(globalClaudePreview("true"))
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_RENDER_DIR"), "kagikae-ordinary-relogin-review", view.Image())
	j.apply()
	j.applies <- runner.ReadResult{Stdout: []byte(globalClaudeApplied(`,"login_deadline":"extended","login_expires_at":"` + expires.Format(time.RFC3339) + `"`))}
	j.publish()
	j.expect(false, "", "ls", "account", "--cached-only", "--json")
	detail := a.text("reloginGlobalDeadline:extended") + " " + a.ordinaryClaudeDeadlineLabel(expires)
	if !view.HasText(a.text("reloginGlobalClaudeRenewed")) || view.HasText(a.text("reloginGlobalClaudeApplied")) || view.HasText(detail) ||
		a.globalClaudeDeadlineDetail(a.browserReloginFor("claude/main", browserGlobalScope)) != detail || !a.CanQuit() {
		t.Fatal("the panel did not report the short renewed result with the date in its detail", view.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_RENDER_DIR"), "kagikae-ordinary-relogin-renewed", view.Image())
}

func TestOrdinaryClaudeBrowserReloginKeepsTerminalFallback(t *testing.T) {
	copyLabel := func(a *App) string { return a.text("reloginClaudeTerminalCopy") }
	t.Run("dormant preview", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.open()
		if j.view.HasText(copyLabel(j.a)) {
			t.Fatal("the command appeared before the CLI reviewed the global login", j.view.Texts())
		}
		j.view.Key(0, ui.KeyEscape)
		j.review(globalClaudePreview(""))
		if j.view.HasText(j.a.text("reloginBrowserContinueChrome")) || !j.view.HasText(j.a.text("reloginGlobalClaudeTerminalOnly")) ||
			!j.view.HasText(copyLabel(j.a)) || !j.view.Focused(j.a.text("reloginBrowserReviewAgain")) {
			t.Fatal("a preview without apply support did not route to the terminal", j.view.Texts())
		}
	})
	t.Run("refused apply", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.review(globalClaudePreview("true"))
		j.apply()
		j.applies <- runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"error_code":"unsafe_refused","reason":"ordinary_login_awaiting_safe_application"}`)}
		j.publish()
		if !j.view.HasText(j.a.text("reloginGlobalClaudeTerminalOnly")) || !j.view.HasText(copyLabel(j.a)) ||
			j.view.HasText(j.a.text("reloginBrowserContinueChrome")) || !j.a.CanQuit() {
			t.Fatal("a refused global Apply hid the terminal route", j.view.Texts())
		}
		if err := j.view.Click(copyLabel(j.a)); err != nil || j.view.Clipboard() != "kae relogin claude main" {
			t.Fatal("the terminal command was not available", err, j.view.Clipboard())
		}
	})
	// The user settings name a managed login the row does not report (an older
	// kae dropped kae's record): the CLI refuses the global update and names the
	// re-login, which the panel copies from the error.
	t.Run("refused under a managed login", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.a.Accounts[0].ReloginCommand = nil
		j.review(globalClaudePreview("true"))
		j.apply()
		j.applies <- runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"error_code":"unsafe_refused","reason":"ordinary_uses_managed_login","relogin_command":["kae","relogin","claude","main"]}`)}
		j.publish()
		if !j.view.HasText(j.a.text("reloginGlobalClaudeOrdinaryUsesManaged")) || j.view.HasText(j.a.text("reloginBrowserFailed")) ||
			!j.view.HasText(copyLabel(j.a)) || !j.a.CanQuit() {
			t.Fatal("the refusal did not say that ordinary terminals use the managed login", j.view.Texts())
		}
		if err := j.view.Click(copyLabel(j.a)); err != nil || j.view.Clipboard() != "kae relogin claude main" {
			t.Fatal("the error's re-login command was not copied", err, j.view.Clipboard())
		}
	})
	t.Run("cancelled apply", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.review(globalClaudePreview("true"))
		j.apply()
		j.view.Key(0, ui.KeyEnter)
		j.publish()
		if !j.view.HasText(j.a.text("reloginBrowserStopped")) || j.view.HasText(j.a.text("reloginGlobalClaudeTerminalOnly")) || !j.a.CanQuit() {
			t.Fatal("a cancelled global Apply did not keep its interrupted outcome", j.view.Texts())
		}
	})
}

// A shared-config handoff stays independent of the ordinary update.
func TestOrdinaryClaudeBrowserReloginKeepsSharedHandoff(t *testing.T) {
	t.Run("after review", func(t *testing.T) {
		j := newGlobalClaudeJourney(t)
		j.review(globalClaudePreview("true"))
		j.a.claudeRenewal.report.pendingBrowserAccounts = []string{"main"}
		j.view.Frame()
		main := j.a.Accounts[0]
		if j.a.browserReloginScope(main, true) != browserSharedScope || j.a.browserReloginApplyMode(main, true) != "" ||
			j.view.HasText(j.a.text("reloginBrowserContinueChrome")) {
			t.Fatal("a global review kept authority over a new managed handoff", j.view.Texts())
		}
	})
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("during apply/cancelled=%v", cancelled), func(t *testing.T) {
			duringApply(t, cancelled)
		})
	}
}

// duringApply delivers a managed handoff while a global update runs. The
// handoff keeps its data and next action; the panel still reports the update.
func duringApply(t *testing.T, cancelled bool) {
	{
		j := newGlobalClaudeJourney(t)
		expires := testNow.Add(30 * 24 * time.Hour)
		j.review(globalClaudePreview("true"))
		j.apply()
		a := j.a
		observation := &claudeLoginObservation{}
		a.Accounts[0].SharedLoginObservation = observation
		a.claudeRenewal.report.pendingBrowserAccounts = []string{"main"}
		a.claudeRenewal.report.ordinaryStore = ordinaryClaudeStoreEstimate{account: "main", generation: a.Accounts[0].QuotaGeneration, deadline: testNow.Add(time.Hour)}
		a.claudeRenewal.ordinaryDeadlineReadAt = testNow
		if a.browserReloginScope(a.Accounts[0], true) != browserGlobalScope || !j.view.Focused(a.text("reloginBrowserCancel")) {
			t.Fatal("a running global update lost its Cancel control to the handoff", j.view.Texts())
		}
		outcome := a.text("reloginGlobalClaudeRenewed")
		if cancelled {
			j.view.Key(0, ui.KeyEnter)
			outcome = a.text("reloginBrowserStopped")
		} else {
			j.applies <- runner.ReadResult{Stdout: []byte(globalClaudeApplied(`,"login_deadline":"extended","login_expires_at":"` + expires.Format(time.RFC3339) + `"`))}
		}
		j.publish()
		if !j.view.HasText(outcome) || !j.view.Focused(a.text("reloginBrowserReview")) ||
			j.view.HasText(a.text("reloginBrowserContinueChrome")) {
			t.Fatal("the panel hid the global outcome or the managed handoff's next action", j.view.Texts())
		}
		if cancelled {
			if !slices.Equal(a.claudeRenewal.report.pendingBrowserAccounts, []string{"main"}) || a.Accounts[0].SharedLoginObservation != observation {
				t.Fatal("a cancelled global update changed the shared-config handoff")
			}
			return
		}
		renewal := &a.claudeRenewal
		if !slices.Equal(renewal.report.pendingBrowserAccounts, []string{"main"}) || a.Accounts[0].SharedLoginObservation != observation {
			t.Fatal("a global update retired the shared-config handoff or its observation")
		}
		if renewal.report.ordinaryStore != (ordinaryClaudeStoreEstimate{}) || !renewal.ordinaryDeadlineReadAt.IsZero() {
			t.Fatal("a global update kept the previous ordinary deadline", renewal.report.ordinaryStore)
		}
		if a.browserReloginScope(a.Accounts[0], true) != browserSharedScope {
			t.Fatal("the retained handoff did not resume after the global update")
		}
	}
}

// A global review binds to the reviewed registration and Claude selection.
func TestOrdinaryClaudeBrowserReloginBindsRegistration(t *testing.T) {
	recaptured := func(a *App) []Account {
		rows := slices.Clone(a.Accounts)
		rows[0].QuotaGeneration = quotaRecordTime{Time: testNow}
		return rows
	}
	awayAndBack := func(a *App) {
		back := slices.Clone(a.Accounts)
		away := slices.Clone(a.Accounts)
		away[0].Active, away[1].Active = false, true
		a.replaceOverviewRows(away)
		a.replaceOverviewRows(back)
	}
	for _, tc := range []struct {
		name   string
		change func(*App)
		keep   bool
	}{
		{"unchanged refresh", func(a *App) { a.replaceOverviewRows(slices.Clone(a.Accounts)) }, true},
		{"same-key recapture", func(a *App) { a.replaceOverviewRows(recaptured(a)) }, false},
		{"unrefreshed recapture", func(a *App) { a.Accounts = recaptured(a) }, false},
		{"selection away and back", awayAndBack, false},
	} {
		for _, published := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/published=%v", tc.name, published), func(t *testing.T) {
				j := newGlobalClaudeJourney(t)
				if published {
					j.review(globalClaudePreview("true"))
					tc.change(j.a)
				} else {
					j.open()
					j.view.Key(0, ui.KeyEnter)
					j.expect(false, "", append(globalClaudeArgs, "--dry-run")...)
					tc.change(j.a)
					j.previews <- globalClaudePreview("true")
					j.publish()
				}
				j.view.Frame()
				main := claudeRegistration(j.a.Accounts, "main")
				kept := j.a.browserReloginApplyMode(main, true) == browserApplyClaude
				if kept != tc.keep || j.view.HasText(j.a.text("reloginBrowserContinueChrome")) != tc.keep {
					t.Fatal("unexpected review binding", kept, j.view.Texts())
				}
			})
		}
	}
}

func TestOrdinaryClaudeBrowserReloginRequiresCurrentGlobalScope(t *testing.T) {
	claude, codex := Account{Tool: "claude", Name: "main"}, Account{Tool: "codex", Name: "main"}
	expires := testNow.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	dated := func(deadline string) string {
		return `,"login_deadline":"` + deadline + `","login_expires_at":"` + expires + `"`
	}
	preview := globalClaudePreview("true")
	shared := func(s string) string { return strings.Replace(s, `"global"`, `"shared-config"`, 1) }
	refusal := `{"schema_version":1,"error_code":"unsafe_refused","reason":"ordinary_login_awaiting_safe_application"}`
	managed := `{"schema_version":1,"error_code":"unsafe_refused","reason":"ordinary_uses_managed_login","relogin_command":["kae","relogin","claude","main"]}`
	codexApplied := `{"schema_version":1,"tool":"codex","account":"main","scope":"shared-config","status":"applied","ok":true}`
	for _, tc := range []struct {
		name          string
		row           Account
		mode, scope   string
		body          string
		exit          int
		status, dline string
		dated         bool
	}{
		{"global preview", claude, "preview", browserGlobalScope, preview, 0, "reloginBrowserClaudeReady", "", false},
		{"extended deadline", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(dated("extended")), 0, "reloginGlobalClaudeRenewed", "extended", true},
		{"extended without date", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(`,"login_deadline":"extended"`), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"extended with malformed date", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(`,"login_deadline":"extended","login_expires_at":"tomorrow"`), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"not extended", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(dated("not_extended")), 0, "reloginBrowserClaudeApplied", "not_extended", true},
		{"not extended without date", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(`,"login_deadline":"not_extended"`), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"unverified store ignores a date", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(dated("unverified")), 0, "reloginBrowserClaudeApplied", "unverified", false},
		{"unknown deadline ignores a date", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(dated("unknown")), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"missing deadline", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(""), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"unrecognized deadline", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(dated("renewed")), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"extended without applied", claude, browserApplyClaude, browserGlobalScope, strings.Replace(globalClaudeApplied(dated("extended")), "applied", "prepared", 1), 0, "", "", false},
		{"refused global apply", claude, browserApplyClaude, browserGlobalScope, refusal, 10, "reloginGlobalClaudeTerminalOnly", "", false},
		{"refusal is global only", claude, browserApplyClaude, browserSharedScope, refusal, 10, "", "", false},
		{"global preview refused under a managed login", claude, "preview", browserGlobalScope, managed, 10, "reloginGlobalClaudeOrdinaryUsesManaged", "", false},
		{"global apply refused under a managed login", claude, browserApplyClaude, browserGlobalScope, managed, 10, "reloginGlobalClaudeOrdinaryUsesManaged", "", false},
		{"managed-login refusal is global only", claude, "preview", browserSharedScope, managed, 10, "", "", false},
		{"shared-config preview for a global review", claude, "preview", browserGlobalScope, shared(preview), 0, "", "", false},
		{"shared-config receipt for a global apply", claude, browserApplyClaude, browserGlobalScope, shared(globalClaudeApplied(dated("extended"))), 0, "", "", false},
		{"global receipt for a shared-config apply", claude, browserApplyClaude, browserSharedScope, globalClaudeApplied(""), 0, "", "", false},
		{"shared-config apply into the signed-out store", claude, browserApplyClaude, browserSharedScope, shared(globalClaudeApplied(`,"login_replaced_in_place":true`)), 0, "reloginBrowserClaudeRenewed", "", false},
		{"global apply has no store to replace", claude, browserApplyClaude, browserGlobalScope, globalClaudeApplied(`,"login_replaced_in_place":true`), 0, "reloginBrowserClaudeApplied", "unknown", false},
		{"shared-config apply ignores a deadline", claude, browserApplyClaude, browserSharedScope, shared(globalClaudeApplied(dated("extended"))), 0, "reloginBrowserClaudeApplied", "", false},
		{"Codex update requested as global", codex, "apply", browserGlobalScope, codexApplied, 0, "", "", false},
		{"Codex update as shared-config", codex, "apply", browserSharedScope, codexApplied, 0, "reloginBrowserApplied", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decodeBrowserRelogin(tc.row, tc.mode, tc.scope, runner.ReadResult{ExitCode: tc.exit, Stdout: []byte(tc.body)}, nil)
			confirmed := slices.Contains([]string{
				"reloginBrowserClaudeReady", "reloginBrowserClaudeApplied", "reloginBrowserClaudeRenewed", "reloginGlobalClaudeRenewed",
				"reloginGlobalClaudeTerminalOnly", "reloginBrowserApplied", "reloginGlobalClaudeOrdinaryUsesManaged",
			}, got.status)
			if confirmed != (tc.status != "") || confirmed && got.status != tc.status || got.loginDeadline != tc.dline ||
				got.loginExpiresAt.IsZero() == tc.dated || got.scope != tc.scope ||
				(got.reloginCommand != "") != (got.status == "reloginGlobalClaudeOrdinaryUsesManaged") {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
	missing := strings.Replace(preview, `"directory_status":"directory_present"`, `"directory_status":"directory_missing","dedicated":true,"prepare_on_relogin":true`, 1)
	for _, tc := range []struct {
		name, scope, body string
		want              bool
	}{
		{"with review and capability", browserGlobalScope, preview, true},
		{"without capability", browserGlobalScope, globalClaudePreview("false"), false},
		{"dormant producer", browserGlobalScope, globalClaudePreview(""), false},
		{"without review", browserGlobalScope, strings.Replace(preview, `,"chrome_review_id":"`+fixtureChromeReview+`"`, "", 1), false},
		{"global first enrollment", browserGlobalScope, missing, false},
		{"shared-config first enrollment", browserSharedScope, shared(missing), true},
	} {
		got := decodeBrowserRelogin(claude, "preview", tc.scope, runner.ReadResult{Stdout: []byte(tc.body)}, nil)
		if (got.applyMode() == browserApplyClaude) != tc.want {
			t.Fatalf("%s: unexpected apply mode %+v", tc.name, got)
		}
	}
	a := globalClaudeApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("the scope check invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(func()) { t.Fatal("the scope check published an update") }
	main := a.Accounts[0]
	if a.browserReloginScope(main, true) != browserGlobalScope || a.browserReloginScope(main, false) != browserSharedScope ||
		a.browserReloginScope(a.Accounts[1], true) != browserSharedScope {
		t.Fatal("only the Overview panel of the selected global account reviews the ordinary login")
	}
	referenced := main
	referenced.UserSettingsReference = true
	if a.browserReloginScope(referenced, true) != browserSharedScope {
		t.Fatal("the selected global account whose managed login the user settings name must default to shared-config")
	}
	a.claudeRenewal.report.pendingBrowserAccounts = []string{"main"}
	if a.browserReloginScope(main, true) != browserSharedScope {
		t.Fatal("the ordinary review took over a pending managed approval")
	}
	a.claudeRenewal.report.pendingBrowserAccounts = nil
	a.browserApprovalOutcomes = map[string]*browserRelogin{main.key(): {key: main.key(), mode: browserApplyPrepared}}
	if a.browserReloginScope(main, true) != browserSharedScope {
		t.Fatal("the ordinary review took over a saved managed approval")
	}
	a.browserApprovalOutcomes = nil
	for _, mode := range []string{"verify", browserApplyClaude} {
		a.browserRelogin = &browserRelogin{
			key: main.key(), mode: mode, scope: browserSharedScope, status: "reloginBrowserClaudeVerified",
			guide: a.reloginGuideGeneration, switcher: a.Switcher,
		}
		if a.browserReloginScope(main, true) != browserGlobalScope {
			t.Fatal("a finished Management result chose the Overview review", mode)
		}
	}
	a.browserRelogin = &browserRelogin{
		key: "claude/main", mode: "preview", scope: browserGlobalScope, status: "reloginBrowserClaudeReady",
		chromeReview: fixtureChromeReview, claudeApplySupported: true, profile: "work", inline: true, guide: a.reloginGuideGeneration,
		switcher: a.Switcher, registration: main.QuotaGeneration.Time, selection: a.claudeSelectionGeneration,
	}
	if a.browserReloginApplyMode(main, true) != browserApplyClaude || a.browserReloginApplyMode(main, false) != "" {
		t.Fatal("a global review was not limited to the Overview panel")
	}
	a.Accounts[0].Active, a.Accounts[1].Active = false, true
	if a.browserReloginScope(a.Accounts[0], true) != browserSharedScope || a.browserReloginApplyMode(a.Accounts[0], true) != "" {
		t.Fatal("a global review survived a change of the active account")
	}
	a.browserRelogin = &browserRelogin{key: "claude/main", mode: browserApplyClaude, scope: browserGlobalScope, cancel: func() {}}
	if a.browserReloginScope(a.Accounts[0], true) != browserGlobalScope {
		t.Fatal("a running global update lost its Cancel control after the active account changed")
	}
	a.browserRelogin = nil
}

// A conflicting watch keeps the confirmed rows while inventory confirms it, so
// the global review binds to the watch evidence itself.
func TestOrdinaryClaudeBrowserReloginFollowsWatchConflict(t *testing.T) {
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	snapshot := func(selected string, generation quotaRecordTime) quotaSnapshot {
		isolated := []isolatedSelection{}
		mainActive, sideActive := selected == "main", selected == "side"
		return quotaSnapshot{
			ObservedAt: testNow, SelectionState: "known", Isolated: &isolated,
			Selection: &[]globalSelection{{Tool: "claude", Mode: "shared", Account: selected}},
			Accounts: []quotaAccount{
				{Tool: "claude", Name: "main", Active: &mainActive, QuotaGeneration: generation},
				{Tool: "claude", Name: "side", Active: &sideActive, QuotaGeneration: generation},
			},
		}
	}
	for _, tc := range []struct {
		name    string
		watches []quotaSnapshot
		keep    bool
	}{
		{"unchanged watch", []quotaSnapshot{snapshot("main", generation)}, true},
		{"recaptured registration", []quotaSnapshot{snapshot("main", quotaRecordTime{Time: testNow})}, false},
		{"selection away and back", []quotaSnapshot{snapshot("side", generation), snapshot("main", generation)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newGlobalClaudeJourney(t)
			a := j.a
			a.Collector, a.collectionState = &Collector{}, "collecting"
			a.applyQuota(snapshot("main", generation))
			a.accountInventory.observedAt = testNow
			j.view.Frame()
			j.review(globalClaudePreview("true"))
			for _, watch := range tc.watches {
				a.applyQuota(watch)
			}
			j.view.Frame()
			main := claudeRegistration(a.Accounts, "main")
			if !main.Active || !main.QuotaGeneration.Equal(generation.Time) {
				t.Fatalf("the watch replaced the confirmed rows: %+v", a.Accounts)
			}
			kept := a.browserReloginApplyMode(main, true) == browserApplyClaude
			if kept != tc.keep || j.view.HasText(a.text("reloginBrowserContinueChrome")) != tc.keep {
				t.Fatal("unexpected review binding after the watch", kept, j.view.Texts())
			}
			// Confirmation that ends the conflict does not revive the review.
			a.accountInventory.watchConflict = false
			if (a.browserReloginApplyMode(main, true) == browserApplyClaude) != tc.keep {
				t.Fatal("ending the watch conflict revived the previous global review")
			}
		})
	}
}
