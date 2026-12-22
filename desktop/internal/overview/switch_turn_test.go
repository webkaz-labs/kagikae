package overview

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const switchTurnCanceledJSON = `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"codex_turn_wait_canceled"}`

func receiveSwitchRequest(t *testing.T, requests <-chan runner.ReadRequest) runner.ReadRequest {
	t.Helper()
	select {
	case request := <-requests:
		return request
	case <-time.After(2 * time.Second):
		t.Fatal("the switch did not run the CLI")
		return runner.ReadRequest{}
	}
}

// assertSwitchApplyArgs checks an apply of codex/side with or without the
// managed restart, and with the restart, with or without quitting ChatGPT.
func assertSwitchApplyArgs(t *testing.T, args []string, restart, keepDesktop bool) {
	t.Helper()
	want := []string{"use", "-s", "--json", "--no-restart", "codex", "side"}
	switch {
	case restart && keepDesktop:
		want = []string{"use", "-s", "--json", "codex", "side"}
	case restart:
		want = []string{"use", "-s", "--json", "--yes", "codex", "side"}
	}
	if !slices.Equal(args, want) {
		t.Fatalf("switch argv %q, want %q", args, want)
	}
}

// The Overview switch screen of a stopped switch and of the turn wait, in both
// languages, shows every line and action without scrolling. Set
// KAE_SWITCH_RENDER_DIR to an absolute directory to keep the images.
func TestCodexTurnSwitchScreens(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, screen := range []string{"stopped", "waiting"} {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{}, errRead
			})
			a.Reader = nil
			a.Publish = func(func()) {}
			a.Japanese = japanese
			target := switchTarget{Tool: "codex", Account: "side", Restart: true}
			want := []string{"switchRetry", "switchWithoutRestart", "switchTurnCheckWhy", "switchTurnRetryUnverified"}
			if screen == "stopped" {
				a.switchResult = &switchOutcome{Target: target, ErrorCode: "codex_turn_status_unavailable"}
			} else {
				a.switchApplying, a.switchRunningTarget, a.switchStage = true, target, runner.CodexTurnWaiting
				a.switchStop = &switchStopControl{interrupt: func() {}, now: func() {}}
				want = []string{"switchWaitingTurns", "switchNowWithoutRestart", "switchStopWait"}
			}
			a.showQuickSwitchOperation()
			view := ui.NewTester(a.View, 360, 640)
			for _, key := range append(want, "switchNoRestartEffect") {
				node, ok := view.Access(a.text(key))
				if !ok || node.Bounds.W <= 0 || node.Bounds.H <= 0 || node.Bounds.X+node.Bounds.W > 360 {
					t.Fatalf("japanese=%v %s: %s is not inside the window: %+v %v", japanese, screen, key, node.Bounds, view.Texts())
				}
			}
			writeTestPNG(t, os.Getenv("KAE_SWITCH_RENDER_DIR"), "codex-turn-"+screen+"-"+map[bool]string{false: "en", true: "ja"}[japanese], view.Image())
		}
	}
}

