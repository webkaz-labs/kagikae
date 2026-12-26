package overview

import (
	"context"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestProjectPinInvalidationReturnsFocusedPlanActionToRead(t *testing.T) {
	for _, tc := range []struct {
		name           string
		focusProject   bool
		focusClose     bool
		collectionBusy bool
		manualRefresh  bool
	}{
		{name: "focused Apply"},
		{name: "focused Close", focusClose: true},
		{name: "manual overview refresh", manualRefresh: true},
		{name: "read disabled", collectionBusy: true},
		{name: "focused project field", focusProject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, updates := setupPinPreviewApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if req.Args[0] == "ls" {
					return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
				}
				raw := strings.Replace(pinPreviewFixture, `"ok":true`, `"ok":true,"review_digest":"`+pinApplyFixtureDigest+`"`, 1)
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			a.Switcher, _ = NewSwitcher("/fixture/bin/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("an inventory update must never Apply")
				return runner.ReadResult{}, runner.ErrSwitch
			})
			a.selectPinAccount("claude / side")
			a.readPinPreview()
			receiveUpdate(t, updates)()
			tt := ui.NewTester(a.ManagementView, 560, 850)
			apply := a.text("pinApplyAction")
			action := apply
			if tc.focusClose {
				action = a.text("pinPreviewClose")
			}
			for i := 0; i < 20 && !tt.Focused(action); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(action) {
				t.Fatalf("test could not reach %q", action)
			}
			want := a.text("refreshProject")
			if tc.focusProject {
				a.managementFocusTarget = "project"
				tt.Frame()
			}
			a.collectionBusy = tc.collectionBusy
			if tc.focusProject || tc.collectionBusy {
				want = a.text("project")
			}
			if tc.manualRefresh {
				a.refresh(true)
				completion := receiveUpdate(t, updates)
				tt.Frame()
				if !tt.Focused(apply) {
					t.Fatal("Apply lost focus before the overview refresh completed")
				}
				completion()
			} else {
				a.replaceOverview(slices.Delete(slices.Clone(a.Accounts), 1, 2))
			}
			tt.Frame()
			if a.failed || a.pinPreview != nil || tt.HasText(apply) || !tt.Focused(want) {
				t.Fatalf("invalidation did not preserve the correct keyboard destination %q", want)
			}
		})
	}
}

func TestProjectPinEscapeDismissesReviewWhileActionHelpIsShowing(t *testing.T) {
	for _, focus := range []struct {
		name string
		keys []ui.Modifiers
	}{
		{"pinPreviewAction", []ui.Modifiers{0, ui.Shift}},
		{"pinApplyAction", []ui.Modifiers{0, 0}},
	} {
		t.Run(focus.name, func(t *testing.T) {
			a, updates := setupPinPreviewApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				raw := strings.Replace(pinPreviewFixture, `"ok":true`, `"ok":true,"review_digest":"`+pinApplyFixtureDigest+`"`, 1)
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			a.Switcher, _ = NewSwitcher("/fixture/bin/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("dismissing the review attempted a write")
				return runner.ReadResult{}, runner.ErrSwitch
			})
			const selected = "claude / side"
			a.selectPinAccount(selected)
			a.readPinPreview()
			receiveUpdate(t, updates)()
			view := ui.NewTester(a.ManagementView, 560, 850)
			a.managementFocusTarget = pinPreviewFocus
			view.Frame()
			for _, mods := range focus.keys {
				view.Key(mods, ui.KeyTab)
			}
			if !view.Focused(a.text(focus.name)) {
				t.Fatal("test did not focus the review action")
			}
			view.Key(0, ui.KeyEscape)
			if a.pinPreview != nil || a.pinAccount != selected || !view.Focused(a.text("pinPreviewAction")) {
				t.Fatal("Escape did not dismiss the review and restore Preview without losing the target")
			}
		})
	}
}

