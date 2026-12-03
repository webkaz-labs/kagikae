package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func savedAuthApp(t *testing.T, run runner.ReadRun) (*App, chan func()) {
	t.Helper()
	a := testApp()
	binary := filepath.Join(t.TempDir(), "kae")
	reader, err := NewReader(binary, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		deadline, bounded := ctx.Deadline()
		if req.Binary != binary || req.Dir != filepath.Dir(binary) || !slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) ||
			!bounded || time.Until(deadline) > 20*time.Second {
			t.Errorf("unexpected saved account request: %+v; deadline present=%t %v", req, bounded, deadline)
		}
		return run(ctx, req)
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Reader, a.Collector = reader, &Collector{localOnly: true}
	a.cliIntent, a.live, a.collectionState = true, true, "collecting"
	a.Accounts = a.Accounts[:2]
	updates := make(chan func(), 8)
	a.Publish = func(fn func()) { updates <- fn }
	t.Cleanup(a.cancelSavedAuthCheck)
	return a, updates
}

func scrollToDetailItem(t *testing.T, a *App, view *ui.Tester, label string) ui.AccessInfo {
	t.Helper()
	viewport, ok := view.AccessByRole(ui.RoleScroll, a.text("details"))
	item, found := view.Find(label)
	if !ok || viewport.Bounds.H <= 0 || !found {
		t.Fatalf("missing drawer or control %q", label)
	}
	x := viewport.Bounds.X + viewport.Bounds.W/2
	y := viewport.Bounds.Y + viewport.Bounds.H/2
	view.Scroll(x, y, 0, item.Y+item.H/2-y)
	view.Frame()
	target, ok := view.Access(label)
	if !ok || target.Offscreen {
		t.Fatalf("drawer did not scroll to %q: %+v", label, target)
	}
	return target
}

func openAccountReadingDetails(t *testing.T, a *App, view *ui.Tester) {
	t.Helper()
	label := a.text("accountReadingDetails")
	scrollToDetailItem(t, a, view, label)
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	view.Advance(time.Second)
}

func TestExplicitSavedAuthKeepsUsageAndCurrentWarningsIndependent(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprintf("ja=%t", japanese), func(t *testing.T) {
			var calls atomic.Int32
			a, updates := savedAuthApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				calls.Add(1)
				raw := strings.NewReplacer(
					`"used_percent":16`, `"used_percent":99`,
					`"credential":"ok","relogin_by":"2020-01-01T00:00:00Z"`, `"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`,
				).Replace(accountJSON)
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			a.Japanese = japanese
			a.Manage = func() { t.Fatal("saved auth opened a mutation route") }
			a.Accounts[0].Credential = ""
			a.Accounts[0].ReloginBy = time.Time{}
			a.Accounts[0].Active = false
			a.Accounts[0].GlobalMode = "unknown"
			a.accountObservedAt = testNow.Add(-time.Hour)
			view := ui.NewTesterWith(a.View, 360, 640, ui.TesterOptions{Dark: japanese, Preferences: ui.Preferences{TextScale: 1.25}})
			action := a.text("savedAuthAction")
			if view.HasText(action) {
				t.Fatal("account list offered the detail action")
			}
			if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil {
				t.Fatal(err)
			}
			button := scrollToDetailItem(t, a, view, action)
			if button.Description != a.text("savedAuthHelp") || calls.Load() != 0 || a.savedAuth != nil {
				t.Fatalf("detail did not provide scope help or made an automatic read: %+v", button)
			}
			view.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
			view.Advance(time.Second)
			if !view.HasText(a.text("savedAuthHelp")) || calls.Load() != 0 {
				t.Fatal("hover did not expose scope help without a read")
			}
			writeTestPNG(t, os.Getenv("KAE_SAVED_AUTH_RENDER_DIR"), fmt.Sprintf("help-360-ja%t", japanese), view.Image())
			view.Move(1, 1)
			view.Advance(time.Second)
			before := accountDisclosure(t, view, "claude / main")
			writeTestPNG(t, os.Getenv("KAE_SAVED_AUTH_RENDER_DIR"), fmt.Sprintf("before-360-ja%t", japanese), view.Image())
			if !japanese {
				for i := 0; i < 30 && !view.Focused(action); i++ {
					view.Key(0, ui.KeyTab)
				}
				if !view.Focused(action) {
					t.Fatal("keyboard focus did not reach the expiry check")
				}
				view.Key(0, ui.KeyEnter)
			} else if err := view.Click(action); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			view.Frame()
			after := accountDisclosure(t, view, "claude / main")
			row := a.Accounts[0]
			if calls.Load() != 1 || before.Name != after.Name || before.Description != after.Description || row.Credential != "" || row.Active ||
				row.GlobalMode != "unknown" || row.Usage.Windows[0].Used != 16 || a.canOpenReloginGuide(row) ||
				!a.accountObservedAt.Equal(testNow.Add(-time.Hour)) || len(a.Accounts) != 2 {
				t.Fatalf("whole listing changed the overview: %+v", row)
			}
			for _, want := range []string{
				a.text("savedAuthResult") + ": " + a.text("authExpiring"),
				a.text("savedAuthDeadline") + ": " + time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04:05 -07:00"),
				a.text("authCheckedAt") + ": " + testNow.Local().Format("2006-01-02 15:04:05 -07:00"),
			} {
				if !view.HasText(want) {
					t.Fatalf("historical detail missing %q from %q", want, view.Texts())
				}
			}
			for _, unwanted := range []string{"99%", "private ignored", a.text("authStale"), a.text("authSnapshot") + ": " + a.text("authUnknown")} {
				if view.HasText(unwanted) {
					t.Fatal("unselected or non-credential listing data was shown", unwanted)
				}
			}
			if _, ok := view.AccessByRole(ui.RoleStatus, a.text("savedAuthResult")+": "+a.text("authExpiring")); !ok {
				t.Fatal("expiry result is missing from the status announcement")
			}
			writeTestPNG(t, os.Getenv("KAE_SAVED_AUTH_RENDER_DIR"), fmt.Sprintf("after-360-ja%t", japanese), view.Image())
			view.Key(0, ui.KeyEscape)
			if a.savedAuth != nil || view.HasText(action) || view.HasText(a.text("savedAuthResult")) {
				t.Fatal("detail close retained explicit result")
			}
			if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil || a.savedAuth != nil || calls.Load() != 1 {
				t.Fatalf("reopening detail ran a read: %v", err)
			}
		})
	}
}

