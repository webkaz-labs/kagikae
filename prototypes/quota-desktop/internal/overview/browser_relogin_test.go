package overview

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestBrowserReloginUsesReviewedAccountAndScope(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		tool, action, status, occupancy, previewStatus   string
		setupReason, setupStatus                         string
		previewExit                                      int
		prepare, dedicated, mappedMissing, supportsApply bool
		refusal                                          runner.ReadResult
	}{
		{tool: "codex", action: "apply", dedicated: true, occupancy: "unknown", previewStatus: "reloginBrowserReady"},
		{tool: "codex", action: "auto-apply", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true},
		{
			tool: "codex", action: "busy", status: "reloginBrowserSavedBusy", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true,
			refusal: runner.ReadResult{ExitCode: 4, Stdout: []byte(`{"schema_version":1,"error_code":"lock_busy"}`)},
		},
		{
			tool: "codex", action: "unsupported", status: "reloginBrowserApplyLimited", occupancy: "in_use", previewStatus: "reloginBrowserReadyInUse", prepare: true,
			refusal: runner.ReadResult{ExitCode: 5, Stdout: []byte(`{"schema_version":1,"error_code":"unsupported"}`)},
		},
		{tool: "codex", action: "verify", status: "reloginBrowserVerified", occupancy: "unknown", previewStatus: "reloginBrowserReady"},
		{tool: "claude", action: "verify", dedicated: true, status: "reloginBrowserEmail", occupancy: "in_use", previewStatus: "reloginBrowserClaudeInUse"},
		{tool: "claude", action: "busy", supportsApply: true, status: "reloginBrowserEmail", occupancy: "in_use", previewStatus: "reloginBrowserClaudeInUse"},
		{tool: "claude", action: "absent", status: "reloginBrowserEmail", previewStatus: "reloginBrowserStoreMissing", previewExit: 7},
		{tool: "claude", action: "unverified", status: "reloginBrowserEmail", previewStatus: "reloginBrowserStoreMissing", previewExit: 10},
		{
			tool: "codex", action: "mapped-directory-missing", occupancy: "unknown", mappedMissing: true,
			previewStatus: "reloginBrowserMappedFolder", status: "reloginBrowserVerified",
			setupReason: "browser_profile_configured", setupStatus: "reloginBrowserSetupMapped",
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
			a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				calls <- req
				if slices.Contains(req.Args, "--setup-browser") {
					if tc.setupReason != "" {
						return runner.ReadResult{ExitCode: 10, Stdout: fmt.Appendf(nil, `{"schema_version":1,"error_code":"unsafe_refused","reason":%q}`, tc.setupReason)}, nil
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":%q,"account":"side","status":"browser_setup_opened"}`, tc.tool)}, nil
				}
				if slices.Contains(req.Args, "--dry-run") {
					if tc.previewExit != 0 {
						return runner.ReadResult{ExitCode: tc.previewExit, Stdout: []byte(`{"schema_version":1,"reason":"scope_unavailable"}`)}, nil
					}
					profile := `{"alias":"work","directory_status":"directory_present"}`
					if tc.dedicated {
						profile = `{"alias":"","directory":"Default","directory_status":"directory_present","dedicated":true}`
					} else if tc.mappedMissing {
						profile = `{"alias":"work","directory":"Profile 2","directory_status":"directory_missing"}`
					}
					capability := ""
					if tc.supportsApply {
						capability = `,"apply_supported":true`
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":%q,"account":"side","scope":"shared-config","occupancy":%q,"chrome_profile":%s%s}`, tc.tool, tc.occupancy, profile, capability)}, nil
				}
				if slices.Contains(req.Args, "--verify-browser") {
					if tc.tool == "claude" {
						return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"claude","account":"side","status":"email_matched"}`)}, nil
					}
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","status":"verified"}`)}, nil
				}
				if tc.prepare {
					if !slices.Contains(req.Args, "--browser-login") {
						return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared"}`)}, nil
					}
					if refusal.ExitCode != 0 {
						result := refusal
						refusal = runner.ReadResult{}
						return result, nil
					}
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"applied","preservation_id":"0123456789abcdef0123456789abcdef"}`)}, nil
				}
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","preservation_id":"0123456789abcdef0123456789abcdef"}`)}, nil
			})
			a.Publish = func(f func()) { published <- f }
			a.cliIntent = false
			a.managementSection = managementAccount
			a.ManagementAccount = tc.tool + "/side"
			a.ManagementTool = tc.tool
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
					if !slices.Equal(req.Args, args) || req.BrowserRelogin != graceful {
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
			if !view.HasText(a.text("reloginBrowserVerify")) || view.HasText(a.text("reloginBrowserStart")) ||
				!view.HasText(a.text("reloginBrowserReview")) {
				t.Fatal("initial guide actions do not distinguish temporary verification from a reviewed shared login update", view.Texts())
			}
			if tc.dedicated {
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
				click("reloginBrowserSetup")
				finish([]string{"relogin", tc.tool, "side", "--json", "--setup-browser"}, true)
				if !view.HasText(a.text(tc.setupStatus)) || view.HasText(a.text("reloginBrowserSetupOpened")) {
					t.Fatal("setup did not explain the profile refusal", view.Texts())
				}
			}
			click("reloginBrowserReview")
			finish([]string{"relogin", tc.tool, "side", "--json", "--scope", "shared-config", "--dry-run"}, false)
			if view.HasText("Chrome profile at review: work") != (tc.previewExit == 0 && !tc.dedicated) ||
				view.HasText(a.text("reloginBrowserDedicated")) != tc.dedicated || !view.HasText(a.text(tc.previewStatus)) {
				t.Fatal("the guide omitted the reviewed profile")
			}
			if tc.tool == "claude" && view.HasText(a.text("reloginBrowserStart")) {
				t.Fatal("Claude preview exposed a saved-login update or omitted its scope", view.Texts())
			}
			if tc.supportsApply {
				a.startBrowserRelogin(Account{Tool: tc.tool, Name: "side"}, browserApplyClaude)
				if a.mutationRunning() || !view.HasText(a.text("reloginBrowserClaudeCloseSessions")) ||
					!view.HasText(a.text("reloginBrowserReview")) {
					t.Fatal("busy Claude preview must block Apply and allow re-review", view.Texts())
				}
			}
			if tc.mappedMissing && (view.HasText(a.text("reloginBrowserStart")) || !view.HasText("Chrome profile at review: work")) {
				t.Fatal("the unavailable mapping should identify the reviewed profile without enabling an update", view.Texts())
			}
			if tc.previewExit == 0 && !tc.dedicated && view.HasText(a.text("reloginBrowserSetup")) {
				t.Fatal("the guide offered dedicated setup for an explicitly mapped account", view.Texts())
			}
			if tc.action == "mapped-review-unavailable" {
				if view.HasText(a.text("reloginBrowserSetup")) {
					t.Fatal("a failed review forgot that Chrome is mapped", view.Texts())
				}
				a.setManagementSection(managementAccount)
				a.enterReloginGuide(tc.tool+"/side", false)
				view.Frame()
				if !view.HasText(a.text("reloginBrowserSetup")) || view.HasText(a.text("reloginBrowserSetupMapped")) {
					t.Fatal("reopening the guide kept stale Chrome mapping evidence", view.Texts())
				}
			}
			if tc.previewStatus == "reloginBrowserReady" && !view.HasText("Codex shared-config login. Current use unknown.") {
				t.Fatal("the review did not disclose unknown occupancy", view.Texts())
			}
			if tc.action == "apply" || tc.prepare {
				args := []string{"relogin", "codex", "side", "--json", "--scope", "shared-config"}
				const restore = "kae preservation restore 0123456789abcdef0123456789abcdef"
				click("reloginBrowserStart")
				finish(args, true)
				if tc.prepare {
					preparedArgs := append(args, "--browser-login", "apply")
					if !view.HasText(a.text("reloginBrowserApplyingSaved")) || !view.HasText(a.text("reloginBrowserCancel")) {
						t.Fatal("apply-only progress and cancellation were not visible", view.Texts())
					}
					finish(preparedArgs, true)
					if tc.refusal.ExitCode != 0 {
						if !a.CanQuit() || !view.HasText(a.text(tc.status)) || view.HasText(a.text("reloginBrowserApplied")) ||
							view.HasText(a.text("reloginBrowserSetup")) {
							t.Fatal("the refusal did not stop with the saved approval available", view.Texts())
						}
						click("reloginBrowserApplySaved")
						finish(preparedArgs, true)
					}
				}
				if !view.HasText(a.text("reloginBrowserApplied")) || !view.HasText(restore) || view.HasText(a.text("reloginBrowserApplySaved")) {
					t.Fatal("the guide omitted the updated store or recovery", view.Texts())
				}
			} else {
				click("reloginBrowserVerify")
				finish([]string{"relogin", tc.tool, "side", "--json", "--verify-browser"}, true)
				if !view.HasText(a.text(tc.status)) || view.HasText(a.text("reloginBrowserApplied")) {
					t.Fatal("temporary verification was not kept distinct from Apply")
				}
			}
		})
	}
}