func TestProjectPinAppliesFromReviewedKeyboardAction(t *testing.T) {
	digest := strings.Repeat("a", 64)
	reads := make(chan runner.ReadRequest, 2)
	writes := make(chan runner.ReadRequest, 2)
	a, updates := setupPinPreviewApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		reads <- request
		raw := strings.Replace(pinPreviewFixture, `"ok":true`, `"ok":true,"review_digest":"`+digest+`"`, 1)
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	switcher, err := NewSwitcher("/fixture/bin/kae", func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		writes <- request
		<-release
		if err := ctx.Err(); err != nil {
			return runner.ReadResult{}, err
		}
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true,"outcome":"applied","directory":"/fixture/main-app","tool":"claude","account":"side","mode":"isolated","binding":{"profile":"side","mode":"isolated","accounts":{"claude":"side","codex":"main"}}}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Switcher = switcher
	a.managementSettingsReading = &managementResult{KaeState: "available"}
	tt := ui.NewTester(a.ManagementView, 560, 850)
	apply := a.text("pinApplyAction")
	a.selectPinAccount("claude / side")
	a.applyProjectPin()
	if !a.CanQuit() || len(writes) != 0 {
		t.Fatal("unreviewed apply started a mutation")
	}
	preview := a.text("pinPreviewAction")
	for i := 0; i < 20 && !tt.Focused(preview); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(preview) {
		t.Fatal("preview action is not keyboard reachable")
	}
	tt.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	tt.Frame()
	if len(reads) != 1 || len(writes) != 0 || !tt.Focused(preview) {
		t.Fatal("read-only preview did not retain keyboard focus")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("pinPreviewClose")) {
		t.Fatal("Tab from Preview did not reach its close action")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(apply) {
		t.Fatal("Tab from the close action did not reach Apply")
	}
	target, ok := tt.AccessByRole(ui.RoleButton, apply)
	if !ok || target.Description != "/fixture/main-app · claude. Change account from main to side. Isolated mode" {
		t.Fatalf("the focused Apply action did not describe the reviewed project and account change: %+v", target)
	}
	globalPreview, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.quickSwitchTarget = &switchTarget{Tool: "claude", Account: "side"}
	a.switchCancel, a.switchPreviewing = cancel, true
	tt.Key(0, ui.KeySpace)
	var request runner.ReadRequest
	select {
	case request = <-writes:
	case <-time.After(2 * time.Second):
		t.Fatal("apply did not invoke the writer")
	}
	if request.Dir != a.Project || request.Binary != "/fixture/bin/kae" || request.CaptureQuotaHandoff ||
		!slices.Equal(request.Args, []string{"pin", "--json", "--expect-plan", digest, "claude", "side"}) {
		t.Fatalf("unexpected request: %#v", request)
	}
	if a.CanQuit() || a.management != nil || a.managementSettingsReading != nil || a.pinPreview != nil || globalPreview.Err() == nil || a.switchPreviewing {
		t.Fatal("mutation did not consume its preview and invalidate stale bindings")
	}
	tt.UseScreenReader()
	tt.Frame()
	tt.Announcements()
	a.HideManagement()
	a.readManagement()
	a.applyProjectPin()
	a.startQuickSwitch("claude/side")
	a.SetManagementAccount("claude/side")
	a.previewSwitch()
	if !a.mutationRunning() || a.quickSwitchOpen || a.switchPreviewing || len(reads) != 1 || len(writes) != 0 {
		t.Fatal("hiding, a competing read, or repeated activation disturbed the running mutation")
	}
	close(release)
	receiveUpdate(t, updates)()
	tt.Frame()
	if !a.CanQuit() || !tt.HasText(a.text("pinApplied")) {
		t.Fatal("validated result was lost on hide")
	}
	want := a.text("pinApplied") + " claude / side · " + a.text("bindingMode:isolated")
	if got := tt.Announcements(); !slices.Equal(got, []string{want}) {
		t.Fatalf("announced %q, want result and target together: %q", got, want)
	}
	tt.Frame()
	if got := tt.Announcements(); len(got) != 0 {
		t.Fatalf("unchanged result was announced again: %q", got)
	}
	a.pinResults["/fixture/side-project"] = &projectPinOperation{
		target:  pinPreviewTarget{directory: "/fixture/side-project", tool: "claude", account: "main", mode: "isolated"},
		outcome: pinApplyOutcome{State: pinRefused},
	}
	a.setProject("/fixture/side-project")
	tt.Frame()
	if tt.HasText(a.text("pinApplied")) || !tt.HasText(a.text("pinRefused")) {
		t.Fatal("the other project did not show only its own result")
	}
	if got := tt.Announcements(); len(got) != 0 {
		t.Fatalf("the other project's previous result was announced as new: %q", got)
	}
	// Only a bind of claude can wait for a conversation.
	a.pinResults["/fixture/side-project"] = &projectPinOperation{
		target:  pinPreviewTarget{directory: "/fixture/side-project", tool: "codex", account: "main", mode: "isolated"},
		outcome: pinApplyOutcome{State: pinRefused, Busy: true},
	}
	tt.Frame()
	if !tt.HasText(a.text("pinRefusedBusy")) {
		t.Fatal("a busy codex bind did not name the other kae alone")
	}
}

func TestProjectPinAnnouncesCompletionWithoutARunningFrame(t *testing.T) {
	for _, tc := range []struct {
		label  string
		result runner.ReadResult
	}{
		{"pinApplied", runner.ReadResult{Stdout: []byte(pinAppliedFixture)}},
		{"pinRefused", runner.ReadResult{ExitCode: 10, Stdout: []byte(pinRefusedFixture)}},
		{"pinRefusedClaudeBusy", runner.ReadResult{ExitCode: 4, Stdout: []byte(strings.Replace(pinRefusedFixture, "unsafe_refused", "lock_busy", 1))}},
		{"pinIndeterminate", runner.ReadResult{ExitCode: -1}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			a, updates := setupPinPreviewApp(t, func(_ context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
				raw := strings.Replace(pinPreviewFixture, `"ok":true`, `"ok":true,"review_digest":"`+pinApplyFixtureDigest+`"`, 1)
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			switcher, err := NewSwitcher("/fixture/bin/kae", func(_ context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
				return tc.result, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.Switcher = switcher
			a.selectPinAccount("claude / side")
			a.readPinPreview()
			receiveUpdate(t, updates)()
			tt := ui.NewTester(a.ManagementView, 560, 850)
			tt.UseScreenReader()
			if !a.applyProjectPin() {
				t.Fatal("reviewed apply did not start")
			}
			receiveUpdate(t, updates)()
			tt.Frame()
			want := a.text(tc.label) + " claude / side · " + a.text("bindingMode:isolated")
			if got := tt.Announcements(); !slices.Equal(got, []string{want}) {
				t.Fatalf("announced %q, want one completion without a running frame: %q", got, want)
			}
		})
	}
}

func TestProjectPinRereadComparesBinding(t *testing.T) {
	const exact = `{"directory":"/fixture/main-app","mode":"isolated","profile":"main","accounts":{"claude":"side","codex":"main"}}`
	for _, tc := range []struct {
		name, row, want string
		partial         bool
		state           string
	}{
		{"matches", exact, "pinRereadMatches", false, pinApplied},
		{"partial exact", exact, "pinRereadMatches", true, pinApplied},
		{"account differs", strings.Replace(exact, `"claude":"side"`, `"claude":"main"`, 1), "pinRereadDiffers", false, pinApplied},
		{"tool missing", strings.Replace(exact, `"claude":"side",`, "", 1), "pinRereadDiffers", false, pinApplied},
		{"mode differs", strings.Replace(exact, "isolated", "shared", 1), "pinRereadDiffers", false, pinApplied},
		{"other directory", strings.Replace(exact, "main-app", "side-project", 1), "pinRereadDiffers", false, pinApplied},
		{"absent", "", "pinRereadDiffers", false, pinApplied},
		{"partial absent", "", "pinApplied", true, pinApplied},
		{"ambiguous project", exact + "," + exact, "pinApplied", false, pinApplied},
		{"unavailable inventory", "{", "pinApplied", false, pinApplied},
		{"matches after uncertain Apply", exact, "pinRereadRequestedMatches", true, pinIndeterminate},
		{"mode differs after uncertain Apply", strings.Replace(exact, "isolated", "shared", 1), "pinRereadRequestedDiffers", false, pinIndeterminate},
		{"ambiguous after uncertain Apply", exact + "," + exact, "pinIndeterminate", false, pinIndeterminate},
		{"ambiguous after refused Apply", exact + "," + exact, "pinRefused", false, pinRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, updates := setupPinPreviewApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if slices.Equal(request.Args, []string{"ls", "pin", "--json"}) {
					return runner.ReadResult{Warning: tc.partial, Stdout: []byte(`{"schema_version":1,"bound_directories":[` + tc.row + `]}`)}, nil
				}
				return runner.ReadResult{}, runner.ErrRead
			})
			a.pinResults = map[string]*projectPinOperation{a.Project: {
				target:  pinPreviewTarget{directory: a.Project, tool: "claude", account: "side", mode: "isolated"},
				outcome: pinApplyOutcome{State: tc.state},
			}}
			view := ui.NewTester(a.ManagementView, 560, 850)
			view.UseScreenReader()
			if err := view.Click(a.text("pinReadBinding")); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			view.Frame()
			if !view.HasText(a.text(tc.want)) {
				t.Fatalf("missing %s", tc.want)
			}
			if tc.want == "pinApplied" || tc.want == "pinIndeterminate" || tc.want == "pinRefused" {
				if a.currentProjectPinOperation() == nil {
					t.Fatal("incomplete read consumed the receipt")
				}
				return
			}
			read, ok := view.AccessByRole(ui.RoleButton, a.text("refreshProject"))
			if !ok || !slices.Equal(read.DescribedBy, []string{a.text(tc.want)}) ||
				!slices.Contains(view.Announcements(), a.text(tc.want)) {
				t.Fatalf("missing readback on button or live region: %+v", read)
			}
			a.setProject("/fixture/side-project")
			view.Frame()
			if view.HasText(a.text(tc.want)) {
				t.Fatal("comparison remained on a different project")
			}
		})
	}
}

func TestProjectPinUnknownResultRequiresFreshInventory(t *testing.T) {
	writes := 0
	partial := true
	includeProject := false
	a, updates := setupPinPreviewApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if slices.Equal(request.Args, []string{"ls", "pin", "--json"}) {
			rows := `[]`
			if includeProject {
				rows = `[{"directory":"/fixture/main-app","mode":"isolated","profile":"main","accounts":{"claude":"main","codex":"main"}}]`
			}
			return runner.ReadResult{Warning: partial, Stdout: []byte(`{"schema_version":1,"bound_directories":` + rows + `}`)}, nil
		}
		return runner.ReadResult{}, runner.ErrRead
	})
	switcher, err := NewSwitcher("/fixture/bin/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		writes++
		return runner.ReadResult{ExitCode: -1}, runner.ErrSwitch
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Switcher = switcher
	a.selectPinAccount("claude / side")
	target, binding := a.selectedPinTarget()
	if binding == nil {
		t.Fatal("missing fixture binding")
	}
	plan, err := decodePinPreview([]byte(pinPreviewFixture), target, binding.Accounts)
	if err != nil {
		t.Fatal(err)
	}
	a.pinPreview = &projectPinPreview{target: target, accounts: binding.Accounts, result: plan}
	if a.canApplyProjectPin() {
		t.Fatal("preview from an older CLI may not be applied")
	}
	a.pinPreview.result.ReviewDigest = strings.Repeat("a", 64)
	a.applyProjectPin()
	receiveUpdate(t, updates)()
	tt := ui.NewTester(a.ManagementView, 560, 850)
	if !tt.HasText(a.text("pinIndeterminate")) || !tt.HasText(a.text("pinReadBinding")) || a.canApplyProjectPin() || a.management != nil || writes != 1 {
		t.Fatal("uncertain outcome did not require readback")
	}
	if read, ok := tt.AccessByRole(ui.RoleButton, a.text("pinReadBinding")); !ok ||
		!slices.Equal(read.DescribedBy, []string{a.text("pinIndeterminate")}) || !strings.Contains(read.Description, a.text("pinIndeterminate")) {
		t.Fatalf("Reread did not expose the uncertain outcome as its description: %+v", read)
	}
	a.readManagement()
	receiveUpdate(t, updates)()
	if targets, _ := a.pinTargets(); len(targets) != 0 || a.currentProjectPinOperation() == nil {
		t.Fatal("partial readback cleared the recovery requirement")
	}
	partial = false
	includeProject = true
	a.setProject("/fixture/side-project")
	a.readManagement()
	receiveUpdate(t, updates)()
	a.setProject("/fixture/main-app")
	if targets, _ := a.pinTargets(); len(targets) != 0 || a.currentProjectPinOperation() == nil {
		t.Fatal("readback for a different project cleared the recovery requirement")
	}
	partial = true
	a.readManagement()
	receiveUpdate(t, updates)()
	if targets, _ := a.pinTargets(); len(targets) != 1 || a.currentProjectPinOperation() != nil || a.canApplyProjectPin() || writes != 1 {
		t.Fatal("readback did not restore the exact project or allowed reuse of its plan")
	}
	tt.Frame()
	if !tt.HasText(a.text("pinRereadRequestedDiffers")) || tt.HasText(a.text("pinApplied")) {
		t.Fatal("the fresh observed binding was not distinguished from the uncertain write", tt.Texts())
	}
}

func TestProjectPinRefusalKeyboardRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		key                       ui.Key
		moveFocus, pointer, mixed bool
	}{
		{name: "recover with fresh Space", key: ui.KeySpace},
		{name: "recover with fresh Enter", key: ui.KeyEnter},
		{name: "recover with fresh Space after canceled pointer press", key: ui.KeySpace, mixed: true},
		{name: "leave focus on the project field", key: ui.KeySpace, moveFocus: true},
		{name: "click focused Apply without moving focus to Reread", pointer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, updates := setupPinPreviewApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if slices.Equal(request.Args, []string{"ls", "pin", "--json"}) {
					return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"bound_directories":[{"directory":"/fixture/main-app","mode":"isolated","profile":"main","accounts":{"claude":"main","codex":"main"}}]}`)}, nil
				}
				raw := strings.Replace(pinPreviewFixture, `"ok":true`, `"ok":true,"review_digest":"`+pinApplyFixtureDigest+`"`, 1)
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			switcher, err := NewSwitcher("/fixture/bin/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				<-release
				return runner.ReadResult{ExitCode: 1, Stdout: []byte(pinRefusedFixture)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.Switcher = switcher
			a.selectPinAccount("claude / side")
			var theme *ui.Theme
			tt := ui.NewTester(func(c *ui.Context) {
				a.ManagementView(c)
				theme = c.Theme()
			}, 560, 850)
			if err := tt.Click(a.text("pinPreviewAction")); err != nil {
				t.Fatal(err)
			}
			receiveUpdate(t, updates)()
			tt.Frame()
			for i := 0; i < 20 && !tt.Focused(a.text("pinApplyAction")); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(a.text("pinApplyAction")) {
				t.Fatal("Apply is not keyboard reachable")
			}
			if tc.mixed {
				tt.Key(ui.Shift, ui.KeyTab)
				r, ok := tt.Find(a.text("pinApplyAction"))
				if !ok {
					t.Fatal("could not locate Apply")
				}
				x, y := r.X+r.W/2, r.Y+r.H/2
				tt.Press(x, y)
				tt.CancelPress()
				if !tt.Focused(a.text("pinApplyAction")) || a.mutationRunning() {
					t.Fatal("canceling a pointer press must leave Apply focused and unapplied")
				}
			}
			if tc.pointer {
				if err := tt.Click(a.text("pinApplyAction")); err != nil {
					t.Fatal(err)
				}
			} else {
				tt.KeyDown(tc.key)
			}
			if !a.mutationRunning() {
				t.Fatal("Apply did not start")
			}
			if tc.moveFocus {
				for i := 0; i < 20 && !tt.Focused(a.text("project")); i++ {
					tt.Key(ui.Shift, ui.KeyTab)
				}
				if !tt.Focused(a.text("project")) {
					t.Fatal("project field is not keyboard reachable during Apply")
				}
				tt.KeyUp(tc.key)
			} else if !tc.pointer {
				tt.KeyRepeat(0, tc.key)
				if a.managementLoading {
					t.Fatal("held Apply key started a reread before Apply finished")
				}
			}
			close(release)
			receiveUpdate(t, updates)()
			tt.Frame()
			if !tt.HasText(a.text("pinRefused")) || a.managementLoading {
				t.Fatal("refusal should wait for explicit recovery")
			}
			read, ok := tt.AccessByRole(ui.RoleButton, a.text("pinReadBinding"))
			if !ok || !slices.Equal(read.DescribedBy, []string{a.text("pinRefused")}) || !strings.Contains(read.Description, a.text("pinRefused")) {
				t.Fatalf("Reread did not expose the refusal as its description: %+v", read)
			}
			if tc.mixed {
				if !read.Focused || read.Disabled {
					t.Fatalf("Reread should be focused and available after refusal: %+v", read)
				}
				// Sample the straight top edge, outside the button and clear of its tooltip.
				x, y := int(read.Bounds.X+read.Bounds.W/4), int(read.Bounds.Y-theme.FocusRingOffset-theme.FocusRingWidth/2)
				ring := color.RGBA{R: theme.Focus.R, G: theme.Focus.G, B: theme.Focus.B, A: theme.Focus.A}
				if got := tt.Image().RGBAAt(x, y); got != ring {
					t.Fatalf("mixed pointer/key Apply left no themed ring on Reread at (%d, %d): %v", x, y, got)
				}
			}
			if tc.moveFocus {
				if !tt.Focused(a.text("project")) {
					t.Fatal("refusal stole focus from the project field")
				}
				return
			}
			if tc.pointer {
				if tt.Focused(a.text("pinReadBinding")) {
					t.Fatal("clicking the focused Apply moved focus to Reread")
				}
				return
			}
			tt.KeyRepeat(0, tc.key)
			if a.managementLoading {
				t.Fatal("held Apply key started a reread after refusal")
			}
			tt.KeyUp(tc.key)
			if a.managementLoading {
				t.Fatal("releasing the held Apply key activated Reread after refusal")
			}
			tt.KeyDown(tc.key)
			if tc.key == ui.KeySpace {
				tt.KeyRepeat(0, tc.key)
				if a.managementLoading {
					t.Fatal("Space started rereading before release")
				}
				tt.KeyUp(tc.key)
			}
			if !a.managementLoading {
				t.Fatal("a fresh key did not activate Reread project binding after refusal")
			}
			receiveUpdate(t, updates)()
			tt.Frame()
			if !tt.HasText(a.text("pinPreviewTarget")) || tt.HasText(a.text("pinRefused")) {
				t.Fatal("reread did not restore the project picker")
			}
			if ordinary, ok := tt.AccessByRole(ui.RoleButton, a.text("refreshProject")); !ok || strings.Contains(ordinary.Description, a.text("pinRefused")) {
				t.Fatal("ordinary read kept the previous refusal description")
			}
			if tc.key == ui.KeyEnter {
				tt.KeyRepeat(0, tc.key)
				if a.managementLoading {
					t.Fatal("held Reread key started a second read after recovery")
				}
				tt.KeyUp(tc.key)
			}
		})
	}
}
