package overview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const choiceCommand = `["kae","approve","claude","--cross-organization"]`

// choiceSwitchJSON is a Claude switch report whose check counted conversations.
func choiceSwitchJSON(preview bool, conversations int, command string) string {
	choice := fmt.Sprintf(`"account_choice":{"conversations":%d,"unknown":0,"registry":{"state":"available","truncated":false},"pairs":[{"from":"main","to":"side","cross_organization":true,"conversations":%d}],"approve_command":%s},"actions"`, conversations, conversations, command)
	return strings.Replace(switchToolJSON("claude", preview, false), `"actions"`, choice, 1)
}

// One click applies a Claude switch only while no open conversation may stop;
// otherwise the review shows the count and the command, and its explicit Apply
// is the only run that passes --force.
func TestOneClickClaudeSwitchReviewsConversationsThatMayStop(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, conversations := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("ja=%t/%d", japanese, conversations), func(t *testing.T) {
				updates := make(chan func(), 4)
				requests := make(chan runner.ReadRequest, 4)
				a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
					requests <- request
					return runner.ReadResult{Stdout: []byte(choiceSwitchJSON(slices.Contains(request.Args, "--dry-run"), conversations, choiceCommand))}, nil
				})
				a.Japanese = japanese
				a.Reader = nil
				a.Publish = func(fn func()) { updates <- fn }
				a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}}
				setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
				a.startOverviewSwitch("claude/side")
				receiveUpdate(t, updates)()
				if request := <-requests; slices.Contains(request.Args, "--force") || !slices.Contains(request.Args, "--dry-run") {
					t.Fatalf("preview args %v", request.Args)
				}
				if conversations == 0 {
					receiveUpdate(t, updates)()
					if request := <-requests; slices.Contains(request.Args, "--force") || slices.Contains(request.Args, "--dry-run") || a.quickSwitchOpen {
						t.Fatalf("one click args %v, review open %t", request.Args, a.quickSwitchOpen)
					}
					return
				}
				if !a.quickSwitchOpen || a.switchApplying || len(requests) != 0 {
					t.Fatal("a switch that may stop conversations did not wait in the review")
				}
				tt := ui.NewTester(a.View, 450, 620)
				band := a.switchConversationNotices(a.switchPlan)[0].text
				if _, ok := tt.AccessByRole(ui.RoleStatus, band); !ok || !tt.HasText("kae approve claude --cross-organization") {
					t.Fatalf("the review lacks the count or the command: %v", tt.Texts())
				}
				writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), fmt.Sprintf("conversations-%t-%d", japanese, conversations), tt.Image())
				if err := tt.Click(a.text("reloginCommandCopy")); err != nil || tt.Clipboard() != "kae approve claude --cross-organization" ||
					!tt.HasText(a.text("commandCopied")) || tt.HasText(a.text("reloginCommandCopied")) {
					t.Fatalf("copy: %v, clipboard %q, %v", err, tt.Clipboard(), tt.Texts())
				}
				tt.FailClipboard(errors.New("fixture denied copying"))
				if err := tt.Click(a.text("reloginCommandCopy")); err != nil || !tt.HasText(a.text("commandCopyFailed")) {
					t.Fatalf("failed copy: %v, %v", err, tt.Texts())
				}
				if err := tt.Click(a.text("switchApplyAnyway")); err != nil {
					t.Fatal(err)
				}
				// The count is read again first; it is the one shown, so the switch runs.
				receiveUpdate(t, updates)()
				if request := <-requests; !slices.Contains(request.Args, "--dry-run") || slices.Contains(request.Args, "--force") {
					t.Fatalf("recount args %v", request.Args)
				}
				receiveUpdate(t, updates)()
				if request := <-requests; !slices.Equal(request.Args, []string{"use", "-s", "--json", "--no-restart", "--force", "claude", "side"}) {
					t.Fatalf("apply args %v", request.Args)
				}
			})
		}
	}
}

