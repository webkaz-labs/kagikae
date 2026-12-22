package overview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// A failed switch says what it left of the current login as the CLI reports it
// (docs/CLI.md § Output Rules, live_state), and never that nothing changed when the
// report does not. Its review is offered again only when waiting can clear it.
func TestFailedSwitchSaysWhatItLeftAndOffersItsReview(t *testing.T) {
	const relogin = `"error_code":"unsafe_refused","reason":"managed_login_required","relogin_command":["kae","relogin","claude","side"]`
	const choice = `"error_code":"unsafe_refused","reason":"claude_account_choice"`
	const turn = `"error_code":"unsafe_refused","reason":"codex_turn_started"`
	const unchanged, restored = `,"live_state":"unchanged"`, `,"live_state":"restored"`
	for _, tc := range []struct {
		name, tool, report string
		exit               int
		mode               switchMode
		says               string // the i18n key of what the switch left
		failed, review     bool
	}{
		{"busy lock", "codex", `"error_code":"lock_busy"` + unchanged, 4, switchShared, "switchLive:unchanged", true, true},
		{"busy lock at the record", "claude", `"error_code":"lock_busy"` + restored, 4, switchShared, "switchLive:restored", true, true},
		{"busy lock of an older CLI", "codex", `"error_code":"lock_busy"`, 4, switchShared, "switchUnknown", false, false},
		{"busy lock with a state of a later CLI", "codex", `"error_code":"lock_busy","live_state":"later"`, 4, switchShared, "switchUnknown", false, false},
		{"busy lock of an isolated switch", "codex", `"error_code":"lock_busy"`, 4, switchIsolated, "switchUnknown", false, false},
		{"write failure", "claude", `"error_code":"permission"` + restored, 9, switchShared, "switchLive:restored", true, false},
		{"write failure kae could not undo", "claude", `"error_code":"permission"`, 9, switchShared, "switchUnknown", false, false},
		{"missing account", "codex", `"error_code":"not_found"` + unchanged, 7, switchShared, "switchLive:unchanged", true, false},
		{"refusal without a reason", "codex", `"error_code":"unsafe_refused"` + unchanged, 10, switchShared, "switchLive:unchanged", true, false},
		{"missing managed login", "claude", relogin + unchanged, 10, switchShared, "switchLive:unchanged", false, false},
		{"missing managed login of an older CLI", "claude", relogin, 10, switchShared, "switchLiveUnknown", false, false},
		{"missing managed login of an isolated switch", "claude", relogin, 10, switchIsolated, "", false, false},
		{"open conversations", "claude", choice + unchanged, 10, switchShared, "switchLive:unchanged", false, true},
		{"open conversations of an older CLI", "claude", choice, 10, switchShared, "switchLiveUnknown", false, false},
		{"running turn", "codex", turn + unchanged, 10, switchShared, "switchLive:unchanged", false, true},
		{"running turn of an older CLI", "codex", turn, 10, switchShared, "switchLiveUnknown", false, true},
	} {
		for _, japanese := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ja=%t", tc.name, japanese), func(t *testing.T) {
				a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
					return runner.ReadResult{ExitCode: tc.exit, Stdout: []byte(`{"schema_version":1,"ok":false,` + tc.report + "}")}, nil
				})
				a.Japanese = japanese
				a.Publish = func(func()) {}
				a.Accounts = []Account{{Tool: tc.tool, Name: "main"}, {Tool: tc.tool, Name: "side"}}
				a.ManagementAccount = tc.tool + "/side"
				target := switchTarget{Tool: tc.tool, Account: "side", Mode: tc.mode, Restart: tc.tool == "codex" && tc.mode == switchShared}
				if plan := a.Switcher.execute(t.Context(), target, true); plan.LiveState != "" {
					t.Fatal("a preview says what a switch left", plan.LiveState)
				}
				result := a.Switcher.execute(t.Context(), target, false)
				a.switchResult = &result
				a.setManagementSection(managementAccount)
				for screen, view := range map[string]func(*ui.Context){
					"status": a.quickSwitchStatus, "details": func(c *ui.Context) { a.switchOperation(c, false, nil) }, "management": a.managementSwitchControls,
				} {
					tt := ui.NewTester(view, 600, 900)
					texts := strings.Join(tt.Texts(), "\n")
					for _, key := range []string{"switchLive:unchanged", "switchLive:restored", "switchLiveUnknown", "switchUnknown"} {
						want, text := key == tc.says, a.text(key)
						if key == "switchUnknown" && screen == "status" {
							text = a.text("quickSwitchUnconfirmed")
						}
						if strings.Contains(texts, text) != want {
							t.Errorf("%s: %s shown = %t, want %t: %s", screen, key, !want, want, texts)
						}
					}
					if strings.Contains(texts, a.text("switchFailed")) != tc.failed {
						t.Errorf("%s: the failed status is shown wrongly: %s", screen, texts)
					}
					node, offered := tt.Access(a.text("switchReviewAgain"))
					if offered != (tc.review && screen != "status") || offered && node.Disabled {
						t.Errorf("%s: review offered = %t, disabled = %t: %s", screen, offered, node.Disabled, texts)
					}
				}
			})
		}
	}
}

