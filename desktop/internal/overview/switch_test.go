package overview

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// Matches switchReport/switchResult in the CLI; warning text is never projected.
const switchReportJSON = `{"schema_version":1,"ok":true,"dry_run":true,"profile":null,"results":[{"tool":"codex","account":"side","driver":"codex-auth-json","applied":false,"actions":[{"kind":"file","target":"~/.codex/auth.json"}],"warnings":[],"residents":[{"kind":"daemon","observed":"differs","outcome":"opted_out"},{"kind":"session","observed":"unknown","outcome":"warned"}]}]}`

func switchJSON(preview, restart bool) string {
	return switchToolJSON("codex", preview, restart)
}

func switchToolJSON(tool string, preview, restart bool) string {
	raw := switchReportJSON
	if tool == "claude" {
		raw = `{"schema_version":1,"ok":true,"dry_run":true,"profile":null,"results":[{"tool":"claude","account":"side","driver":"claude-file-patch","applied":false,"actions":[],"warnings":[],"residents":[]}]}`
	}
	if restart {
		outcome := "planned"
		if !preview {
			outcome = "restarted"
		}
		raw = strings.Replace(raw, `"opted_out"`, `"`+outcome+`"`, 1)
	}
	if preview || !restart {
		raw = strings.Replace(raw, `"observed":"differs"`, `"observed":"present"`, 1)
	}
	if preview {
		return raw
	}
	return strings.ReplaceAll(strings.ReplaceAll(raw, `"dry_run":true`, `"dry_run":false`), `"applied":false`, `"applied":true`)
}

func switchApp(t *testing.T, run runner.SwitchRun) *App {
	t.Helper()
	a := testApp()
	a.live = true
	a.managementCLI = true
	setFixtureSwitchSelection(a.Accounts, "claude", "", switchShared)
	setFixtureSwitchSelection(a.Accounts, "codex", "", switchShared)
	a.ManagementAccount = "codex/side"
	a.SessionTool = "codex"
	var err error
	a.Switcher, err = NewSwitcher(filepath.Join(t.TempDir(), "kae"), run)
	if err != nil {
		t.Fatal(err)
	}
	a.Reader, _ = NewReader(a.Switcher.binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("switch fetched read-only data automatically")
		return runner.ReadResult{}, errRead
	})
	return a
}

func TestSwitchFixedContract(t *testing.T) {
	for _, name := range []string{"-", "--", "--config", "--yes"} {
		t.Run("refuse flag-like account "+name, func(t *testing.T) {
			calls := 0
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
			})
			for _, preview := range []bool{false, true} {
				for _, restart := range []bool{false, true} {
					result := a.Switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: name, Restart: restart}, preview)
					if calls != 0 || result.Confirmed || result.Applied {
						t.Fatal("flag-like account reached runner", name, preview, restart, calls)
					}
				}
			}
		})
	}

	for _, restart := range []bool{false, true} {
		for _, preview := range []bool{false, true} {
			root := t.TempDir()
			binary := filepath.Join(root, "kae")
			switcher, _ := NewSwitcher(binary, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				want := []string{"use", "-s", "--json"}
				if preview {
					want = append(want, "--dry-run")
				}
				if restart {
					want = append(want, "--yes")
				} else {
					want = append(want, "--no-restart")
				}
				want = append(want, "codex", "side")
				if request.Binary != binary || request.Dir != root || !reflect.DeepEqual(request.Args, want) {
					t.Fatalf("unexpected request %+v", request)
				}
				return runner.ReadResult{Stdout: []byte(switchJSON(preview, restart))}, nil
			})
			got := switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: "side", Restart: restart}, preview)
			if !got.Confirmed || got.Applied == preview {
				t.Fatal("valid report rejected", got)
			}
			expected := "opted_out"
			if restart {
				expected = "restarted"
				if preview {
					expected = "planned"
				}
			}
			if len(got.Residents) != 2 || got.Residents[0].Outcome != expected {
				t.Fatal("fixture policy and argv disagree", got.Residents)
			}
		}
	}
	for _, test := range []struct {
		name, raw string
		code      int
		runErr    error
		confirmed bool
		errorCode string
	}{
		{name: "valid", raw: switchReportJSON, confirmed: true},
		{name: "warning", raw: strings.Replace(switchReportJSON, `"warnings":[]`, `"warnings":["private token diagnostic"]`, 1), confirmed: true},
		{name: "unknown driver", raw: strings.Replace(switchReportJSON, `"codex-auth-json"`, `"unknown-driver"`, 1)},
		{name: "unknown enum", raw: strings.Replace(switchReportJSON, `"opted_out"`, `"private diagnostic"`, 1)},
		{name: "wrong account", raw: strings.Replace(switchReportJSON, `"account":"side"`, `"account":"main"`, 1)},
		{name: "missing applied", raw: strings.Replace(switchReportJSON, `"applied":false,`, "", 1)},
		{name: "missing residents", raw: strings.Replace(switchReportJSON, `"residents":[`, `"unknown":[`, 1)},
		{name: "wrong phase", raw: switchJSON(false, false)},
		{name: "nonzero after changes", code: 10, raw: `{"schema_version":1,"ok":false,"error_code":"unsafe_refused","message":"private credential diagnostic"}`, errorCode: "unsafe_refused"},
		{name: "lock busy", code: 4, raw: `{"schema_version":1,"ok":false,"error_code":"lock_busy","message":"CANARY/private/credential"}`, errorCode: "lock_busy"},
		{name: "not found", code: 7, raw: `{"schema_version":1,"ok":false,"error_code":"not_found","message":"CANARY/private/credential"}`, errorCode: "not_found"},
		{name: "unknown error", code: 1, raw: `{"schema_version":1,"ok":false,"error_code":"CANARY/private/credential","message":"CANARY/private/credential"}`},
		{name: "exit mismatch", code: 10, raw: switchReportJSON},
		{name: "malformed", raw: "private credential diagnostic"},
		{name: "oversize", raw: strings.Repeat("x", 1<<20+1)},
		{name: "transport", raw: switchReportJSON, runErr: errors.New("private diagnostic")},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(test.raw), ExitCode: test.code}, test.runErr
			})
			got := a.Switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: "side"}, true)
			if got.Confirmed != test.confirmed || got.ErrorCode != test.errorCode {
				t.Fatalf("unexpected projection %+v", got)
			}
			if test.name == "warning" && !got.Warning {
				t.Fatal("warnings lost")
			}
			if !got.Confirmed && (got.Applied || got.Actions != nil || got.Residents != nil) {
				t.Fatal("invalid result trusted")
			}
			a.switchPlan = &got
			if !got.Confirmed {
				a.switchResult = &got
			}
			a.setManagementSection(managementAccount)
			tt := ui.NewTester(a.ManagementView, 820, 900)
			if !got.Confirmed && !tt.HasText(a.text("switchUnknown")) {
				t.Fatal("unconfirmed operation was described as unchanged")
			}
			if tt.HasText("CANARY/private/credential") || tt.HasText("private credential diagnostic") || tt.HasText("private token diagnostic") || tt.HasText("private diagnostic") {
				t.Fatal("raw diagnostic displayed")
			}
		})
	}
}