// A conversation that opened while the review was on screen was never shown, so
// --force must not cover it: the review takes the new count first.
func TestSwitchAnywayReviewsACountThatGrew(t *testing.T) {
	pair := func(from string, n int) switchChoicePair {
		return switchChoicePair{From: from, Cross: true, Conversations: n}
	}
	shown := &switchAccountChoice{Conversations: 2, Pairs: []switchChoicePair{pair("main", 2)}}
	for _, tc := range []struct {
		name string
		now  *switchAccountChoice
		grew bool
	}{
		{"the same count", &switchAccountChoice{Conversations: 2, Pairs: []switchChoicePair{pair("main", 2)}}, false},
		{"fewer", &switchAccountChoice{Conversations: 1, Pairs: []switchChoicePair{pair("main", 1)}}, false},
		{"none", nil, false},
		{"more", &switchAccountChoice{Conversations: 3, Pairs: []switchChoicePair{pair("main", 3)}}, true},
		{"another owner in place of one", &switchAccountChoice{Conversations: 2, Pairs: []switchChoicePair{pair("main", 1), pair("alt", 1)}}, true},
	} {
		if got := tc.now.grewSince(shown); got != tc.grew {
			t.Errorf("%s: grew = %t, want %t", tc.name, got, tc.grew)
		}
	}

	updates := make(chan func(), 4)
	requests := make(chan runner.ReadRequest, 4)
	count := 1
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(choiceSwitchJSON(slices.Contains(request.Args, "--dry-run"), count, choiceCommand))}, nil
	})
	a.Reader = nil
	a.Publish = func(fn func()) { updates <- fn }
	a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}}
	setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
	a.startOverviewSwitch("claude/side")
	receiveUpdate(t, updates)()
	<-requests
	tt := ui.NewTester(a.View, 450, 620)
	count = 2
	if err := tt.Click("Switch anyway"); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	<-requests
	tt.Frame()
	if len(requests) != 0 || a.switchApplying || !tt.HasText("The count grew after this review · 2 open Claude conversations may stop at Claude's account choice.") {
		t.Fatalf("the grown count was not reviewed: %v", tt.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_QUICK_SWITCH_RENDER_DIR"), "conversations-grew", tt.Image())
	if err := tt.Click("Switch anyway"); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	<-requests
	receiveUpdate(t, updates)()
	if request := <-requests; !slices.Contains(request.Args, "--force") {
		t.Fatalf("apply args %v", request.Args)
	}
}

// Management's own review shows the same count and confirms with the same words.
func TestManagementSwitchShowsConversationsThatMayStop(t *testing.T) {
	a := switchApp(t, unusedSwitchRun(t))
	a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}}
	setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
	a.ManagementAccount = "claude/side"
	target, ok := a.switchTarget()
	if !ok {
		t.Fatal("no target")
	}
	a.switchPlan = &switchOutcome{Target: target, Preview: true, Confirmed: true, AccountChoice: &switchAccountChoice{Conversations: 2, Unknown: 1, ApproveCommand: []string{"kae", "approve", "claude"}}}
	tt := ui.NewTester(func(c *ui.Context) { a.managementSwitchControls(c) }, 450, 900)
	for _, want := range []string{"2 open Claude conversations may stop at Claude's account choice.", "Could not tell whether 1 open Claude conversation may stop.", "kae approve claude", "Switch anyway"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q: %v", want, tt.Texts())
		}
	}
}

func unusedSwitchRun(t *testing.T) runner.SwitchRun {
	return func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("render invoked switch runner")
		return runner.ReadResult{}, nil
	}
}

// Only the two commands the CLI names are shown, and a refusal that arrives after
// the preview is a stopped switch.
func TestSwitchChecksTheAccountChoiceReport(t *testing.T) {
	raw := runner.ReadResult{Stdout: []byte(choiceSwitchJSON(true, 1, `["kae","approve","claude","; rm"]`))}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) { return raw, nil })
	target := switchTarget{Tool: "claude", Account: "side"}
	if got := a.Switcher.execute(t.Context(), target, true); got.Confirmed {
		t.Fatal("an unknown approval command was accepted")
	}
	raw = runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"claude_account_choice"}`)}
	if got := a.Switcher.execute(t.Context(), target, false); got.ErrorCode != switchClaudeAccountChoice || switchRefusalLabel(got.ErrorCode) == "" {
		t.Fatalf("refusal = %+v", got)
	}
}