const claudeApplyTarget = `"schema_version":1,"tool":"claude","account":"side","scope":"shared-config"`

func TestClaudeBrowserReloginRequiresExplicitCapabilityAndReceipt(t *testing.T) {
	row := Account{Tool: "claude", Name: "side"}
	preview := claudeApplyTarget + `,"occupancy":"unknown","chrome_profile":{"alias":"work","directory_status":"directory_present"}`
	for _, tc := range []struct {
		name, body string
		mode       string
		exit       int
		warning    bool
		want       bool
		status     string
	}{
		{name: "compatible preview", body: preview + `,"apply_supported":true`, mode: "preview", want: true},
		{name: "legacy preview", body: preview, mode: "preview"},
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
			got := decodeBrowserRelogin(row, tc.mode, raw, nil)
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
				got := decodeBrowserRelogin(row, tc.mode, raw, nil)
				if got.applyMode() != "" || got.status == "reloginBrowserClaudeApplied" {
					t.Fatalf("%s accepted an unrelated result: %+v", tc.mode, got)
				}
			}
		})
	}
}

func TestClaudeBrowserApplyFromOverview(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		name   string
		cancel bool
		want   string
	}{
		{"initial enrollment", false, "reloginBrowserClaudeApplied"},
		{"cancel", true, "reloginBrowserStopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan func(), 1)
			requests := make(chan runner.ReadRequest, 2)
			a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				if slices.Contains(req.Args, "--dry-run") {
					return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"}}`)}, nil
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
			if !guide.HasText(a.text("reloginBrowserVerify")) || !guide.HasText(a.text("reloginBrowserClaudeBeforeApply")) {
				t.Fatal("the reviewed guide lost verification or launch-scope guidance", guide.Texts())
			}
			click(guide, a.text("managementOverview"))
			overview.Frame()
			if !overview.Focused(accountLabel) || a.filter != "codex" {
				t.Fatal("Back lost account focus or the prior filter")
			}
			click(overview, accountLabel)
			guide.Frame()
			if guide.HasText(a.text("reloginBrowserStart")) {
				t.Fatal("a reopened guide reused the prior preview")
			}
			click(guide, a.text("reloginBrowserReview"))
			expectRequest(true)
			receiveUpdate(t, updates)()
			guide.Frame()
			click(guide, a.text("reloginBrowserStart"))
			expectRequest(false)
			if a.CanQuit() || !guide.HasText(a.text("reloginBrowserUpdating")) {
				t.Fatal("the pending Apply was not kept active", guide.Texts())
			}
			if tc.cancel {
				click(guide, a.text("reloginBrowserCancel"))
			}
			receiveUpdate(t, updates)()
			guide.Frame()
			if !a.CanQuit() || !guide.HasText(a.text(tc.want)) || !guide.HasText(a.text("reloginBrowserVerify")) ||
				guide.HasText(a.text("reloginBrowserStart")) || guide.HasText(a.text("reloginBrowserApplied")) ||
				guide.HasText(a.text("reloginBrowserClaudeApplied")) == tc.cancel {
				t.Fatal("unexpected final Claude Apply state", guide.Texts())
			}
			click(guide, a.text("managementOverview"))
			overview.Frame()
			if !overview.Focused(accountLabel) || a.filter != "codex" {
				t.Fatal("returning after Apply lost account focus or the prior filter")
			}
		})
	}
}