// A switch stopped at the Codex turn check says why it stopped and what is
// unchanged, and offers it again with the restart or without it. A retry keeps
// the original consent to quit ChatGPT and states it.
func TestCodexTurnRefusalOffersRetryWithAndWithoutRestart(t *testing.T) {
	type action struct {
		name                 string
		restart, keepDesktop bool
	}
	actions := []action{{"again", true, false}, {"again keeping ChatGPT", true, true}, {"without restart", false, false}}
	for reason, hint := range codexTurnRefusalHints {
		for i, act := range actions {
			t.Run(reason+"/"+act.name, func(t *testing.T) {
				requests := make(chan runner.ReadRequest, 1)
				updates := make(chan func(), 4)
				a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
					requests <- request
					return runner.ReadResult{Stdout: []byte(switchJSON(false, act.restart))}, nil
				})
				a.Reader = nil
				a.Publish = func(fn func()) { updates <- fn }
				target := switchTarget{Tool: "codex", Account: "side", Restart: true, KeepDesktop: act.keepDesktop}
				a.switchResult = &switchOutcome{Target: target, ErrorCode: reason}
				view := ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 900)
				if i == 0 {
					if _, ok := view.AccessByRole(ui.RoleStatus, a.text("switchReason:"+reason)); !ok {
						t.Fatalf("missing the stopped status: %v", view.Texts())
					}
					for _, key := range []string{"switchTurnCheckWhy", "switchTurnUnchanged", "switchNoRestartEffect"} {
						if !view.HasText(a.text(key)) {
							t.Fatalf("missing %s: %v", key, view.Texts())
						}
					}
					for _, key := range []string{"switchTurnRetryLater", "switchTurnRetryUnverified"} {
						if view.HasText(a.text(key)) != (key == hint) {
							t.Fatalf("hint %s shown wrongly for %s: %v", key, reason, view.Texts())
						}
					}
					for _, key := range []string{"switchRetry", "switchWithoutRestart"} {
						if node, ok := view.Access(a.text(key)); !ok || node.Disabled {
							t.Fatalf("%s is not offered: %+v %v", key, node, ok)
						}
					}
				}
				quits := a.text("switchRetryQuitsChatGPT")
				retry, _ := view.Access(a.text("switchRetry"))
				if view.HasText(quits) == act.keepDesktop || strings.Contains(retry.Description, quits) == act.keepDesktop {
					t.Fatalf("keepDesktop=%v: the ChatGPT quit of a retry is stated wrongly: %q %v", act.keepDesktop, retry.Description, view.Texts())
				}
				label := a.text("switchWithoutRestart")
				if act.restart {
					label = a.text("switchRetry")
				}
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
				request := receiveSwitchRequest(t, requests)
				assertSwitchApplyArgs(t, request.Args, act.restart, act.keepDesktop)
				if (request.Interrupt != nil) != act.restart || (request.OnOperationStage != nil) != act.restart {
					t.Fatalf("restart=%v: wait controls %v %v", act.restart, request.Interrupt != nil, request.OnOperationStage != nil)
				}
				receiveUpdate(t, updates)()
				view.Frame()
				if a.switchApplying || !appliedResult(view, a) || view.HasText(a.text("switchRetry")) {
					t.Fatalf("the retried switch did not apply: %v", view.Texts())
				}
			})
		}
	}
}