func TestExplicitSavedAuthEndsWhenWindowBecomesHidden(t *testing.T) {
	started := make(chan context.Context, 1)
	a, updates := savedAuthApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		started <- ctx
		<-ctx.Done()
		return runner.ReadResult{}, ctx.Err()
	})
	a.openDetail("claude/main")
	view := ui.NewTester(a.View, 450, 640)
	a.checkSavedAuth(a.selected)
	select {
	case ctx := <-started:
		view.SetWindowHidden(true)
		if a.savedAuth != nil || ctx.Err() != context.Canceled {
			t.Fatal("hidden window retained the saved credential check")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("explicit read did not start")
	}
	receiveUpdate(t, updates)()
	view.SetWindowHidden(false)
	if !view.HasText(a.text("savedAuthAction")) || a.savedAuth != nil {
		t.Fatal("showing the window did not offer a fresh check")
	}
}

func TestExplicitSavedAuthUnavailableAndFailure(t *testing.T) {
	for _, tc := range []struct {
		name, raw, label string
		exitCode         int
		checked          bool
	}{
		{"unknown classification", `{"schema_version":1,"accounts":[{"tool":"claude","account":"main"}]}`, "Credential status unknown", 0, true},
		{"missing account", `{"schema_version":1,"accounts":[{"tool":"claude","account":"side","credential":"stale"}]}`, "Account unavailable in this read", 0, true},
		{"read failure", "CANARY", "Could not read saved accounts", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, updates := savedAuthApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{ExitCode: tc.exitCode, Stdout: []byte(tc.raw)}, nil
			})
			a.openDetail("claude/main")
			view := ui.NewTester(a.View, 360, 640)
			action := a.text("savedAuthAction")
			scrollToDetailItem(t, a, view, action)
			if err := view.Click(action); err != nil {
				t.Fatal(err)
			}
			if a.savedAuth == nil || a.savedAuth.status != "savedAuthChecking" {
				t.Fatal("loading state was skipped")
			}
			receiveUpdate(t, updates)()
			view.Frame()
			if !view.HasText("Saved auth check: "+tc.label) || view.HasText("CANARY") ||
				view.HasText(a.text("authCheckedAt")+": "+testNow.Local().Format("2006-01-02 15:04:05 -07:00")) != tc.checked ||
				!a.savedAuth.reloginBy.IsZero() {
				t.Fatal("incorrect or unsafe saved read state", view.Texts())
			}
		})
	}
}

func TestExplicitSavedAuthCancelsStaleDetailReads(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*App)
	}{
		{"back", (*App).back},
		{"hide", (*App).HideOverview},
		{"close", (*App).CloseOverview},
		{"other account", func(a *App) { a.openDetail("claude/side") }},
		{"selected row removed", func(a *App) { a.Accounts = a.Accounts[1:]; a.reconcile() }},
		{"source replacement", func(a *App) { a.ConfigureOverview(nil) }},
		{"demo", func(a *App) { a.refresh(false) }},
		{"outlook route", (*App).toggleForecast},
		{"switch operation route", func(a *App) { a.switchResult = &switchOutcome{}; a.showQuickSwitchOperation() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan context.Context, 1)
			a, updates := savedAuthApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
				started <- ctx
				<-ctx.Done()
				return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
			})
			a.openDetail("claude/main")
			a.checkSavedAuth(a.selected)
			select {
			case ctx := <-started:
				tc.change(a)
				if ctx.Err() != context.Canceled {
					t.Fatal("request still active after leaving the check context")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("explicit read did not start")
			}
			receiveUpdate(t, updates)()
			if a.savedAuth != nil {
				t.Fatal("late response restored disposed state")
			}
		})
	}
}

func TestExplicitSavedAuthRecheckRejectsOldPublicationAndSurvivesPeriodicWatch(t *testing.T) {
	var calls atomic.Int32
	a, updates := savedAuthApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		if calls.Add(1) == 1 {
			return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
		}
		return runner.ReadResult{Stdout: []byte(strings.Replace(accountJSON, `"credential":"ok"`, `"credential":"expiring"`, 1))}, nil
	})
	a.openDetail("claude/main")
	a.checkSavedAuth(a.selected)
	old := receiveUpdate(t, updates)
	a.checkSavedAuth(a.selected)
	current := receiveUpdate(t, updates)
	snapshot, err := decodeQuota([]byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:01:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"main","state":"unavailable","forecasts":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	a.applyQuota(snapshot)
	current()
	old()
	if a.savedAuth == nil || a.savedAuth.credential != "expiring" || a.Accounts[0].Credential != "" || a.Accounts[0].Usage != nil || a.selected != "claude/main" {
		t.Fatal("periodic snapshot or late result changed explicit result or overview scope")
	}
}