// The detail states unverified adoption once, merged with the unobserved session check.
func assertSessionAdoptionStatedOnce(t *testing.T, a *App, texts []string) {
	t.Helper()
	count := func(text string) int {
		n := 0
		for _, got := range texts {
			if got == text {
				n++
			}
		}
		return n
	}
	row := a.text("residentKind:session") + ": " + a.text("residentOutcome:warned")
	if count(a.text("switchSessionAdoptionCheck")) != 1 || count(a.text("switchSessionAdoptionUnverified")) != 0 ||
		count(row) != 0 || count(a.text("residentObserved:unknown")) != 0 {
		t.Fatalf("session adoption repeated or session guidance lost: %q", texts)
	}
}

// appliedResult reports the short applied status whose help starts with the CLI report.
func appliedResult(tt *ui.Tester, a *App) bool {
	node, ok := tt.AccessByRole(ui.RoleStatus, a.text("switchAppliedResult"))
	return ok && strings.HasPrefix(node.Description, a.text("quickSwitchApplied")+testSeparator(a.Japanese))
}

// appliedContext reports a visible scope whose requested policy is only in the status help.
func appliedContext(tt *ui.Tester, a *App, scope, policy string) bool {
	node, ok := tt.Access(scope)
	status, found := tt.AccessByRole(ui.RoleStatus, a.text("switchAppliedResult"))
	return ok && found && !node.Focusable && node.Description == "" && !tt.HasText(scope+testSeparator(a.Japanese)+policy) &&
		status.Description == a.text("quickSwitchApplied")+testSeparator(a.Japanese)+policy
}

// tabStops returns the focused nodes met by n Tab presses.
func tabStops(tt *ui.Tester, n int) []ui.AccessInfo {
	var stops []ui.AccessInfo
	for range n {
		tt.Key(0, ui.KeyTab)
		for _, node := range tt.AccessAll() {
			if node.Focused {
				stops = append(stops, node)
			}
		}
	}
	return stops
}

func TestSwitchResultKeepsObservedOpenSessionGuidance(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		a.switchResult = &switchOutcome{
			Target:    switchTarget{Tool: "codex", Account: "side"},
			Confirmed: true, Applied: true, SessionAdoption: "unverified",
			Residents: []switchResident{{Kind: "session", Outcome: "warned", Observed: "present"}},
		}
		tt := ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 320)
		row := a.text("residentKind:session") + ": " + a.text("residentOutcome:warned")
		if !tt.HasText(a.text("switchSessionAdoptionUnverified")) || tt.HasText(a.text("switchSessionAdoptionCheck")) ||
			!tt.HasText(row) || !tt.HasText(a.text("residentObserved:present")) {
			t.Fatalf("a distinct session observation was merged away: %q", tt.Texts())
		}
	}
}