// While the CLI waits for Codex turns, the switch can apply at once without the
// restart or stop. Either interrupts the CLI, which ends only its wait.
func TestCodexTurnWaitOffersSwitchNowAndStop(t *testing.T) {
	for _, switchNow := range []bool{true, false} {
		name := "stop"
		if switchNow {
			name = "switch now"
		}
		t.Run(name, func(t *testing.T) {
			requests := make(chan runner.ReadRequest, 2)
			updates := make(chan func(), 8)
			a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				requests <- request
				if request.Interrupt != nil {
					<-request.Interrupt
					return runner.ReadResult{ExitCode: 10, Stdout: []byte(switchTurnCanceledJSON)}, nil
				}
				return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
			})
			a.Reader = nil
			a.Publish = func(fn func()) { updates <- fn }
			a.setSwitchRestart(true)
			target, ok := a.switchTarget()
			if !ok || !target.Restart {
				t.Fatal("missing managed target")
			}
			a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Preview: true}
			a.applySwitch()
			first := receiveSwitchRequest(t, requests)
			assertSwitchApplyArgs(t, first.Args, true, false)
			view := ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 700)
			now, stop := a.text("switchNowWithoutRestart"), a.text("switchStopWait")
			if view.HasText(now) || view.HasText(stop) {
				t.Fatal("wait actions shown before the CLI reported a wait")
			}
			first.OnOperationStage(runner.CodexTurnWaiting)
			receiveUpdate(t, updates)()
			view.Frame()
			if !view.HasText(now) || !view.HasText(stop) || !view.HasText(a.text("switchNoRestartEffect")) {
				t.Fatalf("wait actions missing: %v", view.Texts())
			}
			label := stop
			if switchNow {
				label = now
			}
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if _, ok := view.AccessByRole(ui.RoleStatus, a.text("switchStoppingWait")); !ok || view.HasText(now) || view.HasText(stop) {
				t.Fatalf("stopping the wait is not shown: %v", view.Texts())
			}
			if switchNow {
				receiveUpdate(t, updates)()
				second := receiveSwitchRequest(t, requests)
				assertSwitchApplyArgs(t, second.Args, false, false)
				if second.Interrupt != nil || second.OnOperationStage != nil {
					t.Fatal("the switch without restart has no wait to steer")
				}
				receiveUpdate(t, updates)()
				view.Frame()
				if a.switchApplying || !appliedResult(view, a) {
					t.Fatalf("switch now did not apply: %v", view.Texts())
				}
				return
			}
			receiveUpdate(t, updates)()
			view.Frame()
			select {
			case request := <-requests:
				t.Fatalf("stop ran the CLI again: %q", request.Args)
			default:
			}
			if _, ok := view.AccessByRole(ui.RoleStatus, a.text("switchReason:codex_turn_wait_canceled")); !ok || !view.HasText(a.text("switchRetry")) ||
				view.HasText(a.text("switchWaitAlreadyEnded")) {
				t.Fatalf("the stopped switch is not offered again: %v", view.Texts())
			}
		})
	}
}

// A stop pressed as the CLI leaves its wait cannot stop the switch: the CLI
// ignores the interrupt and applies, and the result says why it completed.
func TestCodexTurnWaitStopAfterTheWaitEnded(t *testing.T) {
	requests := make(chan runner.ReadRequest, 1)
	updates := make(chan func(), 8)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		<-request.Interrupt
		return runner.ReadResult{Stdout: []byte(switchJSON(false, true))}, nil
	})
	a.Reader = nil
	a.Publish = func(fn func()) { updates <- fn }
	a.setSwitchRestart(true)
	target, _ := a.switchTarget()
	a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Preview: true}
	a.applySwitch()
	request := receiveSwitchRequest(t, requests)
	view := ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 700)
	request.OnOperationStage(runner.CodexTurnWaiting)
	receiveUpdate(t, updates)()
	view.Frame()
	if err := view.Click(a.text("switchStopWait")); err != nil {
		t.Fatal(err)
	}
	receiveUpdate(t, updates)()
	view.Frame()
	if !appliedResult(view, a) || !view.HasText(a.text("switchWaitAlreadyEnded")) {
		t.Fatalf("a late stop is not explained: %v", view.Texts())
	}
}

// The CLI waits only before its turn check, so a wait reported after the check
// offers no action.
func TestCodexTurnWaitActionsEndAtTheCheck(t *testing.T) {
	requests := make(chan runner.ReadRequest, 1)
	updates := make(chan func(), 8)
	release := make(chan struct{})
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		<-release
		return runner.ReadResult{Stdout: []byte(switchJSON(false, true))}, nil
	})
	a.Reader = nil
	a.Publish = func(fn func()) { updates <- fn }
	a.setSwitchRestart(true)
	target, _ := a.switchTarget()
	a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Preview: true}
	a.applySwitch()
	request := receiveSwitchRequest(t, requests)
	view := ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 700)
	for _, stage := range []runner.OperationStage{runner.CodexTurnWaiting, runner.CodexTurnChecked, runner.CodexTurnWaiting} {
		request.OnOperationStage(stage)
		receiveUpdate(t, updates)()
	}
	view.Frame()
	if view.HasText(a.text("switchNowWithoutRestart")) || view.HasText(a.text("switchStopWait")) {
		t.Fatalf("wait actions offered after the check: %v", view.Texts())
	}
	close(release)
	receiveUpdate(t, updates)()
}