func TestBrowserReloginDecodesBusyPreviewWithoutProfile(t *testing.T) {
	row := Account{Tool: "codex", Name: "side"}
	raw := runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","occupancy":"in_use","chrome_profile":{"alias":"work","directory_status":"directory_missing"}}`)}
	if got := decodeBrowserRelogin(row, "preview", raw, nil); got.status != "reloginBrowserMappedFolder" || got.profile != "work" || got.applyMode() != "" {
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
		{"prepared ignores receipt", `,"status":"prepared","preservation_id":"` + receipt + `"`, "reloginBrowserPrepared", ""},
		{"applied preserves receipt", `,"status":"applied","preservation_id":"` + receipt + `"`, "reloginBrowserApplied", receipt},
		{"unknown fails safely", `,"status":"discarded","preservation_id":"` + receipt + `"`, "reloginBrowserFailed", ""},
		{"applied rejects malformed receipt", `,"status":"applied","preservation_id":"malformed"`, "reloginBrowserFailed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config"` + tc.fields + `}`)}
			if got := decodeBrowserRelogin(row, "apply", raw, nil); got.status != tc.status || got.preservation != tc.preservation {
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
		{"legacy refresh without apply acknowledgement", target, "reloginBrowserFailed", "", 0},
		{"not applied", target + `,"status":"prepared"`, "reloginBrowserFailed", "", 0},
		{"different account", target + `,"account":"main","status":"applied"`, "reloginBrowserFailed", "", 0},
		{"unavailable", `"reason":"prepared_login_unavailable"`, "reloginBrowserSavedMissing", "", 7},
		{"contradictory lock error", `"error_code":"lock_busy"`, "reloginBrowserBusy", "", 3},
		{"unsupported with possible write", `"error_code":"unsupported","preservation_id":"` + receipt + `"`, "reloginBrowserFailed", "", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := runner.ReadResult{ExitCode: tc.exit, Stdout: []byte(`{"schema_version":1,` + tc.fields + `}`)}
			got := decodeBrowserRelogin(row, browserApplyPrepared, raw, nil)
			if got.status != tc.status || got.preservation != tc.preservation || got.applyMode() != "" {
				t.Fatalf("unexpected prepared apply result: %+v", got)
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
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared"}`)}, nil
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
			return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared"}`)}, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	})
	defer a.Close()
	a.Publish = func(f func()) { published <- f }
	a.managementSection = managementAccount
	a.ManagementTool = "codex"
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
	const receipt = "0123456789abcdef0123456789abcdef"
	row := Account{Tool: "codex", Name: "side"}
	for _, mode := range []string{"apply", browserApplyPrepared} {
		for _, tc := range []struct {
			name, fields, want string
			exit               int
		}{
			{"server did not acknowledge", `"error_code":"auth_missing","reason":"managed_reauth_unconfirmed","preservation_id":"` + receipt + `"`, receipt, 3},
			{"store write failed", `"error_code":"secret_store","preservation_id":"` + receipt + `"`, receipt, 9},
			{"malformed receipt", `"error_code":"secret_store","preservation_id":"private diagnostic"`, "", 9},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				raw := runner.ReadResult{ExitCode: tc.exit, Stdout: []byte(`{"schema_version":1,` + tc.fields + `}`)}
				got := decodeBrowserRelogin(row, mode, raw, nil)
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
		if got := decodeBrowserRelogin(row, "apply", raw, nil); got.status != "reloginBrowserFailed" {
			t.Fatalf("accepted a different target %+v: %+v", target, got)
		}
	}
}

func TestBrowserReloginDistinguishesUnknownOwnership(t *testing.T) {
	row := Account{Tool: "claude", Name: "side"}
	raw := runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"reason":"ownership_unverified","message":"private diagnostic"}`)}
	got := decodeBrowserRelogin(row, "verify", raw, nil)
	if got.status != "reloginBrowserOwnerUnknown" || got.key != row.key() || got.profile != "" || got.preservation != "" {
		t.Fatalf("unexpected unverified ownership result: %+v", got)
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
	a.ManagementTool = "claude"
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
			if got := decodeBrowserRelogin(row, browserSetup, tc.raw, nil); got.status != "reloginBrowserSetupFailed" {
				t.Fatalf("setup status = %q", got.status)
			}
		})
	}
}