func TestSharedSwitchSeparatesOpenSessionAdoption(t *testing.T) {
	for _, tc := range []struct {
		name, tool, field string
		preview, notice   bool
	}{
		{"applied captured default", "claude", `,"session_adoption":"unverified"`, false, true},
		{"older CLI", "claude", "", false, false},
		{"preview cannot claim adoption", "claude", `,"session_adoption":"unverified"`, true, false},
		{"applied Codex default", "codex", `,"session_adoption":"unverified"`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(switchToolJSON(tc.tool, tc.preview, false), `,"actions":`, tc.field+`,"actions":`, 1)
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			result := a.Switcher.execute(t.Context(), switchTarget{Tool: tc.tool, Account: "side"}, tc.preview)
			if !result.Confirmed || result.Applied == tc.preview || (result.SessionAdoption == "unverified") != tc.notice {
				t.Fatalf("wrong default or session status: %+v", result)
			}
			if tc.preview {
				return
			}
			a.switchResult = &result
			notice := a.text("switchSessionAdoptionUnverified")
			tt := ui.NewTester(a.quickSwitchStatus, 450, 320)
			status, found := tt.Access(a.text("quickSwitchViewResult"))
			if !found || !strings.Contains(status.Description, a.text("quickSwitchApplied")) ||
				strings.Contains(status.Description, notice) || tt.HasText(notice) {
				t.Fatalf("wrong overview switch report: %+v", status)
			}
			if tc.tool == "codex" && !strings.Contains(status.Description, a.text("quickSwitchNoRestart")) {
				t.Fatal("the session notice hid the Codex restart outcome")
			}
			if tc.notice {
				withNotice := slices.Clone(tt.Image().Pix)
				result.SessionAdoption = ""
				tt.Frame()
				if !slices.Equal(withNotice, tt.Image().Pix) {
					t.Fatal("the session notice changed the visible overview")
				}
				result.SessionAdoption = "unverified"
			}
			detail := ui.NewTester(func(c *ui.Context) { a.switchOperation(c, false, nil) }, 450, 320)
			adoption := detail.HasText(notice) || detail.HasText(a.text("switchSessionAdoptionCheck"))
			if !appliedResult(detail, a) || adoption != tc.notice {
				t.Fatalf("wrong operation detail: %v", detail.Texts())
			}
			if tc.tool == "codex" {
				assertSessionAdoptionStatedOnce(t, a, detail.Texts())
			}
		})
	}
}

func TestSwitchShowsTypedCodexTurnRefusal(t *testing.T) {
	for _, reason := range []string{"codex_turn_wait_timeout", "codex_turn_started"} {
		t.Run(reason, func(t *testing.T) {
			testSwitchShowsTypedCodexTurnRefusal(t, reason)
		})
	}
}

func testSwitchShowsTypedCodexTurnRefusal(t *testing.T, reason string) {
	t.Helper()
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"` + reason + `"}`)}, nil
	})
	for _, restart := range []bool{true, false} {
		target := switchTarget{Tool: "codex", Account: "side", Restart: restart}
		got := a.Switcher.execute(t.Context(), target, false)
		want := "unsafe_refused"
		if restart {
			want = reason
		}
		if got.ErrorCode != want || got.Confirmed || got.Applied {
			t.Fatalf("restart=%v: unexpected result %+v", restart, got)
		}
	}
	a.switchResult = &switchOutcome{
		Target:    switchTarget{Tool: "codex", Account: "side", Restart: true},
		ErrorCode: reason,
		LiveState: "unchanged",
	}
	view := ui.NewTester(func(c *ui.Context) {
		a.switchOperation(c, false, nil)
	}, 450, 420)
	if _, ok := view.AccessByRole(ui.RoleStatus, a.sentences(a.text("switchReason:"+reason), a.text("switchLive:unchanged"))); !ok ||
		view.HasText(a.text("switchUnknown")) {
		t.Fatal("a pre-write refusal must be shown as a stopped switch")
	}
}

// A claude account without a managed login stops every switch to it, previews and
// runs that restart nothing included, so the refusal always names the enrollment.
func TestSwitchShowsManagedLoginRequired(t *testing.T) {
	const reason = "managed_login_required"
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"` + reason + `"}`)}, nil
	})
	for _, tc := range []struct{ restart, preview bool }{{false, false}, {true, false}, {false, true}} {
		target := switchTarget{Tool: "claude", Account: "side", Restart: tc.restart}
		got := a.Switcher.execute(t.Context(), target, tc.preview)
		if got.ErrorCode != reason || got.Confirmed || got.Applied {
			t.Fatalf("restart=%v preview=%v: unexpected result %+v", tc.restart, tc.preview, got)
		}
	}
	a.switchResult = &switchOutcome{Target: switchTarget{Tool: "claude", Account: "side"}, ErrorCode: reason}
	for _, japanese := range []bool{false, true} {
		a.Japanese = japanese
		const want = "kae relogin claude side"
		// The switch status, the quick switch status and the preview failure reason
		// each name the target account.
		for name, render := range map[string]func(c *ui.Context){
			"switch status":       func(c *ui.Context) { a.switchOperation(c, false, nil) },
			"quick switch status": a.quickSwitchStatus,
			"preview failure":     func(c *ui.Context) { a.switchReasonView(c, a.switchResult) },
		} {
			view := ui.NewTester(render, 450, 420)
			texts := strings.Join(view.Texts(), "\n")
			if !strings.Contains(texts, want) || strings.Contains(texts, "--scope") || strings.Contains(texts, "%s") || strings.Contains(texts, "%!") {
				t.Fatalf("japanese=%v %s: a switch to an account without a managed login must name its enrollment command: %s", japanese, name, texts)
			}
		}
	}
}

