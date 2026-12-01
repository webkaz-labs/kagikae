package overview

import (
	"context"
	"fmt"
	"runtime"
	"slices"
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
		tool, action, status, occupancy, previewStatus string
		previewExit                                    int
	}{
		{"codex", "apply", "reloginBrowserApplied", "unknown", "reloginBrowserReady", 0},
		{"codex", "continue", "reloginBrowserPrepared", "in_use", "reloginBrowserReadyInUse", 0},
		{"codex", "verify", "reloginBrowserVerified", "unknown", "reloginBrowserReady", 0},
		{"claude", "verify", "reloginBrowserEmail", "in_use", "reloginBrowserClaudeInUse", 0},
		{"claude", "absent", "reloginBrowserEmail", "", "reloginBrowserStoreMissing", 7},
		{"claude", "unverified", "reloginBrowserEmail", "", "reloginBrowserStoreMissing", 10},
	} {
		t.Run(tc.tool+"/"+tc.action, func(t *testing.T) {
			published := make(chan func(), 4)
			calls := make(chan runner.ReadRequest, 3)
			continued := false
			a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				calls <- req
				if slices.Contains(req.Args, "--dry-run") {
					if tc.previewExit != 0 {
						return runner.ReadResult{ExitCode: tc.previewExit, Stdout: []byte(`{"schema_version":1,"reason":"scope_unavailable"}`)}, nil
					}
					return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"tool":%q,"account":"side","scope":"shared-config","occupancy":%q,"chrome_profile":{"alias":"work","directory_status":"directory_present"}}`, tc.tool, tc.occupancy)}, nil
				}
				if slices.Contains(req.Args, "--verify-browser") {
					if tc.tool == "claude" {
						return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"claude","account":"side","status":"email_matched"}`)}, nil
					}
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","status":"verified"}`)}, nil
				}
				if tc.action == "continue" {
					if !continued {
						continued = true
						return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","status":"prepared"}`)}, nil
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
			click("reloginBrowserReview")
			finish([]string{"relogin", tc.tool, "side", "--json", "--scope", "shared-config", "--dry-run"}, false)
			if view.HasText("Chrome profile at review: work") != (tc.previewExit == 0) || !view.HasText(a.text(tc.previewStatus)) {
				t.Fatal("the guide omitted the reviewed profile")
			}
			if tc.tool == "claude" && view.HasText(a.text("reloginBrowserStart")) {
				t.Fatal("Claude preview exposed a saved-login update or omitted its scope", view.Texts())
			}
			if tc.action == "apply" || tc.action == "continue" {
				args := []string{"relogin", "codex", "side", "--json", "--scope", "shared-config"}
				const restore = "kae preservation restore 0123456789abcdef0123456789abcdef"
				click("reloginBrowserStart")
				finish(args, true)
				if tc.action == "continue" {
					if !view.HasText(a.text(tc.status)) || !view.HasText(a.text("reloginBrowserAfterPrepare")) ||
						view.HasText(a.text("reloginBrowserApplied")) || view.HasText(restore) || view.HasText(a.text("reloginBrowserReview")) {
						t.Fatal("the guide did not distinguish saved approval from a completed update", view.Texts())
					}
					click("reloginBrowserContinue")
					finish(args, true)
				}
				if !view.HasText(a.text("reloginBrowserApplied")) || !view.HasText(restore) || view.HasText(a.text("reloginBrowserContinue")) {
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

func TestBrowserReloginDecodesBusyPreviewWithoutProfile(t *testing.T) {
	row := Account{Tool: "codex", Name: "side"}
	raw := runner.ReadResult{Stdout: []byte(`{"schema_version":1,"tool":"codex","account":"side","scope":"shared-config","occupancy":"in_use","chrome_profile":{"alias":"work","directory_status":"directory_missing"}}`)}
	if got := decodeBrowserRelogin(row, "preview", raw, nil); got.status != "reloginBrowserProfileMissing" || got.profile != "" {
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