// The review of a failed switch starts from a new preview and applies nothing, also
// when it is pressed twice. Management brings it forward in Overview.
func TestReviewSwitchAgainStartsFromANewPreview(t *testing.T) {
	for _, management := range []bool{false, true} {
		for _, code := range []string{"lock_busy", switchClaudeAccountChoice} {
			t.Run(fmt.Sprintf("%s/management=%t", code, management), func(t *testing.T) {
				requests := make(chan runner.ReadRequest, 4)
				updates := make(chan func(), 4)
				a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
					requests <- request
					return runner.ReadResult{Stdout: []byte(choiceSwitchJSON(true, 1, choiceCommand))}, nil
				})
				a.Reader = nil
				a.Publish = func(fn func()) { updates <- fn }
				a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}}
				// The selected account is another one than the failed switch's.
				a.ManagementAccount = "claude/main"
				returned := 0
				a.ReturnOverview = func() { returned++ }
				target := switchTarget{Tool: "claude", Account: "side"}
				a.switchResult = &switchOutcome{Target: target, ErrorCode: code, LiveState: "unchanged"}
				screen := a.View
				if management {
					a.setManagementSection(managementAccount)
					screen = a.managementSwitchControls
				} else {
					a.showQuickSwitchOperation()
				}
				view := ui.NewTester(screen, 600, 900)
				if err := view.Click(a.text("switchReviewAgain")); err != nil {
					t.Fatal(err)
				}
				// A second press that reaches the button before the next frame.
				a.reviewSwitchAgain(management)
				request := receiveSwitchRequest(t, requests)
				if !slices.Contains(request.Args, "--dry-run") || slices.Contains(request.Args, "--force") {
					t.Fatalf("the review did not start from a preview: %q", request.Args)
				}
				receiveUpdate(t, updates)()
				if len(requests) != 0 || len(updates) != 0 || a.switchApplying {
					t.Fatal("the second press started another run")
				}
				if a.quickSwitchTarget == nil || *a.quickSwitchTarget != target || !a.quickSwitchOpen || (returned == 1) != management {
					t.Fatalf("the review is not open in Overview: %+v, returned %d", a.quickSwitchTarget, returned)
				}
				review := ui.NewTester(a.View, 450, 700)
				for _, want := range []string{"switchApplyAnyway", "switchConversationStop"} {
					if !review.HasText(a.text(want)) {
						t.Fatalf("the review lacks %s: %v", want, review.Texts())
					}
				}
				a.backFromQuickSwitch()
				if a.switchResult == nil || !a.switchResult.offersReview() {
					t.Fatal("leaving the review lost the failed switch")
				}
			})
		}
	}
}