// An account identity the CLI cannot read now can be read on another try, so the
// stopped switch says so, and keeps the command that prints the CLI's own message.
func TestSwitchShowsAnUnreadableIdentity(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{ExitCode: 10, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"unsafe_refused","reason":"login_unverified"}`)}, nil
	})
	for _, preview := range []bool{true, false} {
		outcome := a.Switcher.execute(t.Context(), switchTarget{Tool: "claude", Account: "side"}, preview)
		for japanese, want := range map[bool]string{false: "Review the switch again.", true: "もう一度確認してください。"} {
			a.Japanese = japanese
			view := ui.NewTester(func(c *ui.Context) {
				a.switchReasonView(c, &outcome)
				a.switchNextStepView(c, "next", &outcome, false)
			}, 450, 420)
			texts := strings.Join(view.Texts(), "\n")
			if !strings.Contains(texts, want) || strings.Contains(texts, "kae relogin") || !strings.Contains(texts, "kae use -s --dry-run claude side") {
				t.Errorf("preview=%t japanese=%t: %s", preview, japanese, texts)
			}
		}
	}
}

func TestManagedSwitchWaitRequiresCLIObservation(t *testing.T) {
	updates := make(chan func(), 8)
	started := make(chan func(runner.OperationStage), 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		started <- request.OnOperationStage
		<-release
		return runner.ReadResult{Stdout: []byte(switchJSON(false, true))}, nil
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
	notify := <-started
	if notify == nil {
		t.Fatal("no stage channel")
	}
	var view *ui.Tester
	var start time.Time
	var clockShift time.Duration
	a.Now = func() time.Time {
		if view == nil {
			return testNow
		}
		return testNow.Add(view.Now().Sub(start) + clockShift)
	}
	view = ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			a.quickSwitchStatus(c)
			a.switchOperation(c, false, nil)
		})
	}, 450, 420)
	start = view.Now()
	assertProgress := func(wantDetail, wantOverview string) {
		t.Helper()
		overview, ok := view.Access(a.text("quickSwitchViewProgress"))
		_, detailOK := view.AccessByRole(ui.RoleStatus, wantDetail)
		if !detailOK || !ok || !strings.Contains(overview.Description, wantOverview) {
			t.Fatalf("wanted detail %q and overview %q, got text %v and overview %q", wantDetail, wantOverview, view.Texts(), overview.Description)
		}
	}
	checking := a.text("switchCheckingTurns")
	view.Advance(20 * time.Second)
	assertProgress(checking, checking)
	notify(runner.CodexTurnWaiting)
	receiveUpdate(t, updates)()
	view.Frame()
	waiting := a.text("switchWaitingTurns")
	assertProgress(waiting, waiting)
	view.Advance(4 * time.Second)
	assertProgress(waiting, waiting)
	view.Advance(time.Second)
	const elapsed = "Waiting for Codex turns (5s elapsed)"
	assertProgress(elapsed, elapsed)
	a.Japanese = true
	view.Advance(5 * time.Second)
	const japaneseElapsed = "Codex ターンの終了待ち（10 秒経過）"
	assertProgress(japaneseElapsed, japaneseElapsed)
	clockShift = -time.Minute
	view.Frame()
	waiting = a.text("switchWaitingTurns")
	assertProgress(waiting, waiting)
	clockShift = 0
	notify(runner.CodexTurnChecked)
	receiveUpdate(t, updates)()
	view.Frame()
	view.Advance(20 * time.Second)
	assertProgress(a.text("switchApplying"), a.text("quickSwitchRunning"))
	notify(runner.CodexTurnWaiting)
	late := receiveUpdate(t, updates)
	close(release)
	receiveUpdate(t, updates)()
	late()
	view.Frame()
	if a.switchApplying || view.HasText(a.text("switchWaitingTurns")) || !appliedResult(view, a) {
		t.Fatal(view.Texts())
	}
}

func TestSwitchPreviewAndApplyLifetime(t *testing.T) {
	t.Run("tracks progress and result", func(t *testing.T) { testSwitchPreviewAndApplyLifetime(t, false) })
	t.Run("respects moved focus", func(t *testing.T) { testSwitchPreviewAndApplyLifetime(t, true) })
}

func testSwitchPreviewAndApplyLifetime(t *testing.T, moveFocus bool) {
	updates := make(chan func(), 8)
	applyStarted, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	calls := 0
	a := switchApp(t, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		preview := slices.Contains(request.Args, "--dry-run")
		if !preview {
			if _, deadline := ctx.Deadline(); deadline {
				t.Error("mutation inherited a read deadline")
			}
			close(applyStarted)
			<-release
			if ctx.Err() != nil {
				t.Error("view closure cancelled mutation")
			}
		}
		return runner.ReadResult{Stdout: []byte(switchJSON(preview, false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.setManagementSection(managementAccount)
	a.ReturnOverview = func() { t.Error("Escape navigated out of the account window") }
	tt := ui.NewTester(a.ManagementView, 820, 900)
	if calls != 0 {
		t.Fatal("opening UI invoked a command")
	}
	preview := a.text("switchPreview")
	for i := 0; i < 20 && !tt.Focused(preview); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(preview) {
		t.Fatal("account preview is not keyboard reachable")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.Focused(a.text("switchPreviewing")) {
		t.Fatal("account preview lost focus while reading")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if calls != 1 || !tt.HasText(a.text("switchConfirm")) || !tt.HasText(a.text("quickSwitchAdvisory")) {
		t.Fatal("preview did not enable separate apply")
	}
	if !tt.HasText(a.text("residentObserved:present")) || !tt.HasText(a.text("residentObserved:unknown")) {
		t.Fatal("preview omitted the observed resident states before confirmation", tt.Texts())
	}
	context := "codex / side · " + a.text("quickSwitchScope") + " · " + a.quickSwitchPolicy(a.switchPlan.Target)
	if confirm, ok := tt.AccessByRole(ui.RoleButton, a.text("switchConfirm")); !ok || confirm.Description != context || !tt.HasText(context) {
		t.Fatal("confirmation lost its target, scope or policy", confirm)
	}
	details, file := a.text("quickSwitchDetails"), a.text("switchAction:file")+": ~/.codex/auth.json"
	if !tt.Focused(details) {
		t.Fatal("account preview did not preserve focus on the plan disclosure")
	}
	if _, ok := tt.AccessByRole(ui.RoleDisclosure, details); !ok || tt.HasText(file) || tt.HasText(a.text("switchPreview")) {
		t.Fatal("plan details are not tucked behind a disclosure")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText(file) || !tt.HasText(a.text("switchAdvisory")) || !tt.HasText(a.text("switchPreview")) || a.switchApplying || a.switchPreviewing || calls != 1 {
		t.Fatal("expanding details did not preserve the confirmed preview without another operation")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(preview) {
		t.Fatal("repeat preview is not reachable from the plan disclosure")
	}
	a.managementFocusTarget = "management-overview"
	tt.Frame()
	if !tt.Focused(a.text("managementOverview")) {
		t.Fatal("test did not place focus outside the switch plan")
	}
	plan := a.switchPlan
	tt.Key(0, ui.KeyEscape)
	if a.managementPlanDetails || a.switchPlan != plan || !tt.Focused(details) || calls != 1 {
		t.Fatal("Escape did not close plan details and return focus without running another preview")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeySpace)
	if !tt.Focused(a.text("switchPreviewing")) {
		t.Fatal("repeat preview lost focus while reading")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if !tt.Focused(details) {
		t.Fatal("repeat preview did not restore focus on the plan disclosure")
	}
	before := append([]Account(nil), a.Accounts...)
	a.isolatedSelections = map[string]string{"codex": "main"}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("switchConfirm")) {
		t.Fatal("confirmation is not reachable from the plan disclosure")
	}
	tt.Key(0, ui.KeyEnter)
	if !a.switchApplying {
		t.Fatal("keyboard activation did not start Apply")
	}
	// A second Apply while the reviewed operation is running must do nothing.
	a.applySwitch()
	select {
	case <-applyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("apply did not start")
	}
	if a.CanQuit() {
		t.Fatal("normal quit allowed during mutation")
	}
	if a.isolatedSelections != nil {
		t.Fatal("switch retained the previous isolated selection")
	}
	tt.Frame()
	if !tt.Focused(a.text("switchApplying")) {
		t.Fatal("keyboard activation did not move focus from Apply to switch progress")
	}
	if node, ok := tt.AccessByRole(ui.RoleStatus, a.text("switchApplying")); !ok || !node.Focusable {
		t.Fatal("progress status is unavailable to accessibility")
	}
	a.refresh(false)
	if !a.live || !a.managementCLI || a.loading || !a.switchApplying {
		t.Fatal("Demo source change hid or cancelled the running operation")
	}
	a.CloseManagement()
	a.CloseOverview()
	a.SetManagementAccount("claude/main")
	a.setSwitchRestart(true)
	if a.switchRestartAccount != "" || !a.switchApplying {
		t.Fatal("running operation was changed by another selection")
	}
	tt.Frame()
	if !tt.HasText("codex / side") || !tt.HasText("Global / shared · Restart not allowed") || !tt.HasText(a.text("switchApplying")) || tt.HasText(fmt.Sprintf(a.text("switchTitleTarget"), "claude / main")) {
		t.Fatal("running operation did not retain its original target, scope and restart policy", tt.Texts())
	}
	wantFocus := a.text("switchAppliedResult")
	if moveFocus {
		wantFocus = a.text("managementOverview")
		for i := 0; i < 24 && !tt.Focused(wantFocus); i++ {
			tt.Key(ui.Shift, ui.KeyTab)
		}
		if !tt.Focused(wantFocus) {
			t.Fatal("could not leave progress while waiting")
		}
	}
	close(release)
	receiveUpdate(t, updates)()
	tt.Frame()
	if calls != 3 || !a.CanQuit() || a.switchResult == nil || !a.switchResult.Applied || a.switchResult.Target.Account != "side" || a.switchResult.Target.Tool != "codex" {
		t.Fatal("app-owned result lost or retargeted")
	}
	if !tt.Focused(wantFocus) {
		t.Fatal("completion changed the focus position")
	}
	if node, ok := tt.AccessByRole(ui.RoleStatus, a.text("switchAppliedResult")); !ok || !node.Focusable || !appliedResult(tt, a) {
		t.Fatal("result status is unavailable to accessibility")
	}
	for i, row := range a.Accounts {
		if row.Tool != before[i].Tool || row.Name != before[i].Name || row.Active || row.Credential != "" || !row.ReloginBy.IsZero() || row.GlobalMode != "unknown" {
			t.Fatal("switch inferred current account or authentication")
		}
	}
	if !appliedResult(tt, a) || !tt.HasText(a.text("switchAppliedCheck")) || !tt.HasText(a.text("residentKind:daemon")+": "+a.text("residentOutcome:opted_out")) || !tt.HasText("Presence only; account not checked") || !tt.HasText("Last operation · codex / side") {
		t.Fatal("credential and resident results not independently shown")
	}
	if !moveFocus {
		// Management reaches the help through the status focus it already moves.
		help := a.text("quickSwitchApplied") + " · Restart not allowed"
		for i := 0; i < 24 && !tt.Focused(a.text("managementOverview")); i++ {
			tt.Key(ui.Shift, ui.KeyTab)
		}
		for i := 0; i < 24 && !tt.Focused(wantFocus); i++ {
			tt.Key(0, ui.KeyTab)
		}
		tt.Advance(time.Second)
		if !tt.Focused(wantFocus) || !tt.HasText(help) {
			t.Fatal("keyboard focus on the result status did not show its help", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if tt.HasText(help) || !tt.Focused(wantFocus) {
			t.Fatal("Escape did not dismiss the result help in place")
		}
	}
}

func TestSwitchPreviewInvalidationAndEligibility(t *testing.T) {
	// The session and places tool is independent of the account's switch, so
	// choosing it is not among the changes that discard a plan.
	for _, change := range []string{"account", "restart", "hide", "demo"} {
		t.Run(change, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				close(started)
				<-release
				return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
			})
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			a.previewSwitch()
			<-started
			switch change {
			case "account":
				a.SetManagementAccount("codex/main")
			case "restart":
				a.setSwitchRestart(true)
			case "hide":
				a.CloseManagement()
			case "demo":
				a.live = false
				a.invalidateSwitchPreview()
			}
			close(release)
			receiveUpdate(t, updates)()
			if a.switchPlan != nil || a.switchPreviewing {
				t.Fatal("late plan became applicable")
			}
			a.applySwitch()
			if a.switchApplying {
				t.Fatal("invalidated plan applied")
			}
		})
	}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("ineligible target executed")
		return runner.ReadResult{}, nil
	})
	a.Publish = func(fn func()) { fn() }
	for _, key := range []string{"opencode/main", "codex/missing"} {
		a.ManagementAccount = key
		a.previewSwitch()
		a.applySwitch()
	}
	for _, name := range []string{"-", "--", "--config", "--yes"} {
		for _, japanese := range []bool{false, true} {
			a.Japanese = japanese
			row := Account{Tool: "codex", Name: name}
			a.Accounts = []Account{row}
			a.ManagementAccount = row.key()
			target, eligible := a.switchTarget()
			if eligible {
				t.Fatal("flag-like name enabled UI", name)
			}
			a.switchPlan = &switchOutcome{Target: target, Preview: true, Confirmed: true}
			a.previewSwitch()
			a.applySwitch()
			a.setManagementSection(managementAccount)
			tt := ui.NewTester(a.ManagementView, 820, 650)
			expected := "Switching is unavailable for this account name."
			if japanese {
				expected = "この名前での切替には対応していません。"
			}
			if !tt.HasText(expected) || tt.HasText(a.text("switchUnavailable")) || tt.HasText(a.text("switchPreview")) || tt.HasText(a.text("switchConfirm")) || a.switchApplying || a.switchPreviewing {
				t.Fatal("rejected inventoried account was actionable or mislabelled", name, japanese)
			}
		}
	}
	a.Accounts = demo(testNow)
	a.ManagementAccount = "codex/side"
	a.live = false
	a.previewSwitch()
	a.applySwitch()
	if a.switchApplying || a.switchPreviewing {
		t.Fatal("demo or unsupported target enabled switch")
	}
}

func TestClaudeSwitchRestartApplicability(t *testing.T) {
	for _, preview := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct execution preview=%t", preview), func(t *testing.T) {
			a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				want := []string{"use", "-s", "--json"}
				if preview {
					want = append(want, "--dry-run")
				}
				want = append(want, "--no-restart", "claude", "side")
				if !slices.Equal(request.Args, want) {
					t.Fatalf("Claude restart request: %v", request.Args)
				}
				return runner.ReadResult{Stdout: []byte(switchToolJSON("claude", preview, false))}, nil
			})
			got := a.Switcher.execute(context.Background(), switchTarget{Tool: "claude", Account: "side", Restart: true}, preview)
			if !got.Confirmed || got.Applied == preview || got.Target != (switchTarget{Tool: "claude", Account: "side"}) {
				t.Fatal("Claude result did not describe the effective operation", got)
			}
		})
	}
	for _, japanese := range []bool{false, true} {
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Error("stale plan or policy setter requested execution")
			return runner.ReadResult{}, nil
		})
		a.Publish = func(fn func()) { fn() }
		a.Japanese = japanese
		a.setSwitchRestart(true)
		a.SetManagementAccount("claude/main")
		target, ok := a.switchTarget()
		if !ok || target.Restart || a.switchRestartAccount != "codex/side" {
			t.Fatal("Codex policy leaked into Claude or lost its existing sticky behavior", target)
		}
		for _, quick := range []bool{false, true} {
			a.switchPlan = &switchOutcome{Target: switchTarget{Tool: "claude", Account: "main", Restart: true}, Preview: true, Confirmed: true}
			a.setManagementSection(managementAccount)
			view := a.ManagementView
			if quick {
				a.quickSwitchOpen = true
				a.quickSwitchTarget = &target
				view = a.View
			}
			a.setSwitchRestart(true)
			a.applySwitch()
			if a.switchApplying || a.switchPlan == nil || !a.switchPlan.Target.Restart {
				t.Fatal("old Claude preview was normalized or applied")
			}
			tt := ui.NewTester(view, 820, 900)
			if !tt.HasText(a.text("switchRestartUnavailable")) || tt.HasText(a.text("switchLeave")) || tt.HasText(a.switchPolicyText(policyRestartClients)) || tt.HasText(a.text("switchConfirm")) {
				t.Fatal("Claude view offered an inapplicable choice or stale Apply", tt.Texts())
			}
			if quick {
				if apply, ok := tt.Access(a.text("quickSwitchApply")); !ok || !apply.Disabled {
					t.Fatal("old Claude preview authorized quick Apply")
				}
				a.backFromQuickSwitch()
			}
		}
		a.SetManagementAccount("codex/side")
		if target, ok := a.switchTarget(); !ok || !target.Restart {
			t.Fatal("Claude inspection changed the existing Codex preference", target)
		}
	}
}

func TestManagementRestartChoiceInvalidatesPreview(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("changing restart permission invoked the CLI")
		return runner.ReadResult{}, nil
	})
	target, ok := a.switchTarget()
	if !ok {
		t.Fatal("missing management target")
	}
	a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
	a.setManagementSection(managementAccount)
	a.managementAccountDetail = true
	tt := ui.NewTester(a.ManagementView, 450, 900)
	choice := a.text("quickSwitchRestart")
	if !tt.HasText(a.text("switchConfirm")) {
		t.Fatal("matching preview did not expose Apply")
	}
	if node, ok := tt.Access(choice); !ok || node.Description != a.switchPolicyText(policyRestartClients) {
		t.Fatal("restart choice omitted client effects before selection")
	}
	if err := tt.Click(choice); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.switchRestartAccount != "codex/side" || a.switchPlan != nil || tt.HasText(a.text("switchConfirm")) || a.quickSwitchTarget != nil {
		t.Fatal("restart choice did not invalidate the management preview")
	}
	if !tt.HasText(a.switchPolicyText(policyRestartClients)) {
		t.Fatal("selected restart policy omitted client effects")
	}
	a.collectionBusy = true
	tt.Frame()
	if node, ok := tt.Access(choice); !ok || !node.Disabled {
		t.Fatal("restart choice enabled during collection")
	}
}

func TestManagementRestartChoiceIsScopedToAccountAndOperation(t *testing.T) {
	updates := make(chan func(), 1)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if !slices.Equal(request.Args, []string{"use", "-s", "--json", "--yes", "codex", "side"}) {
			t.Error("explicit permission did not apply to the matching operation", request.Args)
		}
		return runner.ReadResult{Stdout: []byte(switchJSON(false, true))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	for _, dismiss := range []func(){a.CloseManagement, a.HideManagement} {
		a.setSwitchRestart(true)
		dismiss()
		if target, ok := a.switchTarget(); !ok || target.Restart {
			t.Fatal("reopening management retained restart consent", target)
		}
	}
	a.setSwitchRestart(true)
	a.SetManagementAccount("codex/main")
	if target, ok := a.switchTarget(); !ok || target.Restart {
		t.Fatal("another Codex account inherited restart consent", target)
	}
	a.SetManagementAccount("codex/side")
	if target, ok := a.switchTarget(); !ok || target.Restart {
		t.Fatal("an abandoned draft reappeared", target)
	}
	a.setSwitchRestart(true)
	target, _ := a.switchTarget()
	a.switchPlan = &switchOutcome{Target: target, Preview: true, Confirmed: true}
	a.applySwitch()
	receiveUpdate(t, updates)()
	if a.switchResult == nil || !a.switchResult.Applied || !a.switchResult.Target.Restart {
		t.Fatal("the completed operation lost its original consent")
	}
	tt := ui.NewTester(a.switchOperationView, 450, 500)
	// The daemon entry names upstream's managed daemon of the real Codex home, not
	// a server kae runs for an account (docs/CONTEXT.md, managed daemon).
	if !tt.HasText("Managed Codex daemon: Restart completed (CLI report)") || !tt.HasText(("Initial daemon check" + testSeparator(a.Japanese) + "Target account was not reported")) || tt.HasText(("Initial daemon check" + testSeparator(a.Japanese) + "State not confirmed")) {
		t.Fatal("initial daemon observation was not distinguished from the restart outcome", tt.Texts())
	}
	a.Japanese = true
	tt.Frame()
	if !tt.HasText("Codex の管理デーモン: 再起動完了（CLI の報告）") || !tt.HasText("管理デーモンの初回確認、対象アカウントの報告なし") {
		t.Fatal("Japanese result omitted the timing or meaning of the daemon observation", tt.Texts())
	}
	a.switchResult.Residents[0] = switchResident{Kind: "daemon", Observed: "matches", Outcome: "none"}
	tt.Frame()
	if !tt.HasText("管理デーモンの初回確認、対象アカウントと一致") || tt.HasText("再起動完了（CLI の報告）") {
		t.Fatal("restart permission implied that a restart occurred", tt.Texts())
	}
	if next, ok := a.switchTarget(); !ok || next.Restart {
		t.Fatal("the next operation inherited restart consent", next)
	}
}

func TestSwitchFixtureImages(t *testing.T) {
	output := os.Getenv("KAE_SWITCH_RENDER_DIR")
	if output == "" {
		return
	}
	if !absolutePath(output) {
		t.Fatal("render directory must be absolute")
	}
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Fatal("fixture render invoked CLI")
				return runner.ReadResult{}, nil
			})
			a.Japanese = japanese
			target, _ := a.switchTarget()
			a.Switcher.run = func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(switchJSON(true, slices.Contains(request.Args, "--yes")))}, nil
			}
			plan := a.Switcher.execute(context.Background(), target, true)
			a.switchPlan = &plan
			a.setManagementSection(managementAccount)
			view := func(c *ui.Context) {
				ui.Column(c).Fill().Children(func() {
					label := "Synthetic CLI fixtures; no operation is executed."
					if japanese {
						label = "架空の CLI 記録です。操作は実行しません。"
					}
					ui.Text(c, label).Padding(8)
					ui.Box(c).Grow(1).FillWidth().Children(func() { a.ManagementView(c) })
				})
			}
			tt := ui.NewTesterWith(view, 820, 1000, ui.TesterOptions{Dark: dark})
			lang, theme := "en", "light"
			if japanese {
				lang = "ja"
			}
			if dark {
				theme = "dark"
			}
			path := filepath.Join(output, "kagikae-switch-"+lang+"-"+theme+".png")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(a.text("switchConfirm")) || !tt.HasText(a.text("quickSwitchCredentialImpact")) || !tt.HasText(a.text("residentKind:daemon")+": "+a.text("residentOutcome:opted_out")) || !tt.HasText(a.text("residentKind:session")+": "+a.text("residentOutcome:warned")) || tt.HasText(a.text("switchAction:file")+": ~/.codex/auth.json") {
				t.Fatal("switch review or default policy labels are missing")
			}
			for _, raw := range []string{"daemon: differs / planned", "session: unknown / warned"} {
				if tt.HasText(raw) {
					t.Fatal("internal token displayed", raw)
				}
			}
		}
	}
}

func TestSwitchAppliedCredentialAndResidentFailureAreSeparate(t *testing.T) {
	for _, outcome := range []string{"restart_failed", "restart_pending", "restart_unverified"} {
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			return runner.ReadResult{Stdout: []byte(strings.Replace(switchJSON(false, false), `"opted_out"`, `"`+outcome+`"`, 1))}, nil
		})
		result := a.Switcher.execute(context.Background(), switchTarget{Tool: "codex", Account: "side"}, false)
		a.switchResult = &result
		a.setManagementSection(managementAccount)
		tt := ui.NewTester(a.ManagementView, 820, 1000)
		if !result.Confirmed || !result.Applied || !appliedResult(tt, a) || !tt.HasText(a.text("residentKind:daemon")+": "+a.text("residentOutcome:"+outcome)) {
			t.Fatal("resident outcome erased credential result", outcome)
		}
	}
}

func TestSwitchCurrentPreviewCancellationCanRetry(t *testing.T) {
	started := make(chan struct{}, 1)
	updates := make(chan func(), 2)
	calls := 0
	a := switchApp(t, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls++
		if calls == 1 {
			started <- struct{}{}
			<-ctx.Done()
			return runner.ReadResult{}, ctx.Err()
		}
		return runner.ReadResult{Stdout: []byte(switchReportJSON)}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.setManagementSection(managementAccount)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	tt.UseScreenReader()
	preview := a.text("switchPreview")
	for i := 0; i < 20 && !tt.Focused(preview); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(preview) {
		t.Fatal("account preview is not keyboard reachable")
	}
	tt.Key(0, ui.KeyEnter)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("preview did not start")
	}
	a.switchCancel()
	receiveUpdate(t, updates)()
	tt.Frame()
	if a.switchPreviewing || a.switchCancel != nil || a.switchPlan == nil || a.switchPlan.Confirmed || !tt.Focused(preview) {
		t.Fatal("current cancelled preview did not restore a focused retry")
	}
	wantAlert := a.text("switchPreviewFailed") + " " + a.text("switchReasonUnknown")
	if alerts := tt.Alerts(); len(alerts) != 1 || alerts[0] != wantAlert {
		t.Fatalf("preview failure announcements = %q, want %q", alerts, wantAlert)
	}
	tt.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	if calls != 2 || a.switchPreviewing || a.switchPlan == nil || !a.switchPlan.Confirmed {
		t.Fatal("cancelled preview could not be retried")
	}
}
